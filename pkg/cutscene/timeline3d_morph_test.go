package cutscene_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type morphModels map[string]*gltf.Document

func (m morphModels) Model(path string) (*gltf.Document, error) {
	doc, ok := m[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return doc, nil
}

func loadCutsceneMorphCube(t *testing.T) *gltf.Document {
	t.Helper()
	dir := filepath.Join("..", "gltf", "testdata", "khronos", "AnimatedMorphCube", "glTF")
	doc, err := gltf.LoadFS(os.DirFS(dir), "AnimatedMorphCube.gltf")
	if err != nil {
		t.Fatalf("LoadFS AnimatedMorphCube: %v", err)
	}
	return doc
}

const morphSceneYAML = `version: 4
name: MorphCutscene
layers:
  - name: main
    objects:
      - id: cam
        x: 2.6
        "y": 2.0
        posZ: 3.2
        rotX: -0.46
        rotY: 0.68
        camera: {fov: 45, current: true}
      - id: sun
        rotX: -0.9
        rotY: -0.6
        light: {kind: directional, color: "#fffaf2", intensity: 2.2}
      - id: cube
        model: models/AnimatedMorphCube.glb
        morphWeights:
          thin: 0
          angle: 1
      - id: box
        mesh: box
        x: 10
`

const morphCutsceneYAML = `version: 2
kind: timeline
length: 3s
tracks:
  - id: cube_morph
    kind: animation
    target: cube
    clips:
      - {start: 0s, duration: 2s, animation: cube_morph.animation.yaml}
`

type morphFixture struct {
	tl    *cutscene.TimelinePlayer
	built *scenemodel.Built
	doc   *sceneformat.SceneDoc
}

func (f morphFixture) cubeDrawable(t *testing.T) *scenemodel.Drawable {
	t.Helper()
	for _, d := range f.built.Drawables {
		if d.Object == "cube" {
			return d
		}
	}
	t.Fatal("missing cube drawable")
	return nil
}

func (f morphFixture) object(id string) *sceneformat.ObjectDoc {
	for i := range f.doc.Layers[0].Objects {
		if o := &f.doc.Layers[0].Objects[i]; o.ID == id {
			return o
		}
	}
	return nil
}

func newMorphFixture(t *testing.T, sceneYAML, cutsceneYAML string, anim *resource.Animation) (morphFixture, error) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	models := morphModels{"models/AnimatedMorphCube.glb": loadCutsceneMorphCube(t)}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), models)
	if err != nil {
		t.Fatalf("build scene: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, cutsceneYAML), cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: built, Doc: doc},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	return morphFixture{tl: tl, built: built, doc: doc}, err
}

func TestTimeline3DMorphTracksSeekUpdateAndRestore(t *testing.T) {
	anim := newLinearAnim(2,
		linearTrack("cube", "morph.thin", 2, 0, 1),
	)
	f, err := newMorphFixture(t, morphSceneYAML, morphCutsceneYAML, anim)
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	cube := f.cubeDrawable(t)

	// Initial authored weights: thin=0, angle=1.
	if got := cube.MorphWeights(); !slices.Equal(got, []float32{0, 1}) {
		t.Fatalf("initial weights = %v, want [0 1]", got)
	}

	// Seek to midpoint (1s): thin=0.5, angle stays 1.
	f.tl.Seek(time.Second)
	if got := cube.MorphWeights(); !near32(got[0], 0.5, 1e-4) || !near32(got[1], 1, 1e-4) {
		t.Fatalf("weights @1s = %v, want [0.5 1]", got)
	}
	if !near32(f.object("cube").MorphWeights["thin"], 0.5, 1e-4) {
		t.Fatalf("doc morphWeights[thin] @1s = %v, want 0.5", f.object("cube").MorphWeights["thin"])
	}

	// Seek right before clip end (1999ms): thin ~= 1.
	f.tl.Seek(1999 * time.Millisecond)
	if got := cube.MorphWeights(); !(got[0] >= 0.99) || !near32(got[1], 1, 1e-4) {
		t.Fatalf("weights @1.999s = %v, want [~1 1]", got)
	}

	// After clip ends (2s and 2.5s, hold=false): authored weights [0, 1] are restored.
	for _, after := range []time.Duration{2 * time.Second, 2500 * time.Millisecond} {
		f.tl.Seek(after)
		if got := cube.MorphWeights(); !slices.Equal(got, []float32{0, 1}) {
			t.Fatalf("weights @%v after clip = %v, want restored [0 1]", after, got)
		}
		if f.object("cube").MorphWeights["thin"] != 0 || f.object("cube").MorphWeights["angle"] != 1 {
			t.Fatalf("doc morphWeights @%v = %v, want restored {thin:0, angle:1}", after, f.object("cube").MorphWeights)
		}
	}

	// Update playback steps weights and restores them after clip ends; Reset restores immediately.
	f.tl.Reset()
	f.tl.Play()
	f.tl.Update(time.Second)
	if got := cube.MorphWeights(); !near32(got[0], 0.5, 1e-4) || !near32(got[1], 1, 1e-4) {
		t.Fatalf("weights after Update(1s) = %v, want [0.5 1]", got)
	}
	f.tl.Reset()
	if got := cube.MorphWeights(); !slices.Equal(got, []float32{0, 1}) {
		t.Fatalf("weights after Reset = %v, want [0 1]", got)
	}

	// Index fallback morph.0 works identically to morph.thin.
	animIdx := newLinearAnim(2, linearTrack("cube", "morph.0", 2, 0, 1))
	fIdx, err := newMorphFixture(t, morphSceneYAML, morphCutsceneYAML, animIdx)
	if err != nil {
		t.Fatalf("NewTimelinePlayer index fallback: %v", err)
	}
	fIdx.tl.Seek(time.Second)
	if got := fIdx.cubeDrawable(t).MorphWeights(); !near32(got[0], 0.5, 1e-4) || !near32(got[1], 1, 1e-4) {
		t.Fatalf("index fallback weights @1s = %v, want [0.5 1]", got)
	}
}

func TestTimeline3DMorphTracksMultiMeshAndEaseBlend(t *testing.T) {
	triPos := []math3d.Vec3{{X: -1}, {X: 1}, {Y: 1}}
	triNorm := []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}}
	delta := []math3d.Vec3{{Y: 1}, {Y: 1}, {Y: 1}}
	multiDoc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 1}}},
		Nodes:  []gltf.Node{{Name: "Head", Mesh: 0, Parent: -1}, {Name: "Teeth", Mesh: 1, Parent: -1}},
		Meshes: []gltf.Mesh{
			{Name: "Head", Extras: json.RawMessage(`{"targetNames":["smile"]}`), Primitives: []gltf.Primitive{{Mode: gltf.ModeTriangles, Material: -1, Positions: triPos, Normals: triNorm, Targets: []gltf.MorphTarget{{Positions: delta}}}}},
			{Name: "Teeth", Extras: json.RawMessage(`{"targetNames":["smile"]}`), Primitives: []gltf.Primitive{{Mode: gltf.ModeTriangles, Material: -1, Positions: triPos, Normals: triNorm, Targets: []gltf.MorphTarget{{Positions: delta}}}}},
		},
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:           "face",
				Model:        "models/face.glb",
				MorphWeights: map[string]float32{"smile": 0.2},
			}},
		}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewNode("root"), morphModels{"models/face.glb": multiDoc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const easedYAML = `version: 2
kind: timeline
length: 2s
tracks:
  - id: smile
    kind: animation
    target: face
    clips:
      - {start: 0s, duration: 2s, easeIn: 2s, easing: linear, animation: smile.animation.yaml}
`
	anim := newLinearAnim(2, linearTrack("face", "morph.smile", 2, 1, 1))
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, easedYAML), cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: built, Doc: sceneDoc},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	// At t=1s, clip easeIn weight is 0.5 -> blends authored 0.2 toward 1.0 = 0.6 on BOTH drawables.
	tl.Seek(time.Second)
	for i, d := range built.Drawables {
		if got := d.MorphWeights(); len(got) != 1 || !near32(got[0], 0.6, 1e-4) {
			t.Fatalf("drawable %d weights @1s = %v, want [0.6]", i, got)
		}
	}
}

func TestTimeline3DMorphTracksRefusedAtLoad(t *testing.T) {
	sceneWithMorphComp := morphSceneYAML + `      - id: collider
        model: models/AnimatedMorphCube.glb
        components:
          morph:
            thin: 0.5
`
	cases := []struct {
		name      string
		sceneYAML string
		target    string
		track     resource.Track
		wantSub   string
	}{
		{
			name:      "unknown morph target",
			sceneYAML: morphSceneYAML,
			target:    "cube",
			track:     linearTrack("", "morph.smile", 2, 0, 1),
			wantSub:   `no morph target "smile"`,
		},
		{
			name:      "out of range morph index",
			sceneYAML: morphSceneYAML,
			target:    "cube",
			track:     linearTrack("", "morph.5", 2, 0, 1),
			wantSub:   `no morph target "5"`,
		},
		{
			name:      "empty morph target name",
			sceneYAML: morphSceneYAML,
			target:    "cube",
			track:     linearTrack("", "morph.", 2, 0, 1),
			wantSub:   `must name a target`,
		},
		{
			name:      "object without morph targets",
			sceneYAML: morphSceneYAML,
			target:    "box",
			track:     linearTrack("", "morph.thin", 2, 0, 1),
			wantSub:   "no morph targets",
		},
		{
			name:      "collides with component named morph",
			sceneYAML: sceneWithMorphComp,
			target:    "collider",
			track:     linearTrack("", "morph.thin", 2, 0, 1),
			wantSub:   `collides with component "morph"`,
		},
		{
			name:      "color track on morph property",
			sceneYAML: morphSceneYAML,
			target:    "cube",
			track:     resource.Track{Property: "morph.thin", Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}, {Time: 2, Color: "#000000"}}},
			wantSub:   "numeric keys track",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			csYAML := strings.Replace(morphCutsceneYAML, "target: cube", "target: "+tc.target, 1)
			_, err := newMorphFixture(t, tc.sceneYAML, csYAML, newLinearAnim(2, tc.track))
			if err == nil {
				t.Fatal("NewTimelinePlayer succeeded, want error")
			}
			var fe *cutscene.TimelineFieldError
			if !errors.As(err, &fe) || fe.Field != "tracks[0].clips[0].animation" {
				t.Fatalf("error %v is not a TimelineFieldError at tracks[0].clips[0].animation", err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
		})
	}

	// 2D mode also refuses morph.* collision with a component named "morph" instead of silently writing the component.
	doc2D, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: main
    objects:
      - id: hero
        components:
          morph:
            thin: 0.2
`))
	if err != nil {
		t.Fatal(err)
	}
	cs2D := strings.Replace(morphCutsceneYAML, "target: cube", "target: hero", 1)
	if _, err := cutscene.NewTimelinePlayer(parseCutscene(t, cs2D), cutscene.TimelineTarget{
		Doc: doc2D,
		LoadAnimation: func(string) (*resource.Animation, error) {
			return newLinearAnim(2, linearTrack("hero", "morph.thin", 2, 0, 1)), nil
		},
	}); err == nil || !strings.Contains(err.Error(), `collides with component "morph"`) {
		t.Fatalf("2D morph component collision error = %v, want collision error", err)
	}
}

// TestTimeline3DMorphGolden renders the issue #3194 cutscene on the software GPU at t=0 (authored thin=0, angle=1), at clip end t=2s (thin=1, angle=1), and after the clip ends (t=2.5s, authored weights restored) and compares t=0 and t=2s against testdata/golden/morph_anim_0s.png and morph_anim_2s.png. UPDATE_GOLDEN=1 rewrites the references.
func TestTimeline3DMorphGolden(t *testing.T) {
	const (
		width  = 160
		height = 120
	)
	// Cutscene of length 2s for exact clip-end golden at t=0 and t=2s, plus a 3s cutscene to verify post-clip visual restoration.
	const clipEndCutscene = `version: 2
kind: timeline
length: 2s
tracks:
  - id: cube_morph
    kind: animation
    target: cube
    clips:
      - {start: 0s, duration: 2s, animation: cube_morph.animation.yaml}
`
	anim := newLinearAnim(2, linearTrack("cube", "morph.thin", 2, 0, 1))
	f, err := newMorphFixture(t, morphSceneYAML, clipEndCutscene, anim)
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), f.built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(width, height)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2.6, Y: 2.0, Z: 3.2}, math3d.DegToRad(45), float32(width)/height, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	renderAt := func(tl *cutscene.TimelinePlayer, at time.Duration) *image.RGBA {
		tl.Seek(at)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene @%v: %v", at, err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "cutscene3d.morph.golden",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x1b2028)}},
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
		return img
	}

	img0 := renderAt(f.tl, 0)
	img2 := renderAt(f.tl, 2*time.Second)

	diffPixels := 0
	for i := 0; i < len(img0.Pix); i += 4 {
		if img0.Pix[i] != img2.Pix[i] || img0.Pix[i+1] != img2.Pix[i+1] || img0.Pix[i+2] != img2.Pix[i+2] {
			diffPixels++
		}
	}
	if diffPixels < 200 {
		t.Fatalf("expected t=0 and t=2s renders to differ visibly, only %d pixels differed", diffPixels)
	}

	assertGolden3D(t, gametest.GoldenPath("", "morph_anim_0s"), img0)
	assertGolden3D(t, gametest.GoldenPath("", "morph_anim_2s"), img2)

	// Reset f.tl first so f.built starts from authored weights, then verify that on a 3s cutscene with a [0s, 2s] clip (hold: false), seeking to 2.5s restores the authored weights visually to match t=0.
	f.tl.Reset()
	tlLong, err := cutscene.NewTimelinePlayer(parseCutscene(t, morphCutsceneYAML), cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: f.built, Doc: f.doc},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer long: %v", err)
	}
	_ = renderAt(tlLong, time.Second)
	imgAfter := renderAt(tlLong, 2500*time.Millisecond)
	if !bytes.Equal(img0.Pix, imgAfter.Pix) {
		t.Fatal("rendered frame after clip ended did not match authored t=0 frame")
	}
}

func TestTimeline3DMorphFullAndNoGPUCompute(t *testing.T) {
	const (
		viewW = 160
		viewH = 120
	)
	const clipEndCutscene = `version: 2
kind: timeline
length: 2s
tracks:
  - id: cube_morph
    kind: animation
    target: cube
    clips:
      - {start: 0s, duration: 2s, animation: cube_morph.animation.yaml}
`
	anim := newLinearAnim(2, linearTrack("cube", "morph.thin", 2, 0, 1))
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2.6, Y: 2.0, Z: 3.2}, math3d.DegToRad(45), float32(viewW)/viewH, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	runProfile := func(t *testing.T, name string, extra ...nsgotest.Option) (*image.RGBA, *image.RGBA) {
		t.Helper()
		f, err := newMorphFixture(t, morphSceneYAML, clipEndCutscene, anim)
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		var r *scenemodel.Renderer
		opts := append([]nsgotest.Option{nsgotest.Size(viewW, viewH), nsgotest.ManualFrames()}, extra...)
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				TestID:      "cutscene-morph-view",
				Style:       core.Style{Width: core.Pt(viewW), Height: core.Pt(viewH)},
				DepthFormat: gpu.FormatDepth24Plus,
				OnReady: func(dev *gpu.Device) {
					var err error
					r, err = scenemodel.NewRenderer(cx, dev, f.built, scenemodel.RendererOptions{
						Label:       "cutscene-morph-" + name,
						DepthFormat: gpu.FormatDepth24Plus,
					})
					if err != nil {
						t.Errorf("NewRenderer: %v", err)
					}
				},
				OnFrame: func(frame *gpu.Frame) {
					if r == nil {
						return
					}
					fw, fh := frame.Size()
					r.SetViewport(float32(fw), float32(fh))
					if _, err := r.PrepareScene(cam); err != nil {
						t.Errorf("PrepareScene: %v", err)
						return
					}
					pass := frame.BeginRenderPass(gpu.RenderPassDesc{
						Label:            "cutscene-morph-pass",
						ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x1b2028)}},
						DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
					})
					r.Draw(pass)
					pass.End()
					frame.Submit()
				},
			})
		}, opts...)

		f.tl.Seek(0)
		app.Advance(16 * time.Millisecond)
		frame0, err := app.GPUReadPixels("id:cutscene-morph-view")
		if err != nil {
			t.Fatalf("GPUReadPixels t=0: %v", err)
		}

		f.tl.Seek(2 * time.Second)
		app.Advance(16 * time.Millisecond)
		frame2, err := app.GPUReadPixels("id:cutscene-morph-view")
		if err != nil {
			t.Fatalf("GPUReadPixels t=2s: %v", err)
		}

		if bytes.Equal(frame0.Pix, frame2.Pix) {
			t.Fatalf("profile %s: Seek(2s) did not change rendered frame", name)
		}
		return frame0, frame2
	}

	full0, full2 := runProfile(t, "full")
	noComp0, noComp2 := runProfile(t, "no-gpu-compute", nsgotest.NoGPUCompute())

	if !bytes.Equal(full0.Pix, noComp0.Pix) {
		t.Fatal("t=0 frame differed between full and NoGPUCompute profiles")
	}
	if !bytes.Equal(full2.Pix, noComp2.Pix) {
		t.Fatal("t=2s frame differed between full and NoGPUCompute profiles")
	}
}

func TestTimeline3DMorphAdditiveAndSeekStepDeterminism(t *testing.T) {
	const addYAML = `version: 2
kind: timeline
length: 2s
tracks:
  - id: morphAdd
    kind: animation
    target: cube
    clips:
      - {start: 0s, duration: 2s, blend: add, animation: morph_add.animation.yaml}
`
	anim := newLinearAnim(2, linearTrack("cube", "morph.thin", 2, 0.2, 0.6))

	// Base authored weights are thin=0.0, angle=1.0; additive adds 0.2 -> 0.6 on thin.
	fSeek, err := newMorphFixture(t, morphSceneYAML, addYAML, anim)
	if err != nil {
		t.Fatalf("newMorphFixture(seek): %v", err)
	}
	fStep, err := newMorphFixture(t, morphSceneYAML, addYAML, anim)
	if err != nil {
		t.Fatalf("newMorphFixture(step): %v", err)
	}

	fSeek.tl.Seek(1 * time.Second)
	fStep.tl.Play()
	for range 10 {
		fStep.tl.Update(100 * time.Millisecond)
	}

	gotSeek := fSeek.built.Drawables[0].MorphWeights()
	gotStep := fStep.built.Drawables[0].MorphWeights()
	if !slices.Equal(gotSeek, gotStep) {
		t.Fatalf("Seek vs Update weights mismatch: seek=%v step=%v", gotSeek, gotStep)
	}
	if !(math.Abs(float64(gotSeek[0]-0.4)) <= 1e-4) || !(math.Abs(float64(gotSeek[1]-1.0)) <= 1e-4) {
		t.Fatalf("additive morph weights @1s = %v, want [0.4 1.0]", gotSeek)
	}
}
