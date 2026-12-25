#!/usr/bin/env bash
# Print only the short-lived token so callers can capture it in a variable.
set -euo pipefail
set +x
. ./.env
base=${BASE:-http://127.0.0.1:${API_PORT:-18080}}
user=${1:-operator}
case "$user" in
    operator) password=$OPERATOR_PASSWORD ;;
    reader) password=$READER_PASSWORD ;;
    *) echo "Usage: bash scripts/token.sh operator|reader" >&2; exit 1 ;;
esac
printf '%s' "$password" | jq -Rs --arg name "$user" '{username:$name,password:.}' |
    curl -fsS --max-time 10 "$base/api/v1/auth/token" -H 'Content-Type: application/json' --data-binary @- |
    jq -er '.access_token'
