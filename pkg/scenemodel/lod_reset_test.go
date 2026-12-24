package scenemodel_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestRendererResetLODHistoryMakesFrameIndependent renders frame N of a camera dolly over a model with LOD hysteresis on two renderers: one fresh, and one that first rendered the earlier frames. Without a reset the second keeps the finer level inside the deadband and draws different pixels; after ResetLODHistory both draw frame N identically (#3656).
func TestRendererResetLODHistoryMakesFrameIndependent(t *testing.T) {
	const (
		width     = 96
		height    = 72
		threshold = 0.30
		deadband  = 0.4
	)
	modelDoc, _, _ := twoLODModelDoc(t, "Statue")
	resolver := &mapModelResolver{
		models: map[string]*gltf.Document{"models/statue.glb": modelDoc},
		sidecars: map[string]*importsettings.File{
			"models/statue.glb": {
				Version: importsettings.CurrentVersion,
				Model: &importsettings.Model{
					LODHysteresis: deadband,
					LODs:          []importsettings.ModelLOD{{MinScreenRatio: threshold}, {MinScreenRatio: 0}},
				},
			},
		},
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			// The renderer gives the first part of its first drawable the DrawItem ID 0, which render3d.Queue keeps no LOD history for, so a box behind the camera takes that slot and the statue gets a non-zero ID.
			Objects: []sceneformat.ObjectDoc{
				{ID: "behind", Mesh: sceneformat.MeshBox, PosZ: 50},
				{ID: "statue", Model: "models/statue.glb"},
			},
		}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.LODHysteresis != deadband {
		t.Fatalf("Built.LODHysteresis = %v, want %v", built.LODHysteresis, deadband)
	}
	var bounds math3d.AABB
	for _, it := range built.AppendDrawItems(nil) {
		if len(it.LODs) == 2 {
			if it.ID == 0 {
				t.Fatal("test setup: the statue has DrawItem ID 0")
			}
			bounds = it.WorldBounds
		}
	}
	if bounds.Empty() {
		t.Fatal("test setup: no draw item with two LODs")
	}

	camAt := func(z float32) *scene3d.Camera {
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: z}, math3d.DegToRad(45), float32(width)/height, 0.1, 100)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		return cam
	}
	// The dolly starts close enough for LOD0 and ends at frame N inside the deadband: below the threshold, where a fresh renderer picks LOD1, but above threshold*(1-deadband), where hysteresis keeps an object that drew LOD0 at LOD0.
	dolly := []float32{3, 3.5, 4}
	lastZ := float32(0)
	for z := float32(4); z < 20; z += 0.25 {
		ratio := render3d.ProjectScreenRatio(bounds, camAt(z).ViewProj())
		if ratio < threshold && ratio > threshold*(1-deadband)*1.1 {
			lastZ = z
			break
		}
	}
	if lastZ == 0 {
		t.Fatal("test setup: no camera distance puts the model inside the LOD deadband")
	}
	if ratio := render3d.ProjectScreenRatio(bounds, camAt(dolly[0]).ViewProj()); !(ratio >= threshold) {
		t.Fatalf("test setup: first frame ratio = %v, want >= %v", ratio, threshold)
	}

	type renderer struct {
		sr *gpu.SoftwareRenderer
		r  *scenemodel.Renderer
	}
	newRenderer := func() renderer {
		sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "lod-reset"})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		return renderer{sr: sr, r: r}
	}
	// frame prepares and draws one frame and returns its LOD index and a copy of its pixels.
	frame := func(rr renderer, z float32) (int, []byte) {
		t.Helper()
		if _, err := rr.r.Prepare(camAt(z), levelLights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		plan := rr.r.Plan()
		if len(plan.Opaque) != 1 {
			t.Fatalf("plan.Opaque = %+v, want one draw", plan.Opaque)
		}
		enc := rr.sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		rr.r.Draw(pass)
		pass.End()
		rr.sr.Device().Submit(enc.Finish())
		rr.sr.WaitIdle()
		if err := rr.sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return plan.Opaque[0].LODIndex, bytes.Clone(rr.sr.Image().Pix)
	}

	freshLOD, freshPix := frame(newRenderer(), lastZ)
	if freshLOD != 1 {
		t.Fatalf("fresh renderer frame N LOD = %d, want 1", freshLOD)
	}

	seq := newRenderer()
	for _, z := range dolly {
		if lod, _ := frame(seq, z); lod != 0 {
			t.Fatalf("dolly frame at z=%v LOD = %d, want 0", z, lod)
		}
	}
	// Without a reset, hysteresis keeps LOD0, so frame N depends on the frames before it.
	if lod, pix := frame(seq, lastZ); lod != 0 || bytes.Equal(pix, freshPix) {
		t.Fatalf("frame N after the dolly without a reset: LOD = %d, same pixels as fresh = %v; want LOD 0 and different pixels", lod, bytes.Equal(pix, freshPix))
	}
	// ResetVisibility does not touch the LOD history.
	seq.r.ResetVisibility()
	if lod, _ := frame(seq, lastZ); lod != 0 {
		t.Fatalf("frame N after ResetVisibility: LOD = %d, want 0", lod)
	}

	seq.r.ResetLODHistory()
	lod, pix := frame(seq, lastZ)
	if lod != freshLOD {
		t.Fatalf("frame N after ResetLODHistory: LOD = %d, want %d", lod, freshLOD)
	}
	if !bytes.Equal(pix, freshPix) {
		t.Fatal("frame N after ResetLODHistory differs from frame N on a fresh renderer")
	}

	var nilRenderer *scenemodel.Renderer
	nilRenderer.ResetLODHistory()
}
