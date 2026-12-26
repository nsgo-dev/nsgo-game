package lightbake

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/gpu"
)

// uvTestQuad is cameraQuad(1) with a second UV set that turns, shrinks and shifts the first, and the tangents of set.
func uvTestQuad(t *testing.T, set uint8) render3d.Mesh {
	t.Helper()
	m := cameraQuad(1)
	for _, uv := range m.UVs {
		m.UV2s = append(m.UV2s, math3d.Vec2{X: 0.9 - 0.7*uv.Y, Y: 0.1 + 0.6*uv.X})
	}
	first := m.UVs
	if set == 1 {
		m.UVs = m.UV2s
	}
	if err := m.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatal(err)
	}
	m.UVs = first
	return m
}

// uvTestMap is a smooth map without symmetry, tinted so that every channel varies.
func uvTestMap() image.Image {
	return patternImage(8, func(x, y int) color.NRGBA {
		f := func(p, q float64) uint8 {
			return uint8(127.5 + 90*math.Sin(p*float64(x)*math.Pi/4+1)*math.Cos(q*float64(y)*math.Pi/4+0.3))
		}
		return color.NRGBA{R: f(1, 1), G: f(1, 0), B: 255 - f(0, 1)/3, A: f(1, 1)}
	})
}

// uvSlots sets one map of a material and gives its slot in SlotUVs.
var uvSlots = []struct {
	name string
	set  func(m *Material, img image.Image) *render3d.TextureUV
}{
	{"base color", func(m *Material, img image.Image) *render3d.TextureUV {
		m.BaseColorTexture = img
		return &m.SlotUVs.BaseColor
	}},
	{"metallic-roughness", func(m *Material, img image.Image) *render3d.TextureUV {
		m.MetallicRoughnessTexture = img
		m.Metallic = 0.8
		return &m.SlotUVs.MetallicRoughness
	}},
	{"normal", func(m *Material, img image.Image) *render3d.TextureUV {
		m.NormalTexture, m.NormalScale = img, 1
		return &m.SlotUVs.Normal
	}},
	{"occlusion", func(m *Material, img image.Image) *render3d.TextureUV {
		m.OcclusionTexture, m.OcclusionStrength = img, 1
		return &m.SlotUVs.Occlusion
	}},
	{"emissive", func(m *Material, img image.Image) *render3d.TextureUV {
		m.EmissiveTexture, m.Emissive = img, math3d.Vec3One()
		return &m.SlotUVs.Emissive
	}},
}

func uvTestScene(mesh render3d.Mesh, m Material) *Scene {
	return &Scene{
		Meshes: []StaticMesh{{Object: "panel", Mesh: mesh, World: math3d.Mat4Identity(), Material: m}},
		Lights: []StaticLight{{Kind: LightDirectional, Direction: math3d.Vec3{X: -0.4, Y: -0.3, Z: -1}.Norm(), Color: math3d.Vec3One(), Intensity: 2}},
		Sky:    Sky{Enabled: true, SolidColor: math3d.Vec3{X: 0.3, Y: 0.4, Z: 0.5}, Intensity: 1},
	}
}

func renderUVTest(t *testing.T, mesh render3d.Mesh, m Material) *CameraImage {
	t.Helper()
	img, err := renderSceneCamera(uvTestScene(mesh, m), frontCamera(), CameraRenderOptions{Width: 16, Height: 16, Samples: 16, Bounces: 1, Seed: 3})
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func meanDifference(a, b *CameraImage) float32 {
	var d float32
	for i, p := range a.Pix {
		d += p.Sub(b.Pix[i]).Len()
	}
	return d / float32(len(a.Pix))
}

// TestRenderCameraReadsMapsAtTheirUVs renders each map read through a UV set and transform, given for the map or for the whole material, and wants the picture of the same map on a mesh whose first UVs already went through them.
func TestRenderCameraReadsMapsAtTheirUVs(t *testing.T) {
	turned := render3d.UVTransform{Scale: [2]float32{1.3, 0.7}, Offset: [2]float32{0.2, 0.1}, Rotation: 0.6}
	img := uvTestMap()
	for _, tc := range []struct {
		name string
		uv   render3d.TextureUV
	}{
		{"turned", render3d.TextureUV{Transform: turned}},
		{"second set", render3d.TextureUV{UVSet: 1}},
		{"second set, turned", render3d.TextureUV{UVSet: 1, Transform: turned}},
		{"turned about a center", render3d.TextureUV{Transform: render3d.UVTransform{Rotation: -1, Center: math3d.Vec2{X: 0.5, Y: 0.25}}}},
	} {
		for _, slot := range uvSlots {
			mesh := uvTestQuad(t, tc.uv.UVSet)
			baked := mesh
			baked.UVs, baked.UV2s = nil, nil
			for i := range mesh.UVs {
				baked.UVs = append(baked.UVs, tc.uv.Apply(mesh.UVs[i], mesh.UV2s[i]))
			}
			plain := Material{BaseColor: math3d.Vec3One(), Roughness: 0.6, IOR: 1.5}
			slot.set(&plain, img)
			want := renderUVTest(t, baked, plain)

			own := plain
			*slot.set(&own, img) = tc.uv
			whole := plain
			whole.UVSet, whole.UVTransform = tc.uv.UVSet, tc.uv.Transform
			for how, m := range map[string]Material{"slot": own, "material": whole} {
				if d := meanDifference(renderUVTest(t, mesh, m), want); !(d <= 2e-3) {
					t.Errorf("%s map %s by the %s: mean difference %v from the baked UVs", slot.name, tc.name, how, d)
				}
			}
			if d := meanDifference(renderUVTest(t, mesh, plain), want); !(d > 5e-3) {
				t.Errorf("%s map %s: the picture differs by only %v from an untransformed map, so the test shows nothing", slot.name, tc.name, d)
			}
		}
	}
}

// TestRenderCameraReadsLobeMapsAtTheirUVs renders each extension map read from the second UV set through a transform, given in LobeUVs, and wants the picture of the same map on a mesh whose first UVs already went through them.
func TestRenderCameraReadsLobeMapsAtTheirUVs(t *testing.T) {
	uv := render3d.TextureUV{UVSet: 1, Transform: render3d.UVTransform{Scale: [2]float32{1.3, 0.7}, Offset: [2]float32{0.2, 0.1}, Rotation: 0.6}}
	white := [3]float32{1, 1, 1}
	img := uvTestMap()
	// Half of the map has no thickness, where a subsurface is thin.
	holes := patternImage(8, func(x, y int) color.NRGBA { return color.NRGBA{G: uint8(255 * (x / 4)), A: 255} })
	mesh := uvTestQuad(t, 0)
	baked := mesh
	baked.UVs, baked.UV2s = nil, nil
	for i := range mesh.UVs {
		baked.UVs = append(baked.UVs, uv.Apply(mesh.UVs[i], mesh.UV2s[i]))
	}
	for _, slot := range []struct {
		name string
		set  func(m *Material, uvs *scenemodel.MaterialLobeUVs) *render3d.TextureUV
	}{
		{"transmission", func(m *Material, uvs *scenemodel.MaterialLobeUVs) *render3d.TextureUV {
			m.Transmission, m.TransmissionTexture = 1, img
			return &uvs.Transmission
		}},
		{"sheen color", func(m *Material, uvs *scenemodel.MaterialLobeUVs) *render3d.TextureUV {
			m.Sheen, m.SheenColorTexture = render3d.SheenFeature{Color: white, Roughness: 0.8}, img
			return &uvs.SheenColor
		}},
		{"sheen roughness", func(m *Material, uvs *scenemodel.MaterialLobeUVs) *render3d.TextureUV {
			m.Sheen, m.SheenRoughnessTexture = render3d.SheenFeature{Color: white, Roughness: 1}, img
			return &uvs.SheenRoughness
		}},
		{"subsurface", func(m *Material, uvs *scenemodel.MaterialLobeUVs) *render3d.TextureUV {
			m.Subsurface, m.SubsurfaceTexture = render3d.SubsurfaceFeature{Amount: 1, Color: white}, img
			return &uvs.Subsurface
		}},
		{"subsurface color", func(m *Material, uvs *scenemodel.MaterialLobeUVs) *render3d.TextureUV {
			m.Subsurface, m.SubsurfaceColorTexture = render3d.SubsurfaceFeature{Amount: 1, Color: white}, img
			return &uvs.SubsurfaceColor
		}},
		{"thickness", func(m *Material, uvs *scenemodel.MaterialLobeUVs) *render3d.TextureUV {
			m.Subsurface, m.ThicknessTexture = render3d.SubsurfaceFeature{Amount: 1, Color: white, Radius: 0.05}, holes
			return &uvs.Thickness
		}},
		{"specular", func(m *Material, uvs *scenemodel.MaterialLobeUVs) *render3d.TextureUV {
			m.Specular, m.SpecularTexture = MaterialSpecular{Enabled: true, Factor: 1, Color: math3d.Vec3{X: 5, Y: 5, Z: 5}}, img
			return &uvs.Specular
		}},
		{"specular color", func(m *Material, uvs *scenemodel.MaterialLobeUVs) *render3d.TextureUV {
			m.Specular, m.SpecularColorTexture = MaterialSpecular{Enabled: true, Factor: 1, Color: math3d.Vec3{X: 5, Y: 5, Z: 5}}, img
			return &uvs.SpecularColor
		}},
		{"iridescence", func(m *Material, uvs *scenemodel.MaterialLobeUVs) *render3d.TextureUV {
			m.Iridescence, m.IridescenceTexture = MaterialIridescence{Factor: 1, IOR: 2, ThicknessMinimum: 100, ThicknessMaximum: 400}, img
			return &uvs.Iridescence
		}},
		{"iridescence thickness", func(m *Material, uvs *scenemodel.MaterialLobeUVs) *render3d.TextureUV {
			m.Iridescence, m.IridescenceThicknessTexture = MaterialIridescence{Factor: 1, IOR: 2, ThicknessMinimum: 100, ThicknessMaximum: 400}, img
			return &uvs.IridescenceThickness
		}},
	} {
		plain := Material{BaseColor: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Roughness: 0.6, IOR: 1.5}
		slot.set(&plain, &scenemodel.MaterialLobeUVs{})
		want := renderUVTest(t, baked, plain)
		own := plain
		own.LobeUVs = &scenemodel.MaterialLobeUVs{}
		*slot.set(&own, own.LobeUVs) = uv
		if d := meanDifference(renderUVTest(t, mesh, own), want); !(d <= 2e-3) {
			t.Errorf("%s map: mean difference %v from the baked UVs", slot.name, d)
		}
		if d := meanDifference(renderUVTest(t, mesh, plain), want); !(d > 5e-3) {
			t.Errorf("%s map: the picture differs by only %v from a map at the first UVs, so the test shows nothing", slot.name, d)
		}
	}
}

// TestRenderCameraMixesUVSets reads two maps of one unlit surface from two UV sets: it shows the sum of the surfaces with either map.
func TestRenderCameraMixesUVSets(t *testing.T) {
	img, mesh := uvTestMap(), uvTestQuad(t, 0)
	base := Material{BaseColor: math3d.Vec3One(), BaseColorTexture: img, Unlit: true}
	glow := Material{Emissive: math3d.Vec3One(), EmissiveTexture: img, Unlit: true, SlotUVs: render3d.MaterialSlotUVs{Emissive: render3d.TextureUV{UVSet: 1}}}
	both := base
	both.Emissive, both.EmissiveTexture, both.SlotUVs = glow.Emissive, img, glow.SlotUVs
	got, a, b := renderUVTest(t, mesh, both), renderUVTest(t, mesh, base), renderUVTest(t, mesh, glow)
	for i := range got.Pix {
		if !(got.Pix[i].Sub(a.Pix[i].Add(b.Pix[i])).Len() <= 1e-4) {
			t.Fatalf("pixel %d is %v, want %v + %v", i, got.Pix[i], a.Pix[i], b.Pix[i])
		}
	}
	if !(meanDifference(a, b) >= 0.05) {
		t.Error("the two UV sets show the same picture, so the test shows nothing")
	}
}

// TestRenderCameraSecondUVSetFallsBackToTheFirst renders a map on set 1 of a mesh that has only one set, as the rasterizer draws it.
func TestRenderCameraSecondUVSetFallsBackToTheFirst(t *testing.T) {
	mesh := uvTestQuad(t, 0)
	mesh.UV2s = nil
	m := Material{BaseColor: math3d.Vec3One(), BaseColorTexture: uvTestMap(), Unlit: true}
	want := renderUVTest(t, mesh, m)
	m.UVSet = 1
	if d := meanDifference(renderUVTest(t, mesh, m), want); d != 0 {
		t.Errorf("mean difference %v, want none", d)
	}
}

// TestAlphaMaskAtItsUVs casts the shadow of a masked quad whose mask reads the second UV set, turned, on the CPU and through the GPU paths.
func TestAlphaMaskAtItsUVs(t *testing.T) {
	uv := render3d.TextureUV{UVSet: 1, Transform: render3d.UVTransform{Scale: [2]float32{1.3, 0.7}, Offset: [2]float32{0.2, 0.1}, Rotation: 0.6}}
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	scene := func(mesh render3d.Mesh, uv render3d.TextureUV) *Scene {
		mask := Material{BaseColor: math3d.Vec3One(), Roughness: 1, BaseColorTexture: uvTestMap(), AlphaMode: render3d.AlphaMask, Alpha: 1, AlphaCutoff: 0.5, DoubleSided: true, SlotUVs: render3d.MaterialSlotUVs{BaseColor: uv}}
		floor := StaticMesh{Object: "floor", Mesh: cameraQuad(2), World: math3d.Translate(math3d.Vec3{Z: -1}), Material: Material{BaseColor: math3d.Vec3One(), Roughness: 1}}
		s := uvTestScene(mesh, mask)
		s.Meshes = append(s.Meshes, floor)
		return s
	}
	mesh := uvTestQuad(t, 0)
	baked := mesh
	baked.UVs, baked.UV2s = nil, nil
	for i := range mesh.UVs {
		baked.UVs = append(baked.UVs, uv.Apply(mesh.UVs[i], mesh.UV2s[i]))
	}
	opts := CameraRenderOptions{Width: 24, Height: 24, Samples: 16, Bounces: 1, Seed: 3}
	render := func(s *Scene, o CameraRenderOptions) *CameraImage {
		t.Helper()
		img, err := renderSceneCamera(s, frontCamera(), o)
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	want := render(scene(baked, render3d.TextureUV{}), opts)
	if d := meanDifference(render(scene(mesh, render3d.TextureUV{}), opts), want); !(d > 0.05) {
		t.Fatalf("the mask at the first UVs differs by only %v, so the test shows nothing", d)
	}
	if d := meanDifference(render(scene(mesh, uv), opts), want); !(d <= 5e-3) {
		t.Errorf("CPU: mean difference %v from the baked UVs", d)
	}
	full, wavefront := opts, opts
	full.GPUDevice, full.GPUWaiter = sr.Device(), sr
	wavefront.GPUDevice, wavefront.GPUWaiter, wavefront.Sampler = sr.Device(), sr, CameraSamplerSobol
	devices := map[string]CameraRenderOptions{"RayQuery": full, "RayQuery wavefront": wavefront}
	if hw, err := gpu.NewHardwareRenderer(8, 8, gpu.FormatUndefined); err == nil {
		defer hw.Close()
		if hw.Device().Features().StorageBuffers {
			o := opts
			o.Hardware, o.HardwareShadows, o.HardwareShading = hw, true, true
			devices["fragment traversal"] = o
		}
	}
	for name, o := range devices {
		if d := meanDifference(render(scene(mesh, uv), o), render(scene(baked, render3d.TextureUV{}), o)); !(d <= 5e-3) {
			t.Errorf("%s: mean difference %v from the baked UVs", name, d)
		}
	}
}

// TestRayQueryMapUVs renders maps that share a turned transform of the second UV set on the full RayQuery path, and leaves maps read at different UVs to the CPU.
func TestRayQueryMapUVs(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	img, mesh := uvTestMap(), uvTestQuad(t, 0)
	m := Material{BaseColor: math3d.Vec3One(), Roughness: 0.6, BaseColorTexture: img, Emissive: math3d.Vec3One(), EmissiveTexture: img, UVSet: 1, UVTransform: render3d.UVTransform{Rotation: 0.6}}
	opts := CameraRenderOptions{Width: 16, Height: 16, Samples: 64, Bounces: 1, Seed: 3}
	scene := uvTestScene(mesh, m)
	if reason := buildTestRayTracerForScene(t, scene).rayQueryCameraFallbackReason(opts, nil); reason != "" {
		t.Fatalf("shared UVs fall back: %s", reason)
	}
	cpu, err := renderSceneCamera(scene, frontCamera(), opts)
	if err != nil {
		t.Fatal(err)
	}
	opts.GPUDevice, opts.GPUWaiter = sr.Device(), sr
	hw, err := renderSceneCamera(scene, frontCamera(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if d := meanDifference(cpu, hw); !(d <= 0.05) {
		t.Errorf("mean difference %v between CPU and RayQuery", d)
	}

	m.SlotUVs.Emissive = render3d.TextureUV{UVSet: 1, Transform: render3d.UVTransform{Scale: [2]float32{2, 2}}}
	rt := buildTestRayTracerForScene(t, uvTestScene(mesh, m))
	want := fmt.Sprintf("material 0: %s", rqMixedUVs)
	if got := rt.rayQueryCameraFallbackReason(CameraRenderOptions{}, nil); got != want {
		t.Errorf("camera fallback reason %q, want %q", got, want)
	}
	if got := rt.rayQueryFallbackReason(); got != want {
		t.Errorf("bake fallback reason %q, want %q", got, want)
	}
}

// TestDisplacementAtItsUVs displaces a plane by a map read from the second UV set, turned, and wants the surface the map gives at UVs that already went through them; the diced mesh keeps both sets.
func TestDisplacementAtItsUVs(t *testing.T) {
	uv := render3d.TextureUV{UVSet: 1, Transform: render3d.UVTransform{Scale: [2]float32{0.8, 0.6}, Offset: [2]float32{0.1, 0.4}, Rotation: 0.6}}
	mesh := uvTestQuad(t, 1)
	baked := mesh
	baked.UVs, baked.UV2s = nil, nil
	for i := range mesh.UVs {
		baked.UVs = append(baked.UVs, uv.Apply(mesh.UVs[i], mesh.UV2s[i]))
	}
	for _, levels := range []int{0, 1} {
		opts := DisplacementOptions{EdgeLength: 0.2, SubdivisionLevels: levels}
		mat := displacedMaterial(uvTestMap(), 0.3)
		mat.Displacement.Vector = levels == 0
		want, _ := displaceMesh(t, StaticMesh{Mesh: baked, Material: mat}, frontCamera(), opts)
		mat.SlotUVs.Displacement = uv
		got, _ := displaceMesh(t, StaticMesh{Mesh: mesh, Material: mat}, frontCamera(), opts)
		if len(got.Positions) != len(want.Positions) || len(got.UV2s) != len(got.Positions) {
			t.Fatalf("%d levels: %d vertices with %d second UVs, want %d", levels, len(got.Positions), len(got.UV2s), len(want.Positions))
		}
		for i := range got.Positions {
			if !(got.Positions[i].Sub(want.Positions[i]).Len() <= 1e-4) {
				t.Fatalf("%d levels: vertex %d at %v, want %v", levels, i, got.Positions[i], want.Positions[i])
			}
		}
	}
}

func TestPartMaterialCarriesUVs(t *testing.T) {
	slots := render3d.MaterialSlotUVs{Normal: render3d.TextureUV{UVSet: 1}}
	m := partMaterial(&scenemodel.Part{Material: scenemodel.Material{UVTransform: render3d.UVTransform{Scale: [2]float32{2, 3}}, UVRotation: 0.5, UVTexCoord: 1, SlotUVs: slots}})
	if want := (render3d.UVTransform{Scale: [2]float32{2, 3}, Rotation: 0.5}); m.UVTransform != want || m.UVSet != 1 || m.SlotUVs != slots {
		t.Errorf("material reads UVs %+v set %d slots %+v", m.UVTransform, m.UVSet, m.SlotUVs)
	}
	if m.LobeUVs != nil {
		t.Errorf("lobe maps at the material's UVs get %+v", *m.LobeUVs)
	}
	lobes := scenemodel.MaterialLobeUVs{SheenColor: render3d.TextureUV{UVSet: 1, Transform: render3d.UVTransform{Scale: [2]float32{4, 4}}}}
	if m := partMaterial(&scenemodel.Part{Material: scenemodel.Material{LobeUVs: &lobes}}); m.LobeUVs == nil || m.LobeUVs.SheenColor != lobes.SheenColor {
		t.Errorf("the sheen color map reads %+v, want %+v", m.LobeUVs, lobes.SheenColor)
	}
	if m := partMaterial(&scenemodel.Part{Material: scenemodel.Material{UVRotation: float32(math.NaN())}}); m.UVTransform != (render3d.UVTransform{}) {
		t.Errorf("a rotation that is not a number gives %+v", m.UVTransform)
	}
}
