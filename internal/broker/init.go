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

	"spryker-lab/internal/deploy"
)

// BootstrapUsername/BootstrapPassword are the image's initial account:
// LavinMQ 2.0 ignores LAVINMQ_DEFAULT_USER/LAVINMQ_DEFAULT_PASSWORD and always
// boots a "guest" account with remote access permitted (verified against the
// running stack — Spike C), so InitPlan's calls (including creating the real
// "spryker" application user) must authenticate as guest/guest, never as the
// user being created.
const (
	BootstrapUsername = "guest"
	BootstrapPassword = "guest"
)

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
			// "management" tag: RabbitMQ-compatible mgmt APIs deny HTTP
			// access to untagged users regardless of password — an empty
			// tags string yields an AMQP-only user whose every mgmt-API
			// request 401s (live finding on the running LavinMQ: queue:setup
			// over AMQP worked, but `curl -u spryker:secret
			// .../api/queues/eu-docker` failed until the tag was added).
			// "management" is the least-privileged tag that unlocks the HTTP
			// API; AMQP is unaffected either way. PUT on an existing user
			// updates it, so an idempotent re-`up` heals stacks provisioned
			// tagless.
			Body: fmt.Sprintf(`{"password":%q,"tags":"management"}`, password),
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

// Init executes plan's calls in order against baseURL, authenticating as the
// bootstrap guest account (see BootstrapUsername/BootstrapPassword). A 2xx
// response is success; a 409 ("already exists"-style conflict some broker
// mgmt-API versions use for a duplicate resource) is ALSO success, since
// every call here is idempotent by design — re-running `lab up` against an
// already-provisioned broker must never fail. Anything else (in particular
// 401 — bad bootstrap credentials — and 5xx) is a hard error naming the call
// that failed, since a stack without its vhost/user/permissions is not
// usable.
func Init(baseURL string, client *http.Client, plan []HTTPCall) error {
	for _, call := range plan {
		if err := doCall(baseURL, client, call); err != nil {
			return err
		}
	}
	return nil
}

func doCall(baseURL string, client *http.Client, call HTTPCall) error {
	var body io.Reader
	if call.Body != "" {
		body = bytes.NewBufferString(call.Body)
	}
	req, err := http.NewRequest(call.Method, baseURL+call.Path, body)
	if err != nil {
		return fmt.Errorf("%s: build request: %w", call.Desc, err)
	}
	req.SetBasicAuth(BootstrapUsername, BootstrapPassword)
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
// already-satisfied) outcome for one of InitPlan's calls.
func isSuccess(status int) bool {
	return (status >= 200 && status < 300) || status == http.StatusConflict
}

// CurlArgs renders one HTTPCall as the argv of a `curl` invocation, for
// running the plan through `docker compose exec -T cli curl ...` (cmd/lab's
// wiring into `lab up`): the broker's management port is deliberately not
// published to the host (amendment: no compose service in this repo
// publishes ports at all — Caddy is the only routed ingress), so Init's pure
// http.Client path has nothing host-side to dial. CurlArgs keeps InitPlan and
// Init themselves free of that operational detail; only cmd/lab knows it runs
// its curls from inside the "cli" service's own network, where "broker" is a
// service DNS name reachable directly.
func CurlArgs(baseURL, username, password string, call HTTPCall) []string {
	args := []string{
		"curl", "-fsS",
		"-u", username + ":" + password,
		"-X", call.Method,
	}
	if call.Body != "" {
		args = append(args, "-H", "Content-Type: application/json", "-d", call.Body)
	}
	args = append(args, baseURL+call.Path)
	return args
}
