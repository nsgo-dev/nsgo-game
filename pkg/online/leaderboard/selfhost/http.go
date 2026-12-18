package selfhost

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
)

//go:embed openapi.yaml
var openapiSpec []byte

// maxRequestBytes bounds a request body; a Friends request with MaxFriends of the longest account IDs fits.
const maxRequestBytes = 64 << 10

// Query defaults the handler uses when a request leaves them out.
const (
	// DefaultLimit is the number of entries GET top returns without a limit.
	DefaultLimit = 25
	// DefaultRadius is the radius GET around uses without one.
	DefaultRadius = 5
)

// Handler serves the service over HTTP. Every request except GET /v1/openapi.yaml carries "Authorization: Bearer <token>" with a token from the account service for Config.TokenAudience, which a device gets with the account service's refresh, verified offline with Options.Tokens; its subject is the account the request is for. A token for any other audience, such as the one a player sends a game server, is invalid_token. Requests and responses are JSON; every response carries Cache-Control: no-store. The machine-readable OpenAPI 3.1 description lives in openapi.yaml and is served at GET /v1/openapi.yaml.
//
//	GET  /v1/openapi.yaml                                        -> the OpenAPI 3.1 description (unauthenticated)
//	GET  /v1/boards                                              -> {"boards": [board]}
//	POST /v1/boards/{board}/scores   {"score", "proof"}          -> {"period", "entry", "total", "improved"}
//	GET  /v1/boards/{board}/top?period=&offset=&limit=           -> page
//	GET  /v1/boards/{board}/around?period=&radius=               -> page around the token's account
//	GET  /v1/boards/{board}/friends?period=                      -> page of the token's account and its friends from Options.Friends
//	POST /v1/boards/{board}/friends?period=   {"accounts": [id]} -> page of those accounts (or, when Options.Friends is set, the token's account and its friends from the graph, ignoring the request body)
//
// Pages leave out the accounts operators hid (Service.Hide), except the token's own account, which still sees its entry; the ranks below a hidden account close up.
//
// A board is {"name", "order", "reset", "validation", "current", "previous"}; a period is {"id", "start", "end"}, start and end in RFC 3339 and absent for an all-time board; a page is {"board", "period", "total", "entries"}; an entry is {"rank", "account", "score", "achieved"}. period is "current" (the default), "previous" or an earlier period's ID; limit defaults to DefaultLimit and radius to DefaultRadius.
//
// Errors are {"error": code} with the status the code implies: invalid_token 401; proof_required, invalid_proof and proof_expired 403; unknown_board, unknown_period and not_ranked 404; bad_request, invalid_account and score_out_of_range 400; request_too_large 413; unavailable 503 when the request was cancelled or timed out; internal 500.
//
// Browsers may call the handler from Config.AllowedOrigins: it answers their CORS preflight requests and allows Authorization and Content-Type.
//
// The handler does not limit request rates; put it behind a rate limiter, and behind TLS. It panics when the service has no Options.Tokens.
func (s *Service) Handler() http.Handler {
	if s.tokens == nil {
		panic("selfhost: Handler needs Options.Tokens to verify account tokens")
	}
	mux, _ := s.newMux()
	return cors.Wrap(mux, cors.Policy{
		Origins: s.cfg.AllowedOrigins,
		Methods: []string{http.MethodGet, http.MethodPost},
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
	handle("GET /v1/boards", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.bearer(w, r); !ok {
			return
		}
		resp := boardsResponse{Boards: []boardResponse{}}
		for _, info := range s.Boards(r.Context()) {
			br := boardResponse{Name: info.Board.Name, Order: string(info.Board.Order), Operator: string(info.Board.Operator), MetadataMaxBytes: info.Board.MetadataMaxBytes, Reset: string(info.Board.Reset), Validation: string(info.Board.Validation), Current: periodJSON(info.Current), Previous: []periodResponse{}}
			for _, p := range info.Previous {
				br.Previous = append(br.Previous, periodJSON(p))
			}
			resp.Boards = append(resp.Boards, br)
		}
		writeJSON(w, http.StatusOK, resp)
	})
	handle("POST /v1/boards/{board}/scores", func(w http.ResponseWriter, r *http.Request) {
		account, ok := s.bearer(w, r)
		if !ok {
			return
		}
		var req scoreRequest
		if !readBody(w, r, &req) {
			return
		}
		if req.Score == nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
			return
		}
		res, err := s.Submit(r.Context(), Submission{Board: r.PathValue("board"), Account: account, Score: *req.Score, Subscore: req.Subscore, Metadata: req.Metadata, Proof: req.Proof})
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, resultResponse{Period: periodJSON(res.Period), Entry: entryJSON(res.Entry), Total: res.Total, Improved: res.Improved})
	})
	handle("GET /v1/boards/{board}/top", func(w http.ResponseWriter, r *http.Request) {
		account, ok := s.bearer(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		offset, ok1 := intParam(q.Get("offset"), 0)
		limit, ok2 := intParam(q.Get("limit"), DefaultLimit)
		if !ok1 || !ok2 {
			writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
			return
		}
		writePage(w, func() (Page, error) {
			return s.TopAs(r.Context(), account, r.PathValue("board"), q.Get("period"), offset, limit)
		})
	})
	handle("GET /v1/boards/{board}/around", func(w http.ResponseWriter, r *http.Request) {
		account, ok := s.bearer(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		radius, ok := intParam(q.Get("radius"), DefaultRadius)
		if !ok {
			writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
			return
		}
		writePage(w, func() (Page, error) {
			return s.Around(r.Context(), r.PathValue("board"), q.Get("period"), account, radius)
		})
	})
	handle("GET /v1/boards/{board}/friends", func(w http.ResponseWriter, r *http.Request) {
		account, ok := s.bearer(w, r)
		if !ok {
			return
		}
		writePage(w, func() (Page, error) {
			return s.FriendsOf(r.Context(), r.PathValue("board"), r.URL.Query().Get("period"), account)
		})
	})
	handle("POST /v1/boards/{board}/friends", func(w http.ResponseWriter, r *http.Request) {
		account, ok := s.bearer(w, r)
		if !ok {
			return
		}
		if s.friends != nil {
			writePage(w, func() (Page, error) {
				return s.FriendsOf(r.Context(), r.PathValue("board"), r.URL.Query().Get("period"), account)
			})
			return
		}
		var req friendsRequest
		if !readBody(w, r, &req) {
			return
		}
		writePage(w, func() (Page, error) {
			return s.FriendsAs(r.Context(), account, r.PathValue("board"), r.URL.Query().Get("period"), req.Accounts)
		})
	})
	return mux, routes
}

func writeOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(openapiSpec)
}

type scoreRequest struct {
	Score    *int64          `json:"score"`
	Subscore int64           `json:"subscore,omitempty"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
	Proof    string          `json:"proof,omitempty"`
}

type friendsRequest struct {
	Accounts []string `json:"accounts"`
}

type periodResponse struct {
	ID    string `json:"id"`
	Start string `json:"start,omitempty"`
	End   string `json:"end,omitempty"`
}

type entryResponse struct {
	Rank     int             `json:"rank"`
	Account  string          `json:"account"`
	Score    int64           `json:"score"`
	Subscore int64           `json:"subscore,omitempty"`
	Metadata json.RawMessage `json:"metadata,omitempty"`
	Achieved string          `json:"achieved"`
}

type boardResponse struct {
	Name             string           `json:"name"`
	Order            string           `json:"order"`
	Operator         string           `json:"operator,omitempty"`
	MetadataMaxBytes int              `json:"metadataMaxBytes,omitempty"`
	Reset            string           `json:"reset"`
	Validation       string           `json:"validation,omitempty"`
	Current          periodResponse   `json:"current"`
	Previous         []periodResponse `json:"previous"`
}

type boardsResponse struct {
	Boards []boardResponse `json:"boards"`
}

type resultResponse struct {
	Period   periodResponse `json:"period"`
	Entry    entryResponse  `json:"entry"`
	Total    int            `json:"total"`
	Improved bool           `json:"improved"`
}

type pageResponse struct {
	Board   string          `json:"board"`
	Period  periodResponse  `json:"period"`
	Total   int             `json:"total"`
	Entries []entryResponse `json:"entries"`
}

type errorResponse struct {
	Error string `json:"error"`
}

func periodJSON(p Period) periodResponse {
	out := periodResponse{ID: p.ID}
	if !p.Start.IsZero() {
		out.Start = p.Start.Format(time.RFC3339)
		out.End = p.End.Format(time.RFC3339)
	}
	return out
}

func entryJSON(e Entry) entryResponse {
	return entryResponse{Rank: e.Rank, Account: e.Account, Score: e.Score, Subscore: e.Subscore, Metadata: append(json.RawMessage(nil), e.Metadata...), Achieved: e.Achieved.Format(time.RFC3339Nano)}
}

func writePage(w http.ResponseWriter, f func() (Page, error)) {
	page, err := f()
	if err != nil {
		writeError(w, err)
		return
	}
	resp := pageResponse{Board: page.Board, Period: periodJSON(page.Period), Total: page.Total, Entries: make([]entryResponse, 0, len(page.Entries))}
	for _, e := range page.Entries {
		resp.Entries = append(resp.Entries, entryJSON(e))
	}
	writeJSON(w, http.StatusOK, resp)
}

// intParam parses a non-negative decimal query parameter, or returns def when it is empty.
func intParam(v string, def int) (int, bool) {
	if v == "" {
		return def, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || strconv.Itoa(n) != v {
		return 0, false
	}
	return n, true
}

// bearer verifies the request's bearer token and returns its account, writing a 401 and returning false when it is missing or invalid.
func (s *Service) bearer(w http.ResponseWriter, r *http.Request) (string, bool) {
	scheme, tok, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if ok && strings.EqualFold(scheme, "Bearer") {
		if claims, err := s.tokens.Verify(strings.TrimSpace(tok)); err == nil && validAccount(claims.Subject) {
			return claims.Subject, true
		}
	}
	w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
	writeJSON(w, http.StatusUnauthorized, errorResponse{"invalid_token"})
	return "", false
}

// readBody decodes a JSON request body into v, refusing unknown fields, trailing data and bodies over maxRequestBytes. It writes the error response and returns false on failure.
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

type errorMapping struct {
	err    error
	status int
	code   string
}

var errorMappings = []errorMapping{
	{ErrUnknownBoard, http.StatusNotFound, "unknown_board"},
	{ErrUnknownPeriod, http.StatusNotFound, "unknown_period"},
	{ErrNotRanked, http.StatusNotFound, "not_ranked"},
	{ErrInvalidAccount, http.StatusBadRequest, "invalid_account"},
	{ErrScoreOutOfRange, http.StatusBadRequest, "score_out_of_range"},
	{ErrInvalidMetadata, http.StatusBadRequest, "invalid_metadata"},
	{ErrInvalidQuery, http.StatusBadRequest, "bad_request"},
	{ErrProofRequired, http.StatusForbidden, "proof_required"},
	{ErrInvalidProof, http.StatusForbidden, "invalid_proof"},
	{ErrProofExpired, http.StatusForbidden, "proof_expired"},
	{context.DeadlineExceeded, http.StatusServiceUnavailable, "unavailable"},
	{context.Canceled, http.StatusServiceUnavailable, "unavailable"},
}

// writeError writes the response for err; an error outside the service's contract becomes a bare 500.
func writeError(w http.ResponseWriter, err error) {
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
