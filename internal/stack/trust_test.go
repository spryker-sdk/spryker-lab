package stack

import (
	"runtime"
	"strings"
	"testing"
)

func TestExportCAArgs(t *testing.T) {
	a := strings.Join(ExportCAArgs(), " ")
	if !strings.Contains(a, "exec lab-front-proxy") ||
		!strings.Contains(a, "/data/caddy/pki/authorities/local/root.crt") {
		t.Errorf("ExportCAArgs = %q", a)
	}
}

func TestTrustInstallArgs(t *testing.T) {
	got, err := TrustInstallArgs("/tmp/ca.crt")
	if err != nil {
		t.Fatalf("TrustInstallArgs: %v", err)
	}
	joined := strings.Join(got, " ")
	switch runtime.GOOS {
	case "darwin":
		if !strings.Contains(joined, "add-trusted-cert") || !strings.Contains(joined, "/tmp/ca.crt") {
			t.Errorf("darwin install = %q", joined)
		}
	case "linux":
		if !strings.Contains(joined, "update-ca-certificates") && !strings.Contains(joined, "ca-certificates") {
			t.Errorf("linux install = %q", joined)
		}
	}
}
