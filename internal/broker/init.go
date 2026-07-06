// Package broker builds and executes the RabbitMQ/LavinMQ management-API
// calls that provision a fresh worktree stack's broker vhost, application
// user, and permissions — the one-time setup `lab up` needs before Spryker's
// own `console queue:setup` can declare queues/exchanges. Plan construction
// (InitPlan) is pure so it is golden-testable without a real broker; only
// Init (and cmd/lab's curl-argv rendering, see CurlArgs) talks to the network.
package broker

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"

	"spryker-lab/internal/deploy"
)

// Bootstrap auth: broker-init's calls authenticate as the deploy file's broker
// API user (Init/CurlArgs take the creds as parameters). RabbitMQ restricts its
// built-in "guest" account to loopback, so it can't be used to bootstrap over
// the compose network; instead the broker service boots with
// RABBITMQ_DEFAULT_USER/PASS set to these same API creds (see
// internal/generate compose.go), which creates that user as a remote-capable
// administrator on first boot. broker-init then authenticates as it to create
// the vhost and grant permissions — including PUT /api/permissions, which the
// administrator tag is required for (a management-only user 403s; live finding
// — see InitPlan). PUT on the already-existing user is idempotent.

// HTTPCall is one idempotent mgmt-API request. Path is relative (e.g.
// "/api/vhosts/eu-docker") so InitPlan stays baseURL-agnostic — Init and
// CurlArgs each supply the base URL appropriate to where they run (a
// host-published port for Init's pure http.Client path, the in-network
// "broker" service name for CurlArgs' docker-exec path).
type HTTPCall struct {
	Method string
	Path   string
	Body   string // JSON request body; "" means no body
	Desc   string // human-readable name for this call, used in error messages
}

// InitPlan builds the ordered mgmt-API calls that provision cfg's broker
// vhost, the "spryker" application user, and that user's full permissions on
// the vhost:
//
//  1. PUT /api/vhosts/<namespace>            — create the vhost
//  2. PUT /api/users/<username>               — create/update the user
//  3. PUT /api/permissions/<namespace>/<username> — grant configure/write/read ".*"
//
// The vhost namespace is cfg's primary region's broker namespace — the same
// derivation internal/generate.SprykerEnv uses for SPRYKER_BROKER_NAMESPACE,
// so broker-init and the env Spryker actually reads never disagree. Username/
// password are cfg.Services.Broker.API's creds — the same values SprykerEnv
// emits as SPRYKER_BROKER_USERNAME/_PASSWORD and SPRYKER_BROKER_API_USERNAME/
// _PASSWORD (the fixture's single spryker/secret pair serves both AMQP and
// mgmt-API auth).
func InitPlan(cfg *deploy.Config) []HTTPCall {
	ns := string(cfg.PrimaryRegion().Services.Broker.Namespace)
	username := cfg.Services.Broker.API.Username
	password := cfg.Services.Broker.API.Password

	return []HTTPCall{
		{
			Method: http.MethodPut,
			Path:   "/api/vhosts/" + ns,
			Desc:   fmt.Sprintf("create vhost %q", ns),
		},
		{
			Method: http.MethodPut,
			Path:   "/api/users/" + username,
			// "administrator" tag: RabbitMQ-compatible mgmt APIs gate HTTP
			// access by tag, not just password. Two live findings on the
			// running LavinMQ set this floor: (1) an untagged user's every
			// mgmt-API request 401s (queue:setup over AMQP worked, but
			// `curl -u spryker:secret .../api/queues/eu-docker` failed until a
			// tag was added), and (2) the "management" tag only unlocks
			// *read* access — Spryker's own install runs
			// `console queue:permission:set`, which does
			// `PUT /api/permissions/<vhost>/spryker` **as this user**, and a
			// management-tagged user gets 403 access_refused on it. Only
			// "administrator" can administer permissions over the HTTP API, so
			// the single spryker/secret pair that serves both AMQP and the
			// mgmt API must carry it. AMQP is unaffected by the tag either way.
			// PUT on an existing user updates it, so an idempotent re-`up`
			// heals stacks provisioned with a lower (or absent) tag.
			Body: fmt.Sprintf(`{"password":%q,"tags":"administrator"}`, password),
			Desc: fmt.Sprintf("create user %q", username),
		},
		{
			Method: http.MethodPut,
			Path:   "/api/permissions/" + ns + "/" + username,
			Body:   `{"configure":".*","write":".*","read":".*"}`,
			Desc:   fmt.Sprintf("grant permissions for %q on vhost %q", username, ns),
		},
	}
}

// Init executes plan's calls in order against baseURL, authenticating as
// username/password (the broker API admin user; see the bootstrap-auth note
// above). A 2xx response is success; a 409 ("already exists"-style conflict
// some broker mgmt-API versions use for a duplicate resource) is ALSO success,
// since every call here is idempotent by design — re-running `lab up` against
// an already-provisioned broker must never fail. Anything else (in particular
// 401 — bad credentials — and 5xx) is a hard error naming the call that
// failed, since a stack without its vhost/user/permissions is not usable.
func Init(baseURL, username, password string, client *http.Client, plan []HTTPCall) error {
	for _, call := range plan {
		if err := doCall(baseURL, username, password, client, call); err != nil {
			return err
		}
	}
	return nil
}

func doCall(baseURL, username, password string, client *http.Client, call HTTPCall) error {
	var body io.Reader
	if call.Body != "" {
		body = bytes.NewBufferString(call.Body)
	}
	req, err := http.NewRequest(call.Method, baseURL+call.Path, body)
	if err != nil {
		return fmt.Errorf("%s: build request: %w", call.Desc, err)
	}
	req.SetBasicAuth(username, password)
	if call.Body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", call.Desc, err)
	}
	defer resp.Body.Close()

	if !isSuccess(resp.StatusCode) {
		return fmt.Errorf("%s: mgmt API returned %d", call.Desc, resp.StatusCode)
	}
	return nil
}

// isSuccess reports whether status counts as a successful (or idempotently
// already-satisfied) outcome for one of InitPlan's calls. CurlArgs' rendered
// script carries the shell rendering of this exact same definition (its
// `case` pattern `2*|409`) — if one changes, change the other, or the two
// execution paths (pure http.Client vs exec-through-cli curl) silently
// diverge on which broker responses count as success.
func isSuccess(status int) bool {
	return (status >= 200 && status < 300) || status == http.StatusConflict
}

// shQuote wraps s in single quotes, splicing any embedded single quote out
// as close-quote, backslash-escaped quote, reopen-quote (see the ReplaceAll
// below) — the POSIX-portable way to pass an arbitrary string through
// `sh -c` verbatim. Quoting every interpolated value — rather than validating
// charsets — is the defense against any shell-quoting hazard in CurlArgs'
// rendered script: all inputs are config-derived and tame in practice (the
// deploy file's broker namespace matches ^[a-z0-9-]+$, creds are simple
// words), but quoting keeps the script safe even for a deploy file that
// breaks those expectations, with no validation rule to keep in sync.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// CurlArgs renders one HTTPCall as an `sh -c` argv wrapping a curl
// invocation, for running the plan through `docker compose exec -T cli
// sh -c ...` (cmd/lab's wiring into `lab up`): the broker's management port
// is deliberately not published to the host (amendment: no compose service
// in this repo publishes ports at all — Caddy is the only routed ingress),
// so Init's pure http.Client path has nothing host-side to dial. CurlArgs
// keeps InitPlan and Init themselves free of that operational detail; only
// cmd/lab knows it runs its curls from inside the "cli" service's own
// network, where "broker" is a service DNS name reachable directly.
//
// The script checks the HTTP status itself instead of relying on `curl -f`,
// which hard-fails on ANY >=400 — including the 409 "already exists"
// conflict that Init's isSuccess deliberately tolerates for idempotent
// re-`lab up` runs. The `case` pattern `2*|409` is the shell rendering of
// isSuccess's exact success definition; keep the two in sync (see
// isSuccess). Every interpolated value is shell-quoted via shQuote, so the
// assembled command string carries no quoting hazard regardless of what the
// deploy file contains.
func CurlArgs(baseURL, username, password string, call HTTPCall) []string {
	var b strings.Builder
	// --retry-connrefused + --retry ride out the brief window where the broker
	// healthcheck (check_port_connectivity) has gone green but the management
	// HTTP listener on :15672 is a beat behind accepting connections, and any
	// transient 5xx while the mgmt plugin finishes starting. Without this a
	// single connection-refused on the first call hard-fails `lab up`. It only
	// smooths startup races — a genuinely-down broker still fails after the
	// retries. A 2xx/409 is an HTTP response (curl exits 0), so retries never
	// touch the idempotent already-exists path the status check tolerates.
	b.WriteString("status=$(curl -sS --retry 5 --retry-connrefused --retry-delay 1 -o /dev/null -w '%{http_code}'")
	b.WriteString(" -u " + shQuote(username+":"+password))
	b.WriteString(" -X " + shQuote(call.Method))
	if call.Body != "" {
		b.WriteString(" -H 'Content-Type: application/json' -d " + shQuote(call.Body))
	}
	b.WriteString(" " + shQuote(baseURL+call.Path))
	b.WriteString(`); case "$status" in 2*|409) exit 0;; *) echo "broker mgmt API returned status $status" >&2; exit 1;; esac`)
	return []string{"sh", "-c", b.String()}
}
