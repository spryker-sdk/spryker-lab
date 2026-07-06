package exec

import "path/filepath"

// RegeneratesCode reports whether a command rewrites generated PHP that the
// serving app has already loaded, so the stack would otherwise keep serving
// stale code (the known dev-stack stale-generated-code trap: the DockerSDK
// deployment served stale Glue code after api:generate until caches were
// cleared, containers restarted, and warmed).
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

// isApiGenerate is true for `console api:generate`, which also invalidates
// the API-Platform router dump served by the Glue application.
func isApiGenerate(o Options) bool {
	return o.Bin == "console" && len(o.Args) > 0 && o.Args[0] == "api:generate"
}

// FreshnessPlans returns the follow-up invocations to run (only when the
// primary command exited 0) so the serving stack drops its stale generated
// code:
//
//  1. a graceful reload of each serving app process. `docker compose kill -s
//     SIGUSR1 <svc>` is belt-and-braces here — the mechanism the stack
//     actually relies on for freshness is the app image's baked
//     opcache.validate_timestamps=1 (see internal/generate), which already
//     picks up rewritten files without any reload; SIGUSR1 additionally
//     nudges FrankenPHP/Caddy to reload its own worker/config state.
//  2. a general cache clear inside the cli service (console cache:empty-all).
//  3. for api:generate specifically, the API-Platform router dump is cached
//     per Glue application and must be cleared then rebuilt through the glue
//     binary with GLUE_APPLICATION set — the legacy console
//     api:router:cache:warm-up warms the wrong (CustomRouteRouter) cache and
//     leaves the API-Platform dump stale, which is exactly the trap that bit
//     the DockerSDK dev stack.
//
// appServices is consumed as given (1c's generate.AppServiceNames is already
// sorted), so the plan order — and therefore the argv sequence a test or
// caller observes — is deterministic.
func FreshnessPlans(o Options, appServices []string) []ExecPlan {
	composeFile := filepath.Join(o.OutDir, "compose.yml")

	var plans []ExecPlan
	for _, svc := range appServices {
		plans = append(plans, ExecPlan{Argv: []string{
			"docker", "compose",
			"-p", o.Project,
			"-f", composeFile,
			"kill", "-s", "SIGUSR1", svc,
		}})
	}

	plans = append(plans, cliMaintenancePlan(o, []string{"console", "cache:empty-all"}))

	if isApiGenerate(o) {
		// Clear then rebuild the storefront Glue application's API-Platform
		// router dump. GLUE_APPLICATION selects which Glue application's
		// cache is targeted; the binary is glue, not console.
		plans = append(plans,
			cliMaintenancePlan(o, []string{"env", "GLUE_APPLICATION=GLUE_STOREFRONT", "glue", "cache:clear"}),
			cliMaintenancePlan(o, []string{"env", "GLUE_APPLICATION=GLUE_STOREFRONT", "glue", "cache:warmup"}),
		)
	}

	return plans
}

// cliMaintenancePlan builds a non-interactive cli-service invocation
// (reusing Plan) for a freshness maintenance command, carrying the same
// project/store/env context as the command that triggered it.
func cliMaintenancePlan(o Options, command []string) ExecPlan {
	co := o
	co.Interactive = false
	co.XDebug = false // maintenance follow-ups never want a debugger session
	co.XDebugHost = ""
	co.Bin = command[0]
	co.Args = command[1:]
	return Plan(co)
}
