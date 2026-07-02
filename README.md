# Spryker Lab

Lean, fast, open-source local + GitHub Actions dev environment for the Spryker
suite. Replaces DockerSDK **for local development only**; DockerSDK keeps production.

## Docs

- **Design:** [`docs/design.md`](docs/design.md) — goals, topology, decisions.
- **Phase 0 decisions:** [`docs/phase0-decision.md`](docs/phase0-decision.md) — the MVP choices, with rationale.
- **Findings:** [`FINDINGS.md`](FINDINGS.md) — evidence from the Phase-0 de-risk spikes.
- **Plans:** [`docs/plans/`](docs/plans/) — implementation plans (Phase 0 de-risk; Phase 1a generator core; 1b–1e to follow).

## Status

**Phase 0 (de-risk): complete.** Six runnable spikes under [`spikes/`](spikes/) prove the load-bearing
assumptions (FrankenPHP serves Spryker; authoritative PHP ext set on Alpine; LavinMQ speaks Spryker's
AMQP + management API; APFS clonefile snapshot restore; Caddy host-routing; deploy.dev.yml → compose
generation). Decisions are fixed in `docs/phase0-decision.md`.

**Phase 1 (MVP): in planning.** Decomposed into 1a (Go generator core) → 1b (FrankenPHP app image) →
1c (`lab up`/down + routing) → 1d (golden snapshot seeding) → 1e (cli command execution).

## Running a spike

Each `spikes/<name>/` has a `verify.sh`. They use high, non-conflicting host ports so they don't collide
with a running DockerSDK stack. Some (Spike B/F) read `~/www/suite` read-only; override with `SUITE_DIR`.
