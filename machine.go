// Package hypercube builds and runs h9 machines for coding harnesses, one
// machine to a harness, on the project it is run in.
//
// A schematic is a harness's machine as h9 plans: the one the harness runs
// in, its Linux root, the files it reaches, its network, and what it runs,
// and the one that installs the harness in a layer of that root. It is a
// Starlark file of schematics/, NAME.star, which this package makes the two
// plans from (cube.go), or a directory there of the plans themselves,
// AGENTS.plan and build.plan.
//
// A project is the directory the program is run in, the one a machine
// works on. Its HYPER9.star (cube.go), or else its AGENTS.plan, is lines
// on top of the schematic's, and that file's build steps, or else its
// build.plan, build a layer of its own on the harness's. This package
// builds the roots (build.go), puts the plans together (package plans), and
// starts h9 on them. Its Command is the program, cmd/hypercube.
package hypercube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"autonaut.tools/hypercube/internal/tool"
	"autonaut.tools/hypercube/manifold"
	"autonaut.tools/hypercube/plans"
)

const (
	schematicsDir   = "schematics"
	schematicsEnv   = "HYPERCUBE_SCHEMATICS" // another schematics directory to search
	modulesDir      = "modules"              // the Starlark a schematic or a project loads
	planFile        = "AGENTS.plan"          // a schematic's machine, and what a project adds to it
	buildPlanFile   = "build.plan"           // the machine that builds a layer, and what a project adds to its own
	credentialsFile = "credentials"          // the host's variables a schematic's machine gets

	// The Linux roots. Those every project shares are in the vm/ of the
	// user's dataDir, ~/.h9/cube: baseDir, for every machine, and under
	// each schematic's name layerDir, its harness. A schematic's plan names
	// them as sharedRoots does, and hypercube puts the real path in. In a
	// project's dataDir, .h9, under each schematic's name: what its machine
	// keeps there.
	dataDir       = ".h9"
	formerDataDir = ".hypercube"
	userDataName  = "cube"
	userDataDir   = dataDir + "/" + userDataName
	sharedDir     = "vm"
	sharedRoots   = "~/" + userDataDir + "/" + sharedDir + "/"
	baseDir       = "alpine"
	layerDir      = "layer"         // the harness, installed by the schematic's build.plan
	stampFile     = "built"         // made when a build of layerDir ends well
	projectDir    = "project"       // the project's layer, built by its HYPER9.star or build.plan
	projectStamp  = "project.built" // what projectDir was built from
	imageFile     = "image.json"    // the image's Alpine pin and layer plan hashes

	// The downloads a build keeps for the next, in the user's dataDir:
	// cacheDir, which every machine that builds a layer mounts at
	// cacheMount, and no other. A plan names it as sharedCache does. Each
	// cache is a directory of it, and what is in one is checked when it is
	// used: a project's build can write it.
	cacheDir = "cache"

	// toolsDir, in the user's sharedDir, is a layer every build's root has,
	// read-only: cubetool, which hypercube builds for the machines' Linux.
	// A plan names it as sharedRoots does.
	toolsDir    = "tools"
	cacheMount  = "/srv"
	sharedCache = "~/" + userDataDir + "/" + cacheDir
	homeDir     = "home" // the project's directory of the machine's home
	homeAt      = "/home/cube"
	homeMount   = "/mnt/home"
	// emptyDir, in the user's dataDir, is the empty tree the machine's
	// home is hung under in #L, which needs a name there for the bind.
	emptyDir    = "empty"
	sharedEmpty = "~/" + userDataDir + "/" + emptyDir

	// added is what a line of a plan is from when no file holds it.
	added = "hypercube"
)

// formerNames maps a project home's old schematic name to its plain one;
// prepare moves the home. formerDataDir is where project homes were before
// they moved to dataDir.
var formerNames = map[string]string{
	"claude": "claude9",
	"dsh":    "ds9",
	"pi":     "pi9",
}

// userDataAt returns the user's dataDir under home: ~/.h9/cube.
func userDataAt(home string) string {
	return filepath.Join(home, filepath.FromSlash(userDataDir))
}

// h9Binary returns the h9 to run: $H9, else h9 on $PATH.
func h9Binary() (string, error) {
	path, err := exec.LookPath(cmp.Or(os.Getenv("H9"), "h9"))
	if err != nil {
		return "", fmt.Errorf("no h9 (%w): build https://github.com/progrium/hyper9 and set $H9 to its zig-out/bin/h9", err)
	}
	return path, nil
}

// topDir returns hypercube's directory, the one that holds schematics/:
// $HYPERCUBE, else the nearest at or above the program's own file, where go
// build leaves it and where a link to it leads, else the nearest at or
// above the working directory, as under go run.
func topDir() (string, error) {
	if dir := os.Getenv("HYPERCUBE"); dir != "" {
		if !isDir(filepath.Join(dir, schematicsDir)) {
			return "", fmt.Errorf("$HYPERCUBE is %s, which has no %s/", dir, schematicsDir)
		}
		return filepath.Abs(dir)
	}
	var from []string
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			from = append(from, filepath.Dir(exe))
		}
	}
	if dir, err := os.Getwd(); err == nil {
		from = append(from, dir)
	}
	for _, dir := range from {
		for {
			if isDir(filepath.Join(dir, schematicsDir)) {
				return dir, nil
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	return "", fmt.Errorf("no %s/ at or above this program or the working directory: set $HYPERCUBE to hypercube's directory", schematicsDir)
}

func isDir(name string) bool {
	info, err := os.Stat(name)
	return err == nil && info.IsDir()
}

// schematicsIn returns the names of the schematics in dir, in order: each
// NAME.star, and each directory there with an AGENTS.plan.
func schematicsIn(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), cubeExt); ok && name != "" && !e.IsDir() {
			names = append(names, name)
		} else if _, err := os.Stat(filepath.Join(dir, e.Name(), planFile)); err == nil {
			names = append(names, e.Name())
		}
	}
	// A name can be there twice, as both, which cube refuses.
	slices.Sort(names)
	return slices.Compact(names), nil
}

// schematics returns the names of the schematics in top, in order: each
// NAME.star of schematics/, and each directory there with an AGENTS.plan.
func schematics(top string) ([]string, error) {
	return schematicsIn(filepath.Join(top, schematicsDir))
}

// schematicDirs returns the directories of schematics to search: top's,
// and the one $HYPERCUBE_SCHEMATICS names, when set.
func schematicDirs(top string) ([]string, error) {
	dirs := []string{filepath.Join(top, schematicsDir)}
	extra := os.Getenv(schematicsEnv)
	if extra == "" {
		return dirs, nil
	}
	dir, err := filepath.Abs(extra)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("%s is %s: %w", schematicsEnv, dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s is %s, which is not a directory", schematicsEnv, dir)
	}
	if filepath.Clean(dir) != filepath.Clean(dirs[0]) {
		dirs = append(dirs, dir)
	}
	return dirs, nil
}

// isSchematic reports whether dir has a schematic called name.
func isSchematic(dir, name string) bool {
	if info, err := os.Stat(filepath.Join(dir, name+cubeExt)); err == nil && !info.IsDir() {
		return true
	}
	_, err := os.Stat(filepath.Join(dir, name, planFile))
	return err == nil
}

// checkSchematicName reports whether name can be a schematic's name.
func checkSchematicName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("%q is not a schematic's name", name)
	}
	// A schematic's roots are in the directory of sharedDir by its name.
	if name == baseDir {
		return fmt.Errorf("no schematic can be named %q: %s%s is the Linux root they share", name, sharedRoots, baseDir)
	}
	if name == userDataName {
		// A project in the home directory has this for its own.
		return fmt.Errorf("no schematic can be named %q: ~/%s is the user's data directory", name, userDataDir)
	}
	return nil
}

// findSchematic returns the directory that holds the schematic called name:
// top's schematics/, or the one $HYPERCUBE_SCHEMATICS names.
func findSchematic(top, name string) (string, error) {
	if err := checkSchematicName(name); err != nil {
		return "", err
	}
	dirs, err := schematicDirs(top)
	if err != nil {
		return "", err
	}
	var found, names []string
	for _, dir := range dirs {
		if isSchematic(dir, name) {
			found = append(found, dir)
		}
		list, err := schematicsIn(dir)
		if err != nil {
			return "", err
		}
		names = append(names, list...)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		if len(dirs) == 1 {
			return "", fmt.Errorf("no schematic %q: %s/ has %s", name, schematicsDir, strings.Join(names, ", "))
		}
		return "", fmt.Errorf("no schematic %q: %s/ and %s have %s", name, schematicsDir, dirs[1], strings.Join(names, ", "))
	default:
		return "", fmt.Errorf("schematic %q is in both %s and %s", name, found[0], found[1])
	}
}

// checkSchematic reports whether name is a schematic.
func checkSchematic(top, name string) error {
	_, err := findSchematic(top, name)
	return err
}

// A machine is h9 on the plans of a schematic, for a project.
type machine struct {
	h9 string // the h9 binary
	// top is hypercube's directory: it holds schematics/ and modules/.
	top string
	// schematics is where this machine's schematic is: top/schematics, or
	// the directory $HYPERCUBE_SCHEMATICS names for it.
	schematics string
	// src holds hypercube's Go sources, which build cubetool: top, when "".
	src string
	// data is the user's dataDir, ~/.h9/cube: in its sharedDir, the
	// roots every project's machines share.
	data string
	// dir is the project, the directory the machine works on. h9 runs in
	// it, since h9 resolves a plan's relative paths from its working
	// directory, and what a machine keeps of the project is in its dataDir.
	dir string
	// hostHome is the host's home directory, which a host path under it is
	// named by under homeAt.
	hostHome       string
	name           string              // the schematic, one of top's schematics/
	edit           bool                // whether the machine can change what it is made from: see guarded
	listenPort     int                 // the port --net-listen gives, over the cube's, or 0
	env            func(string) string // the host's environment
	gitConfig      func(string) string // a setting of the host's git: hostGitConfig when nil
	stdin          io.Reader
	stdout, stderr io.Writer
	// operator is the operator's cube, in place of the project's, and
	// ignoreProject reads none of the project's cubes.
	operator      string
	ignoreProject bool

	evaluated        *cube // the schematic's cubeFile, once cube has run it
	projectEvaluated *cube // the project's projectCubeFile, once projectCube has run it

	// gateway is MANIFOLD, from when serve starts it for the machine's
	// routes to when the machine ends. upstream is how it reaches a
	// route's host, for a test: its own way, when nil.
	gateway  *manifold.Gateway
	upstream http.RoundTripper

	// gopass is the gopass binary, which keeps the routes' secrets, or ""
	// on a host with none: see secrets.go. listed and shown are what it
	// has said of an entry, which it is asked once.
	gopass string
	listed map[string]bool
	shown  map[string]kept
}

// schematicDir returns the directory of the schematics this machine reads.
func (m *machine) schematicDir() string {
	if m.schematics != "" {
		return m.schematics
	}
	return filepath.Join(m.top, schematicsDir)
}

// schematicCwd returns the directory the schematic's build runs in: the
// host path of its schematics directory.
func (m *machine) schematicCwd() string {
	dir := m.schematicDir()
	if filepath.Clean(dir) == filepath.Clean(filepath.Join(m.top, schematicsDir)) {
		return "./" + schematicsDir
	}
	return dir
}

// file returns the path of a file of a schematic that is a directory.
func (m *machine) file(name string) string {
	return filepath.Join(m.schematicDir(), m.name, name)
}

// shared returns the path of an entry of the user's sharedDir: a root
// every project's machines share, or what goes with one.
func (m *machine) shared(elem ...string) string {
	return filepath.Join(append([]string{m.data, sharedDir}, elem...)...)
}

// cache returns the path of the user's cacheDir.
func (m *machine) cache() string {
	return filepath.Join(m.data, cacheDir)
}

// empty returns the directory the empty tree a home is hung under comes
// from.
func (m *machine) empty() string {
	return filepath.Join(m.data, emptyDir)
}

// A hostDir is a host directory of a machine's path mapping: where it is on
// the host, where it is in the machine, and whether the machine can write it.
type hostDir struct {
	from   string // the file that names it, hypercube for the project
	host   string // the host path, absolute
	guest  string // its path in the machine
	inside bool   // under the host's home
	write  bool
}

// cubeMounts returns the host directories the schematic and project cubes
// mount.
func (m *machine) cubeMounts() ([]hostMount, error) {
	cube, err := m.cube()
	if err != nil {
		return nil, err
	}
	own, err := m.projectCube()
	if err != nil {
		return nil, err
	}
	var mounts []hostMount
	if cube != nil {
		mounts = append(mounts, cube.mounts...)
	}
	if own != nil {
		mounts = append(mounts, own.mounts...)
	}
	return mounts, nil
}

// hostTarget returns p as an absolute host path, where it is in the machine,
// and whether it is under the host's home. A host path under the home is at
// homeAt plus its home-relative path; any other is at its host path.
func (m *machine) hostTarget(p string) (host, guest string, inside bool, err error) {
	if m.hostHome == "" {
		return "", "", false, errors.New("host paths need the host's home directory")
	}
	if p == "~" {
		p = m.hostHome
	} else if rest, ok := strings.CutPrefix(p, "~/"); ok {
		p = filepath.Join(m.hostHome, filepath.FromSlash(rest))
	}
	if !filepath.IsAbs(p) {
		return "", "", false, fmt.Errorf("%s is no absolute host path", p)
	}
	p = filepath.Clean(p)
	if strings.ContainsAny(p, ":\x00\r\n") {
		return "", "", false, fmt.Errorf("%s is not a path a plan's mount can name", p)
	}
	home := filepath.Clean(m.hostHome)
	if !filepath.IsAbs(home) {
		return "", "", false, fmt.Errorf("%s is no absolute host home", m.hostHome)
	}
	if p == home {
		return "", "", false, fmt.Errorf("%s is the host's home, which the machine's home already is", p)
	}
	rel, err := filepath.Rel(home, p)
	if err != nil {
		return "", "", false, err
	}
	if rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return p, path.Join(homeAt, filepath.ToSlash(rel)), true, nil
	}
	guest = filepath.ToSlash(p)
	if guest == "/" || guest == "/tmp" || guest == path.Dir(homeAt) || strings.HasPrefix(guest, path.Dir(homeAt)+"/") {
		return "", "", false, fmt.Errorf("%s would overlap the machine's own paths", p)
	}
	return p, guest, false, nil
}

// hostMounts returns the machine's host-path mounts: the project's, then
// the cubes' mounts, the later of a host path in place of the earlier.
// project is the project's entry, nil when the host's home is not known.
func (m *machine) hostMounts(projectAccess string) (dirs []hostDir, project *hostDir, err error) {
	mounts, err := m.cubeMounts()
	if err != nil {
		return nil, nil, err
	}
	if m.hostHome == "" {
		if len(mounts) > 0 {
			return nil, nil, errors.New("host paths need the host's home directory")
		}
		return nil, nil, nil
	}
	at := map[string]int{}
	host, guest, inside, err := m.hostTarget(m.dir)
	if err != nil {
		return nil, nil, err
	}
	access := plans.RO
	if inside && projectAccess != plans.RO {
		access = plans.RW
	}
	d := hostDir{from: added, host: host, guest: guest, inside: inside, write: access == plans.RW}
	dirs = append(dirs, d)
	at[host] = 0
	project = &d
	for _, hm := range mounts {
		host, guest, inside, err := m.hostTarget(hm.path)
		if err != nil {
			return nil, nil, fmt.Errorf("mount %s: %w", hm.path, err)
		}
		if host == project.host {
			continue
		}
		access := plans.RO
		if inside && hm.write {
			access = plans.RW
		}
		d := hostDir{from: hm.from, host: host, guest: guest, inside: inside, write: access == plans.RW}
		if i, ok := at[host]; ok {
			dirs[i] = d
			continue
		}
		at[host] = len(dirs)
		dirs = append(dirs, d)
	}
	return dirs, project, nil
}

// hostPlan returns p with the machine's host directories mounted: under the
// home at /mnt/home/REL, which the home bind puts at homeAt/REL, or, outside
// the home, at their own host paths through a read-only bind from a tree
// beside the root, with a read-only empty tree at each ancestor Linux needs
// to reach them. A path under /tmp is on h9's own /tmp.
func (m *machine) hostPlan(p plans.Builder, dirs []hostDir) plans.Builder {
	var in, out []hostDir
	for _, d := range dirs {
		if d.inside {
			in = append(in, d)
		} else {
			out = append(out, d)
		}
	}
	depth := func(s string) int { return strings.Count(s, "/") }
	slices.SortFunc(in, func(a, b hostDir) int {
		if c := cmp.Compare(depth(a.guest), depth(b.guest)); c != 0 {
			return c
		}
		return cmp.Compare(a.guest, b.guest)
	})
	slices.SortFunc(out, func(a, b hostDir) int {
		if c := cmp.Compare(depth(a.guest), depth(b.guest)); c != 0 {
			return c
		}
		return cmp.Compare(a.guest, b.guest)
	})
	mp := plans.New()
	for _, d := range in {
		rel := strings.TrimPrefix(d.guest, homeAt+"/")
		access := plans.RO
		if d.write {
			access = plans.RW
		}
		mp = mp.From(d.from).Dir(d.host, path.Join(homeMount, rel), access)
	}
	ancestors := map[string]bool{}
	tmpAncestors := map[string]bool{}
	for _, d := range out {
		if underTmp(d.guest) {
			for a := d.guest; a != "/tmp" && a != "/" && a != "."; a = path.Dir(a) {
				tmpAncestors[a] = true
			}
			continue
		}
		for a := d.guest; a != "/" && a != "."; a = path.Dir(a) {
			ancestors[a] = true
		}
	}
	anc := make([]string, 0, len(ancestors))
	for a := range ancestors {
		anc = append(anc, a)
	}
	slices.SortFunc(anc, func(a, b string) int {
		if c := cmp.Compare(depth(a), depth(b)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	for _, a := range anc {
		mp = mp.From(added).Dir(m.empty(), "#L"+a, plans.RO)
	}
	anc = make([]string, 0, len(tmpAncestors))
	for a := range tmpAncestors {
		anc = append(anc, a)
	}
	slices.SortFunc(anc, func(a, b string) int {
		if c := cmp.Compare(depth(a), depth(b)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	for _, a := range anc {
		mp = mp.From(added).Dir(m.empty(), a, plans.RO)
	}
	for i, d := range out {
		src := "/mnt/hcube" + strconv.Itoa(i)
		mp = mp.From(d.from).Dir(d.host, src, plans.RO)
		at := "#L" + d.guest
		if underTmp(d.guest) {
			at = d.guest
		}
		mp = mp.From(d.from).Bind(src, at, "")
	}
	return p.Layer(mp)
}

// underTmp reports whether p is under the guest's /tmp, which h9 mounts
// over #L/tmp.
func underTmp(p string) bool {
	return p == "/tmp" || strings.HasPrefix(p, "/tmp/")
}

// cwdAccess returns the access of the plan's cwd line, or read-write when
// there is none.
func cwdAccess(p plans.Builder) string {
	access := plans.RW
	for _, l := range p.Lines() {
		if len(l.Words) > 0 && l.Words[0] == "cwd" {
			if len(l.Words) > 2 {
				access = l.Words[2]
			} else {
				access = plans.RW
			}
		}
	}
	if access != plans.RO {
		access = plans.RW
	}
	return access
}

// roCwd makes the plan's cwd read-only.
func roCwd(p plans.Builder) plans.Builder {
	return p.Map(func(l plans.Line) plans.Line {
		if len(l.Words) == 0 || l.Words[0] != "cwd" {
			return l
		}
		l.Words = slices.Clone(l.Words)
		if len(l.Words) > 2 {
			l.Words[2] = plans.RO
		} else {
			l.Words = append(l.Words, plans.RO)
		}
		return l
	})
}

// wrapCwd returns prog after cd, in the machine, to dir. h9 starts every
// run program at /mnt/term/cwd, so this is how a machine starts the harness
// at the project's own path.
func wrapCwd(dir string, prog []string) []string {
	return append([]string{"/bin/sh", "-c", `cd "$1" && shift && exec "$@"`, "sh", dir}, prog...)
}

// wrapRun returns p with its run line cd'd to dir.
func wrapRun(p plans.Builder, dir string) plans.Builder {
	var run []string
	for _, l := range p.Lines() {
		if len(l.Words) > 1 && l.Words[0] == "run" {
			run = l.Words[1:]
		}
	}
	if len(run) == 0 {
		return p
	}
	return p.From(added + ", host paths").Run(wrapCwd(dir, run)...)
}

// prepareBuild makes what a machine that builds a layer mounts of the
// user's dataDir: the cache, when there is none, and the tools, built. In
// the cache it makes the directory of each cache c names, the cube whose
// layer is to be built, so that a step finds what cache() returned. c is
// nil for plan files, which name none, and for a plan that is printed.
func (m *machine) prepareBuild(ctx context.Context, c *cube) error {
	if err := os.MkdirAll(m.cache(), 0o755); err != nil {
		return err
	}
	if c != nil {
		for _, name := range c.caches {
			if err := os.MkdirAll(filepath.Join(m.cache(), name), 0o755); err != nil {
				return err
			}
		}
	}
	return m.buildTools(ctx)
}

// buildTools builds cubetool for the machines' Linux, in the user's
// toolsDir, where no machine can change it. Go builds it from hypercube's
// sources, with the go on the host's $PATH, and again when they have
// changed. It is written beside, and renamed: a build that fails leaves
// the one there was.
func (m *machine) buildTools(ctx context.Context) error {
	bin := m.shared(toolsDir, filepath.FromSlash(strings.TrimPrefix(tool.Path, "/")))
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		return err
	}
	src := cmp.Or(m.src, m.top)
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", bin+".new", "./cmd/"+tool.Name)
	cmd.Dir = src
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+runtime.GOARCH, "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("building %s for the machines, from %s: %w\n%s", tool.Name, src, err, out)
	}
	return os.Rename(bin+".new", bin)
}

// vm returns the path of one of the entries the schematic's machine keeps
// for the project, in the project's dataDir.
func (m *machine) vm(name string) string {
	return filepath.Join(m.dir, dataDir, m.name, name)
}

// kept returns vm's path as a plan names it: from the project.
func (m *machine) kept(name string) string {
	return "./" + path.Join(dataDir, m.name, name)
}

// h9Command returns h9 with args, running in dir.
func (m *machine) h9Command(ctx context.Context, dir string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.h9, args...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = m.stdin, m.stdout, m.stderr
	return cmd
}

// planned returns h9 on plan, with args after it, running in dir.
//
// h9 reads the plan from a pipe: it is no file, and it may hold a
// credential, which would show in ps as a flag. The pipe is the command's
// only ExtraFile, for the caller to close.
func (m *machine) planned(ctx context.Context, dir string, plan plans.Builder, args ...string) (*exec.Cmd, error) {
	text, err := plan.ToPlan()
	if err != nil {
		return nil, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	go func() {
		defer w.Close()
		io.WriteString(w, text)
	}()
	cmd := m.h9Command(ctx, dir, append([]string{"--plan", "/dev/fd/3"}, args...)...)
	cmd.ExtraFiles = []*os.File{r}
	return cmd, nil
}

// finish runs cmd to its end, and closes the pipe planned gave it.
func finish(cmd *exec.Cmd) error {
	for _, f := range cmd.ExtraFiles {
		defer f.Close()
	}
	return cmd.Run()
}

// program returns h9's arguments for prog, which runs in place of a
// plan's run line when there is one.
func program(prog []string) []string {
	if len(prog) == 0 {
		return nil
	}
	return append([]string{"--"}, prog...)
}

// readPlan returns the plan in a file, its lines from name. A file that
// isn't there is an empty plan and fs.ErrNotExist.
func readPlan(file, name string) (plans.Builder, error) {
	text, err := os.ReadFile(file)
	if err != nil {
		return plans.Builder{}, err
	}
	return plans.Parse(name, string(text))
}

// The host's variables every machine gets, when they are set: the
// terminal's. h9 imports nothing of the host's environment by itself.
var passed = []string{"TERM", "COLORTERM"}

// harnessPlan returns the schematic's own plan of its machine: what its
// cubeFile makes, else its AGENTS.plan.
func (m *machine) harnessPlan() (plans.Builder, error) {
	c, err := m.cube()
	if err != nil {
		return plans.Builder{}, err
	}
	if c != nil {
		return c.machine, nil
	}
	return readPlan(m.file(planFile), path.Join(schematicsDir, m.name, planFile))
}

// buildPlan returns the plan of the machine that builds the schematic's
// layer: what its cubeFile makes, else its build.plan, with the shared
// roots named where they are. Its other paths are from hypercube's
// directory.
func (m *machine) buildPlan() (plans.Builder, error) {
	c, err := m.cube()
	if err != nil {
		return plans.Builder{}, err
	}
	var p plans.Builder
	if c != nil {
		if p, err = m.rooted(c.build); err != nil {
			return p, err
		}
	} else {
		if p, err = readPlan(m.file(buildPlanFile), path.Join(schematicsDir, m.name, buildPlanFile)); err != nil {
			return p, err
		}
		if p, err = m.rooted(p); err != nil {
			return p, err
		}
	}
	return m.routedBuild(p)
}

// plan returns the machine's plan, a layer at a time: the schematic's
// own; the project's layer of the root, when it has one; the project's
// lines; and what no file can say, the guards, the gateway of its routes,
// the port, the terminal's variables and, with secrets, the credentials.
func (m *machine) plan(secrets bool) (plans.Builder, error) {
	p, err := m.harnessPlan()
	if err != nil {
		return p, err
	}
	if p, err = m.rooted(p); err != nil {
		return p, err
	}
	p = p.From(added)
	if wants, _, _, err := m.projectWants(); err != nil {
		return p, err
	} else if wants != "" {
		// After the harness's layer, so over it.
		p = p.Dir(m.kept(projectDir), "#L", plans.RO)
	}
	own, err := m.projectLines()
	if err != nil {
		return p, err
	}
	dirs, project, err := m.hostMounts(cwdAccess(p.Layer(own)))
	if err != nil {
		return p, err
	}
	p = m.hostPlan(p, dirs)
	if p, err = m.guarded(p.Layer(own).From(added)); err != nil {
		return p, err
	}
	if p, err = m.hidden(p); err != nil {
		return p, err
	}
	if p, err = m.routed(p); err != nil {
		return p, err
	}
	port, err := m.port()
	if err != nil {
		return p, err
	}
	if port != 0 {
		// A port enables listeners, which h9 cannot fence by port. Keep
		// connects on an allowlist, with the loopback lookups musl needs.
		from := added + ", port"
		if m.listenPort != 0 {
			from = added + ", net-listen"
		}
		p = p.From(from).Net("enable").Env("PORT", strconv.Itoa(port))
		if !hasNetAllow(p) {
			p = p.NetAllow("udp!127.0.0.1!65535", "udp!::1!65535")
		}
		p = p.From(added)
	}
	for _, name := range passed {
		if v := m.env(name); v != "" {
			p = p.Env(name, v)
		}
	}
	if p, err = m.withGitIdentity(p); err != nil {
		return p, err
	}
	if project != nil {
		if !project.inside {
			p = roCwd(p)
		}
		p = wrapRun(p, project.guest)
	}
	if !secrets {
		return p, nil
	}
	names, err := m.credentials()
	if err != nil {
		return p, err
	}
	from := path.Join(schematicsDir, m.name, credentialsFile)
	if m.evaluated != nil {
		from = cubeFile(m.name) + ", credentials"
	}
	// A variable a route or the port sets is theirs: the machine gets no
	// credential of that name to hold beside it.
	routes, err := m.routes()
	if err != nil {
		return p, err
	}
	p = p.From(from)
	for _, name := range names {
		if port != 0 && name == "PORT" {
			continue
		}
		if slices.ContainsFunc(routes, func(r route) bool {
			return slices.ContainsFunc(r.env, func(kv [2]string) bool { return kv[0] == name })
		}) {
			continue
		}
		v := m.env(name)
		if strings.ContainsAny(v, "\r\n") {
			return p, fmt.Errorf("$%s holds a newline, which a plan's line can't", name)
		}
		if v != "" {
			p = p.Env(name, v)
		}
	}
	return p, nil
}

// routes returns the machine's routes: the schematic's and then the
// project's, the later of a name in place of the earlier, without those
// that hold a credential the host has none of, or a secret it keeps none
// of. Such a route is not made, and the machine gets none of its
// variables: it is as it would be with no such route, as a credential that
// isn't set is no line of its plan.
func (m *machine) routes() ([]route, error) {
	c, err := m.cube()
	if err != nil {
		return nil, err
	}
	own, err := m.projectCube()
	if err != nil {
		return nil, err
	}
	var routes []route
	at := map[string]int{}
	for _, c := range []*cube{c, own} {
		if c == nil {
			continue
		}
		for _, r := range c.routes {
			if i, ok := at[r.name]; ok {
				routes[i] = r
				continue
			}
			at[r.name] = len(routes)
			routes = append(routes, r)
		}
	}
	var made []route
	for _, r := range routes {
		if slices.ContainsFunc(r.credentials(), func(n string) bool { return m.env(n) == "" }) {
			continue
		}
		if s := r.secret(); s != nil {
			if has, err := m.hasSecret(s.name); err != nil {
				return nil, err
			} else if !has {
				continue
			}
		}
		made = append(made, r)
	}
	return made, nil
}

// port returns the port the schematic or the project last names, overridden
// by --net-listen, or 0.
func (m *machine) port() (int, error) {
	if m.listenPort != 0 {
		return m.listenPort, nil
	}
	c, err := m.cube()
	if err != nil {
		return 0, err
	}
	own, err := m.projectCube()
	if err != nil {
		return 0, err
	}
	port := 0
	if c != nil {
		port = c.port
	}
	if own != nil && own.port != 0 {
		port = own.port
	}
	return port, nil
}

// hasNetAllow reports whether p limits connects to its netallow lines.
func hasNetAllow(p plans.Builder) bool {
	return slices.ContainsFunc(p.Lines(), func(l plans.Line) bool {
		return len(l.Words) > 0 && l.Words[0] == "netallow"
	})
}

// buildRoutes returns the routes a layer's build reaches: those whose
// schematic names build = True, when their credentials and secrets are
// there.
func (m *machine) buildRoutes() ([]route, error) {
	routes, err := m.routes()
	if err != nil {
		return nil, err
	}
	var made []route
	for _, r := range routes {
		if r.build {
			made = append(made, r)
		}
	}
	return made, nil
}

// routed returns p with what lets the machine reach its routes: the
// gateway's port of the host's loopback, and each route's variables, with
// the route's URL where a value has routeURL, and the token of its secret
// where it has routeToken. Before serve has started the gateway, as when a
// plan is printed, the URL is manifold.Placeholder's: the port and the
// token in it are each run's own.
func (m *machine) routed(p plans.Builder) (plans.Builder, error) {
	routes, err := m.routes()
	if err != nil || len(routes) == 0 {
		return p, err
	}
	return m.routedRoutes(p, routes)
}

// routedBuild is routed for the routes a layer's build reaches.
func (m *machine) routedBuild(p plans.Builder) (plans.Builder, error) {
	routes, err := m.buildRoutes()
	if err != nil || len(routes) == 0 {
		return p, err
	}
	return m.routedRoutes(p, routes)
}

// routedRoutes returns p with the gateway's port and the routes given: the
// route's variables, with routeURL and routeToken replaced, and the hosts
// its net names.
func (m *machine) routedRoutes(p plans.Builder, routes []route) (plans.Builder, error) {
	port := 0
	if m.gateway != nil {
		port = m.gateway.Port()
	}
	p = p.From(added + ", MANIFOLD").NetAllow("tcp!127.0.0.1!" + strconv.Itoa(port))
	for _, r := range routes {
		for _, n := range r.net {
			p = p.From(r.from + ", route " + r.name).NetAllow(n)
		}
		at := manifold.RouteURL(manifold.Placeholder, r.name)
		if m.gateway != nil {
			at = m.gateway.URL(r.name)
		}
		token := ""
		if s := r.secret(); s != nil {
			var err error
			if token, err = m.token(s.name); err != nil {
				return p, err
			}
		}
		p = p.From(r.from + ", route " + r.name)
		for _, kv := range r.env {
			p = p.Env(kv[0], strings.NewReplacer(routeURL, at, routeToken, token).Replace(kv[1]))
		}
	}
	return p.From(added), nil
}

// serve starts MANIFOLD on the machine's routes, when it has any, for the
// plan to name and the machine to reach, and returns what ends it. A
// route's credential is read here, from the host's environment, and is
// the gateway's alone: no line of a plan holds it.
func (m *machine) serve() (stop func(), err error) {
	stop = func() {}
	routes, err := m.routes()
	if err != nil || len(routes) == 0 {
		return stop, err
	}
	return m.serveRoutes(routes)
}

// serveBuild starts MANIFOLD on the routes a layer's build reaches.
func (m *machine) serveBuild() (stop func(), err error) {
	stop = func() {}
	routes, err := m.buildRoutes()
	if err != nil || len(routes) == 0 {
		return stop, err
	}
	return m.serveRoutes(routes)
}

// serveRoutes starts MANIFOLD on the routes given, when there are any, for
// a plan to name and a machine to reach, and returns what ends it.
func (m *machine) serveRoutes(routes []route) (stop func(), err error) {
	stop = func() {}
	var all []manifold.Route
	for _, r := range routes {
		headers := http.Header{}
		for _, h := range r.headers {
			v := h.value
			if h.credential != "" {
				v += m.env(h.credential)
			}
			headers.Set(h.name, v)
		}
		swaps, err := m.swaps(r)
		if err != nil {
			return stop, err
		}
		all = append(all, manifold.Route{Name: r.name, To: r.to, Headers: headers, Swaps: swaps})
	}
	gw, err := manifold.New(all...)
	if err != nil {
		return stop, err
	}
	gw.Transport = m.upstream
	if err := gw.Listen(); err != nil {
		return stop, err
	}
	m.gateway = gw
	return func() {
		gw.Close()
		m.gateway = nil
	}, nil
}

// projectLines returns what the project adds to the machine's plan: what
// its projectCubeFile makes, else its AGENTS.plan, else nothing.
func (m *machine) projectLines() (plans.Builder, error) {
	c, err := m.projectCube()
	if err != nil {
		return plans.Builder{}, err
	}
	if c != nil {
		return c.machine, nil
	}
	if m.operator != "" || m.ignoreProject {
		return plans.Builder{}, nil
	}
	own, err := readPlan(filepath.Join(m.dir, planFile), planFile)
	if errors.Is(err, fs.ErrNotExist) {
		return plans.Builder{}, nil
	}
	return own, err
}

// gitIdentities are the host's git settings a machine gets for a cube's
// git_identity, and the variables git in the machine reads them from.
var gitIdentities = []struct {
	key  string
	vars []string
}{
	{"user.name", []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"}},
	{"user.email", []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"}},
}

// withGitIdentity returns p with the host's git user, the project's as git
// on the host has it, when the schematic or the project asks for it with
// git_identity. They are no file's: a project's file would hold its
// author's email. A variable the plan sets already is left as it is.
func (m *machine) withGitIdentity(p plans.Builder) (plans.Builder, error) {
	if !(m.evaluated != nil && m.evaluated.gitIdentity || m.projectEvaluated != nil && m.projectEvaluated.gitIdentity) {
		return p, nil
	}
	set := map[string]bool{}
	for _, l := range p.Lines() {
		if l.Words[0] == "env" && len(l.Words) == 2 {
			name, _, _ := strings.Cut(l.Words[1], "=")
			set[name] = true
		}
	}
	gitConfig := m.gitConfig
	if gitConfig == nil {
		gitConfig = m.hostGitConfig
	}
	p = p.From(added + ", git config")
	for _, id := range gitIdentities {
		v := gitConfig(id.key)
		if strings.ContainsAny(v, "\r\n") {
			return p, fmt.Errorf("git's %s holds a newline, which a plan's line can't", id.key)
		}
		for _, name := range id.vars {
			if v != "" && !set[name] {
				p = p.Env(name, v)
			}
		}
	}
	return p, nil
}

// hostGitConfig returns a setting of git on the host, in the project, or
// "" when git has none or there is no git.
func (m *machine) hostGitConfig(key string) string {
	out, err := exec.Command("git", "-C", m.dir, "config", "--get", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// rooted returns p with the roots every project shares named by their
// paths in the user's sharedDir, and its cacheDir and empty tree by their
// paths. A schematic's plan names them as sharedRoots and sharedCache do,
// the same for every user: its base, its own layer, and the cache.
func (m *machine) rooted(p plans.Builder) (plans.Builder, error) {
	if strings.Contains(m.data, ":") {
		return p, fmt.Errorf("hypercube's data is in %s, and a plan's dir line can't name a path with a ':'", m.data)
	}
	shared := map[string]string{
		sharedRoots + baseDir:                     m.shared(baseDir),
		sharedRoots + path.Join(m.name, layerDir): m.shared(m.name, layerDir),
		sharedCache:            m.cache(),
		sharedEmpty:            m.empty(),
		sharedRoots + toolsDir: m.shared(toolsDir),
	}
	return p.Map(func(l plans.Line) plans.Line {
		if l.Words[0] != "dir" || len(l.Words) != 2 {
			return l
		}
		src, rest, _ := strings.Cut(l.Words[1], ":")
		if root, ok := shared[filepath.Clean(src)]; ok {
			l.Words[1] = root + ":" + rest
		}
		return l
	}), nil
}

// guarded returns p with a rule for each thing of the project the
// machine can't change: read-only where it is, and where it isn't, not to
// be made. They are what git on the host runs or obeys; the project's
// layer and its stamp, which the next machine runs on, and which only a
// build makes; unless the machine is to edit them, what the next machine
// is made from, the project's own lines and, when hypercube's directory is
// in the project, its schematics and modules; and the paths the cubes'
// readonly names. The rest of the project is the machine's to write, its
// home among it. A schematic's plan can't hold these rules, since h9
// refuses one that allows a path that isn't there.
func (m *machine) guarded(p plans.Builder) (plans.Builder, error) {
	guard := func(from, name string) {
		p = p.From(from)
		if _, err := os.Lstat(filepath.Join(m.dir, name)); err == nil {
			p = p.AllowRead("./" + name)
		} else {
			p = p.DenyRead("./" + name)
		}
	}
	if isDir(filepath.Join(m.dir, ".git")) {
		guard(added, ".git/hooks")
		guard(added, ".git/config")
	} else {
		// No repository, or a file that names one elsewhere, as a
		// worktree's is: the machine makes none here.
		guard(added, ".git")
	}
	guard(added, path.Join(dataDir, m.name, projectDir))
	guard(added, path.Join(dataDir, m.name, projectStamp))
	if !m.edit {
		from := added + ", without --edit"
		for _, name := range []string{projectCubeFile, planFile, buildPlanFile} {
			guard(from, name)
		}
		top, err := m.topInProject()
		if err != nil {
			return p, err
		}
		if top != "" {
			guard(from, path.Join(top, schematicsDir))
			guard(from, path.Join(top, modulesDir))
		}
	}
	for _, c := range []*cube{m.evaluated, m.projectEvaluated} {
		if c != nil {
			for _, r := range c.readonly {
				guard(r.from+", readonly", r.path)
			}
		}
	}
	return p.From(added), nil
}

// topInProject returns where hypercube's directory is in the project, "."
// when it is the project, or "" when it is outside it.
func (m *machine) topInProject() (string, error) {
	dir, err := filepath.EvalSymlinks(m.dir)
	if err != nil {
		return "", err
	}
	top, err := filepath.EvalSymlinks(m.top)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(dir, top)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", nil
	}
	return filepath.ToSlash(rel), nil
}

// hidden returns p without what the project's dataDir holds for every other
// schematic: its layer, and its home with the harness's login in it. A
// schematic's plan can't say it, since a new schematic would be a line
// more in every other one.
func (m *machine) hidden(p plans.Builder) (plans.Builder, error) {
	if _, err := os.Lstat(filepath.Join(m.dir, formerDataDir)); err == nil {
		p = p.DenyRead("./" + formerDataDir)
	}
	entries, err := os.ReadDir(filepath.Join(m.dir, dataDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return p, err
	}
	for _, e := range entries {
		if e.IsDir() && e.Name() != m.name {
			p = p.DenyRead("./" + path.Join(dataDir, e.Name()))
		}
	}
	return p, nil
}

// credentials returns the names of the host's variables the schematic's
// machine gets, when they are set: its cubeFile's, else those in its
// credentials file, separated by blanks or newlines, where a # starts a
// comment.
func (m *machine) credentials() ([]string, error) {
	if c, err := m.cube(); err != nil {
		return nil, err
	} else if c != nil {
		return c.credentials, nil
	}
	data, err := os.ReadFile(m.file(credentialsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for line := range strings.Lines(string(data)) {
		line, _, _ = strings.Cut(line, "#")
		for _, name := range strings.Fields(line) {
			if !isEnvName(name) {
				return nil, fmt.Errorf("%s: %q is no variable's name", m.file(credentialsFile), name)
			}
			names = append(names, name)
		}
	}
	return names, nil
}

// isEnvName reports whether s can name an environment variable in a plan's
// env line: letters, digits and '_', and no digit first.
func isEnvName(s string) bool {
	for i, c := range s {
		switch {
		case c == '_', 'A' <= c && c <= 'Z', 'a' <= c && c <= 'z':
		case '0' <= c && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return s != ""
}

// prepare makes what the plans mount of the project's dataDir: the home,
// which is the user's to empty or remove, and the empty tree the home is
// hung under. A dataDir it makes ignores itself in git.
func (m *machine) prepare() error {
	if err := os.MkdirAll(m.empty(), 0o755); err != nil {
		return err
	}
	vm := filepath.Join(m.dir, dataDir)
	if _, err := os.Stat(vm); errors.Is(err, fs.ErrNotExist) {
		if err := os.Mkdir(vm, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(vm, ".gitignore"), []byte("*\n"), 0o644); err != nil {
			return err
		}
	}
	if err := m.formerHome(); err != nil {
		return err
	}
	return os.MkdirAll(m.vm(homeDir), 0o755)
}

// formerHome moves a project's home from the old dataDir or schematic name
// to its current one, when it has not already moved.
func (m *machine) formerHome() error {
	newHome := m.vm(homeDir)
	if _, err := os.Stat(newHome); !errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	candidates := []string{
		filepath.Join(m.dir, formerDataDir, m.name, homeDir),
	}
	if old, ok := formerNames[m.name]; ok {
		candidates = append(candidates,
			filepath.Join(m.dir, formerDataDir, old, homeDir),
			filepath.Join(m.dir, dataDir, old, homeDir),
		)
	}
	for _, oldHome := range candidates {
		if _, err := os.Stat(oldHome); err == nil {
			if err := os.MkdirAll(filepath.Dir(newHome), 0o755); err != nil {
				return err
			}
			return os.Rename(oldHome, newHome)
		}
	}
	return nil
}

// ready reports what is to be built before the machine can start: the
// harness's layer, or the project's.
func (m *machine) ready() error {
	if _, err := os.Stat(m.shared(m.name, stampFile)); err != nil {
		return fmt.Errorf("%s isn't built: hypercube %s assemble", m.name, m.name)
	}
	wants, _, _, err := m.projectWants()
	if err != nil || wants == "" {
		return err
	}
	project := filepath.Base(m.dir)
	switch got, err := os.ReadFile(m.vm(projectStamp)); {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s's layer on %s isn't built: hypercube %s assemble", project, m.name, m.name)
	case err != nil:
		return err
	case string(got) != wants:
		return fmt.Errorf("%s's layer on %s is older than its %s or %s, or than %s's layer: hypercube %s assemble", project, m.name, projectCubeFile, buildPlanFile, m.name, m.name)
	}
	return nil
}

// command returns h9 on the machine's plan, running prog in place of the
// plan's run line when there is one.
func (m *machine) command(ctx context.Context, prog ...string) (*exec.Cmd, error) {
	p, err := m.plan(true)
	if err != nil {
		return nil, err
	}
	if len(prog) > 0 && m.hostHome != "" {
		_, target, _, err := m.hostTarget(m.dir)
		if err != nil {
			return nil, err
		}
		prog = wrapCwd(target, prog)
	}
	return m.planned(ctx, m.dir, p, program(prog)...)
}

// run runs prog in the machine, or the plan's run line, to its end, with
// MANIFOLD beside it for as long, when the machine has routes.
func (m *machine) run(ctx context.Context, prog ...string) error {
	if err := m.ready(); err != nil {
		return err
	}
	if err := m.prepare(); err != nil {
		return err
	}
	stop, err := m.serve()
	if err != nil {
		return err
	}
	defer stop()
	cmd, err := m.command(ctx, prog...)
	if err != nil {
		return err
	}
	return finish(cmd)
}

// What print prints: the machine's plan, or one of the two that build its
// root; and as h9 compiles it or, with layers, as h9 gets it.
type printed struct {
	harnessBuild, projectBuild, layers bool
}

// print prints a plan with every default spelled out and, as comments,
// what h9 builds from it: the namespace, the access rules, the caveats.
// With layers it prints the lines themselves, each run of them under the
// file it is from. The machine's plan is printed without its credentials.
func (m *machine) print(ctx context.Context, show printed) error {
	var p plans.Builder
	var err error
	switch {
	case show.harnessBuild:
		p, err = m.buildPlan()
	case show.projectBuild:
		p, err = m.projectPlan()
	default:
		p, err = m.plan(false)
	}
	if err != nil {
		return err
	}
	if show.layers {
		text, err := p.ToPlan()
		if err != nil {
			return err
		}
		_, err = io.WriteString(m.stdout, text)
		return err
	}
	if show.harnessBuild || show.projectBuild {
		// h9 looks for what the plan mounts.
		if err := m.prepareBuild(ctx, nil); err != nil {
			return err
		}
	}
	if show.harnessBuild {
		cmd, err := m.planned(ctx, m.top, p, "--print")
		if err != nil {
			return err
		}
		return finish(cmd)
	}
	// h9 looks for what the plan mounts.
	if err := m.prepare(); err != nil {
		return err
	}
	if show.projectBuild {
		err = os.MkdirAll(m.vm(projectDir), 0o755)
	} else {
		err = m.ready()
	}
	if err != nil {
		return err
	}
	cmd, err := m.planned(ctx, m.dir, p, "--print")
	if err != nil {
		return err
	}
	return finish(cmd)
}
