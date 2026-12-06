package scenemodel_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/gametest"
	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/ktx2"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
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
	if math.Abs(float64(got.X-want.X)) > tol ||
		math.Abs(float64(got.Y-want.Y)) > tol ||
		math.Abs(float64(got.Z-want.Z)) > tol {
		t.Fatalf("%s = %v, want %v (tol %g)", label, got, want, tol)
	}
}

func assertExportQuatNear(t *testing.T, label string, got, want math3d.Quat, tol float64) {
	t.Helper()
	gn := got.Norm()
	wn := want.Norm()
	dot := math.Abs(float64(gn.X*wn.X + gn.Y*wn.Y + gn.Z*wn.Z + gn.W*wn.W))
	if 1-dot > tol {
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

// buildCompositeExportScene constructs a scene combining primitives, a CSG
// object, a glTF model (crate.glb), and a GridMap, plus PNG and JPEG textures.
func buildCompositeExportScene(t *testing.T) (*sceneformat.SceneDoc, *scenemodel.Assets, *scenemodel.Built) {
	t.Helper()
	scenemodel.ClearCSGCache()
	jpegTex := encodeTestJPEG(t, ktx2CheckerImage(8, color.NRGBA{R: 210, G: 70, B: 50, A: 255}, color.NRGBA{R: 50, G: 130, B: 200, A: 255}))
	gridYAML := `version: 1
name: Tiles
cellSize: [2, 2, 2]
meshLibrary: models/crate.glb
boxes:
  - min: [0, 0, 0]
    max: [1, 0, 0]
    tile: Crate
cells:
  - at: [0, 1, 0]
    tile: Lid
    orientation: 4
`
	fsys := fstest.MapFS{
		"models/crate.glb":                 {Data: crateGLB(t)},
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

// TestExportGLBDeterminismGoldenAndValidatorReport verifies byte-identical
// deterministic output across repeated exports and fresh builds, checks golden
// GLB fixtures covering primitives, CSG, glTF model, and GridMap, and verifies
// the committed Khronos glTF-Validator report matches their SHA-256 hashes with
// zero errors and zero warnings.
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

	fixtures := map[string][]byte{
		"repro.glb":     reproGLB1,
		"composite.glb": compGLB1,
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
	if math.Abs(float64(armNode.Translation.X-authoredArm.Pos.X)) < 0.1 {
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
	if ratio > maxRatio {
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

	// Material 0: FullMaps — base color PNG embedded, nearest + clamp-to-edge sampler, HDR emissive strength 2.5.
	m0 := loaded.Materials[0]
	if m0.BaseColorTexture == nil {
		t.Fatal("FullMaps missing baseColorTexture")
	}
	if !m0.DoubleSided {
		t.Fatal("FullMaps doubleSided = false, want true")
	}
	if math.Abs(float64(m0.MetallicFactor-0.3)) > 1e-5 || math.Abs(float64(m0.RoughnessFactor-0.6)) > 1e-5 {
		t.Fatalf("FullMaps metallic/roughness = (%v, %v), want (0.3, 0.6)", m0.MetallicFactor, m0.RoughnessFactor)
	}
	emStrength, err := m0.EmissiveStrength()
	if err != nil {
		t.Fatalf("FullMaps EmissiveStrength: %v", err)
	}
	if math.Abs(float64(emStrength-2.5)) > 1e-4 {
		t.Fatalf("FullMaps emissiveStrength = %v, want 2.5", emStrength)
	}
	samp := loaded.Samplers[loaded.Textures[m0.BaseColorTexture.TextureIndex].Sampler]
	if samp.MagFilter != gltf.FilterNearest || samp.MinFilter != gltf.FilterNearest {
		t.Fatalf("FullMaps sampler filter = (%d, %d), want Nearest", samp.MagFilter, samp.MinFilter)
	}
	if samp.WrapS != gltf.WrapClampToEdge || samp.WrapT != gltf.WrapClampToEdge {
		t.Fatalf("FullMaps sampler wrap = (%d, %d), want ClampToEdge", samp.WrapS, samp.WrapT)
	}

	// Material 1: KtxOnly — base color texture not embedded (KTX2 skipped).
	if loaded.Materials[1].BaseColorTexture != nil {
		t.Fatal("KtxOnly unexpectedly exported a baseColorTexture")
	}

	// Material 3: mask_tri — AlphaMask with alphaCutoff 0.35, plus TANGENT and COLOR_0 on its mesh.
	m3 := loaded.Materials[3]
	if m3.AlphaMode != gltf.AlphaMask || math.Abs(float64(m3.AlphaCutoff-0.35)) > 1e-5 || !m3.DoubleSided {
		t.Fatalf("mask_tri material = %+v, want MASK cutoff 0.35 doubleSided", m3)
	}
	maskPrim := loaded.Meshes[loaded.Nodes[3].Mesh].Primitives[0]
	if len(maskPrim.Tangents) != 3 {
		t.Fatalf("mask_tri tangents = %d, want 3", len(maskPrim.Tangents))
	}
	if len(maskPrim.Colors0) != 3 || math.Abs(float64(maskPrim.Colors0[1].W-0.5)) > 1e-5 {
		t.Fatalf("mask_tri colors0 = %+v, want 3 linear RGBA colors", maskPrim.Colors0)
	}

	// Verify all skipped items were reported rather than silently dropped.
	skippedKinds := make(map[string]int)
	for _, s := range report.Skipped {
		skippedKinds[s.Kind]++
	}
	for _, wantKind := range []string{
		"ktx2_texture",
		"normal_texture",
		"metallic_roughness_texture",
		"occlusion_texture",
		"emissive_texture",
		"shader_material",
		"camera",
		"light",
	} {
		if skippedKinds[wantKind] == 0 {
			t.Errorf("report.Skipped missing kind %q (got %+v)", wantKind, report.Skipped)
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
	if gotLen := extremeLoaded.Nodes[0].Rotation.Len(); math.Abs(float64(gotLen-1)) > 1e-5 {
		t.Fatalf("extreme node rotation len = %v, want 1", gotLen)
	}
	extPrim := extremeLoaded.Meshes[0].Primitives[0]
	if gotLen := extPrim.Normals[0].Len(); math.Abs(float64(gotLen-1)) > 1e-5 {
		t.Fatalf("extreme normal len = %v, want 1", gotLen)
	}
	extTan := math3d.Vec3{X: extPrim.Tangents[0].X, Y: extPrim.Tangents[0].Y, Z: extPrim.Tangents[0].Z}
	if gotLen := extTan.Len(); math.Abs(float64(gotLen-1)) > 1e-5 {
		t.Fatalf("extreme tangent xyz len = %v, want 1", gotLen)
	}
}
