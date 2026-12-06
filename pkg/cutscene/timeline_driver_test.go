package cutscene_test

import (
	"errors"
	"image"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/gametest"
	"github.com/nsgo-dev/game/pkg/loaderr"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const cartRollAnimYAML = `type: animation
version: 1
name: Cart roll
length: 4
tracks:
  - target: cart
    property: x
    keys:
      - time: 0
        value: -3
        interp: smooth
      - time: 4
        value: 3
`

const cartReproCutsceneYAML = `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 4s
tracks:
  - id: roll
    kind: animation
    target: cart
    clips:
      - start: 0s
        duration: 4s
        animation: anims/cart_roll.animation.yaml
        hold: true
  - id: wheel_follow
    kind: driver
    target: wheel
    property: x
    expr: "cart.x"
    clips:
      - start: 0s
        duration: 4s
        hold: true
  - id: wheel_spin
    kind: driver
    target: wheel
    property: rotZ
    expr: "-cart.x / 0.5"
    clips:
      - start: 0s
        duration: 4s
        hold: true
`

func cartSceneDoc3D() *sceneformat.SceneDoc {
	f10, f4, f16, f05, f02 := float32(10), float32(4), float32(1.6), float32(0.5), float32(0.2)
	return &sceneformat.SceneDoc{
		Version: 4,
		Name:    "Cart",
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "floor", ScaleX: &f10, ScaleZ: &f4, Mesh: "plane"},
				{ID: "cart", Y: 0.75, ScaleX: &f16, ScaleY: &f05, Mesh: "box"},
				{ID: "wheel", Y: 0.5, PosZ: 0.6, RotX: 1.5708, ScaleY: &f02, Mesh: "cylinder"},
			},
		}},
	}
}

func cartSceneDoc2D() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: 2,
		Name:    "Cart2D",
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cart", Y: 0.75},
				{ID: "wheel", Y: 0.5},
			},
		}},
	}
}

func driverTestFS() fstest.MapFS {
	return fstest.MapFS{
		"anims/cart_roll.animation.yaml": {Data: []byte(cartRollAnimYAML)},
	}
}

func findDocObj(t *testing.T, doc *sceneformat.SceneDoc, id string) *sceneformat.ObjectDoc {
	t.Helper()
	var found *sceneformat.ObjectDoc
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.ID == id {
				found = o
				return false
			}
			return true
		})
	}
	if found == nil {
		t.Fatalf("scene doc has no object %q", id)
	}
	return found
}

func TestDriverTrackIsBuiltinAndRoundTrips(t *testing.T) {
	if cutscene.TrackDriver != "driver" {
		t.Fatalf("TrackDriver = %q, want %q", cutscene.TrackDriver, "driver")
	}
	if !cutscene.IsBuiltinTrackKind(cutscene.TrackDriver) {
		t.Fatal("TrackDriver is not a built-in track kind")
	}
	found := false
	for _, k := range cutscene.TrackKinds() {
		if k == cutscene.TrackDriver {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("TrackKinds() does not list %q: %v", cutscene.TrackDriver, cutscene.TrackKinds())
	}

	raw := `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 4s
tracks:
  - id: wheel_spin
    kind: driver
    target: wheel
    property: rotZ
    expr: "-hub / 0.5 + aux"
    vars:
      z_var: "cart.x"
      aux: "cart.y"
      hub: "front-hub.rotY"
    clips:
      - start: 0s
        duration: 4s
        easing: easeInOut
        easeIn: 200ms
        easeOut: 200ms
        hold: true
`
	c, err := cutscene.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tr := c.Tracks[0]
	if tr.Kind != cutscene.TrackDriver || tr.Target != "wheel" || tr.Property != "rotZ" || tr.Expr != "-hub / 0.5 + aux" {
		t.Fatalf("parsed track = %+v", tr)
	}
	if len(tr.Vars) != 3 || tr.Vars["hub"] != "front-hub.rotY" {
		t.Fatalf("parsed vars = %+v", tr.Vars)
	}

	enc1, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	c2, err := cutscene.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse encoded: %v\n%s", err, enc1)
	}
	enc2, err := cutscene.Encode(c2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("round-trip mismatch:\n%s\n---\n%s", enc1, enc2)
	}
	// Verify vars keys are written in sorted order (aux, hub, z_var).
	s := string(enc1)
	iAux := strings.Index(s, "aux:")
	iHub := strings.Index(s, "hub:")
	iZ := strings.Index(s, "z_var:")
	if !(iAux > 0 && iAux < iHub && iHub < iZ) {
		t.Fatalf("vars keys not sorted in output:\n%s", s)
	}
}

func TestParseRefusesBadDriverTracks(t *testing.T) {
	base := `version: 2
kind: timeline
length: 4s
tracks:
  - id: wheel_spin
    kind: driver
    target: wheel
    property: rotZ
    expr: "-cart.x / 0.5"
    vars:
      hub: "front-hub.rotY"
    clips:
      - start: 0s
        duration: 4s
        easeIn: 200ms
        easeOut: 200ms
        hold: true
`
	cases := []struct {
		name  string
		yaml  string
		field string
		want  string
	}{
		{
			name:  "missing target",
			yaml:  strings.Replace(base, "    target: wheel\n", "", 1),
			field: "tracks[0].target",
			want:  "requires target",
		},
		{
			name:  "missing property",
			yaml:  strings.Replace(base, "    property: rotZ\n", "", 1),
			field: "tracks[0].property",
			want:  "requires property",
		},
		{
			name:  "missing expr",
			yaml:  strings.Replace(base, "    expr: \"-cart.x / 0.5\"\n", "", 1),
			field: "tracks[0].expr",
			want:  "requires expr",
		},
		{
			name:  "unknown bare property",
			yaml:  strings.Replace(base, "property: rotZ", "property: bogus", 1),
			field: "tracks[0].property",
			want:  "unknown property",
		},
		{
			name:  "out of scope light property",
			yaml:  strings.Replace(base, "property: rotZ", "property: light.intensity", 1),
			field: "tracks[0].property",
			want:  "unknown property",
		},
		{
			name:  "out of scope sprite.frame property",
			yaml:  strings.Replace(base, "property: rotZ", "property: sprite.frame", 1),
			field: "tracks[0].property",
			want:  "unknown property",
		},
		{
			name:  "flipX not a driver property",
			yaml:  strings.Replace(base, "property: rotZ", "property: flipX", 1),
			field: "tracks[0].property",
			want:  "unknown property",
		},
		{
			name:  "syntax error in expr reports column",
			yaml:  strings.Replace(base, `"-cart.x / 0.5"`, `"cart.x + * 2"`, 1),
			field: "tracks[0].expr",
			want:  "column 10",
		},
		{
			name:  "markers on driver track",
			yaml:  base + "    markers:\n      - {at: 1s, name: ping}\n",
			field: "tracks[0].markers",
			want:  "markers are only valid on signal tracks",
		},
		{
			name:  "reserved vars alias",
			yaml:  strings.Replace(base, "hub: \"front-hub.rotY\"", "t: \"front-hub.rotY\"", 1),
			field: "tracks[0].vars.t",
			want:  "invalid vars alias",
		},
		{
			name:  "invalid vars alias with hyphen",
			yaml:  strings.Replace(base, "hub: \"front-hub.rotY\"", "my-hub: \"front-hub.rotY\"", 1),
			field: "tracks[0].vars.my-hub",
			want:  "invalid vars alias",
		},
		{
			name:  "vars value without channel dot",
			yaml:  strings.Replace(base, "front-hub.rotY", "front-hub", 1),
			field: "tracks[0].vars.hub",
			want:  "<objectID>.<channel>",
		},
		{
			name:  "foreign clip field animation",
			yaml:  strings.Replace(base, "        hold: true\n", "        hold: true\n        animation: anims/a.animation.yaml\n", 1),
			field: "tracks[0].clips[0]",
			want:  "another track kind",
		},
		{
			name:  "foreign clip field location",
			yaml:  strings.Replace(base, "        hold: true\n", "        hold: true\n        location: x\n", 1),
			field: "tracks[0].clips[0]",
			want:  "another track kind",
		},
		{
			name:  "driver property refused on non-driver track",
			yaml:  "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: activation\n    target: wheel\n    property: x\n    clips:\n      - {start: 0s, duration: 1s}\n",
			field: "tracks[0].property",
			want:  "only valid on driver tracks",
		},
		{
			name:  "driver expr refused on non-driver track",
			yaml:  "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: activation\n    target: wheel\n    expr: \"1\"\n    clips:\n      - {start: 0s, duration: 1s}\n",
			field: "tracks[0].expr",
			want:  "only valid on driver tracks",
		},
		{
			name:  "driver vars refused on non-driver track",
			yaml:  "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: activation\n    target: wheel\n    vars:\n      a: \"cart.x\"\n    clips:\n      - {start: 0s, duration: 1s}\n",
			field: "tracks[0].vars",
			want:  "only valid on driver tracks",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cutscene.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("Parse succeeded, want error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("loaderr = %+v, want field %q (err=%v)", le, tc.field, err)
			}
		})
	}
}

func TestNewTimelinePlayerRefusesInvalidDriversAndCycles(t *testing.T) {
	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "a", Mesh: "box", Components: map[string]any{"stats": map[string]any{"hp": 100.0, "label": "hero"}}},
				{ID: "b", Mesh: "box"},
				{ID: "c", Mesh: "box"},
			},
		}},
	}

	cases := []struct {
		name     string
		yaml     string
		field    string
		wantSubs []string
	}{
		{
			name: "unknown target object",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: d0
    kind: driver
    target: ghost
    property: x
    expr: "a.x"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].target",
			wantSubs: []string{"ghost"},
		},
		{
			name: "unknown component channel on target",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: d0
    kind: driver
    target: a
    property: stats.mp
    expr: "t"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].property",
			wantSubs: []string{"stats.mp"},
		},
		{
			name: "non-numeric component channel on target",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: d0
    kind: driver
    target: a
    property: stats.label
    expr: "t"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].property",
			wantSubs: []string{"stats.label"},
		},
		{
			name: "unknown object in expr",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: d0
    kind: driver
    target: b
    property: x
    expr: "ghost.x + 1"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].expr",
			wantSubs: []string{"ghost.x"},
		},
		{
			name: "unknown channel in expr",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: d0
    kind: driver
    target: b
    property: x
    expr: "a.nope + 1"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].expr",
			wantSubs: []string{"a.nope"},
		},
		{
			name: "unknown object in vars",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: d0
    kind: driver
    target: b
    property: x
    expr: "g + 1"
    vars:
      g: "ghost.x"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].vars.g",
			wantSubs: []string{"ghost"},
		},
		{
			name: "unknown channel in vars",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: d0
    kind: driver
    target: b
    property: x
    expr: "g + 1"
    vars:
      g: "a.nope"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].vars.g",
			wantSubs: []string{"nope"},
		},
		{
			name: "non-number bool expr",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: d0
    kind: driver
    target: b
    property: x
    expr: "t > 1"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].expr",
			wantSubs: []string{"bool", "want number"},
		},
		{
			name: "non-number string expr",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: d0
    kind: driver
    target: b
    property: x
    expr: '"hello"'
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].expr",
			wantSubs: []string{"string", "want number"},
		},
		{
			name: "two-track driver cycle",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: drv_a
    kind: driver
    target: a
    property: x
    expr: "b.x + 1"
    clips: [{start: 0s, duration: 2s}]
  - id: drv_b
    kind: driver
    target: b
    property: x
    expr: "a.x + 1"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].expr",
			wantSubs: []string{"cycle", "drv_a", "drv_b"},
		},
		{
			name: "three-track driver cycle",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: drv_a
    kind: driver
    target: a
    property: x
    expr: "b.x + 1"
    clips: [{start: 0s, duration: 2s}]
  - id: drv_b
    kind: driver
    target: b
    property: x
    expr: "c.x + 1"
    clips: [{start: 0s, duration: 2s}]
  - id: drv_c
    kind: driver
    target: c
    property: x
    expr: "a.x + 1"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].expr",
			wantSubs: []string{"cycle", "drv_a", "drv_b", "drv_c"},
		},
		{
			name: "direct self-cycle without self keyword",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: self_loop
    kind: driver
    target: a
    property: x
    expr: "a.x + 1"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].expr",
			wantSubs: []string{"cycle", "self_loop"},
		},
		{
			name: "cycle through vars alias",
			yaml: `version: 2
kind: timeline
length: 2s
tracks:
  - id: via_alias_a
    kind: driver
    target: a
    property: x
    expr: "bx + 1"
    vars:
      bx: "b.x"
    clips: [{start: 0s, duration: 2s}]
  - id: via_alias_b
    kind: driver
    target: b
    property: x
    expr: "a.x + 1"
    clips: [{start: 0s, duration: 2s}]
`,
			field:    "tracks[0].expr",
			wantSubs: []string{"cycle", "via_alias_a", "via_alias_b"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := cutscene.Parse([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("Parse failed unexpectedly: %v", err)
			}
			_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: sceneDoc})
			if err == nil {
				t.Fatal("NewTimelinePlayer succeeded, want error")
			}
			for _, sub := range tc.wantSubs {
				if !strings.Contains(err.Error(), sub) {
					t.Fatalf("error = %v, want substring %q", err, sub)
				}
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("loaderr = %+v, want field %q (err=%v)", le, tc.field, err)
			}
		})
	}
}

func TestDriverCartWheelRepro2DAnd3D(t *testing.T) {
	c, err := cutscene.Parse([]byte(cartReproCutsceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sampleTimes := []time.Duration{
		0,
		time.Second,
		2500 * time.Millisecond,
		4 * time.Second,
	}

	t.Run("2D", func(t *testing.T) {
		doc := cartSceneDoc2D()
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Doc: doc,
			FS:  driverTestFS(),
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer 2D: %v", err)
		}
		cart := findDocObj(t, doc, "cart")
		wheel := findDocObj(t, doc, "wheel")
		for _, at := range sampleTimes {
			tl.Seek(at)
			wantRotZ := -cart.X / 0.5
			if math.Abs(float64(wheel.X-cart.X)) > 1e-5 {
				t.Fatalf("t=%v: wheel.X = %v, want %v", at, wheel.X, cart.X)
			}
			if math.Abs(float64(wheel.RotZ-wantRotZ)) > 1e-5 {
				t.Fatalf("t=%v: wheel.RotZ = %v, want %v", at, wheel.RotZ, wantRotZ)
			}
		}
	})

	t.Run("3D", func(t *testing.T) {
		doc := cartSceneDoc3D()
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("scenemodel.Build: %v", err)
		}
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
			FS:      driverTestFS(),
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer 3D: %v", err)
		}
		cart := findDocObj(t, doc, "cart")
		wheel := findDocObj(t, doc, "wheel")
		wheelNode := built.Objects["wheel"]
		for _, at := range sampleTimes {
			tl.Seek(at)
			wantRotZ := -cart.X / 0.5
			if math.Abs(float64(wheel.X-cart.X)) > 1e-5 {
				t.Fatalf("t=%v: wheel.X = %v, want %v", at, wheel.X, cart.X)
			}
			if math.Abs(float64(wheel.RotZ-wantRotZ)) > 1e-5 {
				t.Fatalf("t=%v: wheel.RotZ = %v, want %v", at, wheel.RotZ, wantRotZ)
			}
			wantLocal := sceneformat.ObjectLocalTransform3D(wheel)
			if wheelNode.Local.Pos.Sub(wantLocal.Pos).Len() > 1e-5 {
				t.Fatalf("t=%v: node Pos = %v, want %v", at, wheelNode.Local.Pos, wantLocal.Pos)
			}
			dot := math.Abs(float64(wheelNode.Local.Rot.Dot(wantLocal.Rot)))
			if 1-dot > 1e-5 {
				t.Fatalf("t=%v: node Rot = %v, want %v (|dot|=%v)", at, wheelNode.Local.Rot, wantLocal.Rot, dot)
			}
			if wheelNode.Local.Scale.Sub(wantLocal.Scale).Len() > 1e-5 {
				t.Fatalf("t=%v: node Scale = %v, want %v", at, wheelNode.Local.Scale, wantLocal.Scale)
			}
		}
	})
}

func TestDriverDependencyChainReverseOrderAndFileOrderTies(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "a", X: 3},
				{ID: "b", X: 0},
				{ID: "c", X: 0},
				{ID: "tie", X: 1},
			},
		}},
	}
	// Declared in reverse dependency order: c depends on b, b depends on a.
	// Also two drivers targeting tie.x in file order: first sets 10, second adds 5 via self.
	raw := `version: 2
kind: timeline
length: 2s
tracks:
  - id: drive_c
    kind: driver
    target: c
    property: x
    expr: "b.x * 2"
    clips: [{start: 0s, duration: 2s}]
  - id: drive_b
    kind: driver
    target: b
    property: x
    expr: "a.x + 1"
    clips: [{start: 0s, duration: 2s}]
  - id: tie_first
    kind: driver
    target: tie
    property: x
    expr: "10"
    clips: [{start: 0s, duration: 2s}]
  - id: tie_second
    kind: driver
    target: tie
    property: x
    expr: "self + 5"
    clips: [{start: 0s, duration: 2s}]
`
	c, err := cutscene.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(time.Second)
	b := findDocObj(t, doc, "b")
	co := findDocObj(t, doc, "c")
	tie := findDocObj(t, doc, "tie")
	if b.X != 4 {
		t.Fatalf("b.X = %v, want 4", b.X)
	}
	if co.X != 8 {
		t.Fatalf("c.X = %v, want 8", co.X)
	}
	if tie.X != 15 {
		t.Fatalf("tie.X = %v, want 15", tie.X)
	}
}

func TestDriverSelfLayersOverAnimationAndMathFunctions(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cart", X: 0, Components: map[string]any{"stats": map[string]any{"energy": 10.0}}},
				{ID: "front-hub", RotY: 2.0},
				{ID: "math_obj", X: 0, Y: 0, Rotation: 0, ScaleX: nil},
			},
		}},
	}
	anim := &resource.Animation{
		Type:    "animation",
		Version: 1,
		Length:  4,
		Tracks: []resource.Track{{
			Target:   "cart",
			Property: "x",
			Keys:     []resource.Key{{Time: 0, Value: 10}, {Time: 4, Value: 10}},
		}},
	}
	raw := `version: 2
kind: timeline
length: 4s
tracks:
  - id: base_anim
    kind: animation
    target: cart
    clips: [{start: 0s, duration: 4s, animation: anims/base.animation.yaml}]
  - id: wobble
    kind: driver
    target: cart
    property: x
    expr: "self + 0.1 * sin(t * 6)"
    clips: [{start: 0s, duration: 4s}]
  - id: energy_drv
    kind: driver
    target: cart
    property: stats.energy
    expr: "self + hub * 2 + mod(-1, 3)"
    vars:
      hub: "front-hub.rotY"
    clips: [{start: 1s, duration: 3s}]
  - id: math_check
    kind: driver
    target: math_obj
    property: x
    expr: "cos(0) + tan(0) + atan2(0, 1) + sqrt(9) + pow(2, 3) + lerp(10, 20, 0.25) + floor(pi) + abs(-1) + clamp(5, 0, 2) + local"
    clips: [{start: 1s, duration: 3s}]
`
	c, err := cutscene.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Doc: doc,
		LoadAnimation: func(string) (*resource.Animation, error) {
			return anim, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(2 * time.Second)
	cart := findDocObj(t, doc, "cart")
	wantCartX := 10.0 + 0.1*math.Sin(2.0*6.0)
	if math.Abs(float64(cart.X)-wantCartX) > 1e-5 {
		t.Fatalf("cart.X = %v, want %v", cart.X, wantCartX)
	}
	// energy = 10 + 2*2 + mod(-1, 3) = 10 + 4 + 2 = 16
	energy := cart.Components["stats"].(map[string]any)["energy"].(float64)
	if math.Abs(energy-16.0) > 1e-5 {
		t.Fatalf("cart.stats.energy = %v, want 16", energy)
	}
	// math_obj.x = 1 + 0 + 0 + 3 + 8 + 12.5 + 3 + 1 + 2 + 1(local at t=2s, start=1s) = 31.5
	mathObj := findDocObj(t, doc, "math_obj")
	if math.Abs(float64(mathObj.X)-31.5) > 1e-5 {
		t.Fatalf("math_obj.X = %v, want 31.5", mathObj.X)
	}

	// Verify Reset restores component fields too.
	tl.Reset()
	energyAfterReset := cart.Components["stats"].(map[string]any)["energy"].(float64)
	if energyAfterReset != 10.0 {
		t.Fatalf("after Reset cart.stats.energy = %v, want 10", energyAfterReset)
	}
}

func TestDriverWritesAllNumericComponentTypes(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{{
				ID: "target",
				Components: map[string]any{"values": map[string]any{
					"i8": int8(0), "i16": int16(0), "i32": int32(0), "i64": int64(0),
					"u8": uint8(0), "u16": uint16(0), "u32": uint32(0), "u64": uint64(0), "u": uint(0),
				}},
			}},
		}},
	}
	raw := `version: 2
kind: timeline
length: 1s
tracks:
  - kind: driver
    target: target
    property: values.i8
    expr: "-8"
    clips: [{start: 0s, duration: 1s}]
  - kind: driver
    target: target
    property: values.i16
    expr: "-16"
    clips: [{start: 0s, duration: 1s}]
  - kind: driver
    target: target
    property: values.i32
    expr: "-32"
    clips: [{start: 0s, duration: 1s}]
  - kind: driver
    target: target
    property: values.i64
    expr: "-64"
    clips: [{start: 0s, duration: 1s}]
  - kind: driver
    target: target
    property: values.u8
    expr: "8"
    clips: [{start: 0s, duration: 1s}]
  - kind: driver
    target: target
    property: values.u16
    expr: "16"
    clips: [{start: 0s, duration: 1s}]
  - kind: driver
    target: target
    property: values.u32
    expr: "32"
    clips: [{start: 0s, duration: 1s}]
  - kind: driver
    target: target
    property: values.u64
    expr: "64"
    clips: [{start: 0s, duration: 1s}]
  - kind: driver
    target: target
    property: values.u
    expr: "1"
    clips: [{start: 0s, duration: 1s}]
`
	c, err := cutscene.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(500 * time.Millisecond)
	values := findDocObj(t, doc, "target").Components["values"].(map[string]any)
	want := map[string]any{
		"i8": int8(-8), "i16": int16(-16), "i32": int32(-32), "i64": int64(-64),
		"u8": uint8(8), "u16": uint16(16), "u32": uint32(32), "u64": uint64(64), "u": uint(1),
	}
	for key, expected := range want {
		if got := values[key]; got != expected {
			t.Errorf("values.%s = %#v (%T), want %#v (%T)", key, got, got, expected, expected)
		}
	}
}

func TestDriverEaseInEaseOutAndHoldFalse(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "box", X: 2},
			},
		}},
	}
	raw := `version: 2
kind: timeline
length: 4s
tracks:
  - id: drv
    kind: driver
    target: box
    property: x
    expr: "12"
    clips:
      - start: 1s
        duration: 2s
        easeIn: 500ms
        easeOut: 500ms
        hold: false
`
	c, err := cutscene.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc})
	if err != nil {
		t.Fatal(err)
	}
	box := findDocObj(t, doc, "box")

	checks := []struct {
		at   time.Duration
		want float32
	}{
		{500 * time.Millisecond, 2},   // before clip
		{1000 * time.Millisecond, 2},  // start of easeIn (weight 0)
		{1250 * time.Millisecond, 7},  // mid easeIn (weight 0.5 -> lerp(2, 12, 0.5) = 7)
		{2000 * time.Millisecond, 12}, // full weight
		{2750 * time.Millisecond, 7},  // mid easeOut (weight 0.5 -> 7)
		{3000 * time.Millisecond, 2},  // at end with hold: false -> undriven 2
		{3500 * time.Millisecond, 2},  // past end with hold: false -> undriven 2
	}
	for _, tc := range checks {
		tl.Seek(tc.at)
		if math.Abs(float64(box.X-tc.want)) > 1e-5 {
			t.Fatalf("at %v: box.X = %v, want %v", tc.at, box.X, tc.want)
		}
	}
}

func TestDriverSeekDeterminismAndResetRestores(t *testing.T) {
	c, err := cutscene.Parse([]byte(cartReproCutsceneYAML))
	if err != nil {
		t.Fatal(err)
	}

	docStepped := cartSceneDoc3D()
	builtStepped, err := scenemodel.Build(docStepped, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	tlStepped, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtStepped, Doc: docStepped},
		FS:      driverTestFS(),
	})
	if err != nil {
		t.Fatal(err)
	}
	initWheelLocal := builtStepped.Objects["wheel"].Local

	// Step forward and scrub to arbitrary times before landing at 2.5s.
	tlStepped.Play()
	for range 120 {
		tlStepped.Update(16 * time.Millisecond)
	}
	tlStepped.Seek(3800 * time.Millisecond)
	tlStepped.Seek(500 * time.Millisecond)
	tlStepped.Seek(2500 * time.Millisecond)

	docFresh := cartSceneDoc3D()
	builtFresh, err := scenemodel.Build(docFresh, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	tlFresh, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtFresh, Doc: docFresh},
		FS:      driverTestFS(),
	})
	if err != nil {
		t.Fatal(err)
	}
	tlFresh.Seek(2500 * time.Millisecond)

	wS := findDocObj(t, docStepped, "wheel")
	wF := findDocObj(t, docFresh, "wheel")
	if wS.X != wF.X || wS.RotZ != wF.RotZ {
		t.Fatalf("stepped+seek wheel (%v, %v) != fresh seek (%v, %v)", wS.X, wS.RotZ, wF.X, wF.RotZ)
	}
	if builtStepped.Objects["wheel"].Local != builtFresh.Objects["wheel"].Local {
		t.Fatalf("stepped+seek node %+v != fresh seek node %+v", builtStepped.Objects["wheel"].Local, builtFresh.Objects["wheel"].Local)
	}

	tlStepped.Reset()
	if wS.X != 0 || wS.RotZ != 0 {
		t.Fatalf("after Reset wheel doc = (%v, %v), want (0, 0)", wS.X, wS.RotZ)
	}
	if builtStepped.Objects["wheel"].Local != initWheelLocal {
		t.Fatalf("after Reset wheel node = %+v, want %+v", builtStepped.Objects["wheel"].Local, initWheelLocal)
	}
}

func TestDriverRunsBeforeIKInSameFrame(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "rig",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:   "upper",
					Mesh: "box",
					Children: []sceneformat.ObjectDoc{{
						ID:   "lower",
						Y:    -1,
						Mesh: "box",
						Children: []sceneformat.ObjectDoc{{
							ID:   "end",
							Y:    -1,
							Mesh: "sphere",
						}},
					}},
				},
				{ID: "goal", X: 0, Y: -1.5, PosZ: 0, Mesh: "sphere"},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := `version: 2
kind: timeline
length: 2s
tracks:
  - id: move_goal_x
    kind: driver
    target: goal
    property: x
    expr: "0.8 * t / 2"
    clips: [{start: 0s, duration: 2s}]
  - id: move_goal_y
    kind: driver
    target: goal
    property: y
    expr: "-1.2"
    clips: [{start: 0s, duration: 2s}]
  - id: arm_ik
    kind: ik
    upper: upper
    lower: lower
    end: end
    clips:
      - start: 0s
        duration: 2s
        target: goal
        pole: [0, 0, 2]
`
	c, err := cutscene.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, at := range []time.Duration{0, time.Second, 2 * time.Second} {
		tl.Seek(at)
		endPos := built.Objects["end"].WorldTransform().Pos
		goalPos := built.Objects["goal"].WorldTransform().Pos
		wantGoal := math3d.Vec3{X: float32(0.8 * at.Seconds() / 2), Y: -1.2, Z: 0}
		if goalPos.Sub(wantGoal).Len() > 1e-4 {
			t.Fatalf("t=%v: goalPos = %v, want %v", at, goalPos, wantGoal)
		}
		if endPos.Sub(goalPos).Len() > 1e-3 {
			t.Fatalf("t=%v: IK endPos = %v did not reach driven goalPos = %v in same frame", at, endPos, goalPos)
		}
	}
}

func TestDriverRunsBeforeCamera3DInSameFrame(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "prop", X: 0, Y: 0, PosZ: 0, Mesh: "box"},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	raw := `version: 2
kind: timeline
length: 2s
tracks:
  - id: slide_prop
    kind: driver
    target: prop
    property: x
    expr: "4 * t"
    clips: [{start: 0s, duration: 2s}]
  - id: cam
    kind: camera
    clips:
      - start: 0s
        duration: 2s
        action: shot
        pos: [0, 2, 10]
        target: prop
        fov: 50
`
	c, err := cutscene.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(time.Second)
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D returned false")
	}
	// At t=1s, prop is at (4, 0, 0). Camera at (0, 2, 10) must look directly at (4, 0, 0).
	toProp := math3d.Vec3{X: 4, Y: 0, Z: 0}.Sub(cam.Pos).Norm()
	fwd := cam.Rot.RotateVec3(math3d.Vec3Forward()).Norm()
	if dot := fwd.Dot(toProp); dot < 0.9999 {
		t.Fatalf("camera forward = %v, want direction to driven prop %v (dot=%v)", fwd, toProp, dot)
	}
}

func TestDriverRuntimeErrorLeavesUndrivenAndReportsOnce(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "wheel", X: 7, Y: 3},
			},
		}},
	}
	raw := `version: 2
kind: timeline
length: 2s
tracks:
  - id: div_zero
    kind: driver
    target: wheel
    property: x
    expr: "1 / (t - t)"
    clips: [{start: 0s, duration: 2s}]
  - id: neg_sqrt
    kind: driver
    target: wheel
    property: y
    expr: "sqrt(-1)"
    clips: [{start: 0s, duration: 2s}]
`
	c, err := cutscene.Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	var errs []error
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Doc:     doc,
		OnError: func(e error) { errs = append(errs, e) },
	})
	if err != nil {
		t.Fatal(err)
	}
	wheel := findDocObj(t, doc, "wheel")
	tl.Seek(500 * time.Millisecond)
	tl.Seek(time.Second)
	tl.Seek(1500 * time.Millisecond)

	if wheel.X != 7 || wheel.Y != 3 {
		t.Fatalf("wheel = (%v, %v), want undriven (7, 3)", wheel.X, wheel.Y)
	}
	// Each failing driver track reports once until Reset.
	if len(errs) != 2 {
		t.Fatalf("OnError count = %d (%v), want 2", len(errs), errs)
	}
	tl.Reset()
	tl.Seek(time.Second)
	if len(errs) != 4 {
		t.Fatalf("OnError count after Reset + Seek = %d, want 4", len(errs))
	}
}

// TestDriverCartWheelGolden renders the issue #3254 cart+wheel repro at t = 2s and t = 2.5s through scenemodel.Renderer on the software GPU and compares them against testdata/golden/driver_cart_2s.png and driver_cart_2500ms.png. UPDATE_GOLDEN=1 rewrites the references.
func TestDriverCartWheelGolden(t *testing.T) {
	const (
		width  = 160
		height = 100
	)
	doc := cartSceneDoc3D()
	doc.Layers[0].Objects[0].Tint = "#64748b" // floor
	doc.Layers[0].Objects[1].Tint = "#3b82f6" // cart
	doc.Layers[0].Objects[2].Tint = "#334155" // wheel
	// Add a bright spoke bar child on the wheel so its axle rotation is visible in the render.
	sx, sy, sz := float32(0.16), float32(1.15), float32(0.9)
	doc.Layers[0].Objects[2].Children = []sceneformat.ObjectDoc{{
		ID:     "wheel_spoke",
		ScaleX: &sx,
		ScaleY: &sy,
		ScaleZ: &sz,
		Mesh:   "box",
		Tint:   "#f59e0b",
	}}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })

	c, err := cutscene.Parse([]byte(cartReproCutsceneYAML + `  - id: cam
    kind: camera
    clips:
      - {start: 0s, duration: 4s, action: shot, pos: [0, 1.8, 4.8], target: cart, fov: 45}
`))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Built:    built,
			Renderer: r,
			Doc:      doc,
			Aspect:   float32(width) / float32(height),
		},
		FS: driverTestFS(),
	})
	if err != nil {
		t.Fatal(err)
	}

	cart := findDocObj(t, doc, "cart")
	wheel := findDocObj(t, doc, "wheel")
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72}, Intensity: 0.35},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.9, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.0,
		}},
	}
	for _, frame := range []struct {
		name string
		at   time.Duration
	}{
		{"driver_cart_2s", 2 * time.Second},
		{"driver_cart_2500ms", 2500 * time.Millisecond},
	} {
		tl.Seek(frame.at)
		if math.Abs(float64(wheel.X-cart.X)) > 1e-5 {
			t.Fatalf("%s: wheel.X = %v, want %v", frame.name, wheel.X, cart.X)
		}
		if wantRotZ := -cart.X / 0.5; math.Abs(float64(wheel.RotZ-wantRotZ)) > 1e-5 {
			t.Fatalf("%s: wheel.RotZ = %v, want %v", frame.name, wheel.RotZ, wantRotZ)
		}
		cam, ok := tl.Camera3D()
		if !ok {
			t.Fatal("Camera3D returned false")
		}
		if _, err := r.Prepare(&cam, lights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "cutscene.driver.golden",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x1e293b)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		assertGolden3D(t, gametest.GoldenPath("", frame.name), img)
	}
}
