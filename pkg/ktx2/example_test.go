package ktx2_test

import (
	"fmt"
	"image"
	"image/color"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
)

// Encode writes an image as a KTX2 texture, optionally block-compressed and with a full mipmap chain; DecodeHeader and DecodeRGBA read it back.
func ExampleEncode() {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 8))
	for y := range 8 {
		for x := range 16 {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 16), G: uint8(y * 32), A: 255})
		}
	}
	data, err := ktx2.Encode(img, ktx2.Options{Format: ktx2.FormatRGBA8, Mipmaps: true})
	if err != nil {
		fmt.Println(err)
		return
	}
	h, levels, err := ktx2.DecodeHeader(data)
	fmt.Println(err, h.PixelWidth, h.PixelHeight, h.LevelCount, len(levels))
	back, _ := ktx2.DecodeRGBA(data, 0)
	fmt.Println(back.NRGBAAt(3, 2), ktx2.Validate(data))
	// Output:
	// <nil> 16 8 5 5
	// {48 64 0 255} <nil>
}

// EncodeLevels writes a mip chain the caller computed, here a level 1 tinted apart from level 0, instead of the box-filtered chain Encode builds with Options.Mipmaps.
func ExampleEncodeLevels() {
	base := image.NewNRGBA(image.Rect(0, 0, 8, 4))
	half := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	for i := 0; i < len(base.Pix); i += 4 {
		copy(base.Pix[i:], []uint8{200, 200, 200, 255})
	}
	for i := 0; i < len(half.Pix); i += 4 {
		copy(half.Pix[i:], []uint8{40, 90, 160, 255})
	}
	data, err := ktx2.EncodeLevels([]image.Image{base, half}, ktx2.Options{Format: ktx2.FormatRGBA8})
	if err != nil {
		fmt.Println(err)
		return
	}
	level1, _ := ktx2.DecodeRGBA(data, 1)
	fmt.Println(level1.Bounds().Size(), level1.NRGBAAt(0, 0))
	_, err = ktx2.EncodeLevels([]image.Image{base, base}, ktx2.Options{})
	fmt.Println(err)
	// Output:
	// (4,2) {40 90 160 255}
	// ktx2: level 1 is 8x4, want 4x2 for a 8x4 base level
}

// MipLevelCount and MipDimensions give the size of each level in a mipmap chain.
func ExampleMipDimensions() {
	n := ktx2.MipLevelCount(64, 16)
	for level := range n {
		w, h := ktx2.MipDimensions(64, 16, level)
		fmt.Print(w, "x", h, " ")
	}
	fmt.Println()
	// Output:
	// 64x16 32x8 16x4 8x2 4x1 2x1 1x1
}
