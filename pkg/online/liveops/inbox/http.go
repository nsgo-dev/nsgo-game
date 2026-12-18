package inbox

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
)

const (
	maxJSONBody = 64 << 10
	timeFormat  = "2006-01-02T15:04:05.000Z07:00"
)

// Handler serves the news, player inbox, and code redemption HTTP API with CORS configured from Options.AllowedOrigins.
//
// Routes:
//
//	GET  /v1/news                          -> public: {"posts": [...]} with strong ETag & 304 If-None-Match
//	GET  /v1/inbox                         -> player token: {"messages": [...]}
//	POST /v1/inbox/{id}/read               -> player token: Message
//	POST /v1/inbox/{id}/claim              -> player token: ClaimResult
//	POST /v1/codes/redeem                  -> player token: {"code"} -> RedeemResult (rate-limited per account & per IP)
//	POST /v1/server/inbox/messages         -> server token: send a direct inbox message
//	POST /v1/server/inbox/broadcasts       -> server token: send a broadcast message
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	s.RegisterRoutes(mux)
	return cors.Wrap(mux, cors.Policy{
		Origins: s.allowedOrigins,
		Methods: []string{http.MethodGet, http.MethodPost},
		Headers: []string{"Authorization", "Content-Type", "If-None-Match"},
	})
}

// RegisterRoutes registers the liveops news, inbox, and code routes on mux so a daemon such as economyd
// can serve them alongside economy.Service on a single listener.
func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/news", s.handleNews)

	mux.HandleFunc("GET /v1/inbox", s.playerAuthed(func(w http.ResponseWriter, r *http.Request, account string) {
		msgs, err := s.ListInbox(r.Context(), account)
		if err != nil {
			writeHTTPError(w, err, true)
			return
		}
		resp := inboxListResponse{Messages: make([]messageResponse, 0, len(msgs))}
		for _, m := range msgs {
			resp.Messages = append(resp.Messages, messageResponseFrom(m))
		}
		writeJSON(w, http.StatusOK, resp)
	}))

	mux.HandleFunc("POST /v1/inbox/{id}/read", s.playerAuthed(func(w http.ResponseWriter, r *http.Request, account string) {
		msg, err := s.MarkRead(r.Context(), account, r.PathValue("id"))
		if err != nil {
			writeHTTPError(w, err, true)
			return
		}
		writeJSON(w, http.StatusOK, messageResponseFrom(msg))
	}))

	mux.HandleFunc("POST /v1/inbox/{id}/claim", s.playerAuthed(func(w http.ResponseWriter, r *http.Request, account string) {
		res, err := s.Claim(r.Context(), account, r.PathValue("id"))
		if err != nil {
			writeHTTPError(w, err, true)
			return
		}
		writeJSON(w, http.StatusOK, claimResponseFrom(res))
	}))

	mux.HandleFunc("POST /v1/codes/redeem", s.playerAuthed(func(w http.ResponseWriter, r *http.Request, account string) {
		var req redeemRequest
		if !decodeStrictJSON(w, r, &req) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		ip := clientIPFromRequest(r, s.trustedProxies)
		res, err := s.Redeem(r.Context(), account, req.Code, ip)
		if err != nil {
			writeHTTPError(w, err, true)
			return
		}
		writeJSON(w, http.StatusOK, redeemResponseFrom(res))
	}))

	mux.HandleFunc("POST /v1/server/inbox/messages", s.serverAuthed(func(w http.ResponseWriter, r *http.Request, claims authtoken.Claims) {
		var req sendMessageHTTPRequest
		if !decodeStrictJSON(w, r, &req) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		exp, ok := parseOptionalTime(req.Expires)
		if !ok {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		msg, err := s.SendMessage(r.Context(), SendMessageRequest{
			ID:         req.ID,
			Account:    req.Account,
			TitleKey:   req.TitleKey,
			BodyKey:    req.BodyKey,
			Title:      req.Title,
			Body:       req.Body,
			Attachment: req.Attachment,
			Expires:    exp,
			Actor:      serverActor(claims),
			Reason:     req.Reason,
		})
		if err != nil {
			writeHTTPError(w, err, false)
			return
		}
		writeJSON(w, http.StatusOK, messageResponseFrom(msg))
	}))

	mux.HandleFunc("POST /v1/server/inbox/broadcasts", s.serverAuthed(func(w http.ResponseWriter, r *http.Request, claims authtoken.Claims) {
		var req broadcastHTTPRequest
		if !decodeStrictJSON(w, r, &req) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		exp, ok := parseOptionalTime(req.Expires)
		if !ok {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
			return
		}
		msg, err := s.Broadcast(r.Context(), BroadcastRequest{
			ID:         req.ID,
			Segment:    req.Segment,
			TitleKey:   req.TitleKey,
			BodyKey:    req.BodyKey,
			Title:      req.Title,
			Body:       req.Body,
			Attachment: req.Attachment,
			Expires:    exp,
			Actor:      serverActor(claims),
			Reason:     req.Reason,
		})
		if err != nil {
			writeHTTPError(w, err, false)
			return
		}
		writeJSON(w, http.StatusOK, messageResponseFrom(msg))
	}))
}

func (s *Service) handleNews(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	items := s.News(NewsQuery{
		Platform:   q.Get("platform"),
		AppVersion: q.Get("appVersion"),
		Locale:     q.Get("locale"),
	})
	payload := newsFeedResponse{Posts: make([]newsFeedItemResponse, 0, len(items))}
	for _, it := range items {
		payload.Posts = append(payload.Posts, newsFeedItemResponseFrom(it))
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal"})
		return
	}
	raw = append(raw, '\n')
	sum := sha256.Sum256(raw)
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`

	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	cleanTarget := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for part := range strings.SplitSeq(header, ",") {
		p := strings.TrimSpace(part)
		if p == "*" {
			return true
		}
		if strings.TrimPrefix(p, "W/") == cleanTarget {
			return true
		}
	}
	return false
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

func serverActor(claims authtoken.Claims) string {
	if claims.Subject != "" {
		return "server:" + claims.Subject
	}
	return "server"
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

func parseOptionalTime(raw string) (*time.Time, bool) {
	if raw == "" {
		return nil, true
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return nil, false
	}
	u := t.UTC()
	return &u, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeHTTPError(w http.ResponseWriter, err error, fromToken bool) {
	var rlErr *RateLimitError
	if errors.As(err, &rlErr) {
		w.Header().Set("Retry-After", retryAfterHeader(rlErr.RetryAfter))
		writeJSON(w, http.StatusTooManyRequests, errorResponse{Error: "rate_limited"})
		return
	}
	switch {
	case errors.Is(err, ErrInvalidAccount):
		if fromToken {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
		} else {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		}
	case errors.Is(err, ErrInvalidMessage), errors.Is(err, ErrNoAttachment):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
	case errors.Is(err, ErrMessageNotFound):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "message_not_found"})
	case errors.Is(err, ErrMessageExists):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "message_exists"})
	case errors.Is(err, ErrMessageExpired):
		writeJSON(w, http.StatusGone, errorResponse{Error: "message_expired"})
	case errors.Is(err, ErrUnknownCampaign):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "unknown_campaign"})
	case errors.Is(err, ErrCodeUnknown):
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "code_unknown"})
	case errors.Is(err, ErrCodeUsed):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "code_used"})
	case errors.Is(err, ErrCodeExpired):
		writeJSON(w, http.StatusGone, errorResponse{Error: "code_expired"})
	case errors.Is(err, ErrCodeDisabled):
		writeJSON(w, http.StatusGone, errorResponse{Error: "code_disabled"})
	case errors.Is(err, ErrCodeLimit):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "code_limit"})
	case errors.Is(err, ErrCodeRateLimited):
		w.Header().Set("Retry-After", "1")
		writeJSON(w, http.StatusTooManyRequests, errorResponse{Error: "rate_limited"})
	case errors.Is(err, economy.ErrCapExceeded):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "cap_exceeded"})
	case errors.Is(err, economy.ErrDuplicateKey):
		writeJSON(w, http.StatusConflict, errorResponse{Error: "duplicate_key"})
	case errors.Is(err, economy.ErrUnknownCurrency), errors.Is(err, economy.ErrUnknownItem):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrUnavailable), errors.Is(err, economy.ErrUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "unavailable"})
	default:
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal"})
	}
}

type errorResponse struct {
	Error string `json:"error"`
}

type newsFeedResponse struct {
	Posts []newsFeedItemResponse `json:"posts"`
}

type newsFeedItemResponse struct {
	ID       string            `json:"id"`
	TitleKey string            `json:"titleKey,omitempty"`
	BodyKey  string            `json:"bodyKey,omitempty"`
	Title    map[string]string `json:"title,omitempty"`
	Body     map[string]string `json:"body,omitempty"`
	Image    string            `json:"image,omitempty"`
	EventID  string            `json:"eventId,omitempty"`
	Start    string            `json:"start,omitempty"`
	End      string            `json:"end,omitempty"`
}

func newsFeedItemResponseFrom(it NewsFeedItem) newsFeedItemResponse {
	r := newsFeedItemResponse{
		ID:       it.ID,
		TitleKey: it.TitleKey,
		BodyKey:  it.BodyKey,
		Title:    it.Title,
		Body:     it.Body,
		Image:    it.Image,
		EventID:  it.EventID,
	}
	if it.Start != nil {
		r.Start = it.Start.UTC().Format(timeFormat)
	}
	if it.End != nil {
		r.End = it.End.UTC().Format(timeFormat)
	}
	return r
}

type inboxListResponse struct {
	Messages []messageResponse `json:"messages"`
}

type messageResponse struct {
	ID         string      `json:"id"`
	Account    string      `json:"account,omitempty"`
	Segment    string      `json:"segment,omitempty"`
	Broadcast  bool        `json:"broadcast,omitempty"`
	TitleKey   string      `json:"titleKey,omitempty"`
	BodyKey    string      `json:"bodyKey,omitempty"`
	Title      string      `json:"title,omitempty"`
	Body       string      `json:"body,omitempty"`
	Attachment *Attachment `json:"attachment,omitempty"`
	Created    string      `json:"created"`
	Expires    string      `json:"expires,omitempty"`
	Read       bool        `json:"read"`
	ReadAt     string      `json:"readAt,omitempty"`
	Claimed    bool        `json:"claimed"`
	ClaimedAt  string      `json:"claimedAt,omitempty"`
}

func messageResponseFrom(m Message) messageResponse {
	r := messageResponse{
		ID:         m.ID,
		Account:    m.Account,
		Segment:    m.Segment,
		Broadcast:  m.Broadcast,
		TitleKey:   m.TitleKey,
		BodyKey:    m.BodyKey,
		Title:      m.Title,
		Body:       m.Body,
		Attachment: m.Attachment,
		Created:    m.Created.UTC().Format(timeFormat),
		Read:       m.Read,
		Claimed:    m.Claimed,
	}
	if m.Expires != nil {
		r.Expires = m.Expires.UTC().Format(timeFormat)
	}
	if m.ReadAt != nil {
		r.ReadAt = m.ReadAt.UTC().Format(timeFormat)
	}
	if m.ClaimedAt != nil {
		r.ClaimedAt = m.ClaimedAt.UTC().Format(timeFormat)
	}
	return r
}

type ledgerEntryResponse struct {
	Seq        int64                  `json:"seq"`
	Kind       economy.EntryKind      `json:"kind"`
	Key        string                 `json:"key"`
	Reason     string                 `json:"reason,omitempty"`
	Actor      string                 `json:"actor,omitempty"`
	Currencies []economy.BalanceDelta `json:"currencies,omitempty"`
	Items      []economy.ItemDelta    `json:"items,omitempty"`
	Created    string                 `json:"created"`
}

func ledgerEntryResponseFrom(e economy.LedgerEntry) ledgerEntryResponse {
	return ledgerEntryResponse{
		Seq:        e.Seq,
		Kind:       e.Kind,
		Key:        e.Key,
		Reason:     e.Reason,
		Actor:      e.Actor,
		Currencies: e.Currencies,
		Items:      e.Items,
		Created:    e.Created.UTC().Format(timeFormat),
	}
}

type claimResponse struct {
	Message messageResponse      `json:"message"`
	Entry   *ledgerEntryResponse `json:"entry,omitempty"`
	Already bool                 `json:"already,omitempty"`
}

func claimResponseFrom(res ClaimResult) claimResponse {
	var e *ledgerEntryResponse
	if res.Entry != nil {
		er := ledgerEntryResponseFrom(*res.Entry)
		e = &er
	}
	return claimResponse{
		Message: messageResponseFrom(res.Message),
		Entry:   e,
		Already: res.Already,
	}
}

type redeemRequest struct {
	Code string `json:"code"`
}

type redeemResponse struct {
	CampaignID string              `json:"campaignId"`
	Code       string              `json:"code"`
	Entry      ledgerEntryResponse `json:"entry"`
}

func redeemResponseFrom(res RedeemResult) redeemResponse {
	return redeemResponse{
		CampaignID: res.CampaignID,
		Code:       res.Code,
		Entry:      ledgerEntryResponseFrom(res.Entry),
	}
}

type sendMessageHTTPRequest struct {
	ID         string      `json:"id,omitempty"`
	Account    string      `json:"account"`
	TitleKey   string      `json:"titleKey,omitempty"`
	BodyKey    string      `json:"bodyKey,omitempty"`
	Title      string      `json:"title,omitempty"`
	Body       string      `json:"body,omitempty"`
	Attachment *Attachment `json:"attachment,omitempty"`
	Expires    string      `json:"expires,omitempty"`
	Reason     string      `json:"reason,omitempty"`
}

type broadcastHTTPRequest struct {
	ID         string      `json:"id,omitempty"`
	Segment    string      `json:"segment,omitempty"`
	TitleKey   string      `json:"titleKey,omitempty"`
	BodyKey    string      `json:"bodyKey,omitempty"`
	Title      string      `json:"title,omitempty"`
	Body       string      `json:"body,omitempty"`
	Attachment *Attachment `json:"attachment,omitempty"`
	Expires    string      `json:"expires,omitempty"`
	Reason     string      `json:"reason,omitempty"`
}
