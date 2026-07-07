package snapshot

import (
	"os"
	"path/filepath"
	"testing"
)

const composeSample = `services:
  database:
    image: mariadb:11.8
  session:
    image: valkey/valkey:8-alpine
  key_value_store:
    image: valkey/valkey:8-alpine
  broker:
    image: cloudamqp/lavinmq:2.0.0
  search:
    image: opensearchproject/opensearch:1.3.20
  mail:
    image: axllent/mailpit:latest
`

// composeSampleDigestPinned mirrors the REAL generated compose.yml: every image
// is pinned by digest at generate time and the broker is RabbitMQ, not LavinMQ.
const composeSampleDigestPinned = `services:
  database:
    image: mariadb:11.8@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa
  session:
    image: valkey/valkey:8-alpine@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
  key_value_store:
    image: valkey/valkey:8-alpine@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb
  broker:
    image: rabbitmq:4.1-management-alpine@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc
  search:
    image: opensearchproject/opensearch:1.3.20@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd
  mail:
    image: axllent/mailpit:latest@sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee
`

func writeComposeContent(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "compose.yml")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeCompose(t *testing.T) string {
	t.Helper()
	return writeComposeContent(t, composeSample)
}

func TestStoreServiceImages(t *testing.T) {
	got, err := StoreServiceImages(writeCompose(t))
	if err != nil {
		t.Fatalf("StoreServiceImages: %v", err)
	}
	want := map[string]string{
		"db":              "mariadb:11.8",
		"session":         "valkey/valkey:8-alpine",
		"key_value_store": "valkey/valkey:8-alpine",
		"os":              "opensearchproject/opensearch:1.3.20",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("store %q = %q, want %q", k, got[k], v)
		}
	}
}

// TestStoreServiceImages_DigestPinned proves that when the generated compose.yml
// pins every image by digest (the real-world shape produced at generate time,
// with a RabbitMQ broker rather than the sample's LavinMQ), StoreServiceImages
// returns the digest-pinned refs intact rather than stripping or mangling them.
func TestStoreServiceImages_DigestPinned(t *testing.T) {
	got, err := StoreServiceImages(writeComposeContent(t, composeSampleDigestPinned))
	if err != nil {
		t.Fatalf("StoreServiceImages: %v", err)
	}
	want := map[string]string{
		"db":              "mariadb:11.8@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"session":         "valkey/valkey:8-alpine@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"key_value_store": "valkey/valkey:8-alpine@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"os":              "opensearchproject/opensearch:1.3.20@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("store %q = %q, want %q", k, got[k], v)
		}
	}
}

func TestResolveDigest(t *testing.T) {
	j := []byte(`[{"RepoDigests":["mariadb@sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca"]}]`)
	got, err := ResolveDigest(j)
	if err != nil {
		t.Fatalf("ResolveDigest: %v", err)
	}
	if got != "mariadb@sha256:abcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabcabca" {
		t.Errorf("digest = %q", got)
	}
	if _, err := ResolveDigest([]byte(`[{"RepoDigests":[]}]`)); err == nil {
		t.Error("expected error when image has no RepoDigests (not digest-pinned)")
	}
}

func TestResolveStoreDigests_Injected(t *testing.T) {
	inspect := func(image string) ([]byte, error) {
		// deterministic fake digest per image
		return []byte(`[{"RepoDigests":["` + image + `@sha256:1111111111111111111111111111111111111111111111111111111111111111"]}]`), nil
	}
	got, err := ResolveStoreDigests(writeCompose(t), inspect)
	if err != nil {
		t.Fatalf("ResolveStoreDigests: %v", err)
	}
	for _, s := range DataStores {
		if got[s] == "" {
			t.Errorf("missing digest for %q", s)
		}
	}
}
