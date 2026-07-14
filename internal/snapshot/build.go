package snapshot

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// ParseMetricsEnv reads the KEY=VALUE sidecar build-golden.sh writes.
func ParseMetricsEnv(b []byte) (Metrics, error) {
	m := Metrics{SizeBytes: map[string]int64{}}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch {
		case strings.HasPrefix(k, "SIZE_") && strings.HasSuffix(k, "_BYTES"):
			store := strings.TrimSuffix(strings.TrimPrefix(k, "SIZE_"), "_BYTES")
			m.SizeBytes[store] = atoi64(v)
		case k == "INSTALL_PUBLISH_SECONDS":
			m.InstallPublishSeconds = int(atoi64(v))
		case k == "SNAPSHOT_SECONDS":
			m.SnapshotSeconds = int(atoi64(v))
		case k == "RESTORE_SECONDS":
			m.RestoreSeconds = int(atoi64(v))
		case k == "TOTAL_SIZE_BYTES":
			m.TotalSizeBytes = atoi64(v)
		case k == "SEARCH_DOC_COUNT":
			m.SearchDocCount = atoi64(v)
		case k == "SEARCH_GREEN":
			m.SearchGreen = v == "true"
		}
	}
	return m, sc.Err()
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

// WriteManifest validates and writes manifest.json into the golden set dir.
// appMountPath is the in-container suite mount the golden was built at
// (generate.SuiteMountPath) — part of the format-lock, see Manifest.
func WriteManifest(l Layout, version, engine, suiteSHA, appMountPath string, images map[string]string, m Metrics) error {
	man := Manifest{
		Version:      version,
		Engine:       engine,
		SuiteSHA:     suiteSHA,
		BuiltAt:      time.Now().UTC().Format(time.RFC3339),
		AppMountPath: appMountPath,
		Images:       images,
		Metrics:      m,
	}
	if err := man.Validate(); err != nil {
		return err
	}
	b, err := man.Marshal()
	if err != nil {
		return err
	}
	return os.WriteFile(l.ManifestPath(version), b, 0o644)
}

// DefaultVersion is <date>-<engine>, e.g. 2026-07-02-mariadb.
func DefaultVersion(engine string) string {
	return fmt.Sprintf("%s-%s", time.Now().UTC().Format("2006-01-02"), engine)
}
