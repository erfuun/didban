// Command didban is the single binary for the Didban hub and agent.
package main

import (
	"fmt"
	"io"
	"os"
	"sort"
)

// version is injected with -ldflags "-X main.version=...".
var version = "dev"

// command runs a subcommand with its arguments and returns the process exit status.
type command func(args []string, stdout, stderr io.Writer) int

// commands is the dispatch table; adding a subcommand is one entry here.
var commands = map[string]command{
	"version": cmdVersion,
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "didban: unknown command %q\n", args[0])
		usage(stderr)
		return 2
	}
	return cmd(args[1:], stdout, stderr)
}

func usage(w io.Writer) {
	names := make([]string, 0, len(commands))
	for n := range commands {
		names = append(names, n)
	}
	sort.Strings(names)
	fmt.Fprintln(w, "usage: didban <command> [args]")
	fmt.Fprintln(w, "commands:")
	for _, n := range names {
		fmt.Fprintln(w, "  "+n)
	}
}

func cmdVersion(_ []string, stdout, _ io.Writer) int {
	fmt.Fprintln(stdout, version)
	return 0
}
