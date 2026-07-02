package main

import (
	"bytes"
	"strings"
	"testing"
)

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
