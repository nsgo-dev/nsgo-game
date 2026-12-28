package scenemodel_test

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const campfireSmokeSceneYAML = `version: 4
name: campfire
layers:
  - name: world
    objects:
      - id: cam
        y: 1.6
        posZ: 6
        rotX: -0.1
        camera:
          fov: 50
          near: 0.1
          far: 50
          current: true
      - id: sun
        rotX: -0.7
        rotY: -0.5
        light:
          kind: directional
          intensity: 1.5
      - id: ground
        y: -0.1
        scaleX: 10
        scaleY: 0.2
        scaleZ: 10
        mesh: box
      - id: fire-source
        y: 0.15
        scaleX: 0.5
        scaleY: 0.3
        scaleZ: 0.5
      - id: plume
        y: 1.5
        scaleX: 2
        scaleY: 3
        scaleZ: 2
        smokeDomain:
          resolution: 64
          stepRate: 24
          seed: 7
          boundary: open
          buoyancy: 1.0
          heatBuoyancy: 2.0
          vorticity: 0.3
          dissipation: 0.2
          cooling: 1.5
          density: 4
          color: '#9a9a9a'
          fire:
            ignition: 0.6
            emissionRamp: ['#000000', '#ff5a10', '#ffd27a']
          sources:
            - object: fire-source
              shape: sphere
              rate: 2
              temperature: 1
              velocity: [0, 0.5, 0]
`

const smokeOnlySelfShadowSceneYAML = `version: 4
name: smoke-self-shadow
environment:
  sky:
    kind: color
    color: '#1b2638'
  ambientColor: '#485870'
  ambientIntensity: 0.18
layers:
  - name: world
    objects:
      - id: cam
        y: 1.5
        posZ: 5.5
        camera:
          fov: 50
          near: 0.1
          far: 50
          current: true
      - id: sun
        rotX: -0.15
        rotY: -1.35
        light:
          kind: directional
          color: '#fff6e8'
          intensity: 2.4
      - id: ground
        y: -0.1
        scaleX: 10
        scaleY: 0.2
        scaleZ: 10
        mesh: box
      - id: emitter
        y: 0.45
        scaleX: 0.7
        scaleY: 0.5
        scaleZ: 0.7
      - id: smoke
        y: 1.5
        scaleX: 2.4
        scaleY: 3.0
        scaleZ: 2.4
        smokeDomain:
          resolution: 40
          stepRate: 24
          seed: 11
          boundary: open
          buoyancy: 1.6
          heatBuoyancy: 0
          vorticity: 0.25
          dissipation: 0.1
          density: 5.5
          color: '#cfd4dc'
          anisotropy: 0.25
          sources:
            - object: emitter
              shape: sphere
              rate: 3.0
              temperature: 0
              velocity: [0, 0.6, 0]
`

const cameraInsideSmokeSceneYAML = `version: 4
name: smoke-camera-inside
environment:
  sky:
    kind: color
    color: '#141a24'
  ambientColor: '#90a4be'
  ambientIntensity: 0.5
layers:
  - name: world
    objects:
      - id: cam
        x: 0
        y: 1.3
        posZ: 0.7
        camera:
          fov: 60
          near: 0.05
          far: 50
          current: true
      - id: sun
        rotX: -0.7
        rotY: -0.4
        light:
          kind: directional
          intensity: 1.8
      - id: ground
        y: -0.1
        scaleX: 12
        scaleY: 0.2
        scaleZ: 12
        mesh: box
      - id: emitter
        y: 0.8
        posZ: -0.5
        scaleX: 1.2
        scaleY: 1.0
        scaleZ: 1.2
      - id: volume
        y: 1.5
        scaleX: 4
        scaleY: 3
        scaleZ: 4
        smokeDomain:
          resolution: 32
          stepRate: 24
          seed: 3
          boundary: open
          buoyancy: 1.0
          vorticity: 0.2
          dissipation: 0.1
          density: 4.0
          color: '#b8c4d0'
          sources:
            - object: emitter
              shape: sphere
              rate: 2.5
              velocity: [0, 0.4, 0]
`

func renderSmokeSceneHDR(t *testing.T, built *scenemodel.Built, w, h int) *image.RGBA {
	t.Helper()
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("missing active camera")
	}
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	defer sr.Close()
	dev := sr.Device()

	post, err := scenemodel.NewPostTarget(nil, dev, built, scenemodel.PostTargetOptions{
		Label:        "smoke.post",
		Width:        w,
		Height:       h,
		TargetFormat: gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewPostTarget: %v", err)
	}
	defer post.Close()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:        "smoke.renderer",
		ColorFormat:  post.ColorFormat(),
		DepthFormat:  post.DepthFormat(),
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(float32(w), float32(h))
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, post.RenderPassDesc(r.ClearColor(core.RGB(0x000000))))
	p := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "smoke.display",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
	})
	if err := post.Resolve(p); err != nil {
		p.End()
		t.Fatalf("post.Resolve: %v", err)
	}
	p.End()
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

func TestSmokeDomainSeekTimeByteIdenticalAndBuiltSeekTime(t *testing.T) {
	yamlSrc := `version: 4
name: two-domains
layers:
  - name: world
    objects:
      - id: src-a
        y: 0.2
        scaleX: 0.5
        scaleY: 0.4
        scaleZ: 0.5
      - id: dom-a
        y: 1.0
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        smokeDomain:
          resolution: 20
          stepRate: 24
          seed: 7
          boundary: open
          buoyancy: 1.0
          heatBuoyancy: 2.0
          vorticity: 0.3
          dissipation: 0.2
          cooling: 1.5
          density: 4
          sources:
            - object: src-a
              shape: sphere
              rate: 2
              temperature: 1
              velocity: [0, 0.5, 0]
      - id: dom-b
        x: 4
        y: 1.0
        scaleX: 2
        scaleY: 2
        scaleZ: 2
        smokeDomain:
          resolution: 16
          stepRate: 24
          seed: 19
          boundary: closed
          buoyancy: 1.0
          density: 3
          sources:
            - object: src-a
              shape: box
              rate: 1
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	builtRewind, err := scenemodel.Build(doc, scene3d.NewNode("root1"), nil)
	if err != nil {
		t.Fatalf("Build 1: %v", err)
	}
	builtFresh, err := scenemodel.Build(doc, scene3d.NewNode("root2"), nil)
	if err != nil {
		t.Fatalf("Build 2: %v", err)
	}
	if len(builtRewind.SmokeDomains) != 2 {
		t.Fatalf("len(SmokeDomains) = %d, want 2", len(builtRewind.SmokeDomains))
	}

	// Seek forward to 2.0s (48 steps), then rewind to 0.75s (18 steps, between checkpoints 12 and 24).
	builtRewind.SeekTime(2 * time.Second)
	if builtRewind.SmokeDomains[0].StepCount() != 48 || builtRewind.SmokeDomains[1].StepCount() != 48 {
		t.Fatalf("Built.SeekTime(2s) step counts = (%d, %d), want (48, 48)",
			builtRewind.SmokeDomains[0].StepCount(), builtRewind.SmokeDomains[1].StepCount())
	}
	builtRewind.SeekTime(750 * time.Millisecond)

	// Fresh scene seeked straight to 0.75s.
	builtFresh.SeekTime(750 * time.Millisecond)

	d1 := builtRewind.SmokeDomains[0].Sim()
	d2 := builtFresh.SmokeDomains[0].Sim()
	if d1.Hash() != d2.Hash() {
		t.Fatalf("rewound SeekTime(0.75s) hash 0x%016x != fresh hash 0x%016x", d1.Hash(), d2.Hash())
	}
	if !slices.Equal(d1.Density(), d2.Density()) || !slices.Equal(d1.Temperature(), d2.Temperature()) {
		t.Fatal("rewound SeekTime(0.75s) density/temperature grids differ from fresh seek")
	}

	// Hidden domain does not step.
	builtFresh.SmokeDomains[1].Node.SetVisible(false)
	prevStep := builtFresh.SmokeDomains[1].StepCount()
	builtFresh.SeekTime(1500 * time.Millisecond)
	if builtFresh.SmokeDomains[1].StepCount() != prevStep {
		t.Fatalf("hidden smoke domain stepped from %d to %d", prevStep, builtFresh.SmokeDomains[1].StepCount())
	}
	if builtFresh.SmokeDomains[0].StepCount() != 36 {
		t.Fatalf("visible smoke domain step = %d, want 36", builtFresh.SmokeDomains[0].StepCount())
	}
}

func TestSmokeDomainMovingSourceChangesInjection(t *testing.T) {
	yamlSrc := `version: 4
name: moving-source
layers:
  - name: world
    objects:
      - id: torch
        x: -0.6
        y: 0.5
        scaleX: 0.4
        scaleY: 0.4
        scaleZ: 0.4
      - id: domain
        y: 1.0
        scaleX: 2.0
        scaleY: 2.0
        scaleZ: 2.0
        smokeDomain:
          resolution: 20
          stepRate: 24
          seed: 5
          boundary: open
          buoyancy: 0.8
          density: 3
          sources:
            - object: torch
              shape: sphere
              rate: 3
              temperature: 0.5
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	dom := built.SmokeDomains[0]
	torchNode := built.Objects["torch"]

	// Step for 0.25s with torch on the left (x = -0.6).
	dom.SeekTime(250 * time.Millisecond)
	cBefore := dom.Sim().DensityCentroid()

	// Move torch to the right (x = +0.6), as an actor track would between steps.
	torchNode.SetPosition(math3d.Vec3{X: 0.6, Y: 0.5, Z: 0})
	dom.SeekTime(750 * time.Millisecond)
	cAfter := dom.Sim().DensityCentroid()

	if !(cBefore[0] < -0.15) {
		t.Fatalf("expected left-side density before moving source, got centroid X=%.4f", cBefore[0])
	}
	if !(cAfter[0] > cBefore[0]+0.2) {
		t.Fatalf("expected centroid to move right after moving source node: before=%.4f after=%.4f", cBefore[0], cAfter[0])
	}
}

func TestRendererSmokeDomainErrorWithoutTexture3D(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(campfireSmokeSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	doc.Layers[0].Objects[4].SmokeDomain.Resolution = 16
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	no3D := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{Features: &gpu.Features{Depth32Float: true}})
	defer no3D.Close()
	if no3D.Device().SupportsTexture3D() {
		t.Fatal("expected SupportsTexture3D == false")
	}
	r, err := scenemodel.NewRenderer(nil, no3D.Device(), built, scenemodel.RendererOptions{})
	if err == nil {
		_ = r.Close()
		t.Fatal("NewRenderer with smoke domain and no Texture3D succeeded, want clear error")
	}
	if !strings.Contains(err.Error(), "3D texture") && !strings.Contains(err.Error(), "SupportsTexture3D") {
		t.Fatalf("expected clear 3D texture error, got: %v", err)
	}
}

func TestRendererNoSmokeDomainsAllocatesNo3DTexturesOrDensityPipeline(t *testing.T) {
	// Analytic fog volume scene (no smoke domains).
	doc, err := sceneformat.Parse([]byte(fogVolumesSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(160.0 / 90.0)
	if !ok {
		t.Fatal("missing camera")
	}
	sr := gpu.NewSoftwareRenderer(64, 48, gpu.FormatDepth32Float)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(64, 48)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if r.HasSmokeDomains() {
		t.Fatal("analytic-only scene must allocate no 3D smoke textures")
	}
	if r.HasDensityFogPipeline() {
		t.Fatal("analytic-only scene must not compile the density ray-march pipeline variant")
	}
}

func TestRendererSmokeDomainUploadsOnlyWhenStepped(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(campfireSmokeSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	doc.Layers[0].Objects[4].SmokeDomain.Resolution = 16
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(64.0 / 48.0)
	if !ok {
		t.Fatal("missing camera")
	}
	sr := gpu.NewSoftwareRenderer(64, 48, gpu.FormatDepth32Float)
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(64, 48)

	built.SeekTime(250 * time.Millisecond)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene 1: %v", err)
	}
	if got := r.SmokeDomainUploadCount(0); got != 1 {
		t.Fatalf("upload count after frame 1 = %d, want 1", got)
	}
	// Second frame at same simulation time must not re-upload.
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene 2: %v", err)
	}
	if got := r.SmokeDomainUploadCount(0); got != 1 {
		t.Fatalf("upload count without stepping = %d, want 1", got)
	}
	// Advancing simulation time triggers one fresh upload.
	built.SeekTime(500 * time.Millisecond)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene 3: %v", err)
	}
	if got := r.SmokeDomainUploadCount(0); got != 2 {
		t.Fatalf("upload count after stepping = %d, want 2", got)
	}
	// Repeating again at 500ms stays at 2.
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene 4: %v", err)
	}
	if got := r.SmokeDomainUploadCount(0); got != 2 {
		t.Fatalf("upload count after repeat at 500ms = %d, want 2", got)
	}
}

func TestRendererSmokeDomainGoldenRenders(t *testing.T) {
	const (
		w = 160
		h = 120
	)

	// 1. Campfire scene at 0.5 s and 2.0 s (rising, swirling smoke with emissive fire at the base).
	campfireDoc, err := sceneformat.Parse([]byte(campfireSmokeSceneYAML))
	if err != nil {
		t.Fatalf("Parse campfire: %v", err)
	}
	builtCamp, err := scenemodel.Build(campfireDoc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build campfire: %v", err)
	}
	builtCamp.SeekTime(500 * time.Millisecond)
	img05 := renderSmokeSceneHDR(t, builtCamp, w, h)
	assertReference(t, gametest.GoldenPath("", "smoke_campfire_0_5s"), img05)

	builtCamp.SeekTime(2 * time.Second)
	img20 := renderSmokeSceneHDR(t, builtCamp, w, h)
	assertReference(t, gametest.GoldenPath("", "smoke_campfire_2_0s"), img20)

	// Verify fire emission is visible at the base and smoke rises higher at 2.0s than at 0.5s.
	upperSmoke05 := regionMeanLuma(img05, 65, 25, 95, 55)
	upperSmoke20 := regionMeanLuma(img20, 65, 25, 95, 55)
	if !(upperSmoke20 > upperSmoke05+3) {
		t.Errorf("expected taller rising smoke plume at 2.0s than 0.5s: upper luma 0.5s=%.2f 2.0s=%.2f", upperSmoke05, upperSmoke20)
	}
	fireMaxWarmth := 0
	for y := 65; y < 105; y++ {
		for x := 60; x < 100; x++ {
			c := img20.RGBAAt(x, y)
			if diff := int(c.R) - int(c.B); diff > fireMaxWarmth {
				fireMaxWarmth = diff
			}
		}
	}
	if fireMaxWarmth < 40 {
		t.Errorf("expected bright warm fire emission at campfire base, max (R-B) = %d", fireMaxWarmth)
	}

	// 2. Smoke-only domain lit from the side by a directional light showing self-shadowing.
	smokeOnlyDoc, err := sceneformat.Parse([]byte(smokeOnlySelfShadowSceneYAML))
	if err != nil {
		t.Fatalf("Parse smoke-only: %v", err)
	}
	builtSmokeOnly, err := scenemodel.Build(smokeOnlyDoc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build smoke-only: %v", err)
	}
	builtSmokeOnly.SeekTime(1500 * time.Millisecond)
	imgSmokeOnly := renderSmokeSceneHDR(t, builtSmokeOnly, w, h)
	assertReference(t, gametest.GoldenPath("", "smoke_only_self_shadow"), imgSmokeOnly)

	// Directional light with rotY=-1.35 shines from -X toward +X, so the left half of the plume is sunlit and the right half is self-shadowed.
	leftLuma := regionMeanLuma(imgSmokeOnly, 55, 35, 78, 85)
	rightLuma := regionMeanLuma(imgSmokeOnly, 82, 35, 105, 85)
	if !(leftLuma > rightLuma+4) {
		t.Errorf("expected directional self-shadowing (sunlit left brighter than shadowed right): left=%.2f right=%.2f", leftLuma, rightLuma)
	}

	// 3. Camera inside the domain.
	insideDoc, err := sceneformat.Parse([]byte(cameraInsideSmokeSceneYAML))
	if err != nil {
		t.Fatalf("Parse inside: %v", err)
	}
	builtInside, err := scenemodel.Build(insideDoc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build inside: %v", err)
	}
	builtInside.SeekTime(1 * time.Second)
	imgInside := renderSmokeSceneHDR(t, builtInside, w, h)
	assertReference(t, gametest.GoldenPath("", "smoke_camera_inside"), imgInside)

	// Center of frame must show visible interior smoke over dark background (#141a24, luma ~24).
	centerLuma := regionMeanLuma(imgInside, 50, 40, 110, 90)
	if !(centerLuma >= 35) {
		t.Errorf("expected visible interior smoke when camera is inside domain, center luma=%.2f", centerLuma)
	}

	// Optional before/after doc screenshots when SMOKE_SCREENSHOT_DIR is set.
	if outDir := os.Getenv("SMOKE_SCREENSHOT_DIR"); outDir != "" {
		const (
			sw = 400
			sh = 300
		)
		// Before: campfire scene without smokeDomain.
		noSmokeDoc := campfireDoc.Clone()
		noSmokeDoc.Layers[0].Objects[4].SmokeDomain = nil
		builtBefore, err := scenemodel.Build(noSmokeDoc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("Build before: %v", err)
		}
		shotBefore := renderSmokeSceneHDR(t, builtBefore, sw, sh)

		builtAfter, err := scenemodel.Build(campfireDoc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("Build after: %v", err)
		}
		builtAfter.SeekTime(2 * time.Second)
		shotAfter := renderSmokeSceneHDR(t, builtAfter, sw, sh)

		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		if err := gametest.WritePNG(filepath.Join(outDir, "before.png"), shotBefore); err != nil {
			t.Fatalf("write before.png: %v", err)
		}
		if err := gametest.WritePNG(filepath.Join(outDir, "after.png"), shotAfter); err != nil {
			t.Fatalf("write after.png: %v", err)
		}
	}
}

func TestRenderImageWithSmokeDomainAndTime(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(campfireSmokeSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	doc.Layers[0].Objects[4].SmokeDomain.Resolution = 24
	img0, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{
		Width:  96,
		Height: 72,
		Time:   0,
	})
	if err != nil {
		t.Fatalf("RenderImage t=0: %v", err)
	}
	img1, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{
		Width:  96,
		Height: 72,
		Time:   time.Second,
	})
	if err != nil {
		t.Fatalf("RenderImage t=1s: %v", err)
	}
	diff := 0
	for y := range 72 {
		for x := range 96 {
			if img0.RGBAAt(x, y) != img1.RGBAAt(x, y) {
				diff++
			}
		}
	}
	if diff < 100 {
		t.Fatalf("expected RenderImage(Time=1s) to visibly draw smoke/fire compared to t=0, only %d pixels changed", diff)
	}
}

func regionMeanLuma(img *image.RGBA, x0, y0, x1, y1 int) float64 {
	var sum float64
	var count int
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			sum += 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}
