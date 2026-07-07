package snapshot

import (
	"path/filepath"
	"testing"
)

func TestLayoutPaths(t *testing.T) {
	l := NewLayout("/tmp/golden")
	if got, want := l.SetDir("v1"), "/tmp/golden/v1"; got != want {
		t.Errorf("SetDir = %q, want %q", got, want)
	}
	if got, want := l.ManifestPath("v1"), "/tmp/golden/v1/manifest.json"; got != want {
		t.Errorf("ManifestPath = %q, want %q", got, want)
	}
	for _, s := range DataStores {
		got := l.DataDir("v1", s)
		want := filepath.Join("/tmp/golden/v1", s)
		if got != want {
			t.Errorf("DataDir(%q) = %q, want %q", s, got, want)
		}
	}
}

func TestDataStores_TwoValkeyDirs(t *testing.T) {
	has := map[string]bool{}
	for _, s := range DataStores {
		has[s] = true
	}
	for _, want := range []string{"db", "session", "key_value_store", "os"} {
		if !has[want] {
			t.Errorf("DataStores missing %q", want)
		}
	}
	if len(DataStores) != 4 {
		t.Errorf("DataStores must be exactly 4 physical dirs (db + two valkey + os), got %d: %v", len(DataStores), DataStores)
	}
}
