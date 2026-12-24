package animclip_test

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

func TestPlayerNamedEasesMatchTweenAndReferenceValues(t *testing.T) {
	cases := []struct {
		interp resource.Interp
		ease   tween.Ease
	}{
		{resource.InterpSineIn, tween.SineIn},
		{resource.InterpSineOut, tween.SineOut},
		{resource.InterpSineInOut, tween.SineInOut},
		{resource.InterpQuadIn, tween.QuadIn},
		{resource.InterpQuadOut, tween.QuadOut},
		{resource.InterpQuadInOut, tween.QuadInOut},
		{resource.InterpCubicIn, tween.CubicIn},
		{resource.InterpCubicOut, tween.CubicOut},
		{resource.InterpCubicInOut, tween.CubicInOut},
		{resource.InterpQuartIn, tween.QuartIn},
		{resource.InterpQuartOut, tween.QuartOut},
		{resource.InterpQuartInOut, tween.QuartInOut},
		{resource.InterpQuintIn, tween.QuintIn},
		{resource.InterpQuintOut, tween.QuintOut},
		{resource.InterpQuintInOut, tween.QuintInOut},
		{resource.InterpExpoIn, tween.ExpoIn},
		{resource.InterpExpoOut, tween.ExpoOut},
		{resource.InterpExpoInOut, tween.ExpoInOut},
		{resource.InterpCircIn, tween.CircIn},
		{resource.InterpCircOut, tween.CircOut},
		{resource.InterpCircInOut, tween.CircInOut},
		{resource.InterpBackIn, tween.BackIn},
		{resource.InterpBackOut, tween.BackOut},
		{resource.InterpBackInOut, tween.BackInOut},
		{resource.InterpBounceIn, tween.BounceIn},
		{resource.InterpBounceOut, tween.BounceOut},
		{resource.InterpBounceInOut, tween.BounceInOut},
		{resource.InterpElasticIn, tween.ElasticIn},
		{resource.InterpElasticOut, tween.ElasticOut},
		{resource.InterpElasticInOut, tween.ElasticInOut},
	}

	for _, tc := range cases {
		clip := &resource.Animation{
			Header: resource.NewHeader(resource.KindAnimation),
			Length: 1,
			Tracks: []resource.Track{
				{
					Property: "x",
					Keys: []resource.Key{
						{Time: 0, Value: 0, Interp: tc.interp},
						{Time: 1, Value: 100},
					},
				},
			},
		}
		var got float64
		p, err := animclip.NewPlayer(clip, nil, func(_ string, _ animclip.Property) (func(float64), error) {
			return func(v float64) { got = v }, nil
		})
		if err != nil {
			t.Fatalf("NewPlayer(%s): %v", tc.interp, err)
		}
		for _, frac := range []float32{0, 0.25, 0.5, 0.75, 1} {
			p.Seek(time.Duration(float64(frac) * float64(time.Second)))
			want := float64(tc.ease(frac)) * 100
			if !(math.Abs(got-want) <= 1e-4) {
				t.Errorf("%s at t=%v: player=%v, tween=%v", tc.interp, frac, got, want)
			}
		}
	}
}

func TestScreenClipMovesFadesScalesRotatesTogglesAndFiresEvents(t *testing.T) {
	screenYAML := []byte(`version: 1
name: reward
designWidth: 640
designHeight: 360
animations:
  reward_in: anims/reward_in.animation.yaml
nodes:
  - id: banner
    type: color_rect
    anchor: top_center
    offset:
      y: 20
    width: 240
    height: 48
    background: "#224488"
  - id: title
    type: label
    anchor: center
    width: 200
    height: 36
    textKey: reward.title
    pivot:
      x: 0.5
      y: 0.5
  - id: claim
    type: button
    anchor: bottom_center
    offset:
      y: 24
    width: 140
    height: 40
    textKey: reward.claim
`)
	clipYAML := []byte(`type: animation
version: 1
name: reward_in
length: 0.5
tracks:
  - target: banner
    property: y
    keys:
      - time: 0
        value: -80
        interp: expo_out
      - time: 0.5
        value: 0
  - target: title
    property: scaleX
    keys:
      - time: 0
        value: 0
        interp: back_out
      - time: 0.5
        value: 1
  - target: title
    property: scaleY
    keys:
      - time: 0
        value: 0
        interp: back_out
      - time: 0.5
        value: 1
  - target: title
    property: alpha
    keys:
      - time: 0
        value: 0
        interp: quad_out
      - time: 0.5
        value: 1
  - target: title
    property: rotation
    keys:
      - time: 0
        value: -0.25
        interp: back_out
      - time: 0.5
        value: 0
  - target: claim
    property: x
    keys:
      - time: 0
        value: -100
        interp: cubic_out
      - time: 0.5
        value: 0
  - target: claim
    property: visible
    keys:
      - time: 0
        value: 0
        interp: step
      - time: 0.25
        value: 1
events:
  - time: 0
    name: fanfare
  - time: 0.25
    name: button_ready
`)

	doc, err := gameui.ParseScreen(screenYAML)
	if err != nil {
		t.Fatalf("ParseScreen: %v", err)
	}
	clip, err := resource.ParseAs[*resource.Animation](clipYAML)
	if err != nil {
		t.Fatalf("ParseAs clip: %v", err)
	}

	var events []string
	screen, err := gameui.BuildScreen(doc, gameui.ScreenBuildOptions{
		Animations: animclip.ScreenAnimations(animclip.ClipMap{
			"anims/reward_in.animation.yaml": clip,
		}),
		OnEvent: func(name string) {
			events = append(events, name)
		},
	})
	if err != nil {
		t.Fatalf("BuildScreen: %v", err)
	}
	bounds := core.Bounds{Size: core.Size{Width: 640, Height: 360}}
	screen.Layout(bounds)

	if !screen.Play("reward_in") {
		t.Fatal("Play(reward_in) = false, want true")
	}
	if screen.Play("missing") {
		t.Fatal("Play(missing) = true, want false")
	}

	// At t = 0: banner shifted up -80, title faded & scaled to 0, claim hidden.
	bannerTr := gameui.WidgetTransform(screen.Widget("banner"))
	titleTr := gameui.WidgetTransform(screen.Widget("title"))
	claimBtn := screen.Widget("claim").(*gameui.Button)
	if bannerTr.Y != -80 {
		t.Fatalf("t=0 banner.Y = %v, want -80", bannerTr.Y)
	}
	if titleTr.EffectiveAlpha() != 0 || titleTr.EffectiveScaleX() != 0 {
		t.Fatalf("t=0 title alpha=%v scaleX=%v, want 0, 0", titleTr.EffectiveAlpha(), titleTr.EffectiveScaleX())
	}
	if !claimBtn.Hidden {
		t.Fatal("t=0 claim button should be hidden")
	}

	// Advance to midpoint (250ms): back_out overshoots 1.0, expo_out is near 0, claim becomes visible, both events fire.
	screen.Update(250 * time.Millisecond)
	if !slices.Equal(events, []string{"fanfare", "button_ready"}) {
		t.Fatalf("events at 250ms = %v, want [fanfare button_ready]", events)
	}
	if !(titleTr.EffectiveScaleX() > 1.0) {
		t.Fatalf("t=250ms title scaleX = %v, want overshoot > 1.0 from back_out", titleTr.EffectiveScaleX())
	}
	if !(math.Abs(float64(titleTr.EffectiveAlpha()-0.75)) <= 1e-4) {
		t.Fatalf("t=250ms title alpha = %v, want 0.75 from quad_out", titleTr.EffectiveAlpha())
	}
	if !(math.Abs(float64(bannerTr.Y-(-80.0/32.0))) <= 1e-3) {
		t.Fatalf("t=250ms banner.Y = %v, want %v from expo_out", bannerTr.Y, -80.0/32.0)
	}
	if claimBtn.Hidden {
		t.Fatal("t=250ms claim button should be visible")
	}
	// Layout after visibility change so claimBtn gets bounds; hit test should match its shifted X!
	screen.Layout(bounds)
	cb := claimBtn.Bounds()
	midPt := core.Point{
		X: cb.Origin.X + cb.Size.Width/2 + core.Points(claimBtn.Transform.X),
		Y: cb.Origin.Y + cb.Size.Height/2,
	}
	if hit := screen.Root.HitTest(midPt); hit != claimBtn {
		t.Fatalf("HitTest at animated claim center %+v = %T, want *gameui.Button", midPt, hit)
	}

	// Advance to end (500ms): everything settles at its final resting values.
	screen.Update(250 * time.Millisecond)
	if bannerTr.Y != 0 || titleTr.EffectiveAlpha() != 1 || titleTr.EffectiveScaleX() != 1 || titleTr.Rotation != 0 || claimBtn.Transform.X != 0 {
		t.Fatalf("end state = bannerY=%v alpha=%v scaleX=%v rot=%v claimX=%v",
			bannerTr.Y, titleTr.EffectiveAlpha(), titleTr.EffectiveScaleX(), titleTr.Rotation, claimBtn.Transform.X)
	}
	if !screen.Animation("reward_in").Done() {
		t.Fatal("reward_in should be Done at 500ms")
	}
}

func TestNewPlayerPropsAndBindScreenValidation(t *testing.T) {
	doc, err := gameui.ParseScreen([]byte(`version: 1
designWidth: 640
designHeight: 360
nodes:
  - id: title
    type: label
    textKey: ui.title
`))
	if err != nil {
		t.Fatal(err)
	}
	screen, err := gameui.BuildScreen(doc, gameui.ScreenBuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	props := animclip.ScreenProperties()

	// Unknown property rejected by NewPlayerProps.
	badProp := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{{Target: "title", Property: "flipX", Keys: []resource.Key{{Time: 0, Value: 1}}}},
	}
	if _, err := animclip.NewPlayerProps(badProp, props, animclip.BindScreen(screen)); err == nil || !strings.Contains(err.Error(), "flipX") {
		t.Fatalf("expected unknown property error, got %v", err)
	}

	// Unknown target rejected by BindScreen.
	badTarget := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{{Target: "nope", Property: "alpha", Keys: []resource.Key{{Time: 0, Value: 1}}}},
	}
	if _, err := animclip.NewPlayerProps(badTarget, props, animclip.BindScreen(screen)); err == nil || !strings.Contains(err.Error(), `no node "nope"`) {
		t.Fatalf("expected unknown target error, got %v", err)
	}

	// Empty target rejected by BindScreen.
	emptyTarget := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{{Property: "alpha", Keys: []resource.Key{{Time: 0, Value: 1}}}},
	}
	if _, err := animclip.NewPlayerProps(emptyTarget, props, animclip.BindScreen(screen)); err == nil || !strings.Contains(err.Error(), "target node id") {
		t.Fatalf("expected empty target error, got %v", err)
	}

	// Alpha out of [0, 1] rejected by CheckProps.
	badAlpha := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{{Target: "title", Property: "alpha", Keys: []resource.Key{{Time: 0, Value: 2}}}},
	}
	if err := animclip.CheckProps(badAlpha, props); err == nil || !strings.Contains(err.Error(), "maximum") {
		t.Fatalf("expected alpha range error, got %v", err)
	}
}
