package postgres_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"example.com/order-service/internal/order"
	"example.com/order-service/internal/repository/postgres"
	"example.com/order-service/internal/service"
	"example.com/order-service/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func testDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set TEST_DATABASE_URL to run PostgreSQL tests")
	}
	ctx := context.Background()
	config, err := pgxpool.ParseConfig(url)
	require.NoError(t, err)
	require.Equal(t, "orders_test", config.ConnConfig.Database, "use the dedicated test database")
	admin, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	t.Cleanup(admin.Close)
	schema := pgx.Identifier{fmt.Sprintf("test_%d", time.Now().UnixNano())}.Sanitize()
	_, err = admin.Exec(ctx, "CREATE SCHEMA "+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE")
		require.NoError(t, err)
	})
	isolated := config.Copy()
	isolated.ConnConfig.RuntimeParams["search_path"] = schema
	db, err := pgxpool.NewWithConfig(ctx, isolated)
	require.NoError(t, err)
	t.Cleanup(db.Close)
	require.NoError(t, migrations.Apply(ctx, db, "up"))
	return db
}

func TestMigrations(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	require.NoError(t, migrations.Apply(ctx, db, "up"))
	require.NoError(t, migrations.Apply(ctx, db, "down"))
	var removed bool
	require.NoError(t, db.QueryRow(ctx, `SELECT to_regclass('orders') IS NULL AND to_regclass('order_items') IS NULL AND to_regclass('status_history') IS NULL`).Scan(&removed))
	require.True(t, removed)
	require.NoError(t, migrations.Apply(ctx, db, "up"))
}

var input = order.CreateOrderInput{Items: []order.Item{
	{Name: "Keyboard", Quantity: 2, Price: 150000},
	{Name: "Mouse", Quantity: 1, Price: 23000},
}}

func TestPersistence(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	svc := service.NewOrderService(postgres.New(db))
	orders, err := svc.List(ctx)
	require.NoError(t, err)
	require.Empty(t, orders)
	created, err := svc.Create(ctx, input)
	require.NoError(t, err)
	require.EqualValues(t, 323000, created.TotalPrice)
	current, err := svc.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, created, current)
	for _, status := range []order.Status{order.StatusProcessing, order.StatusCompleted} {
		current, err = svc.UpdateStatus(ctx, created.ID, status)
		require.NoError(t, err)
	}
	_, err = svc.UpdateStatus(ctx, created.ID, order.StatusCancelled)
	require.ErrorIs(t, err, order.ErrInvalidStatusTransition)
	orders, err = svc.List(ctx)
	require.NoError(t, err)
	require.Equal(t, []order.Order{current}, orders)
	require.Len(t, current.History, 3)
	_, err = svc.GetByID(ctx, 999)
	require.ErrorIs(t, err, order.ErrOrderNotFound)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = svc.GetByID(cancelled, created.ID)
	require.ErrorIs(t, err, context.Canceled)
}

func TestRollback(t *testing.T) {
	ctx := context.Background()
	db := testDB(t)
	svc := service.NewOrderService(postgres.New(db))
	// Reject the final INSERT after the order and its items have been written.
	_, err := db.Exec(ctx, "ALTER TABLE status_history ADD CONSTRAINT reject_new CHECK (status <> 'new')")
	require.NoError(t, err)
	_, err = svc.Create(ctx, input)
	require.ErrorContains(t, err, "reject_new")
	for _, table := range []string{"orders", "order_items", "status_history"} {
		var count int
		require.NoError(t, db.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count))
		require.Zero(t, count)
	}
	_, err = db.Exec(ctx, "ALTER TABLE status_history DROP CONSTRAINT reject_new")
	require.NoError(t, err)
	created, err := svc.Create(ctx, input)
	require.NoError(t, err)
	_, err = db.Exec(ctx, "ALTER TABLE status_history ADD CONSTRAINT reject_processing CHECK (status <> 'processing')")
	require.NoError(t, err)
	_, err = svc.UpdateStatus(ctx, created.ID, order.StatusProcessing)
	require.ErrorContains(t, err, "reject_processing")
	stored, err := svc.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Equal(t, created, stored)
}

func TestConcurrentUpdates(t *testing.T) {
	ctx := context.Background()
	repo := postgres.New(testDB(t))
	created, err := service.NewOrderService(repo).Create(ctx, input)
	require.NoError(t, err)
	results := make(chan error, 2)
	for _, status := range []order.Status{order.StatusProcessing, order.StatusCancelled} {
		go func() {
			candidate := created
			candidate.Status = status
			candidate.History = append([]order.StatusChange{created.History[0]}, order.StatusChange{Status: status, ChangedAt: time.Now().UTC()})
			_, err := repo.Update(ctx, order.StatusNew, candidate)
			results <- err
		}()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	require.NoError(t, first)
	require.ErrorIs(t, second, order.ErrInvalidStatusTransition)
	value, err := repo.GetByID(ctx, created.ID)
	require.NoError(t, err)
	require.Len(t, value.History, 2)
	require.Equal(t, value.Status, value.History[1].Status)
}
