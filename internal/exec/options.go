// Package exec builds and runs Spryker vendor/bin commands inside the Lab
// `cli` service. The command-construction (Plan) is pure so it is
// unit-testable without Docker; only Run shells out.
package exec

import "spryker-lab/internal/deploy"

const (
	defaultProject = "lab"
	defaultOutDir  = ".lab"
	defaultEnv     = "docker.dev"
	testingEnv     = "docker.test"
)

// Options is the fully-specified request to run one command in the cli
// service.
type Options struct {
	Project     string   // compose project (from `lab up`); default "lab"
	OutDir      string   // dir holding the generated compose.yml; default ".lab"
	Bin         string   // the vendor/bin binary, e.g. "console", "codecept"
	Args        []string // arguments passed through to the binary
	Store       string   // APPLICATION_STORE; default = deploy default store
	Env         string   // APPLICATION_ENV; default "docker.dev"
	Interactive bool     // allocate a TTY (lab cli, or lab exec -i)
	Testing     bool     // testing-store context (fixtures/acceptance)
	XDebug      bool     // per-exec debugging (lab exec --xdebug); never restarts the web services
	XDebugHost  string   // XDEBUG_CLIENT_HOST override; default "host.docker.internal" (see Plan)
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
