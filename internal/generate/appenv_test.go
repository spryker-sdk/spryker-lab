package generate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"spryker-lab/internal/deploy"
)

func TestSprykerEnv_Golden(t *testing.T) {
	c, err := deploy.Parse("../deploy/testdata/deploy.dev.yml")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	got := SprykerEnv(c)
	for _, want := range []string{
		"APPLICATION_ENV=docker.dev",

		"SPRYKER_DYNAMIC_STORE_MODE=true",
		"SPRYKER_CURRENT_REGION=EU",
		// The stock install recipe (config/install/docker.yml) interpolates
		// SPRYKER_REGION into the demo-data import config path
		// (data/import/local/full_${SPRYKER_REGION}.yml); DockerSDK's
		// generator emits both SPRYKER_CURRENT_REGION and SPRYKER_REGION, so
		// Lab must too.
		"SPRYKER_REGION=EU",
		"SPRYKER_DB_ENGINE=mysql",
		"SPRYKER_DB_HOST=database",
		"SPRYKER_DB_PORT=3306",
		"SPRYKER_DB_DATABASE=eu-docker",
		"SPRYKER_DB_USERNAME=spryker",
		"SPRYKER_DB_PASSWORD=secret",

		"SPRYKER_SEARCH_HOST=search",
		"SPRYKER_SEARCH_PORT=9200",
		"SPRYKER_SEARCH_PROTOCOL=http",
		"SPRYKER_SEARCH_INDEX_PREFIX=eu_search",

		"SPRYKER_KEY_VALUE_STORE_HOST=key_value_store",
		"SPRYKER_KEY_VALUE_STORE_PORT=6379",
		"SPRYKER_KEY_VALUE_STORE_PROTOCOL=tcp",
		"SPRYKER_KEY_VALUE_STORE_NAMESPACE=1",

		// FE/BE session split (amendment 3): two DISTINCT namespaces on the
		// SAME "session" host — never collapsed into key_value_store.
		"SPRYKER_SESSION_FE_HOST=session",
		"SPRYKER_SESSION_FE_PORT=6379",
		"SPRYKER_SESSION_FE_PROTOCOL=tcp",
		"SPRYKER_SESSION_FE_NAMESPACE=2",
		"SPRYKER_SESSION_BE_HOST=session",
		"SPRYKER_SESSION_BE_PORT=6379",
		"SPRYKER_SESSION_BE_PROTOCOL=tcp",
		"SPRYKER_SESSION_BE_NAMESPACE=3",

		// Broker: AMQP creds (amendment 3) distinct from mgmt-API creds.
		"SPRYKER_BROKER_HOST=broker",
		"SPRYKER_BROKER_PORT=5672",
		"SPRYKER_BROKER_USERNAME=spryker",
		"SPRYKER_BROKER_PASSWORD=secret",
		"SPRYKER_BROKER_API_HOST=broker",
		"SPRYKER_BROKER_API_PORT=15672",
		"SPRYKER_BROKER_API_USERNAME=spryker",
		"SPRYKER_BROKER_API_PASSWORD=secret",
		"SPRYKER_BROKER_NAMESPACE=eu-docker",
		// The inner object is fully populated (not `{}`) so config_default.php
		// can resolve RABBITMQ_VIRTUAL_HOST for the default connection without
		// an "Undefined array key" warning (see brokerConnectionsJSON).
		`SPRYKER_BROKER_CONNECTIONS={"EU":{"RABBITMQ_HOST":"broker","RABBITMQ_PORT":"5672","RABBITMQ_USERNAME":"spryker","RABBITMQ_PASSWORD":"secret","RABBITMQ_VIRTUAL_HOST":"eu-docker"}}`,

		// Inter-app hosts (amendment 3) — compose-internal service slugs
		// (Task 3's service names), NOT the public FQDNs, which don't
		// resolve on the compose network. ZED (RPC gateway) vs BE
		// (backoffice browser UI) are DIFFERENT endpoints; both required.
		"SPRYKER_ZED_HOST=app-backend-gateway-eu",
		"SPRYKER_ZED_PORT=80",
		"SPRYKER_BE_HOST=app-backoffice-eu",
		"SPRYKER_BE_PORT=80",
		"SPRYKER_GLUE_BACKEND_HOST=app-glue-backend-eu",
		"SPRYKER_GLUE_BACKEND_PORT=80",
		"SPRYKER_GLUE_STOREFRONT_HOST=app-glue-storefront-eu",
		"SPRYKER_GLUE_STOREFRONT_PORT=80",
		// The only consumers of SPRYKER_YVES_HOST_<REGION> (sitemap +
		// availability-notification URL mappings in config_default.php)
		// build browser-facing URLs, so this must be the real endpoint
		// host — NOT the compose-internal slug the inter-app hosts above use.
		"SPRYKER_YVES_HOST_EU=yves.eu.spryker.local",

		"SPRYKER_MAIL_SENDER_EMAIL=no-reply@spryker.local",
		"SPRYKER_MAIL_SENDER_NAME=Spryker No-Reply",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("SprykerEnv missing %q\n---\n%s", want, got)
		}
	}
	// App secrets are intentionally NOT part of SprykerEnv's output — see
	// EnsureAppSecrets below. Assert they are absent so nobody re-adds
	// non-deterministic content to this golden-tested function by accident.
	for _, absent := range []string{
		// The fixture runs dynamic-store mode (SPRYKER_DYNAMIC_STORE_MODE=true),
		// so APPLICATION_STORE must NOT be emitted — its mere presence flips
		// framework guards that gate on defined('APPLICATION_STORE') and breaks
		// DMS store resolution (backoffice-login TypeError). See SprykerEnv.
		"APPLICATION_STORE",
		"SPRYKER_ZED_REQUEST_TOKEN",
		"SPRYKER_CUSTOMER_REMEMBER_ME_SECRET",
		"SPRYKER_URI_SIGNER_SECRET_KEY",
		"SPRYKER_CONFIGURATION_ENCRYPTION_KEY",
		"SPRYKER_CONFIGURATION_ENCRYPTION_INIT_VECTOR",
	} {
		if strings.Contains(got, absent) {
			t.Errorf("SprykerEnv unexpectedly contains %q (secrets must come from EnsureAppSecrets, not this pure function)", absent)
		}
	}
	golden := "testdata/spryker.env.golden"
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if got != string(want) {
		t.Errorf("SprykerEnv mismatch:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// TestEnsureAppSecrets_GeneratesWhenAbsent covers the "generate" half of the
// generate-if-absent contract (amendment 3): a worktree with no spryker.env
// yet gets fresh, non-empty dev secrets of the shapes the suite expects
// (SPRYKER_CONFIGURATION_ENCRYPTION_KEY/_INIT_VECTOR are hex2bin'd in
// config_default.php, so must be valid hex of AES-256-key/AES-block length).
func TestEnsureAppSecrets_GeneratesWhenAbsent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spryker.env")
	s, err := EnsureAppSecrets(path)
	if err != nil {
		t.Fatalf("EnsureAppSecrets: %v", err)
	}
	for name, v := range map[string]string{
		"ZedRequestToken":            s.ZedRequestToken,
		"CustomerRememberMeSecret":   s.CustomerRememberMeSecret,
		"URISignerSecretKey":         s.URISignerSecretKey,
		"ConfigurationEncryptionKey": s.ConfigurationEncryptionKey,
		"ConfigurationEncryptionIV":  s.ConfigurationEncryptionIV,
	} {
		if v == "" {
			t.Errorf("%s is empty, want a generated dev value", name)
		}
	}
	if len(s.ConfigurationEncryptionKey) != 64 {
		t.Errorf("ConfigurationEncryptionKey len = %d, want 64 hex chars (32 bytes)", len(s.ConfigurationEncryptionKey))
	}
	if len(s.ConfigurationEncryptionIV) != 32 {
		t.Errorf("ConfigurationEncryptionIV len = %d, want 32 hex chars (16 bytes)", len(s.ConfigurationEncryptionIV))
	}
}

// TestEnsureAppSecrets_StableAcrossRepeatedCalls covers the "-if-absent" half:
// once persisted, secrets must survive repeated `lab up` invocations
// unchanged, never rotating under a running worktree.
func TestEnsureAppSecrets_StableAcrossRepeatedCalls(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spryker.env")
	first, err := EnsureAppSecrets(path)
	if err != nil {
		t.Fatalf("EnsureAppSecrets (1st): %v", err)
	}
	if err := os.WriteFile(path, []byte(first.Env()), 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := EnsureAppSecrets(path)
	if err != nil {
		t.Fatalf("EnsureAppSecrets (2nd): %v", err)
	}
	if second != first {
		t.Errorf("EnsureAppSecrets regenerated on 2nd call:\n1st: %+v\n2nd: %+v", first, second)
	}
}

// TestEnsureAppSecrets_ReusesMixedFile: the real spryker.env carries
// SprykerEnv's shared lines interleaved with the secrets — parsing must find
// its five keys among unrelated lines and ignore the rest.
func TestEnsureAppSecrets_ReusesMixedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spryker.env")
	content := strings.Join([]string{
		"APPLICATION_ENV=docker.dev",
		"SPRYKER_ZED_REQUEST_TOKEN=tok123",
		"SPRYKER_CUSTOMER_REMEMBER_ME_SECRET=rem123",
		"SPRYKER_URI_SIGNER_SECRET_KEY=uri123",
		"SPRYKER_CONFIGURATION_ENCRYPTION_KEY=key123",
		"SPRYKER_CONFIGURATION_ENCRYPTION_INIT_VECTOR=iv123",
		"SPRYKER_DB_HOST=database",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := EnsureAppSecrets(path)
	if err != nil {
		t.Fatalf("EnsureAppSecrets: %v", err)
	}
	want := AppSecrets{
		ZedRequestToken:            "tok123",
		CustomerRememberMeSecret:   "rem123",
		URISignerSecretKey:         "uri123",
		ConfigurationEncryptionKey: "key123",
		ConfigurationEncryptionIV:  "iv123",
	}
	if s != want {
		t.Errorf("EnsureAppSecrets = %+v, want %+v", s, want)
	}
}

// TestEnsureAppSecrets_RegeneratesAllOnPartialFile covers the all-or-nothing
// half of parseAppSecrets' contract: a file carrying only SOME of the five
// secretKeys (e.g. hand-edited, or truncated by an interrupted write) must
// not be treated as reusable — ALL five are regenerated fresh, never a mix of
// old + new values. The result must also parse back and persist like any
// other freshly generated set (mirrors
// TestEnsureAppSecrets_StableAcrossRepeatedCalls).
func TestEnsureAppSecrets_RegeneratesAllOnPartialFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spryker.env")
	content := strings.Join([]string{
		"APPLICATION_ENV=docker.dev",
		"SPRYKER_ZED_REQUEST_TOKEN=tok123",
		"SPRYKER_CUSTOMER_REMEMBER_ME_SECRET=rem123",
		// URI signer key, encryption key, and IV are deliberately missing.
		"SPRYKER_DB_HOST=database",
		"",
	}, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	s, err := EnsureAppSecrets(path)
	if err != nil {
		t.Fatalf("EnsureAppSecrets: %v", err)
	}
	if s.ZedRequestToken == "tok123" || s.CustomerRememberMeSecret == "rem123" {
		t.Errorf("EnsureAppSecrets reused partial values instead of regenerating all five: %+v", s)
	}
	for name, v := range map[string]string{
		"ZedRequestToken":            s.ZedRequestToken,
		"CustomerRememberMeSecret":   s.CustomerRememberMeSecret,
		"URISignerSecretKey":         s.URISignerSecretKey,
		"ConfigurationEncryptionKey": s.ConfigurationEncryptionKey,
		"ConfigurationEncryptionIV":  s.ConfigurationEncryptionIV,
	} {
		if v == "" {
			t.Errorf("%s is empty, want a freshly generated dev value", name)
		}
	}

	// The regenerated set must parse/persist like any other: write it out and
	// read it back to confirm round-trip stability.
	if err := os.WriteFile(path, []byte(s.Env()), 0o644); err != nil {
		t.Fatal(err)
	}
	reread, err := EnsureAppSecrets(path)
	if err != nil {
		t.Fatalf("EnsureAppSecrets (reread): %v", err)
	}
	if reread != s {
		t.Errorf("EnsureAppSecrets did not round-trip after persisting regenerated set:\nwant: %+v\ngot:  %+v", s, reread)
	}
}
