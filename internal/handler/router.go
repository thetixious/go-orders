package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"example.com/order-service/internal/order"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	httpSwagger "github.com/swaggo/http-swagger/v2"
)

type OrderService interface {
	Create(ctx context.Context, input order.CreateOrderInput) (order.Order, error)
	GetByID(ctx context.Context, id int64) (order.Order, error)
	List(ctx context.Context) ([]order.Order, error)
	UpdateStatus(ctx context.Context, id int64, status order.Status) (order.Order, error)
	History(ctx context.Context, id int64) ([]order.StatusChange, error)
}

type Handler struct {
	gateway *Gateway
	service OrderService
	logger  *slog.Logger
}

func NewRouter(service OrderService, logger *slog.Logger) http.Handler {
	return newRouter(service, logger, nil)
}

// NewGateway protects all business routes. Health, Swagger and login remain public.
func NewGateway(service OrderService, logger *slog.Logger, gateway Gateway) http.Handler {
	return newRouter(service, logger, &gateway)
}

func newRouter(service OrderService, logger *slog.Logger, gateway *Gateway) http.Handler {
	h := &Handler{service: service, logger: logger, gateway: gateway}
	router := chi.NewRouter()
	router.Use(middleware.RequestID)
	router.Use(requestLoggingMiddleware(logger))
	router.Use(recoveryMiddleware(logger))

	router.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "ROUTE_NOT_FOUND", "route not found")
	})
	router.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
			if router.Match(chi.NewRouteContext(), method, r.URL.Path) {
				w.Header().Add("Allow", method)
			}
		}
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed")
	})

	router.Get("/health", h.health)
	router.Get("/swagger/*", httpSwagger.Handler(httpSwagger.URL("/swagger/doc.json")))
	if gateway != nil {
		router.Post("/api/v1/auth/token", gateway.Access.token)
	} else {
		router.Get("/swagger/doc.json", ordersSwagger())
	}
	router.Group(func(api chi.Router) {
		if gateway != nil {
			api.Use(gateway.Access.authorize)
			gateway.routes(api)
		}
		api.Route("/api/v1/orders", func(r chi.Router) {
			write := r
			if gateway != nil {
				write = r.With(requireOperator)
			}
			write.Post("/", h.createOrder)
			r.Get("/", h.listOrders)
			r.Get("/{id}", h.getOrder)
			write.Patch("/{id}/status", h.updateStatus)
			r.Get("/{id}/history", h.orderHistory)
		})
	})

	return router
}

type healthResponse struct {
	Status string `json:"status" example:"ok"`
}

// health godoc
// @Summary Проверить доступность сервиса
// @Tags health
// @Produce json
// @Success 200 {object} healthResponse
// @Failure 500 {object} errorResponse "Внутренняя ошибка"
// @Router /health [get]
func (h *Handler) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok"})
}

// createOrder godoc
// @Summary Создать заказ
// @Description В режиме shop укажите название и цену из каталога. При расхождении сервер отклонит весь заказ.
// @Failure 503 {object} errorResponse "Каталог недоступен"
// @Tags orders
// @Security Bearer
// @Failure 401 {object} errorResponse
// @Accept json
// @Produce json
// @Param order body order.CreateOrderInput true "Позиции заказа"
// @Success 201 {object} order.Order
// @Failure 400 {object} errorResponse "Некорректный JSON, позиция или сумма заказа"
// @Failure 500 {object} errorResponse "Внутренняя ошибка"
// @Failure 403 {object} errorResponse
// @Router /api/v1/orders [post]
func (h *Handler) createOrder(w http.ResponseWriter, r *http.Request) {
	var input order.CreateOrderInput
	if !readJSON(w, r, &input) {
		return
	}

	if h.gateway != nil && len(input.Items) > 0 {
		if err := h.gateway.checkPrices(r.Context(), input.Items); err != nil {
			if errors.Is(err, order.ErrInvalidOrder) {
				writeError(w, http.StatusBadRequest, "INVALID_ORDER", "item name or price does not match catalog")
			} else {
				rpcFailure(w, r, err)
			}
			return
		}
	}

	value, err := h.service.Create(r.Context(), input)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, value)
}

// listOrders godoc
// @Summary Получить список заказов
// @Tags orders
// @Security Bearer
// @Failure 401 {object} errorResponse
// @Produce json
// @Success 200 {array} order.Order
// @Failure 500 {object} errorResponse "Внутренняя ошибка"
// @Router /api/v1/orders [get]
func (h *Handler) listOrders(w http.ResponseWriter, r *http.Request) {
	values, err := h.service.List(r.Context())
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, values)
}

// getOrder godoc
// @Summary Получить заказ по идентификатору
// @Tags orders
// @Security Bearer
// @Failure 401 {object} errorResponse
// @Produce json
// @Param id path int true "Идентификатор заказа" minimum(1) Format(int64)
// @Success 200 {object} order.Order
// @Failure 400 {object} errorResponse "Некорректный идентификатор"
// @Failure 404 {object} errorResponse "Заказ не найден"
// @Failure 500 {object} errorResponse "Внутренняя ошибка"
// @Router /api/v1/orders/{id} [get]
func (h *Handler) getOrder(w http.ResponseWriter, r *http.Request) {
	id, ok := readOrderID(w, r)
	if !ok {
		return
	}

	value, err := h.service.GetByID(r.Context(), id)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, value)
}

// updateStatus godoc
// @Summary Изменить статус заказа
// @Description new → processing или cancelled. processing → completed или cancelled.
// @Tags orders
// @Security Bearer
// @Failure 401 {object} errorResponse
// @Accept json
// @Produce json
// @Param id path int true "Идентификатор заказа" minimum(1) Format(int64)
// @Param status body order.UpdateStatusInput true "Новый статус заказа"
// @Success 200 {object} order.Order
// @Failure 400 {object} errorResponse "Некорректный идентификатор, JSON или неизвестный статус"
// @Failure 404 {object} errorResponse "Заказ не найден"
// @Failure 409 {object} errorResponse "Переход статуса запрещён"
// @Failure 500 {object} errorResponse "Внутренняя ошибка"
// @Failure 403 {object} errorResponse
// @Router /api/v1/orders/{id}/status [patch]
func (h *Handler) updateStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := readOrderID(w, r)
	if !ok {
		return
	}
	var input order.UpdateStatusInput
	if !readJSON(w, r, &input) {
		return
	}

	value, err := h.service.UpdateStatus(r.Context(), id, input.Status)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, value)
}

// orderHistory godoc
// @Summary Получить историю статусов заказа
// @Description Возвращает записи от ранних к поздним, начиная с присвоения статуса new.
// @Tags orders
// @Security Bearer
// @Failure 401 {object} errorResponse
// @Produce json
// @Param id path int true "Идентификатор заказа" minimum(1) Format(int64)
// @Success 200 {array} order.StatusChange
// @Failure 400 {object} errorResponse "Некорректный идентификатор"
// @Failure 404 {object} errorResponse "Заказ не найден"
// @Failure 500 {object} errorResponse "Внутренняя ошибка"
// @Router /api/v1/orders/{id}/history [get]
func (h *Handler) orderHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := readOrderID(w, r)
	if !ok {
		return
	}

	history, err := h.service.History(r.Context(), id)
	if err != nil {
		h.writeServiceError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, history)
}

func readJSON(w http.ResponseWriter, r *http.Request, dest any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dest); err == nil {
		var extra json.RawMessage
		if errors.Is(decoder.Decode(&extra), io.EOF) {
			return true
		}
	}
	writeError(w, http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body")
	return false
}

func readOrderID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "INVALID_ID", "order ID must be a positive integer")
		return 0, false
	}
	return id, true
}

func (h *Handler) writeServiceError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, order.ErrInvalidOrder):
		writeError(w, http.StatusBadRequest, "INVALID_ORDER", "invalid order")
	case errors.Is(err, order.ErrInvalidStatus):
		writeError(w, http.StatusBadRequest, "INVALID_STATUS", "unknown order status")
	case errors.Is(err, order.ErrOrderNotFound):
		writeError(w, http.StatusNotFound, "ORDER_NOT_FOUND", "order not found")
	case errors.Is(err, order.ErrInvalidStatusTransition):
		writeError(w, http.StatusConflict, "INVALID_STATUS_TRANSITION", "status transition is not allowed")
	default:
		h.logger.ErrorContext(r.Context(), "order operation failed",
			slog.String("request_id", middleware.GetReqID(r.Context())),
			slog.Any("error", err),
		)
		writeInternalError(w)
	}
}

type errorResponse struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func writeInternalError(w http.ResponseWriter) {
	writeError(w, http.StatusInternalServerError, "INTERNAL_ERROR", "internal server error")
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorResponse{Error: message, Code: code})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
