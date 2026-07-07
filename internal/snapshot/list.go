package snapshot

import (
	"os"
	"path/filepath"
	"sort"
)

// ListGolden returns every valid golden set under the root, sorted by version
// (newest last). Dirs without a parseable manifest are skipped — and so is
// any dir whose manifest self-reports a Version DIFFERENT from the scanned
// directory name. The directory name is the identity truth: because every
// returned Version is verified equal to a real, single-component ReadDir
// entry name, callers deriving paths from it (PruneGolden's RemoveAll,
// NewestGolden's selection, seed's ManifestPath) can never be steered to a
// different set's dir by an impostor copy, nor outside l.Root by a hostile
// version like "../../x" (a path with separators can never equal a dir
// entry name).
func ListGolden(l Layout) ([]Manifest, error) {
	entries, err := os.ReadDir(l.Root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var out []Manifest
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		b, err := os.ReadFile(filepath.Join(l.Root, e.Name(), "manifest.json"))
		if err != nil {
			continue
		}
		m, err := ParseManifest(b)
		if err != nil {
			continue
		}
		if m.Version != e.Name() {
			continue
		}
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out, nil
}
