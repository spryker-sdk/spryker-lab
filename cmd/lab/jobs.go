package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"spryker-lab/internal/deploy"
	"spryker-lab/internal/exec"
	"spryker-lab/internal/generate"
	"spryker-lab/internal/stack"
)

// runJobs dispatches `lab jobs <subcommand>`. Only "run" exists today; the
// subcommand shape leaves room for e.g. a future "list"/"logs" without a
// breaking CLI change.
func runJobs(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "usage: lab jobs run [job]")
		return 2
	}
	switch args[0] {
	case "run":
		return runJobsRun(args[1:], stdin, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "usage: unknown jobs subcommand %q; expected 'run'\n", args[0])
		return 2
	}
}

// runJobsRun is `lab jobs run [job]`: with no job name it lists the
// available jobs from generate.DefaultCronJobs (the same allowlist Generate()
// renders into the crontab the worker's supercronic runs); with a job name it
// runs that job's command once, through the same exec.Plan/runExecPlan seam
// as `lab exec`, non-interactively, under the job's store.
func runJobsRun(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("jobs run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	deployPath := fs.String("deploy", "", "path to deploy.dev.yml")
	out := fs.String("out", ".lab", "output directory")
	project := fs.String("project", "", "compose project (default: derived from the current worktree, matching `lab up`)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rest := fs.Args()

	if len(rest) == 0 {
		fmt.Fprintln(stdout, "available jobs:")
		for _, name := range jobNames() {
			fmt.Fprintf(stdout, "  %s\n", name)
		}
		return 0
	}
	if len(rest) > 1 {
		fmt.Fprintf(stderr, "error: lab jobs run takes at most one job name, got %v\n", rest)
		return 2
	}

	jobName := rest[0]
	job, ok := findJob(jobName)
	if !ok {
		fmt.Fprintf(stderr, "error: unknown job %q; available jobs:\n", jobName)
		for _, name := range jobNames() {
			fmt.Fprintf(stderr, "  %s\n", name)
		}
		return 2
	}

	dp := *deployPath
	if dp == "" {
		dp = defaultDeployPath()
	}
	cfg, perr := deploy.Parse(dp)
	if perr != nil {
		fmt.Fprintf(stderr, "error: could not read deploy file %s: %v\n", dp, perr)
		return 1
	}

	proj := *project
	if proj == "" {
		wd, err := os.Getwd()
		if err != nil {
			fmt.Fprintf(stderr, "error: %v\n", err)
			return 1
		}
		proj = stack.ProjectName(wd)
	}

	cmd := job.Command
	if cmd == "" {
		cmd = job.Name
	}
	opts := exec.Resolve(exec.Options{
		Project: proj,
		OutDir:  *out,
		Bin:     "console",
		Args:    strings.Fields(cmd),
		Store:   job.Store,
	}, cfg)

	return runExecPlan(stdin, stdout, stderr, exec.Plan(opts), false)
}

// jobNames returns the sorted list of names `lab jobs run` matches against —
// sorted so the listing (and any error message) is deterministic regardless
// of DefaultCronJobs' declaration order.
func jobNames() []string {
	names := make([]string, 0, len(generate.DefaultCronJobs))
	for _, j := range generate.DefaultCronJobs {
		names = append(names, j.Name)
	}
	sort.Strings(names)
	return names
}

func findJob(name string) (generate.CronJob, bool) {
	for _, j := range generate.DefaultCronJobs {
		if j.Name == name {
			return j, true
		}
	}
	return generate.CronJob{}, false
}
