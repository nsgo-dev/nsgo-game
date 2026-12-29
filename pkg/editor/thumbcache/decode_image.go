package thumbcache

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"path"
	"sort"
	"strings"

	"github.com/klauspost/compress/zlib"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"
)

// decodeBoundedImage decodes a raster image, KTX2 texture, or Aseprite first frame
// after enforcing header dimension and pixel-count caps before full decompression.
func decodeBoundedImage(rel string, data []byte) (image.Image, error) {
	ext := strings.ToLower(path.Ext(rel))
	switch ext {
	case ".ktx2":
		h, levels, herr := ktx2.DecodeHeader(data)
		if herr != nil {
			return nil, fmt.Errorf("thumbcache: ktx2 header %q: %w", rel, herr)
		}
		if len(levels) == 0 || h.PixelWidth == 0 || h.PixelHeight == 0 {
			return nil, fmt.Errorf("thumbcache: invalid ktx2 dimensions in %q", rel)
		}
		if int64(h.PixelWidth)*int64(h.PixelHeight) > maxImagePixels {
			return nil, fmt.Errorf("thumbcache: ktx2 %q exceeds pixel limit", rel)
		}
		nrgba, derr := ktx2.DecodeRGBA(data, 0)
		if derr != nil {
			return nil, fmt.Errorf("thumbcache: decode ktx2 %q: %w", rel, derr)
		}
		return nrgba, nil
	case ".aseprite", ".ase":
		aseImg, aerr := decodeAsepriteFirstFrame(data)
		if aerr != nil {
			return nil, fmt.Errorf("thumbcache: decode aseprite %q: %w", rel, aerr)
		}
		return aseImg, nil
	case ".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp":
		cfg, _, cerr := image.DecodeConfig(bytes.NewReader(data))
		if cerr != nil {
			return nil, fmt.Errorf("thumbcache: decode config %q: %w", rel, cerr)
		}
		if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
			return nil, fmt.Errorf("thumbcache: image %q dimensions %dx%d out of bounds", rel, cfg.Width, cfg.Height)
		}
		decoded, _, derr := image.Decode(bytes.NewReader(data))
		if derr != nil {
			return nil, fmt.Errorf("thumbcache: decode image %q: %w", rel, derr)
		}
		return decoded, nil
	default:
		return nil, fmt.Errorf("thumbcache: unsupported image format %q", ext)
	}
}

// decodeImageThumbnail decodes a raster image, KTX2 texture, or Aseprite first frame
// into a bounded RGBA thumbnail of at most size x size pixels, returning the original
// source dimensions alongside the downsampled thumbnail.
func decodeImageThumbnail(rel string, data []byte, size int) (thumb *image.RGBA, srcW, srcH int, err error) {
	if size <= 0 {
		size = DefaultSize
	}
	img, err := decodeBoundedImage(rel, data)
	if err != nil {
		return nil, 0, 0, err
	}
	b := img.Bounds()
	srcW, srcH = b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 || int64(srcW)*int64(srcH) > maxImagePixels {
		return nil, 0, 0, fmt.Errorf("thumbcache: decoded image %q has invalid size %dx%d", rel, srcW, srcH)
	}
	return fitToThumbnailRGBA(img, b, size), srcW, srcH, nil
}

// fitToThumbnailRGBA converts img to *image.RGBA and scales it down to fit within maxDim x maxDim
// while preserving aspect ratio. Images already within maxDim are converted without blurring.
func fitToThumbnailRGBA(img image.Image, b image.Rectangle, maxDim int) *image.RGBA {
	if b.Dx() > maxDim || b.Dy() > maxDim {
		return downsampleThumbRGBA(img, b, maxDim)
	}
	if existing, ok := img.(*image.RGBA); ok && b.Min == (image.Point{}) {
		cp := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		copy(cp.Pix, existing.Pix)
		return cp
	}
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst
}

// downsampleThumbRGBA scales img down to fit within maxDim x maxDim while preserving aspect ratio,
// using fast area averaging on direct RGBA/NRGBA pixel slices when available.
func downsampleThumbRGBA(img image.Image, b image.Rectangle, maxDim int) *image.RGBA {
	sw, sh := b.Dx(), b.Dy()
	var dw, dh int
	if sw >= sh {
		dw = maxDim
		dh = max(1, (sh*maxDim+sw/2)/sw)
	} else {
		dh = maxDim
		dw = max(1, (sw*maxDim+sh/2)/sh)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	switch src := img.(type) {
	case *image.RGBA:
		for dy := range dh {
			sy0 := b.Min.Y + dy*sh/dh
			sy1 := b.Min.Y + (dy+1)*sh/dh
			if sy1 <= sy0 {
				sy1 = sy0 + 1
			}
			dstRow := dy * dst.Stride
			for dx := range dw {
				sx0 := b.Min.X + dx*sw/dw
				sx1 := b.Min.X + (dx+1)*sw/dw
				if sx1 <= sx0 {
					sx1 = sx0 + 1
				}
				var sr, sg, sb, sa, count uint32
				for sy := sy0; sy < sy1; sy++ {
					off := (sy-src.Rect.Min.Y)*src.Stride + (sx0-src.Rect.Min.X)*4
					for sx := sx0; sx < sx1; sx++ {
						sr += uint32(src.Pix[off])
						sg += uint32(src.Pix[off+1])
						sb += uint32(src.Pix[off+2])
						sa += uint32(src.Pix[off+3])
						off += 4
						count++
					}
				}
				doff := dstRow + dx*4
				dst.Pix[doff] = uint8(sr / count)
				dst.Pix[doff+1] = uint8(sg / count)
				dst.Pix[doff+2] = uint8(sb / count)
				dst.Pix[doff+3] = uint8(sa / count)
			}
		}
	case *image.NRGBA:
		for dy := range dh {
			sy0 := b.Min.Y + dy*sh/dh
			sy1 := b.Min.Y + (dy+1)*sh/dh
			if sy1 <= sy0 {
				sy1 = sy0 + 1
			}
			dstRow := dy * dst.Stride
			for dx := range dw {
				sx0 := b.Min.X + dx*sw/dw
				sx1 := b.Min.X + (dx+1)*sw/dw
				if sx1 <= sx0 {
					sx1 = sx0 + 1
				}
				var sr, sg, sb, sa, count uint32
				for sy := sy0; sy < sy1; sy++ {
					off := (sy-src.Rect.Min.Y)*src.Stride + (sx0-src.Rect.Min.X)*4
					for sx := sx0; sx < sx1; sx++ {
						a := uint32(src.Pix[off+3])
						sr += (uint32(src.Pix[off])*a + 127) / 255
						sg += (uint32(src.Pix[off+1])*a + 127) / 255
						sb += (uint32(src.Pix[off+2])*a + 127) / 255
						sa += a
						off += 4
						count++
					}
				}
				doff := dstRow + dx*4
				dst.Pix[doff] = uint8(sr / count)
				dst.Pix[doff+1] = uint8(sg / count)
				dst.Pix[doff+2] = uint8(sb / count)
				dst.Pix[doff+3] = uint8(sa / count)
			}
		}
	default:
		for dy := range dh {
			sy := b.Min.Y + (dy*sh+sh/2)/dh
			if sy >= b.Max.Y {
				sy = b.Max.Y - 1
			}
			dstRow := dy * dst.Stride
			for dx := range dw {
				sx := b.Min.X + (dx*sw+sw/2)/dw
				if sx >= b.Max.X {
					sx = b.Max.X - 1
				}
				r, g, bl, a := img.At(sx, sy).RGBA()
				doff := dstRow + dx*4
				dst.Pix[doff] = uint8(r >> 8)
				dst.Pix[doff+1] = uint8(g >> 8)
				dst.Pix[doff+2] = uint8(bl >> 8)
				dst.Pix[doff+3] = uint8(a >> 8)
			}
		}
	}
	return dst
}

// decodeAsepriteFirstFrame decodes the first frame of a binary .aseprite/.ase file
// (specification: https://github.com/aseprite/aseprite/blob/main/docs/ase-file-specs.md).
// Supports 32bpp RGBA, 16bpp Grayscale, and 8bpp Indexed sprites with raw (type 0)
// and zlib-compressed (type 2) cels, layer visibility, and opacity compositing.
func decodeAsepriteFirstFrame(data []byte) (*image.RGBA, error) {
	if len(data) < 128+16 {
		return nil, errors.New("aseprite file too short")
	}
	magic := binary.LittleEndian.Uint16(data[4:6])
	if magic != 0xA5E0 {
		return nil, fmt.Errorf("invalid aseprite header magic 0x%04x", magic)
	}
	frames := binary.LittleEndian.Uint16(data[6:8])
	width := int(binary.LittleEndian.Uint16(data[8:10]))
	height := int(binary.LittleEndian.Uint16(data[10:12]))
	colorDepth := binary.LittleEndian.Uint16(data[12:14])
	transparentIdx := data[28]

	if frames == 0 || width <= 0 || height <= 0 {
		return nil, fmt.Errorf("invalid aseprite dimensions %dx%d (%d frames)", width, height, frames)
	}
	if int64(width)*int64(height) > maxImagePixels {
		return nil, fmt.Errorf("aseprite dimensions %dx%d exceed pixel limit", width, height)
	}
	var bytesPerPixel int
	switch colorDepth {
	case 32:
		bytesPerPixel = 4
	case 16:
		bytesPerPixel = 2
	case 8:
		bytesPerPixel = 1
	default:
		return nil, fmt.Errorf("unsupported aseprite color depth %d", colorDepth)
	}

	// Read frame 0 header (16 bytes starting at offset 128).
	frameOff := 128
	frameBytes := int(binary.LittleEndian.Uint32(data[frameOff : frameOff+4]))
	frameMagic := binary.LittleEndian.Uint16(data[frameOff+4 : frameOff+6])
	if frameMagic != 0xF1FA {
		return nil, fmt.Errorf("invalid aseprite frame magic 0x%04x", frameMagic)
	}
	oldChunks := binary.LittleEndian.Uint16(data[frameOff+6 : frameOff+8])
	newChunks := binary.LittleEndian.Uint32(data[frameOff+12 : frameOff+16])
	chunkCount := uint32(oldChunks)
	if newChunks != 0 {
		chunkCount = newChunks
	}
	frameEnd := frameOff + frameBytes
	if frameBytes < 16 || frameEnd > len(data) {
		frameEnd = len(data)
	}

	type aseLayer struct {
		visible bool
		isGroup bool
		opacity uint8
	}
	type aseCel struct {
		layerIndex int
		x, y       int
		zIndex     int
		opacity    uint8
		w, h       int
		pixels     []byte
	}

	var layers []aseLayer
	var cels []aseCel
	var totalCelBytes int64
	palette := make([]color.NRGBA, 256)
	for i := range palette {
		palette[i] = color.NRGBA{R: uint8(i), G: uint8(i), B: uint8(i), A: 255}
	}

	pos := frameOff + 16
	for ci := uint32(0); ci < chunkCount && pos+6 <= frameEnd; ci++ {
		cSize := int(binary.LittleEndian.Uint32(data[pos : pos+4]))
		cType := binary.LittleEndian.Uint16(data[pos+4 : pos+6])
		if cSize < 6 || pos+cSize > frameEnd {
			return nil, errors.New("truncated aseprite chunk")
		}
		chunk := data[pos+6 : pos+cSize]
		pos += cSize

		switch cType {
		case 0x2004: // Layer chunk
			if len(chunk) >= 16 {
				flags := binary.LittleEndian.Uint16(chunk[0:2])
				lType := binary.LittleEndian.Uint16(chunk[2:4])
				opacity := chunk[12]
				layers = append(layers, aseLayer{
					visible: flags&1 != 0,
					isGroup: lType == 1,
					opacity: opacity,
				})
			}
		case 0x2019: // New palette chunk
			if len(chunk) >= 20 {
				palSize := int(binary.LittleEndian.Uint32(chunk[0:4]))
				first := int(binary.LittleEndian.Uint32(chunk[4:8]))
				last := int(binary.LittleEndian.Uint32(chunk[8:12]))
				if palSize > len(palette) && palSize <= 65536 {
					grown := make([]color.NRGBA, palSize)
					copy(grown, palette)
					palette = grown
				}
				p := 20
				for idx := first; idx <= last && p+6 <= len(chunk); idx++ {
					entryFlags := binary.LittleEndian.Uint16(chunk[p : p+2])
					r, g, b, a := chunk[p+2], chunk[p+3], chunk[p+4], chunk[p+5]
					p += 6
					if entryFlags&1 != 0 {
						if p+2 > len(chunk) {
							break
						}
						nameLen := int(binary.LittleEndian.Uint16(chunk[p : p+2]))
						p += 2 + nameLen
					}
					if idx >= 0 && idx < len(palette) {
						palette[idx] = color.NRGBA{R: r, G: g, B: b, A: a}
					}
				}
			}
		case 0x0004, 0x0011: // Legacy 256-color palette chunk
			if len(chunk) >= 2 {
				packets := int(binary.LittleEndian.Uint16(chunk[0:2]))
				p := 2
				idx := 0
				for range packets {
					if p+2 > len(chunk) {
						break
					}
					skip := int(chunk[p])
					count := int(chunk[p+1])
					p += 2
					idx += skip
					if count == 0 {
						count = 256
					}
					for range count {
						if p+3 > len(chunk) {
							break
						}
						r, g, b := chunk[p], chunk[p+1], chunk[p+2]
						if cType == 0x0011 {
							r = uint8(min(255, int(r)*255/63))
							g = uint8(min(255, int(g)*255/63))
							b = uint8(min(255, int(b)*255/63))
						}
						p += 3
						if idx >= 0 && idx < len(palette) {
							palette[idx] = color.NRGBA{R: r, G: g, B: b, A: 255}
						}
						idx++
					}
				}
			}
		case 0x2005: // Cel chunk
			if len(chunk) < 16 {
				continue
			}
			layerIdx := int(binary.LittleEndian.Uint16(chunk[0:2]))
			cx := int(int16(binary.LittleEndian.Uint16(chunk[2:4])))
			cy := int(int16(binary.LittleEndian.Uint16(chunk[4:6])))
			celOpacity := chunk[6]
			celType := binary.LittleEndian.Uint16(chunk[7:9])
			zIndex := int(int16(binary.LittleEndian.Uint16(chunk[9:11])))
			payload := chunk[16:]

			switch celType {
			case 0, 2: // Raw or compressed image cel
				if len(cels) >= maxAsepriteCels {
					return nil, fmt.Errorf("aseprite frame exceeds cel limit (%d)", maxAsepriteCels)
				}
				if len(payload) < 4 {
					continue
				}
				cw := int(binary.LittleEndian.Uint16(payload[0:2]))
				ch := int(binary.LittleEndian.Uint16(payload[2:4]))
				if cw <= 0 || ch <= 0 || int64(cw)*int64(ch) > maxImagePixels {
					return nil, fmt.Errorf("invalid aseprite cel dimensions %dx%d", cw, ch)
				}
				wantBytes := int64(cw) * int64(ch) * int64(bytesPerPixel)
				if wantBytes > maxAsepriteRawBytes || totalCelBytes+wantBytes > maxAsepriteRawBytes {
					return nil, errors.New("aseprite cels exceed cumulative decoded byte limit")
				}
				totalCelBytes += wantBytes
				var raw []byte
				if celType == 0 {
					if int64(len(payload)-4) < wantBytes {
						return nil, errors.New("truncated raw aseprite cel")
					}
					raw = payload[4 : 4+wantBytes]
				} else {
					zr, zerr := zlib.NewReader(bytes.NewReader(payload[4:]))
					if zerr != nil {
						return nil, fmt.Errorf("aseprite zlib header: %w", zerr)
					}
					raw, zerr = io.ReadAll(io.LimitReader(zr, wantBytes+1))
					_ = zr.Close()
					if zerr != nil {
						return nil, fmt.Errorf("aseprite zlib data: %w", zerr)
					}
					if int64(len(raw)) < wantBytes {
						return nil, errors.New("truncated compressed aseprite cel")
					}
				}
				cels = append(cels, aseCel{
					layerIndex: layerIdx,
					x:          cx,
					y:          cy,
					zIndex:     zIndex,
					opacity:    celOpacity,
					w:          cw,
					h:          ch,
					pixels:     raw[:wantBytes],
				})
			}
		}
	}

	sort.SliceStable(cels, func(i, j int) bool {
		oi := cels[i].layerIndex + cels[i].zIndex
		oj := cels[j].layerIndex + cels[j].zIndex
		if oi != oj {
			return oi < oj
		}
		return cels[i].zIndex < cels[j].zIndex
	})

	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	for _, cel := range cels {
		layerOp := uint32(255)
		if cel.layerIndex >= 0 && cel.layerIndex < len(layers) {
			l := layers[cel.layerIndex]
			if !l.visible || l.isGroup {
				continue
			}
			if l.opacity > 0 {
				layerOp = uint32(l.opacity)
			}
		}
		effOp := (uint32(cel.opacity) * layerOp) / 255
		if effOp == 0 {
			continue
		}
		for py := range cel.h {
			dy := cel.y + py
			if dy < 0 || dy >= height {
				continue
			}
			for px := range cel.w {
				dx := cel.x + px
				if dx < 0 || dx >= width {
					continue
				}
				var sr, sg, sb, sa uint32
				off := (py*cel.w + px) * bytesPerPixel
				switch colorDepth {
				case 32:
					sr = uint32(cel.pixels[off])
					sg = uint32(cel.pixels[off+1])
					sb = uint32(cel.pixels[off+2])
					sa = uint32(cel.pixels[off+3])
				case 16:
					v := uint32(cel.pixels[off])
					sr, sg, sb = v, v, v
					sa = uint32(cel.pixels[off+1])
				case 8:
					idx := cel.pixels[off]
					if idx == transparentIdx {
						continue
					}
					if int(idx) < len(palette) {
						c := palette[idx]
						sr, sg, sb, sa = uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
					}
				}
				sa = (sa * effOp) / 255
				if sa == 0 {
					continue
				}
				// Composite premultiplied source-over onto RGBA canvas.
				pr := (sr*sa + 127) / 255
				pg := (sg*sa + 127) / 255
				pb := (sb*sa + 127) / 255
				invA := 255 - sa
				doff := dy*canvas.Stride + dx*4
				canvas.Pix[doff] = uint8(min(255, pr+(uint32(canvas.Pix[doff])*invA+127)/255))
				canvas.Pix[doff+1] = uint8(min(255, pg+(uint32(canvas.Pix[doff+1])*invA+127)/255))
				canvas.Pix[doff+2] = uint8(min(255, pb+(uint32(canvas.Pix[doff+2])*invA+127)/255))
				canvas.Pix[doff+3] = uint8(min(255, sa+(uint32(canvas.Pix[doff+3])*invA+127)/255))
			}
		}
	}
	return canvas, nil
}
