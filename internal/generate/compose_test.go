package generate

import (
	"flag"
	"os"
	"testing"

	"spryker-lab/internal/deploy"
)

var update = flag.Bool("update", false, "update golden files")

func TestCompose_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := Compose(c)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	golden := "testdata/compose.golden.yml"
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if string(got) != string(want) {
		t.Errorf("compose mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}
