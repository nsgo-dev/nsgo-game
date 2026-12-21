package render3d

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"io"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	tgaHeaderSize    = 18
	maxTGADimension  = 16384
	maxTGAPixels     = 64 * 1024 * 1024
	tgaInitialPixCap = 4096

	tgaTypeColorMapRaw   = 1
	tgaTypeTrueColorRaw  = 2
	tgaTypeGrayscaleRaw  = 3
	tgaTypeColorMapRLE   = 9
	tgaTypeTrueColorRLE  = 10
	tgaTypeGrayscaleRLE  = 11
	tgaDescriptorRight   = 0x10
	tgaDescriptorTopDown = 0x20
)

// DecodeTGABytes decodes a Truevision TGA image from data into a straight-alpha
// [*image.NRGBA]. It supports uncompressed and RLE-encoded color-mapped,
// true-color, and grayscale images (8, 15, 16, 24, and 32 bits per pixel) in
// any origin orientation. Malformed, truncated, or oversized inputs return an
// error wrapping [ErrInvalidTexture].
func DecodeTGABytes(data []byte) (*image.NRGBA, error) {
	return DecodeTGA(bytes.NewReader(data))
}

// DecodeTGA decodes a Truevision TGA image stream from r into a straight-alpha
// [*image.NRGBA]. It supports uncompressed and RLE-encoded color-mapped,
// true-color, and grayscale images (8, 15, 16, 24, and 32 bits per pixel) with
// bottom-left, top-left, bottom-right, or top-right origins. Malformed,
// truncated, or oversized streams fail safely without pre-allocating the full
// declared resolution, returning an error wrapping [ErrInvalidTexture].
func DecodeTGA(r io.Reader) (*image.NRGBA, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil TGA reader", ErrInvalidTexture)
	}
	br := bufio.NewReader(r)

	var hdr [tgaHeaderSize]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil {
		return nil, fmt.Errorf("%w: read TGA header: %w", ErrInvalidTexture, err)
	}

	idLen := int(hdr[0])
	colorMapType := hdr[1]
	imageType := hdr[2]
	cmFirst := int(binary.LittleEndian.Uint16(hdr[3:5]))
	cmLen := int(binary.LittleEndian.Uint16(hdr[5:7]))
	cmDepth := int(hdr[7])
	width := int(binary.LittleEndian.Uint16(hdr[12:14]))
	height := int(binary.LittleEndian.Uint16(hdr[14:16]))
	pixelDepth := int(hdr[16])
	descriptor := hdr[17]

	if width <= 0 || height <= 0 || width > maxTGADimension || height > maxTGADimension || int64(width)*int64(height) > maxTGAPixels {
		return nil, fmt.Errorf("%w: invalid TGA dimensions %dx%d", ErrInvalidTexture, width, height)
	}
	if colorMapType != 0 && colorMapType != 1 {
		return nil, fmt.Errorf("%w: unsupported TGA color map type %d", ErrInvalidTexture, colorMapType)
	}
	if descriptor&0xC0 != 0 {
		return nil, fmt.Errorf("%w: interleaved TGA storage (descriptor 0x%02x) is not supported", ErrInvalidTexture, descriptor)
	}

	var isRLE, isColorMap, isGray bool
	switch imageType {
	case tgaTypeColorMapRaw:
		isColorMap = true
	case tgaTypeColorMapRLE:
		isColorMap = true
		isRLE = true
	case tgaTypeTrueColorRaw:
	case tgaTypeTrueColorRLE:
		isRLE = true
	case tgaTypeGrayscaleRaw:
		isGray = true
	case tgaTypeGrayscaleRLE:
		isGray = true
		isRLE = true
	default:
		return nil, fmt.Errorf("%w: unsupported TGA image type %d", ErrInvalidTexture, imageType)
	}

	var bytesPerPixel int
	switch {
	case isColorMap:
		if colorMapType != 1 || cmLen == 0 {
			return nil, fmt.Errorf("%w: TGA color-mapped image missing color map", ErrInvalidTexture)
		}
		if pixelDepth != 8 && pixelDepth != 16 {
			return nil, fmt.Errorf("%w: unsupported TGA color-mapped pixel depth %d", ErrInvalidTexture, pixelDepth)
		}
		bytesPerPixel = pixelDepth / 8
	case isGray:
		if pixelDepth != 8 && pixelDepth != 16 {
			return nil, fmt.Errorf("%w: unsupported TGA grayscale pixel depth %d", ErrInvalidTexture, pixelDepth)
		}
		bytesPerPixel = pixelDepth / 8
	default:
		switch pixelDepth {
		case 15, 16:
			bytesPerPixel = 2
		case 24:
			bytesPerPixel = 3
		case 32:
			bytesPerPixel = 4
		default:
			return nil, fmt.Errorf("%w: unsupported TGA true-color pixel depth %d", ErrInvalidTexture, pixelDepth)
		}
	}

	var cmEntryBytes int
	if colorMapType == 1 && cmLen > 0 {
		switch cmDepth {
		case 15, 16:
			cmEntryBytes = 2
		case 24:
			cmEntryBytes = 3
		case 32:
			cmEntryBytes = 4
		default:
			return nil, fmt.Errorf("%w: unsupported TGA color map depth %d", ErrInvalidTexture, cmDepth)
		}
	}

	// Skip image ID field.
	if idLen > 0 {
		if _, err := io.CopyN(io.Discard, br, int64(idLen)); err != nil {
			return nil, fmt.Errorf("%w: truncated TGA image ID: %w", ErrInvalidTexture, err)
		}
	}

	// Read or skip color map.
	alphaBits := descriptor & 0x0F
	var palette [][4]uint8
	if colorMapType == 1 && cmLen > 0 {
		cmTotalBytes := cmLen * cmEntryBytes
		if isColorMap {
			rawCM := make([]byte, cmTotalBytes)
			if _, err := io.ReadFull(br, rawCM); err != nil {
				return nil, fmt.Errorf("%w: truncated TGA color map: %w", ErrInvalidTexture, err)
			}
			palette = make([][4]uint8, cmLen)
			for i := range cmLen {
				palette[i] = decodeTGATrueColor(rawCM[i*cmEntryBytes:(i+1)*cmEntryBytes], cmDepth, alphaBits)
			}
		} else {
			if _, err := io.CopyN(io.Discard, br, int64(cmTotalBytes)); err != nil {
				return nil, fmt.Errorf("%w: truncated TGA color map: %w", ErrInvalidTexture, err)
			}
		}
	}

	totalPixels := width * height
	minPayload := int64(totalPixels) * int64(bytesPerPixel)
	if isRLE {
		// Each RLE packet encodes at most 128 pixels and occupies at least 1 header byte + 1 pixel.
		minPackets := (int64(totalPixels) + 127) / 128
		minPayload = minPackets * int64(1+bytesPerPixel)
	}
	if rem, ok := remainingReaderBytes(r, br); ok && rem < minPayload {
		return nil, fmt.Errorf("%w: truncated TGA pixel data: need at least %d bytes for %dx%d image, have %d", ErrInvalidTexture, minPayload, width, height, rem)
	}

	decodePixel := func(raw []byte) ([4]uint8, error) {
		switch {
		case isColorMap:
			var idx int
			if bytesPerPixel == 1 {
				idx = int(raw[0])
			} else {
				idx = int(binary.LittleEndian.Uint16(raw))
			}
			entry := idx - cmFirst
			if entry < 0 || entry >= len(palette) {
				return [4]uint8{}, fmt.Errorf("%w: TGA color map index %d out of range [%d, %d)", ErrInvalidTexture, idx, cmFirst, cmFirst+len(palette))
			}
			return palette[entry], nil
		case isGray:
			if bytesPerPixel == 1 {
				v := raw[0]
				return [4]uint8{v, v, v, 255}, nil
			}
			if alphaBits == 0 {
				// 16-bit opaque grayscale (little-endian): use the high 8 bits and opaque alpha.
				v := raw[1]
				return [4]uint8{v, v, v, 255}, nil
			}
			v := raw[0]
			return [4]uint8{v, v, v, raw[1]}, nil
		default:
			return decodeTGATrueColor(raw, pixelDepth, alphaBits), nil
		}
	}

	rightToLeft := (descriptor & tgaDescriptorRight) != 0
	topDown := (descriptor & tgaDescriptorTopDown) != 0

	// Grow the output pixel slice incrementally so truncated streams cannot trigger
	// an upfront full-resolution allocation.
	initPix := min(totalPixels, max(width, tgaInitialPixCap))
	pix := make([]byte, 0, initPix*4)
	ensureRow := func(row int) {
		need := (row + 1) * width * 4
		if need > cap(pix) {
			newCapPix := max((row+1)*width, (cap(pix)/4)*2)
			newCapPix = min(newCapPix, totalPixels)
			next := make([]byte, len(pix), newCapPix*4)
			copy(next, pix)
			pix = next
		}
		if need > len(pix) {
			pix = pix[:need]
		}
	}

	writePixel := func(idx int, rgba [4]uint8) {
		row := idx / width
		col := idx % width
		if rightToLeft {
			col = width - 1 - col
		}
		off := (row*width + col) * 4
		pix[off+0] = rgba[0]
		pix[off+1] = rgba[1]
		pix[off+2] = rgba[2]
		pix[off+3] = rgba[3]
	}

	if !isRLE {
		rowBuf := make([]byte, width*bytesPerPixel)
		for row := range height {
			if _, err := io.ReadFull(br, rowBuf); err != nil {
				return nil, fmt.Errorf("%w: truncated TGA scanline %d: %w", ErrInvalidTexture, row, err)
			}
			ensureRow(row)
			baseIdx := row * width
			for col := range width {
				rgba, err := decodePixel(rowBuf[col*bytesPerPixel : (col+1)*bytesPerPixel])
				if err != nil {
					return nil, err
				}
				writePixel(baseIdx+col, rgba)
			}
		}
	} else {
		var rawPix [4]byte
		rawBuf := make([]byte, 128*bytesPerPixel)
		idx := 0
		for idx < totalPixels {
			pktHdr, err := br.ReadByte()
			if err != nil {
				return nil, fmt.Errorf("%w: truncated TGA RLE packet at pixel %d: %w", ErrInvalidTexture, idx, err)
			}
			count := int(pktHdr&0x7F) + 1
			if count > totalPixels-idx {
				return nil, fmt.Errorf("%w: TGA RLE packet of %d pixels overflows %dx%d image at pixel %d", ErrInvalidTexture, count, width, height, idx)
			}
			endRow := (idx + count - 1) / width
			if pktHdr&0x80 != 0 {
				if _, err := io.ReadFull(br, rawPix[:bytesPerPixel]); err != nil {
					return nil, fmt.Errorf("%w: truncated TGA RLE pixel at %d: %w", ErrInvalidTexture, idx, err)
				}
				rgba, err := decodePixel(rawPix[:bytesPerPixel])
				if err != nil {
					return nil, err
				}
				ensureRow(endRow)
				for range count {
					writePixel(idx, rgba)
					idx++
				}
			} else {
				needBytes := count * bytesPerPixel
				if _, err := io.ReadFull(br, rawBuf[:needBytes]); err != nil {
					return nil, fmt.Errorf("%w: truncated TGA RLE raw run at %d: %w", ErrInvalidTexture, idx, err)
				}
				ensureRow(endRow)
				for k := range count {
					rgba, err := decodePixel(rawBuf[k*bytesPerPixel : (k+1)*bytesPerPixel])
					if err != nil {
						return nil, err
					}
					writePixel(idx, rgba)
					idx++
				}
			}
		}
	}

	stride := width * 4
	if !topDown && height > 1 {
		tmp := make([]byte, stride)
		for y := range height / 2 {
			top := pix[y*stride : (y+1)*stride]
			bot := pix[(height-1-y)*stride : (height-y)*stride]
			copy(tmp, top)
			copy(top, bot)
			copy(bot, tmp)
		}
	}

	return &image.NRGBA{
		Pix:    pix,
		Stride: stride,
		Rect:   image.Rect(0, 0, width, height),
	}, nil
}

func decodeTGATrueColor(raw []byte, depth int, alphaBits uint8) [4]uint8 {
	switch depth {
	case 15, 16:
		v := binary.LittleEndian.Uint16(raw)
		b5 := uint8(v & 0x1F)
		g5 := uint8((v >> 5) & 0x1F)
		r5 := uint8((v >> 10) & 0x1F)
		r := (r5 << 3) | (r5 >> 2)
		g := (g5 << 3) | (g5 >> 2)
		b := (b5 << 3) | (b5 >> 2)
		a := uint8(255)
		if depth == 16 && alphaBits > 0 && (v&0x8000) == 0 {
			a = 0
		}
		return [4]uint8{r, g, b, a}
	case 24:
		return [4]uint8{raw[2], raw[1], raw[0], 255}
	default: // 32-bit BGRA
		// Preserve raw[3] even when alphaBits == 0: many legacy TGA exporters omit
		// the descriptor's attribute-bit count while still writing valid alpha bytes
		// (matching stb_image and Three.js TGALoader).
		return [4]uint8{raw[2], raw[1], raw[0], raw[3]}
	}
}

// LoadTGATexture decodes a TGA image from r and uploads it to dev as a 2D
// [*GPUTexture], scoped to cx. Invalid TGA data returns an error wrapping
// [ErrInvalidTexture] before any GPU resource is created.
func LoadTGATexture(cx *core.Scope, dev *gpu.Device, r io.Reader, opts TextureUpload) (*GPUTexture, error) {
	img, err := DecodeTGA(r)
	if err != nil {
		return nil, err
	}
	return UploadTexture(cx, dev, img, opts)
}

// LoadTGAFromBytes decodes a TGA image from data and uploads it to dev as a 2D
// [*GPUTexture], scoped to cx. Invalid TGA data returns an error wrapping
// [ErrInvalidTexture] before any GPU resource is created.
func LoadTGAFromBytes(cx *core.Scope, dev *gpu.Device, data []byte, opts TextureUpload) (*GPUTexture, error) {
	return LoadTGATexture(cx, dev, bytes.NewReader(data), opts)
}
