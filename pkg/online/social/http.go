package social

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
)

// maxRequestBytes bounds JSON request bodies accepted by Handler.
const maxRequestBytes = 64 << 10

// Handler serves the social friend and block service over HTTP under /v1/friends, and groups under /v1/groups.
// Every request carries "Authorization: Bearer <token>" with a token from the account service for
// Config.TokenAudience, verified offline with Options.Tokens; its subject is the authenticated account.
// Responses are JSON and carry Cache-Control: no-store.
//
//	GET    /v1/friends?state=&cursor=&limit=          -> {"edges": [...], "next": "..."}
//	POST   /v1/friends           {"account"|"code"}   -> {"account": "...", "result": "invited"|"accepted"|"unchanged"}
//	DELETE /v1/friends/{account}                      -> {"removed": true|false}
//	POST   /v1/friends/blocks    {"account"}          -> {"blocked": true}
//	DELETE /v1/friends/blocks/{account}               -> {"unblocked": true|false}
//	GET    /v1/friends/code                           -> {"code": "XXXX-XXXX"}
//	POST   /v1/friends/import    {"provider","subjects"} -> ImportResult
//	GET    /v1/groups?prefix=&lang=&open=&minMembers=&maxMembers=&cursor=&limit= -> GroupPage
//	POST   /v1/groups            GroupSpec            -> 201 Group
//	GET    /v1/groups/mine                            -> {"groups": [Membership]}
//	GET    /v1/groups/{id}                            -> Group
//	PATCH  /v1/groups/{id}       GroupUpdate          -> Group
//	DELETE /v1/groups/{id}                            -> {"deleted": true}
//	POST   /v1/groups/{id}/join                       -> {"role": "member"|"requested"|...}
//	POST   /v1/groups/{id}/leave                      -> {"role": ""}
//	GET    /v1/groups/{id}/members?role=&cursor=&limit= -> MemberPage (requests and bans for owners and admins only)
//	POST   /v1/groups/{id}/members/{account}/{accept|kick|ban|unban|promote|demote} -> {"role": ...}
//
// Group calls act as the token's account and never as server code; metadata and member limits above Config.DefaultMaxMembers are for server code only.
//
// Handler panics when the service has no Options.Tokens.
func (s *Service) Handler() http.Handler {
	if s.tokens == nil {
		panic("social: Handler needs Options.Tokens to verify account tokens")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/friends", s.handleListFriends)
	mux.HandleFunc("POST /v1/friends", s.handleAddFriend)
	mux.HandleFunc("DELETE /v1/friends/{account}", s.handleRemoveFriend)
	mux.HandleFunc("POST /v1/friends/blocks", s.handleBlock)
	mux.HandleFunc("DELETE /v1/friends/blocks/{account}", s.handleUnblock)
	mux.HandleFunc("GET /v1/friends/code", s.handleFriendCode)
	mux.HandleFunc("POST /v1/friends/import", s.handleImportFriends)
	s.mountGroups(mux)

	return cors.Wrap(mux, cors.Policy{
		Origins: s.cfg.AllowedOrigins,
		Methods: []string{http.MethodGet, http.MethodPost, http.MethodPatch, http.MethodDelete},
		Headers: []string{"Authorization", "Content-Type"},
	})
}

type addFriendRequest struct {
	Account string `json:"account,omitempty"`
	Code    string `json:"code,omitempty"`
}

type addFriendResponse struct {
	Account string    `json:"account"`
	Result  AddResult `json:"result"`
}

type removeFriendResponse struct {
	Removed bool `json:"removed"`
}

type blockRequest struct {
	Account string `json:"account"`
}

type blockResponse struct {
	Blocked bool `json:"blocked"`
}

type unblockResponse struct {
	Unblocked bool `json:"unblocked"`
}

type friendCodeResponse struct {
	Code string `json:"code"`
}

type importFriendsRequest struct {
	Provider string   `json:"provider"`
	Subjects []string `json:"subjects"`
}

type errorResponse struct {
	Error string `json:"error"`
}

func (s *Service) handleListFriends(w http.ResponseWriter, r *http.Request) {
	account, ok := s.bearer(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	state := EdgeState(q.Get("state"))
	cursor := q.Get("cursor")
	limit := 0
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || strconv.Itoa(n) != raw {
			writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
			return
		}
		limit = n
	}
	page, err := s.Friends(r.Context(), account, state, cursor, limit)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Service) handleAddFriend(w http.ResponseWriter, r *http.Request) {
	account, ok := s.bearer(w, r)
	if !ok {
		return
	}
	var req addFriendRequest
	if !readBody(w, r, &req) {
		return
	}
	hasAccount := req.Account != ""
	hasCode := req.Code != ""
	if hasAccount == hasCode {
		writeJSON(w, http.StatusBadRequest, errorResponse{"bad_request"})
		return
	}
	if hasCode {
		target, res, err := s.AddFriendByCode(r.Context(), account, req.Code)
		if err != nil {
			writeError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, addFriendResponse{Account: target, Result: res})
		return
	}
	res, err := s.AddFriend(r.Context(), account, req.Account)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, addFriendResponse{Account: req.Account, Result: res})
}

func (s *Service) handleRemoveFriend(w http.ResponseWriter, r *http.Request) {
	account, ok := s.bearer(w, r)
	if !ok {
		return
	}
	removed, err := s.RemoveFriend(r.Context(), account, r.PathValue("account"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, removeFriendResponse{Removed: removed})
}

func (s *Service) handleBlock(w http.ResponseWriter, r *http.Request) {
	account, ok := s.bearer(w, r)
	if !ok {
		return
	}
	var req blockRequest
	if !readBody(w, r, &req) {
		return
	}
	if err := s.Block(r.Context(), account, req.Account); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, blockResponse{Blocked: true})
}

func (s *Service) handleUnblock(w http.ResponseWriter, r *http.Request) {
	account, ok := s.bearer(w, r)
	if !ok {
		return
	}
	unblocked, err := s.Unblock(r.Context(), account, r.PathValue("account"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, unblockResponse{Unblocked: unblocked})
}

func (s *Service) handleFriendCode(w http.ResponseWriter, r *http.Request) {
	account, ok := s.bearer(w, r)
	if !ok {
		return
	}
	code, err := s.FriendCode(r.Context(), account)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, friendCodeResponse{Code: code})
}

func (s *Service) handleImportFriends(w http.ResponseWriter, r *http.Request) {
	account, ok := s.bearer(w, r)
	if !ok {
		return
	}
	var req importFriendsRequest
	if !readBody(w, r, &req) {
		return
	}
	res, err := s.ImportFriends(r.Context(), account, req.Provider, req.Subjects)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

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
	{ErrInvalidAccount, http.StatusBadRequest, "invalid_account"},
	{ErrInvalidQuery, http.StatusBadRequest, "bad_request"},
	{ErrInvalidCode, http.StatusBadRequest, "invalid_code"},
	{ErrBlocked, http.StatusForbidden, "blocked"},
	{ErrFriendCodesDisabled, http.StatusForbidden, "friend_codes_disabled"},
	{ErrImportDisabled, http.StatusForbidden, "import_disabled"},
	{ErrNotFound, http.StatusNotFound, "not_found"},
	{ErrLimit, http.StatusConflict, "limit_reached"},
	{ErrInvalidGroup, http.StatusBadRequest, "invalid_group"},
	{ErrGroupNotFound, http.StatusNotFound, "group_not_found"},
	{ErrGroupPermission, http.StatusForbidden, "forbidden"},
	{ErrGroupBanned, http.StatusForbidden, "banned"},
	{ErrGroupFull, http.StatusConflict, "group_full"},
	{ErrLastOwner, http.StatusConflict, "last_owner"},
	{ErrNotMember, http.StatusConflict, "not_member"},
	{ErrGroupNameTaken, http.StatusConflict, "name_taken"},
	{ErrRateLimited, http.StatusTooManyRequests, "rate_limited"},
	{context.DeadlineExceeded, http.StatusServiceUnavailable, "unavailable"},
	{context.Canceled, http.StatusServiceUnavailable, "unavailable"},
}

func writeError(w http.ResponseWriter, err error) {
	for _, m := range errorMappings {
		if errors.Is(err, m.err) {
			writeJSON(w, m.status, errorResponse{m.code})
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
