# Spryker Lab — Phase 1d: Golden Physical Snapshot Seeding Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.
>
> **EXECUTION NOTE — READ FIRST.** `install + publish` and multi-GB physical snapshot/restore are LONG Docker operations (minutes to tens of minutes). They WILL exceed a sub-agent's 600s watchdog. **Never delegate a real install/publish or a multi-GB snapshot to a sub-agent.** Run those steps yourself (the controller), in the FOREGROUND, launched with `run_in_background: true` on the Bash tool and polled with a bounded outer timeout, or as a plain foreground command with an explicit long `timeout`. Every measurement/verification step must assert REAL DATA + a COMPLETE INDEX (a known SKU row, a rendered PDP, a non-empty search hit count) — never a bare `exit 0`. The fast Go unit loop (Tasks 1–4, 8) is normal-speed and may run inline.

**Goal:** Build `lab snapshot build` — run a REAL Spryker `install` + `publish` against a freshly-`lab up`'d stack, quiesce the datastores, and snapshot the physical data dirs (MariaDB + both Valkey + OpenSearch) into a versioned "golden set"; and `lab up --seed`, which copy-on-write clones the golden set so a fresh environment boots already-seeded in seconds. This confronts the toy-data snapshot from Spike D at REAL multi-GB scale.

**Architecture:** Phase 1d adds a `snapshot` subcommand group and a `--seed` flag to the existing `lab` binary from Phase 1a/1c. Two new Go packages: `internal/snapshot` (pure logic — manifest model, golden-set path layout, CoW verdict parsing, image-digest pinning checks) and `internal/cow` (a thin, testable wrapper around the PROVEN `spikes/snapshot/cow-copy.sh` mechanism: APFS `cp -c` on macOS, real-reflink probe on Linux, and a hard `NONE-full-copy` verdict that the CI lane must NOT accept as a fast clone). The heavy orchestration (`lab up` → `lab exec install/publish` → quiesce → physical copy) lives in shell helper scripts under `scripts/snapshot/` that the Go `snapshot` command shells out to, so the long Docker work is a scripted, foreground, restartable pipeline — not buried in Go. The golden set is a versioned directory tree (`db/`, `session/`, `key_value_store/`, `os/`) plus a `manifest.json` capturing the pinned image digests, engine versions, source git SHA, byte size, and build timings. Distribution is either the local golden dir (host CoW clone) or a baked OCI image layer pushed to GHCR (CI restore = an honest, budget-gated full copy out of the local layer — ext4 on `ubuntu-latest` has no reflink; see amendment 1).

**Tech Stack:** Go 1.22+, `gopkg.in/yaml.v3` (already a dep from 1a). Bash helper scripts for the Docker-heavy pipeline. Docker/Compose + the Phase-1c `lab up` stack. `jq` for reading OpenSearch health/counts in shell asserts. No new Go third-party modules.

**Design spec:** `docs/design.md` (Boot & seeding; the two hard constraints on physical snapshots)
**Phase-0 decisions:** `docs/phase0-decision.md` (Snapshot restore mechanism; carried risk #1)
**Proven mechanism (read-only reference):** `spikes/snapshot/cow-copy.sh`, `spikes/snapshot/verify.sh`, `spikes/snapshot/docker-compose.seed.yml`, `spikes/snapshot/docker-compose.clone.yml`
**Builds on:** Phase 1a (`lab generate` → `.lab/compose.yml`, `.lab/env/app.env`), Phase 1b (app/cli image), Phase 1c (`lab up` / `lab down` bring the full stack; `lab exec -- <cmd>` runs any `vendor/bin` binary in the `cli` service), **Phase 1f (broker-init + worker — the golden build drains queues through it, and seeded boot re-creates broker topology with it)**. **Assume these exist.** Where this plan needs a Phase-1c contract that may not be finalized, it is called out and defended behind a probe, never assumed silently.

## Post-review amendments (2026-07-02) — binding; override conflicting text below

1. **CI restore is an honest, budget-gated FULL COPY — stop calling it CoW.**
   Everywhere this plan says the baked-layer restore is "overlayfs CoW" it is
   wrong about its own implementation: `ci-restore.sh` does `docker create` +
   `docker cp` — a full recursive copy onto ext4. That is *fine* (a local,
   sequential copy from an already-pulled layer is tens of seconds and still
   crushes the ~5-min `build-db`) but it must be *said* and *gated*:
   `ci-restore.sh` measures and writes `RESTORE_SECONDS`, and the CI workflow
   **fails if it exceeds `LAB_RESTORE_BUDGET_SECONDS` (default 120)**. We
   deliberately do NOT run datastores directly off the baked layer: overlayfs
   copy-up is file-granular, so MariaDB's first write to a multi-GB
   `ibdata1`/`.ibd` would copy the whole file up. (`innodb_file_per_table` or
   btrfs runners are future options if the budget is ever blown.)
2. **CI must run the format-lock guard.** The Task-9 workflow calls the same
   digest verification as the host path (`lab snapshot verify` /
   `VerifyGoldenForStack`) against the manifest restored from the layer,
   **before** booting the stack. Today it never does — the guard the plan touts
   is host-only.
3. **Staleness is a feature, not a rebuild excuse (new Task 8b):** after
   restore, `lab up --seed` runs `propel:migration:check` and **warns** on
   pending migrations (with the manifest `SuiteSHA` vs worktree `HEAD` diff
   summary); `lab up --seed --migrate` applies `propel:migrate` (+ opt-in named
   importers). A full golden rebuild is the *refresh* path (lifecycle doc),
   never the only answer to a one-migration branch.
4. **Broker topology on seeded boot:** the golden set intentionally excludes the
   broker; `lab up --seed` therefore runs the 1f **broker-init** (vhost + user
   via mgmt API, `console queue:setup`) after the sidecars are healthy. The
   drain-to-empty-then-fresh-broker model only works if this step exists.
5. **The golden build hard-fails on an incomplete drain.** Task 5's
   `queue:worker:start --stop-when-empty` / `sync:data` steps lose their
   `|| echo WARN` — a failed drain aborts the build — and completeness is
   asserted directly: the broker mgmt API reports **0 messages across all
   queues** (`/api/queues`, `messages == 0`) before quiesce, and the OpenSearch
   assertion counts the **page index** specifically, not the global `_count`.
6. **Valkey stores are asserted, not hoped:** after quiesce, `build-golden.sh`
   asserts `key_value_store/` contains a non-empty RDB (post-`sync:data` it
   must have keys; `session/` may legitimately be empty but its RDB file must
   exist — the 1a compose already runs `--save 1 1`). The host build path also
   hard-fails a non-`IsTrueCoW` verdict, same as `seed-restore.sh`.
7. **Fix the install invocation:** `vendor/bin/install -r` takes a **recipe
   name** — `RECIPE` (default `docker`, from the deploy file's pipeline), a
   separate variable from `APPLICATION_ENV=docker.dev`. `install -r
   "$APPLICATION_ENV"` is wrong. Task 6's CLI wiring passes `RECIPE` through.
8. **Fix the SKU-readiness probe:** query the DB via
   `docker compose -p <project> exec -T database mariadb -u<user> -p<pass>
   <db> -e "SELECT …"` — never by wrapping a `mysql` client call inside
   `vendor/bin/console`. Drop the `|| true` fallbacks; a failed probe fails the
   build.
9. **Reinstate the post-restore perf probe** (Spike D's 200 insert+select
   round-trips) in Task 7, run against the *seeded* stack, so the macOS
   bind-mount/virtiofs runtime penalty is measured — boot-to-green alone does
   not expose it. Task 7 also records an executable bound:
   `SEEDED_BOOT_TO_GREEN_SECONDS <= LAB_SEED_BOOT_BUDGET_SECONDS` (default 60)
   — the headline "seconds, not minutes" claim becomes an assert, not prose.
10. **OpenSearch heap is explicit in the real pipeline:** the golden build and
    seeded boot set `OPENSEARCH_JAVA_OPTS` deliberately (start at `-Xms512m
    -Xmx512m`, adjust from Task 7 evidence) — the Phase-0 "heap floor" carried
    risk is resolved by measurement here, not silently dropped.
11. **`newestGolden` is engine-aware:** selection filters candidates to the
    running stack's engine (manifest field) before taking the lexical max, so a
    `postgres` set is never auto-picked for a MariaDB stack (digest verify stays
    as the backstop, but selection must not depend on it for correctness).
12. **`Metrics.RestoreSeconds` gets written** (by `seed-restore.sh`/
    `ci-restore.sh`), and `bake-golden-image.sh`'s dead `cp manifest.json
    "$build"` line is removed (the `COPY` resolves against `$GOLDEN_DIR`).
13. **Retention:** `lab snapshot prune --keep <n>` (default 2) removes older
    golden sets under the root; the lifecycle doc documents it. Multi-GB sets
    with date names accumulate fast.
14. **Task ordering:** the seeded-boot measurement inside Task 7 depends on
    Task 8's `up --seed` — execute 8 before 7's Step 4 (the plan text's
    ordering note stands; this makes it binding).

## Global Constraints

- Open-source components only.
- **MariaDB is the default engine** (`deploy.dev.yml` declares `mariadb-11.8`); Postgres 17 is a matrix variant. Golden sets are produced per DB engine — a MariaDB golden set is NOT loadable by Postgres and vice-versa.
- **Two separate Valkey instances** — `session` and `key_value_store` are distinct compose services with distinct data dirs. The golden set snapshots BOTH separately (`session/` and `key_value_store/`). Never collapse to one.
- **Pin datastore images by digest.** Physical data dirs are format-locked to the exact engine build (MariaDB major + glibc/musl collation; OpenSearch → its Lucene version). The `manifest.json` records the resolved `image@sha256:…` for every datastore, and restore refuses to boot a golden set whose recorded digest differs from the running compose image. Same pinned digest on macOS and CI.
- **Snapshot = the OUTPUT of a REAL `install + publish`.** NEVER a logical SQL dump. Spryker's importer/publisher is unenumerable (CC-39495 build-db-reuse decision) and a restore predating `publish:trigger-events` gives a partial OpenSearch index. We snapshot the whole physical data dirs AFTER a real publish, quiesced/consistent.
- **CI fast lane uses a baked image-layer restore, NOT host reflink.** `ubuntu-latest` is ext4 → `cp --reflink=always` fails → `cow-copy.sh` prints `COW=NONE-full-copy`. The CI path copies the golden set out of a baked OCI layer — an **explicit, timed full copy gated by `LAB_RESTORE_BUDGET_SECONDS`** (amendment 1; never described as CoW), format-lock-verified before boot, with data+index asserted after boot. The host path uses APFS `clonefile` and asserts the CoW block-sharing proof.
- No Jira keys or ticket numbers in source or comments. (Explain the "why" in plain words; keys belong in commits/PR titles.)
- Repo-relative or `$HOME`-absolute paths only in all commands and docs — never a bare vault/repo-relative path.
- **Never write into `~/www/suite`.** Read `deploy.dev.yml` there read-only (`SUITE_DIR`, default `$HOME/www/suite`). All Lab artifacts live under `~/www/spryker-lab` and the per-project `.lab/` dir.
- Work only in `~/www/spryker-lab`.
- Determinism where it is cheap: the Go manifest model marshals from structs / sorted maps so `manifest.json` is byte-stable for a fixed input (enables golden-file tests). The physical data dirs themselves are NOT byte-reproducible (publisher writes timestamps/segment names) — so they are asserted by *behaviour* (real row, real index count), never by checksum.

---

### Task 1: `snapshot` subcommand skeleton + golden-set path layout

**Files:**
- Create: `~/www/spryker-lab/internal/snapshot/layout.go`
- Test: `~/www/spryker-lab/internal/snapshot/layout_test.go`
- Modify: `~/www/spryker-lab/cmd/lab/main.go` (add `snapshot` command dispatch)
- Test: `~/www/spryker-lab/cmd/lab/main_test.go` (add snapshot-CLI cases)

**Interfaces:**
- Consumes: nothing (pure path logic).
- Produces: `package snapshot` with:
  - `type Layout struct { Root string }` — `Root` is the golden-set store root (default `$HOME/.lab/golden`, overridable).
  - `func NewLayout(root string) Layout`
  - `func (l Layout) SetDir(version string) string` → `<root>/<version>` (e.g. `.../golden/2026-07-02-mariadb`).
  - `func (l Layout) DataDir(version, store string) string` → `<root>/<version>/<store>` where `store ∈ {db, session, key_value_store, os}`.
  - `func (l Layout) ManifestPath(version string) string` → `<root>/<version>/manifest.json`.
  - `var DataStores = []string{"db", "session", "key_value_store", "os"}` — the four physical dirs (note: TWO valkey dirs).
  - CLI: `lab snapshot build [--version <v>] [--suite <dir>]` and `lab snapshot list`, wired in Task 1 only to validate flags + dispatch to a stub (real pipeline lands in Task 5/6). Unknown snapshot subcommand → non-zero + usage on stderr.

- [ ] **Step 1: Write the failing test** — `internal/snapshot/layout_test.go`

```go
package snapshot

import (
	"path/filepath"
	"testing"
)

func TestLayoutPaths(t *testing.T) {
	l := NewLayout("/tmp/golden")
	if got, want := l.SetDir("v1"), "/tmp/golden/v1"; got != want {
		t.Errorf("SetDir = %q, want %q", got, want)
	}
	if got, want := l.ManifestPath("v1"), "/tmp/golden/v1/manifest.json"; got != want {
		t.Errorf("ManifestPath = %q, want %q", got, want)
	}
	for _, s := range DataStores {
		got := l.DataDir("v1", s)
		want := filepath.Join("/tmp/golden/v1", s)
		if got != want {
			t.Errorf("DataDir(%q) = %q, want %q", s, got, want)
		}
	}
}

func TestDataStores_TwoValkeyDirs(t *testing.T) {
	has := map[string]bool{}
	for _, s := range DataStores {
		has[s] = true
	}
	for _, want := range []string{"db", "session", "key_value_store", "os"} {
		if !has[want] {
			t.Errorf("DataStores missing %q", want)
		}
	}
	if len(DataStores) != 4 {
		t.Errorf("DataStores must be exactly 4 physical dirs (db + two valkey + os), got %d: %v", len(DataStores), DataStores)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/snapshot/`
Expected: FAIL — `snapshot` package / symbols undefined.

- [ ] **Step 3: Write `internal/snapshot/layout.go`**

```go
package snapshot

import "path/filepath"

// DataStores are the four physical data directories a golden set snapshots.
// Note: session and key_value_store are TWO separate Valkey instances with
// distinct data dirs — Spryker keeps them split, so we never collapse them.
var DataStores = []string{"db", "session", "key_value_store", "os"}

// Layout resolves paths inside the golden-set store. A golden set is a versioned
// directory holding one subdir per physical data store plus a manifest.
type Layout struct {
	Root string
}

func NewLayout(root string) Layout {
	return Layout{Root: root}
}

func (l Layout) SetDir(version string) string {
	return filepath.Join(l.Root, version)
}

func (l Layout) DataDir(version, store string) string {
	return filepath.Join(l.SetDir(version), store)
}

func (l Layout) ManifestPath(version string) string {
	return filepath.Join(l.SetDir(version), "manifest.json")
}
```

- [ ] **Step 4: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/snapshot/`
Expected: PASS.

- [ ] **Step 5: Wire the `snapshot` command into the CLI** — modify `cmd/lab/main.go`

Add a `case "snapshot":` branch to the existing `switch args[0]` in `run`. It dispatches a second-level subcommand (`build` | `list`) and, in this task, only validates flags and prints a stub line (the real pipeline is Task 5/6). Add the import `"spryker-lab/internal/snapshot"`.

```go
	case "snapshot":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "usage: lab snapshot <build|list> [flags]")
			return 2
		}
		switch args[1] {
		case "build":
			fs := flag.NewFlagSet("snapshot build", flag.ContinueOnError)
			fs.SetOutput(stderr)
			version := fs.String("version", "", "golden-set version tag (default: <date>-<engine>)")
			suite := fs.String("suite", defaultSuiteDir(), "path to the Spryker suite checkout (read-only)")
			if err := fs.Parse(args[2:]); err != nil {
				return 2
			}
			// Real pipeline wired in Task 5/6.
			fmt.Fprintf(stdout, "would build golden set (version=%q suite=%q)\n", *version, *suite)
			return 0
		case "list":
			l := snapshot.NewLayout(defaultGoldenRoot())
			fmt.Fprintf(stdout, "golden-set root: %s\n", l.Root)
			return 0
		default:
			fmt.Fprintf(stderr, "usage: unknown snapshot subcommand %q; expected build|list\n", args[1])
			return 2
		}
```

Add these helpers near the top of `package main` (below `run`):

```go
func defaultSuiteDir() string {
	if v := os.Getenv("SUITE_DIR"); v != "" {
		return v
	}
	return filepath.Join(os.Getenv("HOME"), "www", "suite")
}

func defaultGoldenRoot() string {
	if v := os.Getenv("LAB_GOLDEN_ROOT"); v != "" {
		return v
	}
	return filepath.Join(os.Getenv("HOME"), ".lab", "golden")
}
```

Add `"path/filepath"` to the imports if not already present.

- [ ] **Step 6: Add CLI tests** — append to `cmd/lab/main_test.go`

```go
func TestRun_SnapshotNoSub_Fails(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"snapshot"}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero for bare snapshot")
	}
	if !strings.Contains(errBuf.String(), "build|list") {
		t.Fatalf("expected usage, got %q", errBuf.String())
	}
}

func TestRun_SnapshotBuild_ReportsStub(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"snapshot", "build", "--version", "v1", "--suite", "/x"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "v1") {
		t.Fatalf("expected version echoed, got %q", out.String())
	}
}
```

- [ ] **Step 7: Run the suite + build**

Run: `cd ~/www/spryker-lab && go build ./... && go test ./...`
Expected: build OK; all tests PASS (including the new snapshot + CLI cases and the pre-existing 1a tests).

- [ ] **Step 8: Commit**

```bash
cd ~/www/spryker-lab
git add internal/snapshot/layout.go internal/snapshot/layout_test.go cmd/lab/main.go cmd/lab/main_test.go
git commit -q -m "Phase 1d Task 1: snapshot subcommand skeleton + golden-set path layout"
```

---

### Task 2: golden-set manifest model (versioning, digest pins, metrics)

**Files:**
- Create: `~/www/spryker-lab/internal/snapshot/manifest.go`
- Test: `~/www/spryker-lab/internal/snapshot/manifest_test.go`
- Create: `~/www/spryker-lab/internal/snapshot/testdata/manifest.golden.json` (via `-update`, then committed)

**Interfaces:**
- Consumes: nothing (pure model).
- Produces:
  - `type Manifest struct{…}` with JSON fields: `Version`, `Engine` (e.g. `mariadb`), `SuiteSHA`, `BuiltAt` (RFC3339), `Images map[string]string` (store → `image@sha256:…`, sorted keys), `Metrics Metrics`.
  - `type Metrics struct { InstallPublishSeconds, SnapshotSeconds, RestoreSeconds int; SizeBytes map[string]int64 (per store, sorted); TotalSizeBytes int64; SearchDocCount int64; SearchGreen bool }`.
  - `func (m Manifest) Marshal() ([]byte, error)` — deterministic, sorted-key JSON with a trailing newline (byte-stable → golden-testable).
  - `func ParseManifest(b []byte) (*Manifest, error)`.
  - `func (m Manifest) Validate() error` — non-empty Version/Engine/SuiteSHA, all four `DataStores` present in `Images`, every image string contains `@sha256:` (digest-pinned, not a floating tag).

- [ ] **Step 1: Write the failing test** — `internal/snapshot/manifest_test.go`

```go
package snapshot

import (
	"flag"
	"os"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "update golden files")

func sampleManifest() Manifest {
	return Manifest{
		Version:  "2026-07-02-mariadb",
		Engine:   "mariadb",
		SuiteSHA: "abc1234",
		BuiltAt:  "2026-07-02T06:00:00Z",
		Images: map[string]string{
			"db":              "mariadb@sha256:1111111111111111111111111111111111111111111111111111111111111111",
			"session":         "valkey/valkey@sha256:2222222222222222222222222222222222222222222222222222222222222222",
			"key_value_store": "valkey/valkey@sha256:2222222222222222222222222222222222222222222222222222222222222222",
			"os":              "opensearchproject/opensearch@sha256:3333333333333333333333333333333333333333333333333333333333333333",
		},
		Metrics: Metrics{
			InstallPublishSeconds: 540,
			SnapshotSeconds:       12,
			RestoreSeconds:        3,
			SizeBytes: map[string]int64{
				"db": 1_600_000_000, "session": 40_000_000, "key_value_store": 90_000_000, "os": 2_300_000_000,
			},
			TotalSizeBytes: 4_030_000_000,
			SearchDocCount: 128_540,
			SearchGreen:    true,
		},
	}
}

func TestManifest_Roundtrip(t *testing.T) {
	m := sampleManifest()
	b, err := m.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	got, err := ParseManifest(b)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if got.Version != m.Version || got.Metrics.SearchDocCount != m.Metrics.SearchDocCount {
		t.Errorf("roundtrip mismatch: %+v", got)
	}
}

func TestManifest_Golden(t *testing.T) {
	b, err := sampleManifest().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	golden := "testdata/manifest.golden.json"
	if *update {
		if err := os.WriteFile(golden, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if string(b) != string(want) {
		t.Errorf("manifest mismatch:\n--- got ---\n%s\n--- want ---\n%s", b, want)
	}
}

func TestManifest_Validate(t *testing.T) {
	if err := sampleManifest().Validate(); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	// Floating tag (no digest) must be rejected — physical dirs are format-locked.
	bad := sampleManifest()
	bad.Images["db"] = "mariadb:11.8"
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("expected digest-pin error, got %v", err)
	}
	// Missing a data store must be rejected.
	missing := sampleManifest()
	delete(missing.Images, "key_value_store")
	if err := missing.Validate(); err == nil {
		t.Fatalf("expected error for missing key_value_store image")
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/snapshot/ -run TestManifest`
Expected: FAIL — `Manifest`/`Metrics`/`ParseManifest` undefined.

- [ ] **Step 3: Write `internal/snapshot/manifest.go`**

```go
package snapshot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Metrics records the real-scale numbers the build pipeline measures. These
// confront Phase-0 carried risk #1: real-data size, golden-set build time, and
// OpenSearch cold-recovery after a physical copy at multi-GB scale.
type Metrics struct {
	InstallPublishSeconds int              `json:"install_publish_seconds"`
	SnapshotSeconds       int              `json:"snapshot_seconds"`
	RestoreSeconds        int              `json:"restore_seconds"`
	SizeBytes             map[string]int64 `json:"size_bytes"`
	TotalSizeBytes        int64            `json:"total_size_bytes"`
	SearchDocCount        int64            `json:"search_doc_count"`
	SearchGreen           bool             `json:"search_green"`
}

// Manifest describes one versioned golden set: what produced it, which exact
// engine builds it is format-locked to (digest-pinned images), and the measured
// build/restore metrics.
type Manifest struct {
	Version  string            `json:"version"`
	Engine   string            `json:"engine"`
	SuiteSHA string            `json:"suite_sha"`
	BuiltAt  string            `json:"built_at"`
	Images   map[string]string `json:"images"`
	Metrics  Metrics           `json:"metrics"`
}

// Marshal emits deterministic, sorted-key JSON with a trailing newline so a
// fixed manifest is byte-stable (golden-testable). The physical data dirs are
// NOT byte-reproducible; only this metadata is.
func (m Manifest) Marshal() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	// json.Marshal already sorts map keys, so Images/SizeBytes are stable.
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func ParseManifest(b []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	return &m, nil
}

// Validate enforces the format-lock invariants: identity fields present, all
// four physical stores have an image, and every image is digest-pinned.
func (m Manifest) Validate() error {
	if m.Version == "" || m.Engine == "" || m.SuiteSHA == "" {
		return fmt.Errorf("manifest missing version/engine/suite_sha")
	}
	for _, s := range DataStores {
		img, ok := m.Images[s]
		if !ok || img == "" {
			return fmt.Errorf("manifest missing image for data store %q", s)
		}
		if !strings.Contains(img, "@sha256:") {
			return fmt.Errorf("image %q for %q is not digest-pinned (physical dirs are format-locked to the exact engine build)", img, s)
		}
	}
	return nil
}
```

- [ ] **Step 4: Generate the golden manifest and review**

Run: `cd ~/www/spryker-lab && mkdir -p internal/snapshot/testdata && go test ./internal/snapshot/ -run TestManifest_Golden -update`
Inspect `internal/snapshot/testdata/manifest.golden.json`: sorted `images` keys (db, key_value_store, os, session), all digest-pinned, `metrics` present with per-store `size_bytes`.

- [ ] **Step 5: Run the tests (no `-update`) to confirm they pass**

Run: `cd ~/www/spryker-lab && go test ./internal/snapshot/`
Expected: PASS.

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add internal/snapshot/manifest.go internal/snapshot/manifest_test.go internal/snapshot/testdata/manifest.golden.json
git commit -q -m "Phase 1d Task 2: golden-set manifest model with digest-pin validation + metrics"
```

---

### Task 3: CoW clone wrapper + verdict parsing (macOS reflink / CI full-copy split)

**Files:**
- Create: `~/www/spryker-lab/internal/cow/cow.go`
- Test: `~/www/spryker-lab/internal/cow/cow_test.go`
- Create: `~/www/spryker-lab/scripts/snapshot/cow-copy.sh` (adapted from the proven `spikes/snapshot/cow-copy.sh`)

**Interfaces:**
- Consumes: `scripts/snapshot/cow-copy.sh` (shells out).
- Produces: `package cow` with:
  - `type Verdict string` and constants `VerdictClonefile = "apfs-clonefile"`, `VerdictReflink = "reflink"`, `VerdictFullCopy = "NONE-full-copy"`.
  - `func ParseVerdict(scriptStdout string) (Verdict, error)` — reads the `COW=<verdict>` line the script prints.
  - `func (v Verdict) IsTrueCoW() bool` — true only for clonefile/reflink; **false for full-copy**. This is the gate that stops the CI/host fast path from false-greening on a silent full byte copy.
  - `func Clone(scriptPath, src, dst string) (Verdict, error)` — runs the script, returns the parsed verdict; a non-zero exit is an error.

- [ ] **Step 1: Copy the proven CoW script into the repo (not the spike dir)** — `scripts/snapshot/cow-copy.sh`

This is byte-for-byte the proven `spikes/snapshot/cow-copy.sh` (APFS `cp -c`; on Linux it probes `--reflink=always` first and only claims reflink if the probe succeeds, else prints the honest full-copy verdict). Create it:

```bash
mkdir -p ~/www/spryker-lab/scripts/snapshot
cp ~/www/spryker-lab/spikes/snapshot/cow-copy.sh ~/www/spryker-lab/scripts/snapshot/cow-copy.sh
chmod +x ~/www/spryker-lab/scripts/snapshot/cow-copy.sh
```

Confirm its content matches (the exact script, for reference — do NOT hand-retype, use the `cp` above):

```bash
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
```

- [ ] **Step 2: Write the failing test** — `internal/cow/cow_test.go`

```go
package cow

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseVerdict(t *testing.T) {
	cases := []struct {
		out     string
		want    Verdict
		wantErr bool
	}{
		{"COW=apfs-clonefile\n", VerdictClonefile, false},
		{"COW=reflink\n", VerdictReflink, false},
		{"COW=NONE-full-copy (fs has no reflink, e.g. ext4 on ubuntu-latest)\n", VerdictFullCopy, false},
		{"no verdict here", "", true},
	}
	for _, c := range cases {
		got, err := ParseVerdict(c.out)
		if c.wantErr {
			if err == nil {
				t.Errorf("ParseVerdict(%q): expected error", c.out)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("ParseVerdict(%q) = %q,%v want %q", c.out, got, err, c.want)
		}
	}
}

func TestIsTrueCoW(t *testing.T) {
	if !VerdictClonefile.IsTrueCoW() || !VerdictReflink.IsTrueCoW() {
		t.Error("clonefile/reflink must count as true CoW")
	}
	if VerdictFullCopy.IsTrueCoW() {
		t.Error("full-copy must NOT count as true CoW (would false-green a silent full byte copy)")
	}
}

func TestClone_RealFile(t *testing.T) {
	// Uses the checked-in script against a tmp file; verdict is platform-dependent
	// (clonefile on macOS, reflink-or-full-copy on Linux) but must be non-empty and
	// the clone must exist with identical bytes.
	script, err := filepath.Abs("../../scripts/snapshot/cow-copy.sh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Skipf("cow-copy.sh not present yet: %v", err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.bin")
	if err := os.WriteFile(src, []byte("golden-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "clone", "src.bin")
	v, err := Clone(script, src, dst)
	if err != nil {
		t.Fatalf("Clone: %v", err)
	}
	if v == "" {
		t.Fatal("empty verdict")
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "golden-bytes" {
		t.Fatalf("clone content = %q err=%v", got, err)
	}
}
```

- [ ] **Step 3: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/cow/`
Expected: FAIL — `cow` package / symbols undefined.

- [ ] **Step 4: Write `internal/cow/cow.go`**

```go
package cow

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

type Verdict string

const (
	VerdictClonefile Verdict = "apfs-clonefile"
	VerdictReflink   Verdict = "reflink"
	VerdictFullCopy  Verdict = "NONE-full-copy"
)

var verdictRE = regexp.MustCompile(`(?m)^COW=([a-zA-Z-]+)`)

// ParseVerdict extracts the COW=<verdict> line cow-copy.sh prints.
func ParseVerdict(scriptStdout string) (Verdict, error) {
	m := verdictRE.FindStringSubmatch(scriptStdout)
	if m == nil {
		return "", fmt.Errorf("no COW= verdict in script output: %q", strings.TrimSpace(scriptStdout))
	}
	return Verdict(m[1]), nil
}

// IsTrueCoW reports whether the clone shared blocks. A full byte copy (ext4 with
// no reflink) returns false so callers on a "fast clone" path can refuse to
// false-green — the host lane demands a true clonefile/reflink; the CI lane must
// instead restore from a baked image layer (budget-gated full copy), never this path.
func (v Verdict) IsTrueCoW() bool {
	return v == VerdictClonefile || v == VerdictReflink
}

// Clone runs cow-copy.sh src -> dst and returns the parsed verdict.
func Clone(scriptPath, src, dst string) (Verdict, error) {
	cmd := exec.Command(scriptPath, src, dst)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("cow-copy.sh %s -> %s: %w\n%s", src, dst, err, out)
	}
	return ParseVerdict(string(out))
}
```

- [ ] **Step 5: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/cow/`
Expected: PASS. On macOS the `TestClone_RealFile` verdict is `apfs-clonefile`.

- [ ] **Step 6: Commit**

```bash
cd ~/www/spryker-lab
git add internal/cow/cow.go internal/cow/cow_test.go scripts/snapshot/cow-copy.sh
git commit -q -m "Phase 1d Task 3: CoW clone wrapper + verdict parsing (true-CoW gate)"
```

---

### Task 4: image-digest resolver (pin the running datastore images)

**Files:**
- Create: `~/www/spryker-lab/internal/snapshot/digest.go`
- Test: `~/www/spryker-lab/internal/snapshot/digest_test.go`

**Interfaces:**
- Consumes: the `compose.yml` service→image mapping (via a tiny parse) + `docker image inspect` for digests.
- Produces:
  - `func StoreServiceImages(composePath string) (map[string]string, error)` — reads the generated `compose.yml`, returns `{db,session,key_value_store,os}` → image reference (tag form). Maps compose service names (`database`,`session`,`key_value_store`,`search`) to golden-set store keys (`db`,`session`,`key_value_store`,`os`).
  - `func ResolveDigest(inspectJSON []byte) (string, error)` — parses `docker image inspect` JSON, returns the first `RepoDigests` entry (`repo@sha256:…`); errors if none (image not pulled by digest / built locally without a digest).
  - `func ResolveStoreDigests(composePath string, inspect func(image string) ([]byte, error)) (map[string]string, error)` — combines the two; `inspect` is injected so it is unit-testable without Docker.

- [ ] **Step 1: Write the failing test** — `internal/snapshot/digest_test.go`

```go
package snapshot

import (
	"os"
	"path/filepath"
	"testing"
)

const composeSample = `services:
  database:
    image: mariadb:11.8
  session:
    image: valkey/valkey:8-alpine
  key_value_store:
    image: valkey/valkey:8-alpine
  broker:
    image: cloudamqp/lavinmq:2.0.0
  search:
    image: opensearchproject/opensearch:1.3.20
  mail:
    image: axllent/mailpit:latest
`

func writeCompose(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "compose.yml")
	if err := os.WriteFile(p, []byte(composeSample), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestStoreServiceImages(t *testing.T) {
	got, err := StoreServiceImages(writeCompose(t))
	if err != nil {
		t.Fatalf("StoreServiceImages: %v", err)
	}
	want := map[string]string{
		"db":              "mariadb:11.8",
		"session":         "valkey/valkey:8-alpine",
		"key_value_store": "valkey/valkey:8-alpine",
		"os":              "opensearchproject/opensearch:1.3.20",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("store %q = %q, want %q", k, got[k], v)
		}
	}
}

func TestResolveDigest(t *testing.T) {
	j := []byte(`[{"RepoDigests":["mariadb@sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca"]}]`)
	got, err := ResolveDigest(j)
	if err != nil {
		t.Fatalf("ResolveDigest: %v", err)
	}
	if got != "mariadb@sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca" {
		t.Errorf("digest = %q", got)
	}
	if _, err := ResolveDigest([]byte(`[{"RepoDigests":[]}]`)); err == nil {
		t.Error("expected error when image has no RepoDigests (not digest-pinned)")
	}
}

func TestResolveStoreDigests_Injected(t *testing.T) {
	inspect := func(image string) ([]byte, error) {
		// deterministic fake digest per image
		return []byte(`[{"RepoDigests":["` + image + `@sha256:1111111111111111111111111111111111111111111111111111111111111111"]}]`), nil
	}
	got, err := ResolveStoreDigests(writeCompose(t), inspect)
	if err != nil {
		t.Fatalf("ResolveStoreDigests: %v", err)
	}
	for _, s := range DataStores {
		if got[s] == "" {
			t.Errorf("missing digest for %q", s)
		}
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/snapshot/ -run 'StoreServiceImages|ResolveDigest|ResolveStoreDigests'`
Expected: FAIL — symbols undefined.

- [ ] **Step 3: Write `internal/snapshot/digest.go`**

```go
package snapshot

import (
	"encoding/json"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// composeServiceForStore maps a golden-set store key to the compose service
// name that owns its data dir. Two valkey services map to two distinct stores.
var composeServiceForStore = map[string]string{
	"db":              "database",
	"session":         "session",
	"key_value_store": "key_value_store",
	"os":              "search",
}

type composeDoc struct {
	Services map[string]struct {
		Image string `yaml:"image"`
	} `yaml:"services"`
}

// StoreServiceImages reads compose.yml and returns store-key -> image (tag form).
func StoreServiceImages(composePath string) (map[string]string, error) {
	b, err := os.ReadFile(composePath)
	if err != nil {
		return nil, fmt.Errorf("read compose: %w", err)
	}
	var doc composeDoc
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("parse compose: %w", err)
	}
	out := map[string]string{}
	for store, svc := range composeServiceForStore {
		s, ok := doc.Services[svc]
		if !ok || s.Image == "" {
			return nil, fmt.Errorf("compose service %q (for store %q) missing or has no image", svc, store)
		}
		out[store] = s.Image
	}
	return out, nil
}

// ResolveDigest parses `docker image inspect` JSON and returns repo@sha256:…
func ResolveDigest(inspectJSON []byte) (string, error) {
	var arr []struct {
		RepoDigests []string `json:"RepoDigests"`
	}
	if err := json.Unmarshal(inspectJSON, &arr); err != nil {
		return "", fmt.Errorf("parse image inspect: %w", err)
	}
	if len(arr) == 0 || len(arr[0].RepoDigests) == 0 {
		return "", fmt.Errorf("image has no RepoDigests — not digest-pinned (pull by digest, do not build locally untagged)")
	}
	return arr[0].RepoDigests[0], nil
}

// ResolveStoreDigests resolves every data store's image to its digest. inspect is
// injected (a wrapper over `docker image inspect`) so this is unit-testable.
func ResolveStoreDigests(composePath string, inspect func(image string) ([]byte, error)) (map[string]string, error) {
	images, err := StoreServiceImages(composePath)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for store, img := range images {
		j, err := inspect(img)
		if err != nil {
			return nil, fmt.Errorf("inspect %s: %w", img, err)
		}
		d, err := ResolveDigest(j)
		if err != nil {
			return nil, fmt.Errorf("digest for %s: %w", img, err)
		}
		out[store] = d
	}
	return out, nil
}
```

- [ ] **Step 4: Run the tests to confirm they pass**

Run: `cd ~/www/spryker-lab && go test ./internal/snapshot/`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
cd ~/www/spryker-lab
git add internal/snapshot/digest.go internal/snapshot/digest_test.go
git commit -q -m "Phase 1d Task 4: datastore image-digest resolver (format-lock pinning)"
```

---

### Task 5: build-golden pipeline script (REAL install + publish + quiesce + snapshot)

> **LONG DOCKER — controller-only, foreground.** This task's script runs a REAL `install + publish` on the multi-GB dataset. Do NOT delegate its execution to a sub-agent. When you run it (Task 7), launch it with `run_in_background: true` and poll, or run foreground with a generous `timeout` (e.g. 3600000 ms). The script itself is authored/committed here; it is only *executed* in Task 7.

**Files:**
- Create: `~/www/spryker-lab/scripts/snapshot/build-golden.sh`
- Test: `~/www/spryker-lab/scripts/snapshot/build-golden.bats` OR a shell smoke asserting `--help`/dry-run (see Step 3). No Docker in the unit loop.

**Interfaces:**
- Consumes: Phase-1c `lab up` (brings the full stack against a project `.lab/`), `lab exec -- <cmd>` (runs `vendor/bin/install`, `vendor/bin/console`), `lab down` (quiesce), `scripts/snapshot/cow-copy.sh`, the `lab` binary's `snapshot` writer (Task 6 writes the manifest; this script emits a metrics sidecar the writer reads).
- Produces: a physical golden set at `$LAB_GOLDEN_ROOT/<version>/{db,session,key_value_store,os}` plus a `metrics.env` sidecar (`INSTALL_PUBLISH_SECONDS=…`, per-store `SIZE_*_BYTES=…`, `SEARCH_DOC_COUNT=…`, `SEARCH_GREEN=…`) that Task 6's Go writer folds into `manifest.json`.

**Pipeline (documented, then scripted):**
1. `lab up` a fresh stack (Phase 1c) with the data dirs **bind-mounted** under a known scratch dir (`LAB_DATA_DIR`) so the physical dirs are host-reachable for the snapshot copy. (Plain bind mounts, not named volumes — the earlier "named volumes bound to a dir" wording was self-contradictory. macOS bind/virtiofs I/O is slower and the **seeded runtime also runs off a bind mount**, so this is a runtime cost too — which is exactly why amendment 9 reinstates the post-restore query-latency probe in Task 7.)
2. `lab exec -- vendor/bin/install -r $APPLICATION_ENV` — the REAL importer/publisher. TIMED.
3. `lab exec -- vendor/bin/console publish:trigger-events` then drain the queue and `console sync:data` if the install recipe does not already publish+sync (assert the index is populated, next step) — so the OpenSearch index is COMPLETE, not partial.
4. Assert readiness BEFORE snapshotting: MariaDB has the demo catalog (a known SKU row), OpenSearch cluster is green AND `page` index doc count > 0. Record `SEARCH_DOC_COUNT`, `SEARCH_GREEN`.
5. **Quiesce**: `lab down --timeout 120` (generous — a multi-GB OpenSearch index must flush translog before SIGKILL; the toy spike used 60s, real data needs more). This is what makes the physical files consistent.
6. Measure per-store byte sizes (`du -sb`), snapshot each physical dir into the golden set with `cow-copy.sh` (fast local clone of the *scratch* dirs into the golden store), TIMED.
7. Write `metrics.env`.

- [ ] **Step 1: Write `scripts/snapshot/build-golden.sh`**

```bash
#!/usr/bin/env bash
# Build a golden set from a REAL install + publish. LONG-RUNNING: run foreground
# from the controller, never from a 600s-watchdog sub-agent.
set -euo pipefail

VERSION="${VERSION:?set VERSION (e.g. 2026-07-02-mariadb)}"
SUITE_DIR="${SUITE_DIR:-$HOME/www/suite}"
LAB_GOLDEN_ROOT="${LAB_GOLDEN_ROOT:-$HOME/.lab/golden}"
APPLICATION_ENV="${APPLICATION_ENV:-docker.dev}"
# install -r takes a RECIPE name (the deploy file's pipeline), NOT an env value.
RECIPE="${RECIPE:-docker}"
# Host-reachable scratch dirs the running stack binds its data volumes to, so the
# physical dirs can be CoW-copied into the golden store after quiesce.
SCRATCH="${SCRATCH:-$HOME/.lab/scratch/$VERSION}"
LAB="${LAB:-$(cd "$(dirname "$0")/../.." && pwd)/lab}"       # the built lab binary
COW="$(cd "$(dirname "$0")" && pwd)/cow-copy.sh"

log() { printf '== %s ==\n' "$*"; }
die() { echo "FAIL: $*" >&2; exit 1; }

GOLDEN="$LAB_GOLDEN_ROOT/$VERSION"
mkdir -p "$GOLDEN" "$SCRATCH"

# Linux/CI: OpenSearch needs a high mmap count before any large index recovers.
if [ "$(uname)" = "Linux" ]; then
  sudo -n sysctl -w vm.max_map_count=262144 || echo "WARN: could not raise vm.max_map_count" >&2
fi

# 1) Fresh stack. LAB_DATA_DIR tells Phase-1c up to bind data volumes under SCRATCH.
log "lab up (fresh, data bound to $SCRATCH)"
LAB_DATA_DIR="$SCRATCH" "$LAB" up --no-seed || die "lab up failed"

# 2) REAL install + publish (TIMED). This is the unenumerable importer/publisher.
log "install + publish (real, timed)"
t0=$(date +%s)
"$LAB" exec -- vendor/bin/install -r "$RECIPE" || die "install failed"
# Belt-and-braces publish so the search index is COMPLETE, not partial: republish
# events, drain the queue, sync into OpenSearch. A failed drain ABORTS the build —
# a partially-drained queue must never be snapshotted (amendment 5).
"$LAB" exec -- vendor/bin/console publish:trigger-events || die "publish:trigger-events failed"
"$LAB" exec -- vendor/bin/console queue:worker:start --stop-when-empty || die "queue drain failed"
"$LAB" exec -- vendor/bin/console sync:data || die "sync:data failed"
# Drain completeness asserted directly at the broker: 0 messages across all queues.
QDEPTH=$("$LAB" exec -- sh -lc \
  'curl -fsS -u "$SPRYKER_BROKER_API_USERNAME:$SPRYKER_BROKER_API_PASSWORD" \
   "http://$SPRYKER_BROKER_API_HOST:$SPRYKER_BROKER_API_PORT/api/queues" \
   | jq "[.[].messages] | add // 0"' | tr -dc '0-9' || echo unknown)
[ "${QDEPTH:-1}" = "0" ] || die "broker not drained (messages=$QDEPTH) — refusing to snapshot"
t1=$(date +%s)
INSTALL_PUBLISH_SECONDS=$((t1 - t0))
log "install+publish took ${INSTALL_PUBLISH_SECONDS}s"

# 3) Assert REAL data + COMPLETE index BEFORE snapshot (never trust exit 0 alone).
# Query the DB via the database service directly (amendment 8) — never by wrapping
# a mysql client inside vendor/bin/console. No || true: a failed probe fails the build.
log "assert catalog + search index populated"
PROJECT="${LAB_PROJECT:-lab-$(basename "$SUITE_DIR")}"
SKU_COUNT=$(docker compose -p "$PROJECT" exec -T database \
  mariadb -N -B -uspryker -p"$SPRYKER_DB_PASSWORD" "$SPRYKER_DB_DATABASE" \
  -e "select count(*) from spy_product" | tr -dc '0-9')
[ "${SKU_COUNT:-0}" -gt 0 ] 2>/dev/null || die "no products in DB after install (SKU_COUNT=${SKU_COUNT:-?})"

# OpenSearch: cluster green + non-empty doc count on the PAGE index specifically —
# a global _count can be greened by a non-page leftover index (amendment 5).
OS="$("$LAB" exec -- sh -lc 'echo "$SPRYKER_SEARCH_HOST"' | tr -d '[:space:]')"
SEARCH_GREEN=$("$LAB" exec -- sh -lc "curl -fsS http://$OS:9200/_cluster/health | jq -r .status")
SEARCH_DOC_COUNT=$("$LAB" exec -- sh -lc "curl -fsS 'http://$OS:9200/*page*/_count' | jq -r .count" | tr -dc '0-9')
[ "${SEARCH_DOC_COUNT:-0}" -gt 0 ] 2>/dev/null || die "page index empty after publish (partial index) — doc_count=${SEARCH_DOC_COUNT:-?}"
log "catalog OK (spy_product=$SKU_COUNT); search status=$SEARCH_GREEN page_docs=$SEARCH_DOC_COUNT"

# 4) QUIESCE — generous timeout so a multi-GB OS index flushes translog before kill.
log "quiesce (lab down --timeout 120)"
"$LAB" down --timeout 120 || die "lab down failed"

# 5) Measure sizes + CoW-copy each physical dir into the golden store (TIMED).
declare -A SRC=( [db]="$SCRATCH/db" [session]="$SCRATCH/session" [key_value_store]="$SCRATCH/key_value_store" [os]="$SCRATCH/os" )
log "snapshot physical dirs -> $GOLDEN"
s0=$(date +%s)
: > "$GOLDEN/metrics.env"
TOTAL=0
# Valkey persistence asserted, not hoped (amendment 6): after quiesce the KV store
# must hold a non-trivial RDB (sync:data wrote keys); session's RDB must exist.
KV_RDB=$(find "$SCRATCH/key_value_store" -name '*.rdb' -size +1k | head -1)
[ -n "$KV_RDB" ] || die "key_value_store RDB missing/empty after quiesce — nothing was persisted"
find "$SCRATCH/session" -name '*.rdb' | grep -q . || die "session RDB file missing after quiesce"

for store in db session key_value_store os; do
  src="${SRC[$store]}"
  [ -d "$src" ] || die "expected data dir missing: $src (check Phase-1c LAB_DATA_DIR binding)"
  sz=$(du -sk "$src" | awk '{print $1*1024}')
  TOTAL=$((TOTAL + sz))
  echo "SIZE_${store}_BYTES=$sz" >> "$GOLDEN/metrics.env"
  verdict=$("$COW" "$src" "$GOLDEN/$store")
  echo "  $store: ${sz} bytes ($verdict)"
  # Host build hard-fails a silent full copy, same as seed-restore.sh (amendment 6).
  case "$verdict" in *NONE-full-copy*) die "non-CoW copy for $store ($verdict) on the host build path";; esac
done
s1=$(date +%s)

{
  echo "INSTALL_PUBLISH_SECONDS=$INSTALL_PUBLISH_SECONDS"
  echo "SNAPSHOT_SECONDS=$((s1 - s0))"
  echo "TOTAL_SIZE_BYTES=$TOTAL"
  echo "SEARCH_DOC_COUNT=${SEARCH_DOC_COUNT:-0}"
  echo "SEARCH_GREEN=$([ "$SEARCH_GREEN" = green ] && echo true || echo false)"
} >> "$GOLDEN/metrics.env"

log "golden set built at $GOLDEN"
cat "$GOLDEN/metrics.env"
echo "GOLDEN_BUILD_OK"
```

```bash
chmod +x ~/www/spryker-lab/scripts/snapshot/build-golden.sh
```

> **Phase-1c contract note (defend, don't assume):** the exact DB/search shell used inside `lab exec` (`mysql` client presence, `$SPRYKER_DB_DATABASE`/`$SPRYKER_SEARCH_HOST` names, `LAB_DATA_DIR` volume binding, `--no-seed` flag on `up`) depends on Phase 1c. The script probes with fallbacks and `die`s loudly on a missing dir. When executing (Task 7), if a probe fails, reconcile the variable name against the real Phase-1c `up`/`exec` env contract FIRST — do not paper over a `die` by weakening the assertion.

- [ ] **Step 2: Static-check the script (no Docker)**

Run: `cd ~/www/spryker-lab && bash -n scripts/snapshot/build-golden.sh && command -v shellcheck >/dev/null && shellcheck -S warning scripts/snapshot/build-golden.sh || echo "shellcheck not installed — bash -n passed"`
Expected: `bash -n` OK (syntactically valid); shellcheck warnings addressed if the tool is present.

- [ ] **Step 3: Guard-rail smoke — missing VERSION fails fast**

Run: `cd ~/www/spryker-lab && ( unset VERSION; bash scripts/snapshot/build-golden.sh ) ; echo "exit=$?"`
Expected: fails immediately with `set VERSION` message and non-zero exit (no Docker touched). This proves the required-arg guard without running the pipeline.

- [ ] **Step 4: Commit**

```bash
cd ~/www/spryker-lab
git add scripts/snapshot/build-golden.sh
git commit -q -m "Phase 1d Task 5: build-golden pipeline (real install+publish, quiesce, physical snapshot)"
```

---

### Task 6: `snapshot build` writer — run the pipeline + emit manifest.json

**Files:**
- Create: `~/www/spryker-lab/internal/snapshot/build.go`
- Test: `~/www/spryker-lab/internal/snapshot/build_test.go`
- Modify: `~/www/spryker-lab/cmd/lab/main.go` (replace the Task-1 `snapshot build` stub with real wiring)

**Interfaces:**
- Consumes: `Layout` (Task 1), `Manifest`/`Metrics` (Task 2), `ResolveStoreDigests` (Task 4), the `metrics.env` sidecar the Task-5 script writes.
- Produces:
  - `func ParseMetricsEnv(b []byte) (Metrics, error)` — reads the `KEY=VALUE` sidecar into a `Metrics` (per-store `SIZE_*_BYTES`, timings, doc count, green flag).
  - `func WriteManifest(l Layout, version, engine, suiteSHA string, images map[string]string, m Metrics) error` — validates then writes `manifest.json`.
  - `func DefaultVersion(engine string) string` — `<YYYY-MM-DD>-<engine>`.
  - CLI: `lab snapshot build` now (a) resolves the git SHA of `--suite`, (b) computes a version, (c) runs `scripts/snapshot/build-golden.sh` (inheriting stdout/stderr so the LONG output streams live), (d) resolves image digests from the project `.lab/compose.yml`, (e) parses `metrics.env`, (f) writes `manifest.json`.

- [ ] **Step 1: Write the failing test** — `internal/snapshot/build_test.go`

```go
package snapshot

import (
	"os"
	"strings"
	"testing"
)

func TestParseMetricsEnv(t *testing.T) {
	env := []byte(strings.Join([]string{
		"SIZE_db_BYTES=1600000000",
		"SIZE_session_BYTES=40000000",
		"SIZE_key_value_store_BYTES=90000000",
		"SIZE_os_BYTES=2300000000",
		"INSTALL_PUBLISH_SECONDS=540",
		"SNAPSHOT_SECONDS=12",
		"TOTAL_SIZE_BYTES=4030000000",
		"SEARCH_DOC_COUNT=128540",
		"SEARCH_GREEN=true",
	}, "\n") + "\n")
	m, err := ParseMetricsEnv(env)
	if err != nil {
		t.Fatalf("ParseMetricsEnv: %v", err)
	}
	if m.InstallPublishSeconds != 540 || m.SnapshotSeconds != 12 {
		t.Errorf("timings wrong: %+v", m)
	}
	if m.SizeBytes["db"] != 1_600_000_000 || m.SizeBytes["os"] != 2_300_000_000 {
		t.Errorf("size_bytes wrong: %+v", m.SizeBytes)
	}
	if m.SearchDocCount != 128_540 || !m.SearchGreen {
		t.Errorf("search metrics wrong: %+v", m)
	}
}

func TestWriteManifest_ValidatesDigest(t *testing.T) {
	l := NewLayout(t.TempDir())
	if err := os.MkdirAll(l.SetDir("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Floating tag must be rejected by the validate-on-write.
	badImages := map[string]string{"db": "mariadb:11.8", "session": "x@sha256:a", "key_value_store": "x@sha256:a", "os": "x@sha256:a"}
	if err := WriteManifest(l, "v1", "mariadb", "abc", badImages, Metrics{}); err == nil {
		t.Fatal("expected WriteManifest to reject a non-digest image")
	}
	// Good images write and re-parse.
	d := "@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	good := map[string]string{"db": "mariadb" + d, "session": "v" + d, "key_value_store": "v" + d, "os": "o" + d}
	if err := WriteManifest(l, "v1", "mariadb", "abc", good, Metrics{TotalSizeBytes: 42}); err != nil {
		t.Fatalf("WriteManifest: %v", err)
	}
	b, err := os.ReadFile(l.ManifestPath("v1"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseManifest(b)
	if err != nil || m.Engine != "mariadb" || m.Metrics.TotalSizeBytes != 42 {
		t.Fatalf("re-parsed manifest wrong: %+v err=%v", m, err)
	}
}

func TestDefaultVersion(t *testing.T) {
	v := DefaultVersion("mariadb")
	if !strings.HasSuffix(v, "-mariadb") || len(v) < len("2006-01-02-mariadb") {
		t.Errorf("DefaultVersion = %q", v)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/snapshot/ -run 'ParseMetricsEnv|WriteManifest|DefaultVersion'`
Expected: FAIL — symbols undefined.

- [ ] **Step 3: Write `internal/snapshot/build.go`**

```go
package snapshot

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// ParseMetricsEnv reads the KEY=VALUE sidecar build-golden.sh writes.
func ParseMetricsEnv(b []byte) (Metrics, error) {
	m := Metrics{SizeBytes: map[string]int64{}}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch {
		case strings.HasPrefix(k, "SIZE_") && strings.HasSuffix(k, "_BYTES"):
			store := strings.TrimSuffix(strings.TrimPrefix(k, "SIZE_"), "_BYTES")
			m.SizeBytes[store] = atoi64(v)
		case k == "INSTALL_PUBLISH_SECONDS":
			m.InstallPublishSeconds = int(atoi64(v))
		case k == "SNAPSHOT_SECONDS":
			m.SnapshotSeconds = int(atoi64(v))
		case k == "RESTORE_SECONDS":
			m.RestoreSeconds = int(atoi64(v))
		case k == "TOTAL_SIZE_BYTES":
			m.TotalSizeBytes = atoi64(v)
		case k == "SEARCH_DOC_COUNT":
			m.SearchDocCount = atoi64(v)
		case k == "SEARCH_GREEN":
			m.SearchGreen = v == "true"
		}
	}
	return m, sc.Err()
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

// WriteManifest validates and writes manifest.json into the golden set dir.
func WriteManifest(l Layout, version, engine, suiteSHA string, images map[string]string, m Metrics) error {
	man := Manifest{
		Version:  version,
		Engine:   engine,
		SuiteSHA: suiteSHA,
		BuiltAt:  time.Now().UTC().Format(time.RFC3339),
		Images:   images,
		Metrics:  m,
	}
	if err := man.Validate(); err != nil {
		return err
	}
	b, err := man.Marshal()
	if err != nil {
		return err
	}
	return os.WriteFile(l.ManifestPath(version), b, 0o644)
}

// DefaultVersion is <date>-<engine>, e.g. 2026-07-02-mariadb.
func DefaultVersion(engine string) string {
	return fmt.Sprintf("%s-%s", time.Now().UTC().Format("2006-01-02"), engine)
}
```

- [ ] **Step 4: Run the tests to confirm they pass**

Run: `cd ~/www/spryker-lab && go test ./internal/snapshot/`
Expected: PASS.

- [ ] **Step 5: Wire the CLI — replace the `snapshot build` stub in `cmd/lab/main.go`**

Replace the stub body (the `// Real pipeline wired in Task 5/6.` line + the `fmt.Fprintf(... "would build" ...)` + `return 0`) with:

```go
			engine := os.Getenv("LAB_DB_ENGINE_KEY") // e.g. "mariadb"; default below
			if engine == "" {
				engine = "mariadb"
			}
			v := *version
			if v == "" {
				v = snapshot.DefaultVersion(engine)
			}
			suiteSHA := gitSHA(*suite)
			// Run the LONG pipeline script; stream its output live. This blocks for
			// the full install+publish+snapshot — run lab from the controller
			// foreground, never a 600s-watchdog sub-agent.
			cmd := exec.Command("scripts/snapshot/build-golden.sh")
			cmd.Env = append(os.Environ(),
				"VERSION="+v, "SUITE_DIR="+*suite, "LAB_GOLDEN_ROOT="+defaultGoldenRoot())
			cmd.Stdout, cmd.Stderr = stdout, stderr
			if err := cmd.Run(); err != nil {
				fmt.Fprintf(stderr, "error: golden build failed: %v\n", err)
				return 1
			}
			l := snapshot.NewLayout(defaultGoldenRoot())
			images, err := snapshot.ResolveStoreDigests(".lab/compose.yml", dockerInspect)
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			metricsBytes, err := os.ReadFile(l.SetDir(v) + "/metrics.env")
			if err != nil {
				fmt.Fprintf(stderr, "error: read metrics: %v\n", err)
				return 1
			}
			metrics, err := snapshot.ParseMetricsEnv(metricsBytes)
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			if err := snapshot.WriteManifest(l, v, engine, suiteSHA, images, metrics); err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			fmt.Fprintf(stdout, "golden set %s built: %d bytes, index docs=%d green=%v\n",
				v, metrics.TotalSizeBytes, metrics.SearchDocCount, metrics.SearchGreen)
			return 0
```

Add helpers to `package main`:

```go
func gitSHA(dir string) string {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

func dockerInspect(image string) ([]byte, error) {
	return exec.Command("docker", "image", "inspect", image).Output()
}
```

Add imports `"os/exec"` and `"strings"` to `cmd/lab/main.go` if not present.

- [ ] **Step 6: Build + run the fast suite (Docker NOT invoked here)**

Run: `cd ~/www/spryker-lab && go build ./... && go test ./...`
Expected: build OK; all Go tests PASS. The real pipeline execution is Task 7.

- [ ] **Step 7: Commit**

```bash
cd ~/www/spryker-lab
git add internal/snapshot/build.go internal/snapshot/build_test.go cmd/lab/main.go
git commit -q -m "Phase 1d Task 6: snapshot build writer — run pipeline + emit manifest.json"
```

---

### Task 7: REAL multi-GB golden-set build + measurement (controller, foreground)

> **THE risk-confronting task.** This EXECUTES the real pipeline against the real suite at multi-GB scale and RECORDS the numbers Phase-0 named as the top carried risk (real-data size, build time, OpenSearch cold-recovery). It is a measurement task, not a code task. **Run every command in this task yourself, in the FOREGROUND, from the controller** — launch with `run_in_background: true` on Bash and poll to completion, or run with an explicit long `timeout` (≥ 3600000 ms). **Never hand this to a sub-agent** (its 600s watchdog will kill the install mid-flight and leave a half-published, inconsistent stack that snapshots into a corrupt golden set).

**Files:**
- Create: `~/www/spryker-lab/docs/measurements/phase1d-golden-scale.md` (the recorded result — this is a docs artifact, allowed; it is the deliverable of the measurement, not a code report)

**Scoping of the measurement (what "confront at real scale" means here):**
Build ONE golden set from a real `install + publish` on the default MariaDB/EU dataset, then boot a fresh seeded stack from it, and record five numbers plus one behavioural pass/fail:
1. **`install + publish` wall-clock** (the cost the snapshot amortizes away).
2. **Per-store physical size** (`db`, `session`, `key_value_store`, `os`) and **total** — the multi-GB reality.
3. **Snapshot (CoW-copy) time** on the host — and the **CoW verdict per store** (must be `apfs-clonefile` on macOS; a `NONE-full-copy` here is a red flag on this host).
4. **Seeded-boot time** (`lab up --seed` from Task 8) — the headline "seconds, not minutes" claim.
5. **OpenSearch cold-recovery**: after boot from a physical copy, time-to-green AND doc-count parity vs the pre-snapshot count (recovery must not silently lose the index).
Behavioural gate: a known SKU resolves in the DB AND a real PDP/search returns real catalog data on the seeded boot. These are asserted, not assumed from `exit 0`.

- [ ] **Step 1: Preconditions (verify, don't assume)**

Run (foreground):
```bash
cd ~/www/spryker-lab
go build -o lab ./cmd/lab
docker --version && df -h "$HOME" | tail -1   # confirm Docker up + free disk for a multi-GB golden set
ls "$HOME/www/suite/deploy.dev.yml"           # suite present, read-only source
```
Expected: `lab` builds; Docker responds; **free disk ≥ ~3× the expected golden size** (a full copy fallback would need the full size again). If disk is tight, stop and free space first — a mid-copy ENOSPC corrupts the golden set.

- [ ] **Step 2: Run the real build — FOREGROUND, long timeout**

Run this yourself (controller) with `run_in_background: true` + polling, OR a single foreground Bash call with `timeout: 3600000`:
```bash
cd ~/www/spryker-lab
VERSION="$(date -u +%Y-%m-%d)-mariadb" ./lab snapshot build --suite "$HOME/www/suite"
```
Watch the streamed `== … ==` markers. Expected tail: the `metrics.env` dump then `golden set <v> built: <N> bytes, index docs=<M> green=true`. If it `die`s on a probe (e.g. `no products in DB`, `OpenSearch index empty`), that is a REAL finding — reconcile the Phase-1c env/probe (see Task-5 note) and re-run; do NOT weaken the assertion to force a green.

- [ ] **Step 3: Record the build metrics**

Read `~/.lab/golden/<version>/manifest.json` and `~/.lab/golden/<version>/metrics.env`. Capture into `docs/measurements/phase1d-golden-scale.md`:
- `install_publish_seconds`, `snapshot_seconds`
- per-store `size_bytes` + `total_size_bytes` (the multi-GB number)
- `search_doc_count`, `search_green`
- the per-store CoW verdict from the build log (grep the streamed output for `COW=`).

- [ ] **Step 4: Seeded fresh boot + cold-recovery measurement (needs Task 8)**

> Depends on Task 8's `lab up --seed`. Do Task 8 first, then return here.

Run (foreground, `timeout: 600000`):
```bash
cd ~/www/spryker-lab
t0=$(date +%s)
./lab up --seed --golden "$(date -u +%Y-%m-%d)-mariadb"
# wait for OpenSearch green + DB reachable via the seeded stack (bounded)
for i in $(seq 1 180); do ./lab exec -- sh -lc 'curl -fsS http://$SPRYKER_SEARCH_HOST:9200/_cluster/health | grep -q green' && break; sleep 1; done
t1=$(date +%s); echo "SEEDED_BOOT_TO_GREEN_SECONDS=$((t1-t0))"
# doc-count parity vs the pre-snapshot count in the manifest
SEEDED_DOCS=$(./lab exec -- sh -lc 'curl -fsS http://$SPRYKER_SEARCH_HOST:9200/_count | jq -r .count')
echo "SEEDED_DOC_COUNT=$SEEDED_DOCS"
# behavioural: a known SKU present in the seeded DB
./lab exec -- sh -lc 'echo "select sku from spy_product limit 1;" | mysql -N -B "$SPRYKER_DB_DATABASE"'
```
Expected: `SEEDED_BOOT_TO_GREEN_SECONDS` in the **seconds/low-tens-of-seconds** range (the headline claim), `SEEDED_DOC_COUNT` == the manifest's `search_doc_count` (no index loss across the physical copy), and a real SKU printed. Record all three, plus PASS/FAIL on the parity + SKU behavioural gate.

- [ ] **Step 5: Write the measurement record** — `docs/measurements/phase1d-golden-scale.md`

Fill a table: metric | value | notes. Explicitly state the verdict on the three Phase-0 sub-risks: (a) real-data size is manageable (Y/N + number), (b) build time is acceptable as a rebuild-on-change op (the seconds-vs-minutes payoff = install_publish_seconds saved per boot), (c) OpenSearch cold-recovers with full doc parity (Y/N). If any is a NO, record it as a carried risk with the observed number — an honest negative result is a valid outcome of this task.

- [ ] **Step 6: Commit the measurement (docs only — no code, no golden set in git)**

```bash
cd ~/www/spryker-lab
# Golden sets are large binaries: ensure they are gitignored, never committed.
grep -qxF '/golden/' .gitignore 2>/dev/null || echo '# golden sets + scratch live outside the repo (~/.lab); never commit' >> .gitignore
git add docs/measurements/phase1d-golden-scale.md .gitignore
git commit -q -m "Phase 1d Task 7: real multi-GB golden-set build measurements (size/time/cold-recovery)"
```

---

### Task 8: `lab up --seed` — CoW-clone the golden set into a fresh stack

**Files:**
- Create: `~/www/spryker-lab/scripts/snapshot/seed-restore.sh`
- Create: `~/www/spryker-lab/internal/snapshot/restore.go`
- Test: `~/www/spryker-lab/internal/snapshot/restore_test.go`
- Modify: `~/www/spryker-lab/cmd/lab/main.go` (add `--seed` / `--golden` to the `up` command; assume Phase 1c owns `up` — add the flags + pre-up restore hook)

**Interfaces:**
- Consumes: `Layout`, `Manifest` (`Validate`, digest match), `cow.Clone`, the running compose's data-dir target.
- Produces:
  - `func VerifyGoldenForStack(m *Manifest, runningImages map[string]string) error` — refuses to seed if the golden set's recorded per-store digest ≠ the digest of the image the current stack will run (format-lock guard). This stops a MariaDB-11.8-golden from being restored under a different engine build.
  - `scripts/snapshot/seed-restore.sh`: CoW-clones `<golden>/{db,session,key_value_store,os}` into the target data dirs BEFORE the stack boots; on macOS asserts each verdict `IsTrueCoW`; on Linux/CI it does NOT host-copy — it defers to the baked-image path (prints a clear directive), so CI never false-greens on a full copy.
  - CLI: `lab up --seed [--golden <version>]` clones the golden set (host) then hands off to the Phase-1c up. `--golden` defaults to the newest set under the golden root.

- [ ] **Step 1: Write the failing test** — `internal/snapshot/restore_test.go`

```go
package snapshot

import "testing"

func digestImages(suffix string) map[string]string {
	d := "@sha256:" + suffix
	return map[string]string{"db": "mariadb" + d, "session": "v" + d, "key_value_store": "v" + d, "os": "o" + d}
}

func TestVerifyGoldenForStack(t *testing.T) {
	same := digestImages("1111111111111111111111111111111111111111111111111111111111111111")
	m := &Manifest{Version: "v1", Engine: "mariadb", SuiteSHA: "abc", Images: same}
	if err := VerifyGoldenForStack(m, same); err != nil {
		t.Fatalf("matching digests must verify: %v", err)
	}
	// A different DB engine build (different digest) must be refused — physical
	// dirs are format-locked to the exact engine build.
	drift := digestImages("1111111111111111111111111111111111111111111111111111111111111111")
	drift["db"] = "mariadb@sha256:9999999999999999999999999999999999999999999999999999999999999999"
	if err := VerifyGoldenForStack(m, drift); err == nil {
		t.Fatal("expected refusal when db image digest drifts from the golden set")
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/snapshot/ -run TestVerifyGoldenForStack`
Expected: FAIL — `VerifyGoldenForStack` undefined.

- [ ] **Step 3: Write `internal/snapshot/restore.go`**

```go
package snapshot

import "fmt"

// VerifyGoldenForStack refuses to seed unless every physical store's recorded
// image digest matches the image the current stack will boot. Physical data dirs
// are format-locked to the exact engine build, so a digest drift = incompatible.
func VerifyGoldenForStack(m *Manifest, runningImages map[string]string) error {
	if err := m.Validate(); err != nil {
		return err
	}
	for _, s := range DataStores {
		want := m.Images[s]
		got, ok := runningImages[s]
		if !ok {
			return fmt.Errorf("running stack has no image for store %q", s)
		}
		if want != got {
			return fmt.Errorf("golden set %q store %q was built on %s but the stack runs %s — physical dirs are format-locked; rebuild the golden set", m.Version, s, want, got)
		}
	}
	return nil
}
```

- [ ] **Step 4: Run the test to confirm it passes**

Run: `cd ~/www/spryker-lab && go test ./internal/snapshot/`
Expected: PASS.

- [ ] **Step 5: Write `scripts/snapshot/seed-restore.sh`**

```bash
#!/usr/bin/env bash
# CoW-clone a golden set into the stack's data dirs BEFORE boot. Host (APFS) path
# only — CI restores from a baked image layer (budget-gated full copy), NOT from here.
set -euo pipefail

GOLDEN_DIR="${GOLDEN_DIR:?set GOLDEN_DIR (a versioned golden set)}"
DATA_DIR="${DATA_DIR:?set DATA_DIR (where the stack binds its data volumes)}"
COW="$(cd "$(dirname "$0")" && pwd)/cow-copy.sh"

if [ "$(uname)" != "Darwin" ]; then
  echo "seed-restore.sh: non-macOS host — host reflink is unreliable (ext4 has none)." >&2
  echo "Use the baked golden image-layer restore for CI, not this host clone." >&2
  exit 3
fi

for store in db session key_value_store os; do
  src="$GOLDEN_DIR/$store"
  dst="$DATA_DIR/$store"
  [ -d "$src" ] || { echo "FAIL: golden store missing: $src" >&2; exit 1; }
  rm -rf "$dst"
  verdict=$("$COW" "$src" "$dst")
  echo "  restored $store ($verdict)"
  case "$verdict" in
    COW=apfs-clonefile*|apfs-clonefile*|COW=reflink*|reflink*) : ;;
    *) echo "FAIL: $store restore was a full copy, not CoW ($verdict) — refusing a silent slow restore" >&2; exit 1 ;;
  esac
done
echo "SEED_RESTORE_OK"
```

```bash
chmod +x ~/www/spryker-lab/scripts/snapshot/seed-restore.sh
```

- [ ] **Step 6: Wire `--seed` / `--golden` into the `up` command** — `cmd/lab/main.go`

Assume Phase 1c owns the `case "up":` branch. Add two flags (`--seed` bool, `--golden` string) to its flagset, and BEFORE the Phase-1c up brings the stack, run the restore hook. Sketch (adapt to the real 1c `up` body — do not duplicate 1c's stack-bring-up):

```go
		// inside case "up": after flag parsing, before the Phase-1c stack bring-up
		if *seed {
			l := snapshot.NewLayout(defaultGoldenRoot())
			version := *golden
			if version == "" {
				version = newestGolden(l) // newest subdir under the golden root
			}
			manBytes, err := os.ReadFile(l.ManifestPath(version))
			if err != nil {
				fmt.Fprintf(stderr, "error: no golden set %q: %v\n", version, err)
				return 1
			}
			man, err := snapshot.ParseManifest(manBytes)
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			running, err := snapshot.ResolveStoreDigests(".lab/compose.yml", dockerInspect)
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			if err := snapshot.VerifyGoldenForStack(man, running); err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			cmd := exec.Command("scripts/snapshot/seed-restore.sh")
			cmd.Env = append(os.Environ(),
				"GOLDEN_DIR="+l.SetDir(version),
				"DATA_DIR="+labDataDir()) // the dir Phase-1c up binds data volumes to
			cmd.Stdout, cmd.Stderr = stdout, stderr
			if err := cmd.Run(); err != nil {
				fmt.Fprintf(stderr, "error: seed restore failed: %v\n", err)
				return 1
			}
		}
```

Add helpers `newestGolden(l Layout) string` (lexical max of subdirs — the `YYYY-MM-DD-engine` naming sorts correctly) and `labDataDir()` (reads `LAB_DATA_DIR` env, default `$HOME/.lab/data/<project>`). If Phase 1c already defines a data-dir resolver, reuse it instead of adding a second one (avoid drift).

- [ ] **Step 7: Build + fast suite (no Docker)**

Run: `cd ~/www/spryker-lab && go build ./... && go test ./... && bash -n scripts/snapshot/seed-restore.sh`
Expected: build OK; all Go tests PASS; seed-restore.sh syntactically valid.

- [ ] **Step 8: Behavioural verification** — this is exercised in Task 7 Step 4 (seeded boot returns real catalog + full index in seconds). No separate Docker run here; the restore's real proof is the Task-7 measurement.

- [ ] **Step 9: Commit**

```bash
cd ~/www/spryker-lab
git add internal/snapshot/restore.go internal/snapshot/restore_test.go scripts/snapshot/seed-restore.sh cmd/lab/main.go
git commit -q -m "Phase 1d Task 8: lab up --seed CoW-clone restore + format-lock guard"
```

---

### Task 9: CI baked-layer golden restore (ext4 has no reflink; honest full copy, budget-gated)

> The CI counterpart to Task 8. `ubuntu-latest` is ext4 → host `cp --reflink` is a silent full copy → the host CoW path (Task 8) MUST NOT be used in CI. Instead, bake the golden set into an OCI image layer and **copy it out** on the runner. **Be honest about the mechanism (amendment 1): this is a full multi-GB copy, not CoW** — acceptable because it is a local, sequential copy from an already-pulled layer (tens of seconds vs the ~5-min `build-db`), and *gated* by `LAB_RESTORE_BUDGET_SECONDS`. We deliberately do not run datastores directly off the layer: overlayfs copy-up is file-granular, so MariaDB's first write to a multi-GB ibd file would copy the whole file up. This task authors the bake + CI-restore scripts and a workflow; the Docker-heavy execution is controller/foreground.

**Files:**
- Create: `~/www/spryker-lab/scripts/snapshot/bake-golden-image.sh`
- Create: `~/www/spryker-lab/scripts/snapshot/ci-restore.sh`
- Create: `~/www/spryker-lab/.github/workflows/golden-smoke.yml`

**Interfaces:**
- `bake-golden-image.sh`: `GOLDEN_DIR` + `IMAGE_REF` → builds an image that `COPY`s the four physical dirs to `/golden/{db,session,key_value_store,os}` and pushes to GHCR (needs `GITHUB_TOKEN` + `packages:write` — matches the proven docker-sdk reuse-image path).
- `ci-restore.sh`: `IMAGE_REF` + `DATA_DIR` → pulls the baked image, `docker create`s it, `docker cp`s `/golden/*` into the runner's data dirs — an explicit full copy, **timed**: writes `RESTORE_SECONDS` into `$DATA_DIR/restore-metrics.env` and **fails if it exceeds `LAB_RESTORE_BUDGET_SECONDS` (default 120)**. Then the CI `lab up --profile ci` binds those dirs. Prints `CI_RESTORE_OK <seconds>s`. Never calls `cow-copy.sh` (its `NONE-full-copy` verdict is expected here; the budget gate is the honest control instead).

- [ ] **Step 1: Write `scripts/snapshot/bake-golden-image.sh`**

```bash
#!/usr/bin/env bash
# Bake a host-built golden set into an OCI image layer for the CI restore copy.
# LONG on multi-GB data — run foreground from the controller.
set -euo pipefail
GOLDEN_DIR="${GOLDEN_DIR:?set GOLDEN_DIR}"
IMAGE_REF="${IMAGE_REF:?set IMAGE_REF (e.g. ghcr.io/<org>/lab-golden:<version>-mariadb)}"

for s in db session key_value_store os; do
  [ -d "$GOLDEN_DIR/$s" ] || { echo "FAIL: missing $GOLDEN_DIR/$s" >&2; exit 1; }
done
[ -f "$GOLDEN_DIR/manifest.json" ] || { echo "FAIL: missing $GOLDEN_DIR/manifest.json" >&2; exit 1; }

build="$(mktemp -d)"
trap 'rm -rf "$build"' EXIT
# All COPY sources resolve against the build context ($GOLDEN_DIR); the manifest
# rides along so CI can format-lock-verify BEFORE restore.
cat > "$build/Dockerfile" <<'EOF'
FROM scratch
COPY db              /golden/db
COPY session         /golden/session
COPY key_value_store /golden/key_value_store
COPY os              /golden/os
COPY manifest.json   /golden/manifest.json
EOF

docker build -t "$IMAGE_REF" -f "$build/Dockerfile" "$GOLDEN_DIR"
docker push "$IMAGE_REF"
echo "BAKE_OK $IMAGE_REF"
```

- [ ] **Step 2: Write `scripts/snapshot/ci-restore.sh`**

```bash
#!/usr/bin/env bash
# CI golden restore from a baked image layer. HONESTY NOTE (amendment 1): this is
# a full copy out of a local layer — not CoW (ext4 has no reflink, and running
# datastores directly off the layer risks file-granular overlayfs copy-up on
# multi-GB ibd files). The control is the time budget, not a CoW claim.
set -euo pipefail
IMAGE_REF="${IMAGE_REF:?set IMAGE_REF}"
DATA_DIR="${DATA_DIR:?set DATA_DIR}"
LAB_RESTORE_BUDGET_SECONDS="${LAB_RESTORE_BUDGET_SECONDS:-120}"

if [ "$(uname)" = "Linux" ]; then
  sudo -n sysctl -w vm.max_map_count=262144 || echo "WARN: could not raise vm.max_map_count" >&2
fi

docker pull "$IMAGE_REF"
cid="$(docker create "$IMAGE_REF")"
trap 'docker rm -f "$cid" >/dev/null 2>&1 || true' EXIT
mkdir -p "$DATA_DIR"
t0=$(date +%s)
for s in db session key_value_store os; do
  rm -rf "${DATA_DIR:?}/$s"
  docker cp "$cid:/golden/$s" "$DATA_DIR/$s"
  [ -d "$DATA_DIR/$s" ] || { echo "FAIL: restore missing $s" >&2; exit 1; }
done
docker cp "$cid:/golden/manifest.json" "$DATA_DIR/manifest.json"
t1=$(date +%s)
RESTORE_SECONDS=$((t1 - t0))
echo "RESTORE_SECONDS=$RESTORE_SECONDS" > "$DATA_DIR/restore-metrics.env"
if [ "$RESTORE_SECONDS" -gt "$LAB_RESTORE_BUDGET_SECONDS" ]; then
  echo "FAIL: restore took ${RESTORE_SECONDS}s > budget ${LAB_RESTORE_BUDGET_SECONDS}s" >&2
  exit 1
fi
echo "CI_RESTORE_OK ${RESTORE_SECONDS}s"
```

```bash
chmod +x ~/www/spryker-lab/scripts/snapshot/bake-golden-image.sh ~/www/spryker-lab/scripts/snapshot/ci-restore.sh
```

- [ ] **Step 3: Write the CI smoke workflow** — `.github/workflows/golden-smoke.yml`

```yaml
name: golden-smoke
on:
  workflow_dispatch:
    inputs:
      image_ref:
        description: "GHCR ref of a pre-baked golden image"
        required: true
jobs:
  seed-and-assert:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      packages: read
    steps:
      - uses: actions/checkout@v4
      - name: Log in to GHCR
        run: echo "${{ secrets.GITHUB_TOKEN }}" | docker login ghcr.io -u "${{ github.actor }}" --password-stdin
      - name: Restore golden set from baked layer (honest full copy, budget-gated)
        run: DATA_DIR="$RUNNER_TEMP/labdata" IMAGE_REF="${{ inputs.image_ref }}" bash scripts/snapshot/ci-restore.sh
      - name: Format-lock verify BEFORE boot (amendment 2 — same guard as the host path)
        run: |
          go build -o lab ./cmd/lab
          ./lab snapshot verify --manifest "$RUNNER_TEMP/labdata/manifest.json" --compose .lab/compose.yml
      - name: Boot seeded stack (ci profile) and assert real data + full index
        run: |
          # Phase-1c ci profile binds DATA_DIR; --seed skipped (already restored).
          LAB_DATA_DIR="$RUNNER_TEMP/labdata" ./lab up --profile ci --no-seed
          for i in $(seq 1 180); do ./lab exec -- sh -lc 'curl -fsS http://$SPRYKER_SEARCH_HOST:9200/_cluster/health | grep -q green' && break; sleep 1; done
          # Page index specifically (amendment 5) — a global _count can green on a leftover index.
          DOCS=$(./lab exec -- sh -lc 'curl -fsS "http://$SPRYKER_SEARCH_HOST:9200/*page*/_count" | jq -r .count')
          echo "CI seeded page_doc_count=$DOCS"
          test "$DOCS" -gt 0
          docker compose -p lab exec -T database mariadb -N -B -uspryker -p"$SPRYKER_DB_PASSWORD" "$SPRYKER_DB_DATABASE" \
            -e "select count(*) from spy_product" | grep -vqx 0
```

- [ ] **Step 4: Static-validate scripts + workflow (no Docker, no push)**

Run:
```bash
cd ~/www/spryker-lab
bash -n scripts/snapshot/bake-golden-image.sh
bash -n scripts/snapshot/ci-restore.sh
python3 -c 'import sys,yaml; yaml.safe_load(open(".github/workflows/golden-smoke.yml"))' && echo "WORKFLOW_YAML_OK"
```
Expected: both `bash -n` OK; `WORKFLOW_YAML_OK`. (Actual bake+push+CI-run is a controller/foreground op gated on Task 7's golden set existing and GHCR creds; do NOT push here.)

- [ ] **Step 5: Commit**

```bash
cd ~/www/spryker-lab
git add scripts/snapshot/bake-golden-image.sh scripts/snapshot/ci-restore.sh .github/workflows/golden-smoke.yml
git commit -q -m "Phase 1d Task 9: CI baked-layer golden restore (budget-gated full copy, not ext4 reflink)"
```

---

### Task 10: `snapshot list` + refresh-cadence docs

**Files:**
- Modify: `~/www/spryker-lab/cmd/lab/main.go` (make `snapshot list` show real golden sets + metrics)
- Create: `~/www/spryker-lab/internal/snapshot/list.go`
- Test: `~/www/spryker-lab/internal/snapshot/list_test.go`
- Create: `~/www/spryker-lab/docs/golden-set-lifecycle.md` (storage/distribution + refresh cadence)

**Interfaces:**
- `func ListGolden(l Layout) ([]Manifest, error)` — reads every `<root>/*/manifest.json`, returns parsed manifests sorted by version (newest last). Skips dirs without a valid manifest.

- [ ] **Step 1: Write the failing test** — `internal/snapshot/list_test.go`

```go
package snapshot

import (
	"os"
	"testing"
)

func TestListGolden(t *testing.T) {
	l := NewLayout(t.TempDir())
	d := "@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	imgs := map[string]string{"db": "m" + d, "session": "v" + d, "key_value_store": "v" + d, "os": "o" + d}
	for _, v := range []string{"2026-06-01-mariadb", "2026-07-02-mariadb"} {
		if err := os.MkdirAll(l.SetDir(v), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := WriteManifest(l, v, "mariadb", "sha", imgs, Metrics{TotalSizeBytes: 1}); err != nil {
			t.Fatal(err)
		}
	}
	// a junk dir with no manifest must be skipped, not error
	if err := os.MkdirAll(l.SetDir("junk"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := ListGolden(l)
	if err != nil {
		t.Fatalf("ListGolden: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 valid golden sets, got %d", len(got))
	}
	if got[len(got)-1].Version != "2026-07-02-mariadb" {
		t.Errorf("expected newest last, got %q", got[len(got)-1].Version)
	}
}
```

- [ ] **Step 2: Run the test to confirm it fails**

Run: `cd ~/www/spryker-lab && go test ./internal/snapshot/ -run TestListGolden`
Expected: FAIL — `ListGolden` undefined.

- [ ] **Step 3: Write `internal/snapshot/list.go`**

```go
package snapshot

import (
	"os"
	"path/filepath"
	"sort"
)

// ListGolden returns every valid golden set under the root, sorted by version
// (newest last). Dirs without a parseable manifest are skipped.
func ListGolden(l Layout) ([]Manifest, error) {
	entries, err := os.ReadDir(l.Root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Manifest
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(l.Root, e.Name(), "manifest.json"))
		if err != nil {
			continue
		}
		m, err := ParseManifest(b)
		if err != nil {
			continue
		}
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}
```

- [ ] **Step 4: Wire `snapshot list` to print real sets** — replace the Task-1 list stub body in `cmd/lab/main.go`:

```go
		case "list":
			l := snapshot.NewLayout(defaultGoldenRoot())
			sets, err := snapshot.ListGolden(l)
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			if len(sets) == 0 {
				fmt.Fprintf(stdout, "no golden sets under %s\n", l.Root)
				return 0
			}
			for _, m := range sets {
				fmt.Fprintf(stdout, "%s  engine=%s  suite=%s  %d bytes  docs=%d  built=%s\n",
					m.Version, m.Engine, m.SuiteSHA, m.Metrics.TotalSizeBytes, m.Metrics.SearchDocCount, m.BuiltAt)
			}
			return 0
```

- [ ] **Step 5: Write `docs/golden-set-lifecycle.md`**

Document, in prose (this is the design deliverable for storage/distribution + refresh cadence the task requires):
- **Storage/distribution.** Local golden sets live under `$HOME/.lab/golden/<version>/` (host CoW clone source), gitignored, never committed (multi-GB). For CI + sharing, the same set is baked into a GHCR OCI image `ghcr.io/<org>/lab-golden:<version>` (Task 9) and restored via a budget-gated full copy out of the pulled layer (amendment 1). Rationale for OCI-over-artifact: content-addressed layer dedup across versions, `docker pull` resume/caching on runners, and it reuses the proven pull-and-run image-reuse path — vs a GH artifact which is a flat re-download every run with a size cap.
- **Refresh cadence.** Rebuild a golden set when EITHER (a) the DB schema changes broadly (many Propel migrations / new modules) OR (b) demo/fixture data changes OR (c) a **pinned datastore image digest** bumps (format-lock — any engine bump invalidates EVERY existing golden set). Version tag encodes date + engine; a schema/demo change mid-day gets a new date-suffixed or `-r2` tag. The rebuild IS the full `lab snapshot build` (Task 5–7) — a first-class documented op, not an afterthought. **But a rebuild is the refresh path, not the answer to a one-migration branch:** day-to-day drift is handled by "base + delta" — `lab up --seed` warns on pending migrations (manifest suite-SHA vs worktree HEAD) and `lab up --seed --migrate` applies them on top of the restored base (amendment 3).
- **Retention.** `lab snapshot prune --keep <n>` (default 2) removes older sets under `$HOME/.lab/golden` — multi-GB date-named sets accumulate fast (amendment 13). Selection for `--seed` without `--golden` is **engine-aware** (amendment 11).
- **Format-lock invalidation.** Because a physical dir is tied to the exact engine build, the manifest's per-store digest is the compatibility key; `lab up --seed` refuses a mismatched set (Task 8 `VerifyGoldenForStack`). Bumping `mariadb`/`opensearch`/`valkey` digests is therefore a golden-set-rebuild trigger, called out so it is never a silent surprise.
- **Matrix.** One golden set per DB×DMS variant (per design.md CI section); the version tag carries the engine so `mariadb` and `postgres` sets coexist under the root.

- [ ] **Step 6: Build + full suite + list smoke**

Run:
```bash
cd ~/www/spryker-lab && go build ./... && go test ./...
go run ./cmd/lab snapshot list   # against an empty root prints the "no golden sets" line, exit 0
```
Expected: build OK; all tests PASS; `snapshot list` prints either real sets (if Task 7 ran) or the empty-root line.

- [ ] **Step 7: Commit**

```bash
cd ~/www/spryker-lab
git add internal/snapshot/list.go internal/snapshot/list_test.go cmd/lab/main.go docs/golden-set-lifecycle.md
git commit -q -m "Phase 1d Task 10: snapshot list + golden-set lifecycle/refresh-cadence docs"
```

---

## Self-Review

**Spec / decision coverage (1d scope):**
- Golden set = OUTPUT of a REAL `install + publish` (never a logical dump); belt-and-braces publish→drain→sync so the OpenSearch index is COMPLETE, asserted by non-empty doc count before snapshot → Task 5. ✓ (Directly honours the CC-39495 / partial-index constraints from design.md.)
- Snapshot the four physical dirs — MariaDB + **two** Valkey (`session`, `key_value_store`) + OpenSearch — quiesced via a generous `lab down --timeout 120` → Tasks 1 (`DataStores` = 4), 5. ✓
- CoW: APFS `cp -c` on macOS via the PROVEN `cow-copy.sh`; the `IsTrueCoW` gate + `seed-restore.sh` verdict check stop a silent full-copy false-green; **CI uses a baked OCI layer (honest budget-gated full copy), never host reflink** → Tasks 3, 8, 9. ✓
- Pin datastore images by digest; manifest records `image@sha256:…`; restore refuses a digest-drifted golden set (format-lock) → Tasks 2 (`Validate`), 4 (digest resolve), 8 (`VerifyGoldenForStack`). ✓
- **Top carried risk CONFRONTED, not deferred** — Task 7 executes the real multi-GB build and RECORDS install+publish time, per-store + total size, snapshot time, seeded-boot-to-green, and OpenSearch cold-recovery doc-parity, with an explicit Y/N verdict on each of the three Phase-0 sub-risks. ✓
- Storage/distribution (local dir vs GHCR OCI layer) + refresh cadence (schema/demo/digest triggers; per DB×DMS matrix) designed → Tasks 9, 10 (`golden-set-lifecycle.md`). ✓
- `lab up --seed` CoW-clones the golden set → boots seeded in seconds → Task 8, measured in Task 7 Step 4. ✓

**Execution-safety coverage:** Every LONG Docker op (real install+publish, multi-GB snapshot, bake+push, CI restore) is flagged controller-only/foreground with bounded outer timeouts and `run_in_background`+poll guidance (plan header + Task 5/7/9 banners). The fast Go unit loop (Tasks 1–4, 6, 8, 10) has zero Docker and runs inline. Measurement/verification steps assert REAL data (SKU row, `spy_product` count) + COMPLETE index (`_count` > 0, doc-parity vs manifest, cluster green), never bare `exit 0`. ✓

**Placeholder scan:** No TBD/TODO. Every Go step has complete code; every script is complete and `bash -n`-checkable. The only "assume Phase 1c/1b provides X" points (the `up`/`exec` env-var names, `LAB_DATA_DIR` binding, `--no-seed`/`--profile ci` flags) are explicitly flagged as contracts to reconcile against the real 1c at execution time — with loud `die`/probe fallbacks — rather than silently assumed.

**Type/name consistency:** `Layout`+`DataStores` (Task 1) used by Tasks 2/4/6/8/10. `Manifest`/`Metrics`/`Validate`/`ParseManifest`/`Marshal` (Task 2) used by 6/8/10. `Verdict`/`IsTrueCoW`/`Clone` (Task 3) used by 8 (and mirrored in `seed-restore.sh`). `StoreServiceImages`/`ResolveDigest`/`ResolveStoreDigests` (Task 4) used by 6/8. `ParseMetricsEnv`/`WriteManifest`/`DefaultVersion` (Task 6) consume the `metrics.env` that `build-golden.sh` (Task 5) writes — key names (`SIZE_<store>_BYTES`, `INSTALL_PUBLISH_SECONDS`, `SNAPSHOT_SECONDS`, `TOTAL_SIZE_BYTES`, `SEARCH_DOC_COUNT`, `SEARCH_GREEN`) match on both sides. `VerifyGoldenForStack` (Task 8) reuses `DataStores` + `Manifest.Images`. Store keys `db/session/key_value_store/os` are identical across `DataStores`, `composeServiceForStore`, `metrics.env`, `build-golden.sh`, `seed-restore.sh`, `bake-golden-image.sh`, `ci-restore.sh`. The `cmd/lab` helpers (`defaultGoldenRoot`, `defaultSuiteDir`, `dockerInspect`, `gitSHA`, `newestGolden`, `labDataDir`) are defined once and reused; `labDataDir`/`newestGolden` are flagged to reuse Phase-1c equivalents if they exist. ✓
