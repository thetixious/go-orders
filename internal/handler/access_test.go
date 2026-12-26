package handler_test

import (
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	shop "example.com/order-service/gen/shop/v1"
	"example.com/order-service/internal/catalog"
	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/repository/memory"
	"example.com/order-service/internal/service"
	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
)

func TestGatewayAuthorization(t *testing.T) {
	key := strings.Repeat("k", 32)
	opPass, readPass := strings.Repeat("a", 32), strings.Repeat("b", 32)
	access, err := handler.NewAccess(key, opPass, readPass)
	require.NoError(t, err)
	catalogConn := connectRPC(t, func(s *grpc.Server) { shop.RegisterCatalogServer(s, &catalog.Server{}) })
	router := handler.NewGateway(service.NewOrderService(memory.NewOrderRepository()), slog.Default(), handler.Gateway{Access: access, Catalog: shop.NewCatalogClient(catalogConn)})
	call := func(method, path, body, token string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, r)
		require.Equal(t, want, rec.Code, rec.Body.String())
		require.NotEmpty(t, rec.Header().Get("X-Request-ID"))
		return rec.Body.String()
	}
	login := func(name, password string) string {
		t.Helper()
		var reply struct {
			AccessToken string `json:"access_token"`
		}
		credentials, err := json.Marshal(map[string]string{"username": name, "password": password})
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal([]byte(call("POST", "/api/v1/auth/token", string(credentials), "", 200)), &reply))
		require.NotEmpty(t, reply.AccessToken)
		return reply.AccessToken
	}
	call("GET", "/health", "", "", 200)
	call("POST", "/api/v1/auth/token", `{"username":"operator","password":"wrong"}`, "", 401)
	const orders = "/api/v1/orders"
	for _, path := range []string{orders, orders + "/1", orders + "/1/history", "/api/v1/catalog", "/api/v1/cart"} {
		call("GET", path, "", "", 401)
	}
	call("PUT", "/api/v1/cart/items/1", "", "", 401)
	call("DELETE", "/api/v1/cart", "", "", 401)
	call("PATCH", orders+"/1/status", "", "", 401)
	call("POST", orders, "", "", 401)
	viewer := login("reader", readPass)
	call("GET", orders, "", viewer, 200)
	call("POST", orders, "{}", viewer, 403)
	call("PATCH", orders+"/1/status", "{}", viewer, 403)
	token := login("operator", opPass)
	call("POST", orders, `{"items":[{"name":"Keyboard","quantity":2,"price":150000}]}`, token, 201)
	call("PATCH", orders+"/1/status", `{"status":"processing"}`, token, 200)
	call("GET", orders+"/1/history", "", viewer, 200)
	call("GET", orders, "", token+"broken", 401)
	for _, expiration := range []*jwt.NumericDate{nil, jwt.NewNumericDate(time.Now().Add(-time.Minute))} {
		claims := jwt.RegisteredClaims{Issuer: "orders-api", Subject: "operator", Audience: jwt.ClaimStrings{"orders"}, ExpiresAt: expiration}
		invalid, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(key))
		require.NoError(t, err)
		call("GET", orders, "", invalid, 401)
	}
}

func TestAccessConfiguration(t *testing.T) {
	_, err := handler.NewAccess("", "", "")
	require.Error(t, err)
	same := strings.Repeat("a", 40)
	_, err = handler.NewAccess(same, same, same)
	require.Error(t, err)
}
