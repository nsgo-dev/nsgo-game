package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestRagdollComponentsRegisteredAndSchema(t *testing.T) {
	names := sceneformat.PhysicsComponentNames()
	for _, want := range []string{sceneformat.Ragdoll3DComponentName, sceneformat.RagdollBone3DComponentName} {
		if !slices.Contains(names, want) {
			t.Fatalf("PhysicsComponentNames() = %v, missing %q", names, want)
		}
		if !sceneformat.IsPhysicsComponent(want) {
			t.Fatalf("IsPhysicsComponent(%q) = false, want true", want)
		}
	}
	reg := sceneformat.PhysicsComponentRegistry()
	for _, want := range []string{sceneformat.Ragdoll3DComponentName, sceneformat.RagdollBone3DComponentName} {
		if _, ok := reg.Lookup(want); !ok {
			t.Fatalf("PhysicsComponentRegistry() missing %q", want)
		}
	}
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema(nil): %v", err)
	}
	comps := schema.Definitions["Components"]
	if comps == nil {
		t.Fatal("SceneSchema(nil) missing Components definition")
	}
	for _, want := range []string{sceneformat.Ragdoll3DComponentName, sceneformat.RagdollBone3DComponentName} {
		if comps.Property(want) == nil {
			t.Fatalf("SceneSchema(nil) Components missing %q", want)
		}
	}
}

func TestRagdollComponentFieldValidation(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	cases := []struct {
		name string
		comp string
		data map[string]any
		want string
	}{
		{
			name: "ragdoll3d unknown field",
			comp: sceneformat.Ragdoll3DComponentName,
			data: map[string]any{"bogus": 1},
			want: "unknown field",
		},
		{
			name: "ragdoll3d negative mass",
			comp: sceneformat.Ragdoll3DComponentName,
			data: map[string]any{"mass": -1.0},
			want: "below the minimum",
		},
		{
			name: "ragdoll3d swingLimit above pi",
			comp: sceneformat.Ragdoll3DComponentName,
			data: map[string]any{"swingLimit": 4.0},
			want: "above the maximum",
		},
		{
			name: "ragdollBone3d unknown field",
			comp: sceneformat.RagdollBone3DComponentName,
			data: map[string]any{"extra": true},
			want: "unknown field",
		},
		{
			name: "ragdollBone3d short hingeAxis",
			comp: sceneformat.RagdollBone3DComponentName,
			data: map[string]any{"hingeAxis": []any{1.0, 0.0}},
			want: "3 numbers",
		},
		{
			name: "ragdollBone3d non-numeric hingeAxis",
			comp: sceneformat.RagdollBone3DComponentName,
			data: map[string]any{"hingeAxis": []any{"x", 0.0, 0.0}},
			want: "want number",
		},
		{
			name: "ragdollBone3d NaN hingeAxis",
			comp: sceneformat.RagdollBone3DComponentName,
			data: map[string]any{"hingeAxis": [3]float64{math.NaN(), 0, 0}},
			want: "must be finite",
		},
		{
			name: "ragdoll3d unknown mode",
			comp: sceneformat.Ragdoll3DComponentName,
			data: map[string]any{"mode": "floating"},
			want: "must be one of",
		},
		{
			name: "ragdoll3d negative driveStiffness",
			comp: sceneformat.Ragdoll3DComponentName,
			data: map[string]any{"driveStiffness": -10.0},
			want: "below the minimum",
		},
		{
			name: "ragdoll3d negative driveDamping",
			comp: sceneformat.Ragdoll3DComponentName,
			data: map[string]any{"driveDamping": -1.0},
			want: "below the minimum",
		},
		{
			name: "ragdoll3d negative driveMaxTorque",
			comp: sceneformat.Ragdoll3DComponentName,
			data: map[string]any{"driveMaxTorque": -5.0},
			want: "below the minimum",
		},
		{
			name: "ragdoll3d NaN driveStiffness",
			comp: sceneformat.Ragdoll3DComponentName,
			data: map[string]any{"driveStiffness": math.NaN()},
			want: "must be finite",
		},
		{
			name: "ragdoll3d Inf driveDamping",
			comp: sceneformat.Ragdoll3DComponentName,
			data: map[string]any{"driveDamping": math.Inf(1)},
			want: "must be finite",
		},
		{
			name: "ragdollBone3d unknown mode",
			comp: sceneformat.RagdollBone3DComponentName,
			data: map[string]any{"mode": "powered"},
			want: "must be one of",
		},
		{
			name: "ragdollBone3d negative driveStiffness",
			comp: sceneformat.RagdollBone3DComponentName,
			data: map[string]any{"driveStiffness": -0.5},
			want: "below the minimum",
		},
		{
			name: "ragdollBone3d NaN driveMaxTorque",
			comp: sceneformat.RagdollBone3DComponentName,
			data: map[string]any{"driveMaxTorque": math.NaN()},
			want: "must be finite",
		},
		{
			name: "ragdollBone3d Inf hingeAxis",
			comp: sceneformat.RagdollBone3DComponentName,
			data: map[string]any{"hingeAxis": [3]float64{0, math.Inf(1), 0}},
			want: "must be finite",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := reg.CheckComponent(tc.comp, tc.data)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("CheckComponent(%q) = %v, want substring %q", tc.comp, err, tc.want)
			}
		})
	}
}

func TestRagdollParseWithValidationErrorsLocateFileLineCol(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	layers := testPhysicsLayers(t)

	t.Run("unknown layer", func(t *testing.T) {
		src := `version: 4
layers:
  - name: world
    objects:
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d:
            layer: ghost
`
		_, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{
			File:          "scenes/rag.scene.yaml",
			Components:    reg,
			PhysicsLayers: layers,
		})
		var le *loaderr.Error
		if !errors.As(err, &le) {
			t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
		}
		if le.File != "scenes/rag.scene.yaml" || le.Line != 10 || le.Column <= 0 {
			t.Fatalf("loc = %s:%d:%d, want scenes/rag.scene.yaml:10:>0 (%v)", le.File, le.Line, le.Column, err)
		}
		if !strings.Contains(le.Problem, `unknown physics layer "ghost"`) {
			t.Fatalf("problem = %q", le.Problem)
		}
	})

	t.Run("ragdollBone3d outside hierarchy", func(t *testing.T) {
		src := `version: 4
layers:
  - name: world
    objects:
      - id: loose_bone
        mesh: capsule
        components:
          ragdollBone3d:
            radius: 0.05
`
		_, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{
			File:       "scenes/loose.scene.yaml",
			Components: reg,
		})
		var le *loaderr.Error
		if !errors.As(err, &le) {
			t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
		}
		if le.File != "scenes/loose.scene.yaml" || le.Line != 8 || le.Column <= 0 {
			t.Fatalf("loc = %s:%d:%d, want scenes/loose.scene.yaml:8:>0 (%v)", le.File, le.Line, le.Column, err)
		}
		if !strings.Contains(le.Problem, "ragdollBone3d must be inside a ragdoll3d hierarchy") {
			t.Fatalf("problem = %q", le.Problem)
		}
	})

	t.Run("non-uniform bone scale", func(t *testing.T) {
		src := `version: 4
layers:
  - name: world
    objects:
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d: { swingLimit: 0.8 }
        children:
          - id: spine
            y: 0.35
            scaleX: 2.0
            mesh: capsule
`
		_, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{
			File:       "scenes/skew.scene.yaml",
			Components: reg,
		})
		var le *loaderr.Error
		if !errors.As(err, &le) {
			t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
		}
		if le.File != "scenes/skew.scene.yaml" || le.Line != 13 || le.Column <= 0 {
			t.Fatalf("loc = %s:%d:%d, want scenes/skew.scene.yaml:13:>0 (%v)", le.File, le.Line, le.Column, err)
		}
		if !strings.Contains(le.Problem, "non-uniform scale") {
			t.Fatalf("problem = %q", le.Problem)
		}
	})

	t.Run("invalid ragdoll3d mode locates file line col", func(t *testing.T) {
		src := `version: 4
layers:
  - name: world
    objects:
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d:
            mode: hover
`
		_, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{
			File:       "scenes/badmode.scene.yaml",
			Components: reg,
		})
		var ce *sceneformat.ComponentError
		if !errors.As(err, &ce) {
			t.Fatalf("expected *sceneformat.ComponentError, got %T: %v", err, err)
		}
		if ce.File != "scenes/badmode.scene.yaml" || ce.Line != 10 || ce.Column <= 0 || ce.Field != "mode" {
			t.Fatalf("loc = %s:%d:%d field=%q, want scenes/badmode.scene.yaml:10:>0 field=mode (%v)", ce.File, ce.Line, ce.Column, ce.Field, err)
		}
		if !strings.Contains(ce.Msg, "must be one of") {
			t.Fatalf("msg = %q", ce.Msg)
		}
	})

	t.Run("negative and NaN driveStiffness locate file line col", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			val  string
			want string
		}{
			{"negative", "-5.0", "below the minimum"},
			{"NaN", ".nan", "must be finite"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				src := `version: 4
layers:
  - name: world
    objects:
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d:
            driveStiffness: ` + tc.val + `
`
				_, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{
					File:       "scenes/baddrive.scene.yaml",
					Components: reg,
				})
				var ce *sceneformat.ComponentError
				if !errors.As(err, &ce) {
					t.Fatalf("expected *sceneformat.ComponentError, got %T: %v", err, err)
				}
				if ce.File != "scenes/baddrive.scene.yaml" || ce.Line != 10 || ce.Column <= 0 || ce.Field != "driveStiffness" {
					t.Fatalf("loc = %s:%d:%d field=%q, want scenes/baddrive.scene.yaml:10:>0 field=driveStiffness (%v)", ce.File, ce.Line, ce.Column, ce.Field, err)
				}
				if !strings.Contains(ce.Msg, tc.want) {
					t.Fatalf("msg = %q, want substring %q", ce.Msg, tc.want)
				}
			})
		}
	})

	t.Run("invalid ragdollBone3d group name", func(t *testing.T) {
		src := `version: 4
layers:
  - name: world
    objects:
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d: { mode: active }
        children:
          - id: spine
            y: 0.35
            mesh: capsule
            components:
              ragdollBone3d:
                group: "upper body"
`
		_, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{
			File:       "scenes/badgroup.scene.yaml",
			Components: reg,
		})
		var le *loaderr.Error
		if !errors.As(err, &le) {
			t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
		}
		if le.File != "scenes/badgroup.scene.yaml" || le.Line != 16 || le.Column <= 0 {
			t.Fatalf("loc = %s:%d:%d, want scenes/badgroup.scene.yaml:16:>0 (%v)", le.File, le.Line, le.Column, err)
		}
		if !strings.Contains(le.Problem, "invalid ragdoll group name") {
			t.Fatalf("problem = %q", le.Problem)
		}
	})

	t.Run("excluded prop allows non-uniform scale", func(t *testing.T) {
		src := `version: 4
layers:
  - name: world
    objects:
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d: { swingLimit: 0.8 }
        children:
          - id: sword
            x: 0.3
            scaleX: 0.05
            scaleY: 1.2
            scaleZ: 0.05
            mesh: box
            components:
              ragdollBone3d: { exclude: true }
`
		if _, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{
			File:       "scenes/sword.scene.yaml",
			Components: reg,
		}); err != nil {
			t.Fatalf("excluded non-uniform prop should be accepted, got: %v", err)
		}
	})
}

func TestBuildRagdollSkeletonMappingAndRoundTrip(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	layers := testPhysicsLayers(t)
	src := `version: 4
layers:
  - name: world
    objects:
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d:
            layer: player
            mask: [walls]
            mass: 60
            radius: 0.09
            swingLimit: 0.8
            twistLimit: 0.4
            version: 1
        children:
          - id: spine
            y: 0.35
            mesh: capsule
            children:
              - id: head
                y: 0.4
                mesh: sphere
                components:
                  ragdollBone3d:
                    mass: 6
                    radius: 0.12
                    swingLimit: 0
                    version: 1
              - id: hat
                y: 0.2
                scaleX: 2.0
                mesh: box
                components:
                  ragdollBone3d:
                    exclude: true
                    version: 1
          - id: thigh_l
            x: -0.12
            y: -0.45
            mesh: capsule
            children:
              - id: shin_l
                y: -0.45
                mesh: capsule
                components:
                  ragdollBone3d:
                    hingeAxis: [1, 0, 0]
                    length: 0.4
                    version: 1
`
	doc, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{
		Components:    reg,
		PhysicsLayers: layers,
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	// Verify deterministic encode round-trip.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{
		Components:    reg,
		PhysicsLayers: layers,
	})
	if err != nil {
		t.Fatalf("ParseWith round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}

	hips := &doc.Layers[0].Objects[0]
	skel, err := sceneformat.BuildRagdollSkeleton(hips, nil, layers)
	if err != nil {
		t.Fatalf("BuildRagdollSkeleton: %v", err)
	}
	wantOrder := []string{"hips", "spine", "head", "thigh_l", "shin_l"}
	if len(skel.Bones) != len(wantOrder) {
		t.Fatalf("bones = %d, want %d (hat should be excluded)", len(skel.Bones), len(wantOrder))
	}
	for i, wantID := range wantOrder {
		if skel.Bones[i].ObjectID != wantID {
			t.Fatalf("bone[%d] = %q, want %q", i, skel.Bones[i].ObjectID, wantID)
		}
	}
	// Check parent indices.
	wantParents := []int{-1, 0, 1, 0, 3}
	for i, wp := range wantParents {
		if skel.Joints[i].Parent != wp {
			t.Fatalf("joint[%d] (%s) parent = %d, want %d", i, wantOrder[i], skel.Joints[i].Parent, wp)
		}
	}
	// Check lengths: hips->spine=0.35, spine->head=0.4, head(leaf)=0.25, thigh_l->shin_l=0.45, shin_l override=0.4.
	wantLengths := []float32{0.35, 0.4, 0.25, 0.45, 0.4}
	for i, wl := range wantLengths {
		if !(math.Abs(float64(skel.Joints[i].Length-wl)) <= 1e-4) {
			t.Fatalf("joint[%d] (%s) length = %v, want %v", i, wantOrder[i], skel.Joints[i].Length, wl)
		}
	}
	// Check total mass sums to 60 and head has override 6.
	var totalMass float32
	for _, j := range skel.Joints {
		totalMass += j.Mass
	}
	if !(math.Abs(float64(totalMass-60)) <= 1e-3) {
		t.Fatalf("total mass = %v, want 60", totalMass)
	}
	if !(math.Abs(float64(skel.Joints[2].Mass-6)) <= 1e-4) {
		t.Fatalf("head mass = %v, want 6", skel.Joints[2].Mass)
	}
	// Check head explicit swingLimit=0 override vs spine inherited 0.8.
	if skel.Joints[1].SwingLimit != 0.8 || skel.Joints[2].SwingLimit != 0 {
		t.Fatalf("swingLimits: spine=%v head=%v, want 0.8, 0", skel.Joints[1].SwingLimit, skel.Joints[2].SwingLimit)
	}
	// Check head radius override 0.12 vs spine default 0.09.
	if skel.Joints[1].Radius != 0.09 || skel.Joints[2].Radius != 0.12 {
		t.Fatalf("radii: spine=%v head=%v, want 0.09, 0.12", skel.Joints[1].Radius, skel.Joints[2].Radius)
	}
	// Check shin_l hingeAxis [1, 0, 0].
	if skel.Joints[4].HingeAxis != (physics3d.Vec3{X: 1}) {
		t.Fatalf("shin_l hingeAxis = %v, want (1,0,0)", skel.Joints[4].HingeAxis)
	}
	// Check resolved collision layer and mask.
	wantLayer, _ := layers.Mask3D("player")
	wantMask, _ := layers.Mask3D("walls")
	if skel.Layer != wantLayer || skel.Mask != wantMask {
		t.Fatalf("layer/mask = %v/%v, want %v/%v", skel.Layer, skel.Mask, wantLayer, wantMask)
	}
}

func TestAddStaticColliders3DRespectsScaleAndSkipsDynamicAndTrigger(t *testing.T) {
	src := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        y: -0.1
        scaleX: 10
        scaleY: 0.2
        scaleZ: 10
        mesh: box
        components:
          body3d: { kind: static }
          collider3d: { shape: box }
      - id: pillar
        x: 2
        y: 1
        mesh: box
        components:
          collider3d: { shape: box }
      - id: dynamic_crate
        y: 3
        mesh: box
        components:
          body3d: { kind: dynamic, mass: 2 }
          collider3d: { shape: box }
      - id: zone
        y: 2
        components:
          collider3d: { shape: box, isTrigger: true }
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	w := physics3d.NewWorld()
	if err := sceneformat.AddStaticColliders3D(w, doc, sceneformat.StaticColliders3DOptions{}); err != nil {
		t.Fatalf("AddStaticColliders3D: %v", err)
	}
	bodies := w.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("static bodies = %d, want 2 (floor and pillar)", len(bodies))
	}
	var floor *physics3d.Body
	for _, b := range bodies {
		if b.Tag == "floor" {
			floor = b
		}
	}
	if floor == nil {
		t.Fatal("missing floor body")
	}
	if !floor.Static {
		t.Fatal("floor should be static")
	}
	// Box 1x1x1 scaled by (10, 0.2, 10) => HalfExtents (5, 0.1, 5).
	wantHalf := physics3d.Vec3{X: 5, Y: 0.1, Z: 5}
	if !(math.Abs(float64(floor.Shape.Box.HalfExtents.X-wantHalf.X)) <= 1e-4) ||
		!(math.Abs(float64(floor.Shape.Box.HalfExtents.Y-wantHalf.Y)) <= 1e-4) ||
		!(math.Abs(float64(floor.Shape.Box.HalfExtents.Z-wantHalf.Z)) <= 1e-4) {
		t.Fatalf("floor half extents = %v, want %v", floor.Shape.Box.HalfExtents, wantHalf)
	}
	_ = math3d.Vec3{}
}

func TestBuildRagdollSkeletonGuards(t *testing.T) {
	t.Run("duplicate bone ID", func(t *testing.T) {
		root := &sceneformat.ObjectDoc{
			ID:         "hips",
			Components: map[string]any{sceneformat.Ragdoll3DComponentName: map[string]any{}},
			Children: []sceneformat.ObjectDoc{
				{ID: "spine"},
				{ID: "spine"},
			},
		}
		_, err := sceneformat.BuildRagdollSkeleton(root, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "duplicate bone id") {
			t.Fatalf("BuildRagdollSkeleton duplicate ID err = %v, want duplicate bone id", err)
		}
	})

	t.Run("zero scale bone", func(t *testing.T) {
		zero := float32(0)
		root := &sceneformat.ObjectDoc{
			ID:         "hips",
			Components: map[string]any{sceneformat.Ragdoll3DComponentName: map[string]any{}},
			Children: []sceneformat.ObjectDoc{
				{ID: "spine", ScaleX: &zero, ScaleY: &zero, ScaleZ: &zero},
			},
		}
		_, err := sceneformat.BuildRagdollSkeleton(root, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "zero scale") {
			t.Fatalf("BuildRagdollSkeleton zero scale err = %v, want zero scale", err)
		}
	})

	t.Run("non-finite live transform", func(t *testing.T) {
		root := &sceneformat.ObjectDoc{
			ID:         "hips",
			Components: map[string]any{sceneformat.Ragdoll3DComponentName: map[string]any{}},
		}
		_, err := sceneformat.BuildRagdollSkeleton(root, func(id string) (math3d.Transform, bool) {
			return math3d.Transform{
				Pos:   math3d.Vec3{X: float32(math.NaN())},
				Rot:   math3d.QuatIdentity(),
				Scale: math3d.Vec3{X: 1, Y: 1, Z: 1},
			}, true
		}, nil)
		if err == nil || !strings.Contains(err.Error(), "non-finite transform") {
			t.Fatalf("BuildRagdollSkeleton NaN transform err = %v, want non-finite transform", err)
		}
	})

	t.Run("invalid group name", func(t *testing.T) {
		root := &sceneformat.ObjectDoc{
			ID:         "hips",
			Components: map[string]any{sceneformat.Ragdoll3DComponentName: map[string]any{}},
			Children: []sceneformat.ObjectDoc{
				{
					ID: "spine",
					Components: map[string]any{
						sceneformat.RagdollBone3DComponentName: map[string]any{"group": "1bad"},
					},
				},
			},
		}
		_, err := sceneformat.BuildRagdollSkeleton(root, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "invalid ragdoll group name") {
			t.Fatalf("BuildRagdollSkeleton invalid group err = %v, want invalid ragdoll group name", err)
		}
	})
}

func TestRagdollActiveDriveProfilePartialGroupsRoundTripAndSpawn(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	layers := testPhysicsLayers(t)
	src := `version: 4
layers:
  - name: world
    objects:
      - id: hips
        y: 1.2
        mesh: sphere
        components:
          ragdoll3d:
            driveDamping: 16
            driveMaxTorque: 120
            driveStiffness: 160
            layer: player
            mask: [walls]
            mass: 60
            mode: active
            radius: 0.09
            swingLimit: 0.8
            version: 1
          ragdollBone3d:
            group: root
            mode: kinematic
            version: 1
        children:
          - id: spine
            y: 0.35
            mesh: capsule
            components:
              ragdollBone3d:
                driveDamping: 22
                driveStiffness: 220
                group: upper_body
                version: 1
            children:
              - id: upper_arm_l
                x: -0.25
                y: 0.3
                mesh: capsule
                components:
                  ragdollBone3d:
                    driveMaxTorque: 55
                    driveStiffness: 90
                    group: left_arm
                    version: 1
                children:
                  - id: elbow_l
                    x: -0.3
                    mesh: capsule
                    components:
                      ragdollBone3d:
                        group: left_arm
                        hingeAxis: [0, 1, 0]
                        mode: dynamic
                        version: 1
`
	doc, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{
		Components:    reg,
		PhysicsLayers: layers,
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	// Verify lossless deterministic YAML round-trip.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{
		Components:    reg,
		PhysicsLayers: layers,
	})
	if err != nil {
		t.Fatalf("ParseWith round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}

	// Verify JSON schema accepts the authored active ragdoll YAML and rejects invalid mode.
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema(nil): %v", err)
	}
	if err := schema.ValidateYAML(enc1); err != nil {
		t.Fatalf("SceneSchema ValidateYAML(enc1): %v", err)
	}
	badModeYAML := strings.Replace(src, "mode: active", "mode: bogus", 1)
	if err := schema.ValidateYAML([]byte(badModeYAML)); err == nil {
		t.Fatal("SceneSchema should reject invalid ragdoll3d.mode")
	}

	hips := &doc.Layers[0].Objects[0]
	skel, err := sceneformat.BuildRagdollSkeleton(hips, nil, layers)
	if err != nil {
		t.Fatalf("BuildRagdollSkeleton: %v", err)
	}
	if skel.Mode != physics3d.RagdollActive || skel.DriveStiffness != 160 || skel.DriveDamping != 16 || skel.DriveMaxTorque != 120 {
		t.Fatalf("skeleton defaults = mode:%v drive:(%v,%v,%v), want active (160,16,120)",
			skel.Mode, skel.DriveStiffness, skel.DriveDamping, skel.DriveMaxTorque)
	}
	if len(skel.Bones) != 4 {
		t.Fatalf("bones = %d, want 4", len(skel.Bones))
	}
	// hips: kinematic override, group="root"
	if !skel.Bones[0].HasModeOverride || skel.Bones[0].Mode != physics3d.RagdollKinematic || skel.Bones[0].Group != "root" {
		t.Fatalf("hips bone info = %+v", skel.Bones[0])
	}
	// spine: inherits active, overrides stiffness=220 damping=22, leaves maxTorque=0 (inherits Ragdoll.DriveMaxTorque=120)
	if skel.Bones[1].HasModeOverride || skel.Bones[1].Mode != physics3d.RagdollActive ||
		skel.Joints[1].DriveStiffness != 220 || skel.Joints[1].DriveDamping != 22 || skel.Joints[1].DriveMaxTorque != 0 ||
		skel.Joints[1].Group != "upper_body" {
		t.Fatalf("spine joint = %+v", skel.Joints[1])
	}
	// upper_arm_l: inherits active, stiffness=90, damping=0 (inherits Ragdoll.DriveDamping=16), maxTorque=55, group="left_arm"
	if skel.Joints[2].DriveStiffness != 90 || skel.Joints[2].DriveDamping != 0 || skel.Joints[2].DriveMaxTorque != 55 ||
		skel.Joints[2].Group != "left_arm" {
		t.Fatalf("upper_arm_l joint = %+v", skel.Joints[2])
	}
	// elbow_l: dynamic override, group="left_arm"
	if !skel.Bones[3].HasModeOverride || skel.Bones[3].Mode != physics3d.RagdollDynamic || skel.Joints[3].Group != "left_arm" {
		t.Fatalf("elbow_l bone info = %+v", skel.Bones[3])
	}

	// Spawn live physics3d.Ragdoll alongside an unrelated sleeping body to verify
	// Spawn does not create and tear down a transient root drive joint.
	w := physics3d.NewWorld()
	sleeper := w.AddBody(physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{X: 10, Y: 0.5},
		1.0,
	))
	sleeper.Sleeping = true

	rd := skel.Spawn(w)
	if rd == nil {
		t.Fatal("Spawn returned nil")
	}
	if !sleeper.Sleeping {
		t.Fatal("Spawn woke an unrelated sleeping body (transient root joint add/remove)")
	}
	if rd.DriveStiffness != 160 || rd.DriveDamping != 16 || rd.DriveMaxTorque != 120 {
		t.Fatalf("spawned ragdoll default drives = (%v,%v,%v), want (160,16,120)", rd.DriveStiffness, rd.DriveDamping, rd.DriveMaxTorque)
	}
	if rd.BoneMode(0) != physics3d.RagdollKinematic || !rd.Bodies[0].Kinematic {
		t.Fatalf("spawned hips should be kinematic, mode=%v", rd.BoneMode(0))
	}
	if rd.BoneMode(1) != physics3d.RagdollActive || rd.BoneMode(2) != physics3d.RagdollActive {
		t.Fatalf("spawned spine/upper_arm_l modes = (%v,%v), want Active", rd.BoneMode(1), rd.BoneMode(2))
	}
	if rd.BoneMode(3) != physics3d.RagdollDynamic {
		t.Fatalf("spawned elbow_l mode = %v, want Dynamic", rd.BoneMode(3))
	}

	// Verify runtime changes to rd.DriveDamping propagate to upper_arm_l (non-overridden)
	// while spine keeps its explicit override (22).
	rd.DriveDamping = 30
	rd.SyncFromPose(
		[]physics3d.Vec3{{Y: 1.2}, {Y: 1.55}, {X: -0.25, Y: 1.85}, {X: -0.55, Y: 1.85}},
		[]physics3d.Quat{physics3d.QuatIdentity(), physics3d.QuatIdentity(), physics3d.QuatIdentity(), physics3d.QuatIdentity()},
	)
	for _, j := range rd.Joints {
		st, ok := j.(*physics3d.SwingTwistJoint)
		if !ok {
			continue
		}
		_, b := st.Bodies()
		if b == rd.BodyByName("spine") && st.DriveDamping != 22 {
			t.Fatalf("spine damping override lost: got %v, want 22", st.DriveDamping)
		}
		if b == rd.BodyByName("upper_arm_l") && st.DriveDamping != 30 {
			t.Fatalf("upper_arm_l did not inherit runtime DriveDamping=30: got %v", st.DriveDamping)
		}
	}

	if updated := rd.SetGroupMode("left_arm", physics3d.RagdollActive); updated != 2 {
		t.Fatalf("SetGroupMode(left_arm) = %d, want 2", updated)
	}
	if rd.BoneMode(3) != physics3d.RagdollActive {
		t.Fatalf("elbow_l mode after SetGroupMode = %v, want Active", rd.BoneMode(3))
	}
}

func TestRagdollExplicitInheritAndDynamicRootWithActiveBoneSpawn(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	src := `version: 4
layers:
  - name: world
    objects:
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d:
            driveStiffness: 140
            mode: dynamic
            version: 1
        children:
          - id: spine
            y: 0.35
            mesh: capsule
            components:
              ragdollBone3d:
                mode: inherit
                version: 1
            children:
              - id: head
                y: 0.35
                mesh: sphere
                components:
                  ragdollBone3d:
                    mode: active
                    version: 1
`
	doc, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("explicit inherit round-trip mismatch:\n%s\nvs\n%s", enc1, enc2)
	}

	skel, err := sceneformat.BuildRagdollSkeleton(&doc.Layers[0].Objects[0], nil, nil)
	if err != nil {
		t.Fatalf("BuildRagdollSkeleton: %v", err)
	}
	if skel.Mode != physics3d.RagdollDynamic {
		t.Fatalf("root mode = %v, want Dynamic", skel.Mode)
	}
	if skel.Bones[1].HasModeOverride || skel.Bones[1].Mode != physics3d.RagdollDynamic {
		t.Fatalf("spine explicit inherit = %+v, want HasModeOverride=false Dynamic", skel.Bones[1])
	}
	if !skel.Bones[2].HasModeOverride || skel.Bones[2].Mode != physics3d.RagdollActive {
		t.Fatalf("head override = %+v, want HasModeOverride=true Active", skel.Bones[2])
	}
	w := physics3d.NewWorld()
	rd := skel.Spawn(w)
	if rd.BoneMode(0) != physics3d.RagdollDynamic || rd.BoneMode(1) != physics3d.RagdollDynamic || rd.BoneMode(2) != physics3d.RagdollActive {
		t.Fatalf("spawned modes = (%v, %v, %v), want (Dynamic, Dynamic, Active)", rd.BoneMode(0), rd.BoneMode(1), rd.BoneMode(2))
	}
}
