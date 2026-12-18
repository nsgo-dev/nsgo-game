//go:build !js && !wasip1

// Command cloudsaved is experimental: its command-line interface may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Command cloudsaved runs the cloud save service as a standalone HTTP server, with slots in SQLite or Postgres.
//
//	cloudsaved init  -config cloudsave.yaml
//	cloudsaved serve -config cloudsave.yaml -keyset keys.yaml -sqlite saves.db -addr :8081
//	CLOUDSAVE_POSTGRES_DSN=postgres://... cloudsaved serve -config cloudsave.yaml -keyset keys.yaml -postgres
//
// init writes a configuration with the default settings. serve runs the service until SIGINT or SIGTERM. It verifies players' tokens with the key set file of the account service (the one accountsd genkey keeps), which it reads once at start, so restart it after adding a key to that file. It accepts only tokens for the configuration's audience ("cloudsave" by default), which devices get from the account service's refresh, and refuses to start when that audience is the key set's, which names the game's servers. With metrics set in the configuration, serve also answers GET /healthz, GET /readyz (200 while the database answers a ping, else 503) and GET /metrics (Prometheus text: requests by route and status with latency, live slots and stored bytes, and dropped audit records when admin is set) on that address, a listener of its own.
//
// When the configuration has an admin: block, serve also runs the admin listener it describes (package admin) on its own address, accepting operator sessions and the account service's "admin" bearer tokens, with the operator routes of cloudsave.Service.AdminRoutes to browse, download, restore and purge players' slots; without the block no admin route exists.
//
// Put the server behind TLS and a rate limiter, as for accountsd.
package main

import (
	"context"
	"database/sql"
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
	"path/filepath"
	"syscall"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console"
	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave"
	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave/pgstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/cloudsave/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// dsnEnv is the environment variable serve -postgres reads the database URL from, so the password stays off the command line.
const dsnEnv = "CLOUDSAVE_POSTGRES_DSN"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stderr, nil); err != nil {
		fmt.Fprintln(os.Stderr, "cloudsaved:", err)
		os.Exit(1)
	}
}

// run runs a command. ready, when set, receives the address serve listens on once it accepts connections.
func run(ctx context.Context, args []string, stderr io.Writer, ready func(addr string)) error {
	if len(args) == 0 {
		return errors.New("usage: cloudsaved init|serve [flags]")
	}
	switch args[0] {
	case "init":
		return runInit(args[1:], stderr)
	case "serve":
		return runServe(ctx, args[1:], stderr, ready)
	}
	return fmt.Errorf("unknown command %q: want init or serve", args[0])
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fl := flag.NewFlagSet("cloudsaved "+name, flag.ContinueOnError)
	fl.SetOutput(stderr)
	return fl
}

func runInit(args []string, stderr io.Writer) error {
	fl := newFlags("init", stderr)
	configPath := fl.String("config", "cloudsave.yaml", "configuration file to write")
	if err := fl.Parse(args); err != nil {
		return err
	}
	data, err := cloudsave.DefaultConfig().Marshal()
	if err != nil {
		return err
	}
	return writeNew(*configPath, data, 0o644)
}

func runServe(ctx context.Context, args []string, stderr io.Writer, ready func(string)) error {
	fl := newFlags("serve", stderr)
	configPath := fl.String("config", "cloudsave.yaml", "configuration file")
	keySetPath := fl.String("keyset", "keys.yaml", "the account service's key set file, to verify players' tokens with")
	sqlitePath := fl.String("sqlite", "", "SQLite database file")
	usePostgres := fl.Bool("postgres", false, "use the Postgres database in $"+dsnEnv)
	addr := fl.String("addr", ":8081", "address to listen on")
	if err := fl.Parse(args); err != nil {
		return err
	}
	data, err := os.ReadFile(*configPath)
	if err != nil {
		return err
	}
	cfg, err := cloudsave.ParseConfig(data)
	if err != nil {
		return fmt.Errorf("%s: %w", *configPath, err)
	}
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
		return fmt.Errorf("%s: audience %q is the game servers' audience in %s; set audience to one the account service lists in its audiences, such as %q", *configPath, audience, *keySetPath, cloudsave.DefaultAudience)
	}
	verifier, err := authtoken.NewVerifierFor(ks, audience)
	if err != nil {
		return fmt.Errorf("%s: %w", *keySetPath, err)
	}
	var store *sqlstore.Store
	switch {
	case *sqlitePath != "" && *usePostgres:
		return errors.New("choose -sqlite or -postgres, not both")
	case *sqlitePath != "":
		store, err = sqlitestore.Open(ctx, *sqlitePath)
	case *usePostgres:
		dsn := os.Getenv(dsnEnv)
		if dsn == "" {
			return fmt.Errorf("-postgres needs $%s", dsnEnv)
		}
		store, err = pgstore.Open(ctx, dsn)
	default:
		return errors.New("choose a database with -sqlite or -postgres")
	}
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	// The probes and the operators' statistics read through a handle of their own on SQLite, so a long write on the store's single connection neither fails /readyz nor waits behind a count, and no count holds the connection players wait for.
	probe := store.DB()
	if (cfg.Metrics != "" || cfg.Admin != nil) && *sqlitePath != "" && *sqlitePath != ":memory:" {
		reader, err := sqlitestore.OpenReader(ctx, *sqlitePath)
		if err != nil {
			return fmt.Errorf("metrics: %w", err)
		}
		defer func() { _ = reader.Close() }()
		probe = reader
	}

	log := slog.New(slog.NewJSONHandler(stderr, nil))
	svc, err := newService(cfg, store, verifier, probe, log)
	if err != nil {
		return err
	}
	requests := new(servicehealth.Requests)
	errorLog := slog.NewLogLogger(log.Handler(), slog.LevelWarn)
	health := newHealth(probe, requests, log)
	adm, err := startAdmin(ctx, cfg.Admin, *configPath, *addr, ks, svc.AdminRoutes(), health, log)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           requests.Wrap(svc.Handler()),
		ReadHeaderTimeout: 5 * time.Second,
		// A slot of up to 64 MiB has to arrive in time on a slow mobile link.
		ReadTimeout:    2 * time.Minute,
		WriteTimeout:   2 * time.Minute,
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 16 << 10,
		ErrorLog:       errorLog,
	}
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", *addr)
	if err != nil {
		if adm != nil {
			_ = adm.Shutdown(context.Background())
		}
		return err
	}
	errc := make(chan error, 2)
	var metrics *servicehealth.Server
	if cfg.Metrics != "" {
		if metrics, err = servicehealth.Listen(ctx, cfg.Metrics, health, errorLog); err != nil {
			_ = ln.Close()
			if adm != nil {
				_ = adm.Shutdown(context.Background())
			}
			return fmt.Errorf("metrics: %w", err)
		}
		go func() { errc <- metrics.Serve() }()
		log.Info("cloudsaved: serving metrics", "addr", metrics.Addr())
		if !servicehealth.Loopback(cfg.Metrics) {
			log.Warn("cloudsaved: the metrics listener is reachable beyond localhost; keep it off the public proxy", "addr", cfg.Metrics)
		}
	}
	go func() { errc <- srv.Serve(ln) }()
	log.Info("cloudsaved: serving", "addr", ln.Addr().String(), "maxSlotBytes", cfg.MaxSlotBytes, "maxSlots", cfg.MaxSlots, "keepVersions", cfg.KeepVersions)
	if ready != nil {
		ready(ln.Addr().String())
	}
	return waitAndShutdown(ctx, srv, metrics, errc, adm)
}

// newService returns the cloud save service on store, whose operator statistics count through probe, a handle on the store's database other than the store's own on SQLite, so no count holds the connection players' requests wait for.
func newService(cfg cloudsave.Config, store *sqlstore.Store, verifier *authtoken.Verifier, probe *sql.DB, log *slog.Logger) (*cloudsave.Service, error) {
	return cloudsave.New(cfg, cloudsave.Options{Store: store, Tokens: verifier, Logger: log, Stats: func(ctx context.Context) (cloudsave.Stats, error) {
		return sqlstore.ReadStats(ctx, probe)
	}})
}

// startAdmin starts the admin listener of the configuration's admin: block with the service's operator routes, its health and the operator console, or returns nil when there is none.
func startAdmin(ctx context.Context, c *admin.Config, configPath, playerAddr string, ks *authtoken.KeySet, routes []admin.Route, health admin.HealthSource, log *slog.Logger) (*admin.Listener, error) {
	if c == nil {
		return nil, nil
	}
	if c.Addr == playerAddr {
		return nil, fmt.Errorf("%s: admin.addr %s is the player-facing -addr; give the admin listener an address of its own", configPath, playerAddr)
	}
	tokens, err := authtoken.NewVerifierFor(ks, authtoken.AdminAudience)
	if err != nil {
		return nil, err
	}
	l, err := admin.Listen(ctx, *c, filepath.Dir(configPath), admin.ListenOptions{Service: "cloudsave", Tokens: tokens, Routes: routes, Logger: log, Health: health, Console: console.Serve})
	if err != nil {
		return nil, fmt.Errorf("%s: admin: %w", configPath, err)
	}
	return l, nil
}

// waitAndShutdown waits for the player or metrics listener (errc) or the admin listener to fail, or for ctx to end, then shuts them all down; metrics and adm may be nil.
func waitAndShutdown(ctx context.Context, srv *http.Server, metrics *servicehealth.Server, errc <-chan error, adm *admin.Listener) error {
	var adminErr <-chan error
	if adm != nil {
		adminErr = adm.Err()
	}
	var serveErr error
	select {
	case serveErr = <-errc:
	case serveErr = <-adminErr:
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if metrics != nil {
		_ = metrics.Shutdown(shutdown)
	}
	err := srv.Shutdown(shutdown)
	if adm != nil {
		err = errors.Join(err, adm.Shutdown(shutdown))
	}
	if serveErr != nil {
		return serveErr
	}
	return err
}

// writeNew writes a file that must not exist yet, so a configuration is never overwritten.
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
