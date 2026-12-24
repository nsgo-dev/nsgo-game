package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// newPivotEditor opens a version 4 scene over an atlas whose frames carry bottom-centre pivots: walker at (100, 100) draws about its frame's pivot, and pinned at (200, 100) sets ignorePivot and draws about its top left.
func newPivotEditor(t *testing.T) *editor.Editor {
	t.Helper()
	atlases := sceneformat.AtlasMap{
		"hero": &sprite.Atlas{
			Image: core.ImageSource{URI: "asset:hero.png"},
			Frames: map[string]sprite.Frame{
				"stand": {Name: "stand", W: 16, H: 32, Width: 16, Height: 32, PivotX: 8, PivotY: 32},
				"lunge": {Name: "lunge", X: 16, W: 40, H: 30, Width: 40, Height: 30, PivotX: 12, PivotY: 30},
			},
		},
	}
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  320,
		VirtualHeight: 240,
		Layers: []sceneformat.LayerDoc{{
			Name:  "actors",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				{ID: "walker", X: 100, Y: 100, Sprite: &sceneformat.SpriteRef{Atlas: "hero", Frame: "stand"}},
				{ID: "pinned", X: 200, Y: 100, Sprite: &sceneformat.SpriteRef{Atlas: "hero", Frame: "stand", IgnorePivot: true}},
			},
		}},
	}
	ed, err := editor.New(doc, atlases)
	if err != nil {
		t.Fatalf("editor.New: %v", err)
	}
	ed.SetActiveLayer("actors")
	return ed
}

func TestHitTestFindsSpriteWhereItsFramePivotDrawsIt(t *testing.T) {
	ed := newPivotEditor(t)
	for _, c := range []struct {
		name   string
		wx, wy float32
		want   string
	}{
		{"above walker's position, inside its frame", 100, 90, "walker"},
		{"below walker's position, where a zero origin would draw it", 110, 120, ""},
		{"below pinned's position, which ignores the pivot", 208, 120, "pinned"},
		{"above pinned's position", 208, 90, ""},
	} {
		cx, cy := ed.WorldToCanvas(c.wx, c.wy)
		if got := ed.HitTest(cx, cy); got != c.want {
			t.Errorf("%s: HitTest(%v, %v) = %q, want %q", c.name, c.wx, c.wy, got, c.want)
		}
	}
}

func TestDroppingASpriteKeepsIgnorePivot(t *testing.T) {
	ed := newPivotEditor(t)
	cx, cy := ed.WorldToCanvas(208, 120)
	id, swapped, err := ed.DropAssetAt("hero/lunge", cx, cy)
	if err != nil || !swapped || id != "pinned" {
		t.Fatalf("DropAssetAt on pinned = %q, %v, %v; want pinned swapped", id, swapped, err)
	}
	pinned, _, _ := ed.FindObject("pinned")
	if pinned == nil || pinned.Sprite == nil {
		t.Fatalf("pinned after the drop = %+v, want a sprite", pinned)
	}
	if want := (sceneformat.SpriteRef{Atlas: "hero", Frame: "lunge", IgnorePivot: true}); *pinned.Sprite != want {
		t.Fatalf("pinned sprite after the drop = %+v, want %+v", *pinned.Sprite, want)
	}
	bo := ed.Built.Object("pinned")
	if bo == nil || bo.Sprite == nil {
		t.Fatal("pinned has no built sprite after the drop")
	}
	if bo.Sprite.OriginX != 0 || bo.Sprite.OriginY != 0 {
		t.Fatalf("pinned draws about (%v, %v) after the drop, want (0, 0)", bo.Sprite.OriginX, bo.Sprite.OriginY)
	}
}

// pivotSpriteCorners returns where the four corners of objectID's sprite frame draw.
func pivotSpriteCorners(t *testing.T, ed *editor.Editor, objectID string) [4]math2d.Vec2 {
	t.Helper()
	bo := ed.ActiveScene().Object(objectID)
	if bo == nil || bo.Sprite == nil {
		t.Fatalf("built sprite %q missing", objectID)
	}
	m := bo.Sprite.Transform()
	w, h := bo.Sprite.Frame.Width, bo.Sprite.Frame.Height
	return [4]math2d.Vec2{
		m.TransformPoint(math2d.Vec2{}),
		m.TransformPoint(math2d.Vec2{X: w}),
		m.TransformPoint(math2d.Vec2{X: w, Y: h}),
		m.TransformPoint(math2d.Vec2{Y: h}),
	}
}

func TestPivotDragFromAFramePivotKeepsTheSpriteStill(t *testing.T) {
	ed := newPivotEditor(t)
	ed.SelectObject("walker")
	if err := ed.ExecuteCommand(editor.CmdTogglePivotMode2D); err != nil {
		t.Fatalf("CmdTogglePivotMode2D: %v", err)
	}
	before := pivotSpriteCorners(t, ed, "walker")
	ox, oy := ed.WorldToCanvas(100, 100)
	if h := ed.BeginDrag2D(ox, oy); h != editor.Handle2DPivot {
		t.Fatalf("BeginDrag2D(origin) = %v, want Handle2DPivot", h)
	}
	ed.UpdateDrag2D(ox+4, oy-6, false)
	if !ed.EndDrag2D() {
		t.Fatal("EndDrag2D returned false")
	}
	walker, _, _ := ed.FindObject("walker")
	if (walker.OriginX == 0 && walker.OriginY == 0) || (walker.OriginX == 8 && walker.OriginY == 32) {
		t.Fatalf("origin after the drag = (%v, %v), want it moved off the frame pivot (8, 32)", walker.OriginX, walker.OriginY)
	}
	after := pivotSpriteCorners(t, ed, "walker")
	for i := range after {
		if d := after[i].Sub(before[i]); !(d.X*d.X+d.Y*d.Y <= 1e-6) {
			t.Fatalf("sprite corner %d moved from %v to %v", i, before[i], after[i])
		}
	}
}
