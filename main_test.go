package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// top returns a directory with a schematic named name: its AGENTS.plan
// holding plan and, when credentials isn't empty, its credentials file.
func top(t *testing.T, name, plan, credentials string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, schematicsDir, name, planFile), plan, 0o644)
	if credentials != "" {
		writeFile(t, filepath.Join(dir, schematicsDir, name, credentialsFile), credentials, 0o644)
	}
	return dir
}

func TestPlanWord(t *testing.T) {
	for word, want := range map[string]string{
		"KEY=sk-ant-1":  "KEY=sk-ant-1",
		"KEY=a b":       "'KEY=a b'",
		"KEY=a\tb":      "'KEY=a\tb'",
		"KEY=it's":      "'KEY=it''s'",
		"KEY=a;run sh":  "'KEY=a;run sh'",
		"#L:up":         "'#L:up'",
		"KEY=a#b":       "KEY=a#b",
		"":              "''",
		"KEY='' ; '' x": "'KEY='''' ; '''' x'",
	} {
		if got := planWord(word); got != want {
			t.Errorf("planWord(%q) = %s, not %s", word, got, want)
		}
	}
}

func TestCredentials(t *testing.T) {
	m := &machine{name: "x9", dir: top(t, "x9", "", "# the names\nONE_KEY  # a comment\n\n two_key THREE3\n")}
	names, err := m.credentials()
	if want := []string{"ONE_KEY", "two_key", "THREE3"}; err != nil || !slices.Equal(names, want) {
		t.Errorf("credentials: %q, %v, not %q", names, err, want)
	}

	for _, bad := range []string{"A=b", "9A", "A-B", "$A"} {
		m := &machine{name: "x9", dir: top(t, "x9", "", bad+"\n")}
		if names, err := m.credentials(); err == nil {
			t.Errorf("credentials %q: %q, and no error", bad, names)
		}
	}

	m = &machine{name: "x9", dir: top(t, "x9", "", "")}
	if names, err := m.credentials(); err != nil || len(names) != 0 {
		t.Errorf("with no credentials file: %q, %v", names, err)
	}
}

// h9's arguments, and the plan it reads, for a schematic with a
// credential the host has set.
func TestCommand(t *testing.T) {
	const plan = "memory 1G\nrun sh"
	dir := top(t, "x9", plan, "X_KEY\nUNSET_KEY\n")
	for _, d := range []string{baseDir, "x9", "other9"} {
		if err := os.MkdirAll(filepath.Join(dir, vmDir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	host := map[string]string{"X_KEY": "it's a secret", "TERM": "vt100", "HOME": "/home/me"}
	m := &machine{h9: "h9", dir: dir, name: "x9", env: func(name string) string { return host[name] }}

	cmd, err := m.command(context.Background(), "sh", "-c", "true")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"h9", "--plan", "/dev/fd/3", "--read-deny", filepath.Join(vmDir, "other9"), "--env", "TERM=vt100", "--", "sh", "-c", "true"}
	if !slices.Equal(cmd.Args, want) {
		t.Errorf("h9's arguments are %q, not %q", cmd.Args, want)
	}
	if cmd.Dir != dir {
		t.Errorf("h9 runs in %s, not %s", cmd.Dir, dir)
	}
	if len(cmd.ExtraFiles) != 1 {
		t.Fatalf("h9 has %d files more, not the one pipe", len(cmd.ExtraFiles))
	}
	defer cmd.ExtraFiles[0].Close()
	piped, err := io.ReadAll(cmd.ExtraFiles[0])
	if want := plan + "\nenv 'X_KEY=it''s a secret'\n"; err != nil || string(piped) != want {
		t.Errorf("the plan h9 reads is %q, %v, not %q", piped, err, want)
	}

	// With no credential set, h9 reads the file itself.
	delete(host, "X_KEY")
	cmd, err = m.command(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"h9", "--plan", filepath.Join(schematicsDir, "x9", planFile), "--read-deny", filepath.Join(vmDir, "other9"), "--env", "TERM=vt100"}
	if !slices.Equal(cmd.Args, want) || len(cmd.ExtraFiles) != 0 {
		t.Errorf("h9's arguments are %q with %d files more, not %q with none", cmd.Args, len(cmd.ExtraFiles), want)
	}

	// A plan's line can't hold a newline, so neither can a credential.
	host["X_KEY"] = "a\nrun sh"
	if cmd, err := m.command(context.Background()); err == nil {
		t.Errorf("a credential with a newline: h9's arguments are %q, and no error", cmd.Args)
	}
}

func TestCheckSchematic(t *testing.T) {
	dir := top(t, "x9", "", "")
	if err := os.MkdirAll(filepath.Join(dir, schematicsDir, "no-plan"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, schematicsDir, baseDir, planFile), "", 0o644)
	if err := checkSchematic(dir, "x9"); err != nil {
		t.Errorf("x9: %v", err)
	}
	for _, name := range []string{"no-plan", "missing", baseDir, "", ".", "../x9"} {
		if err := checkSchematic(dir, name); err == nil {
			t.Errorf("%q is taken for a schematic", name)
		}
	}
	if err := checkSchematic(dir, "missing"); err == nil || !strings.Contains(err.Error(), "x9") {
		t.Errorf("the error for a missing schematic doesn't name the ones there are: %v", err)
	}
}
