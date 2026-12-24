package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// jitterSubjectDoc builds an unlit bright rotated box over a black background so lit pixels form a clean high-contrast silhouette whose centroid tracks sub-pixel shifts accurately.
func jitterSubjectDoc(ortho bool) *sceneformat.SceneDoc {
	cam := &sceneformat.Camera3DDoc{
		Projection: sceneformat.ProjectionPerspective,
		FOV:        sceneformat.Float32(50),
		Current:    true,
	}
	if ortho {
		cam.Projection = sceneformat.ProjectionOrthographic
		cam.FOV = nil
		cam.OrthoHeight = sceneformat.Float32(4)
	}
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "JitterSubject",
		Environment: &sceneformat.EnvironmentDoc{
			Sky: &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#000000"},
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 5, Camera: cam},
				{
					ID:     "diamond",
					RotZ:   0.37,
					ScaleX: sceneformat.Float32(1.4),
					ScaleY: sceneformat.Float32(1.1),
					ScaleZ: sceneformat.Float32(0.4),
					Mesh:   sceneformat.MeshBox,
				},
			},
		}},
	}
}

// litCentroid returns the brightness-weighted centroid (cx, cy) of non-black pixels and the total weight.
func litCentroid(img *image.RGBA) (cx, cy, weight float64) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			w := float64(c.R) + float64(c.G) + float64(c.B)
			if w == 0 {
				continue
			}
			cx += (float64(x) + 0.5) * w
			cy += (float64(y) + 0.5) * w
			weight += w
		}
	}
	if weight > 0 {
		cx /= weight
		cy /= weight
	}
	return cx, cy, weight
}

func TestRenderImageSubPixelJitterShiftsDeterministically(t *testing.T) {
	const w, h = 96, 72
	for _, tc := range []struct {
		name  string
		ortho bool
	}{
		{"perspective", false},
		{"orthographic", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := jitterSubjectDoc(tc.ortho)
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			baseCam, ok := built.ActiveCamera(float32(w) / float32(h))
			if !ok {
				t.Fatal("ActiveCamera returned none")
			}

			ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{
				Width:   w,
				Height:  h,
				Shading: scenemodel.ShadingUnlit,
				MSAA:    1,
			})
			if err != nil {
				t.Fatalf("NewImageRenderer: %v", err)
			}
			defer ir.Close()

			baseImg, err := ir.Render(baseCam)
			if err != nil {
				t.Fatalf("Render base: %v", err)
			}
			baseCX, baseCY, baseW := litCentroid(baseImg)
			if baseW == 0 {
				t.Fatal("base render drew no subject pixels")
			}

			// Zero jitter via SetSubPixelJitter must be byte-for-byte identical to base.
			zeroCam := *baseCam
			zeroCam.SetSubPixelJitter(0, 0, float32(w), float32(h))
			zeroImg, err := ir.Render(&zeroCam)
			if err != nil {
				t.Fatalf("Render zero jitter: %v", err)
			}
			if !bytes.Equal(zeroImg.Pix, baseImg.Pix) {
				t.Fatal("zero jitter render differs from unjittered render")
			}

			// Exact +-1 px shifts must shift every interior pixel by exactly 1 pixel with zero other change.
			for _, off := range [][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				cam := *baseCam
				cam.SetSubPixelJitter(float32(off[0]), float32(off[1]), float32(w), float32(h))
				got, err := ir.Render(&cam)
				if err != nil {
					t.Fatalf("Render offset %v: %v", off, err)
				}
				for y := 2; y < h-2; y++ {
					for x := 2; x < w-2; x++ {
						if g, want := got.RGBAAt(x, y), baseImg.RGBAAt(x-off[0], y-off[1]); g != want {
							t.Fatalf("offset %v pixel (%d,%d) = %v, want base(%d,%d) = %v", off, x, y, g, x-off[0], y-off[1], want)
						}
					}
				}
			}

			// Sub-pixel +-0.5 px offsets shift the rendered silhouette centroid by that exact amount, deterministically, without changing total area/brightness.
			subOffsets := [][2]float32{
				{0.5, 0},
				{-0.5, 0},
				{0, 0.5},
				{0, -0.5},
				{0.5, 0.5},
				{-0.5, -0.5},
			}
			for _, off := range subOffsets {
				cam := *baseCam
				cam.SetSubPixelJitter(off[0], off[1], float32(w), float32(h))
				imgA, err := ir.Render(&cam)
				if err != nil {
					t.Fatalf("Render offset %v: %v", off, err)
				}
				imgB, err := ir.Render(&cam)
				if err != nil {
					t.Fatalf("Render offset %v repeat: %v", off, err)
				}
				if !bytes.Equal(imgA.Pix, imgB.Pix) {
					t.Fatalf("offset %v render is not deterministic", off)
				}
				if bytes.Equal(imgA.Pix, baseImg.Pix) {
					t.Fatalf("offset %v produced image identical to unjittered base", off)
				}
				cx, cy, weight := litCentroid(imgA)
				dx, dy := cx-baseCX, cy-baseCY
				if !(math.Abs(dx-float64(off[0])) <= 0.1) || !(math.Abs(dy-float64(off[1])) <= 0.1) {
					t.Errorf("offset (%g, %g): centroid shift = (%.3f, %.3f), want within 0.1 px of (%g, %g)", off[0], off[1], dx, dy, off[0], off[1])
				}
				// Total covered pixel count should stay nearly invariant under a sub-pixel shift.
				if rel := math.Abs(weight-baseW) / baseW; !(rel <= 0.02) {
					t.Errorf("offset (%g, %g): total brightness changed by %.2f%%, want <= 2%%", off[0], off[1], rel*100)
				}
			}
		})
	}
}

func TestRenderImageJitterComposesWithRegion(t *testing.T) {
	const w, h = 160, 90
	rect := image.Rect(20, 11, 125, 79)
	doc := regionCheckDoc()
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	cam.SetSubPixelJitter(0.5, -0.5, float32(w), float32(h))

	fullIR, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("full NewImageRenderer: %v", err)
	}
	defer fullIR.Close()
	unjitteredCam := *cam
	unjitteredCam.Projection.Jitter = math3d.Vec2{}
	unjitteredImg, err := fullIR.Render(&unjitteredCam)
	if err != nil {
		t.Fatalf("unjittered Render: %v", err)
	}
	fullImg, err := fullIR.Render(cam)
	if err != nil {
		t.Fatalf("full Render: %v", err)
	}
	fullImgRepeat, err := fullIR.Render(cam)
	if err != nil {
		t.Fatalf("full Render repeat: %v", err)
	}
	if !bytes.Equal(fullImg.Pix, fullImgRepeat.Pix) {
		t.Fatal("lit shadowed jittered render is not deterministic")
	}
	if bytes.Equal(fullImg.Pix, unjitteredImg.Pix) {
		t.Fatal("lit shadowed jittered render is identical to unjittered render")
	}

	regIR, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h, Region: rect})
	if err != nil {
		t.Fatalf("region NewImageRenderer: %v", err)
	}
	defer regIR.Close()
	regImg, err := regIR.Render(cam)
	if err != nil {
		t.Fatalf("region Render: %v", err)
	}

	if diff, at := maxRegionDiff(regImg, fullImg, rect); diff > 1 {
		t.Fatalf("jittered region %v differs from jittered full frame by %d at %v, want at most 1 per channel", rect, diff, at)
	}
}

func TestRenderImageJitterAccumulationAntialiasing(t *testing.T) {
	const w, h = 96, 72
	doc := jitterSubjectDoc(false)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	baseCam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{
		Width:   w,
		Height:  h,
		Shading: scenemodel.ShadingUnlit,
		MSAA:    1,
	})
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer ir.Close()

	// Accumulate a 2x2 sub-pixel grid inside [-0.5, +0.5] px.
	grid := [][2]float32{{-0.25, -0.25}, {0.25, -0.25}, {-0.25, 0.25}, {0.25, 0.25}}
	acc := make([]int, w*h)
	maxR := 0
	for _, off := range grid {
		cam := *baseCam
		cam.SetSubPixelJitter(off[0], off[1], float32(w), float32(h))
		img, err := ir.Render(&cam)
		if err != nil {
			t.Fatalf("Render sample %v: %v", off, err)
		}
		for y := range h {
			for x := range w {
				r := int(img.RGBAAt(x, y).R)
				if r > maxR {
					maxR = r
				}
				acc[y*w+x] += r
			}
		}
	}

	// Averaging the 4 jittered samples must produce intermediate coverage along the rotated edges (between 0 and the solid interior value).
	if maxR == 0 {
		t.Fatal("jittered samples drew no subject pixels")
	}
	partialEdges := 0
	for _, sum := range acc {
		avg := sum / len(grid)
		if avg > 0 && avg < maxR {
			partialEdges++
		}
	}
	if partialEdges < 20 {
		t.Fatalf("accumulated 2x2 jitter produced only %d partially covered edge pixels, want >= 20 (%s)", partialEdges, fmt.Sprintf("%dx%d", w, h))
	}
}
