package hypercube

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testMachineOptions(t *testing.T) MachineOptions {
	t.Helper()
	top := t.TempDir()
	schematics := filepath.Join(top, schematicsDir)
	writeFile(t, filepath.Join(schematics, "test.star"), `hyper9(run = ["sh"])`, 0o644)
	home := t.TempDir()
	project := filepath.Join(home, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	return MachineOptions{
		H9:         "/bin/true",
		Top:        top,
		Schematics: schematics,
		Schematic:  "test",
		Project:    project,
		Home:       home,
		Data:       filepath.Join(home, ".h9", "cube"),
	}
}

func TestOperatorCube(t *testing.T) {
	opt := testMachineOptions(t)
	// The project's files are invalid. With an operator cube they must not be
	// read, and its own lines must be in place of theirs.
	writeFile(t, filepath.Join(opt.Project, projectCubeFile), "this is not a cube\n", 0o644)
	writeFile(t, filepath.Join(opt.Project, planFile), "env PROJECT=1\n", 0o644)
	writeFile(t, filepath.Join(opt.Project, buildPlanFile), "run /bin/false\n", 0o644)
	opt.Operator = `hyper9(memory = "2G", env = {"OPERATOR": "1"})`
	m, err := Open(opt)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := m.Plan(false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan, "# "+operatorCubeFile+"\n") {
		t.Errorf("the operator cube is not in the plan:\n%s", plan)
	}
	if !strings.Contains(plan, "memory 2G\n") || !strings.Contains(plan, "env OPERATOR=1\n") {
		t.Errorf("the operator's lines are not in the plan:\n%s", plan)
	}
	if strings.Contains(plan, "PROJECT=1") {
		t.Errorf("the ignored project's lines are in the plan:\n%s", plan)
	}
}

func TestIgnoreProject(t *testing.T) {
	opt := testMachineOptions(t)
	writeFile(t, filepath.Join(opt.Project, projectCubeFile), "this is not a cube\n", 0o644)
	writeFile(t, filepath.Join(opt.Project, planFile), "env PROJECT=1\n", 0o644)
	writeFile(t, filepath.Join(opt.Project, buildPlanFile), "run /bin/false\n", 0o644)
	opt.IgnoreProject = true
	m, err := Open(opt)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := m.Plan(false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plan, "PROJECT=1") || strings.Contains(plan, "# "+projectCubeFile) {
		t.Errorf("the ignored project's lines are in the plan:\n%s", plan)
	}
}

func TestOperatorCubeRefusesBuild(t *testing.T) {
	opt := testMachineOptions(t)
	opt.Operator = `hyper9(build = [sh("true")])`
	m, err := Open(opt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Plan(false); err == nil || !strings.Contains(err.Error(), "build is not allowed") {
		t.Errorf("an operator cube with build: %v", err)
	}
}

func TestOperatorCubeRefusesCredentials(t *testing.T) {
	opt := testMachineOptions(t)
	opt.Operator = `hyper9(credentials = ["X_KEY"])`
	m, err := Open(opt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Plan(false); err == nil || !strings.Contains(err.Error(), "only a schematic") {
		t.Errorf("an operator cube with credentials: %v", err)
	}
}

func TestGuestPath(t *testing.T) {
	opt := testMachineOptions(t)
	m, err := Open(opt)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := m.GuestPath(opt.Project); err != nil || got != "/home/cube/project" {
		t.Errorf("GuestPath(project) = %q, %v", got, err)
	}
	if got, err := m.GuestPath("/opt/elsewhere"); err != nil || got != "/opt/elsewhere" {
		t.Errorf("GuestPath(/opt/elsewhere) = %q, %v", got, err)
	}
}

func TestStart(t *testing.T) {
	h9, linux := os.Getenv("H9"), os.Getenv("H9_LINUX")
	if h9 == "" || linux == "" {
		t.Skip("set H9 and H9_LINUX to start a machine")
	}
	opt := testMachineOptions(t)
	opt.H9 = h9
	opt.Operator = `hyper9(env = {"OPERATOR": "1"})`
	writeFile(t, filepath.Join(opt.Project, projectCubeFile), "this is not a cube\n", 0o644)
	writeFile(t, filepath.Join(opt.Project, planFile), "env PROJECT=1\n", 0o644)
	if err := os.CopyFS(filepath.Join(opt.Data, sharedDir, baseDir), os.DirFS(linux)); err != nil {
		t.Fatal(err)
	}
	layer := filepath.Join(opt.Data, sharedDir, "test", layerDir)
	if err := os.MkdirAll(layer, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(opt.Data, sharedDir, "test", stampFile), "test\n", 0o644)
	writeFile(t, filepath.Join(opt.Data, sharedDir, "test", buildPlanFile), "run /bin/true\n", 0o644)
	m, err := Open(opt)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	if err := m.Assemble(ctx, false); err != nil {
		t.Fatal(err)
	}
	p, err := m.Start(ctx, "/bin/sh", "-c", "echo hi")
	if err != nil {
		t.Fatal(err)
	}
	out := make(chan []byte, 1)
	go func() {
		data, _ := io.ReadAll(p.Stdout())
		out <- data
	}()
	if err := p.Wait(); err != nil {
		t.Fatalf("the machine: %v", err)
	}
	if got := string(<-out); got != "hi\n" {
		t.Errorf("the program printed %q", got)
	}
}
