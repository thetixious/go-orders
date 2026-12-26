#!/usr/bin/env bash
set -euo pipefail

# Run in the repository root with the Compose API already listening.
base="http://$(docker compose port api 8080)"
orders="$base/api/v1/orders"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

token=$(BASE="$base" bash scripts/token.sh operator)
request() {
    local expected=$1 method=$2 url=$3 status
    shift 3
    echo "$method $url"
    status=$(curl -sS --max-time 10 -o "$tmp/body" -w '%{http_code}' \
        -X "$method" -H "Authorization: Bearer $token" -H 'Content-Type: application/json' "$url" "$@")
    echo "HTTP $status"
    jq . "$tmp/body"
    [[ "$status" == "$expected" ]]
}

request 200 GET "$base/health"
jq -e '.status == "ok"' "$tmp/body" >/dev/null
purchase="Idempotency-Key: $(openssl rand -hex 16)"
items='{"items":[{"name":"Keyboard","quantity":2,"price":150000}]}'
request 201 POST "$orders" -H "$purchase" -d "$items"
id=$(jq -er '.id | select(. > 0)' "$tmp/body")
jq -e '.status == "new" and .total_price == 300000' "$tmp/body" >/dev/null
cp "$tmp/body" "$tmp/created"
request 200 GET "$orders"
jq -e --slurpfile created "$tmp/created" 'index($created[0]) != null' "$tmp/body" >/dev/null
request 200 GET "$orders/$id"
cmp "$tmp/created" "$tmp/body"

for status in processing completed; do
    request 200 PATCH "$orders/$id/status" -d "{\"status\":\"$status\"}"
    jq -e --arg s "$status" '.status == $s' "$tmp/body" >/dev/null
done
cp "$tmp/body" "$tmp/completed"
request 200 GET "$orders/$id/history"
jq -e 'map(.status) == ["new","processing","completed"]' "$tmp/body" >/dev/null
cp "$tmp/body" "$tmp/history"

request 409 PATCH "$orders/$id/status" -d '{"status":"cancelled"}'
jq -e '.code == "INVALID_STATUS_TRANSITION"' "$tmp/body" >/dev/null
check_order() {
    request 200 GET "$orders/$id"
    cmp "$tmp/completed" "$tmp/body"
    request 200 GET "$orders/$id/history"
    cmp "$tmp/history" "$tmp/body"
}
check_order

echo "SIGTERM"
docker compose stop api orders
docker compose logs --tail=3 api orders
docker compose up -d --wait --no-deps orders
docker compose up -d --no-deps api
curl --retry 12 --retry-connrefused --retry-delay 1 -fsS "$base/health"
request 201 POST "$orders" -H "$purchase" -d "$items"
cmp "$tmp/completed" "$tmp/body"
check_order
echo "OK: заказ $id и история совпадают до и после перезапуска."
