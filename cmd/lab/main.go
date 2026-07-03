package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"spryker-lab/internal/deploy"
	"spryker-lab/internal/generate"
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
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: lab <generate|up|down> --deploy <deploy.dev.yml> [--out <dir>]")
		return 2
	}
	switch args[0] {
	case "generate":
		fs := flag.NewFlagSet("generate", flag.ContinueOnError)
		fs.SetOutput(stderr)
		deployPath := fs.String("deploy", "", "path to deploy.dev.yml (required)")
		out := fs.String("out", ".lab", "output directory")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *deployPath == "" {
			fmt.Fprintln(stderr, "error: --deploy is required")
			return 2
		}
		cfg, err := deploy.Parse(*deployPath)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := generate.Generate(cfg, *out); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "generated compose.yml, env/app.env, env/spryker.env, Caddyfile, caddy/*.Caddyfile in %s\n", *out)
		return 0
	case "up":
		fs := flag.NewFlagSet("up", flag.ContinueOnError)
		fs.SetOutput(stderr)
		deployPath := fs.String("deploy", "", "path to deploy.dev.yml (required)")
		out := fs.String("out", ".lab", "output directory")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *deployPath == "" {
			fmt.Fprintln(stderr, "error: --deploy is required")
			return 2
		}
		cfg, err := deploy.Parse(*deployPath)
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := generate.Generate(cfg, *out); err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		project := stack.ProjectName(wd)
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
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		if err := runCmd("docker", stack.DownArgs(stack.ProjectName(wd), *out)...); err != nil {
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
	default:
		fmt.Fprintf(stderr, "usage: unknown command %q; expected 'generate', 'up' or 'down'\n", args[0])
		return 2
	}
}
