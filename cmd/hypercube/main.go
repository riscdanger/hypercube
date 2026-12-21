// Hypercube builds and runs h9 machines for coding harnesses, one machine
// to a harness, on the project it is run in. See package hypercube.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

	"autonaut.tools/hypercube"
)

func main() {
	err := hypercube.Command(os.Args[0], os.Args[1:]).Execute()
	// A machine's exit status is this program's, and h9 has said why.
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		os.Exit(exit.ExitCode())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "hypercube:", err)
		os.Exit(1)
	}
}
