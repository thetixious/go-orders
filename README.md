# Сервис заказов на Go

REST API рассчитывает стоимость заказа и хранит историю статусов в PostgreSQL. Финальная версия сохраняет контракт КР №1. После перезапуска API можно получить тот же заказ по ID.

## Запуск из чистого клона

Нужны Docker с Compose v2.24+, Bash, OpenSSL и curl. Для команд демо нужен jq, для тестов на хосте нужен Go 1.25+ (проверено с 1.26). Образ собирается с Go 1.26, БД работает на PostgreSQL 16. Выполняйте блоки в Bash из корня клона.

```bash
git clone --branch final-project https://github.com/thetixious/go-orders.git
cd go-orders
# Только при первом запуске. Сохраните .env для повторных запусков с тем же томом.
if [ ! -f .env ]; then
  (umask 077
   { echo "COMPOSE_PROJECT_NAME=orders-$(openssl rand -hex 4)"
   echo "POSTGRES_PASSWORD=$(openssl rand -hex 24)"; } > .env)
fi
docker compose up -d --build api
docker compose logs migrate api
curl --retry 10 --retry-connrefused --retry-delay 1 -i http://localhost:18080/health
```

Compose ждёт готовности БД, применяет миграции и запускает API. В логе мигратора появится сообщение об успешном завершении, в ответе health будет `{"status":"ok"}`. Первый запуск создаёт отдельный том для этого клона. Имя проекта и пароль хранятся в локальном `.env`. Для следующей репетиции на пустой базе остановите контейнеры и задайте новое имя проекта в `.env`. Сохраните прежнее имя для доступа к прежнему тому.

- [Swagger UI](http://localhost:18080/swagger/index.html) и [Swagger JSON](http://localhost:18080/swagger/doc.json).
- [Сценарий демо](scripts/demo.sh) создаёт заказ и перезапускает только контейнер API. Весь сценарий выполняется командой `bash scripts/demo.sh`.
- Для остановки выполните `docker compose --profile test down`. Именованный том сохраняет данные.

## Демо вручную

Для показа миграций по шагам вместо общего запуска выполните на новом проекте:

```bash
docker compose up -d --wait db
docker compose build api
docker compose run --rm migrate
docker compose up -d --no-deps api
```

Откройте Swagger UI и выполните команды в одном терминале. В ответе POST будут статус `new` и сумма `300000`.

```bash
BASE=http://localhost:18080
ORDERS="$BASE/api/v1/orders"
curl -i "$BASE/health"
created=$(curl -fsS "$ORDERS" -H 'Content-Type: application/json' \
  -d '{"items":[{"name":"Keyboard","quantity":2,"price":150000}]}')
echo "$created" | jq .
ID=$(echo "$created" | jq -er .id)
curl -i "$ORDERS"
curl -i "$ORDERS/$ID"
curl -i -X PATCH "$ORDERS/$ID/status" -H 'Content-Type: application/json' -d '{"status":"processing"}'
curl -i -X PATCH "$ORDERS/$ID/status" -H 'Content-Type: application/json' -d '{"status":"completed"}'
curl -i "$ORDERS/$ID/history"
curl -i -X PATCH "$ORDERS/$ID/status" -H 'Content-Type: application/json' -d '{"status":"cancelled"}'
curl -i "$ORDERS/$ID/history"
```

После `409 INVALID_STATUS_TRANSITION` история по-прежнему содержит три события. Остановка через Compose посылает SIGTERM. При локальном запуске бинарника нажмите Ctrl+C один раз.

```bash
docker compose stop api
docker compose logs --tail=3 api
docker compose start api
curl --retry 10 --retry-connrefused --retry-delay 1 -fsS "$BASE/health"
curl -i "$ORDERS/$ID"
curl -i "$ORDERS/$ID/history"
```

## Тесты

```bash
go test -count=1 ./internal/service ./internal/handler
docker compose up -d --wait test-db
. ./.env
export TEST_DATABASE_URL="postgres://orders:$POSTGRES_PASSWORD@127.0.0.1:${TEST_DB_PORT:-55433}/orders_test?sslmode=disable"
go test -v -count=1 ./internal/repository/postgres
go test -race -count=1 ./...
go vet ./...
go build ./...
```

Без `TEST_DATABASE_URL` Go пропускает интеграционные тесты. Контейнер `test-db` хранит временную БД `orders_test` в памяти. Каждый тест создаёт отдельную схему, применяет миграции и удаляет свою схему при завершении.

- [TestUpdateStatus](internal/service/order_service_test.go) проверяет таблицу разрешённых и запрещённых переходов.
- [TestOrderAPI](internal/handler/router_test.go) выполняет HTTP-запросы через httptest и сверяет ответы, включая историю после ошибки 409.
- [TestRollback](internal/repository/postgres/order_repository_test.go) запрещает запись события через временный CHECK. Тест проверяет откат создания и смены статуса. В том же пакете проверяются миграции up/down, чтение связанных строк, отмена контекста и конкурентная запись.

## Настройки и запуск без контейнера API

В [.env.example](.env.example) приведены параметры Compose. Пароль задайте до инициализации тома. Сгенерированная шестнадцатеричная строка подходит для URL без экранирования. Compose публикует порты на 127.0.0.1.

| Переменная | Назначение |
|---|---|
| `COMPOSE_PROJECT_NAME` | Имя проекта Compose, определяет сетевое окружение и том БД |
| `POSTGRES_PASSWORD` | Обязательный пароль локальной БД для Compose |
| `API_PORT` | Порт API на хосте, по умолчанию 18080 |
| `DB_PORT`, `TEST_DB_PORT` | Порты основной и тестовой БД, по умолчанию 55432 и 55433 |
| `DATABASE_URL` | Обязательная строка подключения для приложения и мигратора. В Compose задаётся автоматически |
| `HTTP_ADDR` | Адрес процесса Go, по умолчанию `:8080` |
| `TEST_DATABASE_URL` | Строка подключения к `orders_test` для интеграционных тестов |

Для запуска с Go на хосте остановите контейнер API, если он занимает выбранный порт. Следующие команды используют PostgreSQL из Compose и тот же файл `.env`.

```bash
docker compose up -d --wait db
. ./.env
export DATABASE_URL="postgres://orders:$POSTGRES_PASSWORD@127.0.0.1:${DB_PORT:-55432}/orders?sslmode=disable"
export HTTP_ADDR=":${API_PORT:-18080}"
go build -o bin/order-service ./cmd/api
./bin/order-service migrate up
./bin/order-service
```

Миграции из [migrations](migrations) входят в бинарник. Команда `migrate up` применяет пропущенные версии, таблица `schema_migrations` хранит их имена. Для отката последней версии на одноразовой БД выполните `./bin/order-service migrate down` или `docker compose run --rm migrate migrate down`. Откат версии 001 удаляет таблицы заказов со всеми данными.

## Эндпоинты

| Метод | Путь | Результат |
|---|---|---|
| GET | `/health` | `200 OK`, доступность сервиса |
| POST | `/api/v1/orders` | `201 Created`, новый заказ |
| GET | `/api/v1/orders` | `200 OK`, заказы в порядке создания |
| GET | `/api/v1/orders/{id}` | `200 OK`, заказ по идентификатору |
| PATCH | `/api/v1/orders/{id}/status` | `200 OK`, заказ с обновлённым статусом |
| GET | `/api/v1/orders/{id}/history` | `200 OK`, история статусов от ранних к поздним |

Заказ содержит хотя бы одну позицию. У каждой позиции есть название, положительное целое количество и положительная целая цена в минимальных денежных единицах, например в копейках. Стоимость заказа равна сумме произведений цены на количество. В примере `total_price` равен 300000.

Заказ создаётся со статусом `new`. Из `new` можно перейти в `processing` или `cancelled`, из `processing` — в `completed` или `cancelled`. Статусы `completed` и `cancelled` конечные. История начинается с записи о создании заказа и пополняется при каждом успешном переходе. Временные отметки хранятся в UTC.

### Ошибки

| HTTP-код | Поле `code` | Причина |
|---|---|---|
| 400 | `INVALID_JSON` | Некорректное тело запроса |
| 400 | `INVALID_ID` | Идентификатор не является положительным целым числом |
| 400 | `INVALID_ORDER` | Невалидные позиции или итоговая стоимость вне диапазона `int64` |
| 400 | `INVALID_STATUS` | Неизвестный статус |
| 404 | `ORDER_NOT_FOUND` | Заказ с этим идентификатором отсутствует |
| 409 | `INVALID_STATUS_TRANSITION` | Переход запрещён для текущего статуса |
| 500 | `INTERNAL_ERROR` | Внутренняя ошибка |

```json
{"error":"status transition is not allowed","code":"INVALID_STATUS_TRANSITION"}
```

## Архитектура и хранение данных

- `internal/handler` принимает HTTP-запросы через chi, передаёт `r.Context()` в сервис и переводит ошибки в JSON. В логах slog есть метод, путь, HTTP-код, длительность и идентификатор запроса из заголовка ответа `X-Request-ID`.
- `internal/service` проверяет позиции, считает сумму и проверяет переходы статуса. Интерфейс хранилища задан в `internal/order`. Реализация в памяти нужна для изолированных API-тестов.
- `internal/repository/postgres` передаёт контекст запроса в pgx. Создание заказа, его позиций и события `new` проходит в одной транзакции. Вторая транзакция объединяет смену статуса и добавление события. При ошибке любой записи транзакция откатывается.
- `cmd/api` проверяет соединение и наличие таблицы при старте. Пул допускает до 10 соединений. При SIGINT или SIGTERM сервер прекращает принимать запросы и ждёт активные обработчики до 10 секунд. По истечении срока закрывает соединения HTTP принудительно. Затем приложение закрывает пул.

У заказа `orders.id` две связи один ко многим. В `order_items` ключ `(order_id, position)` сохраняет порядок позиций, а CHECK требует положительных цен и количеств. В `status_history` индекс `(order_id, changed_at, id)` поддерживает выборку истории одного заказа в хронологическом порядке. При равном времени события упорядочиваются по ID.

При конкурентном PATCH репозиторий выполняет `UPDATE orders SET status=$1 WHERE id=$2 AND status=$3`. Последний параметр содержит исходный статус. Если другой запрос уже сменил его, сервис возвращает 409 и пропускает запись истории. Это работает и для разных экземпляров приложения.

Для обновления Swagger после изменения аннотаций выполните `make swagger`. Спецификации находятся в [docs](docs).
