package ordersrpc

import (
	"context"
	"time"

	pb "example.com/order-service/gen/shop/v1"
	"example.com/order-service/internal/order"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Client implements the gateway's order operations over gRPC.
type Client struct{ RPC pb.OrdersClient }

const timeout = 5 * time.Second

func (c Client) Create(ctx context.Context, input order.CreateOrderInput) (order.Order, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	v, err := c.RPC.CreateOrder(ctx, &pb.CreateOrderRequest{Items: encodeItems(input.Items), IdempotencyKey: input.Key})
	return decodeOrder(v), domainError(err)
}

func (c Client) GetByID(ctx context.Context, id int64) (order.Order, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	v, err := c.RPC.GetOrder(ctx, &pb.OrderID{Id: id})
	return decodeOrder(v), domainError(err)
}

func (c Client) UpdateStatus(ctx context.Context, id int64, next order.Status) (order.Order, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	v, err := c.RPC.UpdateStatus(ctx, &pb.UpdateStatusRequest{Id: id, Status: string(next)})
	if status.Code(err) == codes.InvalidArgument {
		return order.Order{}, order.ErrInvalidStatus
	}
	return decodeOrder(v), domainError(err)
}

func (c Client) List(ctx context.Context) ([]order.Order, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := c.RPC.ListOrders(ctx, &pb.ListOrdersRequest{})
	if err != nil {
		return nil, err
	}
	orders := make([]order.Order, len(result.Orders))
	for i, v := range result.Orders {
		orders[i] = decodeOrder(v)
	}
	return orders, nil
}

func (c Client) History(ctx context.Context, id int64) ([]order.StatusChange, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	result, err := c.RPC.History(ctx, &pb.OrderID{Id: id})
	if err != nil {
		return nil, domainError(err)
	}
	events := make([]order.StatusChange, len(result.Events))
	for i, event := range result.Events {
		events[i] = order.StatusChange{Status: order.Status(event.Status), ChangedAt: time.UnixMicro(event.ChangedAtMicros).UTC()}
	}
	return events, nil
}

func decodeOrder(v *pb.Order) order.Order {
	if v == nil {
		return order.Order{}
	}
	return order.Order{ID: v.Id, Items: decodeItems(v.Items), TotalPrice: v.TotalPrice, Status: order.Status(v.Status), CreatedAt: time.UnixMicro(v.CreatedAtMicros).UTC()}
}

func domainError(err error) error {
	switch status.Code(err) {
	case codes.InvalidArgument:
		return order.ErrInvalidOrder
	case codes.FailedPrecondition:
		return order.ErrInvalidStatusTransition
	case codes.AlreadyExists:
		return order.ErrKeyConflict
	case codes.NotFound:
		return order.ErrOrderNotFound
	default:
		return err
	}
}
