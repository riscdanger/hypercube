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
hyper9(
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
dir '~/.h9/cube/vm/alpine:#L:ro'
dir '~/.h9/cube/vm/x9/layer:#L:ro'
tmp '#L:up'
dir '~/.h9/cube/empty:#L/home/cube:ro'
dir ./.h9/x9/home:/mnt/home:rw
bind '/mnt/home:#L/home/cube:c'
cwd . rw
deny read ./.env
env HOME=/home/cube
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
dir '~/.h9/cube/vm/alpine:#L:ro'
dir '~/.h9/cube/vm/tools:#L:ro'
dir '~/.h9/cube/vm/x9/layer:#L:up'
dir ~/.h9/cube/cache:/mnt/cache:rw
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
	machine, _, _ = cubed(t, `hyper9(run = ["sh"])`)
	if !strings.Contains(machine, "\nnet disable\n") || strings.Contains(machine, "netallow") {
		t.Errorf("with no net, the machine's plan is:\n%s", machine)
	}
}

// mounts ask for the machine's paths to follow the host's home, and a later
// mount of a path replaces an earlier one.
func TestCubeMounts(t *testing.T) {
	c, err := evalCube("x9", []byte(`
hyper9(
    run = ["sh"],
    mounts = [
        mount("~/a", write = True),
        mount("~/a"),
        mount("/opt/x"),
    ],
)
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.mounts) != 2 {
		t.Fatalf("mounts = %[1]q, want 2", c.mounts)
	}
	if want := (hostMount{path: "~/a", from: cubeFile("x9")}); c.mounts[0] != want {
		t.Errorf("the first mount is %+v, not %+v", c.mounts[0], want)
	}
	if want := (hostMount{path: "/opt/x", from: cubeFile("x9")}); c.mounts[1] != want {
		t.Errorf("the second mount is %+v, not %+v", c.mounts[1], want)
	}
}

func TestCubeErrors(t *testing.T) {
	for src, want := range map[string]string{
		``:                               "no call of hyper9()",
		`cube(run = ["sh"])`:             "undefined: cube",
		`hyper9()`:                       "run",
		`hyper9(run = [])`:               "run needs a program",
		`hyper9(["sh"])`:                 "by name",
		`hyper9(run = ["sh"], nte = [])`: "nte",
		"hyper9(run = ['sh'])\nhyper9(run = ['x'])":                   "called twice",
		`hyper9(run = ["sh"], net = ["https://example.com"])`:         "neither a host's name",
		`hyper9(run = ["sh"], env = {"A": 1})`:                        "not a string",
		`hyper9(run = ["sh"], env = {"A": "1\n2"})`:                   "newline",
		`hyper9(run = ["sh"], port = 0)`:                              "port",
		`hyper9(run = ["sh"], port = 65536)`:                          "port",
		`hyper9(run = ["sh"], port = "8080")`:                         "port",
		`hyper9(run = ["sh"], port = -1)`:                             "port",
		`hyper9(run = ["sh"], credentials = ["A=b"])`:                 "no variable's name",
		`hyper9(run = ["sh"], build = ["apk add git"])`:               "not a step",
		`hyper9(run = ["sh"], build = [sh("a\nb")])`:                  "a step is one line",
		`hyper9(run = ["sh"], plan = "run 'x")`:                       "quote",
		`fetch("http://example.com/x", to = "/x", sha256 = "")`:       "https://",
		`fetch("https://example.com/x", to = "/x")`:                   "sha256",
		`fetch("https://example.com/x", to = "/x", sha256 = "abc")`:   "64 hex",
		`fetch("https://example.com/x", to = "x", sha256 = "` + `0")`: "absolute path",
		`apk()`:                                  "no package",
		`cache("")`:                              "no cache's name",
		`cache("a/b")`:                           "no cache's name",
		`cache("..")`:                            "no cache's name",
		`hyper9(run = ["sh"], mounts = ["~/a"])`: "not a mount()",
		`hyper9(run = ["sh"], mounts = [mount("relative")])`: "absolute host path",
		`hyper9(run = ["sh"], mounts = [mount("~")])`:        "host's home",
		`hyper9(run = ["sh"], mounts = [mount("~/../x")])`:   "under the host's home",
		`hyper9(run = ["sh"], mounts = [mount("/")])`:        "host's root",
		`hyper9(run = ["sh"], mounts = [mount("/a:b")])`:     "no host path",
		`load("x.star", "x")`:                                "load",
		`open("/etc/passwd")`:                                "open",
		`[0 for a in range(100000) for b in range(100000)]`:  "too many steps",
	} {
		if _, err := evalCube("x9", []byte(src), nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\ngives the error %v, with no %q", src, err, want)
		}
	}
}

// A schematic is a Starlark file or a directory of plans, and never both.
func TestCubeOrPlans(t *testing.T) {
	dir := top(t, "x9", "run sh\n", "")
	writeFile(t, filepath.Join(dir, cubeFile("x9")), `hyper9(run = ["sh"])`, 0o644)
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
			writeFile(t, filepath.Join(m.top, cubeFile(m.name)), "hyper9(run = ['sh'], build = ["+steps+"])", 0o644)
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
hyper9(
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
	if want := `# HYPER9.star
net outbound
netallow udp!127.0.0.1!65535
netallow udp!::1!65535
netallow tcp!proxy.example.com!443
memory 8G
env A=1

# HYPER9.star, plan
allow read ./locked
`; err != nil || machine != want {
		t.Errorf("the project's machine lines are, %v:\n%s\nnot:\n%s", err, machine, want)
	}
	build, err := c.build.ToPlan()
	if want := `# HYPER9.star
netallow tcp!dl.example.com!443
netallow tcp!git.example.com!22
run /bin/sh -euc 'for step; do echo "+ $step" >&2; /bin/sh -euc "$step"; done' build make '/usr/local/bin/cubetool fetch -cache /srv/fetch https://dl.example.com/x /x ` + strings.Repeat("0", 64) + `'
`; err != nil || build != want {
		t.Errorf("the project's build lines are, %v:\n%s\nnot:\n%s", err, build, want)
	}

	// Every argument may be left out, and with no steps there is no layer.
	c, err = evalProjectCube([]byte(`hyper9(run = ["sh"])`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if machine, _ := c.machine.ToPlan(); c.layered || machine != "# HYPER9.star\nrun sh\n" {
		t.Errorf("a project's file with run alone: layered %v, lines:\n%s", c.layered, machine)
	}

	for src, want := range map[string]string{
		`hyper9(credentials = ["A"])`: "credentials",
		`hyper9(run = [])`:            "run needs a program",
		`hyper9(["sh"])`:              "by name",
		``:                            "no call of hyper9()",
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
		writeFile(t, filepath.Join(project, projectCubeFile), `hyper9(env = {"A": "1"})`, 0o644)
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
		"cube.star":  {Data: []byte(`hyper9(run = ["sh"])`)},
		"run.star":   {Data: []byte(`def r(): return layer(run = ["claude"])`)},
		"wrong.star": {Data: []byte(`x = 1 // 0`)},
	}
	c, err := evalProjectCube([]byte(`
load("tool.star", "tool")
hyper9(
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
	if want := `# HYPER9.star
net outbound
netallow udp!127.0.0.1!65535
netallow udp!::1!65535

# modules/tool.star
netallow tcp!tool.example.com!443
netallow tcp!a.example.com!443

# HYPER9.star
netallow tcp!own.example.com!443

# modules/tool.star
memory 6G
env TOOL=1.0

# HYPER9.star
env SHARED=own

# modules/tool.star, plan
allow read ./tool

# HYPER9.star, plan
allow read ./own
`; err != nil || machine != want {
		t.Errorf("the machine's lines are, %v:\n%s\nnot:\n%s", err, machine, want)
	}
	build, err := c.build.ToPlan()
	if want := `# modules/tool.star
netallow tcp!dl.example.com!443

# HYPER9.star
run /bin/sh -euc 'for step; do echo "+ $step" >&2; /bin/sh -euc "$step"; done' build 'mkdir -p /srv/apk && apk add --cache-dir /srv/apk --update-cache -- base' 'install tool 1.0' make
`; err != nil || build != want {
		t.Errorf("the build's lines are, %v:\n%s\nnot:\n%s", err, build, want)
	}

	// A schematic's run can be a layer's.
	if _, err := evalCube("x9", []byte(`load("run.star", "r")`+"\nhyper9(layers = [r()])"), modules); err != nil {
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
		`hyper9(layers = ["tool"])`:                          "not a layer",
		`hyper9(layers = [layer(run = [])])`:                 "run needs a program",
		`load("tool.star", "tool")` + "\nx = {tool('1'): 1}": "unhashable",
	} {
		if _, err := evalProjectCube([]byte(src), modules); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\ngives the error %v, with no %q", src, err, want)
		}
	}
	if _, err := evalCube("x9", []byte(`hyper9(layers = [layer(env = {"A": "1"})])`), modules); err == nil || !strings.Contains(err.Error(), "no run") {
		t.Errorf("a schematic with no run in it or its layers: %v", err)
	}
}

// A cube has the caches its file names with cache(), and those the modules
// it loads name, when they are loaded and when their functions are called:
// each once, for a build to make. fetch() and apk() make their own.
func TestCubeCaches(t *testing.T) {
	modules := fstest.MapFS{
		"gems.star": {Data: []byte(`load("specs.star", "SPECS")
GEMS = cache("gems")

def gems():
    return layer(build = [sh("ls " + GEMS + " " + SPECS + " " + cache("docs"))])
`)},
		"specs.star": {Data: []byte(`SPECS = cache("specs")`)},
	}
	const src = `load("gems.star", "gems")
hyper9(run = ["sh"], layers = [gems()], build = [apk("git"), sh("ls " + cache("b") + " " + cache("a") + " " + cache("a"))])
after = cache("after")
`
	want := []string{"a", "after", "b", "docs", "gems", "specs"}
	c, err := evalCube("x9", []byte(src), modules)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.caches, want) {
		t.Errorf("the schematic's caches are %q, not %q", c.caches, want)
	}
	// One file's are not the next's.
	if c, err = evalProjectCube([]byte(`hyper9(build = [sh("ls " + cache("own"))])`), modules); err != nil {
		t.Fatal(err)
	} else if want := []string{"own"}; !slices.Equal(c.caches, want) {
		t.Errorf("a project's caches are %q, not %q", c.caches, want)
	}
	if c, err = evalProjectCube([]byte(`hyper9(env = {"A": "b"})`), modules); err != nil {
		t.Fatal(err)
	} else if len(c.caches) != 0 {
		t.Errorf("a cube that names no cache has %q", c.caches)
	}
}

// This repository's modules, in a project's file as this repository's own
// is: git, and Go of a pinned version, in the layer.
func TestRepoModules(t *testing.T) {
	c, err := evalProjectCube([]byte(`
load("git.star", "git")
load("go.star", "go")
hyper9(layers = [git(), go("1.27.5")])
`), os.DirFS(modulesDir))
	if err != nil {
		t.Fatal(err)
	}
	machine, _ := c.machine.ToPlan()
	build, _ := c.build.ToPlan()
	// The cache go.star keeps the modules in, for a build to make.
	if want := []string{"gomod"}; !slices.Equal(c.caches, want) {
		t.Errorf("the cube's caches are %q, not %q", c.caches, want)
	}
	// In the machine, Go is the layer's and no other, and the hosts are
	// each module's own: where code is, and Go's.
	for _, want := range []string{
		"\nenv GOTOOLCHAIN=local\n",
		"\n# modules/git.star\nnetallow tcp!github.com!443\nnetallow tcp!*.github.com!443\n",
		"\n# modules/go.star\nnetallow tcp!golang.org!443\nnetallow tcp!proxy.golang.org!443\nnetallow tcp!sum.golang.org!443\nnetallow tcp!pkg.go.dev!443\nnetallow tcp!goproxy.io!443\n",
	} {
		if !strings.Contains(machine, want) {
			t.Errorf("the machine's lines have no %q:\n%s", want, machine)
		}
	}
	if strings.Contains(machine, "storage.googleapis.com") {
		t.Errorf("the machine reaches Go's storage host:\n%s", machine)
	}
	// What the layer lacks, Go fetches through MANIFOLD, and checks: the
	// proxy and the checksum database are routes, and no line of a file.
	if strings.Contains(machine, "GOPROXY") || strings.Contains(machine, "GOSUMDB") {
		t.Errorf("a file's lines say where Go's proxy is, and the gateway isn't yet:\n%s", machine)
	}
	var routes []string
	for _, r := range c.routes {
		routes = append(routes, fmt.Sprint(r.name, " ", r.to, " ", r.env, " ", r.from))
	}
	if want := []string{
		"goproxy https://proxy.golang.org [[GOPROXY {url}]] modules/go.star",
		"gosumdb https://sum.golang.org [[GOSUMDB sum.golang.org {url}]] modules/go.star",
	}; !slices.Equal(routes, want) {
		t.Errorf("go()'s routes are %q, not %q", routes, want)
	}
	for _, want := range []string{
		"'mkdir -p /srv/apk && apk add --cache-dir /srv/apk --update-cache -- git'",
		"https://dl.google.com/go/go1.27.5.linux-",
		"'go version'",
		// Every module of the graph, into the shared cache, and from it
		// into the layer, each checked against go.sum, or else the
		// checksum database, which the build reaches itself: on a copy
		// of go.mod and go.sum, since Go writes go.sum what it lacks and
		// the project is read-only.
		"'[ ! -f go.mod ] || cp go.mod /tmp/project.mod' '[ ! -f go.sum ] || cp go.sum /tmp/project.sum' ",
		"GOSUMDB=sum.golang.org GOPROXY=https://proxy.golang.org GOMODCACHE=/srv/gomod go mod download -modfile=/tmp/project.mod all' ",
		"GOSUMDB=sum.golang.org GOPROXY=file:///srv/gomod/cache/download GOMODCACHE=/usr/local/gomod go mod download -modfile=/tmp/project.mod all' 'rm -f /tmp/project.mod /tmp/project.sum'",
		"netallow tcp!proxy.golang.org!443",
		"netallow tcp!sum.golang.org!443",
		"netallow tcp!storage.googleapis.com!443",
	} {
		if !strings.Contains(build, want) {
			t.Errorf("the build's lines have no %q:\n%s", want, build)
		}
	}
	if !c.gitIdentity {
		t.Error("git() passes no identity")
	}
	// With net = [], a module adds no host: what is left is the routes'.
	c, err = evalProjectCube([]byte(`
load("git.star", "git")
load("go.star", "go")
hyper9(layers = [git(net = []), go("1.27.5", net = [])])
`), os.DirFS(modulesDir))
	if err != nil {
		t.Fatal(err)
	}
	if machine, _ := c.machine.ToPlan(); strings.Contains(machine, "netallow tcp!") || !strings.Contains(machine, "\nnet outbound\n") {
		t.Errorf("with net = [], the modules' lines are:\n%s", machine)
	}
	c, err = evalProjectCube([]byte(`
load("git.star", "git")
hyper9(layers = [git(name = "Bot", email = "bot@example.com")])
`), os.DirFS(modulesDir))
	if err != nil {
		t.Fatal(err)
	}
	if machine, _ := c.machine.ToPlan(); c.gitIdentity || !strings.Contains(machine, "\nenv GIT_COMMITTER_EMAIL=bot@example.com\n") {
		t.Errorf("git(name, email): identity from the host %v, lines:\n%s", c.gitIdentity, machine)
	}
	if _, err := evalProjectCube([]byte(`load("go.star", "go")`+"\nhyper9(layers = [go('0.0.1')])"), os.DirFS(modulesDir)); err == nil || !strings.Contains(err.Error(), "pins no hashes") {
		t.Errorf("Go of a version with no hashes: %v", err)
	}
}

// A module has the hosts of its kind, under a name of its own, and each
// is a host or a pattern a cube's net takes, once.
func TestModuleHosts(t *testing.T) {
	for module, lists := range map[string][]string{
		"git.star":    {"GIT_HOSTS"},
		"go.star":     {"GO_HOSTS"},
		"docker.star": {"DOCKER_HOSTS", "REGISTRY_HOSTS"},
	} {
		for _, list := range lists {
			c, err := evalProjectCube([]byte(`load("`+module+`", "`+list+`")`+"\nhyper9(net = "+list+`, env = {"N": str(len(`+list+`))})`), os.DirFS(modulesDir))
			if err != nil {
				t.Errorf("%s's %s: %v", module, list, err)
				continue
			}
			machine, _ := c.machine.ToPlan()
			if got := strings.Count(machine, "\nnetallow tcp!"); got == 0 || !strings.Contains(machine, fmt.Sprintf("\nenv N=%d\n", got)) {
				t.Errorf("%s's %s is %d hosts, and not as many names:\n%s", module, list, got, machine)
			}
		}
	}
	c, err := evalProjectCube([]byte(`load("docker.star", "DOCKER_HOSTS")
load("git.star", "GIT_HOSTS")
hyper9(net = DOCKER_HOSTS + GIT_HOSTS)`), os.DirFS(modulesDir))
	if err != nil {
		t.Fatal(err)
	}
	machine, _ := c.machine.ToPlan()
	for _, want := range []string{"\nnetallow tcp!dhi.io!443\nnetallow tcp!dhi.io!80\n", "\nnetallow tcp!*.docker.com!443\n", "\nnetallow tcp!*.githubusercontent.com!443\n"} {
		if !strings.Contains(machine, want) {
			t.Errorf("no %q in:\n%s", want, machine)
		}
	}
}

// A cube's routes are what its machine reaches through MANIFOLD: each a
// name, an https URL, the variables that tell the machine the route's
// URL, and the headers the gateway sets there, a credential of the host's
// among them. A machine with routes has a network, and no host for them:
// the gateway's port is machine.routed's to add, when there is a gateway.
// The later route of a name is in place of the earlier.
func TestCubeRoutes(t *testing.T) {
	modules := fstest.MapFS{
		"api.star":  {Data: []byte(`def api(): return layer(routes = [route("api", "https://old.example.com", env = {"OLD": "{url}"})])`)},
		"keys.star": {Data: []byte(`def keys(): return layer(routes = [route("k", "https://example.com", headers = {"x-key": credential("HOME")})])`)},
	}
	c, err := evalCube("x9", []byte(`
load("api.star", "api")
hyper9(
    run = ["sh"],
    layers = [api()],
    credentials = ["OTHER"],
    routes = [
        route("plain", "https://example.com"),
        route(
            name = "api",
            to = "https://api.example.com/v1/",
            env = {"API_URL": "{url}", "API_DOCS": "{url}/docs"},
            headers = {"authorization": credential("API_TOKEN", prefix = "Bearer "), "x-version": "2"},
        ),
    ],
)`), modules)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range c.routes {
		got = append(got, fmt.Sprint(r.name, " ", r.to, " ", r.env, " ", r.headers, " ", r.credentials(), " ", r.from))
	}
	if want := []string{
		"api https://api.example.com/v1/ [[API_URL {url}] [API_DOCS {url}/docs]] [{authorization Bearer  API_TOKEN} {x-version 2 }] [API_TOKEN] schematics/x9.star",
		"plain https://example.com [] [] [] schematics/x9.star",
	}; !slices.Equal(got, want) {
		t.Errorf("the routes are\n%q, not\n%q", got, want)
	}
	if !slices.Equal(c.credentials, []string{"OTHER"}) {
		t.Errorf("the machine gets the credentials %q", c.credentials)
	}
	machine, _ := c.machine.ToPlan()
	if !strings.Contains(machine, "\nnet outbound\nnetallow udp!127.0.0.1!65535\n") || strings.Contains(machine, "netallow tcp!") {
		t.Errorf("a machine of routes alone has the network:\n%s", machine)
	}
	for _, word := range []string{"API_URL", "API_TOKEN", "example.com", "OLD"} {
		if strings.Contains(machine, word) {
			t.Errorf("a file's lines hold a route's %s:\n%s", word, machine)
		}
	}

	// A project's file has routes too, and names no variable of the
	// host's; nor does a module's layer.
	p, err := evalProjectCube([]byte(`hyper9(routes = [route("docs", "https://docs.example.com", env = {"DOCS": "{url}"}, headers = {"x-version": "2"})])`), nil)
	if err != nil || len(p.routes) != 1 || p.routes[0].from != projectCubeFile {
		t.Fatalf("a project's routes are %v, %v", p, err)
	}
	if machine, _ := p.machine.ToPlan(); !strings.Contains(machine, "net outbound\n") {
		t.Errorf("a project of routes alone adds the lines:\n%s", machine)
	}
	const keyed = `route("k", "https://example.com", headers = {"x-key": credential("HOME")})`
	if _, err := evalProjectCube([]byte(`hyper9(routes = [`+keyed+`])`), nil); err == nil || !strings.Contains(err.Error(), "only a schematic") {
		t.Errorf("a project's route with a credential: %v", err)
	}
	if _, err := evalCube("x9", []byte(`load("keys.star", "keys")`+"\nhyper9(run = ['sh'], layers = [keys()])"), modules); err == nil || !strings.Contains(err.Error(), "only a schematic") {
		t.Errorf("a module's route with a credential: %v", err)
	}

	for src, want := range map[string]string{
		`hyper9(run = ["sh"], routes = ["api"])`:                                      "not a route()",
		`route("a/b", "https://example.com")`:                                         "no route's name",
		`route("A", "https://example.com")`:                                           "no route's name",
		`route("a")`:                                                                  "to",
		`route("a", "http://example.com")`:                                            "not an https:// URL",
		`route("a", "example.com")`:                                                   "not an https:// URL",
		`route("a", "https://")`:                                                      "names no host",
		`route("a", "https://example.com/?x=1")`:                                      "more than a host and a path",
		`route("a", "https://user:pw@example.com")`:                                   "more than a host and a path",
		`route("a", "https://example.com", env = {"A-B": "{url}"})`:                   "not a variable's name",
		`route("a", "https://example.com", env = {"A": "1\n2"})`:                      "a line of text",
		`route("a", "https://example.com", env = {"A": 1})`:                           "a line of text",
		`route("a", "https://example.com", headers = {"host": "x"})`:                  "gateway's own header",
		`route("a", "https://example.com", headers = {"a b": "x"})`:                   "no header's name",
		`route("a", "https://example.com", headers = {"x": 1})`:                       "not a string or a credential()",
		`route("a", "https://example.com", headers = {"x": "1\n2"})`:                  "newline",
		`route("a", "https://example.com", headers = {"x": credential("K", "1\n2")})`: "newline",
		`credential("A=b")`:                                                           "no variable's name",
		`hyper9(run = ["sh"], credentials = ["K"], routes = [` + strings.Replace(keyed, "HOME", "K", 1) + `])`: "one or the other",
	} {
		_, err := evalCube("x9", []byte(src), nil)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\ngives the error %v, with no %q", src, err, want)
		} else if strings.Contains(err.Error(), "user:pw") {
			t.Errorf("%s\ngives an error with the URL's password: %v", src, err)
		}
	}
}

// forgejo builds a Forgejo route from its server, with the secret and the
// private Go hosts; only a schematic can include it.
func TestForgejo(t *testing.T) {
	c, err := evalCube("x9", []byte(`
hyper9(
    run = ["sh"],
    routes = [forgejo("https://git.example.com/", private = ["example.com", "*.internal.example"])],
)
`), os.DirFS(modulesDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.routes) != 1 {
		t.Fatalf("forgejo made %d routes", len(c.routes))
	}
	r := c.routes[0]
	if r.name != "forge" || r.to.String() != "https://git.example.com" || !r.build {
		t.Errorf("the route is %s to %s, build %v", r.name, r.to, r.build)
	}
	if want := []string{"tcp!example.com!443", "tcp!*.internal.example!443"}; !slices.Equal(r.net, want) {
		t.Errorf("the route's net is %q, not %q", r.net, want)
	}
	if s := r.secret(); s == nil || s.name != "forge" || s.prefix != "Bearer " ||
		s.login != "Make a Forgejo token for https://git.example.com with read access to the private repositories." {
		t.Errorf("the route's secret is %v", s)
	}
	if !slices.Contains(r.env, [2]string{"GOPRIVATE", "example.com,*.internal.example"}) {
		t.Errorf("the route's env is %q", r.env)
	}
	var gitConfig string
	for _, kv := range r.env {
		if kv[0] == "GIT_CONFIG_PARAMETERS" {
			gitConfig = kv[1]
		}
	}
	for _, want := range []string{
		"'url.{url}/.insteadOf'='https://git.example.com/'",
		"'http.{url}/.extraHeader'='Authorization: Bearer {token}'",
	} {
		if !strings.Contains(gitConfig, want) {
			t.Errorf("the route's Git config has no %q: %q", want, gitConfig)
		}
	}
	if _, err := evalProjectCube([]byte(`
hyper9(routes = [forgejo("https://git.example.com")])
`), os.DirFS(modulesDir)); err == nil || !strings.Contains(err.Error(), "only a schematic names the host's secrets") {
		t.Errorf("a project's forgejo route: %v", err)
	}
}

// The standard helpers are compiled in and need no load; docker is
// compiled in but loaded by name, and another module still loads by name.
func TestStandardPrelude(t *testing.T) {
	c, err := evalCube("x9", []byte(`
hyper9(
    run = ["sh"],
    layers = [git(), go("1.27.5")],
    routes = [forgejo("https://git.example.com", private = ["example.com"])],
)
`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !c.gitIdentity || !c.layered {
		t.Errorf("the standard helpers made a cube with git identity %v and layers %v", c.gitIdentity, c.layered)
	}
	var routes []string
	for _, r := range c.routes {
		routes = append(routes, r.name)
	}
	for _, want := range []string{"forge", "goproxy", "gosumdb"} {
		if !slices.Contains(routes, want) {
			t.Errorf("the routes are %q, with no %q", routes, want)
		}
	}
	if _, err := evalProjectCube([]byte(`hyper9(layers = [git()])`), nil); err != nil {
		t.Errorf("a project's standard git: %v", err)
	}
	if _, err := evalProjectCube([]byte(`hyper9(net = DOCKER_HOSTS)`), nil); err == nil || !strings.Contains(err.Error(), "undefined: DOCKER_HOSTS") {
		t.Errorf("docker is not preloaded, but its hosts: %v", err)
	}
	if _, err := evalProjectCube([]byte(`load("docker.star", "DOCKER_HOSTS")
hyper9(net = DOCKER_HOSTS)`), nil); err != nil {
		t.Errorf("docker's own load: %v", err)
	}
	modules := fstest.MapFS{
		"custom.star": {Data: []byte(`def custom(): return layer(env = {"CUSTOM": "1"})`)},
	}
	if _, err := evalProjectCube([]byte(`load("custom.star", "custom")
hyper9(layers = [custom()])`), modules); err != nil {
		t.Errorf("a custom module: %v", err)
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
hyper9(layers = [docs()], readonly = ["./keys/", "docs/../LICENSE", "a b"])`), modules)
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
	if c, err := evalCube("x9", []byte(`hyper9(run = ["sh"], readonly = ["vendor"])`), nil); err != nil || !slices.Equal(c.readonly, []readonly{{"vendor", cubeFile("x9")}}) {
		t.Errorf("a schematic's readonly is %q, %v", c.readonly, err)
	}
	for _, p := range []any{"", ".", "./", "..", "../x", "a/../../x", "/etc", ".env", "./.env/x", ".h9", ".h9/x9/home", ".hypercube", ".hypercube/x9/home", "a\nb", 1} {
		src := fmt.Sprintf("hyper9(readonly = [%q])", p)
		if n, ok := p.(int); ok {
			src = fmt.Sprintf("hyper9(readonly = [%d])", n)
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
hyper9(layers = [go("1.27.5", modules = False, tools = ["example.com/cmd/a@v1.0.0", "example.com/b@latest"])])
`), os.DirFS(modulesDir))
	if err != nil {
		t.Fatal(err)
	}
	build, _ := c.build.ToPlan()
	const install = "'GOTOOLCHAIN=local GOFLAGS=-modcacherw CGO_ENABLED=0 GOBIN=/usr/local/bin GOMODCACHE=/tmp/gotools GOCACHE=/tmp/gotools-build " +
		"GOPROXY=file:///srv/gomod/cache/download,https://proxy.golang.org GOSUMDB=sum.golang.org go install "
	for _, want := range []string{
		install + "example.com/cmd/a@v1.0.0' " + install + "example.com/b@latest' ",
		"'mkdir -p /srv/gomod/cache/download && cp -R /tmp/gotools/cache/download/. /srv/gomod/cache/download/ && rm -rf /tmp/gotools /tmp/gotools-build'\n",
		"netallow tcp!proxy.golang.org!443",
		"netallow tcp!sum.golang.org!443",
		"netallow tcp!storage.googleapis.com!443",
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
hyper9(layers = [go("1.27.5", tools = [%q])])`
		if _, err := evalProjectCube([]byte(fmt.Sprintf(src, tool)), os.DirFS(modulesDir)); err == nil {
			t.Errorf("the tool %q is taken", tool)
		}
	}
}

// A route's swap names the headers its secret goes in, and its env the
// token the machine has for it. A secret is the host's, as a credential
// is: only a schematic names one.
func TestCubeSecrets(t *testing.T) {
	modules := fstest.MapFS{
		"kept.star": {Data: []byte(`def kept(): return layer(routes = [route("k", "https://example.com", swap = {"x-key": secret("k")})])`)},
	}
	c, err := evalCube("x9", []byte(`
KEY = secret("api", prefix = "Bearer ", login = "The settings page makes one.")
hyper9(
    run = ["sh"],
    routes = [
        route("api", "https://api.example.com", swap = {"authorization": KEY, "x-api-key": secret("api")},
              env = {"API_URL": "{url}", "API_TOKEN": "{token}"}, headers = {"x-version": "2"}),
        route("plain", "https://example.com"),
    ],
)`), modules)
	if err != nil {
		t.Fatal(err)
	}
	api, plain := c.routes[0], c.routes[1]
	if got, want := fmt.Sprint(api.swaps), "[{authorization {api Bearer  The settings page makes one.}} {x-api-key {api  }}]"; got != want {
		t.Errorf("the swaps are %s, not %s", got, want)
	}
	if s := api.secret(); s == nil || s.name != "api" || s.login == "" || plain.secret() != nil {
		t.Errorf("the routes' secrets are %v and %v", s, plain.secret())
	}
	if machine, _ := c.machine.ToPlan(); strings.Contains(machine, "API_") || strings.Contains(machine, "{token}") {
		t.Errorf("a file's lines hold a route's variables:\n%s", machine)
	}

	const kept = `route("k", "https://example.com", swap = {"x-key": secret("k")})`
	if _, err := evalProjectCube([]byte(`hyper9(routes = [`+kept+`])`), nil); err == nil || !strings.Contains(err.Error(), "only a schematic names the host's secrets") {
		t.Errorf("a project's route with a secret: %v", err)
	}
	if _, err := evalCube("x9", []byte(`load("kept.star", "kept")`+"\nhyper9(run = ['sh'], layers = [kept()])"), modules); err == nil || !strings.Contains(err.Error(), "only a schematic names the host's secrets") {
		t.Errorf("a module's route with a secret: %v", err)
	}

	for src, want := range map[string]string{
		`secret("a/b")`:                   "no secret's name",
		`secret("A")`:                     "no secret's name",
		`secret("")`:                      "no secret's name",
		`secret("a", "1\n")`:              "newline",
		`secret("a", login = "one\ntwo")`: "newline",
		`route("a", "https://example.com", swap = {"x-key": "a"})`:                                 "not a secret()",
		`route("a", "https://example.com", swap = {"x-key": credential("K")})`:                     "not a secret()",
		`route("a", "https://example.com", swap = {"host": secret("a")})`:                          "gateway's own header",
		`route("a", "https://example.com", swap = {"a b": secret("a")})`:                           "no header's name",
		`route("a", "https://example.com", swap = {1: secret("a")})`:                               "not a header's name",
		`route("a", "https://example.com", swap = {"x-a": secret("a"), "x-b": secret("b")})`:       "a route has one secret",
		`route("a", "https://example.com", env = {"A": "{token}"})`:                                "no swap that names one",
		`route("a", "https://example.com", headers = {"x-key": secret("a")})`:                      "not a string or a credential()",
		`hyper9(run = ["sh"], routes = [route("a", "https://example.com", swap = [secret("a")])])`: "swap",
		`hyper9(run = ["sh"], credentials = [secret("a")])`:                                        "credentials",
	} {
		if _, err := evalCube("x9", []byte(src), nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\ngives the error %v, with no %q", src, err, want)
		}
	}
}
