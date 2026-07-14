#!/bin/sh
# Prove spryker-lab/app:local serves the real Spryker Yves front controller to app
# bootstrap. No datastores: the success signal is a Spryker session-bootstrap
# exception (Redis absent), asserted Spryker-specifically. Read the suite mount
# READ-ONLY. Run from the controller session (FOREGROUND) — see the plan's
# Execution note.
set -eu
SUITE="${SUITE_DIR:-$HOME/www/suite}"
NAME=lab-frontctl
PORT=8091

docker rm -f "$NAME" >/dev/null 2>&1 || true
docker run -d --name "$NAME" -p "${PORT}:80" \
  -v "${SUITE}:/data:ro" \
  -e APPLICATION_ENV=docker.dev \
  -e APPLICATION_STORE=DE \
  -e APPLICATION_CODE_BUCKET=DE \
  -e LAB_ENTRYPOINT=Yves \
  -e LAB_XDEBUG=off \
  spryker-lab/app:local >/dev/null

# Bounded wait for the front controller to answer (any real HTTP status =
# serving; curl prints 000 while the server isn't answering yet).
for i in $(seq 1 30); do
  curl -s -o /dev/null -w '%{http_code}' "http://localhost:${PORT}/" 2>/dev/null | grep -qE '^[1-5][0-9]{2}$' && break
  sleep 1
done

body="$(curl -s "http://localhost:${PORT}/" || true)"
logs="$(docker logs "$NAME" 2>&1 | tail -100)"
echo "----- response head -----"; printf '%s\n' "$body" | head -40; echo "-------------------------"
echo "----- app log tail -----";  printf '%s\n' "$logs" | tail -40; echo "-------------------------"

docker rm -f "$NAME" >/dev/null || true

# PASS only on a Spryker-SPECIFIC signature.
if printf '%s' "$body" | grep -qiE 'Spryker Yves|FAIL WHALE' \
   || printf '%s' "$logs" | grep -qE 'RedisException|SessionRedis|PhpredisAdapterFactory'; then
  echo "FRONTCTL_OK (Spryker Yves executed under spryker-lab/app:local)"
else
  echo "FRONTCTL_FAIL — no Spryker app signature (see dumps above)" >&2
  exit 1
fi
