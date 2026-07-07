package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	osexec "os/exec"

	"spryker-lab/internal/deploy"
	"spryker-lab/internal/exec"
	"spryker-lab/internal/snapshot"
)

// seedRestorer runs the CoW-clone restore of one golden set into a stack's
// data dirs. Parallel to runCmd/runCmdOutput/runExecPlan (main.go): the
// default implementation execs scripts/snapshot/seed-restore.sh with
// GOLDEN_DIR/DATA_DIR in its environment — the only place that actually
// touches the filesystem for a restore — so `lab up --seed` is exercised in
// tests without ever cloning real data. runCmd itself is argv-only (no env
// passthrough), which is why this needs its own seam rather than reusing it.
type seedRestorer func(goldenDir, dataDir string, stdout, stderr io.Writer) error

var runSeedRestore seedRestorer = func(goldenDir, dataDir string, stdout, stderr io.Writer) error {
	cmd := osexec.Command("scripts/snapshot/seed-restore.sh")
	cmd.Env = append(os.Environ(), "GOLDEN_DIR="+goldenDir, "DATA_DIR="+dataDir)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	return cmd.Run()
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
func seedStack(goldenRoot, version, composePath, dataDir string, stdout, stderr io.Writer) (*snapshot.Manifest, error) {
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
	if err := snapshot.VerifyGoldenForStack(man, running); err != nil {
		return nil, err
	}
	if err := runSeedRestore(l.SetDir(version), dataDir, stdout, stderr); err != nil {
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
	if err := snapshot.VerifyGoldenForStack(man, running); err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "format-lock OK: %s\n", man.Version)
	return 0
}
