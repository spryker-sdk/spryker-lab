// Package exec builds and runs Spryker vendor/bin commands inside the Lab
// `cli` service. The command-construction (Plan) is pure so it is
// unit-testable without Docker; only Run shells out.
package exec

import "spryker-lab/internal/deploy"

// defaultProject is Resolve's last-resort fallback when a caller leaves
// Project unset — it exists so this package stays usable as a library with
// no per-worktree naming logic of its own (that would require importing
// internal/stack, which this package deliberately does not depend on). The
// `lab` CLI itself never relies on this fallback for exec/console/cli/
// testing: cmd/lab's runExecLike derives the same per-worktree project name
// `lab up` used (stack.ProjectName(cwd)) before calling Resolve, so a plain
// `lab exec` targets the stack that's actually running. An explicit
// --project always overrides both.
const (
	defaultProject = "lab"
	defaultOutDir  = ".lab"
	defaultEnv     = "docker.dev"
	testingEnv     = "docker.test"
	// defaultService is the compose service `exec`/`console`/`cli`/`testing`
	// target. `--service` overrides it to another app-family service (app,
	// worker) that shares the /data mount + reconciled SPRYKER_* env. Raw
	// sidecars (database, broker, ...) don't share that layout, so exec into
	// them via `docker compose -p <project> exec <svc>` directly.
	defaultService = "cli"
)

// Options is the fully-specified request to run one command in the cli
// service.
type Options struct {
	Project     string   // compose project (from `lab up`); Resolve defaults to "lab" as a last resort — the CLI always sets this from stack.ProjectName first
	Service     string   // target compose service; default "cli" (see defaultService). --service targets another app-family service (app/worker)
	OutDir      string   // dir holding the generated compose.yml; default ".lab"
	Bin         string   // the vendor/bin binary, e.g. "console", "codecept"
	Args        []string // arguments passed through to the binary
	Store       string   // APPLICATION_STORE; default = deploy default store
	Env         string   // APPLICATION_ENV; default "docker.dev"
	Interactive bool     // allocate a TTY (lab cli, or lab exec -i)
	Testing     bool     // testing-store context (fixtures/acceptance)
	XDebug      bool     // per-exec debugging (lab exec --xdebug); never restarts the web services
	XDebugHost  string   // XDEBUG_CLIENT_HOST override; default "host.docker.internal" (see Plan)
	// CommandTimeout bounds the in-container command's wall clock in seconds
	// (0 = unbounded). Enforced INSIDE the container via `timeout <secs>`
	// (busybox + GNU compatible) so the container-side process is actually
	// killed — killing only the docker-compose-exec client would orphan it.
	// CI's replacement for the DockerSDK recipes' per-command `timeout:` keys.
	CommandTimeout int
}

// Resolve fills in defaults that were left unset. Explicit values always
// win: an explicit --env beats the testing default, an explicit --store
// beats the deploy default. cfg may be nil (Store is then simply left
// unset) so callers that don't need store resolution aren't forced to parse
// a deploy file first.
func Resolve(o Options, cfg *deploy.Config) Options {
	if o.Project == "" {
		o.Project = defaultProject
	}
	if o.OutDir == "" {
		o.OutDir = defaultOutDir
	}
	if o.Service == "" {
		o.Service = defaultService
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
