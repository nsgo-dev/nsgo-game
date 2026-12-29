package render3d

import (
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"sync"
)

// bytePeeker implements io.Reader, io.ByteReader, and image's Peek(int) interface
// directly over an immutable byte slice so image.DecodeConfig and image.Decode
// never wrap it in a 4 KiB bufio.Reader.
type bytePeeker struct {
	b []byte
	i int
}

func (r *bytePeeker) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

func (r *bytePeeker) ReadByte() (byte, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	c := r.b[r.i]
	r.i++
	return c, nil
}

func (r *bytePeeker) Peek(n int) ([]byte, error) {
	avail := r.b[r.i:]
	if len(avail) < n {
		return avail, io.EOF
	}
	return avail[:n], nil
}

// EncodedImage is a picture that stays packed as the PNG, JPEG or WebP file it came from. A decoded picture takes up to a hundred times the memory of its file, and a texture needs it only for the moment of its upload.
//
// [UploadTexture], [Uploader] and the PixelBufferFromImage functions decode it for their own use and keep nothing. At decodes it once and keeps the pixels, for code that reads them one by one.
type EncodedImage struct {
	data   []byte
	cfg    image.Config
	format string

	once sync.Once
	img  image.Image
}

// NewEncodedImage returns the picture in data, whose format must be registered with package image. It reads the header alone, so damage behind it shows as an error of Decode. The caller must not modify data afterwards.
func NewEncodedImage(data []byte) (*EncodedImage, error) {
	r := bytePeeker{b: data}
	cfg, format, err := image.DecodeConfig(&r)
	if err != nil {
		return nil, err
	}
	return &EncodedImage{data: data, cfg: cfg, format: format}, nil
}

// Decode decodes the picture anew and keeps no reference to it.
func (e *EncodedImage) Decode() (image.Image, error) {
	r := bytePeeker{b: e.data}
	switch e.format {
	case "jpeg":
		return jpeg.Decode(&r)
	case "png":
		return png.Decode(&r)
	default:
		img, _, err := image.Decode(&r)
		return img, err
	}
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
	dec, _, err := unpackedOwned(img)
	return dec, err
}

// unpackedOwned returns img (with owned == false), or the freshly decoded, unshared picture of an EncodedImage (with owned == true), or an error for a DroppedImage.
func unpackedOwned(img image.Image) (image.Image, bool, error) {
	if _, ok := img.(*DroppedImage); ok {
		return nil, false, fmt.Errorf("%w: %w", ErrInvalidTexture, ErrImageDropped)
	}
	e, ok := img.(*EncodedImage)
	if !ok {
		return img, false, nil
	}
	dec, err := e.Decode()
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrInvalidTexture, err)
	}
	return dec, true, nil
}
