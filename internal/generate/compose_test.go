package generate

import (
	"flag"
	"fmt"
	"os"
	"strings"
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

// TestCompose_DigestResolveError proves amendment 6's "never emit an
// unpinned ref silently" contract: if the local daemon can't resolve one of
// the emitted images, Compose must fail with an error naming that image
// rather than falling back to the bare, unpinned ref.
func TestCompose_DigestResolveError(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	prev := ResolveImageDigest
	t.Cleanup(func() { ResolveImageDigest = prev })
	ResolveImageDigest = func(ref string) (string, error) {
		if ref == BrokerImage {
			return "", fmt.Errorf("image %q not found in local docker daemon", ref)
		}
		return prev(ref)
	}
	if _, err := Compose(c); err == nil {
		t.Fatal("expected error, got nil")
	} else if !strings.Contains(err.Error(), BrokerImage) {
		t.Errorf("error %q does not name the missing image %q", err, BrokerImage)
	}
}
