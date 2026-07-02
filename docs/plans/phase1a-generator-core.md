# Spryker Lab — Phase 1a: `lab` Generator Core (Go) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build the foundation of the `lab` CLI: a Go binary whose `generate` subcommand parses the real `deploy.dev.yml` into a typed model and emits a valid Docker Compose file (backing-service sidecars), a per-app service-connection env file, and a Caddyfile skeleton.

**Architecture:** A single static Go binary, `lab`. `cmd/lab` is the thin CLI; `internal/deploy` parses `deploy.dev.yml` into typed structs; `internal/generate` is a set of pure functions (`Compose`, `Env`, `Caddyfile`, `Generate`) that turn the model into output files. Generation is a pure YAML-in → files-out transform (no Docker, no network), so the test loop is fast Go tests: golden-file tests on the emitted artifacts plus a `docker compose config -q` validity gate as a shell step. This is the foundation the app image (1b), `lab up`/routing (1c), and seeding (1d) consume.

**Tech Stack:** Go 1.22+, `gopkg.in/yaml.v3` (the only third-party dependency). Docker/Compose used only in the final validity smoke, not in the unit loop.

**Design spec:** `docs/design.md`
**Phase-0 decisions:** `docs/phase0-decision.md`
**Real input file (read-only reference):** `~/www/suite/deploy.dev.yml` (override with `SUITE_DIR`)

## Post-review amendments (2026-07-02) — binding on downstream slices

This plan is **already executed** (Tasks 1–7 committed). The review found no
defect requiring rework of the 1a code itself, but it fixed deltas that the
consuming slices (1c/1d/1e) must implement — recorded here so nobody treats the
1a output as the finished contract:

1. **`composeService` must be extended, not replaced, by 1c** — it currently has
   no `volumes`/`ports`/`networks`/`depends_on` fields; 1c adds them (the seeded
   data dirs, the `:ro` code mount, `lab-shared`, and `service_healthy` gating
   all need somewhere to live).
2. **Healthchecks for `broker` and `search`** (only `database` has one today) —
   added by 1c; `search` especially (slow cold start) or `depends_on:
   service_healthy` is meaningless.
3. **Missing env keys** the 1c reconciliation must add on top of `app.env`:
   broker **AMQP** creds (`LAB_BROKER_USERNAME/PASSWORD` — today only the API
   creds are emitted), session/KV/search **namespaces** (parsed into the model
   but never emitted), search protocol + index prefix, and mail sender vars.
4. **Per-endpoint KV namespaces**: the deploy file carries
   `key_value_store.namespace` *inside endpoint blocks* (e.g. `yves_eu`), which
   the 1a `RegionServices` model cannot represent. 1c's `Endpoints()` model owns
   this — do not try to bolt it onto the region model.
5. **Digest pinning**: 1a emits floating tags (`mariadb:11.8`, …). 1c's
   `Generate()` resolves each image to a digest from the local daemon at
   generate time (never hand-written) and emits `image: <ref>@sha256:…`; the 1d
   manifest format-lock depends on this.
6. **`APPLICATION_ENV=docker.dev` in `app.env`** was emitted despite the
   "only `LAB_*` keys" boundary — harmless, but 1c's `spryker.env` is the
   authoritative place for it; treat the `app.env` copy as reference-only.
7. **Service naming**: the deploy file's `mail_catcher` is service/host `mail`
   in lab — 1c's env reconciliation must map any Spryker config keyed to the
   deploy name accordingly.

## Global Constraints

- Open-source components only.
- Single static Go binary; the ONLY third-party module is `gopkg.in/yaml.v3`. No other deps (no cobra/viper) — keep it lean.
- Work only in `~/www/spryker-lab`. Never write into `~/www/suite`; read `deploy.dev.yml` there read-only.
- No Jira keys or ticket numbers in source or comments.
- **Two separate Valkey instances** — `session` and `key_value_store` are distinct compose services on distinct hostnames. Never collapse to one.
- **Broker = LavinMQ** for the MVP (`cloudamqp/lavinmq:2.0.0`), even though the deploy file declares `engine: rabbitmq` — Lab substitutes the lean engine on the same AMQP contract. (A `--broker=rabbitmq` option is a later slice, not 1a.)
- **Pin images:** MariaDB from the deploy file's version (`mariadb-11.8` → `mariadb:11.8`), `opensearchproject/opensearch:1.3.20`, `valkey/valkey:8-alpine`, `cloudamqp/lavinmq:2.0.0`, `axllent/mailpit:latest` (mail sink is non-persistent; note to pin later).
- The emitted `compose.yml` MUST pass `docker compose config -q`.
- Generation is deterministic: identical input → byte-identical output (enables golden-file tests). Use structs and sorted maps; never rely on Go map iteration order in output.
- Scope boundary: 1a emits **backing-service sidecars + a service-connection env contract + a Caddyfile skeleton**. The app/`cli` containers, per-endpoint routing, and reconciling env keys to Spryker's exact `SPRYKER_*` names are explicitly deferred to 1b/1c and are called out where relevant — do not build them here.

---

### Task 1: Go module + `lab generate` CLI skeleton

**Files:**
- Create: `~/www/spryker-lab/go.mod`
- Create: `~/www/spryker-lab/cmd/lab/main.go`
- Test: `~/www/spryker-lab/cmd/lab/main_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces: `func run(args []string, stdout, stderr io.Writer) int` in `package main` — the testable entry point. `main()` calls `os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))`. `run` understands one subcommand, `generate`, with flags `--deploy <path>` (required) and `--out <dir>` (default `.lab`). Unknown/missing → non-zero exit + usage on stderr. In this task `generate` only validates flags and prints a "would generate" line (real wiring lands in Task 7).

- [ ] **Step 1: Create the Go module**

```bash
cd ~/www/spryker-lab
go mod init spryker-lab
go mod edit -go=1.22
```

- [ ] **Step 2: Write the failing test** — `cmd/lab/main_test.go`

```go
package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRun_NoArgs_PrintsUsageAndFails(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run(nil, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit for no args, got 0")
	}
	if !strings.Contains(errBuf.String(), "usage:") {
		t.Fatalf("expected usage on stderr, got %q", errBuf.String())
	}
}

func TestRun_GenerateMissingDeploy_Fails(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"generate"}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit when --deploy missing")
	}
	if !strings.Contains(errBuf.String(), "--deploy") {
		t.Fatalf("expected --deploy in error, got %q", errBuf.String())
	}
}

func TestRun_GenerateOK_ReportsPaths(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"generate", "--deploy", "x.yml", "--out", "outdir"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "outdir") {
		t.Fatalf("expected out dir echoed, got %q", out.String())
	}
}
```

- [ ] **Step 3: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./cmd/lab/`
Expected: FAIL — `run` (and package main) undefined / does not compile.

- [ ] **Step 4: Write minimal `cmd/lab/main.go`**

```go
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: lab generate --deploy <deploy.dev.yml> [--out <dir>]")
		return 2
	}
	switch args[0] {
	case "generate":
		fs := flag.NewFlagSet("generate", flag.ContinueOnError)
		fs.SetOutput(stderr)
		deploy := fs.String("deploy", "", "path to deploy.dev.yml (required)")
		out := fs.String("out", ".lab", "output directory")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *deploy == "" {
			fmt.Fprintln(stderr, "error: --deploy is required")
			return 2
		}
		// Real generation is wired in Task 7.
		fmt.Fprintf(stdout, "would generate from %s into %s\n", *deploy, *out)
		return 0
	default:
		fmt.Fprintf(stderr, "usage: unknown command %q; expected 'generate'\n", args[0])
		return 2
	}
}
```

- [ ] **Step 5: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./cmd/lab/`
Expected: PASS (3 tests).

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add go.mod cmd/lab
git commit -q -m "Phase 1a Task 1: lab CLI skeleton with generate subcommand"
```

---

### Task 2: `deploy` model + parser

**Files:**
- Create: `~/www/spryker-lab/internal/deploy/deploy.go`
- Test: `~/www/spryker-lab/internal/deploy/deploy_test.go`
- Create: `~/www/spryker-lab/internal/deploy/testdata/deploy.dev.yml`

**Interfaces:**
- Consumes: nothing.
- Produces: `package deploy` with `type Config struct{…}` and `func Parse(path string) (*Config, error)`. Exposed fields used by later tasks: `Config.Environment string`; `Config.Image.PHP.EnabledExtensions []string`; `Config.Services.Database.Engine/Version string`, `Config.Services.Database.Root Credentials`, `Config.Services.Broker.API Credentials`; `Config.Regions map[string]Region` where `Region.Services.Database RegionDatabase{Database,Username,Password string}`, `Region.Services.KeyValueStore.Namespace Scalar`, `Region.Services.Search.Namespace Scalar`. `Scalar` is a string type that unmarshals any YAML scalar (int or string) to its text form.

- [ ] **Step 1: Create the test fixture** — `internal/deploy/testdata/deploy.dev.yml`

This is a faithful trimmed copy of the blocks 1a needs from `~/www/suite/deploy.dev.yml` (services, regions.EU.services, image.php, top-level keys). Keep values identical to the real file.

```yaml
version: '0.1'
namespace: spryker
tag: 'dev'
environment: docker.dev
image:
    tag: spryker/php:8.4
    php:
        enabled-extensions:
            - otel
            - amqp
        ini:
            'upload_max_filesize': '100M'
            'post_max_size': '100M'
regions:
    EU:
        services:
            database:
                database: eu-docker
                username: spryker
                password: secret
            broker:
                namespace: eu-docker
            key_value_store:
                namespace: 1
            search:
                namespace: eu_search
services:
    database:
        engine: mysql
        version: mariadb-11.8
        root:
            username: 'root'
            password: 'secret'
    broker:
        engine: rabbitmq
        version: '4.1'
        api:
            username: 'spryker'
            password: 'secret'
    session:
        engine: valkey
    key_value_store:
        engine: valkey
    search:
        engine: opensearch
        version: '1.3'
    mail_catcher:
        engine: mailpit
```

- [ ] **Step 2: Write the failing test** — `internal/deploy/deploy_test.go`

```go
package deploy

import "testing"

func TestParse_RealisticFixture(t *testing.T) {
	c, err := Parse("testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if c.Environment != "docker.dev" {
		t.Errorf("Environment = %q, want docker.dev", c.Environment)
	}
	if c.Services.Database.Engine != "mysql" || c.Services.Database.Version != "mariadb-11.8" {
		t.Errorf("Database = %+v", c.Services.Database)
	}
	if c.Services.Database.Root.Username != "root" || c.Services.Database.Root.Password != "secret" {
		t.Errorf("Database.Root = %+v", c.Services.Database.Root)
	}
	if c.Services.Broker.API.Username != "spryker" || c.Services.Broker.API.Password != "secret" {
		t.Errorf("Broker.API = %+v", c.Services.Broker.API)
	}
	eu, ok := c.Regions["EU"]
	if !ok {
		t.Fatal("region EU missing")
	}
	if eu.Services.Database.Database != "eu-docker" || eu.Services.Database.Username != "spryker" {
		t.Errorf("EU.Database = %+v", eu.Services.Database)
	}
	// namespace: 1 (int in YAML) and eu_search (string) must both parse to text.
	if got := string(eu.Services.KeyValueStore.Namespace); got != "1" {
		t.Errorf("KeyValueStore.Namespace = %q, want 1", got)
	}
	if got := string(eu.Services.Search.Namespace); got != "eu_search" {
		t.Errorf("Search.Namespace = %q, want eu_search", got)
	}
}
```

- [ ] **Step 3: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/deploy/`
Expected: FAIL — `deploy` package / `Parse` undefined.

- [ ] **Step 4: Add the yaml dependency and write `internal/deploy/deploy.go`**

```bash
cd ~/www/spryker-lab && go get gopkg.in/yaml.v3@v3.0.1
```

```go
package deploy

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Scalar holds any YAML scalar (int or string) as its text form, so fields like
// key_value_store.namespace (an int, e.g. 1) and search.namespace (a string,
// e.g. eu_search) both parse without type errors.
type Scalar string

func (s *Scalar) UnmarshalYAML(value *yaml.Node) error {
	*s = Scalar(value.Value)
	return nil
}

type Credentials struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

type Service struct {
	Engine  string      `yaml:"engine"`
	Version string      `yaml:"version"`
	Root    Credentials `yaml:"root"`
	API     Credentials `yaml:"api"`
}

type Services struct {
	Database      Service `yaml:"database"`
	Broker        Service `yaml:"broker"`
	Session       Service `yaml:"session"`
	KeyValueStore Service `yaml:"key_value_store"`
	Search        Service `yaml:"search"`
	MailCatcher   Service `yaml:"mail_catcher"`
}

type RegionDatabase struct {
	Database string `yaml:"database"`
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

type Namespaced struct {
	Namespace Scalar `yaml:"namespace"`
}

type RegionServices struct {
	Database      RegionDatabase `yaml:"database"`
	Broker        Namespaced     `yaml:"broker"`
	KeyValueStore Namespaced     `yaml:"key_value_store"`
	Search        Namespaced     `yaml:"search"`
}

type Region struct {
	Services RegionServices `yaml:"services"`
}

type PHP struct {
	EnabledExtensions []string          `yaml:"enabled-extensions"`
	Ini               map[string]string `yaml:"ini"`
}

type Image struct {
	Tag string `yaml:"tag"`
	PHP PHP    `yaml:"php"`
}

type Config struct {
	Namespace   string            `yaml:"namespace"`
	Tag         string            `yaml:"tag"`
	Environment string            `yaml:"environment"`
	Image       Image             `yaml:"image"`
	Regions     map[string]Region `yaml:"regions"`
	Services    Services          `yaml:"services"`
}

func Parse(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read deploy file: %w", err)
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("parse deploy file: %w", err)
	}
	if c.Services.Database.Engine == "" {
		return nil, fmt.Errorf("deploy file has no services.database.engine")
	}
	return &c, nil
}
```

- [ ] **Step 5: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/deploy/`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add go.mod go.sum internal/deploy
git commit -q -m "Phase 1a Task 2: deploy.dev.yml typed model + parser"
```

---

### Task 3: engine → image mapping

**Files:**
- Create: `~/www/spryker-lab/internal/generate/images.go`
- Test: `~/www/spryker-lab/internal/generate/images_test.go`

**Interfaces:**
- Consumes: `deploy` service engine/version strings.
- Produces: `package generate` with `func DatabaseImage(engine, version string) (string, error)` and constants `BrokerImage`, `SessionImage`, `KeyValueStoreImage`, `SearchImage`, `MailImage` (all `string`). These are the pinned images later tasks put into the compose file.

- [ ] **Step 1: Write the failing test** — `internal/generate/images_test.go`

```go
package generate

import "testing"

func TestDatabaseImage(t *testing.T) {
	cases := []struct {
		engine, version, want string
		wantErr               bool
	}{
		{"mysql", "mariadb-11.8", "mariadb:11.8", false},
		{"mariadb", "mariadb-10.4", "mariadb:10.4", false},
		{"postgres", "", "postgres:17-alpine", false},
		{"oracle", "", "", true},
	}
	for _, c := range cases {
		got, err := DatabaseImage(c.engine, c.version)
		if c.wantErr {
			if err == nil {
				t.Errorf("DatabaseImage(%q,%q): expected error", c.engine, c.version)
			}
			continue
		}
		if err != nil {
			t.Errorf("DatabaseImage(%q,%q): %v", c.engine, c.version, err)
		}
		if got != c.want {
			t.Errorf("DatabaseImage(%q,%q) = %q, want %q", c.engine, c.version, got, c.want)
		}
	}
}

func TestPinnedImages(t *testing.T) {
	if BrokerImage != "cloudamqp/lavinmq:2.0.0" {
		t.Errorf("BrokerImage = %q", BrokerImage)
	}
	if SessionImage != "valkey/valkey:8-alpine" || KeyValueStoreImage != "valkey/valkey:8-alpine" {
		t.Errorf("valkey images wrong: %q / %q", SessionImage, KeyValueStoreImage)
	}
	if SearchImage != "opensearchproject/opensearch:1.3.20" {
		t.Errorf("SearchImage = %q", SearchImage)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/`
Expected: FAIL — `generate` package / symbols undefined.

- [ ] **Step 3: Write `internal/generate/images.go`**

```go
package generate

import (
	"fmt"
	"strings"
)

// Pinned sidecar images (Phase-0 decisions). Broker substitutes LavinMQ for the
// deploy file's declared RabbitMQ, on the same AMQP 0-9-1 + management-API contract.
const (
	BrokerImage        = "cloudamqp/lavinmq:2.0.0"
	SessionImage       = "valkey/valkey:8-alpine"
	KeyValueStoreImage = "valkey/valkey:8-alpine"
	SearchImage        = "opensearchproject/opensearch:1.3.20"
	MailImage          = "axllent/mailpit:latest" // non-persistent sink; pin in a later slice
)

// DatabaseImage maps the deploy file's database engine/version to a pinned image.
func DatabaseImage(engine, version string) (string, error) {
	switch engine {
	case "mysql", "mariadb":
		v := strings.TrimPrefix(version, "mariadb-")
		if v == "" {
			v = "11.8"
		}
		return "mariadb:" + v, nil
	case "postgres":
		return "postgres:17-alpine", nil
	default:
		return "", fmt.Errorf("unsupported database engine %q", engine)
	}
}
```

- [ ] **Step 4: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
cd ~/www/spryker-lab
git add internal/generate/images.go internal/generate/images_test.go
git commit -q -m "Phase 1a Task 3: engine->image mapping + pinned sidecar images"
```

---

### Task 4: compose generator (golden-file)

**Files:**
- Create: `~/www/spryker-lab/internal/generate/compose.go`
- Test: `~/www/spryker-lab/internal/generate/compose_test.go`
- Create: `~/www/spryker-lab/internal/generate/testdata/compose.golden.yml` (produced via `-update`, then committed)

**Interfaces:**
- Consumes: `*deploy.Config`, `DatabaseImage`, and the pinned image constants.
- Produces: `func Compose(c *deploy.Config) ([]byte, error)` returning deterministic YAML for the backing-service sidecars. Service names (= network hostnames): `database`, `session`, `key_value_store`, `broker`, `search`, `mail`. Two distinct valkey services. Output is marshaled from Go structs / sorted maps so it is byte-stable.

- [ ] **Step 1: Write the failing golden test** — `internal/generate/compose_test.go`

```go
package generate

import (
	"flag"
	"os"
	"testing"

	"spryker-lab/internal/deploy"
)

var update = flag.Bool("update", false, "update golden files")

func TestCompose_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := Compose(c)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	golden := "testdata/compose.golden.yml"
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("compose mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestCompose_Golden`
Expected: FAIL — `Compose` undefined.

- [ ] **Step 3: Write `internal/generate/compose.go`**

```go
package generate

import (
	"gopkg.in/yaml.v3"

	"spryker-lab/internal/deploy"
)

type composeHealth struct {
	Test     []string `yaml:"test"`
	Interval string   `yaml:"interval,omitempty"`
	Timeout  string   `yaml:"timeout,omitempty"`
	Retries  int      `yaml:"retries,omitempty"`
}

type composeService struct {
	Image       string            `yaml:"image"`
	Command     []string          `yaml:"command,omitempty"`
	Environment map[string]string `yaml:"environment,omitempty"`
	Healthcheck *composeHealth    `yaml:"healthcheck,omitempty"`
}

type composeFile struct {
	Services map[string]composeService `yaml:"services"`
}

// Compose builds the backing-service sidecar stack from the deploy file. It does
// NOT emit the app or cli containers or per-endpoint routing (Phase 1b/1c).
func Compose(c *deploy.Config) ([]byte, error) {
	dbImage, err := DatabaseImage(c.Services.Database.Engine, c.Services.Database.Version)
	if err != nil {
		return nil, err
	}
	// The single region's DB block carries the app database name + creds.
	var db deploy.RegionDatabase
	for _, r := range c.Regions {
		db = r.Services.Database
		break
	}

	cf := composeFile{Services: map[string]composeService{
		"database": {
			Image: dbImage,
			Environment: map[string]string{
				"MARIADB_ROOT_PASSWORD": c.Services.Database.Root.Password,
				"MARIADB_DATABASE":      db.Database,
				"MARIADB_USER":          db.Username,
				"MARIADB_PASSWORD":      db.Password,
			},
			Healthcheck: &composeHealth{
				Test:     []string{"CMD", "mariadb-admin", "ping", "-h", "localhost", "-uroot", "-p" + c.Services.Database.Root.Password},
				Interval: "10s", Timeout: "5s", Retries: 12,
			},
		},
		"session": {
			Image:   SessionImage,
			Command: []string{"valkey-server", "--save", "1", "1", "--dir", "/data"},
		},
		"key_value_store": {
			Image:   KeyValueStoreImage,
			Command: []string{"valkey-server", "--save", "1", "1", "--dir", "/data"},
		},
		"broker": {
			Image: BrokerImage,
		},
		"search": {
			Image: SearchImage,
			Environment: map[string]string{
				"discovery.type":         "single-node",
				"DISABLE_SECURITY_PLUGIN": "true",
				"OPENSEARCH_JAVA_OPTS":   "-Xms256m -Xmx256m",
			},
		},
		"mail": {
			Image: MailImage,
		},
	}}
	return yaml.Marshal(cf)
}
```

- [ ] **Step 4: Generate the golden file and review it**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestCompose_Golden -update`
Then inspect `internal/generate/testdata/compose.golden.yml`. Confirm: six services (`broker database key_value_store mail search session`, alphabetized by yaml.v3), `database` uses `mariadb:11.8` with root/user/pass env + a healthcheck, `session` and `key_value_store` are TWO separate valkey services, `broker` is `cloudamqp/lavinmq:2.0.0`, `search` is `opensearchproject/opensearch:1.3.20` with single-node/heap env.

- [ ] **Step 5: Run the test (no `-update`) to confirm it passes against the committed golden**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestCompose_Golden`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add internal/generate/compose.go internal/generate/compose_test.go internal/generate/testdata/compose.golden.yml
git commit -q -m "Phase 1a Task 4: compose sidecar generator (golden-tested)"
```

---

### Task 5: env generator (golden-file)

**Files:**
- Create: `~/www/spryker-lab/internal/generate/env.go`
- Test: `~/www/spryker-lab/internal/generate/env_test.go`
- Create: `~/www/spryker-lab/internal/generate/testdata/app.env.golden` (via `-update`, then committed)

**Interfaces:**
- Consumes: `*deploy.Config`.
- Produces: `func Env(c *deploy.Config) string` — the service-connection env contract as `KEY=VALUE\n` lines, deterministically ordered (a fixed slice, not a map). These are Lab-internal connection keys; reconciling them to Spryker's exact `SPRYKER_*` variable names is a Phase-1c task (noted in a header comment in the output).

- [ ] **Step 1: Write the failing golden test** — `internal/generate/env_test.go`

```go
package generate

import (
	"os"
	"strings"
	"testing"

	"spryker-lab/internal/deploy"
)

func TestEnv_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := Env(c)
	// Spot-check the load-bearing lines regardless of golden.
	for _, want := range []string{
		"LAB_DB_HOST=database",
		"LAB_DB_DATABASE=eu-docker",
		"LAB_SESSION_HOST=session",
		"LAB_KEY_VALUE_STORE_HOST=key_value_store",
		"LAB_BROKER_HOST=broker",
		"LAB_BROKER_API_PORT=15672",
		"LAB_MAIL_HOST=mail",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("env missing %q\n%s", want, got)
		}
	}
	golden := "testdata/app.env.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if got != string(want) {
		t.Errorf("env mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestEnv_Golden`
Expected: FAIL — `Env` undefined.

- [ ] **Step 3: Write `internal/generate/env.go`**

```go
package generate

import (
	"fmt"
	"strings"

	"spryker-lab/internal/deploy"
)

// Env emits the Lab service-connection contract. Keys are Lab-internal (LAB_*);
// mapping them to Spryker's exact SPRYKER_* runtime variables happens in Phase 1c
// against the real project config. Order is fixed for deterministic output.
func Env(c *deploy.Config) string {
	var db deploy.RegionDatabase
	for _, r := range c.Regions {
		db = r.Services.Database
		break
	}
	lines := [][2]string{
		{"# Lab service-connection contract (LAB_*). Reconciled to SPRYKER_* in Phase 1c.", ""},
		{"APPLICATION_ENV", c.Environment},
		{"LAB_DB_ENGINE", c.Services.Database.Engine},
		{"LAB_DB_HOST", "database"},
		{"LAB_DB_PORT", "3306"},
		{"LAB_DB_DATABASE", db.Database},
		{"LAB_DB_USERNAME", db.Username},
		{"LAB_DB_PASSWORD", db.Password},
		{"LAB_SESSION_HOST", "session"},
		{"LAB_SESSION_PORT", "6379"},
		{"LAB_KEY_VALUE_STORE_HOST", "key_value_store"},
		{"LAB_KEY_VALUE_STORE_PORT", "6379"},
		{"LAB_BROKER_HOST", "broker"},
		{"LAB_BROKER_PORT", "5672"},
		{"LAB_BROKER_API_HOST", "broker"},
		{"LAB_BROKER_API_PORT", "15672"},
		{"LAB_BROKER_API_USERNAME", c.Services.Broker.API.Username},
		{"LAB_BROKER_API_PASSWORD", c.Services.Broker.API.Password},
		{"LAB_SEARCH_HOST", "search"},
		{"LAB_SEARCH_PORT", "9200"},
		{"LAB_MAIL_HOST", "mail"},
		{"LAB_MAIL_PORT", "1025"},
	}
	var b strings.Builder
	for _, kv := range lines {
		if kv[1] == "" && strings.HasPrefix(kv[0], "#") {
			fmt.Fprintln(&b, kv[0])
			continue
		}
		fmt.Fprintf(&b, "%s=%s\n", kv[0], kv[1])
	}
	return b.String()
}
```

- [ ] **Step 4: Generate the golden and review**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestEnv_Golden -update`
Inspect `internal/generate/testdata/app.env.golden`: `LAB_DB_DATABASE=eu-docker`, `LAB_DB_USERNAME=spryker`, `LAB_BROKER_API_USERNAME=spryker`, two distinct valkey hosts, mail host/port.

- [ ] **Step 5: Run the test (no `-update`) to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestEnv_Golden`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add internal/generate/env.go internal/generate/env_test.go internal/generate/testdata/app.env.golden
git commit -q -m "Phase 1a Task 5: service-connection env generator (golden-tested)"
```

---

### Task 6: Caddyfile skeleton generator (golden-file)

**Files:**
- Create: `~/www/spryker-lab/internal/generate/caddy.go`
- Test: `~/www/spryker-lab/internal/generate/caddy_test.go`
- Create: `~/www/spryker-lab/internal/generate/testdata/Caddyfile.golden` (via `-update`, then committed)

**Interfaces:**
- Consumes: `*deploy.Config`.
- Produces: `func Caddyfile(c *deploy.Config) string` — a valid Caddyfile with the `local_certs` global block and a documented placeholder where per-endpoint reverse-proxy routes will be generated in Phase 1c. Keeping it valid-but-minimal lets 1c extend it without reworking 1a.

- [ ] **Step 1: Write the failing test** — `internal/generate/caddy_test.go`

```go
package generate

import (
	"os"
	"strings"
	"testing"

	"spryker-lab/internal/deploy"
)

func TestCaddyfile_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := Caddyfile(c)
	if !strings.Contains(got, "local_certs") {
		t.Errorf("Caddyfile missing local_certs:\n%s", got)
	}
	golden := "testdata/Caddyfile.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if got != string(want) {
		t.Errorf("Caddyfile mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestCaddyfile_Golden`
Expected: FAIL — `Caddyfile` undefined.

- [ ] **Step 3: Write `internal/generate/caddy.go`**

```go
package generate

import "spryker-lab/internal/deploy"

// Caddyfile emits the front-proxy skeleton. Per-endpoint reverse-proxy routes
// (hostname -> app container) are generated in Phase 1c once the app service
// exists; here we emit a valid global block so the file is usable immediately.
func Caddyfile(c *deploy.Config) string {
	return "{\n\tlocal_certs\n}\n\n# Per-endpoint routes are generated in Phase 1c (hostname -> app container).\n"
}
```

- [ ] **Step 4: Generate the golden and review**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestCaddyfile_Golden -update`
Inspect `internal/generate/testdata/Caddyfile.golden` — the `local_certs` global block + the routes comment.

- [ ] **Step 5: Run the test (no `-update`) to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestCaddyfile_Golden`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add internal/generate/caddy.go internal/generate/caddy_test.go internal/generate/testdata/Caddyfile.golden
git commit -q -m "Phase 1a Task 6: Caddyfile skeleton generator (golden-tested)"
```

---

### Task 7: `Generate()` writer + CLI wiring + compose validity smoke

**Files:**
- Create: `~/www/spryker-lab/internal/generate/generate.go`
- Test: `~/www/spryker-lab/internal/generate/generate_test.go`
- Modify: `~/www/spryker-lab/cmd/lab/main.go` (replace the Task-1 stub with real wiring)

**Interfaces:**
- Consumes: `Compose`, `Env`, `Caddyfile`, `deploy.Parse`.
- Produces: `func Generate(c *deploy.Config, outDir string) error` — writes `<outDir>/compose.yml`, `<outDir>/env/app.env`, `<outDir>/Caddyfile` (creating dirs). `run` in `cmd/lab` now parses the deploy file and calls `Generate`.

- [ ] **Step 1: Write the failing test** — `internal/generate/generate_test.go`

```go
package generate

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"

	"spryker-lab/internal/deploy"
)

func TestGenerate_WritesValidFiles(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	out := t.TempDir()
	if err := Generate(c, out); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, rel := range []string{"compose.yml", "env/app.env", "Caddyfile"} {
		if _, err := os.Stat(filepath.Join(out, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
	// compose.yml must be valid YAML with a services map.
	b, err := os.ReadFile(filepath.Join(out, "compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Services map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("emitted compose is not valid YAML: %v", err)
	}
	for _, svc := range []string{"database", "session", "key_value_store", "broker", "search", "mail"} {
		if _, ok := parsed.Services[svc]; !ok {
			t.Errorf("compose missing service %q", svc)
		}
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestGenerate_WritesValidFiles`
Expected: FAIL — `Generate` undefined.

- [ ] **Step 3: Write `internal/generate/generate.go`**

```go
package generate

import (
	"fmt"
	"os"
	"path/filepath"

	"spryker-lab/internal/deploy"
)

// Generate writes the compose file, the env file, and the Caddyfile into outDir.
func Generate(c *deploy.Config, outDir string) error {
	compose, err := Compose(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(outDir, "env"), 0o755); err != nil {
		return err
	}
	writes := []struct {
		path string
		data []byte
	}{
		{filepath.Join(outDir, "compose.yml"), compose},
		{filepath.Join(outDir, "env", "app.env"), []byte(Env(c))},
		{filepath.Join(outDir, "Caddyfile"), []byte(Caddyfile(c))},
	}
	for _, w := range writes {
		if err := os.WriteFile(w.path, w.data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", w.path, err)
		}
	}
	return nil
}
```

- [ ] **Step 4: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/generate/ -run TestGenerate_WritesValidFiles`
Expected: PASS.

- [ ] **Step 5: Wire the CLI — replace the stub branch in `cmd/lab/main.go`**

Replace the `case "generate":` body's final two lines (the `fmt.Fprintf(... "would generate" ...)` and `return 0`) with real wiring. Add the imports `"spryker-lab/internal/deploy"` and `"spryker-lab/internal/generate"`.

```go
		cfg, err := deploy.Parse(*deploy)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := generate.Generate(cfg, *out); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "generated compose.yml, env/app.env, Caddyfile in %s\n", *out)
		return 0
```

Note: the flag variable is named `deploy` and shadows the imported package `deploy`. Rename the flag var to `deployPath` in the `fs.String(...)` line and its uses to avoid the collision:
`deployPath := fs.String("deploy", "", "path to deploy.dev.yml (required)")`, then use `*deployPath`.

- [ ] **Step 6: Update the Task-1 CLI test for the new success behavior**

In `cmd/lab/main_test.go`, `TestRun_GenerateOK_ReportsPaths` currently passes a non-existent `x.yml`. Change it to point at the fixture and assert real output:

```go
func TestRun_GenerateOK_ReportsPaths(t *testing.T) {
	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"generate", "--deploy", "../../internal/deploy/testdata/deploy.dev.yml", "--out", tmp}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "generated") {
		t.Fatalf("expected success message, got %q", out.String())
	}
}
```

- [ ] **Step 7: Run the whole suite + build**

Run: `cd ~/www/spryker-lab && go build ./... && go test ./...`
Expected: build OK; all tests PASS.

- [ ] **Step 8: Compose-validity smoke against the REAL deploy file**

Run:
```bash
cd ~/www/spryker-lab
go run ./cmd/lab generate --deploy "$HOME/www/suite/deploy.dev.yml" --out /tmp/lab-out
docker compose -f /tmp/lab-out/compose.yml config -q && echo "COMPOSE_VALID"
cat /tmp/lab-out/env/app.env
```
Expected: `generated …` line, then `COMPOSE_VALID` (Docker Compose accepts the emitted file), and the env file shows `LAB_DB_DATABASE=eu-docker` etc. This is the behavioral gate — the generator's output is real-Compose-valid, not just golden-matching.

- [ ] **Step 9: Commit**

```bash
cd ~/www/spryker-lab
git add internal/generate/generate.go internal/generate/generate_test.go cmd/lab/main.go cmd/lab/main_test.go
git commit -q -m "Phase 1a Task 7: Generate() writer + CLI wiring + compose-validity smoke"
```

---

## Self-Review

**Spec / decision coverage (1a scope):**
- Parse real `deploy.dev.yml` → Task 2 (typed model incl. the int-vs-string namespace quirk). ✓
- Backing-service sidecars with pinned images, two separate Valkey instances, LavinMQ broker, single-node OpenSearch → Tasks 3–4. ✓
- Service-connection env contract → Task 5 (LAB_* keys; SPRYKER_* reconciliation explicitly deferred to 1c). ✓
- Caddyfile skeleton (routes deferred to 1c) → Task 6. ✓
- `lab generate` CLI + writer + real-Compose validity → Tasks 1, 7. ✓
- Deferred, named: app/cli containers, per-endpoint routing, SPRYKER_* env reconciliation, `--broker=rabbitmq` option (all 1b/1c+).

**Placeholder scan:** No "TBD/TODO"; every code step has complete code. The two in-output comments ("routes generated in Phase 1c", "reconciled to SPRYKER_* in Phase 1c") are intentional scope markers in generated artifacts, not plan placeholders.

**Type/name consistency:** `run(args, stdout, stderr) int` (Task 1) reused in Task 7's test. `deploy.Config`/`Parse`/`RegionDatabase`/`Scalar` (Task 2) used verbatim in Tasks 4/5/6/7. `DatabaseImage`+`BrokerImage`/`SessionImage`/`KeyValueStoreImage`/`SearchImage`/`MailImage` (Task 3) consumed by `Compose` (Task 4). `Compose`/`Env`/`Caddyfile` (Tasks 4/5/6) consumed by `Generate` (Task 7). Service names `database/session/key_value_store/broker/search/mail` are identical in `Compose` output and the `Generate` test assertion. The flag-var-vs-package `deploy` shadow is explicitly resolved in Task 7 Step 5. ✓
