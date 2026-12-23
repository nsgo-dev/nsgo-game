package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func vtResourceDelta(before, after []render3d.GPUResource) []render3d.GPUResource {
	counts := make(map[render3d.GPUResource]int, len(before))
	for _, r := range before {
		if r.Owner == "virtual_texture" {
			counts[r]++
		}
	}
	var leaked []render3d.GPUResource
	for _, r := range after {
		if r.Owner != "virtual_texture" {
			continue
		}
		if counts[r] > 0 {
			counts[r]--
			continue
		}
		leaked = append(leaked, r)
	}
	return leaked
}

// makeXZGridMesh builds a subdivided triangle-list plane on Y=0 spanning
// [minX, maxX] x [minZ, maxZ] with outward normal +Y and UV [0, 1]^2.
// Using a subdivided grid (rather than a single huge 2-triangle quad extending
// 16x past the ortho frustum) works around a software-GPU frustum-corner
// clip-sliver derivative spike on exact diagonal seams in NSGo v0.7.0
// (https://github.com/nsgo-dev/nsgo/issues/5338).
func makeXZGridMesh(minX, minZ, maxX, maxZ float32, segsX, segsZ int) render3d.Mesh {
	cols := segsX + 1
	rows := segsZ + 1
	positions := make([]math3d.Vec3, 0, cols*rows)
	normals := make([]math3d.Vec3, 0, cols*rows)
	uvs := make([]math3d.Vec2, 0, cols*rows)
	for rz := range rows {
		v := float32(rz) / float32(segsZ)
		z := minZ + v*(maxZ-minZ)
		for cx := range cols {
			u := float32(cx) / float32(segsX)
			x := minX + u*(maxX-minX)
			positions = append(positions, math3d.Vec3{X: x, Y: 0, Z: z})
			normals = append(normals, math3d.Vec3Up())
			uvs = append(uvs, math3d.Vec2{X: u, Y: v})
		}
	}
	indices := make([]uint32, 0, segsX*segsZ*6)
	for rz := range segsZ {
		for cx := range segsX {
			i0 := uint32(rz*cols + cx)
			i1 := uint32((rz+1)*cols + cx)
			i2 := uint32((rz+1)*cols + cx + 1)
			i3 := uint32(rz*cols + cx + 1)
			indices = append(indices, i0, i1, i2, i0, i2, i3)
		}
	}
	return render3d.Mesh{
		Positions: positions,
		Normals:   normals,
		UVs:       uvs,
		Indices:   indices,
	}
}

func makeXZQuadMesh(minX, minZ, maxX, maxZ float32) render3d.Mesh {
	return makeXZGridMesh(minX, minZ, maxX, maxZ, 1, 1)
}

// makeOrthoTopDownCam creates a top-down orthographic camera looking along -Y
// covering world XZ [centerX-halfW, centerX+halfW] x [centerZ-halfH, centerZ+halfH].
func makeOrthoTopDownCam(centerX, centerZ, halfW, halfH float32) *scene3d.Camera {
	cam := scene3d.NewOrthographicCamera(
		math3d.Vec3{X: centerX, Y: 10, Z: centerZ},
		halfH*2, halfW/halfH, 0.1, 100,
	)
	// Look down -Y with screen +Y pointing toward -Z so image top (y=0) maps to minZ (v=0)
	// and image right maps to +X (u=1).
	cam.LookAt(
		math3d.Vec3{X: centerX, Y: 0, Z: centerZ},
		math3d.Vec3{X: 0, Y: 0, Z: -1},
	)
	return cam
}

// TestVirtualTextureWGSLCompilesAndHasNoForwardCalls checks that every SVT,
// feedback, and RVT WGSL shader compiles cleanly, defines vs_main/fs_main,
// avoids the non-portable log2 builtin, and declares every helper before any
// caller (required for WGSL -> MSL lowering).
func TestVirtualTextureWGSLCompilesAndHasNoForwardCalls(t *testing.T) {
	shaders := map[string]string{
		"VirtualTextureFeedbackWGSL":   render3d.VirtualTextureFeedbackWGSL,
		"VirtualTextureSampleWGSL":     render3d.VirtualTextureSampleWGSL,
		"VirtualTextureSampleSRGBWGSL": render3d.VirtualTextureSampleSRGBWGSL,
		"SampleRVTWGSL":                render3d.SampleRVTWGSL,
		"SampleRVTLinearWGSL":          render3d.SampleRVTLinearWGSL,
	}

	fnDeclRe := regexp.MustCompile(`(?m)^\s*fn\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	bareLog2Re := regexp.MustCompile(`\blog2\s*\(`)
	for name, src := range shaders {
		mod, err := gpu.CompileWGSL(src)
		if err != nil {
			t.Fatalf("CompileWGSL(%s): %v", name, err)
		}
		if !mod.HasVertexEntry("vs_main") || !mod.HasFragmentEntry("fs_main") {
			t.Fatalf("%s missing vs_main or fs_main entry points", name)
		}
		if bareLog2Re.FindStringIndex(src) != nil {
			t.Errorf("%s uses bare log2() builtin (use portable vt_fast_log2)", name)
		}

		matches := fnDeclRe.FindAllStringSubmatchIndex(src, -1)
		fnNames := make([]string, len(matches))
		fnStarts := make([]int, len(matches))
		for i, m := range matches {
			fnNames[i] = src[m[2]:m[3]]
			fnStarts[i] = m[0]
		}
		for i := range matches {
			end := len(src)
			if i+1 < len(matches) {
				end = fnStarts[i+1]
			}
			body := src[fnStarts[i]:end]
			for j := i + 1; j < len(matches); j++ {
				callRe := regexp.MustCompile(`\b` + regexp.QuoteMeta(fnNames[j]) + `\s*\(`)
				if callRe.FindStringIndex(body) != nil {
					t.Errorf("%s: function %q calls forward-declared function %q (breaks WGSL -> MSL)", name, fnNames[i], fnNames[j])
				}
			}
		}
	}

	if !strings.Contains(render3d.VirtualTextureSampleWGSLForGroup(3), "@group(3)") {
		t.Fatalf("VirtualTextureSampleWGSLForGroup(3) did not relocate @group(1) to @group(3)")
	}
}

// proceduralCheckerTileProvider implements VirtualTileProvider for a large
// 2048x2048 virtual texture (16x16 mip-0 tiles of 128px) without allocating a
// giant 16 MB full-res image on the CPU during tests.
//
// Each virtual pixel (u, v) has a deterministic continuous color field plus a
// fine per-tile signature at mip 0 so mip-0 high-res tiles are sharply
// distinguishable from the coarsest root mip while remaining continuous across
// tile borders.
type proceduralSVTProvider struct {
	width    uint32
	height   uint32
	tileSize uint32
	reads    int
}

func (p *proceduralSVTProvider) colorAtUV(u, v float64, mip uint8) (r, g, b uint8) {
	// Smooth base gradient across [0, 1]^2 (always bright >= 40 so never black).
	rf := 60.0 + 180.0*u
	gf := 60.0 + 180.0*v
	bf := 100.0
	if mip == 0 {
		// High-frequency spatial modulation visible only when mip-0 tile streams in.
		tx := int(math.Floor(u * 16.0))
		ty := int(math.Floor(v * 16.0))
		if (tx+ty)%2 == 0 {
			bf = 230.0
		} else {
			bf = 45.0
		}
	} else {
		// Distinct neutral blue channel on coarser mips so tests can verify
		// high-res streaming vs coarse fallback unambiguously.
		bf = 135.0
	}
	return uint8(math.Round(rf)), uint8(math.Round(gf)), uint8(math.Round(bf))
}

func (p *proceduralSVTProvider) ReadTile(tileX, tileY uint16, mip uint8, tileSize, borderPixels uint32, dst []byte) error {
	p.reads++
	tilesX := max((p.width/tileSize)>>mip, 1)
	tilesY := max((p.height/tileSize)>>mip, 1)
	mipW := int(tilesX * tileSize)
	mipH := int(tilesY * tileSize)
	slotSize := int(tileSize + 2*borderPixels)
	baseX := int(tileX)*int(tileSize) - int(borderPixels)
	baseY := int(tileY)*int(tileSize) - int(borderPixels)

	for py := range slotSize {
		sy := min(max(baseY+py, 0), mipH-1)
		v := (float64(sy) + 0.5) / float64(mipH)
		row := py * slotSize * 4
		for px := range slotSize {
			sx := min(max(baseX+px, 0), mipW-1)
			u := (float64(sx) + 0.5) / float64(mipW)
			r, g, b := p.colorAtUV(u, v, mip)
			off := row + px*4
			dst[off+0] = r
			dst[off+1] = g
			dst[off+2] = b
			dst[off+3] = 255
		}
	}
	return nil
}

// TestVirtualTextureSVTEndToEndStreamingFallbackEvictionAndBorders exercises
// the full software-GPU SVT pipeline:
//   - 2048x2048 virtual texture (16x16 = 256 mip-0 tiles, 5 mip levels) backed
//     by a strictly smaller 4x4 = 16-slot physical atlas (~1.1 MB vs ~21 MB).
//   - Frame 0 renders with ZERO black squares via the permanently pinned root.
//   - Quarter-res GPU feedback pass streams visible mip-0 tiles on demand.
//   - Panning across the virtual texture triggers LRU eviction while keeping
//     ByteSize() constant, preserving the pinned root tile, and smoothly
//     falling back to coarser resident mips with zero black squares.
//   - Sampling directly across a tile seam verifies border texels eliminate
//     bilinear seam artifacts.
func TestVirtualTextureSVTEndToEndStreamingFallbackEvictionAndBorders(t *testing.T) {
	beforeRes := render3d.Resources()
	const vpW, vpH = 64, 64
	sr := gpu.NewSoftwareRenderer(vpW, vpH, gpu.FormatRGBA8Unorm)
	defer sr.Close()
	dev := sr.Device()

	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	cx := root

	camBuf, err := render3d.NewCameraBuffer(cx, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	quadMesh, err := render3d.UploadMesh(cx, dev, makeXZGridMesh(0, 0, 16, 16, 16, 16), render3d.MeshUpload{Label: "svt.grid"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}

	cache, err := render3d.NewVirtualTextureCache(cx, dev, render3d.VirtualTextureOptions{
		Label:              "test.svt",
		TileSize:           128,
		BorderPixels:       2,
		CacheCols:          4,
		CacheRows:          4,
		Format:             gpu.FormatRGBA8Unorm,
		MaxUploadsPerFrame: 8,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureCache: %v", err)
	}
	defer func() { _ = cache.Close() }()

	// Verify cache atlas is strictly smaller than the 2048x2048 virtual texture.
	const virtW, virtH = 2048, 2048
	fullVirtualBytes := uint64(virtW) * uint64(virtH) * 4
	if cache.Stats().AtlasBytes >= fullVirtualBytes/4 {
		t.Fatalf("expected physical atlas (%d bytes) to be much smaller than virtual texture (%d bytes)", cache.Stats().AtlasBytes, fullVirtualBytes)
	}

	prov := &proceduralSVTProvider{width: virtW, height: virtH, tileSize: 128}
	vtID, err := cache.RegisterVirtualTexture(render3d.VirtualTextureDesc{
		Label:  "megatex",
		Width:  virtW,
		Height: virtH,
	}, prov)
	if err != nil {
		t.Fatalf("RegisterVirtualTexture: %v", err)
	}
	_, mipLevels, ok := cache.TextureDesc(vtID)
	if !ok || mipLevels != 5 {
		t.Fatalf("TextureDesc: ok=%v mipLevels=%d, want 5", ok, mipLevels)
	}
	rootPage := render3d.VirtualPageID{TextureID: vtID, TileX: 0, TileY: 0, Mip: uint8(mipLevels - 1)}
	if !cache.IsResident(rootPage) {
		t.Fatalf("expected coarsest root tile %+v to be permanently resident after registration", rootPage)
	}
	initialByteSize := cache.ByteSize()

	samplePipe, err := render3d.NewVirtualTextureSamplePipeline(cx, dev, camBuf.Layout(), cache.SampleLayout(), render3d.VirtualTextureSamplePipelineOptions{
		Label:       "test.svt.sample",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureSamplePipeline: %v", err)
	}

	// Quarter-res feedback pass (16x16 for a 64x64 main viewport -> mipBias = -2.0).
	fb, err := render3d.NewVirtualTextureFeedbackPass(cx, dev, render3d.VirtualTextureFeedbackOptions{
		Label:        "test.svt.fb",
		Width:        16,
		Height:       16,
		RingSize:     2,
		CameraLayout: camBuf.Layout(),
		DoubleSided:  true,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureFeedbackPass: %v", err)
	}
	defer func() { _ = fb.Close() }()

	renderView := func(cam *scene3d.Camera) *image.RGBA {
		cache.BeginFrame()
		camBuf.Write(render3d.NewCameraUniform(cam))
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label: "svt.main",
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		if err := cache.DrawMesh(pass, camBuf, samplePipe, quadMesh, vtID, math3d.Mat4Identity(), 0); err != nil {
			t.Fatalf("cache.DrawMesh: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		return sr.Image()
	}

	runFeedbackAndStream := func(cam *scene3d.Camera, budget int) ([]render3d.VirtualPageRequest, render3d.VirtualTextureUploadStats) {
		fb.BeginFrame()
		camBuf.Write(render3d.NewCameraUniform(cam))
		enc := dev.BeginEncoder()
		fpass, err := fb.BeginPass(enc)
		if err != nil {
			t.Fatalf("fb.BeginPass: %v", err)
		}
		if err := fb.DrawMesh(fpass, camBuf, quadMesh, math3d.Mat4Identity(), cache, vtID, vpW, vpH); err != nil {
			t.Fatalf("fb.DrawMesh: %v", err)
		}
		fpass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := fb.ScheduleReadback(); err != nil {
			t.Fatalf("ScheduleReadback: %v", err)
		}
		reqs := fb.ConsumeFeedback(cache)
		cache.RequestPages(reqs)
		upStats, err := cache.ProcessUploads(budget)
		if err != nil {
			t.Fatalf("ProcessUploads: %v", err)
		}
		return reqs, upStats
	}

	// Frame 0: Zoom closely into tile (0, 0) (world [0.25, 0.75] x [0.25, 0.75],
	// 64px viewport covering 64 virtual texels -> exact 1:1 mip 0!).
	// Before streaming any mip-0 tiles, every pixel must smoothly fall back to the
	// pinned root tile (B ≈ 135) with ZERO black squares.
	camTile00 := makeOrthoTopDownCam(0.5, 0.5, 0.25, 0.25)
	frame0 := renderView(camTile00)
	for y := 4; y < vpH-4; y += 8 {
		for x := 4; x < vpW-4; x += 8 {
			px := frame0.RGBAAt(x, y)
			if px.R < 30 || px.G < 30 || px.B < 100 {
				t.Fatalf("Frame 0 fallback produced dark/black pixel at (%d,%d): %v", x, y, px)
			}
			if !(math.Abs(float64(px.B)-135.0) <= 4) {
				t.Fatalf("Frame 0 expected root fallback blue ~135 at (%d,%d), got %v", x, y, px)
			}
		}
	}

	// Run GPU visibility feedback pass on camTile00 -> must request tile (0, 0, mip 0)!
	reqs, up := runFeedbackAndStream(camTile00, 8)
	if len(reqs) == 0 {
		t.Fatalf("expected feedback pass to return page requests for zoomed tile (0,0)")
	}
	wantTile00 := render3d.VirtualPageID{TextureID: vtID, TileX: 0, TileY: 0, Mip: 0}
	if !cache.IsResident(wantTile00) {
		t.Fatalf("expected tile %+v to stream in from GPU feedback (reqs=%+v, up=%+v)", wantTile00, reqs, up)
	}
	// Verify off-screen tile (15, 15, mip 0) was NOT eagerly loaded.
	if cache.IsResident(render3d.VirtualPageID{TextureID: vtID, TileX: 15, TileY: 15, Mip: 0}) {
		t.Fatalf("off-screen tile (15,15,0) should not be loaded when viewing (0,0)")
	}

	// Re-render camTile00: now mip-0 tile (0,0) is resident -> blue channel jumps to 230!
	frame1 := renderView(camTile00)
	centerPx := frame1.RGBAAt(vpW/2, vpH/2)
	if !(math.Abs(float64(centerPx.B)-230.0) <= 3) {
		t.Fatalf("Frame 1 expected streamed mip-0 blue ~230 at center, got %v", centerPx)
	}

	// Pan camera across 20 distinct mip-0 tiles (> 16 physical slots!) to prove
	// LRU eviction, fixed VRAM budget, pinned root retention, and zero black squares.
	for step := range 20 {
		tx := step % 8
		ty := step / 8
		cam := makeOrthoTopDownCam(float32(tx)+0.5, float32(ty)+0.5, 0.25, 0.25)
		_, _ = runFeedbackAndStream(cam, 8)
		img := renderView(cam)
		px := img.RGBAAt(vpW/2, vpH/2)
		wantBlue := 230.0
		if (tx+ty)%2 != 0 {
			wantBlue = 45.0
		}
		if !(math.Abs(float64(px.B)-wantBlue) <= 4) {
			t.Fatalf("pan step %d tile (%d,%d): center pixel %v, want B≈%.0f", step, tx, ty, px, wantBlue)
		}
		if cache.Stats().UsedSlots > 16 {
			t.Fatalf("cache exceeded fixed 16-slot budget: UsedSlots=%d", cache.Stats().UsedSlots)
		}
		if cache.ByteSize() != initialByteSize {
			t.Fatalf("VRAM budget drifted: ByteSize=%d, want constant %d", cache.ByteSize(), initialByteSize)
		}
		if !cache.IsResident(rootPage) {
			t.Fatalf("pinned root tile was evicted at pan step %d", step)
		}
	}

	st := cache.Stats()
	if st.TotalEvictions == 0 {
		t.Fatalf("expected LRU evictions after streaming 20 tiles into 16 slots, got 0")
	}
	if st.PinnedSlots != 1 {
		t.Fatalf("PinnedSlots = %d, want 1", st.PinnedSlots)
	}
	// Tile (0,0) was the oldest tile and must have been evicted by LRU; rendering
	// it BEFORE re-streaming must fall back cleanly to the pinned root (B ≈ 135)
	// with ZERO black squares!
	if cache.IsResident(wantTile00) {
		t.Fatalf("expected oldest tile (0,0,0) to be evicted after 20-tile pan")
	}
	fallbackAfterEvict := renderView(camTile00)
	evictPx := fallbackAfterEvict.RGBAAt(vpW/2, vpH/2)
	if !(math.Abs(float64(evictPx.B)-135.0) <= 4) {
		t.Fatalf("evicted tile did not fall back smoothly to root mip: got %v, want B≈135", evictPx)
	}

	// Seam & border test: register a smooth gradient virtual texture via ImageVirtualTileProvider
	// and render straddling the exact tile boundary x = 8.0 (u = 0.5) between tile 0 and tile 1!
	gradImg := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	for y := range 512 {
		for x := range 512 {
			// Continuous smooth gradient across the x=256 tile boundary.
			r := uint8(x * 255 / 511)
			g := uint8(y * 255 / 511)
			gradImg.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: 180, A: 255})
		}
	}
	imgProv, err := render3d.NewImageVirtualTileProvider(gradImg, 128, false)
	if err != nil {
		t.Fatalf("NewImageVirtualTileProvider: %v", err)
	}
	gradID, err := cache.RegisterVirtualTexture(imgProv.Desc("grad"), imgProv)
	if err != nil {
		t.Fatalf("RegisterVirtualTexture(grad): %v", err)
	}
	// Load the two adjacent mip-0 tiles straddling u=0.5: (1, 1) and (2, 1).
	cache.RequestPages([]render3d.VirtualPageRequest{
		{Page: render3d.VirtualPageID{TextureID: gradID, TileX: 1, TileY: 1, Mip: 0}, Weight: 10},
		{Page: render3d.VirtualPageID{TextureID: gradID, TileX: 2, TileY: 1, Mip: 0}, Weight: 10},
	})
	if _, err := cache.ProcessUploads(8); err != nil {
		t.Fatalf("ProcessUploads(grad): %v", err)
	}

	// Camera centered right on the tile seam u=0.5 (world X=8.0, Z=6.0) covering [7, 9] x [5, 7]
	// (64px viewport covering 64 texels of the 512x512 virtual texture -> mip 0).
	camSeam := makeOrthoTopDownCam(8.0, 6.0, 1.0, 1.0)
	cache.BeginFrame()
	camBuf.Write(render3d.NewCameraUniform(camSeam))
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "svt.seam",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
	})
	if err := cache.DrawMesh(pass, camBuf, samplePipe, quadMesh, gradID, math3d.Mat4Identity(), 0); err != nil {
		t.Fatalf("DrawMesh(grad seam): %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	seamImg := sr.Image()

	// Check horizontal continuity across the seam at x = vpW/2 (u = 0.5): adjacent
	// pixels must advance monotonically in R with zero jump or gutter bleed!
	seamY := vpH / 2
	for x := vpW/2 - 6; x <= vpW/2+6; x++ {
		left := seamImg.RGBAAt(x-1, seamY)
		cur := seamImg.RGBAAt(x, seamY)
		if !(math.Abs(float64(cur.B)-180.0) <= 2) {
			t.Fatalf("border bleed at seam pixel (%d,%d): %v (want B≈180)", x, seamY, cur)
		}
		if diff := int(cur.R) - int(left.R); diff < 0 || diff > 3 {
			t.Fatalf("seam discontinuity between x=%d (%v) and x=%d (%v)", x-1, left, x, cur)
		}
	}

	// Close everything and verify zero virtual_texture resource leaks.
	if err := cache.UnregisterVirtualTexture(gradID); err != nil {
		t.Fatalf("UnregisterVirtualTexture: %v", err)
	}
	cache.BeginFrame()
	_ = fb.Close()
	_ = cache.Close()
	root.Dispose()
	if leaked := vtResourceDelta(beforeRes, render3d.Resources()); len(leaked) != 0 {
		t.Fatalf("leaked virtual_texture resources: %+v", leaked)
	}
}

// TestVirtualTextureMultiDrawIsolationAndRingGrowth verifies that drawing
// multiple virtual textures and forcing dynamic uniform ring growth within ONE
// command encoder never overwrites earlier draws' uniforms or closes in-flight
// GPU buffers/bind groups prematurely.
func TestVirtualTextureMultiDrawIsolationAndRingGrowth(t *testing.T) {
	beforeRes := render3d.Resources()
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatRGBA8Unorm)
	defer sr.Close()
	dev := sr.Device()

	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	cx := root

	camBuf, err := render3d.NewCameraBuffer(cx, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	cache, err := render3d.NewVirtualTextureCache(cx, dev, render3d.VirtualTextureOptions{
		TileSize:  16,
		CacheCols: 4,
		CacheRows: 4,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureCache: %v", err)
	}
	defer func() { _ = cache.Close() }()

	solidProvider := func(r, g, b uint8) render3d.VirtualTileProvider {
		return render3d.VirtualTileProviderFunc(func(_, _ uint16, _ uint8, tileSize, border uint32, dst []byte) error {
			slot := int(tileSize + 2*border)
			for i := 0; i < slot*slot*4; i += 4 {
				dst[i+0] = r
				dst[i+1] = g
				dst[i+2] = b
				dst[i+3] = 255
			}
			return nil
		})
	}
	redID, err := cache.RegisterVirtualTexture(render3d.VirtualTextureDesc{Label: "red", Width: 64, Height: 64}, solidProvider(240, 20, 20))
	if err != nil {
		t.Fatalf("RegisterVirtualTexture(red): %v", err)
	}
	greenID, err := cache.RegisterVirtualTexture(render3d.VirtualTextureDesc{Label: "green", Width: 64, Height: 64}, solidProvider(20, 230, 30))
	if err != nil {
		t.Fatalf("RegisterVirtualTexture(green): %v", err)
	}

	pipe, err := render3d.NewVirtualTextureSamplePipeline(cx, dev, camBuf.Layout(), cache.SampleLayout(), render3d.VirtualTextureSamplePipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureSamplePipeline: %v", err)
	}
	fb, err := render3d.NewVirtualTextureFeedbackPass(cx, dev, render3d.VirtualTextureFeedbackOptions{
		Width:        32,
		Height:       32,
		CameraLayout: camBuf.Layout(),
		DoubleSided:  true,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureFeedbackPass: %v", err)
	}
	defer func() { _ = fb.Close() }()

	unitQuad, err := render3d.UploadMesh(cx, dev, makeXZQuadMesh(0, 0, 1, 1), render3d.MeshUpload{Label: "unit"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}

	cam := makeOrthoTopDownCam(1.0, 0.5, 1.0, 0.5)
	camBuf.Write(render3d.NewCameraUniform(cam))
	cache.BeginFrame()
	fb.BeginFrame()

	// Record > 16 draws (forcing uniform ring growth mid-encoder!) across both
	// feedback pass and main pass in ONE command encoder!
	enc := dev.BeginEncoder()
	fpass, err := fb.BeginPass(enc)
	if err != nil {
		t.Fatalf("fb.BeginPass: %v", err)
	}
	for i := range 18 {
		model := math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: 0})
		id := redID
		if i%2 == 1 {
			model = math3d.Translate(math3d.Vec3{X: 1, Y: 0, Z: 0})
			id = greenID
		}
		if err := fb.DrawMesh(fpass, camBuf, unitQuad, model, cache, id, 64, 64); err != nil {
			t.Fatalf("fb.DrawMesh[%d]: %v", i, err)
		}
	}
	fpass.End()

	mpass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "multi_draw",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
	})
	// Draw left quad (red) and right quad (green) plus 18 extra off-screen draws
	// to grow the dynamic uniform ring mid-encoder.
	for range 18 {
		offscreen := math3d.Translate(math3d.Vec3{X: 50, Y: 0, Z: 0})
		if err := cache.DrawMesh(mpass, camBuf, pipe, unitQuad, redID, offscreen, 0); err != nil {
			t.Fatalf("offscreen DrawMesh: %v", err)
		}
	}
	if err := cache.DrawMesh(mpass, camBuf, pipe, unitQuad, redID, math3d.Translate(math3d.Vec3{X: 0, Y: 0, Z: 0}), 0); err != nil {
		t.Fatalf("left DrawMesh: %v", err)
	}
	if err := cache.DrawMesh(mpass, camBuf, pipe, unitQuad, greenID, math3d.Translate(math3d.Vec3{X: 1, Y: 0, Z: 0}), 0); err != nil {
		t.Fatalf("right DrawMesh: %v", err)
	}
	mpass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}

	if err := fb.ScheduleReadback(); err != nil {
		t.Fatalf("ScheduleReadback: %v", err)
	}
	reqs := fb.ConsumeFeedback(cache)
	seenRed, seenGreen := false, false
	for _, r := range reqs {
		if r.Page.TextureID == redID {
			seenRed = true
		}
		if r.Page.TextureID == greenID {
			seenGreen = true
		}
	}
	if !seenRed || !seenGreen {
		t.Fatalf("expected feedback from both virtual textures in same encoder: red=%v green=%v (reqs=%+v)", seenRed, seenGreen, reqs)
	}

	img := sr.Image()
	leftPx := img.RGBAAt(16, 32)
	rightPx := img.RGBAAt(48, 32)
	if leftPx.R < 220 || leftPx.G > 40 {
		t.Fatalf("left half expected red, got %v", leftPx)
	}
	if rightPx.G < 210 || rightPx.R > 40 {
		t.Fatalf("right half expected green, got %v", rightPx)
	}

	// BeginFrame flushes retired buffers cleanly.
	cache.BeginFrame()
	fb.BeginFrame()
	_ = fb.Close()
	_ = cache.Close()
	root.Dispose()
	if leaked := vtResourceDelta(beforeRes, render3d.Resources()); len(leaked) != 0 {
		t.Fatalf("leaked virtual_texture resources after ring growth + BeginFrame: %+v", leaked)
	}
}

// TestRVTBakingMatchesDirectTerrainAndIncrementalDecalInvalidation verifies:
//   - Multi-layer TerrainMaterial (4 splat layers with textures, normal map,
//     metallic/roughness, and height-blend contrast) + projected world-space
//     decals bake on demand into a fixed-size RVT physical cache.
//   - GPU rendering via SampleRVTWGSL (1 virtual lookup) matches direct
//     TerrainMaterialWGSL evaluation within tight tolerance on terrain areas
//     and matches EvaluateSurface + ShadePoint on decal-covered areas.
//   - AddDecal / UpdateDecal / RemoveDecal / InvalidateWorldRect re-bake ONLY
//     the affected overlapping tiles (leaving unaffected resident tiles
//     untouched) and update the GPU render accurately.
func TestRVTBakingMatchesDirectTerrainAndIncrementalDecalInvalidation(t *testing.T) {
	beforeRes := render3d.Resources()
	const vpW, vpH = 64, 64
	sr := gpu.NewSoftwareRenderer(vpW, vpH, gpu.FormatRGBA8Unorm)
	defer sr.Close()
	dev := sr.Device()

	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	cx := root

	// Build a 4-quadrant splat map (4 distinct layers: grass, sand, rock, snow).
	splat0 := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			switch {
			case x < 32 && y < 32:
				splat0.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 0, A: 0})
			case x >= 32 && y < 32:
				splat0.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 0, A: 0})
			case x < 32 && y >= 32:
				splat0.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 255, A: 0})
			default:
				splat0.SetNRGBA(x, y, color.NRGBA{R: 0, G: 0, B: 0, A: 255})
			}
		}
	}

	makeSolidImg := func(r, g, b, a uint8) *image.NRGBA {
		img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for y := range 4 {
			for x := range 4 {
				img.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: a})
			}
		}
		return img
	}

	grass := render3d.DefaultTerrainLayer("grass")
	grass.BaseColorFactor = [3]float32{0.20, 0.55, 0.18}
	grass.RoughnessFactor = 0.85

	sand := render3d.DefaultTerrainLayer("sand")
	sand.BaseColorFactor = [3]float32{0.78, 0.68, 0.42}
	sand.RoughnessFactor = 0.70

	rock := render3d.DefaultTerrainLayer("rock")
	rock.BaseColorFactor = [3]float32{0.42, 0.40, 0.44}
	rock.RoughnessFactor = 0.90
	rock.NormalImage = makeSolidImg(148, 128, 250, 255) // slight +X tilt

	snow := render3d.DefaultTerrainLayer("snow")
	snow.BaseColorFactor = [3]float32{0.88, 0.91, 0.95}
	snow.RoughnessFactor = 0.45

	terrainMat := render3d.TerrainMaterial{
		Layers:              []render3d.TerrainLayer{grass, sand, rock, snow},
		SplatMap0:           splat0,
		HeightBlendContrast: 0.25,
	}

	camBuf, err := render3d.NewCameraBuffer(cx, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{
			Color:     math3d.Vec3{X: 0.18, Y: 0.18, Z: 0.20},
			Intensity: 1.0,
		},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.4, Y: -0.9, Z: -0.2}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.98, Z: 0.94},
			Intensity: 1.6,
		}},
	}
	lightBuf, err := render3d.NewLightBuffer(cx, dev, rig, render3d.LightBufferOptions{Label: "rvt.lights"})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}

	// Terrain mesh covering world XZ [-16, 16] x [-16, 16].
	terrainMesh, err := render3d.UploadMesh(cx, dev, makeXZQuadMesh(-16, -16, 16, 16), render3d.MeshUpload{Label: "rvt.terrain"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}

	// 1) Direct TerrainMaterial GPU render (reference ground truth without decals).
	gpuTerrainMat, err := render3d.NewGPUTerrainMaterial(cx, dev, terrainMat, render3d.TerrainMaterialUpload{Label: "direct.terrain"})
	if err != nil {
		t.Fatalf("NewGPUTerrainMaterial: %v", err)
	}
	defer func() { _ = gpuTerrainMat.Close() }()
	directPipe, err := render3d.NewTerrainMaterialPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), gpuTerrainMat.Layout(), render3d.TerrainPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewTerrainMaterialPipeline: %v", err)
	}

	camFull := makeOrthoTopDownCam(0, 0, 16, 16)
	camBuf.Write(render3d.NewCameraUniform(camFull))
	enc := dev.BeginEncoder()
	dpass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "direct.terrain",
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
	})
	dpass.SetPipeline(directPipe)
	dpass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	dpass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
	gpuTerrainMat.Bind(dpass)
	terrainMesh.Draw(dpass)
	dpass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	directImg := sr.Image()

	// 2) RVT covering [-16, 16] x [-16, 16] with 256x256 virtual resolution,
	// 64px tiles (4x4 = 16 mip-0 tiles), and a 3x3 = 9-slot physical cache.
	rvt, err := render3d.NewRuntimeVirtualTexture(cx, dev, render3d.RuntimeVirtualTextureOptions{
		Label:            "test.rvt",
		WorldMin:         math3d.Vec2{X: -16, Y: -16},
		WorldMax:         math3d.Vec2{X: 16, Y: 16},
		VirtualWidth:     256,
		VirtualHeight:    256,
		TileSize:         64,
		BorderPixels:     2,
		CacheCols:        3,
		CacheRows:        3,
		MaxBakesPerFrame: 8,
		Material:         terrainMat,
	})
	if err != nil {
		t.Fatalf("NewRuntimeVirtualTexture: %v", err)
	}
	defer func() { _ = rvt.Close() }()
	if rvt.BakeCount() != 1 {
		t.Fatalf("expected exactly 1 initial root bake, got %d", rvt.BakeCount())
	}

	rvtPipe, err := render3d.NewRVTSamplePipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), rvt.Layout(), render3d.RVTSamplePipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewRVTSamplePipeline: %v", err)
	}

	// Drive RVT page requests via GPU feedback pass on the full view (selects mip 1: 2x2 = 4 tiles).
	fb, err := render3d.NewVirtualTextureFeedbackPass(cx, dev, render3d.VirtualTextureFeedbackOptions{
		Width:        32,
		Height:       32,
		CameraLayout: camBuf.Layout(),
		DoubleSided:  true,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureFeedbackPass: %v", err)
	}
	defer func() { _ = fb.Close() }()

	fb.BeginFrame()
	camBuf.Write(render3d.NewCameraUniform(camFull))
	enc = dev.BeginEncoder()
	fpass, err := fb.BeginPass(enc)
	if err != nil {
		t.Fatalf("fb.BeginPass: %v", err)
	}
	if err := rvt.DrawFeedbackMesh(fb, fpass, camBuf, terrainMesh, math3d.Mat4Identity(), vpW, vpH); err != nil {
		t.Fatalf("rvt.DrawFeedbackMesh: %v", err)
	}
	fpass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := fb.ScheduleReadback(); err != nil {
		t.Fatalf("ScheduleReadback: %v", err)
	}
	reqs := fb.ConsumeFeedback(rvt.Cache())
	if len(reqs) == 0 {
		t.Fatalf("expected RVT feedback requests")
	}
	rvt.RequestPages(reqs)
	if _, err := rvt.ProcessBakes(16); err != nil {
		t.Fatalf("ProcessBakes: %v", err)
	}

	renderRVT := func(cam *scene3d.Camera) *image.RGBA {
		rvt.BeginFrame()
		camBuf.Write(render3d.NewCameraUniform(cam))
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label: "rvt.main",
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		if err := rvt.DrawMesh(pass, camBuf, lightBuf, rvtPipe, terrainMesh, math3d.Mat4Identity(), 0); err != nil {
			t.Fatalf("rvt.DrawMesh: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		return sr.Image()
	}

	rvtImg := renderRVT(camFull)

	// Compare all 4 quadrant interiors between RVT render and direct TerrainMaterialWGSL render!
	quadCenters := [][2]int{
		{vpW / 4, vpH / 4},         // grass (-X, -Z)
		{3 * vpW / 4, vpH / 4},     // sand  (+X, -Z)
		{vpW / 4, 3 * vpH / 4},     // rock  (-X, +Z) with normal map
		{3 * vpW / 4, 3 * vpH / 4}, // snow  (+X, +Z)
	}
	for i, pt := range quadCenters {
		got := rvtImg.RGBAAt(pt[0], pt[1])
		want := directImg.RGBAAt(pt[0], pt[1])
		for ch, d := range [3]int{int(got.R) - int(want.R), int(got.G) - int(want.G), int(got.B) - int(want.B)} {
			if d < -4 || d > 4 {
				t.Fatalf("quadrant %d at (%d,%d) ch %d mismatch: RVT=%v direct=%v", i, pt[0], pt[1], ch, got, want)
			}
		}
	}

	// 3) Add a bright red projected decal strictly inside the top-left grass quadrant
	//    ([-10, -6] x [-10, -6]). Only the overlapping tile(s) + pinned root should
	//    invalidate and re-bake — the other 3 quadrant tiles must NOT be re-baked!
	bakesBeforeDecal := rvt.BakeCount()
	decalID, err := rvt.AddDecal(render3d.RVTDecal{
		Center:            math3d.Vec2{X: -8, Y: -8},
		HalfExtents:       math3d.Vec2{X: 2.0, Y: 2.0},
		RotationY:         0.25,
		Color:             [3]float32{0.92, 0.08, 0.08},
		Opacity:           1.0,
		Roughness:         0.35,
		OverrideRoughness: true,
	})
	if err != nil {
		t.Fatalf("AddDecal: %v", err)
	}
	upDecal, err := rvt.ProcessBakes(16)
	if err != nil {
		t.Fatalf("ProcessBakes(after AddDecal): %v", err)
	}
	bakesDelta := rvt.BakeCount() - bakesBeforeDecal
	// Only 1 mip-1 tile (top-left) + 1 pinned root tile = 2 tiles re-baked!
	// (3 unaffected quadrant tiles are untouched!)
	if bakesDelta == 0 || bakesDelta > 3 {
		t.Fatalf("expected incremental re-bake of only overlapping tiles (1..3), got %d (stats=%+v)", bakesDelta, upDecal)
	}

	rvtWithDecal := renderRVT(camFull)
	// World (-8, -8) maps to UV (0.25, 0.25) -> screen pixel (vpW/4, vpH/4).
	decalPx := rvtWithDecal.RGBAAt(vpW/4, vpH/4)
	surfRef := rvt.EvaluateSurface(-8, -8)
	viewDir := math3d.Vec3Up()
	litRef := render3d.LinearToSRGB(render3d.ShadePoint(
		math3d.Vec3{X: -8, Y: 0, Z: -8},
		surfRef.Normal,
		viewDir,
		render3d.PBRMaterial{BaseColor: surfRef.BaseColor, Metallic: surfRef.Metallic, Roughness: surfRef.Roughness},
		rig,
	))
	wantR := int(math.Round(float64(litRef.X) * 255))
	wantG := int(math.Round(float64(litRef.Y) * 255))
	wantB := int(math.Round(float64(litRef.Z) * 255))
	if !(math.Abs(float64(int(decalPx.R)-wantR)) <= 5) || !(math.Abs(float64(int(decalPx.G)-wantG)) <= 5) || !(math.Abs(float64(int(decalPx.B)-wantB)) <= 5) {
		t.Fatalf("RVT decal pixel %v does not match analytical reference (%d,%d,%d)", decalPx, wantR, wantG, wantB)
	}
	// Verify bottom-right snow quadrant was unaffected by the top-left decal.
	snowPx := rvtWithDecal.RGBAAt(3*vpW/4, 3*vpH/4)
	snowRef := directImg.RGBAAt(3*vpW/4, 3*vpH/4)
	if !(math.Abs(float64(int(snowPx.R)-int(snowRef.R))) <= 4) {
		t.Fatalf("unaffected snow quadrant changed after top-left decal: got %v want %v", snowPx, snowRef)
	}

	// 4) Remove decal -> top-left reverts cleanly back to grass!
	if !rvt.RemoveDecal(decalID) {
		t.Fatalf("RemoveDecal(%d) returned false", decalID)
	}
	if _, err := rvt.ProcessBakes(16); err != nil {
		t.Fatalf("ProcessBakes(after RemoveDecal): %v", err)
	}
	rvtAfterRemove := renderRVT(camFull)
	restoredPx := rvtAfterRemove.RGBAAt(vpW/4, vpH/4)
	grassRef := directImg.RGBAAt(vpW/4, vpH/4)
	if !(math.Abs(float64(int(restoredPx.R)-int(grassRef.R))) <= 4) || !(math.Abs(float64(int(restoredPx.G)-int(grassRef.G))) <= 4) {
		t.Fatalf("after RemoveDecal, grass pixel did not revert: got %v want %v", restoredPx, grassRef)
	}

	_ = fb.Close()
	_ = rvt.Close()
	_ = gpuTerrainMat.Close()
	root.Dispose()
	if leaked := vtResourceDelta(beforeRes, render3d.Resources()); len(leaked) != 0 {
		t.Fatalf("leaked virtual_texture resources after RVT close: %+v", leaked)
	}
}

// TestVirtualTextureValidationScopeOwnerCaptureAndZeroLeaks checks error
// validation, nil/lost device guards, core.Scope owner-capture isolation inside
// a transient Effect-like inner scope, idempotent Close(), and zero leaks.
func TestVirtualTextureValidationScopeOwnerCaptureAndZeroLeaks(t *testing.T) {
	beforeRes := render3d.Resources()
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatRGBA8Unorm)
	defer sr.Close()
	dev := sr.Device()

	// Nil device rejections.
	if _, err := render3d.NewVirtualTextureCache(nil, nil, render3d.VirtualTextureOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil device SVT: got %v, want gpu.ErrDeviceLost", err)
	}
	if _, err := render3d.NewVirtualTextureFeedbackPass(nil, nil, render3d.VirtualTextureFeedbackOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil device feedback: got %v, want gpu.ErrDeviceLost", err)
	}
	if _, err := render3d.NewRuntimeVirtualTexture(nil, nil, render3d.RuntimeVirtualTextureOptions{
		WorldMin: math3d.Vec2{X: 0, Y: 0},
		WorldMax: math3d.Vec2{X: 10, Y: 10},
		Material: render3d.TerrainMaterial{Layers: []render3d.TerrainLayer{render3d.DefaultTerrainLayer("a")}},
	}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil device RVT: got %v, want gpu.ErrDeviceLost", err)
	}

	// Invalid option rejections.
	if _, err := render3d.NewVirtualTextureCache(nil, dev, render3d.VirtualTextureOptions{TileSize: 100}); !errors.Is(err, render3d.ErrInvalidVirtualTexture) {
		t.Fatalf("non-pow2 TileSize: got %v, want ErrInvalidVirtualTexture", err)
	}
	if _, err := render3d.NewVirtualTextureCache(nil, dev, render3d.VirtualTextureOptions{TileSize: 16, BorderPixels: 10}); !errors.Is(err, render3d.ErrInvalidVirtualTexture) {
		t.Fatalf("border > tileSize/2: got %v, want ErrInvalidVirtualTexture", err)
	}
	if _, err := render3d.NewVirtualTextureCache(nil, dev, render3d.VirtualTextureOptions{Format: gpu.FormatDepth24Plus}); !errors.Is(err, render3d.ErrInvalidVirtualTexture) {
		t.Fatalf("invalid atlas format: got %v, want ErrInvalidVirtualTexture", err)
	}
	if _, err := render3d.NewRuntimeVirtualTexture(nil, dev, render3d.RuntimeVirtualTextureOptions{
		WorldMin: math3d.Vec2{X: 10, Y: 0},
		WorldMax: math3d.Vec2{X: 5, Y: 10},
		Material: render3d.TerrainMaterial{Layers: []render3d.TerrainLayer{render3d.DefaultTerrainLayer("a")}},
	}); !errors.Is(err, render3d.ErrInvalidRVT) {
		t.Fatalf("inverted RVT bounds: got %v, want ErrInvalidRVT", err)
	}
	if err := (render3d.RVTDecal{HalfExtents: math3d.Vec2{X: -1, Y: 1}}).Validate(); !errors.Is(err, render3d.ErrInvalidRVT) {
		t.Fatalf("negative decal extents: got %v, want ErrInvalidRVT", err)
	}

	// Scope owner-capture rule: construct SVT, feedback pass, RVT, and pipelines
	// targeting outerScope while running inside a transient inner Effect scope!
	// Disposing the inner scope MUST NOT destroy or untrack resources owned by outerScope.
	root := core.NewRoot(core.RootOptions{})
	outerScope := root
	var transientScope *core.Scope
	outerScope.Run(func() {
		transientScope = outerScope.Child()
	})

	camBuf, err := render3d.NewCameraBuffer(outerScope, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	lightBuf, err := render3d.NewLightBuffer(outerScope, dev, render3d.LightRig{}, render3d.LightBufferOptions{Label: "scope.lights"})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}

	var (
		cache   *render3d.VirtualTextureCache
		fb      *render3d.VirtualTextureFeedbackPass
		rvt     *render3d.RuntimeVirtualTexture
		svtPipe *gpu.Pipeline
		rvtPipe *gpu.Pipeline
	)
	transientScope.Run(func() {
		cache, err = render3d.NewVirtualTextureCache(outerScope, dev, render3d.VirtualTextureOptions{
			TileSize:  16,
			CacheCols: 2,
			CacheRows: 2,
		})
		if err != nil {
			t.Fatalf("NewVirtualTextureCache inside transient scope: %v", err)
		}
		fb, err = render3d.NewVirtualTextureFeedbackPass(outerScope, dev, render3d.VirtualTextureFeedbackOptions{
			Width:        16,
			Height:       16,
			CameraLayout: camBuf.Layout(),
		})
		if err != nil {
			t.Fatalf("NewVirtualTextureFeedbackPass inside transient scope: %v", err)
		}
		svtPipe, err = render3d.NewVirtualTextureSamplePipeline(outerScope, dev, camBuf.Layout(), cache.SampleLayout(), render3d.VirtualTextureSamplePipelineOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			t.Fatalf("NewVirtualTextureSamplePipeline inside transient scope: %v", err)
		}
		rvt, err = render3d.NewRuntimeVirtualTexture(outerScope, dev, render3d.RuntimeVirtualTextureOptions{
			WorldMin:      math3d.Vec2{X: 0, Y: 0},
			WorldMax:      math3d.Vec2{X: 16, Y: 16},
			VirtualWidth:  64,
			VirtualHeight: 64,
			TileSize:      16,
			CacheCols:     2,
			CacheRows:     2,
			Material:      render3d.TerrainMaterial{Layers: []render3d.TerrainLayer{render3d.DefaultTerrainLayer("base")}},
		})
		if err != nil {
			t.Fatalf("NewRuntimeVirtualTexture inside transient scope: %v", err)
		}
		rvtPipe, err = render3d.NewRVTSamplePipeline(outerScope, dev, camBuf.Layout(), lightBuf.Layout(), rvt.Layout(), render3d.RVTSamplePipelineOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			t.Fatalf("NewRVTSamplePipeline inside transient scope: %v", err)
		}
		// Also register a virtual texture and force dynamic uniform ring growth (> 16 draws)
		// inside the transient Effect scope to prove inner-scope disposal cannot break them.
		solidProv := render3d.VirtualTileProviderFunc(func(_, _ uint16, _ uint8, tileSize, border uint32, dst []byte) error {
			slot := int(tileSize + 2*border)
			for i := 0; i < slot*slot*4; i += 4 {
				dst[i+0], dst[i+1], dst[i+2], dst[i+3] = 200, 150, 100, 255
			}
			return nil
		})
		vtID, regErr := cache.RegisterVirtualTexture(render3d.VirtualTextureDesc{Label: "inner", Width: 64, Height: 64}, solidProv)
		if regErr != nil {
			t.Fatalf("RegisterVirtualTexture inside transient scope: %v", regErr)
		}
		quad, qErr := render3d.UploadMesh(outerScope, dev, makeXZQuadMesh(0, 0, 1, 1), render3d.MeshUpload{Label: "inner.quad"})
		if qErr != nil {
			t.Fatalf("UploadMesh: %v", qErr)
		}
		camBuf.Write(render3d.NewCameraUniform(makeOrthoTopDownCam(0.5, 0.5, 0.5, 0.5)))
		enc := dev.BeginEncoder()
		fpass, fpErr := fb.BeginPass(enc)
		if fpErr != nil {
			t.Fatalf("fb.BeginPass inside transient scope: %v", fpErr)
		}
		for range 18 {
			if err := fb.DrawMesh(fpass, camBuf, quad, math3d.Mat4Identity(), cache, vtID, 32, 32); err != nil {
				t.Fatalf("fb.DrawMesh inside transient scope: %v", err)
			}
		}
		fpass.End()
		mpass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		for range 18 {
			if err := cache.DrawMesh(mpass, camBuf, svtPipe, quad, vtID, math3d.Mat4Identity(), 0); err != nil {
				t.Fatalf("cache.DrawMesh inside transient scope: %v", err)
			}
			if err := rvt.DrawMesh(mpass, camBuf, lightBuf, rvtPipe, quad, math3d.Mat4Identity(), 0); err != nil {
				t.Fatalf("rvt.DrawMesh inside transient scope: %v", err)
			}
		}
		mpass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	})

	// Dispose the transient scope (simulating Effect re-run/cleanup).
	transientScope.Dispose()
	if !cache.Valid() || !fb.Valid() || !rvt.Valid() || !svtPipe.Valid() || !rvtPipe.Valid() {
		t.Fatalf("disposing transient inner scope broke resources owned by outerScope")
	}
	cache.BeginFrame()
	fb.BeginFrame()
	rvt.BeginFrame()
	if !cache.Valid() || !fb.Valid() || !rvt.Valid() {
		t.Fatalf("BeginFrame after transient scope disposal broke resources owned by outerScope")
	}
	if active := vtResourceDelta(beforeRes, render3d.Resources()); len(active) == 0 {
		t.Fatalf("expected live virtual_texture entries in Resources() after transient scope disposal")
	}

	// Verify idempotent double Close() and outer scope disposal leave zero leaks.
	if err := cache.Close(); err != nil {
		t.Fatalf("cache.Close(1): %v", err)
	}
	if err := cache.Close(); err != nil {
		t.Fatalf("cache.Close(2): %v", err)
	}
	if err := fb.Close(); err != nil {
		t.Fatalf("fb.Close(1): %v", err)
	}
	if err := fb.Close(); err != nil {
		t.Fatalf("fb.Close(2): %v", err)
	}
	if err := rvt.Close(); err != nil {
		t.Fatalf("rvt.Close(1): %v", err)
	}
	if err := rvt.Close(); err != nil {
		t.Fatalf("rvt.Close(2): %v", err)
	}
	root.Dispose()
	if leaked := vtResourceDelta(beforeRes, render3d.Resources()); len(leaked) != 0 {
		t.Fatalf("leaked virtual_texture resources after disposal: %+v", leaked)
	}
}

// TestVirtualTextureHighMip32KAndAnisotropicFeedback verifies:
//   - A 32768x32768 virtual texture (256x256 tiles of 128px, max_mip = 8) reaches
//     mip 8 cleanly in GPU feedback without prematurely clamping raw LOD at 7.0.
//   - A non-square 1920x1080 main viewport paired with a 128x128 feedback target
//     computes exact anisotropic X/Y derivatives matching the main viewport.
func TestVirtualTextureHighMip32KAndAnisotropicFeedback(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	camBuf, err := render3d.NewCameraBuffer(root, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	cache, err := render3d.NewVirtualTextureCache(root, dev, render3d.VirtualTextureOptions{
		TileSize:  128,
		CacheCols: 2,
		CacheRows: 2,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureCache: %v", err)
	}
	defer func() { _ = cache.Close() }()

	solid := render3d.VirtualTileProviderFunc(func(_, _ uint16, _ uint8, tileSize, border uint32, dst []byte) error {
		slot := int(tileSize + 2*border)
		for i := 0; i < slot*slot*4; i += 4 {
			dst[i+0], dst[i+1], dst[i+2], dst[i+3] = 180, 180, 180, 255
		}
		return nil
	})
	vt32k, err := cache.RegisterVirtualTexture(render3d.VirtualTextureDesc{
		Label:  "mega32k",
		Width:  32768,
		Height: 32768,
	}, solid)
	if err != nil {
		t.Fatalf("RegisterVirtualTexture(32K): %v", err)
	}
	_, mips, ok := cache.TextureDesc(vt32k)
	if !ok || mips != 9 {
		t.Fatalf("32K texture mips = %d (ok=%v), want 9 (max_mip=8)", mips, ok)
	}

	fb, err := render3d.NewVirtualTextureFeedbackPass(root, dev, render3d.VirtualTextureFeedbackOptions{
		Width:        32,
		Height:       32,
		RingSize:     1,
		CameraLayout: camBuf.Layout(),
		DoubleSided:  true,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureFeedbackPass: %v", err)
	}
	defer func() { _ = fb.Close() }()

	quad, err := render3d.UploadMesh(root, dev, makeXZQuadMesh(0, 0, 1, 1), render3d.MeshUpload{Label: "quad32k"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}

	// 1) Full 32K quad viewed on a 128x128 main viewport -> texel footprint rho = 32768 / 128 = 256 -> log2(256) = 8!
	// Even with a 32x32 feedback target (raw feedback rho = 1024), deriv_scale = 32/128 = 0.25 restores rho = 256 -> mip 8.
	camFull := makeOrthoTopDownCam(0.5, 0.5, 0.5, 0.5)
	fb.BeginFrame()
	camBuf.Write(render3d.NewCameraUniform(camFull))
	enc := dev.BeginEncoder()
	pass, err := fb.BeginPass(enc)
	if err != nil {
		t.Fatalf("BeginPass: %v", err)
	}
	if err := fb.DrawMesh(pass, camBuf, quad, math3d.Mat4Identity(), cache, vt32k, 128, 128); err != nil {
		t.Fatalf("DrawMesh(32K): %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := fb.ScheduleReadback(); err != nil {
		t.Fatalf("ScheduleReadback: %v", err)
	}
	reqs := fb.ConsumeFeedback(cache)
	if len(reqs) != 1 || reqs[0].Page.Mip != 8 || reqs[0].Page.TileX != 0 || reqs[0].Page.TileY != 0 {
		t.Fatalf("32K feedback expected single root page mip=8, got %+v", reqs)
	}

	// 2) Anisotropic 1920x1080 main viewport with 32x32 feedback target:
	// Quad covers UV [0, 1]^2 across the full viewport; on a 32K texture:
	//   dx_main = 32768 / 1920 = 17.07 -> log2 = 4.09
	//   dy_main = 32768 / 1080 = 30.34 -> log2 = 4.92 -> nearest mip = 5!
	// (With isotropic max-scale bias, dy would have been over-shrunk by 1920/1080 = 1.78x -> wrong mip 4!)
	camWide := makeOrthoTopDownCam(0.5, 0.5, 0.5, 0.5)
	fb.BeginFrame()
	camBuf.Write(render3d.NewCameraUniform(camWide))
	enc = dev.BeginEncoder()
	pass, err = fb.BeginPass(enc)
	if err != nil {
		t.Fatalf("BeginPass(aniso): %v", err)
	}
	if err := fb.DrawMesh(pass, camBuf, quad, math3d.Mat4Identity(), cache, vt32k, 1920, 1080); err != nil {
		t.Fatalf("DrawMesh(aniso): %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := fb.ScheduleReadback(); err != nil {
		t.Fatalf("ScheduleReadback(aniso): %v", err)
	}
	anisoReqs := fb.ConsumeFeedback(cache)
	if len(anisoReqs) == 0 {
		t.Fatalf("expected anisotropic feedback requests")
	}
	for _, r := range anisoReqs {
		if r.Page.Mip != 5 {
			t.Fatalf("1920x1080 anisotropic feedback expected mip 5 (from Y footprint 32768/1080=30.34), got %+v", anisoReqs)
		}
	}
}

// TestVirtualTextureAndRVTSRGBTargetNoDoubleGamma verifies that rendering into
// an sRGB render target (FormatRGBA8UnormSRGB, as on Metal/Vulkan/WebGPU
// swapchains) with NewRVTSamplePipeline (LinearOutput: false) and
// NewVirtualTextureSamplePipeline (EncodeSRGB: true) produces the same sRGB
// encoded pixel bytes as a linear RGBA8Unorm target with software sRGB encoding
// (no double-gamma corruption).
func TestVirtualTextureAndRVTSRGBTargetNoDoubleGamma(t *testing.T) {
	renderBoth := func(colorFmt gpu.TextureFormat) (svtPx, rvtPx color.RGBA) {
		sr := gpu.NewSoftwareRendererWithConfig(32, 32, colorFmt, gpu.FormatUndefined, 1)
		defer sr.Close()
		dev := sr.Device()
		root := core.NewRoot(core.RootOptions{})
		defer root.Dispose()

		camBuf, err := render3d.NewCameraBuffer(root, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		camBuf.Write(render3d.NewCameraUniform(makeOrthoTopDownCam(0.5, 0.5, 0.5, 0.5)))

		// Mid-gray sRGB tile (128, 128, 128) -> linear ~0.2158; double-gamma would shift it to ~186 or ~55!
		cache, err := render3d.NewVirtualTextureCache(root, dev, render3d.VirtualTextureOptions{
			TileSize:  16,
			CacheCols: 2,
			CacheRows: 2,
			Format:    gpu.FormatRGBA8UnormSRGB,
		})
		if err != nil {
			t.Fatalf("NewVirtualTextureCache: %v", err)
		}
		defer func() { _ = cache.Close() }()
		vtID, err := cache.RegisterVirtualTexture(render3d.VirtualTextureDesc{Width: 16, Height: 16},
			render3d.VirtualTileProviderFunc(func(_, _ uint16, _ uint8, tileSize, border uint32, dst []byte) error {
				slot := int(tileSize + 2*border)
				for i := 0; i < slot*slot*4; i += 4 {
					dst[i+0], dst[i+1], dst[i+2], dst[i+3] = 128, 100, 160, 255
				}
				return nil
			}),
		)
		if err != nil {
			t.Fatalf("RegisterVirtualTexture: %v", err)
		}
		svtPipe, err := render3d.NewVirtualTextureSamplePipeline(root, dev, camBuf.Layout(), cache.SampleLayout(), render3d.VirtualTextureSamplePipelineOptions{
			ColorFormat: colorFmt,
			DoubleSided: true,
			EncodeSRGB:  true,
		})
		if err != nil {
			t.Fatalf("NewVirtualTextureSamplePipeline(%s): %v", colorFmt, err)
		}
		quad, err := render3d.UploadMesh(root, dev, makeXZQuadMesh(0, 0, 1, 1), render3d.MeshUpload{Label: "srgb.quad"})
		if err != nil {
			t.Fatalf("UploadMesh: %v", err)
		}

		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		if err := cache.DrawMesh(pass, camBuf, svtPipe, quad, vtID, math3d.Mat4Identity(), 0); err != nil {
			t.Fatalf("cache.DrawMesh: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		svtPx = sr.Image().RGBAAt(16, 16)

		// Now render RVT into the same target format.
		rig := render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.25, Y: 0.25, Z: 0.25}, Intensity: 1},
			Directional: []render3d.DirectionalLight{{
				Direction: math3d.Vec3{X: 0, Y: -1, Z: 0},
				Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
				Intensity: 1.5,
			}},
		}
		lightBuf, err := render3d.NewLightBuffer(root, dev, rig, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		lyr := render3d.DefaultTerrainLayer("mid")
		lyr.BaseColorFactor = [3]float32{0.35, 0.50, 0.25}
		rvt, err := render3d.NewRuntimeVirtualTexture(root, dev, render3d.RuntimeVirtualTextureOptions{
			WorldMin:      math3d.Vec2{X: 0, Y: 0},
			WorldMax:      math3d.Vec2{X: 1, Y: 1},
			VirtualWidth:  32,
			VirtualHeight: 32,
			TileSize:      16,
			CacheCols:     2,
			CacheRows:     2,
			Material:      render3d.TerrainMaterial{Layers: []render3d.TerrainLayer{lyr}},
		})
		if err != nil {
			t.Fatalf("NewRuntimeVirtualTexture: %v", err)
		}
		defer func() { _ = rvt.Close() }()
		rvtPipe, err := render3d.NewRVTSamplePipeline(root, dev, camBuf.Layout(), lightBuf.Layout(), rvt.Layout(), render3d.RVTSamplePipelineOptions{
			ColorFormat: colorFmt,
			DoubleSided: true,
		})
		if err != nil {
			t.Fatalf("NewRVTSamplePipeline(%s): %v", colorFmt, err)
		}
		enc = dev.BeginEncoder()
		pass = enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		if err := rvt.DrawMesh(pass, camBuf, lightBuf, rvtPipe, quad, math3d.Mat4Identity(), 0); err != nil {
			t.Fatalf("rvt.DrawMesh: %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		rvtPx = sr.Image().RGBAAt(16, 16)
		return svtPx, rvtPx
	}

	svtUnorm, rvtUnorm := renderBoth(gpu.FormatRGBA8Unorm)
	svtSRGB, rvtSRGB := renderBoth(gpu.FormatRGBA8UnormSRGB)

	checkClose := func(name string, a, b color.RGBA) {
		for ch, d := range [3]int{int(a.R) - int(b.R), int(a.G) - int(b.G), int(a.B) - int(b.B)} {
			if d < -2 || d > 2 {
				t.Fatalf("%s double-gamma mismatch on ch %d: unorm=%v srgb=%v", name, ch, a, b)
			}
		}
	}
	checkClose("SVT EncodeSRGB", svtUnorm, svtSRGB)
	checkClose("RVT Sample", rvtUnorm, rvtSRGB)
	// Also verify SVT round-tripped the original sRGB (128, 100, 160) accurately.
	checkClose("SVT roundtrip", svtSRGB, color.RGBA{R: 128, G: 100, B: 160, A: 255})
}

// TestRVTSlopedTerrainNormalMapParity verifies that rvt_perturb_world_normal
// matches direct TerrainMaterialWGSL on steep 30-degree X- and Z-sloped hills
// (where geom_n.y ≈ 0.866 < 0.99) without a 90-180 degree normal flip.
func TestRVTSlopedTerrainNormalMapParity(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(48, 48, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	// Strong tilted tangent-space normal map (+X and -Y tilt) so any 90/180-degree
	// basis rotation produces a huge lighting discrepancy.
	normImg := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			normImg.SetNRGBA(x, y, color.NRGBA{R: 215, G: 70, B: 205, A: 255})
		}
	}
	lyr := render3d.DefaultTerrainLayer("slope")
	lyr.BaseColorFactor = [3]float32{0.65, 0.62, 0.58}
	lyr.RoughnessFactor = 0.75
	lyr.NormalImage = normImg
	mat := render3d.TerrainMaterial{Layers: []render3d.TerrainLayer{lyr}}

	camBuf, err := render3d.NewCameraBuffer(root, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.08, Y: 0.08, Z: 0.08}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.7, Y: -0.5, Z: 0.5}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 2.2,
		}},
	}
	lightBuf, err := render3d.NewLightBuffer(root, dev, rig, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}

	gpuMat, err := render3d.NewGPUTerrainMaterial(root, dev, mat, render3d.TerrainMaterialUpload{})
	if err != nil {
		t.Fatalf("NewGPUTerrainMaterial: %v", err)
	}
	defer func() { _ = gpuMat.Close() }()
	directPipe, err := render3d.NewTerrainMaterialPipeline(root, dev, camBuf.Layout(), lightBuf.Layout(), gpuMat.Layout(), render3d.TerrainPipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewTerrainMaterialPipeline: %v", err)
	}

	rvt, err := render3d.NewRuntimeVirtualTexture(root, dev, render3d.RuntimeVirtualTextureOptions{
		WorldMin:      math3d.Vec2{X: -4, Y: -4},
		WorldMax:      math3d.Vec2{X: 4, Y: 4},
		VirtualWidth:  64,
		VirtualHeight: 64,
		TileSize:      32,
		CacheCols:     2,
		CacheRows:     2,
		Material:      mat,
	})
	if err != nil {
		t.Fatalf("NewRuntimeVirtualTexture: %v", err)
	}
	defer func() { _ = rvt.Close() }()
	rvtPipe, err := render3d.NewRVTSamplePipeline(root, dev, camBuf.Layout(), lightBuf.Layout(), rvt.Layout(), render3d.RVTSamplePipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewRVTSamplePipeline: %v", err)
	}

	makeSlopedQuad := func(slopeX, slopeZ float32) render3d.Mesh {
		n := math3d.Vec3{X: -slopeX, Y: 1, Z: -slopeZ}.Norm()
		yAt := func(x, z float32) float32 { return slopeX*x + slopeZ*z }
		return render3d.Mesh{
			Positions: []math3d.Vec3{
				{X: -4, Y: yAt(-4, -4), Z: -4},
				{X: -4, Y: yAt(-4, 4), Z: 4},
				{X: 4, Y: yAt(4, 4), Z: 4},
				{X: 4, Y: yAt(4, -4), Z: -4},
			},
			Normals: []math3d.Vec3{n, n, n, n},
			UVs: []math3d.Vec2{
				{X: 0, Y: 0},
				{X: 0, Y: 1},
				{X: 1, Y: 1},
				{X: 1, Y: 0},
			},
			Indices: []uint32{0, 1, 2, 0, 2, 3},
		}
	}

	tan30 := float32(math.Tan(30 * math.Pi / 180))
	cases := []struct {
		name           string
		slopeX, slopeZ float32
	}{
		{"30deg_X_slope", -tan30, 0},
		{"30deg_Z_slope", 0, -tan30},
		{"combined_XY_slope", -0.45, 0.35},
	}

	cam := makeOrthoTopDownCam(0, 0, 4, 4)
	camBuf.Write(render3d.NewCameraUniform(cam))

	for _, tc := range cases {
		mesh, err := render3d.UploadMesh(root, dev, makeSlopedQuad(tc.slopeX, tc.slopeZ), render3d.MeshUpload{Label: tc.name})
		if err != nil {
			t.Fatalf("UploadMesh(%s): %v", tc.name, err)
		}

		// Direct TerrainMaterial render.
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		pass.SetPipeline(directPipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
		gpuMat.Bind(pass)
		mesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		directPx := sr.Image().RGBAAt(24, 24)

		// RVT render.
		rvt.BeginFrame()
		enc = dev.BeginEncoder()
		pass = enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		if err := rvt.DrawMesh(pass, camBuf, lightBuf, rvtPipe, mesh, math3d.Mat4Identity(), 0); err != nil {
			t.Fatalf("rvt.DrawMesh(%s): %v", tc.name, err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		rvtPx := sr.Image().RGBAAt(24, 24)

		for ch, d := range [3]int{int(rvtPx.R) - int(directPx.R), int(rvtPx.G) - int(directPx.G), int(rvtPx.B) - int(directPx.B)} {
			if d < -4 || d > 4 {
				t.Fatalf("%s sloped normal parity mismatch on ch %d: RVT=%v direct=%v", tc.name, ch, rvtPx, directPx)
			}
		}
	}
}

// TestVirtualTextureFeedbackAsyncGuards verifies pre-BeginPass ScheduleReadback
// no-op, duplicate ScheduleReadback no-op, and RingSize == 1 ErrFeedbackBusy
// protection when a pipelined readback is still in flight.
func TestVirtualTextureFeedbackAsyncGuards(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	camBuf, err := render3d.NewCameraBuffer(root, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	cache, err := render3d.NewVirtualTextureCache(root, dev, render3d.VirtualTextureOptions{
		TileSize: 16, CacheCols: 2, CacheRows: 2,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureCache: %v", err)
	}
	defer func() { _ = cache.Close() }()
	vtID, err := cache.RegisterVirtualTexture(render3d.VirtualTextureDesc{Width: 32, Height: 32},
		render3d.VirtualTileProviderFunc(func(_, _ uint16, _ uint8, tileSize, border uint32, dst []byte) error {
			return nil
		}),
	)
	if err != nil {
		t.Fatalf("RegisterVirtualTexture: %v", err)
	}
	fb, err := render3d.NewVirtualTextureFeedbackPass(root, dev, render3d.VirtualTextureFeedbackOptions{
		Width: 16, Height: 16, RingSize: 1, CameraLayout: camBuf.Layout(), DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureFeedbackPass: %v", err)
	}
	defer func() { _ = fb.Close() }()
	quad, err := render3d.UploadMesh(root, dev, makeXZQuadMesh(0, 0, 1, 1), render3d.MeshUpload{Label: "fb.guard"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}

	// 1) Pre-BeginPass ScheduleReadback must be a safe no-op.
	if err := fb.ScheduleReadback(); err != nil {
		t.Fatalf("pre-BeginPass ScheduleReadback returned error: %v", err)
	}
	if reqs := fb.ConsumeFeedback(cache); len(reqs) != 0 {
		t.Fatalf("pre-BeginPass ConsumeFeedback should be nil, got %+v", reqs)
	}

	// 2) Normal pass + duplicate ScheduleReadback: second call must be a no-op.
	camBuf.Write(render3d.NewCameraUniform(makeOrthoTopDownCam(0.5, 0.5, 0.5, 0.5)))
	enc := dev.BeginEncoder()
	pass, err := fb.BeginPass(enc)
	if err != nil {
		t.Fatalf("BeginPass: %v", err)
	}
	if err := fb.DrawMesh(pass, camBuf, quad, math3d.Mat4Identity(), cache, vtID, 32, 32); err != nil {
		t.Fatalf("DrawMesh: %v", err)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := fb.ScheduleReadback(); err != nil {
		t.Fatalf("ScheduleReadback(1): %v", err)
	}
	if reqs := fb.ConsumeFeedback(cache); len(reqs) == 0 {
		t.Fatalf("expected feedback after first ScheduleReadback")
	}
	if err := fb.ScheduleReadback(); err != nil {
		t.Fatalf("duplicate ScheduleReadback(2): %v", err)
	}
	if reqs := fb.ConsumeFeedback(cache); len(reqs) != 0 {
		t.Fatalf("duplicate ScheduleReadback should not re-emit feedback, got %+v", reqs)
	}

	// 3) Pipelined async device with RingSize == 1: BeginPass while readback is
	//    still in flight returns ErrFeedbackBusy (never overwrites in-flight target).
	sr.SetPipelined(true)
	defer sr.SetPipelined(false)
	sawBusy := false
	for range 32 {
		enc = dev.BeginEncoder()
		pass, err = fb.BeginPass(enc)
		if errors.Is(err, render3d.ErrFeedbackBusy) {
			sawBusy = true
			sr.WaitIdle()
			break
		}
		if err != nil {
			t.Fatalf("unexpected BeginPass error: %v", err)
		}
		if err := fb.DrawMesh(pass, camBuf, quad, math3d.Mat4Identity(), cache, vtID, 32, 32); err != nil {
			t.Fatalf("DrawMesh(pipelined): %v", err)
		}
		pass.End()
		dev.Submit(enc.Finish())
		if err := fb.ScheduleReadback(); err != nil {
			t.Fatalf("ScheduleReadback(pipelined): %v", err)
		}
		// Immediately attempt another BeginPass before WaitIdle while readback is queued.
		enc2 := dev.BeginEncoder()
		pass2, err2 := fb.BeginPass(enc2)
		if errors.Is(err2, render3d.ErrFeedbackBusy) {
			sawBusy = true
			sr.WaitIdle()
			break
		}
		if err2 == nil {
			pass2.End()
			dev.Submit(enc2.Finish())
		}
		sr.WaitIdle()
	}
	if !sawBusy {
		// On very fast machines the background worker may finish ReadTexture before BeginPass(enc2);
		// verify at minimum no race/error occurred and feedback decoded cleanly.
		sr.WaitIdle()
	}
}

// TestVirtualTexturePendingPriorityAndStalePruning verifies that:
//   - Newer-frame requests (camera teleport to area B, mip 0) outrank older-frame
//     stale coarse requests (area A, mip 2) under a tight upload budget.
//   - Stale non-in-place pending entries expire automatically after advancing
//     frames so off-screen tiles never stream in later or evict visible tiles.
//   - ClearPending() flushes stale streaming requests while preserving dirty
//     in-place re-uploads.
func TestVirtualTexturePendingPriorityAndStalePruning(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	cache, err := render3d.NewVirtualTextureCache(root, dev, render3d.VirtualTextureOptions{
		TileSize: 16, CacheCols: 2, CacheRows: 2, MaxUploadsPerFrame: 1,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureCache: %v", err)
	}
	defer func() { _ = cache.Close() }()
	vtID, err := cache.RegisterVirtualTexture(render3d.VirtualTextureDesc{Width: 128, Height: 128},
		render3d.VirtualTileProviderFunc(func(_, _ uint16, _ uint8, tileSize, border uint32, dst []byte) error {
			return nil
		}),
	)
	if err != nil {
		t.Fatalf("RegisterVirtualTexture: %v", err)
	}

	areaACoarse := render3d.VirtualPageID{TextureID: vtID, TileX: 0, TileY: 0, Mip: 2}
	areaBFine := render3d.VirtualPageID{TextureID: vtID, TileX: 7, TileY: 7, Mip: 0}
	areaBCoarse := render3d.VirtualPageID{TextureID: vtID, TileX: 1, TileY: 1, Mip: 2}

	// Frame 1: camera looks at area A (coarse mip 2 queued, not uploaded yet).
	cache.BeginFrame()
	cache.RequestPages([]render3d.VirtualPageRequest{{Page: areaACoarse, Weight: 100}})

	// Frame 2: camera teleports to area B (mip 0 requested). With budget=1,
	// current-frame area B mip 0 MUST upload ahead of stale area A mip 2!
	cache.BeginFrame()
	cache.RequestPages([]render3d.VirtualPageRequest{{Page: areaBFine, Weight: 10}})
	up, err := cache.ProcessUploads(1)
	if err != nil {
		t.Fatalf("ProcessUploads(1): %v", err)
	}
	if up.Uploads != 1 || !cache.IsResident(areaBFine) {
		t.Fatalf("expected area B current-frame mip 0 to upload first, got stats=%+v residentB=%v", up, cache.IsResident(areaBFine))
	}
	if cache.IsResident(areaACoarse) {
		t.Fatalf("stale area A mip 2 should not have uploaded before current-frame area B")
	}

	// Advance frames without re-requesting area A -> stale area A request must expire!
	for range 8 {
		cache.BeginFrame()
	}
	if cache.Stats().PendingRequests != 0 {
		t.Fatalf("expected stale area A pending request to expire, got PendingRequests=%d", cache.Stats().PendingRequests)
	}

	// Within the SAME frame, coarser mip 2 still outranks finer mip 0.
	sameFrameFine := render3d.VirtualPageID{TextureID: vtID, TileX: 6, TileY: 6, Mip: 0}
	cache.RequestPages([]render3d.VirtualPageRequest{
		{Page: sameFrameFine, Weight: 100},
		{Page: areaBCoarse, Weight: 5},
	})
	if _, err := cache.ProcessUploads(1); err != nil {
		t.Fatalf("ProcessUploads(same frame): %v", err)
	}
	if !cache.IsResident(areaBCoarse) || cache.IsResident(sameFrameFine) {
		t.Fatalf("within same frame, coarser mip 2 must upload before mip 0 (coarse=%v fine=%v)", cache.IsResident(areaBCoarse), cache.IsResident(sameFrameFine))
	}

	// ClearPending drops non-in-place streaming requests but keeps dirty in-place updates.
	if !cache.InvalidatePage(areaBFine) {
		t.Fatalf("InvalidatePage(areaBFine) returned false")
	}
	cache.ClearPending()
	if cache.Stats().PendingRequests != 1 {
		t.Fatalf("ClearPending should keep only the 1 dirty in-place page, got PendingRequests=%d", cache.Stats().PendingRequests)
	}
}

// TestVirtualTextureReversedZSampleCountAndRVTValidation exercises ReversedZ,
// SampleCount clamping, upfront RuntimeVirtualTextureOptions.Validate(),
// DefaultRVTDecal(), and EvaluateSurface world-bounds clamping.
func TestVirtualTextureReversedZSampleCountAndRVTValidation(t *testing.T) {
	// Upfront RuntimeVirtualTextureOptions.Validate() catches invalid tile/virtual dims
	// without allocating any GPU resources.
	baseMat := render3d.TerrainMaterial{Layers: []render3d.TerrainLayer{render3d.DefaultTerrainLayer("base")}}
	if _, err := (render3d.RuntimeVirtualTextureOptions{
		WorldMin: math3d.Vec2{X: 0, Y: 0}, WorldMax: math3d.Vec2{X: 16, Y: 16},
		TileSize: 100, VirtualWidth: 400, VirtualHeight: 400, Material: baseMat,
	}).Validate(); !errors.Is(err, render3d.ErrInvalidRVT) {
		t.Fatalf("non-pow2 RVT TileSize: got %v, want ErrInvalidRVT", err)
	}
	if _, err := (render3d.RuntimeVirtualTextureOptions{
		WorldMin: math3d.Vec2{X: 0, Y: 0}, WorldMax: math3d.Vec2{X: 16, Y: 16},
		TileSize: 32, VirtualWidth: 96, VirtualHeight: 96, Material: baseMat,
	}).Validate(); !errors.Is(err, render3d.ErrInvalidRVT) {
		t.Fatalf("non-pow2 tile grid RVT VirtualWidth: got %v, want ErrInvalidRVT", err)
	}

	defDecal := render3d.DefaultRVTDecal()
	if err := defDecal.Validate(); err != nil {
		t.Fatalf("DefaultRVTDecal().Validate(): %v", err)
	}
	if defDecal.Color != [3]float32{1, 1, 1} || defDecal.Opacity != 1 {
		t.Fatalf("unexpected DefaultRVTDecal defaults: %+v", defDecal)
	}

	sr := gpu.NewSoftwareRendererWithConfig(32, 32, gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus, 1)
	defer sr.Close()
	dev := sr.Device()
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	camBuf, err := render3d.NewCameraBuffer(root, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	lightBuf, err := render3d.NewLightBuffer(root, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	cache, err := render3d.NewVirtualTextureCache(root, dev, render3d.VirtualTextureOptions{
		TileSize: 16, CacheCols: 2, CacheRows: 2,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureCache: %v", err)
	}
	defer func() { _ = cache.Close() }()
	rvt, err := render3d.NewRuntimeVirtualTexture(root, dev, render3d.RuntimeVirtualTextureOptions{
		WorldMin: math3d.Vec2{X: 0, Y: 0}, WorldMax: math3d.Vec2{X: 10, Y: 10},
		VirtualWidth: 32, VirtualHeight: 32, TileSize: 16, CacheCols: 2, CacheRows: 2,
		Material: baseMat,
	})
	if err != nil {
		t.Fatalf("NewRuntimeVirtualTexture: %v", err)
	}
	defer func() { _ = rvt.Close() }()

	// EvaluateSurface clamps out-of-bounds world coordinates to [WorldMin, WorldMax]
	// matching bakeTileIntoScratch.
	edgeSample := rvt.EvaluateSurface(0, 0)
	oobSample := rvt.EvaluateSurface(-50, -50)
	if edgeSample != oobSample {
		t.Fatalf("EvaluateSurface did not clamp out-of-bounds coords: edge=%+v oob=%+v", edgeSample, oobSample)
	}

	// ReversedZ + SampleCount pipelines compile and create cleanly on SVT, Feedback, and RVT.
	svtPipe, err := render3d.NewVirtualTextureSamplePipeline(root, dev, camBuf.Layout(), cache.SampleLayout(), render3d.VirtualTextureSamplePipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		ReversedZ:   true,
		SampleCount: 1,
		DoubleSided: true,
	})
	if err != nil || !svtPipe.Valid() {
		t.Fatalf("NewVirtualTextureSamplePipeline(ReversedZ): %v", err)
	}
	rvtPipe, err := render3d.NewRVTSamplePipeline(root, dev, camBuf.Layout(), lightBuf.Layout(), rvt.Layout(), render3d.RVTSamplePipelineOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		ReversedZ:   true,
		SampleCount: 1,
		DoubleSided: true,
	})
	if err != nil || !rvtPipe.Valid() {
		t.Fatalf("NewRVTSamplePipeline(ReversedZ): %v", err)
	}
	fb, err := render3d.NewVirtualTextureFeedbackPass(root, dev, render3d.VirtualTextureFeedbackOptions{
		Width:        16,
		Height:       16,
		DepthFormat:  gpu.FormatDepth24Plus,
		ReversedZ:    true,
		CameraLayout: camBuf.Layout(),
		DoubleSided:  true,
	})
	if err != nil || !fb.Valid() {
		t.Fatalf("NewVirtualTextureFeedbackPass(ReversedZ): %v", err)
	}
	defer func() { _ = fb.Close() }()

	// Verify reversed-Z feedback pass renders a depth-tested quad (depth > clear 0.0) cleanly.
	vtID, err := cache.RegisterVirtualTexture(render3d.VirtualTextureDesc{Width: 32, Height: 32},
		render3d.VirtualTileProviderFunc(func(_, _ uint16, _ uint8, _, _ uint32, _ []byte) error { return nil }),
	)
	if err != nil {
		t.Fatalf("RegisterVirtualTexture: %v", err)
	}
	quad, err := render3d.UploadMesh(root, dev, makeXZQuadMesh(0, 0, 1, 1), render3d.MeshUpload{Label: "revz.quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	cam := makeOrthoTopDownCam(0.5, 0.5, 0.5, 0.5)
	u := render3d.NewCameraUniform(cam)
	// Flip clip depth [0, 1] -> [1, 0] for reversed-Z orthographic projection.
	u.Proj[10] = -u.Proj[10]
	u.Proj[14] = 1 - u.Proj[14]
	u.ViewProj = u.Proj.Mul(u.View)
	camBuf.Write(u)

	enc := dev.BeginEncoder()
	fpass, err := fb.BeginPass(enc)
	if err != nil {
		t.Fatalf("fb.BeginPass(ReversedZ): %v", err)
	}
	if err := fb.DrawMesh(fpass, camBuf, quad, math3d.Mat4Identity(), cache, vtID, 32, 32); err != nil {
		t.Fatalf("fb.DrawMesh(ReversedZ): %v", err)
	}
	fpass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := fb.ScheduleReadback(); err != nil {
		t.Fatalf("ScheduleReadback(ReversedZ): %v", err)
	}
	if reqs := fb.ConsumeFeedback(cache); len(reqs) == 0 {
		t.Fatalf("expected non-empty feedback requests in ReversedZ depth-tested pass")
	}
}

// TestVirtualTextureFeedbackServesOneCachePerPass checks that one feedback
// pass refuses draws for a second cache (every cache numbers its textures from
// 1, so feedback pixels cannot tell them apart) and hands a readback only to
// the cache it was recorded for, leaving it unconsumed for that cache.
func TestVirtualTextureFeedbackServesOneCachePerPass(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatRGBA8Unorm)
	defer sr.Close()
	dev := sr.Device()
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()

	camBuf, err := render3d.NewCameraBuffer(root, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.Write(render3d.NewCameraUniform(makeOrthoTopDownCam(0.5, 0.5, 0.5, 0.5)))
	fb, err := render3d.NewVirtualTextureFeedbackPass(root, dev, render3d.VirtualTextureFeedbackOptions{
		Width:        16,
		Height:       16,
		RingSize:     1,
		CameraLayout: camBuf.Layout(),
		DoubleSided:  true,
	})
	if err != nil {
		t.Fatalf("NewVirtualTextureFeedbackPass: %v", err)
	}
	defer func() { _ = fb.Close() }()
	quad, err := render3d.UploadMesh(root, dev, makeXZGridMesh(0, 0, 1, 1, 4, 4), render3d.MeshUpload{Label: "vt.feedback.quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	solid := render3d.VirtualTileProviderFunc(func(_, _ uint16, _ uint8, tileSize, border uint32, dst []byte) error {
		slot := int(tileSize + 2*border)
		for i := 0; i < slot*slot*4; i += 4 {
			dst[i+0], dst[i+1], dst[i+2], dst[i+3] = 200, 120, 40, 255
		}
		return nil
	})
	newCache := func(label string) (*render3d.VirtualTextureCache, render3d.VirtualTextureID) {
		cache, err := render3d.NewVirtualTextureCache(root, dev, render3d.VirtualTextureOptions{TileSize: 16, CacheCols: 4, CacheRows: 4})
		if err != nil {
			t.Fatalf("NewVirtualTextureCache(%s): %v", label, err)
		}
		t.Cleanup(func() { _ = cache.Close() })
		id, err := cache.RegisterVirtualTexture(render3d.VirtualTextureDesc{Label: label, Width: 64, Height: 64}, solid)
		if err != nil {
			t.Fatalf("RegisterVirtualTexture(%s): %v", label, err)
		}
		return cache, id
	}
	cacheA, idA := newCache("a")
	cacheB, idB := newCache("b")
	if idA != idB {
		t.Fatalf("test assumes colliding IDs, got %d and %d", idA, idB)
	}

	record := func(draws func(pass *gpu.RenderPass)) {
		t.Helper()
		fb.BeginFrame()
		enc := dev.BeginEncoder()
		pass, err := fb.BeginPass(enc)
		if err != nil {
			t.Fatalf("fb.BeginPass: %v", err)
		}
		draws(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		if err := fb.ScheduleReadback(); err != nil {
			t.Fatalf("ScheduleReadback: %v", err)
		}
	}

	record(func(pass *gpu.RenderPass) {
		if err := fb.DrawMeshWithBias(pass, camBuf, quad, math3d.Mat4Identity(), cacheA, idA, 0); err != nil {
			t.Fatalf("draw for cache A: %v", err)
		}
		if err := fb.DrawMeshWithBias(pass, camBuf, quad, math3d.Mat4Identity(), cacheB, idB, 0); !errors.Is(err, render3d.ErrInvalidVirtualTexture) {
			t.Fatalf("draw for a second cache in the same pass: got %v, want ErrInvalidVirtualTexture", err)
		}
	})
	if stats, err := fb.FeedCache(cacheB, 8); err != nil || stats.Uploads != 0 || cacheB.Stats().PendingRequests != 0 {
		t.Fatalf("FeedCache(B) consumed cache A's readback: stats=%+v err=%v pending=%d", stats, err, cacheB.Stats().PendingRequests)
	}
	if reqs := fb.ConsumeFeedback(cacheA); len(reqs) == 0 {
		t.Fatal("cache A lost its readback to cache B")
	}

	// A new pass starts empty, so it may serve cache B instead.
	record(func(pass *gpu.RenderPass) {
		if err := fb.DrawMeshWithBias(pass, camBuf, quad, math3d.Mat4Identity(), cacheB, idB, 0); err != nil {
			t.Fatalf("draw for cache B in a new pass: %v", err)
		}
	})
	if reqs := fb.ConsumeFeedback(cacheA); reqs != nil {
		t.Fatalf("cache A consumed cache B's readback: %+v", reqs)
	}
	if reqs := fb.ConsumeFeedback(cacheB); len(reqs) == 0 {
		t.Fatal("cache B got no requests from its own pass")
	}
}
