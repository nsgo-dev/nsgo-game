package scenemodel

import (
	"bytes"
	"image"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestPass9_CopyOnWriteZeroWeightMorphSharingAndIsolation(t *testing.T) {
	doc := makeMorphedSkinnedDoc(t, 16, 12, 8)
	assets := NewAssets(fstest.MapFS{})
	assets.models["models/staff.glb"] = doc

	const count = 20
	scene := makeRepeatedInstancesScene("models/staff.glb", count)
	built, err := Build(scene, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) != count {
		t.Fatalf("drawables = %d, want %d", len(built.Drawables), count)
	}

	// All zero-weight instances must share canonical MeshID, base vertex buffers, and immutable morph template.
	basePart := &built.Drawables[0].Parts[0]
	if !basePart.sharedMorphMesh {
		t.Fatal("expected zero-weight morphed part to be marked sharedMorphMesh")
	}
	for i := 1; i < count; i++ {
		p := &built.Drawables[i].Parts[0]
		if p.MeshID != basePart.MeshID {
			t.Fatalf("instance %d MeshID = %d, want shared %d", i, p.MeshID, basePart.MeshID)
		}
		if &p.Mesh.Positions[0] != &basePart.Mesh.Positions[0] {
			t.Fatalf("instance %d did not share base Positions slice", i)
		}
		if p.morph != basePart.morph {
			t.Fatalf("instance %d did not share immutable zero-weight MorphMesh template", i)
		}
	}

	// Mutating one instance with a non-zero weight detaches only that instance copy-on-write.
	dMut := built.Drawables[7]
	if err := dMut.SetMorphWeights([]float32{0.6, 0, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatalf("SetMorphWeights: %v", err)
	}
	mutPart := &dMut.Parts[0]
	if mutPart.sharedMorphMesh {
		t.Fatal("mutated instance still marked sharedMorphMesh")
	}
	if mutPart.MeshID == basePart.MeshID {
		t.Fatalf("mutated instance kept shared MeshID %d", mutPart.MeshID)
	}
	if int(mutPart.MeshID) >= built.Meshes {
		t.Fatalf("mutated MeshID %d >= built.Meshes %d", mutPart.MeshID, built.Meshes)
	}
	if mutPart.morph == basePart.morph {
		t.Fatal("mutated instance still shares MorphMesh pointer")
	}
	// Siblings remain shared and unaffected at zero weights.
	for i := range count {
		if i == 7 {
			continue
		}
		p := &built.Drawables[i].Parts[0]
		if p.MeshID != basePart.MeshID || !p.sharedMorphMesh {
			t.Fatalf("sibling %d lost shared morph state", i)
		}
		for ti, w := range built.Drawables[i].MorphWeights() {
			if w != 0 {
				t.Fatalf("sibling %d weight[%d] = %g, want 0", i, ti, w)
			}
		}
	}

	// Concurrent SetMorphWeights across distinct drawables must be race-free and assign unique IDs.
	var wg sync.WaitGroup
	for _, idx := range []int{2, 5, 11, 15} {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := built.Drawables[i].SetMorphWeights([]float32{0, 0.25 * float32(i)}); err != nil {
				t.Errorf("concurrent SetMorphWeights(%d): %v", i, err)
			}
		}(idx)
	}
	wg.Wait()
	seenIDs := map[uint32]int{}
	for _, idx := range []int{0, 2, 5, 7, 11, 15} {
		id := built.Drawables[idx].Parts[0].MeshID
		if prev, dup := seenIDs[id]; dup {
			t.Fatalf("drawables %d and %d collided on MeshID %d", prev, idx, id)
		}
		seenIDs[id] = idx
	}

	// Renderer registration and PrepareScene must succeed cleanly on mixed shared + detached morph instances.
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{Label: "pass9-cow-morph", ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2, Z: 10}, math3d.DegToRad(45), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
}

func TestPass9_DownscaleYCbCr420Parity(t *testing.T) {
	const w, h = 128, 96
	yc := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := range h {
		for x := range w {
			yc.Y[y*yc.YStride+x] = uint8((x*9 + y*15 + 17) & 0xff)
		}
	}
	for cy := range h / 2 {
		for cx := range w / 2 {
			off := cy*yc.CStride + cx
			yc.Cb[off] = uint8((cx*13 + cy*7 + 50) & 0xff)
			yc.Cr[off] = uint8((cx*5 ^ cy*11 + 170) & 0xff)
		}
	}
	full, err := render3d.PixelBufferFromImageRGBA8(yc)
	if err != nil {
		t.Fatal(err)
	}
	for _, maxDim := range []int{64, 32} {
		for _, srgb := range []bool{false, true} {
			want := downscaleRGBA8(full, maxDim, srgb)
			got, err := decodeRGBA8MaybeDownscale(yc, maxDim, srgb)
			if err != nil {
				t.Fatalf("maxDim=%d srgb=%v: %v", maxDim, srgb, err)
			}
			if got.Width != want.Width || got.Height != want.Height || !bytes.Equal(got.Pixels, want.Pixels) {
				t.Fatalf("maxDim=%d srgb=%v: fused YCbCr420 downscale diverged from reference", maxDim, srgb)
			}
		}
	}
}

func TestPass9_SkinnedBoundsNormalizedAndSingleInfluenceParity(t *testing.T) {
	positions := []math3d.Vec3{
		{X: -1.5, Y: 0.25, Z: 0.5},
		{X: 2.0, Y: -1.0, Z: 0.75},
		{X: 0.5, Y: 3.0, Z: -2.0},
		{X: -0.25, Y: 1.5, Z: 1.25},
		{X: 1.0, Y: 0.0, Z: 0.0},
	}
	normals := make([]math3d.Vec3, len(positions))
	for i := range normals {
		normals[i] = math3d.Vec3{Y: 1}
	}
	joints := []math3d.Mat4{
		math3d.Translate(math3d.Vec3{X: 1, Y: -2, Z: 0.5}),
		(math3d.Transform{Pos: math3d.Vec3{X: -1, Y: 1, Z: 2}, Rot: math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.9), Scale: math3d.Vec3One()}).ToMat4(),
		math3d.Translate(math3d.Vec3{Z: -3}),
	}
	ps := &PartSkin{
		Joints: [][4]uint16{
			{0, 0, 0, 0},
			{1, 2, 0, 0},
			{0, 1, 2, 0},
			{2, 0, 1, 99}, // out-of-range joint index falls back to identity
			{1, 0, 2, 0},
		},
		Weights: []math3d.Vec4{
			{X: 1},
			{X: 0.6, Y: 0.4},
			{X: 0.5, Y: 0.3, Z: 0.2},
			{X: 0.25, Y: 0.25, Z: 0.25, W: 0.25},
			{X: 0.1, Y: 0.2, Z: 0.3, W: 0.4},
		},
	}
	m := &render3d.Mesh{Positions: positions, Normals: normals}
	_, _, want := skinMesh(nil, nil, m, ps, joints)
	for _, normFlag := range []bool{false, true} {
		ps.normalized = normFlag
		got := skinnedBounds(m, ps, joints)
		if !got.Min.ApproxEqual(want.Min, 1e-5) || !got.Max.ApproxEqual(want.Max, 1e-5) {
			t.Fatalf("normalized=%v: skinnedBounds=%+v, skinMesh=%+v", normFlag, got, want)
		}
	}
}
