# Handoff: suite `master` install blocker (2026-07-13)

## Task that led here

Set up `spryker-lab` against the suite checkout at `/Users/reneklatt/www/suite`
(default `SUITE_DIR`) for local testing, per the repo README's quick-start +
golden-set-seeding flow. Suite checkout is on `master` @ `5f7c17fc9ba`, working
tree clean throughout this session.

## Lab/Docker-side issues hit and resolved (not the blocker — background only)

These were all environment gaps on this machine, fixed along the way, no
code changes to `spryker-lab` itself:

1. `ghcr.io/spryker-sdk/spryker-lab/app:latest` pull denied → needed
   `docker login ghcr.io`. After login: `manifest unknown` — the tag doesn't
   exist on GHCR at all. Worked around by building locally:
   `docker build -t spryker-lab/app:local -f images/app/Dockerfile.alpine images/app`.
2. `lab`'s digest-resolution step (`internal/generate/images.go`,
   `ResolveImageDigest`) requires every sidecar image already pulled locally
   **by the exact tag it references** (`docker image inspect <tag>`), not just
   by digest. Had to `docker pull` all of: `mariadb:11.8`,
   `valkey/valkey:8-alpine`, `opensearchproject/opensearch:1.3.20`,
   `rabbitmq:4.1-management-alpine`, `axllent/mailpit:latest`, `caddy:2-alpine`,
   `node:24`. This will hit anyone on a clean machine — worth a README callout
   or a `lab pull`-style helper.
3. An existing golden set (`~/.lab/golden/2026-07-07-mariadb`) was refused by
   `--seed`'s format-lock: it was built against an older `mariadb:11.8` digest
   than what's pullable now (upstream tag moved). This is the format-lock
   working as designed (per `docs/golden-set-lifecycle.md`), not a bug —
   just meant a fresh `lab snapshot build` was needed.
4. Suite checkout had no `config/Shared/config_local.php` (gitignored) —
   `docker.dev` install aborts in `setup:init-db` without OAuth config. Created
   it mirroring the dev-only block in `config/Shared/common/config_oauth.php`
   (same non-production values already visible there, e.g. secret `abc123`).
   This matches a known gap already called out in
   `docs/handover-phase1.md` §4.1 ("Lab should generate/seed this itself —
   open follow-up").

## The actual blocker: suite `master` cannot complete its own install

`lab snapshot build` (which runs a real `install`) aborts every time in the
`api:generate` step for both `Glue` and `GlueStorefront`:

```
[critical] Error thrown while running command "'api:generate'".
Message: "Class \"Spryker\ApiPlatform\Metadata\Property\NestedObjectPropertyMetadataFactory\" not found"
FAIL: install failed
```

**This reproduced 3 times, including after a full Symfony cache wipe**, so it
is not a stale-cache artifact:

- Attempt 1: fresh install, `Glue` app, container hash `ContainerY5jQ792`.
- Attempt 2 (after I mistakenly assumed a fix landed): same error, same hash,
  same app.
- Attempt 3 (after `rm -rf data/cache/Glue/dockerdev/*`, forcing a full
  regenerate): **new** container hash (`ContainerUedWBkp`), **different app**
  (`GlueStorefront` this time) — identical missing-class error. A freshly
  compiled container failing the same way rules out a caching issue.

### What's actually missing

Neither `Spryker\ApiPlatform\Metadata\Property\NestedObjectPropertyMetadataFactory`
nor `Spryker\ApiPlatform\Generator\NestedObjectClassGenerator` exist anywhere
in the `master` checkout:

```
grep -rli "NestedObjectPropertyMetadataFactory" src/ vendor/ config/   # → nothing
```

No `.php` file defines them, no `services.php`/config file references them by
name, no composer classmap entry, nothing. Confirmed by inspecting the
compiled container source directly
(`data/cache/GlueStorefront/dockerdev/Container*/…DockerdevContainer.php`):
it generates a real `new \Spryker\ApiPlatform\Metadata\Property\NestedObjectPropertyMetadataFactory(...)`
call as a decorator (`.inner` pattern) around
`api_platform.metadata.property.metadata_factory` — i.e. something in the
compiled service graph genuinely expects this class to exist and be wired as
a decorator, but the class, and whatever declares that decoration, is not
present anywhere in the `master` tree.

**I could not locate the exact registration site** (which file declares
`->decorate('api_platform.metadata.property.metadata_factory')` for this
class) within `src/Spryker/ApiPlatform/resources/config/services.php` — that
file has no matching `use`, `set()`, or `decorate()` call, and no `->load()`
glob-style registration either. It must come from elsewhere in the suite
(another module, or app/Glue-kernel-level Symfony config) that wasn't
searched exhaustively. **Open question for whoever picks this up.**

### Where the missing code actually lives

Both classes exist, fully implemented with a working generator + tests, only
on branch `bugfix/cc-39249-api-platform-yaml-lacks-typed-nested-object`
(3 commits, PR #818 "API Platform: project-defined canonical nested objects
(CC-39249)"), checked out in a worktree at
`/Users/reneklatt/www/suite/.claude/worktrees/bugfix/cc-39249-api-platform-yaml-lacks-typed-nested-object`.

**Explicit instruction from René: do not solve this by merging/checking out
that branch or worktree.** `master` itself, as checked out at
`/Users/reneklatt/www/suite`, is expected to install cleanly on its own. That
it currently doesn't — while apparently depending on code that only exists on
an unmerged branch — indicates something is wrong on `master` itself (a
partial/broken merge, a reverted commit that left a dangling reference, or a
missing composer package that was supposed to ship these classes). This is a
suite-code issue, not a `spryker-lab` issue.

## Current local machine state (as of this session)

- `spryker-lab/app:local` image: built, present.
- All required sidecar images (mariadb, valkey, opensearch, rabbitmq,
  mailpit, caddy, node): pulled, present.
- `~/.lab/golden/2026-07-07-mariadb`: stale (format-lock will refuse it),
  not deleted.
- No new golden set was successfully built.
- No `lab` stack is currently running; ports 80/443 free.
- `/Users/reneklatt/www/suite/config/Shared/config_local.php`: created this
  session (gitignored, dev-only OAuth values).
- `/Users/reneklatt/www/suite/data/cache/Glue/dockerdev/` and
  `GlueStorefront/dockerdev/`: cleared/regenerated during diagnosis, safe
  (generated cache).

## Suggested next step

Someone with more context on the `ApiPlatform` module and how
`master`/CC-39249 relate should determine: is `master` missing a merge it
should already have, or missing a composer package version bump, or is
CC-39249 not actually meant to be required for a base install (in which case
something else on `master` shouldn't be referencing it)? Once `master` can
complete a plain `install` on its own, retry:
`./lab snapshot build --suite "$HOME/www/suite"` from `/Users/reneklatt/www/spryker-lab`.
