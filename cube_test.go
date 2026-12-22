package hypercube

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// cubed returns the plans, as text, and the credentials of a cubeFile.
func cubed(t *testing.T, src string) (machine, build string, credentials []string) {
	t.Helper()
	c, err := evalCube("x9", []byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	if machine, err = c.machine.ToPlan(); err != nil {
		t.Fatal(err)
	}
	if build, err = c.build.ToPlan(); err != nil {
		t.Fatal(err)
	}
	return machine, build, c.credentials
}

func TestCube(t *testing.T) {
	const sum = "395759c1f7449ef4cdef305a42e820f3c766d6090d142634ebdb049f113168b6"
	machine, build, credentials := cubed(t, `
hosts = ["%s.example.com" % n for n in ["a", "b"]]
cube(
    run = ["x", "it's"],
    memory = "8G",
    net = hosts + ["tcp!git.example.com!22"],
    env = {"LANG": "de_DE.UTF-8", "ONE": "1"},
    credentials = ["X_KEY"],
    plan = "timeout 5m; pids 100\nallow read ./docs",
    build = [
        fetch("https://dl.example.com/k.pub", to = "/etc/k/k.pub", sha256 = "`+sum+`"),
        apk("git", "x>1", repositories = ["https://apk.example.com:8443/stable"]),
        sh("x --version"),
        fetch("https://dl.example.com/two", to = "/two", sha256 = "`+sum+`"),
    ],
    build_net = ["more.example.com"],
)
`)
	if want := `# hypercube
dir '~/.hypercube/vm/alpine:#L:ro'
dir '~/.hypercube/vm/x9/layer:#L:ro'
tmp '#L:up'
dir ./.hypercube/x9/home:/mnt/home:rw
bind '/mnt/home:#L/root:c'
cwd . rw
deny read ./.env
env TERM=xterm-256color
env TMPDIR=/tmp
net outbound
netallow udp!127.0.0.1!65535
netallow udp!::1!65535

# schematics/x9.star
netallow tcp!a.example.com!443
netallow tcp!b.example.com!443
netallow tcp!git.example.com!22
memory 8G
env LANG=de_DE.UTF-8
env ONE=1
run x 'it''s'

# schematics/x9.star, plan
timeout 5m
pids 100
allow read ./docs
`; machine != want {
		t.Errorf("the machine's plan is:\n%s\nnot:\n%s", machine, want)
	}
	// The hosts of the steps are the build's network, each once.
	if want := `# hypercube
dir '~/.hypercube/vm/alpine:#L:ro'
dir '~/.hypercube/vm/tools:#L:ro'
dir '~/.hypercube/vm/x9/layer:#L:up'
dir ~/.hypercube/cache:/mnt/cache:rw
cwd ./schematics ro
bind '/mnt/cache:#L/srv:c'
net outbound
netallow tcp!dl-cdn.alpinelinux.org!443
memory 2G
timeout 30m
env HOME=/tmp

# schematics/x9.star
netallow tcp!dl.example.com!443
netallow tcp!apk.example.com!8443
netallow tcp!more.example.com!443
run /bin/sh -euc `; !strings.HasPrefix(build, want) {
		t.Errorf("the build's plan is:\n%s\nnot:\n%s", build, want)
	}
	for _, want := range []string{
		// The file from the cache, by its hash, else from the web, kept
		// in the cache.
		"'/usr/local/bin/cubetool fetch -cache /srv/fetch https://dl.example.com/k.pub /etc/k/k.pub " + sum + "'",
		// The packages are kept in the cache, and the index read again.
		" 'echo https://apk.example.com:8443/stable >> /etc/apk/repositories && mkdir -p /srv/apk && apk add --cache-dir /srv/apk --update-cache -- git ''x>1''' 'x --version' ",
	} {
		if !strings.Contains(build, want) {
			t.Errorf("no %s in the build's plan:\n%s", want, build)
		}
	}
	if !slices.Equal(credentials, []string{"X_KEY"}) {
		t.Errorf("the credentials are %q", credentials)
	}

	// A cube that names no host has no network, not all of it.
	machine, _, _ = cubed(t, `cube(run = ["sh"])`)
	if !strings.Contains(machine, "\nnet none\n") || strings.Contains(machine, "netallow") {
		t.Errorf("with no net, the machine's plan is:\n%s", machine)
	}
}

func TestCubeErrors(t *testing.T) {
	for src, want := range map[string]string{
		``:                                      "no call of cube()",
		`cube()`:                                "run",
		`cube(run = [])`:                        "run needs a program",
		`cube(["sh"])`:                          "by name",
		`cube(run = ["sh"], nte = [])`:          "nte",
		"cube(run = ['sh'])\ncube(run = ['x'])": "called twice",
		`cube(run = ["sh"], net = ["https://example.com"])`:           "neither a host's name",
		`cube(run = ["sh"], env = {"A": 1})`:                          "not a string",
		`cube(run = ["sh"], env = {"A": "1\n2"})`:                     "newline",
		`cube(run = ["sh"], credentials = ["A=b"])`:                   "no variable's name",
		`cube(run = ["sh"], build = ["apk add git"])`:                 "not a step",
		`cube(run = ["sh"], build = [sh("a\nb")])`:                    "a step is one line",
		`cube(run = ["sh"], plan = "run 'x")`:                         "quote",
		`fetch("http://example.com/x", to = "/x", sha256 = "")`:       "https://",
		`fetch("https://example.com/x", to = "/x")`:                   "sha256",
		`fetch("https://example.com/x", to = "/x", sha256 = "abc")`:   "64 hex",
		`fetch("https://example.com/x", to = "x", sha256 = "` + `0")`: "absolute path",
		`apk()`:               "no package",
		`cache("")`:           "no cache's name",
		`cache("a/b")`:        "no cache's name",
		`cache("..")`:         "no cache's name",
		`load("x.star", "x")`: "load",
		`open("/etc/passwd")`: "open",
		`[0 for a in range(100000) for b in range(100000)]`: "too many steps",
	} {
		if _, err := evalCube("x9", []byte(src), nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\ngives the error %v, with no %q", src, err, want)
		}
	}
}

// A schematic is a Starlark file or a directory of plans, and never both.
func TestCubeOrPlans(t *testing.T) {
	dir := top(t, "x9", "run sh\n", "")
	writeFile(t, filepath.Join(dir, cubeFile("x9")), `cube(run = ["sh"])`, 0o644)
	m := &machine{top: dir, dir: dir, name: "x9", env: func(string) string { return "" }}
	if _, err := m.plan(false); err == nil || !strings.Contains(err.Error(), planFile) {
		t.Errorf("a schematic with both: %v", err)
	}
}

// The steps of a build, in a real machine: in order, each a shell of its
// own in schematics/, with the layer taking what they write,
// and none after one that fails.
func TestCubeBuild(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		m.name, m.evaluated = "steps9", nil
		writeFile(t, filepath.Join(m.top, schematicsDir, "beside.sh"), "echo \"it's $1\" >> /etc/steps\n", 0o644)
		build := func(steps string) (string, error) {
			writeFile(t, filepath.Join(m.top, cubeFile(m.name)), "cube(run = ['sh'], build = ["+steps+"])", 0o644)
			var out bytes.Buffer
			b := *m
			b.stdout, b.stderr = &out, &out
			err := b.buildLayer(deadline(t), true)
			return out.String(), err
		}
		if out, err := build(`sh("X=1; echo one > /etc/steps"), sh("sh ./beside.sh two"), sh("echo \"${X:-unset}\" >> /etc/steps")`); err != nil {
			t.Fatalf("the build: %v\n%s", err, out)
		}
		steps := m.shared(m.name, layerDir, "etc", "steps")
		if got := hostFile(t, m, steps); got != "one\nit's two\nunset\n" {
			t.Errorf("the steps wrote %q", got)
		}
		if out, err := build(`sh("echo one > /etc/steps"), sh("false; echo two >> /etc/steps"), sh("echo three >> /etc/steps")`); err == nil {
			t.Errorf("a build with a step that fails ends well:\n%s", out)
		}
		if got := hostFile(t, m, steps); got != "one\n" {
			t.Errorf("with a step that fails, the steps wrote %q", got)
		}
	})
}

// A project's file adds only the lines of what it gives, all from it, and
// its build steps are the run line of the machine that builds its layer.
func TestProjectCube(t *testing.T) {
	c, err := evalProjectCube([]byte(`
cube(
    net = ["proxy.example.com"],
    env = {"A": "1"},
    memory = "8G",
    plan = "allow read ./locked\n",
    build = [sh("make"), fetch("https://dl.example.com/x", to = "/x", sha256 = "`+strings.Repeat("0", 64)+`")],
    build_net = ["dl.example.com", "tcp!git.example.com!22"],
)`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !c.layered || c.credentials != nil {
		t.Errorf("layered %v, credentials %q", c.layered, c.credentials)
	}
	machine, err := c.machine.ToPlan()
	if want := `# HYPERCUBE.star
net outbound
netallow udp!127.0.0.1!65535
netallow udp!::1!65535
netallow tcp!proxy.example.com!443
memory 8G
env A=1

# HYPERCUBE.star, plan
allow read ./locked
`; err != nil || machine != want {
		t.Errorf("the project's machine lines are, %v:\n%s\nnot:\n%s", err, machine, want)
	}
	build, err := c.build.ToPlan()
	if want := `# HYPERCUBE.star
netallow tcp!dl.example.com!443
netallow tcp!git.example.com!22
run /bin/sh -euc 'for step; do echo "+ $step" >&2; /bin/sh -euc "$step"; done' build make '/usr/local/bin/cubetool fetch -cache /srv/fetch https://dl.example.com/x /x ` + strings.Repeat("0", 64) + `'
`; err != nil || build != want {
		t.Errorf("the project's build lines are, %v:\n%s\nnot:\n%s", err, build, want)
	}

	// Every argument may be left out, and with no steps there is no layer.
	c, err = evalProjectCube([]byte(`cube(run = ["sh"])`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if machine, _ := c.machine.ToPlan(); c.layered || machine != "# HYPERCUBE.star\nrun sh\n" {
		t.Errorf("a project's file with run alone: layered %v, lines:\n%s", c.layered, machine)
	}

	for src, want := range map[string]string{
		`cube(credentials = ["A"])`: "credentials",
		`cube(run = [])`:            "run needs a program",
		`cube(["sh"])`:              "by name",
		``:                          "no call of cube()",
	} {
		if _, err := evalProjectCube([]byte(src), nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\ngives the error %v, with no %q", src, err, want)
		}
	}
}

// A project's lines are its Starlark file or its plan files, never both.
func TestProjectCubeOrPlans(t *testing.T) {
	dir := top(t, "x9", "run sh\n", "")
	for _, name := range []string{planFile, buildPlanFile} {
		project := t.TempDir()
		writeFile(t, filepath.Join(project, projectCubeFile), `cube(env = {"A": "1"})`, 0o644)
		writeFile(t, filepath.Join(project, name), "env B=2\n", 0o644)
		m := &machine{top: dir, dir: project, name: "x9", env: func(string) string { return "" }}
		if _, err := m.plan(false); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("a project with %s and %s: %v", projectCubeFile, name, err)
		}
	}
}

// Modules a file loads, whose layers go under what the file says: each
// line from the file that says it, in the order of the layers.
func TestModules(t *testing.T) {
	modules := fstest.MapFS{
		"tool.star": {Data: []byte(`
load("base.star", "base")

def tool(version):
    return layer(
        layers = [base()],
        net = ["tool.example.com", "a.example.com"],
        env = {"TOOL": version, "SHARED": "tool"},
        memory = "6G",
        plan = "allow read ./tool\n",
        build = [sh("install tool " + version)],
        build_net = ["dl.example.com"],
    )
`)},
		"base.star": {Data: []byte(`
def base():
    return layer(build = [apk("base")], git_identity = True)
`)},
		"self.star":  {Data: []byte(`load("self.star", "x")`)},
		"cred.star":  {Data: []byte(`def c(): return layer(credentials = ["A"])`)},
		"cube.star":  {Data: []byte(`cube(run = ["sh"])`)},
		"run.star":   {Data: []byte(`def r(): return layer(run = ["claude"])`)},
		"wrong.star": {Data: []byte(`x = 1 // 0`)},
	}
	c, err := evalProjectCube([]byte(`
load("tool.star", "tool")
cube(
    layers = [tool("1.0")],
    net = ["a.example.com", "own.example.com"],
    env = {"SHARED": "own"},
    plan = "allow read ./own\n",
    build = [sh("make")],
)`), modules)
	if err != nil {
		t.Fatal(err)
	}
	if !c.layered || !c.gitIdentity {
		t.Errorf("layered %v, git identity %v", c.layered, c.gitIdentity)
	}
	machine, err := c.machine.ToPlan()
	if want := `# HYPERCUBE.star
net outbound
netallow udp!127.0.0.1!65535
netallow udp!::1!65535

# modules/tool.star
netallow tcp!tool.example.com!443
netallow tcp!a.example.com!443

# HYPERCUBE.star
netallow tcp!own.example.com!443

# modules/tool.star
memory 6G
env TOOL=1.0

# HYPERCUBE.star
env SHARED=own

# modules/tool.star, plan
allow read ./tool

# HYPERCUBE.star, plan
allow read ./own
`; err != nil || machine != want {
		t.Errorf("the machine's lines are, %v:\n%s\nnot:\n%s", err, machine, want)
	}
	build, err := c.build.ToPlan()
	if want := `# modules/tool.star
netallow tcp!dl.example.com!443

# HYPERCUBE.star
run /bin/sh -euc 'for step; do echo "+ $step" >&2; /bin/sh -euc "$step"; done' build 'mkdir -p /srv/apk && apk add --cache-dir /srv/apk --update-cache -- base' 'install tool 1.0' make
`; err != nil || build != want {
		t.Errorf("the build's lines are, %v:\n%s\nnot:\n%s", err, build, want)
	}

	// A schematic's run can be a layer's.
	if _, err := evalCube("x9", []byte(`load("run.star", "r")`+"\ncube(layers = [r()])"), modules); err != nil {
		t.Errorf("a schematic whose run is a layer's: %v", err)
	}
	for src, want := range map[string]string{
		`load("../x.star", "x")`:                             "no module",
		`load("sub/x.star", "x")`:                            "no module",
		`load("missing.star", "x")`:                          "no module missing.star",
		`load("self.star", "x")`:                             "loads itself",
		`load("cred.star", "c")` + "\nc()":                   "credentials",
		`load("cube.star", "x")`:                             "cube",
		`load("wrong.star", "x")`:                            "modules/wrong.star",
		`cube(layers = ["tool"])`:                            "not a layer",
		`cube(layers = [layer(run = [])])`:                   "run needs a program",
		`load("tool.star", "tool")` + "\nx = {tool('1'): 1}": "unhashable",
	} {
		if _, err := evalProjectCube([]byte(src), modules); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\ngives the error %v, with no %q", src, err, want)
		}
	}
	if _, err := evalCube("x9", []byte(`cube(layers = [layer(env = {"A": "1"})])`), modules); err == nil || !strings.Contains(err.Error(), "no run") {
		t.Errorf("a schematic with no run in it or its layers: %v", err)
	}
}

// This repository's modules, in a project's file as this repository's own
// is: git, and Go of a pinned version, in the layer.
func TestRepoModules(t *testing.T) {
	c, err := evalProjectCube([]byte(`
load("git.star", "git")
load("go.star", "go")
cube(layers = [git(), go("1.27.5")])
`), os.DirFS(modulesDir))
	if err != nil {
		t.Fatal(err)
	}
	machine, _ := c.machine.ToPlan()
	build, _ := c.build.ToPlan()
	for _, want := range []string{"\nenv GOPROXY=off\n", "\nenv GOTOOLCHAIN=local\n"} {
		if !strings.Contains(machine, want) {
			t.Errorf("the machine's lines have no %q:\n%s", want, machine)
		}
	}
	for _, want := range []string{
		"'mkdir -p /srv/apk && apk add --cache-dir /srv/apk --update-cache -- git'",
		"https://dl.google.com/go/go1.27.5.linux-",
		"'go version'",
		// Every module of the graph, into the shared cache, and from it
		// into the layer, each checked against go.sum, or else the
		// checksum database, through the proxy.
		"GOSUMDB=''sum.golang.org https://proxy.golang.org/sumdb/sum.golang.org'' GOPROXY=https://proxy.golang.org GOMODCACHE=/srv/gomod go mod download all'",
		"GOSUMDB=''sum.golang.org https://proxy.golang.org/sumdb/sum.golang.org'' GOPROXY=file:///srv/gomod/cache/download GOMODCACHE=/usr/local/gomod go mod download all'",
		"netallow tcp!proxy.golang.org!443",
	} {
		if !strings.Contains(build, want) {
			t.Errorf("the build's lines have no %q:\n%s", want, build)
		}
	}
	if !c.gitIdentity {
		t.Error("git() passes no identity")
	}
	c, err = evalProjectCube([]byte(`
load("git.star", "git")
cube(layers = [git(name = "Bot", email = "bot@example.com")])
`), os.DirFS(modulesDir))
	if err != nil {
		t.Fatal(err)
	}
	if machine, _ := c.machine.ToPlan(); c.gitIdentity || !strings.Contains(machine, "\nenv GIT_COMMITTER_EMAIL=bot@example.com\n") {
		t.Errorf("git(name, email): identity from the host %v, lines:\n%s", c.gitIdentity, machine)
	}
	if _, err := evalProjectCube([]byte(`load("go.star", "go")`+"\ncube(layers = [go('0.0.1')])"), os.DirFS(modulesDir)); err == nil || !strings.Contains(err.Error(), "pins no hashes") {
		t.Errorf("Go of a version with no hashes: %v", err)
	}
}

// readonly names paths of the project, cleaned, each once, from the file
// that first names it, a module's layer's among them; and none outside the
// project, or of what hypercube hides or keeps there.
func TestReadonly(t *testing.T) {
	modules := fstest.MapFS{
		"docs.star": {Data: []byte(`def docs(): return layer(readonly = ["docs", "LICENSE"])`)},
	}
	c, err := evalProjectCube([]byte(`
load("docs.star", "docs")
cube(layers = [docs()], readonly = ["./keys/", "docs/../LICENSE", "a b"])`), modules)
	if err != nil {
		t.Fatal(err)
	}
	want := []readonly{
		{"docs", "modules/docs.star"},
		{"LICENSE", "modules/docs.star"},
		{"keys", projectCubeFile},
		{"a b", projectCubeFile},
	}
	if !slices.Equal(c.readonly, want) {
		t.Errorf("readonly is %q, not %q", c.readonly, want)
	}
	if c, err := evalCube("x9", []byte(`cube(run = ["sh"], readonly = ["vendor"])`), nil); err != nil || !slices.Equal(c.readonly, []readonly{{"vendor", cubeFile("x9")}}) {
		t.Errorf("a schematic's readonly is %q, %v", c.readonly, err)
	}
	for _, p := range []any{"", ".", "./", "..", "../x", "a/../../x", "/etc", ".env", "./.env/x", ".hypercube", ".hypercube/x9/home", "a\nb", 1} {
		src := fmt.Sprintf("cube(readonly = [%q])", p)
		if n, ok := p.(int); ok {
			src = fmt.Sprintf("cube(readonly = [%d])", n)
		}
		if c, err := evalProjectCube([]byte(src), nil); err == nil {
			t.Errorf("readonly = [%q] is taken, as %q", p, c.readonly)
		}
	}
}

// go()'s tools are installed with go install, from the shared cache and
// else the proxy, each module checked against the checksum database; the
// modules are kept in the cache, and neither they nor the build stay in
// the layer. A tool is a package@version, one word of shell.
func TestGoTools(t *testing.T) {
	c, err := evalProjectCube([]byte(`
load("go.star", "go")
cube(layers = [go("1.27.5", modules = False, tools = ["example.com/cmd/a@v1.0.0", "example.com/b@latest"])])
`), os.DirFS(modulesDir))
	if err != nil {
		t.Fatal(err)
	}
	build, _ := c.build.ToPlan()
	const install = "'GOTOOLCHAIN=local GOFLAGS=-modcacherw CGO_ENABLED=0 GOBIN=/usr/local/bin GOMODCACHE=/tmp/gotools GOCACHE=/tmp/gotools-build " +
		"GOPROXY=file:///srv/gomod/cache/download,https://proxy.golang.org GOSUMDB=''sum.golang.org https://proxy.golang.org/sumdb/sum.golang.org'' go install "
	for _, want := range []string{
		install + "example.com/cmd/a@v1.0.0' " + install + "example.com/b@latest' ",
		"'mkdir -p /srv/gomod/cache/download && cp -R /tmp/gotools/cache/download/. /srv/gomod/cache/download/ && rm -rf /tmp/gotools /tmp/gotools-build'\n",
		"netallow tcp!proxy.golang.org!443",
	} {
		if !strings.Contains(build, want) {
			t.Errorf("the build's lines have no %q:\n%s", want, build)
		}
	}
	if strings.Contains(build, "go mod download") {
		t.Errorf("with modules = False, the build downloads the modules:\n%s", build)
	}

	for _, tool := range []string{"example.com/a", "example.com/a@v1; rm -rf /", "example.com/a@$(x)", "a b@v1"} {
		src := `load("go.star", "go")
cube(layers = [go("1.27.5", tools = [%q])])`
		if _, err := evalProjectCube([]byte(fmt.Sprintf(src, tool)), os.DirFS(modulesDir)); err == nil {
			t.Errorf("the tool %q is taken", tool)
		}
	}
}
