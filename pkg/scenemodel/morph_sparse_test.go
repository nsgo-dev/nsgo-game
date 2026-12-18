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

// buildSparseMorphScene builds a sphere with mesh in place of its geometry when mesh has vertices, and gives it three targets: "blink" moves the vertices near the top, with normal deltas, "inflate" moves every vertex, and "rest" moves none. It returns the targets it set.
func buildSparseMorphScene(t *testing.T, mesh render3d.Mesh) (*scenemodel.Built, []scenemodel.MorphTarget) {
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
	m := d.Parts[0].Mesh
	n := len(m.Positions)
	blink := scenemodel.MorphTarget{Name: "blink", Positions: make([]math3d.Vec3, n), Normals: make([]math3d.Vec3, n)}
	inflate := scenemodel.MorphTarget{Name: "inflate", Positions: make([]math3d.Vec3, n)}
	top := m.Bounds().Max.Y
	for i, p := range m.Positions {
		if p.Y > 0.99*top {
			blink.Positions[i] = math3d.Vec3{Y: -0.25, Z: 0.125}
			blink.Normals[i] = math3d.Vec3{Z: 0.5}
		}
		inflate.Positions[i] = p.Scale(0.1)
	}
	targets := []scenemodel.MorphTarget{blink, inflate, {Name: "rest", Positions: make([]math3d.Vec3, n)}}
	if err := d.SetMorphTargets(0, targets); err != nil {
		t.Fatal(err)
	}
	return built, targets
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

// TestExportGLBSparseMorphTargets checks a target moving few vertices is written as a sparse accessor without a bufferView, one moving every vertex stays dense, one moving none has neither, and re-importing reproduces every delta exactly, with 16-bit indices on a small mesh and 32-bit ones past 65535 vertices (#3886).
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
			moved := 0
			for _, d := range targets[0].Positions {
				if d != (math3d.Vec3{}) {
					moved++
				}
			}
			if moved == 0 || 10*moved >= n {
				t.Fatalf("blink moves %d of %d vertices, want under 10%%", moved, n)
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
			if len(pt) != 3 {
				t.Fatalf("%d targets, want 3", len(pt))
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
