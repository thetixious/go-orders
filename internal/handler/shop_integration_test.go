package handler_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http/httptest"
	"strings"
	"testing"

	shop "example.com/order-service/gen/shop/v1"
	"example.com/order-service/internal/cart"
	"example.com/order-service/internal/catalog"
	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/repository/postgres"
	"example.com/order-service/internal/testdb"
	"example.com/order-service/migrations"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

// Each client connects to a separate gRPC server over an in-process socket.
// The Compose scenario also exercises container DNS and process restarts.
func connectRPC(t *testing.T, register func(*grpc.Server)) *grpc.ClientConn {
	t.Helper()
	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	register(server)
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	t.Cleanup(func() { server.Stop(); require.NoError(t, <-stopped) })
	conn, err := grpc.NewClient("passthrough:///local", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return listener.DialContext(ctx)
	}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestShopGateway(t *testing.T) {
	db := testdb.New(t)
	carts, err := cart.New(t.Context(), db)
	require.NoError(t, err)
	catalogConn := connectRPC(t, func(s *grpc.Server) { shop.RegisterCatalogServer(s, &catalog.Server{}) })
	cartConn := connectRPC(t, func(s *grpc.Server) { shop.RegisterCartServer(s, carts) })
	operatorPassword := strings.Repeat("o", 32)
	readerPassword := strings.Repeat("r", 32)
	access, err := handler.NewAccess(strings.Repeat("k", 32), operatorPassword, readerPassword)
	require.NoError(t, err)
	ordersDB := testdb.New(t)
	require.NoError(t, migrations.Apply(t.Context(), ordersDB, "up"))
	router := handler.NewGateway(ordersClient(t, catalogConn, postgres.New(ordersDB)), slog.Default(), handler.Gateway{Access: access, Catalog: shop.NewCatalogClient(catalogConn), Cart: shop.NewCartClient(cartConn)})
	call := func(method, path, body, token string, want int, key ...string) string {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
		if len(key) > 0 {
			req.Header.Set("Idempotency-Key", key[0])
		}
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, want, rec.Code, rec.Body.String())
		return rec.Body.String()
	}
	login := func(name, pw string) string {
		t.Helper()
		body, err := json.Marshal(map[string]string{"username": name, "password": pw})
		require.NoError(t, err)
		var reply struct {
			AccessToken string `json:"access_token"`
		}
		require.NoError(t, json.Unmarshal([]byte(call("POST", "auth/token", string(body), "", 200)), &reply))
		require.NotEmpty(t, reply.AccessToken)
		return reply.AccessToken
	}
	op := login("operator", operatorPassword)
	viewer := login("reader", readerPassword)
	require.Contains(t, call("GET", "catalog", "", op, 200), "Keyboard")
	call("PUT", "cart/items/999", `{"quantity":1}`, op, 404)
	call("PUT", "cart/items/1", `{"quantity":1,"price":1}`, op, 400)
	call("PUT", "cart/items/1", `{"quantity":1,"owner":"reader"}`, op, 400)
	call("PUT", "cart/items/1", `{"quantity":0}`, op, 400)
	const empty = `{"items":[]}`
	require.JSONEq(t, empty, call("GET", "cart", "", op, 200))
	for i := 0; i < 2; i++ {
		call("PUT", "cart/items/1", `{"quantity":2}`, op, 200)
	}
	snapshot := call("GET", "cart", "", op, 200)
	require.JSONEq(t, `{"items":[{"name":"Keyboard","quantity":2,"price":150000}]}`, snapshot)
	require.JSONEq(t, empty, call("GET", "cart", "", viewer, 200))
	call("PUT", "cart/items/2", `{"quantity":1}`, viewer, 200)
	for _, invalid := range []string{
		strings.Replace(snapshot, "150000", "1", 1),
		strings.Replace(snapshot, "Keyboard", "Unknown", 1),
		`{"items":[{"name":"Keyboard","quantity":1,"price":150000},{"name":"Mouse","quantity":2,"price":1}]}`,
	} {
		require.Contains(t, call("POST", "orders", invalid, op, 400), "INVALID_ORDER")
	}
	require.JSONEq(t, "[]", call("GET", "orders", "", op, 200))
	require.JSONEq(t, snapshot, call("GET", "cart", "", op, 200))
	require.Contains(t, call("DELETE", "orders/1", "", op, 405), "METHOD_NOT_ALLOWED")
	value := call("POST", "orders", snapshot, op, 201, "purchase-1")
	require.Contains(t, value, `"total_price":300000`)
	require.JSONEq(t, empty, call("DELETE", "cart", "", op, 200))
	require.Contains(t, call("GET", "cart", "", viewer, 200), "Mouse")
	require.JSONEq(t, value, call("GET", "orders/1", "", op, 200))
	require.NoError(t, catalogConn.Close())
	call("GET", "catalog", "", op, 503)
	require.JSONEq(t, value, call("POST", "orders", snapshot, op, 201, "purchase-1"))
	require.Contains(t, call("POST", "orders", snapshot, op, 503), "SERVICE_UNAVAILABLE")
	require.JSONEq(t, "["+value+"]", call("GET", "orders", "", op, 200))
	require.JSONEq(t, value, call("GET", "orders/1", "", op, 200))
}
