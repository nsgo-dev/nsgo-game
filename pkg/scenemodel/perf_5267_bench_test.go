package scenemodel

import (
	"fmt"
	"math"
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func build500SkinnedBuilt(b *testing.B) (*Built, *Renderer) {
	b.Helper()
	const n = 500
	objects := make([]sceneformat.ObjectDoc, 0, n)
	for i := range n {
		objects = append(objects, sceneformat.ObjectDoc{
			ID:    fmt.Sprintf("c%d", i),
			X:     float32(i%25) * 4,
			PosZ:  -float32(i/25) * 4,
			Model: "RiggedSimple.gltf",
		})
	}
	built, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "skinned500",
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: objects}},
	}, scene3d.NewScene().Root(), NewAssets(os.DirFS("../gltf/testdata/khronos/RiggedSimple/glTF")))
	if err != nil {
		b.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	b.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		b.Fatalf("NewRenderer: %v", err)
	}
	b.Cleanup(func() { _ = r.Close() })
	return built, r
}

// BenchmarkCanGPUSkinAtRegister500Skinned measures registration-time GPU skin eligibility
// checks across 500 skinned parts in a scene without lightmaps.
func BenchmarkCanGPUSkinAtRegister500Skinned(b *testing.B) {
	built, r := build500SkinnedBuilt(b)
	b.ReportAllocs()
	b.ResetTimer()
	var eligible int
	for b.Loop() {
		eligible = 0
		for _, d := range built.Drawables {
			for pi := range d.Parts {
				if r.canGPUSkinAtRegister(built, d, &d.Parts[pi], 0, 0) {
					eligible++
				}
			}
		}
	}
	if eligible == 0 {
		b.Fatal("expected skinned parts to be GPU-skin eligible")
	}
}

func buildMixedStaticAndSkinnedScene(tb testing.TB, rigidCount, skinnedCount, localLightCount int) (*Built, *Renderer, *scene3d.Camera) {
	tb.Helper()
	boxBuilt, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "box-template",
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "box", Model: "Box.gltf"}}}},
	}, scene3d.NewScene().Root(), NewAssets(os.DirFS("../gltf/testdata/khronos/Box/glTF")))
	if err != nil {
		tb.Fatalf("Build box template: %v", err)
	}
	if len(boxBuilt.Drawables) == 0 || len(boxBuilt.Drawables[0].Parts) == 0 {
		tb.Fatal("box template has no drawable parts")
	}
	boxPartTemplate := boxBuilt.Drawables[0].Parts[0]

	sunIntensity := float32(1.5)
	lampIntensity := float32(4.0)
	objects := make([]sceneformat.ObjectDoc, 0, skinnedCount+localLightCount+1)
	objects = append(objects, sceneformat.ObjectDoc{
		ID:   "sun",
		RotX: -math.Pi / 3,
		Light: &sceneformat.LightDoc{
			Kind:      sceneformat.LightDirectional,
			Intensity: &sunIntensity,
			Shadows:   true,
		},
	})
	for i := range skinnedCount {
		objects = append(objects, sceneformat.ObjectDoc{
			ID:    fmt.Sprintf("char_%d", i),
			X:     float32(i%5)*5 - 10,
			PosZ:  -float32(i/5)*5 - 5,
			Model: "RiggedSimple.gltf",
		})
	}
	for i := range localLightCount {
		objects = append(objects, sceneformat.ObjectDoc{
			ID:   fmt.Sprintf("lamp_%d", i),
			X:    float32(i%8)*6 - 21,
			Y:    3.5,
			PosZ: -float32(i/8)*6 - 4,
			Light: &sceneformat.LightDoc{
				Kind:      sceneformat.LightPoint,
				Intensity: &lampIntensity,
				Range:     12.0,
			},
		})
	}

	root := scene3d.NewScene().Root()
	built, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "mixed-static-skinned",
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: objects}},
	}, root, NewAssets(os.DirFS("../gltf/testdata/khronos/RiggedSimple/glTF")))
	if err != nil {
		tb.Fatalf("Build skinned/lights: %v", err)
	}

	// Nest rigid drawables under district -> block -> prop nodes (depth 3) to reflect real scene hierarchies.
	const districts = 4
	districtNodes := make([]*scene3d.Node, districts)
	for di := range districts {
		dn := scene3d.NewNode(fmt.Sprintf("district_%d", di))
		dn.SetLocal(math3d.Transform{Pos: math3d.Vec3{X: float32(di%2)*30 - 15, Z: -float32(di/2) * 30}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
		root.AddChild(dn)
		districtNodes[di] = dn
	}
	baseMeshID := uint32(built.Meshes)
	baseMatID := uint32(built.Materials)
	built.Meshes++
	built.Materials += 2

	for i := range rigidCount {
		parent := districtNodes[i%districts]
		block := scene3d.NewNode(fmt.Sprintf("block_%d", i))
		block.SetLocal(math3d.Transform{Pos: math3d.Vec3{X: float32(i%10)*2.5 - 11, Z: -float32((i/10)%10) * 2.5}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
		parent.AddChild(block)

		node := scene3d.NewNode(fmt.Sprintf("rigid_%d", i))
		node.SetLocal(math3d.Transform{Pos: math3d.Vec3{Y: 0.5}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
		block.AddChild(node)

		part := boxPartTemplate
		part.MeshID = baseMeshID
		part.meshKey = meshKey{}
		part.materialKey = materialKey{}
		if i%3 == 0 {
			part.MaterialID = baseMatID + 1
			part.Material.Clearcoat = 0.6
			part.Material.ClearcoatRoughness = 0.15
		} else {
			part.MaterialID = baseMatID
		}
		built.Drawables = append(built.Drawables, &Drawable{
			Object: fmt.Sprintf("rigid_%d", i),
			Node:   node,
			Parts:  []Part{part},
		})
	}

	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	tb.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		tb.Fatalf("NewRenderer: %v", err)
	}
	tb.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 28, Z: 32}, math3d.DegToRad(60), 16.0/9.0, 0.2, 250)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -20}, math3d.Vec3Up())
	return built, r, cam
}

// BenchmarkPrepareSceneSteadyStaticAndSkinned measures steady-state PrepareScene
// on a mixed scene of 400 rigid parts (including clearcoat materials), 20 skinned
// characters, a directional shadow caster, and 32 local point lights.
func BenchmarkPrepareSceneSteadyStaticAndSkinned(b *testing.B) {
	_, r, cam := buildMixedStaticAndSkinnedScene(b, 400, 20, 32)
	if _, err := r.PrepareScene(cam); err != nil {
		b.Fatalf("warmup PrepareScene: %v", err)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		b.Fatalf("warmup2 PrepareScene: %v", err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := r.PrepareScene(cam); err != nil {
			b.Fatal(err)
		}
	}
}
