package remoteconfig

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
)

const (
	// signaturePrefix names the version 1 signature wire format ("v1.<keyID>.<base64url>").
	signaturePrefix = "v1"
	// documentSignatureDomain separates signed remoteconfig.yaml bytes from any other Ed25519 signature.
	documentSignatureDomain = "nsgo-remoteconfig-v1"
	// evaluationSignatureDomain separates signed GET /v1/config responses from raw remoteconfig.yaml documents.
	evaluationSignatureDomain = "nsgo-remoteconfig-eval-v1"
)

var sigB64 = base64.RawURLEncoding.Strict()

// Sentinel errors returned by signature verification and anti-rollback checks.
var (
	// ErrMissingSignature is returned when a document or server response has no signature.
	ErrMissingSignature = errors.New("remoteconfig: missing signature")
	// ErrInvalidSignature is returned when a signature is malformed, uses an unpinned key, or fails Ed25519 verification.
	ErrInvalidSignature = errors.New("remoteconfig: invalid signature")
	// ErrRollback is returned when a fetched config has a serial older than the currently accepted config.
	ErrRollback = errors.New("remoteconfig: config serial rollback refused")
)

// KeyID returns the short hex key identifier for an Ed25519 public key,
// matching authtoken.KeyID.
func KeyID(pub ed25519.PublicKey) string {
	return authtoken.KeyID(pub)
}

// FormatPublicKey encodes pub as standard base64 (matching authtoken.PublicKey.Key).
func FormatPublicKey(pub ed25519.PublicKey) string {
	return base64.StdEncoding.EncodeToString(pub)
}

// ParsePublicKey parses an Ed25519 public key from standard base64, unpadded
// base64url, or a PKIX PEM "PUBLIC KEY" block.
func ParsePublicKey(encoded string) (ed25519.PublicKey, error) {
	trimmed := strings.TrimSpace(encoded)
	if trimmed == "" {
		return nil, errors.New("remoteconfig: empty public key")
	}
	if strings.HasPrefix(trimmed, "-----BEGIN ") {
		block, rest := pem.Decode([]byte(trimmed))
		if block == nil || block.Type != "PUBLIC KEY" {
			return nil, errors.New(`remoteconfig: want a PEM "PUBLIC KEY" block`)
		}
		if len(bytes.TrimSpace(rest)) != 0 {
			return nil, errors.New("remoteconfig: trailing data after PEM block")
		}
		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, errors.New("remoteconfig: malformed PKIX public key")
		}
		pub, ok := key.(ed25519.PublicKey)
		if !ok {
			return nil, errors.New("remoteconfig: public key is not Ed25519")
		}
		return pub, nil
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding.Strict(),
		base64.RawStdEncoding.Strict(),
		base64.RawURLEncoding.Strict(),
		base64.URLEncoding.Strict(),
	} {
		raw, err := enc.DecodeString(trimmed)
		if err == nil && len(raw) == ed25519.PublicKeySize {
			return ed25519.PublicKey(raw), nil
		}
	}
	return nil, errors.New("remoteconfig: invalid Ed25519 public key")
}

// Sign computes an Ed25519 signature over doc's CanonicalBytes, stores it in
// doc.Signature, and returns the signature text ("v1.<keyID>.<base64url>").
func Sign(doc *Document, key ed25519.PrivateKey) (string, error) {
	if len(key) != ed25519.PrivateKeySize {
		return "", errors.New("remoteconfig: not an Ed25519 private key")
	}
	canonical, err := CanonicalBytes(doc)
	if err != nil {
		return "", err
	}
	sig := signPayload(documentSignatureDomain, canonical, key)
	doc.Signature = sig
	return sig, nil
}

// SignBytes parses and validates a remoteconfig.yaml document, signs it with
// key, and returns the signed canonical YAML bytes.
func SignBytes(data []byte, key ed25519.PrivateKey) ([]byte, error) {
	doc, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if _, err := Sign(doc, key); err != nil {
		return nil, err
	}
	return Marshal(doc)
}

// Verify checks that doc carries a valid Ed25519 signature over its canonical
// unsigned bytes made by one of the pinned public keys.
func Verify(doc *Document, keys ...ed25519.PublicKey) error {
	if doc == nil {
		return ErrInvalidSignature
	}
	if doc.Signature == "" {
		return ErrMissingSignature
	}
	canonical, err := CanonicalBytes(doc)
	if err != nil {
		return err
	}
	return verifyPayload(documentSignatureDomain, canonical, doc.Signature, keys)
}

// VerifyBytes parses, validates and verifies a signed remoteconfig.yaml
// document against one or more pinned Ed25519 public keys.
func VerifyBytes(data []byte, keys ...ed25519.PublicKey) (*Document, error) {
	doc, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if err := Verify(doc, keys...); err != nil {
		return nil, err
	}
	return doc, nil
}

func signPayload(domain string, payload []byte, key ed25519.PrivateKey) string {
	pub := key.Public().(ed25519.PublicKey)
	keyID := authtoken.KeyID(pub)
	msg := domainMessage(domain, payload)
	sig := ed25519.Sign(key, msg)
	return signaturePrefix + "." + keyID + "." + sigB64.EncodeToString(sig)
}

func verifyPayload(domain string, payload []byte, signature string, keys []ed25519.PublicKey) error {
	if signature == "" {
		return ErrMissingSignature
	}
	keyID, sigBytes, err := parseSignature(signature)
	if err != nil {
		return err
	}
	msg := domainMessage(domain, payload)
	matchedKeyID := false
	for _, k := range keys {
		if len(k) == ed25519.PublicKeySize && authtoken.KeyID(k) == keyID {
			matchedKeyID = true
			if ed25519.Verify(k, msg, sigBytes) {
				return nil
			}
		}
	}
	if !matchedKeyID {
		return fmt.Errorf("%w: unknown key id %q", ErrInvalidSignature, keyID)
	}
	return ErrInvalidSignature
}

const (
	maxSignedDomainBytes  = 1024
	maxSignedPayloadBytes = 64 << 20
)

func domainMessage(domain string, payload []byte) []byte {
	if len(domain) <= maxSignedDomainBytes && len(payload) <= maxSignedPayloadBytes {
		msg := make([]byte, 0, len(domain)+1+len(payload))
		msg = append(msg, domain...)
		msg = append(msg, 0)
		msg = append(msg, payload...)
		return msg
	}
	var msg []byte
	msg = append(msg, domain...)
	msg = append(msg, 0)
	msg = append(msg, payload...)
	return msg
}

func parseSignature(sig string) (keyID string, raw []byte, err error) {
	// Refuse every byte outside the strict proof alphabet so whitespace or line breaks cannot slip past base64 decoding.
	for i := 0; i < len(sig); i++ {
		c := sig[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_') {
			return "", nil, ErrInvalidSignature
		}
	}
	parts := strings.Split(sig, ".")
	if len(parts) != 3 || parts[0] != signaturePrefix || parts[1] == "" {
		return "", nil, ErrInvalidSignature
	}
	decoded, err := sigB64.DecodeString(parts[2])
	if err != nil || len(decoded) != ed25519.SignatureSize {
		return "", nil, ErrInvalidSignature
	}
	return parts[1], decoded, nil
}
