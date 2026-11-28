package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"didban/internal/hub/auth"
	"didban/internal/hub/store"
)

func cmdUser(args []string, stdout, stderr io.Writer) int {
	return runUser(args, os.Stdin, stdout, stderr)
}

func runUser(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] != "set-password" {
		fmt.Fprintln(stderr, "usage: didban user set-password -data DIR")
		return 2
	}
	fs := flag.NewFlagSet("user set-password", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data", "", "hub data directory")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if *dataDir == "" {
		fmt.Fprintln(stderr, "usage: didban user set-password -data DIR")
		return 2
	}

	pw, err := readPassword(stdin, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "user set-password:", err)
		return 1
	}
	hash, err := auth.HashPassword(pw)
	if err != nil {
		fmt.Fprintln(stderr, "user set-password:", err)
		return 1
	}
	st, err := store.Open(store.DefaultPath(*dataDir))
	if err != nil {
		fmt.Fprintln(stderr, "user set-password:", err)
		return 1
	}
	defer st.Close()
	if err := st.SetAdminPassword(context.Background(), hash); err != nil {
		fmt.Fprintln(stderr, "user set-password:", err)
		return 1
	}
	fmt.Fprintln(stdout, "admin password updated")
	return 0
}

// readPassword prompts twice on a terminal (no echo), or reads one line when
// stdin is piped. The password is never echoed or logged.
func readPassword(stdin io.Reader, prompts io.Writer) (string, error) {
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(prompts, "New admin password: ")
		first, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(prompts)
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		fmt.Fprint(prompts, "Repeat password: ")
		second, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(prompts)
		if err != nil {
			return "", fmt.Errorf("read password: %w", err)
		}
		if string(first) != string(second) {
			return "", errors.New("passwords do not match")
		}
		return string(first), nil
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && (err != io.EOF || line == "") {
		return "", errors.New("no password on stdin")
	}
	return strings.TrimRight(line, "\r\n"), nil
}
