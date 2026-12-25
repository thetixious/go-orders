package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "example.com/order-service/docs"
	shop "example.com/order-service/gen/shop/v1"
	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/repository/postgres"
	"example.com/order-service/internal/service"
	"example.com/order-service/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

// @title Orders API
// @version 1.0
// @description Сервис создания заказов и управления их статусами. Цены указаны в минимальных денежных единицах.
// @BasePath /
// @securityDefinitions.apikey Bearer
// @in header
// @name Authorization
// @description Введите Bearer и JWT через пробел. Токен выдаёт POST /api/v1/auth/token.
func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, logger); err != nil {
		logger.Error("service failed", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, logger *slog.Logger) error {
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
		logger.Info("database pool closed")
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
		logger.Info("migrations complete", "direction", os.Args[2])
		return nil
	}
	if _, err := db.Exec(startup, "SELECT id FROM orders LIMIT 0"); err != nil {
		return fmt.Errorf("check orders schema (run migrate up): %w", err)
	}

	address := os.Getenv("HTTP_ADDR")
	if address == "" {
		address = ":8080"
	}
	svc := service.NewOrderService(postgres.New(db))
	var router http.Handler
	switch os.Getenv("API_MODE") {
	case "shop", "":
		access, err := handler.NewAccess(os.Getenv("JWT_SECRET"), os.Getenv("OPERATOR_PASSWORD"), os.Getenv("READER_PASSWORD"))
		if err != nil {
			return err
		}
		catalog, err := connect(os.Getenv("CATALOG_ADDR"))
		if err != nil {
			return err
		}
		defer catalog.Close()
		cart, err := connect(os.Getenv("CART_ADDR"))
		if err != nil {
			return err
		}
		defer cart.Close()
		router = handler.NewGateway(svc, logger, handler.Gateway{Access: access, Catalog: shop.NewCatalogClient(catalog), Cart: shop.NewCartClient(cart)})
	case "orders":
		router = handler.NewRouter(svc, logger)
	default:
		return errors.New("API_MODE must be shop or orders")
	}
	server := &http.Server{
		Addr:              address,
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
	}
	return serve(ctx, server, logger)
}

func serve(ctx context.Context, server *http.Server, logger *slog.Logger) error {
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	logger.Info("starting HTTP server", "address", server.Addr)
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		logger.Info("shutting down HTTP server")
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		_ = server.Close()
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	logger.Info("HTTP server stopped")
	return nil
}

// Compose exposes only the HTTP gateway. The two RPC endpoints are private to the demo network.
func connect(target string) (*grpc.ClientConn, error) {
	if target == "" {
		return nil, errors.New("CATALOG_ADDR and CART_ADDR are required in shop mode")
	}
	return grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()))
}
