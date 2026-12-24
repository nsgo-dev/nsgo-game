package animclip_test

import (
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestColorTrackDrivesSpriteTintAndComponentColor(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name: "aura",
		Fields: []sceneformat.Field{
			{Name: "glow", Kind: sceneformat.FieldColor, Default: "#000000"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	doc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: main
    objects:
      - id: hero
        sprite:
          atlas: sheet
          frame: idle
`))
	if err != nil {
		t.Fatal(err)
	}
	atlas := &sprite.Atlas{Frames: map[string]sprite.Frame{"idle": {Name: "idle", W: 16, H: 16}}}
	built, err := sceneformat.Build(doc, sceneformat.AtlasMap{"sheet": atlas})
	if err != nil {
		t.Fatal(err)
	}

	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - property: tint
    colors:
      - {time: 0, color: "#ffffff"}
      - {time: 0.05, color: "#ff4040"}
      - {time: 0.2, color: "#ffffff"}
  - property: aura.glow
    colors:
      - {time: 0, color: "#000000"}
      - {time: 0.2, color: "#00ff80"}
`))
	if err != nil {
		t.Fatal(err)
	}

	p, err := animclip.NewPlayer(clip, reg, animclip.BindScene(built, "hero"))
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	hero := built.Object("hero")

	p.Seek(50 * time.Millisecond)
	wantFlash, _ := core.ParseColor("#ff4040")
	if hero.Sprite.Tint != wantFlash {
		t.Fatalf("at 50ms Sprite.Tint = %#08x, want %#08x", hero.Sprite.Tint, wantFlash)
	}
	if hero.Doc.Tint != "#ff4040" {
		t.Fatalf("at 50ms Doc.Tint = %q, want #ff4040", hero.Doc.Tint)
	}

	p.Seek(200 * time.Millisecond)
	wantWhite, _ := core.ParseColor("#ffffff")
	if hero.Sprite.Tint != wantWhite {
		t.Fatalf("at 200ms Sprite.Tint = %#08x, want %#08x", hero.Sprite.Tint, wantWhite)
	}
	aura := hero.Doc.Components["aura"].(map[string]any)
	if aura["glow"] != "#00ff80" {
		t.Fatalf("at 200ms aura.glow = %v, want #00ff80", aura["glow"])
	}

	// Check refuses mismatched track key kinds.
	badTint := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{{Property: "tint", Keys: []resource.Key{{Time: 0, Value: 1}}}},
	}
	if err := animclip.Check(badTint, reg); err == nil || !strings.Contains(err.Error(), "color keys") {
		t.Fatalf("Check numeric on tint = %v, want color keys error", err)
	}
	badX := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{{Property: "x", Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}}}},
	}
	if err := animclip.Check(badX, reg); err == nil || !strings.Contains(err.Error(), "numeric keys") {
		t.Fatalf("Check colors on x = %v, want numeric keys error", err)
	}
}

func TestBezierHandlesPlayerMatchesSampleTimes(t *testing.T) {
	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.4
tracks:
  - property: y
    keys:
      - {time: 0, value: 0, interp: bezier, out: [0.1, -12]}
      - {time: 0.4, value: 0, in: [-0.1, -12]}
`))
	if err != nil {
		t.Fatal(err)
	}
	var gotY float64
	p, err := animclip.NewPlayer(clip, nil, func(target string, prop animclip.Property) (func(float64), error) {
		return func(v float64) { gotY = v }, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, ms := range []int{0, 50, 100, 200, 300, 400} {
		at := time.Duration(ms) * time.Millisecond
		p.Seek(at)
		want := float64(clip.Tracks[0].Eval(float32(at.Seconds())))
		if !(math.Abs(gotY-want) <= 1e-4) {
			t.Errorf("at %dms: player y = %.6f, resource.Eval = %.6f", ms, gotY, want)
		}
	}
	// Peak at t = 0.2s is analytically -9.
	p.Seek(200 * time.Millisecond)
	if !(math.Abs(gotY-(-9)) <= 1e-4) {
		t.Fatalf("at 200ms: y = %.6f, want -9", gotY)
	}
}

func TestEventArgsDeliveryAndIsolation(t *testing.T) {
	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.4
loop: true
events:
  - {time: 0.1, name: spawn_dust, args: {dir: left, count: 3, heavy: true}}
  - {time: 0.25, name: land}
`))
	if err != nil {
		t.Fatal(err)
	}
	p, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}

	type evCall struct {
		name string
		args map[string]any
	}
	var bare []string
	var rich []evCall
	p.OnEvent = func(name string) { bare = append(bare, name) }
	p.OnEventArgs = func(name string, args map[string]any) {
		rich = append(rich, evCall{name: name, args: args})
		// Mutating args inside the callback must not corrupt the next loop iteration.
		if args != nil {
			args["dir"] = "mutated"
		}
	}

	// Seek must not fire events.
	p.Seek(150 * time.Millisecond)
	if len(bare) != 0 || len(rich) != 0 {
		t.Fatalf("Seek fired events: bare=%v rich=%v", bare, rich)
	}
	p.Seek(0)
	p.Play()
	p.Update(400 * time.Millisecond)
	p.Update(200 * time.Millisecond)

	if want := []string{"spawn_dust", "land", "spawn_dust"}; !slices.Equal(bare, want) {
		t.Fatalf("OnEvent = %v, want %v", bare, want)
	}
	if len(rich) != 3 {
		t.Fatalf("OnEventArgs count = %d, want 3", len(rich))
	}
	if rich[0].name != "spawn_dust" || rich[0].args["count"] != 3 || rich[0].args["heavy"] != true {
		t.Fatalf("first event args = %+v", rich[0])
	}
	if rich[1].name != "land" || rich[1].args != nil {
		t.Fatalf("second event = %+v, want nil args", rich[1])
	}
	// Third firing (second loop) must still see original "left" before mutation.
	if rich[2].name != "spawn_dust" {
		t.Fatalf("third event = %+v", rich[2])
	}
}

func TestSoundKeysPlayThroughMixerAndNeverOnSeek(t *testing.T) {
	wav, err := sound.EncodeWAV([]float64{0, 0.25, -0.25, 0}, 8000, 1)
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"sounds/sword.sound.yaml": &fstest.MapFile{Data: []byte(`type: sound
version: 1
bus: effects
limit: 4
mode: sequential
variants:
  - {source: sfx/sword.wav}
`)},
		"sfx/sword.wav": &fstest.MapFile{Data: wav},
	}

	clip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.4
sounds:
  - {time: 0.1, sound: sounds/sword.sound.yaml}
  - {time: 0.3, sound: sounds/sword.sound.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}

	var fired []string
	var mixer *sound.Mixer
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mixer = sound.NewMixer(cx, "test.animclip.sound")
		return core.View{}
	}, nsgotest.Environment(core.Environment{Audio: true}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{string(wav): 100 * time.Millisecond}
	})

	p, err := animclip.NewPlayer(clip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	p.WithMixer(mixer).WithSoundFS(fsys)
	p.OnSound = func(path string) { fired = append(fired, path) }

	// Seeking past sound keys must NEVER play them.
	p.Seek(150 * time.Millisecond)
	p.Seek(350 * time.Millisecond)
	p.Seek(0)
	app.Settle()
	if len(fired) != 0 {
		t.Fatalf("Seek triggered sounds: %v", fired)
	}
	if len(app.Sounds) != 0 {
		t.Fatalf("Seek loaded/played %d sounds on mixer, want 0", len(app.Sounds))
	}

	// Playing across sound keys triggers both through the mixer.
	p.Play()
	app.Post(func() { p.Update(150 * time.Millisecond) })
	app.Settle()
	if want := []string{"sounds/sword.sound.yaml"}; !slices.Equal(fired, want) {
		t.Fatalf("after 150ms OnSound = %v, want %v", fired, want)
	}
	if len(app.Sounds) != 1 || len(app.Sounds[0].Plays) != 1 {
		t.Fatalf("after 150ms mixer plays = %d sounds, want 1 sound with 1 play", len(app.Sounds))
	}
	app.Post(func() { p.Update(200 * time.Millisecond) })
	app.Settle()
	if len(fired) != 2 {
		t.Fatalf("after 350ms OnSound count = %d, want 2", len(fired))
	}
	if len(app.Sounds[0].Plays) != 2 {
		t.Fatalf("after 350ms mixer plays = %d, want 2", len(app.Sounds[0].Plays))
	}
}

func TestNestedClipTimingAndCycleRefusal(t *testing.T) {
	mainClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1.0
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 100}
clips:
  - {time: 0.3, target: weapon, clip: anims/weapon_glow.animation.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	glowClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.2
tracks:
  - property: alpha
    keys:
      - {time: 0, value: 0}
      - {time: 0.2, value: 1}
`))
	if err != nil {
		t.Fatal(err)
	}
	clips := animclip.ClipMap{
		"anims/main.animation.yaml":        mainClip,
		"anims/weapon_glow.animation.yaml": glowClip,
	}

	if err := animclip.CheckClips(mainClip, "anims/main.animation.yaml", nil, clips); err != nil {
		t.Fatalf("CheckClips valid hierarchy: %v", err)
	}

	run := func(steps []time.Duration) (heroX, weaponAlpha float64) {
		doc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: main
    objects:
      - id: hero
      - id: weapon
        alpha: 0
`))
		if err != nil {
			t.Fatal(err)
		}
		p, err := animclip.NewPlayer(mainClip, nil, animclip.BindDoc(doc, "hero"))
		if err != nil {
			t.Fatal(err)
		}
		p.WithClips(clips).WithClipPath("anims/main.animation.yaml")
		p.Play()
		for _, dt := range steps {
			p.Update(dt)
		}
		return float64(doc.Layers[0].Objects[0].X), float64(doc.Layers[0].Objects[1].EffectiveAlpha())
	}

	// Before trigger (t = 0.2s): weapon alpha untouched (0).
	_, alphaBefore := run([]time.Duration{200 * time.Millisecond})
	if alphaBefore != 0 {
		t.Fatalf("at 200ms before nested trigger: weapon alpha = %v, want 0", alphaBefore)
	}

	// Single big step crossing trigger at 0.3s to 0.4s: weapon should be at 0.1s / 0.2s = 0.5 alpha!
	xBig, alphaBig := run([]time.Duration{400 * time.Millisecond})
	// Incremental 50ms steps to 0.4s must produce identical timing.
	xInc, alphaInc := run([]time.Duration{
		50 * time.Millisecond, 50 * time.Millisecond, 50 * time.Millisecond, 50 * time.Millisecond,
		50 * time.Millisecond, 50 * time.Millisecond, 50 * time.Millisecond, 50 * time.Millisecond,
	})
	if !(math.Abs(xBig-40) <= 1e-4) || !(math.Abs(xInc-40) <= 1e-4) {
		t.Fatalf("hero x big=%v inc=%v, want 40", xBig, xInc)
	}
	if !(math.Abs(alphaBig-0.5) <= 1e-4) || !(math.Abs(alphaInc-0.5) <= 1e-4) {
		t.Fatalf("weapon alpha big=%v inc=%v, want 0.5", alphaBig, alphaInc)
	}

	// Cycle refusal tests.
	selfCycle := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Clips:  []resource.ClipKey{{Time: 0.1, Clip: "anims/self.animation.yaml"}},
	}
	if err := animclip.CheckClips(selfCycle, "anims/self.animation.yaml", nil, animclip.ClipMap{
		"anims/self.animation.yaml": selfCycle,
	}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("CheckClips self-cycle = %v, want cycle error", err)
	}

	clipA := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Clips:  []resource.ClipKey{{Time: 0.1, Clip: "anims/b.animation.yaml"}},
	}
	clipB := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Clips:  []resource.ClipKey{{Time: 0.1, Clip: "anims/a.animation.yaml"}},
	}
	if err := animclip.CheckClips(clipA, "anims/a.animation.yaml", nil, animclip.ClipMap{
		"anims/a.animation.yaml": clipA,
		"anims/b.animation.yaml": clipB,
	}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("CheckClips mutual cycle = %v, want cycle error", err)
	}

	// Runtime self-cycle guard: even without CheckClips, Update must not stack-overflow or loop forever.
	pSelf, err := animclip.NewPlayer(selfCycle, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	pSelf.WithClips(animclip.ClipMap{"anims/self.animation.yaml": selfCycle}).WithClipPath("anims/self.animation.yaml")
	pSelf.Play()
	pSelf.Update(500 * time.Millisecond)

	// Depth cap refusal (> MaxNestedClipDepth).
	deepClips := animclip.ClipMap{}
	for i := 0; i <= animclip.MaxNestedClipDepth+1; i++ {
		path := "anims/d" + string(rune('a'+i)) + ".animation.yaml"
		var nested []resource.ClipKey
		if i <= animclip.MaxNestedClipDepth {
			nextPath := "anims/d" + string(rune('a'+i+1)) + ".animation.yaml"
			nested = []resource.ClipKey{{Time: 0, Clip: nextPath}}
		}
		deepClips[path] = &resource.Animation{
			Header: resource.NewHeader(resource.KindAnimation),
			Length: 1,
			Clips:  nested,
		}
	}
	if err := animclip.CheckClips(deepClips["anims/da.animation.yaml"], "anims/da.animation.yaml", nil, deepClips); err == nil || !strings.Contains(err.Error(), "depth") {
		t.Fatalf("CheckClips excessive depth = %v, want depth error", err)
	}
}

func TestSpeedReversePlaybackEventOrderAndQueue(t *testing.T) {
	clip1, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1.0
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 100}
events:
  - {time: 0.2, name: e1}
  - {time: 0.5, name: e2a}
  - {time: 0.5, name: e2b}
  - {time: 0.8, name: e3}
`))
	if err != nil {
		t.Fatal(err)
	}

	var xVal float64
	p, err := animclip.NewPlayer(clip1, nil, func(target string, prop animclip.Property) (func(float64), error) {
		return func(v float64) { xVal = v }, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var events []string
	p.OnEvent = func(name string) { events = append(events, name) }

	// NaN and Inf speeds are ignored; speed 0 freezes playback.
	p.SetSpeed(math.NaN())
	p.SetSpeed(math.Inf(1))
	if p.Speed() != 1 {
		t.Fatalf("Speed after NaN/Inf = %v, want 1", p.Speed())
	}
	p.SetSpeed(0)
	p.Play()
	p.Update(500 * time.Millisecond)
	if p.Time() != 0 || len(events) != 0 {
		t.Fatalf("speed=0 advanced: time=%v events=%v", p.Time(), events)
	}

	// Negative speed plays backwards and fires events in reverse order.
	p.SetSpeed(-2)
	p.Restart() // starts at Length (1.0s) when speed < 0
	if p.Time() != time.Second || !(math.Abs(xVal-100) <= 1e-4) {
		t.Fatalf("Restart in reverse: time=%v x=%v, want 1s and 100", p.Time(), xVal)
	}
	// At speed -2, 250ms real dt advances 500ms backwards: 1.0s -> 0.5s.
	p.Update(250 * time.Millisecond)
	if p.Time() != 500*time.Millisecond || !(math.Abs(xVal-50) <= 1e-4) {
		t.Fatalf("after 250ms at -2x: time=%v x=%v, want 500ms and 50", p.Time(), xVal)
	}
	if want := []string{"e3", "e2b", "e2a"}; !slices.Equal(events, want) {
		t.Fatalf("reverse first half events = %v, want %v", events, want)
	}
	// Next 250ms real dt advances 500ms backwards: 0.5s -> 0s.
	p.Update(250 * time.Millisecond)
	if !p.Done() || p.Time() != 0 || !(math.Abs(xVal) <= 1e-4) {
		t.Fatalf("after 500ms at -2x: done=%v time=%v x=%v", p.Done(), p.Time(), xVal)
	}
	if want := []string{"e3", "e2b", "e2a", "e1"}; !slices.Equal(events, want) {
		t.Fatalf("reverse all events = %v, want %v", events, want)
	}

	// Queue plays clips in FIFO order across step boundaries.
	clip2, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.5
tracks:
  - property: x
    keys:
      - {time: 0, value: 200}
      - {time: 0.5, value: 300}
events:
  - {time: 0.25, name: q2_mid}
`))
	if err != nil {
		t.Fatal(err)
	}
	clip3, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 0.5
tracks:
  - property: x
    keys:
      - {time: 0, value: 400}
      - {time: 0.5, value: 500}
events:
  - {time: 0.5, name: q3_end}
`))
	if err != nil {
		t.Fatal(err)
	}

	// Invalid clip refused immediately by Queue.
	if err := p.Queue(nil); err == nil {
		t.Fatal("Queue(nil) = nil, want error")
	}

	events = nil
	p.SetSpeed(1)
	p.Restart()
	if err := p.Queue(clip2); err != nil {
		t.Fatalf("Queue(clip2): %v", err)
	}
	if err := p.Queue(clip3); err != nil {
		t.Fatalf("Queue(clip3): %v", err)
	}
	if p.QueueLen() != 2 {
		t.Fatalf("QueueLen = %d, want 2", p.QueueLen())
	}

	// Advance 1.25s: finishes clip1 (1.0s) and lands at 0.25s of clip2 (x = 250).
	p.Update(1250 * time.Millisecond)
	if p.Done() || p.Clip() != clip2 || p.Time() != 250*time.Millisecond || !(math.Abs(xVal-250) <= 1e-4) {
		t.Fatalf("after 1.25s: done=%v clip=%v time=%v x=%v", p.Done(), p.Clip() == clip2, p.Time(), xVal)
	}
	// Advance another 1.0s: finishes clip2 (0.25s left) and clip3 (0.5s).
	p.Update(1000 * time.Millisecond)
	if !p.Done() || p.Clip() != clip3 || !(math.Abs(xVal-500) <= 1e-4) {
		t.Fatalf("after 2.25s: done=%v clip=%v x=%v", p.Done(), p.Clip() == clip3, xVal)
	}
	if want := []string{"e1", "e2a", "e2b", "e3", "q2_mid", "q3_end"}; !slices.Equal(events, want) {
		t.Fatalf("queued events = %v, want %v", events, want)
	}
}

func TestReverseLoopBoundaryEventsReentrantCallbacksAndDAGDepth(t *testing.T) {
	// 1. Reverse looping playback crosses t == 0 and t == Length boundary events cleanly without doubling or skipping.
	loopClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1.0
loop: true
events:
  - {time: 0, name: start}
  - {time: 0.5, name: mid}
  - {time: 1.0, name: end}
`))
	if err != nil {
		t.Fatal(err)
	}
	pLoop, err := animclip.NewPlayer(loopClip, nil, animclip.NoopBinder)
	if err != nil {
		t.Fatal(err)
	}
	var loopEvents []string
	pLoop.OnEvent = func(name string) { loopEvents = append(loopEvents, name) }
	pLoop.SetSpeed(-1)
	pLoop.Restart()
	// Two full passes across 500ms steps.
	for range 4 {
		pLoop.Update(500 * time.Millisecond)
	}
	if want := []string{"end", "mid", "start", "end", "mid", "start"}; !slices.Equal(loopEvents, want) {
		t.Fatalf("reverse loop boundary events = %v, want %v", loopEvents, want)
	}

	// 2. Reverse loop wrap from t == 0 aligns nested clip overshoot accurately.
	subClip, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1.0
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 100}
`))
	if err != nil {
		t.Fatal(err)
	}
	wrapParent, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1.0
loop: true
clips:
  - {time: 0.8, target: child, clip: anims/sub.animation.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	var childX float64
	pWrap, err := animclip.NewPlayer(wrapParent, nil, func(target string, prop animclip.Property) (func(float64), error) {
		return func(v float64) {
			if target == "child" {
				childX = v
			}
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	pWrap.WithClips(animclip.ClipMap{"anims/sub.animation.yaml": subClip})
	pWrap.SetSpeed(-1)
	pWrap.Play() // starts at t == 0 on a looping clip, wraps to 1.0s then steps to 0.5s
	pWrap.Update(500 * time.Millisecond)
	// Triggered at 0.8s while stepping 1.0s -> 0.5s: overshoot is 0.3s -> childX = 30.
	if !(math.Abs(childX-30) <= 1e-4) {
		t.Fatalf("reverse loop wrap nested clip childX = %v, want 30", childX)
	}

	// 3. Re-entrant Seek / SetSpeed(0) inside OnEventArgs stops stale sub-players from overwriting sought pose.
	reentrantParent, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1.0
tracks:
  - property: x
    keys:
      - {time: 0, value: 10}
      - {time: 1, value: 110}
events:
  - {time: 0.2, name: halt, args: {stop: true}}
  - {time: 0.8, name: unreachable}
clips:
  - {time: 0.0, target: child, clip: anims/sub.animation.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	var parentX, subX float64
	pRe, err := animclip.NewPlayer(reentrantParent, nil, func(target string, prop animclip.Property) (func(float64), error) {
		return func(v float64) {
			if target == "child" {
				subX = v
			} else {
				parentX = v
			}
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	pRe.WithClips(animclip.ClipMap{"anims/sub.animation.yaml": subClip})
	var seenUnreachable bool
	pRe.OnEventArgs = func(name string, args map[string]any) {
		if name == "halt" && args["stop"] == true {
			subX = -1
			pRe.Seek(0)
			pRe.Pause()
		}
		if name == "unreachable" {
			seenUnreachable = true
		}
	}
	pRe.Play()
	pRe.Update(100 * time.Millisecond) // spawns child sub-player at t=0
	pRe.Update(500 * time.Millisecond) // crosses "halt" at 0.2s, calls Seek(0) + Pause()
	if subX != -1 || !(math.Abs(parentX-10) <= 1e-4) || seenUnreachable {
		t.Fatalf("re-entrant Seek/Pause leaked sub-player or event: subX=%v parentX=%v unreachable=%v", subX, parentX, seenUnreachable)
	}

	// 4. Non-looping reverse clip at t == 0 advances queued clip with full remaining step.
	qNext, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1.0
tracks:
  - property: x
    keys:
      - {time: 0, value: 0}
      - {time: 1, value: 100}
`))
	if err != nil {
		t.Fatal(err)
	}
	qFirst, err := resource.ParseAs[*resource.Animation]([]byte(`type: animation
version: 1
length: 1.0
`))
	if err != nil {
		t.Fatal(err)
	}
	var qX float64
	pQ, err := animclip.NewPlayer(qFirst, nil, func(target string, prop animclip.Property) (func(float64), error) {
		return func(v float64) { qX = v }, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := pQ.Queue(qNext); err != nil {
		t.Fatal(err)
	}
	pQ.SetSpeed(-1)
	pQ.Play() // at t == 0, non-looping reverse finishes qFirst immediately and hands full 250ms to qNext (1.0s -> 0.75s)
	pQ.Update(250 * time.Millisecond)
	if pQ.Clip() != qNext || pQ.Time() != 750*time.Millisecond || !(math.Abs(qX-75) <= 1e-4) {
		t.Fatalf("reverse queue handoff from t=0: clip=%v time=%v x=%v, want qNext 750ms 75", pQ.Clip() == qNext, pQ.Time(), qX)
	}

	// 5. DAG depth check: shared clip visited shallowly first must still be refused when later reached beyond MaxNestedClipDepth.
	dagClips := animclip.ClipMap{}
	// Shared tail of height 4: tail0 -> tail1 -> tail2 -> tail3 -> tail4.
	for i := range 5 {
		path := "anims/tail" + string(rune('0'+i)) + ".animation.yaml"
		var nested []resource.ClipKey
		if i < 4 {
			nested = []resource.ClipKey{{Time: 0, Clip: "anims/tail" + string(rune('0'+i+1)) + ".animation.yaml"}}
		}
		dagClips[path] = &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Clips: nested}
	}
	// Deep branch of length MaxNestedClipDepth - 2 pointing to tail0 -> total depth MaxNestedClipDepth + 3 > MaxNestedClipDepth.
	branchLen := animclip.MaxNestedClipDepth - 2
	for i := range branchLen {
		path := "anims/b" + string(rune('a'+i)) + ".animation.yaml"
		next := "anims/tail0.animation.yaml"
		if i+1 < branchLen {
			next = "anims/b" + string(rune('a'+i+1)) + ".animation.yaml"
		}
		dagClips[path] = &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Clips: []resource.ClipKey{{Time: 0, Clip: next}}}
	}
	dagRoot := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Clips: []resource.ClipKey{
			{Time: 0, Clip: "anims/tail0.animation.yaml"}, // shallow visit first
			{Time: 0.1, Clip: "anims/ba.animation.yaml"},  // deep branch reaches tail0 past max depth
		},
	}
	if err := animclip.CheckClips(dagRoot, "anims/root.animation.yaml", nil, dagClips); err == nil || !strings.Contains(err.Error(), "depth") {
		t.Fatalf("CheckClips DAG exceeding depth = %v, want depth error", err)
	}
}
