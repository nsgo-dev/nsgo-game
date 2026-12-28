package scenemodel

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// authoredTangents are unit tangents in the plane of tangentTriangleGLTF's +Y normals, with both handednesses, which ExportGLB writes back bit for bit.
var authoredTangents = []math3d.Vec4{{X: 1, W: 1}, {Z: 1, W: -1}, {X: -1, W: 1}}

// tangentTriangleGLTF is issue #4101's repro: a glTF triangle with POSITION, NORMAL and TEXCOORD_0, TANGENT when tangents is not nil, and a material with only a baseColorFactor. With morph set its mesh also has one POSITION morph target at weight 0.
func tangentTriangleGLTF(tangents []math3d.Vec4, morph bool) string {
	var (
		bin       bytes.Buffer
		views     []string
		accessors []string
	)
	add := func(typ string, count int, vals []float32, extra string) int {
		off := bin.Len()
		for _, v := range vals {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
		views = append(views, fmt.Sprintf(`{"buffer":0,"byteOffset":%d,"byteLength":%d}`, off, bin.Len()-off))
		accessors = append(accessors, fmt.Sprintf(`{"bufferView":%d,"componentType":5126,"count":%d,"type":%q%s}`, len(views)-1, count, typ, extra))
		return len(accessors) - 1
	}
	attrs := []string{
		fmt.Sprintf(`"POSITION":%d`, add("VEC3", 3, []float32{-1, 0, -1, 0, 0, 1, 1, 0, -1}, `,"min":[-1,0,-1],"max":[1,0,1]`)),
		fmt.Sprintf(`"NORMAL":%d`, add("VEC3", 3, []float32{0, 1, 0, 0, 1, 0, 0, 1, 0}, "")),
		fmt.Sprintf(`"TEXCOORD_0":%d`, add("VEC2", 3, []float32{0, 1, 0.5, 0, 1, 1}, "")),
	}
	if tangents != nil {
		var vals []float32
		for _, t := range tangents {
			vals = append(vals, t.X, t.Y, t.Z, t.W)
		}
		attrs = append(attrs, fmt.Sprintf(`"TANGENT":%d`, add("VEC4", len(tangents), vals, "")))
	}
	targets := ""
	if morph {
		targets = fmt.Sprintf(`,"targets":[{"POSITION":%d}]`, add("VEC3", 3, []float32{0, 1, 0, 0, 1, 0, 0, 1, 0}, `,"min":[0,1,0],"max":[0,1,0]`))
	}
	weights := ""
	if morph {
		weights = `,"weights":[0]`
	}
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	return fmt.Sprintf(`{"asset":{"version":"2.0"},"scene":0,"scenes":[{"nodes":[0]}],"nodes":[{"name":"Tri","mesh":0}],
"materials":[{"name":"Paint","pbrMetallicRoughness":{"baseColorFactor":[0.8,0.2,0.2,1]}}],
"meshes":[{"name":"Tri","primitives":[{"attributes":{%s},"material":0%s}]%s}],
"accessors":[%s],"bufferViews":[%s],"buffers":[{"byteLength":%d,"uri":%q}]}`,
		strings.Join(attrs, ","), targets, weights, strings.Join(accessors, ","), strings.Join(views, ","), bin.Len(), uri)
}

// tangentTriangleFS holds tangentTriangleGLTF with and without TANGENT, each also with a morph target, and a material with a normal map.
func tangentTriangleFS(t *testing.T) fstest.MapFS {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := range 4 {
		img.Set(i%2, i/2, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
	}
	var normal bytes.Buffer
	if err := png.Encode(&normal, img); err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{
		"models/tri.gltf":                {Data: []byte(tangentTriangleGLTF(authoredTangents, false))},
		"models/tri-morph.gltf":          {Data: []byte(tangentTriangleGLTF(authoredTangents, true))},
		"models/bare.gltf":               {Data: []byte(tangentTriangleGLTF(nil, false))},
		"models/bare-morph.gltf":         {Data: []byte(tangentTriangleGLTF(nil, true))},
		"textures/normal.png":            {Data: normal.Bytes()},
		"materials/bricks.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Bricks\nbaseColor: '#b0b0b0'\nnormalMap:\n  texture: textures/normal.png\n")},
	}
}

func buildTangentObjects(t *testing.T, fsys fstest.MapFS, objects ...sceneformat.ObjectDoc) *Built {
	t.Helper()
	built, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: objects}},
	}, scene3d.NewScene().Root(), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

// TestGLTFTangentsWithoutNormalMapSurviveExport loads issue #4101's triangle, whose material has no normal map, builds it and exports it: the part keeps the primitive's TANGENT as written, for a plain and a morph-target primitive, and the exported GLB carries the same values, while the triangle without TANGENT still exports none.
func TestGLTFTangentsWithoutNormalMapSurviveExport(t *testing.T) {
	fsys := tangentTriangleFS(t)
	for _, tc := range []struct {
		model string
		want  []math3d.Vec4
		morph bool
	}{
		{"models/tri.gltf", authoredTangents, false},
		{"models/tri-morph.gltf", authoredTangents, true},
		{"models/bare.gltf", nil, false},
		{"models/bare-morph.gltf", nil, true},
	} {
		t.Run(tc.model, func(t *testing.T) {
			built := buildTangentObjects(t, fsys, sceneformat.ObjectDoc{ID: "tri", Model: tc.model})
			if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
				t.Fatalf("built %d drawables, want one with one part", len(built.Drawables))
			}
			p := &built.Drawables[0].Parts[0]
			if (p.morph != nil) != tc.morph {
				t.Fatalf("part has morph targets = %v, want %v", p.morph != nil, tc.morph)
			}
			if !slices.Equal(p.Mesh.Tangents, tc.want) {
				t.Fatalf("built tangents = %v, want %v", p.Mesh.Tangents, tc.want)
			}
			if drawsNormalMap(p) || partPipeline(p)&normalMapPipelineBit != 0 {
				t.Fatal("a part without a normal map draws with the normal-mapped pipeline")
			}

			var buf bytes.Buffer
			var report ExportReport
			if err := ExportGLB(built, &buf, ExportOptions{Report: &report}); err != nil {
				t.Fatalf("ExportGLB: %v", err)
			}
			if len(report.Skipped) != 0 {
				t.Fatalf("skipped %+v, want nothing", report.Skipped)
			}
			loaded, err := gltf.Load(buf.Bytes(), nil)
			if err != nil {
				t.Fatalf("load exported GLB: %v", err)
			}
			prim := loaded.Meshes[0].Primitives[0]
			if !slices.Equal(prim.Tangents, tc.want) {
				t.Errorf("exported TANGENT = %v, want %v", prim.Tangents, tc.want)
			}
			if got := len(prim.Targets); got != map[bool]int{false: 0, true: 1}[tc.morph] {
				t.Errorf("exported %d morph targets, want morph = %v", got, tc.morph)
			}
		})
	}
}

// TestRendererUploadsKeptTangentsOnlyForNormalMaps checks that tangents a glTF primitive keeps without a normal map (#4101) cost the Renderer nothing: plain and morph-target parts upload no tangent buffer and take the same GPU memory as the triangle without TANGENT, while a normal-mapped part sharing the plain part's mesh slot uploads them when it is added.
func TestRendererUploadsKeptTangentsOnlyForNormalMaps(t *testing.T) {
	fsys := tangentTriangleFS(t)
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	residentBytes := func(r *Renderer) uint64 {
		t.Helper()
		for _, sm := range r.meshes {
			if sm != nil && sm.tangents != nil {
				t.Fatalf("mesh slot %d has a tangent buffer, but no part draws a normal map", sm.slot)
			}
		}
		return r.residentBufferBytes
	}

	withTangents := buildTangentObjects(t, fsys,
		sceneformat.ObjectDoc{ID: "plain", Model: "models/tri.gltf"},
		sceneformat.ObjectDoc{ID: "morph", Model: "models/tri-morph.gltf", X: 3},
	)
	r, err := NewRenderer(nil, sr.Device(), withTangents, RendererOptions{Label: "kept-tangents"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	got := residentBytes(r)

	bare := buildTangentObjects(t, fsys,
		sceneformat.ObjectDoc{ID: "plain", Model: "models/bare.gltf"},
		sceneformat.ObjectDoc{ID: "morph", Model: "models/bare-morph.gltf", X: 3},
	)
	rb, err := NewRenderer(nil, sr.Device(), bare, RendererOptions{Label: "no-tangents"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = rb.Close() })
	if want := residentBytes(rb); got != want {
		t.Fatalf("resident buffer bytes with kept tangents = %d, want %d as without TANGENT", got, want)
	}

	plainSlot := func() uint32 {
		for _, hSlot := range r.activeHandles {
			for pi := range r.handles[hSlot].parts {
				if pr := &r.handles[hSlot].parts[pi]; pr.drawable.Object == "plain" {
					return pr.meshSlot
				}
			}
		}
		t.Fatal("no part record for the plain triangle")
		return 0
	}()
	node := scene3d.NewNode("bumpy")
	bumpy, err := BuildObject(&sceneformat.ObjectDoc{ID: "bumpy", Model: "models/tri.gltf", Material: "materials/bricks.material.yaml"}, node, NewAssets(fsys))
	if err != nil {
		t.Fatalf("BuildObject: %v", err)
	}
	bp := &bumpy.Drawables[0].Parts[0]
	if !slices.Equal(bp.Mesh.Tangents, authoredTangents) || !drawsNormalMap(bp) {
		t.Fatalf("normal-mapped part: tangents %v, draws its normal map %v; want the written TANGENT and true", bp.Mesh.Tangents, drawsNormalMap(bp))
	}
	h, err := r.Add(bumpy)
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	pr := &r.handles[h.slot].parts[0]
	if pr.meshSlot != plainSlot {
		t.Fatalf("normal-mapped part has mesh slot %d, want the plain part's %d for the same geometry", pr.meshSlot, plainSlot)
	}
	if r.meshes[pr.meshSlot].tangents == nil {
		t.Fatal("the shared mesh slot has no tangent buffer after a normal-mapped part was added")
	}
}

// TestSkinnedPartPosesKeptTangentsOnlyForNormalMaps checks that a skinned part whose mesh has tangents but whose material has no normal or height map neither uploads a tangent buffer nor skins its tangents each pose (#4101).
func TestSkinnedPartPosesKeptTangentsOnlyForNormalMaps(t *testing.T) {
	built, err := Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "cam", PosZ: 5, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, Current: true}},
			{ID: "man", Model: "RiggedSimple.gltf"},
		}}},
	}, scene3d.NewScene().Root(), NewAssets(os.DirFS("../gltf/testdata/khronos/RiggedSimple/glTF")))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	for _, d := range built.Drawables {
		for pi := range d.Parts {
			p := &d.Parts[pi]
			if p.Skin == nil {
				continue
			}
			if needsTangents(&p.Material) {
				t.Fatal("RiggedSimple's material has a normal or height map")
			}
			p.Mesh.Tangents = make([]math3d.Vec4, len(p.Mesh.Positions))
			for i := range p.Mesh.Tangents {
				p.Mesh.Tangents[i] = math3d.Vec4{X: 1, W: 1}
			}
		}
	}
	cam, _ := built.ActiveCamera(1)
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	bone := built.Objects["man"].FindByName("Bone.001")
	loc := bone.Local
	loc.Rot = loc.Rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.7))
	bone.SetLocal(loc)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	checked := 0
	for _, hSlot := range r.activeHandles {
		for pi := range r.handles[hSlot].parts {
			pr := &r.handles[hSlot].parts[pi]
			if pr.skin == nil {
				continue
			}
			checked++
			if r.meshes[pr.meshSlot].tangents != nil {
				t.Error("skinned part without a normal map has a tangent buffer")
			}
			if !pr.skin.valid || len(pr.skin.tan) != 0 {
				t.Errorf("skinned part posed = %v with %d skinned tangents, want posed with none", pr.skin.valid, len(pr.skin.tan))
			}
		}
	}
	if checked == 0 {
		t.Fatal("no skinned part")
	}
}

// TestGPUInstancedPartUploadsTangentsOnlyForNormalMaps checks that a drawable with Instances uploads its mesh's tangents for a normal-mapped part and none for a plain one, as the other paths through acquireMesh do (#4101).
func TestGPUInstancedPartUploadsTangentsOnlyForNormalMaps(t *testing.T) {
	fsys := tangentTriangleFS(t)
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), buildTangentObjects(t, fsys), RendererOptions{Label: "instanced-tangents"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	far := math3d.TransformIdentity()
	far.Pos = math3d.Vec3{X: 3}
	for _, tc := range []struct {
		name, material string
		want           bool
	}{
		{"plain", "", false},
		{"bumpy", "materials/bricks.material.yaml", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built, err := BuildObject(&sceneformat.ObjectDoc{ID: tc.name, Model: "models/tri.gltf", Material: tc.material}, scene3d.NewNode(tc.name), NewAssets(fsys))
			if err != nil {
				t.Fatalf("BuildObject: %v", err)
			}
			d := built.Drawables[0]
			if drawsNormalMap(&d.Parts[0]) != tc.want {
				t.Fatalf("part draws its normal map = %v, want %v", !tc.want, tc.want)
			}
			d.Instances = &Instances{Transforms: []math3d.Transform{math3d.TransformIdentity(), far}}
			h, err := r.Add(built)
			if err != nil {
				t.Fatalf("Add: %v", err)
			}
			he := &r.handles[h.slot]
			if len(he.instanced) != 1 || len(he.instanced[0].parts) != 1 || !he.instanced[0].parts[0].hasMesh {
				t.Fatalf("handle has %d instanced drawables, want one with one part holding a mesh slot", len(he.instanced))
			}
			if got := r.meshes[he.instanced[0].parts[0].meshSlot].tangents != nil; got != tc.want {
				t.Fatalf("instanced part's mesh slot has a tangent buffer = %v, want %v", got, tc.want)
			}
		})
	}
}
