//go:build unix

package hypercube

import (
	"archive/tar"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// untar's modes are the archive's, and 0755 for a directory the archive
// has no entry for, whatever Mkdir's own mode comes to. On a host that is
// the mode less the umask. In an h9 machine it is also less what the
// directory it is made in lacks (TestPlanModes), which a tight umask
// stands in for here.
func TestUntarModes(t *testing.T) {
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })
	dir := filepath.Join(t.TempDir(), "root")
	err := untar(tarball(t,
		tar.Header{Typeflag: tar.TypeDir, Name: "./bin/", Mode: 0o755},
		tar.Header{Typeflag: tar.TypeReg, Name: "./bin/busybox", Mode: 0o755},
		tar.Header{Typeflag: tar.TypeReg, Name: "./etc/apk/world", Mode: 0o644},
		// An entry after the files in it: its mode is the directory's.
		tar.Header{Typeflag: tar.TypeDir, Name: "./etc/", Mode: 0o750},
		tar.Header{Typeflag: tar.TypeDir, Name: "./root/", Mode: 0o700},
	), dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{
		".":             os.ModeDir | 0o755,
		"bin":           os.ModeDir | 0o755,
		"bin/busybox":   0o755,
		"etc":           os.ModeDir | 0o750,
		"etc/apk":       os.ModeDir | 0o755,
		"etc/apk/world": 0o644,
		"root":          os.ModeDir | 0o700,
	} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			t.Error(err)
			continue
		}
		if got := info.Mode(); got != want {
			t.Errorf("%s has mode %v, not %v", name, got, want)
		}
	}
}
