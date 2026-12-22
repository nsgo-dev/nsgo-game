package scenemodel

import (
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const flatTintWGSLShader = `
struct PBRDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
}

@group(2) @binding(0) var<uniform> pbr_draw: PBRDrawUniform;

@vertex
fn vs_main(@location(0) pos: vec3<f32>) -> @builtin(position) vec4<f32> {
	return camera.view_proj * pbr_draw.model * vec4<f32>(pos, 1.0);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(material.tint.rgb, 1.0);
}
`

// gpuObjectID reads the device-wide id of a gpu.BindGroup or gpu.Buffer, which recorded commands name it by.
func gpuObjectID(t *testing.T, obj any) uint64 {
	t.Helper()
	v := reflect.ValueOf(obj)
	if v.Kind() != reflect.Pointer || v.IsNil() {
		t.Fatalf("gpuObjectID(%T): want a non-nil pointer", obj)
	}
	f := v.Elem().FieldByName("id")
	if !f.IsValid() || !f.CanUint() {
		t.Fatalf("gpuObjectID(%T): no integer id field; update this test for the gpu package", obj)
	}
	return f.Uint()
}

type recordedCommand struct {
	id   uint64
	slot uint64
}

// recordedPasses returns the ID and Slot of every command cb recorded, pass by pass. gpu has no public API to inspect a command buffer and its software backend does not check that a bound group's layout matches the pipeline's, as WebGPU does, so the test reads the commands to see which group each draw had at render3d.CameraGroup.
func recordedPasses(t *testing.T, cb *gpu.CommandBuffer) [][]recordedCommand {
	t.Helper()
	passes := reflect.ValueOf(cb).Elem().FieldByName("passes")
	if !passes.IsValid() || passes.Kind() != reflect.Slice {
		t.Fatal("gpu.CommandBuffer has no passes slice; update this test for the gpu package")
	}
	out := make([][]recordedCommand, passes.Len())
	for i := range passes.Len() {
		cmds := passes.Index(i).FieldByName("Commands")
		if !cmds.IsValid() || cmds.Kind() != reflect.Slice {
			t.Fatal("recorded pass has no Commands slice; update this test for the gpu package")
		}
		for j := range cmds.Len() {
			c := cmds.Index(j)
			id, slot := c.FieldByName("ID"), c.FieldByName("Slot")
			if !id.CanUint() || !slot.CanUint() {
				t.Fatal("recorded command has no integer ID and Slot; update this test for the gpu package")
			}
			out[i] = append(out[i], recordedCommand{id: id.Uint(), slot: slot.Uint()})
		}
	}
	return out
}

// TestBatchedOpaqueRebindsCameraGroupAfterCustomMaterial checks that an instanced opaque batch drawn after a scene shader material part draws with the camera group at render3d.CameraGroup, not the camera and frame group the custom material bound there, whose layout the instanced pipeline does not declare (WebGPU rejects that draw).
func TestBatchedOpaqueRebindsCameraGroupAfterCustomMaterial(t *testing.T) {
	baseSummary := render3d.ResourceSummary()
	const w, h = 64, 48

	fsys := fstest.MapFS{
		"materials/cube.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: \"#d86c3a\"\nroughness: 0.5\n")},
		"shaders/flat.wgsl":            {Data: []byte(flatTintWGSLShader)},
		"materials/flat.material.yaml": {Data: []byte("type: material\nversion: 1\nshader: shaders/flat.wgsl\nparams:\n  color:\n    tint: '#00ff00'\n")},
	}
	s := float32(0.5)
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "CustomThenBatch",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "custom", Y: 1, ScaleX: &s, ScaleY: &s, ScaleZ: &s, Mesh: sceneformat.MeshBox, Material: "materials/flat.material.yaml"},
				{ID: "c0", X: -1, ScaleX: &s, ScaleY: &s, ScaleZ: &s, Mesh: sceneformat.MeshBox, Material: "materials/cube.material.yaml"},
				{ID: "c1", X: 0, ScaleX: &s, ScaleY: &s, ScaleZ: &s, Mesh: sceneformat.MeshBox, Material: "materials/cube.material.yaml"},
				{ID: "c2", X: 1, ScaleX: &s, ScaleY: &s, ScaleZ: &s, Mesh: sceneformat.MeshBox, Material: "materials/cube.material.yaml"},
			},
		}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// A lower render order puts the custom part ahead of the batch in RenderPlan.Opaque.
	built.Objects["custom"].RenderOrder = -1

	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	r, err := NewRenderer(nil, dev, built, RendererOptions{
		Label:       "custom_then_batch",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		if got := render3d.ResourceSummary(); got != baseSummary {
			t.Errorf("resource leak: got=%+v base=%+v", got, baseSummary)
		}
	}()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.5, Z: 5}, math3d.DegToRad(50), float32(w)/float32(h), 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.5, Z: 0}, math3d.Vec3{X: 0, Y: 1, Z: 0})
	lights := render3d.LightRig{Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Intensity: 1}}

	r.BeginFrame()
	if _, err := r.Prepare(cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
	})
	cb := enc.Finish()
	if st := r.OpaqueBatchStats(); st.InstancedDraws != 1 || st.InstancedInstances != 3 || st.UnbatchedDraws != 1 {
		t.Fatalf("stats = %+v, want the custom part drawn alone and one instanced draw of the 3 cubes", st)
	}
	if r.batchInst.buf == nil {
		t.Fatal("no instance buffer after an instanced draw")
	}
	instBuf := reflect.ValueOf(r.batchInst.buf).Elem().FieldByName("buf")
	if !instBuf.IsValid() || instBuf.IsNil() {
		t.Fatal("render3d.InstanceBuffer has no buf field")
	}
	camID := gpuObjectID(t, r.cam.BindGroup())
	frameID := gpuObjectID(t, r.frame.BindGroup())
	instID := instBuf.Elem().FieldByName("id").Uint()

	frameBoundBeforeBatch := false
	instancedDraws := 0
	for _, cmds := range recordedPasses(t, cb) {
		frameBound := false
		for _, c := range cmds {
			switch {
			case c.slot == uint64(render3d.CameraGroup) && c.id == camID:
				frameBound = false
			case c.slot == uint64(render3d.CameraGroup) && c.id == frameID:
				frameBound = true
				frameBoundBeforeBatch = frameBoundBeforeBatch || instancedDraws == 0
			case c.id == instID:
				// GPUMesh.DrawInstanced binds the instance buffer right before its draw.
				instancedDraws++
				if frameBound {
					t.Fatal("instanced draw recorded with the custom material's camera and frame group at render3d.CameraGroup")
				}
			}
		}
	}
	if instancedDraws != 1 || !frameBoundBeforeBatch {
		t.Fatalf("recorded %d instanced draws, frame group bound before them = %v; want the custom part's frame group bound ahead of 1 instanced draw", instancedDraws, frameBoundBeforeBatch)
	}
	dev.Submit(cb)
	sr.WaitIdle()
}
