package generate

import (
	"fmt"
	"os"
	"path/filepath"

	"spryker-lab/internal/deploy"
)

// Generate writes the full worktree stack into outDir: the merged
// sidecar+app+cli+worker compose file, the LAB_* reference env, the
// reconciled SPRYKER_* env (with generate-if-absent app secrets, amendment
// 3), the shared front-proxy Caddyfile, one per-endpoint app Caddyfile, the
// shared front-proxy's own compose file (proxy.compose.yml, Task 6 —
// consumed by internal/stack's FrontProxyUpArgs/FrontProxyDownArgs), the
// supercronic crontab (Task 3) the worker service mounts read-only at
// /etc/lab/crontab, and the extra MariaDB config (MariaDBCnf) the database
// sidecar mounts read-only at /etc/mysql/mariadb.conf.d/zz-lab.cnf, which
// reproduces DockerSDK's schema-compatible charset/collation/sql-mode so
// Spryker's schema installs unmodified. dataDir is threaded straight through
// to Compose — see its doc comment.
// useDataVolumes (set only by `lab snapshot build` via LAB_DATA_VOLUMES) backs
// the four data-dir sidecars onto fast native Docker volumes instead of host
// bind mounts for a golden BUILD — see dataDirMount. It is false for every
// normal/seeded `up`, which keeps the host bind DataDirStoreKeys' snapshot
// contract needs.
func Generate(c *deploy.Config, outDir, dataDir string, useDataVolumes bool) error {
	compose, err := Compose(c, dataDir, useDataVolumes)
	if err != nil {
		return err
	}
	proxyCompose, err := ProxyCompose()
	if err != nil {
		return fmt.Errorf("proxy compose: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(outDir, "env"), 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Join(outDir, "caddy"), 0o755); err != nil {
		return err
	}

	// env/spryker.env carries BOTH SprykerEnv's pure, golden-tested shared
	// lines AND the per-worktree app secrets. EnsureAppSecrets must read the
	// path BEFORE it's overwritten below, so a re-run of Generate() reuses
	// (never rotates) secrets already persisted from a prior run.
	sprykerEnvPath := filepath.Join(outDir, "env", "spryker.env")
	secrets, err := EnsureAppSecrets(sprykerEnvPath)
	if err != nil {
		return fmt.Errorf("ensure app secrets: %w", err)
	}
	sprykerEnv := SprykerEnv(c) + secrets.Env()

	writes := []struct {
		path string
		data []byte
		mode os.FileMode
	}{
		{filepath.Join(outDir, "compose.yml"), compose, 0o644},
		{filepath.Join(outDir, "env", "app.env"), []byte(Env(c)), 0o644},
		// env/spryker.env carries generated crypto secrets + DB creds, so it
		// gets a tighter mode than the other, non-sensitive emitted files.
		{sprykerEnvPath, []byte(sprykerEnv), 0o600},
		{filepath.Join(outDir, "Caddyfile"), []byte(Caddyfile(c)), 0o644},
		{filepath.Join(outDir, "proxy.compose.yml"), []byte(proxyCompose), 0o644},
		{filepath.Join(outDir, "crontab"), []byte(Crontab(c, DefaultCronJobs)), 0o644},
		{filepath.Join(outDir, "mariadb.cnf"), []byte(MariaDBCnf()), 0o644},
		// Phase 2 consolidation: ONE app Caddyfile with a host-matched handle
		// block per endpoint, mounted into the single app service — replaces
		// the per-endpoint caddy/<slug>.Caddyfile files.
		{filepath.Join(outDir, "caddy", "app.Caddyfile"), []byte(AppCaddyfile(c)), 0o644},
	}
	for _, w := range writes {
		if err := os.WriteFile(w.path, w.data, w.mode); err != nil {
			return fmt.Errorf("write %s: %w", w.path, err)
		}
	}
	return nil
}
