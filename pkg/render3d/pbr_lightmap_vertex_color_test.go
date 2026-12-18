package render3d_test

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestColoredLightmapMeshValidationAndEncoding(t *testing.T) {
	base := render3d.LightmapMesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 0, Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UV0:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 0.5, Y: 0}},
		UV1:       []math3d.Vec2{{X: 0.1, Y: 0.2}, {X: 0.3, Y: 0.4}, {X: 0.5, Y: 0.6}},
	}
	if base.HasVertexColors() {
		t.Fatal("HasVertexColors = true when Colors is empty")
	}
	// Empty Colors fills opaque linear white (1, 1, 1, 1) at offset 40 of each 56-byte vertex.
	whiteBytes := base.AppendColoredVertexData(nil)
	if len(whiteBytes) != 3*render3d.ColoredLightmapVertexStride {
		t.Fatalf("whiteBytes len = %d, want %d", len(whiteBytes), 3*render3d.ColoredLightmapVertexStride)
	}
	for i := range 3 {
		off := i*render3d.ColoredLightmapVertexStride + render3d.ColoredLightmapColorOffset
		for c := range 4 {
			got := math.Float32frombits(binary.LittleEndian.Uint32(whiteBytes[off+c*4:]))
			if got != 1 {
				t.Errorf("default color vert %d comp %d = %v, want 1", i, c, got)
			}
		}
	}

	// Explicit Colors encoded accurately.
	colored := base
	colored.Colors = []math3d.Vec4{
		{X: 1, Y: 0.25, Z: 0.5, W: 0.75},
		{X: 0, Y: 1, Z: 0, W: 1},
		{X: 0, Y: 0, Z: 1, W: 0.5},
	}
	if !colored.HasVertexColors() {
		t.Fatal("HasVertexColors = false when Colors is set")
	}
	if err := colored.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	bytesOut := colored.AppendColoredVertexData(nil)
	off0 := render3d.ColoredLightmapColorOffset
	want0 := [4]float32{1, 0.25, 0.5, 0.75}
	for c, w := range want0 {
		got := math.Float32frombits(binary.LittleEndian.Uint32(bytesOut[off0+c*4:]))
		if got != w {
			t.Errorf("vert 0 color comp %d = %v, want %v", c, got, w)
		}
	}

	// Layout checks.
	layout := render3d.ColoredLightmapVertexLayout()
	if layout.Stride != render3d.ColoredLightmapVertexStride || len(layout.Attributes) != 5 {
		t.Fatalf("layout = %+v, want stride 56 and 5 attributes", layout)
	}
	if layout.Attributes[4].Location != render3d.ColoredLightmapColorLocation || layout.Attributes[4].Offset != render3d.ColoredLightmapColorOffset {
		t.Errorf("color attribute = %+v, want location 4 offset 40", layout.Attributes[4])
	}

	// Invalid Colors rejected.
	badLen := base
	badLen.Colors = []math3d.Vec4{{X: 1, W: 1}}
	if err := badLen.Validate(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Errorf("mismatched Colors Validate = %v, want ErrInvalidMesh", err)
	}
	badNaN := base
	badNaN.Colors = []math3d.Vec4{{X: float32(math.NaN()), W: 1}, {W: 1}, {W: 1}}
	if err := badNaN.Validate(); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Errorf("NaN Colors Validate = %v, want ErrInvalidMesh", err)
	}
}

func TestPBRLightmapPipelineWithVertexColors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })
	matDefs, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = matDefs.Close() })
	rm := render3d.DefaultMaterial()
	rm.MetallicFactor = 0
	mat, err := render3d.NewGPUMaterial(nil, dev, matDefs, rm, render3d.MaterialUpload{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	lmTex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width:  1,
		Height: 1,
		Format: gpu.FormatRGBA8Unorm,
		Pixels: []byte{255, 255, 255, 255},
	}, render3d.TextureUpload{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lmTex.Close() })
	gpuLM, err := render3d.NewGPUPBRLightmap(nil, dev, render3d.PBRLightmap{
		Model:     math3d.Mat4Identity(),
		Lightmap:  lmTex,
		Encoding:  render3d.LightmapLinear,
		Intensity: 1,
	}, render3d.PBRLightmapOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = gpuLM.Close() })

	pipe, err := render3d.NewPBRLightmapPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), matDefs.Layout(), gpuLM.Layout(), render3d.PBRLightmapPipelineOptions{
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		VertexColors: true,
	})
	if err != nil {
		t.Fatalf("NewPBRLightmapPipeline(VertexColors): %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })

	mesh := render3d.LightmapMesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1},
			{X: 1, Y: -1},
			{X: 1, Y: 1},
			{X: -1, Y: 1},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UV0:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		UV1:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Colors: []math3d.Vec4{
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 0, Y: 0, Z: 1, W: 1},
			{X: 0, Y: 0, Z: 1, W: 1},
			{X: 1, Y: 0, Z: 0, W: 1},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	gpuMesh, err := render3d.UploadColoredLightmapMesh(nil, dev, mesh, render3d.MeshUpload{Label: "lm-vc"})
	if err != nil {
		t.Fatalf("UploadColoredLightmapMesh: %v", err)
	}
	t.Cleanup(func() { _ = gpuMesh.Close() })
	if !gpuMesh.HasVertexColors() {
		t.Fatal("HasVertexColors = false")
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.5}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	lightBuf.Bind(pass)
	pass.SetBindGroup(render3d.PBRLightmapMaterialGroup, mat.BindGroup())
	gpuLM.Bind(pass)
	gpuMesh.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()
	left := img.RGBAAt(18, 32)
	right := img.RGBAAt(46, 32)
	if left.R <= left.B+80 {
		t.Errorf("left pixel = %v, want red", left)
	}
	if right.B <= right.R+80 {
		t.Errorf("right pixel = %v, want blue", right)
	}
}

func TestUploaderQueueColoredMesh(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	u := render3d.NewUploader(nil, dev, render3d.UploaderOptions{BytesPerFrame: 1024})
	t.Cleanup(func() { _ = u.Close() })

	// Nil decode rejected immediately.
	var nilErr error
	hNil := u.QueueColoredMesh(context.Background(), render3d.PriorityNormal, nil, func(_ *render3d.GPUColoredMesh, err error) {
		nilErr = err
	}, render3d.MeshUpload{})
	if hNil.State() != render3d.UploadFailed || !errors.Is(nilErr, render3d.ErrInvalidMesh) {
		t.Fatalf("nil decode: state=%v err=%v", hNil.State(), nilErr)
	}

	cm := render3d.ColoredMesh{
		Positions: []math3d.Vec3{{X: -1}, {X: 1}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		Colors:    []math3d.Vec4{{X: 1, W: 1}, {Y: 1, W: 1}, {Z: 1, W: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	var got *render3d.GPUColoredMesh
	var gotErr error
	h := u.QueueColoredMesh(context.Background(), render3d.PriorityHigh, func(ctx context.Context) (render3d.ColoredMesh, error) {
		return cm, nil
	}, func(m *render3d.GPUColoredMesh, err error) {
		got, gotErr = m, err
	}, render3d.MeshUpload{Label: "streamed-vc"})

	deadline := time.Now().Add(5 * time.Second)
	for h.State() != render3d.UploadReady && h.State() != render3d.UploadFailed && time.Now().Before(deadline) {
		u.Step()
		time.Sleep(time.Millisecond)
	}
	if h.State() != render3d.UploadReady || gotErr != nil || got == nil || !got.Valid() || !got.HasVertexColors() {
		t.Fatalf("QueueColoredMesh result: state=%v err=%v mesh=%v", h.State(), gotErr, got)
	}
	if err := got.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
