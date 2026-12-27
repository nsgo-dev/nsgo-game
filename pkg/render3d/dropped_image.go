package render3d

import (
	"errors"
	"image"
	"image/color"
)

// ErrImageDropped is returned for the upload of a [DroppedImage].
var ErrImageDropped = errors.New("render3d: the picture was dropped after its upload")

// DroppedImage stands in for a picture whose pixels were freed once the GPU had them. It has the size of the picture, every pixel reads as transparent black, and uploading it fails with [ErrImageDropped].
type DroppedImage struct {
	bounds image.Rectangle
	model  color.Model
}

// NewDroppedImage returns the stand-in for img, to which it keeps no reference.
func NewDroppedImage(img image.Image) *DroppedImage {
	return &DroppedImage{bounds: img.Bounds(), model: img.ColorModel()}
}

// Bounds returns the bounds of the dropped picture.
func (d *DroppedImage) Bounds() image.Rectangle { return d.bounds }

// ColorModel returns the color model of the dropped picture.
func (d *DroppedImage) ColorModel() color.Model { return d.model }

// At returns transparent black.
func (d *DroppedImage) At(int, int) color.Color { return color.NRGBA{} }
