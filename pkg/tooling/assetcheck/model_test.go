package assetcheck_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"maps"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

// triangleGLTF returns a glTF model in JSON form with one triangle held in a data URI: node "Body" draws mesh "BodyMesh", and its child node "Hat" draws it too.
func triangleGLTF() string {
	var bin bytes.Buffer
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(f))
	}
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	return fmt.Sprintf(`{
  "asset": {"version": "2.0"},
  "scene": 0,
  "scenes": [{"nodes": [0]}],
  "nodes": [
    {"name": "Body", "mesh": 0, "children": [1]},
    {"name": "Hat", "mesh": 0, "translation": [0, 1, 0]}
  ],
  "meshes": [{"name": "BodyMesh", "primitives": [{"attributes": {"POSITION": 0}}]}],
  "accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [1, 1, 0]}],
  "bufferViews": [{"buffer": 0, "byteLength": 36}],
  "buffers": [{"byteLength": 36, "uri": %q}]
}
`, uri)
}

// modelScene is a version 2 scene whose objects draw the model, one node and one mesh of it, and a primitive.
const modelScene = `version: 2
name: Yard
layers:
  - name: level
    objects:
      - id: whole
        model: models/robot.gltf
      - id: body
        model: models/robot.gltf
        modelNode: Body
      - id: shape
        model: models/robot.gltf
        modelMesh: BodyMesh
      - id: crate
        mesh: box
        material: materials/stone.material.yaml
`

// modelProject returns the project of project with modelScene and the model it names.
func modelProject(t testing.TB) fstest.MapFS {
	fsys := project(t)
	fsys["scenes/yard.scene.yaml"] = &fstest.MapFile{Data: []byte(modelScene)}
	fsys["models/robot.gltf"] = &fstest.MapFile{Data: []byte(triangleGLTF())}
	return fsys
}

// TestCheckReportsUnfetchedLFSModelPointer checks that a .glb model whose Git LFS content was not fetched is reported as an unfetched pointer, not as a broken glTF file.
func TestCheckReportsUnfetchedLFSModelPointer(t *testing.T) {
	fsys := modelProject(t)
	fsys["scenes/yard.scene.yaml"] = &fstest.MapFile{Data: []byte(strings.ReplaceAll(modelScene, "models/robot.gltf", "models/robot.glb"))}
	fsys["models/robot.glb"] = &fstest.MapFile{Data: []byte(lfsPointerText(64))}
	r := mustCheck(t, fsys)
	if len(r.Problems) != 1 {
		t.Fatalf("%d problems, want 1:\n%s", len(r.Problems), problems(r))
	}
	p := r.Problems[0]
	if p.File != "models/robot.glb" || p.Line != 0 {
		t.Fatalf("problem %q, want it at models/robot.glb", p)
	}
	for _, want := range []string{"Git LFS pointer, content not fetched", `run "git lfs pull" to fetch the content`} {
		if !strings.Contains(p.Message, want) {
			t.Fatalf("problem %q does not contain %q", p.Message, want)
		}
	}
}

// TestCheckReportsUnfetchedLFSModelFiles checks that a .gltf whose external .bin buffer and image are unfetched Git LFS pointers reports each pointer at the line that names it, instead of the glTF loader's buffer length error.
func TestCheckReportsUnfetchedLFSModelFiles(t *testing.T) {
	fsys := modelProject(t)
	model := string(fsys["models/robot.gltf"].Data)
	start := strings.Index(model, `"data:`)
	end := strings.Index(model[start+1:], `"`) + start + 2
	model = model[:start] + `"robot.bin"` + model[end:]
	model = strings.Replace(model, `"buffers":`, `"images": [{"uri": "robot.png"}], "buffers":`, 1)
	fsys["models/robot.gltf"] = &fstest.MapFile{Data: []byte(model)}
	fsys["models/robot.bin"] = &fstest.MapFile{Data: []byte(lfsPointerText(4096))}
	fsys["models/robot.png"] = &fstest.MapFile{Data: []byte(lfsPointerText(1024))}
	r := mustCheck(t, fsys)
	if len(r.Problems) != 2 {
		t.Fatalf("%d problems, want 2:\n%s", len(r.Problems), problems(r))
	}
	for _, tc := range []struct{ field, name string }{
		{"model buffer", "robot.bin"},
		{"model image", "robot.png"},
	} {
		want := lineOf(t, string(fsys["models/robot.gltf"].Data), `"`+tc.name+`"`)
		var found bool
		for _, p := range r.Problems {
			if p.File == "models/robot.gltf" && p.Line == want && strings.Contains(p.Message, tc.field+` "`+tc.name+`": Git LFS pointer, content not fetched`) && strings.Contains(p.Message, `run "git lfs pull" to fetch the content`) {
				found = true
			}
		}
		if !found {
			t.Fatalf("no unfetched-pointer problem for %s %q at models/robot.gltf:%d:\n%s", tc.field, tc.name, want, problems(r))
		}
	}
}

func TestModelsInScenes(t *testing.T) {
	r := mustCheck(t, modelProject(t))
	if !r.OK() {
		t.Fatalf("problems in a project whose models resolve:\n%s", problems(r))
	}
	cases := []struct {
		name string
		edit func(fsys fstest.MapFS)
		// file and marker give where the first problem is reported, the line holding marker, and msg what every problem's message contains.
		file, marker, msg string
		// count is how many problems there are, one per object that names what is wrong.
		count int
	}{
		{"missing model", func(fsys fstest.MapFS) { delete(fsys, "models/robot.gltf") }, "scenes/yard.scene.yaml", "model: models/robot.gltf", `model "models/robot.gltf": not found`, 3},
		{"missing node", func(fsys fstest.MapFS) {
			replace(t, fsys, "scenes/yard.scene.yaml", "modelNode: Body", "modelNode: Tail")
		}, "scenes/yard.scene.yaml", "modelNode: Tail", `modelNode "Tail" is not a node of model "models/robot.gltf"`, 1},
		{"missing mesh", func(fsys fstest.MapFS) {
			replace(t, fsys, "scenes/yard.scene.yaml", "modelMesh: BodyMesh", "modelMesh: TailMesh")
		}, "scenes/yard.scene.yaml", "modelMesh: TailMesh", `modelMesh "TailMesh" is not a mesh of model "models/robot.gltf"`, 1},
		{"model does not load", func(fsys fstest.MapFS) { replace(t, fsys, "models/robot.gltf", `"count": 3`, `"count": 30`) }, "models/robot.gltf", `"meshes"`, "accessor", 1},
		{"model not glTF", func(fsys fstest.MapFS) {
			replace(t, fsys, "scenes/yard.scene.yaml", "        model: models/robot.gltf\n        modelMesh", "        model: models/robot.obj\n        modelMesh")
		}, "scenes/yard.scene.yaml", "model: models/robot.obj", `model "models/robot.obj": not found`, 1},
		{"unknown primitive", func(fsys fstest.MapFS) { replace(t, fsys, "scenes/yard.scene.yaml", "mesh: box", "mesh: cube") }, "scenes/yard.scene.yaml", "mesh: cube", `mesh "cube" is not a built-in primitive`, 1},
		{"override names a missing model", func(fsys fstest.MapFS) {
			fsys["scenes/pen.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 2\nname: Pen\nlayers:\n  - name: level\n    objects:\n      - id: yard\n        scene: scenes/yard.scene.yaml\n        overrides:\n          whole:\n            model: models/gone.glb\n")}
		}, "scenes/pen.scene.yaml", "model: models/gone.glb", `model "models/gone.glb": not found`, 1},
		{"inheriting scene's override names a missing node", func(fsys fstest.MapFS) {
			fsys["scenes/pen.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 2\nname: Pen\ninherits: scenes/yard.scene.yaml\noverrides:\n  body:\n    modelNode: Tail\n")}
		}, "scenes/pen.scene.yaml", "modelNode: Tail", `modelNode "Tail" is not a node of model "models/robot.gltf"`, 1},
		{"override sets only a missing node", func(fsys fstest.MapFS) {
			fsys["scenes/pen.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 2\nname: Pen\nlayers:\n  - name: level\n    objects:\n      - id: yard\n        scene: scenes/yard.scene.yaml\n        overrides:\n          body:\n            modelNode: Tail\n")}
		}, "scenes/pen.scene.yaml", "modelNode: Tail", `modelNode "Tail" is not a node of model "models/robot.gltf"`, 1},
		{"override sets only a missing mesh", func(fsys fstest.MapFS) {
			fsys["scenes/pen.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 2\nname: Pen\nlayers:\n  - name: level\n    objects:\n      - id: yard\n        scene: scenes/yard.scene.yaml\n        overrides:\n          shape:\n            modelMesh: TailMesh\n")}
		}, "scenes/pen.scene.yaml", "modelMesh: TailMesh", `modelMesh "TailMesh" is not a mesh of model "models/robot.gltf"`, 1},
		{"override sets a model without the kept node", func(fsys fstest.MapFS) {
			fsys["models/other.gltf"] = &fstest.MapFile{Data: []byte(strings.Replace(triangleGLTF(), `"name": "Body"`, `"name": "Trunk"`, 1))}
			fsys["scenes/pen.scene.yaml"] = &fstest.MapFile{Data: []byte("version: 2\nname: Pen\nlayers:\n  - name: level\n    objects:\n      - id: yard\n        scene: scenes/yard.scene.yaml\n        overrides:\n          body:\n            model: models/other.gltf\n")}
		}, "scenes/pen.scene.yaml", "model: models/other.gltf", `modelNode "Body" is not a node of model "models/other.gltf"`, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := modelProject(t)
			tc.edit(fsys)
			r := mustCheck(t, fsys)
			count := tc.count
			if len(r.Problems) != count {
				t.Fatalf("%d problems, want %d:\n%s", len(r.Problems), count, problems(r))
			}
			want := lineOf(t, string(fsys[tc.file].Data), tc.marker)
			if p := r.Problems[0]; p.File != tc.file || p.Line != want {
				t.Fatalf("problem %q, want it at %s:%d", p, tc.file, want)
			}
			for _, p := range r.Problems {
				if p.File != tc.file || !strings.Contains(p.Message, tc.msg) {
					t.Fatalf("problem %q, want one in %s with %q", p, tc.file, tc.msg)
				}
			}
		})
	}
}

// TestMeshOccluderModelsInScenes checks that game check follows a mesh occluder's model file and node, as scenemodel.Build would refuse a missing file or node.
func TestMeshOccluderModelsInScenes(t *testing.T) {
	scene := `version: 4
name: Yard
layers:
  - name: level
    objects:
      - id: own
        model: models/robot.gltf
        occluder:
          mode: mesh
          node: Hat
      - id: proxy
        model: models/robot.gltf
        occluder:
          mode: mesh
          model: models/proxy.gltf
          node: Body
`
	fsys := modelProject(t)
	fsys["scenes/yard.scene.yaml"] = &fstest.MapFile{Data: []byte(scene)}
	fsys["models/proxy.gltf"] = &fstest.MapFile{Data: []byte(triangleGLTF())}
	if r := mustCheck(t, fsys); !r.OK() {
		t.Fatalf("problems in a project whose occluder models resolve:\n%s", problems(r))
	}
	for _, tc := range []struct {
		name, from, to, marker, msg string
	}{
		{"missing own node", "node: Hat", "node: Cap", "node: Cap", `occluder node "Cap" is not a node of model "models/robot.gltf"`},
		{"missing proxy node", "node: Body", "node: Torso", "node: Torso", `occluder node "Torso" is not a node of model "models/proxy.gltf"`},
		{"missing proxy model", "model: models/proxy.gltf", "model: models/gone.gltf", "model: models/gone.gltf", `model "models/gone.gltf": not found`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := modelProject(t)
			edited := strings.Replace(scene, tc.from, tc.to, 1)
			fsys["scenes/yard.scene.yaml"] = &fstest.MapFile{Data: []byte(edited)}
			fsys["models/proxy.gltf"] = &fstest.MapFile{Data: []byte(triangleGLTF())}
			r := mustCheck(t, fsys)
			if len(r.Problems) != 1 {
				t.Fatalf("%d problems, want 1:\n%s", len(r.Problems), problems(r))
			}
			if p := r.Problems[0]; p.File != "scenes/yard.scene.yaml" || p.Line != lineOf(t, edited, tc.marker) || !strings.Contains(p.Message, tc.msg) {
				t.Fatalf("problem %q, want %q at line %d", p, tc.msg, lineOf(t, edited, tc.marker))
			}
		})
	}
}

func TestModelBufferIsAReference(t *testing.T) {
	fsys := modelProject(t)
	gltf := string(fsys["models/robot.gltf"].Data)
	start := strings.Index(gltf, `"data:`)
	end := strings.Index(gltf[start+1:], `"`) + start + 2
	fsys["models/robot.gltf"] = &fstest.MapFile{Data: []byte(gltf[:start] + `"robot%20data.bin"` + gltf[end:])}
	r := mustCheck(t, fsys)
	var found bool
	for _, p := range r.Problems {
		if p.File == "models/robot.gltf" && p.Line == lineOf(t, string(fsys["models/robot.gltf"].Data), "robot%20data.bin") && strings.Contains(p.Message, `model buffer "robot%20data.bin": not found`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no problem for the missing buffer file:\n%s", problems(r))
	}
}

func TestCheckKTX2MaterialAndGLTFBasisU(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	img.SetNRGBA(0, 0, color.NRGBA{R: 200, G: 100, B: 50, A: 255})
	goodKTX2, err := ktx2.Encode(img, ktx2.Options{
		Format:  ktx2.FormatUASTC,
		SRGB:    true,
		Mipmaps: true,
		KVD:     map[string]string{"game.filter": "nearest"},
	})
	if err != nil {
		t.Fatal(err)
	}
	badFilterKTX2, err := ktx2.Encode(img, ktx2.Options{
		Format: ktx2.FormatRGBA8,
		KVD:    map[string]string{"game.filter": "cubic"},
	})
	if err != nil {
		t.Fatal(err)
	}

	gltfJSON := []byte(`{
		"asset":{"version":"2.0"},
		"extensionsUsed":["KHR_texture_basisu"],
		"extensionsRequired":["KHR_texture_basisu"],
		"images":[{"uri":"albedo.ktx2","mimeType":"image/ktx2"}],
		"textures":[{"extensions":{"KHR_texture_basisu":{"source":0}}}]
	}`)

	t.Run("valid ktx2 material and basisu gltf pass cleanly", func(t *testing.T) {
		fsys := fstest.MapFS{
			"scenes/level.scene.yaml":       {Data: []byte("version: 2\nlayers:\n  - name: world\n    objects:\n      - id: floor\n        mesh: plane\n        material: materials/stone.material.yaml\n      - id: prop\n        model: models/prop.gltf\n")},
			"materials/stone.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/stone.ktx2\nnormalMap:\n  texture: textures/stone.ktx2\n")},
			"textures/stone.ktx2":           {Data: goodKTX2},
			"models/prop.gltf":              {Data: gltfJSON},
			"models/albedo.ktx2":            {Data: goodKTX2},
		}
		r, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatal(err)
		}
		if !r.OK() {
			t.Fatalf("unexpected problems for valid KTX2 assets:\n%s", problems(r))
		}
	})

	t.Run("missing displacement map is reported", func(t *testing.T) {
		fsys := fstest.MapFS{
			"scenes/level.scene.yaml":        {Data: []byte("version: 2\nlayers:\n  - name: world\n    objects:\n      - id: a\n        mesh: box\n        material: materials/relief.material.yaml\n")},
			"materials/relief.material.yaml": {Data: []byte("type: material\nversion: 1\ndisplacement:\n  texture: textures/gone.png\n")},
		}
		r, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatal(err)
		}
		if got := problems(r); !strings.Contains(got, "gone.png") || !strings.Contains(got, "displacement texture") {
			t.Fatalf("expected a problem for the displacement texture, got:\n%s", got)
		}
	})

	t.Run("corrupt ktx2 and bad game.filter are reported", func(t *testing.T) {
		fsys := fstest.MapFS{
			"scenes/level.scene.yaml":           {Data: []byte("version: 2\nlayers:\n  - name: world\n    objects:\n      - id: a\n        mesh: box\n        material: materials/corrupt.material.yaml\n      - id: b\n        mesh: box\n        material: materials/badfilter.material.yaml\n")},
			"materials/corrupt.material.yaml":   {Data: []byte("type: material\nversion: 1\ntexture: textures/corrupt.ktx2\n")},
			"materials/badfilter.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/badfilter.ktx2\n")},
			"textures/corrupt.ktx2":             {Data: []byte("not a ktx2")},
			"textures/badfilter.ktx2":           {Data: badFilterKTX2},
		}
		r, err := assetcheck.Check(fsys)
		if err != nil {
			t.Fatal(err)
		}
		got := problems(r)
		if !strings.Contains(got, "corrupt.ktx2") || !strings.Contains(got, "badfilter.ktx2") {
			t.Fatalf("expected problems for corrupt.ktx2 and badfilter.ktx2, got:\n%s", got)
		}
	})
}

func TestCheckMetallicRoughnessMapsMatchBuild(t *testing.T) {
	ktx, err := ktx2.Encode(image.NewNRGBA(image.Rect(0, 0, 8, 8)), ktx2.Options{Format: ktx2.FormatRGBA8})
	if err != nil {
		t.Fatal(err)
	}
	scene := []byte("version: 2\nlayers:\n  - name: world\n    objects:\n      - id: floor\n        mesh: plane\n        material: materials/metal.material.yaml\n")
	for _, tc := range []struct {
		name, material, want string
	}{
		{"same size PNGs pass", "metallic: 1\nmetallicMap: textures/m8.png\nroughnessMap: textures/r8.png\n", ""},
		{"KTX2 metallicMap", "metallic: 1\nmetallicMap: textures/m.ktx2\n", `metallicMap "textures/m.ktx2" must be a PNG or JPEG image`},
		{"KTX2 roughnessMap", "roughnessMap: textures/m.ktx2\n", `roughnessMap "textures/m.ktx2" must be a PNG or JPEG image`},
		{"different sizes", "metallic: 1\nmetallicMap: textures/m8.png\nroughnessMap: textures/r4.png\n", `roughnessMap "textures/r4.png" is 4x4 but metallicMap "textures/m8.png" is 8x8; give both maps the same size`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			material := "type: material\nversion: 1\n" + tc.material
			fsys := fstest.MapFS{
				"scenes/level.scene.yaml":       {Data: scene},
				"materials/metal.material.yaml": {Data: []byte(material)},
				"textures/m8.png":               {Data: pngBytes(t, 8, 8)},
				"textures/r8.png":               {Data: pngBytes(t, 8, 8)},
				"textures/r4.png":               {Data: pngBytes(t, 4, 4)},
				"textures/m.ktx2":               {Data: ktx},
			}
			r, err := assetcheck.Check(fsys)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if !r.OK() {
					t.Fatalf("unexpected problems:\n%s", problems(r))
				}
				return
			}
			for _, p := range r.Problems {
				if p.File == "materials/metal.material.yaml" && strings.Contains(p.Message, tc.want) {
					return
				}
			}
			t.Fatalf("no problem containing %q:\n%s", tc.want, problems(r))
		})
	}
}

// replace replaces the first old in fsys's file name with new, failing when it is not there.
func replace(t testing.TB, fsys fstest.MapFS, name, old, new string) {
	t.Helper()
	text := string(fsys[name].Data)
	if !strings.Contains(text, old) {
		t.Fatalf("%s does not contain %q", name, old)
	}
	fsys[name] = &fstest.MapFile{Data: []byte(strings.Replace(text, old, new, 1))}
}

// TestOBJAndSTLModelsInScenes checks that game check loads OBJ and STL models through the same path as glTF: one that loads passes, an OBJ object is a node modelNode can name, and one that does not parse is a problem.
func TestOBJAndSTLModelsInScenes(t *testing.T) {
	obj := "o Body\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n"
	stl := "solid part\n facet normal 0 0 1\n  outer loop\n   vertex 0 0 0\n   vertex 1 0 0\n   vertex 0 1 0\n  endloop\n endfacet\nendsolid part\n"
	scene := "version: 2\nname: Yard\nlayers:\n  - name: level\n    objects:\n      - id: body\n        model: models/robot.obj\n        modelNode: Body\n      - id: part\n        model: models/part.stl\n"
	newProject := func() fstest.MapFS {
		fsys := project(t)
		fsys["scenes/yard.scene.yaml"] = &fstest.MapFile{Data: []byte(scene)}
		fsys["models/robot.obj"] = &fstest.MapFile{Data: []byte(obj)}
		fsys["models/part.stl"] = &fstest.MapFile{Data: []byte(stl)}
		return fsys
	}
	if r := mustCheck(t, newProject()); !r.OK() {
		t.Fatalf("problems in a project whose OBJ and STL models load:\n%s", problems(r))
	}
	for _, tc := range []struct{ name, file, data, msg string }{
		{"OBJ index out of range", "models/robot.obj", "o Body\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 9\n", "line=5"},
		{"OBJ node missing", "models/robot.obj", "o Trunk\nv 0 0 0\nv 1 0 0\nv 0 1 0\nf 1 2 3\n", `modelNode "Body" is not a node`},
		{"STL truncated", "models/part.stl", "solid part\n facet normal 0 0 1\n  outer loop\n   vertex 0 0 0\n", "parse STL models/part.stl: line "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fsys := newProject()
			fsys[tc.file] = &fstest.MapFile{Data: []byte(tc.data)}
			r := mustCheck(t, fsys)
			if len(r.Problems) != 1 || !strings.Contains(r.Problems[0].Message, tc.msg) {
				t.Fatalf("problems:\n%s\nwant one containing %q", problems(r), tc.msg)
			}
		})
	}
}

// TestEnvelopeSkinOnModelInScenes checks that game check accepts envelope skin on an unskinned glTF model / modelMesh and reports a problem on the skin line when the model already defines a glTF skin.
func TestEnvelopeSkinOnModelInScenes(t *testing.T) {
	fsys := project(t)
	fsys["models/blob.gltf"] = &fstest.MapFile{Data: []byte(triangleGLTF())}
	fsys["scenes/ok.scene.yaml"] = &fstest.MapFile{Data: []byte(`version: 4
name: Ok
layers:
  - name: main
    objects:
      - id: hip
      - id: blob
        model: models/blob.gltf
        skin:
          joints: [hip]
      - id: body
        model: models/blob.gltf
        modelMesh: BodyMesh
        skin:
          joints: [hip]
`)}
	if r := mustCheck(t, fsys); !r.OK() {
		t.Fatalf("unexpected problems for unskinned model+skin:\n%s", problems(r))
	}

	// Build a minimal glTF document that defines a glTF skin on node 0.
	var bin bytes.Buffer
	for _, f := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(f))
	}
	uri := "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes())
	skinnedGLTF := fmt.Sprintf(`{
  "asset": {"version": "2.0"},
  "scene": 0,
  "scenes": [{"nodes": [0, 1]}],
  "nodes": [
    {"name": "Rigged", "mesh": 0, "skin": 0},
    {"name": "Joint0"}
  ],
  "skins": [{"joints": [1]}],
  "meshes": [{"name": "RiggedMesh", "primitives": [{"attributes": {"POSITION": 0}}]}],
  "accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [1, 1, 0]}],
  "bufferViews": [{"buffer": 0, "byteLength": 36}],
  "buffers": [{"byteLength": 36, "uri": %q}]
}
`, uri)

	fsys["models/rigged.gltf"] = &fstest.MapFile{Data: []byte(skinnedGLTF)}
	fsys["scenes/bad.scene.yaml"] = &fstest.MapFile{Data: []byte(`version: 4
name: Bad
layers:
  - name: main
    objects:
      - id: hip
      - id: hero
        model: models/rigged.gltf
        skin:
          joints: [hip]
`)}
	r := mustCheck(t, fsys)
	if len(r.Problems) != 1 {
		t.Fatalf("%d problems, want 1:\n%s", len(r.Problems), problems(r))
	}
	p := r.Problems[0]
	wantLine := lineOf(t, string(fsys["scenes/bad.scene.yaml"].Data), "skin:")
	if p.File != "scenes/bad.scene.yaml" || p.Line != wantLine || !strings.Contains(p.Message, "glTF skin") {
		t.Fatalf("problem = %q, want scenes/bad.scene.yaml:%d containing %q", p, wantLine, "glTF skin")
	}
}

func TestCheckOutlineWidthMap(t *testing.T) {
	scene := []byte("version: 2\nlayers:\n  - name: world\n    objects:\n      - id: hair\n        mesh: sphere\n        material: materials/ink.material.yaml\n")
	material := []byte("type: material\nversion: 1\noutline:\n  width: 2\n  widthMap:\n    texture: textures/outline_width.png\n    channel: g\n")
	r, err := assetcheck.Check(fstest.MapFS{
		"scenes/level.scene.yaml":     {Data: scene},
		"materials/ink.material.yaml": {Data: material},
		"textures/outline_width.png":  {Data: pngBytes(t, 4, 4)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK() {
		t.Fatalf("unexpected problems:\n%s", problems(r))
	}
	r, err = assetcheck.Check(fstest.MapFS{
		"scenes/level.scene.yaml":     {Data: scene},
		"materials/ink.material.yaml": {Data: material},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := problems(r); !strings.Contains(got, "textures/outline_width.png") {
		t.Fatalf("missing outline widthMap texture not reported:\n%s", got)
	}
}

func TestCheckToonFaceShadowMap(t *testing.T) {
	scene := []byte("version: 2\nlayers:\n  - name: world\n    objects:\n      - id: face\n        mesh: sphere\n        material: materials/face.material.yaml\n")
	material := []byte("type: material\nversion: 1\nshading: toon\ntoon:\n  faceShadow:\n    texture: textures/face_sdf.png\n")
	r, err := assetcheck.Check(fstest.MapFS{
		"scenes/level.scene.yaml":      {Data: scene},
		"materials/face.material.yaml": {Data: material},
		"textures/face_sdf.png":        {Data: pngBytes(t, 4, 4)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK() {
		t.Fatalf("unexpected problems:\n%s", problems(r))
	}
	r, err = assetcheck.Check(fstest.MapFS{
		"scenes/level.scene.yaml":      {Data: scene},
		"materials/face.material.yaml": {Data: material},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := problems(r); !strings.Contains(got, "textures/face_sdf.png") {
		t.Fatalf("missing toon faceShadow texture not reported:\n%s", got)
	}
}

// TestCheckToonRampAndLayerMaps checks that a material file's toon ramp and clearcoat, transmission and sheen maps are checked like its other textures (#4233).
func TestCheckToonRampAndLayerMaps(t *testing.T) {
	scene := []byte("version: 2\nlayers:\n  - name: world\n    objects:\n      - id: ball\n        mesh: sphere\n        material: materials/ball.material.yaml\n")
	material := []byte("type: material\nversion: 1\nshading: toon\ntoon:\n  ramp: textures/ramp.png\nclearcoat: 1\nclearcoatMap:\n  texture: textures/flakes.png\nclearcoatRoughnessMap:\n  texture: textures/wear.png\ntransmissionMap:\n  texture: textures/mask.png\nsheen:\n  colorMap:\n    texture: textures/weave.png\n  roughnessMap:\n    texture: textures/weave_rough.png\n")
	images := []string{"textures/ramp.png", "textures/flakes.png", "textures/wear.png", "textures/mask.png", "textures/weave.png", "textures/weave_rough.png"}
	fsys := fstest.MapFS{
		"scenes/level.scene.yaml":      {Data: scene},
		"materials/ball.material.yaml": {Data: material},
	}
	for _, img := range images {
		fsys[img] = &fstest.MapFile{Data: pngBytes(t, 4, 4)}
	}
	r, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if !r.OK() {
		t.Fatalf("unexpected problems:\n%s", problems(r))
	}
	for _, img := range images {
		missing := maps.Clone(fsys)
		delete(missing, img)
		r, err := assetcheck.Check(missing)
		if err != nil {
			t.Fatal(err)
		}
		if got := problems(r); !strings.Contains(got, img) {
			t.Fatalf("missing %s not reported:\n%s", img, got)
		}
	}
}
