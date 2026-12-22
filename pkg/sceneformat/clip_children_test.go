package sceneformat_test

import (
	"image"
	"image/color"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/softraster"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func absDiffU8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}

type clipTestResolver struct {
	atlases   map[string]*sprite.Atlas
	materials map[string]*resource.Material
}

func (r *clipTestResolver) Atlas(name string) (*sprite.Atlas, error) {
	return r.atlases[name], nil
}

func (r *clipTestResolver) Material(path string) (*resource.Material, error) {
	return r.materials[path], nil
}

func makeCircleAtlas(size int, radius float64, fill color.RGBA) *sprite.Atlas {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	cx, cy := float64(size)/2, float64(size)/2
	for y := range size {
		for x := range size {
			dx := float64(x) + 0.5 - cx
			dy := float64(y) + 0.5 - cy
			if dx*dx+dy*dy <= radius*radius {
				img.SetRGBA(x, y, fill)
			}
		}
	}
	return &sprite.Atlas{
		Image: core.ImageSource{
			Pixels: img,
			Size:   core.Size{Width: core.Points(size), Height: core.Points(size)},
		},
		Frames: map[string]sprite.Frame{
			"main": {W: float32(size), H: float32(size), Width: float32(size), Height: float32(size)},
		},
	}
}

func makeSolidAtlas(w, h int, fill color.RGBA) *sprite.Atlas {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, fill)
		}
	}
	return &sprite.Atlas{
		Image: core.ImageSource{
			Pixels: img,
			Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
		},
		Frames: map[string]sprite.Frame{
			"main": {W: float32(w), H: float32(h), Width: float32(w), Height: float32(h)},
		},
	}
}

func makeGradientAtlas(w, h int, base color.RGBA) *sprite.Atlas {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			f := float64(x) / float64(max(1, w-1))
			a := uint8(math.Round(f * 255))
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(math.Round(float64(base.R) * f)),
				G: uint8(math.Round(float64(base.G) * f)),
				B: uint8(math.Round(float64(base.B) * f)),
				A: a,
			})
		}
	}
	return &sprite.Atlas{
		Image: core.ImageSource{
			Pixels: img,
			Size:   core.Size{Width: core.Points(w), Height: core.Points(h)},
		},
		Frames: map[string]sprite.Frame{
			"main": {W: float32(w), H: float32(h), Width: float32(w), Height: float32(h)},
		},
	}
}

func TestClipChildrenOnlyAndAndDrawPixelExact(t *testing.T) {
	// Parent: 40x40 blue circle (radius 16 centered at 20,20).
	// Child: 40x40 green square covering only the right half (x=20..40, y=0..40).
	res := &clipTestResolver{
		atlases: map[string]*sprite.Atlas{
			"parent_circle": makeCircleAtlas(40, 16, color.RGBA{R: 0, G: 0, B: 255, A: 255}),
			"child_rect":    makeSolidAtlas(40, 40, color.RGBA{R: 0, G: 255, B: 0, A: 255}),
			"soft_grad":     makeGradientAtlas(40, 40, color.RGBA{R: 255, G: 0, B: 0, A: 255}),
		},
	}

	t.Run("clipChildren only hides parent and clips child to parent alpha", func(t *testing.T) {
		yamlSrc := `
version: 4
virtualWidth: 40
virtualHeight: 40
layers:
  - name: main
    space: screen
    objects:
      - id: parent
        clipChildren: only
        sprite: {atlas: parent_circle, frame: main}
        children:
          - id: child
            x: 20
            sprite: {atlas: child_rect, frame: main}
`
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		var d core.Drawing
		built.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})

		// Right half inside circle (26, 20): green child visible!
		if got := img.RGBAAt(26, 20); got != (color.RGBA{G: 255, A: 255}) {
			t.Errorf("inside circle + child (26,20) = %v, want green", got)
		}
		// Left half inside circle (14, 20): parent NOT drawn ("only") and child doesn't cover x<20 -> transparent!
		if got := img.RGBAAt(14, 20); got != (color.RGBA{}) {
			t.Errorf("inside circle without child (14,20) = %v, want transparent", got)
		}
		// Right half outside circle (38, 2): child clipped away by parent's transparent corner -> transparent!
		if got := img.RGBAAt(38, 2); got != (color.RGBA{}) {
			t.Errorf("outside circle inside child (38,2) = %v, want transparent", got)
		}
	})

	t.Run("clipChildren andDraw draws parent behind clipped child", func(t *testing.T) {
		yamlSrc := `
version: 4
virtualWidth: 40
virtualHeight: 40
layers:
  - name: main
    space: screen
    objects:
      - id: parent
        clipChildren: andDraw
        sprite: {atlas: parent_circle, frame: main}
        children:
          - id: child
            x: 20
            sprite: {atlas: child_rect, frame: main}
`
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		var d core.Drawing
		built.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})

		// Right half inside circle (26, 20): green child drawn over blue parent!
		if got := img.RGBAAt(26, 20); got != (color.RGBA{G: 255, A: 255}) {
			t.Errorf("inside circle + child (26,20) = %v, want green", got)
		}
		// Left half inside circle (14, 20): blue parent drawn behind!
		if got := img.RGBAAt(14, 20); got != (color.RGBA{B: 255, A: 255}) {
			t.Errorf("inside circle without child (14,20) = %v, want blue parent", got)
		}
		// Right half outside circle (38, 2): clipped away -> transparent!
		if got := img.RGBAAt(38, 2); got != (color.RGBA{}) {
			t.Errorf("outside circle inside child (38,2) = %v, want transparent", got)
		}
	})

	t.Run("soft alpha gradient parent feathers child without double-multiplying parent alpha", func(t *testing.T) {
		// Parent has alpha=0.5 AND a horizontal alpha gradient (x=39 is opaque in texture).
		// Child is opaque green (alpha=1.0 -> WorldAlpha = 0.5).
		// At x=39, child must have ~50% alpha (128), NOT 25% (64)!
		yamlSrc := `
version: 4
virtualWidth: 40
virtualHeight: 40
layers:
  - name: main
    space: screen
    objects:
      - id: parent
        alpha: 0.5
        clipChildren: only
        sprite: {atlas: soft_grad, frame: main}
        children:
          - id: child
            sprite: {atlas: child_rect, frame: main}
`
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		var d core.Drawing
		built.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})

		if got := img.RGBAAt(0, 20); got.A != 0 {
			t.Errorf("gradient alpha=0 edge = %v, want transparent", got)
		}
		right := img.RGBAAt(39, 20)
		if absDiffU8(right.G, 128) > 4 || absDiffU8(right.A, 128) > 4 {
			t.Errorf("right edge with parent alpha=0.5 = %v, want ~50%% green (no double alpha)", right)
		}
	})

	t.Run("nested clipChildren and hit testing", func(t *testing.T) {
		// Outer parent: 40x40 solid blue rect at (0,0), clipChildren: andDraw
		// Middle child: 40x40 circle (centered at 20,20, radius 16), clipChildren: only
		// Grandchild: 40x40 green rect at (20,0) (extends to x=60, clipped by middle circle and outer rect!)
		res.atlases["outer_rect"] = makeSolidAtlas(30, 40, color.RGBA{R: 0, G: 0, B: 255, A: 255})
		yamlSrc := `
version: 4
virtualWidth: 60
virtualHeight: 40
layers:
  - name: main
    space: screen
    objects:
      - id: outer
        clipChildren: andDraw
        sprite: {atlas: outer_rect, frame: main}
        children:
          - id: mid
            clipChildren: only
            sprite: {atlas: parent_circle, frame: main}
            children:
              - id: grand
                x: 20
                sprite: {atlas: child_rect, frame: main}
`
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		var d core.Drawing
		built.Draw(&d)
		img := softraster.RenderOps(60, 40, &d, softraster.Options{})

		// (25, 20) is inside outer [0..30], inside mid circle (dist=5<=16), inside grand [20..60] -> green!
		if got := img.RGBAAt(25, 20); got != (color.RGBA{G: 255, A: 255}) {
			t.Errorf("nested overlap (25,20) = %v, want green", got)
		}
		// (33, 20) is inside mid circle (dist=13<=16) and grand, but OUTSIDE outer [0..30] -> transparent!
		if got := img.RGBAAt(33, 20); got != (color.RGBA{}) {
			t.Errorf("clipped by outer (33,20) = %v, want transparent", got)
		}
		// (5, 20) is inside outer [0..30] (andDraw) but outside mid's green child -> blue outer!
		if got := img.RGBAAt(5, 20); got != (color.RGBA{B: 255, A: 255}) {
			t.Errorf("outer behind mid (5,20) = %v, want blue", got)
		}

		// Hit testing:
		// (25, 20): hits grand on top (mid is "only" so skipped, outer is below).
		if hit := built.HitTest(25, 20); hit == nil || hit.ID != "grand" {
			t.Errorf("HitTest(25,20) = %v, want grand", hit)
		}
		// (33, 20): outside outer clipChildren -> nothing hit!
		if hit := built.HitTest(33, 20); hit != nil {
			t.Errorf("HitTest(33,20) = %q, want nil (clipped by outer)", hit.ID)
		}
		// (5, 20): inside outer (andDraw), grand doesn't cover x=5, mid is "only" -> hits outer!
		if hit := built.HitTest(5, 20); hit == nil || hit.ID != "outer" {
			t.Errorf("HitTest(5,20) = %v, want outer", hit)
		}
	})

	t.Run("empty or hidden parent suppresses children cleanly", func(t *testing.T) {
		yamlSrc := `
version: 4
virtualWidth: 40
virtualHeight: 40
layers:
  - name: main
    space: screen
    objects:
      - id: empty_parent
        clipChildren: only
        children:
          - id: orphan_child
            sprite: {atlas: child_rect, frame: main}
`
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		var d core.Drawing
		built.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})
		if got := img.RGBAAt(20, 20); got != (color.RGBA{}) {
			t.Errorf("empty parent clipChildren pixel = %v, want transparent", got)
		}
	})
}

type clipSceneMap map[string]*sceneformat.SceneDoc

func (m clipSceneMap) Scene(path string) (*sceneformat.SceneDoc, error) {
	doc, ok := m[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return doc, nil
}

func TestClipChildrenYAMLValidationRoundTripOverrideAndMerge(t *testing.T) {
	// Strict validation rejects unknown enum values.
	badYAML := `
version: 4
layers:
  - name: main
    objects:
      - id: o
        clipChildren: bogusMode
`
	if _, err := sceneformat.Parse([]byte(badYAML)); err == nil || !strings.Contains(err.Error(), "clipChildren") {
		t.Fatalf("Parse invalid clipChildren err = %v, want clipChildren error", err)
	}

	// Valid YAML round-trip.
	goodYAML := `
version: 4
layers:
  - name: main
    objects:
      - id: p1
        clipChildren: only
      - id: p2
        clipChildren: andDraw
      - id: p3
        clipChildren: disabled
`
	doc, err := sceneformat.Parse([]byte(goodYAML))
	if err != nil {
		t.Fatalf("Parse valid clipChildren: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	reparsed, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	objs := reparsed.Layers[0].Objects
	if objs[0].ClipChildren != sceneformat.ClipChildrenOnly ||
		objs[1].ClipChildren != sceneformat.ClipChildrenAndDraw ||
		objs[2].ClipChildren != sceneformat.ClipChildrenDisabled {
		t.Fatalf("round-trip mismatch: got %q, %q, %q", objs[0].ClipChildren, objs[1].ClipChildren, objs[2].ClipChildren)
	}

	// Three-way Merge of ClipChildren.
	base := &sceneformat.SceneDoc{
		Version: 4,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "p"}}}},
	}
	ours := &sceneformat.SceneDoc{
		Version: 4,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "p", ClipChildren: sceneformat.ClipChildrenOnly}}}},
	}
	theirs := &sceneformat.SceneDoc{
		Version: 4,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "p", X: 10}}}},
	}
	merged, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if merged.Doc.Layers[0].Objects[0].ClipChildren != sceneformat.ClipChildrenOnly {
		t.Errorf("merged ClipChildren = %q, want %q", merged.Doc.Layers[0].Objects[0].ClipChildren, sceneformat.ClipChildrenOnly)
	}
	if merged.Doc.Layers[0].Objects[0].X != 10 {
		t.Errorf("merged X = %v, want 10", merged.Doc.Layers[0].Objects[0].X)
	}

	// Inheritance Override + Clone isolation for ClipChildren.
	overrideMode := sceneformat.ClipChildrenAndDraw
	baseScene := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "p", ClipChildren: sceneformat.ClipChildrenOnly}},
		}},
	}
	derived := &sceneformat.SceneDoc{
		Version:  4,
		Inherits: "base.scene.yaml",
		Overrides: map[string]sceneformat.ObjectOverride{
			"p": {ClipChildren: &overrideMode},
		},
	}
	cloned := derived.Clone()
	if cloned.Overrides["p"].ClipChildren == nil || *cloned.Overrides["p"].ClipChildren != sceneformat.ClipChildrenAndDraw {
		t.Fatalf("cloned override ClipChildren = %v, want andDraw", cloned.Overrides["p"].ClipChildren)
	}
	*cloned.Overrides["p"].ClipChildren = sceneformat.ClipChildrenDisabled
	if *derived.Overrides["p"].ClipChildren != sceneformat.ClipChildrenAndDraw {
		t.Fatal("Clone did not deep-copy ObjectOverride.ClipChildren")
	}
	resolved, err := sceneformat.Resolve(derived, clipSceneMap{"base.scene.yaml": baseScene})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Layers[0].Objects[0].ClipChildren != sceneformat.ClipChildrenAndDraw {
		t.Errorf("resolved ClipChildren = %q, want %q", resolved.Layers[0].Objects[0].ClipChildren, sceneformat.ClipChildrenAndDraw)
	}
}

func TestSceneformatLine2DPolygon2DAndMaterialBlendParity(t *testing.T) {
	res := &clipTestResolver{
		atlases: map[string]*sprite.Atlas{
			"bg": makeSolidAtlas(40, 40, color.RGBA{R: 255, G: 128, B: 64, A: 255}),
		},
		materials: map[string]*resource.Material{
			"mats/mul.material.yaml": {Blend: "multiply"},
			"mats/add.material.yaml": {Blend: "lighter"},
		},
	}

	yamlSrc := `
version: 4
virtualWidth: 40
virtualHeight: 40
layers:
  - name: main
    space: screen
    objects:
      - id: bg
        z: 0
        sprite: {atlas: bg, frame: main}
      - id: poly_mat
        z: 1
        material: mats/mul.material.yaml
        components:
          polygon2d:
            version: 1
            points: [[0, 0], [20, 0], [20, 40], [0, 40]]
            color: "#80ff00"
      - id: line_comp
        z: 2
        components:
          line2d:
            version: 1
            points: [[20, 20], [40, 20]]
            width: 10
            color: "#0000ff"
            blend: lighter
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Object("poly_mat").Polygon.Blend != core.CompositeMultiply {
		t.Errorf("poly_mat Blend = %v, want CompositeMultiply", built.Object("poly_mat").Polygon.Blend)
	}
	if built.Object("line_comp").Line.Blend != core.CompositeLighter {
		t.Errorf("line_comp Blend = %v, want CompositeLighter", built.Object("line_comp").Line.Blend)
	}

	var d core.Drawing
	built.Draw(&d)
	img := softraster.RenderOps(40, 40, &d, softraster.Options{})

	// Left half (10, 20): Multiply(#ff8040, #80ff00) = ~(#80, #80, #00)
	left := img.RGBAAt(10, 20)
	if absDiffU8(left.R, 128) > 2 || absDiffU8(left.G, 128) > 2 || left.B != 0 || left.A != 255 {
		t.Errorf("poly_mat multiply pixel (10,20) = %v, want ~{128 128 0 255}", left)
	}
	// Right middle (30, 20): Lighter(#ff8040, #0000ff) = (#ff, #80, #ff)
	right := img.RGBAAt(30, 20)
	if right != (color.RGBA{R: 255, G: 128, B: 255, A: 255}) {
		t.Errorf("line_comp lighter pixel (30,20) = %v, want {255 128 255 255}", right)
	}
}

func TestClipChildrenReviewRegressions(t *testing.T) {
	res := &clipTestResolver{
		atlases: map[string]*sprite.Atlas{
			"parent_rect": makeSolidAtlas(20, 20, color.RGBA{R: 255, G: 0, B: 0, A: 255}),
			"child_rect":  makeSolidAtlas(40, 40, color.RGBA{R: 0, G: 255, B: 0, A: 255}),
		},
	}

	t.Run("parent translucent modulate does not square child alpha", func(t *testing.T) {
		yamlSrc := `
version: 4
virtualWidth: 40
virtualHeight: 40
layers:
  - name: main
    space: screen
    objects:
      - id: parent
        modulate: "#ffffff80"
        clipChildren: only
        sprite: {atlas: parent_rect, frame: main}
        children:
          - id: child
            sprite: {atlas: child_rect, frame: main}
`
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		var d core.Drawing
		built.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})
		// Inside parent [0..20]: child inherits modulate alpha ~128/255, NOT squared (~64/255)!
		inside := img.RGBAAt(10, 10)
		if absDiffU8(inside.G, 128) > 4 || absDiffU8(inside.A, 128) > 4 {
			t.Errorf("parent modulate #ffffff80 child pixel (10,10) = %v, want ~{0 128 0 128}", inside)
		}
		if out := img.RGBAAt(30, 30); out != (color.RGBA{}) {
			t.Errorf("outside parent (30,30) = %v, want transparent", out)
		}
	})

	t.Run("runtime ClipChildrenDisabled toggles Draw and HitTest consistently", func(t *testing.T) {
		yamlSrc := `
version: 4
virtualWidth: 40
virtualHeight: 40
layers:
  - name: main
    space: screen
    objects:
      - id: parent
        clipChildren: only
        sprite: {atlas: parent_rect, frame: main}
        children:
          - id: child
            sprite: {atlas: child_rect, frame: main}
      - id: unclipped_parent
        sprite: {atlas: parent_rect, frame: main}
        children:
          - id: unclipped_child
            sprite: {atlas: child_rect, frame: main}
`
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		// Disable clipping on parent at runtime: child at (30,30) becomes visible and hittable.
		built.Object("parent").ClipChildren = sceneformat.ClipChildrenDisabled
		var d core.Drawing
		built.Draw(&d)
		img := softraster.RenderOps(40, 40, &d, softraster.Options{})
		if got := img.RGBAAt(30, 30); got != (color.RGBA{G: 255, A: 255}) {
			t.Errorf("after ClipChildrenDisabled (30,30) = %v, want green", got)
		}
		if hit := built.HitTest(30, 30); hit == nil {
			t.Error("HitTest(30,30) = nil after ClipChildrenDisabled, want hit")
		}

		// Mutating ClipChildren on an object NOT built with clipChildren keeps HitTest aligned with Draw.
		built.Object("unclipped_parent").ClipChildren = sceneformat.ClipChildrenOnly
		hits := built.HitTestAll(30, 30)
		foundUnclippedChild := false
		for _, h := range hits {
			if h.ID == "unclipped_child" {
				foundUnclippedChild = true
			}
		}
		if !foundUnclippedChild {
			t.Error("unclipped_child should remain hittable because unclipped_parent was not built with clipChildren")
		}
	})

	t.Run("BackBufferCopy on clipChildren object still captures", func(t *testing.T) {
		yamlSrc := `
version: 4
virtualWidth: 40
virtualHeight: 40
layers:
  - name: main
    space: screen
    objects:
      - id: bg
        z: 0
        sprite: {atlas: child_rect, frame: main}
      - id: clipper
        z: 1
        clipChildren: andDraw
        backBufferCopy: {mode: viewport}
        sprite: {atlas: parent_rect, frame: main}
        children:
          - id: sub
            sprite: {atlas: child_rect, frame: main}
`
		doc, err := sceneformat.Parse([]byte(yamlSrc))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		captured := false
		built.Object("clipper").OnBackBufferCapture = func(img core.ImageSource, _ core.Bounds) {
			if !img.Empty() {
				captured = true
			}
		}
		var d core.Drawing
		built.Draw(&d)
		if !captured {
			t.Error("expected BackBufferCopy on clipChildren object to capture")
		}
	})
}
