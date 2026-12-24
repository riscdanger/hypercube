package hypercube

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"

	"autonaut.tools/hypercube/internal/tool"
	"autonaut.tools/hypercube/manifold"
	"autonaut.tools/hypercube/plans"
)

// A schematic in Starlark is a file of schematics/, its name and cubeExt:
// one call of hyper9(), which says what the harness needs, and hypercube
// makes both of its plans from it. It is in place of a directory of plans.
//
// The file computes and no more: Starlark gives it no files, network,
// clock, or environment, and it ends within maxSteps.
//
// A project's own lines can be a Starlark file too, projectCubeFile, in
// place of its AGENTS.plan and build.plan: one call of hyper9(), with the
// same arguments, every one of them optional, but no credentials: a project
// gets none of the host's variables, and none of its secrets. What it says
// goes on the schematic's machine, and its build steps build the project's
// layer over the harness's, in the project.
//
// Either file can load() modules, files of hypercube's modulesDir, whose
// functions return layer()s for hyper9()'s layers: what a cube can say, but
// credentials, to go under what the file itself says. Each line is from
// the file that says it, a module's too.
const (
	cubeExt          = ".star"
	projectCubeFile  = "HYPER9.star"
	operatorCubeFile = "operator"
	maxSteps         = 1_000_000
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
	routes      []route       // what the machine reaches through MANIFOLD
	caches      []string      // the caches its file and its modules name, for a build to make
	mounts      []hostMount   // host directories the machine mounts
	port        int           // the port the machine's program listens on, or 0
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

// A hostMount is what mount() returns, for a cube's host directories: a host
// directory, and whether the machine may write it.
type hostMount struct {
	path  string // a host path, absolute or under ~
	write bool
	from  string // the file that names it
}

func (m hostMount) String() string        { return "mount(" + m.path + ")" }
func (m hostMount) Type() string          { return "mount" }
func (m hostMount) Freeze()               {}
func (m hostMount) Truth() starlark.Bool  { return true }
func (m hostMount) Hash() (uint32, error) { return 0, errors.New("unhashable type: mount") }

// mountPath returns p, a host path, cleaned: one absolute or under ~, and not
// the host's root or ~.
func mountPath(p string) (string, error) {
	if p == "" || strings.ContainsAny(p, "\x00\r\n:") {
		return "", fmt.Errorf("%q is no host path", p)
	}
	if p == "~" {
		return "", fmt.Errorf("%q is the host's home, which the machine's home already is", p)
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		clean := path.Clean(rest)
		if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
			return "", fmt.Errorf("%q is no path under the host's home", p)
		}
		return "~/" + clean, nil
	}
	clean := path.Clean(p)
	if !path.IsAbs(clean) {
		return "", fmt.Errorf("%q is no absolute host path, or ~/...", p)
	}
	if clean == "/" {
		return "", fmt.Errorf("%q is the host's root, which a cube does not mount", p)
	}
	return clean, nil
}

// mountFn is mount(path, write=False): a host directory for the machine, at
// its path under /home/cube when it is under the host's home, and at its own
// path read-only when it is not.
func mountFn(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var p string
	var write bool
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "path", &p, "write?", &write); err != nil {
		return nil, err
	}
	clean, err := mountPath(p)
	if err != nil {
		return nil, fmt.Errorf("mount: %w", err)
	}
	return hostMount{path: clean, write: write}, nil
}

// mountsOf returns the mounts the parts name, the later of a path in place of
// the earlier, each where it was first named.
func mountsOf(parts []*spec) []hostMount {
	at := map[string]int{}
	var mounts []hostMount
	for _, s := range parts {
		for _, m := range s.mounts {
			if i, ok := at[m.path]; ok {
				mounts[i] = m
				continue
			}
			at[m.path] = len(mounts)
			mounts = append(mounts, m)
		}
	}
	return mounts
}

// portOf returns the port the parts name, the last that names one.
func portOf(parts []*spec) int {
	port := 0
	for _, s := range parts {
		if s.port != 0 {
			port = s.port
		}
	}
	return port
}

// A route is what route() returns, for a cube's routes: a host the machine
// reaches through MANIFOLD, the gateway hypercube runs on the host beside
// the machine (package manifold), and what the gateway adds on the way.
// The machine is told the route's URL in the variables of env, and reaches
// the host by no other name, unless a cube's net has it too.
type route struct {
	name    string      // its path in the gateway
	to      *url.URL    // where its requests go
	env     [][2]string // the machine's variables: routeURL in a value is the route's URL, routeToken its secret's token
	headers []header    // set on each request, in the order the dict has them
	swaps   []swap      // where its secret goes in place of the token, in the order the dict has them
	from    string      // the file that calls route()
	build   bool        // whether a layer's build reaches it too
	net     []string    // extra hosts the machine and its builds reach when the route is made
}

func (r route) String() string        { return "route(" + r.name + ")" }
func (r route) Type() string          { return "route" }
func (r route) Freeze()               {}
func (r route) Truth() starlark.Bool  { return true }
func (r route) Hash() (uint32, error) { return 0, errors.New("unhashable type: route") }

// credentials returns the names of the host's variables the route's
// headers hold, which the machine never gets.
func (r route) credentials() []string {
	var names []string
	for _, h := range r.headers {
		if h.credential != "" {
			names = append(names, h.credential)
		}
	}
	return names
}

// secret returns the route's secret, the one its swaps name, or nil for a
// route with none.
func (r route) secret() *secret {
	if len(r.swaps) == 0 {
		return nil
	}
	return &r.swaps[0].secret
}

// routeURL, in a value of a route's env, is the route's URL as the machine
// reaches it, and routeToken the token the machine has in place of the
// route's secret.
const (
	routeURL   = "{url}"
	routeToken = "{token}"
)

// A swap is one header in which a route puts its secret, where a request
// has the secret's token after the secret's prefix.
type swap struct {
	header string
	secret secret
}

// A secret is what secret() returns, for a swap of a route: one the host
// keeps in gopass, by its name, what a header has before it, and what
// hypercube login tells the user who has yet to keep one. The machine has
// a token in its place: see machine.token.
type secret struct{ name, prefix, login string }

func (s secret) String() string        { return "secret(" + s.name + ")" }
func (s secret) Type() string          { return "secret" }
func (s secret) Freeze()               {}
func (s secret) Truth() starlark.Bool  { return true }
func (s secret) Hash() (uint32, error) { return 0, errors.New("unhashable type: secret") }

// secretFn is secret(name, prefix="", login=""): the secret the host
// keeps under name, for a swap of a route, with prefix before it, as in
// secret("claude", prefix = "Bearer "). login is a line for hypercube
// login to print: where the user gets one.
func secretFn(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name, prefix, login string
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "name", &name, "prefix?", &prefix, "login?", &login); err != nil {
		return nil, err
	}
	if !manifold.ValidName(name) {
		return nil, fmt.Errorf("secret: %q is no secret's name: a word, such as \"claude\"", name)
	}
	if strings.ContainsAny(prefix+login, "\r\n") {
		return nil, fmt.Errorf("secret: %s: its prefix or its login holds a newline", name)
	}
	return secret{name, prefix, login}, nil
}

// A header is one a route sets on each request: value, and after it the
// host's variable called credential, when it names one.
type header struct{ name, value, credential string }

// A credential is what credential() returns, for a header of a route: a
// variable of the host's, by its name, and what goes before its value.
type credential struct{ name, prefix string }

func (c credential) String() string        { return "credential(" + c.name + ")" }
func (c credential) Type() string          { return "credential" }
func (c credential) Freeze()               {}
func (c credential) Truth() starlark.Bool  { return true }
func (c credential) Hash() (uint32, error) { return 0, errors.New("unhashable type: credential") }

// routeFn is route(name, to, env={}, headers={}, swap={}, build=False,
// net=[]): requests to the route's URL go to to, an https URL, with headers
// set on them, and the secret of swap in the headers swap names, where they
// hold its token. build makes the route available to layer builds too, and
// net are other hosts the machine and its builds reach when the route is
// made.
func routeFn(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name, to string
	var env, headers, swaps *starlark.Dict
	var build bool
	var net *starlark.List
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "name", &name, "to", &to, "env?", &env, "headers?", &headers, "swap?", &swaps, "build?", &build, "net?", &net); err != nil {
		return nil, err
	}
	if !manifold.ValidName(name) {
		return nil, fmt.Errorf("route: %q is no route's name: a word, such as \"goproxy\"", name)
	}
	u, err := url.Parse(to)
	if err != nil {
		return nil, fmt.Errorf("route: %s: %w", name, err)
	}
	if u.Scheme != "https" {
		return nil, fmt.Errorf("route: %s: to is %q, not an https:// URL", name, to)
	}
	if err := manifold.ValidTarget(u); err != nil {
		return nil, fmt.Errorf("route: %s: to: %w", name, err)
	}
	r := route{name: name, to: u, from: thread.CallFrame(1).Pos.Filename(), build: build}
	if net != nil {
		if r.net, err = patterns("net", net); err != nil {
			return nil, fmt.Errorf("route: %s: %w", name, err)
		}
	}
	if env != nil {
		for _, item := range env.Items() {
			k, ok := starlark.AsString(item[0])
			v, ok2 := starlark.AsString(item[1])
			if !ok || !ok2 || !isEnvName(k) || strings.ContainsAny(v, "\r\n") {
				return nil, fmt.Errorf("route: %s: env: %s: %s is not a variable's name and a line of text", name, item[0], item[1])
			}
			r.env = append(r.env, [2]string{k, v})
		}
	}
	if headers != nil {
		for _, item := range headers.Items() {
			k, ok := starlark.AsString(item[0])
			if !ok {
				return nil, fmt.Errorf("route: %s: headers: %s is a %s, not a header's name", name, item[0], item[0].Type())
			}
			if err := manifold.ValidHeader(k); err != nil {
				return nil, fmt.Errorf("route: %s: headers: %w", name, err)
			}
			h := header{name: k}
			switch v := item[1].(type) {
			case starlark.String:
				h.value = string(v)
			case credential:
				h.value, h.credential = v.prefix, v.name
			default:
				return nil, fmt.Errorf("route: %s: headers: %s is a %s, not a string or a credential()", name, k, item[1].Type())
			}
			if strings.ContainsAny(h.value, "\r\n") {
				return nil, fmt.Errorf("route: %s: headers: %s holds a newline", name, k)
			}
			r.headers = append(r.headers, h)
		}
	}
	if swaps != nil {
		for _, item := range swaps.Items() {
			k, ok := starlark.AsString(item[0])
			if !ok {
				return nil, fmt.Errorf("route: %s: swap: %s is a %s, not a header's name", name, item[0], item[0].Type())
			}
			if err := manifold.ValidHeader(k); err != nil {
				return nil, fmt.Errorf("route: %s: swap: %w", name, err)
			}
			v, ok := item[1].(secret)
			if !ok {
				return nil, fmt.Errorf("route: %s: swap: %s is a %s, not a secret()", name, k, item[1].Type())
			}
			// One secret, so that routeToken is its token and no other's.
			if s := r.secret(); s != nil && s.name != v.name {
				return nil, fmt.Errorf("route: %s: swap: a route has one secret, and this one has %s and %s", name, s.name, v.name)
			}
			r.swaps = append(r.swaps, swap{k, v})
		}
	}
	if r.secret() == nil {
		for _, kv := range r.env {
			if strings.Contains(kv[1], routeToken) {
				return nil, fmt.Errorf("route: %s: env: %s has %s, the token of a secret, and the route has no swap that names one", name, kv[0], routeToken)
			}
		}
	}
	return r, nil
}

// credentialFn is credential(name, prefix=""): the host's variable called
// name, for a header of a route, with prefix before its value, as in
// credential("TOKEN", prefix = "Bearer "). The gateway reads it, on the
// host, and the machine never has it.
func credentialFn(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name, prefix string
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "name", &name, "prefix?", &prefix); err != nil {
		return nil, err
	}
	if !isEnvName(name) {
		return nil, fmt.Errorf("credential: %q is no variable's name", name)
	}
	return credential{name, prefix}, nil
}

// routesOf returns the routes the parts name, in their order, the later of
// a name in place of the earlier.
func routesOf(parts []*spec) []route {
	var routes []route
	at := map[string]int{}
	for _, s := range parts {
		for _, r := range s.routes {
			if i, ok := at[r.name]; ok {
				routes[i] = r
				continue
			}
			at[r.name] = len(routes)
			routes = append(routes, r)
		}
	}
	return routes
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
	src, err := os.ReadFile(filepath.Join(m.schematicDir(), m.name+cubeExt))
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
	m.evaluated, err = evalCube(m.name, src, m.modules(), m.schematicCwd())
	return m.evaluated, err
}

// projectCube returns the machine's project cube: the operator's, when one
// is set; else what the project's projectCubeFile says, or nil when it has
// none and its lines, if any, are plan files.
func (m *machine) projectCube() (*cube, error) {
	if m.projectEvaluated != nil {
		return m.projectEvaluated, nil
	}
	if m.operator != "" {
		var err error
		m.projectEvaluated, err = evalOperatorCube([]byte(m.operator), m.modules())
		return m.projectEvaluated, err
	}
	if m.ignoreProject {
		return nil, nil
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
// to load from and the directory its build runs in.
func evalCube(name string, src []byte, modules fs.FS, cwd ...string) (*cube, error) {
	file := cubeFile(name)
	dir := "./" + schematicsDir
	if len(cwd) > 0 && cwd[0] != "" {
		dir = cwd[0]
	}
	return evalStarlark(file, src, modules, cubeArgs, func(parts []*spec) (*cube, error) {
		return newCube(name, file, parts, dir)
	})
}

// evalProjectCube runs a project's projectCubeFile, with modules to load
// from.
func evalProjectCube(src []byte, modules fs.FS) (*cube, error) {
	return evalStarlark(projectCubeFile, src, modules, projectArgs, func(parts []*spec) (*cube, error) {
		return newProjectCube(projectCubeFile, parts)
	})
}

// evalOperatorCube runs an operator's trusted cube, in place of the project's.
// It may set the machine's values and mounts, but no build: an operator cube
// has no layer of its own.
func evalOperatorCube(src []byte, modules fs.FS) (*cube, error) {
	return evalStarlark(operatorCubeFile, src, modules, projectArgs, func(parts []*spec) (*cube, error) {
		c, err := newProjectCube(operatorCubeFile, parts)
		if err != nil {
			return nil, err
		}
		if c.layered {
			return nil, fmt.Errorf("%s: build is not allowed in an operator cube", operatorCubeFile)
		}
		return c, nil
	})
}

// predeclared returns what every file and module has: arch, the steps,
// route(), credential(), secret() and mount(), and layer(). A file has
// hyper9() too, and a module doesn't.
func predeclared() starlark.StringDict {
	return starlark.StringDict{
		"arch":       starlark.String(alpineRoots[runtime.GOARCH].arch),
		"layer":      starlark.NewBuiltin("layer", layerFn),
		"fetch":      starlark.NewBuiltin("fetch", fetchStep),
		"apk":        starlark.NewBuiltin("apk", apkStep),
		"sh":         starlark.NewBuiltin("sh", shStep),
		"cache":      starlark.NewBuiltin("cache", cacheFn),
		"route":      starlark.NewBuiltin("route", routeFn),
		"credential": starlark.NewBuiltin("credential", credentialFn),
		"secret":     starlark.NewBuiltin("secret", secretFn),
		"mount":      starlark.NewBuiltin("mount", mountFn),
	}
}

var starlarkOptions = &syntax.FileOptions{TopLevelControl: true}

// evalStarlark runs file, whose one call of hyper9(), with what it allows,
// plan turns into plans: from the parts of the call, its layers' and then
// its own.
func evalStarlark(file string, src []byte, modules fs.FS, allows allowed, plan func([]*spec) (*cube, error)) (*cube, error) {
	var made *cube
	define := func(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		if made != nil {
			return nil, errors.New("hyper9: called twice, and a file of cubes is one machine")
		}
		parts, err := parseSpec(b.Name(), file, args, kwargs, allows)
		if err != nil {
			return nil, err
		}
		made, err = plan(parts)
		return starlark.None, err
	}
	load := loader(modules)
	thread := &starlark.Thread{
		Name:  file,
		Print: func(_ *starlark.Thread, msg string) { fmt.Fprintln(os.Stderr, msg) },
		Load:  load,
	}
	thread.SetMaxExecutionSteps(maxSteps)
	caches := map[string]bool{}
	thread.SetLocal(cachesLocal, caches)
	globals := predeclared()
	for _, name := range preloadedModules {
		names, err := load(thread, name)
		if err != nil {
			return nil, err
		}
		for n, v := range names {
			if _, ok := globals[n]; !ok {
				globals[n] = v
			}
		}
	}
	globals["hyper9"] = starlark.NewBuiltin("hyper9", define)
	_, err := starlark.ExecFileOptions(starlarkOptions, thread, file, src, globals)
	if evalErr := (*starlark.EvalError)(nil); errors.As(err, &evalErr) {
		return nil, errors.New(evalErr.Backtrace())
	}
	if err != nil {
		return nil, err
	}
	if made == nil {
		return nil, fmt.Errorf("%s: no call of hyper9()", file)
	}
	made.caches = slices.Sorted(maps.Keys(caches))
	return made, nil
}

// A module's name is that of a file of modulesDir, and no path.
var moduleName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*\.star$`)

// preloadedModules are the standard helpers every schematic and project
// file has without a load: git, Go and the Forgejo route. Docker's hosts
// stay a module to load.
var preloadedModules = []string{"git.star", "go.star", "forgejo.star"}

// loader returns the load() of a file: a module of modules, by its name,
// run once however many times it is loaded. A module has what a file has
// but hyper9(), and can load other modules.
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
		src, err := fs.ReadFile(builtinModules, path.Join(modulesDir, module))
		if errors.Is(err, fs.ErrNotExist) && modules != nil {
			src, err = fs.ReadFile(modules, module)
		}
		if err != nil {
			return nil, fmt.Errorf("no module %s in %s/", module, modulesDir)
		}
		done[module] = nil
		thread := &starlark.Thread{Name: module, Print: parent.Print, Load: load}
		thread.SetMaxExecutionSteps(maxSteps)
		thread.SetLocal(cachesLocal, parent.Local(cachesLocal))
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

// layerFn is layer(): what hyper9() takes, every argument optional and no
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
	run         bool // has to give run, as a schematic's hyper9() does, or a layer of it
	credentials bool // can name credentials, as only a schematic can
}

var (
	cubeArgs    = allowed{run: true, credentials: true}
	projectArgs = allowed{}
	layerArgs   = allowed{}
)

// A spec is part of a cube: a call of hyper9() or of layer(), its arguments
// checked, and the file it is from.
type spec struct {
	from        string      // the file of the call
	run         []string    // the program, or none
	hosts       []string    // net, as patterns
	env         [][2]string // in the order the dict has them
	memory      string      // "" when not given
	pids        int         // 0 when not given
	cpus        int         // 0 when not given
	listen      bool        // listen: whether the machine may listen
	listenSet   bool        // listen was given, so false can replace true
	denyRead    []string    // deny_read: paths of the project, relative
	credentials []string    // the host's variables' names
	extra       string      // plan, its lines
	steps       []step      // build
	buildHosts  []string    // build_net, as patterns
	gitIdentity bool        // git_identity: the host's git user, passed
	readonly    []string    // readonly: paths of the project, cleaned
	routes      []route     // routes: what the machine reaches through MANIFOLD
	mounts      []hostMount // mounts: host directories the machine mounts
	port        int         // port: the port the machine's program listens on, or 0
}

// parseSpec reads a call of hyper9() or layer() in file: run, net, env,
// memory, pids, cpus, listen, credentials, deny_read, plan, build,
// build_net, git_identity, readonly, routes, layers, mounts and port.
// It returns the call's parts: each of its layers', in order, and then its
// own.
func parseSpec(fn, file string, args starlark.Tuple, kwargs []starlark.Tuple, allows allowed) ([]*spec, error) {
	var run, net, credentials, build, buildNet, ro, routes, layers *starlark.List
	var mounts, deny *starlark.List
	var env *starlark.Dict
	var memory, extra string
	var pids, cpus, listenValue starlark.Value
	var gitIdentity bool
	var portValue starlark.Value
	if len(args) > 0 {
		return nil, fmt.Errorf("%s: takes arguments by name only", fn)
	}
	if err := starlark.UnpackArgs(fn, args, kwargs, "run?", &run, "net?", &net, "env?", &env, "memory?", &memory,
		"pids?", &pids, "cpus?", &cpus, "listen?", &listenValue,
		"credentials?", &credentials, "plan?", &extra, "build?", &build, "build_net?", &buildNet,
		"git_identity?", &gitIdentity, "readonly?", &ro, "routes?", &routes, "layers?", &layers,
		"mounts?", &mounts, "deny_read?", &deny, "port?", &portValue); err != nil {
		return nil, err
	}
	s := &spec{from: file, memory: memory, extra: extra, gitIdentity: gitIdentity}
	var err error
	if pids != nil {
		if err := starlark.AsInt(pids, &s.pids); err != nil {
			return nil, fmt.Errorf("%s: pids: %v", fn, err)
		}
		if s.pids < 0 {
			return nil, fmt.Errorf("%s: pids: %d is negative", fn, s.pids)
		}
	}
	if cpus != nil {
		if err := starlark.AsInt(cpus, &s.cpus); err != nil {
			return nil, fmt.Errorf("%s: cpus: %v", fn, err)
		}
		if s.cpus < 0 {
			return nil, fmt.Errorf("%s: cpus: %d is negative", fn, s.cpus)
		}
	}
	if listenValue != nil {
		b, ok := listenValue.(starlark.Bool)
		if !ok {
			return nil, fmt.Errorf("%s: listen: %s is not a bool, such as True or False", fn, listenValue.Type())
		}
		s.listen, s.listenSet = bool(b), true
	}
	if portValue != nil {
		if err := starlark.AsInt(portValue, &s.port); err != nil {
			return nil, fmt.Errorf("%s: port: %v", fn, err)
		}
		if s.port < 1 || s.port > 65535 {
			return nil, fmt.Errorf("%s: port: %d is not a port, 1 to 65535", fn, s.port)
		}
	}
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
	if deny != nil {
		paths, err := stringList("deny_read", deny)
		if err != nil {
			return nil, err
		}
		for _, p := range paths {
			clean, err := denyReadPath(p)
			if err != nil {
				return nil, fmt.Errorf("%s: deny_read: %w", fn, err)
			}
			s.denyRead = append(s.denyRead, clean)
		}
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
	if routes != nil {
		for i := range routes.Len() {
			r, ok := routes.Index(i).(route)
			if !ok {
				return nil, fmt.Errorf("%s: routes: %s is a %s, not a route()", fn, routes.Index(i), routes.Index(i).Type())
			}
			if names := r.credentials(); len(names) > 0 && !allows.credentials {
				return nil, fmt.Errorf("%s: routes: %s: only a schematic names the host's variables, and credential(%q) is one", fn, r.name, names[0])
			}
			if s := r.secret(); s != nil && !allows.credentials {
				return nil, fmt.Errorf("%s: routes: %s: only a schematic names the host's secrets, and secret(%q) is one", fn, r.name, s.name)
			}
			s.routes = append(s.routes, r)
		}
	}
	if mounts != nil {
		for i := range mounts.Len() {
			m, ok := mounts.Index(i).(hostMount)
			if !ok {
				return nil, fmt.Errorf("%s: mounts: %s is a %s, not a mount()", fn, mounts.Index(i), mounts.Index(i).Type())
			}
			m.from = file
			s.mounts = append(s.mounts, m)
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
	for _, hidden := range []string{".env", dataDir, formerDataDir} {
		if clean == hidden || strings.HasPrefix(clean, hidden+"/") {
			return "", fmt.Errorf("%q is hypercube's to hide or keep", p)
		}
	}
	return clean, nil
}

// denyReadPath returns p, a path of the project, cleaned: one within it.
// Unlike a readonly path, it may name what hypercube already hides.
func denyReadPath(p string) (string, error) {
	clean := path.Clean(p)
	switch {
	case p == "" || strings.ContainsAny(p, "\x00\r\n"):
		return "", fmt.Errorf("%q is no path", p)
	case path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../"):
		return "", fmt.Errorf("%q is no path within the project", p)
	}
	return clean, nil
}

// reaches reports whether a part names a host or a route: whether the
// machine has a network.
func reaches(parts []*spec) bool {
	return slices.ContainsFunc(parts, func(s *spec) bool { return len(s.hosts) > 0 || len(s.routes) > 0 }) || listenOf(parts)
}

// listenOf returns the last explicit listen among the parts.
func listenOf(parts []*spec) bool {
	listen := false
	for _, s := range parts {
		if s.listenSet {
			listen = s.listen
		}
	}
	return listen
}

// network returns p with the machine's network: disabled, when no part
// names a host or a route and no part asks to listen, and else the hosts
// alone, each from the first part to name it, with what musl needs to
// look their names up. A route's line is the gateway's port, which
// machine.routed adds when there is a gateway. An explicit listen enables
// listeners, and with no netallow line it reaches every host.
func network(p plans.Builder, parts []*spec) plans.Builder {
	listen := listenOf(parts)
	reachesHost := slices.ContainsFunc(parts, func(s *spec) bool { return len(s.hosts) > 0 || len(s.routes) > 0 })
	if !reachesHost && !listen {
		// Outbound with no netallow line is every host.
		return p.Net("disable")
	}
	mode := "outbound"
	if listen {
		mode = "enable"
	}
	p = p.Net(mode)
	if !reachesHost {
		return p
	}
	// musl finds the machine's address families by connecting a UDP
	// socket to port 65535 of each loopback, which sends nothing.
	// Refused, a name's lookup fails.
	p = p.NetAllow("udp!127.0.0.1!65535", "udp!::1!65535")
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
		if s.pids > 0 {
			p = p.Line("pids", strconv.Itoa(s.pids))
		}
		if s.cpus > 0 {
			p = p.Line("cpus", strconv.Itoa(s.cpus))
		}
		for _, kv := range s.env {
			p = p.Env(kv[0], kv[1])
		}
		for _, d := range s.denyRead {
			p = p.DenyRead("./" + d)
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
func newCube(name, file string, parts []*spec, cwd string) (*cube, error) {
	c := &cube{layered: true, readonly: readonlyPaths(parts), routes: routesOf(parts), mounts: mountsOf(parts), port: portOf(parts)}
	for _, s := range parts {
		c.credentials = append(c.credentials, s.credentials...)
		c.gitIdentity = c.gitIdentity || s.gitIdentity
	}
	// A variable is the machine's or the gateway's, and not both: passed,
	// it would be in the machine a route keeps it from.
	for _, r := range c.routes {
		for _, n := range r.credentials() {
			if slices.Contains(c.credentials, n) {
				return nil, fmt.Errorf("%s: %s is a credential the machine gets, and one the route %s keeps from it: it is one or the other", file, n, r.name)
			}
		}
	}

	// The machine. Its root is Alpine and the harness's layer, read-only,
	// under a layer in memory that ends with it. The machine's home is the
	// project's, mounted beside the root and bound in at homeAt: mounted in
	// the root, its writes would go to the layer in memory. The empty tree
	// gives the bind a name in the root.
	base, harness := sharedRoots+baseDir, sharedRoots+path.Join(name, layerDir)
	p := plans.New().From(added).
		Dir(base, "#L", plans.RO).
		Dir(harness, "#L", plans.RO).
		Tmp("#L", plans.Up).
		Dir(sharedEmpty, "#L"+homeAt, plans.RO).
		Dir("./"+path.Join(dataDir, name, homeDir), "/mnt/home", plans.RW).
		Bind("/mnt/home", "#L"+homeAt, "c").
		Cwd(".", plans.RW).
		DenyRead("./.env").
		Env("HOME", homeAt).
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
	// root, with the tools under it. Of the host it reaches schematics/,
	// read-only, and the cache, mounted beside the root and bound in, as
	// the home is.
	b := plans.New().From(added).
		Dir(base, "#L", plans.RO).
		Dir(sharedRoots+toolsDir, "#L", plans.RO).
		Dir(harness, "#L", plans.Up).
		Cwd(cwd, plans.RO).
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
	c := &cube{readonly: readonlyPaths(parts), routes: routesOf(parts), mounts: mountsOf(parts), port: portOf(parts)}
	p := plans.New().From(file)
	for _, s := range parts {
		c.layered = c.layered || len(s.steps) > 0
		c.gitIdentity = c.gitIdentity || s.gitIdentity
	}
	if reaches(parts) {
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

// cachesLocal is where a thread has the caches named so far, a file's and
// those of the modules it loads in one: cacheFn adds to them, and
// evalStarlark gives them to the cube.
const cachesLocal = "caches"

// cacheFn is cache(name): where a build step keeps the downloads of its
// kind for the next build, in every project. It is shared: a build checks
// what it takes from one, as fetch() does by its hash. The directory is
// there for the step: the cube has the name, and prepareBuild makes it.
func cacheFn(thread *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "name", &name); err != nil {
		return nil, err
	}
	if !cacheName.MatchString(name) {
		return nil, fmt.Errorf("cache: %q is no cache's name: a word, such as \"gems\"", name)
	}
	if caches, ok := thread.Local(cachesLocal).(map[string]bool); ok {
		caches[name] = true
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
	// which the cache keeps: see tool.Fetch.
	return newStep(b, fmt.Sprintf("%s fetch -cache %s %s %s %s",
		tool.Path, cachePath("fetch"), shQuote(from), shQuote(to), sum), host)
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
