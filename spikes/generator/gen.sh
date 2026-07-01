#!/usr/bin/env bash
set -euo pipefail
deploy="${1:?path to deploy.dev.yml}"
out="${2:-out}"; mkdir -p "$out"

# mikefarah/yq (Go) reads the deploy file mounted read-only into the container.
# (The suite deploy file lives outside $PWD, so it must be mounted explicitly;
# mikefarah yq prints scalars raw by default — no -r flag.)
yq() { docker run --rm -v "${deploy}:/deploy.yml:ro" mikefarah/yq "$@"; }

engine="$(yq '.services.database.engine' /deploy.yml)"
version="$(yq '.services.database.version' /deploy.yml)"

# minimal engine->image map (extend in the real generator)
case "$engine" in
  mysql|mariadb) image="mariadb:11.8";;
  postgres)      image="postgres:17-alpine";;
  *) echo "unknown db engine: $engine" >&2; exit 1;;
esac

cat > "$out/compose.partial.yml" <<YAML
services:
  database:
    image: ${image}
    environment:
      MARIADB_ROOT_PASSWORD: secret
      MARIADB_DATABASE: lab
YAML

cat > "$out/app.env" <<ENV
SPRYKER_DB_ENGINE=${engine}
SPRYKER_DB_VERSION=${version}
SPRYKER_DB_HOST=database
APPLICATION_ENV=docker.dev
ENV

echo "GEN_OK engine=${engine} version=${version} image=${image}"
