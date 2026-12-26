# Демо сервиса заказов

[Презентация · PDF, 12 слайдов](presentation.pdf) · [Исходный код](../) · [Swagger UI после запуска](http://127.0.0.1:18080/swagger/index.html)

В этом прогоне купили две клавиатуры на 3 000 ₽. При повторной отправке запроса остался один заказ. После перезапуска сохранились его статус и все три события истории.

Команды выполняются по порядку в одной сессии Bash. Нужны Docker с Compose v2.24+, curl, jq и OpenSSL. Для тестов нужен Go 1.25+ с поддержкой `-race`. Ниже приведены ответы из чистого клона `31a8595`. При новом запуске время событий и длительность тестов будут другими.

## 1. Запуск на пустой БД

```bash
git clone --depth 1 --branch final-project https://github.com/thetixious/go-orders.git
cd go-orders
bash scripts/setup.sh
docker compose build
docker compose up -d --wait db
docker compose exec -T db psql -U orders -d orders -Atc \
  "SELECT count(*) FROM pg_tables WHERE schemaname='public'"
```

В схеме `public` до миграций нет таблиц.

```text
0
```

```bash
docker compose run --rm --no-deps migrate
docker compose exec -T db psql -U orders -d orders -Atc \
  'SELECT version FROM schema_migrations ORDER BY version'
docker compose up -d --wait api
docker compose ps --services --status running | sort
curl -fsS --retry 10 --retry-connrefused --retry-delay 1 http://127.0.0.1:18080/health
```

Применились обе миграции. Запустились шлюз, три gRPC-сервиса и две базы PostgreSQL. Вывод сборки и служебные строки Compose опущены.

```text
001_orders
002_idempotency
api
cart
cart-db
catalog
db
orders
{"status":"ok"}
```

## 2. Права доступа

Скрипт [token.sh](../scripts/token.sh) получает JWT через `POST /api/v1/auth/token`. Токен действует 15 минут. Для изменения заказов нужна роль `operator`.

```bash
export BASE=http://127.0.0.1:18080
V1="$BASE/api/v1"
ORDERS="$V1/orders"
TOKEN=$(bash scripts/token.sh operator)
READER=$(bash scripts/token.sh reader)
AUTH="Authorization: Bearer $TOKEN"
JSON="Content-Type: application/json"

curl -sS -w 'HTTP %{http_code}\n' "$ORDERS"
curl -sS -w 'HTTP %{http_code}\n' "$ORDERS" \
  -H "Authorization: Bearer $READER" -H "$JSON" -d '{}'
```

```text
{"error":"valid bearer token required","code":"UNAUTHORIZED"}
HTTP 401
{"error":"operator required","code":"FORBIDDEN"}
HTTP 403
```

## 3. Каталог и корзина

В корзине оператора две клавиатуры. Цена указана в копейках. У второго пользователя корзина пустая.

```bash
curl -fsS -H "$AUTH" "$V1/catalog" | jq .
curl -fsS -X PUT "$V1/cart/items/1" -H "$AUTH" -H "$JSON" \
  -d '{"quantity":2}' | jq .
CART=$(curl -fsS -H "$AUTH" "$V1/cart")
curl -fsS -H "Authorization: Bearer $READER" "$V1/cart" | jq .
```

```text
[
  {
    "id": 1,
    "name": "Keyboard",
    "price": 150000
  },
  {
    "id": 2,
    "name": "Mouse",
    "price": 23000
  },
  {
    "id": 3,
    "name": "Headphones",
    "price": 95000
  }
]
{
  "items": [
    {
      "name": "Keyboard",
      "quantity": 2,
      "price": 150000
    }
  ]
}
{
  "items": []
}
```

## 4. Подмена цены

Orders проверяет цену в Catalog. После попытки купить клавиатуру за копейку в базе по-прежнему ноль заказов.

```bash
FAKE=$(jq -c '.items[0].price = 1' <<< "$CART")
curl -sS -w 'HTTP %{http_code}\n' "$ORDERS" -H "$AUTH" -H "$JSON" -d "$FAKE"
curl -fsS "$ORDERS" -H "$AUTH" | jq length
```

```text
{"error":"invalid order","code":"INVALID_ORDER"}
HTTP 400
0
```

## 5. Создание заказа

Две клавиатуры по 1 500 ₽ дают 3 000 ₽. Для одной покупки генерируем ключ один раз.

```bash
KEY=$(openssl rand -hex 16)
BUY="Idempotency-Key: $KEY"
ORDER=$(curl -fsS "$ORDERS" -H "$AUTH" -H "$JSON" -H "$BUY" -d "$CART")
jq . <<< "$ORDER"
ID=$(jq -er .id <<< "$ORDER")
URL="$ORDERS/$ID"
```

```text
{
  "id": 1,
  "items": [
    {
      "name": "Keyboard",
      "quantity": 2,
      "price": 150000
    }
  ],
  "total_price": 300000,
  "status": "new",
  "created_at": "2026-12-26T20:13:57.611303Z"
}
```

## 6. Повтор запроса и конфликт ключа

Повтор с тем же ключом возвращает тот же ID. Для трёх клавиатур под тем же ключом сервер возвращает `409`. В списке один заказ, в истории одно событие. Без ключа каждый успешный POST создаёт новую покупку.

```bash
curl -sS -w 'HTTP %{http_code}\n' "$ORDERS" -H "$AUTH" -H "$JSON" -H "$BUY" -d "$CART"
OTHER=$(jq -c '.items[0].quantity = 3' <<< "$CART")
curl -sS -w 'HTTP %{http_code}\n' "$ORDERS" -H "$AUTH" -H "$JSON" -H "$BUY" -d "$OTHER"
curl -fsS "$ORDERS" -H "$AUTH" | jq 'map({id, status, total_price})'
curl -fsS "$URL/history" -H "$AUTH" | jq 'map(.status)'
```

```text
{"id":1,"items":[{"name":"Keyboard","quantity":2,"price":150000}],"total_price":300000,"status":"new","created_at":"2026-12-26T20:13:57.611303Z"}
HTTP 201
{"error":"key already used for different items","code":"IDEMPOTENCY_CONFLICT"}
HTTP 409
[
  {
    "id": 1,
    "status": "new",
    "total_price": 300000
  }
]
[
  "new"
]
```

## 7. Переходы статусов и история

После очистки корзины товар остаётся в заказе. Каждая успешная смена статуса добавляет событие в историю.

```bash
curl -fsS -X DELETE "$V1/cart" -H "$AUTH" | jq .
curl -fsS "$URL" -H "$AUTH" | jq '{id, items, status}'
for state in processing completed; do
  curl -fsS -X PATCH "$URL/status" -H "$AUTH" -H "$JSON" \
    -d "$(jq -nc --arg s "$state" '{status:$s}')" | jq -c '{id,status}'
done
curl -fsS "$URL/history" -H "$AUTH" | jq .
```

```text
{
  "items": []
}
{
  "id": 1,
  "items": [
    {
      "name": "Keyboard",
      "quantity": 2,
      "price": 150000
    }
  ],
  "status": "new"
}
{"id":1,"status":"processing"}
{"id":1,"status":"completed"}
[
  {
    "status": "new",
    "changed_at": "2026-12-26T20:13:57.611303Z"
  },
  {
    "status": "processing",
    "changed_at": "2026-12-26T20:13:57.754458Z"
  },
  {
    "status": "completed",
    "changed_at": "2026-12-26T20:13:57.782632Z"
  }
]
```

## 8. Попытка отменить завершённый заказ

Код `INVALID_STATUS_TRANSITION` отличает ошибку перехода от конфликта ключа. Сравниваем все поля заказа и истории, включая время.

```bash
snapshot() {
  curl -fsS -H "$AUTH" "$URL" | jq -ceS .
  curl -fsS -H "$AUTH" "$URL/history" | jq -ceS .
}
BEFORE=$(snapshot)
curl -sS -w 'HTTP %{http_code}\n' -X PATCH "$URL/status" -H "$AUTH" -H "$JSON" \
  -d '{"status":"cancelled"}'
test "$BEFORE" = "$(snapshot)" && echo "Заказ и история совпадают"
```

```text
{"error":"status transition is not allowed","code":"INVALID_STATUS_TRANSITION"}
HTTP 409
Заказ и история совпадают
```

## 9. Остановка и перезапуск

Compose посылает SIGTERM. Шлюз завершает HTTP-запросы, Orders закрывает пул БД. При повторе покупки вернулся прежний ID с актуальным статусом `completed`.

```bash
docker compose stop api orders
docker compose logs --no-log-prefix api orders | jq -r \
  'select(.msg=="HTTP server stopped" or .msg=="database pool closed") | .msg'
docker compose up -d --wait --no-deps orders
docker compose up -d --no-deps api
curl -fsS --retry 10 --retry-connrefused --retry-delay 1 "$BASE/health"
curl -fsS "$ORDERS" -H "$AUTH" -H "$JSON" -H "$BUY" -d "$CART" | jq '{id,status}'
test "$BEFORE" = "$(snapshot)" && echo "После перезапуска заказ и история совпадают"
curl -fsS -H "$AUTH" "$ORDERS" | jq length
```

```text
database pool closed
HTTP server stopped
{"status":"ok"}
{
  "id": 1,
  "status": "completed"
}
После перезапуска заказ и история совпадают
1
```

## 10. Вызовы gRPC

В логах видны методы из [трёх proto-контрактов](../proto/shop/v1). Шлюз вызывает Orders, Cart и Catalog. При новой покупке Orders дополнительно проверяет цены через Catalog.

```bash
docker compose logs --no-log-prefix orders catalog cart | \
  jq -r 'select(.msg=="RPC" and .code=="OK") | .method' | sort -u
```

```text
/shop.v1.Cart/ClearCart
/shop.v1.Cart/GetCart
/shop.v1.Cart/SetItem
/shop.v1.Catalog/GetProduct
/shop.v1.Catalog/ListProducts
/shop.v1.Orders/CreateOrder
/shop.v1.Orders/GetOrder
/shop.v1.Orders/History
/shop.v1.Orders/ListOrders
/shop.v1.Orders/UpdateStatus
```

## 11. Тесты

Модульные тесты проверяют расчёт суммы и переходы. HTTP-тесты проверяют маршруты и ошибки. Интеграционные тесты используют отдельную БД PostgreSQL для проверки миграций, отката и конкурентных запросов. В выводе оставлены пакеты с тестами.

```bash
docker compose up -d --wait test-db
. ./.env
export TEST_DATABASE_URL="postgres://orders:$POSTGRES_PASSWORD@$(docker compose port test-db 5432)/orders_test?sslmode=disable"
go test -race -count=1 ./...
```

```text
ok  	example.com/order-service/internal/handler	2.523s
ok  	example.com/order-service/internal/repository/postgres	2.608s
ok  	example.com/order-service/internal/service	2.013s
```

## Завершение

Команда останавливает контейнеры и сохраняет тома PostgreSQL.

```bash
docker compose --profile test down
```
