package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"

	"spryker-lab/internal/deploy"
	"spryker-lab/internal/exec"
	"spryker-lab/internal/generate"
	"spryker-lab/internal/snapshot"
	"spryker-lab/internal/stack"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// execer runs an external command and reports only whether it succeeded.
// Every docker/docker-compose invocation in this file goes through the
// package-level runCmd variable (never exec.Command directly) so tests can
// swap in a recorder and assert exact argv sequences without a real Docker
// daemon; runCmd's default implementation is the only place that actually
// shells out.
type execer func(name string, args ...string) error

var runCmd execer = func(name string, args ...string) error {
	cmd := osexec.Command(name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// execOutputer runs an external command and returns its captured stdout
// (stderr still goes to the terminal). It is the stdout-capturing sibling of
// execer: every other command in this file only cares about success/failure,
// but `trust` needs to pull the CA cert's PEM bytes out of a running
// container, so this is a separate seam rather than a breaking change to
// execer/runCmd — existing callers and their fakes are untouched. Like
// runCmd, the package-level runCmdOutput variable is what tests swap out;
// its default implementation is the only place that actually shells out.
type execOutputer func(name string, args ...string) ([]byte, error)

var runCmdOutput execOutputer = func(name string, args ...string) ([]byte, error) {
	cmd := osexec.Command(name, args...)
	cmd.Stderr = os.Stderr
	return cmd.Output()
}

// execPlanRunner runs one exec.ExecPlan (a fully-built `docker compose exec`
// invocation for the cli service) and returns the child's exit code. It is
// the exec-family's own injectable seam, parallel to runCmd/runCmdOutput
// above: the default implementation delegates to exec.Runner, which is the
// only place that actually shells out to Docker for exec/console/cli/testing
// and their post-codegen freshness follow-ups. Tests swap this var to record
// the exact plans dispatched (including whether the freshness fan-out fired)
// without ever touching Docker.
type execPlanRunner func(stdin io.Reader, stdout, stderr io.Writer, p exec.ExecPlan, interactive bool) int

var runExecPlan execPlanRunner = func(stdin io.Reader, stdout, stderr io.Writer, p exec.ExecPlan, interactive bool) int {
	return exec.NewRunner(stdin, stdout, stderr).Run(p, interactive)
}

// dataVolumesEnabled reports whether LAB_DATA_VOLUMES asks `up`/`generate` to
// back the four data-dir sidecars onto fast native Docker volumes instead of
// host bind mounts. Set only by `lab snapshot build` (build-golden.sh): a
// golden BUILD's install/publish then writes at VM-native speed instead of
// paying macOS virtiofs's per-fsync cost on the host bind; the build exports
// those volumes back onto the host golden store after quiesce. Any non-empty
// value other than "0"/"false" enables it.
func dataVolumesEnabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("LAB_DATA_VOLUMES")))
	return v != "" && v != "0" && v != "false"
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: lab <generate|up|down|logs|ps|restart|stop|pull|trust|exec|console|cli|testing|jobs|assets|snapshot> [--deploy <deploy.dev.yml>] [--out <dir>]")
		return 2
	}
	switch args[0] {
	case "generate":
		fs := flag.NewFlagSet("generate", flag.ContinueOnError)
		fs.SetOutput(stderr)
		deployPath := fs.String("deploy", "", "path to deploy.dev.yml (default: $SUITE_DIR/deploy.dev.yml)")
		out := fs.String("out", ".lab", "output directory")
		xdebug := fs.Bool("x", false, "enable web Xdebug in the app container (equivalent to LAB_XDEBUG=on)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *deployPath == "" {
			*deployPath = defaultDeployPath()
		}
		if *xdebug {
			os.Setenv("LAB_XDEBUG", "on")
		}
		cfg, err := deploy.Parse(*deployPath)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		dataDir, err := labDataDir()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := generate.Generate(cfg, *out, dataDir, dataVolumesEnabled()); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "generated compose.yml, env/app.env, env/spryker.env, Caddyfile, caddy/*.Caddyfile in %s\n", *out)
		return 0
	case "up":
		fs := flag.NewFlagSet("up", flag.ContinueOnError)
		fs.SetOutput(stderr)
		deployPath := fs.String("deploy", "", "path to deploy.dev.yml (default: $SUITE_DIR/deploy.dev.yml)")
		out := fs.String("out", ".lab", "output directory")
		noBrokerInit := fs.Bool("no-broker-init", false, "skip broker vhost/user/permissions provisioning and queue:setup")
		noAssets := fs.Bool("no-assets", false, "skip the first-boot frontend assets build check/trigger")
		seed := fs.Bool("seed", false, "CoW-clone a golden data set into the stack's data dirs before boot (Phase 1d)")
		golden := fs.String("golden", "", "golden-set version to seed (default: newest set matching the running DB engine)")
		migrate := fs.Bool("migrate", false, "apply pending migrations after a seeded boot instead of only warning (requires --seed)")
		xdebug := fs.Bool("x", false, "enable web Xdebug in the app container (equivalent to LAB_XDEBUG=on)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *migrate && !*seed {
			fmt.Fprintln(stderr, "error: --migrate requires --seed")
			return 2
		}
		if *deployPath == "" {
			*deployPath = defaultDeployPath()
		}
		if *xdebug {
			os.Setenv("LAB_XDEBUG", "on")
		}
		cfg, err := deploy.Parse(*deployPath)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		// The app image must exist in the local daemon BEFORE Generate() runs
		// (its digest pinning inspects every emitted image). A fresh machine
		// pulls the published multi-arch image (~280 MB, a couple of minutes)
		// instead of paying the ~20-min local extension-compile build.
		if err := ensureAppImage(stdout); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		dataDir, err := labDataDir()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		useDataVolumes := dataVolumesEnabled()
		if err := generate.Generate(cfg, *out, dataDir, useDataVolumes); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		// MariaDB/OpenSearch initialize an empty dir fine, but the dir
		// itself must already exist or compose up errors on the bind mount
		// (Task 0 / Phase 1d snapshot contract — see DataDirStoreKeys).
		// Skipped in build-data-volume mode: the data dirs are Docker volumes
		// then, not host binds, so there is no host dir to pre-create.
		if !useDataVolumes {
			for _, key := range generate.DataDirStoreKeys {
				if err := os.MkdirAll(filepath.Join(dataDir, key), 0o755); err != nil {
					fmt.Fprintf(stderr, "error: create data dir %s: %v\n", key, err)
					return 1
				}
			}
		}
		// project is resolved here (rather than after seeding, as before)
		// because seedStack's running-stack guard (review finding) needs it to
		// check `docker compose -p <project> ps -q` before restoring —
		// seed-restore.sh rm -rf's the stack's bind-mounted data dirs
		// wholesale, and a running container would keep serving the
		// now-deleted inodes rather than erroring.
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		project := stack.ProjectName(wd)
		// Golden-set seeding (Phase 1d Task 8): CoW-clone a golden data set
		// into the just-created data dirs BEFORE the stack boots, so the
		// sidecars start from real, warm data instead of an empty install.
		// generate.Generate has already emitted <out>/compose.yml above with
		// digest-pinned images, which is exactly the format-lock comparison
		// input seedStack needs — the stack itself is not up yet, so this
		// must read the image refs off disk rather than inspecting running
		// containers. goldenManifest stays nil when --seed is not given,
		// gating the post-boot migration check below.
		var goldenManifest *snapshot.Manifest
		if *seed {
			man, err := seedStack(defaultGoldenRoot(), *golden, project, filepath.Join(*out, "compose.yml"), dataDir, stdout, stderr)
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			goldenManifest = man
		}
		// Idempotent by design (amendment 2): a "network already exists"
		// failure from a concurrent or prior `lab up` is expected, so its
		// error is deliberately swallowed rather than propagated.
		// Deliberately ignore ALL network-create failures, not just
		// "already exists": the execer carries no structured error reason
		// to tell them apart. A genuinely broken network state surfaces one
		// step later when compose up cannot resolve the external lab-shared
		// network — docker's own stderr (visible to the user) then names
		// the real cause.
		_ = runCmd("docker", stack.NetworkCreateArgs()...)
		if err := runCmd("docker", stack.FrontProxyUpArgs(filepath.Join(*out, "Caddyfile"))...); err != nil {
			fmt.Fprintf(stderr, "error: front-proxy up: %v\n", err)
			return 1
		}
		if err := runCmd("docker", stack.UpArgs(project, *out)...); err != nil {
			fmt.Fprintf(stderr, "error: stack up: %v\n", err)
			return 1
		}
		// Broker vhost/user/permissions + queue:setup (Phase 1f Task 1): a
		// stack without them is not usable, so any failure here is a hard
		// error for `up` — --no-broker-init is the only opt-out (e.g. a
		// worktree targeting an already-provisioned shared broker).
		if !*noBrokerInit {
			if err := runBrokerInit(cfg, project, *out, os.Stdin, stdout, stderr); err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
		}
		// Post-boot migration staleness check (Phase 1d Task 8b): only when
		// the stack was seeded from a golden set, since a from-scratch
		// install already runs the suite's own current schema. The golden
		// data's schema may be older than the suite checkout serving it —
		// checkMigrations warns (or, with --migrate, applies) accordingly.
		if goldenManifest != nil {
			if code := checkMigrations(goldenManifest, *migrate, cfg, project, *out, filepath.Dir(*deployPath), os.Stdin, stdout, stderr); code != 0 {
				return code
			}
		}
		// First-boot frontend assets build (Task 4): a stack whose suite
		// checkout has never run the frontend build has no Yves/Zed/MP
		// CSS/JS to serve, so this checks the same marker the build leaves
		// behind (public/Yves/assets non-empty) and — unless --no-assets —
		// runs the one-shot builder before declaring `up` done. A worktree
		// seeded via the APFS clonefile path (design) clones node_modules +
		// built assets along with the code, so the marker is already present
		// and this is a silent no-op there; only a from-scratch checkout
		// pays the one-time build cost.
		if !*noAssets {
			if !assetsBuilt(suiteDirForMount(*out)) {
				fmt.Fprintln(stderr, "*** no built frontend assets found (public/Yves/assets is empty) — running the one-shot assets build now; this can take a few minutes ***")
				if err := runAssetsBuild(project, *out); err != nil {
					fmt.Fprintf(stderr, "error: %v\n", err)
					return 1
				}
			}
		}
		fmt.Fprintf(stdout, "lab up: project %s, endpoints:\n", project)
		for _, ep := range cfg.Endpoints() {
			fmt.Fprintf(stdout, "  https://%s/\n", ep.Host)
		}
		return 0
	case "down":
		fs := flag.NewFlagSet("down", flag.ContinueOnError)
		fs.SetOutput(stderr)
		out := fs.String("out", ".lab", "output directory")
		proxy := fs.Bool("proxy", false, "also stop the shared front-proxy")
		// Default 10 matches docker compose's own default shutdown grace
		// period. Golden-snapshot builds (Phase 1d) override this generously
		// (e.g. 120) so a multi-GB OpenSearch index can flush its translog
		// before SIGKILL — the toy spike used 60s, real data needs more.
		timeout := fs.Int("timeout", 10, "seconds to wait before force-killing containers (docker compose down -t)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := runCmd("docker", stack.DownArgs(stack.ProjectName(wd), *out, *timeout)...); err != nil {
			fmt.Fprintf(stderr, "error: stack down: %v\n", err)
			return 1
		}
		if *proxy {
			if err := runCmd("docker", stack.FrontProxyDownArgs(filepath.Join(*out, "Caddyfile"))...); err != nil {
				fmt.Fprintf(stderr, "error: front-proxy down: %v\n", err)
				return 1
			}
			fmt.Fprintln(stdout, "lab down: stack and shared front-proxy stopped")
			return 0
		}
		fmt.Fprintln(stdout, "lab down: stack stopped (shared front-proxy left running)")
		return 0
	case "logs":
		// DockerSDK-parity daily verb: tail the worktree stack's container
		// logs. Operates on the already-generated compose.yml (no --deploy).
		fs := flag.NewFlagSet("logs", flag.ContinueOnError)
		fs.SetOutput(stderr)
		out := fs.String("out", ".lab", "output directory")
		follow := fs.Bool("f", false, "follow log output (docker compose logs -f)")
		tail := fs.Int("tail", 0, "trailing lines to show per container (0 = all)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := runCmd("docker", stack.LogsArgs(stack.ProjectName(wd), *out, *follow, *tail, fs.Args())...); err != nil {
			fmt.Fprintf(stderr, "error: logs: %v\n", err)
			return 1
		}
		return 0
	case "ps":
		fs := flag.NewFlagSet("ps", flag.ContinueOnError)
		fs.SetOutput(stderr)
		out := fs.String("out", ".lab", "output directory")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := runCmd("docker", stack.PsArgs(stack.ProjectName(wd), *out)...); err != nil {
			fmt.Fprintf(stderr, "error: ps: %v\n", err)
			return 1
		}
		return 0
	case "restart":
		fs := flag.NewFlagSet("restart", flag.ContinueOnError)
		fs.SetOutput(stderr)
		out := fs.String("out", ".lab", "output directory")
		timeout := fs.Int("timeout", 10, "seconds to wait before force-killing (docker compose restart -t)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := runCmd("docker", stack.RestartArgs(stack.ProjectName(wd), *out, *timeout, fs.Args())...); err != nil {
			fmt.Fprintf(stderr, "error: restart: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "lab restart: stack restarted")
		return 0
	case "stop":
		// Stop but KEEP containers (unlike `down`, which removes them), so a
		// later `lab up`/`lab restart` resumes the same containers.
		fs := flag.NewFlagSet("stop", flag.ContinueOnError)
		fs.SetOutput(stderr)
		out := fs.String("out", ".lab", "output directory")
		timeout := fs.Int("timeout", 10, "seconds to wait before force-killing (docker compose stop -t)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := runCmd("docker", stack.StopArgs(stack.ProjectName(wd), *out, *timeout, fs.Args())...); err != nil {
			fmt.Fprintf(stderr, "error: stop: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "lab stop: stack stopped (containers kept; `lab up`/`lab restart` to resume)")
		return 0
	case "pull":
		// CI gap #1: image warm-up for clean machines/runners — see runPull.
		fs := flag.NewFlagSet("pull", flag.ContinueOnError)
		fs.SetOutput(stderr)
		deployPath := fs.String("deploy", "", "path to deploy.dev.yml (default: $SUITE_DIR/deploy.dev.yml)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *deployPath == "" {
			*deployPath = defaultDeployPath()
		}
		cfg, err := deploy.Parse(*deployPath)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		return runPull(cfg, stdout, stderr)
	case "trust":
		fs := flag.NewFlagSet("trust", flag.ContinueOnError)
		fs.SetOutput(stderr)
		out := fs.String("out", ".lab", "output directory")
		install := fs.Bool("install", false, "actually run the (sudo) install command")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		pem, err := runCmdOutput("docker", stack.ExportCAArgs()...)
		if err != nil {
			fmt.Fprintf(stderr, "error: export CA (is 'lab up' running?): %v\n", err)
			return 1
		}
		certPath := filepath.Join(*out, "caddy-local-ca.crt")
		if err := os.WriteFile(certPath, pem, 0o644); err != nil {
			fmt.Fprintf(stderr, "error: write %s: %v\n", certPath, err)
			return 1
		}
		installArgs, err := stack.TrustInstallArgs(certPath)
		if err != nil {
			fmt.Fprintf(stderr, "%v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Exported local CA to %s\n", certPath)
		fmt.Fprintf(stdout, "To trust it system-wide, run:\n  %s\n", strings.Join(installArgs, " "))
		// Never sudo silently: the install command above is only executed on
		// an explicit --install, and even then through the same execer used
		// everywhere else so the sudo prompt still surfaces on the user's
		// own terminal.
		if *install {
			fmt.Fprintln(stdout, "Running install (you will be prompted for sudo)...")
			if err := runCmd(installArgs[0], installArgs[1:]...); err != nil {
				fmt.Fprintf(stderr, "error: trust install: %v\n", err)
				return 1
			}
			fmt.Fprintln(stdout, "Local CA installed into the system trust store.")
		}
		return 0
	case "exec":
		return runExecLike(exec.KindExec, args[1:], os.Stdin, stdout, stderr)
	case "console":
		return runExecLike(exec.KindConsole, args[1:], os.Stdin, stdout, stderr)
	case "cli":
		return runExecLike(exec.KindCli, args[1:], os.Stdin, stdout, stderr)
	case "testing":
		return runExecLike(exec.KindTesting, args[1:], os.Stdin, stdout, stderr)
	case "jobs":
		return runJobs(args[1:], os.Stdin, stdout, stderr)
	case "assets":
		return runAssetsCmd(args[1:], stdout, stderr)
	case "snapshot":
		if len(args) < 2 {
			fmt.Fprintln(stderr, "usage: lab snapshot <build|list|prune|verify|export|import> [flags]")
			return 2
		}
		switch args[1] {
		case "build":
			fs := flag.NewFlagSet("snapshot build", flag.ContinueOnError)
			fs.SetOutput(stderr)
			version := fs.String("version", "", "golden-set version tag (default: <date>-<engine>)")
			suite := fs.String("suite", defaultSuiteDir(), "path to the Spryker suite checkout (read-only)")
			out := fs.String("out", ".lab", "output directory")
			if err := fs.Parse(args[2:]); err != nil {
				return 2
			}
			return runSnapshotBuild(*version, *suite, *out, stdout, stderr)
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
		case "prune":
			fs := flag.NewFlagSet("snapshot prune", flag.ContinueOnError)
			fs.SetOutput(stderr)
			keep := fs.Int("keep", 2, "number of newest golden sets to keep")
			if err := fs.Parse(args[2:]); err != nil {
				return 2
			}
			if *keep < 1 {
				fmt.Fprintln(stderr, "error: --keep must be at least 1 (refusing to delete every golden set)")
				return 2
			}
			l := snapshot.NewLayout(defaultGoldenRoot())
			removed, err := snapshot.PruneGolden(l, *keep, stderr)
			if err != nil {
				fmt.Fprintf(stderr, "error: %v\n", err)
				return 1
			}
			if len(removed) == 0 {
				fmt.Fprintf(stdout, "nothing to prune under %s (keep=%d)\n", l.Root, *keep)
				return 0
			}
			for _, m := range removed {
				fmt.Fprintf(stdout, "removed %s (%d bytes)\n", m.Version, m.Metrics.TotalSizeBytes)
			}
			return 0
		case "verify":
			return runSnapshotVerify(args[2:], stdout, stderr)
		case "export":
			// Team sharing (Phase 2 perf pass): ONE person pays the 10–15 min
			// `snapshot build`; everyone else imports the archive in ~a minute
			// and boots seeded in ~20 s.
			fs := flag.NewFlagSet("snapshot export", flag.ContinueOnError)
			fs.SetOutput(stderr)
			version := fs.String("version", "", "golden-set version to export (default: newest for the engine)")
			outFile := fs.String("file", "", "output archive path (default: <version>.golden.tar.gz)")
			if err := fs.Parse(args[2:]); err != nil {
				return 2
			}
			return runSnapshotExport(*version, *outFile, stdout, stderr)
		case "import":
			fs := flag.NewFlagSet("snapshot import", flag.ContinueOnError)
			fs.SetOutput(stderr)
			if err := fs.Parse(args[2:]); err != nil {
				return 2
			}
			if fs.NArg() != 1 {
				fmt.Fprintln(stderr, "usage: lab snapshot import <archive.golden.tar.gz>")
				return 2
			}
			return runSnapshotImport(fs.Arg(0), stdout, stderr)
		default:
			fmt.Fprintf(stderr, "usage: unknown snapshot subcommand %q; expected build|list|prune|verify|export|import\n", args[1])
			return 2
		}
	default:
		fmt.Fprintf(stderr, "usage: unknown command %q; expected 'generate', 'up', 'down', 'pull', 'trust', 'exec', 'console', 'cli', 'testing', 'jobs', 'assets' or 'snapshot'\n", args[0])
		return 2
	}
}

// extractDeployFlag pulls an optional "--deploy PATH" pair out of the
// exec-family subcommands' leading flags before the rest is handed to
// exec.ParseArgs, which owns only its own shared flags (--store/--env/
// --project/--out/--xdebug/-i) and would otherwise reject --deploy as
// unrecognised. It mirrors ParseArgs' own scanning rule so the two stay in
// sync: flags are only recognised up to the first "--" or the first
// non-flag token, after which everything (including a literal "--deploy" the
// user meant for the target binary) is passed through untouched.
//
// deployValueFlags names ParseArgs' own shared flags that consume the
// following token as a value (--store/--env/-e/--project/--out/--service/
// --command-timeout), so this scan can skip over their values without
// mistaking one for the start of the command. Boolean shared flags
// (-i/--interactive/--xdebug) need no entry here since they never shift a
// following token.
var deployValueFlags = map[string]bool{"--store": true, "--env": true, "-e": true, "--project": true, "--out": true, "--service": true, "--command-timeout": true}

func extractDeployFlag(args []string) (deployPath string, rest []string, err error) {
	rest = make([]string, 0, len(args))
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" || !strings.HasPrefix(a, "-") {
			rest = append(rest, args[i:]...)
			break
		}
		if a == "--deploy" {
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("flag --deploy needs a value")
			}
			deployPath = args[i+1]
			i += 2
			continue
		}
		rest = append(rest, a)
		i++
		if deployValueFlags[a] && i < len(args) {
			// Carry the value straight through for ParseArgs to consume;
			// a missing value here is left for ParseArgs' own "needs a
			// value" error rather than duplicated.
			rest = append(rest, args[i])
			i++
		}
	}
	return deployPath, rest, nil
}

// labDataDir resolves the absolute host dir under which the datastore
// sidecars' data dirs are bind-mounted (Compose's dataDir param,
// DataDirStoreKeys): an explicit LAB_DATA_DIR override, else
// $HOME/.lab/data/<project>, keyed by the same stack.ProjectName(wd) the
// up/down/exec commands already derive from the worktree cwd — so each
// worktree's compose project gets its own data dir without colliding with
// another worktree's. Phase 1d's snapshot-seeding task (Task 8) reuses this
// helper verbatim to resolve the same path when seeding/verifying a golden
// snapshot into it.
func labDataDir() (string, error) {
	if v := os.Getenv("LAB_DATA_DIR"); v != "" {
		return v, nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	return filepath.Join(os.Getenv("HOME"), ".lab", "data", stack.ProjectName(wd)), nil
}

// defaultDeployPath is the deploy.dev.yml consulted for the default store
// when the caller passes no --deploy: $SUITE_DIR/deploy.dev.yml, falling
// back to ~/www/suite/deploy.dev.yml — the same suite checkout every other
// Lab command (generate/up) assumes.
func defaultDeployPath() string {
	suiteDir := os.Getenv("SUITE_DIR")
	if suiteDir == "" {
		suiteDir = filepath.Join(os.Getenv("HOME"), "www", "suite")
	}
	return filepath.Join(suiteDir, "deploy.dev.yml")
}

// defaultSuiteDir is the Spryker suite checkout `snapshot build` reads from
// when the caller passes no --suite: $SUITE_DIR, falling back to
// ~/www/suite — the same suite checkout defaultDeployPath assumes for every
// other Lab command.
func defaultSuiteDir() string {
	if v := os.Getenv("SUITE_DIR"); v != "" {
		return v
	}
	return filepath.Join(os.Getenv("HOME"), "www", "suite")
}

// defaultGoldenRoot is the golden-set store root `snapshot build`/`list`
// resolve when the caller passes no override: an explicit LAB_GOLDEN_ROOT,
// falling back to ~/.lab/golden.
func defaultGoldenRoot() string {
	if v := os.Getenv("LAB_GOLDEN_ROOT"); v != "" {
		return v
	}
	return filepath.Join(os.Getenv("HOME"), ".lab", "golden")
}

// runSnapshotBuild runs the LONG build-golden.sh pipeline script (streaming
// its stdout/stderr live), then resolves datastore image digests, parses the
// metrics.env sidecar the script writes, and writes manifest.json. This
// blocks for the full install+publish+snapshot — run lab from the controller
// foreground, never a short-watchdog sub-agent.
//
// engine comes from goldenEngine() (LAB_DB_ENGINE_KEY, default "mariadb") —
// the same helper seedStack (seed.go) uses, so a plain `lab up --seed` (no
// --golden) always matches what `snapshot build` just tagged. version
// defaults to snapshot.DefaultVersion(engine) when the caller passes none.
// suiteSHA is best-effort ("unknown" if suite isn't a git checkout — see
// gitSHA), never fatal: a golden set built from a dirty/non-git suite
// checkout is still useful, just less traceable.
func runSnapshotBuild(version, suite, out string, stdout, stderr io.Writer) int {
	engine := goldenEngine()
	v := version
	if v == "" {
		v = snapshot.DefaultVersion(engine)
	}
	suiteSHA := gitSHA(suite)

	// Env passthrough: VERSION/SUITE_DIR/LAB_GOLDEN_ROOT/OUT/LAB on top of
	// os.Environ() so the operator's LAB_DATA_DIR/LAB_PROXY_*_PORT/SCRATCH/
	// INSTALL_SECTIONS/STORE/LAB_PROJECT pass straight through untouched.
	env := append(os.Environ(),
		"VERSION="+v,
		"SUITE_DIR="+suite,
		"LAB_GOLDEN_ROOT="+defaultGoldenRoot(),
		"OUT="+out,
	)
	// LAB=<os.Executable()> so the script drives the SAME binary that
	// launched it, not its own (possibly stale) repo-root fallback. If
	// os.Executable() errors, leave LAB unset (script default).
	if labBin, err := os.Executable(); err == nil {
		env = append(env, "LAB="+labBin)
	}

	// Run the LONG pipeline script; stream its output live. resolveScriptPath
	// (seed.go) is the same script-location seam seedStack's seed-restore.sh
	// uses: LAB_SCRIPTS_DIR override, else cwd-relative scripts/snapshot/
	// build-golden.sh (`lab snapshot build` runs from the spryker-lab repo
	// root, same place `lab up` for the build stack runs).
	scriptPath, err := resolveScriptPath("build-golden.sh")
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	cmd := osexec.Command(scriptPath)
	cmd.Env = env
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(stderr, "error: golden build failed: %v\n", err)
		return 1
	}

	l := snapshot.NewLayout(defaultGoldenRoot())
	images, err := snapshot.ResolveStoreDigests(filepath.Join(out, "compose.yml"), dockerInspect)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	metricsBytes, err := os.ReadFile(filepath.Join(l.SetDir(v), "metrics.env"))
	if err != nil {
		fmt.Fprintf(stderr, "error: read metrics: %v\n", err)
		return 1
	}
	metrics, err := snapshot.ParseMetricsEnv(metricsBytes)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if err := snapshot.WriteManifest(l, v, engine, suiteSHA, generate.SuiteMountPath, images, metrics); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "golden set %s built: %d bytes, index docs=%d green=%v\n",
		v, metrics.TotalSizeBytes, metrics.SearchDocCount, metrics.SearchGreen)
	return 0
}

// runSnapshotExport streams one golden set into a shareable .golden.tar.gz —
// the producer side of team sharing (one machine builds, the rest import).
func runSnapshotExport(version, outFile string, stdout, stderr io.Writer) int {
	l := snapshot.NewLayout(defaultGoldenRoot())
	if version == "" {
		v, err := snapshot.NewestGolden(l, goldenEngine())
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		version = v
	}
	if outFile == "" {
		outFile = version + ".golden.tar.gz"
	}
	f, err := os.Create(outFile)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	if err := snapshot.Export(l, version, f); err != nil {
		f.Close()
		os.Remove(outFile)
		fmt.Fprintf(stderr, "error: export %s: %v\n", version, err)
		return 1
	}
	if err := f.Close(); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	info, _ := os.Stat(outFile)
	fmt.Fprintf(stdout, "exported golden set %s to %s (%d bytes)\n", version, outFile, info.Size())
	return 0
}

// runSnapshotImport unpacks a shared golden-set archive into the local golden
// store — the consumer side: import once (~a minute), then `lab up --seed`
// boots seeded in ~20 s with no local install+publish ever run.
func runSnapshotImport(file string, stdout, stderr io.Writer) int {
	f, err := os.Open(file)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	defer f.Close()
	l := snapshot.NewLayout(defaultGoldenRoot())
	m, err := snapshot.Import(l, f)
	if err != nil {
		fmt.Fprintf(stderr, "error: import: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "imported golden set %s (engine=%s, suite=%s, %d bytes) — seed with: lab up --seed --golden %s\n",
		m.Version, m.Engine, m.SuiteSHA, m.Metrics.TotalSizeBytes, m.Version)
	return 0
}

// gitSHA returns the short git SHA of dir's checkout, or "unknown" if dir
// isn't a git checkout (or git isn't available) — best-effort provenance,
// never a hard failure for `snapshot build`.
func gitSHA(dir string) string {
	out, err := osexec.Command("git", "-C", dir, "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

// ensureAppImage makes sure the app image the generator will emit exists in
// the local daemon. Resolution order:
//
//  1. already present (the common case after the first `lab up`) — no-op;
//  2. LAB_APP_IMAGE override set but absent — `docker pull` it verbatim;
//  3. the default local tag (generate.AppImage) absent — pull the CI-built
//     generate.PublishedAppImage and retag it as the local tag, replacing the
//     ~20-min local `docker build` with a ~280 MB pull. The local-build path
//     stays available (and is named in the error) for offline machines or
//     image hacking.
func ensureAppImage(stdout io.Writer) error {
	img := generate.ResolvedAppImage()
	if _, err := dockerInspect(img); err == nil {
		return nil
	}
	if img != generate.AppImage {
		fmt.Fprintf(stdout, "app image %s not present locally — pulling...\n", img)
		if err := runCmd("docker", "pull", img); err != nil {
			return fmt.Errorf("pull app image %s (LAB_APP_IMAGE): %w", img, err)
		}
		return nil
	}
	fmt.Fprintf(stdout, "app image %s not built locally — pulling published %s instead (replaces the ~20-min local build)...\n", img, generate.PublishedAppImage)
	if err := runCmd("docker", "pull", generate.PublishedAppImage); err != nil {
		return fmt.Errorf("pull %s failed and %s is not built locally; either build it:\n  docker build -t %s -f images/app/Dockerfile.alpine images/app\nor set LAB_APP_IMAGE to a reachable image: %w", generate.PublishedAppImage, img, img, err)
	}
	if err := runCmd("docker", "tag", generate.PublishedAppImage, img); err != nil {
		return fmt.Errorf("tag %s as %s: %w", generate.PublishedAppImage, img, err)
	}
	return nil
}

// dockerInspect wraps `docker image inspect` for snapshot.ResolveStoreDigests.
// A package-level var (not a plain func), following the runCmd/runCmdOutput/
// runExecPlan seam style, so `lab up --seed`'s and `lab snapshot verify`'s
// format-lock checks (cmd/lab/seed.go) can be exercised in tests without a
// real docker daemon.
var dockerInspect = func(image string) ([]byte, error) {
	return osexec.Command("docker", "image", "inspect", image).Output()
}

// runExecLike parses one of the exec-family subcommands, resolves store/env
// context from the deploy file, runs the command in the cli service, and —
// for code-regenerating commands that exit 0 — runs the freshness follow-ups
// (Task 6) so the serving stack never keeps stale generated code. A missing
// or unreadable deploy file is only fatal when the caller also didn't pass
// --store: an explicit --store lets exec/console/cli/testing run against a
// worktree with no deploy.dev.yml at all.
func runExecLike(kind exec.Kind, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	deployPath, rest, err := extractDeployFlag(args)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}
	if deployPath == "" {
		deployPath = defaultDeployPath()
	}

	opts, err := exec.ParseArgs(kind, rest)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 2
	}

	cfg, perr := deploy.Parse(deployPath)
	if perr != nil {
		cfg = nil
		if opts.Store == "" {
			fmt.Fprintf(stderr, "error: no --store given and could not read deploy file %s (%v); pass --store\n", deployPath, perr)
			return 2
		}
	}

	// The compose project must match what `lab up` derived, or exec/console/
	// cli/testing dispatch to a project that was never brought up. `lab up`
	// derives it from the worktree cwd via stack.ProjectName; do the same
	// here whenever the caller didn't pass an explicit --project (which
	// always wins — e.g. targeting another worktree's stack).
	if opts.Project == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		opts.Project = stack.ProjectName(wd)
	}
	opts = exec.Resolve(opts, cfg)
	if opts.Store == "" {
		fmt.Fprintln(stderr, "error: no store resolved; pass --store")
		return 2
	}

	code := runExecPlan(stdin, stdout, stderr, exec.Plan(opts), opts.Interactive)
	if code != 0 {
		return code
	}

	// Codegen freshness: only after a successful code-regenerating command,
	// and only when a real deploy config is available to enumerate the app
	// services to reload — staleness protection is belt-and-braces here (the
	// reliable layer is the app image's own opcache revalidation), so a
	// missing cfg just skips it with a loud warning rather than failing the
	// (already successful) primary command.
	if exec.RegeneratesCode(opts.Bin, opts.Args) {
		if cfg == nil {
			fmt.Fprintln(stderr, "warning: no deploy file resolved; skipping post-codegen freshness follow-up")
			return 0
		}
		for _, p := range exec.FreshnessPlans(opts, generate.AppServiceNames(cfg)) {
			if c := runExecPlan(stdin, stdout, stderr, p, false); c != 0 {
				fmt.Fprintf(stderr, "warning: post-codegen freshness step exited %d\n", c)
			}
		}
	}
	return 0
}
