package sceneformat_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

type spriteShapeResolver struct {
	atlas *sprite.Atlas
}

func (r spriteShapeResolver) Atlas(name string) (*sprite.Atlas, error) { return r.atlas, nil }

func makeTestSpriteAtlas() *sprite.Atlas {
	return &sprite.Atlas{
		Image: core.ImageSource{URI: "asset:hero.png"},
		Frames: map[string]sprite.Frame{
			// Idle frame: narrow centered box [6..10] x [0..16], origin (8, 16) -> local X in [-2, 2], Y in [-16, 0].
			"idle": {
				Name:   "idle",
				W:      16,
				H:      16,
				Width:  16,
				Height: 16,
				PivotX: 8,
				PivotY: 16,
				Shapes: [][]math2d.Vec2{
					{{X: 6, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 16}, {X: 6, Y: 16}},
				},
				Points: map[string]math2d.Vec2{
					"muzzle": {X: 14, Y: 6},
				},
			},
			// Attack frame: concave L-shape split into 2 convex parts:
			// vertical body [4..10] x [0..16], plus sword blade protruding right [10..24] x [4..8].
			"attack": {
				Name:   "attack",
				W:      24,
				H:      16,
				Width:  24,
				Height: 16,
				PivotX: 8,
				PivotY: 16,
				Shapes: [][]math2d.Vec2{
					{{X: 4, Y: 0}, {X: 10, Y: 0}, {X: 10, Y: 16}, {X: 4, Y: 16}},
					{{X: 10, Y: 4}, {X: 24, Y: 4}, {X: 24, Y: 8}, {X: 10, Y: 8}},
				},
			},
		},
	}
}

func TestCollider2DSpriteShapeFollowsFrameFlipScaleAndRotation(t *testing.T) {
	atlas := makeTestSpriteAtlas()
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "actors",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{
						ID:      "hero",
						X:       100,
						Y:       100,
						OriginX: 8,
						OriginY: 16,
						Sprite:  &sceneformat.SpriteRef{Atlas: "hero", Frame: "idle"},
						Components: map[string]any{
							"collider2d": map[string]any{
								"version": 1,
								"shape":   "sprite",
							},
						},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, spriteShapeResolver{atlas: atlas})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}

	// Idle frame: local X [-2..2], Y [-16..0] around (100, 100) => world [98..102] x [84..100].
	if hits := ps.World2D.QueryPoint(100, 92); len(hits) != 1 || hits[0].Tag != "hero" {
		t.Fatalf("idle center query = %v, want hero", hits)
	}
	if hits := ps.World2D.QueryPoint(112, 90); len(hits) != 0 {
		t.Fatalf("idle should not cover sword reach (112, 90), got %v", hits)
	}

	// Swap to concave L-shape attack frame (2 convex parts): sword reaches X in [102..116], Y in [88..92].
	hero := built.Objects["hero"]
	hero.Sprite.Frame = atlas.Frames["attack"]
	ps.Step(16 * time.Millisecond)

	if hits := ps.World2D.QueryPoint(112, 90); len(hits) != 1 || hits[0].Tag != "hero" {
		t.Fatalf("attack sword tip (112, 90) should hit hero, got %v", hits)
	}
	// Concave cutout below the sword blade (112, 98) must NOT hit!
	if hits := ps.World2D.QueryPoint(112, 98); len(hits) != 0 {
		t.Fatalf("attack concave cutout (112, 98) should not hit, got %v", hits)
	}

	// FlipX mirrors the 24px frame around origin (8, 16):
	// Blade X [10..24] flips to [0..14] in untrimmed box -> local [-8..6] -> world [92..106] at Y [88..92].
	// Wait: body [4..10] flips to [14..20] -> local [6..12] -> world [106..112].
	// Check: x=24 -> 24-24=0 -> 0-8=-8 -> 92; x=10 -> 24-10=14 -> 14-8=6 -> 106.
	hero.Sprite.FlipX = true
	ps.SyncSpriteColliders()
	if hits := ps.World2D.QueryPoint(94, 90); len(hits) != 1 || hits[0].Tag != "hero" {
		t.Fatalf("FlipX sword tip (94, 90) should hit hero, got %v", hits)
	}
	if hits := ps.World2D.QueryPoint(115, 90); len(hits) != 0 {
		t.Fatalf("FlipX old sword reach (115, 90) should not hit, got %v", hits)
	}

	// Scale 2x doubles the reach (unflipped): idle box [98..102] becomes [96..104] x [68..100].
	hero.Sprite.FlipX = false
	hero.Sprite.Frame = atlas.Frames["idle"]
	hero.Sprite.ScaleX = 2
	hero.Sprite.ScaleY = 2
	ps.SyncSpriteColliders()
	if hits := ps.World2D.QueryPoint(100, 72); len(hits) != 1 {
		t.Fatalf("2x scaled idle should reach (100, 72), got %v", hits)
	}

	// Rotate 90 degrees CW (at 1x): idle Y [-16..0] rotates to +X [0..16] -> world [100..116] x [98..102].
	hero.Sprite.ScaleX = 1
	hero.Sprite.ScaleY = 1
	hero.Sprite.Rotation = float32(math.Pi / 2)
	ps.SyncSpriteColliders()
	if hits := ps.World2D.QueryPoint(112, 100); len(hits) != 1 {
		t.Fatalf("rotated idle should cover (112, 100), got %v", hits)
	}
	if hits := ps.World2D.QueryPoint(100, 88); len(hits) != 0 {
		t.Fatalf("rotated idle should no longer cover (100, 88), got %v", hits)
	}
}

func TestTrigger2DSpriteShapeDeduplicatesMultiPartEvents(t *testing.T) {
	atlas := makeTestSpriteAtlas()
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "actors",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{
						ID:      "slash",
						X:       100,
						Y:       100,
						OriginX: 8,
						OriginY: 16,
						Sprite:  &sceneformat.SpriteRef{Atlas: "hero", Frame: "attack"},
						Components: map[string]any{
							"trigger2d": map[string]any{
								"version": 1,
								"shape":   "sprite",
							},
						},
					},
					{
						ID: "target",
						X:  102,
						Y:  90,
						Components: map[string]any{
							"collider2d": map[string]any{
								"version": 1,
								"shape":   "box",
								"width":   8.0,
								"height":  8.0,
							},
						},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, spriteShapeResolver{atlas: atlas})
	if err != nil {
		t.Fatal(err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Target at (102, 90) overlaps BOTH convex parts of the attack L-shape simultaneously,
	// yet TriggerEnter and TriggerStay must each fire only once per step.
	ps.Step(16 * time.Millisecond)
	evs := ps.TriggerEvents()
	if len(evs) != 1 || evs[0].Kind != sceneformat.TriggerEnter || evs[0].BodyID != "target" {
		t.Fatalf("step 1 events = %+v, want single TriggerEnter for target", evs)
	}

	ps.Step(16 * time.Millisecond)
	evs = ps.TriggerEvents()
	if len(evs) != 1 || evs[0].Kind != sceneformat.TriggerStay {
		t.Fatalf("step 2 events = %+v, want single TriggerStay", evs)
	}

	// Swap back to idle frame (narrower, no longer overlaps moved target):
	ps.Bodies2D["target"].Shape = physics.BoxShape(physics.Box{X: 110, Y: 88, W: 6, H: 6})
	ps.Step(16 * time.Millisecond) // still overlapping blade
	built.Objects["slash"].Sprite.Frame = atlas.Frames["idle"]
	ps.Step(16 * time.Millisecond) // frame swap removes blade -> TriggerExit!
	evs = ps.TriggerEvents()
	if len(evs) != 1 || evs[0].Kind != sceneformat.TriggerExit {
		t.Fatalf("after frame swap events = %+v, want TriggerExit", evs)
	}
}

func TestCollider2DSpriteShapeRequiresSprite(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "actors",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "bare",
						Components: map[string]any{
							"collider2d": map[string]any{
								"version": 1,
								"shape":   "sprite",
							},
						},
					},
				},
			},
		},
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = sceneformat.BuildPhysics(built, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "requires a sprite") {
		t.Fatalf("err = %v, want requires a sprite", err)
	}
}

// lSpriteAtlas returns an atlas whose frame "l" is an L in two convex pieces: a 60x10 bar along the top and a 10x30 leg hanging from its right end, leaving a 50x30 notch under the bar.
func lSpriteAtlas() *sprite.Atlas {
	return &sprite.Atlas{
		Image: core.ImageSource{URI: "asset:l.png"},
		Frames: map[string]sprite.Frame{
			"l": {
				Name:   "l",
				W:      60,
				H:      40,
				Width:  60,
				Height: 40,
				Shapes: [][]math2d.Vec2{
					{{X: 0, Y: 0}, {X: 60, Y: 0}, {X: 60, Y: 10}, {X: 0, Y: 10}},
					{{X: 50, Y: 10}, {X: 60, Y: 10}, {X: 60, Y: 40}, {X: 50, Y: 40}},
				},
			},
		},
	}
}

func TestBody2DDynamicSpriteRestsOnPegInsideNotch(t *testing.T) {
	box := func(id string, x, y, w, h float32) sceneformat.ObjectDoc {
		return sceneformat.ObjectDoc{ID: id, X: x, Y: y, Components: map[string]any{
			"collider2d": map[string]any{"version": 1, "shape": "box", "width": float64(w), "height": float64(h)},
		}}
	}
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name:  "actors",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{
				box("floor", 150, 210, 400, 20),
				box("peg", 115, 185, 10, 30),
				{
					ID:     "l",
					X:      100,
					Y:      155,
					Sprite: &sceneformat.SpriteRef{Atlas: "l", Frame: "l"},
					Components: map[string]any{
						"collider2d": map[string]any{"version": 1, "shape": "sprite"},
						"body2d":     map[string]any{"version": 1, "kind": "dynamic", "mass": 1.0},
					},
				},
			},
		}},
	}
	built, err := sceneformat.Build(doc, spriteShapeResolver{atlas: lSpriteAtlas()})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, &sceneformat.PhysicsSettings{HasGravity2D: true, Gravity2D: math2d.Vec2{Y: 600}}, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	peg := ps.RigidBodies2D["peg"].WorldShape().Bounds()
	if peg != (physics.Box{X: 110, Y: 170, W: 10, H: 30}) {
		t.Fatalf("peg bounds = %+v, want x 110..120, y 170..200", peg)
	}
	l := ps.RigidBodies2D["l"]
	if l.Shape.Kind != physics.ShapeCompound {
		t.Fatalf("dynamic sprite body shape kind = %v, want a compound of its pieces", l.Shape.Kind)
	}
	for range 180 {
		ps.Step(time.Second / 60)
	}
	// Only the L's exact outline rests level, its bar on the peg's top at y 170 and its leg on the floor at y 200; its hull's slanted edge across the notch would land on the peg's corner and tip it.
	b := l.WorldShape().Bounds()
	if !(math.Abs(float64(b.Y)-160) <= 0.5) || !(math.Abs(float64(b.Y+b.H)-200) <= 0.5) || !(math.Abs(float64(l.Angle)) <= 0.01) {
		t.Fatalf("L bounds %+v angle %v, want resting level between y 160 and 200", b, l.Angle)
	}
	if !(b.X <= peg.X) || !(b.X+50 >= peg.X+peg.W) {
		t.Fatalf("L bounds %+v do not hold the peg %+v inside the notch", b, peg)
	}
}

func TestCollider2DSpriteShapeRefusesUnusableFrameShape(t *testing.T) {
	nine := make([]math2d.Vec2, 9)
	for i := range nine {
		a := 2 * math.Pi * float64(i) / 9
		nine[i] = math2d.Vec2{X: float32(8 + 6*math.Cos(a)), Y: float32(8 + 6*math.Sin(a))}
	}
	square := []math2d.Vec2{{X: 0, Y: 0}, {X: 16, Y: 0}, {X: 16, Y: 16}, {X: 0, Y: 16}}
	for _, tc := range []struct {
		name    string
		shapes  [][]math2d.Vec2
		kind    string
		want    string
		flatten bool
	}{
		{"nine vertices on a dynamic body", [][]math2d.Vec2{nine}, "dynamic", `frame "bad" shape 0 has 9 vertices, more than 8`, false},
		{"concave on a static body", [][]math2d.Vec2{square, {{X: 0, Y: 0}, {X: 16, Y: 0}, {X: 8, Y: 4}, {X: 16, Y: 16}, {X: 0, Y: 16}}}, "static", `frame "bad" shape 1 is concave at vertex 2`, false},
		{"flattened by scale", [][]math2d.Vec2{square}, "static", `frame "bad" shape 0 has no area at the sprite's scale`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			atlas := &sprite.Atlas{
				Image:  core.ImageSource{URI: "asset:bad.png"},
				Frames: map[string]sprite.Frame{"bad": {Name: "bad", W: 16, H: 16, Width: 16, Height: 16, Shapes: tc.shapes}},
			}
			obj := sceneformat.ObjectDoc{
				ID:     "bad",
				Sprite: &sceneformat.SpriteRef{Atlas: "bad", Frame: "bad"},
				Components: map[string]any{
					"collider2d": map[string]any{"version": 1, "shape": "sprite"},
					"body2d":     map[string]any{"version": 1, "kind": tc.kind},
				},
			}
			doc := &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "actors", Space: sceneformat.SpaceWorld, Objects: []sceneformat.ObjectDoc{obj}}}}
			built, err := sceneformat.Build(doc, spriteShapeResolver{atlas: atlas})
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			if tc.flatten {
				built.Objects["bad"].Sprite.ScaleY = 1e-9
			}
			_, err = sceneformat.BuildPhysics(built, nil, nil)
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) || ce.Object != "bad" || ce.Field != "shape" || !strings.Contains(ce.Msg, tc.want) {
				t.Fatalf("BuildPhysics err = %v, want a ComponentError on bad's shape containing %q", err, tc.want)
			}
		})
	}
}

func TestSpriteShapeVertexCapMatchesPhysics(t *testing.T) {
	if sprite.MaxShapeVertices != physics.MaxPolygonVertices {
		t.Fatalf("sprite.MaxShapeVertices = %d, physics.MaxPolygonVertices = %d; a frame shape must fit one polygon", sprite.MaxShapeVertices, physics.MaxPolygonVertices)
	}
}
