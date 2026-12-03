#!/usr/bin/env sh
# Fills empty local secrets in .env with random values (base64 of 32 bytes). Never overwrites a set
# value. Called by `make init-env`. Local development only: deployed secrets come from the deployment.
set -eu
ENV_FILE="${1:-.env}"

for key in APP_SECRET S3_SECRET_ACCESS_KEY; do
  if grep -q "^${key}=$" "$ENV_FILE"; then
    value="$(head -c 32 /dev/urandom | base64 | tr -d '\n')"
    tmp="$(mktemp)"
    awk -v k="$key" -v v="$value" 'BEGIN { FS = OFS = "=" } $1 == k && $2 == "" { print k "=" v; next } { print }' "$ENV_FILE" > "$tmp"
    cat "$tmp" > "$ENV_FILE"
    rm -f "$tmp"
    echo "  generated $key"
  fi
done
