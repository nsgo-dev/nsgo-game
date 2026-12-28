package scenemodel_test

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestBuildAndActiveFogVolumes(t *testing.T) {
	yamlSrc := `version: 4
name: fog-scene
layers:
  - name: world
    objects:
      - id: mist-box
        x: 1
        y: 2
        posZ: -4
        scaleX: 8
        scaleY: 3
        scaleZ: 6
        fogVolume:
          shape: box
          density: 0.35
          color: '#88aacc'
          emission: '#000000'
          heightFalloff: 0.5
          edgeFade: 0.2
          anisotropy: 0.3
      - id: portal-cloud
        x: -3
        y: 1.5
        posZ: -6
        scaleX: 2.5
        scaleY: 2.5
        scaleZ: 2.5
        fogVolume:
          shape: ellipsoid
          density: 0.7
          color: '#6655cc'
          emission: '#331155'
      - id: flat-broken
        scaleX: 4
        scaleY: 0
        scaleZ: 4
        fogVolume:
          shape: cylinder
          density: 0.5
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
	if len(built.FogVolumes) != 3 {
		t.Fatalf("len(built.FogVolumes) = %d, want 3", len(built.FogVolumes))
	}

	// flat-broken has scaleY=0 (non-invertible) so ActiveFogVolumes skips it safely.
	active := built.ActiveFogVolumes(nil)
	if len(active) != 2 {
		t.Fatalf("len(active) = %d, want 2 (skipping degenerate scaleY=0)", len(active))
	}
	if active[0].Shape != render3d.FogBox || active[0].Density != 0.35 || active[0].HeightFalloff != 0.5 || active[0].EdgeFade != 0.2 || active[0].Anisotropy != 0.3 {
		t.Fatalf("unexpected active[0]: %+v", active[0])
	}
	if active[1].Shape != render3d.FogEllipsoid || active[1].Density != 0.7 || !(active[1].Emission[2] > 0) {
		t.Fatalf("unexpected active[1]: %+v", active[1])
	}
	// Verify node scale sized the box to 8x3x6 around (1,2,-4).
	bounds := active[0].WorldBounds()
	if bounds.Min != (math3d.Vec3{X: -3, Y: 0.5, Z: -7}) || bounds.Max != (math3d.Vec3{X: 5, Y: 3.5, Z: -1}) {
		t.Fatalf("WorldBounds = %+v, want [-3,0.5,-7]..[5,3.5,-1]", bounds)
	}

	// Hiding a fog volume node excludes it dynamically.
	built.FogVolumes[0].Node.SetVisible(false)
	active = built.ActiveFogVolumes(active[:0])
	if len(active) != 1 || active[0].Shape != render3d.FogEllipsoid {
		t.Fatalf("after hiding mist-box, active = %+v", active)
	}

	// Steady-state ActiveFogVolumes does not allocate when dst has capacity.
	allocs := testing.AllocsPerRun(50, func() {
		active = built.ActiveFogVolumes(active[:0])
	})
	if allocs != 0 {
		t.Errorf("ActiveFogVolumes allocated %v allocs/op, want 0", allocs)
	}
}

const fogVolumesSceneYAML = `version: 4
name: courtyard-fog
environment:
  sky:
    kind: gradient
    zenith: '#1a2744'
    horizon: '#6b7e99'
    ground: '#1c1f24'
  ambientColor: '#a8b8d0'
  ambientIntensity: 0.38
  fog:
    mode: exp
    color: '#4a5a70'
    density: 0.025
  tonemapping: aces
  exposure: 1.05
layers:
  - name: world
    objects:
      - id: main-cam
        x: 0
        y: 2.3
        posZ: 7.5
        rotX: -0.14
        camera:
          fov: 52
          near: 0.1
          far: 80
          current: true
      - id: sun
        rotX: -0.65
        rotY: -0.55
        light:
          kind: directional
          color: '#fff0d8'
          intensity: 2.1
          shadows: true
      - id: floor
        x: 0
        y: -0.1
        posZ: -3
        scaleX: 24
        scaleY: 0.2
        scaleZ: 24
        mesh: box
      - id: pillar-left
        x: -3.2
        y: 1.6
        posZ: -2.2
        scaleX: 0.9
        scaleY: 3.2
        scaleZ: 0.9
        mesh: box
      - id: pillar-center
        x: 0.2
        y: 1.8
        posZ: -4.2
        scaleX: 1.0
        scaleY: 3.6
        scaleZ: 1.0
        mesh: cylinder
      - id: pillar-right
        x: 3.4
        y: 1.6
        posZ: -2.5
        scaleX: 0.9
        scaleY: 3.2
        scaleZ: 0.9
        mesh: box
      - id: back-wall
        x: 0
        y: 2.2
        posZ: -9.5
        scaleX: 14
        scaleY: 4.4
        scaleZ: 0.6
        mesh: box
      - id: swamp-mist
        x: 0
        y: 1.05
        posZ: -2.6
        scaleX: 11.5
        scaleY: 2.1
        scaleZ: 8.5
        fogVolume:
          shape: box
          density: 0.36
          color: '#88b4c8'
          emission: '#0a1c26'
          heightFalloff: 0.75
          edgeFade: 0.22
          anisotropy: 0.35
      - id: portal-orb
        x: -2.6
        y: 1.75
        posZ: -1.1
        scaleX: 2.6
        scaleY: 2.6
        scaleZ: 2.4
        fogVolume:
          shape: ellipsoid
          density: 0.62
          color: '#7766ee'
          emission: '#441888'
          edgeFade: 0.28
          anisotropy: 0.45
      - id: emerald-shaft
        x: 2.7
        y: 2.0
        posZ: -1.4
        scaleX: 2.2
        scaleY: 4.0
        scaleZ: 2.2
        fogVolume:
          shape: cylinder
          density: 0.48
          color: '#55cc99'
          emission: '#103c2a'
          heightFalloff: 0.25
          edgeFade: 0.24
          anisotropy: 0.3
`

func renderFogVolumeScene(t *testing.T, w, h int, includeVolumes bool, testOpts ...nsgotest.Option) *image.RGBA {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(fogVolumesSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !includeVolumes {
		objs := doc.Layers[0].Objects[:0]
		for _, o := range doc.Layers[0].Objects {
			if o.FogVolume == nil {
				objs = append(objs, o)
			}
		}
		doc.Layers[0].Objects = objs
	}

	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(doc, root, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("missing active camera")
	}

	var (
		hdr      *render3d.HDRTarget
		renderer *scenemodel.Renderer
		tmPass   *render3d.ToneMapPass
	)
	allOpts := append([]nsgotest.Option{nsgotest.Size(core.Points(w), core.Points(h)), nsgotest.ManualFrames()}, testOpts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "viewport",
			Style:  core.Style{Width: core.Pt(core.Points(w)), Height: core.Pt(core.Points(h))},
			OnReady: func(dev *gpu.Device) {
				var err error
				hdr, err = render3d.NewHDRTarget(cx, dev, render3d.HDRTargetDesc{
					Label:       "sm.fv.hdr",
					Width:       uint32(w),
					Height:      uint32(h),
					DepthFormat: gpu.FormatDepth32Float,
				})
				if err != nil {
					t.Fatalf("NewHDRTarget: %v", err)
				}
				renderer, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
					Label:                  "sm.fv",
					ColorFormat:            gpu.FormatRGBA16Float,
					DepthFormat:            gpu.FormatDepth32Float,
					LinearOutput:           true,
					FogVolumeShadowSamples: 4,
				})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				renderer.SetViewport(float32(w), float32(h))
				tmPass, err = render3d.NewToneMapPass(cx, dev, render3d.ToneMapPassDesc{
					Label:        "sm.fv.tm",
					TargetFormat: dev.SurfaceFormat(),
				})
				if err != nil {
					t.Fatalf("NewToneMapPass: %v", err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				dev := frame.Device()
				if _, err := renderer.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				renderer.RecordScene(frame, hdr.RenderPassDesc(core.RGB(0x000000), 1))
				p1 := frame.BeginRenderPass(gpu.RenderPassDesc{Label: "sm.fv.display"})
				p1.ClearColor(core.RGB(0x000000))
				if err := tmPass.DrawTarget(p1, dev, hdr, built.Environment.ToneMap); err != nil {
					t.Fatalf("ToneMapPass.DrawTarget: %v", err)
				}
				p1.End()
				frame.Submit()
			},
		})
	}, allOpts...)
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	return img
}

func TestRendererLocalFogVolumesComposeOverGlobalFog(t *testing.T) {
	const (
		w = 160
		h = 90
	)
	before := renderFogVolumeScene(t, w, h, false)
	afterFull := renderFogVolumeScene(t, w, h, true)
	afterNoCompute := renderFogVolumeScene(t, w, h, true, nsgotest.NoGPUCompute())

	// Full and WebGL2/GLES3 (NoGPUCompute) profiles must match identically.
	diffProf := 0
	for y := range h {
		for x := range w {
			if afterFull.RGBAAt(x, y) != afterNoCompute.RGBAAt(x, y) {
				diffProf++
			}
		}
	}
	if diffProf > 0 {
		t.Fatalf("full vs NoGPUCompute differed at %d pixels", diffProf)
	}

	// Local fog volumes must visibly change the scene over global fog:
	// left region gains violet portal glow, right region gains emerald shaft tint,
	// while upper sky stays identical (global sky untouched outside volumes).
	changed := 0
	for y := range h {
		for x := range w {
			if before.RGBAAt(x, y) != afterFull.RGBAAt(x, y) {
				changed++
			}
		}
	}
	if changed < (w*h)/5 {
		t.Fatalf("expected substantial visual change from local fog volumes, only %d/%d pixels changed", changed, w*h)
	}
	skyBefore := before.RGBAAt(w/2, 2)
	skyAfter := afterFull.RGBAAt(w/2, 2)
	if skyBefore != skyAfter {
		t.Errorf("upper sky outside fog volumes changed: before=%v after=%v", skyBefore, skyAfter)
	}

	// Optional before/after screenshot generation when FOG_VOLUME_SCREENSHOT_DIR is set.
	if outDir := os.Getenv("FOG_VOLUME_SCREENSHOT_DIR"); outDir != "" {
		const (
			sw = 400
			sh = 225
		)
		shotBefore := renderFogVolumeScene(t, sw, sh, false)
		shotAfter := renderFogVolumeScene(t, sw, sh, true)
		if err := gametest.WritePNG(filepath.Join(outDir, "before.png"), shotBefore); err != nil {
			t.Fatalf("write before.png: %v", err)
		}
		if err := gametest.WritePNG(filepath.Join(outDir, "after.png"), shotAfter); err != nil {
			t.Fatalf("write after.png: %v", err)
		}
	}
}

func TestRendererFogVolumesInterleaveWithTransparentMeshAndClose(t *testing.T) {
	const (
		w = 64
		h = 48
	)
	renderInterleaved := func(glassZ float32) *image.RGBA {
		fsys := fstest.MapFS{
			"mats/red_glass.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: RedGlass\nbaseColor: '#ff2222'\nopacity: 0.65\nroughness: 0.4\n")},
		}
		yamlSrc := `version: 4
name: interleave
environment:
  ambientColor: '#ffffff'
  ambientIntensity: 1.0
layers:
  - name: world
    objects:
      - id: cam
        posZ: 4
        camera:
          fov: 50
          near: 0.1
          far: 50
          current: true
      - id: red-glass
        posZ: -2
        scaleX: 4
        scaleY: 4
        scaleZ: 0.2
        mesh: box
        material: mats/red_glass.material.yaml
      - id: blue-fog
        posZ: -5
        scaleX: 4
        scaleY: 4
        scaleZ: 2
        fogVolume:
          shape: box
          density: 1.8
          color: '#1133ff'
`
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		doc.Layers[0].Objects[1].PosZ = glassZ
		root := scene3d.NewNode("root")
		built, err := scenemodel.Build(doc, root, scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cam, ok := built.ActiveCamera(float32(w) / float32(h))
		if !ok {
			t.Fatal("missing active camera")
		}
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
		defer sr.Close()
		dev := sr.Device()
		hdr, err := render3d.NewHDRTarget(nil, dev, render3d.HDRTargetDesc{
			Label:       "interleave.hdr",
			Width:       w,
			Height:      h,
			DepthFormat: gpu.FormatDepth32Float,
		})
		if err != nil {
			t.Fatalf("NewHDRTarget: %v", err)
		}
		defer hdr.Close()
		renderer, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:        "interleave",
			ColorFormat:  gpu.FormatRGBA16Float,
			DepthFormat:  gpu.FormatDepth32Float,
			LinearOutput: true,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		renderer.SetViewport(float32(w), float32(h))
		tmPass, err := render3d.NewToneMapPass(nil, dev, render3d.ToneMapPassDesc{
			Label:        "interleave.tm",
			TargetFormat: dev.SurfaceFormat(),
		})
		if err != nil {
			t.Fatalf("NewToneMapPass: %v", err)
		}
		defer tmPass.Close()

		if _, err := renderer.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		if !renderer.HasFogVolumes() {
			t.Fatal("expected HasFogVolumes() == true")
		}
		enc := dev.BeginEncoder()
		renderer.RecordScene(enc, hdr.RenderPassDesc(core.RGB(0x000000), 1))
		p := enc.BeginRenderPass(gpu.RenderPassDesc{Label: "interleave.display"})
		p.ClearColor(core.RGB(0x000000))
		if err := tmPass.DrawTarget(p, dev, hdr, render3d.ToneMapOptions{Operator: render3d.ToneMapNone, Exposure: 1}); err != nil {
			t.Fatalf("ToneMapPass.DrawTarget: %v", err)
		}
		p.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		// Close must cleanly release FogVolumePass and be idempotent.
		if err := renderer.Close(); err != nil {
			t.Fatalf("Close 1: %v", err)
		}
		if err := renderer.Close(); err != nil {
			t.Fatalf("Close 2: %v", err)
		}
		if renderer.HasFogVolumes() {
			t.Fatal("expected HasFogVolumes() == false after Close")
		}
		src := sr.Image()
		out := image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
		return out
	}

	// Glass in front of blue fog (z=-2 vs z=-5): red glass composites over blue fog.
	glassInFront := renderInterleaved(-2).RGBAAt(w/2, h/2)
	// Glass behind blue fog (z=-8 vs z=-5): blue fog composites over red glass.
	glassBehind := renderInterleaved(-8).RGBAAt(w/2, h/2)
	if glassInFront.R <= glassBehind.R+40 {
		t.Fatalf("expected interleaved back-to-front sorting (red stronger when glass in front): front=%v behind=%v", glassInFront, glassBehind)
	}
	if glassBehind.B <= glassInFront.B+20 {
		t.Fatalf("expected blue fog stronger when in front of glass: front=%v behind=%v", glassInFront, glassBehind)
	}
}

// TestRendererRefusesMultisampledFogVolumes checks NewRenderer reports an error instead of drawing nothing when a Built with local fog volumes asks for a multisampled renderer, whose scene depth the fog volume pass cannot sample (#3083).
func TestRendererRefusesMultisampledFogVolumes(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "mist", ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(2), FogVolume: &sceneformat.FogVolumeDoc{}},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.FogVolumes) == 0 {
		t.Fatal("Build made no fog volume")
	}
	sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus, SampleCount: 4})
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{SampleCount: 4})
	if err == nil {
		_ = r.Close()
		t.Fatal("NewRenderer with SampleCount 4 and fog volumes succeeded, want an error")
	}
}
