package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	shop "example.com/order-service/gen/shop/v1"
	"example.com/order-service/internal/ordersrpc"
	"example.com/order-service/internal/repository/postgres"
	"example.com/order-service/internal/rpcserver"
	"example.com/order-service/internal/service"
	"example.com/order-service/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() { rpcserver.Run(run) }

func run(ctx context.Context) error {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		return errors.New("DATABASE_URL is required")
	}
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return errors.New("invalid DATABASE_URL")
	}
	config.MaxConns = 10
	startup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	db, err := pgxpool.NewWithConfig(startup, config)
	if err != nil {
		return err
	}
	defer func() {
		db.Close()
		slog.Info("database pool closed")
	}()
	if err := db.Ping(startup); err != nil {
		return fmt.Errorf("connect to PostgreSQL: %w", err)
	}

	if len(os.Args) > 1 {
		if len(os.Args) != 3 || os.Args[1] != "migrate" {
			return errors.New("usage: order-service migrate up|down")
		}
		if err := migrations.Apply(startup, db, os.Args[2]); err != nil {
			return err
		}
		slog.Info("migrations complete", "direction", os.Args[2])
		return nil
	}
	if _, err := db.Exec(startup, "SELECT id,idempotency_key FROM orders LIMIT 0"); err != nil {
		return fmt.Errorf("check orders schema (run migrate up): %w", err)
	}

	target := os.Getenv("CATALOG_ADDR")
	if target == "" {
		return errors.New("CATALOG_ADDR is required")
	}
	catalog, err := grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer catalog.Close()
	server := &ordersrpc.Server{
		Service: service.NewOrderService(postgres.New(db)),
		Catalog: shop.NewCatalogClient(catalog),
	}
	return rpcserver.Serve(ctx, func(s *grpc.Server) { shop.RegisterOrdersServer(s, server) })
}
