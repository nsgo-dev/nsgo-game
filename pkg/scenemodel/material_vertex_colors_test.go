package scenemodel_test

import (
	"bytes"
	"image"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestMaterialFromFileMapsVertexColors(t *testing.T) {
	if scenemodel.MaterialFromFile(&resource.Material{}).VertexColors {
		t.Error("VertexColors set without vertexColors")
	}
	if !scenemodel.MaterialFromFile(&resource.Material{VertexColors: true}).VertexColors {
		t.Error("vertexColors: true did not set VertexColors")
	}
}

// vcRedToBlue colors a box vertex by its X in [-0.5, 0.5]: red at -0.5, blue at 0.5.
func vcRedToBlue(p math3d.Vec3) math3d.Vec4 {
	t := p.X + 0.5
	return math3d.Vec4{X: 1 - t, Z: t, W: 1}
}

// csgVertexColorAssets holds models/box.gltf, a unit box with COLOR_0 when colored, and materials/paint.material.yaml, white with the extra lines.
func csgVertexColorAssets(t *testing.T, colored bool, paint string) fstest.MapFS {
	t.Helper()
	spec := vcBoxSpec(t, vcRedToBlue)
	if !colored {
		spec.colors = nil
	}
	fsys := cullDepthAssets(map[string]string{"paint": "baseColor: \"#ffffff\"\nroughness: 0.7\n" + paint})
	fsys["models/box.gltf"] = &fstest.MapFile{Data: buildVCGLTF(t, spec)}
	return fsys
}

// csgVertexColorScene is a CSG union of the colored unit box, scaled to 2.4 by 1.2 by 1.2, and an uncolored box on top, cut through by a slot, all painted with materials/paint.material.yaml.
const csgVertexColorScene = `version: 4
layers:
  - name: level
    objects:
      - id: carved
        csg: {op: union}
        material: materials/paint.material.yaml
        rotY: 0.5
        rotX: 0.4
        children:
          - id: body
            csg: {shape: mesh, mesh: models/box.gltf}
            scaleX: 2.4
            scaleY: 1.2
            scaleZ: 1.2
          - id: cap
            csg: {shape: box, size: [1, 0.5, 1]}
            "y": 0.8
          - id: slot
            csg: {shape: box, size: [0.3, 3, 3], op: subtract}
            x: 0.5
`

func TestBuildCSGVertexColors(t *testing.T) {
	for _, tc := range []struct {
		name          string
		colored       bool
		paint         string
		wantColors    bool
		wantRedToBlue bool
	}{
		{"colored mesh with vertexColors", true, "vertexColors: true\n", true, true},
		{"colored mesh without vertexColors", true, "", false, false},
		{"uncolored mesh with vertexColors", false, "vertexColors: true\n", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := buildUVScene(t, csgVertexColorScene, csgVertexColorAssets(t, tc.colored, tc.paint))
			if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
				t.Fatalf("got %d drawables, want one with one part", len(built.Drawables))
			}
			p := built.Drawables[0].Parts[0]
			if got := len(p.VertexColors) > 0; got != tc.wantColors {
				t.Fatalf("Part.VertexColors has %d colors, want colors %v", len(p.VertexColors), tc.wantColors)
			}
			if !tc.wantColors {
				if p.Mesh.LinearColors != nil {
					t.Fatalf("a part drawn without vertex colors keeps %d Mesh.LinearColors", len(p.Mesh.LinearColors))
				}
				return
			}
			if len(p.VertexColors) != len(p.Mesh.Positions) {
				t.Fatalf("%d vertex colors for %d positions", len(p.VertexColors), len(p.Mesh.Positions))
			}
			var red, blue, white int
			for _, c := range p.VertexColors {
				switch {
				case c == math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}:
					white++
				case c.X > 0.9 && c.Z < 0.1:
					red++
				case c.Z > 0.9 && c.X < 0.1:
					blue++
				}
			}
			if red == 0 || blue == 0 || white == 0 {
				t.Errorf("vertex colors hold %d red, %d blue and %d white vertices, want the box's red and blue ends and the white cap", red, blue, white)
			}
		})
	}
}

// TestCSGRebuildsWhenMeshColorsChange checks that rebuilding a scene after only the COLOR_0 values of its csg.mesh file change draws the new colors instead of the cached result's (#3714).
func TestCSGRebuildsWhenMeshColorsChange(t *testing.T) {
	scenemodel.ClearCSGCache()
	fsys := csgVertexColorAssets(t, true, "vertexColors: true\n")
	before := buildUVScene(t, csgVertexColorScene, fsys)
	green := math3d.Vec4{Y: 1, W: 1}
	fsys["models/box.gltf"] = &fstest.MapFile{Data: buildVCGLTF(t, vcBoxSpec(t, func(math3d.Vec3) math3d.Vec4 { return green }))}
	after := buildUVScene(t, csgVertexColorScene, fsys)
	count := func(b *scenemodel.Built, want math3d.Vec4) int {
		n := 0
		for _, c := range b.Drawables[0].Parts[0].VertexColors {
			if c == want {
				n++
			}
		}
		return n
	}
	if n := count(before, green); n != 0 {
		t.Fatalf("the red-to-blue mesh draws %d green vertices", n)
	}
	if n := count(after, green); n == 0 {
		t.Fatal("after repainting the mesh green, the CSG part still draws the old colors")
	}
}

// TestCSGRebuildsWhenMeshNormalsOrUVsChange checks that rebuilding a scene after only the NORMAL or only the TEXCOORD_0 values of its csg.mesh file change gives the new normals or UVs instead of the cached result's (#3719).
func TestCSGRebuildsWhenMeshNormalsOrUVsChange(t *testing.T) {
	const scene = `version: 4
layers:
  - name: level
    objects:
      - id: body
        csg: {shape: mesh, mesh: models/box.gltf}
`
	up := math3d.Vec3{Y: 1}
	quarter := math3d.Vec2{X: 0.25, Y: 0.75}
	for _, tc := range []struct {
		name  string
		edit  func(*vcGLTFSpec)
		holds func(render3d.Mesh, int) bool
	}{
		{"normals", func(s *vcGLTFSpec) {
			s.normals = make([]math3d.Vec3, len(s.positions))
			for i := range s.normals {
				s.normals[i] = up
			}
		}, func(m render3d.Mesh, i int) bool { return m.Normals[i].Sub(up).Len() < 1e-5 }},
		{"uvs", func(s *vcGLTFSpec) {
			s.uvs = make([]math3d.Vec2, len(s.positions))
			for i := range s.uvs {
				s.uvs[i] = quarter
			}
		}, func(m render3d.Mesh, i int) bool { return m.UVs[i] == quarter }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scenemodel.ClearCSGCache()
			spec := vcBoxSpec(t, vcRedToBlue)
			spec.colors = nil
			fsys := fstest.MapFS{"models/box.gltf": {Data: buildVCGLTF(t, spec)}}
			count := func(b *scenemodel.Built) (n, total int) {
				if len(b.Drawables) != 1 || len(b.Drawables[0].Parts) != 1 {
					t.Fatalf("got %d drawables, want one with one part", len(b.Drawables))
				}
				m := b.Drawables[0].Parts[0].Mesh
				for i := range m.Positions {
					if tc.holds(m, i) {
						n++
					}
				}
				return n, len(m.Positions)
			}
			if n, total := count(buildUVScene(t, scene, fsys)); n == total {
				t.Fatalf("the unit box already has %s on all %d vertices", tc.name, total)
			}
			tc.edit(&spec)
			fsys["models/box.gltf"] = &fstest.MapFile{Data: buildVCGLTF(t, spec)}
			if n, total := count(buildUVScene(t, scene, fsys)); n != total {
				t.Fatalf("after editing only the mesh's %s, %d of %d vertices carry them; the CSG part still draws the cached result", tc.name, n, total)
			}
		})
	}
}

// renderVertexColorScene builds sceneYAML with csgVertexColorAssets and draws it lit on a 64 by 36 software GPU.
func renderVertexColorScene(t *testing.T, sceneYAML string, colored bool, paint string) *image.RGBA {
	t.Helper()
	const w, h = 64, 36
	built := buildUVScene(t, sceneYAML, csgVertexColorAssets(t, colored, paint))
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "vc"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(45), float32(w)/h, 0.1, 40)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	if _, err := r.Prepare(cam, levelLights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "vc",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	img := image.NewRGBA(src.Bounds())
	copy(img.Pix, src.Pix)
	return img
}

func renderCSGVertexColors(t *testing.T, colored bool, paint string) *image.RGBA {
	t.Helper()
	return renderVertexColorScene(t, csgVertexColorScene, colored, paint)
}

// TestCSGVertexColorsRender checks that a CSG part draws its mesh operand's COLOR_0 only with vertexColors: true, compares that render with testdata/golden/material_vertex_colors_csg.png (UPDATE_GOLDEN=1 rewrites it), and checks that without vertexColors the colored operand renders byte for byte as an uncolored one.
func TestCSGVertexColorsRender(t *testing.T) {
	plain := renderCSGVertexColors(t, false, "")
	if got := renderCSGVertexColors(t, true, ""); !bytes.Equal(got.Pix, plain.Pix) {
		t.Error("a colored csg.mesh operand without vertexColors renders differently from an uncolored one")
	}
	if got := renderCSGVertexColors(t, false, "vertexColors: true\n"); !bytes.Equal(got.Pix, plain.Pix) {
		t.Error("vertexColors: true on an uncolored CSG part renders differently from one without it")
	}
	painted := renderCSGVertexColors(t, true, "vertexColors: true\n")
	if again := renderCSGVertexColors(t, true, "vertexColors: true\n"); !bytes.Equal(painted.Pix, again.Pix) {
		t.Fatal("render is not deterministic across runs")
	}
	if bytes.Equal(painted.Pix, plain.Pix) {
		t.Fatal("vertexColors: true draws the same image as without vertex colors")
	}
	gametest.AssertGoldenTolerant(t, gametest.GoldenPath("", "material_vertex_colors_csg"), painted, gametest.GoldenTolerance{Channel: 3, MaxRatio: 0.005})
}

// TestGLTFVertexColorsIgnoreMaterialFlag checks that a glTF model's COLOR_0 draws whether or not its override material sets vertexColors, as it did before the field was mapped.
func TestGLTFVertexColorsIgnoreMaterialFlag(t *testing.T) {
	const scene = `version: 4
layers:
  - name: level
    objects:
      - id: crate
        model: models/box.gltf
        material: materials/paint.material.yaml
        rotY: 0.5
        rotX: 0.4
`
	without := renderVertexColorScene(t, scene, true, "")
	with := renderVertexColorScene(t, scene, true, "vertexColors: true\n")
	if !bytes.Equal(with.Pix, without.Pix) {
		t.Error("vertexColors: true changes how a glTF model's COLOR_0 draws")
	}
	if plain := renderVertexColorScene(t, scene, false, ""); bytes.Equal(plain.Pix, without.Pix) {
		t.Error("the model's COLOR_0 does not draw without vertexColors")
	}
}

// TestBakeCSGWritesVertexColors checks that BakeCSG writes a colored csg.mesh operand's colors as COLOR_0 when the material sets vertexColors, as the scene draws them, and writes none without it (#3715).
func TestBakeCSGWritesVertexColors(t *testing.T) {
	for _, tc := range []struct {
		paint      string
		wantColors bool
	}{
		{"vertexColors: true\n", true},
		{"", false},
	} {
		doc, err := sceneformat.Parse([]byte(csgVertexColorScene))
		if err != nil {
			t.Fatal(err)
		}
		data, _, err := scenemodel.BakeCSG(doc, "carved", scenemodel.NewAssets(csgVertexColorAssets(t, true, tc.paint)))
		if err != nil {
			t.Fatalf("BakeCSG: %v", err)
		}
		model, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		var red, blue int
		for _, prim := range model.Meshes[0].Primitives {
			if !tc.wantColors && prim.Colors0 != nil {
				t.Fatalf("paint %q: baked primitive has %d COLOR_0 values, want none", tc.paint, len(prim.Colors0))
			}
			for _, c := range prim.Colors0 {
				if c.X > 0.9 && c.Z < 0.1 {
					red++
				}
				if c.Z > 0.9 && c.X < 0.1 {
					blue++
				}
			}
		}
		if tc.wantColors && (red == 0 || blue == 0) {
			t.Fatalf("baked COLOR_0 holds %d red and %d blue vertices, want the box's red and blue ends", red, blue)
		}
	}
}
