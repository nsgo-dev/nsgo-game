package scenemodel_test

import (
	"testing"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

type nodePathModelResolver map[string]*gltf.Document

func (r nodePathModelResolver) Model(p string) (*gltf.Document, error) {
	return r[p], nil
}

func TestBuiltNodePathLookup(t *testing.T) {
	rig := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 3, 4, 5}}, {Roots: []int{6}}},
		Nodes: []gltf.Node{
			{Name: "Thigh", Parent: -1, Children: []int{1}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "Shin", Parent: 0, Children: []int{2}, Translation: math3d.Vec3{Y: -0.5}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "Foot", Parent: 1, Translation: math3d.Vec3{Y: -0.5}, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "Dup", Parent: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "Dup", Parent: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "Arm/Upper", Parent: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
			{Name: "OtherSceneNode", Parent: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()},
		},
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero", Model: "rig.glb"},
				{ID: "squad_1/hero", Model: "rig.glb"},
				{ID: "sub", Model: "rig.glb", ModelNode: "Thigh"},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nodePathModelResolver{"rig.glb": rig})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Direct object lookup still works.
	if got := built.Node("hero"); got != built.Objects["hero"] {
		t.Fatalf("Node(hero) = %v, want Objects[hero]", got)
	}
	if got := built.Node("squad_1/hero"); got != built.Objects["squad_1/hero"] {
		t.Fatalf("Node(squad_1/hero) = %v, want Objects[squad_1/hero]", got)
	}

	// Named and indexed model nodes.
	heroModel := built.Models["hero"]
	if got := built.Node("hero/Thigh"); got != heroModel.Nodes[0] {
		t.Fatalf("Node(hero/Thigh) = %v, want Nodes[0]", got)
	}
	if got := built.Node("hero/Shin"); got != heroModel.Nodes[1] {
		t.Fatalf("Node(hero/Shin) = %v, want Nodes[1]", got)
	}
	if got := built.Node("hero/Foot"); got != heroModel.Nodes[2] {
		t.Fatalf("Node(hero/Foot) = %v, want Nodes[2]", got)
	}
	if got := built.Node("hero/#0"); got != heroModel.Nodes[0] {
		t.Fatalf("Node(hero/#0) = %v, want Nodes[0]", got)
	}
	if got := built.Node("hero/#2"); got != heroModel.Nodes[2] {
		t.Fatalf("Node(hero/#2) = %v, want Nodes[2]", got)
	}

	// Duplicate names must be addressed by index, never guessed by name.
	if got := built.Node("hero/Dup"); got != nil {
		t.Fatalf("Node(hero/Dup) = %v, want nil (ambiguous)", got)
	}
	if got := built.Node("hero/#3"); got != heroModel.Nodes[3] {
		t.Fatalf("Node(hero/#3) = %v, want Nodes[3]", got)
	}
	if got := built.Node("hero/#4"); got != heroModel.Nodes[4] {
		t.Fatalf("Node(hero/#4) = %v, want Nodes[4]", got)
	}

	// Node names containing '/' and instanced scene object IDs containing '/'.
	if got := built.Node("hero/Arm/Upper"); got != heroModel.Nodes[5] {
		t.Fatalf("Node(hero/Arm/Upper) = %v, want Nodes[5]", got)
	}
	squadModel := built.Models["squad_1/hero"]
	if got := built.Node("squad_1/hero/Foot"); got != squadModel.Nodes[2] {
		t.Fatalf("Node(squad_1/hero/Foot) = %v, want squad Nodes[2]", got)
	}
	if got := built.Node("squad_1/hero/#1"); got != squadModel.Nodes[1] {
		t.Fatalf("Node(squad_1/hero/#1) = %v, want squad Nodes[1]", got)
	}

	// ModelNode selection: Thigh is not a joint so it sits on sub's object node; its descendants Shin/Foot are child nodes.
	subModel := built.Models["sub"]
	if got := built.Node("sub/Thigh"); got != nil {
		t.Fatalf("Node(sub/Thigh) = %v, want nil (non-joint ModelNode sits on object node)", got)
	}
	if got := built.Node("sub/Shin"); got != subModel.Nodes[1] {
		t.Fatalf("Node(sub/Shin) = %v, want sub Nodes[1]", got)
	}
	if got := built.Node("sub/Dup"); got != nil {
		t.Fatalf("Node(sub/Dup) = %v, want nil (outside ModelNode subtree)", got)
	}

	// Unbuilt scene node, missing name, invalid indices.
	for _, bad := range []string{
		"", "missing", "hero/", "/Thigh", "hero/Missing", "hero/OtherSceneNode",
		"hero/#6", "hero/#99", "hero/#-1", "hero/#01", "hero/#",
	} {
		if got := built.Node(bad); got != nil {
			t.Fatalf("Node(%q) = %v, want nil", bad, got)
		}
	}

	// Reverse lookup NodePath.
	if got := built.NodePath(built.Objects["hero"]); got != "hero" {
		t.Fatalf("NodePath(hero) = %q, want hero", got)
	}
	if got := built.NodePath(heroModel.Nodes[1]); got != "hero/Shin" {
		t.Fatalf("NodePath(Shin) = %q, want hero/Shin", got)
	}
	if got := built.NodePath(heroModel.Nodes[3]); got != "hero/#3" {
		t.Fatalf("NodePath(Dup #3) = %q, want hero/#3", got)
	}
}
