package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestOctahedralEncodeDecodeRoundTrip(t *testing.T) {
	dirs := []math3d.Vec3{
		{X: 0, Y: 1, Z: 0},    // +Y pole
		{X: 1, Y: 0, Z: 0},    // +X equator
		{X: -1, Y: 0, Z: 0},   // -X equator
		{X: 0, Y: 0, Z: 1},    // +Z equator
		{X: 0, Y: 0, Z: -1},   // -Z equator
		{X: 1, Y: 1, Z: 1},    // diagonal
		{X: -1, Y: 0.5, Z: 2}, // off-axis
		{X: 0.3, Y: 0.01, Z: -0.95},
		{X: -0.7, Y: 0.7, Z: -0.1},
		{X: 0, Y: -1, Z: 0}, // -Y south pole (full mode)
		{X: 1, Y: -1, Z: 1}, // lower octant (full mode)
		{X: -0.6, Y: -0.4, Z: -0.7},
		{X: 0.2, Y: -0.95, Z: -0.2},
	}

	// Hemi-octahedral round-trip for upper hemisphere directions (y >= 0).
	for i, raw := range dirs {
		d := raw.Norm()
		uv := render3d.OctahedralEncode(d, render3d.ImpostorHemiOctahedral)
		if !(uv.X >= 0) || !(uv.X <= 1) || !(uv.Y >= 0) || !(uv.Y <= 1) {
			t.Fatalf("hemi dir[%d] %v encoded out of [0,1]^2: %v", i, d, uv)
		}
		dec := render3d.OctahedralDecode(uv, render3d.ImpostorHemiOctahedral)
		if !(math.Abs(float64(dec.Len()-1)) <= 1e-5) {
			t.Fatalf("hemi decoded dir[%d] not unit: %v (len=%v)", i, dec, dec.Len())
		}
		if !(dec.Y >= -1e-6) {
			t.Fatalf("hemi decoded dir[%d] has negative Y: %v", i, dec)
		}
		if !(d.Y < 0) {
			if dot := d.Dot(dec); !(dot >= 0.99999) {
				t.Errorf("hemi round-trip dir[%d] %v -> uv=%v -> %v (dot=%v)", i, d, uv, dec, dot)
			}
		}
	}

	// Full-octahedral round-trip across the entire sphere including poles and seams.
	for i, raw := range dirs {
		d := raw.Norm()
		uv := render3d.OctahedralEncode(d, render3d.ImpostorFullOctahedral)
		if !(uv.X >= 0) || !(uv.X <= 1) || !(uv.Y >= 0) || !(uv.Y <= 1) {
			t.Fatalf("full dir[%d] %v encoded out of [0,1]^2: %v", i, d, uv)
		}
		dec := render3d.OctahedralDecode(uv, render3d.ImpostorFullOctahedral)
		if !(math.Abs(float64(dec.Len()-1)) <= 1e-5) {
			t.Fatalf("full decoded dir[%d] not unit: %v (len=%v)", i, dec, dec.Len())
		}
		if dot := d.Dot(dec); !(dot >= 0.99999) {
			t.Errorf("full round-trip dir[%d] %v -> uv=%v -> %v (dot=%v)", i, d, uv, dec, dot)
		}
	}

	// Dense sphere sampling check.
	for _, mode := range []render3d.ImpostorMode{render3d.ImpostorHemiOctahedral, render3d.ImpostorFullOctahedral} {
		for el := -80; el <= 90; el += 15 {
			if mode == render3d.ImpostorHemiOctahedral && el < 0 {
				continue
			}
			elRad := float64(el) * math.Pi / 180
			for az := 0; az < 360; az += 20 {
				azRad := float64(az) * math.Pi / 180
				d := math3d.Vec3{
					X: float32(math.Cos(elRad) * math.Sin(azRad)),
					Y: float32(math.Sin(elRad)),
					Z: float32(math.Cos(elRad) * math.Cos(azRad)),
				}.Norm()
				uv := render3d.OctahedralEncode(d, mode)
				dec := render3d.OctahedralDecode(uv, mode)
				if dot := d.Dot(dec); !(dot >= 0.99995) {
					t.Fatalf("mode=%s el=%d az=%d round-trip dot=%v (d=%v dec=%v)", mode, el, az, dot, d, dec)
				}
			}
		}
	}

	// Degenerate zero and NaN inputs safely resolve to zenith.
	nan := float32(math.NaN())
	if uv := render3d.OctahedralEncode(math3d.Vec3Zero(), render3d.ImpostorHemiOctahedral); uv != (math3d.Vec2{X: 0.5, Y: 0.5}) {
		t.Fatalf("zero encode = %v, want (0.5, 0.5)", uv)
	}
	if uv := render3d.OctahedralEncode(math3d.Vec3{X: nan}, render3d.ImpostorFullOctahedral); uv != (math3d.Vec2{X: 0.5, Y: 0.5}) {
		t.Fatalf("NaN encode = %v, want (0.5, 0.5)", uv)
	}
	if dec := render3d.OctahedralDecode(math3d.Vec2{X: nan, Y: nan}, render3d.ImpostorFullOctahedral); !dec.ApproxEqual(math3d.Vec3Up(), 1e-5) {
		t.Fatalf("NaN decode = %v, want +Y", dec)
	}
}

func TestOctahedralBarycentricWeightsAndBasis(t *testing.T) {
	for _, mode := range []render3d.ImpostorMode{render3d.ImpostorHemiOctahedral, render3d.ImpostorFullOctahedral} {
		for _, grid := range []int{2, 6, 8, 12} {
			maxIdx := float32(grid - 1)
			// Verify every exact grid cell decodes back to itself with weight 1.
			for row := range grid {
				for col := range grid {
					uv := math3d.Vec2{X: float32(col) / maxIdx, Y: float32(row) / maxIdx}
					d := render3d.OctahedralDecode(uv, mode)
					s := render3d.OctahedralBarycentric(d, grid, mode)
					sum := s.Weights[0] + s.Weights[1] + s.Weights[2]
					if !(math.Abs(float64(sum-1)) <= 1e-5) {
						t.Fatalf("mode=%s grid=%d cell=(%d,%d) weight sum=%v != 1", mode, grid, col, row, sum)
					}
					for k := range 3 {
						if !(s.Weights[k] >= -1e-6) || !(s.Weights[k] <= 1+1e-6) {
							t.Fatalf("mode=%s grid=%d out-of-range weight %v", mode, grid, s.Weights[k])
						}
						c := s.Cells[k]
						if c[0] < 0 || c[0] >= grid || c[1] < 0 || c[1] >= grid {
							t.Fatalf("mode=%s grid=%d cell out of bounds: %v", mode, grid, c)
						}
					}
				}
			}

			// Sample off-grid directions across poles, seams, equator, and corners.
			for el := -85; el <= 90; el += 17 {
				if mode == render3d.ImpostorHemiOctahedral && el < 0 {
					continue
				}
				elRad := float64(el) * math.Pi / 180
				for az := 0; az < 360; az += 23 {
					azRad := float64(az) * math.Pi / 180
					d := math3d.Vec3{
						X: float32(math.Cos(elRad) * math.Sin(azRad)),
						Y: float32(math.Sin(elRad)),
						Z: float32(math.Cos(elRad) * math.Cos(azRad)),
					}.Norm()
					s := render3d.OctahedralBarycentric(d, grid, mode)
					sum := s.Weights[0] + s.Weights[1] + s.Weights[2]
					if !(math.Abs(float64(sum-1)) <= 1e-5) {
						t.Fatalf("mode=%s grid=%d el=%d az=%d weight sum=%v != 1", mode, grid, el, az, sum)
					}
					// Barycentric interpolation of grid coordinates must exactly recover s.GridUV.
					var recU, recV float32
					for k := range 3 {
						recU += s.Weights[k] * (float32(s.Cells[k][0]) / maxIdx)
						recV += s.Weights[k] * (float32(s.Cells[k][1]) / maxIdx)
					}
					if !(math.Abs(float64(recU-s.GridUV.X)) <= 1e-4) || !(math.Abs(float64(recV-s.GridUV.Y)) <= 1e-4) {
						t.Fatalf("mode=%s grid=%d barycentric UV mismatch: got (%v,%v) want %v", mode, grid, recU, recV, s.GridUV)
					}

					r, u, f := render3d.OctahedralViewBasis(d)
					if !(math.Abs(float64(r.Len()-1)) <= 1e-5) || !(math.Abs(float64(u.Len()-1)) <= 1e-5) || !(math.Abs(float64(f.Len()-1)) <= 1e-5) {
						t.Fatalf("non-unit basis for %v: r=%v u=%v f=%v", d, r, u, f)
					}
					if !(math.Abs(float64(r.Dot(u))) <= 1e-4) || !(math.Abs(float64(r.Dot(f))) <= 1e-4) || !(math.Abs(float64(u.Dot(f))) <= 1e-4) {
						t.Fatalf("non-orthogonal basis for %v: r=%v u=%v f=%v", d, r, u, f)
					}
					if !r.Cross(u).ApproxEqual(f, 1e-4) {
						t.Fatalf("left-handed basis for %v: r x u = %v, f = %v", d, r.Cross(u), f)
					}
				}
			}
		}
	}
}

// buildAsymmetricTreeProp builds a multi-part 3D prop with distinct colors on each cardinal face
// (+Z red, +X green, -Z blue, -X yellow, +Y cyan, -Y magenta) plus an upright brown trunk below it.
func buildAsymmetricTreeProp() []render3d.ImpostorBakePart {
	quad := func(a, b, c, d, n math3d.Vec3) render3d.Mesh {
		return render3d.Mesh{
			Positions: []math3d.Vec3{a, b, c, d},
			Normals:   []math3d.Vec3{n, n, n, n},
			UVs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
			Indices:   []uint32{0, 1, 2, 0, 2, 3},
		}
	}
	// Canopy cube centered at (0, 1.4, 0) with half-extent 0.75.
	y0, y1 := float32(0.65), float32(2.15)
	s := float32(0.75)

	makeFace := func(m render3d.Mesh, r, g, b float32) render3d.ImpostorBakePart {
		p := render3d.DefaultImpostorBakePart(m)
		p.BaseColor = [4]float32{r, g, b, 1}
		p.Roughness = 0.75
		return p
	}

	// Trunk box from y=0 to y=0.7, half-width 0.18.
	ts := float32(0.18)
	trunkFaces := []render3d.Mesh{
		quad(math3d.Vec3{X: -ts, Y: 0, Z: ts}, math3d.Vec3{X: ts, Y: 0, Z: ts}, math3d.Vec3{X: ts, Y: 0.7, Z: ts}, math3d.Vec3{X: -ts, Y: 0.7, Z: ts}, math3d.Vec3{Z: 1}),
		quad(math3d.Vec3{X: ts, Y: 0, Z: -ts}, math3d.Vec3{X: -ts, Y: 0, Z: -ts}, math3d.Vec3{X: -ts, Y: 0.7, Z: -ts}, math3d.Vec3{X: ts, Y: 0.7, Z: -ts}, math3d.Vec3{Z: -1}),
		quad(math3d.Vec3{X: ts, Y: 0, Z: ts}, math3d.Vec3{X: ts, Y: 0, Z: -ts}, math3d.Vec3{X: ts, Y: 0.7, Z: -ts}, math3d.Vec3{X: ts, Y: 0.7, Z: ts}, math3d.Vec3{X: 1}),
		quad(math3d.Vec3{X: -ts, Y: 0, Z: -ts}, math3d.Vec3{X: -ts, Y: 0, Z: ts}, math3d.Vec3{X: -ts, Y: 0.7, Z: ts}, math3d.Vec3{X: -ts, Y: 0.7, Z: -ts}, math3d.Vec3{X: -1}),
	}

	parts := []render3d.ImpostorBakePart{
		// +Z front: red
		makeFace(quad(math3d.Vec3{X: -s, Y: y0, Z: s}, math3d.Vec3{X: s, Y: y0, Z: s}, math3d.Vec3{X: s, Y: y1, Z: s}, math3d.Vec3{X: -s, Y: y1, Z: s}, math3d.Vec3{Z: 1}), 0.9, 0.05, 0.05),
		// +X right: green
		makeFace(quad(math3d.Vec3{X: s, Y: y0, Z: s}, math3d.Vec3{X: s, Y: y0, Z: -s}, math3d.Vec3{X: s, Y: y1, Z: -s}, math3d.Vec3{X: s, Y: y1, Z: s}, math3d.Vec3{X: 1}), 0.05, 0.9, 0.05),
		// -Z back: blue
		makeFace(quad(math3d.Vec3{X: s, Y: y0, Z: -s}, math3d.Vec3{X: -s, Y: y0, Z: -s}, math3d.Vec3{X: -s, Y: y1, Z: -s}, math3d.Vec3{X: s, Y: y1, Z: -s}, math3d.Vec3{Z: -1}), 0.05, 0.05, 0.9),
		// -X left: yellow
		makeFace(quad(math3d.Vec3{X: -s, Y: y0, Z: -s}, math3d.Vec3{X: -s, Y: y0, Z: s}, math3d.Vec3{X: -s, Y: y1, Z: s}, math3d.Vec3{X: -s, Y: y1, Z: -s}, math3d.Vec3{X: -1}), 0.9, 0.85, 0.05),
		// +Y top: cyan
		makeFace(quad(math3d.Vec3{X: -s, Y: y1, Z: s}, math3d.Vec3{X: s, Y: y1, Z: s}, math3d.Vec3{X: s, Y: y1, Z: -s}, math3d.Vec3{X: -s, Y: y1, Z: -s}, math3d.Vec3{Y: 1}), 0.05, 0.85, 0.9),
		// -Y bottom: magenta
		makeFace(quad(math3d.Vec3{X: -s, Y: y0, Z: -s}, math3d.Vec3{X: s, Y: y0, Z: -s}, math3d.Vec3{X: s, Y: y0, Z: s}, math3d.Vec3{X: -s, Y: y0, Z: s}, math3d.Vec3{Y: -1}), 0.9, 0.05, 0.9),
	}
	for _, tm := range trunkFaces {
		parts = append(parts, makeFace(tm, 0.35, 0.2, 0.08))
	}
	return parts
}

func TestBakeImpostorAsymmetricPropHemiAndFull(t *testing.T) {
	parts := buildAsymmetricTreeProp()

	t.Run("Hemi8x8", func(t *testing.T) {
		atlas, err := render3d.BakeImpostor(parts, render3d.ImpostorBakeOptions{
			Mode:           render3d.ImpostorHemiOctahedral,
			GridSize:       8,
			CellSize:       32,
			DilationPixels: 3,
		})
		if err != nil {
			t.Fatalf("BakeImpostor hemi 8x8: %v", err)
		}
		if err := atlas.Validate(); err != nil {
			t.Fatalf("atlas.Validate(): %v", err)
		}
		if atlas.AtlasSize() != 256 {
			t.Fatalf("AtlasSize() = %d, want 256", atlas.AtlasSize())
		}
		if !(atlas.BoundsRadius > 0.8) {
			t.Fatalf("BoundsRadius = %v, want > 0.8", atlas.BoundsRadius)
		}

		// Verify every cell has non-empty silhouette pixels, valid depth in (0, 1), and dilated transparent edge pixels.
		var dilatedEdgeCount int
		for row := range atlas.GridSize {
			for col := range atlas.GridSize {
				var opaque int
				var minDepth, maxDepth uint8 = 255, 0
				for py := range atlas.CellSize {
					for px := range atlas.CellSize {
						x := col*atlas.CellSize + px
						y := row*atlas.CellSize + py
						a := atlas.Albedo.NRGBAAt(x, y)
						nd := atlas.NormalDepth.NRGBAAt(x, y)
						if a.A > 0 {
							opaque++
							if nd.A < minDepth {
								minDepth = nd.A
							}
							if nd.A > maxDepth {
								maxDepth = nd.A
							}
						} else if a.R > 0 || a.G > 0 || a.B > 0 {
							dilatedEdgeCount++
						}
					}
				}
				if opaque < 16 {
					t.Fatalf("hemi cell (%d,%d) has too few opaque pixels: %d", col, row, opaque)
				}
				if minDepth == 0 || maxDepth == 255 {
					t.Fatalf("hemi cell (%d,%d) depth range [%d, %d] should lie strictly inside (0, 255)", col, row, minDepth, maxDepth)
				}
			}
		}
		if dilatedEdgeCount < 100 {
			t.Fatalf("expected alpha-edge RGB dilation on transparent fringe pixels, got %d", dilatedEdgeCount)
		}

		// Check front (+Z) cell: OctahedralEncode((0,0,1), Hemi) == (1, 0) -> cell (7, 0).
		// Canopy center should be bright red with normal ≈ (0, 0, +1) -> (128, 128, 255).
		frontX := 7*atlas.CellSize + atlas.CellSize/2
		frontY := 0*atlas.CellSize + atlas.CellSize/2 - 4
		frontAlb := atlas.Albedo.NRGBAAt(frontX, frontY)
		frontND := atlas.NormalDepth.NRGBAAt(frontX, frontY)
		if frontAlb.A < 250 || frontAlb.R < 200 || frontAlb.G > 100 || frontAlb.B > 100 {
			t.Fatalf("+Z cell canopy albedo = %+v, want bright red opaque", frontAlb)
		}
		if frontND.B < 240 {
			t.Fatalf("+Z cell canopy normal+depth = %+v, want B ≈ 255 (+Z normal)", frontND)
		}

		// Check right (+X) cell: OctahedralEncode((1,0,0), Hemi) == (1, 1) -> cell (7, 7).
		rightX := 7*atlas.CellSize + atlas.CellSize/2
		rightY := 7*atlas.CellSize + atlas.CellSize/2 - 4
		rightAlb := atlas.Albedo.NRGBAAt(rightX, rightY)
		rightND := atlas.NormalDepth.NRGBAAt(rightX, rightY)
		if rightAlb.A < 250 || rightAlb.G < 200 || rightAlb.R > 100 || rightAlb.B > 100 {
			t.Fatalf("+X cell canopy albedo = %+v, want bright green opaque", rightAlb)
		}
		if rightND.R < 240 {
			t.Fatalf("+X cell canopy normal+depth = %+v, want R ≈ 255 (+X normal)", rightND)
		}
	})

	t.Run("Full6x6", func(t *testing.T) {
		atlas, err := render3d.BakeImpostor(parts, render3d.ImpostorBakeOptions{
			Mode:     render3d.ImpostorFullOctahedral,
			GridSize: 6,
			CellSize: 24,
		})
		if err != nil {
			t.Fatalf("BakeImpostor full 6x6: %v", err)
		}
		if err := atlas.Validate(); err != nil {
			t.Fatalf("full atlas.Validate(): %v", err)
		}
		// Corner (0, 0) in full-octahedral encodes -Y (looking from below) -> magenta canopy bottom face.
		cx := atlas.CellSize / 2
		cy := atlas.CellSize / 2
		botAlb := atlas.Albedo.NRGBAAt(cx, cy)
		botND := atlas.NormalDepth.NRGBAAt(cx, cy)
		if botAlb.A < 250 || botAlb.R < 200 || botAlb.B < 200 || botAlb.G > 100 {
			t.Fatalf("-Y full-octahedral corner albedo = %+v, want bright magenta opaque", botAlb)
		}
		if botND.G > 20 {
			t.Fatalf("-Y full-octahedral corner normal+depth = %+v, want G ≈ 0 (-Y normal)", botND)
		}
	})

	t.Run("ValidationErrors", func(t *testing.T) {
		if _, err := render3d.BakeImpostor(nil, render3d.ImpostorBakeOptions{}); !errors.Is(err, render3d.ErrInvalidImpostor) {
			t.Fatalf("empty parts err = %v, want ErrInvalidImpostor", err)
		}
		if _, err := render3d.BakeImpostor(parts, render3d.ImpostorBakeOptions{GridSize: 1}); !errors.Is(err, render3d.ErrInvalidImpostor) {
			t.Fatalf("gridSize=1 err = %v, want ErrInvalidImpostor", err)
		}
		if _, err := render3d.BakeImpostor(parts, render3d.ImpostorBakeOptions{GridSize: 16, CellSize: 512}); !errors.Is(err, render3d.ErrInvalidImpostor) {
			t.Fatalf("oversized atlas err = %v, want ErrInvalidImpostor", err)
		}
		if _, err := render3d.BakeImpostor(parts, render3d.ImpostorBakeOptions{Mode: render3d.ImpostorMode(9)}); !errors.Is(err, render3d.ErrInvalidImpostor) {
			t.Fatalf("bad mode err = %v, want ErrInvalidImpostor", err)
		}
	})
}

func renderImpostorScene(t *testing.T, sr *gpu.SoftwareRenderer, ir *render3d.ImpostorRenderer, ga *render3d.GPUImpostorAtlas, instances []render3d.ImpostorInstance, params render3d.ImpostorDrawParams) *image.RGBA {
	t.Helper()
	dev := sr.Device()
	ir.BeginFrame()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	if err := ir.Draw(pass, ga, instances, params); err != nil {
		t.Fatalf("ImpostorRenderer.Draw: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("SoftwareRenderer error: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func countRGBBuckets(img *image.RGBA) (litPixels, redDom, greenDom, cyanDom int, totalLuma float64) {
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			if c.R > 15 || c.G > 15 || c.B > 15 {
				litPixels++
				totalLuma += 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
				if int(c.R) > int(c.G)+40 && int(c.R) > int(c.B)+40 {
					redDom++
				}
				if int(c.G) > int(c.R)+40 && int(c.G) > int(c.B)+40 {
					greenDom++
				}
				if int(c.G) > int(c.R)+30 && int(c.B) > int(c.R)+30 {
					cyanDom++
				}
			}
		}
	}
	return litPixels, redDom, greenDom, cyanDom, totalLuma
}

func TestImpostorRendererMultiAngleLightingFogAndDither(t *testing.T) {
	parts := buildAsymmetricTreeProp()
	atlas, err := render3d.BakeImpostor(parts, render3d.ImpostorBakeOptions{
		Mode:     render3d.ImpostorHemiOctahedral,
		GridSize: 8,
		CellSize: 32,
	})
	if err != nil {
		t.Fatalf("BakeImpostor: %v", err)
	}

	const w, h = 96, 96
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	root := core.NewRoot(core.RootOptions{})
	t.Cleanup(root.Dispose)
	cx := root.Child()

	ir, err := render3d.NewImpostorRenderer(cx, dev, render3d.ImpostorRendererOptions{
		Label:       "test.impostor",
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewImpostorRenderer: %v", err)
	}
	ga, err := render3d.NewGPUImpostorAtlas(cx, dev, ir.AtlasLayout(), atlas, render3d.ImpostorAtlasUpload{
		Label: "test.tree",
	})
	if err != nil {
		t.Fatalf("NewGPUImpostorAtlas: %v", err)
	}

	target := atlas.BoundsCenter
	makeCam := func(pos math3d.Vec3) *scene3d.Camera {
		c := scene3d.NewPerspectiveCamera(pos, math3d.DegToRad(45), 1, 0.1, 100)
		c.LookAt(target, math3d.Vec3Up())
		return c
	}
	inst := []render3d.ImpostorInstance{{Position: math3d.Vec3Zero(), Scale: 1, Fade: 1}}

	baseLights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.4, Y: -0.6, Z: -0.7}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 2.5,
		}},
	}

	// 1. Front (+Z): predominantly red canopy.
	frontImg := renderImpostorScene(t, sr, ir, ga, inst, render3d.ImpostorDrawParams{
		Camera: makeCam(target.Add(math3d.Vec3{Z: 5.5})),
		Lights: baseLights,
	})
	frontLit, frontRed, frontGreen, _, frontLuma := countRGBBuckets(frontImg)
	if frontLit < 300 || frontRed < 200 || frontRed <= frontGreen*3 {
		t.Fatalf("front view expected red canopy: lit=%d red=%d green=%d", frontLit, frontRed, frontGreen)
	}

	// 2. Right (+X): predominantly green canopy.
	rightImg := renderImpostorScene(t, sr, ir, ga, inst, render3d.ImpostorDrawParams{
		Camera: makeCam(target.Add(math3d.Vec3{X: 5.5})),
		Lights: baseLights,
	})
	rightLit, rightRed, rightGreen, _, _ := countRGBBuckets(rightImg)
	if rightLit < 300 || rightGreen < 200 || rightGreen <= rightRed*3 {
		t.Fatalf("right view expected green canopy: lit=%d red=%d green=%d", rightLit, rightRed, rightGreen)
	}

	// 3. 45-degree diagonal (+X, +Z): sees both red and green faces smoothly.
	diagImg := renderImpostorScene(t, sr, ir, ga, inst, render3d.ImpostorDrawParams{
		Camera: makeCam(target.Add(math3d.Vec3{X: 4.0, Y: 0.5, Z: 4.0})),
		Lights: baseLights,
	})
	diagLit, diagRed, diagGreen, _, _ := countRGBBuckets(diagImg)
	if diagLit < 300 || diagRed < 50 || diagGreen < 50 {
		t.Fatalf("45-deg diagonal expected both red & green faces: lit=%d red=%d green=%d", diagLit, diagRed, diagGreen)
	}

	// 4. Elevated (+Y, +Z): sees cyan top face.
	elevImg := renderImpostorScene(t, sr, ir, ga, inst, render3d.ImpostorDrawParams{
		Camera: makeCam(target.Add(math3d.Vec3{Y: 5.0, Z: 2.2})),
		Lights: baseLights,
	})
	elevLit, _, _, elevCyan, _ := countRGBBuckets(elevImg)
	if elevLit < 300 || elevCyan < 100 {
		t.Fatalf("elevated view expected cyan top face: lit=%d cyan=%d", elevLit, elevCyan)
	}

	// 5. Directional lighting responsiveness: front light vs back light on +Z view.
	backLitImg := renderImpostorScene(t, sr, ir, ga, inst, render3d.ImpostorDrawParams{
		Camera: makeCam(target.Add(math3d.Vec3{Z: 5.5})),
		Lights: render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}, Intensity: 1},
			Directional: []render3d.DirectionalLight{{
				Direction: math3d.Vec3{Z: 1}, // shining from -Z toward +Z (back-lit)
				Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity: 2.5,
			}},
		},
	})
	_, _, _, _, backLuma := countRGBBuckets(backLitImg)
	if !(frontLuma > backLuma*1.8) {
		t.Fatalf("lighting not responsive to surface normals: frontLuma=%.1f backLuma=%.1f", frontLuma, backLuma)
	}

	// 6. Fog blending: strong blue fog tints the impostor toward blue.
	fogImg := renderImpostorScene(t, sr, ir, ga, inst, render3d.ImpostorDrawParams{
		Camera: makeCam(target.Add(math3d.Vec3{Z: 5.5})),
		Lights: baseLights,
		Fog: render3d.Fog{
			Mode:       render3d.FogLinear,
			Color:      math3d.Vec3{X: 0.05, Y: 0.2, Z: 0.9},
			Start:      1.0,
			End:        6.0,
			MaxOpacity: 0.95,
		},
	})
	var fogBlueSum, frontBlueSum float64
	for y := range h {
		for x := range w {
			if c := frontImg.RGBAAt(x, y); c.R > 15 || c.G > 15 || c.B > 15 {
				frontBlueSum += float64(c.B)
				fogBlueSum += float64(fogImg.RGBAAt(x, y).B)
			}
		}
	}
	if !(fogBlueSum > frontBlueSum*2.0) {
		t.Fatalf("fog did not tint impostor toward blue: frontBlue=%.1f fogBlue=%.1f", frontBlueSum, fogBlueSum)
	}

	// 7. Complementary Bayer dithering (#4290): Fade=0.5 normal vs DitherInvert=true cover disjoint halves.
	ditherNormal := renderImpostorScene(t, sr, ir, ga, []render3d.ImpostorInstance{{Position: math3d.Vec3Zero(), Scale: 1, Fade: 0.5, DitherInvert: false}}, render3d.ImpostorDrawParams{
		Camera: makeCam(target.Add(math3d.Vec3{Z: 5.5})),
		Lights: baseLights,
	})
	ditherInvert := renderImpostorScene(t, sr, ir, ga, []render3d.ImpostorInstance{{Position: math3d.Vec3Zero(), Scale: 1, Fade: 0.5, DitherInvert: true}}, render3d.ImpostorDrawParams{
		Camera: makeCam(target.Add(math3d.Vec3{Z: 5.5})),
		Lights: baseLights,
	})
	var nCount, iCount, overlap int
	for y := range h {
		for x := range w {
			cn := ditherNormal.RGBAAt(x, y)
			ci := ditherInvert.RGBAAt(x, y)
			hn := cn.R > 15 || cn.G > 15 || cn.B > 15
			hi := ci.R > 15 || ci.G > 15 || ci.B > 15
			if hn {
				nCount++
			}
			if hi {
				iCount++
			}
			if hn && hi {
				overlap++
			}
		}
	}
	if nCount < frontLit/3 || iCount < frontLit/3 || overlap != 0 {
		t.Fatalf("complementary Bayer dither failed: full=%d normal=%d invert=%d overlap=%d", frontLit, nCount, iCount, overlap)
	}
	if nCount+iCount != frontLit {
		t.Fatalf("complementary Bayer dither union (%d) != full silhouette (%d)", nCount+iCount, frontLit)
	}
}

func TestImpostorRenderer10000InstancesSingleDrawCallAndZeroLeaks(t *testing.T) {
	parts := buildAsymmetricTreeProp()
	atlas, err := render3d.BakeImpostor(parts, render3d.ImpostorBakeOptions{
		Mode:     render3d.ImpostorHemiOctahedral,
		GridSize: 4,
		CellSize: 16,
	})
	if err != nil {
		t.Fatalf("BakeImpostor: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	root := core.NewRoot(core.RootOptions{})
	t.Cleanup(root.Dispose)
	cx := root.Child()
	ir, err := render3d.NewImpostorRenderer(cx, dev, render3d.ImpostorRendererOptions{
		Label:           "stress10k",
		ColorFormat:     dev.SurfaceFormat(),
		DepthFormat:     gpu.FormatDepth24Plus,
		InitialCapacity: 128,
	})
	if err != nil {
		t.Fatalf("NewImpostorRenderer: %v", err)
	}
	ga, err := render3d.NewGPUImpostorAtlas(cx, dev, ir.AtlasLayout(), atlas, render3d.ImpostorAtlasUpload{
		Label: "stress10k.atlas",
	})
	if err != nil {
		t.Fatalf("NewGPUImpostorAtlas: %v", err)
	}

	const count = 10000
	instances := make([]render3d.ImpostorInstance, count)
	for i := range instances {
		row := i / 100
		col := i % 100
		instances[i] = render3d.ImpostorInstance{
			Position: math3d.Vec3{X: float32(col-50) * 3.0, Y: 0, Z: -float32(row)*3.0 - 10},
			Rotation: math3d.QuatFromAxisAngle(math3d.Vec3Up(), float32(i)*0.17),
			Scale:    1.0,
			Fade:     1.0,
		}
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 12, Z: 15}, math3d.DegToRad(55), 1, 0.5, 500)
	cam.LookAt(math3d.Vec3{X: 0, Y: 2, Z: -40}, math3d.Vec3Up())
	params := render3d.ImpostorDrawParams{
		Camera: cam,
		Lights: render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Intensity: 1},
			Directional: []render3d.DirectionalLight{{
				Direction: math3d.Vec3{X: -0.3, Y: -0.8, Z: -0.5}.Norm(),
				Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity: 2.0,
			}},
		},
	}

	img := renderImpostorScene(t, sr, ir, ga, instances, params)
	if ir.FrameDrawCalls() != 1 {
		t.Fatalf("FrameDrawCalls() = %d, want 1 for 10,000 instances", ir.FrameDrawCalls())
	}
	if ir.LastInstanceCount() != count {
		t.Fatalf("LastInstanceCount() = %d, want %d", ir.LastInstanceCount(), count)
	}
	lit, _, _, _, _ := countRGBBuckets(img)
	if lit < 20 {
		t.Fatalf("expected visible forest pixels from 10,000 instances, got %d", lit)
	}

	// Disposing the owning scope must close both renderer and atlas and leave ZERO resource leaks.
	cx.Dispose()
	if ir.Valid() || ga.Valid() {
		t.Fatalf("expected Valid() == false after scope disposal: ir=%v ga=%v", ir.Valid(), ga.Valid())
	}
	if err := ir.Close(); err != nil {
		t.Fatalf("idempotent Close after dispose: %v", err)
	}
	if err := ga.Close(); err != nil {
		t.Fatalf("idempotent atlas Close after dispose: %v", err)
	}

	// Disposed scope must be rejected by constructors.
	if _, err := render3d.NewImpostorRenderer(cx, dev, render3d.ImpostorRendererOptions{}); !errors.Is(err, render3d.ErrInvalidImpostor) {
		t.Fatalf("disposed scope NewImpostorRenderer = %v, want ErrInvalidImpostor", err)
	}
	if _, err := render3d.NewGPUImpostorAtlas(cx, dev, nil, atlas, render3d.ImpostorAtlasUpload{}); !errors.Is(err, render3d.ErrInvalidImpostor) {
		t.Fatalf("disposed scope NewGPUImpostorAtlas = %v, want ErrInvalidImpostor", err)
	}

	afterTexBytes, afterBufBytes := render3d.ResourceTotals()
	if afterTexBytes != baseTexBytes || afterBufBytes != baseBufBytes {
		t.Fatalf("GPU resource leak after scope disposal: tex %d->%d buf %d->%d", baseTexBytes, afterTexBytes, baseBufBytes, afterBufBytes)
	}
}

func TestImpostorRendererDynamicGrowAndMultiCameraSameEncoder(t *testing.T) {
	parts := buildAsymmetricTreeProp()
	atlas, err := render3d.BakeImpostor(parts, render3d.ImpostorBakeOptions{
		Mode:     render3d.ImpostorHemiOctahedral,
		GridSize: 8,
		CellSize: 24,
	})
	if err != nil {
		t.Fatalf("BakeImpostor: %v", err)
	}

	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()
	root := core.NewRoot(core.RootOptions{})
	t.Cleanup(root.Dispose)
	cx := root.Child()

	rtA, err := dev.CreateRenderTarget(cx, gpu.RenderTargetDesc{
		Label:       "camA",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget A: %v", err)
	}
	rtB, err := dev.CreateRenderTarget(cx, gpu.RenderTargetDesc{
		Label:       "camB",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget B: %v", err)
	}

	// Start with tiny capacity (2) so the second draw in the SAME encoder triggers instance buffer growth and retirement.
	ir, err := render3d.NewImpostorRenderer(cx, dev, render3d.ImpostorRendererOptions{
		Label:           "multicam",
		ColorFormat:     gpu.FormatRGBA8Unorm,
		DepthFormat:     gpu.FormatDepth24Plus,
		InitialCapacity: 2,
	})
	if err != nil {
		t.Fatalf("NewImpostorRenderer: %v", err)
	}
	ga, err := render3d.NewGPUImpostorAtlas(cx, dev, ir.AtlasLayout(), atlas, render3d.ImpostorAtlasUpload{Label: "multicam.atlas"})
	if err != nil {
		t.Fatalf("NewGPUImpostorAtlas: %v", err)
	}

	target := atlas.BoundsCenter
	camFront := scene3d.NewPerspectiveCamera(target.Add(math3d.Vec3{Z: 5.5}), math3d.DegToRad(45), 1, 0.1, 100)
	camFront.LookAt(target, math3d.Vec3Up())
	camRight := scene3d.NewPerspectiveCamera(target.Add(math3d.Vec3{X: 5.5}), math3d.DegToRad(45), 1, 0.1, 100)
	camRight.LookAt(target, math3d.Vec3Up())

	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 2.0,
		}},
	}

	// Build 12 instances for Pass B (exceeds InitialCapacity=2 -> retires old instance buffer instead of closing mid-encoder).
	manyInst := make([]render3d.ImpostorInstance, 12)
	manyInst[0] = render3d.ImpostorInstance{Position: math3d.Vec3Zero(), Scale: 1, Fade: 1}
	for i := 1; i < len(manyInst); i++ {
		manyInst[i] = render3d.ImpostorInstance{Position: math3d.Vec3{X: -30, Y: 0, Z: -30}, Scale: 1, Fade: 1}
	}

	ir.BeginFrame()
	enc := dev.BeginEncoder()

	// Pass A: Camera looking at +Z (red front) with 1 instance in initial buffer.
	passA := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    rtA.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      rtA.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	if err := ir.Draw(passA, ga, []render3d.ImpostorInstance{{Position: math3d.Vec3Zero(), Scale: 1, Fade: 1}}, render3d.ImpostorDrawParams{
		Camera: camFront,
		Lights: lights,
	}); err != nil {
		t.Fatalf("Draw A: %v", err)
	}
	passA.End()

	// Pass B in the SAME encoder: Camera looking at +X (green right) with 12 instances (grows buffer!).
	passB := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    rtB.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      rtB.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1.0,
		},
	})
	if err := ir.Draw(passB, ga, manyInst, render3d.ImpostorDrawParams{
		Camera: camRight,
		Lights: lights,
	}); err != nil {
		t.Fatalf("Draw B: %v", err)
	}
	passB.End()

	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("SoftwareRenderer multi-camera encoder error: %v", err)
	}
	if ir.FrameDrawCalls() != 2 {
		t.Fatalf("FrameDrawCalls() = %d, want 2", ir.FrameDrawCalls())
	}
	if ir.InstanceCapacity() < 12 {
		t.Fatalf("InstanceCapacity() = %d, want >= 12 after grow", ir.InstanceCapacity())
	}

	readRT := func(rt *gpu.RenderTarget) *image.RGBA {
		var img *image.RGBA
		var readErr error
		dev.ReadTexture(rt.Color, gpu.TextureRegion{Width: w, Height: h}, func(b []byte, err error) {
			readErr = err
			if err == nil {
				img = image.NewRGBA(image.Rect(0, 0, w, h))
				copy(img.Pix, b)
			}
		})
		if readErr != nil || img == nil {
			t.Fatalf("ReadTexture: %v", readErr)
		}
		return img
	}

	imgA := readRT(rtA)
	imgB := readRT(rtB)
	_, redA, greenA, _, _ := countRGBBuckets(imgA)
	_, redB, greenB, _, _ := countRGBBuckets(imgB)
	if redA < 100 || redA <= greenA*2 {
		t.Fatalf("Pass A (front cam) was clobbered or missing: red=%d green=%d", redA, greenA)
	}
	if greenB < 100 || greenB <= redB*2 {
		t.Fatalf("Pass B (right cam) was clobbered or missing: red=%d green=%d", redB, greenB)
	}

	// BeginFrame releases retired buffers; disposing scope frees all resources with zero leaks.
	_, bufBeforeRetire := render3d.ResourceTotals()
	ir.BeginFrame()
	_, bufAfterRetire := render3d.ResourceTotals()
	if bufAfterRetire >= bufBeforeRetire {
		t.Fatalf("expected BeginFrame to release retired instance buffer: before=%d after=%d", bufBeforeRetire, bufAfterRetire)
	}

	cx.Dispose()
	afterTexBytes, afterBufBytes := render3d.ResourceTotals()
	if afterTexBytes != baseTexBytes || afterBufBytes != baseBufBytes {
		t.Fatalf("GPU resource leak after multi-cam test: tex %d->%d buf %d->%d", baseTexBytes, afterTexBytes, baseBufBytes, afterBufBytes)
	}
}

func TestImpostorRendererSRGBTargetAppliesExposureAndToneMapWithoutDoubleGamma(t *testing.T) {
	// Flat white quad facing +Z with constant known linear albedo (0.5, 0.5, 0.5).
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	part := render3d.DefaultImpostorBakePart(quad)
	part.BaseColor = [4]float32{0.5, 0.5, 0.5, 1}
	part.DoubleSided = true
	atlas, err := render3d.BakeImpostor([]render3d.ImpostorBakePart{part}, render3d.ImpostorBakeOptions{
		Mode:     render3d.ImpostorHemiOctahedral,
		GridSize: 4,
		CellSize: 16,
	})
	if err != nil {
		t.Fatalf("BakeImpostor: %v", err)
	}

	const w, h = 48, 48
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	root := core.NewRoot(core.RootOptions{})
	t.Cleanup(root.Dispose)
	cx := root.Child()

	rtSRGB, err := dev.CreateRenderTarget(cx, gpu.RenderTargetDesc{
		Label:       "srgb.rt",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatBGRA8UnormSRGB,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget BGRA8UnormSrgb: %v", err)
	}
	rtUNORM, err := dev.CreateRenderTarget(cx, gpu.RenderTargetDesc{
		Label:       "unorm.rt",
		Width:       w,
		Height:      h,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget RGBA8Unorm: %v", err)
	}

	irSRGB, err := render3d.NewImpostorRenderer(cx, dev, render3d.ImpostorRendererOptions{
		Label:       "srgb.ir",
		ColorFormat: gpu.FormatBGRA8UnormSRGB,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewImpostorRenderer sRGB: %v", err)
	}
	gaSRGB, err := render3d.NewGPUImpostorAtlas(cx, dev, irSRGB.AtlasLayout(), atlas, render3d.ImpostorAtlasUpload{Label: "srgb.atlas"})
	if err != nil {
		t.Fatalf("NewGPUImpostorAtlas sRGB: %v", err)
	}

	irUNORM, err := render3d.NewImpostorRenderer(cx, dev, render3d.ImpostorRendererOptions{
		Label:       "unorm.ir",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewImpostorRenderer UNORM: %v", err)
	}
	gaUNORM, err := render3d.NewGPUImpostorAtlas(cx, dev, irUNORM.AtlasLayout(), atlas, render3d.ImpostorAtlasUpload{Label: "unorm.atlas"})
	if err != nil {
		t.Fatalf("NewGPUImpostorAtlas UNORM: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(45), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	inst := []render3d.ImpostorInstance{{Position: math3d.Vec3Zero(), Scale: 1, Fade: 1}}

	renderCenter := func(ir *render3d.ImpostorRenderer, ga *render3d.GPUImpostorAtlas, rt *gpu.RenderTarget, params render3d.ImpostorDrawParams) uint8 {
		ir.BeginFrame()
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				Texture:    rt.Color,
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture:      rt.Depth,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1.0,
			},
		})
		if err := ir.Draw(pass, ga, inst, params); err != nil {
			t.Fatalf("ir.Draw: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("SoftwareRenderer: %v", err)
		}
		var centerG uint8
		var readErr error
		dev.ReadTexture(rt.Color, gpu.TextureRegion{Width: w, Height: h}, func(b []byte, err error) {
			readErr = err
			if err == nil {
				off := ((h / 2) * w + (w / 2)) * 4
				centerG = b[off+1]
			}
		})
		if readErr != nil {
			t.Fatalf("ReadTexture: %v", readErr)
		}
		return centerG
	}

	// Compare exposure=0.25 vs exposure=2.0 with Reinhard tone map on BGRA8UnormSrgb target,
	// and verify BGRA8UnormSrgb matches RGBA8Unorm display output without double gamma.
	paramsLow := render3d.ImpostorDrawParams{Camera: cam, Unlit: true, Exposure: 0.25, ToneMap: 1}
	paramsHigh := render3d.ImpostorDrawParams{Camera: cam, Unlit: true, Exposure: 2.0, ToneMap: 1}

	srgbLow := renderCenter(irSRGB, gaSRGB, rtSRGB, paramsLow)
	srgbHigh := renderCenter(irSRGB, gaSRGB, rtSRGB, paramsHigh)
	unormHigh := renderCenter(irUNORM, gaUNORM, rtUNORM, paramsHigh)

	if srgbHigh <= srgbLow+40 {
		t.Fatalf("BGRA8UnormSrgb skipped Exposure/ToneMap: low=%d high=%d", srgbLow, srgbHigh)
	}
	diff := int(srgbHigh) - int(unormHigh)
	if diff < 0 {
		diff = -diff
	}
	if diff > 4 {
		t.Fatalf("BGRA8UnormSrgb (%d) diverged from RGBA8Unorm (%d) — possible double gamma or skipped tonemap", srgbHigh, unormHigh)
	}
}

func TestBakeImpostorTangentNormalMapSignAndMirroredSubmeshAndOverflow(t *testing.T) {
	// Standard glTF upright quad facing +Z: BL=(-1,-1,0) uv=(0,1), BR=(1,-1,0) uv=(1,1), TR=(1,1,0) uv=(1,0), TL=(-1,1,0) uv=(0,0).
	// In glTF 2.0 / render3d tangent space, normal-map +Y (green=255) tilts toward -V = +Y (upward).
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	t.Run("NormalMapPlusYMatchesGLTF", func(t *testing.T) {
		// Tangent-space normal tilted +Y: (0, +0.707, +0.707) -> RGB (128, 218, 218).
		nmap := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for y := range 4 {
			for x := range 4 {
				nmap.SetNRGBA(x, y, color.NRGBA{R: 128, G: 218, B: 218, A: 255})
			}
		}
		part := render3d.DefaultImpostorBakePart(quad)
		part.NormalTexture = nmap
		part.NormalScale = 1
		atlas, err := render3d.BakeImpostor([]render3d.ImpostorBakePart{part}, render3d.ImpostorBakeOptions{
			Mode:     render3d.ImpostorHemiOctahedral,
			GridSize: 4,
			CellSize: 16,
		})
		if err != nil {
			t.Fatalf("BakeImpostor normal map: %v", err)
		}
		// +Z view is cell (3, 0) in 4x4 hemi-octahedral.
		cx := 3*atlas.CellSize + atlas.CellSize/2
		cy := 0*atlas.CellSize + atlas.CellSize/2
		nd := atlas.NormalDepth.NRGBAAt(cx, cy)
		ny := float32(nd.G)*(2.0/255.0) - 1.0
		nz := float32(nd.B)*(2.0/255.0) - 1.0
		if !(ny >= 0.5) || !(nz >= 0.5) {
			t.Fatalf("normal-map +Y green must tilt normal toward +Y (glTF -dP/dv): got ny=%.3f nz=%.3f raw=%+v", ny, nz, nd)
		}
	})

	t.Run("MirroredSubmeshSingleAndDoubleSided", func(t *testing.T) {
		mirrorXF := math3d.Scale(math3d.Vec3{X: -1, Y: 1, Z: 1})
		for _, tc := range []struct {
			name        string
			doubleSided bool
			withNormals bool
		}{
			{"single_sided_with_normals", false, true},
			{"single_sided_face_normals", false, false},
			{"double_sided_with_normals", true, true},
			{"double_sided_face_normals", true, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				m := quad
				if !tc.withNormals {
					m.Normals = nil
				}
				part := render3d.DefaultImpostorBakePart(m)
				part.Transform = mirrorXF
				part.DoubleSided = tc.doubleSided
				atlas, err := render3d.BakeImpostor([]render3d.ImpostorBakePart{part}, render3d.ImpostorBakeOptions{
					Mode:     render3d.ImpostorHemiOctahedral,
					GridSize: 4,
					CellSize: 16,
				})
				if err != nil {
					t.Fatalf("BakeImpostor mirrored: %v", err)
				}
				// Viewing from +Z (cell (3, 0)): front face must be visible (not back-face culled) with outward +Z normal!
				cx := 3*atlas.CellSize + atlas.CellSize/2
				cy := 0*atlas.CellSize + atlas.CellSize/2
				alb := atlas.Albedo.NRGBAAt(cx, cy)
				nd := atlas.NormalDepth.NRGBAAt(cx, cy)
				if alb.A < 250 {
					t.Fatalf("mirrored quad was culled from +Z: albedo=%+v", alb)
				}
				if nd.B < 240 {
					t.Fatalf("mirrored quad normal inverted: nd=%+v, want B ≈ 255 (+Z)", nd)
				}
			})
		}
	})

	t.Run("PostTransformOverflowRejected", func(t *testing.T) {
		bigMesh := quad
		bigMesh.Positions = []math3d.Vec3{
			{X: -1e20, Y: -1e20, Z: 0},
			{X: 1e20, Y: -1e20, Z: 0},
			{X: 1e20, Y: 1e20, Z: 0},
			{X: -1e20, Y: 1e20, Z: 0},
		}
		part := render3d.DefaultImpostorBakePart(bigMesh)
		part.Transform = math3d.Scale(math3d.Vec3{X: 1e20, Y: 1e20, Z: 1})
		if _, err := render3d.BakeImpostor([]render3d.ImpostorBakePart{part}, render3d.ImpostorBakeOptions{GridSize: 4, CellSize: 16}); !errors.Is(err, render3d.ErrInvalidImpostor) {
			t.Fatalf("post-transform float32 overflow err = %v, want ErrInvalidImpostor", err)
		}
	})
}
