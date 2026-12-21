package hypercube

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

// tarball returns a gzipped tar of the headers, each regular file holding
// its own name.
func tarball(t *testing.T, headers ...tar.Header) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, h := range headers {
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(h.Name))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(h.Name)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

func TestUntar(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "root")
	err := untar(tarball(t,
		tar.Header{Typeflag: tar.TypeDir, Name: "./", Mode: 0o755},
		tar.Header{Typeflag: tar.TypeDir, Name: "./bin/", Mode: 0o755},
		tar.Header{Typeflag: tar.TypeReg, Name: "./bin/busybox", Mode: 0o755},
		tar.Header{Typeflag: tar.TypeSymlink, Name: "./bin/sh", Linkname: "/bin/busybox"},
		tar.Header{Typeflag: tar.TypeLink, Name: "./bin/ash", Linkname: "bin/busybox"},
		tar.Header{Typeflag: tar.TypeReg, Name: "./etc/shadow", Mode: 0o000},
		tar.Header{Typeflag: tar.TypeDir, Name: "./proc/", Mode: 0o555},
		tar.Header{Typeflag: tar.TypeReg, Name: "./proc/made-after-its-directory", Mode: 0o444},
		tar.Header{Typeflag: tar.TypeChar, Name: "./dev/null", Mode: 0o666},
		tar.Header{Typeflag: tar.TypeFifo, Name: "./run/fifo", Mode: 0o644},
	), dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{
		"bin":                           os.ModeDir | 0o755,
		"bin/busybox":                   0o755,
		"bin/sh":                        os.ModeSymlink,
		"bin/ash":                       0o755,
		"etc":                           os.ModeDir | 0o755,
		"etc/shadow":                    0o600,
		"proc":                          os.ModeDir | 0o755,
		"proc/made-after-its-directory": 0o644,
	} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			t.Error(err)
			continue
		}
		got := info.Mode()
		if want == os.ModeSymlink {
			got = got.Type()
		}
		if got != want {
			t.Errorf("%s has mode %v, not %v", name, got, want)
		}
	}
	if target, err := os.Readlink(filepath.Join(dir, "bin/sh")); err != nil || target != "/bin/busybox" {
		t.Errorf("bin/sh links to %q, %v, not /bin/busybox as the archive has it", target, err)
	}
	for _, name := range []string{"bin/busybox", "bin/ash"} {
		if data, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(data) != "./bin/busybox" {
			t.Errorf("%s holds %q, %v", name, data, err)
		}
	}
	for _, name := range []string{"dev/null", "run/fifo"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s was made, and is no file, directory or link", name)
		}
	}
}

// An archive whose names or links lead out of the directory is refused,
// with nothing written outside it.
func TestUntarStaysInside(t *testing.T) {
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "theirs"), "theirs", 0o644)
	for name, archive := range map[string][]tar.Header{
		"a name above the top": {
			{Typeflag: tar.TypeReg, Name: "../new", Mode: 0o644},
		},
		"a name above the top, further in": {
			{Typeflag: tar.TypeReg, Name: "a/../../new", Mode: 0o644},
		},
		"an absolute name": {
			{Typeflag: tar.TypeReg, Name: filepath.Join(outside, "new"), Mode: 0o644},
		},
		"a file through a link out": {
			{Typeflag: tar.TypeSymlink, Name: "out", Linkname: outside},
			{Typeflag: tar.TypeReg, Name: "out/new", Mode: 0o644},
		},
		"a file through a relative link out": {
			{Typeflag: tar.TypeSymlink, Name: "out", Linkname: "../" + filepath.Base(outside)},
			{Typeflag: tar.TypeReg, Name: "out/new", Mode: 0o644},
		},
		"a file over a link out": {
			{Typeflag: tar.TypeSymlink, Name: "out", Linkname: filepath.Join(outside, "theirs")},
			{Typeflag: tar.TypeReg, Name: "out", Mode: 0o644},
		},
		"a directory's mode through a link out": {
			{Typeflag: tar.TypeSymlink, Name: "out", Linkname: outside},
			{Typeflag: tar.TypeDir, Name: "out/", Mode: 0o000},
		},
		"a hard link to a file outside": {
			{Typeflag: tar.TypeLink, Name: "in", Linkname: "../" + filepath.Base(outside) + "/theirs"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			// The archive unpacks beside outside, so ../<outside> is it.
			dir := filepath.Join(filepath.Dir(outside), filepath.Base(outside)+"-root")
			t.Cleanup(func() { os.RemoveAll(dir) })
			if err := untar(tarball(t, archive...), dir); err == nil {
				t.Error("unpacked, with no error")
			}
			entries, err := os.ReadDir(outside)
			if err != nil || len(entries) != 1 {
				t.Errorf("outside the directory there is now %v, %v", entries, err)
			}
			if data, err := os.ReadFile(filepath.Join(outside, "theirs")); err != nil || string(data) != "theirs" {
				t.Errorf("a file outside the directory holds %q, %v", data, err)
			}
			if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o755 && info.Mode().Perm() != 0o700 {
				t.Errorf("the directory outside has mode %v, %v", info.Mode(), err)
			}
			if _, err := os.Lstat(filepath.Join(filepath.Dir(outside), "new")); err == nil {
				os.Remove(filepath.Join(filepath.Dir(outside), "new"))
				t.Error("a file was made above the directory")
			}
		})
	}
}
