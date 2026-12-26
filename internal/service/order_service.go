package service

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"example.com/order-service/internal/order"
)

type OrderService struct {
	repository order.Repository
}

func NewOrderService(repository order.Repository) *OrderService {
	return &OrderService{repository: repository}
}

func (s *OrderService) Create(ctx context.Context, input order.CreateOrderInput) (order.Order, error) {
	if len(input.Items) == 0 {
		return order.Order{}, order.ErrInvalidOrder
	}

	var total int64
	for _, item := range input.Items {
		if strings.TrimSpace(item.Name) == "" || strings.ContainsRune(item.Name, 0) || item.Quantity <= 0 || item.Price <= 0 {
			return order.Order{}, order.ErrInvalidOrder
		}
		quantity := int64(item.Quantity)
		if item.Price > (math.MaxInt64-total)/quantity {
			return order.Order{}, order.ErrInvalidOrder
		}
		total += item.Price * quantity
	}

	now := time.Now().UTC().Truncate(time.Microsecond)
	created, err := s.repository.Create(ctx, order.Order{
		Items:      slices.Clone(input.Items),
		TotalPrice: total,
		Status:     order.StatusNew,
		CreatedAt:  now,
		History:    []order.StatusChange{{Status: order.StatusNew, ChangedAt: now}},
	}, input.Key)
	if err != nil {
		return order.Order{}, err
	}
	return matchItems(created, input)
}

// Replay lets retries read the committed snapshot even when the catalog is offline.
func (s *OrderService) Replay(ctx context.Context, input order.CreateOrderInput) (order.Order, error) {
	existing, err := s.repository.GetByKey(ctx, input.Key)
	if err != nil {
		return order.Order{}, err
	}
	return matchItems(existing, input)
}

func matchItems(value order.Order, input order.CreateOrderInput) (order.Order, error) {
	if input.Key != "" && !slices.Equal(value.Items, input.Items) {
		return order.Order{}, order.ErrKeyConflict
	}
	return value, nil
}

func (s *OrderService) GetByID(ctx context.Context, id int64) (order.Order, error) {
	return s.repository.GetByID(ctx, id)
}

func (s *OrderService) List(ctx context.Context) ([]order.Order, error) {
	return s.repository.List(ctx)
}

func (s *OrderService) UpdateStatus(ctx context.Context, id int64, status order.Status) (order.Order, error) {
	switch status {
	case order.StatusNew, order.StatusProcessing, order.StatusCompleted, order.StatusCancelled:
	default:
		return order.Order{}, order.ErrInvalidStatus
	}

	value, err := s.repository.GetByID(ctx, id)
	if err != nil {
		return order.Order{}, err
	}
	if !canTransition(value.Status, status) {
		return order.Order{}, order.ErrInvalidStatusTransition
	}

	previous := value.Status
	value.Status = status
	value.History = append(slices.Clone(value.History), order.StatusChange{
		Status:    status,
		ChangedAt: time.Now().UTC().Truncate(time.Microsecond),
	})
	return s.repository.Update(ctx, previous, value)
}

func (s *OrderService) History(ctx context.Context, id int64) ([]order.StatusChange, error) {
	value, err := s.repository.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}

	history := slices.Clone(value.History)
	slices.SortStableFunc(history, func(a, b order.StatusChange) int {
		return a.ChangedAt.Compare(b.ChangedAt)
	})
	return history, nil
}

func canTransition(from, to order.Status) bool {
	switch from {
	case order.StatusNew:
		return to == order.StatusProcessing || to == order.StatusCancelled
	case order.StatusProcessing:
		return to == order.StatusCompleted || to == order.StatusCancelled
	default:
		return false
	}
}
