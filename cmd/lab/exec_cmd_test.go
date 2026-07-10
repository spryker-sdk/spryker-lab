package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"spryker-lab/internal/exec"
	"spryker-lab/internal/stack"
)

func TestRun_UnknownSubcommandStillFails(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"frobnicate"}, &out, &errBuf); code == 0 {
		t.Fatal("expected non-zero for unknown subcommand")
	}
}

func TestRun_ConsoleRecognised_NoUnknownCommandError(t *testing.T) {
	// Stub the exec seam like every other dispatch test: the old version let
	// the plan run against the REAL docker CLI on the assumption that docker
	// is absent under `go test` — on a dev machine with docker installed the
	// real `docker compose exec` blocks and the whole package times out
	// (observed live, 2026-07-10: 600s hang).
	prev := runExecPlan
	t.Cleanup(func() { runExecPlan = prev })
	var calls [][]string
	runExecPlan = fakeExecPlanRunner(&calls)

	var out, errBuf bytes.Buffer
	// --store lets store-resolution succeed without a deploy file; it must be
	// dispatched as `console`, never rejected as an unknown command.
	run([]string{"console", "--store", "DE", "cache:empty-all"}, &out, &errBuf)
	if strings.Contains(errBuf.String(), "unknown command") {
		t.Fatalf("console was not dispatched: %q", errBuf.String())
	}
	if len(calls) == 0 {
		t.Fatal("console was never dispatched to the exec seam")
	}
}

func TestRun_ExecRequiresCommand(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"exec", "--store", "DE"}, &out, &errBuf)
	if code == 0 {
		t.Fatal("expected non-zero when exec has no command")
	}
	if !strings.Contains(errBuf.String(), "no command") {
		t.Fatalf("expected 'no command' error, got %q", errBuf.String())
	}
}

// fakeExecPlanRunner returns an execPlanRunner recorder that appends every
// plan's full argv and always reports success, so the freshness fan-out
// (Task 6) can be observed with zero real Docker.
func fakeExecPlanRunner(calls *[][]string) execPlanRunner {
	return func(stdin io.Reader, stdout, stderr io.Writer, p exec.ExecPlan, interactive bool) int {
		*calls = append(*calls, append([]string{}, p.Argv...))
		return 0
	}
}

const fixtureDeploy = "../../internal/deploy/testdata/deploy.dev.yml"

// TestRun_ConsoleTransferGenerate_RunsFreshnessFollowUp proves the Task 6
// codegen-freshness fan-out actually fires from the CLI dispatch path after
// a successful code-regenerating command.
func TestRun_ConsoleTransferGenerate_RunsFreshnessFollowUp(t *testing.T) {
	prev := runExecPlan
	t.Cleanup(func() { runExecPlan = prev })
	var calls [][]string
	runExecPlan = fakeExecPlanRunner(&calls)

	var out, errBuf bytes.Buffer
	code := run([]string{"console", "--store", "DE", "--deploy", fixtureDeploy, "transfer:generate"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) < 2 {
		t.Fatalf("expected the primary command plus freshness follow-ups, got %d calls: %v", len(calls), calls)
	}
	joinedRest := strings.Join(flatten(calls[1:]), " ")
	if !strings.Contains(joinedRest, "SIGUSR1") {
		t.Errorf("expected an app reload among the follow-ups, got %v", calls[1:])
	}
	if !strings.Contains(joinedRest, "cache:empty-all") {
		t.Errorf("expected a cache-clear among the follow-ups, got %v", calls[1:])
	}
}

// TestRun_ConsolePlainCommand_SkipsFreshnessFollowUp proves a plain
// (non-code-regenerating) command never triggers the freshness fan-out.
func TestRun_ConsolePlainCommand_SkipsFreshnessFollowUp(t *testing.T) {
	prev := runExecPlan
	t.Cleanup(func() { runExecPlan = prev })
	var calls [][]string
	runExecPlan = fakeExecPlanRunner(&calls)

	var out, errBuf bytes.Buffer
	code := run([]string{"console", "--store", "DE", "--deploy", fixtureDeploy, "cache:empty-all"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 1 {
		t.Fatalf("expected exactly 1 call (no freshness follow-up) for a plain command, got %d: %v", len(calls), calls)
	}
}

// TestRun_ExecDefaultProject_MatchesUpDerivation proves the smoke-found
// defect stays fixed: a plain `lab exec` (no --project) must target the same
// compose project `lab up` derives for this worktree (stack.ProjectName of
// the cwd), not internal/exec's bare "lab" library fallback — otherwise it
// dispatches to a project that was never brought up.
func TestRun_ExecDefaultProject_MatchesUpDerivation(t *testing.T) {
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
	code := run([]string{"exec", "--store", "DE", "--", "php", "-v"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 1 {
		t.Fatalf("expected exactly 1 call, got %d: %v", len(calls), calls)
	}
	got := strings.Join(calls[0], " ")
	if !strings.Contains(got, "-p "+wantProject+" ") {
		t.Errorf("call = %q, want project %s (matching `lab up`'s derivation)", got, wantProject)
	}
	if strings.Contains(got, "-p lab ") {
		t.Errorf("call = %q, must not fall back to the bare library default \"lab\"", got)
	}
}

// TestRun_ExecExplicitProject_Wins proves an explicit --project always
// overrides the per-worktree derivation (e.g. targeting another worktree's
// running stack).
func TestRun_ExecExplicitProject_Wins(t *testing.T) {
	prev := runExecPlan
	t.Cleanup(func() { runExecPlan = prev })
	var calls [][]string
	runExecPlan = fakeExecPlanRunner(&calls)

	var out, errBuf bytes.Buffer
	code := run([]string{"exec", "--store", "DE", "--project", "custom", "--", "php", "-v"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 1 {
		t.Fatalf("expected exactly 1 call, got %d: %v", len(calls), calls)
	}
	got := strings.Join(calls[0], " ")
	if !strings.Contains(got, "-p custom ") {
		t.Errorf("call = %q, want explicit --project \"custom\" to win", got)
	}
}

func flatten(calls [][]string) []string {
	var out []string
	for _, c := range calls {
		out = append(out, strings.Join(c, " "))
	}
	return out
}
