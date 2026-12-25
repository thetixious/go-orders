#!/usr/bin/env bash
# Keep the DB password when upgrading an existing checkout.
set -euo pipefail
umask 077
if [[ ! -e .env ]]; then
    echo "COMPOSE_PROJECT_NAME=orders-$(openssl rand -hex 4)" > .env
fi
for key in POSTGRES_PASSWORD CART_DB_PASSWORD JWT_SECRET OPERATOR_PASSWORD READER_PASSWORD; do
    if grep -qE "^${key}=.+" .env; then
        continue
    fi
    if grep -qE "^${key}=" .env; then
        echo "Remove the empty ${key}= line in .env before setup" >&2
        exit 1
    fi
    value=$(openssl rand -hex 32)
    printf '\n%s=%s\n' "$key" "$value" >> .env
done
echo "Local .env ready"
