package liveops

import (
	"errors"
	"fmt"
	"sync"
)

// MiniGameAdNoFillCode is the errCode WeChat mini games report when no suitable ad is available (无合适的广告).
const MiniGameAdNoFillCode = 1004

// MiniGameAdError is an error a mini-game runtime reported for an ad, with the errCode and errMsg of its onError event or rejected promise. It matches ErrAdNoFill when Code is MiniGameAdNoFillCode; a driver for a platform that reports no fill with another code wraps ErrAdNoFill itself.
type MiniGameAdError struct {
	Code    int
	Message string
}

// Error returns the code and message.
func (e *MiniGameAdError) Error() string {
	return fmt.Sprintf("liveops: mini-game ad error %d: %s", e.Code, e.Message)
}

// Is reports whether the error is a no fill.
func (e *MiniGameAdError) Is(target error) bool {
	return target == ErrAdNoFill && e.Code == MiniGameAdNoFillCode
}

// MiniGameAd is one ad object a mini-game runtime created, such as WeChat's wx.createRewardedVideoAd, wx.createInterstitialAd and wx.createCustomAd (wx.createBannerAd before base library 3.5.5), or Douyin's tt equivalents.
type MiniGameAd interface {
	// Load fetches an ad (ad.load()) and calls done with the promise's rejection, or nil once it resolves. MiniGameAdHost never calls it on a banner, as banner and custom ad objects have no load() and load themselves when created.
	Load(done func(err error))
	// Show displays the ad (ad.show()) and calls done with the promise's rejection, or nil once it resolves.
	Show(done func(err error))
	// Hide hides a banner or custom ad (ad.hide()); rewarded and interstitial ads close only through the player.
	Hide()
	// OnClose registers fn for the ad's close event (ad.onClose). ended is the event's isEnded: true only when a rewarded video played to the end. A driver passes true when the event carries no result at all, which WeChat documents for base libraries before 2.1.0.
	OnClose(fn func(ended bool))
	// OnError registers fn for the ad's error event (ad.onError), with a *MiniGameAdError or an error wrapping ErrAdNoFill for no fill.
	OnError(fn func(err error))
}

// MiniGameAdDriver creates ad objects in a mini-game runtime. NewMiniProgramAdDriver provides one over NSGo's miniprogram package, and a game or test may supply its own.
type MiniGameAdDriver interface {
	// CreateAd creates the platform ad object for kind and unitID. MiniGameAdHost calls it once per kind and unit ID and keeps the object, as WeChat keeps one rewarded video ad per unit.
	CreateAd(kind AdKind, unitID string) (MiniGameAd, error)
}

// MiniGameBannerDriver is an optional interface a MiniGameAdDriver implements to create banner ads with an explicit position and width in points, as MiniProgramAdDriver does over miniprogram.NewBannerAd.
type MiniGameBannerDriver interface {
	CreateBannerAd(unitID string, frame AdBannerFrame) (MiniGameAd, error)
}

type miniGamePlatformDriver interface {
	Platform() string
}

type miniGamePreloadableAd interface {
	Preload()
}

type miniGameDestroyableAd interface {
	Destroy()
}

// MiniGameAdHost is the AdHost for mini games. It creates each ad object once and registers its close and error handlers once, so a reused ad never reports one close to several shows; it retries a failed rewarded or interstitial show once after loading, as WeChat recommends; and it reports a banner shown once it is on screen, leaving it there until HideBanner.
type MiniGameAdHost struct {
	// Platform overrides the platform key used to pick per-platform unit IDs from AdPlacement.Units in Prepare (and by NewAds when AdsOptions.Platform is empty). Empty uses the driver's platform when it reports one, or miniprogram.Current().Platform.
	Platform string
	driver   MiniGameAdDriver
	mu       sync.Mutex
	slots    map[miniGameAdKey]*miniGameAdSlot
}

type miniGameAdKey struct {
	kind AdKind
	unit string
}

// miniGameAdSlot is one ad object and the done callback of the show it is running, nil when idle.
type miniGameAdSlot struct {
	kind  AdKind
	ad    MiniGameAd
	frame *AdBannerFrame
	done  func(ended bool, err error)
	// show counts the shows started on this ad, so a promise that settles after its show already ended cannot end or retry a later one.
	show uint64
}

// NewMiniGameAdHost returns an AdHost over driver. With a nil driver every show fails with ErrAdUnavailable.
func NewMiniGameAdHost(driver MiniGameAdDriver) *MiniGameAdHost {
	return &MiniGameAdHost{driver: driver, slots: make(map[miniGameAdKey]*miniGameAdSlot)}
}

func (h *MiniGameAdHost) activePlatform() string {
	if h == nil {
		return ""
	}
	if h.Platform != "" {
		return h.Platform
	}
	if pd, ok := h.driver.(miniGamePlatformDriver); ok {
		if p := pd.Platform(); p != "" {
			return p
		}
	}
	return currentMiniProgramPlatform()
}

// Prepare creates the ad object of every placement cfg declares for the active platform, so the platform starts loading them before the first show. Placements with per-platform units that omit the active platform are skipped. It returns the first error the driver reports.
func (h *MiniGameAdHost) Prepare(cfg *AdsConfig) error {
	if h.driver == nil {
		return ErrAdUnavailable
	}
	if cfg == nil {
		return nil
	}
	plat := h.activePlatform()
	for _, p := range cfg.Placements {
		unit, ok := p.UnitFor(plat)
		if !ok {
			continue
		}
		s, created, err := h.slot(p.Kind, unit, p.Banner)
		if err != nil {
			return err
		}
		if created {
			if pre, ok := s.ad.(miniGamePreloadableAd); ok {
				pre.Preload()
			}
		}
	}
	return nil
}

// Show implements AdHost. It returns ErrAdBusy when the same ad object is already showing.
func (h *MiniGameAdHost) Show(kind AdKind, unitID string, done func(ended bool, err error)) error {
	return h.show(kind, unitID, nil, done)
}

// ShowBannerWithFrame implements AdBannerFrameHost, creating or repositioning the banner ad for unitID at frame before showing it.
func (h *MiniGameAdHost) ShowBannerWithFrame(unitID string, frame AdBannerFrame, done func(ended bool, err error)) error {
	if err := frame.Validate(); err != nil {
		return err
	}
	return h.show(Banner, unitID, &frame, done)
}

func (h *MiniGameAdHost) show(kind AdKind, unitID string, frame *AdBannerFrame, done func(ended bool, err error)) error {
	if h.driver == nil {
		return ErrAdUnavailable
	}
	s, _, err := h.slot(kind, unitID, frame)
	if err != nil {
		return err
	}
	h.mu.Lock()
	if s.done != nil {
		h.mu.Unlock()
		return ErrAdBusy
	}
	s.done = done
	s.show++
	show := s.show
	h.mu.Unlock()
	s.ad.Show(func(err error) {
		if err == nil {
			h.shown(s, show)
			return
		}
		if s.kind == Banner || errors.Is(err, ErrAdUnavailable) {
			h.finishShow(s, show, err)
			return
		}
		if !h.running(s, show) {
			return
		}
		s.ad.Load(func(err error) {
			if err != nil {
				h.finishShow(s, show, err)
				return
			}
			if !h.running(s, show) {
				return
			}
			s.ad.Show(func(err error) {
				if err != nil {
					h.finishShow(s, show, err)
					return
				}
				h.shown(s, show)
			})
		})
	})
	return nil
}

// HideBanner implements AdBannerHost, hiding the banner shown for unitID; it does nothing when no banner was created for it.
func (h *MiniGameAdHost) HideBanner(unitID string) error {
	h.mu.Lock()
	s := h.slots[miniGameAdKey{Banner, unitID}]
	h.mu.Unlock()
	if s != nil {
		s.ad.Hide()
	}
	return nil
}

// slot returns the ad object for kind and unitID, creating it and registering its handlers on first use (or recreating a banner when called with a new AdBannerFrame).
func (h *MiniGameAdHost) slot(kind AdKind, unitID string, frame *AdBannerFrame) (*miniGameAdSlot, bool, error) {
	key := miniGameAdKey{kind, unitID}
	h.mu.Lock()
	defer h.mu.Unlock()
	if s, ok := h.slots[key]; ok {
		if kind != Banner || frame == nil || sameBannerFrame(s.frame, frame) {
			return s, false, nil
		}
		if s.done != nil {
			return nil, false, ErrAdBusy
		}
		s.ad.Hide()
		if d, ok := s.ad.(miniGameDestroyableAd); ok {
			d.Destroy()
		}
		delete(h.slots, key)
	}
	var (
		ad  MiniGameAd
		err error
	)
	if kind == Banner && frame != nil {
		if bd, ok := h.driver.(MiniGameBannerDriver); ok {
			ad, err = bd.CreateBannerAd(unitID, *frame)
		} else {
			ad, err = h.driver.CreateAd(kind, unitID)
		}
	} else {
		ad, err = h.driver.CreateAd(kind, unitID)
	}
	if err != nil {
		return nil, false, fmt.Errorf("liveops: create %s ad %q: %w", kind, unitID, err)
	}
	if ad == nil {
		return nil, false, fmt.Errorf("liveops: create %s ad %q: driver returned no ad", kind, unitID)
	}
	var frameCopy *AdBannerFrame
	if frame != nil {
		f := *frame
		frameCopy = &f
	}
	s := &miniGameAdSlot{kind: kind, ad: ad, frame: frameCopy}
	ad.OnClose(func(ended bool) { h.finish(s, ended, nil) })
	ad.OnError(func(err error) { h.finish(s, false, err) })
	h.slots[key] = s
	return s, true, nil
}

func sameBannerFrame(a, b *AdBannerFrame) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Left == b.Left && a.Top == b.Top && a.Width == b.Width
}

// shown handles a resolved show: a banner's show is over once it is on screen, while rewarded and interstitial ads wait for their close event.
func (h *MiniGameAdHost) shown(s *miniGameAdSlot, show uint64) {
	if s.kind == Banner {
		h.finishShow(s, show, nil)
	}
}

// running reports whether show is still the slot's running show.
func (h *MiniGameAdHost) running(s *miniGameAdSlot, show uint64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return s.done != nil && s.show == show
}

// finishShow ends show with err if it is still running, for promises that settle after their show may have ended.
func (h *MiniGameAdHost) finishShow(s *miniGameAdSlot, show uint64, err error) {
	h.mu.Lock()
	var done func(bool, error)
	if s.show == show {
		done, s.done = s.done, nil
	}
	h.mu.Unlock()
	if done != nil {
		done(false, err)
	}
}

// finish reports the running show's result once and marks the slot idle; events with no show running, such as a banner's later errors, are dropped.
func (h *MiniGameAdHost) finish(s *miniGameAdSlot, ended bool, err error) {
	h.mu.Lock()
	done := s.done
	s.done = nil
	h.mu.Unlock()
	if done != nil {
		done(ended, err)
	}
}
