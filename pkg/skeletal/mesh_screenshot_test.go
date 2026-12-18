package skeletal_test

import (
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func capeShowcaseAtlas() *sprite.Atlas {
	const aw, ah = 192, 112
	img := image.NewRGBA(image.Rect(0, 0, aw, ah))

	// Frame "cape" at (8, 8, 64, 96): crimson cloak with subtle cloth weave and gold hem border.
	for y := range 96 {
		for x := range 64 {
			// Gentle cape trapezoid alpha mask (narrower at shoulders, wider at hem).
			v := float64(y) / 95.0
			halfW := 20.0 + 11.0*v
			dx := math.Abs(float64(x) - 31.5)
			if dx > halfW {
				continue
			}
			// Subtle vertical drapery folds + weave texture.
			fold := math.Sin(float64(x)*0.28+v*1.4)*18 + math.Cos(float64(y)*0.12)*8
			weave := float64(((x + y) % 4) * 3)
			r := clampU8(178 + fold + weave - v*24)
			g := clampU8(28 + fold*0.35 + weave*0.5)
			b := clampU8(42 + fold*0.4 + weave*0.5)
			// Gold trim along the bottom hem and side edges.
			if y >= 84 && y <= 92 || dx >= halfW-3.5 {
				r = clampU8(228 + fold*0.4)
				g = clampU8(184 + fold*0.3)
				b = clampU8(72 + fold*0.2)
			}
			// Gold horizontal stripe near lower third to make mesh bending unmistakable.
			if y >= 54 && y <= 58 && dx < halfW-3.5 {
				r = clampU8(232 + fold*0.3)
				g = clampU8(192 + fold*0.25)
				b = clampU8(86 + fold*0.2)
			}
			img.SetRGBA(8+x, 8+y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}

	// Frame "torso" at (80, 8, 44, 56): steel cuirass with shoulder pauldrons and golden clasp.
	for y := range 56 {
		for x := range 44 {
			dx := math.Abs(float64(x) - 21.5)
			halfW := 18.0 - float64(y)*0.08
			if y < 10 {
				halfW = 20.0
			}
			if dx > halfW {
				continue
			}
			shade := 1.0 - (dx/22.0)*0.45
			r := clampU8(92 * shade)
			g := clampU8(108 * shade)
			b := clampU8(130 * shade)
			if y < 9 && dx > 11 {
				r, g, b = clampU8(140*shade), clampU8(152*shade), clampU8(170*shade)
			}
			if y >= 6 && y <= 12 && dx <= 4 {
				r, g, b = 235, 194, 78
			}
			if y >= 42 && y <= 48 {
				r, g, b = 112, 74, 48
			}
			img.SetRGBA(80+x, 8+y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}

	// Frame "head" at (136, 8, 36, 36): knight helm with visor slit.
	for y := range 36 {
		for x := range 36 {
			dx := float64(x) - 17.5
			dy := float64(y) - 17.5
			if dx*dx+dy*dy > 16.5*16.5 {
				continue
			}
			shade := 1.0 - math.Abs(dx)/24.0*0.45
			r := clampU8(122 * shade)
			g := clampU8(136 * shade)
			b := clampU8(158 * shade)
			if y >= 15 && y <= 19 && math.Abs(dx) < 11 {
				r, g, b = 24, 30, 42
			}
			img.SetRGBA(136+x, 8+y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}

	return &sprite.Atlas{
		Image: core.ImageSource{Pixels: img, Size: core.Size{Width: aw, Height: ah}},
		Frames: map[string]sprite.Frame{
			"cape":  {Name: "cape", X: 8, Y: 8, W: 64, H: 96, Width: 64, Height: 96},
			"torso": {Name: "torso", X: 80, Y: 8, W: 44, H: 56, Width: 44, Height: 56},
			"head":  {Name: "head", X: 136, Y: 8, W: 36, H: 36, Width: 36, Height: 36},
		},
	}
}

func clampU8(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

func capeShowcaseRig(useMesh bool) *skeletal.SkeletonData {
	sd := &skeletal.SkeletonData{
		Version: skeletal.FormatVersion,
		Name:    "knight_cape",
		Bones: []skeletal.BoneData{
			{Name: "torso", ScaleX: 1, ScaleY: 1, Length: 24},
			{Name: "head", Parent: "torso", Y: -18, ScaleX: 1, ScaleY: 1, Length: 16},
			{Name: "cape1", Parent: "torso", Y: 28, ScaleX: 1, ScaleY: 1, Length: 34},
			{Name: "cape2", Parent: "cape1", Y: 34, ScaleX: 1, ScaleY: 1, Length: 34},
		},
		Slots: []skeletal.SlotData{
			{Name: "cape", Bone: "torso", Alpha: 1},
			{Name: "torso", Bone: "torso", Alpha: 1},
			{Name: "head", Bone: "head", Alpha: 1},
		},
		Skins: map[string]skeletal.Skin{
			"default": {
				"torso": {Frame: "torso", ScaleX: 1, ScaleY: 1, OriginX: 22, OriginY: 10},
				"head":  {Frame: "head", ScaleX: 1, ScaleY: 1, OriginX: 18, OriginY: 18},
			},
		},
	}

	var deformOffsets []float32
	if useMesh {
		const cols, rows = 5, 9
		uvs := make([]float32, 0, cols*rows*2)
		verts := make([]float32, 0, cols*rows*2)
		weights := make([][]skeletal.MeshWeight, 0, cols*rows)
		deformOffsets = make([]float32, 0, cols*rows*2)
		for r := range rows {
			v := float32(r) / float32(rows-1)
			y := v * 96
			for c := range cols {
				u := float32(c) / float32(cols-1)
				x := (u - 0.5) * 64
				uvs = append(uvs, u, v)
				verts = append(verts, x, y)
				// Smooth linear-blend weights across torso -> cape1 -> cape2.
				switch {
				case v <= 0.15:
					weights = append(weights, []skeletal.MeshWeight{{Bone: "torso", Weight: 1}})
				case v <= 0.55:
					t := (v - 0.15) / 0.40
					weights = append(weights, []skeletal.MeshWeight{{Bone: "torso", Weight: 1 - t}, {Bone: "cape1", Weight: t}})
				default:
					t := (v - 0.55) / 0.45
					weights = append(weights, []skeletal.MeshWeight{{Bone: "cape1", Weight: 1 - t}, {Bone: "cape2", Weight: t}})
				}
				// Soft wind flutter deform offsets growing toward the hem.
				wave := float32(math.Sin(float64(u)*math.Pi*1.5+float64(v)*2.4)) * 5 * v
				lift := -float32(math.Cos(float64(u)*math.Pi)) * 3 * v * v
				deformOffsets = append(deformOffsets, wave, lift)
			}
		}
		tris := make([]uint16, 0, (cols-1)*(rows-1)*6)
		for r := range rows - 1 {
			for c := range cols - 1 {
				i0 := uint16(r*cols + c)
				i1 := i0 + 1
				i2 := i0 + cols
				i3 := i2 + 1
				tris = append(tris, i0, i1, i3, i0, i3, i2)
			}
		}
		sd.Skins["default"]["cape"] = skeletal.Attachment{
			ScaleX: 1,
			ScaleY: 1,
			Mesh: &skeletal.MeshAttachment{
				Frame:     "cape",
				UVs:       uvs,
				Vertices:  verts,
				Triangles: tris,
				Weights:   weights,
			},
		}
	} else {
		sd.Skins["default"]["cape"] = skeletal.Attachment{
			Frame:   "cape",
			ScaleX:  1,
			ScaleY:  1,
			OriginX: 32,
			OriginY: 0,
		}
	}

	anim := &skeletal.Animation{
		Name:     "wind",
		Duration: time.Second,
		Bones: map[string]skeletal.BoneTimeline{
			"cape1": {Rotate: []skeletal.FloatKeyframe{{Time: 0, Value: 0}, {Time: time.Second, Value: 0.55}}},
			"cape2": {Rotate: []skeletal.FloatKeyframe{{Time: 0, Value: 0}, {Time: time.Second, Value: 0.65}}},
		},
	}
	if useMesh {
		anim.Slots = map[string]skeletal.SlotTimeline{
			"cape": {
				Deform: []skeletal.DeformKeyframe{
					{Time: 0},
					{Time: time.Second, Offsets: deformOffsets, Curve: skeletal.CurveBezier, Bezier: [4]float32{0.4, 0, 0.6, 1}},
				},
			},
		}
	}
	sd.Animations = map[string]*skeletal.Animation{"wind": anim}
	if err := sd.Compile(); err != nil {
		panic(err)
	}
	return sd
}

func renderCapeScene(atlas *sprite.Atlas, useMesh bool) *image.RGBA {
	const w, h = 640, 400
	data := capeShowcaseRig(useMesh)
	skel := skeletal.NewSkeleton(data, atlas)
	skel.X, skel.Y = 390, 128
	skel.ScaleX, skel.ScaleY = 2.0, 2.0
	_ = skel.Play("wind", false)
	skel.Update(time.Second)

	d := core.NewDrawing(nil)
	// Dark midnight backdrop + subtle horizon + ground band.
	d.SetFillColor(core.RGB(0x121826)).FillRect(0, 0, w, h)
	d.SetFillColor(core.RGB(0x182134)).FillRect(0, 270, w, 130)
	d.SetFillColor(core.RGB(0x23304a)).FillRect(0, 326, w, 74)

	// Subtle wind streaks moving right-to-left.
	d.SetStrokeColor(core.RGBA(0x94b8ff, 0.22)).SetLineWidth(2)
	for _, y := range []float32{115, 168, 224, 282} {
		x0 := float32(90 + int(y)%70)
		d.BeginPath().MoveTo(x0, y).LineTo(x0+110, y+6).Stroke()
	}

	// Ground shadow under knight.
	d.SetFillColor(core.RGBA(0x070a12, 0.55))
	d.BeginPath().Ellipse(390, 336, 72, 14).Fill()

	// Draw skeleton (rigid sprite cape vs weighted mesh cape).
	skel.Draw(d)

	// Draw subtle cape bone chain overlay (torso -> cape1 -> cape2) so the wind bend is clear.
	if b0, ok0 := skel.WorldBone("torso"); ok0 {
		if b1, ok1 := skel.WorldBone("cape1"); ok1 {
			if b2, ok2 := skel.WorldBone("cape2"); ok2 {
				sn, cs := math.Sincos(float64(b2.Rotation))
				tipX := b2.X - float32(sn)*68
				tipY := b2.Y + float32(cs)*68
				d.SetStrokeColor(core.RGBA(0xfbbf24, 0.7)).SetLineWidth(2)
				d.BeginPath().MoveTo(b0.X, b0.Y).LineTo(b1.X, b1.Y).LineTo(b2.X, b2.Y).LineTo(tipX, tipY).Stroke()
				d.SetFillColor(core.RGB(0xfbbf24))
				for _, pt := range [][2]float32{{b0.X, b0.Y}, {b1.X, b1.Y}, {b2.X, b2.Y}} {
					d.BeginPath().Ellipse(pt[0], pt[1], 4, 4).Fill()
				}
			}
		}
	}

	return gametest.RenderOps(w, h, d)
}

func TestSkeletalBendingCapeScreenshots(t *testing.T) {
	atlas := capeShowcaseAtlas()
	before := renderCapeScene(atlas, false)
	after := renderCapeScene(atlas, true)

	_, diffPixels := gametest.DiffImage(before, after)
	if diffPixels < 1500 {
		t.Fatalf("expected before/after bending cape renders to differ substantially, diffPixels=%d", diffPixels)
	}

	if os.Getenv("UPDATE_SKELETAL_MESH_SCREENSHOTS") == "1" {
		dir := filepath.Join("..", "..", "docs", "screenshots", "skeletal-mesh")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, img := range map[string]*image.RGBA{
			"cape-before.png": before,
			"cape-after.png":  after,
		} {
			f, err := os.Create(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, img); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
