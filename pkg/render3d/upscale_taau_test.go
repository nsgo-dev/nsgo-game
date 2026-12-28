package render3d_test

import (
	"encoding/binary"
	"errors"
	"image"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type upscaleNoopRecorder struct {
	pass gpu.RenderPass
}

func (r *upscaleNoopRecorder) BeginRenderPass(gpu.RenderPassDesc) *gpu.RenderPass {
	return &r.pass
}

// upscaleSceneWGSL draws colored 3D triangles through CameraWGSL.
const upscaleSceneWGSL = render3d.CameraWGSL + `
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	out.color = vec4<f32>(in.normal.x, in.normal.y, in.normal.z, 1.0);
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return in.color;
}
`

// upscaleRotatedEdgeMesh builds a full-screen background quad at z=-0.5 (dark)
// and a crisp rotated foreground quad at z=0.0 (bright) tilted by angleRad so
// its high-contrast boundary cuts diagonally across the center of the viewport.
func upscaleRotatedEdgeMesh(angleRad float64, fgColor, bgColor math3d.Vec3) render3d.Mesh {
	var m render3d.Mesh
	addQuad := func(p0, p1, p2, p3 math3d.Vec3, col math3d.Vec3) {
		base := uint32(len(m.Positions))
		m.Positions = append(m.Positions, p0, p1, p2, p3)
		for range 4 {
			m.Normals = append(m.Normals, col)
			m.UVs = append(m.UVs, math3d.Vec2{})
		}
		m.Indices = append(m.Indices, base, base+1, base+2, base, base+2, base+3)
	}

	// Background at z = -0.5.
	addQuad(
		math3d.Vec3{X: -2, Y: -2, Z: -0.5},
		math3d.Vec3{X: 2, Y: -2, Z: -0.5},
		math3d.Vec3{X: 2, Y: 2, Z: -0.5},
		math3d.Vec3{X: -2, Y: 2, Z: -0.5},
		bgColor,
	)

	// Rotated half-plane foreground quad covering the right side of the tilted edge.
	c := float32(math.Cos(angleRad))
	s := float32(math.Sin(angleRad))
	rot := func(x, y float32) math3d.Vec3 {
		return math3d.Vec3{X: x*c - y*s, Y: x*s + y*c, Z: 0.0}
	}
	addQuad(rot(0.0, -2.0), rot(2.0, -2.0), rot(2.0, 2.0), rot(0.0, 2.0), fgColor)
	return m
}

// upscaleStripeMesh builds a background quad plus thin diagonal stripes at z=0
// whose width approaches ~1.5 native pixels, strongly differentiating sub-pixel
// temporal super-resolution from single-frame spatial upscalers.
func upscaleStripeMesh(angleRad float64) render3d.Mesh {
	var m render3d.Mesh
	addQuad := func(p0, p1, p2, p3 math3d.Vec3, col math3d.Vec3) {
		base := uint32(len(m.Positions))
		m.Positions = append(m.Positions, p0, p1, p2, p3)
		for range 4 {
			m.Normals = append(m.Normals, col)
			m.UVs = append(m.UVs, math3d.Vec2{})
		}
		m.Indices = append(m.Indices, base, base+1, base+2, base, base+2, base+3)
	}
	addQuad(
		math3d.Vec3{X: -2, Y: -2, Z: -0.5},
		math3d.Vec3{X: 2, Y: -2, Z: -0.5},
		math3d.Vec3{X: 2, Y: 2, Z: -0.5},
		math3d.Vec3{X: -2, Y: 2, Z: -0.5},
		math3d.Vec3{X: 0.05, Y: 0.05, Z: 0.08},
	)
	c := float32(math.Cos(angleRad))
	s := float32(math.Sin(angleRad))
	rot := func(x, y float32) math3d.Vec3 {
		return math3d.Vec3{X: x*c - y*s, Y: x*s + y*c, Z: 0.0}
	}
	white := math3d.Vec3{X: 0.96, Y: 0.96, Z: 0.96}
	// Multiple narrow diagonal bars spanning the viewport.
	for i := -4; i <= 4; i++ {
		cx := float32(i) * 0.22
		hw := float32(0.032) // ~2px wide at 128px native, ~1px at 64px sub-res
		addQuad(rot(cx-hw, -2.0), rot(cx+hw, -2.0), rot(cx+hw, 2.0), rot(cx-hw, 2.0), white)
	}
	return m
}

// upscaleMovingBoxMesh draws a dark blue background at z=-0.5 and a bright red
// foreground square centered at (cx, cy) with half-extent halfSize at z=0.2.
func upscaleMovingBoxMesh(cx, cy, halfSize float32, fg, bg math3d.Vec3) render3d.Mesh {
	var m render3d.Mesh
	addQuad := func(p0, p1, p2, p3 math3d.Vec3, col math3d.Vec3) {
		base := uint32(len(m.Positions))
		m.Positions = append(m.Positions, p0, p1, p2, p3)
		for range 4 {
			m.Normals = append(m.Normals, col)
			m.UVs = append(m.UVs, math3d.Vec2{})
		}
		m.Indices = append(m.Indices, base, base+1, base+2, base, base+2, base+3)
	}
	addQuad(
		math3d.Vec3{X: -2, Y: -2, Z: -0.5},
		math3d.Vec3{X: 2, Y: -2, Z: -0.5},
		math3d.Vec3{X: 2, Y: 2, Z: -0.5},
		math3d.Vec3{X: -2, Y: 2, Z: -0.5},
		bg,
	)
	addQuad(
		math3d.Vec3{X: cx - halfSize, Y: cy - halfSize, Z: 0.2},
		math3d.Vec3{X: cx + halfSize, Y: cy - halfSize, Z: 0.2},
		math3d.Vec3{X: cx + halfSize, Y: cy + halfSize, Z: 0.2},
		math3d.Vec3{X: cx - halfSize, Y: cy + halfSize, Z: 0.2},
		fg,
	)
	return m
}

func upscaleMakeScenePipeline(t *testing.T, dev *gpu.Device, camLayout *gpu.BindGroupLayout, colorFmt, depthFmt gpu.TextureFormat, reversedZ bool) *gpu.Pipeline {
	t.Helper()
	mod, err := gpu.CompileWGSL(upscaleSceneWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL upscale scene: %v", err)
	}
	var ds *gpu.DepthStencilState
	if depthFmt != gpu.FormatUndefined {
		cmp := gpu.CompareLess
		if reversedZ {
			cmp = gpu.CompareGreater
		}
		ds = &gpu.DepthStencilState{
			Format:       depthFmt,
			DepthWrite:   true,
			DepthCompare: cmp,
		}
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "upscale-test-scene",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{camLayout},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
		DepthStencil:  ds,
		Targets:       []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline upscale scene: %v", err)
	}
	t.Cleanup(func() { _ = pipe.Close() })
	return pipe
}

func upscaleRMSE(a, b *image.RGBA, margin int) float64 {
	bounds := a.Bounds()
	var sum float64
	var count int
	for y := bounds.Min.Y + margin; y < bounds.Max.Y-margin; y++ {
		for x := bounds.Min.X + margin; x < bounds.Max.X-margin; x++ {
			ca := a.RGBAAt(x, y)
			cb := b.RGBAAt(x, y)
			dr := float64(ca.R) - float64(cb.R)
			dg := float64(ca.G) - float64(cb.G)
			db := float64(ca.B) - float64(cb.B)
			sum += (dr*dr + dg*dg + db*db) / 3.0
			count++
		}
	}
	if count == 0 {
		return 0
	}
	return math.Sqrt(sum / float64(count))
}

func upscaleReadRawTex(t *testing.T, dev *gpu.Device, tex *gpu.Texture) []byte {
	t.Helper()
	d := tex.Desc()
	var raw []byte
	var readErr error
	done := false
	dev.ReadTexture(tex, gpu.TextureRegion{Width: d.Width, Height: d.Height}, func(b []byte, err error) {
		readErr = err
		if len(b) > 0 {
			raw = append([]byte(nil), b...)
		}
		done = true
	})
	if !done {
		t.Fatal("ReadTexture callback did not run synchronously")
	}
	if readErr != nil {
		t.Fatalf("ReadTexture: %v", readErr)
	}
	return raw
}

func upscaleReadRGBA8Tex(t *testing.T, dev *gpu.Device, tex *gpu.Texture) *image.RGBA {
	t.Helper()
	d := tex.Desc()
	raw := upscaleReadRawTex(t, dev, tex)
	img := image.NewRGBA(image.Rect(0, 0, int(d.Width), int(d.Height)))
	copy(img.Pix, raw)
	return img
}

func upscaleEncodeFloat16(f float32) uint16 {
	bits := math.Float32bits(f)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xff) - 127 + 15
	mant := bits & 0x7fffff
	if exp <= 0 {
		return sign
	}
	if exp >= 31 {
		return sign | 0x7c00
	}
	return sign | uint16(exp<<10) | uint16(mant>>13)
}

func upscaleDecodeFloat16(h uint16) float32 {
	sign := uint32(h&0x8000) << 16
	exp := int((h >> 10) & 0x1f)
	mant := uint32(h & 0x03ff)
	if exp == 0 {
		if mant == 0 {
			return math.Float32frombits(sign)
		}
		// Subnormal
		f := float32(mant) / float32(1<<10) * float32(math.Pow(2, -14))
		if sign != 0 {
			return -f
		}
		return f
	}
	if exp == 31 {
		return math.Float32frombits(sign | 0x7f800000 | (mant << 13))
	}
	return math.Float32frombits(sign | uint32(exp-15+127)<<23 | (mant << 13))
}

func TestHaltonJitterAndMipLODBias(t *testing.T) {
	// Halton base 2 / base 3 centered in [-0.5, 0.5] with 1-based indexing.
	j0x, j0y := render3d.HaltonJitter2D(0, 8)
	if !(math.Abs(float64(j0x-0.0)) <= 1e-6) || !(math.Abs(float64(j0y-(1.0/3.0-0.5))) <= 1e-6) {
		t.Fatalf("HaltonJitter2D(0, 8) = (%g, %g), want (0, %g)", j0x, j0y, 1.0/3.0-0.5)
	}
	j1x, j1y := render3d.HaltonJitter2D(1, 8)
	if !(math.Abs(float64(j1x-(-0.25))) <= 1e-6) || !(math.Abs(float64(j1y-(2.0/3.0-0.5))) <= 1e-6) {
		t.Fatalf("HaltonJitter2D(1, 8) = (%g, %g), want (-0.25, %g)", j1x, j1y, 2.0/3.0-0.5)
	}
	// Periodicity wraps cleanly at phaseCount.
	j8x, j8y := render3d.HaltonJitter2D(8, 8)
	if j8x != j0x || j8y != j0y {
		t.Fatalf("HaltonJitter2D(8, 8) = (%g, %g), want wrap to frame 0 (%g, %g)", j8x, j8y, j0x, j0y)
	}
	// Default phaseCount when <= 0.
	defX, defY := render3d.HaltonJitter2D(0, 0)
	if defX != j0x || defY != j0y {
		t.Fatalf("HaltonJitter2D(0, 0) = (%g, %g), want (%g, %g)", defX, defY, j0x, j0y)
	}
	// Bounds check over 64 frames.
	for i := range uint64(64) {
		x, y := render3d.HaltonJitter2D(i, 32)
		if !(x >= -0.5) || !(x <= 0.5) || !(y >= -0.5) || !(y <= 0.5) {
			t.Fatalf("HaltonJitter2D(%d, 32) = (%g, %g) outside [-0.5, 0.5]", i, x, y)
		}
	}

	// Phase count follows FSR2 ceil(8 / scale^2), min 8.
	if got := render3d.JitterPhaseCount(1.0); got != 8 {
		t.Fatalf("JitterPhaseCount(1.0) = %d, want 8", got)
	}
	if got := render3d.JitterPhaseCount(0.67); got != 18 {
		t.Fatalf("JitterPhaseCount(0.67) = %d, want 18", got)
	}
	if got := render3d.JitterPhaseCount(0.5); got != 32 {
		t.Fatalf("JitterPhaseCount(0.5) = %d, want 32", got)
	}

	// MIP LOD bias: log2(scale) when < 1.0, 0 at native scale.
	if got := render3d.MipLODBiasForScale(1.0); got != 0 {
		t.Fatalf("MipLODBiasForScale(1.0) = %g, want 0", got)
	}
	if got := render3d.MipLODBiasForScale(0.5); !(math.Abs(float64(got-(-1.0))) <= 1e-6) {
		t.Fatalf("MipLODBiasForScale(0.5) = %g, want -1.0", got)
	}
	if got := render3d.MipLODBiasForScale(0.25); !(math.Abs(float64(got-(-2.0))) <= 1e-6) {
		t.Fatalf("MipLODBiasForScale(0.25) = %g, want -2.0", got)
	}

	// DynamicResolutionTarget MipLODBias, JitterOffset, ApplyJitter.
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	target, err := render3d.NewDynamicResolutionTarget(nil, sr.Device(), render3d.DynamicResolutionTargetOptions{
		Config: render3d.DynamicResolutionConfig{
			MinScale:     0.5,
			MaxScale:     1.0,
			InitialScale: 0.5,
			Filter:       render3d.DynamicResolutionTAAU,
		},
	})
	if err != nil {
		t.Fatalf("NewDynamicResolutionTarget: %v", err)
	}
	t.Cleanup(func() { _ = target.Close() })

	if got := target.MipLODBias(); !(math.Abs(float64(got-(-1.0))) <= 1e-6) {
		t.Fatalf("target.MipLODBias() at 0.5 = %g, want -1.0", got)
	}
	if !target.KeepDepth() {
		t.Fatal("expected KeepDepth() == true automatically for DynamicResolutionTAAU")
	}

	// Before EnsureCapacity, JitterOffset returns (0,0), while JitterOffsetForSize computes exact NDC offset.
	if ox, oy := target.JitterOffset(1); ox != 0 || oy != 0 {
		t.Fatalf("JitterOffset before dimensions known = (%g, %g), want (0, 0)", ox, oy)
	}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
	jx, jy := target.ApplyJitterForSize(cam, 1, 128, 128)
	wantNDC := scene3d.ProjectionJitterFromPixels(jx, jy, 64, 64)
	if cam.Projection.Jitter != wantNDC {
		t.Fatalf("ApplyJitterForSize set Jitter=%v, want %v", cam.Projection.Jitter, wantNDC)
	}
	if err := target.EnsureCapacity(128, 128); err != nil {
		t.Fatalf("EnsureCapacity: %v", err)
	}
	ndcX, ndcY := target.JitterOffset(1)
	if !(math.Abs(float64(ndcX-wantNDC.X)) <= 1e-6) || !(math.Abs(float64(ndcY-wantNDC.Y)) <= 1e-6) {
		t.Fatalf("JitterOffset(1) = (%g, %g), want (%g, %g)", ndcX, ndcY, wantNDC.X, wantNDC.Y)
	}

	// Filter string/valid checks.
	if render3d.DynamicResolutionEASU.String() != "easu" || !render3d.DynamicResolutionEASU.Valid() {
		t.Fatalf("EASU String/Valid mismatch: %q %v", render3d.DynamicResolutionEASU.String(), render3d.DynamicResolutionEASU.Valid())
	}
	if render3d.DynamicResolutionTAAU.String() != "taau" || !render3d.DynamicResolutionTAAU.Valid() {
		t.Fatalf("TAAU String/Valid mismatch: %q %v", render3d.DynamicResolutionTAAU.String(), render3d.DynamicResolutionTAAU.Valid())
	}
}

func TestDynamicResolutionEASUSharpnessZeroRingingAndSRGB(t *testing.T) {
	const nativeW, nativeH = 64, 64

	sr := gpu.NewSoftwareRenderer(nativeW, nativeH, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	// High-contrast tilted edge (28 degrees): dark gray (0.15) vs bright gray (0.85) so any
	// ringing overshoot above 0.85 or undershoot below 0.15 is immediately detectable!
	edgeMesh, err := render3d.UploadMesh(nil, dev, upscaleRotatedEdgeMesh(
		28*math.Pi/180,
		math3d.Vec3{X: 0.85, Y: 0.85, Z: 0.85},
		math3d.Vec3{X: 0.15, Y: 0.15, Z: 0.15},
	), render3d.MeshUpload{Label: "easu-edge"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = edgeMesh.Close() })

	scenePipe := upscaleMakeScenePipeline(t, dev, camBuf.Layout(), gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus, false)

	renderAt := func(scale float32, filter render3d.DynamicResolutionFilter, rcas float32) *image.RGBA {
		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: dev.SurfaceFormat(),
			Config: render3d.DynamicResolutionConfig{
				MinScale:      0.5,
				MaxScale:      1.0,
				InitialScale:  scale,
				Filter:        filter,
				RCASSharpness: rcas,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget(%v): %v", filter, err)
		}
		defer func() { _ = tgt.Close() }()

		enc := dev.BeginEncoder()
		p3d, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
		if err != nil {
			t.Fatalf("Begin3D: %v", err)
		}
		p3d.SetPipeline(scenePipe)
		p3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		edgeMesh.Draw(p3d)
		p3d.End()

		if err := tgt.Upscale(enc, nil, nativeW, nativeH); err != nil {
			t.Fatalf("Upscale(%v): %v", filter, err)
		}
		dev.Submit(enc.Finish())
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		// Copy sr.Image() so subsequent renders do not overwrite it.
		src := sr.Image()
		out := image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
		return out
	}

	ref := renderAt(1.0, render3d.DynamicResolutionBilinear, 0)
	bili := renderAt(0.5, render3d.DynamicResolutionBilinear, 0)
	easu := renderAt(0.5, render3d.DynamicResolutionEASU, 0)
	easuRCAS := renderAt(0.5, render3d.DynamicResolutionEASU, 0.65)

	rmseBili := upscaleRMSE(bili, ref, 4)
	rmseEASU := upscaleRMSE(easu, ref, 4)
	rmseRCAS := upscaleRMSE(easuRCAS, ref, 4)
	t.Logf("rotated diagonal edge 0.5x RMSE vs native: bilinear=%.3f easu=%.3f easu+rcas=%.3f", rmseBili, rmseEASU, rmseRCAS)

	if !(rmseEASU < rmseBili) {
		t.Errorf("expected EASU RMSE (%.3f) < Bilinear RMSE (%.3f) on diagonal edge", rmseEASU, rmseBili)
	}
	if !(rmseRCAS < rmseBili) {
		t.Errorf("expected EASU+RCAS RMSE (%.3f) < Bilinear RMSE (%.3f) on diagonal edge", rmseRCAS, rmseBili)
	}

	// Strict zero-ringing check: dark=0.15 (~38), bright=0.85 (~217). Neither EASU nor EASU+RCAS
	// may overshoot above 219 or undershoot below 36 anywhere in the interior!
	for _, tc := range []struct {
		name string
		img  *image.RGBA
	}{
		{"easu", easu},
		{"easu+rcas", easuRCAS},
	} {
		minR, maxR := uint8(255), uint8(0)
		for y := 4; y < nativeH-4; y++ {
			for x := 4; x < nativeW-4; x++ {
				r := tc.img.RGBAAt(x, y).R
				if r < minR {
					minR = r
				}
				if r > maxR {
					maxR = r
				}
			}
		}
		if minR < 36 || maxR > 219 {
			t.Errorf("%s produced ringing outside [38, 217]: observed [%d, %d]", tc.name, minR, maxR)
		}
	}

	// Verify EASU works cleanly inside UpscaleIntoPass as well.
	tgtPass, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		OutputFormat: dev.SurfaceFormat(),
		Config: render3d.DynamicResolutionConfig{
			MinScale:     0.5,
			MaxScale:     1.0,
			InitialScale: 0.5,
			Filter:       render3d.DynamicResolutionEASU,
		},
	})
	if err != nil {
		t.Fatalf("NewDynamicResolutionTarget UpscaleIntoPass: %v", err)
	}
	defer func() { _ = tgtPass.Close() }()
	enc := dev.BeginEncoder()
	p3d, err := tgtPass.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
	if err != nil {
		t.Fatalf("Begin3D: %v", err)
	}
	p3d.SetPipeline(scenePipe)
	p3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	edgeMesh.Draw(p3d)
	p3d.End()
	nativePass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "easu-into-pass",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
	})
	if err := tgtPass.UpscaleIntoPass(nativePass, nativeW, nativeH); err != nil {
		t.Fatalf("UpscaleIntoPass(EASU): %v", err)
	}
	nativePass.End()
	dev.Submit(enc.Finish())
	if rmse := upscaleRMSE(sr.Image(), easu, 4); !(rmse <= 0.5) {
		t.Errorf("UpscaleIntoPass(EASU) differed from Upscale(EASU): RMSE=%.3f", rmse)
	}

	// Verify hardware sRGB target produces single sRGB encode (NO double-gamma!) and HDR > 1.0 preserved.
	t.Run("HardwareSRGBNoDoubleGammaAndHDRPreserved", func(t *testing.T) {
		const w, h = 16, 16
		// Linear 0.21404 encodes to sRGB ~0.50 (byte ~127-128). Double-gamma would produce ~186!
		srgbDst, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "srgb-dst",
			Width:     w,
			Height:    h,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8UnormSRGB,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture srgbDst: %v", err)
		}
		t.Cleanup(func() { _ = srgbDst.Close() })

		hdrDst, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "hdr-dst",
			Width:     w,
			Height:    h,
			MipLevels: 1,
			Format:    gpu.FormatRGBA16Float,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture hdrDst: %v", err)
		}
		t.Cleanup(func() { _ = hdrDst.Close() })

		hdrPipe := upscaleMakeScenePipeline(t, dev, camBuf.Layout(), gpu.FormatRGBA16Float, gpu.FormatDepth24Plus, false)
		linGrayMesh, err := render3d.UploadMesh(nil, dev, upscaleRotatedEdgeMesh(
			0,
			math3d.Vec3{X: 0.21404, Y: 0.21404, Z: 0.21404},
			math3d.Vec3{X: 0.21404, Y: 0.21404, Z: 0.21404},
		), render3d.MeshUpload{Label: "lin-gray"})
		if err != nil {
			t.Fatalf("UploadMesh linGray: %v", err)
		}
		t.Cleanup(func() { _ = linGrayMesh.Close() })

		hdrBrightMesh, err := render3d.UploadMesh(nil, dev, upscaleRotatedEdgeMesh(
			0,
			math3d.Vec3{X: 3.5, Y: 2.0, Z: 0.5},
			math3d.Vec3{X: 3.5, Y: 2.0, Z: 0.5},
		), render3d.MeshUpload{Label: "hdr-bright"})
		if err != nil {
			t.Fatalf("UploadMesh hdrBright: %v", err)
		}
		t.Cleanup(func() { _ = hdrBrightMesh.Close() })

		for _, mode := range []struct {
			name   string
			filter render3d.DynamicResolutionFilter
			rcas   float32
		}{
			{"easu-srgb", render3d.DynamicResolutionEASU, 0},
			{"easu-rcas-srgb", render3d.DynamicResolutionEASU, 0.5},
			{"taau-rcas-srgb", render3d.DynamicResolutionTAAU, 0.5},
		} {
			tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
				ColorFormat:  gpu.FormatRGBA16Float,
				DepthFormat:  gpu.FormatDepth24Plus,
				OutputFormat: gpu.FormatRGBA8UnormSRGB,
				Config: render3d.DynamicResolutionConfig{
					MinScale:      0.5,
					MaxScale:      1.0,
					InitialScale:  0.5,
					Filter:        mode.filter,
					RCASSharpness: mode.rcas,
				},
			})
			if err != nil {
				t.Fatalf("NewDynamicResolutionTarget(%s): %v", mode.name, err)
			}
			enc := dev.BeginEncoder()
			p3d, err := tgt.Begin3D(enc, w, h, core.RGB(0x000000))
			if err != nil {
				t.Fatalf("Begin3D(%s): %v", mode.name, err)
			}
			p3d.SetPipeline(hdrPipe)
			p3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			linGrayMesh.Draw(p3d)
			p3d.End()
			if err := tgt.UpscaleTemporal(enc, srgbDst, w, h, render3d.TemporalUpscaleInput{Camera: cam}); err != nil {
				t.Fatalf("UpscaleTemporal(%s): %v", mode.name, err)
			}
			dev.Submit(enc.Finish())
			img := upscaleReadRGBA8Tex(t, dev, srgbDst)
			px := img.RGBAAt(w/2, h/2)
			// Linear 0.21404 -> sRGB ~127-128; double gamma would be ~186.
			if px.R < 120 || px.R > 136 {
				t.Errorf("%s sRGB center pixel = %+v, want ~127-128 (single sRGB encode, no double-gamma)", mode.name, px)
			}

			// Verify HDR values > 1.0 are preserved through EASU/TAAU + RCAS into RGBA16Float dst.
			tgt.BeginFrame()
			tgt.ResetHistory()
			enc2 := dev.BeginEncoder()
			p3d2, err := tgt.Begin3D(enc2, w, h, core.RGB(0x000000))
			if err != nil {
				t.Fatalf("Begin3D HDR(%s): %v", mode.name, err)
			}
			p3d2.SetPipeline(hdrPipe)
			p3d2.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			hdrBrightMesh.Draw(p3d2)
			p3d2.End()
			if err := tgt.UpscaleTemporal(enc2, hdrDst, w, h, render3d.TemporalUpscaleInput{Camera: cam}); err != nil {
				t.Fatalf("UpscaleTemporal HDR(%s): %v", mode.name, err)
			}
			dev.Submit(enc2.Finish())
			rawHDR := upscaleReadRawTex(t, dev, hdrDst)
			idx := ((h/2)*w + (w / 2)) * 8
			hr := upscaleDecodeFloat16(binary.LittleEndian.Uint16(rawHDR[idx:]))
			hg := upscaleDecodeFloat16(binary.LittleEndian.Uint16(rawHDR[idx+2:]))
			if !(hr >= 3.2) || !(hr <= 3.8) || !(hg >= 1.8) || !(hg <= 2.2) {
				t.Errorf("%s HDR center = (%.2f, %.2f), want ~(3.5, 2.0) unclamped HDR", mode.name, hr, hg)
			}
			_ = tgt.Close()
		}
	})
}

func TestDynamicResolutionSubViewportSentinelClamping(t *testing.T) {
	// Verify bright magenta sentinel pixels written outside the active scaled
	// sub-viewport [0..scaledW, 0..scaledH] NEVER bleed into EASU, EASU+RCAS, or TAAU output.
	const nativeW, nativeH = 32, 32
	sr := gpu.NewSoftwareRenderer(nativeW, nativeH, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	for _, tc := range []struct {
		name   string
		filter render3d.DynamicResolutionFilter
		rcas   float32
	}{
		{"easu", render3d.DynamicResolutionEASU, 0},
		{"easu-rcas", render3d.DynamicResolutionEASU, 0.6},
		{"taau", render3d.DynamicResolutionTAAU, 0},
		{"taau-rcas", render3d.DynamicResolutionTAAU, 0.6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
				ColorFormat:  gpu.FormatRGBA8Unorm,
				DepthFormat:  gpu.FormatDepth24Plus,
				OutputFormat: dev.SurfaceFormat(),
				Config: render3d.DynamicResolutionConfig{
					MinScale:      0.5,
					MaxScale:      1.0,
					InitialScale:  0.5,
					Filter:        tc.filter,
					RCASSharpness: tc.rcas,
				},
			})
			if err != nil {
				t.Fatalf("NewDynamicResolutionTarget: %v", err)
			}
			defer func() { _ = tgt.Close() }()

			if err := tgt.EnsureCapacity(nativeW, nativeH); err != nil {
				t.Fatalf("EnsureCapacity: %v", err)
			}

			// Prepare backing texture data: active [0..16, 0..16] = pure green (0,180,0,255),
			// inactive padding outside [0..16, 0..16] = bright magenta sentinel (255,0,255,255).
			pxData := make([]byte, nativeW*nativeH*4)
			for y := range nativeH {
				for x := range nativeW {
					off := (y*nativeW + x) * 4
					if x < 16 && y < 16 {
						pxData[off+0] = 0
						pxData[off+1] = 180
						pxData[off+2] = 0
						pxData[off+3] = 255
					} else {
						pxData[off+0] = 255
						pxData[off+1] = 0
						pxData[off+2] = 255
						pxData[off+3] = 255
					}
				}
			}

			for frame := range uint64(3) {
				tgt.BeginFrame()
				enc := dev.BeginEncoder()
				// Call Begin3D to set scaled viewport state, then immediately overwrite backing
				// texture via WriteTextureMip (which executes in frame.Ops before passes, so we
				// instead run a 1-frame pass after writing pixels via Begin3D on frame 0 and then
				// skipping overwrite in Begin3D by calling Upload after clear).
				// Better: write sentinel directly into backing texture before Upscale without clearing!
				p3d, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x00b400))
				if err != nil {
					t.Fatalf("Begin3D: %v", err)
				}
				p3d.End()
				dev.Submit(enc.Finish())

				// Overwrite backing color texture directly with green inside [0..16,0..16]
				// and magenta sentinel in all padding pixels outside [0..16,0..16].
				dev.WriteTextureMip(tgt.ColorTexture(), 0, 0, pxData, uint32(nativeW*4))

				enc2 := dev.BeginEncoder()
				jx, jy := render3d.HaltonJitter2D(frame, 32)
				if err := tgt.UpscaleTemporal(enc2, nil, nativeW, nativeH, render3d.TemporalUpscaleInput{
					JitterPixels: math3d.Vec2{X: jx, Y: jy},
					HasJitter:    true,
				}); err != nil {
					t.Fatalf("UpscaleTemporal frame %d: %v", frame, err)
				}
				dev.Submit(enc2.Finish())

				img := sr.Image()
				for y := range nativeH {
					for x := range nativeW {
						c := img.RGBAAt(x, y)
						if c.R > 2 || c.B > 2 || c.G < 170 {
							t.Fatalf("frame %d sentinel bleed at (%d,%d): got %+v, want pure green (0,180,0)", frame, x, y, c)
						}
					}
				}
			}
		})
	}
}

func TestDynamicResolutionTAAUConvergenceStandardAndReversedZ(t *testing.T) {
	const nativeW, nativeH = 40, 40

	for _, tc := range []struct {
		name      string
		reversedZ bool
		depthFmt  gpu.TextureFormat
		scale     float32
	}{
		{"standard-z-0.5x", false, gpu.FormatDepth24Plus, 0.5},
		{"reversed-z-0.67x", true, gpu.FormatDepth32Float, 0.67},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(nativeW, nativeH, tc.depthFmt)
			t.Cleanup(sr.Close)
			dev := sr.Device()

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			t.Cleanup(func() { _ = camBuf.Close() })

			cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
			cam.Projection.ReversedZ = tc.reversedZ
			cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

			mesh, err := render3d.UploadMesh(nil, dev, upscaleStripeMesh(22*math.Pi/180), render3d.MeshUpload{Label: "taau-stripes"})
			if err != nil {
				t.Fatalf("UploadMesh: %v", err)
			}
			t.Cleanup(func() { _ = mesh.Close() })

			scenePipe := upscaleMakeScenePipeline(t, dev, camBuf.Layout(), gpu.FormatRGBA16Float, tc.depthFmt, tc.reversedZ)

			// 1. Native 100% reference image (unjittered).
			refTgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
				ColorFormat:  gpu.FormatRGBA16Float,
				DepthFormat:  tc.depthFmt,
				OutputFormat: dev.SurfaceFormat(),
				ReversedZ:    tc.reversedZ,
				Config: render3d.DynamicResolutionConfig{
					MinScale:     0.5,
					MaxScale:     1.0,
					InitialScale: 1.0,
					Filter:       render3d.DynamicResolutionBilinear,
				},
			})
			if err != nil {
				t.Fatalf("NewDynamicResolutionTarget ref: %v", err)
			}
			t.Cleanup(func() { _ = refTgt.Close() })
			cam.SetSubPixelJitter(0, 0, 0, 0)
			camBuf.WriteCamera(cam)
			encRef := dev.BeginEncoder()
			pRef, err := refTgt.Begin3D(encRef, nativeW, nativeH, core.RGB(0x000000))
			if err != nil {
				t.Fatalf("Begin3D ref: %v", err)
			}
			pRef.SetPipeline(scenePipe)
			pRef.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			mesh.Draw(pRef)
			pRef.End()
			if err := refTgt.Upscale(encRef, nil, nativeW, nativeH); err != nil {
				t.Fatalf("Upscale ref: %v", err)
			}
			dev.Submit(encRef.Finish())
			refImg := image.NewRGBA(sr.Image().Bounds())
			copy(refImg.Pix, sr.Image().Pix)

			// 2. Single-frame DynamicResolutionSharpen baseline at tc.scale.
			sharpTgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
				ColorFormat:  gpu.FormatRGBA16Float,
				DepthFormat:  tc.depthFmt,
				OutputFormat: dev.SurfaceFormat(),
				ReversedZ:    tc.reversedZ,
				Config: render3d.DynamicResolutionConfig{
					MinScale:     0.5,
					MaxScale:     1.0,
					InitialScale: tc.scale,
					Filter:       render3d.DynamicResolutionSharpen,
					Sharpness:    0.5,
				},
			})
			if err != nil {
				t.Fatalf("NewDynamicResolutionTarget sharpen: %v", err)
			}
			t.Cleanup(func() { _ = sharpTgt.Close() })
			cam.SetSubPixelJitter(0, 0, 0, 0)
			camBuf.WriteCamera(cam)
			encSharp := dev.BeginEncoder()
			pSharp, err := sharpTgt.Begin3D(encSharp, nativeW, nativeH, core.RGB(0x000000))
			if err != nil {
				t.Fatalf("Begin3D sharpen: %v", err)
			}
			pSharp.SetPipeline(scenePipe)
			pSharp.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			mesh.Draw(pSharp)
			pSharp.End()
			if err := sharpTgt.Upscale(encSharp, nil, nativeW, nativeH); err != nil {
				t.Fatalf("Upscale sharpen: %v", err)
			}
			dev.Submit(encSharp.Finish())
			sharpImg := image.NewRGBA(sr.Image().Bounds())
			copy(sharpImg.Pix, sr.Image().Pix)

			// 3. DynamicResolutionTAAU over Halton-jittered frames at tc.scale.
			taauTgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
				ColorFormat:  gpu.FormatRGBA16Float,
				DepthFormat:  tc.depthFmt,
				OutputFormat: dev.SurfaceFormat(),
				ReversedZ:    tc.reversedZ,
				Config: render3d.DynamicResolutionConfig{
					MinScale:      0.5,
					MaxScale:      1.0,
					InitialScale:  tc.scale,
					Filter:        render3d.DynamicResolutionTAAU,
					RCASSharpness: 0.2,
				},
			})
			if err != nil {
				t.Fatalf("NewDynamicResolutionTarget taau: %v", err)
			}
			t.Cleanup(func() { _ = taauTgt.Close() })

			var frame0Img *image.RGBA
			const taauFrames = 12
			for f := range uint64(taauFrames) {
				taauTgt.BeginFrame()
				taauTgt.ApplyJitterForSize(cam, f, nativeW, nativeH)
				camBuf.WriteCamera(cam)

				enc := dev.BeginEncoder()
				p3d, err := taauTgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
				if err != nil {
					t.Fatalf("Begin3D frame %d: %v", f, err)
				}
				p3d.SetPipeline(scenePipe)
				p3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				mesh.Draw(p3d)
				p3d.End()

				if err := taauTgt.UpscaleTemporal(enc, nil, nativeW, nativeH, render3d.TemporalUpscaleInput{
					Camera: cam,
				}); err != nil {
					t.Fatalf("UpscaleTemporal frame %d: %v", f, err)
				}
				dev.Submit(enc.Finish())
				if err := sr.LastError(); err != nil {
					t.Fatalf("software renderer error frame %d: %v", f, err)
				}
				if f == 0 {
					frame0Img = image.NewRGBA(sr.Image().Bounds())
					copy(frame0Img.Pix, sr.Image().Pix)
				}
			}
			taauImg := image.NewRGBA(sr.Image().Bounds())
			copy(taauImg.Pix, sr.Image().Pix)

			rmseSharp := upscaleRMSE(sharpImg, refImg, 4)
			rmseFrame0 := upscaleRMSE(frame0Img, refImg, 4)
			rmseTAAU := upscaleRMSE(taauImg, refImg, 4)
			t.Logf("%s RMSE vs 100%% native: sharpen=%.3f taau-frame0(EASU)=%.3f taau-frame%d=%.3f", tc.name, rmseSharp, rmseFrame0, taauFrames-1, rmseTAAU)

			if !(rmseTAAU < rmseSharp) {
				t.Errorf("%s: expected TAAU converged RMSE (%.3f) < DynamicResolutionSharpen RMSE (%.3f)", tc.name, rmseTAAU, rmseSharp)
			}
			if !(rmseTAAU < rmseFrame0) {
				t.Errorf("%s: expected TAAU to improve over cold-start frame 0: frame%d=%.3f >= frame0=%.3f", tc.name, taauFrames-1, rmseTAAU, rmseFrame0)
			}
		})
	}
}

func TestDynamicResolutionTAAUMotionDisocclusionReactiveAndScaleChange(t *testing.T) {
	const nativeW, nativeH = 32, 32

	sr := gpu.NewSoftwareRenderer(nativeW, nativeH, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })

	scenePipe := upscaleMakeScenePipeline(t, dev, camBuf.Layout(), gpu.FormatRGBA16Float, gpu.FormatDepth24Plus, false)

	// 1. Explicit Velocity texture + Moving foreground object -> zero ghosting on disoccluded pixels.
	t.Run("ExplicitVelocityAndDisocclusion", func(t *testing.T) {
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA16Float,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: dev.SurfaceFormat(),
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionTAAU,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}
		defer func() { _ = tgt.Close() }()

		velTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "test-vel",
			Width:     nativeW,
			Height:    nativeH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA16Float,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			t.Fatalf("CreateTexture velTex: %v", err)
		}
		defer func() { _ = velTex.Close() }()

		writeVel := func(du, dv float32, minU, maxU, minV, maxV float32) {
			buf := make([]byte, nativeW*nativeH*8)
			hu := upscaleEncodeFloat16(du)
			hv := upscaleEncodeFloat16(dv)
			for y := range nativeH {
				v := (float32(y) + 0.5) / float32(nativeH)
				for x := range nativeW {
					u := (float32(x) + 0.5) / float32(nativeW)
					if u >= minU && u <= maxU && v >= minV && v <= maxV {
						off := (y*nativeW + x) * 8
						binary.LittleEndian.PutUint16(buf[off:], hu)
						binary.LittleEndian.PutUint16(buf[off+2:], hv)
					}
				}
			}
			dev.WriteTextureMip(velTex, 0, 0, buf, uint32(nativeW*8))
		}

		red := math3d.Vec3{X: 1, Y: 0, Z: 0}
		blue := math3d.Vec3{X: 0, Y: 0, Z: 0.9}

		// Converge 6 frames with red box at x = -0.35 (world [-0.55, -0.15] => u in [0.225, 0.425]).
		meshA, err := render3d.UploadMesh(nil, dev, upscaleMovingBoxMesh(-0.35, 0, 0.2, red, blue), render3d.MeshUpload{Label: "box-a"})
		if err != nil {
			t.Fatalf("UploadMesh boxA: %v", err)
		}
		defer func() { _ = meshA.Close() }()

		writeVel(0, 0, 0, 0, 0, 0)
		for f := range uint64(4) {
			tgt.BeginFrame()
			tgt.ApplyJitterForSize(cam, f, nativeW, nativeH)
			camBuf.WriteCamera(cam)
			enc := dev.BeginEncoder()
			p3d, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
			if err != nil {
				t.Fatalf("Begin3D: %v", err)
			}
			p3d.SetPipeline(scenePipe)
			p3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			meshA.Draw(p3d)
			p3d.End()
			if err := tgt.UpscaleTemporal(enc, nil, nativeW, nativeH, render3d.TemporalUpscaleInput{
				Camera:   cam,
				Velocity: velTex,
			}); err != nil {
				t.Fatalf("UpscaleTemporal: %v", err)
			}
			dev.Submit(enc.Finish())
		}

		// Move red box right by +0.60 world units (+0.30 UV) to x = +0.25 (u in [0.525, 0.725]).
		meshB, err := render3d.UploadMesh(nil, dev, upscaleMovingBoxMesh(0.25, 0, 0.2, red, blue), render3d.MeshUpload{Label: "box-b"})
		if err != nil {
			t.Fatalf("UploadMesh boxB: %v", err)
		}
		defer func() { _ = meshB.Close() }()

		writeVel(0.30, 0, 0.50, 0.75, 0.38, 0.62)
		tgt.BeginFrame()
		tgt.ApplyJitterForSize(cam, 6, nativeW, nativeH)
		camBuf.WriteCamera(cam)
		enc := dev.BeginEncoder()
		p3d, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
		if err != nil {
			t.Fatalf("Begin3D moved: %v", err)
		}
		p3d.SetPipeline(scenePipe)
		p3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		meshB.Draw(p3d)
		p3d.End()
		if err := tgt.UpscaleTemporal(enc, nil, nativeW, nativeH, render3d.TemporalUpscaleInput{
			Camera:   cam,
			Velocity: velTex,
		}); err != nil {
			t.Fatalf("UpscaleTemporal moved: %v", err)
		}
		dev.Submit(enc.Finish())

		img := sr.Image()
		// Old box center at x = -0.35 => native pixel x ≈ 10, y = 16 must be pure blue (ZERO red ghost!).
		oldPx := img.RGBAAt(10, 16)
		if oldPx.R > 6 || oldPx.B < 215 {
			t.Errorf("ghosting detected at disoccluded old box position (10,16): got %+v, want pure blue", oldPx)
		}
		// New box center at x = +0.25 => native pixel x ≈ 20, y = 16 must be bright red!
		newPx := img.RGBAAt(20, 16)
		if newPx.R < 240 || newPx.B > 10 {
			t.Errorf("moving box center (20,16) = %+v, want bright red", newPx)
		}
	})

	// 2. Automatic PrevViewProj camera motion fallback (Velocity == nil).
	t.Run("PrevViewProjCameraFallback", func(t *testing.T) {
		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA16Float,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: dev.SurfaceFormat(),
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionTAAU,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}
		defer func() { _ = tgt.Close() }()

		mesh, err := render3d.UploadMesh(nil, dev, upscaleMovingBoxMesh(0, 0, 0.25,
			math3d.Vec3{X: 1, Y: 0.9, Z: 0},
			math3d.Vec3{X: 0.05, Y: 0.1, Z: 0.3},
		), render3d.MeshUpload{Label: "cam-pan-box"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		defer func() { _ = mesh.Close() }()

		cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Y: 0, Z: 2}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())

		// Pan camera steadily to the right over 6 frames with Velocity == nil.
		for f := range uint64(6) {
			panX := float32(f) * 0.11
			cam.Pos = math3d.Vec3{X: panX, Y: 0, Z: 2}
			cam.LookAt(math3d.Vec3{X: panX, Y: 0, Z: 0}, math3d.Vec3Up())

			tgt.BeginFrame()
			tgt.ApplyJitterForSize(cam, f, nativeW, nativeH)
			camBuf.WriteCamera(cam)

			enc := dev.BeginEncoder()
			p3d, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
			if err != nil {
				t.Fatalf("Begin3D pan %d: %v", f, err)
			}
			p3d.SetPipeline(scenePipe)
			p3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			mesh.Draw(p3d)
			p3d.End()

			if err := tgt.UpscaleTemporal(enc, nil, nativeW, nativeH, render3d.TemporalUpscaleInput{
				Camera: cam,
			}); err != nil {
				t.Fatalf("UpscaleTemporal pan %d: %v", f, err)
			}
			dev.Submit(enc.Finish())
		}

		// On frame 5, camera is at X = +0.55 so the world-origin yellow box moved to NDC x = -0.55 => pixel x ≈ 7.
		// Center of screen (pixel x = 16, where the box started on frame 0) must show clean background (no yellow ghost!).
		img := sr.Image()
		oldCenter := img.RGBAAt(16, 16)
		if oldCenter.R > 30 || oldCenter.G > 40 {
			t.Errorf("PrevViewProj camera pan left ghost at initial box center (16,16): got %+v, want dark blue background", oldCenter)
		}
		boxNow := img.RGBAAt(7, 16)
		if boxNow.R < 220 || boxNow.G < 200 {
			t.Errorf("PrevViewProj camera pan box at new location (7,16) = %+v, want bright yellow", boxNow)
		}
	})

	// 3. Reactive mask rejects history immediately for particles/transparencies.
	t.Run("ReactiveMask", func(t *testing.T) {
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA16Float,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: dev.SurfaceFormat(),
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionTAAU,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}
		defer func() { _ = tgt.Close() }()

		reactTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "test-reactive",
			Width:     nativeW,
			Height:    nativeH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			t.Fatalf("CreateTexture reactTex: %v", err)
		}
		defer func() { _ = reactTex.Close() }()

		grayMesh, err := render3d.UploadMesh(nil, dev, upscaleMovingBoxMesh(0, 0, 0.35,
			math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25},
			math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25},
		), render3d.MeshUpload{Label: "react-bg"})
		if err != nil {
			t.Fatalf("UploadMesh gray: %v", err)
		}
		defer func() { _ = grayMesh.Close() }()

		// Converge 4 static frames of dark gray.
		zeroMask := make([]byte, nativeW*nativeH*4)
		dev.WriteTextureMip(reactTex, 0, 0, zeroMask, uint32(nativeW*4))
		for f := range uint64(4) {
			tgt.BeginFrame()
			tgt.ApplyJitterForSize(cam, f, nativeW, nativeH)
			camBuf.WriteCamera(cam)
			enc := dev.BeginEncoder()
			p3d, _ := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
			p3d.SetPipeline(scenePipe)
			p3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			grayMesh.Draw(p3d)
			p3d.End()
			_ = tgt.UpscaleTemporal(enc, nil, nativeW, nativeH, render3d.TemporalUpscaleInput{
				Camera:   cam,
				Reactive: reactTex,
			})
			dev.Submit(enc.Finish())
		}

		// Flash a bright green box over the converged gray background with full reactive mask (255):
		// the reactive region must snap immediately to pure green with zero temporal lag.
		flashMesh, err := render3d.UploadMesh(nil, dev, upscaleMovingBoxMesh(0, 0, 0.35,
			math3d.Vec3{X: 0, Y: 1, Z: 0},
			math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25},
		), render3d.MeshUpload{Label: "react-flash"})
		if err != nil {
			t.Fatalf("UploadMesh flash: %v", err)
		}
		defer func() { _ = flashMesh.Close() }()

		fullMask := make([]byte, nativeW*nativeH*4)
		for i := range fullMask {
			fullMask[i] = 255
		}
		dev.WriteTextureMip(reactTex, 0, 0, fullMask, uint32(nativeW*4))

		tgt.BeginFrame()
		tgt.ApplyJitterForSize(cam, 8, nativeW, nativeH)
		camBuf.WriteCamera(cam)
		enc := dev.BeginEncoder()
		p3d, _ := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
		p3d.SetPipeline(scenePipe)
		p3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		flashMesh.Draw(p3d)
		p3d.End()
		if err := tgt.UpscaleTemporal(enc, nil, nativeW, nativeH, render3d.TemporalUpscaleInput{
			Camera:   cam,
			Reactive: reactTex,
		}); err != nil {
			t.Fatalf("UpscaleTemporal reactive flash: %v", err)
		}
		dev.Submit(enc.Finish())

		center := sr.Image().RGBAAt(nativeW/2, nativeH/2)
		if center.G < 250 || center.R > 4 {
			t.Errorf("reactive pixel (%d,%d) = %+v, want immediate pure green (0,255,0) with zero temporal lag", nativeW/2, nativeH/2, center)
		}
	})

	// 4. Mid-stream dynamic scale changes (0.5 -> 0.75 -> 0.5) preserve native history without realloc or ghosting.
	t.Run("MidStreamDynamicScaleChange", func(t *testing.T) {
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA16Float,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: dev.SurfaceFormat(),
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionTAAU,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}
		defer func() { _ = tgt.Close() }()

		mesh, err := render3d.UploadMesh(nil, dev, upscaleRotatedEdgeMesh(
			25*math.Pi/180,
			math3d.Vec3{X: 0.9, Y: 0.9, Z: 0.9},
			math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1},
		), render3d.MeshUpload{Label: "scale-edge"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		defer func() { _ = mesh.Close() }()

		scales := []float32{0.5, 0.5, 0.75, 0.75, 0.5, 0.5}
		var baseSummary render3d.GPUResourceSummary
		var texID uint64
		for i, sc := range scales {
			tgt.BeginFrame()
			tgt.Scaler().SetFixedScale(sc)
			tgt.ApplyJitterForSize(cam, uint64(i), nativeW, nativeH)
			camBuf.WriteCamera(cam)

			enc := dev.BeginEncoder()
			p3d, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
			if err != nil {
				t.Fatalf("Begin3D step %d (scale=%.2f): %v", i, sc, err)
			}
			p3d.SetPipeline(scenePipe)
			p3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			mesh.Draw(p3d)
			p3d.End()
			if err := tgt.UpscaleTemporal(enc, nil, nativeW, nativeH, render3d.TemporalUpscaleInput{
				Camera: cam,
			}); err != nil {
				t.Fatalf("UpscaleTemporal step %d: %v", i, err)
			}
			dev.Submit(enc.Finish())

			if i == 0 {
				texID = tgt.ColorTexture().ID()
				baseSummary = render3d.ResourceSummary()
			} else {
				if tgt.ColorTexture().ID() != texID {
					t.Fatalf("step %d scale=%.2f reallocated offscreen color texture", i, sc)
				}
				if cur := render3d.ResourceSummary(); cur != baseSummary {
					t.Fatalf("step %d scale=%.2f churned GPU resources: got %+v, want %+v", i, sc, cur, baseSummary)
				}
			}
		}

		// Verify clean edge contrast and corners preserved across 0.5 -> 0.75 -> 0.5 transitions.
		img := sr.Image()
		leftPx := img.RGBAAt(8, nativeH/2)
		rightPx := img.RGBAAt(nativeW-8, nativeH/2)
		if leftPx.R > 35 || rightPx.R < 220 {
			t.Errorf("unexpected colors after dynamic scale changes: left=%+v right=%+v", leftPx, rightPx)
		}
	})
}

func TestDynamicResolutionTAAULifecycleIsolationAllocsAndLeaks(t *testing.T) {
	const nativeW, nativeH = 32, 32

	// 1. Same-encoder multi-call isolation (different RCAS sharpness / outputs in one encoder).
	t.Run("SameEncoderMultiCallIsolation", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(nativeW, nativeH, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		t.Cleanup(func() { _ = camBuf.Close() })
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		camBuf.WriteCamera(cam)

		scenePipe := upscaleMakeScenePipeline(t, dev, camBuf.Layout(), gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus, false)
		mesh, err := render3d.UploadMesh(nil, dev, upscaleRotatedEdgeMesh(
			30*math.Pi/180,
			math3d.Vec3{X: 0.9, Y: 0.9, Z: 0.9},
			math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1},
		), render3d.MeshUpload{Label: "iso-edge"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}
		t.Cleanup(func() { _ = mesh.Close() })

		dstNoSharp, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "iso-dst-a",
			Width:     nativeW,
			Height:    nativeH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture dstA: %v", err)
		}
		t.Cleanup(func() { _ = dstNoSharp.Close() })

		dstSharp, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "iso-dst-b",
			Width:     nativeW,
			Height:    nativeH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture dstB: %v", err)
		}
		t.Cleanup(func() { _ = dstSharp.Close() })

		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: gpu.FormatRGBA8Unorm,
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionEASU,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}
		t.Cleanup(func() { _ = tgt.Close() })

		// Record 2 distinct UpscaleTemporal calls in ONE encoder before a single Submit:
		// call 1 uses RCAS sharpness=0 (pure EASU), call 2 uses RCAS sharpness=1.0.
		tgt.BeginFrame()
		enc := dev.BeginEncoder()
		p3d, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
		if err != nil {
			t.Fatalf("Begin3D: %v", err)
		}
		p3d.SetPipeline(scenePipe)
		p3d.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		mesh.Draw(p3d)
		p3d.End()

		if err := tgt.UpscaleTemporal(enc, dstNoSharp, nativeW, nativeH, render3d.TemporalUpscaleInput{Sharpness: 0}); err != nil {
			t.Fatalf("UpscaleTemporal #1: %v", err)
		}
		if err := tgt.UpscaleTemporal(enc, dstSharp, nativeW, nativeH, render3d.TemporalUpscaleInput{Sharpness: 1.0}); err != nil {
			t.Fatalf("UpscaleTemporal #2: %v", err)
		}
		dev.Submit(enc.Finish())

		imgA := upscaleReadRGBA8Tex(t, dev, dstNoSharp)
		imgB := upscaleReadRGBA8Tex(t, dev, dstSharp)
		diff := upscaleRMSE(imgA, imgB, 2)
		if !(diff >= 0.25) {
			t.Errorf("same-encoder multi-call isolation failed: dstNoSharp and dstSharp were identical (RMSE=%.4f)", diff)
		}
	})

	// 2. core.Effect scope survival (transient reactive Effect reruns must NOT dispose target resources).
	t.Run("EffectScopeSurvival", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(nativeW, nativeH, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		root := core.NewRoot(core.RootOptions{})
		t.Cleanup(root.Dispose)
		outer := root.Child()
		t.Cleanup(outer.Dispose)

		base := render3d.ResourceSummary()
		tgt, err := render3d.NewDynamicResolutionTarget(outer, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA16Float,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: dev.SurfaceFormat(),
			Config: render3d.DynamicResolutionConfig{
				MinScale:      0.5,
				MaxScale:      1.0,
				InitialScale:  0.5,
				Filter:        render3d.DynamicResolutionTAAU,
				RCASSharpness: 0.3,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}

		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

		tick := core.NewSignal(root, 0)
		stop := root.Effect(func() {
			v := tick.Get()
			if v == 0 {
				return
			}
			tgt.BeginFrame()
			tgt.ApplyJitterForSize(cam, uint64(v), nativeW, nativeH)
			enc := dev.BeginEncoder()
			p3d, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x204060))
			if err != nil {
				t.Fatalf("Effect Begin3D tick=%d: %v", v, err)
			}
			p3d.End()
			if err := tgt.UpscaleTemporal(enc, nil, nativeW, nativeH, render3d.TemporalUpscaleInput{Camera: cam}); err != nil {
				t.Fatalf("Effect UpscaleTemporal tick=%d: %v", v, err)
			}
			dev.Submit(enc.Finish())
		})
		tick.Set(1)
		tick.Set(2) // reruns Effect, disposing tick=1's transient scope!
		stop()      // disposes tick=2's transient scope!

		if !tgt.Valid() {
			t.Fatal("target became invalid after Effect rerun/stop disposed transient effect scope")
		}
		// Run another frame outside the Effect to confirm lazy upscaler resources survived intact!
		tgt.BeginFrame()
		enc := dev.BeginEncoder()
		p3d, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x204060))
		if err != nil {
			t.Fatalf("post-Effect Begin3D: %v", err)
		}
		p3d.End()
		if err := tgt.UpscaleTemporal(enc, nil, nativeW, nativeH, render3d.TemporalUpscaleInput{Camera: cam}); err != nil {
			t.Fatalf("post-Effect UpscaleTemporal: %v", err)
		}
		dev.Submit(enc.Finish())

		outer.Dispose()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("ResourceSummary leak after outer.Dispose(): got %+v, want %+v", after, base)
		}
	})

	// 3. 35-frame steady-state: 0 heap allocs & 0 GPU resource churn.
	t.Run("SteadyState35FramesZeroAllocsAndZeroChurn", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(nativeW, nativeH, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		base := render3d.ResourceSummary()
		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA16Float,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: dev.SurfaceFormat(),
			Config: render3d.DynamicResolutionConfig{
				MinScale:      0.5,
				MaxScale:      1.0,
				InitialScale:  0.5,
				Filter:        render3d.DynamicResolutionTAAU,
				RCASSharpness: 0.25,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}

		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		in := render3d.TemporalUpscaleInput{
			ViewMatrix:   cam.ViewMatrix(),
			ProjMatrix:   cam.Projection.FullMatrix(),
			JitterPixels: math3d.Vec2{X: 0.125, Y: -0.125},
			HasJitter:    true,
		}

		// Warm up both ping-pong bind group slots and uniform ring slots.
		for range 4 {
			tgt.BeginFrame()
			enc := dev.BeginEncoder()
			p3d, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x102030))
			if err != nil {
				t.Fatalf("warmup Begin3D: %v", err)
			}
			p3d.End()
			if err := tgt.UpscaleTemporal(enc, nil, nativeW, nativeH, in); err != nil {
				t.Fatalf("warmup UpscaleTemporal: %v", err)
			}
			dev.Submit(enc.Finish())
		}

		var noopRec upscaleNoopRecorder
		before := render3d.ResourceSummary()
		allocs := testing.AllocsPerRun(35, func() {
			tgt.BeginFrame()
			p3d, err := tgt.Begin3D(&noopRec, nativeW, nativeH, core.RGB(0x102030))
			if err != nil {
				t.Fatalf("steady Begin3D: %v", err)
			}
			p3d.End()
			if err := tgt.UpscaleTemporal(&noopRec, nil, nativeW, nativeH, in); err != nil {
				t.Fatalf("steady UpscaleTemporal: %v", err)
			}
		})
		after := render3d.ResourceSummary()
		if after != before {
			t.Errorf("35-frame steady state churned GPU resources: before=%+v after=%+v", before, after)
		}
		if allocs != 0 {
			t.Errorf("35-frame steady state allocated %.1f heap allocs/frame, want 0", allocs)
		}

		// Verify mid-encoder native resize (32x32 -> 64x48) genuinely reallocates and retires
		// old targets cleanly without closing in-flight resources mid-encoder, and Close() leaks zero resources.
		dst32, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "resize-dst-32",
			Width:     nativeW,
			Height:    nativeH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture dst32: %v", err)
		}
		defer func() { _ = dst32.Close() }()

		dst64x48, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "resize-dst-64x48",
			Width:     64,
			Height:    48,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture dst64x48: %v", err)
		}
		defer func() { _ = dst64x48.Close() }()

		tgt.BeginFrame()
		resEnc := dev.BeginEncoder()
		p3dA, err := tgt.Begin3D(resEnc, nativeW, nativeH, core.RGB(0x104080))
		if err != nil {
			t.Fatalf("Begin3D pre-resize: %v", err)
		}
		p3dA.End()
		if err := tgt.UpscaleTemporal(resEnc, dst32, nativeW, nativeH, in); err != nil {
			t.Fatalf("UpscaleTemporal pre-resize: %v", err)
		}
		p3dB, err := tgt.Begin3D(resEnc, 64, 48, core.RGB(0x802010))
		if err != nil {
			t.Fatalf("Begin3D mid-encoder resize 64x48: %v", err)
		}
		p3dB.End()
		if err := tgt.UpscaleTemporal(resEnc, dst64x48, 64, 48, in); err != nil {
			t.Fatalf("UpscaleTemporal mid-encoder resize 64x48: %v", err)
		}
		dev.Submit(resEnc.Finish())
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error after mid-encoder resize: %v", err)
		}
		if aw, ah := tgt.AllocatedSize(); aw != 64 || ah != 48 {
			t.Fatalf("AllocatedSize after mid-encoder grow = (%d,%d), want (64,48)", aw, ah)
		}
		img32 := upscaleReadRGBA8Tex(t, dev, dst32)
		img64 := upscaleReadRGBA8Tex(t, dev, dst64x48)
		if px := img32.RGBAAt(16, 16); px.B < 100 || px.R > 40 {
			t.Errorf("pre-resize dst32 pixel = %+v, want blue-ish clear (0x104080)", px)
		}
		if px := img64.RGBAAt(32, 24); px.R < 100 || px.B > 40 {
			t.Errorf("post-resize dst64x48 pixel = %+v, want red-ish clear (0x802010)", px)
		}
		tgt.BeginFrame()

		if err := tgt.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := tgt.Close(); err != nil {
			t.Fatalf("second Close: %v", err)
		}
		if final := render3d.ResourceSummary(); final != base {
			t.Fatalf("ResourceSummary leak after Close(): got %+v, want %+v", final, base)
		}
	})

	// 4. Invalid options, nil/lost device, UpscaleIntoPass on TAAU, DisableDepth TAAU, and WebGL2 NoGPUCompute profile.
	t.Run("ErrorPathsAndNoGPUCompute", func(t *testing.T) {
		nan := float32(math.NaN())
		for _, cfg := range []render3d.DynamicResolutionConfig{
			{RCASSharpness: -0.1},
			{RCASSharpness: 1.5},
			{RCASSharpness: nan},
		} {
			if err := cfg.Validate(); !errors.Is(err, render3d.ErrInvalidDynamicResolution) {
				t.Errorf("Validate(%+v) = %v, want ErrInvalidDynamicResolution", cfg, err)
			}
		}

		if _, err := render3d.NewDynamicResolutionTarget(nil, nil, render3d.DynamicResolutionTargetOptions{}); !errors.Is(err, render3d.ErrInvalidDynamicResolution) {
			t.Errorf("nil device err = %v, want ErrInvalidDynamicResolution", err)
		}

		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		disposed := core.NewRoot(core.RootOptions{})
		disposed.Dispose()
		if _, err := render3d.NewDynamicResolutionTarget(disposed, dev, render3d.DynamicResolutionTargetOptions{}); !errors.Is(err, render3d.ErrInvalidDynamicResolution) {
			t.Errorf("disposed scope err = %v, want ErrInvalidDynamicResolution", err)
		}

		// DisableDepth + TAAU runs cleanly using internal fallback depth texture.
		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			DisableDepth: true,
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionTAAU,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget DisableDepth TAAU: %v", err)
		}
		t.Cleanup(func() { _ = tgt.Close() })

		if tgt.KeepDepth() {
			t.Error("KeepDepth() = true when DisableDepth is set")
		}
		// UpscaleTemporal before Begin3D fails cleanly.
		if err := tgt.UpscaleTemporal(dev.BeginEncoder(), nil, 32, 32, render3d.TemporalUpscaleInput{}); !errors.Is(err, render3d.ErrInvalidDynamicResolution) {
			t.Errorf("UpscaleTemporal before Begin3D err = %v, want ErrInvalidDynamicResolution", err)
		}
		// UpscaleTemporal with nil recorder fails cleanly.
		if err := tgt.UpscaleTemporal(nil, nil, 32, 32, render3d.TemporalUpscaleInput{}); !errors.Is(err, render3d.ErrInvalidDynamicResolution) {
			t.Errorf("UpscaleTemporal nil rec err = %v, want ErrInvalidDynamicResolution", err)
		}
		// UpscaleIntoPass rejects DynamicResolutionTAAU.
		var noopRec upscaleNoopRecorder
		if err := tgt.UpscaleIntoPass(noopRec.BeginRenderPass(gpu.RenderPassDesc{}), 32, 32); !errors.Is(err, render3d.ErrInvalidDynamicResolution) {
			t.Errorf("UpscaleIntoPass(TAAU) err = %v, want ErrInvalidDynamicResolution", err)
		}
		// Invalid sharpness in TemporalUpscaleInput fails cleanly.
		enc := dev.BeginEncoder()
		p3d, err := tgt.Begin3D(enc, 32, 32, core.RGB(0x223344))
		if err != nil {
			t.Fatalf("Begin3D DisableDepth: %v", err)
		}
		p3d.End()
		if err := tgt.UpscaleTemporal(enc, nil, 32, 32, render3d.TemporalUpscaleInput{Sharpness: 2.0}); !errors.Is(err, render3d.ErrInvalidDynamicResolution) {
			t.Errorf("invalid Sharpness err = %v, want ErrInvalidDynamicResolution", err)
		}
		if err := tgt.UpscaleTemporal(enc, nil, 32, 32, render3d.TemporalUpscaleInput{}); err != nil {
			t.Fatalf("UpscaleTemporal DisableDepth TAAU: %v", err)
		}
		dev.Submit(enc.Finish())

		// No-compute (WebGL2 / GLES3) profile + lost device & restore test for TAAU + EASU.
		var (
			framesDrawn int
			viewDev     *gpu.Device
			viewTgt     *render3d.DynamicResolutionTarget
		)
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return gpu.View(cx, gpu.ViewProps{
				TestID:      "taau-webgl2-view",
				DepthFormat: gpu.FormatDepth24Plus,
				Style:       core.Style{Width: core.Pt(64), Height: core.Pt(64)},
				OnReady: func(d *gpu.Device) {
					viewDev = d
					if viewTgt != nil {
						_ = viewTgt.Close()
						viewTgt = nil
					}
					var err error
					viewTgt, err = render3d.NewDynamicResolutionTarget(cx, d, render3d.DynamicResolutionTargetOptions{
						Config: render3d.DynamicResolutionConfig{
							MinScale:      0.5,
							MaxScale:      1.0,
							InitialScale:  0.5,
							Filter:        render3d.DynamicResolutionTAAU,
							RCASSharpness: 0.25,
						},
					})
					if err != nil {
						t.Fatalf("NoGPUCompute NewDynamicResolutionTarget: %v", err)
					}
				},
				OnFrame: func(frame *gpu.Frame) {
					w, h := frame.Size()
					if w <= 0 || h <= 0 || viewTgt == nil || !viewTgt.Valid() {
						return
					}
					viewTgt.BeginFrame()
					p, err := viewTgt.Begin3D(frame, w, h, core.RGB(0x112233))
					if err != nil {
						t.Fatalf("NoGPUCompute Begin3D: %v", err)
					}
					p.End()
					if err := viewTgt.Upscale(frame, nil, w, h); err != nil {
						t.Fatalf("NoGPUCompute Upscale(TAAU): %v", err)
					}
					frame.Submit()
					framesDrawn++
				},
			})
		}, nsgotest.Size(64, 64), nsgotest.EditGPUFeatures(func(f *nsgotest.GPUFeatures) {
			// WebGL 2 and GLES 3 devices have no compute but at least four color targets, which NoGPUCompute limits to one.
			f.StorageBuffers, f.StorageTextures, f.Compute = false, false, false
		}))
		app.Advance(34 * time.Millisecond)
		if framesDrawn == 0 {
			t.Fatal("expected at least one TAAU frame without compute")
		}

		// Trigger GPU device loss: Valid() becomes false and new/upscale calls report ErrDeviceLost.
		app.TriggerGPUDeviceLost("id:taau-webgl2-view", nsgotest.GPULostContextLost, "context lost")
		if viewTgt.Valid() {
			t.Error("Valid() = true after TriggerGPUDeviceLost")
		}
		var gpuErr gpu.Error
		if _, err := render3d.NewDynamicResolutionTarget(nil, viewDev, render3d.DynamicResolutionTargetOptions{}); !errors.As(err, &gpuErr) || gpuErr.Code != gpu.ErrDeviceLost {
			t.Errorf("NewDynamicResolutionTarget on lost device = %v, want gpu.ErrDeviceLost", err)
		}
		if err := viewTgt.UpscaleTemporal(viewDev.BeginEncoder(), nil, 64, 64, render3d.TemporalUpscaleInput{}); !errors.As(err, &gpuErr) || gpuErr.Code != gpu.ErrDeviceLost {
			t.Errorf("UpscaleTemporal on lost device = %v, want gpu.ErrDeviceLost", err)
		}

		// Restore GPU device and verify TAAU continues rendering cleanly.
		beforeRestore := framesDrawn
		app.RestoreGPUDevice("id:taau-webgl2-view")
		app.Advance(34 * time.Millisecond)
		if framesDrawn <= beforeRestore {
			t.Errorf("expected TAAU to resume rendering after RestoreGPUDevice (frames %d -> %d)", beforeRestore, framesDrawn)
		}
	})
}

// TAAU draws two color targets at once, so a device with one refuses it, while EASU, which shares its upscaler, works.
func TestDynamicResolutionOneColorTarget(t *testing.T) {
	for _, tc := range []struct {
		filter      render3d.DynamicResolutionFilter
		unsupported bool
	}{
		{render3d.DynamicResolutionEASU, false},
		{render3d.DynamicResolutionTAAU, true},
	} {
		t.Run(tc.filter.String(), func(t *testing.T) {
			var target *render3d.DynamicResolutionTarget
			var errs []error
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID: "one-target",
					Style:  core.Style{Width: core.Pt(32), Height: core.Pt(32)},
					OnReady: func(dev *gpu.Device) {
						if n := dev.Limits().MaxColorAttachments; n != 1 {
							t.Fatalf("MaxColorAttachments = %d, want 1", n)
						}
						var err error
						target, err = render3d.NewDynamicResolutionTarget(cx, dev, render3d.DynamicResolutionTargetOptions{
							Config: render3d.DynamicResolutionConfig{MinScale: 0.5, MaxScale: 1, InitialScale: 0.5, Filter: tc.filter, RCASSharpness: 0.25},
						})
						if err != nil {
							t.Fatal(err)
						}
					},
					OnFrame: func(frame *gpu.Frame) {
						w, h := frame.Size()
						if target == nil || w <= 0 || h <= 0 {
							return
						}
						target.BeginFrame()
						pass, err := target.Begin3D(frame, w, h, core.RGB(0x112233))
						if err != nil {
							t.Fatal(err)
						}
						pass.End()
						errs = append(errs, target.Upscale(frame, nil, w, h))
						frame.Submit()
					},
				})
			}, nsgotest.Size(32, 32), nsgotest.NoGPUCompute())
			app.Advance(34 * time.Millisecond)
			if len(errs) == 0 {
				t.Fatal("no frame was drawn")
			}
			for _, err := range errs {
				if got := errors.Is(err, gpu.ErrUnsupported); got != tc.unsupported || !got && err != nil {
					t.Fatalf("Upscale = %v, want unsupported %v", err, tc.unsupported)
				}
			}
			if err := target.Close(); err != nil {
				t.Fatalf("Close: %v", err)
			}
		})
	}
}

func TestDynamicResolutionTAAUReviewRegressions(t *testing.T) {
	// 1. Uniform ring growth strictly between Pass 1 (EASU/TAAU) and Pass 2 (RCAS) in the same encoder.
	t.Run("RingGrowthBetweenPass1AndPass2", func(t *testing.T) {
		const w, h = 16, 16
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		dstEASU, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "ring-dst-easu",
			Width:     w,
			Height:    h,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture dstEASU: %v", err)
		}
		defer func() { _ = dstEASU.Close() }()

		dstTAAU, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "ring-dst-taau",
			Width:     w,
			Height:    h,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture dstTAAU: %v", err)
		}
		defer func() { _ = dstTAAU.Close() }()

		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: gpu.FormatRGBA8Unorm,
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionEASU,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}
		defer func() { _ = tgt.Close() }()

		// Initial ring capacity is 32 slots. Issue 31 single-slot pure-EASU calls so ringCursor == 31
		// (ringCap - 1), then issue EASU+RCAS (Pass 1 writes slot 31 of old ring, Pass 2 grows ring to 64
		// and writes slot 0 of new ring), then fill to 63 and issue TAAU (crossing 63 -> 64 between Pass 1 & 2).
		tgt.BeginFrame()
		enc := dev.BeginEncoder()
		p3d, err := tgt.Begin3D(enc, w, h, core.RGB(0x20c060))
		if err != nil {
			t.Fatalf("Begin3D: %v", err)
		}
		p3d.End()
		for i := range 31 {
			if err := tgt.UpscaleTemporal(enc, dstEASU, w, h, render3d.TemporalUpscaleInput{}); err != nil {
				t.Fatalf("pure EASU #%d: %v", i, err)
			}
		}
		// Crossing 31 -> 32 right between Pass 1 (EASU) and Pass 2 (RCAS):
		if err := tgt.UpscaleTemporal(enc, dstEASU, w, h, render3d.TemporalUpscaleInput{Sharpness: 0.4}); err != nil {
			t.Fatalf("EASU+RCAS across ring growth: %v", err)
		}
		// Advance cursor from 1 to 63 (62 pure EASU calls), then run TAAU crossing 63 -> 64 between Pass 1 & Pass 2.
		for i := range 62 {
			if err := tgt.UpscaleTemporal(enc, dstTAAU, w, h, render3d.TemporalUpscaleInput{}); err != nil {
				t.Fatalf("pad EASU #%d: %v", i, err)
			}
		}
		tgt.SetFilter(render3d.DynamicResolutionTAAU)
		if err := tgt.UpscaleTemporal(enc, dstTAAU, w, h, render3d.TemporalUpscaleInput{Sharpness: 0.3}); err != nil {
			t.Fatalf("TAAU across ring growth: %v", err)
		}
		dev.Submit(enc.Finish())
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		tgt.BeginFrame()

		imgE := upscaleReadRGBA8Tex(t, dev, dstEASU)
		imgT := upscaleReadRGBA8Tex(t, dev, dstTAAU)
		for _, tc := range []struct {
			name string
			img  *image.RGBA
		}{
			{"EASU+RCAS", imgE},
			{"TAAU+RCAS", imgT},
		} {
			px := tc.img.RGBAAt(w/2, h/2)
			if px.R < 24 || px.R > 42 || px.G < 180 || px.G > 204 || px.B < 86 || px.B > 106 {
				t.Errorf("%s after pass-boundary ring growth = %+v, want ~(32,192,96)", tc.name, px)
			}
		}
	})

	// 2. VelocitySubViewport & ReactiveSubViewport with smaller texture than t.alloc under capacity hysteresis.
	t.Run("SubViewportVelocityReactiveUnderHysteresis", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer func() { _ = camBuf.Close() }()
		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		camBuf.WriteCamera(cam)

		scenePipe := upscaleMakeScenePipeline(t, dev, camBuf.Layout(), gpu.FormatRGBA16Float, gpu.FormatDepth24Plus, false)
		grayMesh, err := render3d.UploadMesh(nil, dev, upscaleMovingBoxMesh(0, 0, 1.0,
			math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25},
			math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25},
		), render3d.MeshUpload{Label: "hyst-gray"})
		if err != nil {
			t.Fatalf("UploadMesh gray: %v", err)
		}
		defer func() { _ = grayMesh.Close() }()

		greenMesh, err := render3d.UploadMesh(nil, dev, upscaleMovingBoxMesh(0, 0, 1.0,
			math3d.Vec3{X: 0, Y: 1, Z: 0},
			math3d.Vec3{X: 0, Y: 1, Z: 0},
		), render3d.MeshUpload{Label: "hyst-green"})
		if err != nil {
			t.Fatalf("UploadMesh green: %v", err)
		}
		defer func() { _ = greenMesh.Close() }()

		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA16Float,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: gpu.FormatRGBA8Unorm,
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionTAAU,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}
		defer func() { _ = tgt.Close() }()

		// Allocate at 64x64, then render at 40x40 (within 2x hysteresis -> alloc remains 64x64, scaled=20x20).
		if err := tgt.EnsureCapacity(64, 64); err != nil {
			t.Fatalf("EnsureCapacity(64,64): %v", err)
		}
		const nativeW, nativeH = 40, 40
		const scaledW, scaledH = 20, 20

		dst40, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "hyst-dst-40",
			Width:     nativeW,
			Height:    nativeH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture dst40: %v", err)
		}
		defer func() { _ = dst40.Close() }()

		// Reactive and Velocity textures are sized to native 40x40 (smaller than alloc 64x64!),
		// with active sub-viewport data in [0..20, 0..20].
		reactTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "hyst-react-40",
			Width:     nativeW,
			Height:    nativeH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			t.Fatalf("CreateTexture reactTex: %v", err)
		}
		defer func() { _ = reactTex.Close() }()

		velTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "hyst-vel-40",
			Width:     nativeW,
			Height:    nativeH,
			MipLevels: 1,
			Format:    gpu.FormatRGBA16Float,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		})
		if err != nil {
			t.Fatalf("CreateTexture velTex: %v", err)
		}
		defer func() { _ = velTex.Close() }()

		// Converge 3 frames on gray with zero reactive & zero velocity.
		zeroR := make([]byte, nativeW*nativeH*4)
		zeroV := make([]byte, nativeW*nativeH*8)
		dev.WriteTextureMip(reactTex, 0, 0, zeroR, nativeW*4)
		dev.WriteTextureMip(velTex, 0, 0, zeroV, nativeW*8)
		for range 3 {
			tgt.BeginFrame()
			enc := dev.BeginEncoder()
			p, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
			if err != nil {
				t.Fatalf("Begin3D: %v", err)
			}
			p.SetPipeline(scenePipe)
			p.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			grayMesh.Draw(p)
			p.End()
			if err := tgt.UpscaleTemporal(enc, dst40, nativeW, nativeH, render3d.TemporalUpscaleInput{
				Camera:              cam,
				Velocity:            velTex,
				VelocitySubViewport: true,
				Reactive:            reactTex,
				ReactiveSubViewport: true,
			}); err != nil {
				t.Fatalf("UpscaleTemporal warmup: %v", err)
			}
			dev.Submit(enc.Finish())
		}
		if aw, ah := tgt.AllocatedSize(); aw != 64 || ah != 64 {
			t.Fatalf("expected hysteresis alloc (64,64), got (%d,%d)", aw, ah)
		}

		// Mark ONLY texels [16..19, 16..19] of the 40x40 reactive texture as reactive=255.
		// If WGSL mistakenly scaled by inv_alloc (1/64 instead of 1/40), native pixel (36, 36)
		// (sub_px=18) would sample at 18/64 = texel 11.25 of reactTex (where reactive == 0)!
		// With the fix (1/40), sub_px=18 samples at 18/40 = texel 18 (reactive == 255).
		edgeReact := make([]byte, nativeW*nativeH*4)
		for y := 16; y < scaledH; y++ {
			for x := 16; x < scaledW; x++ {
				off := (y*nativeW + x) * 4
				edgeReact[off+0] = 255
				edgeReact[off+3] = 255
			}
		}
		dev.WriteTextureMip(reactTex, 0, 0, edgeReact, nativeW*4)

		// Also put a large out-of-bounds velocity (+2.0, 0) in texels [16..19, 0..4] of velTex
		// so native pixel (36, 4) (sub_px=(18, 2)) rejects history immediately only if velTex is
		// sampled with 1/40 instead of 1/64.
		edgeVel := make([]byte, nativeW*nativeH*8)
		hTwo := upscaleEncodeFloat16(2.0)
		for y := 0; y < 4; y++ {
			for x := 16; x < scaledW; x++ {
				off := (y*nativeW + x) * 8
				binary.LittleEndian.PutUint16(edgeVel[off:], hTwo)
			}
		}
		dev.WriteTextureMip(velTex, 0, 0, edgeVel, nativeW*8)

		tgt.BeginFrame()
		enc := dev.BeginEncoder()
		p, err := tgt.Begin3D(enc, nativeW, nativeH, core.RGB(0x000000))
		if err != nil {
			t.Fatalf("Begin3D flash: %v", err)
		}
		p.SetPipeline(scenePipe)
		p.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		greenMesh.Draw(p)
		p.End()
		if err := tgt.UpscaleTemporal(enc, dst40, nativeW, nativeH, render3d.TemporalUpscaleInput{
			Camera:              cam,
			Velocity:            velTex,
			VelocitySubViewport: true,
			Reactive:            reactTex,
			ReactiveSubViewport: true,
		}); err != nil {
			t.Fatalf("UpscaleTemporal flash: %v", err)
		}
		dev.Submit(enc.Finish())

		img := upscaleReadRGBA8Tex(t, dev, dst40)
		if px := img.RGBAAt(36, 36); px.G < 245 || px.R > 8 {
			t.Errorf("sub-viewport Reactive under hysteresis at (36,36) = %+v, want immediate green", px)
		}
		if px := img.RGBAAt(36, 4); px.G < 245 || px.R > 8 {
			t.Errorf("sub-viewport Velocity under hysteresis at (36,4) = %+v, want immediate green via OOB reprojection", px)
		}
	})

	// 3. Texture descriptor validation & explicit scaledW x scaledH input.Depth support.
	t.Run("TextureValidationAndExplicitScaledDepth", func(t *testing.T) {
		const w, h = 32, 32
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			DisableDepth: true,
			ColorFormat:  gpu.FormatRGBA16Float,
			OutputFormat: gpu.FormatRGBA8Unorm,
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionTAAU,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}
		defer func() { _ = tgt.Close() }()

		enc := dev.BeginEncoder()
		p3d, err := tgt.Begin3D(enc, w, h, core.RGB(0x204060))
		if err != nil {
			t.Fatalf("Begin3D: %v", err)
		}
		p3d.End()

		cubeTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "bad-cube",
			Dimension: gpu.DimCube,
			Width:     16,
			Height:    16,
			Layers:    6,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled | gpu.TextureRenderAttachment,
		})
		if err != nil {
			t.Fatalf("CreateTexture cube: %v", err)
		}
		defer func() { _ = cubeTex.Close() }()

		unsampledColor, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "bad-unsampled",
			Width:     16,
			Height:    16,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureRenderAttachment,
		})
		if err != nil {
			t.Fatalf("CreateTexture unsampled: %v", err)
		}
		defer func() { _ = unsampledColor.Close() }()

		sampledOnlyColor, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "bad-dst-no-attach",
			Width:     w,
			Height:    h,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture sampledOnly: %v", err)
		}
		defer func() { _ = sampledOnlyColor.Close() }()

		stencilTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "bad-stencil",
			Width:     16,
			Height:    16,
			MipLevels: 1,
			Format:    gpu.FormatStencil8,
			Usage:     gpu.TextureRenderAttachment,
		})
		if err != nil {
			t.Fatalf("CreateTexture stencil: %v", err)
		}
		defer func() { _ = stencilTex.Close() }()

		smallDepth, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "bad-small-depth",
			Width:     8,
			Height:    8,
			MipLevels: 1,
			Format:    gpu.FormatDepth24Plus,
			Usage:     gpu.TextureSampled | gpu.TextureRenderAttachment,
		})
		if err != nil {
			t.Fatalf("CreateTexture smallDepth: %v", err)
		}
		defer func() { _ = smallDepth.Close() }()

		goodScaledDepth, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "good-scaled-depth",
			Width:     16,
			Height:    16,
			MipLevels: 1,
			Format:    gpu.FormatDepth24Plus,
			Usage:     gpu.TextureSampled | gpu.TextureRenderAttachment,
		})
		if err != nil {
			t.Fatalf("CreateTexture goodScaledDepth: %v", err)
		}
		defer func() { _ = goodScaledDepth.Close() }()

		// Clear goodScaledDepth to 0.5 so it's initialized for sampling.
		dp := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label: "clear-scaled-depth",
			DepthStencil: &gpu.DepthStencilAttachment{
				Texture:      goodScaledDepth,
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   0.5,
			},
		})
		dp.End()

		cases := []struct {
			name string
			dst  *gpu.Texture
			in   render3d.TemporalUpscaleInput
		}{
			{"dst cube", cubeTex, render3d.TemporalUpscaleInput{}},
			{"dst missing RenderAttachment", sampledOnlyColor, render3d.TemporalUpscaleInput{}},
			{"dst depth format", goodScaledDepth, render3d.TemporalUpscaleInput{}},
			{"velocity cube", nil, render3d.TemporalUpscaleInput{Velocity: cubeTex}},
			{"velocity missing Sampled", nil, render3d.TemporalUpscaleInput{Velocity: unsampledColor}},
			{"velocity depth format", nil, render3d.TemporalUpscaleInput{Velocity: goodScaledDepth}},
			{"reactive missing Sampled", nil, render3d.TemporalUpscaleInput{Reactive: unsampledColor}},
			{"reactive depth format", nil, render3d.TemporalUpscaleInput{Reactive: goodScaledDepth}},
			{"depth color format", nil, render3d.TemporalUpscaleInput{Depth: sampledOnlyColor}},
			{"depth stencil8 only", nil, render3d.TemporalUpscaleInput{Depth: stencilTex}},
			{"depth smaller than scaled", nil, render3d.TemporalUpscaleInput{Depth: smallDepth}},
		}
		for _, tc := range cases {
			if err := tgt.UpscaleTemporal(enc, tc.dst, w, h, tc.in); !errors.Is(err, render3d.ErrInvalidDynamicResolution) {
				t.Errorf("%s: got %v, want ErrInvalidDynamicResolution", tc.name, err)
			}
		}

		// Valid explicit scaledW x scaledH (16x16) depth texture succeeds cleanly.
		if err := tgt.UpscaleTemporal(enc, nil, w, h, render3d.TemporalUpscaleInput{
			Depth: goodScaledDepth,
		}); err != nil {
			t.Fatalf("explicit scaledW x scaledH Depth failed: %v", err)
		}
		dev.Submit(enc.Finish())
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error with explicit scaled depth: %v", err)
		}
	})

	// 4. Single-channel NaN scrubbing in EASU+RCAS and TAAU.
	t.Run("SingleChannelNaNScrubbing", func(t *testing.T) {
		const w, h = 16, 16
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		hdrDst, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "nan-hdr-dst",
			Width:     w,
			Height:    h,
			MipLevels: 1,
			Format:    gpu.FormatRGBA16Float,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc | gpu.TextureSampled,
		})
		if err != nil {
			t.Fatalf("CreateTexture hdrDst: %v", err)
		}
		defer func() { _ = hdrDst.Close() }()

		// Fill active 8x8 sub-viewport with (NaN, 0.5, 0.25, 1.0) in float16.
		nanBits := uint16(0x7e00) // quiet NaN in IEEE 754 binary16
		hHalf := upscaleEncodeFloat16(0.5)
		hQuarter := upscaleEncodeFloat16(0.25)
		hOne := upscaleEncodeFloat16(1.0)
		texData := make([]byte, w*h*8)
		for y := range h {
			for x := range w {
				off := (y*w + x) * 8
				binary.LittleEndian.PutUint16(texData[off+0:], nanBits)
				binary.LittleEndian.PutUint16(texData[off+2:], hHalf)
				binary.LittleEndian.PutUint16(texData[off+4:], hQuarter)
				binary.LittleEndian.PutUint16(texData[off+6:], hOne)
			}
		}

		for _, tc := range []struct {
			name   string
			filter render3d.DynamicResolutionFilter
		}{
			{"EASU+RCAS", render3d.DynamicResolutionEASU},
			{"TAAU+RCAS", render3d.DynamicResolutionTAAU},
		} {
			tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
				ColorFormat:  gpu.FormatRGBA16Float,
				DepthFormat:  gpu.FormatDepth24Plus,
				OutputFormat: gpu.FormatRGBA16Float,
				Config: render3d.DynamicResolutionConfig{
					MinScale:      0.5,
					MaxScale:      1.0,
					InitialScale:  0.5,
					Filter:        tc.filter,
					RCASSharpness: 0.5,
				},
			})
			if err != nil {
				t.Fatalf("NewDynamicResolutionTarget(%s): %v", tc.name, err)
			}
			enc0 := dev.BeginEncoder()
			p, _ := tgt.Begin3D(enc0, w, h, core.RGB(0))
			p.End()
			dev.Submit(enc0.Finish())

			dev.WriteTextureMip(tgt.ColorTexture(), 0, 0, texData, w*8)
			enc := dev.BeginEncoder()
			if err := tgt.UpscaleTemporal(enc, hdrDst, w, h, render3d.TemporalUpscaleInput{}); err != nil {
				t.Fatalf("UpscaleTemporal(%s): %v", tc.name, err)
			}
			dev.Submit(enc.Finish())

			raw := upscaleReadRawTex(t, dev, hdrDst)
			idx := ((h/2)*w + (w / 2)) * 8
			r := upscaleDecodeFloat16(binary.LittleEndian.Uint16(raw[idx+0:]))
			g := upscaleDecodeFloat16(binary.LittleEndian.Uint16(raw[idx+2:]))
			b := upscaleDecodeFloat16(binary.LittleEndian.Uint16(raw[idx+4:]))
			if math.IsNaN(float64(r)) || math.IsInf(float64(r), 0) || r != 0 {
				t.Errorf("%s R channel = %v, want 0 (scrubbed NaN)", tc.name, r)
			}
			if !(math.Abs(float64(g-0.5)) <= 0.03) || !(math.Abs(float64(b-0.25)) <= 0.03) {
				t.Errorf("%s finite G,B channels = (%v, %v), want ~(0.5, 0.25)", tc.name, g, b)
			}
			_ = tgt.Close()
		}
	})

	// 5. Infinite reversed-Z sky reprojection with Near = 20.0, Far = +Inf under pure translation.
	t.Run("InfiniteReversedZSkyNear20", func(t *testing.T) {
		const w, h = 24, 24
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA16Float,
			DepthFormat:  gpu.FormatDepth32Float,
			OutputFormat: gpu.FormatRGBA8Unorm,
			ReversedZ:    true,
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionTAAU,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}
		defer func() { _ = tgt.Close() }()

		// Perspective reversed-Z with Near=20, Far=+Inf. Pure camera translation should produce
		// ZERO parallax on sky (depth == 0.0) so prev_uv == in.uv and no horizontal shift occurs.
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.DegToRad(60), 1, 20.0, float32(math.Inf(1)))
		cam.Projection.ReversedZ = true
		cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -100}, math3d.Vec3Up())

		// Write a sky texture: left half bright red, right half bright blue (depth remains 0.0 sky!).
		skyData := make([]byte, w*h*8)
		hOne := upscaleEncodeFloat16(1.0)
		for y := range h {
			for x := range w {
				off := (y*w + x) * 8
				if x < 6 { // left half of 12x12 active sub-viewport
					binary.LittleEndian.PutUint16(skyData[off+0:], hOne)
				} else {
					binary.LittleEndian.PutUint16(skyData[off+4:], hOne)
				}
				binary.LittleEndian.PutUint16(skyData[off+6:], hOne)
			}
		}

		for f := range 3 {
			// Large pure translation (+50 per frame, NO rotation): infinite sky must NOT shift!
			tx := float32(f) * 50.0
			cam.Pos = math3d.Vec3{X: tx, Y: 0, Z: 0}
			cam.LookAt(math3d.Vec3{X: tx, Y: 0, Z: -100}, math3d.Vec3Up())

			tgt.BeginFrame()
			enc0 := dev.BeginEncoder()
			p, err := tgt.Begin3D(enc0, w, h, core.RGB(0))
			if err != nil {
				t.Fatalf("Begin3D: %v", err)
			}
			p.End()
			dev.Submit(enc0.Finish())

			dev.WriteTextureMip(tgt.ColorTexture(), 0, 0, skyData, w*8)
			enc := dev.BeginEncoder()
			if err := tgt.UpscaleTemporal(enc, nil, w, h, render3d.TemporalUpscaleInput{
				Camera:    cam,
				HasJitter: true,
			}); err != nil {
				t.Fatalf("UpscaleTemporal sky frame %d: %v", f, err)
			}
			dev.Submit(enc.Finish())
		}

		img := sr.Image()
		// Left interior (x=4) stays pure red, right interior (x=20) stays pure blue (no parallax shift!).
		left := img.RGBAAt(4, h/2)
		right := img.RGBAAt(20, h/2)
		if left.R < 245 || left.B > 8 {
			t.Errorf("infinite reversed-Z sky left pixel = %+v, want pure red (no false parallax)", left)
		}
		if right.B < 245 || right.R > 8 {
			t.Errorf("infinite reversed-Z sky right pixel = %+v, want pure blue (no false parallax)", right)
		}
	})

	// 6. SetFilter resets history on TAAU round-trip, and BeginFrame clears stale ApplyJitter state.
	t.Run("SetFilterResetHistoryAndBeginFrameClearsJitter", func(t *testing.T) {
		const w, h = 24, 24
		sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA16Float,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: gpu.FormatRGBA8Unorm,
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionTAAU,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}
		defer func() { _ = tgt.Close() }()

		cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 2}, 2, 1, 0.1, 10)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

		// Converge TAAU on bright red, applying non-zero jitter.
		for f := range uint64(3) {
			tgt.BeginFrame()
			tgt.ApplyJitterForSize(cam, f+1, w, h)
			enc := dev.BeginEncoder()
			p, _ := tgt.Begin3D(enc, w, h, core.RGB(0xff0000))
			p.End()
			if err := tgt.UpscaleTemporal(enc, nil, w, h, render3d.TemporalUpscaleInput{Camera: cam}); err != nil {
				t.Fatalf("UpscaleTemporal red #%d: %v", f, err)
			}
			dev.Submit(enc.Finish())
		}

		// Round-trip filter TAAU -> Bilinear -> TAAU must reset temporal history.
		tgt.SetFilter(render3d.DynamicResolutionBilinear)
		tgt.SetFilter(render3d.DynamicResolutionTAAU)

		// BeginFrame must clear stale appliedJitterPx; switching to direct cam.SetSubPixelJitter(0,0,0,0)
		// must render unjittered pure blue with zero red carryover.
		tgt.BeginFrame()
		cam.SetSubPixelJitter(0, 0, 0, 0)
		enc := dev.BeginEncoder()
		p, _ := tgt.Begin3D(enc, w, h, core.RGB(0x0000ff))
		p.End()
		if err := tgt.UpscaleTemporal(enc, nil, w, h, render3d.TemporalUpscaleInput{Camera: cam}); err != nil {
			t.Fatalf("UpscaleTemporal blue after filter round-trip: %v", err)
		}
		dev.Submit(enc.Finish())

		px := sr.Image().RGBAAt(w/2, h/2)
		if px.B < 245 || px.R > 4 {
			t.Errorf("after SetFilter TAAU round-trip got %+v, want pure blue (history must be reset)", px)
		}

		// Verify BeginFrame clears stale ApplyJitter by checking an edge with ApplyJitter on frame N
		// vs direct zero jitter on frame N+1 (matching an unjittered baseline exactly).
		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		defer func() { _ = camBuf.Close() }()
		scenePipe := upscaleMakeScenePipeline(t, dev, camBuf.Layout(), gpu.FormatRGBA16Float, gpu.FormatDepth24Plus, false)
		edgeMesh, err := render3d.UploadMesh(nil, dev, upscaleRotatedEdgeMesh(
			0,
			math3d.Vec3{X: 1, Y: 1, Z: 1},
			math3d.Vec3{X: 0, Y: 0, Z: 0},
		), render3d.MeshUpload{Label: "jitter-clear-edge"})
		if err != nil {
			t.Fatalf("UploadMesh edge: %v", err)
		}
		defer func() { _ = edgeMesh.Close() }()

		// Frame A: apply big jitter (+0.5, 0) via ApplyJitterForSize.
		tgt.BeginFrame()
		tgt.ApplyJitterForSize(cam, 2, w, h) // non-zero Halton jitter
		cam.SetSubPixelJitter(0, 0, 0, 0)

		// Frame B: BeginFrame clears appliedJitterPx; render unjittered with ResetHistory.
		tgt.BeginFrame()
		tgt.ResetHistory()
		camBuf.WriteCamera(cam)
		encB := dev.BeginEncoder()
		pB, _ := tgt.Begin3D(encB, w, h, core.RGB(0))
		pB.SetPipeline(scenePipe)
		pB.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		edgeMesh.Draw(pB)
		pB.End()
		if err := tgt.UpscaleTemporal(encB, nil, w, h, render3d.TemporalUpscaleInput{Camera: cam}); err != nil {
			t.Fatalf("UpscaleTemporal after BeginFrame jitter clear: %v", err)
		}
		dev.Submit(encB.Finish())
		gotImg := image.NewRGBA(sr.Image().Bounds())
		copy(gotImg.Pix, sr.Image().Pix)

		// Compare against explicit HasJitter: true, JitterPixels: (0,0) reference.
		tgt.BeginFrame()
		tgt.ResetHistory()
		encC := dev.BeginEncoder()
		pC, _ := tgt.Begin3D(encC, w, h, core.RGB(0))
		pC.SetPipeline(scenePipe)
		pC.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		edgeMesh.Draw(pC)
		pC.End()
		if err := tgt.UpscaleTemporal(encC, nil, w, h, render3d.TemporalUpscaleInput{
			Camera:    cam,
			HasJitter: true,
		}); err != nil {
			t.Fatalf("UpscaleTemporal explicit zero jitter: %v", err)
		}
		dev.Submit(encC.Finish())
		if rmse := upscaleRMSE(gotImg, sr.Image(), 0); !(rmse <= 0.01) {
			t.Errorf("BeginFrame did not clear stale ApplyJitter state: RMSE vs unjittered = %.4f", rmse)
		}
	})

	// 7. Mid-encoder resize BEFORE lazy upscaler init retires in-flight RT cleanly.
	t.Run("MidEncoderResizeBeforeUpscalerInit", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		dev := sr.Device()

		base := render3d.ResourceSummary()
		tgt, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: gpu.FormatRGBA8Unorm,
			Config: render3d.DynamicResolutionConfig{
				MinScale:     0.5,
				MaxScale:     1.0,
				InitialScale: 0.5,
				Filter:       render3d.DynamicResolutionBilinear,
			},
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}

		dst48, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label:     "pre-init-dst48",
			Width:     48,
			Height:    48,
			MipLevels: 1,
			Format:    gpu.FormatRGBA8Unorm,
			Usage:     gpu.TextureRenderAttachment | gpu.TextureCopySrc,
		})
		if err != nil {
			t.Fatalf("CreateTexture dst48: %v", err)
		}
		defer func() { _ = dst48.Close() }()

		// Two Begin3D calls with a grow (24x24 -> 48x48) in ONE encoder before upscaler is ever created:
		// old 24x24 RT must be retired (not closed mid-encoder!) until BeginFrame()/Close().
		enc := dev.BeginEncoder()
		p1, err := tgt.Begin3D(enc, 24, 24, core.RGB(0x102030))
		if err != nil {
			t.Fatalf("Begin3D 24x24: %v", err)
		}
		p1.End()
		p2, err := tgt.Begin3D(enc, 48, 48, core.RGB(0x4080c0))
		if err != nil {
			t.Fatalf("Begin3D 48x48: %v", err)
		}
		p2.End()
		if err := tgt.Upscale(enc, dst48, 48, 48); err != nil {
			t.Fatalf("Upscale 48x48: %v", err)
		}
		dev.Submit(enc.Finish())
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		tgt.BeginFrame()
		if err := tgt.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("ResourceSummary leak after pre-init mid-encoder resize: got %+v, want %+v", after, base)
		}
	})
}
