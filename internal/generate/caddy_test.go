package generate

import (
	"os"
	"strings"
	"testing"

	"spryker-lab/internal/deploy"
)

func TestCaddyfile_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := Caddyfile(c)
	if !strings.Contains(got, "local_certs") {
		t.Errorf("Caddyfile missing local_certs:\n%s", got)
	}
	golden := "testdata/Caddyfile.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if got != string(want) {
		t.Errorf("Caddyfile mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
