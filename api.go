package hypercube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

// MachineOptions configure a machine for a Go host.
type MachineOptions struct {
	// H9 is the h9 binary. Empty is $H9, else h9 on PATH.
	H9 string
	// Top is hypercube's directory, which holds modules/. Empty is
	// $HYPERCUBE, the program's directory, or the working directory's.
	Top string
	// Src is hypercube's Go sources, which build cubetool. Empty is Top.
	Src string
	// Schematic is the schematic's name.
	Schematic string
	// Schematics is the directory that holds the schematic. Empty searches
	// Top/schematics and $HYPERCUBE_SCHEMATICS.
	Schematics string
	// Project is the directory the machine works on.
	Project string
	// Home is the host's home directory, which the machine maps under
	// /home/cube. Empty is os.UserHomeDir.
	Home string
	// Data is hypercube's data directory, ~/.h9/cube. Empty is Home's.
	Data string
	// Operator is a trusted Starlark cube used in place of the project's
	// HYPER9.star or AGENTS.plan. It may set the machine's values and
	// mounts, but no credentials and no build steps. When set, the
	// project's cube files are not read.
	Operator string
	// IgnoreProject ignores the project's HYPER9.star, AGENTS.plan and
	// build.plan. Operator implies it.
	IgnoreProject bool
	// Env is the host environment that credentials and git identity read.
	// Empty is os.Getenv.
	Env func(string) string
	// Stderr takes h9's and the builds' diagnostics. Empty is io.Discard.
	Stderr io.Writer
}

// Machine is a hypercube machine configured for one project. It starts
// nothing and builds nothing until Assemble or Start is called.
type Machine struct {
	m *machine
}

// Open returns the machine opt configures.
func Open(opt MachineOptions) (*Machine, error) {
	if opt.Schematic == "" {
		return nil, errors.New("no schematic name")
	}
	if err := checkSchematicName(opt.Schematic); err != nil {
		return nil, err
	}
	h9 := opt.H9
	if h9 == "" {
		var err error
		h9, err = h9Binary()
		if err != nil {
			return nil, err
		}
	}
	top := opt.Top
	if top == "" {
		var err error
		top, err = topDir()
		if err != nil {
			return nil, err
		}
	} else {
		var err error
		if top, err = filepath.Abs(top); err != nil {
			return nil, err
		}
		if !isDir(top) {
			return nil, fmt.Errorf("top is %s, which is not a directory", top)
		}
	}
	schematics := opt.Schematics
	if schematics != "" {
		var err error
		if schematics, err = filepath.Abs(schematics); err != nil {
			return nil, err
		}
		if !isSchematic(schematics, opt.Schematic) {
			return nil, fmt.Errorf("no schematic %q in %s", opt.Schematic, schematics)
		}
	} else {
		var err error
		if schematics, err = findSchematic(top, opt.Schematic); err != nil {
			return nil, err
		}
	}
	if opt.Project == "" {
		return nil, errors.New("no project directory")
	}
	project, err := filepath.Abs(opt.Project)
	if err != nil {
		return nil, err
	}
	if !isDir(project) {
		return nil, fmt.Errorf("project is %s, which is not a directory", project)
	}
	home := opt.Home
	if home == "" {
		home, err = os.UserHomeDir()
		if err != nil {
			return nil, err
		}
	} else if home, err = filepath.Abs(home); err != nil {
		return nil, err
	}
	if !isDir(home) {
		return nil, fmt.Errorf("home is %s, which is not a directory", home)
	}
	data := opt.Data
	if data == "" {
		data = userDataAt(home)
	} else if data, err = filepath.Abs(data); err != nil {
		return nil, err
	}
	src := opt.Src
	if src == "" {
		src = top
	} else if src, err = filepath.Abs(src); err != nil {
		return nil, err
	}
	env := opt.Env
	if env == nil {
		env = os.Getenv
	}
	stderr := opt.Stderr
	if stderr == nil {
		stderr = io.Discard
	}
	m := &machine{
		h9:            h9,
		top:           top,
		schematics:    schematics,
		src:           src,
		data:          data,
		dir:           project,
		hostHome:      home,
		name:          opt.Schematic,
		env:           env,
		stdout:        stderr,
		stderr:        stderr,
		gopass:        gopassBinary(),
		operator:      opt.Operator,
		ignoreProject: opt.IgnoreProject,
	}
	return &Machine{m: m}, nil
}

// Assemble builds the Alpine root, the schematic's layer, and the project's
// layer when it has one. force builds the layers again.
func (m *Machine) Assemble(ctx context.Context, force bool) error {
	return m.m.build(ctx, force)
}

// Plan returns the machine's h9 plan. It includes the host's credentials
// only when secrets is true.
func (m *Machine) Plan(secrets bool) (string, error) {
	p, err := m.m.plan(secrets)
	if err != nil {
		return "", err
	}
	return p.ToPlan()
}

// GuestPath returns p as the machine sees it: a path under the host's home
// at its path under /home/cube, and any other at its host path.
func (m *Machine) GuestPath(p string) (string, error) {
	_, guest, _, err := m.m.hostTarget(p)
	return guest, err
}

// Start starts h9 with the machine's plan, with prog in place of the plan's
// run line when it is given, and returns its console on pipes. The caller
// should read Stdout while the process runs, before Wait closes it.
func (m *Machine) Start(ctx context.Context, prog ...string) (*Process, error) {
	if err := m.m.ready(); err != nil {
		return nil, err
	}
	if err := m.m.prepare(); err != nil {
		return nil, err
	}
	stop, err := m.m.serve()
	if err != nil {
		return nil, err
	}
	cmd, err := m.m.command(ctx, prog...)
	if err != nil {
		stop()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout = nil, nil
	in, err := cmd.StdinPipe()
	if err != nil {
		stop()
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		stop()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		out.Close()
		stop()
		return nil, err
	}
	for _, f := range cmd.ExtraFiles {
		f.Close()
	}
	return &Process{cmd: cmd, stdin: in, stdout: out, stop: stop}, nil
}

// Process is a started machine.
type Process struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	stop      func()
	once      sync.Once
	waitError error
}

// Stdin is the machine's console input.
func (p *Process) Stdin() io.WriteCloser { return p.stdin }

// Stdout is the machine's console output.
func (p *Process) Stdout() io.ReadCloser { return p.stdout }

// Wait waits for h9 to end, then stops the gateway beside it. The context
// given to Start bounds the process.
func (p *Process) Wait() error {
	p.once.Do(func() {
		p.waitError = p.cmd.Wait()
		p.stop()
	})
	return p.waitError
}

// Kill kills h9.
func (p *Process) Kill() error {
	if p.cmd.Process == nil {
		return errors.New("process is not running")
	}
	return p.cmd.Process.Kill()
}
