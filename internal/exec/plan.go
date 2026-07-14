package exec

import (
	"path/filepath"
	"strconv"

	"spryker-lab/internal/generate"
)

// defaultXDebugHost is the docker-internal DNS alias that lets a container
// reach a debug client (IDE) listening on the host's loopback interface. It
// resolves out of the box on Docker Desktop and modern Docker Engine, but
// there is no reliable way to probe the right gateway address from the host
// side ahead of time (older Linux daemons, custom networks, or a debug
// client bound to a specific interface all need something else) — so this is
// a default, not a guarantee, and Options.XDebugHost exists to override it.
const defaultXDebugHost = "host.docker.internal"

// ExecPlan is the fully-formed docker invocation. Kept as a value (not run yet)
// so tests can assert the exact argv without touching Docker.
type ExecPlan struct {
	Argv []string
}

// Plan builds the `docker compose exec` argv for one command in the cli service.
// TTY: a pseudo-TTY is allocated only when Interactive; otherwise -T disables it,
// so non-interactive runs never stall waiting on a controlling terminal (the
// docker/sdk testing stall-without-TTY trap). Plan only carries the interactive
// bit through to the argv; the real isatty probe against the calling process's
// own stdio lives in the runner, not here.
func Plan(o Options) ExecPlan {
	argv := []string{
		"docker", "compose",
		"-p", o.Project,
		"-f", filepath.Join(o.OutDir, "compose.yml"),
		"exec",
	}
	if !o.Interactive {
		argv = append(argv, "-T")
	}
	// Store/env are per-invocation overrides on top of the cli service's
	// reconciled SPRYKER_* environment (1c). Spryker console commands
	// misbehave with no store set, so both are always injected.
	argv = append(argv,
		"-e", "APPLICATION_ENV="+o.Env,
		"-e", "APPLICATION_STORE="+o.Store,
	)
	if o.XDebug {
		host := o.XDebugHost
		if host == "" {
			host = defaultXDebugHost
		}
		// Per-exec debugging (amendment 7): CLI debugging is the more common
		// dev need, so the trigger rides on this one invocation instead of
		// requiring a restart of the always-on web services.
		argv = append(argv,
			"-e", "XDEBUG_MODE=debug",
			"-e", "XDEBUG_TRIGGER=1",
			"-e", "XDEBUG_CLIENT_HOST="+host,
		)
	}
	service := o.Service
	if service == "" {
		service = defaultService
	}
	argv = append(argv,
		"--workdir", generate.SuiteMountPath, // suite mount (amendment 1); matches DockerSDK's /data
		service,
	)
	if o.CommandTimeout > 0 {
		// In-container wall-clock bound (CI gap #4): `timeout SECS CMD` is the
		// syntax both busybox (alpine app image) and GNU coreutils accept; the
		// default TERM signal lets the child shut down cleanly, and the
		// non-zero timeout exit propagates through Run as the exit code.
		argv = append(argv, "timeout", strconv.Itoa(o.CommandTimeout))
	}
	argv = append(argv, o.Bin)
	argv = append(argv, o.Args...)
	return ExecPlan{Argv: argv}
}
