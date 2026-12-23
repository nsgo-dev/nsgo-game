package lightbake_test

import (
	"image"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const parityPBRShaderGraphYAML = `version: 1
name: parity-pbr
outputMode: pbr
params:
  - name: baseA
    type: color
    default: [0.7, 0.15, 0.1, 1]
  - name: baseB
    type: color
    default: [0.1, 0.65, 0.25, 1]
  - name: rough
    type: float
    default: [0.85]
  - name: rimScale
    type: float
    default: [0.6]
nodes:
  - id: guv
    kind: generatedUV
  - id: guv_s
    kind: split
  - id: p_a
    kind: param
    param: baseA
  - id: p_b
    kind: param
    param: baseB
  - id: p_r
    kind: param
    param: rough
  - id: p_rim
    kind: param
    param: rimScale
  - id: mix_alb
    kind: mix
  - id: fres
    kind: fresnel
    inputs:
      power: [3]
  - id: rim_val
    kind: mul
  - id: rim_rgb
    kind: combine
    outputType: vec3
  - id: out
    kind: outputPBR
edges:
  - fromNode: guv
    fromSocket: out
    toNode: guv_s
    toSocket: in
  - fromNode: p_a
    fromSocket: rgb
    toNode: mix_alb
    toSocket: a
  - fromNode: p_b
    fromSocket: rgb
    toNode: mix_alb
    toSocket: b
  - fromNode: guv_s
    fromSocket: "x"
    toNode: mix_alb
    toSocket: t
  - fromNode: mix_alb
    fromSocket: out
    toNode: out
    toSocket: albedo
  - fromNode: p_r
    fromSocket: out
    toNode: out
    toSocket: roughness
  - fromNode: fres
    fromSocket: out
    toNode: rim_val
    toSocket: a
  - fromNode: p_rim
    fromSocket: out
    toNode: rim_val
    toSocket: b
  - fromNode: rim_val
    fromSocket: out
    toNode: rim_rgb
    toSocket: x
  - fromNode: rim_val
    fromSocket: out
    toNode: rim_rgb
    toSocket: y
  - fromNode: rim_val
    fromSocket: out
    toNode: rim_rgb
    toSocket: z
  - fromNode: rim_rgb
    fromSocket: out
    toNode: out
    toSocket: emissive
`

const parityUnlitShaderGraphYAML = `version: 1
name: parity-unlit
outputMode: unlit
params:
  - name: tint
    type: color
    default: [0.2, 0.7, 0.9, 1]
  - name: timeWeight
    type: float
    default: [0.1]
nodes:
  - id: p_tint
    kind: param
    param: tint
  - id: p_tw
    kind: param
    param: timeWeight
  - id: t
    kind: time
  - id: ornd
    kind: objectRandom
  - id: t_mul
    kind: mul
  - id: add_g
    kind: add
  - id: tint_s
    kind: split
  - id: out_rgb
    kind: combine
    outputType: vec3
  - id: out
    kind: outputUnlit
edges:
  - fromNode: p_tint
    fromSocket: out
    toNode: tint_s
    toSocket: in
  - fromNode: t
    fromSocket: out
    toNode: t_mul
    toSocket: a
  - fromNode: p_tw
    fromSocket: out
    toNode: t_mul
    toSocket: b
  - fromNode: ornd
    fromSocket: out
    toNode: add_g
    toSocket: a
  - fromNode: t_mul
    fromSocket: out
    toNode: add_g
    toSocket: b
  - fromNode: tint_s
    fromSocket: r
    toNode: out_rgb
    toSocket: x
  - fromNode: add_g
    fromSocket: out
    toNode: out_rgb
    toSocket: y
  - fromNode: tint_s
    fromSocket: b
    toNode: out_rgb
    toSocket: z
  - fromNode: out_rgb
    fromSocket: out
    toNode: out
    toSocket: color
`

func renderSceneSoftware(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, w, h int) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "sg-parity"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(float32(w), float32(h))
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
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
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func TestNodeMaterialRasterizerAndRenderCameraParity(t *testing.T) {
	mfs := fstest.MapFS{
		"materials/pbr.shadergraph.yaml":   {Data: []byte(parityPBRShaderGraphYAML)},
		"materials/unlit.shadergraph.yaml": {Data: []byte(parityUnlitShaderGraphYAML)},
		"materials/pbr.material.yaml": {Data: []byte(`type: material
version: 1
shaderGraph: materials/pbr.shadergraph.yaml
params:
  color:
    baseA: "#c83020"
    baseB: "#20b050"
  float:
    rough: 0.9
    rimScale: 0.4
`)},
		"materials/unlit.material.yaml": {Data: []byte(`type: material
version: 1
shaderGraph: materials/unlit.shadergraph.yaml
params:
  color:
    tint: "#4080e0"
  float:
    timeWeight: 0.1
`)},
	}

	const sceneYAML = `version: 4
environment:
  tonemapping: none
  exposure: 1
layers:
  - name: world
    objects:
      - id: lit_box
        mesh: box
        x: -0.9
        material: materials/pbr.material.yaml
      - id: unlit_box
        mesh: box
        x: 0.9
        material: materials/unlit.material.yaml
        localMaterial: true
      - id: sun
        rotX: -0.5
        rotY: 0.3
        light:
          kind: directional
          color: "#ffffff"
          intensity: 2.5
      - id: cam
        posZ: 4.5
        camera:
          fov: 40
          current: true
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.SeekTime(2 * time.Second)

	const w, h = 64, 48
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("no active camera")
	}

	rast := renderSceneSoftware(t, built, cam, w, h)
	pt, err := lightbake.RenderCameraImage(built, cam, lightbake.CameraRenderOptions{
		Width:   w,
		Height:  h,
		Samples: 16,
		Bounces: 1,
		Seed:    7,
	})
	if err != nil {
		t.Fatalf("RenderCameraImage: %v", err)
	}

	// Compare interior pixels of both boxes (avoiding silhouette edges where AA differs).
	checkRegion := func(name string, x0, y0, x1, y1 int, maxMeanDiff float64) {
		t.Helper()
		var sum float64
		var count int
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				rc := rast.RGBAAt(x, y)
				pc := pt.RGBAAt(x, y)
				dr := math.Abs(float64(rc.R)-float64(pc.R)) / 255
				dg := math.Abs(float64(rc.G)-float64(pc.G)) / 255
				db := math.Abs(float64(rc.B)-float64(pc.B)) / 255
				sum += (dr + dg + db) / 3
				count++
			}
		}
		mean := sum / float64(count)
		if !(mean <= maxMeanDiff) {
			t.Fatalf("%s rasterizer vs RenderCamera mean channel diff = %.4f (limit %.4f); center rast=%v pt=%v",
				name, mean, maxMeanDiff, rast.RGBAAt((x0+x1)/2, (y0+y1)/2), pt.RGBAAt((x0+x1)/2, (y0+y1)/2))
		}
	}

	// Left box (PBR with GeneratedUV gradient + Fresnel emissive rim) and right box (Unlit with ObjectRandom + Time).
	checkRegion("lit_box", 14, 18, 24, 30, 0.08)
	checkRegion("unlit_box", 40, 18, 50, 30, 0.04)

	// Verify GeneratedUV gradient actually varies across lit_box (left side redder, right side greener) in RenderCamera.
	leftPx := pt.RGBAAt(14, 24)
	rightPx := pt.RGBAAt(24, 24)
	if leftPx.R <= leftPx.G || rightPx.G <= rightPx.R {
		t.Fatalf("lit_box GeneratedUV gradient not visible in RenderCamera: left=%v right=%v", leftPx, rightPx)
	}
	_ = math3d.Vec3{}
}

func TestRenderCameraNodeMaterialAlphaMaskAndPerObjectOverrides(t *testing.T) {
	const maskGraph = `version: 1
name: alpha-mask-test
outputMode: unlit
alphaMode: mask
alphaCutoff: 0.5
params:
  - name: tint
    type: color
    default: [0.9, 0.2, 0.2, 1]
  - name: cut
    type: float
    default: [0.5]
nodes:
  - id: guv
    kind: generatedUV
  - id: guv_s
    kind: split
  - id: p_tint
    kind: param
    param: tint
  - id: p_cut
    kind: param
    param: cut
  - id: mask
    kind: step
  - id: out
    kind: outputUnlit
edges:
  - fromNode: guv
    fromSocket: out
    toNode: guv_s
    toSocket: in
  - fromNode: p_cut
    fromSocket: out
    toNode: mask
    toSocket: edge
  - fromNode: guv_s
    fromSocket: "x"
    toNode: mask
    toSocket: x
  - fromNode: p_tint
    fromSocket: rgb
    toNode: out
    toSocket: color
  - fromNode: mask
    fromSocket: out
    toNode: out
    toSocket: opacity
`
	mfs := fstest.MapFS{
		"materials/mask.shadergraph.yaml": {Data: []byte(maskGraph)},
		"materials/mask.material.yaml": {Data: []byte(`type: material
version: 1
shaderGraph: materials/mask.shadergraph.yaml
`)},
		"materials/back.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#20c040'\nunlit: true\n")},
	}
	const sceneYAML = `version: 4
environment:
  tonemapping: none
  exposure: 1
layers:
  - name: world
    objects:
      - id: front_panel
        mesh: box
        scaleX: 2
        scaleY: 2
        scaleZ: 0.05
        material: materials/mask.material.yaml
        shaderParams:
          color:
            tint: "#e03030"
          float:
            cut: 0.5
      - id: back_wall
        mesh: box
        posZ: -1
        scaleX: 4
        scaleY: 4
        scaleZ: 0.1
        material: materials/back.material.yaml
      - id: cam
        posZ: 3.5
        camera:
          fov: 45
          current: true
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 48, 32
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("no active camera")
	}
	pt, err := lightbake.RenderCameraImage(built, cam, lightbake.CameraRenderOptions{
		Width:   w,
		Height:  h,
		Samples: 8,
		Bounces: 1,
		Seed:    11,
	})
	if err != nil {
		t.Fatalf("RenderCameraImage: %v", err)
	}
	// Left half of front_panel (generatedUV.x < 0.5) is masked out -> green back_wall shows through.
	// Right half of front_panel (generatedUV.x >= 0.5) is opaque -> red front_panel shows.
	leftPx := pt.RGBAAt(18, h/2)
	rightPx := pt.RGBAAt(30, h/2)
	if leftPx.G <= leftPx.R {
		t.Fatalf("expected green back_wall through masked left half, got %v", leftPx)
	}
	if rightPx.R <= rightPx.G {
		t.Fatalf("expected red front_panel on opaque right half, got %v", rightPx)
	}
}

func TestRenderCameraNodeMaterialPBRAlbedoClampedAndRangeErrors(t *testing.T) {
	// PBR graph outputting Albedo = (10, 10, 10) must be clamped to [0, 1] in RenderCamera so energy conservation holds.
	const overbrightPBR = `version: 1
name: overbright-pbr
outputMode: pbr
params:
  - name: gain
    type: float
    min: 0
    max: 20
    default: [10]
nodes:
  - id: p_gain
    kind: param
    param: gain
  - id: alb
    kind: combine
    outputType: vec3
  - id: c_rough
    kind: constFloat
    value: [1]
  - id: out
    kind: outputPBR
edges:
  - fromNode: p_gain
    fromSocket: out
    toNode: alb
    toSocket: x
  - fromNode: p_gain
    fromSocket: out
    toNode: alb
    toSocket: y
  - fromNode: p_gain
    fromSocket: out
    toNode: alb
    toSocket: z
  - fromNode: alb
    fromSocket: out
    toNode: out
    toSocket: albedo
  - fromNode: c_rough
    fromSocket: out
    toNode: out
    toSocket: roughness
`
	mfs := fstest.MapFS{
		"materials/overbright.shadergraph.yaml": {Data: []byte(overbrightPBR)},
		"materials/overbright.material.yaml": {Data: []byte(`type: material
version: 1
shaderGraph: materials/overbright.shadergraph.yaml
`)},
		"materials/white.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 1\n")},
	}
	const sceneYAML = `version: 4
environment:
  tonemapping: none
  exposure: 1
layers:
  - name: world
    objects:
      - id: node_box
        mesh: box
        x: -0.8
        material: materials/overbright.material.yaml
      - id: ref_box
        mesh: box
        x: 0.8
        material: materials/white.material.yaml
      - id: sun
        rotX: -0.3
        light:
          kind: directional
          color: "#ffffff"
          intensity: 1.0
      - id: cam
        posZ: 4
        camera:
          fov: 45
          current: true
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
	if err != nil {
		t.Fatal(err)
	}
	const w, h = 48, 32
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("no active camera")
	}
	img, err := lightbake.RenderCameraImage(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 8, Bounces: 2, Seed: 3})
	if err != nil {
		t.Fatalf("RenderCameraImage: %v", err)
	}
	nodePx := img.RGBAAt(14, h/2)
	refPx := img.RGBAAt(34, h/2)
	diff := math.Abs(float64(nodePx.R)-float64(refPx.R)) / 255
	if !(diff <= 0.08) {
		t.Fatalf("overbright PBR node material not clamped to [0,1]: node=%v ref=%v", nodePx, refPx)
	}

	// Out-of-range per-object shaderParams must fail RenderCameraImage instead of being silently ignored.
	docBad, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: node_box
        mesh: box
        material: materials/overbright.material.yaml
        shaderParams:
          float:
            gain: 99
      - id: cam
        posZ: 4
        camera:
          fov: 45
          current: true
`))
	if err != nil {
		t.Fatal(err)
	}
	builtBad, err := scenemodel.Build(docBad, scene3d.NewNode(""), scenemodel.NewAssets(mfs))
	if err != nil {
		t.Fatal(err)
	}
	camBad, _ := builtBad.ActiveCamera(1)
	if _, err := lightbake.RenderCameraImage(builtBad, camBad, lightbake.CameraRenderOptions{Width: 16, Height: 16, Samples: 1, Bounces: 1}); err == nil || !strings.Contains(err.Error(), "shaderParams.float.gain") {
		t.Fatalf("RenderCameraImage err = %v, want shaderParams.float.gain range error", err)
	}
}
