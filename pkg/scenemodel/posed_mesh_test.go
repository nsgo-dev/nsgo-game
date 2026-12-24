package scenemodel_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func meshBounds(m render3d.Mesh) math3d.AABB {
	b := math3d.AABBEmpty()
	for _, p := range m.Positions {
		b = b.ExpandPoint(p)
	}
	return b
}

// TestDrawablePosedMeshFollowsSkin checks that PosedMesh returns, in the node's space, the vertices UpdateSkinBounds poses the node's bounds from, at the bind pose and after a joint turns.
func TestDrawablePosedMeshFollowsSkin(t *testing.T) {
	built := buildSkinned(t)
	d := skinnedDrawable(t, built, "man", "Cylinder")
	bind, world := d.PosedMesh(0)
	if world != d.Node.WorldMatrix() {
		t.Fatalf("PosedMesh world %v, want the node's world matrix %v", world, d.Node.WorldMatrix())
	}
	built.UpdateSkinBounds()
	if got, want := meshBounds(bind), d.Node.LocalBounds; got != want {
		t.Fatalf("bind pose mesh bounds %v, want the node bounds UpdateSkinBounds poses %v", got, want)
	}
	bendElbow(t, built)
	posed, _ := d.PosedMesh(0)
	if slices.Equal(posed.Positions, bind.Positions) {
		t.Fatal("PosedMesh did not follow the bent joint")
	}
	if len(posed.Normals) != len(posed.Positions) || len(posed.Indices) != len(bind.Indices) {
		t.Fatalf("posed mesh has %d normals for %d positions and %d indices for %d", len(posed.Normals), len(posed.Positions), len(posed.Indices), len(bind.Indices))
	}
	built.UpdateSkinBounds()
	if got, want := meshBounds(posed), d.Node.LocalBounds; got != want {
		t.Fatalf("posed mesh bounds %v, want the node bounds UpdateSkinBounds poses %v", got, want)
	}
	if out, _ := d.PosedMesh(len(d.Parts)); len(out.Positions) != 0 {
		t.Fatal("PosedMesh of an out-of-range part returned geometry")
	}
}

// TestDrawablePosedMeshAppliesMorphWeights checks that PosedMesh blends AnimatedMorphCube's targets by the drawable's weights.
func TestDrawablePosedMeshAppliesMorphWeights(t *testing.T) {
	dir := filepath.Join("..", "gltf", "testdata", "khronos", "AnimatedMorphCube", "glTF")
	doc := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "cube", Model: "AnimatedMorphCube.gltf"}}}}}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(os.DirFS(dir)))
	if err != nil {
		t.Fatal(err)
	}
	var d *scenemodel.Drawable
	for _, c := range built.Drawables {
		if len(c.MorphTargetNames()) > 0 {
			d = c
		}
	}
	if d == nil {
		t.Fatal("no morphed drawable")
	}
	rest, _ := d.PosedMesh(0)
	if err := d.SetMorphWeights([]float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	one, _ := d.PosedMesh(0)
	if err := d.SetMorphWeights([]float32{0.5, 0}); err != nil {
		t.Fatal(err)
	}
	half, _ := d.PosedMesh(0)
	moved := 0
	for i := range rest.Positions {
		delta := one.Positions[i].Sub(rest.Positions[i])
		if delta.LenSq() > 1e-8 {
			moved++
		}
		if want := rest.Positions[i].Add(delta.Scale(0.5)); !(half.Positions[i].Sub(want).Len() <= 1e-5) {
			t.Fatalf("vertex %d at weight 0.5 = %v, want halfway %v", i, half.Positions[i], want)
		}
	}
	if moved == 0 {
		t.Fatal("weight 1 on the first target moved no vertex")
	}
}

// TestDrawablePosedMeshZeroWeightsAfterInitialWeights checks that a part built at non-zero initial weights, whose Mesh holds that morphed shape, poses its base shape once the weights are set back to zero, as Renderer draws it.
func TestDrawablePosedMeshZeroWeightsAfterInitialWeights(t *testing.T) {
	for _, skinned := range []bool{false, true} {
		name := "rigid"
		if skinned {
			name = "skinned"
		}
		t.Run(name, func(t *testing.T) {
			doc := tangentMorphDoc(t, nil, nil, true, skinned)
			lift := math3d.Vec3{Z: 0.25}
			doc.Meshes[0].Primitives[0].Targets[0].Positions = []math3d.Vec3{lift, lift, lift, lift}
			d := faceDrawable(t, buildTangentMorph(t, doc, 1))
			if got := d.Parts[0].Mesh.Positions[0].Z; got != lift.Z {
				t.Fatalf("Mesh built at weight 1 has z %v, want %v", got, lift.Z)
			}
			if err := d.SetMorphWeights([]float32{0}); err != nil {
				t.Fatal(err)
			}
			posed, _ := d.PosedMesh(0)
			for i, p := range posed.Positions {
				if p.Z != 0 {
					t.Fatalf("PosedMesh at weight 0: vertex %d = %v, want the base shape at z 0", i, p)
				}
			}
			wantTangents(t, "PosedMesh at weight 0", posed.Tangents, math3d.Vec4{X: 1, W: 1})
		})
	}
}

// TestDrawablePartMirrored checks that PartMirrored answers for the node's scale and the skin's joints together: a mirrored node or a mirrored root joint reverses the winding, both together restore it.
func TestDrawablePartMirrored(t *testing.T) {
	built := buildSkinned(t)
	d := skinnedDrawable(t, built, "man", "Cylinder")
	mirror := func(n *scene3d.Node) {
		local := n.Local
		local.Scale.X = -local.Scale.X
		n.SetLocal(local)
	}
	if d.PartMirrored(0) {
		t.Fatal("the unmirrored skinned part reports mirrored")
	}
	mirror(joint(t, built, "man", "Bone"))
	if !d.PartMirrored(0) {
		t.Fatal("a mirrored root joint does not mirror the skinned part")
	}
	mirror(built.Objects["man"])
	if d.PartMirrored(0) {
		t.Fatal("a mirrored node and root joint together still report mirrored")
	}
	mirror(joint(t, built, "man", "Bone"))
	if !d.PartMirrored(0) {
		t.Fatal("a mirrored node does not mirror the skinned part")
	}
	if d.PartMirrored(len(d.Parts)) {
		t.Fatal("an out-of-range part reports mirrored")
	}
}
