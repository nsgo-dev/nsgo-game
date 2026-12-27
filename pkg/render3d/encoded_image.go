package render3d

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"sync"
)

// EncodedImage is a picture that stays packed as the PNG, JPEG or WebP file it came from. A decoded picture takes up to a hundred times the memory of its file, and a texture needs it only for the moment of its upload.
//
// [UploadTexture], [Uploader] and the PixelBufferFromImage functions decode it for their own use and keep nothing. At decodes it once and keeps the pixels, for code that reads them one by one.
type EncodedImage struct {
	data []byte
	cfg  image.Config

	once sync.Once
	img  image.Image
}

// NewEncodedImage returns the picture in data, whose format must be registered with package image. It reads the header alone, so damage behind it shows as an error of Decode. The caller must not modify data afterwards.
func NewEncodedImage(data []byte) (*EncodedImage, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return &EncodedImage{data: data, cfg: cfg}, nil
}

// Decode decodes the picture anew and keeps no reference to it.
func (e *EncodedImage) Decode() (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(e.data))
	return img, err
}

// Bounds returns the size from the file's header.
func (e *EncodedImage) Bounds() image.Rectangle { return image.Rect(0, 0, e.cfg.Width, e.cfg.Height) }

// ColorModel returns the color model from the file's header.
func (e *EncodedImage) ColorModel() color.Model { return e.cfg.ColorModel }

// At returns the color of the pixel at (x, y), or transparent black when the picture is damaged.
func (e *EncodedImage) At(x, y int) color.Color {
	e.once.Do(func() { e.img, _ = e.Decode() })
	if e.img == nil {
		return color.NRGBA{}
	}
	return e.img.At(x, y)
}

// unpacked returns img, the decoded picture of an EncodedImage, or an error for a DroppedImage.
func unpacked(img image.Image) (image.Image, error) {
	if _, ok := img.(*DroppedImage); ok {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTexture, ErrImageDropped)
	}
	e, ok := img.(*EncodedImage)
	if !ok {
		return img, nil
	}
	dec, err := e.Decode()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTexture, err)
	}
	return dec, nil
}
