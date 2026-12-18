package economy

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
)

//go:embed openapi.yaml
var openapiSpec []byte

const (
	// maxJSONBody bounds JSON request bodies on player and server routes.
	maxJSONBody = 64 << 10
	// timeFormat is the RFC 3339 millisecond UTC timestamp format written in HTTP responses.
	timeFormat = "2006-01-02T15:04:05.000Z07:00"
)

// Handler serves the economy service over HTTP.
//
// Authentication is split strictly by audience:
//   - Player routes require "Authorization: Bearer <token>" verified by Options.Tokens (Config.TokenAudience, "economy" by default). A player token may only read the player's own wallet and history, execute catalog-defined exchanges and verify in-app purchases; it can never call server grant/spend/exchange routes.
//   - Server routes require "Authorization: Bearer <token>" verified by Options.ServerTokens or Config.ServerKeys (Config.ServerTokenAudience, "economy-server" by default).
//   - GET /v1/openapi.yaml is unauthenticated and serves the embedded OpenAPI 3.1 contract.
//   - POST /v1/webhooks/appstore verifies Apple App Store Server Notifications V2 JWS payloads with Options.AppStore.
//
// Routes:
//
//	GET  /v1/openapi.yaml                          -> OpenAPI 3.1 YAML (unauthenticated)
//	GET  /v1/wallet                                -> player token: {"account", "balances", "inventory", "sequence"}
//	GET  /v1/history                               -> player token: {"entries": [...], "nextCursor"}
//	POST /v1/exchanges/{id}                        -> player token: {"key"} -> LedgerEntry
//	POST /v1/purchases/verify                      -> player token: {"signedTransaction"} -> PurchaseResult
//	GET  /v1/server/accounts/{id}/wallet           -> server token: {"account", "balances", "inventory", "sequence"}
//	POST /v1/server/accounts/{id}/grant            -> server token: {"currency","amount",...,"key","reason"} -> LedgerEntry
//	POST /v1/server/accounts/{id}/spend            -> server token: {"currency","amount",...,"key","reason"} -> LedgerEntry
//	POST /v1/server/accounts/{id}/exchange         -> server token: {"from","to","amount","receive","key","reason"} -> LedgerEntry
//	POST /v1/webhooks/appstore                     -> Apple JWS webhook (storeverify.AppStore.NotificationHandler)
//
// Every response carries Cache-Control: no-store. Browsers may call player routes from Config.AllowedOrigins.
// The handler does not limit request rates; put it behind TLS and a rate limiter.
func (s *Service) Handler() http.Handler {
	mux, _ := s.newMux()
	return cors.Wrap(mux, cors.Policy{
		Origins: s.cfg.AllowedOrigins,
		Methods: []string{http.MethodGet, http.MethodPost},
		Headers: []string{"Authorization", "Content-Type"},
	})
}

// AppStoreNotificationHandler returns an http.Handler for Apple App Store Server Notifications V2 webhooks wired to HandleAppStoreNotification.
// When Options.AppStore is nil, the returned handler responds 503 store_not_configured.
func (s *Service) AppStoreNotificationHandler() http.Handler {
	if s.appStore == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "store_not_configured"})
		})
	}
	inner := s.appStore.NotificationHandler(s.HandleAppStoreNotification)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		inner.ServeHTTP(w, r)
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

	// Player routes.
	handle("GET /v1/wallet", s.playerAuthed(func(w http.ResponseWriter, r *http.Request, account string) {
		st, err := s.State(r.Context(), account)
		if err != nil {
			writeError(w, err, true)
			return
		}
		writeJSON(w, http.StatusOK, walletResponseFrom(st))
	}))

	handle("GET /v1/history", s.playerAuthed(func(w http.ResponseWriter, r *http.Request, account string) {
		limit, before, ok := parseHistoryQuery(r)
		if !ok {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		page, err := s.History(r.Context(), account, limit, before)
		if err != nil {
			writeError(w, err, true)
			return
		}
		writeJSON(w, http.StatusOK, ledgerPageResponseFrom(page))
	}))

	handle("POST /v1/exchanges/{id}", s.playerAuthed(func(w http.ResponseWriter, r *http.Request, account string) {
		var req catalogExchangeRequest
		if !decodeStrictJSON(w, r, &req) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		entry, err := s.CatalogExchange(r.Context(), account, r.PathValue("id"), req.Key)
		if err != nil {
			writeError(w, err, true)
			return
		}
		writeJSON(w, http.StatusOK, ledgerEntryResponseFrom(entry))
	}))

	handle("POST /v1/purchases/verify", s.playerAuthed(func(w http.ResponseWriter, r *http.Request, account string) {
		var req verifyPurchaseRequest
		if !decodeStrictJSON(w, r, &req) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		res, err := s.VerifyAndCreditPurchase(r.Context(), account, req.SignedTransaction)
		if err != nil {
			writeError(w, err, true)
			return
		}
		writeJSON(w, http.StatusOK, purchaseResponseFrom(res))
	}))

	// Server routes (separate audience and signing keys; player tokens are always refused).
	handle("GET /v1/server/accounts/{id}/wallet", s.serverAuthed(func(w http.ResponseWriter, r *http.Request, _ authtoken.Claims) {
		st, err := s.State(r.Context(), r.PathValue("id"))
		if err != nil {
			writeError(w, err, false)
			return
		}
		writeJSON(w, http.StatusOK, walletResponseFrom(st))
	}))

	handle("POST /v1/server/accounts/{id}/grant", s.serverAuthed(func(w http.ResponseWriter, r *http.Request, claims authtoken.Claims) {
		var req serverMutationRequest
		if !decodeStrictJSON(w, r, &req) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		currencies, items, ok := req.collectAmounts()
		if !ok {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		entry, err := s.grantWithActor(r.Context(), r.PathValue("id"), currencies, items, req.Key, req.Reason, EntryGrant, serverActor(claims))
		if err != nil {
			writeError(w, err, false)
			return
		}
		writeJSON(w, http.StatusOK, ledgerEntryResponseFrom(entry))
	}))

	handle("POST /v1/server/accounts/{id}/spend", s.serverAuthed(func(w http.ResponseWriter, r *http.Request, claims authtoken.Claims) {
		var req serverMutationRequest
		if !decodeStrictJSON(w, r, &req) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		currencies, items, ok := req.collectAmounts()
		if !ok {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		entry, err := s.spendWithActor(r.Context(), r.PathValue("id"), currencies, items, req.Key, req.Reason, EntrySpend, serverActor(claims))
		if err != nil {
			writeError(w, err, false)
			return
		}
		writeJSON(w, http.StatusOK, ledgerEntryResponseFrom(entry))
	}))

	handle("POST /v1/server/accounts/{id}/exchange", s.serverAuthed(func(w http.ResponseWriter, r *http.Request, claims authtoken.Claims) {
		var req serverExchangeRequest
		if !decodeStrictJSON(w, r, &req) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		entry, err := s.exchangeWithActor(r.Context(), r.PathValue("id"), req.From, req.To, req.Amount, req.Receive, req.Key, req.Reason, serverActor(claims))
		if err != nil {
			writeError(w, err, false)
			return
		}
		writeJSON(w, http.StatusOK, ledgerEntryResponseFrom(entry))
	}))

	webhook := s.AppStoreNotificationHandler()
	handle("POST /v1/webhooks/appstore", webhook.ServeHTTP)

	return mux, routes
}

func serverActor(claims authtoken.Claims) string {
	if claims.Subject != "" {
		return "server:" + claims.Subject
	}
	return "server"
}

func (s *Service) playerAuthed(fn func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.tokens == nil {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
			return
		}
		tok, ok := bearerToken(r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
			return
		}
		claims, err := s.tokens.Verify(tok)
		if err != nil || validateAccount(claims.Subject) != nil {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
			return
		}
		fn(w, r, claims.Subject)
	}
}

func (s *Service) serverAuthed(fn func(http.ResponseWriter, *http.Request, authtoken.Claims)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.serverTokens == nil {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
			return
		}
		tok, ok := bearerToken(r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
			return
		}
		claims, err := s.serverTokens.Verify(tok)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
			return
		}
		fn(w, r, claims)
	}
}

func bearerToken(r *http.Request) (string, bool) {
	h := r.Header.Get("Authorization")
	if len(h) <= len("Bearer ") || !strings.EqualFold(h[:len("Bearer ")], "Bearer ") {
		return "", false
	}
	tok := strings.TrimSpace(h[len("Bearer "):])
	return tok, tok != ""
}

func parseHistoryQuery(r *http.Request) (limit int, before int64, ok bool) {
	q := r.URL.Query()
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > MaxHistoryLimit {
			return 0, 0, false
		}
		limit = n
	}
	if s := q.Get("before"); s != "" {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil || n < 1 {
			return 0, 0, false
		}
		before = n
	}
	return limit, before, true
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Body == nil {
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJSONBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return false
	}
	var extra any
	return errors.Is(dec.Decode(&extra), io.EOF)
}

func writeOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(openapiSpec)
}

type errorResponse struct {
	Error string `json:"error"`
}

type walletResponse struct {
	Account   string           `json:"account"`
	Balances  map[string]int64 `json:"balances"`
	Inventory map[string]int64 `json:"inventory"`
	Sequence  int64            `json:"sequence"`
}

func walletResponseFrom(st AccountState) walletResponse {
	bals := st.Balances
	if bals == nil {
		bals = map[string]int64{}
	}
	inv := st.Inventory
	if inv == nil {
		inv = map[string]int64{}
	}
	return walletResponse{
		Account:   st.Account,
		Balances:  bals,
		Inventory: inv,
		Sequence:  st.Sequence,
	}
}

type ledgerEntryResponse struct {
	Seq        int64          `json:"seq"`
	Kind       EntryKind      `json:"kind"`
	Key        string         `json:"key"`
	CatalogID  string         `json:"catalogId,omitempty"`
	ProductID  string         `json:"productId,omitempty"`
	Reason     string         `json:"reason,omitempty"`
	Actor      string         `json:"actor,omitempty"`
	Currencies []BalanceDelta `json:"currencies,omitempty"`
	Items      []ItemDelta    `json:"items,omitempty"`
	Created    string         `json:"created"`
}

func ledgerEntryResponseFrom(e LedgerEntry) ledgerEntryResponse {
	return ledgerEntryResponse{
		Seq:        e.Seq,
		Kind:       e.Kind,
		Key:        e.Key,
		CatalogID:  e.CatalogID,
		ProductID:  e.ProductID,
		Reason:     e.Reason,
		Actor:      e.Actor,
		Currencies: e.Currencies,
		Items:      e.Items,
		Created:    e.Created.UTC().Format(timeFormat),
	}
}

type ledgerPageResponse struct {
	Entries    []ledgerEntryResponse `json:"entries"`
	NextCursor int64                 `json:"nextCursor,omitempty"`
}

func ledgerPageResponseFrom(p LedgerPage) ledgerPageResponse {
	entries := make([]ledgerEntryResponse, 0, len(p.Entries))
	for _, e := range p.Entries {
		entries = append(entries, ledgerEntryResponseFrom(e))
	}
	return ledgerPageResponse{
		Entries:    entries,
		NextCursor: p.NextCursor,
	}
}

type purchaseResponse struct {
	TransactionID string               `json:"transactionId"`
	ProductID     string               `json:"productId,omitempty"`
	Account       string               `json:"account,omitempty"`
	Status        PurchaseStatus       `json:"status"`
	Quantity      int                  `json:"quantity,omitempty"`
	Currencies    []BalanceDelta       `json:"currencies,omitempty"`
	Items         []ItemDelta          `json:"items,omitempty"`
	Entry         *ledgerEntryResponse `json:"entry,omitempty"`
}

func purchaseResponseFrom(r PurchaseResult) purchaseResponse {
	var entry *ledgerEntryResponse
	if r.Entry != nil {
		er := ledgerEntryResponseFrom(*r.Entry)
		entry = &er
	}
	return purchaseResponse{
		TransactionID: r.TransactionID,
		ProductID:     r.ProductID,
		Account:       r.Account,
		Status:        r.Status,
		Quantity:      r.Quantity,
		Currencies:    r.Currencies,
		Items:         r.Items,
		Entry:         entry,
	}
}

type catalogExchangeRequest struct {
	Key string `json:"key"`
}

type verifyPurchaseRequest struct {
	SignedTransaction string `json:"signedTransaction"`
}

type serverMutationRequest struct {
	Currency   string   `json:"currency,omitempty"`
	Item       string   `json:"item,omitempty"`
	Amount     int64    `json:"amount,omitempty"`
	Currencies []Amount `json:"currencies,omitempty"`
	Items      []Amount `json:"items,omitempty"`
	Key        string   `json:"key"`
	Reason     string   `json:"reason,omitempty"`
}

func (r serverMutationRequest) collectAmounts() ([]Amount, []Amount, bool) {
	hasSingle := r.Currency != "" || r.Item != "" || r.Amount != 0
	hasBundle := len(r.Currencies) > 0 || len(r.Items) > 0
	if hasSingle && hasBundle {
		return nil, nil, false
	}
	if hasBundle {
		return r.Currencies, r.Items, true
	}
	if r.Currency != "" && r.Item != "" {
		return nil, nil, false
	}
	if r.Currency != "" {
		return []Amount{{ID: r.Currency, Amount: r.Amount}}, nil, true
	}
	if r.Item != "" {
		return nil, []Amount{{ID: r.Item, Amount: r.Amount}}, true
	}
	return nil, nil, false
}

type serverExchangeRequest struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Amount  int64  `json:"amount"`
	Receive int64  `json:"receive"`
	Key     string `json:"key"`
	Reason  string `json:"reason,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, err error, fromToken bool) {
	switch {
	case errors.Is(err, ErrInvalidAccount):
		if fromToken {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
		} else {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		}
	case errors.Is(err, ErrInvalidAmount), errors.Is(err, ErrInvalidReason), errors.Is(err, ErrInvalidQuery):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
	case errors.Is(err, ErrInvalidPurchase):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_purchase"})
	case errors.Is(err, ErrUnknownCurrency):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "unknown_currency"})
	case errors.Is(err, ErrUnknownItem):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "unknown_item"})
	case errors.Is(err, ErrUnknownExchange):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "unknown_exchange"})
	case errors.Is(err, ErrUnknownProduct):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "unknown_product"})
	case errors.Is(err, ErrInsufficient):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "insufficient_balance"})
	case errors.Is(err, ErrCapExceeded):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "cap_exceeded"})
	case errors.Is(err, ErrDuplicateKey):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "duplicate_key"})
	case errors.Is(err, ErrPurchaseClaimed):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "purchase_already_claimed"})
	case errors.Is(err, ErrPurchaseRevoked):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "purchase_revoked"})
	case errors.Is(err, ErrStoreNotConfigured):
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "store_not_configured"})
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "unavailable"})
	default:
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal"})
	}
}
