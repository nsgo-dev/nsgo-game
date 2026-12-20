package realtime

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
)

// Protocol constants for the realtime WebSocket envelope and limits.
const (
	// ProtocolVersion is the current JSON envelope version carried in Envelope.V.
	ProtocolVersion = 1

	// Subprotocol is the RFC 6455 WebSocket subprotocol negotiated for realtime sockets.
	Subprotocol = "nsgo-realtime.v1"

	// AuthSubprotocolPrefix carries a raw RFC 7230 token-safe bearer token in
	// Sec-WebSocket-Protocol for browser clients that cannot set HTTP headers.
	AuthSubprotocolPrefix = "nsgo-auth."

	// AuthSubprotocolB64Prefix carries an unpadded base64url-encoded bearer token
	// in Sec-WebSocket-Protocol when the token contains characters outside the
	// RFC 7230 token alphabet.
	AuthSubprotocolB64Prefix = "nsgo-auth-b64."

	// CloseReplaced is the application WebSocket close code sent to an earlier
	// session when a newer socket replaces it for the same (account, device).
	CloseReplaced = 4000

	// CloseUnauthorized is the application WebSocket close code sent when a
	// connection is closed due to authentication or authorization failure.
	CloseUnauthorized = 4001

	// MaxAccountBytes is the maximum length of an account ID in bytes: the
	// longest token subject.
	MaxAccountBytes = authtoken.MaxSubjectBytes

	// MaxDeviceBytes is the maximum length of a device ID in bytes.
	MaxDeviceBytes = 128

	// MaxStatusBytes is the maximum length of a user status string in bytes.
	MaxStatusBytes = 128

	// MaxSubjectBytes is the maximum length of a notification subject in bytes.
	MaxSubjectBytes = 256

	// MaxContentBytes is the maximum length of a notification JSON payload in bytes.
	MaxContentBytes = 1 << 20

	// MaxClientFrameBytes is the maximum size of a JSON text frame accepted from a client.
	MaxClientFrameBytes = 64 << 10

	// MaxBusPayloadBytes is the conservative byte limit for direct inline payloads
	// published over a cross-process Bus (kept below PostgreSQL's 8000-byte NOTIFY cap).
	MaxBusPayloadBytes = 7500

	// DefaultMaxFollow is the default cap on accounts a single session may follow.
	DefaultMaxFollow = 200

	// DefaultListLimit is the default page size for GET /v1/notifications.
	DefaultListLimit = 50

	// MaxListLimit is the maximum page size accepted by GET /v1/notifications.
	MaxListLimit = 200

	// DefaultOutboxSize is the default number of outbound envelopes buffered per socket.
	DefaultOutboxSize = 64
)

// Envelope message types carried in Envelope.Type.
const (
	TypeWelcome      = "welcome"
	TypeNotification = "notification"
	TypeStatus       = "status"
	TypeFollow       = "follow"
	TypeUnfollow     = "unfollow"
	TypePing         = "ping"
	TypeParty        = "party"
	TypeAck          = "ack"
	TypeError        = "error"
)

// Reserved built-in notification codes. Every code below 0 is reserved for
// platform events; game-defined notifications use codes >= 0.
const (
	// CodeFriendRequest notifies an account of an incoming friend request.
	CodeFriendRequest = -1
	// CodeFriendAccepted notifies an account that its friend request was accepted.
	CodeFriendAccepted = -2
	// CodeGroupJoinRequest notifies group moderators of a pending join request.
	CodeGroupJoinRequest = -3
	// CodeGroupJoinAccepted notifies an account that its group join request was approved.
	CodeGroupJoinAccepted = -4
	// CodeTournamentRoundEnd notifies participants that a tournament round ended.
	CodeTournamentRoundEnd = -5
	// CodeReward notifies an account of a newly granted reward in the reward inbox.
	CodeReward = -6
	// CodePartyInvite notifies an account of an invitation to join a party.
	CodePartyInvite = -7
	// CodePartyJoinRequest notifies a party leader of a pending join request.
	CodePartyJoinRequest = -8
	// CodePartyJoinAccepted notifies an account that its party join request was approved.
	CodePartyJoinAccepted = -9
	// CodePartyUpdated notifies party members of membership, leader, label, or queue state changes.
	CodePartyUpdated = -10
	// CodePartyClosed notifies party members that the party closed or they were removed.
	CodePartyClosed = -11
	// CodePartyMatchFound notifies party members of a match result or seat reservation.
	CodePartyMatchFound = -12
	// CodePartyData carries a relayed party data message between party members.
	CodePartyData = -13
)

// IsReservedCode reports whether code is in the reserved built-in range (code < 0).
func IsReservedCode(code int) bool { return code < 0 }

// Envelope is the versioned JSON text frame carried on the realtime WebSocket
// in both directions.
type Envelope struct {
	V    int             `json:"v"`
	Type string          `json:"type"`
	ID   string          `json:"id,omitempty"`
	Body json.RawMessage `json:"body,omitempty"`
}

// WelcomeBody is the body of a server-to-client "welcome" envelope sent right
// after a socket finishes authentication.
type WelcomeBody struct {
	Account   string `json:"account"`
	Device    string `json:"device,omitempty"`
	Session   string `json:"session"`
	MaxFollow int    `json:"maxFollow"`
}

// FollowBody is the body of client-to-server "follow" and "unfollow" envelopes.
type FollowBody struct {
	Accounts []string `json:"accounts"`
}

// SetStatusBody is the body of a client-to-server "status" envelope.
type SetStatusBody struct {
	Status string `json:"status"`
}

// StatusEvent is the body of a server-to-client "status" envelope describing an
// account's current online state and optional short status text.
type StatusEvent struct {
	Account string    `json:"account"`
	Online  bool      `json:"online"`
	Status  string    `json:"status,omitempty"`
	Updated time.Time `json:"updated"`
}

// AckBody is the body of a server-to-client "ack" envelope.
type AckBody struct {
	OK   bool            `json:"ok"`
	Data json.RawMessage `json:"data,omitempty"`
}

// ErrorBody is the body of a server-to-client "error" envelope.
type ErrorBody struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

// Error implements error so MessageHandler implementations can return
// structured WebSocket error codes.
func (e ErrorBody) Error() string {
	if e.Message != "" {
		return e.Code + ": " + e.Message
	}
	return e.Code
}

// EncodeEnvelope serializes a version-1 Envelope with body marshaled as JSON.
func EncodeEnvelope(msgType, id string, body any) ([]byte, error) {
	env := Envelope{
		V:    ProtocolVersion,
		Type: msgType,
		ID:   id,
	}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("realtime: marshal %s body: %w", msgType, err)
		}
		env.Body = raw
	}
	return json.Marshal(env)
}

// DecodeEnvelope strictly decodes a JSON text frame into an Envelope, refusing
// unknown fields, trailing data, and unsupported protocol versions.
func DecodeEnvelope(data []byte) (Envelope, error) {
	var env Envelope
	if err := decodeStrictJSON(data, &env); err != nil {
		return Envelope{}, err
	}
	if env.V != ProtocolVersion {
		return Envelope{}, fmt.Errorf("realtime: unsupported protocol version %d", env.V)
	}
	if env.Type == "" {
		return Envelope{}, errors.New("realtime: missing envelope type")
	}
	return env, nil
}

// DecodeBody strictly decodes an envelope's raw JSON body into dst, refusing
// unknown fields and trailing data.
func DecodeBody(raw json.RawMessage, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return errors.New("realtime: missing body")
	}
	return decodeStrictJSON(raw, dst)
}

func decodeStrictJSON(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("realtime: trailing JSON data")
	}
	return nil
}

// EncodeAuthSubprotocol formats token as a Sec-WebSocket-Protocol token entry
// so browser clients can authenticate during the WebSocket opening handshake
// without custom HTTP headers.
func EncodeAuthSubprotocol(token string) string {
	if isHTTPHTTPToken(token) {
		return AuthSubprotocolPrefix + token
	}
	return AuthSubprotocolB64Prefix + base64.RawURLEncoding.EncodeToString([]byte(token))
}

// ParseAuthSubprotocol extracts a bearer token from one Sec-WebSocket-Protocol
// entry formatted with AuthSubprotocolPrefix or AuthSubprotocolB64Prefix.
func ParseAuthSubprotocol(proto string) (string, bool) {
	if tok, ok := strings.CutPrefix(proto, AuthSubprotocolPrefix); ok && tok != "" {
		return tok, true
	}
	if b64, ok := strings.CutPrefix(proto, AuthSubprotocolB64Prefix); ok && b64 != "" {
		raw, err := base64.RawURLEncoding.Strict().DecodeString(b64)
		if err != nil || len(raw) == 0 {
			return "", false
		}
		return string(raw), true
	}
	return "", false
}

// isHTTPHTTPToken reports whether s is a non-empty RFC 7230 §3.2.6 token.
func isHTTPHTTPToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}
