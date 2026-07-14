package generate

import (
	"fmt"
	"strings"

	"spryker-lab/internal/deploy"
)

// AppCaddyfile is the single app service's config, mounted read-only at
// /etc/frankenphp/Caddyfile (Phase 2 consolidation). ONE FrankenPHP process
// serves every entry-point: each endpoint becomes a host-matched handle block
// on the same :80 server, selecting that endpoint's front-controller document
// root. This works because the suite's front controllers define APPLICATION
// themselves (public/<App>/index.php: `define('APPLICATION', 'YVES')`) — the
// per-app env vars the one-container-per-app topology carried were vestigial
// (verified: no suite consumer of SPRYKER_SERVED_HOST or getenv('APPLICATION')).
//
// Each block matches TWO hostnames: the public endpoint host (traffic arriving
// via the front-proxy, which preserves the Host header) and the endpoint's
// compose-internal service slug (inter-app traffic — SPRYKER_ZED_HOST et al.
// still carry the old per-app slugs, which the app service now claims as
// network aliases; a client dialing http://app-backend-gateway-eu:80 sends
// exactly that as its Host header).
//
// The /lab-health handle MUST come first and MUST NOT touch PHP: it answers
// a static 200 from the body baked into the app image at
// /app-health/lab-health. The compose healthcheck curls exactly this path,
// and the front-controller handles below answer 500 until the shared
// datastores (database/search/broker/...) are seeded — without this static
// route first, the app service would stay unhealthy and `up --wait` would
// wedge forever.
func AppCaddyfile(c *deploy.Config) string {
	var b strings.Builder
	b.WriteString("{\n\tauto_https off\n\tfrankenphp\n}\n\n")
	b.WriteString(":80 {\n")
	b.WriteString("\thandle /lab-health {\n")
	b.WriteString("\t\troot * /app-health\n")
	b.WriteString("\t\tfile_server\n")
	b.WriteString("\t\theader Content-Type text/plain\n")
	b.WriteString("\t}\n")
	for _, ep := range c.Endpoints() {
		slug := serviceSlug(ep.Host)
		fmt.Fprintf(&b, "\n\t@%s host %s %s\n", slug, ep.Host, slug)
		fmt.Fprintf(&b, "\thandle @%s {\n", slug)
		fmt.Fprintf(&b, "\t\troot * %s/public/%s\n", SuiteMountPath, ep.EntryPoint)
		b.WriteString("\t\tphp_server\n")
		b.WriteString("\t}\n")
	}
	b.WriteString("}\n")
	return b.String()
}

// ProxyRoutes is the shared front-proxy config loaded by the stock
// caddy:2-alpine proxy at /etc/caddy/Caddyfile: a `{ local_certs }` global
// block for per-host local-CA TLS, then one hostname site block per endpoint,
// all reverse-proxying to the single app service (plain-http upstream on the
// compose network; https served to the browser). Caddy's reverse_proxy
// preserves the incoming Host header, which is what the app service's
// host-matched handle blocks (AppCaddyfile) route on. Endpoints() is already
// sorted by Host, so this is deterministic without a separate sort here.
func ProxyRoutes(c *deploy.Config) string {
	var b strings.Builder
	b.WriteString("{\n\tlocal_certs\n}\n")
	for _, ep := range c.Endpoints() {
		fmt.Fprintf(&b, "\n%s {\n\treverse_proxy app:80\n}\n", ep.Host)
	}
	return b.String()
}

// Caddyfile keeps the Phase-1a name working: the generator's top-level
// Caddyfile artifact IS the shared front-proxy routes.
func Caddyfile(c *deploy.Config) string {
	return ProxyRoutes(c)
}
