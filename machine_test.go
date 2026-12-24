package hypercube

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"autonaut.tools/hypercube/manifold"
	"autonaut.tools/hypercube/plans"
)

// top returns a directory with a schematic named name: its AGENTS.plan
// holding plan and, when credentials isn't empty, its credentials file.
func top(t *testing.T, name, plan, credentials string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, schematicsDir, name, planFile), plan, 0o644)
	if credentials != "" {
		writeFile(t, filepath.Join(dir, schematicsDir, name, credentialsFile), credentials, 0o644)
	}
	return dir
}

func TestCredentials(t *testing.T) {
	m := &machine{name: "x9", top: top(t, "x9", "", "# the names\nONE_KEY  # a comment\n\n two_key THREE3\n")}
	names, err := m.credentials()
	if want := []string{"ONE_KEY", "two_key", "THREE3"}; err != nil || !slices.Equal(names, want) {
		t.Errorf("credentials: %q, %v, not %q", names, err, want)
	}

	for _, bad := range []string{"A=b", "9A", "A-B", "$A"} {
		m := &machine{name: "x9", top: top(t, "x9", "", bad+"\n")}
		if names, err := m.credentials(); err == nil {
			t.Errorf("credentials %q: %q, and no error", bad, names)
		}
	}

	m = &machine{name: "x9", top: top(t, "x9", "", "")}
	if names, err := m.credentials(); err != nil || len(names) != 0 {
		t.Errorf("with no credentials file: %q, %v", names, err)
	}
}

// piped returns the plan a command's h9 reads from its pipe.
func piped(t *testing.T, m *machine, prog ...string) (args []string, plan string) {
	t.Helper()
	cmd, err := m.command(context.Background(), prog...)
	if err != nil {
		t.Fatal(err)
	}
	if len(cmd.ExtraFiles) != 1 {
		t.Fatalf("h9 has %d files more, not the one pipe", len(cmd.ExtraFiles))
	}
	defer cmd.ExtraFiles[0].Close()
	text, err := io.ReadAll(cmd.ExtraFiles[0])
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Dir != m.dir {
		t.Errorf("h9 runs in %s, not the project, %s", cmd.Dir, m.dir)
	}
	return cmd.Args, string(text)
}

// h9's arguments, and the plan it reads, for a schematic with a credential
// the host has set: the credential is a line of the plan, and never an
// argument.
func TestCommand(t *testing.T) {
	dir := top(t, "x9", "memory 1G\nenv TERM=xterm\nrun sh", "X_KEY\nUNSET_KEY\n")
	for _, d := range []string{"x9", "other9"} {
		if err := os.MkdirAll(filepath.Join(dir, dataDir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	host := map[string]string{"X_KEY": "it's a secret", "TERM": "vt100", "HOME": "/home/me"}
	m := &machine{h9: "h9", top: dir, data: filepath.Join(dir, dataDir), dir: dir, name: "x9", env: func(name string) string { return host[name] }}

	// The directory is no repository and has no plans of its own, so the
	// machine makes none there.
	const plan = `# schematics/x9/AGENTS.plan
memory 1G
run sh

# hypercube
deny read ./.git
deny read ./.h9/x9/project
deny read ./.h9/x9/project.built

# hypercube, without --edit
deny read ./HYPER9.star
deny read ./AGENTS.plan
deny read ./build.plan
allow read ./schematics
deny read ./modules

# hypercube
deny read ./.h9/other9
env TERM=vt100
`
	args, text := piped(t, m, "sh", "-c", "true")
	if want := []string{"h9", "--plan", "/dev/fd/3", "--", "sh", "-c", "true"}; !slices.Equal(args, want) {
		t.Errorf("h9's arguments are %q, not %q", args, want)
	}
	if want := plan + "\n# schematics/x9/credentials\nenv 'X_KEY=it''s a secret'\n"; text != want {
		t.Errorf("the plan h9 reads is:\n%s\nnot:\n%s", text, want)
	}

	// With no credential set, and no program.
	delete(host, "X_KEY")
	args, text = piped(t, m)
	if want := []string{"h9", "--plan", "/dev/fd/3"}; !slices.Equal(args, want) {
		t.Errorf("with no program, h9's arguments are %q, not %q", args, want)
	}
	if text != plan {
		t.Errorf("with no credential, the plan h9 reads is:\n%s\nnot:\n%s", text, plan)
	}

	// A plan's line can't hold a newline, so neither can a credential, and
	// the error doesn't hold it either.
	host["X_KEY"] = "sk-secret\nrun sh"
	if cmd, err := m.command(context.Background()); err == nil || strings.Contains(err.Error(), "sk-secret") {
		t.Errorf("a credential with a newline: %v, %v", cmd, err)
	}
}

// A project's machine, a layer of lines at a time: the schematic's plan,
// its shared roots named in hypercube's directory; the project's layer of the
// root; the project's lines, of which a line a plan has one of replaces
// the schematic's; and hypercube's, a guard for each thing that would change
// a machine or that git obeys.
func TestPlan(t *testing.T) {
	const harness = `# The machine.
dir ~/.h9/cube/vm/alpine:#L:ro
dir ~/.h9/cube/vm/x9/layer:#L:ro
tmp '#L:up'
dir ~/.h9/cube/empty:#L/home/cube:ro
dir ./.h9/x9/home:/mnt/home:rw
bind /mnt/home:#L/home/cube:c
cwd . rw
env HOME=/home/cube
memory 4G
env TERM=xterm
env LANG=C.UTF-8
run claude
`
	dir := top(t, "x9", harness, "X_KEY\n")
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := &machine{h9: "h9", top: dir, data: filepath.Join(dir, dataDir), dir: project, name: "x9", env: func(name string) string {
		return map[string]string{"X_KEY": "a-secret", "COLORTERM": "truecolor"}[name]
	}}
	text := func(secrets bool) string {
		t.Helper()
		p, err := m.plan(secrets)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := p.ToPlan()
		if err != nil {
			t.Fatal(err)
		}
		return plan
	}
	roots := "# schematics/x9/AGENTS.plan\n" +
		"dir '" + dir + "/.h9/vm/alpine:#L:ro'\n" +
		"dir '" + dir + "/.h9/vm/x9/layer:#L:ro'\n" +
		"tmp '#L:up'\n" +
		"dir '" + dir + "/.h9/empty:#L/home/cube:ro'\n" +
		"dir ./.h9/x9/home:/mnt/home:rw\n"

	// A bare directory.
	if got, want := text(false), roots+`bind '/mnt/home:#L/home/cube:c'
cwd . rw
env HOME=/home/cube
memory 4G
env TERM=xterm
env LANG=C.UTF-8
run claude

# hypercube
deny read ./.git
deny read ./.h9/x9/project
deny read ./.h9/x9/project.built

# hypercube, without --edit
deny read ./HYPER9.star
deny read ./AGENTS.plan
deny read ./build.plan

# hypercube
env COLORTERM=truecolor
`; got != want {
		t.Errorf("a bare directory's plan is:\n%s\nnot:\n%s", got, want)
	}

	// A repository with plans of its own, and another schematic's home.
	for file, data := range map[string]string{
		planFile:               "memory 8G  # more, for the compiler\nnetallow tcp!proxy.golang.org!443\nenv LANG=en_US.UTF-8\n",
		buildPlanFile:          "netallow tcp!dl.google.com!443\nrun /bin/sh -c 'apk add go'\n",
		".git/hooks/pre-push":  "",
		".h9/other9/home/note": "",
	} {
		writeFile(t, filepath.Join(project, file), data, 0o644)
	}
	if got, want := text(true), roots+`
# hypercube
dir './.h9/x9/project:#L:ro'

# schematics/x9/AGENTS.plan
bind '/mnt/home:#L/home/cube:c'
cwd . rw
env HOME=/home/cube
env TERM=xterm
run claude

# AGENTS.plan
memory 8G
netallow tcp!proxy.golang.org!443
env LANG=en_US.UTF-8

# hypercube
allow read ./.git/hooks
deny read ./.git/config
deny read ./.h9/x9/project
deny read ./.h9/x9/project.built

# hypercube, without --edit
deny read ./HYPER9.star
allow read ./AGENTS.plan
allow read ./build.plan

# hypercube
deny read ./.h9/other9
env COLORTERM=truecolor

# schematics/x9/credentials
env X_KEY=a-secret
`; got != want {
		t.Errorf("a project's plan is:\n%s\nnot:\n%s", got, want)
	}
	if got := text(false); strings.Contains(got, "a-secret") || strings.Contains(got, "credentials") {
		t.Errorf("the plan without its credentials holds one:\n%s", got)
	}

	// The plan of the machine that builds the project's layer.
	p, err := m.projectPlan()
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.ToPlan()
	if want := "# hypercube\n" +
		"dir '" + dir + "/.h9/vm/alpine:#L:ro'\n" +
		"dir '" + dir + "/.h9/vm/x9/layer:#L:ro'\n" +
		"dir '" + dir + "/.h9/vm/tools:#L:ro'\n" +
		`dir './.h9/x9/project:#L:up'
` +
		"dir " + dir + "/.h9/cache:/mnt/cache:rw\n" +
		`bind '/mnt/cache:#L/srv:c'
cwd . ro
deny read ./.env
deny read ./.h9/x9/home
net outbound
netallow tcp!dl-cdn.alpinelinux.org!443
memory 2G
timeout 30m
env HOME=/tmp

# build.plan
netallow tcp!dl.google.com!443
run /bin/sh -c 'apk add go'

# hypercube
deny read ./.h9/other9
`; err != nil || got != want {
		t.Errorf("the plan that builds the project's layer is, %v:\n%s\nnot:\n%s", err, got, want)
	}

	// A worktree's .git is a file that names a repository elsewhere.
	if err := os.RemoveAll(filepath.Join(project, ".git")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(project, ".git"), "gitdir: /elsewhere\n", 0o644)
	if got := text(false); !strings.Contains(got, "\nallow read ./.git\n") || strings.Contains(got, ".git/") {
		t.Errorf("a worktree's plan doesn't keep its .git as it is:\n%s", got)
	}

	// A project with no build.plan has no layer of its own.
	if _, err := m.projectPlan(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(project, buildPlanFile)); err != nil {
		t.Fatal(err)
	}
	if got := text(false); strings.Contains(got, "/"+projectDir+":#L") {
		t.Errorf("with no build.plan, the plan mounts a layer of the project's:\n%s", got)
	}
	if p, err := m.projectPlan(); err == nil {
		t.Errorf("with no build.plan, the plan that builds the project's layer is %v", p.Lines())
	}
}

// A project outside the host's home stays at its own path, read-only, and
// starts there.
func TestHostPathsOutsideHome(t *testing.T) {
	top := t.TempDir()
	writeFile(t, filepath.Join(top, schematicsDir, "x9.star"), `hyper9(run = ["sh"])`, 0o644)
	home, project := t.TempDir(), t.TempDir()
	m := &machine{h9: "h9", top: top, data: t.TempDir(), dir: project, hostHome: home, name: "x9", env: func(string) string { return "" }}
	p, err := m.plan(false)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := p.ToPlan()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"dir " + project + ":/mnt/hcube0:ro\n",
		"bind '/mnt/hcube0:#L" + project + "'\n",
		"cwd . ro\n",
		"run /bin/sh -c 'cd \"$1\" && shift && exec \"$@\"' sh " + project + " sh\n",
	} {
		if !strings.Contains(plan, want) {
			t.Errorf("the plan lacks %q:\n%s", want, plan)
		}
	}
}

// The port is a layer value: the call's own, and the project's, are the
// last to name one, and the machine listens with PORT set.
func TestPort(t *testing.T) {
	top := t.TempDir()
	writeFile(t, filepath.Join(top, schematicsDir, "x9.star"), `hyper9(
    run = ["sh"],
    layers = [layer(port = 8000)],
    port = 8080,
    credentials = ["PORT"],
)`, 0o644)
	project := t.TempDir()
	m := &machine{h9: "h9", top: top, data: t.TempDir(), dir: project, hostHome: t.TempDir(), name: "x9",
		env: func(name string) string {
			if name == "PORT" {
				return "9999"
			}
			return ""
		}}
	text := func(secrets bool) string {
		t.Helper()
		p, err := m.plan(secrets)
		if err != nil {
			t.Fatal(err)
		}
		got, err := p.ToPlan()
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, secrets := range []bool{false, true} {
		got := text(secrets)
		for _, want := range []string{
			"# hypercube, port\n",
			"\nnet enable\n",
			"\nenv PORT=8080\n",
			"\nnetallow udp!127.0.0.1!65535\n",
			"\nnetallow udp!::1!65535\n",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("with secrets %v, the plan has no %q:\n%s", secrets, want, got)
			}
		}
		for _, bad := range []string{"PORT=8000", "PORT=9999", "\nnet outbound\n", "\nnet disable\n"} {
			if strings.Contains(got, bad) {
				t.Errorf("with secrets %v, the plan has %q:\n%s", secrets, bad, got)
			}
		}
	}

	writeFile(t, filepath.Join(project, projectCubeFile), `hyper9(port = 9000)`, 0o644)
	m.projectEvaluated = nil
	if got := text(false); !strings.Contains(got, "\nenv PORT=9000\n") || strings.Contains(got, "PORT=8080") {
		t.Errorf("the project's port does not replace the schematic's:\n%s", got)
	}
	m.listenPort = 7000
	if got := text(false); !strings.Contains(got, "\nenv PORT=7000\n") || !strings.Contains(got, "\n# hypercube, net-listen\n") || strings.Contains(got, "PORT=9000") {
		t.Errorf("--net-listen does not replace the cube's port:\n%s", got)
	}
}

// A schematic in $HYPERCUBE_SCHEMATICS is read and built there.
func TestExtraSchematic(t *testing.T) {
	top := top(t, "x9", "run sh\n", "")
	extra := filepath.Join(t.TempDir(), schematicsDir)
	writeFile(t, filepath.Join(extra, "y9.star"), `hyper9(run = ["sh"])`, 0o644)
	t.Setenv(schematicsEnv, extra)
	if err := checkSchematic(top, "y9"); err != nil {
		t.Fatal(err)
	}
	dir, err := findSchematic(top, "y9")
	if err != nil || dir != extra {
		t.Fatalf("findSchematic = %q, %v, want %q", dir, err, extra)
	}

	writeFile(t, filepath.Join(top, schematicsDir, "y9.star"), `hyper9(run = ["sh"])`, 0o644)
	if _, err := findSchematic(top, "y9"); err == nil || !strings.Contains(err.Error(), "both") {
		t.Errorf("a schematic in both places: %v", err)
	}
	if err := os.Remove(filepath.Join(top, schematicsDir, "y9.star")); err != nil {
		t.Fatal(err)
	}

	project := t.TempDir()
	m := &machine{h9: "h9", top: top, schematics: extra, data: t.TempDir(), dir: project, hostHome: t.TempDir(), name: "y9",
		env: func(string) string { return "" }}
	c, err := m.cube()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := m.file("note"), filepath.Join(extra, "y9", "note"); got != want {
		t.Errorf("the schematic's file is %s, not %s", got, want)
	}
	build, err := c.build.ToPlan()
	if err != nil {
		t.Fatal(err)
	}
	if want := "\ncwd " + plans.Quote(extra) + " ro\n"; !strings.Contains(build, want) {
		t.Errorf("the build does not run in %s:\n%s", extra, build)
	}

	h9 := filepath.Join(t.TempDir(), "h9")
	writeFile(t, h9, "", 0o755)
	t.Setenv("H9", h9)
	t.Setenv("HYPERCUBE", top)
	t.Setenv("HOME", t.TempDir())
	t.Chdir(project)
	h, err := hostMachine("y9")
	if err != nil {
		t.Fatal(err)
	}
	if h.top != top || h.schematics != extra {
		t.Errorf("hostMachine has top %s and schematics %s, want %s and %s", h.top, h.schematics, top, extra)
	}
}

// prepare moves a project home to the plain schematic name.
func TestFormerHomes(t *testing.T) {
	for _, c := range []struct {
		name string
		old  string
	}{
		{"claude", "claude9"},
		{"dsh", "ds9"},
		{"pi", "pi9"},
	} {
		for _, src := range []struct {
			label string
			home  string
		}{
			{"old root, current name", filepath.Join(formerDataDir, c.name, homeDir)},
			{"old root, former name", filepath.Join(formerDataDir, c.old, homeDir)},
			{"new root, former name", filepath.Join(dataDir, c.old, homeDir)},
		} {
			t.Run(c.name+"/"+src.label, func(t *testing.T) {
				project := t.TempDir()
				oldHome := filepath.Join(project, src.home)
				newHome := filepath.Join(project, dataDir, c.name, homeDir)
				writeFile(t, filepath.Join(oldHome, "note"), "kept\n", 0o644)
				m := &machine{dir: project, data: t.TempDir(), name: c.name}
				if err := m.prepare(); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(oldHome); !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("the old home is still there: %v", err)
				}
				if got, err := os.ReadFile(filepath.Join(newHome, "note")); err != nil || string(got) != "kept\n" {
					t.Errorf("the new home holds %q, %v", got, err)
				}
			})
		}
	}
}

// A project's former data directory is hidden from its machines.
func TestFormerDataHidden(t *testing.T) {
	dir := top(t, "x9", "run sh\n", "")
	project := t.TempDir()
	writeFile(t, filepath.Join(project, formerDataDir, "x9", "home", "note"), "", 0o644)
	m := &machine{h9: "h9", top: dir, data: filepath.Join(dir, dataDir), dir: project, name: "x9", env: func(string) string { return "" }}
	p, err := m.plan(false)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := p.ToPlan()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "deny read ./.hypercube\n") {
		t.Errorf("the plan does not hide the former data directory:\n%s", plan)
	}
}

// The program on its arguments, with a stand-in for h9: the project is the
// working directory, hypercube's directory is $HYPERCUBE, and under a
// schematic's name the program runs that schematic's machine. What follows
// `run` is the machine's, a flag the program has too among it.
func TestCli(t *testing.T) {
	dir := top(t, "x9", "dir ~/.h9/cube/vm/alpine:#L:ro\nrun sh\n", "")
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(home, "project")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(dir, "record")
	h9 := filepath.Join(dir, "h9")
	writeFile(t, h9, "#!/bin/sh\n{ echo \"in $(pwd -P)\"; echo \"arguments: $*\"; cat <&3; } > \"$RECORD\"\n", 0o755)
	t.Setenv("H9", h9)
	t.Setenv("HYPERCUBE", dir)
	t.Setenv("HOME", home)
	t.Setenv("RECORD", record)
	t.Setenv("TERM", "vt100")
	t.Setenv("COLORTERM", "")
	t.Chdir(project)

	cli := func(self string, args []string) error { return Command(self, args).Execute() }
	for _, args := range [][]string{
		{"start", "x9"},
		{"assemble"},
		{"build"},
		{"run"},
		// The schematic comes first.
		{"run", "x9"},
		{"print", "x9"},
		{"y9", "run"},
		{"x9", "start"},
		{"x9", "shell", "sh"},
		{"x9", "print", "y9"},
		{"x9", "print", "-b", "-p"},
		{"x9", "run", "-f"},
		{"x9", "run", "--net-listen", "0"},
		{"x9", "run", "--net-listen", "65536"},
		{"x9", "shell", "--net-listen", "0"},
		{"x9", "print", "--net-listen", "0"},
		{"x9", "print", "--net-listen", "7000", "-b"},
		{"x9", "print", "--net-listen", "7000", "-p"},
		{"login"},
		{"x9", "login"},
		{"x9", "login", "a", "b"},
	} {
		if err := cli("hypercube", args); err == nil {
			t.Errorf("hypercube %q: no error", args)
		}
	}
	if err := cli("hypercube", []string{"x9", "run"}); err == nil || !strings.Contains(err.Error(), "hypercube x9 assemble") {
		t.Errorf("a schematic that isn't built: %v", err)
	}
	writeFile(t, filepath.Join(userDataAt(home), sharedDir, "x9", stampFile), "2026-01-01T00:00:00Z\n", 0o644)
	const guards = "# hypercube, without --edit\ndeny read ./HYPER9.star\ndeny read ./AGENTS.plan\ndeny read ./build.plan\n\n"
	const wrapped = "/bin/sh -c cd \"$1\" && shift && exec \"$@\" sh /home/cube/project "
	ran := func(args, guards string) string {
		return "in " + project + "\narguments: --plan /dev/fd/3 -- " + wrapped + args + "\n" +
			"# schematics/x9/AGENTS.plan\ndir '" + userDataAt(home) + "/vm/alpine:#L:ro'\n\n" +
			"# hypercube\ndir " + project + ":/mnt/home/project:rw\ndeny read ./.git\ndeny read ./.h9/x9/project\ndeny read ./.h9/x9/project.built\n\n" + guards +
			"# hypercube\nenv TERM=vt100\n\n# hypercube, host paths\nrun /bin/sh -c 'cd \"$1\" && shift && exec \"$@\"' sh /home/cube/project sh\n"
	}
	edited := strings.Replace(ran("sh", ""), "\n\n# hypercube\nenv", "\nenv", 1)
	for _, c := range []struct {
		self string
		args []string
		want string
	}{
		{"hypercube", []string{"x9", "run", "sh", "-c", "true", "--help"}, ran("sh -c true --help", guards)},
		{"/usr/local/bin/x9", []string{"sh", "-c", "true", "--help"}, ran("sh -c true --help", guards)},
		// --edit is the program's before the machine's program, and the machine's
		// after it, but under the schematic's name as its first argument.
		{"hypercube", []string{"x9", "run", "--edit", "sh"}, edited},
		{"hypercube", []string{"x9", "shell"}, ran("sh", guards)},
		{"hypercube", []string{"x9", "shell", "--edit"}, edited},
		{"/usr/local/bin/x9", []string{"-c", "true"}, ran("-c true", guards)},
		{"/usr/local/bin/x9", []string{"--edit", "sh"}, edited},
		{"hypercube", []string{"x9", "run", "sh", "--edit"}, ran("sh --edit", guards)},
		{"/usr/local/bin/x9", []string{"sh", "--edit"}, ran("sh --edit", guards)},
	} {
		want := c.want
		os.Remove(record)
		if err := cli(c.self, c.args); err != nil {
			t.Errorf("%s %q: %v", c.self, c.args, err)
		}
		if got, _ := os.ReadFile(record); string(got) != want {
			t.Errorf("%s %q ran h9:\n%s\nnot:\n%s", c.self, c.args, got, want)
		}
	}
	for _, args := range [][]string{
		{"x9", "run", "--net-listen", "7000"},
		{"x9", "run", "--net-listen", "7000", "sh"},
		{"x9", "shell", "--net-listen", "7000"},
		{"x9", "print", "--net-listen", "7000"},
	} {
		os.Remove(record)
		if err := cli("hypercube", args); err != nil {
			t.Errorf("hypercube %q: %v", args, err)
			continue
		}
		got, _ := os.ReadFile(record)
		for _, want := range []string{
			"\n# hypercube, net-listen\nnet enable\nenv PORT=7000\n",
			"\nnetallow udp!127.0.0.1!65535\n",
			"\nnetallow udp!::1!65535\n",
		} {
			if !strings.Contains(string(got), want) {
				t.Errorf("hypercube %q: no %q in:\n%s", args, want, got)
			}
		}
		if strings.Contains(string(got), "--net-listen") {
			t.Errorf("hypercube %q passed its flag to h9:\n%s", args, got)
		}
	}
	// What the machine keeps is in the project, in a directory git ignores.
	if got, _ := os.ReadFile(filepath.Join(project, dataDir, ".gitignore")); string(got) != "*\n" {
		t.Errorf("the project's %s/.gitignore holds %q", dataDir, got)
	}
	if !isDir(filepath.Join(project, dataDir, "x9", homeDir)) {
		t.Errorf("the project has no home for the machine")
	}
	if isDir(filepath.Join(dir, dataDir, "x9", homeDir)) {
		t.Errorf("the machine's home is in hypercube's directory, not the project")
	}

	t.Setenv("HYPERCUBE", project)
	if err := cli("hypercube", []string{"x9", "run"}); err == nil || !strings.Contains(err.Error(), "$HYPERCUBE") {
		t.Errorf("a $HYPERCUBE with no schematics: %v", err)
	}
}

// With no $HYPERCUBE and a program that isn't in hypercube's directory, as
// under go run and go test, hypercube's directory is the one at or above the
// working directory.
func TestTopDir(t *testing.T) {
	want, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HYPERCUBE", "")
	t.Chdir(schematicsDir)
	if got, err := topDir(); err != nil || got != want {
		t.Errorf("from schematics/, hypercube's is %s, %v, not %s", got, err, want)
	}
	t.Chdir(t.TempDir())
	if got, err := topDir(); err == nil {
		t.Errorf("from a directory apart, hypercube's is %s", got)
	}
}

func TestCheckSchematic(t *testing.T) {
	dir := top(t, "x9", "", "")
	if err := os.MkdirAll(filepath.Join(dir, schematicsDir, "no-plan"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, schematicsDir, baseDir, planFile), "", 0o644)
	for _, file := range []string{"y9.star", ".star", "notes.md", baseDir + ".star"} {
		writeFile(t, filepath.Join(dir, schematicsDir, file), "", 0o644)
	}
	for _, name := range []string{"x9", "y9"} {
		if err := checkSchematic(dir, name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, name := range []string{"no-plan", "y9.star", ".star", "notes.md", "notes", "missing", baseDir, userDataName, "", ".", "../x9"} {
		if err := checkSchematic(dir, name); err == nil {
			t.Errorf("%q is taken for a schematic", name)
		}
	}
	if err := checkSchematic(dir, "missing"); err == nil || !strings.Contains(err.Error(), "x9") {
		t.Errorf("the error for a missing schematic doesn't name the ones there are: %v", err)
	}
}

// A project whose lines are a Starlark file: what it says goes on the
// schematic's machine, over the project's layer, which its build steps
// make; the file is guarded as the plan files are; and the layer is to be
// built again when the file changes.
func TestProjectCubePlan(t *testing.T) {
	dir := top(t, "x9", "dir ~/.h9/cube/vm/alpine:#L:ro\nmemory 4G\nrun claude\n", "")
	writeFile(t, filepath.Join(dir, dataDir, sharedDir, "x9", stampFile), "2026-01-01T00:00:00Z\n", 0o644)
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const src = `hyper9(memory = "8G", env = {"GOPROXY": "off"}, build = [sh("sh ./setup.sh")], build_net = ["proxy.golang.org"])`
	writeFile(t, filepath.Join(project, projectCubeFile), src, 0o644)
	m := &machine{h9: "h9", top: dir, data: filepath.Join(dir, dataDir), dir: project, name: "x9", env: func(string) string { return "" }}
	p, err := m.plan(false)
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.ToPlan()
	if want := "# schematics/x9/AGENTS.plan\n" +
		"dir '" + dir + "/.h9/vm/alpine:#L:ro'\n" + `
# hypercube
dir './.h9/x9/project:#L:ro'

# schematics/x9/AGENTS.plan
run claude

# HYPER9.star
memory 8G
env GOPROXY=off

# hypercube
deny read ./.git
deny read ./.h9/x9/project
deny read ./.h9/x9/project.built

# hypercube, without --edit
allow read ./HYPER9.star
deny read ./AGENTS.plan
deny read ./build.plan
`; err != nil || got != want {
		t.Errorf("the plan of a project with %s is, %v:\n%s\nnot:\n%s", projectCubeFile, err, got, want)
	}

	p, err = m.projectPlan()
	if err != nil {
		t.Fatal(err)
	}
	got, err = p.ToPlan()
	if want := "\n# HYPER9.star\nnetallow tcp!proxy.golang.org!443\nrun /bin/sh -euc "; err != nil || !strings.Contains(got, want) || !strings.Contains(got, " build 'sh ./setup.sh'\n") {
		t.Errorf("the plan that builds the project's layer is, %v:\n%s\nwith no %q", err, got, want)
	}

	wants, _, _, err := m.projectWants()
	if err != nil || !strings.HasPrefix(wants, projectCubeFile+" ") {
		t.Fatalf("the project's layer wants %q, %v", wants, err)
	}
	writeFile(t, m.vm(projectStamp), wants, 0o644)
	if err := m.ready(); err != nil {
		t.Fatal(err)
	}
	// The layer is built from what the file makes of its build: a comment
	// changes nothing, and a step does.
	writeFile(t, filepath.Join(project, projectCubeFile), src+"\n# changed\n", 0o644)
	m.projectEvaluated = nil
	if err := m.ready(); err != nil {
		t.Errorf("after a comment in %s, ready: %v", projectCubeFile, err)
	}
	writeFile(t, filepath.Join(project, projectCubeFile), strings.Replace(src, "setup.sh", "setup.sh again", 1), 0o644)
	m.projectEvaluated = nil
	if err := m.ready(); err == nil || !strings.Contains(err.Error(), "older") {
		t.Errorf("after a change to a step of %s, ready: %v", projectCubeFile, err)
	}

	// With no build steps, the project has no layer.
	writeFile(t, filepath.Join(project, projectCubeFile), `hyper9(env = {"A": "1"})`, 0o644)
	m.projectEvaluated = nil
	if wants, _, _, err := m.projectWants(); wants != "" || err != nil {
		t.Errorf("a project's file with no steps wants a layer: %q, %v", wants, err)
	}
	if p, _ := m.plan(false); strings.Contains(must(p.ToPlan()), "/"+projectDir+":#L") {
		t.Errorf("with no steps, the plan mounts a layer of the project's:\n%s", must(p.ToPlan()))
	}
}

// A machine's routes are its schematic's and then its project's, without
// those that hold a credential the host has none of. Its plan lets it reach
// the gateway's port and tells it each route's URL, in the route's
// variables, and holds no credential: that is the gateway's alone. Printed,
// before there is a gateway, the port and the token are no one's.
func TestRoutes(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, cubeFile("x9")), `hyper9(
    run = ["sh"],
    routes = [
        route("api", "https://api.example.com", env = {"API_URL": "{url}/v1", "API_KEY": "none"},
              headers = {"x-api-key": credential("API_KEY")}),
        route("docs", "https://docs.example.com", env = {"DOCS": "{url}"}),
    ],
)`, 0o644)
	writeFile(t, filepath.Join(dir, dataDir, sharedDir, "x9", stampFile), "2026-01-01T00:00:00Z\n", 0o644)
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(project, projectCubeFile),
		`hyper9(routes = [route("docs", "https://other.example.com", env = {"DOCS_URL": "{url}"})])`, 0o644)
	host := map[string]string{}
	m := &machine{h9: "h9", top: dir, data: filepath.Join(dir, dataDir), dir: project, name: "x9", env: func(name string) string { return host[name] }}
	text := func() string {
		t.Helper()
		p, err := m.plan(true)
		if err != nil {
			t.Fatal(err)
		}
		return must(p.ToPlan())
	}
	names := func() string {
		t.Helper()
		routes, err := m.routes()
		if err != nil {
			t.Fatal(err)
		}
		var all []string
		for _, r := range routes {
			all = append(all, r.name+" "+r.to.Host)
		}
		return strings.Join(all, ", ")
	}

	// The host has no API_KEY: the route that holds it is not made, and
	// the project's docs is in place of the schematic's.
	const docs = "\n# hypercube, MANIFOLD\nnetallow tcp!127.0.0.1!0\n\n# HYPER9.star, route docs\nenv DOCS_URL=http://127.0.0.1:0/TOKEN/docs\n"
	if got := names(); got != "docs other.example.com" {
		t.Errorf("with no credential on the host, the routes are %s", got)
	}
	got := text()
	if !strings.Contains(got, docs) {
		t.Errorf("no %q in:\n%s", docs, got)
	}
	for _, word := range []string{"API_URL", "API_KEY", "DOCS=", "example.com"} {
		if strings.Contains(got, word) {
			t.Errorf("with no credential on the host, the plan holds %s:\n%s", word, got)
		}
	}

	// With it, the machine has the route's variables, and not the
	// credential.
	host["API_KEY"] = "a-secret"
	if got := names(); got != "api api.example.com, docs other.example.com" {
		t.Errorf("the routes are %s", got)
	}
	got = text()
	const api = "\n# hypercube, MANIFOLD\nnetallow tcp!127.0.0.1!0\n\n# schematics/x9.star, route api\nenv API_URL=http://127.0.0.1:0/TOKEN/api/v1\nenv API_KEY=none\n"
	if !strings.Contains(got, api) || strings.Contains(got, "a-secret") {
		t.Errorf("no %q, or a credential, in:\n%s", api, got)
	}

	// With a gateway, the URL is its own, token and all.
	to, _ := url.Parse("https://api.example.com")
	if m.gateway, err = manifold.New(manifold.Route{Name: "api", To: to}); err != nil {
		t.Fatal(err)
	}
	if got, want := text(), "\nenv API_URL="+m.gateway.URL("api")+"/v1\n"; !strings.Contains(got, want) || strings.Contains(got, "TOKEN") {
		t.Errorf("with a gateway, no %q in:\n%s", want, got)
	}
}

// A route that names build reaches the machines that build layers, with
// its env and its extra hosts; one that names none stays with machines.
func TestBuildRoutes(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, schematicsDir, "x9.star"), `hyper9(
    run = ["sh"],
    routes = [
        route("built", "https://built.example.com", env = {"BUILT": "{url}"},
              build = True, net = ["private.example.com"]),
        route("machine", "https://machine.example.com", env = {"MACHINE": "{url}"}),
    ],
)`, 0o644)
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(project, projectCubeFile), `hyper9(build = [sh("true")])`, 0o644)
	m := &machine{top: dir, data: filepath.Join(dir, dataDir), dir: project, name: "x9",
		env: func(string) string { return "" }}
	stop, err := m.serveBuild()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	p, err := m.projectPlan()
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.ToPlan()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "netallow tcp!private.example.com!443") {
		t.Errorf("the build does not reach the route's net:\n%s", got)
	}
	if !strings.Contains(got, "env BUILT=http://127.0.0.1:") {
		t.Errorf("the build has no route URL:\n%s", got)
	}
	if strings.Contains(got, "MACHINE") || strings.Contains(got, "machine.example.com") {
		t.Errorf("the build has a route that does not name build:\n%s", got)
	}
}

// claude keeps an API key on the host: with one there, the machine has
// the route to Claude's API and a word in the key's place; with none, it
// has neither, and a token is the machine's as before.
func TestClaudeKey(t *testing.T) {
	data, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	host := map[string]string{}
	m := &machine{h9: "h9", top: ".", data: data, dir: data, name: "claude", env: func(name string) string { return host[name] }}
	text := func() string {
		t.Helper()
		p, err := m.plan(true)
		if err != nil {
			t.Fatal(err)
		}
		return must(p.ToPlan())
	}
	if got := text(); strings.Contains(got, "ANTHROPIC_") || strings.Contains(got, "MANIFOLD") || strings.Contains(got, "127.0.0.1!0") {
		t.Errorf("with no key on the host, the plan is:\n%s", got)
	}
	host["CLAUDE_CODE_OAUTH_TOKEN"] = "a-token"
	if got := text(); !strings.Contains(got, "\nenv CLAUDE_CODE_OAUTH_TOKEN=a-token\n") || strings.Contains(got, "ANTHROPIC_") {
		t.Errorf("with a token on the host, the plan is:\n%s", got)
	}
	host["ANTHROPIC_API_KEY"] = "sk-ant-a-key"
	got := text()
	const want = "\n# hypercube, MANIFOLD\nnetallow tcp!127.0.0.1!0\n\n# schematics/claude.star, route anthropic\n" +
		"env ANTHROPIC_BASE_URL=http://127.0.0.1:0/TOKEN/anthropic\nenv ANTHROPIC_API_KEY=manifold\n"
	if !strings.Contains(got, want) || strings.Contains(got, "sk-ant-a-key") {
		t.Errorf("with a key on the host, no %q, or the key, in:\n%s", want, got)
	}
}

func must(s string, err error) string {
	if err != nil {
		return err.Error()
	}
	return s
}

// A project's git(), from the modules, gives its machine the host's git
// user as git on the host has it, in no file; a name and email the file
// gives are its own, and a project that asks for none gets none.
func TestGitIdentity(t *testing.T) {
	dir := top(t, "x9", "run sh\n", "")
	for _, name := range []string{"git.star", "go.star"} {
		writeFile(t, filepath.Join(dir, modulesDir, name), repoFile(t, filepath.Join(modulesDir, name)), 0o644)
	}
	project := t.TempDir()
	host := map[string]string{"user.name": "Host User", "user.email": "host@example.com"}
	m := &machine{h9: "h9", top: dir, data: filepath.Join(dir, dataDir), dir: project, name: "x9",
		env: func(string) string { return "" }, gitConfig: func(key string) string { return host[key] }}
	text := func(src string) (string, error) {
		writeFile(t, filepath.Join(project, projectCubeFile), src, 0o644)
		m.projectEvaluated = nil
		p, err := m.plan(false)
		if err != nil {
			return "", err
		}
		return p.ToPlan()
	}
	got, err := text("load('git.star', 'git')\nhyper9(layers = [git()])")
	if want := "\n# hypercube, git config\nenv 'GIT_AUTHOR_NAME=Host User'\nenv 'GIT_COMMITTER_NAME=Host User'\n" +
		"env GIT_AUTHOR_EMAIL=host@example.com\nenv GIT_COMMITTER_EMAIL=host@example.com\n"; err != nil || !strings.HasSuffix(got, want) {
		t.Errorf("git(): the plan is, %v:\n%s\nwith no %q", err, got, want)
	}
	got, err = text("load('git.star', 'git')\nhyper9(layers = [git(name = 'Bot')])")
	if err != nil || !strings.Contains(got, "\nenv GIT_AUTHOR_NAME=Bot\n") || strings.Contains(got, "Host User") || !strings.Contains(got, "\nenv GIT_AUTHOR_EMAIL=host@example.com\n") {
		t.Errorf("git(name): the plan is, %v:\n%s", err, got)
	}
	if got, err = text(`hyper9(env = {"A": "1"})`); err != nil || strings.Contains(got, "GIT_") {
		t.Errorf("with no git(), the plan is, %v:\n%s", err, got)
	}
	host["user.name"] = "Two\nLines"
	if _, err := text("load('git.star', 'git')\nhyper9(layers = [git()])"); err == nil || !strings.Contains(err.Error(), "newline") {
		t.Errorf("a git user.name with a newline: %v", err)
	}
}

// Without --edit, the machine can't change what the next one is made
// from: the project's lines, and hypercube's schematics and modules when
// hypercube's directory is in the project, as a checkout of it in tools/
// is. Neither can it change what a cube's readonly names, with --edit too.
func TestGuarded(t *testing.T) {
	project, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(project, "tools", "hyper cube")
	writeFile(t, filepath.Join(dir, schematicsDir, "x9", planFile), "run sh\n", 0o644)
	writeFile(t, filepath.Join(dir, modulesDir, "docs.star"), `def docs(): return layer(readonly = ["docs"])`, 0o644)
	writeFile(t, filepath.Join(project, projectCubeFile), `load("docs.star", "docs")
hyper9(layers = [docs()], readonly = ["keys", "docs"])`, 0o644)
	writeFile(t, filepath.Join(project, "docs", "README"), "", 0o644)
	m := &machine{h9: "h9", top: dir, data: filepath.Join(project, "data"), dir: project, name: "x9", env: func(string) string { return "" }}
	text := func(edit bool) string {
		t.Helper()
		m.edit, m.projectEvaluated = edit, nil
		p, err := m.plan(false)
		if err != nil {
			t.Fatal(err)
		}
		return must(p.ToPlan())
	}
	const readonly = `
# modules/docs.star, readonly
allow read ./docs

# HYPER9.star, readonly
deny read ./keys
`
	if got, want := text(false), `# schematics/x9/AGENTS.plan
run sh

# hypercube
deny read ./.git
deny read ./.h9/x9/project
deny read ./.h9/x9/project.built

# hypercube, without --edit
allow read ./HYPER9.star
deny read ./AGENTS.plan
deny read ./build.plan
allow read './tools/hyper cube/schematics'
allow read './tools/hyper cube/modules'
`+readonly; got != want {
		t.Errorf("without --edit, the plan is:\n%s\nnot:\n%s", got, want)
	}
	if got, want := text(true), "# schematics/x9/AGENTS.plan\nrun sh\n\n# hypercube\ndeny read ./.git\ndeny read ./.h9/x9/project\ndeny read ./.h9/x9/project.built\n"+readonly; got != want {
		t.Errorf("with --edit, the plan is:\n%s\nnot:\n%s", got, want)
	}

	// hypercube's directory outside the project is none of its paths.
	m.dir = filepath.Join(project, "docs")
	if got := text(false); strings.Contains(got, "tools") {
		t.Errorf("with hypercube's directory outside the project, the plan is:\n%s", got)
	}
}
