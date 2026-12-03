package main

import (
	"flag"
	"fmt"
	"io"
	"net"
	"strings"

	"didban/internal/install"
)

const installUsage = `usage: didban install hub -hub-ip IP [-name NAME] [-db NAME=IP]... [-agent NAME=IP]... [flags]
       didban install agent -bundle FILE

hub    installs the agent and the hub on this host (run as root) and writes one
       bundle per -db / -agent host to /etc/didban/bundles.
agent  installs an agent on another host from such a bundle.`

func cmdInstall(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, installUsage)
		return 2
	}
	sys, err := install.NewSys(version, stdout)
	if err != nil {
		fmt.Fprintln(stderr, "install:", err)
		return 1
	}
	return runInstall(sys, args, stderr)
}

// remoteFlags collects repeated NAME=IP values.
type remoteFlags struct {
	db   bool
	list *[]install.RemoteAgent
}

func (r remoteFlags) String() string { return "" }

func (r remoteFlags) Set(v string) error {
	name, ipStr, ok := strings.Cut(v, "=")
	ip := net.ParseIP(ipStr)
	if !ok || name == "" || ip == nil {
		return fmt.Errorf("%q must look like NAME=IP", v)
	}
	*r.list = append(*r.list, install.RemoteAgent{Name: name, IP: ip, DB: r.db})
	return nil
}

type appFlags []install.AppLabel

func (a *appFlags) String() string { return "" }

func (a *appFlags) Set(v string) error {
	p, l, ok := strings.Cut(v, "=")
	if !ok || p == "" || l == "" {
		return fmt.Errorf("%q must look like PROJECT=Label", v)
	}
	*a = append(*a, install.AppLabel{Project: p, Label: l})
	return nil
}

func runInstall(sys *install.Sys, args []string, stderr io.Writer) int {
	switch args[0] {
	case "hub":
		fs := flag.NewFlagSet("install hub", flag.ContinueOnError)
		fs.SetOutput(stderr)
		hubIP := fs.String("hub-ip", "", "IP address of this host that the UI is published on (required)")
		name := fs.String("name", "risweb", "name of the agent on this host")
		image := fs.String("image", "", "hub image (default: the release image of this version, or didban:local for a dev build)")
		tz := fs.String("timezone", "UTC", "IANA time zone of the daily summary")
		skip := fs.Bool("skip-password", false, "do not ask for the admin password")
		var opts install.HubOptions
		fs.Var(remoteFlags{db: true, list: &opts.Remote}, "db", "a PostgreSQL host as NAME=IP (repeatable)")
		fs.Var(remoteFlags{list: &opts.Remote}, "agent", "another host as NAME=IP (repeatable)")
		var apps appFlags
		fs.Var(&apps, "app", "Compose project label as PROJECT=Label (repeatable)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		opts.HubIP = net.ParseIP(*hubIP)
		opts.Name, opts.Image, opts.Timezone, opts.SkipPassword, opts.Apps = *name, *image, *tz, *skip, apps
		if err := sys.InstallHub(opts); err != nil {
			fmt.Fprintln(stderr, "install hub:", err)
			return 1
		}
		return 0
	case "agent":
		fs := flag.NewFlagSet("install agent", flag.ContinueOnError)
		fs.SetOutput(stderr)
		bundle := fs.String("bundle", "", "bundle written by `didban install hub` (required)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if err := sys.InstallAgent(*bundle); err != nil {
			fmt.Fprintln(stderr, "install agent:", err)
			return 1
		}
		return 0
	}
	fmt.Fprintln(stderr, installUsage)
	return 2
}
