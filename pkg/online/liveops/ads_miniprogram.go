package liveops

import (
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/miniprogram"
)

// currentMiniProgramPlatform returns the running mini-game or mini-program host platform name (such as "wechat" or "douyin"), or "" elsewhere. Tests may replace it.
var currentMiniProgramPlatform = func() string {
	return string(miniprogram.Current().Platform)
}

type mpRewardedAd interface {
	Load(done func(error))
	Show(done func(error))
	OnClose(fn func(completed bool))
	OnError(fn func(error))
	Destroy()
}

type mpInterstitialAd interface {
	Load(done func(error))
	Show(done func(error))
	OnClose(fn func())
	OnError(fn func(error))
	Destroy()
}

type mpBannerAd interface {
	Load(done func(error))
	Show(done func(error))
	Hide()
	OnError(fn func(error))
	Destroy()
}

type miniProgramAdFactory struct {
	newRewarded     func(cx *core.Scope, unitID string) mpRewardedAd
	newInterstitial func(cx *core.Scope, unitID string) mpInterstitialAd
	newBanner       func(cx *core.Scope, unitID string, frame miniprogram.BannerFrame) mpBannerAd
}

var defaultMiniProgramAdFactory = miniProgramAdFactory{
	newRewarded:     func(cx *core.Scope, unitID string) mpRewardedAd { return miniprogram.NewRewardedAd(cx, unitID) },
	newInterstitial: func(cx *core.Scope, unitID string) mpInterstitialAd { return miniprogram.NewInterstitialAd(cx, unitID) },
	newBanner: func(cx *core.Scope, unitID string, frame miniprogram.BannerFrame) mpBannerAd {
		return miniprogram.NewBannerAd(cx, unitID, frame)
	},
}

// MiniProgramAdDriver implements MiniGameAdDriver and MiniGameBannerDriver over NSGo's miniprogram package (WeChat and Douyin mini games and mini programs). Ads created through it live until its core.Scope is disposed.
type MiniProgramAdDriver struct {
	cx      *core.Scope
	factory miniProgramAdFactory
}

// NewMiniProgramAdDriver returns a MiniGameAdDriver backed by NSGo's miniprogram ad APIs on cx. On targets or hosts without the requested ad API, or with a nil scope, CreateAd and CreateBannerAd return an error matching ErrAdUnavailable (and miniprogram.ErrUnsupported when cx is non-nil).
func NewMiniProgramAdDriver(cx *core.Scope) *MiniProgramAdDriver {
	return &MiniProgramAdDriver{cx: cx, factory: defaultMiniProgramAdFactory}
}

// Platform returns the running mini-game or mini-program platform name from miniprogram.Current().Platform (such as "wechat" or "douyin"), or "" elsewhere.
func (d *MiniProgramAdDriver) Platform() string {
	return currentMiniProgramPlatform()
}

// CreateAd implements MiniGameAdDriver over miniprogram.NewRewardedAd, NewInterstitialAd and NewBannerAd.
func (d *MiniProgramAdDriver) CreateAd(kind AdKind, unitID string) (MiniGameAd, error) {
	if d == nil || d.cx == nil {
		return nil, ErrAdUnavailable
	}
	f := d.effectiveFactory()
	switch kind {
	case Rewarded:
		if !d.hasAPI(core.MiniProgramRewardedAd) {
			return nil, fmt.Errorf("%w: %w", ErrAdUnavailable, miniprogram.ErrUnsupported)
		}
		return &miniProgramRewardedAd{ad: f.newRewarded(d.cx, unitID)}, nil
	case Interstitial:
		if !d.hasAPI(core.MiniProgramInterstitialAd) {
			return nil, fmt.Errorf("%w: %w", ErrAdUnavailable, miniprogram.ErrUnsupported)
		}
		return &miniProgramInterstitialAd{ad: f.newInterstitial(d.cx, unitID)}, nil
	case Banner:
		if !d.hasAPI(core.MiniProgramBannerAd) {
			return nil, fmt.Errorf("%w: %w", ErrAdUnavailable, miniprogram.ErrUnsupported)
		}
		return &miniProgramBannerAd{ad: f.newBanner(d.cx, unitID, miniprogram.BannerFrame{})}, nil
	default:
		return nil, fmt.Errorf("liveops: unknown ad kind %q", kind)
	}
}

// CreateBannerAd implements MiniGameBannerDriver over miniprogram.NewBannerAd with frame converted to core.Points.
func (d *MiniProgramAdDriver) CreateBannerAd(unitID string, frame AdBannerFrame) (MiniGameAd, error) {
	if err := frame.Validate(); err != nil {
		return nil, err
	}
	if d == nil || d.cx == nil {
		return nil, ErrAdUnavailable
	}
	if !d.hasAPI(core.MiniProgramBannerAd) {
		return nil, fmt.Errorf("%w: %w", ErrAdUnavailable, miniprogram.ErrUnsupported)
	}
	f := d.effectiveFactory()
	mpFrame := miniprogram.BannerFrame{
		Left:  core.Points(frame.Left),
		Top:   core.Points(frame.Top),
		Width: core.Points(frame.Width),
	}
	return &miniProgramBannerAd{ad: f.newBanner(d.cx, unitID, mpFrame)}, nil
}

func (d *MiniProgramAdDriver) hasAPI(api core.MiniProgramAPI) bool {
	return core.Untracked(d.cx, func() bool { return d.cx.Env().HasMiniProgramAPI(api) })
}

func (d *MiniProgramAdDriver) effectiveFactory() miniProgramAdFactory {
	if d.factory.newRewarded != nil {
		return d.factory
	}
	return defaultMiniProgramAdFactory
}

func translateMiniProgramAdError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, miniprogram.ErrUnsupported) {
		return fmt.Errorf("%w: %w", ErrAdUnavailable, err)
	}
	var he *miniprogram.HostError
	if errors.As(err, &he) {
		return errors.Join(&MiniGameAdError{Code: he.Code, Message: he.Message}, err)
	}
	return err
}

func wrapMiniProgramDone(done func(error)) func(error) {
	if done == nil {
		return nil
	}
	return func(err error) { done(translateMiniProgramAdError(err)) }
}

type miniProgramRewardedAd struct{ ad mpRewardedAd }

func (a *miniProgramRewardedAd) Load(done func(error))  { a.ad.Load(wrapMiniProgramDone(done)) }
func (a *miniProgramRewardedAd) Show(done func(error))  { a.ad.Show(wrapMiniProgramDone(done)) }
func (a *miniProgramRewardedAd) Hide()                  {}
func (a *miniProgramRewardedAd) OnClose(fn func(bool))  { a.ad.OnClose(fn) }
func (a *miniProgramRewardedAd) OnError(fn func(error)) { a.ad.OnError(wrapMiniProgramDone(fn)) }
func (a *miniProgramRewardedAd) Preload()               { a.ad.Load(nil) }
func (a *miniProgramRewardedAd) Destroy()               { a.ad.Destroy() }

type miniProgramInterstitialAd struct{ ad mpInterstitialAd }

func (a *miniProgramInterstitialAd) Load(done func(error)) { a.ad.Load(wrapMiniProgramDone(done)) }
func (a *miniProgramInterstitialAd) Show(done func(error)) { a.ad.Show(wrapMiniProgramDone(done)) }
func (a *miniProgramInterstitialAd) Hide()                 {}
func (a *miniProgramInterstitialAd) OnClose(fn func(bool)) {
	if fn == nil {
		a.ad.OnClose(nil)
		return
	}
	a.ad.OnClose(func() { fn(false) })
}
func (a *miniProgramInterstitialAd) OnError(fn func(error)) { a.ad.OnError(wrapMiniProgramDone(fn)) }
func (a *miniProgramInterstitialAd) Preload()               { a.ad.Load(nil) }
func (a *miniProgramInterstitialAd) Destroy()               { a.ad.Destroy() }

type miniProgramBannerAd struct{ ad mpBannerAd }

func (a *miniProgramBannerAd) Load(done func(error))  { a.ad.Load(wrapMiniProgramDone(done)) }
func (a *miniProgramBannerAd) Show(done func(error))  { a.ad.Show(wrapMiniProgramDone(done)) }
func (a *miniProgramBannerAd) Hide()                  { a.ad.Hide() }
func (a *miniProgramBannerAd) OnClose(func(bool))     {}
func (a *miniProgramBannerAd) OnError(fn func(error)) { a.ad.OnError(wrapMiniProgramDone(fn)) }
func (a *miniProgramBannerAd) Preload()               { a.ad.Load(nil) }
func (a *miniProgramBannerAd) Destroy()               { a.ad.Destroy() }
