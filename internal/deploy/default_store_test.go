package deploy

import "testing"

// TestDefaultStore_FromStoresKey covers the config-driven path: when the
// primary region declares a stores map, DefaultStore returns its (sorted)
// first key.
func TestDefaultStore_FromStoresKey(t *testing.T) {
	c := &Config{Regions: map[string]Region{
		"EU": {Stores: map[string]Store{"DE": {}}},
	}}
	if got := c.DefaultStore(); got != "DE" {
		t.Fatalf("DefaultStore() = %q, want DE", got)
	}
}

// TestDefaultStore_FromStoresKey_MultipleStoresSorted asserts the "first
// store" tie-break is deterministic and explicit: since a YAML mapping
// decoded into a Go map carries no reliable iteration order, "first" means
// the lexicographically smallest key (sorted), not document order. With
// stores US and AT present, AT must always win.
func TestDefaultStore_FromStoresKey_MultipleStoresSorted(t *testing.T) {
	c := &Config{Regions: map[string]Region{
		"EU": {Stores: map[string]Store{"US": {}, "AT": {}}},
	}}
	if got := c.DefaultStore(); got != "AT" {
		t.Fatalf("DefaultStore() = %q, want AT (sorted first of US/AT)", got)
	}
}

// TestDefaultStore_FallsBackToBaseStore covers the case the brief's
// region-code fallback got wrong: the real ~/www/suite/deploy.dev.yml EU
// region carries no stores key at all, so falling back to the region code
// would return "EU" — not a store name — and APPLICATION_STORE=EU would
// regress the 1c integration smoke. config/Shared/stores.php in the suite
// names DE as the base store every other store (AT, US) extends, so DE is
// the correct, stable fallback when a region declares no stores.
func TestDefaultStore_FallsBackToBaseStore(t *testing.T) {
	c := &Config{Regions: map[string]Region{"EU": {}}}
	if got := c.DefaultStore(); got != "DE" {
		t.Fatalf("DefaultStore() = %q, want DE (base-store fallback)", got)
	}
}

func TestDefaultStore_Empty(t *testing.T) {
	c := &Config{}
	if got := c.DefaultStore(); got != "" {
		t.Fatalf("DefaultStore() = %q, want empty", got)
	}
}
