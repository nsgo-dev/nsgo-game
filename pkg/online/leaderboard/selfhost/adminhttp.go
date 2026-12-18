package selfhost

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

// The permissions of the leaderboard's operator routes. The built-in moderator role has PermRead, PermDelete and PermHide; operator and owner have all four.
const (
	// PermRead lets an operator list the boards and read their entries and hidden accounts.
	PermRead = "leaderboard.read"
	// PermDelete lets an operator delete an account's entries.
	PermDelete = "leaderboard.delete"
	// PermHide lets an operator hide and unhide an account.
	PermHide = "leaderboard.hide"
	// PermReset lets an operator reset a board.
	PermReset = "leaderboard.reset"
)

// AdminRoutes returns the leaderboard's operator routes, for the admin listener of package admin (admin.ListenOptions.Routes, or Server.Handle). Each needs one permission, and the admin server writes an audit record of every call that changes something, naming "board:<board>/<account>" or "board:<board>" as its subject:
//
//	GET    /admin/v1/leaderboard/boards                                         (leaderboard.read)  -> {"boards": [{"name", "reset", "current", "previous", "hidden"}]}
//	GET    /admin/v1/leaderboard/boards/{board}/entries?period=&account=&offset=&limit= (leaderboard.read) -> page, every entry with "hidden"
//	DELETE /admin/v1/leaderboard/boards/{board}/entries/{account}?period=       (leaderboard.delete) -> {"board", "account", "periods"}
//	GET    /admin/v1/leaderboard/boards/{board}/hidden                          (leaderboard.read)  -> {"hidden": [hidden]}
//	POST   /admin/v1/leaderboard/boards/{board}/hide   {"account", "until", "reason"} (leaderboard.hide) -> hidden
//	POST   /admin/v1/leaderboard/boards/{board}/unhide {"account"}             (leaderboard.hide)  -> 204
//	POST   /admin/v1/leaderboard/boards/{board}/reset                           (leaderboard.reset) -> {"board", "current", "previous"}
//
// A board's current and previous periods carry the number of entries they hold, and "hidden" counts the accounts hidden on it. The entries route ranks every entry, hidden or not, and with account returns that account's entry alone. DELETE needs period: "current", "previous", a kept period's ID, or "all" to erase the account from the board (DeleteAccount), which also removes its hiding and succeeds when no entry was ranked; its audit record lists the removed entries, and a reset's counts them. until is an RFC 3339 time in the future, or absent to hide until unhidden. Errors are {"error": code}: bad_request and invalid_account 400, unknown_board, unknown_period, not_ranked and not_hidden 404, reset_too_soon 409 (also when the clock stepped back behind the last reset), request_too_large 413, unavailable 503, internal 500. The routes are listed in openapi.yaml beside the player routes.
func (s *Service) AdminRoutes() []admin.Route {
	return []admin.Route{
		{Method: http.MethodGet, Path: "/admin/v1/leaderboard/boards", Permission: PermRead, Handler: s.adminBoards},
		{Method: http.MethodGet, Path: "/admin/v1/leaderboard/boards/{board}/entries", Permission: PermRead, Handler: s.adminEntries},
		{Method: http.MethodDelete, Path: "/admin/v1/leaderboard/boards/{board}/entries/{account}", Permission: PermDelete, Handler: s.adminDelete},
		{Method: http.MethodGet, Path: "/admin/v1/leaderboard/boards/{board}/hidden", Permission: PermRead, Handler: s.adminHidden},
		{Method: http.MethodPost, Path: "/admin/v1/leaderboard/boards/{board}/hide", Permission: PermHide, Handler: s.adminHide},
		{Method: http.MethodPost, Path: "/admin/v1/leaderboard/boards/{board}/unhide", Permission: PermHide, Action: "leaderboard.unhide", Handler: s.adminUnhide},
		{Method: http.MethodPost, Path: "/admin/v1/leaderboard/boards/{board}/reset", Permission: PermReset, Handler: s.adminReset},
	}
}

type adminPeriod struct {
	periodResponse
	Entries int `json:"entries"`
}

type adminBoard struct {
	Name     string        `json:"name"`
	Reset    string        `json:"reset"`
	Current  adminPeriod   `json:"current"`
	Previous []adminPeriod `json:"previous"`
	Hidden   int           `json:"hidden"`
}

type adminEntry struct {
	entryResponse
	Hidden bool `json:"hidden"`
}

type adminPage struct {
	Board   string         `json:"board"`
	Period  periodResponse `json:"period"`
	Total   int            `json:"total"`
	Entries []adminEntry   `json:"entries"`
}

type adminDeleted struct {
	Board   string   `json:"board"`
	Account string   `json:"account"`
	Periods []string `json:"periods"`
}

type adminHiddenJSON struct {
	Account string `json:"account"`
	Until   string `json:"until,omitempty"`
	Reason  string `json:"reason,omitempty"`
	By      string `json:"by,omitempty"`
	At      string `json:"at"`
}

type adminHideRequest struct {
	Account string `json:"account"`
	Until   string `json:"until,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

type adminUnhideRequest struct {
	Account string `json:"account"`
}

type adminResetResponse struct {
	Board    string          `json:"board"`
	Current  periodResponse  `json:"current"`
	Previous *periodResponse `json:"previous,omitempty"`
}

func hiddenJSON(h Hidden) adminHiddenJSON {
	out := adminHiddenJSON{Account: h.Account, Reason: h.Reason, By: h.By, At: h.At.UTC().Format(time.RFC3339)}
	if !h.Until.IsZero() {
		out.Until = h.Until.UTC().Format(time.RFC3339)
	}
	return out
}

func (s *Service) adminBoards(w http.ResponseWriter, r *http.Request, _ *admin.Call) {
	resp := struct {
		Boards []adminBoard `json:"boards"`
	}{Boards: []adminBoard{}}
	for _, bc := range s.counts(r.Context()) {
		ab := adminBoard{Name: bc.def.Name, Reset: string(bc.def.Reset), Current: adminPeriod{periodJSON(bc.current.period), bc.current.entries}, Previous: []adminPeriod{}, Hidden: bc.hidden}
		for _, p := range bc.previous {
			ab.Previous = append(ab.Previous, adminPeriod{periodJSON(p.period), p.entries})
		}
		resp.Boards = append(resp.Boards, ab)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) adminEntries(w http.ResponseWriter, r *http.Request, _ *admin.Call) {
	q := r.URL.Query()
	board := r.PathValue("board")
	if account := q.Get("account"); account != "" {
		page, hidden, err := s.entryAll(r.Context(), board, q.Get("period"), account)
		if err != nil {
			writeAdminError(w, err)
			return
		}
		writeAdminPage(w, page, map[string]bool{account: hidden})
		return
	}
	offset, ok1 := intParam(q.Get("offset"), 0)
	limit, ok2 := intParam(q.Get("limit"), DefaultLimit)
	if !ok1 || !ok2 {
		writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
		return
	}
	hidden, err := s.HiddenAccounts(r.Context(), board)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	page, err := s.top(r.Context(), "", true, board, q.Get("period"), offset, limit)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	set := make(map[string]bool, len(hidden))
	for _, h := range hidden {
		set[h.Account] = true
	}
	writeAdminPage(w, page, set)
}

func writeAdminPage(w http.ResponseWriter, page Page, hidden map[string]bool) {
	resp := adminPage{Board: page.Board, Period: periodJSON(page.Period), Total: page.Total, Entries: make([]adminEntry, 0, len(page.Entries))}
	for _, e := range page.Entries {
		resp.Entries = append(resp.Entries, adminEntry{entryJSON(e), hidden[e.Account]})
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) adminDelete(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	board, account, period := r.PathValue("board"), r.PathValue("account"), r.URL.Query().Get("period")
	c.SetSubject("board:" + board + "/" + account)
	c.Set("period", period)
	if period == "" {
		writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
		return
	}
	d, err := s.DeleteAccount(r.Context(), board, period, account)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	ids := d.Periods()
	removed := make([]auditEntry, 0, len(d.Entries))
	for _, e := range d.Entries {
		removed = append(removed, auditEntry{Period: e.Period, Score: e.Score, Subscore: e.Subscore, Achieved: e.Achieved.Format(time.RFC3339Nano)})
	}
	c.Set("periods", ids)
	c.Set("removed", removed)
	if d.Hidden != nil {
		c.Set("unhidden", hiddenJSON(*d.Hidden))
	}
	writeJSON(w, http.StatusOK, adminDeleted{Board: board, Account: account, Periods: ids})
}

// auditEntry is a removed entry as the audit record of a delete keeps it, so an operator's mistake can be seen and undone by hand.
type auditEntry struct {
	Period   string `json:"period"`
	Score    int64  `json:"score"`
	Subscore int64  `json:"subscore"`
	Achieved string `json:"achieved"`
}

func (s *Service) adminHidden(w http.ResponseWriter, r *http.Request, _ *admin.Call) {
	hidden, err := s.HiddenAccounts(r.Context(), r.PathValue("board"))
	if err != nil {
		writeAdminError(w, err)
		return
	}
	resp := struct {
		Hidden []adminHiddenJSON `json:"hidden"`
	}{Hidden: make([]adminHiddenJSON, 0, len(hidden))}
	for _, h := range hidden {
		resp.Hidden = append(resp.Hidden, hiddenJSON(h))
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Service) adminHide(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	board := r.PathValue("board")
	c.SetSubject("board:" + board)
	var req adminHideRequest
	if !readBody(w, r, &req) {
		return
	}
	c.SetSubject("board:" + board + "/" + req.Account)
	h := Hidden{Board: board, Account: req.Account, Reason: req.Reason, By: c.Principal.Actor()}
	if req.Until != "" {
		until, err := time.Parse(time.RFC3339, req.Until)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
			return
		}
		h.Until = until
		c.Set("until", until.UTC().Format(time.RFC3339))
	}
	if req.Reason != "" {
		c.Set("reason", req.Reason)
	}
	h, err := s.Hide(r.Context(), h)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, hiddenJSON(h))
}

func (s *Service) adminUnhide(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	board := r.PathValue("board")
	c.SetSubject("board:" + board)
	var req adminUnhideRequest
	if !readBody(w, r, &req) {
		return
	}
	c.SetSubject("board:" + board + "/" + req.Account)
	if err := s.Unhide(r.Context(), board, req.Account); err != nil {
		writeAdminError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) adminReset(w http.ResponseWriter, r *http.Request, c *admin.Call) {
	board := r.PathValue("board")
	c.SetSubject("board:" + board)
	res, err := s.ResetBoard(r.Context(), board)
	if err != nil {
		writeAdminError(w, err)
		return
	}
	c.Set("current", res.Current.ID)
	c.Set("removed", res.Removed)
	resp := adminResetResponse{Board: board, Current: periodJSON(res.Current)}
	if res.Previous.ID != "" {
		pj := periodJSON(res.Previous)
		resp.Previous = &pj
		c.Set("previous", res.Previous.ID)
	}
	writeJSON(w, http.StatusOK, resp)
}

// adminErrors are the codes of the operator routes' errors.
var adminErrors = []errorMapping{
	{ErrUnknownBoard, http.StatusNotFound, "unknown_board"},
	{ErrUnknownPeriod, http.StatusNotFound, "unknown_period"},
	{ErrNotRanked, http.StatusNotFound, "not_ranked"},
	{ErrNotHidden, http.StatusNotFound, "not_hidden"},
	{ErrInvalidAccount, http.StatusBadRequest, "invalid_account"},
	{ErrInvalidHide, http.StatusBadRequest, "bad_request"},
	{ErrInvalidQuery, http.StatusBadRequest, "bad_request"},
	{ErrResetTooSoon, http.StatusConflict, "reset_too_soon"},
	{context.DeadlineExceeded, http.StatusServiceUnavailable, "unavailable"},
	{context.Canceled, http.StatusServiceUnavailable, "unavailable"},
}

func writeAdminError(w http.ResponseWriter, err error) {
	for _, m := range adminErrors {
		if errors.Is(err, m.err) {
			writeJSON(w, m.status, errorResponse{m.code})
			return
		}
	}
	writeJSON(w, http.StatusInternalServerError, errorResponse{"internal"})
}
