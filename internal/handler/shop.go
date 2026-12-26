package handler

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	shop "example.com/order-service/gen/shop/v1"
	"example.com/order-service/internal/order"
	"github.com/go-chi/chi/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Gateway translates the public HTTP contract to the two private gRPC contracts.
type Gateway struct {
	Access  *Access
	Catalog shop.CatalogClient
	Cart    shop.CartClient
}

type product struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Price int64  `json:"price"`
}

type cartResponse struct {
	Items []order.Item `json:"items" binding:"required"`
}

type setItemInput struct {
	Quantity int32 `json:"quantity" binding:"required" minimum:"1" example:"2"`
}

func (g *Gateway) routes(r chi.Router) {
	r.Get("/api/v1/catalog", g.listProducts)
	r.Get("/api/v1/cart", g.getCart)
	r.Put("/api/v1/cart/items/{id}", g.setItem)
	r.Delete("/api/v1/cart", g.clearCart)
}

func rpcFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch status.Code(err) {
	case codes.InvalidArgument:
		writeError(w, 400, "INVALID_ITEM", "invalid product or quantity")
	case codes.NotFound:
		writeError(w, 404, "PRODUCT_NOT_FOUND", "product not found")
	default:
		slog.ErrorContext(r.Context(), "upstream RPC failed", "code", status.Code(err).String(), "path", r.URL.Path)
		writeError(w, 503, "SERVICE_UNAVAILABLE", "shop service unavailable")
	}
}

// listProducts godoc
// @Summary Товары каталога и цены в минимальных единицах
// @Tags catalog
// @Security Bearer
// @Produce json
// @Success 200 {array} product
// @Failure 401,503 {object} errorResponse
// @Router /api/v1/catalog [get]
func (g *Gateway) listProducts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	list, err := g.Catalog.ListProducts(ctx, &shop.ListProductsRequest{})
	if err != nil {
		rpcFailure(w, r, err)
		return
	}
	products := make([]product, 0, len(list.Products))
	for _, p := range list.Products {
		products = append(products, product{ID: p.Id, Name: p.Name, Price: p.Price})
	}
	writeJSON(w, 200, products)
}

// The original POST contract identifies items by name. Check every quoted
// price against one catalog snapshot before starting the order transaction.
func (g *Gateway) checkPrices(ctx context.Context, items []order.Item) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	list, err := g.Catalog.ListProducts(ctx, &shop.ListProductsRequest{})
	if err != nil {
		return err
	}
	prices := make(map[string]int64, len(list.Products))
	for _, p := range list.Products {
		prices[p.Name] = p.Price
	}
	for _, item := range items {
		if price, ok := prices[item.Name]; !ok || price != item.Price {
			return order.ErrInvalidOrder
		}
	}
	return nil
}

func owner(r *http.Request) string { return r.Context().Value(principalKey{}).(string) }

// getCart godoc
// @Summary Получить корзину. Непустую корзину можно передать в POST /api/v1/orders.
// @Tags cart
// @Security Bearer
// @Produce json
// @Success 200 {object} cartResponse
// @Failure 401,503 {object} errorResponse
// @Router /api/v1/cart [get]
func (g *Gateway) getCart(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	cart, err := g.Cart.GetCart(ctx, &shop.GetCartRequest{Owner: owner(r)})
	sendCart(w, r, cart, err)
}

// setItem godoc
// @Summary Задать количество товара в своей корзине
// @Description ID товара берётся из каталога. Повторный PUT устанавливает количество заново.
// @Tags cart
// @Security Bearer
// @Accept json
// @Produce json
// @Param id path int true "ID товара" minimum(1) Format(int64)
// @Param item body setItemInput true "Количество"
// @Success 200 {object} cartResponse
// @Failure 400,401,404,503 {object} errorResponse
// @Router /api/v1/cart/items/{id} [put]
func (g *Gateway) setItem(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, 400, "INVALID_ID", "positive product ID required")
		return
	}
	var input setItemInput
	if !readJSON(w, r, &input) {
		return
	}
	if input.Quantity <= 0 {
		writeError(w, 400, "INVALID_ITEM", "invalid product or quantity")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	p, err := g.Catalog.GetProduct(ctx, &shop.GetProductRequest{Id: id})
	if err != nil {
		rpcFailure(w, r, err)
		return
	}
	cart, err := g.Cart.SetItem(ctx, &shop.SetItemRequest{Owner: owner(r), Product: p, Quantity: input.Quantity})
	sendCart(w, r, cart, err)
}

// clearCart godoc
// @Summary Очистить свою корзину
// @Tags cart
// @Security Bearer
// @Produce json
// @Success 200 {object} cartResponse
// @Failure 401,503 {object} errorResponse
// @Router /api/v1/cart [delete]
func (g *Gateway) clearCart(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	cart, err := g.Cart.ClearCart(ctx, &shop.ClearCartRequest{Owner: owner(r)})
	sendCart(w, r, cart, err)
}

func sendCart(w http.ResponseWriter, r *http.Request, cart *shop.CartSnapshot, err error) {
	if err != nil {
		rpcFailure(w, r, err)
		return
	}
	items := make([]order.Item, 0, len(cart.Items))
	for _, item := range cart.Items {
		items = append(items, order.Item{Name: item.Product.Name, Price: item.Product.Price, Quantity: int(item.Quantity)})
	}
	writeJSON(w, 200, cartResponse{Items: items})
}
