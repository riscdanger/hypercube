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
	"slices"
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
//
// Either file can load() modules, files of hypercube's modulesDir, whose
// functions return layer()s for cube()'s layers: what a cube can say, but
// credentials, to go under what the file itself says. Each line is from
// the file that says it, a module's too.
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
	gitIdentity bool          // whether the machine gets the host's git user
	readonly    []readonly    // the project's paths the machine can't change
}

// A readonly is a path of the project that a cube's readonly names, which
// the machine reads and can't change, or can't make where it isn't, and
// the file that names it.
type readonly struct{ path, from string }

// readonlyPaths returns the readonly paths the parts name, each once,
// from the first part to name it.
func readonlyPaths(parts []*spec) []readonly {
	var paths []readonly
	seen := map[string]bool{}
	for _, s := range parts {
		for _, p := range s.readonly {
			if !seen[p] {
				seen[p] = true
				paths = append(paths, readonly{p, s.from})
			}
		}
	}
	return paths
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
	m.evaluated, err = evalCube(m.name, src, m.modules())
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
	m.projectEvaluated, err = evalProjectCube(src, m.modules())
	return m.projectEvaluated, err
}

// modules returns hypercube's modulesDir, which a file's load() reads, for
// a schematic and for a project alike.
func (m *machine) modules() fs.FS {
	return os.DirFS(filepath.Join(m.top, modulesDir))
}

// evalCube runs the cubeFile of the schematic called name, with modules
// to load from.
func evalCube(name string, src []byte, modules fs.FS) (*cube, error) {
	file := cubeFile(name)
	return evalStarlark(file, src, modules, cubeArgs, func(parts []*spec) (*cube, error) {
		return newCube(name, file, parts)
	})
}

// evalProjectCube runs a project's projectCubeFile, with modules to load
// from.
func evalProjectCube(src []byte, modules fs.FS) (*cube, error) {
	return evalStarlark(projectCubeFile, src, modules, projectArgs, func(parts []*spec) (*cube, error) {
		return newProjectCube(projectCubeFile, parts)
	})
}

// predeclared returns what every file and module has: arch, the steps,
// and layer(). A file has cube() too, and a module doesn't.
func predeclared() starlark.StringDict {
	return starlark.StringDict{
		"arch":  starlark.String(alpineRoots[runtime.GOARCH].arch),
		"layer": starlark.NewBuiltin("layer", layerFn),
		"fetch": starlark.NewBuiltin("fetch", fetchStep),
		"apk":   starlark.NewBuiltin("apk", apkStep),
		"sh":    starlark.NewBuiltin("sh", shStep),
		"cache": starlark.NewBuiltin("cache", cacheFn),
	}
}

var starlarkOptions = &syntax.FileOptions{TopLevelControl: true}

// evalStarlark runs file, whose one call of cube(), with what it allows,
// plan turns into plans: from the parts of the call, its layers' and then
// its own.
func evalStarlark(file string, src []byte, modules fs.FS, allows allowed, plan func([]*spec) (*cube, error)) (*cube, error) {
	var made *cube
	define := func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		if made != nil {
			return nil, errors.New("cube: called twice, and a file of cubes is one machine")
		}
		parts, err := parseSpec(b.Name(), file, args, kwargs, allows)
		if err != nil {
			return nil, err
		}
		made, err = plan(parts)
		return starlark.None, err
	}
	thread := &starlark.Thread{
		Name:  file,
		Print: func(_ *starlark.Thread, msg string) { fmt.Fprintln(os.Stderr, msg) },
		Load:  loader(modules),
	}
	thread.SetMaxExecutionSteps(maxSteps)
	globals := predeclared()
	globals["cube"] = starlark.NewBuiltin("cube", define)
	_, err := starlark.ExecFileOptions(starlarkOptions, thread, file, src, globals)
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

// A module's name is that of a file of modulesDir, and no path.
var moduleName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*\.star$`)

// loader returns the load() of a file: a module of modules, by its name,
// run once however many times it is loaded. A module has what a file has
// but cube(), and can load other modules.
func loader(modules fs.FS) func(*starlark.Thread, string) (starlark.StringDict, error) {
	type result struct {
		globals starlark.StringDict
		err     error
	}
	done := map[string]*result{}
	var load func(*starlark.Thread, string) (starlark.StringDict, error)
	load = func(parent *starlark.Thread, module string) (starlark.StringDict, error) {
		if !moduleName.MatchString(module) {
			return nil, fmt.Errorf("%q is no module: a module is a file of %s/, by its name, such as \"go.star\"", module, modulesDir)
		}
		if r, ok := done[module]; ok {
			if r == nil {
				return nil, fmt.Errorf("%s loads itself", module)
			}
			return r.globals, r.err
		}
		if modules == nil {
			return nil, fmt.Errorf("no %s/ to load %s from", modulesDir, module)
		}
		src, err := fs.ReadFile(modules, module)
		if err != nil {
			return nil, fmt.Errorf("no module %s in %s/", module, modulesDir)
		}
		done[module] = nil
		thread := &starlark.Thread{Name: module, Print: parent.Print, Load: load}
		thread.SetMaxExecutionSteps(maxSteps)
		globals, err := starlark.ExecFileOptions(starlarkOptions, thread, path.Join(modulesDir, module), src, predeclared())
		if evalErr := (*starlark.EvalError)(nil); errors.As(err, &evalErr) {
			err = errors.New(evalErr.Backtrace())
		}
		done[module] = &result{globals, err}
		return globals, err
	}
	return load
}

// A layer is what layer() returns, for a cube's layers: parts of a cube,
// each with the file it is from.
type layer struct{ parts []*spec }

func (l layer) String() string        { return "layer(" + l.parts[len(l.parts)-1].from + ")" }
func (l layer) Type() string          { return "layer" }
func (l layer) Freeze()               {}
func (l layer) Truth() starlark.Bool  { return true }
func (l layer) Hash() (uint32, error) { return 0, errors.New("unhashable type: layer") }

// layerFn is layer(): what cube() takes, every argument optional and no
// credentials, as part of a cube. Its lines are from the file that calls
// it, as a rule a module, in a function that returns it.
func layerFn(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	from := thread.CallFrame(1).Pos.Filename()
	parts, err := parseSpec(b.Name(), from, args, kwargs, layerArgs)
	if err != nil {
		return nil, err
	}
	return layer{parts}, nil
}

// What a call can say, beyond what every call can.
type allowed struct {
	run         bool // has to give run, as a schematic's cube() does, or a layer of it
	credentials bool // can name credentials, as only a schematic can
}

var (
	cubeArgs    = allowed{run: true, credentials: true}
	projectArgs = allowed{}
	layerArgs   = allowed{}
)

// A spec is part of a cube: a call of cube() or of layer(), its arguments
// checked, and the file it is from.
type spec struct {
	from        string      // the file of the call
	run         []string    // the program, or none
	hosts       []string    // net, as patterns
	env         [][2]string // in the order the dict has them
	memory      string      // "" when not given
	credentials []string    // the host's variables' names
	extra       string      // plan, its lines
	steps       []step      // build
	buildHosts  []string    // build_net, as patterns
	gitIdentity bool        // git_identity: the host's git user, passed
	readonly    []string    // readonly: paths of the project, cleaned
}

// parseSpec reads a call of cube() or layer() in file: run, net, env,
// memory, credentials, plan, build, build_net, git_identity, readonly and
// layers.
// It returns the call's parts: each of its layers', in order, and then its
// own.
func parseSpec(fn, file string, args starlark.Tuple, kwargs []starlark.Tuple, allows allowed) ([]*spec, error) {
	var run, net, credentials, build, buildNet, ro, layers *starlark.List
	var env *starlark.Dict
	var memory, extra string
	var gitIdentity bool
	if len(args) > 0 {
		return nil, fmt.Errorf("%s: takes arguments by name only", fn)
	}
	if err := starlark.UnpackArgs(fn, args, kwargs, "run?", &run, "net?", &net, "env?", &env, "memory?", &memory,
		"credentials?", &credentials, "plan?", &extra, "build?", &build, "build_net?", &buildNet,
		"git_identity?", &gitIdentity, "readonly?", &ro, "layers?", &layers); err != nil {
		return nil, err
	}
	s := &spec{from: file, memory: memory, extra: extra, gitIdentity: gitIdentity}
	var err error
	if s.run, err = stringList("run", run); err != nil {
		return nil, err
	}
	if run != nil && len(s.run) == 0 {
		return nil, fmt.Errorf("%s: run needs a program", fn)
	}
	if s.hosts, err = patterns("net", net); err != nil {
		return nil, err
	}
	if s.buildHosts, err = patterns("build_net", buildNet); err != nil {
		return nil, err
	}
	paths, err := stringList("readonly", ro)
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		clean, err := readonlyPath(p)
		if err != nil {
			return nil, fmt.Errorf("%s: readonly: %w", fn, err)
		}
		s.readonly = append(s.readonly, clean)
	}
	if s.credentials, err = stringList("credentials", credentials); err != nil {
		return nil, err
	}
	if credentials != nil && !allows.credentials {
		return nil, fmt.Errorf("%s: credentials: only a schematic names the host's variables its machine gets", fn)
	}
	for _, n := range s.credentials {
		if !isEnvName(n) {
			return nil, fmt.Errorf("%s: credentials: %q is no variable's name", fn, n)
		}
	}
	if env != nil {
		for _, item := range env.Items() {
			k, ok := starlark.AsString(item[0])
			v, ok2 := starlark.AsString(item[1])
			if !ok || !ok2 {
				return nil, fmt.Errorf("%s: env: %s: %s is not a string and a string", fn, item[0], item[1])
			}
			s.env = append(s.env, [2]string{k, v})
		}
	}
	if build != nil {
		for i := range build.Len() {
			st, ok := build.Index(i).(step)
			if !ok {
				return nil, fmt.Errorf("%s: build: %s is a %s, not a step: fetch(), apk() or sh()", fn, build.Index(i), build.Index(i).Type())
			}
			s.steps = append(s.steps, st)
		}
	}
	var parts []*spec
	if layers != nil {
		for i := range layers.Len() {
			l, ok := layers.Index(i).(layer)
			if !ok {
				return nil, fmt.Errorf("%s: layers: %s is a %s, not a layer, such as a module's function returns", fn, layers.Index(i), layers.Index(i).Type())
			}
			parts = append(parts, l.parts...)
		}
	}
	parts = append(parts, s)
	if allows.run && !slices.ContainsFunc(parts, func(s *spec) bool { return len(s.run) > 0 }) {
		return nil, fmt.Errorf("%s: no run, and a schematic's machine runs a program", fn)
	}
	return parts, nil
}

// readonlyPath returns p, a path of the project, cleaned: one within it,
// and none of what hypercube hides or keeps there, which a rule that
// allows reading it would show.
func readonlyPath(p string) (string, error) {
	clean := path.Clean(p)
	switch {
	case p == "" || strings.ContainsAny(p, "\x00\r\n"):
		return "", fmt.Errorf("%q is no path", p)
	case path.IsAbs(clean) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../"):
		return "", fmt.Errorf("%q is no path within the project", p)
	}
	for _, hidden := range []string{".env", dataDir} {
		if clean == hidden || strings.HasPrefix(clean, hidden+"/") {
			return "", fmt.Errorf("%q is hypercube's to hide or keep", p)
		}
	}
	return clean, nil
}

// network returns p with the machine's network: none, when no part names
// a host, and else the hosts alone, each from the first part to name it,
// with what musl needs to look their names up.
func network(p plans.Builder, parts []*spec) plans.Builder {
	if !slices.ContainsFunc(parts, func(s *spec) bool { return len(s.hosts) > 0 }) {
		// Outbound with no netallow line is every host.
		return p.Net("none")
	}
	// musl finds the machine's address families by connecting a UDP
	// socket to port 65535 of each loopback, which sends nothing.
	// Refused, a name's lookup fails.
	p = p.Net("outbound").NetAllow("udp!127.0.0.1!65535", "udp!::1!65535")
	seen := map[string]bool{}
	for _, s := range parts {
		for _, h := range s.hosts {
			if !seen[h] {
				seen[h] = true
				p = p.From(s.from).NetAllow(h)
			}
		}
	}
	return p
}

// machineLines returns p with what the parts say of the machine, each
// from its part, in their order: memory, env and run, and then the lines
// of their plans, last, so that they replace.
func machineLines(p plans.Builder, parts []*spec) (plans.Builder, error) {
	for _, s := range parts {
		p = p.From(s.from)
		if s.memory != "" {
			p = p.Memory(s.memory)
		}
		for _, kv := range s.env {
			p = p.Env(kv[0], kv[1])
		}
		if len(s.run) > 0 {
			p = p.Run(s.run...)
		}
	}
	for _, s := range parts {
		if s.extra == "" {
			continue
		}
		own, err := plans.Parse(s.from+", plan", s.extra)
		if err != nil {
			return p, err
		}
		p = p.Layer(own)
	}
	return p, nil
}

// buildRun returns b with the network the parts' steps need, beyond what
// it allows already, and a run line, from file, that runs them: each a
// shell of its own, in the parts' order, and the first to fail ends the
// build.
func buildRun(b plans.Builder, file string, parts []*spec, allowed ...string) plans.Builder {
	script := []string{"/bin/sh", "-euc", `for step; do echo "+ $step" >&2; /bin/sh -euc "$step"; done`, "build"}
	seen := map[string]bool{}
	for _, n := range allowed {
		seen[n] = true
	}
	allow := func(from string, patterns []string) {
		for _, n := range patterns {
			if !seen[n] {
				seen[n] = true
				b = b.From(from).NetAllow(n)
			}
		}
	}
	for _, s := range parts {
		for _, st := range s.steps {
			script = append(script, st.command)
			allow(s.from, st.net)
		}
		allow(s.from, s.buildHosts)
	}
	return b.From(file).Run(script...)
}

// newCube is the plans of the schematic called name, from its parts: its
// lines from file and its layers' modules, and the rest from hypercube.
func newCube(name, file string, parts []*spec) (*cube, error) {
	c := &cube{layered: true, readonly: readonlyPaths(parts)}
	for _, s := range parts {
		c.credentials = append(c.credentials, s.credentials...)
		c.gitIdentity = c.gitIdentity || s.gitIdentity
	}

	// The machine. Its root is Alpine and the harness's layer, read-only,
	// under a layer in memory that ends with it. /root is the project's
	// home, mounted beside the root and bound in: mounted in the root, its
	// writes would go to the layer in memory.
	base, harness := sharedRoots+baseDir, sharedRoots+path.Join(name, layerDir)
	p := plans.New().From(added).
		Dir(base, "#L", plans.RO).
		Dir(harness, "#L", plans.RO).
		Tmp("#L", plans.Up).
		Dir("./"+path.Join(dataDir, name, homeDir), "/mnt/home", plans.RW).
		Bind("/mnt/home", "#L/root", "c").
		Cwd(".", plans.RW).
		DenyRead("./.env").
		Env("TERM", "xterm-256color").
		Env("LANG", "C.UTF-8").
		Env("TMPDIR", "/tmp")
	p, err := machineLines(network(p, parts).From(file).Memory("4G"), parts)
	if err != nil {
		return nil, err
	}
	c.machine = p
	if _, err := c.machine.ToPlan(); err != nil {
		return nil, err
	}

	// The machine that builds the layer, which takes every write to the
	// root. Of the host it reaches schematics/, read-only, and the cache,
	// mounted beside the root and bound in, as the home is.
	b := plans.New().From(added).
		Dir(base, "#L", plans.RO).
		Dir(harness, "#L", plans.Up).
		Cwd("./"+schematicsDir, plans.RO).
		Dir(sharedCache, "/mnt/cache", plans.RW).
		Bind("/mnt/cache", "#L"+cacheMount, "c").
		Net("outbound").
		NetAllow(alpinePackages).
		Memory("2G").
		Timeout("30m").
		Env("HOME", "/tmp")
	c.build = buildRun(b, file, parts, alpinePackages)
	_, err = c.build.ToPlan()
	return c, err
}

// newProjectCube is what a project's file, from its parts, adds to the
// plans of a harness's machine and to the plan that builds the project's
// layer: only the lines of what they give. A project with no build steps
// has no layer.
func newProjectCube(file string, parts []*spec) (*cube, error) {
	c := &cube{readonly: readonlyPaths(parts)}
	p := plans.New().From(file)
	for _, s := range parts {
		c.layered = c.layered || len(s.steps) > 0
		c.gitIdentity = c.gitIdentity || s.gitIdentity
	}
	if slices.ContainsFunc(parts, func(s *spec) bool { return len(s.hosts) > 0 }) {
		p = network(p, parts)
	}
	p, err := machineLines(p, parts)
	if err != nil {
		return nil, err
	}
	c.machine = p
	if _, err := c.machine.ToPlan(); err != nil {
		return nil, err
	}
	if c.layered {
		// projectPlan allows Alpine's packages already.
		c.build = buildRun(plans.New(), file, parts, alpinePackages)
		if _, err := c.build.ToPlan(); err != nil {
			return nil, err
		}
	}
	return c, nil
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

// A cache's name is a directory of the cache, and no path.
var cacheName = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)

// cachePath returns where the cache called name is in a machine that
// builds a layer.
func cachePath(name string) string {
	return path.Join(cacheMount, name)
}

// cacheFn is cache(name): where a build step keeps the downloads of its
// kind for the next build, in every project. It is shared: a build checks
// what it takes from one, as fetch() does by its hash.
func cacheFn(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "name", &name); err != nil {
		return nil, err
	}
	if !cacheName.MatchString(name) {
		return nil, fmt.Errorf("cache: %q is no cache's name: a word, such as \"gems\"", name)
	}
	return starlark.String(cachePath(name)), nil
}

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
	// The cache's file, by its hash, when it has the hash; else the web's,
	// which the cache keeps. A cache that can't keep it doesn't fail the
	// build.
	return newStep(b, fmt.Sprintf("mkdir -p %s %s && c=%s && "+
		`if echo "%s  $c" | sha256sum -cs - 2>/dev/null; then cp "$c" %s; `+
		`else wget -q -O %s %s && echo %s | sha256sum -c - && { cp %s "$c.$$" && mv "$c.$$" "$c" || rm -f "$c.$$"; }; fi`,
		shQuote(path.Dir(to)), cachePath("fetch"), path.Join(cachePath("fetch"), sum),
		sum, shQuote(to),
		shQuote(to), shQuote(from), shQuote(sum+"  "+to), shQuote(to)), host)
}

// apkStep is apk(*packages, repositories=[]): Alpine's packages, or those
// of the repositories named, which the root keeps. The packages are kept
// in the cache too, for the next build: apk checks a package by the
// repository's signed index, and the index is read again each build.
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
	command.WriteString("mkdir -p " + cachePath("apk") + " && apk add --cache-dir " + cachePath("apk") + " --update-cache --")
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
