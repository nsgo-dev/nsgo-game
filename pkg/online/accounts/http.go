package accounts

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
)

//go:embed openapi.yaml
var openapiSpec []byte

// maxRequestBytes bounds a request body.
const maxRequestBytes = 32 << 10

// Handler serves the service over HTTP. Requests and responses are JSON; every response carries Cache-Control: no-store.
//
//	POST /v1/guest                                         -> credentials
//	POST /v1/register          {"email", "password"}       -> credentials
//	POST /v1/signin/email      {"email", "password"}       -> credentials
//	POST /v1/signin/identity   {"provider", "credential"}  -> credentials
//	POST /v1/refresh           {"session", "audience"}     -> credentials
//	POST /v1/signout           {"session"}                 -> 204
//	POST /v1/link/email        {"email", "password"}       -> 204, with a bearer token for "accounts"
//	POST /v1/link/identity     {"provider", "credential"}  -> 204, with a bearer token for "accounts"
//	POST /v1/password                  {"oldPassword", "newPassword", "session"} -> 204, with a bearer token for "accounts"
//	POST /v1/password/reset/request    {"email", "locale"}                       -> 204
//	POST /v1/password/reset            {"code", "newPassword"}                   -> 204
//	POST /v1/unlink/identity           {"provider"}                              -> 204, with a bearer token for "accounts"
//	GET  /v1/me                                                                  -> profile, with a bearer token for "accounts"
//	POST /v1/me/email/verify/request   {"locale"}                                -> 204, with a bearer token for "accounts"
//	POST /v1/me/email/verify           {"code"}                                  -> 204
//	POST /v1/me/realname               {"name", "idNumber"}                      -> real-name status, with a bearer token for "accounts"
//	GET  /v1/me/compliance                                                       -> anti-addiction play status, with a bearer token for "accounts"
//	POST /v1/me/spend/check            {"amountFen", "record"}                   -> spend cap check, with a bearer token for "accounts"
//	GET  /v1/me/export                                                           -> the account's data export, with a bearer token for "accounts"
//	DELETE /v1/me                                                                -> 204, deletes the account, with a bearer token for "accounts"
//	GET  /v1/keys                                                                -> the key set as YAML
//	GET  /v1/openapi.yaml                                                        -> this service's OpenAPI 3.1 description as YAML
//
// Credentials are {"account", "session", "token", "expires", "created"}, expires in RFC 3339. The token of a sign-in is for the game's servers (Config.Audience); refresh's optional "audience" asks for one for another audience instead, ServiceAudience ("accounts") or one of Config.Audiences. A bearer token goes in "Authorization: Bearer <token>"; the endpoints that take one accept only a token for ServiceAudience, so the token a game server receives cannot read or change the account. Errors are {"error": code} with the status the code implies: invalid_credentials and invalid_token 401, guests_disabled, email_unverified and suspended 403 (suspended carries "until" in RFC 3339, absent when the suspension has no end, and "reason", absent for none), not_found 404, taken, already_linked and last_credential 409, request_too_large 413, rate_limited 429, bad_request, invalid_email, invalid_code, weak_password, unknown_provider and unknown_audience 400, unavailable 503 when the request was cancelled or timed out (for example waiting for a password hash slot under load), mail_disabled 503 when no Mailer is configured, and internal 500.
//
// A suspended account's token still reads it (GET /v1/me and /v1/me/export), but its changes (linking, unlinking, a password change and DELETE /v1/me) are refused with 403 suspended until the suspension ends or is lifted, so a suspended player cannot free their identities or email address to sign up again unsuspended; an operator can still delete the account.
//
// A password change signs out every other device: every session of the account except the request's "session" stops refreshing, and without "session" every session ends, the caller's too. The session must be the bearer token's account's (invalid_credentials otherwise). Tokens already issued stay valid until they expire.
//
// Browsers may call the handler from Config.AllowedOrigins: it answers their CORS preflight requests and allows Authorization and Content-Type.
//
// The handler does not limit request rates; put it behind a rate limiter, and behind TLS.
func (s *Service) Handler() http.Handler {
	mux, _ := s.newMux()
	return cors.Wrap(mux, cors.Policy{
		Origins: s.cfg.AllowedOrigins,
		Methods: []string{http.MethodGet, http.MethodPost, http.MethodDelete},
		Headers: []string{"Authorization", "Content-Type"},
	})
}

func (s *Service) newMux() (*http.ServeMux, []string) {
	mux := http.NewServeMux()
	var routes []string
	handle := func(pattern string, h http.HandlerFunc) {
		routes = append(routes, pattern)
		mux.HandleFunc(pattern, h)
	}
	handle("GET /v1/openapi.yaml", writeOpenAPI)
	handle("POST /v1/guest", func(w http.ResponseWriter, r *http.Request) {
		if !readBody(w, r, &struct{}{}) {
			return
		}
		s.writeCredentials(w, r, func(ctx context.Context) (Credentials, error) { return s.CreateGuest(ctx) })
	})
	handle("POST /v1/register", func(w http.ResponseWriter, r *http.Request) {
		var req emailRequest
		if !readBody(w, r, &req) {
			return
		}
		s.writeCredentials(w, r, func(ctx context.Context) (Credentials, error) { return s.Register(ctx, req.Email, req.Password) })
	})
	handle("POST /v1/signin/email", func(w http.ResponseWriter, r *http.Request) {
		var req emailRequest
		if !readBody(w, r, &req) {
			return
		}
		s.writeCredentials(w, r, func(ctx context.Context) (Credentials, error) { return s.SignInEmail(ctx, req.Email, req.Password) })
	})
	handle("POST /v1/signin/identity", func(w http.ResponseWriter, r *http.Request) {
		var req identityRequest
		if !readBody(w, r, &req) {
			return
		}
		s.writeCredentials(w, r, func(ctx context.Context) (Credentials, error) {
			return s.SignInIdentity(ctx, req.Provider, req.Credential)
		})
	})
	handle("POST /v1/refresh", func(w http.ResponseWriter, r *http.Request) {
		var req refreshRequest
		if !readBody(w, r, &req) {
			return
		}
		s.writeCredentials(w, r, func(ctx context.Context) (Credentials, error) {
			return s.RefreshFor(ctx, NewSecret(req.Session), req.Audience)
		})
	})
	handle("POST /v1/signout", func(w http.ResponseWriter, r *http.Request) {
		var req sessionRequest
		if !readBody(w, r, &req) {
			return
		}
		writeDone(w, s.SignOut(r.Context(), NewSecret(req.Session)))
	})
	handle("POST /v1/link/email", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.activeBearer(w, r)
		if !ok {
			return
		}
		var req emailRequest
		if !readBody(w, r, &req) {
			return
		}
		writeDone(w, s.LinkEmail(r.Context(), claims.Subject, req.Email, req.Password))
	})
	handle("POST /v1/link/identity", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.activeBearer(w, r)
		if !ok {
			return
		}
		var req identityRequest
		if !readBody(w, r, &req) {
			return
		}
		writeDone(w, s.LinkIdentity(r.Context(), claims.Subject, req.Provider, req.Credential))
	})
	handle("POST /v1/password", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.activeBearer(w, r)
		if !ok {
			return
		}
		var req passwordChangeRequest
		if !readBody(w, r, &req) {
			return
		}
		writeDone(w, s.ChangePassword(r.Context(), claims.Subject, NewSecret(req.Session), req.OldPassword, req.NewPassword))
	})
	handle("POST /v1/password/reset/request", func(w http.ResponseWriter, r *http.Request) {
		var req passwordResetRequest
		if !readBody(w, r, &req) {
			return
		}
		ctx := r.Context()
		if req.Locale != "" {
			ctx = WithMailLocale(ctx, req.Locale)
		}
		writeDone(w, s.RequestPasswordReset(ctx, req.Email))
	})
	handle("POST /v1/password/reset", func(w http.ResponseWriter, r *http.Request) {
		var req passwordResetCompleteRequest
		if !readBody(w, r, &req) {
			return
		}
		writeDone(w, s.ResetPassword(r.Context(), req.Code, req.NewPassword))
	})
	handle("POST /v1/unlink/identity", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.activeBearer(w, r)
		if !ok {
			return
		}
		var req providerRequest
		if !readBody(w, r, &req) {
			return
		}
		writeDone(w, s.UnlinkIdentity(r.Context(), claims.Subject, req.Provider))
	})
	handle("GET /v1/me", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.bearer(w, r)
		if !ok {
			return
		}
		p, err := s.Profile(r.Context(), claims.Subject)
		if err != nil {
			writeError(w, err)
			return
		}
		resp := profileResponse{Account: p.ID, Email: p.Email, EmailVerified: p.EmailVerified, Created: p.Created.Format(time.RFC3339Nano), Guest: p.Guest(), Identities: []identityResponse{}}
		if p.RealName != nil {
			resp.RealName = toRealNameResponse(*p.RealName)
		}
		for _, id := range p.Identities {
			resp.Identities = append(resp.Identities, identityResponse(id))
		}
		writeJSON(w, http.StatusOK, resp)
	})
	handle("POST /v1/me/realname", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.activeBearer(w, r)
		if !ok {
			return
		}
		var req realNameRequest
		if !readBody(w, r, &req) {
			return
		}
		rn, err := s.VerifyRealName(r.Context(), claims.Subject, req.Name, req.IDNumber)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, toRealNameResponse(rn))
	})
	handle("GET /v1/me/compliance", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.bearer(w, r)
		if !ok {
			return
		}
		st, err := s.PlayStatus(r.Context(), claims.Subject)
		if err != nil {
			writeError(w, err)
			return
		}
		resp := complianceResponse{
			Allowed:        st.Allowed,
			GraceWarning:   st.GraceWarning,
			RemainingSec:   int64(st.Remaining / time.Second),
			AgeBand:        st.AgeBand.String(),
			RealNameStatus: string(st.RealNameStatus),
			Reason:         st.Reason,
		}
		if !st.Until.IsZero() {
			resp.Until = st.Until.Format(time.RFC3339Nano)
		}
		writeJSON(w, http.StatusOK, resp)
	})
	handle("POST /v1/me/spend/check", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.activeBearer(w, r)
		if !ok {
			return
		}
		var req spendCheckRequest
		if !readBody(w, r, &req) {
			return
		}
		var (
			res SpendCheckResult
			err error
		)
		if req.Record {
			res, err = s.CheckAndRecordSpend(r.Context(), claims.Subject, req.AmountFen)
		} else {
			res, err = s.CheckSpend(r.Context(), claims.Subject, req.AmountFen)
		}
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, spendCheckResponse{
			Allowed:          res.Allowed,
			MonthKey:         res.MonthKey,
			MonthTotalFen:    res.MonthTotalFen,
			PerPaymentCapFen: res.PerPaymentCapFen,
			PerMonthCapFen:   res.PerMonthCapFen,
			AgeBand:          res.AgeBand.String(),
		})
	})
	handle("POST /v1/me/email/verify/request", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.activeBearer(w, r)
		if !ok {
			return
		}
		var req localeRequest
		if !readBody(w, r, &req) {
			return
		}
		ctx := r.Context()
		if req.Locale != "" {
			ctx = WithMailLocale(ctx, req.Locale)
		}
		writeDone(w, s.RequestEmailVerification(ctx, claims.Subject))
	})
	handle("POST /v1/me/email/verify", func(w http.ResponseWriter, r *http.Request) {
		var req codeRequest
		if !readBody(w, r, &req) {
			return
		}
		writeDone(w, s.VerifyEmail(r.Context(), req.Code))
	})
	handle("GET /v1/me/export", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.bearer(w, r)
		if !ok {
			return
		}
		out, err := s.DataExport(r.Context(), claims.Subject)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	handle("DELETE /v1/me", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := s.activeBearer(w, r)
		if !ok {
			return
		}
		writeDone(w, s.DeleteAccount(r.Context(), claims.Subject))
	})
	handle("GET /v1/keys", func(w http.ResponseWriter, r *http.Request) {
		data, err := s.KeySet().Marshal()
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/yaml")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})
	return mux, routes
}

func writeOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(openapiSpec)
}

type emailRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type identityRequest struct {
	Provider   string `json:"provider"`
	Credential string `json:"credential"`
}

type providerRequest struct {
	Provider string `json:"provider"`
}

type passwordChangeRequest struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
	Session     string `json:"session"`
}

type passwordResetRequest struct {
	Email  string `json:"email"`
	Locale string `json:"locale"`
}

type passwordResetCompleteRequest struct {
	Code        string `json:"code"`
	NewPassword string `json:"newPassword"`
}

type localeRequest struct {
	Locale string `json:"locale"`
}

type codeRequest struct {
	Code string `json:"code"`
}

type sessionRequest struct {
	Session string `json:"session"`
}

type refreshRequest struct {
	Session  string `json:"session"`
	Audience string `json:"audience"`
}

type credentialsResponse struct {
	Account string `json:"account"`
	Session string `json:"session"`
	Token   string `json:"token"`
	Expires string `json:"expires"`
	Created bool   `json:"created"`
}

type identityResponse struct {
	Provider string `json:"provider"`
	Subject  string `json:"subject"`
}

type profileResponse struct {
	Account       string             `json:"account"`
	Email         string             `json:"email,omitempty"`
	EmailVerified bool               `json:"emailVerified"`
	Created       string             `json:"created"`
	Guest         bool               `json:"guest"`
	Identities    []identityResponse `json:"identities"`
	RealName      *realNameResponse  `json:"realName,omitempty"`
}

type realNameRequest struct {
	Name     string `json:"name"`
	IDNumber string `json:"idNumber"`
}

type realNameResponse struct {
	Status     string `json:"status"`
	BirthYear  int    `json:"birthYear,omitempty"`
	BirthMonth int    `json:"birthMonth,omitempty"`
	VerifiedAt string `json:"verifiedAt,omitempty"`
}

func toRealNameResponse(rn RealName) *realNameResponse {
	resp := &realNameResponse{
		Status:     string(rn.Status),
		BirthYear:  rn.BirthYear,
		BirthMonth: rn.BirthMonth,
	}
	if !rn.VerifiedAt.IsZero() {
		resp.VerifiedAt = rn.VerifiedAt.Format(time.RFC3339Nano)
	}
	return resp
}

type complianceResponse struct {
	Allowed        bool   `json:"allowed"`
	Until          string `json:"until,omitempty"`
	GraceWarning   bool   `json:"graceWarning"`
	RemainingSec   int64  `json:"remainingSeconds"`
	AgeBand        string `json:"ageBand"`
	RealNameStatus string `json:"realNameStatus,omitempty"`
	Reason         string `json:"reason,omitempty"`
}

type spendCheckRequest struct {
	AmountFen int64 `json:"amountFen"`
	Record    bool  `json:"record,omitempty"`
}

type spendCheckResponse struct {
	Allowed          bool   `json:"allowed"`
	MonthKey         string `json:"monthKey"`
	MonthTotalFen    int64  `json:"monthTotalFen"`
	PerPaymentCapFen int64  `json:"perPaymentCapFen"`
	PerMonthCapFen   int64  `json:"perMonthCapFen"`
	AgeBand          string `json:"ageBand"`
}

type playWindowResponse struct {
	Error string `json:"error"`
	Until string `json:"until,omitempty"`
}

type errorResponse struct {
	Error string `json:"error"`
}

// suspendedResponse is the error a suspended account's sign-in or refresh gets.
type suspendedResponse struct {
	Error  string `json:"error"`
	Until  string `json:"until,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// readBody decodes a JSON request body into v, refusing unknown fields, trailing data and bodies over maxRequestBytes. An empty body decodes as {}. It writes the error response and returns false on failure.
func readBody(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{"request_too_large"})
		} else {
			writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
		}
		return false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		body = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
		return false
	}
	// A second value, or a stray closing brace or bracket, is trailing data; More alone misses the stray one.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
		return false
	}
	return true
}

// bearer verifies the request's bearer token, which must be for ServiceAudience, writing a 401 and returning false when it is missing or invalid.
func (s *Service) bearer(w http.ResponseWriter, r *http.Request) (authtoken.Claims, bool) {
	auth := r.Header.Get("Authorization")
	scheme, tok, ok := strings.Cut(auth, " ")
	if ok && strings.EqualFold(scheme, "Bearer") {
		if claims, err := s.authenticateSelf(strings.TrimSpace(tok)); err == nil {
			return claims, true
		}
	}
	w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
	writeJSON(w, http.StatusUnauthorized, errorResponse{"invalid_token"})
	return authtoken.Claims{}, false
}

// activeBearer is bearer for a request that changes the account: it also refuses, with 403 suspended, an account whose suspension is in force, so a token issued before the suspension cannot unlink the account's identities or delete it to sign up again unsuspended.
func (s *Service) activeBearer(w http.ResponseWriter, r *http.Request) (authtoken.Claims, bool) {
	claims, ok := s.bearer(w, r)
	if !ok {
		return claims, false
	}
	if err := s.refuseSuspended(r.Context(), claims.Subject); err != nil {
		writeError(w, err)
		return authtoken.Claims{}, false
	}
	return claims, true
}

func (s *Service) writeCredentials(w http.ResponseWriter, r *http.Request, f func(context.Context) (Credentials, error)) {
	c, err := f(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	status := http.StatusOK
	if c.Created {
		status = http.StatusCreated
	}
	writeJSON(w, status, credentialsResponse{
		Account: c.AccountID,
		Session: c.Session.Reveal(),
		Token:   c.Token.Reveal(),
		Expires: c.Expires.Format(time.RFC3339),
		Created: c.Created,
	})
}

func writeDone(w http.ResponseWriter, err error) {
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// errorMappings maps service errors to their HTTP status and wire error code.
var errorMappings = []struct {
	err    error
	status int
	code   string
}{
	{ErrInvalidCredentials, http.StatusUnauthorized, "invalid_credentials"},
	{ErrGuestsDisabled, http.StatusForbidden, "guests_disabled"},
	{ErrLastCredential, http.StatusConflict, "last_credential"},
	{ErrNotFound, http.StatusNotFound, "not_found"},
	{ErrTaken, http.StatusConflict, "taken"},
	{ErrAlreadyLinked, http.StatusConflict, "already_linked"},
	{ErrInvalidEmail, http.StatusBadRequest, "invalid_email"},
	{ErrInvalidCode, http.StatusBadRequest, "invalid_code"},
	{ErrWeakPassword, http.StatusBadRequest, "weak_password"},
	{ErrUnknownProvider, http.StatusBadRequest, "unknown_provider"},
	{ErrUnknownAudience, http.StatusBadRequest, "unknown_audience"},
	{errInvalidSuspension, http.StatusBadRequest, "invalid_suspension"},
	{ErrInvalidSearchLimit, http.StatusBadRequest, "bad_request"},
	{ErrSuspended, http.StatusForbidden, "suspended"},
	{ErrEmailUnverified, http.StatusForbidden, "email_unverified"},
	{ErrPlayWindowClosed, http.StatusForbidden, "play_window_closed"},
	{ErrGuestTrialExpired, http.StatusForbidden, "guest_trial_expired"},
	{ErrRealNameRequired, http.StatusForbidden, "realname_required"},
	{ErrSpendCapExceeded, http.StatusForbidden, "spend_cap_exceeded"},
	{ErrPaymentNotAllowed, http.StatusForbidden, "payment_not_allowed"},
	{ErrInvalidRealName, http.StatusBadRequest, "invalid_realname"},
	{ErrInvalidSpendAmount, http.StatusBadRequest, "invalid_spend_amount"},
	{ErrRateLimited, http.StatusTooManyRequests, "rate_limited"},
	{ErrMailDisabled, http.StatusServiceUnavailable, "mail_disabled"},
	{ErrRealNameDisabled, http.StatusServiceUnavailable, "realname_disabled"},
	{context.DeadlineExceeded, http.StatusServiceUnavailable, "unavailable"},
	{context.Canceled, http.StatusServiceUnavailable, "unavailable"},
}

// writeError writes the response for err. A cancelled or timed-out request becomes 503 unavailable, which the service does not log; any other error outside the service's contract becomes a bare 500, and the service has logged it.
func writeError(w http.ResponseWriter, err error) {
	if sus, ok := errors.AsType[*SuspendedError](err); ok {
		resp := suspendedResponse{Error: "suspended", Reason: sus.Reason}
		if !sus.Until.IsZero() {
			resp.Until = sus.Until.Format(time.RFC3339Nano)
		}
		writeJSON(w, http.StatusForbidden, resp)
		return
	}
	if pw, ok := errors.AsType[*PlayWindowError](err); ok {
		resp := playWindowResponse{Error: "play_window_closed"}
		if !pw.Until.IsZero() {
			resp.Until = pw.Until.Format(time.RFC3339Nano)
		}
		writeJSON(w, http.StatusForbidden, resp)
		return
	}
	for _, c := range errorMappings {
		if errors.Is(err, c.err) {
			writeJSON(w, c.status, errorResponse{c.code})
			return
		}
	}
	writeJSON(w, http.StatusInternalServerError, errorResponse{"internal"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
