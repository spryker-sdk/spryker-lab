package cow

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseVerdict(t *testing.T) {
	cases := []struct {
		out     string
		want    Verdict
		wantErr bool
	}{
		{"COW=apfs-clonefile\n", VerdictClonefile, false},
		{"COW=reflink\n", VerdictReflink, false},
		{"COW=NONE-full-copy (fs has no reflink, e.g. ext4 on ubuntu-latest)\n", VerdictFullCopy, false},
		{"no verdict here", "", true},
	}
	for _, c := range cases {
		got, err := ParseVerdict(c.out)
		if c.wantErr {
			if err == nil {
				t.Errorf("ParseVerdict(%q): expected error", c.out)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("ParseVerdict(%q) = %q,%v want %q", c.out, got, err, c.want)
		}
	}
}

func TestIsTrueCoW(t *testing.T) {
	if !VerdictClonefile.IsTrueCoW() || !VerdictReflink.IsTrueCoW() {
		t.Error("clonefile/reflink must count as true CoW")
	}
	if VerdictFullCopy.IsTrueCoW() {
		t.Error("full-copy must NOT count as true CoW (would false-green a silent full byte copy)")
	}
}

func TestClone_RealFile(t *testing.T) {
	// Uses the checked-in script against a tmp file; verdict is platform-dependent
	// (clonefile on macOS, reflink-or-full-copy on Linux) but must be non-empty and
	// the clone must exist with identical bytes.
	script, err := filepath.Abs("../../scripts/snapshot/cow-copy.sh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Skipf("cow-copy.sh not present yet: %v", err)
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "src.bin")
	if err := os.WriteFile(src, []byte("golden-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "clone", "src.bin")
	v, err := Clone(script, src, dst)
	if err != nil {
		t.Fatalf("Clone: %v", err)
	}
	if v == "" {
		t.Fatal("empty verdict")
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "golden-bytes" {
		t.Fatalf("clone content = %q err=%v", got, err)
	}
}
