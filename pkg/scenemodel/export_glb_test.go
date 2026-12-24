package scenemodel_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
)

const exportReproSceneYAML = `version: 2
name: ExportDemo
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 6
        scaleZ: 6
        mesh: plane
      - id: arm
        x: -1
        "y": 0.5
        rotY: 0.4
        mesh: box
        children:
          - id: hand
            "y": 1
            mesh: sphere
`

func assertExportVec3Near(t *testing.T, label string, got, want math3d.Vec3, tol float64) {
	t.Helper()
	if !(math.Abs(float64(got.X-want.X)) <= tol) ||
		!(math.Abs(float64(got.Y-want.Y)) <= tol) ||
		!(math.Abs(float64(got.Z-want.Z)) <= tol) {
		t.Fatalf("%s = %v, want %v (tol %g)", label, got, want, tol)
	}
}

func assertExportQuatNear(t *testing.T, label string, got, want math3d.Quat, tol float64) {
	t.Helper()
	gn := got.Norm()
	wn := want.Norm()
	dot := math.Abs(float64(gn.X*wn.X + gn.Y*wn.Y + gn.Z*wn.Z + gn.W*wn.W))
	if !(1-dot <= tol) {
		t.Fatalf("%s = %v, want %v (1-|dot|=%g > %g)", label, gn, wn, 1-dot, tol)
	}
}

func assertExportTransformNear(t *testing.T, label string, got, want math3d.Transform, tol float64) {
	t.Helper()
	assertExportVec3Near(t, label+" pos", got.Pos, want.Pos, tol)
	assertExportQuatNear(t, label+" rot", got.Rot, want.Rot, tol)
	assertExportVec3Near(t, label+" scale", got.Scale, want.Scale, tol)
}

func exportBytes(t *testing.T, b *scenemodel.Built, opts scenemodel.ExportOptions) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := scenemodel.ExportGLB(b, &buf, opts); err != nil {
		t.Fatalf("ExportGLB: %v", err)
	}
	return buf.Bytes()
}

func encodeTestJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

// TestExportGLBReproScene verifies the minimal repro scene from #3273: nodes
// floor, arm, and hand (hand a child of arm) round-trip through gltf.Load with
// matching local transforms within 1e-6 and one mesh per distinct MeshID.
func TestExportGLBReproScene(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(exportReproSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	if report.Nodes != 3 || report.Meshes != 3 || report.Materials != 1 || report.Textures != 0 {
		t.Fatalf("report = %+v, want 3 nodes, 3 meshes, 1 material, 0 textures", report)
	}
	if len(report.Skipped) != 0 {
		t.Fatalf("unexpected skipped entries: %+v", report.Skipped)
	}

	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(loaded.Nodes) != 3 {
		t.Fatalf("len(loaded.Nodes) = %d, want 3", len(loaded.Nodes))
	}
	if len(loaded.Meshes) != built.Meshes {
		t.Fatalf("len(loaded.Meshes) = %d, want built.Meshes (%d)", len(loaded.Meshes), built.Meshes)
	}

	byName := make(map[string]int, len(loaded.Nodes))
	for i, n := range loaded.Nodes {
		byName[n.Name] = i
	}
	floorIdx, okF := byName["floor"]
	armIdx, okA := byName["arm"]
	handIdx, okH := byName["hand"]
	if !okF || !okA || !okH {
		t.Fatalf("nodes = %v, want floor, arm, hand", byName)
	}
	if loaded.Nodes[floorIdx].Name != "floor" || loaded.Nodes[armIdx].Name != "arm" || loaded.Nodes[handIdx].Name != "hand" {
		t.Fatalf("unexpected node names")
	}
	if loaded.Nodes[handIdx].Parent != armIdx {
		t.Fatalf("hand parent = %d, want arm (%d)", loaded.Nodes[handIdx].Parent, armIdx)
	}
	if loaded.Nodes[floorIdx].Parent != -1 || loaded.Nodes[armIdx].Parent != -1 {
		t.Fatalf("root parents = floor:%d arm:%d, want -1", loaded.Nodes[floorIdx].Parent, loaded.Nodes[armIdx].Parent)
	}
	for _, id := range []string{"floor", "arm", "hand"} {
		gn := &loaded.Nodes[byName[id]]
		assertExportTransformNear(t, id, gn.Transform(), built.Objects[id].Local, 1e-6)
	}
}

// TestExportGLBMeshSharingAndAccessorReuse verifies that drawables sharing the
// same (MeshID, MaterialID) share one glTF mesh, and drawables sharing MeshID
// with different materials reuse the same binary geometry accessors.
func TestExportGLBMeshSharingAndAccessorReuse(t *testing.T) {
	fsys := fstest.MapFS{
		"materials/red.material.yaml":  {Data: []byte("type: material\nversion: 1\nname: Red\nbaseColor: '#cc2222'\nroughness: 0.7\n")},
		"materials/blue.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Blue\nbaseColor: '#2244cc'\nroughness: 0.4\n")},
	}
	const sceneYAML = `version: 2
layers:
  - name: world
    objects:
      - id: box_red_1
        mesh: box
        material: materials/red.material.yaml
      - id: box_red_2
        x: 2
        mesh: box
        material: materials/red.material.yaml
      - id: box_blue
        x: 4
        mesh: box
        material: materials/blue.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	data := exportBytes(t, built, scenemodel.ExportOptions{})
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(loaded.Nodes) != 3 {
		t.Fatalf("nodes = %d, want 3", len(loaded.Nodes))
	}
	if loaded.Nodes[0].Mesh != loaded.Nodes[1].Mesh {
		t.Fatalf("box_red_1 mesh %d != box_red_2 mesh %d, want shared glTF mesh", loaded.Nodes[0].Mesh, loaded.Nodes[1].Mesh)
	}
	if loaded.Nodes[0].Mesh == loaded.Nodes[2].Mesh {
		t.Fatalf("box_red and box_blue share mesh %d, want distinct glTF meshes for distinct materials", loaded.Nodes[0].Mesh)
	}
	if len(loaded.Meshes) != 2 {
		t.Fatalf("meshes = %d, want 2", len(loaded.Meshes))
	}
	// Both glTF meshes must reference the exact same POSITION/NORMAL/TEXCOORD_0 accessors (no duplicate vertex data).
	p0 := loaded.Meshes[0].Primitives[0]
	p1 := loaded.Meshes[1].Primitives[0]
	for _, attr := range []string{"POSITION", "NORMAL", "TEXCOORD_0"} {
		if p0.Attributes[attr] != p1.Attributes[attr] {
			t.Fatalf("attribute %s accessor differs (%d vs %d), want shared accessor for same MeshID", attr, p0.Attributes[attr], p1.Attributes[attr])
		}
	}
}

// buildCompositeExportScene constructs a scene combining primitives, a CSG object, a glTF model (crate.glb), and a GridMap of a two-part tile, one cell mirrored, plus PNG and JPEG textures. The grid map's library is the crate with an unrotated lid, so every tile part's transform is exact and the golden bytes are the same on amd64 and arm64.
func buildCompositeExportScene(t *testing.T) (*sceneformat.SceneDoc, *scenemodel.Assets, *scenemodel.Built) {
	t.Helper()
	scenemodel.ClearCSGCache()
	jpegTex := encodeTestJPEG(t, ktx2CheckerImage(8, color.NRGBA{R: 210, G: 70, B: 50, A: 255}, color.NRGBA{R: 50, G: 130, B: 200, A: 255}))
	gridYAML := `version: 1
name: Tiles
cellSize: [2, 2, 2]
meshLibrary: models/kit.glb
boxes:
  - min: [0, 0, 0]
    max: [1, 0, 0]
    tile: Crate
cells:
  - at: [0, 1, 0]
    tile: Crate
    orientation: 28
`
	fsys := fstest.MapFS{
		"models/crate.glb":                 {Data: crateGLB(t)},
		"models/kit.glb":                   {Data: crateGLBWithLidRotation(t, nil)},
		"levels/tiles.gridmap.yaml":        {Data: []byte(gridYAML)},
		"textures/checker.png":             {Data: checkerPNG(t)},
		"textures/stripe.jpg":              {Data: jpegTex},
		"materials/floor.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Floor\ntexture: textures/checker.png\nroughness: 0.85\nuv:\n  scale: [2, 2]\n  offset: [0.25, 0]\n")},
		"materials/jpg.material.yaml":      {Data: []byte("type: material\nversion: 1\nname: JpgMat\ntexture: textures/stripe.jpg\nmetallic: 0.1\nroughness: 0.5\nfilter: nearest\nrepeat: false\n")},
		"materials/glass.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Glass\nbaseColor: '#88ccff'\nopacity: 0.45\nroughness: 0.15\ndoubleSided: true\n")},
		"materials/emissive.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Glow\nbaseColor: '#222222'\nemissive: '#ff8822'\nroughness: 0.4\n")},
		"materials/csg_a.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: CSGA\nbaseColor: '#d9d2c5'\nroughness: 0.9\n")},
		"materials/csg_b.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: CSGB\nbaseColor: '#c96f4b'\nroughness: 0.6\n")},
	}
	const sceneYAML = `version: 4
name: CompositeExport
layers:
  - name: world
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
        material: materials/floor.material.yaml
      - id: sphere_jpg
        x: -2.2
        "y": 0.6
        posZ: 0.8
        mesh: sphere
        material: materials/jpg.material.yaml
      - id: glass_pane
        x: 2.2
        "y": 0.8
        posZ: 1.0
        rotY: -0.35
        scaleX: 1.2
        scaleY: 1.4
        scaleZ: 0.15
        mesh: box
        material: materials/glass.material.yaml
      - id: glow_pillar
        x: -2.4
        "y": 0.5
        posZ: -1.8
        mesh: cylinder
        material: materials/emissive.material.yaml
      - id: crate_model
        x: 0.1
        "y": 0.5
        posZ: 0.4
        rotY: 0.45
        model: models/crate.glb
      - id: csg_arch
        x: 2.0
        "y": 0.75
        posZ: -1.5
        csg:
          op: union
        children:
          - id: block
            csg: {shape: box, size: [1.6, 1.5, 1.0]}
            material: materials/csg_a.material.yaml
          - id: cutout
            csg: {shape: box, size: [0.8, 0.9, 1.4], op: subtract}
            material: materials/csg_b.material.yaml
            "y": -0.2
      - id: tile_grid
        x: -1.0
        "y": 0.5
        posZ: -3.5
        scaleX: 0.45
        scaleY: 0.45
        scaleZ: 0.45
        gridMap: levels/tiles.gridmap.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	assets := scenemodel.NewAssets(fsys)
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return doc, assets, built
}

type gltfValidatorReportFile struct {
	ValidatorVersion string                           `json:"validatorVersion"`
	Files            map[string]gltfValidatorFileItem `json:"files"`
}

type gltfValidatorFileItem struct {
	SHA256      string `json:"sha256"`
	ByteLength  int    `json:"byteLength"`
	NumErrors   int    `json:"numErrors"`
	NumWarnings int    `json:"numWarnings"`
}

// TestExportGLBDeterminismGoldenAndValidatorReport verifies byte-identical deterministic output across repeated exports and fresh builds, checks golden GLB fixtures covering primitives, CSG, glTF model, GridMap, code-built morph targets (#3806), sparse morph target accessors (#3886), three UV sets (#4075), KHR_materials_variants (#4077), morph delta accessors shared between targets and meshes (#4111) and the specular, anisotropy, iridescence and dispersion material extensions (#4088), and verifies the committed Khronos glTF-Validator report matches their SHA-256 hashes with zero errors and zero warnings.
func TestExportGLBDeterminismGoldenAndValidatorReport(t *testing.T) {
	reproDoc, err := sceneformat.Parse([]byte(exportReproSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	reproBuilt, err := scenemodel.Build(reproDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	reproGLB1 := exportBytes(t, reproBuilt, scenemodel.ExportOptions{})
	reproGLB2 := exportBytes(t, reproBuilt, scenemodel.ExportOptions{})
	if !bytes.Equal(reproGLB1, reproGLB2) {
		t.Fatal("ExportGLB(repro) is not byte-identical across repeated calls")
	}

	_, _, compBuilt1 := buildCompositeExportScene(t)
	_, _, compBuilt2 := buildCompositeExportScene(t)
	compGLB1 := exportBytes(t, compBuilt1, scenemodel.ExportOptions{})
	compGLB2 := exportBytes(t, compBuilt1, scenemodel.ExportOptions{})
	compGLB3 := exportBytes(t, compBuilt2, scenemodel.ExportOptions{})
	if !bytes.Equal(compGLB1, compGLB2) {
		t.Fatal("ExportGLB(composite) is not byte-identical across repeated calls on same Built")
	}
	if !bytes.Equal(compGLB1, compGLB3) {
		t.Fatal("ExportGLB(composite) is not byte-identical across independent Builds")
	}

	morphBuilt, morphHead, _ := buildCodeMorphScene(t)
	if err := morphHead.SetMorphWeights([]float32{0.5, 0}); err != nil {
		t.Fatal(err)
	}

	sparseBuilt, _ := buildSparseMorphScene(t, render3d.Mesh{})
	sharedBuilt, _, _ := buildSharedMorphScene(t)

	fixtures := map[string][]byte{
		"repro.glb":           reproGLB1,
		"composite.glb":       compGLB1,
		"morph_targets.glb":   exportBytes(t, morphBuilt, scenemodel.ExportOptions{}),
		"morph_sparse.glb":    exportBytes(t, sparseBuilt, scenemodel.ExportOptions{}),
		"morph_shared.glb":    exportBytes(t, sharedBuilt, scenemodel.ExportOptions{}),
		"meshopt.glb":         exportBytes(t, compBuilt1, scenemodel.ExportOptions{Meshopt: &gltf.MeshoptOptions{}}),
		"uv_sets.glb":         exportBytes(t, uvSetsBuilt("quad", uvSetQuad(0, 1, 2)), scenemodel.ExportOptions{}),
		"variants.glb":        exportBytes(t, buildVariantsScene(t, variantsGLB(t), ""), scenemodel.ExportOptions{}),
		"material_layers.glb": exportBytes(t, buildMaterialLayersScene(t), scenemodel.ExportOptions{}),
	}
	exportDir := filepath.Join("testdata", "export")
	if gametest.ShouldUpdateGolden() {
		if err := os.MkdirAll(exportDir, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, data := range fixtures {
			if err := os.WriteFile(filepath.Join(exportDir, name), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return
	}

	reportPath := filepath.Join(exportDir, "validator_report.json")
	rawReport, err := os.ReadFile(reportPath)
	if err != nil {
		t.Fatalf("read %s: %v", reportPath, err)
	}
	var report gltfValidatorReportFile
	if err := json.Unmarshal(rawReport, &report); err != nil {
		t.Fatalf("parse %s: %v", reportPath, err)
	}
	if report.ValidatorVersion == "" {
		t.Fatalf("%s missing validatorVersion", reportPath)
	}

	for name, got := range fixtures {
		p := filepath.Join(exportDir, name)
		want, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v (UPDATE_GOLDEN=1 writes it)", p, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s differs from exported bytes (got sha256=%s, want sha256=%s)", name, sha256Hex(got), sha256Hex(want))
		}
		entry, ok := report.Files[name]
		if !ok {
			t.Fatalf("%s missing entry for %s", reportPath, name)
		}
		gotHash := sha256Hex(got)
		if entry.SHA256 != gotHash || entry.ByteLength != len(got) {
			t.Fatalf("%s entry for %s is stale (report sha256=%s len=%d, actual sha256=%s len=%d); re-run Khronos gltf-validator", reportPath, name, entry.SHA256, entry.ByteLength, gotHash, len(got))
		}
		if entry.NumErrors != 0 || entry.NumWarnings != 0 {
			t.Fatalf("Khronos gltf-validator reported errors=%d warnings=%d for %s", entry.NumErrors, entry.NumWarnings, name)
		}
		if _, err := gltf.Load(got, nil); err != nil {
			t.Fatalf("gltf.Load(%s): %v", name, err)
		}
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// TestExportGLBAfterTimelineSeek verifies that exporting after
// cutscene.TimelinePlayer.Seek writes the posed transform, not the authored one.
func TestExportGLBAfterTimelineSeek(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(exportReproSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	authoredArm := built.Objects["arm"].Local

	c, err := cutscene.Parse([]byte(`version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: arm
    clips:
      - {start: 0s, duration: 2s, action: move3d, toPos: [3, 2, -1], toRot: [0, 90, 30], toScale: [1.5, 2.0, 0.75]}
`))
	if err != nil {
		t.Fatalf("cutscene.Parse: %v", err)
	}
	player, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	player.Seek(time.Second)

	posedArm := built.Objects["arm"].Local
	if posedArm == authoredArm {
		t.Fatal("TimelinePlayer.Seek did not move arm")
	}

	data := exportBytes(t, built, scenemodel.ExportOptions{})
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	var armNode *gltf.Node
	for i := range loaded.Nodes {
		if loaded.Nodes[i].Name == "arm" {
			armNode = &loaded.Nodes[i]
			break
		}
	}
	if armNode == nil {
		t.Fatal("exported GLB missing arm node")
	}
	assertExportTransformNear(t, "posed arm", armNode.Transform(), posedArm, 1e-6)
	if !(math.Abs(float64(armNode.Translation.X-authoredArm.Pos.X)) >= 0.1) {
		t.Fatalf("exported arm translation %v still matches authored %v", armNode.Translation, authoredArm.Pos)
	}
}

// TestExportGLBRoundTripRender verifies that placing an exported GLB in a new
// scene with model: renders an image matching both the original scene's render
// and the golden reference within the package's golden tolerance.
func TestExportGLBRoundTripRender(t *testing.T) {
	_, _, origBuilt := buildCompositeExportScene(t)
	origImg, _ := renderLevel(t, origBuilt)
	assertReference(t, gametest.GoldenPath("", "export_roundtrip"), origImg)

	exportedGLB := exportBytes(t, origBuilt, scenemodel.ExportOptions{})

	rtFS := fstest.MapFS{
		"models/exported.glb": {Data: exportedGLB},
	}
	rtDoc, err := sceneformat.Parse([]byte(`version: 4
name: RoundTrip
layers:
  - name: world
    objects:
      - id: imported
        model: models/exported.glb
`))
	if err != nil {
		t.Fatal(err)
	}
	rtBuilt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(rtFS))
	if err != nil {
		t.Fatalf("Build round-trip scene: %v", err)
	}
	rtImg, _ := renderLevel(t, rtBuilt)
	assertReference(t, gametest.GoldenPath("", "export_roundtrip"), rtImg)
	assertImagesWithinTolerance(t, "round-trip vs original", rtImg, origImg, 3, 0.005)

	// Flattened export must also render identically when placed as a model.
	flatGLB := exportBytes(t, origBuilt, scenemodel.ExportOptions{Flatten: true})
	flatFS := fstest.MapFS{"models/flat.glb": {Data: flatGLB}}
	flatDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: imported
        model: models/flat.glb
`))
	if err != nil {
		t.Fatal(err)
	}
	flatBuilt, err := scenemodel.Build(flatDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(flatFS))
	if err != nil {
		t.Fatalf("Build flattened round-trip scene: %v", err)
	}
	flatImg, _ := renderLevel(t, flatBuilt)
	assertImagesWithinTolerance(t, "flattened round-trip vs original", flatImg, origImg, 3, 0.005)
}

func assertImagesWithinTolerance(t *testing.T, label string, got, want *image.RGBA, channelTol int, maxRatio float64) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("%s: bounds %v != %v", label, got.Bounds(), want.Bounds())
	}
	b := got.Bounds()
	total := b.Dx() * b.Dy()
	mismatched := 0
	maxDiff := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := got.RGBAAt(x, y)
			c := want.RGBAAt(x, y)
			d := 0
			for _, v := range [...]int{
				int(a.R) - int(c.R),
				int(a.G) - int(c.G),
				int(a.B) - int(c.B),
				int(a.A) - int(c.A),
			} {
				d = max(d, v, -v)
			}
			if d > maxDiff {
				maxDiff = d
			}
			if d > channelTol {
				mismatched++
			}
		}
	}
	ratio := float64(mismatched) / float64(total)
	if !(ratio <= maxRatio) {
		t.Fatalf("%s: %d/%d pixels (%.4f > %.4f) exceed channel tolerance %d (max diff %d)", label, mismatched, total, ratio, maxRatio, channelTol, maxDiff)
	}
}

// TestExportGLBMaterialsTexturesSamplersAndSkippedReport verifies PBR factors,
// HDR emissive strength, alpha modes, double-sidedness, PNG/JPEG embedding,
// samplers, TANGENT/COLOR_0 export, and skipped reporting for KTX2 textures,
// other material maps, custom shaders, and out-of-scope scene objects.
func TestExportGLBMaterialsTexturesSamplersAndSkippedReport(t *testing.T) {
	pngBytes := checkerPNG(t)
	ktxBytes := encodeTestKTX2(t, ktx2CheckerImage(4, color.NRGBA{R: 255, G: 0, B: 0, A: 255}, color.NRGBA{R: 0, G: 255, B: 0, A: 255}), ktx2.FormatUASTC, true, false, "")
	fsys := fstest.MapFS{
		"textures/albedo.png":               {Data: pngBytes},
		"textures/normal.png":               {Data: pngBytes},
		"textures/orm.png":                  {Data: pngBytes},
		"textures/emissive.png":             {Data: pngBytes},
		"textures/compressed.ktx2":          {Data: ktxBytes},
		"materials/full_maps.material.yaml": {Data: []byte("type: material\nversion: 1\nname: FullMaps\ntexture: textures/albedo.png\nnormalMap:\n  texture: textures/normal.png\n  scale: 0.8\normMap: textures/orm.png\nemissiveMap:\n  texture: textures/emissive.png\n  strength: 2.5\nmetallic: 0.3\nroughness: 0.6\ndoubleSided: true\nfilter: nearest\nrepeat: false\n")},
		"materials/ktx_only.material.yaml":  {Data: []byte("type: material\nversion: 1\nname: KtxOnly\ntexture: textures/compressed.ktx2\nroughness: 0.5\n")},
		"materials/shader.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Custom\nshader: shaders/custom.wgsl\n")},
		"shaders/custom.wgsl":               {Data: []byte("struct VertexIn { @location(0) pos: vec3<f32>, @location(1) normal: vec3<f32>, @location(2) uv: vec2<f32> }\n@vertex fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> { return camera.view_proj * vec4<f32>(in.pos, 1.0); }\n@fragment fn fs_main() -> @location(0) vec4<f32> { return vec4<f32>(1.0, 0.0, 1.0, 1.0); }\n")},
	}
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: sun
        rotX: -1.0
        light: {kind: directional, intensity: 2}
      - id: cam
        "y": 2
        posZ: 5
        camera: {projection: perspective, fov: 50, current: true}
      - id: full_box
        mesh: box
        material: materials/full_maps.material.yaml
      - id: ktx_box
        x: 2
        mesh: box
        material: materials/ktx_only.material.yaml
      - id: shader_box
        x: 4
        mesh: box
        material: materials/shader.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Inject an AlphaMask part with explicit TANGENT and VertexColors to verify both attributes and MASK alphaCutoff.
	maskNode := scene3d.NewNode("mask_tri")
	maskNode.SetPosition(math3d.Vec3{X: 6})
	_ = built.Layers["world"].AddChild(maskNode)
	triMesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
		Tangents:  []math3d.Vec4{{X: 1, W: 1}, {X: 1, W: 1}, {X: 1, W: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	maskDrawable := &scenemodel.Drawable{
		Node:   maskNode,
		Object: "mask_tri",
		Parts: []scenemodel.Part{{
			Mesh:         triMesh,
			VertexColors: []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: 0.5}, {Z: 1, W: 1}},
			MeshID:       99,
			MaterialID:   99,
			Material: scenemodel.Material{
				BaseColor:   math3d.Vec4{X: 0.8, Y: 0.6, Z: 0.4, W: 0.9},
				Metallic:    0.25,
				Roughness:   0.75,
				AlphaMode:   render3d.AlphaMask,
				AlphaCutoff: 0.35,
				DoubleSided: true,
			},
		}},
	}
	built.Drawables = append(built.Drawables, maskDrawable)

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})

	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(loaded.Materials) != 4 {
		t.Fatalf("materials = %d, want 4", len(loaded.Materials))
	}

	// Material 0: FullMaps — base color, normal, ORM (metallicRoughness + occlusion), and emissive PNGs embedded, nearest + clamp-to-edge sampler, HDR emissive strength 2.5.
	m0 := loaded.Materials[0]
	if m0.BaseColorTexture == nil {
		t.Fatal("FullMaps missing baseColorTexture")
	}
	if m0.NormalTexture == nil {
		t.Fatal("FullMaps missing normalTexture")
	}
	if !(math.Abs(float64(m0.NormalTexture.Scale-0.8)) <= 1e-5) {
		t.Fatalf("FullMaps normalTexture.scale = %v, want 0.8", m0.NormalTexture.Scale)
	}
	if m0.MetallicRoughnessTexture == nil {
		t.Fatal("FullMaps missing metallicRoughnessTexture")
	}
	if m0.OcclusionTexture == nil {
		t.Fatal("FullMaps missing occlusionTexture")
	}
	if !(math.Abs(float64(m0.OcclusionTexture.Strength-1)) <= 1e-5) {
		t.Fatalf("FullMaps occlusionTexture.strength = %v, want 1", m0.OcclusionTexture.Strength)
	}
	if m0.MetallicRoughnessTexture.TextureIndex != m0.OcclusionTexture.TextureIndex {
		t.Fatalf("FullMaps ORM metallicRoughness texture %d != occlusion texture %d, want shared texture", m0.MetallicRoughnessTexture.TextureIndex, m0.OcclusionTexture.TextureIndex)
	}
	if m0.EmissiveTexture == nil {
		t.Fatal("FullMaps missing emissiveTexture")
	}
	if !m0.DoubleSided {
		t.Fatal("FullMaps doubleSided = false, want true")
	}
	if !(math.Abs(float64(m0.MetallicFactor-0.3)) <= 1e-5) || !(math.Abs(float64(m0.RoughnessFactor-0.6)) <= 1e-5) {
		t.Fatalf("FullMaps metallic/roughness = (%v, %v), want (0.3, 0.6)", m0.MetallicFactor, m0.RoughnessFactor)
	}
	emStrength, err := m0.EmissiveStrength()
	if err != nil {
		t.Fatalf("FullMaps EmissiveStrength: %v", err)
	}
	if !(math.Abs(float64(emStrength-2.5)) <= 1e-4) {
		t.Fatalf("FullMaps emissiveStrength = %v, want 2.5", emStrength)
	}
	samp := loaded.Samplers[loaded.Textures[m0.BaseColorTexture.TextureIndex].Sampler]
	if samp.MagFilter != gltf.FilterNearest || samp.MinFilter != gltf.FilterNearest {
		t.Fatalf("FullMaps sampler filter = (%d, %d), want Nearest", samp.MagFilter, samp.MinFilter)
	}
	if samp.WrapS != gltf.WrapClampToEdge || samp.WrapT != gltf.WrapClampToEdge {
		t.Fatalf("FullMaps sampler wrap = (%d, %d), want ClampToEdge", samp.WrapS, samp.WrapT)
	}

	// Material 1: KtxOnly — base color texture embedded via KHR_texture_basisu.
	if loaded.Materials[1].BaseColorTexture == nil {
		t.Fatal("KtxOnly missing exported KHR_texture_basisu baseColorTexture")
	}
	ktxTex := loaded.Textures[loaded.Materials[1].BaseColorTexture.TextureIndex]
	if ktxTex.Source != -1 || ktxTex.BasisSource < 0 {
		t.Fatalf("KtxOnly texture = %+v, want Source=-1 and BasisSource>=0", ktxTex)
	}
	if gotKTX, err := loaded.ImageKTX2(ktxTex.BasisSource); err != nil || !bytes.Equal(gotKTX, ktxBytes) {
		t.Fatalf("KtxOnly ImageKTX2 err=%v len=%d, want %d bytes matching source", err, len(gotKTX), len(ktxBytes))
	}
	if !slices.Contains(loaded.ExtensionsUsed, "KHR_texture_basisu") || !slices.Contains(loaded.ExtensionsRequired, "KHR_texture_basisu") {
		t.Fatalf("extensionsUsed=%v extensionsRequired=%v, want KHR_texture_basisu in both", loaded.ExtensionsUsed, loaded.ExtensionsRequired)
	}

	// Material 3: mask_tri — AlphaMask with alphaCutoff 0.35, plus TANGENT and COLOR_0 on its mesh.
	m3 := loaded.Materials[3]
	if m3.AlphaMode != gltf.AlphaMask || !(math.Abs(float64(m3.AlphaCutoff-0.35)) <= 1e-5) || !m3.DoubleSided {
		t.Fatalf("mask_tri material = %+v, want MASK cutoff 0.35 doubleSided", m3)
	}
	maskPrim := loaded.Meshes[loaded.Nodes[3].Mesh].Primitives[0]
	if len(maskPrim.Tangents) != 3 {
		t.Fatalf("mask_tri tangents = %d, want 3", len(maskPrim.Tangents))
	}
	if len(maskPrim.Colors0) != 3 || !(math.Abs(float64(maskPrim.Colors0[1].W-0.5)) <= 1e-5) {
		t.Fatalf("mask_tri colors0 = %+v, want 3 linear RGBA colors", maskPrim.Colors0)
	}

	// Verify only genuinely unsupported items were reported as skipped.
	skippedKinds := make(map[string]int)
	for _, s := range report.Skipped {
		skippedKinds[s.Kind]++
	}
	for _, wantKind := range []string{
		"shader_material",
		"camera",
		"light",
	} {
		if skippedKinds[wantKind] == 0 {
			t.Errorf("report.Skipped missing kind %q (got %+v)", wantKind, report.Skipped)
		}
	}
	for _, unexpectedKind := range []string{
		"ktx2_texture",
		"normal_texture",
		"metallic_roughness_texture",
		"occlusion_texture",
		"emissive_texture",
	} {
		if skippedKinds[unexpectedKind] != 0 {
			t.Errorf("report.Skipped unexpectedly contains exported map kind %q (got %+v)", unexpectedKind, report.Skipped)
		}
	}
}

// TestExportGLBVisibilityAndIncludeHidden verifies that hidden and disabled
// nodes (including hidden parents and hidden layers) are skipped by default and
// included when IncludeHidden is true.
func TestExportGLBVisibilityAndIncludeHidden(t *testing.T) {
	const sceneYAML = `version: 2
layers:
  - name: visible_layer
    objects:
      - id: shown
        mesh: box
      - id: hidden_obj
        visible: false
        mesh: sphere
        children:
          - id: hidden_child
            "y": 1
            mesh: box
      - id: disabled_obj
        x: 2
        mesh: cylinder
  - name: hidden_layer
    visible: false
    objects:
      - id: in_hidden_layer
        x: 4
        mesh: plane
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	built.Objects["disabled_obj"].SetEnabled(false)

	defaultGLB := exportBytes(t, built, scenemodel.ExportOptions{})
	loadedDefault, err := gltf.Load(defaultGLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load default: %v", err)
	}
	if len(loadedDefault.Nodes) != 1 || loadedDefault.Nodes[0].Name != "shown" {
		t.Fatalf("default nodes = %+v, want only [shown]", loadedDefault.Nodes)
	}

	allGLB := exportBytes(t, built, scenemodel.ExportOptions{IncludeHidden: true})
	loadedAll, err := gltf.Load(allGLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load IncludeHidden: %v", err)
	}
	gotNames := make([]string, len(loadedAll.Nodes))
	for i, n := range loadedAll.Nodes {
		gotNames[i] = n.Name
	}
	wantNames := []string{"shown", "hidden_obj", "hidden_child", "disabled_obj", "in_hidden_layer"}
	if strings.Join(gotNames, ",") != strings.Join(wantNames, ",") {
		t.Fatalf("IncludeHidden nodes = %v, want %v", gotNames, wantNames)
	}
}

// TestExportGLBFlattenAndShearError verifies Flatten produces a single-level
// root node list with baked world transforms and rejects sheared world matrices.
func TestExportGLBFlattenAndShearError(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(exportReproSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}

	flatGLB := exportBytes(t, built, scenemodel.ExportOptions{Flatten: true})
	loaded, err := gltf.Load(flatGLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load flattened: %v", err)
	}
	if len(loaded.Nodes) != 3 {
		t.Fatalf("flattened nodes = %d, want 3", len(loaded.Nodes))
	}
	for _, n := range loaded.Nodes {
		if n.Parent != -1 || len(n.Children) != 0 {
			t.Fatalf("flattened node %q has parent=%d children=%v, want flat roots", n.Name, n.Parent, n.Children)
		}
		wantMat := built.Objects[n.Name].WorldMatrix()
		if !n.LocalMatrix.ApproxEqual(wantMat, 1e-5) {
			t.Fatalf("flattened node %q matrix %v != world matrix %v", n.Name, n.LocalMatrix, wantMat)
		}
	}

	// Non-uniformly scaled parent + rotated child creates a sheared world matrix
	// that cannot be decomposed to glTF TRS when flattening.
	built.Objects["arm"].SetScale(math3d.Vec3{X: 2, Y: 1, Z: 1})
	built.Objects["hand"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.5))
	var buf bytes.Buffer
	err = scenemodel.ExportGLB(built, &buf, scenemodel.ExportOptions{Flatten: true})
	if !errors.Is(err, scene3d.ErrNotDecomposable) {
		t.Fatalf("Flatten on sheared hierarchy error = %v, want scene3d.ErrNotDecomposable", err)
	}
}

// TestExportGLBEdgeCasesAndValidation covers nil arguments, empty scenes,
// BuildObject (no layers), non-indexed meshes, and invalid NaN/negative inputs.
func TestExportGLBEdgeCasesAndValidation(t *testing.T) {
	if err := scenemodel.ExportGLB(nil, &bytes.Buffer{}, scenemodel.ExportOptions{}); err == nil {
		t.Fatal("ExportGLB(nil Built) succeeded, want error")
	}
	emptyBuilt := &scenemodel.Built{}
	if err := scenemodel.ExportGLB(emptyBuilt, nil, scenemodel.ExportOptions{}); err == nil {
		t.Fatal("ExportGLB(nil writer) succeeded, want error")
	}

	// Empty scene produces a valid JSON-only GLB.
	emptyGLB := exportBytes(t, emptyBuilt, scenemodel.ExportOptions{})
	emptyLoaded, err := gltf.Load(emptyGLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load empty scene: %v", err)
	}
	if len(emptyLoaded.Nodes) != 0 || len(emptyLoaded.Buffers) != 0 {
		t.Fatalf("empty GLB had nodes=%d buffers=%d, want 0", len(emptyLoaded.Nodes), len(emptyLoaded.Buffers))
	}

	// BuildObject (no wrapper layer node).
	objBuilt, err := scenemodel.BuildObject(&sceneformat.ObjectDoc{
		ID:   "solo",
		X:    1.5,
		Mesh: sceneformat.MeshBox,
	}, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	objGLB := exportBytes(t, objBuilt, scenemodel.ExportOptions{})
	objLoaded, err := gltf.Load(objGLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load BuildObject: %v", err)
	}
	if len(objLoaded.Nodes) != 1 || objLoaded.Nodes[0].Name != "solo" || objLoaded.Nodes[0].Translation.X != 1.5 {
		t.Fatalf("BuildObject nodes = %+v", objLoaded.Nodes)
	}

	// Non-indexed mesh with Mesh.Colors (core.Color -> COLOR_0).
	nonIdxNode := scene3d.NewNode("non_indexed")
	nonIdxBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   nonIdxNode,
			Object: "non_indexed",
			Parts: []scenemodel.Part{{
				Mesh: render3d.Mesh{
					Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
					Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
					Colors:    []core.Color{core.RGB(0xff0000), core.RGB(0x00ff00), core.RGB(0x0000ff)},
				},
				Material: scenemodel.Material{
					BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
					Roughness: 1,
				},
			}},
		}},
	}
	nonIdxGLB := exportBytes(t, nonIdxBuilt, scenemodel.ExportOptions{})
	nonIdxLoaded, err := gltf.Load(nonIdxGLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load non-indexed: %v", err)
	}
	prim := nonIdxLoaded.Meshes[0].Primitives[0]
	if len(prim.Indices) != 0 || len(prim.Positions) != 3 || len(prim.Colors0) != 3 {
		t.Fatalf("non-indexed primitive = pos:%d idx:%d col:%d", len(prim.Positions), len(prim.Indices), len(prim.Colors0))
	}

	// Invalid NaN position on node.
	nanNode := scene3d.NewNode("nan_node")
	nanNode.Local.Pos.X = float32(math.NaN())
	nanBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   nanNode,
			Object: "nan_node",
			Parts:  nonIdxBuilt.Drawables[0].Parts,
		}},
	}
	if err := scenemodel.ExportGLB(nanBuilt, &bytes.Buffer{}, scenemodel.ExportOptions{}); err == nil {
		t.Fatal("ExportGLB accepted NaN node position, want error")
	}

	// Invalid negative roughness on material.
	badMatNode := scene3d.NewNode("bad_mat")
	badMatBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   badMatNode,
			Object: "bad_mat",
			Parts: []scenemodel.Part{{
				Mesh: nonIdxBuilt.Drawables[0].Parts[0].Mesh,
				Material: scenemodel.Material{
					BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
					Roughness: -0.1,
				},
			}},
		}},
	}
	if err := scenemodel.ExportGLB(badMatBuilt, &bytes.Buffer{}, scenemodel.ExportOptions{}); err == nil {
		t.Fatal("ExportGLB accepted negative roughness, want error")
	}

	// Invalid NaN vertex color.
	badColorNode := scene3d.NewNode("bad_color")
	badColorBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   badColorNode,
			Object: "bad_color",
			Parts: []scenemodel.Part{{
				Mesh:         nonIdxBuilt.Drawables[0].Parts[0].Mesh,
				VertexColors: []math3d.Vec4{{X: float32(math.NaN()), W: 1}, {W: 1}, {W: 1}},
				Material: scenemodel.Material{
					BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
					Roughness: 1,
				},
			}},
		}},
	}
	if err := scenemodel.ExportGLB(badColorBuilt, &bytes.Buffer{}, scenemodel.ExportOptions{}); err == nil {
		t.Fatal("ExportGLB accepted NaN vertex color, want error")
	}

	// Drawables-only Built with parent+child nodes must not duplicate the child.
	parentNode := scene3d.NewNode("parent")
	childNode := scene3d.NewNode("child")
	childNode.SetPosition(math3d.Vec3{Y: 2})
	_ = parentNode.AddChild(childNode)
	drawablesOnlyBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{
			{Node: parentNode, Object: "parent", Parts: nonIdxBuilt.Drawables[0].Parts},
			{Node: childNode, Object: "child", Parts: nonIdxBuilt.Drawables[0].Parts},
		},
	}
	hierLoaded, err := gltf.Load(exportBytes(t, drawablesOnlyBuilt, scenemodel.ExportOptions{}), nil)
	if err != nil {
		t.Fatalf("gltf.Load drawables-only hierarchical: %v", err)
	}
	if len(hierLoaded.Nodes) != 2 || hierLoaded.Nodes[1].Parent != 0 {
		t.Fatalf("drawables-only hierarchical nodes = %+v, want 2 nodes with child under parent", hierLoaded.Nodes)
	}
	flatLoaded, err := gltf.Load(exportBytes(t, drawablesOnlyBuilt, scenemodel.ExportOptions{Flatten: true}), nil)
	if err != nil {
		t.Fatalf("gltf.Load drawables-only flattened: %v", err)
	}
	if len(flatLoaded.Nodes) != 2 {
		t.Fatalf("drawables-only flattened nodes = %d, want 2", len(flatLoaded.Nodes))
	}

	// Extreme finite rotation, normal, and tangent values whose float32 LenSq overflows must normalize to unit length.
	extremeNode := scene3d.NewNode("extreme")
	extremeNode.Local.Rot = math3d.Quat{X: 1e20, W: 1e20}
	extremeBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   extremeNode,
			Object: "extreme",
			Parts: []scenemodel.Part{{
				Mesh: render3d.Mesh{
					Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
					Normals:   []math3d.Vec3{{Z: 1e20}, {Z: 1e20}, {Z: 1e20}},
					Tangents:  []math3d.Vec4{{X: 1e20, W: 1}, {X: 1e20, W: 1}, {X: 1e20, W: -1}},
				},
				Material: scenemodel.Material{
					BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
					Roughness: 1,
				},
			}},
		}},
	}
	extremeLoaded, err := gltf.Load(exportBytes(t, extremeBuilt, scenemodel.ExportOptions{}), nil)
	if err != nil {
		t.Fatalf("gltf.Load extreme normals/quat: %v", err)
	}
	if gotLen := extremeLoaded.Nodes[0].Rotation.Len(); !(math.Abs(float64(gotLen-1)) <= 1e-5) {
		t.Fatalf("extreme node rotation len = %v, want 1", gotLen)
	}
	extPrim := extremeLoaded.Meshes[0].Primitives[0]
	if gotLen := extPrim.Normals[0].Len(); !(math.Abs(float64(gotLen-1)) <= 1e-5) {
		t.Fatalf("extreme normal len = %v, want 1", gotLen)
	}
	extTan := math3d.Vec3{X: extPrim.Tangents[0].X, Y: extPrim.Tangents[0].Y, Z: extPrim.Tangents[0].Z}
	if gotLen := extTan.Len(); !(math.Abs(float64(gotLen-1)) <= 1e-5) {
		t.Fatalf("extreme tangent xyz len = %v, want 1", gotLen)
	}
}

func encodeSolidPNG(t *testing.T, w, h int, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func parseExportedGLBJSON(t *testing.T, data []byte) map[string]any {
	t.Helper()
	if len(data) < 20 {
		t.Fatalf("GLB too short: %d bytes", len(data))
	}
	if string(data[0:4]) != "glTF" {
		t.Fatalf("GLB magic = %q, want glTF", string(data[0:4]))
	}
	jsonLen := int(uint32(data[12]) | uint32(data[13])<<8 | uint32(data[14])<<16 | uint32(data[15])<<24)
	if len(data) < 20+jsonLen {
		t.Fatalf("GLB JSON chunk truncated: len=%d need=%d", len(data), 20+jsonLen)
	}
	var doc map[string]any
	if err := json.Unmarshal(data[20:20+jsonLen], &doc); err != nil {
		t.Fatalf("json.Unmarshal GLB JSON: %v", err)
	}
	return doc
}

func assertMat4Near(t *testing.T, label string, got, want math3d.Mat4, tol float64) {
	t.Helper()
	for i := range 16 {
		if !(math.Abs(float64(got[i]-want[i])) <= tol) {
			t.Fatalf("%s[%d] = %v, want %v (tol %g)\ngot:  %v\nwant: %v", label, i, got[i], want[i], tol, got, want)
		}
	}
}

// TestExportGLBPBRMaterialMapsAndDeduplication verifies embedding of distinct
// baseColor, normal (with scale), metallicRoughness (both ORM and composed
// metallic+roughness), occlusion (with strength), and emissive PNGs, shared
// ORM image/texture deduplication, KHR_texture_transform across maps, KTX2
// skip reporting, and validation errors.
func TestExportGLBPBRMaterialMapsAndDeduplication(t *testing.T) {
	albedoColor := color.NRGBA{R: 200, G: 120, B: 60, A: 255}
	normalColor := color.NRGBA{R: 128, G: 128, B: 255, A: 255}
	ormColor := color.NRGBA{R: 180, G: 110, B: 40, A: 255}
	emissiveColor := color.NRGBA{R: 250, G: 80, B: 20, A: 255}
	metallicColor := color.NRGBA{R: 220, G: 220, B: 220, A: 255}
	roughnessColor := color.NRGBA{R: 90, G: 90, B: 90, A: 255}
	occOnlyColor := color.NRGBA{R: 150, G: 150, B: 150, A: 255}

	ktxORM := encodeTestKTX2(t, ktx2CheckerImage(4, color.NRGBA{R: 200, G: 100, B: 50, A: 255}, color.NRGBA{R: 100, G: 200, B: 25, A: 255}), ktx2.FormatUASTC, false, false, "")

	fsys := fstest.MapFS{
		"textures/albedo.png":    {Data: encodeSolidPNG(t, 4, 4, albedoColor)},
		"textures/normal.png":    {Data: encodeSolidPNG(t, 4, 4, normalColor)},
		"textures/orm.png":       {Data: encodeSolidPNG(t, 4, 4, ormColor)},
		"textures/emissive.png":  {Data: encodeSolidPNG(t, 4, 4, emissiveColor)},
		"textures/metallic.png":  {Data: encodeSolidPNG(t, 4, 4, metallicColor)},
		"textures/roughness.png": {Data: encodeSolidPNG(t, 4, 4, roughnessColor)},
		"textures/orm.ktx2":      {Data: ktxORM},
		"materials/orm.material.yaml": {Data: []byte(`type: material
version: 1
name: ORMMat
texture: textures/albedo.png
normalMap:
  texture: textures/normal.png
  scale: 0.65
ormMap: textures/orm.png
emissiveMap:
  texture: textures/emissive.png
  strength: 1.5
uv:
  scale: [2, 3]
  offset: [0.1, 0.2]
`)},
		"materials/split_mr.material.yaml": {Data: []byte(`type: material
version: 1
name: SplitMR
metallicMap: textures/metallic.png
roughnessMap: textures/roughness.png
`)},
		"materials/ktx_orm.material.yaml": {Data: []byte(`type: material
version: 1
name: KtxORM
ormMap: textures/orm.ktx2
`)},
	}
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: box_orm
        mesh: box
        material: materials/orm.material.yaml
      - id: box_split
        x: 2
        mesh: box
        material: materials/split_mr.material.yaml
      - id: box_ktx
        x: 4
        mesh: box
        material: materials/ktx_orm.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Add a custom-occlusion drawable (OcclusionStrength != 1) and a standalone RoughnessTexture-only drawable.
	occImg := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			occImg.SetNRGBA(x, y, occOnlyColor)
		}
	}
	occNode := scene3d.NewNode("custom_occ")
	occNode.SetPosition(math3d.Vec3{X: 6})
	_ = built.Layers["world"].AddChild(occNode)
	triMesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	built.Drawables = append(built.Drawables, &scenemodel.Drawable{
		Node:   occNode,
		Object: "custom_occ",
		Parts: []scenemodel.Part{{
			Mesh:       triMesh,
			MeshID:     200,
			MaterialID: 200,
			Material: scenemodel.Material{
				BaseColor:         math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				Roughness:         0.5,
				OcclusionTexture:  &scenemodel.Texture{Name: "occ_only", Image: occImg},
				OcclusionStrength: 0.45,
				RoughnessTexture:  &scenemodel.Texture{Name: "raw_rough", Image: occImg},
			},
		}},
	})

	var report scenemodel.ExportReport
	data1 := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	data2 := exportBytes(t, built, scenemodel.ExportOptions{})
	if !bytes.Equal(data1, data2) {
		t.Fatal("PBR material map ExportGLB is not deterministic")
	}

	loaded, err := gltf.Load(data1, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(loaded.Materials) != 4 {
		t.Fatalf("materials = %d, want 4", len(loaded.Materials))
	}
	// Images: albedo, orm (shared for MR+occ), normal, emissive, split MR, ktx ORM (shared for MR+occ), raw_rough composed into MR, occ_only = 8 unique images.
	if len(loaded.Images) != 8 {
		t.Fatalf("images = %d, want 8 (ORM and KTX2 ORM each shared across MR and occlusion)", len(loaded.Images))
	}
	if report.Textures != len(loaded.Textures) {
		t.Fatalf("report.Textures = %d, want %d", report.Textures, len(loaded.Textures))
	}

	// Verify Material 0 (ORMMat): all 5 slots present, ORM deduplicated, KHR_texture_transform on every slot.
	m0 := loaded.Materials[0]
	if m0.BaseColorTexture == nil || m0.MetallicRoughnessTexture == nil || m0.NormalTexture == nil || m0.OcclusionTexture == nil || m0.EmissiveTexture == nil {
		t.Fatalf("ORMMat missing texture ref: %+v", m0)
	}
	if m0.MetallicRoughnessTexture.TextureIndex != m0.OcclusionTexture.TextureIndex {
		t.Fatalf("ORMMat MR tex %d != occlusion tex %d, want shared texture", m0.MetallicRoughnessTexture.TextureIndex, m0.OcclusionTexture.TextureIndex)
	}
	if !(math.Abs(float64(m0.NormalTexture.Scale-0.65)) <= 1e-5) {
		t.Fatalf("ORMMat normalTexture.scale = %v, want 0.65", m0.NormalTexture.Scale)
	}
	if !(math.Abs(float64(m0.OcclusionTexture.Strength-1)) <= 1e-5) {
		t.Fatalf("ORMMat occlusionTexture.strength = %v, want 1", m0.OcclusionTexture.Strength)
	}
	for slotName, ref := range map[string]*gltf.TextureRef{
		"baseColor":         m0.BaseColorTexture,
		"metallicRoughness": m0.MetallicRoughnessTexture,
		"normal":            m0.NormalTexture,
		"occlusion":         m0.OcclusionTexture,
		"emissive":          m0.EmissiveTexture,
	} {
		if ref.Transform == nil {
			t.Fatalf("ORMMat %s missing KHR_texture_transform", slotName)
		}
		if !(math.Abs(float64(ref.Transform.Scale[0]-2)) <= 1e-5) || !(math.Abs(float64(ref.Transform.Scale[1]-3)) <= 1e-5) {
			t.Fatalf("ORMMat %s transform scale = %v, want [2 3]", slotName, ref.Transform.Scale)
		}
		if !(math.Abs(float64(ref.Transform.Offset[0]-0.1)) <= 1e-5) || !(math.Abs(float64(ref.Transform.Offset[1]-0.2)) <= 1e-5) {
			t.Fatalf("ORMMat %s transform offset = %v, want [0.1 0.2]", slotName, ref.Transform.Offset)
		}
	}

	// Verify decoded pixels of each ORMMat embedded image.
	checkTexPixel := func(label string, ref *gltf.TextureRef, want color.NRGBA) {
		t.Helper()
		imgIdx := loaded.Textures[ref.TextureIndex].Source
		img, err := loaded.DecodeImage(imgIdx)
		if err != nil {
			t.Fatalf("DecodeImage(%s): %v", label, err)
		}
		got := color.NRGBAModel.Convert(img.At(0, 0)).(color.NRGBA)
		if got != want {
			t.Fatalf("%s pixel(0,0) = %+v, want %+v", label, got, want)
		}
	}
	checkTexPixel("albedo", m0.BaseColorTexture, albedoColor)
	checkTexPixel("orm", m0.MetallicRoughnessTexture, ormColor)
	checkTexPixel("normal", m0.NormalTexture, normalColor)
	checkTexPixel("emissive", m0.EmissiveTexture, emissiveColor)

	// Verify Material 1 (SplitMR): composed metallic (B=220) + roughness (G=90), no roughness_texture skip.
	m1 := loaded.Materials[1]
	if m1.MetallicRoughnessTexture == nil {
		t.Fatal("SplitMR missing composed metallicRoughnessTexture")
	}
	checkTexPixel("split_mr", m1.MetallicRoughnessTexture, color.NRGBA{R: 255, G: roughnessColor.R, B: metallicColor.R, A: 255})

	// Verify Material 2 (KtxORM): shared KHR_texture_basisu texture across MR and occlusion, no ktx2_texture skip.
	m2 := loaded.Materials[2]
	if m2.MetallicRoughnessTexture == nil || m2.OcclusionTexture == nil {
		t.Fatalf("KtxORM missing exported KHR_texture_basisu textures: %+v", m2)
	}
	if m2.MetallicRoughnessTexture.TextureIndex != m2.OcclusionTexture.TextureIndex {
		t.Fatalf("KtxORM MR tex %d != occlusion tex %d, want shared KHR_texture_basisu texture", m2.MetallicRoughnessTexture.TextureIndex, m2.OcclusionTexture.TextureIndex)
	}
	ktxORMTex := loaded.Textures[m2.MetallicRoughnessTexture.TextureIndex]
	if ktxORMTex.Source != -1 || ktxORMTex.BasisSource < 0 {
		t.Fatalf("KtxORM texture = %+v, want Source=-1 BasisSource>=0", ktxORMTex)
	}
	if gotKTX, err := loaded.ImageKTX2(ktxORMTex.BasisSource); err != nil || !bytes.Equal(gotKTX, ktxORM) {
		t.Fatalf("KtxORM ImageKTX2 err=%v len=%d, want %d bytes matching source", err, len(gotKTX), len(ktxORM))
	}

	// Verify Material 3 (custom_occ): OcclusionStrength 0.45 and standalone RoughnessTexture composed into a metallic-roughness map (red channel as roughness in green, metalness left to metallicFactor).
	m3 := loaded.Materials[3]
	if m3.OcclusionTexture == nil || !(math.Abs(float64(m3.OcclusionTexture.Strength-0.45)) <= 1e-5) {
		t.Fatalf("custom_occ occlusionTexture = %+v, want strength 0.45", m3.OcclusionTexture)
	}
	checkTexPixel("occ_only", m3.OcclusionTexture, occOnlyColor)
	if m3.MetallicRoughnessTexture == nil {
		t.Fatal("custom_occ standalone roughness texture was not exported")
	}
	checkTexPixel("raw_rough_mr", m3.MetallicRoughnessTexture, color.NRGBA{R: 255, G: occOnlyColor.R, B: 255, A: 255})

	// Verify report.Skipped: empty because KTX2 textures are now embedded via KHR_texture_basisu.
	if len(report.Skipped) != 0 {
		t.Fatalf("report.Skipped = %+v, want none", report.Skipped)
	}

	// Verify glTF 2.0 JSON invariants: image bufferViews omit target, bufferViews are 4-byte aligned.
	rawDoc := parseExportedGLBJSON(t, data1)
	bvs := rawDoc["bufferViews"].([]any)
	for i, rawBV := range bvs {
		bv := rawBV.(map[string]any)
		if off := int(bv["byteOffset"].(float64)); off%4 != 0 {
			t.Errorf("bufferView[%d].byteOffset = %d is not 4-byte aligned", i, off)
		}
	}
	for i, rawImg := range rawDoc["images"].([]any) {
		bvIdx := int(rawImg.(map[string]any)["bufferView"].(float64))
		if _, hasTarget := bvs[bvIdx].(map[string]any)["target"]; hasTarget {
			t.Errorf("image[%d] bufferView %d must not set target", i, bvIdx)
		}
	}

	// Validation errors for invalid NormalScale and OcclusionStrength.
	badNormalBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   scene3d.NewNode("bad_nrm"),
			Object: "bad_nrm",
			Parts: []scenemodel.Part{{
				Mesh: triMesh,
				Material: scenemodel.Material{
					BaseColor:     math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
					Roughness:     1,
					NormalTexture: &scenemodel.Texture{Name: "n", Image: occImg},
					NormalScale:   float32(math.NaN()),
				},
			}},
		}},
	}
	if err := scenemodel.ExportGLB(badNormalBuilt, &bytes.Buffer{}, scenemodel.ExportOptions{}); err == nil {
		t.Fatal("ExportGLB accepted NaN NormalScale, want error")
	}
	badOccBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   scene3d.NewNode("bad_occ"),
			Object: "bad_occ",
			Parts: []scenemodel.Part{{
				Mesh: triMesh,
				Material: scenemodel.Material{
					BaseColor:         math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
					Roughness:         1,
					OcclusionTexture:  &scenemodel.Texture{Name: "o", Image: occImg},
					OcclusionStrength: 1.5,
				},
			}},
		}},
	}
	if err := scenemodel.ExportGLB(badOccBuilt, &bytes.Buffer{}, scenemodel.ExportOptions{}); err == nil {
		t.Fatal("ExportGLB accepted OcclusionStrength > 1, want error")
	}
}

// TestExportGLBEnvelopeSkinRoundTrip verifies exporting an envelope-skinned
// scene object (ObjectDoc.Skin) in both hierarchical and flattened modes,
// preserving posed joint transforms, JOINTS_0/WEIGHTS_0, InverseBindMatrices,
// and matching JointMatrices after re-importing through scenemodel.Build.
func TestExportGLBEnvelopeSkinRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(skinLegSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Pose the knee joint before exporting.
	knee := built.Objects["knee"]
	kneeLocal := knee.Local
	kneeLocal.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.7)
	knee.SetLocal(kneeLocal)

	origSkin := built.Skins[0]
	origPartSkin := origSkin.Drawable.Parts[0].Skin
	origJointMats := origSkin.JointMatrices(nil, nil)

	var report scenemodel.ExportReport
	glb1 := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	glb2 := exportBytes(t, built, scenemodel.ExportOptions{})
	if !bytes.Equal(glb1, glb2) {
		t.Fatal("envelope-skinned ExportGLB is not deterministic")
	}
	if report.Skins != 1 {
		t.Fatalf("report.Skins = %d, want 1", report.Skins)
	}

	loaded, err := gltf.Load(glb1, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(loaded.Skins) != 1 {
		t.Fatalf("len(loaded.Skins) = %d, want 1", len(loaded.Skins))
	}
	gs := loaded.Skins[0]
	if gs.Name != "leg" {
		t.Fatalf("skin.Name = %q, want leg", gs.Name)
	}
	if len(gs.Joints) != 3 {
		t.Fatalf("len(skin.Joints) = %d, want 3", len(gs.Joints))
	}
	wantJointNames := []string{"hip", "knee", "ankle"}
	for i, wantName := range wantJointNames {
		if gotName := loaded.Nodes[gs.Joints[i]].Name; gotName != wantName {
			t.Fatalf("skin.Joints[%d] node name = %q, want %q", i, gotName, wantName)
		}
	}
	if gs.Skeleton != gs.Joints[0] {
		t.Fatalf("skin.Skeleton = %d, want hip (%d)", gs.Skeleton, gs.Joints[0])
	}
	if len(gs.InverseBindMatrices) != 3 {
		t.Fatalf("len(InverseBindMatrices) = %d, want 3", len(gs.InverseBindMatrices))
	}
	for i := range 3 {
		assertMat4Near(t, fmt.Sprintf("IBM[%d]", i), gs.InverseBindMatrices[i], origSkin.InverseBind[i], 1e-6)
	}

	// Verify posed knee rotation is preserved on the exported knee node.
	assertExportTransformNear(t, "posed knee", loaded.Nodes[gs.Joints[1]].Transform(), knee.Local, 1e-6)

	// Verify leg node references skin 0 and its primitive has JOINTS_0 / WEIGHTS_0 matching origPartSkin.
	legNodeIdx := -1
	for i, n := range loaded.Nodes {
		if n.Name == "leg" {
			legNodeIdx = i
			break
		}
	}
	if legNodeIdx < 0 {
		t.Fatal("exported GLB missing leg node")
	}
	legNode := loaded.Nodes[legNodeIdx]
	if legNode.Skin != 0 || legNode.Mesh < 0 {
		t.Fatalf("leg node skin=%d mesh=%d, want skin=0 mesh>=0", legNode.Skin, legNode.Mesh)
	}
	prim := loaded.Meshes[legNode.Mesh].Primitives[0]
	if len(prim.Joints0) != len(origPartSkin.Joints) || len(prim.Weights0) != len(origPartSkin.Weights) {
		t.Fatalf("prim joints/weights = (%d, %d), want (%d, %d)", len(prim.Joints0), len(prim.Weights0), len(origPartSkin.Joints), len(origPartSkin.Weights))
	}
	for i := range prim.Weights0 {
		wGot, wWant := prim.Weights0[i], origPartSkin.Weights[i]
		if !(math.Abs(float64(wGot.X-wWant.X)) <= 1e-5) ||
			!(math.Abs(float64(wGot.Y-wWant.Y)) <= 1e-5) ||
			!(math.Abs(float64(wGot.Z-wWant.Z)) <= 1e-5) ||
			!(math.Abs(float64(wGot.W-wWant.W)) <= 1e-5) {
			t.Fatalf("vertex %d weights = %v, want %v", i, wGot, wWant)
		}
		jGot, jWant := prim.Joints0[i], origPartSkin.Joints[i]
		ws := [4]float32{wWant.X, wWant.Y, wWant.Z, wWant.W}
		for k := range 4 {
			if !(ws[k] <= 0) && jGot[k] != jWant[k] {
				t.Fatalf("vertex %d joint[%d] = %d, want %d", i, k, jGot[k], jWant[k])
			}
			if ws[k] == 0 && jGot[k] != 0 {
				t.Fatalf("vertex %d zero-weight joint[%d] = %d, want 0", i, k, jGot[k])
			}
		}
	}

	// Verify glTF 2.0 accessor/bufferView types in raw JSON.
	rawDoc := parseExportedGLBJSON(t, glb1)
	rawBVs := rawDoc["bufferViews"].([]any)
	rawAccs := rawDoc["accessors"].([]any)
	rawSkin := rawDoc["skins"].([]any)[0].(map[string]any)
	ibmAccIdx := int(rawSkin["inverseBindMatrices"].(float64))
	ibmAcc := rawAccs[ibmAccIdx].(map[string]any)
	if ibmAcc["type"] != "MAT4" || int(ibmAcc["componentType"].(float64)) != int(gltf.ComponentFloat) {
		t.Fatalf("IBM accessor = %+v, want MAT4 FLOAT", ibmAcc)
	}
	ibmBV := rawBVs[int(ibmAcc["bufferView"].(float64))].(map[string]any)
	if _, hasTarget := ibmBV["target"]; hasTarget {
		t.Fatalf("IBM bufferView must not set target, got %+v", ibmBV)
	}
	jointsAccIdx := prim.Attributes["JOINTS_0"]
	if gotCT := int(rawAccs[jointsAccIdx].(map[string]any)["componentType"].(float64)); gotCT != int(gltf.ComponentUnsignedByte) {
		t.Fatalf("JOINTS_0 componentType = %d, want UNSIGNED_BYTE (%d)", gotCT, gltf.ComponentUnsignedByte)
	}
	rawLegNode := rawDoc["nodes"].([]any)[legNodeIdx].(map[string]any)
	if _, hasT := rawLegNode["translation"]; hasT {
		t.Fatalf("WorldSpace skinned leg node should omit translation, got %+v", rawLegNode)
	}
	if _, hasS := rawLegNode["scale"]; hasS {
		t.Fatalf("WorldSpace skinned leg node should omit scale, got %+v", rawLegNode)
	}

	// Re-import into scenemodel.Build and verify posed JointMatrices match original.
	checkReimport := func(label string, glbData []byte) {
		t.Helper()
		rtFS := fstest.MapFS{"models/leg.glb": {Data: glbData}}
		rtDoc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: main\n    objects:\n      - id: imp\n        model: models/leg.glb\n"))
		if err != nil {
			t.Fatal(err)
		}
		rtBuilt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(rtFS))
		if err != nil {
			t.Fatalf("%s Build: %v", label, err)
		}
		var rtSkinDrawable *scenemodel.Drawable
		for _, d := range rtBuilt.Drawables {
			if d.Skin != nil {
				rtSkinDrawable = d
				break
			}
		}
		if rtSkinDrawable == nil {
			t.Fatalf("%s re-imported scene has no skinned drawable", label)
		}
		rtJointMats := rtSkinDrawable.Skin.JointMatrices(nil, rtSkinDrawable.Node)
		if len(rtJointMats) != len(origJointMats) {
			t.Fatalf("%s joint matrices = %d, want %d", label, len(rtJointMats), len(origJointMats))
		}
		for i := range origJointMats {
			assertMat4Near(t, fmt.Sprintf("%s jointMat[%d]", label, i), rtJointMats[i], origJointMats[i], 1e-4)
		}
	}
	checkReimport("hierarchical", glb1)

	// Flattened export must also preserve joints, skinning, and deformed pose.
	flatGLB := exportBytes(t, built, scenemodel.ExportOptions{Flatten: true})
	flatLoaded, err := gltf.Load(flatGLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load flattened envelope skin: %v", err)
	}
	if len(flatLoaded.Skins) != 1 || flatLoaded.Skins[0].Skeleton != -1 {
		t.Fatalf("flattened skin = %+v, want 1 skin with omitted skeleton (-1)", flatLoaded.Skins)
	}
	checkReimport("flattened", flatGLB)

	// Hidden rig layer: joints in a hidden layer must still be exported for a visible skinned object.
	const hiddenRigYAML = `version: 4
layers:
  - name: rig
    visible: false
    objects:
      - id: hip
        "y": 1
        children:
          - id: knee
            "y": -0.4
  - name: mesh
    objects:
      - id: limb
        "y": 0.8
        scaleX: 0.1
        scaleY: 0.3
        scaleZ: 0.1
        mesh: capsule
        skin:
          joints: [hip, knee]
`
	hrDoc, err := sceneformat.Parse([]byte(hiddenRigYAML))
	if err != nil {
		t.Fatal(err)
	}
	hrBuilt, err := scenemodel.Build(hrDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	hrGLB := exportBytes(t, hrBuilt, scenemodel.ExportOptions{})
	hrLoaded, err := gltf.Load(hrGLB, nil)
	if err != nil {
		t.Fatalf("gltf.Load hidden rig layer: %v", err)
	}
	if len(hrLoaded.Skins) != 1 || len(hrLoaded.Skins[0].Joints) != 2 {
		t.Fatalf("hidden rig layer skins = %+v, want 1 skin with 2 joints", hrLoaded.Skins)
	}
}

// TestExportGLBGLTFSkinnedModelRoundTrip verifies exporting a scene containing
// a posed glTF-skinned model (RiggedSimple), round-tripping through gltf.Load
// and rendering identically when re-imported as a model.
func TestExportGLBGLTFSkinnedModelRoundTrip(t *testing.T) {
	origBuilt := buildSkinned(t)
	bendElbow(t, origBuilt)
	origImg := renderSkinned(t, origBuilt)

	origDrawable := skinnedDrawable(t, origBuilt, "man", "Cylinder")
	origSkin := origDrawable.Skin

	var report scenemodel.ExportReport
	glb1 := exportBytes(t, origBuilt, scenemodel.ExportOptions{Report: &report})
	glb2 := exportBytes(t, origBuilt, scenemodel.ExportOptions{})
	if !bytes.Equal(glb1, glb2) {
		t.Fatal("glTF-skinned ExportGLB is not deterministic")
	}
	if report.Skins != 1 {
		t.Fatalf("report.Skins = %d, want 1", report.Skins)
	}

	loaded, err := gltf.Load(glb1, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(loaded.Skins) != 1 {
		t.Fatalf("len(loaded.Skins) = %d, want 1", len(loaded.Skins))
	}
	gs := loaded.Skins[0]
	if gs.Name != origSkin.Name {
		t.Fatalf("skin.Name = %q, want %q", gs.Name, origSkin.Name)
	}
	if len(gs.Joints) != 2 || loaded.Nodes[gs.Joints[0]].Name != "Bone" || loaded.Nodes[gs.Joints[1]].Name != "Bone.001" {
		t.Fatalf("skin joints = %v, want [Bone Bone.001]", gs.Joints)
	}
	if gs.Skeleton != gs.Joints[0] {
		t.Fatalf("skin.Skeleton = %d, want Bone (%d)", gs.Skeleton, gs.Joints[0])
	}
	for i := range origSkin.InverseBind {
		assertMat4Near(t, fmt.Sprintf("RiggedSimple IBM[%d]", i), gs.InverseBindMatrices[i], origSkin.InverseBind[i], 1e-5)
	}

	// Place the exported GLB back into an identical lighting/camera scene and compare renders.
	rtDoc := skinnedDoc(false)
	rtDoc.Layers[0].Objects = append(rtDoc.Layers[0].Objects, sceneformat.ObjectDoc{
		ID:    "exported",
		Model: "exported.glb",
	})
	// Remove the duplicate floor from rtDoc since exported.glb already includes floor.
	filtered := rtDoc.Layers[0].Objects[:0]
	for _, o := range rtDoc.Layers[0].Objects {
		if o.ID != "floor" {
			filtered = append(filtered, o)
		}
	}
	rtDoc.Layers[0].Objects = filtered

	rtBuilt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"exported.glb": {Data: glb1},
	}))
	if err != nil {
		t.Fatalf("Build round-trip skinned scene: %v", err)
	}
	rtImg := renderSkinned(t, rtBuilt)
	assertImagesWithinTolerance(t, "skinned round-trip vs original", rtImg, origImg, 4, 0.005)

	// Flattened export of a glTF-skinned model must also render identically.
	flatGLB := exportBytes(t, origBuilt, scenemodel.ExportOptions{Flatten: true})
	flatBuilt, err := scenemodel.Build(rtDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"exported.glb": {Data: flatGLB},
	}))
	if err != nil {
		t.Fatalf("Build flattened skinned scene: %v", err)
	}
	flatImg := renderSkinned(t, flatBuilt)
	assertImagesWithinTolerance(t, "flattened skinned round-trip vs original", flatImg, origImg, 4, 0.005)
}

// TestExportGLBSkinEdgeCases verifies UNSIGNED_SHORT JOINTS_0 for >256 joints,
// skin sharing across multiple drawables, IncludeHidden filtering of skins,
// and validation errors on malformed skin inputs.
func TestExportGLBSkinEdgeCases(t *testing.T) {
	triMesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	mat := scenemodel.Material{
		BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Roughness: 1,
	}

	// 260 joints forces JOINTS_0 UNSIGNED_SHORT (5123) and tests shared *Skin across 2 drawables.
	const numJoints = 260
	joints := make([]*scene3d.Node, numJoints)
	ibms := make([]math3d.Mat4, numJoints)
	rootJoint := scene3d.NewNode("j0")
	joints[0] = rootJoint
	ibms[0] = math3d.Mat4Identity()
	for i := 1; i < numJoints; i++ {
		jn := scene3d.NewNode(fmt.Sprintf("j%d", i))
		jn.SetPosition(math3d.Vec3{X: float32(i) * 0.01})
		_ = rootJoint.AddChild(jn)
		joints[i] = jn
		ibms[i] = math3d.Translate(math3d.Vec3{X: -float32(i) * 0.01})
	}
	sharedSkin := &scenemodel.Skin{
		Name:        "big_rig",
		Joints:      joints,
		InverseBind: ibms,
	}
	partSkin := &scenemodel.PartSkin{
		Joints:  [][4]uint16{{0, 0, 0, 0}, {259, 0, 0, 0}, {100, 259, 0, 0}},
		Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 0.4, Y: 0.6}},
	}
	meshA := scene3d.NewNode("mesh_a")
	meshB := scene3d.NewNode("mesh_b")
	meshB.SetVisible(false)
	built := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{
			{
				Node:   meshA,
				Object: "mesh_a",
				Skin:   sharedSkin,
				Parts:  []scenemodel.Part{{Mesh: triMesh, MeshID: 1, Material: mat, MaterialID: 1, Skin: partSkin}},
			},
			{
				Node:   meshB,
				Object: "mesh_b",
				Skin:   sharedSkin,
				Parts:  []scenemodel.Part{{Mesh: triMesh, MeshID: 1, Material: mat, MaterialID: 1, Skin: partSkin}},
			},
		},
	}

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{IncludeHidden: true, Report: &report})
	if report.Skins != 1 {
		t.Fatalf("shared skin report.Skins = %d, want 1", report.Skins)
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load 260-joint skin: %v", err)
	}
	if len(loaded.Skins) != 1 || len(loaded.Skins[0].Joints) != numJoints {
		t.Fatalf("loaded skins = %d joints = %d, want 1 and %d", len(loaded.Skins), len(loaded.Skins[0].Joints), numJoints)
	}
	// Both mesh_a and mesh_b must reference skin 0 and share mesh 0.
	skinnedNodeCount := 0
	for _, n := range loaded.Nodes {
		if n.Name == "mesh_a" || n.Name == "mesh_b" {
			if n.Skin != 0 || n.Mesh != 0 {
				t.Fatalf("node %q skin=%d mesh=%d, want skin=0 mesh=0", n.Name, n.Skin, n.Mesh)
			}
			skinnedNodeCount++
		}
	}
	if skinnedNodeCount != 2 {
		t.Fatalf("skinnedNodeCount = %d, want 2", skinnedNodeCount)
	}
	prim := loaded.Meshes[0].Primitives[0]
	if prim.Joints0[1][0] != 259 || prim.Joints0[2][1] != 259 {
		t.Fatalf("260-joint Joints0 = %v, want index 259 preserved", prim.Joints0)
	}
	rawDoc := parseExportedGLBJSON(t, data)
	rawAccs := rawDoc["accessors"].([]any)
	if gotCT := int(rawAccs[prim.Attributes["JOINTS_0"]].(map[string]any)["componentType"].(float64)); gotCT != int(gltf.ComponentUnsignedShort) {
		t.Fatalf("260-joint JOINTS_0 componentType = %d, want UNSIGNED_SHORT (%d)", gotCT, gltf.ComponentUnsignedShort)
	}

	// Hidden skinned drawable with IncludeHidden: false exports 0 skins and 0 joints.
	meshA.SetVisible(false)
	var hiddenReport scenemodel.ExportReport
	hiddenData := exportBytes(t, built, scenemodel.ExportOptions{Report: &hiddenReport})
	if hiddenReport.Skins != 0 || hiddenReport.Nodes != 0 {
		t.Fatalf("all-hidden skinned scene report = %+v, want 0 skins and 0 nodes", hiddenReport)
	}
	if _, err := gltf.Load(hiddenData, nil); err != nil {
		t.Fatalf("gltf.Load all-hidden: %v", err)
	}

	// Validation error cases.
	j0 := scene3d.NewNode("j0")
	makeErrBuilt := func(skin *scenemodel.Skin, ps *scenemodel.PartSkin) *scenemodel.Built {
		return &scenemodel.Built{
			Drawables: []*scenemodel.Drawable{{
				Node:   scene3d.NewNode("bad_skin"),
				Object: "bad_skin",
				Skin:   skin,
				Parts:  []scenemodel.Part{{Mesh: triMesh, Material: mat, Skin: ps}},
			}},
		}
	}
	errCases := []struct {
		name string
		b    *scenemodel.Built
	}{
		{
			name: "nil joint node",
			b:    makeErrBuilt(&scenemodel.Skin{Name: "s", Joints: []*scene3d.Node{nil}}, &scenemodel.PartSkin{Joints: make([][4]uint16, 3), Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}}}),
		},
		{
			name: "joint index out of range",
			b:    makeErrBuilt(&scenemodel.Skin{Name: "s", Joints: []*scene3d.Node{j0}}, &scenemodel.PartSkin{Joints: [][4]uint16{{1, 0, 0, 0}, {}, {}}, Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}}}),
		},
		{
			name: "negative weight",
			b:    makeErrBuilt(&scenemodel.Skin{Name: "s", Joints: []*scene3d.Node{j0}}, &scenemodel.PartSkin{Joints: make([][4]uint16, 3), Weights: []math3d.Vec4{{X: -0.5}, {X: 1}, {X: 1}}}),
		},
		{
			name: "NaN inverseBindMatrix",
			b:    makeErrBuilt(&scenemodel.Skin{Name: "s", Joints: []*scene3d.Node{j0}, InverseBind: []math3d.Mat4{{float32(math.NaN())}}}, &scenemodel.PartSkin{Joints: make([][4]uint16, 3), Weights: []math3d.Vec4{{X: 1}, {X: 1}, {X: 1}}}),
		},
		{
			name: "mismatched PartSkin length",
			b:    makeErrBuilt(&scenemodel.Skin{Name: "s", Joints: []*scene3d.Node{j0}}, &scenemodel.PartSkin{Joints: make([][4]uint16, 2), Weights: []math3d.Vec4{{X: 1}, {X: 1}}}),
		},
	}
	for _, tc := range errCases {
		if err := scenemodel.ExportGLB(tc.b, &bytes.Buffer{}, scenemodel.ExportOptions{}); err == nil {
			t.Errorf("ExportGLB(%s) succeeded, want error", tc.name)
		}
	}
}

// TestExportGLBKeepsGLTFMaterialNames exports path-loaded glTF models and requires each source material's name back after gltf.Load, unnamed and default materials named material_<ID>, material files named by path, and duplicate names made unique with a ".001" suffix (#3764).
func TestExportGLBKeepsGLTFMaterialNames(t *testing.T) {
	quad := texturedQuadGLTF(t)
	unnamed := strings.Replace(quad, `"name":"checker",`, "", 1)
	noMaterial := strings.Replace(quad, `,"material":0`, "", 1)
	if unnamed == quad || noMaterial == quad {
		t.Fatal("texturedQuadGLTF changed; update the replacements")
	}
	fsys := fstest.MapFS{
		"models/crate.glb":              {Data: crateGLB(t)},
		"models/crate_copy.glb":         {Data: crateGLB(t)},
		"models/unnamed.gltf":           {Data: []byte(unnamed)},
		"models/default.gltf":           {Data: []byte(noMaterial)},
		"materials/red.material.yaml":   {Data: []byte("type: material\nversion: 1\nname: Red\nbaseColor: '#ff0000'\n")},
		"materials/plain.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Plain\n")},
	}
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: crate
        model: models/crate.glb
      - id: crate_copy
        x: 3
        model: models/crate_copy.glb
      - id: unnamed
        x: 6
        model: models/unnamed.gltf
      - id: default
        x: 9
        model: models/default.gltf
      - id: box
        x: 12
        mesh: box
        material: materials/red.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	data := exportBytes(t, built, scenemodel.ExportOptions{})
	if again := exportBytes(t, built, scenemodel.ExportOptions{}); !bytes.Equal(data, again) {
		t.Fatal("ExportGLB is not deterministic")
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	materialOf := func(nodeName string) string {
		t.Helper()
		for _, n := range loaded.Nodes {
			if n.Name == nodeName && n.Mesh >= 0 {
				return loaded.Materials[loaded.Meshes[n.Mesh].Primitives[0].Material].Name
			}
		}
		t.Fatalf("no exported mesh node %q", nodeName)
		return ""
	}
	var names []string
	for _, m := range loaded.Materials {
		names = append(names, m.Name)
	}
	want := []string{"Wood", "Brass", "Wood.001", "Brass.001", "materials/red.material.yaml"}
	for _, w := range want {
		if !slices.Contains(names, w) {
			t.Fatalf("material names = %q, want %q among them", names, w)
		}
	}
	if len(names) != 7 {
		t.Fatalf("material names = %q, want 7 materials", names)
	}
	seen := make(map[string]bool)
	for _, n := range names {
		if seen[n] {
			t.Fatalf("material names = %q, want unique names", names)
		}
		seen[n] = true
	}
	// The unnamed and the default glTF material each fall back to material_<MaterialID>.
	var fallback int
	for _, n := range names {
		if strings.HasPrefix(n, "material_") {
			fallback++
		}
	}
	if fallback != 2 {
		t.Fatalf("material names = %q, want 2 material_<ID> fallbacks", names)
	}
	if got := materialOf("box"); got != "materials/red.material.yaml" {
		t.Fatalf("box material = %q, want its material file path", got)
	}
	if got := materialOf("Crate"); got != "Wood" {
		t.Fatalf("Crate material = %q, want Wood", got)
	}
}

// TestPartMaterialExportNameMatchesExportGLB requires (*Part).MaterialExportName to return the name ExportGLB writes for every part's material: a material file without a name by its path, glTF materials by their source names, unnamed and default glTF materials as material_<ID>, while code-built materials are covered by TestExportGLBNamesCodeBuiltMaterials (#4038).
func TestPartMaterialExportNameMatchesExportGLB(t *testing.T) {
	quad := texturedQuadGLTF(t)
	unnamed := strings.Replace(quad, `"name":"checker",`, "", 1)
	noMaterial := strings.Replace(quad, `,"material":0`, "", 1)
	if unnamed == quad || noMaterial == quad {
		t.Fatal("texturedQuadGLTF changed; update the replacements")
	}
	fsys := fstest.MapFS{
		"models/crate.glb":            {Data: crateGLB(t)},
		"models/unnamed.gltf":         {Data: []byte(unnamed)},
		"models/default.gltf":         {Data: []byte(noMaterial)},
		"materials/red.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ff0000'\n")},
	}
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: crate
        model: models/crate.glb
      - id: unnamed
        x: 3
        model: models/unnamed.gltf
      - id: default
        x: 6
        model: models/default.gltf
      - id: box
        x: 9
        mesh: box
        material: materials/red.material.yaml
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{}), nil)
	if err != nil {
		t.Fatal(err)
	}
	var exported []string
	for _, m := range loaded.Materials {
		exported = append(exported, m.Name)
	}
	var fromParts []string
	seen := make(map[uint32]bool)
	for _, d := range built.Drawables {
		for i := range d.Parts {
			p := &d.Parts[i]
			if !seen[p.MaterialID] {
				seen[p.MaterialID] = true
				fromParts = append(fromParts, p.MaterialExportName())
			}
			if d.Object == "box" && p.MaterialExportName() != "materials/red.material.yaml" {
				t.Errorf("box MaterialExportName = %q, want its material file path", p.MaterialExportName())
			}
		}
	}
	slices.Sort(exported)
	slices.Sort(fromParts)
	if !slices.Equal(fromParts, exported) {
		t.Fatalf("MaterialExportName values = %q, ExportGLB material names = %q", fromParts, exported)
	}
	for _, want := range []string{"Wood", "Brass", "materials/red.material.yaml"} {
		if !slices.Contains(fromParts, want) {
			t.Errorf("MaterialExportName values = %q, want %q among them", fromParts, want)
		}
	}
	var fallback int
	for _, n := range fromParts {
		if strings.HasPrefix(n, "material_") {
			fallback++
		}
	}
	if fallback != 2 {
		t.Errorf("MaterialExportName values = %q, want 2 material_<ID> fallbacks", fromParts)
	}
}

// TestPartSourceMaterialName requires (*Part).SourceMaterialName to return a part's source glTF material name, "" for unnamed and default glTF materials, material files and code-built materials, a real name that equals the material_<MaterialID> fallback as it is, the glTF name under a materialOverlay file and on a part with generated LODs, and (*Part).MaterialFile to return only the path of a material file the part draws (#4112).
func TestPartSourceMaterialName(t *testing.T) {
	quad := texturedQuadGLTF(t)
	named := func(name string) string {
		s := strings.Replace(quad, `"name":"checker"`, `"name":"`+name+`"`, 1)
		if s == quad {
			t.Fatal("texturedQuadGLTF changed; update the replacements")
		}
		return s
	}
	unnamed := strings.Replace(quad, `"name":"checker",`, "", 1)
	noMaterial := strings.Replace(quad, `,"material":0`, "", 1)
	if unnamed == quad || noMaterial == quad {
		t.Fatal("texturedQuadGLTF changed; update the replacements")
	}
	fsys := fstest.MapFS{
		"models/lookalike.gltf":         {Data: []byte(named("material_0"))},
		"models/armor.gltf":             {Data: []byte(named("Armor"))},
		"models/unnamed.gltf":           {Data: []byte(unnamed)},
		"models/default.gltf":           {Data: []byte(noMaterial)},
		"models/statue.glb":             {Data: texturedSphereGLB(t, makeSubdividedUVSphere(24, 16), lodCheckerTexturePNG(t))},
		"models/statue.glb.import.yaml": {Data: []byte("version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: 0.25\n")},
		"materials/red.material.yaml":   {Data: []byte("type: material\nversion: 1\nbaseColor: '#ff0000'\n")},
	}
	// lookalike comes first so its glTF material gets MaterialID 0 and its real name equals the generated fallback.
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: lookalike
        model: models/lookalike.gltf
      - id: armor
        model: models/armor.gltf
      - id: unnamed
        model: models/unnamed.gltf
      - id: default
        model: models/default.gltf
      - id: replaced
        model: models/armor.gltf
        material: materials/red.material.yaml
      - id: local
        model: models/armor.gltf
        material: materials/red.material.yaml
        localMaterial: true
      - id: overlay
        model: models/armor.gltf
        material: materials/red.material.yaml
        materialOverlay: true
      - id: box
        mesh: box
        material: materials/red.material.yaml
      - id: plain
        mesh: box
      - id: statue
        model: models/statue.glb
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	const file = "materials/red.material.yaml"
	want := map[string]struct{ source, file string }{
		"lookalike": {source: "material_0"},
		"armor":     {source: "Armor"},
		"unnamed":   {},
		"default":   {},
		"replaced":  {file: file},
		"local":     {file: file},
		"overlay":   {source: "Armor"},
		"box":       {file: file},
		"plain":     {},
		"statue":    {source: "Globe"},
	}
	checked := make(map[string]bool)
	for _, d := range built.Drawables {
		w, ok := want[d.Object]
		if !ok {
			continue
		}
		for i := range d.Parts {
			p := &d.Parts[i]
			checked[d.Object] = true
			if got := p.SourceMaterialName(); got != w.source {
				t.Errorf("%s SourceMaterialName = %q, want %q", d.Object, got, w.source)
			}
			if got := p.MaterialFile(); got != w.file {
				t.Errorf("%s MaterialFile = %q, want %q", d.Object, got, w.file)
			}
			switch d.Object {
			case "lookalike":
				if p.MaterialID != 0 || p.MaterialExportName() != "material_0" {
					t.Errorf("lookalike MaterialID = %d, MaterialExportName = %q, want 0 and material_0", p.MaterialID, p.MaterialExportName())
				}
			case "default", "unnamed":
				// The generated fallback still names the export, but is not reported as a source name.
				if fallback := fmt.Sprintf("material_%d", p.MaterialID); p.MaterialExportName() != fallback {
					t.Errorf("%s MaterialExportName = %q, want %q", d.Object, p.MaterialExportName(), fallback)
				}
			case "statue":
				if len(p.LODs) < 2 {
					t.Errorf("statue part has %d LODs, want generated levels", len(p.LODs))
				}
			}
		}
	}
	for id := range want {
		if !checked[id] {
			t.Errorf("no part built for object %q", id)
		}
	}

	codeBuilt := scenemodel.Part{Material: scenemodel.Material{Name: "Steel"}}
	if got := codeBuilt.SourceMaterialName(); got != "" {
		t.Errorf("code-built SourceMaterialName = %q, want empty", got)
	}
	if got := codeBuilt.MaterialFile(); got != "" {
		t.Errorf("code-built MaterialFile = %q, want empty", got)
	}
}

// TestExportGLBNamesCodeBuiltMaterials exports parts built in code and requires each Material.Name back, a repeated name made unique with a ".001" suffix in export order, and an unnamed material still falling back to material_<MaterialID> (#3868), with MaterialExportName giving the same names before the suffix (#4038).
func TestExportGLBNamesCodeBuiltMaterials(t *testing.T) {
	tri := render3d.Mesh{Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}}, Indices: []uint32{0, 1, 2}}
	part := func(id uint32, name string) scenemodel.Part {
		return scenemodel.Part{Mesh: tri, MaterialID: id, Material: scenemodel.Material{Name: name, BaseColor: math3d.Vec4{X: float32(id) / 4, W: 1}, Roughness: 1}}
	}
	built := &scenemodel.Built{Drawables: []*scenemodel.Drawable{{
		Node:   scene3d.NewNode("kit"),
		Object: "kit",
		Parts:  []scenemodel.Part{part(0, "brass"), part(1, "brass"), part(2, ""), part(3, "leather"), part(1, "ignored")},
	}}}
	data := exportBytes(t, built, scenemodel.ExportOptions{})
	if again := exportBytes(t, built, scenemodel.ExportOptions{}); !bytes.Equal(data, again) {
		t.Fatal("ExportGLB is not deterministic")
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range loaded.Materials {
		names = append(names, m.Name)
	}
	if want := []string{"brass", "brass.001", "material_2", "leather"}; !slices.Equal(names, want) {
		t.Fatalf("material names = %q, want %q", names, want)
	}
	// MaterialExportName gives each part's name before ExportGLB makes repeats unique (#4038).
	var fromParts []string
	for i := range built.Drawables[0].Parts[:4] {
		fromParts = append(fromParts, built.Drawables[0].Parts[i].MaterialExportName())
	}
	if want := []string{"brass", "brass", "material_2", "leather"}; !slices.Equal(fromParts, want) {
		t.Fatalf("MaterialExportName values = %q, want %q", fromParts, want)
	}
}

// uv2QuadGLTF is a glTF quad whose primitive has TEXCOORD_0 and a distinct TEXCOORD_1, as a model with a lightmap unwrap has.
func uv2QuadGLTF(uv2 [4][2]float32) string {
	var bin bytes.Buffer
	put := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	corners := [4][2]float32{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}}
	for _, c := range corners {
		put(c[0], 0, c[1])
	}
	for range corners {
		put(0, 1, 0)
	}
	for _, c := range corners {
		put((c[0]+1)/2, (c[1]+1)/2)
	}
	for _, uv := range uv2 {
		put(uv[0], uv[1])
	}
	for _, i := range []uint16{0, 2, 1, 0, 3, 2} {
		_ = binary.Write(&bin, binary.LittleEndian, i)
	}
	buf := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	return fmt.Sprintf(`{"asset":{"version":"2.0"},"scene":0,"scenes":[{"nodes":[0]}],"nodes":[{"name":"Quad","mesh":0}],
"meshes":[{"name":"Quad","primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2,"TEXCOORD_1":3},"indices":4}]}],
"accessors":[{"bufferView":0,"componentType":5126,"count":4,"type":"VEC3","min":[-1,0,-1],"max":[1,0,1]},{"bufferView":1,"componentType":5126,"count":4,"type":"VEC3"},{"bufferView":2,"componentType":5126,"count":4,"type":"VEC2"},{"bufferView":3,"componentType":5126,"count":4,"type":"VEC2"},{"bufferView":4,"componentType":5123,"count":6,"type":"SCALAR"}],
"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":48},{"buffer":0,"byteOffset":48,"byteLength":48},{"buffer":0,"byteOffset":96,"byteLength":32},{"buffer":0,"byteOffset":128,"byteLength":32},{"buffer":0,"byteOffset":160,"byteLength":12}],
"buffers":[{"byteLength":172,"uri":%q}]}`, buf)
}

// TestExportGLBWritesTexCoord1 exports a glTF model with TEXCOORD_1, reloads the GLB with gltf.Load and requires the same TexCoords1 within float32 precision, shared by two placements, and a "texcoord_1" skip entry instead of an invalid TEXCOORD_1 when a mesh has UV2s but no UVs (#3763).
func TestExportGLBWritesTexCoord1(t *testing.T) {
	uv2 := [4][2]float32{{0.125, 0.0625}, {0.4375, 0.0625}, {0.4375, 0.3}, {0.125, 0.3}}
	fsys := fstest.MapFS{"models/quad.gltf": {Data: []byte(uv2QuadGLTF(uv2))}}
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: a
        model: models/quad.gltf
      - id: b
        x: 3
        model: models/quad.gltf
`
	build := func() *scenemodel.Built {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatal(err)
		}
		return built
	}
	built := build()
	src, err := gltf.Load([]byte(uv2QuadGLTF(uv2)), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := src.Meshes[0].Primitives[0].TexCoords1
	if len(want) != 4 {
		t.Fatalf("source TexCoords1 = %v, want 4", want)
	}

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report})
	if !bytes.Equal(data, exportBytes(t, built, scenemodel.ExportOptions{})) {
		t.Fatal("ExportGLB is not deterministic")
	}
	for _, s := range report.Skipped {
		if s.Kind == "texcoord_1" {
			t.Fatalf("unexpected skip %+v", s)
		}
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Meshes) != 1 {
		t.Fatalf("meshes = %d, want the two placements to share one", len(loaded.Meshes))
	}
	prim := loaded.Meshes[0].Primitives[0]
	if len(prim.TexCoords1) != len(want) || len(prim.TexCoords0) != len(want) {
		t.Fatalf("TexCoords0/1 = %d/%d values, want %d", len(prim.TexCoords0), len(prim.TexCoords1), len(want))
	}
	for i := range want {
		if prim.TexCoords1[i] != want[i] {
			t.Fatalf("TexCoords1[%d] = %v, want %v", i, prim.TexCoords1[i], want[i])
		}
	}

	stripped := build()
	for _, d := range stripped.Drawables {
		for pi := range d.Parts {
			d.Parts[pi].Mesh.UVs = nil
		}
	}
	report = scenemodel.ExportReport{}
	loaded, err = gltf.Load(exportBytes(t, stripped, scenemodel.ExportOptions{Report: &report}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := loaded.Meshes[0].Primitives[0]; len(p.TexCoords0) != 0 || len(p.TexCoords1) != 0 {
		t.Fatalf("TexCoords0/1 = %v/%v without UVs, want none", p.TexCoords0, p.TexCoords1)
	}
	var skipped []string
	for _, s := range report.Skipped {
		if s.Kind == "texcoord_1" {
			skipped = append(skipped, s.Target)
		}
	}
	if !slices.Equal(skipped, []string{"a", "b"}) {
		t.Fatalf("texcoord_1 skips = %v (report %+v), want a and b", skipped, report.Skipped)
	}
}

// TestExportGLBMorphTargetsRoundTrip places the Khronos AnimatedMorphCube (two targets) twice with different weights, exports it, and reloads the GLB with gltf.Load: the same target count, POSITION and NORMAL deltas and base positions within float32 precision, the target names, each drawable's weights on its own mesh, and a weights channel that samples back to its keys (#3762).
func TestExportGLBMorphTargetsRoundTrip(t *testing.T) {
	dir := filepath.Join("..", "gltf", "testdata", "khronos", "AnimatedMorphCube", "glTF")
	src, err := gltf.LoadFS(os.DirFS(dir), "AnimatedMorphCube.gltf")
	if err != nil {
		t.Fatal(err)
	}
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: cube
        model: AnimatedMorphCube.gltf
      - id: bent
        x: 3
        model: AnimatedMorphCube.gltf
        morphWeights: {angle: 0.5}
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(os.DirFS(dir)))
	if err != nil {
		t.Fatal(err)
	}
	var cube, bent *scenemodel.Drawable
	for _, d := range built.Drawables {
		switch d.Object {
		case "cube":
			cube = d
		case "bent":
			bent = d
		}
	}
	if cube == nil || bent == nil {
		t.Fatal("missing morph drawables")
	}
	if err := cube.SetMorphWeights([]float32{0.25, 0}); err != nil {
		t.Fatal(err)
	}
	times := []float32{0, 0.5, 1}
	keys := [][]float32{{0, 0}, {0.5, 0.25}, {1, 0}}
	anim := scenemodel.GLBAnimation{Name: "morph", Times: times, Channels: []scenemodel.GLBChannel{{Node: cube.Node, Path: scenemodel.GLBPathWeights, Weights: keys}}}

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}, Report: &report})
	if !bytes.Equal(data, exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}})) {
		t.Fatal("ExportGLB is not deterministic")
	}
	for _, s := range report.Skipped {
		if s.Kind == "morph_targets" || s.Kind == "animation_channel" {
			t.Fatalf("unexpected skip %+v", s)
		}
	}
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	srcMesh := &src.Meshes[0]
	srcPrim := &srcMesh.Primitives[0]
	meshOf := func(name string) int {
		t.Helper()
		for _, n := range loaded.Nodes {
			if n.Name == name && n.Mesh >= 0 {
				return n.Mesh
			}
		}
		t.Fatalf("no exported mesh node %q", name)
		return -1
	}
	cubeMesh := meshOf("AnimatedMorphCube")
	if len(loaded.Meshes) != 2 {
		t.Fatalf("meshes = %d, want one per drawable since their weights differ", len(loaded.Meshes))
	}
	wantWeights := map[int][]float32{cubeMesh: {0.25, 0}, 1 - cubeMesh: {0, 0.5}}
	for mi, want := range wantWeights {
		m := &loaded.Meshes[mi]
		if !slices.Equal(m.Weights, want) {
			t.Fatalf("mesh %d weights = %v, want %v", mi, m.Weights, want)
		}
		if got, want := m.TargetNames(), []string{"thin", "angle"}; !slices.Equal(got, want) {
			t.Fatalf("mesh %d targetNames = %q, want %q", mi, got, want)
		}
		if len(m.Primitives) != 1 {
			t.Fatalf("mesh %d primitives = %d, want 1", mi, len(m.Primitives))
		}
		p := &m.Primitives[0]
		if len(p.Targets) != len(srcPrim.Targets) {
			t.Fatalf("mesh %d targets = %d, want %d", mi, len(p.Targets), len(srcPrim.Targets))
		}
		if len(p.Positions) != len(srcPrim.Positions) {
			t.Fatalf("mesh %d vertices = %d, want %d", mi, len(p.Positions), len(srcPrim.Positions))
		}
		for v := range srcPrim.Positions {
			assertExportVec3Near(t, fmt.Sprintf("mesh %d base position %d", mi, v), p.Positions[v], srcPrim.Positions[v], 1e-6)
		}
		for ti := range srcPrim.Targets {
			st, gt := &srcPrim.Targets[ti], &p.Targets[ti]
			if len(gt.Positions) != len(st.Positions) || len(gt.Normals) != len(st.Normals) {
				t.Fatalf("mesh %d target %d has %d/%d position/normal deltas, want %d/%d", mi, ti, len(gt.Positions), len(gt.Normals), len(st.Positions), len(st.Normals))
			}
			for v := range st.Positions {
				assertExportVec3Near(t, fmt.Sprintf("mesh %d target %d position delta %d", mi, ti, v), gt.Positions[v], st.Positions[v], 1e-6)
			}
			for v := range st.Normals {
				assertExportVec3Near(t, fmt.Sprintf("mesh %d target %d normal delta %d", mi, ti, v), gt.Normals[v], st.Normals[v], 1e-6)
			}
		}
	}
	if len(loaded.Animations) != 1 || len(loaded.Animations[0].Channels) != 1 {
		t.Fatalf("animations = %+v, want one weights channel", loaded.Animations)
	}
	ch := &loaded.Animations[0].Channels[0]
	if ch.Path != gltf.PathWeights || loaded.Nodes[ch.TargetNode].Mesh != cubeMesh {
		t.Fatalf("channel targets node %d path %s, want the cube's mesh node and weights", ch.TargetNode, ch.Path)
	}
	for k, tm := range times {
		if got := ch.Sample(tm).Weights; !slices.Equal(got, keys[k]) {
			t.Fatalf("weights at %gs = %v, want %v", tm, got, keys[k])
		}
	}
}

// TestExportGLBMorphWeightsChannelErrors checks that a weights channel with the wrong count per key is an error, one on a node without morph targets is reported and left out, and EncodeGLB, which wraps ExportGLB, writes weights channels too (#3762, #4179).
func TestExportGLBMorphWeightsChannelErrors(t *testing.T) {
	dir := filepath.Join("..", "gltf", "testdata", "khronos", "AnimatedMorphCube", "glTF")
	doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: cube\n        model: AnimatedMorphCube.gltf\n      - id: box\n        x: 3\n        mesh: box\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(os.DirFS(dir)))
	if err != nil {
		t.Fatal(err)
	}
	var cube *scenemodel.Drawable
	for _, d := range built.Drawables {
		if d.Object == "cube" {
			cube = d
		}
	}
	times := []float32{0, 1}
	bad := scenemodel.GLBAnimation{Name: "bad", Times: times, Channels: []scenemodel.GLBChannel{{Node: cube.Node, Path: scenemodel.GLBPathWeights, Weights: [][]float32{{0}, {1}}}}}
	if err := scenemodel.ExportGLB(built, io.Discard, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{bad}}); err == nil || !strings.Contains(err.Error(), "1 weights per key for 2 morph targets") {
		t.Fatalf("ExportGLB(wrong weight count) error = %v", err)
	}
	ragged := scenemodel.GLBAnimation{Name: "ragged", Times: times, Channels: []scenemodel.GLBChannel{{Node: cube.Node, Path: scenemodel.GLBPathWeights, Weights: [][]float32{{0, 1}, {1}}}}}
	if err := scenemodel.ExportGLB(built, io.Discard, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{ragged}}); err == nil {
		t.Fatal("ExportGLB accepted a weights channel with a different count per key")
	}
	onBox := scenemodel.GLBAnimation{Name: "box", Times: times, Channels: []scenemodel.GLBChannel{
		{Node: built.Objects["box"], Path: scenemodel.GLBPathWeights, Weights: [][]float32{{0, 1}, {1, 0}}},
		{Node: built.Objects["box"], Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{{}, {Y: 1}}},
	}}
	var report scenemodel.ExportReport
	loaded, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{onBox}, Report: &report}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Animations) != 1 || len(loaded.Animations[0].Channels) != 1 || loaded.Animations[0].Channels[0].Path != gltf.PathTranslation {
		t.Fatalf("animations = %+v, want only the translation channel", loaded.Animations)
	}
	if !slices.ContainsFunc(report.Skipped, func(s scenemodel.ExportSkipped) bool {
		return s.Kind == "animation_channel" && s.Target == "box" && strings.Contains(s.Detail, "weights")
	}) {
		t.Fatalf("report = %+v, want the weights channel on box recorded", report.Skipped)
	}

	weightsOnly := scenemodel.GLBAnimation{Name: "w", Times: times, Channels: []scenemodel.GLBChannel{{Node: cube.Node, Path: scenemodel.GLBPathWeights, Weights: [][]float32{{0, 1}, {1, 0}}}}}
	withWeights, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{Animations: []scenemodel.GLBAnimation{weightsOnly}})
	if err != nil {
		t.Fatalf("EncodeGLB with a weights channel: %v", err)
	}
	if loaded, err = gltf.Load(withWeights, nil); err != nil {
		t.Fatal(err)
	}
	if len(loaded.Animations) != 1 || len(loaded.Animations[0].Channels) != 1 || loaded.Animations[0].Channels[0].Path != gltf.PathWeights {
		t.Fatalf("EncodeGLB animations = %+v, want the weights channel", loaded.Animations)
	}
}

// TestExportGLBTextureNameRoundTrip verifies that ExportGLB writes a glTF texture's own image name (and leaves unnamed glTF images unnamed) so repeated Build + ExportGLB round trips do not nest "image N (...)" wrappers, while Texture.Name keeps its index label for diagnostics and explicit caller renames are honored (#3919).
func TestExportGLBTextureNameRoundTrip(t *testing.T) {
	solidImg := func(c color.NRGBA) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
		}
		return img
	}
	tri := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2},
	}

	// Build an initial GLB containing:
	// - image 0 named "baseColor"
	// - image 1 unnamed ("")
	// - image 2 literally named "image 2" (must survive without prefix stripping)
	seedBuilt := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{
			{
				Node:   scene3d.NewNode("named_mesh"),
				Object: "named_mesh",
				Parts: []scenemodel.Part{{
					Mesh:       tri,
					MeshID:     1,
					MaterialID: 1,
					Material: scenemodel.Material{
						Name:             "MatNamed",
						BaseColor:        math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
						Roughness:        1,
						BaseColorTexture: &scenemodel.Texture{Name: "baseColor", Image: solidImg(color.NRGBA{R: 220, G: 40, B: 40, A: 255})},
					},
				}},
			},
			{
				Node:   scene3d.NewNode("unnamed_mesh"),
				Object: "unnamed_mesh",
				Parts: []scenemodel.Part{{
					Mesh:       tri,
					MeshID:     1,
					MaterialID: 2,
					Material: scenemodel.Material{
						Name:             "MatUnnamed",
						BaseColor:        math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
						Roughness:        1,
						BaseColorTexture: &scenemodel.Texture{Image: solidImg(color.NRGBA{R: 40, G: 220, B: 40, A: 255})},
					},
				}},
			},
			{
				Node:   scene3d.NewNode("literal_mesh"),
				Object: "literal_mesh",
				Parts: []scenemodel.Part{{
					Mesh:       tri,
					MeshID:     1,
					MaterialID: 3,
					Material: scenemodel.Material{
						Name:             "MatLiteral",
						BaseColor:        math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
						Roughness:        1,
						BaseColorTexture: &scenemodel.Texture{Name: "image 2", Image: solidImg(color.NRGBA{R: 40, G: 40, B: 220, A: 255})},
					},
				}},
			},
		},
	}

	glbData := exportBytes(t, seedBuilt, scenemodel.ExportOptions{})
	sceneDoc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: m\n        model: models/model.glb\n"))
	if err != nil {
		t.Fatal(err)
	}

	checkImages := func(step string, data []byte, wantNames []string) {
		t.Helper()
		loaded, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatalf("%s: gltf.Load: %v", step, err)
		}
		if len(loaded.Images) != len(wantNames) {
			t.Fatalf("%s: len(Images) = %d, want %d", step, len(loaded.Images), len(wantNames))
		}
		rawDoc := parseExportedGLBJSON(t, data)
		rawImages := rawDoc["images"].([]any)
		for i, want := range wantNames {
			if got := loaded.Images[i].Name; got != want {
				t.Fatalf("%s: Images[%d].Name = %q, want %q", step, i, got, want)
			}
			rawImg := rawImages[i].(map[string]any)
			if want == "" {
				if _, exists := rawImg["name"]; exists {
					t.Fatalf("%s: raw images[%d] has unexpected name %q, want omitted", step, i, rawImg["name"])
				}
			}
		}
	}

	checkImages("seed", glbData, []string{"baseColor", "", "image 2"})

	// Round-trip 3 times through Assets (path-loaded) and once through a plain ModelResolver.
	for round := 1; round <= 4; round++ {
		var resolver scenemodel.ModelResolver
		if round <= 3 {
			resolver = scenemodel.NewAssets(fstest.MapFS{"models/model.glb": {Data: glbData}})
		} else {
			doc, err := gltf.Load(glbData, nil)
			if err != nil {
				t.Fatalf("round %d: gltf.Load: %v", round, err)
			}
			resolver = docMapResolver{"models/model.glb": doc}
		}
		built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), resolver)
		if err != nil {
			t.Fatalf("round %d: Build: %v", round, err)
		}
		wantLabels := map[string]string{
			"named_mesh":   "image 0 (baseColor)",
			"unnamed_mesh": "image 1",
			"literal_mesh": "image 2 (image 2)",
		}
		seenLabels := make(map[string]string, len(wantLabels))
		for _, d := range built.Drawables {
			if len(d.Parts) == 0 || d.Parts[0].Material.BaseColorTexture == nil {
				continue
			}
			seenLabels[d.Node.Name] = d.Parts[0].Material.BaseColorTexture.Name
		}
		for nodeName, want := range wantLabels {
			if got := seenLabels[nodeName]; got != want {
				t.Fatalf("round %d: %s Texture.Name = %q, want %q", round, nodeName, got, want)
			}
		}
		glbData = exportBytes(t, built, scenemodel.ExportOptions{})
		checkImages(fmt.Sprintf("round %d", round), glbData, []string{"baseColor", "", "image 2"})
	}

	// Explicitly overwriting Texture.Name after Build overrides the exported glTF image name,
	// and a subsequent round trip keeps the new name without nesting.
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"models/model.glb": {Data: glbData}}))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range built.Drawables {
		if d.Node.Name == "unnamed_mesh" {
			d.Parts[0].Material.BaseColorTexture.Name = "renamed_albedo"
		}
	}
	renamedGLB := exportBytes(t, built, scenemodel.ExportOptions{})
	checkImages("renamed", renamedGLB, []string{"baseColor", "renamed_albedo", "image 2"})

	reloaded, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"models/model.glb": {Data: renamedGLB}}))
	if err != nil {
		t.Fatal(err)
	}
	checkImages("renamed round-trip", exportBytes(t, reloaded, scenemodel.ExportOptions{}), []string{"baseColor", "renamed_albedo", "image 2"})

	// Material-file textures keep their path name across initial export and subsequent round trips.
	matScene, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: floor\n        mesh: box\n        material: materials/floor.material.yaml\n"))
	if err != nil {
		t.Fatal(err)
	}
	matBuilt, err := scenemodel.Build(matScene, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{
		"textures/checker.png":          {Data: checkerPNG(t)},
		"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Floor\ntexture: textures/checker.png\n")},
	}))
	if err != nil {
		t.Fatal(err)
	}
	matGLB := exportBytes(t, matBuilt, scenemodel.ExportOptions{})
	checkImages("material file export", matGLB, []string{"textures/checker.png"})
	matRTBuilt, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), scenemodel.NewAssets(fstest.MapFS{"models/model.glb": {Data: matGLB}}))
	if err != nil {
		t.Fatal(err)
	}
	checkImages("material file round-trip", exportBytes(t, matRTBuilt, scenemodel.ExportOptions{}), []string{"textures/checker.png"})
}
