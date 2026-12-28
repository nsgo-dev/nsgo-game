package scenemodel

import (
	"image"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestCloth3DRendererPrepareRewritesOnlyClothBufferAndUpdatesBoundsAndShadows(t *testing.T) {
	// Scene with a ground plane, a static ball, a directional shadow light, and a cloth sheet.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "ClothInternal",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", Y: 1.6, PosZ: 3.2, RotX: -0.35, Camera: &sceneformat.Camera3DDoc{FOV: sceneformat.Float32(45), Current: true}},
				{ID: "sun", Y: 4, RotX: -1.1, RotY: 0.3, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Shadows: true}},
				{
					ID: "ground", ScaleX: sceneformat.Float32(6), ScaleZ: sceneformat.Float32(6), Mesh: sceneformat.MeshPlane,
					Components: map[string]any{"collider3d": map[string]any{"shape": "box", "width": 6.0, "height": 0.02, "depth": 6.0}},
				},
				{
					ID: "ball", Y: 0.5, Mesh: sceneformat.MeshSphere,
					Components: map[string]any{"collider3d": map[string]any{"shape": "sphere", "radius": 0.5}},
				},
				{
					ID: "sheet", Y: 1.3,
					Components: map[string]any{
						sceneformat.Cloth3DComponentName: map[string]any{
							"width":          1.6,
							"height":         1.6,
							"cols":           12,
							"rows":           12,
							"mass":           0.6,
							"bendCompliance": 0.02,
						},
					},
				},
			},
		}},
	}

	built, err := Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(128.0 / 96.0)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}

	sr := gpu.NewSoftwareRendererFromConfig(128, 96, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{Label: "cloth-internal"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(128, 96)

	findPart := func(obj string) *partRecord {
		he := &r.handles[0]
		for i := range he.parts {
			if he.parts[i].drawable.Object == obj {
				return &he.parts[i]
			}
		}
		return nil
	}

	clothPR := findPart("sheet")
	ballPR := findPart("ball")
	groundPR := findPart("ground")
	if clothPR == nil || ballPR == nil || groundPR == nil {
		t.Fatalf("missing partRecords: sheet=%v ball=%v ground=%v", clothPR, ballPR, groundPR)
	}
	if r.meshes[clothPR.meshSlot].refs != 1 {
		t.Fatalf("cloth mesh refs = %d, want 1 (unshared)", r.meshes[clothPR.meshSlot].refs)
	}
	if clothPR.meshSlot == ballPR.meshSlot || clothPR.meshSlot == groundPR.meshSlot {
		t.Fatal("cloth mesh slot collided with another drawable")
	}

	clothGPU := r.meshes[clothPR.meshSlot].gpu
	clothVB := clothGPU.VertexBuffer()
	clothIB := clothGPU.IndexBuffer()
	ballGPU := r.meshes[ballPR.meshSlot].gpu
	groundGPU := r.meshes[groundPR.meshSlot].gpu
	meshCountBefore := len(r.meshes)

	// Prepare at t = 0: cloth has not changed since initial upload, so clothUploads must stay 0.
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene t=0: %v", err)
	}
	if r.clothUploads != 0 {
		t.Fatalf("clothUploads at t=0 = %d, want 0", r.clothUploads)
	}
	boundsT0 := clothGPU.Bounds()

	// Simulate to t = 2s and Prepare again: ONLY the cloth's vertex buffer is rewritten in place.
	built.SimulateTo(2 * time.Second)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene t=2s: %v", err)
	}
	if r.clothUploads != 1 {
		t.Fatalf("clothUploads after SimulateTo(2s) = %d, want 1", r.clothUploads)
	}
	if len(r.meshes) != meshCountBefore {
		t.Fatalf("mesh slot count grew from %d to %d", meshCountBefore, len(r.meshes))
	}
	if r.meshes[clothPR.meshSlot].gpu != clothGPU {
		t.Fatal("cloth GPUMesh pointer changed; expected in-place vertex buffer rewrite")
	}
	if clothGPU.VertexBuffer() != clothVB || clothGPU.IndexBuffer() != clothIB {
		t.Fatal("cloth GPU buffer handles changed; expected in-place WriteBuffer")
	}
	if r.meshes[ballPR.meshSlot].gpu != ballGPU || r.meshes[groundPR.meshSlot].gpu != groundGPU {
		t.Fatal("non-cloth drawables had their GPU meshes replaced")
	}
	boundsT2 := clothGPU.Bounds()
	if boundsT2 == boundsT0 || !(boundsT2.Min.Y < boundsT0.Min.Y-0.2) {
		t.Fatalf("cloth GPUMesh.Bounds did not update: t0=%+v t2=%+v", boundsT0, boundsT2)
	}

	// Second Prepare with no simulation change must NOT re-upload.
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene repeat: %v", err)
	}
	if r.clothUploads != 1 {
		t.Fatalf("clothUploads after unchanged Prepare = %d, want 1", r.clothUploads)
	}

	// Verify updated bounds affect frustum culling: a cloth starting above the camera frustum is
	// culled at t = 0, then falls into the frustum and becomes visible at t = 1s.
	t.Run("updated_bounds_frustum_culling", func(t *testing.T) {
		cullDoc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{ID: "cam", Y: 0, PosZ: 4, Camera: &sceneformat.Camera3DDoc{FOV: sceneformat.Float32(30), Current: true}},
					{
						ID: "falling", Y: 3.0,
						Components: map[string]any{
							sceneformat.Cloth3DComponentName: map[string]any{
								"width": 1.0, "height": 1.0, "cols": 4, "rows": 4,
							},
						},
					},
				},
			}},
		}
		cb, err := Build(cullDoc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build cullDoc: %v", err)
		}
		cCam, _ := cb.ActiveCamera(1.0)
		csr := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
		t.Cleanup(csr.Close)
		cr, err := NewRenderer(nil, csr.Device(), cb, RendererOptions{Label: "cloth-cull"})
		if err != nil {
			t.Fatalf("NewRenderer cull: %v", err)
		}
		t.Cleanup(func() { _ = cr.Close() })
		cr.SetViewport(64, 64)

		if _, err := cr.PrepareScene(cCam); err != nil {
			t.Fatalf("PrepareScene t=0: %v", err)
		}
		if len(cr.plan.Opaque) != 0 {
			t.Fatalf("at t=0 cloth at y=3.0 should be frustum-culled, got %d opaque draws", len(cr.plan.Opaque))
		}

		// After ~0.78s of free fall (y = 3 - 0.5*9.81*0.78^2 ≈ 0.0), the cloth falls right into the frustum!
		cb.SimulateTo(780 * time.Millisecond)
		if _, err := cr.PrepareScene(cCam); err != nil {
			t.Fatalf("PrepareScene t=780ms: %v", err)
		}
		if len(cr.plan.Opaque) != 1 {
			t.Fatalf("at t=780ms fallen cloth should be inside frustum, got %d opaque draws", len(cr.plan.Opaque))
		}
	})

	// Verify updated bounds and vertex positions update the cast shadow on the ground plane.
	t.Run("updated_bounds_cast_shadow_moves", func(t *testing.T) {
		shadowDoc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					// Top-down camera looking straight at the ground floor around x in [-3, +3].
					{ID: "cam", Y: 8, RotX: -1.57, Camera: &sceneformat.Camera3DDoc{FOV: sceneformat.Float32(55), Current: true}},
					{ID: "sun", Y: 10, RotX: -1.57, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3), Shadows: true}},
					{ID: "floor", ScaleX: sceneformat.Float32(12), ScaleZ: sceneformat.Float32(12), Mesh: sceneformat.MeshPlane},
					{
						// Cloth pinned only on the top edge, blown strongly in +Z by wind while suspended above the floor.
						ID: "flag", X: -0.5, Y: 2.0, RotX: 1.57,
						Components: map[string]any{
							sceneformat.Cloth3DComponentName: map[string]any{
								"width":          1.5,
								"height":         1.5,
								"cols":           8,
								"rows":           8,
								"pins":           []string{"top"},
								"bendCompliance": 50.0,
								"wind":           []any{0.0, 9.81, 25.0},
							},
						},
					},
				},
			}},
		}
		sb, err := Build(shadowDoc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build shadowDoc: %v", err)
		}
		sCam, _ := sb.ActiveCamera(1.0)
		ssr := gpu.NewSoftwareRendererFromConfig(96, 96, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
		t.Cleanup(ssr.Close)
		srdr, err := NewRenderer(nil, ssr.Device(), sb, RendererOptions{Label: "cloth-shadow"})
		if err != nil {
			t.Fatalf("NewRenderer shadow: %v", err)
		}
		t.Cleanup(func() { _ = srdr.Close() })
		srdr.SetViewport(96, 96)

		render := func() *image.RGBA {
			if _, err := srdr.PrepareScene(sCam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			enc := ssr.Device().BeginEncoder()
			srdr.RecordShadows(enc)
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: srdr.ClearColor(core.RGB(0x10141c))}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			srdr.DrawSky(pass)
			srdr.Draw(pass)
			pass.End()
			ssr.Device().Submit(enc.Finish())
			ssr.WaitIdle()
			src := ssr.Image()
			out := image.NewRGBA(src.Bounds())
			copy(out.Pix, src.Pix)
			return out
		}

		// Render at t = 0 (cloth is vertical thin line in XZ; minimal shadow footprint)
		// vs t = 600ms (blown horizontally by +X/+Z wind, casting a wide shadow across the floor).
		img0 := render()
		clothBounds0 := sb.Cloths["flag"].Drawable.Parts[0].Mesh.Bounds().Transform(sb.Cloths["flag"].Node.WorldMatrix())
		sb.SimulateTo(600 * time.Millisecond)
		img1 := render()
		clothBounds1 := sb.Cloths["flag"].Drawable.Parts[0].Mesh.Bounds().Transform(sb.Cloths["flag"].Node.WorldMatrix())

		if !srdr.dirShadowActive {
			t.Fatal("directional shadow map was not active")
		}
		if clothBounds1 == clothBounds0 || !(clothBounds1.Max.Z > clothBounds0.Max.Z+0.5) {
			t.Fatalf("cloth worldBounds did not reflect wind deformation: b0=%+v b1=%+v", clothBounds0, clothBounds1)
		}
		// Count dark shadowed pixels on the floor region (excluding cloth silhouette).
		diffPixels := 0
		for i := 0; i < len(img0.Pix); i += 4 {
			dr := int(img0.Pix[i]) - int(img1.Pix[i])
			if dr < 0 {
				dr = -dr
			}
			if dr > 10 {
				diffPixels++
			}
		}
		if diffPixels < 50 {
			t.Fatalf("shadow/cloth render barely changed after wind deformation (%d differing pixels)", diffPixels)
		}
	})
}

func TestCloth3DEdgeGuards(t *testing.T) {
	// clothStepDuration must never return non-positive or wrap on extreme/non-finite rates.
	if got := clothStepDuration(1e-30); got != time.Duration(math.MaxInt64) {
		t.Fatalf("clothStepDuration(1e-30) = %v, want MaxInt64", got)
	}
	if got := clothStepDuration(math.NaN()); got != clothStepDuration(sceneformat.DefaultCloth3DRate) {
		t.Fatalf("clothStepDuration(NaN) = %v, want default", got)
	}
	if got := clothStepDuration(math.Inf(1)); got != clothStepDuration(sceneformat.DefaultCloth3DRate) {
		t.Fatalf("clothStepDuration(+Inf) = %v, want default", got)
	}

	// recomputeSmoothNormals must fall back to +Y for degenerate and non-finite triangles.
	pos := []math3d.Vec3{{X: float32(math.NaN()), Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 0, Z: 1}}
	nrm := make([]math3d.Vec3, 3)
	recomputeSmoothNormals(pos, []uint32{0, 1, 2}, nrm)
	for i, n := range nrm {
		if n != (math3d.Vec3{Y: 1}) {
			t.Fatalf("normal[%d] = %+v, want (0, 1, 0) fallback", i, n)
		}
	}

	// SimulateTo must safely ignore non-finite Rate and clamp negative t to step 0.
	c := &Cloth{Rate: math.NaN()}
	c.SimulateTo(time.Second)
	if c.Steps() != 0 || c.Revision() != 0 {
		t.Fatalf("SimulateTo with NaN rate mutated state: steps=%d rev=%d", c.Steps(), c.Revision())
	}
}
