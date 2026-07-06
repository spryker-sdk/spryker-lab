package generate

import (
	"bytes"
	"crypto/sha256"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
)

// fakeResolveImageDigest is a deterministic, docker-free stand-in for
// dockerResolveImageDigest: it hashes ref itself, so golden files stay
// stable without ever touching a real daemon. AppImage simulates the
// real never-pushed, local-only case (no RepoDigests): it returns ref
// unchanged, matching dockerResolveImageDigest's actual behavior so the
// compose golden reflects that app/cli services carry a plain tag while
// registry-backed sidecars/proxy stay digest-pinned.
func fakeResolveImageDigest(ref string) (string, error) {
	if ref == AppImage {
		return ref, nil
	}
	sum := sha256.Sum256([]byte(ref))
	name, _, _ := strings.Cut(ref, ":")
	return fmt.Sprintf("%s@sha256:%x", name, sum), nil
}

// TestMain installs the fake digest resolver package-wide before any test
// runs, so no test in this package can ever shell out to a real docker
// daemon (amendment 6's injectable-resolver requirement). Custom TestMain
// bypasses the testing package's automatic flag parsing, so it must call
// flag.Parse itself — compose_test.go/appenv_test.go's `-update` flag
// depends on it.
func TestMain(m *testing.M) {
	flag.Parse()
	ResolveImageDigest = fakeResolveImageDigest
	os.Exit(m.Run())
}

func TestDatabaseImage(t *testing.T) {
	cases := []struct {
		engine, version, want string
		wantErr               bool
	}{
		{"mysql", "mariadb-11.8", "mariadb:11.8", false},
		{"mariadb", "mariadb-10.4", "mariadb:10.4", false},
		{"postgres", "", "postgres:17-alpine", false},
		{"oracle", "", "", true},
	}
	for _, c := range cases {
		got, err := DatabaseImage(c.engine, c.version)
		if c.wantErr {
			if err == nil {
				t.Errorf("DatabaseImage(%q,%q): expected error", c.engine, c.version)
			}
			continue
		}
		if err != nil {
			t.Errorf("DatabaseImage(%q,%q): %v", c.engine, c.version, err)
		}
		if got != c.want {
			t.Errorf("DatabaseImage(%q,%q) = %q, want %q", c.engine, c.version, got, c.want)
		}
	}
}

// TestParseDigestInspectOutput exercises the pure parsing/fallback logic
// dockerResolveImageDigest delegates to, without shelling out to docker.
func TestParseDigestInspectOutput(t *testing.T) {
	t.Run("prefers first RepoDigest", func(t *testing.T) {
		out := `["mariadb@sha256:aaaa","mariadb@sha256:bbbb"]|sha256:cccc`
		got, err := parseDigestInspectOutput("mariadb:11.8", out, io.Discard)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := "mariadb@sha256:aaaa"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	t.Run("returns plain ref and warns when RepoDigests empty (never-pushed local image)", func(t *testing.T) {
		out := `[]|sha256:dddd`
		var warn bytes.Buffer
		got, err := parseDigestInspectOutput("spryker-lab/app:local", out, &warn)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if want := "spryker-lab/app:local"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
		if msg := warn.String(); !strings.Contains(msg, "spryker-lab/app:local") || !strings.Contains(msg, "never pushed") {
			t.Errorf("warning = %q, want it to name the ref and mention never pushed", msg)
		}
	})
	t.Run("errors when neither RepoDigests nor Id present", func(t *testing.T) {
		if _, err := parseDigestInspectOutput("x:y", "[]|", io.Discard); err == nil {
			t.Error("expected error, got nil")
		}
	})
	t.Run("errors on malformed inspect output", func(t *testing.T) {
		if _, err := parseDigestInspectOutput("x:y", "not-the-expected-format", io.Discard); err == nil {
			t.Error("expected error, got nil")
		}
	})
	t.Run("errors on malformed RepoDigests JSON", func(t *testing.T) {
		if _, err := parseDigestInspectOutput("x:y", "not-json|sha256:dddd", io.Discard); err == nil {
			t.Error("expected error, got nil")
		}
	})
}

func TestPinnedImages(t *testing.T) {
	if BrokerImage != "rabbitmq:4.1-management-alpine" {
		t.Errorf("BrokerImage = %q", BrokerImage)
	}
	if SessionImage != "valkey/valkey:8-alpine" || KeyValueStoreImage != "valkey/valkey:8-alpine" {
		t.Errorf("valkey images wrong: %q / %q", SessionImage, KeyValueStoreImage)
	}
	if SearchImage != "opensearchproject/opensearch:1.3.20" {
		t.Errorf("SearchImage = %q", SearchImage)
	}
}
