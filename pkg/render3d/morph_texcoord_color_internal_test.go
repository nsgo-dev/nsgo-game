package render3d

import (
	"encoding/binary"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func morphUVQuad() Mesh {
	n := math3d.Vec3{Z: 1}
	return Mesh{
		Positions: []math3d.Vec3{{X: -0.5, Y: -0.5}, {X: 0.5, Y: -0.5}, {X: 0.5, Y: 0.5}, {X: -0.5, Y: 0.5}},
		Normals:   []math3d.Vec3{n, n, n, n},
		UVs:       []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 0}, {X: 1, Y: 1}, {X: 0, Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
}

// TestMorphTexCoordsAndColorsHalfWeight checks that MorphTexCoords and MorphColors add each target's deltas scaled by its weight, so weight 0.5 applies half of them, that colors are clamped to [0, 1] only when morphed, and that a set without deltas is copied as it is (#5003).
func TestMorphTexCoordsAndColorsHalfWeight(t *testing.T) {
	base := []math3d.Vec2{{X: 0, Y: 0}, {X: 1, Y: 1}}
	targets := []MorphTarget{
		{TexCoords: [][]math3d.Vec2{nil, {{X: 9}, {X: 9}}}},
		{TexCoords: [][]math3d.Vec2{{{X: 0.5, Y: 0.25}, {X: -1, Y: 0}}}},
	}
	got := MorphTexCoords(nil, base, 0, targets, []float32{1, 0.5})
	want := []math3d.Vec2{{X: 0.25, Y: 0.125}, {X: 0.5, Y: 1}}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("MorphTexCoords set 0 [%d] = %v, want %v", i, got[i], want[i])
		}
	}
	if got := MorphTexCoords(nil, base, 1, targets, []float32{0, 0.5}); got[0] != base[0] || got[1] != base[1] {
		t.Fatalf("MorphTexCoords set 1 with its only target at weight 0 = %v, want base %v", got, base)
	}
	if got := MorphTexCoords(nil, base, 1, targets, []float32{0.5}); got[0] != (math3d.Vec2{X: 4.5}) {
		t.Fatalf("MorphTexCoords set 1 [0] = %v, want (4.5, 0)", got[0])
	}

	colors := []math3d.Vec4{{X: 1, Y: 1, Z: 1, W: 1}, {X: 0.2, Y: 0.4, Z: 0.6, W: 1.5}}
	ct := []MorphTarget{{Colors: [][]math3d.Vec4{{{X: -1, Y: -0.5, Z: 0, W: 0}, {X: 0.4, Y: 2, Z: -2, W: 0}}}}}
	gotC := MorphColors(nil, colors, 0, ct, []float32{0.5})
	wantC := []math3d.Vec4{{X: 0.5, Y: 0.75, Z: 1, W: 1}, {X: 0.4, Y: 1, Z: 0, W: 1}}
	for i := range wantC {
		if !gotC[i].ApproxEqual(wantC[i], 1e-6) {
			t.Fatalf("MorphColors [%d] = %v, want %v", i, gotC[i], wantC[i])
		}
	}
	if got := MorphColors(nil, colors, 0, ct, []float32{0}); got[1] != colors[1] {
		t.Fatalf("MorphColors at weight 0 [1] = %v, want base %v unclamped", got[1], colors[1])
	}
}

// TestGPUMorphMeshBlendsTexCoordSet0 checks that GPUMorphMesh writes UV set 0 plus its TexCoords[0] deltas at the current weights into its vertex buffer bytes, and the base UVs when no target has them (#5003).
func TestGPUMorphMeshBlendsTexCoordSet0(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	uvAt := func(gm *GPUMorphMesh, v int) math3d.Vec2 {
		b := gm.vertexBytes[v*MeshVertexStride+24:]
		return math3d.Vec2{X: math.Float32frombits(binary.LittleEndian.Uint32(b)), Y: math.Float32frombits(binary.LittleEndian.Uint32(b[4:]))}
	}
	scroll := []math3d.Vec2{{X: 0.5}, {X: 0.5}, {X: 0.5}, {X: 0.5}}
	gm, err := UploadMorphMesh(nil, dev, MorphMesh{
		Base:    morphUVQuad(),
		Targets: []MorphTarget{{TexCoords: [][]math3d.Vec2{scroll}}},
	}, MeshUpload{Label: "uv-morph"})
	if err != nil {
		t.Fatalf("UploadMorphMesh: %v", err)
	}
	defer gm.Close()
	scroll[0].X = 99 // the mesh keeps its own copy
	if err := gm.SetWeights([]float32{0.5}); err != nil {
		t.Fatal(err)
	}
	if !gm.Update(dev) {
		t.Fatal("Update after a weight change uploaded nothing")
	}
	if got := uvAt(gm, 1); got != (math3d.Vec2{X: 1.25}) {
		t.Fatalf("vertex 1 UV at weight 0.5 = %v, want (1.25, 0)", got)
	}
	if got := uvAt(gm, 3); got != (math3d.Vec2{X: 0.25, Y: 1}) {
		t.Fatalf("vertex 3 UV at weight 0.5 = %v, want (0.25, 1)", got)
	}

	plain, err := UploadMorphMesh(nil, dev, MorphMesh{
		Base:    morphUVQuad(),
		Targets: []MorphTarget{{Positions: make([]math3d.Vec3, 4)}},
	}, MeshUpload{Label: "plain-morph"})
	if err != nil {
		t.Fatalf("UploadMorphMesh plain: %v", err)
	}
	defer plain.Close()
	if plain.blendedUV != nil {
		t.Fatal("a morph without TexCoords deltas keeps a blended UV copy")
	}
	_ = plain.SetWeights([]float32{1})
	plain.Update(dev)
	if got := uvAt(plain, 2); got != (math3d.Vec2{X: 1, Y: 1}) {
		t.Fatalf("plain vertex 2 UV = %v, want base (1, 1)", got)
	}
}

// TestMorphMeshValidateTexCoordAndColorDeltas checks that Validate refuses TexCoords and Colors sets whose length differs from the vertex count or that hold a non-finite delta.
func TestMorphMeshValidateTexCoordAndColorDeltas(t *testing.T) {
	nan := float32(math.NaN())
	for name, tgt := range map[string]MorphTarget{
		"short uv set":   {TexCoords: [][]math3d.Vec2{nil, make([]math3d.Vec2, 3)}},
		"nan uv":         {TexCoords: [][]math3d.Vec2{{{}, {X: nan}, {}, {}}}},
		"long color set": {Colors: [][]math3d.Vec4{make([]math3d.Vec4, 5)}},
		"inf color":      {Colors: [][]math3d.Vec4{{{}, {}, {W: float32(math.Inf(1))}, {}}}},
	} {
		err := MorphMesh{Base: morphUVQuad(), Targets: []MorphTarget{tgt}}.Validate()
		if !errors.Is(err, ErrInvalidMesh) {
			t.Errorf("%s: Validate = %v, want ErrInvalidMesh", name, err)
		}
	}
	ok := MorphTarget{TexCoords: [][]math3d.Vec2{nil, make([]math3d.Vec2, 4)}, Colors: [][]math3d.Vec4{make([]math3d.Vec4, 4)}}
	if err := (MorphMesh{Base: morphUVQuad(), Targets: []MorphTarget{ok}}).Validate(); err != nil {
		t.Fatalf("Validate with full sets: %v", err)
	}
}

// TestGPUMorphTableMorphUV checks that GPUMorphTable packs UV set 0 deltas behind the position and normal texels and that morph_uv adds them at the active weights, by drawing a quad whose fragment color is its UV: the red channel at the center rises from weight 0 through 0.5 to 1, where the +0.5 u delta reaches u = 1, and green, which no delta moves, stays (#5003).
func TestGPUMorphTableMorphUV(t *testing.T) {
	base := morphUVQuad()
	mm := MorphMesh{Base: base, Targets: []MorphTarget{{
		Positions: make([]math3d.Vec3, 4),
		Normals:   make([]math3d.Vec3, 4),
		TexCoords: [][]math3d.Vec2{{{X: 0.5}, {X: 0.5}, {X: 0.5}, {X: 0.5}}},
	}}}
	const uvFragment = `
@fragment
fn fs_main(in: MorphVertexOut) -> @location(0) vec4<f32> {
	return vec4<f32>(clamp(in.uv.x, 0.0, 1.0), clamp(in.uv.y, 0.0, 1.0), 0.0, 1.0);
}
`
	src := strings.Replace(GPUMorphMeshWGSL, morphViewShadeFragmentWGSL, uvFragment, 1)
	if src == GPUMorphMeshWGSL {
		t.Fatal("GPUMorphMeshWGSL no longer ends with morphViewShadeFragmentWGSL")
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.5}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	const size = 64
	cam.SetViewport(size, size)
	var (
		dev    *gpu.Device
		mesh   *GPUMesh
		table  *GPUMorphTable
		camBuf *CameraBuffer
		pipe   *gpu.Pipeline
		weight float32
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "uv",
			Style:       core.Style{Width: core.Pt(size), Height: core.Pt(size)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(d *gpu.Device) {
				dev = d
				var err error
				if mesh, err = UploadMesh(cx, dev, base, MeshUpload{Label: "uv-base"}); err != nil {
					t.Fatal(err)
				}
				if table, err = NewGPUMorphTable(cx, dev, mm, MorphTableOptions{Label: "uv-table"}); err != nil {
					t.Fatal(err)
				}
				if table.strideTexels != 3 || table.normOffset != 1 || table.uvOffset != 2 || !table.HasTexCoords() {
					t.Fatalf("stride %d, normal texel %d, UV texel %d, want 3, 1, 2", table.strideTexels, table.normOffset, table.uvOffset)
				}
				if camBuf, err = NewCameraBuffer(cx, dev); err != nil {
					t.Fatal(err)
				}
				pipe, err = buildMorphColorPipeline(cx, dev, src, "uv-pipe", []*gpu.BindGroupLayout{camBuf.Layout(), table.Layout()}, []gpu.VertexBufferLayout{MeshVertexLayout()}, MorphPipelineOptions{DepthFormat: gpu.FormatDepth24Plus, DoubleSided: true})
				if err != nil {
					t.Fatal(err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				table.BeginFrame()
				if err := table.SetWeights([]float32{weight}); err != nil {
					t.Fatal(err)
				}
				if _, err := table.Update(dev); err != nil {
					t.Fatal(err)
				}
				camBuf.WriteCamera(cam)
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
				pass.ClearColor(core.RGB(0x000000))
				pass.ClearDepth(1)
				pass.SetPipeline(pipe)
				pass.SetBindGroup(CameraGroup, camBuf.BindGroup())
				table.Bind(pass, MorphGroup)
				mesh.Draw(pass)
				pass.End()
				frame.Submit()
			},
		})
	}, nsgotest.Size(size, size), nsgotest.ManualFrames())

	center := func(w float32) (r, g uint8) {
		app.Post(func() { weight = w })
		app.Settle()
		app.Advance(16 * time.Millisecond)
		img, err := app.GPUReadPixels("id:uv")
		if err != nil {
			t.Fatal(err)
		}
		c := img.RGBAAt(size/2, size/2)
		return c.R, c.G
	}
	r0, g0 := center(0)
	rHalf, gHalf := center(0.5)
	r1, g1 := center(1)
	if !(r0 < rHalf && rHalf < r1) || r1 < 250 {
		t.Fatalf("center red at weights 0, 0.5, 1 = %d, %d, %d, want rising to 255", r0, rHalf, r1)
	}
	if absDiff8(g0, gHalf) > 2 || absDiff8(g0, g1) > 2 {
		t.Fatalf("center green at weights 0, 0.5, 1 = %d, %d, %d, want unchanged", g0, gHalf, g1)
	}
}

func absDiff8(a, b uint8) uint8 {
	if a > b {
		return a - b
	}
	return b - a
}
