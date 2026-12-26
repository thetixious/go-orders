package service_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"example.com/order-service/internal/order"
	"example.com/order-service/internal/service"
	"github.com/stretchr/testify/require"
)

type repositoryStub struct {
	create  func(order.Order) (order.Order, error)
	getByID func(int64) (order.Order, error)
	list    func() ([]order.Order, error)
	update  func(order.Status, order.Order) (order.Order, error)
}

func (r repositoryStub) Create(_ context.Context, value order.Order, _ string) (order.Order, error) {
	return r.create(value)
}

func (r repositoryStub) GetByKey(_ context.Context, _ string) (order.Order, error) {
	return order.Order{}, order.ErrOrderNotFound
}

func (r repositoryStub) GetByID(_ context.Context, id int64) (order.Order, error) {
	return r.getByID(id)
}

func (r repositoryStub) List(_ context.Context) ([]order.Order, error) {
	return r.list()
}

func (r repositoryStub) Update(_ context.Context, previous order.Status, value order.Order) (order.Order, error) {
	return r.update(previous, value)
}

func TestCreateOrder(t *testing.T) {
	tests := []struct {
		name  string
		items []order.Item
		total int64
	}{
		{"one item", []order.Item{{Name: "Keyboard", Quantity: 1, Price: 500000}}, 500000},
		{"several items", []order.Item{
			{Name: "Keyboard", Quantity: 2, Price: 500000},
			{Name: "Mouse", Quantity: 3, Price: 250000},
		}, 1750000},
		{"largest representable total", []order.Item{{Name: "Keyboard", Quantity: 1, Price: math.MaxInt64}}, math.MaxInt64},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := repositoryStub{create: func(value order.Order) (order.Order, error) {
				require.Equal(t, tt.items, value.Items)
				require.Equal(t, tt.total, value.TotalPrice)
				require.Equal(t, order.StatusNew, value.Status)
				require.False(t, value.CreatedAt.IsZero())
				require.Equal(t, []order.StatusChange{{Status: order.StatusNew, ChangedAt: value.CreatedAt}}, value.History)
				value.ID = 17
				return value, nil
			}}

			value, err := service.NewOrderService(repo).Create(context.Background(), order.CreateOrderInput{Items: tt.items})
			require.NoError(t, err)
			require.EqualValues(t, 17, value.ID)
		})
	}
}

func TestCreateOrderValidation(t *testing.T) {
	tests := []struct {
		name  string
		items []order.Item
	}{
		{"no items", nil},
		{"empty name", []order.Item{{Quantity: 1, Price: 100}}},
		{"whitespace name", []order.Item{{Name: " \t", Quantity: 1, Price: 100}}},
		{"zero quantity", []order.Item{{Name: "Mouse", Quantity: 0, Price: 100}}},
		{"negative quantity", []order.Item{{Name: "Mouse", Quantity: -1, Price: 100}}},
		{"zero price", []order.Item{{Name: "Mouse", Quantity: 1, Price: 0}}},
		{"negative price", []order.Item{{Name: "Mouse", Quantity: 1, Price: -100}}},
		{"line total overflows", []order.Item{{Name: "Mouse", Quantity: 2, Price: math.MaxInt64}}},
		{"order total overflows", []order.Item{
			{Name: "Mouse", Quantity: 1, Price: math.MaxInt64},
			{Name: "Keyboard", Quantity: 1, Price: 1},
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := service.NewOrderService(repositoryStub{})
			_, err := svc.Create(context.Background(), order.CreateOrderInput{Items: tt.items})
			require.ErrorIs(t, err, order.ErrInvalidOrder)
		})
	}
}

func TestGetOrder(t *testing.T) {
	tests := []struct {
		name string
		id   int64
		want order.Order
		err  error
	}{
		{"exists", 1, order.Order{ID: 1, Status: order.StatusNew}, nil},
		{"missing", 2, order.Order{}, order.ErrOrderNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := repositoryStub{getByID: func(id int64) (order.Order, error) {
				require.Equal(t, tt.id, id)
				return tt.want, tt.err
			}}
			value, err := service.NewOrderService(repo).GetByID(context.Background(), tt.id)
			require.ErrorIs(t, err, tt.err)
			require.Equal(t, tt.want, value)
		})
	}
}

func TestListOrders(t *testing.T) {
	tests := []struct {
		name   string
		orders []order.Order
	}{
		{"empty", []order.Order{}},
		{"several", []order.Order{{ID: 1, Status: order.StatusNew}, {ID: 2, Status: order.StatusCompleted}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := repositoryStub{list: func() ([]order.Order, error) { return tt.orders, nil }}
			values, err := service.NewOrderService(repo).List(context.Background())
			require.NoError(t, err)
			require.Equal(t, tt.orders, values)
		})
	}
}

func TestUpdateStatus(t *testing.T) {
	tests := []struct {
		name string
		from order.Status
		to   order.Status
		err  error
	}{
		{"start processing", order.StatusNew, order.StatusProcessing, nil},
		{"cancel new", order.StatusNew, order.StatusCancelled, nil},
		{"complete processing", order.StatusProcessing, order.StatusCompleted, nil},
		{"cancel processing", order.StatusProcessing, order.StatusCancelled, nil},
		{"skip processing", order.StatusNew, order.StatusCompleted, order.ErrInvalidStatusTransition},
		{"go back to new", order.StatusProcessing, order.StatusNew, order.ErrInvalidStatusTransition},
		{"repeat status", order.StatusProcessing, order.StatusProcessing, order.ErrInvalidStatusTransition},
		{"leave completed", order.StatusCompleted, order.StatusCancelled, order.ErrInvalidStatusTransition},
		{"leave cancelled", order.StatusCancelled, order.StatusProcessing, order.ErrInvalidStatusTransition},
		{"unknown status", order.StatusNew, "shipped", order.ErrInvalidStatus},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			history := []order.StatusChange{{Status: tt.from, ChangedAt: time.Unix(1, 0).UTC()}}
			value := order.Order{ID: 23, Status: tt.from, History: history}
			repo := repositoryStub{}
			if tt.err != order.ErrInvalidStatus {
				repo.getByID = func(id int64) (order.Order, error) {
					require.Equal(t, value.ID, id)
					return value, nil
				}
			}
			if tt.err == nil {
				repo.update = func(previous order.Status, changed order.Order) (order.Order, error) {
					require.Equal(t, tt.from, previous)
					require.Equal(t, value.ID, changed.ID)
					require.Equal(t, tt.to, changed.Status)
					require.Len(t, changed.History, 2)
					require.Equal(t, history[0], changed.History[0])
					require.Equal(t, tt.to, changed.History[1].Status)
					require.False(t, changed.History[1].ChangedAt.Before(changed.History[0].ChangedAt))
					return changed, nil
				}
			}

			changed, err := service.NewOrderService(repo).UpdateStatus(context.Background(), value.ID, tt.to)
			require.ErrorIs(t, err, tt.err)
			if tt.err == nil {
				require.Equal(t, tt.to, changed.Status)
			}
		})
	}
}

func TestUpdateStatusRepositoryErrors(t *testing.T) {
	writeErr := errors.New("write failed")
	tests := []struct {
		name string
		repo repositoryStub
		err  error
	}{
		{
			name: "missing order",
			repo: repositoryStub{getByID: func(int64) (order.Order, error) {
				return order.Order{}, order.ErrOrderNotFound
			}},
			err: order.ErrOrderNotFound,
		},
		{
			name: "write failed",
			repo: repositoryStub{
				getByID: func(id int64) (order.Order, error) { return order.Order{ID: id, Status: order.StatusNew}, nil },
				update:  func(order.Status, order.Order) (order.Order, error) { return order.Order{}, writeErr },
			},
			err: writeErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := service.NewOrderService(tt.repo).UpdateStatus(context.Background(), 1, order.StatusProcessing)
			require.ErrorIs(t, err, tt.err)
		})
	}
}

func TestOrderHistory(t *testing.T) {
	first := order.StatusChange{Status: order.StatusNew, ChangedAt: time.Unix(1, 0).UTC()}
	second := order.StatusChange{Status: order.StatusProcessing, ChangedAt: time.Unix(2, 0).UTC()}
	last := order.StatusChange{Status: order.StatusCompleted, ChangedAt: second.ChangedAt}

	tests := []struct {
		name   string
		stored []order.StatusChange
		want   []order.StatusChange
		err    error
	}{
		{"new order", []order.StatusChange{first}, []order.StatusChange{first}, nil},
		{"chronological and stable", []order.StatusChange{second, last, first}, []order.StatusChange{first, second, last}, nil},
		{"missing order", nil, nil, order.ErrOrderNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := append([]order.StatusChange(nil), tt.stored...)
			repo := repositoryStub{getByID: func(id int64) (order.Order, error) {
				require.EqualValues(t, 1, id)
				return order.Order{ID: id, History: tt.stored}, tt.err
			}}
			history, err := service.NewOrderService(repo).History(context.Background(), 1)
			require.ErrorIs(t, err, tt.err)
			require.Equal(t, tt.want, history)
			require.Equal(t, before, tt.stored)
		})
	}
}
