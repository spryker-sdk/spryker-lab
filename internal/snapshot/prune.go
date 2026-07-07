package snapshot

import (
	"fmt"
	"io"
	"os"
)

// PruneGolden removes older golden sets under l.Root, keeping the <keep>
// lexically-newest VALID sets (a subdir with a parseable manifest.json whose
// Version names the subdir itself — see ListGolden). Every deletion target
// is therefore derived from a scanned directory name, never from a
// manifest's self-reported Version alone: an impostor dir whose manifest
// claims another set's version, or a hostile "../../x" version, can never
// steer RemoveAll at the real set or outside the root. Any other subdir —
// no manifest, unparseable manifest, or version/dir-name mismatch — is named
// on warn (when non-nil) and left alone, never deleted, since a dir prune
// can't identify isn't safe to assume disposable.
//
// keep must be at least 1 — prune refuses to delete every golden set, since
// `lab up --seed` (via NewestGolden) would otherwise have nothing left to
// select. Returns the manifests of every removed set (newest-removed last,
// following ListGolden's ascending order) so the caller can report what was
// freed.
func PruneGolden(l Layout, keep int, warn io.Writer) ([]Manifest, error) {
	if keep < 1 {
		return nil, fmt.Errorf("--keep must be at least 1 (refusing to delete every golden set)")
	}

	entries, err := os.ReadDir(l.Root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	valid, err := ListGolden(l)
	if err != nil {
		return nil, err
	}
	validVersions := make(map[string]bool, len(valid))
	for _, m := range valid {
		validVersions[m.Version] = true
	}
	if warn != nil {
		for _, e := range entries {
			if e.IsDir() && !validVersions[e.Name()] {
				fmt.Fprintf(warn, "warning: skipping %s (no valid manifest.json naming this dir as its version) — never deleted by prune\n", e.Name())
			}
		}
	}

	if len(valid) <= keep {
		return nil, nil
	}
	toRemove := valid[:len(valid)-keep]
	removed := make([]Manifest, 0, len(toRemove))
	for _, m := range toRemove {
		if err := os.RemoveAll(l.SetDir(m.Version)); err != nil {
			return removed, fmt.Errorf("remove golden set %q: %w", m.Version, err)
		}
		removed = append(removed, m)
	}
	return removed, nil
}
