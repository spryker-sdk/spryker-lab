package snapshot

import (
	"os"
	"path/filepath"
	"testing"
)

func digestImages(suffix string) map[string]string {
	d := "@sha256:" + suffix
	return map[string]string{"db": "mariadb" + d, "session": "v" + d, "key_value_store": "v" + d, "os": "o" + d}
}

func TestVerifyGoldenForStack(t *testing.T) {
	same := digestImages("1111111111111111111111111111111111111111111111111111111111111111")
	m := &Manifest{Version: "v1", Engine: "mariadb", SuiteSHA: "abc", AppMountPath: "/data", Images: same}
	if err := VerifyGoldenForStack(m, same, "/data"); err != nil {
		t.Fatalf("matching digests + mount path must verify: %v", err)
	}
	// A different DB engine build (different digest) must be refused — physical
	// dirs are format-locked to the exact engine build.
	drift := digestImages("1111111111111111111111111111111111111111111111111111111111111111")
	drift["db"] = "mariadb@sha256:9999999999999999999999999999999999999999999999999999999999999999"
	if err := VerifyGoldenForStack(m, drift, "/data"); err == nil {
		t.Fatal("expected refusal when db image digest drifts from the golden set")
	}
	// A golden built at a different suite mount path must be refused: install
	// bakes absolute paths into data/cache/**, so booting it at another mount
	// 500s at runtime (the /app→/data cutover). The lock must catch it here.
	old := &Manifest{Version: "v1", Engine: "mariadb", SuiteSHA: "abc", AppMountPath: "/app", Images: same}
	if err := VerifyGoldenForStack(old, same, "/data"); err == nil {
		t.Fatal("expected refusal when the golden's app mount path differs from the stack's")
	}
}

// writeGoldenManifest writes a minimal valid manifest.json for version under
// root/<version>/manifest.json, so NewestGolden's directory scan has
// something real to read.
func writeGoldenManifest(t *testing.T, root, version, engine string) {
	t.Helper()
	dir := filepath.Join(root, version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	m := Manifest{
		Version:      version,
		Engine:       engine,
		SuiteSHA:     "abc123",
		AppMountPath: "/data",
		Images:       digestImages("1111111111111111111111111111111111111111111111111111111111111111"),
	}
	b, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestNewestGolden_EngineFilterAndLexicalMax proves both halves of the
// selection rule (amendment 11): only sets whose manifest Engine matches are
// considered, and among those the lexically-max version wins (the
// YYYY-MM-DD-engine naming sorts correctly as a plain string).
func TestNewestGolden_EngineFilterAndLexicalMax(t *testing.T) {
	root := t.TempDir()
	l := NewLayout(root)
	writeGoldenManifest(t, root, "2026-07-01-mariadb", "mariadb")
	writeGoldenManifest(t, root, "2026-07-05-mariadb", "mariadb")
	// A postgres set dated AFTER the newest mariadb one must never win a
	// mariadb selection — the engine filter must apply before the max.
	writeGoldenManifest(t, root, "2026-07-06-postgres", "postgres")

	got, err := NewestGolden(l, "mariadb")
	if err != nil {
		t.Fatalf("NewestGolden: %v", err)
	}
	if got != "2026-07-05-mariadb" {
		t.Errorf("NewestGolden = %q, want %q", got, "2026-07-05-mariadb")
	}
}

// TestNewestGolden_NoMatchingEngine_Errors proves the no-silent-empty
// contract: when no golden set matches the requested engine, NewestGolden
// must return an error rather than an empty version string a caller could
// mistake for "use the default".
func TestNewestGolden_NoMatchingEngine_Errors(t *testing.T) {
	root := t.TempDir()
	l := NewLayout(root)
	writeGoldenManifest(t, root, "2026-07-01-postgres", "postgres")

	if _, err := NewestGolden(l, "mariadb"); err == nil {
		t.Fatal("expected an error when no golden set matches the requested engine")
	}
}

// TestNewestGolden_EmptyRoot_Errors covers the trivial no-sets-at-all case.
func TestNewestGolden_EmptyRoot_Errors(t *testing.T) {
	l := NewLayout(t.TempDir())
	if _, err := NewestGolden(l, "mariadb"); err == nil {
		t.Fatal("expected an error when the golden root has no sets at all")
	}
}
