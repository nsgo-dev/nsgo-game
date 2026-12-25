package scenemodel_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// TestExportGLBSkinWithoutMesh exports the skin of a three-joint armature no mesh uses through ExportOptions.Skins, with an animation on one joint (#5109).
func TestExportGLBSkinWithoutMesh(t *testing.T) {
	built := buildKeepScene(t, `version: 4
layers:
  - name: main
    objects:
      - id: hip
        "y": 1
        children:
          - id: knee
            "y": -0.4
            children:
              - id: ankle
                "y": -0.4
      - id: prop
        mesh: box
`)
	rig := &scenemodel.Skin{Name: "Rig"}
	for i, id := range []string{"hip", "knee", "ankle"} {
		rig.Joints = append(rig.Joints, built.Objects[id])
		rig.InverseBind = append(rig.InverseBind, math3d.Translate(math3d.Vec3{X: float32(i), Y: -1 + 0.4*float32(i)}))
	}

	plain, _ := exportAndLoad(t, built, scenemodel.ExportOptions{})
	if len(plain.Skins) != 0 || gltfNodeByName(plain, "hip") >= 0 {
		t.Fatalf("default export has %d skins and nodes %v, want only the prop", len(plain.Skins), gltfNodeNames(plain))
	}

	opts := scenemodel.ExportOptions{
		Skins: []*scenemodel.Skin{rig, rig},
		Animations: []scenemodel.GLBAnimation{{Name: "Bend", Times: []float32{0, 1}, Channels: []scenemodel.GLBChannel{{
			Node: built.Objects["knee"], Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{{Y: -0.4}, {Y: -0.4, Z: 0.5}},
		}}}},
	}
	doc, _ := exportAndLoad(t, built, opts)
	if len(doc.Skins) != 1 {
		t.Fatalf("len(Skins) = %d, want 1", len(doc.Skins))
	}
	skin := doc.Skins[0]
	var joints []string
	for _, j := range skin.Joints {
		joints = append(joints, doc.Nodes[j].Name)
	}
	if skin.Name != "Rig" || !slices.Equal(joints, []string{"hip", "knee", "ankle"}) {
		t.Fatalf("skin %q has joints %v, want Rig with hip, knee and ankle", skin.Name, joints)
	}
	if skin.Skeleton != gltfNodeByName(doc, "hip") {
		t.Fatalf("skeleton = %d, want hip", skin.Skeleton)
	}
	if !slices.Equal(skin.InverseBindMatrices, rig.InverseBind) {
		t.Fatalf("inverse bind matrices = %v, want %v", skin.InverseBindMatrices, rig.InverseBind)
	}
	assertKeptNode(t, "Skins", doc, "ankle", "knee", math3d.Vec3{Y: -0.4})
	knee := gltfNodeByName(doc, "knee")
	if len(doc.Animations) != 1 || !slices.ContainsFunc(doc.Animations[0].Channels, func(c gltf.AnimationChannel) bool { return c.TargetNode == knee }) {
		t.Fatalf("animations = %+v, want a channel on knee", doc.Animations)
	}
	for i, n := range doc.Nodes {
		if n.Skin >= 0 {
			t.Fatalf("node %d (%q) uses skin %d, want no skinned mesh", i, n.Name, n.Skin)
		}
	}
}

// TestExportGLBSkinsSharedWithDrawable checks that listing a skin an exported drawable uses changes nothing.
func TestExportGLBSkinsSharedWithDrawable(t *testing.T) {
	built := buildKeepScene(t, keepSkeletonSceneYAML)
	i := slices.IndexFunc(built.Drawables, func(d *scenemodel.Drawable) bool { return d.Skin != nil })
	if i < 0 {
		t.Fatal("scene has no skinned drawable")
	}
	plain := exportBytes(t, built, scenemodel.ExportOptions{})
	listed := exportBytes(t, built, scenemodel.ExportOptions{Skins: []*scenemodel.Skin{built.Drawables[i].Skin}})
	if !bytes.Equal(plain, listed) {
		t.Fatal("listing a drawable's skin changed the output")
	}
}

func TestExportGLBSkinsErrors(t *testing.T) {
	built := buildKeepScene(t, keepSkeletonSceneYAML)
	for _, tc := range []struct {
		name, want string
		skin       *scenemodel.Skin
	}{
		{"nil skin", "ExportOptions.Skins[0] is nil", nil},
		{"no joints", "has no joints", &scenemodel.Skin{Name: "Rig"}},
		{"nil joint", "joint 0 has no node", &scenemodel.Skin{Name: "Rig", Joints: []*scene3d.Node{nil}}},
	} {
		err := scenemodel.ExportGLB(built, &bytes.Buffer{}, scenemodel.ExportOptions{Skins: []*scenemodel.Skin{tc.skin}})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want %q", tc.name, err, tc.want)
		}
	}
}
