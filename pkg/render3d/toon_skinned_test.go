package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// skinnedToonMaterial is a banded toon material with specular, rim and an outline, so the parity test covers every term ToonSkinnedWGSL and ToonSkinnedOutlineWGSL share with the static shaders.
func skinnedToonMaterial(clipSpace bool) render3d.ToonMaterial {
	m := render3d.ToonMaterial{
		BaseColorFactor:   [4]float32{0.85, 0.55, 0.4, 1},
		ShadowColor:       [3]float32{0.25, 0.22, 0.4},
		Bands:             3,
		SpecularColor:     [3]float32{0.4, 0.4, 0.4},
		SpecularThreshold: 0.5,
		RimColor:          [3]float32{0.2, 0.3, 0.5},
		RimThreshold:      0.7,
		OutlineColor:      [4]float32{0.02, 0.9, 0.05, 1},
		OutlineWidth:      0.02,
		OutlineClipSpace:  clipSpace,
	}
	if clipSpace {
		m.OutlineWidth = 0.015
	}
	return m
}

// TestSkinnedToonMatchesCPUSkinnedToon draws CesiumMan posed at 0.6 s (non-identity joint rotations and translations, and a mesh node with a Z_UP rotation) through ToonRenderer.DrawSkinned, once with world-space joints and an identity transform and once with anim3d's mesh-local joints and the mesh node's world matrix, with world-space and clip-space outlines. Each image must match the CPU-skinned mesh drawn by ToonRenderer.Draw, so the bands, specular, rim and the inverted-hull outline all follow the pose; and the posed image must differ from the bind pose drawn with an identity palette.
func TestSkinnedToonMatchesCPUSkinnedToon(t *testing.T) {
	const w, h = 96, 96
	sm, worldJoints, localJoints, meshWorld := posedCesiumMan(t)
	cpuMesh, bounds := cpuSkinMesh(sm, worldJoints)
	r := newSkinRenderer(t, w, h, bounds)
	dev := r.dev

	palette := newPalette(t, dev)
	toon, err := render3d.NewToonRenderer(nil, dev, render3d.ToonRendererOptions{
		CameraLayout: r.camBuf.Layout(),
		DepthFormat:  gpu.FormatDepth24Plus,
		SkinLayout:   palette.Layout(),
	})
	if err != nil {
		t.Fatalf("NewToonRenderer(SkinLayout): %v", err)
	}
	t.Cleanup(func() { _ = toon.Close() })
	if toon.SkinnedToonPipeline() == nil || toon.SkinnedOutlinePipeline() == nil {
		t.Fatal("skinned pipelines were not built")
	}
	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	t.Cleanup(func() { _ = defaults.Close() })

	cpuGPU, err := render3d.UploadMesh(nil, dev, cpuMesh, render3d.MeshUpload{Label: "cpu-skinned"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = cpuGPU.Close() })
	skinned, err := render3d.UploadSkinnedMesh(nil, dev, sm, render3d.MeshUpload{Label: "skinned"})
	if err != nil {
		t.Fatalf("UploadSkinnedMesh: %v", err)
	}
	t.Cleanup(func() { _ = skinned.Close() })

	light := render3d.ToonLight{Key: render3d.DirectionalLight{
		Direction: math3d.Vec3{X: -0.4, Y: -0.5, Z: -1},
		Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
		Intensity: 1,
	}}
	draw := func(fn func(pass *gpu.RenderPass) error) *image.RGBA {
		toon.Begin()
		var drawErr error
		img := r.render(t, func(pass *gpu.RenderPass) { drawErr = fn(pass) })
		if drawErr != nil {
			t.Fatalf("draw: %v", drawErr)
		}
		return cloneRGBA(img)
	}

	for _, clip := range []bool{false, true} {
		name := "world outline"
		if clip {
			name = "clip outline"
		}
		t.Run(name, func(t *testing.T) {
			mat := skinnedToonMaterial(clip)
			gmat, err := toon.NewMaterial(nil, dev, defaults, mat, "skinned-toon")
			if err != nil {
				t.Fatalf("NewMaterial: %v", err)
			}
			t.Cleanup(func() { _ = gmat.Close() })

			want := draw(func(pass *gpu.RenderPass) error {
				return toon.Draw(dev, pass, r.camBuf.BindGroup(), light, render3d.ToonDraw{Mesh: cpuGPU, Material: gmat})
			})
			outline := toonRGBAFromLinear(mat.OutlineColor)
			if n := countNear(want, outline, 6); n < 40 {
				t.Fatalf("CPU-skinned reference shows %d outline pixels, want at least 40", n)
			}

			drawSkinned := func(transform math3d.Mat4, joints []math3d.Mat4) *image.RGBA {
				if err := palette.Update(dev, joints); err != nil {
					t.Fatalf("palette.Update: %v", err)
				}
				return draw(func(pass *gpu.RenderPass) error {
					return toon.DrawSkinned(dev, pass, r.camBuf.BindGroup(), light, render3d.ToonSkinnedDraw{
						Mesh: skinned, Palette: palette, Material: gmat, Transform: transform,
					})
				})
			}
			checkSkinnedParity(t, "world-space joints", drawSkinned(math3d.Mat4Identity(), worldJoints), want, w, h)
			checkSkinnedParity(t, "mesh-local joints with the mesh node as transform", drawSkinned(meshWorld, localJoints), want, w, h)

			bind := drawSkinned(math3d.Mat4Identity(), nil)
			if d := countDifferingPixels(bind, want, 3); d < w*h/20 {
				t.Fatalf("bind pose differs from the posed reference in only %d pixels; the palette did not deform the mesh", d)
			}

			// Draw and DrawSkinned share the frame's scene uniform slots and can be mixed in one pass: a static draw followed by a skinned draw (with an explicit OutlineMesh) and no Begin between them must look like each drawn on its own.
			if err := palette.Update(dev, worldJoints); err != nil {
				t.Fatalf("palette.Update: %v", err)
			}
			left, right := mixedToonTransforms(bounds)
			staticDraw := render3d.ToonDraw{Mesh: cpuGPU, Material: gmat, Transform: left}
			skinnedDraw := render3d.ToonSkinnedDraw{Mesh: skinned, OutlineMesh: skinned, Palette: palette, Material: gmat, Transform: right}
			staticAlone := draw(func(pass *gpu.RenderPass) error {
				return toon.Draw(dev, pass, r.camBuf.BindGroup(), light, staticDraw)
			})
			skinnedAlone := draw(func(pass *gpu.RenderPass) error {
				return toon.DrawSkinned(dev, pass, r.camBuf.BindGroup(), light, skinnedDraw)
			})
			mixed := draw(func(pass *gpu.RenderPass) error {
				if err := toon.Draw(dev, pass, r.camBuf.BindGroup(), light, staticDraw); err != nil {
					return err
				}
				return toon.DrawSkinned(dev, pass, r.camBuf.BindGroup(), light, skinnedDraw)
			})
			for name, img := range map[string]*image.RGBA{"static": staticAlone, "skinned": skinnedAlone} {
				if cov := countNonClearPixels(img, skinClear); cov < 150 {
					t.Fatalf("%s draw alone covered only %d pixels", name, cov)
				}
			}
			composite := image.NewRGBA(staticAlone.Bounds())
			for y := 0; y < h; y++ {
				for x := 0; x < w; x++ {
					s, k := staticAlone.RGBAAt(x, y), skinnedAlone.RGBAAt(x, y)
					if s != skinClear && k != skinClear {
						t.Fatalf("static and skinned draws overlap at (%d, %d); the mixed-frame check needs disjoint silhouettes", x, y)
					}
					if s != skinClear {
						composite.SetRGBA(x, y, s)
					} else {
						composite.SetRGBA(x, y, k)
					}
				}
			}
			if d := countDifferingPixels(mixed, composite, 3); d > w*h/200 {
				t.Errorf("Draw then DrawSkinned in one pass differs from each drawn on its own in %d pixels (limit %d)", d, w*h/200)
			}
		})
	}
}

// mixedToonTransforms returns two model matrices that halve the posed mesh about its bounds' centre and move one copy left and the other right, so the two silhouettes stay inside the framed view without overlapping.
func mixedToonTransforms(bounds math3d.AABB) (left, right math3d.Mat4) {
	center := bounds.Center()
	shift := bounds.Size().Len() * 0.2
	half := math3d.Scale(math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}).Mul(math3d.Translate(center.Scale(-1)))
	left = math3d.Translate(center.Add(math3d.Vec3{X: -shift})).Mul(half)
	right = math3d.Translate(center.Add(math3d.Vec3{X: shift})).Mul(half)
	return left, right
}

// countNear counts the pixels of img within tol of c on every channel.
func countNear(img *image.RGBA, c color.RGBA, tol int) int {
	n := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if toonNearColor(img.RGBAAt(x, y), c, tol) {
				n++
			}
		}
	}
	return n
}

// TestSkinnedToonPipelinesAndErrors builds the skinned toon and outline pipelines directly, and checks that DrawSkinned refuses a renderer built without a skin layout and that an invalid skin layout is refused.
func TestSkinnedToonPipelinesAndErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	palette := newPalette(t, dev)
	matLayout, err := render3d.ToonMaterialBindingLayout(nil, dev)
	if err != nil {
		t.Fatalf("ToonMaterialBindingLayout: %v", err)
	}
	t.Cleanup(func() { _ = matLayout.Close() })
	sceneLayout, err := render3d.ToonSceneBindingLayout(nil, dev)
	if err != nil {
		t.Fatalf("ToonSceneBindingLayout: %v", err)
	}
	t.Cleanup(func() { _ = sceneLayout.Close() })

	opts := render3d.ToonPipelineOptions{
		CameraLayout:   camBuf.Layout(),
		MaterialLayout: matLayout,
		SceneLayout:    sceneLayout,
		DepthFormat:    gpu.FormatDepth24Plus,
		SkinLayout:     palette.Layout(),
	}
	for name, build := range map[string]func() (*gpu.Pipeline, error){
		"toon":    func() (*gpu.Pipeline, error) { return render3d.NewToonPipeline(nil, dev, opts) },
		"outline": func() (*gpu.Pipeline, error) { return render3d.NewToonOutlinePipeline(nil, dev, opts) },
	} {
		p, err := build()
		if err != nil {
			t.Fatalf("%s skinned pipeline: %v", name, err)
		}
		_ = p.Close()
	}
	for _, src := range []string{render3d.ToonSkinnedWGSL, render3d.ToonSkinnedOutlineWGSL} {
		if !strings.Contains(src, "@group(3) @binding(0) var<uniform> skin: SkinPalette;") {
			t.Fatal("skinned toon shader does not bind the palette at ToonSkinGroup")
		}
	}
	if render3d.ToonSkinGroup != 3 {
		t.Fatalf("ToonSkinGroup = %d, want 3", render3d.ToonSkinGroup)
	}

	closed, err := render3d.NewGPUSkinPalette(nil, dev, render3d.SkinPaletteOptions{})
	if err != nil {
		t.Fatalf("NewGPUSkinPalette: %v", err)
	}
	badLayout := closed.Layout()
	_ = closed.Close()
	bad := opts
	bad.SkinLayout = badLayout
	var gerr gpu.Error
	if _, err := render3d.NewToonPipeline(nil, dev, bad); !errors.As(err, &gerr) || gerr.Code != gpu.ErrInvalidDescriptor {
		t.Fatalf("NewToonPipeline(closed skin layout) = %v, want ErrInvalidDescriptor", err)
	}

	plain, err := render3d.NewToonRenderer(nil, dev, render3d.ToonRendererOptions{CameraLayout: camBuf.Layout(), DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewToonRenderer: %v", err)
	}
	t.Cleanup(func() { _ = plain.Close() })
	if plain.SkinnedToonPipeline() != nil || plain.SkinnedOutlinePipeline() != nil {
		t.Fatal("renderer without SkinLayout built skinned pipelines")
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{})
	err = plain.DrawSkinned(dev, pass, camBuf.BindGroup(), render3d.DefaultToonLight(), render3d.ToonSkinnedDraw{})
	pass.End()
	dev.Submit(enc.Finish())
	if !errors.As(err, &gerr) || gerr.Code != gpu.ErrInvalidDescriptor {
		t.Fatalf("DrawSkinned without SkinLayout = %v, want ErrInvalidDescriptor", err)
	}
}
