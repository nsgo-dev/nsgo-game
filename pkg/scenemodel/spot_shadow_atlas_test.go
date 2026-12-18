package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// twoSpotsReproYAML is the minimal repro scene from issue #3232: two shadow-casting spot lights above two posts on a ground plane.
const twoSpotsReproYAML = `version: 4
name: TwoSpots
layers:
  - name: main
    objects:
      - id: cam
        "y": 3
        posZ: 5
        rotX: -0.55
        camera:
          fov: 45
          current: true
      - id: key
        x: -1.5
        "y": 3
        rotX: -1.2
        light:
          kind: spot
          range: 10
          outerCone: 40
          intensity: 20
          shadows: true
      - id: fill
        x: 1.5
        "y": 3
        rotX: -1.2
        light:
          kind: spot
          range: 10
          outerCone: 40
          intensity: 20
          shadows: true
      - id: ground
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: post_a
        x: -1.5
        "y": 0.5
        posZ: -0.6
        scaleX: 0.3
        scaleZ: 0.3
        mesh: box
      - id: post_b
        x: 1.5
        "y": 0.5
        posZ: -0.6
        scaleX: 0.3
        scaleZ: 0.3
        mesh: box
`

func sampleWorldRGB(t *testing.T, img *image.RGBA, cam *scene3d.Camera, p math3d.Vec3) (r, g, b uint8) {
	t.Helper()
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	screen, _, vis := cam.WorldToScreen(p, float32(w), float32(h))
	if !vis {
		t.Fatalf("world point %v is not visible in camera", p)
	}
	px, py := int(screen.X), int(screen.Y)
	if px < 0 || px >= w || py < 0 || py >= h {
		t.Fatalf("world point %v projects outside %dx%d at (%d,%d)", p, w, h, px, py)
	}
	c := img.RGBAAt(px, py)
	return c.R, c.G, c.B
}

func lumaSum(r, g, b uint8) int { return int(r) + int(g) + int(b) }

func TestSpotShadowAtlasReproSceneGolden(t *testing.T) {
	const w, h = 192, 144
	doc, err := sceneformat.Parse([]byte(twoSpotsReproYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	img1, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage #1: %v", err)
	}
	img2, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage #2: %v", err)
	}
	if !bytes.Equal(img1.Pix, img2.Pix) {
		t.Fatal("repro scene render is not deterministic across identical runs")
	}

	assertReference(t, "testdata/golden/spot_shadow_atlas_two_spots.png", img1)

	// Compare against an unshadowed version of the same scene to confirm BOTH post_a and post_b cast shadows from their own spot lights.
	noShadowYAML := strings.ReplaceAll(twoSpotsReproYAML, "shadows: true", "shadows: false")
	noShadowDoc, err := sceneformat.Parse([]byte(noShadowYAML))
	if err != nil {
		t.Fatalf("Parse noShadow: %v", err)
	}
	unshadowed, err := scenemodel.RenderImage(noShadowDoc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage unshadowed: %v", err)
	}

	// Verify BOTH post_a (left half) and post_b (right half) cast clear shadows compared to the unshadowed render.
	for _, tc := range []struct {
		name   string
		x0, x1 int
	}{
		{"post_a (key)", 0, w / 2},
		{"post_b (fill)", w / 2, w},
	} {
		darkened := 0
		for y := range h {
			for x := tc.x0; x < tc.x1; x++ {
				sc := img1.RGBAAt(x, y)
				uc := unshadowed.RGBAAt(x, y)
				if lumaSum(uc.R, uc.G, uc.B) >= lumaSum(sc.R, sc.G, sc.B)+120 {
					darkened++
				}
			}
		}
		if darkened < 15 {
			t.Errorf("%s: only %d darkened shadow pixels compared to unshadowed render, want >= 15", tc.name, darkened)
		}
	}
}

func multiSpotRoomYAML(fiveSpots bool) string {
	var b strings.Builder
	b.WriteString(`version: 4
name: SpotRoom
environment:
  sky:
    kind: color
    color: "#0b0e14"
  ambientColor: "#141820"
  ambientIntensity: 0.15
  iblIntensity: 0
layers:
  - name: room
    objects:
      - id: cam
        "y": 5.8
        posZ: 7.2
        rotX: -0.68
        camera:
          fov: 48
          current: true
      - id: ground
        scaleX: 12
        scaleZ: 12
        mesh: plane
`)
	type spotSpec struct {
		id     string
		postID string
		x, z   float32
		color  string
	}
	specs := []spotSpec{
		{"spot_1", "post_1", -2.6, 1.8, "#ff9977"},
		{"spot_2", "post_2", 2.6, 1.8, "#77ff99"},
		{"spot_3", "post_3", -2.6, -1.4, "#77aaff"},
		{"spot_4", "post_4", 2.6, -1.4, "#ffee77"},
	}
	if fiveSpots {
		specs = append(specs, spotSpec{"spot_5", "post_5", 0.0, 0.3, "#ff77ee"})
	}
	for _, s := range specs {
		fmt.Fprintf(&b, `      - id: %s
        x: %g
        "y": 3
        posZ: %g
        rotX: -1.2
        light:
          kind: spot
          color: %q
          range: 10
          outerCone: 34
          intensity: 24
          shadows: true
      - id: %s
        x: %g
        "y": 0.5
        posZ: %g
        scaleX: 0.35
        scaleZ: 0.35
        mesh: box
`, s.id, s.x, s.z, s.color, s.postID, s.x, s.z-0.6)
	}
	return b.String()
}

func TestSpotShadowAtlasFourAndFiveSpotsGolden(t *testing.T) {
	const w, h = 192, 144

	renderWithInfo := func(t *testing.T, yamlSrc string) (*image.RGBA, *scenemodel.Built, scenemodel.ShadowInfo, *scene3d.Camera) {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cam, ok := built.ActiveCamera(float32(w) / float32(h))
		if !ok {
			t.Fatal("ActiveCamera returned false")
		}
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		defer sr.Close()
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
			Label:       "spot-room",
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer func() { _ = r.Close() }()
		r.SetViewport(w, h)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		info := r.ShadowInfo()
		dev := sr.Device()
		enc := dev.BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x0b0e14))}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.DrawSky(pass)
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		img := image.NewRGBA(sr.Image().Bounds())
		copy(img.Pix, sr.Image().Pix)
		return img, built, info, cam
	}

	// 1. Four shadowed spot lights in one room.
	fourYAML := multiSpotRoomYAML(false)
	fourImg, fourBuilt, fourInfo, cam4 := renderWithInfo(t, fourYAML)
	fourImg2, _, _, _ := renderWithInfo(t, fourYAML)
	if !bytes.Equal(fourImg.Pix, fourImg2.Pix) {
		t.Fatal("4-spot room render is not deterministic")
	}
	assertReference(t, "testdata/golden/spot_shadow_atlas_four_spots.png", fourImg)

	if !fourInfo.Spot.Active || fourInfo.Spot.TileCount != 4 || fourInfo.Spot.Dropped != 0 {
		t.Fatalf("4-spot ShadowInfo().Spot = %+v, want Active=true TileCount=4 Dropped=0", fourInfo.Spot)
	}
	if diags := fourBuilt.ShadowDiagnostics(); len(diags) != 0 {
		t.Fatalf("4-spot ShadowDiagnostics = %+v, want none", diags)
	}

	// Compare with unshadowed 4-spot room across all four quadrants to verify all four posts cast clear shadows.
	fourNoShadow, _, _, _ := renderWithInfo(t, strings.ReplaceAll(fourYAML, "shadows: true", "shadows: false"))
	for _, q := range []struct {
		name           string
		x0, y0, x1, y1 int
	}{
		{"post_1 (front-left)", 0, h / 2, w / 2, h},
		{"post_2 (front-right)", w / 2, h / 2, w, h},
		{"post_3 (back-left)", 0, 0, w / 2, h / 2},
		{"post_4 (back-right)", w / 2, 0, w, h / 2},
	} {
		darkened := 0
		for y := q.y0; y < q.y1; y++ {
			for x := q.x0; x < q.x1; x++ {
				sc := fourImg.RGBAAt(x, y)
				uc := fourNoShadow.RGBAAt(x, y)
				if lumaSum(uc.R, uc.G, uc.B) >= lumaSum(sc.R, sc.G, sc.B)+90 {
					darkened++
				}
			}
		}
		if darkened < 6 {
			t.Errorf("4-spot room %s: only %d darkened shadow pixels vs unshadowed, want >= 6", q.name, darkened)
		}
	}

	// 2. Five shadowed spot lights: first 4 cast shadows, 5th (in document order) is lit but unshadowed, and diagnostic reports it.
	fiveYAML := multiSpotRoomYAML(true)
	fiveImg, fiveBuilt, fiveInfo, cam5 := renderWithInfo(t, fiveYAML)
	fiveImg2, _, _, _ := renderWithInfo(t, fiveYAML)
	if !bytes.Equal(fiveImg.Pix, fiveImg2.Pix) {
		t.Fatal("5-spot room render is not deterministic")
	}
	assertReference(t, "testdata/golden/spot_shadow_atlas_five_spots.png", fiveImg)

	if !fiveInfo.Spot.Active || fiveInfo.Spot.TileCount != 4 || fiveInfo.Spot.Dropped != 1 {
		t.Fatalf("5-spot ShadowInfo().Spot = %+v, want Active=true TileCount=4 Dropped=1", fiveInfo.Spot)
	}
	diags := fiveBuilt.ShadowDiagnostics()
	if len(diags) != 1 || diags[0].Kind != sceneformat.LightSpot || diags[0].Limit != 4 || diags[0].Requested != 5 || len(diags[0].DroppedObjects) != 1 || diags[0].DroppedObjects[0] != "spot_5" {
		t.Fatalf("5-spot ShadowDiagnostics = %+v, want spot limit=4 requested=5 dropped=[spot_5]", diags)
	}
	if !strings.Contains(diags[0].String(), "spot_5") {
		t.Errorf("ShadowDiagnostic.String() = %q, want object ID spot_5", diags[0].String())
	}

	// Verify spot_5 illuminates the ground around post_5 (brighter than without spot_5) AND casts no shadow there (matches setting shadows: false on spot_5).
	fifthLitPt := math3d.Vec3{X: 0, Y: 0, Z: 0.3}
	r5, g5, b5 := sampleWorldRGB(t, fiveImg, cam5, fifthLitPt)
	r4, g4, b4 := sampleWorldRGB(t, fourImg, cam4, fifthLitPt)
	if lumaSum(r5, g5, b5) < lumaSum(r4, g4, b4)+120 {
		t.Errorf("5th spot should illuminate %v: 5-spot=(%d,%d,%d) vs 4-spot=(%d,%d,%d)", fifthLitPt, r5, g5, b5, r4, g4, b4)
	}
	// Replace only the 5th spot's shadows: true with shadows: false and confirm identical render.
	idx5 := strings.LastIndex(fiveYAML, "shadows: true")
	fiveUnshadowed5YAML := fiveYAML[:idx5] + "shadows: false" + fiveYAML[idx5+len("shadows: true"):]
	fiveUnshadowed5Img, _, _, _ := renderWithInfo(t, fiveUnshadowed5YAML)
	if !bytes.Equal(fiveImg.Pix, fiveUnshadowed5Img.Pix) {
		t.Error("5th shadowed spot light should render identically to having shadows: false on the 5th spot")
	}
}

func TestBuiltShadowedSpotLightsOrderAndFiltering(t *testing.T) {
	const src = `version: 4
name: SpotOrder
layers:
  - name: main
    objects:
      - id: sp_hidden
        x: 1
        visible: false
        rotX: -1.2
        light:
          kind: spot
          shadows: true
      - id: sp_disabled
        x: 2
        rotX: -1.2
        light:
          kind: spot
          shadows: true
      - id: sp_no_shadow
        x: 3
        rotX: -1.2
        light:
          kind: spot
          shadows: false
      - id: sp_1
        x: 10
        rotX: -1.2
        light:
          kind: spot
          shadows: true
          shadow: {bias: 0.0021, normalBias: 0.011}
      - id: sp_2
        x: 20
        rotX: -1.2
        light:
          kind: spot
          shadows: true
          shadow: {bias: 0.0032, normalBias: 0.022}
      - id: sp_3
        x: 30
        rotX: -1.2
        light:
          kind: spot
          shadows: true
          shadow: {bias: 0.0043, normalBias: 0.033}
      - id: sp_4
        x: 40
        rotX: -1.2
        light:
          kind: spot
          shadows: true
      - id: sp_5
        x: 50
        rotX: -1.2
        light:
          kind: spot
          shadows: true
          shadow: {bias: 0.0055, normalBias: 0.055}
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, l := range built.Lights {
		if l.Object == "sp_disabled" {
			l.Node.Enabled = false
		}
	}

	got := built.ShadowedSpotLights()
	if len(got) != render3d.MaxShadowedSpotLights {
		t.Fatalf("len(ShadowedSpotLights) = %d, want %d", len(got), render3d.MaxShadowedSpotLights)
	}
	wantX := []float32{10, 20, 30, 40}
	for i, x := range wantX {
		if got[i].Position.X != x {
			t.Errorf("ShadowedSpotLights[%d].Position.X = %v, want %v", i, got[i].Position.X, x)
		}
	}

	// Compatibility: ShadowLights() returns the first shadowed spot light.
	_, _, spot0 := built.ShadowLights()
	if spot0 == nil || spot0.Position.X != 10 {
		t.Fatalf("ShadowLights() spot = %+v, want X=10", spot0)
	}

	// SceneLights puts all 4 shadowed spots in rig.Spot with SpotShadowTiles [0,1,2,3], and sp_no_shadow + sp_5 in local with ShadowTile -1.
	rig, local := built.SceneLights()
	if len(rig.Spot) != 4 || len(rig.SpotShadowTiles) != 4 {
		t.Fatalf("SceneLights rig.Spot=%d tiles=%v, want 4 and [0 1 2 3]", len(rig.Spot), rig.SpotShadowTiles)
	}
	for i := range 4 {
		if rig.Spot[i].Position.X != wantX[i] || rig.SpotShadowTiles[i] != int32(i) {
			t.Errorf("rig.Spot[%d] X=%v tile=%d, want X=%v tile=%d", i, rig.Spot[i].Position.X, rig.SpotShadowTiles[i], wantX[i], i)
		}
	}
	if len(local) != 2 {
		t.Fatalf("len(local) = %d, want 2 (sp_no_shadow and sp_5)", len(local))
	}
	for i, cl := range local {
		if cl.ShadowTile != -1 {
			t.Errorf("local[%d].ShadowTile = %d, want -1", i, cl.ShadowTile)
		}
	}

	// Diagnostics report only sp_5 (hidden/disabled lights are skipped).
	diags := built.ShadowDiagnostics()
	if len(diags) != 1 || diags[0].Kind != sceneformat.LightSpot || len(diags[0].DroppedObjects) != 1 || diags[0].DroppedObjects[0] != "sp_5" {
		t.Fatalf("ShadowDiagnostics = %+v, want [sp_5]", diags)
	}

	// Hiding sp_1 at runtime promotes sp_5 into slot 3 and clears the diagnostic.
	for _, l := range built.Lights {
		if l.Object == "sp_1" {
			l.Node.Visible = false
		}
	}
	got2 := built.ShadowedSpotLights()
	wantX2 := []float32{20, 30, 40, 50}
	if len(got2) != 4 {
		t.Fatalf("after hiding sp_1: len(ShadowedSpotLights) = %d, want 4", len(got2))
	}
	for i, x := range wantX2 {
		if got2[i].Position.X != x {
			t.Errorf("after hiding sp_1: ShadowedSpotLights[%d].Position.X = %v, want %v", i, got2[i].Position.X, x)
		}
	}
	if diags2 := built.ShadowDiagnostics(); len(diags2) != 0 {
		t.Fatalf("after hiding sp_1: ShadowDiagnostics = %+v, want nil", diags2)
	}

	// Nil receiver safety.
	var nilBuilt *scenemodel.Built
	if nilBuilt.ShadowedSpotLights() != nil || nilBuilt.ShadowDiagnostics() != nil {
		t.Error("nil Built methods should return nil")
	}
}

func TestSceneModelSpotShadowAtlasFullAndNoGPUCompute(t *testing.T) {
	const w, h = 128, 96
	doc, err := sceneformat.Parse([]byte(twoSpotsReproYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	var imgs [2]*image.RGBA
	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"no-gpu-compute", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}
	for pi, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			cam, ok := built.ActiveCamera(float32(w) / float32(h))
			if !ok {
				t.Fatal("ActiveCamera returned false")
			}
			var r *scenemodel.Renderer
			opts := append([]nsgotest.Option{nsgotest.Size(w, h), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "two-spots-view",
					Style:       core.Style{Width: core.Pt(w), Height: core.Pt(h)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(dev *gpu.Device) {
						var err error
						r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
							Label:       "two-spots-" + prof.name,
							DepthFormat: gpu.FormatDepth24Plus,
						})
						if err != nil {
							t.Fatalf("NewRenderer: %v", err)
						}
					},
					OnFrame: func(frame *gpu.Frame) {
						if r == nil {
							return
						}
						fw, fh := frame.Size()
						r.SetViewport(float32(fw), float32(fh))
						if _, err := r.PrepareScene(cam); err != nil {
							t.Fatalf("PrepareScene: %v", err)
						}
						r.RecordShadows(frame)
						pass := frame.BeginRenderPass(gpu.RenderPassDesc{
							ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
							DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
						})
						r.DrawSky(pass)
						r.Draw(pass)
						pass.End()
						frame.Submit()
					},
				})
			}, opts...)

			app.Advance(16 * time.Millisecond)
			if info := r.ShadowInfo().Spot; !info.Active || info.TileCount != 2 || info.Dropped != 0 {
				t.Fatalf("%s ShadowInfo().Spot = %+v, want Active=true TileCount=2 Dropped=0", prof.name, info)
			}
			img, err := app.GPUReadPixels("id:two-spots-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			imgs[pi] = img
		})
	}
	if imgs[0] != nil && imgs[1] != nil && !bytes.Equal(imgs[0].Pix, imgs[1].Pix) {
		t.Error("full and NoGPUCompute profiles produced different images for the two-spot repro scene")
	}
}
