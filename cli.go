package hypercube

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
)

// Command returns the program, named self, on its arguments: a schematic's
// name, then a command for its machine. When self is a schematic's name,
// every argument is for that schematic's machine.
//
// Its errors are the caller's to print: a machine's exit status comes back
// as an *exec.ExitError, and h9 has said why.
func Command(self string, args []string) *cobra.Command {
	// The schematic the commands are for: the program's own name, else
	// the first argument.
	name, shown := "", "<schematic>"
	if top, err := topDir(); err == nil {
		if base := filepath.Base(self); checkSchematic(top, base) == nil {
			// Every argument is the machine's, but a first --edit.
			run := []string{"run", "--"}
			if len(args) > 0 && args[0] == "--"+editFlag {
				run, args = []string{"run", "--" + editFlag, "--"}, args[1:]
			}
			name, args = base, append(run, args...)
		}
	}
	root := &cobra.Command{
		Use:   "hypercube <schematic>",
		Short: "Assemble and run h9 machines for coding harnesses",
		Long: `Assembles and runs h9 machines for coding harnesses, one machine to a harness,
on the project it is run in.

A schematic is a file of schematics/, such as claude.star, and its name is
the first argument: hypercube claude run. The project is the working
directory: its HYPER9.star, or its AGENTS.plan, adds lines to the
schematic's.
A binary built for a schematic runs it for every argument: see bin/build.

h9 is $H9, else h9 on $PATH. hypercube's directory is $HYPERCUBE, else the one
the program is in, else the working directory or one above it.
$HYPERCUBE_SCHEMATICS names another directory of schematics to search.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		// A schematic and no command.
		RunE: func(cmd *cobra.Command, _ []string) error {
			if name != "" {
				top, err := topDir()
				if err != nil {
					return err
				}
				if err := checkSchematic(top, name); err != nil {
					return err
				}
			}
			return cmd.Help()
		},
	}
	root.AddCommand(assembleCommand(&name), runCommand(&name), shellCommand(&name), printCommand(&name), loginCommand(&name))
	if name == "" && len(args) > 0 && !strings.HasPrefix(args[0], "-") && !isCommand(root, args[0]) {
		name, args = args[0], args[1:]
		shown = name
	}
	// Usage has the schematic where it goes: hypercube claude run.
	root.Annotations = map[string]string{cobra.CommandDisplayNameAnnotation: "hypercube " + shown}
	if args == nil {
		// Cobra reads os.Args for nil.
		args = []string{}
	}
	root.SetArgs(args)
	return root
}

// isCommand reports whether arg is a command of root's, or one cobra adds,
// and so no schematic's name.
func isCommand(root *cobra.Command, arg string) bool {
	switch arg {
	case "help", "completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
		return true
	}
	for _, c := range root.Commands() {
		if c.Name() == arg {
			return true
		}
	}
	return false
}

// schematic is next for a command's arguments, after a check that the
// program was given a schematic before the command.
func schematic(name *string, next cobra.PositionalArgs) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if *name == "" {
			return fmt.Errorf("the schematic comes first: hypercube <schematic> %s", cmd.Name())
		}
		return next(cmd, args)
	}
}

func assembleCommand(name *string) *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "assemble",
		Short: "Assemble the machine's Linux root",
		Long: `Assembles the machine's Linux root: Alpine, the layer the schematic's build
steps install the harness in, and the layer this directory's HYPER9.star
or build.plan makes, when it has one.`,
		Args: schematic(name, cobra.NoArgs),
		RunE: func(*cobra.Command, []string) error {
			m, err := hostMachine(*name)
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return m.build(ctx, force)
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "assemble the layers again")
	return cmd
}

// editFlag lets the machine change what the next one is made from: see
// machine.guarded.
const (
	editFlag       = "edit"
	editUsage      = "let the machine change HYPER9.star, AGENTS.plan, build.plan, and hypercube's schematics/ and modules/ in this directory"
	netListenUsage = "listen on PORT for this run, overriding the cube's port; sets PORT, and h9 allows every listener port"
)

func runCommand(name *string) *cobra.Command {
	var edit bool
	var listen int
	cmd := &cobra.Command{
		Use:   "run [--edit] [--net-listen PORT] [program args...]",
		Short: "Start the schematic's machine on this directory",
		Long: `Starts the schematic's machine on this directory. A program here replaces the
plan's run line.

The machine can't change what the next machine is made from: this directory's
HYPER9.star, AGENTS.plan and build.plan, and when hypercube's directory is
in it, its schematics/ and modules/. --edit lets it.`,
		Args: schematic(name, cobra.ArbitraryArgs),
		RunE: func(cmd *cobra.Command, args []string) error {
			port, err := netListenPort(cmd, listen)
			if err != nil {
				return err
			}
			return start(*name, edit, port, args...)
		},
	}
	// What follows the program's name is the program's, flags and all.
	cmd.Flags().SetInterspersed(false)
	cmd.Flags().BoolVar(&edit, editFlag, false, editUsage)
	cmd.Flags().IntVar(&listen, "net-listen", 0, netListenUsage)
	return cmd
}

// shellProgram is what shell runs in the machine: every Linux root has
// BusyBox's.
const shellProgram = "sh"

func shellCommand(name *string) *cobra.Command {
	var edit bool
	var listen int
	cmd := &cobra.Command{
		Use:   "shell [--edit] [--net-listen PORT]",
		Short: "Start the schematic's machine on this directory, with a shell in the harness's place",
		Long: `Starts the schematic's machine on this directory, as run does, with a shell
in place of the plan's run line: run ` + shellProgram + `.`,
		Args: schematic(name, cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			port, err := netListenPort(cmd, listen)
			if err != nil {
				return err
			}
			return start(*name, edit, port, shellProgram)
		},
	}
	cmd.Flags().BoolVar(&edit, editFlag, false, editUsage)
	cmd.Flags().IntVar(&listen, "net-listen", 0, netListenUsage)
	return cmd
}

// netListenPort returns the port --net-listen names, or 0 when it is not set.
func netListenPort(cmd *cobra.Command, port int) (int, error) {
	if !cmd.Flags().Changed("net-listen") {
		return 0, nil
	}
	if port < 1 || port > 65535 {
		return 0, fmt.Errorf("--net-listen: %d is not a port, 1 to 65535", port)
	}
	return port, nil
}

// start runs the machine of the schematic called name on the working
// directory, with program, if any, in place of its plan's run line and
// listen as its port, when nonzero.
func start(name string, edit bool, listen int, program ...string) error {
	m, err := hostMachine(name)
	if err != nil {
		return err
	}
	m.edit = edit
	m.listenPort = listen
	// The terminal sends an interrupt to this program as well as to h9,
	// and it is h9's to act on. Notify, not Ignore: a child inherits an
	// ignored signal as ignored.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt, syscall.SIGQUIT)
	return m.run(context.Background(), program...)
}

func printCommand(name *string) *cobra.Command {
	var show printed
	var edit bool
	var listen int
	cmd := &cobra.Command{
		Use:   "print",
		Short: "Print the machine's plan in full, and what h9 builds from it",
		Args:  schematic(name, cobra.NoArgs),
		RunE: func(cmd *cobra.Command, _ []string) error {
			port, err := netListenPort(cmd, listen)
			if err != nil {
				return err
			}
			m, err := hostMachine(*name)
			if err != nil {
				return err
			}
			m.edit = edit
			m.listenPort = port
			return m.print(context.Background(), show)
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&show.layers, "lines", "l", false, "print the plan's lines as h9 gets them, under the file each is from")
	f.BoolVarP(&show.harnessBuild, "build", "b", false, "print the plan that builds the harness's layer")
	f.BoolVarP(&show.projectBuild, "project", "p", false, "print the plan that builds this directory's layer")
	f.BoolVar(&edit, editFlag, false, "print the machine's plan as run --edit starts it")
	f.IntVar(&listen, "net-listen", 0, netListenUsage)
	cmd.MarkFlagsMutuallyExclusive("build", "project", "net-listen")
	return cmd
}

func loginCommand(name *string) *cobra.Command {
	return &cobra.Command{
		Use:   "login [secret-name] < secret",
		Short: "Keep a secret of the schematic's on the host, in gopass",
		Long: `Asks for a secret one of the schematic's routes swaps in, and keeps it in
gopass, as manifold/SECRET/USER, for the route's host. Every project's machine
of the schematic then has a token in its place, manifold:SECRET:USER, which
MANIFOLD, the gateway beside the machine, swaps for the secret in a request to
that host.

USER is $MANIFOLD_USER, else $USER. gopass is $GOPASS, else gopass on $PATH.
A schematic with more than one secret needs the secret's name.

The secret itself is a line of standard input, never an argument: a terminal
is asked for it and shows none of it, and a pipe gives it.`,
		Args: schematic(name, cobra.MaximumNArgs(1)),
		RunE: func(_ *cobra.Command, args []string) error {
			m, err := hostMachine(*name)
			if err != nil {
				return err
			}
			secret := ""
			if len(args) > 0 {
				secret = args[0]
			}
			return m.login(secret)
		},
	}
}

// hostMachine returns the machine of the schematic called name, on the
// working directory, with this process's environment and terminal.
func hostMachine(name string) (*machine, error) {
	h9, err := h9Binary()
	if err != nil {
		return nil, err
	}
	top, err := topDir()
	if err != nil {
		return nil, err
	}
	schematics, err := findSchematic(top, name)
	if err != nil {
		return nil, err
	}
	dir, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &machine{h9: h9, top: top, schematics: schematics, data: userDataAt(home), dir: dir, hostHome: home, name: name, env: os.Getenv, stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, gopass: gopassBinary()}, nil
}
