package scenemodel

import (
	"math"
	"os"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// riggedSimpleDir holds the Khronos RiggedSimple sample: a cylinder skinned to "Bone" and its child "Bone.001".
const riggedSimpleDir = "../gltf/testdata/khronos/RiggedSimple/glTF"

// riggedScene is a sun, a camera and RiggedSimple on a floor; envelopeLegScene is the same with an ObjectDoc.Skin capsule leg in its place.
const riggedScene = `version: 4
name: rigged
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.9
        rotY: 0.8
        light: {kind: directional, shadows: true}
      - id: cam
        "y": 1.3
        posZ: 3.6
        camera: {fov: 50, current: true}
      - id: man
        "y": 0.9
        scaleX: 0.2
        scaleY: 0.2
        scaleZ: 0.2
        model: RiggedSimple.gltf
`

const envelopeLegScene = `version: 4
name: leg
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.9
        rotY: 0.8
        light: {kind: directional, shadows: true}
      - id: cam
        "y": 1.3
        posZ: 3.6
        camera: {fov: 50, current: true}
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

func buildSkinBoundsScene(t *testing.T, src string, opts BuildOptions) (*scene3d.Scene, *Built) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	scene := scene3d.NewScene()
	built, err := BuildWith(doc, scene.Root(), NewAssets(os.DirFS(riggedSimpleDir)), opts)
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	return scene, built
}

// pose bends RiggedSimple's upper bone a quarter turn, or swings the envelope leg's hip a quarter turn.
func pose(t *testing.T, built *Built) {
	t.Helper()
	if man := built.Objects["man"]; man != nil {
		n := man.FindByName("Bone.001")
		if n == nil {
			t.Fatal("no Bone.001")
		}
		local := n.Local
		local.Rot = local.Rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, math.Pi/2))
		n.SetLocal(local)
		return
	}
	built.Objects["hip"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2))
}

// TestWorldBoundsFollowSkinPoseLikeRenderer checks that Built.WorldBounds of a posed skin, from a glTF model or ObjectDoc.Skin, is the union of the bounds Renderer skins the parts to, so DirectionalShadowRegion over it is the region the renderer fits (#3675).
func TestWorldBoundsFollowSkinPoseLikeRenderer(t *testing.T) {
	for _, tc := range []struct{ name, src string }{{"gltf", riggedScene}, {"envelope", envelopeLegScene}} {
		t.Run(tc.name, func(t *testing.T) {
			_, built := buildSkinBoundsScene(t, tc.src, BuildOptions{})
			rest, ok := built.WorldBounds()
			if !ok {
				t.Fatal("WorldBounds: nothing visible")
			}
			pose(t, built)
			posed, _ := built.WorldBounds()
			if posed == rest {
				t.Fatalf("WorldBounds %+v did not change with the pose", posed)
			}

			sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })
			cam, _ := built.ActiveCamera(1)
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene: %v", err)
			}
			want, _ := r.worldBounds()
			if posed != want {
				t.Fatalf("Built.WorldBounds = %+v, renderer's bounds %+v", posed, want)
			}
			for _, maxDistance := range []float32{0, 2} {
				region, padding, ok := DirectionalShadowRegion(posed, cam.Pos, maxDistance)
				wantRegion, wantPadding, wantOK := r.dirShadowRegion(cam.Pos, maxDistance)
				if region != wantRegion || padding != wantPadding || ok != wantOK {
					t.Fatalf("maxDistance %v: region %+v %v %v, renderer fits %+v %v %v", maxDistance, region, padding, ok, wantRegion, wantPadding, wantOK)
				}
			}
			if info := r.ShadowInfo().Directional; !info.Active {
				t.Fatalf("ShadowInfo().Directional = %+v, want active", info)
			}
		})
	}
}

// TestUpdateSkinBoundsPicksPosedGLTFLimb checks that UpdateSkinBounds moves a glTF-skinned node's LocalBounds and mesh collider to the posed mesh, so a ray at a posed limb outside the rest pose hits it without a Renderer.
func TestUpdateSkinBoundsPicksPosedGLTFLimb(t *testing.T) {
	for _, colliders := range []bool{false, true} {
		t.Run(map[bool]string{false: "localBounds", true: "meshCollider"}[colliders], func(t *testing.T) {
			scene, built := buildSkinBoundsScene(t, riggedScene, BuildOptions{PickColliders: colliders})
			var d *Drawable
			for _, dd := range built.Drawables {
				if dd.Skin != nil {
					d = dd
				}
			}
			if d == nil {
				t.Fatal("no skinned drawable")
			}
			restWorld := posedBounds(d).Transform(d.Node.WorldMatrix())
			pose(t, built)
			built.UpdateSkinBounds()

			// Aim at the posed vertex farthest outside the rest bounds, from outside the posed mesh along the direction it moved.
			var buf [64]math3d.Mat4
			m, _, _ := posedPartMesh(d, 0, d.Skin.JointMatrices(buf[:0], d.Node), nil)
			world := d.Node.WorldMatrix()
			var target math3d.Vec3
			best := float32(-1)
			c := restWorld.Center()
			for _, p := range m.Positions {
				wp := world.TransformPoint(p)
				if restWorld.Contains(wp) {
					continue
				}
				if dist := wp.Sub(c).Len(); dist > best {
					best, target = dist, wp
				}
			}
			if best < 0 {
				t.Fatal("the pose moved no vertex outside the rest bounds")
			}
			// Step slightly back toward the rest center so the ray meets the surface, not a lone vertex.
			target = target.Add(c.Sub(target).Scale(0.02))
			dir := target.Sub(c).Norm()
			ray := math3d.Ray{Origin: target.Add(dir.Scale(5)), Dir: dir.Scale(-1)}
			hit, ok := scene.RaycastFirst(ray, scene3d.LayerAll)
			if !ok || hit.Node != d.Node {
				t.Fatalf("RaycastFirst at the posed limb = (%+v, %v), want a hit on the skinned node", hit, ok)
			}
			if restWorld.Contains(hit.Point) {
				t.Fatalf("hit %v lies in the rest bounds %+v, want the posed limb", hit.Point, restWorld)
			}
		})
	}
}
