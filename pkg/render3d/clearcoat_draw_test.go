package render3d_test

import (
	"bytes"
	"math"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestNewPBRDrawUniformEncodesEveryPBRMaterialField reflects over every exported field of
// render3d.PBRMaterial and fails if mutating any field to a non-default value produces the
// same encoded uniform bytes as the default material, preventing fields from being silently dropped.
func TestNewPBRDrawUniformEncodesEveryPBRMaterialField(t *testing.T) {
	base := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{})
	var baseBytes [render3d.PBRDrawUniformSize]byte
	base.Encode(baseBytes[:])

	mt := reflect.TypeFor[render3d.PBRMaterial]()
	for i := range mt.NumField() {
		f := mt.Field(i)
		if !f.IsExported() {
			continue
		}
		// Rim, Backlight and Anisotropy live in the separate optional MaterialFeatureUniform, and Sheen and Subsurface in MaterialLobeUniform (keeping PBRDrawUniform unchanged for default materials), and Tangent comes from vertex tangents or screen-space derivatives rather than the per-draw uniform, as Curvature comes from screen-space derivatives.
		switch f.Name {
		case "Rim", "Backlight", "Anisotropy", "Sheen", "Subsurface", "Tangent", "Curvature":
			continue
		}
		var mat render3d.PBRMaterial
		fv := reflect.ValueOf(&mat).Elem().Field(i)
		switch f.Type {
		case reflect.TypeFor[float32]():
			// Pick a non-default value that differs from 0, 1 (Alpha default), and 1.5 (IOR default).
			switch f.Name {
			case "IOR":
				fv.SetFloat(2.0)
			default:
				fv.SetFloat(0.42)
			}
		case reflect.TypeFor[math3d.Vec3]():
			fv.Set(reflect.ValueOf(math3d.Vec3{X: 0.3, Y: 0.5, Z: 0.7}))
		case reflect.TypeFor[bool]():
			fv.SetBool(true)
		default:
			t.Fatalf("unhandled PBRMaterial field %s of type %s: update this test when adding new field types", f.Name, f.Type)
		}
		u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat)
		var gotBytes [render3d.PBRDrawUniformSize]byte
		u.Encode(gotBytes[:])
		if bytes.Equal(gotBytes[:], baseBytes[:]) {
			t.Errorf("PBRMaterial.%s was silently dropped by NewPBRDrawUniform / Encode", f.Name)
		}
	}
}

func TestPBRDrawUniformEncodesClearcoatAndExtensions(t *testing.T) {
	zero := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{})
	var buf [render3d.PBRDrawUniformSize]byte
	if got := readVec4(t, zero.Encode(buf[:]), 208); got != [4]float32{0, 0, 0, render3d.DefaultMaterialIOR} {
		t.Fatalf("zero ext_params = %v, want [0 0 0 %v]", got, render3d.DefaultMaterialIOR)
	}

	u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor:          math3d.Vec3{X: 0.5, Y: 0.1, Z: 0.1},
		Metallic:           0.6,
		Roughness:          0.6,
		Clearcoat:          1.0,
		ClearcoatRoughness: 0.05,
		Transmission:       0.25,
		IOR:                1.8,
	})
	if got := readVec4(t, u.Encode(buf[:]), 208); got != [4]float32{1.0, 0.05, 0.25, 1.8} {
		t.Fatalf("ext_params = %v, want [1 0.05 0.25 1.8]", got)
	}

	// Out-of-range and non-finite values clamp cleanly.
	clamped := render3d.PBRDrawUniform{
		Clearcoat:          2.5,
		ClearcoatRoughness: -0.5,
		Transmission:       float32(math.NaN()),
		IOR:                0.5,
	}
	if got := readVec4(t, clamped.Encode(buf[:]), 208); got != [4]float32{1, 0, 0, render3d.DefaultMaterialIOR} {
		t.Fatalf("clamped ext_params = %v, want [1 0 0 %v]", got, render3d.DefaultMaterialIOR)
	}
}

func TestLitPBRClearcoatMatchesCPUAndZeroIsByteIdentical(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 2.5}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.12, Y: 0.12, Z: 0.15}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: 0, Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}
	lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })

	drawBuf, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.PBRDrawUniform{}, false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	t.Cleanup(func() { _ = drawBuf.Close() })

	pipe, err := render3d.NewLitPBRPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), drawBuf.Layout(), gpu.FormatDepth24Plus)
	if err != nil {
		t.Fatalf("NewLitPBRPipeline: %v", err)
	}

	quad, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -2, Y: -2, Z: 0},
			{X: 2, Y: -2, Z: 0},
			{X: 2, Y: 2, Z: 0},
			{X: -2, Y: 2, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "cc-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	render := func(mat render3d.PBRMaterial) []byte {
		drawBuf.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), mat))
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
		pass.SetBindGroup(render3d.PBRDrawGroup, drawBuf.BindGroup())
		quad.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		out := make([]byte, len(sr.Image().Pix))
		copy(out, sr.Image().Pix)
		return out
	}

	uncoated := render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.25, Y: 0.01, Z: 0.01},
		Metallic:  0.6,
		Roughness: 0.6,
	}
	zeroRough := uncoated
	zeroRough.ClearcoatRoughness = 0.05

	pixUncoated := render(uncoated)
	pixZeroRough := render(zeroRough)
	if !bytes.Equal(pixUncoated, pixZeroRough) {
		t.Fatal("Clearcoat=0 with non-zero ClearcoatRoughness is not byte-identical to Clearcoat=0, ClearcoatRoughness=0")
	}

	coated := uncoated
	coated.Clearcoat = 1.0
	coated.ClearcoatRoughness = 0.05
	pixCoated := render(coated)

	// Center pixel (size/2, size/2) sees worldPos ~= (0,0,0), normal (0,0,1), viewDir (0,0,1).
	off := (size/2*size + size/2) * 4
	gotCoated := [3]uint8{pixCoated[off], pixCoated[off+1], pixCoated[off+2]}
	gotUncoated := [3]uint8{pixUncoated[off], pixUncoated[off+1], pixUncoated[off+2]}
	if gotCoated[1] <= gotUncoated[1]+40 || gotCoated[2] <= gotUncoated[2]+40 {
		t.Fatalf("clearcoat specular highlight missing at center: coated=%v uncoated=%v", gotCoated, gotUncoated)
	}

	// Compare center pixel against CPU ShadePoint reference.
	wantLin := render3d.ShadePoint(math3d.Vec3Zero(), math3d.Vec3{Z: 1}, math3d.Vec3{Z: 1}, coated, rig)
	wantSRGB := render3d.LinearToSRGB(wantLin)
	wantRGB := [3]int{
		int(math.Round(float64(wantSRGB.X) * 255)),
		int(math.Round(float64(wantSRGB.Y) * 255)),
		int(math.Round(float64(wantSRGB.Z) * 255)),
	}
	for c := range 3 {
		diff := int(gotCoated[c]) - wantRGB[c]
		if diff < -3 || diff > 3 {
			t.Errorf("channel %d: GPU=%d CPU=%d (want within 3)", c, gotCoated[c], wantRGB[c])
		}
	}
}
