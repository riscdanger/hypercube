package hypercube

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

	"autonaut.tools/hypercube/plans"
)

// The Linux root every schematic's plans start from: Alpine's minirootfs,
// pinned by version and, for each architecture h9 runs natively, by the
// hash Alpine publishes beside the tarball.
const alpineVersion = "3.23.8"

var (
	alpineMirror = "https://dl-cdn.alpinelinux.org/alpine"
	alpineRoots  = map[string]struct{ arch, sha256 string }{
		"arm64": {"aarch64", "3f1bd6811370264cc363bb991ff15ac67621b239ea6e25ff2eb22af3d0641473"},
		"amd64": {"x86_64", "56e2810205c17a5dff78cdd7b2c2af4ccdef16f18d765d5bb0f527438b136676"},
	}
)

// maxRoot bounds what fetch reads. The minirootfs is 4 MB.
const maxRoot = 64 << 20

// build builds the machine's Linux root: the Alpine base, when there is
// none yet, the schematic's layer, and the project's.
func (m *machine) build(ctx context.Context, force bool) error {
	if err := m.buildBase(ctx); err != nil {
		return fmt.Errorf("the Alpine root: %w", err)
	}
	if err := m.buildLayer(ctx, force); err != nil {
		return err
	}
	return m.buildProject(ctx, force)
}

// buildBase makes baseDir, the root every schematic shares, from Alpine's
// minirootfs for the host's architecture. It is unpacked beside baseDir
// and renamed, so a baseDir is always a whole one.
func (m *machine) buildBase(ctx context.Context) error {
	root := m.shared(baseDir)
	if _, err := os.Stat(root); err == nil {
		return nil
	}
	pin, ok := alpineRoots[runtime.GOARCH]
	if !ok {
		return fmt.Errorf("no pinned root for %s", runtime.GOARCH)
	}
	branch := "v" + alpineVersion[:strings.LastIndex(alpineVersion, ".")]
	url := fmt.Sprintf("%s/%s/releases/%s/alpine-minirootfs-%s-%s.tar.gz", alpineMirror, branch, pin.arch, alpineVersion, pin.arch)
	fmt.Fprintln(m.stderr, "hypercube: fetching", url)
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

// buildLayer builds the schematic's layer: its buildPlan, run on an empty
// layerDir, which that plan mounts over the base to take every write. With
// a layer built, it builds again only under force.
//
// h9 writes a layer as the build goes, so a failed build leaves part of
// one. stampFile is made when a build ends well, and a layer without it is
// built from nothing.
func (m *machine) buildLayer(ctx context.Context, force bool) error {
	stamp, layer := m.shared(m.name, stampFile), m.shared(m.name, layerDir)
	if _, err := os.Stat(stamp); err == nil && !force {
		fmt.Fprintf(m.stderr, "hypercube: %s is built: build -f builds its layer again\n", m.name)
		return nil
	}
	stop, err := m.serveBuild()
	if err != nil {
		return err
	}
	defer stop()
	// Before the layer is emptied: a schematic with an error leaves it.
	cmd, err := m.buildCommand(ctx)
	if err != nil {
		return err
	}
	c, err := m.cube()
	if err != nil {
		return err
	}
	if err := m.prepareBuild(ctx, c); err != nil {
		return err
	}
	if err := empty(stamp, layer); err != nil {
		return err
	}
	if err := finish(cmd); err != nil {
		return err
	}
	// To the nanosecond: a project's layer is built on this one, and no
	// other.
	return os.WriteFile(stamp, []byte(time.Now().UTC().Format(time.RFC3339Nano)+"\n"), 0o644)
}

// empty removes a layer's stamp, and then makes the layer an empty
// directory.
func empty(stamp, layer string) error {
	if err := os.Remove(stamp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.RemoveAll(layer); err != nil {
		return err
	}
	return os.MkdirAll(layer, 0o755)
}

// buildCommand returns h9 on the schematic's buildPlan, running prog in
// place of the plan's run line when there is one. It runs in hypercube's
// directory, which the plan's paths are from.
func (m *machine) buildCommand(ctx context.Context, prog ...string) (*exec.Cmd, error) {
	p, err := m.buildPlan()
	if err != nil {
		return nil, err
	}
	return m.planned(ctx, m.top, p, program(prog)...)
}

// alpinePackages is where a machine that builds a layer gets Alpine's
// packages.
const alpinePackages = "tcp!dl-cdn.alpinelinux.org!443"

// projectPlan returns the plan of the machine that builds the project's
// layer. Its root is the harness's, read-only, under the project's layer,
// which takes the build's writes. The project is its working directory,
// read-only, the cache is at cacheMount, the tools are in its root, and
// its network is Alpine's packages. The lines of the
// project's HYPERCUBE.star or build.plan are added: a run line, and what
// else the build needs.
func (m *machine) projectPlan() (plans.Builder, error) {
	file, own, err := m.projectBuild()
	if err != nil {
		return own, err
	}
	if file == "" {
		return own, fmt.Errorf("%s has no %s with build steps, and no %s: nothing builds a layer for it",
			filepath.Base(m.dir), projectCubeFile, buildPlanFile)
	}
	if strings.Contains(m.top, ":") {
		return own, fmt.Errorf("hypercube is in %s, and a plan's dir line can't name a path with a ':'", m.top)
	}
	p, err := m.hidden(plans.New().From(added).
		Dir(m.shared(baseDir), "#L", plans.RO).
		Dir(m.shared(m.name, layerDir), "#L", plans.RO).
		Dir(m.shared(toolsDir), "#L", plans.RO).
		Dir(m.kept(projectDir), "#L", plans.Up).
		Dir(m.cache(), "/mnt/cache", plans.RW).
		Bind("/mnt/cache", "#L"+cacheMount, "c").
		Cwd(".", plans.RO).
		DenyRead("./.env", m.kept(homeDir)).
		Net("outbound").
		NetAllow(alpinePackages).
		Memory("2G").
		Timeout("30m").
		Env("HOME", "/tmp").
		Layer(own).From(added))
	if err != nil {
		return p, err
	}
	return m.routedBuild(p)
}

// projectWants returns what the stamp of the project's layer holds when
// the layer is the one to run on: what builds it, by its hash, and the
// build of the harness's layer it sits on. What builds a projectCubeFile's
// layer is the lines it makes, its modules' among them; a build.plan's is
// the file. It is "" for a project that builds none, which has no layer.
func (m *machine) projectWants() (string, error) {
	file, own, err := m.projectBuild()
	if err != nil || file == "" {
		return "", err
	}
	var plan []byte
	if file == projectCubeFile {
		text, err := own.ToPlan()
		if err != nil {
			return "", err
		}
		plan = []byte(text)
	} else if plan, err = os.ReadFile(filepath.Join(m.dir, file)); err != nil {
		return "", err
	}
	harness, err := os.ReadFile(m.shared(m.name, stampFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return fmt.Sprintf("%s %x on %s of %s\n", file, sha256.Sum256(plan), m.name, strings.TrimSpace(string(harness))), nil
}

// projectBuild returns the file that builds the project's layer, and the
// lines it adds to projectPlan: its projectCubeFile, when that has build
// steps, else its build.plan. The file is "" for a project with neither,
// which has no layer.
func (m *machine) projectBuild() (string, plans.Builder, error) {
	c, err := m.projectCube()
	if err != nil {
		return "", plans.Builder{}, err
	}
	if c != nil {
		if !c.layered {
			return "", plans.Builder{}, nil
		}
		return projectCubeFile, c.build, nil
	}
	own, err := readPlan(filepath.Join(m.dir, buildPlanFile), buildPlanFile)
	if errors.Is(err, fs.ErrNotExist) {
		return "", own, nil
	}
	if err != nil {
		return "", own, err
	}
	return buildPlanFile, own, nil
}

// buildProject builds the project's layer, when it has one to build:
// projectPlan, run on an empty projectDir. It builds again when the file
// that builds it has changed, when the harness's layer has been built
// again, or under force. A script the file runs is not looked at: after a
// change to one, force.
func (m *machine) buildProject(ctx context.Context, force bool) error {
	wants, err := m.projectWants()
	if err != nil || wants == "" {
		return err
	}
	project, stamp := filepath.Base(m.dir), m.vm(projectStamp)
	if got, err := os.ReadFile(stamp); err == nil && string(got) == wants && !force {
		fmt.Fprintf(m.stderr, "hypercube: %s's layer on %s is built: build -f builds it again\n", project, m.name)
		return nil
	}
	if err := m.prepare(); err != nil {
		return err
	}
	c, err := m.projectCube()
	if err != nil {
		return err
	}
	if err := m.prepareBuild(ctx, c); err != nil {
		return err
	}
	stop, err := m.serveBuild()
	if err != nil {
		return err
	}
	defer stop()
	if err := empty(stamp, m.vm(projectDir)); err != nil {
		return err
	}
	fmt.Fprintf(m.stderr, "hypercube: building %s's layer on %s\n", project, m.name)
	cmd, err := m.projectCommand(ctx)
	if err != nil {
		return err
	}
	if err := finish(cmd); err != nil {
		return err
	}
	return os.WriteFile(stamp, []byte(wants), 0o644)
}

// projectCommand returns h9 on projectPlan, running prog in place of the
// project's run line for its build when there is one.
func (m *machine) projectCommand(ctx context.Context, prog ...string) (*exec.Cmd, error) {
	p, err := m.projectPlan()
	if err != nil {
		return nil, err
	}
	return m.planned(ctx, m.dir, p, program(prog)...)
}
