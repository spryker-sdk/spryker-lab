# Spryker Lab

Lean, fast, open-source local dev environment for the Spryker suite — one Go
binary (`lab`) that turns a suite checkout's `deploy.dev.yml` into a running
Docker Compose stack. Replaces DockerSDK **for local development only**;
DockerSDK keeps production.

## Prerequisites

- Docker (Compose v2), Go 1.22+, macOS/APFS (Linux dev-host support is planned)
- A Spryker suite checkout (default `$HOME/www/suite`, override with `SUITE_DIR`)

## Quick start

```bash
cd spryker-lab
make install          # `go install ./cmd/lab` -> puts `lab` on your $PATH
                      # (or `make build` for ./lab in the repo root)

# Point lab at your suite checkout (also mounted into the containers).
# Defaults to $HOME/www/suite; --deploy defaults to $SUITE_DIR/deploy.dev.yml.
export SUITE_DIR="$HOME/www/suite"

# Bring the stack up: generates .lab/ (compose, env, Caddyfile), pulls the
# published app image if none is present (no local 20-min build), starts the
# front-proxy + ONE app container serving every entry-point + sidecars,
# provisions the broker, and triggers the frontend assets build on first boot.
lab up                # bare form — uses the defaults above
# lab up -x           # ...same, with web Xdebug enabled in the app container
# lab up --deploy /path/to/deploy.dev.yml   # explicit override

# Trust the local CA (prints instructions; --install actually installs it)
lab trust --install
```

> **Installed `lab` (on `$PATH`) caveat:** everyday commands run from anywhere,
> but `lab snapshot build` and `lab up --seed` resolve helper scripts relative
> to the current directory. Run those two from the repo root, or export
> `LAB_SCRIPTS_DIR=<repo>/scripts/snapshot`.

The app image resolves in this order: `LAB_APP_IMAGE` env override →
locally-built `spryker-lab/app:local` → auto-pull of the CI-published
multi-arch `ghcr.io/spryker-sdk/spryker-lab/app:latest` (retagged locally).
Building locally stays possible for image hacking/offline:
`docker build -t spryker-lab/app:local -f images/app/Dockerfile.alpine images/app`.

Endpoints land on `https://*.spryker.local` (e.g. `yves.eu.spryker.local`).
If ports 80/443 are taken (e.g. by DockerSDK), set
`LAB_PROXY_HTTP_PORT=8880 LAB_PROXY_HTTPS_PORT=8443` before `lab up`.

## Seeding — skip the ~10-minute install

A **golden set** is a physical snapshot (MariaDB + 2× Valkey + OpenSearch)
taken after a real `install` + publish. Build it once, then every fresh
environment boots seeded in ~20 seconds:

```bash
./lab snapshot build --suite "$SUITE_DIR"   # real install+publish, ~10-15 min
./lab up --seed --deploy "$SUITE_DIR/deploy.dev.yml"   # seeded boot, ~20 s
```

**Team sharing — only one person ever pays the build:** export the set and
share the archive (network drive, release asset, …); everyone else imports it
in about a minute and boots seeded immediately:

```bash
./lab snapshot export                        # -> <version>.golden.tar.gz
./lab snapshot import 2026-07-10-mariadb.golden.tar.gz
./lab up --seed --deploy "$SUITE_DIR/deploy.dev.yml"
```

`--seed` picks the newest golden set for your DB engine (or `--golden <version>`),
refuses digest-mismatched sets (format lock) and a running stack, warns on
pending Propel migrations (`--migrate` applies them on top). Housekeeping:
`lab snapshot list | prune --keep 2 | verify`. Details:
[`docs/golden-set-lifecycle.md`](docs/golden-set-lifecycle.md).

## Daily commands

| Command | What it does |
|---|---|
| `lab up / down [--timeout s]` | start / stop the stack (`down` keeps data + proxy) |
| `lab console -- <args>` | `vendor/bin/console …` in the cli container (store/env injected) |
| `lab exec -- <bin> <args>` | any `vendor/bin` binary (codegen commands auto-reload the apps) |
| `lab cli` | interactive shell in the cli container |
| `lab testing -- codecept …` | test-env variant of exec |
| `lab jobs run [job]` | run a scheduler job once (list with no arg); supercronic runs them in the worker |
| `lab assets` | (re)build Yves/Zed/MP frontend assets (node:24 one-shot) |
| `lab generate` | regenerate `.lab/` without starting anything |

Run `lab` from this repo's root (it resolves `scripts/` relative to the cwd;
`LAB_SCRIPTS_DIR` overrides). State lives outside the repo:
`~/.lab/data/<project>` (live data dirs), `~/.lab/golden/` (snapshots) —
`LAB_DATA_DIR` / `LAB_GOLDEN_ROOT` override.

## What runs

Per worktree — **9 containers total**: ONE FrankenPHP `app` container serving
every entry-point (Yves, Zed/backoffice, 4× Glue, backend-gateway, … —
host-routed site blocks in a single process; the front controllers select the
application, so no per-app process is needed), a `cli` container, a `worker`
(queue consumer + supercronic OMS scheduler), MariaDB, session + key-value
Valkey, RabbitMQ (vhost/user provisioned on every `up`), OpenSearch, Mailpit —
plus one shared always-on Caddy front-proxy that host-routes
`*.spryker.local`. Xdebug: `LAB_XDEBUG=1` (baked in, off by default).

## Docs

- [`docs/design.md`](docs/design.md) — goals, topology, decisions, roadmap (Phases 2–4)
- [`docs/measurements/phase1d-golden-scale.md`](docs/measurements/phase1d-golden-scale.md) — live-verified numbers
- [`docs/phase0-decision.md`](docs/phase0-decision.md), [`FINDINGS.md`](FINDINGS.md) — de-risk evidence
- [`docs/plans/`](docs/plans/) — per-slice implementation plans

## Status

**Phase 1 (MVP): code-complete** — generator, app image, up/routing, exec
layer, worker/broker/assets, golden snapshot seeding; live-verified end-to-end
(see measurements). CI lanes and multi-worktree scale are Phase 2/3
(designed, not built).
