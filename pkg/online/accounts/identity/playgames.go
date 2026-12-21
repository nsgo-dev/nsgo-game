package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	// DefaultGoogleTokenURL is Google's OAuth 2.0 token endpoint for Play Games auth code exchange.
	DefaultGoogleTokenURL = "https://oauth2.googleapis.com/token"
	// DefaultPlayGamesPlayersURL is the Google Play Games Services v1 players/me endpoint.
	DefaultPlayGamesPlayersURL = "https://games.googleapis.com/games/v1/players/me"
	// DefaultGoogleTokenInfoURL is Google's OAuth 2.0 tokeninfo endpoint used to check access-token audience.
	DefaultGoogleTokenInfoURL = "https://oauth2.googleapis.com/tokeninfo"
	// DefaultGoogleJWKSURL is Google's OpenID Connect JWKS endpoint.
	DefaultGoogleJWKSURL = "https://www.googleapis.com/oauth2/v3/certs"
)

var defaultGoogleIssuers = []string{
	"https://accounts.google.com",
	"accounts.google.com",
}

// PlayGamesCredential is the optional JSON credential shape accepted by PlayGames.VerifyIdentity.
// Exactly one of AuthCode, IDToken, or AccessToken must be populated.
// Callers may also pass a raw server auth code or a raw Google ID token JWT string directly.
type PlayGamesCredential struct {
	AuthCode    string `json:"authCode,omitempty"`
	IDToken     string `json:"idToken,omitempty"`
	AccessToken string `json:"accessToken,omitempty"`
}

// PlayGamesPlayer holds verified identity details returned by PlayGames.VerifyPlayer.
type PlayGamesPlayer struct {
	// PlayerID is the Play Games Services player ID returned by games/v1/players/me when available.
	PlayerID string
	// Subject is the verified Google OIDC "sub" claim when an ID token was verified.
	Subject string
	// DisplayName is the Play Games display name when fetched from games/v1/players/me.
	DisplayName string
	// Email is the verified ID token email claim, if present.
	Email string
	// EmailVerified reports whether Google verified Email.
	EmailVerified bool
}

// PlayGames verifies Google Play Games Services credentials:
//   - Server auth codes (from GamesSignInClient.requestServerSideAccess), exchanged at TokenURL
//     with ClientID + ClientSecret, verifying any returned ID token and fetching the player's
//     Play Games playerId from PlayersURL.
//   - Google OpenID Connect ID tokens (JWT), verified against Google's JWKS with issuer,
//     ClientID audience, expiry, and asymmetric signature checks.
//   - OAuth 2.0 access tokens (via JSON PlayGamesCredential), verified for ClientID audience via
//     TokenInfoURL before fetching the Play Games playerId from PlayersURL.
//
// A PlayGames value is safe for concurrent use by multiple goroutines once configured.
type PlayGames struct {
	// ClientID is the Google OAuth 2.0 Web/Server client ID configured for the game. Required.
	ClientID string
	// ClientSecret is the Google OAuth 2.0 client secret. Required when exchanging auth codes.
	ClientSecret string
	// RedirectURI is optional; Android Play Games server auth codes use an empty redirect URI.
	RedirectURI string
	// TokenURL overrides DefaultGoogleTokenURL.
	TokenURL string
	// PlayersURL overrides DefaultPlayGamesPlayersURL.
	PlayersURL string
	// TokenInfoURL overrides DefaultGoogleTokenInfoURL.
	TokenInfoURL string
	// JWKSURL overrides DefaultGoogleJWKSURL.
	JWKSURL string
	// Issuers overrides the allowed ID token issuers (defaults to https://accounts.google.com and accounts.google.com).
	Issuers []string
	// SkipPlayerLookup skips calling PlayersURL after auth-code exchange and returns the verified
	// ID token's "sub" claim instead.
	SkipPlayerLookup bool
	// Client performs outbound HTTP requests; nil uses a 10-second timeout client.
	Client *http.Client
	// Now overrides the current time for JWT expiry and JWKS caching; nil uses time.Now.
	Now func() time.Time
	// Leeway allows clock skew for ID token exp/nbf checks.
	Leeway time.Duration

	jwks jwksCache
}

// VerifyIdentity verifies a Play Games credential (JSON PlayGamesCredential, raw Google ID token
// JWT, or raw OAuth2 server auth code) and returns the stable player subject.
func (p *PlayGames) VerifyIdentity(ctx context.Context, credential string) (string, error) {
	player, err := p.VerifyPlayer(ctx, credential)
	if err != nil {
		return "", err
	}
	if validSubject(player.PlayerID) {
		return player.PlayerID, nil
	}
	if validSubject(player.Subject) {
		return player.Subject, nil
	}
	return "", ErrInvalidSubject
}

// VerifyPlayer verifies credential and returns the decoded PlayGamesPlayer claims.
func (p *PlayGames) VerifyPlayer(ctx context.Context, credential string) (PlayGamesPlayer, error) {
	if p == nil || strings.TrimSpace(p.ClientID) == "" {
		return PlayGamesPlayer{}, fmt.Errorf("%w: Play Games ClientID not configured", ErrInvalidToken)
	}
	trimmed := strings.TrimSpace(credential)
	if trimmed == "" {
		return PlayGamesPlayer{}, fmt.Errorf("%w: empty Play Games credential", ErrInvalidToken)
	}
	if strings.HasPrefix(trimmed, "{") {
		var cred PlayGamesCredential
		dec := json.NewDecoder(strings.NewReader(trimmed))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&cred); err != nil {
			return PlayGamesPlayer{}, fmt.Errorf("%w: malformed Play Games credential JSON", ErrInvalidToken)
		}
		if err := dec.Decode(&struct{}{}); err != io.EOF {
			return PlayGamesPlayer{}, fmt.Errorf("%w: trailing data in Play Games credential JSON", ErrInvalidToken)
		}
		cred.AuthCode = strings.TrimSpace(cred.AuthCode)
		cred.IDToken = strings.TrimSpace(cred.IDToken)
		cred.AccessToken = strings.TrimSpace(cred.AccessToken)
		modes := 0
		if cred.AuthCode != "" {
			modes++
		}
		if cred.IDToken != "" {
			modes++
		}
		if cred.AccessToken != "" {
			modes++
		}
		if modes != 1 {
			return PlayGamesPlayer{}, fmt.Errorf("%w: Play Games credential must specify exactly one of authCode, idToken, or accessToken", ErrInvalidToken)
		}
		switch {
		case cred.AuthCode != "":
			return p.exchangeAuthCode(ctx, cred.AuthCode)
		case cred.IDToken != "":
			return p.verifyIDToken(ctx, cred.IDToken)
		default:
			return p.verifyAccessToken(ctx, cred.AccessToken)
		}
	}
	if looksLikeJWT(trimmed) {
		return p.verifyIDToken(ctx, trimmed)
	}
	return p.exchangeAuthCode(ctx, trimmed)
}

func (p *PlayGames) exchangeAuthCode(ctx context.Context, code string) (PlayGamesPlayer, error) {
	if strings.TrimSpace(p.ClientSecret) == "" {
		return PlayGamesPlayer{}, fmt.Errorf("%w: Play Games ClientSecret not configured", ErrInvalidToken)
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {p.ClientID},
		"client_secret": {p.ClientSecret},
	}
	if p.RedirectURI != "" {
		form.Set("redirect_uri", p.RedirectURI)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenURL(), strings.NewReader(form.Encode()))
	if err != nil {
		return PlayGamesPlayer{}, fmt.Errorf("%w: invalid Play Games token URL", ErrInvalidToken)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.httpClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return PlayGamesPlayer{}, ctx.Err()
		}
		return PlayGamesPlayer{}, fmt.Errorf("%w: Play Games auth code exchange failed", ErrInvalidToken)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return PlayGamesPlayer{}, fmt.Errorf("%w: Play Games auth code exchange HTTP %d", ErrInvalidToken, resp.StatusCode)
	}
	raw, err := readBoundedIdentityBody(resp.Body, 1<<20)
	if err != nil {
		return PlayGamesPlayer{}, fmt.Errorf("%w: invalid Play Games token response", ErrInvalidToken)
	}
	var tokenResp struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
	}
	if err := json.Unmarshal(raw, &tokenResp); err != nil {
		return PlayGamesPlayer{}, fmt.Errorf("%w: malformed Play Games token response", ErrInvalidToken)
	}

	var player PlayGamesPlayer
	if tokenResp.IDToken != "" {
		idPlayer, err := p.verifyIDToken(ctx, tokenResp.IDToken)
		if err != nil {
			return PlayGamesPlayer{}, err
		}
		player = idPlayer
	}
	if tokenResp.AccessToken != "" && !p.SkipPlayerLookup {
		fetched, err := p.fetchPlayer(ctx, tokenResp.AccessToken)
		if err != nil {
			return PlayGamesPlayer{}, err
		}
		player.PlayerID = fetched.PlayerID
		player.DisplayName = fetched.DisplayName
	}
	if !validSubject(player.PlayerID) && !validSubject(player.Subject) {
		return PlayGamesPlayer{}, fmt.Errorf("%w: Play Games exchange yielded no player identity", ErrInvalidToken)
	}
	return player, nil
}

func (p *PlayGames) verifyAccessToken(ctx context.Context, accessToken string) (PlayGamesPlayer, error) {
	// Verify that the access token was issued for this game's ClientID before trusting
	// it against players/me (prevents confused-deputy reuse of tokens from other apps).
	form := url.Values{"access_token": {accessToken}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenInfoURL(), strings.NewReader(form.Encode()))
	if err != nil {
		return PlayGamesPlayer{}, fmt.Errorf("%w: invalid Play Games tokeninfo URL", ErrInvalidToken)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.httpClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return PlayGamesPlayer{}, ctx.Err()
		}
		return PlayGamesPlayer{}, fmt.Errorf("%w: Play Games tokeninfo request failed", ErrInvalidToken)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return PlayGamesPlayer{}, fmt.Errorf("%w: Play Games access token rejected", ErrInvalidToken)
	}
	raw, err := readBoundedIdentityBody(resp.Body, 1<<20)
	if err != nil {
		return PlayGamesPlayer{}, fmt.Errorf("%w: invalid Play Games tokeninfo response", ErrInvalidToken)
	}
	var info struct {
		Aud string `json:"aud"`
		Azp string `json:"azp"`
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(raw, &info); err != nil {
		return PlayGamesPlayer{}, fmt.Errorf("%w: malformed Play Games tokeninfo response", ErrInvalidToken)
	}
	if info.Aud != p.ClientID && info.Azp != p.ClientID {
		return PlayGamesPlayer{}, fmt.Errorf("%w: Play Games access token audience mismatch", ErrInvalidToken)
	}
	player, err := p.fetchPlayer(ctx, accessToken)
	if err != nil {
		return PlayGamesPlayer{}, err
	}
	if player.Subject == "" && validSubject(info.Sub) {
		player.Subject = info.Sub
	}
	return player, nil
}

func (p *PlayGames) fetchPlayer(ctx context.Context, accessToken string) (PlayGamesPlayer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.playersURL(), nil)
	if err != nil {
		return PlayGamesPlayer{}, fmt.Errorf("%w: invalid Play Games players URL", ErrInvalidToken)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)

	resp, err := p.httpClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return PlayGamesPlayer{}, ctx.Err()
		}
		return PlayGamesPlayer{}, fmt.Errorf("%w: Play Games player lookup failed", ErrInvalidToken)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return PlayGamesPlayer{}, fmt.Errorf("%w: Play Games player lookup HTTP %d", ErrInvalidToken, resp.StatusCode)
	}
	raw, err := readBoundedIdentityBody(resp.Body, 1<<20)
	if err != nil {
		return PlayGamesPlayer{}, fmt.Errorf("%w: invalid Play Games player response", ErrInvalidToken)
	}
	var doc struct {
		PlayerID    string `json:"playerId"`
		DisplayName string `json:"displayName"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return PlayGamesPlayer{}, fmt.Errorf("%w: malformed Play Games player response", ErrInvalidToken)
	}
	if !validSubject(doc.PlayerID) {
		return PlayGamesPlayer{}, ErrInvalidSubject
	}
	return PlayGamesPlayer{
		PlayerID:    doc.PlayerID,
		DisplayName: doc.DisplayName,
	}, nil
}

func (p *PlayGames) verifyIDToken(ctx context.Context, token string) (PlayGamesPlayer, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return PlayGamesPlayer{}, fmt.Errorf("%w: malformed Play Games ID token", ErrInvalidToken)
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	var claims struct {
		Iss           string          `json:"iss"`
		Sub           string          `json:"sub"`
		Aud           json.RawMessage `json:"aud"`
		Exp           int64           `json:"exp"`
		Nbf           int64           `json:"nbf"`
		Email         string          `json:"email"`
		EmailVerified bool            `json:"email_verified"`
	}
	if decode(parts[0], &hdr) != nil || decode(parts[1], &claims) != nil {
		return PlayGamesPlayer{}, fmt.Errorf("%w: malformed Play Games ID token", ErrInvalidToken)
	}
	if !allowedAsymmetricAlg(hdr.Alg) {
		return PlayGamesPlayer{}, fmt.Errorf("%w: unsupported Play Games JWT algorithm %q", ErrInvalidToken, hdr.Alg)
	}
	if !slices.Contains(p.issuers(), claims.Iss) {
		return PlayGamesPlayer{}, fmt.Errorf("%w: invalid Play Games ID token issuer", ErrInvalidToken)
	}
	if !audOK(claims.Aud, []string{p.ClientID}) {
		return PlayGamesPlayer{}, fmt.Errorf("%w: invalid Play Games ID token audience", ErrInvalidToken)
	}
	now := p.now().Unix()
	leeway := int64(max(p.Leeway, 0) / time.Second)
	if !validSubject(claims.Sub) || claims.Exp == 0 || now > claims.Exp+leeway || (claims.Nbf > 0 && now+leeway < claims.Nbf) {
		return PlayGamesPlayer{}, fmt.Errorf("%w: invalid Play Games ID token claims", ErrInvalidToken)
	}
	key, err := p.jwks.key(ctx, p.jwksURL(), p.httpClient(), p.now(), hdr.Kid)
	if err != nil {
		return PlayGamesPlayer{}, err
	}
	if err := verifyJWTCompactSignature(hdr.Alg, key, parts[0], parts[1], parts[2]); err != nil {
		return PlayGamesPlayer{}, err
	}
	return PlayGamesPlayer{
		Subject:       claims.Sub,
		Email:         claims.Email,
		EmailVerified: claims.EmailVerified,
	}, nil
}

func (p *PlayGames) issuers() []string {
	if len(p.Issuers) > 0 {
		return p.Issuers
	}
	return defaultGoogleIssuers
}

func (p *PlayGames) tokenURL() string {
	if s := strings.TrimSpace(p.TokenURL); s != "" {
		return s
	}
	return DefaultGoogleTokenURL
}

func (p *PlayGames) playersURL() string {
	if s := strings.TrimSpace(p.PlayersURL); s != "" {
		return s
	}
	return DefaultPlayGamesPlayersURL
}

func (p *PlayGames) tokenInfoURL() string {
	if s := strings.TrimSpace(p.TokenInfoURL); s != "" {
		return s
	}
	return DefaultGoogleTokenInfoURL
}

func (p *PlayGames) jwksURL() string {
	if s := strings.TrimSpace(p.JWKSURL); s != "" {
		return s
	}
	return DefaultGoogleJWKSURL
}

func (p *PlayGames) httpClient() *http.Client {
	if p.Client != nil {
		return p.Client
	}
	return defaultIdentityHTTPClient
}

func (p *PlayGames) now() time.Time {
	if p.Now != nil {
		return p.Now().UTC()
	}
	return time.Now().UTC()
}

func looksLikeJWT(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return false
	}
	var hdr struct {
		Alg string `json:"alg"`
	}
	return decode(parts[0], &hdr) == nil && hdr.Alg != ""
}
