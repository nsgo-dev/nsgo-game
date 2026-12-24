package sceneformat_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestPhysics3DSettingsRoundTrip(t *testing.T) {
	src := `version: 4
name: moon_base
physics3d:
  gravity: [0, -1.62, 0]
  solverIterations: 12
  substeps: 6
  fixedStep: 0.01
layers:
  - name: main
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if doc.Physics3D == nil {
		t.Fatal("doc.Physics3D is nil")
	}
	if doc.Physics3D.Gravity == nil || *doc.Physics3D.Gravity != [3]float32{0, -1.62, 0} {
		t.Fatalf("Gravity = %v, want [0 -1.62 0]", doc.Physics3D.Gravity)
	}
	if doc.Physics3D.SolverIterations == nil || *doc.Physics3D.SolverIterations != 12 {
		t.Fatalf("SolverIterations = %v, want 12", doc.Physics3D.SolverIterations)
	}
	if doc.Physics3D.Substeps == nil || *doc.Physics3D.Substeps != 6 {
		t.Fatalf("Substeps = %v, want 6", doc.Physics3D.Substeps)
	}
	if doc.Physics3D.FixedStep == nil || *doc.Physics3D.FixedStep != 0.01 {
		t.Fatalf("FixedStep = %v, want 0.01", doc.Physics3D.FixedStep)
	}
	if got := doc.Physics3D.FixedStepDuration(); got != 10*time.Millisecond {
		t.Fatalf("FixedStepDuration() = %v, want 10ms", got)
	}

	enc, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	reparsed, err := sceneformat.Parse(enc)
	if err != nil {
		t.Fatalf("re-Parse: %v", err)
	}
	enc2, err := sceneformat.Encode(reparsed)
	if err != nil {
		t.Fatalf("re-Encode: %v", err)
	}
	if string(enc) != string(enc2) {
		t.Fatalf("non-deterministic round-trip:\n--- first ---\n%s\n--- second ---\n%s", enc, enc2)
	}

	// Explicit zero gravity must survive round-trip as non-nil [0, 0, 0].
	zeroSrc := `version: 4
physics3d:
  gravity: [0, 0, 0]
layers:
  - name: main
`
	zdoc, err := sceneformat.Parse([]byte(zeroSrc))
	if err != nil {
		t.Fatalf("Parse zero gravity: %v", err)
	}
	if zdoc.Physics3D == nil || zdoc.Physics3D.Gravity == nil || *zdoc.Physics3D.Gravity != [3]float32{0, 0, 0} {
		t.Fatalf("zero gravity parsed as %+v, want &[0 0 0]", zdoc.Physics3D)
	}
	zenc, err := sceneformat.Encode(zdoc)
	if err != nil {
		t.Fatalf("Encode zero gravity: %v", err)
	}
	zdoc2, err := sceneformat.Parse(zenc)
	if err != nil {
		t.Fatalf("re-Parse zero gravity: %v", err)
	}
	if zdoc2.Physics3D == nil || zdoc2.Physics3D.Gravity == nil || *zdoc2.Physics3D.Gravity != [3]float32{0, 0, 0} {
		t.Fatalf("zero gravity lost on round-trip: %+v", zdoc2.Physics3D)
	}

	// Nil receiver helpers must be safe no-ops.
	var nilPhys *sceneformat.Physics3DDoc
	if nilPhys.Clone() != nil {
		t.Fatal("nil Clone() != nil")
	}
	if nilPhys.FixedStepDuration() != 0 {
		t.Fatalf("nil FixedStepDuration() = %v, want 0", nilPhys.FixedStepDuration())
	}
	w := physics3d.NewWorld()
	nilPhys.ApplyWorld(w)
	if w.Gravity != (physics3d.Vec3{Y: -9.81}) {
		t.Fatalf("nil ApplyWorld mutated gravity to %v", w.Gravity)
	}
}

func TestPhysics3DSettingsValidation(t *testing.T) {
	base := func(p *sceneformat.Physics3DDoc) *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version:   sceneformat.CurrentVersion,
			Physics3D: p,
			Layers:    []sceneformat.LayerDoc{{Name: "main"}},
		}
	}

	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	ninf := float32(math.Inf(-1))
	cases := []struct {
		name     string
		doc      *sceneformat.SceneDoc
		wantPath string
	}{
		{"nan gravity x", base(&sceneformat.Physics3DDoc{Gravity: &[3]float32{nan, 0, 0}}), "physics3d.gravity"},
		{"inf gravity y", base(&sceneformat.Physics3DDoc{Gravity: &[3]float32{0, inf, 0}}), "physics3d.gravity"},
		{"neg inf gravity z", base(&sceneformat.Physics3DDoc{Gravity: &[3]float32{0, 0, ninf}}), "physics3d.gravity"},
		{"zero solverIterations", base(&sceneformat.Physics3DDoc{SolverIterations: sceneformat.Int(0)}), "physics3d.solverIterations"},
		{"negative solverIterations", base(&sceneformat.Physics3DDoc{SolverIterations: sceneformat.Int(-4)}), "physics3d.solverIterations"},
		{"zero substeps", base(&sceneformat.Physics3DDoc{Substeps: sceneformat.Int(0)}), "physics3d.substeps"},
		{"negative substeps", base(&sceneformat.Physics3DDoc{Substeps: sceneformat.Int(-1)}), "physics3d.substeps"},
		{"zero fixedStep", base(&sceneformat.Physics3DDoc{FixedStep: sceneformat.Float32(0)}), "physics3d.fixedStep"},
		{"negative fixedStep", base(&sceneformat.Physics3DDoc{FixedStep: sceneformat.Float32(-0.01)}), "physics3d.fixedStep"},
		{"nan fixedStep", base(&sceneformat.Physics3DDoc{FixedStep: &nan}), "physics3d.fixedStep"},
		{"inf fixedStep", base(&sceneformat.Physics3DDoc{FixedStep: &inf}), "physics3d.fixedStep"},
		{"overflow fixedStep", base(&sceneformat.Physics3DDoc{FixedStep: sceneformat.Float32(1e20)}), "physics3d.fixedStep"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := sceneformat.Validate(tc.doc)
			if err == nil {
				t.Fatalf("expected error on %s, got nil", tc.wantPath)
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("err = %T (%v), want *FieldError", err, err)
			}
			if got := strings.Join(fe.Path, "."); got != tc.wantPath {
				t.Fatalf("FieldError.Path = %q, want %q (err: %v)", got, tc.wantPath, err)
			}
		})
	}
}

func TestPhysics3DSettingsStrictYAML(t *testing.T) {
	badInputs := []struct {
		name string
		yaml string
	}{
		{
			"unknown field",
			"version: 4\nphysics3d:\n  gravity: [0, -9.81, 0]\n  bogus: 1\nlayers:\n  - name: main\n",
		},
		{
			"duplicate field",
			"version: 4\nphysics3d:\n  substeps: 4\n  substeps: 8\nlayers:\n  - name: main\n",
		},
		{
			"short gravity tuple",
			"version: 4\nphysics3d:\n  gravity: [0, -9.81]\nlayers:\n  - name: main\n",
		},
		{
			"oversized gravity tuple",
			"version: 4\nphysics3d:\n  gravity: [0, -9.81, 0, 1]\nlayers:\n  - name: main\n",
		},
		{
			"non-mapping physics3d",
			"version: 4\nphysics3d: [0, -9.81, 0]\nlayers:\n  - name: main\n",
		},
	}

	for _, tc := range badInputs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected Parse error for %s, got nil", tc.name)
			}
		})
	}
}

func TestPhysics3DSettingsCloneResolveMergeAndPartition(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Physics3D: &sceneformat.Physics3DDoc{
			Gravity:          &[3]float32{0, -1.62, 0},
			SolverIterations: sceneformat.Int(10),
			Substeps:         sceneformat.Int(5),
			FixedStep:        sceneformat.Float32(0.01),
		},
		Layers: []sceneformat.LayerDoc{{Name: "main"}},
	}

	// Clone independence.
	cloned := doc.Clone()
	cloned.Physics3D.Gravity[1] = -20
	*cloned.Physics3D.SolverIterations = 2
	*cloned.Physics3D.Substeps = 1
	*cloned.Physics3D.FixedStep = 0.05
	if *doc.Physics3D.Gravity != ([3]float32{0, -1.62, 0}) ||
		*doc.Physics3D.SolverIterations != 10 ||
		*doc.Physics3D.Substeps != 5 ||
		*doc.Physics3D.FixedStep != 0.01 {
		t.Fatalf("mutating Clone affected original: %+v", doc.Physics3D)
	}

	// Inheritance via Resolve: child inherits base's Physics3D when unset and replaces when set.
	baseYAML := `version: 4
physics3d:
  gravity: [0, -3.72, 0]
  solverIterations: 12
layers:
  - name: main
`
	scenes := mapScenes{"base.scene.yaml": baseYAML}
	c1 := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Inherits: "base.scene.yaml",
	}
	r1, err := sceneformat.Resolve(c1, scenes)
	if err != nil {
		t.Fatalf("Resolve childInherit: %v", err)
	}
	if r1.Physics3D == nil || r1.Physics3D.Gravity == nil || *r1.Physics3D.Gravity != ([3]float32{0, -3.72, 0}) {
		t.Fatalf("inherited Physics3D = %+v, want mars gravity", r1.Physics3D)
	}
	if r1.Physics3D.SolverIterations == nil || *r1.Physics3D.SolverIterations != 12 {
		t.Fatalf("inherited SolverIterations = %v, want 12", r1.Physics3D.SolverIterations)
	}

	c2 := &sceneformat.SceneDoc{
		Version:   sceneformat.CurrentVersion,
		Inherits:  "base.scene.yaml",
		Physics3D: &sceneformat.Physics3DDoc{Gravity: &[3]float32{0, 0, 0}},
	}
	r2, err := sceneformat.Resolve(c2, scenes)
	if err != nil {
		t.Fatalf("Resolve childOverride: %v", err)
	}
	if r2.Physics3D == nil || r2.Physics3D.Gravity == nil || *r2.Physics3D.Gravity != ([3]float32{0, 0, 0}) {
		t.Fatalf("overridden Physics3D = %+v, want zero gravity", r2.Physics3D)
	}

	// Three-way Merge: non-conflicting fields merge cleanly; conflicting gravity records conflict and ApplyConflictField resolves it.
	baseDoc := doc.Clone()
	ours := doc.Clone()
	ours.Physics3D.Gravity = &[3]float32{0, 0, 0}
	theirs := doc.Clone()
	theirs.Physics3D.Substeps = sceneformat.Int(8)
	res, err := sceneformat.Merge(baseDoc, ours, theirs)
	if err != nil {
		t.Fatalf("Merge clean: %v", err)
	}
	if res.HasConflicts() {
		t.Fatalf("unexpected conflicts: %+v", res.Conflicts)
	}
	if *res.Doc.Physics3D.Gravity != ([3]float32{0, 0, 0}) || *res.Doc.Physics3D.Substeps != 8 {
		t.Fatalf("merged Physics3D = %+v, want gravity=[0,0,0] substeps=8", res.Doc.Physics3D)
	}

	theirsConflict := doc.Clone()
	theirsConflict.Physics3D.Gravity = &[3]float32{9.81, 0, 0}
	resC, err := sceneformat.Merge(baseDoc, ours, theirsConflict)
	if err != nil {
		t.Fatalf("Merge conflict: %v", err)
	}
	if len(resC.Conflicts) != 1 || resC.Conflicts[0].Field != "physics3d.gravity" {
		t.Fatalf("conflicts = %+v, want single conflict on physics3d.gravity", resC.Conflicts)
	}
	resolved := resC.Doc.Clone()
	if err := sceneformat.ApplyConflictField(resolved, theirsConflict, resC.Conflicts[0]); err != nil {
		t.Fatalf("ApplyConflictField: %v", err)
	}
	if resolved.Physics3D == nil || resolved.Physics3D.Gravity == nil || *resolved.Physics3D.Gravity != ([3]float32{9.81, 0, 0}) {
		t.Fatalf("after ApplyConflictField Gravity = %+v, want [9.81 0 0]", resolved.Physics3D)
	}

	// Delete/modify conflict.
	oursDel := baseDoc.Clone()
	oursDel.Physics3D = nil
	resDelMod, err := sceneformat.Merge(baseDoc, oursDel, theirs)
	if err != nil {
		t.Fatalf("Merge delete/modify: %v", err)
	}
	if len(resDelMod.Conflicts) != 1 || resDelMod.Conflicts[0].Kind != sceneformat.ConflictDeleteModify || resDelMod.Conflicts[0].Field != "physics3d" {
		t.Fatalf("conflicts = %+v, want delete/modify on physics3d", resDelMod.Conflicts)
	}

	// PartitionScene clones Physics3D into AlwaysLoaded.
	partDoc := &sceneformat.SceneDoc{
		Version:   sceneformat.CurrentVersion,
		Name:      "Partitioned",
		Physics3D: doc.Physics3D.Clone(),
		Partition: &sceneformat.Partition{
			CellSize:     64,
			LoadRadius:   1,
			UnloadRadius: 2,
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "a", X: 10, Y: 10, AlwaysLoaded: true},
				{ID: "b", X: 100, Y: 10},
			},
		}},
	}
	partRes, err := sceneformat.PartitionScene(partDoc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatalf("PartitionScene: %v", err)
	}
	if partRes.AlwaysLoaded.Physics3D == nil || *partRes.AlwaysLoaded.Physics3D.Gravity != ([3]float32{0, -1.62, 0}) {
		t.Fatalf("AlwaysLoaded.Physics3D = %+v, want lunar gravity", partRes.AlwaysLoaded.Physics3D)
	}
	partDoc.Physics3D.Gravity[1] = -99
	if partRes.AlwaysLoaded.Physics3D.Gravity[1] != -1.62 {
		t.Fatalf("mutating partDoc.Physics3D affected AlwaysLoaded.Physics3D")
	}
}

func TestPhysics3DSettingsSchemaValidation(t *testing.T) {
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	valid := map[string]any{
		"version": 4,
		"physics3d": map[string]any{
			"gravity":          []any{0.0, -1.62, 0.0},
			"solverIterations": 12,
			"substeps":         6,
			"fixedStep":        0.016666668,
		},
	}
	if err := schema.Validate(valid); err != nil {
		t.Fatalf("valid scene with physics3d failed schema validation: %v", err)
	}
	invalid := map[string]any{
		"version": 4,
		"physics3d": map[string]any{
			"solverIterations": 0,
		},
	}
	if err := schema.Validate(invalid); err == nil {
		t.Fatal("schema accepted solverIterations: 0")
	}
}

func TestBuildPhysicsPerSceneGravityAndFallback(t *testing.T) {
	makeScene := func(physBlock string) *sceneformat.SceneDoc {
		t.Helper()
		src := "version: 4\n" + physBlock + `layers:
  - name: main
    objects:
      - id: crate
        y: 10
        components:
          body3d:
            version: 1
            kind: dynamic
            mass: 1
          collider3d:
            version: 1
            shape: box
`
		doc, err := sceneformat.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return doc
	}

	// Project settings from game.yaml: custom gravity (-5 m/s^2) and 14 iterations.
	projFile := &project.File{
		Physics: &project.Physics{
			Gravity3D:          &project.Vec3{Y: -5},
			SolverIterations3D: 14,
		},
	}
	projSettings := projFile.PhysicsSettings()

	t.Run("zero gravity overrides game.yaml and keeps body floating", func(t *testing.T) {
		doc := makeScene("physics3d:\n  gravity: [0, 0, 0]\n")
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ps, err := sceneformat.BuildPhysics(built, projSettings, nil)
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}
		if ps.World3D.Gravity != (physics3d.Vec3{}) {
			t.Fatalf("World3D.Gravity = %v, want {0 0 0}", ps.World3D.Gravity)
		}
		// Unset scene fields still inherit project settings.
		if ps.World3D.SolverIterations != 14 {
			t.Fatalf("World3D.SolverIterations = %d, want 14 from project", ps.World3D.SolverIterations)
		}
		for range 30 {
			ps.Step(time.Second / 60)
		}
		pos := ps.Bodies3D["crate"].Pos
		if !(math.Abs(float64(pos.X)) <= 1e-4) || !(math.Abs(float64(pos.Y-10)) <= 1e-4) || !(math.Abs(float64(pos.Z)) <= 1e-4) {
			t.Fatalf("zero-gravity crate drifted to %v, want (0, 10, 0)", pos)
		}
	})

	t.Run("sideways gravity and solver knobs in BuildPhysics and BuildPhysics3D", func(t *testing.T) {
		doc := makeScene("physics3d:\n  gravity: [9.81, 0, 0]\n  solverIterations: 16\n  substeps: 6\n")
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ps, err := sceneformat.BuildPhysics(built, projSettings, nil)
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}
		if ps.World3D.Gravity != (physics3d.Vec3{X: 9.81}) {
			t.Fatalf("World3D.Gravity = %v, want {9.81 0 0}", ps.World3D.Gravity)
		}
		if ps.World3D.SolverIterations != 16 || ps.World3D.Substeps != 6 {
			t.Fatalf("solverIterations=%d substeps=%d, want 16, 6", ps.World3D.SolverIterations, ps.World3D.Substeps)
		}
		for range 30 {
			ps.Step(time.Second / 60)
		}
		pos := ps.Bodies3D["crate"].Pos
		if !(pos.X > 0.5) || !(math.Abs(float64(pos.Y-10)) <= 1e-3) {
			t.Fatalf("sideways-gravity crate at %v, want X > 0.5 and Y ≈ 10", pos)
		}

		// Also verify BuildPhysics3D (Nodes3D path).
		root := scene3d.NewNode("root")
		nodes, err := sceneformat.BuildNodes3D(doc, root)
		if err != nil {
			t.Fatalf("BuildNodes3D: %v", err)
		}
		w3d, err := sceneformat.BuildPhysics3D(nodes, nil, projSettings, nil)
		if err != nil {
			t.Fatalf("BuildPhysics3D: %v", err)
		}
		if w3d.World.Gravity != (physics3d.Vec3{X: 9.81}) || w3d.World.SolverIterations != 16 || w3d.World.Substeps != 6 {
			t.Fatalf("BuildPhysics3D world = (%v, iter=%d, sub=%d), want ({9.81 0 0}, 16, 6)", w3d.World.Gravity, w3d.World.SolverIterations, w3d.World.Substeps)
		}
	})

	t.Run("omitted physics3d falls back to game.yaml gravity3D", func(t *testing.T) {
		doc := makeScene("")
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ps, err := sceneformat.BuildPhysics(built, projSettings, nil)
		if err != nil {
			t.Fatalf("BuildPhysics: %v", err)
		}
		if ps.World3D.Gravity != (physics3d.Vec3{Y: -5}) {
			t.Fatalf("World3D.Gravity = %v, want {0 -5 0} from game.yaml", ps.World3D.Gravity)
		}
		if ps.World3D.SolverIterations != 14 {
			t.Fatalf("World3D.SolverIterations = %d, want 14 from game.yaml", ps.World3D.SolverIterations)
		}
	})
}
