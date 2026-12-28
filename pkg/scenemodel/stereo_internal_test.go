package scenemodel

import (
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestRendererStereoFramePreparesTerrainFoliageAndFurShadowsOnFrame1(t *testing.T) {
	hm := world3d.NewHeightmap(3, 3, 2, 1)
	hm.Origin = math3d.Vec3{X: -2, Y: 0, Z: -2}
	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}

	const bladeOBJ = `v -0.3 0.0 0.0
v 0.3 0.0 0.0
v 0.3 1.5 0.0
v -0.3 1.5 0.0
vt 0.0 0.0
vt 1.0 0.0
vt 1.0 1.0
vt 0.0 1.0
vn 0.0 0.0 1.0
f 1/1/1 2/2/1 3/3/1
f 1/1/1 3/3/1 4/4/1
`
	const terrainYAML = `version: 1
name: StereoMeadow
cellSize: 2
heightScale: 1
origin: [-2, 0, -2]
heightmap: worlds/flat.png
layers:
  - name: ground
    color: [0.3, 0.3, 0.3]
foliage:
  - name: grass
    mesh: models/blade.obj
    material: materials/grass.material.yaml
    density: 2.0
    minScale: 1.0
    maxScale: 1.0
    baseMaxDistance: 80
    boundingRadius: 0.5
    castShadows: true
    seed: 5
`
	const grassMatYAML = `type: material
version: 1
name: Grass
baseColor: "#44aa44"
doubleSided: true
`
	assets := NewAssets(fstest.MapFS{
		"worlds/flat.png":               {Data: hmPNG},
		"worlds/meadow.terrain.yaml":    {Data: []byte(terrainYAML)},
		"models/blade.obj":              {Data: []byte(bladeOBJ)},
		"materials/grass.material.yaml": {Data: []byte(grassMatYAML)},
	})

	sceneYAML := `version: 4
name: StereoShadowCasters
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.9
        rotY: 0.3
        light:
          kind: directional
          intensity: 3
          shadows: true
      - id: meadow
        terrain: worlds/meadow.terrain.yaml
      - id: furry_ball
        "y": 1.0
        mesh: sphere
        fur:
          count: 120
          seed: 3
          length: 0.2
          rootWidth: 0.01
          tipWidth: 0.0
          segments: 2
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	r, err := NewRenderer(nil, dev, built, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()

	center := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 2.0, Z: 6.0}, math3d.DegToRad(55), 1, 0.1, 100)
	stereo := scene3d.NewStereoCamera()
	stereo.Update(center)

	// Frame 1: call PrepareStereoFrame WITHOUT calling PrepareEye yet, then inspect shadow caster state.
	if err := r.PrepareStereoFrame(stereo); err != nil {
		t.Fatalf("PrepareStereoFrame frame 1: %v", err)
	}
	if !r.dirShadowActive {
		t.Fatal("expected directional shadow to be active on frame 1")
	}
	if len(r.terrains) != 1 || len(r.terrains[0].visibleChunks) == 0 {
		t.Fatalf("frame 1 terrain visibleChunks = %d, want > 0 before PrepareEye", len(r.terrains[0].visibleChunks))
	}
	foliageShadowCount := uint32(0)
	for fi := range r.terrains[0].foliage {
		for pi := range r.terrains[0].foliage[fi].parts {
			fp := &r.terrains[0].foliage[fi].parts[pi]
			foliageShadowCount += fp.shadowCount
			if fp.shadowCount > 0 && fp.draw.group == nil {
				t.Fatal("frame 1 foliage shadow part has nil draw.group before PrepareEye")
			}
		}
	}
	if foliageShadowCount == 0 {
		t.Fatal("frame 1 foliage shadowCount = 0, want > 0 before PrepareEye")
	}

	furShadowCasters := 0
	for _, hSlot := range r.activeHandles {
		for fi := range r.handles[hSlot].furs {
			if r.handles[hSlot].furs[fi].castShadow {
				furShadowCasters++
			}
		}
	}
	if furShadowCasters == 0 {
		t.Fatal("frame 1 fur castShadow count = 0, want > 0 before PrepareEye")
	}

	// Recording shadows on frame 1 before PrepareEye must succeed cleanly.
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	dev.Submit(enc.Finish())
	dev.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("frame 1 RecordShadows error: %v", err)
	}

	// Frame 2: hide fur node and verify PrepareStereoFrame refreshes fur castShadow to false before PrepareEye.
	built.Objects["furry_ball"].SetVisible(false)
	if err := r.PrepareStereoFrame(stereo); err != nil {
		t.Fatalf("PrepareStereoFrame frame 2: %v", err)
	}
	for _, hSlot := range r.activeHandles {
		for fi := range r.handles[hSlot].furs {
			if r.handles[hSlot].furs[fi].castShadow {
				t.Fatal("frame 2 hidden fur must not retain stale castShadow=true before PrepareEye")
			}
		}
	}
}

func TestStereoUnionCameraForwardOffsetAndMixedReversedZ(t *testing.T) {
	var r Renderer

	// Eyes separated along forward (dz != 0) as well as right (dx != 0).
	eyeBack := scene3d.NewPerspectiveCamera(math3d.Vec3{X: -0.5, Y: 0, Z: 2.0}, math3d.DegToRad(60), 1.0, 0.5, 50)
	eyeFront := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.5, Y: 0, Z: 0.0}, math3d.DegToRad(60), 1.0, 0.5, 50)

	union := r.stereoUnionCamera([]*scene3d.Camera{eyeBack, eyeFront})
	if union == nil {
		t.Fatal("stereoUnionCamera returned nil")
	}
	uf := union.Frustum()
	// Sample interior corners of both eyes at multiple depths; every point inside either eye must lie inside the union frustum.
	for _, eye := range []*scene3d.Camera{eyeBack, eyeFront} {
		for _, depth := range []float32{1.0, 10.0, 40.0} {
			for _, uv := range [][2]float32{{0.05, 0.05}, {0.95, 0.05}, {0.05, 0.95}, {0.95, 0.95}, {0.5, 0.5}} {
				ray := eye.ScreenRay(uv[0]*100, uv[1]*100, 100, 100)
				pt := ray.At(depth)
				if !uf.ContainsPoint(pt) {
					t.Fatalf("union frustum missed point %v (uv=%v depth=%v) from eye at %v", pt, uv, depth, eye.Pos)
				}
			}
		}
	}

	// Mixed ReversedZ: first eye is standard [0,1] (finite far), second eye is ReversedZ with +Inf far.
	// Resulting union camera must NOT propagate +Inf far into a non-ReversedZ projection!
	eyeStd := scene3d.NewPerspectiveCamera(math3d.Vec3{X: -0.032, Z: 5}, math3d.DegToRad(60), 1.0, 0.1, 100)
	eyeInf := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.032, Z: 5}, math3d.DegToRad(60), 1.0, 0.1, float32(math.Inf(1)))
	eyeInf.Projection.ReversedZ = true

	mixed := r.stereoUnionCamera([]*scene3d.Camera{eyeStd, eyeInf})
	if mixed == nil {
		t.Fatal("stereoUnionCamera mixed returned nil")
	}
	if mixed.Projection.ReversedZ {
		t.Fatal("expected mixed union camera to inherit first eye's ReversedZ=false")
	}
	if math.IsInf(float64(mixed.Projection.Far), 0) || math.IsNaN(float64(mixed.Projection.Far)) {
		t.Fatalf("non-ReversedZ union camera received non-finite Far=%v", mixed.Projection.Far)
	}
	m := mixed.ProjMatrix()
	for i, v := range m {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("mixed union ProjMatrix[%d] = %v, want finite", i, v)
		}
	}
}
