# Сервис заказов на Go

**[Презентация проекта (PDF)](defense/presentation.pdf)**

REST API создаёт заказы, проверяет цены и хранит историю статусов в PostgreSQL.

## Запуск

Нужны Docker с Compose v2.24+, Bash, OpenSSL, curl и jq.

```bash
git clone --branch final-project https://github.com/thetixious/go-orders.git
cd go-orders
bash scripts/setup.sh
docker compose up -d --build --wait api
curl --retry 10 --retry-connrefused --retry-delay 1 -fsS http://127.0.0.1:18080/health
```

[Swagger UI](http://127.0.0.1:18080/swagger/index.html) · [Запросы curl и ожидаемые ответы](docs/demo-curl.md)

Скрипт создаёт `.env` с ключом JWT, паролями пользователей и двух БД. Порты и имена переменных — в [.env.example](.env.example). Compose задаёт адреса gRPC и подключения к БД, применяет [миграции](migrations) перед запуском Orders. Версия 002 добавляет ключ к заказам. Для остановки с сохранением данных выполни `docker compose down`.

## Проверка

```bash
bash scripts/demo-shop.sh
bash scripts/demo.sh
```

Первый сценарий требует пустой корзины оператора и проверяет права, подмену цены и повтор покупки. Второй проверяет статусы и историю после перезапуска шлюза и Orders.

Для Swagger получи токен командой `bash scripts/token.sh operator` и введи `Bearer <токен>` в Authorize. Токен действует 15 минут. Обе роли читают заказы и управляют своими корзинами. Создавать заказы и менять статус может только `operator`.

Для одной покупки передавай один `Idempotency-Key` в `POST /api/v1/orders`. Повтор с теми же позициями в том же порядке возвращает `201` и текущий заказ. Другой состав с тем же ключом даёт `409 IDEMPOTENCY_CONFLICT`. Без заголовка каждый успешный POST создаёт заказ. Очистка корзины выполняется отдельно.

## Архитектура

HTTP-шлюз проверяет JWT и вызывает три сервиса по [gRPC](proto/shop/v1). Orders сверяет цены с Catalog и записывает заказ, позиции и историю одной транзакцией. Cart хранит выбор пользователя в отдельной БД. Изменения корзины и недоступность каталога не мешают читать оформленные заказы.

## Тесты

Нужен Go 1.25+ с поддержкой `-race`. Без `TEST_DATABASE_URL` тесты с PostgreSQL пропускаются.

```bash
docker compose up -d --wait test-db
. ./.env
export TEST_DATABASE_URL="postgres://orders:$POSTGRES_PASSWORD@$(docker compose port test-db 5432)/orders_test?sslmode=disable"
go test -race -count=1 ./...
go vet ./...
go build ./...
```
