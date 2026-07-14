package snapshot

import "fmt"

// VerifyGoldenForStack refuses to seed unless every physical store's recorded
// image digest matches the image the current stack will boot AND the golden's
// recorded suite mount path matches the stack's. Physical data dirs are
// format-locked to the exact engine build, so a digest drift means the golden
// set's on-disk format is incompatible with the running engine; a mount-path
// drift means the absolute suite paths baked into data/cache/** point at a
// path the stack doesn't mount — a runtime 500, not a boot failure, so it
// must be caught here (the 2026-07 /app→/data cutover).
func VerifyGoldenForStack(m *Manifest, runningImages map[string]string, stackMountPath string) error {
	if err := m.Validate(); err != nil {
		return err
	}
	if m.AppMountPath != stackMountPath {
		return fmt.Errorf("golden set %q was built with the suite mounted at %s but the stack mounts it at %s — its data caches bake that absolute path in; rebuild the golden set", m.Version, m.AppMountPath, stackMountPath)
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
// cmd/lab needing to change. It is built on top of ListGolden (Task 10) —
// one manifest-reading implementation, not two — so a corrupt/partial golden
// set (skipped by ListGolden) never blocks selecting a good one. ListGolden
// already returns its sets sorted ascending by version, so the last matching
// entry seen is the lexical max. Returns an error — never a silent empty
// version — when no matching set exists.
func NewestGolden(l Layout, engine string) (string, error) {
	sets, err := ListGolden(l)
	if err != nil {
		return "", fmt.Errorf("list golden sets under %s: %w", l.Root, err)
	}
	var newest string
	for _, m := range sets {
		if m.Engine == engine {
			newest = m.Version
		}
	}
	if newest == "" {
		return "", fmt.Errorf("no golden set for engine %q found under %s", engine, l.Root)
	}
	return newest, nil
}
