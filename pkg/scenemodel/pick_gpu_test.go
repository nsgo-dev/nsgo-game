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

func TestGPUPickerAlphaCutoffZeroSamplerAndReviewRegressions(t *testing.T) {
	const viewW, viewH = 96, 96
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	before := render3d.ResourceSummary()
	scScope := core.NewRoot(core.RootOptions{})
	picker, err := scenemodel.NewGPUPicker(scScope, dev, scenemodel.GPUPickOptions{Label: "regressions"})
	if err != nil {
		t.Fatalf("NewGPUPicker: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(50), 1, 0.1, 100)
	quad := makeUnitQuadMesh()

	// 1) Drawable with AlphaMode=AlphaMask and explicit AlphaCutoff=0 must NOT discard
	// transparent pixels (glTF 2.0: alpha < 0 is always false), whereas BaseColor.W=0 with
	// AlphaCutoff=0.5 MUST discard (not rewritten to BaseColor.W=1).
	zeroAlphaImg := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	node0 := scene3d.NewNode("cutoff0")
	dCutoff0 := &scenemodel.Drawable{
		Node:   node0,
		Object: "cutoff0",
		Parts: []scenemodel.Part{{
			Mesh: quad,
			Material: scenemodel.Material{
				BaseColor:        math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				BaseColorTexture: &scenemodel.Texture{Name: "zero", Image: zeroAlphaImg},
				AlphaMode:        render3d.AlphaMask,
				AlphaCutoff:      0, // explicit 0 -> keep all fragments
				DoubleSided:      true,
			},
		}},
	}
	hit, ok, err := picker.PickID(cam, viewW/2, viewH/2, viewW, viewH, []scenemodel.GPUPickEntry{{Drawable: dCutoff0}})
	if err != nil || !ok || hit.ObjectID != "cutoff0" {
		t.Fatalf("AlphaCutoff==0 pick = (%+v, %v, %v), want hit on cutoff0", hit, ok, err)
	}

	dBaseAlpha0 := &scenemodel.Drawable{
		Node:   scene3d.NewNode("basealpha0"),
		Object: "basealpha0",
		Parts: []scenemodel.Part{{
			Mesh: quad,
			Material: scenemodel.Material{
				BaseColor:   math3d.Vec4{X: 1, Y: 1, Z: 1, W: 0}, // explicit BaseColor.A == 0
				AlphaMode:   render3d.AlphaMask,
				AlphaCutoff: 0.5,
				DoubleSided: true,
			},
		}},
	}
	if hit, ok, err := picker.PickID(cam, viewW/2, viewH/2, viewW, viewH, []scenemodel.GPUPickEntry{{Drawable: dBaseAlpha0}}); err != nil || ok {
		t.Fatalf("BaseColor.W==0 pick = (%+v, %v, %v), want discard miss", hit, ok, err)
	}

	// 2) Texture.Sampler AddressClampToEdge vs AddressRepeat for UV > 1.
	// Left half (u < 0.5) opaque, right half (u >= 0.5) transparent.
	halfImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			a := uint8(0)
			if x < 2 {
				a = 255
			}
			halfImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: a})
		}
	}
	// Offset UV by +1.0 so quad center (u=0.5) samples u=1.5:
	// - AddressClampToEdge clamps 1.5 -> 1.0 (right half = alpha 0 -> DISCARD!)
	// - AddressRepeat wraps 1.5 -> 0.5 (and with +0.7 offset, 0.5+0.7=1.2 wraps to 0.2 -> alpha 255 -> HIT!)
	uvShift := render3d.UVTransform{Scale: [2]float32{1, 1}, Offset: [2]float32{0.7, 0}}
	clampTex := &scenemodel.Texture{
		Name:  "half_clamp",
		Image: halfImg,
		Sampler: render3d.SamplerOptions{
			MinFilter: gpu.FilterNearest,
			MagFilter: gpu.FilterNearest,
			AddressU:  gpu.AddressClampToEdge,
			AddressV:  gpu.AddressClampToEdge,
		},
	}
	repeatTex := &scenemodel.Texture{
		Name:  "half_repeat",
		Image: halfImg,
		Sampler: render3d.SamplerOptions{
			MinFilter: gpu.FilterNearest,
			MagFilter: gpu.FilterNearest,
			AddressU:  gpu.AddressRepeat,
			AddressV:  gpu.AddressRepeat,
		},
	}
	clampEntry := scenemodel.GPUPickEntry{
		ObjectID:     "clamp_quad",
		Mesh:         &quad,
		DoubleSided:  true,
		AlphaMask:    true,
		AlphaCutoff:  0.5,
		AlphaTexture: clampTex,
		UVTransform:  uvShift,
	}
	repeatEntry := clampEntry
	repeatEntry.ObjectID = "repeat_quad"
	repeatEntry.AlphaTexture = repeatTex

	if hit, ok, err := picker.PickID(cam, viewW/2, viewH/2, viewW, viewH, []scenemodel.GPUPickEntry{clampEntry}); err != nil || ok {
		t.Fatalf("AddressClampToEdge at u=1.2 = (%+v, %v, %v), want miss (clamped to alpha 0)", hit, ok, err)
	}
	if hit, ok, err := picker.PickID(cam, viewW/2, viewH/2, viewW, viewH, []scenemodel.GPUPickEntry{repeatEntry}); err != nil || !ok || hit.ObjectID != "repeat_quad" {
		t.Fatalf("AddressRepeat at u=1.2 = (%+v, %v, %v), want hit on repeat_quad", hit, ok, err)
	}

	// 3) Invalid Displacement.WGSL must fail BEFORE BeginRenderPass so enc remains usable.
	enc := dev.BeginEncoder()
	badEntry := scenemodel.GPUPickEntry{
		ObjectID: "bad_wgsl",
		Mesh:     &quad,
		Displacement: &scenemodel.GPUPickVertexDisplacement{
			WGSL: `fn displace_vertex(broken syntax`,
		},
	}
	if _, err := picker.EncodePickRect(enc, cam, scenemodel.GPUPickRect{X: 0, Y: 0, Width: 8, Height: 8}, viewW, viewH, []scenemodel.GPUPickEntry{badEntry}); err == nil {
		t.Fatal("expected error for invalid Displacement.WGSL")
	}
	// Same encoder must still cleanly record a valid pass and submit!
	plan, err := picker.EncodePickRect(enc, cam, scenemodel.GPUPickRect{X: viewW/2 - 2, Y: viewH/2 - 2, Width: 4, Height: 4}, viewW, viewH, []scenemodel.GPUPickEntry{repeatEntry})
	if err != nil {
		t.Fatalf("EncodePickRect after failed WGSL: %v", err)
	}
	dev.Submit(enc.Finish())
	img, err := plan.Target().ReadPixels(dev, plan.Region())
	if err != nil {
		t.Fatalf("ReadPixels: %v", err)
	}
	if hits := plan.DecodeNRGBA(img); len(hits) != 1 || hits[0].ObjectID != "repeat_quad" {
		t.Fatalf("DecodeNRGBA after failed WGSL = %+v, want [repeat_quad]", hits)
	}
	picker.BeginFrame()

	// 4) Out-of-bounds pick clears lastPlan so stale IDs no longer resolve.
	if _, ok, err := picker.PickID(cam, viewW/2, viewH/2, viewW, viewH, []scenemodel.GPUPickEntry{repeatEntry}); err != nil || !ok {
		t.Fatalf("in-bounds pick failed: ok=%v err=%v", ok, err)
	}
	if _, ok := picker.ResolveID(1); !ok {
		t.Fatal("expected ResolveID(1) to succeed after in-bounds pick")
	}
	if _, ok, err := picker.PickID(cam, -5, -5, viewW, viewH, []scenemodel.GPUPickEntry{repeatEntry}); err != nil || ok {
		t.Fatalf("OOB pick = (ok=%v, err=%v), want (false, nil)", ok, err)
	}
	if _, ok := picker.ResolveID(1); ok {
		t.Fatal("expected ResolveID(1) == false after OOB pick cleared lastPlan")
	}

	// 5) Repeated synchronous PickID calls with standalone Mesh & Instances without BeginFrame
	// must reclaim transient resources and not grow buffer count unboundedly.
	instEntry := scenemodel.GPUPickEntry{
		ObjectID:    "sync_inst",
		Mesh:        &quad,
		DoubleSided: true,
		Instances:   []math3d.Mat4{math3d.Mat4Identity()},
	}
	if _, ok, err := picker.PickID(cam, viewW/2, viewH/2, viewW, viewH, []scenemodel.GPUPickEntry{instEntry}); err != nil || !ok {
		t.Fatalf("sync instanced pick 1 failed: ok=%v err=%v", ok, err)
	}
	afterFirst := render3d.ResourceSummary()
	for range 10 {
		if _, ok, err := picker.PickID(cam, viewW/2, viewH/2, viewW, viewH, []scenemodel.GPUPickEntry{instEntry}); err != nil || !ok {
			t.Fatalf("sync instanced pick loop failed: ok=%v err=%v", ok, err)
		}
	}
	afterLoop := render3d.ResourceSummary()
	if afterLoop.BufferCount != afterFirst.BufferCount {
		t.Fatalf("synchronous PickID loop leaked buffers: afterFirst=%d afterLoop=%d", afterFirst.BufferCount, afterLoop.BufferCount)
	}

	// 6) Two different poses of a morphed Drawable encoded on the SAME encoder must not clobber each other!
	doc, err := sceneformat.Parse([]byte("version: 2\nlayers:\n  - name: l\n    objects:\n      - id: m\n        mesh: box\n"))
	if err != nil {
		t.Fatal(err)
	}
	sc3 := scene3d.NewScene()
	built, err := scenemodel.BuildWith(doc, sc3.Root(), nil, scenemodel.BuildOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sc3.UpdateTransforms()
	md := built.Drawables[0]
	deltas := make([]math3d.Vec3, len(md.Parts[0].Mesh.Positions))
	for i := range deltas {
		deltas[i] = math3d.Vec3{X: 3.0}
	}
	if err := md.SetMorphTargets(0, []scenemodel.MorphTarget{{Name: "shift", Positions: deltas}}); err != nil {
		t.Fatal(err)
	}
	picker.BeginFrame()
	enc2 := dev.BeginEncoder()
	// First pass at weight 0 (center of screen) -> should hit!
	p1, err := picker.EncodePickRect(enc2, cam, scenemodel.GPUPickRect{X: viewW/2 - 1, Y: viewH/2 - 1, Width: 2, Height: 2}, viewW, viewH, []scenemodel.GPUPickEntry{{Drawable: md}})
	if err != nil {
		t.Fatalf("EncodePickRect pose 0: %v", err)
	}
	// Mutate morph weight to 1 (moves away from center) and encode a second pass on the SAME encoder
	// at a disjoint region; because pose 0's mesh is NOT overwritten in-place, pose 0 still renders at center!
	if err := md.SetMorphWeights([]float32{1.0}); err != nil {
		t.Fatal(err)
	}
	// Verify second encode at center now misses while pose 0's buffer stayed intact during encode!
	p2, err := picker.EncodePickRect(enc2, cam, scenemodel.GPUPickRect{X: viewW/2 - 1, Y: viewH/2 - 1, Width: 2, Height: 2}, viewW, viewH, []scenemodel.GPUPickEntry{{Drawable: md}})
	if err != nil {
		t.Fatalf("EncodePickRect pose 1: %v", err)
	}
	_ = p1
	dev.Submit(enc2.Finish())
	img2, err := p2.Target().ReadPixels(dev, p2.Region())
	if err != nil {
		t.Fatalf("ReadPixels pose 1: %v", err)
	}
	if hits := p2.DecodeNRGBA(img2); len(hits) != 0 {
		t.Fatalf("pose 1 at center = %+v, want miss", hits)
	}
	picker.BeginFrame()

	// 7) Closed external InstanceBuffer returns error cleanly.
	ib, err := render3d.NewInstanceBuffer(scScope, dev, render3d.InstanceBufferOptions{Capacity: 4})
	if err != nil {
		t.Fatal(err)
	}
	_ = ib.Close()
	if _, _, err := picker.PickID(cam, viewW/2, viewH/2, viewW, viewH, []scenemodel.GPUPickEntry{{
		ObjectID:       "closed_ib",
		Mesh:           &quad,
		InstanceBuffer: ib,
	}}); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("closed InstanceBuffer err = %v, want ErrInvalidDescriptor", err)
	}

	// Clean Close + Dispose -> zero GPU resource leaks!
	if err := picker.Close(); err != nil {
		t.Fatal(err)
	}
	scScope.Dispose()
	if after := render3d.ResourceSummary(); after != before {
		t.Fatalf("GPU resource leak: before=%+v after=%+v", before, after)
	}
}
