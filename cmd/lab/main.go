package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"spryker-lab/internal/deploy"
	"spryker-lab/internal/generate"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: lab generate --deploy <deploy.dev.yml> [--out <dir>]")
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
	default:
		fmt.Fprintf(stderr, "usage: unknown command %q; expected 'generate'\n", args[0])
		return 2
	}
}
