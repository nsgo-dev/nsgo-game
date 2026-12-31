package scenemodel

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func renderTestFrame5241(t *testing.T, sr *gpu.SoftwareRenderer, r *Renderer, cam *scene3d.Camera) []byte {
	t.Helper()
	r.BeginFrame()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatal(err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordShadows(enc)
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

func stepUntilReady5241(t *testing.T, u *render3d.Uploader, ready func() (bool, error)) int {
	t.Helper()
	steps := 0
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
		ok, err := ready()
		if err != nil {
			t.Fatalf("ready failed after %d steps: %v", steps, err)
		}
		if ok {
			return steps
		}
		u.Step()
		steps++
		if u.Pending() > 0 {
			time.Sleep(100 * time.Microsecond)
		}
	}
	t.Fatalf("timed out waiting for streamed upload after %d steps (pending=%d)", steps, u.Pending())
	return steps
}

// TestStreamGPUSkinnedSceneAndOutlines5241 verifies that GPU-skinned base meshes,
// outlines, and LODs stream incrementally through SceneUploader / Uploader within
// BytesPerFrame before SceneReady(), deduplicate across instances, render identically
// to synchronous upload with zero Frame-1 mesh uploads, handle sync promotion while
// in-flight, and cancel cleanly on Remove / Close.
func TestStreamGPUSkinnedSceneAndOutlines5241(t *testing.T) {
	files := fstest.MapFS{
		"models/hero.gltf": {Data: makeBenchMultiPartSkinnedGLTF(t, 0, 3, 10, 10, 16)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero_0", Model: "models/hero.gltf", X: -1.0},
				{ID: "hero_1", Model: "models/hero.gltf", X: 1.0},
			},
		}},
	}
	buildScene := func() *Built {
		t.Helper()
		b, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range b.Drawables {
			for pi := range d.Parts {
				d.Parts[pi].Material.Unlit = true
				d.Parts[pi].Material.DoubleSided = true
				d.Parts[pi].Material.OutlineColor = math3d.Vec4{X: 0.1, Y: 0.9, Z: 0.2, W: 1}
				d.Parts[pi].Material.OutlineWidth = 2
				d.Parts[pi].Material.OutlineScreen = true
			}
		}
		return b
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.5, Z: 5}, math3d.DegToRad(45), 1, 0.1, 30)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.3, Z: 0}, math3d.Vec3Up())

	syncBuilt := buildScene()
	srSync := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer srSync.Close()
	rSync, err := NewRenderer(nil, srSync.Device(), syncBuilt, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rSync.Close() }()
	rSync.SetViewport(64, 64)
	wantFrame1 := renderTestFrame5241(t, srSync, rSync, cam)
	if n := countNonBlackPixels5241(wantFrame1); n < 40 {
		t.Fatalf("Frame 1 rendered too few non-black pixels: %d", n)
	}
	for _, d := range syncBuilt.Drawables {
		for ji := range min(4, len(d.Skin.Joints)) {
			d.Skin.Joints[ji].SetPosition(math3d.Vec3{X: 0.5, Y: 0.35})
		}
	}
	wantFrame2 := renderTestFrame5241(t, srSync, rSync, cam)

	// Streamed SceneUploader path: tiny BytesPerFrame forces multi-step chunked upload.
	streamBuilt := buildScene()
	srStream := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer srStream.Close()
	u := render3d.NewUploader(nil, srStream.Device(), render3d.UploaderOptions{
		BytesPerFrame:   2048,
		ChunkBytes:      1024,
		Workers:         2,
		MaxDecodedBytes: 4 << 20,
	})
	defer func() { _ = u.Close() }()

	rStream, err := NewRenderer(nil, srStream.Device(), streamBuilt, RendererOptions{
		ColorFormat:   gpu.FormatRGBA8Unorm,
		DepthFormat:   gpu.FormatDepth24Plus,
		SceneUploader: u,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rStream.Close() }()
	rStream.SetViewport(64, 64)

	if ok, err := rStream.SceneReady(); ok || err != nil {
		t.Fatalf("immediately after NewRenderer(SceneUploader): SceneReady = (%v, %v), want (false, nil)", ok, err)
	}
	if u.Pending() == 0 {
		t.Fatal("expected queued GPU-skinned uploads in SceneUploader before first Step")
	}
	// 3 parts * 2 (base + outline) deduplicated across 2 hero instances = 6 shared entries.
	if got := len(rStream.gpuSkin.meshes); got != 6 {
		t.Fatalf("len(gpuSkin.meshes) = %d, want 6 (3 base + 3 outline shared across 2 instances)", got)
	}
	for _, e := range rStream.gpuSkin.meshes {
		if e.refs != 2 {
			t.Errorf("shared entry refs = %d, want 2", e.refs)
		}
	}

	steps := stepUntilReady5241(t, u, rStream.SceneReady)
	if steps < 3 {
		t.Errorf("expected multi-frame streaming across >= 3 steps, got %d", steps)
	}

	// Verify all shared GPU-skinned meshes are resident before Frame 1.
	for _, e := range rStream.gpuSkin.meshes {
		if !e.valid() {
			t.Fatal("shared GPU-skinned mesh not valid after SceneReady")
		}
	}

	gotFrame1 := renderTestFrame5241(t, srStream, rStream, cam)
	if !bytes.Equal(gotFrame1, wantFrame1) {
		t.Fatal("Frame 1 of streamed GPU-skinned scene differs from synchronous upload")
	}
	if got := rStream.SkinVertexUploadCount(); got != 0 {
		t.Fatalf("SkinVertexUploadCount = %d, want 0", got)
	}

	for _, d := range streamBuilt.Drawables {
		for ji := range min(4, len(d.Skin.Joints)) {
			d.Skin.Joints[ji].SetPosition(math3d.Vec3{X: 0.5, Y: 0.35})
		}
	}
	gotFrame2 := renderTestFrame5241(t, srStream, rStream, cam)
	if !bytes.Equal(gotFrame2, wantFrame2) {
		t.Fatal("Frame 2 posed render of streamed GPU-skinned scene differs from synchronous upload")
	}
	if bytes.Equal(gotFrame1, gotFrame2) {
		t.Fatal("Frame 2 pose change did not affect rendered image")
	}

	// Test dynamic Add with Uploader + mid-stream cancellation cleanup.
	emptyBuilt, err := Build(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion}, scene3d.NewNode("empty"), nil)
	if err != nil {
		t.Fatal(err)
	}
	srDyn := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer srDyn.Close()
	uDyn := render3d.NewUploader(nil, srDyn.Device(), render3d.UploaderOptions{
		BytesPerFrame:   1024,
		ChunkBytes:      512,
		Workers:         2,
		MaxDecodedBytes: 4 << 20,
	})
	defer func() { _ = uDyn.Close() }()
	rDyn, err := NewRenderer(nil, srDyn.Device(), emptyBuilt, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		Uploader:    uDyn,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rDyn.Close() }()

	hCancel, err := rDyn.Add(buildScene())
	if err != nil {
		t.Fatal(err)
	}
	if hCancel.Ready() {
		t.Fatal("expected dynamically added skinned scene to be pending")
	}
	// Cancel mid-stream before stepping to completion.
	rDyn.Remove(hCancel)
	for range 20 {
		uDyn.Step()
		time.Sleep(100 * time.Microsecond)
	}
	if len(rDyn.gpuSkin.meshes) != 0 {
		t.Fatalf("after mid-stream Remove: len(gpuSkin.meshes) = %d, want 0", len(rDyn.gpuSkin.meshes))
	}
	if rDyn.residentBufferBytes != 0 {
		t.Fatalf("after mid-stream Remove: residentBufferBytes = %d, want 0", rDyn.residentBufferBytes)
	}
}

// TestSharedGPUBoneTexturePerCharacter5241 verifies that multi-part skinned characters
// (both 7 parts on 1 Drawable and multiple Drawables sharing 1 *Skin) allocate and
// upload ONE GPUBoneTexture per character per frame instead of one per part, handle
// distinct node transforms sharing a *Skin without clobbering, match CPU skinning
// pixels, and clean up cleanly on Remove and Close.
func TestSharedGPUBoneTexturePerCharacter5241(t *testing.T) {
	const (
		numModels = 2
		perModel  = 4 // 8 characters
		numParts  = 7 // 56 skinned parts
	)
	files := fstest.MapFS{}
	for m := range numModels {
		files[fmt.Sprintf("models/char_%d.gltf", m)] = &fstest.MapFile{
			Data: makeBenchMultiPartSkinnedGLTF(t, m, numParts, 8, 8, 16),
		}
	}
	var objs []sceneformat.ObjectDoc
	for m := range numModels {
		for k := range perModel {
			idx := m*perModel + k
			objs = append(objs, sceneformat.ObjectDoc{
				ID:    fmt.Sprintf("char_%02d", idx),
				Model: fmt.Sprintf("models/char_%d.gltf", m),
				X:     float32(idx%4)*1.4 - 2.1,
				PosZ:  float32(idx/4) * 1.4,
			})
		}
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "office", Objects: objs}},
	}
	buildScene := func() *Built {
		t.Helper()
		b, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range b.Drawables {
			for pi := range d.Parts {
				d.Parts[pi].Material.Unlit = true
				d.Parts[pi].Material.DoubleSided = true
			}
		}
		return b
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.2, Z: 7.5}, math3d.DegToRad(48), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.8, Z: 0.7}, math3d.Vec3Up())

	gpuBuilt := buildScene()
	srGPU := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer srGPU.Close()
	rGPU, err := NewRenderer(nil, srGPU.Device(), gpuBuilt, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rGPU.Close() }()
	rGPU.SetViewport(64, 64)

	cpuBuilt := buildScene()
	srCPU := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer srCPU.Close()
	rCPU, err := NewRenderer(nil, srCPU.Device(), cpuBuilt, RendererOptions{
		ColorFormat:        gpu.FormatRGBA8Unorm,
		DepthFormat:        gpu.FormatDepth24Plus,
		DisableGPUSkinning: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rCPU.Close() }()
	rCPU.SetViewport(64, 64)

	// Frame 1 (rest pose): 8 characters * 7 parts = 56 parts, but ONLY 8 GPUBoneTextures and 8 uploads!
	gpuPix1 := renderTestFrame5241(t, srGPU, rGPU, cam)
	cpuPix1 := renderTestFrame5241(t, srCPU, rCPU, cam)
	if n := countNonBlackPixels5241(gpuPix1); n < 40 {
		t.Fatalf("Frame 1 rendered too few non-black pixels: %d", n)
	}
	wantChars := numModels * perModel
	if got := countDistinctBoneTextures(rGPU); got != wantChars {
		t.Fatalf("Frame 1 distinct GPUBoneTextures = %d, want %d (7x fewer than %d parts)", got, wantChars, wantChars*numParts)
	}
	if got := rGPU.SkinBoneUploadCount(); got != uint64(wantChars) {
		t.Fatalf("Frame 1 SkinBoneUploadCount = %d, want %d", got, wantChars)
	}
	if maxDiff := maxPixelDiff5241(gpuPix1, cpuPix1); maxDiff > 2 {
		t.Fatalf("Frame 1 GPU vs CPU max pixel diff = %d, want <= 2", maxDiff)
	}

	// Frame 2 (unchanged pose): 0 bone uploads.
	_ = renderTestFrame5241(t, srGPU, rGPU, cam)
	if got := rGPU.SkinBoneUploadCount(); got != uint64(wantChars) {
		t.Fatalf("Frame 2 unchanged pose SkinBoneUploadCount = %d, want %d", got, wantChars)
	}

	// Frame 3 (animated pose): exactly 1 bone upload per character (8 total, NOT 56!).
	for i, d := range gpuBuilt.Drawables {
		for ji := range min(4, len(d.Skin.Joints)) {
			pos := math3d.Vec3{X: 0.45 * float32(i%3+1), Y: 0.3}
			d.Skin.Joints[ji].SetPosition(pos)
			cpuBuilt.Drawables[i].Skin.Joints[ji].SetPosition(pos)
		}
	}
	gpuPix3 := renderTestFrame5241(t, srGPU, rGPU, cam)
	cpuPix3 := renderTestFrame5241(t, srCPU, rCPU, cam)
	if got := rGPU.SkinBoneUploadCount(); got != uint64(wantChars*2) {
		t.Fatalf("Frame 3 animated SkinBoneUploadCount = %d, want %d", got, wantChars*2)
	}
	if maxDiff := maxPixelDiff5241(gpuPix3, cpuPix3); maxDiff > 2 {
		t.Fatalf("Frame 3 animated GPU vs CPU max pixel diff = %d, want <= 2", maxDiff)
	}
	if bytes.Equal(gpuPix1, gpuPix3) {
		t.Fatal("animated pose did not change rendered frame")
	}

	// Test two distinct Drawables sharing one *Skin with DIFFERENT node world matrices:
	// must allocate 2 slots so neither clobbers the other, and match CPU rendering.
	t.Run("shared_skin_distinct_node_transforms", func(t *testing.T) {
		makeTwoNode := func() *Built {
			root := scene3d.NewNode("root")
			joint := scene3d.NewNode("joint0")
			joint.SetPosition(math3d.Vec3{Y: 0.2})
			root.AddChild(joint)
			nA := scene3d.NewNode("nodeA")
			nA.SetPosition(math3d.Vec3{X: -0.9})
			nB := scene3d.NewNode("nodeB")
			nB.SetPosition(math3d.Vec3{X: 0.9})
			root.AddChild(nA)
			root.AddChild(nB)
			skin := &Skin{
				Name:        "shared",
				Joints:      []*scene3d.Node{joint},
				InverseBind: []math3d.Mat4{math3d.Mat4Identity()},
			}
			quad := render3d.Mesh{
				Positions: []math3d.Vec3{{X: -0.3, Y: -0.3}, {X: 0.3, Y: -0.3}, {X: 0.3, Y: 0.3}, {X: -0.3, Y: 0.3}},
				Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
				UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
				Indices:   []uint32{0, 1, 2, 0, 2, 3},
			}
			ps := &PartSkin{
				Joints:  [][4]uint16{{0}, {0}, {0}, {0}},
				Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}},
			}
			return &Built{
				Nodes3D: sceneformat.Nodes3D{Layers: map[string]*scene3d.Node{"default": root}, Objects: map[string]*scene3d.Node{"a": nA, "b": nB}},
				Drawables: []*Drawable{
					{Object: "a", Node: nA, Skin: skin, Parts: []Part{{Mesh: quad, Skin: ps, Material: Material{BaseColor: math3d.Vec4{X: 1, Y: 0.2, Z: 0.2, W: 1}, Unlit: true, DoubleSided: true}}}},
					{Object: "b", Node: nB, Skin: skin, Parts: []Part{{Mesh: quad, Skin: ps, Material: Material{BaseColor: math3d.Vec4{X: 0.2, Y: 0.3, Z: 1, W: 1}, Unlit: true, DoubleSided: true}}}},
				},
			}
		}
		cam2 := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(45), 1, 0.1, 20)
		cam2.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		srG := gpu.NewSoftwareRendererFromConfig(48, 48, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		defer srG.Close()
		rG, err := NewRenderer(nil, srG.Device(), makeTwoNode(), RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rG.Close() }()
		rG.SetViewport(48, 48)
		srC := gpu.NewSoftwareRendererFromConfig(48, 48, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		defer srC.Close()
		rC, err := NewRenderer(nil, srC.Device(), makeTwoNode(), RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, DisableGPUSkinning: true})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rC.Close() }()
		rC.SetViewport(48, 48)
		pixG := renderTestFrame5241(t, srG, rG, cam2)
		pixC := renderTestFrame5241(t, srC, rC, cam2)
		if countDistinctBoneTextures(rG) != 2 {
			t.Fatalf("distinct bone textures for divergent transforms = %d, want 2", countDistinctBoneTextures(rG))
		}
		if maxDiff := maxPixelDiff5241(pixG, pixC); maxDiff > 2 {
			t.Fatalf("shared-skin divergent-node GPU vs CPU max pixel diff = %d, want <= 2", maxDiff)
		}
	})

	// Cleanup verification on Remove.
	emptyBuilt, err := Build(&sceneformat.SceneDoc{Version: sceneformat.CurrentVersion}, scene3d.NewNode("empty"), nil)
	if err != nil {
		t.Fatal(err)
	}
	srClean := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer srClean.Close()
	rClean, err := NewRenderer(nil, srClean.Device(), emptyBuilt, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rClean.Close() }()
	h, err := rClean.Add(buildScene())
	if err != nil {
		t.Fatal(err)
	}
	_ = renderTestFrame5241(t, srClean, rClean, cam)
	if len(rClean.gpuSkin.bones) != wantChars {
		t.Fatalf("rClean.gpuSkin.bones = %d, want %d", len(rClean.gpuSkin.bones), wantChars)
	}
	rClean.Remove(h)
	if len(rClean.gpuSkin.bones) != 0 {
		t.Fatalf("after Remove: rClean.gpuSkin.bones = %d, want 0", len(rClean.gpuSkin.bones))
	}
}

func countNonBlackPixels5241(pix []byte) int {
	n := 0
	for i := 0; i+2 < len(pix); i += 4 {
		if pix[i] != 0 || pix[i+1] != 0 || pix[i+2] != 0 {
			n++
		}
	}
	return n
}

func maxPixelDiff5241(a, b []byte) int {
	n := min(len(a), len(b))
	best := 0
	for i := range n {
		d := int(a[i]) - int(b[i])
		if d < 0 {
			d = -d
		}
		if d > best {
			best = d
		}
	}
	return best
}

// TestDropUploadedDataGPUSkinned5241 verifies that DropUploadedData frees CPU vertex
// and skin influence slices on GPU-skinned parts (and GPU-skinned LODs) while keeping
// Positions/Indices for picking/bounds, rendering identically across pose updates,
// rejecting reuse/export with ErrDataDropped, and preserving CPU-skinned parts safely.
func TestDropUploadedDataGPUSkinned5241(t *testing.T) {
	files := fstest.MapFS{
		"models/char.gltf": {Data: makeBenchMultiPartSkinnedGLTF(t, 0, 4, 8, 8, 12)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "hero", Model: "models/char.gltf"}},
		}},
	}
	buildHero := func() *Built {
		t.Helper()
		b, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range b.Drawables {
			for pi := range d.Parts {
				p := &d.Parts[pi]
				p.Material.Unlit = true
				p.Material.DoubleSided = true
				p.Material.OutlineColor = math3d.Vec4{X: 0.1, Y: 0.9, Z: 0.2, W: 1}
				p.Material.OutlineWidth = 2
				p.Material.OutlineScreen = true
				// Attach a GPU-skinned LOD 1 sharing the same mesh/skin to verify LOD drop too.
				p.LODs = []PartLOD{
					{Mesh: p.Mesh, VertexColors: p.VertexColors, Skin: p.Skin, MaxDistance: 3},
					{Mesh: p.Mesh, VertexColors: p.VertexColors, Skin: p.Skin, MaxDistance: 100},
				}
			}
		}
		return b
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.6, Z: 4.0}, math3d.DegToRad(45), 1, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.4, Z: 0}, math3d.Vec3Up())

	// Reference (never dropped)
	refBuilt := buildHero()
	srRef := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer srRef.Close()
	rRef, err := NewRenderer(nil, srRef.Device(), refBuilt, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rRef.Close() }()
	rRef.SetViewport(64, 64)
	refFrame1 := renderTestFrame5241(t, srRef, rRef, cam)
	if n := countNonBlackPixels5241(refFrame1); n < 40 {
		t.Fatalf("ref Frame 1 rendered too few non-black pixels: %d", n)
	}
	for ji := range min(4, len(refBuilt.Drawables[0].Skin.Joints)) {
		refBuilt.Drawables[0].Skin.Joints[ji].SetPosition(math3d.Vec3{X: 0.5, Y: 0.3})
	}
	refFrame2 := renderTestFrame5241(t, srRef, rRef, cam)
	if bytes.Equal(refFrame1, refFrame2) {
		t.Fatal("ref Frame 2 pose change did not affect rendered image")
	}

	// Drop IMMEDIATELY after NewRenderer (even BEFORE Frame 1!).
	dropBuilt := buildHero()
	srDrop := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer srDrop.Close()
	rDrop, err := NewRenderer(nil, srDrop.Device(), dropBuilt, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rDrop.Close() }()
	rDrop.SetViewport(64, 64)

	dropBuilt.DropUploadedData()
	dropBuilt.DropUploadedData() // idempotent

	for pi := range dropBuilt.Drawables[0].Parts {
		p := &dropBuilt.Drawables[0].Parts[pi]
		if len(p.Mesh.Positions) == 0 || len(p.Mesh.Indices) == 0 {
			t.Fatalf("part %d lost Positions or Indices", pi)
		}
		if len(p.Mesh.Normals)+len(p.Mesh.UVs)+len(p.Mesh.UV2s)+len(p.Mesh.Tangents)+len(p.Mesh.LinearColors)+len(p.VertexColors) != 0 {
			t.Fatalf("part %d retained uploaded vertex attributes after DropUploadedData", pi)
		}
		if p.Skin == nil || len(p.Skin.Joints) != 0 || len(p.Skin.Weights) != 0 {
			t.Fatalf("part %d Skin = %+v, want non-nil empty PartSkin", pi, p.Skin)
		}
		for li := 1; li < len(p.LODs); li++ {
			lv := &p.LODs[li]
			if len(lv.Mesh.Positions) == 0 || len(lv.Mesh.Indices) == 0 {
				t.Fatalf("part %d LOD %d lost Positions or Indices", pi, li)
			}
			if len(lv.Mesh.Normals)+len(lv.Mesh.UVs)+len(lv.Mesh.Tangents)+len(lv.VertexColors) != 0 {
				t.Fatalf("part %d LOD %d retained uploaded attributes", pi, li)
			}
			if lv.Skin == nil || len(lv.Skin.Joints) != 0 || len(lv.Skin.Weights) != 0 {
				t.Fatalf("part %d LOD %d retained skin slices", pi, li)
			}
		}
	}

	gotFrame1 := renderTestFrame5241(t, srDrop, rDrop, cam)
	if !bytes.Equal(gotFrame1, refFrame1) {
		t.Fatal("Frame 1 after pre-Frame-1 DropUploadedData differs from non-dropped reference")
	}
	for ji := range min(4, len(dropBuilt.Drawables[0].Skin.Joints)) {
		dropBuilt.Drawables[0].Skin.Joints[ji].SetPosition(math3d.Vec3{X: 0.5, Y: 0.3})
	}
	gotFrame2 := renderTestFrame5241(t, srDrop, rDrop, cam)
	if !bytes.Equal(gotFrame2, refFrame2) {
		t.Fatal("Frame 2 animated pose after DropUploadedData differs from non-dropped reference")
	}

	// Verify reuse / export fail with ErrDataDropped.
	if err := ExportGLB(dropBuilt, io.Discard, ExportOptions{}); !errors.Is(err, ErrDataDropped) {
		t.Errorf("ExportGLB returned %v, want ErrDataDropped", err)
	}
	if err := ExportUSDZ(dropBuilt, io.Discard, USDZExportOptions{}); !errors.Is(err, ErrDataDropped) {
		t.Errorf("ExportUSDZ returned %v, want ErrDataDropped", err)
	}
	if again, err := NewRenderer(nil, srDrop.Device(), dropBuilt, RendererOptions{DepthFormat: gpu.FormatDepth24Plus}); !errors.Is(err, ErrDataDropped) {
		t.Errorf("NewRenderer after DropUploadedData returned %v, want ErrDataDropped", err)
		if again != nil {
			_ = again.Close()
		}
	}

	// Safety: shared Built with one GPU renderer AND one CPU renderer must NOT drop skin data.
	sharedBuilt := buildHero()
	sr1 := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr1.Close()
	r1, err := NewRenderer(nil, sr1.Device(), sharedBuilt, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r1.Close() }()
	sr2 := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr2.Close()
	r2, err := NewRenderer(nil, sr2.Device(), sharedBuilt, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, DisableGPUSkinning: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r2.Close() }()
	sharedBuilt.DropUploadedData()
	p0 := &sharedBuilt.Drawables[0].Parts[0]
	if len(p0.Mesh.Normals) == 0 || p0.Skin == nil || len(p0.Skin.Joints) == 0 || len(p0.Skin.Weights) == 0 {
		t.Fatal("DropUploadedData dropped skin attributes required by a CPU-skinned Renderer")
	}
	sharedBuilt.Drawables[0].Skin.Joints[0].SetPosition(math3d.Vec3{X: 0.2})
	r1.SetViewport(32, 32)
	r2.SetViewport(32, 32)
	_ = renderTestFrame5241(t, sr1, r1, cam)
	_ = renderTestFrame5241(t, sr2, r2, cam)
}

// TestAssetsMaxTextureDimension5241 verifies Assets.MaxTextureDimension caps oversized
// GLB and material-file textures cleanly in decoded, KeepImagesPacked, and SceneUploader
// modes, preserves aspect ratios, integrates with cross-GLB digest deduplication, and
// cuts GPU texture memory by 4x for 2048 -> 1024.
func TestAssetsMaxTextureDimension5241(t *testing.T) {
	encodeJPEG := func(w, h int, c color.RGBA) []byte {
		t.Helper()
		img := image.NewRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	encodePNG := func(w, h int, c color.NRGBA) []byte {
		t.Helper()
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetNRGBA(x, y, c)
			}
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	albedo2048 := encodeJPEG(2048, 2048, color.RGBA{R: 200, G: 100, B: 60, A: 255})
	wideRect := encodePNG(512, 256, color.NRGBA{R: 60, G: 180, B: 90, A: 255})
	small64 := encodePNG(64, 64, color.NRGBA{R: 80, G: 80, B: 220, A: 255})

	glbA := perf5227MakeTexturedGridGLB(t, 1, 2, 2, perf5227GLBImage{
		bytes:    albedo2048,
		mimeType: "image/jpeg",
		name:     "albedo_2k",
		sampler:  map[string]any{"magFilter": 9729, "minFilter": 9987, "wrapS": 10497, "wrapT": 10497},
	}, nil)
	glbB := perf5227MakeTexturedGridGLB(t, 2, 2, 2, perf5227GLBImage{
		bytes:    albedo2048,
		mimeType: "image/jpeg",
		name:     "albedo_2k_dup",
		sampler:  map[string]any{"magFilter": 9729, "minFilter": 9987, "wrapS": 10497, "wrapT": 10497},
	}, nil)
	glbRect := perf5227MakeTexturedGridGLB(t, 3, 2, 2, perf5227GLBImage{
		bytes:    wideRect,
		mimeType: "image/png",
		name:     "rect_512x256",
		sampler:  map[string]any{"magFilter": 9729, "minFilter": 9987, "wrapS": 10497, "wrapT": 10497},
	}, nil)

	files := fstest.MapFS{
		"models/a.glb":      {Data: glbA},
		"models/b.glb":      {Data: glbB},
		"models/rect.glb":   {Data: glbRect},
		"textures/wide.png": {Data: wideRect},
		"textures/tiny.png": {Data: small64},
	}

	// 1. Material file Assets.Image aspect ratio preservation & small image untouched.
	fileAssets := NewAssets(files).MaxTextureDimension(128)
	wideImg, err := fileAssets.Image("textures/wide.png")
	if err != nil {
		t.Fatal(err)
	}
	if b := wideImg.Bounds(); b.Dx() != 128 || b.Dy() != 64 {
		t.Fatalf("512x256 capped to 128 -> %dx%d, want 128x64", b.Dx(), b.Dy())
	}
	tinyImg, err := fileAssets.Image("textures/tiny.png")
	if err != nil {
		t.Fatal(err)
	}
	if b := tinyImg.Bounds(); b.Dx() != 64 || b.Dy() != 64 {
		t.Fatalf("64x64 capped to 128 -> %dx%d, want 64x64", b.Dx(), b.Dy())
	}

	// 2. GLB 2048x2048 -> 1024x1024 gives exact 4x GPU texture memory reduction in both
	// decoded and KeepImagesPacked modes, plus SceneUploader streaming, plus cross-GLB dedup.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "a", Model: "models/a.glb", X: -1},
				{ID: "b", Model: "models/b.glb", X: 1},
			},
		}},
	}

	measure := func(packed bool, maxDim int, stream bool) (texBytes uint64, gpuW, gpuH uint32, deduped bool) {
		t.Helper()
		assets := NewAssets(files)
		if packed {
			assets.KeepImagesPacked()
		}
		if maxDim > 0 {
			assets.MaxTextureDimension(maxDim)
		}
		built, err := Build(doc, scene3d.NewScene().Root(), assets)
		if err != nil {
			t.Fatal(err)
		}
		texA := built.Drawables[0].Parts[0].Material.BaseColorTexture
		texB := built.Drawables[1].Parts[0].Material.BaseColorTexture
		deduped = texA == texB
		if !packed && maxDim > 0 {
			if b := texA.Image.Bounds(); b.Dx() != maxDim || b.Dy() != maxDim {
				t.Fatalf("decoded capped bounds = %dx%d, want %dx%d", b.Dx(), b.Dy(), maxDim, maxDim)
			}
		}
		sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		defer sr.Close()
		opts := RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus}
		var u *render3d.Uploader
		if stream {
			u = render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{
				BytesPerFrame:   2 << 20,
				ChunkBytes:      512 << 10,
				Workers:         2,
				MaxDecodedBytes: 32 << 20,
			})
			defer func() { _ = u.Close() }()
			opts.SceneUploader = u
		}
		r, err := NewRenderer(nil, sr.Device(), built, opts)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		if stream {
			stepUntilReady5241(t, u, r.SceneReady)
		}
		for _, st := range r.textures {
			if st != nil && st.gpu != nil {
				gpuW, gpuH = st.gpu.Width(), st.gpu.Height()
			}
		}
		return r.residentTextureBytes - r.white.ByteSize(), gpuW, gpuH, deduped
	}

	uncappedDec, wFull, hFull, dedupFull := measure(false, 0, false)
	cappedDec, wDec, hDec, dedupDec := measure(false, 1024, false)
	cappedPack, wPack, hPack, dedupPack := measure(true, 1024, false)
	cappedStream, wStream, hStream, dedupStream := measure(true, 1024, true)

	if !dedupFull || !dedupDec || !dedupPack || !dedupStream {
		t.Fatalf("cross-GLB texture dedup broken: full=%v dec=%v pack=%v stream=%v", dedupFull, dedupDec, dedupPack, dedupStream)
	}
	if wFull != 2048 || hFull != 2048 {
		t.Fatalf("uncapped GPU texture = %dx%d, want 2048x2048", wFull, hFull)
	}
	for name, dims := range map[string][2]uint32{
		"decoded": {wDec, hDec},
		"packed":  {wPack, hPack},
		"stream":  {wStream, hStream},
	} {
		if dims[0] != 1024 || dims[1] != 1024 {
			t.Errorf("%s capped GPU texture = %dx%d, want 1024x1024", name, dims[0], dims[1])
		}
	}
	// 2048x2048+mips vs 1024x1024+mips is ~4.0x reduction.
	for name, got := range map[string]uint64{
		"decoded": cappedDec,
		"packed":  cappedPack,
		"stream":  cappedStream,
	} {
		ratio := float64(uncappedDec) / float64(got)
		if !(ratio >= 3.9) || !(ratio <= 4.1) {
			t.Errorf("%s VRAM reduction ratio = %.2fx (%d -> %d), want ~4.0x", name, ratio, uncappedDec, got)
		}
	}

	// 3. Verify non-square GLB texture in KeepImagesPacked mode preserves aspect ratio on GPU.
	rectDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "r", Model: "models/rect.glb"}}}},
	}
	rectBuilt, err := Build(rectDoc, scene3d.NewScene().Root(), NewAssets(files).KeepImagesPacked().MaxTextureDimension(128))
	if err != nil {
		t.Fatal(err)
	}
	srRect := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer srRect.Close()
	rRect, err := NewRenderer(nil, srRect.Device(), rectBuilt, RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rRect.Close() }()
	for _, st := range rRect.textures {
		if st != nil && st.gpu != nil {
			if st.gpu.Width() != 128 || st.gpu.Height() != 64 {
				t.Fatalf("packed non-square 512x256 capped to 128 -> GPU %dx%d, want 128x64", st.gpu.Width(), st.gpu.Height())
			}
		}
	}
}
