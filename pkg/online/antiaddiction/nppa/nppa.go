// Package nppa is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package nppa implements a pure-Go standard-library client for the National Press and Publication Administration (NPPA / 国家新闻出版署) Online Game Anti-Addiction Real-Name System API: AES-128-GCM request payload encryption, SHA-256 request signing, real-name verification (/authentication/check), pending verification queries (/authentication/query), and batched login/logout play-behavior reporting (/behavior/collection/loginout).
//
// The client never logs or includes player legal names, Resident ID numbers, or the signing secret in errors.
package nppa

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction"
)

const (
	// DefaultBaseURL is the production NPPA authentication API base URL.
	DefaultBaseURL = "https://api.wlc.nppa.gov.cn"
	// DefaultBehaviorBaseURL is the production NPPA play-behavior reporting API base URL.
	DefaultBehaviorBaseURL = "https://api2.wlc.nppa.gov.cn"
	// MaxBehaviorBatchSize is the maximum number of login/logout records allowed in one NPPA /behavior/collection/loginout request.
	MaxBehaviorBatchSize = 128

	maxResponseBytes = 1 << 20 // 1 MiB guard for HTTP response bodies
	aes128KeyBytes   = 16
	gcmNonceBytes    = 12
)

// Verification status codes returned by NPPA /authentication/check and /authentication/query.
const (
	StatusVerified = 0
	StatusPending  = 1
	StatusFailed   = 2
)

// Play-behavior event types for NPPA /behavior/collection/loginout.
const (
	BehaviorLogout = 0
	BehaviorLogin  = 1
)

// User types for NPPA /behavior/collection/loginout.
const (
	UserTypeVerified = 0
	UserTypeGuest    = 2
)

var (
	// ErrInvalidConfig reports missing AppID/BizID or a Key that is not 32 hexadecimal characters (16 bytes).
	ErrInvalidConfig = errors.New("nppa: invalid client configuration")
	// ErrInvalidInput reports empty or malformed verification/behavior arguments.
	ErrInvalidInput = errors.New("nppa: invalid input")
	// ErrInvalidCiphertext reports malformed or tampered AES-128-GCM payload data.
	ErrInvalidCiphertext = errors.New("nppa: invalid ciphertext")
)

// APIError is a non-zero errcode returned by the NPPA endpoint.
type APIError struct {
	Code    int
	Message string
}

// Error implements error.
func (e *APIError) Error() string {
	return fmt.Sprintf("nppa: api error %d: %s", e.Code, e.Message)
}

// Config configures an NPPA Client.
type Config struct {
	// AppID is the game's AppID registered in the NPPA anti-addiction console.
	AppID string
	// BizID is the game's BizID (备案识别码) registered in the NPPA anti-addiction console.
	BizID string
	// Key is the 32-character hex AES-128 / SHA-256 key issued by NPPA. Keep it out of YAML configs and logs.
	Key string
	// BaseURL overrides DefaultBaseURL for /authentication/check and /authentication/query (useful for test servers).
	BaseURL string
	// BehaviorBaseURL overrides DefaultBehaviorBaseURL for /behavior/collection/loginout. When empty and BaseURL is set, BaseURL is used; when both are empty, DefaultBehaviorBaseURL is used.
	BehaviorBaseURL string
	// HTTPClient performs outbound HTTP requests; nil uses a client with a 10-second timeout.
	HTTPClient *http.Client
	// Now returns the current time for timestamps and birth-date validation; nil uses time.Now.
	Now func() time.Time
	// Rand supplies AES-GCM nonces; nil uses crypto/rand.Reader. Serialized internally for test determinism.
	Rand io.Reader
}

// Client calls the NPPA anti-addiction real-name verification and play-behavior reporting endpoints. It is safe for concurrent use.
type Client struct {
	appID           string
	bizID           string
	keyHex          string
	gcm             cipher.AEAD
	baseURL         string
	behaviorBaseURL string
	httpClient      *http.Client
	now             func() time.Time
	randMu          sync.Mutex
	rand            io.Reader
}

// AuthResult is the verification outcome returned by Check or Query.
type AuthResult struct {
	// Status is StatusVerified (0), StatusPending (1), or StatusFailed (2).
	Status int
	// PI is the pseudonymized user identifier returned by NPPA when Status is StatusVerified.
	PI string
}

// BehaviorRecord is one login or logout event submitted to /behavior/collection/loginout.
type BehaviorRecord struct {
	// SessionID is the game session identifier (1 to 32 characters; never a session secret).
	SessionID string
	// BehaviorType is BehaviorLogin (1) or BehaviorLogout (0).
	BehaviorType int
	// OccurredAt is the server timestamp of the login or logout event.
	OccurredAt time.Time
	// UserType is UserTypeVerified (0) or UserTypeGuest (2).
	UserType int
	// DeviceID is the device identifier (required when UserType is UserTypeGuest; max 32 characters).
	DeviceID string
	// PI is the pseudonymized NPPA identifier (required when UserType is UserTypeVerified).
	PI string
}

// BehaviorError reports one item rejected within a /behavior/collection/loginout batch response.
type BehaviorError struct {
	Index   int
	Code    int
	Message string
}

// NewClient constructs a validated NPPA Client.
func NewClient(cfg Config) (*Client, error) {
	if !validHeaderToken(cfg.AppID) || !validHeaderToken(cfg.BizID) {
		return nil, fmt.Errorf("%w: appId and bizId must be non-empty without control characters", ErrInvalidConfig)
	}
	appID := strings.TrimSpace(cfg.AppID)
	bizID := strings.TrimSpace(cfg.BizID)
	if appID == "" || bizID == "" {
		return nil, fmt.Errorf("%w: appId and bizId must be non-empty without control characters", ErrInvalidConfig)
	}
	if len(cfg.Key) != aes128KeyBytes*2 {
		return nil, fmt.Errorf("%w: key must be 32 hex characters", ErrInvalidConfig)
	}
	keyBytes, err := hex.DecodeString(cfg.Key)
	if err != nil || len(keyBytes) != aes128KeyBytes {
		return nil, fmt.Errorf("%w: key must be valid hex", ErrInvalidConfig)
	}
	block, err := aes.NewCipher(keyBytes)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}

	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	behaviorBaseURL := strings.TrimRight(strings.TrimSpace(cfg.BehaviorBaseURL), "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
		if behaviorBaseURL == "" {
			behaviorBaseURL = DefaultBehaviorBaseURL
		}
	} else if behaviorBaseURL == "" {
		behaviorBaseURL = baseURL
	}
	if !validEndpointURL(baseURL) {
		return nil, fmt.Errorf("%w: invalid baseURL", ErrInvalidConfig)
	}
	if !validEndpointURL(behaviorBaseURL) {
		return nil, fmt.Errorf("%w: invalid behaviorBaseURL", ErrInvalidConfig)
	}

	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	rng := cfg.Rand
	if rng == nil {
		rng = rand.Reader
	}

	return &Client{
		appID:           appID,
		bizID:           bizID,
		keyHex:          cfg.Key,
		gcm:             gcm,
		baseURL:         baseURL,
		behaviorBaseURL: behaviorBaseURL,
		httpClient:      hc,
		now:             nowFn,
		rand:            rng,
	}, nil
}

func validHeaderToken(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < 0x20 || s[i] == 0x7f {
			return false
		}
	}
	return true
}

func validEndpointURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// EncryptData encrypts plaintext using AES-128-GCM with a 12-byte nonce prepended to the ciphertext and auth tag, and returns standard base64 text as required by NPPA's {"data":"..."} request envelope.
func (c *Client) EncryptData(plaintext []byte) (string, error) {
	nonce := make([]byte, gcmNonceBytes)
	c.randMu.Lock()
	_, err := io.ReadFull(c.rand, nonce)
	c.randMu.Unlock()
	if err != nil {
		return "", fmt.Errorf("nppa: read nonce: %w", err)
	}
	sealed := c.gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptData decodes and decrypts a base64 AES-128-GCM payload produced by EncryptData.
func (c *Client) DecryptData(encoded string) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw) < gcmNonceBytes+c.gcm.Overhead() {
		return nil, ErrInvalidCiphertext
	}
	nonce := raw[:gcmNonceBytes]
	ciphertext := raw[gcmNonceBytes:]
	plaintext, err := c.gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, ErrInvalidCiphertext
	}
	return plaintext, nil
}

// Sign computes the NPPA SHA-256 request signature over the required headers (appId, bizId, timestamps), query parameters, and raw request body.
func (c *Client) Sign(headers map[string]string, query url.Values, body string) string {
	return SignRequest(c.keyHex, headers, query, body)
}

// SignRequest computes SHA-256(key + sorted(k+v for headers & query) + body) in lowercase hex per the NPPA API specification.
func SignRequest(key string, headers map[string]string, query url.Values, body string) string {
	type kv struct{ k, v string }
	pairs := make([]kv, 0, len(headers)+len(query))
	for k, v := range headers {
		pairs = append(pairs, kv{k: k, v: v})
	}
	for k, vals := range query {
		for _, v := range vals {
			pairs = append(pairs, kv{k: k, v: v})
		}
	}
	slices.SortFunc(pairs, func(a, b kv) int {
		if a.k != b.k {
			return strings.Compare(a.k, b.k)
		}
		return strings.Compare(a.v, b.v)
	})
	var b strings.Builder
	b.WriteString(key)
	for _, p := range pairs {
		b.WriteString(p.k)
		b.WriteString(p.v)
	}
	b.WriteString(body)
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// VerifySignature verifies an NPPA request signature in constant time.
func (c *Client) VerifySignature(headers map[string]string, query url.Values, body, gotSign string) bool {
	want := c.Sign(headers, query, body)
	return subtle.ConstantTimeCompare([]byte(want), []byte(strings.ToLower(gotSign))) == 1
}

type encryptedEnvelope struct {
	Data string `json:"data"`
}

type checkPayload struct {
	AI    string `json:"ai"`
	Name  string `json:"name"`
	IDNum string `json:"idNum"`
}

type authResponse struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
	Data    struct {
		Result struct {
			Status *int   `json:"status"`
			PI     string `json:"pi"`
		} `json:"result"`
	} `json:"data"`
}

func parseAuthResult(resp authResponse) (AuthResult, error) {
	if resp.ErrCode != 0 {
		return AuthResult{}, &APIError{Code: resp.ErrCode, Message: resp.ErrMsg}
	}
	if resp.Data.Result.Status == nil {
		return AuthResult{}, errors.New("nppa: response missing verification status")
	}
	status := *resp.Data.Result.Status
	switch status {
	case StatusVerified:
		if resp.Data.Result.PI == "" {
			return AuthResult{}, errors.New("nppa: verified response missing pi")
		}
	case StatusPending, StatusFailed:
	default:
		return AuthResult{}, fmt.Errorf("nppa: unexpected verification status %d", status)
	}
	return AuthResult{Status: status, PI: resp.Data.Result.PI}, nil
}

// Check submits a player's account identifier (ai), legal name, and 18-digit Resident ID to NPPA /authentication/check. It validates the Resident ID checksum and birth date locally before sending any network request, and never includes name or idNum in returned errors.
func (c *Client) Check(ctx context.Context, ai, name, idNum string) (AuthResult, error) {
	ai = strings.TrimSpace(ai)
	name = strings.TrimSpace(name)
	idNum = strings.TrimSpace(idNum)
	if ai == "" || len(ai) > 32 || name == "" || len(name) > 128 {
		return AuthResult{}, ErrInvalidInput
	}
	if _, err := antiaddiction.ParseResidentID(idNum, c.now()); err != nil {
		return AuthResult{}, err
	}
	idNorm := strings.ToUpper(idNum)
	payload, err := json.Marshal(checkPayload{AI: ai, Name: name, IDNum: idNorm})
	if err != nil {
		return AuthResult{}, errors.New("nppa: marshal check payload failed")
	}
	encrypted, err := c.EncryptData(payload)
	if err != nil {
		return AuthResult{}, err
	}
	bodyBytes, err := json.Marshal(encryptedEnvelope{Data: encrypted})
	if err != nil {
		return AuthResult{}, errors.New("nppa: marshal request envelope failed")
	}

	var resp authResponse
	if err := c.doJSON(ctx, http.MethodPost, c.baseURL+"/authentication/check", nil, bodyBytes, &resp); err != nil {
		return AuthResult{}, err
	}
	return parseAuthResult(resp)
}

// Query polls the verification result of a pending check via NPPA GET /authentication/query?ai=<ai>.
func (c *Client) Query(ctx context.Context, ai string) (AuthResult, error) {
	ai = strings.TrimSpace(ai)
	if ai == "" || len(ai) > 32 {
		return AuthResult{}, ErrInvalidInput
	}
	q := url.Values{}
	q.Set("ai", ai)

	var resp authResponse
	if err := c.doJSON(ctx, http.MethodGet, c.baseURL+"/authentication/query", q, nil, &resp); err != nil {
		return AuthResult{}, err
	}
	return parseAuthResult(resp)
}

type behaviorWireItem struct {
	No int    `json:"no"`
	SI string `json:"si"`
	BT int    `json:"bt"`
	OT int64  `json:"ot"`
	CT int    `json:"ct"`
	DI string `json:"di,omitempty"`
	PI string `json:"pi,omitempty"`
}

type behaviorWirePayload struct {
	Collections []behaviorWireItem `json:"collections"`
}

type behaviorResponse struct {
	ErrCode int    `json:"errcode"`
	ErrMsg  string `json:"errmsg"`
	Data    struct {
		Results []struct {
			No      int    `json:"no"`
			ErrCode int    `json:"errcode"`
			ErrMsg  string `json:"errmsg"`
		} `json:"results"`
	} `json:"data"`
}

// ReportBehavior reports login and logout events to NPPA /behavior/collection/loginout, automatically splitting slices larger than MaxBehaviorBatchSize (128) into sequential batches. Any item-level rejections are returned in the BehaviorError slice with 0-based indices into records.
func (c *Client) ReportBehavior(ctx context.Context, records []BehaviorRecord) ([]BehaviorError, error) {
	if len(records) == 0 {
		return nil, nil
	}
	for _, r := range records {
		if err := validateBehaviorRecord(r); err != nil {
			return nil, err
		}
	}

	var itemErrs []BehaviorError
	for offset := 0; offset < len(records); offset += MaxBehaviorBatchSize {
		end := min(offset+MaxBehaviorBatchSize, len(records))
		batch := records[offset:end]
		items := make([]behaviorWireItem, len(batch))
		for i, r := range batch {
			items[i] = behaviorWireItem{
				No: i + 1,
				SI: r.SessionID,
				BT: r.BehaviorType,
				OT: r.OccurredAt.Unix(),
				CT: r.UserType,
				DI: r.DeviceID,
				PI: r.PI,
			}
		}
		payload, err := json.Marshal(behaviorWirePayload{Collections: items})
		if err != nil {
			return itemErrs, errors.New("nppa: marshal behavior payload failed")
		}
		encrypted, err := c.EncryptData(payload)
		if err != nil {
			return itemErrs, err
		}
		bodyBytes, err := json.Marshal(encryptedEnvelope{Data: encrypted})
		if err != nil {
			return itemErrs, errors.New("nppa: marshal behavior envelope failed")
		}
		var resp behaviorResponse
		if err := c.doJSON(ctx, http.MethodPost, c.behaviorBaseURL+"/behavior/collection/loginout", nil, bodyBytes, &resp); err != nil {
			return itemErrs, err
		}
		if resp.ErrCode != 0 {
			return itemErrs, &APIError{Code: resp.ErrCode, Message: resp.ErrMsg}
		}
		for _, r := range resp.Data.Results {
			if r.ErrCode != 0 {
				idx := -1
				if r.No >= 1 && r.No <= len(batch) {
					idx = offset + r.No - 1
				}
				itemErrs = append(itemErrs, BehaviorError{Index: idx, Code: r.ErrCode, Message: r.ErrMsg})
			}
		}
	}
	return itemErrs, nil
}

func validateBehaviorRecord(r BehaviorRecord) error {
	if r.SessionID == "" || len(r.SessionID) > 32 {
		return ErrInvalidInput
	}
	if r.BehaviorType != BehaviorLogout && r.BehaviorType != BehaviorLogin {
		return ErrInvalidInput
	}
	if r.OccurredAt.IsZero() {
		return ErrInvalidInput
	}
	switch r.UserType {
	case UserTypeVerified:
		if r.PI == "" {
			return ErrInvalidInput
		}
	case UserTypeGuest:
		if r.DeviceID == "" || len(r.DeviceID) > 32 {
			return ErrInvalidInput
		}
	default:
		return ErrInvalidInput
	}
	return nil
}

func (c *Client) doJSON(ctx context.Context, method, endpoint string, query url.Values, body []byte, out any) error {
	reqURL := endpoint
	if len(query) > 0 {
		reqURL += "?" + query.Encode()
	}
	var reader io.Reader
	if len(body) > 0 {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL, reader)
	if err != nil {
		return fmt.Errorf("nppa: build request: %w", err)
	}
	ts := strconv.FormatInt(c.now().UnixMilli(), 10)
	signHeaders := map[string]string{
		"appId":      c.appID,
		"bizId":      c.bizID,
		"timestamps": ts,
	}
	sig := c.Sign(signHeaders, query, string(body))
	req.Header.Set("appId", c.appID)
	req.Header.Set("bizId", c.bizID)
	req.Header.Set("timestamps", ts)
	req.Header.Set("sign", sig)
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("nppa: http request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("nppa: read response: %w", err)
	}
	if len(data) > maxResponseBytes {
		return errors.New("nppa: response body exceeds maximum allowed size")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("nppa: unexpected http status %d", resp.StatusCode)
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("nppa: decode response: %w", err)
	}
	return nil
}
