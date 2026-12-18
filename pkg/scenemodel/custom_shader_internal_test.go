package scenemodel

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const internalKageHoloShader = `package main

var tint vec4
var intensity float

func Surface(uv vec2, normal vec3, worldPos vec3) vec4 {
	texel := sample(pattern, uv)
	return vec4(clamp(texel.rgb*tint.rgb*intensity, vec3(0.0), vec3(1.0)), 1.0)
}
`

const internalWGSLShader = `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
}
@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}
@vertex fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = camera.view_proj * (pbr_draw.model * vec4<f32>(in.pos, 1.0));
	out.uv = in.uv;
	return out;
}
@fragment fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	let texel = textureSample(pattern, pattern_sampler, in.uv);
	return vec4<f32>(clamp(texel.rgb * material.tint.rgb * material.intensity, vec3<f32>(0.0), vec3<f32>(1.0)), 1.0);
}
`

func makeTestPNGBytes(t *testing.T, c color.NRGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// TestCustomShaderMaterialSharingAndLocalIsolation checks that two objects referencing
// the same shader material file share one MaterialID and one render3d.CustomMaterial,
// while two local materials with different params get distinct MaterialIDs and distinct
// CustomMaterial instances, and custom pipelines compile through the renderer's cache.
func TestCustomShaderMaterialSharingAndLocalIsolation(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/white.png": {Data: makeTestPNGBytes(t, color.NRGBA{R: 255, G: 255, B: 255, A: 255})},
		"shaders/holo.kage":  {Data: []byte(internalKageHoloShader)},
		"materials/holo.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/holo.kage
params:
  color:
    tint: '#55d0ff'
  float:
    intensity: 1.0
  texture:
    pattern: textures/white.png
`)},
		"materials/holo_alt.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/holo.kage
params:
  color:
    tint: '#ff5522'
  float:
    intensity: 1.5
  texture:
    pattern: textures/white.png
`)},
	}

	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sharedA", X: -2, Mesh: sceneformat.MeshSphere, Material: "materials/holo.material.yaml"},
				{ID: "sharedB", X: -1, Mesh: sceneformat.MeshSphere, Material: "materials/holo.material.yaml"},
				{ID: "localA", X: 1, Mesh: sceneformat.MeshSphere, Material: "materials/holo.material.yaml", LocalMaterial: true},
				{ID: "localB", X: 2, Mesh: sceneformat.MeshSphere, Material: "materials/holo.material.yaml", LocalMaterial: true},
				{ID: "altFile", X: 3, Mesh: sceneformat.MeshSphere, Material: "materials/holo_alt.material.yaml"},
			},
		}},
	}

	assets := NewAssets(fsys)
	world := scene3d.NewScene()
	built, err := Build(doc, world.Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Drawables) != 5 {
		t.Fatalf("Drawables = %d, want 5", len(built.Drawables))
	}

	pSharedA := &built.Drawables[0].Parts[0]
	pSharedB := &built.Drawables[1].Parts[0]
	pLocalA := &built.Drawables[2].Parts[0]
	pLocalB := &built.Drawables[3].Parts[0]
	pAltFile := &built.Drawables[4].Parts[0]

	if pSharedA.MaterialID != pSharedB.MaterialID {
		t.Fatalf("shared objects got different MaterialIDs: %d vs %d", pSharedA.MaterialID, pSharedB.MaterialID)
	}
	if pLocalA.MaterialID == pLocalB.MaterialID || pLocalA.MaterialID == pSharedA.MaterialID {
		t.Fatalf("localMaterial objects did not get distinct MaterialIDs: shared=%d localA=%d localB=%d",
			pSharedA.MaterialID, pLocalA.MaterialID, pLocalB.MaterialID)
	}
	if pLocalA.Material.Shader == pLocalB.Material.Shader || pLocalA.Material.Shader == pSharedA.Material.Shader {
		t.Fatal("localMaterial objects share the same *CustomShader pointer")
	}

	// Mutate localA's tint param; localB and sharedA must remain unaffected.
	for i := range pLocalA.Material.Shader.Params {
		if pLocalA.Material.Shader.Params[i].Name == "tint" {
			pLocalA.Material.Shader.Params[i].Color = core.RGB(0x22ff44)
		}
	}
	for _, p := range pLocalB.Material.Shader.Params {
		if p.Name == "tint" && p.Color == core.RGB(0x22ff44) {
			t.Fatal("mutating localA's CustomShader mutated localB")
		}
	}

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	cache := gpu.NewMemoryPipelineCache()
	sr.Device().SetPipelineCache(cache)

	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{Label: "sharing"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	he := &r.handles[0]
	slotSharedA := he.parts[0].matSlot
	slotSharedB := he.parts[1].matSlot
	slotLocalA := he.parts[2].matSlot
	slotLocalB := he.parts[3].matSlot
	slotAlt := he.parts[4].matSlot

	if slotSharedA != slotSharedB {
		t.Fatalf("shared objects got different renderer material slots: %d vs %d", slotSharedA, slotSharedB)
	}
	smShared := r.materials[slotSharedA]
	if smShared == nil || smShared.custom == nil {
		t.Fatal("shared material has nil CustomMaterial")
	}
	if smShared.refs != 2 {
		t.Fatalf("shared CustomMaterial refs = %d, want 2", smShared.refs)
	}
	if slotLocalA == slotLocalB || slotLocalA == slotSharedA || slotLocalB == slotSharedA || slotAlt == slotSharedA {
		t.Fatalf("distinct materials unexpectedly shared slots: shared=%d localA=%d localB=%d alt=%d",
			slotSharedA, slotLocalA, slotLocalB, slotAlt)
	}
	if r.materials[slotLocalA].custom == r.materials[slotLocalB].custom {
		t.Fatal("localA and localB unexpectedly share one CustomMaterial")
	}
	if r.materials[slotLocalA].refs != 1 || r.materials[slotLocalB].refs != 1 || r.materials[slotAlt].refs != 1 {
		t.Fatalf("distinct material refs = localA:%d localB:%d alt:%d, want 1, 1, 1",
			r.materials[slotLocalA].refs, r.materials[slotLocalB].refs, r.materials[slotAlt].refs)
	}
	if len(r.matByKey) != 4 {
		t.Fatalf("len(r.matByKey) = %d, want 4 (1 shared + 2 local + 1 alt)", len(r.matByKey))
	}
	// All four share one texture file so only one GPU texture is uploaded.
	if len(r.textures) != 1 {
		t.Fatalf("len(r.textures) = %d, want 1 shared texture", len(r.textures))
	}
	// Verify custom pipelines compiled through the renderer's pipeline cache.
	stats := r.PipelineCacheStats()
	if stats.Compilations == 0 {
		t.Fatalf("PipelineCacheStats.Compilations = 0, expected cached compilations (stats: %+v)", stats)
	}
	if stats.Hits == 0 {
		t.Fatalf("PipelineCacheStats.Hits = 0, expected cache hits for identical shader pipelines (stats: %+v)", stats)
	}
	_ = pAltFile
}

// TestCustomShaderAddRemoveLeakFree verifies that adding and removing Built instances
// with WGSL and Kage custom shader materials (including textures, mirrored variants,
// and async Uploader streaming) closes every custom pipeline, bind group, uniform
// buffer, texture and sampler with zero leaks.
func TestCustomShaderAddRemoveLeakFree(t *testing.T) {
	fsys := fstest.MapFS{
		"textures/a.png":    {Data: makeTestPNGBytes(t, color.NRGBA{R: 255, G: 200, B: 100, A: 255})},
		"shaders/wgsl.wgsl": {Data: []byte(internalWGSLShader)},
		"shaders/kage.kage": {Data: []byte(internalKageHoloShader)},
		"materials/wgsl.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/wgsl.wgsl
params:
  color:
    tint: '#ffffff'
  float:
    intensity: 1.0
  texture:
    pattern: textures/a.png
`)},
		"materials/kage.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/kage.kage
params:
  color:
    tint: '#55d0ff'
  float:
    intensity: 1.2
  texture:
    pattern: textures/a.png
`)},
	}

	assets := NewAssets(fsys)

	t.Run("sync_and_mirrored_cleanup", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)

		world := scene3d.NewScene()
		baseBuilt, err := Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), assets)
		if err != nil {
			t.Fatalf("Build empty base: %v", err)
		}
		r, err := NewRenderer(nil, sr.Device(), baseBuilt, RendererOptions{Label: "leak"})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })

		whiteBytes := r.white.ByteSize()
		if len(r.matByKey) != 0 || len(r.textures) != 0 || len(r.samplers) != 0 || r.residentBufferBytes != 0 || r.residentTextureBytes != whiteBytes {
			t.Fatalf("unexpected non-empty baseline: mats=%d tex=%d samp=%d buf=%d texB=%d",
				len(r.matByKey), len(r.textures), len(r.samplers), r.residentBufferBytes, r.residentTextureBytes)
		}

		// Add two WGSL objects sharing one CustomMaterial, plus one mirrored Kage object.
		n1 := scene3d.NewNode("w1")
		_ = world.Root().AddChild(n1)
		b1, err := BuildObject(&sceneformat.ObjectDoc{ID: "w1", Mesh: sceneformat.MeshSphere, Material: "materials/wgsl.material.yaml"}, n1, assets)
		if err != nil {
			t.Fatalf("BuildObject w1: %v", err)
		}
		h1, err := r.Add(b1)
		if err != nil {
			t.Fatalf("Add w1: %v", err)
		}

		n2 := scene3d.NewNode("w2")
		_ = world.Root().AddChild(n2)
		b2, err := BuildObject(&sceneformat.ObjectDoc{ID: "w2", X: 2, Mesh: sceneformat.MeshSphere, Material: "materials/wgsl.material.yaml"}, n2, assets)
		if err != nil {
			t.Fatalf("BuildObject w2: %v", err)
		}
		h2, err := r.Add(b2)
		if err != nil {
			t.Fatalf("Add w2: %v", err)
		}

		negOne := float32(-1)
		n3 := scene3d.NewNode("k1")
		_ = world.Root().AddChild(n3)
		b3, err := BuildObject(&sceneformat.ObjectDoc{ID: "k1", X: -2, ScaleX: &negOne, Mesh: sceneformat.MeshSphere, Material: "materials/kage.material.yaml"}, n3, assets)
		if err != nil {
			t.Fatalf("BuildObject k1: %v", err)
		}
		h3, err := r.Add(b3)
		if err != nil {
			t.Fatalf("Add k1: %v", err)
		}

		// Run PrepareScene so the mirrored Kage variant (customMirrored) is also created.
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(45), 1, 0.1, 20)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}

		smWGSL := r.materials[r.handles[h1.slot].parts[0].matSlot]
		smKage := r.materials[r.handles[h3.slot].parts[0].matSlot]
		if smWGSL == nil || smWGSL.custom == nil || smWGSL.refs != 2 {
			t.Fatalf("WGSL sharedMaterial = %+v, want custom!=nil refs=2", smWGSL)
		}
		if smKage == nil || smKage.custom == nil || smKage.customMirrored == nil {
			t.Fatalf("Kage mirrored sharedMaterial = %+v, want custom and customMirrored", smKage)
		}

		wgslCM := smWGSL.custom
		wgslPipe := wgslCM.Pipeline()
		wgslBG := wgslCM.BindGroup()
		kageCM := smKage.custom
		kageMirCM := smKage.customMirrored
		sharedTexGPU := smWGSL.customTex[0].tex.gpu
		sharedSampGPU := smWGSL.customTex[0].sampler.gpu

		// Remove w1: WGSL material stays live while w2 still references it.
		r.Remove(h1)
		if !wgslCM.Valid() || !wgslPipe.Valid() || !wgslBG.Valid() || smWGSL.refs != 1 {
			t.Fatal("WGSL CustomMaterial closed while w2 still references it")
		}

		// Remove w2 and k1: every custom pipeline, bind group, texture and sampler must close.
		r.Remove(h2)
		r.Remove(h3)

		if wgslCM.Valid() || wgslPipe.Valid() || wgslBG.Valid() {
			t.Fatal("WGSL CustomMaterial/pipeline/bind group leaked after removing last user")
		}
		if kageCM.Valid() || kageMirCM.Valid() {
			t.Fatal("Kage CustomMaterial or mirrored variant leaked after Remove")
		}
		if sharedTexGPU.Valid() || sharedSampGPU.Valid() {
			t.Fatal("custom shader texture or sampler leaked after Remove")
		}
		if len(r.matByKey) != 0 || len(r.meshByKey) != 0 || len(r.textures) != 0 || len(r.samplers) != 0 {
			t.Fatalf("maps not empty after removing all handles: mats=%d meshes=%d tex=%d samp=%d",
				len(r.matByKey), len(r.meshByKey), len(r.textures), len(r.samplers))
		}
		if r.residentBufferBytes != 0 || r.residentTextureBytes != whiteBytes {
			t.Fatalf("resident bytes did not return to baseline: buf=%d tex=%d (want 0, %d)",
				r.residentBufferBytes, r.residentTextureBytes, whiteBytes)
		}
	})

	t.Run("async_uploader_lifecycle", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		up := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{BytesPerFrame: 1 << 20, Workers: 1})
		t.Cleanup(func() { _ = up.Close() })

		world := scene3d.NewScene()
		baseBuilt, err := Build(&sceneformat.SceneDoc{Version: 2}, world.Root(), assets)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		r, err := NewRenderer(nil, sr.Device(), baseBuilt, RendererOptions{Label: "async-custom", Uploader: up})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		t.Cleanup(func() { _ = r.Close() })

		n := scene3d.NewNode("async_wgsl")
		_ = world.Root().AddChild(n)
		b, err := BuildObject(&sceneformat.ObjectDoc{ID: "async_wgsl", Mesh: sceneformat.MeshSphere, Material: "materials/wgsl.material.yaml"}, n, assets)
		if err != nil {
			t.Fatalf("BuildObject: %v", err)
		}
		h, err := r.Add(b)
		if err != nil {
			t.Fatalf("Add: %v", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for !h.Ready() && h.Err() == nil {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for async custom material (pending=%d)", up.Pending())
			}
			up.Step()
			time.Sleep(time.Millisecond)
		}
		if h.Err() != nil {
			t.Fatalf("async upload failed: %v", h.Err())
		}
		if !h.Ready() {
			t.Fatal("async custom material handle did not become ready")
		}
		sm := r.materials[r.handles[h.slot].parts[0].matSlot]
		cm := sm.custom
		r.Remove(h)
		if cm.Valid() {
			t.Fatal("async CustomMaterial leaked after Remove")
		}
		if len(r.matByKey) != 0 || len(r.textures) != 0 || r.residentBufferBytes != 0 {
			t.Fatalf("async maps/bytes leaked: mats=%d tex=%d buf=%d", len(r.matByKey), len(r.textures), r.residentBufferBytes)
		}
	})
}

// TestCustomShaderRenderStateFollowsMaterial checks that a custom shader part takes its culling and depth state from the same DrawPipeline bits as built-in materials, and draws no outline, transmission or vertex colors, which render3d.CustomMaterial cannot read.
func TestCustomShaderRenderStateFollowsMaterial(t *testing.T) {
	cs := &CustomShader{Path: "shaders/x.wgsl", Language: render3d.ShaderWGSL}
	for _, tc := range []struct {
		name      string
		m         Material
		cull      gpu.CullMode
		write     bool
		cmpAlways bool
	}{
		{"default", Material{Shader: cs}, gpu.CullBack, true, false},
		{"doubleSided", Material{Shader: cs, DoubleSided: true}, gpu.CullNone, true, false},
		{"cullFront", Material{Shader: cs, DoubleSided: true, CullFront: true}, gpu.CullFront, true, false},
		{"blend", Material{Shader: cs, AlphaMode: render3d.AlphaBlend}, gpu.CullBack, false, false},
		{"depthWriteOff", Material{Shader: cs, DepthWrite: DepthWriteOff}, gpu.CullBack, false, false},
		{"blendDepthWriteOn", Material{Shader: cs, AlphaMode: render3d.AlphaBlend, DepthWrite: DepthWriteOn}, gpu.CullBack, true, false},
		{"noDepthTest", Material{Shader: cs, NoDepthTest: true}, gpu.CullBack, true, true},
	} {
		desc := customShaderDescFromMaterial("t", &tc.m, nil, nil, gpu.FrontCCW, gpu.FormatUndefined, gpu.FormatDepth24Plus, 1, false)
		if desc.Cull != tc.cull || desc.DepthWrite == nil || *desc.DepthWrite != tc.write || (desc.DepthCompare == gpu.CompareAlways) != tc.cmpAlways {
			t.Errorf("%s: cull %v depthWrite %v compare %v, want cull %v write %v always %v", tc.name, desc.Cull, desc.DepthWrite, desc.DepthCompare, tc.cull, tc.write, tc.cmpAlways)
		}
	}

	m := Material{Shader: cs, Transmission: 1, OutlineWidth: 2, OutlineColor: math3d.Vec4{W: 1}}
	p := &Part{Material: m, VertexColors: []math3d.Vec4{{X: 1, W: 1}}}
	if m.HasOutline() || drawsTransmission(&m) || drawsVertexColors(p) {
		t.Fatalf("custom shader part: outline %v transmission %v vertex colors %v, want none", m.HasOutline(), drawsTransmission(&m), drawsVertexColors(p))
	}
	m.Shader = nil
	if !m.HasOutline() || !drawsTransmission(&m) {
		t.Fatalf("built-in part: outline %v transmission %v, want both", m.HasOutline(), drawsTransmission(&m))
	}
	// The transmissive shader reads the plain vertex layout, so vertex colors need an opaque built-in material.
	m.Transmission = 0
	p.Material = m
	if !drawsVertexColors(p) {
		t.Fatal("built-in part draws no vertex colors, want them")
	}
}
