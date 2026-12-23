package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

var (
	uvColorBaseUVs    = []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0.5, Y: 1}}
	uvColorUVDeltas   = []math3d.Vec2{{X: 0.5, Y: 0}, {X: 0.5, Y: 0.25}, {X: 0.5, Y: -0.5}}
	uvColorBaseColors = []math3d.Vec4{{X: 1, Y: 1, Z: 1, W: 1}, {X: 1, Y: 1, Z: 1, W: 1}, {X: 1, Y: 1, Z: 1, W: 1}}
	uvColorDeltas     = []math3d.Vec4{{X: -1, Z: -0.5}, {X: -1, Z: -0.5}, {X: -1, Z: -0.5}}
)

// uvColorMorphDoc returns a one-triangle glTF model with TEXCOORD_0 and COLOR_0 and, when morph is set, a "flash" target holding only TEXCOORD_0 and COLOR_0 deltas, at default weights weights; without morph the triangle's colors are colors. skinned binds it to one joint.
func uvColorMorphDoc(morph, skinned bool, weights []float32, colors []math3d.Vec4) *gltf.Document {
	prim := gltf.Primitive{
		Mode:       gltf.ModeTriangles,
		Material:   -1,
		Positions:  []math3d.Vec3{{X: -1}, {X: 1}, {Y: 1}},
		Normals:    []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		TexCoords0: uvColorBaseUVs,
		TexCoords:  [][]math3d.Vec2{uvColorBaseUVs},
		Colors0:    colors,
		Colors:     [][]math3d.Vec4{colors},
	}
	mesh := gltf.Mesh{Name: "Tri", Primitives: []gltf.Primitive{prim}}
	if morph {
		mesh.Weights = weights
		mesh.Extras = json.RawMessage(`{"targetNames":["flash"]}`)
		mesh.Primitives[0].Targets = []gltf.MorphTarget{{
			TexCoords: [][]math3d.Vec2{uvColorUVDeltas},
			Colors:    [][]math3d.Vec4{uvColorDeltas},
		}}
	}
	doc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{{Name: "Tri", Mesh: 0, Skin: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}},
		Meshes: []gltf.Mesh{mesh},
	}
	if skinned {
		doc.Nodes = append(doc.Nodes, gltf.Node{Name: "Joint", Mesh: -1, Skin: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()})
		doc.Scenes[0].Roots = []int{0, 1}
		doc.Nodes[0].Skin = 0
		doc.Skins = []gltf.Skin{{Joints: []int{1}, Skeleton: -1, InverseBindMatrices: []math3d.Mat4{math3d.Mat4Identity()}}}
		doc.Meshes[0].Primitives[0].Joints0 = [][4]uint16{{}, {}, {}}
		doc.Meshes[0].Primitives[0].Weights0 = []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}}
	}
	return doc
}

func halfApplied2(base, d []math3d.Vec2, w float32) []math3d.Vec2 {
	out := make([]math3d.Vec2, len(base))
	for i := range base {
		out[i] = base[i].Add(d[i].Scale(w))
	}
	return out
}

func halfApplied4(base, d []math3d.Vec4, w float32) []math3d.Vec4 {
	out := make([]math3d.Vec4, len(base))
	for i := range base {
		out[i] = base[i].Add(d[i].Scale(w))
	}
	return out
}

// TestMorphTexCoordColorDeltasRoundTrip checks that a glTF target's TEXCOORD_0 and COLOR_0 deltas reach MorphTargets, that the posed mesh at weight 0.5 carries half of them, and that ExportGLB writes them back with the base sets so loading and building the export gives the same targets and evaluated mesh (#5003).
func TestMorphTexCoordColorDeltasRoundTrip(t *testing.T) {
	names := []string{"flash"}
	built, d := buildModelDrawable(t, uvColorMorphDoc(true, false, nil, uvColorBaseColors), names)
	got := d.MorphTargets(0)
	if len(got) != 1 || len(got[0].TexCoords) != 1 || !slices.Equal(got[0].TexCoords[0], uvColorUVDeltas) || len(got[0].Colors) != 1 || !slices.Equal(got[0].Colors[0], uvColorDeltas) {
		t.Fatalf("MorphTargets = %+v, want the TEXCOORD_0 and COLOR_0 deltas", got)
	}

	if err := d.SetMorphWeights([]float32{0.5}); err != nil {
		t.Fatal(err)
	}
	posed, _ := d.PosedMesh(0)
	if want := halfApplied2(uvColorBaseUVs, uvColorUVDeltas, 0.5); !slices.Equal(posed.UVs, want) {
		t.Fatalf("posed UVs at 0.5 = %v, want %v", posed.UVs, want)
	}
	if want := halfApplied4(uvColorBaseColors, uvColorDeltas, 0.5); !slices.Equal(posed.LinearColors, want) {
		t.Fatalf("posed colors at 0.5 = %v, want %v", posed.LinearColors, want)
	}
	if !slices.Equal(d.Parts[0].Mesh.UVs, uvColorBaseUVs) || !slices.Equal(d.Parts[0].VertexColors, uvColorBaseColors) {
		t.Fatal("posing changed the part's Mesh or VertexColors")
	}

	data := exportBytes(t, built, scenemodel.ExportOptions{})
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := loaded.Meshes[0]
	p := m.Primitives[0]
	if !slices.Equal(m.Weights, []float32{0.5}) {
		t.Fatalf("exported weights = %v, want [0.5]", m.Weights)
	}
	if !slices.Equal(p.TexCoords0, uvColorBaseUVs) || !slices.Equal(p.Colors0, uvColorBaseColors) {
		t.Fatalf("exported base TEXCOORD_0 %v / COLOR_0 %v, want the base sets", p.TexCoords0, p.Colors0)
	}
	if len(p.Targets) != 1 || len(p.Targets[0].TexCoords) != 1 || !slices.Equal(p.Targets[0].TexCoords[0], uvColorUVDeltas) || len(p.Targets[0].Colors) != 1 || !slices.Equal(p.Targets[0].Colors[0], uvColorDeltas) {
		t.Fatalf("exported targets = %+v, want the TEXCOORD_0 and COLOR_0 deltas", p.Targets)
	}
	if p.Targets[0].Positions != nil {
		t.Fatalf("exported target gained POSITION deltas %v", p.Targets[0].Positions)
	}

	// The export's default weight 0.5 builds the part at that weight, and its targets and export come back unchanged.
	rebuilt, rd := buildModelDrawable(t, loaded, names)
	if want := halfApplied2(uvColorBaseUVs, uvColorUVDeltas, 0.5); !slices.Equal(rd.Parts[0].Mesh.UVs, want) {
		t.Fatalf("rebuilt Mesh.UVs = %v, want %v", rd.Parts[0].Mesh.UVs, want)
	}
	if want := halfApplied4(uvColorBaseColors, uvColorDeltas, 0.5); !slices.Equal(rd.Parts[0].VertexColors, want) {
		t.Fatalf("rebuilt VertexColors = %v, want %v", rd.Parts[0].VertexColors, want)
	}
	rt := rd.MorphTargets(0)
	if len(rt) != 1 || !slices.Equal(rt[0].TexCoords[0], uvColorUVDeltas) || !slices.Equal(rt[0].Colors[0], uvColorDeltas) {
		t.Fatalf("rebuilt MorphTargets = %+v", rt)
	}
	again, err := gltf.Load(exportBytes(t, rebuilt, scenemodel.ExportOptions{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	ap := again.Meshes[0].Primitives[0]
	if !slices.Equal(ap.TexCoords0, p.TexCoords0) || !slices.Equal(ap.Colors0, p.Colors0) || !slices.Equal(ap.Targets[0].TexCoords[0], p.Targets[0].TexCoords[0]) || !slices.Equal(ap.Targets[0].Colors[0], p.Targets[0].Colors[0]) {
		t.Fatal("a second round trip changed the TEXCOORD_0 / COLOR_0 sets or deltas")
	}
}

// TestMorphColorDeltasRender checks that Renderer draws a part's COLOR_0 deltas at weight 0.5 as a part built with the half-morphed colors, both when the weight is set before the renderer uploads the part and after, for a rigid and for a skinned part (#5003).
func TestMorphColorDeltasRender(t *testing.T) {
	names := []string{"flash"}
	half := halfApplied4(uvColorBaseColors, uvColorDeltas, 0.5)
	for _, skinned := range []bool{false, true} {
		static, _ := buildModelDrawable(t, uvColorMorphDoc(false, skinned, nil, half), nil)
		want := renderMorphFrame(t, static)
		baseBuilt, _ := buildModelDrawable(t, uvColorMorphDoc(false, skinned, nil, uvColorBaseColors), nil)
		if bytes.Equal(renderMorphFrame(t, baseBuilt), want) {
			t.Fatalf("skinned=%v: the base and half-morphed colors render alike, so the check sees nothing", skinned)
		}

		built, d := buildModelDrawable(t, uvColorMorphDoc(true, skinned, nil, uvColorBaseColors), names)
		if err := d.SetMorphWeights([]float32{0.5}); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(renderMorphFrame(t, built), want) {
			t.Fatalf("skinned=%v: weight 0.5 set before upload does not render the half-morphed colors", skinned)
		}

		built, _ = buildModelDrawable(t, uvColorMorphDoc(true, skinned, []float32{0.5}, uvColorBaseColors), names)
		if !bytes.Equal(renderMorphFrame(t, built), want) {
			t.Fatalf("skinned=%v: default weight 0.5 does not render the half-morphed colors", skinned)
		}

		// A weight change after the renderer uploaded the part rewrites its vertex colors.
		built, d = buildModelDrawable(t, uvColorMorphDoc(true, skinned, nil, uvColorBaseColors), names)
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 0.5, Z: 7}, math3d.DegToRad(50), float32(64)/48, 0.1, 50)
		cam.LookAt(math3d.Vec3{Y: 0.5}, math3d.Vec3Up())
		ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: 64, Height: 48})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ir.Render(cam); err != nil {
			t.Fatal(err)
		}
		if err := d.SetMorphWeights([]float32{0.5}); err != nil {
			t.Fatal(err)
		}
		img, err := ir.Render(cam)
		ir.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(img.Pix, want) {
			t.Fatalf("skinned=%v: weight 0.5 set after upload does not render the half-morphed colors", skinned)
		}
	}
}

// TestSetMorphTargetsTexCoordsAndColors checks that SetMorphTargets takes UV deltas for a UV set the part has, which MorphTargets reads back and ExportGLB writes as TEXCOORD_0, and refuses UV or color deltas for a set the part lacks (#5003).
func TestSetMorphTargetsTexCoordsAndColors(t *testing.T) {
	built, head, _ := buildCodeMorphScene(t)
	mesh := head.Parts[0].Mesh
	n := len(mesh.Positions)
	scroll := make([]math3d.Vec2, n)
	for i := range scroll {
		scroll[i] = math3d.Vec2{X: 0.25}
	}
	targets := head.MorphTargets(0)
	before := head.MorphTargetNames()
	bad := map[string]func(ts []scenemodel.MorphTarget){
		"UV2s":         func(ts []scenemodel.MorphTarget) { ts[0].TexCoords = [][]math3d.Vec2{nil, scroll} },
		"short":        func(ts []scenemodel.MorphTarget) { ts[0].TexCoords = [][]math3d.Vec2{scroll[:n-1]} },
		"VertexColors": func(ts []scenemodel.MorphTarget) { ts[0].Colors = [][]math3d.Vec4{make([]math3d.Vec4, n)} },
	}
	for name, edit := range bad {
		ts := head.MorphTargets(0)
		edit(ts)
		if err := head.SetMorphTargets(0, ts); !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Fatalf("%s: SetMorphTargets = %v, want ErrInvalidMesh", name, err)
		}
		if !slices.Equal(head.MorphTargetNames(), before) {
			t.Fatalf("%s: a refused SetMorphTargets changed the names", name)
		}
	}

	targets[0].TexCoords = [][]math3d.Vec2{scroll, nil}
	if err := head.SetMorphTargets(0, targets); err != nil {
		t.Fatal(err)
	}
	back := head.MorphTargets(0)
	if len(back[0].TexCoords) != 1 || !slices.Equal(back[0].TexCoords[0], scroll) || back[1].TexCoords != nil {
		t.Fatalf("MorphTargets TexCoords = %v / %v, want the scroll deltas on target 0 only", back[0].TexCoords, back[1].TexCoords)
	}
	scroll[0].X = 9 // SetMorphTargets keeps its own copy
	if head.MorphTargets(0)[0].TexCoords[0][0].X != 0.25 {
		t.Fatal("SetMorphTargets kept the caller's slice")
	}
	if err := head.SetMorphWeights([]float32{0.5, 0}); err != nil {
		t.Fatal(err)
	}
	if posed, _ := head.PosedMesh(0); posed.UVs[0] != mesh.UVs[0].Add(math3d.Vec2{X: 0.125}) {
		t.Fatalf("posed UV 0 = %v, want %v plus (0.125, 0)", posed.UVs[0], mesh.UVs[0])
	}

	p := exportedPrimitive(t, built, before)
	if len(p.Targets[0].TexCoords) != 1 || len(p.Targets[0].TexCoords[0]) != n || p.Targets[0].TexCoords[0][0] != (math3d.Vec2{X: 0.25}) || p.Targets[1].TexCoords != nil {
		t.Fatalf("exported TexCoords deltas = %v / %v", p.Targets[0].TexCoords, p.Targets[1].TexCoords)
	}
	if !slices.Equal(p.TexCoords0, mesh.UVs) {
		t.Fatal("the exported TEXCOORD_0 is not the part's base UVs")
	}
}

// TestMorphTexCoordColorGolden pins the export of a quad whose "scroll" target moves every TEXCOORD_0 and its "flash" target one vertex's POSITION, TEXCOORD_0 and COLOR_0, so the deltas are written as dense and sparse VEC2 and VEC4 accessors that Khronos glTF-Validator accepts (validator_report.json) and that load back unchanged (#5003).
func TestMorphTexCoordColorGolden(t *testing.T) {
	uvs := []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}}
	colors := []math3d.Vec4{{X: 1, Y: 1, Z: 1, W: 1}, {X: 0.5, Y: 0.5, Z: 0.5, W: 1}, {X: 1, Y: 0, Z: 0, W: 1}, {X: 0, Y: 0, Z: 1, W: 0.5}}
	scroll := []math3d.Vec2{{X: 0.25}, {X: 0.25}, {X: 0.25}, {X: 0.25}}
	flashUV := []math3d.Vec2{{}, {}, {X: -0.5, Y: 0.5}, {}}
	flashColor := []math3d.Vec4{{X: -1, Y: -0.5, Z: 0, W: -0.25}, {}, {}, {}}
	flashPos := []math3d.Vec3{{Z: 0.25}, {}, {}, {}}
	doc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{{Name: "Panel", Mesh: 0, Skin: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}},
		Meshes: []gltf.Mesh{{
			Name:    "Panel",
			Weights: []float32{0.5, 0.25},
			Extras:  json.RawMessage(`{"targetNames":["scroll","flash"]}`),
			Primitives: []gltf.Primitive{{
				Mode:       gltf.ModeTriangles,
				Material:   -1,
				Positions:  []math3d.Vec3{{X: -1, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: -1}, {X: -1, Y: -1}},
				Normals:    []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
				TexCoords0: uvs,
				TexCoords:  [][]math3d.Vec2{uvs},
				Colors0:    colors,
				Colors:     [][]math3d.Vec4{colors},
				Indices:    []uint32{0, 3, 2, 0, 2, 1},
				Targets: []gltf.MorphTarget{
					{TexCoords: [][]math3d.Vec2{scroll}},
					{Positions: flashPos, TexCoords: [][]math3d.Vec2{flashUV}, Colors: [][]math3d.Vec4{flashColor}},
				},
			}},
		}},
	}
	built, _ := buildModelDrawable(t, doc, []string{"scroll", "flash"})
	data := exportBytes(t, built, scenemodel.ExportOptions{})
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := loaded.Meshes[0].Primitives[0]
	if !slices.Equal(p.TexCoords0, uvs) || !slices.Equal(p.Colors0, colors) {
		t.Fatal("the exported base TEXCOORD_0 or COLOR_0 is not the model's")
	}
	if len(p.Targets) != 2 || !slices.Equal(p.Targets[0].TexCoords[0], scroll) || p.Targets[0].Colors != nil ||
		!slices.Equal(p.Targets[1].TexCoords[0], flashUV) || !slices.Equal(p.Targets[1].Colors[0], flashColor) || !slices.Equal(p.Targets[1].Positions, flashPos) {
		t.Fatalf("exported targets = %+v", p.Targets)
	}
	checkAnimGolden(t, "morph_uv_color.glb", data)
}
