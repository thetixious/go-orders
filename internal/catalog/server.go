// Package catalog owns product identifiers and prices. The demo assortment ships with the service.
package catalog

import (
	"context"
	shop "example.com/order-service/gen/shop/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type Server struct {
	shop.UnimplementedCatalogServer
}

func products() []*shop.Product {
	return []*shop.Product{
		{Id: 1, Name: "Keyboard", Price: 150000},
		{Id: 2, Name: "Mouse", Price: 23000},
		{Id: 3, Name: "Headphones", Price: 95000},
	}
}

func (*Server) ListProducts(context.Context, *shop.ListProductsRequest) (*shop.ListProductsResponse, error) {
	return &shop.ListProductsResponse{Products: products()}, nil
}

func (*Server) GetProduct(_ context.Context, in *shop.GetProductRequest) (*shop.Product, error) {
	if in.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "invalid product ID")
	}
	for _, p := range products() {
		if p.Id == in.Id {
			return p, nil
		}
	}
	return nil, status.Error(codes.NotFound, "product not found")
}
