#!/bin/sh
# Spryker Lab app-image entrypoint.
#   1. Toggles Xdebug from LAB_XDEBUG (on|off) into a php conf.d ini.
#   2. Auto-detects the debug client host (host.docker.internal on macOS/Win;
#      falls back to the default gateway on plain Linux) unless overridden.
#   3. Renders the Caddyfile document root from LAB_ENTRYPOINT.
#   4. exec's docker-php-entrypoint (which hands off to FrankenPHP) as PID 1.
set -eu

XDEBUG_INI=/usr/local/etc/php/conf.d/zz-lab-xdebug.ini
LAB_XDEBUG="${LAB_XDEBUG:-off}"
LAB_XDEBUG_CLIENT_PORT="${LAB_XDEBUG_CLIENT_PORT:-9003}"

# Debug host: explicit override wins; else host.docker.internal (Docker Desktop /
# OrbStack resolve it); on plain Linux where it may be unresolved, fall back to
# the container's default gateway so a Linux dev/CI box still reaches the IDE.
if [ -n "${LAB_XDEBUG_CLIENT_HOST:-}" ]; then
    xdebug_host="$LAB_XDEBUG_CLIENT_HOST"
elif getent hosts host.docker.internal >/dev/null 2>&1; then
    xdebug_host="host.docker.internal"
else
    xdebug_host="$(ip route 2>/dev/null | awk '/^default/ {print $3; exit}')"
    [ -n "$xdebug_host" ] || xdebug_host="host.docker.internal"
fi

case "$LAB_XDEBUG" in
    on|On|ON|1|true)
        # start_with_request=yes by design: LAB_XDEBUG=on is an explicit opt-in, so every request debugs; per-request trigger semantics live on the CLI path (lab exec --xdebug).
        cat > "$XDEBUG_INI" <<EOF
; Managed by lab-entrypoint.sh (LAB_XDEBUG=on).
zend_extension=xdebug
xdebug.mode=debug
xdebug.start_with_request=yes
xdebug.discover_client_host=false
xdebug.client_host=${xdebug_host}
xdebug.client_port=${LAB_XDEBUG_CLIENT_PORT}
EOF
        echo "lab-entrypoint: Xdebug ON -> ${xdebug_host}:${LAB_XDEBUG_CLIENT_PORT}" >&2
        ;;
    *)
        cat > "$XDEBUG_INI" <<EOF
; Managed by lab-entrypoint.sh (LAB_XDEBUG=off).
zend_extension=xdebug
xdebug.mode=off
EOF
        echo "lab-entrypoint: Xdebug OFF" >&2
        ;;
esac

# PHP memory limit: PHP's built-in 128M default is too small for Spryker (web
# pages and especially console codegen). Web containers default to 512M; the
# cli service overrides via LAB_PHP_MEMORY_LIMIT (-1 = unlimited for codegen).
cat > /usr/local/etc/php/conf.d/zz-lab-memory.ini <<EOF
; Managed by lab-entrypoint.sh (LAB_PHP_MEMORY_LIMIT).
memory_limit=${LAB_PHP_MEMORY_LIMIT:-512M}
EOF

/usr/local/bin/lab-render-caddyfile.sh

# Chain through the base image's shim: it maps a leading --flag argv to
# `frankenphp run ...` and exec's anything else (e.g. `php -i`) directly.
exec docker-php-entrypoint "$@"
