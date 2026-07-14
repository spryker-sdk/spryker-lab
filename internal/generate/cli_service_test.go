package generate

import (
	"testing"

	"gopkg.in/yaml.v3"

	"spryker-lab/internal/deploy"
)

func TestCompose_IncludesCliService(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	out, err := Compose(c, "/tmp/lab-data", false)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	var parsed struct {
		Services map[string]struct {
			Image       string            `yaml:"image"`
			Command     []string          `yaml:"command"`
			WorkingDir  string            `yaml:"working_dir"`
			EnvFile     []string          `yaml:"env_file"`
			Networks    map[string]any    `yaml:"networks"`
			Environment map[string]string `yaml:"environment"`
			DependsOn   []string          `yaml:"depends_on"`
			Volumes     []string          `yaml:"volumes"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("emitted compose not valid YAML: %v", err)
	}
	cli, ok := parsed.Services["cli"]
	if !ok {
		t.Fatal("compose missing cli service")
	}
	if cli.Image != AppImage {
		t.Errorf("cli.Image = %q, want AppImage %q", cli.Image, AppImage)
	}
	if len(cli.Command) != 2 || cli.Command[0] != "sleep" || cli.Command[1] != "infinity" {
		t.Errorf("cli.Command = %v, want [sleep infinity]", cli.Command)
	}
	if cli.WorkingDir != "/data" {
		t.Errorf("cli.WorkingDir = %q, want /data (the suite mount — amendment 1)", cli.WorkingDir)
	}
	// Env must be the reconciled SPRYKER_* contract (inline map from SprykerEnv or
	// env/spryker.env) — never app.env, whose LAB_* keys Spryker does not read.
	if len(cli.Environment) == 0 {
		t.Error("cli.Environment is empty, want reconciled SPRYKER_* env")
	}
	// Check that cli has the shared SPRYKER_DB_HOST which is in the reconciled env
	if cli.Environment["SPRYKER_DB_HOST"] != "database" {
		t.Errorf("cli.Environment[SPRYKER_DB_HOST] = %q, want database (shared reconciled env)", cli.Environment["SPRYKER_DB_HOST"])
	}
	// `docker compose exec` inherits only the container env, not a login
	// shell, so the suite's ~45 vendor/bin binaries (console, codecept,
	// spryker-ci, glue, ...) never resolve unless PATH prepends vendor/bin
	// (smoke finding, Task 8).
	wantPath := "/data/vendor/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	if cli.Environment["PATH"] != wantPath {
		t.Errorf("cli.Environment[PATH] = %q, want %q", cli.Environment["PATH"], wantPath)
	}
	// PHP's 128M default (unset -> the app image's 512M default) is too small
	// for console codegen like transfer:generate; the cli service lifts it to
	// unlimited (smoke finding, Task 8).
	if cli.Environment["LAB_PHP_MEMORY_LIMIT"] != "-1" {
		t.Errorf("cli.Environment[LAB_PHP_MEMORY_LIMIT] = %q, want -1 (unlimited for codegen)", cli.Environment["LAB_PHP_MEMORY_LIMIT"])
	}
	// Verify suite mount at /data
	if len(cli.Volumes) == 0 {
		t.Fatal("cli.Volumes is empty, want ${SUITE_DIR:-../suite}:/data")
	}
	found := false
	for _, vol := range cli.Volumes {
		if vol == "${SUITE_DIR:-../suite}:/data" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("cli.Volumes = %v, want to include ${SUITE_DIR:-../suite}:/data", cli.Volumes)
	}
	// Verify depends_on the datastores
	expectedDeps := map[string]bool{
		"database":        true,
		"session":         true,
		"key_value_store": true,
		"broker":          true,
		"search":          true,
		"mail":            true,
	}
	if len(cli.DependsOn) != 6 {
		t.Errorf("cli.DependsOn = %v, want 6 dependencies", cli.DependsOn)
	}
	for _, dep := range cli.DependsOn {
		if !expectedDeps[dep] {
			t.Errorf("cli.DependsOn has unexpected %q", dep)
		}
	}
}
