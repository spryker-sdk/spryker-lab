package generate

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"spryker-lab/internal/deploy"
)

// Pinned sidecar images (Phase-0 decisions). Broker uses RabbitMQ-with-
// management (Phase-0's designated fallback, adopted on Phase-1 validation):
// LavinMQ's mgmt-API queue JSON omits the `messages_ready` field Spryker's
// queue Manager reads (QueueInfo → `queue:queue:purge-all`, the RabbitMq queue
// message-checker), so LavinMQ boots but can't complete the stock install's
// queue admin. RabbitMQ 4.1 returns the field and passes the install unmodified
// on the same AMQP 0-9-1 + management-API contract.
const (
	BrokerImage        = "rabbitmq:4.1-management-alpine"
	SessionImage       = "valkey/valkey:8-alpine"
	KeyValueStoreImage = "valkey/valkey:8-alpine"
	SearchImage        = "opensearchproject/opensearch:1.3.20"
	MailImage          = "axllent/mailpit:latest" // non-persistent sink; pin in a later slice
)

// ResolveImageDigest resolves ref (e.g. "mariadb:11.8") to a locally-pinned
// "<name>@sha256:..." reference by consulting the local Docker daemon at
// generate time (amendment 6) — Compose() calls this for every emitted
// image so compose.yml never carries a hand-written, driftable tag. Digest
// pinning applies to registry-pulled images (the 1a sidecars, the front-proxy):
// a locally-built image that was never pushed/pulled (e.g. AppImage) has no
// registry digest to pin to and is returned unchanged — see
// parseDigestInspectOutput.
//
// Tests MUST override this package variable with a stub; it must never be
// exercised by `go test` against a real daemon (see images_test.go's
// TestMain).
var ResolveImageDigest = dockerResolveImageDigest

// dockerResolveImageDigest shells out to `docker image inspect` and extracts
// the pinned reference via parseDigestInspectOutput. It returns a clear,
// ref-naming error if the image isn't present in the local daemon at all —
// Generate() must fail loudly rather than silently emit an unpinned ref. When
// the image exists locally but was never pushed/pulled (no RepoDigests), it
// does not error: it emits the plain ref and warns on stderr (see
// parseDigestInspectOutput).
func dockerResolveImageDigest(ref string) (string, error) {
	out, err := exec.Command("docker", "image", "inspect", ref, "--format", "{{json .RepoDigests}}|{{.Id}}").Output()
	if err != nil {
		return "", fmt.Errorf("resolve digest for image %q: not found in local docker daemon (docker pull/build it first): %w", ref, err)
	}
	return parseDigestInspectOutput(ref, string(out), os.Stderr)
}

// parseDigestInspectOutput extracts the pinned "<name>@sha256:..." reference
// from `docker image inspect --format '{{json .RepoDigests}}|{{.Id}}'`
// output, for images resolved from a registry (amendment 6's sidecars and
// the front-proxy) — it prefers the first RepoDigest so the pin is portable
// across machines that pulled the same tag.
//
// A locally-built image that was never pushed/pulled (e.g. AppImage) has no
// RepoDigests. It is NOT safe to fall back to the image's own content .Id
// here: `docker compose` resolves a "name@sha256:..." reference only against
// RepoDigests (registry manifest digests), never against .Id, so emitting
// "name@sha256:<Id>" produces a reference the local daemon cannot resolve —
// `docker compose up` then tries to pull it from a registry that has never
// heard of the image and fails ("pull access denied ... repository does not
// exist"). A local-only image is inherently tag-addressed, not
// digest-addressable, in compose. So for that case this returns ref
// unchanged and writes a warning to warn instead of pinning. (Content-locking
// a local-only image by its .Id is a real, separate need — the 1d manifest
// can do that outside of compose's image field — but is out of scope here.)
func parseDigestInspectOutput(ref, out string, warn io.Writer) (string, error) {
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
	fmt.Fprintf(warn, "warning: image %s has no registry digest (never pushed); emitting unpinned local tag\n", ref)
	return ref, nil
}

// RequiredImages lists every registry image the generated stack for cfg will
// reference — the datastore/broker/mail sidecars, the front proxy, and the
// assets builder — deduped, in emission order. The app image is deliberately
// NOT included: it is locally built or pulled+retagged by cmd/lab's
// ensureAppImage, not a plain registry tag. `lab pull` warms these so
// ResolveImageDigest never hits its missing-local-tag error on a clean
// machine or CI runner (CI gap #1).
func RequiredImages(cfg *deploy.Config) ([]string, error) {
	db, err := DatabaseImage(cfg.Services.Database.Engine, cfg.Services.Database.Version)
	if err != nil {
		return nil, err
	}
	all := []string{db, BrokerImage, SessionImage, KeyValueStoreImage, SearchImage, MailImage, ProxyImage, NodeImage}
	seen := make(map[string]bool, len(all))
	out := make([]string, 0, len(all))
	for _, img := range all {
		if !seen[img] {
			seen[img] = true
			out = append(out, img)
		}
	}
	return out, nil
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
