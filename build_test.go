package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// mirror serves root as the pinned minirootfs of a mirror, for the test's
// length, and returns how many times it has been asked for one. The pin is
// sum, or with none root's own hash.
func mirror(t *testing.T, root []byte, sum string) *int {
	t.Helper()
	if sum == "" {
		sum = fmt.Sprintf("%x", sha256.Sum256(root))
	}
	asked := new(int)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/releases/test-arch/alpine-minirootfs-"+alpineVersion+"-test-arch.tar.gz") {
			http.NotFound(w, r)
			return
		}
		*asked++
		w.Write(root)
	}))
	oldMirror, oldPin := alpineMirror, alpineRoots[runtime.GOARCH]
	alpineMirror = srv.URL
	alpineRoots[runtime.GOARCH] = struct{ arch, sha256 string }{"test-arch", sum}
	t.Cleanup(func() {
		srv.Close()
		alpineMirror, alpineRoots[runtime.GOARCH] = oldMirror, oldPin
	})
	return asked
}

func TestBuildBase(t *testing.T) {
	root, err := io.ReadAll(tarball(t,
		tar.Header{Typeflag: tar.TypeDir, Name: "./etc/", Mode: 0o755},
		tar.Header{Typeflag: tar.TypeReg, Name: "./etc/alpine-release", Mode: 0o644},
	))
	if err != nil {
		t.Fatal(err)
	}
	asked := mirror(t, root, "")
	var said bytes.Buffer
	m := &machine{dir: t.TempDir(), name: "x9", stderr: &said}
	for range 2 {
		if err := m.buildBase(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if *asked != 1 {
		t.Errorf("the mirror was asked %d times for a root built once", *asked)
	}
	release := filepath.Join(m.dir, vmDir, baseDir, "etc", "alpine-release")
	if data, err := os.ReadFile(release); err != nil || string(data) != "./etc/alpine-release" {
		t.Errorf("%s holds %q, %v", release, data, err)
	}
	if entries, err := os.ReadDir(filepath.Join(m.dir, vmDir)); err != nil || len(entries) != 1 {
		t.Errorf("%s holds %v, %v, not the root alone", vmDir, entries, err)
	}
}

// A root that isn't the pinned one is never unpacked.
func TestBuildBaseRefusesAnotherRoot(t *testing.T) {
	root, err := io.ReadAll(tarball(t, tar.Header{Typeflag: tar.TypeReg, Name: "./etc/alpine-release", Mode: 0o644}))
	if err != nil {
		t.Fatal(err)
	}
	pinned := fmt.Sprintf("%x", sha256.Sum256([]byte("the root that was pinned")))
	mirror(t, root, pinned)
	m := &machine{dir: t.TempDir(), name: "x9", stderr: io.Discard}
	err = m.buildBase(context.Background())
	if err == nil || !strings.Contains(err.Error(), pinned) || !strings.Contains(err.Error(), fmt.Sprintf("%x", sha256.Sum256(root))) {
		t.Errorf("the error doesn't name the pinned hash and the root's: %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Join(m.dir, vmDir)); len(entries) != 0 {
		t.Errorf("%s holds %v after a refused root", vmDir, entries)
	}
}

func TestFetchStatus(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	if data, err := fetch(context.Background(), srv.URL+"/root.tar.gz", ""); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("fetch of a missing file: %d bytes, %v", len(data), err)
	}
}

// buildLayer runs the build plan on an empty layer, keeps the home, and
// builds a layer again only when the last build failed or under force.
func TestBuildLayer(t *testing.T) {
	// An h9 that makes a file in the layer, and fails when told to.
	dir := top(t, "x9", "", "")
	h9 := filepath.Join(dir, "h9")
	writeFile(t, h9, `#!/bin/sh
[ "$1 $2" = "--plan schematics/x9/build.plan" ] || { echo "arguments: $*" >&2; exit 2; }
[ -z "$(ls .vm/x9/layer)" ] || { echo "the layer isn't empty" >&2; exit 2; }
echo built >> .vm/x9/layer/file
echo run >> runs
[ ! -e fail ]
`, 0o755)
	var said bytes.Buffer
	m := &machine{h9: h9, dir: dir, name: "x9", stdout: &said, stderr: &said}
	runs := func() int {
		data, _ := os.ReadFile(filepath.Join(dir, "runs"))
		return strings.Count(string(data), "\n")
	}
	build := func(force bool, wantRuns int, wantErr bool) {
		t.Helper()
		err := m.buildLayer(context.Background(), force)
		if (err != nil) != wantErr || runs() != wantRuns {
			t.Fatalf("build: %v after %d runs of the build plan, not %d\n%s", err, runs(), wantRuns, &said)
		}
		if _, err := os.Stat(m.vm(stampFile)); (err == nil) == wantErr {
			t.Fatalf("after a build with error %v, the stamp: %v", wantErr, err)
		}
	}

	writeFile(t, filepath.Join(dir, "fail"), "", 0o644)
	build(false, 1, true) // a failed build
	os.Remove(filepath.Join(dir, "fail"))
	build(false, 2, false) // so it builds again, from an empty layer
	writeFile(t, filepath.Join(m.vm(homeDir), "login"), "kept", 0o644)
	build(false, 2, false) // built: nothing to do
	build(true, 3, false)  // again, under force
	if data, err := os.ReadFile(filepath.Join(m.vm(layerDir), "file")); err != nil || string(data) != "built\n" {
		t.Errorf("the layer's file holds %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(m.vm(homeDir), "login")); err != nil || string(data) != "kept" {
		t.Errorf("the home's file holds %q, %v after a build", data, err)
	}
}
