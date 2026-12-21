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
	root.AddCommand(buildCommand(), runCommand(), printCommand())
	if top, err := topDir(); err == nil {
		if name := filepath.Base(self); checkSchematic(top, name) == nil {
			args = append([]string{"run", name}, args...)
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

func runCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "run <schematic> [program args...]",
		Short: "Start the schematic's machine on this directory",
		Long: `Starts the schematic's machine on this directory. A program here replaces the
plan's run line.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			m, err := hostMachine(args[0])
			if err != nil {
				return err
			}
			// The terminal sends an interrupt to this program as well as
			// to h9, and it is h9's to act on. Notify, not Ignore: a child
			// inherits an ignored signal as ignored.
			signal.Notify(make(chan os.Signal, 1), os.Interrupt, syscall.SIGQUIT)
			return m.run(context.Background(), args[1:]...)
		},
	}
	// What follows the schematic is the program's, flags and all.
	cmd.Flags().SetInterspersed(false)
	return cmd
}

func printCommand() *cobra.Command {
	var show printed
	cmd := &cobra.Command{
		Use:   "print <schematic>",
		Short: "Print the machine's plan in full, and what h9 builds from it",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			m, err := hostMachine(args[0])
			if err != nil {
				return err
			}
			return m.print(context.Background(), show)
		},
	}
	f := cmd.Flags()
	f.BoolVarP(&show.layers, "lines", "l", false, "print the plan's lines as h9 gets them, under the file each is from")
	f.BoolVarP(&show.harnessBuild, "build", "b", false, "print the plan that builds the harness's layer")
	f.BoolVarP(&show.projectBuild, "project", "p", false, "print the plan that builds this directory's layer")
	cmd.MarkFlagsMutuallyExclusive("build", "project")
	return cmd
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
	return &machine{h9: h9, top: top, dir: dir, name: name, env: os.Getenv, stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr}, nil
}
