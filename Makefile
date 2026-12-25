.PHONY: run build test cover fmt vet check swagger

run:
	go run ./cmd/api

build:
	go build ./...

test:
	go test ./...

cover:
	go test ./... -coverprofile=coverage.out
	go tool cover -func=coverage.out

fmt:
	gofmt -w .

vet:
	go vet ./...

check: fmt vet test build

swagger:
	go run github.com/swaggo/swag/cmd/swag@v1.16.6 init -g main.go -d cmd/api,internal/handler,internal/order --parseInternal -o docs

.PHONY: proto
proto:
	protoc -I proto --go_out=. --go_opt=module=example.com/order-service --go-grpc_out=. --go-grpc_opt=module=example.com/order-service proto/shop/v1/*.proto
