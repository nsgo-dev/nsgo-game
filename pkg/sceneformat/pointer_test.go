package sceneformat_test

import (
	"image"
	"image/color"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func makePointerTestAtlas() *sprite.Atlas {
	// 64x32 RGBA atlas:
	//   "box": 20x20 solid opaque at (0, 0)
	//   "shaped": 32x32 opaque at (20, 0) with a right-triangle Frame.Shapes
	//   "alpha_gem": 16x16 untrimmed, trimmed 6x8 at Offset(4, 3), source (52, 0),
	//                left half (x 0..2, y 0..3) opaque (255), right half semi (100), bottom transparent (0).
	img := image.NewRGBA(image.Rect(0, 0, 64, 32))
	for y := 0; y < 20; y++ {
		for x := 0; x < 20; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	for y := 0; y < 32; y++ {
		for x := 20; x < 52; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	for y := 0; y < 8; y++ {
		for x := 0; x < 6; x++ {
			var a uint8
			switch {
			case y < 4 && x < 3:
				a = 255
			case y < 4 && x >= 3:
				a = 100
			default:
				a = 0
			}
			img.SetRGBA(52+x, y, color.RGBA{R: a, G: 0, B: 0, A: a})
		}
	}
	return &sprite.Atlas{
		Image: core.ImageSource{Pixels: img},
		Frames: map[string]sprite.Frame{
			"box": {
				Name:   "box",
				X:      0,
				Y:      0,
				W:      20,
				H:      20,
				Width:  20,
				Height: 20,
			},
			"shaped": {
				Name:   "shaped",
				X:      20,
				Y:      0,
				W:      32,
				H:      32,
				Width:  32,
				Height: 32,
				Shapes: [][]math2d.Vec2{{
					{X: 0, Y: 0},
					{X: 16, Y: 0},
					{X: 0, Y: 32},
				}},
			},
			"flipped_frame": {
				Name:    "flipped_frame",
				X:       52,
				Y:       0,
				W:       6,
				H:       8,
				OffsetX: 4,
				OffsetY: 3,
				Width:   16,
				Height:  16,
				FlipX:   true,
			},
			"alpha_gem": {
				Name:    "alpha_gem",
				X:       52,
				Y:       0,
				W:       6,
				H:       8,
				OffsetX: 4,
				OffsetY: 3,
				Width:   16,
				Height:  16,
			},
		},
	}
}

func TestBuiltSceneHitTestPolygonLineShapesAlphaFlipsAndRepeat(t *testing.T) {
	atlas := makePointerTestAtlas()
	res := sceneformat.AtlasMap{"main": atlas}

	// 1. Concave U-shaped polygon2d, inverted polygon2d, open & closed line2d, shaped sprite, flipped sprite, alpha sprite.
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  400,
		VirtualHeight: 300,
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceScreen,
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "u_poly",
					X:  10,
					Y:  10,
					Components: map[string]any{
						sceneformat.Polygon2DComponentName: map[string]any{
							"version": 1,
							// U-shape: outer 60x60 with a 20x40 notch cut from top-middle (20..40, 0..40).
							"points": [][]float32{
								{0, 0}, {20, 0}, {20, 40}, {40, 40}, {40, 0}, {60, 0}, {60, 60}, {0, 60},
							},
						},
					},
				},
				{
					ID: "open_line",
					X:  100,
					Y:  20,
					Components: map[string]any{
						sceneformat.Line2DComponentName: map[string]any{
							"version": 1,
							// Includes consecutive duplicate point to verify zero-length segment handling.
							"points":   [][]float32{{0, 0}, {0, 0}, {50, 0}, {50, 40}},
							"width":    float32(10),
							"beginCap": "none",
							"endCap":   "round",
						},
					},
				},
				{
					ID: "closed_line",
					X:  200,
					Y:  20,
					Components: map[string]any{
						sceneformat.Line2DComponentName: map[string]any{
							"version": 1,
							"points":  [][]float32{{0, 0}, {40, 0}, {20, 40}},
							"width":   float32(6),
							"closed":  true,
						},
					},
				},
				{
					ID:      "shaped_sprite",
					X:       20,
					Y:       120,
					OriginX: 4,
					OriginY: 0,
					FlipX:   true,
					Sprite:  &sceneformat.SpriteRef{Atlas: "main", Frame: "shaped"},
				},
				{
					ID:      "flipped_frame_sprite",
					X:       120,
					Y:       120,
					OriginX: 4,
					OriginY: 2,
					Sprite:  &sceneformat.SpriteRef{Atlas: "main", Frame: "flipped_frame"},
				},
				{
					ID:     "alpha_sprite",
					X:      200,
					Y:      120,
					Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "alpha_gem"},
				},
			},
		}},
	}

	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Concave U-polygon at (10, 10):
	if hit := built.HitTest(20, 20); hit == nil || hit.ID != "u_poly" {
		t.Fatalf("left arm hit = %v, want u_poly", hit)
	}
	if hit := built.HitTest(60, 20); hit == nil || hit.ID != "u_poly" {
		t.Fatalf("right arm hit = %v, want u_poly", hit)
	}
	if hit := built.HitTest(40, 60); hit == nil || hit.ID != "u_poly" {
		t.Fatalf("base hit = %v, want u_poly", hit)
	}
	if hit := built.HitTest(40, 25); hit != nil {
		t.Fatalf("concave notch should miss, got %v", hit.ID)
	}

	// Inverted polygon hole test on u_poly:
	uPoly := built.Object("u_poly").Polygon
	uPoly.Invert = true
	uPoly.InvertBorder = 20
	if hit := built.HitTest(5, 5); hit == nil || hit.ID != "u_poly" {
		t.Fatalf("inverted polygon border should hit u_poly, got %v", hit)
	}
	if hit := built.HitTest(20, 20); hit != nil {
		t.Fatalf("inverted polygon interior hole should miss, got %v", hit.ID)
	}
	uPoly.Invert = false

	// Open line2d at (100, 20), width 10 (halfW = 5), segments (0,0)->(50,0)->(50,40), beginCap=none, endCap=round:
	if hit := built.HitTest(125, 24); hit == nil || hit.ID != "open_line" {
		t.Fatalf("within open line width hit = %v, want open_line", hit)
	}
	if hit := built.HitTest(125, 26); hit != nil {
		t.Fatalf("outside open line width should miss, got %v", hit.ID)
	}
	if hit := built.HitTest(98, 20); hit != nil {
		t.Fatalf("past flat beginCap should miss, got %v", hit.ID)
	}
	if hit := built.HitTest(150, 63); hit == nil || hit.ID != "open_line" {
		t.Fatalf("within round endCap should hit open_line, got %v", hit)
	}

	// Closed line2d triangle at (200, 20): vertices (200,20), (240,20), (220,60).
	// Midpoint of closing edge (220,60)->(200,20) is (210, 40): must hit!
	if hit := built.HitTest(210, 40); hit == nil || hit.ID != "closed_line" {
		t.Fatalf("closed edge midpoint hit = %v, want closed_line", hit)
	}
	// Hollow center (220, 35) is >3px away from all edges: must miss!
	if hit := built.HitTest(220, 35); hit != nil {
		t.Fatalf("closed line hollow center should miss, got %v", hit.ID)
	}

	// Flipped Sprite with Frame.Shapes around non-centered origin (4, 0) at (20, 120):
	// Box spans X [16..48], Y [120..152]. Because Sprite.FlipX is true, stored u=0 maps to X=48, stored u=32 maps to X=16.
	// Stored triangle is (0,0)-(16,0)-(0,32) -> flipped sits on RIGHT side (X 32..48 near top)!
	if hit := built.HitTest(44, 124); hit == nil || hit.ID != "shaped_sprite" {
		t.Fatalf("flipped Frame.Shapes right-side hit = %v, want shaped_sprite", hit)
	}
	if hit := built.HitTest(20, 124); hit != nil {
		t.Fatalf("flipped Frame.Shapes unmirrored side should miss, got %v", hit.ID)
	}
	// HitBounds overrides Frame.Shapes back to untrimmed rect.
	built.Object("shaped_sprite").HitMode = sceneformat.HitBounds
	if hit := built.HitTest(20, 124); hit == nil || hit.ID != "shaped_sprite" {
		t.Fatalf("HitBounds override should hit rect corner, got %v", hit)
	}

	// Frame.FlipX around non-centered origin (4, 2) at (120, 120):
	// ox = 16 - 4 = 12, fx = -1, tx = 16 -> Sprite.Transform Tx = 120 + (16 - 12) = 124.
	// Untrimmed box spans X [108..124], Y [118..134]! (Old code erroneously tested [116..132]!)
	if hit := built.HitTest(110, 125); hit == nil || hit.ID != "flipped_frame_sprite" {
		t.Fatalf("Frame.FlipX shifted box hit = %v, want flipped_frame_sprite", hit)
	}
	if hit := built.HitTest(128, 125); hit != nil {
		t.Fatalf("Frame.FlipX outside shifted box should miss, got %v", hit.ID)
	}

	// Alpha-threshold picking on alpha_sprite at (200, 120):
	// Opaque [204..207) x [123..127), semi [207..210) x [123..127), transparent [204..210) x [127..131), padding outside.
	alphaObj := built.Object("alpha_sprite")
	alphaObj.AlphaHitThreshold = 128
	if hit := built.HitTest(205.5, 124.5); hit == nil || hit.ID != "alpha_sprite" {
		t.Fatalf("alpha opaque pixel hit = %v, want alpha_sprite", hit)
	}
	if hit := built.HitTest(208.5, 124.5); hit != nil {
		t.Fatalf("alpha semi-transparent pixel should miss at threshold 128, got %v", hit.ID)
	}
	if hit := built.HitTest(201, 121); hit != nil {
		t.Fatalf("alpha trimmed padding should miss, got %v", hit.ID)
	}

	// RepeatX / RepeatY layer picking across repeated copies!
	zoom := float32(1)
	repDoc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  300,
		VirtualHeight: 240,
		Camera:        &sceneformat.CameraDoc{X: 150, Y: 120, Zoom: &zoom},
		Layers: []sceneformat.LayerDoc{{
			Name:         "tiles",
			Space:        sceneformat.SpaceWorld,
			RepeatX:      true,
			RepeatY:      true,
			RepeatWidth:  100,
			RepeatHeight: 80,
			Objects: []sceneformat.ObjectDoc{{
				ID:     "tile_btn",
				X:      10,
				Y:      10,
				Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"}, // 20x20 at (10..30, 10..30)
			}},
		}},
	}
	repBuilt, err := sceneformat.Build(repDoc, res)
	if err != nil {
		t.Fatalf("Build repeat scene: %v", err)
	}
	// Camera (150, 120) with 300x240 viewport maps world (x, y) directly to view (x, y).
	for _, pt := range [][2]float32{
		{20, 20},   // copy (0, 0)
		{120, 20},  // copy (1, 0)
		{220, 100}, // copy (2, 1)
		{120, 180}, // copy (1, 2)
	} {
		if hit := repBuilt.HitTest(pt[0], pt[1]); hit == nil || hit.ID != "tile_btn" {
			t.Fatalf("repeat HitTest(%v, %v) = %v, want tile_btn", pt[0], pt[1], hit)
		}
	}
	// Gap between copies must miss.
	if hit := repBuilt.HitTest(70, 50); hit != nil {
		t.Fatalf("repeat gap HitTest(70, 50) = %v, want nil", hit.ID)
	}

	// Non-finite coordinates and cyclic children/parent references must never panic or loop forever.
	if hit := built.HitTest(float32(math.NaN()), 20); hit != nil {
		t.Fatalf("NaN HitTest = %v, want nil", hit)
	}
	aObj := built.Object("u_poly")
	bObj := built.Object("alpha_sprite")
	aObj.Children = append(aObj.Children, bObj)
	bObj.Children = append(bObj.Children, aObj)
	aObj.Parent = bObj
	bObj.Parent = aObj
	_ = built.HitTestAll(20, 20)
	_ = built.PointerDispatcher().DispatchMove(1, core.Point{X: 20, Y: 20}, core.Modifiers{})
}

func TestBuiltScenePointerDispatcherHierarchyCaptureBubbleHoverCursorAndDrag(t *testing.T) {
	atlas := makePointerTestAtlas()
	res := sceneformat.AtlasMap{"main": atlas}

	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  300,
		VirtualHeight: 200,
		Layers: []sceneformat.LayerDoc{{
			Name:  "ui",
			Space: sceneformat.SpaceScreen,
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "grandparent",
					X:  10,
					Y:  10,
					Children: []sceneformat.ObjectDoc{{
						ID: "parent",
						X:  10,
						Y:  10,
						Children: []sceneformat.ObjectDoc{
							{
								ID:     "child1",
								X:      0,
								Y:      0,
								Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"}, // view (20..40, 20..40)
							},
							{
								ID:     "child2",
								X:      30,
								Y:      0,
								Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"}, // view (50..70, 20..40)
							},
						},
					}},
				},
				{
					ID: "other_root",
					X:  100,
					Y:  20,
					Children: []sceneformat.ObjectDoc{{
						ID:     "other_child",
						X:      0,
						Y:      0,
						Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"}, // view (100..120, 20..40)
					}},
				},
				{
					// EventNone foreground blocker overlapping child1 (higher Z).
					ID:     "blocker_none",
					X:      20,
					Y:      20,
					Z:      50,
					Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"},
				},
				{
					// EventPassive container with an interactive child inside it.
					ID:     "passive_panel",
					X:      150,
					Y:      20,
					Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"}, // view (150..170, 20..40)
					Children: []sceneformat.ObjectDoc{{
						ID:     "passive_kid",
						X:      5,
						Y:      5,
						Z:      1,
						Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"}, // view (155..175, 25..45)
					}},
				},
			},
		}},
	}

	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	gp := built.Object("grandparent")
	par := built.Object("parent")
	c1 := built.Object("child1")
	c2 := built.Object("child2")
	otherRoot := built.Object("other_root")
	otherChild := built.Object("other_child")
	blocker := built.Object("blocker_none")
	passivePanel := built.Object("passive_panel")
	passiveKid := built.Object("passive_kid")

	blocker.EventMode = scene.EventNone
	passivePanel.EventMode = scene.EventPassive

	par.Cursor = core.CursorPointer
	c2.Cursor = core.CursorCrosshair
	otherChild.Cursor = core.CursorText

	d := built.PointerDispatcher()
	var log []string
	var stopWhere string
	var stopImm bool

	wire := func(name string, bo *sceneformat.BuiltObject) {
		bo.OnPointerCapture = func(ev *sceneformat.BuiltPointerEvent) {
			log = append(log, name+":cap:"+ev.Phase.String())
			if stopWhere == name+":cap" {
				ev.StopPropagation()
			}
		}
		bo.OnPointer = func(ev *sceneformat.BuiltPointerEvent) {
			if ev.Type == scene.PointerEnter || ev.Type == scene.PointerLeave {
				return
			}
			log = append(log, name+":on:"+ev.Phase.String())
			if stopWhere == name+":on" {
				if stopImm {
					ev.StopImmediatePropagation()
				} else {
					ev.StopPropagation()
				}
			}
		}
		bo.OnPointerDown = func(ev *sceneformat.BuiltPointerEvent) {
			log = append(log, name+":down:"+ev.Phase.String())
			if stopWhere == name+":down" {
				ev.StopPropagation()
			}
		}
		bo.OnPointerUp = func(ev *sceneformat.BuiltPointerEvent) {
			log = append(log, name+":up:"+ev.Phase.String())
		}
		bo.OnPointerMove = func(ev *sceneformat.BuiltPointerEvent) {
			log = append(log, name+":move:"+ev.Phase.String())
		}
		bo.OnPointerEnter = func(ev *sceneformat.BuiltPointerEvent) {
			log = append(log, name+":enter")
		}
		bo.OnPointerLeave = func(ev *sceneformat.BuiltPointerEvent) {
			log = append(log, name+":leave")
		}
		bo.OnPointerCancel = func(ev *sceneformat.BuiltPointerEvent) {
			log = append(log, name+":cancel:"+ev.Phase.String())
		}
		bo.OnWheel = func(ev *sceneformat.BuiltPointerEvent) {
			log = append(log, name+":wheel:"+ev.Phase.String())
		}
	}

	wire("gp", gp)
	wire("par", par)
	wire("c1", c1)
	wire("c2", c2)
	wire("otherRoot", otherRoot)
	wire("otherChild", otherChild)
	wire("blocker", blocker)
	wire("passivePanel", passivePanel)
	wire("passiveKid", passiveKid)

	// 1. Full capture -> target -> bubble along 3-level chain (passing through EventNone blocker_none).
	var c1Local, parLocal, gpLocal core.Point
	origGP := gp.OnPointerCapture
	gp.OnPointerCapture = func(ev *sceneformat.BuiltPointerEvent) {
		gpLocal = ev.LocalPos
		origGP(ev)
	}
	origPar := par.OnPointerCapture
	par.OnPointerCapture = func(ev *sceneformat.BuiltPointerEvent) {
		parLocal = ev.LocalPos
		origPar(ev)
	}
	origC1Down := c1.OnPointerDown
	c1.OnPointerDown = func(ev *sceneformat.BuiltPointerEvent) {
		c1Local = ev.LocalPos
		origC1Down(ev)
	}

	d.DispatchDown(1, core.Point{X: 25, Y: 27}, core.MouseButtonLeft, core.Modifiers{})
	wantFull := []string{
		"gp:enter", "par:enter", "c1:enter",
		"gp:cap:capture", "par:cap:capture",
		"c1:cap:target", "c1:on:target", "c1:down:target",
		"par:on:bubble", "par:down:bubble",
		"gp:on:bubble", "gp:down:bubble",
	}
	if !slices.Equal(log, wantFull) {
		t.Fatalf("3-level capture/target/bubble =\n  %v\nwant\n  %v", log, wantFull)
	}
	// Verify LocalPos updated per node: view (25, 27) -> gp(10,10)=(15,17), par(20,20)=(5,7), c1(20,20)=(5,7).
	if gpLocal != (core.Point{X: 15, Y: 17}) || parLocal != (core.Point{X: 5, Y: 7}) || c1Local != (core.Point{X: 5, Y: 7}) {
		t.Fatalf("per-node LocalPos = gp:%+v par:%+v c1:%+v", gpLocal, parLocal, c1Local)
	}
	// Cursor inherited from parent (CursorPointer).
	if got := d.Cursor(); got != core.CursorPointer {
		t.Fatalf("inherited Cursor() = %v, want CursorPointer", got)
	}

	// 2. StopPropagation in capture (on gp) stops par, c1, and bubble.
	log = log[:0]
	stopWhere = "gp:cap"
	d.DispatchDown(1, core.Point{X: 25, Y: 27}, core.MouseButtonLeft, core.Modifiers{})
	if !slices.Equal(log, []string{"gp:cap:capture"}) {
		t.Fatalf("stop in capture = %v, want [gp:cap:capture]", log)
	}

	// 3. StopPropagation in target (on c1:on) lets c1:down run, stops bubble.
	log = log[:0]
	stopWhere = "c1:on"
	stopImm = false
	d.DispatchDown(1, core.Point{X: 25, Y: 27}, core.MouseButtonLeft, core.Modifiers{})
	wantTargetStop := []string{"gp:cap:capture", "par:cap:capture", "c1:cap:target", "c1:on:target", "c1:down:target"}
	if !slices.Equal(log, wantTargetStop) {
		t.Fatalf("stop in target = %v, want %v", log, wantTargetStop)
	}

	// 4. StopImmediatePropagation in target (on c1:on) skips c1:down and bubble.
	log = log[:0]
	stopWhere = "c1:on"
	stopImm = true
	d.DispatchDown(1, core.Point{X: 25, Y: 27}, core.MouseButtonLeft, core.Modifiers{})
	wantImm := []string{"gp:cap:capture", "par:cap:capture", "c1:cap:target", "c1:on:target"}
	if !slices.Equal(log, wantImm) {
		t.Fatalf("immediate stop in target = %v, want %v", log, wantImm)
	}

	// 5. StopPropagation in bubble (on par:down) stops gp bubble.
	log = log[:0]
	stopWhere = "par:down"
	stopImm = false
	d.DispatchDown(1, core.Point{X: 25, Y: 27}, core.MouseButtonLeft, core.Modifiers{})
	wantBubbleStop := []string{
		"gp:cap:capture", "par:cap:capture",
		"c1:cap:target", "c1:on:target", "c1:down:target",
		"par:on:bubble", "par:down:bubble",
	}
	if !slices.Equal(log, wantBubbleStop) {
		t.Fatalf("stop in bubble = %v, want %v", log, wantBubbleStop)
	}

	// 6. Ancestor-aware PointerEnter / PointerLeave across sibling and cross-tree transitions!
	stopWhere = ""
	log = log[:0]
	// Move from c1 to sibling c2: ONLY c1 leaves, ONLY c2 enters (gp and par stay entered!).
	d.DispatchMove(1, core.Point{X: 55, Y: 25}, core.Modifiers{})
	if got := d.Cursor(); got != core.CursorCrosshair {
		t.Fatalf("over c2 Cursor() = %v, want CursorCrosshair", got)
	}
	wantSibling := []string{
		"c1:leave", "c2:enter",
		"gp:cap:capture", "par:cap:capture",
		"c2:cap:target", "c2:on:target", "c2:move:target",
		"par:on:bubble", "par:move:bubble",
		"gp:on:bubble", "gp:move:bubble",
	}
	if !slices.Equal(log, wantSibling) {
		t.Fatalf("sibling hover transition =\n  %v\nwant\n  %v", log, wantSibling)
	}

	// Move from c2 to other_child: leaves [c2, par, gp] bottom-up, enters [otherRoot, otherChild] top-down!
	log = log[:0]
	d.DispatchMove(1, core.Point{X: 105, Y: 25}, core.Modifiers{})
	if got := d.Cursor(); got != core.CursorText {
		t.Fatalf("over otherChild Cursor() = %v, want CursorText", got)
	}
	wantCross := []string{
		"c2:leave", "par:leave", "gp:leave",
		"otherRoot:enter", "otherChild:enter",
		"otherRoot:cap:capture",
		"otherChild:cap:target", "otherChild:on:target", "otherChild:move:target",
		"otherRoot:on:bubble", "otherRoot:move:bubble",
	}
	if !slices.Equal(log, wantCross) {
		t.Fatalf("cross-tree hover transition =\n  %v\nwant\n  %v", log, wantCross)
	}

	// 7. Pointer capture across drag-out + release hover reconciliation.
	log = log[:0]
	c1.Cursor = core.CursorGrabbing
	d.DispatchMove(1, core.Point{X: 25, Y: 25}, core.Modifiers{})
	log = log[:0]
	d.Capture(1, c1)
	if got := d.Cursor(); got != core.CursorGrabbing {
		t.Fatalf("captured Cursor() = %v, want CursorGrabbing", got)
	}
	// Drag over otherChild: c1 receives move, otherChild receives nothing.
	d.DispatchMove(1, core.Point{X: 105, Y: 25}, core.Modifiers{})
	if slices.Contains(log, "otherChild:enter") || slices.Contains(log, "otherChild:move:target") {
		t.Fatalf("captured drag leaked to otherChild: %v", log)
	}
	// Release over otherChild: c1 gets PointerUp, capture releases, hover transitions to otherChild!
	log = log[:0]
	d.DispatchUp(1, core.Point{X: 105, Y: 25}, core.MouseButtonLeft, core.Modifiers{})
	if d.Captured(1) != nil {
		t.Fatal("capture not released after PointerUp")
	}
	if !slices.Contains(log, "c1:up:target") || !slices.Contains(log, "c1:leave") || !slices.Contains(log, "otherChild:enter") {
		t.Fatalf("release reconciliation log = %v", log)
	}
	if got := d.Cursor(); got != core.CursorText {
		t.Fatalf("after release Cursor() = %v, want CursorText", got)
	}

	// 8. EventPassive container: clicking panel-only region (152, 22) misses passive_panel; clicking passive_kid (160, 30) hits passive_kid without firing passive_panel!
	log = log[:0]
	d.DispatchDown(2, core.Point{X: 152, Y: 22}, core.MouseButtonLeft, core.Modifiers{})
	if len(log) != 0 {
		t.Fatalf("EventPassive panel-only region fired handlers: %v", log)
	}
	d.DispatchDown(2, core.Point{X: 160, Y: 30}, core.MouseButtonLeft, core.Modifiers{})
	if slices.Contains(log, "passivePanel:down:bubble") || slices.Contains(log, "passivePanel:cap:capture") {
		t.Fatalf("EventPassive panel should not run own handlers: %v", log)
	}
	if !slices.Contains(log, "passiveKid:down:target") {
		t.Fatalf("passiveKid inside EventPassive panel did not receive down: %v", log)
	}

	// 9. Wheel & LeaveAll.
	log = log[:0]
	d.DispatchWheel(1, core.Point{X: 105, Y: 25}, 0, -5, core.Modifiers{})
	if !slices.Contains(log, "otherChild:wheel:target") || !slices.Contains(log, "otherRoot:wheel:bubble") {
		t.Fatalf("wheel bubble log = %v", log)
	}
	d.LeaveAll()
	if got := d.Cursor(); got != core.CursorDefault {
		t.Fatalf("after LeaveAll Cursor() = %v, want CursorDefault", got)
	}
}

func TestBuiltSceneLineJointsCurvesAndPolygonEdgeCases(t *testing.T) {
	atlas := makePointerTestAtlas()
	res := sceneformat.AtlasMap{"main": atlas}
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  400,
		VirtualHeight: 300,
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceScreen,
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "sharp_bend",
					X:  0,
					Y:  20,
					Components: map[string]any{
						sceneformat.Line2DComponentName: map[string]any{
							"version": 1,
							"points":  [][]float32{{0, 0}, {50, 0}, {50, 40}},
							"width":   float32(10),
							"joint":   "sharp",
						},
					},
				},
				{
					ID: "bevel_bend",
					X:  100,
					Y:  20,
					Components: map[string]any{
						sceneformat.Line2DComponentName: map[string]any{
							"version": 1,
							"points":  [][]float32{{0, 0}, {50, 0}, {50, 40}},
							"width":   float32(10),
							"joint":   "bevel",
						},
					},
				},
				{
					ID: "foldback",
					X:  200,
					Y:  20,
					Components: map[string]any{
						sceneformat.Line2DComponentName: map[string]any{
							"version": 1,
							"points":  [][]float32{{0, 0}, {50, 0}, {0, 0}},
							"width":   float32(10),
							"joint":   "sharp",
						},
					},
				},
				{
					ID: "tapered",
					X:  0,
					Y:  120,
					Components: map[string]any{
						sceneformat.Line2DComponentName: map[string]any{
							"version":    1,
							"points":     [][]float32{{0, 0}, {100, 0}},
							"width":      float32(10),
							"widthCurve": [][]float32{{0, 2}, {1, 0.2}},
						},
					},
				},
				{
					ID: "zero_poly",
					X:  0,
					Y:  200,
					Components: map[string]any{
						sceneformat.Polygon2DComponentName: map[string]any{
							"version": 1,
							"points":  [][]float32{{0, 0}, {10, 0}, {20, 0}},
						},
					},
				},
				{
					ID: "alpha_inherit",
					X:  200,
					Y:  120,
					Sprite: &sceneformat.SpriteRef{
						Atlas: "main",
						Frame: "alpha_gem",
					},
				},
				{
					ID: "zero_alpha_sprite",
					X:  250,
					Y:  120,
					Sprite: &sceneformat.SpriteRef{
						Atlas: "main",
						Frame: "box",
					},
				},
			},
		}},
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// 1. Sharp miter outer corner (54, -4) relative to (0, 20) -> (54, 16) MUST HIT!
	if hit := built.HitTest(54, 16); hit == nil || hit.ID != "sharp_bend" {
		t.Fatalf("sharp miter outer corner hit = %v, want sharp_bend", hit)
	}
	if hit := built.HitTest(56, 14); hit != nil {
		t.Fatalf("outside sharp miter corner hit = %v, want nil", hit.ID)
	}

	// 2. Bevel joint cuts off outer corner (154, 16) -> MUST MISS, while beveled interior (152, 18) HITS!
	if hit := built.HitTest(154, 16); hit != nil {
		t.Fatalf("outside bevel corner hit = %v, want nil", hit.ID)
	}
	if hit := built.HitTest(152, 18); hit == nil || hit.ID != "bevel_bend" {
		t.Fatalf("inside bevel corner hit = %v, want bevel_bend", hit)
	}

	// 3. 180-degree foldback with sharp joint has no semicircle beyond x=250 -> (253, 20) MUST MISS!
	if hit := built.HitTest(253, 20); hit != nil {
		t.Fatalf("past 180-degree foldback hit = %v, want nil", hit.ID)
	}

	// 4. WidthCurve tapers from halfW=10 at x=0 to halfW=1 at x=100:
	if hit := built.HitTest(5, 128); hit == nil || hit.ID != "tapered" {
		t.Fatalf("tapered wide end hit = %v, want tapered", hit)
	}
	if hit := built.HitTest(95, 124); hit != nil {
		t.Fatalf("tapered narrow end hit = %v, want nil", hit.ID)
	}

	// 5. Collinear zero-area polygon must miss; trailing NaN vertex must miss even on earlier edges.
	if hit := built.HitTest(5, 200); hit != nil {
		t.Fatalf("zero-area collinear polygon hit = %v, want nil", hit.ID)
	}
	zp := built.Object("zero_poly").Polygon
	zp.Points = []math2d.Vec2{{X: 0, Y: 0}, {X: 20, Y: 0}, {X: 20, Y: 20}, {X: float32(math.NaN()), Y: 10}}
	if hit := built.HitTest(10, 200); hit != nil {
		t.Fatalf("polygon with trailing NaN vertex hit on earlier edge = %v, want nil", hit.ID)
	}

	// 6. Alpha==0 sprite must miss.
	built.Object("zero_alpha_sprite").Sprite.Alpha = 0
	if hit := built.HitTest(260, 130); hit != nil {
		t.Fatalf("Alpha==0 sprite hit = %v, want nil", hit.ID)
	}

	// 7. HitAlpha inherits BuiltScene.AlphaHitThreshold when object AlphaHitThreshold is 0.
	built.AlphaHitThreshold = 128
	ai := built.Object("alpha_inherit")
	ai.HitMode = sceneformat.HitAlpha
	ai.AlphaHitThreshold = 0
	if hit := built.HitTest(205.5, 124.5); hit == nil || hit.ID != "alpha_inherit" {
		t.Fatalf("HitAlpha opaque hit = %v, want alpha_inherit", hit)
	}
	if hit := built.HitTest(208.5, 124.5); hit != nil {
		t.Fatalf("HitAlpha semi-transparent pixel should miss under inherited threshold 128, got %v", hit.ID)
	}
}

func TestBuiltSceneRepeatNonCameraBoundaryStraddleAndCapturedDrag(t *testing.T) {
	atlas := makePointerTestAtlas()
	res := sceneformat.AtlasMap{"main": atlas}

	// 1. Non-camera layer with RepeatX must NOT hit phantom repeated tiles (matching BuiltScene.Draw).
	noCamDoc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  300,
		VirtualHeight: 100,
		Layers: []sceneformat.LayerDoc{{
			Name:        "world",
			Space:       sceneformat.SpaceWorld,
			RepeatX:     true,
			RepeatWidth: 100,
			Objects: []sceneformat.ObjectDoc{{
				ID:     "box",
				X:      10,
				Y:      10,
				Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"},
			}},
		}},
	}
	noCamBuilt, err := sceneformat.Build(noCamDoc, res)
	if err != nil {
		t.Fatalf("Build noCam: %v", err)
	}
	if hit := noCamBuilt.HitTest(20, 20); hit == nil || hit.ID != "box" {
		t.Fatalf("non-camera original copy hit = %v, want box", hit)
	}
	if hit := noCamBuilt.HitTest(120, 20); hit != nil {
		t.Fatalf("non-camera layer hit phantom repeated tile: %v", hit.ID)
	}

	// 2. Boundary-straddling sprite on repeating camera layer + smooth captured drag!
	zoom := float32(1)
	repDoc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  300,
		VirtualHeight: 100,
		Camera:        &sceneformat.CameraDoc{X: 150, Y: 50, Zoom: &zoom},
		Layers: []sceneformat.LayerDoc{{
			Name:        "tiles",
			Space:       sceneformat.SpaceWorld,
			RepeatX:     true,
			RepeatWidth: 100,
			Objects: []sceneformat.ObjectDoc{{
				ID:     "straddle",
				X:      95, // 20px wide -> spans [95..115], straddling tile 0 -> tile 1 boundary!
				Y:      20,
				Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"},
			}},
		}},
	}
	repBuilt, err := sceneformat.Build(repDoc, res)
	if err != nil {
		t.Fatalf("Build rep: %v", err)
	}
	// Click at x=105 (inside tile 1, covered by tile 0's straddling sprite) and x=205 (tile 1 straddling into tile 2).
	if hit := repBuilt.HitTest(105, 30); hit == nil || hit.ID != "straddle" {
		t.Fatalf("boundary-straddling hit at x=105 = %v, want straddle", hit)
	}
	if hit := repBuilt.HitTest(205, 30); hit == nil || hit.ID != "straddle" {
		t.Fatalf("boundary-straddling hit at x=205 = %v, want straddle", hit)
	}

	// Captured drag starting on copy 1 at viewX=205 (tile 1 -> WorldPos.X = 105), dragging to viewX=220 -> WorldPos.X = 120!
	obj := repBuilt.Object("straddle")
	var lastWorldX core.Points
	obj.OnPointerMove = func(ev *sceneformat.BuiltPointerEvent) { lastWorldX = ev.WorldPos.X }
	d := repBuilt.PointerDispatcher()
	d.DispatchDown(1, core.Point{X: 205, Y: 30}, core.MouseButtonLeft, core.Modifiers{})
	if !d.Capture(1, obj) {
		t.Fatal("Capture on repeated copy failed")
	}
	d.DispatchMove(1, core.Point{X: 220, Y: 30}, core.Modifiers{})
	if !(math.Abs(float64(lastWorldX)-120) <= 1e-3) {
		t.Fatalf("captured drag on repeated layer WorldPos.X = %v, want 120", lastWorldX)
	}
}

func TestBuiltScenePointerDispatcherStaleCaptureReentrancyTouchAndHoverBalance(t *testing.T) {
	atlas := makePointerTestAtlas()
	res := sceneformat.AtlasMap{"main": atlas}
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 100,
		Layers: []sceneformat.LayerDoc{{
			Name:  "ui",
			Space: sceneformat.SpaceScreen,
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "root",
					X:  0,
					Y:  0,
					Children: []sceneformat.ObjectDoc{
						{
							ID:     "a",
							X:      10,
							Y:      10,
							Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"},
						},
						{
							ID:     "b",
							X:      50,
							Y:      10,
							Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"},
						},
					},
				},
			},
		}},
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	root := built.Object("root")
	a := built.Object("a")
	b := built.Object("b")
	a.Cursor = core.CursorGrabbing
	b.Cursor = core.CursorPointer

	d := built.PointerDispatcher()
	var log []string
	var mode string
	var enterEv, leaveEv sceneformat.BuiltPointerEvent
	var aMoves, bEnters, rootEnters, rootLeaves int
	var lastButtons uint32

	root.OnPointerEnter = func(*sceneformat.BuiltPointerEvent) { rootEnters++ }
	root.OnPointerLeave = func(*sceneformat.BuiltPointerEvent) { rootLeaves++ }
	a.OnPointerEnter = func(ev *sceneformat.BuiltPointerEvent) {
		enterEv = *ev
		log = append(log, "a:enter")
	}
	a.OnPointerLeave = func(ev *sceneformat.BuiltPointerEvent) {
		leaveEv = *ev
		log = append(log, "a:leave")
		if mode == "leave" {
			d.Leave(ev.PointerID)
		} else if mode == "cancel" {
			d.DispatchCancel(ev.PointerID)
		}
	}
	a.OnPointerMove = func(ev *sceneformat.BuiltPointerEvent) {
		aMoves++
		lastButtons = ev.Buttons
	}
	a.OnWheel = func(*sceneformat.BuiltPointerEvent) { log = append(log, "a:wheel") }
	b.OnPointerEnter = func(*sceneformat.BuiltPointerEvent) {
		bEnters++
		log = append(log, "b:enter")
	}
	b.OnPointerLeave = func(*sceneformat.BuiltPointerEvent) { log = append(log, "b:leave") }

	// 1. Clean hover fields + re-entrant Leave inside OnPointerLeave.
	d.DispatchDown(1, core.Point{X: 15, Y: 15}, core.MouseButtonLeft, core.Modifiers{})
	if enterEv.Button != core.MouseButtonNone || enterEv.Clicks != 0 || enterEv.WheelDeltaX != 0 || enterEv.WheelDeltaY != 0 {
		t.Fatalf("synthetic BuiltPointerEvent enter leaked fields: %+v", enterEv)
	}
	mode = "leave"
	log = log[:0]
	d.DispatchWheel(1, core.Point{X: 55, Y: 15}, 2, -6, core.Modifiers{})
	if leaveEv.Button != core.MouseButtonNone || leaveEv.Clicks != 0 || leaveEv.WheelDeltaX != 0 || leaveEv.WheelDeltaY != 0 {
		t.Fatalf("synthetic BuiltPointerEvent leave leaked fields: %+v", leaveEv)
	}
	if !slices.Equal(log, []string{"a:leave"}) {
		t.Fatalf("re-entrant Leave log = %v, want [a:leave]", log)
	}
	if d.Hovered(1) != nil {
		t.Fatal("pointer 1 still hovered after re-entrant Leave")
	}
	mode = ""

	// 2. TouchStart -> TouchEnd cleans up hover & cursor and fires leave.
	d.HandleTouch(core.TouchEvent{
		Phase:   core.TouchStart,
		Touches: []core.Touch{{ID: 7, Position: core.Point{X: 15, Y: 15}, Changed: true}},
	})
	if d.Hovered(7) != a || d.CursorFor(7) != core.CursorGrabbing {
		t.Fatalf("touch 7 hover/cursor = %v / %v", d.Hovered(7), d.CursorFor(7))
	}
	d.HandleTouch(core.TouchEvent{
		Phase:   core.TouchEnd,
		Touches: []core.Touch{{ID: 7, Position: core.Point{X: 15, Y: 15}, Changed: true}},
	})
	if d.Hovered(7) != nil || d.Cursor() != core.CursorDefault {
		t.Fatalf("after TouchEnd: hovered=%v cursor=%v", d.Hovered(7), d.Cursor())
	}

	// 3. Wheel & secondary down while captured must not corrupt hover; MouseButtonNone clears stale buttons.
	bEnters = 0
	d.HandleMouseDown(core.MouseButtonEvent{Position: core.Point{X: 15, Y: 15}, Button: core.MouseButtonLeft, Clicks: 1})
	if !d.Capture(0, a) {
		t.Fatal("Capture(0, a) failed")
	}
	log = log[:0]
	d.DispatchWheel(0, core.Point{X: 55, Y: 15}, 0, -4, core.Modifiers{})
	d.HandleMouseDown(core.MouseButtonEvent{Position: core.Point{X: 55, Y: 15}, Button: core.MouseButtonRight, Clicks: 1})
	if bEnters != 0 || !slices.Contains(log, "a:wheel") {
		t.Fatalf("wheel/secondary down during capture corrupted hover: bEnters=%d log=%v", bEnters, log)
	}
	d.HandleMouseMove(core.MouseEvent{Position: core.Point{X: 55, Y: 15}, PressedButton: core.MouseButtonNone})
	if lastButtons != 0 {
		t.Fatalf("MouseButtonNone did not clear stale Buttons: %#x", lastButtons)
	}

	// 4. Stale capture when ancestor becomes EventNone, layer hides, or object hides.
	root.EventMode = scene.EventNone
	if d.Cursor() != core.CursorDefault || d.CursorFor(0) != core.CursorDefault {
		t.Fatalf("ancestor EventNone leaked descendant cursor: %v / %v", d.Cursor(), d.CursorFor(0))
	}
	aMoves = 0
	d.DispatchMove(0, core.Point{X: 15, Y: 15}, core.Modifiers{})
	if aMoves != 0 || d.Captured(0) != nil {
		t.Fatalf("stale capture under EventNone ancestor still delivered move=%d cap=%v", aMoves, d.Captured(0))
	}
	root.EventMode = scene.EventAuto

	// Hide layer while captured -> capture and cursor must clear.
	if !d.Capture(0, a) {
		t.Fatal("re-capture a failed")
	}
	built.Layer("ui").Visible = false
	if d.Cursor() != core.CursorDefault || d.Captured(0) != nil {
		t.Fatalf("hidden layer leaked capture/cursor: cap=%v cur=%v", d.Captured(0), d.Cursor())
	}
	built.Layer("ui").Visible = true

	// 5. Ancestor switching between EventAuto and EventPassive maintains strict 1-to-1 enter/leave balance.
	d.LeaveAll()
	rootEnters, rootLeaves = 0, 0
	root.EventMode = scene.EventPassive
	d.DispatchMove(10, core.Point{X: 15, Y: 15}, core.Modifiers{})
	if rootEnters != 0 {
		t.Fatalf("EventPassive root fired %d enters, want 0", rootEnters)
	}
	root.EventMode = scene.EventAuto
	d.DispatchMove(10, core.Point{X: 15, Y: 15}, core.Modifiers{})
	if rootEnters != 1 {
		t.Fatalf("root after switching to EventAuto fired %d enters, want 1", rootEnters)
	}
	root.EventMode = scene.EventPassive
	d.DispatchMove(10, core.Point{X: 15, Y: 15}, core.Modifiers{})
	if rootLeaves != 1 {
		t.Fatalf("root after switching back to EventPassive fired %d leaves, want 1", rootLeaves)
	}
	d.Leave(10)
	if rootEnters != rootLeaves {
		t.Fatalf("unbalanced enter/leave on root: enters=%d leaves=%d", rootEnters, rootLeaves)
	}
}
