package snapshot

import (
	"flag"
	"os"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "update golden files")

func sampleManifest() Manifest {
	return Manifest{
		Version:      "2026-07-02-mariadb",
		Engine:       "mariadb",
		SuiteSHA:     "abc1234",
		BuiltAt:      "2026-07-02T06:00:00Z",
		AppMountPath: "/data",
		Images: map[string]string{
			"db":              "mariadb@sha256:1111111111111111111111111111111111111111111111111111111111111111",
			"session":         "valkey/valkey@sha256:2222222222222222222222222222222222222222222222222222222222222222",
			"key_value_store": "valkey/valkey@sha256:2222222222222222222222222222222222222222222222222222222222222222",
			"os":              "opensearchproject/opensearch@sha256:3333333333333333333333333333333333333333333333333333333333333333",
		},
		Metrics: Metrics{
			InstallPublishSeconds: 540,
			SnapshotSeconds:       12,
			RestoreSeconds:        3,
			SizeBytes: map[string]int64{
				"db": 1_600_000_000, "session": 40_000_000, "key_value_store": 90_000_000, "os": 2_300_000_000,
			},
			TotalSizeBytes: 4_030_000_000,
			SearchDocCount: 128_540,
			SearchGreen:    true,
		},
	}
}

func TestManifest_Roundtrip(t *testing.T) {
	m := sampleManifest()
	b, err := m.Marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	got, err := ParseManifest(b)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if got.Version != m.Version || got.Metrics.SearchDocCount != m.Metrics.SearchDocCount {
		t.Errorf("roundtrip mismatch: %+v", got)
	}
}

func TestManifest_Golden(t *testing.T) {
	b, err := sampleManifest().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	golden := "testdata/manifest.golden.json"
	if *update {
		if err := os.WriteFile(golden, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run once with -update): %v", err)
	}
	if string(b) != string(want) {
		t.Errorf("manifest mismatch:\n--- got ---\n%s\n--- want ---\n%s", b, want)
	}
}

func TestManifest_Validate(t *testing.T) {
	if err := sampleManifest().Validate(); err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	// Floating tag (no digest) must be rejected — physical dirs are format-locked.
	bad := sampleManifest()
	bad.Images["db"] = "mariadb:11.8"
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "digest") {
		t.Fatalf("expected digest-pin error, got %v", err)
	}
	// Missing a data store must be rejected.
	missing := sampleManifest()
	delete(missing.Images, "key_value_store")
	if err := missing.Validate(); err == nil {
		t.Fatalf("expected error for missing key_value_store image")
	}
	// Missing app mount path must be rejected: Spryker bakes absolute suite
	// paths into data/cache/** at install time, so a golden built at a
	// different mount 500s at runtime — the /app→/data cutover proved verify
	// must catch this, not the running stack.
	noMount := sampleManifest()
	noMount.AppMountPath = ""
	if err := noMount.Validate(); err == nil || !strings.Contains(err.Error(), "app_mount_path") {
		t.Fatalf("expected app_mount_path error, got %v", err)
	}
}
