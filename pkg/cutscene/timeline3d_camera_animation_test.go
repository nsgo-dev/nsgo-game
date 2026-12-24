package cutscene_test

import (
	"errors"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const lensAspect = float32(16) / 9

// lensSceneDoc is the issue's zoom repro: a current camera at (0, 1, 4) and a box at the origin, plus a second box far behind it and a floor so perspective changes show, with extra objects appended.
func lensSceneDoc(cam sceneformat.Camera3DDoc, extra ...sceneformat.ObjectDoc) *sceneformat.SceneDoc {
	cam.Current = true
	objects := []sceneformat.ObjectDoc{
		{ID: "cam", Y: 1, PosZ: 4, Camera: &cam},
		{ID: "box", Y: 0.5, Mesh: "box"},
		{ID: "far_box", X: -2, Y: 0.5, PosZ: -8, Mesh: "box"},
		{ID: "floor", Y: -0.1, Mesh: "box", ScaleX: f32Ptr(12), ScaleY: f32Ptr(0.2), ScaleZ: f32Ptr(30)},
	}
	return &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Name: "Zoom", Layers: []sceneformat.LayerDoc{{Name: "main", Objects: append(objects, extra...)}}}
}

// zoomAnimation is the issue's three-key bezier camera.fov curve.
func zoomAnimation() *resource.Animation {
	return &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 2, Tracks: []resource.Track{{Property: "camera.fov", Keys: []resource.Key{
		{Time: 0, Value: 60, Interp: resource.InterpBezier, Out: &[2]float32{0.4, 0}},
		{Time: 1.2, Value: 25, Interp: resource.InterpBezier, In: &[2]float32{-0.3, 0}, Out: &[2]float32{0.2, 0}},
		{Time: 2, Value: 30, In: &[2]float32{-0.2, 0}},
	}}}}
}

func numericAnimation(length float32, property string, keys ...resource.Key) *resource.Animation {
	return &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: length, Tracks: []resource.Track{{Property: property, Keys: keys}}}
}

func lensCutscene(length time.Duration, clip cutscene.Clip, extra ...cutscene.Track) cutscene.Cutscene {
	clip.Animation = "lens"
	tracks := append([]cutscene.Track{{Kind: cutscene.TrackAnimation, Target: "cam", Clips: []cutscene.Clip{clip}}}, extra...)
	return cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(length), Tracks: tracks}
}

func newLensPlayer(t *testing.T, c cutscene.Cutscene, s3 *cutscene.Scene3DTarget, anim *resource.Animation) *cutscene.TimelinePlayer {
	t.Helper()
	p, err := newLensPlayerErr(c, s3, anim)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func newLensPlayerErr(c cutscene.Cutscene, s3 *cutscene.Scene3DTarget, anim *resource.Animation) (*cutscene.TimelinePlayer, error) {
	if s3.Aspect == 0 {
		s3.Aspect = lensAspect
	}
	return cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: s3, LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil }})
}

func buildLens(t *testing.T, doc *sceneformat.SceneDoc) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func builtCamera(t *testing.T, built *scenemodel.Built, id string) *scenemodel.Camera {
	t.Helper()
	for _, c := range built.Cameras {
		if c != nil && c.Object == id {
			return c
		}
	}
	t.Fatalf("built scene has no camera %q", id)
	return nil
}

// sampleAt returns the value anim samples for property at t seconds.
func sampleAt(anim *resource.Animation, property string, t float32) float32 {
	var got float32
	anim.Sample(t, func(_, prop string, v float32) {
		if prop == property {
			got = v
		}
	})
	return got
}

func fovDeg(cam scene3d.Camera) float32 { return cam.Projection.FOVY * 180 / math.Pi }

func timelineCamera(t *testing.T, p *cutscene.TimelinePlayer) scene3d.Camera {
	t.Helper()
	cam, ok := p.Camera3D()
	if !ok {
		t.Fatal("Camera3D returned false")
	}
	return cam
}

func assertNear(t *testing.T, what string, got, want float32) {
	t.Helper()
	if !(math.Abs(float64(got-want)) <= 1e-3) {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

func TestTimeline3DCameraAnimationProjection(t *testing.T) {
	anim := zoomAnimation()
	times := []float32{0, 0.5, 1.2, 1.7, 2}
	c := lensCutscene(2*time.Second, cutscene.Clip{Duration: cutscene.Duration(2 * time.Second), Hold: new(true)})

	t.Run("doc", func(t *testing.T) {
		doc := lensSceneDoc(sceneformat.Camera3DDoc{FOV: f32Ptr(60)})
		p := newLensPlayer(t, c, &cutscene.Scene3DTarget{Doc: doc}, anim)
		for _, at := range times {
			p.Seek(time.Duration(float64(at) * float64(time.Second)))
			want := sampleAt(anim, "camera.fov", at)
			assertNear(t, "Camera3D fov", fovDeg(timelineCamera(t, p)), want)
			assertNear(t, "ObjectDoc fov", *doc.Layers[0].Objects[0].Camera.FOV, want)
		}
	})

	t.Run("built", func(t *testing.T) {
		built := buildLens(t, lensSceneDoc(sceneformat.Camera3DDoc{FOV: f32Ptr(60)}))
		// A node without its ObjectDoc leaves the player only the built camera's Doc copy.
		built.Objects["cam"].UserData = nil
		cam := builtCamera(t, built, "cam")
		p := newLensPlayer(t, c, &cutscene.Scene3DTarget{Built: built}, anim)
		for _, at := range times {
			p.Seek(time.Duration(float64(at) * float64(time.Second)))
			want := sampleAt(anim, "camera.fov", at)
			assertNear(t, "Camera3D fov", fovDeg(timelineCamera(t, p)), want)
			assertNear(t, "SceneCamera fov", fovDeg(*cam.SceneCamera(lensAspect)), want)
			active, _ := built.ActiveCamera(lensAspect)
			assertNear(t, "ActiveCamera fov", fovDeg(*active), want)
		}
	})
}

func TestTimeline3DCameraAnimationSeekIsOrderIndependent(t *testing.T) {
	anim := zoomAnimation()
	clip := cutscene.Clip{Duration: cutscene.Duration(2 * time.Second), EaseIn: cutscene.Duration(time.Second), EaseOut: cutscene.Duration(time.Second)}
	c := lensCutscene(2*time.Second, clip)
	newPlayer := func() (*cutscene.TimelinePlayer, *scenemodel.Camera) {
		built := buildLens(t, lensSceneDoc(sceneformat.Camera3DDoc{FOV: f32Ptr(60)}))
		built.Objects["cam"].UserData = nil
		return newLensPlayer(t, c, &cutscene.Scene3DTarget{Built: built}, anim), builtCamera(t, built, "cam")
	}
	fresh, _ := newPlayer()
	fresh.Seek(1500 * time.Millisecond)
	want := timelineCamera(t, fresh).Projection

	p, cam := newPlayer()
	p.Seek(1500 * time.Millisecond)
	p.Seek(300 * time.Millisecond)
	p.Seek(1500 * time.Millisecond)
	if got := timelineCamera(t, p).Projection; got != want {
		t.Fatalf("1.5s -> 0.3s -> 1.5s projection = %+v, fresh 1.5s = %+v", got, want)
	}
	if got := cam.SceneCamera(lensAspect).Projection; got != want {
		t.Fatalf("SceneCamera projection = %+v, want %+v", got, want)
	}

	// Ease weights blend the keyed lens from the scene's rest value, as for transform properties.
	p.Seek(500 * time.Millisecond)
	w := float32(0.5)
	assertNear(t, "eased fov", fovDeg(timelineCamera(t, p)), 60+(sampleAt(anim, "camera.fov", 0.5)-60)*w)
	p.Reset()
	assertNear(t, "fov after Reset", fovDeg(timelineCamera(t, p)), 60)
	if cam.Doc.FOV == nil || *cam.Doc.FOV != 60 {
		t.Fatalf("Doc.FOV after Reset = %v, want 60", cam.Doc.FOV)
	}
}

func TestTimeline3DCameraAnimationHoldFalseRestores(t *testing.T) {
	anim := numericAnimation(1, "camera.fov", resource.Key{Time: 0, Value: 40}, resource.Key{Time: 1, Value: 20})
	c := lensCutscene(2*time.Second, cutscene.Clip{Start: cutscene.Duration(500 * time.Millisecond), Duration: cutscene.Duration(time.Second)})
	// The scene leaves fov nil, so the rest lens is the format's default.
	built := buildLens(t, lensSceneDoc(sceneformat.Camera3DDoc{}))
	built.Objects["cam"].UserData = nil
	cam := builtCamera(t, built, "cam")
	rest := cam.Doc.EffectiveFOV()
	p := newLensPlayer(t, c, &cutscene.Scene3DTarget{Built: built}, anim)

	p.Seek(time.Second)
	assertNear(t, "fov inside clip", fovDeg(timelineCamera(t, p)), 30)
	p.Seek(1800 * time.Millisecond)
	assertNear(t, "fov after clip", fovDeg(timelineCamera(t, p)), rest)
	if cam.Doc.FOV != nil {
		t.Fatalf("Doc.FOV after clip = %v, want nil as in the scene", *cam.Doc.FOV)
	}
	p.Seek(200 * time.Millisecond)
	assertNear(t, "fov before clip", fovDeg(timelineCamera(t, p)), rest)
}

func TestTimeline3DCameraAnimationOrthoNearFar(t *testing.T) {
	anim := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{
		{Property: "camera.orthoHeight", Keys: []resource.Key{{Time: 0, Value: 6}, {Time: 1, Value: 3}}},
		{Property: "camera.near", Keys: []resource.Key{{Time: 0, Value: -2}, {Time: 1, Value: 1500}}},
	}}
	doc := lensSceneDoc(sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionOrthographic, OrthoHeight: f32Ptr(6)})
	p := newLensPlayer(t, lensCutscene(time.Second, cutscene.Clip{Duration: cutscene.Duration(time.Second), Hold: new(true)}), &cutscene.Scene3DTarget{Doc: doc}, anim)
	p.Seek(500 * time.Millisecond)
	proj := timelineCamera(t, p).Projection
	assertNear(t, "orthoHeight", proj.OrthoHeight, 4.5)
	p.Seek(time.Second)
	proj = timelineCamera(t, p).Projection
	assertNear(t, "orthoHeight", proj.OrthoHeight, 3)
	// far is unset in the scene, so a near past the default far plane pushes far beyond it.
	if !(proj.Far > proj.Near) || proj.Near != 1500 {
		t.Fatalf("near/far = %v/%v, want near 1500 and far above it", proj.Near, proj.Far)
	}
}

func TestTimeline3DCameraAnimationClampsBezierOvershoot(t *testing.T) {
	anim := numericAnimation(1, "camera.fov",
		resource.Key{Time: 0, Value: 170, Interp: resource.InterpBezier, Out: &[2]float32{0.3, 60}},
		resource.Key{Time: 1, Value: 179, In: &[2]float32{-0.3, 60}},
	)
	if v := sampleAt(anim, "camera.fov", 0.5); !(v > 180) {
		t.Fatalf("test curve samples %v at 0.5s, want an overshoot past 180", v)
	}
	doc := lensSceneDoc(sceneformat.Camera3DDoc{FOV: f32Ptr(60)})
	p := newLensPlayer(t, lensCutscene(time.Second, cutscene.Clip{Duration: cutscene.Duration(time.Second), Hold: new(true)}), &cutscene.Scene3DTarget{Doc: doc}, anim)
	p.Seek(500 * time.Millisecond)
	cam := timelineCamera(t, p)
	got := fovDeg(cam)
	if math.IsNaN(float64(got)) || !(got < 180) || !(got >= 179) {
		t.Fatalf("fov = %v, want clamped just below 180", got)
	}
	for _, v := range cam.ViewProj() {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("ViewProj has non-finite entry: %v", cam.ViewProj())
		}
	}
}

func TestTimeline3DCameraAnimationUseCameraAndGameplayCamera(t *testing.T) {
	alt := sceneformat.ObjectDoc{ID: "alt", X: 3, Y: 2, PosZ: 3, Camera: &sceneformat.Camera3DDoc{FOV: f32Ptr(50)}}
	built := buildLens(t, lensSceneDoc(sceneformat.Camera3DDoc{FOV: f32Ptr(60)}, alt))
	altCam := builtCamera(t, built, "alt")
	gameplay := *scene3d.NewPerspectiveCamera(math3d.Vec3{X: -5, Y: 4, Z: 9}, math3d.DegToRad(70), lensAspect, 0.1, 100)
	anim := numericAnimation(2, "camera.fov", resource.Key{Time: 0, Value: 50}, resource.Key{Time: 2, Value: 20})
	c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(2 * time.Second), Tracks: []cutscene.Track{
		{Kind: cutscene.TrackAnimation, Target: "alt", Clips: []cutscene.Clip{{Duration: cutscene.Duration(2 * time.Second), Animation: "lens", Hold: new(true)}}},
		{Kind: cutscene.TrackCamera, Clips: []cutscene.Clip{{Start: cutscene.Duration(time.Second), Duration: cutscene.Duration(time.Second), Action: cutscene.ActionUseCamera, Target: "alt"}}},
	}}
	p := newLensPlayer(t, c, &cutscene.Scene3DTarget{Built: built, GameplayCamera: func() scene3d.Camera { return gameplay }}, anim)

	// Keying another camera's lens leaves the gameplay camera alone until a clip uses that camera.
	p.Seek(500 * time.Millisecond)
	if got := timelineCamera(t, p); got.Pos != gameplay.Pos || got.Projection != gameplay.Projection {
		t.Fatalf("Camera3D before useCamera = %+v, want the gameplay camera %+v", got, gameplay)
	}
	p.Seek(1500 * time.Millisecond)
	got := timelineCamera(t, p)
	assertNear(t, "useCamera fov", fovDeg(got), 27.5)
	assertNear(t, "SceneCamera fov", fovDeg(*altCam.SceneCamera(lensAspect)), 27.5)
	if want := altCam.SceneCamera(lensAspect).Pos; got.Pos != want {
		t.Fatalf("useCamera pos = %v, want %v", got.Pos, want)
	}
}

func TestTimeline3DCameraAnimationComponentMapKeepsWorking(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "rig", Mesh: "box", Components: map[string]any{"camera": map[string]any{"zoom": 1.0}}},
	}}}}
	anim := numericAnimation(1, "camera.zoom", resource.Key{Time: 0, Value: 1}, resource.Key{Time: 1, Value: 3})
	c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(time.Second), Tracks: []cutscene.Track{
		{Kind: cutscene.TrackAnimation, Target: "rig", Clips: []cutscene.Clip{{Duration: cutscene.Duration(time.Second), Animation: "lens", Hold: new(true)}}},
	}}
	p := newLensPlayer(t, c, &cutscene.Scene3DTarget{Doc: doc}, anim)
	p.Seek(500 * time.Millisecond)
	if got := doc.Layers[0].Objects[0].Components["camera"].(map[string]any)["zoom"]; got != 2.0 {
		t.Fatalf("camera.zoom component = %v, want 2", got)
	}
	if cam, ok := p.Camera3D(); ok {
		t.Fatalf("Camera3D = %+v, true on a scene without a 3D camera", cam)
	}
}

func TestTimeline3DCameraAnimationValidation(t *testing.T) {
	persp := sceneformat.Camera3DDoc{FOV: f32Ptr(60)}
	ortho := sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionOrthographic, OrthoHeight: f32Ptr(6)}
	key := func(vs ...float32) []resource.Key {
		keys := make([]resource.Key, len(vs))
		for i, v := range vs {
			keys[i] = resource.Key{Time: float32(i), Value: v}
		}
		return keys
	}
	const prop = "tracks[0].clips[0].animation.tracks[0].property"
	value := func(k int) string {
		return "tracks[0].clips[0].animation.tracks[0].keys[" + string(rune('0'+k)) + "].value"
	}
	for _, tc := range []struct {
		name     string
		target   string
		cam      sceneformat.Camera3DDoc
		property string
		keys     []resource.Key
		field    string
	}{
		{"no camera", "box", persp, "camera.fov", key(60, 30), prop},
		{"unknown property", "cam", persp, "camera.zoom", key(1, 2), prop},
		{"fov on ortho", "cam", ortho, "camera.fov", key(60, 30), prop},
		{"orthoHeight on perspective", "cam", persp, "camera.orthoHeight", key(6, 3), prop},
		{"fov zero", "cam", persp, "camera.fov", key(60, 0), value(1)},
		{"fov 180", "cam", persp, "camera.fov", key(180, 30), value(0)},
		{"orthoHeight zero", "cam", ortho, "camera.orthoHeight", key(6, 0), value(1)},
		{"near zero perspective", "cam", persp, "camera.near", key(0.1, 0), value(1)},
		{"far nan", "cam", persp, "camera.far", key(100, float32(math.NaN())), "tracks[0].clips[0].animation"},
		{"near inf", "cam", ortho, "camera.near", key(float32(math.Inf(1)), 1), "tracks[0].clips[0].animation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			anim := numericAnimation(float32(len(tc.keys)-1), tc.property, tc.keys...)
			c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(time.Second), Tracks: []cutscene.Track{
				{Kind: cutscene.TrackAnimation, Target: tc.target, Clips: []cutscene.Clip{{Duration: cutscene.Duration(time.Second), Animation: "lens"}}},
			}}
			_, err := newLensPlayerErr(c, &cutscene.Scene3DTarget{Doc: lensSceneDoc(tc.cam)}, anim)
			if err == nil {
				t.Fatal("NewTimelinePlayer accepted the track")
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("loaderr = %#v, want field %q (err %v)", le, tc.field, err)
			}
			if !strings.Contains(err.Error(), "fix: ") {
				t.Fatalf("error %q lacks fix guidance", err)
			}
		})
	}
}

// renderLens draws built from cam on the software GPU.
func renderLens(t *testing.T, built *scenemodel.Built, cam scene3d.Camera) *image.RGBA {
	t.Helper()
	const width, height = 160, 90
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72}, Intensity: 0.35},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.9, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.0,
		}},
	}
	if _, err := r.Prepare(&cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "cutscene.lens.golden",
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

// TestTimeline3DCameraAnimationGolden renders keyed lenses on the software GPU and compares them with testdata/golden/lens_*.png: the issue's perspective push-in at 0s, 1.2s and 2s, an orthographic camera keying orthoHeight from 6 to 3, and a dolly zoom that keys posZ and camera.fov together and shows it through useCamera. UPDATE_GOLDEN=1 rewrites the references.
func TestTimeline3DCameraAnimationGolden(t *testing.T) {
	t.Run("push_in", func(t *testing.T) {
		built := buildLens(t, lensSceneDoc(sceneformat.Camera3DDoc{FOV: f32Ptr(60)}))
		c := lensCutscene(2*time.Second, cutscene.Clip{Duration: cutscene.Duration(2 * time.Second), Hold: new(true)})
		p := newLensPlayer(t, c, &cutscene.Scene3DTarget{Built: built}, zoomAnimation())
		for _, tc := range []struct {
			at   time.Duration
			name string
		}{{0, "lens_push_in_0s"}, {1200 * time.Millisecond, "lens_push_in_1200ms"}, {2 * time.Second, "lens_push_in_2s"}} {
			p.Seek(tc.at)
			img := renderLens(t, built, timelineCamera(t, p))
			assertGolden3D(t, gametest.GoldenPath("", tc.name), img)
			if again := renderLens(t, built, timelineCamera(t, p)); string(again.Pix) != string(img.Pix) {
				t.Fatalf("%s: second render differs", tc.name)
			}
		}
	})

	t.Run("ortho", func(t *testing.T) {
		built := buildLens(t, lensSceneDoc(sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionOrthographic, OrthoHeight: f32Ptr(6)}))
		anim := numericAnimation(1, "camera.orthoHeight", resource.Key{Time: 0, Value: 6}, resource.Key{Time: 1, Value: 3})
		p := newLensPlayer(t, lensCutscene(time.Second, cutscene.Clip{Duration: cutscene.Duration(time.Second), Hold: new(true)}), &cutscene.Scene3DTarget{Built: built}, anim)
		for _, tc := range []struct {
			at   time.Duration
			name string
		}{{0, "lens_ortho_6"}, {time.Second, "lens_ortho_3"}} {
			p.Seek(tc.at)
			assertGolden3D(t, gametest.GoldenPath("", tc.name), renderLens(t, built, timelineCamera(t, p)))
		}
	})

	t.Run("dolly_zoom", func(t *testing.T) {
		// The box's front face (z = 0.5) keeps its screen height while d*tan(fov/2) is constant: fov 60 at distance 3.5 matches fov 2*atan(tan(30)*3.5/7.5) at distance 7.5.
		built := buildLens(t, lensSceneDoc(sceneformat.Camera3DDoc{FOV: f32Ptr(60)}))
		endFOV := float32(2 * math.Atan(math.Tan(math.Pi/6)*3.5/7.5) * 180 / math.Pi)
		anim := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 2, Tracks: []resource.Track{
			{Property: "posZ", Keys: []resource.Key{{Time: 0, Value: 4}, {Time: 2, Value: 8}}},
			{Property: "camera.fov", Keys: []resource.Key{{Time: 0, Value: 60}, {Time: 2, Value: endFOV}}},
		}}
		c := lensCutscene(2*time.Second, cutscene.Clip{Duration: cutscene.Duration(2 * time.Second), Hold: new(true)}, cutscene.Track{
			Kind: cutscene.TrackCamera, Clips: []cutscene.Clip{{Duration: cutscene.Duration(2 * time.Second), Action: cutscene.ActionUseCamera, Target: "cam"}},
		})
		p := newLensPlayer(t, c, &cutscene.Scene3DTarget{Built: built}, anim)
		p.Seek(2 * time.Second)
		cam := timelineCamera(t, p)
		assertNear(t, "dolly posZ", cam.Pos.Z, 8)
		assertNear(t, "dolly fov", fovDeg(cam), endFOV)
		assertGolden3D(t, gametest.GoldenPath("", "lens_dolly_zoom"), renderLens(t, built, cam))
	})
}

func TestTimeline3DCameraAnimationAdditive(t *testing.T) {
	// Additive keys are offsets: -20 is out of range as an absolute fov but valid as a change to the scene's 60.
	anim := numericAnimation(1, "camera.fov", resource.Key{Time: 0, Value: 0}, resource.Key{Time: 1, Value: -20})
	c := lensCutscene(time.Second, cutscene.Clip{Duration: cutscene.Duration(time.Second), Blend: cutscene.BlendAdd, Hold: new(true)})
	doc := lensSceneDoc(sceneformat.Camera3DDoc{FOV: f32Ptr(60)})
	p := newLensPlayer(t, c, &cutscene.Scene3DTarget{Doc: doc}, anim)
	p.Seek(500 * time.Millisecond)
	assertNear(t, "fov at 0.5s", fovDeg(timelineCamera(t, p)), 50)
	p.Seek(time.Second)
	assertNear(t, "fov at 1s", fovDeg(timelineCamera(t, p)), 40)
	assertNear(t, "ObjectDoc fov", *doc.Layers[0].Objects[0].Camera.FOV, 40)

	// The sum is still clamped to a valid projection.
	big := numericAnimation(1, "camera.fov", resource.Key{Time: 0, Value: -100})
	p = newLensPlayer(t, c, &cutscene.Scene3DTarget{Doc: lensSceneDoc(sceneformat.Camera3DDoc{FOV: f32Ptr(60)})}, big)
	p.Seek(time.Second)
	if got := fovDeg(timelineCamera(t, p)); !(got > 0 && got < 1) {
		t.Fatalf("clamped additive fov = %v, want just above 0", got)
	}
}
