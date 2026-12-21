package identity_test

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/identity"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func makeTestCertDER(t *testing.T, pub any, signer crypto.Signer, notBefore, notAfter time.Time, parent *x509.Certificate) ([]byte, *x509.Certificate) {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Game Center Test"},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	issuer := tmpl
	if parent != nil {
		issuer = parent
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, issuer, pub, signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return der, cert
}

func makeGameCenterPayload(playerID, bundleID string, ts uint64, salt []byte) []byte {
	var buf bytes.Buffer
	buf.WriteString(playerID)
	buf.WriteString(bundleID)
	var tsBytes [8]byte
	binary.BigEndian.PutUint64(tsBytes[:], ts)
	buf.Write(tsBytes[:])
	buf.Write(salt)
	return buf.Bytes()
}

func TestGameCenterVerifyRSAAndECDSAWithCaching(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	rsaCertDER, _ := makeTestCertDER(t, &rsaKey.PublicKey, rsaKey, now.Add(-time.Hour), now.Add(24*time.Hour), nil)

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecCertDER, _ := makeTestCertDER(t, &ecKey.PublicKey, ecKey, now.Add(-time.Hour), now.Add(24*time.Hour), nil)

	var fetches atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			fetches.Add(1)
			var body []byte
			switch r.URL.Path {
			case "/public-key/gc-rsa.cer":
				body = rsaCertDER
			case "/public-key/gc-ec.cer":
				body = ecCertDER
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(bytes.NewReader(nil)), Request: r}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
		}),
	}

	gc := &identity.GameCenter{
		BundleID: "com.example.game",
		Client:   client,
		Now:      func() time.Time { return now },
	}

	// Sign with RSA-2048 SHA-256.
	salt := []byte("random-salt-1")
	ts := uint64(now.Add(-30 * time.Second).UnixMilli())
	payload := makeGameCenterPayload("T:player-1", "com.example.game", ts, salt)
	digest := sha256.Sum256(payload)
	rsaSig, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	credJSON, _ := json.Marshal(identity.GameCenterCredential{
		PlayerID:     "T:player-1",
		PublicKeyURL: "https://static.gc.apple.com/public-key/gc-rsa.cer",
		Signature:    base64.StdEncoding.EncodeToString(rsaSig),
		Salt:         base64.StdEncoding.EncodeToString(salt),
		Timestamp:    ts,
		BundleID:     "com.example.game",
	})

	sub, err := gc.VerifyIdentity(context.Background(), string(credJSON))
	if err != nil || sub != "T:player-1" {
		t.Fatalf("RSA VerifyIdentity = %q, %v", sub, err)
	}
	// Second verification with uppercase host and explicit :443 hits the same normalized cache entry.
	normCredJSON, _ := json.Marshal(identity.GameCenterCredential{
		PlayerID:     "T:player-1",
		PublicKeyURL: "https://STATIC.GC.APPLE.COM:443/public-key/gc-rsa.cer",
		Signature:    base64.StdEncoding.EncodeToString(rsaSig),
		Salt:         base64.StdEncoding.EncodeToString(salt),
		Timestamp:    ts,
		BundleID:     "com.example.game",
	})
	if sub, err := gc.VerifyIdentity(context.Background(), string(normCredJSON)); err != nil || sub != "T:player-1" {
		t.Fatalf("cached normalized RSA VerifyIdentity = %q, %v", sub, err)
	}
	if fetches.Load() != 1 {
		t.Fatalf("cert fetches = %d, want 1", fetches.Load())
	}

	// Sign with ECDSA P-256 SHA-256 (ASN.1 DER).
	ecSig, err := ecdsa.SignASN1(rand.Reader, ecKey, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	ecCredJSON, _ := json.Marshal(identity.GameCenterCredential{
		PlayerID:     "T:player-1",
		PublicKeyURL: "https://static.gc.apple.com/public-key/gc-ec.cer",
		Signature:    base64.StdEncoding.EncodeToString(ecSig),
		Salt:         base64.StdEncoding.EncodeToString(salt),
		Timestamp:    ts,
	})
	if sub, err := gc.VerifyIdentity(context.Background(), string(ecCredJSON)); err != nil || sub != "T:player-1" {
		t.Fatalf("ECDSA VerifyIdentity = %q, %v", sub, err)
	}
}

func TestGameCenterSSRFGuardsAndFailureCases(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	validDER, _ := makeTestCertDER(t, &rsaKey.PublicKey, rsaKey, now.Add(-time.Hour), now.Add(time.Hour), nil)
	expiredDER, _ := makeTestCertDER(t, &rsaKey.PublicKey, rsaKey, now.Add(-48*time.Hour), now.Add(-24*time.Hour), nil)

	var disallowedRequests atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "static.gc.apple.com" {
				disallowedRequests.Add(1)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(validDER)), Request: r}, nil
			}
			switch r.URL.Path {
			case "/redirect":
				hdr := make(http.Header)
				hdr.Set("Location", "https://evil.example/cert.cer")
				return &http.Response{StatusCode: http.StatusFound, Header: hdr, Body: io.NopCloser(bytes.NewReader(nil)), Request: r}, nil
			case "/expired.cer":
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(expiredDER)), Request: r}, nil
			default:
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(validDER)), Request: r}, nil
			}
		}),
	}

	gc := &identity.GameCenter{
		BundleID: "com.example.game",
		Client:   client,
		Now:      func() time.Time { return now },
	}

	sign := func(playerID, bundleID, keyURL string, ts uint64, salt []byte) identity.GameCenterCredential {
		p := makeGameCenterPayload(playerID, bundleID, ts, salt)
		d := sha256.Sum256(p)
		sig, err := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, d[:])
		if err != nil {
			t.Fatal(err)
		}
		return identity.GameCenterCredential{
			PlayerID:     playerID,
			PublicKeyURL: keyURL,
			Signature:    base64.StdEncoding.EncodeToString(sig),
			Salt:         base64.StdEncoding.EncodeToString(salt),
			Timestamp:    ts,
		}
	}

	salt := []byte("salt-bytes")
	ts := uint64(now.UnixMilli())

	// SSRF URLs must be blocked BEFORE any outbound request is made.
	ssrfURLs := []string{
		"http://static.gc.apple.com/cert.cer",
		"https://evil.example/cert.cer",
		"https://evilapple.com/cert.cer",
		"https://apple.com.evil.example/cert.cer",
		"https://apple.com/cert.cer",
		"https://127.0.0.1/cert.cer",
		"https://169.254.169.254/latest/meta-data/",
		"https://static.gc.apple.com:8443/cert.cer",
		"https://user:pass@static.gc.apple.com/cert.cer",
		"https://static.gc.apple.com/cert.cer?cachebust=1",
		"https://static.gc.apple.com/cert.cer?",
		"https://static.gc.apple.com/cert.cer#frag",
		"file:///etc/passwd",
	}
	for _, u := range ssrfURLs {
		cred := sign("T:p1", "com.example.game", u, ts, salt)
		if _, err := gc.VerifyCredential(context.Background(), cred); !errors.Is(err, identity.ErrInvalidToken) {
			t.Errorf("SSRF URL %q: err = %v, want ErrInvalidToken", u, err)
		}
	}
	if disallowedRequests.Load() != 0 {
		t.Fatalf("SSRF guard allowed %d outbound requests to disallowed hosts", disallowedRequests.Load())
	}

	// Redirect from *.apple.com to another host must be refused.
	if _, err := gc.VerifyCredential(context.Background(), sign("T:p1", "com.example.game", "https://static.gc.apple.com/redirect", ts, salt)); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("redirect: err = %v, want ErrInvalidToken", err)
	}
	if disallowedRequests.Load() != 0 {
		t.Fatalf("redirect followed to disallowed host (%d requests)", disallowedRequests.Load())
	}

	// Expired cert, expired timestamp, future timestamp, tampered playerID, wrong bundleID, tampered salt.
	tamperedPlayer := sign("T:p1", "com.example.game", "https://static.gc.apple.com/valid.cer", ts, salt)
	tamperedPlayer.PlayerID = "T:admin"

	tamperedSalt := sign("T:p1", "com.example.game", "https://static.gc.apple.com/valid.cer", ts, salt)
	tamperedSalt.Salt = base64.StdEncoding.EncodeToString([]byte("other-salt"))

	wrongBundle := sign("T:p1", "com.other.game", "https://static.gc.apple.com/valid.cer", ts, salt)

	cases := map[string]identity.GameCenterCredential{
		"expired cert":      sign("T:p1", "com.example.game", "https://static.gc.apple.com/expired.cer", ts, salt),
		"expired timestamp": sign("T:p1", "com.example.game", "https://static.gc.apple.com/valid.cer", uint64(now.Add(-10*time.Minute).UnixMilli()), salt),
		"future timestamp":  sign("T:p1", "com.example.game", "https://static.gc.apple.com/valid.cer", uint64(now.Add(10*time.Minute).UnixMilli()), salt),
		"tampered playerId": tamperedPlayer,
		"tampered salt":     tamperedSalt,
		"wrong bundleId":    wrongBundle,
	}
	for name, cred := range cases {
		if _, err := gc.VerifyCredential(context.Background(), cred); !errors.Is(err, identity.ErrInvalidToken) {
			t.Errorf("%s: err = %v, want ErrInvalidToken", name, err)
		}
	}
}

func TestGameCenterRootsPEMECDSAP384AndCacheEviction(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	// Build Root CA -> Intermediate CA -> P-384 Leaf cert chain, plus an untrusted root.
	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	rootTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(10),
		Subject:               pkix.Name{CommonName: "Test Apple Root"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(48 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	rootCert, err := x509.ParseCertificate(rootDER)
	if err != nil {
		t.Fatal(err)
	}

	interKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	interTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(11),
		Subject:               pkix.Name{CommonName: "Test Apple Intermediate"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(48 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	interDER, err := x509.CreateCertificate(rand.Reader, interTmpl, rootCert, &interKey.PublicKey, rootKey)
	if err != nil {
		t.Fatal(err)
	}
	interCert, err := x509.ParseCertificate(interDER)
	if err != nil {
		t.Fatal(err)
	}

	p384Key, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafDER, _ := makeTestCertDER(t, &p384Key.PublicKey, interKey, now.Add(-time.Hour), now.Add(24*time.Hour), interCert)
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	badPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: leafDER})

	untrustedRootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	untrustedDER, _ := makeTestCertDER(t, &p384Key.PublicKey, untrustedRootKey, now.Add(-time.Hour), now.Add(24*time.Hour), nil)

	var fetches atomic.Int32
	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			fetches.Add(1)
			switch r.URL.Path {
			case "/pem-p384.cer":
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(leafPEM)), Request: r}, nil
			case "/bad-pem.cer":
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(badPEM)), Request: r}, nil
			case "/untrusted.cer":
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(untrustedDER)), Request: r}, nil
			default:
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(leafDER)), Request: r}, nil
			}
		}),
	}

	roots := x509.NewCertPool()
	roots.AddCert(rootCert)
	inters := x509.NewCertPool()
	inters.AddCert(interCert)

	curNow := now
	gc := &identity.GameCenter{
		BundleID:      "com.example.game",
		Client:        client,
		Now:           func() time.Time { return curNow },
		Roots:         roots,
		Intermediates: inters,
	}

	signP384 := func(keyURL string) identity.GameCenterCredential {
		salt := []byte("p384-salt")
		ts := uint64(curNow.UnixMilli())
		payload := makeGameCenterPayload("T:p384-player", "com.example.game", ts, salt)
		digest := sha512.Sum384(payload)
		sig, err := ecdsa.SignASN1(rand.Reader, p384Key, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return identity.GameCenterCredential{
			PlayerID:     "T:p384-player",
			PublicKeyURL: keyURL,
			Signature:    base64.StdEncoding.EncodeToString(sig),
			Salt:         base64.StdEncoding.EncodeToString(salt),
			Timestamp:    ts,
		}
	}

	// Valid PEM + P-384 + Root/Intermediate chain passes.
	if sub, err := gc.VerifyCredential(context.Background(), signP384("https://static.gc.apple.com/pem-p384.cer")); err != nil || sub != "T:p384-player" {
		t.Fatalf("PEM P-384 chained cert = %q, %v", sub, err)
	}
	// Non-CERTIFICATE PEM block is rejected.
	if _, err := gc.VerifyCredential(context.Background(), signP384("https://static.gc.apple.com/bad-pem.cer")); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("non-CERTIFICATE PEM: err = %v, want ErrInvalidToken", err)
	}
	// Untrusted root is rejected.
	if _, err := gc.VerifyCredential(context.Background(), signP384("https://static.gc.apple.com/untrusted.cer")); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("untrusted root: err = %v, want ErrInvalidToken", err)
	}

	// 64-entry cache eviction: fill 64 distinct URLs (starting from 0, oldest is /evict-0.cer), then add /evict-64.cer.
	fetches.Store(0)
	evictGC := &identity.GameCenter{
		BundleID:      "com.example.game",
		Client:        client,
		Now:           func() time.Time { return curNow },
		Roots:         roots,
		Intermediates: inters,
	}
	for i := range 65 {
		curNow = curNow.Add(time.Millisecond)
		u := fmt.Sprintf("https://static.gc.apple.com/evict-%d.cer", i)
		if _, err := evictGC.VerifyCredential(context.Background(), signP384(u)); err != nil {
			t.Fatalf("evict[%d]: %v", i, err)
		}
	}
	if fetches.Load() != 65 {
		t.Fatalf("initial fetches = %d, want 65", fetches.Load())
	}
	// Entry 64 is still cached (no new fetch).
	if _, err := evictGC.VerifyCredential(context.Background(), signP384("https://static.gc.apple.com/evict-64.cer")); err != nil {
		t.Fatalf("cached evict-64: %v", err)
	}
	if fetches.Load() != 65 {
		t.Fatalf("after cached evict-64 fetches = %d, want 65", fetches.Load())
	}
	// Entry 0 was evicted when entry 64 was inserted, so fetching it triggers a new HTTP request.
	if _, err := evictGC.VerifyCredential(context.Background(), signP384("https://static.gc.apple.com/evict-0.cer")); err != nil {
		t.Fatalf("refetch evict-0: %v", err)
	}
	if fetches.Load() != 66 {
		t.Fatalf("after evicted evict-0 fetches = %d, want 66", fetches.Load())
	}
}
