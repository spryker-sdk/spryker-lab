package snapshot

import (
	"bytes"
	"os"
	"strings"
	"testing"
)

// writeGoldenSet writes a minimal valid golden set (manifest only — the
// physical data dirs are irrelevant to prune's directory-removal logic) at
// root/<version>.
func writeGoldenSet(t *testing.T, l Layout, version string) {
	t.Helper()
	if err := os.MkdirAll(l.SetDir(version), 0o755); err != nil {
		t.Fatal(err)
	}
	d := "@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	imgs := map[string]string{"db": "m" + d, "session": "v" + d, "key_value_store": "v" + d, "os": "o" + d}
	if err := WriteManifest(l, version, "mariadb", "sha", "/data", imgs, Metrics{TotalSizeBytes: 1}); err != nil {
		t.Fatal(err)
	}
}

// TestPruneGolden_KeepsNewestRemovesRest proves the retention rule (amendment
// 13): among VALID golden sets, the <keep> lexically-newest survive and the
// rest are removed from disk, with the removed manifests reported back for
// the cmd layer to print.
func TestPruneGolden_KeepsNewestRemovesRest(t *testing.T) {
	root := t.TempDir()
	l := NewLayout(root)
	versions := []string{"2026-05-01-mariadb", "2026-06-01-mariadb", "2026-07-01-mariadb"}
	for _, v := range versions {
		writeGoldenSet(t, l, v)
	}
	// a junk dir with no manifest must never be touched
	if err := os.MkdirAll(l.SetDir("junk"), 0o755); err != nil {
		t.Fatal(err)
	}

	var warn bytes.Buffer
	removed, err := PruneGolden(l, 2, &warn)
	if err != nil {
		t.Fatalf("PruneGolden: %v", err)
	}
	if len(removed) != 1 || removed[0].Version != "2026-05-01-mariadb" {
		t.Fatalf("expected only the oldest set removed, got %+v", removed)
	}
	if _, err := os.Stat(l.SetDir("2026-05-01-mariadb")); !os.IsNotExist(err) {
		t.Errorf("expected 2026-05-01-mariadb to be removed from disk")
	}
	for _, v := range []string{"2026-06-01-mariadb", "2026-07-01-mariadb"} {
		if _, err := os.Stat(l.SetDir(v)); err != nil {
			t.Errorf("expected %s to survive prune: %v", v, err)
		}
	}
	if _, err := os.Stat(l.SetDir("junk")); err != nil {
		t.Errorf("expected junk dir to survive prune untouched: %v", err)
	}
	if !strings.Contains(warn.String(), "junk") {
		t.Errorf("expected a warning line naming the skipped junk dir, got %q", warn.String())
	}
}

// TestPruneGolden_FewerThanKeep_NoOp proves prune is a no-op (nothing
// removed, no error) when there are already fewer valid sets than --keep.
func TestPruneGolden_FewerThanKeep_NoOp(t *testing.T) {
	root := t.TempDir()
	l := NewLayout(root)
	writeGoldenSet(t, l, "2026-07-01-mariadb")

	removed, err := PruneGolden(l, 2, nil)
	if err != nil {
		t.Fatalf("PruneGolden: %v", err)
	}
	if len(removed) != 0 {
		t.Fatalf("expected no removals, got %+v", removed)
	}
	if _, err := os.Stat(l.SetDir("2026-07-01-mariadb")); err != nil {
		t.Errorf("expected the only set to survive: %v", err)
	}
}

// writeManifestClaiming writes a manifest.json into root/<dirName> whose
// self-reported Version field is claimVersion — deliberately NOT via
// WriteManifest (which resolves the write path FROM the version and would
// itself traverse for a hostile version string). This is the impostor /
// traversal fixture: a directory whose manifest lies about its identity.
func writeManifestClaiming(t *testing.T, l Layout, dirName, claimVersion string) {
	t.Helper()
	if err := os.MkdirAll(l.SetDir(dirName), 0o755); err != nil {
		t.Fatal(err)
	}
	d := "@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	m := Manifest{
		Version:  claimVersion,
		Engine:   "mariadb",
		SuiteSHA: "sha",
		Images:   map[string]string{"db": "m" + d, "session": "v" + d, "key_value_store": "v" + d, "os": "o" + d},
		Metrics:  Metrics{TotalSizeBytes: 1},
	}
	b, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.SetDir(dirName)+"/manifest.json", b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestListGolden_VersionDirNameMismatch_Skipped proves dir-name-is-truth:
// a directory whose manifest self-reports a DIFFERENT version (an impostor —
// e.g. a manual copy of a golden dir) is not a valid golden set and must be
// skipped by the one shared scan, so list/prune/seed all agree.
func TestListGolden_VersionDirNameMismatch_Skipped(t *testing.T) {
	root := t.TempDir()
	l := NewLayout(root)
	writeGoldenSet(t, l, "2026-07-01-mariadb")
	writeManifestClaiming(t, l, "impostor-copy", "2026-07-01-mariadb")

	got, err := ListGolden(l)
	if err != nil {
		t.Fatalf("ListGolden: %v", err)
	}
	if len(got) != 1 || got[0].Version != "2026-07-01-mariadb" {
		t.Fatalf("expected only the genuine set, got %+v", got)
	}
}

// TestPruneGolden_ImpostorClaimingExistingVersion_RealSetSurvives is the
// reviewer's live repro: a stray dir whose manifest claims an EXISTING
// version must never cause prune to RemoveAll the real set of that version.
// The impostor is skipped with a warning; the real newest set survives; only
// the genuinely-old set is removed.
func TestPruneGolden_ImpostorClaimingExistingVersion_RealSetSurvives(t *testing.T) {
	root := t.TempDir()
	l := NewLayout(root)
	writeGoldenSet(t, l, "2026-05-01-mariadb")
	writeGoldenSet(t, l, "2026-07-01-mariadb")
	writeManifestClaiming(t, l, "impostor-copy", "2026-07-01-mariadb")

	var warn bytes.Buffer
	removed, err := PruneGolden(l, 1, &warn)
	if err != nil {
		t.Fatalf("PruneGolden: %v", err)
	}
	if len(removed) != 1 || removed[0].Version != "2026-05-01-mariadb" {
		t.Fatalf("expected only the genuine old set removed, got %+v", removed)
	}
	if _, err := os.Stat(l.SetDir("2026-07-01-mariadb")); err != nil {
		t.Errorf("expected the REAL newest set to survive the impostor: %v", err)
	}
	if _, err := os.Stat(l.SetDir("impostor-copy")); err != nil {
		t.Errorf("expected the impostor dir to be skipped, never deleted: %v", err)
	}
	if !strings.Contains(warn.String(), "impostor-copy") {
		t.Errorf("expected a warning naming the impostor dir, got %q", warn.String())
	}
}

// TestPruneGolden_TraversalVersion_NothingOutsideRootTouched proves a
// manifest self-reporting a path-traversal version ("../../x") can never
// steer RemoveAll outside the golden root: the hostile dir is skipped (its
// version can never equal its dir name), and a sentinel planted at the
// traversal target survives.
func TestPruneGolden_TraversalVersion_NothingOutsideRootTouched(t *testing.T) {
	outer := t.TempDir()
	root := outer + "/a/b"
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	l := NewLayout(root)
	// The traversal target root/../../x == outer/x — plant a sentinel there.
	if err := os.MkdirAll(outer+"/x", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outer+"/x/sentinel", []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeGoldenSet(t, l, "2026-06-01-mariadb")
	writeGoldenSet(t, l, "2026-07-01-mariadb")
	writeManifestClaiming(t, l, "evil", "../../x")

	var warn bytes.Buffer
	removed, err := PruneGolden(l, 1, &warn)
	if err != nil {
		t.Fatalf("PruneGolden: %v", err)
	}
	if len(removed) != 1 || removed[0].Version != "2026-06-01-mariadb" {
		t.Fatalf("expected only the old genuine set removed, got %+v", removed)
	}
	if _, err := os.Stat(outer + "/x/sentinel"); err != nil {
		t.Errorf("expected the outside-root sentinel to survive: %v", err)
	}
	if _, err := os.Stat(l.SetDir("evil")); err != nil {
		t.Errorf("expected the hostile dir to be skipped, never deleted: %v", err)
	}
	if !strings.Contains(warn.String(), "evil") {
		t.Errorf("expected a warning naming the hostile dir, got %q", warn.String())
	}
}

// TestPruneGolden_KeepZero_Errors proves the refuse-to-delete-everything
// guard (amendment 13): --keep 0 must error, not silently wipe every set.
func TestPruneGolden_KeepZero_Errors(t *testing.T) {
	root := t.TempDir()
	l := NewLayout(root)
	writeGoldenSet(t, l, "2026-07-01-mariadb")

	if _, err := PruneGolden(l, 0, nil); err == nil {
		t.Fatal("expected an error for --keep 0")
	}
	if _, err := os.Stat(l.SetDir("2026-07-01-mariadb")); err != nil {
		t.Errorf("expected the set to survive a refused prune: %v", err)
	}
}
