#!/usr/bin/env bash
# Run against a new local demo project. Leave existing carts alone.
set -euo pipefail
set +x
. ./.env
export BASE=${BASE:-http://127.0.0.1:${API_PORT:-18080}}
api="$BASE/api/v1"
orders="$api/orders"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
call() {
    local expected=$1 method=$2 url=$3 bearer=$4 code
    shift 4
    code=$(curl -sS --max-time 10 -o "$tmp/body" -w '%{http_code}' -X "$method" \
        -H "Authorization: Bearer $bearer" -H 'Content-Type: application/json' "$url" "$@")
    echo "$method $url -> HTTP $code"
    jq . "$tmp/body"
    [[ "$code" == "$expected" ]]
}
call 401 GET "$orders" ""
operator=$(bash scripts/token.sh operator)
reader=$(bash scripts/token.sh reader)
call 403 POST "$orders" "$reader" -d '{}'
call 200 GET "$api/catalog" "$operator"
product=$(jq -er '.[0].id' "$tmp/body")
price=$(jq -er '.[0].price' "$tmp/body")
call 200 GET "$api/cart" "$operator"
jq -e '.items == []' "$tmp/body" >/dev/null || { echo "Use a fresh, empty demo cart" >&2; exit 1; }
call 404 PUT "$api/cart/items/999999" "$operator" -d '{"quantity":1}'
call 400 PUT "$api/cart/items/$product" "$operator" -d '{"quantity":0}'
for attempt in 1 2; do
    call 200 PUT "$api/cart/items/$product" "$operator" -d '{"quantity":2}'
done
call 200 GET "$api/cart" "$reader"
jq -e '.items == []' "$tmp/body" >/dev/null
call 200 GET "$api/cart" "$operator"
jq -e --argjson price "$price" '.items | length == 1 and .[0].quantity == 2 and .[0].price == $price' "$tmp/body" >/dev/null
cp "$tmp/body" "$tmp/cart"
jq '.items[0].price = 1' "$tmp/cart" > "$tmp/changed"
call 400 POST "$orders" "$operator" --data-binary "@$tmp/changed"
jq -e '.code == "INVALID_ORDER"' "$tmp/body" >/dev/null
purchase="Idempotency-Key: $(openssl rand -hex 16)"
call 201 POST "$orders" "$operator" -H "$purchase" --data-binary "@$tmp/cart"
jq -e --argjson price "$price" '.status == "new" and .total_price == 2 * $price' "$tmp/body" >/dev/null
id=$(jq -er '.id' "$tmp/body")
cp "$tmp/body" "$tmp/original"
call 201 POST "$orders" "$operator" -H "$purchase" --data-binary "@$tmp/cart"
cmp "$tmp/original" "$tmp/body"
jq '.items[0].quantity += 1' "$tmp/cart" > "$tmp/other"
call 409 POST "$orders" "$operator" -H "$purchase" --data-binary "@$tmp/other"
jq -e '.code == "IDEMPOTENCY_CONFLICT"' "$tmp/body" >/dev/null
call 200 GET "$orders/$id/history" "$operator"
jq -e 'map(.status) == ["new"]' "$tmp/body" >/dev/null
call 200 DELETE "$api/cart" "$operator"
jq -e '.items == []' "$tmp/body" >/dev/null
call 200 GET "$orders/$id" "$reader"
jq -e --argjson price "$price" '.total_price == 2 * $price' "$tmp/body" >/dev/null
echo "OK: HTTP gateway, JWT, catalog, cart and order $id"
