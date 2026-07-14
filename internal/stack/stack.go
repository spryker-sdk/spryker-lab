// Package stack builds the docker/docker-compose argument vectors for
// booting and tearing down a worktree's stack plus the shared front-proxy.
// Every function here is pure (no exec, no I/O) so cmd/lab can unit-test the
// exact command sequences without a real Docker daemon; the injectable
// execer in cmd/lab is what actually runs them.
package stack

import (
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// SharedNetwork is the external docker network the shared front-proxy and
// every worktree's app services join, so the proxy can reach any worktree's
// app containers by their lab-shared alias regardless of compose project
// (amendment 2). It is created once by `lab up`, never by compose itself
// (Compose declares it as external — see internal/generate/compose.go).
const SharedNetwork = "lab-shared"

// FrontProxyProject is the fixed compose project name for the shared,
// always-up Caddy front-proxy: a singleton across worktrees, never
// per-worktree like ProjectName's output.
const FrontProxyProject = "lab-front-proxy"

var nonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// ProjectName derives the per-worktree compose project name (design:
// `-p lab-<name>`) from the worktree directory's basename: lowercased, with
// runs of non-alphanumeric characters collapsed to a single dash and
// leading/trailing dashes trimmed. One compose project per worktree keeps
// parallel worktrees' containers, networks and volumes from colliding.
func ProjectName(worktree string) string {
	base := filepath.Base(strings.TrimRight(worktree, "/"))
	base = strings.ToLower(base)
	base = nonAlnum.ReplaceAllString(base, "-")
	base = strings.Trim(base, "-")
	if base == "" {
		base = "default"
	}
	return "lab-" + base
}

// UpArgs is the docker compose arg vector to boot a worktree's stack
// detached and wait for every service's healthcheck (amendment 1's app
// healthchecks make --wait meaningful).
func UpArgs(project, outDir string) []string {
	return []string{"compose", "-p", project, "-f", filepath.Join(outDir, "compose.yml"), "up", "-d", "--wait"}
}

// DownArgs tears the worktree's stack down. It intentionally does not touch
// the shared front-proxy, which outlives any single worktree. timeoutSeconds
// threads straight to compose's own `-t <n>` shutdown-grace-period flag (like
// `docker stop -t`): the caller (cmd/lab's `down --timeout`, default 10,
// matching docker's own default) decides the value — a plain worktree stack
// is fine with the default, but Phase 1d's golden-snapshot quiesce needs a
// generous timeout so a multi-GB OpenSearch index can flush its translog
// before SIGKILL, which is what makes the physical data files consistent
// enough to snapshot.
func DownArgs(project, outDir string, timeoutSeconds int) []string {
	return []string{"compose", "-p", project, "-f", filepath.Join(outDir, "compose.yml"), "down", "-t", strconv.Itoa(timeoutSeconds)}
}

// frontProxyComposeFile locates the generated proxy.compose.yml next to the
// generated Caddyfile — both land in the same outDir (internal/generate's
// Generate/ProxyCompose).
func frontProxyComposeFile(caddyfilePath string) string {
	return filepath.Join(filepath.Dir(caddyfilePath), "proxy.compose.yml")
}

// FrontProxyUpArgs (re)starts the shared, always-up Caddy front-proxy. It is
// a singleton across worktrees (fixed project name, fixed container name in
// ProxyCompose), holding :80/:443 and a persistent data volume so the local
// CA + certs survive restarts. Idempotent: re-running `up -d` against an
// already-running proxy is a no-op.
func FrontProxyUpArgs(caddyfilePath string) []string {
	return []string{"compose", "-p", FrontProxyProject, "-f", frontProxyComposeFile(caddyfilePath), "up", "-d"}
}

// FrontProxyDownArgs stops the shared front-proxy. Only used by `lab down
// --proxy`, since the proxy is otherwise shared across worktrees and must
// outlive any single `lab down`.
func FrontProxyDownArgs(caddyfilePath string) []string {
	return []string{"compose", "-p", FrontProxyProject, "-f", frontProxyComposeFile(caddyfilePath), "down"}
}

// AssetsRunArgs is the docker compose arg vector that runs the one-shot
// "assets" builder service to completion (Task 4): `--profile build run
// --rm assets` — a profile-gated `run`, never `up`, since compose only
// starts a profile-gated service (internal/generate's AssetsService) when
// explicitly named this way; `--rm` cleans up the exited container so
// repeated builds (e.g. re-running `lab assets` by hand) don't accumulate
// stopped containers. Shared by `lab assets`' own dispatch and `lab up`'s
// first-boot trigger, so both invoke the builder identically.
func AssetsRunArgs(project, outDir string) []string {
	return []string{"compose", "-p", project, "-f", filepath.Join(outDir, "compose.yml"), "--profile", "build", "run", "--rm", "assets"}
}

// PsQArgs lists the container IDs of a worktree's already-running stack
// (`docker compose ps -q`) — empty stdout means nothing is up. `lab up
// --seed` runs this via cmd/lab's runCmdOutput seam before restoring a
// golden set: seed-restore.sh rm -rf's the stack's bind-mounted data dirs
// wholesale, and a running container would keep serving the now-deleted
// inodes rather than erroring, so seeding must refuse while any container
// for this project is up.
func PsQArgs(project, outDir string) []string {
	return []string{"compose", "-p", project, "-f", filepath.Join(outDir, "compose.yml"), "ps", "-q"}
}

// LogsArgs tails the worktree stack's container logs (`docker compose logs`),
// the lab equivalent of `docker/sdk logs`. follow adds -f; tail>0 limits the
// trailing lines per container; optional services narrow the output.
func LogsArgs(project, outDir string, follow bool, tail int, services []string) []string {
	args := []string{"compose", "-p", project, "-f", filepath.Join(outDir, "compose.yml"), "logs"}
	if follow {
		args = append(args, "-f")
	}
	if tail > 0 {
		args = append(args, "--tail", strconv.Itoa(tail))
	}
	return append(args, services...)
}

// PsArgs shows the worktree stack's container status (`docker compose ps`) —
// the human-facing counterpart to PsQArgs (which prints only IDs for the
// seed guard).
func PsArgs(project, outDir string) []string {
	return []string{"compose", "-p", project, "-f", filepath.Join(outDir, "compose.yml"), "ps"}
}

// RestartArgs restarts the worktree stack's services in place — no
// re-generate, no recreate (`docker compose restart -t <n>`). Optional
// services narrow it to a subset.
func RestartArgs(project, outDir string, timeoutSeconds int, services []string) []string {
	args := []string{"compose", "-p", project, "-f", filepath.Join(outDir, "compose.yml"), "restart", "-t", strconv.Itoa(timeoutSeconds)}
	return append(args, services...)
}

// StopArgs stops the worktree stack's containers WITHOUT removing them
// (`docker compose stop -t <n>`), so a later `lab up`/`lab restart` brings the
// same containers back. Optional services narrow it to a subset.
func StopArgs(project, outDir string, timeoutSeconds int, services []string) []string {
	args := []string{"compose", "-p", project, "-f", filepath.Join(outDir, "compose.yml"), "stop", "-t", strconv.Itoa(timeoutSeconds)}
	return append(args, services...)
}

// NetworkCreateArgs creates the external SharedNetwork. `lab up` runs this
// before any compose up (amendment 2); it is idempotent by design — a
// "network already exists" failure from a concurrent or prior `lab up` is
// expected and must not fail the caller.
func NetworkCreateArgs() []string {
	return []string{"network", "create", SharedNetwork}
}

// ExportCAArgs returns the docker arg vector that prints the shared
// front-proxy's local CA root cert (PEM, on stdout) so `lab trust` can
// capture it without touching the proxy's persistent volume directly. Path
// proven in the Phase-0 spike: the front-proxy's Caddy data volume stores
// its local CA under /data/caddy/pki/authorities/local/root.crt.
func ExportCAArgs() []string {
	return []string{"exec", "lab-front-proxy", "cat", "/data/caddy/pki/authorities/local/root.crt"}
}

// TrustInstallArgs returns the OS-appropriate command (as an arg vector,
// command first) to install certPath into the host's system trust store.
// Both branches require root, so `lab trust` only ever prints this command
// for the user to run, executing it itself solely on an explicit --install
// flag — never silently, per the no-silent-privileged-changes boundary.
func TrustInstallArgs(certPath string) ([]string, error) {
	switch runtime.GOOS {
	case "darwin":
		return []string{"sudo", "security", "add-trusted-cert", "-d", "-r", "trustRoot",
			"-k", "/Library/Keychains/System.keychain", certPath}, nil
	case "linux":
		// Two steps (copy into the trust-anchor directory, then rebuild the
		// bundle), represented as a single shell -c so the caller still gets
		// one arg vector to print/execute.
		return []string{"sudo", "sh", "-c",
			"cp " + certPath + " /usr/local/share/ca-certificates/lab-local-ca.crt && update-ca-certificates"}, nil
	default:
		return nil, fmt.Errorf("lab trust: unsupported OS %q; install %s into the system trust store manually", runtime.GOOS, certPath)
	}
}
