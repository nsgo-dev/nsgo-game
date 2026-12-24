package sprite_test

import (
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// mirroredWalk is a baked 8-direction sheet's pattern: walk_W_0 draws walk_E_0's pixels mirrored, its entry a copy of walk_E_0's with flipX.
var mirroredWalk = []byte(`{
	"frames": {
		"walk_E_0": {
			"frame": {"x": 0, "y": 0, "w": 10, "h": 20}, "rotated": false, "trimmed": true,
			"spriteSourceSize": {"x": 2, "y": 4, "w": 10, "h": 20}, "sourceSize": {"w": 16, "h": 24},
			"pivot": {"x": 0.25, "y": 1}, "duration": 100,
			"shapes": [[{"x": 2, "y": 4}, {"x": 12, "y": 4}, {"x": 12, "y": 24}, {"x": 2, "y": 24}]],
			"points": {"hand": {"x": 12, "y": 10}}
		},
		"walk_W_0": {
			"frame": {"x": 0, "y": 0, "w": 10, "h": 20}, "rotated": false, "trimmed": true,
			"spriteSourceSize": {"x": 2, "y": 4, "w": 10, "h": 20}, "sourceSize": {"w": 16, "h": 24},
			"pivot": {"x": 0.25, "y": 1}, "duration": 100,
			"shapes": [[{"x": 2, "y": 4}, {"x": 12, "y": 4}, {"x": 12, "y": 24}, {"x": 2, "y": 24}]],
			"points": {"hand": {"x": 12, "y": 10}},
			"flipX": true
		},
		"walk_S_0": {
			"frame": {"x": 0, "y": 0, "w": 10, "h": 20}, "rotated": false, "trimmed": true,
			"spriteSourceSize": {"x": 2, "y": 4, "w": 10, "h": 20}, "sourceSize": {"w": 16, "h": 24},
			"pivot": {"x": 0.25, "y": 1}, "duration": 100,
			"flipX": true, "flipY": true
		}
	},
	"meta": {"frameTags": [
		{"name": "walk_E", "from": 0, "to": 0, "direction": "forward"},
		{"name": "walk_W", "from": 1, "to": 1, "direction": "forward"}
	]}
}`)

func TestLoadAtlasReadsPerFrameFlips(t *testing.T) {
	atlas, err := sprite.LoadAtlas(core.ImageSource{URI: "asset:walk.png"}, mirroredWalk)
	if err != nil {
		t.Fatal(err)
	}
	if e, w := atlas.Frames["walk_E_0"], atlas.Frames["walk_W_0"]; e.FlipX || !w.FlipX || w.FlipY || w.Rect() != e.Rect() || w.PivotX != e.PivotX {
		t.Fatalf("walk_E_0 %+v, walk_W_0 %+v: want the same stored picture, only walk_W_0 flipped on X", e, w)
	}
	if s := atlas.Frames["walk_S_0"]; !s.FlipX || !s.FlipY {
		t.Fatalf("walk_S_0 %+v, want flipped on X and Y", s)
	}
	if f := atlas.Animations["walk_W"].Frame(); !f.FlipX {
		t.Fatalf("walk_W plays %+v, want its flipped frame", f)
	}
}

func TestAFlippedFrameDrawsMirroredWithItsPivotShapesAndPoints(t *testing.T) {
	atlas, err := sprite.LoadAtlas(core.ImageSource{URI: "asset:walk.png"}, mirroredWalk)
	if err != nil {
		t.Fatal(err)
	}
	east := sprite.NewSprite(atlas.Animations["walk_E"].Frame())
	west := sprite.NewSprite(atlas.Animations["walk_W"].Frame())
	east.X, east.Y = 50, 60
	west.X, west.Y = 50, 60

	// The pivot (4, 24) stays at the sprite's position, and the hand at 8 right of it moves to 8 left of it.
	if got, _ := east.PointWorld("hand"); got != (math2d.Vec2{X: 58, Y: 46}) {
		t.Fatalf("east hand at %v, want (58, 46)", got)
	}
	if got, _ := west.PointWorld("hand"); got != (math2d.Vec2{X: 42, Y: 46}) {
		t.Fatalf("west hand at %v, want (42, 46)", got)
	}
	es, ws := east.ShapesWorld(), west.ShapesWorld()
	if len(ws) != 1 || len(ws[0]) != 4 {
		t.Fatalf("west shapes %v, want one quad", ws)
	}
	for _, p := range ws[0] {
		if !(p.X >= 42-1e-4) || !(p.X <= 52+1e-4) || !(p.Y >= 40-1e-4) || !(p.Y <= 60+1e-4) {
			t.Fatalf("west shape vertex %v outside the mirrored box x 42..52, y 40..60", p)
		}
	}
	if !(polySignedArea(ws[0]) > 0) || !(polySignedArea(es[0]) > 0) {
		t.Fatalf("shapes wind %v and %v, want clockwise on screen", polySignedArea(es[0]), polySignedArea(ws[0]))
	}
	if b := west.Bounds(); b != (math2d.Rect{X: 38, Y: 36, W: 16, H: 24}) {
		t.Fatalf("west bounds %v, want the untrimmed box mirrored about the pivot", b)
	}

	// The same draw as the east frame mirrored about its origin with a negative scale.
	scaled := east
	scaled.ScaleX = -1
	// Sprite.FlipX on the flipped frame draws the stored picture unmirrored, its origin keeping the mirrored pivot's place in the box (12, 24).
	unflipped := west
	unflipped.FlipX = true
	shifted := east
	shifted.OriginX = 12

	draw := func(id string, s sprite.Sprite) core.Node {
		b := sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s}}
		return core.Canvas{TestID: id, Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) { b.Draw(d) }}
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			draw("west", west),
			draw("scaled", scaled),
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Mirrored about x = 50: the untrimmed box's left edge goes to 54, the trimmed part 2, 4 inside it.
				d.Save().Transform(-1, 0, 0, 1, 54, 36).DrawImageFrom(atlas.Image, 0, 0, 10, 20, 2, 4, 10, 20).Restore()
			}},
			draw("unflipped", unflipped),
			draw("shifted", shifted),
		}}
	})
	sameOps(t, app.Find("west").Drawing, app.Find("hand").Drawing)
	sameOps(t, app.Find("scaled").Drawing, app.Find("hand").Drawing)
	sameOps(t, app.Find("unflipped").Drawing, app.Find("shifted").Drawing)
}

func TestAFrameFlipComposesWithTheSpritesFlipAndRotation(t *testing.T) {
	fr := sprite.Frame{W: 16, H: 8, Width: 16, Height: 8, PivotX: 4, PivotY: 2, Points: map[string]math2d.Vec2{"tip": {X: 16, Y: 8}}}
	for _, rot := range []float32{0, math.Pi / 3} {
		for _, flip := range [][2]bool{{true, false}, {false, true}, {true, true}} {
			flipped := fr
			flipped.FlipX, flipped.FlipY = flip[0], flip[1]
			s := sprite.NewSprite(flipped)
			s.X, s.Y, s.Rotation, s.ScaleX, s.ScaleY = 30, 40, rot, 2, 3
			// A frame flip is the frame mirrored about the origin, which a negative scale does.
			ref := sprite.NewSprite(fr)
			ref.X, ref.Y, ref.Rotation, ref.ScaleX, ref.ScaleY = 30, 40, rot, 2, 3
			if flip[0] {
				ref.ScaleX = -ref.ScaleX
			}
			if flip[1] {
				ref.ScaleY = -ref.ScaleY
			}
			got, _ := s.PointWorld("tip")
			want, _ := ref.PointWorld("tip")
			if !almostEq(got.X, want.X, 1e-4) || !almostEq(got.Y, want.Y, 1e-4) {
				t.Fatalf("rotation %v flip %v: tip at %v, want %v", rot, flip, got, want)
			}
			// The sprite's own flips undo the frame's.
			s.FlipX, s.FlipY = flip[0], flip[1]
			ref = sprite.NewSprite(fr)
			ref.X, ref.Y, ref.Rotation, ref.ScaleX, ref.ScaleY = 30, 40, rot, 2, 3
			if flip[0] {
				ref.OriginX = fr.Width - fr.PivotX
			}
			if flip[1] {
				ref.OriginY = fr.Height - fr.PivotY
			}
			if g, w := s.Transform(), ref.Transform(); !almostEq(g.A, w.A, 1e-5) || !almostEq(g.B, w.B, 1e-5) || !almostEq(g.C, w.C, 1e-5) || !almostEq(g.D, w.D, 1e-5) || !almostEq(g.Tx, w.Tx, 1e-4) || !almostEq(g.Ty, w.Ty, 1e-4) {
				t.Fatalf("rotation %v flip %v doubly flipped: transform %+v, want %+v", rot, flip, g, w)
			}
		}
	}
}
