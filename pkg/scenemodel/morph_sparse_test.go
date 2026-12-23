package scenemodel_test

import (
	"encoding/binary"
	"encoding/json"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const sparseMorphSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: head
        mesh: sphere
`

// buildMorphTargetScene builds a sphere with mesh in place of its geometry when mesh has vertices, and gives its part the targets made from its final mesh. It returns those targets.
func buildMorphTargetScene(t *testing.T, mesh render3d.Mesh, makeTargets func(render3d.Mesh) []scenemodel.MorphTarget) (*scenemodel.Built, []scenemodel.MorphTarget) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sparseMorphSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
		t.Fatal("want one sphere part")
	}
	d := built.Drawables[0]
	if len(mesh.Positions) > 0 {
		d.Parts[0].Mesh = mesh
	}
	targets := makeTargets(d.Parts[0].Mesh)
	if err := d.SetMorphTargets(0, targets); err != nil {
		t.Fatal(err)
	}
	return built, targets
}

// buildSparseMorphScene builds a sphere with mesh in place of its geometry when mesh has vertices, and gives it five targets: "blink" moves the vertices near the top, with normal deltas, "inflate" moves every vertex, "rest" moves none, "smear" moves 7 of every 10 vertices and "bulge" 9 of every 10. It returns the targets it set.
func buildSparseMorphScene(t *testing.T, mesh render3d.Mesh) (*scenemodel.Built, []scenemodel.MorphTarget) {
	t.Helper()
	return buildMorphTargetScene(t, mesh, func(m render3d.Mesh) []scenemodel.MorphTarget {
		n := len(m.Positions)
		blink := scenemodel.MorphTarget{Name: "blink", Positions: make([]math3d.Vec3, n), Normals: make([]math3d.Vec3, n)}
		inflate := scenemodel.MorphTarget{Name: "inflate", Positions: make([]math3d.Vec3, n)}
		smear := scenemodel.MorphTarget{Name: "smear", Positions: make([]math3d.Vec3, n)}
		bulge := scenemodel.MorphTarget{Name: "bulge", Positions: make([]math3d.Vec3, n)}
		top := m.Bounds().Max.Y
		for i, p := range m.Positions {
			if p.Y > 0.99*top {
				blink.Positions[i] = math3d.Vec3{Y: -0.25, Z: 0.125}
				blink.Normals[i] = math3d.Vec3{Z: 0.5}
			}
			inflate.Positions[i] = p.Scale(0.1)
			if i%10 < 7 {
				smear.Positions[i] = math3d.Vec3{X: 0.375, Y: -0.0625}
			}
			if i%10 < 9 {
				bulge.Positions[i] = math3d.Vec3{Z: 0.25}
			}
		}
		return []scenemodel.MorphTarget{blink, inflate, {Name: "rest", Positions: make([]math3d.Vec3, n)}, smear, bulge}
	})
}

// movedCount is the number of non-zero deltas in ds.
func movedCount(ds []math3d.Vec3) int {
	moved := 0
	for _, d := range ds {
		if d != (math3d.Vec3{}) {
			moved++
		}
	}
	return moved
}

type sparseTestAccessor struct {
	BufferView *int `json:"bufferView"`
	Count      int  `json:"count"`
	Sparse     *struct {
		Count   int `json:"count"`
		Indices struct {
			BufferView    int `json:"bufferView"`
			ComponentType int `json:"componentType"`
		} `json:"indices"`
		Values struct {
			BufferView int `json:"bufferView"`
		} `json:"values"`
	} `json:"sparse"`
}

// TestExportGLBSparseMorphTargets checks a target moving few vertices is written as a sparse accessor without a bufferView, one moving every vertex stays dense, one moving none has neither, one moving 70% is sparse and smaller than the dense form, one moving 90% stays dense, and re-importing reproduces every delta exactly, with 16-bit indices on a small mesh and 32-bit ones past 65535 vertices (#3886, #4110).
func TestExportGLBSparseMorphTargets(t *testing.T) {
	big := render3d.Mesh{}
	for i := range 70002 {
		x := float32(i%3) - 1
		y := float32(i/3) / 23334
		big.Positions = append(big.Positions, math3d.Vec3{X: x, Y: y})
		big.Normals = append(big.Normals, math3d.Vec3{Z: 1})
		big.Indices = append(big.Indices, uint32(i))
	}
	for name, c := range map[string]struct {
		mesh    render3d.Mesh
		idxType gltf.ComponentType
	}{
		"sphere": {render3d.Mesh{}, gltf.ComponentUnsignedShort},
		"big":    {big, gltf.ComponentUnsignedInt},
	} {
		t.Run(name, func(t *testing.T) {
			built, targets := buildSparseMorphScene(t, c.mesh)
			data := exportBytes(t, built, scenemodel.ExportOptions{})
			n := len(targets[0].Positions)
			moved := movedCount(targets[0].Positions)
			if moved == 0 || 10*moved >= n {
				t.Fatalf("blink moves %d of %d vertices, want under 10%%", moved, n)
			}
			smeared, bulged := movedCount(targets[3].Positions), movedCount(targets[4].Positions)
			if 3*smeared < n || 4*smeared >= 3*n || 10*bulged < 9*n-10 {
				t.Fatalf("smear moves %d and bulge %d of %d vertices, want between a third and three quarters, and about 90%%", smeared, bulged, n)
			}

			jsonLen := binary.LittleEndian.Uint32(data[12:16])
			var doc struct {
				Accessors   []sparseTestAccessor `json:"accessors"`
				BufferViews []struct {
					ByteLength int `json:"byteLength"`
				} `json:"bufferViews"`
				Meshes []struct {
					Primitives []struct {
						Targets []map[string]int `json:"targets"`
					} `json:"primitives"`
				} `json:"meshes"`
			}
			if err := json.Unmarshal(data[20:20+jsonLen], &doc); err != nil {
				t.Fatal(err)
			}
			pt := doc.Meshes[0].Primitives[0].Targets
			if len(pt) != 5 {
				t.Fatalf("%d targets, want 5", len(pt))
			}
			for _, attr := range []string{"POSITION", "NORMAL"} {
				a := doc.Accessors[pt[0][attr]]
				if a.BufferView != nil || a.Sparse == nil || a.Sparse.Count != moved || gltf.ComponentType(a.Sparse.Indices.ComponentType) != c.idxType {
					t.Fatalf("blink %s accessor = %+v, want sparse with %d elements and index type %d", attr, a, moved, c.idxType)
				}
			}
			if a := doc.Accessors[pt[1]["POSITION"]]; a.BufferView == nil || a.Sparse != nil {
				t.Fatalf("inflate POSITION accessor = %+v, want dense", a)
			}
			if a := doc.Accessors[pt[2]["POSITION"]]; a.BufferView != nil || a.Sparse != nil {
				t.Fatalf("rest POSITION accessor = %+v, want neither bufferView nor sparse", a)
			}
			idxSize := 2
			if c.idxType == gltf.ComponentUnsignedInt {
				idxSize = 4
			}
			for _, attr := range []string{"POSITION", "NORMAL"} {
				sp := doc.Accessors[pt[0][attr]].Sparse
				if got := doc.BufferViews[sp.Indices.BufferView].ByteLength + doc.BufferViews[sp.Values.BufferView].ByteLength; got != moved*(idxSize+12) {
					t.Fatalf("blink %s takes %d bytes, want %d for %d of %d vertices", attr, got, moved*(idxSize+12), moved, n)
				}
			}
			a := doc.Accessors[pt[3]["POSITION"]]
			if a.BufferView != nil || a.Sparse == nil || a.Sparse.Count != smeared || gltf.ComponentType(a.Sparse.Indices.ComponentType) != c.idxType {
				t.Fatalf("smear POSITION accessor = %+v, want sparse with %d elements and index type %d", a, smeared, c.idxType)
			}
			if got := doc.BufferViews[a.Sparse.Indices.BufferView].ByteLength + doc.BufferViews[a.Sparse.Values.BufferView].ByteLength; got >= 12*n {
				t.Fatalf("smear POSITION takes %d bytes sparse, want under the %d of the dense form", got, 12*n)
			}
			if a := doc.Accessors[pt[4]["POSITION"]]; a.BufferView == nil || a.Sparse != nil {
				t.Fatalf("bulge POSITION accessor = %+v, want dense", a)
			}

			loaded, err := gltf.Load(data, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := loaded.Meshes[0].Primitives[0].Targets
			for ti, want := range targets {
				for v := range n {
					if got[ti].Positions[v] != want.Positions[v] {
						t.Fatalf("%s position delta %d = %v, want %v", want.Name, v, got[ti].Positions[v], want.Positions[v])
					}
					if want.Normals != nil && got[ti].Normals[v] != want.Normals[v] {
						t.Fatalf("%s normal delta %d = %v, want %v", want.Name, v, got[ti].Normals[v], want.Normals[v])
					}
				}
			}
		})
	}
}

// TestExportGLBMorphAccessorFormBreakEven checks the dense or sparse choice at the byte break-even of 16-bit indices: on 7 vertices, 5 moved (72 sparse bytes against 84) is sparse and 6 moved (84 against 84) stays dense; on 6 vertices, 5 moved stays dense because the 10 index bytes pad to 12, making the sparse form 72 bytes like the dense one (#4110).
func TestExportGLBMorphAccessorFormBreakEven(t *testing.T) {
	strip := func(n int) render3d.Mesh {
		var m render3d.Mesh
		for i := range n {
			m.Positions = append(m.Positions, math3d.Vec3{X: float32(i % 2), Y: float32(i / 2)})
			m.Normals = append(m.Normals, math3d.Vec3{Z: 1})
		}
		for i := 0; i+2 < n; i++ {
			m.Indices = append(m.Indices, uint32(i), uint32(i+1), uint32(i+2))
		}
		return m
	}
	for _, c := range []struct {
		vertices, moved int
		sparse          bool
	}{
		{7, 5, true},
		{7, 6, false},
		{6, 4, true},
		{6, 5, false},
	} {
		built, targets := buildMorphTargetScene(t, strip(c.vertices), func(m render3d.Mesh) []scenemodel.MorphTarget {
			d := make([]math3d.Vec3, len(m.Positions))
			for i := range c.moved {
				d[i] = math3d.Vec3{Y: 0.5}
			}
			return []scenemodel.MorphTarget{{Name: "stretch", Positions: d}}
		})
		data := exportBytes(t, built, scenemodel.ExportOptions{})
		jsonLen := binary.LittleEndian.Uint32(data[12:16])
		var doc struct {
			Accessors []sparseTestAccessor `json:"accessors"`
			Meshes    []struct {
				Primitives []struct {
					Targets []map[string]int `json:"targets"`
				} `json:"primitives"`
			} `json:"meshes"`
		}
		if err := json.Unmarshal(data[20:20+jsonLen], &doc); err != nil {
			t.Fatal(err)
		}
		a := doc.Accessors[doc.Meshes[0].Primitives[0].Targets[0]["POSITION"]]
		if c.sparse && (a.BufferView != nil || a.Sparse == nil || a.Sparse.Count != c.moved) {
			t.Fatalf("%d of %d moved: accessor = %+v, want sparse with %d elements", c.moved, c.vertices, a, c.moved)
		}
		if !c.sparse && (a.BufferView == nil || a.Sparse != nil) {
			t.Fatalf("%d of %d moved: accessor = %+v, want dense", c.moved, c.vertices, a)
		}
		loaded, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatal(err)
		}
		for v, want := range targets[0].Positions {
			if got := loaded.Meshes[0].Primitives[0].Targets[0].Positions[v]; got != want {
				t.Fatalf("%d of %d moved: position delta %d = %v, want %v", c.moved, c.vertices, v, got, want)
			}
		}
	}
}

// TestExportGLBSparseMorphTargetShrinksFile checks the whole file, JSON included, is smaller with a sphere target moving 70% of its vertices, which is sparse, than with the same delta on 90% of them, which is dense; both have the same bounds, so under the old one-third cutoff, which wrote both dense, the files were the same size (#4110).
func TestExportGLBSparseMorphTargetShrinksFile(t *testing.T) {
	export := func(every int) []byte {
		built, _ := buildMorphTargetScene(t, render3d.Mesh{}, func(m render3d.Mesh) []scenemodel.MorphTarget {
			d := make([]math3d.Vec3, len(m.Positions))
			for i := range d {
				if i%10 < every {
					d[i] = math3d.Vec3{X: 0.375, Y: -0.0625}
				}
			}
			return []scenemodel.MorphTarget{{Name: "smear", Positions: d}}
		})
		return exportBytes(t, built, scenemodel.ExportOptions{})
	}
	sparse, dense := export(7), export(9)
	if len(sparse) >= len(dense) {
		t.Fatalf("GLB with a 70%% target is %d bytes, want under the %d of a 90%% one", len(sparse), len(dense))
	}
}
