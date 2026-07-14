package main

import (
	"bytes"
	"crypto/sha256"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"spryker-lab/internal/generate"
	"spryker-lab/internal/snapshot"
	"spryker-lab/internal/stack"
)

// TestMain stubs generate.ResolveImageDigest package-wide before any test in
// this binary runs: TestRun_GenerateOK_ReportsPaths exercises `run(...)`
// end-to-end through generate.Generate, which pins every compose image via
// that var. Without this stub the test would shell out to a real docker
// daemon (forbidden in `go test`) and fail on any host/CI runner missing the
// exact images. A custom TestMain bypasses the testing package's automatic
// flag parsing, so it must call flag.Parse itself.
//
// It also pins LAB_DATA_DIR to a scratch dir for the whole binary: labDataDir
// falls back to $HOME/.lab/data/<project> when unset, and `lab up` then
// os.MkdirAlls the four datastore subdirectories under it (Task 0) — without
// this override, every `run([]string{"up", ...})` in this package's tests
// would create real directories under the developer's actual $HOME.
// Individual tests that care about labDataDir's own resolution (env override
// vs default) use t.Setenv to shadow this for just that test.
func TestMain(m *testing.M) {
	flag.Parse()
	generate.ResolveImageDigest = func(ref string) (string, error) {
		sum := sha256.Sum256([]byte(ref))
		name, _, _ := strings.Cut(ref, ":")
		return fmt.Sprintf("%s@sha256:%x", name, sum), nil
	}
	scratchDataDir, err := os.MkdirTemp("", "lab-data-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Setenv("LAB_DATA_DIR", scratchDataDir)
	// Same rationale as LAB_DATA_DIR above, for resolveScriptPath (seed.go):
	// seedStack/runSnapshotBuild resolve scripts/snapshot/<name> via
	// LAB_SCRIPTS_DIR first, and go test's cwd is this package directory
	// (cmd/lab), not the repo root, so the documented cwd-relative fallback
	// would never find the real scripts here. The stubs these dummy files
	// back (runSeedRestore, and runSnapshotBuild's own pipeline is never
	// exercised end-to-end in this package's tests) never actually execute
	// them, so empty placeholder files are enough — only their *presence*
	// (os.Stat) matters. Individual tests that care about resolveScriptPath's
	// own resolution order use t.Setenv to shadow this for just that test.
	scratchScriptsDir, err := os.MkdirTemp("", "lab-scripts-test")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, name := range []string{"seed-restore.sh", "build-golden.sh"} {
		if err := os.WriteFile(filepath.Join(scratchScriptsDir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	os.Setenv("LAB_SCRIPTS_DIR", scratchScriptsDir)
	// ensureAppImage (the `up` pre-step) probes the app image through the
	// dockerInspect seam; stub it binary-wide to "present" so no test in this
	// package shells out to a real daemon or records surprise pull calls in
	// the fakeRunCmd argv assertions. Tests exercising the pull path itself
	// override this per-test with a failing fake.
	dockerInspect = func(image string) ([]byte, error) { return []byte("[]"), nil }
	// os.Exit below skips deferred calls, so the cleanup must run inline
	// after m.Run() returns rather than via defer.
	code := m.Run()
	os.RemoveAll(scratchDataDir)
	os.RemoveAll(scratchScriptsDir)
	os.Exit(code)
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

// TestRun_GenerateDefaultDeploy_MissingFileFails mirrors the `up` case: with
// no --deploy, `generate` defaults to $SUITE_DIR/deploy.dev.yml (Phase A) and
// fails with a clear read error when that file is absent.
func TestRun_GenerateDefaultDeploy_MissingFileFails(t *testing.T) {
	t.Setenv("SUITE_DIR", t.TempDir()) // empty dir: no deploy.dev.yml inside
	var out, errBuf bytes.Buffer
	code := run([]string{"generate"}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit when the defaulted deploy file is absent")
	}
	if !strings.Contains(errBuf.String(), "deploy.dev.yml") {
		t.Fatalf("expected an error naming the defaulted deploy path, got %q", errBuf.String())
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

// TestEnsureAppImage_PresentIsNoOp: the common case — the image exists, no
// docker pull/tag runs.
func TestEnsureAppImage_PresentIsNoOp(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "")

	var out bytes.Buffer
	if err := ensureAppImage(&out); err != nil {
		t.Fatalf("ensureAppImage: %v", err)
	}
	if len(calls) != 0 {
		t.Fatalf("expected no docker invocations when image present, got %v", calls)
	}
}

// TestEnsureAppImage_MissingLocalTag_PullsPublishedAndRetags: a fresh machine
// (no locally built app image) must pull the CI-published image and retag it
// as the local tag instead of demanding the ~20-min local build.
func TestEnsureAppImage_MissingLocalTag_PullsPublishedAndRetags(t *testing.T) {
	prevInspect := dockerInspect
	t.Cleanup(func() { dockerInspect = prevInspect })
	dockerInspect = func(image string) ([]byte, error) { return nil, fmt.Errorf("not found") }
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "")

	var out bytes.Buffer
	if err := ensureAppImage(&out); err != nil {
		t.Fatalf("ensureAppImage: %v", err)
	}
	if len(calls) != 2 {
		t.Fatalf("expected pull + tag, got %v", calls)
	}
	if got := strings.Join(calls[0], " "); got != "docker pull "+generate.PublishedAppImage {
		t.Errorf("call[0] = %q, want pull of the published image", got)
	}
	if got := strings.Join(calls[1], " "); got != "docker tag "+generate.PublishedAppImage+" "+generate.AppImage {
		t.Errorf("call[1] = %q, want retag as the local tag", got)
	}
}

// TestEnsureAppImage_OverrideMissing_PullsVerbatim: an explicit LAB_APP_IMAGE
// that is absent locally is pulled as-is, never retagged.
func TestEnsureAppImage_OverrideMissing_PullsVerbatim(t *testing.T) {
	t.Setenv("LAB_APP_IMAGE", "registry.example.com/team/app:v42")
	prevInspect := dockerInspect
	t.Cleanup(func() { dockerInspect = prevInspect })
	dockerInspect = func(image string) ([]byte, error) { return nil, fmt.Errorf("not found") }
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "")

	var out bytes.Buffer
	if err := ensureAppImage(&out); err != nil {
		t.Fatalf("ensureAppImage: %v", err)
	}
	if len(calls) != 1 || strings.Join(calls[0], " ") != "docker pull registry.example.com/team/app:v42" {
		t.Fatalf("expected exactly one verbatim pull, got %v", calls)
	}
}

// TestEnsureAppImage_PullFails_NamesTheLocalBuildFallback: with no published
// image reachable (offline / not yet published), the error must tell the
// operator how to build locally.
func TestEnsureAppImage_PullFails_NamesTheLocalBuildFallback(t *testing.T) {
	prevInspect := dockerInspect
	t.Cleanup(func() { dockerInspect = prevInspect })
	dockerInspect = func(image string) ([]byte, error) { return nil, fmt.Errorf("not found") }
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "docker pull")

	var out bytes.Buffer
	err := ensureAppImage(&out)
	if err == nil {
		t.Fatal("expected error when the published-image pull fails")
	}
	if !strings.Contains(err.Error(), "docker build -t "+generate.AppImage) {
		t.Errorf("error must name the local-build fallback, got %q", err)
	}
}

// TestRun_UpDefaultDeploy_MissingFileFails proves Phase A's terse default:
// `lab up` with no --deploy falls back to $SUITE_DIR/deploy.dev.yml (rather
// than a "--deploy is required" guard), and then fails with a clear read
// error when that defaulted file is absent — reached at deploy.Parse, before
// any docker interaction.
func TestRun_UpDefaultDeploy_MissingFileFails(t *testing.T) {
	t.Setenv("SUITE_DIR", t.TempDir()) // empty dir: no deploy.dev.yml inside
	var out, errBuf bytes.Buffer
	if code := run([]string{"up"}, &out, &errBuf); code == 0 {
		t.Fatalf("expected non-zero when the defaulted deploy file is absent")
	}
	if !strings.Contains(errBuf.String(), "deploy.dev.yml") {
		t.Fatalf("expected an error naming the defaulted deploy path, got %q", errBuf.String())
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
	// --no-broker-init/--no-assets: this test is scoped to the
	// network/front-proxy/stack ordering (amendment 2); broker-init +
	// queue:setup wiring (Phase 1f Task 1) and the assets first-boot trigger
	// (Task 4) are covered by their own tests elsewhere.
	code := run([]string{"up", "--deploy", "../../internal/deploy/testdata/deploy.dev.yml", "--out", tmp, "--no-broker-init", "--no-assets"}, &out, &errBuf)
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
	// --no-broker-init/--no-assets: scoped to the network-create swallow,
	// same rationale as TestRun_Up_RunsNetworkCreateThenFrontProxyThenStackUp
	// above.
	code := run([]string{"up", "--deploy", "../../internal/deploy/testdata/deploy.dev.yml", "--out", tmp, "--no-broker-init", "--no-assets"}, &out, &errBuf)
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

// TestRun_Down_DefaultTimeout proves a plain `lab down` (no --timeout)
// threads docker compose's own default 10s shutdown grace period through to
// `-t 10`, matching docker's own default so behaviour is unchanged for
// ordinary worktree teardown.
func TestRun_Down_DefaultTimeout(t *testing.T) {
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
	got := strings.Join(calls[0], " ")
	if !strings.Contains(got, "down -t 10") {
		t.Errorf("call[0] = %q, want default \"down -t 10\"", got)
	}
}

// TestRun_DownTimeout_Threads proves an explicit --timeout overrides the
// default and threads through to `docker compose down -t <n>` — the flag
// Phase 1d's golden-snapshot build script (build-golden.sh) relies on to
// quiesce a multi-GB OpenSearch index before snapshotting the physical data
// dirs.
func TestRun_DownTimeout_Threads(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"down", "--out", tmp, "--timeout", "120"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	got := strings.Join(calls[0], " ")
	if !strings.Contains(got, "down -t 120") {
		t.Errorf("call[0] = %q, want \"down -t 120\"", got)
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

// fakeRunCmdOutput returns a stdout-capturing recorder for runCmdOutput: it
// appends every invocation's full argv and returns the canned bytes, unless
// the arg vector matches failMatch, in which case it errors instead.
func fakeRunCmdOutput(calls *[][]string, out []byte, failMatch string) execOutputer {
	return func(name string, args ...string) ([]byte, error) {
		call := append([]string{name}, args...)
		*calls = append(*calls, call)
		if failMatch != "" && strings.Contains(strings.Join(call, " "), failMatch) {
			return nil, fmt.Errorf("simulated failure for %v", call)
		}
		return out, nil
	}
}

const fakeCAPEM = "-----BEGIN CERTIFICATE-----\nfakefakefake\n-----END CERTIFICATE-----\n"

// TestRun_Trust_NoInstall_ExportsAndPrintsCommand_DoesNotExecute proves the
// default (no --install) path: `lab trust` exports the CA to a file and
// prints the install command for the user to run themselves, but never
// executes it — no silent sudo, ever.
func TestRun_Trust_NoInstall_ExportsAndPrintsCommand_DoesNotExecute(t *testing.T) {
	prevOutput, prevRunCmd := runCmdOutput, runCmd
	t.Cleanup(func() { runCmdOutput, runCmd = prevOutput, prevRunCmd })
	var outputCalls, runCalls [][]string
	runCmdOutput = fakeRunCmdOutput(&outputCalls, []byte(fakeCAPEM), "")
	runCmd = fakeRunCmd(&runCalls, "")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"trust", "--out", tmp}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(outputCalls) != 1 || !strings.Contains(strings.Join(outputCalls[0], " "), "exec lab-front-proxy") {
		t.Fatalf("expected exactly 1 CA-export invocation, got %v", outputCalls)
	}
	certPath := tmp + "/caddy-local-ca.crt"
	got, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("expected exported cert at %s: %v", certPath, err)
	}
	if string(got) != fakeCAPEM {
		t.Errorf("exported cert = %q, want %q", got, fakeCAPEM)
	}
	if len(runCalls) != 0 {
		t.Errorf("expected no install command executed without --install, got %v", runCalls)
	}
	if !strings.Contains(out.String(), "Exported local CA to "+certPath) {
		t.Errorf("expected export confirmation, got %q", out.String())
	}
	if !strings.Contains(out.String(), "To trust it system-wide, run:") {
		t.Errorf("expected the install command to be printed, got %q", out.String())
	}
}

// TestRun_Trust_Install_ExportsAndExecutesInstall proves the --install path:
// the same export happens, and the install command is additionally executed
// through the fake runner (never a real docker/security/sudo call).
func TestRun_Trust_Install_ExportsAndExecutesInstall(t *testing.T) {
	prevOutput, prevRunCmd := runCmdOutput, runCmd
	t.Cleanup(func() { runCmdOutput, runCmd = prevOutput, prevRunCmd })
	var outputCalls, runCalls [][]string
	runCmdOutput = fakeRunCmdOutput(&outputCalls, []byte(fakeCAPEM), "")
	runCmd = fakeRunCmd(&runCalls, "")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"trust", "--out", tmp, "--install"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(outputCalls) != 1 {
		t.Fatalf("expected exactly 1 CA-export invocation, got %v", outputCalls)
	}
	if len(runCalls) != 1 {
		t.Fatalf("expected exactly 1 install invocation with --install, got %v", runCalls)
	}
	certPath := tmp + "/caddy-local-ca.crt"
	if !strings.Contains(strings.Join(runCalls[0], " "), certPath) {
		t.Errorf("install call = %v, want it to reference %s", runCalls[0], certPath)
	}
	if !strings.Contains(out.String(), "installed") {
		t.Errorf("expected an install confirmation, got %q", out.String())
	}
}

// TestRun_Trust_ExportFails_Propagates proves a failed CA export (e.g. the
// front-proxy isn't running) is reported and never falls through to
// printing/running an install command.
func TestRun_Trust_ExportFails_Propagates(t *testing.T) {
	prevOutput, prevRunCmd := runCmdOutput, runCmd
	t.Cleanup(func() { runCmdOutput, runCmd = prevOutput, prevRunCmd })
	var outputCalls, runCalls [][]string
	runCmdOutput = fakeRunCmdOutput(&outputCalls, nil, "exec lab-front-proxy")
	runCmd = fakeRunCmd(&runCalls, "")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"trust", "--out", tmp}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero exit when CA export fails")
	}
	if !strings.Contains(errBuf.String(), "export CA") {
		t.Errorf("expected an export CA error, got %q", errBuf.String())
	}
	if len(runCalls) != 0 {
		t.Errorf("expected no install command attempted after a failed export, got %v", runCalls)
	}
}

// TestLabDataDir_EnvOverride proves an explicit LAB_DATA_DIR always wins,
// used verbatim without consulting the cwd/project derivation at all.
func TestLabDataDir_EnvOverride(t *testing.T) {
	t.Setenv("LAB_DATA_DIR", "/custom/lab-data")
	got, err := labDataDir()
	if err != nil {
		t.Fatalf("labDataDir: %v", err)
	}
	if got != "/custom/lab-data" {
		t.Errorf("labDataDir() = %q, want /custom/lab-data", got)
	}
}

// TestLabDataDir_DefaultUnderHomeProject proves the fallback when
// LAB_DATA_DIR is unset: $HOME/.lab/data/<project>, where <project> is the
// exact stack.ProjectName(wd) the up/down/exec commands already derive from
// the worktree cwd — never a re-implementation that could drift from it.
func TestLabDataDir_DefaultUnderHomeProject(t *testing.T) {
	t.Setenv("LAB_DATA_DIR", "")
	tmpHome := t.TempDir()
	t.Setenv("HOME", tmpHome)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	want := tmpHome + "/.lab/data/" + stack.ProjectName(wd)
	got, err := labDataDir()
	if err != nil {
		t.Fatalf("labDataDir: %v", err)
	}
	if got != want {
		t.Errorf("labDataDir() = %q, want %q", got, want)
	}
}

// TestRun_Up_CreatesDataDirs proves the other half of the Task 0 contract
// this package owns: `lab up` must os.MkdirAll the four datastore
// subdirectories under the resolved data dir before compose up, since
// MariaDB/OpenSearch initialize an empty dir fine but require the dir itself
// to already exist — otherwise the bind mounts Compose now emits would make
// `docker compose up` error on a from-scratch worktree.
func TestRun_Up_CreatesDataDirs(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	runCmd = fakeRunCmd(new([][]string), "")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	dataDir := tmp + "/data"
	t.Setenv("LAB_DATA_DIR", dataDir)
	code := run([]string{"up", "--deploy", "../../internal/deploy/testdata/deploy.dev.yml", "--out", tmp + "/out", "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	for _, key := range generate.DataDirStoreKeys {
		info, err := os.Stat(dataDir + "/" + key)
		if err != nil {
			t.Errorf("expected data dir %q to exist: %v", key, err)
			continue
		}
		if !info.IsDir() {
			t.Errorf("data dir %q is not a directory", key)
		}
	}
}

func TestRun_SnapshotNoSub_Fails(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"snapshot"}, &out, &errBuf)
	if code == 0 {
		t.Fatalf("expected non-zero for bare snapshot")
	}
	if !strings.Contains(errBuf.String(), "build|list") {
		t.Fatalf("expected usage, got %q", errBuf.String())
	}
}

// TestRun_SnapshotBuild_BadFlag_Fails only exercises flag parsing: the real
// body of `snapshot build` shells out to scripts/snapshot/build-golden.sh
// (and, past that, `docker image inspect`), which this package's tests must
// never reach (no real docker/pipeline in `go test` — see the exec-family
// tests' runCmd/runExecPlan seams for why). There is no fake-pipeline seam
// for the script itself (deliberately, per the Task 6 plan — a new seam
// solely to fake the whole pipeline was rejected); the pipeline is
// integration-tested by the later controller task. So this only asserts the
// one behavior reachable before the script runs: an unparseable flag exits 2
// without ever constructing the exec.Command.
func TestRun_SnapshotBuild_BadFlag_Fails(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := run([]string{"snapshot", "build", "--nope"}, &out, &errBuf)
	if code != 2 {
		t.Fatalf("expected exit 2 for unparseable flag, got %d (stdout=%q stderr=%q)", code, out.String(), errBuf.String())
	}
}

// writeTestGolden writes a minimal valid golden-set manifest under root/version
// via LAB_GOLDEN_ROOT, so `snapshot list`/`snapshot prune` end-to-end tests
// have real sets to read without ever touching $HOME/.lab/golden.
func writeTestGolden(t *testing.T, root, version string) {
	t.Helper()
	l := snapshot.NewLayout(root)
	if err := os.MkdirAll(l.SetDir(version), 0o755); err != nil {
		t.Fatal(err)
	}
	d := "@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	imgs := map[string]string{"db": "m" + d, "session": "v" + d, "key_value_store": "v" + d, "os": "o" + d}
	if err := snapshot.WriteManifest(l, version, "mariadb", "sha", generate.SuiteMountPath, imgs, snapshot.Metrics{TotalSizeBytes: 1}); err != nil {
		t.Fatal(err)
	}
}

func TestRun_SnapshotList_EmptyRoot_PrintsNoSets(t *testing.T) {
	t.Setenv("LAB_GOLDEN_ROOT", t.TempDir())
	var out, errBuf bytes.Buffer
	code := run([]string{"snapshot", "list"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "no golden sets under") {
		t.Fatalf("expected the empty-root line, got %q", out.String())
	}
}

func TestRun_SnapshotList_RealSets_Prints(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LAB_GOLDEN_ROOT", root)
	writeTestGolden(t, root, "2026-07-01-mariadb")
	var out, errBuf bytes.Buffer
	code := run([]string{"snapshot", "list"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "2026-07-01-mariadb") || !strings.Contains(out.String(), "engine=mariadb") {
		t.Fatalf("expected the golden set line, got %q", out.String())
	}
}

func TestRun_SnapshotPrune_RemovesOlderThanKeep(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LAB_GOLDEN_ROOT", root)
	writeTestGolden(t, root, "2026-05-01-mariadb")
	writeTestGolden(t, root, "2026-07-01-mariadb")
	var out, errBuf bytes.Buffer
	code := run([]string{"snapshot", "prune", "--keep", "1"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "removed 2026-05-01-mariadb") {
		t.Fatalf("expected the removed set to be reported, got %q", out.String())
	}
	l := snapshot.NewLayout(root)
	if _, err := os.Stat(l.SetDir("2026-05-01-mariadb")); !os.IsNotExist(err) {
		t.Errorf("expected 2026-05-01-mariadb to be removed from disk")
	}
	if _, err := os.Stat(l.SetDir("2026-07-01-mariadb")); err != nil {
		t.Errorf("expected 2026-07-01-mariadb to survive: %v", err)
	}
}

// TestRun_SnapshotPrune_KeepZero_Fails proves the cmd layer surfaces the
// refuse-to-delete-everything guard as a usage error (exit 2), not a runtime
// failure (exit 1) — and never calls into PruneGolden at all.
func TestRun_SnapshotPrune_KeepZero_Fails(t *testing.T) {
	root := t.TempDir()
	t.Setenv("LAB_GOLDEN_ROOT", root)
	writeTestGolden(t, root, "2026-07-01-mariadb")
	var out, errBuf bytes.Buffer
	code := run([]string{"snapshot", "prune", "--keep", "0"}, &out, &errBuf)
	if code != 2 {
		t.Fatalf("expected exit 2, got %d (stdout=%q stderr=%q)", code, out.String(), errBuf.String())
	}
	l := snapshot.NewLayout(root)
	if _, err := os.Stat(l.SetDir("2026-07-01-mariadb")); err != nil {
		t.Errorf("expected the set to survive a refused prune: %v", err)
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
