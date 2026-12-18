package scenemodel_test

import (
	"fmt"
	"math"
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// arrayReproYAML is #3204's repro: a row of 9 boxes one unit apart and a ring of 12 half-size spheres turned about a pivot 4 units behind the first.
const arrayReproYAML = `version: 4
name: ArrayDemo
layers:
  - name: level
    objects:
      - id: cam
        "y": 4
        posZ: 9
        rotX: -0.4
        camera: { current: true }
      - id: sun
        rotX: -0.9
        rotY: 0.5
        light: { kind: directional }
      - id: floor
        scaleX: 12
        scaleZ: 12
        mesh: plane
      - id: posts
        x: -4
        "y": 0.5
        posZ: 1
        mesh: box
        castShadow: "off"
        layers: 4
        array: { count: 9, offset: [1, 0, 0] }
      - id: ring
        "y": 0.25
        posZ: -1
        scaleX: 0.5
        scaleY: 0.5
        scaleZ: 0.5
        mesh: sphere
        array: { count: 12, rotate: [0, 0.5235988, 0], pivot: [0, 0, -4] }
`

func buildArrayScene(t *testing.T, src string) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(os.DirFS(projectDir)))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// arrayCopies returns the copy nodes of object id in order, failing unless there are exactly n of them named "<id>_array_<i>".
func arrayCopies(t *testing.T, built *scenemodel.Built, id string, n int) []*scene3d.Node {
	t.Helper()
	copies := built.Objects[id].Children()
	if len(copies) != n {
		t.Fatalf("%s has %d child nodes, want %d copies", id, len(copies), n)
	}
	for i, c := range copies {
		if want := fmt.Sprintf("%s_array_%d", id, i); c.Name != want {
			t.Fatalf("%s child %d is %q, want %q", id, i, c.Name, want)
		}
	}
	return copies
}

func TestBuildArrayRepro(t *testing.T) {
	built := buildArrayScene(t, arrayReproYAML)
	posts := arrayCopies(t, built, "posts", 9)
	ring := arrayCopies(t, built, "ring", 12)

	for i, c := range posts {
		want := math3d.Vec3{X: -4 + float32(i), Y: 0.5, Z: 1}
		if got := c.WorldTransform().Pos; !got.ApproxEqual(want, 1e-5) {
			t.Errorf("posts copy %d at %v, want %v", i, got, want)
		}
	}
	// Copy i of the ring turns i·30° about Y around the pivot (0, 0, -4), so its center sits at pivot + Ry(i·30°)·(0, 0, 4), halved by the object's scale.
	for i, c := range ring {
		a := float64(i) * 0.5235988
		local := math3d.Vec3{X: float32(4 * math.Sin(a)), Z: float32(-4 + 4*math.Cos(a))}
		want := math3d.Vec3{X: 0.5 * local.X, Y: 0.25, Z: -1 + 0.5*local.Z}
		got := c.WorldTransform()
		if !got.Pos.ApproxEqual(want, 1e-5) {
			t.Errorf("ring copy %d at %v, want %v", i, got.Pos, want)
		}
		wantRot := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, float32(a))
		if !got.Rot.ApproxEqual(wantRot, 1e-5) && !got.Rot.ApproxEqual(math3d.Quat{X: -wantRot.X, Y: -wantRot.Y, Z: -wantRot.Z, W: -wantRot.W}, 1e-5) {
			t.Errorf("ring copy %d rotation %v, want %v", i, got.Rot, wantRot)
		}
	}

	type ids struct{ mesh, material uint32 }
	seen := map[string]map[ids]int{}
	for _, d := range built.Drawables {
		if d.Object != "posts" && d.Object != "ring" {
			continue
		}
		if seen[d.Object] == nil {
			seen[d.Object] = map[ids]int{}
		}
		seen[d.Object][ids{d.Parts[0].MeshID, d.Parts[0].MaterialID}]++
		if d.Node.Parent() != built.Objects[d.Object] {
			t.Errorf("%s drawable on %q, want a copy node of the object", d.Object, d.Node.Name)
		}
		if d.Object == "posts" && (d.Shadow != render3d.ShadowOff || d.Node.Layer != 4) {
			t.Errorf("posts copy %q shadow %v layer %d, want off and 4", d.Node.Name, d.Shadow, d.Node.Layer)
		}
	}
	for id, n := range map[string]int{"posts": 9, "ring": 12} {
		if len(seen[id]) != 1 {
			t.Errorf("%s copies use mesh and material IDs %v, want one shared pair", id, seen[id])
		}
		for _, c := range seen[id] {
			if c != n {
				t.Errorf("%s has %d drawables, want %d", id, c, n)
			}
		}
	}
}

func TestBuildArrayCountOneMatchesNoArray(t *testing.T) {
	const head = "version: 4\nname: A\nlayers:\n  - name: l\n    objects:\n      - id: box\n        x: 2\n        rotY: 0.3\n        mesh: box\n"
	plain := buildArrayScene(t, head)
	one := buildArrayScene(t, head+"        array: {count: 1, offset: [5, 0, 0]}\n")
	if len(plain.Drawables) != 1 || len(one.Drawables) != 1 {
		t.Fatalf("drawables = %d and %d, want 1 each", len(plain.Drawables), len(one.Drawables))
	}
	a, b := plain.Drawables[0], one.Drawables[0]
	if a.Node.Name != b.Node.Name || len(b.Node.Children()) != 0 || a.Parts[0].MeshID != b.Parts[0].MeshID || !a.Node.WorldMatrix().ApproxEqual(b.Node.WorldMatrix(), 1e-6) {
		t.Fatalf("count 1 drew %q at %v, want %q at %v as without array", b.Node.Name, b.Node.WorldMatrix(), a.Node.Name, a.Node.WorldMatrix())
	}
}

func TestBuildArrayRepeatsModels(t *testing.T) {
	built := buildArrayScene(t, `version: 4
name: A
layers:
  - name: l
    objects:
      - id: crates
        model: models/crate.glb
        array: {count: 3, offset: [2, 0, 0]}
      - id: lids
        posZ: 3
        model: models/crate.glb
        modelNode: Lid
        array: {count: 2, offset: [0, 0, 1]}
`)
	for i, c := range arrayCopies(t, built, "crates", 3) {
		kids := c.Children()
		if len(kids) != 1 || kids[0].Name != "Crate" || len(kids[0].Children()) != 1 || kids[0].Children()[0].Name != "Lid" {
			t.Fatalf("crates copy %d holds %v, want the model's Crate node with its Lid", i, kids)
		}
		if got, want := kids[0].WorldTransform().Pos, (math3d.Vec3{X: 2 * float32(i)}); !got.ApproxEqual(want, 1e-6) {
			t.Errorf("crates copy %d Crate at %v, want %v", i, got, want)
		}
	}
	for i, c := range arrayCopies(t, built, "lids", 2) {
		d, ok := scene3d.AttachmentAs[*scenemodel.Drawable](c, scenemodel.AttachmentKey)
		if !ok || d.Object != "lids" || len(c.Children()) != 0 {
			t.Fatalf("lids copy %d: drawable %v, %v; want the Lid mesh on the copy node", i, d, ok)
		}
		if got, want := c.WorldTransform().Pos, (math3d.Vec3{Z: 3 + float32(i)}); !got.ApproxEqual(want, 1e-6) {
			t.Errorf("lids copy %d at %v, want %v", i, got, want)
		}
	}
	if got := len(built.Drawables); got != 3*2+2 {
		t.Errorf("drawables = %d, want 8 (3 crates and 3 lids, 2 lids)", got)
	}
}

func TestBuildArrayTurnsWithItsObject(t *testing.T) {
	built := buildArrayScene(t, "version: 4\nname: A\nlayers:\n  - name: l\n    objects:\n      - id: row\n        x: 1\n        rotY: 1.5707964\n        mesh: box\n        array: {count: 3, offset: [1, 0, 0]}\n")
	copies := arrayCopies(t, built, "row", 3)
	// rotY of 90° turns +X onto -Z, so the row runs from the object's origin along -Z.
	for i, c := range copies {
		if got, want := c.WorldTransform().Pos, (math3d.Vec3{X: 1, Z: -float32(i)}); !got.ApproxEqual(want, 1e-5) {
			t.Errorf("copy %d at %v, want %v", i, got, want)
		}
	}
	built.Objects["row"].SetRotation(math3d.QuatIdentity())
	for i, c := range copies {
		if got, want := c.WorldTransform().Pos, (math3d.Vec3{X: 1 + float32(i)}); !got.ApproxEqual(want, 1e-5) {
			t.Errorf("after turning the object back, copy %d at %v, want %v", i, got, want)
		}
	}
}

// TestArrayReproGoldenRender draws #3204's repro and compares it with testdata/golden/array_repro.png: a straight row of 9 boxes in front of an evenly spaced ring of 12 spheres. UPDATE_GOLDEN=1 rewrites the reference.
func TestArrayReproGoldenRender(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(arrayReproYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	img, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: 320, Height: 200})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	assertReference(t, gametest.GoldenPath("", "array_repro"), img)
}
