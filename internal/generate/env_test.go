package generate

import (
	"os"
	"strings"
	"testing"

	"spryker-lab/internal/deploy"
)

func TestEnv_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := Env(c)
	// Spot-check the load-bearing lines regardless of golden.
	for _, want := range []string{
		"LAB_DB_HOST=database",
		"LAB_DB_DATABASE=eu-docker",
		"LAB_SESSION_HOST=session",
		"LAB_KEY_VALUE_STORE_HOST=key_value_store",
		"LAB_BROKER_HOST=broker",
		"LAB_BROKER_API_PORT=15672",
		"LAB_MAIL_HOST=mail",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("env missing %q\n%s", want, got)
		}
	}
	golden := "testdata/app.env.golden"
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
		t.Errorf("env mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
