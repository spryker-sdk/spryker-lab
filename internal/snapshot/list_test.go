package snapshot

import (
	"os"
	"testing"
)

func TestListGolden(t *testing.T) {
	l := NewLayout(t.TempDir())
	d := "@sha256:1111111111111111111111111111111111111111111111111111111111111111"
	imgs := map[string]string{"db": "m" + d, "session": "v" + d, "key_value_store": "v" + d, "os": "o" + d}
	for _, v := range []string{"2026-06-01-mariadb", "2026-07-02-mariadb"} {
		if err := os.MkdirAll(l.SetDir(v), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := WriteManifest(l, v, "mariadb", "sha", "/data", imgs, Metrics{TotalSizeBytes: 1}); err != nil {
			t.Fatal(err)
		}
	}
	// a junk dir with no manifest must be skipped, not error
	if err := os.MkdirAll(l.SetDir("junk"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := ListGolden(l)
	if err != nil {
		t.Fatalf("ListGolden: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 valid golden sets, got %d", len(got))
	}
	if got[len(got)-1].Version != "2026-07-02-mariadb" {
		t.Errorf("expected newest last, got %q", got[len(got)-1].Version)
	}
}
