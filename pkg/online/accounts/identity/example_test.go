package identity_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/identity"
)

func jwtPart(v any) string {
	b, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(b)
}

func exponentBytes(e int) []byte {
	if e < 256 {
		return []byte{byte(e)}
	}
	return []byte{1, 0, 1}
}

// OIDC verifies a signed ID token against the issuer's published keys; this example serves an in-process JWKS and signs a token so the verification runs offline.
func ExampleOIDC_VerifyIdentity() {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		fmt.Println(err)
		return
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{
			"kid": "example",
			"kty": "RSA",
			"alg": "RS256",
			"n":   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString(exponentBytes(key.E)),
		}}})
	}))
	defer srv.Close()

	head := jwtPart(map[string]string{"alg": "RS256", "kid": "example"})
	claims := jwtPart(map[string]any{
		"iss": srv.URL,
		"sub": "account-1",
		"aud": "my-game",
		"exp": time.Now().Add(time.Hour).Unix(),
	})
	digest := sha256.Sum256([]byte(head + "." + claims))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		fmt.Println(err)
		return
	}
	token := head + "." + claims + "." + base64.RawURLEncoding.EncodeToString(sig)

	verifier := &identity.OIDC{Issuer: srv.URL, ClientIDs: []string{"my-game"}}
	subject, err := verifier.VerifyIdentity(context.Background(), token)
	fmt.Println(subject, err)
	// Output: account-1 <nil>
}
