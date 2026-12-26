package scenemodel

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"reflect"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

type staticModelResolver map[string]*gltf.Document

func (r staticModelResolver) Model(path string) (*gltf.Document, error) {
	doc, ok := r[path]
	if !ok {
		return nil, fmt.Errorf("missing model %q", path)
	}
	return doc, nil
}

// makeNormalMappedSkinnedDoc constructs a realistic in-memory glTF document with a skinned,
// normal-mapped sphere mesh (no authored TANGENT so MikkTSpace runs), COLOR_0 vertex colors,
// and two skinning influence sets (JOINTS_0/WEIGHTS_0 + JOINTS_1/WEIGHTS_1) so skinLoss is non-zero.
func makeNormalMappedSkinnedDoc(tb testing.TB, segU, segV int) *gltf.Document {
	tb.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.Set(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		tb.Fatal(err)
	}

	cols := segU + 1
	rows := segV + 1
	nVerts := cols * rows
	pos := make([]math3d.Vec3, nVerts)
	nrm := make([]math3d.Vec3, nVerts)
	uv := make([]math3d.Vec2, nVerts)
	col := make([]math3d.Vec4, nVerts)
	j0 := make([][4]uint16, nVerts)
	w0 := make([]math3d.Vec4, nVerts)
	j1 := make([][4]uint16, nVerts)
	w1 := make([]math3d.Vec4, nVerts)

	for iv := range rows {
		v := float64(iv) / float64(segV)
		theta := v * math.Pi
		sinT, cosT := math.Sin(theta), math.Cos(theta)
		for iu := range cols {
			u := float64(iu) / float64(segU)
			phi := u * 2 * math.Pi
			idx := iv*cols + iu
			p := math3d.Vec3{
				X: float32(sinT * math.Cos(phi)),
				Y: float32(cosT),
				Z: float32(sinT * math.Sin(phi)),
			}
			pos[idx] = p
			nrm[idx] = p.Norm()
			uv[idx] = math3d.Vec2{X: float32(u), Y: float32(v)}
			col[idx] = math3d.Vec4{X: float32(u), Y: float32(v), Z: 0.75, W: 1}
			j0[idx] = [4]uint16{0, 1, 2, 3}
			w0[idx] = math3d.Vec4{X: 0.4, Y: 0.25, Z: 0.15, W: 0.1}
			j1[idx] = [4]uint16{4, 5, 0, 0}
			w1[idx] = math3d.Vec4{X: 0.06, Y: 0.04, Z: 0, W: 0}
		}
	}
	indices := make([]uint32, 0, segU*segV*6)
	for iv := range segV {
		for iu := range segU {
			a := uint32(iv*cols + iu)
			b := a + 1
			c := a + uint32(cols)
			d := c + 1
			indices = append(indices, a, c, b, b, c, d)
		}
	}

	const nJoints = 6
	nodes := make([]gltf.Node, 0, nJoints+1)
	jointIndices := make([]int, nJoints)
	invBind := make([]math3d.Mat4, nJoints)
	for i := range nJoints {
		jointIndices[i] = i
		invBind[i] = math3d.Mat4Identity()
		nodes = append(nodes, gltf.Node{
			Name:        fmt.Sprintf("Joint_%d", i),
			Parent:      -1,
			Mesh:        -1,
			Skin:        -1,
			Camera:      -1,
			Light:       -1,
			Rotation:    math3d.QuatIdentity(),
			Scale:       math3d.Vec3One(),
			Translation: math3d.Vec3{Y: float32(i) * 0.2},
		})
	}
	meshNodeIdx := len(nodes)
	nodes = append(nodes, gltf.Node{
		Name:     "CharacterMesh",
		Parent:   -1,
		Mesh:     0,
		Skin:     0,
		Camera:   -1,
		Light:    -1,
		Rotation: math3d.QuatIdentity(),
		Scale:    math3d.Vec3One(),
	})

	pngBytes := pngBuf.Bytes()
	return &gltf.Document{
		Scene:       0,
		Scenes:      []gltf.Scene{{Name: "Scene", Roots: append(append([]int(nil), jointIndices...), meshNodeIdx)}},
		Nodes:       nodes,
		Buffers:     []gltf.Buffer{{Data: pngBytes, ByteLength: len(pngBytes)}},
		BufferViews: []gltf.BufferView{{Buffer: 0, ByteOffset: 0, ByteLength: len(pngBytes)}},
		Images:      []gltf.Image{{Name: "normal", MimeType: "image/png", BufferView: 0}},
		Textures:    []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1}},
		Materials: []gltf.Material{{
			Name:            "CharacterMat",
			BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			MetallicFactor:  0,
			RoughnessFactor: 0.7,
			AlphaMode:       gltf.AlphaOpaque,
			AlphaCutoff:     0.5,
			NormalTexture:   &gltf.TextureRef{TextureIndex: 0, Scale: 1},
		}},
		Skins: []gltf.Skin{{
			Name:                "Rig",
			Joints:              jointIndices,
			Skeleton:            -1,
			InverseBindMatrices: invBind,
		}},
		Meshes: []gltf.Mesh{{
			Name: "Body",
			Primitives: []gltf.Primitive{{
				Mode:       gltf.ModeTriangles,
				Material:   0,
				Positions:  pos,
				Normals:    nrm,
				TexCoords0: uv,
				Colors0:    col,
				Indices:    indices,
				Joints0:    j0,
				Weights0:   w0,
				Joints:     [][][4]uint16{j0, j1},
				Weights:    [][]math3d.Vec4{w0, w1},
			}},
		}},
	}
}

func makeRepeatedInstancesScene(modelPath string, instances int) *sceneformat.SceneDoc {
	objs := make([]sceneformat.ObjectDoc, instances)
	for i := range instances {
		objs[i] = sceneformat.ObjectDoc{
			ID:    fmt.Sprintf("char_%d", i),
			Model: modelPath,
			X:     float32(i) * 2.5,
		}
	}
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: objs}},
	}
}

func BenchmarkBuildRepeatedNormalMappedSkinnedGLTF(b *testing.B) {
	doc := makeNormalMappedSkinnedDoc(b, 32, 20)
	resolver := staticModelResolver{"models/hero.glb": doc}
	scene := makeRepeatedInstancesScene("models/hero.glb", 12)
	b.ReportAllocs()
	for b.Loop() {
		built, err := Build(scene, scene3d.NewScene().Root(), resolver)
		if err != nil {
			b.Fatal(err)
		}
		if len(built.Drawables) != 12 {
			b.Fatalf("drawables = %d, want 12", len(built.Drawables))
		}
	}
}

type modelAndMaterialResolver struct {
	models map[string]*gltf.Document
	mats   *resource.Library
}

func (r modelAndMaterialResolver) Model(path string) (*gltf.Document, error) {
	doc, ok := r.models[path]
	if !ok {
		return nil, fmt.Errorf("missing model %q", path)
	}
	return doc, nil
}

func (r modelAndMaterialResolver) Material(path string) (*resource.Material, error) {
	return r.mats.Material(path)
}

func assertPartsBitIdentical(t *testing.T, label string, got, want Part) {
	t.Helper()
	if got.MeshID != want.MeshID {
		t.Fatalf("%s: MeshID = %d, want %d", label, got.MeshID, want.MeshID)
	}
	if !slices.Equal(got.Mesh.Positions, want.Mesh.Positions) {
		t.Fatalf("%s: Positions mismatch", label)
	}
	if !slices.Equal(got.Mesh.Normals, want.Mesh.Normals) {
		t.Fatalf("%s: Normals mismatch", label)
	}
	if !slices.Equal(got.Mesh.UVs, want.Mesh.UVs) {
		t.Fatalf("%s: UVs mismatch", label)
	}
	if !slices.Equal(got.Mesh.UV2s, want.Mesh.UV2s) {
		t.Fatalf("%s: UV2s mismatch", label)
	}
	if !slices.Equal(got.Mesh.Tangents, want.Mesh.Tangents) {
		t.Fatalf("%s: Tangents mismatch (got %d, want %d)", label, len(got.Mesh.Tangents), len(want.Mesh.Tangents))
	}
	if !slices.Equal(got.Mesh.Indices, want.Mesh.Indices) {
		t.Fatalf("%s: Indices mismatch", label)
	}
	if !slices.Equal(got.Mesh.LinearColors, want.Mesh.LinearColors) {
		t.Fatalf("%s: Mesh.LinearColors mismatch", label)
	}
	if !slices.Equal(got.VertexColors, want.VertexColors) {
		t.Fatalf("%s: VertexColors mismatch", label)
	}
	if (got.Skin == nil) != (want.Skin == nil) {
		t.Fatalf("%s: Skin nil mismatch: got %v, want %v", label, got.Skin == nil, want.Skin == nil)
	}
	if got.Skin != nil {
		if !slices.Equal(got.Skin.Joints, want.Skin.Joints) {
			t.Fatalf("%s: Skin.Joints mismatch", label)
		}
		if !slices.Equal(got.Skin.Weights, want.Skin.Weights) {
			t.Fatalf("%s: Skin.Weights mismatch", label)
		}
	}
}

func TestGLTFPrimitiveCacheParityAndSingleBuild(t *testing.T) {
	doc := makeNormalMappedSkinnedDoc(t, 12, 8)
	resolver := staticModelResolver{"models/hero.glb": doc}

	// Single-instance baseline.
	refBuilt, err := Build(makeRepeatedInstancesScene("models/hero.glb", 1), scene3d.NewScene().Root(), resolver)
	if err != nil {
		t.Fatalf("reference Build: %v", err)
	}
	refPart := refBuilt.Drawables[0].Parts[0]
	refLoss := refBuilt.Models["char_0"].SkinInfluenceLoss
	if len(refPart.Mesh.Tangents) != len(refPart.Mesh.Positions) {
		t.Fatalf("expected generated MikkTSpace tangents, got %d for %d positions", len(refPart.Mesh.Tangents), len(refPart.Mesh.Positions))
	}
	if refLoss.Vertices == 0 {
		t.Fatalf("expected non-zero SkinInfluenceLoss from JOINTS_1/WEIGHTS_1, got %+v", refLoss)
	}

	// Multi-instance build through builder directly so we can inspect cache build counts.
	const instances = 6
	multiScene := makeRepeatedInstancesScene("models/hero.glb", instances)
	root := scene3d.NewScene().Root()
	nodes, err := sceneformat.BuildNodes3D(multiScene, root)
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	b := newBuilder(&Built{Nodes3D: *nodes, Models: make(map[string]*Model), models: resolver}, resolver)
	for i := range multiScene.Layers[0].Objects {
		obj := &multiScene.Layers[0].Objects[i]
		if err := b.object(obj, nil, nodes.Objects[obj.ID], "world", nil); err != nil {
			t.Fatalf("object %s: %v", obj.ID, err)
		}
	}
	if b.primMeshBuilds != 1 {
		t.Fatalf("primMeshBuilds = %d, want 1 across %d instances", b.primMeshBuilds, instances)
	}
	if b.primSkinBuilds != 1 {
		t.Fatalf("primSkinBuilds = %d, want 1 across %d instances", b.primSkinBuilds, instances)
	}
	if len(b.built.Drawables) != instances {
		t.Fatalf("drawables = %d, want %d", len(b.built.Drawables), instances)
	}
	for i, d := range b.built.Drawables {
		assertPartsBitIdentical(t, fmt.Sprintf("instance_%d", i), d.Parts[0], refPart)
		id := fmt.Sprintf("char_%d", i)
		if gotLoss := b.built.Models[id].SkinInfluenceLoss; gotLoss != refLoss {
			t.Fatalf("%s SkinInfluenceLoss = %+v, want %+v", id, gotLoss, refLoss)
		}
	}
}

func TestGLTFPrimitiveCacheTangentAndNonTangentVariants(t *testing.T) {
	doc := makeNormalMappedSkinnedDoc(t, 10, 6)
	matFS := fstest.MapFS{
		"materials/plain.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Plain\nbaseColor: '#cccccc'\n")},
	}
	resolver := modelAndMaterialResolver{
		models: map[string]*gltf.Document{"models/hero.glb": doc},
		mats:   resource.NewLibrary(matFS),
	}

	scene := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "norm_0", Model: "models/hero.glb", X: 0},
				{ID: "plain_0", Model: "models/hero.glb", Material: "materials/plain.material.yaml", X: 3},
				{ID: "norm_1", Model: "models/hero.glb", X: 6},
				{ID: "plain_1", Model: "models/hero.glb", Material: "materials/plain.material.yaml", X: 9},
			},
		}},
	}
	root := scene3d.NewScene().Root()
	nodes, err := sceneformat.BuildNodes3D(scene, root)
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	b := newBuilder(&Built{Nodes3D: *nodes, Models: make(map[string]*Model), models: resolver}, resolver)
	for i := range scene.Layers[0].Objects {
		obj := &scene.Layers[0].Objects[i]
		if err := b.object(obj, nil, nodes.Objects[obj.ID], "world", nil); err != nil {
			t.Fatalf("object %s: %v", obj.ID, err)
		}
	}

	// Base primitiveMesh runs only once even though both tangent and non-tangent variants are built.
	if b.primMeshBuilds != 1 {
		t.Fatalf("primMeshBuilds = %d, want 1", b.primMeshBuilds)
	}
	if b.primSkinBuilds != 1 {
		t.Fatalf("primSkinBuilds = %d, want 1", b.primSkinBuilds)
	}
	pNorm0 := b.built.Drawables[0].Parts[0]
	pPlain0 := b.built.Drawables[1].Parts[0]
	pNorm1 := b.built.Drawables[2].Parts[0]
	pPlain1 := b.built.Drawables[3].Parts[0]

	if len(pNorm0.Mesh.Tangents) != len(pNorm0.Mesh.Positions) {
		t.Fatalf("norm_0 tangents = %d, want %d", len(pNorm0.Mesh.Tangents), len(pNorm0.Mesh.Positions))
	}
	if len(pPlain0.Mesh.Tangents) != 0 {
		t.Fatalf("plain_0 tangents = %d, want 0", len(pPlain0.Mesh.Tangents))
	}
	if pNorm0.MeshID == pPlain0.MeshID {
		t.Fatalf("norm_0 and plain_0 unexpectedly share MeshID %d", pNorm0.MeshID)
	}
	assertPartsBitIdentical(t, "norm_1", pNorm1, pNorm0)
	assertPartsBitIdentical(t, "plain_1", pPlain1, pPlain0)
}

// TestGLTFPrimitiveCacheKeepsTangentsPerUVSet reads one primitive through materials whose normal maps read different UV sets, which must not share tangents.
func TestGLTFPrimitiveCacheKeepsTangentsPerUVSet(t *testing.T) {
	n := math3d.Vec3{Z: 1}
	prim := &gltf.Primitive{
		Mode:       gltf.ModeTriangles,
		Positions:  []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}},
		Normals:    []math3d.Vec3{n, n, n},
		TexCoords0: []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}},
		TexCoords1: []math3d.Vec2{{X: 0, Y: 0}, {X: 0, Y: 1}, {X: 1, Y: 1}},
		Indices:    []uint32{0, 1, 2},
	}
	g := &gltfObject{builder: newBuilder(&Built{}, nil), doc: &gltf.Document{}}
	first, second := Material{NormalTexture: &Texture{}}, Material{NormalTexture: &Texture{}}
	second.SlotUVs.Normal.UVSet = 1
	for i, mat := range []*Material{&first, &second, {}, &second, &first} {
		mesh, _, ok, err := g.cachedPrimitiveMesh(0, 0, "tri", prim, nil, nil, -1, mat)
		if err != nil {
			t.Fatal(err)
		}
		want := mesh
		want.Tangents = nil
		if needsTangents(mat) {
			if err := generateTangents(&want, tangentUVSet(mat)); err != nil {
				t.Fatal(err)
			}
		}
		if ok != needsTangents(mat) || !slices.Equal(mesh.Tangents, want.Tangents) {
			t.Errorf("read %d: tangents %v, want %v", i, mesh.Tangents, want.Tangents)
		}
	}
}

func TestGLTFPrimitiveCacheFlatShadedAndMorphSkin(t *testing.T) {
	// Flat-shaded (no authored normals) skinned primitive repeated 4 times.
	flatDoc := makeNormalMappedSkinnedDoc(t, 8, 6)
	flatDoc.Meshes[0].Primitives[0].Normals = nil
	flatResolver := staticModelResolver{"models/flat.glb": flatDoc}
	flatScene := makeRepeatedInstancesScene("models/flat.glb", 4)
	flatBuilt, err := Build(flatScene, scene3d.NewScene().Root(), flatResolver)
	if err != nil {
		t.Fatalf("flat Build: %v", err)
	}
	for i := 1; i < len(flatBuilt.Drawables); i++ {
		assertPartsBitIdentical(t, fmt.Sprintf("flat_%d", i), flatBuilt.Drawables[i].Parts[0], flatBuilt.Drawables[0].Parts[0])
	}

	// Morph + skinned primitive: the skin influences are computed once and each instance gets its own copy and morph mesh.
	morphDoc := makeNormalMappedSkinnedDoc(t, 8, 6)
	nVerts := len(morphDoc.Meshes[0].Primitives[0].Positions)
	deltas := make([]math3d.Vec3, nVerts)
	for i := range deltas {
		deltas[i] = math3d.Vec3{Y: 0.1}
	}
	morphDoc.Meshes[0].Primitives[0].Targets = []gltf.MorphTarget{{Positions: deltas}}
	morphDoc.Meshes[0].Weights = []float32{0.5}
	morphResolver := staticModelResolver{"models/morph.glb": morphDoc}
	morphScene := makeRepeatedInstancesScene("models/morph.glb", 4)
	root := scene3d.NewScene().Root()
	nodes, err := sceneformat.BuildNodes3D(morphScene, root)
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	b := newBuilder(&Built{Nodes3D: *nodes, Models: make(map[string]*Model), models: morphResolver}, morphResolver)
	for i := range morphScene.Layers[0].Objects {
		obj := &morphScene.Layers[0].Objects[i]
		if err := b.object(obj, nil, nodes.Objects[obj.ID], "world", nil); err != nil {
			t.Fatalf("object %s: %v", obj.ID, err)
		}
	}
	if b.primSkinBuilds != 1 {
		t.Fatalf("morph primSkinBuilds = %d, want 1", b.primSkinBuilds)
	}
	for i := 1; i < len(b.built.Drawables); i++ {
		if b.built.Drawables[i].Parts[0].MeshID == b.built.Drawables[0].Parts[0].MeshID {
			t.Fatalf("morph instance %d shares MeshID with instance 0", i)
		}
		got, first := b.built.Drawables[i].Parts[0].Skin, b.built.Drawables[0].Parts[0].Skin
		if !slices.Equal(got.Joints, first.Joints) || !slices.Equal(got.Weights, first.Weights) {
			t.Fatalf("morph instance %d has other skin influences than instance 0", i)
		}
	}
}

// overwritePart sets every element of the slices p owns: all of them when flat, and for a part with authored normals those that do not alias the glTF document, which its UVs do unless bakedUVs.
func overwritePart(p *Part, flat, bakedUVs bool) {
	fill := func(vs []math3d.Vec4) {
		for i := range vs {
			vs[i] = math3d.Vec4{X: 9, Y: 9, Z: 9, W: 9}
		}
	}
	fill(p.VertexColors)
	fill(p.Mesh.Tangents)
	if p.Skin != nil {
		fill(p.Skin.Weights)
		for i := range p.Skin.Joints {
			p.Skin.Joints[i] = [4]uint16{7, 7, 7, 7}
		}
	}
	if flat || bakedUVs {
		for i := range p.Mesh.UVs {
			p.Mesh.UVs[i] = math3d.Vec2{X: 9, Y: 9}
		}
	}
	p.Mesh.Custom["_EXTRA"] = render3d.VertexAttribute{Components: 1, Data: make([]float32, len(p.Mesh.Positions))}
	if !flat {
		return
	}
	for i := range p.Mesh.Positions {
		p.Mesh.Positions[i] = math3d.Vec3{X: 9, Y: 9, Z: 9}
		p.Mesh.Normals[i] = math3d.Vec3{X: 1}
		p.Mesh.UV2s[i] = math3d.Vec2{X: 9, Y: 9}
		p.Mesh.ExtraUVs[0][i] = math3d.Vec2{X: 9, Y: 9}
		p.Mesh.ExtraColors[0][i] = math3d.Vec4{X: 9, Y: 9, Z: 9, W: 9}
		p.Mesh.Custom["_MASK"].Data[i] = 9
	}
}

// TestGLTFPrimitiveCacheInstancesOwnTheirData checks that editing one instance's part in place, as Built.GeometryChanged allows, leaves every other instance of the model as a build of its own gives it, whichever instance the cached mesh was built for and whether or not its material has tangents.
func TestGLTFPrimitiveCacheInstancesOwnTheirData(t *testing.T) {
	for variant := range 16 {
		flat, bakedUVs, edited := variant&1 != 0, variant&2 != 0, variant>>2
		t.Run(fmt.Sprintf("flat=%v/bakedUVs=%v/edited=%d", flat, bakedUVs, edited), func(t *testing.T) {
			doc := makeNormalMappedSkinnedDoc(t, 8, 6)
			prim := &doc.Meshes[0].Primitives[0]
			n := len(prim.Positions)
			prim.TexCoords1 = slices.Clone(prim.TexCoords0)
			prim.TexCoords = [][]math3d.Vec2{prim.TexCoords0, prim.TexCoords1, slices.Clone(prim.TexCoords0)}
			prim.Colors = [][]math3d.Vec4{prim.Colors0, slices.Clone(prim.Colors0)}
			mask := make([]float32, n)
			for i := range mask {
				mask[i] = float32(i) / float32(n)
			}
			prim.Custom = map[string]gltf.CustomAttribute{"_MASK": {Components: 1, ComponentType: gltf.ComponentFloat, Data: mask}}
			if flat {
				prim.Normals = nil
			}
			if bakedUVs {
				// A skinned part bakes the transformed UVs its maps share into its mesh, and one with a material file of its own does not.
				gm := &doc.Materials[0]
				transform := &gltf.TextureTransform{Offset: [2]float32{0.25, 0}, Scale: [2]float32{2, 2}}
				gm.BaseColorTexture = &gltf.TextureRef{TextureIndex: 0, Transform: transform}
				normal := *gm.NormalTexture
				normal.Transform = transform
				gm.NormalTexture = &normal
			}
			resolver := modelAndMaterialResolver{
				models: map[string]*gltf.Document{"models/hero.glb": doc},
				mats:   resource.NewLibrary(fstest.MapFS{"materials/plain.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Plain\nbaseColor: '#cccccc'\n")}}),
			}
			scene := makeRepeatedInstancesScene("models/hero.glb", 4)
			for i := 1; i < 4; i += 2 {
				scene.Layers[0].Objects[i].Material = "materials/plain.material.yaml"
			}
			build := func(s *sceneformat.SceneDoc) *Built {
				t.Helper()
				built, err := Build(s, scene3d.NewScene().Root(), resolver)
				if err != nil {
					t.Fatal(err)
				}
				return built
			}
			built := build(scene)
			if got := len(built.Drawables[0].Parts[0].Mesh.Tangents); got == 0 {
				t.Fatal("instance 0 has no tangents")
			}
			overwritePart(&built.Drawables[edited].Parts[0], flat, bakedUVs && edited%2 == 0)
			for i, d := range built.Drawables {
				if i == edited {
					continue
				}
				alone := *scene
				alone.Layers = []sceneformat.LayerDoc{{Name: "world", Objects: scene.Layers[0].Objects[i : i+1]}}
				want := build(&alone).Drawables[0].Parts[0]
				got := d.Parts[0]
				want.MeshID = got.MeshID
				assertPartsBitIdentical(t, fmt.Sprintf("instance %d", i), got, want)
				if !reflect.DeepEqual(got.Mesh, want.Mesh) {
					t.Fatalf("instance %d: mesh changed with instance %d", i, edited)
				}
			}
		})
	}
}
