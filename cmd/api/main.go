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

	shop "example.com/order-service/gen/shop/v1"
	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/ordersrpc"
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
	address := os.Getenv("HTTP_ADDR")
	if address == "" {
		address = ":8080"
	}
	orders, err := connect(os.Getenv("ORDERS_ADDR"))
	if err != nil {
		return err
	}
	defer orders.Close()
	svc := ordersrpc.Client{RPC: shop.NewOrdersClient(orders)}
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
	router := handler.NewGateway(svc, logger, handler.Gateway{Access: access, Catalog: shop.NewCatalogClient(catalog), Cart: shop.NewCartClient(cart)})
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

// Compose exposes only the HTTP gateway. The three RPC endpoints are private to the demo network.
func connect(target string) (*grpc.ClientConn, error) {
	if target == "" {
		return nil, errors.New("ORDERS_ADDR, CATALOG_ADDR and CART_ADDR are required")
	}
	return grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()))
}
