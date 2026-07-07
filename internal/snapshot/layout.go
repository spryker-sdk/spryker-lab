package snapshot

import "path/filepath"

// DataStores are the four physical data directories a golden set snapshots.
// Note: session and key_value_store are TWO separate Valkey instances with
// distinct data dirs — Spryker keeps them split, so we never collapse them.
var DataStores = []string{"db", "session", "key_value_store", "os"}

// Layout resolves paths inside the golden-set store. A golden set is a versioned
// directory holding one subdir per physical data store plus a manifest.
type Layout struct {
	Root string
}

func NewLayout(root string) Layout {
	return Layout{Root: root}
}

func (l Layout) SetDir(version string) string {
	return filepath.Join(l.Root, version)
}

func (l Layout) DataDir(version, store string) string {
	return filepath.Join(l.SetDir(version), store)
}

func (l Layout) ManifestPath(version string) string {
	return filepath.Join(l.SetDir(version), "manifest.json")
}
