// Package identity is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package identity provides provider verifiers for accounts.IdentityVerifier:
//   - OIDC and Apple verify signed OpenID Connect JWTs against a JWKS endpoint.
//   - GameCenter verifies Apple Game Center public-key identity signatures with
//     strict *.apple.com certificate allowlisting and certificate caching.
//   - PlayGames verifies Google Play Games Services server auth codes, ID tokens,
//     and access tokens with audience enforcement.
//   - EOSConnect verifies Epic Online Services Connect ID tokens against Epic's
//     JWKS with deployment and sandbox validation.
//   - Steam and MiniProgram wrap server-side provider exchange callbacks and
//     redact callback errors.
package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrInvalidToken reports a credential a verifier refused: a malformed, unsigned or wrongly signed token, one for another issuer or audience, an expired one, or one signed with a key the issuer does not publish.
	ErrInvalidToken = errors.New("identity: invalid token")
	// ErrInvalidSubject reports a provider exchange that returned an empty subject or one with a line break.
	ErrInvalidSubject = errors.New("identity: provider returned an invalid subject")
)

// ExchangeFunc exchanges a provider credential for its stable subject.
type ExchangeFunc func(context.Context, string) (string, error)

// ExchangeVerifier adapts a server-side provider exchange to an identity
// verifier. The callback must authenticate the credential with the provider,
// then return its stable subject. Callback errors are deliberately redacted.
type ExchangeVerifier struct {
	Provider string
	Exchange ExchangeFunc
}

// VerifyIdentity authenticates credential through Exchange.
func (v ExchangeVerifier) VerifyIdentity(ctx context.Context, credential string) (string, error) {
	if v.Exchange == nil || strings.TrimSpace(v.Provider) == "" {
		return "", ErrInvalidToken
	}
	subject, err := v.Exchange(ctx, credential)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("identity: %s exchange failed", v.Provider)
	}
	if strings.TrimSpace(subject) == "" || strings.ContainsAny(subject, "\r\n") {
		return "", ErrInvalidSubject
	}
	return subject, nil
}

// Steam returns a verifier for an AuthenticateUserTicket-style exchange.
func Steam(exchange ExchangeFunc) ExchangeVerifier {
	return ExchangeVerifier{Provider: "steam", Exchange: exchange}
}

// MiniProgram returns a verifier for a code-to-session exchange. provider is
// the platform name, such as wechat, qq, douyin or alipay.
func MiniProgram(provider string, exchange ExchangeFunc) ExchangeVerifier {
	return ExchangeVerifier{Provider: provider, Exchange: exchange}
}
