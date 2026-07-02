# Spryker Lab — Phase 1e: CLI Command Execution (`lab exec` / `console` / `cli` / `testing`) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking. **Execution note:** any step that touches a real Docker stack (marked **[STACK]**) can stall a subagent past the 600 s tool limit — run those steps foreground/bounded from the controller yourself; do NOT delegate them to a background subagent.

**Goal:** Add the `cli` compose service (the Phase-1b FrankenPHP image, command overridden to stay alive) and the `lab` subcommands that run any of Spryker's ~45 `vendor/bin` binaries inside it: the core primitive `lab exec -- <cmd> [args…]`, plus the sugar `lab console …`, `lab cli` (interactive shell), and `lab testing …` (testing-store context). With a stack up, `lab console` runs a Spryker console command, `lab exec codecept …` and `lab exec spryker-ci …` work, store/env context is applied, code-regenerating commands trigger an app reload + targeted cache clear, and non-interactive invocations never stall for want of a TTY.

**Architecture:** Almost all of this slice is pure argument-parsing and `docker compose exec` command-construction inside the existing `lab` Go binary (`cmd/lab` `run(args, stdout, stderr) int`). The build lives in `internal/exec`: a pure `Plan(opts) ExecPlan` function turns parsed flags into a fully-formed `docker compose exec` argv (TTY flags, `--workdir`, `-e` store/env injection, the binary + its args), and a thin runner shells out to `docker`. Keeping the argv construction pure means the test loop is fast Go tests that assert the exact argv — TTY logic, store injection, `--` passthrough, alias expansion — with zero Docker in the loop. A single bounded integration smoke (`lab console` against a running stack) is the only Docker step. The `cli` service is a new entry in the generated compose file (Phase 1a/1c generator), so a small addition to the compose generator emits it.

**Tech Stack:** Go 1.22+ (same binary as Phase 1a). No new third-party modules — `os/exec` and the stdlib are enough; `gopkg.in/yaml.v3` (already a dep) is reused only for the compose-service struct in the generator addition. Docker/Compose used only in the final integration smoke, not in the unit loop.

**Design spec:** `docs/design.md` (the "CLI & command execution" section)
**Phase-0 decisions:** `docs/phase0-decision.md`
**Plan format reference:** `docs/plans/phase1a-generator-core.md`
**Real binary set (read-only reference):** `~/www/suite/vendor/bin` (45 binaries: `console`, `glue`, `yves`, `install`, `spryker-ci`, `codecept`, `phpstan`, `phpcs`, `phpunit`, `propel`, `spryk-run`, `rector`, …)

## Post-review amendments (2026-07-02) — binding; override conflicting text below

The 1c plan is now written; every "assumed interface" below is **resolved by the
plans/README contract + the 1c plan**, and several of this plan's assumptions
turned out wrong. Corrections:

1. **The `cli` service definition is 1c's, adopted verbatim** (this plan's Task 2
   emitted a broken one): suite mounted at **`/app`** (`${SUITE_DIR:-../suite}:/app`),
   `working_dir: /app`, env = the reconciled **`SPRYKER_*`** contract (1c's
   inline `SprykerEnv` map / `env_file: env/spryker.env`). This plan's
   `.:/data` mount (the `.lab` output dir — `vendor/bin/*` does not exist there)
   and `env_file: env/app.env` (the `LAB_*` reference file — `console` cannot
   connect to anything with it) are **void**. `Plan()`'s `--workdir` is `/app`.
2. **`generate.AppImage` is defined ONCE, in 1c** (`spryker-lab/app:local`).
   Task 2's guarded re-declaration is dropped — do not redeclare the const
   (two declarations in one package is a compile error).
3. **`generate.AppServiceNames` is populated by 1c** with the full sorted
   per-endpooint slug list (`app-yves-eu` … `app-backend-api-eu`). There is **no
   service named `app`**; the `["app"]` default is void. `FreshnessPlans` fans
   out the SIGUSR1 reload over every entry.
4. **Store identity is shared with 1c:** `deploy.DefaultStore()` is defined in
   1c (single definition; whether DMS-on wants a store key or the region is
   settled *inside* it, verified against project config). This plan consumes it;
   app services and cli invocations therefore always agree on
   `APPLICATION_STORE`.
5. **TTY detection is real for `lab cli`:** interactive kinds probe
   `os.Stdin`/`os.Stdout` with an isatty check (stdlib `os.ModeCharDevice` on
   `Stat()` — no new dep) and fall back to `-T` when not a terminal, so
   `lab cli` in CI/subagent contexts degrades to non-interactive instead of
   dying with "the input device is not a TTY". The static kind-based rule
   remains the default for non-interactive kinds.
6. **Freshness verification is REQUIRED, not optional:** Task 8's codegen-
   freshness step (Step 6) is a mandatory gate — regenerate a transfer, then
   assert the running app serves the regenerated code (or at minimum that the
   reload signal reached every `AppServiceNames` service and
   `cache:empty-all` ran). Note the mechanism truth: the reliable stale-code
   fix is 1b's `opcache.validate_timestamps=1` (see 1b amendments) — the
   SIGUSR1 reload + cache clear are belt-and-braces on top, and the Glue
   warmup (`GLUE_APPLICATION=…`) remains for `api:generate`.
7. **Per-exec Xdebug:** `lab exec --xdebug -- <cmd>` injects
   `XDEBUG_MODE=debug`, `XDEBUG_TRIGGER=1` and the auto-detected client host
   as `-e` overrides — CLI debugging is the more common dev need and must not
   require restarting the web services.
8. **The `var _ = strings.TrimSpace` compile-crutch (Task 6) is dropped** —
   write the import list correctly instead.
9. **Task 8 gains one real functional check when a seeded stack is available**
   (1d built): `lab testing -- codecept run -g <one tiny group>` (or a
   `spryker-ci --current`-style minimal run) — binary `--version` probes alone
   prove reachability, not usability. Skip-with-loud-note only if no golden set
   exists on the machine.

---

## Global Constraints

- Open-source components only.
- Single static Go binary; **no new third-party modules** beyond what Phase 1a already vendors (`gopkg.in/yaml.v3`). Use `os/exec` + stdlib. No cobra/viper.
- Alpine base / FrankenPHP image (from Phase 1b) — the `cli` service reuses the **same** app image, command overridden to stay alive (`sleep infinity`). Never a second image.
- Work only in `~/www/spryker-lab`. Never write into `~/www/suite`; read `deploy.dev.yml` and `vendor/bin` there **read-only**.
- No Jira keys or ticket numbers in source or comments. Explain the *why* in plain words.
- Repo-relative paths in code/output; the plan itself cites full openable paths.
- **Two separate Valkey instances** and the rest of the 1a sidecar contract are unchanged — this slice adds one service (`cli`) and never collapses or renames the existing ones.
- **No-TTY safe:** allocate a TTY (`docker compose exec` **without** `-T`) only when the invocation is interactive (`lab cli`, or `lab exec -i`). Non-interactive `lab exec` / `lab console` / `lab testing` pass `-T` (disable pseudo-TTY) so they never stall in a subagent / CI without a controlling terminal. This mirrors the known `docker/sdk testing` stall-without-TTY trap.
- **Store required:** always inject `APPLICATION_ENV` (default `docker.dev`) and `APPLICATION_STORE` (default = deploy default store); `--store` overrides. Spryker console misbehaves with no store set.
- **Codegen freshness:** `console transfer:generate`, `console api:generate`, and any `spryk-run` invocation must trigger an app reload + targeted cache clear (and a FrankenPHP worker restart in worker mode) so the serving stack never keeps stale generated code. This addresses the known dev-stack stale-generated-code trap (glue `api:generate` served stale code until `data/cache/Glue/*` cleared + both glue containers restarted + warmup).
- **Determinism:** `Plan()` builds a fixed-order argv (never a Go-map iteration); tests assert the exact slice.

---

### Task 1: `deploy.DefaultStore()` + `internal/exec` options and store/env resolution

**Files:**
- Modify: `~/www/spryker-lab/internal/deploy/deploy.go` (add `Stores` to the region model + `DefaultStore()`)
- Create: `~/www/spryker-lab/internal/deploy/default_store_test.go`
- Create: `~/www/spryker-lab/internal/exec/options.go`
- Test: `~/www/spryker-lab/internal/exec/options_test.go`

**Interfaces:**
- Consumes: `*deploy.Config` (from 1a).
- Produces:
  - `deploy`: `func (c *Config) DefaultStore() string` — the deploy default store name (first store key of the first region, else the region code).
  - `exec`: `package exec` with
    - `type Options struct { Project, OutDir string; Bin string; Args []string; Store string; Env string; Interactive bool; Testing bool }`
    - `func Resolve(o Options, cfg *deploy.Config) Options` — fills defaults: `Project` → `"lab"`, `OutDir` → `".lab"`, `Env` → `"docker.dev"`, `Store` → `cfg.DefaultStore()` (unless already set). `Testing==true` forces `Env` to `"docker.test"` only if the caller left `Env` at its default (an explicit `--env`/`-e` wins).

- [ ] **Step 1: Write the failing store test** — `~/www/spryker-lab/internal/deploy/default_store_test.go`

```go
package deploy

import "testing"

func TestDefaultStore_FromStoresKey(t *testing.T) {
	c := &Config{Regions: map[string]Region{
		"EU": {Stores: map[string]Store{"DE": {}}},
	}}
	if got := c.DefaultStore(); got != "DE" {
		t.Fatalf("DefaultStore() = %q, want DE", got)
	}
}

func TestDefaultStore_FallsBackToRegion(t *testing.T) {
	c := &Config{Regions: map[string]Region{"EU": {}}}
	if got := c.DefaultStore(); got != "EU" {
		t.Fatalf("DefaultStore() = %q, want EU (region fallback)", got)
	}
}

func TestDefaultStore_Empty(t *testing.T) {
	c := &Config{}
	if got := c.DefaultStore(); got != "" {
		t.Fatalf("DefaultStore() = %q, want empty", got)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/deploy/ -run TestDefaultStore`
Expected: FAIL — `Store` type / `Stores` field / `DefaultStore` undefined.

- [ ] **Step 3: Extend the deploy model** — edit `~/www/spryker-lab/internal/deploy/deploy.go`

Add a `Store` type and a `Stores` field on `Region`. Because Go maps have no defined iteration order and `DefaultStore()` must be deterministic, sort the keys.

Add the import (top of file, in the existing import block):

```go
	"sort"
```

Add these declarations (place `Store` next to the other region types, and add `Stores` to the existing `Region` struct):

```go
// Store is a single store under a region (e.g. DE). The MVP is single-store; the
// map lets a later multi-store slice carry per-store config without a model change.
type Store struct{}

// (extend the existing Region struct — add the Stores field)
// type Region struct {
// 	Services RegionServices `yaml:"services"`
// 	Stores   map[string]Store `yaml:"stores"`
// }
```

Then edit the existing `Region` struct to include the field:

```go
type Region struct {
	Services RegionServices   `yaml:"services"`
	Stores   map[string]Store `yaml:"stores"`
}
```

Add the method at the end of the file:

```go
// DefaultStore returns the deploy default store: the first store key (sorted, for
// determinism) of the first region (sorted). If a region declares no stores, the
// region code is used as the store name; with no regions it returns "".
func (c *Config) DefaultStore() string {
	if len(c.Regions) == 0 {
		return ""
	}
	regionNames := make([]string, 0, len(c.Regions))
	for name := range c.Regions {
		regionNames = append(regionNames, name)
	}
	sort.Strings(regionNames)
	first := c.Regions[regionNames[0]]
	if len(first.Stores) == 0 {
		return regionNames[0]
	}
	storeNames := make([]string, 0, len(first.Stores))
	for name := range first.Stores {
		storeNames = append(storeNames, name)
	}
	sort.Strings(storeNames)
	return storeNames[0]
}
```

- [ ] **Step 4: Run the store test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/deploy/`
Expected: PASS (existing 1a tests + the 3 new `DefaultStore` tests).

- [ ] **Step 5: Write the failing options test** — `~/www/spryker-lab/internal/exec/options_test.go`

```go
package exec

import (
	"testing"

	"spryker-lab/internal/deploy"
)

func cfgWithStore(store string) *deploy.Config {
	return &deploy.Config{Regions: map[string]deploy.Region{
		"EU": {Stores: map[string]deploy.Store{store: {}}},
	}}
}

func TestResolve_FillsDefaults(t *testing.T) {
	got := Resolve(Options{Bin: "console", Args: []string{"cache:empty-all"}}, cfgWithStore("DE"))
	if got.Project != "lab" {
		t.Errorf("Project = %q, want lab", got.Project)
	}
	if got.OutDir != ".lab" {
		t.Errorf("OutDir = %q, want .lab", got.OutDir)
	}
	if got.Env != "docker.dev" {
		t.Errorf("Env = %q, want docker.dev", got.Env)
	}
	if got.Store != "DE" {
		t.Errorf("Store = %q, want DE (deploy default)", got.Store)
	}
}

func TestResolve_ExplicitStoreAndProjectWin(t *testing.T) {
	got := Resolve(Options{Project: "lab-cc", OutDir: "custom", Store: "AT", Bin: "console"}, cfgWithStore("DE"))
	if got.Project != "lab-cc" || got.OutDir != "custom" || got.Store != "AT" {
		t.Errorf("explicit values not preserved: %+v", got)
	}
}

func TestResolve_TestingSwitchesEnv(t *testing.T) {
	got := Resolve(Options{Testing: true, Bin: "codecept"}, cfgWithStore("DE"))
	if got.Env != "docker.test" {
		t.Errorf("testing Env = %q, want docker.test", got.Env)
	}
}

func TestResolve_ExplicitEnvBeatsTesting(t *testing.T) {
	got := Resolve(Options{Testing: true, Env: "docker.dev", Bin: "codecept"}, cfgWithStore("DE"))
	if got.Env != "docker.dev" {
		t.Errorf("explicit env should win over testing default, got %q", got.Env)
	}
}
```

- [ ] **Step 6: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/exec/`
Expected: FAIL — `exec` package / `Options` / `Resolve` undefined.

- [ ] **Step 7: Write `~/www/spryker-lab/internal/exec/options.go`**

```go
// Package exec builds and runs Spryker vendor/bin commands inside the Lab `cli`
// service. The command-construction (Plan) is pure so it is unit-testable without
// Docker; only Run shells out.
package exec

import "spryker-lab/internal/deploy"

const (
	defaultProject = "lab"
	defaultOutDir  = ".lab"
	defaultEnv     = "docker.dev"
	testingEnv     = "docker.test"
)

// Options is the fully-specified request to run one command in the cli service.
type Options struct {
	Project     string   // compose project (from `lab up`); default "lab"
	OutDir      string   // dir holding the generated compose.yml; default ".lab"
	Bin         string   // the vendor/bin binary, e.g. "console", "codecept"
	Args        []string // arguments passed through to the binary
	Store       string   // APPLICATION_STORE; default = deploy default store
	Env         string   // APPLICATION_ENV; default "docker.dev"
	Interactive bool      // allocate a TTY (lab cli, or lab exec -i)
	Testing     bool     // testing-store context (fixtures/acceptance)
}

// Resolve fills in defaults that were left unset. Explicit values always win:
// an explicit --env beats the testing default, an explicit --store beats the
// deploy default.
func Resolve(o Options, cfg *deploy.Config) Options {
	if o.Project == "" {
		o.Project = defaultProject
	}
	if o.OutDir == "" {
		o.OutDir = defaultOutDir
	}
	if o.Env == "" {
		if o.Testing {
			o.Env = testingEnv
		} else {
			o.Env = defaultEnv
		}
	}
	if o.Store == "" && cfg != nil {
		o.Store = cfg.DefaultStore()
	}
	return o
}
```

- [ ] **Step 8: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/exec/`
Expected: PASS.

- [ ] **Step 9: Commit**

```bash
cd ~/www/spryker-lab
git add internal/deploy/deploy.go internal/deploy/default_store_test.go internal/exec/options.go internal/exec/options_test.go
git commit -q -m "Phase 1e Task 1: deploy.DefaultStore + exec.Options/Resolve"
```

---

### Task 2: `cli` compose service in the generator

**Files:**
- Modify: `~/www/spryker-lab/internal/generate/compose.go` (extend `composeService`; add `AppImage` const + the `cli` service)
- Test: `~/www/spryker-lab/internal/generate/cli_service_test.go`
- Update (via `-update`): `~/www/spryker-lab/internal/generate/testdata/compose.golden.yml`

**Interfaces (amended — canonical cli definition is 1c's):**
- Consumes: `*deploy.Config`, `Compose` (from 1a, extended by 1c).
- Produces: the generated `compose.yml` includes the **canonical** `cli` service (1c `AppServices()` already emits it — if so this task reduces to *asserting* it): `AppImage`, command `["sleep","infinity"]`, suite mounted `${SUITE_DIR:-../suite}:/app`, `working_dir: /app`, the reconciled `SPRYKER_*` env (inline `SprykerEnv` map or `env_file: [env/spryker.env]` — NEVER `app.env`), `depends_on` the datastores. `composeService` field extensions (`WorkingDir`, `Volumes`, `EnvFile`, `Networks`, `DependsOn`, all `omitempty`) land in whichever of 1c/1e executes first.

- [ ] **Step 1: Write the failing test** — `~/www/spryker-lab/internal/generate/cli_service_test.go`

```go
package generate

import (
	"testing"

	"gopkg.in/yaml.v3"

	"spryker-lab/internal/deploy"
)

func TestCompose_IncludesCliService(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	out, err := Compose(c)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	var parsed struct {
		Services map[string]struct {
			Image     string   `yaml:"image"`
			Command   []string `yaml:"command"`
			WorkingDir string  `yaml:"working_dir"`
			EnvFile   []string `yaml:"env_file"`
			Networks  []string `yaml:"networks"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("emitted compose not valid YAML: %v", err)
	}
	cli, ok := parsed.Services["cli"]
	if !ok {
		t.Fatal("compose missing cli service")
	}
	if cli.Image != AppImage {
		t.Errorf("cli.Image = %q, want AppImage %q", cli.Image, AppImage)
	}
	if len(cli.Command) != 2 || cli.Command[0] != "sleep" || cli.Command[1] != "infinity" {
		t.Errorf("cli.Command = %v, want [sleep infinity]", cli.Command)
	}
	if cli.WorkingDir != "/app" {
		t.Errorf("cli.WorkingDir = %q, want /app (the suite mount — amendment 1)", cli.WorkingDir)
	}
	// Env must be the reconciled SPRYKER_* contract (inline map from SprykerEnv or
	// env/spryker.env) — never app.env, whose LAB_* keys Spryker does not read.
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestCompose_IncludesCliService`
Expected: FAIL — no `cli` service / `AppImage` undefined.

- [ ] **Step 3: Extend `composeService` and add the `cli` service** — edit `~/www/spryker-lab/internal/generate/compose.go`

Add the new struct fields to `composeService` (keep the 1a fields; add these after `Healthcheck`):

```go
	WorkingDir string            `yaml:"working_dir,omitempty"`
	Volumes    []string          `yaml:"volumes,omitempty"`
	EnvFile    []string          `yaml:"env_file,omitempty"`
	Networks   []string          `yaml:"networks,omitempty"`
	DependsOn  []string          `yaml:"depends_on,omitempty"`
```

**Do NOT declare `AppImage` here** — 1c owns the single `const AppImage =
"spryker-lab/app:local"` declaration (amendment 2; a duplicate const in the same
package is a compile error).

In `Compose`, if 1c's `AppServices()` merge does not already provide `cli`,
insert the **canonical** service (amendment 1): the suite mounted at `/app`,
`working_dir /app`, the reconciled `SPRYKER_*` env — never the project root at
`/data`, never `app.env`:

```go
	cf.Services["cli"] = composeService{
		Image:       AppImage,
		Command:     []string{"sleep", "infinity"},
		WorkingDir:  "/app",
		Volumes:     []string{"${SUITE_DIR:-../suite}:/app"},
		Environment: sharedEnvMap(c), // 1c's reconciled SPRYKER_* map
		DependsOn:   []string{"database", "session", "key_value_store", "broker", "search", "mail"},
	}
```

*(Networks: `default` per 1c; the cli does not need `lab-shared` — only the
front-proxy routes over it.)*

- [ ] **Step 4: Run the cli-service test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestCompose_IncludesCliService`
Expected: PASS.

- [ ] **Step 5: Refresh the 1a compose golden (it now legitimately gains the cli service)**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestCompose_Golden -update`
Then inspect `~/www/spryker-lab/internal/generate/testdata/compose.golden.yml`: confirm the six sidecars are unchanged and the `cli` service appears (alphabetized by yaml.v3 between `broker` and `database`), using `spryker-lab/app:local`, `command: [sleep, infinity]`, `working_dir: /app`, the suite volume at `/app`, the `SPRYKER_*` environment, `depends_on` the six datastores.

- [ ] **Step 6: Run the whole generate suite to confirm green**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/`
Expected: PASS (the updated golden + the new cli test).

- [ ] **Step 7: Commit**

```bash
cd ~/www/spryker-lab
git add internal/generate/compose.go internal/generate/cli_service_test.go internal/generate/testdata/compose.golden.yml
git commit -q -m "Phase 1e Task 2: cli compose service (app image, sleep infinity, code mount, env_file)"
```

---

### Task 3: `Plan()` — build the `docker compose exec` argv (TTY + store injection)

**Files:**
- Create: `~/www/spryker-lab/internal/exec/plan.go`
- Test: `~/www/spryker-lab/internal/exec/plan_test.go`

**Interfaces:**
- Consumes: resolved `Options`.
- Produces: `type ExecPlan struct { Argv []string }` and `func Plan(o Options) ExecPlan`. `Argv` is the complete `docker compose` invocation:
  `docker compose -p <project> -f <outDir>/compose.yml exec [-T | (no -T)] -e APPLICATION_ENV=<env> -e APPLICATION_STORE=<store> --workdir /app cli <bin> <args…>`.
  `-T` (disable pseudo-TTY) is present when **not** interactive; absent (TTY allocated) when interactive. Fixed argv order for deterministic assertions.

- [ ] **Step 1: Write the failing test** — `~/www/spryker-lab/internal/exec/plan_test.go`

```go
package exec

import (
	"reflect"
	"testing"
)

func TestPlan_NonInteractive_HasDashTAndStoreEnv(t *testing.T) {
	p := Plan(Options{
		Project: "lab", OutDir: ".lab",
		Bin: "console", Args: []string{"cache:empty-all"},
		Env: "docker.dev", Store: "DE", Interactive: false,
	})
	want := []string{
		"docker", "compose", "-p", "lab", "-f", ".lab/compose.yml", "exec",
		"-T",
		"-e", "APPLICATION_ENV=docker.dev",
		"-e", "APPLICATION_STORE=DE",
		"--workdir", "/app", // suite mount (amendment 1)
		"cli",
		"console", "cache:empty-all",
	}
	if !reflect.DeepEqual(p.Argv, want) {
		t.Errorf("Argv mismatch\n got: %v\nwant: %v", p.Argv, want)
	}
}

func TestPlan_Interactive_NoDashT(t *testing.T) {
	p := Plan(Options{
		Project: "lab", OutDir: ".lab",
		Bin: "bash", Env: "docker.dev", Store: "DE", Interactive: true,
	})
	for i, a := range p.Argv {
		if a == "-T" {
			t.Fatalf("interactive plan must not contain -T (at %d): %v", i, p.Argv)
		}
	}
	// interactive still injects store/env and targets the cli service + bin
	joined := reflect.DeepEqual(p.Argv[len(p.Argv)-2:], []string{"cli", "bash"})
	if !joined {
		t.Errorf("interactive plan tail = %v, want [... cli bash]", p.Argv)
	}
}

func TestPlan_PassesArgsAfterDoubleDashVerbatim(t *testing.T) {
	// `lab exec -- codecept run -c codeception.api.yml -g Foo` — flags after the
	// binary must reach the binary untouched, not be parsed by lab.
	p := Plan(Options{
		Project: "lab", OutDir: ".lab",
		Bin: "codecept", Args: []string{"run", "-c", "codeception.api.yml", "-g", "Foo"},
		Env: "docker.dev", Store: "DE",
	})
	tail := p.Argv[len(p.Argv)-6:]
	want := []string{"cli", "codecept", "run", "-c", "codeception.api.yml", "-g", "Foo"}
	if !reflect.DeepEqual(p.Argv[len(p.Argv)-7:], want) {
		t.Errorf("verbatim args tail = %v, want %v (full=%v)", tail, want, p.Argv)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/exec/ -run TestPlan`
Expected: FAIL — `Plan` / `ExecPlan` undefined.

- [ ] **Step 3: Write `~/www/spryker-lab/internal/exec/plan.go`**

```go
package exec

import "path/filepath"

// ExecPlan is the fully-formed docker invocation. Kept as a value (not run yet)
// so tests can assert the exact argv without touching Docker.
type ExecPlan struct {
	Argv []string
}

// Plan builds the `docker compose exec` argv for one command in the cli service.
// TTY: a pseudo-TTY is allocated only when Interactive; otherwise -T disables it,
// so non-interactive runs never stall waiting on a controlling terminal (the
// docker/sdk testing stall-without-TTY trap).
func Plan(o Options) ExecPlan {
	argv := []string{
		"docker", "compose",
		"-p", o.Project,
		"-f", filepath.Join(o.OutDir, "compose.yml"),
		"exec",
	}
	if !o.Interactive {
		argv = append(argv, "-T")
	}
	// Store/env are per-invocation overrides on top of the cli service's
	// reconciled SPRYKER_* environment (1c). Spryker
	// console commands misbehave with no store set, so both are always injected.
	argv = append(argv,
		"-e", "APPLICATION_ENV="+o.Env,
		"-e", "APPLICATION_STORE="+o.Store,
		"--workdir", "/app", // suite mount (amendment 1)
		"cli",
	)
	argv = append(argv, o.Bin)
	argv = append(argv, o.Args...)
	return ExecPlan{Argv: argv}
}
```

- [ ] **Step 4: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/exec/ -run TestPlan`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
cd ~/www/spryker-lab
git add internal/exec/plan.go internal/exec/plan_test.go
git commit -q -m "Phase 1e Task 3: exec.Plan builds docker compose exec argv (TTY + store injection)"
```

---

### Task 4: the runner — shell out to Docker with correct stdio

**Files:**
- Create: `~/www/spryker-lab/internal/exec/run.go`
- Test: `~/www/spryker-lab/internal/exec/run_test.go`

**Interfaces:**
- Consumes: `ExecPlan`, `Options`.
- Produces: `type Runner struct { Stdin io.Reader; Stdout, Stderr io.Writer; commandFn func(name string, arg ...string) *osexec.Cmd }` and `func (r Runner) Run(p ExecPlan, interactive bool) int`. Returns the child exit code (propagating the binary's own exit status). `commandFn` defaults to `osexec.Command`; tests inject a fake that records the argv and returns a canned exit code without touching Docker. Interactive runs wire `Stdin`; non-interactive leave it nil.

- [ ] **Step 1: Write the failing test** — `~/www/spryker-lab/internal/exec/run_test.go`

Uses the standard "re-exec the test binary as a fake subprocess" pattern so no Docker is needed. The fake echoes its argv and exits with a code encoded in an env var.

```go
package exec

import (
	"bytes"
	"os"
	osexec "os/exec"
	"strings"
	"testing"
)

// TestHelperProcess is the fake `docker` binary. It prints its args and exits
// with the code from HELPER_EXIT.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	os.Stdout.WriteString(strings.Join(args, " "))
	code := 0
	if os.Getenv("HELPER_EXIT") == "7" {
		code = 7
	}
	os.Exit(code)
}

func fakeCommand(exitCode string) func(string, ...string) *osexec.Cmd {
	return func(name string, arg ...string) *osexec.Cmd {
		cs := append([]string{"-test.run=TestHelperProcess", "--", name}, arg...)
		cmd := osexec.Command(os.Args[0], cs...)
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1", "HELPER_EXIT="+exitCode)
		return cmd
	}
}

func TestRun_PassesArgvAndReturnsZero(t *testing.T) {
	var out bytes.Buffer
	r := Runner{Stdout: &out, Stderr: &out, commandFn: fakeCommand("0")}
	p := ExecPlan{Argv: []string{"docker", "compose", "exec", "-T", "cli", "console", "cache:empty-all"}}
	code := r.Run(p, false)
	if code != 0 {
		t.Fatalf("Run exit = %d, want 0", code)
	}
	if !strings.Contains(out.String(), "console cache:empty-all") {
		t.Fatalf("child did not receive argv, got %q", out.String())
	}
}

func TestRun_PropagatesNonZeroExit(t *testing.T) {
	var out bytes.Buffer
	r := Runner{Stdout: &out, Stderr: &out, commandFn: fakeCommand("7")}
	p := ExecPlan{Argv: []string{"docker", "true"}}
	if code := r.Run(p, false); code != 7 {
		t.Fatalf("Run exit = %d, want 7 (propagated)", code)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/exec/ -run TestRun`
Expected: FAIL — `Runner` undefined.

- [ ] **Step 3: Write `~/www/spryker-lab/internal/exec/run.go`**

```go
package exec

import (
	"io"
	osexec "os/exec"
)

// Runner shells out to Docker. commandFn is injectable so tests can substitute a
// fake process and never touch Docker.
type Runner struct {
	Stdin     io.Reader
	Stdout    io.Writer
	Stderr    io.Writer
	commandFn func(name string, arg ...string) *osexec.Cmd
}

// NewRunner wires real stdio + os/exec.
func NewRunner(stdin io.Reader, stdout, stderr io.Writer) Runner {
	return Runner{Stdin: stdin, Stdout: stdout, Stderr: stderr, commandFn: osexec.Command}
}

// Run executes the plan and returns the child's exit code. Interactive runs get
// stdin wired; non-interactive runs do not (Plan already dropped the TTY via -T).
func (r Runner) Run(p ExecPlan, interactive bool) int {
	fn := r.commandFn
	if fn == nil {
		fn = osexec.Command
	}
	cmd := fn(p.Argv[0], p.Argv[1:]...)
	cmd.Stdout = r.Stdout
	cmd.Stderr = r.Stderr
	if interactive {
		cmd.Stdin = r.Stdin
	}
	if err := cmd.Run(); err != nil {
		if ee, ok := err.(*osexec.ExitError); ok {
			return ee.ExitCode()
		}
		// Failure to even start docker (not the child's own non-zero).
		return 1
	}
	return 0
}
```

- [ ] **Step 4: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/exec/ -run TestRun`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
cd ~/www/spryker-lab
git add internal/exec/run.go internal/exec/run_test.go
git commit -q -m "Phase 1e Task 4: exec.Runner shells out to Docker, propagates child exit code"
```

---

### Task 5: subcommand parsing — `exec` / `console` / `cli` / `testing`

**Files:**
- Create: `~/www/spryker-lab/internal/exec/parse.go`
- Test: `~/www/spryker-lab/internal/exec/parse_test.go`

**Interfaces:**
- Consumes: raw `args []string` for one of the four subcommands (the subcommand word already stripped by the CLI dispatcher), plus a subcommand kind.
- Produces:
  - `type Kind int` with `KindExec`, `KindConsole`, `KindCli`, `KindTesting`.
  - `func ParseArgs(kind Kind, args []string) (Options, error)` — parses shared flags (`--store`, `--env`/`-e`, `--project`, `--out`, `-i`/`--interactive`) and maps the remainder to `Bin`+`Args`:
    - `KindExec`: everything after an optional `--` is `Bin`+`Args` (the core primitive; `--` separates lab flags from the command). First non-flag token is `Bin` when there is no `--`.
    - `KindConsole`: `Bin` is forced to `"console"`; all remaining tokens are `Args` (so `lab console transfer:generate` → console transfer:generate).
    - `KindTesting`: same as `KindConsole`'s remainder rule but `Testing=true` and `Bin` defaults to the first token (so `lab testing codecept run` runs codecept), matching "exec in the testing-store context".
    - `KindCli`: `Interactive=true`, `Bin` defaults to `"bash"` (overridable by a trailing token), no `Args`.

- [ ] **Step 1: Write the failing test** — `~/www/spryker-lab/internal/exec/parse_test.go`

```go
package exec

import (
	"reflect"
	"testing"
)

func TestParseArgs_Exec_DoubleDashSeparatesLabFlags(t *testing.T) {
	// lab exec --store AT -- codecept run -g Foo
	o, err := ParseArgs(KindExec, []string{"--store", "AT", "--", "codecept", "run", "-g", "Foo"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Store != "AT" {
		t.Errorf("Store = %q, want AT", o.Store)
	}
	if o.Bin != "codecept" || !reflect.DeepEqual(o.Args, []string{"run", "-g", "Foo"}) {
		t.Errorf("Bin/Args = %q/%v, want codecept [run -g Foo]", o.Bin, o.Args)
	}
	if o.Interactive {
		t.Error("exec must be non-interactive by default")
	}
}

func TestParseArgs_Exec_NoDoubleDash(t *testing.T) {
	o, err := ParseArgs(KindExec, []string{"spryker-ci", "spryker-ci", "--current"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Bin != "spryker-ci" || !reflect.DeepEqual(o.Args, []string{"spryker-ci", "--current"}) {
		t.Errorf("Bin/Args = %q/%v", o.Bin, o.Args)
	}
}

func TestParseArgs_Console_ForcesConsoleBin(t *testing.T) {
	o, err := ParseArgs(KindConsole, []string{"transfer:generate"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Bin != "console" || !reflect.DeepEqual(o.Args, []string{"transfer:generate"}) {
		t.Errorf("Bin/Args = %q/%v, want console [transfer:generate]", o.Bin, o.Args)
	}
}

func TestParseArgs_Testing_SetsTestingAndBin(t *testing.T) {
	o, err := ParseArgs(KindTesting, []string{"codecept", "run"})
	if err != nil {
		t.Fatal(err)
	}
	if !o.Testing {
		t.Error("testing kind must set Testing=true")
	}
	if o.Bin != "codecept" || !reflect.DeepEqual(o.Args, []string{"run"}) {
		t.Errorf("Bin/Args = %q/%v", o.Bin, o.Args)
	}
}

func TestParseArgs_Cli_Interactive(t *testing.T) {
	o, err := ParseArgs(KindCli, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !o.Interactive {
		t.Error("cli must be interactive")
	}
	if o.Bin != "bash" {
		t.Errorf("cli default Bin = %q, want bash", o.Bin)
	}
}

func TestParseArgs_SharedFlags(t *testing.T) {
	o, err := ParseArgs(KindConsole, []string{"--project", "lab-cc", "--out", "custom", "--env", "docker.dev", "queue:worker:start"})
	if err != nil {
		t.Fatal(err)
	}
	if o.Project != "lab-cc" || o.OutDir != "custom" || o.Env != "docker.dev" {
		t.Errorf("shared flags not parsed: %+v", o)
	}
	if o.Bin != "console" || !reflect.DeepEqual(o.Args, []string{"queue:worker:start"}) {
		t.Errorf("Bin/Args = %q/%v", o.Bin, o.Args)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/exec/ -run TestParseArgs`
Expected: FAIL — `ParseArgs` / `Kind*` undefined.

- [ ] **Step 3: Write `~/www/spryker-lab/internal/exec/parse.go`**

The shared flags are hand-parsed (not `flag.FlagSet`) because for `KindExec` we must stop at the first non-flag token or `--` and hand everything after it to the target binary verbatim — `flag` would try to interpret the binary's own flags. A small manual scanner keeps `--` passthrough exact.

```go
package exec

import "fmt"

type Kind int

const (
	KindExec Kind = iota
	KindConsole
	KindCli
	KindTesting
)

// ParseArgs turns the raw arguments of one subcommand into Options. Shared flags
// (--store/--env|-e/--project/--out/-i|--interactive) are consumed until the first
// non-flag token or an explicit "--"; everything after is the binary + its args,
// passed through verbatim (so the target binary's own flags are never eaten).
func ParseArgs(kind Kind, args []string) (Options, error) {
	o := Options{}
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			i++
			break
		}
		consumed, err := parseSharedFlag(&o, a, args, &i)
		if err != nil {
			return o, err
		}
		if !consumed {
			break // first non-flag token → start of the command
		}
	}
	rest := args[i:]

	switch kind {
	case KindConsole:
		o.Bin = "console"
		o.Args = rest
	case KindCli:
		o.Interactive = true
		if len(rest) > 0 {
			o.Bin = rest[0]
			o.Args = rest[1:]
		} else {
			o.Bin = "bash"
		}
	case KindTesting:
		o.Testing = true
		if len(rest) > 0 {
			o.Bin = rest[0]
			o.Args = rest[1:]
		}
	default: // KindExec
		if len(rest) > 0 {
			o.Bin = rest[0]
			o.Args = rest[1:]
		}
	}

	if kind != KindCli && o.Bin == "" {
		return o, fmt.Errorf("no command given; usage: lab %s -- <cmd> [args...]", kindName(kind))
	}
	return o, nil
}

// parseSharedFlag consumes one shared flag at args[*i]; returns false (without
// advancing) if a is not a recognised shared flag (a value flag advances *i by 2,
// a bool flag by 1).
func parseSharedFlag(o *Options, a string, args []string, i *int) (bool, error) {
	valueOf := func(name string) (string, error) {
		if *i+1 >= len(args) {
			return "", fmt.Errorf("flag %s needs a value", name)
		}
		v := args[*i+1]
		*i += 2
		return v, nil
	}
	switch a {
	case "--store":
		v, err := valueOf(a)
		if err != nil {
			return false, err
		}
		o.Store = v
	case "--env", "-e":
		v, err := valueOf(a)
		if err != nil {
			return false, err
		}
		o.Env = v
	case "--project":
		v, err := valueOf(a)
		if err != nil {
			return false, err
		}
		o.Project = v
	case "--out":
		v, err := valueOf(a)
		if err != nil {
			return false, err
		}
		o.OutDir = v
	case "-i", "--interactive":
		o.Interactive = true
		*i++
	default:
		return false, nil
	}
	return true, nil
}

func kindName(k Kind) string {
	switch k {
	case KindConsole:
		return "console"
	case KindCli:
		return "cli"
	case KindTesting:
		return "testing"
	default:
		return "exec"
	}
}
```

- [ ] **Step 4: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/exec/ -run TestParseArgs`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
cd ~/www/spryker-lab
git add internal/exec/parse.go internal/exec/parse_test.go
git commit -q -m "Phase 1e Task 5: subcommand arg parsing for exec/console/cli/testing"
```

---

### Task 6: codegen-freshness — reload app + targeted cache clear after code-regenerating commands

**Files:**
- Create: `~/www/spryker-lab/internal/exec/codegen.go`
- Test: `~/www/spryker-lab/internal/exec/codegen_test.go`
- Modify: `~/www/spryker-lab/internal/generate/compose.go` (add `AppServiceNames`)

**Interfaces:**
- Consumes: resolved `Options` (the `Bin`+`Args` that just ran successfully), the `Runner`.
- Produces:
  - `generate`: consumes **1c's** `AppServiceNames` (the full per-endpoint slug list `app-yves-eu` … — amendment 3; there is no service named `app`, and this slice does not declare the var).
  - `exec`: `func RegeneratesCode(bin string, args []string) bool` — true for `console transfer:generate`, `console api:generate`, and any `spryk-run` (and `spryk-build`/`spryk-dump`). `func FreshnessPlans(o Options, appServices []string) []ExecPlan` — the follow-up invocations: a graceful app reload (`docker compose kill -s SIGUSR1 <app>` per app service, which FrankenPHP/Caddy handle as a config/worker reload) plus a targeted cache clear inside the cli service (`console cache:empty-all`, and for `api:generate` also the Glue store/router caches). The caller runs these only when `RegeneratesCode` is true and the primary command exited 0.

- [ ] **Step 1: Write the failing test** — `~/www/spryker-lab/internal/exec/codegen_test.go`

```go
package exec

import (
	"strings"
	"testing"
)

func TestRegeneratesCode(t *testing.T) {
	cases := []struct {
		bin  string
		args []string
		want bool
	}{
		{"console", []string{"transfer:generate"}, true},
		{"console", []string{"api:generate"}, true},
		{"spryk-run", []string{"AddZedController"}, true},
		{"spryk-build", nil, true},
		{"console", []string{"cache:empty-all"}, false},
		{"codecept", []string{"run"}, false},
		{"phpstan", []string{"analyse"}, false},
	}
	for _, c := range cases {
		if got := RegeneratesCode(c.bin, c.args); got != c.want {
			t.Errorf("RegeneratesCode(%q,%v) = %v, want %v", c.bin, c.args, got, c.want)
		}
	}
}

func TestFreshnessPlans_ReloadsAppAndClearsCache(t *testing.T) {
	o := Resolve(Options{Bin: "console", Args: []string{"transfer:generate"}}, cfgWithStore("DE"))
	// Real per-endpoint services (amendment 3): the reload must fan out over ALL of them.
	apps := []string{"app-yves-eu", "app-backoffice-eu"}
	plans := FreshnessPlans(o, apps)
	if len(plans) < len(apps)+1 {
		t.Fatalf("want a reload per app service + a cache-clear plan, got %d", len(plans))
	}
	reloads := 0
	var sawCacheClear bool
	for _, p := range plans {
		joined := strings.Join(p.Argv, " ")
		if strings.Contains(joined, "kill -s SIGUSR1 app-") || strings.Contains(joined, "kill --signal SIGUSR1 app-") {
			reloads++
		}
		if strings.Contains(joined, "cache:empty-all") {
			sawCacheClear = true
		}
	}
	if reloads != len(apps) {
		t.Errorf("want %d app reload plans, got %d among %v", len(apps), reloads, plans)
	}
	if !sawCacheClear {
		t.Errorf("no cache-clear plan among %v", plans)
	}
}

func TestFreshnessPlans_ApiGenerateAlsoClearsGlue(t *testing.T) {
	o := Resolve(Options{Bin: "console", Args: []string{"api:generate"}}, cfgWithStore("DE"))
	plans := FreshnessPlans(o, []string{"app-glue-storefront-eu"})
	var sawGlue bool
	for _, p := range plans {
		if strings.Contains(strings.Join(p.Argv, " "), "GLUE_APPLICATION") {
			sawGlue = true
		}
	}
	if !sawGlue {
		t.Errorf("api:generate freshness must include a Glue cache clear/warmup, got %v", plans)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/exec/ -run 'TestRegeneratesCode|TestFreshnessPlans'`
Expected: FAIL — `RegeneratesCode` / `FreshnessPlans` undefined.

- [ ] **Step 3: Consume 1c's `AppServiceNames`** — no declaration here (amendment 3)

1c owns `generate.AppServiceNames`, populated from `AppServices()` with every
per-endpoint slug. This slice only *reads* it (Task 7 passes it into
`FreshnessPlans`). If it is missing, build 1c Task 3 first — do not stub a
`["app"]` default; a reload against a nonexistent service is a silent no-op
that defeats the whole freshness feature.

- [ ] **Step 4: Write `~/www/spryker-lab/internal/exec/codegen.go`**

Why this design: the known dev-stack trap is that `glue api:generate` regenerates code the running FrankenPHP process has already loaded (opcache + the dumped API-Platform router), so the stack keeps serving stale generated code until caches are cleared **and** the serving process is restarted/reloaded. So freshness = (a) reload the app process(es), (b) clear the general cache, and (c) for `api:generate`, the API-Platform router dump specifically must be cleared+warmed through the Glue application env, not the legacy router command.

```go
package exec

import "strings"

// RegeneratesCode reports whether a command rewrites generated PHP that the
// serving app has already loaded, so the stack would otherwise keep serving stale
// code (the known dev-stack stale-generated-code trap).
func RegeneratesCode(bin string, args []string) bool {
	switch bin {
	case "spryk-run", "spryk-build", "spryk-dump":
		return true
	case "console":
		if len(args) == 0 {
			return false
		}
		switch args[0] {
		case "transfer:generate", "api:generate":
			return true
		}
	}
	return false
}

// isApiGenerate is true for `console api:generate`, which also invalidates the
// API-Platform router dump served by the Glue application.
func isApiGenerate(o Options) bool {
	return o.Bin == "console" && len(o.Args) > 0 && o.Args[0] == "api:generate"
}

// FreshnessPlans returns the follow-up invocations to run (only when the primary
// command exited 0) so the serving stack drops its stale generated code:
//   1. a graceful reload of each serving app process (FrankenPHP/Caddy treat
//      SIGUSR1 as a reload; in worker mode this restarts the workers),
//   2. a general cache clear inside the cli service,
//   3. for api:generate, a Glue router cache clear+warmup through the Glue app env
//      (the legacy router:cache:warm-up warms the wrong router — must go through
//      GLUE_APPLICATION so the API-Platform dump is rebuilt).
func FreshnessPlans(o Options, appServices []string) []ExecPlan {
	var plans []ExecPlan
	for _, svc := range appServices {
		plans = append(plans, ExecPlan{Argv: []string{
			"docker", "compose",
			"-p", o.Project,
			"-f", o.OutDir + "/compose.yml",
			"kill", "-s", "SIGUSR1", svc,
		}})
	}
	// General cache clear, in the cli service, with store/env context.
	plans = append(plans, cliCachePlan(o, []string{"console", "cache:empty-all"}))

	if isApiGenerate(o) {
		// Clear then warm the Glue storefront application's API-Platform router dump.
		// GLUE_APPLICATION selects the right app; the plain router:cache:warm-up warms
		// the legacy router, not the API-Platform dump.
		plans = append(plans,
			cliCachePlan(o, []string{"env", "GLUE_APPLICATION=GLUE_STOREFRONT", "console", "cache:empty"}),
			cliCachePlan(o, []string{"env", "GLUE_APPLICATION=GLUE_STOREFRONT", "console", "cache:warmup"}),
		)
	}
	return plans
}

// cliCachePlan builds a non-interactive cli-service invocation (reusing Plan) for
// a maintenance command, carrying the same store/env context.
func cliCachePlan(o Options, command []string) ExecPlan {
	co := o
	co.Interactive = false
	co.Bin = command[0]
	co.Args = command[1:]
	return Plan(co)
}

```

*(Amended: no `var _ = strings.TrimSpace` compile-crutch — import `strings` only
if the final code uses it; write the import list correctly.)*

- [ ] **Step 5: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/exec/ -run 'TestRegeneratesCode|TestFreshnessPlans'`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add internal/exec/codegen.go internal/exec/codegen_test.go internal/generate/compose.go
git commit -q -m "Phase 1e Task 6: codegen-freshness reload + targeted cache clear"
```

---

### Task 7: CLI wiring — dispatch `exec`/`console`/`cli`/`testing` in `cmd/lab`

**Files:**
- Modify: `~/www/spryker-lab/cmd/lab/main.go` (add the four subcommand cases + a shared handler)
- Test: `~/www/spryker-lab/cmd/lab/exec_cmd_test.go`

**Interfaces:**
- Consumes: `deploy.Parse`, `exec.ParseArgs`, `exec.Resolve`, `exec.Plan`, `exec.NewRunner`, `exec.RegeneratesCode`, `exec.FreshnessPlans`, `generate.AppServiceNames`.
- Produces: `run(...)` now handles `exec`, `console`, `cli`, `testing`. A helper `runExecLike(kind, args, stdin, stdout, stderr) int` parses → resolves (parsing the deploy file for the default store) → builds the plan → runs it → on success of a code-regenerating command, runs the freshness plans. The deploy file path defaults to `$SUITE_DIR/deploy.dev.yml` (or `~/www/suite/deploy.dev.yml`), overridable with `--deploy`; store resolution needs it, but a `--store` on the command line lets it run even if the deploy file is absent.

- [ ] **Step 1: Write the failing test** — `~/www/spryker-lab/cmd/lab/exec_cmd_test.go`

This test asserts the *dispatch + argv construction* without Docker by pointing the deploy flag at the 1a fixture and intercepting the built plan. Since `run` shells out, we test the seam at the `exec` package boundary instead: assert that an unknown subcommand still fails, and that `exec`/`console`/`cli`/`testing` are recognised (exit is non-zero only because Docker is absent in unit context — so we assert the error mentions docker/compose, not "unknown command").

```go
package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRun_UnknownSubcommandStillFails(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"frobnicate"}, &out, &errBuf); code == 0 {
		t.Fatal("expected non-zero for unknown subcommand")
	}
}

func TestRun_ConsoleRecognised_NoUnknownCommandError(t *testing.T) {
	var out, errBuf bytes.Buffer
	// --store lets store-resolution succeed without a deploy file; docker is absent
	// in the unit environment so this will fail to *run*, but it must be dispatched
	// as `console`, never rejected as an unknown command.
	run([]string{"console", "--store", "DE", "cache:empty-all"}, &out, &errBuf)
	if strings.Contains(errBuf.String(), "unknown command") {
		t.Fatalf("console was not dispatched: %q", errBuf.String())
	}
}

func TestRun_ExecRequiresCommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"exec", "--store", "DE"}, &out, &errBuf)
	if code == 0 {
		t.Fatal("expected non-zero when exec has no command")
	}
	if !strings.Contains(errBuf.String(), "no command") {
		t.Fatalf("expected 'no command' error, got %q", errBuf.String())
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./cmd/lab/ -run 'TestRun_UnknownSubcommandStillFails|TestRun_ConsoleRecognised|TestRun_ExecRequiresCommand'`
Expected: FAIL — the new subcommands are not dispatched yet (`console`/`exec` fall into the default "unknown command" branch).

- [ ] **Step 3: Wire the dispatcher** — edit `~/www/spryker-lab/cmd/lab/main.go`

Add imports:

```go
	"os"
	"path/filepath"

	"spryker-lab/internal/deploy"
	"spryker-lab/internal/exec"
	"spryker-lab/internal/generate"
```

*(`os` is already imported from 1a; add the others. `flag`/`fmt`/`io` from 1a stay.)*

Add these cases to the `switch args[0]` (alongside the existing `generate` case):

```go
	case "exec":
		return runExecLike(exec.KindExec, args[1:], os.Stdin, stdout, stderr)
	case "console":
		return runExecLike(exec.KindConsole, args[1:], os.Stdin, stdout, stderr)
	case "cli":
		return runExecLike(exec.KindCli, args[1:], os.Stdin, stdout, stderr)
	case "testing":
		return runExecLike(exec.KindTesting, args[1:], os.Stdin, stdout, stderr)
```

Add the helper (below `run`):

```go
// runExecLike parses one of the exec-family subcommands, resolves store/env
// context from the deploy file, runs the command in the cli service, and — for
// code-regenerating commands that exit 0 — runs the freshness follow-ups so the
// serving stack never keeps stale generated code.
func runExecLike(kind exec.Kind, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	opts, err := exec.ParseArgs(kind, args)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	// Resolve the default store from the deploy file when the caller didn't pass
	// --store. A missing deploy file is only fatal if we actually need it.
	var cfg *deploy.Config
	if opts.Store == "" {
		deployPath := os.Getenv("SUITE_DIR")
		if deployPath == "" {
			deployPath = filepath.Join(os.Getenv("HOME"), "www", "suite")
		}
		if c, perr := deploy.Parse(filepath.Join(deployPath, "deploy.dev.yml")); perr == nil {
			cfg = c
		} else {
			fmt.Fprintf(stderr, "error: no --store given and could not read deploy.dev.yml (%v); pass --store\n", perr)
			return 2
		}
	}
	opts = exec.Resolve(opts, cfg)
	if opts.Store == "" {
		fmt.Fprintln(stderr, "error: no store resolved; pass --store")
		return 2
	}

	runner := exec.NewRunner(stdin, stdout, stderr)
	code := runner.Run(exec.Plan(opts), opts.Interactive)
	if code != 0 {
		return code
	}

	// Codegen freshness: only after a successful code-regenerating command.
	if exec.RegeneratesCode(opts.Bin, opts.Args) {
		for _, p := range exec.FreshnessPlans(opts, generate.AppServiceNames) {
			if c := runner.Run(p, false); c != 0 {
				fmt.Fprintf(stderr, "warning: post-codegen freshness step exited %d\n", c)
			}
		}
	}
	return 0
}
```

- [ ] **Step 4: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./cmd/lab/ -run 'TestRun_UnknownSubcommandStillFails|TestRun_ConsoleRecognised|TestRun_ExecRequiresCommand'`
Expected: PASS. (`TestRun_ConsoleRecognised` passes because dispatch reaches the runner; the runner failing to find `docker` returns non-zero but never prints "unknown command".)

- [ ] **Step 5: Full suite + build**

Run: `cd ~/www/spryker-lab && go build ./... && go test ./...`
Expected: build OK; all packages PASS (1a tests + all 1e tests).

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add cmd/lab/main.go cmd/lab/exec_cmd_test.go
git commit -q -m "Phase 1e Task 7: dispatch exec/console/cli/testing + codegen-freshness follow-up"
```

---

### Task 8: bounded integration smoke — `lab console` against a running stack **[STACK]**

> **Controller-only.** Every step here talks to a real Docker stack and can exceed 600 s. Run these yourself, foreground and bounded — do NOT delegate to a background subagent (it will stall at the tool limit). This task adds no committed test code; it is a manual acceptance gate whose commands and expected output are fixed below. Requires Phase 1b (the app image built) and Phase 1c (`lab up`) to exist and a stack to be up.

**Files:** none (manual acceptance). Optionally record the outcome in `~/www/spryker-lab/docs/phase1e-smoke.md` if the team wants a log; not required by this plan.

- [ ] **Step 1: Generate + bring the stack up (Phase 1c), bounded**

```bash
cd ~/www/spryker-lab
go build -o /tmp/lab ./cmd/lab
/tmp/lab generate --deploy "$HOME/www/suite/deploy.dev.yml" --out .lab
# Phase 1c command; if not yet available, start the cli service alone for this smoke:
docker compose -p lab -f .lab/compose.yml up -d cli database session key_value_store broker search mail
```
Expected: the `cli` container (and datastores) reach `running`. Bound with `--wait --wait-timeout 120` if using `lab up`.

- [ ] **Step 2: No-TTY safety — `lab exec` a trivial binary, no terminal**

```bash
cd ~/www/spryker-lab
/tmp/lab exec --store DE -- php -v < /dev/null | cat
```
Expected: PHP 8.4.x version banner prints and the command **returns promptly** (does not hang). Piping through `cat` with stdin redirected from `/dev/null` proves the no-TTY path (`-T`) does not stall — the exact `docker/sdk testing` trap this slice guards against.

- [ ] **Step 3: `lab console` runs a real Spryker console command**

```bash
cd ~/www/spryker-lab
/tmp/lab console --store DE list < /dev/null | cat
```
Expected: Spryker's console command list prints (the app bootstrap reached the console kernel with a store set). If it errors with a store/config complaint, the store injection is wrong — re-check Task 3's `-e APPLICATION_STORE`.

- [ ] **Step 4: `lab exec codecept` and `lab exec spryker-ci` reach their binaries**

```bash
cd ~/www/spryker-lab
/tmp/lab exec --store DE -- codecept --version < /dev/null | cat
/tmp/lab exec --store DE -- spryker-ci --help < /dev/null | cat
```
Expected: Codeception prints its version; `spryker-ci` prints usage.

- [ ] **Step 4b: one REAL functional run when a golden set exists (amendment 9)**

```bash
cd ~/www/spryker-lab
/tmp/lab testing -- codecept run -g <one tiny known-green group> < /dev/null | cat
```
Expected: the group actually runs and passes against the seeded stack (1d). Binary `--version` probes prove reachability, not usability — this is the usability gate. **Skip only if no golden set exists on this machine, and say so loudly in the smoke output.**

- [ ] **Step 5: `lab cli` is interactive (manual, optional)**

```bash
cd ~/www/spryker-lab
/tmp/lab cli
# expect an interactive shell prompt inside the cli container; `echo $APPLICATION_STORE` shows the store; `exit` to leave.
```
Expected: an interactive prompt (TTY allocated — no `-T`), `APPLICATION_STORE` set, `vendor/bin` on `PATH`. Skip if running unattended.

- [ ] **Step 6: Codegen freshness end-to-end (REQUIRED — amendment 6)**

```bash
cd ~/www/spryker-lab
/tmp/lab console --store DE transfer:generate < /dev/null | cat
```
Expected: after `transfer:generate` exits 0, the tool issues the app reload for **every** `AppServiceNames` service (`docker compose … kill -s SIGUSR1 app-yves-eu`, `… app-backoffice-eu`, …) and `console cache:empty-all` — visible as follow-on output. Then verify the serving stack picked up the regenerated code (hit an endpoint via 1c routing; with 1b's `opcache.validate_timestamps=1` the mtime change must be honored). This step is a mandatory gate — the freshness feature was the plan's headline claim and previously had zero acceptance coverage. It requires 1b/1c wired; if they are not, this task cannot be signed off.

- [ ] **Step 7: Tear down**

```bash
cd ~/www/spryker-lab
docker compose -p lab -f .lab/compose.yml down
```
Expected: stack removed.

---

## Self-Review

**Spec / decision coverage (1e scope):**
- Dedicated `cli` compose service — same Phase-1b app image, command `sleep infinity`, suite mounted at `/app`, reconciled `SPRYKER_*` env, `depends_on` the datastores → Task 2 (canonical 1c definition; amendment 1). ✓
- Core primitive `lab exec -- <cmd> [args…]` on the `cli` service with `vendor/bin` on PATH + env contract + store/env context → Tasks 3, 5, 7. ✓
- Sugar: `lab console X` = `console` bin forced; `lab cli` = interactive shell; `lab testing X` = testing-store context → Task 5. ✓
- Store/env context: default `APPLICATION_ENV=docker.dev`, `APPLICATION_STORE=<deploy default>`, `--store` overrides, always injected → Tasks 1, 3. ✓
- No-TTY safe: `-T` unless interactive; `lab exec`/`console`/`testing` non-interactive, `lab cli` interactive → Tasks 3, 5; proven in Task 8 Step 2. ✓
- Codegen freshness: `transfer:generate`/`api:generate`/`spryk-*` → app reload + targeted cache clear (Glue router clear+warmup via `GLUE_APPLICATION` for `api:generate`), only after exit 0 → Task 6, wired in Task 7. ✓ (addresses the stale-generated-code + wrong-router-warmup traps.)
- Implementation is `docker compose exec` orchestration in the Go binary, extending `cmd/lab` `run(...)` → Task 7. ✓
- Test strategy: pure Go unit tests assert the exact argv / TTY / store injection / `--` passthrough with no Docker; one bounded Docker smoke → Tasks 3–7 (unit) + Task 8 (**[STACK]**, controller-only). ✓

**Assumptions on 1b/1c interfaces — RESOLVED by the amendments section:** `generate.AppImage` (defined once, in 1c), `generate.AppServiceNames` (populated by 1c with the per-endpoint slugs), compose project name `lab` / outDir `.lab` (overridable), service name `cli` with the canonical 1c definition, reconciled `SPRYKER_*` env contract, deploy default store via 1c's `deploy.DefaultStore()`.

**Placeholder scan:** No "TBD/TODO"; every code step has complete Go. The `var _ = strings.TrimSpace` guard in Task 6 is annotated with explicit remove-if-unused instructions, not a placeholder. The `cli`-service `Networks` field is intentionally empty until 1c (documented), not a stub.

**Type/name consistency:** `Options`/`Resolve` (Task 1) consumed by `Plan` (Task 3), `ParseArgs` (Task 5), `FreshnessPlans` (Task 6), and `runExecLike` (Task 7). `ExecPlan.Argv` (Task 3) consumed by `Runner.Run` (Task 4) and produced by `FreshnessPlans` (Task 6). `Kind*` (Task 5) consumed by the dispatcher (Task 7). `deploy.DefaultStore()`/`Store`/`Stores` (Task 1) consumed by `Resolve`. `generate.AppImage`/`AppServiceNames` (Task 2/6) consumed by Task 2's compose emit and Task 7's freshness loop. Service name `cli` and mount `/app` are identical across Task 2 (compose) and Task 3 (`--workdir /app … cli`). ✓
