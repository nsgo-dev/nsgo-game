package scenemodel_test

import (
	"image"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func renderSceneWithShadows(t *testing.T, r *scenemodel.Renderer, sr *gpu.SoftwareRenderer, cam *scene3d.Camera) *image.RGBA {
	t.Helper()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	dev := sr.Device()
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "vis_test",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000080)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func TestSceneModelShadowModesAndMasks(t *testing.T) {
	// Floor at y=0 (layer 1), two boxes at y=2:
	//   - left (-1.5, 2, 0): castShadow=only, layers=Layer(1) (casts shadow, invisible in main pass)
	//   - right (+1.5, 2, 0): castShadow=off, layers=Layer(1) (visible in main pass, casts NO shadow)
	//   - back (0, 2, -1.5): castShadow=on, layers=Layer(2) (excluded by sun's shadowMask=Layer(1))
	// Directional sun shining straight down (-Y) with shadows: true, lightMask: Layer(0)|Layer(1), shadowMask: Layer(1).
	const yamlSrc = `version: 4
name: shadow_mask_scene
environment:
  ambientColor: "#141414"
  ambientIntensity: 1
layers:
  - name: world
    objects:
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          color: "#ffffff"
          intensity: 3.5
          shadows: true
          lightMask: 3
          shadowMask: 2
      - id: floor
        mesh: box
        y: -0.25
        scaleX: 10
        scaleY: 0.5
        scaleZ: 10
        layers: 1
      - id: shadow_only_box
        mesh: box
        x: -1.5
        y: 2.0
        castShadow: only
        layers: 2
      - id: no_shadow_box
        mesh: box
        x: 1.5
        y: 2.0
        castShadow: off
        layers: 2
      - id: unshadowed_layer_box
        mesh: box
        x: 0.0
        y: 2.0
        posZ: -1.5
        castShadow: on
        layers: 4
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	const w, h = 96, 96
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "vis_shadow"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	// Top-down orthographic camera looking straight at the floor (y=0), positioned below the floating boxes (y=1.2) so only the floor and shadows are visible!
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 1.2}, 6, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	img := renderSceneWithShadows(t, r, sr, cam)
	shadowInfo := r.ShadowInfo()
	if !shadowInfo.Directional.Active {
		t.Fatal("ShadowInfo.Directional.Active = false, want true")
	}
	if shadowInfo.Directional.Resolution == 0 || !(shadowInfo.Directional.Extent > 0) || !(shadowInfo.Directional.TexelSize > 0) {
		t.Fatalf("ShadowInfo.Directional = %+v, want resolution, extent and texel size", shadowInfo.Directional)
	}
	if got := shadowInfo.Directional.Extent / float32(shadowInfo.Directional.Resolution); !(math.Abs(float64(got-shadowInfo.Directional.TexelSize)) <= 1e-6) {
		t.Fatalf("ShadowInfo directional texel size = %v, want extent/resolution = %v", shadowInfo.Directional.TexelSize, got)
	}

	proj := func(p math3d.Vec3) (int, int) {
		clip := cam.ViewProj().MulVec4(p.Vec4(1))
		return int((clip.X/clip.W + 1) * 0.5 * w), int((1 - clip.Y/clip.W) * 0.5 * h)
	}

	// Beneath shadow_only_box (-1.5, 0, 0): MUST be dark (in shadow).
	sx, sy := proj(math3d.Vec3{X: -1.5, Y: 0, Z: 0})
	cShadow := img.RGBAAt(sx, sy)
	// Beneath no_shadow_box (+1.5, 0, 0): MUST be bright (no shadow cast).
	lx, ly := proj(math3d.Vec3{X: 1.5, Y: 0, Z: 0})
	cNoShadow := img.RGBAAt(lx, ly)
	// Beneath unshadowed_layer_box (0, 0, -1.5): MUST be bright (excluded by shadowMask=Layer(1)=2).
	mx, my := proj(math3d.Vec3{X: 0, Y: 0, Z: -1.5})
	cMaskExcluded := img.RGBAAt(mx, my)

	if cNoShadow.R < 150 {
		t.Fatalf("floor under castShadow=off = %v, want bright lit floor", cNoShadow)
	}
	if cShadow.R >= cNoShadow.R-60 {
		t.Fatalf("floor under castShadow=only = %v (vs lit %v), want dark shadow", cShadow, cNoShadow)
	}
	if cMaskExcluded.R < 150 {
		t.Fatalf("floor under layer-4 box (excluded by shadowMask=2) = %v, want bright lit floor", cMaskExcluded)
	}

	// Now look from above all boxes (y=8) to verify:
	// 1. shadow_only_box is NOT visible in the main pass (`r.Visible("shadow_only_box") == false`),
	// 2. unshadowed_layer_box (layer 4) is NOT lit by the sun (lightMask=3 = bits 0|1), so it is dark ambient!
	highCam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 8}, 6, 1, 0.1, 20)
	highCam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	imgHigh := renderSceneWithShadows(t, r, sr, highCam)
	if r.Visible("shadow_only_box") {
		t.Errorf("shadow_only_box must not be visible in main pass")
	}
	if !r.Visible("no_shadow_box") || !r.Visible("unshadowed_layer_box") {
		t.Errorf("no_shadow_box and unshadowed_layer_box must be visible in main pass")
	}
	projHigh := func(p math3d.Vec3) (int, int) {
		clip := highCam.ViewProj().MulVec4(p.Vec4(1))
		return int((clip.X/clip.W + 1) * 0.5 * w), int((1 - clip.Y/clip.W) * 0.5 * h)
	}
	nx, ny := projHigh(math3d.Vec3{X: 1.5, Y: 2.5, Z: 0})
	ux, uy := projHigh(math3d.Vec3{X: 0, Y: 2.5, Z: -1.5})
	cLitBox := imgHigh.RGBAAt(nx, ny)
	cUnlitBox := imgHigh.RGBAAt(ux, uy)
	if cLitBox.R < 150 {
		t.Errorf("layer-2 box (matching lightMask=3) = %v, want bright lit", cLitBox)
	}
	if cUnlitBox.R > 90 {
		t.Errorf("layer-4 box (excluded by lightMask=3) = %v, want dark ambient only", cUnlitBox)
	}
}

func TestSceneModelVisibilityRangeFadeAndNotifications(t *testing.T) {
	const yamlSrc = `version: 4
name: vis_range_scene
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.6
        light:
          kind: directional
          color: "#ffffff"
          intensity: 3.0
      - id: hero
        mesh: box
        scaleX: 4
        scaleY: 4
        scaleZ: 0.2
        visibilityRange:
          begin: 2
          end: 10
          beginMargin: 0
          endMargin: 4
          fade: self
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "vis_range"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()

	// Distance 4: fully inside [2, 6], fade = 1.0, hero enters.
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 4}, 3, 1, 0.1, 30)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	imgFull := renderSceneWithShadows(t, r, sr, cam)
	if !r.Visible("hero") || !slices.Equal(r.EnteredObjects(), []string{"hero"}) || len(r.ExitedObjects()) != 0 {
		t.Fatalf("dist=4 visibility=%v entered=%v exited=%v", r.Visible("hero"), r.EnteredObjects(), r.ExitedObjects())
	}

	// Distance 8: midpoint of [6, 10] -> fade = 0.5 -> Bayer 4x4 50% dither!
	cam.Pos = math3d.Vec3{Z: 8}
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	imgFade := renderSceneWithShadows(t, r, sr, cam)
	if !r.Visible("hero") || len(r.EnteredObjects()) != 0 || len(r.ExitedObjects()) != 0 {
		t.Fatalf("dist=8 visibility=%v entered=%v exited=%v", r.Visible("hero"), r.EnteredObjects(), r.ExitedObjects())
	}

	// Distance 7: 75% fade ((10-7)/4 = 0.75) -> asymmetric Bayer 4x4 pattern, verifying exact per-pixel polarity match with render3d.VisibilityDitherKeep!
	cam.Pos = math3d.Vec3{Z: 7}
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	imgFade75 := renderSceneWithShadows(t, r, sr, cam)

	// Center 16x16 region: full has 256 bright pixels; fade=0.5 has 128/128 matching VisibilityDitherKeep; fade=0.75 has 192/64 matching VisibilityDitherKeep.
	fullSolid, fadeSolid, fadeClear := 0, 0, 0
	fade75Solid, fade75Clear := 0, 0
	for y := 24; y < 40; y++ {
		for x := 24; x < 40; x++ {
			cf := imgFull.RGBAAt(x, y)
			if cf.R > 100 {
				fullSolid++
			}
			cd := imgFade.RGBAAt(x, y)
			wantKeep50 := render3d.VisibilityDitherKeep(0.5, x, y)
			if cd.R > 100 {
				fadeSolid++
				if !wantKeep50 {
					t.Errorf("fade=0.5 pixel (%d,%d) was kept, want discarded", x, y)
				}
			} else if cd.B > 100 && cd.R < 30 {
				fadeClear++
				if wantKeep50 {
					t.Errorf("fade=0.5 pixel (%d,%d) was discarded, want kept", x, y)
				}
			}
			cd75 := imgFade75.RGBAAt(x, y)
			wantKeep75 := render3d.VisibilityDitherKeep(0.75, x, y)
			if cd75.R > 100 {
				fade75Solid++
				if !wantKeep75 {
					t.Errorf("fade=0.75 pixel (%d,%d) was kept, want discarded", x, y)
				}
			} else if cd75.B > 100 && cd75.R < 30 {
				fade75Clear++
				if wantKeep75 {
					t.Errorf("fade=0.75 pixel (%d,%d) was discarded, want kept", x, y)
				}
			}
		}
	}
	if fullSolid != 256 {
		t.Errorf("dist=4 solid pixels = %d, want 256", fullSolid)
	}
	if fadeSolid != 128 || fadeClear != 128 {
		t.Errorf("dist=8 (fade=0.5) solid=%d clear=%d, want 128/128", fadeSolid, fadeClear)
	}
	if fade75Solid != 192 || fade75Clear != 64 {
		t.Errorf("dist=7 (fade=0.75) solid=%d clear=%d, want 192/64", fade75Solid, fade75Clear)
	}

	// Distance 12: beyond end=10 -> culled, hero exits!
	cam.Pos = math3d.Vec3{Z: 12}
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene dist=12: %v", err)
	}
	if r.Visible("hero") || len(r.EnteredObjects()) != 0 || !slices.Equal(r.ExitedObjects(), []string{"hero"}) {
		t.Fatalf("dist=12 visibility=%v entered=%v exited=%v", r.Visible("hero"), r.EnteredObjects(), r.ExitedObjects())
	}

	// DispatchVisibility re-entrancy guard check.
	var exited []string
	r.DispatchVisibility(
		func(id string) { t.Errorf("unexpected enter %q", id) },
		func(id string) {
			exited = append(exited, id)
			r.DispatchVisibility(nil, func(string) { t.Error("recursive DispatchVisibility must be ignored") })
		},
	)
	if !slices.Equal(exited, []string{"hero"}) {
		t.Fatalf("DispatchVisibility exited = %v, want [hero]", exited)
	}

	// LayerMask on Renderer filters hero (layer 0 -> bit 1) out when set to bit 3.
	cam.Pos = math3d.Vec3{Z: 4}
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	r.SetLayerMask(1 << 3)
	if r.LayerMask() != (1 << 3) {
		t.Fatalf("LayerMask() = %#x", r.LayerMask())
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene layer mask: %v", err)
	}
	if r.Visible("hero") {
		t.Fatalf("hero should be culled when Renderer.LayerMask excludes Layer(0)")
	}
}
