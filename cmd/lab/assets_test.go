package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSuiteDirForMount_DefaultRelativeToOutDir proves the host-side marker
// check resolves the suite checkout the exact way docker compose resolves
// the assets service's own bind-mount source: ${SUITE_DIR:-../suite},
// interpreted relative to the compose project directory — the directory
// holding the -f compose.yml file, i.e. outDir — when SUITE_DIR is unset.
func TestSuiteDirForMount_DefaultRelativeToOutDir(t *testing.T) {
	t.Setenv("SUITE_DIR", "")
	got := suiteDirForMount("/worktree/.lab")
	want := filepath.Clean("/worktree/.lab/../suite")
	if got != want {
		t.Errorf("suiteDirForMount = %q, want %q", got, want)
	}
}

// TestSuiteDirForMount_EnvOverrideAbsolute proves an absolute SUITE_DIR
// override is used verbatim, matching compose's own env-substitution
// behavior for an absolute value.
func TestSuiteDirForMount_EnvOverrideAbsolute(t *testing.T) {
	t.Setenv("SUITE_DIR", "/abs/suite")
	if got := suiteDirForMount("/worktree/.lab"); got != "/abs/suite" {
		t.Errorf("suiteDirForMount = %q, want /abs/suite", got)
	}
}

// TestSuiteDirForMount_EnvOverrideRelative proves a relative SUITE_DIR
// override is still resolved against outDir, same as the "../suite"
// default.
func TestSuiteDirForMount_EnvOverrideRelative(t *testing.T) {
	t.Setenv("SUITE_DIR", "../other-suite")
	got := suiteDirForMount("/worktree/.lab")
	want := filepath.Clean("/worktree/.lab/../other-suite")
	if got != want {
		t.Errorf("suiteDirForMount = %q, want %q", got, want)
	}
}

// TestAssetsBuilt_MarkerPresentNonEmpty proves a suite checkout with content
// in public/Yves/assets reports built.
func TestAssetsBuilt_MarkerPresentNonEmpty(t *testing.T) {
	suite := t.TempDir()
	assetsDir := filepath.Join(suite, "public", "Yves", "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app.css"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !assetsBuilt(suite) {
		t.Error("assetsBuilt = false, want true (marker directory has content)")
	}
}

// TestAssetsBuilt_MarkerMissing proves a suite checkout with no
// public/Yves/assets directory at all reports not built.
func TestAssetsBuilt_MarkerMissing(t *testing.T) {
	suite := t.TempDir()
	if assetsBuilt(suite) {
		t.Error("assetsBuilt = true, want false (no marker directory)")
	}
}

// TestAssetsBuilt_MarkerEmptyDir proves an existing-but-empty
// public/Yves/assets directory (e.g. a stale mkdir with no build output)
// still reports not built — presence alone is not enough.
func TestAssetsBuilt_MarkerEmptyDir(t *testing.T) {
	suite := t.TempDir()
	if err := os.MkdirAll(filepath.Join(suite, "public", "Yves", "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if assetsBuilt(suite) {
		t.Error("assetsBuilt = true, want false (empty marker directory)")
	}
}

// TestRun_Assets_RunsProfileBuildInvocation proves `lab assets` dispatches
// exactly the AssetsRunArgs invocation and propagates its exit code.
func TestRun_Assets_RunsProfileBuildInvocation(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"assets", "--out", tmp}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 1 {
		t.Fatalf("expected exactly 1 docker invocation, got %d: %v", len(calls), calls)
	}
	got := strings.Join(calls[0], " ")
	if !strings.Contains(got, "compose") || !strings.Contains(got, "--profile build") || !strings.Contains(got, "run --rm assets") {
		t.Errorf("call = %q, want a `docker compose --profile build run --rm assets` invocation", got)
	}
}

// TestRun_Assets_PropagatesFailure proves a failing build propagates a
// non-zero exit and names the failure on stderr.
func TestRun_Assets_PropagatesFailure(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "assets")

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"assets", "--out", tmp}, &out, &errBuf)
	if code == 0 {
		t.Fatal("expected non-zero exit when the assets build fails")
	}
	if !strings.Contains(errBuf.String(), "assets") {
		t.Errorf("expected an error naming assets, got %q", errBuf.String())
	}
}

// TestRun_Up_AssetsMarkerPresent_SkipsBuildSilently proves `lab up` does not
// re-trigger the assets build when the marker (public/Yves/assets non-empty)
// already exists — the APFS-clonefile worktree-seeding path (design) clones
// node_modules + built assets, so this is the common case after the first
// build.
func TestRun_Up_AssetsMarkerPresent_SkipsBuildSilently(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "")

	suite := t.TempDir()
	assetsDir := filepath.Join(suite, "public", "Yves", "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "app.css"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SUITE_DIR", suite)

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	// --no-broker-init: scoped to the assets first-boot trigger only.
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--no-broker-init"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	// Only the pre-existing network/front-proxy/stack-up 3 calls — no 4th
	// assets-build invocation.
	if len(calls) != 3 {
		t.Fatalf("expected exactly 3 docker invocations (marker present, no build), got %d: %v", len(calls), calls)
	}
	if strings.Contains(errBuf.String(), "no built frontend assets") {
		t.Errorf("expected no first-boot notice when the marker is present, got stderr %q", errBuf.String())
	}
}

// TestRun_Up_AssetsMarkerAbsent_TriggersBuild proves `lab up` prints a loud
// notice and runs the assets build when the marker is missing.
func TestRun_Up_AssetsMarkerAbsent_TriggersBuild(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "")

	suite := t.TempDir() // empty: no public/Yves/assets at all
	t.Setenv("SUITE_DIR", suite)

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--no-broker-init"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 4 {
		t.Fatalf("expected 4 docker invocations (3 stack + 1 assets build), got %d: %v", len(calls), calls)
	}
	got := strings.Join(calls[3], " ")
	if !strings.Contains(got, "--profile build") || !strings.Contains(got, "run --rm assets") {
		t.Errorf("calls[3] = %q, want the assets build invocation", got)
	}
	if !strings.Contains(errBuf.String(), "no built frontend assets") {
		t.Errorf("expected a loud first-boot notice on stderr, got %q", errBuf.String())
	}
}

// TestRun_Up_NoAssetsFlag_SuppressesTrigger proves --no-assets opts out of
// the first-boot check entirely, even when the marker is missing.
func TestRun_Up_NoAssetsFlag_SuppressesTrigger(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "")

	suite := t.TempDir() // empty: marker absent
	t.Setenv("SUITE_DIR", suite)

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--no-broker-init", "--no-assets"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 3 {
		t.Fatalf("expected exactly 3 docker invocations (--no-assets suppresses the build), got %d: %v", len(calls), calls)
	}
	if strings.Contains(errBuf.String(), "no built frontend assets") {
		t.Errorf("expected no first-boot notice with --no-assets, got stderr %q", errBuf.String())
	}
}

// TestRun_Up_AssetsBuildFails_HardErrors proves a failing first-boot build
// is a hard error for `up`, same treatment as broker-init.
func TestRun_Up_AssetsBuildFails_HardErrors(t *testing.T) {
	prevRunCmd := runCmd
	t.Cleanup(func() { runCmd = prevRunCmd })
	var calls [][]string
	runCmd = fakeRunCmd(&calls, "run --rm assets")

	suite := t.TempDir() // empty: marker absent
	t.Setenv("SUITE_DIR", suite)

	var out, errBuf bytes.Buffer
	tmp := t.TempDir()
	code := run([]string{"up", "--deploy", fixtureDeploy, "--out", tmp, "--no-broker-init"}, &out, &errBuf)
	if code == 0 {
		t.Fatal("expected non-zero exit when the first-boot assets build fails")
	}
	if !strings.Contains(errBuf.String(), "assets") {
		t.Errorf("expected an error naming assets, got %q", errBuf.String())
	}
}
