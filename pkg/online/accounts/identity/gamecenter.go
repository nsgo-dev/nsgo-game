package identity

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	defaultGameCenterMaxAge     = 5 * time.Minute
	defaultGameCenterFutureSkew = time.Minute
	defaultGameCenterCacheTTL   = time.Hour
	maxGameCenterCachedCerts    = 64
	maxGameCenterCertBytes      = 1 << 20 // 1 MiB
	defaultIdentityHTTPTimeout  = 10 * time.Second
)

var (
	defaultIdentityHTTPClient           = &http.Client{Timeout: defaultIdentityHTTPTimeout}
	defaultNoRedirectIdentityHTTPClient = &http.Client{
		Timeout: defaultIdentityHTTPTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("redirects are not allowed")
		},
	}
)

// GameCenterCredential is the JSON payload serialized by an iOS/macOS client from
// GKLocalPlayer.fetchItems(forIdentityVerificationSignature:) and passed to
// GameCenter.VerifyIdentity.
type GameCenterCredential struct {
	// PlayerID is the Game Center player identifier (teamPlayerID preferred).
	PlayerID string `json:"playerId"`
	// PublicKeyURL is the Apple-hosted HTTPS URL of the signing X.509 certificate.
	// Only *.apple.com over HTTPS (port 443) is accepted.
	PublicKeyURL string `json:"publicKeyUrl"`
	// Signature is the base64-encoded signature returned by Game Center.
	Signature string `json:"signature"`
	// Salt is the base64-encoded random salt returned by Game Center.
	Salt string `json:"salt"`
	// Timestamp is the Unix timestamp in milliseconds when Game Center signed the payload.
	Timestamp uint64 `json:"timestamp"`
	// BundleID is optional; when present it must equal GameCenter.BundleID.
	BundleID string `json:"bundleId,omitempty"`
}

type cachedGCCert struct {
	cert    *x509.Certificate
	fetched time.Time
}

// GameCenter verifies Apple Game Center public-key identity verification signatures
// (GKLocalPlayer.fetchItems(forIdentityVerificationSignature:)).
//
// It strictly allowlists publicKeyUrl to HTTPS *.apple.com hosts, refuses HTTP redirects,
// caches fetched X.509 certificates with TTL and bounded capacity, checks certificate
// validity windows and optional root pinning, enforces timestamp freshness, reconstructs
// Apple's exact signing payload (playerID || bundleID || big-endian uint64(timestamp) || salt),
// and verifies the RSA or ECDSA signature.
//
// A GameCenter value is safe for concurrent use by multiple goroutines once configured.
type GameCenter struct {
	// BundleID is the Apple bundle identifier of the game (for example "com.example.game"). Required.
	BundleID string
	// Client performs certificate fetches; nil uses a 10-second timeout client.
	// Redirects are always refused regardless of Client.CheckRedirect.
	Client *http.Client
	// Now overrides the current time for timestamp freshness, certificate validity, and cache TTL.
	// Nil uses time.Now.
	Now func() time.Time
	// MaxAge is the maximum age of a Game Center timestamp before it is rejected as expired.
	// Zero defaults to 5 minutes.
	MaxAge time.Duration
	// MaxFutureSkew is the maximum allowed clock skew for timestamps slightly in the future.
	// Zero defaults to 1 minute.
	MaxFutureSkew time.Duration
	// CacheTTL is how long fetched certificates remain cached. Zero defaults to 1 hour.
	CacheTTL time.Duration
	// Roots, when non-nil, requires fetched certificates to chain to one of these trusted roots.
	Roots *x509.CertPool
	// Intermediates holds optional intermediate certificates used when Roots is non-nil.
	Intermediates *x509.CertPool

	mu    sync.Mutex
	certs map[string]cachedGCCert
}

// VerifyIdentity decodes a JSON-encoded GameCenterCredential, verifies its Apple Game Center
// signature, and returns the verified playerID as the stable subject.
func (g *GameCenter) VerifyIdentity(ctx context.Context, credential string) (string, error) {
	if g == nil || strings.TrimSpace(g.BundleID) == "" {
		return "", fmt.Errorf("%w: Game Center BundleID not configured", ErrInvalidToken)
	}
	var cred GameCenterCredential
	dec := json.NewDecoder(strings.NewReader(credential))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cred); err != nil {
		return "", fmt.Errorf("%w: malformed Game Center credential", ErrInvalidToken)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return "", fmt.Errorf("%w: trailing data in Game Center credential", ErrInvalidToken)
	}
	return g.VerifyCredential(ctx, cred)
}

// VerifyCredential verifies a structured GameCenterCredential and returns its playerID.
func (g *GameCenter) VerifyCredential(ctx context.Context, cred GameCenterCredential) (string, error) {
	if g == nil || strings.TrimSpace(g.BundleID) == "" {
		return "", fmt.Errorf("%w: Game Center BundleID not configured", ErrInvalidToken)
	}
	if !validSubject(cred.PlayerID) {
		return "", fmt.Errorf("%w: invalid Game Center playerId", ErrInvalidToken)
	}
	if cred.BundleID != "" && cred.BundleID != g.BundleID {
		return "", fmt.Errorf("%w: Game Center bundleId mismatch", ErrInvalidToken)
	}
	keyURL, err := normalizeApplePublicKeyURL(cred.PublicKeyURL)
	if err != nil {
		return "", err
	}

	now := g.now()
	if cred.Timestamp == 0 || cred.Timestamp > math.MaxInt64 {
		return "", fmt.Errorf("%w: invalid Game Center timestamp", ErrInvalidToken)
	}
	ts := time.UnixMilli(int64(cred.Timestamp)).UTC()
	maxAge := g.MaxAge
	if maxAge <= 0 {
		maxAge = defaultGameCenterMaxAge
	}
	maxSkew := g.MaxFutureSkew
	if maxSkew <= 0 {
		maxSkew = defaultGameCenterFutureSkew
	}
	if now.Sub(ts) > maxAge {
		return "", fmt.Errorf("%w: Game Center signature expired", ErrInvalidToken)
	}
	if ts.Sub(now) > maxSkew {
		return "", fmt.Errorf("%w: Game Center timestamp too far in the future", ErrInvalidToken)
	}

	salt, err := decodeFlexibleBase64(cred.Salt)
	if err != nil || len(salt) == 0 {
		return "", fmt.Errorf("%w: invalid Game Center salt", ErrInvalidToken)
	}
	sig, err := decodeFlexibleBase64(cred.Signature)
	if err != nil || len(sig) == 0 {
		return "", fmt.Errorf("%w: invalid Game Center signature encoding", ErrInvalidToken)
	}

	cert, err := g.certificate(ctx, keyURL, now)
	if err != nil {
		return "", err
	}
	if err := g.validateCert(cert, now); err != nil {
		return "", err
	}

	payload := buildGameCenterPayload(cred.PlayerID, g.BundleID, cred.Timestamp, salt)
	if err := verifyGameCenterSignature(cert.PublicKey, payload, sig); err != nil {
		return "", err
	}
	return cred.PlayerID, nil
}

// buildGameCenterPayload constructs Apple's exact Game Center identity verification buffer:
// playerID (UTF-8) || bundleID (UTF-8) || timestamp (big-endian uint64) || salt (raw bytes).
func buildGameCenterPayload(playerID, bundleID string, timestamp uint64, salt []byte) []byte {
	payload := make([]byte, 0, len(playerID)+len(bundleID)+8+len(salt))
	payload = append(payload, playerID...)
	payload = append(payload, bundleID...)
	var tsBuf [8]byte
	binary.BigEndian.PutUint64(tsBuf[:], timestamp)
	payload = append(payload, tsBuf[:]...)
	payload = append(payload, salt...)
	return payload
}

func verifyGameCenterSignature(pub crypto.PublicKey, payload, sig []byte) error {
	switch k := pub.(type) {
	case *rsa.PublicKey:
		if k.N == nil || k.N.BitLen() < 2048 {
			return fmt.Errorf("%w: Game Center RSA key too small", ErrInvalidToken)
		}
		digest := sha256.Sum256(payload)
		if err := rsa.VerifyPKCS1v15(k, crypto.SHA256, digest[:], sig); err != nil {
			return fmt.Errorf("%w: invalid Game Center RSA signature", ErrInvalidToken)
		}
		return nil
	case *ecdsa.PublicKey:
		switch k.Curve {
		case elliptic.P256():
			digest := sha256.Sum256(payload)
			if !ecdsa.VerifyASN1(k, digest[:], sig) {
				return fmt.Errorf("%w: invalid Game Center ECDSA signature", ErrInvalidToken)
			}
			return nil
		case elliptic.P384():
			digest := sha512.Sum384(payload)
			if !ecdsa.VerifyASN1(k, digest[:], sig) {
				return fmt.Errorf("%w: invalid Game Center ECDSA signature", ErrInvalidToken)
			}
			return nil
		default:
			return fmt.Errorf("%w: unsupported Game Center ECDSA curve", ErrInvalidToken)
		}
	default:
		return fmt.Errorf("%w: unsupported Game Center public key type", ErrInvalidToken)
	}
}

// normalizeApplePublicKeyURL enforces a strict SSRF allowlist: HTTPS only, no userinfo,
// no query string or fragment, default port 443 only, valid hostname strictly under *.apple.com
// (no IP addresses), and returns a canonicalized lowercase-host URL suitable as a cache key.
func normalizeApplePublicKeyURL(rawURL string) (string, error) {
	if strings.TrimSpace(rawURL) == "" || strings.ContainsAny(rawURL, " \t\r\n?#") {
		return "", fmt.Errorf("%w: invalid Game Center publicKeyUrl", ErrInvalidToken)
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("%w: invalid Game Center publicKeyUrl", ErrInvalidToken)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", fmt.Errorf("%w: Game Center publicKeyUrl must use https", ErrInvalidToken)
	}
	if p := u.Port(); p != "" && p != "443" {
		return "", fmt.Errorf("%w: Game Center publicKeyUrl port not allowed", ErrInvalidToken)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || net.ParseIP(host) != nil {
		return "", fmt.Errorf("%w: Game Center publicKeyUrl host not allowed", ErrInvalidToken)
	}
	if !strings.HasSuffix(host, ".apple.com") || len(host) <= len(".apple.com") {
		return "", fmt.Errorf("%w: Game Center publicKeyUrl host not under *.apple.com", ErrInvalidToken)
	}
	if strings.HasPrefix(host, ".") || strings.Contains(host, "..") {
		return "", fmt.Errorf("%w: invalid Game Center publicKeyUrl host", ErrInvalidToken)
	}
	for i := range len(host) {
		c := host[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '.') {
			return "", fmt.Errorf("%w: invalid character in Game Center publicKeyUrl host", ErrInvalidToken)
		}
	}
	u.Scheme = "https"
	u.Host = host
	return u.String(), nil
}

func (g *GameCenter) certificate(ctx context.Context, keyURL string, now time.Time) (*x509.Certificate, error) {
	ttl := g.CacheTTL
	if ttl <= 0 {
		ttl = defaultGameCenterCacheTTL
	}

	g.mu.Lock()
	if g.certs != nil {
		if entry, ok := g.certs[keyURL]; ok && now.Sub(entry.fetched) < ttl {
			g.mu.Unlock()
			return entry.cert, nil
		}
	}
	g.mu.Unlock()

	cert, err := g.fetchCertificate(ctx, keyURL)
	if err != nil {
		return nil, err
	}

	g.mu.Lock()
	if g.certs == nil {
		g.certs = make(map[string]cachedGCCert)
	}
	if len(g.certs) >= maxGameCenterCachedCerts {
		for k, entry := range g.certs {
			if now.Sub(entry.fetched) >= ttl {
				delete(g.certs, k)
			}
		}
		if len(g.certs) >= maxGameCenterCachedCerts {
			var oldestKey string
			var oldestTime time.Time
			for k, entry := range g.certs {
				if oldestKey == "" || entry.fetched.Before(oldestTime) {
					oldestKey = k
					oldestTime = entry.fetched
				}
			}
			delete(g.certs, oldestKey)
		}
	}
	g.certs[keyURL] = cachedGCCert{cert: cert, fetched: now}
	g.mu.Unlock()

	return cert, nil
}

func (g *GameCenter) fetchCertificate(ctx context.Context, keyURL string) (*x509.Certificate, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, keyURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build Game Center cert request", ErrInvalidToken)
	}

	// Reuse the package-level no-redirect client by default, or shallow-copy the
	// caller's client so we keep any injected Transport/Timeout while unconditionally
	// blocking redirects that could escape the *.apple.com allowlist.
	hc := defaultNoRedirectIdentityHTTPClient
	if g.Client != nil {
		cp := *g.Client
		cp.CheckRedirect = func(*http.Request, []*http.Request) error {
			return errors.New("redirects are not allowed")
		}
		hc = &cp
	}

	resp, err := hc.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%w: fetch Game Center certificate failed", ErrInvalidToken)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: Game Center certificate HTTP %d", ErrInvalidToken, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxGameCenterCertBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxGameCenterCertBytes {
		return nil, fmt.Errorf("%w: invalid Game Center certificate response", ErrInvalidToken)
	}
	if bytes.Contains(raw, []byte("-----BEGIN ")) {
		block, _ := pem.Decode(raw)
		if block == nil || block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("%w: invalid Game Center PEM certificate", ErrInvalidToken)
		}
		raw = block.Bytes
	}
	cert, err := x509.ParseCertificate(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: parse Game Center certificate", ErrInvalidToken)
	}
	return cert, nil
}

func (g *GameCenter) validateCert(cert *x509.Certificate, now time.Time) error {
	if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
		return fmt.Errorf("%w: Game Center certificate not valid at current time", ErrInvalidToken)
	}
	switch k := cert.PublicKey.(type) {
	case *rsa.PublicKey:
		if k.N == nil || k.N.BitLen() < 2048 {
			return fmt.Errorf("%w: Game Center certificate RSA key too small", ErrInvalidToken)
		}
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() && k.Curve != elliptic.P384() {
			return fmt.Errorf("%w: Game Center certificate ECDSA curve unsupported", ErrInvalidToken)
		}
	default:
		return fmt.Errorf("%w: Game Center certificate key type unsupported", ErrInvalidToken)
	}
	if g.Roots != nil {
		if _, err := cert.Verify(x509.VerifyOptions{
			Roots:         g.Roots,
			Intermediates: g.Intermediates,
			CurrentTime:   now,
			KeyUsages:     []x509.ExtKeyUsage{x509.ExtKeyUsageAny},
		}); err != nil {
			return fmt.Errorf("%w: Game Center certificate chain verification failed", ErrInvalidToken)
		}
	}
	return nil
}

func (g *GameCenter) now() time.Time {
	if g.Now != nil {
		return g.Now().UTC()
	}
	return time.Now().UTC()
}

func decodeFlexibleBase64(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

func validSubject(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\r\n") && utf8.ValidString(s)
}
