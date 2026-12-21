package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	// DefaultEOSIssuer is Epic Online Services Connect's JWT issuer URL (EOS_Connect_CopyIdToken).
	DefaultEOSIssuer = "https://api.epicgames.dev/auth/v1/oauth"
	// DefaultEOSJWKSURL is Epic Online Services Connect's JWKS endpoint.
	DefaultEOSJWKSURL = "https://api.epicgames.dev/auth/v1/oauth/jwks"
)

// EOSAccountClaim holds external account metadata carried in the EOS Connect "act" JWT claim.
type EOSAccountClaim struct {
	Platform            string `json:"plt,omitempty"`
	ExternalAccountID   string `json:"eaid,omitempty"`
	ExternalAccountType string `json:"eat,omitempty"`
	DisplayName         string `json:"dn,omitempty"`
}

// EOSClaims holds the verified claims decoded from an Epic Online Services Connect ID token.
type EOSClaims struct {
	// ProductUserID is the stable EOS Connect Product User ID from the JWT "sub" claim.
	ProductUserID string
	Issuer        string
	Audience      []string
	ApplicationID string
	ProductID     string
	SandboxID     string
	DeploymentID  string
	Account       *EOSAccountClaim
	IssuedAt      time.Time
	ExpiresAt     time.Time
	NotBefore     time.Time
}

// EOSConnect verifies Epic Online Services (EOS) Connect JWT ID tokens against Epic's JWKS.
//
// It enforces an asymmetric algorithm allowlist (RS256, RS384, RS512, ES256, EdDSA — rejecting
// "none" and symmetric HS* algorithm confusion), verifies issuer, DeploymentID ("pfdid") and/or
// ClientIDs ("aud"), optional SandboxID ("pfsid"), exp/nbf with Leeway, and returns the stable
// ProductUserID ("sub"). Configuring both ClientIDs and DeploymentID validates both "aud" and "pfdid".
//
// An EOSConnect value is safe for concurrent use by multiple goroutines once configured.
type EOSConnect struct {
	// DeploymentID is the EOS Connect deployment ID. Required unless ClientIDs is non-empty.
	// When non-empty, the token's "pfdid" claim must be present and match exactly.
	DeploymentID string
	// ClientIDs lists accepted EOS Client ID values for the JWT "aud" claim.
	// Required unless DeploymentID is non-empty. When both ClientIDs and DeploymentID are
	// configured, both "aud" and "pfdid" are validated.
	ClientIDs []string
	// SandboxID, when non-empty, requires the token's "pfsid" claim to match exactly,
	// preventing Dev/Stage EOS tokens from signing into a Live deployment.
	SandboxID string
	// Issuer overrides DefaultEOSIssuer when Issuers is empty.
	Issuer string
	// Issuers overrides allowed issuers when non-empty.
	Issuers []string
	// JWKSURL overrides DefaultEOSJWKSURL.
	JWKSURL string
	// Client performs JWKS HTTP requests; nil uses a 10-second timeout client.
	Client *http.Client
	// Now overrides the current time for expiry/not-before and JWKS caching; nil uses time.Now.
	Now func() time.Time
	// Leeway allows clock skew for exp and nbf checks.
	Leeway time.Duration

	jwks jwksCache
}

// VerifyIdentity verifies an EOS Connect ID token and returns its stable ProductUserID ("sub").
func (e *EOSConnect) VerifyIdentity(ctx context.Context, credential string) (string, error) {
	claims, err := e.VerifyClaims(ctx, credential)
	if err != nil {
		return "", err
	}
	return claims.ProductUserID, nil
}

// VerifyClaims verifies an EOS Connect ID token and returns its structured claims.
func (e *EOSConnect) VerifyClaims(ctx context.Context, credential string) (EOSClaims, error) {
	if e == nil {
		return EOSClaims{}, fmt.Errorf("%w: EOS Connect verifier is nil", ErrInvalidToken)
	}
	dep := strings.TrimSpace(e.DeploymentID)
	wantAud := e.clientIDs()
	if dep == "" && len(wantAud) == 0 {
		return EOSClaims{}, fmt.Errorf("%w: EOS Connect DeploymentID or ClientIDs not configured", ErrInvalidToken)
	}

	parts := strings.Split(strings.TrimSpace(credential), ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return EOSClaims{}, fmt.Errorf("%w: malformed EOS ID token", ErrInvalidToken)
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	var raw struct {
		Iss   string           `json:"iss"`
		Sub   string           `json:"sub"`
		Aud   json.RawMessage  `json:"aud"`
		Exp   int64            `json:"exp"`
		Nbf   int64            `json:"nbf"`
		Iat   int64            `json:"iat"`
		AppID string           `json:"appid"`
		PFPID string           `json:"pfpid"`
		PFSID string           `json:"pfsid"`
		PFDID string           `json:"pfdid"`
		Act   *EOSAccountClaim `json:"act"`
	}
	if decode(parts[0], &hdr) != nil || decode(parts[1], &raw) != nil {
		return EOSClaims{}, fmt.Errorf("%w: malformed EOS ID token", ErrInvalidToken)
	}
	if !allowedAsymmetricAlg(hdr.Alg) {
		return EOSClaims{}, fmt.Errorf("%w: unsupported EOS JWT algorithm %q", ErrInvalidToken, hdr.Alg)
	}
	if !slices.Contains(e.issuers(), raw.Iss) {
		return EOSClaims{}, fmt.Errorf("%w: invalid EOS ID token issuer", ErrInvalidToken)
	}
	if len(wantAud) > 0 && !audOK(raw.Aud, wantAud) {
		return EOSClaims{}, fmt.Errorf("%w: invalid EOS ID token audience", ErrInvalidToken)
	}
	if dep != "" && raw.PFDID != dep {
		return EOSClaims{}, fmt.Errorf("%w: EOS deployment ID mismatch", ErrInvalidToken)
	}
	if sb := strings.TrimSpace(e.SandboxID); sb != "" && raw.PFSID != sb {
		return EOSClaims{}, fmt.Errorf("%w: EOS sandbox ID mismatch", ErrInvalidToken)
	}
	if !validSubject(raw.Sub) {
		return EOSClaims{}, fmt.Errorf("%w: invalid EOS product user ID", ErrInvalidToken)
	}

	now := e.now().Unix()
	leeway := int64(max(e.Leeway, 0) / time.Second)
	if raw.Exp == 0 || now > raw.Exp+leeway || (raw.Nbf > 0 && now+leeway < raw.Nbf) {
		return EOSClaims{}, fmt.Errorf("%w: EOS ID token expired or not yet valid", ErrInvalidToken)
	}

	key, err := e.jwks.key(ctx, e.jwksURL(), e.httpClient(), e.now(), hdr.Kid)
	if err != nil {
		return EOSClaims{}, err
	}
	if err := verifyJWTCompactSignature(hdr.Alg, key, parts[0], parts[1], parts[2]); err != nil {
		return EOSClaims{}, err
	}

	var acct *EOSAccountClaim
	if raw.Act != nil {
		cp := *raw.Act
		acct = &cp
	}
	claims := EOSClaims{
		ProductUserID: raw.Sub,
		Issuer:        raw.Iss,
		Audience:      parseAudienceList(raw.Aud),
		ApplicationID: raw.AppID,
		ProductID:     raw.PFPID,
		SandboxID:     raw.PFSID,
		DeploymentID:  raw.PFDID,
		Account:       acct,
		ExpiresAt:     time.Unix(raw.Exp, 0).UTC(),
	}
	if raw.Iat > 0 {
		claims.IssuedAt = time.Unix(raw.Iat, 0).UTC()
	}
	if raw.Nbf > 0 {
		claims.NotBefore = time.Unix(raw.Nbf, 0).UTC()
	}
	return claims, nil
}

func (e *EOSConnect) issuers() []string {
	if len(e.Issuers) > 0 {
		return e.Issuers
	}
	if s := strings.TrimSpace(e.Issuer); s != "" {
		return []string{s}
	}
	return []string{DefaultEOSIssuer}
}

func (e *EOSConnect) clientIDs() []string {
	var out []string
	for _, id := range e.ClientIDs {
		if id = strings.TrimSpace(id); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func (e *EOSConnect) jwksURL() string {
	if s := strings.TrimSpace(e.JWKSURL); s != "" {
		return s
	}
	return DefaultEOSJWKSURL
}

func (e *EOSConnect) httpClient() *http.Client {
	if e.Client != nil {
		return e.Client
	}
	return defaultIdentityHTTPClient
}

func (e *EOSConnect) now() time.Time {
	if e.Now != nil {
		return e.Now().UTC()
	}
	return time.Now().UTC()
}

func parseAudienceList(raw json.RawMessage) []string {
	var single string
	if json.Unmarshal(raw, &single) == nil && single != "" {
		return []string{single}
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	return nil
}
