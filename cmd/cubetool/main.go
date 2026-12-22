// Cubetool is what a machine that builds a layer runs for the steps of a
// build. hypercube builds it for the machines' Linux. See package tool.
//
//	cubetool fetch [-cache DIR] URL TO SHA256
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"autonaut.tools/hypercube/internal/tool"
)

const usage = "usage: " + tool.Name + " fetch [-cache DIR] URL TO SHA256"

func main() {
	if len(os.Args) < 2 || os.Args[1] != "fetch" {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	flags := flag.NewFlagSet("fetch", flag.ExitOnError)
	flags.Usage = func() { fmt.Fprintln(os.Stderr, usage) }
	cache := flags.String("cache", "", "the directory of files by their hashes to read and keep")
	flags.Parse(os.Args[2:])
	if flags.NArg() != 3 {
		flags.Usage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := tool.Fetch(ctx, http.DefaultClient, flags.Arg(0), flags.Arg(1), flags.Arg(2), *cache, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", tool.Name, err)
		os.Exit(1)
	}
}
