package hypercube

import (
	"bytes"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// cubed returns the plans, as text, and the credentials of a cubeFile.
func cubed(t *testing.T, src string) (machine, build string, credentials []string) {
	t.Helper()
	c, err := evalCube("x9", []byte(src))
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
dir './.vm/alpine:#L:ro'
dir './.vm/x9/layer:#L:ro'
tmp '#L:up'
dir ./.vm/x9/home:/mnt/home:rw
bind '/mnt/home:#L/root:c'
cwd . rw
allow read ./.vm
deny read ./.env
env TERM=xterm-256color
env TMPDIR=/tmp
net outbound
netallow udp!127.0.0.1!65535
netallow udp!::1!65535

# schematics/x9/cube.star
netallow tcp!a.example.com!443
netallow tcp!b.example.com!443
netallow tcp!git.example.com!22
memory 8G
env LANG=de_DE.UTF-8
env ONE=1
run x 'it''s'

# schematics/x9/cube.star, plan
timeout 5m
pids 100
allow read ./docs
`; machine != want {
		t.Errorf("the machine's plan is:\n%s\nnot:\n%s", machine, want)
	}
	// The hosts of the steps are the build's network, each once.
	if want := `# hypercube
dir './.vm/alpine:#L:ro'
dir './.vm/x9/layer:#L:up'
cwd ./schematics/x9 ro
net outbound
netallow tcp!dl-cdn.alpinelinux.org!443
memory 2G
timeout 30m
env HOME=/tmp

# schematics/x9/cube.star
netallow tcp!dl.example.com!443
netallow tcp!apk.example.com!8443
netallow tcp!more.example.com!443
run /bin/sh -euc `; !strings.HasPrefix(build, want) {
		t.Errorf("the build's plan is:\n%s\nnot:\n%s", build, want)
	}
	for _, want := range []string{
		"wget -q -O /etc/k/k.pub https://dl.example.com/k.pub && echo ''" + sum + "  /etc/k/k.pub'' | sha256sum -c -'",
		" 'echo https://apk.example.com:8443/stable >> /etc/apk/repositories && apk add --no-cache -- git ''x>1''' 'x --version' ",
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
		`load("x.star", "x")`: "load",
		`open("/etc/passwd")`: "open",
		`[0 for a in range(100000) for b in range(100000)]`: "too many steps",
	} {
		if _, err := evalCube("x9", []byte(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s\ngives the error %v, with no %q", src, err, want)
		}
	}
}

// A schematic is a cube.star or plan files, and never both.
func TestCubeOrPlans(t *testing.T) {
	dir := top(t, "x9", "run sh\n", "")
	writeFile(t, filepath.Join(dir, schematicsDir, "x9", cubeFile), `cube(run = ["sh"])`, 0o644)
	m := &machine{top: dir, dir: dir, name: "x9", env: func(string) string { return "" }}
	if _, err := m.plan(false); err == nil || !strings.Contains(err.Error(), planFile) {
		t.Errorf("a schematic with both: %v", err)
	}
}

// The steps of a build, in a real machine: in order, each a shell of its
// own in the schematic's directory, with the layer taking what they write,
// and none after one that fails.
func TestCubeBuild(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		m.name, m.evaluated = "steps9", nil
		dir := filepath.Join(m.top, schematicsDir, m.name)
		writeFile(t, filepath.Join(dir, "beside.sh"), "echo \"it's $1\" >> /etc/steps\n", 0o644)
		build := func(steps string) (string, error) {
			writeFile(t, filepath.Join(dir, cubeFile), "cube(run = ['sh'], build = ["+steps+"])", 0o644)
			var out bytes.Buffer
			b := *m
			b.stdout, b.stderr = &out, &out
			err := b.buildLayer(deadline(t), true)
			return out.String(), err
		}
		if out, err := build(`sh("X=1; echo one > /etc/steps"), sh("sh ./beside.sh two"), sh("echo \"${X:-unset}\" >> /etc/steps")`); err != nil {
			t.Fatalf("the build: %v\n%s", err, out)
		}
		steps := filepath.Join(vmDir, m.name, layerDir, "etc", "steps")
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
