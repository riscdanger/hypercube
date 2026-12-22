package hypercube

import (
	"bytes"
	"os"
	"testing"
)

// The execution-host daemon sends framed binary data over its standard
// input and output. h9's console must pass those bytes as bytes when both
// ends are pipes, not lines or edited text.
func TestExecHostStdio(t *testing.T) {
	m := scratch(t, "dshhost")
	var want []byte
	for range 4 {
		for b := range 256 {
			want = append(want, byte(b))
		}
	}
	stop, err := m.serve()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	cmd, err := m.command(deadline(t), "cat")
	if err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	cmd.Stdin = bytes.NewReader(want)
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	cmd.Env = append(os.Environ(), hostOnly+"=1")
	err = cmd.Run()
	for _, f := range cmd.ExtraFiles {
		f.Close()
	}
	if err != nil {
		t.Fatalf("h9: %v\n%s", err, &stderr)
	}
	if got := out.Bytes(); !bytes.Equal(got, want) {
		t.Fatalf("the console changed %d bytes into %d\n%s", len(want), len(got), &stderr)
	}
}
