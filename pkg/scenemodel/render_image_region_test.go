package scenemodel_test

import (
	"fmt"
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// regionCheckDoc is the RegionCheck scene from issue #3280: a perspective camera over a floor with a crate and a ball, lit by a shadow-casting sun.
func regionCheckDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "RegionCheck",
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", Y: 1.5, PosZ: 5, RotX: -0.25, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(50), Current: true}},
				{ID: "sun", RotX: -0.9, RotY: 0.5, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3), Shadows: true}},
				{ID: "floor", ScaleX: sceneformat.Float32(8), ScaleZ: sceneformat.Float32(8), Mesh: sceneformat.MeshPlane},
				{ID: "crate", X: -1, Y: 0.5, RotY: 0.4, Mesh: sceneformat.MeshBox},
				{ID: "ball", X: 1.2, Y: 0.5, Mesh: sceneformat.MeshSphere},
			},
		}},
	}
}

// maxRegionDiff returns the largest per-channel difference between got and the rect sub-image of full, with the pixel where it occurs.
func maxRegionDiff(got, full *image.RGBA, rect image.Rectangle) (diff int, at image.Point) {
	for y := 0; y < rect.Dy(); y++ {
		for x := 0; x < rect.Dx(); x++ {
			g := got.RGBAAt(x, y)
			f := full.RGBAAt(rect.Min.X+x, rect.Min.Y+y)
			for _, d := range [...]int{int(g.R) - int(f.R), int(g.G) - int(f.G), int(g.B) - int(f.B), int(g.A) - int(f.A)} {
				if d < 0 {
					d = -d
				}
				if d > diff {
					diff, at = d, image.Pt(x, y)
				}
			}
		}
	}
	return diff, at
}

func TestRenderImageRegionMatchesFullFrame(t *testing.T) {
	const w, h = 320, 180
	regions := []image.Rectangle{
		image.Rect(0, 0, w/2, h/2),
		image.Rect(w/2, 0, w, h/2),
		image.Rect(0, h/2, w/2, h),
		image.Rect(w/2, h/2, w, h),
		image.Rect(37, 21, 250, 160),
	}
	for _, msaa := range []int{1, 4} {
		t.Run(fmt.Sprintf("msaa%d", msaa), func(t *testing.T) {
			doc := regionCheckDoc()
			full, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h, MSAA: msaa})
			if err != nil {
				t.Fatalf("full RenderImage: %v", err)
			}
			for _, rect := range regions {
				got, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h, MSAA: msaa, Region: rect})
				if err != nil {
					t.Fatalf("RenderImage region %v: %v", rect, err)
				}
				if b := got.Bounds(); b != image.Rect(0, 0, rect.Dx(), rect.Dy()) {
					t.Fatalf("region %v image bounds = %v, want %v", rect, b, image.Rect(0, 0, rect.Dx(), rect.Dy()))
				}
				// The quadrants tile the frame, so matching each of them also proves that stitching them reproduces the full render without seams.
				if diff, at := maxRegionDiff(got, full, rect); diff > 1 {
					t.Errorf("region %v differs from the full render by %d at region pixel %v, want at most 1 per channel", rect, diff, at)
				}
			}
		})
	}
}

func TestRenderImageRegionBounds(t *testing.T) {
	const w, h = 64, 36
	doc := regionCheckDoc()
	full, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	whole, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h, Region: image.Rect(0, 0, w, h)})
	if err != nil {
		t.Fatalf("RenderImage with the whole frame as region: %v", err)
	}
	if diff, at := maxRegionDiff(whole, full, image.Rect(0, 0, w, h)); diff != 0 {
		t.Fatalf("whole-frame region differs from the full render by %d at %v, want identical", diff, at)
	}
	for _, rect := range []image.Rectangle{
		image.Rect(-1, 0, 10, 10),
		image.Rect(0, 0, w+1, h),
		image.Rect(10, 10, 10, 20),
		{Min: image.Pt(20, 10), Max: image.Pt(10, 20)},
	} {
		if img, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h, Region: rect}); err == nil {
			t.Errorf("RenderImage region %v = %v image, want an error", rect, img.Bounds())
		}
	}
}

func TestRenderImageRegionHDRMatchesFullFrame(t *testing.T) {
	const w, h = 96, 54
	rect := image.Rect(13, 7, 70, 41)
	doc := regionCheckDoc()
	full, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true})
	if err != nil {
		t.Fatalf("full HDR RenderImage: %v", err)
	}
	got, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true, Region: rect})
	if err != nil {
		t.Fatalf("HDR RenderImage region %v: %v", rect, err)
	}
	if b := got.Bounds(); b != image.Rect(0, 0, rect.Dx(), rect.Dy()) {
		t.Fatalf("HDR region image bounds = %v, want %v", b, image.Rect(0, 0, rect.Dx(), rect.Dy()))
	}
	if diff, at := maxRegionDiff(got, full, rect); diff > 1 {
		t.Fatalf("HDR region %v differs from the full render by %d at region pixel %v, want at most 1 per channel", rect, diff, at)
	}
}
