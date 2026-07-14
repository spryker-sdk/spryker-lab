package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"spryker-lab/internal/exec"
	"spryker-lab/internal/generate"
	"spryker-lab/internal/snapshot"
)

// identityDockerInspect is a dockerInspect stub that reports the queried
// image ref back as its own sole RepoDigest — exactly what a real `docker
// image inspect <repo>@sha256:...` returns for an already digest-pinned ref
// (the shape generate.Generate emits into compose.yml). It lets tests avoid
// hand-computing the TestMain ResolveImageDigest stub's sha256 output: build
// the golden manifest FROM the real generated compose.yml's images, then this
// stub round-trips them back unchanged, so `ResolveStoreDigests` returns
// exactly what's in the manifest for a "matching" test and something else for
// a "drifted" one.
func identityDockerInspect(image string) ([]byte, error) {
	return []byte(`[{"RepoDigests":["` + image + `"]}]`), nil
}

// writeGoldenSet generates a real compose.yml for fixtureDeploy into its own
// scratch --out dir (reusing the `generate` command so the images are exactly
// what `up` itself would produce), reads its four datastore images via
// snapshot.StoreServiceImages, and writes a matching manifest.json under
// goldenRoot/version — a golden set whose format-lock matches what `up`
// --seed would compute for the SAME fixtureDeploy.
func writeGoldenSet(t *testing.T, goldenRoot, version, engine string) {
	t.Helper()
	genOut := t.TempDir()
	var out, errBuf bytes.Buffer
	if code := run([]string{"generate", "--deploy", fixtureDeploy, "--out", genOut}, &out, &errBuf); code != 0 {
		t.Fatalf("generate fixture compose.yml: exit %d (stderr=%q)", code, errBuf.String())
	}
	images, err := snapshot.StoreServiceImages(filepath.Join(genOut, "compose.yml"))
	if err != nil {
		t.Fatalf("StoreServiceImages: %v", err)
	}
	l := snapshot.NewLayout(goldenRoot)
	if err := os.MkdirAll(l.SetDir(version), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := snapshot.WriteManifest(l, version, engine, "goldensha", generate.SuiteMountPath, images, snapshot.Metrics{}); err != nil {
		t.Fatalf("WriteManifest: %v", err)
	}
	// The golden set's physical store dirs: seed-restore.sh (stubbed out via
	// runSeedRestore in these tests) is what would normally populate the
	// stack's data dirs from these, but seedStack itself never reads inside
	// them — only the manifest and the digests matter here.
	for _, store := range snapshot.DataStores {
		if err := os.MkdirAll(filepath.Join(l.SetDir(version), store), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// stubSeedRestore returns a seedRestorer recorder that appends the
// (goldenDir, dataDir) pair passed to every call and always succeeds.
// scriptPath is ignored — these tests only care about the golden/data dirs
// runSeedRestore was called with.
func stubSeedRestore(calls *[][2]string) seedRestorer {
	return func(scriptPath, goldenDir, dataDir string, stdout, stderr io.Writer) error {
		*calls = append(*calls, [2]string{goldenDir, dataDir})
		return nil
	}
}

// stubNotRunning is a runCmdOutput stub reporting `docker compose ps -q` as
// empty (no containers up) — the "safe to seed" case every seedStack test
// not specifically exercising the running-stack guard wires in.
func stubNotRunning() execOutputer {
	return func(name string, args ...string) ([]byte, error) {
		return nil, nil
	}
}

// execPlanRunnerByArgv returns an execPlanRunner recorder that appends every
// plan's argv and reports whatever exit code codeFor decides based on that
// argv — used by the migration-check tests to give propel:migration:check
// and propel:migrate independently controllable outcomes within one `up`
// invocation.
func execPlanRunnerByArgv(calls *[][]string, codeFor func(argv []string) int) execPlanRunner {
	return func(stdin io.Reader, stdout, stderr io.Writer, p exec.ExecPlan, interactive bool) int {
		argv := append([]string{}, p.Argv...)
		*calls = append(*calls, argv)
		return codeFor(argv)
	}
}

func TestRun_Up_MigrateWithoutSeed_Fails(t *testing.T) {
	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--migrate"}, &out, &errBuf)
	if code != 2 {
		t.Fatalf("expected exit 2, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "--migrate") || !strings.Contains(errBuf.String(), "--seed") {
		t.Errorf("expected an error naming both --migrate and --seed, got %q", errBuf.String())
	}
}

// TestRun_UpSeed_VerifiesAndRestoresBeforeStackUp proves the ordering and
// wiring for the happy path: the golden set's format-lock verifies against
// the freshly generated compose.yml, runSeedRestore is invoked with the
// resolved golden set's dir and the stack's data dir BEFORE any docker
// invocation, and (since propel:migration:check reports clean) `up`
// completes successfully with the normal stack bring-up untouched.
//
// The runCmd and runSeedRestore stubs both append tagged entries to ONE
// shared ordering log — independent per-seam recorders could only prove call
// COUNTS, so a regression that moved the seed hook after the stack bring-up
// would still pass. The single log makes "seed-restore strictly precedes the
// first docker command" directly assertable.
func TestRun_UpSeed_VerifiesAndRestoresBeforeStackUp(t *testing.T) {
	prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput := runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput
	t.Cleanup(func() {
		runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput = prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput
	})
	dockerInspect = identityDockerInspect
	runCmdOutput = stubNotRunning()

	goldenRoot := t.TempDir()
	writeGoldenSet(t, goldenRoot, "2026-07-01-mariadb", "mariadb")
	t.Setenv("LAB_GOLDEN_ROOT", goldenRoot)

	var order []string
	var seedCalls [][2]string
	runCmd = func(name string, args ...string) error {
		tag := name
		if len(args) > 0 {
			tag += " " + args[0]
		}
		order = append(order, tag)
		return nil
	}
	runSeedRestore = func(scriptPath, goldenDir, dataDir string, stdout, stderr io.Writer) error {
		order = append(order, "seed-restore")
		seedCalls = append(seedCalls, [2]string{goldenDir, dataDir})
		return nil
	}
	var planCalls [][]string
	runExecPlan = execPlanRunnerByArgv(&planCalls, func(argv []string) int { return 0 })

	dataDir := t.TempDir()
	t.Setenv("LAB_DATA_DIR", dataDir)

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--seed", "--golden", "2026-07-01-mariadb", "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}

	if len(seedCalls) != 1 {
		t.Fatalf("expected exactly 1 seed-restore call, got %d: %v", len(seedCalls), seedCalls)
	}
	l := snapshot.NewLayout(goldenRoot)
	if seedCalls[0][0] != l.SetDir("2026-07-01-mariadb") {
		t.Errorf("seed-restore goldenDir = %q, want %q", seedCalls[0][0], l.SetDir("2026-07-01-mariadb"))
	}
	if seedCalls[0][1] != dataDir {
		t.Errorf("seed-restore dataDir = %q, want %q", seedCalls[0][1], dataDir)
	}

	// One shared log: the seed restore must be the FIRST entry, strictly
	// before every docker invocation (network create, then the front-proxy
	// and worktree-stack compose ups) — restoring into live data dirs after
	// boot would corrupt the running sidecars.
	want := []string{"seed-restore", "docker network", "docker compose", "docker compose"}
	if len(order) != len(want) {
		t.Fatalf("ordering log = %v, want %d entries %v", order, len(want), want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("ordering log = %v, want %v (first mismatch at index %d)", order, want, i)
		}
	}

	// propel:migration:check runs (and reports clean), so exactly 1 exec plan.
	if len(planCalls) != 1 {
		t.Fatalf("expected exactly 1 exec plan (propel:migration:check), got %d: %v", len(planCalls), planCalls)
	}
	if got := strings.Join(planCalls[0], " "); !strings.Contains(got, "propel:migration:check") {
		t.Errorf("plan = %q, want propel:migration:check", got)
	}
}

// TestRun_UpSeed_RestoreFails_StopsBeforeStackUp proves a mid-restore failure
// is a hard `up` failure that never brings the stack up: when runSeedRestore
// errors (the real script does so on a missing golden store dir or a
// full-copy verdict it refuses), `up --seed` must exit non-zero with ZERO
// docker invocations and no migration check — a half-restored data dir under
// a booted stack would be silent corruption.
func TestRun_UpSeed_RestoreFails_StopsBeforeStackUp(t *testing.T) {
	prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput := runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput
	t.Cleanup(func() {
		runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput = prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput
	})
	dockerInspect = identityDockerInspect
	runCmdOutput = stubNotRunning()

	goldenRoot := t.TempDir()
	writeGoldenSet(t, goldenRoot, "2026-07-01-mariadb", "mariadb")
	t.Setenv("LAB_GOLDEN_ROOT", goldenRoot)

	var cmdCalls [][]string
	runCmd = fakeRunCmd(&cmdCalls, "")
	var planCalls [][]string
	runExecPlan = execPlanRunnerByArgv(&planCalls, func(argv []string) int { return 0 })
	runSeedRestore = func(scriptPath, goldenDir, dataDir string, stdout, stderr io.Writer) error {
		return fmt.Errorf("simulated restore failure (full copy refused)")
	}
	t.Setenv("LAB_DATA_DIR", t.TempDir())

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--seed", "--golden", "2026-07-01-mariadb", "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code != 1 {
		t.Fatalf("expected exit 1 when the seed restore fails, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "seed restore") {
		t.Errorf("expected a seed-restore error, got %q", errBuf.String())
	}
	if len(cmdCalls) != 0 {
		t.Errorf("expected ZERO docker invocations after a failed restore, got %d: %v", len(cmdCalls), cmdCalls)
	}
	if len(planCalls) != 0 {
		t.Errorf("expected no exec plans (no migration check on a failed up), got %v", planCalls)
	}
}

// TestRun_UpSeed_DefaultGolden_PicksNewestMatchingEngine proves that omitting
// --golden selects the newest golden set whose manifest Engine matches the
// running DB engine (LAB_DB_ENGINE_KEY, default mariadb) rather than an
// unrelated postgres set dated later.
func TestRun_UpSeed_DefaultGolden_PicksNewestMatchingEngine(t *testing.T) {
	prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput := runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput
	t.Cleanup(func() {
		runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput = prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput
	})
	dockerInspect = identityDockerInspect
	runCmdOutput = stubNotRunning()

	goldenRoot := t.TempDir()
	writeGoldenSet(t, goldenRoot, "2026-07-01-mariadb", "mariadb")
	writeGoldenSet(t, goldenRoot, "2026-07-05-mariadb", "mariadb")
	t.Setenv("LAB_GOLDEN_ROOT", goldenRoot)

	runCmd = fakeRunCmd(new([][]string), "")
	runExecPlan = execPlanRunnerByArgv(new([][]string), func(argv []string) int { return 0 })
	var seedCalls [][2]string
	runSeedRestore = stubSeedRestore(&seedCalls)
	t.Setenv("LAB_DATA_DIR", t.TempDir())

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--seed", "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	l := snapshot.NewLayout(goldenRoot)
	if len(seedCalls) != 1 || seedCalls[0][0] != l.SetDir("2026-07-05-mariadb") {
		t.Fatalf("expected seed-restore against the newest mariadb set, got %v", seedCalls)
	}
}

// TestRun_UpSeed_FormatLockMismatch_Fails proves the format-lock guard: when
// the golden set's recorded db-store digest doesn't match what the generated
// compose.yml will run, `up --seed` refuses BEFORE ever invoking
// runSeedRestore or any docker command — a MariaDB golden set built on a
// different engine build must never be cloned under a mismatched engine.
func TestRun_UpSeed_FormatLockMismatch_Fails(t *testing.T) {
	prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput := runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput
	t.Cleanup(func() {
		runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput = prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput
	})
	// Every inspected image reports back a digest that can never match the
	// manifest's recorded (real, generate-time-pinned) image string.
	dockerInspect = func(image string) ([]byte, error) {
		return []byte(`[{"RepoDigests":["drifted@sha256:9999999999999999999999999999999999999999999999999999999999999999"]}]`), nil
	}
	runCmdOutput = stubNotRunning()

	goldenRoot := t.TempDir()
	writeGoldenSet(t, goldenRoot, "2026-07-01-mariadb", "mariadb")
	t.Setenv("LAB_GOLDEN_ROOT", goldenRoot)

	var cmdCalls [][]string
	runCmd = fakeRunCmd(&cmdCalls, "")
	var seedCalls [][2]string
	runSeedRestore = stubSeedRestore(&seedCalls)
	t.Setenv("LAB_DATA_DIR", t.TempDir())

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--seed", "--golden", "2026-07-01-mariadb", "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit on format-lock mismatch")
	}
	if !strings.Contains(errBuf.String(), "format-locked") {
		t.Errorf("expected a format-lock error, got %q", errBuf.String())
	}
	if len(seedCalls) != 0 {
		t.Errorf("expected runSeedRestore never called, got %v", seedCalls)
	}
	if len(cmdCalls) != 0 {
		t.Errorf("expected no docker invocations before the format-lock check fails, got %v", cmdCalls)
	}
}

// TestRun_UpSeed_PendingMigrations_WarnsOnly proves the warn-only contract:
// a nonzero propel:migration:check must never fail `up` when --migrate is
// not given, and must warn with both the golden set's suite_sha and a named
// remedy.
func TestRun_UpSeed_PendingMigrations_WarnsOnly(t *testing.T) {
	prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput := runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput
	t.Cleanup(func() {
		runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput = prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput
	})
	dockerInspect = identityDockerInspect
	runCmdOutput = stubNotRunning()

	goldenRoot := t.TempDir()
	writeGoldenSet(t, goldenRoot, "2026-07-01-mariadb", "mariadb")
	t.Setenv("LAB_GOLDEN_ROOT", goldenRoot)

	runCmd = fakeRunCmd(new([][]string), "")
	var planCalls [][]string
	runExecPlan = execPlanRunnerByArgv(&planCalls, func(argv []string) int { return 1 })
	runSeedRestore = stubSeedRestore(new([][2]string))
	t.Setenv("LAB_DATA_DIR", t.TempDir())

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--seed", "--golden", "2026-07-01-mariadb", "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0 (warn-only), got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "warning") || !strings.Contains(errBuf.String(), "goldensha") {
		t.Errorf("expected a warning naming the golden set's suite_sha, got %q", errBuf.String())
	}
	if len(planCalls) != 1 {
		t.Fatalf("expected exactly 1 exec plan (propel:migration:check only, no propel:migrate), got %d: %v", len(planCalls), planCalls)
	}
}

// TestRun_UpSeed_Migrate_AppliesMigrations proves --migrate runs
// propel:migrate (instead of only warning) when propel:migration:check
// reports pending migrations, and succeeds when propel:migrate does.
func TestRun_UpSeed_Migrate_AppliesMigrations(t *testing.T) {
	prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput := runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput
	t.Cleanup(func() {
		runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput = prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput
	})
	dockerInspect = identityDockerInspect
	runCmdOutput = stubNotRunning()

	goldenRoot := t.TempDir()
	writeGoldenSet(t, goldenRoot, "2026-07-01-mariadb", "mariadb")
	t.Setenv("LAB_GOLDEN_ROOT", goldenRoot)

	runCmd = fakeRunCmd(new([][]string), "")
	var planCalls [][]string
	runExecPlan = execPlanRunnerByArgv(&planCalls, func(argv []string) int {
		if strings.Contains(strings.Join(argv, " "), "propel:migration:check") {
			return 1
		}
		return 0
	})
	runSeedRestore = stubSeedRestore(new([][2]string))
	t.Setenv("LAB_DATA_DIR", t.TempDir())

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--seed", "--golden", "2026-07-01-mariadb", "--migrate", "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(planCalls) != 2 {
		t.Fatalf("expected 2 exec plans (check, then migrate), got %d: %v", len(planCalls), planCalls)
	}
	if !strings.Contains(strings.Join(planCalls[1], " "), "propel:migrate") {
		t.Errorf("second plan = %v, want propel:migrate", planCalls[1])
	}
	if !strings.Contains(out.String(), "migrations applied") {
		t.Errorf("expected a migrations-applied message, got %q", out.String())
	}
}

// TestRun_UpSeed_Migrate_ApplyFails proves a failing propel:migrate (under
// --migrate) IS an `up` failure, unlike the warn-only path.
func TestRun_UpSeed_Migrate_ApplyFails(t *testing.T) {
	prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput := runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput
	t.Cleanup(func() {
		runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput = prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput
	})
	dockerInspect = identityDockerInspect
	runCmdOutput = stubNotRunning()

	goldenRoot := t.TempDir()
	writeGoldenSet(t, goldenRoot, "2026-07-01-mariadb", "mariadb")
	t.Setenv("LAB_GOLDEN_ROOT", goldenRoot)

	runCmd = fakeRunCmd(new([][]string), "")
	runExecPlan = execPlanRunnerByArgv(new([][]string), func(argv []string) int { return 1 })
	runSeedRestore = stubSeedRestore(new([][2]string))
	t.Setenv("LAB_DATA_DIR", t.TempDir())

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--seed", "--golden", "2026-07-01-mariadb", "--migrate", "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit when propel:migrate fails")
	}
	if !strings.Contains(errBuf.String(), "propel:migrate") {
		t.Errorf("expected a propel:migrate failure message, got %q", errBuf.String())
	}
}

// TestRun_UpSeed_RunningStack_Refuses proves the running-stack guard (review
// finding): seed-restore.sh rm -rf's the stack's bind-mounted data dirs
// wholesale, so seeding into an already-running stack would delete files out
// from under live containers — they'd keep serving the now-deleted inodes
// rather than erroring, silent corruption rather than a loud failure. When
// `docker compose ps -q` for the target project/compose file reports any
// container IDs, `up --seed` must refuse before ever calling runSeedRestore
// or bringing anything up.
func TestRun_UpSeed_RunningStack_Refuses(t *testing.T) {
	prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput := runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput
	t.Cleanup(func() {
		runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput = prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput
	})
	dockerInspect = identityDockerInspect

	goldenRoot := t.TempDir()
	writeGoldenSet(t, goldenRoot, "2026-07-01-mariadb", "mariadb")
	t.Setenv("LAB_GOLDEN_ROOT", goldenRoot)

	var cmdCalls [][]string
	runCmd = fakeRunCmd(&cmdCalls, "")
	var planCalls [][]string
	runExecPlan = execPlanRunnerByArgv(&planCalls, func(argv []string) int { return 0 })
	var seedCalls [][2]string
	runSeedRestore = stubSeedRestore(&seedCalls)
	var outputCalls [][]string
	runCmdOutput = fakeRunCmdOutput(&outputCalls, []byte("abc123def456\n"), "")
	t.Setenv("LAB_DATA_DIR", t.TempDir())

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--seed", "--golden", "2026-07-01-mariadb", "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code != 1 {
		t.Fatalf("expected exit 1 when the stack is already running, got %d (stdout=%q stderr=%q)", code, out.String(), errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "refusing to seed") || !strings.Contains(errBuf.String(), "running") {
		t.Errorf("expected a running-stack refusal message, got %q", errBuf.String())
	}
	if len(seedCalls) != 0 {
		t.Errorf("expected ZERO seed-restore calls when the stack is running, got %v", seedCalls)
	}
	if len(cmdCalls) != 0 {
		t.Errorf("expected ZERO docker invocations when refusing to seed a running stack, got %v", cmdCalls)
	}
	if len(planCalls) != 0 {
		t.Errorf("expected no exec plans (no migration check on a refused seed), got %v", planCalls)
	}
}

// TestRun_UpSeed_NotRunning_Proceeds proves the inverse of the guard above:
// empty `docker compose ps -q` output (nothing up for this project) must
// never block seeding — the existing seed/restore behavior is unaffected.
func TestRun_UpSeed_NotRunning_Proceeds(t *testing.T) {
	prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput := runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput
	t.Cleanup(func() {
		runCmd, runExecPlan, runSeedRestore, dockerInspect, runCmdOutput = prevRunCmd, prevExecPlan, prevSeedRestore, prevInspect, prevOutput
	})
	dockerInspect = identityDockerInspect

	goldenRoot := t.TempDir()
	writeGoldenSet(t, goldenRoot, "2026-07-01-mariadb", "mariadb")
	t.Setenv("LAB_GOLDEN_ROOT", goldenRoot)

	runCmd = fakeRunCmd(new([][]string), "")
	runExecPlan = execPlanRunnerByArgv(new([][]string), func(argv []string) int { return 0 })
	var seedCalls [][2]string
	runSeedRestore = stubSeedRestore(&seedCalls)
	// Blank-line stdout (a real `docker compose ps -q` with trailing newline
	// but no IDs) must still count as "not running".
	runCmdOutput = fakeRunCmdOutput(new([][]string), []byte("\n"), "")
	t.Setenv("LAB_DATA_DIR", t.TempDir())

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--seed", "--golden", "2026-07-01-mariadb", "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(seedCalls) != 1 {
		t.Errorf("expected exactly 1 seed-restore call when the stack isn't running, got %v", seedCalls)
	}
}

// TestResolveScriptPath_EnvOverride proves LAB_SCRIPTS_DIR is tried first
// and wins even when a same-named script also exists cwd-relatively.
func TestResolveScriptPath_EnvOverride(t *testing.T) {
	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "seed-restore.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LAB_SCRIPTS_DIR", dir)

	got, err := resolveScriptPath("seed-restore.sh")
	if err != nil {
		t.Fatalf("resolveScriptPath: %v", err)
	}
	if got != scriptPath {
		t.Errorf("resolveScriptPath = %q, want %q", got, scriptPath)
	}
}

// TestResolveScriptPath_CwdRelative proves the documented "run lab from the
// repo root" fallback: no LAB_SCRIPTS_DIR override present (or it doesn't
// have the script), but ./scripts/snapshot/<name> exists relative to the
// process cwd.
func TestResolveScriptPath_CwdRelative(t *testing.T) {
	t.Setenv("LAB_SCRIPTS_DIR", "")
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "scripts", "snapshot"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "scripts", "snapshot", "build-golden.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	prevWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWd) })

	got, err := resolveScriptPath("build-golden.sh")
	if err != nil {
		t.Fatalf("resolveScriptPath: %v", err)
	}
	want := filepath.Join("scripts", "snapshot", "build-golden.sh")
	if got != want {
		t.Errorf("resolveScriptPath = %q, want %q", got, want)
	}
}

// TestResolveScriptPath_NeitherFound_NamesBothOptions proves the error names
// both remedies (LAB_SCRIPTS_DIR and the cwd-relative repo-root path) rather
// than a bare "not found" or a cryptic exec ENOENT.
func TestResolveScriptPath_NeitherFound_NamesBothOptions(t *testing.T) {
	t.Setenv("LAB_SCRIPTS_DIR", "")
	root := t.TempDir()
	prevWd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prevWd) })

	_, err = resolveScriptPath("seed-restore.sh")
	if err == nil {
		t.Fatal("expected an error when the script exists nowhere")
	}
	if !strings.Contains(err.Error(), "LAB_SCRIPTS_DIR") || !strings.Contains(err.Error(), filepath.Join("scripts", "snapshot", "seed-restore.sh")) {
		t.Errorf("expected the error to name both LAB_SCRIPTS_DIR and the cwd-relative path, got %q", err.Error())
	}
}

// TestRun_SnapshotVerify_OK proves the happy path of the CI-facing `lab
// snapshot verify` subcommand: matching digests print "format-lock OK" and
// exit 0.
func TestRun_SnapshotVerify_OK(t *testing.T) {
	prevInspect := dockerInspect
	t.Cleanup(func() { dockerInspect = prevInspect })
	dockerInspect = identityDockerInspect

	goldenRoot := t.TempDir()
	writeGoldenSet(t, goldenRoot, "2026-07-01-mariadb", "mariadb")
	l := snapshot.NewLayout(goldenRoot)

	// A second, independent compose.yml generation stands in for "the
	// compose.yml CI restored/generated for the boot it's about to do" —
	// same fixture deploy, so the same images.
	composeOut := t.TempDir()
	var genOut, genErr bytes.Buffer
	if code := run([]string{"generate", "--deploy", fixtureDeploy, "--out", composeOut}, &genOut, &genErr); code != 0 {
		t.Fatalf("generate: exit %d (stderr=%q)", code, genErr.String())
	}

	var out, errBuf bytes.Buffer
	code := run([]string{"snapshot", "verify", "--manifest", l.ManifestPath("2026-07-01-mariadb"), "--compose", filepath.Join(composeOut, "compose.yml")}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "format-lock OK: 2026-07-01-mariadb") {
		t.Errorf("expected a format-lock OK message, got %q", out.String())
	}
}

// TestRun_SnapshotVerify_DigestMismatch_Fails proves the failure path: a
// drifted digest exits 1 and prints the verify error (not a usage error).
func TestRun_SnapshotVerify_DigestMismatch_Fails(t *testing.T) {
	prevInspect := dockerInspect
	t.Cleanup(func() { dockerInspect = prevInspect })
	dockerInspect = func(image string) ([]byte, error) {
		return []byte(`[{"RepoDigests":["drifted@sha256:9999999999999999999999999999999999999999999999999999999999999999"]}]`), nil
	}

	goldenRoot := t.TempDir()
	writeGoldenSet(t, goldenRoot, "2026-07-01-mariadb", "mariadb")
	l := snapshot.NewLayout(goldenRoot)

	composeOut := t.TempDir()
	var genOut, genErr bytes.Buffer
	if code := run([]string{"generate", "--deploy", fixtureDeploy, "--out", composeOut}, &genOut, &genErr); code != 0 {
		t.Fatalf("generate: exit %d (stderr=%q)", code, genErr.String())
	}

	var out, errBuf bytes.Buffer
	code := run([]string{"snapshot", "verify", "--manifest", l.ManifestPath("2026-07-01-mariadb"), "--compose", filepath.Join(composeOut, "compose.yml")}, &out, &errBuf)
	if code != 1 {
		t.Fatalf("expected exit 1, got %d (stdout=%q stderr=%q)", code, out.String(), errBuf.String())
	}
	if !strings.Contains(errBuf.String(), "format-locked") {
		t.Errorf("expected a format-lock error, got %q", errBuf.String())
	}
}

// TestRun_SnapshotVerify_MissingFlags_Fails proves --manifest/--compose are
// required (usage error, exit 2) — distinct from a verify failure (exit 1).
func TestRun_SnapshotVerify_MissingFlags_Fails(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"snapshot", "verify"}, &out, &errBuf)
	if code != 2 {
		t.Fatalf("expected exit 2, got %d (stderr=%q)", code, errBuf.String())
	}
}
