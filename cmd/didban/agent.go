package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"didban/internal/agent"
	"didban/internal/agent/actions"
	"didban/internal/agent/checks"
	"didban/internal/agent/docker"
	"didban/internal/agent/dockerexec"
	"didban/internal/agent/host"
	"didban/internal/agent/journal"
	"didban/internal/agent/postgres"
	"didban/internal/agent/systemd"
	"didban/internal/config"
	"didban/internal/pki"
)

const (
	statsInterval   = 15 * time.Second
	shutdownTimeout = 10 * time.Second
)

func cmdAgent(args []string, _, stderr io.Writer) int {
	fs := flag.NewFlagSet("agent", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", "", "path to the agent config file")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *path == "" {
		fmt.Fprintln(stderr, "usage: didban agent -config PATH")
		return 2
	}
	cfg, err := config.LoadAgent(*path)
	if err != nil {
		fmt.Fprintln(stderr, "agent:", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := runAgent(ctx, cfg); err != nil {
		fmt.Fprintln(stderr, "agent:", err)
		return 1
	}
	return 0
}

func runAgent(ctx context.Context, cfg config.Agent) error {
	tlsCfg, err := pki.ServerTLS(cfg.TLS.CA, cfg.TLS.Cert, cfg.TLS.Key)
	if err != nil {
		return err
	}
	hostR := &host.Reader{Root: cfg.ProcRoot, Statfs: host.Statfs}

	var dockerSrc agent.DockerSource // stays a nil interface when Docker is disabled
	if cfg.Docker {
		src, err := docker.New()
		if err != nil {
			return err
		}
		dockerSrc = src
		go src.RunStats(ctx, statsInterval)
	}

	var checkSrc agent.CheckSource // stays a nil interface when no check is enabled
	if cfg.Checks.Any() {
		deps := checks.Deps{}
		if cfg.Checks.Systemd {
			deps.Units = checks.DBusUnits{}
		}
		if len(cfg.Checks.Backups) > 0 {
			deps.BackupUnits = systemd.Reader{Bus: systemd.DBus{}, Patterns: cfg.Checks.Backups, BackupPatterns: cfg.Checks.Backups}
		}
		if cfg.Checks.Postgres {
			pgc := postgres.Config{SocketDir: cfg.Postgres.SocketDir, Port: cfg.Postgres.Port, User: cfg.Postgres.User, Database: cfg.Postgres.Database}
			deps.PGPing = func(ctx context.Context) error { return postgres.Ping(ctx, pgc) }
		}
		if len(cfg.Checks.Exec) > 0 {
			// Fails at startup, not at the first run, in a noexec build.
			ex, err := dockerexec.New()
			if err != nil {
				return fmt.Errorf("checks.exec: %w", err)
			}
			deps.Exec = ex
		}
		list, err := checks.Catalog(cfg.Checks, deps)
		if err != nil {
			return err
		}
		runner := checks.NewRunner(list, nil)
		checkSrc = runner
		go runner.Run(ctx)
	}

	var actionSrc agent.ActionSource // stays a nil interface unless actions are configured
	if len(cfg.Actions) > 0 {
		// Fails at startup, not at the first run, in a noexec build.
		ex, err := dockerexec.New()
		if err != nil {
			return fmt.Errorf("actions: %w", err)
		}
		actionSrc = actions.New(ctx, actions.Catalog(cfg.Actions), ex, nil)
	}

	var unitSrc agent.UnitSource // stays a nil interface when no units are configured
	if len(cfg.Units) > 0 {
		unitSrc = systemd.Reader{Bus: systemd.DBus{}, Patterns: cfg.Units, BackupPatterns: cfg.Checks.Backups}
	}

	var journalSrc agent.JournalSource // stays a nil interface without journald logs
	if cfg.Journal {
		// Fails at startup, not at the first poll, in a nojournal build.
		js, err := journal.New(unitSrc)
		if err != nil {
			return fmt.Errorf("journal: %w", err)
		}
		journalSrc = js
	}

	var pgSrc agent.PostgresSource // stays a nil interface without a database
	if pg := cfg.Postgres; pg != nil {
		col := &postgres.Collector{Config: postgres.Config{
			SocketDir: pg.SocketDir, Port: pg.Port, User: pg.User, Database: pg.Database,
		}}
		pgSrc = col
		go col.Run(ctx)
	}

	ln, err := agent.Listen(cfg.Listen)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler: agent.NewServerWith(agent.Options{
			Name: cfg.Name, Host: hostR, Docker: dockerSrc, Checks: checkSrc, Units: unitSrc, Postgres: pgSrc, Journal: journalSrc, Actions: actionSrc,
		}),
		TLSConfig: tlsCfg,
		// No WriteTimeout: log follows are long-lived.
		ReadHeaderTimeout: 10 * time.Second,
		// Shutdown cancels in-flight requests, which ends log follows.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ServeTLS(ln, "", "") }()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}
	shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		_ = srv.Close()
	}
	if err := <-serveErr; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
