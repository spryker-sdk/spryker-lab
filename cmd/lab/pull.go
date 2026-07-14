package main

import (
	"fmt"
	"io"

	"spryker-lab/internal/deploy"
	"spryker-lab/internal/generate"
)

// runPull is `lab pull` (CI gap #1): warm every image the generated stack
// will reference so a clean machine or CI runner never trips over
// ResolveImageDigest's missing-local-tag error at generate/up time.
//
// The app image goes through ensureAppImage (pull the published GHCR image
// and retag it as the local tag when absent — same path `lab up` uses); the
// registry sidecars are pulled directly. An image that is already present
// locally is NEVER re-pulled: a tag that moved upstream would advance the
// local digest and format-lock-invalidate every existing golden set, so
// refreshing tags stays a deliberate, manual `docker pull`.
func runPull(cfg *deploy.Config, stdout, stderr io.Writer) int {
	if err := ensureAppImage(stdout); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	images, err := generate.RequiredImages(cfg)
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	pulled, present := 0, 0
	for _, img := range images {
		if _, err := dockerInspect(img); err == nil {
			present++
			continue
		}
		fmt.Fprintf(stdout, "pulling %s...\n", img)
		if err := runCmd("docker", "pull", img); err != nil {
			fmt.Fprintf(stderr, "error: pull %s: %v\n", img, err)
			return 1
		}
		pulled++
	}
	fmt.Fprintf(stdout, "lab pull: %d image(s) pulled, %d already present (present tags are never re-pulled — a moved tag would format-lock-invalidate existing golden sets)\n", pulled, present)
	return 0
}
