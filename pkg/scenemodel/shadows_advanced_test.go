package scenemodel

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestPointShadowAtlasFourLightsAndDiagnosticsInRenderer(t *testing.T) {
	const fourPointsYAML = `version: 4
name: FourPoints
layers:
  - name: world
    objects:
      - id: cam
        "y": 13
        posZ: 0.01
        rotX: -1.5707963
        camera:
          fov: 50
          current: true
      - id: pt_red
        x: -2.5
        "y": 2.0
        posZ: -2.5
        light: {kind: point, color: "#ff2020", intensity: 25, range: 12, shadows: true}
      - id: pt_green
        x: 2.5
        "y": 2.0
        posZ: -2.5
        light: {kind: point, color: "#20ff20", intensity: 25, range: 12, shadows: true}
      - id: pt_blue
        x: -2.5
        "y": 2.0
        posZ: 2.5
        light: {kind: point, color: "#2020ff", intensity: 25, range: 12, shadows: true}
      - id: pt_yellow
        x: 2.5
        "y": 2.0
        posZ: 2.5
        light: {kind: point, color: "#ffff20", intensity: 25, range: 12, shadows: true}
      - id: floor
        scaleX: 16
        scaleZ: 16
        mesh: plane
      - id: blk_0
        x: -3.5
        "y": 1.0
        posZ: -3.5
        scaleX: 0.9
        scaleY: 0.25
        scaleZ: 0.9
        mesh: box
      - id: blk_1
        x: 3.5
        "y": 1.0
        posZ: -3.5
        scaleX: 0.9
        scaleY: 0.25
        scaleZ: 0.9
        mesh: box
      - id: blk_2
        x: -3.5
        "y": 1.0
        posZ: 3.5
        scaleX: 0.9
        scaleY: 0.25
        scaleZ: 0.9
        mesh: box
      - id: blk_3
        x: 3.5
        "y": 1.0
        posZ: 3.5
        scaleX: 0.9
        scaleY: 0.25
        scaleZ: 0.9
        mesh: box
`
	doc, err := sceneformat.Parse([]byte(fourPointsYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if diags := built.ShadowDiagnostics(); len(diags) != 0 {
		t.Fatalf("4-point ShadowDiagnostics = %+v, want none", diags)
	}
	if pts := built.ShadowedPointLights(); len(pts) != 4 {
		t.Fatalf("ShadowedPointLights len = %d, want 4", len(pts))
	}
	rig, _ := built.SceneLights()
	if len(rig.Point) != 4 || len(rig.PointShadowTiles) != 4 {
		t.Fatalf("SceneLights rig.Point=%d tiles=%v, want 4 tiles [0 1 2 3]", len(rig.Point), rig.PointShadowTiles)
	}

	const w, h = 160, 160
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	r, err := NewRenderer(nil, dev, built, RendererOptions{PointShadowResolution: 64})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 13, Z: 0.01}, math3d.DegToRad(50), 1, 0.5, 30)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	info := r.ShadowInfo()
	if !info.Point.Active || info.Point.TileCount != 4 || info.Point.Dropped != 0 {
		t.Fatalf("ShadowInfo.Point = %+v, want Active=true TileCount=4 Dropped=0", info.Point)
	}
	if info.Point.AtlasWidth != 6*64 || info.Point.AtlasHeight != 4*64 {
		t.Fatalf("Point atlas = %dx%d, want %dx%d", info.Point.AtlasWidth, info.Point.AtlasHeight, 6*64, 4*64)
	}

	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	sample := func(p math3d.Vec3) [3]uint8 {
		scr, _, ok := cam.WorldToScreen(p, w, h)
		if !ok {
			t.Fatalf("point %v not visible", p)
		}
		c := img.RGBAAt(int(scr.X), int(scr.Y))
		return [3]uint8{c.R, c.G, c.B}
	}
	quads := [4][2]float32{{-1, -1}, {1, -1}, {-1, 1}, {1, 1}}
	for i, q := range quads {
		sh := sample(math3d.Vec3{X: 4.8 * q[0], Y: 0, Z: 4.8 * q[1]})
		lit := sample(math3d.Vec3{X: 2.5 * q[0], Y: 0, Z: 2.5 * q[1]})
		switch i {
		case 0:
			if int(lit[0]) <= int(sh[0])+15 {
				t.Errorf("point 0 (red) not shadowed: sh=%v lit=%v", sh, lit)
			}
		case 1:
			if int(lit[1]) <= int(sh[1])+15 {
				t.Errorf("point 1 (green) not shadowed: sh=%v lit=%v", sh, lit)
			}
		case 2:
			if int(lit[2]) <= int(sh[2])+15 {
				t.Errorf("point 2 (blue) not shadowed: sh=%v lit=%v", sh, lit)
			}
		case 3:
			if int(lit[0])+int(lit[1]) <= int(sh[0])+int(sh[1])+25 {
				t.Errorf("point 3 (yellow) not shadowed: sh=%v lit=%v", sh, lit)
			}
		}
	}

	if err := r.Close(); err != nil {
		t.Fatalf("r.Close(): %v", err)
	}

	// Verify 5th shadowed point light reports ShadowDiagnostic with Limit=4 and DroppedObjects=[pt_5].
	fiveYAML := fourPointsYAML + "      - id: pt_5\n        x: 0\n        \"y\": 4\n        light: {kind: point, intensity: 10, range: 12, shadows: true}\n"
	fiveDoc, err := sceneformat.Parse([]byte(fiveYAML))
	if err != nil {
		t.Fatalf("Parse 5-point: %v", err)
	}
	fiveBuilt, err := Build(fiveDoc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build 5-point: %v", err)
	}
	diags := fiveBuilt.ShadowDiagnostics()
	if len(diags) != 1 || diags[0].Kind != sceneformat.LightPoint || diags[0].Limit != 4 || diags[0].Requested != 5 || len(diags[0].DroppedObjects) != 1 || diags[0].DroppedObjects[0] != "pt_5" {
		t.Fatalf("5-point ShadowDiagnostics = %+v, want point limit=4 requested=5 dropped=[pt_5]", diags)
	}
}

func TestRendererShadowFiltersPCFSoftPCSSAndVSM(t *testing.T) {
	const w, h = 128, 96
	for _, tc := range []struct {
		name   string
		filter string
		extra  string
	}{
		{"pcfSoft", "pcfSoft", "softness: 3"},
		{"pcss", "pcss", "softness: 1"},
		{"vsm", "vsm", "softness: 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			yaml := fmt.Sprintf(`version: 4
name: FilterTest
layers:
  - name: world
    objects:
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          intensity: 3
          angle: 12
          shadows: true
          shadow: {filter: %s, %s}
      - id: floor
        scaleX: 10
        scaleZ: 10
        mesh: plane
      - id: occ
        x: -2
        "y": 2
        scaleX: 4
        scaleY: 0.25
        scaleZ: 6
        mesh: box
`, tc.filter, tc.extra)
			doc, err := sceneformat.Parse([]byte(yaml))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := Build(doc, scene3d.NewNode("root"), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()
			r, err := NewRenderer(nil, dev, built, RendererOptions{ShadowResolution: 128})
			if err != nil {
				t.Fatalf("NewRenderer(%s): %v", tc.name, err)
			}
			defer func() { _ = r.Close() }()

			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7, Z: 0.01}, math3d.DegToRad(50), float32(w)/float32(h), 0.5, 25)
			cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene(%s): %v", tc.name, err)
			}
			if !r.ShadowInfo().Directional.Active {
				t.Fatalf("%s: Directional shadow not active", tc.name)
			}
			if tc.filter == "vsm" && r.vsmShadow == nil {
				t.Fatal("vsm filter did not create r.vsmShadow")
			}

			enc := dev.BeginEncoder()
			r.RecordShadows(enc)
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			r.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}

			img := sr.Image()
			umbra := img.RGBAAt(w/6, h/2).R
			lit := img.RGBAAt(5*w/6, h/2).R
			if lit <= umbra+50 {
				t.Errorf("%s: shadow contrast too weak: umbra=%d lit=%d", tc.name, umbra, lit)
			}
		})
	}
}

func TestRendererColoredTransmissiveShadowsEnabledVsDisabled(t *testing.T) {
	const w, h = 128, 128
	renderScene := func(colored bool) (underGlass [3]uint8, litFloor [3]uint8) {
		yaml := fmt.Sprintf(`version: 4
name: StainedGlass
layers:
  - name: world
    objects:
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          intensity: 3.5
          shadows: true
          shadow: {colored: %v}
      - id: floor
        scaleX: 12
        scaleZ: 12
        mesh: plane
      - id: glass
        x: -2
        "y": 2
        scaleX: 3
        scaleY: 0.1
        scaleZ: 3
        mesh: box
        material: materials/glass.material.yaml
`, colored)
		doc, err := sceneformat.Parse([]byte(yaml))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		assets := fstest.MapFS{
			"materials/glass.material.yaml": &fstest.MapFile{Data: []byte(`type: material
version: 1
name: RedGlass
baseColor: "#ff1818"
roughness: 0.1
transmission: 0.9
ior: 1.5
`)},
		}
		built, err := Build(doc, scene3d.NewNode("root"), NewAssets(assets))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()
		r, err := NewRenderer(nil, dev, built, RendererOptions{ShadowResolution: 128})
		if err != nil {
			t.Fatalf("NewRenderer(colored=%v): %v", colored, err)
		}
		defer func() { _ = r.Close() }()
		if colored && r.transShadow == nil {
			t.Fatal("colored=true did not allocate r.transShadow")
		}
		if !colored && r.transShadow != nil {
			t.Fatal("colored=false allocated r.transShadow (must be zero-overhead when disabled)")
		}

		// Camera looks from side-above directly at the floor below the glass pane (y=0, x=-2) without looking through the pane itself.
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.5, Z: 7}, math3d.DegToRad(45), 1, 0.5, 30)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordShadows(enc)
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}

		img := sr.Image()
		sample := func(p math3d.Vec3) [3]uint8 {
			scr, _, ok := cam.WorldToScreen(p, w, h)
			if !ok {
				t.Fatalf("point %v not visible", p)
			}
			c := img.RGBAAt(int(scr.X), int(scr.Y))
			return [3]uint8{c.R, c.G, c.B}
		}
		return sample(math3d.Vec3{X: -2, Y: 0, Z: 0}), sample(math3d.Vec3{X: 2.5, Y: 0, Z: 0})
	}

	underColored, litColored := renderScene(true)
	underOpaque, _ := renderScene(false)

	// Colored shadow should transmit red light (R significantly higher than G/B, and brighter in R than neutral opaque shadow).
	if int(underColored[0]) <= int(underColored[1])+40 || int(underColored[0]) <= int(underColored[2])+40 {
		t.Errorf("colored shadow under red glass not red-tinted: underColored=%v lit=%v", underColored, litColored)
	}
	if int(underColored[0]) <= int(underOpaque[0])+40 {
		t.Errorf("colored shadow R=%d not brighter than default opaque shadow R=%d (underOpaque=%v)", underColored[0], underOpaque[0], underOpaque)
	}
	// Default disabled mode should cast a neutral shadow (R ~= G ~= B).
	if diffRG := int(underOpaque[0]) - int(underOpaque[1]); diffRG > 10 || diffRG < -10 {
		t.Errorf("disabled colored shadow should stay neutral, got %v", underOpaque)
	}
}

func TestAdvancedShadowShadersRespectWebGPUBudgetsAndOrder(t *testing.T) {
	checkVariant := func(t *testing.T, name, src string, vsm, colored, decals bool, drop uint8) {
		t.Helper()
		var err error
		if decals {
			if src, err = withSceneDecalsWGSL(src); err != nil {
				t.Fatalf("%s: withSceneDecalsWGSL: %v", name, err)
			}
		}
		if vsm {
			if src, err = withVSMShadowWGSL(src); err != nil {
				t.Fatalf("%s: withVSMShadowWGSL: %v", name, err)
			}
		}
		if colored {
			if src, err = withColoredShadowWGSL(src, true); err != nil {
				t.Fatalf("%s: withColoredShadowWGSL: %v", name, err)
			}
		}
		if drop != sceneDropNone {
			if src, err = withDroppedSceneTextureWGSL(src, drop); err != nil {
				t.Fatalf("%s: withDroppedSceneTextureWGSL: %v", name, err)
			}
		}
		if len(src) > litDecalShaderSizeLimit {
			t.Errorf("%s: %d bytes exceeds %d-byte limit", name, len(src), litDecalShaderSizeLimit)
		}
		if _, err := gpu.CompileWGSL(src); err != nil {
			t.Errorf("%s: CompileWGSL failed: %v", name, err)
		}
		tex := len(wgslTextureDecl.FindAllString(src, -1))
		samp := len(wgslSamplerDecl.FindAllString(src, -1))
		if tex > webGPUStageBindingLimit || samp > webGPUStageBindingLimit {
			t.Errorf("%s: %d textures and %d samplers exceed WebGPU %d per-stage limit", name, tex, samp, webGPUStageBindingLimit)
		}
		if calls := wgslLaterCalls(src); len(calls) > 0 {
			t.Errorf("%s: calls functions declared later: %s", name, strings.Join(calls, ", "))
		}
	}

	// Test every heavy pipeline family across VSM, ColoredShadows, and Decals+ColoredShadows (with Group 1 drop).
	modes := []struct {
		label   string
		vsm     bool
		colored bool
		decals  bool
		drop    uint8
	}{
		{"default", false, false, false, sceneDropNone},
		{"vsm", true, false, false, sceneDropNone},
		{"colored", false, true, false, sceneDropNone},
		{"vsm+colored", true, true, false, sceneDropNone},
		{"decals+colored+dropSpot", false, true, true, sceneDropSpotShadow},
		{"decals+colored+dropPoint", false, true, true, sceneDropPointShadow},
		{"decals+colored+dropCookie", false, true, true, sceneDropCookieAtlas},
		{"vsm+decals+colored+dropSpot", true, true, true, sceneDropSpotShadow},
	}

	for _, m := range modes {
		// 1. Standard lit + clearcoat-mapped + normal-mapped + vertex-colored.
		baseSrc, _, _, _ := sceneShaders(ShadingLit, false, false, true)
		ccSrc, err := clearcoatMappedWGSL(baseSrc, true)
		if err != nil {
			t.Fatalf("clearcoatMappedWGSL: %v", err)
		}
		ccSrc, err = applyNormalMapWGSLEdits(ccSrc, true)
		if err != nil {
			t.Fatalf("applyNormalMapWGSLEdits(cc): %v", err)
		}
		checkVariant(t, "clearcoat+normal/"+m.label, ccSrc, m.vsm, m.colored, m.decals, m.drop)

		// 2. Feature + lobe-mapped + normal-mapped + vertex-colored.
		featSrc, _ := featureLitShader(false, false, true)
		featSrc, err = lobeMappedFeaturesWGSL(featSrc, true)
		if err != nil {
			t.Fatalf("lobeMappedFeaturesWGSL: %v", err)
		}
		featSrc, err = normalMappedFeaturesWGSL(featSrc, true)
		if err != nil {
			t.Fatalf("normalMappedFeaturesWGSL: %v", err)
		}
		checkVariant(t, "lobe+normal/"+m.label, featSrc, m.vsm, m.colored, m.decals, m.drop)

		// 3. Transmissive (9 textures in Group 2 + 1 in Group 3 = 10).
		transSrc := transmissiveShaderWGSLFor(false, false)
		checkVariant(t, "transmissive/"+m.label, transSrc, m.vsm, m.colored, m.decals, m.drop)

		// 4. Toon & MToon.
		toonSrc := toonShaderWGSL(false, false, false)
		checkVariant(t, "toon/"+m.label, toonSrc, m.vsm, m.colored, m.decals, m.drop)
		mtoonSrc := mtoonShaderWGSL(false, false, true)
		checkVariant(t, "mtoon/"+m.label, mtoonSrc, m.vsm, m.colored, m.decals, m.drop)

		// 5. Terrain (lit).
		terrSrc, _ := terrainShaderWGSLFor(ShadingLit, false, false)
		if m.decals {
			if terrSrc, err = withSceneDecalsTerrainWGSL(terrSrc); err != nil {
				t.Fatalf("withSceneDecalsTerrainWGSL: %v", err)
			}
		}
		checkVariant(t, "terrain/"+m.label, terrSrc, m.vsm, m.colored, false, m.drop)

		// 6. Per-material aux (lit & unlit).
		auxLitSrc, _, _, _ := sceneShaders(ShadingLit, false, false, true)
		checkVariant(t, "perMatAux-lit/"+m.label, auxLitSrc, m.vsm, m.colored, m.decals, m.drop)
		auxUnlitSrc, _, _, _ := sceneShaders(ShadingUnlit, false, false, true)
		checkVariant(t, "perMatAux-unlit/"+m.label, auxUnlitSrc, m.vsm, m.colored, false, m.drop)
	}
}

func TestRendererVSMDryRunSoftnessResetAndPerMatAux(t *testing.T) {
	const sceneYAML = `version: 4
name: VSMDryRun
layers:
  - name: world
    objects:
      - id: sun
        rotX: -1.5707963
        light:
          kind: directional
          intensity: 3
          shadows: true
          shadow: {filter: vsm, softness: 3, colored: true}
      - id: floor
        scaleX: 10
        scaleZ: 10
        mesh: plane
      - id: box
        "y": 1
        mesh: box
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	r, err := NewRenderer(nil, dev, built, RendererOptions{ShadowResolution: 64})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7, Z: 0.01}, math3d.DegToRad(50), 1, 0.5, 25)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{Z: -1})

	// Dry run must report Directional shadow active with positive extent without GPU writes.
	if _, err := r.prepareScene(cam, false); err != nil {
		t.Fatalf("prepareScene(dry): %v", err)
	}
	dryInfo := r.ShadowInfo()
	if !dryInfo.Directional.Active || !(dryInfo.Directional.Extent > 0) {
		t.Fatalf("prepareScene(dry) ShadowInfo.Directional = %+v, want Active=true Extent>0", dryInfo.Directional)
	}

	// Real prepare sets blur radius to Softness=3, then resetting Softness=0 must restore default (1.5).
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene(softness=3): %v", err)
	}
	if got := r.vsmShadow.BlurRadius(); got != 3 {
		t.Fatalf("vsmShadow.BlurRadius() = %v, want 3", got)
	}
	built.Lights[0].Doc.Shadow.Softness = 0
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene(softness=0): %v", err)
	}
	wantDefault := render3d.DefaultVSMShadowConfig().BlurRadius
	if got := r.vsmShadow.BlurRadius(); got != wantDefault {
		t.Fatalf("vsmShadow.BlurRadius() after reset to 0 = %v, want default %v", got, wantDefault)
	}

	// perMatAuxPipelineFor must compile lit and unlit pipelines compatible with VSM + colored shadows Group 1 layout.
	for _, sh := range []Shading{ShadingLit, ShadingUnlit} {
		p := r.perMatAuxPipelineFor(perMatAuxPipeKey{
			shading: sh,
			pipe: perMatPipeKey{
				colorFmt: gpu.FormatRGBA8Unorm,
				depthFmt: gpu.FormatDepth24Plus,
			},
		})
		if p == nil || !p.Valid() {
			t.Fatalf("perMatAuxPipelineFor(%v) returned invalid pipeline under VSM+colored shadows", sh)
		}
	}
}
