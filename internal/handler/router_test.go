package handler_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	shop "example.com/order-service/gen/shop/v1"
	"example.com/order-service/internal/catalog"
	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/ordersrpc"
	"example.com/order-service/internal/repository/memory"
	"example.com/order-service/internal/service"
	"github.com/go-openapi/spec"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const base = "/api/v1/orders"

type testAPI struct {
	http.Handler
	token string
}

func ordersClient(t *testing.T, catalog *grpc.ClientConn, repo order.Repository) ordersrpc.Client {
	t.Helper()
	conn := connectRPC(t, func(s *grpc.Server) {
		shop.RegisterOrdersServer(s, &ordersrpc.Server{Service: service.NewOrderService(repo), Catalog: shop.NewCatalogClient(catalog)})
	})
	return ordersrpc.Client{RPC: shop.NewOrdersClient(conn)}
}

func newTestAPI(t *testing.T, svc handler.OrderService) testAPI {
	t.Helper()
	password := strings.Repeat("a", 32)
	access, err := handler.NewAccess(strings.Repeat("s", 32), password, strings.Repeat("b", 32))
	require.NoError(t, err)
	conn := connectRPC(t, func(server *grpc.Server) {
		shop.RegisterCatalogServer(server, &catalog.Server{})
	})
	if svc == nil {
		svc = ordersClient(t, conn, memory.NewOrderRepository())
	}
	api := testAPI{Handler: handler.NewGateway(svc, slog.Default(), handler.Gateway{
		Access: access, Catalog: shop.NewCatalogClient(conn),
	})}
	var reply struct {
		Token string `json:"access_token"`
	}
	credentials, err := json.Marshal(map[string]string{"username": "operator", "password": password})
	require.NoError(t, err)
	body := request(t, api, "POST", "/api/v1/auth/token", string(credentials), 200)
	require.NoError(t, json.Unmarshal([]byte(body), &reply))
	require.NotEmpty(t, reply.Token)
	api.token = reply.Token
	return api
}

func request(t *testing.T, router testAPI, method, path, body string, status int, keys ...string) string {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for _, key := range keys {
		req.Header.Add("Idempotency-Key", key)
	}
	if router.token != "" {
		req.Header.Set("Authorization", "Bearer "+router.token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, status, rec.Code, rec.Body.String())
	require.NotEmpty(t, rec.Header().Get("X-Request-ID"))
	require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	return rec.Body.String()
}

func TestOrderAPI(t *testing.T) {
	router := newTestAPI(t, nil)
	require.JSONEq(t, `{"status":"ok"}`, request(t, router, "GET", "/health", "", 200))
	require.JSONEq(t, "[]", request(t, router, "GET", base, "", 200))
	body := request(t, router, "POST", base, `{"items":[{"name":"Keyboard","quantity":2,"price":150000}]}`, 201)
	var created order.Order
	require.NoError(t, json.Unmarshal([]byte(body), &created))
	require.EqualValues(t, 1, created.ID)
	require.EqualValues(t, 300000, created.TotalPrice)
	require.Equal(t, order.StatusNew, created.Status)
	require.NotZero(t, created.CreatedAt)
	require.JSONEq(t, body, request(t, router, "GET", base+"/1", "", 200))
	require.JSONEq(t, "["+body+"]", request(t, router, "GET", base, "", 200))
	for _, status := range []string{"processing", "completed"} {
		body = request(t, router, "PATCH", base+"/1/status", `{"status":"`+status+`"}`, 200)
		require.Contains(t, body, `"status":"`+status+`"`)
	}
	history := request(t, router, "GET", base+"/1/history", "", 200)
	var events []order.StatusChange
	require.NoError(t, json.Unmarshal([]byte(history), &events))
	require.Len(t, events, 3)
	require.Equal(t, created.CreatedAt, events[0].ChangedAt)
	require.Equal(t, []order.Status{order.StatusNew, order.StatusProcessing, order.StatusCompleted}, []order.Status{events[0].Status, events[1].Status, events[2].Status})
	conflict := request(t, router, "PATCH", base+"/1/status", `{"status":"cancelled"}`, 409)
	require.JSONEq(t, `{"code":"INVALID_STATUS_TRANSITION","error":"status transition is not allowed"}`, conflict)
	require.JSONEq(t, history, request(t, router, "GET", base+"/1/history", "", 200))
	require.JSONEq(t, body, request(t, router, "GET", base+"/1", "", 200))
}

func TestRequestErrors(t *testing.T) {
	router := newTestAPI(t, nil)
	for _, tc := range []struct {
		method, path, body string
		status             int
		code               string
	}{
		{"POST", base, `{"extra":1}`, 400, "INVALID_JSON"},
		{"POST", base, `{} {}`, 400, "INVALID_JSON"},
		{"POST", base, `{"items":[]}`, 400, "INVALID_ORDER"},
		{"GET", base + "/0", "", 400, "INVALID_ID"},
		{"GET", base + "/99", "", 404, "ORDER_NOT_FOUND"},
		{"GET", base + "/99/history", "", 404, "ORDER_NOT_FOUND"},
		{"PATCH", base + "/1/status", `{"status":"unknown"}`, 400, "INVALID_STATUS"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			var result map[string]string
			require.NoError(t, json.Unmarshal([]byte(request(t, router, tc.method, tc.path, tc.body, tc.status)), &result))
			require.Len(t, result, 2)
			require.Equal(t, tc.code, result["code"])
			require.NotEmpty(t, result["error"])
		})
	}
}

type failingService struct{ handler.OrderService }

func (failingService) List(ctx context.Context) ([]order.Order, error) {
	return nil, ctx.Err()
}

func TestOrdersUnavailable(t *testing.T) {
	conn := connectRPC(t, func(s *grpc.Server) {
		shop.RegisterOrdersServer(s, unavailableOrders{})
	})
	api := newTestAPI(t, ordersrpc.Client{RPC: shop.NewOrdersClient(conn)})
	require.Contains(t, request(t, api, "GET", base, "", 503), "SERVICE_UNAVAILABLE")
}

type unavailableOrders struct{ shop.UnimplementedOrdersServer }

func (unavailableOrders) ListOrders(context.Context, *shop.ListOrdersRequest) (*shop.ListOrdersResponse, error) {
	return nil, status.Error(codes.Unavailable, "orders unavailable")
}

func TestRequestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("GET", base, nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	client := newTestAPI(t, failingService{})
	req.Header.Set("Authorization", "Bearer "+client.token)
	client.ServeHTTP(rec, req)
	require.Equal(t, 500, rec.Code)
	require.JSONEq(t, `{"error":"internal server error","code":"INTERNAL_ERROR"}`, rec.Body.String())
}

func TestRoutingErrors(t *testing.T) {
	router := newTestAPI(t, nil)
	require.JSONEq(t, `{"code":"ROUTE_NOT_FOUND","error":"route not found"}`,
		request(t, router, "GET", "/api/v1/missing", "", 404))
	req := httptest.NewRequest("DELETE", "/health", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, 405, rec.Code)
	require.Equal(t, "GET", rec.Header().Get("Allow"))
	require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
	require.JSONEq(t, `{"code":"METHOD_NOT_ALLOWED","error":"method not allowed"}`, rec.Body.String())
}

func TestRejectUntrustedPrices(t *testing.T) {
	router := newTestAPI(t, nil)
	for _, item := range []string{
		`{"name":"Keyboard","quantity":2,"price":1}`,
		`{"name":"Unknown","quantity":1,"price":150000}`,
	} {
		body := request(t, router, "POST", base, `{"items":[`+item+`]}`, 400)
		require.Contains(t, body, "INVALID_ORDER")
	}
	require.JSONEq(t, "[]", request(t, router, "GET", base, "", 200))
}

func TestSwaggerContract(t *testing.T) {
	public := testAPI{Handler: handler.NewGateway(nil, slog.Default(), handler.Gateway{})}
	var full spec.Swagger
	body := request(t, public, "GET", "/swagger/doc.json", "", 200)
	require.NoError(t, json.Unmarshal([]byte(body), &full))
	require.Len(t, full.Paths.Paths, 9)
	require.Contains(t, full.SecurityDefinitions, "Bearer")
	require.NotNil(t, full.Paths.Paths["/api/v1/auth/token"].Post)
	require.NotNil(t, full.Paths.Paths["/health"].Get)
	for _, path := range []string{base, base + "/{id}", base + "/{id}/history", "/api/v1/catalog", "/api/v1/cart"} {
		op := full.Paths.Paths[path].Get
		require.NotNil(t, op, path)
		require.NotEmpty(t, op.Security, path)
		require.Contains(t, op.Responses.StatusCodeResponses, 401, path)
	}
	update := full.Paths.Paths[base+"/{id}/status"].Patch
	require.NotNil(t, update)
	require.NotEmpty(t, update.Security)
	for _, code := range []int{401, 403, 409} {
		require.Contains(t, update.Responses.StatusCodeResponses, code)
	}
	create := full.Paths.Paths[base].Post
	require.NotNil(t, create)
	require.NotEmpty(t, create.Security)
	var hasKey bool
	for _, param := range create.Parameters {
		if param.Name == "Idempotency-Key" && param.In == "header" && !param.Required {
			hasKey = true
		}
	}
	require.True(t, hasKey)
	for _, code := range []int{400, 401, 403, 409, 503} {
		require.Contains(t, create.Responses.StatusCodeResponses, code)
	}
	cart := full.Paths.Paths["/api/v1/cart"]
	for _, op := range []*spec.Operation{cart.Get, cart.Delete, full.Paths.Paths["/api/v1/cart/items/{id}"].Put} {
		require.NotNil(t, op)
		require.NotEmpty(t, op.Security)
		require.Contains(t, op.Responses.StatusCodeResponses, 401)
		require.Equal(t, "#/definitions/handler.cartResponse", op.Responses.StatusCodeResponses[200].Schema.Ref.String())
	}
	snapshot := full.Definitions["handler.cartResponse"]
	require.Contains(t, snapshot.Required, "items")
	require.Nil(t, snapshot.Properties["items"].MinItems)
	items := full.Definitions["order.CreateOrderInput"].Properties["items"]
	require.NotNil(t, items.MinItems)
	require.EqualValues(t, 1, *items.MinItems)
}

func TestIdempotencyKey(t *testing.T) {
	api := newTestAPI(t, nil)
	const body = `{"items":[{"name":"Keyboard","quantity":2,"price":150000}]}`
	for _, keys := range [][]string{{""}, {"a b"}, {"a,b"}, {"a", "b"}, {strings.Repeat("a", 129)}} {
		require.Contains(t, request(t, api, "POST", base, body, 400, keys...), "INVALID_IDEMPOTENCY_KEY")
	}
	key := strings.Repeat("k", 128)
	require.Contains(t, request(t, api, "POST", base, strings.Replace(body, "150000", "1", 1), 400, key), "INVALID_ORDER")
	original := request(t, api, "POST", base, body, 201, key)
	require.NotContains(t, original, key)
	require.JSONEq(t, original, request(t, api, "POST", base, "  "+body, 201, key))
	require.Contains(t, request(t, api, "POST", base, strings.Replace(body, "2", "3", 1), 409, key), "IDEMPOTENCY_CONFLICT")
	require.JSONEq(t, "["+original+"]", request(t, api, "GET", base, "", 200))
	request(t, api, "POST", base, body, 201, "next-1")
	request(t, api, "POST", base, body, 201)
	request(t, api, "POST", base, body, 201)
}
