package generate

import (
	"fmt"
	"strings"

	"spryker-lab/internal/deploy"
)

// AppCaddyfile is the per-endpoint config mounted read-only at
// /etc/frankenphp/Caddyfile in that endpoint's app service (Task 3). It
// serves that endpoint's front controller over plain http on :80 — the
// shared front-proxy (ProxyRoutes) terminates TLS, so auto_https is off
// here. Mirrors the proven Phase-0 front-controller spike.
//
// The /lab-health handle MUST come first and MUST NOT touch PHP: it answers
// a static 200 from the body baked into the app image at
// /app-health/lab-health. Task 3's compose healthcheck curls exactly this
// path, and the front-controller handle below answers 500 until the shared
// datastores (database/search/broker/...) are seeded — without this static
// route first, every app service would stay unhealthy and `up --wait` would
// wedge forever.
func AppCaddyfile(ep deploy.Endpoint) string {
	var b strings.Builder
	b.WriteString("{\n\tauto_https off\n\tfrankenphp\n}\n\n")
	b.WriteString(":80 {\n")
	b.WriteString("\thandle /lab-health {\n")
	b.WriteString("\t\troot * /app-health\n")
	b.WriteString("\t\tfile_server\n")
	b.WriteString("\t\theader Content-Type text/plain\n")
	b.WriteString("\t}\n\n")
	b.WriteString("\thandle {\n")
	fmt.Fprintf(&b, "\t\troot * /app/public/%s\n", ep.EntryPoint)
	b.WriteString("\t\tphp_server\n")
	b.WriteString("\t}\n")
	b.WriteString("}\n")
	return b.String()
}

// ProxyRoutes is the shared front-proxy config loaded by the stock
// caddy:2-alpine proxy at /etc/caddy/Caddyfile: a `{ local_certs }` global
// block for per-host local-CA TLS, then one hostname -> app-service
// reverse_proxy site block per endpoint (plain-http upstream on the compose
// network; https served to the browser). Endpoints() is already sorted by
// Host, so this is deterministic without a separate sort here. Mirrors the
// proven Phase-0 proxy spike.
func ProxyRoutes(c *deploy.Config) string {
	var b strings.Builder
	b.WriteString("{\n\tlocal_certs\n}\n")
	for _, ep := range c.Endpoints() {
		fmt.Fprintf(&b, "\n%s {\n\treverse_proxy %s:80\n}\n", ep.Host, serviceSlug(ep.Host))
	}
	return b.String()
}

// Caddyfile keeps the Phase-1a name working: the generator's top-level
// Caddyfile artifact IS the shared front-proxy routes now that the
// per-endpoint app services (Task 3) exist to route to.
func Caddyfile(c *deploy.Config) string {
	return ProxyRoutes(c)
}
