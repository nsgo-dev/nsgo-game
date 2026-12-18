package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
)

// token issues an admin bearer token for operator.
func (f *fixture) token(t *testing.T, operator string) string {
	t.Helper()
	tok, _, err := f.signer.IssueFor("op:"+operator, authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestReasonHeaderGoesIntoTheAuditRecord(t *testing.T) {
	f := newFixture(t, "")
	handled := 0
	if err := f.srv.Handle(admin.Route{Method: http.MethodDelete, Path: "/admin/v1/accounts/{id}", Permission: "accounts.delete", Handler: func(w http.ResponseWriter, r *http.Request, c *admin.Call) {
		handled++
		c.SetSubject("account:" + r.PathValue("id"))
		w.WriteHeader(http.StatusNoContent)
	}}); err != nil {
		t.Fatal(err)
	}
	tok := f.token(t, "ada")
	send := func(method, path, reason string) int {
		hr := httptest.NewRequest(method, "http://admin.internal"+path, nil)
		if tok != "" {
			hr.Header.Set("Authorization", "Bearer "+tok)
		}
		if reason != "" {
			hr.Header.Set(admin.ReasonHeader, reason)
		}
		w := httptest.NewRecorder()
		f.srv.ServeHTTP(w, hr)
		return w.Code
	}
	// A reason in any script arrives percent-encoded and is recorded as text.
	if code := send(http.MethodDelete, "/admin/v1/accounts/42", url.QueryEscape("GDPR 請求 #12")); code != http.StatusNoContent {
		t.Fatalf("delete with a reason = %d", code)
	}
	if r := f.audit.last(t); r.Action != "accounts.delete" || r.Data["reason"] != "GDPR 請求 #12" {
		t.Fatalf("record %+v, want the reason", r)
	}
	// A handler's own reason wins over the header.
	if code := send(http.MethodPost, "/admin/v1/accounts/42/suspend", "header+reason"); code != http.StatusOK {
		t.Fatalf("suspend = %d", code)
	}
	if r := f.audit.last(t); r.Data["reason"] != "cheating" {
		t.Fatalf("record %+v, want the handler's reason", r)
	}
	// Without the header the record has no reason.
	if code := send(http.MethodDelete, "/admin/v1/accounts/43", ""); code != http.StatusNoContent {
		t.Fatalf("delete without a reason = %d", code)
	}
	if r := f.audit.last(t); r.Data["reason"] != nil {
		t.Fatalf("record %+v, want no reason", r)
	}
	// A reason that is not percent-encoded UTF-8 text, holds a control character or is too long is refused before the handler runs, and the refusal is audited without the reason.
	bads := []string{"%zz", "%FF%FE", "line%0Abreak", url.QueryEscape(strings.Repeat("x", admin.MaxReasonBytes+1))}
	ran := handled
	for _, bad := range bads {
		if code := send(http.MethodDelete, "/admin/v1/accounts/44", bad); code != http.StatusBadRequest {
			t.Errorf("reason %q = %d, want 400", bad, code)
		}
		if r := f.audit.last(t); r.Action != "accounts.delete" || r.Data["status"] != http.StatusBadRequest || r.Data["reason"] != nil {
			t.Errorf("reason %q recorded as %+v, want a 400 without the reason", bad, r)
		}
	}
	if handled != ran {
		t.Error("the handler ran for a refused reason")
	}
	// Authorization comes before the reason: an anonymous caller with a bad reason is refused as unauthenticated and audited as such, never told the route parses the header.
	tok = ""
	before := f.audit.count()
	if code := send(http.MethodDelete, "/admin/v1/accounts/44", bads[0]); code != http.StatusUnauthorized {
		t.Errorf("anonymous with a bad reason = %d, want 401", code)
	}
	if f.audit.count() != before+1 || f.audit.last(t).Action == "accounts.delete" {
		t.Errorf("anonymous refusal recorded as %+v, want one denial record", f.audit.last(t))
	}
	if handled != ran {
		t.Error("the handler ran for an anonymous caller")
	}
}

func TestOperatorsRouteListsWithoutHashes(t *testing.T) {
	f := newFixtureWith(t, "", func(o *admin.Options) {
		o.Operators.Roles = map[string][]string{"support-lead": {"*.read", "accounts.*"}}
	})
	if w := f.do(req{method: http.MethodGet, path: admin.OperatorsPath}); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d, want 401", w.Code)
	}
	w := f.do(req{method: http.MethodGet, path: admin.OperatorsPath, bearer: f.token(t, "vic")})
	if w.Code != http.StatusOK {
		t.Fatalf("viewer = %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "argon2") {
		t.Fatalf("the operators route leaks password hashes: %s", w.Body)
	}
	type listing struct {
		Operators []struct {
			ID       string `json:"id"`
			Role     string `json:"role"`
			Password *bool  `json:"password"`
			TOTP     *bool  `json:"totp"`
		} `json:"operators"`
		Roles map[string][]string `json:"roles"`
	}
	show := func(b *bool) string {
		if b == nil {
			return "-"
		}
		return fmt.Sprint(*b)
	}
	list := func(body []byte) (listing, string) {
		var got listing
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatal(err)
		}
		var have []any
		for _, op := range got.Operators {
			have = append(have, fmt.Sprintf("%s %s %s %s", op.ID, op.Role, show(op.Password), show(op.TOTP)))
		}
		return got, fmt.Sprint(have)
	}
	// A viewer sees who the operators are, not how they sign in: which of them lack a second factor is for operators.read.auth.
	got, have := list(w.Body.Bytes())
	if want := fmt.Sprint([]any{"ada owner - -", "vic viewer - -", "ci viewer - -"}); have != want {
		t.Errorf("operators for a viewer = %v, want %v", have, want)
	}
	owner := f.do(req{method: http.MethodGet, path: admin.OperatorsPath, bearer: f.token(t, "ada")})
	if owner.Code != http.StatusOK {
		t.Fatalf("owner = %d %s", owner.Code, owner.Body)
	}
	if _, have := list(owner.Body.Bytes()); have != fmt.Sprint([]any{"ada owner true true", "vic viewer true false", "ci viewer false false"}) {
		t.Errorf("operators for the owner = %v", have)
	}
	if len(got.Roles) != len(admin.BuiltinRoles())+1 || fmt.Sprint(got.Roles["support-lead"]) != "[*.read accounts.*]" || fmt.Sprint(got.Roles["viewer"]) != "[*.read]" {
		t.Errorf("roles = %v", got.Roles)
	}
	// operators.read is a permission of its own: a role without it is refused.
	f = newFixtureWith(t, "", func(o *admin.Options) {
		o.Operators.Roles = map[string][]string{"saves": {"cloudsave.read"}}
		o.Operators.Operators = append(o.Operators.Operators, admin.Operator{ID: "sam", Role: "saves"})
	})
	if w := f.do(req{method: http.MethodGet, path: admin.OperatorsPath, bearer: f.token(t, "sam")}); w.Code != http.StatusForbidden {
		t.Errorf("role without operators.read = %d, want 403", w.Code)
	}
}

// fakeHealth is a HealthSource with a fixed answer.
type fakeHealth struct{ err error }

func (h fakeHealth) CheckReady(context.Context) error { return h.err }
func (h fakeHealth) WriteMetrics(_ context.Context, w io.Writer) {
	_, _ = io.WriteString(w, "# TYPE requests_total counter\nrequests_total{route=\"a\"} 3\n")
}

func TestHealthRoute(t *testing.T) {
	f := newFixture(t, "")
	if w := f.do(req{method: http.MethodGet, path: admin.HealthPath, bearer: f.token(t, "vic")}); w.Code != http.StatusNotFound {
		t.Fatalf("without a HealthSource = %d, want 404", w.Code)
	}
	f = newFixtureWith(t, "", func(o *admin.Options) { o.Health = fakeHealth{err: errors.New("database: ping timed out")} })
	if w := f.do(req{method: http.MethodGet, path: admin.HealthPath}); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d, want 401", w.Code)
	}
	w := f.do(req{method: http.MethodGet, path: admin.HealthPath, bearer: f.token(t, "vic")})
	var got struct {
		Service, Error, Metrics string
		Ready                   bool
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("health = %d %s", w.Code, w.Body)
	}
	// A viewer learns the service is not ready, not the error, which may name internal hosts.
	if got.Service != "accounts" || got.Ready || got.Error != "" || !strings.Contains(got.Metrics, `requests_total{route="a"} 3`) {
		t.Fatalf("health for a viewer = %+v", got)
	}
	w = f.do(req{method: http.MethodGet, path: admin.HealthPath, bearer: f.token(t, "ada")})
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("health for the owner = %d %s", w.Code, w.Body)
	}
	if got.Ready || got.Error != "database: ping timed out" {
		t.Fatalf("health for the owner = %+v, want the error", got)
	}
}
