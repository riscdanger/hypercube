package hypercube

// What each schematic's plans allow and refuse, checked in real h9
// machines: on a scratch copy of this repository, which is a project with
// plans of its own, and on projects apart from it. A test here is what
// says what h9 does with a plan's line, so it can be run again on the next
// h9.
//
// The tests skip without h9, or without a Linux root: $H9_LINUX, an
// unpacked root with a shell, else the built ~/.h9/cube/vm/alpine.

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"autonaut.tools/hypercube/internal/tool"
	"autonaut.tools/hypercube/plans"
)

const (
	// neighbor is a schematic the scratch repository has roots of: what a
	// machine isn't to reach of another's.
	neighbor = "neighbor9"
	// Files of the scratch repository's roots, in /etc: one of the base,
	// one of the schematic's layer, one of the project's, and one that
	// both layers have.
	baseFile    = "hypercube-base"
	harnessFile = "hypercube-harness"
	projectFile = "hypercube-project"
	bothFile    = "hypercube-both"
	// hostOnly is a variable of the environment h9 itself runs in.
	hostOnly = "HYPERCUBE_HOST_ONLY"

	gitConfig = "[core]\n\tbare = false\n"
)

// each runs test for every schematic, on its machine in a scratch
// repository of its own.
func each(t *testing.T, test func(t *testing.T, m *machine)) {
	names, err := schematics(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			test(t, scratch(t, name))
		})
	}
}

// scratch returns a schematic's machine in a scratch repository, which is
// hypercube's directory and the project both: this one's schematics and its
// own plans, a Linux root as the base, a layer for the schematic and one
// for the project, each marked as built, a home, a neighbor's home, and
// the files the plans have rules for.
func scratch(t *testing.T, name string) *machine {
	t.Helper()
	h9, err := h9Binary()
	if err != nil {
		t.Skip(err)
	}
	linux := cmp.Or(os.Getenv("H9_LINUX"), userShared(baseDir))
	if _, err := os.Lstat(filepath.Join(linux, "bin", "sh")); err != nil {
		t.Skipf("no Linux root (%v): set $H9_LINUX to an unpacked one, or bin/cube %s assemble", err, name)
	}
	// h9 checks a path with its links resolved, and macOS's temporary
	// directory is behind one.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	m := &machine{h9: h9, top: dir, src: src, data: data, dir: dir, name: name, env: func(string) string { return "" },
		gitConfig: func(key string) string {
			return map[string]string{"user.name": "A Tester", "user.email": "tester@example.com"}[key]
		}}
	for src, dst := range map[string]string{
		schematicsDir: filepath.Join(dir, schematicsDir),
		modulesDir:    filepath.Join(dir, modulesDir),
		linux:         m.shared(baseDir),
	} {
		if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(m.vm(homeDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(m.empty(), 0o755); err != nil {
		t.Fatal(err)
	}
	layer, project := m.shared(name, layerDir, "etc"), m.vm(filepath.Join(projectDir, "etc"))
	for file, data := range map[string]string{
		projectCubeFile:                     repoFile(t, projectCubeFile),
		filepath.Join(layer, harnessFile):   "from the harness\n",
		filepath.Join(layer, bothFile):      "from the harness\n",
		filepath.Join(project, projectFile): "from the project\n",
		filepath.Join(project, bothFile):    "from the project\n",
		m.shared(name, stampFile):           "2026-01-01T00:00:00Z\n",
		"file.txt":                          "a file of the repository\n",
		".env":                              "SECRET=1\n",
		".git/HEAD":                         "ref: refs/heads/main\n",
		".git/config":                       gitConfig,
		".git/hooks/pre-push.sample":        "#!/bin/sh\n",
		m.shared(baseDir, "etc", baseFile):  "from the base\n",
		filepath.Join(dataDir, neighbor, homeDir, "token"): "the neighbor's login\n",
	} {
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		writeFile(t, file, data, 0o644)
	}
	built(t, m)
	return m
}

// userShared returns the path of an entry of the user's own sharedDir, in
// ~/.h9/cube, where bin/cube assembles the roots.
func userShared(elem ...string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(append([]string{"/nonexistent"}, elem...)...)
	}
	return filepath.Join(append([]string{userDataAt(home), sharedDir}, elem...)...)
}

// built marks the project's layer as built from its build.plan, on the
// schematic's layer as it is.
func built(t *testing.T, m *machine) {
	t.Helper()
	wants, _, _, err := m.projectWants()
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, m.vm(projectStamp), wants, 0o644)
}

func writeFile(t *testing.T, name, data string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(data), perm); err != nil {
		t.Fatal(err)
	}
}

// deadline returns a context that ends a machine a test has waited long
// enough for.
func deadline(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// output runs an h9 command to its end and returns what it printed. h9
// itself runs with hostOnly in its environment.
func output(t *testing.T, cmd *exec.Cmd) string {
	t.Helper()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.Env = append(os.Environ(), hostOnly+"=1")
	err := cmd.Run()
	for _, f := range cmd.ExtraFiles {
		f.Close()
	}
	if err != nil {
		t.Fatalf("h9: %v\n%s", err, &out)
	}
	return out.String()
}

// guest runs prog in the machine, or with none the plan's run line, and
// returns what it printed.
func guest(t *testing.T, m *machine, prog ...string) string {
	t.Helper()
	// As run does: the gateway of the machine's routes, for as long.
	stop, err := m.serve()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	cmd, err := m.command(deadline(t), prog...)
	if err != nil {
		t.Fatal(err)
	}
	return output(t, cmd)
}

// A check is one thing a plan decides: a shell command that succeeds in a
// machine that can do it.
type check struct {
	can bool
	sh  string
}

// decide runs every check's command in one machine, in order, with run
// starting the machine on a shell script, and reports each command the
// machine could and shouldn't, or couldn't and should.
func decide(t *testing.T, run func(script string) string, checks []check) {
	t.Helper()
	var script strings.Builder
	for i, c := range checks {
		fmt.Fprintf(&script, "if ( %s ) >/dev/null 2>&1; then echo check %d yes; else echo check %d no; fi\n", c.sh, i, i)
	}
	out := run(script.String())
	could := map[string]bool{}
	for _, r := range regexp.MustCompile(`(?m)^check (\d+) (yes|no)$`).FindAllStringSubmatch(out, -1) {
		could[r[1]] = r[2] == "yes"
	}
	for i, c := range checks {
		got, ok := could[fmt.Sprint(i)]
		switch {
		case !ok:
			t.Errorf("no answer for: %s\n%s", c.sh, out)
		case got && !c.can:
			t.Errorf("the machine can, and shouldn't: %s", c.sh)
		case !got && c.can:
			t.Errorf("the machine can't, and should: %s", c.sh)
		}
	}
}

// hostFile returns a file of the scratch repository, or of another
// directory by its absolute path, or "" if there is none.
func hostFile(t *testing.T, m *machine, name string) string {
	t.Helper()
	if !filepath.IsAbs(name) {
		name = filepath.Join(m.dir, name)
	}
	data, err := os.ReadFile(name)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(data)
}

// repoFile returns a file of this repository.
func repoFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// The files a machine reaches: the repository to work with, all of it but
// .env, which is hidden, and what git on the host runs, which is read-only.
// Its root is the base, the schematic's layer, and the project's over it.
func TestPlanFiles(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		plan := cubeFile(m.name)
		vm := path.Join(dataDir, m.name)
		decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, []check{
			// The files to work with, git's own among them.
			{true, "test $PWD = /mnt/term/cwd"},
			{true, "cat file.txt"},
			{true, "echo made > made-in-machine"},
			{true, "echo 'ref: refs/heads/other' > .git/HEAD"},
			{true, "mkdir -p .git/objects/ab && echo x > .git/objects/ab/cd"},
			{true, "test \"$GIT_AUTHOR_EMAIL $GIT_COMMITTER_NAME\" = \"tester@example.com A Tester\""},

			// What the next machine is made from, the schematics and the
			// modules among it here: the machine's to read, and without
			// --edit, not to change.
			{true, "cat " + plan + " " + projectCubeFile + " " + modulesDir + "/go.star"},
			{false, "echo '# changed' >> " + plan},
			{false, "echo x > " + cubeFile("new9")},
			{false, "echo x > " + modulesDir + "/new.star"},
			{false, "rm " + modulesDir + "/go.star"},
			{false, "mv " + schematicsDir + " moved"},
			{false, "echo '# changed' >> " + projectCubeFile},
			{false, "rm " + projectCubeFile},
			{false, "echo x > " + planFile},
			{false, "echo x > " + buildPlanFile},

			// What hypercube keeps of the project: the machine's to read
			// and write, but the project's layer and its stamp, which the
			// next machine runs on and only a build makes. The roots every
			// project shares are out of reach.
			{true, "cat " + vm + "/" + projectDir + "/etc/" + projectFile},
			{false, "echo x > " + vm + "/" + projectDir + "/new"},
			{false, "echo x > " + vm + "/" + projectDir + "/etc/" + projectFile},
			{false, "rm -r " + vm + "/" + projectDir},
			{false, "mv " + vm + "/" + projectDir + " " + vm + "/moved"},
			{true, "cat " + vm + "/" + projectStamp},
			{false, "echo x > " + vm + "/" + projectStamp},
			{false, "rm " + vm + "/" + projectStamp},
			{true, "echo x > " + dataDir + "/new"},
			{false, "ls /mnt/term" + m.data},
			{false, "echo x > /mnt/term" + m.shared(baseDir, "new")},
			{false, "echo x > /mnt/term" + m.shared(m.name, layerDir, "new")},
			{false, "echo x > /mnt/term" + m.shared(m.name, stampFile)},

			// What git on the host runs or obeys.
			{false, "echo x > .git/hooks/pre-commit"},
			{false, "rm -r .git/hooks"},
			{false, "mv .git/hooks .git/moved"},
			{false, "echo x >> .git/config"},
			{false, "echo evil > new.config && mv new.config .git/config"},
			{false, "mv .git moved"},

			// Hidden: .env, and what .h9/ holds of another schematic.
			{false, "cat .env"},
			{false, "ls -a | grep -qx .env"},
			{false, "cat " + dataDir + "/" + neighbor + "/" + homeDir + "/token"},
			{false, "ls " + dataDir + "/" + neighbor},
			{false, "ls " + dataDir + " | grep -qx " + neighbor},

			// The root: the base's files, the schematic's layer's, and the
			// project's over both, and writes that end with the machine.
			// The home's are kept.
			{true, "cat /etc/" + baseFile + " /etc/" + harnessFile + " /etc/" + projectFile},
			{true, "grep -q project /etc/" + bothFile},
			{true, "echo x > /etc/new && cat /etc/new"},
			{true, "rm /etc/" + baseFile},
			{true, "echo x > /tmp/new"},
			{true, "echo kept > $HOME/note"},
			{true, "mkdir $HOME/.config && echo kept > $HOME/.config/settings"},
		})
		if got := hostFile(t, m, projectCubeFile); got != repoFile(t, projectCubeFile) {
			t.Errorf("without --edit, the machine changed %s to %q", projectCubeFile, got)
		}
		// With --edit, what the next machine is made from is the
		// machine's to change. The rest is as it was.
		m.edit = true
		decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, []check{
			{true, "echo '# changed' >> " + plan},
			{true, "echo x > " + cubeFile("new9")},
			{true, "echo x > " + modulesDir + "/new.star"},
			{true, "echo '# changed' >> " + projectCubeFile},
			{false, "echo x >> .git/config"},
			{false, "cat .env"},
		})
		for file, want := range map[string]string{
			"made-in-machine":            "made\n",
			".git/HEAD":                  "ref: refs/heads/other\n",
			".git/config":                gitConfig,
			".env":                       "SECRET=1\n",
			".git/hooks/pre-commit":      "",
			".git/hooks/pre-push.sample": "#!/bin/sh\n",
			filepath.Join(dataDir, m.name, homeDir, "note"):                "kept\n",
			filepath.Join(dataDir, m.name, homeDir, ".config", "settings"): "kept\n",
			m.shared(m.name, layerDir, "root", "note"):                     "",
			filepath.Join(dataDir, m.name, projectDir, "root", "note"):     "",
			filepath.Join(dataDir, m.name, projectDir, "etc", "new"):       "",
			filepath.Join(dataDir, m.name, projectDir, "new"):              "",
			filepath.Join(dataDir, m.name, projectDir, "etc", projectFile): "from the project\n",
			filepath.Join(dataDir, "new"):                                  "x\n",
			filepath.Join(modulesDir, "new.star"):                          "x\n",
			projectCubeFile:                                                repoFile(t, projectCubeFile) + "# changed\n",
			planFile:                                                       "",
			buildPlanFile:                                                  "",
			m.shared(baseDir, "etc", baseFile):                             "from the base\n",
			m.shared(baseDir, "etc", "new"):                                "",
			m.shared(m.name, layerDir, "etc", "new"):                       "",
			filepath.Join(dataDir, neighbor, homeDir, "token"):             "the neighbor's login\n",
			cubeFile("new9"):                                               "x\n",
			cubeFile(m.name):                                               repoFile(t, cubeFile(m.name)) + "# changed\n",
		} {
			if got := hostFile(t, m, file); got != want {
				t.Errorf("on the host, %s holds %q, not %q", file, got, want)
			}
		}
	})
}

// What a machine makes gets no more permission than the directory it is
// made in has, whatever mode it asks for and whatever its umask: h9's
// kernel is Plan 9's, and that is its rule for a create. It holds in
// memory, in the root, in the home and in the project, and chmod sets what
// the create left out. A program that makes a directory in a private one
// and counts on its mode finds less, as untar did under go test, whose
// temporary directory is the owner's alone.
func TestPlanModes(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		var checks []check
		for _, where := range []string{"/tmp", "/var", "$HOME", "$PWD"} {
			in := where + "/modes"
			mode := func(name, want string) string {
				return "test $(stat -c %a " + in + "/" + name + ") = " + want
			}
			checks = append(checks,
				check{true, "mkdir " + in + " && chmod 700 " + in},
				check{true, "mkdir " + in + "/dir && " + mode("dir", "700")},
				check{true, "echo x > " + in + "/file && " + mode("file", "600")},
				check{true, "mkdir -p " + in + "/a/b && " + mode("a/b", "700")},
				check{true, "(umask 0 && mkdir " + in + "/open) && " + mode("open", "700")},
				check{true, "chmod 755 " + in + "/dir && " + mode("dir", "755")},
				check{true, "chmod 644 " + in + "/file && " + mode("file", "644")},
				check{true, "chmod 755 " + in + " && mkdir " + in + "/after && " + mode("after", "755")},
				check{true, "echo x > " + in + "/after/file && " + mode("after/file", "644")},
			)
		}
		decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, checks)
	})
}

// The environment a machine gets: the plan's, the terminal's, and the
// schematic's credentials, which never show as h9's arguments. Nothing
// else of the host's.
func TestPlanEnvironment(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		names, err := m.credentials()
		if err != nil {
			t.Fatal(err)
		}
		host := map[string]string{"TERM": "hypercube-term"}
		for _, name := range names {
			host[name] = "it's " + name + "; a 'secret' #1"
		}
		m.env = func(name string) string { return host[name] }
		cmd, err := m.command(deadline(t), "env")
		if err != nil {
			t.Fatal(err)
		}
		if args := strings.Join(cmd.Args, " "); strings.Contains(args, "secret") {
			t.Errorf("a credential is in h9's arguments: %s", args)
		}
		env := "\n" + output(t, cmd)
		for name, value := range host {
			if !strings.Contains(env, "\n"+name+"="+value+"\n") {
				t.Errorf("the machine has no %s=%s:%s", name, value, env)
			}
		}
		if strings.Contains(env, hostOnly) {
			t.Errorf("the machine has the host's %s:%s", hostOnly, env)
		}
	})
}

// The network a machine reaches is the plan's netallow lines: another
// name doesn't resolve, and another address is refused, not dialed.
func TestPlanNetwork(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		out := guest(t, m, "sh", "-c", `
			wget -T 10 -O /dev/null https://example.com/ 2>&1
			wget -T 10 -O /dev/null http://192.0.2.1/ 2>&1
			true`)
		for _, want := range []string{"bad address 'example.com'", "192.0.2.1): Permission denied"} {
			if !strings.Contains(out, want) {
				t.Errorf("the machine reaches off its plan, or no %q in:\n%s", want, out)
			}
		}
	})
}

// A port is a layer value: with one, the machine can listen, and PORT names
// the port it binds.
func TestPlanPort(t *testing.T) {
	t.Parallel()
	host, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("the host can't listen: %v", err)
	}
	port := host.Addr().(*net.TCPAddr).Port
	if err := host.Close(); err != nil {
		t.Fatal(err)
	}

	m := scratch(t, "port9")
	writeFile(t, filepath.Join(m.top, cubeFile("port9")), `hyper9(run = ["sh"])`, 0o644)
	writeFile(t, filepath.Join(m.dir, projectCubeFile), fmt.Sprintf(`hyper9(port = %d)`, port), 0o644)
	m.projectEvaluated = nil
	out := guest(t, m, "sh", "-c", `nc -l -p "$PORT" >/dev/null 2>&1 &
p=$!
sleep 1
if kill -0 $p 2>/dev/null; then echo listening; kill $p; else echo refused; fi
echo PORT=$PORT`)
	if !strings.Contains(out, "listening") || !strings.Contains(out, fmt.Sprintf("PORT=%d", port)) {
		t.Errorf("the machine with port %d can't listen, or has no PORT:\n%s", port, out)
	}
}

// deny_read hides a project path from the machine.
func TestPlanDenyRead(t *testing.T) {
	t.Parallel()
	m := scratch(t, "deny9")
	writeFile(t, filepath.Join(m.top, cubeFile("deny9")), `hyper9(run = ["sh"])`, 0o644)
	writeFile(t, filepath.Join(m.dir, projectCubeFile), `hyper9(deny_read = ["file.txt"])`, 0o644)
	m.projectEvaluated = nil
	out := guest(t, m, "sh", "-c", `if cat file.txt >/dev/null 2>&1; then echo read; else echo denied; fi`)
	if out != "denied\n" {
		t.Errorf("a denied file was read, or the shell failed:\n%s", out)
	}
}

// listen lets the machine bind a host port without a port value or PORT.
func TestPlanListen(t *testing.T) {
	t.Parallel()
	host, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("the host can't listen: %v", err)
	}
	port := host.Addr().(*net.TCPAddr).Port
	if err := host.Close(); err != nil {
		t.Fatal(err)
	}

	m := scratch(t, "listen9")
	writeFile(t, filepath.Join(m.top, cubeFile("listen9")), `hyper9(run = ["sh"])`, 0o644)
	writeFile(t, filepath.Join(m.dir, projectCubeFile), `hyper9(listen = True)`, 0o644)
	m.projectEvaluated = nil
	out := guest(t, m, "sh", "-c", fmt.Sprintf(`nc -l -p %d >/dev/null 2>&1 &
p=$!
sleep 1
if kill -0 $p 2>/dev/null; then echo listening; kill $p; else echo refused; fi
`, port))
	if !strings.Contains(out, "listening") {
		t.Errorf("the machine with listen can't listen on %d:\n%s", port, out)
	}
}

// A build plan's machine: its writes to the root land in the schematic's
// layer and leave the base as it was, and of the host it reaches
// schematics/, read-only, and the cache, and no more.
func TestBuildPlan(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		if err := m.prepareBuild(deadline(t), nil); err != nil {
			t.Fatal(err)
		}
		decide(t, func(script string) string {
			cmd, err := m.buildCommand(deadline(t), "sh", "-c", script)
			if err != nil {
				t.Fatal(err)
			}
			return output(t, cmd)
		}, []check{
			{true, "cat /etc/" + baseFile},
			{true, "echo built > /etc/new"},
			{true, "rm /etc/" + baseFile},
			{true, "echo built > /root/new"},
			{true, "test $HOME = /tmp"},

			{true, "cat /mnt/term/cwd/" + m.name + cubeExt},
			{false, "echo x >> /mnt/term/cwd/" + m.name + cubeExt},
			{false, "echo x > /mnt/term/cwd/new"},
			{false, "cat /mnt/term" + m.dir + "/file.txt"},
			{false, "ls /mnt/term" + m.dir + "/.git"},
			{false, "ls /mnt/term" + m.vm(homeDir)},
			{false, "ls /mnt/term" + m.data},

			{true, "mkdir " + cacheMount + "/kept && echo kept > " + cacheMount + "/kept/new"},
			// cubetool, which says how it is used.
			{true, tool.Name + " 2>&1 | grep -q usage"},

			{false, "wget -T 10 -O /dev/null https://example.com/"},
		})
		layer := m.shared(m.name, layerDir, "etc")
		for file, want := range map[string]string{
			filepath.Join(layer, "new"):                      "built\n",
			m.shared(m.name, layerDir, "root", "new"):        "built\n",
			filepath.Join(dataDir, m.name, homeDir, "new"):   "",
			m.shared(baseDir, "etc", baseFile):               "from the base\n",
			m.shared(baseDir, "etc", "new"):                  "",
			filepath.Join(schematicsDir, "new"):              "",
			filepath.Join(m.cache(), "kept", "new"):          "kept\n",
			m.shared(m.name, layerDir, "srv", "kept", "new"): "",
		} {
			if got := hostFile(t, m, file); got != want {
				t.Errorf("on the host, %s holds %q, not %q", file, got, want)
			}
		}
		if _, err := os.Stat(filepath.Join(layer, ".wh."+baseFile)); err != nil {
			t.Errorf("the layer has no mark for the file the build removed: %v", err)
		}
	})
}

// print prints each plan as h9 compiles it, the machine's with what hypercube
// hides from it, and with layers as h9 gets it: each line under the file
// it is from. It never prints a credential.
func TestPrint(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		names, err := m.credentials()
		if err != nil {
			t.Fatal(err)
		}
		// A route's credentials too, which the gateway keeps.
		if c, err := m.cube(); err != nil {
			t.Fatal(err)
		} else if c != nil {
			for _, r := range c.routes {
				names = append(names, r.credentials()...)
			}
		}
		m.env = func(name string) string {
			if slices.Contains(names, name) {
				return "a-secret"
			}
			return ""
		}
		harness := cubeFile(m.name)
		// Only a schematic that names a host has a netallow line of its
		// own to print. A project may still add the machine's network.
		hasNet := false
		if p, err := m.plan(false); err != nil {
			t.Fatal(err)
		} else {
			for _, l := range p.Lines() {
				if l.From == harness && len(l.Words) > 0 && l.Words[0] == "netallow" {
					hasNet = true
					break
				}
			}
		}
		layersWants := []string{
			"# " + added + "\ndir ",
			"\ndir " + plans.Quote(m.kept(projectDir)+":#L:ro") + "\n",
			"\n# " + modulesDir + "/go.star\nnetallow tcp!golang.org!443\n",
			"\nenv GOTOOLCHAIN=local\n",
			// Printed, the gateway is not yet: its port and token are a run's.
			"\n# " + added + ", MANIFOLD\nnetallow tcp!127.0.0.1!0\n",
			"\n# " + modulesDir + "/go.star, route goproxy\nenv GOPROXY=http://127.0.0.1:0/TOKEN/goproxy\n",
			"\n# " + modulesDir + "/go.star, route gosumdb\nenv 'GOSUMDB=sum.golang.org http://127.0.0.1:0/TOKEN/gosumdb'\n",
			"\n# " + added + ", git config\nenv 'GIT_AUTHOR_NAME=A Tester'\nenv 'GIT_COMMITTER_NAME=A Tester'\nenv GIT_AUTHOR_EMAIL=tester@example.com\n",
			"\ndeny read ./" + dataDir + "/" + neighbor + "\n",
		}
		if hasNet {
			layersWants = append(layersWants, "\n# "+harness+"\nnetallow ")
		}
		for show, wants := range map[printed][]string{
			{}:                                 {"deny read " + filepath.Join(m.dir, dataDir, neighbor) + "\n", "\nrun "},
			{harnessBuild: true}:               {"\nrun "},
			{projectBuild: true}:               {"\nrun ", filepath.Join(m.dir, dataDir, m.name, projectDir)},
			{layers: true}:                     layersWants,
			{layers: true, harnessBuild: true}: {"# " + added + "\ndir ", "\n# " + harness + "\n"},
			{layers: true, projectBuild: true}: {
				"# " + added + "\ndir ",
				"\ndir " + plans.Quote(m.kept(projectDir)+":#L:up") + "\n",
				"\n# " + modulesDir + "/go.star\nnetallow tcp!dl.google.com!443\n",
				"\n# " + projectCubeFile + "\nrun ",
			},
		} {
			var out bytes.Buffer
			m.stdout, m.stderr = &out, &out
			if err := m.print(deadline(t), show); err != nil {
				t.Fatalf("print %+v: %v\n%s", show, err, &out)
			}
			for _, want := range wants {
				if !strings.Contains(out.String(), want) {
					t.Errorf("print %+v: no %q in:\n%s", show, want, &out)
				}
			}
			if strings.Contains(out.String(), "a-secret") {
				t.Errorf("print %+v prints a credential:\n%s", show, &out)
			}
		}
	})
}

// Plans mean to h9 what they mean once package plans has read and written
// them: h9 compiles both to the same machine. These are claude's as they
// were by hand, before its Starlark file.
func TestPlansRead(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		// The build's working directory then, which h9 looks for, and the
		// roots and the home where they were then, in hypercube's
		// directory's .vm/.
		if err := os.MkdirAll(filepath.Join(m.top, schematicsDir, "claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		for then, now := range map[string]string{
			filepath.Join(".vm", baseDir):            m.shared(baseDir),
			filepath.Join(".vm", "claude", layerDir): m.shared("claude", layerDir),
			filepath.Join(".vm", "claude", homeDir):  m.vm(homeDir),
		} {
			if err := os.MkdirAll(now, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(filepath.Join(m.top, then)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(now, filepath.Join(m.top, then)); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{planFile, buildPlanFile} {
			file, err := filepath.Abs(filepath.Join("testdata", "claude", name))
			if err != nil {
				t.Fatal(err)
			}
			p, err := readPlan(file, name)
			if err != nil {
				t.Fatal(err)
			}
			text, err := p.ToPlan()
			if err != nil {
				t.Fatal(err)
			}
			written := filepath.Join(t.TempDir(), name)
			writeFile(t, written, text, 0o644)
			compiled := func(file string) string {
				return output(t, m.h9Command(deadline(t), m.top, "--plan", file, "--print"))
			}
			if got, want := compiled(written), compiled(file); got != want {
				t.Errorf("h9 compiles %s, read and written, to:\n%s\nand the file itself to:\n%s", name, got, want)
			}
		}
	})
}

// project returns m as the machine of a project apart from hypercube's
// directory: a directory with a file to work on, and the files given.
func project(t *testing.T, m *machine, files map[string]string) *machine {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "work.txt"), "a file of the project\n", 0o644)
	for file, data := range files {
		writeFile(t, filepath.Join(dir, file), data, 0o644)
	}
	// Its own lines, not the scratch repository's, which m has read.
	in := *m
	in.dir, in.projectEvaluated = dir, nil
	return &in
}

// A project apart from hypercube's directory, with plans of its own. Its
// machine works on it, and of hypercube's directory has the roots alone. The
// project's AGENTS.plan adds its lines to the schematic's, its build.plan
// builds a layer over the schematic's, and what the machine keeps is in
// the project.
func TestProject(t *testing.T) {
	each(t, func(t *testing.T, top *machine) {
		const plan = "# What this project adds.\nenv PROJECT=made\nallow read ./locked\n"
		m := project(t, top, map[string]string{
			planFile:      plan,
			buildPlanFile: "run /bin/sh -c 'echo built by the project > /etc/" + bothFile + " && rm /etc/" + baseFile + " && cat /mnt/term/cwd/work.txt > /etc/" + projectFile + "'\n",
			"locked/file": "read-only\n",
			".git/HEAD":   "ref: refs/heads/main\n",
			".git/config": gitConfig,
		})
		if err := m.ready(); err == nil || !strings.Contains(err.Error(), "isn't built") {
			t.Fatalf("with no layer built for the project, ready: %v", err)
		}
		var said bytes.Buffer
		m.stdout, m.stderr = &said, &said
		if err := m.buildProject(deadline(t), false); err != nil {
			t.Fatalf("the project's build: %v\n%s", err, &said)
		}
		if err := m.ready(); err != nil {
			t.Fatal(err)
		}
		vm := path.Join(dataDir, m.name)
		decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, []check{
			// The project to work on, and nothing of hypercube's directory.
			{true, "test $PWD = /mnt/term/cwd"},
			{true, "cat work.txt"},
			{true, "echo made > made-in-machine"},
			{false, "ls " + schematicsDir},
			{false, "cat /mnt/term" + m.top + "/file.txt"},
			{false, "ls /mnt/term" + m.data},

			// The root: the base, the schematic's layer, and over them
			// what the project's build.plan made.
			{true, "cat /etc/" + harnessFile},
			{true, "grep -q 'built by the project' /etc/" + bothFile},
			{true, "grep -q 'a file of the project' /etc/" + projectFile},
			{false, "cat /etc/" + baseFile},

			// The project's lines, on the schematic's.
			{true, "test \"$PROJECT\" = made"},
			{true, "cat locked/file"},
			{false, "echo x > locked/new"},

			// Its plans, the machine's to change for the next machine with
			// --edit alone, and what git on the host runs or obeys:
			// read-only where there is one, and not to be made where there
			// is none.
			{true, "cat " + planFile + " " + buildPlanFile},
			{false, "echo '# changed' >> " + planFile},
			{false, "echo '# changed' >> " + buildPlanFile},
			{false, "echo x > " + projectCubeFile},
			{true, "echo 'ref: refs/heads/other' > .git/HEAD"},
			{false, "echo x >> .git/config"},
			{false, "mkdir .git/hooks"},
			{false, "echo x > .git/hooks/pre-commit"},

			// What the machine keeps, in the project: its home, the
			// machine's to read and write, and the project's layer and its
			// stamp, to read.
			{false, "echo x > " + vm + "/" + projectDir + "/new"},
			{true, "cat " + vm + "/" + projectStamp},
			{false, "echo x > " + vm + "/" + projectStamp},
			{true, "echo kept > $HOME/note"},
		})
		m.edit = true
		decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, []check{
			{true, "echo '# changed' >> " + planFile},
			{false, "echo x > " + vm + "/" + projectDir + "/new"},
		})
		for file, want := range map[string]string{
			filepath.Join(m.dir, "made-in-machine"):                            "made\n",
			filepath.Join(m.dir, planFile):                                     plan + "# changed\n",
			filepath.Join(m.dir, dataDir, m.name, projectDir, "new"):           "",
			filepath.Join(m.dir, dataDir, ".gitignore"):                        "*\n",
			filepath.Join(m.dir, dataDir, m.name, homeDir, "note"):             "kept\n",
			filepath.Join(m.dir, dataDir, m.name, projectDir, "etc", bothFile): "built by the project\n",
			filepath.Join(m.dir, dataDir, baseDir, "etc", baseFile):            "",
			filepath.Join(m.top, dataDir, m.name, homeDir, "note"):             "",
			m.shared(m.name, layerDir, "etc", bothFile):                        "from the harness\n",
			filepath.Join(m.top, dataDir, m.name, projectDir, "etc", bothFile): "from the project\n",
			m.shared(baseDir, "etc", baseFile):                                 "from the base\n",
			filepath.Join(m.top, "made-in-machine"):                            "",
		} {
			data, err := os.ReadFile(file)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if string(data) != want {
				t.Errorf("on the host, %s holds %q, not %q", file, data, want)
			}
		}
		if _, err := os.Stat(filepath.Join(m.dir, dataDir, m.name, projectDir, "etc", ".wh."+baseFile)); err != nil {
			t.Errorf("the project's layer has no mark for the file its build removed: %v", err)
		}

		// A layer is built from a build.plan, on a build of the
		// schematic's layer: after another of either, it is to be built
		// again.
		writeFile(t, filepath.Join(m.dir, buildPlanFile), "run /bin/sh -c 'echo built again > /etc/"+bothFile+"'\n", 0o644)
		if err := m.ready(); err == nil || !strings.Contains(err.Error(), "older") {
			t.Errorf("after a change to the build.plan, ready: %v", err)
		}
		if err := m.buildProject(deadline(t), false); err != nil {
			t.Fatalf("the project's build, again: %v\n%s", err, &said)
		}
		if got := guest(t, m, "cat", "/etc/"+bothFile, "/etc/"+baseFile); got != "built again\nfrom the base\n" {
			t.Errorf("after the build.plan changed and was built, the root's files hold %q", got)
		}
		writeFile(t, m.shared(m.name, stampFile), "2026-06-01T00:00:00Z\n", 0o644)
		if err := m.ready(); err == nil || !strings.Contains(err.Error(), "older") {
			t.Errorf("after another build of the schematic's layer, ready: %v", err)
		}
	})
}

// A project apart from hypercube's directory, whose lines are a Starlark
// file: its build steps run in the project, each a shell of its own, and
// build its layer over the schematic's; what else it says goes on the
// schematic's machine; and the file is read-only there, with what its
// readonly names, which --edit leaves read-only.
func TestProjectCubeBuild(t *testing.T) {
	each(t, func(t *testing.T, top *machine) {
		const src = `hyper9(
    env = {"PROJECT": "made"},
    plan = "allow read ./locked\n",
    readonly = ["frozen", "absent"],
    build = [
        sh("cat work.txt > /etc/` + projectFile + `"),
        sh("sh ./setup.sh"),
    ],
)
`
		m := project(t, top, map[string]string{
			projectCubeFile: src,
			"setup.sh":      "echo built by the project > /etc/" + bothFile + "\n",
			"locked/file":   "read-only\n",
			"frozen/file":   "read-only\n",
		})
		if err := m.ready(); err == nil || !strings.Contains(err.Error(), "isn't built") {
			t.Fatalf("with no layer built for the project, ready: %v", err)
		}
		var said bytes.Buffer
		m.stdout, m.stderr = &said, &said
		if err := m.buildProject(deadline(t), false); err != nil {
			t.Fatalf("the project's build: %v\n%s", err, &said)
		}
		if err := m.ready(); err != nil {
			t.Fatal(err)
		}
		decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, []check{
			{true, "grep -q 'a file of the project' /etc/" + projectFile},
			{true, "grep -q 'built by the project' /etc/" + bothFile},
			{true, "cat /etc/" + harnessFile},
			{true, "test \"$PROJECT\" = made"},
			{true, "cat locked/file"},
			{false, "echo x > locked/new"},
			{true, "cat " + projectCubeFile},
			{false, "echo '# changed' >> " + projectCubeFile},
			{true, "cat frozen/file"},
			{false, "echo x > frozen/new"},
			{false, "rm frozen/file"},
			{false, "mkdir absent"},
		})
		m.edit = true
		decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, []check{
			{true, "echo '# changed' >> " + projectCubeFile},
			{false, "echo x > frozen/new"},
			{false, "mkdir absent"},
		})
		m.edit = false
		if got := hostFile(t, m, projectCubeFile); got != src+"# changed\n" {
			t.Errorf("on the host, %s holds %q", projectCubeFile, got)
		}

		// A step that fails ends the build, and leaves no layer to run on.
		writeFile(t, filepath.Join(m.dir, projectCubeFile), `hyper9(build = [sh("false"), sh("echo x > /etc/`+bothFile+`")])`, 0o644)
		m.projectEvaluated = nil
		if err := m.buildProject(deadline(t), false); err == nil {
			t.Errorf("a build with a step that fails ends well:\n%s", &said)
		}
		if err := m.ready(); err == nil {
			t.Error("after a build that failed, the machine is ready")
		}
	})
}

// A bare directory is a project too: its machine is the schematic's, on
// that directory. The machine makes there no repository, which would be
// the host's git's to obey, and can make the project's file of lines.
func TestBareProject(t *testing.T) {
	each(t, func(t *testing.T, top *machine) {
		m := project(t, top, nil)
		if err := m.ready(); err != nil {
			t.Fatal(err)
		}
		if err := m.prepare(); err != nil {
			t.Fatal(err)
		}
		decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, []check{
			{true, "cat work.txt"},
			{true, "echo made > made-in-machine && mkdir sub && echo x > sub/file"},
			{true, "grep -q harness /etc/" + bothFile},
			{false, "cat /etc/" + projectFile},
			{true, "echo kept > $HOME/note"},

			{false, "mkdir .git"},
			{false, "echo x > .git"},
			{true, "echo x > " + dataDir + "/new"},
			// A file of the project's lines the machine makes is the next
			// machine's, with --edit alone.
			{false, "echo 'hyper9(env = {\"MADE\": \"here\"})' > " + projectCubeFile},
			{false, "echo x > " + planFile},
		})
		m.edit = true
		decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, []check{
			{true, "echo 'hyper9(env = {\"MADE\": \"here\"})' > " + projectCubeFile},
		})
		entries, err := os.ReadDir(m.dir)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		if want := []string{dataDir, projectCubeFile, "made-in-machine", "sub", "work.txt"}; !slices.Equal(names, want) {
			t.Errorf("after its machine, the project holds %q, not %q", names, want)
		}
		for file, want := range map[string]string{
			filepath.Join(dataDir, ".gitignore"):            "*\n",
			filepath.Join(dataDir, m.name, homeDir, "note"): "kept\n",
			filepath.Join(dataDir, "new"):                   "x\n",
		} {
			if got := hostFile(t, m, file); got != want {
				t.Errorf("on the host, the project's %s holds %q, not %q", file, got, want)
			}
		}
	})
}

// claudeAPI is the host claude's plan is for.
const claudeAPI = "api.anthropic.com"

// claude's plan runs the claude of its layer, in the repository, with
// /home/cube as its home, and reaches Claude's API.
func TestClaude(t *testing.T) {
	t.Parallel()
	m := scratch(t, "claude")
	writeFile(t, filepath.Join(m.shared(m.name, layerDir), "usr", "bin", "claude"),
		"#!/bin/sh\necho \"claude in $PWD, home $HOME, updates off $DISABLE_AUTOUPDATER\"\n", 0o755)
	if got, want := guest(t, m), "claude in /mnt/term/cwd, home /home/cube, updates off 1\n"; got != want {
		t.Errorf("the plan's run line printed %q, not %q", got, want)
	}
	sh := func(script string) string { return guest(t, m, "sh", "-c", script) }

	// Claude Code looks a name up for the address families the machine
	// has, and musl finds those by connecting a UDP socket to port 65535
	// of each loopback. Refused, the lookup fails before any query. The
	// plan allows that connect and no other to the loopback.
	decide(t, sh, []check{
		{true, "nc -u -w 1 127.0.0.1 65535 </dev/null"},
		{true, "nc -u -w 1 ::1 65535 </dev/null"},
		{false, "nc -u -w 1 127.0.0.1 65534 </dev/null"},
		{false, "nc -u -w 1 ::1 65534 </dev/null"},
		{false, "nc -z -w 1 127.0.0.1 65535"},
	})

	if _, err := net.LookupHost(claudeAPI); err != nil {
		t.Skipf("the host doesn't resolve %s: %v", claudeAPI, err)
	}
	decide(t, sh, []check{
		{true, "nc -z -w 10 " + claudeAPI + " 443"},
		{false, "nc -z -w 10 " + claudeAPI + " 80"},
	})
}

// A machine starts at the project under /home/cube, mounts the subprojects
// there too, and leaves a host path outside the home at its own path
// read-only.
func TestHostPaths(t *testing.T) {
	t.Parallel()
	m := scratch(t, "claude")
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	outside, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, sub, work := filepath.Join(home, "proj"), filepath.Join(home, "sub"), filepath.Join(home, "work")
	writeFile(t, filepath.Join(project, projectCubeFile), fmt.Sprintf(`hyper9(
    mounts = [
        mount("~/sub"),
        mount("~/work", write = True),
        mount(%q, write = True),
    ],
)
`, outside), 0o644)
	for _, dir := range []string{sub, work, outside} {
		writeFile(t, filepath.Join(dir, "file.txt"), filepath.Base(dir)+"\n", 0o644)
	}
	writeFile(t, filepath.Join(m.shared(m.name, layerDir), "usr", "bin", "claude"),
		"#!/bin/sh\necho \"$PWD\"\necho \"$HOME\"\n", 0o755)
	m.dir, m.hostHome, m.projectEvaluated = project, home, nil
	if err := m.prepare(); err != nil {
		t.Fatal(err)
	}
	if got, want := guest(t, m), "/home/cube/proj\n/home/cube\n"; got != want {
		t.Errorf("the plan's run line printed %q, not %q", got, want)
	}
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	sh := func(script string) string { return guest(t, m, "sh", "-c", script) }
	if got, want := sh(`test "$PWD" = /home/cube/proj && test "$HOME" = /home/cube && test -f /home/cube/proj/HYPER9.star && test -f /home/cube/sub/file.txt && test -f /home/cube/work/file.txt && test -f `+quote(outside)+`/file.txt && test ! -e `+quote(home)+` && test ! -e `+quote(project)+` && echo ok`), "ok\n"; got != want {
		t.Errorf("the machine's paths printed %q, not %q", got, want)
	}
	if got, want := sh("echo made > made.txt && cat made.txt"), "made\n"; got != want {
		t.Errorf("the project was written %q, not %q", got, want)
	}
	if got, want := sh("echo work > /home/cube/work/made.txt && cat /home/cube/work/made.txt"), "work\n"; got != want {
		t.Errorf("the writable mount was written %q, not %q", got, want)
	}
	for _, at := range []string{"/home/cube/sub/new", quote(outside) + "/new"} {
		if got, want := sh("if (echo x > "+at+") 2>/dev/null; then echo wrote; else echo read-only; fi"), "read-only\n"; got != want {
			t.Errorf("a write to %s printed %q, not %q", at, got, want)
		}
	}
	for file, want := range map[string]string{
		filepath.Join(project, "made.txt"): "made\n",
		filepath.Join(work, "made.txt"):    "work\n",
	} {
		if got := hostFile(t, m, file); got != want {
			t.Errorf("%s holds %q, not %q", file, got, want)
		}
	}
	for _, file := range []string{filepath.Join(sub, "new"), filepath.Join(outside, "new")} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Errorf("%s was made: %v", file, err)
		}
	}
}

// The built claude, when there is one: Claude Code itself, in its machine
// on the layer the build made, gets an answer from Claude's API. Its key
// here is none, so the answer is a refusal, and that is enough: Claude Code
// sent its request to MANIFOLD, which sent it on with the host's key, and
// the machine never had the key.
func TestClaudeBuilt(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat(userShared("claude", stampFile)); err != nil {
		t.Skip("claude isn't built: bin/cube claude assemble")
	}
	if _, err := net.LookupHost(claudeAPI); err != nil {
		t.Skipf("the host doesn't resolve %s: %v", claudeAPI, err)
	}
	layer, err := filepath.Abs(userShared("claude", layerDir))
	if err != nil {
		t.Fatal(err)
	}
	m := scratch(t, "claude")
	if err := os.RemoveAll(m.shared(m.name, layerDir)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(layer, m.shared(m.name, layerDir)); err != nil {
		t.Fatal(err)
	}
	m.env = func(name string) string {
		if name == "ANTHROPIC_API_KEY" {
			return "sk-ant-not-a-key"
		}
		return ""
	}
	var mu sync.Mutex
	sent := map[string]bool{}
	m.upstream = roundTrip(func(r *http.Request) (*http.Response, error) {
		mu.Lock()
		sent[r.Method+" "+r.URL.Scheme+"://"+r.URL.Host+r.URL.Path+" "+r.Header.Get("X-Api-Key")] = true
		mu.Unlock()
		return http.DefaultTransport.RoundTrip(r)
	})
	// Claude Code tries again for minutes when it can't connect.
	out := guest(t, m, "sh", "-c", "timeout 60 claude -p hi 2>&1; echo; echo key in the machine: $(env | grep -c sk-ant-not-a-key); echo its own: $ANTHROPIC_API_KEY")
	if !strings.Contains(out, "Invalid API key") {
		t.Errorf("Claude Code got no answer from %s about its key:\n%s", claudeAPI, out)
	}
	if !strings.Contains(out, "key in the machine: 0\n") || !strings.Contains(out, "its own: manifold\n") {
		t.Errorf("the machine has the host's key, or no word in its place:\n%s", out)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := "POST https://" + claudeAPI + "/v1/messages sk-ant-not-a-key"; !sent[want] {
		t.Errorf("MANIFOLD sent no %q, of:\n%s", want, strings.Join(slices.Sorted(maps.Keys(sent)), "\n"))
	}
}

// A machine reaches a route's host through MANIFOLD and by no other way:
// at the route's URL, with the credential the gateway adds, which the
// machine doesn't hold. Not with another token, not a route whose
// credential the host lacks, and not the host's own port of the loopback.
func TestPlanRoutes(t *testing.T) {
	t.Parallel()
	// First, since it skips where there is no h9: in a machine, which
	// can't listen, as the host below does.
	m := scratch(t, "routed9")
	var mu sync.Mutex
	var got []string
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("X-Key"))
		mu.Unlock()
		io.WriteString(w, "from the host\n")
	}))
	t.Cleanup(host.Close)
	_, port, err := net.SplitHostPort(strings.TrimPrefix(host.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}

	writeFile(t, filepath.Join(m.top, cubeFile(m.name)), fmt.Sprintf(`hyper9(
    run = ["sh"],
    routes = [
        route("up", %q, env = {"UP_URL": "{url}"}, headers = {"x-key": credential("UP_KEY", prefix = "Bearer ")}),
        route("absent", %q, env = {"ABSENT_URL": "{url}"}, headers = {"x-key": credential("NO_KEY")}),
    ],
)`, host.URL+"/base", host.URL), 0o644)
	m.env = func(name string) string {
		if name == "UP_KEY" {
			return "the-secret"
		}
		return ""
	}
	m.upstream = host.Client().Transport
	decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, []check{
		{true, `test "$(wget -T 10 -qO- "$UP_URL/hello?x=1")" = "from the host"`},
		{true, `test -z "$ABSENT_URL"`},
		{false, `env | grep the-secret`},
		// The gateway's port with another token, and a route that isn't.
		{false, `wget -T 10 -qO- "${UP_URL%/*/*}/TOKEN/up/hello"`},
		{false, `wget -T 10 -qO- "${UP_URL%/*}/absent/hello"`},
		// The host's own port, and the rest of the loopback.
		{false, "nc -z -w 2 127.0.0.1 " + port},
		{false, "nc -z -w 2 127.0.0.1 22"},
		{false, "wget -T 10 -O /dev/null https://example.com/"},
	})
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"GET /base/hello?x=1 Bearer the-secret"}; !slices.Equal(got, want) {
		t.Errorf("the host got %q, not %q", got, want)
	}
}

// This repository's own layer, when it is built: in the schematic's
// machine, on the layers the builds made, Go is the version go.mod names.
func TestBuilt(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		wd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		real := &machine{top: wd, data: filepath.Dir(userShared()), dir: wd, name: m.name}
		if err := real.ready(); err != nil {
			t.Skip(err)
		}
		for scratch, built := range map[string]string{
			m.shared(m.name, layerDir): real.shared(m.name, layerDir),
			m.vm(projectDir):           real.vm(projectDir),
		} {
			if err := os.RemoveAll(scratch); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(built, scratch); err != nil {
				t.Fatal(err)
			}
		}
		named := regexp.MustCompile(`(?m)^go (\S+)$`).FindStringSubmatch(repoFile(t, "go.mod"))
		if named == nil {
			t.Fatal("go.mod names no version of Go")
		}
		if got, want := guest(t, m, "go", "version"), "go version go"+named[1]; !strings.HasPrefix(got, want) {
			t.Errorf("in the machine, go version prints %q, not %s", got, want)
		}
		// Go's proxy and checksum database are MANIFOLD's routes to them.
		routes := regexp.MustCompile(`^local\nhttp://127\.0\.0\.1:\d+/[0-9a-f]{32}/goproxy\nsum\.golang\.org http://127\.0\.0\.1:\d+/[0-9a-f]{32}/gosumdb\n$`)
		if got := guest(t, m, "go", "env", "GOTOOLCHAIN", "GOPROXY", "GOSUMDB"); !routes.MatchString(got) {
			t.Errorf("in the machine, Go's toolchain, proxy and checksum database are %q, not the project's plan's", got)
		}
		// With no proxy to ask, this fails on a module the layer lacks.
		for _, file := range []string{"go.mod", "go.sum"} {
			writeFile(t, filepath.Join(m.dir, file), repoFile(t, file), 0o644)
		}
		guest(t, m, "env", "GOPROXY=off", "go", "mod", "download")

		// A module the layer lacks comes through the gateway, from Go's
		// proxy, and is the one Go's checksum database has.
		if _, err := net.LookupHost("proxy.golang.org"); err != nil {
			t.Skipf("the host doesn't resolve proxy.golang.org: %v", err)
		}
		const sum = `"Sum": "h1:gK/Kv2otX8gz+wn7Rmb3vT96ZwuoxnQlY+HlJVj7Qug="`
		if got := guest(t, m, "sh", "-c", "go mod download -json golang.org/x/text@v0.20.0 2>&1; ls /usr/local/gomod/cache/download/sumdb"); !strings.Contains(got, sum) || !strings.Contains(got, "sum.golang.org") {
			t.Errorf("Go fetched no module through MANIFOLD, or didn't check it, with no %s in:\n%s", sum, got)
		}
	})
}

// A build keeps its downloads in the user's cache, which every build
// reaches at cacheMount and no machine to work in reaches: fetch() takes a
// file from it by its hash, and from the web when the cache's file doesn't
// match; a cache() is a directory a step finds made, and what a build
// keeps in one is the next build's, a build of another project too.
func TestBuildCache(t *testing.T) {
	each(t, func(t *testing.T, top *machine) {
		const data = "from the cache\n"
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
		// Alpine's host is the build's, and serves no such file: a step
		// that goes to the web fails.
		const nowhere = "https://dl-cdn.alpinelinux.org/hypercube/none"
		writeFile(t, filepath.Join(top.cache(), "fetch", sum), data, 0o644)
		src := `hyper9(build = [
    fetch("` + nowhere + `", to = "/etc/fetched", sha256 = "` + sum + `"),
    sh("echo kept > " + cache("t") + "/note"),
])
`
		m := project(t, top, map[string]string{projectCubeFile: src})
		var said bytes.Buffer
		m.stdout, m.stderr = &said, &said
		if err := m.buildProject(deadline(t), false); err != nil {
			t.Fatalf("a build with its file in the cache: %v\n%s", err, &said)
		}
		if got := hostFile(t, m, filepath.Join(dataDir, m.name, projectDir, "etc", "fetched")); got != data {
			t.Errorf("the layer's fetched file holds %q", got)
		}
		if got, _ := os.ReadFile(filepath.Join(top.cache(), "t", "note")); string(got) != "kept\n" {
			t.Errorf("the build kept %q in its cache", got)
		}

		// Another project's build reads what the first kept.
		other := project(t, top, map[string]string{projectCubeFile: `hyper9(build = [sh("grep -q kept " + cache("t") + "/note")])`})
		other.stdout, other.stderr = &said, &said
		if err := other.buildProject(deadline(t), false); err != nil {
			t.Errorf("another project's build doesn't read the cache: %v\n%s", err, &said)
		}

		// A file in the cache that doesn't match its hash is not taken.
		writeFile(t, filepath.Join(top.cache(), "fetch", sum), "not the file\n", 0o644)
		if err := m.buildProject(deadline(t), true); err == nil {
			t.Errorf("a build took a file that doesn't match its hash:\n%s", &said)
		}

		// A machine to work in reaches no cache.
		decide(t, func(script string) string { return guest(t, other, "sh", "-c", script) }, []check{
			{false, "ls " + cacheMount + "/t"},
			{false, "ls /mnt/term" + top.cache()},
		})
	})
}

// A secret stays on the host: a machine with a route that swaps one in has
// its token, and the gateway puts the secret, which gopass keeps, in a
// request that holds the token where the route says. The machine's own
// header leaves as it came, and a token of another secret goes to no host.
func TestPlanSecrets(t *testing.T) {
	t.Parallel()
	// First, since it skips where there is no h9: in a machine, which
	// can't listen, as the host below does.
	m := scratch(t, "kept9")
	var mu sync.Mutex
	var got []string
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		io.WriteString(w, "from the host\n")
	}))
	t.Cleanup(host.Close)

	writeFile(t, filepath.Join(m.top, cubeFile(m.name)), fmt.Sprintf(`hyper9(
    run = ["sh"],
    routes = [
        route("up", %q, env = {"UP_URL": "{url}", "UP_TOKEN": "{token}"}, swap = {"authorization": secret("up", prefix = "Bearer ")}),
        route("absent", %q, env = {"ABSENT_URL": "{url}", "ABSENT_TOKEN": "{token}"}, swap = {"authorization": secret("absent")}),
    ],
)`, host.URL+"/base", host.URL), 0o644)
	gopass, store := standIn(t)
	writeFile(t, filepath.Join(store, "manifold/up/tester"), "the-real-secret\nurl: "+host.URL+"\n", 0o600)
	m.gopass = gopass
	m.env = func(name string) string {
		if name == "USER" {
			return "tester"
		}
		return ""
	}
	m.upstream = host.Client().Transport
	const get = `wget -T 10 -qO- --header "Authorization: Bearer `
	decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, []check{
		{true, `test "$UP_TOKEN" = manifold:up:tester`},
		{true, `test "$(` + get + `$UP_TOKEN" "$UP_URL/kept")" = "from the host"`},
		{true, `test "$(` + get + `the-machine-s-own" "$UP_URL/own")" = "from the host"`},
		{true, `test "$(wget -T 10 -qO- "$UP_URL/none")" = "from the host"`},
		{false, get + `manifold:up:boss" "$UP_URL/another"`},
		{false, get + `manifold:absent:tester" "$UP_URL/absent"`},
		{true, `test -z "$ABSENT_URL$ABSENT_TOKEN"`},
		{false, `env | grep the-real-secret`},
	})
	mu.Lock()
	defer mu.Unlock()
	if want := []string{
		"GET /base/kept Bearer the-real-secret",
		"GET /base/own Bearer the-machine-s-own",
		"GET /base/none ",
	}; !slices.Equal(got, want) {
		t.Errorf("the host got %q, not %q", got, want)
	}
	// Each entry listed once, and the one that is there read once.
	if got := ran(t, store); got != "ls ls show" {
		t.Errorf("for one machine, gopass ran %q", got)
	}
}
