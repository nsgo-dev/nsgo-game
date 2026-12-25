package scenemodel

import (
	"math"
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

const riggedSimpleTestDir = "../gltf/testdata/khronos/RiggedSimple/glTF"

// riggedSimpleBoundsDoc is a shadow-casting sun, a camera and the RiggedSimple cylinder.
func riggedSimpleBoundsDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "skinBounds",
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "sun", RotX: -0.9, RotY: 0.8, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Shadows: true}},
			{ID: "cam", PosZ: 30, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, Current: true}},
			{ID: "man", Model: "RiggedSimple.gltf"},
		}}},
	}
}

// bendRiggedSimple turns RiggedSimple's upper bone a quarter turn about its X axis.
func bendRiggedSimple(t *testing.T, built *Built) {
	t.Helper()
	n := built.Objects["man"].FindByName("Bone.001")
	if n == nil {
		t.Fatal("RiggedSimple has no Bone.001 node")
	}
	local := n.Local
	local.Rot = local.Rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, math.Pi/2))
	n.SetLocal(local)
}

const envelopeBoundsScene = `version: 4
layers:
  - name: world
    objects:
      - id: cam
        posZ: 6
        camera: { current: true }
      - id: sun
        "y": 3
        rotX: -0.9
        light: { kind: directional, shadows: true }
      - id: hip
        "y": 1
        children:
          - id: knee
            "y": -0.38
            children:
              - id: ankle
                "y": -0.38
      - id: leg
        "y": 0.62
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin:
          joints: [hip, knee, ankle]
`

// skinnedWorldVertices returns the world-space position of every vertex of every skinned drawable in b, skinned on the CPU by its joints' current pose.
func skinnedWorldVertices(b *Built) []math3d.Vec3 {
	var out []math3d.Vec3
	for _, d := range b.Drawables {
		if d.Skin == nil {
			continue
		}
		joints := d.Skin.JointMatrices(nil, d.Node)
		world := drawableWorldMatrix(d)
		for pi := range d.Parts {
			p := &d.Parts[pi]
			for vi, pos := range p.Mesh.Positions {
				sp, _ := render3d.SkinVertex(pos, math3d.Vec3{}, p.Skin.Joints[vi], p.Skin.Weights[vi], joints)
				out = append(out, world.TransformPoint(sp))
			}
		}
	}
	return out
}

func boxContains(b math3d.AABB, p math3d.Vec3, eps float32) bool {
	return p.X >= b.Min.X-eps && p.X <= b.Max.X+eps && p.Y >= b.Min.Y-eps && p.Y <= b.Max.Y+eps && p.Z >= b.Min.Z-eps && p.Z <= b.Max.Z+eps
}

// TestWorldBoundsFollowsPosedSkinsAndMatchesRenderer poses a glTF skin and an envelope skin and checks that Built.WorldBounds encloses every CPU-skinned vertex, equals the bounds Renderer fits its directional shadow to, and that DirectionalShadowRegion of it reproduces Renderer.ShadowInfo (#3675).
func TestWorldBoundsFollowsPosedSkinsAndMatchesRenderer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		build func(t *testing.T) *Built
		pose  func(t *testing.T, b *Built)
		// byReach: the renderer's bounds come from the joints when the GPU skins the part, since no node takes the exact ones (Skin.WorldSpace).
		byReach bool
	}{
		{
			name:    "gltf",
			byReach: true,
			build: func(t *testing.T) *Built {
				b, err := Build(riggedSimpleBoundsDoc(), scene3d.NewNode("root"), NewAssets(os.DirFS(riggedSimpleTestDir)))
				if err != nil {
					t.Fatalf("Build: %v", err)
				}
				return b
			},
			pose: bendRiggedSimple,
		},
		{
			name: "envelope",
			build: func(t *testing.T) *Built {
				doc, err := sceneformat.Parse([]byte(envelopeBoundsScene))
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
				b, err := Build(doc, scene3d.NewNode("root"), nil)
				if err != nil {
					t.Fatalf("Build: %v", err)
				}
				return b
			},
			pose: func(t *testing.T, b *Built) {
				b.Objects["hip"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := tc.build(t)
			rest, ok := built.WorldBounds()
			if !ok {
				t.Fatal("WorldBounds at rest: no visible drawable")
			}
			tc.pose(t, built)

			bounds, ok := built.WorldBounds()
			if !ok {
				t.Fatal("WorldBounds posed: no visible drawable")
			}
			verts := skinnedWorldVertices(built)
			if len(verts) == 0 {
				t.Fatal("scene has no skinned vertices")
			}
			outsideRest := 0
			for _, v := range verts {
				if !boxContains(bounds, v, 1e-4) {
					t.Fatalf("posed vertex %v lies outside WorldBounds %+v", v, bounds)
				}
				if !boxContains(rest, v, 1e-3) {
					outsideRest++
				}
			}
			if outsideRest == 0 {
				t.Fatal("the pose moves no vertex outside the rest bounds, so it proves nothing")
			}
			// A game's own render3d.Queue culls with AppendDrawItems' bounds, which must hold the pose too.
			items := built.AppendDrawItems(nil)
			for _, v := range verts {
				inside := false
				for _, it := range items {
					if _, p, ok := built.Part(it.ID); ok && p.Skin != nil && boxContains(it.WorldBounds, v, 1e-4) {
						inside = true
						break
					}
				}
				if !inside {
					t.Fatalf("posed vertex %v lies outside every skinned AppendDrawItems box", v)
				}
			}

			cam, ok := built.ActiveCamera(1)
			if !ok {
				t.Fatal("no active camera")
			}
			// The CPU path keeps the renderer's bounds those of Built.WorldBounds, as the GPU one does for a WorldSpace skin; the CPU one is checked first and the GPU one, the default, last.
			var r *Renderer
			for _, disableGPU := range []bool{true, false} {
				sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
				t.Cleanup(sr.Close)
				pr, err := NewRenderer(nil, sr.Device(), built, RendererOptions{DisableGPUSkinning: disableGPU})
				if err != nil {
					t.Fatalf("NewRenderer: %v", err)
				}
				// Close this iteration's renderer: a cleanup closing over r would close only the last one.
				t.Cleanup(func() { _ = pr.Close() })
				r = pr
				if _, err := r.PrepareScene(cam); err != nil {
					t.Fatalf("PrepareScene: %v", err)
				}
				onGPU := false
				for _, hSlot := range r.activeHandles {
					for pi := range r.handles[hSlot].parts {
						onGPU = onGPU || r.handles[hSlot].parts[pi].skin.gpuActive()
					}
				}
				if onGPU == disableGPU {
					t.Fatalf("DisableGPUSkinning %v: a part skinned on the GPU: %v", disableGPU, onGPU)
				}
				rb, _ := r.worldBounds()
				if tc.byReach && !disableGPU {
					// The GPU path takes the box the joints allow, which holds the exact one.
					if !boxContains(rb, bounds.Min, 1e-4) || !boxContains(rb, bounds.Max, 1e-4) {
						t.Fatalf("GPU-skinned bounds %+v do not hold Built.WorldBounds %+v", rb, bounds)
					}
					bounds = rb
				} else if rb != bounds {
					t.Fatalf("DisableGPUSkinning %v: Built.WorldBounds %+v, renderer's posed part bounds %+v", disableGPU, bounds, rb)
				}
			}

			info := r.ShadowInfo().Directional
			if !info.Active || !(info.Extent > 0) {
				t.Fatalf("ShadowInfo().Directional = %+v, want an active map", info)
			}
			region, padding, ok := DirectionalShadowRegion(bounds, cam.Pos, 0)
			if !ok {
				t.Fatal("DirectionalShadowRegion: ok = false")
			}
			if want, _, _ := r.dirShadowRegion(cam.Pos, 0); region != want {
				t.Fatalf("region %+v, renderer fits %+v", region, want)
			}
			dir, _, _ := built.ShadowLights()
			cfg := render3d.DefaultDirectionalShadowConfig()
			cfg.Resolution = info.Resolution
			cfg.CasterPadding = padding
			extent, err := cfg.FitExtent(dir.Direction, region)
			if err != nil {
				t.Fatalf("FitExtent: %v", err)
			}
			if extent != info.Extent {
				t.Fatalf("extent from DirectionalShadowRegion(Built.WorldBounds) = %v, ShadowInfo reports %v", extent, info.Extent)
			}
		})
	}
}

// TestUpdateSkinBoundsPicksPosedGLTFLimb bends RiggedSimple and casts a ray at a triangle of the bent limb that lies outside the rest pose: after UpdateSkinBounds, scene3d picking hits the cylinder there, through its LocalBounds and through a mesh collider (#3675).
func TestUpdateSkinBoundsPicksPosedGLTFLimb(t *testing.T) {
	for _, pickColliders := range []bool{false, true} {
		name := "localBounds"
		if pickColliders {
			name = "meshCollider"
		}
		t.Run(name, func(t *testing.T) {
			scene := scene3d.NewScene()
			built, err := BuildWith(riggedSimpleBoundsDoc(), scene.Root(), NewAssets(os.DirFS(riggedSimpleTestDir)), BuildOptions{PickColliders: pickColliders})
			if err != nil {
				t.Fatalf("BuildWith: %v", err)
			}
			var d *Drawable
			for _, dd := range built.Drawables {
				if dd.Skin != nil {
					d = dd
				}
			}
			if d == nil || d.Skin.WorldSpace {
				t.Fatal("RiggedSimple has no glTF-skinned drawable")
			}
			rest := d.Node.WorldBounds()
			bendRiggedSimple(t, built)

			// The posed triangle whose centroid lies farthest outside the rest bounds, and its normal.
			joints := d.Skin.JointMatrices(nil, d.Node)
			world := d.Node.WorldMatrix()
			p := &d.Parts[0]
			posed := make([]math3d.Vec3, len(p.Mesh.Positions))
			for vi, pos := range p.Mesh.Positions {
				sp, _ := render3d.SkinVertex(pos, math3d.Vec3{}, p.Skin.Joints[vi], p.Skin.Weights[vi], joints)
				posed[vi] = world.TransformPoint(sp)
			}
			var target, normal math3d.Vec3
			best := float32(0)
			for k := 0; k+2 < len(p.Mesh.Indices); k += 3 {
				a, b, c := posed[p.Mesh.Indices[k]], posed[p.Mesh.Indices[k+1]], posed[p.Mesh.Indices[k+2]]
				n := b.Sub(a).Cross(c.Sub(a))
				if n.Len() < 1e-6 {
					continue
				}
				centroid := a.Add(b).Add(c).Scale(1.0 / 3)
				clamped := math3d.Vec3{X: min(max(centroid.X, rest.Min.X), rest.Max.X), Y: min(max(centroid.Y, rest.Min.Y), rest.Max.Y), Z: min(max(centroid.Z, rest.Min.Z), rest.Max.Z)}
				if dist := centroid.Sub(clamped).Len(); math.IsNaN(float64(dist)) || dist > best {
					best, target, normal = dist, centroid, n.Norm()
				}
			}
			if !(best >= 0.5) {
				t.Fatalf("no posed triangle lies clearly outside the rest bounds (farthest %v)", best)
			}
			const standoff = 2
			ray := math3d.Ray{Origin: target.Add(normal.Scale(standoff)), Dir: normal.Scale(-1)}
			hitsPosed := func() (scene3d.RayHit, bool) {
				hit, ok := scene.RaycastFirst(ray, scene3d.LayerAll)
				return hit, ok && hit.Node == d.Node && hit.T <= standoff+1e-3
			}
			if _, ok := hitsPosed(); ok {
				t.Fatal("the ray hits the posed limb before UpdateSkinBounds, so it proves nothing")
			}

			built.UpdateSkinBounds()
			hit, ok := hitsPosed()
			if !ok {
				t.Fatalf("RaycastFirst toward the posed limb at %v = %+v, want a hit on the cylinder within %v m", target, hit, standoff)
			}
			if pickColliders && !(math.Abs(float64(hit.T-standoff)) <= 1e-2) {
				t.Fatalf("mesh collider hit at T=%v, want the posed triangle at %v", hit.T, standoff)
			}
		})
	}
}

func BenchmarkBindSkinsRepeatedModel(b *testing.B) {
	objects := make([]sceneformat.ObjectDoc, 16)
	for i := range objects {
		objects[i] = sceneformat.ObjectDoc{
			ID:    "man_" + string(rune('a'+i)),
			X:     float32(i) * 3,
			RotY:  float32(i) * 0.2,
			Model: "RiggedSimple.gltf",
		}
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "benchBindSkins",
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: objects}},
	}
	assets := NewAssets(os.DirFS(riggedSimpleTestDir))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := Build(doc, scene3d.NewNode("root"), assets); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBindSkinsDirect(b *testing.B) {
	const numVerts = 5000
	positions := make([]math3d.Vec3, numVerts)
	normals := make([]math3d.Vec3, numVerts)
	joints := make([][4]uint16, numVerts)
	weights := make([]math3d.Vec4, numVerts)
	for i := range numVerts {
		positions[i] = math3d.Vec3{X: float32(i%50) * 0.1, Y: float32(i/50) * 0.1, Z: 0}
		normals[i] = math3d.Vec3{Y: 1}
		joints[i] = [4]uint16{uint16(i % 2), uint16((i + 1) % 2), 0, 0}
		weights[i] = math3d.Vec4{X: 0.7, Y: 0.3}
	}
	part := Part{
		Mesh: render3d.Mesh{Positions: positions, Normals: normals},
		Skin: &PartSkin{Joints: joints, Weights: weights},
	}
	root := scene3d.NewNode("root")
	j0 := scene3d.NewNode("j0")
	j1 := scene3d.NewNode("j1")
	j1.SetPosition(math3d.Vec3{Y: 1})
	j1.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.5))
	_ = root.AddChild(j0)
	_ = j0.AddChild(j1)
	meshNode := scene3d.NewNode("mesh")
	_ = root.AddChild(meshNode)
	s := &Skin{
		Name:        "bench",
		Joints:      []*scene3d.Node{j0, j1},
		InverseBind: []math3d.Mat4{math3d.Mat4Identity(), math3d.Mat4Identity()},
	}
	d := &Drawable{Node: meshNode, Skin: s, Parts: []Part{part}}
	mats := s.JointMatrices(nil, d.Node)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = d.skinnedBounds(mats)
	}
}

func TestDrawableSkinnedBoundsZeroAllocAndMatchesSkinMesh(t *testing.T) {
	positions := []math3d.Vec3{
		{X: -1, Y: 0, Z: 0},
		{X: 1, Y: 2, Z: -0.5},
		{X: 0.25, Y: 1.5, Z: 0.75},
		{X: -0.5, Y: 3, Z: 1},
	}
	normals := []math3d.Vec3{
		{Y: 1}, {Y: 1}, {Z: 1}, {X: 1},
	}
	ps := &PartSkin{
		Joints:  [][4]uint16{{0, 1, 0, 0}, {1, 0, 0, 0}, {0, 1, 2, 0}, {1, 0, 0, 0}},
		Weights: []math3d.Vec4{{X: 1}, {X: 0.6, Y: 0.4}, {X: 0.5, Y: 0.3, Z: 0.2}, {X: 0.25, Y: 0.75}},
	}
	d := &Drawable{
		Parts: []Part{{
			Mesh: render3d.Mesh{Positions: positions, Normals: normals},
			Skin: ps,
		}},
	}
	joints := []math3d.Mat4{
		math3d.Mat4Identity(),
		(math3d.Transform{
			Pos:   math3d.Vec3{X: 2, Y: -1, Z: 0.5},
			Rot:   math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.7),
			Scale: math3d.Vec3One(),
		}).ToMat4(),
	}
	_, _, want := skinMesh(nil, nil, &d.Parts[0].Mesh, ps, joints)
	got := d.skinnedBounds(joints)
	if !got.Min.ApproxEqual(want.Min, 1e-5) || !got.Max.ApproxEqual(want.Max, 1e-5) {
		t.Fatalf("skinnedBounds = %+v, skinMesh = %+v", got, want)
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = d.skinnedBounds(joints) }); allocs != 0 {
		t.Fatalf("(*Drawable).skinnedBounds allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestBindSkinsRepeatedInstancesMatchSingleBuild(t *testing.T) {
	assets := NewAssets(os.DirFS(riggedSimpleTestDir))
	single, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "single",
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "m0", Model: "RiggedSimple.gltf"}}}},
	}, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("single Build: %v", err)
	}
	scaleTwo := float32(2)
	multi, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "multi",
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "m0", Model: "RiggedSimple.gltf"},
			{ID: "m1", X: 5, PosZ: -3, RotY: 1.2, ScaleX: &scaleTwo, ScaleY: &scaleTwo, ScaleZ: &scaleTwo, Model: "RiggedSimple.gltf"},
			{ID: "m2", X: -4, Y: 2, RotX: 0.5, Model: "RiggedSimple.gltf"},
		}}},
	}, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("multi Build: %v", err)
	}
	var want math3d.AABB
	for _, d := range single.Drawables {
		if d.Skin != nil {
			want = d.Node.LocalBounds
		}
	}
	count := 0
	for _, d := range multi.Drawables {
		if d.Skin != nil {
			count++
			if !d.Node.LocalBounds.Min.ApproxEqual(want.Min, 1e-4) || !d.Node.LocalBounds.Max.ApproxEqual(want.Max, 1e-4) {
				t.Fatalf("instance %d LocalBounds = %+v, want %+v", count, d.Node.LocalBounds, want)
			}
		}
	}
	if count != 3 {
		t.Fatalf("found %d skinned drawables, want 3", count)
	}
}

// Instances of a model at ordinary placements reuse the cached bind-pose box, and the box they get holds every vertex their own joint matrices pose.
func TestBindBoundsReusedAcrossPlacements(t *testing.T) {
	two := float32(2)
	built, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "placements",
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "a", Model: "RiggedSimple.gltf"},
			{ID: "b", X: 45, PosZ: -12, RotY: 2.8, Model: "RiggedSimple.gltf"},
			{ID: "c", X: 5, RotX: 0.5, ScaleX: &two, ScaleY: &two, ScaleZ: &two, Model: "RiggedSimple.gltf"},
		}}},
	}, scene3d.NewNode("root"), NewAssets(os.DirFS(riggedSimpleTestDir)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	b := &builder{}
	seen := 0
	for _, d := range built.Drawables {
		if d.Skin == nil {
			continue
		}
		seen++
		joints := d.Skin.JointMatrices(nil, d.Node)
		got := b.bindBounds(skinBindBoundsKey{}, d, joints)
		requireBoundsHold(t, d.Object, got, d.skinnedBounds(joints))
		entry := b.skinBindBounds[skinBindBoundsKey{}]
		if _, ok := entry.reuse(joints); !ok {
			t.Errorf("%s: the cached box is not reused", d.Object)
		}
	}
	if seen != 3 {
		t.Fatalf("found %d skinned drawables, want 3", seen)
	}
}

// The cached box is compared by how far vertices move, not by matrix elements: with coordinates in the tens of thousands, elements 9e-6 apart move vertices by a visible distance.
func TestBindBoundsLargeModelDrift(t *testing.T) {
	const reach = 50000
	d := &Drawable{Parts: []Part{{
		Mesh: render3d.Mesh{Positions: []math3d.Vec3{{X: -reach}, {X: reach}, {Y: reach}, {Z: reach}}},
		Skin: &PartSkin{Joints: make([][4]uint16, 4), Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}, {X: 1}}},
	}}}
	// A quantized mesh: raw integer coordinates that the inverse bind matrix scales down.
	scaled := func(s, x float32) []math3d.Mat4 {
		return []math3d.Mat4{{s, 0, 0, 0, 0, s, 0, 0, 0, 0, s, 0, x, 0, 0, 1}}
	}
	for _, tc := range []struct {
		name   string
		joints []math3d.Mat4
		reused bool
	}{
		{"same", scaled(1e-4, 0), true},
		{"rounding", scaled(1e-4+5e-10, 1e-5), true},
		{"nine percent larger", scaled(1.09e-4, 0), false},
		{"moved", scaled(1e-4, 0.01), false},
		{"nan", scaled(float32(math.NaN()), 0), false},
		{"another joint count", append(scaled(1e-4, 0), math3d.Mat4Identity()), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := &builder{}
			first := scaled(1e-4, 0)
			b.bindBounds(skinBindBoundsKey{}, d, first)
			// The cache must not follow the caller's scratch slice.
			first[0] = math3d.Mat4{}
			entry := b.skinBindBounds[skinBindBoundsKey{}]
			if _, ok := entry.reuse(tc.joints); ok != tc.reused {
				t.Fatalf("reused = %v, want %v", ok, tc.reused)
			}
			if tc.name != "nan" {
				requireBoundsHold(t, tc.name, b.bindBounds(skinBindBoundsKey{}, d, tc.joints), d.skinnedBounds(tc.joints))
			}
		})
	}
}

// requireBoundsHold fails unless got holds want up to float32 rounding and is only the reuse tolerance larger.
func requireBoundsHold(t *testing.T, name string, got, want math3d.AABB) {
	t.Helper()
	size := want.Size()
	side := max(size.X, size.Y, size.Z)
	for i, d := range [6]float32{
		want.Min.X - got.Min.X, want.Min.Y - got.Min.Y, want.Min.Z - got.Min.Z,
		got.Max.X - want.Max.X, got.Max.Y - want.Max.Y, got.Max.Z - want.Max.Z,
	} {
		if !(d >= -1e-6*side && d <= 3*skinBindBoundsTolerance*side) {
			t.Errorf("%s: side %d of the box is %g past the posed vertices (box %+v, posed %+v)", name, i, d, got, want)
		}
	}
}

// All-zero, partial, not-finite and out-of-range influences give the same box as skinMesh, which draws them.
func TestSkinnedBoundsDegenerateWeights(t *testing.T) {
	joints := []math3d.Mat4{math3d.Translate(math3d.Vec3{X: 3}), math3d.Translate(math3d.Vec3{Y: -7})}
	for _, w := range []math3d.Vec4{{}, {X: 0.2, Y: 0.2}, {X: 3, Y: 1}, {Y: 1}, {X: float32(math.NaN()), Y: 1}, {Z: 1}} {
		m := &render3d.Mesh{Positions: []math3d.Vec3{{X: 1, Y: 2, Z: 3}}}
		ps := &PartSkin{Joints: [][4]uint16{{0, 1, 9, 0}}, Weights: []math3d.Vec4{w}}
		_, _, want := skinMesh(nil, nil, m, ps, joints)
		got := skinnedBounds(m, ps, joints)
		if !got.Min.ApproxEqual(want.Min, 1e-5) || !got.Max.ApproxEqual(want.Max, 1e-5) {
			t.Errorf("weights %+v: skinnedBounds = %+v, skinMesh = %+v", w, got, want)
		}
	}
}
