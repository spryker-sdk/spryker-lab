package generate

import "spryker-lab/internal/deploy"

// Caddyfile emits the front-proxy skeleton. Per-endpoint reverse-proxy routes
// (hostname -> app container) are generated in Phase 1c once the app service
// exists; here we emit a valid global block so the file is usable immediately.
func Caddyfile(c *deploy.Config) string {
	return "{\n\tlocal_certs\n}\n\n# Per-endpoint routes are generated in Phase 1c (hostname -> app container).\n"
}
