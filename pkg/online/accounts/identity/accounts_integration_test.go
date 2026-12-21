package identity_test

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/identity"
)

func TestAccountsServiceIntegrationWithNewIdentityVerifiers(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	// Generate signing keys for Game Center, Play Games, EOS Connect, and accounts.Service.
	gcKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	gcCertDER, _ := makeTestCertDER(t, &gcKey.PublicKey, gcKey, now.Add(-time.Hour), now.Add(24*time.Hour), nil)

	oidcKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}

	_, acctPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	mockSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jwks":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{testRSAJWK("k1", &oidcKey.PublicKey)}})
		case "/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "pg-acc-1",
				"id_token": signTestRS256(t, oidcKey, map[string]any{"alg": "RS256", "kid": "k1"}, map[string]any{
					"iss": "https://accounts.google.com",
					"sub": "google-sub-99",
					"aud": "pg-client-1",
					"exp": now.Add(time.Hour).Unix(),
				}),
			})
		case "/players/me":
			_ = json.NewEncoder(w).Encode(map[string]any{"playerId": "g-player-99", "displayName": "CrossPlayer"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockSrv.Close()

	gcVerifier := &identity.GameCenter{
		BundleID: "com.example.crossgame",
		Client: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(gcCertDER)), Request: r}, nil
			}),
		},
		Now: func() time.Time { return now },
	}
	pgVerifier := &identity.PlayGames{
		ClientID:     "pg-client-1",
		ClientSecret: "pg-secret",
		TokenURL:     mockSrv.URL + "/token",
		PlayersURL:   mockSrv.URL + "/players/me",
		JWKSURL:      mockSrv.URL + "/jwks",
		Client:       mockSrv.Client(),
		Now:          func() time.Time { return now },
	}
	eosVerifier := &identity.EOSConnect{
		DeploymentID: "eos-dep-1",
		ClientIDs:    []string{"eos-client-1"},
		JWKSURL:      mockSrv.URL + "/jwks",
		Client:       mockSrv.Client(),
		Now:          func() time.Time { return now },
	}

	cfg := accounts.DefaultConfig("https://accounts.example.com", "crossgame")

	svc, err := accounts.New(cfg, accounts.Options{
		Store: accounts.NewMemoryStore(),
		Key:   acctPriv,
		Now:   func() time.Time { return now },
		Identities: map[string]accounts.IdentityVerifier{
			"gamecenter": gcVerifier,
			"playgames":  pgVerifier,
			"eos":        eosVerifier,
		},
	})
	if err != nil {
		t.Fatalf("accounts.New: %v", err)
	}

	// Build Game Center credential.
	salt := []byte("gc-salt")
	ts := uint64(now.UnixMilli())
	gcPayload := makeGameCenterPayload("T:gc-player-1", "com.example.crossgame", ts, salt)
	gcDigest := sha256.Sum256(gcPayload)
	gcSig, err := rsa.SignPKCS1v15(rand.Reader, gcKey, crypto.SHA256, gcDigest[:])
	if err != nil {
		t.Fatal(err)
	}
	gcCred, _ := json.Marshal(identity.GameCenterCredential{
		PlayerID:     "T:gc-player-1",
		PublicKeyURL: "https://static.gc.apple.com/public-key/gc.cer",
		Signature:    base64.StdEncoding.EncodeToString(gcSig),
		Salt:         base64.StdEncoding.EncodeToString(salt),
		Timestamp:    ts,
	})

	// 1. Sign in with Game Center creates a new account.
	creds, err := svc.SignInIdentity(context.Background(), "gamecenter", string(gcCred))
	if err != nil || !creds.Created {
		t.Fatalf("GameCenter SignInIdentity: creds=%+v err=%v", creds, err)
	}

	// 2. Link Google Play Games and EOS Connect identities to the same account.
	if err := svc.LinkIdentity(context.Background(), creds.AccountID, "playgames", "server-auth-code-1"); err != nil {
		t.Fatalf("PlayGames LinkIdentity: %v", err)
	}
	eosTok := signTestRS256(t, oidcKey, map[string]any{"alg": "RS256", "kid": "k1"}, map[string]any{
		"iss":   identity.DefaultEOSIssuer,
		"sub":   "0002eos-puid-1",
		"aud":   "eos-client-1",
		"pfdid": "eos-dep-1",
		"exp":   now.Add(time.Hour).Unix(),
	})
	if err := svc.LinkIdentity(context.Background(), creds.AccountID, "eos", eosTok); err != nil {
		t.Fatalf("EOS LinkIdentity: %v", err)
	}

	// 3. Signing in on Android (Play Games) or PC (EOS) resolves to the same cross-save AccountID.
	pgCreds, err := svc.SignInIdentity(context.Background(), "playgames", "server-auth-code-1")
	if err != nil || pgCreds.Created || pgCreds.AccountID != creds.AccountID {
		t.Fatalf("PlayGames SignInIdentity: creds=%+v err=%v", pgCreds, err)
	}
	eosCreds, err := svc.SignInIdentity(context.Background(), "eos", eosTok)
	if err != nil || eosCreds.Created || eosCreds.AccountID != creds.AccountID {
		t.Fatalf("EOS SignInIdentity: creds=%+v err=%v", eosCreds, err)
	}

	// 4. Invalid credential surfaces accounts.ErrInvalidCredentials.
	if _, err := svc.SignInIdentity(context.Background(), "eos", "not-a-valid-token"); !errors.Is(err, accounts.ErrInvalidCredentials) {
		t.Fatalf("bad EOS credential: err=%v, want accounts.ErrInvalidCredentials", err)
	}
}
