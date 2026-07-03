package main

import (
	"bytes"
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"

	"spryker-lab/internal/generate"
	"spryker-lab/internal/stack"
)

// TestMain stubs generate.ResolveImageDigest package-wide before any test in
// this binary runs: TestRun_GenerateOK_ReportsPaths exercises `run(...)`
// end-to-end through generate.Generate, which pins every compose image via
// that var. Without this stub the test would shell out to a real docker
// daemon (forbidden in `go test`) and fail on any host/CI runner missing the
// exact images. A custom TestMain bypasses the testing package's automatic
// flag parsing, so it must call flag.Parse itself.
func TestMain(m *testing.M) {
	flag.Parse()
	generate.ResolveImageDigest = func(ref string) (string, error) {
		sum := sha256.Sum256([]byte(ref))
		name, _, _ := strings.Cut(ref, ":")
		return fmt.Sprintf("%s@sha256:%x", name, sum), nil
	}
	os.Exit(m.Run())
}

func TestRun_NoArgs_PrintsUsageAndFails(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run(nil, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit for no args, got 0")
	}
	if !strings.Contains(errBuf.String(), "usage:") {
		t.Fatalf("expected usage on stderr, got %q", errBuf.String())
	}
}

func TestRun_GenerateMissingDeploy_Fails(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"generate"}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit when --deploy missing")
	}
	if !strings.Contains(errBuf.String(), "--deploy") {
		t.Fatalf("expected --deploy in error, got %q", errBuf.String())
	}
}

func TestRun_GenerateOK_ReportsPaths(t *testing.T) {
	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"generate", "--deploy", "../../internal/deploy/testdata/deploy.dev.yml", "--out", tmp}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "generated") {
		t.Fatalf("expected success message, got %q", out.String())
	}
}

// fakeRunCmd returns a recorder that appends every invocation's full argv
// (command name + args) and, unless the arg vector matches match, succeeds.
// match == "" records but never fails.
func fakeRunCmd(calls *[][]string, failMatch string) execer {
	return func(name string, args ...string) error {
		call := append([]string{name}, args...)
		*calls = append(*calls, call)
		if failMatch != "" && strings.Contains(strings.Join(call, " "), failMatch) {
			return fmt.Errorf("simulated failure for %v", call)
		}
		return nil
	}
}

func TestRun_UpMissingDeploy_Fails(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"up"}, &out, &errBuf); code == 0 {
		t.Fatalf("expected non-zero when --deploy missing")
	}
	if !strings.Contains(errBuf.String(), "--deploy") {
		t.Fatalf("expected --deploy error, got %q", errBuf.String())
	}
}

// TestRun_Up_RunsNetworkCreateThenFrontProxyThenStackUp proves `lab up`'s
// exact command sequence (amendment 2's ordering: network create-if-absent,
// then the shared front-proxy, then the worktree stack) without ever
// touching a real Docker daemon.
func TestRun_Up_RunsNetworkCreateThenFrontProxyThenStackUp(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", "../../internal/deploy/testdata/deploy.dev.yml", "--out", tmp}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 3 {
		t.Fatalf("expected 3 docker invocations (network create, front-proxy up, stack up), got %d: %v", len(calls), calls)
	}
	if got := strings.Join(calls[0], " "); got != "docker network create "+stack.SharedNetwork {
		t.Errorf("call[0] = %q, want network create", got)
	}
	if got := strings.Join(calls[1], " "); !strings.Contains(got, "lab-front-proxy") || !strings.Contains(got, "up -d") {
		t.Errorf("call[1] = %q, want front-proxy compose up -d", got)
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	wantProject := stack.ProjectName(wd)
	if got := strings.Join(calls[2], " "); !strings.Contains(got, "-p "+wantProject) || !strings.Contains(got, "up -d --wait") {
		t.Errorf("call[2] = %q, want stack up for project %s", got, wantProject)
	}
	if !strings.Contains(out.String(), "lab up: project "+wantProject) {
		t.Errorf("expected up summary naming project %s, got %q", wantProject, out.String())
	}
}

// TestRun_Up_NetworkCreateFails_StillProceeds pins the deliberate swallow:
// a failing `docker network create` (e.g. the expected "already exists"
// from a prior `lab up` — indistinguishable from any other failure through
// the execer, which carries no structured error reason) must not abort
// `lab up`; the front-proxy and worktree stack still come up in order and
// the command exits 0. A genuinely broken network state surfaces at the
// compose-up step instead.
func TestRun_Up_NetworkCreateFails_StillProceeds(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "network create")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", "../../internal/deploy/testdata/deploy.dev.yml", "--out", tmp}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0 despite network-create failure, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 3 {
		t.Fatalf("expected all 3 docker invocations, got %d: %v", len(calls), calls)
	}
	if got := strings.Join(calls[0], " "); got != "docker network create "+stack.SharedNetwork {
		t.Errorf("call[0] = %q, want network create", got)
	}
	if got := strings.Join(calls[1], " "); !strings.Contains(got, "lab-front-proxy") || !strings.Contains(got, "up -d") {
		t.Errorf("call[1] = %q, want front-proxy compose up -d", got)
	}
	if got := strings.Join(calls[2], " "); !strings.Contains(got, "up -d --wait") {
		t.Errorf("call[2] = %q, want stack up", got)
	}
}

// TestRun_Up_FrontProxyFails_StopsBeforeStackUp proves error propagation:
// when the shared front-proxy fails to come up, `lab up` must report the
// error and must NOT proceed to bring up the worktree stack.
func TestRun_Up_FrontProxyFails_StopsBeforeStackUp(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "lab-front-proxy")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", "../../internal/deploy/testdata/deploy.dev.yml", "--out", tmp}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit when front-proxy up fails")
	}
	if len(calls) != 2 {
		t.Fatalf("expected exactly 2 calls (network create, front-proxy up) before bailing, got %d: %v", len(calls), calls)
	}
	if !strings.Contains(errBuf.String(), "front-proxy up") {
		t.Errorf("expected a front-proxy up error, got %q", errBuf.String())
	}
}

// TestRun_Up_StackUpFails_Propagates covers the second failure point: the
// network and front-proxy succeed, but the worktree stack's own `up` fails.
func TestRun_Up_StackUpFails_Propagates(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "up -d --wait")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", "../../internal/deploy/testdata/deploy.dev.yml", "--out", tmp}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit when stack up fails")
	}
	if len(calls) != 3 {
		t.Fatalf("expected all 3 calls to have been attempted, got %d: %v", len(calls), calls)
	}
	if !strings.Contains(errBuf.String(), "stack up") {
		t.Errorf("expected a stack up error, got %q", errBuf.String())
	}
}

// TestRun_Down_RunsStackDownOnly proves `lab down` (no flags) only tears
// down the worktree's own stack and leaves the shared front-proxy running.
func TestRun_Down_RunsStackDownOnly(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"down", "--out", tmp}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 1 {
		t.Fatalf("expected exactly 1 docker invocation (stack down), got %d: %v", len(calls), calls)
	}
	got := strings.Join(calls[0], " ")
	if !strings.Contains(got, "down") || strings.Contains(got, "lab-front-proxy") {
		t.Errorf("call[0] = %q, want a plain stack down that never touches the front-proxy", got)
	}
	if !strings.Contains(out.String(), "front-proxy left running") {
		t.Errorf("expected a left-running message, got %q", out.String())
	}
}

// TestRun_DownProxy_AlsoStopsFrontProxy proves `--proxy` additionally tears
// down the shared front-proxy, after the worktree stack.
func TestRun_DownProxy_AlsoStopsFrontProxy(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"down", "--out", tmp, "--proxy"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 2 {
		t.Fatalf("expected 2 docker invocations (stack down, front-proxy down), got %d: %v", len(calls), calls)
	}
	if got := strings.Join(calls[1], " "); !strings.Contains(got, "lab-front-proxy") || !strings.Contains(got, "down") {
		t.Errorf("call[1] = %q, want front-proxy compose down", got)
	}
	if !strings.Contains(out.String(), "stack and shared front-proxy stopped") {
		t.Errorf("expected a stopped-both message, got %q", out.String())
	}
}

func TestRun_Down_StackDownError_Propagates(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	runCmd = fakeRunCmd(new([][]string), "down")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"down", "--out", tmp}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit on stack down error")
	}
	if !strings.Contains(errBuf.String(), "stack down") {
		t.Errorf("expected a stack down error, got %q", errBuf.String())
	}
}

func TestRun_UnknownCommand_Fails(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"frobnicate"}, &out, &errBuf); code == 0 {
		t.Fatalf("expected non-zero exit for an unknown command")
	}
	if !strings.Contains(errBuf.String(), "unknown command") {
		t.Fatalf("expected unknown-command error, got %q", errBuf.String())
	}
}
