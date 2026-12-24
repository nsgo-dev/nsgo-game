package cutscene_test

import (
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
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

// lampSceneYAML is the repro scene from issue #3235: a spot light aimed down at a floor, switched off at the start.
const lampSceneYAML = `version: 4
name: Lamp
layers:
  - name: main
    objects:
      - id: cam
        "y": 1.5
        posZ: 4
        rotX: -0.3
        camera: {fov: 45, current: true}
      - id: lamp
        "y": 3
        rotX: -1.5708
        light: {kind: spot, color: "#ffffff", intensity: 0, range: 8, innerCone: 10, outerCone: 20}
      - id: sun
        light: {kind: directional, intensity: 0}
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
`

const lampCutsceneYAML = `version: 2
kind: timeline
length: 2s
tracks:
  - id: lamp_on
    kind: animation
    target: lamp
    clips:
      - {start: 0s, duration: 2s, animation: lamp_on.animation.yaml, hold: true}
`

// lampOnAnim is the repro clip from issue #3235: the lamp switches on, its cone widens and its color warms.
func lampOnAnim() *resource.Animation {
	return newLinearAnim(2,
		resource.Track{Property: "light.intensity", Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 6}}},
		linearTrack("", "light.outerCone", 2, 20, 45),
		resource.Track{Property: "light.color", Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}, {Time: 2, Color: "#ffb060"}}},
	)
}

type lampFixture struct {
	tl    *cutscene.TimelinePlayer
	built *scenemodel.Built
	doc   *sceneformat.SceneDoc
}

func (f lampFixture) object(id string) *sceneformat.ObjectDoc {
	for i := range f.doc.Layers[0].Objects {
		if o := &f.doc.Layers[0].Objects[i]; o.ID == id {
			return o
		}
	}
	return nil
}

func (f lampFixture) builtLight(id string) *scenemodel.Light {
	for _, l := range f.built.Lights {
		if l.Object == id {
			return l
		}
	}
	return nil
}

func newLampFixture(t *testing.T, cutsceneYAML string, anim *resource.Animation) (lampFixture, error) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(lampSceneYAML))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("build scene: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, cutsceneYAML), cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: built, Doc: doc},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	return lampFixture{tl: tl, built: built, doc: doc}, err
}

func mustLampFixture(t *testing.T, cutsceneYAML string, anim *resource.Animation) lampFixture {
	t.Helper()
	f, err := newLampFixture(t, cutsceneYAML, anim)
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	return f
}

// lampSpot returns the spot light the built scene's light rig holds for the lamp.
func lampSpot(t *testing.T, f lampFixture) (render3d.SpotLight, bool) {
	t.Helper()
	rig := f.built.LightRig()
	if err := rig.Validate(); err != nil {
		t.Fatalf("light rig is invalid: %v", err)
	}
	if len(rig.Spot) == 0 {
		return render3d.SpotLight{}, false
	}
	return rig.Spot[0], true
}

func near32(a, b, eps float32) bool { return math.Abs(float64(a-b)) <= float64(eps) }

func TestTimeline3DLightTracksDriveBuiltLight(t *testing.T) {
	f := mustLampFixture(t, lampCutsceneYAML, lampOnAnim())
	lamp, built := f.object("lamp"), f.builtLight("lamp")

	f.tl.Seek(0)
	if got := lamp.Light.EffectiveIntensity(); got != 0 {
		t.Fatalf("intensity @0s = %v, want 0", got)
	}
	if spot, ok := lampSpot(t, f); ok && spot.Intensity != 0 {
		t.Fatalf("rig spot intensity @0s = %v, want 0", spot.Intensity)
	}

	f.tl.Seek(time.Second)
	if got := built.Doc.EffectiveIntensity(); got != 6 {
		t.Fatalf("built intensity @1s = %v, want 6", got)
	}
	if got := built.Doc.EffectiveOuterCone(); !near32(got, 32.5, 1e-4) {
		t.Fatalf("built outerCone @1s = %v, want 32.5", got)
	}
	midColor := built.Doc.Color
	if midColor == "#ffffff" || midColor == "#ffb060" {
		t.Fatalf("built color @1s = %q, want a color between white and #ffb060", midColor)
	}
	spot, ok := lampSpot(t, f)
	if !ok {
		t.Fatal("light rig has no spot light @1s")
	}
	if spot.Intensity != 6 || !near32(spot.OuterConeAngle, math3d.DegToRad(32.5), 1e-5) {
		t.Fatalf("rig spot @1s = intensity %v outer %v, want 6 and %v", spot.Intensity, spot.OuterConeAngle, math3d.DegToRad(32.5))
	}

	f.tl.Seek(2 * time.Second)
	if built.Doc.Color != "#ffb060" || lamp.Light.Color != "#ffb060" {
		t.Fatalf("color @2s = built %q doc %q, want #ffb060", built.Doc.Color, lamp.Light.Color)
	}
	if got := built.Doc.EffectiveOuterCone(); got != 45 {
		t.Fatalf("built outerCone @2s = %v, want 45", got)
	}
	spot, _ = lampSpot(t, f)
	warm := math3d.Vec3{X: render3d.SRGBToLinearChannel(1), Y: render3d.SRGBToLinearChannel(0xb0 / 255.0), Z: render3d.SRGBToLinearChannel(0x60 / 255.0)}
	assertVec3Near(t, "rig spot color @2s", spot.Color, warm, 1e-4)
	if err := sceneformat.Validate(f.doc); err != nil {
		t.Fatalf("animated scene doc is invalid: %v", err)
	}
}

func TestTimeline3DLightTracksRestoreAndAreDeterministic(t *testing.T) {
	const noHold = `version: 2
kind: timeline
length: 3s
tracks:
  - id: lamp_on
    kind: animation
    target: lamp
    clips:
      - {start: 0s, duration: 2s, animation: lamp_on.animation.yaml}
`
	f := mustLampFixture(t, noHold, lampOnAnim())
	lamp, built := f.object("lamp"), f.builtLight("lamp")
	initial := *lamp.Light.Clone()

	assertInitial := func(when string) {
		t.Helper()
		for name, doc := range map[string]*sceneformat.LightDoc{"doc": lamp.Light, "built": &built.Doc} {
			if doc.EffectiveIntensity() != initial.EffectiveIntensity() || doc.EffectiveOuterCone() != initial.EffectiveOuterCone() || doc.Color != initial.Color || doc.InnerCone != initial.InnerCone {
				t.Fatalf("%s light %s = %+v, want the scene's %+v", name, when, *doc, initial)
			}
		}
	}

	f.tl.Seek(1500 * time.Millisecond)
	first := *built.Doc.Clone()
	f.tl.Seek(0)
	assertInitial("after Seek back to 0s")
	f.tl.Seek(1500 * time.Millisecond)
	second := *built.Doc.Clone()
	if first.EffectiveIntensity() != second.EffectiveIntensity() || first.EffectiveOuterCone() != second.EffectiveOuterCone() || first.Color != second.Color {
		t.Fatalf("Seek(1.5s) twice gave %+v then %+v", first, second)
	}

	f.tl.Seek(2500 * time.Millisecond)
	assertInitial("after the clip ends without hold")

	f.tl.Seek(time.Second)
	f.tl.Reset()
	assertInitial("after Reset")
}

func TestTimeline3DLightTracksBlendWithClipWeight(t *testing.T) {
	const eased = `version: 2
kind: timeline
length: 2s
tracks:
  - id: lamp_dim
    kind: animation
    target: lamp
    clips:
      - {start: 0s, duration: 2s, easeIn: 1s, easing: linear, animation: lamp_dim.animation.yaml, hold: true}
`
	anim := newLinearAnim(2,
		linearTrack("", "light.intensity", 2, 8, 8),
		resource.Track{Property: "light.color", Colors: []resource.ColorKey{{Time: 0, Color: "#000000"}, {Time: 2, Color: "#000000"}}},
	)
	f := mustLampFixture(t, eased, anim)
	built := f.builtLight("lamp")

	f.tl.Seek(500 * time.Millisecond) // weight 0.5
	if got := built.Doc.EffectiveIntensity(); got != 4 {
		t.Fatalf("intensity at weight 0.5 = %v, want 4 (half way from 0 to 8)", got)
	}
	// Half way from white to black in linear light is 0.5 linear, about #bcbcbc in sRGB, not the sRGB midpoint #808080.
	want := core.RGBA(0xbcbcbc, 1)
	got, err := core.ParseColor(built.Doc.Color)
	if err != nil {
		t.Fatalf("parse built color %q: %v", built.Doc.Color, err)
	}
	if got != want {
		t.Fatalf("color at weight 0.5 = %q, want #bcbcbc", built.Doc.Color)
	}
}

func TestTimeline3DLightConesStayValid(t *testing.T) {
	cases := []struct {
		name   string
		tracks []resource.Track
	}{
		{"inner past outer", []resource.Track{linearTrack("", "light.innerCone", 2, 10, 60)}},
		{"inner past outer, outer keyed first", []resource.Track{linearTrack("", "light.outerCone", 2, 20, 30), linearTrack("", "light.innerCone", 2, 10, 60)}},
		{"outer past 90 and below 0", []resource.Track{linearTrack("", "light.outerCone", 2, -10, 120)}},
		{"negative intensity and range", []resource.Track{linearTrack("", "light.intensity", 2, -5, -1), linearTrack("", "light.range", 2, -3, -1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := mustLampFixture(t, lampCutsceneYAML, newLinearAnim(2, tc.tracks...))
			for _, at := range []time.Duration{0, 500 * time.Millisecond, time.Second, 2 * time.Second} {
				f.tl.Seek(at)
				if err := sceneformat.Validate(f.doc); err != nil {
					t.Fatalf("scene doc @%v is invalid: %v", at, err)
				}
				lampSpot(t, f)
				built := f.builtLight("lamp").Doc
				if !(built.InnerCone < built.EffectiveOuterCone()) || !(built.EffectiveOuterCone() <= 90) || !(built.EffectiveOuterCone() > 0) {
					t.Fatalf("built cones @%v = inner %v outer %v", at, built.InnerCone, built.EffectiveOuterCone())
				}
			}
		})
	}
}

// Swapping the order of the innerCone and outerCone tracks must not change the result at a partial clip weight.
func TestTimeline3DLightConeClampIsOrderIndependent(t *testing.T) {
	const eased = `version: 2
kind: timeline
length: 2s
tracks:
  - id: cones
    kind: animation
    target: lamp
    clips:
      - {start: 0s, duration: 2s, easeIn: 2s, easing: linear, animation: cones.animation.yaml}
`
	inner := linearTrack("", "light.innerCone", 2, 100, 100)
	outer := linearTrack("", "light.outerCone", 2, 85, 85)
	a := mustLampFixture(t, eased, newLinearAnim(2, inner, outer))
	b := mustLampFixture(t, eased, newLinearAnim(2, outer, inner))
	a.tl.Seek(time.Second)
	b.tl.Seek(time.Second)
	da, db := a.builtLight("lamp").Doc, b.builtLight("lamp").Doc
	if da.InnerCone != db.InnerCone || da.EffectiveOuterCone() != db.EffectiveOuterCone() {
		t.Fatalf("cones depend on track order: %v/%v vs %v/%v", da.InnerCone, da.EffectiveOuterCone(), db.InnerCone, db.EffectiveOuterCone())
	}
	// Weight 0.5 blends outer 20 -> 85 to 52.5 and inner 10 -> 100 to 55, which is pinned just below the outer cone.
	if da.EffectiveOuterCone() != 52.5 || !(da.InnerCone < 52.5) || !near32(da.InnerCone, 52.5, 1e-4) {
		t.Fatalf("cones at weight 0.5 = %v/%v, want just below 52.5 / 52.5", da.InnerCone, da.EffectiveOuterCone())
	}
}

func TestTimeline3DLightTracksRefusedAtLoad(t *testing.T) {
	cases := []struct {
		name   string
		target string
		track  resource.Track
		want   string
	}{
		{"object without a light", "floor", linearTrack("", "light.intensity", 2, 0, 1), "has no light"},
		{"cone on a directional light", "sun", linearTrack("", "light.outerCone", 2, 10, 20), "no cone angles"},
		{"range on a directional light", "sun", linearTrack("", "light.range", 2, 1, 2), "no range"},
		{"unknown light property", "lamp", linearTrack("", "light.shadows", 2, 0, 1), "unknown light property"},
		{"numeric keys on light.color", "lamp", linearTrack("", "light.color", 2, 0, 1), "colors track"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(lampCutsceneYAML, "target: lamp", "target: "+tc.target, 1)
			_, err := newLampFixture(t, text, newLinearAnim(2, tc.track))
			if err == nil {
				t.Fatal("NewTimelinePlayer succeeded, want an error")
			}
			var fe *cutscene.TimelineFieldError
			if !errors.As(err, &fe) || fe.Field != "tracks[0].clips[0].animation" {
				t.Fatalf("error %v is not a TimelineFieldError at tracks[0].clips[0].animation", err)
			}
			for _, part := range []string{"lamp_on.animation.yaml", tc.track.Property, tc.want} {
				if !strings.Contains(err.Error(), part) {
					t.Fatalf("error %q does not mention %q", err, part)
				}
			}
		})
	}
}

// Without a built 3D scene the light tracks still write the scene document's light.
func TestTimelineLightTracksWriteDocWithoutBuiltScene(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(lampSceneYAML))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, lampCutsceneYAML), cutscene.TimelineTarget{
		Doc:           doc,
		LoadAnimation: func(string) (*resource.Animation, error) { return lampOnAnim(), nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	lamp := lampFixture{doc: doc}.object("lamp")
	tl.Seek(2 * time.Second)
	if lamp.Light.EffectiveIntensity() != 6 || lamp.Light.EffectiveOuterCone() != 45 || lamp.Light.Color != "#ffb060" {
		t.Fatalf("doc light @2s = %+v, want intensity 6, outerCone 45, color #ffb060", *lamp.Light)
	}
	tl.Reset()
	if lamp.Light.EffectiveIntensity() != 0 || lamp.Light.EffectiveOuterCone() != 20 || lamp.Light.Color != "#ffffff" {
		t.Fatalf("doc light after Reset = %+v, want the scene's", *lamp.Light)
	}
}

// TestTimeline3DLightGolden renders the issue #3235 repro scene through scenemodel.Renderer on the software GPU at 0s (lamp off), 1s (narrow white pool) and 2s (wide warm pool), and compares each frame with testdata/golden/light_anim_<t>.png. UPDATE_GOLDEN=1 rewrites the references.
func TestTimeline3DLightGolden(t *testing.T) {
	const (
		width  = 160
		height = 100
	)
	f := mustLampFixture(t, lampCutsceneYAML, lampOnAnim())
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), f.built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(width, height)
	cam, ok := f.built.ActiveCamera(float32(width) / float32(height))
	if !ok {
		t.Fatal("scene has no active camera")
	}
	for _, at := range []time.Duration{0, time.Second, 2 * time.Second} {
		f.tl.Seek(at)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene @%v: %v", at, err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "cutscene3d.light.golden",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer @%v: %v", at, err)
		}
		src := sr.Image()
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		assertGolden3D(t, gametest.GoldenPath("", fmt.Sprintf("light_anim_%ds", int(at.Seconds()))), img)
	}
}
