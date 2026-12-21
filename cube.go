package hypercube

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"

	"autonaut.tools/hypercube/plans"
)

// A schematic in Starlark is a file of schematics/, its name and cubeExt:
// one call of cube(), which says what the harness needs, and hypercube
// makes both of its plans from it. It is in place of a directory of plans.
//
// The file computes and no more: Starlark gives it no files, network,
// clock, or environment, and it ends within maxSteps.
//
// A project's own lines can be a Starlark file too, projectCubeFile, in
// place of its AGENTS.plan and build.plan: one call of cube(), with the
// same arguments, every one of them optional, but no credentials: a project
// gets none of the host's variables. What it says goes on the schematic's
// machine, and its build steps build the project's layer over the
// harness's, in the project.
const (
	cubeExt         = ".star"
	projectCubeFile = "HYPERCUBE.star"
	maxSteps        = 1_000_000
)

// cubeFile returns the path of the Starlark file of the schematic called
// name, from hypercube's directory.
func cubeFile(name string) string {
	return path.Join(schematicsDir, name+cubeExt)
}

// A cube is what a cubeFile says.
type cube struct {
	machine     plans.Builder // the machine the harness runs in
	build       plans.Builder // the machine that builds its layer
	credentials []string      // the host's variables the machine gets
	layered     bool          // whether it builds a layer: a project's may not
}

// A step is one of a cube's build: a shell command, on one line, and the
// network patterns it needs.
type step struct {
	command string
	net     []string
}

func (s step) String() string        { return "step(" + s.command + ")" }
func (s step) Type() string          { return "step" }
func (s step) Freeze()               {}
func (s step) Truth() starlark.Bool  { return true }
func (s step) Hash() (uint32, error) { return 0, errors.New("unhashable type: step") }

// cube returns what the schematic's cubeFile says, or nil when the
// schematic is plan files.
func (m *machine) cube() (*cube, error) {
	if m.evaluated != nil {
		return m.evaluated, nil
	}
	src, err := os.ReadFile(filepath.Join(m.top, cubeFile(m.name)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(m.file(planFile)); err == nil {
		return nil, fmt.Errorf("%s is both %s and %s: it is one or the other",
			m.name, cubeFile(m.name), path.Join(schematicsDir, m.name, planFile))
	}
	m.evaluated, err = evalCube(m.name, src)
	return m.evaluated, err
}

// projectCube returns what the project's projectCubeFile says, or nil when
// it has none and its lines, if any, are plan files.
func (m *machine) projectCube() (*cube, error) {
	if m.projectEvaluated != nil {
		return m.projectEvaluated, nil
	}
	src, err := os.ReadFile(filepath.Join(m.dir, projectCubeFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	for _, name := range []string{planFile, buildPlanFile} {
		if _, err := os.Lstat(filepath.Join(m.dir, name)); err == nil {
			return nil, fmt.Errorf("%s has both %s and %s: a project's lines are one or the other",
				filepath.Base(m.dir), projectCubeFile, name)
		}
	}
	m.projectEvaluated, err = evalProjectCube(src)
	return m.projectEvaluated, err
}

// evalCube runs the cubeFile of the schematic called name.
func evalCube(name string, src []byte) (*cube, error) {
	file := cubeFile(name)
	return evalStarlark(file, src, func(s *spec) (*cube, error) { return newCube(name, file, s) })
}

// evalProjectCube runs a project's projectCubeFile.
func evalProjectCube(src []byte) (*cube, error) {
	return evalStarlark(projectCubeFile, src, func(s *spec) (*cube, error) { return newProjectCube(projectCubeFile, s) })
}

// evalStarlark runs file, whose one call of cube() plan turns into plans.
func evalStarlark(file string, src []byte, plan func(*spec) (*cube, error)) (*cube, error) {
	var made *cube
	project := file == projectCubeFile
	define := func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		if made != nil {
			return nil, errors.New("cube: called twice, and a file of cubes is one machine")
		}
		s, err := parseSpec(b.Name(), args, kwargs, project)
		if err != nil {
			return nil, err
		}
		made, err = plan(s)
		return starlark.None, err
	}
	thread := &starlark.Thread{
		Name:  file,
		Print: func(_ *starlark.Thread, msg string) { fmt.Fprintln(os.Stderr, msg) },
	}
	thread.SetMaxExecutionSteps(maxSteps)
	_, err := starlark.ExecFileOptions(&syntax.FileOptions{TopLevelControl: true}, thread, file, src, starlark.StringDict{
		"arch":  starlark.String(alpineRoots[runtime.GOARCH].arch),
		"cube":  starlark.NewBuiltin("cube", define),
		"fetch": starlark.NewBuiltin("fetch", fetchStep),
		"apk":   starlark.NewBuiltin("apk", apkStep),
		"sh":    starlark.NewBuiltin("sh", shStep),
	})
	if evalErr := (*starlark.EvalError)(nil); errors.As(err, &evalErr) {
		return nil, errors.New(evalErr.Backtrace())
	}
	if err != nil {
		return nil, err
	}
	if made == nil {
		return nil, fmt.Errorf("%s: no call of cube()", file)
	}
	return made, nil
}

// A spec is the arguments of cube(), checked.
type spec struct {
	run         []string    // the program, or none
	hosts       []string    // net, as patterns
	env         [][2]string // in the order the dict has them
	memory      string      // "" when not given
	credentials []string    // the host's variables' names
	extra       string      // plan, its lines
	steps       []step      // build
	buildHosts  []string    // build_net, as patterns
}

// parseSpec reads cube(run, net, env, memory, credentials, plan, build,
// build_net). In a project's file every argument may be left out, and
// credentials can't be given: a project gets none of the host's
// variables.
func parseSpec(fn string, args starlark.Tuple, kwargs []starlark.Tuple, project bool) (*spec, error) {
	var run, net, credentials, build, buildNet *starlark.List
	var env *starlark.Dict
	var memory, extra string
	if len(args) > 0 {
		return nil, errors.New("cube: takes arguments by name only")
	}
	runArg := "run"
	if project {
		runArg = "run?"
	}
	if err := starlark.UnpackArgs(fn, args, kwargs, runArg, &run, "net?", &net, "env?", &env, "memory?", &memory,
		"credentials?", &credentials, "plan?", &extra, "build?", &build, "build_net?", &buildNet); err != nil {
		return nil, err
	}
	s := &spec{memory: memory, extra: extra}
	var err error
	if s.run, err = stringList("run", run); err != nil {
		return nil, err
	}
	if run != nil && len(s.run) == 0 {
		return nil, errors.New("cube: run needs a program")
	}
	if s.hosts, err = patterns("net", net); err != nil {
		return nil, err
	}
	if s.buildHosts, err = patterns("build_net", buildNet); err != nil {
		return nil, err
	}
	if s.credentials, err = stringList("credentials", credentials); err != nil {
		return nil, err
	}
	if project && credentials != nil {
		return nil, fmt.Errorf("cube: credentials: a project's %s gets none of the host's variables; a schematic names them", projectCubeFile)
	}
	for _, n := range s.credentials {
		if !isEnvName(n) {
			return nil, fmt.Errorf("cube: credentials: %q is no variable's name", n)
		}
	}
	if env != nil {
		for _, item := range env.Items() {
			k, ok := starlark.AsString(item[0])
			v, ok2 := starlark.AsString(item[1])
			if !ok || !ok2 {
				return nil, fmt.Errorf("cube: env: %s: %s is not a string and a string", item[0], item[1])
			}
			s.env = append(s.env, [2]string{k, v})
		}
	}
	if build != nil {
		for i := range build.Len() {
			st, ok := build.Index(i).(step)
			if !ok {
				return nil, fmt.Errorf("cube: build: %s is a %s, not a step: fetch(), apk() or sh()", build.Index(i), build.Index(i).Type())
			}
			s.steps = append(s.steps, st)
		}
	}
	return s, nil
}

// network returns p with the machine's network: none, without hosts, and
// else the hosts alone, from file, with what musl needs to look their
// names up.
func network(p plans.Builder, hosts []string, file string) plans.Builder {
	if len(hosts) == 0 {
		// Outbound with no netallow line is every host.
		return p.Net("none")
	}
	// musl finds the machine's address families by connecting a UDP
	// socket to port 65535 of each loopback, which sends nothing.
	// Refused, a name's lookup fails.
	return p.Net("outbound").NetAllow("udp!127.0.0.1!65535", "udp!::1!65535").
		From(file).NetAllow(hosts...)
}

// withEnv returns p with the spec's variables.
func (s *spec) withEnv(p plans.Builder) plans.Builder {
	for _, kv := range s.env {
		p = p.Env(kv[0], kv[1])
	}
	return p
}

// buildRun returns b with the network the steps need, beyond what it
// allows already, and a run line that runs them: each a shell of its own,
// and the first to fail ends the build.
func (s *spec) buildRun(b plans.Builder, allowed ...string) plans.Builder {
	script := []string{"/bin/sh", "-euc", `for step; do echo "+ $step" >&2; /bin/sh -euc "$step"; done`, "build"}
	seen := map[string]bool{}
	for _, n := range allowed {
		seen[n] = true
	}
	allow := func(patterns []string) {
		for _, n := range patterns {
			if !seen[n] {
				seen[n] = true
				b = b.NetAllow(n)
			}
		}
	}
	for _, st := range s.steps {
		script = append(script, st.command)
		allow(st.net)
	}
	allow(s.buildHosts)
	return b.Run(script...)
}

// newCube is the plans of the schematic called name, its lines from file
// and the rest from hypercube.
func newCube(name, file string, s *spec) (*cube, error) {
	if s.memory == "" {
		s.memory = "4G"
	}
	own, err := plans.Parse(file+", plan", s.extra)
	if err != nil {
		return nil, err
	}
	c := &cube{credentials: s.credentials, layered: true}

	// The machine. Its root is Alpine and the harness's layer, read-only,
	// under a layer in memory that ends with it. /root is the project's
	// home, mounted beside the root and bound in: mounted in the root, its
	// writes would go to the layer in memory.
	base, layer := "./"+path.Join(vmDir, baseDir), "./"+path.Join(vmDir, name, layerDir)
	p := plans.New().From(added).
		Dir(base, "#L", plans.RO).
		Dir(layer, "#L", plans.RO).
		Tmp("#L", plans.Up).
		Dir("./"+path.Join(vmDir, name, homeDir), "/mnt/home", plans.RW).
		Bind("/mnt/home", "#L/root", "c").
		Cwd(".", plans.RW).
		AllowRead("./"+vmDir).
		DenyRead("./.env").
		Env("TERM", "xterm-256color").
		Env("LANG", "C.UTF-8").
		Env("TMPDIR", "/tmp")
	p = s.withEnv(network(p, s.hosts, file).From(file).Memory(s.memory))
	c.machine = p.Run(s.run...).Layer(own)
	if _, err := c.machine.ToPlan(); err != nil {
		return nil, err
	}

	// The machine that builds the layer, which takes every write to the
	// root. Of the host it reaches schematics/, read-only.
	b := plans.New().From(added).
		Dir(base, "#L", plans.RO).
		Dir(layer, "#L", plans.Up).
		Cwd("./"+schematicsDir, plans.RO).
		Net("outbound").
		NetAllow(alpinePackages).
		Memory("2G").
		Timeout("30m").
		Env("HOME", "/tmp").
		From(file)
	c.build = s.buildRun(b, alpinePackages)
	_, err = c.build.ToPlan()
	return c, err
}

// newProjectCube is what a project's file adds to the plans of a harness's
// machine and to the plan that builds the project's layer: only the lines
// of what it gives, all from file. A project with no build steps has no
// layer.
func newProjectCube(file string, s *spec) (*cube, error) {
	c := &cube{layered: len(s.steps) > 0}
	p := plans.New().From(file)
	if len(s.hosts) > 0 {
		p = network(p, s.hosts, file)
	}
	if s.memory != "" {
		p = p.Memory(s.memory)
	}
	p = s.withEnv(p)
	if len(s.run) > 0 {
		p = p.Run(s.run...)
	}
	own, err := plans.Parse(file+", plan", s.extra)
	if err != nil {
		return nil, err
	}
	c.machine = p.Layer(own)
	if _, err := c.machine.ToPlan(); err != nil {
		return nil, err
	}
	if c.layered {
		// projectPlan allows Alpine's packages already.
		c.build = s.buildRun(plans.New().From(file), alpinePackages)
		if _, err := c.build.ToPlan(); err != nil {
			return nil, err
		}
	}
	return c, nil
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// fetchStep is fetch(url, to, sha256): a file of the web's, in the root at
// to, when it is the one with that hash.
func fetchStep(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var from, to, sum string
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "url", &from, "to", &to, "sha256", &sum); err != nil {
		return nil, err
	}
	host, err := httpsHost(from)
	if err != nil {
		return nil, fmt.Errorf("fetch: %w", err)
	}
	if !path.IsAbs(to) || strings.HasSuffix(to, "/") {
		return nil, fmt.Errorf("fetch: to is %q, not a file's absolute path", to)
	}
	if !sha256Hex.MatchString(sum) {
		return nil, fmt.Errorf("fetch: sha256 is %q, not 64 hex digits in lower case", sum)
	}
	return newStep(b, fmt.Sprintf("mkdir -p %s && wget -q -O %s %s && echo %s | sha256sum -c -",
		shQuote(path.Dir(to)), shQuote(to), shQuote(from), shQuote(sum+"  "+to)), host)
}

// apkStep is apk(*packages, repositories=[]): Alpine's packages, or those
// of the repositories named, which the root keeps.
func apkStep(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var repositories *starlark.List
	if err := starlark.UnpackArgs(b.Name(), nil, kwargs, "repositories?", &repositories); err != nil {
		return nil, err
	}
	names, err := stringList("packages", starlark.NewList(args))
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		return nil, errors.New("apk: no package")
	}
	repos, err := stringList("repositories", repositories)
	if err != nil {
		return nil, err
	}
	var command strings.Builder
	var hosts []string
	for _, repo := range repos {
		host, err := httpsHost(repo)
		if err != nil {
			return nil, fmt.Errorf("apk: %w", err)
		}
		hosts = append(hosts, host)
		fmt.Fprintf(&command, "echo %s >> /etc/apk/repositories && ", shQuote(repo))
	}
	command.WriteString("apk add --no-cache --")
	for _, n := range names {
		command.WriteString(" " + shQuote(n))
	}
	return newStep(b, command.String(), hosts...)
}

// shStep is sh(command): a line of shell, in schematics/, or in the project
// for a project's file.
func shStep(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var command string
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "command", &command); err != nil {
		return nil, err
	}
	return newStep(b, command)
}

// newStep refuses a newline, which a plan's line can't hold.
func newStep(b *starlark.Builtin, command string, net ...string) (starlark.Value, error) {
	if strings.ContainsAny(command, "\r\n") {
		return nil, fmt.Errorf("%s: a step is one line: put a longer script in a file beside the cube's, and run it with sh(\"sh ./FILE\")", b.Name())
	}
	return step{command, net}, nil
}

// httpsHost returns the network pattern for the host of an https URL.
func httpsHost(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Scheme != "https" || u.Hostname() == "" {
		return "", fmt.Errorf("%q is no https:// URL", raw)
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	return "tcp!" + u.Hostname() + "!" + port, nil
}

// patterns returns a list of hosts as h9's network patterns: a bare name is
// its HTTPS port, and one with a '!' is a pattern already.
func patterns(what string, list *starlark.List) ([]string, error) {
	hosts, err := stringList(what, list)
	for i, h := range hosts {
		if h == "" || strings.ContainsAny(h, "/:") && !strings.Contains(h, "!") {
			return nil, fmt.Errorf("%s: %q is neither a host's name nor a pattern, such as tcp!example.com!22", what, h)
		}
		if !strings.Contains(h, "!") {
			hosts[i] = "tcp!" + h + "!443"
		}
	}
	return hosts, err
}

// stringList returns the strings of a list, which may be nil.
func stringList(what string, list *starlark.List) ([]string, error) {
	if list == nil {
		return nil, nil
	}
	var all []string
	for i := range list.Len() {
		s, ok := starlark.AsString(list.Index(i))
		if !ok {
			return nil, fmt.Errorf("%s: %s is a %s, not a string", what, list.Index(i), list.Index(i).Type())
		}
		all = append(all, s)
	}
	return all, nil
}

var shPlain = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shQuote returns word as the shell reads it: one word, as it is.
func shQuote(word string) string {
	if shPlain.MatchString(word) {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}
