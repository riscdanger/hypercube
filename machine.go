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
// works on. Its HYPERCUBE.star (cube.go), or else its AGENTS.plan, is lines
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
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"autonaut.tools/hypercube/plans"
)

const (
	schematicsDir   = "schematics"
	planFile        = "AGENTS.plan" // a schematic's machine, and what a project adds to it
	buildPlanFile   = "build.plan"  // the machine that builds a layer, and what a project adds to its own
	credentialsFile = "credentials" // the host's variables a schematic's machine gets

	// The Linux roots, in vmDir. In hypercube's directory: baseDir, for every
	// machine, and under each schematic's name layerDir, its harness. In a
	// project, under each schematic's name: what its machine keeps there.
	vmDir        = ".vm"
	baseDir      = "alpine"
	layerDir     = "layer"         // the harness, installed by the schematic's build.plan
	stampFile    = "built"         // made when a build of layerDir ends well
	projectDir   = "project"       // the project's layer, built by its HYPERCUBE.star or build.plan
	projectStamp = "project.built" // what projectDir was built from
	homeDir      = "home"          // the machine's /root

	// added is what a line of a plan is from when no file holds it.
	added = "hypercube"
)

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

// schematics returns the names of the schematics in top, in order: each
// NAME.star of schematics/, and each directory there with an AGENTS.plan.
func schematics(top string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(top, schematicsDir))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), cubeExt); ok && name != "" && !e.IsDir() {
			names = append(names, name)
		} else if _, err := os.Stat(filepath.Join(top, schematicsDir, e.Name(), planFile)); err == nil {
			names = append(names, e.Name())
		}
	}
	// A name can be there twice, as both, which cube refuses.
	slices.Sort(names)
	return slices.Compact(names), nil
}

// checkSchematic reports whether name is a schematic in top.
func checkSchematic(top, name string) error {
	// A schematic's roots are in the directory of vmDir by its name.
	if name == baseDir {
		return fmt.Errorf("no schematic can be named %q: %s/%s is the Linux root they share", name, vmDir, baseDir)
	}
	names, err := schematics(top)
	if err != nil {
		return err
	}
	for _, n := range names {
		if n == name {
			return nil
		}
	}
	return fmt.Errorf("no schematic %q: %s/ has %s", name, schematicsDir, strings.Join(names, ", "))
}

// A machine is h9 on the plans of a schematic, for a project.
type machine struct {
	h9 string // the h9 binary
	// top is hypercube's directory: it holds schematics/ and, in its vmDir,
	// the roots every project's machines share.
	top string
	// dir is the project, the directory the machine works on. h9 runs in
	// it, since h9 resolves a plan's relative paths from its working
	// directory, and what a machine keeps of the project is in its vmDir.
	dir            string
	name           string              // the schematic, one of top's schematics/
	env            func(string) string // the host's environment
	stdin          io.Reader
	stdout, stderr io.Writer

	evaluated        *cube // the schematic's cubeFile, once cube has run it
	projectEvaluated *cube // the project's projectCubeFile, once projectCube has run it
}

// file returns the path of a file of a schematic that is a directory.
func (m *machine) file(name string) string {
	return filepath.Join(m.top, schematicsDir, m.name, name)
}

// shared returns the path of an entry of top's vmDir: a root every
// project's machines share, or what goes with one.
func (m *machine) shared(elem ...string) string {
	return filepath.Join(append([]string{m.top, vmDir}, elem...)...)
}

// vm returns the path of one of the entries the schematic's machine keeps
// for the project, in the project's vmDir.
func (m *machine) vm(name string) string {
	return filepath.Join(m.dir, vmDir, m.name, name)
}

// kept returns vm's path as a plan names it: from the project.
func (m *machine) kept(name string) string {
	return "./" + path.Join(vmDir, m.name, name)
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
// layer: what its cubeFile makes, else its build.plan. Its paths are from
// hypercube's directory.
func (m *machine) buildPlan() (plans.Builder, error) {
	c, err := m.cube()
	if err != nil {
		return plans.Builder{}, err
	}
	if c != nil {
		return c.build, nil
	}
	return readPlan(m.file(buildPlanFile), path.Join(schematicsDir, m.name, buildPlanFile))
}

// plan returns the machine's plan, a layer at a time: the schematic's
// own; the project's layer of the root, when it has one; the project's
// lines; and what no file can say, the guards, the terminal's variables
// and, with secrets, the credentials.
func (m *machine) plan(secrets bool) (plans.Builder, error) {
	p, err := m.harnessPlan()
	if err != nil {
		return p, err
	}
	if p, err = m.rooted(p); err != nil {
		return p, err
	}
	p = p.From(added)
	if wants, err := m.projectWants(); err != nil {
		return p, err
	} else if wants != "" {
		// After the harness's layer, so over it.
		p = p.Dir(m.kept(projectDir), "#L", plans.RO)
	}
	own, err := m.projectLines()
	if err != nil {
		return p, err
	}
	if p, err = m.hidden(m.guarded(p.Layer(own).From(added))); err != nil {
		return p, err
	}
	for _, name := range passed {
		if v := m.env(name); v != "" {
			p = p.Env(name, v)
		}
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
	p = p.From(from)
	for _, name := range names {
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
	own, err := readPlan(filepath.Join(m.dir, planFile), planFile)
	if errors.Is(err, fs.ErrNotExist) {
		return plans.Builder{}, nil
	}
	return own, err
}

// rooted returns p with the roots every project shares named by their
// paths in top's vmDir. A schematic's plan names them from hypercube's
// directory, and h9 runs in the project.
func (m *machine) rooted(p plans.Builder) (plans.Builder, error) {
	if strings.Contains(m.top, ":") {
		return p, fmt.Errorf("hypercube is in %s, and a plan's dir line can't name a path with a ':'", m.top)
	}
	shared := map[string]string{
		filepath.Join(vmDir, baseDir):          m.shared(baseDir),
		filepath.Join(vmDir, m.name, layerDir): m.shared(m.name, layerDir),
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

// guarded returns p with a rule for each thing in the project that would
// change a machine, the project's own plans, or that git on the host runs
// or obeys: read-only where it is, and where it isn't, not to be made. A
// schematic's plan can't hold these rules, since h9 refuses one that
// allows a path that isn't there.
func (m *machine) guarded(p plans.Builder) plans.Builder {
	guard := func(name string) {
		if _, err := os.Lstat(filepath.Join(m.dir, name)); err == nil {
			p = p.AllowRead("./" + name)
		} else {
			p = p.DenyRead("./" + name)
		}
	}
	guard(projectCubeFile)
	guard(planFile)
	guard(buildPlanFile)
	if isDir(filepath.Join(m.dir, ".git")) {
		guard(".git/hooks")
		guard(".git/config")
	} else {
		// No repository, or a file that names one elsewhere, as a
		// worktree's is: the machine makes none here.
		guard(".git")
	}
	return p
}

// hidden returns p without what the project's vmDir holds for every other
// schematic: its layer, and its home with the harness's login in it. A
// schematic's plan can't say it, since a new schematic would be a line
// more in every other one.
func (m *machine) hidden(p plans.Builder) (plans.Builder, error) {
	entries, err := os.ReadDir(filepath.Join(m.dir, vmDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return p, err
	}
	for _, e := range entries {
		if e.IsDir() && e.Name() != baseDir && e.Name() != m.name {
			p = p.DenyRead("./" + path.Join(vmDir, e.Name()))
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

// prepare makes what the plans mount of the project's vmDir: the home,
// which is the user's to empty or remove. A vmDir it makes ignores itself
// in git.
func (m *machine) prepare() error {
	vm := filepath.Join(m.dir, vmDir)
	if _, err := os.Stat(vm); errors.Is(err, fs.ErrNotExist) {
		if err := os.Mkdir(vm, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(vm, ".gitignore"), []byte("*\n"), 0o644); err != nil {
			return err
		}
	}
	return os.MkdirAll(m.vm(homeDir), 0o755)
}

// ready reports what is to be built before the machine can start: the
// harness's layer, or the project's.
func (m *machine) ready() error {
	if _, err := os.Stat(m.shared(m.name, stampFile)); err != nil {
		return fmt.Errorf("%s isn't built: hypercube build %s", m.name, m.name)
	}
	wants, err := m.projectWants()
	if err != nil || wants == "" {
		return err
	}
	project := filepath.Base(m.dir)
	switch got, err := os.ReadFile(m.vm(projectStamp)); {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("%s's layer on %s isn't built: hypercube build %s", project, m.name, m.name)
	case err != nil:
		return err
	case string(got) != wants:
		return fmt.Errorf("%s's layer on %s is older than its %s or %s, or than %s's layer: hypercube build %s", project, m.name, projectCubeFile, buildPlanFile, m.name, m.name)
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
	return m.planned(ctx, m.dir, p, program(prog)...)
}

// run runs prog in the machine, or the plan's run line, to its end.
func (m *machine) run(ctx context.Context, prog ...string) error {
	if err := m.ready(); err != nil {
		return err
	}
	if err := m.prepare(); err != nil {
		return err
	}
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
