package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"

	"spryker-lab/internal/deploy"
	"spryker-lab/internal/exec"
	"spryker-lab/internal/generate"
	"spryker-lab/internal/snapshot"
	"spryker-lab/internal/stack"
)

// seedRestorer runs the CoW-clone restore of one golden set into a stack's
// data dirs. Parallel to runCmd/runCmdOutput/runExecPlan (main.go): the
// default implementation execs scriptPath (resolved by resolveScriptPath,
// below) with GOLDEN_DIR/DATA_DIR in its environment — the only place that
// actually touches the filesystem for a restore — so `lab up --seed` is
// exercised in tests without ever cloning real data. runCmd itself is
// argv-only (no env passthrough), which is why this needs its own seam
// rather than reusing it.
type seedRestorer func(scriptPath, goldenDir, dataDir string, stdout, stderr io.Writer) error

var runSeedRestore seedRestorer = func(scriptPath, goldenDir, dataDir string, stdout, stderr io.Writer) error {
	cmd := osexec.Command(scriptPath)
	cmd.Env = append(os.Environ(), "GOLDEN_DIR="+goldenDir, "DATA_DIR="+dataDir)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	return cmd.Run()
}

// resolveScriptPath finds a scripts/snapshot/<name> pipeline script
// (seed-restore.sh, build-golden.sh) without assuming the caller's cwd is
// the spryker-lab repo root: LAB_SCRIPTS_DIR (an explicit override, joined
// with name) is tried first, then the documented cwd-relative
// scripts/snapshot/<name> — the "run lab from the repo root" case every
// other Lab command already assumes. Resolving this up front, before
// seedStack's restore (which rm -rf's the stack's data dirs) or
// runSnapshotBuild's pipeline run, turns a missing script into one clear,
// named error instead of a cryptic "exec: no such file or directory" (or, in
// seedStack's case, one surfacing only after the format-lock check already
// passed).
func resolveScriptPath(name string) (string, error) {
	if dir := os.Getenv("LAB_SCRIPTS_DIR"); dir != "" {
		p := filepath.Join(dir, name)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	cwdRel := filepath.Join("scripts", "snapshot", name)
	if _, err := os.Stat(cwdRel); err == nil {
		return cwdRel, nil
	}
	return "", fmt.Errorf("could not find %s: set LAB_SCRIPTS_DIR to its containing directory, or run lab from the spryker-lab repo root so ./%s resolves", name, cwdRel)
}

// goldenEngine is the DB engine key golden sets are built/selected for:
// LAB_DB_ENGINE_KEY, default "mariadb" — the same default `snapshot build`
// (runSnapshotBuild in main.go) uses, so a plain `lab up --seed` (no
// --golden) picks a set built for the engine the stack actually runs.
func goldenEngine() string {
	e := os.Getenv("LAB_DB_ENGINE_KEY")
	if e == "" {
		e = "mariadb"
	}
	return e
}

// seedStack resolves the requested (or, if version is "", the newest
// engine-matching) golden set, verifies its format-lock against the images
// the generated compose.yml at composePath will run (generate.Generate has
// already emitted it by the time `up` calls this — see the addendum's
// ordering note in cmd/lab/main.go's `case "up"`), and CoW-clones it into
// dataDir via runSeedRestore. Returns the parsed manifest on success so the
// caller's post-boot migration check can compare the golden set's suite_sha
// against the current suite checkout.
//
// project is the compose project `up` derived for this worktree (cmd/lab's
// stack.ProjectName(wd)) — needed here (review finding) so seedStack can
// refuse to seed a stack that's already running: seed-restore.sh rm -rf's
// the stack's bind-mounted data dirs wholesale, and a running container
// would keep serving the now-deleted inodes rather than erroring, silent
// corruption instead of a loud failure. That check, and resolving the
// restore script itself, both run AFTER the format-lock verify but BEFORE
// runSeedRestore is ever called — no restore is attempted unless both pass.
func seedStack(goldenRoot, version, project, composePath, dataDir string, stdout, stderr io.Writer) (*snapshot.Manifest, error) {
	l := snapshot.NewLayout(goldenRoot)
	if version == "" {
		v, err := snapshot.NewestGolden(l, goldenEngine())
		if err != nil {
			return nil, err
		}
		version = v
	}
	manBytes, err := os.ReadFile(l.ManifestPath(version))
	if err != nil {
		return nil, fmt.Errorf("no golden set %q: %w", version, err)
	}
	man, err := snapshot.ParseManifest(manBytes)
	if err != nil {
		return nil, err
	}
	running, err := snapshot.ResolveStoreDigests(composePath, dockerInspect)
	if err != nil {
		return nil, err
	}
	if err := snapshot.VerifyGoldenForStack(man, running, generate.SuiteMountPath); err != nil {
		return nil, err
	}

	// Running-stack guard: the same `docker compose ps -q` check `lab down`
	// itself would answer truthfully with, dispatched through the existing
	// runCmdOutput seam (main.go) so this is exercised without a real Docker
	// daemon. Non-empty output means at least one container for this
	// project is up.
	psOut, err := runCmdOutput("docker", stack.PsQArgs(project, filepath.Dir(composePath))...)
	if err != nil {
		return nil, fmt.Errorf("check running stack: %w", err)
	}
	if len(bytes.TrimSpace(psOut)) > 0 {
		return nil, fmt.Errorf("refusing to seed while the stack is running (project %s); run lab down first", project)
	}

	scriptPath, err := resolveScriptPath("seed-restore.sh")
	if err != nil {
		return nil, err
	}

	if err := runSeedRestore(scriptPath, l.SetDir(version), dataDir, stdout, stderr); err != nil {
		return nil, fmt.Errorf("seed restore: %w", err)
	}
	return man, nil
}

// checkMigrations runs propel:migration:check in the cli service (Phase 1d
// Task 8b) after a seeded `up` has brought the stack up. A golden set is a
// physical snapshot from whenever it was built — the suite checkout serving
// it may have since gained migrations the golden data doesn't reflect — so
// this is the guard against silently serving a schema-stale stack.
//
// Without --migrate, pending migrations are a WARNING only (never fail
// `up`): the warning names both the golden set's suite_sha and the current
// suite checkout's HEAD (gitSHA) so the operator can judge the drift. With
// --migrate, propel:migrate runs instead and ITS failure does fail `up`.
//
// runExecPlan returns the child's exit code, not an error (see its seam doc
// in main.go), so both commands here are dispatched exactly the way
// runBrokerInit's queue:setup call is.
func checkMigrations(man *snapshot.Manifest, migrate bool, cfg *deploy.Config, project, out, suiteDir string, stdin io.Reader, stdout, stderr io.Writer) int {
	checkOpts := exec.Resolve(exec.Options{Project: project, OutDir: out, Bin: "console", Args: []string{"propel:migration:check"}}, cfg)
	if code := runExecPlan(stdin, stdout, stderr, exec.Plan(checkOpts), false); code == 0 {
		return 0
	} else if !migrate {
		fmt.Fprintf(stderr, "warning: pending migrations detected (propel:migration:check exited %d); golden set %q was built at suite %s, current suite checkout is at %s — run `lab up --seed --golden %s --migrate` or apply migrations manually\n",
			code, man.Version, man.SuiteSHA, gitSHA(suiteDir), man.Version)
		return 0
	}

	migrateOpts := exec.Resolve(exec.Options{Project: project, OutDir: out, Bin: "console", Args: []string{"propel:migrate"}}, cfg)
	if code := runExecPlan(stdin, stdout, stderr, exec.Plan(migrateOpts), false); code != 0 {
		fmt.Fprintf(stderr, "error: propel:migrate exited %d\n", code)
		return 1
	}
	fmt.Fprintln(stdout, "lab up: pending migrations applied (propel:migrate)")
	return 0
}

// runSnapshotVerify is `lab snapshot verify`: the CI-facing sibling of the
// `up --seed` format-lock check (amendment 2) — Task 9's CI workflow calls
// this after restoring a golden set's manifest from the baked image layer,
// BEFORE booting the stack, so a digest-drifted baked layer is caught before
// any container starts. Usage errors (missing required flags, unparseable
// flags) exit 2; a read/parse/verify failure exits 1; success prints
// "format-lock OK: <version>" and exits 0.
func runSnapshotVerify(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("snapshot verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifestPath := fs.String("manifest", "", "path to the golden set's manifest.json (required)")
	composePath := fs.String("compose", "", "path to the compose.yml to verify against (required)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *manifestPath == "" || *composePath == "" {
		fmt.Fprintln(stderr, "error: --manifest and --compose are required")
		return 2
	}
	manBytes, err := os.ReadFile(*manifestPath)
	if err != nil {
		fmt.Fprintf(stderr, "error: read manifest: %v\n", err)
		return 1
	}
	man, err := snapshot.ParseManifest(manBytes)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	running, err := snapshot.ResolveStoreDigests(*composePath, dockerInspect)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if err := snapshot.VerifyGoldenForStack(man, running, generate.SuiteMountPath); err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "format-lock OK: %s\n", man.Version)
	return 0
}
