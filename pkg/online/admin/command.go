package admin

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
)

// Command endpoint paths and audit action.
const (
	// CommandsPath answers GET with the commands registered on a Registry that the authenticated operator may run.
	CommandsPath = "/admin/v1/commands"
	// RunPath answers POST with {"command", "args"} by running a command registered on a Registry.
	RunPath = "/admin/v1/run"
	// ActionCommandRun is the audit action recorded for every authenticated POST RunPath call that passes permission checks.
	ActionCommandRun = "admin.run"
)

// maxCommandBody bounds POST RunPath request bodies so a large payload cannot exhaust memory.
const maxCommandBody = 64 << 10

// ErrUnknownCommand is returned by Registry.Run when no command with the given name is registered.
var ErrUnknownCommand = errors.New("admin: unknown command")

// CommandFunc executes one registered command and returns its text output.
type CommandFunc func(ctx context.Context, args []string) (string, error)

// Command describes one registered command in a Registry.
type Command struct {
	// Name is the command's identifier: trimmed, non-empty, with no whitespace.
	Name string `json:"name"`
	// Help describes the command and its arguments.
	Help string `json:"help,omitempty"`
	// Permission is the "<service>.<action>" permission required to run the command over HTTP.
	Permission string `json:"permission,omitempty"`
}

type registeredCommand struct {
	cmd Command
	fn  CommandFunc
}

// Registry stores named operator commands with their help text, required permission, and handler.
// It is core-free and safe for concurrent use; a zero-value Registry is ready to use.
// Both the authenticated HTTP admin command handler (CommandHandler / Options.Commands) and
// pkg/tooling/gamedebug's development console build on Registry.
type Registry struct {
	mu       sync.RWMutex
	commands map[string]registeredCommand
}

// NewRegistry returns an empty command registry.
func NewRegistry() *Registry {
	return &Registry{commands: make(map[string]registeredCommand)}
}

// Register adds or replaces the command named name with its help text, required permission, and handler.
// Name is trimmed and must be non-empty without whitespace.
// Permission must be a "<service>.<action>" permission string (such as PermServerKick), or empty for
// local-only registries such as gamedebug.Console; a command with an empty permission is never authorized over HTTP.
func (r *Registry) Register(name, help, permission string, fn CommandFunc) error {
	if r == nil {
		return errors.New("admin: nil registry")
	}
	name = strings.TrimSpace(name)
	if name == "" || strings.IndexFunc(name, unicode.IsSpace) >= 0 {
		return fmt.Errorf("admin: invalid command name %q", name)
	}
	if permission != "" && !validPermission(permission) {
		return fmt.Errorf("admin: command %q: permission %q is not service.action", name, permission)
	}
	if fn == nil {
		return fmt.Errorf("admin: command %q: nil handler", name)
	}
	r.mu.Lock()
	if r.commands == nil {
		r.commands = make(map[string]registeredCommand)
	}
	r.commands[name] = registeredCommand{
		cmd: Command{Name: name, Help: help, Permission: permission},
		fn:  fn,
	}
	r.mu.Unlock()
	return nil
}

// Lookup returns the metadata for the command named name, or false if none is registered.
func (r *Registry) Lookup(name string) (Command, bool) {
	entry, ok := r.lookupEntry(name)
	if !ok {
		return Command{}, false
	}
	return entry.cmd, true
}

func (r *Registry) lookupEntry(name string) (registeredCommand, bool) {
	if r == nil {
		return registeredCommand{}, false
	}
	r.mu.RLock()
	entry, ok := r.commands[name]
	r.mu.RUnlock()
	return entry, ok
}

// Commands returns all registered commands sorted by name.
func (r *Registry) Commands() []Command {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	out := make([]Command, 0, len(r.commands))
	for _, entry := range r.commands {
		out = append(out, entry.cmd)
	}
	r.mu.RUnlock()
	slices.SortFunc(out, func(a, b Command) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return out
}

// Run looks up name and runs its handler with ctx and args without checking permissions.
// It returns ErrUnknownCommand when no command with that name is registered.
func (r *Registry) Run(ctx context.Context, name string, args []string) (string, error) {
	entry, ok := r.lookupEntry(name)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrUnknownCommand, name)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return entry.fn(ctx, args)
}

// CommandHandler returns an http.Handler serving GET CommandsPath and POST RunPath backed by r,
// authenticated by auth and audited to log.
// When log is nil and auth is a *Server, the server's audit log is used.
// A nil auth refuses every request with 401.
func CommandHandler(r *Registry, auth Authorizer, log AuditLog) http.Handler {
	return &commandHTTP{reg: r, auth: auth, audit: log}
}

type commandHTTP struct {
	reg   *Registry
	auth  Authorizer
	audit AuditLog
}

type commandsPage struct {
	Commands []Command `json:"commands"`
}

type runRequest struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

type runResponse struct {
	Command string `json:"command"`
	Output  string `json:"output"`
}

type runErrorResponse struct {
	Error   string `json:"error"`
	Command string `json:"command"`
	Message string `json:"message"`
	Output  string `json:"output,omitempty"`
}

func (h *commandHTTP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.URL.Path {
	case CommandsPath:
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		h.serveCommands(w, r)
	case RunPath:
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
			return
		}
		h.serveRun(w, r)
	default:
		writeError(w, http.StatusNotFound, "not_found")
	}
}

func (h *commandHTTP) serveCommands(w http.ResponseWriter, r *http.Request) {
	p, ok := h.authorize(w, r)
	if !ok {
		return
	}
	all := h.reg.Commands()
	visible := make([]Command, 0, len(all))
	for _, cmd := range all {
		if cmd.Permission != "" && p.Can(cmd.Permission) {
			visible = append(visible, cmd)
		}
	}
	writeJSON(w, http.StatusOK, commandsPage{Commands: visible})
}

func (h *commandHTTP) serveRun(w http.ResponseWriter, r *http.Request) {
	p, ok := h.authorize(w, r)
	if !ok {
		return
	}
	var req runRequest
	r.Body = http.MaxBytesReader(w, r.Body, maxCommandBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			h.recordRun(r, p, r.URL.Path, "", "", nil, "", http.StatusRequestEntityTooLarge, errors.New("request body too large"))
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large")
			return
		}
		h.recordRun(r, p, r.URL.Path, "", "", nil, "", http.StatusBadRequest, errors.New("bad request body"))
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if _, tooLarge := errors.AsType[*http.MaxBytesError](err); tooLarge {
			h.recordRun(r, p, r.URL.Path, "", "", nil, "", http.StatusRequestEntityTooLarge, errors.New("request body too large"))
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large")
			return
		}
		h.recordRun(r, p, r.URL.Path, "", "", nil, "", http.StatusBadRequest, errors.New("unexpected trailing data"))
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	cmdName := strings.TrimSpace(req.Command)
	if cmdName == "" {
		h.recordRun(r, p, r.URL.Path, "", "", nil, "", http.StatusBadRequest, errors.New("empty command"))
		writeError(w, http.StatusBadRequest, "bad_request")
		return
	}
	entry, found := h.reg.lookupEntry(cmdName)
	if !found {
		h.recordRun(r, p, "command:"+cmdName, cmdName, "", req.Args, "", http.StatusNotFound, ErrUnknownCommand)
		writeError(w, http.StatusNotFound, "not_found")
		return
	}
	if entry.cmd.Permission == "" || !p.Can(entry.cmd.Permission) {
		h.recordDenial(r, p, DenialPermission, entry.cmd.Permission)
		if entry.cmd.Permission != "" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "permission": entry.cmd.Permission})
		} else {
			writeError(w, http.StatusForbidden, "forbidden")
		}
		return
	}
	reason, ok := requestReason(r)
	if !ok {
		h.recordRun(r, p, "command:"+entry.cmd.Name, entry.cmd.Name, entry.cmd.Permission, req.Args, "", http.StatusBadRequest, errors.New("invalid reason header"))
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request", "field": ReasonHeader})
		return
	}
	origArgs := slices.Clone(req.Args)
	out, runErr := entry.fn(r.Context(), slices.Clone(req.Args))
	if runErr != nil {
		h.recordRun(r, p, "command:"+entry.cmd.Name, entry.cmd.Name, entry.cmd.Permission, origArgs, reason, http.StatusBadRequest, runErr)
		writeJSON(w, http.StatusBadRequest, runErrorResponse{
			Error:   "command_failed",
			Command: entry.cmd.Name,
			Message: runErr.Error(),
			Output:  out,
		})
		return
	}
	h.recordRun(r, p, "command:"+entry.cmd.Name, entry.cmd.Name, entry.cmd.Permission, origArgs, reason, http.StatusOK, nil)
	writeJSON(w, http.StatusOK, runResponse{Command: entry.cmd.Name, Output: out})
}

func (h *commandHTTP) authorize(w http.ResponseWriter, r *http.Request) (*Principal, bool) {
	if h.auth == nil {
		if unsafeMethod(r.Method) {
			h.recordDenial(r, nil, DenialUnauthenticated, "")
		}
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	}
	p, err := h.auth.Authorize(r)
	switch {
	case errors.Is(err, ErrCSRF):
		h.recordDenial(r, p, DenialCSRF, "")
		writeError(w, http.StatusForbidden, "csrf")
		return nil, false
	case err != nil || p == nil:
		if unsafeMethod(r.Method) {
			h.recordDenial(r, nil, DenialUnauthenticated, "")
		}
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return nil, false
	}
	return p, true
}

func (h *commandHTTP) recordDenial(r *http.Request, p *Principal, reason, permission string) {
	if d, ok := h.auth.(DenialRecorder); ok && d != nil {
		d.RecordDenial(r, p, reason, permission)
		return
	}
	if h.audit == nil {
		return
	}
	data := map[string]any{"reason": reason, "method": r.Method, "path": r.URL.Path, "remote": remoteHost(r)}
	if permission != "" {
		data["permission"] = permission
	}
	actor := "anonymous"
	if p != nil {
		actor = p.Actor()
	}
	h.logAudit(r, audit.Record{Actor: actor, Action: ActionDenied, Subject: r.URL.Path, Data: data})
}

func (h *commandHTTP) recordRun(r *http.Request, p *Principal, subject, cmdName, permission string, args []string, reason string, status int, err error) {
	data := map[string]any{
		"method": r.Method,
		"path":   r.URL.Path,
		"status": status,
		"via":    p.Via,
		"remote": remoteHost(r),
	}
	if cmdName != "" {
		data["command"] = cmdName
	}
	if permission != "" {
		data["permission"] = permission
	}
	if len(args) > 0 {
		data["args"] = args
	}
	if reason != "" {
		data["reason"] = reason
	}
	if err != nil {
		data["error"] = err.Error()
	}
	h.logAudit(r, audit.Record{Actor: p.Actor(), Action: ActionCommandRun, Subject: subject, Data: data})
}

func (h *commandHTTP) logAudit(r *http.Request, rec audit.Record) {
	if h.audit == nil {
		if srv, ok := h.auth.(*Server); ok && srv != nil {
			if err := srv.logOperator(r, rec); err != nil {
				srv.log.Error("admin: audit record not queued; this log line stands in for it", "err", err, "actor", rec.Actor, "action", rec.Action, "subject", rec.Subject, "data", rec.Data)
			}
		}
		return
	}
	if aw, ok := h.audit.(AuditWaiter); ok {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), auditWait)
		defer cancel()
		if err := aw.LogWait(ctx, rec); err != nil {
			if srv, ok := h.auth.(*Server); ok && srv != nil {
				srv.log.Error("admin: audit record not queued; this log line stands in for it", "err", err, "actor", rec.Actor, "action", rec.Action, "subject", rec.Subject, "data", rec.Data)
			}
		}
		return
	}
	h.audit.Log(rec)
}
