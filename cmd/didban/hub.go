package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"didban/internal/agentapi"
	"didban/internal/config"
	"didban/internal/errgroup"
	"didban/internal/hub/actions"
	"didban/internal/hub/api"
	"didban/internal/hub/collect"
	"didban/internal/hub/live"
	"didban/internal/hub/loki"
	"didban/internal/hub/store"
	"didban/internal/pki"
	"didban/web"
)

const (
	pollInterval = 15 * time.Second
	// lokiBuffer and lokiBufferBytes bound undelivered Loki entries held in
	// memory, by count and by line plus label bytes.
	lokiBuffer      = 10_000
	lokiBufferBytes = 64 << 20
	// lokiDropReportEvery is how often a growing Loki drop count is logged.
	lokiDropReportEvery = time.Minute
)

func cmdHub(args []string, _, stderr io.Writer) int {
	flags := flag.NewFlagSet("hub", flag.ContinueOnError)
	flags.SetOutput(stderr)
	path := flags.String("config", "", "path to the hub config file")
	webDir := flags.String("web-dir", "", "serve the UI from this directory instead of the embedded build (development)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if *path == "" || flags.NArg() > 0 {
		fmt.Fprintln(stderr, "usage: didban hub -config PATH [-web-dir DIR]")
		return 2
	}
	cfg, err := config.LoadHub(*path)
	if err != nil {
		fmt.Fprintln(stderr, "hub:", err)
		return 1
	}
	if err := checkListen(cfg.Listen); err != nil {
		fmt.Fprintln(stderr, "hub:", err)
		return 1
	}
	ui, uiSource := web.Dist(), "embedded"
	if *webDir != "" {
		ui, uiSource = os.DirFS(*webDir), *webDir
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	log.Info("starting hub", "listen", cfg.Listen, "agents", len(cfg.Agents), "ui", uiSource)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := runHub(ctx, cfg, ui, log); err != nil {
		fmt.Fprintln(stderr, "hub:", err)
		return 1
	}
	return 0
}

// checkListen requires a host:port with a port. Wildcard hosts are allowed:
// inside the hub's container the process binds 0.0.0.0, and the compose port
// publish limits exposure to 192.168.51.33:8443 on the host.
func checkListen(addr string) error {
	if _, port, err := net.SplitHostPort(addr); err != nil || port == "" {
		return fmt.Errorf("listen %q must be host:port", addr)
	}
	return nil
}

// runHub runs collection and the HTTPS server until ctx ends. On the way out
// it stops the server, then the collectors, then the Loki pusher (whose final
// flush must see the collectors' last events), and only then closes the store.
func runHub(ctx context.Context, cfg config.Hub, ui fs.FS, log *slog.Logger) error {
	agents, err := hubAgents(cfg)
	if err != nil {
		return err
	}
	webCert, err := tls.LoadX509KeyPair(cfg.WebTLS.Cert, cfg.WebTLS.Key)
	if err != nil {
		return fmt.Errorf("load web certificate: %w", err)
	}
	st, err := store.Open(store.DefaultPath(cfg.DataDir))
	if err != nil {
		return err
	}
	defer st.Close()

	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return err
	}

	state := &collect.State{}
	fanout := &live.Fanout[collect.LogEvent]{}
	// No client Timeout: each push attempt and each query has its own deadline.
	pusher := loki.NewPusher(cfg.LokiURL, &http.Client{}, lokiBuffer, lokiBufferBytes)
	pusher.Log = log
	querier := loki.NewQuerier(cfg.LokiURL, &http.Client{})
	sink := &collect.Sink{
		Loki: pusher, Errors: st, Live: fanout, Log: log,
		Opt: errgroup.Options{AppRoots: cfg.AppRoots, GroupAccess500: cfg.GroupAccess500},
	}

	actionSvc := &actions.Service{Agents: map[string]actions.Agent{}, Store: st, BaseURL: cfg.PublicURL, Log: log}
	for _, a := range agents {
		if aa, ok := a.API.(actions.Agent); ok {
			actionSvc.Agents[a.Name] = aa
		}
	}

	alerts := newAlerting(cfg, st, state, log)
	actionSvc.Notify = alerts.settings
	sink.OnError = alerts.onError
	if cfg.PublicURL == "" {
		log.Warn("public_url is not set: alert messages will carry no links")
	}

	collectCtx, stopCollect := context.WithCancel(ctx)
	defer stopCollect()
	pushCtx, stopPush := context.WithCancel(context.Background())
	defer stopPush()

	// Runs that were still going when the hub last stopped are followed again.
	if err := actionSvc.Resume(collectCtx); err != nil {
		return err
	}

	var collectors sync.WaitGroup
	poller := &collect.Poller{Agents: agents, Store: st, State: state, Interval: pollInterval, Log: log}
	collectors.Go(func() { poller.Run(collectCtx) })
	collectors.Go(func() { alerts.run(collectCtx) })
	for _, a := range agents {
		p := &collect.Puller{
			Agent: a, Cursors: st, Sink: sink, Log: log,
			InitialBackfill: time.Duration(cfg.InitialBackfill),
		}
		collectors.Go(func() { p.Run(collectCtx) })
	}
	pushDone := make(chan struct{})
	go func() {
		defer close(pushDone)
		pusher.Run(pushCtx)
	}()
	reportDone := make(chan struct{})
	go func() {
		defer close(reportDone)
		t := time.NewTicker(lokiDropReportEvery)
		defer t.Stop()
		reportLokiDrops(pushCtx, t.C, pusher.Dropped, log)
	}()

	srv := &http.Server{
		Handler: api.New(api.Config{
			Store: st, Hosts: state, Logs: querier, Live: fanout,
			Auth: api.NewAuthManager(st, time.Now), Tokens: st, Version: version, Apps: cfg.Apps,
			Alerts: alerts.engine, Settings: alerts.settings, Actions: actionSvc, PublicURL: cfg.PublicURL,
			UI: ui, Now: time.Now, Log: log,
		}),
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{webCert}},
		// No WriteTimeout: live tails are long-lived.
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// Live tails end when the signal context does, so Shutdown can finish.
		BaseContext: func(net.Listener) context.Context { return ctx },
		ErrorLog:    slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ServeTLS(ln, "", "") }()
	log.Info("hub listening", "addr", ln.Addr().String())

	var runErr error
	select {
	case err := <-serveErr:
		runErr = err
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		if err := srv.Shutdown(shutCtx); err != nil {
			_ = srv.Close()
		}
		cancel()
		if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
			runErr = err
		}
	}

	stopCollect()
	collectors.Wait()
	actionSvc.Wait()
	stopPush()
	<-pushDone
	<-reportDone
	log.Info("hub stopped")
	return runErr
}

// reportLokiDrops logs the Loki drop total on each tick while it grows, so
// lost log entries show up in the hub log rather than only in a counter.
func reportLokiDrops(ctx context.Context, tick <-chan time.Time, dropped func() uint64, log *slog.Logger) {
	var last uint64
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
		}
		if d := dropped(); d != last {
			log.Warn("loki entries dropped", "total", d, "new", d-last)
			last = d
		}
	}
}

// hubAgents builds one mTLS client per configured agent. Each agent's
// certificate must be valid for its own name.
func hubAgents(cfg config.Hub) ([]collect.Agent, error) {
	agents := make([]collect.Agent, 0, len(cfg.Agents))
	for _, a := range cfg.Agents {
		tlsCfg, err := pki.ClientTLS(cfg.PKI.CA, cfg.PKI.Cert, cfg.PKI.Key, a.Name)
		if err != nil {
			return nil, fmt.Errorf("agent %s: %w", a.Name, err)
		}
		c, err := agentapi.NewClient(a.Address, tlsCfg)
		if err != nil {
			return nil, fmt.Errorf("agent %s: %w", a.Name, err)
		}
		agents = append(agents, collect.Agent{Name: a.Name, API: collect.NewClientAPI(c)})
	}
	return agents, nil
}
