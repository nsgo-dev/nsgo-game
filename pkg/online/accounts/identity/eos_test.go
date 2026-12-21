package identity_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/identity"
)

func TestEOSConnectVerifyAndSecurityGuards(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	key1, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	key2, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	published := []any{testRSAJWK("eos-k1", &key1.PublicKey)}
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": published})
	}))
	defer srv.Close()

	if identity.DefaultEOSIssuer != "https://api.epicgames.dev/auth/v1/oauth" {
		t.Fatalf("DefaultEOSIssuer = %q", identity.DefaultEOSIssuer)
	}
	if identity.DefaultEOSJWKSURL != "https://api.epicgames.dev/auth/v1/oauth/jwks" {
		t.Fatalf("DefaultEOSJWKSURL = %q", identity.DefaultEOSJWKSURL)
	}

	makeToken := func(kid string, priv *rsa.PrivateKey, edit func(map[string]any)) string {
		claims := map[string]any{
			"iss":   identity.DefaultEOSIssuer,
			"sub":   "0002a1b2c3d4e5f60000000000000001",
			"aud":   "xyza7891clientid",
			"exp":   now.Add(time.Hour).Unix(),
			"iat":   now.Unix(),
			"appid": "app-1",
			"pfpid": "prod-1",
			"pfsid": "sb-live",
			"pfdid": "dep-live-1",
			"act": map[string]any{
				"plt":  "steam",
				"eaid": "76561198000000001",
				"eat":  "steam",
				"dn":   "EpicHero",
			},
		}
		if edit != nil {
			edit(claims)
		}
		return signTestRS256(t, priv, map[string]any{"alg": "RS256", "kid": kid}, claims)
	}

	eos := &identity.EOSConnect{
		DeploymentID: "dep-live-1",
		ClientIDs:    []string{"xyza7891clientid"},
		SandboxID:    "sb-live",
		JWKSURL:      srv.URL,
		Client:       srv.Client(),
		Now:          func() time.Time { return now },
	}

	good := makeToken("eos-k1", key1, nil)
	claims, err := eos.VerifyClaims(context.Background(), good)
	if err != nil {
		t.Fatalf("VerifyClaims: %v", err)
	}
	if claims.ProductUserID != "0002a1b2c3d4e5f60000000000000001" || claims.DeploymentID != "dep-live-1" || claims.SandboxID != "sb-live" || claims.ApplicationID != "app-1" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if claims.Account == nil || claims.Account.Platform != "steam" || claims.Account.ExternalAccountID != "76561198000000001" || claims.Account.DisplayName != "EpicHero" {
		t.Fatalf("unexpected account claim: %+v", claims.Account)
	}
	if sub, err := eos.VerifyIdentity(context.Background(), good); err != nil || sub != claims.ProductUserID {
		t.Fatalf("VerifyIdentity = %q, %v", sub, err)
	}

	// Algorithm confusion attacks (alg=none and alg=HS256 signed with RSA modulus).
	noneHdr, _ := json.Marshal(map[string]any{"alg": "none", "kid": "eos-k1"})
	hsHdr, _ := json.Marshal(map[string]any{"alg": "HS256", "kid": "eos-k1"})
	payPart := strings.Split(good, ".")[1]
	hsIn := base64.RawURLEncoding.EncodeToString(hsHdr) + "." + payPart
	mac := hmac.New(sha256.New, key1.PublicKey.N.Bytes())
	mac.Write([]byte(hsIn))

	tampered := strings.Split(good, ".")[0] + "." + func() string {
		b, _ := json.Marshal(map[string]any{
			"iss": identity.DefaultEOSIssuer, "sub": "0002attacker", "aud": "xyza7891clientid", "pfdid": "dep-live-1", "pfsid": "sb-live", "exp": now.Add(time.Hour).Unix(),
		})
		return base64.RawURLEncoding.EncodeToString(b)
	}() + "." + strings.Split(good, ".")[2]

	badCases := map[string]string{
		"alg none":            base64.RawURLEncoding.EncodeToString(noneHdr) + "." + payPart + ".sig",
		"alg HS256 confusion": hsIn + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)),
		"wrong issuer":        makeToken("eos-k1", key1, func(c map[string]any) { c["iss"] = "https://evil.example" }),
		"wrong audience":      makeToken("eos-k1", key1, func(c map[string]any) { c["aud"] = "other-client" }),
		"aud equals dep only": makeToken("eos-k1", key1, func(c map[string]any) { c["aud"] = "dep-live-1" }),
		"wrong deployment":    makeToken("eos-k1", key1, func(c map[string]any) { c["pfdid"] = "dep-dev-2" }),
		"missing deployment":  makeToken("eos-k1", key1, func(c map[string]any) { delete(c, "pfdid") }),
		"empty deployment":    makeToken("eos-k1", key1, func(c map[string]any) { c["pfdid"] = "" }),
		"wrong sandbox":       makeToken("eos-k1", key1, func(c map[string]any) { c["pfsid"] = "sb-dev" }),
		"expired":             makeToken("eos-k1", key1, func(c map[string]any) { c["exp"] = now.Add(-time.Minute).Unix() }),
		"not yet valid":       makeToken("eos-k1", key1, func(c map[string]any) { c["nbf"] = now.Add(time.Minute).Unix() }),
		"empty sub":           makeToken("eos-k1", key1, func(c map[string]any) { c["sub"] = "" }),
		"wrong key":           makeToken("eos-k1", key2, nil),
		"tampered payload":    tampered,
		"malformed":           "not.a.valid.jwt.token",
	}
	for name, tok := range badCases {
		if _, err := eos.VerifyIdentity(context.Background(), tok); !errors.Is(err, identity.ErrInvalidToken) {
			t.Errorf("%s: err = %v, want ErrInvalidToken", name, err)
		}
	}

	// DeploymentID-only mode validates pfdid without rejecting aud=<clientId>, and still rejects missing pfdid.
	depOnly := &identity.EOSConnect{
		DeploymentID: "dep-live-1",
		JWKSURL:      srv.URL,
		Client:       srv.Client(),
		Now:          func() time.Time { return now },
	}
	if sub, err := depOnly.VerifyIdentity(context.Background(), good); err != nil || sub != "0002a1b2c3d4e5f60000000000000001" {
		t.Fatalf("DeploymentID-only valid token = %q, %v", sub, err)
	}
	missingDepTok := makeToken("eos-k1", key1, func(c map[string]any) { delete(c, "pfdid") })
	if _, err := depOnly.VerifyIdentity(context.Background(), missingDepTok); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("DeploymentID-only missing pfdid: err = %v, want ErrInvalidToken", err)
	}

	// Key rotation refreshes JWKS after 5 minutes.
	published = []any{testRSAJWK("eos-k1", &key1.PublicKey), testRSAJWK("eos-k2", &key2.PublicKey)}
	rotated := makeToken("eos-k2", key2, nil)
	if _, err := eos.VerifyIdentity(context.Background(), rotated); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("unknown key before cooldown: err = %v", err)
	}
	now = now.Add(6 * time.Minute)
	before := fetches.Load()
	if sub, err := eos.VerifyIdentity(context.Background(), rotated); err != nil || sub != "0002a1b2c3d4e5f60000000000000001" {
		t.Fatalf("rotated key = %q, %v", sub, err)
	}
	if fetches.Load() != before+1 {
		t.Fatalf("fetches = %d, want %d", fetches.Load(), before+1)
	}
}

func TestEOSConnectES256AndEdDSA(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	edPub, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	uncompressed, err := ecKey.PublicKey.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	xBytes := uncompressed[1:33]
	yBytes := uncompressed[33:65]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []any{
				map[string]any{
					"kid": "ec-1",
					"kty": "EC",
					"crv": "P-256",
					"x":   base64.RawURLEncoding.EncodeToString(xBytes),
					"y":   base64.RawURLEncoding.EncodeToString(yBytes),
				},
				map[string]any{
					"kid": "ed-1",
					"kty": "OKP",
					"crv": "Ed25519",
					"x":   base64.RawURLEncoding.EncodeToString(edPub),
				},
			},
		})
	}))
	defer srv.Close()

	eos := &identity.EOSConnect{
		DeploymentID: "dep-live-1",
		ClientIDs:    []string{"client-1"},
		JWKSURL:      srv.URL,
		Client:       srv.Client(),
		Now:          func() time.Time { return now },
	}

	claims := map[string]any{
		"iss":   identity.DefaultEOSIssuer,
		"sub":   "0002ec-ed-user",
		"aud":   "client-1",
		"pfdid": "dep-live-1",
		"exp":   now.Add(time.Hour).Unix(),
	}
	cb, _ := json.Marshal(claims)

	// ES256 (raw 64-byte r||s JWS signature).
	ecHdr, _ := json.Marshal(map[string]any{"alg": "ES256", "kid": "ec-1"})
	ecIn := base64.RawURLEncoding.EncodeToString(ecHdr) + "." + base64.RawURLEncoding.EncodeToString(cb)
	ecDigest := sha256.Sum256([]byte(ecIn))
	rVal, sVal, err := ecdsa.Sign(rand.Reader, ecKey, ecDigest[:])
	if err != nil {
		t.Fatal(err)
	}
	var rawSig [64]byte
	rVal.FillBytes(rawSig[:32])
	sVal.FillBytes(rawSig[32:])
	esTok := ecIn + "." + base64.RawURLEncoding.EncodeToString(rawSig[:])
	if sub, err := eos.VerifyIdentity(context.Background(), esTok); err != nil || sub != "0002ec-ed-user" {
		t.Fatalf("ES256 VerifyIdentity = %q, %v", sub, err)
	}

	// EdDSA (Ed25519).
	edHdr, _ := json.Marshal(map[string]any{"alg": "EdDSA", "kid": "ed-1"})
	edIn := base64.RawURLEncoding.EncodeToString(edHdr) + "." + base64.RawURLEncoding.EncodeToString(cb)
	edSig := ed25519.Sign(edPriv, []byte(edIn))
	edTok := edIn + "." + base64.RawURLEncoding.EncodeToString(edSig)
	if sub, err := eos.VerifyIdentity(context.Background(), edTok); err != nil || sub != "0002ec-ed-user" {
		t.Fatalf("EdDSA VerifyIdentity = %q, %v", sub, err)
	}
}
