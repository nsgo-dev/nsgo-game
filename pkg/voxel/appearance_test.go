package voxel_test

import (
	"bytes"
	"errors"
	"math"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/voxel"
)

const paletteWorld = "testdata/palette.voxel.yaml"

func readPaletteWorld(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(paletteWorld)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func near(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-4 }

func nearVec3(a, b math3d.Vec3) bool { return near(a.X, b.X) && near(a.Y, b.Y) && near(a.Z, b.Z) }

func TestWorldMaterialsAndColorsRoundTrip(t *testing.T) {
	data := readPaletteWorld(t)
	w, name, err := voxel.LoadYAML(data)
	if err != nil {
		t.Fatal(err)
	}
	want := []voxel.MaterialRef{
		{ID: 0, Path: "palette.materials/0.material.yaml"},
		{ID: 1, Path: "palette.materials/1.material.yaml"},
	}
	got := w.Materials()
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("Materials() = %+v, want %+v", got, want)
	}
	got[0].Path = "changed"
	if w.Materials()[0].Path != want[0].Path {
		t.Fatal("Materials() returned the world's own slice")
	}
	lamp, ok := w.Registry().ByName("lamp")
	if !ok || lamp.Color != "#fff4d0" {
		t.Fatalf("lamp = %+v, %v", lamp, ok)
	}
	saved, err := voxel.SaveYAML(w, name)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(saved, data) {
		t.Fatalf("SaveYAML(LoadYAML) changed the file:\n%s", saved)
	}
}

func TestNewWorldSortsAndValidatesMaterials(t *testing.T) {
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 4, Materials: []voxel.MaterialRef{
		{ID: 2, Path: "b.material.yaml"},
		{ID: 1, Path: "a.material.yml"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if m := w.Materials(); m[0].ID != 1 || m[1].ID != 2 {
		t.Fatalf("Materials() = %+v, want sorted by ID", m)
	}
	for _, bad := range [][]voxel.MaterialRef{
		{{ID: 1, Path: "a.material.yaml"}, {ID: 1, Path: "b.material.yaml"}},
		{{ID: 1, Path: "a.png"}},
		{{ID: 1, Path: "/abs/a.material.yaml"}},
		{{ID: 1, Path: `dir\a.material.yaml`}},
		{{ID: 1, Path: "C:/a.material.yaml"}},
		{{ID: 1, Path: "https://example.com/a.material.yaml"}},
		{{ID: 1, Path: ""}},
	} {
		if _, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 4, Materials: bad}); err == nil {
			t.Errorf("NewWorld(Materials: %+v) succeeded", bad)
		}
	}
}

func TestValidateMaterialsAndColors(t *testing.T) {
	cases := []struct {
		name, yaml, field string
	}{
		{"duplicate material id", `
materials:
  - id: 0
    path: a.material.yaml
  - id: 0
    path: b.material.yaml
palette:
  - id: 1
    name: stone
`, "materials[1].id"},
		{"material path not a material file", `
materials:
  - id: 0
    path: stone.png
palette:
  - id: 1
    name: stone
`, "materials[0].path"},
		{"unlisted materialId", `
materials:
  - id: 0
    path: a.material.yaml
palette:
  - id: 1
    name: stone
  - id: 2
    name: glass
    materialId: 3
`, "palette[1].materialId"},
		{"unparsable color", `
palette:
  - id: 1
    name: stone
    color: notacolor
`, "palette[0].color"},
		{"translucent color", `
palette:
  - id: 1
    name: stone
    color: "#ff000080"
`, "palette[0].color"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte("version: 1\nchunkSize: 4" + tc.yaml)
			_, err := voxel.ParseWith(data, "w.voxel.yaml")
			loaderrtest.ExpectField(t, err, "w.voxel.yaml", data, tc.field)
		})
	}
}

func TestRegistryBlockColors(t *testing.T) {
	reg := voxel.NewRegistry()
	red := reg.MustRegister(voxel.BlockDef{Name: "red", Color: "#ff0000"})
	plain := reg.MustRegister(voxel.BlockDef{Name: "plain"})
	blue := reg.MustRegister(voxel.BlockDef{Name: "blue", Color: "rgb(0, 0, 255)"})
	if got := reg.Color(red); !nearVec3(got, math3d.Vec3{X: 1}) {
		t.Errorf("Color(red) = %v, want linear (1, 0, 0)", got)
	}
	// sRGB #808080 is about 0.2158 in linear light.
	grey := reg.MustRegister(voxel.BlockDef{Name: "grey", Color: "#808080"})
	if got := reg.Color(grey); !near(got.X, 0.2158605) || got.X != got.Y || got.Y != got.Z {
		t.Errorf("Color(grey) = %v, want linear 0.2159 grey", got)
	}
	white := math3d.Vec3{X: 1, Y: 1, Z: 1}
	if got := reg.Color(blue); !nearVec3(got, math3d.Vec3{Z: 1}) {
		t.Errorf("Color(blue) = %v, want linear (0, 0, 1)", got)
	}
	if reg.Color(plain) != white || reg.Color(999) != white || reg.Color(voxel.Air) != white {
		t.Error("blocks without colors must be white")
	}
	for _, bad := range []voxel.BlockDef{
		{Name: "a", Color: "nope"},
		{Name: "b", Color: "rgba(255, 0, 0, 0.5)"},
		{Name: "c", Color: "#ff000000"},
	} {
		if _, err := reg.Register(bad); !errors.Is(err, voxel.ErrInvalidBlock) {
			t.Errorf("Register(%+v) = %v, want ErrInvalidBlock", bad, err)
		}
	}
	if clone := reg.Clone(); clone.Color(red) != reg.Color(red) || clone.Color(blue) != reg.Color(blue) {
		t.Error("Clone dropped block colors")
	}
}

func TestLoadFSResolvesMaterialFiles(t *testing.T) {
	data := readPaletteWorld(t)
	fsys := fstest.MapFS{
		"levels/palette.voxel.yaml":                {Data: data},
		"levels/palette.materials/0.material.yaml": {Data: []byte("type: material\nversion: 1\n")},
		"levels/palette.materials/1.material.yaml": {Data: []byte("type: material\nversion: 1\n")},
	}
	w, doc, err := voxel.LoadFS(fsys, "levels/palette.voxel.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Name != "palette" || len(w.Materials()) != 2 {
		t.Fatalf("LoadFS = %q with %d materials", doc.Name, len(w.Materials()))
	}
	if got := voxel.ResolveMaterialPath("levels/palette.voxel.yaml", w.Materials()[1].Path); got != "levels/palette.materials/1.material.yaml" {
		t.Errorf("ResolveMaterialPath = %q", got)
	}
	if got := voxel.ResolveMaterialPath("levels/palette.voxel.yaml", "../shared/stone.material.yaml"); got != "shared/stone.material.yaml" {
		t.Errorf("ResolveMaterialPath(..) = %q", got)
	}

	delete(fsys, "levels/palette.materials/1.material.yaml")
	_, _, err = voxel.LoadFS(fsys, "levels/palette.voxel.yaml")
	le := loaderrtest.ExpectField(t, err, "levels/palette.voxel.yaml", data, "materials[1].path")
	if !strings.Contains(le.Problem, "does not exist") {
		t.Errorf("Problem = %q, want it to say the file does not exist", le.Problem)
	}
}

// coloredWorld builds a 4x1x1 row of blocks: two red and two green blocks sharing material 7.
func coloredWorld(t *testing.T, redColor, greenColor string) *voxel.World {
	t.Helper()
	reg := voxel.NewRegistry()
	red := reg.MustRegister(voxel.BlockDef{Name: "red", MaterialID: 7, Color: redColor})
	green := reg.MustRegister(voxel.BlockDef{Name: "green", MaterialID: 7, Color: greenColor})
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	w.SetBlock(voxel.BlockCoord{X: 0}, red)
	w.SetBlock(voxel.BlockCoord{X: 1}, red)
	w.SetBlock(voxel.BlockCoord{X: 2}, green)
	w.SetBlock(voxel.BlockCoord{X: 3}, green)
	return w
}

func TestBlockColorsShareOneSubMesh(t *testing.T) {
	for _, opts := range []voxel.MeshOptions{
		{},
		{AmbientOcclusion: true},
		{Lighting: true, SmoothLighting: true, AmbientOcclusion: true},
	} {
		w := coloredWorld(t, "#ff0000", "#00ff00")
		cm := w.MeshChunk(voxel.ChunkCoord{}, opts)
		if len(cm.SubMeshes) != 1 || cm.SubMeshes[0].MaterialID != 7 {
			t.Fatalf("%+v: SubMeshes = %+v, want one for material 7", opts, cm.SubMeshes)
		}
		if len(cm.Colors) != len(cm.Mesh.Positions) {
			t.Fatalf("%+v: %d colors for %d vertices", opts, len(cm.Colors), len(cm.Mesh.Positions))
		}
		var reds, greens int
		for i, c := range cm.Colors {
			switch {
			case c.X == 0 && c.Y == 0 && c.Z == 0:
				// The bottom faces lie in the shadow of the blocks, where Lighting leaves them black.
			case c.X > 0 && c.Y == 0 && c.Z == 0:
				reds++
				if p := cm.Mesh.Positions[i]; !(p.X <= 2) {
					t.Errorf("%+v: red vertex at %v inside the green blocks", opts, p)
				}
			case c.Y > 0 && c.X == 0 && c.Z == 0:
				greens++
				if p := cm.Mesh.Positions[i]; !(p.X >= 2) {
					t.Errorf("%+v: green vertex at %v inside the red blocks", opts, p)
				}
			default:
				t.Errorf("%+v: vertex color %v is neither red nor green", opts, c)
			}
			if c.W != 1 {
				t.Errorf("%+v: vertex alpha %v, want 1", opts, c.W)
			}
		}
		if reds == 0 || greens == 0 {
			t.Errorf("%+v: %d red and %d green vertices, want both", opts, reds, greens)
		}
		if got := cm.VertexColors(); &got[0] != &cm.Colors[0] {
			t.Errorf("%+v: VertexColors did not return Colors", opts)
		}
	}
}

func TestBlockColorsKeepGeometryAndUncoloredWorldsUnchanged(t *testing.T) {
	for _, opts := range []voxel.MeshOptions{
		{},
		{AmbientOcclusion: true},
		{Lighting: true},
		{Lighting: true, SmoothLighting: true, AmbientOcclusion: true},
	} {
		plain := coloredWorld(t, "", "").MeshChunk(voxel.ChunkCoord{}, opts)
		colored := coloredWorld(t, "#ff8000", "#0080ff").MeshChunk(voxel.ChunkCoord{}, opts)
		if !equalVec3s(plain.Mesh.Positions, colored.Mesh.Positions) || !equalU32s(plain.Mesh.Indices, colored.Mesh.Indices) {
			t.Errorf("%+v: block colors changed the geometry", opts)
		}
		// A world without block colors only has Colors when Lighting asks for them, as before colors existed.
		if (plain.Colors != nil) != opts.Lighting {
			t.Errorf("%+v: uncolored world Colors = %d entries", opts, len(plain.Colors))
		}
		if !opts.Lighting && opts.AmbientOcclusion {
			// The colored mesh's vertices are the AO grey times the block color.
			ao := plain.VertexColors()
			for i, c := range colored.Colors {
				base := ao[i]
				if !(c.X <= base.X+1e-6) || !(c.Y <= base.Y+1e-6) || !(c.Z <= base.Z+1e-6) {
					t.Fatalf("vertex %d: colored %v brighter than its AO %v", i, c, base)
				}
			}
		}
		if opts.Lighting {
			for i, c := range colored.Colors {
				p := plain.Colors[i]
				x := colored.Mesh.Positions[i].X
				if x == 2 {
					continue // a vertex on the border between the two colors belongs to either block's face.
				}
				bc := math3d.Vec3{X: 1, Y: 0.2158605, Z: 0}
				if x > 2 {
					bc = math3d.Vec3{X: 0, Y: 0.2158605, Z: 1}
				}
				if !near(c.X, p.X*bc.X) || !near(c.Y, p.Y*bc.Y) || !near(c.Z, p.Z*bc.Z) {
					t.Fatalf("%+v: vertex %d at %v: colored %v, want light %v times %v", opts, i, colored.Mesh.Positions[i], c, p, bc)
				}
			}
		}
	}
}

func equalVec3s(a, b []math3d.Vec3) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func equalU32s(a, b []uint32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// blueLitBlock builds a closed stone room, so no sky light reaches inside, with one block of the given color on its floor and an RGB emitter of pure blue light on top of that block.
func blueLitBlock(t *testing.T, color string) voxel.ChunkMesh {
	t.Helper()
	reg := voxel.NewRegistry()
	stone := reg.MustRegister(voxel.BlockDef{Name: "stone"})
	block := reg.MustRegister(voxel.BlockDef{Name: "block", Color: color})
	lamp := reg.MustRegister(voxel.BlockDef{Name: "lamp", Transparent: true, NonSolid: true, EmissiveRGB: [3]uint8{0, 0, 14}})
	w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	w.FillBox(voxel.BlockCoord{X: -1, Y: 0, Z: -1}, voxel.BlockCoord{X: 8, Y: 4, Z: 8}, stone)
	w.FillBox(voxel.BlockCoord{X: 0, Y: 1, Z: 0}, voxel.BlockCoord{X: 6, Y: 3, Z: 6}, voxel.Air)
	w.SetBlock(voxel.BlockCoord{X: 3, Y: 1, Z: 3}, block)
	w.SetBlock(voxel.BlockCoord{X: 3, Y: 2, Z: 3}, lamp)
	return w.MeshChunk(voxel.ChunkCoord{}, voxel.MeshOptions{Lighting: true})
}

func TestBlockColorsMultiplyRGBBlockLight(t *testing.T) {
	plain := blueLitBlock(t, "")
	colored := blueLitBlock(t, "#ff0000")
	if !equalVec3s(plain.Mesh.Positions, colored.Mesh.Positions) {
		t.Fatal("the block's color changed the geometry")
	}
	// The top face of the block (y = 2, over x and z in [3, 4]) is lit by the blue emitter above it.
	top := -1
	for q := 0; q+3 < len(plain.Mesh.Positions); q += 4 {
		p := plain.Mesh.Positions[q : q+4]
		if plain.Mesh.Normals[q].Y > 0 && p[0].Y == 2 && min(p[0].X, p[2].X) == 3 && max(p[0].X, p[2].X) == 4 && min(p[0].Z, p[2].Z) == 3 && max(p[0].Z, p[2].Z) == 4 {
			top = q
			break
		}
	}
	if top < 0 {
		t.Fatal("no top face of the block")
	}
	for k := range 4 {
		p, c := plain.Colors[top+k], colored.Colors[top+k]
		if !(p.Z > p.X) {
			t.Fatalf("uncolored block top %v, want blue light", p)
		}
		if c.X != p.X || c.Y != 0 || c.Z != 0 {
			t.Errorf("red block top %v, want the blue-lit %v times red", c, p)
		}
	}
}

func TestBlockColorsOnShapesAndLOD(t *testing.T) {
	// Non-cube shapes and LOD skirts emit their own vertices; each must get its block's color so Colors stays parallel to the positions.
	for _, opts := range []voxel.MeshOptions{
		{},
		{AmbientOcclusion: true},
		{Lighting: true, SmoothLighting: true},
		{LODLevel: 1},
		{LODLevel: 1, Lighting: true, AmbientOcclusion: true},
	} {
		reg := voxel.NewRegistry()
		red := reg.MustRegister(voxel.BlockDef{Name: "red", Color: "#ff0000"})
		slab := reg.MustRegister(voxel.BlockDef{Name: "green slab", Shape: voxel.ShapeSlab, Color: "#00ff00"})
		w, err := voxel.NewWorld(voxel.WorldConfig{ChunkSize: 8, Registry: reg})
		if err != nil {
			t.Fatal(err)
		}
		w.FillBox(voxel.BlockCoord{X: 0, Y: 0, Z: 0}, voxel.BlockCoord{X: 3, Y: 1, Z: 3}, red)
		w.SetBlock(voxel.BlockCoord{X: 6, Y: 0, Z: 6}, slab)
		cm := w.MeshChunk(voxel.ChunkCoord{}, opts)
		if len(cm.Colors) != len(cm.Mesh.Positions) {
			t.Fatalf("%+v: %d colors for %d vertices", opts, len(cm.Colors), len(cm.Mesh.Positions))
		}
		var greens int
		for i, c := range cm.Colors {
			if c.Z != 0 || c.X != 0 && c.Y != 0 {
				t.Errorf("%+v: vertex %d color %v is neither red nor green", opts, i, c)
			}
			if c.Y > 0 {
				greens++
			}
		}
		if opts.LODLevel == 0 && greens == 0 {
			t.Errorf("%+v: the green slab has no green vertices", opts)
		}
	}
}
