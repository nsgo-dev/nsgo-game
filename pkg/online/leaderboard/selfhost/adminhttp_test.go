package selfhost

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
)

// recordedAudit keeps the records an admin server writes.
type recordedAudit struct {
	mu   sync.Mutex
	recs []audit.Record
}

func (a *recordedAudit) Log(r audit.Record) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.recs = append(a.recs, r)
}

func (a *recordedAudit) records() []audit.Record {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.recs)
}

// adminFixture is a contract fixture's service behind an admin server with three operators: viewer, mod (moderator) and op (operator).
type adminFixture struct {
	*contractFixture
	srv   *admin.Server
	audit *recordedAudit
}

func newAdminFixture(t *testing.T, store Store) *adminFixture {
	t.Helper()
	f := newContractFixture(t, store)
	ops, err := admin.ParseOperators([]byte("version: 1\noperators:\n  - id: viewer\n    role: viewer\n  - id: mod\n    role: moderator\n  - id: op\n    role: operator\n"))
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := authtoken.NewVerifierFor(f.tokenSign.KeySet(), authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	tokens.Now = func() time.Time { return f.now }
	rec := &recordedAudit{}
	srv, err := admin.New(admin.Options{Service: "leaderboard", Operators: ops, Tokens: tokens, Audit: rec, Now: func() time.Time { return f.now }})
	if err != nil {
		t.Fatal(err)
	}
	for _, rt := range f.svc.AdminRoutes() {
		if err := srv.Handle(rt); err != nil {
			t.Fatal(err)
		}
	}
	return &adminFixture{contractFixture: f, srv: srv, audit: rec}
}

// call sends a request as the operator (none when empty) and returns the response.
func (f *adminFixture) call(t *testing.T, operator, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if operator != "" {
		tok, _, err := f.tokenSign.IssueFor("op:"+operator, authtoken.AdminAudience)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	w := httptest.NewRecorder()
	f.srv.ServeHTTP(w, req)
	return w
}

func (f *adminFixture) submit(t *testing.T, board, account string, score int64) {
	t.Helper()
	if _, err := f.svc.Submit(context.Background(), Submission{Board: board, Account: account, Score: score}); err != nil {
		t.Fatal(err)
	}
}

func TestOpenAPIAdminRoutesMatchAdminRoutes(t *testing.T) {
	_, model, _ := loadOpenAPI(t)
	f := newContractFixture(t, nil)
	var got []string
	for _, rt := range f.svc.AdminRoutes() {
		got = append(got, rt.Method+" "+rt.Path)
	}
	slices.Sort(got)
	if want := specRoutes(model, adminPrefix); !slices.Equal(got, want) {
		t.Fatalf("AdminRoutes != openapi.yaml admin routes\nroutes: %v\nspec:   %v", got, want)
	}
}

func TestOpenAPIAdminErrorCodes(t *testing.T) {
	_, model, _ := loadOpenAPI(t)
	documented := specErrorCodes(model, adminPrefix)
	all := map[string]bool{}
	for _, codes := range documented {
		for c := range codes {
			all[c] = true
		}
	}
	// What the routes write: adminErrors, readBody's codes and internal; and what the admin server writes before a route runs.
	written := map[string]bool{"internal": true, "bad_request": true, "request_too_large": true, "unauthorized": true, "forbidden": true, "csrf": true}
	for _, m := range adminErrors {
		written[m.code] = true
		if !documented[m.status][m.code] {
			t.Errorf("adminErrors maps %d %q, which no admin route in openapi.yaml documents", m.status, m.code)
		}
	}
	for c := range written {
		if !all[c] {
			t.Errorf("the admin routes write %q, which openapi.yaml does not document", c)
		}
	}
	for c := range all {
		if !written[c] {
			t.Errorf("openapi.yaml documents %q for an admin route, which none writes", c)
		}
	}
}

func TestOpenAPIAdminContract(t *testing.T) {
	_, model, v := loadOpenAPI(t)
	type adminCase struct {
		name, opKey, operator, method, target, body string
		setup                                       func(t *testing.T, f *adminFixture)
		storeErr                                    error
		cancel                                      bool
		skipReqCheck                                bool
		wantStatus                                  int
		wantError                                   string
	}
	scores := func(t *testing.T, f *adminFixture) {
		f.submit(t, "high-score", "acct-1", 300)
		f.submit(t, "high-score", "acct-2", 200)
		f.submit(t, "weekly", "acct-1", 5)
		if _, err := f.svc.Hide(context.Background(), Hidden{Board: "high-score", Account: "acct-2", Reason: "review", By: "op:mod"}); err != nil {
			t.Fatal(err)
		}
	}
	const (
		boards  = "GET /admin/v1/leaderboard/boards"
		entries = "GET /admin/v1/leaderboard/boards/{board}/entries"
		del     = "DELETE /admin/v1/leaderboard/boards/{board}/entries/{account}"
		hidden  = "GET /admin/v1/leaderboard/boards/{board}/hidden"
		hide    = "POST /admin/v1/leaderboard/boards/{board}/hide"
		unhide  = "POST /admin/v1/leaderboard/boards/{board}/unhide"
		reset   = "POST /admin/v1/leaderboard/boards/{board}/reset"
	)
	failing := errors.New("disk full")
	cases := []adminCase{
		{name: "boards/ok", opKey: boards, operator: "viewer", method: http.MethodGet, target: "/admin/v1/leaderboard/boards", setup: scores, wantStatus: http.StatusOK},
		{name: "boards/unauthorized", opKey: boards, method: http.MethodGet, target: "/admin/v1/leaderboard/boards", skipReqCheck: true, wantStatus: http.StatusUnauthorized, wantError: "unauthorized"},

		{name: "entries/ok", opKey: entries, operator: "viewer", method: http.MethodGet, target: "/admin/v1/leaderboard/boards/high-score/entries?limit=10", setup: scores, wantStatus: http.StatusOK},
		{name: "entries/account", opKey: entries, operator: "viewer", method: http.MethodGet, target: "/admin/v1/leaderboard/boards/high-score/entries?account=acct-2", setup: scores, wantStatus: http.StatusOK},
		{name: "entries/not-ranked", opKey: entries, operator: "viewer", method: http.MethodGet, target: "/admin/v1/leaderboard/boards/high-score/entries?account=nobody", wantStatus: http.StatusNotFound, wantError: "not_ranked"},
		{name: "entries/unknown-board", opKey: entries, operator: "viewer", method: http.MethodGet, target: "/admin/v1/leaderboard/boards/missing/entries", wantStatus: http.StatusNotFound, wantError: "unknown_board"},
		{name: "entries/unknown-period", opKey: entries, operator: "viewer", method: http.MethodGet, target: "/admin/v1/leaderboard/boards/weekly/entries?period=2020-01-06", wantStatus: http.StatusNotFound, wantError: "unknown_period"},
		{name: "entries/bad-limit", opKey: entries, operator: "viewer", method: http.MethodGet, target: "/admin/v1/leaderboard/boards/high-score/entries?limit=x", skipReqCheck: true, wantStatus: http.StatusBadRequest, wantError: "bad_request"},
		{name: "entries/invalid-account", opKey: entries, operator: "viewer", method: http.MethodGet, target: "/admin/v1/leaderboard/boards/high-score/entries?account=%01", wantStatus: http.StatusBadRequest, wantError: "invalid_account"},

		{name: "delete/ok", opKey: del, operator: "mod", method: http.MethodDelete, target: "/admin/v1/leaderboard/boards/high-score/entries/acct-1?period=current", setup: scores, wantStatus: http.StatusOK},
		{name: "delete/forbidden", opKey: del, operator: "viewer", method: http.MethodDelete, target: "/admin/v1/leaderboard/boards/high-score/entries/acct-1?period=current", wantStatus: http.StatusForbidden, wantError: "forbidden"},
		{name: "delete/no-period", opKey: del, operator: "mod", method: http.MethodDelete, target: "/admin/v1/leaderboard/boards/high-score/entries/acct-1", skipReqCheck: true, wantStatus: http.StatusBadRequest, wantError: "bad_request"},
		{name: "delete/invalid-account", opKey: del, operator: "mod", method: http.MethodDelete, target: "/admin/v1/leaderboard/boards/high-score/entries/%01?period=all", wantStatus: http.StatusBadRequest, wantError: "invalid_account"},
		{name: "delete/not-ranked", opKey: del, operator: "mod", method: http.MethodDelete, target: "/admin/v1/leaderboard/boards/high-score/entries/nobody?period=current", wantStatus: http.StatusNotFound, wantError: "not_ranked"},
		{name: "delete/erase-unranked", opKey: del, operator: "mod", method: http.MethodDelete, target: "/admin/v1/leaderboard/boards/high-score/entries/nobody?period=all", wantStatus: http.StatusOK},
		{name: "delete/unknown-period", opKey: del, operator: "mod", method: http.MethodDelete, target: "/admin/v1/leaderboard/boards/weekly/entries/acct-1?period=2020-01-06", wantStatus: http.StatusNotFound, wantError: "unknown_period"},
		{name: "delete/internal", opKey: del, operator: "mod", method: http.MethodDelete, target: "/admin/v1/leaderboard/boards/high-score/entries/acct-1?period=all", storeErr: failing, wantStatus: http.StatusInternalServerError, wantError: "internal"},
		{name: "delete/unavailable", opKey: del, operator: "mod", method: http.MethodDelete, target: "/admin/v1/leaderboard/boards/high-score/entries/acct-1?period=all", cancel: true, wantStatus: http.StatusServiceUnavailable, wantError: "unavailable"},

		{name: "hidden/ok", opKey: hidden, operator: "viewer", method: http.MethodGet, target: "/admin/v1/leaderboard/boards/high-score/hidden", setup: scores, wantStatus: http.StatusOK},
		{name: "hidden/unknown-board", opKey: hidden, operator: "viewer", method: http.MethodGet, target: "/admin/v1/leaderboard/boards/missing/hidden", wantStatus: http.StatusNotFound, wantError: "unknown_board"},

		{name: "hide/ok", opKey: hide, operator: "mod", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/high-score/hide", body: `{"account":"acct-1","until":"2026-12-25T00:00:00Z","reason":"chargeback"}`, wantStatus: http.StatusOK},
		{name: "hide/until-past", opKey: hide, operator: "mod", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/high-score/hide", body: `{"account":"acct-1","until":"2020-01-01T00:00:00Z"}`, wantStatus: http.StatusBadRequest, wantError: "bad_request"},
		{name: "hide/invalid-account", opKey: hide, operator: "mod", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/high-score/hide", body: `{"account":"\u0001"}`, wantStatus: http.StatusBadRequest, wantError: "invalid_account"},
		{name: "hide/unknown-board", opKey: hide, operator: "mod", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/missing/hide", body: `{"account":"acct-1"}`, wantStatus: http.StatusNotFound, wantError: "unknown_board"},
		{name: "hide/too-large", opKey: hide, operator: "mod", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/high-score/hide", body: `{"account":"acct-1","reason":"` + strings.Repeat("x", maxRequestBytes) + `"}`, skipReqCheck: true, wantStatus: http.StatusRequestEntityTooLarge, wantError: "request_too_large"},
		{name: "hide/internal", opKey: hide, operator: "mod", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/high-score/hide", body: `{"account":"acct-1"}`, storeErr: failing, wantStatus: http.StatusInternalServerError, wantError: "internal"},
		{name: "hide/unavailable", opKey: hide, operator: "mod", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/high-score/hide", body: `{"account":"acct-1"}`, cancel: true, wantStatus: http.StatusServiceUnavailable, wantError: "unavailable"},

		{name: "unhide/ok", opKey: unhide, operator: "mod", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/high-score/unhide", body: `{"account":"acct-2"}`, setup: scores, wantStatus: http.StatusNoContent},
		{name: "unhide/not-hidden", opKey: unhide, operator: "mod", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/high-score/unhide", body: `{"account":"acct-1"}`, wantStatus: http.StatusNotFound, wantError: "not_hidden"},
		{name: "unhide/bad-request", opKey: unhide, operator: "mod", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/high-score/unhide", body: `{"account":"acct-1","extra":1}`, skipReqCheck: true, wantStatus: http.StatusBadRequest, wantError: "bad_request"},

		{name: "reset/ok", opKey: reset, operator: "op", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/weekly/reset", setup: scores, wantStatus: http.StatusOK},
		{name: "reset/forbidden", opKey: reset, operator: "mod", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/weekly/reset", wantStatus: http.StatusForbidden, wantError: "forbidden"},
		{name: "reset/too-soon", opKey: reset, operator: "op", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/weekly/reset", setup: func(t *testing.T, f *adminFixture) {
			if _, err := f.svc.ResetBoard(context.Background(), "weekly"); err != nil {
				t.Fatal(err)
			}
		}, wantStatus: http.StatusConflict, wantError: "reset_too_soon"},
		{name: "reset/unknown-board", opKey: reset, operator: "op", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/missing/reset", wantStatus: http.StatusNotFound, wantError: "unknown_board"},
		{name: "reset/internal", opKey: reset, operator: "op", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/weekly/reset", storeErr: failing, wantStatus: http.StatusInternalServerError, wantError: "internal"},
		{name: "reset/unavailable", opKey: reset, operator: "op", method: http.MethodPost, target: "/admin/v1/leaderboard/boards/weekly/reset", cancel: true, wantStatus: http.StatusServiceUnavailable, wantError: "unavailable"},
	}
	covered := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var store Store
			if tc.storeErr != nil {
				store = failingSaveStore{err: tc.storeErr}
			}
			f := newAdminFixture(t, store)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			newReq := func() *http.Request {
				var body io.Reader
				if tc.body != "" {
					body = strings.NewReader(tc.body)
				}
				req := httptest.NewRequest(tc.method, tc.target, body)
				if tc.body != "" {
					req.Header.Set("Content-Type", "application/json")
				}
				if tc.operator != "" {
					tok, _, err := f.tokenSign.IssueFor("op:"+tc.operator, authtoken.AdminAudience)
					if err != nil {
						t.Fatal(err)
					}
					req.Header.Set("Authorization", "Bearer "+tok)
				}
				if tc.cancel {
					ctx, cancel := context.WithCancel(req.Context())
					cancel()
					req = req.WithContext(ctx)
				}
				return req
			}
			if !tc.skipReqCheck {
				if ok, errs := v.ValidateHttpRequestSync(newReq()); !ok {
					for _, e := range errs {
						t.Errorf("request failed OpenAPI validation: %s", e.Error())
					}
				}
			}
			req := newReq()
			w := httptest.NewRecorder()
			f.srv.ServeHTTP(w, req)
			if w.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body: %s)", w.Code, tc.wantStatus, w.Body.String())
			}
			if tc.wantError != "" {
				var er struct{ Error string }
				if err := json.Unmarshal(w.Body.Bytes(), &er); err != nil || er.Error != tc.wantError {
					t.Fatalf("error = %q (%v), want %q", w.Body.String(), err, tc.wantError)
				}
			}
			resp := w.Result()
			defer resp.Body.Close()
			if ok, errs := v.ValidateHttpResponse(req, resp); !ok {
				for _, e := range errs {
					t.Errorf("response failed OpenAPI validation: %s", e.Error())
				}
			}
			validateResponseHeaders(t, model, tc.opKey, resp)
			covered[tc.opKey] = true
		})
	}
	for _, op := range specRoutes(model, adminPrefix) {
		if !covered[op] {
			t.Errorf("openapi.yaml operation %q was not exercised by TestOpenAPIAdminContract", op)
		}
	}
}

func TestAdminRoutesChangeTheBoardsAtOnceAndAreAudited(t *testing.T) {
	f := newAdminFixture(t, nil)
	f.submit(t, "high-score", "acct-1", 300)
	f.submit(t, "high-score", "acct-2", 200)
	f.submit(t, "high-score", "acct-3", 100)
	page := func(viewer string) string {
		t.Helper()
		p, err := f.svc.TopAs(context.Background(), viewer, "high-score", "", 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, e := range p.Entries {
			b.WriteString(e.Account + "#" + strconv.Itoa(e.Rank) + " ")
		}
		return strings.TrimSpace(b.String())
	}

	if w := f.call(t, "mod", http.MethodDelete, "/admin/v1/leaderboard/boards/high-score/entries/acct-1?period=all", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"periods":["all"]`) {
		t.Fatalf("delete = %d %s", w.Code, w.Body)
	}
	if got := page(""); got != "acct-2#1 acct-3#2" {
		t.Fatalf("top after delete = %q", got)
	}
	if w := f.call(t, "mod", http.MethodPost, "/admin/v1/leaderboard/boards/high-score/hide", `{"account":"acct-2","reason":"under review"}`); w.Code != http.StatusOK {
		t.Fatalf("hide = %d %s", w.Code, w.Body)
	}
	if got, own := page("acct-3"), page("acct-2"); got != "acct-3#1" || own != "acct-2#1 acct-3#2" {
		t.Fatalf("top after hide: others %q, own %q", got, own)
	}
	w := f.call(t, "viewer", http.MethodGet, "/admin/v1/leaderboard/boards/high-score/entries", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"account":"acct-2","score":200,"achieved":"2026-11-25T15:30:00Z","hidden":true`) {
		t.Fatalf("entries = %d %s", w.Code, w.Body)
	}
	w = f.call(t, "viewer", http.MethodGet, "/admin/v1/leaderboard/boards", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `{"name":"high-score","reset":"allTime","current":{"id":"all","entries":2},"previous":[],"hidden":1}`) {
		t.Fatalf("boards = %d %s", w.Code, w.Body)
	}
	if w := f.call(t, "mod", http.MethodPost, "/admin/v1/leaderboard/boards/high-score/unhide", `{"account":"acct-2"}`); w.Code != http.StatusNoContent {
		t.Fatalf("unhide = %d %s", w.Code, w.Body)
	}
	if got := page(""); got != "acct-2#1 acct-3#2" {
		t.Fatalf("top after unhide = %q", got)
	}
	f.now = f.now.Add(time.Hour)
	w = f.call(t, "op", http.MethodPost, "/admin/v1/leaderboard/boards/weekly/reset", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"current":{"id":"20261125T163000Z","start":"2026-11-25T16:30:00Z","end":"2026-11-30T00:00:00Z"},"previous":{"id":"2026-11-23"`) {
		t.Fatalf("reset = %d %s", w.Code, w.Body)
	}
	if w := f.call(t, "mod", http.MethodPost, "/admin/v1/leaderboard/boards/weekly/reset", ""); w.Code != http.StatusForbidden {
		t.Fatalf("reset by a moderator = %d", w.Code)
	}

	type rec struct{ actor, action, subject string }
	var got []rec
	for _, r := range f.audit.records() {
		got = append(got, rec{r.Actor, r.Action, r.Subject})
	}
	want := []rec{
		{"op:mod", "leaderboard.delete", "board:high-score/acct-1"},
		{"op:mod", "leaderboard.hide", "board:high-score/acct-2"},
		{"op:mod", "leaderboard.unhide", "board:high-score/acct-2"},
		{"op:op", "leaderboard.reset", "board:weekly"},
		{"op:mod", admin.ActionDenied, "/admin/v1/leaderboard/boards/weekly/reset"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("audit records = %+v\nwant %+v", got, want)
	}
	recs := f.audit.records()
	if p := recs[0].Data["periods"]; !slices.Equal(p.([]string), []string{"all"}) {
		t.Errorf("delete record's periods = %v", p)
	}
	if r := recs[1].Data["reason"]; r != "under review" {
		t.Errorf("hide record's reason = %v", r)
	}
	if removed, err := json.Marshal(recs[0].Data["removed"]); err != nil || string(removed) != `[{"period":"all","score":300,"subscore":0,"achieved":"2026-11-25T15:30:00Z"}]` {
		t.Errorf("delete record's removed entries = %s, %v", removed, err)
	}
	if c := recs[3].Data["current"]; c != "20261125T163000Z" || recs[3].Data["previous"] != "2026-11-23" || recs[3].Data["removed"] != 0 {
		t.Errorf("reset record = %v", recs[3].Data)
	}
}
