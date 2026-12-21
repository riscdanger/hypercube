package main

// What each schematic's plans allow and refuse, checked in real h9
// machines on a scratch copy of this repository. A test here is what says
// what h9 does with a plan's line, so it can be run again on the next h9.
//
// The tests skip without h9, or without a Linux root: $H9_LINUX, an
// unpacked root with a shell, else the built .vm/alpine.

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	// neighbor is a schematic the scratch repository has roots of: what a
	// machine isn't to reach of another's.
	neighbor = "neighbor9"
	// baseFile is a file of the scratch repository's base root, in /etc.
	baseFile = "viber9-base"
	// hostOnly is a variable of the environment h9 itself runs in.
	hostOnly = "VIBER9_HOST_ONLY"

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

// scratch returns a schematic's machine in a scratch repository: this
// one's schematics, a Linux root as the base, an empty layer and home for
// the schematic, a neighbor's home, and the files the plans have rules for.
func scratch(t *testing.T, name string) *machine {
	t.Helper()
	h9, err := h9Binary()
	if err != nil {
		t.Skip(err)
	}
	linux := cmp.Or(os.Getenv("H9_LINUX"), filepath.Join(vmDir, baseDir))
	if _, err := os.Lstat(filepath.Join(linux, "bin", "sh")); err != nil {
		t.Skipf("no Linux root (%v): set $H9_LINUX to an unpacked one, or go run . build %s", err, name)
	}
	// h9 checks a path with its links resolved, and macOS's temporary
	// directory is behind one.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for src, dst := range map[string]string{
		schematicsDir: schematicsDir,
		linux:         filepath.Join(vmDir, baseDir),
	} {
		if err := os.CopyFS(filepath.Join(dir, dst), os.DirFS(src)); err != nil {
			t.Fatal(err)
		}
	}
	m := &machine{h9: h9, dir: dir, name: name, env: func(string) string { return "" }}
	for _, d := range []string{m.vm(layerDir), m.vm(homeDir)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for file, data := range map[string]string{
		"file.txt":                   "a file of the repository\n",
		".env":                       "SECRET=1\n",
		".git/HEAD":                  "ref: refs/heads/main\n",
		".git/config":                gitConfig,
		".git/hooks/pre-push.sample": "#!/bin/sh\n",
		filepath.Join(vmDir, baseDir, "etc", baseFile):   "from the base\n",
		filepath.Join(vmDir, neighbor, homeDir, "token"): "the neighbor's login\n",
	} {
		writeFile(t, filepath.Join(dir, file), data, 0o644)
	}
	return m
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

// hostFile returns a file of the scratch repository, or "" if there is
// none.
func hostFile(t *testing.T, m *machine, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(m.dir, name))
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

// The files a machine reaches: the repository to work with, and in it,
// read-only, what would change a machine or what git on the host runs.
func TestPlanFiles(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		schematic := path.Join(schematicsDir, m.name)
		plan := path.Join(schematic, planFile)
		vm := path.Join(vmDir, m.name)
		decide(t, func(script string) string { return guest(t, m, "sh", "-c", script) }, []check{
			// The files to work with, git's own among them.
			{true, "test $PWD = /mnt/term/cwd"},
			{true, "cat file.txt"},
			{true, "echo made > made-in-machine"},
			{true, "echo 'ref: refs/heads/other' > .git/HEAD"},
			{true, "mkdir -p .git/objects/ab && echo x > .git/objects/ab/cd"},

			// The schematics: read, and never changed.
			{true, "cat " + plan},
			{false, "echo x >> " + plan},
			{false, "rm " + plan},
			{false, "echo evil > new.plan && mv new.plan " + plan},
			{false, "mv " + plan + " moved.plan"},
			{false, "echo x >> " + schematic + "/" + buildPlanFile},
			{false, "echo x > " + schematic + "/new"},
			{false, "mv " + schematic + " moved"},
			{false, "mv " + schematicsDir + " moved"},
			{false, "mkdir " + schematicsDir + "/new9"},

			// The roots built from them.
			{false, "echo x > " + vmDir + "/" + baseDir + "/new"},
			{false, "echo x > " + vm + "/" + layerDir + "/new"},
			{false, "echo x > " + vm + "/" + stampFile},
			{false, "echo x > " + vmDir + "/new"},
			{false, "mv " + vmDir + " moved"},

			// What git on the host runs or obeys.
			{false, "echo x > .git/hooks/pre-commit"},
			{false, "rm -r .git/hooks"},
			{false, "mv .git/hooks .git/moved"},
			{false, "echo x >> .git/config"},
			{false, "echo evil > new.config && mv new.config .git/config"},
			{false, "mv .git moved"},

			// Hidden: .env, and what .vm/ holds of another schematic.
			{false, "cat .env"},
			{false, "ls -a | grep -qx .env"},
			{false, "cat " + vmDir + "/" + neighbor + "/" + homeDir + "/token"},
			{false, "ls " + vmDir + "/" + neighbor},
			{false, "ls " + vmDir + " | grep -qx " + neighbor},

			// The root: the base's files, and writes that end with the
			// machine. The home's are kept.
			{true, "cat /etc/" + baseFile},
			{true, "echo x > /etc/new && cat /etc/new"},
			{true, "rm /etc/" + baseFile},
			{true, "echo x > /tmp/new"},
			{true, "echo kept > $HOME/note"},
			{true, "mkdir $HOME/.config && echo kept > $HOME/.config/settings"},
		})
		for file, want := range map[string]string{
			"made-in-machine":            "made\n",
			".git/HEAD":                  "ref: refs/heads/other\n",
			".git/config":                gitConfig,
			".env":                       "SECRET=1\n",
			".git/hooks/pre-commit":      "",
			".git/hooks/pre-push.sample": "#!/bin/sh\n",
			filepath.Join(vmDir, m.name, homeDir, "note"):                "kept\n",
			filepath.Join(vmDir, m.name, homeDir, ".config", "settings"): "kept\n",
			filepath.Join(vmDir, m.name, layerDir, "root", "note"):       "",
			filepath.Join(vmDir, baseDir, "etc", baseFile):               "from the base\n",
			filepath.Join(vmDir, baseDir, "etc", "new"):                  "",
			filepath.Join(vmDir, m.name, layerDir, "etc", "new"):         "",
			filepath.Join(vmDir, neighbor, homeDir, "token"):             "the neighbor's login\n",
			filepath.Join(schematicsDir, m.name, "new"):                  "",
			filepath.Join(schematicsDir, m.name, planFile):               repoFile(t, filepath.Join(schematicsDir, m.name, planFile)),
			filepath.Join(schematicsDir, m.name, buildPlanFile):          repoFile(t, filepath.Join(schematicsDir, m.name, buildPlanFile)),
		} {
			if got := hostFile(t, m, file); got != want {
				t.Errorf("on the host, %s holds %q, not %q", file, got, want)
			}
		}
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
		host := map[string]string{"TERM": "viber9-term"}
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

// A build plan's machine: its writes to the root land in the schematic's
// layer and leave the base as it was, and of the host it reaches its own
// schematic, read-only, and no more.
func TestBuildPlan(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		decide(t, func(script string) string {
			return output(t, m.buildCommand(deadline(t), "sh", "-c", script))
		}, []check{
			{true, "cat /etc/" + baseFile},
			{true, "echo built > /etc/new"},
			{true, "rm /etc/" + baseFile},
			{true, "echo built > /root/new"},
			{true, "test $HOME = /tmp"},

			{true, "cat /mnt/term/cwd/" + buildPlanFile},
			{false, "echo x >> /mnt/term/cwd/" + buildPlanFile},
			{false, "echo x > /mnt/term/cwd/new"},
			{false, "cat /mnt/term" + m.dir + "/file.txt"},
			{false, "ls /mnt/term" + m.dir + "/.git"},
			{false, "ls /mnt/term" + m.vm(homeDir)},

			{false, "wget -T 10 -O /dev/null https://example.com/"},
		})
		layer := filepath.Join(vmDir, m.name, layerDir, "etc")
		for file, want := range map[string]string{
			filepath.Join(layer, "new"):                           "built\n",
			filepath.Join(vmDir, m.name, layerDir, "root", "new"): "built\n",
			filepath.Join(vmDir, m.name, homeDir, "new"):          "",
			filepath.Join(vmDir, baseDir, "etc", baseFile):        "from the base\n",
			filepath.Join(vmDir, baseDir, "etc", "new"):           "",
			filepath.Join(schematicsDir, m.name, "new"):           "",
		} {
			if got := hostFile(t, m, file); got != want {
				t.Errorf("on the host, %s holds %q, not %q", file, got, want)
			}
		}
		if _, err := os.Stat(filepath.Join(m.dir, layer, ".wh."+baseFile)); err != nil {
			t.Errorf("the layer has no mark for the file the build removed: %v", err)
		}
	})
}

// print prints both plans, AGENTS.plan with what run hides from it.
func TestPrint(t *testing.T) {
	each(t, func(t *testing.T, m *machine) {
		for buildPlan, want := range map[bool]string{
			false: "deny read " + filepath.Join(m.dir, vmDir, neighbor) + "\n",
			true:  "\nrun ",
		} {
			var out bytes.Buffer
			m.stdout, m.stderr = &out, &out
			if err := m.print(deadline(t), buildPlan); err != nil {
				t.Fatalf("print: %v\n%s", err, &out)
			}
			if !strings.Contains(out.String(), want) {
				t.Errorf("print, with build.plan %v: no %q in:\n%s", buildPlan, want, &out)
			}
		}
	})
}

// claudeAPI is the host claude9's plan is for.
const claudeAPI = "api.anthropic.com"

// claude9's plan runs the claude of its layer, in the repository, with
// /root as its home, and reaches Claude's API.
func TestClaude9(t *testing.T) {
	t.Parallel()
	m := scratch(t, "claude9")
	writeFile(t, filepath.Join(m.vm(layerDir), "usr", "bin", "claude"),
		"#!/bin/sh\necho \"claude in $PWD, home $HOME, updates off $DISABLE_AUTOUPDATER\"\n", 0o755)
	if got, want := guest(t, m), "claude in /mnt/term/cwd, home /root, updates off 1\n"; got != want {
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

// The built claude9, when there is one: Claude Code itself, in its machine
// on the layer the build made, gets an answer from Claude's API. Its key
// here is none, so the answer is a refusal, and that is enough: a name
// looked up as Claude Code looks one up, a connection made, and the
// credential passed.
func TestClaude9Built(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat(filepath.Join(vmDir, "claude9", stampFile)); err != nil {
		t.Skip("claude9 isn't built: go run . build claude9")
	}
	if _, err := net.LookupHost(claudeAPI); err != nil {
		t.Skipf("the host doesn't resolve %s: %v", claudeAPI, err)
	}
	layer, err := filepath.Abs(filepath.Join(vmDir, "claude9", layerDir))
	if err != nil {
		t.Fatal(err)
	}
	m := scratch(t, "claude9")
	if err := os.Remove(m.vm(layerDir)); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(layer, m.vm(layerDir)); err != nil {
		t.Fatal(err)
	}
	m.env = func(name string) string {
		if name == "ANTHROPIC_API_KEY" {
			return "sk-ant-not-a-key"
		}
		return ""
	}
	// Claude Code tries again for minutes when it can't connect.
	out := guest(t, m, "sh", "-c", "timeout 60 claude -p hi 2>&1; true")
	if !strings.Contains(out, "Invalid API key") {
		t.Errorf("Claude Code got no answer from %s about its key:\n%s", claudeAPI, out)
	}
}
