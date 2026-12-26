package memory

import (
	"context"
	"slices"
	"sync"

	"example.com/order-service/internal/order"
)

type OrderRepository struct {
	mu    sync.RWMutex
	items []order.Order
	keys  map[string]int64
}

func NewOrderRepository() *OrderRepository {
	return &OrderRepository{keys: make(map[string]int64)}
}

func (r *OrderRepository) Create(_ context.Context, value order.Order, key string) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if id, ok := r.keys[key]; ok {
		return cloneOrder(r.items[id-1]), nil
	}
	value.ID = int64(len(r.items)) + 1
	if key != "" {
		r.keys[key] = value.ID
	}
	r.items = append(r.items, cloneOrder(value))
	return value, nil
}

func (r *OrderRepository) GetByKey(_ context.Context, key string) (order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.keys[key]
	if !ok {
		return order.Order{}, order.ErrOrderNotFound
	}
	return cloneOrder(r.items[id-1]), nil
}

func (r *OrderRepository) GetByID(_ context.Context, id int64) (order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if id < 1 || id > int64(len(r.items)) {
		return order.Order{}, order.ErrOrderNotFound
	}
	return cloneOrder(r.items[id-1]), nil
}

func (r *OrderRepository) List(_ context.Context) ([]order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]order.Order, len(r.items))
	for i, value := range r.items {
		result[i] = cloneOrder(value)
	}
	return result, nil
}

func (r *OrderRepository) Update(_ context.Context, previous order.Status, value order.Order) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if value.ID < 1 || value.ID > int64(len(r.items)) {
		return order.Order{}, order.ErrOrderNotFound
	}
	if r.items[value.ID-1].Status != previous {
		return order.Order{}, order.ErrInvalidStatusTransition
	}
	r.items[value.ID-1] = cloneOrder(value)
	return value, nil
}

func cloneOrder(value order.Order) order.Order {
	value.Items = slices.Clone(value.Items)
	value.History = slices.Clone(value.History)
	return value
}
