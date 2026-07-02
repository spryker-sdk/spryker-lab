package generate

import (
	"fmt"
	"os"
	"path/filepath"

	"spryker-lab/internal/deploy"
)

// Generate writes the compose file, the env file, and the Caddyfile into outDir.
func Generate(c *deploy.Config, outDir string) error {
	compose, err := Compose(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(outDir, "env"), 0o755); err != nil {
		return err
	}
	writes := []struct {
		path string
		data []byte
	}{
		{filepath.Join(outDir, "compose.yml"), compose},
		{filepath.Join(outDir, "env", "app.env"), []byte(Env(c))},
		{filepath.Join(outDir, "Caddyfile"), []byte(Caddyfile(c))},
	}
	for _, w := range writes {
		if err := os.WriteFile(w.path, w.data, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", w.path, err)
		}
	}
	return nil
}
