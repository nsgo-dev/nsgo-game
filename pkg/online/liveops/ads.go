package liveops

import (
	"crypto/rand"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
)

// AdKind identifies a host ad placement.
type AdKind string

// Ad kinds an AdHost can be asked to show.
const (
	Rewarded     AdKind = "rewarded"
	Interstitial AdKind = "interstitial"
	Banner       AdKind = "banner"
)

// AdResult is what Ads reports to the game once a show finishes.
type AdResult string

// Ad results. AdRewarded is reported only for a rewarded ad watched to the end; AdShown for an interstitial that closed normally.
const (
	AdRewarded AdResult = "rewarded"
	AdShown    AdResult = "shown"
	AdSkipped  AdResult = "skipped"
	AdNoFill   AdResult = "no_fill"
	AdFailed   AdResult = "failed"
	AdCapped   AdResult = "capped"
)

var (
	// ErrAdNoFill is the error an AdHost returns or passes to done when the platform has no ad to show; Ads reports it as AdNoFill.
	ErrAdNoFill = errors.New("liveops: no ad fill")
	// ErrAdBusy is returned when a show is requested while another ad is still showing.
	ErrAdBusy = errors.New("liveops: an ad is already showing")
	// ErrAdPlacement is returned when Ads was built from an AdsConfig with placements and a show names a placement the config does not declare, or one declared with another kind.
	ErrAdPlacement = errors.New("liveops: unknown ad placement")
	// ErrAdUnsupported is returned by HideBanner when the host cannot hide banners.
	ErrAdUnsupported = errors.New("liveops: ad host cannot hide banners")
	// ErrAdUnavailable is the error of a host that cannot show an ad at all: MiniGameAdHost with a nil driver or a MiniProgramAdDriver on a target or host without the ad API, and a Portal's AdHost with no provider, once closed, or asked for a banner.
	ErrAdUnavailable = errors.New("liveops: ads are unavailable")
	errNilAdHost     = errors.New("liveops: nil ad host")
)

// AdShowEvent is the analytics event Ads tracks for every show it is asked for, with the string properties id, kind, placement and result of its AdShow.
const AdShowEvent = "ad_show"

// AdShow is one show Ads was asked for and how it ended, passed to the game's callback exactly once.
type AdShow struct {
	// ID identifies the show, unique per request. A game that grants currency for a rewarded ad sends it to its server, which grants with it as the idempotency key (such as economy.Service.Grant's key), so a retried request never grants twice.
	ID string
	// Kind is the kind of ad requested.
	Kind AdKind
	// Placement is the placement name the game passed, not the unit ID the host received.
	Placement string
	// Result is how the show ended.
	Result AdResult
}

// AdHost is the host platform bridge. placement is the placement's unitId when Ads was built by NewAds from an AdsConfig that declares placements, and the name the game passed otherwise. Show must invoke done at most once, with ended true only when a rewarded video played to the end; Ads ignores any further calls. An error wrapping ErrAdNoFill means the platform had no ad to show.
type AdHost interface {
	Show(kind AdKind, placement string, done func(ended bool, err error)) error
}

// AdBannerHost is an AdHost that can hide a banner it showed, such as MiniGameAdHost. placement is the same name or unitId Show received.
type AdBannerHost interface {
	HideBanner(placement string) error
}

// AdBannerFrameHost is an optional interface an AdHost implements (such as MiniGameAdHost) to position and size a banner ad from an AdBannerFrame when ShowBanner or ShowBannerAt runs.
type AdBannerFrameHost interface {
	ShowBannerWithFrame(placement string, frame AdBannerFrame, done func(ended bool, err error)) error
}

// adPlatformProvider is implemented by hosts such as MiniGameAdHost that know which platform key to select from AdPlacement.Units.
type adPlatformProvider interface {
	activePlatform() string
}

// AdsOptions wires an AdHost to the game lifecycle. Config supplies the interstitial cap, interval and placements declared in ads.yaml. Bridge, Actions and Hooks suspend the game while an ad shows and are composed as PortalOptions composes them, so Portal's breaks and Ads' shows share one implementation.
type AdsOptions struct {
	Host   AdHost
	Config *AdsConfig
	// Platform selects each placement's unitId from AdPlacement.Units (such as "wechat" or "douyin"). Empty uses the host's platform when it reports one, or miniprogram.Current().Platform.
	Platform string
	Disabled func() bool
	Now      func() time.Time
	// Bridge holds the game's pause and audio through hostbridge while an ad shows.
	Bridge BreakBridge
	// Actions is reset before every show so held keys or touch buttons never leak across ads.
	Actions *input.Actions
	// Hooks supplies or augments pause, mute and input-reset hooks; NewAds composes them with Bridge and Actions.
	Hooks BreakHooks
	// Analytics receives an AdShowEvent for every show; it drops events the player has not consented to.
	Analytics *Analytics
	// NewShowID returns each show's AdShow.ID; nil uses 128 random bits.
	NewShowID func() string
}

// NewAds constructs an Ads lifecycle wrapper from a validated configuration. When Config declares placements, every show must name one of them with the matching kind, and the host receives its unitId (for Platform when declared with per-platform units).
func NewAds(options AdsOptions) *Ads {
	a := &Ads{
		Host:      options.Host,
		Platform:  options.Platform,
		Disabled:  options.Disabled,
		Now:       options.Now,
		Hooks:     composeBreakHooks(options.Bridge, options.Actions, options.Hooks),
		Analytics: options.Analytics,
		NewShowID: options.NewShowID,
	}
	if options.Config != nil {
		a.InterstitialInterval = options.Config.InterstitialInterval
		a.InterstitialCap = options.Config.InterstitialCap
		if len(options.Config.Placements) > 0 {
			a.placements = make(map[string]AdPlacement, len(options.Config.Placements))
			for _, p := range options.Config.Placements {
				a.placements[p.Name] = p.clone()
			}
		}
	}
	return a
}

// Ads enforces reward correctness and interstitial frequency limits around a host ad API. Only one ad shows at a time: a show requested while another is active reports AdFailed and returns ErrAdBusy.
type Ads struct {
	Host AdHost
	// Platform selects each placement's unitId from AdPlacement.Units when non-empty; empty falls back to the host's platform or miniprogram.Current().Platform.
	Platform             string
	InterstitialInterval time.Duration
	InterstitialCap      int
	Disabled             func() bool
	Now                  func() time.Time
	// Hooks suspend the game while an ad shows, in BreakHooks' order; NewAds composes them with AdsOptions.Bridge and Actions.
	Hooks BreakHooks
	// Analytics, when set, receives an AdShowEvent for every show through Track, which drops it unless the player consented.
	Analytics *Analytics
	// NewShowID returns each show's AdShow.ID; nil uses 128 random bits.
	NewShowID func() string
	mu        sync.Mutex
	shown     int
	last      time.Time
	active    bool
	// placements maps the placement names NewAds read from an AdsConfig to their declarations; nil passes the game's placement name to the host unchanged.
	placements map[string]AdPlacement
}

func (a *Ads) effectivePlatform() string {
	if a.Platform != "" {
		return a.Platform
	}
	if p, ok := a.Host.(adPlatformProvider); ok {
		if plat := p.activePlatform(); plat != "" {
			return plat
		}
	}
	return currentMiniProgramPlatform()
}

// unit returns the unitId and optional banner frame for placement: resolved from AdsConfig when NewAds read placements, and placement itself otherwise.
func (a *Ads) unit(kind AdKind, placement string) (string, *AdBannerFrame, error) {
	if a.placements == nil {
		return placement, nil, nil
	}
	p, ok := a.placements[placement]
	if !ok || p.Kind != kind {
		return "", nil, fmt.Errorf("%w: %q is not a declared %s placement", ErrAdPlacement, placement, kind)
	}
	unit, ok := p.UnitFor(a.effectivePlatform())
	if !ok {
		return "", nil, fmt.Errorf("%w: %q has no unitId for platform %q", ErrAdPlacement, placement, a.effectivePlatform())
	}
	return unit, p.Banner, nil
}

func (a *Ads) now() time.Time {
	if a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func (a *Ads) newShowID() string {
	if a.NewShowID != nil {
		return a.NewShowID()
	}
	return rand.Text()
}

// ShowRewarded shows a rewarded placement and reports AdRewarded only when the host says playback ended, at most once per show. Disabled does not apply, as the player chooses to watch.
func (a *Ads) ShowRewarded(placement string, done func(AdShow)) error {
	return a.request(Rewarded, placement, nil, done)
}

// ShowInterstitial enforces Disabled, the per-session cap and the minimum interval, reporting AdCapped when any of them blocks the show.
func (a *Ads) ShowInterstitial(placement string, done func(AdShow)) error {
	return a.request(Interstitial, placement, nil, done)
}

// ShowBanner asks the host to show a banner placement, which stays on screen until HideBanner, using the placement's banner frame from ads.yaml when declared and supported by the host. Banners honour Disabled but do not consume the interstitial frequency budget, and share the same pause/mute/overlap lifecycle while the host reports the show operation.
func (a *Ads) ShowBanner(placement string, done func(AdShow)) error {
	return a.request(Banner, placement, nil, done)
}

// ShowBannerAt asks the host to show a banner placement positioned and sized by frame (in points), overriding any banner frame declared in ads.yaml. An invalid frame (non-finite, negative left/top, or non-positive width) reports AdFailed and returns a validation error without calling the host.
func (a *Ads) ShowBannerAt(placement string, frame AdBannerFrame, done func(AdShow)) error {
	return a.request(Banner, placement, &frame, done)
}

// HideBanner hides a banner placement ShowBanner showed. It returns ErrAdUnsupported when the host does not implement AdBannerHost, and ErrAdPlacement for a placement the config does not declare as a banner.
func (a *Ads) HideBanner(placement string) error {
	if a == nil || a.Host == nil {
		return errNilAdHost
	}
	unit, _, err := a.unit(Banner, placement)
	if err != nil {
		return err
	}
	h, ok := a.Host.(AdBannerHost)
	if !ok {
		return ErrAdUnsupported
	}
	return h.HideBanner(unit)
}

// request gives a show its ID, applies the placement, Disabled, overlap and interstitial checks, and runs it on the host when they pass. Every path reports exactly one AdShow, tracked before done runs.
func (a *Ads) request(kind AdKind, placement string, frameOverride *AdBannerFrame, done func(AdShow)) error {
	if a == nil || a.Host == nil {
		return errNilAdHost
	}
	s := AdShow{ID: a.newShowID(), Kind: kind, Placement: placement}
	report := func(r AdResult) {
		s.Result = r
		a.track(s)
		if done != nil {
			done(s)
		}
	}
	if frameOverride != nil {
		if err := frameOverride.Validate(); err != nil {
			report(AdFailed)
			return err
		}
	}
	unit, frame, err := a.unit(kind, placement)
	if err != nil {
		report(AdFailed)
		return err
	}
	if frameOverride != nil {
		frame = frameOverride
	}
	if kind != Rewarded && a.Disabled != nil && a.Disabled() {
		report(AdCapped)
		return nil
	}
	var now time.Time
	if kind == Interstitial {
		now = a.now()
	}
	a.mu.Lock()
	if a.active {
		a.mu.Unlock()
		report(AdFailed)
		return ErrAdBusy
	}
	if kind == Interstitial {
		if (a.InterstitialCap > 0 && a.shown >= a.InterstitialCap) || (a.InterstitialInterval > 0 && !a.last.IsZero() && now.Sub(a.last) < a.InterstitialInterval) {
			a.mu.Unlock()
			report(AdCapped)
			return nil
		}
		a.shown++
		a.last = now
	}
	a.active = true
	a.mu.Unlock()
	return a.show(kind, unit, frame, report)
}

// track sends s to Analytics as an AdShowEvent.
func (a *Ads) track(s AdShow) {
	if a.Analytics == nil {
		return
	}
	a.Analytics.Track(AdShowEvent, map[string]any{"id": s.ID, "kind": string(s.Kind), "placement": s.Placement, "result": string(s.Result)})
}

// show runs one host show with a.active already set, suspending the game through Hooks around it and reporting exactly one result.
func (a *Ads) show(kind AdKind, unit string, frame *AdBannerFrame, report func(AdResult)) error {
	restore := a.Hooks.suspend()
	var once sync.Once
	finish := func(r AdResult) {
		once.Do(func() {
			// Stay busy until the game is restored: BreakHooks keep one hold of each kind, so a show started in between would replace this show's holds and leak them.
			restore()
			a.mu.Lock()
			a.active = false
			a.mu.Unlock()
			report(r)
		})
	}
	cb := func(ended bool, err error) {
		switch {
		case err != nil:
			finish(failure(err))
		case kind != Rewarded:
			finish(AdShown)
		case ended:
			finish(AdRewarded)
		default:
			finish(AdSkipped)
		}
	}
	var err error
	if kind == Banner && frame != nil {
		if fh, ok := a.Host.(AdBannerFrameHost); ok {
			err = fh.ShowBannerWithFrame(unit, *frame, cb)
		} else {
			err = a.Host.Show(kind, unit, cb)
		}
	} else {
		err = a.Host.Show(kind, unit, cb)
	}
	if err != nil {
		finish(failure(err))
	}
	return err
}

func failure(err error) AdResult {
	if errors.Is(err, ErrAdNoFill) {
		return AdNoFill
	}
	return AdFailed
}
