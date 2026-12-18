package identity_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/identity"
)

func TestExchangeVerifiersRedactProviderErrors(t *testing.T) {
	v := identity.Steam(func(context.Context, string) (string, error) { return "", context.Canceled })
	_, err := v.VerifyIdentity(context.Background(), "secret-ticket")
	if err == nil || strings.Contains(err.Error(), "secret-ticket") {
		t.Fatalf("error = %v", err)
	}
	v = identity.MiniProgram("wechat", func(context.Context, string) (string, error) { return "openid", nil })
	if got, err := v.VerifyIdentity(context.Background(), "code"); err != nil || got != "openid" {
		t.Fatalf("VerifyIdentity = %q, %v", got, err)
	}
}

func TestOIDCVerifiesEd25519AndRejectsAudience(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	kid := "test-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kid": kid, "kty": "OKP", "crv": "Ed25519", "x": base64.RawURLEncoding.EncodeToString(pub)}}})
	}))
	defer server.Close()
	now := time.Unix(1_700_000_000, 0)
	header := enc(map[string]string{"alg": "EdDSA", "kid": kid})
	payload := enc(map[string]any{"iss": "https://issuer.example", "sub": "player-1", "aud": "game", "exp": now.Add(time.Hour).Unix()})
	input := header + "." + payload
	token := input + "." + base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, []byte(input)))
	v := &identity.OIDC{Issuer: "https://issuer.example", ClientIDs: []string{"game"}, JWKSURL: server.URL, Now: func() time.Time { return now }}
	if got, err := v.VerifyIdentity(context.Background(), token); err != nil || got != "player-1" {
		t.Fatalf("VerifyIdentity = %q, %v", got, err)
	}
	v.ClientIDs = []string{"other"}
	if _, err := v.VerifyIdentity(context.Background(), token); err == nil {
		t.Fatal("accepted token for wrong audience")
	}
}

func enc(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
