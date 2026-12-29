package analytics

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/klauspost/compress/gzip"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
)

const maxPropertiesBodyBytes = 64 << 10

type errorResponse struct {
	Error string `json:"error"`
}

type propertiesRequest struct {
	Properties map[string]any `json:"properties"`
}

// Handler serves the analytics HTTP sink contract:
//
//	POST /v1/events      gzip or plain JSON Lines batch -> {"accepted": N, "duplicates": M}
//	POST /v1/properties  authenticated JSON {"properties": {...}} -> AccountProfile
//
// POST /v1/events verifies an optional Authorization: Bearer <token> header
// with ServiceOptions.Tokens (or requires one when ServiceOptions.RequireAuth
// is true). An invalid or expired token always returns 401 invalid_token.
// POST /v1/properties always requires a valid account bearer token.
//
// The handler can be served directly by apps/analyticsd or mounted into
// pkg/online/backend via backend.Mount("/analytics", svc.Handler()).
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/events", s.handleEvents)
	mux.HandleFunc("POST /v1/properties", s.handleProperties)
	return cors.Wrap(mux, cors.Policy{
		Origins: s.allowedOrigins,
		Methods: []string{http.MethodPost},
		Headers: []string{"Authorization", "Content-Type", "Content-Encoding"},
	})
}

func (s *Service) handleEvents(w http.ResponseWriter, r *http.Request) {
	account, ok := s.authenticate(w, r, s.requireAuth)
	if !ok {
		return
	}

	raw, status, code := s.readBatchBody(r)
	if code != "" {
		writeJSON(w, status, errorResponse{Error: code})
		return
	}

	var events []Event
	sc := bufio.NewScanner(bytes.NewReader(raw))
	initCap := min(64<<10, s.maxBatchBytes+1)
	sc.Buffer(make([]byte, 0, initCap), s.maxBatchBytes+1)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		if len(events) >= s.maxBatchEvents {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "too_many_events"})
			return
		}
		ev, err := DecodeEvent(line)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_event"})
			return
		}
		events = append(events, ev)
	}
	if err := sc.Err(); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid_batch"})
		return
	}

	res, err := s.Ingest(r.Context(), account, events)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Service) handleProperties(w http.ResponseWriter, r *http.Request) {
	account, ok := s.authenticate(w, r, true)
	if !ok {
		return
	}
	limited := io.LimitReader(r.Body, maxPropertiesBodyBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}
	if len(body) > maxPropertiesBodyBytes {
		writeJSON(w, http.StatusRequestEntityTooLarge, errorResponse{Error: "request_too_large"})
		return
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	var req propertiesRequest
	if err := dec.Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "bad_request"})
		return
	}
	props := normalizeNumbers(req.Properties)
	profile, err := s.UpdateProperties(r.Context(), account, props)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, profile)
}

func (s *Service) authenticate(w http.ResponseWriter, r *http.Request, required bool) (string, bool) {
	hdr := r.Header.Get("Authorization")
	if hdr == "" {
		if required {
			writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
			return "", false
		}
		return "", true
	}
	if s.tokens == nil {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
		return "", false
	}
	scheme, token, found := strings.Cut(hdr, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || token == "" {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
		return "", false
	}
	claims, err := s.tokens.Verify(token)
	if err != nil || claims.Subject == "" {
		writeJSON(w, http.StatusUnauthorized, errorResponse{Error: "invalid_token"})
		return "", false
	}
	return claims.Subject, true
}

func (s *Service) readBatchBody(r *http.Request) ([]byte, int, string) {
	enc := strings.TrimSpace(r.Header.Get("Content-Encoding"))
	wireLimit := int64(s.maxBatchBytes) + 1
	if strings.EqualFold(enc, "gzip") {
		// Allow modest framing overhead for valid incompressible batches near maxBatchBytes
		// while still bounding compressed wire bytes against degenerate gzip streams.
		wireLimit += 64 << 10
	}
	wireLR := &io.LimitedReader{R: r.Body, N: wireLimit}
	var reader io.Reader = wireLR
	switch {
	case enc == "" || strings.EqualFold(enc, "identity"):
	case strings.EqualFold(enc, "gzip"):
		gz, err := gzip.NewReader(wireLR)
		if err != nil {
			return nil, http.StatusBadRequest, "invalid_gzip"
		}
		defer func() { _ = gz.Close() }()
		reader = io.LimitReader(gz, int64(s.maxBatchBytes)+1)
	default:
		return nil, http.StatusUnsupportedMediaType, "unsupported_encoding"
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		if wireLR.N == 0 {
			return nil, http.StatusRequestEntityTooLarge, "request_too_large"
		}
		return nil, http.StatusBadRequest, "invalid_body"
	}
	if len(data) > s.maxBatchBytes {
		return nil, http.StatusRequestEntityTooLarge, "request_too_large"
	}
	return data, 0, ""
}

func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrUnknownEvent):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "unknown_event"})
	case errors.Is(err, ErrForbiddenPropertyKey):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "forbidden_property"})
	case errors.Is(err, ErrInvalidEventName),
		errors.Is(err, ErrInvalidPropertyKey),
		errors.Is(err, ErrInvalidPropertyValue),
		errors.Is(err, ErrTooManyProperties),
		errors.Is(err, ErrPropertyTooLarge),
		errors.Is(err, ErrEventTooLarge),
		errors.Is(err, ErrInvalidContext),
		errors.Is(err, ErrMissingProperty),
		errors.Is(err, ErrPropertyTypeMismatch),
		errors.Is(err, ErrInvalidAccount):
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "validation_failed"})
	default:
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "internal"})
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
