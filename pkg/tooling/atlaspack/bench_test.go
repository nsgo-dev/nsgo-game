package atlaspack

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
)

func buildBenchRects(n int) [][2]int {
	rects := make([][2]int, n)
	for i := range n {
		w := 12 + ((i*37 + 13) % 96)
		h := 12 + ((i*53 + 29) % 84)
		rects[i] = [2]int{w, h}
	}
	return rects
}

func buildBenchPackInputs(n int) []Input {
	rects := buildBenchRects(n)
	inputs := make([]Input, n)
	for i, wh := range rects {
		img := image.NewNRGBA(image.Rect(0, 0, wh[0], wh[1]))
		// Mark corners solid so trimming keeps full size.
		c := color.NRGBA{R: uint8(i), G: 128, B: 200, A: 255}
		img.SetNRGBA(0, 0, c)
		img.SetNRGBA(wh[0]-1, wh[1]-1, c)
		inputs[i] = Input{
			Name:  fmt.Sprintf("sprite_%03d.png", i),
			Image: img,
		}
	}
	return inputs
}

func buildStarPolygon(teeth int) Polygon {
	pts := make(Polygon, 0, teeth*2)
	cx, cy := 100.0, 100.0
	for i := range teeth * 2 {
		ang := 2 * math.Pi * float64(i) / float64(teeth*2)
		r := 90.0
		if i%2 == 1 {
			r = 42.0 + float64(i%5)*3.0
		}
		pts = append(pts, Point{
			X: cx + r*math.Cos(ang),
			Y: cy + r*math.Sin(ang),
		})
	}
	return pts
}

func buildConcaveSpriteImage(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	cx, cy := float64(size)*0.5, float64(size)*0.5
	for y := range size {
		for x := range size {
			dx := float64(x) + 0.5 - cx
			dy := float64(y) + 0.5 - cy
			r := math.Hypot(dx, dy)
			ang := math.Atan2(dy, dx)
			limit := float64(size)*0.32 + float64(size)*0.12*math.Cos(10*ang)
			if r <= limit {
				img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
			}
		}
	}
	return img
}

func BenchmarkMaxRectsInsert250(b *testing.B) {
	rects := buildBenchRects(250)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		bn := newBin(2048, 2048)
		for _, wh := range rects {
			if _, ok := bn.insert(wh[0], wh[1]); !ok {
				b.Fatal("bin full")
			}
		}
	}
}

func BenchmarkPack250(b *testing.B) {
	inputs := buildBenchPackInputs(250)
	opts := DefaultOptions()
	opts.Trim = false
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := PackImages(inputs, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkTriangulateEarClip120(b *testing.B) {
	poly := buildStarPolygon(60)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tris := triangulateEarClip(poly)
		if len(tris) != len(poly)-2 {
			b.Fatalf("got %d tris, want %d", len(tris), len(poly)-2)
		}
	}
}

func BenchmarkTraceCollisionAlpha(b *testing.B) {
	img := buildConcaveSpriteImage(128)
	opts := CollisionOptions{Mode: CollisionAlpha, MaxVertices: 8}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		polys, err := TraceCollision(img, opts)
		if err != nil || len(polys) == 0 {
			b.Fatalf("TraceCollision: %v, len=%d", err, len(polys))
		}
	}
}
