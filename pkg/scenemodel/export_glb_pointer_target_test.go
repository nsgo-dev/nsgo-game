package scenemodel_test

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// pointerTargetModelDoc returns a glTF model whose first material, light and camera hang on a hidden node, so ExportGLB leaves them out and writes every later one at a lower index, and whose "Shared" material is drawn by two nodes. Its "Pulse" clip animates the "Glow" material's emissive factor, the "Lamp" light's intensity and the "Eye" camera's field of view.
func pointerTargetModelDoc() *gltf.Document {
	tri := func(mat int) gltf.Mesh {
		return gltf.Mesh{Primitives: []gltf.Primitive{{
			Mode:      gltf.ModeTriangles,
			Material:  mat,
			Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
			Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
			Indices:   []uint32{0, 1, 2},
		}}}
	}
	node := func(name string, mesh, light, camera int, hidden bool) gltf.Node {
		return gltf.Node{Name: name, Parent: -1, Mesh: mesh, Light: light, Camera: camera, Skin: -1, Hidden: hidden, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()}
	}
	white := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	return &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0, 1, 2, 3, 4, 5, 6}}},
		Materials: []gltf.Material{
			{Name: "HiddenMat", BaseColorFactor: math3d.Vec4{X: 1, W: 1}, MetallicFactor: 1, RoughnessFactor: 1, AlphaMode: "OPAQUE"},
			{Name: "Shared", BaseColorFactor: math3d.Vec4{Y: 1, W: 1}, MetallicFactor: 1, RoughnessFactor: 1, AlphaMode: "OPAQUE"},
			{Name: "Glow", BaseColorFactor: white, MetallicFactor: 1, RoughnessFactor: 1, AlphaMode: "OPAQUE", EmissiveFactor: math3d.Vec3{X: 0.1}},
		},
		Meshes: []gltf.Mesh{tri(0), tri(1), tri(2)},
		Lights: []gltf.Light{
			{Name: "HiddenLamp", Type: gltf.LightPoint, Color: [3]float32{1, 1, 1}, Intensity: 1},
			{Name: "Lamp", Type: gltf.LightPoint, Color: [3]float32{1, 1, 1}, Intensity: 2},
		},
		Cameras: []gltf.Camera{
			{Name: "HiddenEye", Type: gltf.CameraPerspective, YFOV: 0.4, ZNear: 0.1, ZFar: 100},
			{Name: "Eye", Type: gltf.CameraPerspective, YFOV: 0.5, ZNear: 0.1, ZFar: 100},
		},
		Nodes: []gltf.Node{
			node("Hidden", 0, 0, 0, true),
			node("A", 1, -1, -1, false),
			node("B", 1, -1, -1, false),
			node("Glow", 2, -1, -1, false),
			node("Lamp", -1, 1, -1, false),
			node("Eye", -1, -1, 1, false),
			node("Socket", -1, -1, -1, false),
		},
		Animations: []gltf.Animation{{
			Name:     "Pulse",
			Duration: 2,
			Pointers: []gltf.PointerChannel{
				{Pointer: "/materials/2/emissiveFactor", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0.1, 0, 0, 1, 0.5, 0.25}, Stride: 3},
				{Pointer: "/extensions/KHR_lights_punctual/lights/1/intensity", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{2, 6}, Stride: 1},
				{Pointer: "/cameras/1/perspective/yfov", Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0.5, 1}, Stride: 1},
			},
		}},
	}
}

func buildPointerTargetModel(t *testing.T, doc *gltf.Document) *scenemodel.Built {
	t.Helper()
	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "hero", Model: "hero.glb", ModelLights: true}},
		}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewNode("root"), pointerDocResolver{"hero.glb": doc})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return built
}

// pointerTargetSource finds the objects the tests address in a Built of pointerTargetModelDoc or of its export.
type pointerTargetSource struct {
	built           *scenemodel.Built
	glow            *scenemodel.Part
	glowID, hiddenM uint32
	lamp, hidLamp   *scenemodel.Light
	eye             *scenemodel.Camera
	nodes           map[string]*scene3d.Node
}

func findPointerTargets(t *testing.T, built *scenemodel.Built) pointerTargetSource {
	t.Helper()
	s := pointerTargetSource{built: built, nodes: make(map[string]*scene3d.Node)}
	for _, n := range built.Models["hero"].Nodes {
		if n != nil {
			s.nodes[n.Name] = n
		}
	}
	for _, d := range built.Drawables {
		switch d.Node.Name {
		case "Glow":
			s.glow, s.glowID = &d.Parts[0], d.Parts[0].MaterialID
		case "Hidden":
			s.hiddenM = d.Parts[0].MaterialID
		}
	}
	for _, l := range built.Lights {
		switch l.ModelNode {
		case "Lamp":
			s.lamp = l
		case "HiddenLamp", "Hidden":
			s.hidLamp = l
		}
	}
	for _, c := range built.Cameras {
		if c.ModelNode == "Eye" {
			s.eye = c
		}
	}
	if s.glow == nil || s.lamp == nil || s.eye == nil {
		t.Fatalf("missing targets: glow %v lamp %v eye %v", s.glow, s.lamp, s.eye)
	}
	return s
}

// pointerTargetClip copies the source model's "Pulse" clip into a GLBAnimation whose tracks name their targets by source object, as a caller sampling the built scene would.
func pointerTargetClip(src pointerTargetSource) scenemodel.GLBAnimation {
	pulse := src.built.Models["hero"].Doc.Animations[0]
	glowID := src.glowID
	track := func(i int, target scenemodel.GLBPointerTarget) scenemodel.GLBPointerChannel {
		p := pulse.Pointers[i]
		return scenemodel.GLBPointerChannel{Target: &target, Times: p.Times, Values: p.Values}
	}
	return scenemodel.GLBAnimation{
		Name: "Pulse",
		Pointers: []scenemodel.GLBPointerChannel{
			track(0, scenemodel.GLBPointerTarget{MaterialID: &glowID, Path: "emissiveFactor"}),
			track(1, scenemodel.GLBPointerTarget{Light: src.lamp, Path: "intensity"}),
			track(2, scenemodel.GLBPointerTarget{Camera: src.eye, Path: "perspective/yfov"}),
			{Target: &scenemodel.GLBPointerTarget{Node: src.nodes["Socket"], Path: "translation"}, Times: []float32{0, 2}, Values: []float32{0, 0, 0, 0, 2, 0}},
		},
	}
}

// TestExportGLBPointerTargetsResolveSourceObjects checks that pointer tracks naming a MaterialID, light, camera and node of the Built are written with the indices ExportGLB gives those objects after a hidden node drops the first material, light and camera and two nodes share one material, and that the loaded GLB played with Model.ApplyPointers reaches the values the source scene does (#5062).
func TestExportGLBPointerTargetsResolveSourceObjects(t *testing.T) {
	src := findPointerTargets(t, buildPointerTargetModel(t, pointerTargetModelDoc()))
	var report scenemodel.ExportReport
	data := exportBytes(t, src.built, scenemodel.ExportOptions{Lights: true, Cameras: true, Report: &report, Animations: []scenemodel.GLBAnimation{pointerTargetClip(src)}})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(doc.Animations) != 1 {
		t.Fatalf("animations = %d, want 1", len(doc.Animations))
	}
	socket, ok := report.NodeIndex[src.nodes["Socket"]]
	if !ok {
		t.Fatalf("Socket node, a pointer target that draws nothing, was not exported")
	}
	var got []string
	for _, p := range doc.Animations[0].Pointers {
		got = append(got, p.Pointer)
	}
	want := []string{"/materials/1/emissiveFactor", "/extensions/KHR_lights_punctual/lights/0/intensity", "/cameras/0/perspective/yfov", "/nodes/" + strconv.Itoa(socket) + "/translation"}
	if !slices.Equal(got, want) {
		t.Fatalf("written pointers = %q, want %q", got, want)
	}
	if doc.Materials[1].Name != "Glow" || doc.Lights[0].Name != "Lamp" || !strings.HasSuffix(doc.Cameras[0].Name, "Eye") || doc.Nodes[socket].Name != "Socket" {
		t.Fatalf("targets written as material %q, light %q, camera %q, node %q", doc.Materials[1].Name, doc.Lights[0].Name, doc.Cameras[0].Name, doc.Nodes[socket].Name)
	}
	if report.MaterialIndex[src.glowID] != 1 || report.LightIndex[src.lamp] != 0 || report.CameraIndex[src.eye] != 0 {
		t.Errorf("report indices: material %v, light %v, camera %v", report.MaterialIndex, report.LightIndex, report.CameraIndex)
	}

	out := findPointerTargets(t, buildPointerTargetModel(t, doc))
	const at = 1.5
	if n := src.built.ApplyPointers("hero", src.built.Models["hero"].Doc.Animations[0].SamplePointers(at)); n != 3 {
		t.Fatalf("source ApplyPointers applied %d, want 3", n)
	}
	if n := out.built.ApplyPointers("hero", doc.Animations[0].SamplePointers(at)); n != 4 {
		t.Fatalf("exported ApplyPointers applied %d, want 4", n)
	}
	if g, w := out.glow.Material.Emissive, src.glow.Material.Emissive; !g.ApproxEqual(w, 1e-6) || w.ApproxEqual(math3d.Vec3{X: 0.1}, 1e-6) {
		t.Errorf("Glow emissive = %v, source %v", g, w)
	}
	if g, w := *out.lamp.Doc.Intensity, *src.lamp.Doc.Intensity; !(math.Abs(float64(g-w)) <= 1e-6) || w == 2 {
		t.Errorf("Lamp intensity = %v, source %v", g, w)
	}
	if g, w := out.eye.Doc.EffectiveFOV(), src.eye.Doc.EffectiveFOV(); !(math.Abs(float64(g-w)) <= 1e-4) || !(math.Abs(float64(w-math3d.RadToDeg(0.5))) >= 1e-3) {
		t.Errorf("Eye fov = %v, source %v", g, w)
	}
	if pos := out.nodes["Socket"].Local.Pos; !pos.ApproxEqual(math3d.Vec3{Y: 1.5}, 1e-6) {
		t.Errorf("Socket translation = %v, want (0, 1.5, 0)", pos)
	}
}

// TestExportGLBPointerTargetsNotExported checks that a pointer track naming a hidden node, a material only hidden nodes draw, a light or camera on a hidden node, or a light without ExportOptions.Lights is left out and recorded as "animation_channel" (#5062).
func TestExportGLBPointerTargetsNotExported(t *testing.T) {
	src := findPointerTargets(t, buildPointerTargetModel(t, pointerTargetModelDoc()))
	var hidCam *scenemodel.Camera
	for _, c := range src.built.Cameras {
		if c != src.eye {
			hidCam = c
		}
	}
	if src.hidLamp == nil || hidCam == nil {
		t.Fatalf("hidden light %v or camera %v not built", src.hidLamp, hidCam)
	}
	hiddenM := src.hiddenM
	vals := []float32{0, 1}
	anim := scenemodel.GLBAnimation{Name: "gone", Times: []float32{0, 1}, Pointers: []scenemodel.GLBPointerChannel{
		{Target: &scenemodel.GLBPointerTarget{Node: src.nodes["Hidden"], Path: "extensions/KHR_node_visibility/visible"}, Values: vals},
		{Target: &scenemodel.GLBPointerTarget{MaterialID: &hiddenM, Path: "alphaCutoff"}, Values: vals},
		{Target: &scenemodel.GLBPointerTarget{Light: src.hidLamp, Path: "intensity"}, Values: vals},
		{Target: &scenemodel.GLBPointerTarget{Camera: hidCam, Path: "perspective/yfov"}, Values: vals},
	}}
	var report scenemodel.ExportReport
	data := exportBytes(t, src.built, scenemodel.ExportOptions{Lights: true, Cameras: true, Report: &report, Animations: []scenemodel.GLBAnimation{anim}})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(doc.Animations) != 0 {
		t.Errorf("animations = %+v, want none", doc.Animations)
	}
	var skipped int
	for _, s := range report.Skipped {
		if s.Kind == "animation_channel" {
			skipped++
		}
	}
	if skipped != 4 {
		t.Errorf("skipped animation channels = %d, want 4 in %+v", skipped, report.Skipped)
	}

	report = scenemodel.ExportReport{}
	lampOnly := scenemodel.GLBAnimation{Name: "lamp", Times: []float32{0, 1}, Pointers: []scenemodel.GLBPointerChannel{
		{Target: &scenemodel.GLBPointerTarget{Light: src.lamp, Path: "intensity"}, Values: vals},
	}}
	exportBytes(t, src.built, scenemodel.ExportOptions{Report: &report, Animations: []scenemodel.GLBAnimation{lampOnly}})
	if !slices.ContainsFunc(report.Skipped, func(s scenemodel.ExportSkipped) bool { return s.Kind == "animation_channel" && s.Target == "Lamp" }) {
		t.Errorf("a light pointer without Lights was not recorded: %+v", report.Skipped)
	}
	if len(report.LightIndex) != 0 || len(report.CameraIndex) != 0 {
		t.Errorf("without Lights and Cameras report lists lights %v and cameras %v", report.LightIndex, report.CameraIndex)
	}
}

// TestExportReportIndexMapsMatchFile checks that ExportReport.NodeIndex and MaterialIndex name, for every node and material the GLB holds, the source node and MaterialID it was written for (#5062).
func TestExportReportIndexMapsMatchFile(t *testing.T) {
	src := findPointerTargets(t, buildPointerTargetModel(t, pointerTargetModelDoc()))
	var report scenemodel.ExportReport
	data := exportBytes(t, src.built, scenemodel.ExportOptions{Lights: true, Cameras: true, Report: &report})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	nodeOf := make(map[int]*scene3d.Node, len(report.NodeIndex))
	for n, idx := range report.NodeIndex {
		if idx < 0 || idx >= len(doc.Nodes) || nodeOf[idx] != nil {
			t.Fatalf("NodeIndex[%q] = %d, out of range or listed twice", n.Name, idx)
		}
		nodeOf[idx] = n
	}
	for i, gn := range doc.Nodes {
		if n := nodeOf[i]; n == nil || n.Name != gn.Name {
			t.Errorf("node %d %q: NodeIndex lists %v", i, gn.Name, n)
		}
	}
	if _, ok := report.NodeIndex[src.nodes["Hidden"]]; ok {
		t.Errorf("NodeIndex lists the hidden node")
	}
	matOf := make(map[int]uint32, len(report.MaterialIndex))
	for id, idx := range report.MaterialIndex {
		if _, dup := matOf[idx]; dup || idx < 0 || idx >= len(doc.Materials) {
			t.Fatalf("MaterialIndex[%d] = %d, out of range or listed twice", id, idx)
		}
		matOf[idx] = id
	}
	names := make(map[uint32]string)
	for _, d := range src.built.Drawables {
		for i := range d.Parts {
			names[d.Parts[i].MaterialID] = d.Parts[i].MaterialExportName()
		}
	}
	for i, gm := range doc.Materials {
		id, ok := matOf[i]
		if !ok || names[id] != gm.Name {
			t.Errorf("material %d %q: MaterialIndex lists ID %d (%q), ok %v", i, gm.Name, id, names[id], ok)
		}
	}
	if len(doc.Materials) != 2 {
		t.Errorf("materials = %d, want 2 (Shared once for both nodes, and Glow)", len(doc.Materials))
	}
	if len(report.LightIndex) != 1 || len(report.CameraIndex) != 1 {
		t.Errorf("LightIndex %v, CameraIndex %v, want one each", report.LightIndex, report.CameraIndex)
	}
}

// TestExportGLBPointerTargetsMatchStringPointers checks that tracks naming their targets write the same bytes as the same tracks given as pointer strings holding the indices ExportReport lists, so string pointers keep exporting as before (#5062).
func TestExportGLBPointerTargetsMatchStringPointers(t *testing.T) {
	src := findPointerTargets(t, buildPointerTargetModel(t, pointerTargetModelDoc()))
	clip := pointerTargetClip(src)
	var report scenemodel.ExportReport
	// KeepNodes keeps the Socket node the string pointers cannot ask for.
	keepSocket := func(n *scene3d.Node) bool { return n.Name == "Socket" }
	opts := scenemodel.ExportOptions{Lights: true, Cameras: true, KeepNodes: keepSocket, Report: &report, Animations: []scenemodel.GLBAnimation{clip}}
	byTarget := exportBytes(t, src.built, opts)

	strs := clip
	strs.Pointers = slices.Clone(clip.Pointers)
	for i := range strs.Pointers {
		tg := strs.Pointers[i].Target
		var p string
		switch {
		case tg.MaterialID != nil:
			p = "/materials/" + strconv.Itoa(report.MaterialIndex[*tg.MaterialID])
		case tg.Light != nil:
			p = "/extensions/KHR_lights_punctual/lights/" + strconv.Itoa(report.LightIndex[tg.Light])
		case tg.Camera != nil:
			p = "/cameras/" + strconv.Itoa(report.CameraIndex[tg.Camera])
		case tg.Node != nil:
			p = "/nodes/" + strconv.Itoa(report.NodeIndex[tg.Node])
		}
		strs.Pointers[i].Pointer, strs.Pointers[i].Target = p+"/"+tg.Path, nil
	}
	opts.Animations = []scenemodel.GLBAnimation{strs}
	if byString := exportBytes(t, src.built, opts); !bytes.Equal(byTarget, byString) {
		t.Errorf("export with targets differs from export with the equivalent pointer strings")
	}
}

// TestExportGLBPointerTargetErrors checks that ExportGLB refuses a track with both Pointer and Target, a Target naming no object or two, and a Target whose Path is empty, absolute or badly escaped.
func TestExportGLBPointerTargetErrors(t *testing.T) {
	src := findPointerTargets(t, buildPointerTargetModel(t, pointerTargetModelDoc()))
	id := src.glowID
	for _, tc := range []struct {
		name    string
		pointer scenemodel.GLBPointerChannel
		want    string
	}{
		{"both", scenemodel.GLBPointerChannel{Pointer: "/materials/0/alphaCutoff", Target: &scenemodel.GLBPointerTarget{MaterialID: &id, Path: "alphaCutoff"}}, "both Pointer and Target"},
		{"none", scenemodel.GLBPointerChannel{Target: &scenemodel.GLBPointerTarget{Path: "alphaCutoff"}}, "exactly one"},
		{"two", scenemodel.GLBPointerChannel{Target: &scenemodel.GLBPointerTarget{MaterialID: &id, Light: src.lamp, Path: "alphaCutoff"}}, "exactly one"},
		{"empty path", scenemodel.GLBPointerChannel{Target: &scenemodel.GLBPointerTarget{MaterialID: &id}}, "Path"},
		{"absolute path", scenemodel.GLBPointerChannel{Target: &scenemodel.GLBPointerTarget{MaterialID: &id, Path: "/alphaCutoff"}}, "Path"},
		{"escape", scenemodel.GLBPointerChannel{Target: &scenemodel.GLBPointerTarget{MaterialID: &id, Path: "a~2"}}, "invalid ~ escape"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.pointer
			p.Values = []float32{0, 1}
			var buf bytes.Buffer
			err := scenemodel.ExportGLB(src.built, &buf, scenemodel.ExportOptions{Lights: true, Animations: []scenemodel.GLBAnimation{{Name: "bad", Times: []float32{0, 1}, Pointers: []scenemodel.GLBPointerChannel{p}}}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ExportGLB error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}
