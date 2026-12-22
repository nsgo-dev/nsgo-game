package sceneformat_test

import (
	"bytes"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestGraphics2DYAMLRoundTripAndDeterminism(t *testing.T) {
	raw := `version: 1
name: vector-stage
virtualWidth: 200
virtualHeight: 160
backgroundColor: "#10141f"
layers:
  - name: art
    objects:
      - id: badge
        x: 100
        y: 80
        z: 2
        graphics2d:
          alpha: 0.9
          tint: "#ffffff"
          blend: sourceOver
          shapes:
            - kind: round_rect
              x: -40
              y: -30
              width: 80
              height: 60
              radius: 10
              holes:
                - kind: circle
                  cx: 0
                  cy: 0
                  radius: 12
              fill:
                gradient:
                  kind: linear
                  x0: -40
                  y0: -30
                  x1: 40
                  y1: 30
                  spread: pad
                  stops:
                    - offset: 0
                      color: "#3366ff"
                    - offset: 1
                      color: "#112266"
                fill_rule: evenodd
              stroke:
                color: "#ffffff"
                width: 3
                cap: round
                join: miter
                miter_limit: 4
                dash: [6, 3]
                dash_offset: 1
            - kind: svg_path
              d: M -10 -10 L 10 -10 L 0 12 Z
              fill:
                color: "#ffcc00"
            - kind: star
              cx: 25
              cy: -20
              outer_radius: 10
              inner_radius: 4
              sides: 5
              fill:
                color: "#ff5566"
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	encoded1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1 failed: %v", err)
	}
	doc2, err := sceneformat.Parse(encoded1)
	if err != nil {
		t.Fatalf("re-Parse failed: %v", err)
	}
	encoded2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2 failed: %v", err)
	}
	if !bytes.Equal(encoded1, encoded2) {
		t.Fatalf("Encode not deterministic across round-trip:\n---1---\n%s\n---2---\n%s", encoded1, encoded2)
	}
	g := doc2.Layers[0].Objects[0].Graphics2D
	if g == nil || len(g.Shapes) != 3 {
		t.Fatalf("round-tripped Graphics2D = %+v", g)
	}
	if g.Shapes[0].Fill.FillRule != "evenodd" || len(g.Shapes[0].Holes) != 1 || len(g.Shapes[0].Stroke.Dash) != 2 {
		t.Fatalf("shape 0 lost fields on round-trip: %+v", g.Shapes[0])
	}
}

func TestGraphics2DValidationRejectsBadInputs(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "unknown_field_in_graphics2d",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          bogusField: true
          shapes:
            - kind: rect
              width: 10
              height: 10
              fill: {color: "#ffffff"}
`,
		},
		{
			name: "unknown_field_in_shape",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: rect
              width: 10
              height: 10
              unknownShapeField: 1
              fill: {color: "#ffffff"}
`,
		},
		{
			name: "invalid_svg_path",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: svg_path
              d: "M 0 0 A 5 5 0 2 1 10 10"
              fill: {color: "#ffffff"}
`,
		},
		{
			name: "empty_shapes",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes: []
`,
		},
		{
			name: "missing_fill_and_stroke",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: circle
              radius: 10
`,
		},
		{
			name: "invalid_fill_rule",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: circle
              radius: 10
              fill:
                color: "#ff0000"
                fill_rule: winding
`,
		},
		{
			name: "invalid_cap",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: circle
              radius: 10
              stroke:
                color: "#ff0000"
                width: 2
                cap: diamond
`,
		},
		{
			name: "invalid_join",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: circle
              radius: 10
              stroke:
                color: "#ff0000"
                width: 2
                join: sharp
`,
		},
		{
			name: "gradient_too_few_stops",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: rect
              width: 20
              height: 20
              fill:
                gradient:
                  kind: linear
                  x1: 20
                  stops:
                    - offset: 0
                      color: "#ff0000"
`,
		},
		{
			name: "gradient_decreasing_stops",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: rect
              width: 20
              height: 20
              fill:
                gradient:
                  kind: linear
                  x1: 20
                  stops:
                    - offset: 0.8
                      color: "#ff0000"
                    - offset: 0.2
                      color: "#0000ff"
`,
		},
		{
			name: "radial_zero_radii",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: circle
              radius: 20
              fill:
                gradient:
                  kind: radial
                  r0: 0
                  r1: 0
                  stops:
                    - offset: 0
                      color: "#ff0000"
                    - offset: 1
                      color: "#0000ff"
`,
		},
		{
			name: "fill_both_color_and_gradient",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: rect
              width: 10
              height: 10
              fill:
                color: "#ff0000"
                gradient:
                  kind: linear
                  x1: 10
                  stops:
                    - offset: 0
                      color: "#ff0000"
                    - offset: 1
                      color: "#0000ff"
`,
		},
		{
			name: "negative_rect_width",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: rect
              width: -10
              height: 10
              fill: {color: "#ffffff"}
`,
		},
		{
			name: "regular_poly_too_few_sides",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: regular_poly
              radius: 10
              sides: 2
              fill: {color: "#ffffff"}
`,
		},
		{
			name: "zero_dash_pattern",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          shapes:
            - kind: circle
              radius: 10
              stroke:
                color: "#ffffff"
                width: 2
                dash: [0, 0]
`,
		},
		{
			name: "invalid_blend",
			yaml: `version: 1
layers:
  - name: l
    objects:
      - id: o
        graphics2d:
          blend: additiveMagic
          shapes:
            - kind: circle
              radius: 10
              fill: {color: "#ffffff"}
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil {
				t.Fatalf("Parse succeeded for invalid case %s, want error", tc.name)
			}
		})
	}
}

func TestGraphics2DRenderBuiltZOrderHolesAndHitTest(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:         1,
		VirtualWidth:    120,
		VirtualHeight:   120,
		BackgroundColor: "#000000",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "vectors",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "front_ring",
						X:  60,
						Y:  60,
						Z:  10,
						Graphics2D: &sceneformat.Graphics2DDoc{
							Shapes: []sceneformat.Graphics2DShapeDoc{{
								Kind:   "rect",
								X:      -40,
								Y:      -40,
								Width:  80,
								Height: 80,
								Holes: []sceneformat.Graphics2DSubpathDoc{{
									Kind:   "circle",
									CX:     0,
									CY:     0,
									Radius: 20,
								}},
								Fill: &sceneformat.Graphics2DFillDoc{Color: "#00ff00"},
							}},
						},
					},
					{
						ID: "back_plate",
						X:  60,
						Y:  60,
						Z:  1,
						Graphics2D: &sceneformat.Graphics2DDoc{
							Shapes: []sceneformat.Graphics2DShapeDoc{{
								Kind:   "rect",
								X:      -30,
								Y:      -30,
								Width:  60,
								Height: 60,
								Fill:   &sceneformat.Graphics2DFillDoc{Color: "#ff0000"},
							}},
						},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if len(built.Layers[0].Graphics) != 2 {
		t.Fatalf("BuiltLayer.Graphics len = %d, want 2", len(built.Layers[0].Graphics))
	}
	// Z order: back_plate (Z=1) first, front_ring (Z=10) second.
	if built.Layers[0].Graphics[0].ID != "back_plate" || built.Layers[0].Graphics[1].ID != "front_ring" {
		t.Fatalf("Graphics Z order = [%s, %s], want [back_plate, front_ring]",
			built.Layers[0].Graphics[0].ID, built.Layers[0].Graphics[1].ID)
	}

	// RenderBuilt should show red (back_plate) through front_ring's circular hole at (60, 60),
	// and green (front_ring) over back_plate at (35, 35)!
	img, err := sceneformat.RenderBuilt(built, 120, 120)
	if err != nil {
		t.Fatalf("RenderBuilt failed: %v", err)
	}
	if got := img.RGBAAt(60, 60); got != (color.RGBA{R: 0xff, G: 0x00, B: 0x00, A: 0xff}) {
		t.Fatalf("hole center pixel (60,60) = %+v, want red #ff0000 from back_plate", got)
	}
	if got := img.RGBAAt(35, 35); got != (color.RGBA{R: 0x00, G: 0xff, B: 0x00, A: 0xff}) {
		t.Fatalf("ring corner pixel (35,35) = %+v, want green #00ff00 from front_ring", got)
	}

	// HitTest through the hole at (60, 60) must miss front_ring and hit back_plate!
	if hit := built.HitTest(60, 60); hit == nil || hit.ID != "back_plate" {
		t.Fatalf("HitTest(60,60) = %v, want back_plate (through hole)", hit)
	}
	// HitTest on the green ring over the red plate returns [front_ring, back_plate] in topmost order.
	hits := built.HitTestAll(35, 35)
	if len(hits) != 2 || hits[0].ID != "front_ring" || hits[1].ID != "back_plate" {
		t.Fatalf("HitTestAll(35,35) = %v, want [front_ring, back_plate]", hits)
	}
	// HitMode = HitBounds on front_ring hits the bounding box even inside the hole.
	built.Object("front_ring").HitMode = sceneformat.HitBounds
	if hit := built.HitTest(60, 60); hit == nil || hit.ID != "front_ring" {
		t.Fatalf("HitBounds HitTest(60,60) = %v, want front_ring", hit)
	}
	// EventMode = EventNone skips front_ring cleanly.
	built.Object("front_ring").EventMode = scene.EventNone
	if hit := built.HitTest(35, 35); hit == nil || hit.ID != "back_plate" {
		t.Fatalf("EventNone HitTest(35,35) = %v, want back_plate", hit)
	}
	// Visible = false skips back_plate cleanly.
	built.Object("back_plate").Doc.Visible = sceneformat.Bool(false)
	built.Object("back_plate").Sync()
	if hit := built.HitTest(35, 35); hit != nil {
		t.Fatalf("hidden HitTest(35,35) = %v, want nil", hit)
	}
}

func TestGraphics2DOverrideMergeAndSchema(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "ui",
			Objects: []sceneformat.ObjectDoc{{
				ID: "icon",
				Graphics2D: &sceneformat.Graphics2DDoc{
					Alpha: sceneformat.Float32(1),
					Shapes: []sceneformat.Graphics2DShapeDoc{{
						Kind:   "circle",
						Radius: 16,
						Fill:   &sceneformat.Graphics2DFillDoc{Color: "#3366ff"},
					}},
				},
			}},
		}},
	}

	// Merge disjoint edits (ours changes alpha, theirs changes tint).
	ours := base.Clone()
	theirs := base.Clone()
	ours.Layers[0].Objects[0].Graphics2D.Alpha = sceneformat.Float32(0.5)
	theirs.Layers[0].Objects[0].Graphics2D.Tint = "#ffeeaa"
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge failed: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	mg := res.Doc.Layers[0].Objects[0].Graphics2D
	if mg == nil || mg.EffectiveAlpha() != 0.5 || mg.Tint != "#ffeeaa" {
		t.Fatalf("merged Graphics2D = %+v", mg)
	}

	// Resolve override replaces Graphics2D cleanly.
	derived := &sceneformat.SceneDoc{
		Version:  2,
		Inherits: "base.scene.yaml",
		Overrides: map[string]sceneformat.ObjectOverride{
			"icon": {
				Graphics2D: &sceneformat.Graphics2DDoc{
					Shapes: []sceneformat.Graphics2DShapeDoc{{
						Kind: "svg_path",
						D:    "M 0 0 L 20 0 L 10 20 Z",
						Fill: &sceneformat.Graphics2DFillDoc{Color: "#00cc44"},
					}},
				},
			},
		},
	}
	resolved, err := sceneformat.Resolve(derived, graphicsMapScenes{"base.scene.yaml": base})
	if err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}
	rg := resolved.Layers[0].Objects[0].Graphics2D
	if rg == nil || len(rg.Shapes) != 1 || rg.Shapes[0].Kind != "svg_path" {
		t.Fatalf("overridden Graphics2D = %+v", rg)
	}

	// BuiltScene.Draw records ops cleanly.
	built, err := sceneformat.Build(resolved, nil)
	if err != nil {
		t.Fatalf("Build resolved failed: %v", err)
	}
	var d core.Drawing
	built.Draw(&d)
	if len(d.Ops) == 0 {
		t.Fatal("expected BuiltScene.Draw to emit ops for Graphics2D")
	}

	// SceneSchema includes graphics2d property on ObjectDoc and ObjectOverride.
	s, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema failed: %v", err)
	}
	rawSchema, err := s.Marshal()
	if err != nil {
		t.Fatalf("SceneSchema Marshal failed: %v", err)
	}
	if !strings.Contains(string(rawSchema), `"graphics2d"`) || !strings.Contains(string(rawSchema), `"Graphics2DDoc"`) {
		t.Fatal("SceneSchema missing graphics2d / Graphics2DDoc definitions")
	}
}

func TestGraphics2DInvisibleFillWithStrokeYAML(t *testing.T) {
	raw := `version: 1
layers:
  - name: art
    objects:
      - id: pair
        graphics2d:
          shapes:
            - kind: rect
              x: 0
              y: 0
              width: 20
              height: 20
              fill:
                color: "#ff0000"
            - kind: rect
              x: 60
              y: 0
              width: 20
              height: 20
              fill:
                color: "#00ff00"
                alpha: 0
              stroke:
                color: "#0000ff"
                width: 4
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if hit := built.HitTest(10, -1); hit != nil {
		t.Fatalf("invisible YAML fill leaked stroke onto previous shape: HitTest(10,-1) = %v", hit.ID)
	}
	if hit := built.HitTest(70, -1); hit == nil || hit.ID != "pair" {
		t.Fatalf("stroke on shape with alpha=0 YAML fill missed: HitTest(70,-1) = %v", hit)
	}
	if hit := built.HitTest(70, 10); hit != nil {
		t.Fatalf("interior of shape with alpha=0 YAML fill should miss, got %v", hit.ID)
	}
}

func TestGraphics2DPointerDispatcherDeactivatesWhenFadedOut(t *testing.T) {
	raw := `version: 1
virtualWidth: 100
virtualHeight: 100
layers:
  - name: ui
    objects:
      - id: btn
        x: 20
        y: 20
        graphics2d:
          shapes:
            - kind: rect
              width: 40
              height: 40
              fill:
                color: "#3388ff"
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	btn := built.Object("btn")
	leaves := 0
	btn.OnPointerLeave = func(ev *sceneformat.BuiltPointerEvent) {
		leaves++
	}
	disp := built.PointerDispatcher()
	disp.DispatchMove(1, core.Point{X: 35, Y: 35}, core.Modifiers{})
	if disp.Hovered(1) != btn {
		t.Fatalf("expected btn to be hovered, got %v", disp.Hovered(1))
	}
	disp.DispatchDown(1, core.Point{X: 35, Y: 35}, core.MouseButtonLeft, core.Modifiers{})
	if !disp.Capture(1, btn) || disp.Captured(1) != btn {
		t.Fatal("Capture on graphics2d object failed")
	}

	// Fade graphics2d out to Alpha == 0: capture must release and PointerLeave must fire.
	btn.Graphics.Alpha = 0
	disp.DispatchMove(1, core.Point{X: 36, Y: 36}, core.Modifiers{})
	if disp.Captured(1) != nil {
		t.Fatalf("expected capture released when Graphics.Alpha==0, still %v", disp.Captured(1).ID)
	}
	if disp.Hovered(1) != nil {
		t.Fatalf("expected hover cleared when Graphics.Alpha==0, still %v", disp.Hovered(1).ID)
	}
	if leaves != 1 {
		t.Fatalf("PointerLeave count = %d, want 1", leaves)
	}

	// Restore Alpha, re-hover/capture, then set alpha-0 Tint: must also deactivate.
	btn.Graphics.Alpha = 1
	disp.DispatchMove(1, core.Point{X: 35, Y: 35}, core.Modifiers{})
	if disp.Hovered(1) != btn {
		t.Fatal("expected restored btn to hover")
	}
	if !disp.Capture(1, btn) {
		t.Fatal("expected restored btn to capture")
	}
	btn.Graphics.Tint = core.RGBA(0xffffff, 0)
	disp.DispatchMove(1, core.Point{X: 36, Y: 36}, core.Modifiers{})
	if disp.Captured(1) != nil || disp.Hovered(1) != nil || leaves != 2 {
		t.Fatalf("alpha-0 Tint failed to deactivate graphics2d target: cap=%v hov=%v leaves=%d", disp.Captured(1), disp.Hovered(1), leaves)
	}
}

func TestGraphics2DHitBoundsAndShearedRespectTintAndMask(t *testing.T) {
	// 1. Non-sheared HitBounds respects alpha-0 Tint and Mask.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "ui",
			Objects: []sceneformat.ObjectDoc{{
				ID: "box",
				X:  10,
				Y:  10,
				Graphics2D: &sceneformat.Graphics2DDoc{
					Shapes: []sceneformat.Graphics2DShapeDoc{{
						Kind:   "rect",
						Width:  40,
						Height: 40,
						Fill:   &sceneformat.Graphics2DFillDoc{Color: "#ff0000"},
					}},
				},
			}},
		}},
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	box := built.Object("box")
	box.HitMode = sceneformat.HitBounds
	if hit := built.HitTest(20, 20); hit != box {
		t.Fatalf("HitBounds baseline HitTest(20,20) = %v, want box", hit)
	}
	box.Graphics.Tint = core.RGBA(0xffffff, 0)
	if hit := built.HitTest(20, 20); hit != nil {
		t.Fatalf("HitBounds with alpha-0 Tint should miss, got %v", hit.ID)
	}
	box.Graphics.Tint = 0
	mask := sprite.RectMask(core.Bounds{Origin: core.Point{X: 30, Y: 10}, Size: core.Size{Width: 20, Height: 40}})
	box.Graphics.Mask = &mask
	if hit := built.HitTest(20, 20); hit != nil {
		t.Fatalf("HitBounds outside Mask should miss, got %v", hit.ID)
	}
	if hit := built.HitTest(40, 20); hit != box {
		t.Fatalf("HitBounds inside Mask should hit, got %v", hit)
	}

	// 2. Sheared parent hierarchy (non-uniformly scaled parent + rotated child) respects alpha-0 Tint and Mask.
	shearedDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "ui",
			Objects: []sceneformat.ObjectDoc{{
				ID:     "parent",
				X:      50,
				Y:      50,
				ScaleX: sceneformat.Float32(2),
				ScaleY: sceneformat.Float32(0.5),
				Children: []sceneformat.ObjectDoc{{
					ID:       "child",
					Rotation: float32(math.Pi / 4),
					Graphics2D: &sceneformat.Graphics2DDoc{
						Shapes: []sceneformat.Graphics2DShapeDoc{{
							Kind:   "rect",
							X:      -20,
							Y:      -20,
							Width:  40,
							Height: 40,
							Fill:   &sceneformat.Graphics2DFillDoc{Color: "#00cc66"},
						}},
					},
				}},
			}},
		}},
	}
	sBuilt, err := sceneformat.Build(shearedDoc, nil)
	if err != nil {
		t.Fatalf("Build sheared failed: %v", err)
	}
	child := sBuilt.Object("child")
	if hit := sBuilt.HitTest(50, 50); hit != child {
		t.Fatalf("sheared HitAuto baseline HitTest(50,50) = %v, want child", hit)
	}
	for _, mode := range []sceneformat.HitMode{sceneformat.HitAuto, sceneformat.HitBounds} {
		child.HitMode = mode
		child.Graphics.Mask = nil
		child.Graphics.Tint = core.RGBA(0xffffff, 0)
		if hit := sBuilt.HitTest(50, 50); hit != nil {
			t.Fatalf("sheared mode=%v alpha-0 Tint should miss, got %v", mode, hit.ID)
		}
		child.Graphics.Tint = 0
		// Mask in child's local drawing space excluding (0, 0): [5, 20] x [-20, 20].
		localMask := sprite.RectMask(core.Bounds{Origin: core.Point{X: 5, Y: -20}, Size: core.Size{Width: 15, Height: 40}})
		child.Graphics.Mask = &localMask
		if hit := sBuilt.HitTest(50, 50); hit != nil {
			t.Fatalf("sheared mode=%v outside Mask at (50,50)->local(0,0) should miss, got %v", mode, hit.ID)
		}
		// Local point (10, 0) transforms via World = Translate(50,50) * Scale(2,0.5) * Rot(45deg).
		c := float32(math.Cos(math.Pi / 4))
		s := float32(math.Sin(math.Pi / 4))
		wx := 50 + 2*(10*c)
		wy := 50 + 0.5*(10*s)
		if hit := sBuilt.HitTest(wx, wy); hit != child {
			t.Fatalf("sheared mode=%v inside Mask at (%v,%v) should hit, got %v", mode, wx, wy, hit)
		}
	}
}

type graphicsMapScenes map[string]*sceneformat.SceneDoc

func (m graphicsMapScenes) Scene(path string) (*sceneformat.SceneDoc, error) {
	return m[path].Clone(), nil
}
