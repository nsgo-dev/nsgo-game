package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

const codeMorphSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.8
        rotY: 0.5
        light:
          kind: directional
          intensity: 3
      - id: head
        x: -1
        mesh: box
      - id: twin
        x: 1
        mesh: box
`

// buildCodeMorphScene builds two boxes that share a MeshID and gives each code-built morph targets: head gets "up" (raises the top face) and "wide" (stretches X, with normal deltas), twin gets only "up" with a smaller delta.
func buildCodeMorphScene(t *testing.T) (built *scenemodel.Built, head, twin *scenemodel.Drawable) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(codeMorphSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err = scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range built.Drawables {
		switch d.Object {
		case "head":
			head = d
		case "twin":
			twin = d
		}
	}
	if head == nil || twin == nil || len(head.Parts) != 1 || len(twin.Parts) != 1 {
		t.Fatal("missing box drawables")
	}
	if head.Parts[0].MeshID != twin.Parts[0].MeshID {
		t.Fatal("boxes do not share a MeshID")
	}
	if head.MorphTargetNames() != nil {
		t.Fatal("a box has morph targets before SetMorphTargets")
	}
	up := func(m render3d.Mesh, dy float32) []math3d.Vec3 {
		out := make([]math3d.Vec3, len(m.Positions))
		for i, p := range m.Positions {
			if p.Y > 0 {
				out[i].Y = dy
			}
		}
		return out
	}
	hm := head.Parts[0].Mesh
	wide := make([]math3d.Vec3, len(hm.Positions))
	wideN := make([]math3d.Vec3, len(hm.Positions))
	for i, p := range hm.Positions {
		wide[i].X = p.X * 0.5
		wideN[i].Y = 0.25 * hm.Normals[i].X
	}
	if err := head.SetMorphTargets(0, []scenemodel.MorphTarget{
		{Name: "up", Positions: up(hm, 0.75)},
		{Name: "wide", Positions: wide, Normals: wideN},
	}); err != nil {
		t.Fatalf("SetMorphTargets(head): %v", err)
	}
	if err := twin.SetMorphTargets(0, []scenemodel.MorphTarget{{Name: "up", Positions: up(twin.Parts[0].Mesh, 0.25)}}); err != nil {
		t.Fatalf("SetMorphTargets(twin): %v", err)
	}
	return built, head, twin
}

// TestSetMorphTargetsRendersAndPoses checks a code-built drawable with two targets reports their names, starts at weight 0 and renders differently at weight 1, the same whether the weight is set before or after the renderer is made (#3806).
func TestSetMorphTargetsRendersAndPoses(t *testing.T) {
	built, head, _ := buildCodeMorphScene(t)
	if got, want := head.MorphTargetNames(), []string{"up", "wide"}; !slices.Equal(got, want) {
		t.Fatalf("MorphTargetNames = %q, want %q", got, want)
	}
	if got := head.MorphWeights(); !slices.Equal(got, []float32{0, 0}) {
		t.Fatalf("MorphWeights = %v, want zeros", got)
	}
	if got := head.MorphTargetIndex("wide"); got != 1 {
		t.Fatalf("MorphTargetIndex(wide) = %d, want 1", got)
	}

	const w, h = 64, 36
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 2.5, Z: 6}, math3d.DegToRad(50), float32(w)/h, 0.1, 50)
	cam.LookAt(math3d.Vec3{Y: 0.3}, math3d.Vec3Up())
	ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatal(err)
	}
	rest, err := ir.Render(cam)
	if err != nil {
		t.Fatal(err)
	}
	if err := head.SetMorphWeights([]float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	posed, err := ir.Render(cam)
	ir.Close()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(rest.Pix, posed.Pix) {
		t.Fatal("weight 1 rendered the same frame as weight 0")
	}

	built2, head2, _ := buildCodeMorphScene(t)
	if err := head2.SetMorphWeights([]float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	ir2, err := scenemodel.NewImageRenderer(built2, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatal(err)
	}
	defer ir2.Close()
	fresh, err := ir2.Render(cam)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(fresh.Pix, posed.Pix) {
		t.Fatal("weights set before the renderer was made rendered differently from the same weights set after")
	}
}

// TestSetMorphTargetsExportGLB checks ExportGLB writes code-built targets, mesh weights and extras.targetNames, and keeps two boxes that share a MeshID but have different targets as separate meshes (#3806).
func TestSetMorphTargetsExportGLB(t *testing.T) {
	built, head, twin := buildCodeMorphScene(t)
	if err := head.SetMorphWeights([]float32{0.5, 0}); err != nil {
		t.Fatal(err)
	}
	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	for _, s := range report.Skipped {
		if s.Kind == "morph_targets" {
			t.Fatalf("unexpected skip %+v", s)
		}
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Meshes) != 2 {
		t.Fatalf("meshes = %d, want 2", len(loaded.Meshes))
	}
	checks := map[string]struct {
		d       *scenemodel.Drawable
		names   []string
		weights []float32
	}{
		"head": {head, []string{"up", "wide"}, []float32{0.5, 0}},
		"twin": {twin, []string{"up"}, []float32{0}},
	}
	for _, m := range loaded.Meshes {
		c, ok := checks[m.Name]
		if !ok {
			t.Fatalf("unexpected mesh %q", m.Name)
		}
		if got := m.TargetNames(); !slices.Equal(got, c.names) {
			t.Fatalf("mesh %q targetNames = %q, want %q", m.Name, got, c.names)
		}
		if !slices.Equal(m.Weights, c.weights) {
			t.Fatalf("mesh %q weights = %v, want %v", m.Name, m.Weights, c.weights)
		}
		var extras struct {
			TargetNames []string `json:"targetNames"`
		}
		if err := json.Unmarshal(m.Extras, &extras); err != nil || !slices.Equal(extras.TargetNames, c.names) {
			t.Fatalf("mesh %q extras = %s (%v), want targetNames %q", m.Name, m.Extras, err, c.names)
		}
		p := &m.Primitives[0]
		base := c.d.Parts[0].Mesh
		if len(p.Targets) != len(c.names) || len(p.Positions) != len(base.Positions) {
			t.Fatalf("mesh %q has %d targets over %d vertices, want %d over %d", m.Name, len(p.Targets), len(p.Positions), len(c.names), len(base.Positions))
		}
		for v := range base.Positions {
			assertExportVec3Near(t, m.Name+" base position", p.Positions[v], base.Positions[v], 1e-6)
		}
	}
	if !bytes.Equal(data, exportBytes(t, built, scenemodel.ExportOptions{})) {
		t.Fatal("ExportGLB is not deterministic")
	}
}

// TestSetMorphTargetsErrors checks mismatched delta counts, repeated names, an out-of-range part and names that differ across parts are errors that leave the drawable unchanged, and that removing the last part's targets removes the drawable's (#3806).
func TestSetMorphTargetsErrors(t *testing.T) {
	tri := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1}, {X: 1}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	d := &scenemodel.Drawable{Object: "pair", Parts: []scenemodel.Part{{Mesh: tri}, {Mesh: tri}}}
	deltas := func(n int) []math3d.Vec3 { return make([]math3d.Vec3, n) }
	if err := d.SetMorphTargets(0, []scenemodel.MorphTarget{{Name: "smile", Positions: deltas(3)}, {Name: "blink", Positions: deltas(3)}}); err != nil {
		t.Fatal(err)
	}
	if err := d.SetMorphWeights([]float32{0.5, 1}); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		pi      int
		targets []scenemodel.MorphTarget
	}{
		"short positions": {1, []scenemodel.MorphTarget{{Name: "smile", Positions: deltas(2)}, {Name: "blink", Positions: deltas(3)}}},
		"long normals":    {1, []scenemodel.MorphTarget{{Name: "smile", Positions: deltas(3), Normals: deltas(4)}, {Name: "blink", Positions: deltas(3)}}},
		"repeated name":   {1, []scenemodel.MorphTarget{{Name: "smile", Positions: deltas(3)}, {Name: "smile", Positions: deltas(3)}}},
		"other names":     {1, []scenemodel.MorphTarget{{Name: "blink", Positions: deltas(3)}, {Name: "smile", Positions: deltas(3)}}},
		"fewer targets":   {1, []scenemodel.MorphTarget{{Name: "smile", Positions: deltas(3)}}},
		"not finite":      {1, []scenemodel.MorphTarget{{Name: "smile", Positions: []math3d.Vec3{{X: float32(1) / zero32()}, {}, {}}}, {Name: "blink", Positions: deltas(3)}}},
		"part range":      {2, []scenemodel.MorphTarget{{Name: "smile", Positions: deltas(3)}}},
	}
	for name, c := range cases {
		if err := d.SetMorphTargets(c.pi, c.targets); err == nil {
			t.Fatalf("%s: SetMorphTargets succeeded", name)
		} else if name != "part range" && !errors.Is(err, render3d.ErrInvalidMesh) {
			t.Fatalf("%s: error %v does not wrap render3d.ErrInvalidMesh", name, err)
		}
		if got := d.MorphWeights(); !slices.Equal(got, []float32{0.5, 1}) {
			t.Fatalf("%s: weights changed to %v", name, got)
		}
	}
	if err := d.SetMorphTargets(1, []scenemodel.MorphTarget{{Name: "smile", Positions: deltas(3)}, {Name: "blink", Positions: deltas(3)}}); err != nil {
		t.Fatalf("matching names: %v", err)
	}
	if got := d.MorphWeights(); !slices.Equal(got, []float32{0, 0}) {
		t.Fatalf("weights after SetMorphTargets = %v, want zeros", got)
	}
	if err := d.SetMorphTargets(0, nil); err != nil {
		t.Fatal(err)
	}
	if got := d.MorphTargetNames(); !slices.Equal(got, []string{"smile", "blink"}) {
		t.Fatalf("names after removing part 0's targets = %q, want part 1's", got)
	}
	if err := d.SetMorphTargets(1, nil); err != nil {
		t.Fatal(err)
	}
	if d.MorphTargetNames() != nil || d.MorphWeights() != nil {
		t.Fatal("removing every part's targets left the drawable with targets")
	}
}

// TestMorphTargetsReadBack checks MorphTargets returns what SetMorphTargets was given, unnamed targets and missing normal deltas included, as copies the caller may change (#3881).
func TestMorphTargetsReadBack(t *testing.T) {
	tri := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1}, {X: 1}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	d := &scenemodel.Drawable{Object: "pair", Parts: []scenemodel.Part{{Mesh: tri}, {Mesh: tri}}}
	in := []scenemodel.MorphTarget{
		{Name: "smile", Positions: []math3d.Vec3{{Y: 1}, {Y: 1}, {}}},
		{Positions: []math3d.Vec3{{X: -0.5}, {X: 0.5}, {}}, Normals: []math3d.Vec3{{X: 0.1}, {}, {Y: -0.1}}},
	}
	if err := d.SetMorphTargets(0, in); err != nil {
		t.Fatal(err)
	}
	got := d.MorphTargets(0)
	if !reflect.DeepEqual(got, in) {
		t.Fatalf("MorphTargets(0) = %+v, want %+v", got, in)
	}
	got[0].Positions[0].Y = 9
	if d.MorphTargets(0)[0].Positions[0].Y != 1 {
		t.Fatal("changing the returned deltas changed the drawable's")
	}
	if err := d.SetMorphTargets(1, d.MorphTargets(0)); err != nil {
		t.Fatalf("SetMorphTargets(1, MorphTargets(0)): %v", err)
	}
	if !reflect.DeepEqual(d.MorphTargets(1), in) {
		t.Fatal("part 1 did not take part 0's targets")
	}
	if d.MorphTargets(2) != nil || d.MorphTargets(-1) != nil || (*scenemodel.Drawable)(nil).MorphTargets(0) != nil {
		t.Fatal("MorphTargets out of range is not nil")
	}
	if err := d.SetMorphTargets(1, nil); err != nil {
		t.Fatal(err)
	}
	if d.MorphTargets(1) != nil {
		t.Fatal("MorphTargets of a part without targets is not nil")
	}
}

// TestMorphTargetsFollowEditedMesh checks that an edit to a part's Mesh after its targets were set, here doubling its size, is what PosedMesh poses and ExportGLB writes as the base, with the deltas unchanged (#3881).
func TestMorphTargetsFollowEditedMesh(t *testing.T) {
	built, head, _ := buildCodeMorphScene(t)
	targets := head.MorphTargets(0)
	mesh := &head.Parts[0].Mesh
	scaled := make([]math3d.Vec3, len(mesh.Positions))
	for i, p := range mesh.Positions {
		scaled[i] = p.Scale(2)
	}
	mesh.Positions = scaled
	if !reflect.DeepEqual(head.MorphTargets(0), targets) {
		t.Fatal("editing Mesh changed the targets")
	}

	if err := head.SetMorphWeights([]float32{1, 0}); err != nil {
		t.Fatal(err)
	}
	posed, _ := head.PosedMesh(0)
	for v := range scaled {
		assertExportVec3Near(t, "posed position", posed.Positions[v], scaled[v].Add(targets[0].Positions[v]), 1e-6)
	}

	loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	var m *gltf.Mesh
	for i := range loaded.Meshes {
		if loaded.Meshes[i].Name == "head" {
			m = &loaded.Meshes[i]
		}
	}
	if m == nil {
		t.Fatal("no head mesh")
	}
	p := &m.Primitives[0]
	if len(p.Positions) != len(scaled) || len(p.Targets) != len(targets) {
		t.Fatalf("head exports %d vertices and %d targets, want %d and %d", len(p.Positions), len(p.Targets), len(scaled), len(targets))
	}
	for v := range scaled {
		if p.Positions[v] != scaled[v] {
			t.Fatalf("base position %d = %v, want the edited %v", v, p.Positions[v], scaled[v])
		}
		for ti := range targets {
			if p.Targets[ti].Positions[v] != targets[ti].Positions[v] {
				t.Fatalf("target %d delta %d = %v, want %v", ti, v, p.Targets[ti].Positions[v], targets[ti].Positions[v])
			}
		}
	}
}

// TestMorphTargetsEditedMeshDefaultWeights checks that for a glTF mesh with non-zero default weights, whose Mesh holds the default pose, an edited Mesh exports as the base less the weighted deltas, and an unedited one exports its source base exactly (#3881).
func TestMorphTargetsEditedMeshDefaultWeights(t *testing.T) {
	src := syntheticMultiMeshMorphDoc()
	doc := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "face", Model: "models/face.glb"}}}}}
	build := func() (*scenemodel.Built, *scenemodel.Drawable) {
		t.Helper()
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), mapModels{"models/face.glb": src})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range built.Drawables {
			if slices.Equal(d.MorphTargetNames(), []string{"smile", "blink"}) {
				return built, d
			}
		}
		t.Fatal("no Head drawable")
		return nil, nil
	}
	exportedBase := func(built *scenemodel.Built) []math3d.Vec3 {
		t.Helper()
		loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range loaded.Meshes {
			if slices.Equal(m.TargetNames(), []string{"smile", "blink"}) {
				if !slices.Equal(m.Weights, []float32{0.1, 0.2}) {
					t.Fatalf("weights = %v, want [0.1 0.2]", m.Weights)
				}
				return m.Primitives[0].Positions
			}
		}
		t.Fatal("no exported Head mesh")
		return nil
	}

	built, _ := build()
	if got, want := exportedBase(built), src.Meshes[0].Primitives[0].Positions; !slices.Equal(got, want) {
		t.Fatalf("unedited base = %v, want %v", got, want)
	}

	built, head := build()
	targets := head.MorphTargets(0)
	mesh := &head.Parts[0].Mesh
	scaled := make([]math3d.Vec3, len(mesh.Positions))
	for i, p := range mesh.Positions {
		scaled[i] = p.Scale(2)
	}
	mesh.Positions = scaled
	got := exportedBase(built)
	for v := range scaled {
		want := scaled[v].Sub(targets[0].Positions[v].Scale(0.1)).Sub(targets[1].Positions[v].Scale(0.2))
		assertExportVec3Near(t, "edited base", got[v], want, 1e-6)
	}
}

func zero32() float32 { return 0 }
