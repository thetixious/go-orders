# Как запустить сервис заказов и проверить API через curl

Выполняй блоки по порядку в одной вкладке Bash из корня репозитория. Docker Compose поднимает шлюз, Orders, каталог, корзину и обе БД. Мигратор применяет схему до старта API. База может содержать старые заказы. Для проверки подмены сравним количество записей до и после запроса.

## 1. Проверь инструменты и ветку

На Mac открой Docker Desktop и дождись запуска движка. Нужны Compose v2.24+, curl, OpenSSL, jq и Bash. Установить недостающий jq можно командой `brew install jq`. Go 1.25+ на компьютере нужен для тестов. Для самого запуска Go уже есть в сборочном образе.

Если у тебя уже есть клон, перейди в каталог `go-orders` и выполни `git status -sb`. При чистом рабочем дереве выполни команды ниже. Если есть свои правки, выбери вариант с отдельным клоном, чтобы сохранить рабочее дерево.

```bash
git switch final-project
git pull --ff-only origin final-project
git rev-parse --short HEAD
```

Для первого запуска вместо этих трёх команд открой Bash в свободном каталоге и создай клон.

```bash
git clone --branch final-project --single-branch https://github.com/thetixious/go-orders.git
cd go-orders
```

## 2. Запусти весь проект

Работай в одной вкладке до конца проверки. Скрипт создаёт .env с разными случайными значениями и сохраняет существующие пароли. Подстановка .env нужна для получения токена и выбора локального порта. Содержимое файла на экране не показывай.

```bash
docker info --format '{{.ServerVersion}}'
docker compose version
jq --version
bash scripts/setup.sh
. ./.env
docker compose up -d --build --wait api
docker compose ps -a
export BASE="http://127.0.0.1:${API_PORT:-18080}"
V1="$BASE/api/v1"
ORDERS="$V1/orders"
curl -fsS --retry 10 --retry-connrefused --retry-delay 1 "$BASE/health"
echo "$BASE/swagger/index.html"
curl -fsS "$BASE/swagger/doc.json" | jq '[.paths[] | keys[]] | length'
```

Ожидай `{"status":"ok"}` и 11 операций в Swagger. В списке будут api, orders, catalog, cart, db и cart-db. Мигратор завершается с кодом 0. На стандартных настройках можно открыть [Swagger UI](http://127.0.0.1:18080/swagger/index.html). При нестандартном порте используй напечатанный адрес.

## 3. Получи два токена и проверь права

Первые две команды получают токены у POST /api/v1/auth/token через скрипт. Повтори этот блок, если прошло 15 минут. Функция api добавляет Bearer и Content-Type ко всем следующим curl. Заголовки ответов с -i показывают HTTP-коды.

```bash
TOKEN=$(bash scripts/token.sh operator)
READER=$(bash scripts/token.sh reader)
api() {
  curl -sS -H "Authorization: Bearer $TOKEN" \
    -H 'Content-Type: application/json' "$@"
}
curl -sS -i "$ORDERS"
curl -sS -i -H "Authorization: Bearer $READER" \
  -H 'Content-Type: application/json' -X POST "$ORDERS" -d '{}'
api -i "$ORDERS"
```

Статусы по порядку — 401 без токена, 403 для reader при записи и 200 на чтение для operator. В Swagger нажми Authorize и введи Bearer, пробел и токен оператора. На Mac операторский токен с префиксом можно положить в буфер локально командой `printf 'Bearer %s' "$TOKEN" | pbcopy`.

## 4. Выбери товар и повтори PUT

PUT изменит количество товара с ID 1 в корзине оператора. Сначала проверь её через GET. Если в ней уже есть нужные тебе товары, проводи демо в отдельном клоне на свободных портах. Для чистой демонстрации используй отдельный клон и незанятые порты. Если в корзине уже есть товары, оформи заказ только с нужной позицией из полученного ответа.

```bash
api -fsS "$V1/catalog" | jq .
api -fsS "$V1/cart" | jq .
api -fsS -X PUT "$V1/cart/items/1" -d '{"quantity":2}' | jq .
api -fsS -X PUT "$V1/cart/items/1" -d '{"quantity":2}' | jq .
curl -fsS -H "Authorization: Bearer $READER" "$V1/cart" | jq .
CART=$(api -fsS "$V1/cart" | jq -ce '{items:[.items[] | select(.name=="Keyboard")]} | select(.items|length==1)')
echo "$CART" | jq .
```

У оператора две клавиатуры по 150000 копеек. Повтор PUT не удваивает количество. У reader своя корзина. Команда с jq выбирает только клавиатуру. Остальные товары не входят в этот заказ.

## 5. Попробуй оформить заказ за одну копейку

Меняем цену только в копии JSON. В заказе две штуки, цена каждой теперь равна 1. Для просмотра тела ожидаемой ошибки вызови curl без -f.

```bash
BEFORE=$(api -fsS "$ORDERS" | jq length)
changed=$(echo "$CART" | jq -c '.items[0].price = 1')
echo "$changed"
api -i -X POST "$ORDERS" -d "$changed"
AFTER=$(api -fsS "$ORDERS" | jq length)
echo "До: $BEFORE, после: $AFTER"
test -n "$BEFORE" && test "$BEFORE" = "$AFTER" && echo "OK. Новый заказ не создан"
```

Ожидай `400 INVALID_ORDER`. Одинаковые значения до и после показывают, что подмена не создала заказ. Во время проверки в этой базе никто другой не должен создавать заказы.

## 6. Создай правильный заказ и возьми ID из ответа

Сгенерируй ключ один раз для новой покупки. Если соединение оборвалось, повторяй POST с сохранённым ключом и исходным CART. Новый ключ означает новую покупку. Без заголовка каждый успешный POST создаёт заказ.

```bash
KEY=$(openssl rand -hex 16)
```

```bash
created=$(api -fsS -D - -X POST "$ORDERS" -H "Idempotency-Key: $KEY" -d "$CART")
printf '%s\n' "$created" | head -1
body=$(printf '%s\n' "$created" | tail -1)
echo "$body" | jq .
ID=$(echo "$body" | jq -er '.id')
URL="$ORDERS/$ID"
echo "$URL"
```

Проверь 201 Created, статус new и total_price = 300000. Повтори покупку и попробуй изменить количество под тем же ключом.

```bash
api -i "$ORDERS" -H "Idempotency-Key: $KEY" -d "$CART"
other=$(echo "$CART" | jq -c '.items[0].quantity += 1')
api -i "$ORDERS" -H "Idempotency-Key: $KEY" -d "$other"
api -fsS "$ORDERS" | jq length
```

Первый ответ вернёт 201 и тот же ID. Второй вернёт 409 IDEMPOTENCY_CONFLICT. В списке прибавился один заказ по сравнению с шагом 5.

Удаление корзины выполняй только после 201. Если в ID пусто, сначала проверь токен и доступность каталога. Удаление корзины выполняется отдельно. Следующая команда уместна только когда в ней осталась одна демонстрационная клавиатура в количестве двух штук. Она очистит все позиции текущей учётной записи.

```bash
current=$(api -fsS "$V1/cart")
if [[ "$created" == *" 201 "* && -n "$ID" && -n "$CART" ]] &&
   [[ "$(echo "$current" | jq -cS .)" == "$(echo "$CART" | jq -cS .)" ]]; then
  api -fsS -X DELETE "$V1/cart" | jq .
else
  echo "Сохраняю корзину. Проверь её содержимое и ответ POST."
fi
```

## 7. Прочитай список, заказ и первое событие

```bash
api -fsS "$ORDERS" | jq 'map({id,status,total_price})'
api -fsS "$URL" | jq .
api -fsS "$URL/history" | jq .
```

В списке и карточке должен быть ID из шага 6. В истории пока одно событие new. При очистке корзины позиции заказа сохраняются.

## 8. Проведи заказ через обработку

```bash
api -i -X PATCH "$URL/status" -d '{"status":"processing"}'
api -i -X PATCH "$URL/status" -d '{"status":"completed"}'
BEFORE_ORDER=$(api -fsS "$URL" | jq -cS .)
BEFORE_EVENTS=$(api -fsS "$URL/history" | jq -cS .)
echo "$BEFORE_EVENTS" | jq 'map(.status)'
```

Оба PATCH возвращают 200. Получится последовательность new, processing, completed. Переменные хранят полные ответы, включая временные метки.

## 9. Проверь отказ и сохранность истории

```bash
api -i -X PATCH "$URL/status" -d '{"status":"cancelled"}'
compare_order() {
  local current events
  current=$(api -fsS "$URL" | jq -ceS .) || return 1
  events=$(api -fsS "$URL/history" | jq -ceS .) || return 1
  echo "$current" | jq '{id,status,total_price}'
  echo "$events" | jq 'map(.status)'
  if [[ -n "$BEFORE_ORDER" && -n "$BEFORE_EVENTS" && "$current" == "$BEFORE_ORDER" && "$events" == "$BEFORE_EVENTS" ]]; then
    echo 'OK. Заказ и история совпали'
  else
    echo 'Проверь различия в заказе и истории'
    return 1
  fi
}
compare_order
```

Ожидай 409 INVALID_STATUS_TRANSITION, completed, три события и OK. Попытка отменить завершённый заказ отклоняется до записи. Для успешной отмены создай новый заказ и первым PATCH отправь cancelled.

## 10. Перезапусти шлюз и Orders

```bash
docker compose stop api orders
docker compose up -d --wait --no-deps orders
docker compose up -d --no-deps api
curl -fsS --retry 12 --retry-delay 1 --retry-connrefused "$BASE/health"
docker compose logs --tail=8 api orders
api -fsS "$ORDERS" -H "Idempotency-Key: $KEY" -d "$CART" | jq '{id,status}'
compare_order
```

Увидишь остановку HTTP-сервера, закрытие пула и новый запуск. Заказ и история снова должны совпасть. При длительной паузе обнови токены в шаге 3 и выполни только compare_order. На защите для демонстрации Ctrl+C вместо этого блока используй вкладку Б из сценария.

## 11. Получи дополнительные ошибки API

```bash
api -i "$ORDERS" -d '{"items":[]}'
api -i "$ORDERS/999999999"
api -i "$V1/missing"
api -i -X DELETE "$URL"
```

Порядок ответов — 400 INVALID_ORDER, 404 ORDER_NOT_FOUND для отсутствующего ID, 404 ROUTE_NOT_FOUND для неизвестного пути и 405 METHOD_NOT_ALLOWED для неподдерживаемого метода. В 405 есть Allow: GET.

## 12. Запусти все тесты с PostgreSQL

Для этого блока нужен Go на хосте с поддержкой детектора гонок. Здесь используется отдельная база orders_test. Имя базы проверяется в internal/testdb/database.go. Смотри строки PASS для TestShopGateway, TestRollback, TestConcurrentCreate и TestConcurrentUpdates. Если видишь SKIP, проверь доступность test-db и экспорт переменной в этой вкладке.

```bash
docker compose up -d --wait test-db
TEST_PORT=$(docker compose port test-db 5432)
export TEST_DATABASE_URL="postgres://orders:$POSTGRES_PASSWORD@$TEST_PORT/orders_test?sslmode=disable"
go test -count=1 -v ./internal/handler -run '^Test(ShopGateway|IdempotencyKey|SwaggerContract|GatewayAuthorization)$'
go test -count=1 -v ./internal/repository/postgres
go test -count=1 ./...
go test -race -count=1 ./...
go vet ./...
go build ./...
```

## 13. Заверши демонстрацию

После остановки для повторного запуска с теми же данными открой каталог с прежним .env, повтори шаги 2 и 3. Если закрыл Bash, задай URL по ID из шага 6. Клавишей Ctrl+C можно выйти из просмотра логов.

```bash
docker compose --profile test down
```

Команда удалит контейнеры и сеть текущего проекта. Именованные тома PostgreSQL сохраняются. Если нужно просто сделать паузу, используй docker compose stop и затем docker compose start.

## Если что-то пошло не так

| Что произошло | Что сделать |
|---|---|
| Docker daemon недоступен | Запусти Docker Desktop, дождись готовности, повтори docker info. |
| port is already allocated | Посмотри docker ps. Если это прежний запуск этого же проекта, проверь docker compose ps -a. Исправь порт в .env и повтори шаг 2. |
| В браузере 401 | Вызови шаг 3. В Swagger введи префикс Bearer и действующий токен. |
| 403 при создании | Проверь, что TOKEN получен для operator. reader читает заказы и меняет свою корзину. |
| Неожиданный 400 | Проверь непустой items, название, количество и цену из GET каталога. Прочитай code и error. |
| 503 при оформлении | Выполни docker compose ps -a и docker compose logs --tail=20 orders catalog cart. |
| Нет ID или 404 | Изучи ответ последнего POST. Для чтения используй его id и текущий адрес API. |
| Нужна быстрая репетиция | После шага 2 на пустой корзине выполни bash scripts/demo-shop.sh, затем bash scripts/demo.sh. Оба сценария создают заказы. |
