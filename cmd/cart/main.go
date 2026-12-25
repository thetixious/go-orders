package main

import (
	"context"
	"errors"
	shop "example.com/order-service/gen/shop/v1"
	"example.com/order-service/internal/cart"
	"example.com/order-service/internal/rpcserver"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"os"
	"time"
)

func main() { rpcserver.Run(run) }

func run(ctx context.Context) error {
	url := os.Getenv("CART_DATABASE_URL")
	if url == "" {
		return errors.New("CART_DATABASE_URL is required")
	}
	startup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return errors.New("invalid CART_DATABASE_URL")
	}
	cfg.MaxConns = 5
	pool, err := pgxpool.NewWithConfig(startup, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	svc, err := cart.New(startup, pool)
	if err != nil {
		return err
	}
	return rpcserver.Serve(ctx, func(s *grpc.Server) { shop.RegisterCartServer(s, svc) })
}
