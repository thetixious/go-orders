# Сервис заказов на Go

REST API создаёт заказы, рассчитывает стоимость и хранит историю статусов в PostgreSQL. Клиент может взять состав заказа из личной корзины. В рабочей конфигурации HTTP-шлюз проверяет JWT и вызывает два внутренних сервиса по gRPC.

[Пошаговая проверка через curl](docs/demo-curl.md) включает получение токена, попытку подменить цену, создание заказа, проверку истории и перезапуск API.

## Расширения итогового проекта

- **JWT и роли.** Скрипт [demo-shop.sh](scripts/demo-shop.sh) проверяет отсутствие доступа без токена и запрет записи для reader.
- **Каталог и корзина.** Тот же скрипт выбирает товар, дважды выполняет PUT, проверяет отказ 400 при подмене цены, проверяет две разные корзины, создаёт заказ и читает его после очистки корзины.
- **Шлюз gRPC и proto.** После сценария команда `docker compose logs --tail=8 catalog cart` показывает реальные методы обоих сервисов. Ниже описаны границы ответственности и генерация кода.
- **Docker Compose.** Команда `docker compose ps -a` показывает отдельные процессы и состояние мигратора. Сценарий [demo.sh](scripts/demo.sh) проверяет хранение после перезапуска.

## Запуск из чистого клона

Нужны Docker Desktop с Compose v2.24+, Bash, OpenSSL, curl и jq. Для тестов и показа Ctrl+C на хосте нужен Go 1.25+ (проверено с Go 1.26). Образы собираются с Go 1.26. Заказы и корзина хранятся в двух экземплярах PostgreSQL 16. Все команды ниже выполняются в Bash из корня клона.

```bash
git clone --branch final-project https://github.com/thetixious/go-orders.git
cd go-orders
bash scripts/setup.sh
docker compose up -d --build --wait api
curl --retry 10 --retry-connrefused --retry-delay 1 -fsS http://127.0.0.1:18080/health
docker compose ps -a
```

При первом запуске не копируйте пустые значения из .env.example. Скрипт создаёт локальный .env и генерирует разные пароли и ключ JWT. При обновлении старого клона он добавляет недостающие значения. Сохраняйте этот файл вместе с именем проекта, чтобы после нового запуска продолжить работу со своим томом. [.env.example](.env.example) показывает имена переменных. Перед первым запуском выполните bash scripts/setup.sh.

Compose ждёт готовности основной БД, применяет миграции и запускает API. Параллельно запускаются catalog, cart и БД корзин. Для migrate ожидается Exited (0). Через HTTP доступны [Swagger UI](http://localhost:18080/swagger/index.html), [спецификация](http://localhost:18080/swagger/doc.json) и [health](http://localhost:18080/health).

## JWT и роли

Приложение принимает HTTP-запросы и вызывает каталог и корзину через gRPC. Перед стартом он проверяет настройки JWT и наличие адресов обоих gRPC-сервисов. Если обязательные параметры не заданы, процесс завершится с ошибкой. Команды миграции требуют только подключения к PostgreSQL.


Маршруты КР №1 сохраняют методы, JSON, правила и ответы при корректной авторизации. Для всех операций с заказами, каталогом и корзиной нужен заголовок `Authorization: Bearer <JWT>`. Публичны health, Swagger и выдача токена. В Swagger нажмите Authorize и введите `Bearer ` и токен через один пробел. Для терминала:

```bash
. ./.env
export BASE="http://127.0.0.1:${API_PORT:-18080}"
ORDERS="$BASE/api/v1/orders"
curl -i "$ORDERS"
TOKEN=$(bash scripts/token.sh operator)
READER=$(bash scripts/token.sh reader)
curl -i -H "Authorization: Bearer $READER" -X POST "$ORDERS" -d '{}'
api() { curl -sS -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' "$@"; }
api -i "$ORDERS"
```

Результаты по порядку: 401 без JWT, 403 на запись в заказы для reader, 200 для operator. Оба сотрудника могут читать заказы и менять собственные корзины. POST и PATCH заказов доступны оператору. Для получения JWT скрипт передаёт username и password в JSON через POST /api/v1/auth/token. Сервер проверяет подпись HS256, срок действия (15 минут), издателя, аудиторию и субъект. Чтобы обновить токен, выполните `TOKEN=$(bash scripts/token.sh operator)`. В логах нет тела запроса и заголовка Authorization.

## Сценарий каталога и корзины

Для короткой проверки на новом проекте выполните `bash scripts/demo-shop.sh`. Чтобы проверить шаги вручную, используй операторский токен из предыдущего раздела.

```bash
api "$BASE/api/v1/catalog" | jq .
api -X PUT "$BASE/api/v1/cart/items/1" -d '{"quantity":2}' | jq .
CART=$(api "$BASE/api/v1/cart")
echo "$CART" | jq .
changed=$(echo "$CART" | jq -c '.items[0].price = 1')
api -i "$ORDERS" -d "$changed"   # 400 INVALID_ORDER
api -i "$ORDERS" -d "$CART"      # 201 Created
api -X DELETE "$BASE/api/v1/cart" | jq .
docker compose logs --tail=5 catalog cart
```

PUT задаёт количество. Два одинаковых PUT оставляют две клавиатуры. Имя и цену шлюз получает из Catalog.GetProduct. Клиент передаёт в PUT только количество. Данные корзины принадлежат субъекту JWT. Скрипт проверяет, что reader видит свою корзину.

После GET непустой корзины клиент передаёт её позиции в POST заказа. Шлюз один раз вызывает `Catalog.ListProducts` и сверяет название и цену каждой позиции до записи в PostgreSQL. Если товар неизвестен или цена изменилась, весь заказ отклоняется с 400. При недоступном каталоге создание возвращает 503. Чтение и смена статуса существующих заказов работают по данным PostgreSQL. После ответа 201 клиент отдельно очищает корзину. Это две независимые операции. Повтор POST может создать ещё один заказ.

## Полное демо заказов

При работающем контейнере api выполните `bash scripts/demo.sh`. Сценарий сам получает JWT и ID, проверяет три статуса, отказ 409 и совпадение данных после перезапуска контейнера. Сценарий создаёт новый заказ при каждом запуске.

Для демонстрации с пустой базой и Ctrl+C выполните шаги ниже на **отдельном свежем клоне** вместо общего запуска контейнера api. Для начала освободите порты предыдущего проекта командой `docker compose --profile test down` в его папке. Подготовьте .env через setup.sh. Пользуйтесь двумя вкладками в корне репозитория.

**Вкладка А.** Покажите пустую БД, примените миграцию и запустите два gRPC-сервиса. Порты gRPC доступны на 127.0.0.1 только при использовании дополнительного файла compose.demo.yaml.

```bash
docker compose build api
docker compose up -d --wait db
docker compose exec -T db psql -U orders -d orders -c '\dt'
docker compose run --rm --no-deps migrate
docker compose exec -T db psql -U orders -d orders -c '\dt'
docker compose -f compose.yaml -f compose.demo.yaml up -d --build --wait catalog cart
```

**Вкладка Б.** Запустите процесс в терминале для демонстрации SIGINT. Команда запуска приложения внизу этого блока также нужна для перезапуска.

```bash
. ./.env
export DATABASE_URL="postgres://orders:$POSTGRES_PASSWORD@127.0.0.1:${DB_PORT:-55432}/orders?sslmode=disable"
export HTTP_ADDR="127.0.0.1:${API_PORT:-18080}"
export JWT_SECRET OPERATOR_PASSWORD READER_PASSWORD
export CATALOG_ADDR=127.0.0.1:${CATALOG_PORT:-19090} CART_ADDR=127.0.0.1:${CART_PORT:-19091}
go build -o bin/order-service ./cmd/api
./bin/order-service
```

**Вкладка А.** Выполните блок авторизации выше и откройте Swagger. Затем покажите весь цикл заказа:

```bash
curl -i "$BASE/health"
created=$(api -f "$ORDERS" -d '{"items":[{"name":"Keyboard","quantity":2,"price":150000}]}')
echo "$created" | jq .
ID=$(echo "$created" | jq -er '.id')
URL="$ORDERS/$ID"
api -i "$ORDERS"
api -i "$URL"
api -i -X PATCH "$URL/status" -d '{"status":"processing"}'
api -i -X PATCH "$URL/status" -d '{"status":"completed"}'
before=$(api -f "$URL" | jq -cS .)
history=$(api -f "$URL/history" | jq -cS .)
echo "$history" | jq .
api -i -X PATCH "$URL/status" -d '{"status":"cancelled"}'
check_order() {
  local actual events
  actual=$(api -f "$URL" | jq -cS .) || return 1
  events=$(api -f "$URL/history" | jq -cS .) || return 1
  echo "$actual" | jq .
  echo "$events" | jq .
  [[ "$before" == "$actual" && "$history" == "$events" ]] && echo "OK"
}
check_order
```

В Б нажмите Ctrl+C один раз, покажите лог остановки и выполните `./bin/order-service` снова. В А повторите `check_order`. Ожидается completed, три события и OK. Для остановки контейнеров после выступления выполните `docker compose -f compose.yaml -f compose.demo.yaml --profile test down`. Основные тома сохраняются.

## Тесты

Для прогона на хосте нужен Go с поддержкой детектора гонок. Запускайте блок в каталоге с .env. В двухтерминальном сценарии используйте вкладку А.

```bash
go test -count=1 ./internal/service ./internal/handler
docker compose up -d --wait test-db
. ./.env
export TEST_DATABASE_URL="postgres://orders:$POSTGRES_PASSWORD@127.0.0.1:${TEST_DB_PORT:-55433}/orders_test?sslmode=disable"
go test -v -count=1 ./internal/repository/postgres
go test -v -count=1 ./internal/handler -run 'TestGatewayAuthorization|TestShopGateway'
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
go build ./...
```

Без `TEST_DATABASE_URL` Go пропускает интеграционные тесты. Контейнер `test-db` хранит временную БД `orders_test` в памяти. Каждый тест создаёт отдельную схему, при завершении удаляет её. Тесты заказов применяют миграции, а тест магазина создаёт схему корзины.

- [TestUpdateStatus](internal/service/order_service_test.go) проверяет таблицу разрешённых и запрещённых переходов.
- [TestOrderAPI](internal/handler/router_test.go) выполняет HTTP-запросы через httptest и сверяет ответы, включая историю после ошибки 409.
- [TestRollback](internal/repository/postgres/order_repository_test.go) запрещает запись события через временный CHECK. Тест проверяет откат создания и смены статуса. В том же пакете проверяются миграции up/down, чтение связанных строк, отмена контекста и конкурентная запись.

- [TestGatewayAuthorization](internal/handler/access_test.go) проверяет выдачу токена, истечение срока, повреждённую подпись и доступ ролей.
- [TestShopGateway](internal/handler/shop_integration_test.go) запускает два gRPC-сервера в памяти с настоящей тестовой БД корзины и отправляет HTTP-запросы. Проверяются повтор PUT, изоляция пользователей, сбой RPC и независимость уже созданного заказа. Прохождение между разными контейнерами проверяет scripts/demo-shop.sh.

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
| `JWT_SECRET` | Ключ подписи длиной от 32 байт |
| `OPERATOR_PASSWORD`, `READER_PASSWORD` | Разные локальные пароли длиной от 16 байт |
| `CART_DB_PASSWORD`, `CART_DATABASE_URL` | Пароль отдельной БД и DSN службы корзины. Compose формирует DSN автоматически |
| `CATALOG_ADDR`, `CART_ADDR` | gRPC-адреса, в Compose catalog:9090 и cart:9090 |
| `GRPC_ADDR` | Адрес прослушивания одного gRPC-сервиса, по умолчанию :9090 |
| `CATALOG_PORT`, `CART_PORT` | Порты на хосте в `compose.demo.yaml`, по умолчанию 19090 и 19091 |

Для применения миграций с хоста во вкладке Б перед запуском сервера выполните `./bin/order-service migrate up`.

Миграции из [migrations](migrations) входят в бинарник. Команда `migrate up` применяет пропущенные версии, таблица `schema_migrations` хранит их имена. Для отката последней версии на одноразовой БД выполните `./bin/order-service migrate down` или `docker compose run --rm migrate migrate down`. Откат версии 001 удаляет таблицы заказов со всеми данными.

## Границы сервисов и proto

HTTP API на Go совмещает роль шлюза и сервиса заказов. Заказам принадлежит финансовый снимок на момент создания. Заказы читаются и меняют статус даже при недоступности каталога. Каталог независимо поставляет справочник товаров из кода. Корзина хранит текущий выбор по ключу (owner_id, product_id) в отдельной БД с собственным томом. Схема корзины находится в internal/cart/schema.sql. При старте Cart проверяет и создаёт свою таблицу. Между базами нет внешних ключей. Удаление позиции из корзины не меняет историю заказа.

| HTTP на шлюзе | Внутренний вызов |
|---|---|
| GET /api/v1/catalog | Catalog.ListProducts |
| POST /api/v1/orders | Catalog.ListProducts для сверки цен |
| PUT /api/v1/cart/items/{id} | Catalog.GetProduct и затем Cart.SetItem |
| GET /api/v1/cart | Cart.GetCart |
| DELETE /api/v1/cart | Cart.ClearCart |

[Catalog](proto/shop/v1/catalog.proto) и [Cart](proto/shop/v1/cart.proto) содержат пять RPC, схемы сообщений и единицы цен. Типы Go в gen/shop/v1 лежат в Git. Для обновления выполните `make proto` с protoc 28.3, protoc-gen-go v1.36.10 и protoc-gen-go-grpc v1.5.1 в PATH. При расширении контракта сохраняйте номера существующих полей.

Шлюз передаёт контекст запроса с общим таймаутом 3 секунды. Отсутствующий товар даёт 404, неверное количество 400, недоступный RPC 503. В основном Compose сервисы gRPC и БД корзины доступны внутри сети. Транспорт без TLS рассчитан на локальный учебный запуск. Дополнительный файл Compose публикует порты RPC только на интерфейсе loopback для показа Ctrl+C.

## Эндпоинты

| Метод | Путь | Результат |
|---|---|---|
| GET | `/health` | `200 OK`, доступность сервиса |
| POST | `/api/v1/auth/token` | `200`, JWT на 15 минут |
| GET | `/api/v1/catalog` | `200`, каталог товаров |
| GET | `/api/v1/cart` | `200`, личная корзина |
| PUT | `/api/v1/cart/items/{id}` | `200`, корзина с новой позицией или новым количеством |
| DELETE | `/api/v1/cart` | `200`, пустая корзина |
| POST | `/api/v1/orders` | `201 Created`, новый заказ |
| GET | `/api/v1/orders` | `200 OK`, заказы в порядке создания |
| GET | `/api/v1/orders/{id}` | `200 OK`, заказ по идентификатору |
| PATCH | `/api/v1/orders/{id}/status` | `200 OK`, заказ с обновлённым статусом |
| GET | `/api/v1/orders/{id}/history` | `200 OK`, история статусов от ранних к поздним |

Заказ содержит хотя бы одну позицию. У каждой позиции есть название, положительное целое количество и положительная целая цена в минимальных денежных единицах, например в копейках. Стоимость заказа равна сумме произведений цены на количество. В примере `total_price` равен 300000.

Заказ создаётся со статусом `new`. Из `new` можно перейти в `processing` или `cancelled`, из `processing` — в `completed` или `cancelled`. Статусы `completed` и `cancelled` конечные. История начинается с записи о создании заказа и пополняется при каждом успешном переходе. Временные отметки хранятся в UTC.

### Ошибки

Маршрутизатор возвращает тот же JSON с полями `code` и `error`, что и обработчики. Для 405 заголовок `Allow` перечисляет доступные методы.

| HTTP-код | Поле `code` | Причина |
|---|---|---|
| 401 | `INVALID_CREDENTIALS` | Неверные учётные данные |
| 401 | `UNAUTHORIZED` | Отсутствующий, недействительный или просроченный JWT |
| 403 | `FORBIDDEN` | Запись заказа без роли operator |
| 400 | `INVALID_ITEM` | Количество товара меньше единицы |
| 404 | `ROUTE_NOT_FOUND` | Неизвестный путь |
| 405 | `METHOD_NOT_ALLOWED` | Путь существует, метод не поддерживается |
| 404 | `PRODUCT_NOT_FOUND` | В каталоге нет такого товара |
| 503 | `SERVICE_UNAVAILABLE` | Недоступен сервис корзины или каталога |
| 400 | `INVALID_JSON` | Некорректное тело запроса |
| 400 | `INVALID_ID` | Идентификатор не является положительным целым числом |
| 400 | `INVALID_ORDER` | Невалидные позиции, несовпадение с каталогом или итоговая стоимость вне диапазона `int64` |
| 400 | `INVALID_STATUS` | Неизвестный статус |
| 404 | `ORDER_NOT_FOUND` | Заказ с этим идентификатором отсутствует |
| 409 | `INVALID_STATUS_TRANSITION` | Переход запрещён для текущего статуса |
| 500 | `INTERNAL_ERROR` | Внутренняя ошибка |

```json
{"error":"status transition is not allowed","code":"INVALID_STATUS_TRANSITION"}
```

## Структура репозитория

| Путь | Назначение |
|---|---|
| `cmd/api` | REST-шлюз, заказы и мигратор |
| `cmd/catalog`, `cmd/cart` | Отдельные точки входа двух gRPC-сервисов |
| `internal/handler/access.go` | Проверка JWT и роли оператора |
| `internal/handler/shop.go` | Переход от HTTP к клиентам gRPC |
| `internal/catalog`, `internal/cart` | Справочник и хранилище корзин |
| `internal/rpcserver` | Логи методов, health и корректная остановка gRPC |
| `proto/shop/v1`, `gen/shop/v1` | Контракты и сгенерированные клиенты и серверы |

## Архитектура и хранение данных

- `internal/handler` принимает HTTP-запросы через chi, передаёт `r.Context()` в сервис и переводит ошибки в JSON. В логах slog есть метод, путь, HTTP-код, длительность и идентификатор запроса из заголовка ответа `X-Request-ID`.
- `internal/service` проверяет позиции, считает сумму и проверяет переходы статуса. Интерфейс хранилища задан в `internal/order`. Реализация в памяти нужна для изолированных API-тестов.
- `internal/repository/postgres` передаёт контекст запроса в pgx. Создание заказа, его позиций и события `new` проходит в одной транзакции. Вторая транзакция объединяет смену статуса и добавление события. При ошибке любой записи транзакция откатывается.
- `cmd/api` проверяет соединение и наличие таблицы при старте. Пул допускает до 10 соединений. При SIGINT или SIGTERM сервер прекращает принимать запросы и ждёт активные обработчики до 10 секунд. По истечении срока закрывает соединения HTTP принудительно. Затем приложение закрывает пул.

У заказа `orders.id` две связи один ко многим. В `order_items` ключ `(order_id, position)` сохраняет порядок позиций, а CHECK требует положительных цен и количеств. В `status_history` индекс `(order_id, changed_at, id)` поддерживает выборку истории одного заказа в хронологическом порядке. При равном времени события упорядочиваются по ID.

При конкурентном PATCH репозиторий выполняет `UPDATE orders SET status=$1 WHERE id=$2 AND status=$3`. Последний параметр содержит исходный статус. Если другой запрос уже сменил его, сервис возвращает 409 и пропускает запись истории. Это работает и для разных экземпляров приложения.

Сервер отдаёт один контракт в [Swagger UI](http://localhost:18080/swagger/index.html) и по адресу `/swagger/doc.json`. Из 11 операций две публичные — проверка доступности и выдача токена. Остальные девять требуют Bearer JWT. Ответ пустой корзины содержит `{"items":[]}`. Для создания заказа нужна хотя бы одна позиция.

Для обновления Swagger после изменения аннотаций выполните `make swagger`. Спецификации находятся в [docs](docs).

## Где проверять критерии

При защите покажите [обработчик PATCH](internal/handler/router.go), [бизнес-правила](internal/service/order_service.go), [две транзакции](internal/repository/postgres/order_repository.go) и [связи таблиц](migrations/001_orders.up.sql). Переход из completed в cancelled отклоняется до UPDATE. Откат при сбое после UPDATE проверяет TestRollback. Конкуренцию по исходному статусу проверяет TestConcurrentUpdates. Заголовок X-Request-ID связывает ответ HTTP с логом запроса. Для отмены SQL запрос передаёт контекст во все операции через pgx.

Перед показом дождитесь готовности Docker и заранее проверьте сборку. Для повторения тестов не забудьте экспортировать TEST_DATABASE_URL. На локальном компьютере проект запускается без ручной установки protoc, поскольку сгенерированные файлы входят в Git.
