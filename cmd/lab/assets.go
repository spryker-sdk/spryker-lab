package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"spryker-lab/internal/stack"
)

// suiteDirForMount resolves the suite checkout path the assets service's
// own bind mount uses (${SUITE_DIR:-../suite}, in
// internal/generate.AssetsService/AppServices) so the first-boot marker
// check (assetsBuilt) inspects exactly the same suite tree the container
// would see at /app. docker compose resolves a relative volume source
// relative to the compose project directory — the directory holding the -f
// compose.yml file, i.e. outDir, since `lab up`/`lab assets` never pass
// --project-directory — so this mirrors that: an absolute SUITE_DIR
// override is used verbatim (matching compose's own env-substitution for an
// absolute value); anything else (including the "../suite" default) is
// joined against outDir. Host-side and allocation-cheap: no docker invoked.
func suiteDirForMount(outDir string) string {
	v := os.Getenv("SUITE_DIR")
	if v == "" {
		v = "../suite"
	}
	if filepath.IsAbs(v) {
		return v
	}
	return filepath.Join(outDir, v)
}

// assetsBuilt reports whether the suite's frontend assets have already been
// built: public/Yves/assets exists and is non-empty (Task 4's first-boot
// marker). A worktree seeded via the APFS clonefile path (design) clones
// node_modules and this directory along with the code, so it is already
// present on the very first `lab up` and the build never re-triggers; a
// bare `git worktree add` (or any suite checkout with node_modules never
// installed) starts with no marker and needs one first build. Presence
// alone is not enough — an empty directory (e.g. a stale mkdir with no
// actual build output) still counts as not built.
func assetsBuilt(suiteDir string) bool {
	entries, err := os.ReadDir(filepath.Join(suiteDir, "public", "Yves", "assets"))
	if err != nil {
		return false
	}
	return len(entries) > 0
}

// runAssetsBuild runs the same profile-gated `docker compose ... run --rm
// assets` invocation `lab assets` and `lab up`'s first-boot trigger both
// dispatch, through the shared runCmd seam (never exec.Command directly),
// wrapping any failure with a message naming the assets build so callers'
// stderr output stays greppable.
func runAssetsBuild(project, outDir string) error {
	if err := runCmd("docker", stack.AssetsRunArgs(project, outDir)...); err != nil {
		return fmt.Errorf("assets build: %w", err)
	}
	return nil
}

// runAssetsCmd is `lab assets`: dispatches the one-shot frontend builder
// (docker compose --profile build run --rm assets) directly, exiting 0 on
// success and propagating the failure otherwise — the same invocation `lab
// up`'s first-boot trigger uses, exposed as its own subcommand for a manual
// rebuild (e.g. after pulling frontend dependency changes).
func runAssetsCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("assets", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", ".lab", "output directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	project := stack.ProjectName(wd)
	if err := runAssetsBuild(project, *out); err != nil {
		fmt.Fprintf(stderr, "error: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "lab assets: build complete")
	return 0
}
