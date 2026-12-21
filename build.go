package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// The Linux root every schematic's plans start from: Alpine's minirootfs,
// pinned by version and, for each architecture h9 runs natively, by the
// hash Alpine publishes beside the tarball.
const alpineVersion = "3.22.8"

var (
	alpineMirror = "https://dl-cdn.alpinelinux.org/alpine"
	alpineRoots  = map[string]struct{ arch, sha256 string }{
		"arm64": {"aarch64", "36091efacd083c1cf5a8c837272530bff4fc72db1fbfdef559f52de0d890bca4"},
		"amd64": {"x86_64", "2d7f46af9b7e86ad64ebeba3fe9b75b62dd5b259e708afb2ab21268f627696e5"},
	}
)

// maxRoot bounds what fetch reads. The minirootfs is 4 MB.
const maxRoot = 64 << 20

// build builds the schematic's Linux root in vmDir: the Alpine base, when
// there is none yet, and then the schematic's layer.
func (m *machine) build(ctx context.Context, force bool) error {
	if err := m.buildBase(ctx); err != nil {
		return fmt.Errorf("the Alpine root: %w", err)
	}
	return m.buildLayer(ctx, force)
}

// buildBase makes baseDir, the root every schematic shares, from Alpine's
// minirootfs for the host's architecture. It is unpacked beside baseDir
// and renamed, so a baseDir is always a whole one.
func (m *machine) buildBase(ctx context.Context) error {
	root := filepath.Join(m.dir, vmDir, baseDir)
	if _, err := os.Stat(root); err == nil {
		return nil
	}
	pin, ok := alpineRoots[runtime.GOARCH]
	if !ok {
		return fmt.Errorf("no pinned root for %s", runtime.GOARCH)
	}
	branch := "v" + alpineVersion[:strings.LastIndex(alpineVersion, ".")]
	url := fmt.Sprintf("%s/%s/releases/%s/alpine-minirootfs-%s-%s.tar.gz", alpineMirror, branch, pin.arch, alpineVersion, pin.arch)
	fmt.Fprintln(m.stderr, "viber9: fetching", url)
	tarball, err := fetch(ctx, url, pin.sha256)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(root), 0o755); err != nil {
		return err
	}
	tmp := root + ".tmp"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := untar(bytes.NewReader(tarball), tmp); err != nil {
		return err
	}
	return os.Rename(tmp, root)
}

// fetch returns what url serves, if its SHA-256 is sum.
func fetch(ctx context.Context, url, sum string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxRoot))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	got := sha256.Sum256(data)
	if hex.EncodeToString(got[:]) != sum {
		return nil, fmt.Errorf("%s: its sha256 is %x, not the pinned %s", url, got, sum)
	}
	return data, nil
}

// buildLayer builds the schematic's layer: its build.plan, run on an empty
// layerDir, which that plan mounts over the base to take every write. With
// a layer built, it builds again only under force.
//
// h9 writes a layer as the build goes, so a failed build leaves part of
// one. stampFile is made when a build ends well, and a layer without it is
// built from nothing.
func (m *machine) buildLayer(ctx context.Context, force bool) error {
	stamp := m.vm(stampFile)
	if _, err := os.Stat(stamp); err == nil && !force {
		fmt.Fprintf(m.stderr, "viber9: %s is built: build -f builds its layer again\n", m.name)
		return nil
	}
	if err := os.Remove(stamp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(m.vm(layerDir)); err != nil {
		return err
	}
	// The home too: AGENTS.plan mounts it, and it is kept across builds.
	for _, dir := range []string{m.vm(layerDir), m.vm(homeDir)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	if err := m.buildCommand(ctx).Run(); err != nil {
		return err
	}
	return os.WriteFile(stamp, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"), 0o644)
}

// buildCommand returns h9 on the schematic's build.plan, running prog in
// place of the plan's run line when there is one.
func (m *machine) buildCommand(ctx context.Context, prog ...string) *exec.Cmd {
	args := []string{"--plan", m.file(buildPlanFile)}
	if len(prog) > 0 {
		args = append(append(args, "--"), prog...)
	}
	return m.h9Command(ctx, args...)
}
