package identity

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

// OIDC verifies a signed OpenID Connect ID token: an RS256, ES256 or EdDSA (Ed25519) JWT whose issuer is Issuer, whose audience is one of ClientIDs, and which has a subject and has not expired; a token that fails these checks is an error wrapping ErrInvalidToken. Keys come from JWKSURL, or from Issuer's /.well-known/jwks.json when JWKSURL is empty; they are cached for an hour, and an unknown key ID refreshes the cache at most once every five minutes. The default HTTP client is used when Client is nil.
type OIDC struct {
	Issuer    string
	JWKSURL   string
	ClientIDs []string
	Client    *http.Client
	// Clock and Now both override the current time; Now wins when both are set.
	Clock func() time.Time
	Now   func() time.Time
	// Leeway allows for clock skew in the expiry and not-before checks.
	Leeway  time.Duration
	mu      sync.Mutex
	keys    map[string]crypto.PublicKey
	fetched time.Time
}

// Apple returns an OIDC verifier configured for Sign in with Apple.
func Apple(clientIDs ...string) *OIDC {
	return &OIDC{Issuer: "https://appleid.apple.com", JWKSURL: "https://appleid.apple.com/auth/keys", ClientIDs: clientIDs}
}

// VerifyIdentity checks credential's signature and claims and returns its subject.
func (o *OIDC) VerifyIdentity(ctx context.Context, credential string) (string, error) {
	parts := strings.Split(credential, ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("%w: malformed OIDC token", ErrInvalidToken)
	}
	var h struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	var c struct {
		Iss, Sub string
		Aud      json.RawMessage
		Exp      int64 `json:"exp"`
		Nbf      int64 `json:"nbf"`
		Nonce    string
	}
	if decode(parts[0], &h) != nil || decode(parts[1], &c) != nil {
		return "", fmt.Errorf("%w: malformed OIDC token", ErrInvalidToken)
	}
	now := o.now().Unix()
	leeway := int64(max(o.Leeway, 0) / time.Second)
	if o.Issuer == "" || c.Iss != o.Issuer || c.Sub == "" || c.Exp == 0 || now > c.Exp+leeway || c.Nbf > 0 && now+leeway < c.Nbf {
		return "", fmt.Errorf("%w: invalid OIDC claims", ErrInvalidToken)
	}
	if !audOK(c.Aud, o.ClientIDs) {
		return "", fmt.Errorf("%w: invalid OIDC audience", ErrInvalidToken)
	}
	key, err := o.key(ctx, h.Kid)
	if err != nil {
		return "", err
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", fmt.Errorf("%w: malformed OIDC signature", ErrInvalidToken)
	}
	input := []byte(parts[0] + "." + parts[1])
	digest := sha256.Sum256(input)
	invalid := fmt.Errorf("%w: invalid OIDC signature", ErrInvalidToken)
	switch h.Alg {
	case "RS256":
		k, ok := key.(*rsa.PublicKey)
		if !ok || rsa.VerifyPKCS1v15(k, crypto.SHA256, digest[:], sig) != nil {
			return "", invalid
		}
	case "ES256":
		k, ok := key.(*ecdsa.PublicKey)
		if !ok {
			return "", invalid
		}
		// JWS carries the raw 64-byte r||s form; an ASN.1 DER signature is accepted too.
		if len(sig) == 64 {
			if !ecdsa.Verify(k, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
				return "", invalid
			}
		} else if !ecdsa.VerifyASN1(k, digest[:], sig) {
			return "", invalid
		}
	case "EdDSA":
		k, ok := key.(ed25519.PublicKey)
		if !ok || !ed25519.Verify(k, input, sig) {
			return "", invalid
		}
	default:
		return "", fmt.Errorf("%w: unsupported OIDC algorithm %q", ErrInvalidToken, h.Alg)
	}
	return c.Sub, nil
}

func (o *OIDC) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	if o.Clock != nil {
		return o.Clock()
	}
	return time.Now()
}

func decode(s string, v any) error {
	b, e := base64.RawURLEncoding.DecodeString(s)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, v)
}

func audOK(raw json.RawMessage, want []string) bool {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		for _, x := range want {
			if x == s {
				return true
			}
		}
	}
	var a []string
	if json.Unmarshal(raw, &a) == nil {
		for _, x := range a {
			for _, w := range want {
				if x == w {
					return true
				}
			}
		}
	}
	return false
}

func (o *OIDC) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	age := o.now().Sub(o.fetched)
	k, ok := o.keys[kid]
	if o.keys == nil || age > time.Hour || !ok && age > 5*time.Minute {
		if err := o.fetchLocked(ctx); err != nil {
			return nil, err
		}
		k, ok = o.keys[kid]
	}
	if !ok {
		return nil, fmt.Errorf("%w: unknown OIDC key", ErrInvalidToken)
	}
	return k, nil
}

func (o *OIDC) fetchLocked(ctx context.Context) error {
	url := o.JWKSURL
	if url == "" {
		url = strings.TrimRight(o.Issuer, "/") + "/.well-known/jwks.json"
	}
	client := o.Client
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("identity: JWKS returned %s", resp.Status)
	}
	var doc struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return errors.New("identity: invalid JWKS")
	}
	keys := map[string]crypto.PublicKey{}
	for _, raw := range doc.Keys {
		if k, kid, err := parseJWK(raw); err == nil && kid != "" {
			keys[kid] = k
		}
	}
	o.keys, o.fetched = keys, o.now()
	return nil
}

// parseJWK reads the public key of one JWKS entry. It decodes only the members it needs, so entries with array members such as x5c or key_ops, which Microsoft's and Auth0's key sets carry, still parse.
func parseJWK(raw []byte) (crypto.PublicKey, string, error) {
	var v struct {
		Kid string `json:"kid"`
		Kty string `json:"kty"`
		Crv string `json:"crv"`
		N   string `json:"n"`
		E   string `json:"e"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, "", err
	}
	kid := v.Kid
	dec := base64.RawURLEncoding.DecodeString
	switch v.Kty {
	case "RSA":
		nBytes, err := dec(v.N)
		if err != nil || len(nBytes) == 0 {
			return nil, "", errors.New("identity: invalid RSA modulus")
		}
		eBytes, err := dec(v.E)
		if err != nil || len(eBytes) == 0 || len(eBytes) > 4 {
			return nil, "", errors.New("identity: invalid RSA exponent")
		}
		n := new(big.Int).SetBytes(nBytes)
		e := int(new(big.Int).SetBytes(eBytes).Int64())
		if n.BitLen() < 1024 || e < 3 {
			return nil, "", errors.New("identity: invalid RSA key")
		}
		return &rsa.PublicKey{N: n, E: e}, kid, nil
	case "EC":
		if v.Crv != "P-256" {
			return nil, "", errors.New("identity: unsupported curve")
		}
		x, err := dec(v.X)
		if err != nil {
			return nil, "", err
		}
		y, err := dec(v.Y)
		if err != nil {
			return nil, "", err
		}
		if len(x) == 0 || len(x) > 32 || len(y) == 0 || len(y) > 32 {
			return nil, "", errors.New("identity: invalid EC key")
		}
		var uncompressed [65]byte
		uncompressed[0] = 0x04
		copy(uncompressed[33-len(x):33], x)
		copy(uncompressed[65-len(y):65], y)
		pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), uncompressed[:])
		if err != nil {
			return nil, "", errors.New("identity: invalid EC key")
		}
		return pub, kid, nil
	case "OKP":
		if v.Crv != "Ed25519" {
			return nil, "", errors.New("identity: unsupported curve")
		}
		x, err := dec(v.X)
		if err != nil || len(x) != ed25519.PublicKeySize {
			return nil, "", errors.New("identity: invalid Ed25519 key")
		}
		return ed25519.PublicKey(x), kid, nil
	default:
		return nil, "", errors.New("identity: unsupported key type")
	}
}

// jwksCache caches parsed public keys from a JWKS endpoint for one hour and
// rate-limits refreshes for unknown key IDs to at most once every five minutes.
type jwksCache struct {
	mu      sync.Mutex
	keys    map[string]crypto.PublicKey
	fetched time.Time
}

func (c *jwksCache) key(ctx context.Context, jwksURL string, client *http.Client, now time.Time, kid string) (crypto.PublicKey, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	age := now.Sub(c.fetched)
	k, ok := c.keys[kid]
	if c.keys == nil || age > time.Hour || (!ok && age > 5*time.Minute) {
		if err := c.fetchLocked(ctx, jwksURL, client, now); err != nil {
			return nil, err
		}
		k, ok = c.keys[kid]
	}
	if !ok {
		return nil, fmt.Errorf("%w: unknown JWKS key", ErrInvalidToken)
	}
	return k, nil
}

func (c *jwksCache) fetchLocked(ctx context.Context, jwksURL string, client *http.Client, now time.Time) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		return fmt.Errorf("%w: invalid JWKS URL", ErrInvalidToken)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("identity: JWKS fetch failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("identity: JWKS returned %s", resp.Status)
	}
	raw, err := readBoundedIdentityBody(resp.Body, 1<<20)
	if err != nil {
		return errors.New("identity: invalid JWKS")
	}
	var doc struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return errors.New("identity: invalid JWKS")
	}
	keys := make(map[string]crypto.PublicKey, len(doc.Keys))
	for _, entry := range doc.Keys {
		if k, kid, err := parseJWK(entry); err == nil && kid != "" {
			keys[kid] = k
		}
	}
	c.keys, c.fetched = keys, now
	return nil
}

func allowedAsymmetricAlg(alg string) bool {
	switch alg {
	case "RS256", "RS384", "RS512", "ES256", "EdDSA":
		return true
	default:
		return false
	}
}

func verifyJWTCompactSignature(alg string, key crypto.PublicKey, headPart, payloadPart, sigPart string) error {
	sig, err := base64.RawURLEncoding.DecodeString(sigPart)
	if err != nil {
		return fmt.Errorf("%w: malformed JWT signature", ErrInvalidToken)
	}
	input := []byte(headPart + "." + payloadPart)
	invalid := fmt.Errorf("%w: invalid JWT signature", ErrInvalidToken)
	switch alg {
	case "RS256":
		k, ok := key.(*rsa.PublicKey)
		if !ok {
			return invalid
		}
		digest := sha256.Sum256(input)
		if rsa.VerifyPKCS1v15(k, crypto.SHA256, digest[:], sig) != nil {
			return invalid
		}
	case "RS384":
		k, ok := key.(*rsa.PublicKey)
		if !ok {
			return invalid
		}
		digest := sha512.Sum384(input)
		if rsa.VerifyPKCS1v15(k, crypto.SHA384, digest[:], sig) != nil {
			return invalid
		}
	case "RS512":
		k, ok := key.(*rsa.PublicKey)
		if !ok {
			return invalid
		}
		digest := sha512.Sum512(input)
		if rsa.VerifyPKCS1v15(k, crypto.SHA512, digest[:], sig) != nil {
			return invalid
		}
	case "ES256":
		k, ok := key.(*ecdsa.PublicKey)
		if !ok {
			return invalid
		}
		digest := sha256.Sum256(input)
		if len(sig) == 64 {
			if !ecdsa.Verify(k, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
				return invalid
			}
		} else if !ecdsa.VerifyASN1(k, digest[:], sig) {
			return invalid
		}
	case "EdDSA":
		k, ok := key.(ed25519.PublicKey)
		if !ok || !ed25519.Verify(k, input, sig) {
			return invalid
		}
	default:
		return fmt.Errorf("%w: unsupported JWT algorithm %q", ErrInvalidToken, alg)
	}
	return nil
}

func readBoundedIdentityBody(r io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("identity: response body too large")
	}
	return raw, nil
}
