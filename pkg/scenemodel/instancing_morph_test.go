package scenemodel_test

import (
	"image"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// instancedAt returns instances at each of transforms' positions and scales.
func instancedAt(transforms ...math3d.Transform) *scenemodel.Instances {
	return &scenemodel.Instances{Transforms: transforms}
}

func placed(x, y, scaleX float32) math3d.Transform {
	return math3d.Transform{Pos: math3d.Vec3{X: x, Y: y}, Rot: math3d.QuatIdentity(), Scale: math3d.Vec3{X: scaleX, Y: 1, Z: 1}}
}

// morphBoxGroup is a set of copies of the box mesh that share morph weights: one instanced drawable, or one drawable for each copy.
type morphBoxGroup struct {
	places    []math3d.Transform
	drawables []*scenemodel.Drawable
}

func (g *morphBoxGroup) setWeights(t *testing.T, w ...float32) {
	t.Helper()
	for _, d := range g.drawables {
		if err := d.SetMorphWeights(w); err != nil {
			t.Fatal(err)
		}
	}
}

// buildMorphBoxes builds a wall and, in front of it, two groups of morphing boxes that all share one MeshID, the second mirrored in part: each group is one instanced drawable when instanced is set and one drawable per box otherwise. mat, when not nil, edits the material of every box.
func buildMorphBoxes(t *testing.T, instanced, ssao bool, mat func(*scenemodel.Material)) (*scenemodel.Built, [2]*morphBoxGroup) {
	t.Helper()
	groups := [2]*morphBoxGroup{
		{places: []math3d.Transform{placed(-1.6, -1.2, 1), placed(1.6, -1.2, 1)}},
		{places: []math3d.Transform{placed(-1.6, 0.8, 1), placed(1.6, 0.8, -1)}},
	}
	wide, high, thin := float32(8), float32(6), float32(0.2)
	objs := []sceneformat.ObjectDoc{{ID: "wall", Mesh: sceneformat.MeshBox, PosZ: -0.6, ScaleX: &wide, ScaleY: &high, ScaleZ: &thin}}
	for _, name := range []string{"a", "b"} {
		objs = append(objs, sceneformat.ObjectDoc{ID: name + "0", Mesh: sceneformat.MeshBox})
		if !instanced {
			objs = append(objs, sceneformat.ObjectDoc{ID: name + "1", Mesh: sceneformat.MeshBox})
		}
	}
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: objs}}}
	if ssao {
		doc.Environment = &sceneformat.EnvironmentDoc{SSAO: &sceneformat.SSAODoc{Intensity: 3}}
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	boxes := built.Drawables[1:]
	for gi, g := range groups {
		n := len(boxes) / 2
		g.drawables = boxes[gi*n : (gi+1)*n]
		for i, d := range g.drawables {
			if d.Parts[0].MeshID != boxes[0].Parts[0].MeshID {
				t.Fatal("the boxes do not share a MeshID")
			}
			if instanced {
				d.Instances = instancedAt(g.places...)
			} else {
				d.Node.SetLocal(g.places[i])
			}
			if mat != nil {
				mat(&d.Parts[0].Material)
			}
			mesh := d.Parts[0].Mesh
			up := make([]math3d.Vec3, len(mesh.Positions))
			lean := make([]math3d.Vec3, len(mesh.Positions))
			leanN := make([]math3d.Vec3, len(mesh.Positions))
			for v, p := range mesh.Positions {
				if p.Y > 0 {
					up[v].Y = 0.7
					lean[v].X = 0.6
				}
				leanN[v].Y = -0.6 * mesh.Normals[v].X
			}
			if err := d.SetMorphTargets(0, []scenemodel.MorphTarget{{Name: "up", Positions: up}, {Name: "lean", Positions: lean, Normals: leanN}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return built, groups
}

// newMorphBoxFrames returns a function that prepares and records a frame of built with one Renderer and returns its image.
func newMorphBoxFrames(t *testing.T, built *scenemodel.Built) func() *image.RGBA {
	t.Helper()
	const w, h = 80, 60
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "morph-boxes", ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(w, h)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1.5, Y: 1, Z: 6}, math3d.DegToRad(45), float32(w)/h, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	return func() *image.RGBA {
		t.Helper()
		if _, err := r.Prepare(cam, levelLights); err != nil {
			t.Fatal(err)
		}
		enc := sr.Device().BeginEncoder()
		if err := r.RecordDepthPrepass(enc); err != nil {
			t.Fatal(err)
		}
		r.RecordScene(enc, gpu.RenderPassDesc{
			Label:            "main",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatal(err)
		}
		src := sr.Image()
		out := image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
		return out
	}
}

// TestInstancedMorphDrawsLikeSeparateDrawables renders two instanced drawables that share a MeshID, each at its own morph weights set before and after the Renderer exists, and requires the image of the same boxes drawn one drawable each, in the color pass, blended, and with the ambient occlusion of the depth prepass (#5150).
func TestInstancedMorphDrawsLikeSeparateDrawables(t *testing.T) {
	for _, tc := range []struct {
		name string
		ssao bool
		mat  func(*scenemodel.Material)
	}{
		{"opaque", false, nil},
		{"alpha blended", false, func(m *scenemodel.Material) {
			m.AlphaMode = render3d.AlphaBlend
			m.BaseColor = math3d.Vec4{X: 1, Y: 0.05, Z: 0.05, W: 0.5}
		}},
		{"ambient occlusion", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var frames [2]func() *image.RGBA
			var groups [2][2]*morphBoxGroup
			var builts [2]*scenemodel.Built
			for i, instanced := range []bool{true, false} {
				builts[i], groups[i] = buildMorphBoxes(t, instanced, tc.ssao, tc.mat)
				// The first group is morphed before its Renderer exists.
				groups[i][0].setWeights(t, 0.5)
				frames[i] = newMorphBoxFrames(t, builts[i])
			}
			var last *image.RGBA
			for step, w := range []struct{ a, b []float32 }{
				{[]float32{0.5}, nil},
				{[]float32{1, 0}, []float32{0, 1}},
				{nil, nil},
			} {
				var imgs [2]*image.RGBA
				for i := range frames {
					groups[i][0].setWeights(t, w.a...)
					groups[i][1].setWeights(t, w.b...)
					imgs[i] = frames[i]()
				}
				if largest, over := maxPixelDiff(imgs[0], imgs[1], 6); over > 5 {
					t.Errorf("step %d: %d pixels differ from the separate drawables, by up to %d", step, over, largest)
				}
				if last != nil {
					if _, over := maxPixelDiff(imgs[1], last, 20); over < 60 {
						t.Fatalf("step %d: only %d pixels changed with the weights, too few to tell the shapes apart", step, over)
					}
				}
				last = imgs[1]
			}
			if tc.ssao {
				builts[1].Environment.SSAO.Intensity = 0
				if _, over := maxPixelDiff(frames[1](), last, 6); over < 60 {
					t.Fatalf("ambient occlusion darkens only %d pixels, too few to compare the depth prepass", over)
				}
			}
		})
	}
}

// buildAwayMorph builds a sphere drawn at two instances and gives it a target that moves it 20 units along X.
func buildAwayMorph(t *testing.T, opts scenemodel.BuildOptions) (*scene3d.Scene, *scenemodel.Built, *scenemodel.Drawable) {
	t.Helper()
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{
		{ID: "ball", Mesh: sceneformat.MeshSphere},
	}}}}
	sc := scene3d.NewScene()
	built, err := scenemodel.BuildWith(doc, sc.Root(), nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	d := built.Drawables[0]
	d.Instances = instancedAt(placed(0, 0, 1), placed(0, 3, 1))
	away := make([]math3d.Vec3, len(d.Parts[0].Mesh.Positions))
	for i := range away {
		away[i].X = 20
	}
	if err := d.SetMorphTargets(0, []scenemodel.MorphTarget{{Name: "away", Positions: away}}); err != nil {
		t.Fatal(err)
	}
	return sc, built, d
}

// TestInstancedMorphIsCulledAtMorphedShape moves every instance out of its rest bounds by a morph weight set at run time and requires Renderer to draw them where they are now and not where they were (#5150).
func TestInstancedMorphIsCulledAtMorphedShape(t *testing.T) {
	_, built, d := buildAwayMorph(t, scenemodel.BuildOptions{})
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "morph-cull"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	for _, w := range []float32{0, 1, -1, 0} {
		if err := d.SetMorphWeights([]float32{w}); err != nil {
			t.Fatal(err)
		}
		for _, x := range []float32{-20, 0, 20} {
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: x, Z: 10}, math3d.DegToRad(45), 1, 0.1, 100)
			cam.LookAt(math3d.Vec3{X: x}, math3d.Vec3Up())
			stats, err := r.Prepare(cam, levelLights)
			if err != nil {
				t.Fatal(err)
			}
			want := uint32(0)
			if x == 20*w {
				want = 1
			}
			if got := uint32(stats.InstancedBatches); got != want {
				t.Errorf("weight %v: %d instanced batches around x = %v, want %d", w, got, x, want)
			}
		}
	}
}

// TestInstancedMorphMovesPickAndBounds checks that the mesh collider, its UVs, the node's bounds and Built.WorldBounds of an instanced drawable hold every instance at the current morph weights, and only that shape, also after GeometryChanged (#5150).
func TestInstancedMorphMovesPickAndBounds(t *testing.T) {
	sc, built, d := buildAwayMorph(t, scenemodel.BuildOptions{})
	rest := math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 3.5, Z: 0.5}}
	built.AttachMeshColliders()
	mc, ok := d.Node.Collider.(*scene3d.MeshCollider)
	if !ok {
		t.Fatalf("collider = %T, want a mesh collider", d.Node.Collider)
	}
	tris := len(d.Parts[0].Mesh.Indices) * 2
	check := func(when string, x float32) {
		t.Helper()
		sc.UpdateTransforms()
		want := math3d.AABB{Min: rest.Min.Add(math3d.Vec3{X: x}), Max: rest.Max.Add(math3d.Vec3{X: x})}
		wb, ok := built.WorldBounds()
		if !ok || !(wb.Min.Dist(want.Min) <= 0.05) || !(wb.Max.Dist(want.Max) <= 0.05) {
			t.Errorf("%s: WorldBounds = %v, %v, want %v", when, wb, ok, want)
		}
		if lb := d.Node.LocalBounds; !(lb.Min.Dist(wb.Min) <= 1e-4) || !(lb.Max.Dist(wb.Max) <= 1e-4) {
			t.Errorf("%s: LocalBounds = %v, want WorldBounds %v", when, lb, wb)
		}
		if len(mc.Triangles) != tris || len(mc.UVs) != tris {
			t.Errorf("%s: collider has %d vertices and %d UVs, want %d of each", when, len(mc.Triangles), len(mc.UVs), tris)
		}
		for _, at := range []float32{-20, 0, 20} {
			for _, y := range []float32{0, 3} {
				hit, ok := sc.RaycastFirst(math3d.Ray{Origin: math3d.Vec3{X: at + 0.1, Y: y + 0.1, Z: 5}, Dir: math3d.Vec3{Z: -1}}, scene3d.LayerAll)
				if ok != (at == x) || ok && hit.TriangleIndex < 0 {
					t.Errorf("%s: ray at (%v, %v) hit = %v (triangle %d), want %v", when, at, y, ok, hit.TriangleIndex, at == x)
				}
			}
		}
	}
	check("rest", 0)
	for _, w := range []float32{1, -1} {
		if err := d.SetMorphWeights([]float32{w}); err != nil {
			t.Fatal(err)
		}
		check("morphed", 20*w)
	}
	d.Parts[0].Mesh.Positions = slices.Clone(d.Parts[0].Mesh.Positions)
	built.GeometryChanged(d)
	check("after GeometryChanged", -20)
	built.AttachMeshColliders()
	mc = d.Node.Collider.(*scene3d.MeshCollider)
	check("collider attached at a weight", -20)
	if err := d.SetMorphWeights(nil); err != nil {
		t.Fatal(err)
	}
	check("weight reset", 0)
}
