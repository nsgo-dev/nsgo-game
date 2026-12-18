package accounts

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

// Permissions of the account service's operator routes.
const (
	// PermRead lets an operator search accounts and view one with its identities, sessions and suspension.
	PermRead = "accounts.read"
	// PermSuspend lets an operator suspend an account and lift its suspension.
	PermSuspend = "accounts.suspend"
	// PermUnlink lets an operator remove an identity from an account.
	PermUnlink = "accounts.unlink"
	// PermRevoke lets an operator end every session of an account.
	PermRevoke = "accounts.revoke"
	// PermExport lets an operator download an account's data export.
	PermExport = "accounts.export"
	// PermDelete lets an operator delete an account.
	PermDelete = "accounts.delete"
)

// ActionUnsuspend is the audit action of lifting a suspension, which needs PermSuspend.
const ActionUnsuspend = "accounts.unsuspend"

// Search page sizes of GET /admin/v1/accounts.
const (
	defaultSearchLimit = 50
	maxSearchLimit     = 100
)

// AdminRoutes returns the service's operator routes, for admin.ListenOptions.Routes. Each requires one permission, and the admin listener writes an audit record of every call, reads included since they return personal data, naming the operator and "account:<id>" (a search names "accounts" and records its query and how many accounts it returned):
//
//	GET    /admin/v1/accounts?q=&id=&email=&provider=&subject=&from=&to=&cursor=&limit=  accounts.read    -> {"accounts", "next"}
//	GET    /admin/v1/accounts/{id}                    accounts.read    -> the account with its identities, sessions and suspension
//	POST   /admin/v1/accounts/{id}/suspend            accounts.suspend {"until", "reason"} -> the suspension
//	DELETE /admin/v1/accounts/{id}/suspend            accounts.suspend -> 204 (audited as accounts.unsuspend)
//	POST   /admin/v1/accounts/{id}/unlink             accounts.unlink  {"provider", "force"} -> 204
//	POST   /admin/v1/accounts/{id}/sessions/revoke    accounts.revoke  -> {"revoked"}
//	GET    /admin/v1/accounts/{id}/export             accounts.export  -> the account's data export
//	DELETE /admin/v1/accounts/{id}                    accounts.delete  -> 204
//
// Search takes either q, which is an email prefix when it contains "@", "provider:subject" when it contains ":", and an ID prefix otherwise, or the fields id (ID prefix), email (email prefix), provider and subject; from and to bound the creation time (RFC 3339, from inclusive, to exclusive), and limit is 1 to 100 (default 50). Pages are ordered by ID and next continues after the last account of a page, so accounts created while an operator pages neither repeat nor push others out. Unlinking an account's last way to sign in needs "force": true, else 409 last_credential.
func (s *Service) AdminRoutes() []admin.Route {
	const account = admin.RoutePrefix + "accounts/{id}"
	return []admin.Route{
		{Method: http.MethodGet, Path: admin.RoutePrefix + "accounts", Permission: PermRead, AuditReads: true, Handler: s.adminSearch},
		{Method: http.MethodGet, Path: account, Permission: PermRead, AuditReads: true, Handler: s.adminAccount},
		{Method: http.MethodPost, Path: account + "/suspend", Permission: PermSuspend, Handler: s.adminSuspend},
		{Method: http.MethodDelete, Path: account + "/suspend", Permission: PermSuspend, Action: ActionUnsuspend, Handler: s.adminUnsuspend},
		{Method: http.MethodPost, Path: account + "/unlink", Permission: PermUnlink, Handler: s.adminUnlink},
		{Method: http.MethodPost, Path: account + "/sessions/revoke", Permission: PermRevoke, Handler: s.adminRevoke},
		{Method: http.MethodGet, Path: account + "/export", Permission: PermExport, AuditReads: true, Handler: s.adminExport},
		{Method: http.MethodDelete, Path: account, Permission: PermDelete, Handler: s.adminDelete},
	}
}

type adminSuspension struct {
	Since  string `json:"since"`
	Until  string `json:"until,omitempty"`
	Reason string `json:"reason,omitempty"`
	By     string `json:"by,omitempty"`
	Active bool   `json:"active"`
}

type adminSession struct {
	ID      string `json:"id"`
	Created string `json:"created"`
}

type adminAccount struct {
	ID            string           `json:"id"`
	Email         string           `json:"email,omitempty"`
	EmailVerified bool             `json:"emailVerified,omitempty"`
	Created       string           `json:"created"`
	Suspension    *adminSuspension `json:"suspension,omitempty"`
}

// adminAccountDetail is an account with what GET /admin/v1/accounts/{id} adds to a search result.
type adminAccountDetail struct {
	adminAccount
	Guest      bool               `json:"guest"`
	Identities []identityResponse `json:"identities"`
	Sessions   []adminSession     `json:"sessions"`
}

type adminSearchResponse struct {
	Accounts []adminAccount `json:"accounts"`
	Next     string         `json:"next,omitempty"`
}

type suspendRequest struct {
	Until  string `json:"until"`
	Reason string `json:"reason"`
}

type unlinkRequest struct {
	Provider string `json:"provider"`
	Force    bool   `json:"force"`
}

type revokeResponse struct {
	Revoked int `json:"revoked"`
}

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func (s *Service) suspensionJSON(sp *Suspension) *adminSuspension {
	if sp == nil {
		return nil
	}
	out := &adminSuspension{Since: formatTime(sp.Since), Reason: sp.Reason, By: sp.Actor, Active: sp.ActiveAt(s.now())}
	if !sp.Until.IsZero() {
		out.Until = formatTime(sp.Until)
	}
	return out
}

func (s *Service) accountJSON(a Account) adminAccount {
	return adminAccount{ID: a.ID, Email: a.Email, EmailVerified: a.EmailVerified, Created: formatTime(a.Created), Suspension: s.suspensionJSON(a.Suspension)}
}

// searchParams are the query parameters GET /admin/v1/accounts accepts.
var searchParams = []string{"q", "id", "email", "provider", "subject", "from", "to", "cursor", "limit"}

// parseSearch reads the query of GET /admin/v1/accounts, refusing unknown or repeated parameters, q together with a field, and malformed times and limits.
func parseSearch(v url.Values) (q AccountQuery, cursor string, limit int, ok bool) {
	for k, vs := range v {
		if !slices.Contains(searchParams, k) || len(vs) != 1 {
			return q, "", 0, false
		}
	}
	q = AccountQuery{IDPrefix: v.Get("id"), EmailPrefix: strings.ToLower(v.Get("email")), Provider: v.Get("provider"), Subject: v.Get("subject")}
	if text := strings.TrimSpace(v.Get("q")); text != "" {
		if q != (AccountQuery{}) {
			return q, "", 0, false
		}
		switch provider, subject, found := strings.Cut(text, ":"); {
		case strings.Contains(text, "@"):
			q.EmailPrefix = strings.ToLower(text)
		case found:
			q.Provider, q.Subject = provider, subject
		default:
			q.IDPrefix = text
		}
	}
	for _, f := range []struct {
		name string
		dst  *time.Time
	}{{"from", &q.CreatedFrom}, {"to", &q.CreatedBefore}} {
		if text := v.Get(f.name); text != "" {
			t, err := time.Parse(time.RFC3339Nano, text)
			if err != nil {
				return q, "", 0, false
			}
			*f.dst = t
		}
	}
	limit = defaultSearchLimit
	if text := v.Get("limit"); text != "" {
		n, err := strconv.Atoi(text)
		if err != nil || n < 1 || n > maxSearchLimit {
			return q, "", 0, false
		}
		limit = n
	}
	return q, v.Get("cursor"), limit, true
}

func (s *Service) adminSearch(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	c.SetSubject("accounts")
	c.Set("query", r.URL.RawQuery)
	q, cursor, limit, ok := parseSearch(r.URL.Query())
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
		return
	}
	page, err := s.SearchAccounts(r.Context(), q, cursor, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	c.Set("results", len(page.Accounts))
	resp := adminSearchResponse{Accounts: make([]adminAccount, 0, len(page.Accounts)), Next: page.Next}
	for _, a := range page.Accounts {
		resp.Accounts = append(resp.Accounts, s.accountJSON(a))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) adminAccount(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	ctx, id := r.Context(), r.PathValue("id")
	c.SetSubject("account:" + id)
	p, err := s.Profile(ctx, id)
	if err != nil {
		writeError(w, err)
		return
	}
	sessions, err := s.Sessions(ctx, id)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := adminAccountDetail{adminAccount: s.accountJSON(p.Account), Guest: p.Guest()}
	resp.Identities = make([]identityResponse, 0, len(p.Identities))
	for _, i := range p.Identities {
		resp.Identities = append(resp.Identities, identityResponse(i))
	}
	resp.Sessions = make([]adminSession, 0, len(sessions))
	for _, sess := range sessions {
		resp.Sessions = append(resp.Sessions, adminSession{ID: sess.ID, Created: formatTime(sess.Created)})
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) adminSuspend(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	id := r.PathValue("id")
	c.SetSubject("account:" + id)
	var req suspendRequest
	if !readBody(w, r, &req) {
		return
	}
	var until time.Time
	if req.Until != "" {
		t, err := time.Parse(time.RFC3339Nano, req.Until)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{"invalid_suspension"})
			return
		}
		until = t
	}
	// Refuse a bad reason before recording it, so a refused request cannot put arbitrary text into the audit log.
	if len(req.Reason) > MaxSuspensionReasonBytes || !utf8.ValidString(req.Reason) {
		writeJSON(w, http.StatusBadRequest, errorResponse{"invalid_suspension"})
		return
	}
	c.Set("until", req.Until)
	c.Set("reason", req.Reason)
	sp, err := s.Suspend(r.Context(), id, until, req.Reason, c.Principal.Actor())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.suspensionJSON(&sp))
}

func (s *Service) adminUnsuspend(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	id := r.PathValue("id")
	c.SetSubject("account:" + id)
	writeDone(w, s.Unsuspend(r.Context(), id, c.Principal.Actor()))
}

func (s *Service) adminUnlink(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	id := r.PathValue("id")
	c.SetSubject("account:" + id)
	var req unlinkRequest
	if !readBody(w, r, &req) {
		return
	}
	c.Set("provider", req.Provider)
	c.Set("force", req.Force)
	err := s.UnlinkIdentity(r.Context(), id, req.Provider)
	if errors.Is(err, ErrLastCredential) && req.Force {
		err = s.RemoveIdentity(r.Context(), id, req.Provider)
	}
	writeDone(w, err)
}

func (s *Service) adminRevoke(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	id := r.PathValue("id")
	c.SetSubject("account:" + id)
	if !readBody(w, r, &struct{}{}) {
		return
	}
	n, err := s.RevokeSessions(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	c.Set("revoked", n)
	writeJSON(w, http.StatusOK, revokeResponse{Revoked: n})
}

func (s *Service) adminExport(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	id := r.PathValue("id")
	c.SetSubject("account:" + id)
	out, err := s.DataExport(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Service) adminDelete(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	id := r.PathValue("id")
	c.SetSubject("account:" + id)
	writeDone(w, s.DeleteAccount(r.Context(), id))
}
