package cutscene_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Exact repro scene, material, animation and cutscene from issue #3225.
const materialReproSceneYAML = `version: 4
name: Glow
layers:
  - name: main
    objects:
      - id: cam
        posZ: 3
        camera: {fov: 40, current: true}
      - id: sun
        "y": 3
        rotX: -0.9
        light: {kind: directional}
      - id: box
        mesh: box
        material: materials/grey.material.yaml
`

const greyMaterialYAML = `type: material
version: 1
name: Grey
baseColor: '#808080'
roughness: 0.6
`

const materialReproAnimYAML = `type: animation
version: 1
length: 2
tracks:
  - property: material.emissive
    colors: [{time: 0, color: '#000000'}, {time: 2, color: '#ff6020'}]
  - property: material.metallic
    keys: [{time: 0, value: 0}, {time: 2, value: 1}]
  - property: alpha
    keys: [{time: 0, value: 1}, {time: 2, value: 0.3}]
`

const materialReproCutsceneYAML = `version: 2
kind: timeline
scene: box.scene.yaml
length: 2s
tracks:
  - id: glow
    kind: animation
    target: box
    clips:
      - {start: 0s, duration: 2s, animation: glow.animation.yaml, hold: true}
`

type materialTestFixture struct {
	tl    *cutscene.TimelinePlayer
	built *scenemodel.Built
	doc   *sceneformat.SceneDoc
}

func (f materialTestFixture) parts(id string) []*scenemodel.Part {
	var out []*scenemodel.Part
	for _, d := range f.built.Drawables {
		if d.Object == id {
			for i := range d.Parts {
				out = append(out, &d.Parts[i])
			}
		}
	}
	return out
}

func parseAnimYAML(t *testing.T, yamlText string) *resource.Animation {
	t.Helper()
	anim, err := resource.ParseAs[*resource.Animation]([]byte(yamlText))
	if err != nil {
		t.Fatalf("parse animation: %v", err)
	}
	return anim
}

func buildMaterialFixture(t *testing.T, sceneYAML, cutsceneYAML string, files fstest.MapFS, anim *resource.Animation) (materialTestFixture, error) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(files))
	if err != nil {
		t.Fatalf("build scene: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, cutsceneYAML), cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: built, Doc: doc},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	return materialTestFixture{tl: tl, built: built, doc: doc}, err
}

func mustMaterialFixture(t *testing.T, sceneYAML, cutsceneYAML string, files fstest.MapFS, anim *resource.Animation) materialTestFixture {
	t.Helper()
	f, err := buildMaterialFixture(t, sceneYAML, cutsceneYAML, files, anim)
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	return f
}

func renderFrame3D(t *testing.T, r *scenemodel.Renderer, sr *gpu.SoftwareRenderer, cam *scene3d.Camera, clearColor core.Color) *image.RGBA {
	t.Helper()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "cutscene3d.material.test",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: clearColor}},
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

func srgbVec3(r, g, b uint8) math3d.Vec3 {
	return math3d.Vec3{
		X: render3d.SRGBToLinearChannel(float32(r) / 255),
		Y: render3d.SRGBToLinearChannel(float32(g) / 255),
		Z: render3d.SRGBToLinearChannel(float32(b) / 255),
	}
}

type spriteAtlasResolver2D struct {
	atlas *sprite.Atlas
}

func (r spriteAtlasResolver2D) Atlas(string) (*sprite.Atlas, error) { return r.atlas, nil }

func TestTimeline2DColorTracksTintAndComponent(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 1,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:     "torch",
				Sprite: &sceneformat.SpriteRef{Atlas: "props", Frame: "torch"},
				Components: map[string]any{
					"glow": map[string]any{"color": "#ffffff"},
				},
			}},
		}},
	}
	built, err := sceneformat.Build(doc, spriteAtlasResolver2D{
		atlas: &sprite.Atlas{
			Image:  core.ImageSource{URI: "asset:props.png"},
			Frames: map[string]sprite.Frame{"torch": {Name: "torch", W: 16, H: 16, Width: 16, Height: 16}},
		},
	})
	if err != nil {
		t.Fatalf("sceneformat.Build: %v", err)
	}
	anim := parseAnimYAML(t, `type: animation
version: 1
length: 2
tracks:
  - property: tint
    colors: [{time: 0, color: '#ff8040'}, {time: 2, color: '#4080ff80'}]
  - property: glow.color
    colors: [{time: 0, color: '#000000'}, {time: 2, color: '#ff0000'}]
`)
	cs := parseCutscene(t, `version: 2
kind: timeline
length: 3s
tracks:
  - id: flicker
    kind: animation
    target: torch
    clips:
      - {start: 0s, duration: 2s, easeIn: 1s, easing: linear, animation: flicker.animation.yaml}
`)
	tl, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene:         built,
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	bo := built.Object("torch")
	if bo.Doc.Tint != "" || bo.Sprite.Tint != 0 {
		t.Fatalf("initial tint = doc %q sprite %#08x, want empty / 0", bo.Doc.Tint, uint32(bo.Sprite.Tint))
	}

	// At t = 1s (easeIn finished, weight = 1), tint is midway between #ff8040 and #4080ff80.
	tl.Seek(time.Second)
	wantMidTint := animclip.FormatColor(anim.Tracks[0].EvalColor(1))
	if bo.Doc.Tint != wantMidTint {
		t.Fatalf("doc.Tint @1s = %q, want %q", bo.Doc.Tint, wantMidTint)
	}
	parsedMid, err := core.ParseColor(wantMidTint)
	if err != nil {
		t.Fatalf("ParseColor(%q): %v", wantMidTint, err)
	}
	if bo.Sprite.Tint != (parsedMid | 0xff) {
		t.Fatalf("sprite.Tint @1s = %#08x, want %#08x", uint32(bo.Sprite.Tint), uint32(parsedMid|0xff))
	}
	wantMidAlpha := float32(parsedMid&0xff) / 255
	if !near32(bo.Sprite.Alpha, wantMidAlpha, 1e-4) {
		t.Fatalf("sprite.Alpha @1s = %v, want %v", bo.Sprite.Alpha, wantMidAlpha)
	}
	wantGlowMid := animclip.FormatColor(anim.Tracks[1].EvalColor(1))
	if got := bo.Doc.Components["glow"].(map[string]any)["color"]; got != wantGlowMid {
		t.Fatalf("glow.color @1s = %v, want %q", got, wantGlowMid)
	}

	// At t = 0.5s (easeIn weight = 0.5), tint blends from untinted white toward the clip's sampled color in linear RGBA.
	tl.Seek(500 * time.Millisecond)
	if bo.Doc.Tint == "" || bo.Doc.Tint == wantMidTint {
		t.Fatalf("doc.Tint @0.5s = %q, want a partially blended tint", bo.Doc.Tint)
	}
	if bo.Sprite.Tint == 0 {
		t.Fatal("sprite.Tint @0.5s = 0, want blended tint on built sprite")
	}

	// After the non-held clip ends at 2.5s, both tint and glow.color are restored.
	tl.Seek(2500 * time.Millisecond)
	if bo.Doc.Tint != "" {
		t.Fatalf("doc.Tint @2.5s = %q, want empty (restored)", bo.Doc.Tint)
	}
	if bo.Sprite.Tint != 0 {
		t.Fatalf("sprite.Tint @2.5s = %#08x, want 0 (restored untinted)", uint32(bo.Sprite.Tint))
	}
	if !near32(bo.Sprite.Alpha, 1, 1e-4) {
		t.Fatalf("sprite.Alpha @2.5s = %v, want 1", bo.Sprite.Alpha)
	}
	if got := bo.Doc.Components["glow"].(map[string]any)["color"]; got != "#ffffff" {
		t.Fatalf("glow.color @2.5s = %v, want #ffffff", got)
	}

	// Reset after a mid-clip Seek also restores tint and component color.
	tl.Seek(1500 * time.Millisecond)
	tl.Reset()
	if bo.Doc.Tint != "" || bo.Sprite.Tint != 0 || !near32(bo.Sprite.Alpha, 1, 1e-4) {
		t.Fatalf("after Reset: doc.Tint=%q sprite.Tint=%#08x sprite.Alpha=%v", bo.Doc.Tint, uint32(bo.Sprite.Tint), bo.Sprite.Alpha)
	}
	if got := bo.Doc.Components["glow"].(map[string]any)["color"]; got != "#ffffff" {
		t.Fatalf("glow.color after Reset = %v, want #ffffff", got)
	}
}

func TestTimeline3DMaterialReproSeekAndRestore(t *testing.T) {
	files := fstest.MapFS{"materials/grey.material.yaml": {Data: []byte(greyMaterialYAML)}}
	anim := parseAnimYAML(t, materialReproAnimYAML)
	f := mustMaterialFixture(t, materialReproSceneYAML, materialReproCutsceneYAML, files, anim)
	parts := f.parts("box")
	if len(parts) == 0 {
		t.Fatal("box has no built parts")
	}
	initial := make([]scenemodel.Material, len(parts))
	for i, p := range parts {
		initial[i] = p.Material
	}

	// Seek to t = 1s: halfway through emissive, metallic, and alpha.
	f.tl.Seek(time.Second)
	midEmissiveColor := anim.Tracks[0].EvalColor(1)
	mr, mg, mb, _ := midEmissiveColor.Components()
	wantMidEmissive := math3d.Vec3{
		X: render3d.SRGBToLinearChannel(float32(mr)),
		Y: render3d.SRGBToLinearChannel(float32(mg)),
		Z: render3d.SRGBToLinearChannel(float32(mb)),
	}
	for i, p := range parts {
		assertVec3Near(t, fmt.Sprintf("part[%d] Emissive @1s", i), p.Material.Emissive, wantMidEmissive, 1e-4)
		if !near32(p.Material.Metallic, 0.5, 1e-4) {
			t.Fatalf("part[%d] Metallic @1s = %v, want 0.5", i, p.Material.Metallic)
		}
		if !near32(p.Material.BaseColor.W, 0.65, 1e-4) {
			t.Fatalf("part[%d] BaseColor.W @1s = %v, want 0.65", i, p.Material.BaseColor.W)
		}
		if p.Material.AlphaMode != render3d.AlphaBlend {
			t.Fatalf("part[%d] AlphaMode @1s = %v, want AlphaBlend", i, p.Material.AlphaMode)
		}
		if p.Material.Roughness != initial[i].Roughness {
			t.Fatalf("part[%d] Roughness @1s = %v, want unchanged %v", i, p.Material.Roughness, initial[i].Roughness)
		}
	}

	// Seek to t = 2s: end keys.
	f.tl.Seek(2 * time.Second)
	wantEndEmissive := srgbVec3(0xff, 0x60, 0x20)
	for i, p := range parts {
		assertVec3Near(t, fmt.Sprintf("part[%d] Emissive @2s", i), p.Material.Emissive, wantEndEmissive, 1e-4)
		if !near32(p.Material.Metallic, 1, 1e-4) {
			t.Fatalf("part[%d] Metallic @2s = %v, want 1", i, p.Material.Metallic)
		}
		if !near32(p.Material.BaseColor.W, 0.3, 1e-4) {
			t.Fatalf("part[%d] BaseColor.W @2s = %v, want 0.3", i, p.Material.BaseColor.W)
		}
		if p.Material.AlphaMode != render3d.AlphaBlend {
			t.Fatalf("part[%d] AlphaMode @2s = %v, want AlphaBlend", i, p.Material.AlphaMode)
		}
	}

	// Seek back to 0 restores the built material exactly.
	f.tl.Seek(0)
	for i, p := range parts {
		if p.Material != initial[i] {
			t.Fatalf("part[%d] Material @0s = %+v, want exact initial %+v", i, p.Material, initial[i])
		}
	}

	// Reset also restores exact built material.
	f.tl.Seek(2 * time.Second)
	f.tl.Reset()
	for i, p := range parts {
		if p.Material != initial[i] {
			t.Fatalf("part[%d] Material after Reset = %+v, want exact initial %+v", i, p.Material, initial[i])
		}
	}
}

func TestTimeline3DMaterialAllPropertiesEaseAndBlendRendering(t *testing.T) {
	files := fstest.MapFS{"materials/grey.material.yaml": {Data: []byte(greyMaterialYAML)}}
	anim := parseAnimYAML(t, `type: animation
version: 1
length: 2
tracks:
  - property: material.baseColor
    colors: [{time: 0, color: '#ff0000'}, {time: 2, color: '#ff0000'}]
  - property: material.opacity
    keys: [{time: 0, value: 0.4}, {time: 2, value: 0.4}]
  - property: material.metallic
    keys: [{time: 0, value: 0.8}, {time: 2, value: 0.8}]
  - property: material.roughness
    keys: [{time: 0, value: 0.2}, {time: 2, value: 0.2}]
  - property: material.emissive
    colors: [{time: 0, color: '#00ff00'}, {time: 2, color: '#00ff00'}]
  - property: material.emissiveStrength
    keys: [{time: 0, value: 3}, {time: 2, value: 3}]
`)
	const csYAML = `version: 2
kind: timeline
length: 3s
tracks:
  - id: surface
    kind: animation
    target: box
    clips:
      - {start: 0s, duration: 2s, easeIn: 1s, easeOut: 1s, easing: linear, animation: surface.animation.yaml}
`
	f := mustMaterialFixture(t, materialReproSceneYAML, csYAML, files, anim)
	part := f.parts("box")[0]
	initial := part.Material

	// At t = 0.5s (easeIn weight = 0.5): every material field is blended halfway from initial toward target.
	f.tl.Seek(500 * time.Millisecond)
	wantBaseHalf := initial.BaseColor.XYZ().Lerp(math3d.Vec3{X: 1, Y: 0, Z: 0}, 0.5)
	assertVec3Near(t, "BaseColor @0.5s", part.Material.BaseColor.XYZ(), wantBaseHalf, 1e-4)
	if !near32(part.Material.BaseColor.W, 0.7, 1e-4) {
		t.Fatalf("BaseColor.W @0.5s = %v, want 0.7 (halfway from 1.0 to 0.4)", part.Material.BaseColor.W)
	}
	if part.Material.AlphaMode != render3d.AlphaBlend {
		t.Fatalf("AlphaMode @0.5s = %v, want AlphaBlend", part.Material.AlphaMode)
	}
	if !near32(part.Material.Metallic, 0.4, 1e-4) {
		t.Fatalf("Metallic @0.5s = %v, want 0.4", part.Material.Metallic)
	}
	if !near32(part.Material.Roughness, 0.4, 1e-4) {
		t.Fatalf("Roughness @0.5s = %v, want 0.4 (halfway from 0.6 to 0.2)", part.Material.Roughness)
	}
	// emissiveRGB halfway (0 -> (0,1,0)) = (0,0.5,0); emissiveStrength halfway (1 -> 3) = 2 -> (0,1,0).
	assertVec3Near(t, "Emissive @0.5s", part.Material.Emissive, math3d.Vec3{X: 0, Y: 1, Z: 0}, 1e-4)

	// At t = 1s (full weight = 1): exact target values including emissiveStrength = 3.
	f.tl.Seek(time.Second)
	assertVec3Near(t, "BaseColor @1s", part.Material.BaseColor.XYZ(), math3d.Vec3{X: 1, Y: 0, Z: 0}, 1e-4)
	if !near32(part.Material.BaseColor.W, 0.4, 1e-4) || part.Material.AlphaMode != render3d.AlphaBlend {
		t.Fatalf("opacity @1s = %v (%v), want 0.4 (AlphaBlend)", part.Material.BaseColor.W, part.Material.AlphaMode)
	}
	assertVec3Near(t, "Emissive @1s", part.Material.Emissive, math3d.Vec3{X: 0, Y: 3, Z: 0}, 1e-4)

	// At t = 1.5s (easeOut weight = 0.5): symmetric with t = 0.5s.
	f.tl.Seek(1500 * time.Millisecond)
	if !near32(part.Material.BaseColor.W, 0.7, 1e-4) || !near32(part.Material.Metallic, 0.4, 1e-4) {
		t.Fatalf("easeOut @1.5s: W=%v Metallic=%v, want 0.7 and 0.4", part.Material.BaseColor.W, part.Material.Metallic)
	}

	// After the clip ends at 2.5s: restored to opaque built material.
	f.tl.Seek(2500 * time.Millisecond)
	if part.Material != initial {
		t.Fatalf("Material @2.5s = %+v, want initial %+v", part.Material, initial)
	}

	// Render check: verify opaque box hides bright blue background, fades to blended at t=1s, and returns to opaque at t=2.5s.
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), f.built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(w, h)
	cam, _ := f.built.ActiveCamera(float32(w) / float32(h))
	bg := core.RGB(0x0040ff)

	f.tl.Seek(0)
	imgOpaque := renderFrame3D(t, r, sr, cam, bg)
	cOpaque := imgOpaque.RGBAAt(w/2, h/2)

	f.tl.Seek(time.Second)
	imgBlend := renderFrame3D(t, r, sr, cam, bg)
	cBlend := imgBlend.RGBAAt(w/2, h/2)

	f.tl.Seek(2500 * time.Millisecond)
	imgRestored := renderFrame3D(t, r, sr, cam, bg)

	// Blended center pixel must show the blue background bleeding through (higher B than opaque grey).
	if cBlend.B <= cOpaque.B+20 {
		t.Fatalf("blended center pixel %v did not blend over blue background compared to opaque %v", cBlend, cOpaque)
	}
	if !bytes.Equal(imgOpaque.Pix, imgRestored.Pix) {
		t.Fatal("restored frame after non-held opacity clip does not match initial opaque render pixel-for-pixel")
	}
}

func TestTimeline3DMaterialSharedFileIsolation(t *testing.T) {
	const twoBoxSceneYAML = `version: 4
name: SharedMat
layers:
  - name: main
    objects:
      - id: cam
        posZ: 4
        camera: {fov: 45, current: true}
      - id: sun
        "y": 3
        rotX: -0.9
        light: {kind: directional}
      - id: box_a
        x: -1.1
        mesh: box
        material: materials/grey.material.yaml
      - id: box_b
        x: 1.1
        mesh: box
        material: materials/grey.material.yaml
`
	const twoBoxCutsceneYAML = `version: 2
kind: timeline
length: 2s
tracks:
  - id: glow_a
    kind: animation
    target: box_a
    clips:
      - {start: 0s, duration: 2s, animation: glow.animation.yaml, hold: true}
`
	files := fstest.MapFS{"materials/grey.material.yaml": {Data: []byte(greyMaterialYAML)}}
	anim := parseAnimYAML(t, materialReproAnimYAML)
	f := mustMaterialFixture(t, twoBoxSceneYAML, twoBoxCutsceneYAML, files, anim)

	partA := f.parts("box_a")[0]
	partB := f.parts("box_b")[0]
	if partA.MaterialID != partB.MaterialID {
		t.Fatalf("expected shared MaterialID, got box_a=%d box_b=%d", partA.MaterialID, partB.MaterialID)
	}
	initB := partB.Material

	const w, h = 128, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), f.built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(w, h)
	cam, _ := f.built.ActiveCamera(float32(w) / float32(h))

	f.tl.Seek(0)
	img0 := renderFrame3D(t, r, sr, cam, core.RGB(0x101820))

	f.tl.Seek(2 * time.Second)
	if partB.Material != initB {
		t.Fatalf("box_b Part.Material mutated when only box_a animated: got %+v, want %+v", partB.Material, initB)
	}
	if partA.Material == initB {
		t.Fatal("box_a Part.Material did not change at t=2s")
	}
	img2 := renderFrame3D(t, r, sr, cam, core.RGB(0x101820))

	// Right half of the image (box_b) must be pixel-identical; left half (box_a) must differ.
	rightDiffs := 0
	leftDiffs := 0
	for y := range h {
		for x := range w {
			p0, p2 := img0.RGBAAt(x, y), img2.RGBAAt(x, y)
			if p0 != p2 {
				if x >= w/2 {
					rightDiffs++
				} else {
					leftDiffs++
				}
			}
		}
	}
	if rightDiffs != 0 {
		t.Fatalf("box_b (right half) had %d changed pixels, want 0", rightDiffs)
	}
	if leftDiffs < 50 {
		t.Fatalf("box_a (left half) had only %d changed pixels, expected visible animation", leftDiffs)
	}
}

func TestTimeline3DMaterialLightmappedParts(t *testing.T) {
	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}
	}
	rgbmImg, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, rgbmImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	boxMesh, err := scenemodel.PrimitiveMesh("box")
	if err != nil {
		t.Fatalf("PrimitiveMesh(box): %v", err)
	}
	uv2Bin, err := render3d.EncodeUV2Buffer(boxMesh.UVs)
	if err != nil {
		t.Fatalf("EncodeUV2Buffer: %v", err)
	}

	const lmSceneYAML = `version: 4
name: LightmappedMat
layers:
  - name: main
    objects:
      - id: cam
        posZ: 4
        camera: {fov: 45, current: true}
      - id: sun
        "y": 3
        rotX: -0.9
        light: {kind: directional, intensity: 1}
      - id: lm_a
        x: -1.1
        mesh: box
        material: materials/grey.material.yaml
        lightmap: {static: true}
      - id: lm_b
        x: 1.1
        mesh: box
        material: materials/grey.material.yaml
        lightmap: {static: true}
`
	doc, err := sceneformat.Parse([]byte(lmSceneYAML))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	uv2Doc := render3d.LightmapUV2Doc{
		Source:      render3d.LightmapUV2Bin,
		Buffer:      "scenes/lm_uv2.bin",
		ByteOffset:  0,
		VertexCount: len(boxMesh.UVs),
	}
	sidecar := &render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases: []render3d.LightmapAtlasDoc{{
			ID:           "atlas0",
			Path:         "scenes/lm.lightmap_0.png",
			Width:        lmSize,
			Height:       lmSize,
			Encoding:     "rgbm",
			RGBMMaxRange: 8,
		}},
		Objects: []render3d.LightmapObjectDoc{
			{Object: "lm_a", Atlas: "atlas0", Scale: render3d.LightmapVec2{1, 1}, Offset: render3d.LightmapVec2{0, 0}, Intensity: 1, UV2: uv2Doc},
			{Object: "lm_b", Atlas: "atlas0", Scale: render3d.LightmapVec2{1, 1}, Offset: render3d.LightmapVec2{0, 0}, Intensity: 1, UV2: uv2Doc},
		},
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(sidecar)
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}
	files := fstest.MapFS{
		"materials/grey.material.yaml": {Data: []byte(greyMaterialYAML)},
		"scenes/lm.lightmaps.yaml":     {Data: sidecarYAML},
		"scenes/lm.lightmap_0.png":     {Data: pngBuf.Bytes()},
		"scenes/lm_uv2.bin":            {Data: uv2Bin},
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(files), scenemodel.BuildOptions{
		ScenePath: "scenes/lm.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	var partA, partB *scenemodel.Part
	for _, d := range built.Drawables {
		if d.Object == "lm_a" {
			partA = &d.Parts[0]
		}
		if d.Object == "lm_b" {
			partB = &d.Parts[0]
		}
	}
	if partA == nil || partB == nil || partA.Lightmap == nil || partB.Lightmap == nil {
		t.Fatal("expected both lm_a and lm_b to carry baked lightmaps")
	}
	if partA.MaterialID != partB.MaterialID {
		t.Fatalf("expected lm_a and lm_b to share MaterialID, got %d vs %d", partA.MaterialID, partB.MaterialID)
	}

	anim := parseAnimYAML(t, materialReproAnimYAML)
	cs := parseCutscene(t, `version: 2
kind: timeline
length: 2s
tracks:
  - id: glow_lm
    kind: animation
    target: lm_a
    clips:
      - {start: 0s, duration: 2s, animation: glow.animation.yaml, hold: true}
`)
	tl, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: built, Doc: doc},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	const w, h = 128, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(w, h)
	cam, _ := built.ActiveCamera(float32(w) / float32(h))
	bg := core.RGB(0x081830)

	tl.Seek(0)
	img0 := renderFrame3D(t, r, sr, cam, bg)

	tl.Seek(2 * time.Second)
	img2 := renderFrame3D(t, r, sr, cam, bg)

	tl.Seek(0)
	imgBack := renderFrame3D(t, r, sr, cam, bg)

	rightDiffs, leftDiffs := 0, 0
	for y := range h {
		for x := range w {
			p0, p2 := img0.RGBAAt(x, y), img2.RGBAAt(x, y)
			if p0 != p2 {
				if x >= w/2 {
					rightDiffs++
				} else {
					leftDiffs++
				}
			}
		}
	}
	if rightDiffs != 0 {
		t.Fatalf("lightmapped sibling lm_b (right half) had %d changed pixels, want 0", rightDiffs)
	}
	if leftDiffs < 50 {
		t.Fatalf("lightmapped animated lm_a (left half) had only %d changed pixels, expected visible emissive/alpha change", leftDiffs)
	}
	if !bytes.Equal(img0.Pix, imgBack.Pix) {
		t.Fatal("lightmapped scene after Seek(0) does not match initial render pixel-for-pixel")
	}
}

func TestTimeline3DMaterialTracksRefusedAtLoad(t *testing.T) {
	files := fstest.MapFS{"materials/grey.material.yaml": {Data: []byte(greyMaterialYAML)}}
	cases := []struct {
		name  string
		track resource.Track
		want  string
	}{
		{"unknown material property", linearTrack("", "material.unknown", 2, 0, 1), "unknown material property"},
		{"numeric keys on material.baseColor", linearTrack("", animclip.PropertyMaterialBaseColor, 2, 0, 1), "colors track"},
		{"numeric keys on material.emissive", linearTrack("", animclip.PropertyMaterialEmissive, 2, 0, 1), "colors track"},
		{"color keys on material.metallic", resource.Track{Property: animclip.PropertyMaterialMetallic, Colors: []resource.ColorKey{{Time: 0, Color: "#ffffff"}}}, "numeric keys track"},
		{"opacity above 1", linearTrack("", animclip.PropertyMaterialOpacity, 2, 0, 1.5), "maximum"},
		{"emissiveStrength below 0", linearTrack("", animclip.PropertyMaterialEmissiveStrength, 2, -0.5, 1), "minimum"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildMaterialFixture(t, materialReproSceneYAML, materialReproCutsceneYAML, files, newLinearAnim(2, tc.track))
			if err == nil {
				t.Fatal("NewTimelinePlayer succeeded, want an error")
			}
			var fe *cutscene.TimelineFieldError
			if !errors.As(err, &fe) || fe.Field != "tracks[0].clips[0].animation" {
				t.Fatalf("error %v is not a TimelineFieldError at tracks[0].clips[0].animation", err)
			}
			for _, sub := range []string{"glow.animation.yaml", tc.track.Property, tc.want} {
				if !strings.Contains(err.Error(), sub) {
					t.Fatalf("error %q does not mention %q", err, sub)
				}
			}
		})
	}
}

// TestTimeline3DMaterialTracksRefusedWithoutParts checks that a material track the player could not apply is refused at load instead of being accepted and dropped: on a 3D object without built mesh parts (the repro scene's camera and light) and on an object of a 2D scene.
func TestTimeline3DMaterialTracksRefusedWithoutParts(t *testing.T) {
	files := fstest.MapFS{"materials/grey.material.yaml": {Data: []byte(greyMaterialYAML)}}
	checkErr := func(t *testing.T, err error, want string) {
		t.Helper()
		if err == nil {
			t.Fatal("NewTimelinePlayer succeeded, want an error")
		}
		var fe *cutscene.TimelineFieldError
		if !errors.As(err, &fe) || fe.Field != "tracks[0].clips[0].animation" {
			t.Fatalf("error %v is not a TimelineFieldError at tracks[0].clips[0].animation", err)
		}
		for _, sub := range []string{"glow.animation.yaml", animclip.PropertyMaterialMetallic, want} {
			if !strings.Contains(err.Error(), sub) {
				t.Fatalf("error %q does not mention %q", err, sub)
			}
		}
	}
	anim := newLinearAnim(2, linearTrack("", animclip.PropertyMaterialMetallic, 2, 0, 1))
	for _, target := range []string{"cam", "sun"} {
		t.Run("3D "+target, func(t *testing.T) {
			cutsceneYAML := strings.Replace(materialReproCutsceneYAML, "target: box", "target: "+target, 1)
			_, err := buildMaterialFixture(t, materialReproSceneYAML, cutsceneYAML, files, anim)
			checkErr(t, err, "no built mesh parts")
		})
	}
	t.Run("2D scene", func(t *testing.T) {
		cutsceneYAML := strings.Replace(materialReproCutsceneYAML, "target: box", "target: cart", 1)
		_, err := cutscene.NewTimelinePlayer(parseCutscene(t, cutsceneYAML), cutscene.TimelineTarget{
			Doc:           &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Name: "Flat", Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "cart", Y: 1}}}}},
			LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
		})
		checkErr(t, err, "2D scene")
	})
}

// TestTimeline3DMaterialAnimatesLODLevelMaterials checks that a material track blends into a coarser LOD level's own material (scenemodel.PartLOD.Material), such as a billboard card's, as it does into the part's, and that seeking back restores it (#4076).
func TestTimeline3DMaterialAnimatesLODLevelMaterials(t *testing.T) {
	files := fstest.MapFS{"materials/grey.material.yaml": {Data: []byte(greyMaterialYAML)}}
	doc, err := sceneformat.Parse([]byte(materialReproSceneYAML))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(files))
	if err != nil {
		t.Fatalf("build scene: %v", err)
	}
	parts := materialTestFixture{built: built}.parts("box")
	if len(parts) != 1 {
		t.Fatalf("box has %d parts, want 1", len(parts))
	}
	part := parts[0]
	card := part.Material
	card.BaseColor = math3d.Vec4{X: 0.1, Y: 0.2, Z: 0.9, W: 1}
	initialCard := card
	part.LODs = []scenemodel.PartLOD{
		{Mesh: part.Mesh, MeshID: part.MeshID, MaxDistance: 10},
		{Mesh: part.Mesh, MeshID: part.MeshID, Material: &card, MaterialID: part.MaterialID + 1},
	}
	anim := parseAnimYAML(t, materialReproAnimYAML)
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, materialReproCutsceneYAML), cutscene.TimelineTarget{
		Scene3D:       &cutscene.Scene3DTarget{Built: built, Doc: doc},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	tl.Seek(2 * time.Second)
	assertVec3Near(t, "card Emissive @2s", card.Emissive, srgbVec3(0xff, 0x60, 0x20), 1e-4)
	if !near32(card.Metallic, 1, 1e-4) || !near32(card.BaseColor.W, 0.3, 1e-4) || card.AlphaMode != render3d.AlphaBlend {
		t.Fatalf("card @2s: Metallic %v, BaseColor.W %v, AlphaMode %v; want 1, 0.3 and AlphaBlend", card.Metallic, card.BaseColor.W, card.AlphaMode)
	}
	assertVec3Near(t, "card BaseColor @2s", card.BaseColor.XYZ(), initialCard.BaseColor.XYZ(), 1e-6)
	if !near32(part.Material.BaseColor.W, 0.3, 1e-4) {
		t.Fatalf("part BaseColor.W @2s = %v, want 0.3", part.Material.BaseColor.W)
	}

	tl.Seek(0)
	if card != initialCard {
		t.Fatalf("card @0s = %+v, want exact initial %+v", card, initialCard)
	}
}

// TestTimeline3DMaterialAdditiveOffsets checks that an additive clip adds its numeric material and alpha keys to the built values, accepts offsets outside the replace range, clamps the sums, and restores the built material.
func TestTimeline3DMaterialAdditiveOffsets(t *testing.T) {
	files := fstest.MapFS{"materials/grey.material.yaml": {Data: []byte(greyMaterialYAML)}}
	anim := parseAnimYAML(t, `type: animation
version: 1
length: 1
tracks:
  - property: material.roughness
    keys: [{time: 0, value: -0.2}, {time: 1, value: -0.2}]
  - property: material.metallic
    keys: [{time: 0, value: 1.5}, {time: 1, value: 1.5}]
  - property: alpha
    keys: [{time: 0, value: -0.25}, {time: 1, value: -0.25}]
`)
	cutsceneYAML := strings.Replace(materialReproCutsceneYAML, "hold: true}", "hold: true, blend: add}", 1)
	f := mustMaterialFixture(t, materialReproSceneYAML, cutsceneYAML, files, anim)
	parts := f.parts("box")
	if len(parts) == 0 {
		t.Fatal("box has no built parts")
	}
	initial := make([]scenemodel.Material, len(parts))
	for i, p := range parts {
		initial[i] = p.Material
	}
	f.tl.Seek(time.Second)
	for i, p := range parts {
		if want := initial[i].Roughness - 0.2; !near32(p.Material.Roughness, want, 1e-4) {
			t.Fatalf("part[%d] Roughness = %v, want %v", i, p.Material.Roughness, want)
		}
		if p.Material.Metallic != 1 {
			t.Fatalf("part[%d] Metallic = %v, want clamped 1", i, p.Material.Metallic)
		}
		if want := initial[i].BaseColor.W * 0.75; !near32(p.Material.BaseColor.W, want, 1e-4) {
			t.Fatalf("part[%d] BaseColor.W = %v, want %v", i, p.Material.BaseColor.W, want)
		}
		if p.Material.AlphaMode != render3d.AlphaBlend {
			t.Fatalf("part[%d] AlphaMode = %v, want AlphaBlend", i, p.Material.AlphaMode)
		}
	}
	f.tl.Reset()
	for i, p := range parts {
		if p.Material != initial[i] {
			t.Fatalf("part[%d] Material after Reset = %+v, want exact initial %+v", i, p.Material, initial[i])
		}
	}
}

// TestTimeline3DMaterialGolden renders the issue #3225 repro scene through scenemodel.Renderer on the software GPU at 0s (opaque grey), 1s (mid glow, metallic and fade) and 2s (orange glow, full metallic and 0.3 alpha), checks exact determinism across repeated runs, and compares each frame with testdata/golden/material_anim_<t>s.png. UPDATE_GOLDEN=1 rewrites the references.
func TestTimeline3DMaterialGolden(t *testing.T) {
	const (
		width  = 160
		height = 100
	)
	files := fstest.MapFS{"materials/grey.material.yaml": {Data: []byte(greyMaterialYAML)}}
	anim := parseAnimYAML(t, materialReproAnimYAML)
	f := mustMaterialFixture(t, materialReproSceneYAML, materialReproCutsceneYAML, files, anim)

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

	times := []time.Duration{0, time.Second, 2 * time.Second}
	firstPass := make([]*image.RGBA, len(times))
	bg := core.RGB(0x182436)
	for i, at := range times {
		f.tl.Seek(at)
		firstPass[i] = renderFrame3D(t, r, sr, cam, bg)
		assertGolden3D(t, gametest.GoldenPath("", fmt.Sprintf("material_anim_%ds", int(at.Seconds()))), firstPass[i])
	}

	// The three timestamps must render distinct frames (grey opaque -> mid glow/fade -> orange glow/fade).
	if bytes.Equal(firstPass[0].Pix, firstPass[1].Pix) || bytes.Equal(firstPass[1].Pix, firstPass[2].Pix) || bytes.Equal(firstPass[0].Pix, firstPass[2].Pix) {
		t.Fatal("expected distinct renders at t=0, 1s and 2s")
	}

	// Second pass must produce identical pixels for every timestamp.
	for i, at := range times {
		f.tl.Seek(at)
		again := renderFrame3D(t, r, sr, cam, bg)
		if !bytes.Equal(firstPass[i].Pix, again.Pix) {
			t.Fatalf("repeat render @%v differed from first pass", at)
		}
	}
}
