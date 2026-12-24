package hypercube

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"autonaut.tools/hypercube/internal/tool"
)

// served makes handler answer every request of http.DefaultClient, for the
// test's length, and returns the URL to ask. No socket is opened, so it
// works in a machine that can't listen, as a schematic's can't.
func served(t *testing.T, handler http.Handler) string {
	t.Helper()
	old := http.DefaultClient.Transport
	http.DefaultClient.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Result(), nil
	})
	t.Cleanup(func() { http.DefaultClient.Transport = old })
	return "http://mirror.test"
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// mirror serves root as the pinned minirootfs of a mirror, for the test's
// length, and returns how many times it has been asked for one. The pin is
// sum, or with none root's own hash.
func mirror(t *testing.T, root []byte, sum string) *int {
	t.Helper()
	if sum == "" {
		sum = fmt.Sprintf("%x", sha256.Sum256(root))
	}
	asked := new(int)
	url := served(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/releases/test-arch/alpine-minirootfs-"+alpineVersion+"-test-arch.tar.gz") {
			http.NotFound(w, r)
			return
		}
		*asked++
		w.Write(root)
	}))
	oldMirror, oldPin := alpineMirror, alpineRoots[runtime.GOARCH]
	alpineMirror = url
	alpineRoots[runtime.GOARCH] = struct{ arch, sha256 string }{"test-arch", sum}
	t.Cleanup(func() { alpineMirror, alpineRoots[runtime.GOARCH] = oldMirror, oldPin })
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
	m := &machine{top: t.TempDir(), data: t.TempDir(), name: "x9", stderr: &said}
	for range 2 {
		if err := m.buildBase(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if *asked != 1 {
		t.Errorf("the mirror was asked %d times for a root built once", *asked)
	}
	release := m.shared(baseDir, "etc", "alpine-release")
	if data, err := os.ReadFile(release); err != nil || string(data) != "./etc/alpine-release" {
		t.Errorf("%s holds %q, %v", release, data, err)
	}
	if entries, err := os.ReadDir(m.shared()); err != nil || len(entries) != 1 {
		t.Errorf("%s holds %v, %v, not the root alone", m.shared(), entries, err)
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
	m := &machine{top: t.TempDir(), data: t.TempDir(), name: "x9", stderr: io.Discard}
	err = m.buildBase(context.Background())
	if err == nil || !strings.Contains(err.Error(), pinned) || !strings.Contains(err.Error(), fmt.Sprintf("%x", sha256.Sum256(root))) {
		t.Errorf("the error doesn't name the pinned hash and the root's: %v", err)
	}
	if entries, _ := os.ReadDir(m.shared()); len(entries) != 0 {
		t.Errorf("%s holds %v after a refused root", m.shared(), entries)
	}
}

func TestFetchStatus(t *testing.T) {
	url := served(t, http.NotFoundHandler())
	if data, err := fetch(context.Background(), url+"/root.tar.gz", ""); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("fetch of a missing file: %d bytes, %v", len(data), err)
	}
}

// buildLayer runs the schematic's build plan on an empty layer, in hypercube's
// directory, and builds a layer again only when the last build failed or
// under force.
func TestBuildLayer(t *testing.T) {
	// An h9 that makes a file in the layer, and fails when told to.
	dir := top(t, "x9", "", "")
	writeFile(t, filepath.Join(dir, schematicsDir, "x9", buildPlanFile), "run build-x9\n", 0o644)
	h9 := filepath.Join(dir, "h9")
	writeFile(t, h9, `#!/bin/sh
[ "$1 $2" = "--plan /dev/fd/3" ] && grep -q "^run build-x9$" <&3 || { echo "arguments: $*" >&2; exit 2; }
[ -z "$(ls .h9/vm/x9/layer)" ] || { echo "the layer isn't empty" >&2; exit 2; }
echo built >> .h9/vm/x9/layer/file
echo run >> runs
[ ! -e fail ]
`, 0o755)
	var said bytes.Buffer
	m := &machine{h9: h9, top: dir, src: repoDir(t), data: filepath.Join(dir, dataDir), dir: t.TempDir(), name: "x9", stdout: &said, stderr: &said}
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
		if _, err := os.Stat(m.shared("x9", stampFile)); (err == nil) == wantErr {
			t.Fatalf("after a build with error %v, the stamp: %v", wantErr, err)
		}
	}

	layerFile := func() string {
		data, _ := os.ReadFile(filepath.Join(m.shared("x9", layerDir), "file"))
		return string(data)
	}

	writeFile(t, filepath.Join(dir, "fail"), "", 0o644)
	build(false, 1, true) // a failed build
	os.Remove(filepath.Join(dir, "fail"))
	build(false, 2, false) // so it builds again, from an empty layer
	build(false, 2, false) // built: nothing to do
	build(true, 3, false)  // again, under force
	planFile := m.shared("x9", buildPlanFile)
	p, err := m.buildPlan()
	if err != nil {
		t.Fatal(err)
	}
	wantPlan, err := p.ToPlan()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(planFile); err != nil || string(got) != wantPlan {
		t.Errorf("the built layer's plan holds %q, %v", got, err)
	}
	if err := os.Remove(planFile); err != nil {
		t.Fatal(err)
	}
	build(false, 3, false) // a cache hit writes the missing plan
	if got, err := os.ReadFile(planFile); err != nil || string(got) != wantPlan {
		t.Errorf("the cached layer's plan holds %q, %v", got, err)
	}
	if data, err := os.ReadFile(filepath.Join(m.shared("x9", layerDir), "file")); err != nil || string(data) != "built\n" {
		t.Errorf("the layer's file holds %q, %v", data, err)
	}
	// A build.plan with an error leaves the layer that is there.
	writeFile(t, filepath.Join(dir, schematicsDir, "x9", buildPlanFile), "run 'build-x9\n", 0o644)
	if err := m.buildLayer(context.Background(), true); err == nil || layerFile() != "built\n" {
		t.Errorf("a build.plan with an error: %v, and the layer's file holds %q", err, layerFile())
	}
	if entries, err := os.ReadDir(m.dir); err != nil || len(entries) != 0 {
		t.Errorf("after the schematic's build, the project holds %v, %v", entries, err)
	}
}

// buildProject runs the project's build plan on an empty layer of the
// project's, in the project, when the project has a build.plan. It builds
// again when the last build failed, when the build.plan has changed, when
// the schematic's layer has been built again, or under force. The home is
// kept.
func TestBuildProject(t *testing.T) {
	// An h9 that makes a file in the layer its plan has to write, and
	// fails when told to.
	dir := top(t, "x9", "", "")
	h9 := filepath.Join(dir, "h9")
	writeFile(t, h9, `#!/bin/sh
[ "$1 $2" = "--plan /dev/fd/3" ] || { echo "arguments: $*" >&2; exit 2; }
grep -q "^dir './.h9/x9/project:#L:up'$" <&3 || { echo "the plan has no layer to write" >&2; exit 2; }
[ -z "$(ls .h9/x9/project)" ] || { echo "the layer isn't empty" >&2; exit 2; }
echo built >> .h9/x9/project/file
echo run >> runs
[ ! -e fail ]
`, 0o755)
	project := t.TempDir()
	var said bytes.Buffer
	m := &machine{h9: h9, top: dir, src: repoDir(t), data: t.TempDir(), dir: project, name: "x9", env: func(string) string { return "" }, stdout: &said, stderr: &said}
	runs := func() int {
		data, _ := os.ReadFile(filepath.Join(project, "runs"))
		return strings.Count(string(data), "\n")
	}
	build := func(force bool, wantRuns int, wantErr bool) {
		t.Helper()
		err := m.buildProject(context.Background(), force)
		if (err != nil) != wantErr || runs() != wantRuns {
			t.Fatalf("build: %v after %d runs of the build plan, not %d\n%s", err, runs(), wantRuns, &said)
		}
		if err := m.ready(); (err != nil) != wantErr {
			t.Fatalf("after a build with error %v, ready: %v", wantErr, err)
		}
	}
	harness := func(stamp string) { writeFile(t, m.shared("x9", stampFile), stamp+"\n", 0o644) }

	harness("2026-01-01T00:00:00Z")
	build(false, 0, false) // no build.plan, so no layer
	if entries, err := os.ReadDir(project); err != nil || len(entries) != 0 {
		t.Errorf("with no build.plan, the project holds %v, %v after a build", entries, err)
	}

	writeFile(t, filepath.Join(project, buildPlanFile), "run sh -c 'apk add go'\n", 0o644)
	writeFile(t, filepath.Join(project, "fail"), "", 0o644)
	build(false, 1, true) // a failed build
	os.Remove(filepath.Join(project, "fail"))
	build(false, 2, false) // so it builds again, from an empty layer
	writeFile(t, filepath.Join(m.vm(homeDir), "login"), "kept", 0o644)
	build(false, 2, false) // built: nothing to do
	writeFile(t, filepath.Join(project, buildPlanFile), "run sh -c 'apk add go git'\n", 0o644)
	build(false, 3, false) // another build.plan
	build(false, 3, false)
	harness("2026-06-01T00:00:00Z")
	build(false, 4, false) // another build of the schematic's layer
	build(true, 5, false)  // and under force
	planFile := m.vm(buildPlanFile)
	p, err := m.projectPlan()
	if err != nil {
		t.Fatal(err)
	}
	wantPlan, err := p.ToPlan()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(planFile); err != nil || string(got) != wantPlan {
		t.Errorf("the built project's plan holds %q, %v", got, err)
	}
	if err := os.Remove(planFile); err != nil {
		t.Fatal(err)
	}
	build(false, 5, false) // a cache hit writes the missing plan
	if got, err := os.ReadFile(planFile); err != nil || string(got) != wantPlan {
		t.Errorf("the cached project's plan holds %q, %v", got, err)
	}
	if data, err := os.ReadFile(filepath.Join(m.vm(projectDir), "file")); err != nil || string(data) != "built\n" {
		t.Errorf("the layer's file holds %q, %v", data, err)
	}
	if data, err := os.ReadFile(filepath.Join(m.vm(homeDir), "login")); err != nil || string(data) != "kept" {
		t.Errorf("the home's file holds %q, %v after a build", data, err)
	}
	if isDir(m.shared("x9", projectDir)) {
		t.Errorf("the project's layer is in hypercube's directory")
	}
}

// An assembled image records the Alpine pin and the full plans and hashes
// of the harness and project layers.
func TestImageRecord(t *testing.T) {
	data, project := t.TempDir(), t.TempDir()
	m := &machine{data: data, dir: project, name: "x9", env: func(string) string { return "" }}

	harnessPlan := m.shared("x9", buildPlanFile)
	writeFile(t, harnessPlan, "run harness\n", 0o644)
	harnessSum, err := hashFile(harnessPlan)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, m.shared("x9", stampFile), "2026-01-01T00:00:00Z "+harnessSum+"\n", 0o644)
	writeFile(t, filepath.Join(project, buildPlanFile), "run sh\n", 0o644)
	projectPlan := m.vm(buildPlanFile)
	writeFile(t, projectPlan, "run project\n", 0o644)
	projectSum, err := hashFile(projectPlan)
	if err != nil {
		t.Fatal(err)
	}

	if err := m.writeImage(); err != nil {
		t.Fatal(err)
	}
	file := m.vm(imageFile)
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var record imageRecord
	if err := json.Unmarshal(got, &record); err != nil {
		t.Fatal(err)
	}
	pin := alpineRoots[runtime.GOARCH]
	if want := (imageAlpine{Version: alpineVersion, Arch: pin.arch, SHA256: pin.sha256}); record.Alpine != want {
		t.Errorf("the image record's Alpine is %+v, not %+v", record.Alpine, want)
	}
	if record.Schematic != "x9" {
		t.Errorf("the image record is for %q", record.Schematic)
	}
	if want := (imageLayer{PlanSHA256: harnessSum, PlanFile: harnessPlan}); record.Harness != want {
		t.Errorf("the image record's harness is %+v, not %+v", record.Harness, want)
	}
	if record.Project == nil || *record.Project != (imageLayer{PlanSHA256: projectSum, PlanFile: projectPlan}) {
		t.Errorf("the image record's project is %+v, not %+v", record.Project, imageLayer{PlanSHA256: projectSum, PlanFile: projectPlan})
	}

	if err := os.Remove(filepath.Join(project, buildPlanFile)); err != nil {
		t.Fatal(err)
	}
	if err := m.writeImage(); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	record = imageRecord{}
	if err := json.Unmarshal(got, &record); err != nil {
		t.Fatal(err)
	}
	if record.Project != nil {
		t.Errorf("the image record still names a project layer: %+v", record.Project)
	}
}

// assemble writes the image record after building the harness layer.
func TestBuildImage(t *testing.T) {
	dir := top(t, "x9", "", "")
	writeFile(t, filepath.Join(dir, schematicsDir, "x9", buildPlanFile), "run sh\n", 0o644)
	h9 := filepath.Join(dir, "h9")
	writeFile(t, h9, `#!/bin/sh
[ "$1 $2" = "--plan /dev/fd/3" ] || exit 2
cat <&3 >/dev/null
`, 0o755)
	project := t.TempDir()
	var said bytes.Buffer
	m := &machine{h9: h9, top: dir, src: repoDir(t), data: t.TempDir(), dir: project, name: "x9",
		env: func(string) string { return "" }, stdout: &said, stderr: &said}
	if err := os.MkdirAll(m.shared(baseDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.build(context.Background(), false); err != nil {
		t.Fatalf("assemble: %v\n%s", err, &said)
	}
	data, err := os.ReadFile(m.vm(imageFile))
	if err != nil {
		t.Fatal(err)
	}
	var record imageRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if record.Schematic != "x9" || record.Project != nil {
		t.Errorf("the image record is %+v", record)
	}
	if _, err := os.Stat(m.shared("x9", buildPlanFile)); err != nil {
		t.Errorf("the built layer's plan is missing: %v", err)
	}
}

// A build makes the directory of each cache its cube names, in the user's
// cache, before its machine starts: the schematic's for the schematic's
// layer, and the project's, with its modules', for the project's. One
// that is there is left as it is.
func TestBuildCaches(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, cubeFile("x9")), `hyper9(run = ["sh"], build = [sh("ls " + cache("harness"))])`, 0o644)
	writeFile(t, filepath.Join(dir, modulesDir, "gems.star"), `GEMS = cache("gems")

def gems():
    return layer(build = [sh("ls " + GEMS)])
`, 0o644)
	project := t.TempDir()
	writeFile(t, filepath.Join(project, projectCubeFile), `load("gems.star", "gems")
hyper9(layers = [gems()], build = [sh("ls " + cache("project"))])
`, 0o644)
	var said bytes.Buffer
	m := &machine{top: dir, src: repoDir(t), data: filepath.Join(dir, dataDir), dir: project, name: "x9", env: func(string) string { return "" }, stdout: &said, stderr: &said}
	// An h9 that says what the cache holds when it starts.
	seen := filepath.Join(dir, "seen")
	m.h9 = filepath.Join(dir, "h9")
	writeFile(t, m.h9, "#!/bin/sh\nls '"+m.cache()+"' >> '"+seen+"' && echo -- >> '"+seen+"'\n", 0o755)

	writeFile(t, filepath.Join(m.cache(), "gems", "kept"), "from another build\n", 0o644)
	if err := m.buildLayer(context.Background(), false); err != nil {
		t.Fatalf("the schematic's build: %v\n%s", err, &said)
	}
	if err := m.buildProject(context.Background(), false); err != nil {
		t.Fatalf("the project's build: %v\n%s", err, &said)
	}
	got, err := os.ReadFile(seen)
	if want := "gems\nharness\n--\ngems\nharness\nproject\n--\n"; err != nil || string(got) != want {
		t.Errorf("the builds' machines started on a cache of %q, not %q: %v", got, want, err)
	}
	if got, _ := os.ReadFile(filepath.Join(m.cache(), "gems", "kept")); string(got) != "from another build\n" {
		t.Errorf("a build left %q of what a cache held", got)
	}

	// A name that is no directory there ends the build before its machine.
	if err := os.RemoveAll(filepath.Join(m.cache(), "project")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(m.cache(), "project"), "a file\n", 0o644)
	if err := m.buildProject(context.Background(), true); err == nil {
		t.Errorf("a build started on a cache that is a file:\n%s", &said)
	}
	if got, _ := os.ReadFile(seen); strings.Count(string(got), "--\n") != 2 {
		t.Errorf("its machine started: the cache was seen as %q", got)
	}
}

// cubetool is built for the machines' Linux, in the user's tools, from
// hypercube's sources, and built again over the one there is.
func TestBuildTools(t *testing.T) {
	src, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	m := &machine{top: t.TempDir(), src: src, data: t.TempDir()}
	bin := m.shared(toolsDir, "usr", "local", "bin", tool.Name)
	for range 2 {
		if err := m.buildTools(context.Background()); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(bin)
		if err != nil || !bytes.HasPrefix(data, []byte("\x7fELF")) {
			t.Fatalf("%s is no Linux program: %v", bin, err)
		}
	}
	if entries, _ := os.ReadDir(filepath.Dir(bin)); len(entries) != 1 {
		t.Errorf("the tools' bin holds %d files", len(entries))
	}
	m.src = m.top
	if err := m.buildTools(context.Background()); err == nil || !strings.Contains(err.Error(), tool.Name) {
		t.Errorf("with no sources: %v", err)
	}
	if _, err := os.Stat(bin); err != nil {
		t.Errorf("a build that failed left no tool: %v", err)
	}
}

// repoDir returns this repository's directory, which holds hypercube's
// sources, for a test whose hypercube's directory is a scratch one.
func repoDir(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}
