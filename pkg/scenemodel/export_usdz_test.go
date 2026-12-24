package scenemodel_test

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// verifyUSDZZipContract asserts that data is a valid uncompressed (Store) ZIP
// archive with no data descriptors, first entry a .usda layer, and every
// entry's raw payload offset strictly divisible by 64 bytes.
func verifyUSDZZipContract(t *testing.T, data []byte) (*zip.Reader, string) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("zip.NewReader: %v", err)
	}
	if len(zr.File) == 0 {
		t.Fatalf("USDZ archive has 0 entries")
	}
	if !strings.HasSuffix(zr.File[0].Name, ".usda") {
		t.Fatalf("first USDZ entry = %q, want .usda root layer", zr.File[0].Name)
	}

	var rootUSDA string
	for i, f := range zr.File {
		if f.Method != zip.Store {
			t.Fatalf("entry %d (%q) method = %d, want 0 (Store)", i, f.Name, f.Method)
		}
		if f.Flags&0x08 != 0 {
			t.Fatalf("entry %d (%q) sets ZIP data descriptor flag (0x08), forbidden by USDZ spec", i, f.Name)
		}
		off, err := f.DataOffset()
		if err != nil {
			t.Fatalf("entry %d (%q) DataOffset: %v", i, f.Name, err)
		}
		if off%64 != 0 {
			t.Fatalf("entry %d (%q) data offset %d is not 64-byte aligned (rem=%d)", i, f.Name, off, off%64)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open entry %q: %v", f.Name, err)
		}
		raw, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read entry %q: %v", f.Name, err)
		}
		if uint64(len(raw)) != f.UncompressedSize64 {
			t.Fatalf("entry %q size mismatch: read %d != header %d", f.Name, len(raw), f.UncompressedSize64)
		}
		// Cross-check the raw bytes at DataOffset match the read content (mmap invariant).
		if !bytes.Equal(data[off:off+int64(len(raw))], raw) {
			t.Fatalf("entry %q raw slice at offset %d does not match uncompressed payload", f.Name, off)
		}
		if i == 0 {
			rootUSDA = string(raw)
		}
	}

	// Verify local file header signature at byte 0 and absence of data descriptor bit.
	if len(data) < 30 || binary.LittleEndian.Uint32(data[0:4]) != 0x04034b50 {
		t.Fatalf("missing ZIP local file header signature at offset 0")
	}
	return zr, rootUSDA
}

func TestExportUSDZAlignmentDeterminismAndRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(exportReproSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	var report scenemodel.ExportReport
	var buf1 bytes.Buffer
	if err := scenemodel.ExportUSDZ(built, &buf1, scenemodel.USDZExportOptions{Report: &report}); err != nil {
		t.Fatalf("ExportUSDZ: %v", err)
	}
	if report.Nodes != 3 || report.Meshes != 3 || report.Materials != 1 || report.Textures != 0 {
		t.Fatalf("report = %+v, want 3 nodes, 3 meshes, 1 material, 0 textures", report)
	}

	// Determinism: second encode must be byte-for-byte identical.
	data2, err := scenemodel.EncodeUSDZ(built, scenemodel.USDZExportOptions{})
	if err != nil {
		t.Fatalf("EncodeUSDZ: %v", err)
	}
	if !bytes.Equal(buf1.Bytes(), data2) {
		t.Fatalf("EncodeUSDZ output is not deterministic")
	}

	_, usda := verifyUSDZZipContract(t, data2)
	for _, want := range []string{"#usda 1.0", `defaultPrim = "Scene"`, `upAxis = "Y"`, `metersPerUnit = 1`, `UsdPreviewSurface`, `subdivisionScheme = "none"`} {
		if !strings.Contains(usda, want) {
			t.Fatalf("root USDA missing %q:\n%s", want, usda)
		}
	}

	// Full round-trip: USDZ -> gltf.LoadUSDZBytes -> scenemodel.Build.
	loaded, err := gltf.LoadUSDZBytes(data2)
	if err != nil {
		t.Fatalf("gltf.LoadUSDZBytes: %v", err)
	}
	byName := make(map[string]int, len(loaded.Nodes))
	for i, n := range loaded.Nodes {
		byName[n.Name] = i
	}
	floorIdx, okF := byName["floor"]
	armIdx, okA := byName["arm"]
	handIdx, okH := byName["hand"]
	if !okF || !okA || !okH {
		t.Fatalf("round-trip nodes = %v, want floor, arm, hand", byName)
	}
	if loaded.Nodes[handIdx].Parent != armIdx {
		t.Fatalf("hand parent = %d, want arm (%d)", loaded.Nodes[handIdx].Parent, armIdx)
	}
	assertExportTransformNear(t, "floor", loaded.Nodes[floorIdx].Transform(), built.Objects["floor"].Local, 1e-5)
	assertExportTransformNear(t, "arm", loaded.Nodes[armIdx].Transform(), built.Objects["arm"].Local, 1e-5)
	assertExportTransformNear(t, "hand", loaded.Nodes[handIdx].Transform(), built.Objects["hand"].Local, 1e-5)

	// Re-build through scenemodel.Build using the exported USDZ decoded via gltf.LoadModelFS.
	reSceneYAML := `version: 2
name: RebuiltUSDZ
layers:
  - name: level
    objects:
      - id: imported
        model: exported.glb
`
	reDoc, err := sceneformat.Parse([]byte(reSceneYAML))
	if err != nil {
		t.Fatalf("Parse reSceneYAML: %v", err)
	}
	usdzFS := fstest.MapFS{"exported.usdz": {Data: data2}}
	usdzModelDoc, err := gltf.LoadModelFS(usdzFS, "exported.usdz")
	if err != nil {
		t.Fatalf("gltf.LoadModelFS(exported.usdz): %v", err)
	}
	reBuilt, err := scenemodel.Build(reDoc, scene3d.NewScene().Root(), usdzModelResolver{doc: usdzModelDoc})
	if err != nil {
		t.Fatalf("scenemodel.Build(exported.usdz): %v", err)
	}
	if len(reBuilt.Drawables) != 3 {
		t.Fatalf("reBuilt drawables = %d, want 3", len(reBuilt.Drawables))
	}
}

type usdzModelResolver struct {
	doc *gltf.Document
}

func (r usdzModelResolver) Model(path string) (*gltf.Document, error) {
	return r.doc, nil
}

func TestExportUSDZPBRMaterialsTexturesPNGAndJPEG(t *testing.T) {
	// Build a scene with rich PBR properties and embedded textures.
	scene := scene3d.NewScene()
	node := scene3d.NewNode("PBRBox 01")
	node.Local = math3d.Transform{
		Pos:   math3d.Vec3{X: 1, Y: 0.5, Z: -2},
		Rot:   math3d.QuatIdentity(),
		Scale: math3d.Vec3One(),
	}
	_ = scene.Root().AddChild(node)

	albedoImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	mrImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	normImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			albedoImg.SetNRGBA(x, y, color.NRGBA{R: 220, G: 80, B: 40, A: 255})
			mrImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 128, B: 200, A: 255}) // G=rough, B=metal
			normImg.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
		}
	}

	mesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		Normals:   []math3d.Vec3{{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 0.25}, {X: 1, Y: 0.25}, {X: 0, Y: 0.75}},
		Indices:   []uint32{0, 1, 2},
	}
	mat := scenemodel.Material{
		Name:                     "MetalPaint",
		BaseColor:                math3d.Vec4{X: 0.9, Y: 0.8, Z: 0.7, W: 1},
		BaseColorTexture:         &scenemodel.Texture{Name: "albedo", Image: albedoImg},
		Metallic:                 0.85,
		Roughness:                0.35,
		MetallicRoughnessTexture: &scenemodel.Texture{Name: "mr", Image: mrImg},
		NormalTexture:            &scenemodel.Texture{Name: "norm", Image: normImg},
		NormalScale:              1.5,
		Emissive:                 math3d.Vec3{X: 0.2, Y: 0.4, Z: 0.6},
		Clearcoat:                0.7,
		ClearcoatRoughness:       0.15,
		IOR:                      1.6,
		DoubleSided:              true,
	}
	built := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   node,
			Object: "PBRBox 01",
			Parts:  []scenemodel.Part{{Mesh: mesh, MeshID: 0, Material: mat, MaterialID: 0}},
		}},
		Meshes:    1,
		Materials: 1,
	}

	// Test PNG mode
	pngUSDZ, err := scenemodel.EncodeUSDZ(built, scenemodel.USDZExportOptions{})
	if err != nil {
		t.Fatalf("EncodeUSDZ (PNG): %v", err)
	}
	zrPNG, _ := verifyUSDZZipContract(t, pngUSDZ)
	if len(zrPNG.File) != 4 { // scene.usda + 3 deduplicated PNG textures
		t.Fatalf("PNG USDZ entry count = %d, want 4", len(zrPNG.File))
	}

	loaded, err := gltf.LoadUSDZBytes(pngUSDZ)
	if err != nil {
		t.Fatalf("LoadUSDZBytes (PNG): %v", err)
	}
	if len(loaded.Materials) != 1 {
		t.Fatalf("loaded materials = %d, want 1", len(loaded.Materials))
	}
	lm := loaded.Materials[0]
	if lm.BaseColorTexture == nil || lm.MetallicRoughnessTexture == nil || lm.NormalTexture == nil {
		t.Fatalf("missing round-trip textures: base=%v mr=%v norm=%v", lm.BaseColorTexture, lm.MetallicRoughnessTexture, lm.NormalTexture)
	}
	if !(math.Abs(float64(lm.MetallicFactor-0.85)) <= 1e-4) || !(math.Abs(float64(lm.RoughnessFactor-0.35)) <= 1e-4) {
		t.Fatalf("metallic/roughness = (%v, %v), want (0.85, 0.35)", lm.MetallicFactor, lm.RoughnessFactor)
	}
	if !(math.Abs(float64(lm.NormalTexture.Scale-1.5)) <= 1e-3) {
		t.Fatalf("normal scale = %v, want 1.5", lm.NormalTexture.Scale)
	}
	if lm.Clearcoat == nil || !(math.Abs(float64(lm.Clearcoat.Factor-0.7)) <= 1e-4) || !(math.Abs(float64(lm.Clearcoat.RoughnessFactor-0.15)) <= 1e-4) {
		t.Fatalf("clearcoat = %+v, want (0.7, 0.15)", lm.Clearcoat)
	}
	ior, err := lm.IOR()
	if err != nil || !(math.Abs(float64(ior-1.6)) <= 1e-4) {
		t.Fatalf("IOR = (%v, %v), want 1.6", ior, err)
	}
	if !lm.DoubleSided {
		t.Fatalf("expected doubleSided = true")
	}

	// Verify UV V-flip round-trips cleanly back to original glTF UVs!
	gotUVs := loaded.Meshes[0].Primitives[0].TexCoords0
	if len(gotUVs) != 3 {
		t.Fatalf("got %d UVs, want 3", len(gotUVs))
	}
	for i, wantUV := range mesh.UVs {
		if !(math.Abs(float64(gotUVs[i].X-wantUV.X)) <= 1e-5) || !(math.Abs(float64(gotUVs[i].Y-wantUV.Y)) <= 1e-5) {
			t.Fatalf("UV[%d] = %v, want %v", i, gotUVs[i], wantUV)
		}
	}

	// Test JPEG mode: opaque color & normal textures are emitted as .jpg
	jpgUSDZ, err := scenemodel.EncodeUSDZ(built, scenemodel.USDZExportOptions{
		TextureFormat: scenemodel.USDZTextureJPEG,
		JPEGQuality:   90,
	})
	if err != nil {
		t.Fatalf("EncodeUSDZ (JPEG): %v", err)
	}
	zrJPG, _ := verifyUSDZZipContract(t, jpgUSDZ)
	hasJPG := false
	for _, f := range zrJPG.File {
		if strings.HasSuffix(f.Name, ".jpg") {
			hasJPG = true
		}
	}
	if !hasJPG {
		t.Fatalf("expected .jpg entry in USDZTextureJPEG export")
	}
	if _, err := gltf.LoadUSDZBytes(jpgUSDZ); err != nil {
		t.Fatalf("LoadUSDZBytes (JPEG): %v", err)
	}
}

func TestExportUSDZTimeSamplesAnimationRoundTrip(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(exportReproSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	armNode := built.Objects["arm"]
	q0 := math3d.QuatIdentity()
	q1 := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/2)

	anim := scenemodel.GLBAnimation{
		Name:  "Swing",
		Times: []float32{0, 0.5, 1.0},
		Channels: []scenemodel.GLBChannel{
			{
				Node: armNode,
				Path: scenemodel.GLBPathTranslation,
				Translations: []math3d.Vec3{
					{X: 0, Y: 0, Z: 0},
					{X: 1, Y: 2, Z: 0},
					{X: 2, Y: 0, Z: 0},
				},
			},
			{
				Node:      armNode,
				Path:      scenemodel.GLBPathRotation,
				Rotations: []math3d.Quat{q0, q0.Slerp(q1, 0.5), q1},
			},
		},
	}

	var report scenemodel.ExportReport
	usdz, err := scenemodel.EncodeUSDZ(built, scenemodel.USDZExportOptions{
		Animations: []scenemodel.GLBAnimation{anim},
		Report:     &report,
	})
	if err != nil {
		t.Fatalf("EncodeUSDZ with animation: %v", err)
	}
	if report.Animations != 1 {
		t.Fatalf("report.Animations = %d, want 1", report.Animations)
	}
	verifyUSDZZipContract(t, usdz)

	loaded, err := gltf.LoadUSDZBytes(usdz)
	if err != nil {
		t.Fatalf("LoadUSDZBytes: %v", err)
	}
	if len(loaded.Animations) != 1 || len(loaded.Animations[0].Channels) != 2 {
		t.Fatalf("loaded animations = %+v, want 1 anim with 2 channels", loaded.Animations)
	}
	samples := loaded.Animations[0].Sample(0.5)
	for _, s := range samples {
		if s.Path == gltf.PathTranslation {
			assertExportVec3Near(t, "anim t=0.5 pos", s.Translation, math3d.Vec3{X: 1, Y: 2, Z: 0}, 1e-4)
		}
		if s.Path == gltf.PathRotation {
			assertExportQuatNear(t, "anim t=0.5 rot", s.Rotation, q0.Slerp(q1, 0.5), 1e-4)
		}
	}
}

func TestExportUSDZErrors(t *testing.T) {
	if err := scenemodel.ExportUSDZ(nil, io.Discard, scenemodel.USDZExportOptions{}); err == nil {
		t.Fatalf("expected error on nil Built")
	}
	if _, err := scenemodel.EncodeUSDZ(nil, scenemodel.USDZExportOptions{}); err == nil {
		t.Fatalf("expected error on nil Built")
	}
	b := &scenemodel.Built{}
	if err := scenemodel.ExportUSDZ(b, nil, scenemodel.USDZExportOptions{}); err == nil {
		t.Fatalf("expected error on nil writer")
	}
	if _, err := scenemodel.EncodeUSDZ(b, scenemodel.USDZExportOptions{
		Flatten:    true,
		Animations: []scenemodel.GLBAnimation{{Name: "A"}},
	}); err == nil {
		t.Fatalf("expected error combining Flatten + Animations")
	}
	if _, err := scenemodel.EncodeUSDZ(b, scenemodel.USDZExportOptions{
		TimeCodesPerSecond: -10,
	}); err == nil {
		t.Fatalf("expected error on negative TimeCodesPerSecond")
	}

	// Non-decomposable sheared world matrix on Flatten must wrap scene3d.ErrNotDecomposable.
	root := scene3d.NewNode("root")
	root.Local.Scale = math3d.Vec3{X: 2, Y: 1, Z: 1}
	child := scene3d.NewNode("child")
	child.Local.Rot = math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/4)
	_ = root.AddChild(child)
	mesh := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	sheared := &scenemodel.Built{
		Drawables: []*scenemodel.Drawable{{
			Node:   child,
			Object: "child",
			Parts:  []scenemodel.Part{{Mesh: mesh, Material: scenemodel.Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 1}}},
		}},
	}
	if _, err := scenemodel.EncodeUSDZ(sheared, scenemodel.USDZExportOptions{Flatten: true}); !errors.Is(err, scene3d.ErrNotDecomposable) {
		t.Fatalf("Flatten sheared err = %v, want scene3d.ErrNotDecomposable", err)
	}
}

func TestExportUSDZReviewRegressions(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetNRGBA(x, y, color.NRGBA{R: 200, G: 180, B: 160, A: 255})
		}
	}
	tex := &scenemodel.Texture{Image: img}
	mesh := render3d.Mesh{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}, {X: 0, Y: 1, Z: 0}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 0, Y: 1}},
		UV2s:      []math3d.Vec2{{X: 0.25, Y: 0.25}, {X: 0.75, Y: 0.25}, {X: 0.25, Y: 0.75}},
		Indices:   []uint32{0, 1, 2},
	}

	// Material A: 90-deg UVRotation + OcclusionStrength=0.5 + NormalScale=0.5 + UVTexCoord=1 + EmissiveTexture with Emissive={0,0,0}
	matA := scenemodel.Material{
		Name:              "MatA",
		BaseColor:         math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		BaseColorTexture:  tex,
		NormalTexture:     tex,
		NormalScale:       0.5,
		OcclusionTexture:  tex,
		OcclusionStrength: 0.5,
		Emissive:          math3d.Vec3{},
		EmissiveTexture:   tex,
		Roughness:         0.5,
		AlphaMode:         render3d.AlphaOpaque,
		UVTransform:       render3d.UVTransform{Scale: [2]float32{2, 3}, Offset: [2]float32{0.1, 0.2}},
		UVRotation:        float32(math.Pi / 2),
		UVTexCoord:        1,
	}
	// Material B: AlphaOpaque untextured with BaseColor.W = 0.4 (must stay opaque!)
	matB := scenemodel.Material{
		Name:      "MatB",
		BaseColor: math3d.Vec4{X: 0.5, Y: 0.5, Z: 0.5, W: 0.4},
		Roughness: 0.8,
		AlphaMode: render3d.AlphaOpaque,
	}

	nodeA := scene3d.NewNode("NodeA")
	nodeB := scene3d.NewNode("NodeB")
	detached := scene3d.NewNode("DetachedAnim")
	built := &scenemodel.Built{
		Objects: map[string]*scene3d.Node{"NodeA": nodeA, "NodeB": nodeB},
		Drawables: []*scenemodel.Drawable{
			{Node: nodeA, Object: "NodeA", Parts: []scenemodel.Part{{Mesh: mesh, MeshID: 1, Material: matA, MaterialID: 1}}},
			{Node: nodeB, Object: "NodeB", Parts: []scenemodel.Part{{Mesh: mesh, MeshID: 1, Material: matB, MaterialID: 2}}},
		},
	}

	var report scenemodel.ExportReport
	usdz, err := scenemodel.EncodeUSDZ(built, scenemodel.USDZExportOptions{
		Generator: "nsgo \"gen\"\n\t\\test\x07",
		Report:    &report,
		Animations: []scenemodel.GLBAnimation{
			{
				Name:  "Clip1",
				Times: []float32{0, 1},
				Channels: []scenemodel.GLBChannel{
					{Node: nodeA, Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{{}, {X: 2}}},
					{Node: detached, Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{{}, {Y: 3}}},
				},
			},
			{
				Name:  "Clip2Conflict",
				Times: []float32{0, 1},
				Channels: []scenemodel.GLBChannel{
					// Conflicts with Clip1 on nodeA translation: must be skipped, not overwrite!
					{Node: nodeA, Path: scenemodel.GLBPathTranslation, Translations: []math3d.Vec3{{}, {X: 99}}},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("EncodeUSDZ: %v", err)
	}
	_, usda := verifyUSDZZipContract(t, usdz)
	if !strings.Contains(usda, "float4 inputs:bias = (0.5, 0, 0, 0)") {
		t.Fatalf("expected occlusion inputs:bias = (0.5, 0, 0, 0) in USDA:\n%s", usda)
	}
	if !strings.Contains(usda, "float4 inputs:scale = (0, 0, 0, 1)") {
		t.Fatalf("expected zero emissive scale (0, 0, 0, 1) in USDA:\n%s", usda)
	}

	// Verify multi-clip conflict was skipped and did NOT increment report.Animations for Clip2.
	if report.Animations != 1 {
		t.Fatalf("report.Animations = %d, want 1 (Clip2Conflict had only conflicting channel)", report.Animations)
	}
	foundConflictSkip := false
	for _, sk := range report.Skipped {
		if sk.Kind == "animation_channel" && sk.Target == "NodeA" {
			foundConflictSkip = true
		}
	}
	if !foundConflictSkip {
		t.Fatalf("expected animation_channel skip for conflicting Clip2, got %+v", report.Skipped)
	}

	// Load back and verify all round-trip properties!
	doc, err := gltf.LoadUSDZBytes(usdz)
	if err != nil {
		t.Fatalf("LoadUSDZBytes: %v", err)
	}
	var gotA, gotB *gltf.Material
	for i := range doc.Materials {
		switch doc.Materials[i].Name {
		case "MatA":
			gotA = &doc.Materials[i]
		case "MatB":
			gotB = &doc.Materials[i]
		}
	}
	if gotA == nil || gotB == nil {
		t.Fatalf("missing materials MatA=%v MatB=%v", gotA, gotB)
	}
	if gotA.NormalTexture == nil || !(math.Abs(float64(gotA.NormalTexture.Scale-0.5)) <= 1e-4) {
		t.Fatalf("MatA NormalTexture = %+v, want Scale=0.5", gotA.NormalTexture)
	}
	if gotA.OcclusionTexture == nil || !(math.Abs(float64(gotA.OcclusionTexture.Strength-0.5)) <= 1e-4) {
		t.Fatalf("MatA OcclusionTexture = %+v, want Strength=0.5", gotA.OcclusionTexture)
	}
	if gotA.EmissiveFactor != (math3d.Vec3{}) {
		t.Fatalf("MatA EmissiveFactor = %v, want {0,0,0}", gotA.EmissiveFactor)
	}
	if gotA.BaseColorTexture == nil || gotA.BaseColorTexture.TexCoord != 1 {
		t.Fatalf("MatA BaseColorTexture = %+v, want TexCoord=1", gotA.BaseColorTexture)
	}
	tr := gotA.BaseColorTexture.Transform
	if tr == nil {
		t.Fatalf("MatA missing KHR_texture_transform")
	}
	if !(math.Abs(float64(tr.Offset[0]-0.1)) <= 1e-4) || !(math.Abs(float64(tr.Offset[1]-0.2)) <= 1e-4) ||
		!(math.Abs(float64(tr.Scale[0]-2)) <= 1e-4) || !(math.Abs(float64(tr.Scale[1]-3)) <= 1e-4) ||
		!(math.Abs(float64(tr.Rotation-float32(math.Pi/2))) <= 1e-4) {
		t.Fatalf("MatA UV transform round-trip = %+v, want offset=[0.1,0.2] scale=[2,3] rot=pi/2", tr)
	}
	if gotB.AlphaMode != gltf.AlphaOpaque {
		t.Fatalf("MatB AlphaMode = %q, want OPAQUE", gotB.AlphaMode)
	}

	// Verify Clip1 won on NodeA (t=1 -> X=2, NOT 99) AND DetachedAnim node was exported!
	foundDetached := false
	for _, n := range doc.Nodes {
		if n.Name == "DetachedAnim" {
			foundDetached = true
		}
	}
	if !foundDetached {
		t.Fatalf("DetachedAnim node was not exported as root")
	}
	if len(doc.Animations) != 1 {
		t.Fatalf("loaded animations = %d, want 1", len(doc.Animations))
	}
	for _, s := range doc.Animations[0].Sample(1.0) {
		nodeName := doc.Nodes[s.Node].Name
		if nodeName == "NodeA" && !(math.Abs(float64(s.Translation.X-2)) <= 1e-4) {
			t.Fatalf("NodeA anim t=1 X = %v, want 2 (Clip1 must not be overwritten)", s.Translation.X)
		}
		if nodeName == "DetachedAnim" && !(math.Abs(float64(s.Translation.Y-3)) <= 1e-4) {
			t.Fatalf("DetachedAnim anim t=1 Y = %v, want 3", s.Translation.Y)
		}
	}
}
