package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// texturedQuadOBJ is a 4 by 4 quad facing +Y in object "Quad", without normals, whose texture coordinates put checkerPNG's top-left corner at the quad's -X, -Z corner (OBJ's v runs up from the image's bottom).
const texturedQuadOBJ = "mtllib quad.mtl\no Quad\nv -2 0 -2\nv 2 0 -2\nv 2 0 2\nv -2 0 2\nvt 0 1\nvt 1 1\nvt 1 0\nvt 0 0\nusemtl checker\nf 1/1 4/4 3/3\nf 1/1 3/3 2/2\n"

const texturedQuadMTL = "newmtl checker\nKd 1 0.5 0.25\nmap_Kd checker.png\n"

// texturedQuadGLTF is texturedQuadOBJ exported as glTF: the same triangles in the same vertex order, +Y normals, glTF texture coordinates and the same material.
func texturedQuadGLTF(t *testing.T) string {
	t.Helper()
	var bin bytes.Buffer
	put := func(vs ...float32) {
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
	}
	// One vertex per triangle corner, as the OBJ importer writes them for flat normals.
	corners := [][5]float32{{-2, -2, 0, 0}, {-2, 2, 0, 1}, {2, 2, 1, 1}, {-2, -2, 0, 0}, {2, 2, 1, 1}, {2, -2, 1, 0}}
	for _, c := range corners {
		put(c[0], 0, c[1])
	}
	for range corners {
		put(0, 1, 0)
	}
	for _, c := range corners {
		put(c[2], c[3])
	}
	for i := range corners {
		_ = binary.Write(&bin, binary.LittleEndian, uint32(i))
	}
	buf := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	img := "data:image/png;base64," + base64.StdEncoding.EncodeToString(checkerPNG(t))
	return fmt.Sprintf(`{"asset":{"version":"2.0"},"scene":0,"scenes":[{"nodes":[0]}],"nodes":[{"name":"Quad","mesh":0}],
"meshes":[{"name":"Quad","primitives":[{"attributes":{"POSITION":0,"NORMAL":1,"TEXCOORD_0":2},"indices":3,"material":0}]}],
"materials":[{"name":"checker","pbrMetallicRoughness":{"baseColorFactor":[1,0.5,0.25,1],"metallicFactor":0,"roughnessFactor":1,"baseColorTexture":{"index":0}}}],
"textures":[{"source":0}],"images":[{"uri":%q,"mimeType":"image/png"}],
"accessors":[{"bufferView":0,"componentType":5126,"count":6,"type":"VEC3","min":[-2,0,-2],"max":[2,0,2]},{"bufferView":1,"componentType":5126,"count":6,"type":"VEC3"},{"bufferView":2,"componentType":5126,"count":6,"type":"VEC2"},{"bufferView":3,"componentType":5125,"count":6,"type":"SCALAR"}],
"bufferViews":[{"buffer":0,"byteOffset":0,"byteLength":72},{"buffer":0,"byteOffset":72,"byteLength":72},{"buffer":0,"byteOffset":144,"byteLength":48},{"buffer":0,"byteOffset":192,"byteLength":24}],
"buffers":[{"byteLength":216,"uri":%q}]}`, img, buf)
}

// tetrahedronSTL is an ASCII STL tetrahedron with zero facet normals, as many exporters write them.
const tetrahedronSTL = `solid tet
facet normal 0 0 0
outer loop
vertex 0 0 0
vertex 0 0 1
vertex 1 0 0
endloop
endfacet
facet normal 0 0 0
outer loop
vertex 0 0 0
vertex 0 1 0
vertex 0 0 1
endloop
endfacet
facet normal 0 0 0
outer loop
vertex 0 0 0
vertex 1 0 0
vertex 0 1 0
endloop
endfacet
facet normal 0 0 0
outer loop
vertex 1 0 0
vertex 0 0 1
vertex 0 1 0
endloop
endfacet
endsolid tet
`

func objSTLFS(t *testing.T) fstest.MapFS {
	return fstest.MapFS{
		"models/quad.obj":    {Data: []byte(texturedQuadOBJ)},
		"models/quad.mtl":    {Data: []byte(texturedQuadMTL)},
		"models/checker.png": {Data: checkerPNG(t)},
		"models/quad.gltf":   {Data: []byte(texturedQuadGLTF(t))},
		"models/tet.stl":     {Data: []byte(tetrahedronSTL)},
	}
}

func objSTLCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 1, Y: 6, Z: 6}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 40)
	cam.LookAt(math3d.Vec3{X: 1}, math3d.Vec3Up())
	return cam
}

// TestOBJRendersLikeGLTF draws an OBJ quad with an MTL color and map_Kd texture and the same quad as glTF, and requires identical images, so the importer's texture coordinates, normals and material match what a glTF exporter writes.
func TestOBJRendersLikeGLTF(t *testing.T) {
	fsys := objSTLFS(t)
	scene := "version: 2\nlayers:\n  - name: level\n    objects:\n      - id: quad\n        model: models/quad.%s\n"
	obj := renderUVScene(t, buildUVScene(t, fmt.Sprintf(scene, "obj"), fsys), objSTLCamera(), scenemodel.ShadingLit)
	gl := renderUVScene(t, buildUVScene(t, fmt.Sprintf(scene, "gltf"), fsys), objSTLCamera(), scenemodel.ShadingLit)
	clear := []byte{clearHex >> 16, clearHex >> 8 & 0xff, clearHex & 0xff, 255}
	drawn := 0
	for i := 0; i < len(obj.Pix); i += 4 {
		if !bytes.Equal(obj.Pix[i:i+4], gl.Pix[i:i+4]) {
			t.Fatalf("pixel (%d, %d) = %v from OBJ, %v from glTF", i/4%renderWidth, i/4/renderWidth, obj.Pix[i:i+4], gl.Pix[i:i+4])
		}
		if !bytes.Equal(obj.Pix[i:i+4], clear) {
			drawn++
		}
	}
	if drawn == 0 {
		t.Fatal("the quad drew nothing")
	}
}

// TestOBJAndSTLGoldenRender draws the textured OBJ quad and an STL tetrahedron and compares them with testdata/golden/obj_stl_models.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestOBJAndSTLGoldenRender(t *testing.T) {
	scene := "version: 2\nlayers:\n  - name: level\n    objects:\n      - id: quad\n        model: models/quad.obj\n        modelNode: Quad\n      - id: tet\n        x: 2.5\n        y: 0.01\n        model: models/tet.stl\n"
	img := renderUVScene(t, buildUVScene(t, scene, objSTLFS(t)), objSTLCamera(), scenemodel.ShadingLit)
	assertReference(t, gametest.GoldenPath("", "obj_stl_models"), img)
}

// TestOBJObjectWithSeveralMaterialsIsOneNode checks that modelNode selects every material run of an OBJ object, not only the first.
func TestOBJObjectWithSeveralMaterialsIsOneNode(t *testing.T) {
	fsys := fstest.MapFS{
		"models/m.obj": {Data: []byte("mtllib m.mtl\nv 0 0 0\nv 1 0 0\nv 0 1 0\nv 1 1 0\no Body\nusemtl a\ns 1\nf 1 2 3\nusemtl b\ns off\nf 2 4 3\no Lid\nf 1 2 4\n")},
		"models/m.mtl": {Data: []byte("newmtl a\nKd 1 0 0\nnewmtl b\nKd 0 0 1\n")},
	}
	built := buildUVScene(t, "version: 2\nlayers:\n  - name: level\n    objects:\n      - id: body\n        model: models/m.obj\n        modelNode: Body\n", fsys)
	if n := len(built.Drawables); n != 1 {
		t.Fatalf("%d drawables, want 1", n)
	}
	parts := built.Drawables[0].Parts
	if len(parts) != 2 {
		t.Fatalf("%d parts, want one per material (2)", len(parts))
	}
	if a, b := parts[0].Material.BaseColor, parts[1].Material.BaseColor; a.X != 1 || a.Z != 0 || b.X != 0 || b.Z != 1 {
		t.Fatalf("part colors = %+v, %+v; want red then blue", a, b)
	}
}

// TestOBJPBRMaterialRendersLikeBlenderGLB draws a cube Blender exported twice from one material (metallic 1, roughness 0.35, a normal map), once as OBJ with its PBR MTL extensions (Pr, Pm, map_Bump -bm) and once as .glb, and requires the two images to match, so the importer's metallic, roughness and normal map reach the renderer as a glTF exporter writes them. It also compares the OBJ image with testdata/golden/obj_mtl_pbr.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestOBJPBRMaterialRendersLikeBlenderGLB(t *testing.T) {
	fsys := os.DirFS("testdata/blender_steel")
	scene := "version: 2\nlayers:\n  - name: level\n    objects:\n      - id: cube\n        model: steel.%s\n        rotY: 30\n"
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2.5, Y: 3, Z: 4.5}, math3d.DegToRad(45), float32(renderWidth)/renderHeight, 0.1, 40)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	build := func(ext string) *scenemodel.Built {
		doc, err := sceneformat.Parse(fmt.Appendf(nil, scene, ext))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build %s: %v", ext, err)
		}
		return built
	}
	objBuilt := build("obj")
	part := objBuilt.Drawables[0].Parts[0]
	if m := part.Material; m.NormalTexture == nil || m.Metallic != 1 || !(math.Abs(float64(m.Roughness-0.35)) <= 1e-6) {
		t.Fatalf("OBJ material: normal map %v, metallic %v, roughness %v; want a normal map, 1 and 0.35", m.NormalTexture != nil, m.Metallic, m.Roughness)
	}
	obj := renderUVScene(t, objBuilt, cam, scenemodel.ShadingLit)
	glb := renderUVScene(t, build("glb"), cam, scenemodel.ShadingLit)
	off := 0
	for i := 0; i < len(obj.Pix); i += 4 {
		for k := range 3 {
			if d := int(obj.Pix[i+k]) - int(glb.Pix[i+k]); d > 3 || d < -3 {
				off++
				break
			}
		}
	}
	if limit := len(obj.Pix) / 4 / 200; off > limit {
		t.Fatalf("%d pixels differ by more than 3 between the OBJ and the .glb (limit %d)", off, limit)
	}
	assertReference(t, gametest.GoldenPath("", "obj_mtl_pbr"), obj)
}
