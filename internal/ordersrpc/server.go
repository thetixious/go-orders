// Package ordersrpc translates the Orders protobuf contract to the domain model.
package ordersrpc

import (
	"context"
	"errors"
	"time"

	pb "example.com/order-service/gen/shop/v1"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/service"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Server struct {
	pb.UnimplementedOrdersServer
	Service *service.OrderService
	Catalog pb.CatalogClient
}

func (s *Server) CreateOrder(ctx context.Context, req *pb.CreateOrderRequest) (*pb.Order, error) {
	input := order.CreateOrderInput{Key: req.IdempotencyKey, Items: decodeItems(req.Items)}
	if input.Key != "" {
		existing, err := s.Service.Replay(ctx, input)
		if !errors.Is(err, order.ErrOrderNotFound) {
			return reply(existing, err)
		}
	}
	if len(input.Items) > 0 {
		if err := s.checkPrices(ctx, input.Items); err != nil {
			return nil, err
		}
	}
	return reply(s.Service.Create(ctx, input))
}

// The REST contract identifies products by name. Validate a single catalog snapshot.
func (s *Server) checkPrices(ctx context.Context, items []order.Item) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	list, err := s.Catalog.ListProducts(ctx, &pb.ListProductsRequest{})
	if err != nil {
		return status.Error(codes.Unavailable, "catalog unavailable")
	}
	prices := make(map[string]int64, len(list.Products))
	for _, p := range list.Products {
		prices[p.Name] = p.Price
	}
	for _, item := range items {
		if price, ok := prices[item.Name]; !ok || price != item.Price {
			return status.Error(codes.InvalidArgument, "item name or price does not match catalog")
		}
	}
	return nil
}

func (s *Server) GetOrder(ctx context.Context, req *pb.OrderID) (*pb.Order, error) {
	return reply(s.Service.GetByID(ctx, req.Id))
}

func (s *Server) UpdateStatus(ctx context.Context, req *pb.UpdateStatusRequest) (*pb.Order, error) {
	return reply(s.Service.UpdateStatus(ctx, req.Id, order.Status(req.Status)))
}

func (s *Server) ListOrders(ctx context.Context, _ *pb.ListOrdersRequest) (*pb.ListOrdersResponse, error) {
	orders, err := s.Service.List(ctx)
	if err != nil {
		return nil, err
	}
	out := &pb.ListOrdersResponse{}
	for _, v := range orders {
		out.Orders = append(out.Orders, encodeOrder(v))
	}
	return out, nil
}

func (s *Server) History(ctx context.Context, req *pb.OrderID) (*pb.HistoryResponse, error) {
	history, err := s.Service.History(ctx, req.Id)
	if err != nil {
		return nil, rpcError(err)
	}
	out := &pb.HistoryResponse{}
	for _, event := range history {
		out.Events = append(out.Events, &pb.StatusEvent{Status: string(event.Status), ChangedAtMicros: event.ChangedAt.UnixMicro()})
	}
	return out, nil
}

func rpcError(err error) error {
	switch {
	case errors.Is(err, order.ErrOrderNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, order.ErrInvalidStatusTransition):
		return status.Error(codes.FailedPrecondition, err.Error())
	case errors.Is(err, order.ErrKeyConflict):
		return status.Error(codes.AlreadyExists, err.Error())
	case errors.Is(err, order.ErrInvalidStatus), errors.Is(err, order.ErrInvalidOrder):
		return status.Error(codes.InvalidArgument, err.Error())
	default:
		return err // rpcserver logs and sanitizes storage failures
	}
}

func reply(v order.Order, err error) (*pb.Order, error) {
	if err != nil {
		return nil, rpcError(err)
	}
	return encodeOrder(v), nil
}

func encodeOrder(v order.Order) *pb.Order {
	return &pb.Order{Id: v.ID, Items: encodeItems(v.Items), TotalPrice: v.TotalPrice, Status: string(v.Status), CreatedAtMicros: v.CreatedAt.UnixMicro()}
}

func encodeItems(items []order.Item) []*pb.OrderItem {
	out := make([]*pb.OrderItem, len(items))
	for i, v := range items {
		out[i] = &pb.OrderItem{Name: v.Name, Quantity: int64(v.Quantity), Price: v.Price}
	}
	return out
}

func decodeItems(items []*pb.OrderItem) []order.Item {
	out := make([]order.Item, len(items))
	for i, v := range items {
		out[i] = order.Item{Name: v.Name, Quantity: int(v.Quantity), Price: v.Price}
	}
	return out
}
