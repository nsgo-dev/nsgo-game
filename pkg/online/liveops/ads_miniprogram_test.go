package liveops

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/miniprogram"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMiniProgramAdDriverNilAndUnsupportedAPIs(t *testing.T) {
	nilDriver := NewMiniProgramAdDriver(nil)
	if _, err := nilDriver.CreateAd(Rewarded, "u"); !errors.Is(err, ErrAdUnavailable) {
		t.Fatalf("nil scope CreateAd = %v, want ErrAdUnavailable", err)
	}
	if _, err := nilDriver.CreateBannerAd("u", AdBannerFrame{Width: 300}); !errors.Is(err, ErrAdUnavailable) {
		t.Fatalf("nil scope CreateBannerAd = %v, want ErrAdUnavailable", err)
	}

	var cx *core.Scope
	nsgotest.Start(t, func(s *core.Scope) core.Node {
		cx = s
		return core.View{}
	}, nsgotest.Environment(core.Environment{MiniProgramAPIs: 0}))

	d := NewMiniProgramAdDriver(cx)
	for _, kind := range []AdKind{Rewarded, Interstitial, Banner} {
		if _, err := d.CreateAd(kind, "u"); !errors.Is(err, ErrAdUnavailable) || !errors.Is(err, miniprogram.ErrUnsupported) {
			t.Fatalf("CreateAd(%s) without API = %v, want ErrAdUnavailable and miniprogram.ErrUnsupported", kind, err)
		}
	}
	if _, err := d.CreateBannerAd("u", AdBannerFrame{Width: 300}); !errors.Is(err, ErrAdUnavailable) || !errors.Is(err, miniprogram.ErrUnsupported) {
		t.Fatalf("CreateBannerAd without API = %v, want ErrAdUnavailable and miniprogram.ErrUnsupported", err)
	}
	if _, err := d.CreateBannerAd("u", AdBannerFrame{Width: 0}); err == nil {
		t.Fatal("CreateBannerAd accepted zero width")
	}

	// A WeChat mini program supports rewarded and interstitial ads, but not banner ads.
	var progCX *core.Scope
	nsgotest.Start(t, func(s *core.Scope) core.Node {
		progCX = s
		return core.View{}
	}, nsgotest.Environment(core.Environment{MiniProgramAPIs: core.MiniProgramRewardedAd | core.MiniProgramInterstitialAd}))

	progDriver := NewMiniProgramAdDriver(progCX)
	if _, err := progDriver.CreateAd(Rewarded, "rv"); err != nil {
		t.Fatalf("mini program rewarded CreateAd = %v", err)
	}
	if _, err := progDriver.CreateAd(Interstitial, "int"); err != nil {
		t.Fatalf("mini program interstitial CreateAd = %v", err)
	}
	if _, err := progDriver.CreateAd(Banner, "ban"); !errors.Is(err, ErrAdUnavailable) || !errors.Is(err, miniprogram.ErrUnsupported) {
		t.Fatalf("mini program banner CreateAd = %v, want ErrAdUnavailable", err)
	}
	if _, err := progDriver.CreateAd(AdKind("popup"), "x"); err == nil {
		t.Fatal("CreateAd accepted unknown kind")
	}
}

func TestMiniProgramAdDriverRealScopeOffMiniGameReportsUnavailable(t *testing.T) {
	var cx *core.Scope
	app := nsgotest.Start(t, func(s *core.Scope) core.Node {
		cx = s
		return core.View{}
	}, nsgotest.Environment(core.Environment{
		MiniProgramAPIs: core.MiniProgramRewardedAd | core.MiniProgramInterstitialAd | core.MiniProgramBannerAd,
	}))

	cfg := &AdsConfig{Version: AdsVersion, Placements: []AdPlacement{
		{Name: "revive", Kind: Rewarded, UnitID: "u-rv"},
		{Name: "level-end", Kind: Interstitial, UnitID: "u-int"},
		{Name: "menu", Kind: Banner, UnitID: "u-ban", Banner: &AdBannerFrame{Left: 8, Top: 500, Width: 300}},
	}}
	host := NewMiniGameAdHost(NewMiniProgramAdDriver(cx))
	if err := host.Prepare(cfg); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	var paused []bool
	ads := NewAds(AdsOptions{
		Host:   host,
		Config: cfg,
		Hooks: BreakHooks{
			Pause:  func() { paused = append(paused, true) },
			Resume: func() { paused = append(paused, false) },
		},
	})
	var got []AdResult
	rec := func(s AdShow) { got = append(got, s.Result) }
	if err := ads.ShowRewarded("revive", rec); err != nil {
		t.Fatalf("ShowRewarded: %v", err)
	}
	app.Settle()
	if err := ads.ShowInterstitial("level-end", rec); err != nil {
		t.Fatalf("ShowInterstitial: %v", err)
	}
	app.Settle()
	if err := ads.ShowBanner("menu", rec); err != nil {
		t.Fatalf("ShowBanner: %v", err)
	}
	app.Settle()
	if err := ads.HideBanner("menu"); err != nil {
		t.Fatalf("HideBanner: %v", err)
	}

	// Off js/wasm, NSGo's miniprogram bridge answers ErrUnsupported, which the driver maps to ErrAdUnavailable -> AdFailed, and restores hooks cleanly.
	if len(got) != 3 || got[0] != AdFailed || got[1] != AdFailed || got[2] != AdFailed {
		t.Fatalf("results = %v, want [failed failed failed]", got)
	}
	if !equalBools(paused, []bool{true, false, true, false, true, false}) {
		t.Fatalf("paused = %v, want balanced pause/resume pairs", paused)
	}
}

type fakeMPRewarded struct {
	unit      string
	loads     []func(error)
	shows     []func(error)
	onClose   func(bool)
	onError   func(error)
	destroyed int
}

func (f *fakeMPRewarded) Load(done func(error))  { f.loads = append(f.loads, done) }
func (f *fakeMPRewarded) Show(done func(error))  { f.shows = append(f.shows, done) }
func (f *fakeMPRewarded) OnClose(fn func(bool))  { f.onClose = fn }
func (f *fakeMPRewarded) OnError(fn func(error)) { f.onError = fn }
func (f *fakeMPRewarded) Destroy()               { f.destroyed++ }

type fakeMPInterstitial struct {
	unit      string
	loads     []func(error)
	shows     []func(error)
	onClose   func()
	onError   func(error)
	destroyed int
}

func (f *fakeMPInterstitial) Load(done func(error))  { f.loads = append(f.loads, done) }
func (f *fakeMPInterstitial) Show(done func(error))  { f.shows = append(f.shows, done) }
func (f *fakeMPInterstitial) OnClose(fn func())      { f.onClose = fn }
func (f *fakeMPInterstitial) OnError(fn func(error)) { f.onError = fn }
func (f *fakeMPInterstitial) Destroy()               { f.destroyed++ }

type fakeMPBanner struct {
	unit      string
	frame     miniprogram.BannerFrame
	loads     []func(error)
	shows     []func(error)
	hidden    int
	onError   func(error)
	destroyed int
}

func (f *fakeMPBanner) Load(done func(error))  { f.loads = append(f.loads, done) }
func (f *fakeMPBanner) Show(done func(error))  { f.shows = append(f.shows, done) }
func (f *fakeMPBanner) Hide()                  { f.hidden++ }
func (f *fakeMPBanner) OnError(fn func(error)) { f.onError = fn }
func (f *fakeMPBanner) Destroy()               { f.destroyed++ }

func TestMiniProgramAdDriverEndToEndWithHostErrorsAndFrames(t *testing.T) {
	savedPlatform := currentMiniProgramPlatform
	currentMiniProgramPlatform = func() string { return string(miniprogram.WeChat) }
	t.Cleanup(func() { currentMiniProgramPlatform = savedPlatform })

	var cx *core.Scope
	nsgotest.Start(t, func(s *core.Scope) core.Node {
		cx = s
		return core.View{}
	}, nsgotest.Environment(core.Environment{
		MiniProgramAPIs: core.MiniProgramRewardedAd | core.MiniProgramInterstitialAd | core.MiniProgramBannerAd,
	}))

	var (
		rewardeds     []*fakeMPRewarded
		interstitials []*fakeMPInterstitial
		banners       []*fakeMPBanner
	)
	driver := NewMiniProgramAdDriver(cx)
	driver.factory = miniProgramAdFactory{
		newRewarded: func(_ *core.Scope, unitID string) mpRewardedAd {
			ad := &fakeMPRewarded{unit: unitID}
			rewardeds = append(rewardeds, ad)
			return ad
		},
		newInterstitial: func(_ *core.Scope, unitID string) mpInterstitialAd {
			ad := &fakeMPInterstitial{unit: unitID}
			interstitials = append(interstitials, ad)
			return ad
		},
		newBanner: func(_ *core.Scope, unitID string, frame miniprogram.BannerFrame) mpBannerAd {
			ad := &fakeMPBanner{unit: unitID, frame: frame}
			banners = append(banners, ad)
			return ad
		},
	}

	cfg, err := ParseAds([]byte(`version: 1
placements:
  - name: revive
    kind: rewarded
    units:
      wechat: wx-rv
      douyin: tt-rv
  - name: level-end
    kind: interstitial
    units:
      wechat: wx-int
      douyin: tt-int
  - name: menu
    kind: banner
    units:
      wechat: wx-ban
      douyin: tt-ban
    banner:
      left: 16
      top: 560
      width: 300
`))
	if err != nil {
		t.Fatal(err)
	}

	host := NewMiniGameAdHost(driver)
	if err := host.Prepare(cfg); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if len(rewardeds) != 1 || rewardeds[0].unit != "wx-rv" || len(rewardeds[0].loads) != 1 {
		t.Fatalf("prepared rewarded = %+v", rewardeds)
	}
	if len(interstitials) != 1 || interstitials[0].unit != "wx-int" || len(interstitials[0].loads) != 1 {
		t.Fatalf("prepared interstitial = %+v", interstitials)
	}
	wantMPFrame := miniprogram.BannerFrame{Left: 16, Top: 560, Width: 300}
	if len(banners) != 1 || banners[0].unit != "wx-ban" || banners[0].frame != wantMPFrame || len(banners[0].loads) != 1 {
		t.Fatalf("prepared banner = %+v", banners)
	}

	ads := NewAds(AdsOptions{Host: host, Config: cfg})
	var got []AdResult
	rec := func(s AdShow) { got = append(got, s.Result) }

	// Rewarded video: early close -> skipped, full watch -> rewarded (at most once on double close), code 1004 -> no_fill.
	if err := ads.ShowRewarded("revive", rec); err != nil {
		t.Fatal(err)
	}
	rewardeds[0].shows[0](nil)
	rewardeds[0].onClose(false)
	rewardeds[0].onClose(false)

	if err := ads.ShowRewarded("revive", rec); err != nil {
		t.Fatal(err)
	}
	rewardeds[0].shows[1](nil)
	rewardeds[0].onClose(true)
	rewardeds[0].onClose(true)

	if err := ads.ShowRewarded("revive", rec); err != nil {
		t.Fatal(err)
	}
	rewardeds[0].onError(&miniprogram.HostError{API: "createRewardedVideoAd", Code: MiniGameAdNoFillCode, Message: "no suitable ad"})

	// Interstitial: close -> shown.
	if err := ads.ShowInterstitial("level-end", rec); err != nil {
		t.Fatal(err)
	}
	interstitials[0].shows[0](nil)
	interstitials[0].onClose()

	// Banner: show with YAML frame, hide, then reposition with ShowBannerAt.
	if err := ads.ShowBanner("menu", rec); err != nil {
		t.Fatal(err)
	}
	banners[0].shows[0](nil)
	if err := ads.HideBanner("menu"); err != nil {
		t.Fatal(err)
	}
	if banners[0].hidden != 1 {
		t.Fatalf("banner hidden = %d, want 1", banners[0].hidden)
	}
	moved := AdBannerFrame{Left: 20, Top: 620, Width: 320}
	if err := ads.ShowBannerAt("menu", moved, rec); err != nil {
		t.Fatal(err)
	}
	if len(banners) != 2 || banners[0].destroyed != 1 {
		t.Fatalf("repositioned banners = %d, old destroyed = %d", len(banners), banners[0].destroyed)
	}
	wantMoved := miniprogram.BannerFrame{Left: 20, Top: 620, Width: 320}
	if banners[1].frame != wantMoved {
		t.Fatalf("moved banner frame = %+v, want %+v", banners[1].frame, wantMoved)
	}
	banners[1].shows[0](nil)

	want := []AdResult{AdSkipped, AdRewarded, AdNoFill, AdShown, AdShown, AdShown}
	if len(got) != len(want) {
		t.Fatalf("results = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("results = %v, want %v", got, want)
		}
	}
}

func TestTranslateMiniProgramAdErrorPreservesTypes(t *testing.T) {
	noFill := translateMiniProgramAdError(&miniprogram.HostError{API: "createRewardedVideoAd", Code: MiniGameAdNoFillCode, Message: "no ad"})
	if !errors.Is(noFill, ErrAdNoFill) {
		t.Fatalf("1004 error %v does not match ErrAdNoFill", noFill)
	}
	var mge *MiniGameAdError
	if !errors.As(noFill, &mge) || mge.Code != MiniGameAdNoFillCode || mge.Message != "no ad" {
		t.Fatalf("MiniGameAdError = %+v", mge)
	}
	var he *miniprogram.HostError
	if !errors.As(noFill, &he) || he.API != "createRewardedVideoAd" {
		t.Fatalf("HostError = %+v", he)
	}

	unsup := translateMiniProgramAdError(miniprogram.ErrUnsupported)
	if !errors.Is(unsup, ErrAdUnavailable) || !errors.Is(unsup, miniprogram.ErrUnsupported) {
		t.Fatalf("unsupported error = %v", unsup)
	}
}
