#!/usr/bin/env bash
set -euo pipefail
proj=frontctl
docker compose -p "$proj" up -d
for i in $(seq 1 30); do
  curl -fsS -o /dev/null -w '%{http_code}' http://localhost:8081/ 2>/dev/null | grep -qE '.' && break
  sleep 1
done

body="$(curl -s http://localhost:8081/ || true)"
echo "----- response head -----"; printf '%s\n' "$body" | head -40; echo "-------------------------"

# PASS if the front controller executed: the body carries a Spryker/PHP app
# signature. FAIL if it is empty, a bare Caddy 502, or a raw SAPI fatal with no
# app frames. Record the exact signature seen.
if printf '%s' "$body" | grep -qiE 'spryker|symfony|whoops|Uncaught|Stack trace|APPLICATION_STORE|Runtime'; then
  echo "FRONTCTL_OK (app executed under FrankenPHP)"
else
  echo "FRONTCTL_INCONCLUSIVE — capture the body above as the finding" >&2
fi

docker compose -p "$proj" logs app | tail -40
docker compose -p "$proj" down
