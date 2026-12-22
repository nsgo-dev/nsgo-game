package render3d_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// bc1Solid 返回一个 4x4 BC1 块：两个端点都是 c565，索引全为 0，整块解码为同一种颜色。
func bc1Solid(c565 uint16) []byte {
	return []byte{byte(c565), byte(c565 >> 8), byte(c565), byte(c565 >> 8), 0, 0, 0, 0}
}

func readArrayLayerPixel(t *testing.T, dev *gpu.Device, tex *gpu.Texture, layer uint32) [4]byte {
	t.Helper()
	var px [4]byte
	var rerr error
	done := false
	dev.ReadTexture(tex, gpu.TextureRegion{ArrayLayer: layer, Width: 4, Height: 4}, func(rgba []byte, err error) {
		done, rerr = true, err
		if err == nil && len(rgba) >= 4 {
			copy(px[:], rgba[:4])
		}
	})
	if !done {
		t.Fatal("ReadTexture did not complete synchronously on the software device")
	}
	if rerr != nil {
		t.Fatalf("ReadTexture: %v", rerr)
	}
	return px
}

// TestTexture2DArrayCompressedUploadsKeepTheirOwnBytes 在上传压缩的 2D 数组层之后立刻改写调用方的缓冲：WriteTexture 接管传入的字节，若直接把调用方的切片交出去，纹理就会变成改写后的内容。
func TestTexture2DArrayCompressedUploadsKeepTheirOwnBytes(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	defer sr.Close()
	dev := sr.Device()
	if !dev.SupportsCompressedFormat(gpu.FormatBC1RGBAUnorm) {
		t.Skip("software device does not support BC1")
	}

	white := bc1Solid(0xFFFF)
	arr, err := render3d.UploadTexture2DArray(nil, dev, render3d.Texture2DArrayDesc{
		Label:     "bc1.ownership",
		Width:     4,
		Height:    4,
		Layers:    2,
		Format:    gpu.FormatBC1RGBAUnorm,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureCopySrc,
		LayerData: [][]byte{white, bc1Solid(0xFFFF)},
	})
	if err != nil {
		t.Fatalf("UploadTexture2DArray: %v", err)
	}
	defer func() { _ = arr.Close() }()
	clear(white)
	if px := readArrayLayerPixel(t, dev, arr.Texture(), 0); px[0] < 200 {
		t.Fatalf("layer 0 after the caller cleared its buffer = %v, want white: the upload kept the caller's bytes", px)
	}

	update := bc1Solid(0xFFFF)
	if err := arr.UpdateLayer(dev, 1, 0, update); err != nil {
		t.Fatalf("UpdateLayer: %v", err)
	}
	clear(update)
	if px := readArrayLayerPixel(t, dev, arr.Texture(), 1); px[0] < 200 {
		t.Fatalf("layer 1 after the caller cleared its buffer = %v, want white: UpdateLayer kept the caller's bytes", px)
	}
}
