package render3d_test

import (
	"context"
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func non2DClipQuad() render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0},
			{X: 1, Y: -1, Z: 0},
			{X: 1, Y: 1, Z: 0},
			{X: -1, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func depthOnlyQuadMesh(z float32, x0, y0, x1, y1 float32) render3d.Mesh {
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: x0, Y: y0, Z: z},
			{X: x1, Y: y0, Z: z},
			{X: x1, Y: y1, Z: z},
			{X: x0, Y: y1, Z: z},
		},
		Normals: []math3d.Vec3{
			{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func fillRGBA8Slice(count int, r, g, b, a byte) []byte {
	out := make([]byte, count*4)
	for i := range count {
		out[i*4+0] = r
		out[i*4+1] = g
		out[i*4+2] = b
		out[i*4+3] = a
	}
	return out
}

func makeSolidImage(size int, c color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func assertSoftPixelNear(t *testing.T, img *image.RGBA, x, y int, want color.RGBA, tol int) {
	t.Helper()
	got := img.RGBAAt(x, y)
	diff := func(a, b uint8) int {
		d := int(a) - int(b)
		if d < 0 {
			return -d
		}
		return d
	}
	if diff(got.R, want.R) > tol || diff(got.G, want.G) > tol || diff(got.B, want.B) > tol || diff(got.A, want.A) > tol {
		t.Fatalf("pixel (%d,%d) = %v, want %v (tol %d)", x, y, got, want, tol)
	}
}

func TestGPUTexture3DUploadUpdateBoxAndResources(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	// Validation errors.
	if _, err := render3d.UploadTexture3D(nil, nil, render3d.Texture3DDesc{Width: 2, Height: 2, Depth: 2}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil device err = %v, want ErrDeviceLost", err)
	}
	disposedScope := core.NewRoot(core.RootOptions{})
	disposedScope.Dispose()
	if _, err := render3d.UploadTexture3D(disposedScope, dev, render3d.Texture3DDesc{Width: 2, Height: 2, Depth: 2}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("disposed scope err = %v, want ErrInvalidTexture", err)
	}
	badDescs := []render3d.Texture3DDesc{
		{Width: 0, Height: 2, Depth: 2},
		{Width: 2, Height: 0, Depth: 2},
		{Width: 2, Height: 2, Depth: 0},
		{Width: 2, Height: 2, Depth: 2, Format: gpu.FormatDepth32Float},
		{Width: 4, Height: 4, Depth: 2, Format: gpu.FormatBC1RGBAUnorm},
		{Width: 2, Height: 2, Depth: 2, Usage: gpu.TextureSampled | gpu.TextureStorageBinding},
		{Width: 2, Height: 2, Depth: 2, MipLevels: 5},
		{Width: 2, Height: 2, Depth: 2, Data: make([]byte, 4)},
		{Width: 2, Height: 2, Depth: 2, Data: make([]byte, 32), Mips: []render3d.Texture3DMip{{Data: make([]byte, 32)}}},
	}
	for i, d := range badDescs {
		if _, err := render3d.UploadTexture3D(nil, dev, d); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Errorf("badDescs[%d] err = %v, want ErrInvalidTexture", i, err)
		}
	}

	// Exceeding device MaxTextureDimension3D.
	if maxDim := dev.Limits().MaxTextureDimension3D; maxDim > 0 {
		if _, err := render3d.UploadTexture3D(nil, dev, render3d.Texture3DDesc{
			Width: maxDim + 1, Height: 1, Depth: 1,
		}); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Fatalf("exceeding MaxTextureDimension3D err = %v, want ErrInvalidTexture", err)
		}
	}

	baseSummary := render3d.ResourceSummary()

	// Upload a 4x4x4 3D volume with 3 mip levels (4x4x4, 2x2x2, 1x1x1).
	mip0 := fillRGBA8Slice(4*4*4, 10, 20, 30, 255)
	mip1 := fillRGBA8Slice(2*2*2, 40, 50, 60, 255)
	mip2 := fillRGBA8Slice(1*1*1, 70, 80, 90, 255)

	scope := core.NewRoot(core.RootOptions{})
	tex3d, err := render3d.UploadTexture3D(scope, dev, render3d.Texture3DDesc{
		Label:  "test.vol3d",
		Width:  4,
		Height: 4,
		Depth:  4,
		Format: gpu.FormatRGBA8Unorm,
		Mips: []render3d.Texture3DMip{
			{Data: mip0},
			{Data: mip1},
			{Data: mip2},
		},
	})
	if err != nil {
		t.Fatalf("UploadTexture3D: %v", err)
	}
	wantBytes := uint64(4*4*4*4 + 2*2*2*4 + 1*1*1*4)
	if tex3d.Width() != 4 || tex3d.Height() != 4 || tex3d.Depth() != 4 || tex3d.MipLevels() != 3 || tex3d.Format() != gpu.FormatRGBA8Unorm || !tex3d.Valid() || !tex3d.Owned() {
		t.Fatalf("unexpected 3D texture metadata: %dx%dx%d mips=%d fmt=%s valid=%v owned=%v",
			tex3d.Width(), tex3d.Height(), tex3d.Depth(), tex3d.MipLevels(), tex3d.Format(), tex3d.Valid(), tex3d.Owned())
	}
	if mw, mh, md := tex3d.MipSize(1); mw != 2 || mh != 2 || md != 2 {
		t.Fatalf("MipSize(1) = %dx%dx%d, want 2x2x2", mw, mh, md)
	}
	if tex3d.ByteSize() != wantBytes {
		t.Fatalf("ByteSize() = %d, want %d", tex3d.ByteSize(), wantBytes)
	}
	afterSummary := render3d.ResourceSummary()
	if afterSummary.TextureCount != baseSummary.TextureCount+1 || afterSummary.TextureBytes != baseSummary.TextureBytes+wantBytes {
		t.Fatalf("Resources delta = (+%d tex, +%d B), want (+1, +%d B)",
			afterSummary.TextureCount-baseSummary.TextureCount,
			afterSummary.TextureBytes-baseSummary.TextureBytes,
			wantBytes)
	}

	// UpdateBox validation errors.
	if err := tex3d.UpdateBox(nil, 0, 0, 0, 0, 1, 1, 1, make([]byte, 4)); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("UpdateBox(nil dev) = %v, want ErrDeviceLost", err)
	}
	if err := tex3d.UpdateBox(dev, 3, 0, 0, 0, 1, 1, 1, make([]byte, 4)); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateBox(oob mip) = %v, want ErrInvalidTexture", err)
	}
	if err := tex3d.UpdateBox(dev, 0, 3, 0, 0, 2, 1, 1, make([]byte, 8)); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateBox(oob x) = %v, want ErrInvalidTexture", err)
	}
	if err := tex3d.UpdateBox(dev, 1, 0, 0, 1, 1, 1, 2, make([]byte, 8)); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateBox(oob mip1 z) = %v, want ErrInvalidTexture", err)
	}
	if err := tex3d.UpdateBox(dev, 0, 0, 0, 0, 1, 1, 1, nil); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateBox(empty data) = %v, want ErrInvalidTexture", err)
	}
	if err := tex3d.UpdateBox(dev, 0, 0, 0, 0, 2, 2, 2, make([]byte, 16)); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateBox(short data) = %v, want ErrInvalidTexture", err)
	}

	// Valid UpdateBox on mip 0 and mip 1.
	if err := tex3d.UpdateBox(dev, 0, 1, 1, 2, 2, 2, 2, fillRGBA8Slice(8, 200, 100, 50, 255)); err != nil {
		t.Fatalf("UpdateBox mip 0: %v", err)
	}
	if err := tex3d.UpdateBox(dev, 1, 0, 0, 0, 2, 2, 2, fillRGBA8Slice(8, 120, 130, 140, 255)); err != nil {
		t.Fatalf("UpdateBox mip 1: %v", err)
	}

	// Non-owning wrapper detach must not close the underlying texture.
	wrapped, err := render3d.WrapGPUTexture3D(tex3d.Texture())
	if err != nil {
		t.Fatalf("WrapGPUTexture3D: %v", err)
	}
	if wrapped.Owned() || !wrapped.Valid() || wrapped.Depth() != 4 {
		t.Fatalf("unexpected WrapGPUTexture3D state")
	}
	if err := wrapped.Close(); err != nil {
		t.Fatalf("wrapped.Close: %v", err)
	}
	if !tex3d.Valid() {
		t.Fatal("closing non-owning WrapGPUTexture3D closed underlying texture")
	}

	// Additional formats (R8Unorm, RGBA16Float, R32Float, RGBA32Float, RGBA8UnormSRGB).
	for _, tc := range []struct {
		fmt gpu.TextureFormat
		bpp uint64
	}{
		{gpu.FormatR8Unorm, 1},
		{gpu.FormatRGBA8UnormSRGB, 4},
		{gpu.FormatRGBA16Float, 8},
		{gpu.FormatR32Float, 4},
		{gpu.FormatRGBA32Float, 16},
	} {
		if !dev.SupportsFormat(tc.fmt) {
			continue
		}
		v, err := render3d.UploadTexture3D(nil, dev, render3d.Texture3DDesc{
			Label:  "test.vol." + tc.fmt.String(),
			Width:  2,
			Height: 2,
			Depth:  2,
			Format: tc.fmt,
			Data:   make([]byte, 2*2*2*tc.bpp),
		})
		if err != nil {
			t.Fatalf("UploadTexture3D(%s): %v", tc.fmt, err)
		}
		if v.ByteSize() != 8*tc.bpp {
			t.Fatalf("%s ByteSize() = %d, want %d", tc.fmt, v.ByteSize(), 8*tc.bpp)
		}
		_ = v.Close()
	}

	// Close & scope disposal must leak zero Resources().
	if err := tex3d.Close(); err != nil {
		t.Fatalf("tex3d.Close: %v", err)
	}
	if tex3d.Valid() || tex3d.ByteSize() != 0 {
		t.Fatalf("closed 3D texture still reports valid=%v byteSize=%d", tex3d.Valid(), tex3d.ByteSize())
	}
	scope.Dispose()

	endSummary := render3d.ResourceSummary()
	if endSummary.TextureCount != baseSummary.TextureCount || endSummary.TextureBytes != baseSummary.TextureBytes {
		t.Fatalf("3D texture resource leak: got (%d, %d B), want (%d, %d B)",
			endSummary.TextureCount, endSummary.TextureBytes,
			baseSummary.TextureCount, baseSummary.TextureBytes)
	}
}

func TestGPUTexture2DArrayUploadUpdateLayerAndResources(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	if _, err := render3d.UploadTexture2DArray(nil, nil, render3d.Texture2DArrayDesc{Width: 4, Height: 4, Layers: 2}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil device err = %v, want ErrDeviceLost", err)
	}
	disposed := core.NewRoot(core.RootOptions{})
	disposed.Dispose()
	if _, err := render3d.UploadTexture2DArray(disposed, dev, render3d.Texture2DArrayDesc{Width: 4, Height: 4, Layers: 2}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("disposed scope err = %v, want ErrInvalidTexture", err)
	}

	badDescs := []render3d.Texture2DArrayDesc{
		{Width: 0, Height: 4, Layers: 2},
		{Width: 4, Height: 4, Layers: 0},
		{Width: 4, Height: 4, Layers: 2, Format: gpu.FormatDepth24Plus},
		{Width: 4, Height: 4, Layers: 2, MipLevels: 8},
		{Width: 4, Height: 4, Layers: 2, Data: make([]byte, 16)},
		{Width: 4, Height: 4, Layers: 2, LayerData: [][]byte{make([]byte, 64)}},
		{Width: 4, Height: 4, Layers: 2, Data: make([]byte, 128), LayerData: [][]byte{make([]byte, 64), make([]byte, 64)}},
	}
	for i, d := range badDescs {
		if _, err := render3d.UploadTexture2DArray(nil, dev, d); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Errorf("badDescs[%d] err = %v, want ErrInvalidTexture", i, err)
		}
	}

	if maxLayers := dev.Limits().MaxTextureArrayLayers; maxLayers > 0 {
		if _, err := render3d.UploadTexture2DArray(nil, dev, render3d.Texture2DArrayDesc{
			Width: 2, Height: 2, Layers: maxLayers + 1,
		}); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Fatalf("exceeding MaxTextureArrayLayers err = %v, want ErrInvalidTexture", err)
		}
	}

	baseSummary := render3d.ResourceSummary()

	scope := core.NewRoot(core.RootOptions{})
	arr, err := render3d.UploadTexture2DArray(scope, dev, render3d.Texture2DArrayDesc{
		Label:  "test.arr2d",
		Width:  4,
		Height: 4,
		Layers: 3,
		Format: gpu.FormatRGBA8Unorm,
		LayerMips: [][]render3d.Texture2DArrayMip{
			{{Data: fillRGBA8Slice(16, 255, 0, 0, 255)}, {Data: fillRGBA8Slice(4, 180, 0, 0, 255)}, {Data: fillRGBA8Slice(1, 100, 0, 0, 255)}},
			{{Data: fillRGBA8Slice(16, 0, 255, 0, 255)}, {Data: fillRGBA8Slice(4, 0, 180, 0, 255)}, {Data: fillRGBA8Slice(1, 0, 100, 0, 255)}},
			{{Data: fillRGBA8Slice(16, 0, 0, 255, 255)}, {Data: fillRGBA8Slice(4, 0, 0, 180, 255)}, {Data: fillRGBA8Slice(1, 0, 0, 100, 255)}},
		},
	})
	if err != nil {
		t.Fatalf("UploadTexture2DArray: %v", err)
	}
	wantBytes := uint64(3 * (4*4*4 + 2*2*4 + 1*1*4))
	if arr.Width() != 4 || arr.Height() != 4 || arr.Layers() != 3 || arr.MipLevels() != 3 || arr.Format() != gpu.FormatRGBA8Unorm || !arr.Valid() || !arr.Owned() {
		t.Fatalf("unexpected 2DArray metadata: %dx%dx%d mips=%d", arr.Width(), arr.Height(), arr.Layers(), arr.MipLevels())
	}
	if arr.ByteSize() != wantBytes {
		t.Fatalf("ByteSize() = %d, want %d", arr.ByteSize(), wantBytes)
	}
	afterSummary := render3d.ResourceSummary()
	if afterSummary.TextureCount != baseSummary.TextureCount+1 || afterSummary.TextureBytes != baseSummary.TextureBytes+wantBytes {
		t.Fatalf("Resources delta = (+%d, +%d B), want (+1, +%d B)",
			afterSummary.TextureCount-baseSummary.TextureCount,
			afterSummary.TextureBytes-baseSummary.TextureBytes,
			wantBytes)
	}

	// UpdateLayer & UpdateLayerRect error validation.
	if err := arr.UpdateLayer(nil, 0, 0, make([]byte, 64)); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("UpdateLayer(nil dev) = %v, want ErrDeviceLost", err)
	}
	if err := arr.UpdateLayer(dev, 3, 0, make([]byte, 64)); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateLayer(oob layer) = %v, want ErrInvalidTexture", err)
	}
	if err := arr.UpdateLayer(dev, 0, 3, make([]byte, 64)); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateLayer(oob mip) = %v, want ErrInvalidTexture", err)
	}
	if err := arr.UpdateLayer(dev, 0, 0, make([]byte, 4)); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateLayer(short data) = %v, want ErrInvalidTexture", err)
	}
	if err := arr.UpdateLayerRect(dev, 1, 0, 3, 0, 2, 1, make([]byte, 8)); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("UpdateLayerRect(oob x) = %v, want ErrInvalidTexture", err)
	}

	// Valid updates.
	if err := arr.UpdateLayer(dev, 1, 0, fillRGBA8Slice(16, 255, 255, 0, 255)); err != nil {
		t.Fatalf("UpdateLayer: %v", err)
	}
	if err := arr.UpdateLayerRect(dev, 2, 0, 1, 1, 2, 2, fillRGBA8Slice(4, 255, 0, 255, 255)); err != nil {
		t.Fatalf("UpdateLayerRect: %v", err)
	}

	// WrapGPUTexture2DArray detach safety.
	wrapped, err := render3d.WrapGPUTexture2DArray(arr.Texture())
	if err != nil {
		t.Fatalf("WrapGPUTexture2DArray: %v", err)
	}
	_ = wrapped.Close()
	if !arr.Valid() {
		t.Fatal("closing WrapGPUTexture2DArray closed underlying texture")
	}

	// Scope disposal automatically releases arr and zeroes Resources().
	scope.Dispose()
	if arr.Valid() {
		t.Fatal("arr still valid after scope disposal")
	}
	endSummary := render3d.ResourceSummary()
	if endSummary.TextureCount != baseSummary.TextureCount || endSummary.TextureBytes != baseSummary.TextureBytes {
		t.Fatalf("2DArray resource leak: got (%d, %d B), want (%d, %d B)",
			endSummary.TextureCount, endSummary.TextureBytes,
			baseSummary.TextureCount, baseSummary.TextureBytes)
	}
}

func TestUploaderQueueRawTexture3DAnd2DArray(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	// Tiny per-frame byte budget to force multi-frame row and slice chunking.
	u := render3d.NewUploader(nil, dev, render3d.UploaderOptions{
		BytesPerFrame: 24,
		ChunkBytes:    12,
		Workers:       1,
	})
	defer func() { _ = u.Close() }()

	// Stream a 4x4x4 3D texture across 2 mip levels (4x4x4 with two OriginZ chunks + 2x2x2 mip 1).
	slice01 := append(
		fillRGBA8Slice(4*4, 220, 40, 20, 255),
		fillRGBA8Slice(4*4, 40, 220, 20, 255)...,
	)
	slice23 := append(
		fillRGBA8Slice(4*4, 20, 40, 220, 255),
		fillRGBA8Slice(4*4, 220, 220, 40, 255)...,
	)
	mip1 := fillRGBA8Slice(2*2*2, 128, 64, 192, 255)

	var (
		raw3D    *gpu.Texture
		raw3DErr error
	)
	h3d := u.QueueRawTexture(context.Background(), render3d.PriorityHigh, func(context.Context) (render3d.RawTextureUpload, error) {
		return render3d.RawTextureUpload{
			Desc: gpu.TextureDesc{
				Label:     "streamed.vol3d",
				Dimension: gpu.Dim3D,
				Width:     4,
				Height:    4,
				Depth:     4,
				MipLevels: 2,
				Format:    gpu.FormatRGBA8Unorm,
			},
			Mips: []render3d.TextureMipData{
				{MipLevel: 0, OriginZ: 0, Depth: 2, Data: slice01},
				{MipLevel: 0, OriginZ: 2, Depth: 2, Data: slice23},
				{MipLevel: 1, OriginZ: 0, Depth: 2, Data: mip1},
			},
		}, nil
	}, func(tex *gpu.Texture, err error) {
		raw3D, raw3DErr = tex, err
	})

	// Stream a 2x2x3 2DArray texture with Layers inferred from ArrayLayer.
	var (
		rawArr    *gpu.Texture
		rawArrErr error
	)
	hArr := u.QueueRawTexture(context.Background(), render3d.PriorityNormal, func(context.Context) (render3d.RawTextureUpload, error) {
		return render3d.RawTextureUpload{
			Desc: gpu.TextureDesc{
				Label:     "streamed.arr2d",
				Dimension: gpu.Dim2DArray,
				Width:     2,
				Height:    2,
				MipLevels: 2,
				Format:    gpu.FormatRGBA8Unorm,
			},
			Mips: []render3d.TextureMipData{
				{MipLevel: 0, ArrayLayer: 0, Data: fillRGBA8Slice(4, 255, 0, 0, 255)},
				{MipLevel: 0, ArrayLayer: 1, Data: fillRGBA8Slice(4, 0, 255, 0, 255)},
				{MipLevel: 0, ArrayLayer: 2, Data: fillRGBA8Slice(4, 0, 0, 255, 255)},
				{MipLevel: 1, ArrayLayer: 0, Data: fillRGBA8Slice(1, 100, 0, 0, 255)},
				{MipLevel: 1, ArrayLayer: 1, Data: fillRGBA8Slice(1, 0, 100, 0, 255)},
				{MipLevel: 1, ArrayLayer: 2, Data: fillRGBA8Slice(1, 0, 0, 100, 255)},
			},
		}, nil
	}, func(tex *gpu.Texture, err error) {
		rawArr, rawArrErr = tex, err
	})

	// Also queue an invalid 3D upload (OriginZ out of bounds) to verify clean failure.
	var badErr error
	hBad := u.QueueRawTexture(context.Background(), render3d.PriorityLow, func(context.Context) (render3d.RawTextureUpload, error) {
		return render3d.RawTextureUpload{
			Desc: gpu.TextureDesc{
				Dimension: gpu.Dim3D,
				Width:     2,
				Height:    2,
				Depth:     2,
				Format:    gpu.FormatRGBA8Unorm,
			},
			Mips: []render3d.TextureMipData{
				{MipLevel: 0, OriginZ: 2, Depth: 1, Data: make([]byte, 16)},
			},
		}, nil
	}, func(_ *gpu.Texture, err error) {
		badErr = err
	})

	deadline := time.Now().Add(5 * time.Second)
	for (h3d.State() != render3d.UploadReady && h3d.State() != render3d.UploadFailed) ||
		(hArr.State() != render3d.UploadReady && hArr.State() != render3d.UploadFailed) ||
		(hBad.State() != render3d.UploadReady && hBad.State() != render3d.UploadFailed) {
		u.Step()
		if time.Now().After(deadline) {
			t.Fatalf("uploader timed out: 3d=%s arr=%s bad=%s", h3d.State(), hArr.State(), hBad.State())
		}
		time.Sleep(time.Millisecond)
	}
	if raw3DErr != nil || raw3D == nil || !raw3D.Valid() {
		t.Fatalf("raw3D failed: tex=%v err=%v", raw3D, raw3DErr)
	}
	defer func() { _ = raw3D.Close() }()
	if rawArrErr != nil || rawArr == nil || !rawArr.Valid() || rawArr.Desc().Layers != 3 {
		t.Fatalf("rawArr failed: tex=%v err=%v", rawArr, rawArrErr)
	}
	defer func() { _ = rawArr.Close() }()
	if !errors.Is(badErr, render3d.ErrInvalidTexture) {
		t.Fatalf("invalid 3D raw texture err = %v, want ErrInvalidTexture", badErr)
	}

	// Verify streamed 3D and 2DArray contents by sampling them in a CustomMaterial!
	w3d, err := render3d.WrapGPUTexture3D(raw3D)
	if err != nil {
		t.Fatalf("WrapGPUTexture3D: %v", err)
	}
	defer func() { _ = w3d.Close() }()
	wArr, err := render3d.WrapGPUTexture2DArray(rawArr)
	if err != nil {
		t.Fatalf("WrapGPUTexture2DArray: %v", err)
	}
	defer func() { _ = wArr.Close() }()

	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:    "verify-streamed-non2d",
		Language: render3d.ShaderWGSL,
		Params: []render3d.ShaderParamDesc{
			{Name: "mode", Kind: render3d.ParamInt},
			{Name: "slice_w", Kind: render3d.ParamFloat},
			{Name: "lod", Kind: render3d.ParamFloat},
			{Name: "layer_idx", Kind: render3d.ParamInt},
			{Name: "vol", Kind: render3d.ParamTexture3D},
			{Name: "arr", Kind: render3d.ParamTexture2DArray},
		},
		Source: `
struct VSIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
struct VSOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}
@vertex fn vs_main(in: VSIn) -> VSOut {
	var out: VSOut;
	out.clip = vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	return out;
}
@fragment fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	if (material.mode == 0) {
		return textureSampleLevel(vol, vol_sampler, vec3<f32>(0.5, 0.5, material.slice_w), material.lod);
	}
	return textureSampleLevel(arr, arr_sampler, vec2<f32>(0.5, 0.5), material.layer_idx, material.lod);
}
`,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	defer func() { _ = mat.Close() }()

	nearest, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	defer func() { _ = nearest.Close() }()

	mesh, err := render3d.UploadMesh(nil, dev, non2DClipQuad(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer func() { _ = mesh.Close() }()

	if err := mat.SetTexture3DWithSampler("vol", w3d, nearest); err != nil {
		t.Fatalf("SetTexture3DWithSampler: %v", err)
	}
	if err := mat.SetTexture2DArrayWithSampler("arr", wArr, nearest); err != nil {
		t.Fatalf("SetTexture2DArrayWithSampler: %v", err)
	}

	renderAndCheck := func(mode int32, sliceW, lod float32, layer int32, want color.RGBA) {
		t.Helper()
		_ = mat.SetInt("mode", mode)
		_ = mat.SetFloat("slice_w", sliceW)
		_ = mat.SetFloat("lod", lod)
		_ = mat.SetInt("layer_idx", layer)
		if err := mat.Sync(dev); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		mat.Draw(pass, mesh)
		pass.End()
		dev.Submit(enc.Finish())
		assertSoftPixelNear(t, sr.Image(), 4, 4, want, 2)
	}

	// Slice 0 (z=0.125), slice 2 (z=0.625), mip 1 of 3D texture.
	renderAndCheck(0, 0.125, 0, 0, color.RGBA{R: 220, G: 40, B: 20, A: 255})
	renderAndCheck(0, 0.625, 0, 0, color.RGBA{R: 20, G: 40, B: 220, A: 255})
	renderAndCheck(0, 0.5, 1, 0, color.RGBA{R: 128, G: 64, B: 192, A: 255})
	// Layer 1 mip 0 and layer 2 mip 1 of 2DArray texture.
	renderAndCheck(1, 0, 0, 1, color.RGBA{R: 0, G: 255, B: 0, A: 255})
	renderAndCheck(1, 0, 1, 2, color.RGBA{R: 0, G: 0, B: 100, A: 255})
}

func TestRenderTextureDepthOnlyAndDepthGPUTexture(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	// Backwards-compatibility: zero ColorFormat with DepthOnly: false still defaults to RGBA8Unorm.
	compat, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{Width: 16, Height: 16})
	if err != nil {
		t.Fatalf("compat NewRenderTexture: %v", err)
	}
	if compat.DepthOnly() || compat.ColorFormat() != gpu.FormatRGBA8Unorm || compat.ColorCount() != 1 || compat.DepthGPUTexture() != nil {
		t.Fatalf("unexpected compat RenderTexture: depthOnly=%v colorFmt=%s count=%d", compat.DepthOnly(), compat.ColorFormat(), compat.ColorCount())
	}
	_ = compat.Close()

	// DepthOnly validation rejections.
	badDepthDescs := []render3d.RenderTextureDesc{
		{Width: 16, Height: 16, DepthOnly: true, ColorFormat: gpu.FormatRGBA8Unorm},
		{Width: 16, Height: 16, DepthOnly: true, ColorAttachments: []render3d.RenderAttachmentDesc{{Format: gpu.FormatRGBA8Unorm}}},
		{Width: 16, Height: 16, DepthOnly: true, SampleCount: 4},
		{Width: 16, Height: 16, DepthOnly: true, MipLevels: 2},
		{Width: 16, Height: 16, DepthOnly: true, GenerateMipmaps: true},
		{Width: 16, Height: 16, DepthOnly: true, Layers: 2},
		{Width: 16, Height: 16, DepthOnly: true, DepthFormat: gpu.FormatStencil8},
		{Width: 16, Height: 16, DepthOnly: true, DepthFormat: gpu.FormatRGBA8Unorm},
	}
	for i, d := range badDepthDescs {
		if _, err := render3d.NewRenderTexture(nil, dev, d); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
			t.Errorf("badDepthDescs[%d] err = %v, want ErrInvalidRenderTexture", i, err)
		}
	}

	baseSummary := render3d.ResourceSummary()

	// Create DepthOnly RenderTexture (defaulting DepthFormat to FormatDepth32Float).
	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:     "shadow.depth",
		Width:     16,
		Height:    16,
		DepthOnly: true,
	})
	if err != nil {
		t.Fatalf("DepthOnly NewRenderTexture: %v", err)
	}
	if !rt.DepthOnly() || !rt.Valid() || rt.ColorCount() != 0 || rt.ColorFormat() != gpu.FormatUndefined || rt.DepthFormat() != gpu.FormatDepth32Float {
		t.Fatalf("unexpected DepthOnly state: depthOnly=%v valid=%v colorCount=%d colorFmt=%s depthFmt=%s",
			rt.DepthOnly(), rt.Valid(), rt.ColorCount(), rt.ColorFormat(), rt.DepthFormat())
	}
	if rt.Texture() != nil || rt.ColorTexture() != nil || rt.GPUTexture() != nil || rt.ColorTargets() != nil {
		t.Fatal("DepthOnly RenderTexture must report nil color handles")
	}
	depthGPU := rt.DepthGPUTexture()
	if depthGPU == nil || !depthGPU.Valid() || depthGPU.Owned() || depthGPU.Format() != gpu.FormatDepth32Float {
		t.Fatalf("unexpected DepthGPUTexture: %v", depthGPU)
	}
	wantBytes := gpu.FormatDepth32Float.ByteSize(16, 16)
	if rt.ByteSize() != wantBytes {
		t.Fatalf("DepthOnly ByteSize() = %d, want %d", rt.ByteSize(), wantBytes)
	}
	s1 := render3d.ResourceSummary()
	if s1.TextureCount != baseSummary.TextureCount+1 || s1.TextureBytes != baseSummary.TextureBytes+wantBytes {
		t.Fatalf("Resources delta = (+%d, +%d B), want (+1, +%d B)",
			s1.TextureCount-baseSummary.TextureCount, s1.TextureBytes-baseSummary.TextureBytes, wantBytes)
	}

	// Closing borrowed DepthGPUTexture must detach without closing rt's depth texture.
	if err := depthGPU.Close(); err != nil {
		t.Fatalf("depthGPU.Close: %v", err)
	}
	if !rt.Valid() {
		t.Fatal("closing borrowed DepthGPUTexture invalidated RenderTexture")
	}
	depthGPU2 := rt.DepthGPUTexture()
	if depthGPU2 == nil || !depthGPU2.Valid() {
		t.Fatal("re-fetched DepthGPUTexture is not valid")
	}

	// DepthSampler defaults to nearest clamp-to-edge, and BindDepthTexture rejects color textures.
	dsamp, err := rt.DepthSampler(dev)
	if err != nil {
		t.Fatalf("DepthSampler: %v", err)
	}
	if dsamp.Options().MinFilter != gpu.FilterNearest || dsamp.Options().MagFilter != gpu.FilterNearest || dsamp.Options().Compare != gpu.CompareUndefined {
		t.Fatalf("unexpected DepthSampler options: %+v", dsamp.Options())
	}
	depthLayout, err := render3d.DepthTextureBindingLayout(nil, dev, false)
	if err != nil {
		t.Fatalf("DepthTextureBindingLayout: %v", err)
	}
	defer func() { _ = depthLayout.Close() }()
	bg, err := render3d.BindDepthTexture(nil, dev, depthLayout, depthGPU2, dsamp)
	if err != nil {
		t.Fatalf("BindDepthTexture: %v", err)
	}
	_ = bg.Close()

	// Color texture must be rejected by BindDepthTexture.
	colorTex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{255, 255, 255, 255},
	}, render3d.TextureUpload{})
	if err != nil {
		t.Fatalf("UploadTexturePixels: %v", err)
	}
	if _, err := render3d.BindDepthTexture(nil, dev, depthLayout, colorTex, dsamp); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("BindDepthTexture(colorTex) = %v, want ErrInvalidTexture", err)
	}
	_ = colorTex.Close()

	// Render a depth-only pass (ClearPassDesc + LoadPassDesc), then Resize mid-frame and flush via BeginFrame.
	depthMod, err := gpu.CompileShader(gpu.ShaderDesc{
		Label: "test-depth-only-vs",
		Source: `
struct VSIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
@vertex fn vs_depth(in: VSIn) -> @builtin(position) vec4<f32> {
	return vec4<f32>(in.pos, 1.0);
}
`,
	})
	if err != nil {
		t.Fatalf("CompileShader depth-only: %v", err)
	}
	depthPipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "test-depth-only-pipe",
		Vertex:        gpu.ShaderStage{Module: depthMod, EntryPoint: "vs_depth"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList},
		DepthStencil: &gpu.DepthStencilState{
			Format:       gpu.FormatDepth32Float,
			DepthWrite:   true,
			DepthCompare: gpu.CompareLess,
		},
	})
	if err != nil {
		t.Fatalf("CreatePipeline depth-only: %v", err)
	}
	defer func() { _ = depthPipe.Close() }()

	leftMesh, err := render3d.UploadMesh(nil, dev, depthOnlyQuadMesh(0.25, -1, -1, 0, 1), render3d.MeshUpload{Label: "left-depth"})
	if err != nil {
		t.Fatalf("UploadMesh left: %v", err)
	}
	defer func() { _ = leftMesh.Close() }()

	rt.BeginFrame()
	enc := dev.BeginEncoder()
	p1 := enc.BeginRenderPass(rt.ClearPassDesc("depth-clear", nil, 1.0))
	p1.SetPipeline(depthPipe)
	leftMesh.Draw(p1)
	p1.End()
	p2 := enc.BeginRenderPass(rt.LoadPassDesc("depth-load"))
	p2.End()
	dev.Submit(enc.Finish())

	// Mid-frame Resize retires old depth texture cleanly; BeginFrame releases retired set.
	resized, err := rt.Resize(dev, 32, 32)
	if err != nil || !resized {
		t.Fatalf("Resize(32, 32) = (%v, %v), want (true, nil)", resized, err)
	}
	if rt.Width() != 32 || rt.Height() != 32 || rt.Generation() != 2 {
		t.Fatalf("post-Resize metadata: %dx%d gen=%d", rt.Width(), rt.Height(), rt.Generation())
	}
	rt.BeginFrame()
	want32Bytes := gpu.FormatDepth32Float.ByteSize(32, 32)
	s2 := render3d.ResourceSummary()
	if s2.TextureCount != baseSummary.TextureCount+1 || s2.TextureBytes != baseSummary.TextureBytes+want32Bytes {
		t.Fatalf("post-Resize Resources delta = (+%d, +%d B), want (+1, +%d B)",
			s2.TextureCount-baseSummary.TextureCount, s2.TextureBytes-baseSummary.TextureBytes, want32Bytes)
	}

	if err := rt.Close(); err != nil {
		t.Fatalf("rt.Close: %v", err)
	}
	sEnd := render3d.ResourceSummary()
	if sEnd.TextureCount != baseSummary.TextureCount || sEnd.TextureBytes != baseSummary.TextureBytes {
		t.Fatalf("DepthOnly RenderTexture resource leak: got (%d, %d B), want (%d, %d B)",
			sEnd.TextureCount, sEnd.TextureBytes, baseSummary.TextureCount, baseSummary.TextureBytes)
	}
}

func TestCustomMaterialNon2DAndDepthSamplingSoftwareRenderer(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	// 1. Kage must cleanly reject non-2D texture parameter kinds.
	for _, kind := range []render3d.ShaderParamKind{
		render3d.ParamTexture3D,
		render3d.ParamTexture2DArray,
		render3d.ParamTextureCube,
		render3d.ParamDepthTexture,
	} {
		err := (render3d.CustomShaderDesc{
			Label:    "kage-reject",
			Language: render3d.ShaderKage,
			Source:   "func Surface() vec4 { return vec4(1, 1, 1, 1) }",
			Params:   []render3d.ShaderParamDesc{{Name: "t", Kind: kind}},
		}).Validate()
		if !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
			t.Errorf("ShaderKage with %s: err = %v, want ErrInvalidCustomMaterial", kind, err)
		}
	}

	// 2. Compare on non-depth param or Default on ParamDepthTexture must be rejected.
	if err := (render3d.CustomShaderDesc{
		Label:    "bad-cmp",
		Language: render3d.ShaderWGSL,
		Source:   "@vertex fn vs_main() -> @builtin(position) vec4<f32> { return vec4<f32>(0.0); } @fragment fn fs_main() -> @location(0) vec4<f32> { return vec4<f32>(1.0); }",
		Params:   []render3d.ShaderParamDesc{{Name: "v", Kind: render3d.ParamTexture3D, Compare: gpu.CompareLess}},
	}).Validate(); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("Compare on ParamTexture3D err = %v, want ErrInvalidCustomMaterial", err)
	}
	if err := (render3d.CustomShaderDesc{
		Label:    "bad-depth-default",
		Language: render3d.ShaderWGSL,
		Source:   "@vertex fn vs_main() -> @builtin(position) vec4<f32> { return vec4<f32>(0.0); } @fragment fn fs_main() -> @location(0) vec4<f32> { return vec4<f32>(1.0); }",
		Params:   []render3d.ShaderParamDesc{{Name: "d", Kind: render3d.ParamDepthTexture, Default: [4]byte{1, 2, 3, 4}}},
	}).Validate(); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("Default on ParamDepthTexture err = %v, want ErrInvalidCustomMaterial", err)
	}

	// 3. Build a CustomMaterial declaring ALL 4 new non-2D/depth texture kinds
	// (including BOTH a regular texture_depth_2d AND a sampler_comparison texture_depth_2d).
	shaderDesc := render3d.CustomShaderDesc{
		Label:    "all-non2d-and-depth",
		Language: render3d.ShaderWGSL,
		Params: []render3d.ShaderParamDesc{
			{Name: "mode", Kind: render3d.ParamInt},
			{Name: "coord_z", Kind: render3d.ParamFloat},
			{Name: "layer_idx", Kind: render3d.ParamInt},
			{Name: "ref_depth", Kind: render3d.ParamFloat},
			{Name: "cube_dir", Kind: render3d.ParamVec3, Default: math3d.Vec3{X: 1}},
			{Name: "vol", Kind: render3d.ParamTexture3D, Default: color.RGBA{R: 11, G: 22, B: 33, A: 255}},
			{Name: "arr", Kind: render3d.ParamTexture2DArray, Default: color.RGBA{R: 44, G: 55, B: 66, A: 255}},
			{Name: "env", Kind: render3d.ParamTextureCube, Default: color.RGBA{R: 77, G: 88, B: 99, A: 255}},
			{Name: "scene_depth", Kind: render3d.ParamDepthTexture},
			{Name: "shadow_depth", Kind: render3d.ParamDepthTexture, Compare: gpu.CompareLessEqual},
		},
		Source: `
struct VSIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
struct VSOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}
@vertex fn vs_main(in: VSIn) -> VSOut {
	var out: VSOut;
	out.clip = vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	return out;
}
@fragment fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	if (material.mode == 0) {
		return textureSampleLevel(vol, vol_sampler, vec3<f32>(0.5, 0.5, material.coord_z), 0.0);
	}
	if (material.mode == 1) {
		return textureSampleLevel(arr, arr_sampler, vec2<f32>(0.5, 0.5), material.layer_idx, 0.0);
	}
	if (material.mode == 2) {
		return textureSampleLevel(env, env_sampler, normalize(material.cube_dir), 0.0);
	}
	if (material.mode == 3) {
		let d = textureSampleLevel(scene_depth, scene_depth_sampler, in.uv, 0);
		return vec4<f32>(d, d, d, 1.0);
	}
	if (material.mode == 4) {
		let dims = textureDimensions(scene_depth, 0);
		let px = clamp(i32(in.uv.x * f32(dims.x)), 0, i32(dims.x) - 1);
		let py = clamp(i32(in.uv.y * f32(dims.y)), 0, i32(dims.y) - 1);
		let d = textureLoad(scene_depth, vec2<i32>(px, py), 0);
		return vec4<f32>(d, d, d, 1.0);
	}
	let cmp = textureSampleCompareLevel(shadow_depth, shadow_depth_sampler, in.uv, material.ref_depth);
	return vec4<f32>(cmp, cmp, cmp, 1.0);
}
`,
	}

	// Cross-backend CompileCheckDesc must pass!
	if err := render3d.CompileCheckDesc(shaderDesc); err != nil {
		t.Fatalf("CompileCheckDesc failed: %v", err)
	}

	baseSummary := render3d.ResourceSummary()

	mat, err := render3d.NewCustomMaterial(nil, dev, shaderDesc)
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}

	// Verify generated WGSL declarations.
	wgsl := mat.WGSL()
	for _, want := range []string{
		"var vol: texture_3d<f32>;",
		"var vol_sampler: sampler;",
		"var arr: texture_2d_array<f32>;",
		"var arr_sampler: sampler;",
		"var env: texture_cube<f32>;",
		"var env_sampler: sampler;",
		"var scene_depth: texture_depth_2d;",
		"var scene_depth_sampler: sampler;",
		"var shadow_depth: texture_depth_2d;",
		"var shadow_depth_sampler: sampler_comparison;",
	} {
		if !strings.Contains(wgsl, want) {
			t.Errorf("generated WGSL missing %q", want)
		}
	}

	// Verify ParamBinding works for every non-2D texture param.
	for _, name := range []string{"vol", "arr", "env", "scene_depth", "shadow_depth"} {
		tb, sb, ok := mat.ParamBinding(name)
		if !ok || sb != tb+1 {
			t.Fatalf("ParamBinding(%q) = (%d, %d, %v)", name, tb, sb, ok)
		}
	}

	mesh, err := render3d.UploadMesh(nil, dev, non2DClipQuad(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer func() { _ = mesh.Close() }()

	drawMode := func(mode int32) *image.RGBA {
		t.Helper()
		if err := mat.SetInt("mode", mode); err != nil {
			t.Fatalf("SetInt mode: %v", err)
		}
		if err := mat.Sync(dev); err != nil {
			t.Fatalf("Sync: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
		})
		mat.Draw(pass, mesh)
		pass.End()
		dev.Submit(enc.Finish())
		return sr.Image()
	}

	// 4. Verify unbound fallback textures for all 5 slots before binding real resources!
	assertSoftPixelNear(t, drawMode(0), 8, 8, color.RGBA{R: 11, G: 22, B: 33, A: 255}, 1)
	assertSoftPixelNear(t, drawMode(1), 8, 8, color.RGBA{R: 44, G: 55, B: 66, A: 255}, 1)
	assertSoftPixelNear(t, drawMode(2), 8, 8, color.RGBA{R: 77, G: 88, B: 99, A: 255}, 1)
	assertSoftPixelNear(t, drawMode(3), 8, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 1) // 1x1 depth fallback == 1.0

	// 5. Upload real 3D volume, 2D array, cubemap, and render a depth-only RenderTexture.
	volData := make([]byte, 0, 2*2*2*4)
	volData = append(volData, fillRGBA8Slice(4, 240, 20, 10, 255)...) // z=0: red
	volData = append(volData, fillRGBA8Slice(4, 10, 240, 20, 255)...) // z=1: green
	volTex, err := render3d.UploadTexture3D(nil, dev, render3d.Texture3DDesc{
		Label:  "live.vol",
		Width:  2,
		Height: 2,
		Depth:  2,
		Format: gpu.FormatRGBA8Unorm,
		Data:   volData,
	})
	if err != nil {
		t.Fatalf("UploadTexture3D: %v", err)
	}
	defer func() { _ = volTex.Close() }()

	arrTex, err := render3d.UploadTexture2DArray(nil, dev, render3d.Texture2DArrayDesc{
		Label:  "live.arr",
		Width:  2,
		Height: 2,
		Layers: 2,
		Format: gpu.FormatRGBA8Unorm,
		LayerData: [][]byte{
			fillRGBA8Slice(4, 200, 100, 0, 255),
			fillRGBA8Slice(4, 0, 100, 200, 255),
		},
	})
	if err != nil {
		t.Fatalf("UploadTexture2DArray: %v", err)
	}
	defer func() { _ = arrTex.Close() }()

	cubeCM := &render3d.Cubemap{
		Faces: [6]*image.RGBA{
			makeSolidImage(2, color.RGBA{R: 255, G: 0, B: 0, A: 255}),     // +X red
			makeSolidImage(2, color.RGBA{R: 0, G: 255, B: 0, A: 255}),     // -X green
			makeSolidImage(2, color.RGBA{R: 0, G: 0, B: 255, A: 255}),     // +Y blue
			makeSolidImage(2, color.RGBA{R: 255, G: 255, B: 0, A: 255}),   // -Y yellow
			makeSolidImage(2, color.RGBA{R: 0, G: 255, B: 255, A: 255}),   // +Z cyan
			makeSolidImage(2, color.RGBA{R: 255, G: 0, B: 255, A: 255}),   // -Z magenta
		},
	}
	cubeTex, err := render3d.UploadCubemap(nil, dev, cubeCM, render3d.CubemapUpload{Label: "live.cube"})
	if err != nil {
		t.Fatalf("UploadCubemap: %v", err)
	}
	defer func() { _ = cubeTex.Close() }()

	// Render left half of depth-only RenderTexture at depth z = 0.25, right half stays cleared to 1.0.
	depthRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "live.depth_only",
		Width:       16,
		Height:      16,
		DepthOnly:   true,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture DepthOnly: %v", err)
	}
	defer func() { _ = depthRT.Close() }()

	depthMod, err := gpu.CompileShader(gpu.ShaderDesc{
		Label: "render-depth-vs",
		Source: `
struct VSIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
@vertex fn vs_depth(in: VSIn) -> @builtin(position) vec4<f32> {
	return vec4<f32>(in.pos, 1.0);
}
`,
	})
	if err != nil {
		t.Fatalf("CompileShader: %v", err)
	}
	depthPipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "render-depth-pipe",
		Vertex:        gpu.ShaderStage{Module: depthMod, EntryPoint: "vs_depth"},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList},
		DepthStencil: &gpu.DepthStencilState{
			Format:       gpu.FormatDepth32Float,
			DepthWrite:   true,
			DepthCompare: gpu.CompareLess,
		},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	defer func() { _ = depthPipe.Close() }()

	halfQuad, err := render3d.UploadMesh(nil, dev, depthOnlyQuadMesh(0.25, -1, -1, 0, 1), render3d.MeshUpload{Label: "half-quad"})
	if err != nil {
		t.Fatalf("UploadMesh halfQuad: %v", err)
	}
	defer func() { _ = halfQuad.Close() }()

	enc := dev.BeginEncoder()
	dp := enc.BeginRenderPass(depthRT.ClearPassDesc("fill-depth", nil, 1.0))
	dp.SetPipeline(depthPipe)
	halfQuad.Draw(dp)
	dp.End()
	dev.Submit(enc.Finish())

	// Reject color texture and mismatched samplers on ParamDepthTexture!
	colorTex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{255, 255, 255, 255},
	}, render3d.TextureUpload{})
	if err != nil {
		t.Fatalf("UploadTexturePixels: %v", err)
	}
	defer func() { _ = colorTex.Close() }()
	if err := mat.SetDepthTexture("scene_depth", colorTex); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("SetDepthTexture(colorTex) = %v, want ErrInvalidTexture", err)
	}
	nearestSamp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler nearest: %v", err)
	}
	defer func() { _ = nearestSamp.Close() }()
	cmpSamp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerDepthCompare(gpu.CompareLessEqual))
	if err != nil {
		t.Fatalf("NewGPUSampler cmp: %v", err)
	}
	defer func() { _ = cmpSamp.Close() }()
	if err := mat.SetDepthTextureWithSampler("scene_depth", depthRT.DepthGPUTexture(), cmpSamp); !errors.Is(err, render3d.ErrInvalidSampler) {
		t.Fatalf("comparison sampler on non-comparison depth param = %v, want ErrInvalidSampler", err)
	}
	if err := mat.SetDepthTextureWithSampler("shadow_depth", depthRT.DepthGPUTexture(), nearestSamp); !errors.Is(err, render3d.ErrInvalidSampler) {
		t.Fatalf("regular sampler on comparison depth param = %v, want ErrInvalidSampler", err)
	}

	// Bind all real textures.
	if err := mat.SetTexture3DWithSampler("vol", volTex, nearestSamp); err != nil {
		t.Fatalf("SetTexture3DWithSampler: %v", err)
	}
	if err := mat.SetTexture2DArrayWithSampler("arr", arrTex, nearestSamp); err != nil {
		t.Fatalf("SetTexture2DArrayWithSampler: %v", err)
	}
	if err := mat.SetTextureCube("env", cubeTex); err != nil {
		t.Fatalf("SetTextureCube: %v", err)
	}
	if err := mat.SetDepthTexture("scene_depth", depthRT.DepthGPUTexture()); err != nil {
		t.Fatalf("SetDepthTexture: %v", err)
	}
	if err := mat.SetRawDepthTexture("shadow_depth", depthRT.DepthTexture()); err != nil {
		t.Fatalf("SetRawDepthTexture: %v", err)
	}

	// Sample 3D texture slice 0 (red) and slice 1 (green), then UpdateBox slice 1 to blue and verify!
	_ = mat.SetFloat("coord_z", 0.25)
	assertSoftPixelNear(t, drawMode(0), 8, 8, color.RGBA{R: 240, G: 20, B: 10, A: 255}, 2)
	_ = mat.SetFloat("coord_z", 0.75)
	assertSoftPixelNear(t, drawMode(0), 8, 8, color.RGBA{R: 10, G: 240, B: 20, A: 255}, 2)
	if err := volTex.UpdateBox(dev, 0, 0, 0, 1, 2, 2, 1, fillRGBA8Slice(4, 15, 30, 245, 255)); err != nil {
		t.Fatalf("UpdateBox slice 1: %v", err)
	}
	assertSoftPixelNear(t, drawMode(0), 8, 8, color.RGBA{R: 15, G: 30, B: 245, A: 255}, 2)

	// Sample 2D array layer 0 & layer 1, then UpdateLayer layer 1 and verify!
	_ = mat.SetInt("layer_idx", 0)
	assertSoftPixelNear(t, drawMode(1), 8, 8, color.RGBA{R: 200, G: 100, B: 0, A: 255}, 2)
	_ = mat.SetInt("layer_idx", 1)
	assertSoftPixelNear(t, drawMode(1), 8, 8, color.RGBA{R: 0, G: 100, B: 200, A: 255}, 2)
	if err := arrTex.UpdateLayer(dev, 1, 0, fillRGBA8Slice(4, 180, 0, 180, 255)); err != nil {
		t.Fatalf("UpdateLayer 1: %v", err)
	}
	assertSoftPixelNear(t, drawMode(1), 8, 8, color.RGBA{R: 180, G: 0, B: 180, A: 255}, 2)

	// Sample cubemap faces (+X red, +Y blue, -Z magenta).
	_ = mat.SetVec3("cube_dir", math3d.Vec3{X: 1, Y: 0, Z: 0})
	assertSoftPixelNear(t, drawMode(2), 8, 8, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 2)
	_ = mat.SetVec3("cube_dir", math3d.Vec3{X: 0, Y: 1, Z: 0})
	assertSoftPixelNear(t, drawMode(2), 8, 8, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 2)
	_ = mat.SetVec3("cube_dir", math3d.Vec3{X: 0, Y: 0, Z: -1})
	assertSoftPixelNear(t, drawMode(2), 8, 8, color.RGBA{R: 255, G: 0, B: 255, A: 255}, 2)

	// Sample depth texture via textureSampleLevel (mode 3) AND textureLoad (mode 4):
	// Left half (x=3) has depth 0.25 (~64), right half (x=12) has cleared depth 1.0 (255).
	for _, depthMode := range []int32{3, 4} {
		img := drawMode(depthMode)
		assertSoftPixelNear(t, img, 3, 8, color.RGBA{R: 64, G: 64, B: 64, A: 255}, 3)
		assertSoftPixelNear(t, img, 12, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 2)
	}

	// Sample depth texture via textureSampleCompareLevel (mode 5, CompareLessEqual):
	// With ref_depth = 0.5: left half (stored 0.25) => 0.5 <= 0.25 is FALSE (0); right half (stored 1.0) => 0.5 <= 1.0 is TRUE (255).
	_ = mat.SetFloat("ref_depth", 0.5)
	cmpImg := drawMode(5)
	assertSoftPixelNear(t, cmpImg, 3, 8, color.RGBA{R: 0, G: 0, B: 0, A: 255}, 2)
	assertSoftPixelNear(t, cmpImg, 12, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 2)
	// With ref_depth = 0.1: both left (0.25) and right (1.0) pass 0.1 <= depth => 255.
	_ = mat.SetFloat("ref_depth", 0.1)
	cmpImg2 := drawMode(5)
	assertSoftPixelNear(t, cmpImg2, 3, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 2)
	assertSoftPixelNear(t, cmpImg2, 12, 8, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 2)

	// ApplyMap reset to nil restores fallback textures cleanly.
	if err := mat.ApplyMap(map[string]any{
		"vol":         nil,
		"arr":         nil,
		"env":         nil,
		"scene_depth": nil,
	}); err != nil {
		t.Fatalf("ApplyMap nil reset: %v", err)
	}
	assertSoftPixelNear(t, drawMode(0), 8, 8, color.RGBA{R: 11, G: 22, B: 33, A: 255}, 1)

	// Closing material + all test textures must leak zero Resources().
	if err := mat.Close(); err != nil {
		t.Fatalf("mat.Close: %v", err)
	}
	_ = colorTex.Close()
	_ = volTex.Close()
	_ = arrTex.Close()
	_ = cubeTex.Close()
	_ = depthRT.Close()
	_ = mesh.Close()
	_ = halfQuad.Close()

	endSummary := render3d.ResourceSummary()
	if endSummary.TextureCount != baseSummary.TextureCount || endSummary.TextureBytes != baseSummary.TextureBytes {
		t.Fatalf("CustomMaterial non-2D texture leak: got (%d, %d B), want (%d, %d B)",
			endSummary.TextureCount, endSummary.TextureBytes,
			baseSummary.TextureCount, baseSummary.TextureBytes)
	}
}

func TestNon2DAndDepthCustomMaterialRetainedDeviceLoss(t *testing.T) {
	const size = 16
	var (
		mesh    *render3d.GPUMesh
		volTex  *render3d.GPUTexture3D
		arrTex  *render3d.GPUTexture2DArray
		depthRT *render3d.RenderTexture
		mat     *render3d.CustomMaterial
		curDev  *gpu.Device
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "non2d-retained",
			Style:       core.Style{Width: core.Pt(size), Height: core.Pt(size)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				curDev = dev
				if mesh == nil {
					var err error
					mesh, err = render3d.UploadMesh(cx, dev, non2DClipQuad(), render3d.MeshUpload{Label: "quad", Retained: true})
					if err != nil {
						t.Fatalf("UploadMesh: %v", err)
					}
				}
				if volTex == nil {
					var err error
					volTex, err = render3d.UploadTexture3D(cx, dev, render3d.Texture3DDesc{
						Label:    "retained.vol",
						Width:    1,
						Height:   1,
						Depth:    1,
						Format:   gpu.FormatRGBA8Unorm,
						Data:     []byte{200, 50, 0, 255},
						Retained: true,
					})
					if err != nil {
						t.Fatalf("UploadTexture3D: %v", err)
					}
				}
				if arrTex == nil {
					var err error
					arrTex, err = render3d.UploadTexture2DArray(cx, dev, render3d.Texture2DArrayDesc{
						Label:    "retained.arr",
						Width:    1,
						Height:   1,
						Layers:   2,
						Format:   gpu.FormatRGBA8Unorm,
						Data:     []byte{0, 0, 0, 255, 0, 100, 220, 255},
						Retained: true,
					})
					if err != nil {
						t.Fatalf("UploadTexture2DArray: %v", err)
					}
				}
				if depthRT == nil {
					var err error
					depthRT, err = render3d.NewRenderTexture(cx, dev, render3d.RenderTextureDesc{
						Label:       "retained.depth",
						Width:       size,
						Height:      size,
						DepthOnly:   true,
						DepthFormat: gpu.FormatDepth32Float,
						Retained:    true,
					})
					if err != nil {
						t.Fatalf("NewRenderTexture DepthOnly: %v", err)
					}
				}
				if mat == nil {
					var err error
					mat, err = render3d.NewCustomMaterial(cx, dev, render3d.CustomShaderDesc{
						Label:       "retained.non2d",
						Language:    render3d.ShaderWGSL,
						DepthFormat: gpu.FormatDepth24Plus,
						Retained:    true,
						Params: []render3d.ShaderParamDesc{
							{Name: "vol", Kind: render3d.ParamTexture3D},
							{Name: "arr", Kind: render3d.ParamTexture2DArray},
							{Name: "depth_tex", Kind: render3d.ParamDepthTexture},
						},
						Source: `
struct VSIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
struct VSOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}
@vertex fn vs_main(in: VSIn) -> VSOut {
	var out: VSOut;
	out.clip = vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	return out;
}
@fragment fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	let v = textureSampleLevel(vol, vol_sampler, vec3<f32>(0.5, 0.5, 0.5), 0.0);
	let a = textureSampleLevel(arr, arr_sampler, vec2<f32>(0.5, 0.5), 1, 0.0);
	let d = textureSampleLevel(depth_tex, depth_tex_sampler, in.uv, 0);
	return vec4<f32>(v.r * d, a.g * d, a.b * d, 1.0);
}
`,
					})
					if err != nil {
						t.Fatalf("NewCustomMaterial: %v", err)
					}
					if err := mat.SetTexture3D("vol", volTex); err != nil {
						t.Fatalf("SetTexture3D: %v", err)
					}
					if err := mat.SetTexture2DArray("arr", arrTex); err != nil {
						t.Fatalf("SetTexture2DArray: %v", err)
					}
					if err := mat.SetDepthTexture("depth_tex", depthRT.DepthGPUTexture()); err != nil {
						t.Fatalf("SetDepthTexture: %v", err)
					}
					if err := mat.Sync(dev); err != nil {
						t.Fatalf("Sync: %v", err)
					}
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				// Clear depth-only target to 1.0 every frame so restored depth is deterministic on hardware & software backends.
				dp := frame.BeginRenderPass(depthRT.ClearPassDesc("clear-depth", nil, 1.0))
				dp.End()

				pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
				pass.ClearColor(core.RGB(0x000000))
				pass.ClearDepth(1)
				mat.Draw(pass, mesh)
				pass.End()
				frame.Submit()
			},
		})
	}, nsgotest.Size(size, size), nsgotest.ManualFrames())

	want := color.RGBA{R: 200, G: 100, B: 220, A: 255}
	app.Advance(16 * time.Millisecond)
	img, err := app.GPUReadPixels("id:non2d-retained")
	if err != nil {
		t.Fatalf("GPUReadPixels before loss: %v", err)
	}
	assertSoftPixelNear(t, img, size/2, size/2, want, 3)

	app.TriggerGPUDeviceLost("id:non2d-retained", nsgotest.GPULostContextLost, "context lost")
	if volTex.Valid() || arrTex.Valid() || depthRT.Valid() || mat.Valid() {
		t.Fatalf("retained resources still valid while device is lost: vol=%v arr=%v depth=%v mat=%v",
			volTex.Valid(), arrTex.Valid(), depthRT.Valid(), mat.Valid())
	}

	app.RestoreGPUDevice("id:non2d-retained")
	if !volTex.Valid() || !arrTex.Valid() || !depthRT.Valid() || !mat.Valid() {
		t.Fatalf("retained resources not valid after restore: vol=%v arr=%v depth=%v mat=%v",
			volTex.Valid(), arrTex.Valid(), depthRT.Valid(), mat.Valid())
	}
	app.Advance(16 * time.Millisecond)
	img, err = app.GPUReadPixels("id:non2d-retained")
	if err != nil {
		t.Fatalf("GPUReadPixels after restore: %v", err)
	}
	assertSoftPixelNear(t, img, size/2, size/2, want, 3)

	// Sub-box UpdateBox and UpdateLayer must work cleanly after device restore.
	app.Post(func() {
		if err := volTex.UpdateBox(curDev, 0, 0, 0, 0, 1, 1, 1, []byte{100, 0, 0, 255}); err != nil {
			t.Fatalf("UpdateBox after restore: %v", err)
		}
		if err := arrTex.UpdateLayer(curDev, 1, 0, []byte{0, 200, 50, 255}); err != nil {
			t.Fatalf("UpdateLayer after restore: %v", err)
		}
	})
	app.Settle()
	app.Advance(16 * time.Millisecond)
	img, err = app.GPUReadPixels("id:non2d-retained")
	if err != nil {
		t.Fatalf("GPUReadPixels after post-restore update: %v", err)
	}
	assertSoftPixelNear(t, img, size/2, size/2, color.RGBA{R: 100, G: 200, B: 50, A: 255}, 3)
}

func TestReviewRegressionsNon2DAndDepth(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()

	// 1. SetDepthTextureWithSampler: nil receiver must not panic even with an invalid texture,
	// and valid material must validate param name/kind before checking tex.Valid().
	closedRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:     "closed.depth",
		Width:     4,
		Height:    4,
		DepthOnly: true,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}
	invalidDepthTex := closedRT.DepthGPUTexture()
	_ = closedRT.Close()
	if invalidDepthTex.Valid() {
		t.Fatal("expected invalid depth texture after RenderTexture.Close")
	}

	var nilMat *render3d.CustomMaterial
	if err := nilMat.SetDepthTextureWithSampler("depth", invalidDepthTex, nil); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("nil CustomMaterial.SetDepthTextureWithSampler = %v, want ErrInvalidCustomMaterial", err)
	}

	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:    "review-regressions",
		Language: render3d.ShaderWGSL,
		Params: []render3d.ShaderParamDesc{
			{Name: "albedo", Kind: render3d.ParamTexture},
			{Name: "arr", Kind: render3d.ParamTexture2DArray},
			{Name: "depth_never", Kind: render3d.ParamDepthTexture, Compare: gpu.CompareNever},
		},
		Source: `
struct VSIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
struct VSOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}
@vertex fn vs_main(in: VSIn) -> VSOut {
	var out: VSOut;
	out.clip = vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	return out;
}
@fragment fn fs_main(in: VSOut) -> @location(0) vec4<f32> {
	let c = textureSampleLevel(albedo, albedo_sampler, in.uv, 0.0);
	let a = textureSampleLevel(arr, arr_sampler, in.uv, 0, 0.0);
	let cmp = textureSampleCompareLevel(depth_never, depth_never_sampler, in.uv, 0.5);
	return vec4<f32>(cmp, c.g * 0.5, a.b * 0.5, 1.0);
}
`,
	})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	defer func() { _ = mat.Close() }()

	if err := mat.SetDepthTextureWithSampler("missing", invalidDepthTex, nil); err == nil || !strings.Contains(err.Error(), "unknown parameter") {
		t.Fatalf("SetDepthTextureWithSampler unknown param = %v, want unknown parameter error", err)
	}
	if err := mat.SetDepthTextureWithSampler("albedo", invalidDepthTex, nil); err == nil || !strings.Contains(err.Error(), "cannot set as depth_texture") {
		t.Fatalf("SetDepthTextureWithSampler wrong kind = %v, want kind mismatch error", err)
	}

	// 2. PBRShaderHooks must reject non-2D and depth texture parameter kinds with *PBRHookError.
	for _, kind := range []render3d.ShaderParamKind{
		render3d.ParamTexture3D,
		render3d.ParamTexture2DArray,
		render3d.ParamTextureCube,
		render3d.ParamDepthTexture,
	} {
		err := (render3d.PBRShaderHooks{
			Params: []render3d.ShaderParamDesc{{Name: "p", Kind: kind}},
		}).Validate()
		var hookErr *render3d.PBRHookError
		if !errors.As(err, &hookErr) {
			t.Errorf("PBRShaderHooks.Validate(%s) = %v, want *PBRHookError", kind, err)
		}
	}

	// 3 & 8. Overflow-safe validation for Texture2DArrayDesc and Texture3DDesc.
	if err := (render3d.Texture2DArrayDesc{
		Width:       1,
		Height:      1,
		Layers:      math.MaxUint32,
		BytesPerRow: math.MaxUint32,
		Data:        make([]byte, 4),
	}).Validate(); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("Texture2DArrayDesc overflow Validate = %v, want ErrInvalidTexture", err)
	}
	if err := (render3d.Texture2DArrayDesc{
		Width:  65536,
		Height: 65536,
		Layers: math.MaxUint32,
		Format: gpu.FormatRGBA32Float,
		Data:   make([]byte, 16),
	}).Validate(); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("Texture2DArrayDesc huge dims overflow Validate = %v, want ErrInvalidTexture", err)
	}
	if err := (render3d.Texture3DDesc{
		Width:        1,
		Height:       1,
		Depth:        math.MaxUint32,
		BytesPerRow:  math.MaxUint32,
		RowsPerImage: math.MaxUint32,
		Data:         make([]byte, 4),
	}).Validate(); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("Texture3DDesc overflow Validate = %v, want ErrInvalidTexture", err)
	}

	// 4. DepthOnly RenderTexture must reject ReadPixels and ReadPixelsFloat32 cleanly.
	depthRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "depth.readback.reject",
		Width:       8,
		Height:      8,
		DepthOnly:   true,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture DepthOnly: %v", err)
	}
	defer func() { _ = depthRT.Close() }()

	if _, err := depthRT.ReadPixels(dev); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Fatalf("DepthOnly.ReadPixels = %v, want ErrInvalidRenderTexture", err)
	}
	if _, _, _, err := depthRT.ReadPixelsFloat32(dev); !errors.Is(err, render3d.ErrInvalidRenderTexture) {
		t.Fatalf("DepthOnly.ReadPixelsFloat32 = %v, want ErrInvalidRenderTexture", err)
	}

	// 5. CompareNever must emit sampler_comparison and require a comparison sampler.
	if !strings.Contains(mat.WGSL(), "var depth_never_sampler: sampler_comparison;") {
		t.Fatalf("CompareNever WGSL missing sampler_comparison:\n%s", mat.WGSL())
	}
	regSamp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerNearestClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler regular: %v", err)
	}
	defer func() { _ = regSamp.Close() }()
	neverSamp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerDepthCompare(gpu.CompareNever))
	if err != nil {
		t.Fatalf("NewGPUSampler CompareNever: %v", err)
	}
	defer func() { _ = neverSamp.Close() }()
	if err := mat.SetDepthTextureWithSampler("depth_never", depthRT.DepthGPUTexture(), regSamp); !errors.Is(err, render3d.ErrInvalidSampler) {
		t.Fatalf("CompareNever with regular sampler = %v, want ErrInvalidSampler", err)
	}
	if err := mat.SetDepthTextureWithSampler("depth_never", depthRT.DepthGPUTexture(), neverSamp); err != nil {
		t.Fatalf("CompareNever with comparison sampler: %v", err)
	}
	if err := mat.Sync(dev); err != nil {
		t.Fatalf("Sync with CompareNever: %v", err)
	}

	// 6. ViewportRenderer.recordPassBegin must record DepthOnly target with depth texture & empty ColorFormat.
	vpRenderer, err := render3d.NewViewportRenderer(nil, dev)
	if err != nil {
		t.Fatalf("NewViewportRenderer: %v", err)
	}
	defer func() { _ = vpRenderer.Close() }()
	fc := render3d.NewFrameCapture()
	vpRenderer.SetFrameCapture(fc)
	fc.Arm(render3d.FrameCaptureOptions{MaxThumbnailWidth: 8, MaxThumbnailHeight: 8})
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 3}, math3d.DegToRad(45), 1, 0.1, 100)
	enc := dev.BeginEncoder()
	if err := vpRenderer.RenderEncoder(dev, enc, render3d.SurfaceDesc{Width: 16, Height: 16}, []render3d.CameraView{{
		Name:   "depth-only-view",
		Camera: cam,
		Target: depthRT,
	}}, func(ctx render3d.ViewportContext) {}); err != nil {
		t.Fatalf("ViewportRenderer.RenderEncoder(DepthOnly): %v", err)
	}
	dev.Submit(enc.Finish())
	fc.FinishFrame(dev)
	captured := fc.Last()
	if captured == nil || len(captured.Passes) != 1 {
		t.Fatalf("captured passes = %v, want 1", captured)
	}
	p0 := captured.Passes[0]
	if p0.Target.ColorFormat != "" {
		t.Errorf("DepthOnly captured ColorFormat = %q, want empty", p0.Target.ColorFormat)
	}
	if p0.Target.DepthFormat != gpu.FormatDepth32Float.String() {
		t.Errorf("DepthOnly captured DepthFormat = %q, want %q", p0.Target.DepthFormat, gpu.FormatDepth32Float.String())
	}

	// 7. Reject depth/stencil textures in WrapGPUTexture2DArray, SetTexture, and ApplyMap.
	rawDepthArr, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "raw.depth.array",
		Dimension: gpu.Dim2DArray,
		Width:     4,
		Height:    4,
		Layers:    2,
		MipLevels: 1,
		Format:    gpu.FormatDepth32Float,
		Usage:     gpu.TextureSampled | gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture depth 2DArray: %v", err)
	}
	defer func() { _ = rawDepthArr.Close() }()
	if _, err := render3d.WrapGPUTexture2DArray(rawDepthArr); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("WrapGPUTexture2DArray(depth) = %v, want ErrInvalidTexture", err)
	}
	if err := mat.SetTexture("albedo", depthRT.DepthGPUTexture(), nil); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("SetTexture(depth) = %v, want ErrInvalidTexture", err)
	}
	if err := mat.ApplyMap(map[string]any{"albedo": depthRT.DepthGPUTexture()}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Fatalf("ApplyMap(ParamTexture <- depth) = %v, want ErrInvalidTexture", err)
	}

	// 9. Compressed 2D array upload with trailing bytes in data buffer slices tightly to tightSize.
	if dev.SupportsCompressedFormat(gpu.FormatBC1RGBAUnorm) {
		padded := make([]byte, 8+16) // 4x4 BC1 tight size is 8 bytes + 16 trailing bytes
		compArr, err := render3d.UploadTexture2DArray(nil, dev, render3d.Texture2DArrayDesc{
			Label:  "comp.bc1.padded",
			Width:  4,
			Height: 4,
			Layers: 1,
			Format: gpu.FormatBC1RGBAUnorm,
			LayerData: [][]byte{
				padded,
			},
		})
		if err != nil {
			t.Fatalf("UploadTexture2DArray(BC1 padded): %v", err)
		}
		_ = compArr.Close()
	}
}
