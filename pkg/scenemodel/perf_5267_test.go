package scenemodel

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func makeTestLightmapTexture(name string) *LightmapTexture {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 128, A: 255})
		}
	}
	return &LightmapTexture{
		Name:     name,
		Image:    img,
		Encoding: render3d.LightmapLinear,
		Sampler:  render3d.SamplerLinearClamp(),
	}
}

func makeUnitQuadPart(meshID, matID uint32) Part {
	return Part{
		MeshID:     meshID,
		MaterialID: matID,
		Mesh: render3d.Mesh{
			Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
			Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
			UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
			UV2s:      []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
			Indices:   []uint32{0, 1, 2},
		},
		Material: Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 0.5},
	}
}

func TestPerf5267HasLightmapsCacheInvalidation(t *testing.T) {
	root := scene3d.NewScene().Root()
	n0 := scene3d.NewNode("base")
	root.AddChild(n0)
	base := &Built{
		Meshes:    1,
		Materials: 1,
		Drawables: []*Drawable{{
			Object: "base",
			Node:   n0,
			Parts:  []Part{makeUnitQuadPart(0, 0)},
		}},
	}
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), base, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	if r.hasLightmaps() {
		t.Fatal("expected hasLightmaps() == false for unlightmapped base scene")
	}

	// Add a dynamically loaded handle carrying a baked lightmap.
	n1 := scene3d.NewNode("chunk")
	root.AddChild(n1)
	lmPart := makeUnitQuadPart(0, 0)
	lmPart.Lightmap = &PartLightmap{
		Texture:     makeTestLightmapTexture("chunk_lm"),
		UVTransform: render3d.UVTransform{Scale: [2]float32{1, 1}},
		Encoding:    render3d.LightmapLinear,
		Intensity:   1,
	}
	chunk := &Built{
		Meshes:    1,
		Materials: 1,
		Drawables: []*Drawable{{
			Object: "chunk",
			Node:   n1,
			Parts:  []Part{lmPart},
		}},
	}
	h, err := r.Add(chunk)
	if err != nil {
		t.Fatalf("Add lightmapped chunk: %v", err)
	}
	if !r.hasLightmaps() {
		t.Fatal("expected hasLightmaps() == true after Add of lightmapped handle")
	}
	if r.lightmapHandleCount != 1 {
		t.Fatalf("lightmapHandleCount = %d, want 1", r.lightmapHandleCount)
	}

	// Remove the lightmapped handle: cache must return to false.
	r.Remove(h)
	if r.lightmapHandleCount != 0 {
		t.Fatalf("lightmapHandleCount = %d, want 0 after Remove", r.lightmapHandleCount)
	}
	if r.hasLightmaps() {
		t.Fatal("expected hasLightmaps() == false after Remove of lightmapped handle")
	}

	// Direct mutation of base.Drawables length must invalidate builtLightmapValid.
	base.Drawables = append(base.Drawables, &Drawable{
		Object: "late_lm",
		Node:   n1,
		Parts:  []Part{lmPart},
	})
	if !r.hasLightmaps() {
		t.Fatal("expected hasLightmaps() == true after appending lightmapped drawable to base.Drawables")
	}
}

func TestPerf5267CanGPUSkinAtRegisterLightmapParity(t *testing.T) {
	built, r := skinCullRenderer(t, []math3d.Vec3{{}, {X: 5}})
	d0, d1 := built.Drawables[0], built.Drawables[1]
	if !r.canGPUSkinAtRegister(built, d0, &d0.Parts[0], 0, 0) {
		t.Fatal("expected unlightmapped skinned part to be GPU-skin eligible")
	}

	// Attach a lightmap to d1 only: d0 (no lightmap) stays eligible, d1 is ineligible.
	d1.Parts[0].Lightmap = &PartLightmap{
		Texture:     makeTestLightmapTexture("d1_lm"),
		UVTransform: render3d.UVTransform{Scale: [2]float32{1, 1}},
		Encoding:    render3d.LightmapLinear,
		Intensity:   1,
	}
	if !r.canGPUSkinAtRegister(built, d0, &d0.Parts[0], 0, 0) {
		t.Fatal("d0 has no lightmap and must remain GPU-skin eligible")
	}
	if r.canGPUSkinAtRegister(built, d1, &d1.Parts[0], 0, 0) {
		t.Fatal("d1 has a lightmap and must not be GPU-skin eligible")
	}
}

func TestPerf5267SkinnedHandleCountAndPoseParity(t *testing.T) {
	built, r, cam := buildMixedStaticAndSkinnedScene(t, 24, 0, 2)
	if r.skinnedHandleCount != 0 {
		t.Fatalf("rigid-only scene skinnedHandleCount = %d, want 0", r.skinnedHandleCount)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene rigid-only: %v", err)
	}

	// Dynamically add a skinned character handle and verify it poses and cleans up on Remove.
	skinBuilt, _ := skinCullRenderer(t, []math3d.Vec3{{Z: -10}})
	h, err := r.Add(skinBuilt)
	if err != nil {
		t.Fatalf("Add skinned handle: %v", err)
	}
	if r.skinnedHandleCount != 1 {
		t.Fatalf("after Add skinnedHandleCount = %d, want 1", r.skinnedHandleCount)
	}
	bendCylinder(t, skinBuilt, "c0", 0.7)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene with added skinned handle: %v", err)
	}
	requireCurrentPose(t, r, "c0")

	r.Remove(h)
	if r.skinnedHandleCount != 0 {
		t.Fatalf("after Remove skinnedHandleCount = %d, want 0", r.skinnedHandleCount)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene after Remove: %v", err)
	}
	_ = built
}

func TestPerf5267SyncVertexUVSetsFastParity(t *testing.T) {
	root := scene3d.NewScene().Root()
	n := scene3d.NewNode("quad")
	root.AddChild(n)
	built := &Built{
		Meshes:    1,
		Materials: 1,
		Drawables: []*Drawable{{
			Object: "quad",
			Node:   n,
			Parts:  []Part{makeUnitQuadPart(0, 0)},
		}},
	}
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 1, 0.1, 100)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene initial: %v", err)
	}
	pr := &r.handles[r.sceneSlot].parts[0]
	if pr.uvSet != 0 {
		t.Fatalf("initial uvSet = %d, want 0", pr.uvSet)
	}

	// Mutate SlotUVs.BaseColor.UVSet to 1 at runtime and verify syncVertexUVSetsFast moves the mesh.
	built.Drawables[0].Parts[0].Material.SlotUVs.BaseColor.UVSet = 1
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene uvSet=1: %v", err)
	}
	if pr.uvSet != 1 {
		t.Fatalf("after BaseColor.UVSet=1, uvSet = %d, want 1", pr.uvSet)
	}

	// Mutate back to 0 and verify it transitions back.
	built.Drawables[0].Parts[0].Material.SlotUVs.BaseColor.UVSet = 0
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene uvSet=0: %v", err)
	}
	if pr.uvSet != 0 {
		t.Fatalf("after BaseColor.UVSet=0, uvSet = %d, want 0", pr.uvSet)
	}

	// Mutate global UVTexCoord to 1 and back.
	built.Drawables[0].Parts[0].Material.UVTexCoord = 1
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene UVTexCoord=1: %v", err)
	}
	if pr.uvSet != 1 {
		t.Fatalf("after UVTexCoord=1, uvSet = %d, want 1", pr.uvSet)
	}
	built.Drawables[0].Parts[0].Material.UVTexCoord = 0
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene UVTexCoord=0: %v", err)
	}
	if pr.uvSet != 0 {
		t.Fatalf("after UVTexCoord=0, uvSet = %d, want 0", pr.uvSet)
	}
}

func TestPerf5267WorldMatrixCacheAndOnBeforeRenderParity(t *testing.T) {
	root := scene3d.NewScene().Root()
	parent := scene3d.NewNode("parent")
	child := scene3d.NewNode("child")
	root.AddChild(parent)
	parent.AddChild(child)
	built := &Built{
		Meshes:    1,
		Materials: 1,
		Drawables: []*Drawable{{
			Object: "child",
			Node:   child,
			Parts:  []Part{makeUnitQuadPart(0, 0), makeUnitQuadPart(0, 0)},
		}},
	}
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 20}, math3d.DegToRad(60), 1, 0.1, 200)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene frame 1: %v", err)
	}

	// Direct field mutation on an ancestor without SetLocal must be detected on the next frame.
	parent.Local.Pos.X = 3.5
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene frame 2: %v", err)
	}
	if len(r.plan.Opaque) != 2 {
		t.Fatalf("expected 2 opaque draws, got %d", len(r.plan.Opaque))
	}
	for i, rd := range r.plan.Opaque {
		if rd.Transform[12] != 3.5 {
			t.Fatalf("draw %d Transform.X = %v, want 3.5", i, rd.Transform[12])
		}
	}

	// OnBeforeRender moving the node must update rd.Transform on the same frame.
	child.OnBeforeRender = func(*scene3d.Camera) {
		loc := child.Local
		loc.Pos.Y = 2.25
		child.SetLocal(loc)
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene frame 3 (OnBeforeRender): %v", err)
	}
	for i, rd := range r.plan.Opaque {
		if rd.Transform[12] != 3.5 || rd.Transform[13] != 2.25 {
			t.Fatalf("draw %d Transform = (%v, %v), want (3.5, 2.25)", i, rd.Transform[12], rd.Transform[13])
		}
	}
}

func TestPerf5267PointerPipelineAndBlendParity(t *testing.T) {
	alphaModes := []render3d.AlphaMode{render3d.AlphaOpaque, render3d.AlphaMask, render3d.AlphaBlend}
	depthWrites := []DepthWriteMode{DepthWriteAuto, DepthWriteOn, DepthWriteOff}
	for _, ds := range []bool{false, true} {
		for _, sc := range []bool{false, true} {
			for _, am := range alphaModes {
				for _, ah := range []bool{false, true} {
					for _, unlit := range []bool{false, true} {
						for _, cf := range []bool{false, true} {
							for _, dw := range depthWrites {
								for _, ndt := range []bool{false, true} {
									m := Material{
										DoubleSided:   ds,
										ShadowCatcher: sc,
										AlphaMode:     am,
										AlphaHash:     ah,
										Unlit:         unlit,
										CullFront:     cf,
										DepthWrite:    dw,
										NoDepthTest:   ndt,
									}
									if got, want := drawPipelinePtr(&m), DrawPipeline(m); got != want {
										t.Fatalf("drawPipelinePtr(%+v) = %d, want %d", m, got, want)
									}
									if got, want := drawBlendModePtr(&m), drawBlendMode(m); got != want {
										t.Fatalf("drawBlendModePtr(%+v) = %d, want %d", m, got, want)
									}
								}
							}
						}
					}
				}
			}
		}
	}
}
