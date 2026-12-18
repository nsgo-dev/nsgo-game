package scenemodel

import (
	"errors"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// subdivideBowlYAML is the CSG bowl of issue #3208 with two materials and a collider; levels replaces LEVELS.
const subdivideBowlYAML = `version: 4
layers:
  - name: world
    objects:
      - id: bowl
        csg: {op: union, collision: true}
        children:
          - id: outer
            csg: {shape: box, size: [1, 1, 1]}
            material: materials/a.material.yaml
          - id: inner
            csg: {shape: box, size: [0.8, 0.8, 0.8], op: subtract}
            material: materials/b.material.yaml
            y: 0.2
`

func subdivideAssets() *Assets {
	return NewAssets(fstest.MapFS{
		"materials/a.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: A\nbaseColor: '#ff0000'\n")},
		"materials/b.material.yaml": &fstest.MapFile{Data: []byte("type: material\nversion: 1\nname: B\nbaseColor: '#0000ff'\n")},
	})
}

// parseSubdivideScene parses src and sets the first object's subdivide levels (0 for none).
func parseSubdivideScene(t *testing.T, src string, levels int) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if levels > 0 {
		doc.Layers[0].Objects[0].Subdivide = &sceneformat.SubdivideDoc{Levels: levels}
		if err := sceneformat.Validate(doc); err != nil {
			t.Fatal(err)
		}
	}
	return doc
}

func partTriangles(d *Drawable) int {
	n := 0
	for _, p := range d.Parts {
		n += len(p.Mesh.Indices) / 3
	}
	return n
}

func TestSubdividePrimitiveShapeCacheByLevels(t *testing.T) {
	doc := parseSubdivideScene(t, `version: 4
layers:
  - name: world
    objects:
      - {id: plain, mesh: box}
      - {id: smooth, mesh: box, subdivide: {levels: 2}}
      - {id: smooth2, mesh: box, subdivide: {levels: 2}}
      - {id: smoother, mesh: box, subdivide: {levels: 3}}
`, 0)
	built, err := Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(built.Drawables) != 4 {
		t.Fatalf("drawables = %d, want 4", len(built.Drawables))
	}
	tris := make([]int, 4)
	ids := make([]uint32, 4)
	for i, d := range built.Drawables {
		tris[i] = partTriangles(d)
		ids[i] = d.Parts[0].MeshID
	}
	if want := []int{12, 12 * 16, 12 * 16, 12 * 64}; !slices.Equal(tris, want) {
		t.Fatalf("triangles = %v, want %v", tris, want)
	}
	if ids[1] != ids[2] {
		t.Errorf("same primitive and levels got mesh IDs %d and %d, want one shared mesh", ids[1], ids[2])
	}
	if ids[0] == ids[1] || ids[1] == ids[3] || ids[0] == ids[3] {
		t.Errorf("mesh IDs %v: different levels must not share a mesh", ids)
	}
}

func TestSubdivideCSGCacheMaterialsColliderAndBake(t *testing.T) {
	ClearCSGCache()
	build := func(levels int) *Built {
		t.Helper()
		built, err := Build(parseSubdivideScene(t, subdivideBowlYAML, levels), scene3d.NewNode("root"), subdivideAssets())
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	plain := build(0)
	smooth := build(2)
	if _, misses := csgCacheStats(); misses != 2 {
		t.Fatalf("misses = %d after building levels 0 and 2, want 2 (levels must change the cache key)", misses)
	}
	build(2)
	if hits, misses := csgCacheStats(); hits != 1 || misses != 2 {
		t.Fatalf("hits/misses = %d/%d after rebuilding levels 2, want 1/2", hits, misses)
	}

	pd, sd := plain.Drawables[0], smooth.Drawables[0]
	if got, want := partTriangles(sd), partTriangles(pd)*16; got != want {
		t.Fatalf("subdivided triangles = %d, want %d", got, want)
	}
	if len(sd.Parts) != len(pd.Parts) {
		t.Fatalf("subdivided parts = %d, want %d", len(sd.Parts), len(pd.Parts))
	}
	for i := range pd.Parts {
		if sd.Parts[i].Material.BaseColor != pd.Parts[i].Material.BaseColor {
			t.Errorf("part %d material %v, want %v as without subdivide", i, sd.Parts[i].Material.BaseColor, pd.Parts[i].Material.BaseColor)
		}
	}
	if got, want := len(smooth.CSGColliders["bowl"].Triangles), len(plain.CSGColliders["bowl"].Triangles); got != want {
		t.Errorf("collider triangles = %d with subdivide, want %d as without", got, want)
	}

	_, plainTris, err := BakeCSG(parseSubdivideScene(t, subdivideBowlYAML, 0), "bowl", subdivideAssets())
	if err != nil {
		t.Fatal(err)
	}
	glb, smoothTris, err := BakeCSG(parseSubdivideScene(t, subdivideBowlYAML, 2), "bowl", subdivideAssets())
	if err != nil {
		t.Fatal(err)
	}
	if len(glb) == 0 || smoothTris != plainTris*16 {
		t.Fatalf("BakeCSG triangles = %d, want %d", smoothTris, plainTris*16)
	}
}

func TestSubdivideCSGTriangleCapIsFieldError(t *testing.T) {
	ClearCSGCache()
	doc := parseSubdivideScene(t, `version: 4
layers:
  - name: world
    objects:
      - id: ring
        csg: {shape: torus, radius: 1, tubeRadius: 0.25, segments: 128, rings: 64}
`, 3)
	_, err := Build(doc, scene3d.NewNode("root"), nil)
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) || !errors.Is(err, render3d.ErrSubdivideTooLarge) {
		t.Fatalf("err = %v, want a FieldError wrapping ErrSubdivideTooLarge", err)
	}
	if want := []string{"layers", "0", "objects", "0", "subdivide"}; !slices.Equal(fe.Path, want) {
		t.Fatalf("path = %v, want %v", fe.Path, want)
	}
}
