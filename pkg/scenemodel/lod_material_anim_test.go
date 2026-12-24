package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestBindAnimClipAnimatesLODLevelMaterials checks that BindAnimClip's material tracks blend into a coarser LOD level's own material (PartLOD.Material), the billboard card of the tree, as they do into the parts' materials and as cutscene.TimelinePlayer's do (#4076).
func TestBindAnimClipAnimatesLODLevelMaterials(t *testing.T) {
	built := buildTreeModel(t, treeLODModelDoc(t))
	trunk := &built.Drawables[0].Parts[0]
	card := trunk.LODs[2].Material
	if card == nil {
		t.Fatal("trunk LOD 2 has no material of its own")
	}
	clip := &resource.Animation{
		Header: resource.NewHeader(resource.KindAnimation),
		Length: 1,
		Tracks: []resource.Track{
			{Target: "tree", Property: animclip.PropertyMaterialOpacity, Keys: []resource.Key{{Time: 0, Value: 1}, {Time: 1, Value: 0}}},
			{Target: "tree", Property: animclip.PropertyMaterialMetallic, Keys: []resource.Key{{Time: 0, Value: 0}, {Time: 1, Value: 1}}},
		},
	}
	player, err := animclip.NewPlayer(clip, nil, scenemodel.BindAnimClip(built, "tree"))
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	player.Play()
	player.Update(500 * time.Millisecond)
	for name, m := range map[string]*scenemodel.Material{"trunk": &trunk.Material, "card": card} {
		if !near32(m.BaseColor.W, 0.5) || !near32(m.Metallic, 0.5) || m.AlphaMode != render3d.AlphaBlend {
			t.Errorf("%s @0.5s: BaseColor.W %v, Metallic %v, AlphaMode %v; want 0.5, 0.5 and AlphaBlend", name, m.BaseColor.W, m.Metallic, m.AlphaMode)
		}
	}
}

// TestApplyPointersReachLODLevelMaterials checks that a KHR_animation_pointer sample on a glTF material that only a coarser LOD level draws with, the billboard card's, drives that level's own material (#4076).
func TestApplyPointersReachLODLevelMaterials(t *testing.T) {
	built := buildTreeModel(t, treeLODModelDoc(t))
	trunk := &built.Drawables[0].Parts[0]
	card := trunk.LODs[2].Material
	if card == nil {
		t.Fatal("trunk LOD 2 has no material of its own")
	}
	trunkColor := trunk.Material.BaseColor
	want := math3d.Vec4{X: 0.5, Y: 0.25, Z: 1, W: 0.75}
	if n := built.ApplyPointers("tree", []gltf.PointerSample{{Pointer: "/materials/2/pbrMetallicRoughness/baseColorFactor", Values: []float32{want.X, want.Y, want.Z, want.W}}}); n != 1 {
		t.Fatalf("ApplyPointers applied %d samples, want 1", n)
	}
	if card.BaseColor != want {
		t.Errorf("card BaseColor = %v, want %v", card.BaseColor, want)
	}
	if trunk.Material.BaseColor != trunkColor {
		t.Errorf("trunk BaseColor = %v, want %v unchanged", trunk.Material.BaseColor, trunkColor)
	}
}

// skinnedLODOwnMaterialGLTF returns skinnedLODGLTF with Body drawn with material Skin and Body_LOD1 with a material of its own, Atlas.
func skinnedLODOwnMaterialGLTF(t *testing.T) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(skinnedLODGLTF(t), &doc); err != nil {
		t.Fatal(err)
	}
	doc["materials"] = []any{
		map[string]any{"name": "Skin", "pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{1, 0.1, 0.1, 1}}},
		map[string]any{"name": "Atlas", "pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{0.1, 0.1, 1, 1}}},
	}
	meshes := doc["meshes"].([]any)
	for i := range 2 {
		meshes[i].(map[string]any)["primitives"].([]any)[0].(map[string]any)["material"] = i
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestRendererSkinsOwnMaterialLODOnlyWhenDrawn renders a skinned body whose LOD1 has a material of its own, which Renderer draws as a record of its own, and checks that a near frame skins only the base part, as it would without the level's material, while a far frame draws the level following the joints (#4076).
func TestRendererSkinsOwnMaterialLODOnlyWhenDrawn(t *testing.T) {
	const width, height = 96, 72
	built := buildSkinSetsModel(t, skinnedLODOwnMaterialGLTF(t))
	body := skinnedLODBody(t, built)
	if lods := body.Parts[0].LODs; len(lods) != 2 || lods[1].Material == nil {
		t.Fatalf("Body has %d LOD levels, want 2 with LOD1 drawing its own material", len(lods))
	}
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "skinned-lod-material"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	// frame renders from z and returns the parts skinned, the LOD drawn and the mean x of the drawn pixels.
	frame := func(z float32) (int, int, float64) {
		t.Helper()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: z}, math3d.DegToRad(45), float32(width)/height, 0.1, 200)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		stats, err := r.Prepare(cam, levelLights)
		if err != nil {
			t.Fatal(err)
		}
		plan := r.Plan()
		if len(plan.Opaque) != 1 {
			t.Fatalf("plan.Opaque = %+v from z=%v, want one draw", plan.Opaque, z)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatal(err)
		}
		img := sr.Image()
		bg := img.Pix[:4]
		var sum, n float64
		for y := range height {
			for x := range width {
				o := img.PixOffset(x, y)
				if !bytes.Equal(img.Pix[o:o+3], bg[:3]) {
					sum += float64(x)
					n++
				}
			}
		}
		if n == 0 {
			t.Fatalf("nothing drawn from z=%v", z)
		}
		return stats.SkinnedParts, plan.Opaque[0].LODIndex, sum / n
	}
	if skinned, lod, _ := frame(8); skinned != 1 || lod != 0 {
		t.Fatalf("near frame skinned %d parts and drew LOD %d, want 1 part and LOD0", skinned, lod)
	}
	_, farLOD, farX := frame(60)
	if farLOD != 1 {
		t.Fatalf("far frame drew LOD %d, want LOD1", farLOD)
	}
	j0 := body.Skin.Joints[0]
	j0.SetLocal(math3d.Transform{Pos: math3d.Vec3{X: 6}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()})
	if skinned, lod, _ := frame(8); skinned != 1 || lod != 0 {
		t.Fatalf("near frame after moving J0 skinned %d parts and drew LOD %d, want 1 part and LOD0", skinned, lod)
	}
	if _, lod, x := frame(60); lod != 1 || !(x-farX >= 2) {
		t.Fatalf("far frame after moving J0: LOD %d, mean x %.1f from %.1f, want LOD1 moved right", lod, x, farX)
	}
}
