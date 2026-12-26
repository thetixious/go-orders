package order

import "errors"

var (
	ErrOrderNotFound           = errors.New("order not found")
	ErrKeyConflict             = errors.New("idempotency key used for different items")
	ErrInvalidOrder            = errors.New("invalid order")
	ErrInvalidStatus           = errors.New("invalid status")
	ErrInvalidStatusTransition = errors.New("invalid status transition")
)
