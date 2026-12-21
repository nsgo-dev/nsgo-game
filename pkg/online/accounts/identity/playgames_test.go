package identity_test

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/identity"
)

func signTestRS256(t *testing.T, priv *rsa.PrivateKey, hdr, claims map[string]any) string {
	t.Helper()
	hb, _ := json.Marshal(hdr)
	cb, _ := json.Marshal(claims)
	in := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(cb)
	d := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, d[:])
	if err != nil {
		t.Fatal(err)
	}
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func testRSAJWK(kid string, pub *rsa.PublicKey) map[string]any {
	return map[string]any{
		"kid": kid,
		"kty": "RSA",
		"alg": "RS256",
		"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
		"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
	}
}

func TestPlayGamesAuthCodeIDTokenAndAccessToken(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	makeIDToken := func(aud, iss string, exp time.Time) string {
		return signTestRS256(t, priv,
			map[string]any{"alg": "RS256", "kid": "g1"},
			map[string]any{
				"iss":            iss,
				"sub":            "google-sub-42",
				"aud":            aud,
				"exp":            exp.Unix(),
				"email":          "player@example.com",
				"email_verified": true,
			},
		)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jwks":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{testRSAJWK("g1", &priv.PublicKey)}})
		case "/token":
			_ = r.ParseForm()
			if r.FormValue("client_id") != "client-1.apps.googleusercontent.com" || r.FormValue("client_secret") != "cs-demo" {
				http.Error(w, "bad client", http.StatusUnauthorized)
				return
			}
			switch r.FormValue("code") {
			case "good-code":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token": "acc-ok",
					"id_token":     makeIDToken("client-1.apps.googleusercontent.com", "https://accounts.google.com", now.Add(time.Hour)),
				})
			case "wrong-aud-code":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token": "acc-ok",
					"id_token":     makeIDToken("other-client", "https://accounts.google.com", now.Add(time.Hour)),
				})
			default:
				http.Error(w, "invalid_grant", http.StatusBadRequest)
			}
		case "/tokeninfo":
			_ = r.ParseForm()
			switch r.FormValue("access_token") {
			case "acc-ok":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"aud":        "client-1.apps.googleusercontent.com",
					"sub":        "google-sub-42",
					"expires_in": 3599, // numeric expires_in must decode cleanly
				})
			case "acc-wrong-app":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"aud": "different-app-client-id",
					"sub": "google-sub-42",
				})
			default:
				http.Error(w, "invalid_token", http.StatusBadRequest)
			}
		case "/players/me":
			if r.Header.Get("Authorization") != "Bearer acc-ok" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"playerId":    "g01234567890123456789",
				"displayName": "HeroOne",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	pg := &identity.PlayGames{
		ClientID:     "client-1.apps.googleusercontent.com",
		ClientSecret: "cs-demo",
		TokenURL:     srv.URL + "/token",
		PlayersURL:   srv.URL + "/players/me",
		TokenInfoURL: srv.URL + "/tokeninfo",
		JWKSURL:      srv.URL + "/jwks",
		Client:       srv.Client(),
		Now:          func() time.Time { return now },
	}

	// 1. Raw auth code -> exchanges code, verifies ID token, fetches Play Games playerId.
	player, err := pg.VerifyPlayer(context.Background(), "good-code")
	if err != nil {
		t.Fatalf("auth code VerifyPlayer: %v", err)
	}
	if player.PlayerID != "g01234567890123456789" || player.Subject != "google-sub-42" || player.DisplayName != "HeroOne" || !player.EmailVerified {
		t.Fatalf("unexpected player: %+v", player)
	}
	if sub, err := pg.VerifyIdentity(context.Background(), "good-code"); err != nil || sub != "g01234567890123456789" {
		t.Fatalf("auth code VerifyIdentity = %q, %v", sub, err)
	}

	// 2. Auth code returning an ID token with wrong audience is rejected.
	if _, err := pg.VerifyIdentity(context.Background(), "wrong-aud-code"); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("wrong aud from code: err=%v, want ErrInvalidToken", err)
	}

	// 3. Invalid auth code redacts credential and client secret.
	_, err = pg.VerifyIdentity(context.Background(), "bad-secret-code")
	if !errors.Is(err, identity.ErrInvalidToken) || strings.Contains(err.Error(), "bad-secret-code") || strings.Contains(err.Error(), "cs-demo") {
		t.Fatalf("bad code err=%v", err)
	}

	// 4. Raw Google ID token JWT (and accounts.google.com issuer without scheme).
	idTok := makeIDToken("client-1.apps.googleusercontent.com", "accounts.google.com", now.Add(time.Hour))
	if sub, err := pg.VerifyIdentity(context.Background(), idTok); err != nil || sub != "google-sub-42" {
		t.Fatalf("raw ID token = %q, %v", sub, err)
	}

	// 5. JSON PlayGamesCredential with accessToken verifies audience via tokeninfo first.
	accCred, _ := json.Marshal(identity.PlayGamesCredential{AccessToken: "acc-ok"})
	if sub, err := pg.VerifyIdentity(context.Background(), string(accCred)); err != nil || sub != "g01234567890123456789" {
		t.Fatalf("access token = %q, %v", sub, err)
	}
	wrongAppCred, _ := json.Marshal(identity.PlayGamesCredential{AccessToken: "acc-wrong-app"})
	if _, err := pg.VerifyIdentity(context.Background(), string(wrongAppCred)); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("cross-app access token: err=%v, want ErrInvalidToken", err)
	}

	// 6. Reject expired, wrong-issuer, alg:none, alg:HS256, and ambiguous JSON credentials.
	noneHead, _ := json.Marshal(map[string]any{"alg": "none", "kid": "g1"})
	hsHead, _ := json.Marshal(map[string]any{"alg": "HS256", "kid": "g1"})
	claimsBytes, _ := json.Marshal(map[string]any{"iss": "https://accounts.google.com", "sub": "google-sub-42", "aud": pg.ClientID, "exp": now.Add(time.Hour).Unix()})
	hsInput := base64.RawURLEncoding.EncodeToString(hsHead) + "." + base64.RawURLEncoding.EncodeToString(claimsBytes)
	mac := hmac.New(sha256.New, priv.PublicKey.N.Bytes())
	mac.Write([]byte(hsInput))

	badInputs := map[string]string{
		"expired id token":   makeIDToken(pg.ClientID, "https://accounts.google.com", now.Add(-time.Minute)),
		"wrong issuer":       makeIDToken(pg.ClientID, "https://evil.example", now.Add(time.Hour)),
		"wrong audience":     makeIDToken("other", "https://accounts.google.com", now.Add(time.Hour)),
		"alg none":           base64.RawURLEncoding.EncodeToString(noneHead) + "." + base64.RawURLEncoding.EncodeToString(claimsBytes) + ".sig",
		"alg HS256":          hsInput + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)),
		"ambiguous json":     `{"authCode":"a","idToken":"b"}`,
		"empty json":         `{}`,
		"unknown json field": `{"authCode":"a","extra":1}`,
	}
	for name, cred := range badInputs {
		if _, err := pg.VerifyIdentity(context.Background(), cred); !errors.Is(err, identity.ErrInvalidToken) {
			t.Errorf("%s: err=%v, want ErrInvalidToken", name, err)
		}
	}

	// 7. Whitespace-only authCode paired with valid idToken trims before dispatching.
	wsCred, _ := json.Marshal(identity.PlayGamesCredential{AuthCode: "   ", IDToken: " " + idTok + " "})
	if sub, err := pg.VerifyIdentity(context.Background(), string(wsCred)); err != nil || sub != "google-sub-42" {
		t.Fatalf("whitespace authCode + valid idToken = %q, %v", sub, err)
	}

	// 8. SkipPlayerLookup skips players/me and returns the ID token subject.
	pgSkip := &identity.PlayGames{
		ClientID:         pg.ClientID,
		ClientSecret:     pg.ClientSecret,
		TokenURL:         pg.TokenURL,
		PlayersURL:       srv.URL + "/should-not-be-called",
		JWKSURL:          pg.JWKSURL,
		SkipPlayerLookup: true,
		Client:           srv.Client(),
		Now:              pg.Now,
	}
	skipPlayer, err := pgSkip.VerifyPlayer(context.Background(), "good-code")
	if err != nil || skipPlayer.PlayerID != "" || skipPlayer.Subject != "google-sub-42" {
		t.Fatalf("SkipPlayerLookup: player=%+v err=%v", skipPlayer, err)
	}
	if sub, err := pgSkip.VerifyIdentity(context.Background(), "good-code"); err != nil || sub != "google-sub-42" {
		t.Fatalf("SkipPlayerLookup VerifyIdentity = %q, %v", sub, err)
	}

	// 9. Missing ClientSecret with auth code is rejected cleanly.
	pgNoSecret := &identity.PlayGames{
		ClientID: pg.ClientID,
		TokenURL: pg.TokenURL,
		JWKSURL:  pg.JWKSURL,
		Client:   srv.Client(),
		Now:      pg.Now,
	}
	if _, err := pgNoSecret.VerifyIdentity(context.Background(), "good-code"); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("missing ClientSecret: err=%v, want ErrInvalidToken", err)
	}
}
