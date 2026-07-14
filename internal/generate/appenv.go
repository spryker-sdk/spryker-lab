package generate

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"spryker-lab/internal/deploy"
)

var slugNonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// serviceSlug turns an endpoint host into a DNS-safe compose service name, e.g.
// "yves.eu.spryker.local" -> "app-yves-eu". The ".spryker.local" suffix is
// dropped; every other non-alphanumeric run becomes a dash.
func serviceSlug(host string) string {
	h := strings.ToLower(strings.TrimSuffix(host, ".spryker.local"))
	h = slugNonAlnum.ReplaceAllString(h, "-")
	return "app-" + strings.Trim(h, "-")
}

// primaryRegion returns the region key + block selected deterministically by
// the lexicographically smallest key — mirrors (*deploy.Config).PrimaryRegion,
// but also returns the key, which callers here need to label
// SPRYKER_CURRENT_REGION and the per-region SPRYKER_YVES_HOST_<REGION> env
// name. Never ranges over c.Regions without sorting first (map order is
// random in Go).
func primaryRegion(c *deploy.Config) (string, deploy.Region) {
	keys := make([]string, 0, len(c.Regions))
	for k := range c.Regions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	key := keys[0]
	return key, c.Regions[key]
}

// endpointByApplication returns the CANONICAL endpoint for app: the one whose
// EntryPoint equals app's default (deploy.EntryPointForApplication). Some
// applications declare a SECOND endpoint under an explicit, different
// entry-point override — e.g. "yves" also carries
// date-time-configurator-example.spryker.local (entry-point "Configurator"),
// a demo page, alongside the real yves.eu.spryker.local storefront. Filtering
// on the default entry-point (not just Application) is required so
// inter-app-host/session-namespace resolution below doesn't pick the demo
// endpoint by alphabetically-first Host order. Endpoints() is sorted, so
// picking the first match is deterministic.
func endpointByApplication(eps []deploy.Endpoint, app string) (deploy.Endpoint, bool) {
	want := deploy.EntryPointForApplication(app)
	for _, e := range eps {
		if e.Application == app && e.EntryPoint == want {
			return e, true
		}
	}
	return deploy.Endpoint{}, false
}

// hostByApplication returns app's canonical endpoint Host, or "" if none.
func hostByApplication(eps []deploy.Endpoint, app string) string {
	e, _ := endpointByApplication(eps, app)
	return e.Host
}

// sessionNamespaceByApplication returns app's canonical endpoint
// SessionNamespace, or "" if none.
func sessionNamespaceByApplication(eps []deploy.Endpoint, app string) string {
	e, _ := endpointByApplication(eps, app)
	return e.SessionNamespace
}

// SprykerEnv reconciles the Lab connection contract (LAB_*, see Phase 1a) to
// the exact SPRYKER_*/APPLICATION_* runtime variables Spryker reads, per
// config/Shared/config_default.php and config_default-docker.dev.php (both
// read read-only from ~/www/suite; never written to). These are the SHARED
// env lines carried by every app entry-point and the cli service; the
// per-entry-point APPLICATION and served host are added as compose service
// env in Task 3. Order is fixed for deterministic, golden-testable output —
// never rely on map iteration.
//
// App secrets (SPRYKER_ZED_REQUEST_TOKEN, SPRYKER_CUSTOMER_REMEMBER_ME_SECRET,
// SPRYKER_URI_SIGNER_SECRET_KEY, SPRYKER_CONFIGURATION_ENCRYPTION_KEY/_INIT_VECTOR)
// are deliberately NOT emitted here: they are per-worktree random dev values
// that must persist across repeated `lab up` invocations (generate-if-absent),
// which is inherently stateful and would break this function's golden-file
// determinism. See EnsureAppSecrets below; Generate() (Task 5) is expected to
// concatenate SprykerEnv(c) + EnsureAppSecrets(path).Env() when writing
// env/spryker.env.
func SprykerEnv(c *deploy.Config) string {
	region, r := primaryRegion(c)
	rdb := r.Services.Database
	mail := r.Services.Mail.Sender
	brokerNS := string(r.Services.Broker.Namespace)
	// SPRYKER_SEARCH_INDEX_PREFIX and SPRYKER_KEY_VALUE_STORE_NAMESPACE come
	// from the region's search/key_value_store namespace blocks — parsed by
	// 1a but never emitted (1a amendment 3 on phase1a-generator-core.md).
	searchIndexPrefix := string(r.Services.Search.Namespace)
	kvNamespace := string(r.Services.KeyValueStore.Namespace)
	eps := c.Endpoints()

	// APPLICATION_STORE and dynamic-store mode (DMS) are mutually-exclusive
	// store-resolution regimes. In DMS the suite resolves the current store
	// per request/region (keyed by SPRYKER_CURRENT_REGION), and the
	// APPLICATION_STORE constant must NOT be defined: framework code guards on
	// `defined('APPLICATION_STORE')` — e.g. Monitoring's ControllerListener
	// calls the NO-FALLBACK Store::getCurrentStore() only when it is defined.
	// A DMS request with no resolved current store then returns null and trips
	// StoreBusinessFactory::getCurrentStore()'s `: string` return type (this
	// was the backoffice-login TypeError). So APPLICATION_STORE is emitted only
	// when DMS is OFF; under DMS, SPRYKER_CURRENT_REGION carries store
	// resolution and APPLICATION_STORE is deliberately absent.
	dmsRaw := string(c.Image.Environment["SPRYKER_DYNAMIC_STORE_MODE"])
	dynamicStore := strings.EqualFold(strings.TrimSpace(dmsRaw), "true") || strings.TrimSpace(dmsRaw) == "1"

	lines := [][2]string{
		{"# Reconciled from the Lab LAB_* contract to Spryker's SPRYKER_*/APPLICATION_* runtime vars.", ""},
		{"# Grounded in suite config/Shared/config_default.php. Shared across all entry-points + cli.", ""},
		{"APPLICATION_ENV", c.Environment},
	}
	if !dynamicStore {
		lines = append(lines, [2]string{"APPLICATION_STORE", c.DefaultStore()})
	}
	lines = append(lines, [][2]string{
		// SPRYKER_DYNAMIC_STORE_MODE is passed through verbatim from the
		// deploy file's image.environment block (matches the real
		// deploy.dev.yml, not a Go literal) — config_default.php's own
		// namespaceKey resolution branches on it (dynamic-store mode keys by
		// SPRYKER_CURRENT_REGION, not APPLICATION_STORE; confirmed at
		// config_default.php:458).
		{"SPRYKER_DYNAMIC_STORE_MODE", dmsRaw},
		{"SPRYKER_CURRENT_REGION", region},
		// The stock install recipe (config/install/docker.yml) interpolates
		// SPRYKER_REGION into the demo-data import config path
		// (data/import/local/full_${SPRYKER_REGION}.yml); DockerSDK's own
		// generator emits both SPRYKER_CURRENT_REGION and SPRYKER_REGION
		// (common.env.twig), so Lab must too.
		{"SPRYKER_REGION", region},

		{"SPRYKER_DB_ENGINE", c.Services.Database.Engine},
		{"SPRYKER_DB_HOST", "database"},
		{"SPRYKER_DB_PORT", "3306"},
		{"SPRYKER_DB_DATABASE", rdb.Database},
		{"SPRYKER_DB_USERNAME", rdb.Username},
		{"SPRYKER_DB_PASSWORD", rdb.Password},

		{"SPRYKER_SEARCH_HOST", "search"},
		{"SPRYKER_SEARCH_PORT", "9200"},
		{"SPRYKER_SEARCH_PROTOCOL", "http"},
		{"SPRYKER_SEARCH_INDEX_PREFIX", searchIndexPrefix},

		{"SPRYKER_KEY_VALUE_STORE_HOST", "key_value_store"},
		{"SPRYKER_KEY_VALUE_STORE_PORT", "6379"},
		{"SPRYKER_KEY_VALUE_STORE_PROTOCOL", "tcp"},
		{"SPRYKER_KEY_VALUE_STORE_NAMESPACE", kvNamespace},

		// FE/BE session split (amendment 3): both point at the SAME "session"
		// service but use DIFFERENT Redis-database namespaces, taken
		// per-endpoint from Endpoints() — "session" and "key_value_store" are
		// two distinct Valkey services and must never collapse into one host.
		{"SPRYKER_SESSION_FE_HOST", "session"},
		{"SPRYKER_SESSION_FE_PORT", "6379"},
		{"SPRYKER_SESSION_FE_PROTOCOL", "tcp"},
		{"SPRYKER_SESSION_FE_NAMESPACE", sessionNamespaceByApplication(eps, "yves")},
		{"SPRYKER_SESSION_BE_HOST", "session"},
		{"SPRYKER_SESSION_BE_PORT", "6379"},
		{"SPRYKER_SESSION_BE_PROTOCOL", "tcp"},
		{"SPRYKER_SESSION_BE_NAMESPACE", sessionNamespaceByApplication(eps, "backoffice")},

		// Broker: AMQP creds (SPRYKER_BROKER_USERNAME/PASSWORD) feed the
		// default RabbitMqEnv connection built from SPRYKER_BROKER_* scalars;
		// mgmt-API creds (SPRYKER_BROKER_API_*) are separate. The fixture's
		// services.broker.api creds double as both (spryker/secret) — the
		// same value 1f's broker-init provisions for the AMQP vhost user.
		{"SPRYKER_BROKER_HOST", "broker"},
		{"SPRYKER_BROKER_PORT", "5672"},
		{"SPRYKER_BROKER_USERNAME", c.Services.Broker.API.Username},
		{"SPRYKER_BROKER_PASSWORD", c.Services.Broker.API.Password},
		{"SPRYKER_BROKER_API_HOST", "broker"},
		{"SPRYKER_BROKER_API_PORT", "15672"},
		{"SPRYKER_BROKER_API_USERNAME", c.Services.Broker.API.Username},
		{"SPRYKER_BROKER_API_PASSWORD", c.Services.Broker.API.Password},
		{"SPRYKER_BROKER_NAMESPACE", brokerNS},
		{"SPRYKER_BROKER_CONNECTIONS", brokerConnectionsJSON(region, brokerNS, c.Services.Broker.API)},

		// Inter-app hosts point at each per-endpoint app service's
		// COMPOSE-INTERNAL service name (the Task 3 slug, e.g.
		// app-backend-gateway-eu) — the public FQDNs only resolve at the
		// front proxy, not on the compose network, so Yves→Zed RPC would die
		// with the raw endpoint hosts. Every app serves plain HTTP on the
		// internal :80 (1b image contract; Task 3's healthcheck also probes
		// :80). SPRYKER_ZED_HOST (RPC gateway, ZedRequestConstants::
		// HOST_ZED_API) and SPRYKER_BE_HOST (backoffice browser UI,
		// ApplicationConstants::BASE_URL_ZED) are DIFFERENT endpoints — do
		// not collapse them.
		{"SPRYKER_ZED_HOST", serviceSlug(hostByApplication(eps, "backend-gateway"))},
		{"SPRYKER_ZED_PORT", "80"},
		{"SPRYKER_BE_HOST", serviceSlug(hostByApplication(eps, "backoffice"))},
		{"SPRYKER_BE_PORT", "80"},
		{"SPRYKER_GLUE_BACKEND_HOST", serviceSlug(hostByApplication(eps, "glue-backend"))},
		{"SPRYKER_GLUE_BACKEND_PORT", "80"},
		{"SPRYKER_GLUE_STOREFRONT_HOST", serviceSlug(hostByApplication(eps, "glue-storefront"))},
		{"SPRYKER_GLUE_STOREFRONT_PORT", "80"},
		// UNLIKE the inter-app hosts above, SPRYKER_YVES_HOST_<REGION>'s only
		// suite consumers (sitemap + availability-notification URL mappings
		// in config_default.php) build browser-facing URLs, never
		// inter-app/compose-network traffic — so this must be the real
		// endpoint hostname (resolves at the front proxy), not the
		// compose-internal slug.
		{"SPRYKER_YVES_HOST_" + region, hostByApplication(eps, "yves")},

		{"SPRYKER_MAIL_SENDER_EMAIL", mail.Email},
		{"SPRYKER_MAIL_SENDER_NAME", mail.Name},

		// Dev-only: enables Spryker's debug/dev tooling paths in
		// config_default-docker.dev.php; harmless for a local stack.
		{"SPRYKER_DEBUG_ENABLED", "1"},
	}...)
	var b strings.Builder
	for _, kv := range lines {
		if kv[1] == "" && strings.HasPrefix(kv[0], "#") {
			fmt.Fprintln(&b, kv[0])
			continue
		}
		fmt.Fprintf(&b, "%s=%s\n", kv[0], kv[1])
	}
	return b.String()
}

// brokerConnectionsJSON renders SPRYKER_BROKER_CONNECTIONS' JSON value for a
// single connection keyed by region. The inner object's keys are the
// RabbitMqEnv PHP CONSTANT NAMES (not their string values) — config_
// default.php's connection-parsing loop does
// `constant(RabbitMqEnv::class . '::' . $constant)` for every key of this
// object, resolving e.g. "RABBITMQ_HOST" to RabbitMqEnv::RABBITMQ_HOST before
// writing it into $config[RabbitMqEnv::RABBITMQ_CONNECTIONS][$key][...]; the
// JSON key is that bare constant name, not the constant's own value.
//
// config_default.php's own $defaultConnection only pre-fills HOST/PORT/
// USERNAME/PASSWORD (from the flat SPRYKER_BROKER_* scalars) — it never
// pre-fills RABBITMQ_VIRTUAL_HOST. An empty inner object (`{}`), which is
// what earlier Lab builds emitted, therefore left
// $config[RabbitMqEnv::RABBITMQ_CONNECTIONS][$key][RabbitMqEnv::RABBITMQ_VIRTUAL_HOST]
// entirely unset, and config_default.php's very next line
// (SymfonyMessengerConstants::QUEUE_AMQP_VIRTUAL_HOST assignment) reads it
// unconditionally — raising `Warning: Undefined array key
// "RABBITMQ:RABBITMQ_VIRTUAL_HOST"` on every request. Filling the whole
// connection object explicitly (not just the vhost) keeps this function
// correct even if a future change made $defaultConnection's own fallbacks
// diverge from these values.
//
// RABBITMQ_STORE_NAMES is deliberately NOT a field here. config_default.php
// seeds it itself (to [$key], i.e. the region) BEFORE applying this object's
// keys, so a JSON-supplied value would actually OVERRIDE that seeded default
// — the omission is a choice, not an order-of-application inevitability:
// the seeded [$key] is exactly the value we would supply anyway, and
// omitting it means the two can never drift apart.
func brokerConnectionsJSON(region, namespace string, api deploy.Credentials) string {
	return fmt.Sprintf(
		`{%q:{"RABBITMQ_HOST":%q,"RABBITMQ_PORT":%q,"RABBITMQ_USERNAME":%q,"RABBITMQ_PASSWORD":%q,"RABBITMQ_VIRTUAL_HOST":%q}}`,
		region, "broker", "5672", api.Username, api.Password, namespace,
	)
}

// AppSecrets are the Spryker bootstrap secrets that must exist for the app to
// boot but need not be shared with anything outside this worktree: the Zed
// inter-app request token, the customer remember-me signing secret, the URI
// signer key, and the symmetric configuration-encryption key + its
// initialization vector (config_default.php: SPRYKER_ZED_REQUEST_TOKEN,
// SPRYKER_CUSTOMER_REMEMBER_ME_SECRET, SPRYKER_URI_SIGNER_SECRET_KEY,
// SPRYKER_CONFIGURATION_ENCRYPTION_KEY/_INIT_VECTOR — the latter two are
// hex2bin'd, so must be valid hex).
type AppSecrets struct {
	ZedRequestToken            string
	CustomerRememberMeSecret   string
	URISignerSecretKey         string
	ConfigurationEncryptionKey string
	ConfigurationEncryptionIV  string
}

// secretKeys is the fixed, ordered list of env names EnsureAppSecrets
// persists/reuses. Order matters for Env()'s deterministic output; parsing
// itself is order-independent.
var secretKeys = []string{
	"SPRYKER_ZED_REQUEST_TOKEN",
	"SPRYKER_CUSTOMER_REMEMBER_ME_SECRET",
	"SPRYKER_URI_SIGNER_SECRET_KEY",
	"SPRYKER_CONFIGURATION_ENCRYPTION_KEY",
	"SPRYKER_CONFIGURATION_ENCRYPTION_INIT_VECTOR",
}

// Env renders the secrets as SPRYKER_* KEY=VALUE lines in the fixed order of
// secretKeys, so it can be concatenated with SprykerEnv's output when writing
// env/spryker.env (Generate(), Task 5).
func (s AppSecrets) Env() string {
	values := map[string]string{
		"SPRYKER_ZED_REQUEST_TOKEN":                    s.ZedRequestToken,
		"SPRYKER_CUSTOMER_REMEMBER_ME_SECRET":          s.CustomerRememberMeSecret,
		"SPRYKER_URI_SIGNER_SECRET_KEY":                s.URISignerSecretKey,
		"SPRYKER_CONFIGURATION_ENCRYPTION_KEY":         s.ConfigurationEncryptionKey,
		"SPRYKER_CONFIGURATION_ENCRYPTION_INIT_VECTOR": s.ConfigurationEncryptionIV,
	}
	var b strings.Builder
	for _, k := range secretKeys {
		fmt.Fprintf(&b, "%s=%s\n", k, values[k])
	}
	return b.String()
}

// EnsureAppSecrets implements generate-if-absent semantics for the app
// secrets (amendment 3): if path already carries all five keys (typically
// because it IS the worktree's env/spryker.env from a prior `lab up`), those
// exact values are parsed and reused unchanged — secrets never rotate under a
// running worktree. Otherwise fresh random dev values are generated and
// returned for the caller to persist (Generate(), Task 5, is expected to
// write path with SprykerEnv(c) + the returned AppSecrets.Env()).
//
// This is deliberately a separate function from SprykerEnv: true per-worktree
// randomness cannot be part of a pure, golden-tested function of
// *deploy.Config alone.
func EnsureAppSecrets(path string) (AppSecrets, error) {
	if b, err := os.ReadFile(path); err == nil {
		if s, ok := parseAppSecrets(string(b)); ok {
			return s, nil
		}
	} else if !os.IsNotExist(err) {
		return AppSecrets{}, fmt.Errorf("read %s: %w", path, err)
	}
	return randomAppSecrets()
}

// parseAppSecrets scans content for KEY=VALUE lines and extracts the five
// secretKeys, ignoring any other lines (content is typically the full
// env/spryker.env, which also carries SprykerEnv's shared lines). ok is false
// if any key is missing or empty, signaling the caller to generate fresh
// values instead of reusing a partial/corrupt file.
func parseAppSecrets(content string) (AppSecrets, bool) {
	values := map[string]string{}
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		values[key] = value
	}
	for _, k := range secretKeys {
		if values[k] == "" {
			return AppSecrets{}, false
		}
	}
	return AppSecrets{
		ZedRequestToken:            values["SPRYKER_ZED_REQUEST_TOKEN"],
		CustomerRememberMeSecret:   values["SPRYKER_CUSTOMER_REMEMBER_ME_SECRET"],
		URISignerSecretKey:         values["SPRYKER_URI_SIGNER_SECRET_KEY"],
		ConfigurationEncryptionKey: values["SPRYKER_CONFIGURATION_ENCRYPTION_KEY"],
		ConfigurationEncryptionIV:  values["SPRYKER_CONFIGURATION_ENCRYPTION_INIT_VECTOR"],
	}, true
}

// randomAppSecrets generates fresh dev-only secret values. The encryption
// key/IV are hex-encoded random bytes sized for AES-256 (32-byte key,
// 16-byte IV) since config_default.php hex2bin's them directly.
func randomAppSecrets() (AppSecrets, error) {
	token, err := randomHex(32)
	if err != nil {
		return AppSecrets{}, err
	}
	remember, err := randomHex(32)
	if err != nil {
		return AppSecrets{}, err
	}
	uriSigner, err := randomHex(32)
	if err != nil {
		return AppSecrets{}, err
	}
	key, err := randomHex(32)
	if err != nil {
		return AppSecrets{}, err
	}
	iv, err := randomHex(16)
	if err != nil {
		return AppSecrets{}, err
	}
	return AppSecrets{
		ZedRequestToken:            token,
		CustomerRememberMeSecret:   remember,
		URISignerSecretKey:         uriSigner,
		ConfigurationEncryptionKey: key,
		ConfigurationEncryptionIV:  iv,
	}, nil
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random secret: %w", err)
	}
	return hex.EncodeToString(b), nil
}
