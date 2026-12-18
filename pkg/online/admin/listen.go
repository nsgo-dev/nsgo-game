package admin

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// reloadEvery is how often a Listener checks its operators and TOTP secrets files for changes.
const reloadEvery = 2 * time.Second

// LoadOperators reads the operators file at path and, when it exists, the TOTP secrets file at TOTPPath(path), and checks that they match. The secrets file may be missing when no operator requires TOTP. Errors name the file, line and field.
func LoadOperators(path string) (*Operators, *TOTPSecrets, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	ops, err := ParseOperators(data)
	if err != nil {
		return nil, nil, withFile(err, path)
	}
	totpPath := TOTPPath(path)
	var secrets *TOTPSecrets
	totpData, err := os.ReadFile(totpPath)
	switch {
	case err == nil:
		if secrets, err = ParseTOTPSecrets(totpData); err != nil {
			return nil, nil, withFile(err, totpPath)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return nil, nil, err
	}
	if err := checkPair(ops, secrets, totpPath); err != nil {
		if e, ok := loaderr.As(err); ok && e.File == totpPath {
			return nil, nil, loaderr.Locate(err, totpPath, totpData, "")
		}
		return nil, nil, loaderr.Locate(err, path, data, "")
	}
	return ops, secrets, nil
}

// withFile names file in err, keeping the line and field a located error already has.
func withFile(err error, file string) error {
	return loaderr.Locate(err, file, nil, "")
}

// ListenOptions are what a service daemon passes to Listen besides its Config.
type ListenOptions struct {
	// Service names the service, such as "accounts".
	Service string
	// Tokens verifies operator bearer tokens; see Options.Tokens.
	Tokens *authtoken.Verifier
	// Routes are the service's operator routes, added with Server.Handle before the listener accepts connections.
	Routes []Route
	// Commands, when set, serves GET CommandsPath and POST RunPath from this command registry on the admin listener.
	Commands *Registry
	// Logger receives the listener's operational messages; nil discards them.
	Logger *slog.Logger
	// Health is the service's readiness check and metrics, which GET /admin/v1/health reports; see Options.Health. Nil answers that route with 404. When Health is a *servicehealth.Health, Listen also adds servicehealth.AuditCollector for its audit writer, so /metrics and GET /admin/v1/health export nsgo_audit_dropped_total.
	Health HealthSource
	// Console builds the operator console the listener serves at /admin/ (Options.Console) from the path of Config.Console, empty when it is not set, and Service; console.Serve is one. Nil serves no console, and refuses a Config with a console field. The admin package leaves it to the daemon, so only binaries that serve the console link its build.
	Console func(configPath, service string) (http.Handler, error)
}

// Listener is a running admin listener: a Server on its own address, with the audit log it writes and the operators file it reloads.
type Listener struct {
	// Server is the listener's handler.
	Server *Server

	ln       net.Listener
	srv      *http.Server
	audit    *audit.Writer
	opsPath  string
	log      *slog.Logger
	errc     chan error
	stop     chan struct{}
	reloaded chan struct{}
	stamps   [2]fileStamp
	dropped  uint64
	once     sync.Once
}

// fileStamp is what a reload compares to tell that a file changed: a hash of its content, which changes when a password does even where the file's size and modification time do not.
type fileStamp struct {
	sum [sha256.Size]byte
	ok  bool
}

func stampOf(path string) fileStamp {
	data, err := os.ReadFile(path)
	if err != nil {
		return fileStamp{}
	}
	return fileStamp{sum: sha256.Sum256(data), ok: true}
}

// Listen starts the admin listener c describes: it loads the operators file and its TOTP secrets, opens the audit log, adds o.Routes and listens on c.Addr. Accepted TOTP codes are recorded in TOTPUsedDir of the operators file, created when first needed, so a code accepted by one listener sharing that file is refused by the others and after a restart. Relative paths in c are relative to base, the directory of the configuration file. The listener reloads the operators and secrets files when they change, keeping the files in force when the new ones do not load. Stop it with Shutdown.
func Listen(ctx context.Context, c Config, base string, o ListenOptions) (*Listener, error) {
	if err := c.Validate("admin"); err != nil {
		return nil, err
	}
	resolve := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(base, p)
	}
	opsPath, auditDir := resolve(c.Operators), resolve(c.Audit)
	log := o.Logger
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	ops, secrets, err := LoadOperators(opsPath)
	if err != nil {
		return nil, err
	}
	var consoleHandler http.Handler
	switch {
	case o.Console != nil:
		consolePath := ""
		if c.Console != "" {
			consolePath = resolve(c.Console)
		}
		if consoleHandler, err = o.Console(consolePath, o.Service); err != nil {
			return nil, err
		}
	case c.Console != "":
		return nil, loaderr.Errorf("admin.console", "remove console: this listener serves no operator console", "admin: this listener serves no operator console")
	}
	w, err := audit.Open(audit.Options{Dir: auditDir})
	if err != nil {
		return nil, err
	}
	srv, err := New(Options{
		Service:        o.Service,
		Operators:      ops,
		TOTP:           secrets,
		TOTPUsed:       TOTPUsedDir(opsPath),
		Tokens:         o.Tokens,
		Audit:          w,
		AuditDir:       auditDir,
		AllowedOrigins: c.AllowedOrigins,
		SessionTTL:     time.Duration(c.SessionTTL),
		IdleTimeout:    time.Duration(c.IdleTimeout),
		Logger:         log,
		Health:         o.Health,
		Commands:       o.Commands,
		Console:        consoleHandler,
	})
	if err == nil {
		for _, rt := range o.Routes {
			if err = srv.Handle(rt); err != nil {
				break
			}
		}
	}
	if err != nil {
		_ = w.Close()
		return nil, err
	}
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", c.Addr)
	if err != nil {
		_ = w.Close()
		return nil, fmt.Errorf("admin: %w", err)
	}
	if h, ok := o.Health.(*servicehealth.Health); ok && h != nil {
		h.AddCollector(servicehealth.AuditCollector(w))
	}
	l := &Listener{
		Server:   srv,
		ln:       ln,
		audit:    w,
		opsPath:  opsPath,
		log:      log,
		errc:     make(chan error, 1),
		stop:     make(chan struct{}),
		reloaded: make(chan struct{}),
		stamps:   [2]fileStamp{stampOf(opsPath), stampOf(TOTPPath(opsPath))},
		srv: &http.Server{
			Handler:           srv,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      60 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    16 << 10,
			ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		},
	}
	go func() {
		if err := l.srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			l.errc <- err
		}
	}()
	go l.watch()
	log.Info("admin: serving", "service", o.Service, "addr", ln.Addr().String(), "operators", len(ops.Operators))
	return l, nil
}

// Addr is the address the listener accepts connections on.
func (l *Listener) Addr() string { return l.ln.Addr().String() }

// Err delivers the error that stopped the listener serving, if it stops before Shutdown.
func (l *Listener) Err() <-chan error { return l.errc }

// Reload reads the operators and TOTP secrets files again and puts them in force, or returns why they do not load and keeps the files in force.
func (l *Listener) Reload() error {
	ops, secrets, err := LoadOperators(l.opsPath)
	if err != nil {
		return err
	}
	return l.Server.SetOperators(ops, secrets)
}

// watch reloads the operators files when their content changes, and logs records the audit log dropped, until Shutdown.
func (l *Listener) watch() {
	defer close(l.reloaded)
	t := time.NewTicker(reloadEvery)
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
		}
		if d := l.audit.Dropped(); d != l.dropped {
			l.log.Error("admin: the audit log dropped records", "dropped", d-l.dropped, "total", d)
			l.dropped = d
		}
		now := [2]fileStamp{stampOf(l.opsPath), stampOf(TOTPPath(l.opsPath))}
		if now == l.stamps {
			continue
		}
		l.stamps = now
		if err := l.Reload(); err != nil {
			l.log.Error("admin: operators file not reloaded; the previous one stays in force", "err", err)
			continue
		}
		l.log.Info("admin: operators file reloaded")
	}
}

// Shutdown stops accepting connections, waits for the requests in flight as http.Server.Shutdown does, and flushes and closes the audit log.
func (l *Listener) Shutdown(ctx context.Context) error {
	l.once.Do(func() { close(l.stop) })
	<-l.reloaded
	err := l.srv.Shutdown(ctx)
	if cerr := l.audit.Close(); err == nil {
		err = cerr
	}
	return err
}
