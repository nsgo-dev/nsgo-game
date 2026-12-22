package ktx2

import (
	"image"
	"math"
)

// --- BC4 / BC5 (one and two BC3-alpha-style channels) ---

func encodeBC4(img *image.NRGBA) []byte {
	return encodeChannelBlocks(img, 1, encodeBC4Block)
}

func encodeBC5(img *image.NRGBA) []byte {
	return encodeChannelBlocks(img, 2, encodeBC4Block)
}

func decodeBC4(raw []byte, width, height int) *image.NRGBA {
	return decodeChannelBlocks(raw, width, height, 1, decodeBC4Block)
}

func decodeBC5(raw []byte, width, height int) *image.NRGBA {
	return decodeChannelBlocks(raw, width, height, 2, decodeBC4Block)
}

// --- EAC R11 / RG11 (one and two 11-bit EAC channels) ---

func encodeEACR11(img *image.NRGBA) []byte {
	return encodeChannelBlocks(img, 1, encodeEACR11Block)
}

func encodeEACRG11(img *image.NRGBA) []byte {
	return encodeChannelBlocks(img, 2, encodeEACR11Block)
}

func decodeEACR11(raw []byte, width, height int) *image.NRGBA {
	return decodeChannelBlocks(raw, width, height, 1, decodeEACR11Block)
}

func decodeEACRG11(raw []byte, width, height int) *image.NRGBA {
	return decodeChannelBlocks(raw, width, height, 2, decodeEACR11Block)
}

// encodeChannelBlocks encodes the first channels (red, then green) of img as consecutive 8-byte single-channel blocks per 4x4 block, the layout of BC4, BC5, EAC R11 and EAC RG11.
func encodeChannelBlocks(img *image.NRGBA, channels int, encodeBlock func(dst []byte, pix *[16][4]uint8, ch int)) []byte {
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	bw := (w + 3) / 4
	bh := (h + 3) / 4
	blockBytes := 8 * channels
	out := make([]byte, bw*bh*blockBytes)
	for by := range bh {
		for bx := range bw {
			pix := gatherBlock4x4(img, bx, by)
			off := (by*bw + bx) * blockBytes
			for ch := range channels {
				encodeBlock(out[off+8*ch:off+8*ch+8], &pix, ch)
			}
		}
	}
	return out
}

// decodeChannelBlocks decodes blocks encodeChannelBlocks wrote into an opaque image whose colour channels past the encoded ones are 0 (green and blue after red alone, blue after red and green), as a GPU samples a one- or two-channel texture.
func decodeChannelBlocks(raw []byte, width, height, channels int, decodeBlock func(src []byte, dst *image.NRGBA, x0, y0, w, h, ch int)) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := 3; i < len(dst.Pix); i += 4 {
		dst.Pix[i] = 255
	}
	bw := (width + 3) / 4
	bh := (height + 3) / 4
	blockBytes := 8 * channels
	for by := range bh {
		for bx := range bw {
			off := (by*bw + bx) * blockBytes
			if off+blockBytes > len(raw) {
				break
			}
			for ch := range channels {
				decodeBlock(raw[off+8*ch:off+8*ch+8], dst, bx*4, by*4, width, height, ch)
			}
		}
	}
	return dst
}

// eacR11Value is the unsigned 11-bit value an EAC R11 block's base, multiplier and modifier decode to (Khronos Data Format Specification, "Format Unsigned R11 EAC"); multiplier 0 means a multiplier of 1/8.
func eacR11Value(base, mul, mod int) int {
	v := base*8 + 4
	if mul == 0 {
		v += mod
	} else {
		v += mod * mul * 8
	}
	return min(max(v, 0), 2047)
}

// eac11To8 and eac8To11 convert between an 8-bit channel and the 11-bit unsigned normalized value EAC R11 stores, rounding to nearest.
func eac11To8(v int) uint8 { return uint8((v*255 + 1023) / 2047) }
func eac8To11(v uint8) int { return (int(v)*2047 + 127) / 255 }

// encodeEACR11Block compresses channel ch of a 4x4 block into one 8-byte unsigned EAC R11 block, searching every modifier table with the multipliers that fit the block's 11-bit span and a base centred on it.
func encodeEACR11Block(dst []byte, pix *[16][4]uint8, ch int) {
	var target [16]int
	minV, maxV := 2047, 0
	for i := range 16 {
		target[i] = eac8To11(pix[i][ch])
		minV = min(minV, target[i])
		maxV = max(maxV, target[i])
	}

	bestErr := math.MaxInt
	var bestBase, bestMul, bestTbl int
	var bestBits uint64
	try := func(base, mul, tbl int) {
		base = min(max(base, 0), 255)
		mods := eacModifierTable[tbl]
		var pal [8]int
		for k := range 8 {
			pal[k] = eacR11Value(base, mul, mods[k])
		}
		var bits uint64
		curErr := 0
		for y := range 4 {
			for x := range 4 {
				v := target[y*4+x]
				bestK, bestD := 0, math.MaxInt
				for k := range 8 {
					d := v - pal[k]
					d *= d
					if d < bestD {
						bestD, bestK = d, k
					}
				}
				curErr += bestD
				if curErr >= bestErr {
					return
				}
				pi := x*4 + y // column-major per Khronos EAC spec
				bits |= uint64(bestK) << uint(45-3*pi)
			}
		}
		bestErr, bestBase, bestMul, bestTbl, bestBits = curErr, base, mul, tbl, bits
	}

	span := maxV - minV
	center := (minV + maxV) / 2
	for tbl := range 16 {
		mods := eacModifierTable[tbl]
		modSpan := mods[7] - mods[3]
		modMid := mods[3] + mods[7]
		// Multiplier 0 steps by single 11-bit units, for nearly flat blocks.
		try(int(math.Round(float64(center-4-modMid/2)/8)), 0, tbl)
		estMul := min(max((span+4*modSpan)/(8*modSpan), 1), 15)
		for mul := max(1, estMul-1); mul <= min(15, estMul+1); mul++ {
			// Centre the palette [base*8+4 + mods[3]*mul*8, base*8+4 + mods[7]*mul*8] on the block's range.
			base := int(math.Round(float64(center-4-modMid*mul*4) / 8))
			try(base, mul, tbl)
			try(base-1, mul, tbl)
			try(base+1, mul, tbl)
		}
		if bestErr == 0 {
			break
		}
	}

	dst[0] = uint8(bestBase)
	dst[1] = uint8(bestMul<<4 | bestTbl)
	dst[2] = uint8(bestBits >> 40)
	dst[3] = uint8(bestBits >> 32)
	dst[4] = uint8(bestBits >> 24)
	dst[5] = uint8(bestBits >> 16)
	dst[6] = uint8(bestBits >> 8)
	dst[7] = uint8(bestBits)
}

// decodeEACR11Block decodes one 8-byte unsigned EAC R11 block into channel ch of dst.
func decodeEACR11Block(src []byte, dst *image.NRGBA, x0, y0, width, height, ch int) {
	base := int(src[0])
	mul := int(src[1] >> 4)
	tbl := int(src[1] & 0x0F)
	bits := uint64(src[2])<<40 |
		uint64(src[3])<<32 |
		uint64(src[4])<<24 |
		uint64(src[5])<<16 |
		uint64(src[6])<<8 |
		uint64(src[7])
	for y := range 4 {
		py := y0 + y
		if py >= height {
			continue
		}
		rowOff := py * dst.Stride
		for x := range 4 {
			px := x0 + x
			if px >= width {
				continue
			}
			pi := x*4 + y
			idx := (bits >> uint(45-3*pi)) & 7
			dst.Pix[rowOff+px*4+ch] = eac11To8(eacR11Value(base, mul, eacModifierTable[tbl][idx]))
		}
	}
}
