package scenemodel

import (
	"fmt"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func pass8BoxMesh(w, h, d float32) render3d.Mesh {
	hx, hy, hz := w*0.5, h*0.5, d*0.5
	positions := []math3d.Vec3{
		{X: -hx, Y: -hy, Z: hz}, {X: hx, Y: -hy, Z: hz}, {X: hx, Y: hy, Z: hz}, {X: -hx, Y: hy, Z: hz},
		{X: hx, Y: -hy, Z: -hz}, {X: -hx, Y: -hy, Z: -hz}, {X: -hx, Y: hy, Z: -hz}, {X: hx, Y: hy, Z: -hz},
		{X: -hx, Y: hy, Z: hz}, {X: hx, Y: hy, Z: hz}, {X: hx, Y: hy, Z: -hz}, {X: -hx, Y: hy, Z: -hz},
		{X: -hx, Y: -hy, Z: -hz}, {X: hx, Y: -hy, Z: -hz}, {X: hx, Y: -hy, Z: hz}, {X: -hx, Y: -hy, Z: hz},
		{X: hx, Y: -hy, Z: hz}, {X: hx, Y: -hy, Z: -hz}, {X: hx, Y: hy, Z: -hz}, {X: hx, Y: hy, Z: hz},
		{X: -hx, Y: -hy, Z: -hz}, {X: -hx, Y: -hy, Z: hz}, {X: -hx, Y: hy, Z: hz}, {X: -hx, Y: hy, Z: -hz},
	}
	normals := []math3d.Vec3{
		{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		{Z: -1}, {Z: -1}, {Z: -1}, {Z: -1},
		{Y: 1}, {Y: 1}, {Y: 1}, {Y: 1},
		{Y: -1}, {Y: -1}, {Y: -1}, {Y: -1},
		{X: 1}, {X: 1}, {X: 1}, {X: 1},
		{X: -1}, {X: -1}, {X: -1}, {X: -1},
	}
	uvs := make([]math3d.Vec2, 24)
	indices := make([]uint32, 0, 36)
	for f := range uint32(6) {
		b := f * 4
		uvs[b], uvs[b+1], uvs[b+2], uvs[b+3] = math3d.Vec2{}, math3d.Vec2{X: 1}, math3d.Vec2{X: 1, Y: 1}, math3d.Vec2{Y: 1}
		indices = append(indices, b, b+1, b+2, b, b+2, b+3)
	}
	return render3d.Mesh{Positions: positions, Normals: normals, UVs: uvs, Indices: indices}
}

func BenchmarkPass8_DownscaleImage_2048to512_SRGB(b *testing.B) {
	img := image.NewYCbCr(image.Rect(0, 0, 2048, 2048), image.YCbCrSubsampleRatio420)
	for i := range img.Y {
		img.Y[i] = byte(i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out, scaled := downscaleImage(img, 512, true)
		if !scaled || out.Bounds().Dx() != 512 {
			b.Fatalf("unexpected downscale result: scaled=%v bounds=%v", scaled, out.Bounds())
		}
	}
}

func BenchmarkPass8_DownscaleImage_1500to512_SRGB(b *testing.B) {
	img := image.NewYCbCr(image.Rect(0, 0, 1500, 1500), image.YCbCrSubsampleRatio420)
	for i := range img.Y {
		img.Y[i] = byte(i)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		out, scaled := downscaleImage(img, 512, true)
		if !scaled || out.Bounds().Dx() != 512 {
			b.Fatalf("unexpected downscale result: scaled=%v bounds=%v", scaled, out.Bounds())
		}
	}
}

func BenchmarkPass8_RecordShadowsCSM_500Casters(b *testing.B) {
	box := pass8BoxMesh(1, 1, 1)
	root := scene3d.NewNode("root")
	sunNode := scene3d.NewNode("sun")
	sunNode.SetLocal(math3d.Transform{
		Pos:   math3d.Vec3{Y: 20},
		Rot:   math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -math.Pi/3),
		Scale: math3d.Vec3One(),
	})
	root.AddChild(sunNode)
	sunInt := float32(1.5)
	built := &Built{
		Nodes3D: sceneformat.Nodes3D{
			Layers:  map[string]*scene3d.Node{"default": root},
			Objects: map[string]*scene3d.Node{},
		},
		Meshes:    1,
		Materials: 1,
		Lights: []*Light{{
			Node: sunNode,
			Doc: sceneformat.LightDoc{
				Kind:      sceneformat.LightDirectional,
				Intensity: &sunInt,
				Shadows:   true,
				Shadow:    sceneformat.ShadowSettings{Cascades: 4},
			},
		}},
	}
	for i := range 500 {
		n := scene3d.NewNode(fmt.Sprintf("box_%d", i))
		n.SetLocal(math3d.Transform{
			Pos:   math3d.Vec3{X: float32(i%25)*6 - 72, Y: 0.5, Z: -float32(i/25)*6 + 30},
			Rot:   math3d.QuatIdentity(),
			Scale: math3d.Vec3One(),
		})
		root.AddChild(n)
		built.Objects[n.Name] = n
		built.Drawables = append(built.Drawables, &Drawable{
			Object: n.Name,
			Node:   n,
			Parts:  []Part{{Mesh: box, MeshID: 0, MaterialID: 0, Material: Material{BaseColor: math3d.Vec4{X: 0.7, Y: 0.7, Z: 0.7, W: 1}, Roughness: 0.6}}},
		})
	}
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	defer sr.Close()
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
		ColorFormat:      gpu.FormatRGBA8Unorm,
		DepthFormat:      gpu.FormatDepth24Plus,
		ShadowResolution: 512,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 8, Z: 14}, math3d.DegToRad(55), 16.0/9.0, 0.2, 60)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -10}, math3d.Vec3Up())
	if _, err := r.PrepareScene(cam); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = r.csm.Update(r.dev, r.csmFrame)
		enc := sr.Device().BeginEncoder()
		r.RecordShadows(enc)
		_ = enc.Finish()
	}
}
