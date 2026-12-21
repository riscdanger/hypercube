// Command viber9 builds and runs h9 machines for coding harnesses, one
// machine to a harness.
//
// A schematic, a directory of schematics/, is a harness's machine as h9
// plans: AGENTS.plan is the machine the harness runs in, its Linux root,
// the files it reaches, its network, and what it runs, and build.plan is
// the machine that installs the harness in a layer of that root. This
// program builds the root a schematic names (build.go) and starts h9 on
// its plans.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

const usage = `usage: go run . <command> <schematic>

  build [-f] <schematic>   build the schematic's Linux root in .vm/: Alpine,
                           then the layer its build.plan installs the
                           harness in; -f builds the layer again
  run <schematic> [program args...]
                           start the schematic's machine on its AGENTS.plan;
                           a program here replaces the plan's run line
  print [-b] <schematic>   print the plan in full, and what h9 builds from
                           it; -b prints build.plan instead

A schematic is a directory of schematics/, such as claude9.
h9 is $H9, else h9 on $PATH.
`

const (
	schematicsDir   = "schematics"
	planFile        = "AGENTS.plan" // a schematic's machine
	buildPlanFile   = "build.plan"  // the machine that builds its layer
	credentialsFile = "credentials" // the host's variables its machine gets

	// The Linux roots the plans name, built in vmDir: baseDir for every
	// schematic, and a directory by each schematic's name for its own.
	vmDir     = ".vm"
	baseDir   = "alpine"
	layerDir  = "layer" // the harness, installed by build.plan
	homeDir   = "home"  // the machine's /root
	stampFile = "built" // made when a build of the layer ends well
)

func main() {
	err := cli(os.Args[1:])
	// A machine's exit status is this program's, and h9 has said why.
	if exit, ok := err.(*exec.ExitError); ok {
		os.Exit(exit.ExitCode())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "viber9:", err)
		os.Exit(1)
	}
}

func cli(args []string) error {
	if len(args) == 0 {
		return errors.New("no command\n\n" + usage)
	}
	command, args := args[0], args[1:]
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var force, buildPlan bool
	switch command {
	case "build":
		flags.BoolVar(&force, "f", false, "build the layer again")
	case "print":
		flags.BoolVar(&buildPlan, "b", false, "print build.plan")
	case "run":
		// What follows the schematic is the program's, flags and all.
	default:
		return fmt.Errorf("unknown command %q\n\n%s", command, usage)
	}
	if command != "run" {
		if err := flags.Parse(args); err != nil {
			return fmt.Errorf("%s: %w\n\n%s", command, err, usage)
		}
		args = flags.Args()
	}
	if len(args) == 0 {
		return fmt.Errorf("%s: no schematic\n\n%s", command, usage)
	}
	if command != "run" && len(args) > 1 {
		return fmt.Errorf("%s takes one schematic, not %q\n\n%s", command, args, usage)
	}
	h9, err := h9Binary()
	if err != nil {
		return err
	}
	dir, err := topDir()
	if err != nil {
		return err
	}
	if err := checkSchematic(dir, args[0]); err != nil {
		return err
	}
	m := &machine{h9: h9, dir: dir, name: args[0], env: os.Getenv, stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr}
	switch command {
	case "build":
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		return m.build(ctx, force)
	case "run":
		if _, err := os.Stat(m.vm(stampFile)); err != nil {
			return fmt.Errorf("%s isn't built: go run . build %s", m.name, m.name)
		}
		// The terminal sends an interrupt to this program as well as to
		// h9, and it is h9's to act on. Notify, not Ignore: a child
		// inherits an ignored signal as ignored.
		signal.Notify(make(chan os.Signal, 1), os.Interrupt, syscall.SIGQUIT)
		return m.run(context.Background(), args[1:]...)
	default:
		return m.print(context.Background(), buildPlan)
	}
}

// h9Binary returns the h9 to run: $H9, else h9 on $PATH.
func h9Binary() (string, error) {
	path, err := exec.LookPath(cmp.Or(os.Getenv("H9"), "h9"))
	if err != nil {
		return "", fmt.Errorf("no h9 (%w): build https://github.com/progrium/hyper9 and set $H9 to its zig-out/bin/h9", err)
	}
	return path, nil
}

// topDir returns the directory that holds schematics/: the working
// directory, or the nearest one above it.
func topDir() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if info, err := os.Stat(filepath.Join(dir, schematicsDir)); err == nil && info.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("no %s/ here or above", schematicsDir)
		}
		dir = parent
	}
}

// schematics returns the names of the schematics in dir: each directory of
// schematics/ with an AGENTS.plan.
func schematics(dir string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(dir, schematicsDir))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(dir, schematicsDir, e.Name(), planFile)); err == nil {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// checkSchematic reports whether name is a schematic in dir.
func checkSchematic(dir, name string) error {
	// A schematic's roots are in the directory of vmDir by its name.
	if name == baseDir {
		return fmt.Errorf("no schematic can be named %q: %s/%s is the Linux root they share", name, vmDir, baseDir)
	}
	names, err := schematics(dir)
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

// A machine is h9 on the plans of a schematic.
type machine struct {
	h9 string // the h9 binary
	// dir holds schematics/ and .vm/, and h9 runs in it: h9 resolves a
	// plan's relative paths from its working directory.
	dir            string
	name           string              // the schematic, a directory of schematics/
	env            func(string) string // the host's environment
	stdin          io.Reader
	stdout, stderr io.Writer
}

// file returns the path of one of the schematic's files, as h9 is to name
// it: from dir.
func (m *machine) file(name string) string {
	return filepath.Join(schematicsDir, m.name, name)
}

// vm returns the path of one of the schematic's own entries in vmDir.
func (m *machine) vm(name string) string {
	return filepath.Join(m.dir, vmDir, m.name, name)
}

// h9Command returns h9 with args, running in dir.
func (m *machine) h9Command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, m.h9, args...)
	cmd.Dir = m.dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = m.stdin, m.stdout, m.stderr
	return cmd
}

// The host's variables every machine gets, when they are set: the
// terminal's. h9 imports nothing of the host's environment by itself.
var passed = []string{"TERM", "COLORTERM"}

// command returns h9 on the schematic's AGENTS.plan, running prog in place
// of the plan's run line when there is one.
//
// A passed variable goes as an --env flag, which replaces the plan's line
// for it. A credential would show in ps as a flag, and a plan is no place
// for it either: with one set, h9 reads the plan from a pipe, the file's
// lines and then an env line for each credential. The pipe is the
// command's only ExtraFile, for the caller to close.
func (m *machine) command(ctx context.Context, prog ...string) (*exec.Cmd, error) {
	args := []string{"--plan", m.file(planFile)}
	var pipe []*os.File
	lines, err := m.credentialLines()
	if err != nil {
		return nil, err
	}
	if lines != "" {
		plan, err := os.ReadFile(filepath.Join(m.dir, m.file(planFile)))
		if err != nil {
			return nil, err
		}
		r, w, err := os.Pipe()
		if err != nil {
			return nil, err
		}
		go func() {
			defer w.Close()
			io.WriteString(w, string(plan)+"\n"+lines)
		}()
		args[1], pipe = "/dev/fd/3", []*os.File{r}
	}
	hidden, err := m.hidden()
	if err != nil {
		return nil, err
	}
	args = append(args, hidden...)
	for _, name := range passed {
		if v := m.env(name); v != "" {
			args = append(args, "--env", name+"="+v)
		}
	}
	if len(prog) > 0 {
		args = append(append(args, "--"), prog...)
	}
	cmd := m.h9Command(ctx, args...)
	cmd.ExtraFiles = pipe
	return cmd, nil
}

// hidden returns the flags that hide from the machine what vmDir holds of
// every other schematic: its layer, and its home with the harness's login
// in it. A plan can't say it, since a new schematic would be a line more
// in every other one, and a flag after --plan can only narrow the plan.
func (m *machine) hidden() ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(m.dir, vmDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var flags []string
	for _, e := range entries {
		if e.IsDir() && e.Name() != baseDir && e.Name() != m.name {
			flags = append(flags, "--read-deny", filepath.Join(vmDir, e.Name()))
		}
	}
	return flags, nil
}

// credentials returns the names in the schematic's credentials file: the
// host's variables its machine gets, when they are set. Names are
// separated by blanks or newlines, and a # starts a comment.
func (m *machine) credentials() ([]string, error) {
	path := filepath.Join(m.dir, m.file(credentialsFile))
	data, err := os.ReadFile(path)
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
				return nil, fmt.Errorf("%s: %q is no variable's name", path, name)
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

// credentialLines returns a plan's env line for each of the schematic's
// credentials the host has set.
func (m *machine) credentialLines() (string, error) {
	names, err := m.credentials()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, name := range names {
		v := m.env(name)
		if v == "" {
			continue
		}
		if strings.ContainsAny(v, "\r\n") {
			return "", fmt.Errorf("$%s holds a newline, which a plan's line can't", name)
		}
		b.WriteString("env " + planWord(name+"="+v) + "\n")
	}
	return b.String(), nil
}

// run runs prog in the machine, or the plan's run line, to its end.
func (m *machine) run(ctx context.Context, prog ...string) error {
	// The plan mounts the home, which is the user's to empty or remove.
	if err := os.MkdirAll(m.vm(homeDir), 0o755); err != nil {
		return err
	}
	cmd, err := m.command(ctx, prog...)
	if err != nil {
		return err
	}
	for _, f := range cmd.ExtraFiles {
		defer f.Close()
	}
	return cmd.Run()
}

// print prints the schematic's AGENTS.plan, or its build.plan, with every
// default spelled out and, as comments, what h9 builds from it: the
// namespace, the access rules, the caveats. AGENTS.plan is printed as run
// narrows it, with what it hides.
func (m *machine) print(ctx context.Context, buildPlan bool) error {
	args := []string{"--plan", m.file(buildPlanFile)}
	if !buildPlan {
		hidden, err := m.hidden()
		if err != nil {
			return err
		}
		args = append([]string{"--plan", m.file(planFile)}, hidden...)
	}
	return m.h9Command(ctx, append(args, "--print")...).Run()
}

// planWord quotes a word of a plan that holds a blank, a quote or a ';',
// or starts with '#', which would start a comment. A quote is doubled.
func planWord(w string) string {
	if w != "" && !strings.ContainsAny(w, " \t';") && !strings.HasPrefix(w, "#") {
		return w
	}
	return "'" + strings.ReplaceAll(w, "'", "''") + "'"
}
