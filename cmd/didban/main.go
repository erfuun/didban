// Command didban is the single binary for the Didban hub and agent.
package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strings"

	"didban/internal/pki"
)

// version is injected with -ldflags "-X main.version=...".
var version = "dev"

// command runs a subcommand with its arguments and returns the process exit status.
type command func(args []string, stdout, stderr io.Writer) int

// commands is the dispatch table; adding a subcommand is one entry here.
var commands = map[string]command{
	"agent":   cmdAgent,
	"hub":     cmdHub,
	"install": cmdInstall,
	"keys":    cmdKeys,
	"token":   cmdToken,
	"user":    cmdUser,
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

// agentFlags collects repeated -agent name[=ip] values.
type agentFlags []pki.AgentSpec

func (a *agentFlags) String() string { return "" }

func (a *agentFlags) Set(v string) error {
	name, ipStr, hasIP := strings.Cut(v, "=")
	spec := pki.AgentSpec{Name: name}
	if hasIP {
		if spec.IP = net.ParseIP(ipStr); spec.IP == nil {
			return fmt.Errorf("invalid agent IP %q", ipStr)
		}
	}
	*a = append(*a, spec)
	return nil
}

func cmdKeys(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "add-agent" {
		return cmdKeysAddAgent(args[1:], stdout, stderr)
	}
	if len(args) == 0 || args[0] != "init" {
		fmt.Fprintln(stderr, "usage: didban keys init -out DIR -hub-ip IP -agent NAME[=IP] ...")
		fmt.Fprintln(stderr, "       didban keys add-agent -dir DIR -agent NAME[=IP]")
		return 2
	}
	fs := flag.NewFlagSet("keys init", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", "", "output directory for certificates and keys")
	hubIP := fs.String("hub-ip", "", "hub IP address for the web certificate")
	var agents agentFlags
	fs.Var(&agents, "agent", "agent as NAME or NAME=IP (repeatable)")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	ip := net.ParseIP(*hubIP)
	if *out == "" || ip == nil || len(agents) == 0 {
		fmt.Fprintln(stderr, "keys init: -out, a valid -hub-ip and at least one -agent are required")
		return 2
	}
	if err := pki.Init(*out, ip, agents); err != nil {
		fmt.Fprintln(stderr, "keys init:", err)
		return 1
	}
	fmt.Fprintf(stdout, "wrote CA, hub and %d agent certificates to %s\n", len(agents), *out)
	return 0
}

// cmdKeysAddAgent issues one more agent certificate from the CA in -dir.
func cmdKeysAddAgent(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("keys add-agent", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "directory that holds ca.crt and ca.key (written by keys init)")
	var agents agentFlags
	fs.Var(&agents, "agent", "agent as NAME or NAME=IP")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dir == "" || len(agents) != 1 {
		fmt.Fprintln(stderr, "keys add-agent: -dir and exactly one -agent are required")
		return 2
	}
	if err := pki.AddAgent(*dir, agents[0]); err != nil {
		fmt.Fprintln(stderr, "keys add-agent:", err)
		return 1
	}
	fmt.Fprintf(stdout, "wrote agent-%s.crt and agent-%s.key to %s\n", agents[0].Name, agents[0].Name, *dir)
	return 0
}
