package scenemodel_test

import (
	"errors"
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func makeUnitQuadMesh() render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.5, Y: -0.5, Z: 0},
			{X: 0.5, Y: -0.5, Z: 0},
			{X: 0.5, Y: 0.5, Z: 0},
			{X: -0.5, Y: 0.5, Z: 0},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func makeHoleCutoutImage() *image.NRGBA {
	const sz = 16
	img := image.NewNRGBA(image.Rect(0, 0, sz, sz))
	for y := range sz {
		for x := range sz {
			// Transparent center hole [4..11] x [4..11], opaque border elsewhere.
			a := uint8(255)
			if x >= 4 && x < 12 && y >= 4 && y < 12 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: a})
		}
	}
	return img
}

func TestGPUPickerStandardInstancedCutoutDisplacedAndDepthModes(t *testing.T) {
	const viewW, viewH = 128, 128
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	for _, reversedZ := range []bool{false, true} {
		modeName := "forwardZ"
		if reversedZ {
			modeName = "reversedZ"
		}
		t.Run(modeName, func(t *testing.T) {
			beforeSummary := render3d.ResourceSummary()

			scScope := core.NewRoot(core.RootOptions{})
			picker, err := scenemodel.NewGPUPicker(scScope, dev, scenemodel.GPUPickOptions{
				Label:            "test-gpu-picker-" + modeName,
				MaxDrawsPerFrame: 4, // intentionally small to exercise uniform ring growth
			})
			if err != nil {
				t.Fatalf("NewGPUPicker: %v", err)
			}

			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 8}, math3d.DegToRad(50), 1, 0.1, 100)
			cam.Projection.ReversedZ = reversedZ

			quad := makeUnitQuadMesh()
			gpuQuad, err := render3d.UploadMesh(scScope, dev, quad, render3d.MeshUpload{Label: "quad-" + modeName})
			if err != nil {
				t.Fatalf("UploadMesh: %v", err)
			}

			// 1) Alpha-masked cutout at z = 1 (center hole is transparent) in front of solid backing at z = -1.
			cutoutTex := &scenemodel.Texture{Name: "hole", Image: makeHoleCutoutImage()}
			backEntry := scenemodel.GPUPickEntry{
				ObjectID:         "back_solid",
				DrawableIndex:    0,
				HasDrawableIndex: true,
				PartIndex:        0,
				GPUMesh:          gpuQuad,
				Model:            math3d.Translate(math3d.Vec3{Z: -1}).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 1})),
				HasModel:         true,
				DoubleSided:      true,
			}
			frontCutout := scenemodel.GPUPickEntry{
				ObjectID:         "front_cutout",
				DrawableIndex:    1,
				HasDrawableIndex: true,
				PartIndex:        2,
				GPUMesh:          gpuQuad,
				Model:            math3d.Translate(math3d.Vec3{Z: 1}).Mul(math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 1})),
				HasModel:         true,
				DoubleSided:      true,
				AlphaMask:        true,
				AlphaCutoff:      0.5,
				AlphaFactor:      1.0,
				AlphaTexture:     cutoutTex,
			}

			picker.BeginFrame()
			// Center pixel (64, 64) looks right through the transparent hole -> must hit back_solid!
			centerHit, ok, err := picker.PickID(cam, 64, 64, viewW, viewH, []scenemodel.GPUPickEntry{backEntry, frontCutout})
			if err != nil {
				t.Fatalf("PickID(center hole): %v", err)
			}
			if !ok || centerHit.ObjectID != "back_solid" || centerHit.DrawableIndex != 0 || centerHit.InstanceID != -1 {
				t.Fatalf("center hole hit = %+v ok=%v, want back_solid (drawable 0, instance -1)", centerHit, ok)
			}

			// Opaque border of front_cutout (offset in X inside border) -> must hit front_cutout!
			borderScreen, _, vis := cam.WorldToScreen(math3d.Vec3{X: 0.75, Y: 0, Z: 1}, viewW, viewH)
			if !vis {
				t.Fatal("border point not visible")
			}
			borderHit, ok, err := picker.PickID(cam, borderScreen.X, borderScreen.Y, viewW, viewH, []scenemodel.GPUPickEntry{backEntry, frontCutout})
			if err != nil {
				t.Fatalf("PickID(cutout border): %v", err)
			}
			if !ok || borderHit.ObjectID != "front_cutout" || borderHit.DrawableIndex != 1 || borderHit.PartIndex != 2 || borderHit.InstanceID != -1 {
				t.Fatalf("cutout border hit = %+v ok=%v, want front_cutout (drawable 1, part 2, instance -1)", borderHit, ok)
			}

			// 2) Instanced geometry (12 instances in a 4x3 grid) — unique collision-free InstanceIDs!
			const instCount = 12
			instTransforms := make([]math3d.Mat4, instCount)
			instCenters := make([]math3d.Vec3, instCount)
			for i := range instCount {
				col := float32(i%4) - 1.5
				row := float32(i/4) - 1.0
				pos := math3d.Vec3{X: col * 1.1, Y: row * 1.1, Z: 0}
				instCenters[i] = pos
				instTransforms[i] = math3d.Translate(pos).Mul(math3d.Scale(math3d.Vec3{X: 0.7, Y: 0.7, Z: 1}))
			}
			mm := render3d.MultiMesh{Mesh: gpuQuad, Transforms: instTransforms}
			instEntry := scenemodel.GPUPickEntryFromMultiMesh("crates", mm, math3d.Mat4Identity())
			instEntry.DoubleSided = true

			picker.BeginFrame()
			for i := range instCount {
				sp, _, visible := cam.WorldToScreen(instCenters[i], viewW, viewH)
				if !visible {
					t.Fatalf("instance %d not visible", i)
				}
				hit, ok, err := picker.PickID(cam, sp.X, sp.Y, viewW, viewH, []scenemodel.GPUPickEntry{instEntry})
				if err != nil {
					t.Fatalf("PickID(inst %d): %v", i, err)
				}
				if !ok || hit.ObjectID != "crates" || hit.InstanceID != i {
					t.Fatalf("instance %d hit = %+v ok=%v, want ObjectID=crates InstanceID=%d", i, hit, ok, i)
				}
			}

			// PickRect over the entire viewport must return all 12 unique instances!
			rectHits, err := picker.PickRect(cam, scenemodel.GPUPickRect{X: 0, Y: 0, Width: viewW, Height: viewH}, viewW, viewH, []scenemodel.GPUPickEntry{instEntry})
			if err != nil {
				t.Fatalf("PickRect: %v", err)
			}
			if len(rectHits) != instCount {
				t.Fatalf("PickRect returned %d hits, want %d unique instances", len(rectHits), instCount)
			}
			seenInst := make(map[int]bool, instCount)
			for _, h := range rectHits {
				seenInst[h.InstanceID] = true
			}
			for i := range instCount {
				if !seenInst[i] {
					t.Fatalf("PickRect missing InstanceID %d", i)
				}
			}

			// 3) Custom WGSL vertex displacement shifts quad by +2.0 along X in shader.
			dispEntry := scenemodel.GPUPickEntry{
				ObjectID:    "displaced_banner",
				GPUMesh:     gpuQuad,
				Model:       math3d.Mat4Identity(),
				HasModel:    true,
				DoubleSided: true,
				Displacement: &scenemodel.GPUPickVertexDisplacement{
					WGSL: `fn displace_vertex(pos: vec3<f32>, normal: vec3<f32>, uv: vec2<f32>, params: vec4<f32>) -> vec3<f32> {
						return pos + params.xyz;
					}`,
					Params: math3d.Vec4{X: 2.0, Y: 0, Z: 0, W: 0},
				},
			}
			picker.BeginFrame()
			// Rest origin (0,0,0) must miss because vertex shader moved it to X=+2!
			if hit, ok, err := picker.PickID(cam, 64, 64, viewW, viewH, []scenemodel.GPUPickEntry{dispEntry}); err != nil || ok {
				t.Fatalf("displaced rest center = (%+v, %v, %v), want miss", hit, ok, err)
			}
			dispScreen, _, _ := cam.WorldToScreen(math3d.Vec3{X: 2.0, Y: 0, Z: 0}, viewW, viewH)
			dispHit, ok, err := picker.PickID(cam, dispScreen.X, dispScreen.Y, viewW, viewH, []scenemodel.GPUPickEntry{dispEntry})
			if err != nil || !ok || dispHit.ObjectID != "displaced_banner" {
				t.Fatalf("displaced hit = (%+v, %v, %v), want displaced_banner", dispHit, ok, err)
			}

			// Explicit Close + scope dispose must leak ZERO tracked render3d resources!
			if err := picker.Close(); err != nil {
				t.Fatalf("picker.Close: %v", err)
			}
			scScope.Dispose()

			afterSummary := render3d.ResourceSummary()
			if afterSummary != beforeSummary {
				t.Fatalf("GPU resource leak after Close+Dispose: before=%+v after=%+v", beforeSummary, afterSummary)
			}
		})
	}
}

func TestGPUPickerMorphDrawableAndScopeCleanup(t *testing.T) {
	const viewW, viewH = 96, 96
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	before := render3d.ResourceSummary()
	scScope := core.NewRoot(core.RootOptions{})

	doc, err := sceneformat.Parse([]byte("version: 2\nlayers:\n  - name: l\n    objects:\n      - id: morph_box\n        mesh: box\n"))
	if err != nil {
		t.Fatal(err)
	}
	sc := scene3d.NewScene()
	built, err := scenemodel.BuildWith(doc, sc.Root(), nil, scenemodel.BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sc.UpdateTransforms()

	d := built.Drawables[0]
	deltas := make([]math3d.Vec3, len(d.Parts[0].Mesh.Positions))
	for i := range deltas {
		deltas[i] = math3d.Vec3{X: 2.0}
	}
	if err := d.SetMorphTargets(0, []scenemodel.MorphTarget{{Name: "shift_x", Positions: deltas}}); err != nil {
		t.Fatal(err)
	}

	picker, err := scenemodel.NewGPUPicker(scScope, dev, scenemodel.GPUPickOptions{Label: "morph-picker"})
	if err != nil {
		t.Fatalf("NewGPUPicker: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 8}, math3d.DegToRad(50), 1, 0.1, 100)

	// At rest (weight 0): center hits morph_box.
	picker.BeginFrame()
	hit, ok, err := picker.PickBuiltID(cam, viewW/2, viewH/2, viewW, viewH, built)
	if err != nil || !ok || hit.ObjectID != "morph_box" || hit.Drawable != d {
		t.Fatalf("rest morph pick = (%+v, %v, %v), want morph_box", hit, ok, err)
	}

	// Shift morph weight to 1.0 -> center misses, X=+2 hits!
	if err := d.SetMorphWeights([]float32{1.0}); err != nil {
		t.Fatal(err)
	}
	picker.BeginFrame()
	if hit, ok, err := picker.PickBuiltID(cam, viewW/2, viewH/2, viewW, viewH, built); err != nil || ok {
		t.Fatalf("morphed rest center = (%+v, %v, %v), want miss", hit, ok, err)
	}
	shiftedScreen, _, _ := cam.WorldToScreen(math3d.Vec3{X: 2.0}, viewW, viewH)
	hit2, ok, err := picker.PickBuiltID(cam, shiftedScreen.X, shiftedScreen.Y, viewW, viewH, built)
	if err != nil || !ok || hit2.ObjectID != "morph_box" || hit2.Drawable != d {
		t.Fatalf("morphed shifted pick = (%+v, %v, %v), want morph_box", hit2, ok, err)
	}

	// Verify automatic cleanup via scope Dispose WITHOUT calling picker.Close().
	scScope.Dispose()
	if picker.Valid() {
		t.Fatal("expected picker.Valid() == false after owning scope Dispose")
	}
	after := render3d.ResourceSummary()
	if after != before {
		t.Fatalf("GPU resource leak on scope Dispose: before=%+v after=%+v", before, after)
	}

	// Validation errors on disposed scope / nil device.
	if _, err := scenemodel.NewGPUPicker(scScope, dev, scenemodel.GPUPickOptions{}); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("disposed scope err = %v, want gpu.ErrInvalidDescriptor", err)
	}
	if _, err := scenemodel.NewGPUPicker(nil, nil, scenemodel.GPUPickOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil device err = %v, want gpu.ErrDeviceLost", err)
	}
}
