#!/usr/bin/env bash
set -euo pipefail
src="${1:?src}"; dst="${2:?dst}"
mkdir -p "$(dirname "$dst")"
if [ "$(uname)" = "Darwin" ]; then
  cp -c -R "$src" "$dst"                 # APFS clonefile (true CoW)
  echo "COW=apfs-clonefile"
else
  # Probe real reflink support first: --reflink=always fails on ext4.
  probe="$(dirname "$dst")/.reflink-probe"
  if cp --reflink=always "$0" "$probe" 2>/dev/null; then
    rm -f "$probe"
    cp --reflink=always -R "$src" "$dst"
    echo "COW=reflink"
  else
    cp -R "$src" "$dst"                   # ext4: no reflink => FULL COPY
    echo "COW=NONE-full-copy (fs has no reflink, e.g. ext4 on ubuntu-latest)"
  fi
fi
