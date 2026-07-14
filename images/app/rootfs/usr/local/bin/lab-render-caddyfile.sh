#!/bin/sh
# Renders /etc/frankenphp/Caddyfile from the template, selecting the front
# controller document root by LAB_ENTRYPOINT. Called by lab-entrypoint.sh.
set -eu

TMPL=/etc/frankenphp/Caddyfile.tmpl
OUT=/etc/frankenphp/Caddyfile
LAB_ENTRYPOINT="${LAB_ENTRYPOINT:-Yves}"
LAB_HTTP_PORT="${LAB_HTTP_PORT:-80}"

# An externally-managed Caddyfile (the stack generator mounts a per-app config
# read-only at $OUT) wins over self-rendering: skip instead of failing the boot.
# Probe with a no-op append IN A SUBSHELL: busybox test -w lies for root on read-only mounts, and a redirection error on the special builtin ':' is fatal to the whole script unless isolated in a subshell.
if [ -e "$OUT" ] && ! ( : >> "$OUT" ) 2>/dev/null; then
    echo "lab-render-caddyfile: $OUT is externally managed (read-only); skipping render" >&2
    exit 0
fi

# Allowlist guard: an <App> dir name is strictly alphanumeric/underscore. This
# blocks path escapes like '..' or 'x/y' (empty already defaulted to Yves above);
# the generator only ever emits known <App> names, so this is defense-in-depth.
case "$LAB_ENTRYPOINT" in
    *[!A-Za-z0-9_]*) echo "lab-render-caddyfile: invalid LAB_ENTRYPOINT='$LAB_ENTRYPOINT'" >&2; exit 1 ;;
esac

case "$LAB_HTTP_PORT" in
    *[!0-9]*|"") echo "lab-render-caddyfile: invalid LAB_HTTP_PORT='$LAB_HTTP_PORT'" >&2; exit 1 ;;
esac

sed -e "s|__LAB_ENTRYPOINT__|${LAB_ENTRYPOINT}|g" \
    -e "s|__LAB_HTTP_PORT__|${LAB_HTTP_PORT}|g" \
    "$TMPL" > "$OUT"

echo "lab-render-caddyfile: root=/data/public/${LAB_ENTRYPOINT} port=${LAB_HTTP_PORT}" >&2
