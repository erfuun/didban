package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"text/tabwriter"
	"time"

	"didban/internal/hub/auth"
	"didban/internal/hub/store"
)

func cmdToken(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		tokenUsage(stderr)
		return 2
	}
	switch args[0] {
	case "create":
		return cmdTokenCreate(args[1:], stdout, stderr)
	case "list":
		return cmdTokenList(args[1:], stdout, stderr)
	case "revoke":
		return cmdTokenRevoke(args[1:], stdout, stderr)
	default:
		tokenUsage(stderr)
		return 2
	}
}

func tokenUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: didban token create -data DIR -name NAME")
	fmt.Fprintln(w, "       didban token list   -data DIR")
	fmt.Fprintln(w, "       didban token revoke -data DIR -name NAME")
}

func cmdTokenCreate(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("token create", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data", "", "hub data directory")
	name := fs.String("name", "", "token name")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dataDir == "" || *name == "" || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "usage: didban token create -data DIR -name NAME")
		return 2
	}
	plain, hash, err := auth.NewAPIToken()
	if err != nil {
		fmt.Fprintln(stderr, "token create:", err)
		return 1
	}
	st, err := store.Open(store.DefaultPath(*dataDir))
	if err != nil {
		fmt.Fprintln(stderr, "token create:", err)
		return 1
	}
	defer st.Close()
	if _, err := st.CreateAPIToken(context.Background(), *name, hash, time.Now().UTC()); err != nil {
		fmt.Fprintln(stderr, "token create:", err)
		return 1
	}
	fmt.Fprintln(stdout, plain)
	return 0
}

func cmdTokenList(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("token list", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data", "", "hub data directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dataDir == "" || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "usage: didban token list -data DIR")
		return 2
	}
	st, err := store.Open(store.DefaultPath(*dataDir))
	if err != nil {
		fmt.Fprintln(stderr, "token list:", err)
		return 1
	}
	defer st.Close()
	tokens, err := st.ListAPITokens(context.Background())
	if err != nil {
		fmt.Fprintln(stderr, "token list:", err)
		return 1
	}
	tw := tabwriter.NewWriter(stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tCREATED\tLAST USED")
	for _, t := range tokens {
		last := "never"
		if !t.LastUsed.IsZero() {
			last = t.LastUsed.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", t.Name, t.CreatedAt.UTC().Format(time.RFC3339), last)
	}
	_ = tw.Flush()
	return 0
}

func cmdTokenRevoke(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("token revoke", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data", "", "hub data directory")
	name := fs.String("name", "", "token name")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *dataDir == "" || *name == "" || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "usage: didban token revoke -data DIR -name NAME")
		return 2
	}
	st, err := store.Open(store.DefaultPath(*dataDir))
	if err != nil {
		fmt.Fprintln(stderr, "token revoke:", err)
		return 1
	}
	defer st.Close()
	if err := st.DeleteAPIToken(context.Background(), *name); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			fmt.Fprintf(stderr, "token revoke: token %q not found\n", *name)
			return 1
		}
		fmt.Fprintln(stderr, "token revoke:", err)
		return 1
	}
	fmt.Fprintf(stdout, "token %q revoked\n", *name)
	return 0
}
