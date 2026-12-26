package handler

import (
	"encoding/json"
	"net/http"
	"strings"

	"example.com/order-service/docs"
	"github.com/go-openapi/spec"
)

// Project the shop contract once per orders-only router. The generated
// document is shared by all routers and must stay intact for shop mode.
func ordersSwagger() http.HandlerFunc {
	info := *docs.SwaggerInfo
	var doc spec.Swagger
	if err := json.Unmarshal([]byte(info.ReadDoc()), &doc); err != nil {
		panic(err)
	}
	doc.SecurityDefinitions = nil
	for path, item := range doc.Paths.Paths {
		if path != "/health" && !strings.HasPrefix(path, "/api/v1/orders") {
			delete(doc.Paths.Paths, path)
			continue
		}
		for _, op := range []*spec.Operation{item.Get, item.Post, item.Patch} {
			if op == nil {
				continue
			}
			op.Security = nil
			delete(op.Responses.StatusCodeResponses, 401)
			delete(op.Responses.StatusCodeResponses, 403)
		}
		if item.Post != nil {
			item.Post.Description = "Для локального режима orders название и цену позиции передаёт клиент."
			delete(item.Post.Responses.StatusCodeResponses, 503)
		}
	}
	for name := range doc.Definitions {
		if strings.HasPrefix(name, "handler.") && name != "handler.errorResponse" && name != "handler.healthResponse" {
			delete(doc.Definitions, name)
		}
	}
	data, err := json.Marshal(doc)
	if err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}
}
