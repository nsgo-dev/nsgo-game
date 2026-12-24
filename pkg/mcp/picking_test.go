//go:build !release

package mcp_test

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestSortPickHits(t *testing.T) {
	h := []mcp.PickHit{
		{Ref: "far", Distance: 2},
		{Ref: "near_a", Distance: 1},
		{Ref: "near_b", Distance: 1},
	}
	mcp.SortPickHits(h)
	if h[0].Ref != "near_a" || h[1].Ref != "near_b" || h[2].Ref != "far" {
		t.Fatalf("SortPickHits = %+v, want [near_a, near_b, far]", h)
	}
}

func callJSONTool[T any](t *testing.T, b *mcp.Bridge, name string, args map[string]any) T {
	t.Helper()
	var raw json.RawMessage
	if args != nil {
		data, err := json.Marshal(args)
		if err != nil {
			t.Fatalf("marshal args: %v", err)
		}
		raw = data
	}
	out, err := b.CallTool(context.Background(), name, raw)
	if err != nil {
		t.Fatalf("CallTool(%s): %v", name, err)
	}
	var dst T
	if err := json.Unmarshal(out, &dst); err != nil {
		t.Fatalf("unmarshal %s result %s: %v", name, string(out), err)
	}
	return dst
}

// TestEntityAtLetterboxedViewport verifies game_entity_at through a letterboxed
// ModeFit viewport (320x180 virtual inside an 800x600 window, producing 75pt top
// and bottom letterbox bars and 2.5x uniform scale) for:
//   - letterbox bar rejection (in_viewport=false, zero hits)
//   - a world-space sprite layer
//   - a 2D physics body and physics trigger
//   - a screen-space HUD layer (unaffected by 2D camera pan)
//   - a 3D object picked through scene3d.Pick / scene3d.PickAll
//   - overlapping hits ordering with all=false vs all=true
func TestEntityAtLetterboxedViewport(t *testing.T) {
	w := entities.NewWorld()
	spriteEnt := w.Spawn()
	entities.Set(w, spriteEnt, sceneformat.ObjectRef{ID: "hero_sprite", Layer: "actors"})
	bodyEnt := w.Spawn()
	entities.Set(w, bodyEnt, sceneformat.ObjectRef{ID: "crate_body", Layer: "physics"})
	triggerEnt := w.Spawn()
	entities.Set(w, triggerEnt, sceneformat.ObjectRef{ID: "goal_zone", Layer: "triggers"})
	hudEnt := w.Spawn()
	entities.Set(w, hudEnt, sceneformat.ObjectRef{ID: "pause_btn", Layer: "hud"})
	box3DNearEnt := w.Spawn()
	entities.Set(w, box3DNearEnt, sceneformat.ObjectRef{ID: "pillar_near", Layer: "world3d"})
	box3DFarEnt := w.Spawn()
	entities.Set(w, box3DFarEnt, sceneformat.ObjectRef{ID: "pillar_far", Layer: "world3d"})

	// 2D camera panned to world (500, 300) on a 320x180 virtual viewport.
	cam2D := &tilemap.Camera{X: 500, Y: 300, Zoom: 1, Width: 320, Height: 180}
	sc2D := scene.NewScene(cam2D)

	// World-space sprite centered at world (500, 300) -> virtual (160, 90) -> window (400, 300).
	actorsLayer := scene.NewLayer("actors", scene.SpaceWorld, 10)
	sp := sprite.NewSprite(sprite.Frame{Name: "hero", W: 32, H: 32, Width: 32, Height: 32})
	sp.X, sp.Y = 500, 300
	sp.OriginX, sp.OriginY = 16, 16
	batch := &sprite.Batch{Sprites: []*sprite.Sprite{&sp}}
	actorsLayer.AddBatch(batch)
	sc2D.AddLayer(actorsLayer)

	// Screen-space HUD drawable at virtual top-left (20..60, 10..40) -> window (50..150, 100..175).
	hudLayer := scene.NewLayer("hud", scene.SpaceScreen, 100)
	hudDrawable := scene.NewDrawable(nil)
	hudDrawable.Hit = scene.RectHit(core.Bounds{
		Origin: core.Point{X: 20, Y: 10},
		Size:   core.Size{Width: 40, Height: 30},
	})
	hudLayer.AddDrawable(hudDrawable)
	sc2D.AddLayer(hudLayer)

	// 2D physics world:
	// - crate body overlapping world (500, 300) AND extending to (540, 300) (outside sprite bounds)
	// - trigger overlapping world (540, 300)
	pw := &physics.World{}
	body := physics.NewBoxBody(490, 290, 60, 20)
	body.Tag = "crate_body"
	body.UserData = bodyEnt
	pw.Add(body)

	tr := &physics.Trigger{
		Tag:      "goal_zone",
		Shape:    physics.BoxShape(physics.Box{X: 530, Y: 290, W: 20, H: 20}),
		UserData: triggerEnt,
	}
	pw.AddTrigger(tr)

	// 3D scene with two overlapping boxes along -Z at the center of the viewport
	// and a third box off to the right (+X) where no 2D object sits.
	sc3D := scene3d.NewScene()
	cam3D := scene3d.NewPerspectiveCamera(
		math3d.Vec3{X: 0, Y: 0, Z: 10},
		math3d.DegToRad(60),
		320.0/180.0,
		0.1,
		100,
	)

	nearNode := scene3d.NewNode("pillar_near")
	nearNode.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: 2})
	nearNode.SetLocalBounds(math3d.AABB{
		Min: math3d.Vec3{X: -1, Y: -1, Z: -1},
		Max: math3d.Vec3{X: 1, Y: 1, Z: 1},
	})
	nearNode.UserData = box3DNearEnt
	if err := sc3D.Add(nearNode); err != nil {
		t.Fatal(err)
	}

	farNode := scene3d.NewNode("pillar_far")
	farNode.SetPosition(math3d.Vec3{X: 0, Y: 0, Z: -4})
	farNode.SetLocalBounds(math3d.AABB{
		Min: math3d.Vec3{X: -1, Y: -1, Z: -1},
		Max: math3d.Vec3{X: 1, Y: 1, Z: 1},
	})
	farNode.UserData = box3DFarEnt
	if err := sc3D.Add(farNode); err != nil {
		t.Fatal(err)
	}

	// Letterboxed viewport: 320x180 fitted in 800x600 -> scale 2.5, rect (0, 75, 800, 450).
	vp := screen.Viewport{Width: 320, Height: 180, Mode: screen.ModeFit}
	winSize := core.Size{Width: 800, Height: 600}

	bridge := mcp.New(mcp.Config{
		Scene:        sc2D,
		World:        w,
		Physics:      pw,
		Viewport:     &vp,
		ViewSizeFunc: func() core.Size { return winSize },
		CameraFunc:   func() *tilemap.Camera { return cam2D },
		Scene3DFunc:  func() *scene3d.Scene { return sc3D },
		Camera3DFunc: func() *scene3d.Camera { return cam3D },
		SpriteEntity: func(s *sprite.Sprite) entities.Entity {
			if s == &sp {
				return spriteEnt
			}
			return entities.Zero
		},
		DrawableEntity: func(d *scene.Drawable) entities.Entity {
			if d == hudDrawable {
				return hudEnt
			}
			return entities.Zero
		},
	})

	// 1. Clicking inside the top letterbox bar (y=20 < 75) returns in_viewport=false and no hits.
	barRes := callJSONTool[mcp.EntityAtResult](t, bridge, mcp.ToolEntityAt, map[string]any{
		"x": 400, "y": 20, "all": true,
	})
	if barRes.InViewport {
		t.Fatalf("letterbox click InViewport = true, want false: %+v", barRes)
	}
	if len(barRes.Hits) != 0 || barRes.Hit != nil {
		t.Fatalf("letterbox click Hits = %+v, want empty", barRes.Hits)
	}

	// 2. Clicking the screen-space HUD button at virtual (40, 25) -> window (100, 75 + 25*2.5 = 137.5).
	hudRes := callJSONTool[mcp.EntityAtResult](t, bridge, mcp.ToolEntityAt, map[string]any{
		"x": 100, "y": 137.5,
	})
	if !hudRes.InViewport {
		t.Fatalf("HUD click InViewport = false, want true")
	}
	if !(math.Abs(float64(hudRes.GameX-40)) <= 1e-3) || !(math.Abs(float64(hudRes.GameY-25)) <= 1e-3) {
		t.Fatalf("HUD mapped game point = (%v, %v), want (40, 25)", hudRes.GameX, hudRes.GameY)
	}
	if hudRes.Hit == nil || hudRes.Hit.Ref != mcp.FormatEntityRef(hudEnt) || hudRes.Hit.ObjectRef != "pause_btn" || hudRes.Hit.Layer != "hud" || hudRes.Hit.Space != "screen" {
		t.Fatalf("HUD hit = %+v, want pause_btn on screen-space hud layer", hudRes.Hit)
	}

	// 3. Clicking the physics body + trigger region outside the sprite at world (540, 300)
	//    -> virtual (200, 90) -> window (500, 300).
	physRes := callJSONTool[mcp.EntityAtResult](t, bridge, mcp.ToolEntityAt, map[string]any{
		"x": 500, "y": 300, "all": true,
	})
	if len(physRes.Hits) < 2 {
		t.Fatalf("physics region hits = %+v, want body and trigger", physRes.Hits)
	}
	if physRes.Hits[0].Ref != mcp.FormatEntityRef(bodyEnt) || physRes.Hits[0].ObjectRef != "crate_body" || physRes.Hits[0].Kind != "physics_body" {
		t.Fatalf("first physics hit = %+v, want crate_body", physRes.Hits[0])
	}
	if physRes.Hits[1].Ref != mcp.FormatEntityRef(triggerEnt) || physRes.Hits[1].ObjectRef != "goal_zone" || physRes.Hits[1].Kind != "physics_trigger" {
		t.Fatalf("second physics hit = %+v, want goal_zone", physRes.Hits[1])
	}

	// 4. Clicking viewport center (400, 300) -> virtual (160, 90) -> world (500, 300)
	//    Overlaps: sprite (actors) -> physics body (physics) -> 3D near pillar -> 3D far pillar.
	centerTop := callJSONTool[mcp.EntityAtResult](t, bridge, mcp.ToolEntityAt, map[string]any{
		"x": 400, "y": 300,
	})
	if len(centerTop.Hits) != 1 || centerTop.Hit == nil {
		t.Fatalf("all=false returned %d hits, want 1", len(centerTop.Hits))
	}
	if centerTop.Hit.Ref != mcp.FormatEntityRef(spriteEnt) || centerTop.Hit.ObjectRef != "hero_sprite" || centerTop.Hit.Layer != "actors" {
		t.Fatalf("center top hit = %+v, want hero_sprite on actors", centerTop.Hit)
	}

	centerAll := callJSONTool[mcp.EntityAtResult](t, bridge, mcp.ToolEntityAt, map[string]any{
		"x": 400, "y": 300, "all": true,
	})
	wantOrder := []string{"hero_sprite", "crate_body", "pillar_near", "pillar_far"}
	if len(centerAll.Hits) != len(wantOrder) {
		t.Fatalf("center all hits = %+v (len %d), want %v", centerAll.Hits, len(centerAll.Hits), wantOrder)
	}
	for i, wantObj := range wantOrder {
		if centerAll.Hits[i].ObjectRef != wantObj {
			t.Fatalf("centerAll.Hits[%d].ObjectRef = %q, want %q (all=%+v)", i, centerAll.Hits[i].ObjectRef, wantObj, centerAll.Hits)
		}
	}
	if !(centerAll.Hits[2].Distance > 0) || !(centerAll.Hits[3].Distance > centerAll.Hits[2].Distance) {
		t.Fatalf("3D hit distances = (%v, %v), want 0 < near < far", centerAll.Hits[2].Distance, centerAll.Hits[3].Distance)
	}

	// 5. Pure 3D pick through the same letterboxed viewport (hide 2D actors & move physics away).
	actorsLayer.Visible = false
	body.Translate(1000, 0)
	only3D := callJSONTool[mcp.EntityAtResult](t, bridge, mcp.ToolEntityAt, map[string]any{
		"x": 400, "y": 300,
	})
	if only3D.Hit == nil || only3D.Hit.Ref != mcp.FormatEntityRef(box3DNearEnt) || only3D.Hit.ObjectRef != "pillar_near" || only3D.Hit.Kind != "node3d" {
		t.Fatalf("3D pick = %+v, want pillar_near", only3D.Hit)
	}
	if !(math.Abs(float64(only3D.Hit.Distance-7.0)) <= 0.05) {
		t.Fatalf("3D hit distance = %v, want ~7.0 (camera z=10 to near face z=3)", only3D.Hit.Distance)
	}

	// 6. Unknown argument field is refused.
	if _, err := bridge.CallTool(context.Background(), mcp.ToolEntityAt, json.RawMessage(`{"x":10,"y":10,"bogus":true}`)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unknown field error = %v, want unknown field refusal", err)
	}
}
