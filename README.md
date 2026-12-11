# Сервис заказов на Go

Решение текущего контроля № 1. REST API создаёт заказы, рассчитывает их стоимость и хранит историю статусов. Заказы хранятся в памяти процесса и сбрасываются при перезапуске.

## Запуск

Понадобится Go 1.22 или новее.

```bash
go run ./cmd/api
```

Сервер слушает порт 8080. Адрес можно изменить через `HTTP_ADDR`, например `HTTP_ADDR=:8081 go run ./cmd/api`.

- [Swagger UI](http://localhost:8080/swagger/index.html)
- [Спецификация Swagger JSON](http://localhost:8080/swagger/doc.json)

## Эндпоинты

| Метод | Путь | Результат |
|---|---|---|
| GET | `/health` | `200 OK`, доступность сервиса |
| POST | `/api/v1/orders` | `201 Created`, новый заказ |
| GET | `/api/v1/orders` | `200 OK`, заказы в порядке создания |
| GET | `/api/v1/orders/{id}` | `200 OK`, заказ по идентификатору |
| PATCH | `/api/v1/orders/{id}/status` | `200 OK`, заказ с обновлённым статусом |
| GET | `/api/v1/orders/{id}/history` | `200 OK`, история статусов от ранних к поздним |

### Пример работы

```bash
curl -sS http://localhost:8080/health

curl -sS http://localhost:8080/api/v1/orders \
  -H 'Content-Type: application/json' \
  -d '{"items":[{"name":"Keyboard","quantity":2,"price":500000}]}'

# Подставьте id из ответа на создание заказа
curl -sS -X PATCH http://localhost:8080/api/v1/orders/1/status \
  -H 'Content-Type: application/json' \
  -d '{"status":"processing"}'

curl -sS http://localhost:8080/api/v1/orders/1/history
```

Заказ содержит хотя бы одну позицию. У каждой позиции есть название, положительное целое количество и положительная целая цена в минимальных денежных единицах, например в копейках. Стоимость заказа равна сумме произведений цены на количество. В примере `total_price` равен 1000000.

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

## Структура проекта

- `internal/handler` принимает запросы на chi, преобразует ошибки в JSON, логирует запросы через `slog` и обрабатывает паники.
- `internal/service` валидирует заказы, считает стоимость и управляет переходами статусов.
- `internal/repository/memory` хранит заказы в памяти и выдаёт копии данных.
- `cmd/api` связывает слои и запускает HTTP-сервер.

В JSON-логе запросов есть метод, путь, статус, длительность в наносекундах и идентификатор запроса. Идентификатор также возвращается в заголовке `X-Request-ID`.

## Проверки и документация

```bash
go test ./...
go test ./internal/service/... -cover
go vet ./...
go build ./...
```

После изменения Swagger-аннотаций выполните `make swagger`. Сгенерированные файлы находятся в `docs/`.
