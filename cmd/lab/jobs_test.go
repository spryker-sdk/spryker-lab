package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"spryker-lab/internal/stack"
)

// TestRunJobs_NoArgListsAvailableJobs proves `lab jobs run` with no job name
// lists the DefaultCronJobs allowlist instead of erroring or dispatching
// anything through Docker.
func TestRunJobs_NoArgListsAvailableJobs(t *testing.T) {
	prev := runExecPlan
	t.Cleanup(func() { runExecPlan = prev })
	var calls [][]string
	runExecPlan = fakeExecPlanRunner(&calls)

	var out, errBuf bytes.Buffer
	code := run([]string{"jobs", "run", "--deploy", fixtureDeploy}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 0 {
		t.Fatalf("expected no dispatch when listing, got %v", calls)
	}
	for _, want := range []string{"oms:check-condition", "oms:check-timeout"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("job listing missing %q:\n%s", want, out.String())
		}
	}
}

// TestRunJobs_UnknownJobErrors proves an unrecognised job name fails loudly
// and lists the valid names, rather than silently doing nothing or
// dispatching an unresolved command to Docker.
func TestRunJobs_UnknownJobErrors(t *testing.T) {
	prev := runExecPlan
	t.Cleanup(func() { runExecPlan = prev })
	var calls [][]string
	runExecPlan = fakeExecPlanRunner(&calls)

	var out, errBuf bytes.Buffer
	code := run([]string{"jobs", "run", "--deploy", fixtureDeploy, "no-such-job"}, &out, &errBuf)
	if code == 0 {
		t.Fatal("expected non-zero exit for an unknown job")
	}
	if len(calls) != 0 {
		t.Fatalf("expected no dispatch for an unknown job, got %v", calls)
	}
	if !strings.Contains(errBuf.String(), "no-such-job") {
		t.Errorf("error does not name the unknown job: %q", errBuf.String())
	}
	for _, want := range []string{"oms:check-condition", "oms:check-timeout"} {
		if !strings.Contains(errBuf.String(), want) {
			t.Errorf("error does not list valid job %q: %q", want, errBuf.String())
		}
	}
}

// TestRunJobs_RunsNamedJobThroughExecPlan proves `lab jobs run <job>` builds
// the same kind of `docker compose exec ... cli console <cmd>` plan as `lab
// exec`/`lab console`, non-interactively, with the store resolved from the
// deploy file's default store (the fixture declares none, so DE).
func TestRunJobs_RunsNamedJobThroughExecPlan(t *testing.T) {
	prev := runExecPlan
	t.Cleanup(func() { runExecPlan = prev })
	var calls [][]string
	runExecPlan = fakeExecPlanRunner(&calls)

	var out, errBuf bytes.Buffer
	code := run([]string{"jobs", "run", "--deploy", fixtureDeploy, "oms:check-condition"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 1 {
		t.Fatalf("expected exactly 1 dispatched call, got %d: %v", len(calls), calls)
	}
	got := strings.Join(calls[0], " ")
	if !strings.Contains(got, "APPLICATION_STORE=DE") {
		t.Errorf("call = %q, want APPLICATION_STORE=DE (fixture's default store)", got)
	}
	if !strings.Contains(got, "cli console oms:check-condition") {
		t.Errorf("call = %q, want the cli service running console oms:check-condition", got)
	}
	// Non-interactive: `-T` must be present, matching every other exec-family
	// dispatch that isn't `lab cli`/`lab exec -i`.
	if !strings.Contains(got, "-T") {
		t.Errorf("call = %q, want -T (non-interactive)", got)
	}
}

// TestRunJobs_DefaultProjectMatchesUpDerivation proves `lab jobs run`
// targets the same compose project `lab up`/`lab exec` derive for this
// worktree when no --project is given.
func TestRunJobs_DefaultProjectMatchesUpDerivation(t *testing.T) {
	prev := runExecPlan
	t.Cleanup(func() { runExecPlan = prev })
	var calls [][]string
	runExecPlan = fakeExecPlanRunner(&calls)

	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	wantProject := stack.ProjectName(wd)

	var out, errBuf bytes.Buffer
	code := run([]string{"jobs", "run", "--deploy", fixtureDeploy, "oms:check-timeout"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	got := strings.Join(calls[0], " ")
	if !strings.Contains(got, "-p "+wantProject+" ") {
		t.Errorf("call = %q, want project %s", got, wantProject)
	}
}

// TestRunJobs_ExplicitProjectWins proves an explicit --project overrides the
// per-worktree derivation, matching the exec-family's own contract.
func TestRunJobs_ExplicitProjectWins(t *testing.T) {
	prev := runExecPlan
	t.Cleanup(func() { runExecPlan = prev })
	var calls [][]string
	runExecPlan = fakeExecPlanRunner(&calls)

	var out, errBuf bytes.Buffer
	code := run([]string{"jobs", "run", "--deploy", fixtureDeploy, "--project", "custom", "oms:check-timeout"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	got := strings.Join(calls[0], " ")
	if !strings.Contains(got, "-p custom ") {
		t.Errorf("call = %q, want explicit --project \"custom\" to win", got)
	}
}

// TestRunJobs_MissingDeployFileErrors proves a bad/missing --deploy fails
// loudly rather than silently running with no store context — `lab jobs
// run` always needs a real deploy config to resolve a job's store from
// (unlike exec/console/cli/testing, it has no --store escape hatch since a
// scheduled job's store is a config property, not a per-invocation choice).
func TestRunJobs_MissingDeployFileErrors(t *testing.T) {
	prev := runExecPlan
	t.Cleanup(func() { runExecPlan = prev })
	var calls [][]string
	runExecPlan = fakeExecPlanRunner(&calls)

	var out, errBuf bytes.Buffer
	code := run([]string{"jobs", "run", "--deploy", "does-not-exist.yml", "oms:check-timeout"}, &out, &errBuf)
	if code == 0 {
		t.Fatal("expected non-zero exit for a missing deploy file")
	}
	if len(calls) != 0 {
		t.Fatalf("expected no dispatch when the deploy file cannot be read, got %v", calls)
	}
}

// TestRunJobs_UnknownSubcommandErrors proves `lab jobs <anything but run>`
// fails with a usage error instead of silently doing nothing.
func TestRunJobs_UnknownSubcommandErrors(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"jobs", "frobnicate"}, &out, &errBuf)
	if code == 0 {
		t.Fatal("expected non-zero exit for an unknown jobs subcommand")
	}
}
