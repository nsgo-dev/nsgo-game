//go:build !js && !wasip1

// Command analyticsd is experimental: its command-line interface may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Command analyticsd runs the self-hosted analytics collector as a standalone
// HTTP server, persisting deduplicated events to daily UTC JSON Lines files
// (-data) or PostgreSQL (-postgres / ANALYTICS_POSTGRES_DSN).
//
//	analyticsd init  -config analytics.yaml -catalog catalog.yaml
//	analyticsd serve -config analytics.yaml -catalog catalog.yaml -keyset keys.yaml -data events -addr :8083
//	ANALYTICS_POSTGRES_DSN=postgres://... analyticsd serve -config analytics.yaml -catalog catalog.yaml -keyset keys.yaml -addr :8083
//
// init writes a starter collector configuration and optional event catalog YAML
// without overwriting existing files. serve runs until SIGINT or SIGTERM,
// serving POST /v1/events (gzip or plain JSON Lines, idempotent by install+seq)
// and POST /v1/properties (authenticated per-account custom scalar properties).
// When -keyset is provided, Authorization: Bearer account tokens are verified
// for the configuration's audience ("analytics" by default) and refused when
// that audience matches the game servers' audience in the key set. With metrics
// set in the configuration, serve also serves GET /healthz, GET /readyz and
// GET /metrics on that dedicated address.
package main

import (
	"context"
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
	"syscall"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics/pgstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "analyticsd:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: analyticsd init|serve [flags]")
	}
	switch args[0] {
	case "init":
		return runInit(args[1:], stdout, stderr)
	case "serve":
		return runServe(ctx, args[1:], stderr)
	default:
		return fmt.Errorf("unknown command %q: want init or serve", args[0])
	}
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fl := flag.NewFlagSet("analyticsd "+name, flag.ContinueOnError)
	fl.SetOutput(stderr)
	return fl
}

func starterConfig() analytics.Config {
	return analytics.Config{
		Version:        analytics.ConfigVersion,
		Audience:       analytics.DefaultAudience,
		RetainDays:     90,
		MaxBatchBytes:  analytics.DefaultMaxBatchBytes,
		MaxBatchEvents: analytics.DefaultMaxBatchEvents,
	}
}

func starterCatalog() *analytics.Catalog {
	return &analytics.Catalog{
		Version:       analytics.CatalogVersion,
		UnknownEvents: analytics.UnknownEventsAccept,
		Events: []analytics.EventSpec{
			{
				Name:        "level_complete",
				Description: "Player completed a level",
				Properties: []analytics.PropertySpec{
					{Name: "level", Type: analytics.PropertyNumber, Required: true},
					{Name: "won", Type: analytics.PropertyBool},
				},
			},
		},
	}
}

func runInit(args []string, stdout, stderr io.Writer) error {
	fl := newFlags("init", stderr)
	configPath := fl.String("config", "analytics.yaml", "collector configuration file to write")
	catalogPath := fl.String("catalog", "", "optional starter event catalog YAML file to write")
	if err := fl.Parse(args); err != nil {
		return err
	}
	cfgData, err := analytics.EncodeConfig(starterConfig())
	if err != nil {
		return err
	}
	if err := writeNew(*configPath, cfgData, 0o644); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, "wrote %s\n", *configPath)
	if *catalogPath != "" {
		catData, err := analytics.EncodeCatalog(starterCatalog())
		if err != nil {
			return err
		}
		if err := writeNew(*catalogPath, catData, 0o644); err != nil {
			return err
		}
		_, _ = fmt.Fprintf(stdout, "wrote %s\n", *catalogPath)
	}
	return nil
}

func runServe(ctx context.Context, args []string, stderr io.Writer) error {
	fl := newFlags("serve", stderr)
	configPath := fl.String("config", "", "optional collector configuration YAML file")
	catalogPath := fl.String("catalog", "", "optional event catalog YAML file")
	keySetPath := fl.String("keyset", "", "optional account service key set YAML file for verifying bearer tokens")
	dataDir := fl.String("data", "", "directory for daily JSON Lines files and profiles.json")
	postgresDSN := fl.String("postgres", "", "Postgres DSN (defaults to ANALYTICS_POSTGRES_DSN)")
	addr := fl.String("addr", ":8083", "address to listen on")
	syncWrites := fl.Bool("sync", false, "fsync daily files after each batch write")
	if err := fl.Parse(args); err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(stderr, nil))

	cfg := starterConfig()
	if *configPath != "" {
		raw, err := os.ReadFile(*configPath)
		if err != nil {
			return err
		}
		parsed, err := analytics.ParseConfig(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", *configPath, err)
		}
		cfg = parsed
	}

	var catalog *analytics.Catalog
	if *catalogPath != "" {
		raw, err := os.ReadFile(*catalogPath)
		if err != nil {
			return err
		}
		cat, err := analytics.ParseCatalog(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", *catalogPath, err)
		}
		catalog = cat
	}

	var verifier analytics.TokenVerifier
	if *keySetPath != "" {
		ksData, err := os.ReadFile(*keySetPath)
		if err != nil {
			return err
		}
		ks, err := authtoken.ParseKeySet(ksData)
		if err != nil {
			return fmt.Errorf("%s: %w", *keySetPath, err)
		}
		audience := cfg.TokenAudience()
		if audience == ks.Audience {
			return fmt.Errorf("audience %q is the game servers' audience in %s; set audience to one the account service lists in its audiences, such as %q", audience, *keySetPath, analytics.DefaultAudience)
		}
		v, err := authtoken.NewVerifierFor(ks, audience)
		if err != nil {
			return err
		}
		v.Leeway = 5 * time.Second
		verifier = v
	} else if cfg.RequireAuth {
		return errors.New("-keyset is required when requireAuth is true")
	}

	if *postgresDSN == "" {
		*postgresDSN = os.Getenv("ANALYTICS_POSTGRES_DSN")
	}
	selected := 0
	if *dataDir != "" {
		selected++
	}
	if *postgresDSN != "" {
		selected++
	}
	if selected != 1 {
		return errors.New("choose exactly one of -data or -postgres (ANALYTICS_POSTGRES_DSN may supply -postgres)")
	}

	var sink analytics.Sink
	var closer io.Closer
	var ready func(context.Context) error
	if *dataDir != "" {
		fsink, err := analytics.OpenFileSink(analytics.FileSinkOptions{
			Dir:    *dataDir,
			Retain: cfg.RetainDays,
			Sync:   *syncWrites,
		})
		if err != nil {
			return err
		}
		sink, closer = fsink, fsink
		ready = dirReady(*dataDir)
	} else {
		pg, err := pgstore.Open(ctx, *postgresDSN)
		if err != nil {
			return err
		}
		sink, closer = pg, pg
		ready = pg.DB().PingContext
	}
	defer func() { _ = closer.Close() }()

	svc, err := analytics.NewService(analytics.ServiceOptions{
		Sink:           sink,
		Catalog:        catalog,
		Tokens:         verifier,
		RequireAuth:    cfg.RequireAuth,
		MaxBatchBytes:  cfg.MaxBatchBytes,
		MaxBatchEvents: cfg.MaxBatchEvents,
		AllowedOrigins: cfg.AllowedOrigins,
	})
	if err != nil {
		return err
	}

	requests := new(servicehealth.Requests)
	errorLog := slog.NewLogLogger(log.Handler(), slog.LevelWarn)
	srv := &http.Server{
		Handler:           requests.Wrap(svc.Handler()),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          errorLog,
	}

	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", *addr)
	if err != nil {
		return err
	}
	errc := make(chan error, 2)
	var metrics *servicehealth.Server
	if cfg.Metrics != "" {
		health := servicehealth.New(ready)
		health.AddCollector(requests.Collect)
		if metrics, err = servicehealth.Listen(ctx, cfg.Metrics, health, errorLog); err != nil {
			_ = ln.Close()
			return fmt.Errorf("metrics: %w", err)
		}
		go func() { errc <- metrics.Serve() }()
		log.Info("analyticsd: serving metrics", "addr", metrics.Addr())
		if !servicehealth.Loopback(cfg.Metrics) {
			log.Warn("analyticsd: metrics listener is reachable beyond localhost; keep it off the public proxy", "addr", cfg.Metrics)
		}
	}

	go func() { errc <- srv.Serve(ln) }()
	log.Info("analyticsd: serving", "addr", ln.Addr().String())

	var serveErr error
	select {
	case serveErr = <-errc:
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if metrics != nil {
		_ = metrics.Shutdown(shutdown)
	}
	err = srv.Shutdown(shutdown)
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return serveErr
	}
	return err
}

func dirReady(dir string) func(context.Context) error {
	return func(context.Context) error {
		fi, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
		return nil
	}
}

func writeNew(path string, data []byte, perm fs.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
