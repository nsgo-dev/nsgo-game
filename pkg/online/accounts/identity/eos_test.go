package identity_test

import (
	"context"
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

	makeToken := func(kid string, priv *rsa.PrivateKey, edit func(map[string]any)) string {
		claims := map[string]any{
			"iss":   identity.DefaultEOSIssuer,
			"sub":   "0002a1b2c3d4e5f60000000000000001",
			"aud":   "dep-live-1",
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
			"iss": identity.DefaultEOSIssuer, "sub": "0002attacker", "aud": "dep-live-1", "pfsid": "sb-live", "exp": now.Add(time.Hour).Unix(),
		})
		return base64.RawURLEncoding.EncodeToString(b)
	}() + "." + strings.Split(good, ".")[2]

	badCases := map[string]string{
		"alg none":            base64.RawURLEncoding.EncodeToString(noneHdr) + "." + payPart + ".sig",
		"alg HS256 confusion": hsIn + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)),
		"wrong issuer":        makeToken("eos-k1", key1, func(c map[string]any) { c["iss"] = "https://evil.example" }),
		"wrong audience":      makeToken("eos-k1", key1, func(c map[string]any) { c["aud"] = "other-dep" }),
		"wrong deployment":    makeToken("eos-k1", key1, func(c map[string]any) { c["pfdid"] = "dep-dev-2" }),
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
