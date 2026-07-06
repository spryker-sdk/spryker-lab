package main

import (
	"fmt"
	"io"
	"path/filepath"

	"spryker-lab/internal/broker"
	"spryker-lab/internal/deploy"
	"spryker-lab/internal/exec"
)

// mgmtBaseURL is the broker's management-API base URL as reachable from
// INSIDE the "cli" service's own compose network. The mgmt port (15672) is
// deliberately not published to the host — no compose service this repo
// generates publishes any port at all (internal/generate/compose.go), Caddy
// is the only routed ingress — so broker.Init's pure http.Client path has
// nothing host-side to dial. Every broker-init call instead runs through
// `docker compose exec -T cli sh -c '<status-checked curl>'`, rendered by
// brokerInitArgs below; "broker" is the compose service's own DNS name,
// resolvable only from inside that network.
const mgmtBaseURL = "http://broker:15672"

// brokerInitArgs renders one broker.HTTPCall as a full `docker compose exec`
// argv against the cli service, reusing broker.CurlArgs for the wrapped
// `sh -c` curl invocation — the status-tolerant form that, like
// broker.Init's isSuccess, treats 2xx AND 409 "already exists" as success
// (a bare `curl -f` would hard-fail the 409 and break idempotent re-`up`).
// Like stack's own *Args helpers, it is a pure function so the exact argv is
// unit-testable without Docker.
func brokerInitArgs(project, outDir, username, password string, call broker.HTTPCall) []string {
	argv := []string{
		"compose", "-p", project,
		"-f", filepath.Join(outDir, "compose.yml"),
		"exec", "-T", "cli",
	}
	return append(argv, broker.CurlArgs(mgmtBaseURL, username, password, call)...)
}

// runBrokerInit provisions the broker vhost/user/permissions (broker.InitPlan,
// executed one docker-compose-exec-curl call at a time via runCmd — the same
// injectable seam every other docker invocation in this package goes
// through), then declares queues/exchanges with `console queue:setup` through
// the 1e exec plumbing (runExecPlan), non-interactively.
//
// Both steps are hard errors: a stack whose broker has no vhost/user, or
// whose queues were never declared, is not a usable Spryker stack. `up`'s
// --no-broker-init flag is the only way to skip this function being called
// at all; once called, any failure here fails `lab up`.
func runBrokerInit(cfg *deploy.Config, project, outDir string, stdin io.Reader, stdout, stderr io.Writer) error {
	// broker-init authenticates as the deploy file's broker API user, which the
	// broker service provisions as a remote-capable administrator at boot via
	// RABBITMQ_DEFAULT_USER/PASS (see internal/generate compose.go and the
	// bootstrap-auth note in internal/broker).
	user := cfg.Services.Broker.API.Username
	pass := cfg.Services.Broker.API.Password
	for _, call := range broker.InitPlan(cfg) {
		if err := runCmd("docker", brokerInitArgs(project, outDir, user, pass, call)...); err != nil {
			return fmt.Errorf("broker init: %s: %w", call.Desc, err)
		}
	}

	opts := exec.Resolve(exec.Options{
		Project: project,
		OutDir:  outDir,
		Bin:     "console",
		Args:    []string{"queue:setup"},
	}, cfg)
	if code := runExecPlan(stdin, stdout, stderr, exec.Plan(opts), false); code != 0 {
		return fmt.Errorf("queue:setup exited %d", code)
	}
	return nil
}
