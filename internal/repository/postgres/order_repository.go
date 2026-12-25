package postgres

import (
	"context"
	"errors"

	"example.com/order-service/internal/order"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct{ db *pgxpool.Pool }

func New(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func (r *Repository) Create(ctx context.Context, value order.Order) (order.Order, error) {
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO orders(total_price,status,created_at)
   VALUES ($1,$2,$3) RETURNING id,created_at`, value.TotalPrice, value.Status, value.CreatedAt).Scan(&value.ID, &value.CreatedAt)
		if err != nil {
			return err
		}
		value.CreatedAt = value.CreatedAt.UTC()
		for i, item := range value.Items {
			_, err := tx.Exec(ctx, `INSERT INTO order_items(order_id,position,name,quantity,price)
    VALUES ($1,$2,$3,$4,$5)`, value.ID, i+1, item.Name, item.Quantity, item.Price)
			if err != nil {
				return err
			}
		}
		value.History[0].ChangedAt = value.CreatedAt
		return appendHistory(ctx, tx, value.ID, value.History[0])
	})
	if err != nil {
		return order.Order{}, err
	}
	return value, nil
}

func appendHistory(ctx context.Context, tx pgx.Tx, id int64, change order.StatusChange) error {
	_, err := tx.Exec(ctx, `INSERT INTO status_history(order_id,status,changed_at) VALUES ($1,$2,$3)`, id, change.Status, change.ChangedAt)
	return err
}

func (r *Repository) Update(ctx context.Context, previous order.Status, value order.Order) (order.Order, error) {
	// Only a transition from the status read by the service can win.
	change := value.History[len(value.History)-1]
	err := pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
		result, err := tx.Exec(ctx, "UPDATE orders SET status=$1 WHERE id=$2 AND status=$3", value.Status, value.ID, previous)
		if err != nil {
			return err
		}
		if result.RowsAffected() == 0 {
			return order.ErrInvalidStatusTransition
		}
		return appendHistory(ctx, tx, value.ID, change)
	})
	if err != nil {
		return order.Order{}, err
	}
	return value, nil
}

// A single statement reads the order and its related rows from the same snapshot.
const selectOrders = `SELECT o.id,o.total_price,o.status,o.created_at,
 (SELECT json_agg(json_build_object('name',name,'quantity',quantity,'price',price) ORDER BY position)
  FROM order_items WHERE order_id=o.id),
 (SELECT json_agg(json_build_object('status',status,'changed_at',changed_at) ORDER BY changed_at,id)
  FROM status_history WHERE order_id=o.id)
 FROM orders o`

func scanOrder(row pgx.CollectableRow) (order.Order, error) {
	var value order.Order
	err := row.Scan(&value.ID, &value.TotalPrice, &value.Status, &value.CreatedAt, &value.Items, &value.History)
	value.CreatedAt = value.CreatedAt.UTC()
	for i := range value.History {
		value.History[i].ChangedAt = value.History[i].ChangedAt.UTC()
	}
	return value, err
}

func (r *Repository) GetByID(ctx context.Context, id int64) (order.Order, error) {
	rows, err := r.db.Query(ctx, selectOrders+" WHERE o.id=$1", id)
	if err != nil {
		return order.Order{}, err
	}
	value, err := pgx.CollectOneRow(rows, scanOrder)
	if errors.Is(err, pgx.ErrNoRows) {
		return order.Order{}, order.ErrOrderNotFound
	}
	return value, err
}

func (r *Repository) List(ctx context.Context) ([]order.Order, error) {
	rows, err := r.db.Query(ctx, selectOrders+" ORDER BY o.id")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanOrder)
}
