package liveops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/accountwire"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	defaultAccountSecretsKey = "session"
	defaultAppleProvider     = "apple"
	maxAccountResponseBytes  = 1 << 20
	appleRevokeSignOutWindow = 10 * time.Second
)

// ErrSignedOut reports that the Account has no session, or that the account service answered 401 because it no longer accepts the session or the credentials.
var ErrSignedOut = errors.New("liveops: signed out")

// ErrNoScope reports that a platform sign-in or credential check requires an Account created with NewAccountForScope.
var ErrNoScope = errors.New("liveops: account has no NSGo scope")

// ErrConflictResolved reports that ResolveConflict was called on an AccountConflict that has already been resolved.
var ErrConflictResolved = errors.New("liveops: account conflict already resolved")

// SecretStore is the small keychain interface Account needs. core.Secrets can
// be adapted without making the HTTP client depend on a particular host.
type SecretStore interface {
	Get(string) (string, bool)
	Set(string, string) error
	Delete(string) error
}

// SignOutReason explains why an Account became signed out.
type SignOutReason string

const (
	// SignOutExplicit means the game called Account.SignOut.
	SignOutExplicit SignOutReason = "explicit"
	// SignOutSessionRevoked means the account service rejected the session with HTTP 401.
	SignOutSessionRevoked SignOutReason = "session_revoked"
	// SignOutAppleRevoked means Sign in with Apple reported AppleCredentialRevoked for the linked Apple user.
	SignOutAppleRevoked SignOutReason = "apple_revoked"
)

// ConflictChoice chooses how ResolveConflict handles an AccountConflict.
type ConflictChoice int

const (
	// KeepCurrent keeps the currently signed-in account (for example the guest) and discards the conflicting sign-in.
	KeepCurrent ConflictChoice = iota
	// SwitchToExisting switches the device to the account that already owns the provider identity, leaving the current account behind.
	SwitchToExisting
)

// String returns "keep-current", "switch-to-existing" or "unknown".
func (c ConflictChoice) String() string {
	switch c {
	case KeepCurrent:
		return "keep-current"
	case SwitchToExisting:
		return "switch-to-existing"
	default:
		return "unknown"
	}
}

// AccountOptions configures an Account: the account service's URL, the audience its game-server tokens are for, the keychain and key that keep the session across launches, the HTTP client (http.DefaultClient when nil), how long before a token expires it is refreshed (30 seconds when zero), optional guest creation on first Token call, sign-out notifications, and platform provider name mapping.
type AccountOptions struct {
	URL           string
	Audience      string
	Secrets       SecretStore
	SecretsKey    string
	Client        *http.Client
	RefreshMargin time.Duration
	// AutoGuest creates a guest account on the first Token call when no session is stored in Secrets and the account has not been signed out.
	AutoGuest bool
	// OnSignedOut is called when a signed-in Account becomes signed out (explicitly, because the service rejected the session, or because Apple revoked the credential). On a scope-backed Account it runs on the scope's goroutine.
	OnSignedOut func(SignOutReason)
	// AppleProvider names the account service identity provider for SignInWithApple and LinkWithApple; "apple" when empty.
	AppleProvider string
	// MiniProgramProvider maps a core.MiniProgramPlatform to the account service identity provider name for SignInMiniProgram and LinkMiniProgram; when nil or returning "", string(platform) ("wechat", "qq", "alipay", "douyin") is used.
	MiniProgramProvider func(core.MiniProgramPlatform) string
	// AgeGate, when set and in ChildMode, restricts the account client to email-free guest accounts:
	// Register, SignInEmail and LinkEmail return ErrChildModeRestricted, SignInWithApple and LinkWithApple
	// clear Email and FullName scopes, and CreateGuest/AutoGuest create guests without email.
	AgeGate *AgeGate
	// Now returns the clock time used to check token expiry; time.Now when nil.
	Now func() time.Time
}

type signOutListener struct {
	id uint64
	fn func(SignOutReason)
}

type tokenFlight struct {
	done    chan struct{}
	cancel  context.CancelFunc
	waiters int
	tok     string
	err     error
	stale   bool
}

// Account is a game client's session with the account service: it signs in, keeps the session secret in the keychain, watches for Apple credential revocation, links platform identities with conflict resolution, and hands out game-server tokens, refreshing them once for concurrent callers. Its network methods are safe for concurrent use and should be called off the engine goroutine; ProfileSignal, CurrentProfile and SignedIn read reactive signals on the scope's goroutine.
type Account struct {
	secretsMu    sync.Mutex // lock order: secretsMu before mu; serializes SecretStore mutations with generation checks
	mu           sync.Mutex
	opts         AccountOptions
	cx           *core.Scope
	scopeCtx     context.Context
	profileSig   *core.Signal[accountwire.Profile]
	signedInSig  *core.Signal[bool]
	session      accountwire.Secret
	accountID    string
	profile      accountwire.Profile
	appleUser    string
	token        accountwire.Secret
	expires      time.Time
	gen          uint64
	signedOut    bool
	flight       *tokenFlight
	nextListener uint64
	listeners    []signOutListener
}

// NewAccount returns an account for opts, restoring the session saved in opts.Secrets, if any.
func NewAccount(opts AccountOptions) *Account {
	if opts.Client == nil {
		opts.Client = http.DefaultClient
	}
	if opts.RefreshMargin <= 0 {
		opts.RefreshMargin = 30 * time.Second
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	a := &Account{opts: opts}
	if opts.OnSignedOut != nil {
		a.nextListener++
		a.listeners = append(a.listeners, signOutListener{id: a.nextListener, fn: opts.OnSignedOut})
	}
	if opts.Secrets != nil && opts.SecretsKey != "" {
		if raw, ok := opts.Secrets.Get(opts.SecretsKey); ok && raw != "" {
			a.session = accountwire.NewSecret(raw)
		}
		if appleKey := a.appleUserKey(); appleKey != "" {
			if user, ok := opts.Secrets.Get(appleKey); ok && user != "" {
				a.appleUser = user
			}
		}
	}
	return a
}

// NewAccountForScope constructs an Account using NSGo's protected keychain (cx.Secrets()), reactive signals for UI, and lifecycle-driven Sign in with Apple revocation checks.
// Secrets are accessed through the supplied scope's secure store and never mirrored into ordinary storage.
func NewAccountForScope(cx *core.Scope, opts AccountOptions) *Account {
	if cx == nil {
		return NewAccount(opts)
	}
	if opts.Secrets == nil {
		opts.Secrets = coreSecretStore{secrets: cx.Secrets()}
	}
	if opts.SecretsKey == "" {
		opts.SecretsKey = defaultAccountSecretsKey
	}
	a := NewAccount(opts)
	a.cx = cx
	a.scopeCtx = cx.Context()
	a.profileSig = core.NewSignalFunc(cx, accountwire.Profile{}, profileEqual)
	a.signedInSig = core.NewSignal(cx, !a.session.IsZero())

	a.checkAppleCredentialOnScope()

	prevLifecycle := core.Untracked(cx, cx.Env().Lifecycle)
	cx.Effect(func() {
		lc := cx.Env().Lifecycle()
		becameActive := prevLifecycle != core.LifecycleActive && lc == core.LifecycleActive
		prevLifecycle = lc
		if becameActive {
			a.checkAppleCredentialOnScope()
		}
	})
	return a
}

type coreSecretStore struct{ secrets core.Secrets }

func (s coreSecretStore) Get(key string) (string, bool) { v, ok, _ := s.secrets.Get(key); return v, ok }
func (s coreSecretStore) Set(key, value string) error   { return s.secrets.Set(key, value) }
func (s coreSecretStore) Delete(key string) error       { return s.secrets.Delete(key) }

func profileEqual(a, b accountwire.Profile) bool {
	return a.ID == b.ID &&
		a.Email == b.Email &&
		a.Created.Equal(b.Created) &&
		slices.Equal(a.Identities, b.Identities)
}

func (a *Account) now() time.Time {
	if a.opts.Now != nil {
		return a.opts.Now()
	}
	return time.Now()
}

func (a *Account) appleProvider() string {
	if a.opts.AppleProvider != "" {
		return a.opts.AppleProvider
	}
	return defaultAppleProvider
}

func (a *Account) miniProgramProvider(platform core.MiniProgramPlatform) string {
	if a.opts.MiniProgramProvider != nil {
		if p := a.opts.MiniProgramProvider(platform); p != "" {
			return p
		}
	}
	return string(platform)
}

func (a *Account) appleUserKey() string {
	if a.opts.SecretsKey == "" {
		return ""
	}
	return a.opts.SecretsKey + ".apple_user"
}

func (a *Account) syncSignals() {
	if a.cx == nil || a.profileSig == nil || a.signedInSig == nil {
		return
	}
	a.cx.Post(func() {
		a.mu.Lock()
		p := cloneProfile(a.profile)
		signedIn := !a.session.IsZero()
		a.mu.Unlock()
		a.profileSig.Set(p)
		a.signedInSig.Set(signedIn)
	})
}

func cloneProfile(p accountwire.Profile) accountwire.Profile {
	p.Identities = slices.Clone(p.Identities)
	return p
}

// OnSignedOut registers fn to be called whenever the account signs out (explicitly, because the service rejected the session, or because Apple revoked the credential). It returns a stop function that unregisters fn.
func (a *Account) OnSignedOut(fn func(SignOutReason)) (stop func()) {
	if fn == nil {
		return func() {}
	}
	a.mu.Lock()
	a.nextListener++
	id := a.nextListener
	a.listeners = append(a.listeners, signOutListener{id: id, fn: fn})
	a.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			a.mu.Lock()
			for i, l := range a.listeners {
				if l.id == id {
					a.listeners = slices.Delete(a.listeners, i, i+1)
					break
				}
			}
			a.mu.Unlock()
		})
	}
}

func (a *Account) notifySignedOut(reason SignOutReason) {
	a.mu.Lock()
	if len(a.listeners) == 0 {
		a.mu.Unlock()
		return
	}
	fns := make([]func(SignOutReason), len(a.listeners))
	for i, l := range a.listeners {
		fns[i] = l.fn
	}
	cx := a.cx
	a.mu.Unlock()

	run := func() {
		for _, fn := range fns {
			fn(reason)
		}
	}
	if cx != nil {
		cx.Post(run)
		return
	}
	run()
}

// ProfileID returns the signed-in account's ID, or "" before the first token or after SignOut.
func (a *Account) ProfileID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.accountID
}

// ProfileSignal returns the reactive signal holding the current account profile for NSGo views, or nil when Account was created without a *core.Scope.
func (a *Account) ProfileSignal() *core.Signal[accountwire.Profile] {
	return a.profileSig
}

// CurrentProfile returns the currently cached account profile. On a scope-backed Account it reads ProfileSignal so views and effects update on sign-in, linking, conflict switches and sign-out.
func (a *Account) CurrentProfile() accountwire.Profile {
	if a.profileSig != nil {
		return cloneProfile(a.profileSig.Get())
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return cloneProfile(a.profile)
}

// SignedIn reports whether the account currently holds a session. On a scope-backed Account it reads a signal so views and effects update on sign-in and sign-out.
func (a *Account) SignedIn() bool {
	if a.signedInSig != nil {
		return a.signedInSig.Get()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.session.IsZero()
}

// Token returns a game-server token, refreshing it when it expires within the refresh margin; concurrent callers wait for one refresh. When AutoGuest is enabled and no session has been stored or signed out, the first Token call creates a guest account once for concurrent callers. It returns ErrSignedOut without a session, and signs out when the service no longer accepts the session.
func (a *Account) Token(ctx context.Context) (string, error) {
	for {
		a.mu.Lock()
		if !a.token.IsZero() && a.now().Add(a.opts.RefreshMargin).Before(a.expires) {
			tok := a.token.Reveal()
			a.mu.Unlock()
			return tok, nil
		}
		if a.session.IsZero() && (!a.opts.AutoGuest || a.signedOut) {
			a.mu.Unlock()
			return "", ErrSignedOut
		}
		if err := ctx.Err(); err != nil {
			a.mu.Unlock()
			return "", err
		}
		f := a.flight
		if f == nil {
			flightCtx, cancel := context.WithCancel(context.Background())
			f = &tokenFlight{
				done:    make(chan struct{}),
				cancel:  cancel,
				waiters: 1,
			}
			a.flight = f
			session := a.session.Reveal()
			gen := a.gen
			needGuest := session == ""
			a.mu.Unlock()

			go func() {
				defer cancel()
				var tok string
				var stale bool
				var err error
				if needGuest {
					tok, stale, err = a.createGuestAndToken(flightCtx, gen)
				} else {
					tok, stale, err = a.refresh(flightCtx, session, gen)
				}
				a.mu.Lock()
				f.tok = tok
				f.err = err
				f.stale = stale
				if a.flight == f {
					a.flight = nil
				}
				close(f.done)
				a.mu.Unlock()
			}()
		} else {
			f.waiters++
			a.mu.Unlock()
		}

		select {
		case <-f.done:
			if f.stale {
				continue
			}
			if f.err != nil {
				return "", f.err
			}
			return f.tok, nil
		case <-ctx.Done():
			a.mu.Lock()
			f.waiters--
			if f.waiters == 0 {
				if a.flight == f {
					a.flight = nil
				}
				f.cancel()
			}
			a.mu.Unlock()
			return "", ctx.Err()
		}
	}
}

func (a *Account) revokeSessionAsync(session string) {
	if session == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), appleRevokeSignOutWindow)
		defer cancel()
		_ = a.request(ctx, "/v1/signout", map[string]string{"session": session}, nil)
	}()
}

func (a *Account) createGuestAndToken(ctx context.Context, gen uint64) (tok string, stale bool, err error) {
	var c credentials
	if err := a.request(ctx, "/v1/guest", map[string]string{}, &c); err != nil {
		a.mu.Lock()
		changed := a.gen != gen
		a.mu.Unlock()
		if changed {
			return "", true, nil
		}
		return "", false, err
	}
	if c.Session == "" || c.Token == "" {
		return "", false, errors.New("liveops: account service returned incomplete credentials")
	}
	outTok := c.Token
	outExpires := c.Expires
	if a.opts.Audience != "" {
		var rc credentials
		if err := a.request(ctx, "/v1/refresh", map[string]string{"session": c.Session, "audience": a.opts.Audience}, &rc); err != nil {
			a.revokeSessionAsync(c.Session)
			a.mu.Lock()
			changed := a.gen != gen
			a.mu.Unlock()
			if changed {
				return "", true, nil
			}
			return "", false, err
		}
		if rc.Token == "" {
			a.revokeSessionAsync(c.Session)
			return "", false, errors.New("liveops: account service returned incomplete credentials")
		}
		outTok = rc.Token
		outExpires = rc.Expires
	}

	a.secretsMu.Lock()
	a.mu.Lock()
	if a.gen != gen {
		a.mu.Unlock()
		a.secretsMu.Unlock()
		a.revokeSessionAsync(c.Session)
		return "", true, nil
	}
	a.mu.Unlock()

	if err := a.persistSessionLocked(c.Session, ""); err != nil {
		a.secretsMu.Unlock()
		a.revokeSessionAsync(c.Session)
		return "", false, err
	}

	a.mu.Lock()
	a.session = accountwire.NewSecret(c.Session)
	a.accountID = c.Account
	a.profile = accountwire.Profile{Account: accountwire.Account{ID: c.Account}}
	a.appleUser = ""
	a.token = accountwire.NewSecret(outTok)
	a.expires = outExpires
	a.signedOut = false
	a.gen++
	a.mu.Unlock()
	a.secretsMu.Unlock()

	a.syncSignals()
	return outTok, false, nil
}

func (a *Account) refresh(ctx context.Context, session string, gen uint64) (tok string, stale bool, err error) {
	var out credentials
	err = a.request(ctx, "/v1/refresh", map[string]string{"session": session, "audience": a.opts.Audience}, &out)
	if err != nil {
		if errors.Is(err, ErrSignedOut) {
			a.signOutLocal(gen, true, "", SignOutSessionRevoked)
		}
		a.mu.Lock()
		changed := a.gen != gen
		a.mu.Unlock()
		if changed {
			return "", true, nil
		}
		return "", false, err
	}
	if out.Token == "" {
		return "", false, errors.New("liveops: account service returned incomplete credentials")
	}
	a.mu.Lock()
	// A SignOut or sign-in while the refresh was in flight replaced the session; its result must not bring back the old account.
	if a.gen != gen || a.session.Reveal() != session {
		a.mu.Unlock()
		return "", true, nil
	}
	updated := false
	a.accountID = out.Account
	if a.profile.ID != out.Account {
		a.profile = accountwire.Profile{Account: accountwire.Account{ID: out.Account}}
		updated = true
	}
	a.token = accountwire.NewSecret(out.Token)
	a.expires = out.Expires
	a.mu.Unlock()
	if updated {
		a.syncSignals()
	}
	return out.Token, false, nil
}

// ChildMode reports whether this Account is linked to an AgeGate currently in child mode.
// While true, email registration, email sign-in and email linking are refused so only email-free
// guest accounts are created.
func (a *Account) ChildMode() bool {
	return a != nil && a.opts.AgeGate != nil && a.opts.AgeGate.ChildMode()
}

// CreateGuest creates a guest account and saves the new session to the keychain.
func (a *Account) CreateGuest(ctx context.Context) error {
	var c credentials
	if err := a.request(ctx, "/v1/guest", map[string]string{}, &c); err != nil {
		return err
	}
	_, err := a.accept(c, "", accountwire.Profile{})
	return err
}

// SignInEmail signs in with an email address and password and saves the new session.
// Returns ErrChildModeRestricted when AccountOptions.AgeGate is in child mode.
func (a *Account) SignInEmail(ctx context.Context, email, password string) error {
	if a.ChildMode() {
		return ErrChildModeRestricted
	}
	var c credentials
	if err := a.request(ctx, "/v1/signin/email", map[string]string{"email": email, "password": password}, &c); err != nil {
		return err
	}
	_, err := a.accept(c, "", accountwire.Profile{})
	return err
}

// Register creates an email account and signs it in.
// Returns ErrChildModeRestricted when AccountOptions.AgeGate is in child mode.
func (a *Account) Register(ctx context.Context, email, password string) error {
	if a.ChildMode() {
		return ErrChildModeRestricted
	}
	var c credentials
	if err := a.request(ctx, "/v1/register", map[string]string{"email": email, "password": password}, &c); err != nil {
		return err
	}
	_, err := a.accept(c, "", accountwire.Profile{})
	return err
}

// SignInIdentity signs in with a provider credential and saves the new session.
func (a *Account) SignInIdentity(ctx context.Context, provider, credential string) error {
	var c credentials
	if err := a.request(ctx, "/v1/signin/identity", map[string]string{"provider": provider, "credential": credential}, &c); err != nil {
		return err
	}
	_, err := a.accept(c, "", accountwire.Profile{})
	return err
}

// SignInWithApple shows the system Sign in with Apple flow through the scope, signs in to the account service with the identity token, saves the session and records the Apple user ID for revocation checks. Call off the engine goroutine.
// In child mode, Email and FullName scopes are cleared before invoking the system sheet.
func (a *Account) SignInWithApple(ctx context.Context, opts core.AppleSignInOptions) error {
	if a.ChildMode() {
		opts.Email = false
		opts.FullName = false
	}
	cred, err := a.requestAppleCredential(ctx, opts)
	if err != nil {
		return err
	}
	var c credentials
	if err := a.request(ctx, "/v1/signin/identity", map[string]string{
		"provider":   a.appleProvider(),
		"credential": cred.IdentityToken,
	}, &c); err != nil {
		return err
	}
	_, err = a.accept(c, cred.User, accountwire.Profile{})
	return err
}

// SignInMiniProgram asks the mini program host (WeChat, QQ, Douyin or Alipay) for a login code through the scope, signs in to the account service and saves the session. Call off the engine goroutine.
func (a *Account) SignInMiniProgram(ctx context.Context, opts core.MiniProgramSignInOptions) error {
	cred, err := a.requestMiniProgramCredential(ctx, opts)
	if err != nil {
		return err
	}
	var c credentials
	if err := a.request(ctx, "/v1/signin/identity", map[string]string{
		"provider":   a.miniProgramProvider(cred.Platform),
		"credential": cred.Code,
	}, &c); err != nil {
		return err
	}
	_, err = a.accept(c, "", accountwire.Profile{})
	return err
}

// LinkEmail adds an email/password login to the current account.
// Returns ErrChildModeRestricted when AccountOptions.AgeGate is in child mode.
func (a *Account) LinkEmail(ctx context.Context, email, password string) error {
	if a.ChildMode() {
		return ErrChildModeRestricted
	}
	tok, gen, err := a.serviceToken(ctx)
	if err != nil {
		return err
	}
	if err := a.requestWithToken(ctx, "/v1/link/email", map[string]string{"email": email, "password": password}, nil, tok); err != nil {
		return err
	}
	a.refreshCachedProfile(ctx, tok, gen)
	return nil
}

// LinkIdentity links a provider credential to the current account. It returns an *AccountConflict holding both accounts' profiles when the identity already belongs to another account; pass that conflict to ResolveConflict with KeepCurrent or SwitchToExisting to apply the player's choice.
func (a *Account) LinkIdentity(ctx context.Context, provider, credential string) error {
	return a.linkIdentity(ctx, provider, credential, "")
}

// LinkWithApple runs Sign in with Apple through the scope and links the identity token to the current account. It returns an *AccountConflict when another account already owns the Apple identity, and records the Apple user ID for revocation checks when linked or switched to. Call off the engine goroutine.
// In child mode, Email and FullName scopes are cleared before invoking the system sheet.
func (a *Account) LinkWithApple(ctx context.Context, opts core.AppleSignInOptions) error {
	if a.ChildMode() {
		opts.Email = false
		opts.FullName = false
	}
	cred, err := a.requestAppleCredential(ctx, opts)
	if err != nil {
		return err
	}
	return a.linkIdentity(ctx, a.appleProvider(), cred.IdentityToken, cred.User)
}

// LinkMiniProgram asks the mini program host for a login code through the scope and links it to the current account. It returns an *AccountConflict when another account already owns the mini program identity. Call off the engine goroutine.
func (a *Account) LinkMiniProgram(ctx context.Context, opts core.MiniProgramSignInOptions) error {
	cred, err := a.requestMiniProgramCredential(ctx, opts)
	if err != nil {
		return err
	}
	return a.linkIdentity(ctx, a.miniProgramProvider(cred.Platform), cred.Code, "")
}

func (a *Account) linkIdentity(ctx context.Context, provider, credential, appleUser string) error {
	tok, gen, err := a.serviceToken(ctx)
	if err != nil {
		return err
	}
	err = a.requestWithToken(ctx, "/v1/link/identity", map[string]string{"provider": provider, "credential": credential}, nil, tok)
	if err == nil {
		if appleUser != "" {
			a.secretsMu.Lock()
			a.mu.Lock()
			matched := a.gen == gen
			if matched {
				a.appleUser = appleUser
			}
			a.mu.Unlock()
			if matched && a.opts.Secrets != nil {
				if key := a.appleUserKey(); key != "" {
					_ = a.opts.Secrets.Set(key, appleUser)
				}
			}
			a.secretsMu.Unlock()
		}
		a.refreshCachedProfile(ctx, tok, gen)
		return nil
	}
	var conflict *AccountConflict
	if !errors.As(err, &conflict) {
		return err
	}
	if conflict.state == nil {
		conflict.state = &conflictState{}
	}
	conflict.state.credential = accountwire.NewSecret(credential)
	conflict.state.appleUser = appleUser
	if !conflict.state.probe {
		return conflict
	}

	// Fetch the current account's profile using the service token already obtained.
	if cur, perr := a.fetchProfileWithToken(ctx, tok); perr == nil {
		conflict.Current = cur
		a.storeCachedProfile(cur, gen)
	} else {
		a.mu.Lock()
		conflict.Current = cloneProfile(a.profile)
		if conflict.Current.ID == "" {
			conflict.Current.ID = a.accountID
		}
		a.mu.Unlock()
	}

	// Sign in temporarily to inspect the existing account's profile without disturbing the current session or keychain.
	var existingCreds credentials
	if serr := a.request(ctx, "/v1/signin/identity", map[string]string{"provider": provider, "credential": credential}, &existingCreds); serr == nil && existingCreds.Session != "" {
		conflict.state.existingAccount = existingCreds.Account
		conflict.state.existingSession = accountwire.NewSecret(existingCreds.Session)
		conflict.state.existingToken = accountwire.NewSecret(existingCreds.Token)
		conflict.state.existingExpires = existingCreds.Expires
		var existingSvc credentials
		if rerr := a.request(ctx, "/v1/refresh", map[string]string{"session": existingCreds.Session, "audience": accountwire.ServiceAudience}, &existingSvc); rerr == nil && existingSvc.Token != "" {
			if existingProf, perr := a.fetchProfileWithToken(ctx, existingSvc.Token); perr == nil {
				conflict.Existing = existingProf
			}
		}
		if conflict.Existing.ID == "" {
			conflict.Existing = accountwire.Profile{Account: accountwire.Account{ID: existingCreds.Account}}
		}
	}
	return conflict
}

// ResolveConflict applies choice (KeepCurrent or SwitchToExisting) to an AccountConflict returned by LinkIdentity, LinkWithApple or LinkMiniProgram.
// KeepCurrent leaves the current account signed in and revokes any temporary session opened to inspect the existing account.
// SwitchToExisting saves the existing account's session in the keychain, updates the profile signal and revokes the previous session.
func (a *Account) ResolveConflict(ctx context.Context, conflict *AccountConflict, choice ConflictChoice) error {
	if conflict == nil {
		return errors.New("liveops: nil account conflict")
	}
	if choice != KeepCurrent && choice != SwitchToExisting {
		return fmt.Errorf("liveops: unknown conflict choice %d", choice)
	}
	st := conflict.state
	if st == nil {
		if choice == KeepCurrent {
			return nil
		}
		return errors.New("liveops: account conflict has no credentials to switch to")
	}
	st.mu.Lock()
	if st.resolved || st.resolving {
		st.mu.Unlock()
		return ErrConflictResolved
	}
	st.resolving = true
	existing := credentials{
		Account: st.existingAccount,
		Session: st.existingSession.Reveal(),
		Token:   st.existingToken.Reveal(),
		Expires: st.existingExpires,
	}
	existingProfile := cloneProfile(conflict.Existing)
	provider := conflict.Provider
	cred := st.credential.Reveal()
	appleUser := st.appleUser
	st.mu.Unlock()

	finish := func(committed bool) {
		st.mu.Lock()
		st.resolving = false
		if committed {
			st.resolved = true
			st.existingSession = accountwire.Secret{}
			st.existingToken = accountwire.Secret{}
			st.credential = accountwire.Secret{}
		}
		st.mu.Unlock()
	}

	if choice == KeepCurrent {
		finish(true)
		if existing.Session != "" {
			_ = a.request(ctx, "/v1/signout", map[string]string{"session": existing.Session}, nil)
		}
		return nil
	}

	fetchedFresh := false
	if existing.Session == "" {
		if provider == "" || cred == "" {
			finish(false)
			return errors.New("liveops: account conflict has no credentials to switch to")
		}
		if err := a.request(ctx, "/v1/signin/identity", map[string]string{"provider": provider, "credential": cred}, &existing); err != nil {
			finish(false)
			return err
		}
		fetchedFresh = true
	}

	oldSession, err := a.accept(existing, appleUser, existingProfile)
	if err != nil {
		if fetchedFresh && existing.Session != "" {
			a.revokeSessionAsync(existing.Session)
		}
		finish(false)
		return err
	}
	finish(true)

	if fetchedFresh && existingProfile.Email == "" && len(existingProfile.Identities) == 0 {
		if tok, gen, err := a.serviceToken(ctx); err == nil {
			a.refreshCachedProfile(ctx, tok, gen)
		}
	}
	if oldSession != "" && oldSession != existing.Session {
		_ = a.request(ctx, "/v1/signout", map[string]string{"session": oldSession}, nil)
	}
	return nil
}

// SignOut forgets the session and token, deletes the saved session from the keychain, notifies OnSignedOut listeners and revokes the session on the service.
func (a *Account) SignOut(ctx context.Context) error {
	sess := a.signOutLocal(0, false, "", SignOutExplicit)
	if sess == "" {
		return nil
	}
	return a.request(ctx, "/v1/signout", map[string]string{"session": sess}, nil)
}

func (a *Account) signOutLocal(expectGen uint64, checkGen bool, expectAppleUser string, reason SignOutReason) string {
	a.secretsMu.Lock()
	a.mu.Lock()
	if checkGen && a.gen != expectGen {
		a.mu.Unlock()
		a.secretsMu.Unlock()
		return ""
	}
	if expectAppleUser != "" && a.appleUser != expectAppleUser {
		a.mu.Unlock()
		a.secretsMu.Unlock()
		return ""
	}
	wasSignedIn := !a.session.IsZero()
	sess := a.session.Reveal()
	a.session = accountwire.Secret{}
	a.token = accountwire.Secret{}
	a.expires = time.Time{}
	a.accountID = ""
	a.profile = accountwire.Profile{}
	a.appleUser = ""
	a.signedOut = true
	a.gen++
	a.flight = nil
	a.mu.Unlock()

	if a.opts.Secrets != nil && a.opts.SecretsKey != "" {
		_ = a.opts.Secrets.Delete(a.opts.SecretsKey)
		if appleKey := a.appleUserKey(); appleKey != "" {
			_ = a.opts.Secrets.Delete(appleKey)
		}
	}
	a.secretsMu.Unlock()

	a.syncSignals()
	if wasSignedIn {
		a.notifySignedOut(reason)
	}
	return sess
}

// CheckAppleCredential asks Sign in with Apple for the state of the linked Apple user (if any) and signs out with SignOutAppleRevoked when Apple reports AppleCredentialRevoked. NewAccountForScope runs this automatically on startup and whenever the app returns to the foreground.
func (a *Account) CheckAppleCredential() {
	if a.cx == nil {
		return
	}
	a.cx.Post(a.checkAppleCredentialOnScope)
}

func (a *Account) checkAppleCredentialOnScope() {
	if a.cx == nil {
		return
	}
	a.mu.Lock()
	user := a.appleUser
	gen := a.gen
	hasSession := !a.session.IsZero()
	a.mu.Unlock()
	if user == "" || !hasSession {
		return
	}
	a.cx.AppleCredentialState(user, func(state core.AppleCredentialState, err error) {
		if err != nil || state != core.AppleCredentialRevoked {
			return
		}
		sess := a.signOutLocal(gen, true, user, SignOutAppleRevoked)
		if sess != "" {
			a.revokeSessionAsync(sess)
		}
	})
}

func (a *Account) requestAppleCredential(ctx context.Context, opts core.AppleSignInOptions) (core.AppleCredential, error) {
	if a.cx == nil {
		return core.AppleCredential{}, ErrNoScope
	}
	if err := ctx.Err(); err != nil {
		return core.AppleCredential{}, err
	}
	if err := a.scopeCtx.Err(); err != nil {
		return core.AppleCredential{}, err
	}
	type result struct {
		cred core.AppleCredential
		err  error
	}
	ch := make(chan result, 1)
	a.cx.Post(func() {
		if ctx.Err() != nil || a.scopeCtx.Err() != nil {
			return
		}
		a.cx.SignInWithApple(opts, func(cred core.AppleCredential, err error) {
			select {
			case ch <- result{cred: cred, err: err}:
			default:
			}
		})
	})
	select {
	case res := <-ch:
		return res.cred, res.err
	case <-ctx.Done():
		return core.AppleCredential{}, ctx.Err()
	case <-a.scopeCtx.Done():
		return core.AppleCredential{}, a.scopeCtx.Err()
	}
}

func (a *Account) requestMiniProgramCredential(ctx context.Context, opts core.MiniProgramSignInOptions) (core.MiniProgramCredential, error) {
	if a.cx == nil {
		return core.MiniProgramCredential{}, ErrNoScope
	}
	if err := ctx.Err(); err != nil {
		return core.MiniProgramCredential{}, err
	}
	if err := a.scopeCtx.Err(); err != nil {
		return core.MiniProgramCredential{}, err
	}
	type result struct {
		cred core.MiniProgramCredential
		err  error
	}
	ch := make(chan result, 1)
	a.cx.Post(func() {
		if ctx.Err() != nil || a.scopeCtx.Err() != nil {
			return
		}
		a.cx.SignInMiniProgram(opts, func(cred core.MiniProgramCredential, err error) {
			select {
			case ch <- result{cred: cred, err: err}:
			default:
			}
		})
	})
	select {
	case res := <-ch:
		return res.cred, res.err
	case <-ctx.Done():
		return core.MiniProgramCredential{}, ctx.Err()
	case <-a.scopeCtx.Done():
		return core.MiniProgramCredential{}, a.scopeCtx.Err()
	}
}

func (a *Account) accept(c credentials, appleUser string, prof accountwire.Profile) (string, error) {
	if c.Session == "" || c.Token == "" {
		return "", errors.New("liveops: account service returned incomplete credentials")
	}
	if prof.ID == "" {
		prof = accountwire.Profile{Account: accountwire.Account{ID: c.Account}}
	}
	a.secretsMu.Lock()
	if err := a.persistSessionLocked(c.Session, appleUser); err != nil {
		a.secretsMu.Unlock()
		return "", err
	}
	a.mu.Lock()
	prevSession := a.session.Reveal()
	a.session = accountwire.NewSecret(c.Session)
	a.accountID = c.Account
	a.profile = cloneProfile(prof)
	a.appleUser = appleUser
	a.signedOut = false
	a.gen++
	a.flight = nil
	// A sign-in returns a token for the game servers' audience. Keep it only when that is the audience Token hands out; otherwise the first Token call refreshes for opts.Audience, since a service such as cloudsave refuses a game-server token.
	if a.opts.Audience == "" {
		a.token = accountwire.NewSecret(c.Token)
		a.expires = c.Expires
	} else {
		a.token = accountwire.Secret{}
		a.expires = time.Time{}
	}
	a.mu.Unlock()
	a.secretsMu.Unlock()
	a.syncSignals()
	return prevSession, nil
}

func (a *Account) persistSessionLocked(session, appleUser string) error {
	if a.opts.Secrets == nil || a.opts.SecretsKey == "" {
		return nil
	}
	if err := a.opts.Secrets.Set(a.opts.SecretsKey, session); err != nil {
		return err
	}
	if appleKey := a.appleUserKey(); appleKey != "" {
		if appleUser != "" {
			if err := a.opts.Secrets.Set(appleKey, appleUser); err != nil {
				return err
			}
		} else {
			_ = a.opts.Secrets.Delete(appleKey)
		}
	}
	return nil
}

type credentials struct {
	Account, Session, Token string
	Expires                 time.Time
}

type conflictState struct {
	probe           bool
	existingAccount string
	existingSession accountwire.Secret
	existingToken   accountwire.Secret
	existingExpires time.Time
	credential      accountwire.Secret
	appleUser       string
	mu              sync.Mutex
	resolving       bool
	resolved        bool
}

// AccountConflict identifies a provider identity already owned by another account.
// Current holds the currently signed-in account's profile and Existing holds the profile of the account that already owns the identity.
type AccountConflict struct {
	Provider string
	Current  accountwire.Profile
	Existing accountwire.Profile

	state *conflictState
}

// Error names the provider whose identity belongs to another account.
func (e *AccountConflict) Error() string {
	return fmt.Sprintf("liveops: identity %q belongs to another account", e.Provider)
}

// Profile returns the signed-in account profile from the account service and updates the cached profile signal.
func (a *Account) Profile(ctx context.Context) (accountwire.Profile, error) {
	tok, gen, err := a.serviceToken(ctx)
	if err != nil {
		return accountwire.Profile{}, err
	}
	p, err := a.fetchProfileWithToken(ctx, tok)
	if err != nil {
		return accountwire.Profile{}, err
	}
	a.storeCachedProfile(p, gen)
	return p, nil
}

func (a *Account) fetchProfileWithToken(ctx context.Context, token string) (accountwire.Profile, error) {
	var out struct {
		Account, Email, Created string
		Guest                   bool
		Identities              []accountwire.Identity
	}
	if err := a.requestWithToken(ctx, "/v1/me", nil, &out, token); err != nil {
		return accountwire.Profile{}, err
	}
	created, _ := time.Parse(time.RFC3339Nano, out.Created)
	return accountwire.Profile{
		Account:    accountwire.Account{ID: out.Account, Email: out.Email, Created: created},
		Identities: out.Identities,
	}, nil
}

func (a *Account) refreshCachedProfile(ctx context.Context, token string, gen uint64) {
	if p, err := a.fetchProfileWithToken(ctx, token); err == nil {
		a.storeCachedProfile(p, gen)
	}
}

func (a *Account) storeCachedProfile(p accountwire.Profile, gen uint64) {
	a.mu.Lock()
	updated := a.gen == gen
	if updated {
		a.accountID = p.ID
		a.profile = cloneProfile(p)
	}
	a.mu.Unlock()
	if updated {
		a.syncSignals()
	}
}

func (a *Account) serviceToken(ctx context.Context) (string, uint64, error) {
	a.mu.Lock()
	session := a.session.Reveal()
	gen := a.gen
	a.mu.Unlock()
	if session == "" {
		return "", 0, ErrSignedOut
	}
	var c credentials
	if err := a.request(ctx, "/v1/refresh", map[string]string{"session": session, "audience": accountwire.ServiceAudience}, &c); err != nil {
		if errors.Is(err, ErrSignedOut) {
			a.signOutLocal(gen, true, "", SignOutSessionRevoked)
		}
		return "", 0, err
	}
	return c.Token, gen, nil
}

func (a *Account) request(ctx context.Context, path string, body any, out any) error {
	return a.doRequest(ctx, path, body, out, "")
}

func (a *Account) requestWithToken(ctx context.Context, path string, body, out any, token string) error {
	return a.doRequest(ctx, path, body, out, token)
}

func (a *Account) doRequest(ctx context.Context, path string, body, out any, token string) error {
	base := strings.TrimRight(a.opts.URL, "/")
	if base == "" {
		return errors.New("liveops: account URL is empty")
	}
	method := http.MethodPost
	var reqBody io.Reader
	if path == "/v1/me" {
		method = http.MethodGet
	} else {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reqBody = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, reqBody)
	if err != nil {
		return err
	}
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.opts.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized {
		return ErrSignedOut
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxAccountResponseBytes))
		return decodeAccountError(path, body, resp.StatusCode, resp.Status, raw)
	}
	if out != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, maxAccountResponseBytes)).Decode(out)
	}
	return nil
}

func decodeAccountError(path string, body any, statusCode int, status string, raw []byte) error {
	var errResp struct {
		Error  string `json:"error"`
		Until  string `json:"until"`
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(raw, &errResp)

	if statusCode == http.StatusConflict && path == "/v1/link/identity" {
		switch errResp.Error {
		case "already_linked":
			return fmt.Errorf("liveops: account service: %w", accountwire.ErrAlreadyLinked)
		case "taken":
			provider, _ := body.(map[string]string)
			return &AccountConflict{Provider: provider["provider"], state: &conflictState{probe: true}}
		case "":
			provider, _ := body.(map[string]string)
			return &AccountConflict{Provider: provider["provider"], state: &conflictState{}}
		}
	}

	switch errResp.Error {
	case "guests_disabled":
		return fmt.Errorf("liveops: account service: %w", accountwire.ErrGuestsDisabled)
	case "suspended":
		sus := &accountwire.SuspendedError{Reason: errResp.Reason}
		if errResp.Until != "" {
			if t, err := time.Parse(time.RFC3339Nano, errResp.Until); err == nil {
				sus.Until = t
			}
		}
		return sus
	case "not_found":
		return fmt.Errorf("liveops: account service: %w", accountwire.ErrNotFound)
	case "taken":
		return fmt.Errorf("liveops: account service: %w", accountwire.ErrTaken)
	case "already_linked":
		return fmt.Errorf("liveops: account service: %w", accountwire.ErrAlreadyLinked)
	case "last_credential":
		return fmt.Errorf("liveops: account service: %w", accountwire.ErrLastCredential)
	case "invalid_email":
		return fmt.Errorf("liveops: account service: %w", accountwire.ErrInvalidEmail)
	case "weak_password":
		return fmt.Errorf("liveops: account service: %w", accountwire.ErrWeakPassword)
	case "unknown_provider":
		return fmt.Errorf("liveops: account service: %w", accountwire.ErrUnknownProvider)
	case "unknown_audience":
		return fmt.Errorf("liveops: account service: %w", accountwire.ErrUnknownAudience)
	}
	if errResp.Error != "" {
		return fmt.Errorf("liveops: account service: %s (%s)", status, errResp.Error)
	}
	return fmt.Errorf("liveops: account service: %s", status)
}
