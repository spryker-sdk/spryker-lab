#!/usr/bin/env bash
set -euo pipefail
proj=frontctl
docker compose -p "$proj" up -d
for i in $(seq 1 30); do
  curl -fsS -o /dev/null -w '%{http_code}' http://localhost:8081/ 2>/dev/null | grep -qE '.' && break
  sleep 1
done

body="$(curl -s http://localhost:8081/ || true)"
logs="$(docker compose -p "$proj" logs app 2>&1 | tail -80)"
echo "----- response head -----"; printf '%s\n' "$body" | head -40; echo "-------------------------"
echo "----- app log tail -----"; printf '%s\n' "$logs" | tail -40; echo "-------------------------"

docker compose -p "$proj" down

# PASS ONLY on a Spryker-SPECIFIC signature — a bare Caddy page, an empty body, or a
# generic PHP/Go SAPI fatal must NOT pass. Body: Spryker's Yves error page; or the
# container log shows the app reached Spryker's session bootstrap (Redis session stack).
# Anything else FAILS the run (exit 1) rather than silently ending "OK".
if printf '%s' "$body" | grep -qiE 'Spryker Yves|FAIL WHALE' \
   || printf '%s' "$logs" | grep -qE 'RedisException|SessionRedis|PhpredisAdapterFactory'; then
  echo "FRONTCTL_OK (Spryker Yves front controller executed under FrankenPHP)"
else
  echo "FRONTCTL_FAIL — no Spryker app signature in body or log (see dumps above)" >&2
  exit 1
fi
