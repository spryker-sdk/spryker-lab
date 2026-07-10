package snapshot

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Export streams the golden set version as a gzipped tar to w, so a team can
// share one built set instead of every machine paying the ~10–15 min
// install+publish (`lab snapshot build`). The archive's FIRST entry is always
// manifest.json — Import depends on that ordering to learn the version (and
// refuse a colliding one) before any multi-hundred-MB data file is unpacked.
// Entries are stored relative to the set dir (manifest.json, db/..., os/...).
func Export(l Layout, version string, w io.Writer) error {
	setDir := l.SetDir(version)
	manifestBytes, err := os.ReadFile(l.ManifestPath(version))
	if err != nil {
		return fmt.Errorf("golden set %q has no readable manifest: %w", version, err)
	}
	m, err := ParseManifest(manifestBytes)
	if err != nil {
		return err
	}
	if err := m.Validate(); err != nil {
		return fmt.Errorf("refusing to export invalid golden set %q: %w", version, err)
	}

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)

	if err := tw.WriteHeader(&tar.Header{
		Name: "manifest.json",
		Mode: 0o644,
		Size: int64(len(manifestBytes)),
	}); err != nil {
		return err
	}
	if _, err := tw.Write(manifestBytes); err != nil {
		return err
	}

	err = filepath.WalkDir(setDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(setDir, path)
		if err != nil {
			return err
		}
		if rel == "." || rel == "manifest.json" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return tw.WriteHeader(&tar.Header{
				Name:     rel + "/",
				Typeflag: tar.TypeDir,
				Mode:     int64(info.Mode().Perm()),
			})
		case info.Mode().IsRegular():
			if err := tw.WriteHeader(&tar.Header{
				Name: rel,
				Mode: int64(info.Mode().Perm()),
				Size: info.Size(),
			}); err != nil {
				return err
			}
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			_, cErr := io.Copy(tw, f)
			f.Close()
			return cErr
		default:
			// Symlinks/devices/sockets in a datastore dir would silently break
			// on restore — fail the export honestly instead.
			return fmt.Errorf("golden set contains unsupported file type: %s (%s)", rel, info.Mode())
		}
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

// Import unpacks an Export archive from r into the golden store, returning
// the imported manifest. It refuses an archive whose version already exists
// locally (prune or rename first — silently overwriting a set another
// worktree may be seeding from is never safe), a manifest that fails
// format-lock validation, and any path escaping the target dir.
//
// Import does NOT require the manifest's pinned engine images to be present
// locally — that check belongs to seed time (`lab up --seed` format-lock),
// which is where a mismatch actually matters.
func Import(l Layout, r io.Reader) (*Manifest, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("not a gzipped golden-set archive: %w", err)
	}
	tr := tar.NewReader(gz)

	// Contract: manifest.json first (see Export), so the version is known
	// before anything lands on disk.
	hdr, err := tr.Next()
	if err != nil {
		return nil, fmt.Errorf("empty golden-set archive: %w", err)
	}
	if hdr.Name != "manifest.json" {
		return nil, fmt.Errorf("golden-set archive must start with manifest.json, got %q", hdr.Name)
	}
	manifestBytes, err := io.ReadAll(io.LimitReader(tr, 1<<20))
	if err != nil {
		return nil, err
	}
	m, err := ParseManifest(manifestBytes)
	if err != nil {
		return nil, err
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("archive manifest fails validation: %w", err)
	}

	setDir := l.SetDir(m.Version)
	if _, err := os.Stat(setDir); err == nil {
		return nil, fmt.Errorf("golden set %q already exists at %s (prune it first)", m.Version, setDir)
	}
	if err := os.MkdirAll(setDir, 0o755); err != nil {
		return nil, err
	}
	cleanup := func() { os.RemoveAll(setDir) }

	if err := os.WriteFile(filepath.Join(setDir, "manifest.json"), manifestBytes, 0o644); err != nil {
		cleanup()
		return nil, err
	}

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			cleanup()
			return nil, err
		}
		rel := filepath.Clean(hdr.Name)
		if rel == "." || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			cleanup()
			return nil, fmt.Errorf("archive entry escapes the golden set dir: %q", hdr.Name)
		}
		dst := filepath.Join(setDir, rel)
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(dst, fs.FileMode(hdr.Mode).Perm()); err != nil {
				cleanup()
				return nil, err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				cleanup()
				return nil, err
			}
			f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fs.FileMode(hdr.Mode).Perm())
			if err != nil {
				cleanup()
				return nil, err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				cleanup()
				return nil, err
			}
			if err := f.Close(); err != nil {
				cleanup()
				return nil, err
			}
		default:
			cleanup()
			return nil, fmt.Errorf("archive contains unsupported entry type for %q", hdr.Name)
		}
	}
	return m, nil
}
