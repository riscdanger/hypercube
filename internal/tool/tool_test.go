package tool

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// server answers every request of a client with body and status, and counts
// them. No socket is opened, so it works in a machine that can't listen.
type server struct {
	body   string
	status int
	asked  int
}

func (s *server) RoundTrip(r *http.Request) (*http.Response, error) {
	s.asked++
	return &http.Response{
		StatusCode: s.status,
		Status:     http.StatusText(s.status),
		Body:       io.NopCloser(strings.NewReader(s.body)),
		Request:    r,
	}, nil
}

func sumOf(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(data)
}

// A file comes from the web when the cache lacks it, and is kept there;
// from the cache, with no request, when it has it; and from the web again
// when the cache's doesn't match its hash, which is replaced.
func TestFetch(t *testing.T) {
	const data = "the file\n"
	sum := sumOf(data)
	dir := t.TempDir()
	cache, to := filepath.Join(dir, "cache"), filepath.Join(dir, "root", "etc", "file")
	s := &server{body: data, status: http.StatusOK}
	client := &http.Client{Transport: s}
	var warned bytes.Buffer
	fetch := func() error {
		return Fetch(context.Background(), client, "https://example.com/file", to, sum, cache, &warned)
	}

	if err := fetch(); err != nil || s.asked != 1 || read(t, to) != data || read(t, filepath.Join(cache, sum)) != data {
		t.Fatalf("with no cache: %v, asked %d, %q, cached %q", err, s.asked, read(t, to), read(t, filepath.Join(cache, sum)))
	}
	if fi, err := os.Stat(to); err != nil || fi.Mode().Perm() != 0o644 {
		t.Errorf("the file's mode is %v, %v", fi.Mode(), err)
	}

	os.Remove(to)
	if err := fetch(); err != nil || s.asked != 1 || read(t, to) != data {
		t.Errorf("from the cache: %v, asked %d, %q", err, s.asked, read(t, to))
	}

	if err := os.WriteFile(filepath.Join(cache, sum), []byte("not the file\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Remove(to)
	if err := fetch(); err != nil || s.asked != 2 || read(t, to) != data || read(t, filepath.Join(cache, sum)) != data {
		t.Errorf("with a cache's file that doesn't match: %v, asked %d, %q, cached %q", err, s.asked, read(t, to), read(t, filepath.Join(cache, sum)))
	}
	if !strings.Contains(warned.String(), "not "+sum) {
		t.Errorf("no warning of the cache's file: %q", &warned)
	}
	if entries, _ := os.ReadDir(cache); len(entries) != 1 {
		t.Errorf("the cache holds %d files", len(entries))
	}
}

// What doesn't match its hash, or isn't served, is no file: neither at to,
// where a file already there stays, nor in the cache.
func TestFetchFails(t *testing.T) {
	sum := sumOf("the file\n")
	for _, s := range []*server{
		{body: "another file\n", status: http.StatusOK},
		{body: "the file\n", status: http.StatusNotFound},
	} {
		dir := t.TempDir()
		cache, to := filepath.Join(dir, "cache"), filepath.Join(dir, "file")
		if err := os.WriteFile(to, []byte("as it was\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		err := Fetch(context.Background(), &http.Client{Transport: s}, "https://example.com/file", to, sum, cache, io.Discard)
		if err == nil {
			t.Errorf("a %d of %q is fetched", s.status, s.body)
		}
		if read(t, to) != "as it was\n" {
			t.Errorf("after a %d of %q, the file holds %q", s.status, s.body, read(t, to))
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 1 {
			t.Errorf("after a %d of %q, the directory holds %d files", s.status, s.body, len(entries))
		}
		if _, err := os.Stat(cache); err == nil {
			t.Errorf("after a %d of %q, there is a cache", s.status, s.body)
		}
	}
	if err := Fetch(context.Background(), http.DefaultClient, "https://example.com/file", filepath.Join(t.TempDir(), "f"), "abc", "", io.Discard); err == nil {
		t.Error("a hash that isn't one is taken")
	}
}

// A cache that can't keep the file is no error, and said; with none, no
// cache is read or made.
func TestFetchCacheFails(t *testing.T) {
	const data = "the file\n"
	dir := t.TempDir()
	cache := filepath.Join(dir, "cache")
	if err := os.WriteFile(cache, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var warned bytes.Buffer
	to := filepath.Join(dir, "file")
	s := &server{body: data, status: http.StatusOK}
	if err := Fetch(context.Background(), &http.Client{Transport: s}, "https://example.com/file", to, sumOf(data), cache, &warned); err != nil || read(t, to) != data {
		t.Errorf("with a cache that is a file: %v, %q", err, read(t, to))
	}
	if !strings.Contains(warned.String(), "can't keep") {
		t.Errorf("no warning of the cache: %q", &warned)
	}

	to = filepath.Join(dir, "other")
	if err := Fetch(context.Background(), &http.Client{Transport: s}, "https://example.com/file", to, sumOf(data), "", io.Discard); err != nil || read(t, to) != data || s.asked != 2 {
		t.Errorf("with no cache: %v, %q, asked %d", err, read(t, to), s.asked)
	}
}
