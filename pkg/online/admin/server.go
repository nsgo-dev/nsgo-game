package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/passhash"
)

// The routes every Server serves itself.
const (
	// SessionPath is where an operator signs in (POST) and out (DELETE).
	SessionPath = "/admin/v1/session"
	// WhoamiPath answers GET with the signed-in operator, its role and permissions.
	WhoamiPath = "/admin/v1/whoami"
	// AuditPath answers GET with audit records, for operators with PermAuditRead.
	AuditPath = "/admin/v1/audit"
	// OperatorsPath answers GET with the operators file's operators and roles, without their password hashes, for operators with PermOperatorsRead.
	OperatorsPath = "/admin/v1/operators"
	// HealthPath answers GET with the service's readiness and metrics, for operators with PermHealthRead, when Options.Health is set.
	HealthPath = "/admin/v1/health"
	// RoutePrefix is the prefix of every admin route.
	RoutePrefix = "/admin/v1/"
	// ConsolePrefix is where the operator console is served (Options.Console): every path under it outside RoutePrefix.
	ConsolePrefix = "/admin/"
)

// Header and cookie names.
const (
	// CSRFHeader carries the session's CSRF token on every state-changing request made with a session cookie.
	CSRFHeader = "X-CSRF-Token"
	// ReasonHeader carries why the operator makes a state-changing request, as the operator console asks for before a destructive action; the Server writes it into the call's audit record as "reason" unless the route's handler names one of its own. Its value is UTF-8 text percent-encoded as url.QueryEscape writes it, since a browser sends header values as Latin-1 only, of at most MaxReasonBytes once decoded and without control characters.
	ReasonHeader = "X-Admin-Reason"
	// CookieName is the session cookie's name for a Server without a Service; a Server with one names its cookie CookieName + "_" + Service, such as nsgo_admin_accounts, so the listeners of several services on one host keep their sessions apart.
	CookieName = "nsgo_admin"
)

// Audit actions the Server writes itself.
const (
	// ActionSignIn is a successful sign-in.
	ActionSignIn = "admin.signin"
	// ActionSignInFailed is a refused sign-in: a wrong operator, password or TOTP code, a replayed code, or a locked operator.
	ActionSignInFailed = "admin.signin.failed"
	// ActionSignOut is a sign-out.
	ActionSignOut = "admin.signout"
	// ActionDenied is a refused request: no or an invalid session or token on a state-changing request, a failed CSRF check, or a missing permission. Its data names the reason and, for a missing permission, the permission.
	ActionDenied = "admin.denied"
)

// Sign-in throttling: after maxFailures refused sign-ins in a row an operator ID is locked for lockout, an ID never has more attempts in flight than it has refusals left before the lock, and at most hashSlots password checks run at once.
const (
	maxFailures = 5
	lockout     = 5 * time.Minute
	hashSlots   = 2
	// maxFailureEntries bounds the failure table, which also holds IDs that are not operators.
	maxFailureEntries = 10000
	// maxSessionsPerOperator is how many sessions one operator keeps; a new sign-in ends the oldest beyond it.
	maxSessionsPerOperator = 10
	// maxSignInBody is the largest sign-in request body.
	maxSignInBody = 4 << 10
)

// MaxReasonBytes is the longest ReasonHeader value.
const MaxReasonBytes = 500

// Audit throttling. Records of anonymous requests (refusals and failed sign-ins) cost the sender nothing, so one remote host writes at most anonPerWindow of them per anonWindow; the next one it writes after that counts the ones left out in its data's "suppressed". Operators' records wait up to auditWait for room in the audit log's queue instead of being dropped.
const (
	anonPerWindow = 30
	anonWindow    = time.Minute
	// maxAnonHosts bounds the hosts tracked; past it, records of hosts not yet tracked are counted and left out until a window ends.
	maxAnonHosts = 10000
	auditWait    = 10 * time.Second
)

var (
	// ErrUnauthenticated reports a request with no valid session or token.
	ErrUnauthenticated = errors.New("admin: unauthenticated")
	// ErrCSRF reports a state-changing request on a session that does not come from an allowed origin or does not carry the session's CSRF token.
	ErrCSRF = errors.New("admin: CSRF check failed")
	// ErrAuditUnavailable reports an operator's audit record that could not be queued in time, so the request it records was refused or, for a call already made, logged to Options.Logger instead.
	ErrAuditUnavailable = errors.New("admin: audit log unavailable")
)

// AuditLog receives the records a Server writes. *audit.Writer is one.
type AuditLog interface {
	Log(audit.Record)
}

// AuditWaiter is an AuditLog that can wait for room in its queue rather than drop a record. *audit.Writer is one. A Server whose AuditLog is one writes operators' records with LogWait: it refuses a sign-in whose record cannot be queued within ten seconds with 503, and writes the record of a call already made to Options.Logger instead.
type AuditWaiter interface {
	LogWait(ctx context.Context, r audit.Record) error
}

// Authorizer authenticates an admin request. It returns the operator behind the request, ErrUnauthenticated when there is none, or ErrCSRF when a state-changing request on a session fails the CSRF check; only a nil error lets the request proceed. *Server is one; gameserver.Inspector and the command registry take one.
type Authorizer interface {
	Authorize(r *http.Request) (*Principal, error)
}

// Reasons a DenialRecorder is given.
const (
	// DenialUnauthenticated is a state-changing request with no or an invalid session or token.
	DenialUnauthenticated = "unauthenticated"
	// DenialCSRF is a state-changing request on a session that failed the CSRF check.
	DenialCSRF = "csrf"
	// DenialPermission is a request whose operator lacks the permission.
	DenialPermission = "permission"
)

// DenialRecorder is an Authorizer that also records refusals. Require calls it for a missing permission, a failed CSRF check and a state-changing request with no or an invalid session or token; p is nil when no operator is known.
type DenialRecorder interface {
	RecordDenial(r *http.Request, p *Principal, reason, permission string)
}

// Require authorizes r with a and checks that the principal has permission, answering 401 (no or an invalid session or token), 403 with "csrf" (a failed CSRF check) or 403 with "forbidden" (a missing permission) and returning false when it may not proceed. When a is a DenialRecorder, as *Server is, it records each refusal Server.Handle's routes record. A handler that uses Require for a state-changing request writes the audit record of a call it makes itself. A nil a refuses every request with 401.
func Require(a Authorizer, w http.ResponseWriter, r *http.Request, permission string) (*Principal, bool) {
	if a == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	}
	d, _ := a.(DenialRecorder)
	p, err := a.Authorize(r)
	switch {
	case errors.Is(err, ErrCSRF):
		if d != nil {
			d.RecordDenial(r, p, DenialCSRF, permission)
		}
		writeError(w, http.StatusForbidden, "csrf")
		return nil, false
	case err != nil || p == nil:
		if d != nil && unsafeMethod(r.Method) {
			d.RecordDenial(r, nil, DenialUnauthenticated, permission)
		}
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	}
	if !p.Can(permission) {
		if d != nil {
			d.RecordDenial(r, p, DenialPermission, permission)
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "permission": permission})
		return nil, false
	}
	return p, true
}

// Options configure a Server.
type Options struct {
	// Service names the service the listener belongs to, such as "accounts": whoami reports it and the session cookie's name ends with it. Empty or 1 to 64 characters of a-z, 0-9, '.', '_' and '-'.
	Service string
	// Operators is the operators file. Required; SetOperators replaces it while the server runs.
	Operators *Operators
	// TOTP holds the secrets of the operators with totp: required; nil when none requires TOTP.
	TOTP *TOTPSecrets
	// TOTPUsed is a directory that records the TOTP codes accepted, one empty file per operator and time step, so a code accepted once is refused by every Server that shares the directory, including this one after a restart. Listen sets it to TOTPUsedDir of the operators file, which the services sharing that file share. Empty keeps the record in memory: a code is then refused again only by this Server until it stops.
	TOTPUsed string
	// Tokens verifies operator bearer tokens: a verifier for AdminAudience built from the account service's key set (authtoken.NewVerifierFor). Nil refuses bearer tokens, so operators sign in with sessions only.
	Tokens *authtoken.Verifier
	// Audit receives a record of every state-changing request and of every refusal. Required.
	Audit AuditLog
	// AuditDir is the directory GET /admin/v1/audit reads, the one Audit writes to; empty answers that route with 404.
	AuditDir string
	// AllowedOrigins are the web origins of an operator console; see Config.AllowedOrigins.
	AllowedOrigins []string
	// SessionTTL is how long a session lasts from sign-in; zero means DefaultSessionTTL.
	SessionTTL time.Duration
	// IdleTimeout ends a session idle this long; zero means DefaultIdleTimeout or SessionTTL, whichever is shorter.
	IdleTimeout time.Duration
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
	// Rand fills session IDs and CSRF tokens; nil uses crypto/rand.
	Rand io.Reader
	// Logger receives operational errors; nil discards them.
	Logger *slog.Logger
	// Health, when set, answers GET HealthPath with the service's readiness and metrics; *servicehealth.Health is one. Nil answers that route with 404.
	Health HealthSource
	// Commands, when set, answers GET CommandsPath and POST RunPath from this command registry, authenticated by this Server and audited to its Audit log. Nil leaves those paths unmounted (404 unless mounted explicitly).
	Commands *Registry
	// Console, when set, serves every request under ConsolePrefix outside RoutePrefix, and ConsolePrefix without its slash: the operator console, console.Handler. Listen sets it. Nil answers those paths with 404.
	Console http.Handler
}

// HealthSource is what HealthPath reports: whether the service can serve requests and its metrics in the Prometheus text format. *servicehealth.Health is one.
type HealthSource interface {
	CheckReady(ctx context.Context) error
	WriteMetrics(ctx context.Context, w io.Writer)
}

// Route is an operator route a service adds with Handle.
type Route struct {
	// Method is GET, POST, PUT, PATCH or DELETE.
	Method string
	// Path is an http.ServeMux path pattern under RoutePrefix, such as "/admin/v1/accounts/{id}/suspend"; the handler reads its wildcards with r.PathValue.
	Path string
	// Permission is the permission the route requires, "<service>.<action>".
	Permission string
	// Action is the audit record's action, "<service>.<action>"; empty means Permission.
	Action string
	// AuditReads also audits the route when its method is GET, for reads of personal data such as a save's payload.
	AuditReads bool
	// Handler serves the request once the operator is authorized. It names what it acted on with Call.SetSubject and adds details with Call.Set; the Server writes the audit record after it returns.
	Handler func(w http.ResponseWriter, r *http.Request, c *Call)
}

// Call is one authorized request to a Route: the operator and what the audit record will say.
type Call struct {
	// Principal is the operator making the request.
	Principal *Principal
	subject   string
	data      map[string]any
}

// SetSubject names what the call acts on in its audit record, such as "account:123" or "board:weekly/acct-9".
func (c *Call) SetSubject(subject string) { c.subject = subject }

// Set adds a detail to the call's audit record. The keys method, path, status, via and remote are the Server's own.
func (c *Call) Set(key string, value any) {
	if c.data == nil {
		c.data = make(map[string]any)
	}
	c.data[key] = value
}

// directory is the operators and TOTP secrets in force.
type directory struct {
	ops  *Operators
	totp *TOTPSecrets
}

// session is one signed-in operator's session.
type session struct {
	operator string
	// password is the operator's password hash at sign-in; a changed password ends the session.
	password string
	csrf     string
	created  time.Time
	seen     time.Time
}

// failure counts an ID's refused sign-ins in a row and its attempts in flight.
type failure struct {
	count   int
	pending int
	until   time.Time
}

// anonBudget is one remote host's records of anonymous requests in the current window.
type anonBudget struct {
	start      time.Time
	n          int
	suppressed int
}

// Server is the handler of a service's admin listener. It is safe for concurrent use; register routes with Handle before serving.
type Server struct {
	service  string
	tokens   *authtoken.Verifier
	audit    AuditLog
	auditDir string
	origins  []string
	ttl      time.Duration
	idle     time.Duration
	now      func() time.Time
	rand     io.Reader
	log      *slog.Logger
	mux      *http.ServeMux
	paths    map[string]bool
	dir      atomic.Pointer[directory]
	hashes   chan struct{}
	// dummy is a hash checked for an unknown operator, so a refusal takes as long whether or not the operator exists.
	dummy    string
	cookie   string
	totpUsed string
	health   HealthSource
	console  http.Handler

	mu       sync.Mutex
	sessions map[[32]byte]*session
	failures map[string]*failure
	// lastStep is the TOTP time step each operator last signed in with; a code of that step or an earlier one is refused, so a code cannot be replayed.
	lastStep map[string]uint64
	anon     map[string]*anonBudget
	// anonOverflow counts records of anonymous requests left out because maxAnonHosts hosts were tracked.
	anonOverflow int
}

// New returns a Server with the built-in routes.
func New(o Options) (*Server, error) {
	if o.Operators == nil {
		return nil, errors.New("admin: Options.Operators is nil")
	}
	if o.Audit == nil {
		return nil, errors.New("admin: Options.Audit is nil")
	}
	if o.Tokens != nil && o.Tokens.Audience() != authtoken.AdminAudience {
		return nil, fmt.Errorf("admin: Options.Tokens accepts audience %q, want %q", o.Tokens.Audience(), authtoken.AdminAudience)
	}
	if o.Service != "" && !validID(o.Service) {
		return nil, fmt.Errorf("admin: Options.Service %q is not 1 to 64 characters of a-z, 0-9, '.', '_' and '-'", o.Service)
	}
	cfg := Config{SessionTTL: Duration(o.SessionTTL), IdleTimeout: Duration(o.IdleTimeout)}
	if err := cfg.validateLifetimes(); err != nil {
		return nil, err
	}
	s := &Server{
		service:  o.Service,
		tokens:   o.Tokens,
		audit:    o.Audit,
		auditDir: o.AuditDir,
		origins:  slices.Clone(o.AllowedOrigins),
		ttl:      cfg.sessionTTL(),
		idle:     cfg.idleTimeout(),
		now:      o.Now,
		rand:     o.Rand,
		log:      o.Logger,
		mux:      http.NewServeMux(),
		paths:    make(map[string]bool),
		hashes:   make(chan struct{}, hashSlots),
		sessions: make(map[[32]byte]*session),
		failures: make(map[string]*failure),
		lastStep: make(map[string]uint64),
		anon:     make(map[string]*anonBudget),
		cookie:   CookieName,
		totpUsed: o.TOTPUsed,
		health:   o.Health,
		console:  o.Console,
	}
	if o.Service != "" {
		s.cookie = CookieName + "_" + o.Service
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.rand == nil {
		s.rand = rand.Reader
	}
	if s.log == nil {
		s.log = slog.New(slog.DiscardHandler)
	}
	if err := s.SetOperators(o.Operators, o.TOTP); err != nil {
		return nil, err
	}
	dummy, err := passhash.Hash("", passwordParams, s.rand)
	if err != nil {
		return nil, err
	}
	s.dummy = dummy
	s.mux.HandleFunc("POST "+SessionPath, s.signIn)
	s.mux.HandleFunc("DELETE "+SessionPath, s.signOut)
	s.mux.HandleFunc("GET "+WhoamiPath, s.whoami)
	s.mux.HandleFunc("GET "+AuditPath, s.readAudit)
	s.mux.HandleFunc("GET "+OperatorsPath, s.listOperators)
	s.mux.HandleFunc("GET "+HealthPath, s.readHealth)
	for _, p := range []string{SessionPath, WhoamiPath, AuditPath, OperatorsPath, HealthPath} {
		s.paths[p] = true
	}
	if o.Commands != nil {
		ch := &commandHTTP{reg: o.Commands, auth: s}
		s.mux.HandleFunc("GET "+CommandsPath, ch.serveCommands)
		s.mux.HandleFunc("POST "+RunPath, ch.serveRun)
		s.paths[CommandsPath] = true
		s.paths[RunPath] = true
	}
	return s, nil
}

// validateLifetimes checks the session TTL and idle timeout alone.
func (c *Config) validateLifetimes() error {
	return (&Config{Addr: "-", Operators: "-", Audit: "-", SessionTTL: c.SessionTTL, IdleTimeout: c.IdleTimeout}).Validate("")
}

// CookieName returns the name of the Server's session cookie: CookieName, followed by "_" and Options.Service when it is set.
func (s *Server) CookieName() string { return s.cookie }

// SetOperators replaces the operators and TOTP secrets in force, after checking that they match: a secret for every operator with totp: required and none for anyone else. Sessions of operators no longer in the file, or whose password changed, end with their next request.
func (s *Server) SetOperators(ops *Operators, totp *TOTPSecrets) error {
	if err := ops.Validate(); err != nil {
		return err
	}
	if totp != nil {
		if err := totp.Validate(); err != nil {
			return err
		}
	}
	if err := checkPair(ops, totp, "TOTP secrets file"); err != nil {
		return err
	}
	s.dir.Store(&directory{ops: ops, totp: totp})
	return nil
}

// Handle adds a route. It refuses a route with an unknown method, a path outside RoutePrefix or one of the Server's own, an invalid permission or action, or no handler, and a pattern that conflicts with one already added.
func (s *Server) Handle(rt Route) (err error) {
	switch rt.Method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
	default:
		return fmt.Errorf("admin: route %s %s: unsupported method", rt.Method, rt.Path)
	}
	if !strings.HasPrefix(rt.Path, RoutePrefix) || s.paths[rt.Path] {
		return fmt.Errorf("admin: route %s %s: path must be under %s and not one of the server's own", rt.Method, rt.Path, RoutePrefix)
	}
	if !validPermission(rt.Permission) {
		return fmt.Errorf("admin: route %s %s: permission %q is not service.action", rt.Method, rt.Path, rt.Permission)
	}
	if rt.Action != "" && !validPermission(rt.Action) {
		return fmt.Errorf("admin: route %s %s: action %q is not service.action", rt.Method, rt.Path, rt.Action)
	}
	if rt.Handler == nil {
		return fmt.Errorf("admin: route %s %s: no handler", rt.Method, rt.Path)
	}
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("admin: route %s %s: %v", rt.Method, rt.Path, v)
		}
	}()
	s.mux.Handle(rt.Method+" "+rt.Path, s.route(rt))
	return nil
}

// Mount serves h for every path under prefix, a path under RoutePrefix ending in "/" (such as "/admin/v1/pprof/") or a single path (such as "/admin/v1/runtime"), for a handler that authorizes its requests itself with the Server as its Authorizer, as gameserver.Inspector does. It refuses the Server's own paths and a pattern that conflicts with one already added.
func (s *Server) Mount(prefix string, h http.Handler) (err error) {
	if !strings.HasPrefix(prefix, RoutePrefix) || prefix == RoutePrefix || s.paths[prefix] || h == nil {
		return fmt.Errorf("admin: mount %s: path must be under %s, not one of the server's own, with a handler", prefix, RoutePrefix)
	}
	defer func() {
		if v := recover(); v != nil {
			err = fmt.Errorf("admin: mount %s: %v", prefix, v)
		}
	}()
	s.mux.Handle(prefix, h)
	return nil
}

// route wraps a Route's handler with authorization, the permission check and the audit record.
func (s *Server) route(rt Route) http.Handler {
	action := rt.Action
	if action == "" {
		action = rt.Permission
	}
	audited := rt.Method != http.MethodGet || rt.AuditReads
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Authorization comes first, so a request that may not call the route is refused (and audited) as such whatever its reason header; a bad reason from an authorized caller is answered 400 without running the handler, and audited like any other call.
		p, ok := s.require(w, r, rt.Permission)
		if !ok {
			return
		}
		c := &Call{Principal: p}
		sw := &statusWriter{ResponseWriter: w}
		reason, ok := requestReason(r)
		if ok {
			rt.Handler(sw, r, c)
		} else {
			writeJSON(sw, http.StatusBadRequest, map[string]string{"error": "bad_request", "field": ReasonHeader})
		}
		if audited {
			data := c.data
			if data == nil {
				data = make(map[string]any, 4)
			}
			if _, named := data["reason"]; !named && reason != "" {
				data["reason"] = reason
			}
			data["method"], data["path"], data["status"], data["via"], data["remote"] = r.Method, r.URL.Path, sw.code(), p.Via, remoteHost(r)
			rec := audit.Record{Actor: p.Actor(), Action: action, Subject: c.subject, Data: data}
			if err := s.logOperator(r, rec); err != nil {
				s.log.Error("admin: audit record not queued; this log line stands in for it", "err", err, "actor", rec.Actor, "action", rec.Action, "subject", rec.Subject, "data", rec.Data)
			}
		}
	})
}

// require is Require with the Server's refusals audited: a missing permission and a failed CSRF check always, a missing or invalid session or token on a state-changing request. An empty permission admits any operator.
func (s *Server) require(w http.ResponseWriter, r *http.Request, permission string) (*Principal, bool) {
	p, err := s.Authorize(r)
	switch {
	case errors.Is(err, ErrCSRF):
		s.RecordDenial(r, p, DenialCSRF, permission)
		writeError(w, http.StatusForbidden, "csrf")
		return nil, false
	case err != nil:
		if unsafeMethod(r.Method) {
			s.RecordDenial(r, nil, DenialUnauthenticated, permission)
		}
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	case permission != "" && !p.Can(permission):
		s.RecordDenial(r, p, DenialPermission, permission)
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "permission": permission})
		return nil, false
	}
	return p, true
}

// ServeHTTP answers CORS preflight requests from the allowed origins, then serves the built-in routes and the ones added with Handle. Every response is marked uncacheable.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if origin := r.Header.Get("Origin"); origin != "" {
		w.Header().Add("Vary", "Origin")
		allowed := slices.Contains(s.origins, origin)
		if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
			if !allowed {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, "+CSRFHeader+", "+ReasonHeader)
			h.Set("Access-Control-Max-Age", "600")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if allowed {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
		}
	}
	if !strings.HasPrefix(r.URL.Path, RoutePrefix) {
		if s.console != nil && (r.URL.Path == strings.TrimSuffix(ConsolePrefix, "/") || strings.HasPrefix(r.URL.Path, ConsolePrefix)) {
			s.console.ServeHTTP(w, r)
			return
		}
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	s.mux.ServeHTTP(w, r)
}

// Authorize returns the operator behind r: a bearer token for AdminAudience whose subject is "op:<id>" of an operator in the file, issued no earlier than the operator's TokensNotBefore, or a live session cookie of an operator whose password has not changed since sign-in. A state-changing request on a session must come from an allowed origin (or the listener's own) and carry the session's CSRF token; otherwise Authorize returns ErrCSRF with the session's operator, for the refusal's audit record.
func (s *Server) Authorize(r *http.Request) (*Principal, error) {
	dir := s.dir.Load()
	if h := r.Header.Get("Authorization"); h != "" {
		tok, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || s.tokens == nil {
			return nil, ErrUnauthenticated
		}
		claims, err := s.tokens.Verify(tok)
		if err != nil {
			return nil, ErrUnauthenticated
		}
		id, ok := strings.CutPrefix(claims.Subject, "op:")
		if !ok {
			return nil, ErrUnauthenticated
		}
		op, ok := dir.ops.Operator(id)
		if !ok || claims.IssuedAt.Before(op.tokensNotBefore()) {
			return nil, ErrUnauthenticated
		}
		return dir.principal(op, "token"), nil
	}
	sess, key, ok := s.session(r)
	if !ok {
		return nil, ErrUnauthenticated
	}
	op, ok := dir.ops.Operator(sess.operator)
	if !ok || op.Password != sess.password {
		s.mu.Lock()
		delete(s.sessions, key)
		s.mu.Unlock()
		return nil, ErrUnauthenticated
	}
	if unsafeMethod(r.Method) {
		if !s.originAllowed(r, false) || subtle.ConstantTimeCompare([]byte(r.Header.Get(CSRFHeader)), []byte(sess.csrf)) != 1 {
			return dir.principal(op, "session"), ErrCSRF
		}
	}
	return dir.principal(op, "session"), nil
}

// RecordDenial writes an ActionDenied record of r, refused for reason (DenialUnauthenticated, DenialCSRF or DenialPermission); p is the operator, or nil for an anonymous request, whose records are throttled per remote host.
func (s *Server) RecordDenial(r *http.Request, p *Principal, reason, permission string) {
	data := map[string]any{"reason": reason, "method": r.Method, "path": r.URL.Path, "remote": remoteHost(r)}
	if permission != "" {
		data["permission"] = permission
	}
	if p == nil {
		s.logAnonymous(r, audit.Record{Actor: "anonymous", Action: ActionDenied, Subject: r.URL.Path, Data: data})
		return
	}
	rec := audit.Record{Actor: p.Actor(), Action: ActionDenied, Subject: r.URL.Path, Data: data}
	if err := s.logOperator(r, rec); err != nil {
		s.log.Error("admin: audit record not queued; this log line stands in for it", "err", err, "actor", rec.Actor, "action", rec.Action, "subject", rec.Subject, "data", rec.Data)
	}
}

// logOperator writes an operator's record, waiting up to auditWait for room when the AuditLog is an AuditWaiter, even after r's client goes away.
func (s *Server) logOperator(r *http.Request, rec audit.Record) error {
	aw, ok := s.audit.(AuditWaiter)
	if !ok {
		s.audit.Log(rec)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), auditWait)
	defer cancel()
	if err := aw.LogWait(ctx, rec); err != nil {
		return fmt.Errorf("%w: %w", ErrAuditUnavailable, err)
	}
	return nil
}

// logAnonymous writes the record of an anonymous request unless r's remote host has written anonPerWindow of them in the current window, counting the ones it leaves out in the next one it writes.
func (s *Server) logAnonymous(r *http.Request, rec audit.Record) {
	host := remoteHost(r)
	now := s.now()
	s.mu.Lock()
	b, ok := s.anon[host]
	if !ok {
		if len(s.anon) >= maxAnonHosts {
			for h, old := range s.anon {
				if !now.Before(old.start.Add(anonWindow)) && old.suppressed == 0 {
					delete(s.anon, h)
				}
			}
		}
		if len(s.anon) >= maxAnonHosts {
			s.anonOverflow++
			s.mu.Unlock()
			return
		}
		b = &anonBudget{start: now}
		s.anon[host] = b
	}
	if !now.Before(b.start.Add(anonWindow)) {
		b.start, b.n = now, 0
	}
	if b.n >= anonPerWindow {
		b.suppressed++
		s.mu.Unlock()
		return
	}
	b.n++
	suppressed := b.suppressed + s.anonOverflow
	b.suppressed, s.anonOverflow = 0, 0
	s.mu.Unlock()
	if suppressed > 0 {
		if rec.Data == nil {
			rec.Data = make(map[string]any, 1)
		}
		rec.Data["suppressed"] = suppressed
	}
	s.audit.Log(rec)
}

// remoteHost is the host of r's remote address: the client, or the proxy in front of the listener.
func remoteHost(r *http.Request) string {
	if h, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return h
	}
	return r.RemoteAddr
}

func (d *directory) principal(op Operator, via string) *Principal {
	perms, _ := d.ops.Permissions(op.Role)
	return &Principal{Operator: op.ID, Role: op.Role, Permissions: perms, Via: via}
}

// session returns r's live session and its key, refreshing its idle timer.
func (s *Server) session(r *http.Request) (*session, [32]byte, bool) {
	c, err := r.Cookie(s.cookie)
	if err != nil || c.Value == "" {
		return nil, [32]byte{}, false
	}
	key := sha256.Sum256([]byte(c.Value))
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[key]
	if !ok {
		return nil, key, false
	}
	if !now.Before(sess.created.Add(s.ttl)) || !now.Before(sess.seen.Add(s.idle)) {
		delete(s.sessions, key)
		return nil, key, false
	}
	sess.seen = now
	cp := *sess
	return &cp, key, true
}

func unsafeMethod(m string) bool {
	return m != http.MethodGet && m != http.MethodHead && m != http.MethodOptions
}

// originAllowed reports whether r's Origin header is an allowed origin or the listener's own. With noneOK a request without an Origin header, as a command-line tool sends, passes.
func (s *Server) originAllowed(r *http.Request, noneOK bool) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return noneOK
	}
	if slices.Contains(s.origins, origin) {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.Host == r.Host && u.Path == ""
}

// identity is what sign-in and whoami answer.
type identity struct {
	Service     string    `json:"service,omitempty"`
	Operator    string    `json:"operator"`
	Role        string    `json:"role"`
	Permissions []string  `json:"permissions"`
	Via         string    `json:"via"`
	CSRF        string    `json:"csrf,omitempty"`
	Expires     time.Time `json:"expires,omitzero"`
}

type signInRequest struct {
	Operator string `json:"operator"`
	Password string `json:"password"`
	TOTP     string `json:"totp"`
}

// signIn serves POST /admin/v1/session.
func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	if !s.originAllowed(r, true) {
		s.RecordDenial(r, nil, DenialCSRF, "")
		writeError(w, http.StatusForbidden, "csrf")
		return
	}
	var req signInRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxSignInBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large")
			return
		}
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	fail := func(reason string, status int, code string) {
		s.logAnonymous(r, audit.Record{Actor: "anonymous", Action: ActionSignInFailed, Subject: "op:" + req.Operator, Data: map[string]any{"reason": reason, "remote": remoteHost(r)}})
		writeError(w, status, code)
	}
	if !validID(req.Operator) {
		fail("unknown_operator", http.StatusUnauthorized, "invalid_credentials")
		return
	}
	dir := s.dir.Load()
	op, known := dir.ops.Operator(req.Operator)
	// The attempt is counted before the password is checked, so concurrent attempts cannot together run more checks than the lockout allows.
	if !s.reserve(req.Operator, known) {
		fail("locked", http.StatusTooManyRequests, "locked")
		return
	}
	outcome := attemptRefused
	defer func() { s.settle(req.Operator, outcome) }()
	select {
	case s.hashes <- struct{}{}:
	case <-r.Context().Done():
		outcome = attemptUnchecked
		writeError(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	hash := s.dummy
	if known && op.Password != "" {
		hash = op.Password
	}
	match, _, err := passhash.Verify(req.Password, hash)
	<-s.hashes
	if err != nil {
		s.log.Error("admin: password hash", "operator", req.Operator, "err", err)
	}
	if !known || op.Password == "" || !match || len(req.Password) > MaxPasswordBytes {
		fail("credentials", http.StatusUnauthorized, "invalid_credentials")
		return
	}
	if op.TOTP == TOTPRequired {
		secret, _ := dir.totp.Secret(op.ID)
		step, match := matchTOTP(secret, req.TOTP, s.now())
		if match {
			var err error
			match, err = s.useTOTP(op.ID, step)
			if err != nil {
				s.log.Error("admin: record a TOTP code as used", "operator", op.ID, "err", err)
				outcome = attemptUnchecked
				writeError(w, http.StatusServiceUnavailable, "unavailable")
				return
			}
		}
		if !match {
			fail("totp", http.StatusUnauthorized, "invalid_credentials")
			return
		}
	}
	outcome = attemptAccepted
	value, err := s.token()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	csrf, err := s.token()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	p := dir.principal(op, "session")
	// The record is queued before the session exists, so no session goes unrecorded.
	if err := s.logOperator(r, audit.Record{Actor: p.Actor(), Action: ActionSignIn, Subject: p.Actor(), Data: map[string]any{"totp": op.TOTP == TOTPRequired, "remote": remoteHost(r)}}); err != nil {
		s.log.Error("admin: sign-in refused: its audit record was not queued", "operator", op.ID, "err", err)
		writeError(w, http.StatusServiceUnavailable, "audit_unavailable")
		return
	}
	now := s.now()
	s.mu.Lock()
	s.purge(now, op.ID)
	s.sessions[sha256.Sum256([]byte(value))] = &session{operator: op.ID, password: op.Password, csrf: csrf, created: now, seen: now}
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{
		Name:     s.cookie,
		Value:    value,
		Path:     "/admin/",
		MaxAge:   int(s.ttl / time.Second),
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, identity{Service: s.service, Operator: p.Operator, Role: p.Role, Permissions: p.Permissions, Via: p.Via, CSRF: csrf, Expires: now.Add(s.ttl).UTC()})
}

// useTOTP records that operator signed in with a code of step and reports whether the code is still unused: of a later step than the last one this Server accepted and, with Options.TOTPUsed, not recorded in that directory by any Server. It returns an error when the directory cannot record it.
func (s *Server) useTOTP(operator string, step uint64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if step <= s.lastStep[operator] {
		return false, nil
	}
	if s.totpUsed != "" {
		if err := os.MkdirAll(s.totpUsed, 0o700); err != nil {
			return false, err
		}
		prefix := operator + "@"
		f, err := os.OpenFile(filepath.Join(s.totpUsed, prefix+strconv.FormatUint(step, 10)), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if err := f.Close(); err != nil {
			return false, err
		}
		// Drop the operator's records of steps no code is accepted for any longer.
		if entries, err := os.ReadDir(s.totpUsed); err == nil {
			for _, e := range entries {
				rest, ok := strings.CutPrefix(e.Name(), prefix)
				if !ok {
					continue
				}
				if old, err := strconv.ParseUint(rest, 10, 64); err == nil && old+2*totpSkew < step {
					_ = os.Remove(filepath.Join(s.totpUsed, e.Name()))
				}
			}
		}
	}
	s.lastStep[operator] = step
	return true, nil
}

// purge drops expired sessions and the oldest of operator's beyond maxSessionsPerOperator-1, making room for a new one. The caller holds s.mu.
func (s *Server) purge(now time.Time, operator string) {
	type owned struct {
		key     [32]byte
		created time.Time
	}
	var mine []owned
	for k, sess := range s.sessions {
		if !now.Before(sess.created.Add(s.ttl)) || !now.Before(sess.seen.Add(s.idle)) {
			delete(s.sessions, k)
			continue
		}
		if sess.operator == operator {
			mine = append(mine, owned{k, sess.created})
		}
	}
	slices.SortFunc(mine, func(a, b owned) int { return a.created.Compare(b.created) })
	for len(mine) >= maxSessionsPerOperator {
		delete(s.sessions, mine[0].key)
		mine = mine[1:]
	}
}

// reserve claims a sign-in attempt for id before its password is checked. It refuses while id is locked, and while id has as many attempts in flight as refusals left before the lock, so that concurrent attempts cannot together check more than maxFailures passwords per lockout. A full failure table makes room by dropping IDs that are neither locked nor in flight; an ID that is not an operator is refused when there is still no room, an operator never is.
func (s *Server) reserve(id string, operator bool) bool {
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.failures[id]
	if !ok {
		if len(s.failures) >= maxFailureEntries {
			for k, e := range s.failures {
				if e.pending == 0 && (e.until.IsZero() || !now.Before(e.until)) {
					delete(s.failures, k)
				}
			}
		}
		if len(s.failures) >= maxFailureEntries && !operator {
			return false
		}
		f = &failure{}
		s.failures[id] = f
	}
	if !f.until.IsZero() {
		if now.Before(f.until) {
			return false
		}
		f.count, f.until = 0, time.Time{}
	}
	if f.count+f.pending >= maxFailures {
		return false
	}
	f.pending++
	return true
}

// The outcomes of a sign-in attempt, for settle.
const (
	// attemptRefused is a wrong password or TOTP code.
	attemptRefused = iota
	// attemptAccepted is a right password and, when required, TOTP code.
	attemptAccepted
	// attemptUnchecked is an attempt that ended before its credentials were judged.
	attemptUnchecked
)

// settle ends an attempt reserve claimed: a refused one counts towards the lock, which starts once maxFailures refusals in a row are counted, an accepted one clears the count, and an unchecked one leaves it.
func (s *Server) settle(id string, outcome int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, found := s.failures[id]
	if !found {
		return
	}
	f.pending--
	switch outcome {
	case attemptAccepted:
		f.count, f.until = 0, time.Time{}
	case attemptRefused:
		f.count++
		if f.count >= maxFailures {
			f.until = s.now().Add(lockout)
		}
	}
	if f.pending == 0 && f.count == 0 {
		delete(s.failures, id)
	}
}

// signOut serves DELETE /admin/v1/session.
func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, "")
	if !ok {
		return
	}
	if p.Via != "session" {
		writeError(w, http.StatusBadRequest, "not_a_session")
		return
	}
	if c, err := r.Cookie(s.cookie); err == nil {
		s.mu.Lock()
		delete(s.sessions, sha256.Sum256([]byte(c.Value)))
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: s.cookie, Value: "", Path: "/admin/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https", SameSite: http.SameSiteStrictMode})
	rec := audit.Record{Actor: p.Actor(), Action: ActionSignOut, Subject: p.Actor(), Data: map[string]any{"remote": remoteHost(r)}}
	if err := s.logOperator(r, rec); err != nil {
		s.log.Error("admin: audit record not queued; this log line stands in for it", "err", err, "actor", rec.Actor, "action", rec.Action, "subject", rec.Subject)
	}
	w.WriteHeader(http.StatusNoContent)
}

// whoami serves GET /admin/v1/whoami.
func (s *Server) whoami(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, "")
	if !ok {
		return
	}
	id := identity{Service: s.service, Operator: p.Operator, Role: p.Role, Permissions: p.Permissions, Via: p.Via}
	if p.Via == "session" {
		if sess, _, ok := s.session(r); ok {
			id.CSRF = sess.csrf
			id.Expires = sess.created.Add(s.ttl).UTC()
		}
	}
	writeJSON(w, http.StatusOK, id)
}

// auditPage is what GET /admin/v1/audit answers.
type auditPage struct {
	Records []auditRecord `json:"records"`
	Next    string        `json:"next,omitempty"`
	Corrupt int           `json:"corrupt,omitempty"`
}

type auditRecord struct {
	Time    string         `json:"time"`
	Actor   string         `json:"actor"`
	Action  string         `json:"action"`
	Subject string         `json:"subject"`
	Data    map[string]any `json:"data,omitempty"`
}

// readAudit serves GET /admin/v1/audit?from=&to=&actor=&action=&limit=&cursor=.
func (s *Server) readAudit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, PermAuditRead); !ok {
		return
	}
	if s.auditDir == "" {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	q := r.URL.Query()
	var query audit.Query
	for _, f := range []struct {
		name string
		dst  *time.Time
	}{{"from", &query.From}, {"to", &query.To}} {
		if v := q.Get(f.name); v != "" {
			t, err := time.Parse(time.RFC3339Nano, v)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request", "field": f.name})
				return
			}
			*f.dst = t
		}
	}
	query.Actor, query.Action, query.Cursor = q.Get("actor"), q.Get("action"), q.Get("cursor")
	if v := q.Get("limit"); v != "" {
		n, err := parseLimit(v)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request", "field": "limit"})
			return
		}
		query.Limit = n
	}
	page, err := audit.Read(s.auditDir, query)
	if err != nil {
		if errors.Is(err, audit.ErrCursor) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request", "field": "cursor"})
			return
		}
		s.log.Error("admin: read audit log", "err", err)
		writeError(w, http.StatusInternalServerError, "internal")
		return
	}
	out := auditPage{Records: make([]auditRecord, 0, len(page.Records)), Next: page.Next, Corrupt: page.Corrupt}
	for _, rec := range page.Records {
		out.Records = append(out.Records, auditRecord{Time: rec.Time.UTC().Format("2006-01-02T15:04:05.000Z"), Actor: rec.Actor, Action: rec.Action, Subject: rec.Subject, Data: rec.Data})
	}
	writeJSON(w, http.StatusOK, out)
}

// operatorInfo is one operator as GET /admin/v1/operators lists it: never its password hash.
type operatorInfo struct {
	ID   string `json:"id"`
	Role string `json:"role"`
	// Password and TOTP say how the operator signs in, listed only to a caller with PermOperatorsReadAuth: they tell which accounts lack a second factor.
	Password        *bool  `json:"password,omitempty"`
	TOTP            *bool  `json:"totp,omitempty"`
	TokensNotBefore string `json:"tokensNotBefore,omitempty"`
}

// operatorsPage is what GET /admin/v1/operators answers.
type operatorsPage struct {
	Operators []operatorInfo      `json:"operators"`
	Roles     map[string][]string `json:"roles"`
}

// listOperators serves GET /admin/v1/operators: the operators of the file in force, in its order, whether each signs in with a password and with TOTP when the caller has PermOperatorsReadAuth, and the permission patterns of every role, the built-in ones included.
func (s *Server) listOperators(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, PermOperatorsRead)
	if !ok {
		return
	}
	auth := p.Can(PermOperatorsReadAuth)
	dir := s.dir.Load()
	out := operatorsPage{Operators: make([]operatorInfo, 0, len(dir.ops.Operators)), Roles: map[string][]string{}}
	for _, op := range dir.ops.Operators {
		info := operatorInfo{ID: op.ID, Role: op.Role, TokensNotBefore: op.TokensNotBefore}
		if auth {
			password, totp := op.Password != "", op.TOTP == TOTPRequired
			info.Password, info.TOTP = &password, &totp
		}
		out.Operators = append(out.Operators, info)
	}
	for _, name := range BuiltinRoles() {
		out.Roles[name], _ = BuiltinRole(name)
	}
	for name, perms := range dir.ops.Roles {
		out.Roles[name] = slices.Clone(perms)
	}
	writeJSON(w, http.StatusOK, out)
}

// healthReport is what GET /admin/v1/health answers.
type healthReport struct {
	Service string `json:"service,omitempty"`
	Ready   bool   `json:"ready"`
	Error   string `json:"error,omitempty"`
	Metrics string `json:"metrics"`
}

// readHealth serves GET /admin/v1/health from Options.Health: whether the service is ready, why not to a caller with PermHealthReadDetail (the error may name internal hosts; it is logged for everyone else), and its metrics in the Prometheus text format.
func (s *Server) readHealth(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, PermHealthRead)
	if !ok {
		return
	}
	if s.health == nil {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	out := healthReport{Service: s.service, Ready: true}
	if err := s.health.CheckReady(r.Context()); err != nil {
		out.Ready = false
		if p.Can(PermHealthReadDetail) {
			out.Error = err.Error()
		} else {
			s.log.Warn("admin: the service is not ready", "err", err, "operator", p.Operator)
		}
	}
	var b strings.Builder
	s.health.WriteMetrics(r.Context(), &b)
	out.Metrics = b.String()
	writeJSON(w, http.StatusOK, out)
}

// requestReason returns r's ReasonHeader decoded, and false when it is not percent-encoded UTF-8 or, decoded, is longer than MaxReasonBytes or holds a control character.
func requestReason(r *http.Request) (string, bool) {
	raw := r.Header.Get(ReasonHeader)
	if len(raw) > 3*MaxReasonBytes {
		return "", false
	}
	v, err := url.QueryUnescape(raw)
	if err != nil {
		return "", false
	}
	v = strings.TrimSpace(v)
	if len(v) > MaxReasonBytes || !utf8.ValidString(v) {
		return "", false
	}
	for _, c := range v {
		if unicode.IsControl(c) {
			return "", false
		}
	}
	return v, true
}

func parseLimit(v string) (int, error) {
	var n int
	if _, err := fmt.Sscan(v, &n); err != nil || fmt.Sprint(n) != v || n < 1 || n > audit.MaxReadLimit {
		return 0, errors.New("bad limit")
	}
	return n, nil
}

// token returns 32 random bytes in unpadded base64url.
func (s *Server) token() (string, error) {
	var b [32]byte
	if _, err := io.ReadFull(s.rand, b[:]); err != nil {
		return "", fmt.Errorf("admin: random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:]), nil
}

// statusWriter remembers the status a handler wrote.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) code() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}
