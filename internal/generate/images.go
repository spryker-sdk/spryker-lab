package generate

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

// Pinned sidecar images (Phase-0 decisions). Broker substitutes LavinMQ for the
// deploy file's declared RabbitMQ, on the same AMQP 0-9-1 + management-API contract.
const (
	BrokerImage        = "cloudamqp/lavinmq:2.0.0"
	SessionImage       = "valkey/valkey:8-alpine"
	KeyValueStoreImage = "valkey/valkey:8-alpine"
	SearchImage        = "opensearchproject/opensearch:1.3.20"
	MailImage          = "axllent/mailpit:latest" // non-persistent sink; pin in a later slice
)

// ResolveImageDigest resolves ref (e.g. "mariadb:11.8") to a locally-pinned
// "<name>@sha256:..." reference by consulting the local Docker daemon at
// generate time (amendment 6) — Compose() calls this for every emitted
// image so compose.yml never carries a hand-written, driftable tag.
//
// Tests MUST override this package variable with a stub; it must never be
// exercised by `go test` against a real daemon (see images_test.go's
// TestMain).
var ResolveImageDigest = dockerResolveImageDigest

// dockerResolveImageDigest shells out to `docker image inspect` and extracts
// the pinned reference via parseDigestInspectOutput. It returns a clear,
// ref-naming error if the image isn't present in the local daemon at all —
// Generate() must fail loudly rather than silently emit an unpinned ref.
func dockerResolveImageDigest(ref string) (string, error) {
	out, err := exec.Command("docker", "image", "inspect", ref, "--format", "{{json .RepoDigests}}|{{.Id}}").Output()
	if err != nil {
		return "", fmt.Errorf("resolve digest for image %q: not found in local docker daemon (docker pull/build it first): %w", ref, err)
	}
	return parseDigestInspectOutput(ref, string(out))
}

// parseDigestInspectOutput extracts the pinned "<name>@sha256:..." reference
// from `docker image inspect --format '{{json .RepoDigests}}|{{.Id}}'`
// output. It prefers the first registry RepoDigest (portable across
// machines that pulled the same tag); if RepoDigests is empty — a locally
// built image that was never pushed/pulled, e.g. AppImage — it falls back to
// the image's own content ID, which is still content-addressed: rebuilding
// the image changes the pin and forces regeneration.
func parseDigestInspectOutput(ref, out string) (string, error) {
	line := strings.TrimSpace(out)
	repoJSON, id, ok := strings.Cut(line, "|")
	if !ok {
		return "", fmt.Errorf("resolve digest for image %q: unexpected docker inspect output %q", ref, out)
	}
	var repoDigests []string
	if err := json.Unmarshal([]byte(repoJSON), &repoDigests); err != nil {
		return "", fmt.Errorf("resolve digest for image %q: parse RepoDigests: %w", ref, err)
	}
	if len(repoDigests) > 0 {
		return repoDigests[0], nil
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return "", fmt.Errorf("resolve digest for image %q: no RepoDigests and no image Id", ref)
	}
	name, _, _ := strings.Cut(ref, ":")
	return name + "@" + id, nil
}

// DatabaseImage maps the deploy file's database engine/version to a pinned image.
func DatabaseImage(engine, version string) (string, error) {
	switch engine {
	case "mysql", "mariadb":
		v := strings.TrimPrefix(version, "mariadb-")
		if v == "" {
			v = "11.8"
		}
		return "mariadb:" + v, nil
	case "postgres":
		return "postgres:17-alpine", nil
	default:
		return "", fmt.Errorf("unsupported database engine %q", engine)
	}
}
