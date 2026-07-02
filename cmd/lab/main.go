package main

import (
	"flag"
	"fmt"
	"io"
	"os"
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
		deploy := fs.String("deploy", "", "path to deploy.dev.yml (required)")
		out := fs.String("out", ".lab", "output directory")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if *deploy == "" {
			fmt.Fprintln(stderr, "error: --deploy is required")
			return 2
		}
		// Real generation is wired in Task 7.
		fmt.Fprintf(stdout, "would generate from %s into %s\n", *deploy, *out)
		return 0
	default:
		fmt.Fprintf(stderr, "usage: unknown command %q; expected 'generate'\n", args[0])
		return 2
	}
}
