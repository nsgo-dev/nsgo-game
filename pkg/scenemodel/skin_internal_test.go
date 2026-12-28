package scenemodel

import (
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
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

// sixVertexPrimitive is six vertices, each bound to a joint of its own, drawn as two triangles by indices.
func sixVertexPrimitive(indices []uint32) *gltf.Primitive {
	return &gltf.Primitive{
		Mode:      gltf.ModeTriangles,
		Positions: []math3d.Vec3{{X: 0}, {X: 1}, {Y: 1}, {X: 2}, {X: 3}, {X: 2, Y: 1}},
		Joints0:   [][4]uint16{{0}, {1}, {2}, {3}, {4}, {5}},
		Weights0:  []math3d.Vec4{{X: 1}, {X: 2}, {X: 3}, {X: 4}, {X: 5}, {X: 6}},
		Indices:   indices,
	}
}

// withNormals gives prim a normal per vertex, so primitiveMesh keeps its vertices instead of flat-shading it.
func withNormals(prim *gltf.Primitive) *gltf.Primitive {
	prim.Normals = make([]math3d.Vec3, len(prim.Positions))
	for i := range prim.Normals {
		prim.Normals[i] = math3d.Vec3{Z: 1}
	}
	return prim
}

// TestPrimitiveSkinPerCorner checks the influences primitiveSkin gives a flat-shaded mesh, which has one vertex per triangle corner: each corner takes its source vertex's joints and normalized weights, for indexed lists and strips and for unindexed lists.
func TestPrimitiveSkinPerCorner(t *testing.T) {
	skin := &gltf.Skin{Name: "s", Joints: []int{0, 1, 2, 3, 4, 5}}
	for _, tc := range []struct {
		name    string
		prim    *gltf.Primitive
		count   int
		corners []int
	}{
		{"indexed list", skinPrimitive(gltf.ModeTriangles, []uint32{0, 1, 2, 2, 1, 3}), 6, []int{0, 1, 2, 2, 1, 3}},
		{"indexed strip", skinPrimitive(gltf.ModeTriangleStrip, []uint32{3, 2, 1, 0}), 6, nil},
		{"unindexed list", skinPrimitive(gltf.ModeTriangles, nil), 3, []int{0, 1, 2}},
		{"one per vertex", withNormals(skinPrimitive(gltf.ModeTriangles, []uint32{0, 1, 2, 2, 1, 3})), 4, []int{0, 1, 2, 3}},
		// As many indices as vertices: the counts match, but the flat-shaded corners still follow the indices.
		{"indexed list as long as its vertices", sixVertexPrimitive([]uint32{0, 2, 1, 3, 5, 4}), 6, []int{0, 2, 1, 3, 5, 4}},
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

// TestCornerSkin checks a lightmap sidecar's per-corner expansion gives each corner its source vertex's influences, so a skinned part still has one influence per vertex of its expanded mesh.
func TestCornerSkin(t *testing.T) {
	ps := &PartSkin{Joints: [][4]uint16{{0}, {1}, {2}}, Weights: []math3d.Vec4{{X: 1}, {Y: 1}, {Z: 1}}}
	got := cornerSkin(ps, []uint32{2, 0, 1, 1})
	want := []int{2, 0, 1, 1}
	if len(got.Joints) != len(want) || len(got.Weights) != len(want) {
		t.Fatalf("%d joints and %d weights, want %d", len(got.Joints), len(got.Weights), len(want))
	}
	for c, v := range want {
		if got.Joints[c] != ps.Joints[v] || got.Weights[c] != ps.Weights[v] {
			t.Fatalf("corner %d has joints %v weights %v, want vertex %d's", c, got.Joints[c], got.Weights[c], v)
		}
	}
	if cornerSkin(ps, []uint32{0, 3}) != ps {
		t.Fatal("index past the vertices: want the skin unchanged")
	}
	if cornerSkin(nil, []uint32{0}) != nil {
		t.Fatal("nil skin: want nil")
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
	if _, err := primitiveSkin(withNormals(skinPrimitive(gltf.ModeTriangles, []uint32{0, 1, 2, 2, 1, 3})), &gltf.Skin{Name: "s", Joints: []int{0, 1, 2, 3}}, 6); err == nil {
		t.Fatal("6 mesh vertices for 4 vertices with normals: no error")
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
			sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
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
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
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
	if !ok || !(bounds.Center().Len() >= 40) {
		t.Fatalf("shadow-fit bounds %+v do not reach the posed cylinder 50 m away", bounds)
	}
}

// TestSkinnedVertexColorPipelineAndBufferBookkeeping verifies zero colored overhead for uncolored skinned meshes, colored-only buffer upload when neither shadows nor SSR are active, and synchronized sm.gpu + sm.colored updates when shadows are active (#3600).
func TestSkinnedVertexColorPipelineAndBufferBookkeeping(t *testing.T) {
	// 1. Uncolored skinned model keeps sm.colored == nil and coloredPipeGroups == 0.
	t.Run("uncolored_zero_overhead", func(t *testing.T) {
		built, err := Build(&sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Name:    "uncolored-skin",
			Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 5, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, Current: true}},
				{ID: "man", Model: "RiggedSimple.gltf"},
			}}},
		}, scene3d.NewScene().Root(), NewAssets(os.DirFS("../gltf/testdata/khronos/RiggedSimple/glTF")))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cam, _ := built.ActiveCamera(1)
		sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
		t.Cleanup(sr.Close)
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{DisableGPUSkinning: true})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		if r.coloredPipeGroups != 0 {
			t.Fatalf("coloredPipeGroups = %#x, want 0 for uncolored skinned scene", r.coloredPipeGroups)
		}
		var checked int
		for _, hSlot := range r.activeHandles {
			for pi := range r.handles[hSlot].parts {
				pr := &r.handles[hSlot].parts[pi]
				if pr.skin == nil {
					continue
				}
				checked++
				sm := r.meshes[pr.meshSlot]
				if sm.colored != nil || sm.gpu == nil {
					t.Fatalf("uncolored skinned mesh: colored=%v gpu=%v, want nil and non-nil", sm.colored != nil, sm.gpu != nil)
				}
				if pr.skin.written != sm.gpu || pr.skin.dirty || pr.skin.coloredWritten != nil {
					t.Fatalf("unexpected skin state: written=%v dirty=%v coloredWritten=%v", pr.skin.written != nil, pr.skin.dirty, pr.skin.coloredWritten != nil)
				}
			}
		}
		if checked == 0 {
			t.Fatal("expected at least one skinned part")
		}
	})

	// 2. Colored skinned model without shadows/SSR uploads only sm.colored (sm.gpu == nil); with shadows uploads both and keeps both synced across poses.
	for _, withShadow := range []bool{false, true} {
		name := "colored_no_shadows"
		if withShadow {
			name = "colored_with_shadows"
		}
		t.Run(name, func(t *testing.T) {
			objects := []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 5, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, Current: true}},
				{ID: "man", Model: "RiggedSimple.gltf"},
			}
			if withShadow {
				objects = append(objects, sceneformat.ObjectDoc{
					ID:    "sun",
					RotX:  -0.8,
					Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(2), Shadows: true},
				})
			}
			built, err := Build(&sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Name:    name,
				Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: objects}},
			}, scene3d.NewScene().Root(), NewAssets(os.DirFS("../gltf/testdata/khronos/RiggedSimple/glTF")))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			for _, d := range built.Drawables {
				for pi := range d.Parts {
					if d.Parts[pi].Skin != nil {
						cols := make([]math3d.Vec4, len(d.Parts[pi].Mesh.Positions))
						for i := range cols {
							cols[i] = math3d.Vec4{X: 1, Y: 0.2, Z: 0.2, W: 1}
						}
						d.Parts[pi].VertexColors = cols
					}
				}
			}
			cam, _ := built.ActiveCamera(1)
			sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
			t.Cleanup(sr.Close)
			r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{DisableGPUSkinning: true})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene(bind): %v", err)
			}
			if r.coloredPipeGroups == 0 {
				t.Fatal("coloredPipeGroups = 0, want non-zero for colored skinned part")
			}
			var skinPR *partRecord
			for _, hSlot := range r.activeHandles {
				for pi := range r.handles[hSlot].parts {
					pr := &r.handles[hSlot].parts[pi]
					if pr.skin != nil {
						skinPR = pr
					}
				}
			}
			if skinPR == nil {
				t.Fatal("missing skinned partRecord")
			}
			sm := r.meshes[skinPR.meshSlot]
			if sm.colored == nil {
				t.Fatal("sm.colored = nil, want uploaded GPUColoredMesh")
			}
			if (sm.gpu != nil) != withShadow {
				t.Fatalf("sm.gpu != nil is %v, want %v", sm.gpu != nil, withShadow)
			}
			if skinPR.skin.coloredWritten != sm.colored || skinPR.skin.coloredDirty {
				t.Fatalf("after bind PrepareScene: coloredWritten=%v coloredDirty=%v", skinPR.skin.coloredWritten == sm.colored, skinPR.skin.coloredDirty)
			}
			if withShadow && (skinPR.skin.written != sm.gpu || skinPR.skin.dirty) {
				t.Fatalf("after bind PrepareScene: written=%v dirty=%v", skinPR.skin.written == sm.gpu, skinPR.skin.dirty)
			}
			// Move a joint and confirm both active buffers are rewritten cleanly.
			bone := built.Objects["man"].FindByName("Bone.001")
			loc := bone.Local
			loc.Rot = loc.Rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.7))
			bone.SetLocal(loc)
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene(posed): %v", err)
			}
			if skinPR.skin.coloredWritten != sm.colored || skinPR.skin.coloredDirty {
				t.Fatalf("after posed PrepareScene: coloredWritten=%v coloredDirty=%v", skinPR.skin.coloredWritten == sm.colored, skinPR.skin.coloredDirty)
			}
			if withShadow && (skinPR.skin.written != sm.gpu || skinPR.skin.dirty) {
				t.Fatalf("after posed PrepareScene: written=%v dirty=%v", skinPR.skin.written == sm.gpu, skinPR.skin.dirty)
			}
		})
	}
}

// TestJointsMirrorFollowsTheSkinWeight checks the winding rule for a part skinned to several joints: the part is mirrored when the joints carrying more than half of its skin weight mirror, whichever joint comes first, and a joint index past the joint matrices counts as unmirrored.
func TestJointsMirrorFollowsTheSkinWeight(t *testing.T) {
	ps := &PartSkin{
		Joints:  [][4]uint16{{0, 1}, {1}, {1, 2}, {3}},
		Weights: []math3d.Vec4{{X: 3, Y: 1}, {X: 1}, {X: 1, Y: 1}, {X: 1}},
	}
	weight := skinWeightPerJoint(ps)
	want := []float32{0.75, 1.75, 0.5, 1}
	if len(weight) != len(want) {
		t.Fatalf("skinWeightPerJoint = %v, want %v", weight, want)
	}
	for j := range want {
		if !math3d.ApproxEqual(weight[j], want[j], 1e-6) {
			t.Fatalf("skinWeightPerJoint = %v, want %v", weight, want)
		}
	}
	id := math3d.Mat4Identity()
	mirror := math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1})
	for _, tc := range []struct {
		name   string
		joints []math3d.Mat4
		want   bool
	}{
		{"none", []math3d.Mat4{id, id, id, id}, false},
		{"all", []math3d.Mat4{mirror, mirror, mirror, mirror}, true},
		{"first joint only", []math3d.Mat4{mirror, id, id, id}, false},
		{"all but the first", []math3d.Mat4{id, mirror, mirror, mirror}, true},
		{"heaviest joint only", []math3d.Mat4{id, mirror, id, id}, false},
		{"heaviest joint and the joint past the matrices", []math3d.Mat4{id, mirror, id}, false},
		{"heaviest joint and joint 3", []math3d.Mat4{id, mirror, id, mirror}, true},
	} {
		if got := jointsMirror(weight, tc.joints); got != tc.want {
			t.Errorf("%s: jointsMirror = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestSkinTangentsFollowTheJoints checks skinTangents moves a tangent with its vertex's joint: a quarter turn about Z carries +X to +Y with the handedness kept, a mirroring joint negates the handedness, an exact identity pose copies the rest tangents, and a mesh without tangents gets none.
func TestSkinTangentsFollowTheJoints(t *testing.T) {
	mesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 1}},
		Normals:   []math3d.Vec3{{Z: 1}},
		Tangents:  []math3d.Vec4{{X: 1, W: 1}},
	}
	ps := &PartSkin{Joints: [][4]uint16{{0}}, Weights: []math3d.Vec4{{X: 1}}}
	near := func(a, b math3d.Vec4) bool {
		return math3d.ApproxEqual(a.X, b.X, 1e-5) && math3d.ApproxEqual(a.Y, b.Y, 1e-5) && math3d.ApproxEqual(a.Z, b.Z, 1e-5) && a.W == b.W
	}
	for _, tc := range []struct {
		name  string
		joint math3d.Mat4
		want  math3d.Vec4
	}{
		{"identity", math3d.Mat4Identity(), math3d.Vec4{X: 1, W: 1}},
		{"quarter turn", math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math3d.DegToRad(90)).ToMat4(), math3d.Vec4{Y: 1, W: 1}},
		{"mirror", math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1}), math3d.Vec4{X: -1, W: -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			joints := []math3d.Mat4{tc.joint}
			_, nrm, _ := skinMesh(nil, nil, &mesh, ps, joints)
			got := skinTangents(nil, &mesh, nrm, ps, joints)
			if len(got) != 1 || !near(got[0], tc.want) {
				t.Fatalf("skinTangents = %v, want [%v]", got, tc.want)
			}
		})
	}
	bare := mesh
	bare.Tangents = nil
	if got := skinTangents(make([]math3d.Vec4, 3), &bare, nil, ps, []math3d.Mat4{math3d.Mat4Identity()}); len(got) != 0 {
		t.Fatalf("skinTangents without tangents = %v, want none", got)
	}
}

func TestGPUSkinSceneShaderCompilationAndSize(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		for _, colored := range []bool{false, true} {
			for _, normalMapped := range []bool{false, true} {
				litSrc, _, _, _ := sceneShaders(ShadingLit, fallback, false, colored)
				src := litSrc
				var err error
				if normalMapped {
					src, err = applyNormalMapWGSLEdits(src, colored)
					if err != nil {
						t.Fatalf("fallback=%v colored=%v normal=%v applyNormalMapWGSLEdits: %v", fallback, colored, normalMapped, err)
					}
				}
				src, err = skinSceneShaderWGSL(src, colored, normalMapped)
				if err != nil {
					t.Fatalf("fallback=%v colored=%v normal=%v skinSceneShaderWGSL: %v", fallback, colored, normalMapped, err)
				}
				if _, err := compileCachedWGSL(src); err != nil {
					t.Fatalf("fallback=%v colored=%v normal=%v len=%d compile: %v", fallback, colored, normalMapped, len(src), err)
				}
			}
		}
	}
}

func TestGPUSkinCrossFadeDrawGroupCacheClothAndLODGuards(t *testing.T) {
	built, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "skin_guards",
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "cam", PosZ: 5, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, Current: true}},
			{ID: "man", Model: "RiggedSimple.gltf"},
		}}},
	}, scene3d.NewScene().Root(), NewAssets(os.DirFS("../gltf/testdata/khronos/RiggedSimple/glTF")))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, _ := built.ActiveCamera(1)
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}

	var skinPR *partRecord
	for _, hSlot := range r.activeHandles {
		for pi := range r.handles[hSlot].parts {
			pr := &r.handles[hSlot].parts[pi]
			if pr.skin != nil {
				skinPR = pr
				break
			}
		}
	}
	if skinPR == nil || !skinPR.skin.gpuActive() {
		t.Fatalf("expected active GPU-skinned partRecord")
	}

	// 1. Two-slot Bayer LOD cross-fade cache: alternating slot 0 (primary) and slot 1 (cross-fade) produces 0 bind-group churn in steady state.
	cfBuf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "test_cf_draw",
		Size:  sceneDrawUniformSize,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	t.Cleanup(func() { _ = cfBuf.Close() })
	cfPD := skinPR.draw
	cfPD.drawBuf = cfBuf

	bg0a, err := r.ensurePartGPUSkinDrawGroup(skinPR.skin, &skinPR.draw, 0)
	if err != nil {
		t.Fatalf("ensurePartGPUSkinDrawGroup(0): %v", err)
	}
	bg1a, err := r.ensurePartGPUSkinDrawGroup(skinPR.skin, &cfPD, 1)
	if err != nil {
		t.Fatalf("ensurePartGPUSkinDrawGroup(1): %v", err)
	}
	for range 5 {
		bg0b, err := r.ensurePartGPUSkinDrawGroup(skinPR.skin, &skinPR.draw, 0)
		if err != nil || bg0b != bg0a {
			t.Fatalf("slot 0 churned: err=%v same=%v", err, bg0b == bg0a)
		}
		bg1b, err := r.ensurePartGPUSkinDrawGroup(skinPR.skin, &cfPD, 1)
		if err != nil || bg1b != bg1a {
			t.Fatalf("slot 1 churned: err=%v same=%v", err, bg1b == bg1a)
		}
	}
	if len(skinPR.skin.retiredDrawGroups) != 0 {
		t.Fatalf("cross-fade steady state retired %d bind groups, want 0", len(skinPR.skin.retiredDrawGroups))
	}

	// 2. Cloth guard: the part must stay on the CPU when pr.cloth != nil.
	skinPR.cloth = &Cloth{}
	if got := r.cpuSkinReason(skinPR); got != CPUSkinCloth {
		t.Fatalf("cpuSkinReason = %v with pr.cloth != nil, want %v", got, CPUSkinCloth)
	}
	skinPR.cloth = nil

	// 3. Unskinned LOD helper + LOD morph guard.
	origLODs := skinPR.part.LODs
	skinPR.part.LODs = []PartLOD{
		{Mesh: skinPR.part.Mesh, Skin: skinPR.part.Skin},
		{Mesh: skinPR.part.Mesh, Skin: nil},
	}
	if !skinPR.isUnskinnedLOD(1) || skinPR.isUnskinnedLOD(0) {
		t.Fatalf("isUnskinnedLOD(1)=%v isUnskinnedLOD(0)=%v, want true/false", skinPR.isUnskinnedLOD(1), skinPR.isUnskinnedLOD(0))
	}
	// A rigid level is drawn by a record of its own, so its targets leave the skinned one on the GPU; a skinned level's do not.
	skinPR.part.LODs[1].morph = &render3d.MorphMesh{}
	if got := r.cpuSkinReason(skinPR); got == CPUSkinMorph {
		t.Fatalf("cpuSkinReason = %v with targets on a rigid level only", got)
	}
	skinPR.part.LODs[1].Skin = skinPR.part.Skin
	if got := r.cpuSkinReason(skinPR); got != CPUSkinMorph {
		t.Fatalf("cpuSkinReason = %v with LOD morph present, want %v", got, CPUSkinMorph)
	}
	skinPR.part.LODs = origLODs
}
