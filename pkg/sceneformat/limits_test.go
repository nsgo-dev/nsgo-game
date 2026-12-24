package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

func TestLimitsParseEncodeRoundTrip(t *testing.T) {
	raw := `version: 4
name: Limits
layers:
  - name: level
    objects:
      - id: crate
        x: 1
        y: 0.5
        mesh: box
        limits:
          x: {min: -2, max: 2}
          y: {min: 0}
          posZ: {max: 5}
          rotation: {min: -1.5, max: 1.5}
          rotX: {min: -0.5, max: 0.5}
          rotY: {max: 0.8}
          rotZ: {min: -0.25}
          scaleX: {min: 0.5, max: 2}
          scaleY: {min: 0.5}
          scaleZ: {}
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	crate := doc.Layers[0].Objects[0]
	if len(crate.Limits) != 10 {
		t.Fatalf("len(Limits) = %d, want 10", len(crate.Limits))
	}
	if crate.Limits["x"].Min == nil || *crate.Limits["x"].Min != -2 || crate.Limits["x"].Max == nil || *crate.Limits["x"].Max != 2 {
		t.Fatalf("x limit = %+v, want [-2, 2]", crate.Limits["x"])
	}
	if crate.Limits["rotY"].Min != nil || crate.Limits["rotY"].Max == nil || *crate.Limits["rotY"].Max != 0.8 {
		t.Fatalf("rotY limit = %+v, want [nil, 0.8]", crate.Limits["rotY"])
	}
	if crate.Limits["scaleZ"].Min != nil || crate.Limits["scaleZ"].Max != nil {
		t.Fatalf("scaleZ limit = %+v, want [nil, nil]", crate.Limits["scaleZ"])
	}

	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse 2: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip encode differs:\n--- 1 ---\n%s\n--- 2 ---\n%s", enc1, enc2)
	}
}

func TestLimitsValidationErrors(t *testing.T) {
	cases := []struct {
		name      string
		yaml      string
		wantField string
	}{
		{
			name: "unknown property key on object",
			yaml: `version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          foo: {min: 0, max: 1}
`,
			wantField: "layers[0].objects[0].limits.foo",
		},
		{
			name: "min exceeds max on object",
			yaml: `version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          x: {min: 5, max: 2}
`,
			wantField: "layers[0].objects[0].limits.x",
		},
		{
			name: "nan min on object",
			yaml: `version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          x: {min: .nan}
`,
			wantField: "layers[0].objects[0].limits.x.min",
		},
		{
			name: "inf max on object",
			yaml: `version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          rotY: {max: .inf}
`,
			wantField: "layers[0].objects[0].limits.rotY.max",
		},
		{
			name: "neg inf min on object",
			yaml: `version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          scaleX: {min: -.inf}
`,
			wantField: "layers[0].objects[0].limits.scaleX.min",
		},
		{
			name: "unknown property key on override",
			yaml: `version: 4
inherits: base.scene.yaml
overrides:
  crate:
    limits:
      bogus: {max: 1}
`,
			wantField: "overrides.crate.limits.bogus",
		},
		{
			name: "min exceeds max on override",
			yaml: `version: 4
inherits: base.scene.yaml
overrides:
  crate:
    limits:
      rotY: {min: 2, max: 1}
`,
			wantField: "overrides.crate.limits.rotY",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{File: "test.scene.yaml"})
			if err == nil {
				t.Fatal("expected parse error, got nil")
			}
			var le *loaderr.Error
			if !errors.As(err, &le) {
				t.Fatalf("error %T (%v) is not *loaderr.Error", err, err)
			}
			if le.Field != tc.wantField {
				t.Fatalf("Field = %q, want %q (err: %v)", le.Field, tc.wantField, err)
			}
		})
	}

	// Also refuse unknown keys inside the {min, max} struct via YAML KnownFields.
	unknownBound := `version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          x: {min: 0, extra: 1}
`
	if _, err := sceneformat.Parse([]byte(unknownBound)); err == nil {
		t.Fatal("expected parse error for unknown key inside limit range")
	}

	// Direct Validate checks for NaN and Inf constructed in Go.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, tc := range []struct {
		name     string
		lim      sceneformat.TransformLimit
		wantPath string
	}{
		{"nan min", sceneformat.TransformLimit{Min: &nan}, "layers.0.objects.0.limits.x.min"},
		{"inf max", sceneformat.TransformLimit{Max: &inf}, "layers.0.objects.0.limits.x.max"},
	} {
		t.Run("validate "+tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{
					Name: "level",
					Objects: []sceneformat.ObjectDoc{{
						ID:     "crate",
						Limits: map[string]sceneformat.TransformLimit{"x": tc.lim},
					}},
				}},
			}
			err := sceneformat.Validate(doc)
			if err == nil {
				t.Fatal("expected Validate error, got nil")
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("error %T is not *FieldError", err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.wantPath {
				t.Fatalf("path = %q, want %q", got, tc.wantPath)
			}
		})
	}
}

func TestLimitsOverrideResolveAndClone(t *testing.T) {
	base := `version: 4
layers:
  - name: level
    objects:
      - id: door
        x: 0
        rotY: 0
        limits:
          x: {min: -1, max: 1}
          rotY: {min: 0, max: 1.5}
`
	child := `version: 4
inherits: base.scene.yaml
overrides:
  door:
    limits:
      rotY: {min: 0, max: 2.0}
      scaleX: {min: 0.5}
`
	childDoc, err := sceneformat.Parse([]byte(child))
	if err != nil {
		t.Fatalf("Parse child: %v", err)
	}
	// Round-trip override encoding before resolve.
	enc, err := sceneformat.Encode(childDoc)
	if err != nil {
		t.Fatalf("Encode child: %v", err)
	}
	if _, err := sceneformat.Parse(enc); err != nil {
		t.Fatalf("Parse encoded child: %v", err)
	}

	resolved, err := sceneformat.Resolve(childDoc, newMemScenes(map[string]string{"base.scene.yaml": base}))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	door := resolved.Layers[0].Objects[0]
	if len(door.Limits) != 3 {
		t.Fatalf("resolved Limits = %+v, want 3 keys (x, rotY, scaleX)", door.Limits)
	}
	if *door.Limits["x"].Max != 1 || *door.Limits["rotY"].Max != 2.0 || *door.Limits["scaleX"].Min != 0.5 {
		t.Fatalf("resolved Limits values = %+v", door.Limits)
	}

	// Clone must deep-copy Min/Max pointers so mutating clone does not affect original.
	cloned := resolved.Clone()
	*cloned.Layers[0].Objects[0].Limits["rotY"].Max = 99
	if *resolved.Layers[0].Objects[0].Limits["rotY"].Max != 2.0 {
		t.Fatalf("mutating Clone changed original Limits")
	}

	// Overriding a key with {} clears its bounds.
	clearYAML := `version: 4
inherits: base.scene.yaml
overrides:
  door:
    limits:
      x: {}
`
	clearDoc, err := sceneformat.Parse([]byte(clearYAML))
	if err != nil {
		t.Fatalf("Parse clear: %v", err)
	}
	cleared, err := sceneformat.Resolve(clearDoc, newMemScenes(map[string]string{"base.scene.yaml": base}))
	if err != nil {
		t.Fatalf("Resolve clear: %v", err)
	}
	xlim := cleared.Layers[0].Objects[0].Limits["x"]
	if xlim.Min != nil || xlim.Max != nil {
		t.Fatalf("cleared x limit = %+v, want [nil, nil]", xlim)
	}
}

func TestLimitsBuild2DAnd3D(t *testing.T) {
	atlas := &sprite.Atlas{
		Frames: map[string]sprite.Frame{
			"box": {Name: "box", W: 16, H: 16, Width: 16, Height: 16},
		},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:       "sprite_box",
					X:        50,
					Y:        -30,
					PosZ:     10,
					Rotation: 3,
					RotX:     -2,
					RotY:     3,
					RotZ:     2,
					ScaleX:   sceneformat.Float32(0.1),
					ScaleY:   sceneformat.Float32(5),
					ScaleZ:   sceneformat.Float32(4),
					Sprite:   &sceneformat.SpriteRef{Atlas: "main", Frame: "box"},
					Limits: map[string]sceneformat.TransformLimit{
						"x":        {Min: sceneformat.Float32(-10), Max: sceneformat.Float32(20)},
						"y":        {Min: sceneformat.Float32(0)},
						"posZ":     {Max: sceneformat.Float32(3)},
						"rotation": {Max: sceneformat.Float32(1)},
						"rotX":     {Min: sceneformat.Float32(-0.5)},
						"rotY":     {Max: sceneformat.Float32(0.8)},
						"rotZ":     {Max: sceneformat.Float32(0.4)},
						"scaleX":   {Min: sceneformat.Float32(0.5)},
						"scaleY":   {Max: sceneformat.Float32(2)},
						"scaleZ":   {Max: sceneformat.Float32(1.5)},
					},
				},
			},
		}},
	}

	// 2D Build clamps sprite and BuiltObject.World without mutating doc.
	built2D, err := sceneformat.Build(doc, sceneformat.AtlasMap{"main": atlas})
	if err != nil {
		t.Fatalf("Build 2D: %v", err)
	}
	bo := built2D.Object("sprite_box")
	if bo.Sprite.X != 20 || bo.Sprite.Y != 0 || bo.Sprite.Rotation != 1 || bo.Sprite.ScaleX != 0.5 || bo.Sprite.ScaleY != 2 {
		t.Fatalf("2D built sprite = (x=%v y=%v rot=%v sx=%v sy=%v), want (20, 0, 1, 0.5, 2)", bo.Sprite.X, bo.Sprite.Y, bo.Sprite.Rotation, bo.Sprite.ScaleX, bo.Sprite.ScaleY)
	}
	if bo.World.Tx != 20 || bo.World.Ty != 0 {
		t.Fatalf("2D BuiltObject.World translation = (%v, %v), want (20, 0)", bo.World.Tx, bo.World.Ty)
	}
	if doc.Layers[0].Objects[0].X != 50 {
		t.Fatalf("Build mutated doc.X to %v, want 50 preserved", doc.Layers[0].Objects[0].X)
	}

	// 3D BuildNodes3D clamps node local transform without mutating doc.
	root := scene3d.NewNode("root")
	nodes, err := sceneformat.BuildNodes3D(doc, root)
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	n := nodes.Objects["sprite_box"]
	wantPos := math3d.Vec3{X: 20, Y: 0, Z: 3}
	if !math3d.ApproxEqual(n.Local.Pos.X, wantPos.X, 1e-5) || !math3d.ApproxEqual(n.Local.Pos.Y, wantPos.Y, 1e-5) || !math3d.ApproxEqual(n.Local.Pos.Z, wantPos.Z, 1e-5) {
		t.Fatalf("3D node Pos = %v, want %v", n.Local.Pos, wantPos)
	}
	wantScale := math3d.Vec3{X: 0.5, Y: 2, Z: 1.5}
	if n.Local.Scale != wantScale {
		t.Fatalf("3D node Scale = %v, want %v", n.Local.Scale, wantScale)
	}
	wantRot := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.4).
		Mul(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.8)).
		Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -0.5))
	if !(math.Abs(float64(n.Local.Rot.Dot(wantRot))) >= 0.9999) {
		t.Fatalf("3D node Rot = %v, want %v", n.Local.Rot, wantRot)
	}
}

func TestLimitsMerge3Way(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{{
				ID:     "crate",
				Limits: map[string]sceneformat.TransformLimit{"x": {Min: sceneformat.Float32(-2), Max: sceneformat.Float32(2)}},
			}},
		}},
	}
	ours := base.Clone()
	ours.Layers[0].Objects[0].Limits["rotY"] = sceneformat.TransformLimit{Max: sceneformat.Float32(0.8)}
	theirs := base.Clone()
	theirs.Layers[0].Objects[0].Limits["y"] = sceneformat.TransformLimit{Min: sceneformat.Float32(0)}

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected merge conflicts: %+v", res.Conflicts)
	}
	got := res.Doc.Layers[0].Objects[0].Limits
	if len(got) != 3 || *got["rotY"].Max != 0.8 || *got["y"].Min != 0 || *got["x"].Max != 2 {
		t.Fatalf("merged Limits = %+v", got)
	}

	// Conflicting edit on same bound produces a conflict.
	oursC := base.Clone()
	*oursC.Layers[0].Objects[0].Limits["x"].Max = 3
	theirsC := base.Clone()
	*theirsC.Layers[0].Objects[0].Limits["x"].Max = 4
	resC, err := sceneformat.Merge(base, oursC, theirsC)
	if err != nil {
		t.Fatalf("Merge conflict case: %v", err)
	}
	if !resC.HasConflicts() {
		t.Fatal("expected merge conflict on conflicting limits.x.max")
	}
}

func TestLimitsSceneSchemaValidation(t *testing.T) {
	s, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	valid := []byte(`version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          x: {min: -2, max: 2}
          rotY: {max: 0.8}
`)
	if err := s.ValidateYAML(valid); err != nil {
		t.Fatalf("SceneSchema rejected valid limits: %v", err)
	}
	badKey := []byte(`version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          unknownProp: {max: 1}
`)
	if err := s.ValidateYAML(badKey); err == nil {
		t.Fatal("SceneSchema accepted unknown limits property key")
	}
	badBound := []byte(`version: 4
layers:
  - name: level
    objects:
      - id: crate
        limits:
          x: {min: 0, bogus: 1}
`)
	if err := s.ValidateYAML(badBound); err == nil {
		t.Fatal("SceneSchema accepted unknown key inside TransformLimit")
	}
}

func TestLimitsLightmapSceneHash(t *testing.T) {
	makeDoc := func(x float32, limits map[string]sceneformat.TransformLimit) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "level",
				Objects: []sceneformat.ObjectDoc{{
					ID:       "wall",
					X:        x,
					Mesh:     sceneformat.MeshBox,
					Limits:   limits,
					Lightmap: &sceneformat.LightmapDoc{Static: true},
				}},
			}},
		}
	}

	hClamped := sceneformat.LightmapSceneHash(makeDoc(5, map[string]sceneformat.TransformLimit{
		"x": {Max: sceneformat.Float32(2)},
	}))
	hAuthored := sceneformat.LightmapSceneHash(makeDoc(2, nil))
	if hClamped != hAuthored {
		t.Fatalf("clamped static object hash %s != equivalent authored hash %s", hClamped, hAuthored)
	}

	hMovedLimit := sceneformat.LightmapSceneHash(makeDoc(5, map[string]sceneformat.TransformLimit{
		"x": {Max: sceneformat.Float32(3)},
	}))
	if hMovedLimit == hClamped {
		t.Fatal("changing limits.x.max on a static object did not change LightmapSceneHash")
	}

	// CSG children inside a static CSG combiner also hash their clamped transforms.
	makeCSG := func(childX float32, limits map[string]sceneformat.TransformLimit) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "level",
				Objects: []sceneformat.ObjectDoc{{
					ID:       "comb",
					CSG:      &sceneformat.CSGDoc{Op: "union"},
					Lightmap: &sceneformat.LightmapDoc{Static: true},
					Children: []sceneformat.ObjectDoc{{
						ID:     "part",
						X:      childX,
						CSG:    &sceneformat.CSGDoc{Shape: "box", Size: [3]float32{1, 1, 1}},
						Limits: limits,
					}},
				}},
			}},
		}
	}
	hCSGClamped := sceneformat.LightmapSceneHash(makeCSG(5, map[string]sceneformat.TransformLimit{
		"x": {Max: sceneformat.Float32(2)},
	}))
	hCSGAuthored := sceneformat.LightmapSceneHash(makeCSG(2, nil))
	if hCSGClamped != hCSGAuthored {
		t.Fatalf("clamped CSG child hash %s != equivalent authored hash %s", hCSGClamped, hCSGAuthored)
	}
}

func TestLimitsScaleZeroAndMirror(t *testing.T) {
	// Negative (mirrored) scale is preserved when scaleX is not in Limits.
	mirrored := &sceneformat.ObjectDoc{
		ID:     "mirror",
		X:      5,
		ScaleX: sceneformat.Float32(-1),
		Limits: map[string]sceneformat.TransformLimit{
			"x": {Max: sceneformat.Float32(2)},
		},
	}
	tr3D := sceneformat.ObjectLocalTransform3D(mirrored)
	if tr3D.Pos.X != 2 || tr3D.Scale.X != -1 {
		t.Fatalf("unbounded negative scale 3D = (posX=%v, scaleX=%v), want (2, -1)", tr3D.Pos.X, tr3D.Scale.X)
	}
	if tr2D := mirrored.LocalTransform(); tr2D.Tx != 2 || tr2D.A != -1 {
		t.Fatalf("unbounded negative scale 2D = (tx=%v, a=%v), want (2, -1)", tr2D.Tx, tr2D.A)
	}

	// Negative scale bounded to a negative range clamps while preserving mirror sign.
	negBounded := &sceneformat.ObjectDoc{
		ID:     "neg",
		ScaleX: sceneformat.Float32(-3),
		Limits: map[string]sceneformat.TransformLimit{
			"scaleX": {Min: sceneformat.Float32(-2), Max: sceneformat.Float32(-0.5)},
		},
	}
	if got := sceneformat.ObjectLocalTransform3D(negBounded).Scale.X; got != -2 {
		t.Fatalf("negative bounded scaleX = %v, want -2", got)
	}

	// Zero scale clamped up to positive minimum.
	zeroScale := &sceneformat.ObjectDoc{
		ID:     "zero",
		ScaleX: sceneformat.Float32(0),
		Limits: map[string]sceneformat.TransformLimit{
			"scaleX": {Min: sceneformat.Float32(0.5)},
		},
	}
	if got := sceneformat.ObjectLocalTransform3D(zeroScale).Scale.X; got != 0.5 {
		t.Fatalf("zero scaleX clamped = %v, want 0.5", got)
	}

	// Default nil scale (1) clamped down allocates ScaleX on ClampLimits.
	nilScale := &sceneformat.ObjectDoc{
		ID: "default_scale",
		Limits: map[string]sceneformat.TransformLimit{
			"scaleX": {Max: sceneformat.Float32(0.5)},
		},
	}
	if !nilScale.ClampLimits() || nilScale.ScaleX == nil || *nilScale.ScaleX != 0.5 {
		t.Fatalf("ClampLimits on nil ScaleX = %v, want 0.5", nilScale.ScaleX)
	}
}
