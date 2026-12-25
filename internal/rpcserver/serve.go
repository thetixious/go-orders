// Package rpcserver runs the internal services with the same termination policy.
package rpcserver

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"errors"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
)

func Run(start func(context.Context) error) {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if len(os.Args) == 2 && os.Args[1] == "health" {
		start = check
	}
	if err := start(ctx); err != nil {
		logger.Error("gRPC service failed", "error", err)
		os.Exit(1)
	}
}

func Serve(ctx context.Context, register func(*grpc.Server)) error {
	addr := address()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	server := grpc.NewServer(grpc.UnaryInterceptor(logRPC))
	register(server)
	readiness := health.NewServer()
	healthpb.RegisterHealthServer(server, readiness)
	slog.Info("starting gRPC service", "address", addr)
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	readiness.Shutdown()
	timer := time.AfterFunc(10*time.Second, server.Stop)
	defer timer.Stop()
	server.GracefulStop()
	return <-done
}

func logRPC(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	if info.FullMethod == healthpb.Health_Check_FullMethodName {
		return next(ctx, req)
	}
	started := time.Now()
	value, err := next(ctx, req)
	if err != nil && status.Code(err) == codes.Unknown {
		slog.ErrorContext(ctx, "storage error", "method", info.FullMethod, "error", err)
		if ctx.Err() != nil {
			return nil, status.FromContextError(ctx.Err()).Err()
		}
		return nil, status.Error(codes.Internal, "storage error")
	}
	slog.InfoContext(ctx, "RPC", "method", info.FullMethod, "code", status.Code(err).String(), "duration", time.Since(started))
	return value, err
}

func check(ctx context.Context) error {
	_, port, err := net.SplitHostPort(address())
	if err != nil {
		return err
	}
	conn, err := grpc.NewClient(net.JoinHostPort("127.0.0.1", port), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	reply, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		return err
	}
	if reply.Status != healthpb.HealthCheckResponse_SERVING {
		return errors.New("RPC server not ready")
	}
	return nil
}

func address() string {
	if addr := os.Getenv("GRPC_ADDR"); addr != "" {
		return addr
	}
	return ":9090"
}
