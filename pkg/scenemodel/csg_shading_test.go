package scenemodel_test

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

func csgShadingReproYAML(vaseExtra, rodExtra string) string {
	return fmt.Sprintf(`version: 4
name: Vase
layers:
  - name: main
    objects:
      - id: cam
        "y": 0.3
        posZ: 1.2
        camera: {fov: 40, current: true}
      - id: sun
        "y": 3
        rotX: -0.9
        rotY: 0.4
        light: {kind: directional}
      - id: vase
        csg:
          shape: polygon
          mode: spin
          spinSides: 48
          points: [[0, 0], [0.12, 0], [0.16, 0.05], [0.18, 0.12], [0.16, 0.2], [0.1, 0.28], [0.08, 0.34], [0.1, 0.4], [0, 0.4]]%s
      - id: rod
        x: 0.4
        rotX: 1.5708
        csg: {shape: polygon, mode: depth, depth: 0.3, points: [[0.05, 0], [0.0354, 0.0354], [0, 0.05], [-0.0354, 0.0354], [-0.05, 0], [-0.0354, -0.0354], [0, -0.05], [0.0354, -0.0354]]%s}
`, vaseExtra, rodExtra)
}

func drawableMeshByID(t *testing.T, built *scenemodel.Built, id string) render3d.Mesh {
	t.Helper()
	for _, d := range built.Drawables {
		if d.Object == id {
			if len(d.Parts) == 0 {
				t.Fatalf("drawable %q has no parts", id)
			}
			return d.Parts[0].Mesh
		}
	}
	t.Fatalf("drawable %q not found", id)
	return render3d.Mesh{}
}

func TestCSGShadingCacheInvalidationAndBakeGLB(t *testing.T) {
	scenemodel.ClearCSGCache()

	parseAndBuild := func(raw string) (*sceneformat.SceneDoc, *scenemodel.Built) {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return doc, built
	}

	// Omitting shading vs explicit shading: auto must produce byte-identical meshes and GLB output.
	docOmit, builtOmit := parseAndBuild(csgShadingReproYAML("", ""))
	docAuto, builtAuto := parseAndBuild(csgShadingReproYAML("\n          shading: auto", ", shading: auto"))

	meshOmit := drawableMeshByID(t, builtOmit, "vase")
	meshAuto := drawableMeshByID(t, builtAuto, "vase")
	if !slices.Equal(meshOmit.Positions, meshAuto.Positions) ||
		!slices.Equal(meshOmit.Normals, meshAuto.Normals) ||
		!slices.Equal(meshOmit.UVs, meshAuto.UVs) ||
		!slices.Equal(meshOmit.Indices, meshAuto.Indices) {
		t.Fatal("shading: auto mesh differs from omitted shading")
	}

	glbOmit, _, err := scenemodel.BakeCSG(docOmit, "vase", nil)
	if err != nil {
		t.Fatalf("BakeCSG(omitted): %v", err)
	}
	glbAuto, _, err := scenemodel.BakeCSG(docAuto, "vase", nil)
	if err != nil {
		t.Fatalf("BakeCSG(auto): %v", err)
	}
	if !bytes.Equal(glbOmit, glbAuto) {
		t.Fatal("BakeCSG GLB differs between omitted shading and shading: auto")
	}

	// Smooth and flat must invalidate the cache and write different normals into both Build and BakeCSG.
	docSmooth45, builtSmooth45 := parseAndBuild(csgShadingReproYAML("\n          shading: smooth\n          smoothAngle: 45", ", shading: smooth, smoothAngle: 60"))
	docFlat, builtFlat := parseAndBuild(csgShadingReproYAML("\n          shading: flat", ", shading: flat"))

	meshSmooth45 := drawableMeshByID(t, builtSmooth45, "vase")
	meshFlat := drawableMeshByID(t, builtFlat, "vase")
	if slices.Equal(meshSmooth45.Normals, meshOmit.Normals) {
		t.Fatal("smooth vase reused auto normals")
	}
	if slices.Equal(meshFlat.Normals, meshOmit.Normals) || slices.Equal(meshFlat.Normals, meshSmooth45.Normals) {
		t.Fatal("flat vase did not produce distinct normals")
	}

	glbSmooth45, _, err := scenemodel.BakeCSG(docSmooth45, "vase", nil)
	if err != nil {
		t.Fatalf("BakeCSG(smooth): %v", err)
	}
	glbFlat, _, err := scenemodel.BakeCSG(docFlat, "vase", nil)
	if err != nil {
		t.Fatalf("BakeCSG(flat): %v", err)
	}
	if bytes.Equal(glbSmooth45, glbOmit) || bytes.Equal(glbFlat, glbOmit) || bytes.Equal(glbFlat, glbSmooth45) {
		t.Fatal("BakeCSG GLB did not reflect shading changes")
	}
	// Verify baked smooth GLB loads cleanly and carries the recomputed normals.
	parsedGLB, err := gltf.Load(glbSmooth45, nil)
	if err != nil {
		t.Fatalf("gltf.Load(smooth GLB): %v", err)
	}
	if len(parsedGLB.Meshes) != 1 || len(parsedGLB.Meshes[0].Primitives) != 1 {
		t.Fatalf("unexpected smooth GLB structure: %d meshes", len(parsedGLB.Meshes))
	}
	if !slices.Equal(parsedGLB.Meshes[0].Primitives[0].Normals, meshSmooth45.Normals) {
		t.Fatal("baked smooth GLB normals do not match Build normals")
	}

	// Changing smoothAngle from default 30 to 60 on the octagonal rod must invalidate the cache.
	_, builtRod30 := parseAndBuild(csgShadingReproYAML("", ", shading: smooth"))
	_, builtRod60 := parseAndBuild(csgShadingReproYAML("", ", shading: smooth, smoothAngle: 60"))
	rod30 := drawableMeshByID(t, builtRod30, "rod")
	rod60 := drawableMeshByID(t, builtRod60, "rod")
	if slices.Equal(rod30.Normals, rod60.Normals) {
		t.Fatal("octagonal rod cache did not invalidate between smoothAngle 30 and 60")
	}
	if len(rod60.Positions) >= len(rod30.Positions) {
		t.Fatalf("60deg smooth rod verts = %d, expected fewer than 30deg faceted rod verts = %d", len(rod60.Positions), len(rod30.Positions))
	}
}

func TestCSGShadingBooleanAndFlatCylinderInScene(t *testing.T) {
	scenemodel.ClearCSGCache()
	const raw = `version: 4
layers:
  - name: main
    objects:
      - id: hex_pillar
        csg: {shape: cylinder, radius: 1, height: 2, segments: 6, shading: flat}
      - id: drilled_box
        x: 4
        csg: {shading: smooth}
        children:
          - id: block
            csg: {shape: box, size: [2, 2, 2]}
          - id: bore
            csg: {shape: cylinder, radius: 0.5, height: 3, segments: 24, op: subtract}
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Flat 6-segment cylinder: every triangle has unshared vertices and uniform face normal, 6 distinct side normals.
	hex := drawableMeshByID(t, built, "hex_pillar")
	if len(hex.Positions) != len(hex.Indices) {
		t.Fatalf("flat hex cylinder verts=%d indices=%d, want unshared", len(hex.Positions), len(hex.Indices))
	}
	var sideNormals []math3d.Vec3
	for i := 0; i+2 < len(hex.Indices); i += 3 {
		n0 := hex.Normals[hex.Indices[i]]
		if math.Abs(float64(n0.Y)) < 0.5 {
			seen := false
			for _, s := range sideNormals {
				if s.ApproxEqual(n0, 1e-4) {
					seen = true
					break
				}
			}
			if !seen {
				sideNormals = append(sideNormals, n0)
			}
		}
	}
	if len(sideNormals) != 6 {
		t.Fatalf("flat hex cylinder side normals = %d, want 6", len(sideNormals))
	}

	// Drilled box with smooth at default 30°: outer box corners stay sharp (3 orthogonal normals), bore wall smooths.
	drilled := drawableMeshByID(t, built, "drilled_box")
	cornerNormals := make(map[[3]int][]math3d.Vec3)
	for i, p := range drilled.Positions {
		if math.Abs(float64(p.X)) > 0.99 && math.Abs(float64(p.Y)) > 0.99 && math.Abs(float64(p.Z)) > 0.99 {
			key := [3]int{int(math.Round(float64(p.X))), int(math.Round(float64(p.Y))), int(math.Round(float64(p.Z)))}
			n := drilled.Normals[i]
			seen := false
			for _, ex := range cornerNormals[key] {
				if ex.ApproxEqual(n, 1e-4) {
					seen = true
					break
				}
			}
			if !seen {
				cornerNormals[key] = append(cornerNormals[key], n)
			}
		}
	}
	if len(cornerNormals) != 8 {
		t.Fatalf("drilled box outer corners = %d, want 8", len(cornerNormals))
	}
	for k, ns := range cornerNormals {
		if len(ns) != 3 {
			t.Fatalf("drilled box corner %v has %d normals, want 3 sharp faces", k, len(ns))
		}
	}
}

// TestCSGShadingGoldenRenders renders the issue #3196 repro scene (spun vase + octagonal rod) on the software GPU for auto, smooth and flat shading and compares each against testdata/golden/csg_shading_{auto,smooth,flat}.png. UPDATE_GOLDEN=1 rewrites the references.
func TestCSGShadingGoldenRenders(t *testing.T) {
	const w, h = 160, 120
	cases := []struct {
		name      string
		golden    string
		vaseExtra string
		rodExtra  string
	}{
		{
			name:   "auto",
			golden: "csg_shading_auto",
		},
		{
			name:      "smooth",
			golden:    "csg_shading_smooth",
			vaseExtra: "\n          shading: smooth\n          smoothAngle: 45",
			rodExtra:  ", shading: smooth, smoothAngle: 60",
		},
		{
			name:      "flat",
			golden:    "csg_shading_flat",
			vaseExtra: "\n          shading: flat",
			rodExtra:  ", shading: flat",
		},
	}

	rendered := make(map[string][]byte, len(cases))
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(csgShadingReproYAML(tc.vaseExtra, tc.rodExtra)))
			if err != nil {
				t.Fatalf("Parse(%s): %v", tc.name, err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatalf("Build(%s): %v", tc.name, err)
			}
			cam, ok := built.ActiveCamera(float32(w) / h)
			if !ok {
				t.Fatal("no active camera")
			}
			img := renderSceneWithCamera(t, built, w, h, cam)
			assertReference(t, gametest.GoldenPath("", tc.golden), img)
			rendered[tc.name] = slices.Clone(img.Pix)
		})
	}

	if bytes.Equal(rendered["auto"], rendered["smooth"]) {
		t.Fatal("auto and smooth renders are identical")
	}
	if bytes.Equal(rendered["auto"], rendered["flat"]) {
		t.Fatal("auto and flat renders are identical")
	}
	if bytes.Equal(rendered["smooth"], rendered["flat"]) {
		t.Fatal("smooth and flat renders are identical")
	}
}

func TestCSGShadingOnTextPrimitive(t *testing.T) {
	scenemodel.ClearCSGCache()
	buildText := func(extra string) render3d.Mesh {
		t.Helper()
		raw := fmt.Sprintf(`version: 4
layers:
  - name: main
    objects:
      - id: letter
        csg:
          shape: text
          text: "O"
          fontSize: 1
          depth: 0.2
          segments: 6%s
`, extra)
		doc, err := sceneformat.Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse(%q): %v", extra, err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build(%q): %v", extra, err)
		}
		return drawableMeshByID(t, built, "letter")
	}

	autoMesh := buildText("")
	smoothMesh := buildText("\n          shading: smooth\n          smoothAngle: 45")
	flatMesh := buildText("\n          shading: flat")

	if err := smoothMesh.Validate(); err != nil {
		t.Fatalf("smooth text Validate: %v", err)
	}
	if err := flatMesh.Validate(); err != nil {
		t.Fatalf("flat text Validate: %v", err)
	}
	if slices.Equal(smoothMesh.Normals, autoMesh.Normals) {
		t.Fatal("smooth shading on text primitive produced identical normals to auto")
	}
	if len(flatMesh.Positions) != len(flatMesh.Indices) {
		t.Fatalf("flat text verts=%d indices=%d, want unshared", len(flatMesh.Positions), len(flatMesh.Indices))
	}
	// Smooth text keeps front/back caps (±Z) sharp while smoothing curved side walls.
	var hasCap, hasSide bool
	for _, n := range smoothMesh.Normals {
		if math.Abs(float64(n.Z)) > 0.999 {
			hasCap = true
		} else if math.Abs(float64(n.Z)) < 1e-3 {
			hasSide = true
		} else {
			t.Fatalf("smooth text blended cap and side normal: %v", n)
		}
	}
	if !hasCap || !hasSide {
		t.Fatalf("smooth text missing cap (%v) or side (%v) normals", hasCap, hasSide)
	}
}
