# DockerSDK CLI Alignment Plan for `lab`

Goal: make the `lab` CLI a low-friction drop-in for developers currently using
Spryker's DockerSDK (`docker/sdk <command>`), by aligning command names,
defaults, invocation ergonomics, and the in-container mount path.

Scope of this document: investigation + plan only. Nothing here has been
implemented. All file/function references are real and were confirmed against
the current tree (`phase-2-consolidation` branch).

Sources inspected:
- lab: `cmd/lab/main.go`, `cmd/lab/seed.go`, `internal/generate/*.go`,
  `internal/exec/*.go`, `images/app/**`, `README.md`.
- DockerSDK: `/Users/reneklatt/www/suite/docker/` (the `docker/sdk` bash CLI,
  `bin/command/**`, `generator/src/templates/**`).

---

## 1. DockerSDK vs `lab` command mapping

DockerSDK's full runtime command surface (from `bin/command/**` registrations)
mapped to the nearest `lab` subcommand (`cmd/lab/main.go` switch, lines 84-432).

| DockerSDK command | Purpose | Nearest `lab` command | Gap / notes |
|---|---|---|---|
| `bootstrap` / `boot` | Generate compose/env from deploy file (defaults to `deploy.local.yml`/`deploy.yml`) | `lab generate` | Close. lab writes compose + env + Caddyfiles; DockerSDK bootstrap also builds images. lab folds image acquisition into `up` (`ensureAppImage`, main.go:691). |
| `up` | Build + run + install demo data | `lab up` | Semantics differ: DockerSDK `up` runs a full install+demo-data on first boot; lab `up` boots and optionally seeds a golden set (`--seed`). DockerSDK `up --build/--assets/--data/--jobs` re-run sections; lab has `--no-assets`/`--no-broker-init` opt-outs and `--seed/--golden/--migrate`. |
| `run` / `start` | Start containers (no rebuild) | `lab up` (idempotent) | lab has no build/no-build split; `up` is idempotent and re-generates. |
| `down` | Stop + remove containers | `lab down` | Match. lab adds `--proxy` (also stop shared front-proxy) and `--timeout`. |
| `stop` | Stop (keep) containers | — | No lab equivalent. Low priority (dev restarts via down/up). |
| `restart` | Restart containers | — | No lab equivalent; `lab down && lab up`. |
| `cli` | Interactive/one-shot cli container | `lab cli` | Match (both run in a cli service). |
| `console` | Run Spryker console command | `lab console` | Match. lab adds post-codegen freshness follow-ups (`exec.RegeneratesCode`). |
| `testing` | cli in testing env | `lab testing` | Match. |
| `exec <service> <cmd>` | Exec in a **named** service | `lab exec <cmd>` | **Semantic gap:** DockerSDK targets an arbitrary service by name; lab `exec` always runs in the `cli` service (plan.go: fixed `cli`, `--workdir /app`). lab cannot exec into e.g. `broker`/`database`. |
| `ps` | Container status | — | No lab equivalent; `docker compose -p <project> ps`. |
| `logs` | Tail application exception logs | — | No lab equivalent. Matters for daily debugging. |
| `jobs start/stop/clean` | Scheduler jobs | `lab jobs` | Match (lab has jobs; verify subverbs align). |
| `demo` / `demo-data` | Load demo data by section | `lab up --seed` (golden set) | Different mechanism (golden snapshot vs. live install recipe). No section-scoped demo loader. |
| `pull` | Pull external images | (folded into `lab up`) | `ensureAppImage` pulls/retags the app image; no standalone `pull`. |
| `wait <service...>` | Wait for services healthy | (folded into `up --wait`) | lab boots with compose `up --wait`; no standalone wait. |
| `config` | Print resolved deploy file | — | No lab equivalent (internal `deploy.Parse`). |
| `install` | Print host-setup instructions | `lab trust` (partial) | lab `trust` handles the local-CA trust step; no broader host-setup printout. |
| `clean` / `clean-data` / `reset` / `prune` | Remove containers/images/volumes/data | — | No lab equivalent. `lab snapshot prune` is unrelated (prunes golden sets). Matters occasionally. |
| `trouble` | Diagnostics | — | No lab equivalent. |
| `sync` | Mutagen code sync | — (N/A) | lab bind-mounts the suite directly (no mutagen), so no sync needed. |
| — | Trust local CA into system store | `lab trust [--install]` | **lab-only.** DockerSDK trusts differently. |
| — | Golden data snapshot lifecycle | `lab snapshot build/list/prune/verify/export/import` | **lab-only** headline feature (fast seeded boots). |
| — | First-boot frontend assets build | `lab assets` / `up --no-assets` | lab-only dedicated command; DockerSDK folds assets into `up --assets`. |

**Gaps that matter most for daily dev workflow (priority order):**
1. `lab up` terseness (no default deploy) — friction on every single boot.
2. `lab logs` — developers rely on `docker/sdk logs` constantly.
3. `lab ps` — quick status check.
4. `lab exec <service>` targeting arbitrary services (currently cli-only).
5. `lab restart` / `stop` convenience verbs.

(1) is the highest-leverage and is a Quick Win below. (2)-(5) are follow-on
verb additions, called out in the phased rollout.

---

## 2. Quick wins

Three low-risk, high-adoption-impact changes. All are in Go (`cmd/lab`), none
require an image rebuild.

### 2.1 Decent defaults — make `lab up` terse

**Ask:** `lab up --deploy "$HOME/www/suite/deploy.dev.yml"` should collapse to
`lab up`.

**Current state.** `--deploy` is hard-required in two places:
- `cmd/lab/main.go:88-96` — `generate`: `deployPath` default `""`, then
  `if *deployPath == "" { error: --deploy is required; return 2 }`.
- `cmd/lab/main.go:116,130-133` — `up`: same pattern.

The helper already exists: **`defaultDeployPath()` (main.go:505-511)** returns
`$SUITE_DIR/deploy.dev.yml`, falling back to `~/www/suite/deploy.dev.yml`. It is
already used by the exec-family (`runExecLike`, main.go:735-737). The exec
commands already "just work" with no `--deploy`; `up`/`generate` simply don't
reuse the helper yet.

**Change (concrete):**
- `up` (main.go:130-133): replace the `--deploy is required` guard with
  ```go
  if *deployPath == "" {
      *deployPath = defaultDeployPath()
  }
  ```
  `deploy.Parse(*deployPath)` at main.go:134 then surfaces a clear
  "cannot read <path>" error if the default is absent — better UX than
  "--deploy is required".
- `generate` (main.go:93-96): same substitution.
- Downstream references stay valid: `filepath.Dir(*deployPath)` (main.go:234,
  passed to `checkMigrations`) still resolves because the default is an
  absolute path.
- Update the top-level usage string (main.go:81) to drop the mandatory
  `--deploy` and show `lab up` as the primary form; keep `--deploy` documented
  as an override.

**Note on DockerSDK parity of the default filename.** DockerSDK bootstrap
defaults to `deploy.local.yml` then `deploy.yml` (bootstrap.sh:47); lab
standardises on `deploy.dev.yml`. Keep lab's `deploy.dev.yml` default (it is the
established convention across every lab command and the snapshot pipeline) — do
not chase DockerSDK's filename here; the `--deploy` override covers the edge
case.

**Effort:** ~10 lines across 2 call sites + usage string + test updates in
`cmd/lab/main_test.go` (the tests currently assert the "--deploy is required"
exit path — those assertions must flip to "defaults to $SUITE_DIR/...").
**Risk:** very low.

### 2.2 `lab` on PATH

**Ask:** developers type `lab up`, not `./lab up`.

**Recommended approach: `go install` + a `make install` convenience target.**
- Primary: `go install spryker-lab/cmd/lab@latest` is not possible for a
  private/local module path, so document the local form:
  `go install ./cmd/lab` (run from the repo root) — drops `lab` into
  `$(go env GOPATH)/bin` (usually `~/go/bin`, commonly already on PATH).
- Convenience: add a `Makefile` (none exists today) with:
  - `make build` → `go build -o lab ./cmd/lab` (matches README:17).
  - `make install` → `go install ./cmd/lab` (or symlink `./lab` into
    `/usr/local/bin/lab`).
- Do **not** add a `lab install-self` subcommand — it adds a code path and a
  self-relocating binary for no benefit over `go install`.

**Interaction with `os.Executable()` / script resolution (important):**
- `runSnapshotBuild` (main.go:547-612) sets `LAB=<os.Executable()>`
  (main.go:566-569) so `build-golden.sh` drives the *same* binary. This keeps
  working with an installed binary — no change needed.
- **But** `resolveScriptPath` (`cmd/lab/seed.go:46-57`) locates
  `scripts/snapshot/build-golden.sh` relative to **cwd** (or `LAB_SCRIPTS_DIR`).
  A globally-installed `lab` run from an arbitrary directory will fail
  `lab snapshot build` / `lab up --seed` (seed-restore.sh) with
  "could not find ...; set LAB_SCRIPTS_DIR". Likewise `ensureAppImage`'s error
  message (main.go:705) suggests a repo-relative
  `docker build -f images/app/Dockerfile.alpine`.
  - **Everyday commands are unaffected** (`up`, `down`, `exec`, `console`,
    `cli`, `testing`, `assets`, `jobs`, `trust`) — none depend on repo-relative
    scripts. Only the snapshot/seed pipeline does.
  - **Recommendation:** document that `snapshot build` and `--seed` should be
    run from the repo root, OR that developers export
    `LAB_SCRIPTS_DIR=$HOME/www/spryker-lab/scripts/snapshot`. Optionally, later,
    embed the scripts (`go:embed`) and write them to a temp dir at runtime so an
    installed binary is fully location-independent — a Phase 2 nicety, not a
    quick win.

**Effort:** trivial (Makefile + README section). **Risk:** very low; just
document the `LAB_SCRIPTS_DIR`/cwd caveat for snapshot/seed.

### 2.3 `lab up -x` to enable web Xdebug

**Ask:** a short flag to enable web Xdebug, mirroring DockerSDK's `-x`
(which sets `SPRYKER_XDEBUG_ENABLE=1`, see deploy.sh:13). Today lab only has the
`LAB_XDEBUG=on` env var for web debugging (no flag) plus the per-exec
`lab exec --xdebug` path for CLI debugging.

**How web Xdebug threads today (to mirror):**
- `internal/generate/appservices.go:166-168` calls `xdebugEnv()` and merges its
  result into the `app` service's environment.
- `xdebugEnv()` (appservices.go:289-302) reads `LAB_XDEBUG` (+ optional
  `LAB_XDEBUG_CLIENT_HOST`/`_PORT`) and returns `{"LAB_XDEBUG":"on", ...}` or
  `nil`.
- The app image entrypoint (`images/app/rootfs/usr/local/bin/lab-entrypoint.sh`)
  flips xdebug from `mode=off` to `mode=debug start_with_request=yes` when the
  container sees `LAB_XDEBUG=on`.

**Design for `-x`:** `xdebugEnv()` reads process env directly, so the cleanest
thread is to set the env var from the flag *before* `generate.Generate` runs,
keeping the generator untouched:
- In `up` (main.go:113-...), add `xdebug := fs.Bool("x", false, "enable web
  Xdebug in the app container (equivalent to LAB_XDEBUG=on)")`. Go's `flag`
  supports single-dash short flags directly (`-x`).
- Before the `generate.Generate` call (main.go:153), add:
  ```go
  if *xdebug {
      os.Setenv("LAB_XDEBUG", "on")
  }
  ```
  Then `xdebugEnv()` picks it up with zero generator changes, and the existing
  `LAB_XDEBUG_CLIENT_HOST/_PORT` env overrides still apply.
- Cleaner alternative (more explicit, slightly more code): add an `xdebug bool`
  parameter to `generate.Generate` → `AppServices` → `xdebugEnv`, so the flag is
  threaded as data rather than via `os.Setenv`. Prefer the env-set approach for
  the quick win (one call site, no signature churn across
  `Generate`/`AppServices`/tests); revisit the parameter thread if a broader
  config-struct refactor happens.
- Also wire `-x` into `generate` for symmetry (so `lab generate -x` emits an
  xdebug-enabled compose).

**Keep the `LAB_XDEBUG` env var** — it is the mechanism the image contract and
`snapshot build` env-passthrough rely on; the flag is sugar on top. Document
`-x` as the ergonomic front door and `LAB_XDEBUG`/`LAB_XDEBUG_CLIENT_HOST`/
`_PORT` as the advanced knobs.

**Consistency note:** DockerSDK's `-x` on `cli`/`console`/`testing` enables CLI
Xdebug; lab's equivalent is the existing `--xdebug` shared flag
(`internal/exec/parse.go:127`, `plan.go:43-55`). Consider also accepting `-x`
as an alias for `--xdebug` on the exec-family for full parity (small addition in
`parseSharedFlag`).

**Effort:** small (~6 lines for `up`, plus tests). **Risk:** low.

---

## 3. Mount path: `/data` (DockerSDK) vs `/app` (lab)

**Problem.** DockerSDK mounts the project at **`/data`** inside every app
container (confirmed: `generator/src/templates/application-volumes.yml.twig:4`
`- ./:/data`; `generator/Dockerfile:8` `WORKDIR /data`; codebase scripts operate
on `/data/vendor`, `/data/src/Generated`). lab mounts the suite at **`/app`**.
Developers' PhpStorm path mappings (host suite ↔ container path), CLI muscle
memory, and any tooling that assumes `/data` all break when switching to lab —
a real adoption tax.

### Blast radius (every `/app` reference tied to the code mount)

Go generator (`internal/generate`):
- `appservices.go`: `${SUITE_DIR:-../suite}:/app` in **app** (line 177),
  **cli** (223), **worker** (254), **assets** (95); `WorkingDir: "/app"` in
  assets (100), cli (224), worker uses console by absolute path; PATH entry
  `cliEnv["PATH"] = "/app/vendor/bin:..."` (216); plus doc comments (79-81,
  159-165).
- `caddy.go`: `AppCaddyfile` doc root `root * /app/public/%s` (line 46).
  **Careful:** the `/lab-health` handle uses `root * /app-health` (caddy.go:38)
  — that is a **separate baked directory**, NOT under the code mount. It must
  **not** be renamed. A naive `s#/app#/data#` would wrongly rewrite
  `/app-health` and break the healthcheck.

exec (`internal/exec`):
- `plan.go:58`: `--workdir /app` for every `exec/console/cli/testing`
  invocation.

App image (`images/app`) — baked into the **published GHCR image**
(`ghcr.io/spryker-sdk/spryker-lab/app:latest`), so changes here require an
image rebuild + republish via `.github/workflows/app-image.yml`:
- `Dockerfile.alpine:66` `WORKDIR /app` (overridable per-service by compose
  `working_dir`, so not strictly load-bearing if every service sets it — but
  should be consistent).
- `rootfs/usr/local/bin/lab-worker:24` `CONSOLE=/app/vendor/bin/console` —
  **load-bearing**: the worker invokes console by this absolute path. Breaks if
  the mount moves and this isn't updated. This is the single hard reason an
  image rebuild is required.
- `rootfs/etc/frankenphp/Caddyfile.tmpl:19` `root * /app/public/__LAB_ENTRYPOINT__`
  — **legacy/unused** in Phase 2: the app service mounts the *generated*
  `caddy/app.Caddyfile` over `/etc/frankenphp/Caddyfile` (appservices.go:178),
  so the baked template is not the active config. Update for hygiene.
- `rootfs/usr/local/bin/lab-render-caddyfile.sh:34` — echo/log string only
  (the renderer is also legacy in Phase 2). Cosmetic.
- `verify-frontcontroller.sh:14` `-v "${SUITE}:/app:ro"` — a dev/CI smoke
  script. Update for consistency.
- `/app-health/lab-health` (health body) — **unrelated**, keep as-is.

Health checks:
- `appservices.go:201` curls `http://localhost:80/lab-health` — a URL path, not
  a filesystem path. **Unaffected** by the mount move.

Test fixtures (regenerate/update):
- `internal/generate/testdata/compose.golden.yml`,
  `internal/generate/testdata/app.Caddyfile.golden`, and `/app` assertions in
  `appservices_test.go`, `caddy_test.go`, `compose_test.go`,
  `cli_service_test.go`, `exec_cmd_test.go`, `main_test.go`.

Docs:
- `README.md`, `images/app/README.md` (document root `/app/public/<App>`).

### Effort / risk estimate

- **Go changes:** mechanical but repeated. Best done by introducing a single
  exported constant, e.g. `generate.SuiteMountPath = "/data"` (and a matching
  `exec` constant or shared reference), then replacing the ~9 literal `/app`
  code-mount occurrences with it. ~1-2 hours including test-fixture
  regeneration. **Risk: low** (compiler + golden tests catch drift), provided
  `/app-health` and the `/lab-health` URL are left untouched.
- **Image rebuild + republish:** required because `lab-worker`'s
  `CONSOLE=/app/vendor/bin/console` is baked in. Rebuild the multi-arch image
  and push via CI (`.github/workflows/app-image.yml`). This is the real cost and
  the coordination point: `lab up` pulls `PublishedAppImage`, so the new image
  must be published before/with the Go change or existing worktrees mixing an
  old image with new `/data` compose will break (worker console path mismatch).
  Sequence the image publish first, then ship the Go change. ~half a day
  including a rebuild + smoke.
- **Total:** roughly one focused day, dominated by the image rebuild/publish and
  end-to-end smoke, not the code edit.

### Recommendation

**Switch to `/data` (hard switch, not configurable).** Rationale:
- It is the single highest-value adoption change after terse defaults: it
  removes the PhpStorm path-mapping re-config that every DockerSDK migrant would
  otherwise hit, and matches muscle memory / any `/data`-assuming tooling.
- The mount path has exactly one correct value for parity; making it
  configurable (`LAB_SUITE_MOUNT`) would thread a variable through the
  generator, the image scripts (`lab-worker`), and every doc for no real benefit
  — configurability here is complexity without a use case. Reject dual-support.
- The blast radius is well-bounded and compiler/golden-test-guarded; the only
  genuine subtlety is not touching `/app-health` and the `/lab-health` URL.

**Caveat / sequencing:** because the app image is published and pulled, land the
image rebuild+publish first (worker console path + WORKDIR + legacy template),
then the Go generator switch in lockstep, and bump/pin the image reference so a
half-updated stack can't arise. Announce the cutover (developers re-`lab up` to
pull the new image).

**Migration caveat — invalidated caches & golden sets (verified the hard way).**
Spryker bakes ABSOLUTE paths into its compiled caches (`data/cache/**`: the
Symfony config-cache resource lists, the Twig template file lists, the DI
container) and generates them during `install`. A stack/golden built at `/app`
therefore carries `/app`-baked artifacts; after the mount moves to `/data` the
app 500s with `filemtime(): stat failed for /app/...`. So the cutover is NOT
just an image+code change — it also requires **regenerating install artifacts at
`/data`**:
- Do NOT try to patch a running stack by `rm -rf data/cache/*` and re-requesting:
  `cache:clear`'s EventBehavior post-hook queries the DB (needs the Propel
  runtime map) before the map is regenerated → a circular "Database map was not
  initialized" abort. Confirmed.
- The correct path is a **clean golden rebuild at `/data`** (`lab snapshot build`
  after the image+code switch): a from-scratch install builds the Propel map
  first, in order, and produces a `/data`-consistent golden. Any previously
  shared golden set (built at `/app`) must be re-built and re-distributed.
- Add this to the cutover announcement: developers on a seeded workflow must
  re-import the new `/data` golden (or re-run `lab snapshot build`), not just
  re-`lab up`.

---

## 4. Phased rollout recommendation

Ordered for maximum adoption impact per unit of effort/risk.

**Phase A — Quick wins (ship first; hours, no image rebuild).**
1. Default `--deploy` to `defaultDeployPath()` in `up` and `generate`
   (§2.1) — makes `lab up` "just work". Highest leverage, lowest risk.
2. `Makefile` + README PATH-install section; document the `LAB_SCRIPTS_DIR`/cwd
   caveat for `snapshot build`/`--seed` (§2.2).
3. `lab up -x` web-Xdebug flag (+ optionally `-x` alias on the exec-family)
   (§2.3).

These three are independent, individually shippable, and collectively make the
common path (`lab up`, `lab up -x`, global `lab`) match DockerSDK ergonomics.

**Phase B — Mount path parity (one coordinated change; ~1 day).**
- Switch the code mount to `/data` (§3): rebuild+publish the app image first,
  then land the Go generator switch behind a single `SuiteMountPath` constant,
  regenerate golden fixtures, smoke `up` end-to-end, and announce the re-`up`.
- Do this after Phase A so terse defaults are already in developers' hands when
  they re-onboard onto the new mount.

**Phase C — Verb gap-fill (incremental; per-verb).**
- `lab logs` (tail app exception logs) and `lab ps` (compose status) — the two
  most-missed daily verbs. Thin wrappers over `docker compose -p <project>`.
- `lab restart` / `lab stop` convenience verbs.
- `lab exec <service> <cmd>` targeting arbitrary services (generalise
  `internal/exec/plan.go`'s fixed `cli` target).
- Lower priority: `config`, `trouble`, `clean`/`reset` analogs.

**Explicitly out of scope / intentionally divergent:**
- `sync` — lab bind-mounts directly; mutagen is not applicable.
- `demo`/`demo-data` recipe loading — lab's golden-snapshot `--seed` is the
  deliberate, faster replacement; don't reimplement the live install recipe.
- Keep lab-unique features (`snapshot *`, `trust`, dedicated `assets`) as
  differentiators, not gaps to close.

---

## Appendix: key file/function index

- Command switch: `cmd/lab/main.go:84-432`.
- Default deploy path helper (reuse for §2.1): `defaultDeployPath()`
  `cmd/lab/main.go:505-511`.
- Default suite dir: `defaultSuiteDir()` main.go:517-522.
- App image pull/retag: `ensureAppImage()` main.go:691-711.
- Snapshot build (os.Executable/LAB): `runSnapshotBuild()` main.go:547-612.
- Script resolution (install-path caveat): `resolveScriptPath()`
  `cmd/lab/seed.go:46-57`.
- Web Xdebug env: `xdebugEnv()` + merge, `internal/generate/appservices.go:166`,
  `:289-302`.
- Code-mount literals: `internal/generate/appservices.go:95,100,177,216,223,224,254`.
- App doc root: `AppCaddyfile` `internal/generate/caddy.go:46` (health root
  `/app-health` at :38 — do not rename).
- Exec workdir: `internal/exec/plan.go:58`.
- Baked worker console path: `images/app/rootfs/usr/local/bin/lab-worker:24`.
- DockerSDK mount source of truth:
  `/Users/reneklatt/www/suite/docker/generator/src/templates/application-volumes.yml.twig:4`
  (`./:/data`) and `generator/Dockerfile:8` (`WORKDIR /data`).
- DockerSDK `-x`/`-v`/`-t` flags: `bin/command/deploy.sh:11-14`.
</content>
</invoke>
