package render3d

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math"
	"strconv"
	"strings"
)

const (
	maxUltraHDRFileBytes      = 128 * 1024 * 1024
	maxUltraHDRXMPBytes       = 256 * 1024
	maxUltraHDRGainLog2Abs    = 32.0
	maxUltraHDROffsetAbs      = 1e6
	ultraHDRExpansionFloor    = 4 << 20
	ultraHDRMaxExpansionRatio = 512

	ultraHDRDefaultOffset = 1.0 / 64.0
	ultraHDRXMPPrefix     = "http://ns.adobe.com/xap/1.0/\x00"
	ultraHDRMPFPrefix     = "MPF\x00"
	ultraHDRISOPrefix     = "urn:iso:std:iso:ts:21496:-1\x00"
	ultraHDRXMPNamespace  = "http://ns.adobe.com/hdr-gain-map/1.0/"
)

// UltraHDRMetadata holds parsed gain-map reconstruction parameters from either
// Adobe/Google XMP (hdrgm:*) or ISO/TS 21496-1 APP2 binary metadata.
type UltraHDRMetadata struct {
	Version            string
	GainMapMin         [3]float64
	GainMapMax         [3]float64
	Gamma              [3]float64
	OffsetSDR          [3]float64
	OffsetHDR          [3]float64
	HDRCapacityMin     float64
	HDRCapacityMax     float64
	BaseRenditionIsHDR bool
	// isoBaseToAlt is true when GainMapMin/GainMapMax come from ISO/TS 21496-1
	// (always base->alternate direction). Adobe XMP hdrgm:* always encodes
	// GainMapMin/GainMapMax in the SDR->HDR direction, so when BaseRenditionIsHDR
	// is true the reconstruction applies a negative weight in [-1, 0].
	isoBaseToAlt bool
}

// Validate verifies that every gain-map parameter is finite and within safe
// bounds so reconstruction cannot divide by zero or overflow to Inf/NaN.
func (m UltraHDRMetadata) Validate() error {
	if m.Version != "" && m.Version != "1.0" && m.Version != "1" {
		return fmt.Errorf("%w: unsupported UltraHDR gain-map version %q", ErrInvalidCubemap, m.Version)
	}
	for ch := range 3 {
		if math.IsNaN(m.GainMapMin[ch]) || math.IsInf(m.GainMapMin[ch], 0) || math.Abs(m.GainMapMin[ch]) > maxUltraHDRGainLog2Abs {
			return fmt.Errorf("%w: invalid UltraHDR GainMapMin[%d] %v", ErrInvalidCubemap, ch, m.GainMapMin[ch])
		}
		if math.IsNaN(m.GainMapMax[ch]) || math.IsInf(m.GainMapMax[ch], 0) || math.Abs(m.GainMapMax[ch]) > maxUltraHDRGainLog2Abs {
			return fmt.Errorf("%w: invalid UltraHDR GainMapMax[%d] %v", ErrInvalidCubemap, ch, m.GainMapMax[ch])
		}
		if m.GainMapMax[ch] < m.GainMapMin[ch] {
			return fmt.Errorf("%w: UltraHDR GainMapMax[%d] (%g) < GainMapMin[%d] (%g)", ErrInvalidCubemap, ch, m.GainMapMax[ch], ch, m.GainMapMin[ch])
		}
		if math.IsNaN(m.Gamma[ch]) || math.IsInf(m.Gamma[ch], 0) || m.Gamma[ch] <= 0 || m.Gamma[ch] > 1024 {
			return fmt.Errorf("%w: invalid UltraHDR Gamma[%d] %v", ErrInvalidCubemap, ch, m.Gamma[ch])
		}
		if math.IsNaN(m.OffsetSDR[ch]) || math.IsInf(m.OffsetSDR[ch], 0) || m.OffsetSDR[ch] < 0 || m.OffsetSDR[ch] > maxUltraHDROffsetAbs {
			return fmt.Errorf("%w: invalid UltraHDR OffsetSDR[%d] %v", ErrInvalidCubemap, ch, m.OffsetSDR[ch])
		}
		if math.IsNaN(m.OffsetHDR[ch]) || math.IsInf(m.OffsetHDR[ch], 0) || m.OffsetHDR[ch] < 0 || m.OffsetHDR[ch] > maxUltraHDROffsetAbs {
			return fmt.Errorf("%w: invalid UltraHDR OffsetHDR[%d] %v", ErrInvalidCubemap, ch, m.OffsetHDR[ch])
		}
	}
	if math.IsNaN(m.HDRCapacityMin) || math.IsInf(m.HDRCapacityMin, 0) || m.HDRCapacityMin < 0 || m.HDRCapacityMin > maxUltraHDRGainLog2Abs {
		return fmt.Errorf("%w: invalid UltraHDR HDRCapacityMin %v", ErrInvalidCubemap, m.HDRCapacityMin)
	}
	if math.IsNaN(m.HDRCapacityMax) || math.IsInf(m.HDRCapacityMax, 0) || m.HDRCapacityMax < m.HDRCapacityMin || m.HDRCapacityMax > maxUltraHDRGainLog2Abs {
		return fmt.Errorf("%w: invalid UltraHDR HDRCapacityMax %v", ErrInvalidCubemap, m.HDRCapacityMax)
	}
	return nil
}

// UltraHDROptions configures [DecodeUltraHDRWithOptions] and [DecodeUltraHDRBytesWithOptions].
type UltraHDROptions struct {
	// DisplayHDRHeadroom is the target linear display headroom (peak luminance
	// divided by SDR white, e.g. 4.0 for 2 stops above SDR white). Zero (the
	// default) reconstructs the full encoded HDR dynamic range (weight = 1.0
	// for SDR-base images, 0.0 for HDR-base images).
	DisplayHDRHeadroom float64
}

// IsUltraHDR reports whether data appears to be an UltraHDR / ISO 21496-1
// GainMap JPEG carrying both a secondary gain-map JPEG and valid gain-map
// metadata, without decoding pixel data.
func IsUltraHDR(data []byte) bool {
	_, _, _, err := parseUltraHDRContainer(data)
	return err == nil
}

// DecodeUltraHDR decodes an UltraHDR / ISO 21496-1 GainMap JPEG from r into a
// linear floating-point [*HDRImage] reconstructing the full encoded HDR
// radiance for IBL and HDR rendering. Malformed, non-UltraHDR, or oversized
// streams return an error wrapping [ErrInvalidCubemap].
func DecodeUltraHDR(r io.Reader) (*HDRImage, error) {
	return DecodeUltraHDRWithOptions(r, UltraHDROptions{})
}

// DecodeUltraHDRBytes decodes an UltraHDR / ISO 21496-1 GainMap JPEG from data
// into a linear floating-point [*HDRImage].
func DecodeUltraHDRBytes(data []byte) (*HDRImage, error) {
	return DecodeUltraHDRBytesWithOptions(data, UltraHDROptions{})
}

// DecodeUltraHDRWithOptions decodes an UltraHDR / ISO 21496-1 GainMap JPEG from
// r into a linear floating-point [*HDRImage] using opts.
func DecodeUltraHDRWithOptions(r io.Reader, opts UltraHDROptions) (*HDRImage, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil UltraHDR reader", ErrInvalidCubemap)
	}
	data, err := io.ReadAll(io.LimitReader(r, maxUltraHDRFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read UltraHDR: %w", ErrInvalidCubemap, err)
	}
	if len(data) > maxUltraHDRFileBytes {
		return nil, fmt.Errorf("%w: UltraHDR file exceeds %d bytes", ErrInvalidCubemap, maxUltraHDRFileBytes)
	}
	return DecodeUltraHDRBytesWithOptions(data, opts)
}

// DecodeUltraHDRBytesWithOptions decodes an UltraHDR / ISO 21496-1 GainMap JPEG
// from data into a linear floating-point [*HDRImage] using opts.
func DecodeUltraHDRBytesWithOptions(data []byte, opts UltraHDROptions) (*HDRImage, error) {
	if len(data) > maxUltraHDRFileBytes {
		return nil, fmt.Errorf("%w: UltraHDR file exceeds %d bytes", ErrInvalidCubemap, maxUltraHDRFileBytes)
	}
	if math.IsNaN(opts.DisplayHDRHeadroom) || math.IsInf(opts.DisplayHDRHeadroom, 0) || opts.DisplayHDRHeadroom < 0 {
		return nil, fmt.Errorf("%w: invalid DisplayHDRHeadroom %v", ErrInvalidCubemap, opts.DisplayHDRHeadroom)
	}

	primaryBytes, gainMapBytes, meta, err := parseUltraHDRContainer(data)
	if err != nil {
		return nil, err
	}

	baseCfg, err := jpeg.DecodeConfig(bytes.NewReader(primaryBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: decode UltraHDR base JPEG header: %w", ErrInvalidCubemap, err)
	}
	if err := validateHDRDimensions(baseCfg.Width, baseCfg.Height); err != nil {
		return nil, err
	}
	gainCfg, err := jpeg.DecodeConfig(bytes.NewReader(gainMapBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: decode UltraHDR gain-map JPEG header: %w", ErrInvalidCubemap, err)
	}
	if err := validateHDRDimensions(gainCfg.Width, gainCfg.Height); err != nil {
		return nil, err
	}

	// Bound each JPEG's decoded footprint against its own encoded byte length so
	// trailing container padding or a large sibling stream cannot mask a JPEG bomb.
	baseEst := int64(baseCfg.Width) * int64(baseCfg.Height) * 16
	if baseEst > ultraHDRExpansionFloor && baseEst > int64(len(primaryBytes))*ultraHDRMaxExpansionRatio {
		return nil, fmt.Errorf("%w: UltraHDR base JPEG expansion ratio exceeds %dx (%d bytes estimated from %d bytes)", ErrInvalidCubemap, ultraHDRMaxExpansionRatio, baseEst, len(primaryBytes))
	}
	gainEst := int64(gainCfg.Width) * int64(gainCfg.Height) * 4
	if gainEst > ultraHDRExpansionFloor && gainEst > int64(len(gainMapBytes))*ultraHDRMaxExpansionRatio {
		return nil, fmt.Errorf("%w: UltraHDR gain-map JPEG expansion ratio exceeds %dx (%d bytes estimated from %d bytes)", ErrInvalidCubemap, ultraHDRMaxExpansionRatio, gainEst, len(gainMapBytes))
	}

	baseImg, err := jpeg.Decode(bytes.NewReader(primaryBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: decode UltraHDR base JPEG: %w", ErrInvalidCubemap, err)
	}
	gainImg, err := jpeg.Decode(bytes.NewReader(gainMapBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: decode UltraHDR gain-map JPEG: %w", ErrInvalidCubemap, err)
	}

	baseBounds := baseImg.Bounds()
	w, h := baseBounds.Dx(), baseBounds.Dy()
	gainBounds := gainImg.Bounds()
	gw, gh := gainBounds.Dx(), gainBounds.Dy()
	if w != baseCfg.Width || h != baseCfg.Height || gw != gainCfg.Width || gh != gainCfg.Height {
		return nil, fmt.Errorf("%w: UltraHDR decoded dimensions disagree with JPEG headers", ErrInvalidCubemap)
	}

	weight := computeUltraHDRWeight(meta, opts.DisplayHDRHeadroom)
	ensureSRGBLUTs()

	baseRGB := extractSRGBBytes(baseImg)
	gainRGB, gainIsGray := extractGainMapSamples(gainImg)

	out := make([][3]float32, w*h)
	sameRes := gw == w && gh == h
	offsetBase := meta.OffsetSDR
	offsetAlt := meta.OffsetHDR
	if meta.BaseRenditionIsHDR {
		offsetBase = meta.OffsetHDR
		offsetAlt = meta.OffsetSDR
	}
	invGamma := [3]float64{1.0 / meta.Gamma[0], 1.0 / meta.Gamma[1], 1.0 / meta.Gamma[2]}
	gammaIsOne := [3]bool{meta.Gamma[0] == 1.0, meta.Gamma[1] == 1.0, meta.Gamma[2] == 1.0}

	for y := range h {
		var gy0, gy1 int
		var ty float64
		if !sameRes {
			gy := (float64(y)+0.5)*float64(gh)/float64(h) - 0.5
			gy0 = int(math.Floor(gy))
			ty = gy - float64(gy0)
			gy1 = clampInt(gy0+1, 0, gh-1)
			gy0 = clampInt(gy0, 0, gh-1)
		}
		rowOff := y * w
		for x := range w {
			pIdx := rowOff + x
			bOff := pIdx * 3
			sdrLin := [3]float64{
				srgbToLinearLUT[baseRGB[bOff+0]],
				srgbToLinearLUT[baseRGB[bOff+1]],
				srgbToLinearLUT[baseRGB[bOff+2]],
			}
			var gv [3]float64
			if sameRes {
				if gainIsGray {
					v := float64(gainRGB[pIdx]) / 255.0
					gv = [3]float64{v, v, v}
				} else {
					gOff := pIdx * 3
					gv = [3]float64{
						float64(gainRGB[gOff+0]) / 255.0,
						float64(gainRGB[gOff+1]) / 255.0,
						float64(gainRGB[gOff+2]) / 255.0,
					}
				}
			} else {
				gx := (float64(x)+0.5)*float64(gw)/float64(w) - 0.5
				gx0 := int(math.Floor(gx))
				tx := gx - float64(gx0)
				gx1 := clampInt(gx0+1, 0, gw-1)
				gx0 = clampInt(gx0, 0, gw-1)
				w00 := (1 - tx) * (1 - ty)
				w10 := tx * (1 - ty)
				w01 := (1 - tx) * ty
				w11 := tx * ty
				i00 := gy0*gw + gx0
				i10 := gy0*gw + gx1
				i01 := gy1*gw + gx0
				i11 := gy1*gw + gx1
				if gainIsGray {
					v := (float64(gainRGB[i00])*w00 + float64(gainRGB[i10])*w10 + float64(gainRGB[i01])*w01 + float64(gainRGB[i11])*w11) / 255.0
					gv = [3]float64{v, v, v}
				} else {
					for ch := range 3 {
						gv[ch] = (float64(gainRGB[i00*3+ch])*w00 + float64(gainRGB[i10*3+ch])*w10 + float64(gainRGB[i01*3+ch])*w01 + float64(gainRGB[i11*3+ch])*w11) / 255.0
					}
				}
			}

			if weight == 0 {
				out[pIdx] = [3]float32{
					clampFiniteFloat32(sdrLin[0]),
					clampFiniteFloat32(sdrLin[1]),
					clampFiniteFloat32(sdrLin[2]),
				}
				continue
			}

			var res [3]float32
			for ch := range 3 {
				g := clamp64(gv[ch], 0, 1)
				var logRec float64
				if gammaIsOne[ch] {
					logRec = g
				} else if g > 0 {
					logRec = math.Pow(g, invGamma[ch])
				}
				logBoost := meta.GainMapMin[ch]*(1.0-logRec) + meta.GainMapMax[ch]*logRec
				lin := (sdrLin[ch]+offsetBase[ch])*math.Exp2(weight*logBoost) - offsetAlt[ch]
				res[ch] = clampFiniteFloat32(lin)
			}
			out[pIdx] = res
		}
	}

	return &HDRImage{
		Width:  w,
		Height: h,
		RGB:    out,
	}, nil
}

func computeUltraHDRWeight(meta UltraHDRMetadata, displayHeadroom float64) float64 {
	if meta.HDRCapacityMax <= meta.HDRCapacityMin {
		// Per ISO/TS 21496-1, when base and alternate headrooms are equal the gain map has zero weight.
		return 0.0
	}
	if displayHeadroom == 0 {
		if meta.BaseRenditionIsHDR {
			return 0.0
		}
		return 1.0
	}
	targetLog2 := math.Log2(displayHeadroom)
	if !meta.BaseRenditionIsHDR {
		return clamp64((targetLog2-meta.HDRCapacityMin)/(meta.HDRCapacityMax-meta.HDRCapacityMin), 0, 1)
	}
	// Base rendition is HDR (baseHeadroom = HDRCapacityMax, altHeadroom = HDRCapacityMin).
	// ISO/TS 21496-1 encodes GainMapMin/Max in base->alternate direction (so weight is in [0, 1]).
	// Adobe XMP hdrgm:* encodes GainMapMin/Max in SDR->HDR direction (so weight is in [-1, 0]).
	wToAlt := clamp64((meta.HDRCapacityMax-targetLog2)/(meta.HDRCapacityMax-meta.HDRCapacityMin), 0, 1)
	if meta.isoBaseToAlt {
		return wToAlt
	}
	return -wToAlt
}

func extractSRGBBytes(img image.Image) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]byte, w*h*3)
	switch src := img.(type) {
	case *image.YCbCr:
		for y := range h {
			for x := range w {
				yc := src.YCbCrAt(b.Min.X+x, b.Min.Y+y)
				r, g, bl := color.YCbCrToRGB(yc.Y, yc.Cb, yc.Cr)
				off := (y*w + x) * 3
				out[off+0] = r
				out[off+1] = g
				out[off+2] = bl
			}
		}
	case *image.Gray:
		for y := range h {
			sOff := src.PixOffset(b.Min.X, b.Min.Y+y)
			dOff := y * w * 3
			for x := range w {
				v := src.Pix[sOff+x]
				out[dOff+x*3+0] = v
				out[dOff+x*3+1] = v
				out[dOff+x*3+2] = v
			}
		}
	default:
		for y := range h {
			for x := range w {
				r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
				off := (y*w + x) * 3
				out[off+0] = uint8(r >> 8)
				out[off+1] = uint8(g >> 8)
				out[off+2] = uint8(bl >> 8)
			}
		}
	}
	return out
}

func extractGainMapSamples(img image.Image) ([]byte, bool) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if gray, ok := img.(*image.Gray); ok {
		out := make([]byte, w*h)
		for y := range h {
			sOff := gray.PixOffset(b.Min.X, b.Min.Y+y)
			copy(out[y*w:(y+1)*w], gray.Pix[sOff:sOff+w])
		}
		return out, true
	}
	return extractSRGBBytes(img), false
}

// --- JPEG container, MPF, ISO 21496-1, and XMP parsing ---

type jpegScanResult struct {
	endOffset int
	xmpBlocks [][]byte
	isoBlocks [][]byte
	mpfImages []mpfImageRange
}

type mpfImageRange struct {
	offset int
	size   int
}

func scanJPEGSegments(data []byte) (jpegScanResult, error) {
	var res jpegScanResult
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return res, fmt.Errorf("%w: missing JPEG SOI marker", ErrInvalidCubemap)
	}
	pos := 2
	for pos < len(data) {
		if data[pos] != 0xFF {
			return res, fmt.Errorf("%w: expected JPEG marker at offset %d", ErrInvalidCubemap, pos)
		}
		for pos < len(data) && data[pos] == 0xFF {
			pos++
		}
		if pos >= len(data) {
			return res, fmt.Errorf("%w: truncated JPEG marker", ErrInvalidCubemap)
		}
		marker := data[pos]
		pos++

		if marker == 0xD9 { // EOI
			res.endOffset = pos
			return res, nil
		}
		if marker == 0xD8 {
			return res, fmt.Errorf("%w: unexpected JPEG SOI marker inside stream", ErrInvalidCubemap)
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}

		if pos+2 > len(data) {
			return res, fmt.Errorf("%w: truncated JPEG segment 0xFF%02X length", ErrInvalidCubemap, marker)
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(data) {
			return res, fmt.Errorf("%w: invalid JPEG segment 0xFF%02X length %d", ErrInvalidCubemap, marker, segLen)
		}
		payloadStart := pos + 2
		payloadEnd := pos + segLen
		payload := data[payloadStart:payloadEnd]
		pos = payloadEnd

		switch marker {
		case 0xE1: // APP1
			if bytes.HasPrefix(payload, []byte(ultraHDRXMPPrefix)) {
				xmp := payload[len(ultraHDRXMPPrefix):]
				if len(xmp) <= maxUltraHDRXMPBytes {
					res.xmpBlocks = append(res.xmpBlocks, xmp)
				}
			}
		case 0xE2: // APP2
			if bytes.HasPrefix(payload, []byte(ultraHDRMPFPrefix)) {
				tiffStart := payloadStart + len(ultraHDRMPFPrefix)
				imgs, err := parseMPF(payload[len(ultraHDRMPFPrefix):], tiffStart, len(data))
				if err == nil {
					res.mpfImages = append(res.mpfImages, imgs...)
				}
			} else if bytes.HasPrefix(payload, []byte(ultraHDRISOPrefix)) {
				res.isoBlocks = append(res.isoBlocks, payload[len(ultraHDRISOPrefix):])
			}
		case 0xDA: // SOS — scan entropy-coded stream until next non-stuffed/non-RST marker.
			for pos < len(data) {
				ff := bytes.IndexByte(data[pos:], 0xFF)
				if ff < 0 {
					return res, fmt.Errorf("%w: truncated JPEG scan data before EOI", ErrInvalidCubemap)
				}
				pos += ff
				next := pos + 1
				for next < len(data) && data[next] == 0xFF {
					next++
				}
				if next >= len(data) {
					return res, fmt.Errorf("%w: truncated JPEG scan data before EOI", ErrInvalidCubemap)
				}
				b := data[next]
				if b == 0x00 || (b >= 0xD0 && b <= 0xD7) {
					pos = next + 1
					continue
				}
				// Reached a real marker at pos (with marker byte at next); loop will parse it.
				break
			}
		}
	}
	return res, fmt.Errorf("%w: JPEG missing EOI marker", ErrInvalidCubemap)
}

func parseMPF(tiff []byte, tiffFileStart, totalFileLen int) ([]mpfImageRange, error) {
	if len(tiff) < 8 {
		return nil, fmt.Errorf("truncated MPF TIFF header")
	}
	var bo binary.ByteOrder
	switch {
	case tiff[0] == 'I' && tiff[1] == 'I':
		bo = binary.LittleEndian
	case tiff[0] == 'M' && tiff[1] == 'M':
		bo = binary.BigEndian
	default:
		return nil, fmt.Errorf("invalid MPF TIFF byte order")
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return nil, fmt.Errorf("invalid MPF TIFF magic")
	}
	ifdOff := uint64(bo.Uint32(tiff[4:8]))
	if ifdOff+2 > uint64(len(tiff)) {
		return nil, fmt.Errorf("MPF IFD offset out of bounds")
	}
	entryCount := int(bo.Uint16(tiff[ifdOff : ifdOff+2]))
	if ifdOff+2+uint64(entryCount)*12 > uint64(len(tiff)) {
		return nil, fmt.Errorf("MPF IFD entries out of bounds")
	}

	var numImages uint32
	var mpEntryOff uint64
	var mpEntryCount uint64
	for i := range entryCount {
		off := ifdOff + 2 + uint64(i)*12
		tag := bo.Uint16(tiff[off : off+2])
		count := bo.Uint32(tiff[off+4 : off+8])
		valOrOff := bo.Uint32(tiff[off+8 : off+12])
		switch tag {
		case 0xB001: // NumberOfImages
			numImages = valOrOff
		case 0xB002: // MPEntry
			mpEntryCount = uint64(count)
			mpEntryOff = uint64(valOrOff)
		}
	}
	if mpEntryCount < 16 || mpEntryOff > uint64(len(tiff)) || mpEntryCount > uint64(len(tiff))-mpEntryOff {
		return nil, fmt.Errorf("MPF MPEntry out of bounds")
	}
	maxEntries := int(mpEntryCount / 16)
	if numImages > 0 && uint64(numImages) < uint64(maxEntries) {
		maxEntries = int(numImages)
	}
	if maxEntries > 64 {
		maxEntries = 64
	}
	var out []mpfImageRange
	for i := range maxEntries {
		eOff := mpEntryOff + uint64(i)*16
		imgSize := uint64(bo.Uint32(tiff[eOff+4 : eOff+8]))
		imgOff := uint64(bo.Uint32(tiff[eOff+8 : eOff+12]))
		if imgOff == 0 || imgSize == 0 {
			continue // primary image or empty entry
		}
		absStart := uint64(tiffFileStart) + imgOff
		if absStart > uint64(totalFileLen) || imgSize > uint64(totalFileLen)-absStart {
			continue
		}
		out = append(out, mpfImageRange{offset: int(absStart), size: int(imgSize)})
	}
	return out, nil
}

func parseUltraHDRContainer(data []byte) (primary, gainMap []byte, meta UltraHDRMetadata, err error) {
	primaryScan, err := scanJPEGSegments(data)
	if err != nil {
		return nil, nil, UltraHDRMetadata{}, err
	}
	primary = data[:primaryScan.endOffset]

	// Collect candidate secondary JPEGs in preference order:
	// 1) MPF secondary entries starting at or after primaryScan.endOffset,
	// 2) XMP Container:Directory GainMap item located sequentially from primaryScan.endOffset,
	// 3) post-EOI SOI scan (up to 8 embedded JPEGs after primaryScan.endOffset).
	var candidates [][]byte
	for _, r := range primaryScan.mpfImages {
		if r.offset < primaryScan.endOffset {
			continue
		}
		slice := data[r.offset : r.offset+r.size]
		if len(slice) >= 4 && slice[0] == 0xFF && slice[1] == 0xD8 {
			candidates = append(candidates, slice)
		}
	}
	if len(candidates) == 0 {
		for _, xmp := range primaryScan.xmpBlocks {
			if start, length, ok := parseXMPGainMapRange(xmp, primaryScan.endOffset, len(data)); ok {
				slice := data[start : start+length]
				if len(slice) >= 4 && slice[0] == 0xFF && slice[1] == 0xD8 {
					candidates = append(candidates, slice)
					break
				}
			}
		}
	}
	if len(candidates) == 0 && primaryScan.endOffset < len(data) {
		pos := primaryScan.endOffset
		for range 8 {
			if pos >= len(data) {
				break
			}
			idx := bytes.Index(data[pos:], []byte{0xFF, 0xD8})
			if idx < 0 {
				break
			}
			start := pos + idx
			cand := data[start:]
			candidates = append(candidates, cand)
			if sec, secErr := scanJPEGSegments(cand); secErr == nil && sec.endOffset > 0 {
				pos = start + sec.endOffset
			} else {
				pos = start + 2
			}
		}
	}
	if len(candidates) == 0 {
		return nil, nil, UltraHDRMetadata{}, fmt.Errorf("%w: UltraHDR JPEG missing secondary gain-map image", ErrInvalidCubemap)
	}

	// Primary metadata fallback (some encoders place full ISO 21496-1 or hdrgm XMP on primary).
	primaryMeta, primaryMetaOK := extractUltraHDRMetadata(primaryScan)

	var firstValidCandidate []byte
	for _, cand := range candidates {
		secScan, secErr := scanJPEGSegments(cand)
		if secErr != nil {
			continue
		}
		secSlice := cand[:secScan.endOffset]
		if firstValidCandidate == nil {
			firstValidCandidate = secSlice
		}
		if secMeta, ok := extractUltraHDRMetadata(secScan); ok {
			if err := secMeta.Validate(); err != nil {
				return nil, nil, UltraHDRMetadata{}, err
			}
			return primary, secSlice, secMeta, nil
		}
	}

	if firstValidCandidate != nil && primaryMetaOK {
		if err := primaryMeta.Validate(); err != nil {
			return nil, nil, UltraHDRMetadata{}, err
		}
		return primary, firstValidCandidate, primaryMeta, nil
	}

	return nil, nil, UltraHDRMetadata{}, fmt.Errorf("%w: UltraHDR JPEG missing gain-map metadata (XMP hdrgm or ISO 21496-1)", ErrInvalidCubemap)
}

func extractUltraHDRMetadata(scan jpegScanResult) (UltraHDRMetadata, bool) {
	// Prefer ISO/TS 21496-1 full binary metadata when present.
	for _, iso := range scan.isoBlocks {
		if meta, ok := parseISO21496Metadata(iso); ok {
			return meta, true
		}
	}
	// Fall back to Adobe/Google XMP hdrgm:* metadata.
	for _, xmp := range scan.xmpBlocks {
		if meta, ok := parseXMPGainMapMetadata(xmp); ok {
			return meta, true
		}
	}
	return UltraHDRMetadata{}, false
}

// parseISO21496Metadata parses an ISO/TS 21496-1 APP2 payload (after the NUL-terminated namespace).
// A 4-byte version-only payload (presence marker on the primary image) returns (zero, false).
func parseISO21496Metadata(b []byte) (UltraHDRMetadata, bool) {
	if len(b) < 4 {
		return UltraHDRMetadata{}, false
	}
	minVersion := binary.BigEndian.Uint16(b[0:2])
	if minVersion != 0 {
		return UltraHDRMetadata{}, false
	}
	if len(b) == 4 {
		return UltraHDRMetadata{}, false
	}
	// Minimum 1-channel payload: 4 (versions) + 1 (flags) + 16 (headrooms) + 40 (1 channel) = 61 bytes.
	if len(b) < 61 {
		return UltraHDRMetadata{}, false
	}
	flags := b[4]
	isMultiChannel := (flags & 0x80) != 0
	chCount := 1
	if isMultiChannel {
		chCount = 3
		if len(b) < 4+1+16+3*40 {
			return UltraHDRMetadata{}, false
		}
	}

	readURational := func(off int) (float64, bool) {
		num := binary.BigEndian.Uint32(b[off : off+4])
		den := binary.BigEndian.Uint32(b[off+4 : off+8])
		if den == 0 {
			return 0, false
		}
		return float64(num) / float64(den), true
	}
	readSRational := func(off int) (float64, bool) {
		num := int32(binary.BigEndian.Uint32(b[off : off+4]))
		den := binary.BigEndian.Uint32(b[off+4 : off+8])
		if den == 0 {
			return 0, false
		}
		return float64(num) / float64(den), true
	}

	baseHeadroom, ok := readURational(5)
	if !ok {
		return UltraHDRMetadata{}, false
	}
	altHeadroom, ok := readURational(13)
	if !ok {
		return UltraHDRMetadata{}, false
	}

	meta := UltraHDRMetadata{Version: "1.0", isoBaseToAlt: true}
	if baseHeadroom > altHeadroom {
		meta.BaseRenditionIsHDR = true
		meta.HDRCapacityMin = altHeadroom
		meta.HDRCapacityMax = baseHeadroom
	} else {
		meta.BaseRenditionIsHDR = false
		meta.HDRCapacityMin = baseHeadroom
		meta.HDRCapacityMax = altHeadroom
	}

	pos := 21
	for ch := range chCount {
		gMin, ok1 := readSRational(pos + 0)
		gMax, ok2 := readSRational(pos + 8)
		gamma, ok3 := readURational(pos + 16)
		baseOff, ok4 := readSRational(pos + 24)
		altOff, ok5 := readSRational(pos + 32)
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
			return UltraHDRMetadata{}, false
		}
		meta.GainMapMin[ch] = gMin
		meta.GainMapMax[ch] = gMax
		meta.Gamma[ch] = gamma
		if meta.BaseRenditionIsHDR {
			meta.OffsetHDR[ch] = baseOff
			meta.OffsetSDR[ch] = altOff
		} else {
			meta.OffsetSDR[ch] = baseOff
			meta.OffsetHDR[ch] = altOff
		}
		pos += 40
	}
	if chCount == 1 {
		for ch := 1; ch < 3; ch++ {
			meta.GainMapMin[ch] = meta.GainMapMin[0]
			meta.GainMapMax[ch] = meta.GainMapMax[0]
			meta.Gamma[ch] = meta.Gamma[0]
			meta.OffsetSDR[ch] = meta.OffsetSDR[0]
			meta.OffsetHDR[ch] = meta.OffsetHDR[0]
		}
	}
	return meta, true
}

func isHDRGMField(space, local string) bool {
	return space == ultraHDRXMPNamespace || space == "hdrgm"
}

func parseXMPFloat(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func parseXMPBool(s string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1":
		return true, true
	case "false", "0":
		return false, true
	default:
		return false, false
	}
}

func parseXMPGainMapMetadata(xmp []byte) (UltraHDRMetadata, bool) {
	xmp = bytes.TrimRight(xmp, "\x00")
	if len(xmp) == 0 || len(xmp) > maxUltraHDRXMPBytes {
		return UltraHDRMetadata{}, false
	}
	// Fast reject XMP packets that mention neither the hdrgm namespace nor prefix.
	if !bytes.Contains(xmp, []byte("hdrgm")) && !bytes.Contains(xmp, []byte(ultraHDRXMPNamespace)) {
		return UltraHDRMetadata{}, false
	}

	meta := UltraHDRMetadata{
		Gamma:     [3]float64{1, 1, 1},
		OffsetSDR: [3]float64{ultraHDRDefaultOffset, ultraHDRDefaultOffset, ultraHDRDefaultOffset},
		OffsetHDR: [3]float64{ultraHDRDefaultOffset, ultraHDRDefaultOffset, ultraHDRDefaultOffset},
	}
	var (
		hasGainMapMax     bool
		hasHDRCapacityMax bool
		hadError          bool
	)

	applyScalar := func(field, val string) {
		switch field {
		case "Version":
			meta.Version = strings.TrimSpace(val)
		case "GainMapMin":
			if f, ok := parseXMPFloat(val); ok {
				meta.GainMapMin = [3]float64{f, f, f}
			} else {
				hadError = true
			}
		case "GainMapMax":
			if f, ok := parseXMPFloat(val); ok {
				meta.GainMapMax = [3]float64{f, f, f}
				hasGainMapMax = true
			} else {
				hadError = true
			}
		case "Gamma":
			if f, ok := parseXMPFloat(val); ok {
				meta.Gamma = [3]float64{f, f, f}
			} else {
				hadError = true
			}
		case "OffsetSDR":
			if f, ok := parseXMPFloat(val); ok {
				meta.OffsetSDR = [3]float64{f, f, f}
			} else {
				hadError = true
			}
		case "OffsetHDR":
			if f, ok := parseXMPFloat(val); ok {
				meta.OffsetHDR = [3]float64{f, f, f}
			} else {
				hadError = true
			}
		case "HDRCapacityMin":
			if f, ok := parseXMPFloat(val); ok {
				meta.HDRCapacityMin = f
			} else {
				hadError = true
			}
		case "HDRCapacityMax":
			if f, ok := parseXMPFloat(val); ok {
				meta.HDRCapacityMax = f
				hasHDRCapacityMax = true
			} else {
				hadError = true
			}
		case "BaseRenditionIsHDR":
			if b, ok := parseXMPBool(val); ok {
				meta.BaseRenditionIsHDR = b
			} else {
				hadError = true
			}
		}
	}

	applySeq := func(field string, items []string) {
		if len(items) == 1 {
			applyScalar(field, items[0])
			return
		}
		if len(items) != 3 {
			hadError = true
			return
		}
		var vals [3]float64
		for i := range 3 {
			f, ok := parseXMPFloat(items[i])
			if !ok {
				hadError = true
				return
			}
			vals[i] = f
		}
		switch field {
		case "GainMapMin":
			meta.GainMapMin = vals
		case "GainMapMax":
			meta.GainMapMax = vals
			hasGainMapMax = true
		case "Gamma":
			meta.Gamma = vals
		case "OffsetSDR":
			meta.OffsetSDR = vals
		case "OffsetHDR":
			meta.OffsetHDR = vals
		}
	}

	dec := xml.NewDecoder(bytes.NewReader(xmp))
	dec.Strict = true
	dec.Entity = map[string]string{}

	var (
		activeField string
		activeDepth int
		depth       int
		inLI        bool
		liBuf       strings.Builder
		scalarBuf   strings.Builder
		seqItems    []string
	)

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return UltraHDRMetadata{}, false
		}
		switch t := tok.(type) {
		case xml.Directive:
			// Refuse DOCTYPE / ENTITY directives in untrusted XMP XML.
			return UltraHDRMetadata{}, false
		case xml.StartElement:
			depth++
			for _, attr := range t.Attr {
				if isHDRGMField(attr.Name.Space, attr.Name.Local) {
					applyScalar(attr.Name.Local, attr.Value)
				}
			}
			if activeField == "" && isHDRGMField(t.Name.Space, t.Name.Local) {
				activeField = t.Name.Local
				activeDepth = depth
				scalarBuf.Reset()
				seqItems = seqItems[:0]
			} else if activeField != "" && t.Name.Local == "li" {
				inLI = true
				liBuf.Reset()
			}
		case xml.CharData:
			if activeField != "" {
				if inLI {
					liBuf.Write(t)
				} else {
					scalarBuf.Write(t)
				}
			}
		case xml.EndElement:
			if inLI && t.Name.Local == "li" {
				if len(seqItems) >= 3 {
					hadError = true
				} else {
					seqItems = append(seqItems, strings.TrimSpace(liBuf.String()))
				}
				inLI = false
			}
			if activeField != "" && depth == activeDepth {
				if len(seqItems) > 0 {
					applySeq(activeField, seqItems)
				} else if s := strings.TrimSpace(scalarBuf.String()); s != "" {
					applyScalar(activeField, s)
				}
				activeField = ""
				activeDepth = 0
			}
			depth--
		}
	}

	if hadError || !hasGainMapMax {
		return UltraHDRMetadata{}, false
	}
	if !hasHDRCapacityMax {
		meta.HDRCapacityMax = max(meta.GainMapMax[0], max(meta.GainMapMax[1], meta.GainMapMax[2]))
	}
	return meta, true
}

type xmpContainerItem struct {
	semantic string
	length   int
	padding  int
}

// parseXMPGainMapRange parses Google Container:Directory items sequentially from
// primaryEnd, accounting for Item:Padding and any preceding or trailing items
// (such as MotionPhoto videos), and returns the GainMap [start, start+length) range.
func parseXMPGainMapRange(xmp []byte, primaryEnd, totalLen int) (start, length int, ok bool) {
	xmp = bytes.TrimRight(xmp, "\x00")
	if len(xmp) == 0 || len(xmp) > maxUltraHDRXMPBytes || !bytes.Contains(xmp, []byte("GainMap")) {
		return 0, 0, false
	}
	dec := xml.NewDecoder(bytes.NewReader(xmp))
	dec.Strict = true
	dec.Entity = map[string]string{}

	var (
		items    []xmpContainerItem
		inItem   bool
		cur      xmpContainerItem
		inField  string
		textBuf  strings.Builder
		badValue bool
	)

	parseNonNeg := func(s string) (int, bool) {
		v, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || v < 0 {
			return 0, false
		}
		return v, true
	}

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.Directive:
			return 0, 0, false
		case xml.StartElement:
			if t.Name.Local == "Item" {
				if len(items) >= 64 {
					return 0, 0, false
				}
				inItem = true
				cur = xmpContainerItem{}
				inField = ""
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "Semantic":
						cur.semantic = strings.TrimSpace(a.Value)
					case "Length":
						if v, valid := parseNonNeg(a.Value); valid {
							cur.length = v
						} else {
							badValue = true
						}
					case "Padding":
						if v, valid := parseNonNeg(a.Value); valid {
							cur.padding = v
						} else {
							badValue = true
						}
					}
				}
			} else if inItem {
				switch t.Name.Local {
				case "Semantic", "Length", "Padding":
					inField = t.Name.Local
					textBuf.Reset()
				}
			}
		case xml.CharData:
			if inField != "" {
				textBuf.Write(t)
			}
		case xml.EndElement:
			if inField != "" && t.Name.Local == inField {
				val := strings.TrimSpace(textBuf.String())
				switch inField {
				case "Semantic":
					cur.semantic = val
				case "Length":
					if v, valid := parseNonNeg(val); valid {
						cur.length = v
					} else {
						badValue = true
					}
				case "Padding":
					if v, valid := parseNonNeg(val); valid {
						cur.padding = v
					} else {
						badValue = true
					}
				}
				inField = ""
			}
			if inItem && t.Name.Local == "Item" {
				items = append(items, cur)
				inItem = false
			}
		}
	}
	if badValue || len(items) == 0 {
		return 0, 0, false
	}

	cursor := uint64(primaryEnd)
	uTotal := uint64(totalLen)
	for i, it := range items {
		if i == 0 || it.semantic == "Primary" {
			// Primary image occupies [0, primaryEnd); only its trailing Padding advances past primaryEnd.
			if uint64(it.padding) > uTotal-cursor {
				return 0, 0, false
			}
			cursor += uint64(it.padding)
			continue
		}
		if uint64(it.length) > uTotal-cursor {
			return 0, 0, false
		}
		if it.semantic == "GainMap" && it.length >= 4 {
			return int(cursor), it.length, true
		}
		cursor += uint64(it.length)
		if uint64(it.padding) > uTotal-cursor {
			return 0, 0, false
		}
		cursor += uint64(it.padding)
	}
	return 0, 0, false
}
