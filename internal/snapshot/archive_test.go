package snapshot

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// makeGoldenSet writes a minimal-but-valid golden set (manifest + a data file
// per store) under a fresh layout root.
func makeGoldenSet(t *testing.T, l Layout, version string) Manifest {
	t.Helper()
	m := Manifest{
		Version:      version,
		Engine:       "mariadb",
		SuiteSHA:     "abc1234",
		BuiltAt:      "2026-07-10T00:00:00Z",
		AppMountPath: "/data",
		Images: map[string]string{
			"db":              "mariadb@sha256:aaaa",
			"session":         "valkey/valkey@sha256:bbbb",
			"key_value_store": "valkey/valkey@sha256:cccc",
			"os":              "opensearchproject/opensearch@sha256:dddd",
		},
		Metrics: Metrics{TotalSizeBytes: 42},
	}
	for _, store := range DataStores {
		dir := l.DataDir(version, store)
		if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "data.bin"), []byte(store+"-payload"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sub", "nested.bin"), []byte(store+"-nested"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	b, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(l.ManifestPath(version), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestExportImport_RoundTrip(t *testing.T) {
	src := NewLayout(t.TempDir())
	want := makeGoldenSet(t, src, "2026-07-10-mariadb")

	var buf bytes.Buffer
	if err := Export(src, "2026-07-10-mariadb", &buf); err != nil {
		t.Fatalf("Export: %v", err)
	}

	dst := NewLayout(t.TempDir())
	got, err := Import(dst, bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if got.Version != want.Version || got.Engine != want.Engine || got.SuiteSHA != want.SuiteSHA {
		t.Errorf("imported manifest = %+v, want %+v", got, want)
	}
	for _, store := range DataStores {
		b, err := os.ReadFile(filepath.Join(dst.DataDir(want.Version, store), "data.bin"))
		if err != nil || string(b) != store+"-payload" {
			t.Errorf("store %s data.bin = %q, %v", store, b, err)
		}
		nested, err := os.ReadFile(filepath.Join(dst.DataDir(want.Version, store), "sub", "nested.bin"))
		if err != nil || string(nested) != store+"-nested" {
			t.Errorf("store %s sub/nested.bin = %q, %v", store, nested, err)
		}
	}
	// The imported set must itself be listable/valid.
	sets, err := ListGolden(dst)
	if err != nil || len(sets) != 1 {
		t.Fatalf("ListGolden after import = %v, %v", sets, err)
	}
}

func TestImport_RefusesExistingVersion(t *testing.T) {
	src := NewLayout(t.TempDir())
	makeGoldenSet(t, src, "v1")
	var buf bytes.Buffer
	if err := Export(src, "v1", &buf); err != nil {
		t.Fatal(err)
	}
	// Import into a store that ALREADY has v1: must refuse, never overwrite.
	if _, err := Import(src, bytes.NewReader(buf.Bytes())); err == nil {
		t.Fatal("expected refusal for an existing version")
	} else if !strings.Contains(err.Error(), "already exists") {
		t.Errorf("want 'already exists' error, got %v", err)
	}
}

func TestExport_RefusesUnknownVersion(t *testing.T) {
	l := NewLayout(t.TempDir())
	var buf bytes.Buffer
	if err := Export(l, "nope", &buf); err == nil {
		t.Fatal("expected error for missing golden set")
	}
}

func TestImport_RefusesGarbage(t *testing.T) {
	l := NewLayout(t.TempDir())
	if _, err := Import(l, strings.NewReader("not a gzip stream")); err == nil {
		t.Fatal("expected error for non-gzip input")
	}
}
