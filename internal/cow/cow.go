package cow

import (
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

type Verdict string

const (
	VerdictClonefile Verdict = "apfs-clonefile"
	VerdictReflink   Verdict = "reflink"
	VerdictFullCopy  Verdict = "NONE-full-copy"
)

var verdictRE = regexp.MustCompile(`(?m)^COW=([a-zA-Z-]+)`)

// ParseVerdict extracts the COW=<verdict> line cow-copy.sh prints.
func ParseVerdict(scriptStdout string) (Verdict, error) {
	m := verdictRE.FindStringSubmatch(scriptStdout)
	if m == nil {
		return "", fmt.Errorf("no COW= verdict in script output: %q", strings.TrimSpace(scriptStdout))
	}
	return Verdict(m[1]), nil
}

// IsTrueCoW reports whether the clone shared blocks. A full byte copy (ext4 with
// no reflink) returns false so callers on a "fast clone" path can refuse to
// false-green — the host lane demands a true clonefile/reflink; the CI lane must
// instead restore from a baked image layer (budget-gated full copy), never this path.
func (v Verdict) IsTrueCoW() bool {
	return v == VerdictClonefile || v == VerdictReflink
}

// Clone runs cow-copy.sh src -> dst and returns the parsed verdict.
func Clone(scriptPath, src, dst string) (Verdict, error) {
	cmd := exec.Command(scriptPath, src, dst)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("cow-copy.sh %s -> %s: %w\n%s", src, dst, err, out)
	}
	return ParseVerdict(string(out))
}
