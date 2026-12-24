package render3d_test

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestPBRDrawUniformEncodesAlphaHash(t *testing.T) {
	u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1},
		Roughness: 0.8,
		Alpha:     0.5,
	})
	u.ObjectID = 0x123456
	var buf [render3d.PBRDrawUniformSize]byte
	u.Encode(buf[:])
	if got := binary.LittleEndian.Uint32(buf[180:184]); got != 0 {
		t.Fatalf("visibility.y with AlphaHash=false, Fade=1 = 0x%x, want 0", got)
	}
	if got := binary.LittleEndian.Uint32(buf[184:188]); got != 0x123456 {
		t.Fatalf("visibility.z (ObjectID) = 0x%x, want 0x123456", got)
	}
	u.AlphaHash = true
	u.Encode(buf[:])
	if got := binary.LittleEndian.Uint32(buf[180:184]); got != 1<<16 {
		t.Fatalf("visibility.y with AlphaHash=true, Fade=1 = 0x%x, want 0x%x", got, uint32(1<<16))
	}
	if got := binary.LittleEndian.Uint32(buf[184:188]); got != 0x123456 {
		t.Fatalf("visibility.z (ObjectID) clobbered by AlphaHash: got 0x%x, want 0x123456", got)
	}
	// Visibility fade in the low 16 bits composes cleanly with AlphaHash in bit 16.
	u.Fade = 0.5
	u.Encode(buf[:])
	visY := binary.LittleEndian.Uint32(buf[180:184])
	if visY&(1<<16) == 0 {
		t.Fatalf("visibility.y lost AlphaHash bit with Fade=0.5: 0x%x", visY)
	}
	if dissolve := visY & 0xffff; dissolve == 0 || dissolve >= 65535 {
		t.Fatalf("visibility.y low 16-bit dissolve with Fade=0.5 = %d, want in (0, 65535)", dissolve)
	}
}

func TestMaterialUniformsEncodesAlphaHash(t *testing.T) {
	m := render3d.DefaultMaterial()
	m.BaseColorFactor = [4]float32{1, 1, 1, 0.5}

	var buf [render3d.MaterialUniformSize]byte
	u := m.Uniforms()
	if u.AlphaHash {
		t.Fatal("default Material.Uniforms().AlphaHash = true, want false")
	}
	u.Encode(buf[:])
	if got := binary.LittleEndian.Uint32(buf[72:76]); got != 0 {
		t.Fatalf("material visibility.z without AlphaHash = %d, want 0", got)
	}

	m.Features.AlphaHash = &render3d.AlphaHashFeature{}
	u = m.Uniforms()
	if !u.AlphaHash {
		t.Fatal("Material with Features.AlphaHash: Uniforms().AlphaHash = false, want true")
	}
	u.Encode(buf[:])
	if got := binary.LittleEndian.Uint32(buf[72:76]); got != 1 {
		t.Fatalf("material visibility.z with AlphaHash = %d, want 1", got)
	}

	// AlphaBlend suppresses AlphaHash so blended materials never dither.
	m.AlphaMode = render3d.AlphaBlend
	u = m.Uniforms()
	if u.AlphaHash {
		t.Fatal("AlphaBlend Material with Features.AlphaHash: Uniforms().AlphaHash = true, want false")
	}
	u.Encode(buf[:])
	if got := binary.LittleEndian.Uint32(buf[72:76]); got != 0 {
		t.Fatalf("AlphaBlend visibility.z = %d, want 0", got)
	}
}

func TestMaterialPipelineAlphaHashDeterministic(t *testing.T) {
	const w, h = 64, 64
	renderOnce := func() []byte {
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		t.Cleanup(func() { _ = camBuf.Close() })
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.5}, math3d.DegToRad(45), 1, 0.1, 20)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		camBuf.WriteCamera(cam)

		defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
		if err != nil {
			t.Fatalf("NewMaterialDefaults: %v", err)
		}
		t.Cleanup(func() { _ = defaults.Close() })

		mat := render3d.DefaultMaterial()
		mat.BaseColorFactor = [4]float32{1, 1, 1, 0.5}
		mat.EmissiveFactor = [3]float32{0.8, 0.8, 0.8}
		mat.DoubleSided = true
		mat.Features.AlphaHash = &render3d.AlphaHashFeature{}
		gpuMat, err := render3d.NewGPUMaterial(nil, dev, defaults, mat, render3d.MaterialUpload{})
		if err != nil {
			t.Fatalf("NewGPUMaterial: %v", err)
		}
		t.Cleanup(func() { _ = gpuMat.Close() })

		pipe, err := render3d.NewMaterialPipeline(nil, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
			DepthFormat: gpu.FormatDepth24Plus,
			AlphaMode:   render3d.AlphaOpaque,
			DoubleSided: true,
		})
		if err != nil {
			t.Fatalf("NewMaterialPipeline: %v", err)
		}
		t.Cleanup(func() { _ = pipe.Close() })

		quad := render3d.Mesh{
			Positions: []math3d.Vec3{{X: -1, Y: -1, Z: 0}, {X: 1, Y: -1, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: -1, Y: 1, Z: 0}},
			Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
			UVs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
			Indices:   []uint32{0, 1, 2, 0, 2, 3},
		}
		gpuMesh, err := render3d.UploadMesh(nil, dev, quad, render3d.MeshUpload{})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		t.Cleanup(func() { _ = gpuMesh.Close() })

		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x1040c0),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1,
			},
		})
		pass.SetPipeline(pipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		gpuMat.Bind(pass)
		gpuMesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return bytes.Clone(sr.Image().Pix)
	}

	pix1 := renderOnce()
	pix2 := renderOnce()
	if !bytes.Equal(pix1, pix2) {
		t.Fatal("two renders of MaterialPipeline with AlphaHash differ")
	}

	// Count clear (discarded) vs drawn (kept) pixels inside the central 32x32 region.
	var discarded, kept int
	for y := 16; y < 48; y++ {
		for x := 16; x < 48; x++ {
			off := (y*w + x) * 4
			r, g, b := pix1[off], pix1[off+1], pix1[off+2]
			if r == 0x10 && g == 0x40 && b == 0xc0 {
				discarded++
			} else if r > 150 && g > 150 && b > 150 {
				kept++
			} else {
				t.Fatalf("pixel (%d,%d) = (%d,%d,%d), expected either backdrop clear or opaque quad", x, y, r, g, b)
			}
		}
	}
	total := discarded + kept
	ratio := float64(discarded) / float64(total)
	if !(ratio >= 0.40) || !(ratio <= 0.60) {
		t.Fatalf("discarded ratio = %.3f (%d/%d), want ~0.50", ratio, discarded, total)
	}
}
