package liveops

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"testing"
	"time"
)

// fakeAdHost answers each Show synchronously unless hold is set, in which case it keeps done for the test to call.
type fakeAdHost struct {
	calls   int
	kinds   []AdKind
	units   []string
	end     bool
	err     error
	twice   bool
	hold    bool
	pending func(bool, error)
}

func (f *fakeAdHost) Show(kind AdKind, placement string, done func(bool, error)) error {
	f.calls++
	f.kinds = append(f.kinds, kind)
	f.units = append(f.units, placement)
	if f.hold {
		f.pending = done
		return nil
	}
	done(f.end, f.err)
	if f.twice {
		done(f.end, f.err)
	}
	return nil
}

func TestRewardedOnlyCompletesOnEndedAndOnce(t *testing.T) {
	f := &fakeAdHost{end: false, twice: true}
	var got []AdResult
	a := &Ads{Host: f}
	if err := a.ShowRewarded("coin", func(s AdShow) { got = append(got, s.Result) }); err != nil {
		t.Fatal(err)
	}
	f.end = true
	if err := a.ShowRewarded("coin", func(s AdShow) { got = append(got, s.Result) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != AdSkipped || got[1] != AdRewarded {
		t.Fatalf("results = %v, want [skipped rewarded]", got)
	}
	if f.kinds[0] != Rewarded {
		t.Fatalf("kind = %q", f.kinds[0])
	}
}

func TestRewardedNoFillAndFailure(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want AdResult
	}{
		{err: ErrAdNoFill, want: AdNoFill},
		{err: errors.New("host broke"), want: AdFailed},
	} {
		f := &fakeAdHost{end: true, err: tc.err}
		var got AdResult
		a := &Ads{Host: f}
		_ = a.ShowRewarded("coin", func(s AdShow) { got = s.Result })
		if got != tc.want {
			t.Fatalf("err %v: result = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestAdsPausesResetsInputAndRefusesOverlap(t *testing.T) {
	f := &fakeAdHost{hold: true}
	var pauses []bool
	var mutes []bool
	resets := 0
	a := &Ads{Host: f, Hooks: BreakHooks{Pause: func() { pauses = append(pauses, true) }, Resume: func() { pauses = append(pauses, false) }, Mute: func() { mutes = append(mutes, true) }, Unmute: func() { mutes = append(mutes, false) }, ResetInput: func() { resets++ }}}
	var got AdResult
	if err := a.ShowRewarded("coin", func(s AdShow) { got = s.Result }); err != nil {
		t.Fatal(err)
	}
	if len(pauses) != 1 || !pauses[0] || len(mutes) != 1 || !mutes[0] || resets != 1 {
		t.Fatalf("while showing: pauses = %v, mutes = %v, resets = %d", pauses, mutes, resets)
	}
	var second AdResult
	if err := a.ShowInterstitial("i", func(s AdShow) { second = s.Result }); !errors.Is(err, ErrAdBusy) || second != AdFailed {
		t.Fatalf("overlapping show: err = %v, result = %q", err, second)
	}
	if f.calls != 1 || len(pauses) != 1 {
		t.Fatalf("overlapping show reached the host or touched pause: calls = %d, pauses = %v", f.calls, pauses)
	}
	f.pending(true, nil)
	if got != AdRewarded || len(pauses) != 2 || pauses[1] || len(mutes) != 2 || mutes[1] {
		t.Fatalf("after close: result = %q, pauses = %v, mutes = %v", got, pauses, mutes)
	}
	f.hold = false
	if err := a.ShowInterstitial("i", func(s AdShow) { second = s.Result }); err != nil || second != AdShown {
		t.Fatalf("show after close: err = %v, result = %q", err, second)
	}
}

func TestAdsConfigRoundTripAndStrictValidation(t *testing.T) {
	cfg, err := ParseAds([]byte("version: 1\ninterstitialInterval: 30s\ninterstitialCap: 3\nplacements:\n  - name: reward\n    kind: rewarded\n    unitId: unit-reward\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.InterstitialInterval != 30*time.Second || cfg.InterstitialCap != 3 || len(cfg.Placements) != 1 {
		t.Fatalf("config = %+v", cfg)
	}
	encoded, err := EncodeAds(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := ParseAds(encoded)
	if err != nil || again.InterstitialInterval != cfg.InterstitialInterval || !reflect.DeepEqual(again.Placements[0], cfg.Placements[0]) {
		t.Fatalf("round trip = %+v, %v", again, err)
	}
	if _, err := ParseAds([]byte("version: 1\nunknown: true\n")); err == nil {
		t.Fatal("unknown ads field was accepted")
	}
}

func TestInterstitialCapsAndInterval(t *testing.T) {
	now := time.Now()
	f := &fakeAdHost{}
	a := &Ads{Host: f, InterstitialCap: 2, InterstitialInterval: time.Minute, Now: func() time.Time { return now }}
	var got []AdResult
	record := func(s AdShow) { got = append(got, s.Result) }
	_ = a.ShowInterstitial("i", record)
	_ = a.ShowInterstitial("i", record)
	now = now.Add(time.Minute)
	_ = a.ShowInterstitial("i", record)
	now = now.Add(time.Hour)
	_ = a.ShowInterstitial("i", record)
	want := []AdResult{AdShown, AdCapped, AdShown, AdCapped}
	if f.calls != 2 || len(got) != len(want) {
		t.Fatalf("calls = %d, results = %v, want %v", f.calls, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("results = %v, want %v", got, want)
		}
	}
}

func TestDisabledStopsInterstitialsButNotRewarded(t *testing.T) {
	f := &fakeAdHost{end: true}
	a := &Ads{Host: f, Disabled: func() bool { return true }}
	var inter, reward AdResult
	_ = a.ShowInterstitial("i", func(s AdShow) { inter = s.Result })
	_ = a.ShowRewarded("coin", func(s AdShow) { reward = s.Result })
	if inter != AdCapped || reward != AdRewarded || f.calls != 1 {
		t.Fatalf("interstitial = %q, rewarded = %q, calls = %d", inter, reward, f.calls)
	}
}

func TestBannerUsesLifecycleAndDisabledPredicate(t *testing.T) {
	f := &fakeAdHost{}
	var paused, muted []bool
	a := NewAds(AdsOptions{Host: f, Hooks: BreakHooks{Pause: func() { paused = append(paused, true) }, Resume: func() { paused = append(paused, false) }, Mute: func() { muted = append(muted, true) }, Unmute: func() { muted = append(muted, false) }}})
	var result AdResult
	if err := a.ShowBanner("top", func(s AdShow) { result = s.Result }); err != nil || result != AdShown {
		t.Fatalf("banner = %v, %q", err, result)
	}
	if len(paused) != 2 || !paused[0] || paused[1] || len(muted) != 2 || !muted[0] || muted[1] {
		t.Fatalf("lifecycle pauses=%v mutes=%v", paused, muted)
	}
	a.Disabled = func() bool { return true }
	if err := a.ShowBanner("top", func(s AdShow) { result = s.Result }); err != nil || result != AdCapped {
		t.Fatalf("disabled banner = %v, %q", err, result)
	}
}

func TestNewAdsShowsDeclaredUnitIDs(t *testing.T) {
	cfg, err := ParseAds([]byte("version: 1\nplacements:\n  - name: revive\n    kind: rewarded\n    unitId: adunit-revive\n  - name: menu\n    kind: banner\n    unitId: adunit-menu\n"))
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeAdHost{end: true}
	a := NewAds(AdsOptions{Host: f, Config: cfg})
	var got []AdResult
	record := func(s AdShow) { got = append(got, s.Result) }
	if err := a.ShowRewarded("revive", record); err != nil {
		t.Fatal(err)
	}
	if err := a.ShowBanner("menu", record); err != nil {
		t.Fatal(err)
	}
	if err := a.ShowInterstitial("revive", record); !errors.Is(err, ErrAdPlacement) {
		t.Fatalf("interstitial on a rewarded placement: err = %v, want ErrAdPlacement", err)
	}
	if err := a.ShowRewarded("missing", record); !errors.Is(err, ErrAdPlacement) {
		t.Fatalf("undeclared placement: err = %v, want ErrAdPlacement", err)
	}
	want := []AdResult{AdRewarded, AdShown, AdFailed, AdFailed}
	if f.calls != 2 || len(f.units) != 2 || f.units[0] != "adunit-revive" || f.units[1] != "adunit-menu" || len(got) != len(want) {
		t.Fatalf("calls = %d, units = %v, results = %v, want %v", f.calls, f.units, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("results = %v, want %v", got, want)
		}
	}
}

func TestEncodeAdsWritesCanonicalIntervals(t *testing.T) {
	out, err := EncodeAds(&AdsConfig{Version: AdsVersion, InterstitialInterval: 90 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ParseAds(out)
	if err != nil || cfg.InterstitialInterval != 90*time.Second {
		t.Fatalf("ParseAds(%q) = %+v, %v", out, cfg, err)
	}
}

// adsEventProvider records the analytics events Ads tracks.
type adsEventProvider struct{ events []Event }

func (p *adsEventProvider) Send(e Event) error { p.events = append(p.events, e); return nil }
func (p *adsEventProvider) Flush() error       { return nil }

func TestAdShowsCarryIDsAndTrackOnlyWithConsent(t *testing.T) {
	provider := &adsEventProvider{}
	an := NewMemoryAnalytics(provider)
	next := 0
	f := &fakeAdHost{end: true}
	a := NewAds(AdsOptions{Host: f, Analytics: an, Disabled: func() bool { return true }, NewShowID: func() string { next++; return fmt.Sprintf("show-%d", next) }})
	var got []AdShow
	record := func(s AdShow) { got = append(got, s) }
	_ = a.ShowRewarded("revive", record)
	if len(provider.events) != 0 {
		t.Fatalf("tracked %d events before consent", len(provider.events))
	}
	if err := an.SetConsent(ConsentGranted); err != nil {
		t.Fatal(err)
	}
	_ = a.ShowRewarded("revive", record)
	_ = a.ShowInterstitial("level-end", record)
	want := []AdShow{
		{ID: "show-1", Kind: Rewarded, Placement: "revive", Result: AdRewarded},
		{ID: "show-2", Kind: Rewarded, Placement: "revive", Result: AdRewarded},
		{ID: "show-3", Kind: Interstitial, Placement: "level-end", Result: AdCapped},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("shows = %+v, want %+v", got, want)
	}
	if len(provider.events) != 2 {
		t.Fatalf("events = %+v, want two after consent", provider.events)
	}
	for i, e := range provider.events {
		s := want[i+1]
		wantProps := map[string]any{"id": s.ID, "kind": string(s.Kind), "placement": s.Placement, "result": string(s.Result)}
		if e.Name != AdShowEvent || !reflect.DeepEqual(e.Properties, wantProps) {
			t.Fatalf("event %d = %s %v, want %s %v", i, e.Name, e.Properties, AdShowEvent, wantProps)
		}
	}
}

func TestDefaultAdShowIDsAreUnique(t *testing.T) {
	a := &Ads{Host: &fakeAdHost{end: true}}
	seen := map[string]bool{}
	for range 100 {
		_ = a.ShowRewarded("coin", func(s AdShow) {
			if s.ID == "" || seen[s.ID] {
				t.Fatalf("show ID %q is empty or repeated", s.ID)
			}
			seen[s.ID] = true
		})
	}
}

// adsBridge records the holds Ads takes through a BreakBridge.
type adsBridge struct{ timeline *[]string }

func (b adsBridge) HoldPause() func() {
	*b.timeline = append(*b.timeline, "hold pause")
	return func() { *b.timeline = append(*b.timeline, "release pause") }
}

func (b adsBridge) SuspendAudio() func() {
	*b.timeline = append(*b.timeline, "hold audio")
	return func() { *b.timeline = append(*b.timeline, "release audio") }
}

func (adsBridge) OnEvent(func(string)) func() { return func() {} }

func TestAdsSuspendTheGameAsPortalBreaksDo(t *testing.T) {
	var timeline []string
	rec := func(s string) func() { return func() { timeline = append(timeline, s) } }
	f := &fakeAdHost{hold: true}
	a := NewAds(AdsOptions{Host: f, Bridge: adsBridge{&timeline}, Hooks: BreakHooks{Pause: rec("pause"), Mute: rec("mute"), ResetInput: rec("reset"), Unmute: rec("unmute"), Resume: rec("resume")}})
	var got AdShow
	if err := a.ShowRewarded("coin", func(s AdShow) { got = s; timeline = append(timeline, "done") }); err != nil {
		t.Fatal(err)
	}
	f.pending(true, nil)
	want := []string{"hold pause", "pause", "hold audio", "mute", "reset", "unmute", "release audio", "resume", "release pause", "done"}
	if !reflect.DeepEqual(timeline, want) || got.Result != AdRewarded {
		t.Fatalf("timeline = %v, result = %q; want %v, rewarded", timeline, got.Result, want)
	}
}

// countingBridge counts the pause and audio holds still taken through a BreakBridge.
type countingBridge struct{ pause, audio int }

func (b *countingBridge) HoldPause() func() {
	b.pause++
	return func() { b.pause-- }
}

func (b *countingBridge) SuspendAudio() func() {
	b.audio++
	return func() { b.audio-- }
}

func (*countingBridge) OnEvent(func(string)) func() { return func() {} }

// A show requested while the previous one is still restoring the game, as a host goroutine finishing an ad can race the game asking for the next, must not start: the composed hooks keep one hold of each kind, so a second show would replace the first's holds and leave the loop paused for good.
func TestAdsStayBusyUntilTheGameIsRestored(t *testing.T) {
	bridge := &countingBridge{}
	f := &fakeAdHost{hold: true}
	var (
		a      *Ads
		nested AdShow
		err    error
	)
	a = NewAds(AdsOptions{Host: f, Bridge: bridge, Hooks: BreakHooks{Resume: func() {
		err = a.ShowInterstitial("i", func(s AdShow) { nested = s })
	}}})
	if err := a.ShowRewarded("coin", nil); err != nil {
		t.Fatal(err)
	}
	f.pending(true, nil)
	if !errors.Is(err, ErrAdBusy) || nested.Result != AdFailed {
		t.Fatalf("show during restore = %q, %v; want failed, ErrAdBusy", nested.Result, err)
	}
	if bridge.pause != 0 || bridge.audio != 0 {
		t.Fatalf("holds left after the ad: pause %d, audio %d", bridge.pause, bridge.audio)
	}
	if err := a.ShowInterstitial("i", nil); err != nil || f.calls != 2 {
		t.Fatalf("show after restore = %v, host calls %d; want nil, 2", err, f.calls)
	}
}

// adsPortalSDK answers portal breaks with reward, err and block for Portal.AdHost tests.
type adsPortalSDK struct {
	reward bool
	err    error
	block  chan struct{}
}

func (*adsPortalSDK) LoadingFinished(context.Context) error { return nil }
func (*adsPortalSDK) GameplayStart(context.Context) error   { return nil }
func (*adsPortalSDK) GameplayStop(context.Context) error    { return nil }

func (s *adsPortalSDK) CommercialBreak(ctx context.Context) error {
	if s.block != nil {
		select {
		case <-s.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return s.err
}

func (s *adsPortalSDK) RewardedBreak(ctx context.Context) (bool, error) {
	if err := s.CommercialBreak(ctx); err != nil {
		return false, err
	}
	return s.reward, nil
}

// showAndWait runs show and waits for its AdShow, which Portal.AdHost reports from another goroutine when it has no scope.
func showAndWait(t *testing.T, show func(string, func(AdShow)) error, placement string) (AdShow, error) {
	t.Helper()
	ch := make(chan AdShow, 1)
	err := show(placement, func(s AdShow) { ch <- s })
	select {
	case s := <-ch:
		return s, err
	case <-time.After(5 * time.Second):
		t.Fatalf("show %q never reported", placement)
		return AdShow{}, err
	}
}

func TestPortalAdHostShowsBreaksThroughAds(t *testing.T) {
	sdk := &adsPortalSDK{reward: true}
	p := &Portal{Provider: PortalPoki, SDK: sdk, Timeout: time.Second}
	var paused []bool
	a := NewAds(AdsOptions{Host: p.AdHost(nil), Hooks: BreakHooks{Pause: func() { paused = append(paused, true) }, Resume: func() { paused = append(paused, false) }}})

	if s, err := showAndWait(t, a.ShowRewarded, "revive"); err != nil || s.Result != AdRewarded {
		t.Fatalf("granted rewarded break = %q, %v", s.Result, err)
	}
	sdk.reward = false
	if s, _ := showAndWait(t, a.ShowRewarded, "revive"); s.Result != AdSkipped {
		t.Fatalf("ungranted rewarded break = %q, want skipped", s.Result)
	}
	if s, err := showAndWait(t, a.ShowInterstitial, "level-end"); err != nil || s.Result != AdShown {
		t.Fatalf("commercial break = %q, %v", s.Result, err)
	}
	sdk.err = errors.New("adError")
	if s, _ := showAndWait(t, a.ShowInterstitial, "level-end"); s.Result != AdFailed {
		t.Fatalf("failed commercial break = %q, want failed", s.Result)
	}
	if s, err := showAndWait(t, a.ShowBanner, "menu"); !errors.Is(err, ErrAdUnavailable) || s.Result != AdFailed {
		t.Fatalf("banner = %q, %v; want failed, ErrAdUnavailable", s.Result, err)
	}
	if !reflect.DeepEqual(paused, []bool{true, false, true, false, true, false, true, false, true, false}) {
		t.Fatalf("pauses = %v", paused)
	}

	sdk.err, sdk.block = nil, make(chan struct{})
	ch := make(chan AdShow, 1)
	if err := a.ShowRewarded("revive", func(s AdShow) { ch <- s }); err != nil {
		t.Fatal(err)
	}
	if err := p.Break(context.Background()); !errors.Is(err, ErrPortalBusy) {
		t.Fatalf("portal break during an ad = %v, want ErrPortalBusy", err)
	}
	close(sdk.block)
	if s := <-ch; s.Result != AdSkipped {
		t.Fatalf("blocked rewarded break = %q, want skipped", s.Result)
	}

	sdk.block = make(chan struct{})
	p.Timeout = 20 * time.Millisecond
	if s, _ := showAndWait(t, a.ShowRewarded, "revive"); s.Result != AdFailed {
		t.Fatalf("timed-out rewarded break = %q, want failed", s.Result)
	}
	close(sdk.block)

	none := NewAds(AdsOptions{Host: (&Portal{}).AdHost(nil)})
	if s, err := showAndWait(t, none.ShowRewarded, "revive"); !errors.Is(err, ErrAdUnavailable) || s.Result != AdFailed {
		t.Fatalf("no portal = %q, %v; want failed, ErrAdUnavailable", s.Result, err)
	}
}

type fakeFramedBannerHost struct {
	fakeAdHost
	frames []AdBannerFrame
	hidden []string
}

func (f *fakeFramedBannerHost) ShowBannerWithFrame(placement string, frame AdBannerFrame, done func(bool, error)) error {
	f.frames = append(f.frames, frame)
	return f.Show(Banner, placement, done)
}

func (f *fakeFramedBannerHost) HideBanner(placement string) error {
	f.hidden = append(f.hidden, placement)
	return nil
}

func TestAdsResolvesPerPlatformUnitsAndBannerFrames(t *testing.T) {
	cfg, err := ParseAds([]byte(`version: 1
placements:
  - name: revive
    kind: rewarded
    units:
      wechat: wx-rv
      douyin: tt-rv
  - name: menu
    kind: banner
    units:
      wechat: wx-banner
      douyin: tt-banner
    banner:
      left: 10
      top: 500
      width: 320
`))
	if err != nil {
		t.Fatal(err)
	}

	host := &fakeFramedBannerHost{fakeAdHost: fakeAdHost{end: true}}
	ads := NewAds(AdsOptions{Host: host, Config: cfg, Platform: "douyin"})
	// Mutating cfg after NewAds must not affect the Ads instance.
	cfg.Placements[0].Units["douyin"] = "mutated"
	cfg.Placements[1].Banner.Width = 999

	var got []AdResult
	rec := func(s AdShow) { got = append(got, s.Result) }
	if err := ads.ShowRewarded("revive", rec); err != nil {
		t.Fatal(err)
	}
	if err := ads.ShowBanner("menu", rec); err != nil {
		t.Fatal(err)
	}
	override := AdBannerFrame{Left: 24, Top: 600, Width: 300}
	if err := ads.ShowBannerAt("menu", override, rec); err != nil {
		t.Fatal(err)
	}
	if err := ads.HideBanner("menu"); err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(host.units, []string{"tt-rv", "tt-banner", "tt-banner"}) {
		t.Fatalf("units = %v, want [tt-rv tt-banner tt-banner]", host.units)
	}
	wantFrames := []AdBannerFrame{{Left: 10, Top: 500, Width: 320}, override}
	if !reflect.DeepEqual(host.frames, wantFrames) {
		t.Fatalf("frames = %+v, want %+v", host.frames, wantFrames)
	}
	if !reflect.DeepEqual(host.hidden, []string{"tt-banner"}) {
		t.Fatalf("hidden = %v, want [tt-banner]", host.hidden)
	}
	if !reflect.DeepEqual(got, []AdResult{AdRewarded, AdShown, AdShown}) {
		t.Fatalf("results = %v", got)
	}

	// Missing platform entry returns ErrAdPlacement and reports AdFailed.
	missingPlat := NewAds(AdsOptions{Host: &fakeAdHost{end: true}, Config: cfg, Platform: "qq"})
	var missingResult AdResult
	if err := missingPlat.ShowRewarded("revive", func(s AdShow) { missingResult = s.Result }); !errors.Is(err, ErrAdPlacement) || missingResult != AdFailed {
		t.Fatalf("missing platform = %q, %v; want failed, ErrAdPlacement", missingResult, err)
	}

	// ShowBannerAt rejects invalid frames without calling host or pausing.
	paused := false
	plainHost := &fakeAdHost{}
	checked := NewAds(AdsOptions{Host: plainHost, Config: cfg, Platform: "wechat", Hooks: BreakHooks{Pause: func() { paused = true }}})
	for _, bad := range []AdBannerFrame{{Width: 0}, {Left: -1, Width: 300}, {Top: math.NaN(), Width: 300}} {
		var r AdResult
		if err := checked.ShowBannerAt("menu", bad, func(s AdShow) { r = s.Result }); err == nil || r != AdFailed {
			t.Fatalf("ShowBannerAt(%+v) = %q, %v; want failed and error", bad, r, err)
		}
	}
	if plainHost.calls != 0 || paused {
		t.Fatalf("invalid ShowBannerAt called host (%d) or paused (%v)", plainHost.calls, paused)
	}
}
