package sceneformat_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/sceneformat"
)

const canonicalJoint3DSceneYAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v2.json
version: 2
name: Hinged door
layers:
  - name: world
    space: world
    objects:
      - id: frame
        "y": 1
        components:
          body3d:
            kind: static
            version: 1
      - id: door
        x: 0.5
        "y": 1
        components:
          body3d:
            kind: dynamic
            mass: 10
            version: 1
      - id: door_hinge
        "y": 1
        components:
          joint3d:
            axisY: 1
            bodyA: frame
            bodyB: door
            kind: hinge
            limits: true
            max: 1.57
            min: 0
            version: 1
`

func TestJoint3DIsABuiltInPhysicsComponent(t *testing.T) {
	if !sceneformat.IsPhysicsComponent(sceneformat.Joint3DComponentName) {
		t.Fatal("IsPhysicsComponent(joint3d) = false")
	}
	if !slices.Contains(sceneformat.PhysicsComponentNames(), sceneformat.Joint3DComponentName) {
		t.Fatalf("PhysicsComponentNames() = %v, want joint3d", sceneformat.PhysicsComponentNames())
	}
}

func TestJoint3DResolvesWithDefaults(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	got, err := reg.Resolve(sceneformat.Joint3DComponentName, map[string]any{"version": 1, "kind": "slider", "bodyB": "door"})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if got["kind"] != "slider" {
		t.Fatalf("kind = %v, want slider", got["kind"])
	}
	if ref, ok := got["bodyB"].(sceneformat.ObjectRef); !ok || ref.ID != "door" {
		t.Fatalf("bodyB = %#v, want ObjectRef door", got["bodyB"])
	}
	// An unset axis stays all zero so the build step can pick the kind's own default (+X for a slider).
	for _, k := range []string{"axisX", "axisY", "axisZ", "min", "max", "breakForce", "swingMin1", "maxTwist"} {
		if got[k] != 0.0 {
			t.Fatalf("%s = %v, want 0", k, got[k])
		}
	}
	if got["limits"] != false || got["collideConnected"] != false {
		t.Fatalf("limits = %v, collideConnected = %v, want false", got["limits"], got["collideConnected"])
	}
	def, err := reg.Resolve(sceneformat.Joint3DComponentName, map[string]any{})
	if err != nil {
		t.Fatalf("Resolve empty: %v", err)
	}
	if def["kind"] != "fixed" {
		t.Fatalf("default kind = %v, want fixed", def["kind"])
	}
}

func TestJoint3DValidationRefusesBadInput(t *testing.T) {
	reg := sceneformat.PhysicsComponentRegistry()
	scene := func(joint string) string {
		return "version: 2\nlayers:\n  - name: a\n    objects:\n      - id: door\n      - id: j\n        components:\n          joint3d:\n" + joint
	}
	cases := []struct {
		name, yaml, want string
	}{
		{"unknown field", scene("            bogus: 1\n"), `field "bogus": unknown field`},
		{"unsupported version", scene("            version: 2\n"), "above the maximum 1"},
		{"unknown kind", scene("            kind: sixDof\n"), "must be one of hinge, ball, slider, fixed, distance, swingTwist"},
		{"unknown body", scene("            bodyB: missing\n"), `unknown object "missing"`},
		{"negative break force", scene("            breakForce: -1\n"), "below the minimum 0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: reg})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseWith = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestJoint3DSceneRoundTripByteForByte(t *testing.T) {
	doc, err := sceneformat.ParseWith([]byte(canonicalJoint3DSceneYAML), sceneformat.ParseOptions{Components: sceneformat.PhysicsComponentRegistry()})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(out, []byte(canonicalJoint3DSceneYAML)) {
		t.Fatalf("round trip mismatch:\ngot:\n%s\nwant:\n%s", out, canonicalJoint3DSceneYAML)
	}
}

func TestBuildPhysicsRefusesJoint3DUntilJointsAreBuilt(t *testing.T) {
	doc, err := sceneformat.ParseWith([]byte(canonicalJoint3DSceneYAML), sceneformat.ParseOptions{Components: sceneformat.PhysicsComponentRegistry()})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	_, err = sceneformat.BuildPhysics(built, nil, nil)
	var ce *sceneformat.ComponentError
	if !errors.As(err, &ce) || ce.Object != "door_hinge" || ce.Component != sceneformat.Joint3DComponentName {
		t.Fatalf("BuildPhysics = %v, want a joint3d ComponentError on door_hinge", err)
	}
}
