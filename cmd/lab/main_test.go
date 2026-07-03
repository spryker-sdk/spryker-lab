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
