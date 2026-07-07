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
	got, err := Compose(c, "/tmp/lab-data")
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
	got, err := Compose(c, "/tmp/lab-data")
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

// TestCompose_DataDirBindMounts proves the four datastore sidecars' data
// dirs are bound as literal absolute host paths under the caller-provided
// dataDir (Task 0 / Phase 1d contract): no runtime "${...}" interpolation,
// since the generated compose is already machine-specific via digest
// pinning and an unset var would break `docker compose exec`. The broker is
// deliberately excluded — its state is re-created by broker-init every
// `lab up`, never carried in a golden snapshot.
func TestCompose_DataDirBindMounts(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := Compose(c, "/tmp/lab-data")
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	var parsed struct {
		Services map[string]struct {
			Volumes []string `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(got, &parsed); err != nil {
		t.Fatalf("emitted compose not valid YAML: %v", err)
	}
	want := map[string]string{
		"database":        "/tmp/lab-data/db:/var/lib/mysql",
		"session":         "/tmp/lab-data/session:/data",
		"key_value_store": "/tmp/lab-data/key_value_store:/data",
		"search":          "/tmp/lab-data/os:/usr/share/opensearch/data",
	}
	for svc, vol := range want {
		found := false
		for _, v := range parsed.Services[svc].Volumes {
			if v == vol {
				found = true
			}
		}
		if !found {
			t.Errorf("service %q volumes = %v, want to include %q", svc, parsed.Services[svc].Volumes, vol)
		}
	}
	for _, v := range parsed.Services["broker"].Volumes {
		if strings.HasPrefix(v, "/tmp/lab-data/") {
			t.Errorf("broker unexpectedly has a dataDir bind mount: %v", parsed.Services["broker"].Volumes)
		}
	}
}

// TestCompose_DatabaseMariaDBCnfMount proves the database sidecar mounts the
// generated mariadb.cnf (schema-compat + bulk-import settings, mariadb.go)
// read-only at the mariadb.conf.d path the image auto-includes, using the
// same out-dir-relative form the per-app Caddyfiles and the crontab use
// (Generate() writes mariadb.cnf alongside compose.yml).
func TestCompose_DatabaseMariaDBCnfMount(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := Compose(c, "/tmp/lab-data")
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	var parsed struct {
		Services map[string]struct {
			Volumes []string `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(got, &parsed); err != nil {
		t.Fatalf("emitted compose not valid YAML: %v", err)
	}
	want := "./mariadb.cnf:/etc/mysql/mariadb.conf.d/zz-lab.cnf:ro"
	found := false
	for _, v := range parsed.Services["database"].Volumes {
		if v == want {
			found = true
		}
	}
	if !found {
		t.Errorf("database volumes = %v, want to include %q", parsed.Services["database"].Volumes, want)
	}
}

// TestCompose_OpenSearchHeapExplicit512m proves amendment 10: the golden
// build/seeded boot must set the OpenSearch JVM heap deliberately (512m,
// the starting point pending measurement evidence) rather than leaving the
// prior 256m placeholder.
func TestCompose_OpenSearchHeapExplicit512m(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got, err := Compose(c, "/tmp/lab-data")
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	var parsed struct {
		Services map[string]struct {
			Environment map[string]string `yaml:"environment"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(got, &parsed); err != nil {
		t.Fatalf("emitted compose not valid YAML: %v", err)
	}
	want := "-Xms512m -Xmx512m"
	if got := parsed.Services["search"].Environment["OPENSEARCH_JAVA_OPTS"]; got != want {
		t.Errorf("search OPENSEARCH_JAVA_OPTS = %q, want %q", got, want)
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
	if _, err := Compose(c, "/tmp/lab-data"); err == nil {
		t.Fatal("expected error, got nil")
	} else if !strings.Contains(err.Error(), BrokerImage) {
		t.Errorf("error %q does not name the missing image %q", err, BrokerImage)
	}
}
