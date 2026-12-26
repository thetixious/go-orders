package order

import "context"

// Repository describes the storage operations required by the business layer.
type Repository interface {
	// Create returns the existing order if another writer already committed this key.
	Create(ctx context.Context, value Order, key string) (Order, error)
	GetByKey(ctx context.Context, key string) (Order, error)
	GetByID(ctx context.Context, id int64) (Order, error)
	List(ctx context.Context) ([]Order, error)
	// Update commits the new status and its event only if the stored status still matches previous.
	Update(ctx context.Context, previous Status, value Order) (Order, error)
}
