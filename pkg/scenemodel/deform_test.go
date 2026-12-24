package scenemodel_test

import (
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// deformReproYAML is the scene from #3209, with a camera and a sun: a twisted column, a bent pipe and a tapered, twisted CSG spire.
const deformReproYAML = `version: 4
name: Deforms
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: sun
        rotX: -0.9
        rotY: 0.5
        light:
          kind: directional
          shadows: true
      - id: cam
        "y": 2.5
        posZ: 6
        rotX: -0.3
        camera:
          current: true
      - id: column
        x: -2
        "y": 1.5
        scaleX: 0.6
        scaleY: 3
        scaleZ: 0.6
        mesh: box
        deform:
          - {kind: twist, axis: "y", angle: 90, slices: 32}
      - id: pipe
        "y": 1
        scaleX: 0.4
        scaleY: 2
        scaleZ: 0.4
        mesh: cylinder
        deform:
          - {kind: bend, axis: "y", angle: 90, slices: 32}
      - id: spire
        x: 2
        "y": 1.5
        csg: {shape: box, size: [1, 3, 1]}
        deform:
          - {kind: taper, axis: "y", factor: -0.8}
          - {kind: twist, axis: "y", angle: 45}
`

func buildDeformScene(t *testing.T, src string, opts scenemodel.BuildOptions) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(nil), opts)
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	return built
}

func drawableOf(t *testing.T, b *scenemodel.Built, id string) *scenemodel.Drawable {
	t.Helper()
	for _, d := range b.Drawables {
		if d.Object == id {
			return d
		}
	}
	t.Fatalf("no drawable for %q", id)
	return nil
}

// TestDeformKeepsSharedGeometry builds a deformed box before an undeformed one and a deformed CSG box before an identical undeformed one: the undeformed objects keep the shared primitive and CSG geometry and its MeshID, the deformed ones get their own.
func TestDeformKeepsSharedGeometry(t *testing.T) {
	scenemodel.ClearCSGCache()
	built := buildDeformScene(t, `version: 4
layers:
  - name: l
    objects:
      - id: bent
        mesh: box
        deform: [{kind: bend, angle: 90}]
      - id: plain
        mesh: box
      - id: plain2
        mesh: box
      - id: bent-csg
        csg: {shape: box, size: [1, 2, 1]}
        deform: [{kind: taper, factor: -1}]
      - id: plain-csg
        csg: {shape: box, size: [1, 2, 1]}
`, scenemodel.BuildOptions{})
	box, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	bent, plain, plain2 := drawableOf(t, built, "bent").Parts[0], drawableOf(t, built, "plain").Parts[0], drawableOf(t, built, "plain2").Parts[0]
	if !slices.Equal(plain.Mesh.Positions, box.Positions) {
		t.Fatal("the undeformed box does not draw the box primitive")
	}
	if plain.MeshID != plain2.MeshID || bent.MeshID == plain.MeshID {
		t.Fatalf("MeshIDs bent %d, plain %d, plain2 %d; want the plain boxes to share one the bent box does not", bent.MeshID, plain.MeshID, plain2.MeshID)
	}
	if slices.Equal(bent.Mesh.Positions, box.Positions) {
		t.Fatal("the bent box is not deformed")
	}
	bentCSG, plainCSG := drawableOf(t, built, "bent-csg").Parts[0], drawableOf(t, built, "plain-csg").Parts[0]
	if bentCSG.MeshID == plainCSG.MeshID {
		t.Fatal("the tapered CSG box shares the MeshID of the plain one")
	}
	if b := plainCSG.Mesh.Bounds(); !b.Max.ApproxEqual(math3d.Vec3{X: 0.5, Y: 1, Z: 0.5}, 1e-5) {
		t.Fatalf("plain CSG box bounds %v, want the untapered box (the CSG cache entry was changed)", b)
	}
	if built.Meshes <= int(bentCSG.MeshID) || built.Meshes <= int(bent.MeshID) {
		t.Fatalf("Built.Meshes %d does not cover the deformed MeshIDs %d and %d", built.Meshes, bent.MeshID, bentCSG.MeshID)
	}
}

// TestDeformReachesBoundsPickingAndOccluders checks the node's LocalBounds, the pick collider triangles and a model occluder all come from the deformed mesh.
func TestDeformReachesBoundsPickingAndOccluders(t *testing.T) {
	built := buildDeformScene(t, `version: 4
layers:
  - name: l
    objects:
      - id: pipe
        mesh: cylinder
        occluder: {mode: model}
        deform: [{kind: bend, angle: 90, slices: 8}]
`, scenemodel.BuildOptions{PickColliders: true})
	d := drawableOf(t, built, "pipe")
	mesh := d.Parts[0].Mesh
	if got, want := d.Node.LocalBounds, mesh.Bounds(); got != want {
		t.Fatalf("LocalBounds %v, want the deformed mesh's %v", got, want)
	}
	if !(d.Node.LocalBounds.Max.X >= 0.6) {
		t.Fatalf("LocalBounds %v do not reach the bent pipe's end", d.Node.LocalBounds)
	}
	mc, ok := d.Node.Collider.(*scene3d.MeshCollider)
	if !ok {
		t.Fatalf("collider %T, want *scene3d.MeshCollider", d.Node.Collider)
	}
	if len(mc.Triangles) != len(mesh.Indices) || mc.Triangles[0] != mesh.Positions[mesh.Indices[0]] {
		t.Fatal("pick collider triangles are not the deformed mesh's")
	}
	if len(built.Occluders) != 1 || built.Occluders[0].LocalBounds != mesh.Bounds() {
		t.Fatalf("occluders %+v, want one with the deformed mesh's bounds", built.Occluders)
	}
}

// TestDeformGolden renders the #3209 scene and compares it with testdata/golden/deform.png: a twisted column, a bent pipe and a tapered, twisted spire, smoothly shaded. UPDATE_GOLDEN=1 rewrites the reference.
func TestDeformGolden(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(deformReproYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	img, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: 320, Height: 200})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	assertReference(t, gametest.GoldenPath("", "deform"), img)
}

func TestDeformParityWithPublicRender3DModifiers(t *testing.T) {
	built := buildDeformScene(t, `version: 4
layers:
  - name: l
    objects:
      - id: twisted
        mesh: box
        deform: [{kind: twist, axis: "y", angle: 90, slices: 8}]
      - id: bent
        mesh: cylinder
        deform: [{kind: bend, axis: "y", angle: 90, slices: 16}]
      - id: tapered
        mesh: box
        deform: [{kind: taper, axis: "y", factor: -0.5, slices: 4}]
`, scenemodel.BuildOptions{})

	box, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	cyl, err := scenemodel.PrimitiveMesh(sceneformat.MeshCylinder)
	if err != nil {
		t.Fatal(err)
	}

	wantTwist, err := render3d.TwistMesh(box, render3d.TwistOptions{
		Axis:   render3d.DeformAxisY,
		Angle:  float32(90 * math.Pi / 180),
		Slices: 8,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotTwist := drawableOf(t, built, "twisted").Parts[0].Mesh
	if !slices.Equal(gotTwist.Positions, wantTwist.Positions) || !slices.Equal(gotTwist.Normals, wantTwist.Normals) {
		t.Fatal("scenemodel twist output differs from render3d.TwistMesh")
	}

	wantBend, err := render3d.BendMesh(cyl, render3d.BendOptions{
		Axis:   render3d.DeformAxisY,
		Angle:  float32(90 * math.Pi / 180),
		Slices: 16,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotBend := drawableOf(t, built, "bent").Parts[0].Mesh
	if !slices.Equal(gotBend.Positions, wantBend.Positions) || !slices.Equal(gotBend.Normals, wantBend.Normals) {
		t.Fatal("scenemodel bend output differs from render3d.BendMesh")
	}

	wantTaper, err := render3d.TaperMesh(box, render3d.TaperOptions{
		Axis:   render3d.DeformAxisY,
		Factor: -0.5,
		Slices: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	gotTaper := drawableOf(t, built, "tapered").Parts[0].Mesh
	if !slices.Equal(gotTaper.Positions, wantTaper.Positions) || !slices.Equal(gotTaper.Normals, wantTaper.Normals) {
		t.Fatal("scenemodel taper output differs from render3d.TaperMesh")
	}
}
