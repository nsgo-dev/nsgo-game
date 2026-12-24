package sceneformat_test

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

func TestPath2DAndFollowParseEncodeRoundTrip(t *testing.T) {
	const raw = `version: 4
layers:
  - name: world
    objects:
      - id: rail
        x: 100
        y: 50
        components:
          path2d:
            version: 1
            closed: false
            points:
              - {x: 0, y: 0, inX: 0, inY: 0, outX: 40, outY: -20}
              - {x: 120, y: 0, inX: -40, inY: -20, outX: 0, outY: 0}
        children:
          - id: platform
            components:
              path_follow2d:
                version: 1
                speed: 60
                loop: true
                rotates: true
                hOffset: 12
                vOffset: -4
                startProgress: 0.25
`
	reg := sceneformat.Path2DComponentRegistry()
	doc, err := sceneformat.ParseWith([]byte(raw), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	rail := &doc.Layers[0].Objects[0]
	resolvedPath, err := reg.Resolve(sceneformat.Path2DComponentName, rail.Components[sceneformat.Path2DComponentName].(map[string]any))
	if err != nil {
		t.Fatalf("Resolve path2d: %v", err)
	}
	if resolvedPath["version"].(int) != sceneformat.Path2DComponentVersion {
		t.Fatalf("version = %v, want %d", resolvedPath["version"], sceneformat.Path2DComponentVersion)
	}
	if resolvedPath["closed"].(bool) {
		t.Fatal("closed = true, want false")
	}
	if resolvedPath["bakeInterval"].(float64) != 5 {
		t.Fatalf("bakeInterval = %v, want 5", resolvedPath["bakeInterval"])
	}
	pts := resolvedPath["points"].([]sceneformat.PathPoint2D)
	if len(pts) != 2 || pts[0].OutX != 40 || pts[0].OutY != -20 || pts[1].X != 120 || pts[1].InX != -40 {
		t.Fatalf("unexpected points: %+v", pts)
	}

	plat := &rail.Children[0]
	resolvedFollow, err := reg.Resolve(sceneformat.PathFollow2DComponentName, plat.Components[sceneformat.PathFollow2DComponentName].(map[string]any))
	if err != nil {
		t.Fatalf("Resolve path_follow2d: %v", err)
	}
	if resolvedFollow["speed"].(float64) != 60 || !resolvedFollow["loop"].(bool) || resolvedFollow["pingPong"].(bool) ||
		!resolvedFollow["rotates"].(bool) || resolvedFollow["hOffset"].(float64) != 12 ||
		resolvedFollow["vOffset"].(float64) != -4 || resolvedFollow["startProgress"].(float64) != 0.25 {
		t.Fatalf("unexpected path_follow2d resolved: %+v", resolvedFollow)
	}

	// Deterministic lossless YAML round-trip.
	first, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	if !strings.Contains(string(first), "{x: 0, y: 0, inX: 0, inY: 0, outX: 40, outY: -20}") {
		t.Fatalf("expected canonical flow path point format in YAML:\n%s", first)
	}
	again, err := sceneformat.ParseWith(first, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith 2: %v\n%s", err, first)
	}
	second, err := sceneformat.Encode(again)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatalf("round trip changed bytes:\n--- first\n%s\n--- second\n%s", first, second)
	}

	// Defaults when optional fields are omitted.
	defPath, err := reg.Resolve(sceneformat.Path2DComponentName, nil)
	if err != nil {
		t.Fatalf("Resolve path2d defaults: %v", err)
	}
	if defPath["version"].(int) != 1 || defPath["closed"].(bool) || defPath["bakeInterval"].(float64) != 5 {
		t.Fatalf("unexpected path2d defaults: %+v", defPath)
	}
	defFollow, err := reg.Resolve(sceneformat.PathFollow2DComponentName, nil)
	if err != nil {
		t.Fatalf("Resolve path_follow2d defaults: %v", err)
	}
	if defFollow["version"].(int) != 1 || defFollow["speed"].(float64) != 0 || !defFollow["loop"].(bool) ||
		defFollow["pingPong"].(bool) || !defFollow["rotates"].(bool) || defFollow["startProgress"].(float64) != 0 {
		t.Fatalf("unexpected path_follow2d defaults: %+v", defFollow)
	}
}

func TestPath2DValidationRejectsUnknownAndInvalidFields(t *testing.T) {
	reg := sceneformat.Path2DComponentRegistry()
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unknown path2d field",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: p\n        components:\n          path2d:\n            version: 1\n            bogus: true\n",
			want: "unknown field",
		},
		{
			name: "unknown path2d point key",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: p\n        components:\n          path2d:\n            version: 1\n            points:\n              - {x: 0, y: 0, z: 5}\n",
			want: `unknown key "z"`,
		},
		{
			name: "wrong path2d version",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: p\n        components:\n          path2d:\n            version: 2\n",
			want: "above the maximum",
		},
		{
			name: "non-positive bakeInterval",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: p\n        components:\n          path2d:\n            version: 1\n            bakeInterval: 0\n",
			want: "below the minimum",
		},
		{
			name: "unknown path_follow2d field",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: f\n        components:\n          path_follow2d:\n            version: 1\n            nope: 1\n",
			want: "unknown field",
		},
		{
			name: "negative speed",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: f\n        components:\n          path_follow2d:\n            version: 1\n            speed: -10\n",
			want: "below the minimum",
		},
		{
			name: "startProgress out of range",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: f\n        components:\n          path_follow2d:\n            version: 1\n            startProgress: 1.5\n",
			want: "above the maximum",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: reg})
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}

	// Exceeding MaxPath2DPoints cap is refused.
	tooMany := make([]sceneformat.PathPoint2D, sceneformat.MaxPath2DPoints+1)
	if _, err := sceneformat.ParseBezierPoints(tooMany); err == nil || !strings.Contains(err.Error(), "too many path points") {
		t.Fatalf("ParseBezierPoints(tooMany) = %v, want cap error", err)
	}
}

func TestExtractPath2DLocalAndWorld(t *testing.T) {
	obj := &sceneformat.ObjectDoc{
		ID: "track",
		Components: map[string]any{
			sceneformat.Path2DComponentName: map[string]any{
				"version": 1,
				"closed":  false,
				"points": []sceneformat.PathPoint2D{
					{X: 0, Y: 0, OutX: 10, OutY: 0},
					{X: 100, Y: 0, InX: -10, InY: 0},
				},
			},
		},
	}

	local, ok, err := sceneformat.ExtractPath2D(obj)
	if err != nil || !ok || local == nil {
		t.Fatalf("ExtractPath2D = (%v, %v, %v)", local, ok, err)
	}
	if !(math.Abs(float64(local.Length())-100) <= 1e-3) {
		t.Fatalf("local Length() = %g, want 100", local.Length())
	}

	// Translate by (50, 20) and rotate by 90 degrees (pi/2) with scale 2.
	worldAff := math2d.Translate(50, 20).Mul(math2d.Rotate(float32(math.Pi / 2))).Mul(math2d.Scale(2, 2))
	worldPath, ok, err := sceneformat.ExtractPath2DWorld(obj, worldAff)
	if err != nil || !ok || worldPath == nil {
		t.Fatalf("ExtractPath2DWorld = (%v, %v, %v)", worldPath, ok, err)
	}
	if !(math.Abs(float64(worldPath.Length())-200) <= 1e-2) {
		t.Fatalf("world Length() = %g, want 200", worldPath.Length())
	}
	p0 := worldPath.Point(0)
	p1 := worldPath.Point(1)
	if !(math.Hypot(float64(p0.X-50), float64(p0.Y-20)) <= 1e-3) {
		t.Fatalf("world start = %+v, want (50, 20)", p0)
	}
	if !(math.Hypot(float64(p1.X-50), float64(p1.Y-220)) <= 1e-2) {
		t.Fatalf("world end = %+v, want (50, 220)", p1)
	}
}

func TestBuiltScenePathFollow2DUpdateAndDeterminism(t *testing.T) {
	atlas := &sprite.Atlas{
		Frames: map[string]sprite.Frame{
			"plat": {Name: "plat", W: 16, H: 8},
		},
	}

	makeScene := func() *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{
				{
					Name: "world",
					Objects: []sceneformat.ObjectDoc{
						{
							ID: "rail",
							X:  200,
							Y:  100,
							Components: map[string]any{
								sceneformat.Path2DComponentName: map[string]any{
									"version": 1,
									"closed":  false,
									"points": []sceneformat.PathPoint2D{
										{X: 0, Y: 0},
										{X: 100, Y: 0},
										{X: 100, Y: 100},
									},
								},
							},
							Children: []sceneformat.ObjectDoc{
								{
									ID:     "loop_mover",
									Sprite: &sceneformat.SpriteRef{Atlas: "props", Frame: "plat"},
									Components: map[string]any{
										sceneformat.PathFollow2DComponentName: map[string]any{
											"version":       1,
											"speed":         100.0,
											"loop":          true,
											"rotates":       true,
											"hOffset":       10.0,
											"vOffset":       0.0,
											"startProgress": 0.25, // dist = 50 on seg 0
										},
									},
								},
								{
									ID:       "once_mover",
									Rotation: 0.75,
									Components: map[string]any{
										sceneformat.PathFollow2DComponentName: map[string]any{
											"version": 1,
											"speed":   200.0,
											"loop":    false,
											"rotates": false,
										},
									},
								},
								{
									ID: "pingpong_mover",
									Components: map[string]any{
										sceneformat.PathFollow2DComponentName: map[string]any{
											"version":  1,
											"speed":    200.0,
											"loop":     true,
											"pingPong": true,
											"rotates":  true,
										},
									},
								},
							},
						},
						{
							// Orphan path_follow2d without a path2d parent must not fail Build or panic.
							ID: "orphan",
							X:  10,
							Y:  20,
							Components: map[string]any{
								sceneformat.PathFollow2DComponentName: map[string]any{
									"version": 1,
									"speed":   50.0,
								},
							},
						},
					},
				},
			},
			Connections: []sceneformat.ConnectionDoc{
				{From: "once_mover", Event: "path_follow2d.completed", To: "rail", Handler: "done"},
			},
		}
	}

	reg := sceneformat.Path2DComponentRegistry()
	var completedCount int
	reg.MustRegister(sceneformat.ComponentType{
		Name: "marker",
		Handlers: []sceneformat.Handler{
			{Name: "done", Func: func(c sceneformat.Call) { completedCount++ }},
		},
	})

	doc := makeScene()
	doc.Layers[0].Objects[0].Components["marker"] = map[string]any{}

	built, err := sceneformat.Build(doc, sceneformat.AtlasMap{"props": atlas})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sig, err := sceneformat.Connect(built.Doc, reg, built)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	built.Signals = sig

	if built.Paths2D["rail"] == nil {
		t.Fatal("BuiltScene.Paths2D[rail] is nil")
	}
	if len(built.PathFollowers) != 3 {
		t.Fatalf("len(PathFollowers) = %d, want 3", len(built.PathFollowers))
	}
	if built.PathFollower("orphan") != nil {
		t.Fatal("orphan follower without path2d parent should be nil")
	}

	// Frame 0: loop_mover started at startProgress=0.25 (dist=50 -> local (50, 0) + HOffset(0, 10) = (50, 10); world = (250, 110)).
	loopObj := built.Object("loop_mover")
	if !(math.Hypot(float64(loopObj.Doc.X-50), float64(loopObj.Doc.Y-10)) <= 1e-2) {
		t.Fatalf("frame 0 loop_mover local = (%g, %g), want (50, 10)", loopObj.Doc.X, loopObj.Doc.Y)
	}
	if !(math.Hypot(float64(loopObj.Sprite.X-250), float64(loopObj.Sprite.Y-110)) <= 1e-2) {
		t.Fatalf("frame 0 loop_mover sprite world = (%g, %g), want (250, 110)", loopObj.Sprite.X, loopObj.Sprite.Y)
	}

	// Step 1.0s:
	// - loop_mover advances 100 -> dist 150 -> seg 1 (100, 50), tan=(0,1), norm=(-1,0), HOffset=10 -> local (90, 50), rot=pi/2.
	// - once_mover advances 200 -> reaches end (100, 100), preserves Rotation=0.75, fires completed once.
	// - pingpong_mover advances 200 -> reaches end (100, 100).
	built.Update(time.Second)

	if !(math.Hypot(float64(loopObj.Doc.X-90), float64(loopObj.Doc.Y-50)) <= 1e-2) {
		t.Fatalf("t=1s loop_mover local = (%g, %g), want (90, 50)", loopObj.Doc.X, loopObj.Doc.Y)
	}
	if !(math.Abs(float64(loopObj.Doc.Rotation)-math.Pi/2) <= 1e-2) {
		t.Fatalf("t=1s loop_mover rot = %g, want pi/2", loopObj.Doc.Rotation)
	}
	if !(math.Hypot(float64(loopObj.Sprite.X-290), float64(loopObj.Sprite.Y-150)) <= 1e-2) {
		t.Fatalf("t=1s loop_mover sprite world = (%g, %g), want (290, 150)", loopObj.Sprite.X, loopObj.Sprite.Y)
	}

	onceObj := built.Object("once_mover")
	if !(math.Hypot(float64(onceObj.Doc.X-100), float64(onceObj.Doc.Y-100)) <= 1e-2) {
		t.Fatalf("t=1s once_mover local = (%g, %g), want (100, 100)", onceObj.Doc.X, onceObj.Doc.Y)
	}
	if !(math.Abs(float64(onceObj.Doc.Rotation)-0.75) <= 1e-4) {
		t.Fatalf("t=1s once_mover rotation changed to %g, want preserved 0.75", onceObj.Doc.Rotation)
	}
	if completedCount != 1 {
		t.Fatalf("completedCount = %d, want 1", completedCount)
	}

	// Step another 0.75s:
	// - loop_mover wraps past 200 to dist 25 -> local (25, 10).
	// - once_mover stays at end, completed does not fire again.
	// - pingpong_mover bounces back 150 from end -> dist 50 -> local (50, 0), facing backward (angle +-pi).
	built.Update(750 * time.Millisecond)
	if !(math.Hypot(float64(loopObj.Doc.X-25), float64(loopObj.Doc.Y-10)) <= 1e-2) {
		t.Fatalf("t=1.75s loop_mover wrapped local = (%g, %g), want (25, 10)", loopObj.Doc.X, loopObj.Doc.Y)
	}
	if completedCount != 1 {
		t.Fatalf("completedCount after second update = %d, want 1", completedCount)
	}
	ppObj := built.Object("pingpong_mover")
	if !(math.Hypot(float64(ppObj.Doc.X-50), float64(ppObj.Doc.Y)) <= 1e-2) {
		t.Fatalf("t=1.75s pingpong_mover local = (%g, %g), want (50, 0)", ppObj.Doc.X, ppObj.Doc.Y)
	}
	if !(math.Abs(math.Abs(float64(ppObj.Doc.Rotation))-math.Pi) <= 1e-2) {
		t.Fatalf("t=1.75s pingpong_mover rot = %g, want +-pi", ppObj.Doc.Rotation)
	}

	// Determinism: a second identical run produces identical coordinates.
	docA := makeScene()
	docB := makeScene()
	builtA, err := sceneformat.Build(docA, sceneformat.AtlasMap{"props": atlas})
	if err != nil {
		t.Fatalf("Build A: %v", err)
	}
	builtB, err := sceneformat.Build(docB, sceneformat.AtlasMap{"props": atlas})
	if err != nil {
		t.Fatalf("Build B: %v", err)
	}
	for range 20 {
		builtA.Update(50 * time.Millisecond)
		builtB.Update(50 * time.Millisecond)
	}
	for _, id := range []string{"loop_mover", "once_mover", "pingpong_mover"} {
		a, b := builtA.Object(id).Doc, builtB.Object(id).Doc
		if a.X != b.X || a.Y != b.Y || a.Rotation != b.Rotation {
			t.Fatalf("non-deterministic %s: (%g,%g,%g) vs (%g,%g,%g)", id, a.X, a.Y, a.Rotation, b.X, b.Y, b.Rotation)
		}
	}
}

func TestBuiltScenePathFollow2DCompletedPoseFreeAndZeroAllocSync(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "rail",
						X:  100,
						Y:  50,
						Components: map[string]any{
							sceneformat.Path2DComponentName: map[string]any{
								"version": 1,
								"points": []sceneformat.PathPoint2D{
									{X: 0, Y: 0},
									{X: 120, Y: 0},
								},
							},
						},
						Children: []sceneformat.ObjectDoc{
							{
								ID: "mover",
								Components: map[string]any{
									sceneformat.PathFollow2DComponentName: map[string]any{
										"version": 1,
										"speed":   120.0,
										"loop":    false,
									},
								},
							},
						},
					},
				},
			},
		},
		Connections: []sceneformat.ConnectionDoc{
			{From: "mover", Event: "path_follow2d.completed", To: "rail", Handler: "onDone"},
		},
	}

	var seenX, seenY float32
	var seenCount int
	var built *sceneformat.BuiltScene
	reg := sceneformat.Path2DComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "probe",
		Handlers: []sceneformat.Handler{
			{Name: "onDone", Func: func(c sceneformat.Call) {
				seenCount++
				bo := built.Object("mover")
				seenX, seenY = bo.Doc.X, bo.Doc.Y
			}},
		},
	})
	doc.Layers[0].Objects[0].Components["probe"] = map[string]any{}

	var err error
	built, err = sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sig, err := sceneformat.Connect(built.Doc, reg, built)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	built.Signals = sig

	// Zero-alloc Sync check before completion.
	pf := built.PathFollower("mover")
	if pf == nil {
		t.Fatal("PathFollower(mover) is nil")
	}
	if !testing.Short() {
		if allocs := testing.AllocsPerRun(100, func() { pf.Sync() }); allocs != 0 {
			t.Fatalf("BuiltPathFollower.Sync allocated %g times/op, want 0", allocs)
		}
	}

	// Reaching the end must sync the arrival pose BEFORE firing path_follow2d.completed.
	built.Update(time.Second)
	if seenCount != 1 {
		t.Fatalf("completed count = %d, want 1", seenCount)
	}
	if !(math.Hypot(float64(seenX-120), float64(seenY)) <= 1e-2) {
		t.Fatalf("completed handler saw stale pose (%g, %g), want (120, 0)", seenX, seenY)
	}

	// Once done, subsequent Update calls must not overwrite manual post-completion moves.
	mover := built.Object("mover")
	mover.Doc.X = 555
	built.Update(time.Second)
	if mover.Doc.X != 555 {
		t.Fatalf("post-completion Update overwrote manual move: X = %g, want 555", mover.Doc.X)
	}

	// Freeing the path object cleans up Paths2D and child PathFollower lookups.
	if !built.Free("rail") {
		t.Fatal("Free(rail) = false, want true")
	}
	if built.Paths2D["rail"] != nil {
		t.Fatal("Paths2D[rail] still present after Free")
	}
	if built.PathFollower("mover") != nil {
		t.Fatal("PathFollower(mover) still present after Free")
	}
	built.Update(time.Second) // must not panic or resurrect freed objects
}
