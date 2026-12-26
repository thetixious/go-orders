package order

import "time"

type Status string

const (
	StatusNew        Status = "new"
	StatusProcessing Status = "processing"
	StatusCompleted  Status = "completed"
	StatusCancelled  Status = "cancelled"
)

type Item struct {
	Name     string `json:"name" binding:"required" minLength:"1" example:"Keyboard"`
	Quantity int    `json:"quantity" binding:"required" minimum:"1" example:"1"`
	Price    int64  `json:"price" binding:"required" minimum:"1" format:"int64" example:"150000"`
}

type StatusChange struct {
	Status    Status    `json:"status"`
	ChangedAt time.Time `json:"changed_at" format:"date-time"`
}

type Order struct {
	ID         int64          `json:"id" format:"int64"`
	Items      []Item         `json:"items"`
	TotalPrice int64          `json:"total_price" format:"int64"`
	Status     Status         `json:"status"`
	CreatedAt  time.Time      `json:"created_at" format:"date-time"`
	History    []StatusChange `json:"-"`
}

type CreateOrderInput struct {
	Key   string `json:"-"`
	Items []Item `json:"items" binding:"required,min=1"`
}

type UpdateStatusInput struct {
	Status Status `json:"status" binding:"required" example:"processing"`
}
