package lightbake_test

import (
	"bytes"
	"image"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestBakeSceneProducesValidSidecarAtlasUV2AndProbes(t *testing.T) {
	sceneYAML := `version: 4
environment:
  ambientColor: "#1a1e28"
  ambientIntensity: 0.1
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.1
        scaleX: 4
        scaleY: 0.2
        scaleZ: 4
        lightmap:
          static: true
          texelScale: 1
      - id: back_wall
        mesh: box
        y: 1.5
        posZ: -2
        scaleX: 4
        scaleY: 3
        scaleZ: 0.2
        lightmap:
          static: true
          texelScale: 1
      - id: ceiling_lamp
        y: 2.4
        light:
          kind: point
          color: "#fff2dc"
          intensity: 10
          range: 8
          bake: static
      - id: dynamic_ball
        y: 0.6
        mesh: sphere
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	opts := lightbake.DefaultOptions()
	opts.Resolution = 64
	opts.TexelsPerUnit = 6
	opts.Samples = 16
	opts.Bounces = 2
	opts.ProbeCounts = [3]int{2, 2, 2}
	opts.ProbeSamples = 32
	opts.Seed = 11

	res1, err := lightbake.BakeScene(doc, nil, "scenes/room.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene: %v", err)
	}
	res2, err := lightbake.BakeScene(doc, nil, "scenes/room.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene second: %v", err)
	}

	// Deterministic output bytes across every emitted file.
	if len(res1.Files) != len(res2.Files) {
		t.Fatalf("file count mismatch %d vs %d", len(res1.Files), len(res2.Files))
	}
	for k, b1 := range res1.Files {
		if !bytes.Equal(b1, res2.Files[k]) {
			t.Fatalf("output file %q is not deterministic", k)
		}
	}

	if res1.SidecarPath != "scenes/room.lightmaps.yaml" {
		t.Fatalf("SidecarPath = %q", res1.SidecarPath)
	}
	if res1.Sidecar.SceneHash != sceneformat.LightmapSceneHash(doc) {
		t.Fatalf("SceneHash mismatch: %q vs %q", res1.Sidecar.SceneHash, sceneformat.LightmapSceneHash(doc))
	}
	if res1.ProbeGrid == nil || len(res1.ProbeGrid.Probes) != 8 {
		t.Fatalf("expected 8 baked probes, got %v", res1.ProbeGrid)
	}

	// Load baked outputs back through scenemodel.BuildWith and verify lightmaps & probes attach cleanly.
	mfs := fstest.MapFS{
		"scenes/room.scene.yaml": {Data: []byte(sceneYAML)},
	}
	for k, data := range res1.Files {
		mfs[k] = &fstest.MapFile{Data: data}
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(mfs), scenemodel.BuildOptions{
		ScenePath: "scenes/room.scene.yaml",
	})
	if err != nil {
		t.Fatalf("scenemodel.BuildWith: %v", err)
	}
	if !built.HasLightmaps() {
		t.Fatal("expected built scene to have lightmaps")
	}
	if !built.HasBakedLightProbeGrid() {
		t.Fatal("expected built scene to have baked LightProbeGrid from sidecar")
	}
	if built.LightmapSidecar == nil || len(built.LightmapSidecar.Objects) != 2 {
		t.Fatalf("unexpected sidecar objects: %+v", built.LightmapSidecar)
	}

	// Verify HDR format option also produces valid .hdr atlas and loads through BuildWith.
	hdrOpts := opts
	hdrOpts.Format = lightbake.AtlasHDR
	hdrOpts.Directional = true
	hdrRes, err := lightbake.BakeScene(doc, nil, "scenes/room.scene.yaml", hdrOpts)
	if err != nil {
		t.Fatalf("BakeScene HDR: %v", err)
	}
	if hdrRes.Sidecar.Atlases[0].Encoding != "hdr" || hdrRes.Sidecar.Atlases[0].DirectionalPath == "" {
		t.Fatalf("unexpected HDR atlas doc: %+v", hdrRes.Sidecar.Atlases[0])
	}
	if _, err := render3d.ParseLightmapSidecar(hdrRes.Files[hdrRes.SidecarPath]); err != nil {
		t.Fatalf("ParseLightmapSidecar HDR: %v", err)
	}
	hdrFS := fstest.MapFS{}
	for k, data := range hdrRes.Files {
		hdrFS[k] = &fstest.MapFile{Data: data}
	}
	if _, err := scenemodel.BuildWith(doc, scene3d.NewNode("root2"), scenemodel.NewAssets(hdrFS), scenemodel.BuildOptions{
		ScenePath: "scenes/room.scene.yaml",
	}); err != nil {
		t.Fatalf("scenemodel.BuildWith HDR: %v", err)
	}

	// Path confinement: traversal or backslash SidecarPath must fail cleanly before baking.
	for _, badPath := range []string{"../escape.lightmaps.yaml", "/abs/room.lightmaps.yaml", `scenes\room.lightmaps.yaml`} {
		badOpts := opts
		badOpts.SidecarPath = badPath
		if _, err := lightbake.BakeScene(doc, nil, "scenes/room.scene.yaml", badOpts); err == nil {
			t.Errorf("BakeScene with SidecarPath=%q: expected error, got nil", badPath)
		}
	}
}

func bakedRoomProjectFS() (fstest.MapFS, *sceneformat.SceneDoc, error) {
	sceneYAML := `version: 4
environment:
  ambientColor: "#141820"
  ambientIntensity: 0.08
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.1
        scaleX: 6
        scaleY: 0.2
        scaleZ: 6
        material: materials/plaster.material.yaml
        lightmap:
          static: true
          texelScale: 1
      - id: ceiling
        mesh: box
        y: 3.9
        scaleX: 6
        scaleY: 0.2
        scaleZ: 6
        material: materials/plaster.material.yaml
        lightmap:
          static: true
          texelScale: 1
      - id: back_wall
        mesh: box
        y: 1.9
        posZ: -2.9
        scaleX: 6
        scaleY: 4
        scaleZ: 0.2
        material: materials/plaster.material.yaml
        lightmap:
          static: true
          texelScale: 1
      - id: left_wall
        mesh: box
        x: -2.9
        y: 1.9
        scaleX: 0.2
        scaleY: 4
        scaleZ: 6
        material: materials/red_wall.material.yaml
        lightmap:
          static: true
          texelScale: 1
      - id: right_wall
        mesh: box
        x: 2.9
        y: 1.9
        scaleX: 0.2
        scaleY: 4
        scaleZ: 6
        material: materials/green_wall.material.yaml
        lightmap:
          static: true
          texelScale: 1
      - id: ceiling_panel
        mesh: box
        y: 3.75
        scaleX: 1.4
        scaleY: 0.06
        scaleZ: 1.4
        material: materials/lamp.material.yaml
        lightmap:
          static: true
          texelScale: 0.5
      - id: tall_pillar
        mesh: box
        x: -1.1
        y: 1.0
        posZ: -0.9
        scaleX: 1.1
        scaleY: 2.0
        scaleZ: 1.1
        material: materials/plaster.material.yaml
        lightmap:
          static: true
          texelScale: 1
      - id: crate
        mesh: box
        x: 1.15
        y: 0.55
        posZ: -0.7
        rotY: 0.35
        scaleX: 1.0
        scaleY: 1.1
        scaleZ: 1.0
        material: materials/stone.material.yaml
        lightmap:
          static: true
          texelScale: 1
      - id: dynamic_orb
        x: 0.4
        y: 0.55
        posZ: 0.85
        scaleX: 0.55
        scaleY: 0.55
        scaleZ: 0.55
        mesh: sphere
        material: materials/plaster.material.yaml
      - id: ceiling_light
        y: 3.55
        light:
          kind: point
          color: "#fff0d6"
          intensity: 16
          range: 11
          bake: static
`
	mfs := fstest.MapFS{
		"scenes/room.scene.yaml":             {Data: []byte(sceneYAML)},
		"materials/plaster.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Plaster\nbaseColor: '#dcd8d0'\nroughness: 0.95\n")},
		"materials/red_wall.material.yaml":   {Data: []byte("type: material\nversion: 1\nname: RedWall\nbaseColor: '#cc3528'\nroughness: 0.95\n")},
		"materials/green_wall.material.yaml": {Data: []byte("type: material\nversion: 1\nname: GreenWall\nbaseColor: '#289e52'\nroughness: 0.95\n")},
		"materials/stone.material.yaml":      {Data: []byte("type: material\nversion: 1\nname: Stone\nbaseColor: '#c9bfae'\nroughness: 0.9\n")},
		"materials/lamp.material.yaml":       {Data: []byte("type: material\nversion: 1\nname: Lamp\nbaseColor: '#ffffff'\nemissive: '#fff4dc'\nroughness: 1\n")},
	}
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		return nil, nil, err
	}
	return mfs, doc, nil
}

func renderBakedRoom(t *testing.T, built *scenemodel.Built, w, h int) *image.RGBA {
	t.Helper()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.85, Z: 4.5}, math3d.DegToRad(52), float32(w)/float32(h), 0.1, 30)
	cam.LookAt(math3d.Vec3{X: 0, Y: 1.55, Z: -0.6}, math3d.Vec3Up())

	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "baked-room"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	r.SetViewport(float32(w), float32(h))
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "baked-room",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x0b0e16)}},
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
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

// assertGoldenImage compares got with path using cross-architecture FMA-safe channel tolerance.
// UPDATE_GOLDEN=1 writes the reference PNG.
func assertGoldenImage(t *testing.T, path string, got *image.RGBA) {
	t.Helper()
	gametest.AssertGoldenTolerant(t, path, got, gametest.GoldenTolerance{Channel: 3, MaxRatio: 0.005})
}

// TestBakedRoomGoldenRender bakes a Cornell-inspired room (red/green walls, ceiling light, shadow-casting pillar & crate,
// and a dynamic probe-lit orb), renders it through scenemodel.Renderer, and compares with testdata/golden/baked_room.png.
// Setting UPDATE_SCREENSHOTS=1 also writes docs/screenshots/render3d-lightmaps/{before,after}.png.
func TestBakedRoomGoldenRender(t *testing.T) {
	mfs, doc, err := bakedRoomProjectFS()
	if err != nil {
		t.Fatalf("bakedRoomProjectFS: %v", err)
	}
	opts := lightbake.DefaultOptions()
	opts.Resolution = 128
	opts.TexelsPerUnit = 6
	opts.Padding = 2
	opts.Samples = 32
	opts.Bounces = 2
	opts.AORadius = 1.2
	opts.AOStrength = 0.25
	opts.AOSamples = 16
	opts.Denoise = lightbake.DenoiseATrous
	opts.Dilation = 4
	opts.Seed = 1396
	opts.ProbeCounts = [3]int{3, 2, 3}
	opts.ProbeSamples = 64

	baked, err := lightbake.BakeScene(doc, scenemodel.NewAssets(mfs), "scenes/room.scene.yaml", opts)
	if err != nil {
		t.Fatalf("BakeScene: %v", err)
	}

	bakedFS := fstest.MapFS{}
	for k, f := range mfs {
		bakedFS[k] = f
	}
	for k, data := range baked.Files {
		bakedFS[k] = &fstest.MapFile{Data: data}
	}
	builtAfter, err := scenemodel.BuildWith(doc, scene3d.NewNode("after"), scenemodel.NewAssets(bakedFS), scenemodel.BuildOptions{
		ScenePath: "scenes/room.scene.yaml",
	})
	if err != nil {
		t.Fatalf("BuildWith baked: %v", err)
	}
	if !builtAfter.HasLightmaps() || !builtAfter.HasBakedLightProbeGrid() {
		t.Fatalf("expected lightmaps and baked probe grid")
	}

	const gw, gh = 192, 144
	img := renderBakedRoom(t, builtAfter, gw, gh)
	assertGoldenImage(t, gametest.GoldenPath("", "baked_room"), img)

	// Sanity checks on rendered image: left side of back wall warmer than right side (red vs green GI bounce),
	// and dynamic foreground sphere receives probe illumination.
	leftWallBounce := img.RGBAAt(gw*38/100, gh*48/100)
	rightWallBounce := img.RGBAAt(gw*62/100, gh*48/100)
	if int(leftWallBounce.R)-int(leftWallBounce.G) <= int(rightWallBounce.R)-int(rightWallBounce.G) {
		t.Errorf("expected warmer red bounce on left side (%v) vs greener bounce on right side (%v)", leftWallBounce, rightWallBounce)
	}

	// Optional high-res before/after screenshot generation for docs/screenshots/render3d-lightmaps/.
	if os.Getenv("UPDATE_SCREENSHOTS") == "1" {
		builtBefore, err := scenemodel.Build(doc, scene3d.NewNode("before"), scenemodel.NewAssets(mfs))
		if err != nil {
			t.Fatalf("Build before: %v", err)
		}
		hiOpts := opts
		hiOpts.Resolution = 256
		hiOpts.TexelsPerUnit = 10
		hiOpts.Samples = 96
		hiOpts.ProbeSamples = 128
		hiBaked, err := lightbake.BakeScene(doc, scenemodel.NewAssets(mfs), "scenes/room.scene.yaml", hiOpts)
		if err != nil {
			t.Fatalf("BakeScene hi-res: %v", err)
		}
		hiFS := fstest.MapFS{}
		for k, f := range mfs {
			hiFS[k] = f
		}
		for k, data := range hiBaked.Files {
			hiFS[k] = &fstest.MapFile{Data: data}
		}
		builtHiAfter, err := scenemodel.BuildWith(doc, scene3d.NewNode("hi-after"), scenemodel.NewAssets(hiFS), scenemodel.BuildOptions{
			ScenePath: "scenes/room.scene.yaml",
		})
		if err != nil {
			t.Fatalf("BuildWith hi-res: %v", err)
		}
		const sw, sh = 480, 360
		beforeImg := renderBakedRoom(t, builtBefore, sw, sh)
		afterImg := renderBakedRoom(t, builtHiAfter, sw, sh)
		shotDir := filepath.Join("..", "..", "..", "docs", "screenshots", "render3d-lightmaps")
		if err := gametest.WritePNG(filepath.Join(shotDir, "before.png"), beforeImg); err != nil {
			t.Fatalf("write before.png: %v", err)
		}
		if err := gametest.WritePNG(filepath.Join(shotDir, "after.png"), afterImg); err != nil {
			t.Fatalf("write after.png: %v", err)
		}
	}
}
