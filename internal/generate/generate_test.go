package generate

import (
	"os"
	"path/filepath"
	"strings"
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
	if err := Generate(c, out, "/tmp/lab-data"); err != nil {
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

func TestGenerate_WritesFullStack(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	out := t.TempDir()
	if err := Generate(c, out, "/tmp/lab-data"); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	for _, rel := range []string{
		"compose.yml", "Caddyfile", "env/app.env", "env/spryker.env", "proxy.compose.yml",
		"caddy/app-yves-eu.Caddyfile", "caddy/app-backend-api-eu.Caddyfile", "crontab", "mariadb.cnf",
	} {
		if _, err := os.Stat(filepath.Join(out, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}

	// mariadb.cnf must carry the schema-compat settings the database
	// service's compose volume mount (compose.go) depends on being present
	// on disk at generate time.
	mariadbCnf, err := os.ReadFile(filepath.Join(out, "mariadb.cnf"))
	if err != nil {
		t.Fatalf("read mariadb.cnf: %v", err)
	}
	if !strings.Contains(string(mariadbCnf), "character-set-server=utf8") {
		t.Errorf("mariadb.cnf missing schema-compat charset setting:\n%s", mariadbCnf)
	}
	// The crontab must contain the default scheduler allowlist, so the
	// worker's supercronic actually has jobs to fire.
	crontab, err := os.ReadFile(filepath.Join(out, "crontab"))
	if err != nil {
		t.Fatalf("read crontab: %v", err)
	}
	for _, want := range []string{"oms:check-condition", "oms:check-timeout"} {
		if !strings.Contains(string(crontab), want) {
			t.Errorf("crontab missing job %q:\n%s", want, crontab)
		}
	}
	b, _ := os.ReadFile(filepath.Join(out, "compose.yml"))
	var parsed struct {
		Services map[string]any `yaml:"services"`
		Networks map[string]any `yaml:"networks"`
	}
	if err := yaml.Unmarshal(b, &parsed); err != nil {
		t.Fatalf("emitted compose not valid YAML: %v", err)
	}
	// 6 sidecars + 9 app + cli + worker + assets (Task 4) = 18.
	if len(parsed.Services) != 18 {
		t.Errorf("compose has %d services, want 18", len(parsed.Services))
	}
	for _, svc := range []string{"database", "app-yves-eu", "app-backoffice-eu", "cli"} {
		if _, ok := parsed.Services[svc]; !ok {
			t.Errorf("compose missing service %q", svc)
		}
	}
	if _, ok := parsed.Networks["default"]; !ok {
		t.Errorf("compose missing networks.default")
	}
	if _, ok := parsed.Networks["lab-shared"]; !ok {
		t.Errorf("compose missing networks.lab-shared")
	}

	// Every registry-backed image in the emitted compose file must be pinned
	// (amendment 6). AppImage (app-* + cli) is a local-only, never-pushed
	// image: it has no registry digest to pin to, so it's expected to carry
	// the plain tag unchanged (see images.go's parseDigestInspectOutput).
	var svcOut struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(b, &svcOut); err != nil {
		t.Fatalf("re-parse compose: %v", err)
	}
	for name, svc := range svcOut.Services {
		if name == "cli" || name == "worker" || strings.HasPrefix(name, "app-") {
			if svc.Image != AppImage {
				t.Errorf("service %q image %q, want plain %q (local-only image)", name, svc.Image, AppImage)
			}
			continue
		}
		if !strings.Contains(svc.Image, "@sha256:") {
			t.Errorf("service %q image %q is not digest-pinned", name, svc.Image)
		}
	}

	// env/spryker.env must carry both the reconciled shared env AND the
	// generated app secrets (controller-mandated merge).
	sprykerEnvPath := filepath.Join(out, "env", "spryker.env")
	envBytes, err := os.ReadFile(sprykerEnvPath)
	if err != nil {
		t.Fatalf("read spryker.env: %v", err)
	}
	env := string(envBytes)
	for _, want := range []string{"APPLICATION_ENV=docker.dev", "SPRYKER_ZED_REQUEST_TOKEN="} {
		if !strings.Contains(env, want) {
			t.Errorf("spryker.env missing %q", want)
		}
	}

	// env/spryker.env carries generated crypto secrets + DB creds, so it must
	// be written with a tighter mode than the other, non-sensitive emitted
	// files (world-readable is too loose even for a dev tool).
	info, err := os.Stat(sprykerEnvPath)
	if err != nil {
		t.Fatalf("stat spryker.env: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("spryker.env mode = %o, want 0600", got)
	}
}

// TestGenerate_SecretsStableAcrossReruns proves the generate-if-absent
// contract end-to-end through Generate(), not just EnsureAppSecrets in
// isolation: re-running Generate() against the same outDir must not rotate
// the app secrets already persisted there.
func TestGenerate_SecretsStableAcrossReruns(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	out := t.TempDir()
	if err := Generate(c, out, "/tmp/lab-data"); err != nil {
		t.Fatalf("Generate (1st): %v", err)
	}
	first, err := os.ReadFile(filepath.Join(out, "env", "spryker.env"))
	if err != nil {
		t.Fatal(err)
	}
	if err := Generate(c, out, "/tmp/lab-data"); err != nil {
		t.Fatalf("Generate (2nd): %v", err)
	}
	second, err := os.ReadFile(filepath.Join(out, "env", "spryker.env"))
	if err != nil {
		t.Fatal(err)
	}
	if string(first) != string(second) {
		t.Errorf("spryker.env changed across Generate() reruns:\n1st:\n%s\n2nd:\n%s", first, second)
	}
}
