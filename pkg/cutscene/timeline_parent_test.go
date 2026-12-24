package cutscene_test

import (
	"bytes"
	"errors"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func pickupReproSceneDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "table", Mesh: "box",
					Y: 0.5, ScaleX: f32Ptr(2), ScaleZ: f32Ptr(1),
					Tint: "#8b6b4a",
				},
				{
					ID: "cup", Mesh: "cylinder",
					X: 0.5, Y: 1.15, ScaleX: f32Ptr(0.2), ScaleY: f32Ptr(0.3), ScaleZ: f32Ptr(0.2),
					Tint: "#ef4444",
				},
				{
					ID: "hand", Mesh: "sphere",
					X: 0.5, Y: 1.45, ScaleX: f32Ptr(0.25), ScaleY: f32Ptr(0.25), ScaleZ: f32Ptr(0.25),
					Tint: "#38bdf8",
				},
			},
		}},
	}
}

const pickupReproCutsceneYAML = `version: 2
kind: timeline
scene: scenes/pickup.scene.yaml
length: 3s
tracks:
  - id: hand
    kind: actor
    target: hand
    clips:
      - id: carry
        start: 1s
        duration: 1s
        easing: easeInOut
        action: move3d
        toPos: [-1.5, 2, 0.5]
  - id: carry_cup
    kind: parent
    target: cup
    clips:
      - id: held
        start: 1s
        duration: 1s
        parent: hand
        hold: true
`

func assertMat4Near(t *testing.T, label string, got, want math3d.Mat4, tol float32) {
	t.Helper()
	for i := range 16 {
		if d := float32(math.Abs(float64(got[i] - want[i]))); !(d <= tol) || math.IsNaN(float64(got[i])) {
			t.Fatalf("%s: mat[%d] = %v, want %v (diff %v > %v)\ngot:  %v\nwant: %v", label, i, got[i], want[i], d, tol, got, want)
		}
	}
}

func docWorldMatrix(doc *sceneformat.SceneDoc, id string) math3d.Mat4 {
	var objs = make(map[string]*sceneformat.ObjectDoc)
	var parents = make(map[string]*sceneformat.ObjectDoc)
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, parent *sceneformat.ObjectDoc) bool {
			objs[o.ID] = o
			if parent != nil {
				parents[o.ID] = parent
			}
			return true
		})
	}
	world := math3d.Mat4Identity()
	for cur := objs[id]; cur != nil; cur = parents[cur.ID] {
		world = sceneformat.ObjectLocalTransform3D(cur).ToMat4().Mul(world)
	}
	return world
}

func buildScene3D(t *testing.T, doc *sceneformat.SceneDoc) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return built
}

func TestParentTrackParseEncodeRoundTrip(t *testing.T) {
	if !cutscene.IsBuiltinTrackKind(cutscene.TrackParent) || !slices.Contains(cutscene.TrackKinds(), cutscene.TrackParent) {
		t.Fatalf("parent is not listed as a built-in track kind: %v", cutscene.TrackKinds())
	}
	const src = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/pickup.scene.yaml
length: 4s
tracks:
  - id: carry_cup
    kind: parent
    target: cup
    clips:
      - id: keep_default
        start: 0s
        duration: 1s
        hold: true
        parent: hand
      - id: keep_explicit
        start: 1s
        duration: 1s
        parent: hand
        keepWorld: true
      - id: snap_offset
        start: 2s
        duration: 1s
        pos: [0, -0.3, 0.1]
        euler: [10, 90, -5]
        parent: hand_b
        keepWorld: false
`
	c, err := cutscene.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(c.Tracks) != 1 || c.Tracks[0].Kind != cutscene.TrackParent || c.Tracks[0].Target != "cup" {
		t.Fatalf("parsed track = %+v", c.Tracks)
	}
	clips := c.Tracks[0].Clips
	if clips[0].KeepWorld != nil || !clips[0].EffectiveKeepWorld() || clips[0].Hold == nil || !*clips[0].Hold || clips[0].Parent != "hand" {
		t.Fatalf("clip 0 = %+v", clips[0])
	}
	if clips[1].KeepWorld == nil || !*clips[1].KeepWorld || !clips[1].EffectiveKeepWorld() {
		t.Fatalf("clip 1 = %+v", clips[1])
	}
	if clips[2].KeepWorld == nil || *clips[2].KeepWorld || clips[2].EffectiveKeepWorld() || clips[2].Pos == nil || clips[2].Euler == nil {
		t.Fatalf("clip 2 = %+v", clips[2])
	}
	encoded, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, []byte(src)) {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, src)
	}
	c2, err := cutscene.Parse(encoded)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	encoded2, err := cutscene.Encode(c2)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if !bytes.Equal(encoded2, encoded) {
		t.Fatalf("second Encode differs from first")
	}
}

func TestParentTrackParseRefusals(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 2s\ntracks:\n"
	const track = "  - kind: parent\n    target: cup\n    clips:\n"
	cases := []struct {
		name  string
		yaml  string
		field string
	}{
		{"missing track target", head + "  - kind: parent\n    clips:\n      - {start: 0s, duration: 1s, parent: hand}\n", "tracks[0].target"},
		{"blank track target", head + "  - kind: parent\n    target: '  '\n    clips:\n      - {start: 0s, duration: 1s, parent: hand}\n", "tracks[0].target"},
		{"missing clip parent", head + track + "      - {start: 0s, duration: 1s}\n", "tracks[0].clips[0].parent"},
		{"blank clip parent", head + track + "      - {start: 0s, duration: 1s, parent: '  '}\n", "tracks[0].clips[0].parent"},
		{"overlapping clips", head + track + "      - {start: 0s, duration: 1.5s, parent: hand}\n      - {start: 1s, duration: 1s, parent: hand}\n", "tracks[0].clips[1].start"},
		{"pos with default keepWorld", head + track + "      - {start: 0s, duration: 1s, parent: hand, pos: [0, 1, 0]}\n", "tracks[0].clips[0].pos"},
		{"pos with keepWorld true", head + track + "      - {start: 0s, duration: 1s, parent: hand, keepWorld: true, pos: [0, 1, 0]}\n", "tracks[0].clips[0].pos"},
		{"euler with default keepWorld", head + track + "      - {start: 0s, duration: 1s, parent: hand, euler: [0, 90, 0]}\n", "tracks[0].clips[0].euler"},
		{"euler with keepWorld true", head + track + "      - {start: 0s, duration: 1s, parent: hand, keepWorld: true, euler: [0, 90, 0]}\n", "tracks[0].clips[0].euler"},
		{"non-finite pos", head + track + "      - {start: 0s, duration: 1s, parent: hand, keepWorld: false, pos: [.nan, 0, 0]}\n", "tracks[0].clips[0].pos[0]"},
		{"non-finite euler", head + track + "      - {start: 0s, duration: 1s, parent: hand, keepWorld: false, euler: [0, .inf, 0]}\n", "tracks[0].clips[0].euler[1]"},
		{"parent after 2D track", head + "  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: walk, toX: 1}\n  - kind: parent\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, parent: hand}\n", "tracks[1].kind"},
		{"2D track after parent", head + track + "      - {start: 0s, duration: 1s, parent: hand}\n  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: walk, toX: 1}\n", "tracks[1].clips[0].action"},
		{"easing on parent clip", head + track + "      - {start: 0s, duration: 1s, parent: hand, easing: easeIn}\n", "tracks[0].clips[0]"},
		{"easeIn on parent clip", head + track + "      - {start: 0s, duration: 1s, parent: hand, easeIn: 100ms}\n", "tracks[0].clips[0]"},
		{"target on parent clip", head + track + "      - {start: 0s, duration: 1s, parent: hand, target: cup}\n", "tracks[0].clips[0]"},
		{"parent field on actor clip", head + "  - kind: actor\n    target: hand\n    clips:\n      - {start: 0s, duration: 1s, action: move3d, toPos: [1, 0, 0], parent: cup}\n", "tracks[0].clips[0]"},
		{"keepWorld on actor clip", head + "  - kind: actor\n    target: hand\n    clips:\n      - {start: 0s, duration: 1s, action: move3d, toPos: [1, 0, 0], keepWorld: false}\n", "tracks[0].clips[0]"},
		{"parent field on camera clip", head + "  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, action: shot, pos: [0, 1, 5], lookAt: [0, 0, 0], parent: hand}\n", "tracks[0].clips[0]"},
		{"parent field on ik clip", head + "  - kind: ik\n    upper: a\n    lower: b\n    end: c\n    clips:\n      - {start: 0s, duration: 1s, targetPos: [0, 1, 0], pole: [0, 0, 1], parent: hand}\n", "tracks[0].clips[0]"},
		{"parent field on aim clip", head + "  - kind: aim\n    target: head\n    clips:\n      - {start: 0s, duration: 1s, targetPos: [0, 1, 0], parent: hand}\n", "tracks[0].clips[0]"},
		{"parent field on splineik clip", head + "  - kind: splineik\n    chain: [a, b]\n    clips:\n      - {start: 0s, duration: 1s, path: p, parent: hand}\n", "tracks[0].clips[0]"},
		{"parent field on animation clip", head + "  - kind: animation\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, animation: anims/a.anim.yaml, parent: hand}\n", "tracks[0].clips[0]"},
		{"parent field on control clip", head + "  - kind: control\n    clips:\n      - {start: 0s, duration: 1s, cutscene: cutscenes/sub.cutscene.yaml, parent: hand}\n", "tracks[0].clips[0]"},
		{"parent field on copy clip", head + "  - kind: copy\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, target: hand, location: xz, parent: hand}\n", "tracks[0].clips[0]"},
		{"keepWorld on driver clip", head + "  - kind: driver\n    target: cup\n    property: x\n    expr: 't'\n    clips:\n      - {start: 0s, duration: 1s, keepWorld: false}\n", "tracks[0].clips[0]"},
		{"parent field on ragdoll clip", head + "  - kind: ragdoll\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, parent: hand}\n", "tracks[0].clips[0]"},
		{"copy location on parent clip", head + track + "      - {start: 0s, duration: 1s, parent: hand, location: xz}\n", "tracks[0].clips[0]"},
		{"ragdoll velocity on parent clip", head + track + "      - {start: 0s, duration: 1s, parent: hand, velocity: [1, 0, 0]}\n", "tracks[0].clips[0]"},
		{"animation clipOffset on parent clip", head + track + "      - {start: 0s, duration: 1s, parent: hand, clipOffset: 100ms}\n", "tracks[0].clips[0]"},
		{"animation blend on parent clip", head + track + "      - {start: 0s, duration: 1s, parent: hand, blend: add}\n", "tracks[0].clips[0].blend"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cutscene.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("Parse accepted %s", tc.name)
			}
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want field %q", err, tc.field)
			}
		})
	}
}

func TestNewTimelinePlayerParentRefusals(t *testing.T) {
	sceneWithHierarchy := func() *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: 4,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "cup", Mesh: "cylinder", X: 0.5, Y: 1.15,
						Children: []sceneformat.ObjectDoc{
							{ID: "lid", Mesh: "box", Y: 0.2},
						},
					},
					{ID: "hand", Mesh: "sphere", X: 0.5, Y: 1.45},
					{ID: "hand_b", Mesh: "sphere", X: 1.5, Y: 1.45},
					{ID: "singular", Mesh: "box", ScaleX: f32Ptr(0)},
					{
						ID: "nonuniform_root", Mesh: "box", ScaleX: f32Ptr(2),
						Children: []sceneformat.ObjectDoc{
							{ID: "sheared_parent", Mesh: "box", RotY: math3d.DegToRad(45)},
							{ID: "child_under_nonuniform", Mesh: "box"},
						},
					},
					{ID: "rot_parent", Mesh: "box", RotY: math3d.DegToRad(45)},
					{ID: "nonuniform_parent", Mesh: "box", ScaleX: f32Ptr(2)},
				},
			}},
		}
	}

	const head = "version: 2\nkind: timeline\nlength: 2s\ntracks:\n"
	cases := []struct {
		name  string
		yaml  string
		field string
		want  string
	}{
		{
			"missing target",
			head + "  - kind: parent\n    target: ghost\n    clips:\n      - {start: 0s, duration: 1s, parent: hand}\n",
			"tracks[0].target", "no object",
		},
		{
			"missing parent",
			head + "  - kind: parent\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, parent: ghost}\n",
			"tracks[0].clips[0].parent", "no parent object",
		},
		{
			"self cycle",
			head + "  - kind: parent\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, parent: cup}\n",
			"tracks[0].clips[0].parent", "cycle",
		},
		{
			"descendant cycle",
			head + "  - kind: parent\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, parent: lid}\n",
			"tracks[0].clips[0].parent", "cycle",
		},
		{
			"cross-track simultaneous cycle",
			head + "  - kind: parent\n    target: hand\n    clips:\n      - {start: 0s, duration: 1s, parent: hand_b}\n  - kind: parent\n    target: hand_b\n    clips:\n      - {start: 0s, duration: 1s, parent: hand}\n",
			"tracks[1].clips[0].parent", "cycle",
		},
		{
			"singular parent",
			head + "  - kind: parent\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, parent: singular}\n",
			"tracks[0].clips[0].parent", "singular",
		},
		{
			"sheared parent world matrix",
			head + "  - kind: parent\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, parent: sheared_parent}\n",
			"tracks[0].clips[0].parent", "cannot be decomposed",
		},
		{
			"parent sheared under child authored parent",
			head + "  - kind: parent\n    target: child_under_nonuniform\n    clips:\n      - {start: 0s, duration: 1s, parent: rot_parent}\n",
			"tracks[0].clips[0].parent", "cannot be decomposed",
		},
		{
			"keepWorld false euler shears under non-uniform parent",
			head + "  - kind: parent\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, parent: nonuniform_parent, keepWorld: false, euler: [0, 45, 0]}\n",
			"tracks[0].clips[0].parent", "cannot be decomposed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := cutscene.Parse([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			for _, mode := range []string{"built", "doc"} {
				var target cutscene.TimelineTarget
				if mode == "built" {
					target = cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildScene3D(t, sceneWithHierarchy())}}
				} else {
					target = cutscene.TimelineTarget{Doc: sceneWithHierarchy()}
				}
				_, err = cutscene.NewTimelinePlayer(c, target)
				if err == nil {
					t.Fatalf("%s: NewTimelinePlayer accepted %s", mode, tc.name)
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("%s: NewTimelinePlayer error = %v, want substring %q", mode, err, tc.want)
				}
				assertTimelineField(t, err, tc.field)
			}
		})
	}

	t.Run("2D scene version 2 refused", func(t *testing.T) {
		c, err := cutscene.Parse([]byte(head + "  - kind: parent\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, parent: hand}\n"))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Doc: &sceneformat.SceneDoc{Version: 2, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "cup"}, {ID: "hand"}}}}},
		})
		if err == nil || !strings.Contains(err.Error(), "parent tracks") {
			t.Fatalf("NewTimelinePlayer error = %v, want parent dimension/version error", err)
		}
		assertTimelineField(t, err, "tracks[0].kind")
	})

	t.Run("player without scene succeeds", func(t *testing.T) {
		c, err := cutscene.Parse([]byte(pickupReproCutsceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{})
		if err != nil {
			t.Fatalf("NewTimelinePlayer without scene: %v", err)
		}
		tl.Seek(1500 * time.Millisecond)
		tl.Reset()
	})
}

func TestParentTrackPickupHoldSeekAndReset(t *testing.T) {
	c, err := cutscene.Parse([]byte(pickupReproCutsceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	for _, mode := range []string{"built", "doc"} {
		t.Run(mode, func(t *testing.T) {
			docSeek := pickupReproSceneDoc()
			docStep := pickupReproSceneDoc()
			var builtSeek, builtStep *scenemodel.Built
			var targetSeek, targetStep cutscene.TimelineTarget
			if mode == "built" {
				builtSeek = buildScene3D(t, docSeek)
				builtStep = buildScene3D(t, docStep)
				targetSeek = cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: builtSeek}}
				targetStep = cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: builtStep}}
			} else {
				targetSeek = cutscene.TimelineTarget{Doc: docSeek}
				targetStep = cutscene.TimelineTarget{Doc: docStep}
			}

			worldOf := func(built *scenemodel.Built, doc *sceneformat.SceneDoc, id string) math3d.Mat4 {
				if built != nil {
					return built.Objects[id].WorldMatrix()
				}
				return docWorldMatrix(doc, id)
			}

			initCupWorld := worldOf(builtSeek, docSeek, "cup")
			initHandWorld := worldOf(builtSeek, docSeek, "hand")

			tlSeek, err := cutscene.NewTimelinePlayer(c, targetSeek)
			if err != nil {
				t.Fatalf("NewTimelinePlayer seek: %v", err)
			}
			tlStep, err := cutscene.NewTimelinePlayer(c, targetStep)
			if err != nil {
				t.Fatalf("NewTimelinePlayer step: %v", err)
			}
			tlStep.Play()

			// Step forward and compare against fresh seeks at each milestone.
			milestones := []time.Duration{
				500 * time.Millisecond,
				1000 * time.Millisecond,
				1250 * time.Millisecond,
				1500 * time.Millisecond,
				1750 * time.Millisecond,
				2000 * time.Millisecond,
				2500 * time.Millisecond,
				3000 * time.Millisecond,
			}
			const dt = 50 * time.Millisecond
			var wantOffset, releaseWorld math3d.Mat4
			for _, ms := range milestones {
				for tlStep.Time() < ms {
					tlStep.Update(dt)
				}
				tlSeek.Seek(ms)

				cupStep := worldOf(builtStep, docStep, "cup")
				cupSeek := worldOf(builtSeek, docSeek, "cup")
				handSeek := worldOf(builtSeek, docSeek, "hand")

				assertMat4Near(t, "seek==step at "+ms.String(), cupSeek, cupStep, 1e-4)
				if mode == "built" {
					// Verify SceneDoc target is also updated alongside scene3d.Node.
					assertMat4Near(t, "doc==node at "+ms.String(), docWorldMatrix(docSeek, "cup"), cupSeek, 1e-4)
				}

				switch {
				case ms < time.Second:
					assertMat4Near(t, "before clip at "+ms.String(), cupSeek, initCupWorld, 1e-4)
				case ms == time.Second:
					// Continuity at clip start: capture the true offset at t=1s (after hand's move3d starts).
					assertMat4Near(t, "continuous start at 1s", cupSeek, initCupWorld, 1e-4)
					handInv, ok := handSeek.Inverse()
					if !ok {
						t.Fatal("handSeek at 1s singular")
					}
					wantOffset = handInv.Mul(cupSeek)
				case ms > time.Second && ms < 2*time.Second:
					wantWorld := handSeek.Mul(wantOffset)
					assertMat4Near(t, "carried at "+ms.String(), cupSeek, wantWorld, 1e-4)
				case ms == 2*time.Second:
					releaseWorld = handSeek.Mul(wantOffset)
					assertMat4Near(t, "release at 2s", cupSeek, releaseWorld, 1e-4)
				case ms > 2*time.Second:
					assertMat4Near(t, "held at "+ms.String(), cupSeek, releaseWorld, 1e-4)
				}
			}

			// Seek backwards across clip boundaries and back forward.
			for _, ms := range []time.Duration{
				1500 * time.Millisecond,
				500 * time.Millisecond,
				2500 * time.Millisecond,
				1000 * time.Millisecond,
				0,
			} {
				tlSeek.Seek(ms)
				freshDoc := pickupReproSceneDoc()
				var freshBuilt *scenemodel.Built
				var freshTarget cutscene.TimelineTarget
				if mode == "built" {
					freshBuilt = buildScene3D(t, freshDoc)
					freshTarget = cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: freshBuilt}}
				} else {
					freshTarget = cutscene.TimelineTarget{Doc: freshDoc}
				}
				freshTL, err := cutscene.NewTimelinePlayer(c, freshTarget)
				if err != nil {
					t.Fatalf("fresh NewTimelinePlayer: %v", err)
				}
				freshTL.Seek(ms)
				assertMat4Near(t, "backward seek at "+ms.String(), worldOf(builtSeek, docSeek, "cup"), worldOf(freshBuilt, freshDoc, "cup"), 1e-4)
			}

			// Reset restores exact authored pose.
			tlSeek.Seek(2500 * time.Millisecond)
			tlSeek.Reset()
			assertMat4Near(t, "reset cup", worldOf(builtSeek, docSeek, "cup"), initCupWorld, 1e-5)
			assertMat4Near(t, "reset hand", worldOf(builtSeek, docSeek, "hand"), initHandWorld, 1e-5)
		})
	}
}

func TestParentTrackNonUniformRotatedParentChain(t *testing.T) {
	// rig rotates and translates; arm scales non-uniformly [2, 1, 1]; hand scales [1, 1.5, 1] (decomposable chain).
	// prop is under a moving authored parent (tray) so the solver must convert desired world back into tray's live space.
	makeDoc := func() *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: 4,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "rig", Mesh: "box", X: 1, Y: 0.5, RotY: math3d.DegToRad(30),
						Children: []sceneformat.ObjectDoc{{
							ID: "arm", Mesh: "box", Y: 1, ScaleX: f32Ptr(2),
							Children: []sceneformat.ObjectDoc{{
								ID: "hand", Mesh: "sphere", X: 0.5, ScaleY: f32Ptr(1.5),
							}},
						}},
					},
					{
						ID: "tray", Mesh: "box", X: -1, Y: 0.2,
						Children: []sceneformat.ObjectDoc{{
							ID: "prop", Mesh: "cylinder", X: 0.3, Y: 0.5, RotZ: math3d.DegToRad(20),
							ScaleX: f32Ptr(0.4), ScaleY: f32Ptr(0.6), ScaleZ: f32Ptr(0.4),
						}},
					},
				},
			}},
		}
	}
	const yamlText = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: rig
    clips:
      - {start: 0s, duration: 2s, action: move3d, toPos: [3, 1.5, -1], toRot: [15, 120, -10]}
  - kind: actor
    target: tray
    clips:
      - {start: 0s, duration: 2s, action: move3d, toPos: [-4, 0.2, 2], toYaw: -45}
  - kind: parent
    target: prop
    clips:
      - {start: 0.5s, duration: 1s, parent: hand, hold: true}
`
	c, err := cutscene.Parse([]byte(yamlText))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	doc := makeDoc()
	built := buildScene3D(t, doc)
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	// Capture expected offset at clip start (0.5s).
	tl.Seek(500 * time.Millisecond)
	startHand := built.Objects["hand"].WorldMatrix()
	startProp := built.Objects["prop"].WorldMatrix()
	handInv, ok := startHand.Inverse()
	if !ok {
		t.Fatal("startHand singular")
	}
	wantOffset := handInv.Mul(startProp)

	for _, ms := range []time.Duration{500 * time.Millisecond, 750 * time.Millisecond, time.Second, 1250 * time.Millisecond} {
		tl.Seek(ms)
		want := built.Objects["hand"].WorldMatrix().Mul(wantOffset)
		assertMat4Near(t, "non-uniform chain at "+ms.String(), built.Objects["prop"].WorldMatrix(), want, 1e-3)
	}

	// After release at 1.5s, tray keeps moving until 2s, but prop keeps its release world pose.
	tl.Seek(1500 * time.Millisecond)
	releaseWorld := built.Objects["prop"].WorldMatrix()
	tl.Seek(2 * time.Second)
	assertMat4Near(t, "held under moving authored parent at 2s", built.Objects["prop"].WorldMatrix(), releaseWorld, 1e-3)
}

func TestParentTrackKeepWorldFalse(t *testing.T) {
	const yamlText = `version: 2
kind: timeline
length: 3s
tracks:
  - kind: actor
    target: hand
    clips:
      - {start: 0s, duration: 3s, action: move3d, toPos: [2, 3, -1], toRot: [0, 90, 0]}
  - kind: parent
    target: cup
    clips:
      - id: snap_origin
        start: 0.5s
        duration: 1s
        parent: hand
        keepWorld: false
      - id: snap_offset
        start: 1.5s
        duration: 1s
        parent: hand
        keepWorld: false
        pos: [0, -0.5, 0.25]
        euler: [15, -45, 30]
`
	c, err := cutscene.Parse([]byte(yamlText))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for _, mode := range []string{"built", "doc"} {
		t.Run(mode, func(t *testing.T) {
			doc := pickupReproSceneDoc()
			var built *scenemodel.Built
			var target cutscene.TimelineTarget
			if mode == "built" {
				built = buildScene3D(t, doc)
				target = cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}}
			} else {
				target = cutscene.TimelineTarget{Doc: doc}
			}
			worldOf := func(id string) math3d.Mat4 {
				if built != nil {
					return built.Objects[id].WorldMatrix()
				}
				return docWorldMatrix(doc, id)
			}
			tl, err := cutscene.NewTimelinePlayer(c, target)
			if err != nil {
				t.Fatalf("NewTimelinePlayer: %v", err)
			}
			cupScale := math3d.Vec3{X: 0.2, Y: 0.3, Z: 0.2}

			// Clip 0: snaps to parent origin (no pos/euler).
			tl.Seek(time.Second)
			wantOrigin := worldOf("hand").Mul(math3d.Transform{Rot: math3d.QuatIdentity(), Scale: cupScale}.ToMat4())
			assertMat4Near(t, "snap origin at 1s", worldOf("cup"), wantOrigin, 1e-4)

			// Clip 1: snaps to parent origin + pos + euler.
			tl.Seek(2 * time.Second)
			wantRot := math3d.QuatFromEuler(math3d.DegToRad(15), math3d.DegToRad(-45), math3d.DegToRad(30))
			wantOff := worldOf("hand").Mul(math3d.Transform{
				Pos:   math3d.Vec3{X: 0, Y: -0.5, Z: 0.25},
				Rot:   wantRot,
				Scale: cupScale,
			}.ToMat4())
			assertMat4Near(t, "snap offset+euler at 2s", worldOf("cup"), wantOff, 1e-4)

			// After clip 1 (no hold): returns to authored pose.
			tl.Seek(2800 * time.Millisecond)
			assertVec3Near(t, "after non-hold clip", worldOf("cup").TransformPoint(math3d.Vec3Zero()), math3d.Vec3{X: 0.5, Y: 1.15, Z: 0}, 1e-4)
		})
	}
}

func TestParentTrackWithoutHoldReturnsToOtherTracksAndHandoff(t *testing.T) {
	t.Run("without hold returns to actor track pose", func(t *testing.T) {
		const yamlText = `version: 2
kind: timeline
length: 3s
tracks:
  - kind: actor
    target: hand
    clips:
      - {start: 0s, duration: 3s, action: move3d, toPos: [-2, 3, 0]}
  - kind: actor
    target: cup
    clips:
      - {start: 0s, duration: 3s, action: move3d, toPos: [3, 1.15, 0]}
  - kind: parent
    target: cup
    clips:
      - {start: 1s, duration: 1s, parent: hand}
`
		c, err := cutscene.Parse([]byte(yamlText))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built := buildScene3D(t, pickupReproSceneDoc())
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		// At 2.5s (after non-hold parent clip), cup is back on its own actor track path (5/6 of the way from x=0.5 to x=3).
		tl.Seek(2500 * time.Millisecond)
		wantX := float32(0.5 + (3.0-0.5)*(2.5/3.0))
		assertVec3Near(t, "cup back on actor track at 2.5s", built.Objects["cup"].WorldTransform().Pos, math3d.Vec3{X: wantX, Y: 1.15, Z: 0}, 1e-4)
	})

	t.Run("back-to-back and delayed handoff between two hands", func(t *testing.T) {
		makeDoc := func() *sceneformat.SceneDoc {
			return &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "world",
					Objects: []sceneformat.ObjectDoc{
						{ID: "cup", Mesh: "cylinder", X: 0, Y: 1},
						{ID: "hand_a", Mesh: "sphere", X: 0, Y: 1.5},
						{ID: "hand_b", Mesh: "sphere", X: 2, Y: 1.5},
					},
				}},
			}
		}
		const yamlText = `version: 2
kind: timeline
length: 4s
tracks:
  - kind: actor
    target: hand_a
    clips:
      - {start: 0s, duration: 2s, action: move3d, toPos: [2, 1.5, 0]}
  - kind: actor
    target: hand_b
    clips:
      - {start: 2.5s, duration: 1s, action: move3d, toPos: [2, 3, -1]}
  - kind: parent
    target: cup
    clips:
      - {id: first, start: 1s, duration: 1s, parent: hand_a, hold: true}
      - {id: second, start: 2.5s, duration: 1s, parent: hand_b, hold: true}
`
		c, err := cutscene.Parse([]byte(yamlText))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		builtSeek := buildScene3D(t, makeDoc())
		builtStep := buildScene3D(t, makeDoc())
		tlSeek, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: builtSeek}})
		if err != nil {
			t.Fatalf("NewTimelinePlayer seek: %v", err)
		}
		tlStep, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: builtStep}})
		if err != nil {
			t.Fatalf("NewTimelinePlayer step: %v", err)
		}
		tlStep.Play()

		// At 1s: hand_a is at (1, 1.5, 0), cup is at (0, 1, 0) -> offset (-1, -0.5, 0).
		// At 2s: hand_a arrives at (2, 1.5, 0) -> cup is released at (1, 1, 0) and held through 2.5s.
		// At 2.5s: hand_b is at (2, 1.5, 0), cup is held at (1, 1, 0) -> offset (-1, -0.5, 0).
		// At 3.5s: hand_b arrives at (2, 3, -1) -> cup is released at (1, 2.5, -1) and held through 4s.
		for _, ms := range []time.Duration{
			500 * time.Millisecond,
			time.Second,
			2 * time.Second,
			2250 * time.Millisecond,
			2500 * time.Millisecond,
			3 * time.Second,
			3500 * time.Millisecond,
			4 * time.Second,
		} {
			for tlStep.Time() < ms {
				tlStep.Update(50 * time.Millisecond)
			}
			tlSeek.Seek(ms)
			assertMat4Near(t, "handoff seek==step at "+ms.String(), builtSeek.Objects["cup"].WorldMatrix(), builtStep.Objects["cup"].WorldMatrix(), 1e-4)
		}
		tlSeek.Seek(2250 * time.Millisecond)
		assertVec3Near(t, "held between handoff", builtSeek.Objects["cup"].WorldTransform().Pos, math3d.Vec3{X: 1, Y: 1, Z: 0}, 1e-4)
		tlSeek.Seek(4 * time.Second)
		assertVec3Near(t, "final held pose after handoff", builtSeek.Objects["cup"].WorldTransform().Pos, math3d.Vec3{X: 1, Y: 2.5, Z: -1}, 1e-4)
		// Authored hierarchy and omitted scale pointers remain untouched when scale did not change.
		if builtSeek.Objects["cup"].Parent() == builtSeek.Objects["hand_b"] {
			t.Fatal("parent track mutated scene3d.Node hierarchy")
		}
		if cupDoc, ok := builtSeek.Objects["cup"].UserData.(*sceneformat.ObjectDoc); ok && cupDoc != nil {
			if cupDoc.ScaleX != nil || cupDoc.ScaleY != nil || cupDoc.ScaleZ != nil {
				t.Fatalf("omitted ObjectDoc scale pointers were allocated unexpectedly: %v %v %v", cupDoc.ScaleX, cupDoc.ScaleY, cupDoc.ScaleZ)
			}
		}
	})

	t.Run("back-to-back handoff at identical timestamp and hold before keepWorld false", func(t *testing.T) {
		makeDoc := func() *sceneformat.SceneDoc {
			return &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "world",
					Objects: []sceneformat.ObjectDoc{
						{ID: "cup", Mesh: "cylinder", X: 0, Y: 1, ScaleX: f32Ptr(0.2), ScaleY: f32Ptr(0.3), ScaleZ: f32Ptr(0.2)},
						{ID: "hand_a", Mesh: "sphere", X: 0, Y: 1.5, ScaleX: f32Ptr(2), ScaleY: f32Ptr(2), ScaleZ: f32Ptr(2)},
						{ID: "hand_b", Mesh: "sphere", X: 2, Y: 1.5},
						{ID: "socket", Mesh: "sphere", X: 4, Y: 2},
					},
				}},
			}
		}
		const yamlText = `version: 2
kind: timeline
length: 3s
tracks:
  - kind: actor
    target: hand_a
    clips:
      - {start: 0s, duration: 1s, action: move3d, toPos: [2, 1.5, 0]}
  - kind: actor
    target: hand_b
    clips:
      - {start: 1s, duration: 1s, action: move3d, toPos: [2, 3, 0]}
  - kind: parent
    target: cup
    clips:
      - {id: grab, start: 0s, duration: 1s, parent: hand_a, keepWorld: false, hold: true}
      - {id: handoff, start: 1s, duration: 1s, parent: hand_b, keepWorld: true, hold: true}
      - {id: snap, start: 2s, duration: 1s, parent: socket, keepWorld: false, pos: [0, -0.5, 0]}
`
		c, err := cutscene.Parse([]byte(yamlText))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built := buildScene3D(t, makeDoc())
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		// At 1s, cup was snapped to hand_a (scale 2 -> cup world scale [0.4, 0.6, 0.4]) and moved to (2, 1.5, 0).
		// hand_b takes over continuously at 1s with keepWorld: true and lifts cup to (2, 3, 0) at 2s.
		tl.Seek(1500 * time.Millisecond)
		assertVec3Near(t, "cup mid-handoff", built.Objects["cup"].WorldTransform().Pos, math3d.Vec3{X: 2, Y: 2.25, Z: 0}, 1e-4)
		// At 2.5s, snap clip (keepWorld: false) attaches cup to socket (scale 1) using cup's own local scale [0.2, 0.3, 0.2], not the prior held scale [0.4, 0.6, 0.4].
		tl.Seek(2500 * time.Millisecond)
		got := built.Objects["cup"].WorldTransform()
		assertVec3Near(t, "cup snapped pos", got.Pos, math3d.Vec3{X: 4, Y: 1.5, Z: 0}, 1e-4)
		assertVec3Near(t, "cup snapped scale", got.Scale, math3d.Vec3{X: 0.2, Y: 0.3, Z: 0.2}, 1e-4)
	})
}

func TestParentTrackRetimedAdditiveAnimAndCameraMoveIsolation(t *testing.T) {
	makeDoc := func() *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: 4,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "hand", Mesh: "sphere", X: 0, Y: 1},
					{ID: "cup", Mesh: "cylinder", X: 0, Y: 0.5},
					{ID: "prop", Mesh: "box", X: 2, Y: 0},
				},
			}},
		}
	}
	// Animation moves x from 0 to 2 over 2s; with clipOffset=500ms and speed=2, at t=0 it samples 0.5s (x=0.5), at t=0.5s it samples 1.5s (x=1.5).
	animMove := newLinearAnim(2, linearTrack("", "x", 2, 0, 2))
	// Additive animation adds +1 to x over 1s.
	animAdd := newLinearAnim(1, linearTrack("", "x", 1, 0, 1))
	// Alpha animation fades prop from 1 to 0.2 over 2s; camera move probing cup at clip start must not clobber prop's alpha!
	animAlpha := newLinearAnim(2, linearTrack("", "alpha", 2, 1, 0.2))

	const yamlText = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: hand
    clips:
      - {start: 0s, duration: 1s, animation: anims/move.anim.yaml, clipOffset: 500ms, speed: 2, hold: true}
  - kind: animation
    target: hand
    clips:
      - {start: 0s, duration: 1s, animation: anims/add.anim.yaml, blend: add, hold: true}
  - kind: animation
    target: prop
    clips:
      - {start: 0s, duration: 2s, animation: anims/alpha.anim.yaml}
  - kind: parent
    target: cup
    clips:
      - {start: 0s, duration: 1s, parent: hand, hold: true}
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, action: move, fromPos: [0, 2, 5], toPos: [2, 2, 5], target: cup, fov: 45}
`
	c, err := cutscene.Parse([]byte(yamlText))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	doc := makeDoc()
	built := buildScene3D(t, doc)
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Aspect: 16.0 / 9.0},
		Doc:     doc,
		LoadAnimation: func(path string) (*resource.Animation, error) {
			switch path {
			case "anims/move.anim.yaml":
				return animMove, nil
			case "anims/add.anim.yaml":
				return animAdd, nil
			case "anims/alpha.anim.yaml":
				return animAlpha, nil
			default:
				t.Fatalf("unexpected animation %q", path)
				return nil, nil
			}
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	// At t=0: hand.x = 0.5 (clipOffset 500ms) + 0 (add) = 0.5; cup starts at (0, 0.5, 0) -> offset x = -0.5.
	// At t=0.5s: hand.x = 1.5 (0.5 + 0.5*2) + 0.5 (add) = 2.0 -> cup.x = 1.5.
	// At t=1.0s: hand.x = 2.0 (clamped) + 1.0 (add) = 3.0 -> cup.x = 2.5 (held through 2s).
	tl.Seek(500 * time.Millisecond)
	assertVec3Near(t, "cup following retimed+additive anim at 0.5s", built.Objects["cup"].WorldTransform().Pos, math3d.Vec3{X: 1.5, Y: 0.5, Z: 0}, 1e-4)
	if got := doc.Layers[0].Objects[2].EffectiveAlpha(); !(math.Abs(float64(got-0.8)) <= 1e-4) {
		t.Fatalf("prop alpha at 0.5s = %v, want 0.8 (worldPos3DAtTime must not clobber non-transform animated fields)", got)
	}
	tl.Seek(1500 * time.Millisecond)
	assertVec3Near(t, "cup held after retimed+additive anim at 1.5s", built.Objects["cup"].WorldTransform().Pos, math3d.Vec3{X: 2.5, Y: 0.5, Z: 0}, 1e-4)
	if got := doc.Layers[0].Objects[2].EffectiveAlpha(); !(math.Abs(float64(got-0.4)) <= 1e-4) {
		t.Fatalf("prop alpha at 1.5s = %v, want 0.4", got)
	}
}

func TestParentTrackAnimationChainIKAimAndCamera(t *testing.T) {
	// arm is moved by an animation track; hand follows arm via parent track 0; cup follows hand via parent track 1;
	// a 2-bone IK arm reaches for cup; an aim object looks at cup; a camera shot targets cup!
	makeDoc := func() *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: 4,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{ID: "arm", Mesh: "box", X: 0, Y: 1, PosZ: 0},
					{ID: "hand", Mesh: "sphere", X: 0, Y: 1, PosZ: 0},
					{ID: "cup", Mesh: "cylinder", X: 0, Y: 0.7, PosZ: 0},
					{ID: "watcher", Mesh: "box", X: 0, Y: 1, PosZ: 4},
					{
						ID: "shoulder", Mesh: "box", X: -1, Y: 1, PosZ: 0,
						Children: []sceneformat.ObjectDoc{{
							ID: "elbow", Mesh: "box", X: 1,
							Children: []sceneformat.ObjectDoc{{
								ID: "wrist", Mesh: "sphere", X: 1,
							}},
						}},
					},
				},
			}},
		}
	}
	anim := newLinearAnim(2,
		linearTrack("", "x", 2, 0, 0.6),
		linearTrack("", "y", 2, 1, 1.4),
	)
	const yamlText = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: arm
    clips:
      - {start: 0s, duration: 2s, animation: anims/arm_slide.anim.yaml}
  - kind: parent
    target: hand
    clips:
      - {start: 0s, duration: 2s, parent: arm}
  - kind: parent
    target: cup
    clips:
      - {start: 0s, duration: 2s, parent: hand}
  - kind: aim
    target: watcher
    clips:
      - {start: 0s, duration: 2s, target: cup}
  - kind: ik
    upper: shoulder
    lower: elbow
    end: wrist
    clips:
      - {start: 0s, duration: 2s, target: cup, pole: [0, 3, 1]}
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, action: shot, pos: [0, 2, 5], target: cup, fov: 45}
`
	c, err := cutscene.Parse([]byte(yamlText))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built := buildScene3D(t, makeDoc())
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Aspect: 16.0 / 9.0},
		LoadAnimation: func(path string) (*resource.Animation, error) {
			if path != "anims/arm_slide.anim.yaml" {
				t.Fatalf("unexpected animation path %q", path)
			}
			return anim, nil
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	tl.Seek(time.Second)
	// At t=1s, arm moved by (+0.3, +0.2, 0) -> cup starts at (0, 0.7, 0) -> cup should be at (0.3, 0.9, 0).
	wantCup := math3d.Vec3{X: 0.3, Y: 0.9, Z: 0}
	assertVec3Near(t, "cup followed chained parent+anim at 1s", built.Objects["cup"].WorldTransform().Pos, wantCup, 1e-4)

	// IK wrist reaches carried cup.
	assertVec3Near(t, "ik wrist reaches carried cup", built.Objects["wrist"].WorldMatrix().TransformPoint(math3d.Vec3Zero()), wantCup, 1e-3)

	// Aim watcher faces carried cup.
	assertAimForward(t, built.Objects["watcher"], wantCup)

	// Camera shot looks at carried cup.
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D returned false")
	}
	wantCam := cam
	wantCam.LookAt(wantCup, math3d.Vec3Up())
	assertQuatNear(t, "camera shot follows carried cup", cam.Rot, wantCam.Rot, 1e-4)
}

// TestTimelineParentGolden renders #3246's pickup repro through scenemodel.Renderer on the software GPU at 0.5s, 1.5s and 2.5s, and compares the frames against testdata/golden/parent_pickup_*.png. UPDATE_GOLDEN=1 rewrites the references.
func TestTimelineParentGolden(t *testing.T) {
	const (
		width  = 160
		height = 100
		text   = `version: 2
kind: timeline
length: 3s
tracks:
  - kind: camera
    clips:
      - {id: wide, start: 0s, duration: 3s, action: shot, pos: [-0.5, 2.2, 4.2], lookAt: [-0.5, 1.2, 0.2], fov: 45}
  - id: hand
    kind: actor
    target: hand
    clips:
      - id: carry
        start: 1s
        duration: 1s
        easing: easeInOut
        action: move3d
        toPos: [-1.5, 2, 0.5]
  - id: carry_cup
    kind: parent
    target: cup
    clips:
      - id: held
        start: 1s
        duration: 1s
        parent: hand
        hold: true
`
	)
	built := buildScene3D(t, pickupReproSceneDoc())
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	c, err := cutscene.Parse([]byte(text))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Aspect: float32(width) / float32(height)},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72}, Intensity: 0.35},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.9, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.0,
		}},
	}
	for _, frame := range []struct {
		at   time.Duration
		name string
	}{
		{500 * time.Millisecond, "parent_pickup_0_5s"},
		{1500 * time.Millisecond, "parent_pickup_1_5s"},
		{2500 * time.Millisecond, "parent_pickup_2_5s"},
	} {
		tl.Seek(frame.at)
		cam, ok := tl.Camera3D()
		if !ok {
			t.Fatal("Camera3D returned false")
		}
		if _, err := r.Prepare(&cam, lights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "cutscene.parent.golden",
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
