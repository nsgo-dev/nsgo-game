package cutscene_test

import (
	"errors"
	"fmt"
	"image"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// constTrack keys property at value for the whole of a 2s clip.
func constTrack(property string, value float32) resource.Track {
	return resource.Track{Property: property, Keys: []resource.Key{{Time: 0, Value: value}, {Time: 2, Value: value}}}
}

func additiveLoader(anims map[string]*resource.Animation) func(string) (*resource.Animation, error) {
	return func(path string) (*resource.Animation, error) {
		if a := anims[path]; a != nil {
			return a, nil
		}
		return nil, fmt.Errorf("no animation %q", path)
	}
}

// slideAnim and bobAnim are the issue's repro animations: a 2s slide of x from 0 to 4 and a looping 1s bob of y that peaks at 0.25.
func slideAnim() *resource.Animation {
	return newLinearAnim(2, linearTrack("", "x", 2, 0, 4))
}

func bobAnim() *resource.Animation {
	a := newLinearAnim(1, resource.Track{Property: "y", Keys: []resource.Key{
		{Time: 0, Value: 0},
		{Time: 0.5, Value: 0.25, Interp: resource.InterpSmooth},
		{Time: 1, Value: 0},
	}})
	a.Loop = true
	return a
}

func reproAnims() map[string]*resource.Animation {
	return map[string]*resource.Animation{
		"anims/slide.animation.yaml": slideAnim(),
		"anims/bob.animation.yaml":   bobAnim(),
	}
}

func reproSceneDoc() *sceneformat.SceneDoc {
	floor := float32(8)
	return &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Name: "Blend", Layers: []sceneformat.LayerDoc{{Name: "level", Objects: []sceneformat.ObjectDoc{
		{ID: "floor", ScaleX: &floor, ScaleZ: &floor, Mesh: "plane"},
		{ID: "crate", Y: 0.5, Mesh: "box"},
	}}}}
}

func reproCutscene(t *testing.T, bobExtra string) cutscene.Cutscene {
	t.Helper()
	c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 2s
tracks:
  - id: slide
    kind: animation
    target: crate
    clips:
      - start: 0s
        duration: 2s
        animation: anims/slide.animation.yaml
        hold: true
  - id: bob
    kind: animation
    target: crate
    clips:
      - start: 0s
        duration: 2s
        animation: anims/bob.animation.yaml
        blend: add
` + bobExtra))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return c
}

func findObject(doc *sceneformat.SceneDoc, id string) *sceneformat.ObjectDoc {
	for li := range doc.Layers {
		for oi := range doc.Layers[li].Objects {
			if doc.Layers[li].Objects[oi].ID == id {
				return &doc.Layers[li].Objects[oi]
			}
		}
	}
	return nil
}

func TestAdditiveAnimationRepro(t *testing.T) {
	doc := reproSceneDoc()
	tl, err := cutscene.NewTimelinePlayer(reproCutscene(t, ""), cutscene.TimelineTarget{Doc: doc, LoadAnimation: additiveLoader(reproAnims())})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(500 * time.Millisecond)
	crate := findObject(doc, "crate")
	if crate.X != 1 || crate.Y != 0.75 {
		t.Fatalf("crate at 500ms = (%v, %v), want (1, 0.75)", crate.X, crate.Y)
	}
}

func TestAdditiveAnimationEaseInWeight(t *testing.T) {
	doc := reproSceneDoc()
	tl, err := cutscene.NewTimelinePlayer(reproCutscene(t, "        easeIn: 500ms\n"), cutscene.TimelineTarget{Doc: doc, LoadAnimation: additiveLoader(reproAnims())})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(250 * time.Millisecond)
	var sample float32
	bobAnim().Sample(0.25, func(_, property string, v float32) {
		if property == "y" {
			sample = v
		}
	})
	weight := cutscene.Easing("").At(0.5)
	want := float32(0.5) + float32(float64(sample)*weight)
	if got := findObject(doc, "crate").Y; got != want {
		t.Fatalf("crate y at 250ms = %v, want 0.5 + %v * %v = %v", got, weight, sample, want)
	}
}

// Each channel class composes by its own rule at a half-way ease weight.
func TestAdditiveAnimationChannelRules(t *testing.T) {
	scaleX, scaleY, alpha, low := float32(2), float32(3), float32(0.8), float32(0.2)
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
		{ID: "box", X: 10, ScaleX: &scaleX, ScaleY: &scaleY, Alpha: &alpha, Components: map[string]any{
			"glow": map[string]any{"intensity": float64(0.25), "level": 3},
		}},
		{ID: "dim", Alpha: &low},
	}}}}
	add := newLinearAnim(2,
		constTrack("x", 4),
		constTrack("scaleX", 1.5),
		constTrack("scaleY", 1),
		constTrack("alpha", 0.6),
		constTrack("glow.intensity", 0.5),
		constTrack("glow.level", 3),
	)
	fade := newLinearAnim(2, constTrack("alpha", -1))
	c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: box
    clips:
      - {start: 0s, duration: 2s, animation: add.yaml, blend: add, easeIn: 1s}
  - kind: animation
    target: dim
    clips:
      - {start: 0s, duration: 2s, animation: fade.yaml, blend: add, easeIn: 1s}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc, LoadAnimation: additiveLoader(map[string]*resource.Animation{"add.yaml": add, "fade.yaml": fade})})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(500 * time.Millisecond)
	box := findObject(doc, "box")
	if box.X != 12 {
		t.Errorf("x = %v, want 10 + 0.5*4 = 12", box.X)
	}
	if got := box.EffectiveScaleX(); !(math.Abs(float64(got-2.5)) <= 1e-6) {
		t.Errorf("scaleX = %v, want 2 * 1.25 = 2.5", got)
	}
	if got := box.EffectiveScaleY(); got != 3 {
		t.Errorf("scaleY = %v, want 3 unchanged by a key of 1", got)
	}
	if got := box.EffectiveAlpha(); got != 1 {
		t.Errorf("alpha = %v, want 0.8 + 0.3 clamped to 1", got)
	}
	if got := findObject(doc, "dim").EffectiveAlpha(); got != 0 {
		t.Errorf("dim alpha = %v, want 0.2 - 0.5 clamped to 0", got)
	}
	glow := box.Components["glow"].(map[string]any)
	if got := glow["intensity"].(float64); !(math.Abs(got-0.5) <= 1e-6) {
		t.Errorf("glow.intensity = %v, want 0.25 + 0.5*0.5 = 0.5", got)
	}
	if got := glow["level"].(int); got != 5 {
		t.Errorf("glow.level = %v, want round(3 + 0.5*3) = 5", got)
	}
}

// Two additive tracks on one object add up in file order, and a replace clip on a later track overrides both.
func TestAdditiveAnimationTracksSumAndReplaceOverrides(t *testing.T) {
	doc := makeSceneForTracks()
	c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: knight
    clips:
      - {start: 0s, duration: 2s, animation: up1.yaml, blend: add}
  - kind: animation
    target: knight
    clips:
      - {start: 0s, duration: 2s, animation: up2.yaml, blend: add}
  - kind: animation
    target: knight
    clips:
      - {start: 1s, duration: 1s, animation: set.yaml}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	anims := map[string]*resource.Animation{
		"up1.yaml": newLinearAnim(2, constTrack("y", 1)),
		"up2.yaml": newLinearAnim(2, constTrack("y", 2)),
		"set.yaml": newLinearAnim(2, constTrack("y", 7)),
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc, LoadAnimation: additiveLoader(anims)})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	knight := findObject(doc, "knight")
	tl.Seek(500 * time.Millisecond)
	if knight.Y != 23 {
		t.Fatalf("y at 500ms = %v, want 20 + 1 + 2 = 23", knight.Y)
	}
	tl.Seek(1500 * time.Millisecond)
	if knight.Y != 7 {
		t.Fatalf("y at 1.5s = %v, want the replace clip's 7", knight.Y)
	}
}

// hold keeps an additive clip's final delta after it ends; without hold the object returns to the value below.
func TestAdditiveAnimationHold(t *testing.T) {
	doc := makeSceneForTracks()
	c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: knight
    clips:
      - {start: 0s, duration: 1s, animation: up.yaml, blend: add, hold: true}
  - kind: animation
    target: gate
    clips:
      - {start: 0s, duration: 1s, animation: up.yaml, blend: add}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	up := newLinearAnim(1, linearTrack("", "y", 1, 0, 4))
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc, LoadAnimation: additiveLoader(map[string]*resource.Animation{"up.yaml": up})})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	for range 2 {
		tl.Seek(1500 * time.Millisecond)
		if got := findObject(doc, "knight").Y; got != 24 {
			t.Fatalf("held knight y = %v, want 20 + 4 = 24", got)
		}
		if got := findObject(doc, "gate").Y; got != 50 {
			t.Fatalf("gate y after its clip = %v, want 50", got)
		}
	}
}

// Stepped Update and Seek give identical object state at every frame of the repro.
func TestAdditiveAnimationUpdateMatchesSeek(t *testing.T) {
	stepDoc, seekDoc := reproSceneDoc(), reproSceneDoc()
	stepped, err := cutscene.NewTimelinePlayer(reproCutscene(t, ""), cutscene.TimelineTarget{Doc: stepDoc, LoadAnimation: additiveLoader(reproAnims())})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	seeker, err := cutscene.NewTimelinePlayer(reproCutscene(t, ""), cutscene.TimelineTarget{Doc: seekDoc, LoadAnimation: additiveLoader(reproAnims())})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	const frame = 20 * time.Millisecond
	stepped.Play()
	for at := frame; at <= 2*time.Second; at += frame {
		stepped.Update(frame)
		seeker.Seek(at)
		got, want := findObject(stepDoc, "crate"), findObject(seekDoc, "crate")
		if got.X != want.X || got.Y != want.Y {
			t.Fatalf("at %v Update gives (%v, %v), Seek gives (%v, %v)", at, got.X, got.Y, want.X, want.Y)
		}
	}
}

// An additive clip over an actor move3d adds to the actor's position.
func TestAdditiveAnimationOverActorMove3D(t *testing.T) {
	built, err := scenemodel.Build(aimSceneDoc(), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: ship
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [0, 1, 0], toPos: [4, 1, 0]}
  - kind: animation
    target: ship
    clips:
      - {start: 0s, duration: 2s, animation: lift.yaml, blend: add}
`))
	if err != nil {
		t.Fatal(err)
	}
	lift := newLinearAnim(2, constTrack("y", 0.5))
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}, LoadAnimation: additiveLoader(map[string]*resource.Animation{"lift.yaml": lift})})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(time.Second)
	assertVec3Near(t, "ship pos at 1s", built.Objects["ship"].Local.Pos, math3d.Vec3{X: 2, Y: 1.5, Z: 0}, 1e-5)
}

// Summed rotation, position and scale reach the scene3d.Node as the transform of the same object placed statically.
func TestAdditiveAnimationDrivesNode3D(t *testing.T) {
	base := float32(2)
	built, err := scenemodel.Build(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
		{ID: "crate", X: 1, Y: 0.5, PosZ: -1, RotY: 0.3, ScaleX: &base, Mesh: "box"},
	}}}}, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: crate
    clips:
      - {start: 0s, duration: 2s, animation: a.yaml, blend: add}
  - kind: animation
    target: crate
    clips:
      - {start: 0s, duration: 2s, animation: b.yaml, blend: add}
`))
	if err != nil {
		t.Fatal(err)
	}
	anims := map[string]*resource.Animation{
		"a.yaml": newLinearAnim(2, constTrack("rotX", 0.1), constTrack("rotY", 0.2), constTrack("posZ", 1), constTrack("scaleX", 1.5)),
		"b.yaml": newLinearAnim(2, constTrack("rotX", 0.1), constTrack("rotZ", 0.4), constTrack("x", 1), constTrack("scaleZ", 2)),
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}, LoadAnimation: additiveLoader(anims)})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(time.Second)
	sx, sz := float32(3), float32(2)
	want := sceneformat.ObjectLocalTransform3D(&sceneformat.ObjectDoc{X: 2, Y: 0.5, PosZ: 0, RotX: 0.2, RotY: 0.5, RotZ: 0.4, ScaleX: &sx, ScaleZ: &sz})
	if got := built.Objects["crate"].Local; !got.ApproxEqual(want, 1e-5) {
		t.Fatalf("crate node = %+v, want %+v", got, want)
	}
}

// A render of the repro at 500ms matches a render of the same scene with the crate placed statically at x 1, y 0.75.
func TestAdditiveAnimationRenderMatchesStaticPlacement(t *testing.T) {
	built, err := scenemodel.Build(reproSceneDoc(), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(reproCutscene(t, ""), cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}, LoadAnimation: additiveLoader(reproAnims())})
	if err != nil {
		t.Fatal(err)
	}
	unposed := renderAdditiveScene(t, built)
	tl.Seek(500 * time.Millisecond)
	animated := renderAdditiveScene(t, built)

	static := reproSceneDoc()
	crate := findObject(static, "crate")
	crate.X, crate.Y = 1, 0.75
	staticBuilt, err := scenemodel.Build(static, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := renderAdditiveScene(t, staticBuilt)
	if _, n := gametest.DiffImageTolerant(animated, want, 1); n != 0 {
		t.Fatalf("animated render differs from static placement in %d pixels", n)
	}
	if _, n := gametest.DiffImageTolerant(unposed, want, 1); n == 0 {
		t.Fatal("the unposed render matches the static placement, so the comparison cannot see the crate move")
	}
}

func renderAdditiveScene(t *testing.T, built *scenemodel.Built) *image.RGBA {
	t.Helper()
	const width, height = 96, 64
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 3, Y: 3, Z: 5}, math3d.DegToRad(45), float32(width)/float32(height), 0.1, 50)
	cam.LookAt(math3d.Vec3{X: 1, Y: 0.5}, math3d.Vec3{Y: 1})
	lights := render3d.LightRig{
		Ambient:     render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.4},
		Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{X: -0.5, Y: -0.9, Z: -0.6}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 2}},
	}
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "cutscene.additive",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x1e293b)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img
}

// An additive clip whose animation keys a discrete or boolean channel is refused with a field error on the clip's blend.
func TestAdditiveAnimationRejectsDiscreteChannels(t *testing.T) {
	for name, tr := range map[string]resource.Track{
		"flipX":           constTrack("flipX", 1),
		"bool component":  constTrack("light.on", 1),
		"sprite.frame":    {Property: "sprite.frame", Frames: []resource.FrameKey{{Time: 0, Frame: "idle"}}},
		"tint color keys": {Property: "tint", Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}}},
	} {
		t.Run(name, func(t *testing.T) {
			doc := makeSceneForTracks()
			findObject(doc, "knight").Components["light"] = map[string]any{"on": true}
			c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(2 * time.Second), Tracks: []cutscene.Track{{
				Kind: cutscene.TrackAnimation, Target: "knight",
				Clips: []cutscene.Clip{{Duration: cutscene.Duration(2 * time.Second), Animation: "a.yaml", Blend: cutscene.BlendAdd}},
			}}}
			_, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc, LoadAnimation: additiveLoader(map[string]*resource.Animation{"a.yaml": newLinearAnim(2, tr)})})
			var fieldErr *cutscene.TimelineFieldError
			if !errors.As(err, &fieldErr) || fieldErr.Field != "tracks[0].clips[0].blend" {
				t.Fatalf("NewTimelinePlayer error = %v, want a field error on tracks[0].clips[0].blend", err)
			}
		})
	}
}

// Additive clips offset the numeric light channels over the pose below, keep intensity and range at zero or above, and still leave a valid spot light once every clip has applied; light.color is a colors track and is refused like any other.
func TestAdditiveAnimationLightChannels(t *testing.T) {
	const cutsceneYAML = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: lamp
    clips:
      - {start: 0s, duration: 2s, animation: base.yaml}
  - kind: animation
    target: lamp
    clips:
      - {start: 0s, duration: 2s, animation: add.yaml, blend: add}
`
	newLamp := func(t *testing.T, add *resource.Animation) (*cutscene.TimelinePlayer, *sceneformat.LightDoc, *scenemodel.Light, error) {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(lampSceneYAML))
		if err != nil {
			t.Fatalf("parse scene: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("build scene: %v", err)
		}
		anims := map[string]*resource.Animation{
			"base.yaml": newLinearAnim(2, constTrack("light.intensity", 2)),
			"add.yaml":  add,
		}
		tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, cutsceneYAML), cutscene.TimelineTarget{
			Scene3D:       &cutscene.Scene3DTarget{Built: built, Doc: doc},
			LoadAnimation: additiveLoader(anims),
		})
		var light *scenemodel.Light
		for _, l := range built.Lights {
			if l.Object == "lamp" {
				light = l
			}
		}
		return tl, findObject(doc, "lamp").Light, light, err
	}

	t.Run("offsets", func(t *testing.T) {
		tl, doc, built, err := newLamp(t, newLinearAnim(2,
			constTrack("light.intensity", 0.5),
			constTrack("light.range", 1),
			constTrack("light.outerCone", 5),
			constTrack("light.innerCone", 2),
		))
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		tl.Seek(time.Second)
		if got := doc.EffectiveIntensity(); got != 2.5 {
			t.Errorf("intensity = %v, want the replace clip's 2 + 0.5 = 2.5", got)
		}
		if doc.Range != 9 {
			t.Errorf("range = %v, want 8 + 1 = 9", doc.Range)
		}
		if got := doc.EffectiveOuterCone(); got != 25 {
			t.Errorf("outerCone = %v, want 20 + 5 = 25", got)
		}
		if doc.InnerCone != 12 {
			t.Errorf("innerCone = %v, want 10 + 2 = 12", doc.InnerCone)
		}
		if built == nil || built.Doc.EffectiveIntensity() != 2.5 {
			t.Errorf("built light = %+v, want the renderer's light to carry intensity 2.5", built)
		}
	})

	t.Run("clamps", func(t *testing.T) {
		tl, doc, _, err := newLamp(t, newLinearAnim(2,
			constTrack("light.intensity", -5),
			constTrack("light.range", -20),
			constTrack("light.innerCone", 30),
		))
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		tl.Seek(time.Second)
		if got := doc.EffectiveIntensity(); got != 0 {
			t.Errorf("intensity = %v, want 2 - 5 clamped to 0", got)
		}
		if doc.Range != 0 {
			t.Errorf("range = %v, want 8 - 20 clamped to 0", doc.Range)
		}
		if outer := doc.EffectiveOuterCone(); !(doc.InnerCone < outer) {
			t.Errorf("innerCone = %v, want it pinned below outerCone %v", doc.InnerCone, outer)
		}
	})

	t.Run("color refused", func(t *testing.T) {
		_, _, _, err := newLamp(t, newLinearAnim(2, resource.Track{Property: "light.color", Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}, {Time: 2, Color: "#ff0000"}}}))
		var fieldErr *cutscene.TimelineFieldError
		if !errors.As(err, &fieldErr) || fieldErr.Field != "tracks[1].clips[0].blend" {
			t.Fatalf("NewTimelinePlayer error = %v, want a field error on tracks[1].clips[0].blend", err)
		}
	})
}
