package generate

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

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

// TestCompose_AssetsServiceMergedAndPinned proves the Task 4 builder service
// is merged into the same map pinImages walks (Compose merges sidecars +
// AppServices + the assets service before pinning, so node:24 gets the same
// digest-pinning treatment as every other emitted image — amendment 6 — with
// no special-casing needed).
func TestCompose_AssetsServiceMergedAndPinned(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := Compose(c)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	var parsed struct {
		Services map[string]struct {
			Image    string   `yaml:"image"`
			Profiles []string `yaml:"profiles"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(got, &parsed); err != nil {
		t.Fatalf("emitted compose not valid YAML: %v", err)
	}
	assets, ok := parsed.Services["assets"]
	if !ok {
		t.Fatalf("compose missing assets service:\n%s", got)
	}
	if !strings.Contains(assets.Image, "@sha256:") {
		t.Errorf("assets image %q is not digest-pinned", assets.Image)
	}
	if len(assets.Profiles) != 1 || assets.Profiles[0] != "build" {
		t.Errorf("assets profiles = %v, want [build]", assets.Profiles)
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
