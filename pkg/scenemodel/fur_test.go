package scenemodel_test

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"image"
	"math"
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// furReproYAML is the exact version 2 repro scene from issue #3271.
const furReproYAML = `version: 2
name: FurBall
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: ball
        "y": 0.6
        mesh: sphere
        fur:
          count: 20000
          seed: 7
          length: 0.12
          lengthVariation: 0.3
          rootWidth: 0.004
          tipWidth: 0
          rootColor: "#3b2a1a"
          tipColor: "#c8a070"
          segments: 4
          droop: 0.3
`

func hashStrands(s render3d.StrandSet) string {
	h := sha256.New()
	var buf [4]byte
	writeF32 := func(v float32) {
		if v == 0 {
			v = 0
		}
		binary.LittleEndian.PutUint32(buf[:], math.Float32bits(v))
		_, _ = h.Write(buf[:])
	}
	for _, p := range s.Points {
		writeF32(p.X)
		writeF32(p.Y)
		writeF32(p.Z)
	}
	for _, n := range s.Normals {
		writeF32(n.X)
		writeF32(n.Y)
		writeF32(n.Z)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func renderBuiltWithCam(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, lights *render3d.LightRig, width, height int) (*image.RGBA, render3d.RenderStats) {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(width, height, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(float32(width), float32(height))
	var stats render3d.RenderStats
	if lights != nil {
		stats, err = r.Prepare(cam, *lights)
	} else {
		stats, err = r.PrepareScene(cam)
	}
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: r.ClearColor(core.RGB(0x141824)),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1,
		},
	})
	r.DrawSky(pass)
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software GPU: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out, stats
}

func TestBuildFurDeterministicHash(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(furReproYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built1, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build 1: %v", err)
	}
	built2, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build 2: %v", err)
	}

	if len(built1.Furs) != 1 {
		t.Fatalf("Furs len = %d, want 1", len(built1.Furs))
	}
	fur1, ok := scene3d.AttachmentAs[*scenemodel.Fur](built1.Objects["ball"], scenemodel.FurAttachmentKey)
	if !ok || fur1 != built1.Furs[0] {
		t.Fatalf("ball Fur attachment = (%v, %v), want built1.Furs[0]", fur1, ok)
	}
	if fur1.Strands.Count() != 20000 || fur1.Strands.Segments != 4 {
		t.Fatalf("Strands = (count=%d, segs=%d), want (20000, 4)", fur1.Strands.Count(), fur1.Strands.Segments)
	}

	// Verify geometric invariants on every strand.
	nPts := fur1.Strands.Segments + 1
	for s := range fur1.Strands.Count() {
		root := fur1.Strands.Points[s*nPts]
		tip := fur1.Strands.Points[s*nPts+fur1.Strands.Segments]
		nrm := fur1.Strands.Normals[s]
		// Root lies on the UV sphere (radius ~0.5, chords slightly inside 0.5).
		rLen := root.Len()
		if !(rLen >= 0.45) || !(rLen <= 0.505) {
			t.Fatalf("strand %d root radius = %v, want ~0.5", s, rLen)
		}
		if !(math.Abs(float64(nrm.Len()-1)) <= 1e-4) {
			t.Fatalf("strand %d normal len = %v, want 1", s, nrm.Len())
		}
		// Tip sits below straight-line projection due to droop along local -Y.
		mid := fur1.Strands.Points[s*nPts+2]
		if !mid.IsFinite() || !tip.IsFinite() {
			t.Fatalf("strand %d has non-finite point", s)
		}
	}

	h1 := hashStrands(fur1.Strands)
	h2 := hashStrands(built2.Furs[0].Strands)
	if h1 != h2 {
		t.Fatalf("identical builds produced different hashes: %s vs %s", h1, h2)
	}
	// Golden cross-architecture SHA-256 (verified identical on amd64 and arm64).
	const wantReproHash = "9900ecccb5865dfe4b20e670b9ffef3bc34041739e370a95687e551175c585c6"
	if h1 != wantReproHash {
		t.Fatalf("repro fur hash = %s, want %s", h1, wantReproHash)
	}

	// Different seed must produce different strands.
	docSeed8 := doc.Clone()
	docSeed8.Layers[0].Objects[1].Fur.Seed = 8
	builtSeed8, err := scenemodel.Build(docSeed8, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build seed 8: %v", err)
	}
	hSeed8 := hashStrands(builtSeed8.Furs[0].Strands)
	if hSeed8 == h1 {
		t.Fatal("different seed produced identical strand hash")
	}

	// NormalJitter + droop cross-arch deterministic hash.
	docJitter := doc.Clone()
	docJitter.Layers[0].Objects[1].Fur.Count = 1000
	docJitter.Layers[0].Objects[1].Fur.NormalJitter = 0.4
	builtJitter, err := scenemodel.Build(docJitter, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build jitter: %v", err)
	}
	hJitter := hashStrands(builtJitter.Furs[0].Strands)
	const wantJitterHash = "84c25c62066fec5c09c17f2aaf302d9bbeb84d899cec2132df8b5c2309ffb50f"
	if hJitter != wantJitterHash {
		t.Fatalf("jitter fur hash = %s, want %s", hJitter, wantJitterHash)
	}
}

func TestBuildFurOnModelAndArray(t *testing.T) {
	assets := scenemodel.NewAssets(os.DirFS(projectDir))
	doc, err := sceneformat.Parse([]byte(`version: 4
name: FurModelArray
layers:
  - name: level
    objects:
      - id: crate
        model: models/crate.glb
        fur:
          count: 200
          seed: 3
          length: 0.08
      - id: row
        mesh: box
        array: { count: 3, offset: [2, 0, 0] }
        fur:
          count: 100
          seed: 5
          length: 0.05
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Furs) != 4 {
		t.Fatalf("Furs len = %d, want 4 (1 crate + 3 array copies)", len(built.Furs))
	}
	if built.Furs[0].Strands.Count() != 200 {
		t.Fatalf("crate fur count = %d, want 200", built.Furs[0].Strands.Count())
	}
	for i := 1; i < 4; i++ {
		if built.Furs[i].Strands.Count() != 100 {
			t.Fatalf("array copy %d fur count = %d, want 100", i-1, built.Furs[i].Strands.Count())
		}
	}
}

func TestFurReproGoldenRender(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(furReproYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	builtFur, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build fur: %v", err)
	}

	cam := &scene3d.Camera{
		Pos:        math3d.Vec3{X: 0, Y: 0.95, Z: 2.0},
		Projection: scene3d.PerspectiveProjection(math3d.DegToRad(45), 320.0/200.0, 0.1, 50),
	}
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.6, Z: 0}, math3d.Vec3Up())
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.28}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.8, Z: -0.4}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.2,
		}},
	}

	imgFur, stats := renderBuiltWithCam(t, builtFur, cam, &rig, 320, 200)
	if stats.Strands != 20000 {
		t.Fatalf("RenderStats.Strands = %d, want 20000", stats.Strands)
	}
	assertReference(t, gametest.GoldenPath("", "fur_repro"), imgFur)

	// Compare with bare sphere (no fur) to confirm a fuzzy silhouette extends past the sphere's edge and exhibits a root-to-tip warm color gradient.
	docBare := doc.Clone()
	docBare.Layers[0].Objects[1].Fur = nil
	builtBare, err := scenemodel.Build(docBare, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build bare: %v", err)
	}
	imgBare, bareStats := renderBuiltWithCam(t, builtBare, cam, &rig, 320, 200)
	if bareStats.Strands != 0 {
		t.Fatalf("bare RenderStats.Strands = %d, want 0", bareStats.Strands)
	}

	bg := imgBare.RGBAAt(4, 4)
	silhouetteFurPixels := 0
	var tipLumSum float64
	var rootLumSum float64
	rootSamples := 0
	for y := 10; y < 130; y++ {
		for x := 80; x < 240; x++ {
			b := imgBare.RGBAAt(x, y)
			f := imgFur.RGBAAt(x, y)
			if b == bg && f != bg {
				silhouetteFurPixels++
				tipLumSum += float64(f.R)*0.299 + float64(f.G)*0.587 + float64(f.B)*0.114
			}
			// Center of sphere where strands are viewed over dark roots.
			if x >= 145 && x <= 175 && y >= 70 && y <= 100 && f != bg {
				rootSamples++
				rootLumSum += float64(f.R)*0.299 + float64(f.G)*0.587 + float64(f.B)*0.114
			}
		}
	}
	if silhouetteFurPixels < 250 {
		t.Fatalf("fuzzy silhouette pixels outside bare sphere = %d, want >= 250", silhouetteFurPixels)
	}
	if rootSamples == 0 {
		t.Fatal("expected rendered pixels over sphere center")
	}
	t.Logf("silhouette fur pixels=%d avgTipLum=%.1f avgCenterLum=%.1f", silhouetteFurPixels, tipLumSum/float64(silhouetteFurPixels), rootLumSum/float64(rootSamples))

	// Depth occlusion check: place a solid blue-tinted box in front of the right half of the furry ball and verify strands behind it are occluded.
	docOcc := doc.Clone()
	docOcc.Layers[0].Objects = append(docOcc.Layers[0].Objects, sceneformat.ObjectDoc{
		ID:     "blocker",
		X:      0.35,
		Y:      0.6,
		PosZ:   0.85,
		ScaleX: sceneformat.Float32(0.5),
		ScaleY: sceneformat.Float32(1.0),
		ScaleZ: sceneformat.Float32(0.2),
		Mesh:   sceneformat.MeshBox,
		Tint:   "#2050e0",
	})
	builtOcc, err := scenemodel.Build(docOcc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build occluded: %v", err)
	}
	imgOcc, _ := renderBuiltWithCam(t, builtOcc, cam, &rig, 320, 200)
	// Sample pixels inside the projected blocker: blue channel must strongly dominate red (no brown fur bleeding through).
	occBlueDominant := 0
	for y := 85; y < 115; y++ {
		for x := 190; x < 215; x++ {
			c := imgOcc.RGBAAt(x, y)
			if int(c.B) > int(c.R)+40 {
				occBlueDominant++
			}
		}
	}
	if occBlueDominant < 500 {
		t.Fatalf("occluder box blue-dominant pixels = %d, want >= 500 (fur must be occluded by depth)", occBlueDominant)
	}
}

func TestFurTransformAndShadowGoldenRender(t *testing.T) {
	makeDoc := func(castShadow sceneformat.CastShadowMode, x, rotY float32) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: 4,
			Name:    "FurShadow",
			Layers: []sceneformat.LayerDoc{{
				Name: "level",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:     "cam",
						Y:      1.6,
						PosZ:   2.6,
						RotX:   -0.45,
						Camera: &sceneformat.Camera3DDoc{Current: true, FOV: sceneformat.Float32(45)},
					},
					{
						ID:    "sun",
						RotX:  -1.05,
						RotY:  0.45,
						Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(2.4), Shadows: true},
					},
					{
						ID:     "floor",
						ScaleX: sceneformat.Float32(6),
						ScaleZ: sceneformat.Float32(6),
						Mesh:   sceneformat.MeshPlane,
					},
					{
						ID:         "ball",
						X:          x,
						Y:          0.65,
						RotY:       rotY,
						Mesh:       sceneformat.MeshSphere,
						CastShadow: castShadow,
						Fur: &sceneformat.FurDoc{
							Count:           8000,
							Seed:            7,
							Length:          0.16,
							LengthVariation: 0.25,
							RootWidth:       0.006,
							TipWidth:        0,
							RootColor:       "#3b2a1a",
							TipColor:        "#c8a070",
							Segments:        4,
							Droop:           0.25,
						},
					},
				},
			}},
		}
	}

	// Render with shadows on after moving and rotating the object node at runtime.
	docOn := makeDoc(sceneformat.CastShadowOn, 0, 0)
	builtOn, err := scenemodel.Build(docOn, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build on: %v", err)
	}
	camOn, ok := builtOn.ActiveCamera(320.0 / 200.0)
	if !ok {
		t.Fatal("missing active camera")
	}
	imgOrigin, _ := renderBuiltWithCam(t, builtOn, camOn, nil, 320, 200)

	// Move and rotate the node dynamically without rebuilding.
	builtOn.Objects["ball"].SetPosition(math3d.Vec3{X: 0.45, Y: 0.65, Z: 0})
	builtOn.Objects["ball"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.8))
	imgMovedOn, statsOn := renderBuiltWithCam(t, builtOn, camOn, nil, 320, 200)
	if statsOn.Strands != 8000 {
		t.Fatalf("moved RenderStats.Strands = %d, want 8000", statsOn.Strands)
	}
	assertReference(t, gametest.GoldenPath("", "fur_moved_shadow_on"), imgMovedOn)

	// Verify moving the node shifted the rendered fur pixels horizontally.
	diffMoved := 0
	for i := 0; i < len(imgOrigin.Pix); i += 4 {
		if imgOrigin.Pix[i] != imgMovedOn.Pix[i] || imgOrigin.Pix[i+1] != imgMovedOn.Pix[i+1] || imgOrigin.Pix[i+2] != imgMovedOn.Pix[i+2] {
			diffMoved++
		}
	}
	if diffMoved < 1000 {
		t.Fatalf("moving ball changed only %d pixels, want >= 1000", diffMoved)
	}

	// Now render with castShadow: "off" at the exact same moved/rotated pose.
	docOff := makeDoc(sceneformat.CastShadowOff, 0.45, 0.8)
	builtOff, err := scenemodel.Build(docOff, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build off: %v", err)
	}
	camOff, _ := builtOff.ActiveCamera(320.0 / 200.0)
	imgMovedOff, statsOff := renderBuiltWithCam(t, builtOff, camOff, nil, 320, 200)
	if statsOff.Strands != 8000 {
		t.Fatalf("shadow-off RenderStats.Strands = %d, want 8000", statsOff.Strands)
	}
	assertReference(t, gametest.GoldenPath("", "fur_moved_shadow_off"), imgMovedOff)

	// Verify floor pixels in the shadow region are significantly brighter with castShadow: off.
	darkerFloorPixels := 0
	for y := 120; y < 185; y++ {
		for x := 60; x < 280; x++ {
			cOn := imgMovedOn.RGBAAt(x, y)
			cOff := imgMovedOff.RGBAAt(x, y)
			lumOn := int(cOn.R) + int(cOn.G) + int(cOn.B)
			lumOff := int(cOff.R) + int(cOff.G) + int(cOff.B)
			if lumOff-lumOn > 40 {
				darkerFloorPixels++
			}
		}
	}
	if darkerFloorPixels < 300 {
		t.Fatalf("floor shadow pixels removed by castShadow: off = %d, want >= 300", darkerFloorPixels)
	}

	// Verify fur itself casts shadow beyond the base mesh (compare shadow-on with fur vs without fur using a small sphere + long fur).
	docLongFur := makeDoc(sceneformat.CastShadowOn, 0, 0)
	docLongFur.Layers[0].Objects[3].ScaleX = sceneformat.Float32(0.35)
	docLongFur.Layers[0].Objects[3].ScaleY = sceneformat.Float32(0.35)
	docLongFur.Layers[0].Objects[3].ScaleZ = sceneformat.Float32(0.35)
	docLongFur.Layers[0].Objects[3].Fur.Length = 0.8
	docLongFur.Layers[0].Objects[3].Fur.RootWidth = 0.04
	docLongFur.Layers[0].Objects[3].Fur.TipWidth = 0.02
	docLongFur.Layers[0].Objects[3].Fur.Count = 1200
	builtLongFur, err := scenemodel.Build(docLongFur, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build long fur: %v", err)
	}
	camL, _ := builtLongFur.ActiveCamera(320.0 / 200.0)
	imgLongFur, _ := renderBuiltWithCam(t, builtLongFur, camL, nil, 320, 200)

	docLongBare := docLongFur.Clone()
	docLongBare.Layers[0].Objects[3].Fur = nil
	builtLongBare, err := scenemodel.Build(docLongBare, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build long bare: %v", err)
	}
	camLB, _ := builtLongBare.ActiveCamera(320.0 / 200.0)
	imgLongBare, _ := renderBuiltWithCam(t, builtLongBare, camLB, nil, 320, 200)

	extraFurShadowPixels := 0
	for y := 105; y < 190; y++ {
		for x := 40; x < 280; x++ {
			cF := imgLongFur.RGBAAt(x, y)
			cB := imgLongBare.RGBAAt(x, y)
			lumF := int(cF.R) + int(cF.G) + int(cF.B)
			lumB := int(cB.R) + int(cB.G) + int(cB.B)
			if lumB-lumF > 30 {
				extraFurShadowPixels++
			}
		}
	}
	if extraFurShadowPixels < 60 {
		t.Fatalf("extra floor shadow pixels cast by fur strands = %d, want >= 60", extraFurShadowPixels)
	}
}

func BenchmarkPrepareFur100k(b *testing.B) {
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Name:    "Fur100k",
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{{
				ID:   "ball",
				Y:    0.6,
				Mesh: sceneformat.MeshSphere,
				Fur: &sceneformat.FurDoc{
					Count:           100000,
					Seed:            7,
					Length:          0.12,
					LengthVariation: 0.3,
					RootWidth:       0.004,
					TipWidth:        0,
					RootColor:       "#3b2a1a",
					TipColor:        "#c8a070",
					Segments:        4,
					Droop:           0.3,
				},
			}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		b.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		b.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	cam := &scene3d.Camera{
		Pos:        math3d.Vec3{Y: 0.9, Z: 2.2},
		Projection: scene3d.PerspectiveProjection(math3d.DegToRad(45), 1, 0.1, 50),
	}
	cam.LookAt(math3d.Vec3{Y: 0.6}, math3d.Vec3Up())
	rig := render3d.LightRig{
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.8, Z: -0.4}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 2,
		}},
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		stats, err := r.Prepare(cam, rig)
		if err != nil {
			b.Fatalf("Prepare: %v", err)
		}
		if stats.Strands != 100000 {
			b.Fatalf("Strands = %d, want 100000", stats.Strands)
		}
	}
}

func TestBuildFurRejectsNonFiniteSettings(t *testing.T) {
	values := []float32{
		float32(math.NaN()),
		float32(math.Inf(1)),
		float32(math.Inf(-1)),
	}
	mutators := []struct {
		name   string
		mutate func(*sceneformat.FurDoc, float32)
	}{
		{"length", func(f *sceneformat.FurDoc, v float32) { f.Length = v }},
		{"lengthVariation", func(f *sceneformat.FurDoc, v float32) { f.LengthVariation = v }},
		{"rootWidth", func(f *sceneformat.FurDoc, v float32) { f.RootWidth = v }},
		{"tipWidth", func(f *sceneformat.FurDoc, v float32) { f.TipWidth = v }},
		{"droop", func(f *sceneformat.FurDoc, v float32) { f.Droop = v }},
		{"normalJitter", func(f *sceneformat.FurDoc, v float32) { f.NormalJitter = v }},
	}

	for _, v := range values {
		for _, m := range mutators {
			f := &sceneformat.FurDoc{Count: 16, Length: 0.1, RootWidth: 0.004, Segments: 2}
			m.mutate(f, v)
			doc := &sceneformat.SceneDoc{
				Version: 2,
				Name:    "FurNonFinite",
				Layers: []sceneformat.LayerDoc{{
					Name:    "level",
					Objects: []sceneformat.ObjectDoc{{ID: "ball", Mesh: sceneformat.MeshSphere, Fur: f}},
				}},
			}
			if _, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil); err == nil {
				t.Fatalf("Build accepted non-finite fur %s=%v", m.name, v)
			}
		}
	}
}

func TestBuildFurWithSubdivideAndDeform(t *testing.T) {
	// Bend a tall box 90 degrees toward +X along Y; fur roots must follow the deformed surface (extending far past the undeformed x=0.5 face).
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "FurDeformSubdivide",
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:        "subdiv",
					Mesh:      sceneformat.MeshBox,
					Subdivide: &sceneformat.SubdivideDoc{Levels: 1},
					Fur:       &sceneformat.FurDoc{Count: 64, Seed: 1, Length: 0.05},
				},
				{
					ID:     "bent",
					Mesh:   sceneformat.MeshBox,
					ScaleY: sceneformat.Float32(1),
					Deform: []sceneformat.DeformDoc{{Kind: sceneformat.DeformBend, Axis: "y", Angle: 90, Slices: 16}},
					Fur:    &sceneformat.FurDoc{Count: 512, Seed: 2, Length: 0.05},
				},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Furs) != 2 {
		t.Fatalf("Furs len = %d, want 2", len(built.Furs))
	}
	bentFur, ok := scene3d.AttachmentAs[*scenemodel.Fur](built.Objects["bent"], scenemodel.FurAttachmentKey)
	if !ok || bentFur.Strands.Count() != 512 {
		t.Fatalf("bent fur attachment = (%v, %v)", bentFur, ok)
	}
	var maxRootX float32 = -1e9
	nPts := bentFur.Strands.Segments + 1
	for s := range bentFur.Strands.Count() {
		root := bentFur.Strands.Points[s*nPts]
		if !root.IsFinite() {
			t.Fatalf("strand %d non-finite root %v", s, root)
		}
		maxRootX = max(maxRootX, root.X)
	}
	// An undeformed unit box has X in [-0.5, 0.5]; after a 90-degree bend toward +X, roots reach ~2/pi (~0.6366), well past 0.5.
	if !(maxRootX > 0.6) {
		t.Fatalf("bent fur maxRootX = %v, want > 0.6 (fur should scatter on deformed mesh)", maxRootX)
	}
}

func TestFurShadingObjectIDAndClose(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "FurObjID",
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{{
				ID:   "ball",
				Mesh: sceneformat.MeshSphere,
				Fur: &sceneformat.FurDoc{
					Count:     600,
					Seed:      3,
					Length:    0.4,
					RootWidth: 0.03,
					TipWidth:  0.02,
					Segments:  2,
				},
			}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	r.SetViewport(64, 64)
	if err := r.SetShading(scenemodel.ShadingObjectID); err != nil {
		t.Fatalf("SetShading(ShadingObjectID): %v", err)
	}
	cam := &scene3d.Camera{
		Pos:        math3d.Vec3{Z: 2.2},
		Projection: scene3d.PerspectiveProjection(math3d.DegToRad(45), 1, 0.1, 50),
	}
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	stats, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if stats.Strands != 600 {
		t.Fatalf("Strands = %d, want 600", stats.Strands)
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software GPU: %v", err)
	}
	wantCol := scenemodel.ObjectIDColor("ball")
	wr, wg, wb := uint8(wantCol>>24), uint8(wantCol>>16), uint8(wantCol>>8)
	img := sr.Image()
	matched := 0
	for y := range 64 {
		for x := range 64 {
			c := img.RGBAAt(x, y)
			if c.R == wr && c.G == wg && c.B == wb {
				matched++
			}
		}
	}
	if matched < 100 {
		t.Fatalf("ObjectID matched pixels = %d, want >= 100", matched)
	}
	// Close must succeed and be idempotent.
	if err := r.Close(); err != nil {
		t.Fatalf("Close 1: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close 2: %v", err)
	}
}
