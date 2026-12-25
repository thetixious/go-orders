package main

import (
	"context"
	shop "example.com/order-service/gen/shop/v1"
	"example.com/order-service/internal/catalog"
	"example.com/order-service/internal/rpcserver"
	"google.golang.org/grpc"
)

func main() {
	rpcserver.Run(func(ctx context.Context) error {
		return rpcserver.Serve(ctx, func(s *grpc.Server) { shop.RegisterCatalogServer(s, &catalog.Server{}) })
	})
}
