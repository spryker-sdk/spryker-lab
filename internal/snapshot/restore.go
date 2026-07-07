package snapshot

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// VerifyGoldenForStack refuses to seed unless every physical store's recorded
// image digest matches the image the current stack will boot. Physical data
// dirs are format-locked to the exact engine build, so a digest drift means
// the golden set's on-disk format is incompatible with the running engine.
func VerifyGoldenForStack(m *Manifest, runningImages map[string]string) error {
	if err := m.Validate(); err != nil {
		return err
	}
	for _, s := range DataStores {
		want := m.Images[s]
		got, ok := runningImages[s]
		if !ok {
			return fmt.Errorf("running stack has no image for store %q", s)
		}
		if want != got {
			return fmt.Errorf("golden set %q store %q was built on %s but the stack runs %s — physical dirs are format-locked; rebuild the golden set", m.Version, s, want, got)
		}
	}
	return nil
}

// NewestGolden returns the lexical-max version among the golden sets under
// l.Root whose manifest Engine matches engine (e.g. "mariadb" — the same
// LAB_DB_ENGINE_KEY default `snapshot build` uses). Golden-set versions sort
// correctly by plain string comparison because DefaultVersion mints them as
// YYYY-MM-DD-engine.
//
// It is exported (rather than living only in cmd/lab) so Task 10's
// list/prune lifecycle work can reuse or replace the underlying scan without
// cmd/lab needing to change; a manifest that fails to read or parse is
// skipped rather than aborting the scan, since a corrupt/partial golden set
// must not block selecting a good one. Returns an error — never a silent
// empty version — when no matching set exists.
func NewestGolden(l Layout, engine string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(l.Root, "*", "manifest.json"))
	if err != nil {
		return "", fmt.Errorf("list golden sets under %s: %w", l.Root, err)
	}
	var versions []string
	for _, mp := range matches {
		b, err := os.ReadFile(mp)
		if err != nil {
			continue
		}
		man, err := ParseManifest(b)
		if err != nil {
			continue
		}
		if man.Engine != engine {
			continue
		}
		versions = append(versions, man.Version)
	}
	if len(versions) == 0 {
		return "", fmt.Errorf("no golden set for engine %q found under %s", engine, l.Root)
	}
	sort.Strings(versions)
	return versions[len(versions)-1], nil
}
