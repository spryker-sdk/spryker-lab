package snapshot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Metrics records the real-scale numbers the build pipeline measures. These
// confront Phase-0 carried risk #1: real-data size, golden-set build time, and
// OpenSearch cold-recovery after a physical copy at multi-GB scale.
type Metrics struct {
	InstallPublishSeconds int              `json:"install_publish_seconds"`
	SnapshotSeconds       int              `json:"snapshot_seconds"`
	RestoreSeconds        int              `json:"restore_seconds"`
	SizeBytes             map[string]int64 `json:"size_bytes"`
	TotalSizeBytes        int64            `json:"total_size_bytes"`
	SearchDocCount        int64            `json:"search_doc_count"`
	SearchGreen           bool             `json:"search_green"`
}

// Manifest describes one versioned golden set: what produced it, which exact
// engine builds it is format-locked to (digest-pinned images), the in-container
// suite mount path its baked cache paths assume, and the measured build/restore
// metrics.
type Manifest struct {
	Version  string `json:"version"`
	Engine   string `json:"engine"`
	SuiteSHA string `json:"suite_sha"`
	BuiltAt  string `json:"built_at"`
	// AppMountPath is the in-container suite mount path the golden was built
	// at (generate.SuiteMountPath at build time). It is part of the
	// format-lock: Spryker bakes absolute suite paths into data/cache/**
	// during install, so a golden booted at a different mount 500s at runtime
	// (the 2026-07 /app→/data cutover). Older manifests without this field
	// fail Validate — by design; they predate the cutover and are invalid.
	AppMountPath string            `json:"app_mount_path"`
	Images       map[string]string `json:"images"`
	Metrics      Metrics           `json:"metrics"`
}

// Marshal emits deterministic, sorted-key JSON with a trailing newline so a
// fixed manifest is byte-stable (golden-testable). The physical data dirs are
// NOT byte-reproducible; only this metadata is.
func (m Manifest) Marshal() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	// json.Marshal already sorts map keys, so Images/SizeBytes are stable.
	if err := enc.Encode(m); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func ParseManifest(b []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}
	return &m, nil
}

// Validate enforces the format-lock invariants: identity fields present, the
// app mount path recorded, all four physical stores have an image, and every
// image is digest-pinned.
func (m Manifest) Validate() error {
	if m.Version == "" || m.Engine == "" || m.SuiteSHA == "" {
		return fmt.Errorf("manifest missing version/engine/suite_sha")
	}
	if m.AppMountPath == "" {
		return fmt.Errorf("manifest missing app_mount_path (golden predates the suite-mount format-lock; absolute suite paths are baked into its data caches — rebuild the golden set)")
	}
	for _, s := range DataStores {
		img, ok := m.Images[s]
		if !ok || img == "" {
			return fmt.Errorf("manifest missing image for data store %q", s)
		}
		if !strings.Contains(img, "@sha256:") {
			return fmt.Errorf("image %q for %q is not digest-pinned (physical dirs are format-locked to the exact engine build)", img, s)
		}
	}
	return nil
}
