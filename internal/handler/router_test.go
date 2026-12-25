package handler_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "example.com/order-service/docs"
	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/repository/memory"
	"example.com/order-service/internal/service"
	"github.com/stretchr/testify/require"
)

const base = "/api/v1/orders"

func request(t *testing.T, router http.Handler, method, path, body string, status int) string {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	require.Equal(t, status, rec.Code, rec.Body.String())
	require.NotEmpty(t, rec.Header().Get("X-Request-ID"))
	require.Contains(t, rec.Header().Get("Content-Type"), "application/json")
	return rec.Body.String()
}

func TestOrderAPI(t *testing.T) {
	router := handler.NewRouter(service.NewOrderService(memory.NewOrderRepository()), slog.Default())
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
	router := handler.NewRouter(service.NewOrderService(memory.NewOrderRepository()), slog.Default())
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

func TestRequestCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("GET", base, nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	handler.NewRouter(failingService{}, slog.Default()).ServeHTTP(rec, req)
	require.Equal(t, 500, rec.Code)
	require.JSONEq(t, `{"error":"internal server error","code":"INTERNAL_ERROR"}`, rec.Body.String())
}

func TestSwaggerContract(t *testing.T) {
	router := handler.NewRouter(service.NewOrderService(memory.NewOrderRepository()), slog.Default())
	var spec struct {
		Paths map[string]map[string]json.RawMessage
	}
	require.NoError(t, json.Unmarshal([]byte(request(t, router, "GET", "/swagger/doc.json", "", 200)), &spec))
	for path, method := range map[string]string{"/health": "get", base: "post", base + "/{id}": "get", base + "/{id}/history": "get", base + "/{id}/status": "patch"} {
		require.Contains(t, spec.Paths[path], method)
	}
	require.Contains(t, spec.Paths[base], "get")
}
