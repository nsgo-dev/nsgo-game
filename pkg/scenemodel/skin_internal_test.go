package scenemodel

import (
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// skinPrimitive is four vertices, each bound to a joint of its own with a weight that sums past 1, drawn as two triangles by mode and indices.
func skinPrimitive(mode gltf.PrimitiveMode, indices []uint32) *gltf.Primitive {
	return &gltf.Primitive{
		Mode:      mode,
		Positions: []math3d.Vec3{{X: 0}, {X: 1}, {Y: 1}, {X: 1, Y: 1}},
		Joints0:   [][4]uint16{{0}, {1}, {2}, {3}},
		Weights0:  []math3d.Vec4{{X: 2}, {X: 3}, {X: 4}, {X: 5}},
		Indices:   indices,
	}
}

// TestPrimitiveSkinPerCorner checks the influences primitiveSkin gives a flat-shaded mesh, which has one vertex per triangle corner: each corner takes its source vertex's joints and normalized weights, for indexed lists and strips and for unindexed lists.
func TestPrimitiveSkinPerCorner(t *testing.T) {
	skin := &gltf.Skin{Name: "s", Joints: []int{0, 1, 2, 3}}
	for _, tc := range []struct {
		name    string
		prim    *gltf.Primitive
		count   int
		corners []int
	}{
		{"indexed list", skinPrimitive(gltf.ModeTriangles, []uint32{0, 1, 2, 2, 1, 3}), 6, []int{0, 1, 2, 2, 1, 3}},
		{"indexed strip", skinPrimitive(gltf.ModeTriangleStrip, []uint32{3, 2, 1, 0}), 6, nil},
		{"unindexed list", skinPrimitive(gltf.ModeTriangles, nil), 3, []int{0, 1, 2}},
		{"one per vertex", skinPrimitive(gltf.ModeTriangles, []uint32{0, 1, 2, 2, 1, 3}), 4, []int{0, 1, 2, 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			corners := tc.corners
			if corners == nil {
				idx, err := triangleList(tc.prim.Mode, tc.prim.Indices, len(tc.prim.Positions))
				if err != nil {
					t.Fatal(err)
				}
				for _, i := range idx {
					corners = append(corners, int(i))
				}
			}
			ps, err := primitiveSkin(tc.prim, skin, tc.count)
			if err != nil {
				t.Fatalf("primitiveSkin: %v", err)
			}
			if len(ps.Joints) != tc.count || len(ps.Weights) != tc.count {
				t.Fatalf("%d joints and %d weights, want %d", len(ps.Joints), len(ps.Weights), tc.count)
			}
			for v, src := range corners {
				if ps.Joints[v] != tc.prim.Joints0[src] || ps.Weights[v] != render3d.NormalizeSkinWeights(tc.prim.Weights0[src]) {
					t.Fatalf("corner %d has joints %v weights %v, want vertex %d's", v, ps.Joints[v], ps.Weights[v], src)
				}
			}
		})
	}
}

// TestPrimitiveSkinErrors checks primitiveSkin refuses a joint index past the skin's joints and a mesh whose vertex count matches neither the vertices nor the corners.
func TestPrimitiveSkinErrors(t *testing.T) {
	prim := skinPrimitive(gltf.ModeTriangles, []uint32{0, 1, 2, 2, 1, 3})
	if _, err := primitiveSkin(prim, &gltf.Skin{Name: "s", Joints: []int{0, 1, 2}}, 4); err == nil || !strings.Contains(err.Error(), "past skin") {
		t.Fatalf("joint 3 of a three-joint skin: err = %v", err)
	}
	if _, err := primitiveSkin(prim, &gltf.Skin{Name: "s", Joints: []int{0, 1, 2, 3}}, 5); err == nil {
		t.Fatal("5 mesh vertices for 4 vertices and 6 corners: no error")
	}
}

// TestRendererRejectsMismatchedPartSkin registers a Built whose hand-filled skin data does not fit its mesh: the renderer refuses it instead of panicking while it prepares a frame.
func TestRendererRejectsMismatchedPartSkin(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Drawable)
		want string
	}{
		{"short weights", func(d *Drawable) { d.Parts[0].Skin.Weights = d.Parts[0].Skin.Weights[:1] }, "weight entries"},
		{"nil joint", func(d *Drawable) { d.Skin.Joints[0] = nil }, "has no node"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built, err := Build(&sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Name:    "skin",
				Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
					{ID: "man", Model: "RiggedSimple.gltf"},
				}}},
			}, scene3d.NewScene().Root(), NewAssets(os.DirFS("../gltf/testdata/khronos/RiggedSimple/glTF")))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			var d *Drawable
			for _, c := range built.Drawables {
				if c.Skin != nil {
					d = c
				}
			}
			if d == nil {
				t.Fatal("no skinned drawable")
			}
			tc.edit(d)
			sr := gpu.NewSoftwareRendererWithConfig(16, 16, gpu.FormatUndefined, gpu.FormatDepth24Plus, 1)
			t.Cleanup(sr.Close)
			r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
			if err == nil {
				_ = r.Close()
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("NewRenderer: err = %v, want one naming %q", err, tc.want)
			}
		})
	}
}

// TestSkinnedPoseReachesTheShadowFit moves RiggedSimple's root joint 50 m away: the bounds the directional shadow map is fit to follow the pose after PrepareScene instead of keeping the bind pose's box.
func TestSkinnedPoseReachesTheShadowFit(t *testing.T) {
	built, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "skin",
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "cam", PosZ: 5, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, Current: true}},
			{ID: "man", Model: "RiggedSimple.gltf"},
		}}},
	}, scene3d.NewScene().Root(), NewAssets(os.DirFS("../gltf/testdata/khronos/RiggedSimple/glTF")))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(1)
	if !ok {
		t.Fatal("no camera")
	}
	sr := gpu.NewSoftwareRendererWithConfig(16, 16, gpu.FormatUndefined, gpu.FormatDepth24Plus, 1)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	bone := built.Objects["man"].FindByName("Bone")
	local := bone.Local
	local.Pos = local.Pos.Add(math3d.Vec3{Y: 50})
	bone.SetLocal(local)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	bounds, ok := r.worldBounds()
	if !ok || bounds.Center().Len() < 40 {
		t.Fatalf("shadow-fit bounds %+v do not reach the posed cylinder 50 m away", bounds)
	}
}
