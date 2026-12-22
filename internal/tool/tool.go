// Package tool is cubetool, what a machine that builds a layer runs for
// the steps of a build: in Go, with its tests, where a line of shell would
// be hard to read in a plan. hypercube builds it for the machines' Linux,
// and every build's root has it, read-only, at Path.
package tool

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
)

const (
	Name = "cubetool"
	// Path is where it is in a build's root.
	Path = "/usr/local/bin/" + Name
)

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Fetch makes to the file url serves, when its SHA-256 is sum: from cache,
// a directory of files named by their hashes, when that has it, and else
// from the web, kept in cache for the next. A file of cache that doesn't
// match its name is not taken, and is replaced. A cache that can't keep
// the file is no error: Fetch says so on warn. With cache "", it reads and
// keeps none.
func Fetch(ctx context.Context, client *http.Client, url, to, sum, cache string, warn io.Writer) error {
	if !sha256Hex.MatchString(sum) {
		return fmt.Errorf("sha256 is %q, not 64 hex digits in lower case", sum)
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	cached := ""
	if cache != "" {
		cached = filepath.Join(cache, sum)
		switch err := install(cached, to, sum); {
		case err == nil:
			return nil
		case !errors.Is(err, fs.ErrNotExist):
			fmt.Fprintf(warn, "%s: the cache's %s: %v: fetching it\n", Name, sum, err)
		}
	}
	if err := download(ctx, client, url, to, sum); err != nil {
		return err
	}
	if cached != "" {
		if err := keep(to, cached); err != nil {
			fmt.Fprintf(warn, "%s: the cache can't keep %s: %v\n", Name, url, err)
		}
	}
	return nil
}

// install makes to a copy of from, when from's SHA-256 is sum.
func install(from, to, sum string) error {
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	return write(to, sum, f)
}

// download makes to what url serves, when its SHA-256 is sum.
func download(ctx context.Context, client *http.Client, url, to, sum string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", url, resp.Status)
	}
	if err := write(to, sum, resp.Body); err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	return nil
}

// write makes to what r reads, when its SHA-256 is sum, and else leaves to
// as it was: it writes beside to, and renames.
func write(to, sum string, r io.Reader) error {
	h := sha256.New()
	tmp, err := os.CreateTemp(filepath.Dir(to), "."+filepath.Base(to)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(io.MultiWriter(tmp, h), r); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if got := hexSum(h); got != sum {
		return fmt.Errorf("its sha256 is %s, not %s", got, sum)
	}
	// What a machine makes gets no more permission than its directory
	// has, and CreateTemp asks for 0600: chmod sets it.
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), to)
}

// keep copies from to cached, which a reader finds whole or not at all.
func keep(from, cached string) error {
	if err := os.MkdirAll(filepath.Dir(cached), 0o755); err != nil {
		return err
	}
	f, err := os.Open(from)
	if err != nil {
		return err
	}
	defer f.Close()
	return write(cached, filepath.Base(cached), f)
}

func hexSum(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }
