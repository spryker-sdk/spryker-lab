package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"spryker-lab/internal/generate"
)

const pullFixtureDeploy = "../../internal/deploy/testdata/deploy.dev.yml"

// TestRun_Pull_PullsEveryMissingImage proves `lab pull` warms a clean
// machine: with nothing present locally, every registry sidecar image is
// docker-pulled and the app image is pulled from GHCR + retagged (the
// ensureAppImage path) — so a fresh runner's next `lab generate`/`lab up`
// never hits ResolveImageDigest's missing-local-tag error (CI gap #1).
func TestRun_Pull_PullsEveryMissingImage(t *testing.T) {
	prevRunCmd, prevInspect := runCmd, dockerInspect
	t.Cleanup(func() { runCmd, dockerInspect = prevRunCmd, prevInspect })

	dockerInspect = func(image string) ([]byte, error) {
		return nil, fmt.Errorf("no such image: %s", image)
	}
	var calls [][]string
	runCmd = func(name string, args ...string) error {
		calls = append(calls, append([]string{name}, args...))
		return nil
	}

	var out, errBuf bytes.Buffer
	code := run([]string{"pull", "--deploy", pullFixtureDeploy}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("pull exited %d (stderr=%q)", code, errBuf.String())
	}

	joined := ""
	for _, c := range calls {
		joined += strings.Join(c, " ") + "\n"
	}
	// The app image: pulled from GHCR and retagged as the local tag.
	if !strings.Contains(joined, "docker pull "+generate.PublishedAppImage) {
		t.Errorf("expected published app image pull, got:\n%s", joined)
	}
	if !strings.Contains(joined, "docker tag "+generate.PublishedAppImage+" "+generate.AppImage) {
		t.Errorf("expected app image retag, got:\n%s", joined)
	}
	// Every registry sidecar the generator will reference.
	for _, img := range []string{
		"mariadb:", "rabbitmq:4.1-management-alpine", "valkey/valkey:8-alpine",
		"opensearchproject/opensearch:1.3.20", "axllent/mailpit:latest",
		"caddy:2-alpine", "node:24",
	} {
		if !strings.Contains(joined, "docker pull "+img) {
			t.Errorf("expected pull of %s, got:\n%s", img, joined)
		}
	}
	// Deduped: the two valkey sidecars share one image — exactly one pull.
	if n := strings.Count(joined, "docker pull valkey/valkey:8-alpine"); n != 1 {
		t.Errorf("valkey image pulled %d times, want exactly 1", n)
	}
}

// TestRun_Pull_SkipsPresentImages proves `lab pull` never re-pulls an image
// that is already present locally: a tag that moved upstream would advance the
// local digest and format-lock-invalidate every existing golden set, so
// refreshing tags stays a deliberate, manual `docker pull`.
func TestRun_Pull_SkipsPresentImages(t *testing.T) {
	prevRunCmd, prevInspect := runCmd, dockerInspect
	t.Cleanup(func() { runCmd, dockerInspect = prevRunCmd, prevInspect })

	dockerInspect = identityDockerInspect // everything already present
	var calls [][]string
	runCmd = func(name string, args ...string) error {
		calls = append(calls, append([]string{name}, args...))
		return nil
	}

	var out, errBuf bytes.Buffer
	code := run([]string{"pull", "--deploy", pullFixtureDeploy}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("pull exited %d (stderr=%q)", code, errBuf.String())
	}
	if len(calls) != 0 {
		t.Errorf("expected no docker calls when all images are present, got %v", calls)
	}
}

// TestRun_Pull_FailedPullIsFatal proves a failing pull surfaces as exit 1 —
// CI must fail the warm-up step loudly, not discover the gap at generate time.
func TestRun_Pull_FailedPullIsFatal(t *testing.T) {
	prevRunCmd, prevInspect := runCmd, dockerInspect
	t.Cleanup(func() { runCmd, dockerInspect = prevRunCmd, prevInspect })

	dockerInspect = func(image string) ([]byte, error) {
		return nil, fmt.Errorf("no such image: %s", image)
	}
	runCmd = func(name string, args ...string) error {
		return fmt.Errorf("network down")
	}

	var out, errBuf bytes.Buffer
	if code := run([]string{"pull", "--deploy", pullFixtureDeploy}, &out, &errBuf); code != 1 {
		t.Fatalf("pull exit = %d, want 1", code)
	}
}
