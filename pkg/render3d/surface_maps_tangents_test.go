package render3d_test

import (
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestSurfaceMapNormalTangentsIgnoreRotation lights a normal map of one color, which no transform changes: turning its UVs must leave the light where it was, and mirroring them must mirror the tilt, with a tangent buffer and with tangents from derivatives alike (nsgo-dev/nsgo-game#5171).
func TestSurfaceMapNormalTangentsIgnoreRotation(t *testing.T) {
	const size = 16
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	defer camBuf.Close()
	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{Retained: true})
	if err != nil {
		t.Fatal(err)
	}
	defer defaults.Close()
	smr, err := render3d.NewSurfaceMapRenderer(nil, dev, camBuf.Layout(), defaults, render3d.SurfaceMapRendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	defer smr.Close()
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	camBuf.WriteCamera(cam)
	mesh := smSubdividedQuadMesh(1, 1, 1, true)
	if err := mesh.GenerateMikkTSpaceTangents(); err != nil {
		t.Fatal(err)
	}
	quad, err := render3d.UploadMesh(nil, dev, mesh, render3d.MeshUpload{})
	if err != nil {
		t.Fatal(err)
	}
	defer quad.Close()
	tangents := smUploadTangents(t, dev, mesh.Tangents)
	tilted, err := render3d.UploadTexture(nil, dev, smSolidImage(4, 4, color.NRGBA{R: 240, G: 170, B: 190, A: 255}), render3d.TextureUpload{})
	if err != nil {
		t.Fatal(err)
	}
	defer tilted.Close()

	// red returns the light the center reflects of a light from (x, y).
	red := func(tf render3d.UVTransform, tan *gpu.Buffer, x, y float32) int {
		mat := render3d.DefaultMaterial()
		mat.BaseColorFactor, mat.MetallicFactor, mat.RoughnessFactor = [4]float32{0.8, 0.8, 0.8, 1}, 0, 1
		mat.NormalTexture, mat.NormalScale = tilted, 1
		mat.SlotUVs.Normal.Transform = tf
		smr.BeginFrame()
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		light := render3d.MaterialLight{Direction: math3d.Vec3{X: x, Y: y, Z: 0.6}.Norm(), Color: math3d.Vec3{X: 1, Y: 1, Z: 1}}
		if err := smr.Draw(pass, render3d.SurfaceMapDraw{Mesh: quad, TangentBuffer: tan, Material: mat, Light: light}); err != nil {
			t.Fatal(err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatal(err)
		}
		return int(sr.Image().RGBAAt(size/2, size/2).R)
	}
	one := [2]float32{1, 1}
	for name, tan := range map[string]*gpu.Buffer{"tangent buffer": tangents, "derivatives": nil} {
		left, right := red(render3d.UVTransform{Scale: one}, tan, -0.8, 0.2), red(render3d.UVTransform{Scale: one}, tan, 0.8, 0.2)
		if right < left+40 {
			t.Fatalf("%s: the map's tilt lights the quad %d from the left and %d from the right", name, left, right)
		}
		for _, c := range []struct {
			tf          render3d.UVTransform
			left, right int
		}{
			{render3d.UVTransform{Scale: one, Rotation: math.Pi / 2}, left, right},
			{render3d.UVTransform{Scale: one, Rotation: math.Pi}, left, right},
			{render3d.UVTransform{Scale: [2]float32{3, 0.5}, Rotation: 1}, left, right},
		} {
			if l, r := red(c.tf, tan, -0.8, 0.2), red(c.tf, tan, 0.8, 0.2); max(l-c.left, c.left-l, r-c.right, c.right-r) > 1 {
				t.Errorf("%s: %+v gives %d from the left and %d from the right, want %d and %d", name, c.tf, l, r, c.left, c.right)
			}
		}
		mirrored := render3d.UVTransform{Scale: [2]float32{-1, 1}, Rotation: 1}
		if l, r := red(mirrored, tan, -0.8, 0.2), red(mirrored, tan, 0.8, 0.2); max(l-right, right-l, r-left, left-r) > 1 {
			t.Errorf("%s: mirrored along U the map gives %d from the left and %d from the right, want %d and %d", name, l, r, right, left)
		}
	}
}
