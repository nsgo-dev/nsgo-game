package liveops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
)

// Hostbridge lifecycle event names defined by pkg/hostbridge (#1486).
const (
	portalEventLoaded        = "loaded"
	portalEventGameplayStart = "gameplayStart"
	portalEventGameplayStop  = "gameplayStop"
)

// PortalProvider identifies a web-game hosting portal. PortalNone is safe on
// native targets and in tests.
type PortalProvider uint8

// The supported portals.
const (
	// PortalNone is no portal: every Portal method does nothing.
	PortalNone PortalProvider = iota
	// PortalPoki is Poki (HTML5 SDK).
	PortalPoki
	// PortalCrazyGames is CrazyGames (SDK v3).
	PortalCrazyGames
)

// String returns the canonical lowercase portal provider name: "none", "poki",
// or "crazygames".
func (p PortalProvider) String() string {
	switch p {
	case PortalPoki:
		return "poki"
	case PortalCrazyGames:
		return "crazygames"
	default:
		return "none"
	}
}

// ParsePortalProvider parses a portal provider name ("none", "poki", or
// "crazygames", case-insensitive). Empty string maps to PortalNone.
func ParsePortalProvider(name string) (PortalProvider, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "none":
		return PortalNone, nil
	case "poki":
		return PortalPoki, nil
	case "crazygames":
		return PortalCrazyGames, nil
	default:
		return PortalNone, fmt.Errorf("liveops: unknown portal provider %q", name)
	}
}

// DetectPortalProvider identifies a known web portal from a hostname or URL.
// It returns PortalNone for local hosts, unknown sites, or empty input.
func DetectPortalProvider(hostOrURL string) PortalProvider {
	host := extractHostname(hostOrURL)
	if host == "" {
		return PortalNone
	}
	if matchHostSuffix(host, "poki.com") ||
		matchHostSuffix(host, "poki-gdn.com") ||
		matchHostSuffix(host, "poki.io") ||
		matchHostSuffix(host, "poki-user-content.com") {
		return PortalPoki
	}
	if matchHostSuffix(host, "crazygames.com") ||
		matchHostSuffix(host, "crazygames.net") ||
		matchHostSuffix(host, "1001juegos.com") ||
		matchHostSuffix(host, "crazygames-gameframe.com") {
		return PortalCrazyGames
	}
	return PortalNone
}

func detectPortalFromPage(hostname, referrer string, hasPokiSDK, hasCrazyGamesSDK bool) PortalProvider {
	if p := DetectPortalProvider(hostname); p != PortalNone {
		return p
	}
	if p := DetectPortalProvider(referrer); p != PortalNone {
		return p
	}
	if hasPokiSDK {
		return PortalPoki
	}
	if hasCrazyGamesSDK {
		return PortalCrazyGames
	}
	return PortalNone
}

func extractHostname(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		s = u.Hostname()
	} else {
		// Strip path if any, then port.
		if idx := strings.IndexByte(s, '/'); idx >= 0 {
			s = s[:idx]
		}
		if host, _, ok := strings.Cut(s, ":"); ok {
			s = host
		}
	}
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
}

func matchHostSuffix(host, domain string) bool {
	return host == domain || strings.HasSuffix(host, "."+domain)
}

// PortalSDK is the small provider seam used by Portal. Web adapters call the
// corresponding JavaScript SDK methods, while tests can use a deterministic fake.
type PortalSDK interface {
	LoadingFinished(context.Context) error
	GameplayStart(context.Context) error
	GameplayStop(context.Context) error
	CommercialBreak(context.Context) error
	RewardedBreak(context.Context) (bool, error)
}

// PortalInitializer is an optional extension of PortalSDK for adapters that
// load a remote script or run an asynchronous SDK init handshake.
type PortalInitializer interface {
	Init(context.Context) error
}

// PortalLoadingStarter is an optional extension of PortalSDK for portals such
// as CrazyGames that distinguish loading start from loading stop.
type PortalLoadingStarter interface {
	LoadingStart(context.Context) error
}

// PortalHappytime is an optional extension of PortalSDK for portals such as
// CrazyGames that expose a positive-moment celebration call (SDK.game.happytime).
type PortalHappytime interface {
	Happytime(context.Context) error
}

// PortalAudioState is an optional extension of PortalSDK for portals such as
// CrazyGames that expose a host-controlled audio mute flag (muteAudio) and
// notify the game when it changes.
type PortalAudioState interface {
	AudioMuted() bool
	OnAudioMuteChange(fn func(muted bool)) (unsubscribe func())
}

// PortalOptions configures a Portal created by NewPortal.
type PortalOptions struct {
	// Provider explicitly selects a portal provider. When PortalNone, Config
	// (from game.yaml's portal.provider) or AutoDetect selects the provider.
	Provider PortalProvider
	// Config is the provider name from game.yaml: "auto", "none", "poki", or
	// "crazygames". Empty behaves like "none" unless AutoDetect is true.
	Config string
	// ScriptURL optionally overrides the web SDK script URL loaded on js/wasm.
	ScriptURL string
	// AutoDetect enables browser page-host detection on js/wasm when Provider
	// is PortalNone and Config is empty or "auto".
	AutoDetect bool
	// SDK overrides the provider SDK adapter (useful in tests). When nil,
	// NewPortal creates the web adapter on js/wasm and falls back to PortalNone
	// off the web so desktop, mobile, and test builds are a safe no-op.
	SDK PortalSDK
	// Bridge connects the portal to the game's hostbridge.Bridge so pause,
	// audio mute, loading, and gameplay start/stop build on #1486 instead of
	// duplicating lifecycle wiring.
	Bridge BreakBridge
	// Actions is reset before every commercial or rewarded break so held keys
	// or touch buttons never leak across ads.
	Actions *input.Actions
	// Hooks supplies or augments pause, mute, and input-reset hooks. When
	// Bridge or Actions are set, NewPortal composes them with Hooks.
	Hooks BreakHooks
	// Timeout bounds each SDK call (10 seconds when zero).
	Timeout time.Duration
}

// ErrPortalTimeout is the error of a portal SDK call that ran past Portal.Timeout.
var ErrPortalTimeout = context.DeadlineExceeded

// ErrPortalBusy is returned when Break, Rewarded, BreakAsync, or RewardedAsync
// is called while another portal ad break is already active.
var ErrPortalBusy = errors.New("liveops: a portal break is already active")

// Portal coordinates portal SDK calls with the game pause, audio and input
// lifecycle. Provider and SDK select the portal; Timeout bounds each SDK call
// (10 seconds when zero), and Portal restores game state even if the SDK never
// returns before Timeout elapses.
type Portal struct {
	Provider PortalProvider
	SDK      PortalSDK
	Hooks    BreakHooks
	Timeout  time.Duration

	mu            sync.Mutex
	playing       bool
	active        bool
	activeRestore func()
	closed        bool
	audioMuted    bool
	baseCtx       context.Context
	cancelBase    context.CancelFunc
	cleanups      []func()
	queueMu       sync.Mutex
	queue         []func()
	queueActive   bool
}

// NewPortal constructs a Portal configured by opts and binds its cleanup to cx
// when cx is non-nil.
//
// On non-web targets when opts.SDK is nil, any configured provider degrades to
// PortalNone so desktop, mobile, and test builds run unchanged without a web
// SDK. When opts.Bridge is provided, NewPortal composes break pause/mute holds
// through Bridge.HoldPause and Bridge.SuspendAudio, forwards Bridge's loaded,
// gameplayStart, and gameplayStop events to the portal SDK in FIFO order, and
// applies CrazyGames muteAudio updates through Bridge.SuspendAudio.
func NewPortal(cx *core.Scope, opts PortalOptions) (*Portal, error) {
	provider, err := resolvePortalProvider(opts)
	if err != nil {
		return nil, err
	}
	if opts.ScriptURL != "" {
		if err := validatePortalScriptURL(opts.ScriptURL); err != nil {
			return nil, fmt.Errorf("liveops: invalid portal scriptURL %q: %w", opts.ScriptURL, err)
		}
	}

	sdk := opts.SDK
	if sdk == nil && provider != PortalNone {
		sdk = newPlatformPortalSDK(provider, opts.ScriptURL)
		if sdk == nil {
			// Off the web (no js/wasm SDK): degrade cleanly to a no-op portal.
			provider = PortalNone
		}
	}

	baseCtx, cancelBase := context.WithCancel(context.Background())
	p := &Portal{
		Provider:   provider,
		SDK:        sdk,
		Timeout:    opts.Timeout,
		baseCtx:    baseCtx,
		cancelBase: cancelBase,
	}

	p.Hooks = composeBreakHooks(opts.Bridge, opts.Actions, opts.Hooks)

	// Observe hostbridge lifecycle events when active.
	if opts.Bridge != nil && p.Provider != PortalNone && p.SDK != nil {
		unsub := opts.Bridge.OnEvent(func(ev string) {
			switch ev {
			case portalEventLoaded:
				p.enqueueLifecycle(func(ctx context.Context) {
					_ = p.LoadingFinished(ctx)
				})
			case portalEventGameplayStart:
				p.enqueueLifecycle(func(ctx context.Context) {
					_ = p.GameplayStart(ctx)
				})
			case portalEventGameplayStop:
				p.enqueueLifecycle(func(ctx context.Context) {
					_ = p.GameplayStop(ctx)
				})
			}
		})
		p.addCleanup(unsub)
	}

	// Wire portal-driven audio mute (e.g. CrazyGames SDK.game.settings.muteAudio).
	if p.Provider != PortalNone && p.SDK != nil {
		if audioState, ok := p.SDK.(PortalAudioState); ok {
			p.wireAudioMute(cx, audioState, opts.Bridge, opts.Hooks)
		}
	}

	if cx != nil {
		cx.Cleanup(func() {
			_ = p.Close()
		})
	}
	return p, nil
}

func resolvePortalProvider(opts PortalOptions) (PortalProvider, error) {
	if opts.Provider != PortalNone {
		return opts.Provider, nil
	}
	cfg := strings.ToLower(strings.TrimSpace(opts.Config))
	switch cfg {
	case "":
		if opts.AutoDetect {
			return detectCurrentPortalProvider(), nil
		}
		return PortalNone, nil
	case "auto":
		return detectCurrentPortalProvider(), nil
	default:
		return ParsePortalProvider(cfg)
	}
}

func validatePortalScriptURL(raw string) error {
	if raw == "" {
		return errors.New("empty script URL")
	}
	if strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return errors.New("must not contain whitespace or control characters")
	}
	if strings.Contains(raw, `\`) {
		return errors.New("must use forward slashes")
	}
	if strings.HasPrefix(raw, "//") {
		return errors.New("protocol-relative URLs are not allowed")
	}
	if strings.Contains(raw, ":") {
		u, err := url.Parse(raw)
		if err != nil {
			return err
		}
		if u.User != nil {
			return errors.New("userinfo is not allowed")
		}
		host := strings.ToLower(u.Hostname())
		if host == "" {
			return errors.New("missing host")
		}
		switch strings.ToLower(u.Scheme) {
		case "https":
			return nil
		case "http":
			if host == "localhost" || host == "127.0.0.1" || host == "::1" {
				return nil
			}
			return errors.New("plain http is only allowed for localhost; use https")
		default:
			return errors.New("scheme must be https (or http for localhost)")
		}
	}
	return nil
}

func (p *Portal) wireAudioMute(cx *core.Scope, audioState PortalAudioState, bridge BreakBridge, userHooks BreakHooks) {
	var (
		muteMu     sync.Mutex
		muteClosed bool
		mutedNow   bool
		release    func()
	)
	applyMute := func(muted bool) {
		muteMu.Lock()
		if muteClosed {
			muteMu.Unlock()
			return
		}
		p.mu.Lock()
		closed := p.closed
		if !closed {
			p.audioMuted = muted
		}
		p.mu.Unlock()
		if closed {
			muteMu.Unlock()
			return
		}

		if muted == mutedNow {
			muteMu.Unlock()
			return
		}
		mutedNow = muted
		if muted {
			muteMu.Unlock()
			var rel func()
			if bridge != nil {
				rel = bridge.SuspendAudio()
			} else if userHooks.Mute != nil {
				userHooks.Mute()
			}
			muteMu.Lock()
			if muteClosed || !mutedNow {
				muteMu.Unlock()
				if rel != nil {
					rel()
				} else if bridge == nil && userHooks.Unmute != nil {
					userHooks.Unmute()
				}
				return
			}
			release = rel
			muteMu.Unlock()
			return
		}
		rel := release
		release = nil
		muteMu.Unlock()
		if rel != nil {
			rel()
		} else if bridge == nil && userHooks.Unmute != nil {
			userHooks.Unmute()
		}
	}

	if audioState.AudioMuted() {
		applyMute(true)
	}
	unsub := audioState.OnAudioMuteChange(func(muted bool) {
		if cx != nil {
			cx.Post(func() { applyMute(muted) })
			return
		}
		applyMute(muted)
	})
	p.addCleanup(func() {
		if unsub != nil {
			unsub()
		}
		muteMu.Lock()
		muteClosed = true
		wasMuted := mutedNow
		mutedNow = false
		rel := release
		release = nil
		muteMu.Unlock()
		if rel != nil {
			rel()
		} else if wasMuted && bridge == nil && userHooks.Unmute != nil {
			userHooks.Unmute()
		}
	})
}

func (p *Portal) addCleanup(fn func()) {
	if fn == nil {
		return
	}
	p.mu.Lock()
	p.cleanups = append(p.cleanups, fn)
	p.mu.Unlock()
}

func (p *Portal) lifecycleContext() context.Context {
	p.mu.Lock()
	ctx := p.baseCtx
	p.mu.Unlock()
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (p *Portal) enqueueLifecycle(fn func(context.Context)) {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if closed {
		return
	}
	task := func() {
		ctx := p.lifecycleContext()
		if ctx.Err() != nil {
			return
		}
		fn(ctx)
	}
	p.queueMu.Lock()
	p.queue = append(p.queue, task)
	if !p.queueActive {
		p.queueActive = true
		go p.drainLifecycleQueue()
	}
	p.queueMu.Unlock()
}

func (p *Portal) drainLifecycleQueue() {
	for {
		p.queueMu.Lock()
		if len(p.queue) == 0 {
			p.queueActive = false
			p.queueMu.Unlock()
			return
		}
		task := p.queue[0]
		p.queue[0] = nil
		p.queue = p.queue[1:]
		p.queueMu.Unlock()

		task()
	}
}

func (p *Portal) timeout() time.Duration {
	if p.Timeout > 0 {
		return p.Timeout
	}
	return 10 * time.Second
}

func nonNilContext(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}

func (p *Portal) disabled() bool {
	if p == nil || p.Provider == PortalNone || p.SDK == nil {
		return true
	}
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	return closed
}

// AudioMuted reports whether the portal currently requests the game to mute audio
// (for example, CrazyGames' SDK.game.settings.muteAudio).
func (p *Portal) AudioMuted() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	closed := p.closed
	muted := p.audioMuted
	p.mu.Unlock()
	if closed {
		return false
	}
	if muted {
		return true
	}
	if p.Provider != PortalNone && p.SDK != nil {
		if audioState, ok := p.SDK.(PortalAudioState); ok {
			return audioState.AudioMuted()
		}
	}
	return false
}

// Init explicitly initializes the portal SDK (loading its script on web targets
// if needed) under Portal.Timeout. It is a no-op when the provider needs no
// separate initialization or when Provider is PortalNone.
func (p *Portal) Init(ctx context.Context) error {
	if p.disabled() {
		return nil
	}
	initSDK, ok := p.SDK.(PortalInitializer)
	if !ok {
		return nil
	}
	c, cancel := context.WithTimeout(nonNilContext(ctx), p.timeout())
	defer cancel()
	return runWithContext(c, initSDK.Init)
}

// LoadingStart reports that asset loading has started on portals that track it
// (such as CrazyGames SDK.game.loadingStart). It is a no-op elsewhere.
func (p *Portal) LoadingStart(ctx context.Context) error {
	if p.disabled() {
		return nil
	}
	starter, ok := p.SDK.(PortalLoadingStarter)
	if !ok {
		return nil
	}
	c, cancel := context.WithTimeout(nonNilContext(ctx), p.timeout())
	defer cancel()
	return runWithContext(c, starter.LoadingStart)
}

// LoadingFinished reports that the first playable scene is ready.
func (p *Portal) LoadingFinished(ctx context.Context) error {
	if p.disabled() {
		return nil
	}
	c, cancel := context.WithTimeout(nonNilContext(ctx), p.timeout())
	defer cancel()
	return runWithContext(c, p.SDK.LoadingFinished)
}

// GameplayStart tells the web portal's SDK that gameplay has started; it does
// nothing without a portal.
func (p *Portal) GameplayStart(ctx context.Context) error {
	if p.disabled() {
		return nil
	}
	c, cancel := context.WithTimeout(nonNilContext(ctx), p.timeout())
	defer cancel()
	p.mu.Lock()
	p.playing = true
	p.mu.Unlock()
	return runWithContext(c, p.SDK.GameplayStart)
}

// GameplayStop tells the web portal's SDK that gameplay has stopped, so the
// portal may show ads; it does nothing without a portal.
func (p *Portal) GameplayStop(ctx context.Context) error {
	if p.disabled() {
		return nil
	}
	c, cancel := context.WithTimeout(nonNilContext(ctx), p.timeout())
	defer cancel()
	p.mu.Lock()
	p.playing = false
	p.mu.Unlock()
	return runWithContext(c, p.SDK.GameplayStop)
}

// Happytime signals a celebratory moment (such as beating a level or setting a
// high score) on portals that support it (CrazyGames SDK.game.happytime). It is
// a no-op elsewhere.
func (p *Portal) Happytime(ctx context.Context) error {
	if p.disabled() {
		return nil
	}
	ht, ok := p.SDK.(PortalHappytime)
	if !ok {
		return nil
	}
	c, cancel := context.WithTimeout(nonNilContext(ctx), p.timeout())
	defer cancel()
	return runWithContext(c, ht.Happytime)
}

func (p *Portal) suspend() func() {
	return p.Hooks.suspend()
}

func (p *Portal) acquireBreak() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active || p.closed {
		return false
	}
	p.active = true
	return true
}

func (p *Portal) setActiveRestore(fn func()) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	p.activeRestore = fn
	return true
}

func (p *Portal) releaseBreak() {
	p.mu.Lock()
	p.active = false
	p.activeRestore = nil
	p.mu.Unlock()
}

// Break runs a commercial break and restores game state even when the SDK fails
// or times out. Concurrent calls while a break is active return ErrPortalBusy.
func (p *Portal) Break(ctx context.Context) error {
	if p.disabled() {
		return nil
	}
	if !p.acquireBreak() {
		return ErrPortalBusy
	}
	defer p.releaseBreak()

	restore := p.suspend()
	defer restore()

	c, cancel := context.WithTimeout(nonNilContext(ctx), p.timeout())
	defer cancel()
	return runWithContext(c, p.SDK.CommercialBreak)
}

// Rewarded runs an opt-in break and returns true only when the provider grants
// the reward before Timeout elapses. SDK errors, cancellations, timeouts, and
// overlapping calls never grant it.
func (p *Portal) Rewarded(ctx context.Context) (bool, error) {
	if p.disabled() {
		return false, nil
	}
	if !p.acquireBreak() {
		return false, ErrPortalBusy
	}
	defer p.releaseBreak()

	restore := p.suspend()
	defer restore()

	c, cancel := context.WithTimeout(nonNilContext(ctx), p.timeout())
	defer cancel()

	granted, err := runRewardedWithContext(c, p.SDK.RewardedBreak)
	if err != nil {
		return false, err
	}
	if err := c.Err(); err != nil {
		// The SDK reported a grant after the break had already timed out or been canceled.
		return false, err
	}
	return granted, nil
}

// BreakAsync runs a commercial break without blocking cx's engine goroutine.
// Pause, mute, and input reset run immediately on the caller's turn; the SDK
// call runs off the engine goroutine under Portal.Timeout, and unmute, resume,
// and done run on cx's engine goroutine once the break finishes or times out.
func (p *Portal) BreakAsync(cx *core.Scope, done func(error)) {
	postDone := func(err error) {
		if done == nil {
			return
		}
		if cx != nil {
			cx.Post(func() { done(err) })
			return
		}
		done(err)
	}
	if p.disabled() {
		postDone(nil)
		return
	}
	if !p.acquireBreak() {
		postDone(ErrPortalBusy)
		return
	}

	restore := p.suspend()
	if !p.setActiveRestore(restore) {
		restore()
		p.releaseBreak()
		return
	}
	c, cancel := context.WithTimeout(p.lifecycleContext(), p.timeout())

	go func() {
		err := runWithContext(c, p.SDK.CommercialBreak)
		cancel()

		finish := func() {
			restore()
			p.releaseBreak()
			if done != nil {
				done(err)
			}
		}
		if cx != nil {
			if p.isClosed() {
				restore()
				p.releaseBreak()
				return
			}
			cx.Post(func() {
				if p.isClosed() {
					restore()
					p.releaseBreak()
					return
				}
				finish()
			})
			return
		}
		finish()
	}()
}

// RewardedAsync runs an opt-in rewarded break without blocking cx's engine
// goroutine. Pause, mute, and input reset run immediately; unmute, resume, and
// done run on cx's engine goroutine once the break finishes or times out.
// granted is true only when the provider reports verified success before
// Timeout elapses.
func (p *Portal) RewardedAsync(cx *core.Scope, done func(granted bool, err error)) {
	postDone := func(granted bool, err error) {
		if done == nil {
			return
		}
		if cx != nil {
			cx.Post(func() { done(granted, err) })
			return
		}
		done(granted, err)
	}
	if p.disabled() {
		postDone(false, nil)
		return
	}
	if !p.acquireBreak() {
		postDone(false, ErrPortalBusy)
		return
	}

	restore := p.suspend()
	if !p.setActiveRestore(restore) {
		restore()
		p.releaseBreak()
		return
	}
	c, cancel := context.WithTimeout(p.lifecycleContext(), p.timeout())

	go func() {
		sdkGranted, err := runRewardedWithContext(c, p.SDK.RewardedBreak)
		if err != nil {
			sdkGranted = false
		} else if cerr := c.Err(); cerr != nil {
			sdkGranted = false
			err = cerr
		}
		cancel()

		finish := func() {
			restore()
			p.releaseBreak()
			if done != nil {
				done(sdkGranted, err)
			}
		}
		if cx != nil {
			if p.isClosed() {
				restore()
				p.releaseBreak()
				return
			}
			cx.Post(func() {
				if p.isClosed() {
					restore()
					p.releaseBreak()
					return
				}
				finish()
			})
			return
		}
		finish()
	}()
}

func (p *Portal) isClosed() bool {
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	return closed
}

// Close releases listeners, audio mute holds, and any resources owned by SDK
// (such as syscall/js callbacks on js/wasm).
func (p *Portal) Close() error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.audioMuted = false
	cancel := p.cancelBase
	p.cancelBase = nil
	restore := p.activeRestore
	p.activeRestore = nil
	cleanups := p.cleanups
	p.cleanups = nil
	p.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if restore != nil {
		restore()
	}
	for i := len(cleanups) - 1; i >= 0; i-- {
		cleanups[i]()
	}
	if closer, ok := p.SDK.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

// Validate rejects an incomplete configured portal.
func (p *Portal) Validate() error {
	if p == nil {
		return nil
	}
	if p.Provider != PortalNone && p.SDK == nil {
		return errors.New("liveops: portal SDK is required")
	}
	return nil
}

func runWithContext(ctx context.Context, fn func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ch := make(chan error, 1)
	go func() {
		ch <- fn(ctx)
	}()
	select {
	case err := <-ch:
		if err == nil && ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func runRewardedWithContext(ctx context.Context, fn func(context.Context) (bool, error)) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	type result struct {
		granted bool
		err     error
	}
	ch := make(chan result, 1)
	go func() {
		g, err := fn(ctx)
		ch <- result{granted: g, err: err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return false, r.err
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		return r.granted, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}
