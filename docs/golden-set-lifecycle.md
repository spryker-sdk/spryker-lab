# Golden-set lifecycle: storage, distribution, refresh, retention

A golden set is the physical output of a REAL `install + publish` against the
Spryker suite — never a logical dump — with a belt-and-braces
publish → drain → sync so the OpenSearch index is COMPLETE (non-empty doc
count asserted before snapshot). It snapshots the four physical data stores
Lab manages (`db`, `session`, `key_value_store`, `os` — MariaDB plus the two
split Valkey instances plus OpenSearch), quiesced via a generous
`lab down --timeout 120` before the copy.

## Storage and distribution

Local golden sets live under `$HOME/.lab/golden/<version>/` (the host CoW
clone source `lab up --seed` reads from), gitignored, never committed —
they run to multiple gigabytes per set. For CI and for sharing a set between
machines, the same set is baked into a GHCR OCI image,
`ghcr.io/<org>/lab-golden:<version>`, and restored on the runner via a
budget-gated full copy out of the pulled layer (see
`scripts/snapshot/bake-golden-image.sh` / `scripts/snapshot/ci-restore.sh`).

Rationale for OCI-over-artifact: content-addressed layer dedup across
versions, `docker pull` resume/caching on runners, and it reuses the proven
pull-and-run image-reuse path — versus a GitHub Actions artifact, which is a
flat re-download every run with a size cap.

**Dev-to-dev sharing (Phase 2): `lab snapshot export` / `import`.** One
machine pays the 10–15 min `snapshot build`; `export` streams the set as
`<version>.golden.tar.gz` (manifest-first, gzip — the suite demo set is
~536 MB raw), teammates `import` it into `~/.lab/golden/` in about a minute
and boot seeded (~20 s) without ever running install+publish. Import refuses
an already-present version (never overwrites a set a worktree may be seeding
from) and validates the manifest's format lock; the pinned-engine-image check
itself still happens at seed time, where a mismatch actually matters.

`ubuntu-latest` runners are ext4, which has no reflink, so the host `cp
--reflink`/APFS `cp -c` CoW path (`scripts/snapshot/seed-restore.sh`, macOS
only) must never be used there. CI's `ci-restore.sh` is honest about this: it
performs an explicit full copy, timed and gated by
`LAB_RESTORE_BUDGET_SECONDS` (default 120s) instead of claiming CoW it can't
deliver. The CI smoke workflow (`.github/workflows/golden-smoke.yml`) that
exercises this restore only boots the four datastore containers directly
against the restored data — it does not boot the application tier, since a
`LAB_DATA_DIR`-bound full-stack CI boot needs a suite checkout and app image
that don't exist yet in this phase. That full-stack CI lane is a Phase-3
deliverable; today's smoke proves the restore mechanism (budget, format lock,
real and complete data), not the whole stack.

## Refresh cadence

Rebuild a golden set when any of the following happen:

- **Schema changes broadly** — many Propel migrations land, or new modules
  are installed.
- **Demo/fixture data changes** — the suite's install/publish output would
  differ meaningfully from what the existing set carries.
- **A pinned datastore image digest bumps** — this is a hard format-lock
  boundary (see below): any engine digest bump invalidates EVERY existing
  golden set, not just the newest.

The version tag encodes date + engine (`YYYY-MM-DD-<engine>`, e.g.
`2026-07-02-mariadb`); a schema or demo change landing mid-day gets a new
date-suffixed (or `-r2`) tag rather than overwriting the same version. The
rebuild itself is the full `lab snapshot build` pipeline — a first-class,
documented operation, not an afterthought — which runs the real
install+publish, snapshots the four stores, and writes `manifest.json` with
the measured metrics.

A rebuild is the answer to cadence-driven drift, not to a single migration on
a feature branch. Day-to-day drift between a golden set's baked-in suite SHA
and a developer's worktree HEAD is handled by a base-plus-delta model
instead: `lab up --seed` warns when `propel:migration:check` finds pending
migrations against the restored base (comparing the manifest's `suite_sha`
against the current suite checkout's HEAD), and `lab up --seed --migrate`
applies them on top of the restored base rather than forcing a full rebuild
for a one-migration branch.

## Retention

`lab snapshot prune --keep <n>` (default 2) removes older golden sets under
`$HOME/.lab/golden` — multi-GB, date-named sets accumulate fast otherwise.
Prune only ever considers VALID sets (a subdir with a parseable
`manifest.json` whose `version` names the subdir itself, per `ListGolden` —
the directory name is the identity truth, so a stray copy whose manifest
claims another set's version can never redirect a deletion): among those it
keeps the `<n>` lexically-newest and `os.RemoveAll`s the rest, printing each
removed version and its recorded `TotalSizeBytes`. Any other subdir — no
manifest, unparseable manifest, or a manifest naming a different version;
junk left over from an aborted build, or something unrelated — is never
touched; prune only warns that it skipped it. `--keep 0` is refused
(exit 2): pruning down to zero sets would leave `lab up --seed` (via
`NewestGolden`) with nothing to select, so prune treats it as a usage error
rather than a valid "delete everything" request.

Selection for `lab up --seed` without an explicit `--golden` is
engine-aware: `NewestGolden` filters to the manifests whose `Engine` matches
the stack's `LAB_DB_ENGINE_KEY` (default `mariadb`) before taking the
lexical max, so a newer set built for a different engine can never win a
selection it isn't format-compatible with.

## Format-lock invalidation

A physical data dir is tied to the exact engine build that wrote its files —
MariaDB's on-disk format, OpenSearch's Lucene segment format, and so on are
not guaranteed stable across image versions. The manifest therefore records
each store's image as a digest-pinned reference
(`<repo>@sha256:...`), and `lab up --seed` / `lab snapshot verify` (backed by
`VerifyGoldenForStack`) refuse to seed a golden set whose recorded digest for
any of the four stores doesn't match the digest the current stack would run.
Bumping the `mariadb`, `opensearch`, or `valkey` pinned digest is therefore
always a golden-set-rebuild trigger — called out here explicitly so it is
never a silent surprise when a routine image bump quietly strands every
existing golden set.

## Matrix

Golden sets are per DB×DMS variant (see `design.md`'s CI section for the
matrix this phase targets): the version tag carries the engine
(`2026-07-02-mariadb`, `2026-07-02-postgres`, ...), so sets for different
engines coexist side by side under the same root without colliding, and
`snapshot list`/`snapshot prune`/`NewestGolden` all filter or group by that
engine tag rather than assuming a single engine per root.
