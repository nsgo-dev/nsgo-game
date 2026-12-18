//go:build !js && !wasip1

// Command accountsd is experimental: its command-line interface may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Command accountsd runs the account service as a standalone HTTP server, with guest and email accounts in SQLite or Postgres.
//
//	accountsd init   -config accounts.yaml -issuer https://accounts.example.com -audience my-game
//	accountsd genkey -config accounts.yaml -key key.pem -keyset keys.yaml
//	accountsd serve  -config accounts.yaml -key key.pem -keyset keys.yaml -sqlite accounts.db -addr :8080
//	ACCOUNTS_POSTGRES_DSN=postgres://... accountsd serve -config accounts.yaml -key key.pem -keyset keys.yaml -postgres
//	accountsd admin-token -config accounts.yaml -key key.pem -operator ci -ttl 24h
//
// init writes a configuration with the default settings. genkey writes a new signing key and adds its public half to the key set file a game server verifies tokens with, keeping the keys already there; it replaces the key set file atomically, so a reader never sees half of it. Rotating a key is genkey with a new -key file, a restart on it once game servers have the new key set, and removing the old key from the key set once its tokens have expired. serve runs the service until SIGINT or SIGTERM; with -keyset it also accepts the tokens of every key in the key set and serves them at GET /v1/keys, so tokens signed before a rotation keep working on the service too. With metrics set in the configuration, serve also answers GET /healthz, GET /readyz (200 while the database answers a ping, else 503) and GET /metrics (Prometheus text: requests by route and status with latency, sign-ins and their failures, accounts and open sessions, and dropped audit records when admin is set) on that address, a listener of its own.
//
// When the configuration has an admin: block, serve also runs the admin listener it describes (package admin) on its own address, for operators listed in its operators file; without the block no admin route exists. admin-token prints a bearer token for an operator of the operators file the admin: block names, or -operators names, signed with the service's key for the "admin" audience, which every service's admin listener accepts for as long as -ttl, the operator stays in the operators file and its tokensNotBefore is not moved past the token's issue time (game admin operator revoke-tokens).
//
// Identity providers (Game Center, Play Games, Steam, OAuth) need their verifiers and platform credentials, so a game that links identities builds its own command around accounts.New with Options.Identities; this one serves guests and email accounts.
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

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/pgstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/sqlitestore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/sqlstore"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin/console"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// dsnEnv is the environment variable serve -postgres reads the database URL from, so the password stays off the command line.
const dsnEnv = "ACCOUNTS_POSTGRES_DSN"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "accountsd:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: accountsd init|genkey|serve|admin-token [flags]")
	}
	switch args[0] {
	case "init":
		return runInit(args[1:], stderr)
	case "genkey":
		return runGenkey(args[1:], stderr)
	case "serve":
		return runServe(ctx, args[1:], stderr)
	case "admin-token":
		return runAdminToken(args[1:], os.Stdout, stderr)
	}
	return fmt.Errorf("unknown command %q: want init, genkey, serve or admin-token", args[0])
}

func newFlags(name string, stderr io.Writer) *flag.FlagSet {
	fl := flag.NewFlagSet("accountsd "+name, flag.ContinueOnError)
	fl.SetOutput(stderr)
	return fl
}

func runInit(args []string, stderr io.Writer) error {
	fl := newFlags("init", stderr)
	configPath := fl.String("config", "accounts.yaml", "configuration file to write")
	issuer := fl.String("issuer", "", "issuer of the tokens, usually the service's URL")
	audience := fl.String("audience", "", "the game the tokens are for")
	if err := fl.Parse(args); err != nil {
		return err
	}
	data, err := accounts.DefaultConfig(*issuer, *audience).Marshal()
	if err != nil {
		return err
	}
	return writeNew(*configPath, data, 0o644)
}

func runGenkey(args []string, stderr io.Writer) error {
	fl := newFlags("genkey", stderr)
	configPath := fl.String("config", "accounts.yaml", "configuration file")
	keyPath := fl.String("key", "key.pem", "private key file to write; it must not exist")
	keySetPath := fl.String("keyset", "keys.yaml", "key set file to write or add the public key to")
	if err := fl.Parse(args); err != nil {
		return err
	}
	cfg, err := readConfig(*configPath)
	if err != nil {
		return err
	}
	key, err := authtoken.GenerateKey(nil)
	if err != nil {
		return err
	}
	signer, err := authtoken.NewSigner(key, cfg.Issuer, cfg.Audience, time.Duration(cfg.TokenTTL))
	if err != nil {
		return err
	}
	ks := signer.KeySet()
	if old, err := os.ReadFile(*keySetPath); err == nil {
		existing, err := authtoken.ParseKeySet(old)
		if err != nil {
			return fmt.Errorf("%s: %w", *keySetPath, err)
		}
		if ks, err = existing.Merge(ks); err != nil {
			return fmt.Errorf("%s: %w", *keySetPath, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	pemData, err := authtoken.MarshalPrivateKey(key)
	if err != nil {
		return err
	}
	ksData, err := ks.Marshal()
	if err != nil {
		return err
	}
	if err := writeNew(*keyPath, pemData, 0o600); err != nil {
		return err
	}
	if err := writeAtomic(*keySetPath, ksData, 0o644); err != nil {
		// Without its public half published the key is useless; remove it so genkey can run again with the same -key.
		_ = os.Remove(*keyPath)
		return err
	}
	return nil
}

func runServe(ctx context.Context, args []string, stderr io.Writer) error {
	fl := newFlags("serve", stderr)
	configPath := fl.String("config", "accounts.yaml", "configuration file")
	keyPath := fl.String("key", "key.pem", "private signing key file")
	keySetPath := fl.String("keyset", "", "key set file whose keys the service also accepts and serves, such as the one genkey keeps")
	sqlitePath := fl.String("sqlite", "", "SQLite database file")
	usePostgres := fl.Bool("postgres", false, "use the Postgres database in $"+dsnEnv)
	addr := fl.String("addr", ":8080", "address to listen on")
	if err := fl.Parse(args); err != nil {
		return err
	}
	cfg, err := readConfig(*configPath)
	if err != nil {
		return err
	}
	pemData, err := os.ReadFile(*keyPath)
	if err != nil {
		return err
	}
	key, err := authtoken.ParsePrivateKey(pemData)
	if err != nil {
		return fmt.Errorf("%s: %w", *keyPath, err)
	}
	var keySet *authtoken.KeySet
	if *keySetPath != "" {
		data, err := os.ReadFile(*keySetPath)
		if err != nil {
			return err
		}
		if keySet, err = authtoken.ParseKeySet(data); err != nil {
			return fmt.Errorf("%s: %w", *keySetPath, err)
		}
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
	// The probes and /admin/v1/health read through a handle of their own on SQLite, so a long write on the store's single connection neither fails /readyz nor waits behind a scrape's counts.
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
	var mailer accounts.Mailer
	if cfg.Mail != nil && cfg.Mail.SMTP != nil {
		m, err := newSMTPMailer(cfg.Mail, filepath.Dir(*configPath), log)
		if err != nil {
			return fmt.Errorf("%s: %w", *configPath, err)
		}
		mailer = m
	}
	svc, err := accounts.New(cfg, accounts.Options{Store: store, Key: key, KeySet: keySet, Mailer: mailer, Logger: log})
	if err != nil {
		return err
	}
	requests := new(servicehealth.Requests)
	errorLog := slog.NewLogLogger(log.Handler(), slog.LevelWarn)
	health := newHealth(probe, requests, log)
	var adm *admin.Listener
	if cfg.Admin != nil {
		if cfg.Admin.Addr == *addr {
			return fmt.Errorf("%s: admin.addr %s is the player-facing -addr; give the admin listener an address of its own", *configPath, *addr)
		}
		tokens, err := authtoken.NewVerifierFor(svc.KeySet(), authtoken.AdminAudience)
		if err != nil {
			return err
		}
		adm, err = admin.Listen(ctx, *cfg.Admin, filepath.Dir(*configPath), admin.ListenOptions{Service: "accounts", Tokens: tokens, Routes: svc.AdminRoutes(), Logger: log, Health: health, Console: console.Serve})
		if err != nil {
			return fmt.Errorf("%s: admin: %w", *configPath, err)
		}
	}
	closeAdmin := func() {
		if adm != nil {
			_ = adm.Shutdown(context.Background())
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
		closeAdmin()
		return err
	}
	errc := make(chan error, 2)
	var metrics *servicehealth.Server
	if cfg.Metrics != "" {
		if metrics, err = servicehealth.Listen(ctx, cfg.Metrics, health, errorLog); err != nil {
			_ = ln.Close()
			closeAdmin()
			return fmt.Errorf("metrics: %w", err)
		}
		go func() { errc <- metrics.Serve() }()
		log.Info("accountsd: serving metrics", "addr", metrics.Addr())
		if !servicehealth.Loopback(cfg.Metrics) {
			log.Warn("accountsd: the metrics listener is reachable beyond localhost; keep it off the public proxy", "addr", cfg.Metrics)
		}
	}
	go func() { errc <- srv.Serve(ln) }()
	log.Info("accountsd: serving", "addr", ln.Addr().String(), "key", svc.KeySet().Keys[0].ID)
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
	err = srv.Shutdown(shutdown)
	if adm != nil {
		err = errors.Join(err, adm.Shutdown(shutdown))
	}
	if serveErr != nil {
		return serveErr
	}
	return err
}

// maxAdminTokenTTL is the longest -ttl admin-token accepts.
const maxAdminTokenTTL = 30 * 24 * time.Hour

func runAdminToken(args []string, stdout, stderr io.Writer) error {
	fl := newFlags("admin-token", stderr)
	configPath := fl.String("config", "accounts.yaml", "configuration file")
	keyPath := fl.String("key", "key.pem", "private signing key file")
	operator := fl.String("operator", "", "ID of the operator in the operators file the token stands for")
	operatorsPath := fl.String("operators", "", "operators file to check -operator against; defaults to the one the configuration's admin: block names")
	ttl := fl.Duration("ttl", time.Hour, "how long the token stays valid, whole seconds from 1m to 720h")
	if err := fl.Parse(args); err != nil {
		return err
	}
	if *operator == "" {
		return errors.New("admin-token needs -operator")
	}
	if *ttl < time.Minute || *ttl > maxAdminTokenTTL || *ttl%time.Second != 0 {
		return fmt.Errorf("-ttl %v must be whole seconds from 1m to %v", *ttl, maxAdminTokenTTL)
	}
	cfg, err := readConfig(*configPath)
	if err != nil {
		return err
	}
	opsPath := *operatorsPath
	if opsPath == "" {
		if cfg.Admin == nil {
			return fmt.Errorf("%s has no admin: block; pass -operators with the operators file of the services that will accept the token", *configPath)
		}
		opsPath = cfg.Admin.Operators
		if !filepath.IsAbs(opsPath) {
			opsPath = filepath.Join(filepath.Dir(*configPath), opsPath)
		}
	}
	ops, _, err := admin.LoadOperators(opsPath)
	if err != nil {
		return err
	}
	if _, ok := ops.Operator(*operator); !ok {
		return fmt.Errorf("%s has no operator %q", opsPath, *operator)
	}
	pemData, err := os.ReadFile(*keyPath)
	if err != nil {
		return err
	}
	key, err := authtoken.ParsePrivateKey(pemData)
	if err != nil {
		return fmt.Errorf("%s: %w", *keyPath, err)
	}
	signer, err := authtoken.NewSigner(key, cfg.Issuer, cfg.Audience, *ttl)
	if err != nil {
		return err
	}
	tok, claims, err := signer.IssueFor("op:"+*operator, authtoken.AdminAudience)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, tok)
	fmt.Fprintf(stderr, "accountsd: token for operator %s expires %s\n", *operator, claims.Expires.Format(time.RFC3339))
	return nil
}

func readConfig(path string) (accounts.Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return accounts.Config{}, err
	}
	cfg, err := accounts.ParseConfig(data)
	if err != nil {
		return accounts.Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

// writeAtomic replaces path with data through a temporary file in the same directory and a rename, so a reader sees the old file or the new one, never a partial one.
func writeAtomic(path string, data []byte, perm fs.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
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
