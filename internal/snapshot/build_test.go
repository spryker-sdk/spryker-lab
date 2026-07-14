package snapshot

import (
	"os"
	"strings"
	"testing"
)

func TestParseMetricsEnv(t *testing.T) {
	env := []byte(strings.Join([]string{
		"SIZE_db_BYTES=1600000000",
		"SIZE_session_BYTES=40000000",
		"SIZE_key_value_store_BYTES=90000000",
		"SIZE_os_BYTES=2300000000",
		"INSTALL_PUBLISH_SECONDS=540",
		"SNAPSHOT_SECONDS=12",
		"TOTAL_SIZE_BYTES=4030000000",
		"SEARCH_DOC_COUNT=128540",
		"SEARCH_GREEN=true",
	}, "\n") + "\n")
	m, err := ParseMetricsEnv(env)
	if err != nil {
		t.Fatalf("ParseMetricsEnv: %v", err)
	}
	if m.InstallPublishSeconds != 540 || m.SnapshotSeconds != 12 {
		t.Errorf("timings wrong: %+v", m)
	}
	if m.SizeBytes["db"] != 1_600_000_000 || m.SizeBytes["os"] != 2_300_000_000 {
		t.Errorf("size_bytes wrong: %+v", m.SizeBytes)
	}
	if m.SearchDocCount != 128_540 || !m.SearchGreen {
		t.Errorf("search metrics wrong: %+v", m)
	}
}

func TestWriteManifest_ValidatesDigest(t *testing.T) {
	l := NewLayout(t.TempDir())
	if err := os.MkdirAll(l.SetDir("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Floating tag must be rejected by the validate-on-write.
	badImages := map[string]string{"db": "mariadb:11.8", "session": "x@sha256:a", "key_value_store": "x@sha256:a", "os": "x@sha256:a"}
	if err := WriteManifest(l, "v1", "mariadb", "abc", "/data", badImages, Metrics{}); err == nil {
		t.Fatal("expected WriteManifest to reject a non-digest image")
	}
	// Good images write and re-parse.
	d := "@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	good := map[string]string{"db": "mariadb" + d, "session": "v" + d, "key_value_store": "v" + d, "os": "o" + d}
	if err := WriteManifest(l, "v1", "mariadb", "abc", "/data", good, Metrics{TotalSizeBytes: 42}); err != nil {
		t.Fatalf("WriteManifest: %v", err)
	}
	b, err := os.ReadFile(l.ManifestPath("v1"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseManifest(b)
	if err != nil || m.Engine != "mariadb" || m.Metrics.TotalSizeBytes != 42 {
		t.Fatalf("re-parsed manifest wrong: %+v err=%v", m, err)
	}
}

func TestDefaultVersion(t *testing.T) {
	v := DefaultVersion("mariadb")
	if !strings.HasSuffix(v, "-mariadb") || len(v) < len("2006-01-02-mariadb") {
		t.Errorf("DefaultVersion = %q", v)
	}
}
