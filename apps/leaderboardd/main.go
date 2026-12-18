//go:build !js && !wasip1

// Command leaderboardd is experimental: its command-line interface may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Command leaderboardd runs the self-hosted leaderboard service as a standalone HTTP server, persisting scores in Postgres, SQLite or a directory of JSON Lines files.
//
//	leaderboardd init   -config leaderboards.yaml
//	leaderboardd genkey -key server.pem
//	leaderboardd serve  -config leaderboards.yaml -keyset keys.yaml -data scores -addr :8082
//	LEADERBOARD_POSTGRES_DSN=postgres://... leaderboardd serve -config leaderboards.yaml -keyset keys.yaml -addr :8082
//
// init writes a configuration with one all-time high-score board to edit. genkey writes a new game server signing key for score proofs and prints the serverKeys entry to add to the configuration; the game server reads the key with authtoken.ParsePrivateKey and signs with selfhost.NewProofSigner. serve runs the service until SIGINT or SIGTERM, verifying player tokens with the account service's key set file (accountsd genkey writes it). It accepts only tokens for the configuration's audience ("leaderboard" by default), which devices get from the account service's refresh, and refuses to start when that audience is the key set's, which names the game's servers. With metrics set in the configuration, serve also answers GET /healthz, GET /readyz (200 while the database answers a ping, or while the -data directory is there, else 503) and GET /metrics (Prometheus text: requests by route and status with latency, entries per board, and dropped audit records when admin is set) on that address, a listener of its own.
//
// When the configuration has an admin: block, serve also runs the admin listener it describes (package admin) on its own address, accepting operator sessions and the account service's "admin" bearer tokens, with the leaderboard's operator routes (selfhost.Service.AdminRoutes: list boards and entries, delete or hide an account's entries, reset a board); without the block no admin route exists.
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
	"path/filepath"
	"syscall"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/pgstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "leaderboardd:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: leaderboardd init|genkey|serve [flags]")
	}
	switch args[0] {
	case "init":
		return runInit(args[1:], stderr)
	case "genkey":
		return runGenkey(args[1:], stdout, stderr)
	case "serve":
		return runServe(ctx, args[1:], stderr)
	}
	return fmt.Errorf("unknown command %q: want init, genkey or serve", args[0])
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fl := flag.NewFlagSet("leaderboardd "+name, flag.ContinueOnError)
	fl.SetOutput(stderr)
	return fl
}

// starterConfig is the configuration init writes.
func starterConfig() selfhost.Config {
	return selfhost.Config{
		Version:  selfhost.ConfigVersion,
		Audience: selfhost.DefaultAudience,
		Boards:   []selfhost.Board{{Name: "high-score", Order: selfhost.Descending, Reset: selfhost.AllTime}},
	}
}

func runInit(args []string, stderr io.Writer) error {
	fl := newFlags("init", stderr)
	configPath := fl.String("config", "leaderboards.yaml", "configuration file to write")
	if err := fl.Parse(args); err != nil {
		return err
	}
	data, err := starterConfig().Marshal()
	if err != nil {
		return err
	}
	return writeNew(*configPath, data, 0o644)
}

func runGenkey(args []string, stdout, stderr io.Writer) error {
	fl := newFlags("genkey", stderr)
	keyPath := fl.String("key", "server.pem", "private key file to write; it must not exist")
	if err := fl.Parse(args); err != nil {
		return err
	}
	key, err := authtoken.GenerateKey(nil)
	if err != nil {
		return err
	}
	signer, err := selfhost.NewProofSigner(key)
	if err != nil {
		return err
	}
	pemData, err := authtoken.MarshalPrivateKey(key)
	if err != nil {
		return err
	}
	if err := writeNew(*keyPath, pemData, 0o600); err != nil {
		return err
	}
	pub := signer.PublicKey()
	_, err = fmt.Fprintf(stdout, "# Add to serverKeys in the leaderboard configuration:\n  - id: %s\n    key: %s\n", pub.ID, pub.Key)
	return err
}

// service builds the service serve runs from its files.
func service(ctx context.Context, configPath, keySetPath, dataDir string, syncWrites bool, log *slog.Logger) (*selfhost.Service, *selfhost.FileStore, error) {
	if dataDir == "" {
		return nil, nil, errors.New("-data is required: the directory scores are kept in")
	}
	svc, store, err := serviceWithStore(ctx, configPath, keySetPath, func(cfg selfhost.Config) (selfhost.Store, io.Closer, error) {
		f, err := selfhost.OpenFileStore(dataDir, selfhost.FileStoreOptions{Sync: syncWrites})
		return f, f, err
	}, log)
	if err != nil {
		return nil, nil, err
	}
	f, ok := store.(*selfhost.FileStore)
	if !ok {
		return nil, nil, errors.New("leaderboardd: internal file store type")
	}
	return svc, f, nil
}

func serviceWithStore(ctx context.Context, configPath, keySetPath string, open func(selfhost.Config) (selfhost.Store, io.Closer, error), log *slog.Logger) (*selfhost.Service, io.Closer, error) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		return nil, nil, err
	}
	cfg, err := selfhost.ParseConfig(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", configPath, err)
	}
	if keySetPath == "" {
		return nil, nil, errors.New("-keyset is required: the account service's key set file")
	}
	ksData, err := os.ReadFile(keySetPath)
	if err != nil {
		return nil, nil, err
	}
	ks, err := authtoken.ParseKeySet(ksData)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", keySetPath, err)
	}
	audience := cfg.TokenAudience()
	if audience == ks.Audience {
		return nil, nil, fmt.Errorf("%s: audience %q is the game servers' audience in %s; set audience to one the account service lists in its audiences, such as %q", configPath, audience, keySetPath, selfhost.DefaultAudience)
	}
	verifier, err := authtoken.NewVerifierFor(ks, audience)
	if err != nil {
		return nil, nil, err
	}
	verifier.Leeway = 5 * time.Second
	store, closer, err := open(cfg)
	if err != nil {
		return nil, nil, err
	}
	svc, err := selfhost.New(ctx, cfg, selfhost.Options{Store: store, Tokens: verifier, Logger: log, Leeway: 5 * time.Second})
	if err != nil {
		_ = closer.Close()
		return nil, nil, err
	}
	return svc, closer, nil
}

func runServe(ctx context.Context, args []string, stderr io.Writer) error {
	fl := newFlags("serve", stderr)
	configPath := fl.String("config", "leaderboards.yaml", "configuration file")
	keySetPath := fl.String("keyset", "", "the account service's key set file, to verify player tokens with")
	dataDir := fl.String("data", "", "directory to keep scores in")
	sqlitePath := fl.String("sqlite", "", "SQLite database file for scores")
	postgresDSN := fl.String("postgres", "", "Postgres DSN for scores (defaults to LEADERBOARD_POSTGRES_DSN)")
	addr := fl.String("addr", ":8082", "address to listen on")
	syncWrites := fl.Bool("sync", false, "flush every score to the disk before acknowledging it, for a machine that may lose power")
	if err := fl.Parse(args); err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(stderr, nil))
	if *postgresDSN == "" {
		*postgresDSN = os.Getenv("LEADERBOARD_POSTGRES_DSN")
	}
	selected := 0
	if *dataDir != "" {
		selected++
	}
	if *sqlitePath != "" {
		selected++
	}
	if *postgresDSN != "" {
		selected++
	}
	if selected != 1 {
		return errors.New("choose exactly one of -data, -sqlite or -postgres (LEADERBOARD_POSTGRES_DSN may supply -postgres)")
	}
	var svc *selfhost.Service
	var store io.Closer
	var ready func(context.Context) error
	var err error
	switch {
	case *dataDir != "":
		svc, store, err = serviceWithStore(ctx, *configPath, *keySetPath, func(cfg selfhost.Config) (selfhost.Store, io.Closer, error) {
			f, e := selfhost.OpenFileStore(*dataDir, selfhost.FileStoreOptions{Sync: *syncWrites})
			return f, f, e
		}, log)
		ready = dirReady(*dataDir)
	case *sqlitePath != "":
		svc, store, err = serviceWithStore(ctx, *configPath, *keySetPath, func(cfg selfhost.Config) (selfhost.Store, io.Closer, error) {
			s, e := sqlitestore.Open(ctx, *sqlitePath)
			if e == nil {
				ready = s.DB().PingContext
			}
			return s, s, e
		}, log)
	default:
		svc, store, err = serviceWithStore(ctx, *configPath, *keySetPath, func(cfg selfhost.Config) (selfhost.Store, io.Closer, error) {
			s, e := pgstore.Open(ctx, *postgresDSN)
			if e == nil {
				ready = s.DB().PingContext
			}
			return s, s, e
		}, log)
	}
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	cfg := svc.Config()
	// On SQLite readiness pings a handle of its own, so a long write on the store's single connection does not fail /readyz or /admin/v1/health.
	if (cfg.Metrics != "" || cfg.Admin != nil) && *sqlitePath != "" && *sqlitePath != ":memory:" {
		reader, err := sqlitestore.OpenReader(ctx, *sqlitePath)
		if err != nil {
			return fmt.Errorf("metrics: %w", err)
		}
		defer func() { _ = reader.Close() }()
		ready = reader.PingContext
	}
	requests := new(servicehealth.Requests)
	errorLog := slog.NewLogLogger(log.Handler(), slog.LevelWarn)
	health := newHealth(svc, ready, requests, log)
	var adm *admin.Listener
	if cfg.Admin != nil {
		ksData, err := os.ReadFile(*keySetPath)
		if err != nil {
			return err
		}
		ks, err := authtoken.ParseKeySet(ksData)
		if err != nil {
			return fmt.Errorf("%s: %w", *keySetPath, err)
		}
		if adm, err = startAdmin(ctx, cfg.Admin, *configPath, *addr, ks, svc.AdminRoutes(), health, log); err != nil {
			return err
		}
	}
	srv := &http.Server{
		Handler:           requests.Wrap(svc.Handler()),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          errorLog,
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
		log.Info("leaderboardd: serving metrics", "addr", metrics.Addr())
		if !servicehealth.Loopback(cfg.Metrics) {
			log.Warn("leaderboardd: the metrics listener is reachable beyond localhost; keep it off the public proxy", "addr", cfg.Metrics)
		}
	}
	go func() { errc <- srv.Serve(ln) }()
	log.Info("leaderboardd: serving", "addr", ln.Addr().String(), "boards", len(cfg.Boards))
	return waitAndShutdown(ctx, srv, metrics, errc, adm)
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
	l, err := admin.Listen(ctx, *c, filepath.Dir(configPath), admin.ListenOptions{Service: "leaderboard", Tokens: tokens, Routes: routes, Logger: log, Health: health, Console: console.Serve})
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

// writeNew writes a file that must not exist yet, so a key or configuration is never overwritten.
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
