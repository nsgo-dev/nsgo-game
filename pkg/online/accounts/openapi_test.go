package accounts

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction"
	"github.com/nsgo-dev/nsgo-game/pkg/online/audit"
	"github.com/pb33f/libopenapi"
	validator "github.com/pb33f/libopenapi-validator"
	"github.com/pb33f/libopenapi-validator/config"
	v3 "github.com/pb33f/libopenapi/datamodel/high/v3"
)

func loadOpenAPI(t *testing.T) (*v3.Document, validator.Validator) {
	t.Helper()
	doc, err := libopenapi.NewDocument(openapiSpec)
	if err != nil {
		t.Fatalf("libopenapi.NewDocument: %v", err)
	}
	if !strings.HasPrefix(doc.GetVersion(), "3.1.") {
		t.Fatalf("openapi version = %q, want 3.1.x", doc.GetVersion())
	}
	model, err := doc.BuildV3Model()
	if err != nil {
		t.Fatalf("BuildV3Model: %v", err)
	}
	v, errs := validator.NewValidator(
		doc,
		config.WithStrictMode(),
		config.WithFormatAssertions(),
		config.WithStrictIgnoredHeaders("Content-Type", "Content-Length", "Accept", "Accept-Encoding", "Host", "User-Agent"),
	)
	if len(errs) > 0 {
		t.Fatalf("NewValidator: %v", errs)
	}
	t.Cleanup(v.Release)
	return &model.Model, v
}

func specRoutes(model *v3.Document) []string {
	var routes []string
	if model.Paths == nil || model.Paths.PathItems == nil {
		return routes
	}
	for pathStr, item := range model.Paths.PathItems.FromOldest() {
		for method := range item.GetOperations().FromOldest() {
			routes = append(routes, strings.ToUpper(method)+" "+pathStr)
		}
	}
	slices.Sort(routes)
	return routes
}

func isAdminOp(op string) bool {
	_, pathStr, _ := strings.Cut(op, " ")
	return strings.HasPrefix(pathStr, admin.RoutePrefix)
}

func TestOpenAPIDocumentValid(t *testing.T) {
	model, v := loadOpenAPI(t)
	if model.Info == nil || model.Info.Version == "" {
		t.Fatal("openapi.yaml must declare info.version")
	}
	if ok, errs := v.ValidateDocument(); !ok {
		for _, err := range errs {
			t.Errorf("document validation error: %s", err.Error())
		}
	}
}

func TestOpenAPIRoutesMatchHandler(t *testing.T) {
	model, _ := loadOpenAPI(t)
	svc := newContractService(t, nil, nil)
	_, got := svc.newMux()
	for _, route := range svc.AdminRoutes() {
		got = append(got, route.Method+" "+route.Path)
	}
	slices.Sort(got)
	want := specRoutes(model)
	if !slices.Equal(got, want) {
		t.Fatalf("handler and admin routes != openapi.yaml routes\nhandler: %v\nspec:    %v", got, want)
	}

	// Ensure http.go registers routes only through the recording handle helper.
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "http.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	muxHandleCalls := 0
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok && id.Name == "mux" && (sel.Sel.Name == "Handle" || sel.Sel.Name == "HandleFunc") {
			muxHandleCalls++
		}
		return true
	})
	if muxHandleCalls != 1 {
		t.Fatalf("http.go has %d direct mux.Handle/HandleFunc calls, want 1 (inside the recording handle helper)", muxHandleCalls)
	}
}

func specErrorCodes(model *v3.Document) map[int]map[string]bool {
	out := map[int]map[string]bool{}
	if model.Paths == nil || model.Paths.PathItems == nil {
		return out
	}
	for _, item := range model.Paths.PathItems.FromOldest() {
		for _, op := range item.GetOperations().FromOldest() {
			if op.Responses == nil || op.Responses.Codes == nil {
				continue
			}
			for statusStr, resp := range op.Responses.Codes.FromOldest() {
				status, err := strconv.Atoi(statusStr)
				if err != nil || status < 400 || resp.Content == nil {
					continue
				}
				mt, ok := resp.Content.Get("application/json")
				if !ok || mt.Schema == nil {
					continue
				}
				schema := mt.Schema.Schema()
				if schema == nil || schema.Properties == nil {
					continue
				}
				errProp, ok := schema.Properties.Get("error")
				if !ok || errProp.Schema() == nil {
					continue
				}
				for _, ev := range errProp.Schema().Enum {
					if out[status] == nil {
						out[status] = map[string]bool{}
					}
					out[status][ev.Value] = true
				}
			}
		}
	}
	return out
}

func collectErrorLiterals(f *ast.File, literalCodes map[string]bool) {
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		id, ok := lit.Type.(*ast.Ident)
		if !ok || (id.Name != "errorResponse" && id.Name != "suspendedResponse") {
			return true
		}
		for _, elt := range lit.Elts {
			switch e := elt.(type) {
			case *ast.KeyValueExpr:
				if k, ok := e.Key.(*ast.Ident); ok && k.Name == "Error" {
					if bl, ok := e.Value.(*ast.BasicLit); ok && bl.Kind == token.STRING {
						if s, err := strconv.Unquote(bl.Value); err == nil {
							literalCodes[s] = true
						}
					}
				}
			case *ast.BasicLit:
				if e.Kind == token.STRING {
					if s, err := strconv.Unquote(e.Value); err == nil {
						literalCodes[s] = true
					}
				}
			}
		}
		return true
	})
}

func TestOpenAPIErrorCodesMatchHandler(t *testing.T) {
	model, _ := loadOpenAPI(t)
	documented := specErrorCodes(model)

	handlerCodes := map[int]map[string]bool{
		http.StatusInternalServerError: {"internal": true},
		http.StatusForbidden:           {"suspended": true},
	}
	for _, m := range errorMappings {
		if handlerCodes[m.status] == nil {
			handlerCodes[m.status] = map[string]bool{}
		}
		handlerCodes[m.status][m.code] = true
	}

	literalCodes := map[string]bool{}
	for _, name := range []string{"http.go", "admin_http.go"} {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		collectErrorLiterals(file, literalCodes)
	}

	for status, codes := range handlerCodes {
		for code := range codes {
			if !documented[status][code] {
				t.Errorf("writeError maps %d %q, which is missing from openapi.yaml", status, code)
			}
		}
	}

	allDocumented := map[string]bool{}
	for _, codes := range documented {
		for code := range codes {
			allDocumented[code] = true
		}
	}
	for code := range literalCodes {
		if !allDocumented[code] {
			t.Errorf("http.go or admin_http.go writes %q, which is missing from openapi.yaml", code)
		}
	}

	allHandler := map[string]bool{}
	for _, codes := range handlerCodes {
		for code := range codes {
			allHandler[code] = true
		}
	}
	for code := range literalCodes {
		allHandler[code] = true
	}
	// The admin server answers these on the operator routes itself (admin.Server.require).
	for status, codes := range map[int][]string{
		http.StatusUnauthorized: {"unauthorized"},
		http.StatusForbidden:    {"forbidden", "csrf"},
	} {
		for _, code := range codes {
			if !documented[status][code] {
				t.Errorf("the admin server writes %d %q, which is missing from openapi.yaml", status, code)
			}
			allHandler[code] = true
		}
	}
	for status, codes := range documented {
		for code := range codes {
			if !allHandler[code] {
				t.Errorf("openapi.yaml documents %d %q, which neither http.go, admin_http.go nor the admin server writes", status, code)
			}
		}
	}
}

func TestOpenAPIServed(t *testing.T) {
	svc := newContractService(t, nil, nil)
	h := svc.Handler()

	// Unauthenticated fetch succeeds.
	req := httptest.NewRequest(http.MethodGet, "/v1/openapi.yaml", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/openapi.yaml = %d %s", rec.Code, rec.Body)
	}
	mediaType, _, err := mime.ParseMediaType(rec.Header().Get("Content-Type"))
	if err != nil || mediaType != "application/yaml" {
		t.Fatalf("Content-Type = %q (parsed %q, err %v)", rec.Header().Get("Content-Type"), mediaType, err)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	if !bytes.Equal(rec.Body.Bytes(), openapiSpec) {
		t.Fatal("GET /v1/openapi.yaml body does not match embedded openapi.yaml")
	}

	// Allowed CORS origin can fetch it and pass preflight.
	corsReq := httptest.NewRequest(http.MethodGet, "/v1/openapi.yaml", nil)
	corsReq.Header.Set("Origin", "https://play.example.com")
	corsRec := httptest.NewRecorder()
	h.ServeHTTP(corsRec, corsReq)
	if corsRec.Code != http.StatusOK || corsRec.Header().Get("Access-Control-Allow-Origin") != "https://play.example.com" {
		t.Fatalf("CORS GET /v1/openapi.yaml = %d %v", corsRec.Code, corsRec.Header())
	}

	preReq := httptest.NewRequest(http.MethodOptions, "/v1/openapi.yaml", nil)
	preReq.Header.Set("Origin", "https://play.example.com")
	preReq.Header.Set("Access-Control-Request-Method", "GET")
	preRec := httptest.NewRecorder()
	h.ServeHTTP(preRec, preReq)
	if preRec.Code != http.StatusNoContent || preRec.Header().Get("Access-Control-Allow-Origin") != "https://play.example.com" {
		t.Fatalf("CORS OPTIONS /v1/openapi.yaml = %d %v", preRec.Code, preRec.Header())
	}

	// Disallowed origin gets no CORS allow header.
	evilReq := httptest.NewRequest(http.MethodGet, "/v1/openapi.yaml", nil)
	evilReq.Header.Set("Origin", "https://evil.example.com")
	evilRec := httptest.NewRecorder()
	h.ServeHTTP(evilRec, evilReq)
	if evilRec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("disallowed origin got CORS header: %v", evilRec.Header())
	}
}

func newContractService(t *testing.T, store Store, mutate func(*Config)) *Service {
	return newContractServiceWithMailer(t, store, nil, mutate)
}

func newContractServiceWithMailer(t *testing.T, store Store, mailer Mailer, mutate func(*Config)) *Service {
	t.Helper()
	key, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig("https://accounts.example.com", "test-game")
	cfg.AllowedOrigins = []string{"https://play.example.com"}
	cfg.Audiences = []string{"cloudsave"}
	if mutate != nil {
		mutate(&cfg)
	}
	if store == nil {
		store = NewMemoryStore()
	}
	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	svc, err := New(cfg, Options{
		Store:  store,
		Key:    key,
		Mailer: mailer,
		Now:    func() time.Time { return now },
		Identities: map[string]IdentityVerifier{
			"steam": IdentityVerifierFunc(func(_ context.Context, cred string) (string, error) {
				if sub, ok := strings.CutPrefix(cred, "ok:"); ok && sub != "" {
					return sub, nil
				}
				return "", errors.New("bad ticket")
			}),
			"apple": IdentityVerifierFunc(func(_ context.Context, cred string) (string, error) {
				if sub, ok := strings.CutPrefix(cred, "ok:"); ok && sub != "" {
					return sub, nil
				}
				return "", errors.New("bad token")
			}),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

type failingAccountStore struct {
	err error
}

func (f failingAccountStore) CreateAccount(context.Context, Account, string, ...Identity) error {
	return f.err
}
func (f failingAccountStore) Account(context.Context, string) (Account, error) {
	return Account{}, f.err
}
func (f failingAccountStore) AccountByEmail(context.Context, string) (Account, string, error) {
	return Account{}, "", f.err
}
func (f failingAccountStore) SetEmail(context.Context, string, string, string) error { return f.err }
func (f failingAccountStore) SetPasswordHash(context.Context, string, string, string) error {
	return f.err
}
func (f failingAccountStore) ChangePasswordHash(context.Context, string, string, string) error {
	return f.err
}
func (f failingAccountStore) LinkIdentity(context.Context, string, Identity, time.Time) error {
	return f.err
}
func (f failingAccountStore) UnlinkIdentity(context.Context, string, string) error { return f.err }
func (f failingAccountStore) AccountByIdentity(context.Context, Identity) (Account, error) {
	return Account{}, f.err
}
func (f failingAccountStore) Identities(context.Context, string) ([]Identity, error) {
	return nil, f.err
}
func (f failingAccountStore) CreateSession(context.Context, Session) error { return f.err }
func (f failingAccountStore) Session(context.Context, string) (Session, error) {
	return Session{}, f.err
}
func (f failingAccountStore) DeleteSession(context.Context, string) error { return f.err }
func (f failingAccountStore) DeleteAccount(context.Context, string) error { return f.err }
func (f failingAccountStore) SearchAccounts(context.Context, AccountQuery, string, int) (AccountPage, error) {
	return AccountPage{}, f.err
}
func (f failingAccountStore) SetSuspension(context.Context, string, *Suspension) error { return f.err }
func (f failingAccountStore) RemoveIdentity(context.Context, string, string) error     { return f.err }
func (f failingAccountStore) Sessions(context.Context, string) ([]Session, error)      { return nil, f.err }
func (f failingAccountStore) DeleteSessions(context.Context, string) (int, error)      { return 0, f.err }
func (f failingAccountStore) CreateCode(context.Context, Code) error                   { return f.err }
func (f failingAccountStore) Code(context.Context, string) (Code, error)               { return Code{}, f.err }
func (f failingAccountStore) DeleteCode(context.Context, string) error                 { return f.err }
func (f failingAccountStore) VerifyEmailCode(context.Context, string, string, time.Time) (string, error) {
	return "", f.err
}
func (f failingAccountStore) ResetPasswordCode(context.Context, string, string, string, time.Time) (string, error) {
	return "", f.err
}

func findSpecResponse(model *v3.Document, opKey string, status int) (*v3.Response, error) {
	method, pathStr, ok := strings.Cut(opKey, " ")
	if !ok {
		return nil, fmt.Errorf("bad op key %q", opKey)
	}
	item, ok := model.Paths.PathItems.Get(pathStr)
	if !ok {
		return nil, fmt.Errorf("path %q not in spec", pathStr)
	}
	op, ok := item.GetOperations().Get(strings.ToLower(method))
	if !ok {
		return nil, fmt.Errorf("operation %s %s not in spec", method, pathStr)
	}
	resp, ok := op.Responses.Codes.Get(strconv.Itoa(status))
	if !ok {
		return nil, fmt.Errorf("status %d not documented for %s", status, opKey)
	}
	return resp, nil
}

func validateResponseHeaders(t *testing.T, model *v3.Document, opKey string, resp *http.Response) {
	t.Helper()
	specResp, err := findSpecResponse(model, opKey, resp.StatusCode)
	if err != nil {
		t.Fatalf("%v", err)
	}
	declared := map[string]*v3.Header{}
	if specResp.Headers != nil {
		for k, h := range specResp.Headers.FromOldest() {
			declared[http.CanonicalHeaderKey(k)] = h
		}
	}
	for k := range resp.Header {
		ck := http.CanonicalHeaderKey(k)
		if ck == "Content-Type" || ck == "Content-Length" {
			continue
		}
		if _, ok := declared[ck]; !ok {
			t.Errorf("%s %d: undocumented response header %q = %q", opKey, resp.StatusCode, ck, resp.Header.Get(ck))
		}
	}
	for ck, h := range declared {
		val := resp.Header.Get(ck)
		if h.Required && val == "" {
			t.Errorf("%s %d: missing required response header %q", opKey, resp.StatusCode, ck)
			continue
		}
		if val == "" || h.Schema == nil {
			continue
		}
		schema := h.Schema.Schema()
		if schema == nil {
			continue
		}
		if len(schema.Enum) > 0 {
			matched := false
			for _, ev := range schema.Enum {
				if ev.Value == val {
					matched = true
					break
				}
			}
			if !matched {
				t.Errorf("%s %d: header %q = %q not in spec enum", opKey, resp.StatusCode, ck, val)
			}
		}
		if schema.Pattern != "" {
			re := regexp.MustCompile(schema.Pattern)
			if !re.MatchString(val) {
				t.Errorf("%s %d: header %q = %q does not match pattern %q", opKey, resp.StatusCode, ck, val, schema.Pattern)
			}
		}
	}
}

func TestOpenAPIPlayerContract(t *testing.T) {
	model, v := loadOpenAPI(t)
	svc := newContractService(t, nil, nil)
	h := svc.Handler()
	coveredOps := map[string]bool{}

	type callOpt struct {
		op             string
		body           string
		token          string
		skipReqCheck   bool
		wantReqInvalid bool
		wantStatus     int
		wantErrorCode  string
		handler        http.Handler
	}
	call := func(method, target string, opt callOpt) []byte {
		t.Helper()
		handler := opt.handler
		if handler == nil {
			handler = h
		}
		opKey := opt.op
		if opKey == "" {
			opKey = method + " " + target
		}
		var bodyBytes []byte
		var bodyReader io.Reader
		if opt.body != "" {
			bodyBytes = []byte(opt.body)
			bodyReader = bytes.NewReader(bodyBytes)
		}
		req := httptest.NewRequest(method, target, bodyReader)
		if opt.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if opt.token != "" {
			req.Header.Set("Authorization", "Bearer "+opt.token)
		}
		if !opt.skipReqCheck {
			reqCopy := req.Clone(req.Context())
			if bodyBytes != nil {
				reqCopy.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			}
			ok, errs := v.ValidateHttpRequestSync(reqCopy)
			if opt.wantReqInvalid {
				if ok {
					t.Errorf("%s: expected malformed request to fail OpenAPI validation, but it passed", opKey)
				}
			} else if !ok {
				for _, e := range errs {
					t.Errorf("%s request failed OpenAPI validation: %s", opKey, e.Error())
				}
			}
		}

		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != opt.wantStatus {
			t.Fatalf("%s %s = %d, want %d (body: %s)", method, target, rec.Code, opt.wantStatus, rec.Body.String())
		}
		if opt.wantErrorCode != "" {
			var er errorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &er); err != nil {
				t.Fatalf("%s decode error %q: %v", opKey, rec.Body.String(), err)
			}
			if er.Error != opt.wantErrorCode {
				t.Fatalf("%s error = %q, want %q", opKey, er.Error, opt.wantErrorCode)
			}
		}
		resp := rec.Result()
		defer resp.Body.Close()
		if ok, errs := v.ValidateHttpResponse(req, resp); !ok {
			for _, e := range errs {
				t.Errorf("%s response failed OpenAPI validation: %s", opKey, e.Error())
			}
		}
		validateResponseHeaders(t, model, opKey, resp)
		coveredOps[opKey] = true
		return rec.Body.Bytes()
	}

	// GET /v1/openapi.yaml and GET /v1/keys
	call(http.MethodGet, "/v1/openapi.yaml", callOpt{wantStatus: http.StatusOK})
	call(http.MethodGet, "/v1/keys", callOpt{wantStatus: http.StatusOK})

	// Unauthenticated /v1/me, /v1/me/export, DELETE /v1/me
	call(http.MethodGet, "/v1/me", callOpt{skipReqCheck: true, wantStatus: http.StatusUnauthorized, wantErrorCode: "invalid_token"})
	call(http.MethodGet, "/v1/me/export", callOpt{skipReqCheck: true, wantStatus: http.StatusUnauthorized, wantErrorCode: "invalid_token"})
	call(http.MethodDelete, "/v1/me", callOpt{skipReqCheck: true, wantStatus: http.StatusUnauthorized, wantErrorCode: "invalid_token"})

	// POST /v1/guest (201, 400 unknown field, 403 guests_disabled, 413 request_too_large)
	guestBody := call(http.MethodPost, "/v1/guest", callOpt{body: `{}`, wantStatus: http.StatusCreated})
	var guestCreds credentialsResponse
	if err := json.Unmarshal(guestBody, &guestCreds); err != nil || !guestCreds.Created || guestCreds.Session == "" {
		t.Fatalf("guest response = %s", guestBody)
	}
	call(http.MethodPost, "/v1/guest", callOpt{body: `{"extra":1}`, wantReqInvalid: true, wantStatus: http.StatusBadRequest, wantErrorCode: "bad_request"})
	call(http.MethodPost, "/v1/guest", callOpt{
		body:          `{"pad":"` + strings.Repeat("a", maxRequestBytes) + `"}`,
		skipReqCheck:  true,
		wantStatus:    http.StatusRequestEntityTooLarge,
		wantErrorCode: "request_too_large",
	})
	noGuestSvc := newContractService(t, nil, func(c *Config) { c.DisableGuests = true })
	call(http.MethodPost, "/v1/guest", callOpt{handler: noGuestSvc.Handler(), body: `{}`, wantStatus: http.StatusForbidden, wantErrorCode: "guests_disabled"})

	// POST /v1/refresh (200 default audience, 200 accounts audience, 400 unknown_audience, 401 invalid_credentials)
	call(http.MethodPost, "/v1/refresh", callOpt{body: `{"session":"` + guestCreds.Session + `"}`, wantStatus: http.StatusOK})
	refreshedBody := call(http.MethodPost, "/v1/refresh", callOpt{body: `{"session":"` + guestCreds.Session + `","audience":"accounts"}`, wantStatus: http.StatusOK})
	var guestSelf credentialsResponse
	if err := json.Unmarshal(refreshedBody, &guestSelf); err != nil || guestSelf.Token == "" {
		t.Fatalf("refresh response = %s", refreshedBody)
	}
	call(http.MethodPost, "/v1/refresh", callOpt{body: `{"session":"` + guestCreds.Session + `","audience":"bogus"}`, wantStatus: http.StatusBadRequest, wantErrorCode: "unknown_audience"})
	call(http.MethodPost, "/v1/refresh", callOpt{body: `{"session":"missing.secret"}`, wantStatus: http.StatusUnauthorized, wantErrorCode: "invalid_credentials"})

	// GET /v1/me and GET /v1/me/export for guest
	call(http.MethodGet, "/v1/me", callOpt{token: guestSelf.Token, wantStatus: http.StatusOK})
	call(http.MethodGet, "/v1/me/export", callOpt{token: guestSelf.Token, wantStatus: http.StatusOK})

	// POST /v1/register (201, 400 invalid_email, 400 weak_password, 409 taken)
	regBody := call(http.MethodPost, "/v1/register", callOpt{body: `{"email":"registered@example.com","password":"registered password 1"}`, wantStatus: http.StatusCreated})
	var regCreds credentialsResponse
	if err := json.Unmarshal(regBody, &regCreds); err != nil || regCreds.Session == "" {
		t.Fatalf("register response = %s", regBody)
	}
	call(http.MethodPost, "/v1/register", callOpt{body: `{"email":"not-an-email","password":"registered password 1"}`, wantReqInvalid: true, wantStatus: http.StatusBadRequest, wantErrorCode: "invalid_email"})
	call(http.MethodPost, "/v1/register", callOpt{body: `{"email":"weak@example.com","password":"short"}`, wantStatus: http.StatusBadRequest, wantErrorCode: "weak_password"})
	call(http.MethodPost, "/v1/register", callOpt{body: `{"email":"registered@example.com","password":"registered password 1"}`, wantStatus: http.StatusConflict, wantErrorCode: "taken"})

	// POST /v1/signin/email (200, 401 invalid_credentials)
	call(http.MethodPost, "/v1/signin/email", callOpt{body: `{"email":"registered@example.com","password":"registered password 1"}`, wantStatus: http.StatusOK})
	call(http.MethodPost, "/v1/signin/email", callOpt{body: `{"email":"registered@example.com","password":"wrong password"}`, wantStatus: http.StatusUnauthorized, wantErrorCode: "invalid_credentials"})

	// POST /v1/signin/identity (201 created, 200 existing, 400 unknown_provider, 401 invalid_credentials)
	idCreateBody := call(http.MethodPost, "/v1/signin/identity", callOpt{body: `{"provider":"steam","credential":"ok:steam-1"}`, wantStatus: http.StatusCreated})
	var idCreds credentialsResponse
	if err := json.Unmarshal(idCreateBody, &idCreds); err != nil || !idCreds.Created {
		t.Fatalf("signin/identity create = %s", idCreateBody)
	}
	call(http.MethodPost, "/v1/signin/identity", callOpt{body: `{"provider":"steam","credential":"ok:steam-1"}`, wantStatus: http.StatusOK})
	call(http.MethodPost, "/v1/signin/identity", callOpt{body: `{"provider":"unknown","credential":"x"}`, wantStatus: http.StatusBadRequest, wantErrorCode: "unknown_provider"})
	call(http.MethodPost, "/v1/signin/identity", callOpt{body: `{"provider":"steam","credential":"bad"}`, wantStatus: http.StatusUnauthorized, wantErrorCode: "invalid_credentials"})

	// POST /v1/link/email (204, 409 already_linked, 409 taken)
	call(http.MethodPost, "/v1/link/email", callOpt{body: `{"email":"guest-linked@example.com","password":"guest password 1"}`, token: guestSelf.Token, wantStatus: http.StatusNoContent})
	call(http.MethodPost, "/v1/link/email", callOpt{body: `{"email":"guest-linked-2@example.com","password":"guest password 1"}`, token: guestSelf.Token, wantStatus: http.StatusConflict, wantErrorCode: "already_linked"})
	idSelfBody := call(http.MethodPost, "/v1/refresh", callOpt{body: `{"session":"` + idCreds.Session + `","audience":"accounts"}`, wantStatus: http.StatusOK})
	var idSelf credentialsResponse
	if err := json.Unmarshal(idSelfBody, &idSelf); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, "/v1/link/email", callOpt{body: `{"email":"registered@example.com","password":"guest password 1"}`, token: idSelf.Token, wantStatus: http.StatusConflict, wantErrorCode: "taken"})

	// POST /v1/link/identity (204, 400 unknown_provider, 401 invalid_token, 401 invalid_credentials, 409 already_linked)
	call(http.MethodPost, "/v1/link/identity", callOpt{body: `{"provider":"apple","credential":"ok:apple-1"}`, token: guestSelf.Token, wantStatus: http.StatusNoContent})
	call(http.MethodPost, "/v1/link/identity", callOpt{body: `{"provider":"unknown","credential":"x"}`, token: guestSelf.Token, wantStatus: http.StatusBadRequest, wantErrorCode: "unknown_provider"})
	call(http.MethodPost, "/v1/link/identity", callOpt{body: `{"provider":"apple","credential":"bad"}`, token: guestSelf.Token, wantStatus: http.StatusUnauthorized, wantErrorCode: "invalid_credentials"})
	call(http.MethodPost, "/v1/link/identity", callOpt{body: `{"provider":"apple","credential":"ok:apple-2"}`, token: "bad-token", wantStatus: http.StatusUnauthorized, wantErrorCode: "invalid_token"})
	call(http.MethodPost, "/v1/link/identity", callOpt{body: `{"provider":"apple","credential":"ok:apple-2"}`, token: guestSelf.Token, wantStatus: http.StatusConflict, wantErrorCode: "already_linked"})

	// GET /v1/me and GET /v1/me/export with email and linked identity
	call(http.MethodGet, "/v1/me", callOpt{token: guestSelf.Token, wantStatus: http.StatusOK})
	call(http.MethodGet, "/v1/me/export", callOpt{token: guestSelf.Token, wantStatus: http.StatusOK})

	// POST /v1/unlink/identity (204, 404 not_found, 409 last_credential)
	call(http.MethodPost, "/v1/unlink/identity", callOpt{body: `{"provider":"apple"}`, token: guestSelf.Token, wantStatus: http.StatusNoContent})
	call(http.MethodPost, "/v1/unlink/identity", callOpt{body: `{"provider":"unknown"}`, token: guestSelf.Token, wantStatus: http.StatusNotFound, wantErrorCode: "not_found"})
	call(http.MethodPost, "/v1/unlink/identity", callOpt{body: `{"provider":"steam"}`, token: idSelf.Token, wantStatus: http.StatusConflict, wantErrorCode: "last_credential"})

	// POST /v1/password (204, 400 weak_password, 401 invalid_credentials, 401 invalid_token)
	regSelfBody := call(http.MethodPost, "/v1/refresh", callOpt{body: `{"session":"` + regCreds.Session + `","audience":"accounts"}`, wantStatus: http.StatusOK})
	var regSelf credentialsResponse
	if err := json.Unmarshal(regSelfBody, &regSelf); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, "/v1/password", callOpt{body: `{"oldPassword":"registered password 1","newPassword":"short"}`, token: regSelf.Token, wantStatus: http.StatusBadRequest, wantErrorCode: "weak_password"})
	call(http.MethodPost, "/v1/password", callOpt{body: `{"oldPassword":"wrong password","newPassword":"registered password 2"}`, token: regSelf.Token, wantStatus: http.StatusUnauthorized, wantErrorCode: "invalid_credentials"})
	call(http.MethodPost, "/v1/password", callOpt{body: `{"oldPassword":"registered password 1","newPassword":"registered password 2"}`, token: "bad-token", wantStatus: http.StatusUnauthorized, wantErrorCode: "invalid_token"})
	call(http.MethodPost, "/v1/password", callOpt{body: `{"oldPassword":"registered password 1","newPassword":"registered password 2","session":"` + regCreds.Session + `"}`, token: regSelf.Token, wantStatus: http.StatusNoContent})

	// POST /v1/me/email/verify/request, POST /v1/me/email/verify, POST /v1/password/reset/request, POST /v1/password/reset
	call(http.MethodPost, "/v1/me/email/verify/request", callOpt{body: `{}`, token: regSelf.Token, wantStatus: http.StatusServiceUnavailable, wantErrorCode: "mail_disabled"})
	call(http.MethodPost, "/v1/password/reset/request", callOpt{body: `{"email":"registered@example.com"}`, wantStatus: http.StatusServiceUnavailable, wantErrorCode: "mail_disabled"})

	var lastCode string
	mailSvc := newContractServiceWithMailer(t, nil, MailerFunc(func(_ context.Context, _, _ string, data map[string]string) error {
		lastCode = data["code"]
		return nil
	}), func(c *Config) {
		c.RequireVerifiedEmail = true
		c.Mail = &MailConfig{RateLimit: 1, RateWindow: Duration(15 * time.Minute)}
	})
	mailH := mailSvc.Handler()
	mRegBody := call(http.MethodPost, "/v1/register", callOpt{handler: mailH, body: `{"email":"verify@example.com","password":"verify password 1"}`, wantStatus: http.StatusCreated})
	var mReg credentialsResponse
	if err := json.Unmarshal(mRegBody, &mReg); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, "/v1/signin/email", callOpt{handler: mailH, body: `{"email":"verify@example.com","password":"verify password 1"}`, wantStatus: http.StatusForbidden, wantErrorCode: "email_unverified"})
	mSelfBody := call(http.MethodPost, "/v1/refresh", callOpt{handler: mailH, body: `{"session":"` + mReg.Session + `","audience":"accounts"}`, wantStatus: http.StatusOK})
	var mSelf credentialsResponse
	if err := json.Unmarshal(mSelfBody, &mSelf); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, "/v1/me/email/verify/request", callOpt{handler: mailH, body: `{"locale":"en"}`, token: mSelf.Token, wantStatus: http.StatusNoContent})
	call(http.MethodPost, "/v1/me/email/verify/request", callOpt{handler: mailH, body: `{}`, token: mSelf.Token, wantStatus: http.StatusTooManyRequests, wantErrorCode: "rate_limited"})
	call(http.MethodPost, "/v1/me/email/verify", callOpt{handler: mailH, body: `{"code":"bad.code"}`, wantStatus: http.StatusBadRequest, wantErrorCode: "invalid_code"})
	call(http.MethodPost, "/v1/me/email/verify", callOpt{handler: mailH, body: `{"code":"` + lastCode + `"}`, wantStatus: http.StatusNoContent})
	call(http.MethodPost, "/v1/signin/email", callOpt{handler: mailH, body: `{"email":"verify@example.com","password":"verify password 1"}`, wantStatus: http.StatusOK})
	call(http.MethodPost, "/v1/password/reset/request", callOpt{handler: mailH, body: `{"email":"not-an-email"}`, wantReqInvalid: true, wantStatus: http.StatusBadRequest, wantErrorCode: "invalid_email"})
	call(http.MethodPost, "/v1/password/reset/request", callOpt{handler: mailH, body: `{"email":"verify@example.com","locale":"zh"}`, wantStatus: http.StatusNoContent})
	call(http.MethodPost, "/v1/password/reset/request", callOpt{handler: mailH, body: `{"email":"verify@example.com"}`, wantStatus: http.StatusTooManyRequests, wantErrorCode: "rate_limited"})
	call(http.MethodPost, "/v1/password/reset", callOpt{handler: mailH, body: `{"code":"` + lastCode + `","newPassword":"short"}`, wantStatus: http.StatusBadRequest, wantErrorCode: "weak_password"})
	call(http.MethodPost, "/v1/password/reset", callOpt{handler: mailH, body: `{"code":"bad.code","newPassword":"verify password 2"}`, wantStatus: http.StatusBadRequest, wantErrorCode: "invalid_code"})
	call(http.MethodPost, "/v1/password/reset", callOpt{handler: mailH, body: `{"code":"` + lastCode + `","newPassword":"verify password 2"}`, wantStatus: http.StatusNoContent})

	// POST /v1/me/realname (503 realname_disabled on default service), GET /v1/me/compliance, POST /v1/me/spend/check
	call(http.MethodPost, "/v1/me/realname", callOpt{body: `{"name":"张三","idNumber":"110105199001010010"}`, token: regSelf.Token, wantStatus: http.StatusServiceUnavailable, wantErrorCode: "realname_disabled"})
	call(http.MethodGet, "/v1/me/compliance", callOpt{token: regSelf.Token, wantStatus: http.StatusOK})
	call(http.MethodPost, "/v1/me/spend/check", callOpt{body: `{"amountFen":500}`, token: regSelf.Token, wantStatus: http.StatusForbidden, wantErrorCode: "payment_not_allowed"})

	// Configured anti-addiction service covering 200 realname, 400 invalid_realname, 200/403 spend/check, and 403 play_window_closed on /v1/refresh.
	compKey, err := authtoken.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// Monday 20:30 CST (outside minor play window).
	compNow := time.Date(2026, 11, 30, 20, 30, 0, 0, antiaddiction.BeijingLocation())
	compCfg := DefaultConfig("https://accounts.example.com", "my-game")
	compCfg.Password.Argon2id = Argon2Params{Time: 1, MemoryKiB: 1024, Threads: 1}
	compSvc, err := New(compCfg, Options{
		Store: NewMemoryStore(),
		Key:   compKey,
		Now:   func() time.Time { return compNow },
		RealNameVerifier: RealNameVerifierFunc(func(_ context.Context, _, _, _ string) (RealNameResult, error) {
			return RealNameResult{Status: RealNameVerified, PI: "pi-contract-minor"}, nil
		}),
		AntiAddiction: &AntiAddictionPolicy{
			EnforcePlayWindow:  true,
			GraceWarningWindow: 5 * time.Minute,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	compH := compSvc.Handler()
	compGuestBody := call(http.MethodPost, "/v1/guest", callOpt{handler: compH, body: `{}`, wantStatus: http.StatusCreated})
	var compGuest credentialsResponse
	if err := json.Unmarshal(compGuestBody, &compGuest); err != nil {
		t.Fatal(err)
	}
	// Unverified guest without GuestPolicy gets 403 realname_required on game-audience refresh.
	call(http.MethodPost, "/v1/refresh", callOpt{handler: compH, body: `{"session":"` + compGuest.Session + `"}`, wantStatus: http.StatusForbidden, wantErrorCode: "realname_required"})
	// ServiceAudience refresh still succeeds so the player can submit real-name verification.
	compSelfBody := call(http.MethodPost, "/v1/refresh", callOpt{handler: compH, body: `{"session":"` + compGuest.Session + `","audience":"accounts"}`, wantStatus: http.StatusOK})
	var compSelf credentialsResponse
	if err := json.Unmarshal(compSelfBody, &compSelf); err != nil {
		t.Fatal(err)
	}
	call(http.MethodPost, "/v1/me/realname", callOpt{handler: compH, body: `{"name":"张小明","idNumber":"110105201401010019"}`, token: compSelf.Token, wantStatus: http.StatusBadRequest, wantErrorCode: "invalid_realname"})
	// Valid 12-year-old ID (2014-01-01, ISO 7064 Mod 11-2 check digit 'X').
	call(http.MethodPost, "/v1/me/realname", callOpt{handler: compH, body: `{"name":"张小明","idNumber":"11010520140101001X"}`, token: compSelf.Token, wantStatus: http.StatusOK})
	call(http.MethodGet, "/v1/me", callOpt{handler: compH, token: compSelf.Token, wantStatus: http.StatusOK})
	call(http.MethodGet, "/v1/me/export", callOpt{handler: compH, token: compSelf.Token, wantStatus: http.StatusOK})
	call(http.MethodGet, "/v1/me/compliance", callOpt{handler: compH, token: compSelf.Token, wantStatus: http.StatusOK})
	call(http.MethodPost, "/v1/refresh", callOpt{handler: compH, body: `{"session":"` + compGuest.Session + `"}`, wantStatus: http.StatusForbidden, wantErrorCode: "play_window_closed"})
	call(http.MethodPost, "/v1/me/spend/check", callOpt{handler: compH, body: `{"amountFen":5000,"record":true}`, token: compSelf.Token, wantStatus: http.StatusOK})
	call(http.MethodPost, "/v1/me/spend/check", callOpt{handler: compH, body: `{"amountFen":5001}`, token: compSelf.Token, wantStatus: http.StatusForbidden, wantErrorCode: "spend_cap_exceeded"})
	call(http.MethodPost, "/v1/me/spend/check", callOpt{handler: compH, body: `{"amountFen":0}`, token: compSelf.Token, wantReqInvalid: true, wantStatus: http.StatusBadRequest, wantErrorCode: "invalid_spend_amount"})

	// Suspended account responses (403 suspended with until and reason)
	until := svc.now().Add(2 * time.Hour)
	if _, err := svc.Suspend(t.Context(), regCreds.Account, until, "cheating", "op:ada"); err != nil {
		t.Fatal(err)
	}
	susBody := call(http.MethodPost, "/v1/signin/email", callOpt{body: `{"email":"registered@example.com","password":"registered password 2"}`, wantStatus: http.StatusForbidden, wantErrorCode: "suspended"})
	var susErr suspendedResponse
	if err := json.Unmarshal(susBody, &susErr); err != nil || susErr.Until == "" || susErr.Reason != "cheating" {
		t.Fatalf("suspended response = %s", susBody)
	}
	call(http.MethodPost, "/v1/refresh", callOpt{body: `{"session":"` + regCreds.Session + `"}`, wantStatus: http.StatusForbidden, wantErrorCode: "suspended"})
	call(http.MethodDelete, "/v1/me", callOpt{token: regSelf.Token, wantStatus: http.StatusForbidden, wantErrorCode: "suspended"})

	// POST /v1/signout (204, 401 invalid_credentials)
	call(http.MethodPost, "/v1/signout", callOpt{body: `{"session":"` + regCreds.Session + `"}`, wantStatus: http.StatusNoContent})
	call(http.MethodPost, "/v1/signout", callOpt{body: `{"session":"` + regCreds.Session + `"}`, wantStatus: http.StatusUnauthorized, wantErrorCode: "invalid_credentials"})

	// DELETE /v1/me (204) and subsequent 404 on GET /v1/me
	call(http.MethodDelete, "/v1/me", callOpt{token: guestSelf.Token, wantStatus: http.StatusNoContent})
	call(http.MethodGet, "/v1/me", callOpt{token: guestSelf.Token, wantStatus: http.StatusNotFound, wantErrorCode: "not_found"})

	// Store failures (503 unavailable, 500 internal)
	unavailSvc := newContractService(t, failingAccountStore{err: context.Canceled}, nil)
	call(http.MethodPost, "/v1/guest", callOpt{handler: unavailSvc.Handler(), body: `{}`, wantStatus: http.StatusServiceUnavailable, wantErrorCode: "unavailable"})
	internalSvc := newContractService(t, failingAccountStore{err: errors.New("db down")}, nil)
	call(http.MethodPost, "/v1/guest", callOpt{handler: internalSvc.Handler(), body: `{}`, wantStatus: http.StatusInternalServerError, wantErrorCode: "internal"})

	for _, op := range specRoutes(model) {
		if !isAdminOp(op) && !coveredOps[op] {
			t.Errorf("openapi.yaml player operation %q was not exercised by TestOpenAPIPlayerContract", op)
		}
	}
}

type openAPIAudit struct{}

func (openAPIAudit) Log(audit.Record) {}

func TestOpenAPIOperatorContract(t *testing.T) {
	model, v := loadOpenAPI(t)

	newAdminFixture := func(store Store) (*Service, *admin.Server, *authtoken.Signer) {
		t.Helper()
		svc := newContractService(t, store, nil)
		passwordHash, err := admin.HashPassword("operator password 1", rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		operatorsYAML := "version: 1\noperators:\n  - id: ada\n    role: owner\n    password: " + passwordHash + "\n  - id: vic\n    role: viewer\n    password: " + passwordHash + "\n"
		operators, err := admin.ParseOperators([]byte(operatorsYAML))
		if err != nil {
			t.Fatal(err)
		}
		adminKey, err := authtoken.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
		signer, err := authtoken.NewSigner(adminKey, "https://accounts.example.com", "test-game", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		adminVerifier, err := authtoken.NewVerifierFor(signer.KeySet(), authtoken.AdminAudience)
		if err != nil {
			t.Fatal(err)
		}
		srv, err := admin.New(admin.Options{
			Service:        "accounts",
			Operators:      operators,
			Tokens:         adminVerifier,
			Audit:          openAPIAudit{},
			AllowedOrigins: []string{"https://console.example.com"},
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, route := range svc.AdminRoutes() {
			if err := srv.Handle(route); err != nil {
				t.Fatal(err)
			}
		}
		return svc, srv, signer
	}

	svc, srv, signer := newAdminFixture(nil)
	ownerToken, _, err := signer.IssueFor("op:ada", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	viewerToken, _, err := signer.IssueFor("op:vic", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}

	// Sign in via admin session to test CSRF 403 on operator routes.
	loginReq := httptest.NewRequest(http.MethodPost, "http://admin.internal/admin/v1/session", strings.NewReader(`{"operator":"ada","password":"operator password 1"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	srv.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("admin login = %d %s", loginRec.Code, loginRec.Body)
	}
	var sessionCookie *http.Cookie
	for _, c := range loginRec.Result().Cookies() {
		if c.Name == srv.CookieName() {
			sessionCookie = c
		}
	}
	if sessionCookie == nil || sessionCookie.Name != "nsgo_admin_accounts" {
		t.Fatalf("admin session cookie = %v, want nsgo_admin_accounts", sessionCookie)
	}

	// Seed an email account with a linked identity and an identity-only account.
	account, err := svc.Register(t.Context(), "operator-contract@example.com", "operator password 1")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.LinkIdentity(t.Context(), account.AccountID, "steam", "ok:op-steam"); err != nil {
		t.Fatal(err)
	}
	idOnly, err := svc.SignInIdentity(t.Context(), "apple", "ok:op-apple")
	if err != nil {
		t.Fatal(err)
	}

	coveredOps := map[string]bool{}
	type adminCallOpt struct {
		op             string
		token          string
		cookie         *http.Cookie
		body           string
		skipReqCheck   bool
		wantReqInvalid bool
		wantStatus     int
		wantErrorCode  string
		server         *admin.Server
	}
	check := func(method, target string, opt adminCallOpt) []byte {
		t.Helper()
		server := opt.server
		if server == nil {
			server = srv
		}
		var bodyBytes []byte
		var bodyReader io.Reader
		if opt.body != "" {
			bodyBytes = []byte(opt.body)
			bodyReader = bytes.NewReader(bodyBytes)
		}
		req := httptest.NewRequest(method, "http://admin.internal"+target, bodyReader)
		if opt.token != "" {
			req.Header.Set("Authorization", "Bearer "+opt.token)
		}
		if opt.cookie != nil {
			req.AddCookie(opt.cookie)
		}
		if opt.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if !opt.skipReqCheck {
			reqCopy := req.Clone(req.Context())
			if bodyBytes != nil {
				reqCopy.Body = io.NopCloser(bytes.NewReader(bodyBytes))
			}
			ok, errs := v.ValidateHttpRequestSync(reqCopy)
			if opt.wantReqInvalid {
				if ok {
					t.Errorf("%s: expected malformed request to fail OpenAPI validation, but it passed", opt.op)
				}
			} else if !ok {
				for _, e := range errs {
					t.Errorf("%s request failed OpenAPI validation: %s", opt.op, e.Error())
				}
			}
		}

		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, req)
		if rec.Code != opt.wantStatus {
			t.Fatalf("%s %s = %d, want %d (body: %s)", method, target, rec.Code, opt.wantStatus, rec.Body.String())
		}
		if opt.wantErrorCode != "" {
			var er errorResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &er); err != nil {
				t.Fatalf("%s decode error %q: %v", opt.op, rec.Body.String(), err)
			}
			if er.Error != opt.wantErrorCode {
				t.Fatalf("%s error = %q, want %q", opt.op, er.Error, opt.wantErrorCode)
			}
		}
		resp := rec.Result()
		defer resp.Body.Close()
		if ok, errs := v.ValidateHttpResponse(req, resp); !ok {
			for _, e := range errs {
				t.Errorf("%s response failed OpenAPI validation: %s", opt.op, e.Error())
			}
		}
		validateResponseHeaders(t, model, opt.op, resp)
		coveredOps[opt.op] = true
		return rec.Body.Bytes()
	}

	const (
		opSearch    = "GET /admin/v1/accounts"
		opGet       = "GET /admin/v1/accounts/{id}"
		opDelete    = "DELETE /admin/v1/accounts/{id}"
		opSuspend   = "POST /admin/v1/accounts/{id}/suspend"
		opUnsuspend = "DELETE /admin/v1/accounts/{id}/suspend"
		opUnlink    = "POST /admin/v1/accounts/{id}/unlink"
		opRevoke    = "POST /admin/v1/accounts/{id}/sessions/revoke"
		opExport    = "GET /admin/v1/accounts/{id}/export"
	)

	// POST /admin/v1/accounts/{id}/suspend (200 with until+reason, 200 indefinite, 400 invalid_suspension, 401, 403 forbidden, 403 csrf, 404)
	until := svc.now().Add(time.Hour).Format(time.RFC3339)
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/suspend", adminCallOpt{
		op: opSuspend, token: ownerToken, body: `{"until":"` + until + `","reason":"contract"}`, wantStatus: http.StatusOK,
	})
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/suspend", adminCallOpt{
		op: opSuspend, token: ownerToken, body: `{}`, wantStatus: http.StatusOK,
	})
	past := svc.now().Add(-time.Hour).Format(time.RFC3339)
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/suspend", adminCallOpt{
		op: opSuspend, token: ownerToken, body: `{"until":"` + past + `"}`, wantStatus: http.StatusBadRequest, wantErrorCode: "invalid_suspension",
	})
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/suspend", adminCallOpt{
		op: opSuspend, token: viewerToken, body: `{}`, wantStatus: http.StatusForbidden, wantErrorCode: "forbidden",
	})
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/suspend", adminCallOpt{
		op: opSuspend, cookie: sessionCookie, body: `{}`, skipReqCheck: true, wantStatus: http.StatusForbidden, wantErrorCode: "csrf",
	})
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/suspend", adminCallOpt{
		op: opSuspend, body: `{}`, skipReqCheck: true, wantStatus: http.StatusUnauthorized, wantErrorCode: "unauthorized",
	})
	check(http.MethodPost, "/admin/v1/accounts/missing/suspend", adminCallOpt{
		op: opSuspend, token: ownerToken, body: `{}`, wantStatus: http.StatusNotFound, wantErrorCode: "not_found",
	})

	// GET /admin/v1/accounts (non-empty page including suspended account, all query parameters, 400, 401)
	searchBody := check(http.MethodGet, "/admin/v1/accounts?q=operator-contract%40example.com", adminCallOpt{
		op: opSearch, token: viewerToken, wantStatus: http.StatusOK,
	})
	if !strings.Contains(string(searchBody), `"suspension"`) {
		t.Fatalf("search response did not include suspension: %s", searchBody)
	}
	check(http.MethodGet, "/admin/v1/accounts?email=operator-contract&provider=steam&subject=op-steam&from=2026-01-01T00:00:00Z&to=2027-01-01T00:00:00Z&limit=10", adminCallOpt{
		op: opSearch, token: viewerToken, wantStatus: http.StatusOK,
	})
	check(http.MethodGet, "/admin/v1/accounts?id="+account.AccountID+"&cursor=&limit=1", adminCallOpt{
		op: opSearch, token: viewerToken, wantStatus: http.StatusOK,
	})
	check(http.MethodGet, "/admin/v1/accounts?limit=0", adminCallOpt{
		op: opSearch, token: viewerToken, wantReqInvalid: true, wantStatus: http.StatusBadRequest, wantErrorCode: "bad_request",
	})
	check(http.MethodGet, "/admin/v1/accounts", adminCallOpt{
		op: opSearch, skipReqCheck: true, wantStatus: http.StatusUnauthorized, wantErrorCode: "unauthorized",
	})

	// GET /admin/v1/accounts/{id} (200 with suspension+identities+sessions, 401, 404)
	check(http.MethodGet, "/admin/v1/accounts/"+account.AccountID, adminCallOpt{
		op: opGet, token: viewerToken, wantStatus: http.StatusOK,
	})
	check(http.MethodGet, "/admin/v1/accounts/missing", adminCallOpt{
		op: opGet, token: viewerToken, wantStatus: http.StatusNotFound, wantErrorCode: "not_found",
	})
	check(http.MethodGet, "/admin/v1/accounts/"+account.AccountID, adminCallOpt{
		op: opGet, skipReqCheck: true, wantStatus: http.StatusUnauthorized, wantErrorCode: "unauthorized",
	})

	// DELETE /admin/v1/accounts/{id}/suspend (204, 403, 404)
	check(http.MethodDelete, "/admin/v1/accounts/"+account.AccountID+"/suspend", adminCallOpt{
		op: opUnsuspend, token: viewerToken, wantStatus: http.StatusForbidden, wantErrorCode: "forbidden",
	})
	check(http.MethodDelete, "/admin/v1/accounts/"+account.AccountID+"/suspend", adminCallOpt{
		op: opUnsuspend, token: ownerToken, wantStatus: http.StatusNoContent,
	})
	check(http.MethodDelete, "/admin/v1/accounts/missing/suspend", adminCallOpt{
		op: opUnsuspend, token: ownerToken, wantStatus: http.StatusNotFound, wantErrorCode: "not_found",
	})

	// POST /admin/v1/accounts/{id}/unlink (204 normal, 409 last_credential, 204 force, 404, 403)
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/unlink", adminCallOpt{
		op: opUnlink, token: ownerToken, body: `{"provider":"steam"}`, wantStatus: http.StatusNoContent,
	})
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/unlink", adminCallOpt{
		op: opUnlink, token: ownerToken, body: `{"provider":"unknown"}`, wantStatus: http.StatusNotFound, wantErrorCode: "not_found",
	})
	check(http.MethodPost, "/admin/v1/accounts/"+idOnly.AccountID+"/unlink", adminCallOpt{
		op: opUnlink, token: ownerToken, body: `{"provider":"apple"}`, wantStatus: http.StatusConflict, wantErrorCode: "last_credential",
	})
	check(http.MethodPost, "/admin/v1/accounts/"+idOnly.AccountID+"/unlink", adminCallOpt{
		op: opUnlink, token: ownerToken, body: `{"provider":"apple","force":true}`, wantStatus: http.StatusNoContent,
	})
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/unlink", adminCallOpt{
		op: opUnlink, token: viewerToken, body: `{"provider":"steam"}`, wantStatus: http.StatusForbidden, wantErrorCode: "forbidden",
	})

	// POST /admin/v1/accounts/{id}/sessions/revoke (200, 400 bad_request, 403, 404)
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/sessions/revoke", adminCallOpt{
		op: opRevoke, token: ownerToken, body: `{}`, wantStatus: http.StatusOK,
	})
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/sessions/revoke", adminCallOpt{
		op: opRevoke, token: ownerToken, body: `{"extra":1}`, wantReqInvalid: true, wantStatus: http.StatusBadRequest, wantErrorCode: "bad_request",
	})
	check(http.MethodPost, "/admin/v1/accounts/"+account.AccountID+"/sessions/revoke", adminCallOpt{
		op: opRevoke, token: viewerToken, body: `{}`, wantStatus: http.StatusForbidden, wantErrorCode: "forbidden",
	})
	check(http.MethodPost, "/admin/v1/accounts/missing/sessions/revoke", adminCallOpt{
		op: opRevoke, token: ownerToken, body: `{}`, wantStatus: http.StatusNotFound, wantErrorCode: "not_found",
	})

	// GET /admin/v1/accounts/{id}/export (200, 403, 404)
	check(http.MethodGet, "/admin/v1/accounts/"+account.AccountID+"/export", adminCallOpt{
		op: opExport, token: ownerToken, wantStatus: http.StatusOK,
	})
	check(http.MethodGet, "/admin/v1/accounts/"+account.AccountID+"/export", adminCallOpt{
		op: opExport, token: viewerToken, wantStatus: http.StatusForbidden, wantErrorCode: "forbidden",
	})
	check(http.MethodGet, "/admin/v1/accounts/missing/export", adminCallOpt{
		op: opExport, token: ownerToken, wantStatus: http.StatusNotFound, wantErrorCode: "not_found",
	})

	// DELETE /admin/v1/accounts/{id} (403, 204, 404)
	check(http.MethodDelete, "/admin/v1/accounts/"+account.AccountID, adminCallOpt{
		op: opDelete, token: viewerToken, wantStatus: http.StatusForbidden, wantErrorCode: "forbidden",
	})
	check(http.MethodDelete, "/admin/v1/accounts/"+account.AccountID, adminCallOpt{
		op: opDelete, token: ownerToken, wantStatus: http.StatusNoContent,
	})
	check(http.MethodDelete, "/admin/v1/accounts/"+account.AccountID, adminCallOpt{
		op: opDelete, token: ownerToken, wantStatus: http.StatusNotFound, wantErrorCode: "not_found",
	})

	// Store failures on operator route (503 unavailable, 500 internal)
	_, unavailSrv, unavailSigner := newAdminFixture(failingAccountStore{err: context.DeadlineExceeded})
	unavailTok, _, err := unavailSigner.IssueFor("op:ada", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	check(http.MethodGet, "/admin/v1/accounts", adminCallOpt{
		op: opSearch, server: unavailSrv, token: unavailTok, wantStatus: http.StatusServiceUnavailable, wantErrorCode: "unavailable",
	})
	_, internalSrv, internalSigner := newAdminFixture(failingAccountStore{err: errors.New("db down")})
	internalTok, _, err := internalSigner.IssueFor("op:ada", authtoken.AdminAudience)
	if err != nil {
		t.Fatal(err)
	}
	check(http.MethodGet, "/admin/v1/accounts", adminCallOpt{
		op: opSearch, server: internalSrv, token: internalTok, wantStatus: http.StatusInternalServerError, wantErrorCode: "internal",
	})

	for _, op := range specRoutes(model) {
		if isAdminOp(op) && !coveredOps[op] {
			t.Errorf("openapi.yaml operator route %q was not exercised by TestOpenAPIOperatorContract", op)
		}
	}
}

func TestOpenAPIDriftDetection(t *testing.T) {
	_, v := loadOpenAPI(t)

	// Extra undeclared JSON field in a response must be rejected.
	req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	rec.Header().Set("Cache-Control", "no-store")
	rec.WriteHeader(http.StatusOK)
	_, _ = rec.WriteString(`{"account":"a1","created":"2026-11-24T10:00:00Z","emailVerified":false,"guest":true,"identities":[],"extra":1}`)
	if ok, _ := v.ValidateHttpResponse(req, rec.Result()); ok {
		t.Error("expected response with undeclared field to fail validation")
	}

	// Undocumented error code must be rejected.
	rec = httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	rec.Header().Set("Cache-Control", "no-store")
	rec.WriteHeader(http.StatusNotFound)
	_, _ = rec.WriteString(`{"error":"brand_new_code"}`)
	if ok, _ := v.ValidateHttpResponse(req, rec.Result()); ok {
		t.Error("expected response with undocumented error code to fail validation")
	}

	// Undocumented response header must be rejected in strict mode.
	rec = httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/json")
	rec.Header().Set("Cache-Control", "no-store")
	rec.Header().Set("X-Undocumented", "1")
	rec.WriteHeader(http.StatusOK)
	_, _ = rec.WriteString(`{"account":"a1","created":"2026-11-24T10:00:00Z","emailVerified":false,"guest":true,"identities":[]}`)
	if ok, _ := v.ValidateHttpResponse(req, rec.Result()); ok {
		t.Error("expected response with undocumented header to fail validation")
	}
}
