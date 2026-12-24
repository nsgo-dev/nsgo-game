package sprite_test

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// neighbour is the opaque colour that fills a test sheet around the picture, standing in for the frames packed next to it.
var neighbour = color.RGBA{R: 255, G: 0, B: 255, A: 255}

// picturePixel is the colour of pixel x, y of a 6 by 4 picture whose every pixel differs, so that a misplaced, turned or mirrored texel shows.
func picturePixel(x, y int) color.RGBA {
	return color.RGBA{R: uint8(40 + x*30), G: uint8(30 + y*50), B: 200, A: 255}
}

// pictureSheets returns a 16 by 16 sheet with the 6 by 4 picture stored upright at 2, 3, and one with it stored turned a quarter turn clockwise at 5, 2, as TexturePacker rotates a frame: 4 wide and 6 high, the picture's top left at the part's top right.
func pictureSheets() (upright, rotated core.ImageSource) {
	u := image.NewRGBA(image.Rect(0, 0, 16, 16))
	r := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			u.SetRGBA(x, y, neighbour)
			r.SetRGBA(x, y, neighbour)
		}
	}
	for y := range 4 {
		for x := range 6 {
			u.SetRGBA(2+x, 3+y, picturePixel(x, y))
			r.SetRGBA(5+3-y, 2+x, picturePixel(x, y))
		}
	}
	return core.ImageSource{Pixels: u, Size: core.Size{Width: 16, Height: 16}, Version: 1},
		core.ImageSource{Pixels: r, Size: core.Size{Width: 16, Height: 16}, Version: 1}
}

// pictureMesh is a hexagon inside the picture, which is trimmed to 6 by 4 at 1, 1 of its 8 by 6 untrimmed box, as vertices, verticesUV and triangles JSON: uv places an untrimmed vertex in the sheet.
func pictureMesh(uv func(x, y float32) (float32, float32)) string {
	verts := [][2]float32{{2, 1}, {6, 1}, {7, 3}, {6, 5}, {2, 5}, {1, 3}}
	var v, u []string
	for _, p := range verts {
		v = append(v, fmt.Sprintf("[%g,%g]", p[0], p[1]))
		ux, uy := uv(p[0], p[1])
		u = append(u, fmt.Sprintf("[%g,%g]", ux, uy))
	}
	return `, "vertices": [` + strings.Join(v, ",") + `], "verticesUV": [` + strings.Join(u, ",") + `], "triangles": [[0,1,2],[0,2,3],[0,3,4],[0,4,5]]`
}

// pictureAtlases loads the picture packed upright and rotated from TexturePacker JSON, both with a mesh when mesh is set.
func pictureAtlases(t *testing.T, mesh bool) (upright, rotated *sprite.Atlas) {
	t.Helper()
	uImg, rImg := pictureSheets()
	const trim = `"trimmed": true, "spriteSourceSize": {"x":1,"y":1,"w":6,"h":4}, "sourceSize": {"w":8,"h":6}, "pivot": {"x":0.5,"y":0.5}`
	uJSON := `{"frames": {"p": {"frame": {"x":2,"y":3,"w":6,"h":4}, "rotated": false, ` + trim
	rJSON := `{"frames": {"p": {"frame": {"x":5,"y":2,"w":6,"h":4}, "rotated": true, ` + trim
	if mesh {
		// Untrimmed x, y is trimmed x-1, y-1: upright at 2+x', 3+y', and rotated at 5+(4-y'), 2+x'.
		uJSON += pictureMesh(func(x, y float32) (float32, float32) { return 2 + x - 1, 3 + y - 1 })
		rJSON += pictureMesh(func(x, y float32) (float32, float32) { return 5 + 4 - (y - 1), 2 + x - 1 })
	}
	var err error
	if upright, err = sprite.LoadAtlas(uImg, []byte(uJSON+`}}}`)); err != nil {
		t.Fatal(err)
	}
	if rotated, err = sprite.LoadAtlas(rImg, []byte(rJSON+`}}}`)); err != nil {
		t.Fatal(err)
	}
	return upright, rotated
}

func TestLoadAtlasReadsRotatedFramesAndPolygonMeshes(t *testing.T) {
	_, a := pictureAtlases(t, true)
	f := a.Frames["p"]
	if !f.Rotated || f.X != 5 || f.Y != 2 || f.W != 6 || f.H != 4 || f.OffsetX != 1 || f.OffsetY != 1 || f.Width != 8 || f.Height != 6 || f.PivotX != 4 || f.PivotY != 3 {
		t.Fatalf("rotated frame = %+v", f)
	}
	if got := f.Rect(); got != (math2d.Rect{X: 5, Y: 2, W: 4, H: 6}) {
		t.Fatalf("Rect() = %+v, want the part 4 wide and 6 high the frame is stored in", got)
	}
	want := &sprite.FrameMesh{
		Vertices:  []math2d.Vec2{{X: 2, Y: 1}, {X: 6, Y: 1}, {X: 7, Y: 3}, {X: 6, Y: 5}, {X: 2, Y: 5}, {X: 1, Y: 3}},
		UV:        []math2d.Vec2{{X: 9, Y: 3}, {X: 9, Y: 7}, {X: 7, Y: 8}, {X: 5, Y: 7}, {X: 5, Y: 3}, {X: 7, Y: 2}},
		Triangles: [][3]int{{0, 1, 2}, {0, 2, 3}, {0, 3, 4}, {0, 4, 5}},
	}
	if !reflect.DeepEqual(f.Mesh, want) {
		t.Fatalf("Mesh = %+v, want %+v", f.Mesh, want)
	}

	// meta.scale divides the mesh's pixels as it does the frame's.
	half, err := sprite.LoadAtlas(heroImage, []byte(`{"frames": {"p": {"frame": {"x":0,"y":0,"w":8,"h":8}, "vertices": [[0,0],[8,0],[0,8]], "verticesUV": [[2,4],[10,4],[2,12]], "triangles": [[0,1,2]]}}, "meta": {"scale": "2"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if m := half.Frames["p"].Mesh; m.Vertices[1] != (math2d.Vec2{X: 4}) || m.UV[2] != (math2d.Vec2{X: 1, Y: 6}) {
		t.Fatalf("scaled mesh = %+v", m)
	}
	if a, err := sprite.LoadAtlas(heroImage, texturePackerHash); err != nil || a.Frames["hero"].Mesh != nil || a.Frames["hero"].Rotated {
		t.Fatalf("a rectangle frame loaded as %+v, %v", a.Frames["hero"], err)
	}
}

// pictureSprites places the picture of atlas a in the ways a game does: moved, scaled, turned, mirrored, faded, tinted, unevenly scaled, blended and with an effect, each in its own 16-point cell.
func pictureSprites(a *sprite.Atlas) []*sprite.Sprite {
	edits := []func(s *sprite.Sprite){
		func(s *sprite.Sprite) {},
		func(s *sprite.Sprite) { s.ScaleX, s.ScaleY = 2, 2 },
		func(s *sprite.Sprite) { s.Rotation = math.Pi / 2 },
		func(s *sprite.Sprite) { s.Rotation = math.Pi },
		func(s *sprite.Sprite) { s.FlipX = true },
		func(s *sprite.Sprite) { s.FlipY = true },
		func(s *sprite.Sprite) { s.Alpha = 0.5 },
		func(s *sprite.Sprite) { s.Tint = core.RGB(0x80ff40) },
		func(s *sprite.Sprite) { s.ScaleX, s.ScaleY = 2, 1 },
		func(s *sprite.Sprite) { s.Blend = core.CompositeLighter },
		// A scale of 2/3 puts no pixel centre on a texel's edge, where the two packings could round either way.
		func(s *sprite.Sprite) { s.Rotation, s.ScaleX, s.ScaleY = -math.Pi/2, 2.0/3, 2.0/3 },
		// An outline this thick draws through the CPU effect path for both packings, as a GPU shader does not run in RenderOps.
		func(s *sprite.Sprite) {
			s.Effect = &sprite.Effect{Outline: sprite.Outline{Color: core.RGB(0x00ff00), Thickness: 5}}
		},
		func(s *sprite.Sprite) { s.FlipX, s.Alpha = true, 0.75 },
		func(s *sprite.Sprite) { s.Tint, s.Alpha = core.RGB(0x4080ff), 0.5 },
		func(s *sprite.Sprite) { m := sprite.Invert(); s.ColorMatrix, s.Tint = &m, core.RGB(0xc0ff80) },
	}
	sprites := make([]*sprite.Sprite, len(edits))
	for i, edit := range edits {
		s := sprite.NewSprite(a.Frames["p"])
		s.X, s.Y = float32(12+(i%4)*24), float32(12+(i/4)*24)
		edit(&s)
		sprites[i] = &s
	}
	return sprites
}

// renderBatch renders a batch of sprites on the CPU with nearest sampling, so a texel shows as it is stored.
func renderBatch(b *sprite.Batch) *image.RGBA {
	var d core.Drawing
	d.SetImageSmoothing(false)
	b.Draw(&d)
	return gametest.RenderOps(96, 96, &d)
}

// differentPixels describes up to four pixels where got and want differ, for a failure message.
func differentPixels(got, want *image.RGBA) string {
	var out []string
	for y := range got.Rect.Dy() {
		for x := range got.Rect.Dx() {
			if g, w := got.RGBAAt(x, y), want.RGBAAt(x, y); g != w && len(out) < 4 {
				out = append(out, fmt.Sprintf("%d,%d is %v, want %v", x, y, g, w))
			}
		}
	}
	return strings.Join(out, "; ")
}

// hasColor reports whether any pixel of img is c.
func hasColor(img *image.RGBA, c color.RGBA) bool {
	for i := 0; i+3 < len(img.Pix); i += 4 {
		if img.Pix[i] == c.R && img.Pix[i+1] == c.G && img.Pix[i+2] == c.B && img.Pix[i+3] == c.A {
			return true
		}
	}
	return false
}

func TestARotatedFrameDrawsAsTheSamePicturePackedUpright(t *testing.T) {
	for _, mesh := range []bool{false, true} {
		t.Run(map[bool]string{false: "rectangle", true: "mesh"}[mesh], func(t *testing.T) {
			upright, rotated := pictureAtlases(t, mesh)
			want := renderBatch(&sprite.Batch{Atlas: upright, Sprites: pictureSprites(upright)})
			got := renderBatch(&sprite.Batch{Atlas: rotated, Sprites: pictureSprites(rotated)})
			if _, n := gametest.DiffImage(got, want); n != 0 {
				t.Fatalf("%d pixels differ from the picture packed upright: %s", n, differentPixels(got, want))
			}
			if blank := gametest.RenderOps(96, 96, nil); func() bool { _, n := gametest.DiffImage(got, blank); return n == 0 }() {
				t.Fatal("the batch drew no pixels")
			}
			if hasColor(got, neighbour) {
				t.Fatal("the batch drew pixels from outside the frame")
			}
		})
	}
}

func TestARotatedFrameAppliesEffectsToItsUprightPicture(t *testing.T) {
	for _, mesh := range []bool{false, true} {
		upright, rotated := pictureAtlases(t, mesh)
		fx := &sprite.Effect{Outline: sprite.Outline{Color: core.RGB(0x00ff00), Thickness: 1}}
		want, wantPad := fx.Apply(upright.Image.Pixels, upright.Frames["p"])
		got, gotPad := fx.Apply(rotated.Image.Pixels, rotated.Frames["p"])
		if want == nil || got == nil || gotPad != wantPad || got.Rect != want.Rect || !reflect.DeepEqual(got.Pix, want.Pix) {
			t.Fatalf("mesh %v: Apply of the rotated frame gives %v, want the upright frame's %v", mesh, got.Bounds(), want.Bounds())
		}
		if hasColor(got, neighbour) {
			t.Fatalf("mesh %v: Apply kept pixels from outside the frame", mesh)
		}
	}
}

func TestARotatedOrMeshFrameDrawsItsEffectFromUprightPixels(t *testing.T) {
	for _, mesh := range []bool{false, true} {
		_, rotated := pictureAtlases(t, mesh)
		s := sprite.NewSprite(rotated.Frames["p"])
		s.X, s.Y = 12, 12
		// Thin enough for the GPU effect shader, which would read the stored part sideways and, for a mesh, with its neighbours.
		s.Effect = &sprite.Effect{Outline: sprite.Outline{Color: core.RGB(0x00ff00), Thickness: 1}}
		var d core.Drawing
		d.SetImageSmoothing(false)
		(&sprite.Batch{Atlas: rotated, Sprites: []*sprite.Sprite{&s}}).Draw(&d)
		if d.Shaded() {
			t.Fatalf("mesh %v: the effect drew through the GPU shader", mesh)
		}
		got := gametest.RenderOps(32, 32, &d)
		if hasColor(got, neighbour) {
			t.Fatalf("mesh %v: the effect drew pixels from outside the frame", mesh)
		}
		if !hasColor(got, color.RGBA{G: 255, A: 255}) {
			t.Fatalf("mesh %v: the effect drew no outline", mesh)
		}
	}
}

func TestARotatedNineSliceDrawsAsTheSameFramePackedUpright(t *testing.T) {
	upright, rotated := pictureAtlases(t, false)
	render := func(a *sprite.Atlas) *image.RGBA {
		var d core.Drawing
		for i, edit := range []func(n *sprite.NineSlice){
			func(*sprite.NineSlice) {},
			func(n *sprite.NineSlice) { n.TileCenter = true },
			func(n *sprite.NineSlice) {
				n.HorizontalStretch, n.VerticalStretch, n.Tint = sprite.StretchModeTileFit, sprite.StretchModeTile, core.RGB(0x80ff40)
			},
		} {
			n := sprite.NineSlice{Image: a.Image, Frame: a.Frames["p"], Insets: sprite.Insets{Left: 1, Top: 1, Right: 2, Bottom: 1}}
			edit(&n)
			n.Draw(&d, 4, float32(4+i*30), 37, 22)
			// Too narrow for the side insets, which shrink to fit.
			n.Draw(&d, 50, float32(4+i*30), 2, 4)
		}
		return gametest.RenderOps(64, 96, &d)
	}
	got, want := render(rotated), render(upright)
	if _, n := gametest.DiffImage(got, want); n != 0 {
		t.Fatalf("%d pixels differ from the frame packed upright: %s", n, differentPixels(got, want))
	}
}

// overlapJSON packs two triangles whose frame rectangles are the same 8 by 8 square, as a polygon packer can: "low" below the diagonal and "high" above it.
const overlapJSON = `{"frames": {
	"low": {"frame": {"x":0,"y":0,"w":8,"h":8}, "vertices": [[0,0],[0,8],[8,8]], "verticesUV": [[0,0],[0,8],[8,8]], "triangles": [[0,1,2]]},
	"high": {"frame": {"x":0,"y":0,"w":8,"h":8}, "vertices": [[0,0],[8,0],[8,8]], "verticesUV": [[0,0],[8,0],[8,8]], "triangles": [[0,1,2]]}
}}`

func TestAPolygonPackedFrameDrawsNoneOfItsNeighbours(t *testing.T) {
	low, high := color.RGBA{R: 200, G: 40, B: 40, A: 255}, color.RGBA{R: 40, G: 40, B: 200, A: 255}
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			switch {
			case x < y:
				img.SetRGBA(x, y, low)
			case x > y:
				img.SetRGBA(x, y, high)
			}
		}
	}
	a, err := sprite.LoadAtlas(core.ImageSource{Pixels: img, Size: core.Size{Width: 8, Height: 8}, Version: 1}, []byte(overlapJSON))
	if err != nil {
		t.Fatal(err)
	}
	place := func(f sprite.Frame, edit func(s *sprite.Sprite)) []*sprite.Sprite {
		var sprites []*sprite.Sprite
		for i := range 4 {
			s := sprite.NewSprite(f)
			// Each turn a quarter more about its centre, in its own 20-point cell.
			s.X, s.Y = float32(8+i*20), 8
			s.OriginX, s.OriginY = 4, 4
			s.Rotation = float32(i) * math.Pi / 2
			edit(&s)
			sprites = append(sprites, &s)
		}
		return sprites
	}
	for name, edit := range map[string]func(s *sprite.Sprite){
		"plain":   func(*sprite.Sprite) {},
		"scaled":  func(s *sprite.Sprite) { s.ScaleX, s.ScaleY = 1.5, 1.5 },
		"blended": func(s *sprite.Sprite) { s.Blend = core.CompositeLighter },
		"effected": func(s *sprite.Sprite) {
			s.Effect = &sprite.Effect{Flash: sprite.Flash{Color: core.RGB(0xffffff), Strength: 0.001}}
		},
	} {
		got := renderBatch(&sprite.Batch{Atlas: a, Sprites: place(a.Frames["low"], edit)})
		if hasColor(got, high) {
			t.Fatalf("%s: drawing low drew pixels of high, which shares its rectangle", name)
		}
		if name == "plain" && !hasColor(got, low) {
			t.Fatalf("%s: drawing low drew none of its own pixels", name)
		}
	}
	// Without its mesh, the frame draws its whole rectangle, neighbour and all.
	rect := a.Frames["low"]
	rect.Mesh = nil
	if got := renderBatch(&sprite.Batch{Atlas: a, Sprites: place(rect, func(*sprite.Sprite) {})}); !hasColor(got, high) {
		t.Fatal("the rectangle of low drew none of high: the test sheet does not overlap")
	}
}

func TestMeshSpritesBatchIntoOneDrawVertices(t *testing.T) {
	_, a := pictureAtlases(t, true)
	var sprites []*sprite.Sprite
	for i := range 6 {
		s := sprite.NewSprite(a.Frames["p"])
		s.X, s.Y = float32(10+i*12), 20
		s.Rotation = float32(i) * 0.4
		s.ScaleX = 1 + float32(i%2)
		s.FlipY = i%3 == 0
		if i == 1 {
			s.Tint = core.RGB(0xff8080)
		}
		sprites = append(sprites, &s)
	}
	faded := sprite.NewSprite(a.Frames["p"])
	faded.Alpha = 0.5
	sprites = append(sprites, &faded)
	var stats sprite.DrawCounter
	var d core.Drawing
	(&sprite.Batch{Atlas: a, Sprites: sprites, Stats: &stats}).Draw(&d)
	var draws []core.DrawKind
	for _, op := range d.Ops {
		if op.Kind == core.DrawVertices || op.Kind == core.DrawAtlas || op.Kind == core.DrawImage {
			draws = append(draws, op.Kind)
		}
	}
	if !reflect.DeepEqual(draws, []core.DrawKind{core.DrawVertices, core.DrawVertices}) {
		t.Fatalf("draws %v, want a DrawVertices for the six sprites at full opacity and one for the faded sprite", draws)
	}
	if stats.MeshCalls != 1 || stats.MeshSprites != 6 || stats.SingleCalls != 1 || stats.Reasons[sprite.BreakAlphaChange] != 1 || stats.DrawCalls() != 2 || stats.Sprites() != 7 {
		t.Fatalf("stats = %+v", stats)
	}
	// Four triangles of three vertices a sprite.
	if n := len(d.MeshVertices(&d.Ops[0])); n != 6*4*3 {
		t.Fatalf("the run drew %d vertices, want %d", n, 6*4*3)
	}
}

func TestARotatedFrameTilesAsTheSameFramePackedUpright(t *testing.T) {
	upright, rotated := pictureAtlases(t, false)
	render := func(a *sprite.Atlas) *image.RGBA {
		var d core.Drawing
		d.SetImageSmoothing(false)
		for i, edit := range []func(ts *sprite.TilingSprite){
			func(*sprite.TilingSprite) {},
			func(ts *sprite.TilingSprite) {
				ts.TileOffsetX, ts.TileOffsetY, ts.TileScaleX, ts.TileScaleY = 3, -2, 2, 2
			},
			func(ts *sprite.TilingSprite) { ts.TileRotation = math.Pi / 2 },
			func(ts *sprite.TilingSprite) { ts.Frame.FlipX = true },
			func(ts *sprite.TilingSprite) { ts.Tint = core.RGB(0x80ff40) },
		} {
			ts := sprite.NewTilingSprite(a.Image, a.Frames["p"], 40, 20)
			ts.X, ts.Y = 4, float32(4+i*24)
			edit(&ts)
			ts.Draw(&d)
		}
		return gametest.RenderOps(48, 128, &d)
	}
	got, want := render(rotated), render(upright)
	if _, n := gametest.DiffImage(got, want); n != 0 {
		t.Fatalf("%d pixels differ from the frame packed upright: %s", n, differentPixels(got, want))
	}
	if hasColor(got, neighbour) {
		t.Fatal("the tiling sprite drew pixels from outside the frame")
	}
}

func TestASubRectOfARotatedOrMeshFrameDrawsAsTheSamePartPackedUpright(t *testing.T) {
	// Parts of the 8 by 6 untrimmed box: all of it, one inside the picture, one across its trimmed margin, one at its right edge, and one in the margin above it.
	parts := [][4]float32{{0, 0, 8, 6}, {2, 1, 3, 3}, {0, 2, 5, 4}, {5, 0, 3, 3}, {0, 0, 8, 1}}
	for _, mesh := range []bool{false, true} {
		t.Run(map[bool]string{false: "rectangle", true: "mesh"}[mesh], func(t *testing.T) {
			upright, rotated := pictureAtlases(t, mesh)
			render := func(a *sprite.Atlas) *image.RGBA {
				var sprites []*sprite.Sprite
				for i, r := range parts {
					s := sprite.NewSprite(a.Frames["p"].SubRect(r[0], r[1], r[2], r[3]))
					s.X, s.Y, s.ScaleX, s.ScaleY = float32(4+(i%4)*22), float32(4+(i/4)*22), 2, 2
					sprites = append(sprites, &s)
				}
				return renderBatch(&sprite.Batch{Atlas: a, Sprites: sprites})
			}
			got, want := render(rotated), render(upright)
			if _, n := gametest.DiffImage(got, want); n != 0 {
				t.Fatalf("%d pixels differ from the part packed upright: %s", n, differentPixels(got, want))
			}
			if hasColor(got, neighbour) {
				t.Fatal("a part drew pixels from outside the frame")
			}
			if blank := gametest.RenderOps(96, 96, nil); func() bool { _, n := gametest.DiffImage(got, blank); return n == 0 }() {
				t.Fatal("the parts drew no pixels")
			}
		})
	}

	_, a := pictureAtlases(t, true)
	f := a.Frames["p"]
	sub := f.SubRect(2, 1, 3, 3)
	if !sub.Rotated || sub.X != 6 || sub.Y != 3 || sub.W != 3 || sub.H != 3 || sub.OffsetX != 0 || sub.OffsetY != 0 {
		t.Fatalf("SubRect of the rotated frame = %+v, want the 3 by 3 part turned at 6, 3", sub)
	}
	for _, v := range sub.Mesh.Vertices {
		if !(v.X >= 0) || !(v.X <= 3) || !(v.Y >= 0) || !(v.Y <= 3) {
			t.Fatalf("clipped mesh vertex %v lies outside the 3 by 3 part", v)
		}
	}
	// The hexagon's edge from 2, 1 to 1, 3 leaves the picture's top left corner 1, 1, 0.5, 0.5 with no triangle, so the part shows nothing.
	if empty := f.SubRect(1, 1, 0.5, 0.5); empty.W != 0 || empty.H != 0 || empty.Mesh != nil || empty.Width != 0.5 || empty.Height != 0.5 {
		t.Fatalf("SubRect outside the mesh = %+v, want an empty part of the half-point box", empty)
	}
}

func TestEffectShaderRefusesARotatedOrMeshFrame(t *testing.T) {
	for _, mesh := range []bool{false, true} {
		upright, rotated := pictureAtlases(t, mesh)
		if _, err := sprite.EffectShader(rotated, sprite.NewSprite(rotated.Frames["p"])); err == nil {
			t.Fatalf("mesh %v: EffectShader of a rotated frame returned no error", mesh)
		}
		if mesh {
			if _, err := sprite.EffectShader(upright, sprite.NewSprite(upright.Frames["p"])); err == nil {
				t.Fatal("EffectShader of a mesh frame returned no error")
			}
		}
	}
}
