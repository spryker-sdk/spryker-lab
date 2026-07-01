#!/usr/bin/env bash
set -euo pipefail
deploy="${SUITE_DIR:-$HOME/www/suite}/deploy.dev.yml"
chmod +x gen.sh
./gen.sh "$deploy" out

# the emitted compose fragment must be valid
docker compose -f out/compose.partial.yml config -q
# and must reflect the deploy file's default engine (MariaDB truth)
grep -q 'image: mariadb' out/compose.partial.yml
grep -q 'SPRYKER_DB_ENGINE=mysql' out/app.env   # deploy.dev.yml declares engine: mysql (mariadb)
echo "GENERATOR_OK"
