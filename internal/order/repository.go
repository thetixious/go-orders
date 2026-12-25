package order

import "context"

// Repository describes the storage operations required by the business layer.
type Repository interface {
	Create(ctx context.Context, value Order) (Order, error)
	GetByID(ctx context.Context, id int64) (Order, error)
	List(ctx context.Context) ([]Order, error)
	// Update commits the new status and its event only if the stored status still matches previous.
	Update(ctx context.Context, previous Status, value Order) (Order, error)
}
