package scenemodel

import (
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// skinCullRenderer builds RiggedSimple cylinders at the given positions, named c0, c1, ..., with the extra objects, and a renderer for them.
func skinCullRenderer(t testing.TB, at []math3d.Vec3, extra ...sceneformat.ObjectDoc) (*Built, *Renderer) {
	t.Helper()
	objects := extra
	for i, p := range at {
		objects = append(objects, sceneformat.ObjectDoc{ID: fmt.Sprintf("c%d", i), X: p.X, Y: p.Y, PosZ: p.Z, Model: "RiggedSimple.gltf"})
	}
	built, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "crowd",
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: objects}},
	}, scene3d.NewScene().Root(), NewAssets(os.DirFS("../gltf/testdata/khronos/RiggedSimple/glTF")))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return built, r
}

// skinCullCamera looks down -Z from 12 m in front of x, 2 m up, seeing about 5 m to either side of x at Z = 0.
func skinCullCamera(x float32) *scene3d.Camera {
	return scene3d.NewPerspectiveCamera(math3d.Vec3{X: x, Y: 2, Z: 12}, math3d.DegToRad(50), 1, 0.1, 200)
}

// bendCylinder turns object id's upper bone by angle radians about X.
func bendCylinder(t testing.TB, built *Built, id string, angle float32) {
	t.Helper()
	n := built.Objects[id].FindByName("Bone.001")
	if n == nil {
		t.Fatalf("object %q has no Bone.001", id)
	}
	local := n.Local
	local.Rot = local.Rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, angle))
	n.SetLocal(local)
}

// skinnedRecords returns the skinned part records of object id.
func skinnedRecords(t testing.TB, r *Renderer, id string) []*partRecord {
	t.Helper()
	var out []*partRecord
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for pi := range he.parts {
			if pr := &he.parts[pi]; pr.skin != nil && pr.drawable.Object == id {
				out = append(out, pr)
			}
		}
	}
	if len(out) == 0 {
		t.Fatalf("object %q has no skinned part", id)
	}
	return out
}

// requireCurrentPose fails unless every skinned part of object id holds exactly the vertices its current joints give it.
func requireCurrentPose(t *testing.T, r *Renderer, id string) {
	t.Helper()
	var sc skinScratch
	for _, pr := range skinnedRecords(t, r, id) {
		d := pr.drawable
		pi := -1
		for i := range d.Parts {
			if &d.Parts[i] == pr.part {
				pi = i
			}
		}
		wantJoints := d.Skin.JointMatrices(nil, d.Node)
		if pr.skin.gpuActive() {
			if pr.skin.culled || !pr.skin.valid || !slices.Equal(pr.skin.posed, wantJoints) {
				t.Fatalf("%s (GPU): culled %v, valid %v, posed joints %d of %d", id, pr.skin.culled, pr.skin.valid, len(pr.skin.posed), len(wantJoints))
			}
			continue
		}
		want, _ := d.posePart(pi, wantJoints, &sc)
		if pr.skin.culled || !pr.skin.valid || len(pr.skin.pos) != len(want) {
			t.Fatalf("%s: culled %v, valid %v, %d of %d vertices", id, pr.skin.culled, pr.skin.valid, len(pr.skin.pos), len(want))
		}
		for i := range want {
			if pr.skin.pos[i] != want[i] {
				t.Fatalf("%s vertex %d = %v, want the current pose %v", id, i, pr.skin.pos[i], want[i])
			}
		}
	}
}

// requireCulled fails unless every skinned part of object id is culled as want says.
func requireCulled(t *testing.T, r *Renderer, id string, want bool) {
	t.Helper()
	for _, pr := range skinnedRecords(t, r, id) {
		if pr.skin.culled != want {
			t.Fatalf("%s culled = %v, want %v", id, pr.skin.culled, want)
		}
	}
}

// TestSkinCullSkipsPartsOutOfView poses a cylinder in view and one 500 m to the side: only the first is skinned, the other keeps no pose and is culled by the box its joints allow, and when the camera turns to it, it is posed in its current pose on that frame.
func TestSkinCullSkipsPartsOutOfView(t *testing.T) {
	built, r := skinCullRenderer(t, []math3d.Vec3{{}, {X: 500}})
	bendCylinder(t, built, "c0", 0.8)
	bendCylinder(t, built, "c1", 0.8)
	near, far := len(skinnedRecords(t, r, "c0")), len(skinnedRecords(t, r, "c1"))
	stats, err := r.PrepareScene(skinCullCamera(0))
	if err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	if stats.SkinnedParts != near || stats.SkinCulledParts != far {
		t.Fatalf("skinned %d, culled %d parts, want %d and %d", stats.SkinnedParts, stats.SkinCulledParts, near, far)
	}
	requireCurrentPose(t, r, "c0")
	requireCulled(t, r, "c1", true)
	for _, pr := range skinnedRecords(t, r, "c1") {
		if pr.skin.valid {
			t.Fatal("the culled cylinder was skinned")
		}
		if b := r.partBounds(pr).Transform(drawableWorldMatrix(pr.drawable)); !(b.Center().X >= 490) {
			t.Fatalf("culled cylinder bounds %+v, want its joints' reach 500 m away", b)
		}
	}
	if stats.VisibleItems != near {
		t.Fatalf("%d items visible, want the %d of the cylinder in view", stats.VisibleItems, near)
	}

	bendCylinder(t, built, "c1", 0.5)
	if stats, err = r.PrepareScene(skinCullCamera(500)); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	requireCurrentPose(t, r, "c1")
	requireCulled(t, r, "c0", true)
	if stats.SkinnedParts != far || stats.SkinCulledParts != near || stats.VisibleItems != far {
		t.Fatalf("turned: skinned %d, culled %d, visible %d, want %d, %d and %d", stats.SkinnedParts, stats.SkinCulledParts, stats.VisibleItems, far, near, far)
	}
}

// TestSkinCullKeepsShadowCasters lights the scene with a shadowed sun shining straight down and a shadowed point light 500 m away: a cylinder above the view, whose shadow falls into it, and one inside the point light's range are posed, while one below the view and one far from every light are culled.
func TestSkinCullKeepsShadowCasters(t *testing.T) {
	built, r := skinCullRenderer(t, []math3d.Vec3{{Y: 60}, {Y: -60}, {X: 500}, {X: -500}},
		sceneformat.ObjectDoc{ID: "sun", RotX: -math.Pi / 2, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Shadows: true}},
		sceneformat.ObjectDoc{ID: "lamp", X: 500, Y: 3, Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Range: 10, Shadows: true}},
	)
	for i := range 4 {
		bendCylinder(t, built, fmt.Sprintf("c%d", i), 0.8)
	}
	if _, err := r.PrepareScene(skinCullCamera(0)); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	requireCurrentPose(t, r, "c0")
	requireCulled(t, r, "c1", true)
	requireCurrentPose(t, r, "c2")
	requireCulled(t, r, "c3", true)
}

// TestSkinCullShadowReachFollowsShadowMap lights the view with a soft shadowed sun shining straight down, through a single map and through cascades: the reach prepare gives the directional shadow covers the coarsest texels' PCF taps, however small the caster, so a 0.2 m box 5 cm past the right edge of the view, whose penumbra falls into it, is seen while one well past the reach is not.
func TestSkinCullShadowReachFollowsShadowMap(t *testing.T) {
	for _, cascades := range []int{0, 3} {
		t.Run(fmt.Sprintf("cascades=%d", cascades), func(t *testing.T) {
			_, r := skinCullRenderer(t, []math3d.Vec3{{}},
				sceneformat.ObjectDoc{ID: "sun", RotX: -math.Pi / 2, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Shadows: true, Shadow: sceneformat.ShadowSettings{Softness: 4, Cascades: cascades}}},
			)
			if _, err := r.PrepareScene(skinCullCamera(0)); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			c := &r.skinCull
			if !c.hasDir || !r.dirShadowActive {
				t.Fatal("the shadowed sun cast no directional shadow")
			}
			// The taps of a Softness 4 shadow reach 4 texels and the caster rasterizes one more.
			coarsest := r.dirShadowExtent / float32(r.ShadowInfo().Directional.Resolution)
			if r.csm != nil {
				f := &r.csmFrame
				coarsest = f.Cascades[f.CascadeCount-1].TexelSize
			}
			if want := coarsest * 5; !(c.dirReach >= want) {
				t.Fatalf("directional reach %v, want at least %v", c.dirReach, want)
			}
			if !(c.dirReach > 0.06) {
				t.Fatalf("directional reach %v, want more than the 5 cm gap the test leaves", c.dirReach)
			}

			// Find the right edge of the view at the box's depth and height, then place the box just past it.
			const y, z, size = 0.1, 0, 0.2
			edge := float32(0)
			for x := float32(0); x < 50; x += 0.01 {
				if p := (math3d.Vec3{X: x, Y: y, Z: z}); !c.frustums[0].IntersectsAABB(math3d.AABB{Min: p, Max: p}) {
					edge = x
					break
				}
			}
			if edge == 0 {
				t.Fatal("no right edge found")
			}
			d := skinnedRecords(t, r, "c0")[0].drawable
			box := func(gap float32) math3d.AABB {
				return math3d.AABB{Min: math3d.Vec3{X: edge + gap, Y: y, Z: z}, Max: math3d.Vec3{X: edge + gap + size, Y: y + size, Z: z + size}}
			}
			if !c.sees(box(0.05), d) {
				t.Fatalf("a 0.2 m caster 5 cm past the view, within the shadow's reach %v, is culled", c.dirReach)
			}
			// The view widens with depth, so a gap of twice the reach keeps the padded box clear of it.
			if far := 2*c.dirReach + 0.1; c.sees(box(far), d) {
				t.Fatalf("a caster %v past the view, beyond the shadow's reach %v, is seen", far, c.dirReach)
			}
		})
	}
}

// TestSkinCullPosesWorldSpaceSkinsOutOfView turns the camera away from an envelope-skinned leg with a mesh collider and swings it: the leg is posed anyway, so a raycast follows it as it did before skinned parts were culled.
func TestSkinCullPosesWorldSpaceSkinsOutOfView(t *testing.T) {
	raw := `version: 4
layers:
  - name: main
    objects:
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
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	scene := scene3d.NewScene()
	built, err := BuildWith(doc, scene.Root(), nil, BuildOptions{PickColliders: true})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	away := skinCullCamera(500)
	if _, err := r.PrepareScene(away); err != nil {
		t.Fatalf("PrepareScene rest: %v", err)
	}
	built.Objects["hip"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2))
	stats, err := r.PrepareScene(away)
	if err != nil {
		t.Fatalf("PrepareScene posed: %v", err)
	}
	if stats.SkinCulledParts != 0 || stats.SkinnedParts == 0 {
		t.Fatalf("skinned %d, culled %d parts, want the leg skinned", stats.SkinnedParts, stats.SkinCulledParts)
	}
	ray := math3d.Ray{Origin: math3d.Vec3{X: 0.6, Y: 1, Z: 2}, Dir: math3d.Vec3{Z: -1}}
	if hit, ok := scene.RaycastFirst(ray, scene3d.LayerAll); !ok || hit.Node != built.Objects["leg"] {
		t.Fatalf("RaycastFirst at the posed leg = (%+v, %v), want a hit on the leg", hit, ok)
	}
}

// TestSkinCullParallelMatchesSerial skins eight cylinders in view over four goroutines: each holds exactly the vertices serial skinning gives, inside the box its joints allow.
func TestSkinCullParallelMatchesSerial(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	defer func(v int) { skinParallelMinVertices = v }(skinParallelMinVertices)
	skinParallelMinVertices = 0
	var at []math3d.Vec3
	for i := range 8 {
		at = append(at, math3d.Vec3{X: float32(i)*1.2 - 4.2})
	}
	built, r := skinCullRenderer(t, at)
	r.opts.DisableGPUSkinning = true
	for i := range at {
		bendCylinder(t, built, fmt.Sprintf("c%d", i), 0.2*float32(i+1))
	}
	stats, err := r.PrepareScene(skinCullCamera(0))
	if err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	parts := 0
	for i := range at {
		id := fmt.Sprintf("c%d", i)
		requireCurrentPose(t, r, id)
		for _, pr := range skinnedRecords(t, r, id) {
			parts++
			reach, ok := skinReach(pr.skin, pr.part, nil, nil)
			if !ok {
				t.Fatalf("%s: no reach", id)
			}
			const eps = 1e-4
			for _, p := range pr.skin.pos {
				if !(p.X >= reach.Min.X-eps) || !(p.Y >= reach.Min.Y-eps) || !(p.Z >= reach.Min.Z-eps) || !(p.X <= reach.Max.X+eps) || !(p.Y <= reach.Max.Y+eps) || !(p.Z <= reach.Max.Z+eps) {
					t.Fatalf("%s vertex %v outside its reach %+v", id, p, reach)
				}
			}
		}
	}
	if stats.SkinnedParts != parts || stats.SkinCulledParts != 0 {
		t.Fatalf("skinned %d, culled %d parts, want %d and 0", stats.SkinnedParts, stats.SkinCulledParts, parts)
	}
	if stats, err = r.PrepareScene(skinCullCamera(0)); err != nil || stats.SkinnedParts != 0 {
		t.Fatalf("unchanged frame skinned %d parts (err %v), want 0", stats.SkinnedParts, err)
	}
}

// BenchmarkPrepareSkinnedCrowd prepares 64 animated cylinders spread over 200 m, with the camera seeing all of them, a few of them, or with all of them hidden.
func BenchmarkPrepareSkinnedCrowd(b *testing.B) {
	var at []math3d.Vec3
	for i := range 64 {
		at = append(at, math3d.Vec3{X: float32(i%8)*25 - 87.5, Z: -float32(i/8) * 25})
	}
	overview := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 300, Z: -87.5}, math3d.DegToRad(90), 1, 0.1, 500)
	overview.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -math.Pi/2)
	for _, bc := range []struct {
		name   string
		cam    *scene3d.Camera
		hidden bool
	}{
		{"all_in_view", overview, false},
		{"most_off_screen", skinCullCamera(-87.5), false},
		{"hidden", skinCullCamera(-87.5), true},
	} {
		b.Run(bc.name, func(b *testing.B) {
			built, r := skinCullRenderer(b, at)
			if bc.hidden {
				for i := range at {
					built.Objects[fmt.Sprintf("c%d", i)].SetVisible(false)
				}
			}
			b.ResetTimer()
			for i := range b.N {
				for c := range at {
					bendCylinder(b, built, fmt.Sprintf("c%d", c), 0.01*float32(i%7+1))
				}
				if _, err := r.PrepareScene(bc.cam); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
