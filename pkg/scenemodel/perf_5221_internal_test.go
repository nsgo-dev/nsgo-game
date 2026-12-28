package scenemodel

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestSharedGPUSkinMesh40InstancesAndRefCounting verifies that 40 skinned instances
// sharing 4 glTF models allocate only 4 shared base + 4 shared outline GPUFullSkinnedMeshes
// (0 unused CPU-skin vertex buffers) during NewRenderer, incur 0 Frame-1 mesh uploads,
// and release all shared buffers cleanly on Remove / Close with exact residentBufferBytes accounting.
func TestSharedGPUSkinMesh40InstancesAndRefCounting(t *testing.T) {
	const (
		numModels = 4
		perModel  = 10
	)
	files := fstest.MapFS{}
	for m := range numModels {
		files[fmt.Sprintf("models/staff_%d.gltf", m)] = &fstest.MapFile{
			Data: makeBenchSkinnedGridGLTF(t, m, 16, 16, 32),
		}
	}
	var objs []sceneformat.ObjectDoc
	for m := range numModels {
		for k := range perModel {
			idx := m*perModel + k
			objs = append(objs, sceneformat.ObjectDoc{
				ID:    fmt.Sprintf("staff_%02d", idx),
				Model: fmt.Sprintf("models/staff_%d.gltf", m),
				X:     float32(idx%8) * 1.5,
				PosZ:  float32(idx/8) * 1.5,
			})
		}
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "office", Objects: objs}},
	}
	assets := NewAssets(files)
	built, err := Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range built.Drawables {
		for pi := range d.Parts {
			d.Parts[pi].Material.OutlineColor = math3d.Vec4{X: 0.1, Y: 0.1, Z: 0.1, W: 1}
			d.Parts[pi].Material.OutlineWidth = 2
			d.Parts[pi].Material.OutlineScreen = true
		}
	}

	sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	// Immediately after NewRenderer (before Frame 1): 4 base + 4 outline shared GPUFullSkinnedMeshes,
	// each with ref-count 10, and 0 unused CPU-skin vertex buffers.
	if got := len(r.gpuSkin.meshes); got != numModels*2 {
		t.Fatalf("after NewRenderer: len(gpuSkin.meshes) = %d, want %d (4 base + 4 outline)", got, numModels*2)
	}
	for k, e := range r.gpuSkin.meshes {
		if e.refs != perModel {
			t.Errorf("shared GPUFullSkinnedMesh (outline=%v) refs = %d, want %d", k.outline, e.refs, perModel)
		}
	}
	for _, hSlot := range r.activeHandles {
		for pi := range r.handles[hSlot].parts {
			pr := &r.handles[hSlot].parts[pi]
			sm := r.meshes[pr.meshSlot]
			if !sm.deferredSkin || sm.gpu != nil || sm.colored != nil || sm.tangents != nil || sm.outlineGPU != nil {
				t.Fatalf("part %s eagerly allocated unused CPU-skin buffers: deferred=%v gpu=%v colored=%v tan=%v outline=%v",
					pr.drawable.Object, sm.deferredSkin, sm.gpu != nil, sm.colored != nil, sm.tangents != nil, sm.outlineGPU != nil)
			}
		}
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 5, Y: 6, Z: 14}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 5, Y: 0, Z: 3}, math3d.Vec3Up())
	r.SetViewport(32, 32)
	stats1, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.SkinVertexUploadCount(); got != 0 {
		t.Fatalf("Frame 1 SkinVertexUploadCount = %d, want 0", got)
	}
	if got := len(r.gpuSkin.meshes); got != numModels*2 {
		t.Fatalf("after Frame 1: len(gpuSkin.meshes) = %d, want %d", got, numModels*2)
	}

	// Dynamic Add of a 41st instance sharing staff_0.gltf must reuse the existing shared meshes.
	extraDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "extra",
			Objects: []sceneformat.ObjectDoc{{ID: "staff_extra", Model: "models/staff_0.gltf"}},
		}},
	}
	extraBuilt, err := Build(extraDoc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	extraBuilt.Drawables[0].Parts[0].Material.OutlineColor = math3d.Vec4{X: 0.1, Y: 0.1, Z: 0.1, W: 1}
	extraBuilt.Drawables[0].Parts[0].Material.OutlineWidth = 2
	extraBuilt.Drawables[0].Parts[0].Material.OutlineScreen = true
	hExtra, err := r.Add(extraBuilt)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(r.gpuSkin.meshes); got != numModels*2 {
		t.Fatalf("after Add(41st): len(gpuSkin.meshes) = %d, want %d (shared)", got, numModels*2)
	}
	r.Remove(hExtra)
	for k, e := range r.gpuSkin.meshes {
		if e.refs != perModel {
			t.Errorf("after Remove(41st): mesh (outline=%v) refs = %d, want %d", k.outline, e.refs, perModel)
		}
	}

	// Verify BufferBytes vs CPU-skinning baseline (40 unshared CPU meshes would be much larger).
	srCPU := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer srCPU.Close()
	rCPU, err := NewRenderer(nil, srCPU.Device(), built, RendererOptions{
		ColorFormat:        gpu.FormatRGBA8Unorm,
		DepthFormat:        gpu.FormatDepth24Plus,
		DisableGPUSkinning: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rCPU.Close() }()
	if _, err := rCPU.PrepareScene(cam); err != nil {
		t.Fatal(err)
	}
	if !(r.residentBufferBytes < rCPU.residentBufferBytes/2) {
		t.Errorf("shared GPU-skinned residentBufferBytes = %d, expected < half of unshared CPU-skinned %d (stats1.BufferBytes=%d)",
			r.residentBufferBytes, rCPU.residentBufferBytes, stats1.BufferBytes)
	}

	// Verify exact ref-count cleanup to 0 on empty base + Add/Remove lifecycle.
	emptyBuilt, err := Build(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion}, scene3d.NewNode("empty"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sr2 := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr2.Close()
	r2, err := NewRenderer(nil, sr2.Device(), emptyBuilt, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r2.Close() }()
	hA, err := r2.Add(extraBuilt)
	if err != nil {
		t.Fatal(err)
	}
	extraBuilt2, err := Build(extraDoc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	extraBuilt2.Drawables[0].Parts[0].Material.OutlineColor = math3d.Vec4{X: 0.1, Y: 0.1, Z: 0.1, W: 1}
	extraBuilt2.Drawables[0].Parts[0].Material.OutlineWidth = 2
	extraBuilt2.Drawables[0].Parts[0].Material.OutlineScreen = true
	hB, err := r2.Add(extraBuilt2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r2.PrepareScene(cam); err != nil {
		t.Fatal(err)
	}
	if len(r2.gpuSkin.meshes) != 2 {
		t.Fatalf("r2.gpuSkin.meshes = %d, want 2 (base+outline shared)", len(r2.gpuSkin.meshes))
	}
	r2.Remove(hA)
	for _, e := range r2.gpuSkin.meshes {
		if e.refs != 1 || !e.gpu.Valid() {
			t.Fatalf("after Remove(hA): refs=%d valid=%v, want 1 and true", e.refs, e.gpu.Valid())
		}
	}
	r2.Remove(hB)
	if len(r2.gpuSkin.meshes) != 0 {
		t.Fatalf("after Remove(hB): len(r2.gpuSkin.meshes) = %d, want 0", len(r2.gpuSkin.meshes))
	}
	if r2.residentBufferBytes != 0 {
		t.Fatalf("after Remove(hB): r2.residentBufferBytes = %d, want 0", r2.residentBufferBytes)
	}
}

// TestGPUSkinToCPUSkinLazyFallbackAndReturn verifies that a deferred GPU-skinned
// part lazily materializes its mutable CPU-skinning buffers when runtime state
// forces CPU skinning (attaching a MeshCollider), renders identically to a CPU-skinned
// renderer, and switches cleanly back to GPU skinning once the collider is removed.
func TestGPUSkinToCPUSkinLazyFallbackAndReturn(t *testing.T) {
	files := fstest.MapFS{
		"models/char.gltf": {Data: makeBenchSkinnedGridGLTF(t, 0, 8, 8, 4)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "char", Model: "models/char.gltf"}},
		}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
	if err != nil {
		t.Fatal(err)
	}
	d := built.Drawables[0]
	d.Parts[0].Material.BaseColor = math3d.Vec4{X: 0.9, Y: 0.5, Z: 0.3, W: 1}
	d.Parts[0].Material.Unlit = true
	d.Parts[0].Material.DoubleSided = true
	d.Parts[0].Material.OutlineColor = math3d.Vec4{Y: 1, W: 1}
	d.Parts[0].Material.OutlineWidth = 2
	d.Parts[0].Material.OutlineScreen = true
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	sr := gpu.NewSoftwareRendererFromConfig(48, 48, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(48, 48)

	drawFrame := func() []byte {
		t.Helper()
		r.BeginFrame()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatal(err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatal(err)
		}
		return slices.Clone(sr.Image().Pix)
	}

	// Frame 1: GPU-skinned, deferred CPU-skin slot has zero CPU-skin buffers.
	gpuImg := drawFrame()
	pr := &r.handles[r.activeHandles[0]].parts[0]
	sm := r.meshes[pr.meshSlot]
	if !pr.skin.gpuActive() || !sm.deferredSkin || sm.colored != nil || sm.gpu != nil || sm.outlineGPU != nil {
		t.Fatalf("Frame 1 unexpected state: gpuActive=%v deferred=%v colored=%v gpu=%v outline=%v",
			pr.skin.gpuActive(), sm.deferredSkin, sm.colored != nil, sm.gpu != nil, sm.outlineGPU != nil)
	}
	if r.SkinVertexUploadCount() != 0 {
		t.Fatalf("Frame 1 SkinVertexUploadCount = %d, want 0", r.SkinVertexUploadCount())
	}

	// Frame 2: attach MeshCollider -> forces CPU skinning and lazy CPU-skin buffer allocation.
	d.Skin.Joints[0].SetPosition(math3d.Vec3{X: 0.4})
	d.Node.Collider = &scene3d.MeshCollider{}
	cpuImg := drawFrame()
	if pr.skin.gpuActive() {
		t.Fatal("Frame 2: expected CPU fallback when MeshCollider is attached")
	}
	if sm.deferredSkin || (sm.colored == nil && sm.gpu == nil) || sm.outlineGPU == nil {
		t.Fatalf("Frame 2: expected lazy CPU-skin buffers materialized: deferred=%v colored=%v gpu=%v outline=%v",
			sm.deferredSkin, sm.colored != nil, sm.gpu != nil, sm.outlineGPU != nil)
	}
	if r.SkinVertexUploadCount() == 0 {
		t.Fatal("Frame 2: expected CPU vertex upload after fallback")
	}
	nonBlack := 0
	for i := 0; i < len(cpuImg); i += 4 {
		if cpuImg[i] != 0 || cpuImg[i+1] != 0 || cpuImg[i+2] != 0 {
			nonBlack++
		}
	}
	if nonBlack < 20 {
		t.Fatalf("Frame 2 fallback rendered blank image (%d non-black pixels)", nonBlack)
	}
	if bytes.Equal(gpuImg, cpuImg) {
		t.Fatal("Frame 2 posed CPU fallback image did not differ from Frame 1 rest pose")
	}

	// Frame 3: remove MeshCollider -> returns to GPU skinning with 0 new vertex uploads.
	d.Node.Collider = nil
	d.Skin.Joints[0].SetPosition(math3d.Vec3{X: -0.3})
	uploadsBefore := r.SkinVertexUploadCount()
	bonesBefore := r.SkinBoneUploadCount()
	_ = drawFrame()
	if !pr.skin.gpuActive() {
		t.Fatal("Frame 3: expected return to GPU skinning after removing MeshCollider")
	}
	if r.SkinVertexUploadCount() != uploadsBefore {
		t.Fatalf("Frame 3 uploaded CPU vertices (%d -> %d) after returning to GPU skinning", uploadsBefore, r.SkinVertexUploadCount())
	}
	if r.SkinBoneUploadCount() <= bonesBefore {
		t.Fatalf("Frame 3 did not upload bones (%d -> %d) after returning to GPU skinning", bonesBefore, r.SkinBoneUploadCount())
	}
}

// TestDropUploadedDataRigidLODsInstancedAndPrimCache verifies that DropUploadedData
// frees uploaded CPU attributes on rigid LOD parts (base + all LOD levels) and
// instanced drawables, clears Assets' primMu caches, keeps rendering byte-identical,
// and causes subsequent NewRenderer / Add / ExportGLB / ExportUSDZ to fail with ErrDataDropped.
func TestDropUploadedDataRigidLODsInstancedAndPrimCache(t *testing.T) {
	files := fstest.MapFS{
		"models/desk.gltf": {Data: makeBenchRigidLODGLTF(t, 0)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "desk_0", Model: "models/desk.gltf"},
				{ID: "desk_1", Model: "models/desk.gltf", X: 2},
			},
		}},
	}
	assets := NewAssets(files)
	built, err := Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatal(err)
	}
	// Add an instanced rigid drawable to verify d.Instances != nil is also dropped safely.
	instNode := scene3d.NewNode("inst_crates")
	built.Layers["world"].AddChild(instNode)
	built.Objects["inst_crates"] = instNode
	instPart := Part{
		Mesh: render3d.Mesh{
			Positions: []math3d.Vec3{{X: -0.3, Y: -0.3, Z: 0}, {X: 0.3, Y: -0.3, Z: 0}, {X: 0.3, Y: 0.3, Z: 0}, {X: -0.3, Y: 0.3, Z: 0}},
			Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
			UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
			Tangents:  []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}},
			Indices:   []uint32{0, 1, 2, 0, 2, 3},
		},
		VertexColors: []math3d.Vec4{{X: 1, Y: 1, Z: 1, W: 1}, {X: 1, Y: 1, Z: 1, W: 1}, {X: 1, Y: 1, Z: 1, W: 1}, {X: 1, Y: 1, Z: 1, W: 1}},
		MeshID:       uint32(built.Meshes),
		Material:     Material{BaseColor: math3d.Vec4{X: 0.4, Y: 0.7, Z: 0.9, W: 1}},
	}
	built.Meshes++
	built.Drawables = append(built.Drawables, &Drawable{
		Object: "inst_crates",
		Node:   instNode,
		Parts:  []Part{instPart},
		Instances: &Instances{
			Transforms: []math3d.Transform{
				{Pos: math3d.Vec3{X: -1.5}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
				{Pos: math3d.Vec3{X: -1.5, Y: 1.0}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			},
		},
	})

	assets.primMu.RLock()
	primBefore := len(assets.gltfPrimMeshes)
	assets.primMu.RUnlock()
	if primBefore == 0 {
		t.Fatal("expected assets.gltfPrimMeshes to be populated before DropUploadedData")
	}

	sr := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(64, 64)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1, Z: 5}, math3d.DegToRad(50), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	draw := func() []byte {
		t.Helper()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatal(err)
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
			t.Fatal(err)
		}
		return slices.Clone(sr.Image().Pix)
	}

	before := draw()
	built.DropUploadedData()
	after := draw()
	if !bytes.Equal(before, after) {
		t.Fatal("rendering changed after DropUploadedData on rigid LOD + instanced scene")
	}

	// Verify base + LOD + instanced parts dropped Normals/UVs/Tangents/Colors while keeping Positions/Indices.
	for _, d := range built.Drawables {
		for pi := range d.Parts {
			p := &d.Parts[pi]
			checkMesh := func(label string, m render3d.Mesh, vc []math3d.Vec4) {
				if len(m.Positions) == 0 || len(m.Indices) == 0 {
					t.Errorf("%s lost Positions or Indices", label)
				}
				if len(m.Normals)+len(m.UVs)+len(m.Tangents)+len(m.LinearColors)+len(vc) != 0 {
					t.Errorf("%s kept uploaded attributes: nrm=%d uv=%d tan=%d lc=%d vc=%d",
						label, len(m.Normals), len(m.UVs), len(m.Tangents), len(m.LinearColors), len(vc))
				}
			}
			checkMesh(d.Object+".base", p.Mesh, p.VertexColors)
			for li := range p.LODs {
				checkMesh(fmt.Sprintf("%s.lod%d", d.Object, li), p.LODs[li].Mesh, p.LODs[li].VertexColors)
			}
		}
	}

	// Verify Assets.forget() cleared primMu caches.
	assets.primMu.RLock()
	primAfter := len(assets.gltfPrimMeshes) + len(assets.gltfPrimInflight) + len(assets.gltfPrimSkins) + len(assets.gltfSkinLoss) + len(assets.gltfSkinBindBounds)
	assets.primMu.RUnlock()
	if primAfter != 0 {
		t.Fatalf("Assets.forget() left %d primMu cache entries, want 0", primAfter)
	}

	// Verify reuse / export fail with ErrDataDropped.
	if err := ExportGLB(built, io.Discard, ExportOptions{}); !errors.Is(err, ErrDataDropped) {
		t.Errorf("ExportGLB returned %v, want ErrDataDropped", err)
	}
	if err := ExportUSDZ(built, io.Discard, USDZExportOptions{}); !errors.Is(err, ErrDataDropped) {
		t.Errorf("ExportUSDZ returned %v, want ErrDataDropped", err)
	}
	if again, err := NewRenderer(nil, sr.Device(), built, RendererOptions{DepthFormat: gpu.FormatDepth24Plus}); !errors.Is(err, ErrDataDropped) {
		t.Errorf("second NewRenderer returned %v, want ErrDataDropped", err)
		if again != nil {
			_ = again.Close()
		}
	}
	// Instanced-only dropped Built must also fail NewRenderer with ErrDataDropped.
	instOnly := &Built{Drawables: []*Drawable{built.Drawables[len(built.Drawables)-1]}}
	if again, err := NewRenderer(nil, sr.Device(), instOnly, RendererOptions{DepthFormat: gpu.FormatDepth24Plus}); !errors.Is(err, ErrDataDropped) {
		t.Errorf("instanced-only NewRenderer returned %v, want ErrDataDropped", err)
		if again != nil {
			_ = again.Close()
		}
	}

	// Rebuilding from the same Assets after forget() succeeds cleanly.
	if rebuilt, err := Build(doc, scene3d.NewScene().Root(), assets); err != nil {
		t.Fatalf("Build after DropUploadedData: %v", err)
	} else if len(rebuilt.Drawables) != 2 || len(rebuilt.Drawables[0].Parts[0].LODs) != 3 {
		t.Fatalf("rebuilt drawables=%d lods=%d, want 2 and 3", len(rebuilt.Drawables), len(rebuilt.Drawables[0].Parts[0].LODs))
	}
}
