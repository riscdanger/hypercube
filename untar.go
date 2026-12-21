package hypercube

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

// untar unpacks a gzipped tar into dir, which it makes, as a Linux root
// for h9 to mount: its directories, files, and links. Devices and FIFOs
// are left out, since h9 has its own /dev.
//
// Every write goes through an os.Root on dir, so none lands outside it,
// whatever the archive's names and links say.
//
// The owner keeps read and write on every file and search on every
// directory, whatever the archive's modes: h9 reads the tree as the user
// it runs as, and that user is the one to remove it. Owners and times
// aren't kept: in a machine every file is root's.
//
// A mode is set with Chmod, never left to the call that makes the file.
// What that call asks for it gets less the umask, and in an h9 machine
// less what the directory it is made in lacks.
func untar(r io.Reader, dir string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for tr := tar.NewReader(gz); ; {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if err := untarEntry(root, h, tr); err != nil {
			return fmt.Errorf("%s: %w", h.Name, err)
		}
	}
}

// untarEntry makes one entry of an archive in root, with r its contents.
func untarEntry(root *os.Root, h *tar.Header, r io.Reader) error {
	name := path.Clean(h.Name)
	if name == "." {
		return nil
	}
	if !filepath.IsLocal(name) {
		return errors.New("a name outside the archive's top")
	}
	if err := mkdirAll(root, path.Dir(name)); err != nil {
		return err
	}
	perm := h.FileInfo().Mode().Perm()
	switch h.Typeflag {
	case tar.TypeDir:
		if err := root.Mkdir(name, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		return root.Chmod(name, perm|0o700)
	case tar.TypeReg:
		f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, r); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		return root.Chmod(name, perm|0o600)
	case tar.TypeSymlink:
		return root.Symlink(h.Linkname, name)
	case tar.TypeLink:
		return root.Link(path.Clean(h.Linkname), name)
	}
	return nil
}

// mkdirAll makes the directories of name that root lacks, each with mode
// 0755: the ones an archive has files in and no entry for, or has an entry
// for further on, which sets its mode then.
func mkdirAll(root *os.Root, name string) error {
	if name == "." {
		return nil
	}
	if err := mkdirAll(root, path.Dir(name)); err != nil {
		return err
	}
	switch err := root.Mkdir(name, 0o755); {
	case errors.Is(err, fs.ErrExist):
		return nil
	case err != nil:
		return err
	}
	return root.Chmod(name, 0o755)
}
