package scenemodel_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// vinQuadGLTF returns a glTF document of one horizontal unit quad whose four vertices all carry TEXCOORD_1 uv1 and COLOR_0 color.
func vinQuadGLTF(t *testing.T, uv1 [2]float32, color [4]float32) []byte {
	t.Helper()
	var bin bytes.Buffer
	view := func(vals ...float32) map[string]any {
		off := bin.Len()
		for _, v := range vals {
			_ = binary.Write(&bin, binary.LittleEndian, math.Float32bits(v))
		}
		return map[string]any{"buffer": 0, "byteOffset": off, "byteLength": bin.Len() - off}
	}
	views := []map[string]any{
		view(-0.5, 0, 0.5, 0.5, 0, 0.5, 0.5, 0, -0.5, -0.5, 0, -0.5),
		view(0, 1, 0, 0, 1, 0, 0, 1, 0, 0, 1, 0),
		view(0, 0, 1, 0, 1, 1, 0, 1),
		view(uv1[0], uv1[1], uv1[0], uv1[1], uv1[0], uv1[1], uv1[0], uv1[1]),
		view(append(append(append(color[:], color[:]...), color[:]...), color[:]...)...),
	}
	idxOff := bin.Len()
	for _, idx := range []uint16{0, 1, 2, 0, 2, 3} {
		_ = binary.Write(&bin, binary.LittleEndian, idx)
	}
	views = append(views, map[string]any{"buffer": 0, "byteOffset": idxOff, "byteLength": bin.Len() - idxOff})
	doc := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"buffers": []map[string]any{{
			"byteLength": bin.Len(),
			"uri":        "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(bin.Bytes()),
		}},
		"bufferViews": views,
		"accessors": []map[string]any{
			{"bufferView": 0, "componentType": 5126, "count": 4, "type": "VEC3", "min": []float32{-0.5, 0, -0.5}, "max": []float32{0.5, 0, 0.5}},
			{"bufferView": 1, "componentType": 5126, "count": 4, "type": "VEC3"},
			{"bufferView": 2, "componentType": 5126, "count": 4, "type": "VEC2"},
			{"bufferView": 3, "componentType": 5126, "count": 4, "type": "VEC2"},
			{"bufferView": 4, "componentType": 5126, "count": 4, "type": "VEC4"},
			{"bufferView": 5, "componentType": 5123, "count": 6, "type": "SCALAR"},
		},
		"materials": []map[string]any{{"name": "quad"}},
		"meshes": []map[string]any{{
			"primitives": []map[string]any{{
				"attributes": map[string]any{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2, "TEXCOORD_1": 3, "COLOR_0": 4},
				"indices":    5,
				"material":   0,
			}},
		}},
		"nodes":  []map[string]any{{"mesh": 0}},
		"scenes": []map[string]any{{"nodes": []int{0}}},
		"scene":  0,
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

const vinDrawWGSL = `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;
`

// vinReadShader writes TEXCOORD_1 and COLOR_0, read in the vertex stage, as its color.
const vinReadShader = vinDrawWGSL + `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) uv1: vec2<f32>,
	@location(4) color0: vec4<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) value: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = camera.view_proj * pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.value = vec4<f32>(in.uv1.x * material.gain.x, in.uv1.y, in.color0.b, in.color0.a);
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.value;
}
`

// vinConstShader writes material.value, the color vinReadShader should produce.
const vinConstShader = vinDrawWGSL + `
struct VertexIn {
	@location(0) pos: vec3<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> {
	return camera.view_proj * pbr_draw.model * vec4<f32>(in.pos, 1.0);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return material.value;
}
`

func vinRender(t *testing.T, fsys fstest.MapFS, sceneYAML string) *image.RGBA {
	t.Helper()
	return vinRenderAt(t, fsys, sceneYAML, 0)
}

// vinRenderAt renders sceneYAML at scene time at, which custom shaders read as frame.time.
func vinRenderAt(t *testing.T, fsys fstest.MapFS, sceneYAML string, at time.Duration) *image.RGBA {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	img, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(fsys), scenemodel.RenderImageOptions{Width: 96, Height: 72, Time: at})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	return img
}

// TestCustomShaderVertexInputsReadGLTFAttributes draws a glTF quad whose material declares vertexInputs [uv1, color0] and checks the values its vertex stage passes on are the quad's TEXCOORD_1 and COLOR_0 (#4247).
func TestCustomShaderVertexInputsReadGLTFAttributes(t *testing.T) {
	fsys := fstest.MapFS{
		"models/quad.gltf":   {Data: vinQuadGLTF(t, [2]float32{0.25, 0.75}, [4]float32{0.9, 0.1, 0.5, 1})},
		"shaders/read.wgsl":  {Data: []byte(vinReadShader)},
		"shaders/const.wgsl": {Data: []byte(vinConstShader)},
		"materials/read.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/read.wgsl
doubleSided: true
vertexInputs: [uv1, color0]
params:
  vec4:
    gain: [1, 0, 0, 0]
`)},
		"materials/const.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/const.wgsl
doubleSided: true
params:
  vec4:
    value: [0.25, 0.75, 0.5, 1]
`)},
	}
	scene := func(material string) string {
		return `version: 4
layers:
  - name: level
    objects:
      - id: cam
        "y": 3
        rotX: -1.5707963
        camera:
          current: true
      - id: quad
        scaleX: 6
        scaleZ: 6
        model: models/quad.gltf
        material: materials/` + material + `.material.yaml
`
	}
	got := vinRender(t, fsys, scene("read")).RGBAAt(48, 36)
	want := vinRender(t, fsys, scene("const")).RGBAAt(48, 36)
	if absInt(int(got.R)-int(want.R)) > 2 || absInt(int(got.G)-int(want.G)) > 2 || absInt(int(got.B)-int(want.B)) > 2 {
		t.Fatalf("vertex-input quad center = %v, want %v (TEXCOORD_1 (0.25, 0.75) and COLOR_0 blue 0.5)", got, want)
	}
	if want.G < 100 {
		t.Fatalf("reference center = %v, want the constant color drawn", want)
	}
}

// vinDisplaceShader moves each vertex by material.offset times its TEXCOORD_1 u in the main pass and, when shadow is set, in its vs_shadow shadow entry too.
func vinDisplaceShader(shadow bool) string {
	src := vinDrawWGSL + `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) uv1: vec2<f32>,
}

fn displaced(in: VertexIn) -> vec4<f32> {
	return pbr_draw.model * vec4<f32>(in.pos, 1.0) + vec4<f32>(material.offset.xyz * in.uv1.x, 0.0);
}

@vertex
fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> {
	return camera.view_proj * displaced(in);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(0.2, 0.4, 0.9, 1.0);
}
`
	if shadow {
		src += `
@vertex
fn vs_shadow(in: VertexIn) -> @builtin(position) vec4<f32> {
	return camera.view_proj * displaced(in);
}
`
	}
	return src
}

// vinTimedShader moves each vertex by material.offset times its TEXCOORD_1 u and frame.time in both its main pass and its vs_shadow entry, so its shadow moves only when the shadow pass binds the frame block and the object's own offset.
const vinTimedShader = vinDrawWGSL + `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) uv1: vec2<f32>,
}

fn displaced(in: VertexIn) -> vec4<f32> {
	return pbr_draw.model * vec4<f32>(in.pos, 1.0) + vec4<f32>(material.offset.xyz * in.uv1.x * frame.time, 0.0);
}

@vertex
fn vs_main(in: VertexIn) -> @builtin(position) vec4<f32> {
	return camera.view_proj * displaced(in);
}

@vertex
fn vs_shadow(in: VertexIn) -> @builtin(position) vec4<f32> {
	return camera.view_proj * displaced(in);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(0.2, 0.4, 0.9, 1.0);
}
`

// vinSceneLitShader displaces as vinDisplaceShader(true) does and lights its surface with the scene include, so it binds the scene bind group, which holds the shadow maps, at group 3 in its main pass and its shadow entry's pipeline.
const vinSceneLitShader = vinDrawWGSL + `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) uv1: vec2<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
}

fn displaced(in: VertexIn) -> vec4<f32> {
	return pbr_draw.model * vec4<f32>(in.pos, 1.0) + vec4<f32>(material.offset.xyz * in.uv1.x, 0.0);
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	let world = displaced(in);
	out.clip = camera.view_proj * world;
	out.world_pos = world.xyz;
	return out;
}

@vertex
fn vs_shadow(in: VertexIn) -> @builtin(position) vec4<f32> {
	return camera.view_proj * displaced(in);
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	let rgb = scene_light_pbr(in.world_pos, vec3<f32>(0.0, 1.0, 0.0), vec3<f32>(0.2, 0.4, 0.9), 0.0, 1.0, in.clip, pbr_draw.visibility);
	return scene_output(rgb);
}
`

// TestCustomShaderShadowEntryCastsDisplacedShadow renders a quad displaced in its vertex stage over a lit floor and checks that with a vs_shadow entry its shadow follows the displacement, while without one it stays under the undisplaced quad as before (#4247). A shadow entry that reads frame.time and an offset the object sets in shaderParams casts the same moved shadow, so the shadow pass binds the frame block and the object's parameters as the main pass does, and so does one whose shader lights itself with the scene include, whose shadow pass binds the scene bind group without the shadow map it renders into.
func TestCustomShaderShadowEntryCastsDisplacedShadow(t *testing.T) {
	material := func(shader string, offset float32) []byte {
		return []byte(fmt.Sprintf(`type: material
version: 1
shader: shaders/%s.wgsl
doubleSided: true
vertexInputs: [uv1]
params:
  vec4:
    offset: [%g, 0, 0, 0]
`, shader, offset))
	}
	fsys := fstest.MapFS{
		"models/quad.gltf":              {Data: vinQuadGLTF(t, [2]float32{1, 0}, [4]float32{1, 1, 1, 1})},
		"shaders/moved.wgsl":            {Data: []byte(vinDisplaceShader(true))},
		"shaders/rest.wgsl":             {Data: []byte(vinDisplaceShader(false))},
		"shaders/timed.wgsl":            {Data: []byte(vinTimedShader)},
		"shaders/lit.wgsl":              {Data: []byte(vinSceneLitShader)},
		"materials/moved.material.yaml": {Data: material("moved", 1.5)},
		"materials/rest.material.yaml":  {Data: material("rest", 1.5)},
		"materials/timed.material.yaml": {Data: material("timed", 0)},
		"materials/lit.material.yaml":   {Data: material("lit", 1.5)},
		"materials/floor.material.yaml": {Data: []byte(`type: material
version: 1
baseColor: '#d0d0d0'
roughness: 1
`)},
	}
	scene := func(material string, shadows bool, extra ...string) string {
		s := "false"
		if shadows {
			s = "true"
		}
		return `version: 4
layers:
  - name: level
    objects:
      - id: cam
        "y": 4
        posZ: 4
        rotX: -0.8
        camera:
          current: true
      - id: sun
        "y": 6
        rotX: -1.5707963
        light:
          kind: directional
          color: '#ffffff'
          intensity: 3.0
          shadows: ` + s + `
      - id: floor
        scaleX: 10
        scaleZ: 10
        mesh: plane
        material: materials/floor.material.yaml
      - id: caster
        x: -0.75
        "y": 1.2
        model: models/quad.gltf
        material: materials/` + material + `.material.yaml
` + strings.Join(extra, "")
	}
	unshadowed := vinRender(t, fsys, scene("moved", false))
	// shadowCentroidOver returns how many pixels img darkens against unshadowed and their mean x.
	shadowCentroidOver := func(img, unshadowed *image.RGBA) (int, float64) {
		n, sum := 0, 0
		for y := range 72 {
			for x := range 96 {
				s, u := img.RGBAAt(x, y), unshadowed.RGBAAt(x, y)
				if int(u.R)-int(s.R) > 15 && int(u.G)-int(s.G) > 15 && int(u.B)-int(s.B) > 15 {
					n++
					sum += x
				}
			}
		}
		if n == 0 {
			return 0, 0
		}
		return n, float64(sum) / float64(n)
	}
	shadowCentroid := func(img *image.RGBA) (int, float64) { return shadowCentroidOver(img, unshadowed) }
	restN, restX := shadowCentroid(vinRender(t, fsys, scene("rest", true)))
	movedN, movedX := shadowCentroid(vinRender(t, fsys, scene("moved", true)))
	if restN < 20 || movedN < 20 {
		t.Fatalf("shadow pixels: without vs_shadow %d, with vs_shadow %d; want >= 20 each", restN, movedN)
	}
	if !(movedX-restX >= 10) {
		t.Fatalf("shadow centroid x: without vs_shadow %.1f, with vs_shadow %.1f; want the vs_shadow shadow at least 10 px right, following the 1.5 unit displacement", restX, movedX)
	}
	// 0.75 per second from the object's shaderParams, at 2 s: the 1.5 unit displacement again.
	timedN, timedX := shadowCentroid(vinRenderAt(t, fsys, scene("timed", true, "        shaderParams:\n          vec4:\n            offset: [0.75, 0, 0, 0]\n"), 2*time.Second))
	if timedN < 20 || !(math.Abs(timedX-movedX) <= 3) {
		t.Fatalf("shadow of the frame.time and shaderParams displacement: %d pixels at x %.1f, want >= 20 at the %.1f of the constant displacement", timedN, timedX, movedX)
	}
	// The scene-lit quad draws in other colors than the unlit one, so its shadow is measured against its own unshadowed render.
	litN, litX := shadowCentroidOver(vinRender(t, fsys, scene("lit", true)), vinRender(t, fsys, scene("lit", false)))
	if litN < 20 || !(math.Abs(litX-movedX) <= 3) {
		t.Fatalf("shadow of the scene-lit displacement: %d pixels at x %.1f, want >= 20 at the %.1f of the unlit one", litN, litX, movedX)
	}
}
