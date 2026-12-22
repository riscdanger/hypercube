package hypercube

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/spf13/cobra"
)

// Command returns the program, named self, on its arguments. Under a
// schematic's name, as a link to the program named claude9 is, it is run
// for that schematic, and every argument is for the machine.
//
// Its errors are the caller's to print: a machine's exit status comes back
// as an *exec.ExitError, and h9 has said why.
func Command(self string, args []string) *cobra.Command {
	root := &cobra.Command{
		Use:   "hypercube",
		Short: "Build and run h9 machines for coding harnesses",
		Long: `Builds and runs h9 machines for coding harnesses, one machine to a harness,
on the project it is run in.

A schematic is a file of schematics/, such as claude9.star. The project is
the working directory: its HYPERCUBE.star, or its AGENTS.plan, adds lines to
the schematic's.
Under a schematic's name, as a link to this program named claude9 is, it is
"run" for that schematic.

h9 is $H9, else h9 on $PATH. hypercube's directory is $HYPERCUBE, else the one
the program is in, else the working directory or one above it.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(buildCommand(), runCommand(), printCommand(), loginCommand())
	if top, err := topDir(); err == nil {
		if name := filepath.Base(self); checkSchematic(top, name) == nil {
			// Every argument is the machine's, but a first --edit.
			run := []string{"run", name}
			if len(args) > 0 && args[0] == "--"+editFlag {
				run, args = []string{"run", "--" + editFlag, name}, args[1:]
			}
			args = append(run, args...)
		}
	}
	if args == nil {
		// Cobra reads os.Args for nil.
		args = []string{}
	}
	root.SetArgs(args)
	return root
}

func buildCommand() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "build <schematic>",
		Short: "Build the machine's Linux root",
		Long: `Builds the machine's Linux root: Alpine, the layer the schematic's build
steps install the harness in, and the layer this directory's HYPERCUBE.star
or build.plan makes, when it has one.`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			m, err := hostMachine(args[0])
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return m.build(ctx, force)
		},
	}
	cmd.Flags().BoolVarP(&force, "force", "f", false, "build the layers again")
	return cmd
}

// editFlag lets the machine change what the next one is made from: see
// machine.guarded.
const (
	editFlag  = "edit"
	editUsage = "let the machine change HYPERCUBE.star, AGENTS.plan, build.plan, and hypercube's schematics/ and modules/ in this directory"
)

func runCommand() *cobra.Command {
	var edit bool
	cmd := &cobra.Command{
		Use:   "run [--edit] <schematic> [program args...]",
		Short: "Start the schematic's machine on this directory",
		Long: `Starts the schematic's machine on this directory. A program here replaces the
plan's run line.

The machine can't change what the next machine is made from: this directory's
HYPERCUBE.star, AGENTS.plan and build.plan, and when hypercube's directory is
in it, its schematics/ and modules/. --edit lets it.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			m, err := hostMachine(args[0])
			if err != nil {
				return err
			}
			m.edit = edit
			// The terminal sends an interrupt to this program as well as
			// to h9, and it is h9's to act on. Notify, not Ignore: a child
			// inherits an ignored signal as ignored.
			signal.Notify(make(chan os.Signal, 1), os.Interrupt, syscall.SIGQUIT)
			return m.run(context.Background(), args[1:]...)
		},
	}
	// What follows the schematic is the program's, flags and all.
	cmd.Flags().SetInterspersed(false)
	cmd.Flags().BoolVar(&edit, editFlag, false, editUsage)
	return cmd
}

func printCommand() *cobra.Command {
	var show printed
	var edit bool
	cmd := &cobra.Command{
		Use:   "print <schematic>",
		Short: "Print the machine's plan in full, and what h9 builds from it",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			m, err := hostMachine(args[0])
			if err != nil {
				return err
			}
			m.edit = edit
			return m.print(context.Background(), show)
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&show.layers, "lines", "l", false, "print the plan's lines as h9 gets them, under the file each is from")
	f.BoolVarP(&show.harnessBuild, "build", "b", false, "print the plan that builds the harness's layer")
	f.BoolVarP(&show.projectBuild, "project", "p", false, "print the plan that builds this directory's layer")
	f.BoolVar(&edit, editFlag, false, "print the machine's plan as run --edit starts it")
	cmd.MarkFlagsMutuallyExclusive("build", "project")
	return cmd
}

func loginCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "login <schematic> [secret]",
		Short: "Keep a secret of the schematic's on the host, in gopass",
		Long: `Asks for a secret one of the schematic's routes swaps in, and keeps it in
gopass, as manifold/SECRET/USER, for the route's host. Every project's machine
of the schematic then has a token in its place, manifold:SECRET:USER, which
MANIFOLD, the gateway beside the machine, swaps for the secret in a request to
that host.

USER is $MANIFOLD_USER, else $USER. gopass is $GOPASS, else gopass on $PATH.
A schematic with more than one secret needs the secret's name.`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(_ *cobra.Command, args []string) error {
			m, err := hostMachine(args[0])
			if err != nil {
				return err
			}
			name := ""
			if len(args) > 1 {
				name = args[1]
			}
			return m.login(name)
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
	if err := checkSchematic(top, name); err != nil {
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
	return &machine{h9: h9, top: top, data: filepath.Join(home, dataDir), dir: dir, name: name, env: os.Getenv, stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, gopass: gopassBinary()}, nil
}
