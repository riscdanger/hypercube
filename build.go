package hypercube

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// ANSI styling for the assemble report, on only when stderr is a terminal
// that wants it: no NO_COLOR, and TERM not dumb.
const (
	ansiReset  = "\x1b[0m"
	ansiBold   = "\x1b[1m"
	ansiDim    = "\x1b[2m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiBlue   = "\x1b[34m"
	ansiCyan   = "\x1b[36m"
)

// report writes an assemble's lines to stderr, one to each layer:
//
//	[built] claude  plan 9f2c1a3b4e5d  built 2026-12-22 05:44
//	[built] claude for ~/curr/dir  plan 275b06eea972  on 9f2c1a3b4e5d
//
// A layer already built says [ok] in place of [built], one being built
// says [build], and one fetched says [fetch].
type report struct {
	w     io.Writer
	color bool
}

func (m *machine) report() report {
	r := report{w: m.stderr}
	if r.w == nil {
		r.w = io.Discard
	}
	if f, ok := m.stderr.(*os.File); ok && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" {
		if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
			r.color = true
		}
	}
	return r
}

func (r report) paint(code, text string) string {
	if !r.color || text == "" {
		return text
	}
	return code + text + ansiReset
}

// say writes "[tag] name  detail", the tag padded to seven columns.
func (r report) say(tag, code, name, detail string) {
	s := "[" + tag + "]"
	line := r.paint(code, s) + strings.Repeat(" ", 7-len(s)) + r.paint(ansiBold, name)
	if detail != "" {
		line += "  " + detail
	}
	fmt.Fprintln(r.w, line)
}

// hash is a hex digest as the report shows it: its first 12 digits.
func (r report) hash(sum string) string {
	if len(sum) > 12 {
		sum = sum[:12]
	}
	return r.paint(ansiCyan, sum)
}

func (r report) dim(s string) string { return r.paint(ansiDim, s) }

// splitStamp returns the fields of a stamp: when a layer was built, and the
// hash of what it was built from, which a stamp from before has not.
func splitStamp(s string) (when, sum string) {
	f := strings.Fields(s)
	if len(f) > 0 {
		when = f[0]
	}
	if len(f) > 1 {
		sum = f[1]
	}
	return when, sum
}

// clock is a stamp's time as a terminal shows it: local, to the minute.
func clock(when string) string {
	t, err := time.Parse(time.RFC3339Nano, when)
	if err != nil {
		return when
	}
	return t.Local().Format("2006-01-02 15:04")
}

// tilde is dir with the user's home as ~.
func tilde(dir string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return dir
	}
	if dir == home {
		return "~"
	}
	if strings.HasPrefix(dir, home+string(filepath.Separator)) {
		return "~" + strings.TrimPrefix(dir, home)
	}
	return dir
}

// build builds the machine's Linux root: the Alpine base, when there is
// none yet, the schematic's layer, and the project's.
func (m *machine) build(ctx context.Context, force bool) error {
	if err := m.buildBase(ctx); err != nil {
		return fmt.Errorf("the Alpine root: %w", err)
	}
	if err := m.buildLayer(ctx, force); err != nil {
		return err
	}
	if err := m.buildProject(ctx, force); err != nil {
		return err
	}
	return m.writeImage()
}

// buildBase makes baseDir, the root every schematic shares, from Alpine's
// minirootfs for the host's architecture. It is unpacked beside baseDir
// and renamed, so a baseDir is always a whole one.
func (m *machine) buildBase(ctx context.Context) error {
	r := m.report()
	root := m.shared(baseDir)
	pin, ok := alpineRoots[runtime.GOARCH]
	if !ok {
		return fmt.Errorf("no pinned root for %s", runtime.GOARCH)
	}
	name := "alpine " + alpineVersion
	if _, err := os.Stat(root); err == nil {
		r.say("ok", ansiBlue, name, "sha256 "+r.hash(pin.sha256))
		return nil
	}
	branch := "v" + alpineVersion[:strings.LastIndex(alpineVersion, ".")]
	url := fmt.Sprintf("%s/%s/releases/%s/alpine-minirootfs-%s-%s.tar.gz", alpineMirror, branch, pin.arch, alpineVersion, pin.arch)
	r.say("fetch", ansiYellow, name, "sha256 "+r.hash(pin.sha256)+"  "+r.dim(url))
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
	if err := os.Rename(tmp, root); err != nil {
		return err
	}
	r.say("built", ansiGreen, name, "sha256 "+r.hash(pin.sha256))
	return nil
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
	r := m.report()
	stamp, layer, plan := m.shared(m.name, stampFile), m.shared(m.name, layerDir), m.shared(m.name, buildPlanFile)
	if data, err := os.ReadFile(stamp); err == nil && !force {
		when, sum := splitStamp(string(data))
		if _, err := os.Stat(plan); errors.Is(err, fs.ErrNotExist) {
			p, err := m.buildPlan()
			if err != nil {
				return err
			}
			text, err := p.ToPlan()
			if err != nil {
				return err
			}
			if fmt.Sprintf("%x", sha256.Sum256([]byte(text))) == sum {
				if err := writePlan(plan, text); err != nil {
					return err
				}
			}
		}
		detail := r.dim("built " + clock(when))
		if sum != "" {
			detail = "plan " + r.hash(sum) + "  " + detail
		}
		r.say("ok", ansiBlue, m.name, detail)
		return nil
	}
	stop, err := m.serveBuild()
	if err != nil {
		return err
	}
	defer stop()
	// Before the layer is emptied: a schematic with an error leaves it.
	p, err := m.buildPlan()
	if err != nil {
		return err
	}
	text, err := p.ToPlan()
	if err != nil {
		return err
	}
	sum := fmt.Sprintf("%x", sha256.Sum256([]byte(text)))
	cmd, err := m.planned(ctx, m.top, p)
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
	if err := os.Remove(m.vm(imageFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Remove(plan); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	r.say("build", ansiYellow, m.name, "plan "+r.hash(sum))
	if err := finish(cmd); err != nil {
		return err
	}
	if err := writePlan(plan, text); err != nil {
		return err
	}
	// To the nanosecond: a project's layer is built on this one, and no
	// other. The hash is what the layer was built from: its plan.
	when := time.Now().UTC().Format(time.RFC3339Nano)
	if err := os.WriteFile(stamp, []byte(when+" "+sum+"\n"), 0o644); err != nil {
		return err
	}
	r.say("built", ansiGreen, m.name, "plan "+r.hash(sum)+"  "+r.dim("built "+clock(when)))
	return nil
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
// project's HYPER9.star or build.plan are added: a run line, and what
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
// build of the harness's layer it sits on. It also returns the hash, and
// the harness's stamp, as the report shows them. What builds a
// projectCubeFile's layer is the lines it makes, its modules' among them;
// a build.plan's is the file. It is "" for a project that builds none,
// which has no layer.
func (m *machine) projectWants() (wants, sum, harness string, err error) {
	file, own, err := m.projectBuild()
	if err != nil || file == "" {
		return "", "", "", err
	}
	var plan []byte
	if file == projectCubeFile {
		text, err := own.ToPlan()
		if err != nil {
			return "", "", "", err
		}
		plan = []byte(text)
	} else if plan, err = os.ReadFile(filepath.Join(m.dir, file)); err != nil {
		return "", "", "", err
	}
	h, err := os.ReadFile(m.shared(m.name, stampFile))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", "", "", err
	}
	sum = fmt.Sprintf("%x", sha256.Sum256(plan))
	harness = strings.TrimSpace(string(h))
	wants = fmt.Sprintf("%s %s on %s of %s\n", file, sum, m.name, harness)
	return wants, sum, harness, nil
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
	if m.operator != "" || m.ignoreProject {
		return "", plans.Builder{}, nil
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
	r := m.report()
	name := m.name + " for " + tilde(m.dir)
	wants, sum, harness, err := m.projectWants()
	if err != nil || wants == "" {
		if err == nil {
			r.say("ok", ansiBlue, name, r.dim("no build steps"))
		}
		return err
	}
	on := ""
	if _, hsum := splitStamp(harness); hsum != "" {
		on = "  " + r.dim("on ") + r.hash(hsum)
	}
	stamp, plan := m.vm(projectStamp), m.vm(buildPlanFile)
	if got, err := os.ReadFile(stamp); err == nil && string(got) == wants && !force {
		if _, err := os.Stat(plan); errors.Is(err, fs.ErrNotExist) {
			p, err := m.projectPlan()
			if err != nil {
				return err
			}
			text, err := p.ToPlan()
			if err != nil {
				return err
			}
			if err := writePlan(plan, text); err != nil {
				return err
			}
		}
		r.say("ok", ansiBlue, name, "plan "+r.hash(sum)+on)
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
	if err := os.Remove(m.vm(imageFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Remove(plan); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	r.say("build", ansiYellow, name, "plan "+r.hash(sum)+on)
	p, err := m.projectPlan()
	if err != nil {
		return err
	}
	text, err := p.ToPlan()
	if err != nil {
		return err
	}
	cmd, err := m.planned(ctx, m.dir, p)
	if err != nil {
		return err
	}
	if err := finish(cmd); err != nil {
		return err
	}
	if err := writePlan(plan, text); err != nil {
		return err
	}
	if err := os.WriteFile(stamp, []byte(wants), 0o644); err != nil {
		return err
	}
	r.say("built", ansiGreen, name, "plan "+r.hash(sum)+on)
	return nil
}

// writePlan writes the generated build plan beside the stamp it built.
func writePlan(file, text string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(text), 0o644)
}

// hashFile returns the SHA-256 digest of a plan file as hex.
func hashFile(file string) (string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// An image record names what an assembled image is made of: the Alpine pin,
// and the harness and project layers' plan files and SHA-256 digests.
type imageRecord struct {
	Schematic string      `json:"schematic"`
	Alpine    imageAlpine `json:"alpine"`
	Harness   imageLayer  `json:"harness"`
	Project   *imageLayer `json:"project,omitempty"`
}

type imageAlpine struct {
	Version string `json:"version"`
	Arch    string `json:"arch"`
	SHA256  string `json:"sha256"`
}

type imageLayer struct {
	PlanSHA256 string `json:"plan_sha256"`
	PlanFile   string `json:"plan_file"`
}

// writeImage writes the current image's record in the project's data.
func (m *machine) writeImage() error {
	pin, ok := alpineRoots[runtime.GOARCH]
	if !ok {
		return fmt.Errorf("no pinned root for %s", runtime.GOARCH)
	}
	rec := imageRecord{
		Schematic: m.name,
		Alpine:    imageAlpine{Version: alpineVersion, Arch: pin.arch, SHA256: pin.sha256},
	}
	harnessPlan := m.shared(m.name, buildPlanFile)
	sum, err := hashFile(harnessPlan)
	if err != nil {
		return fmt.Errorf("the build plan of %s: %w; run hypercube %s assemble -f", m.name, err, m.name)
	}
	stamp, err := os.ReadFile(m.shared(m.name, stampFile))
	if err != nil {
		return err
	}
	if _, stamped := splitStamp(string(stamp)); stamped != "" && stamped != sum {
		return fmt.Errorf("the build plan of %s does not match its stamp; run hypercube %s assemble -f", m.name, m.name)
	}
	rec.Harness = imageLayer{PlanSHA256: sum, PlanFile: harnessPlan}
	wants, _, _, err := m.projectWants()
	if err != nil {
		return err
	}
	if wants != "" {
		projectPlan := m.vm(buildPlanFile)
		sum, err := hashFile(projectPlan)
		if err != nil {
			return fmt.Errorf("the build plan of %s for this project: %w; run hypercube %s assemble -f", m.name, err, m.name)
		}
		rec.Project = &imageLayer{PlanSHA256: sum, PlanFile: projectPlan}
	}
	if err := m.prepare(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(m.vm(imageFile), append(data, '\n'), 0o644)
}
