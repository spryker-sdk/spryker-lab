package snapshot

import (
	"encoding/json"
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// composeServiceForStore maps a golden-set store key to the compose service
// name that owns its data dir. Two valkey services map to two distinct stores.
var composeServiceForStore = map[string]string{
	"db":              "database",
	"session":         "session",
	"key_value_store": "key_value_store",
	"os":              "search",
}

type composeDoc struct {
	Services map[string]struct {
		Image string `yaml:"image"`
	} `yaml:"services"`
}

// StoreServiceImages reads compose.yml and returns store-key -> image (tag form).
func StoreServiceImages(composePath string) (map[string]string, error) {
	b, err := os.ReadFile(composePath)
	if err != nil {
		return nil, fmt.Errorf("read compose: %w", err)
	}
	var doc composeDoc
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("parse compose: %w", err)
	}
	out := map[string]string{}
	for store, svc := range composeServiceForStore {
		s, ok := doc.Services[svc]
		if !ok || s.Image == "" {
			return nil, fmt.Errorf("compose service %q (for store %q) missing or has no image", svc, store)
		}
		out[store] = s.Image
	}
	return out, nil
}

// ResolveDigest parses `docker image inspect` JSON and returns repo@sha256:…
func ResolveDigest(inspectJSON []byte) (string, error) {
	var arr []struct {
		RepoDigests []string `json:"RepoDigests"`
	}
	if err := json.Unmarshal(inspectJSON, &arr); err != nil {
		return "", fmt.Errorf("parse image inspect: %w", err)
	}
	if len(arr) == 0 || len(arr[0].RepoDigests) == 0 {
		return "", fmt.Errorf("image has no RepoDigests — not digest-pinned (pull by digest, do not build locally untagged)")
	}
	return arr[0].RepoDigests[0], nil
}

// ResolveStoreDigests resolves every data store's image to its digest. inspect is
// injected (a wrapper over `docker image inspect`) so this is unit-testable.
func ResolveStoreDigests(composePath string, inspect func(image string) ([]byte, error)) (map[string]string, error) {
	images, err := StoreServiceImages(composePath)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for store, img := range images {
		j, err := inspect(img)
		if err != nil {
			return nil, fmt.Errorf("inspect %s: %w", img, err)
		}
		d, err := ResolveDigest(j)
		if err != nil {
			return nil, fmt.Errorf("digest for %s: %w", img, err)
		}
		out[store] = d
	}
	return out, nil
}
