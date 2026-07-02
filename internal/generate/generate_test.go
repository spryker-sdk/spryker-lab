package generate

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"

	"spryker-lab/internal/deploy"
)

func TestGenerate_WritesValidFiles(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	out := t.TempDir()
	if err := Generate(c, out); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, rel := range []string{"compose.yml", "env/app.env", "Caddyfile"} {
		if _, err := os.Stat(filepath.Join(out, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
	// compose.yml must be valid YAML with a services map.
	b, err := os.ReadFile(filepath.Join(out, "compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Services map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("emitted compose is not valid YAML: %v", err)
	}
	for _, svc := range []string{"database", "session", "key_value_store", "broker", "search", "mail"} {
		if _, ok := parsed.Services[svc]; !ok {
			t.Errorf("compose missing service %q", svc)
		}
	}
}
