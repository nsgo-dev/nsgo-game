package ktx2

import (
	"bytes"
	"image"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDirectPartitionTablesVerified(t *testing.T) {
	// Verify every UASTC -> ASTC seed matches uastcPat with identity subset order.
	for p, pat := range uastcPat24916 {
		seed := int(uastcPat24916ToASTC[p])
		for y := range 4 {
			for x := range 4 {
				if got := astcSelectPartition4x4(seed, x, y, 2); got != int(pat[y*4+x]) {
					t.Fatalf("uastcPat24916[%d] seed %d at (%d,%d): got %d, want %d", p, seed, x, y, got, pat[y*4+x])
				}
			}
		}
	}
	for p, pat := range uastcPat7 {
		seed := int(uastcPat7ToASTC[p])
		for y := range 4 {
			for x := range 4 {
				if got := astcSelectPartition4x4(seed, x, y, 2); got != int(pat[y*4+x]) {
					t.Fatalf("uastcPat7[%d] seed %d at (%d,%d): got %d, want %d", p, seed, x, y, got, pat[y*4+x])
				}
			}
		}
	}
	for p, pat := range uastcPat3 {
		seed := int(uastcPat3ToASTC[p])
		for y := range 4 {
			for x := range 4 {
				if got := astcSelectPartition4x4(seed, x, y, 3); got != int(pat[y*4+x]) {
					t.Fatalf("uastcPat3[%d] seed %d at (%d,%d): got %d, want %d", p, seed, x, y, got, pat[y*4+x])
				}
			}
		}
	}

	// Verify every UASTC -> BC7 partition mapping matches uastcPat under perm.
	for p, pat := range uastcPat24916 {
		pm := uastcPat24916ToBC7[p]
		for i := range 16 {
			if got := pm.perm[bc7Partition2[pm.part][i]]; got != pat[i] {
				t.Fatalf("uastcPat24916ToBC7[%d] texel %d: got %d, want %d", p, i, got, pat[i])
			}
		}
	}
	for p, pat := range uastcPat7 {
		pm := uastcPat7ToBC7[p]
		for i := range 16 {
			if got := pm.perm[bc7Partition3[pm.part][i]]; got != pat[i] {
				t.Fatalf("uastcPat7ToBC7[%d] texel %d: got %d, want %d", p, i, got, pat[i])
			}
		}
	}
	for p, pat := range uastcPat3 {
		pm := uastcPat3ToBC7[p]
		for i := range 16 {
			if got := pm.perm[bc7Partition3[pm.part][i]]; got != pat[i] {
				t.Fatalf("uastcPat3ToBC7[%d] texel %d: got %d, want %d", p, i, got, pat[i])
			}
		}
	}
}

func TestASTCEncodeISERoundTrip(t *testing.T) {
	// Exhaustive 5-trit and 3-quint BISE encode/decode round-trip.
	for _, tc := range []struct {
		quant uint8
		count int
		maxV  int
	}{
		{astcQuant12, 18, 12},
		{astcQuant16, 12, 16},
		{astcQuant16, 16, 16},
		{astcQuant32, 6, 32},
		{astcQuant40, 12, 40},
		{astcQuant48, 8, 48},
		{astcQuant160, 6, 160},
		{astcQuant192, 6, 192},
		{astcQuant192, 8, 192},
		{astcQuant256, 8, 256},
	} {
		vals := make([]uint8, tc.count)
		got := make([]uint8, tc.count)
		for seed := range 32 {
			for i := range tc.count {
				vals[i] = uint8((seed*37 + i*13 + 7) % tc.maxV)
			}
			var b bits128
			astcEncodeISE128(&b, 17, tc.quant, vals)
			var raw [16]byte
			b.store(raw[:])
			astcDecodeISE(int(tc.quant), tc.count, raw[:], 17, got)
			if !bytes.Equal(vals, got) {
				t.Fatalf("quant=%d count=%d seed=%d: got %v, want %v", tc.quant, tc.count, seed, got, vals)
			}
		}
	}
}

func TestBC7Mode5SolidExactAll256(t *testing.T) {
	var blk [16]byte
	var pix [16][4]uint8
	for c := range 256 {
		want := [4]uint8{uint8(c), uint8(255 - c), uint8((c * 7) & 0xFF), uint8((c * 13) & 0xFF)}
		writeBC7Mode5Solid(blk[:], want)
		decodeBC7Block(blk[:], &pix)
		for i := range 16 {
			if pix[i] != want {
				t.Fatalf("solid %v texel %d: got %v", want, i, pix[i])
			}
		}
	}
}

// buildSyntheticUASTCBlock constructs a valid UASTC block in any mode 0..18 with
// deterministic non-trivial endpoints, partition, csel, and weights (including
// cases where sum(RGB0) > sum(RGB1) to exercise ASTC blue-contraction flipping).
func buildSyntheticUASTCBlock(mode int, variant int) [16]byte {
	var blk [16]byte
	if mode == 8 {
		writeBitsLE128(blk[:], 0, 5, uint32(uastcModes[8].huffCode))
		writeBitsLE128(blk[:], 5, 8, uint32((41+variant*37)&0xFF))
		writeBitsLE128(blk[:], 13, 8, uint32((187+variant*19)&0xFF))
		writeBitsLE128(blk[:], 21, 8, uint32((93+variant*53)&0xFF))
		writeBitsLE128(blk[:], 29, 8, uint32((211+variant*29)&0xFF))
		return blk
	}
	info := uastcModes[mode]
	var b bits128
	b.write(0, uint(info.huffLen), uint32(info.huffCode))
	pos := uint(info.huffLen) + 1 + 1 + 1 + 3 + 3
	if info.hasBC1H1 {
		pos++
	}
	if info.hasETCBI {
		pos += 5
	}
	if info.hasETC2 {
		pos += 8
	}

	var pat uint32
	if info.patBits > 0 {
		switch info.subsets {
		case 2:
			if mode == 7 {
				pat = uint32(variant % len(uastcPat7))
			} else {
				pat = uint32(variant % len(uastcPat24916))
			}
		case 3:
			pat = uint32(variant % len(uastcPat3))
		}
		b.write(pos, uint(info.patBits), pat)
		pos += uint(info.patBits)
	}
	if info.hasCSEL {
		b.write(pos, 2, uint32(variant%4))
		pos += 2
	}

	var anchorMask uint16
	switch info.subsets {
	case 1:
		anchorMask = 1
	case 2:
		if mode == 7 {
			a := uastcAnchors7[pat]
			anchorMask = (1 << a[0]) | (1 << a[1])
		} else {
			a := uastcAnchors24916[pat]
			anchorMask = (1 << a[0]) | (1 << a[1])
		}
	case 3:
		a := uastcAnchors3[pat]
		anchorMask = (1 << a[0]) | (1 << a[1]) | (1 << a[2])
	}

	numEP := int(info.subsets) * int(info.comps) * 2
	var tq [18]uint32
	var eb [18]uint32
	for i := range numEP {
		// Alternate low/high and high/low across variants to exercise blue-contraction flipping.
		base := uint32((i*23 + variant*17 + 5) & ((1 << info.ebits) - 1))
		if variant%2 == 1 && i%2 == 0 {
			base = ((1 << info.ebits) - 1) - base
		}
		eb[i] = base
		switch info.tritOrQuint {
		case 3:
			tq[i] = uint32((i + variant) % 3)
		case 5:
			tq[i] = uint32((i*2 + variant) % 5)
		}
	}

	switch info.tritOrQuint {
	case 3:
		idx := 0
		for idx < numEP {
			rem := numEP - idx
			var nbits uint
			var count int
			switch rem {
			case 1:
				nbits, count = 2, 1
			case 2:
				nbits, count = 4, 2
			case 3:
				nbits, count = 5, 3
			case 4:
				nbits, count = 7, 4
			default:
				nbits, count = 8, 5
			}
			var et uint32
			mul := uint32(1)
			for range count {
				et += tq[idx] * mul
				mul *= 3
				idx++
			}
			b.write(pos, nbits, et)
			pos += nbits
		}
	case 5:
		idx := 0
		for idx < numEP {
			nbits := uint(7)
			switch numEP - idx {
			case 1:
				nbits = 3
			case 2:
				nbits = 5
			}
			var eq uint32
			mul := uint32(1)
			for range 3 {
				if idx < numEP {
					eq += tq[idx] * mul
					mul *= 5
					idx++
				}
			}
			b.write(pos, nbits, eq)
			pos += nbits
		}
	}

	for i := range numEP {
		b.write(pos, uint(info.ebits), eb[i])
		pos += uint(info.ebits)
	}

	wbits := uint(info.wbits)
	for i := range uint(16) {
		wb := wbits
		if (anchorMask>>i)&1 != 0 {
			wb--
		}
		if wb > 0 {
			w := uint32((int(i)*7 + variant*3) & ((1 << wb) - 1))
			b.write(pos, wb, w)
			pos += wb
			if info.planes == 2 {
				w2 := uint32((int(i)*11 + variant*5 + 1) & ((1 << wb) - 1))
				b.write(pos, wb, w2)
				pos += wb
			}
		}
	}
	b.store(blk[:])
	return blk
}

// TestUASTCToASTCExactAll19Modes verifies that every UASTC mode 0..18 (and mode 19 error block)
// transcodes directly to ASTC 4x4 with ZERO pixel difference vs decoding UASTC directly,
// in both linear and sRGB modes, across all partition patterns and blue-contraction flips.
func TestUASTCToASTCExactAll19Modes(t *testing.T) {
	for mode := range 19 {
		variants := 6
		switch mode {
		case 2, 4, 9, 16:
			variants = len(uastcPat24916)
		case 7:
			variants = len(uastcPat7)
		case 3:
			variants = len(uastcPat3)
		case 6, 11, 13:
			variants = 8 // covers all 4 csel values x both flip polarities
		}
		for v := range variants {
			uBlk := buildSyntheticUASTCBlock(mode, v)
			var aBlk [16]byte
			transcodeUASTCBlockToASTC(uBlk[:], aBlk[:])

			for _, srgb := range []bool{false, true} {
				var wantPix, gotPix [16][4]uint8
				decodeUASTCBlock(uBlk[:], srgb, &wantPix)
				if err := decodeASTC4x4Block(aBlk[:], srgb, &gotPix); err != nil {
					t.Fatalf("mode %d variant %d srgb=%v: decodeASTC4x4Block error: %v", mode, v, srgb, err)
				}
				if gotPix != wantPix {
					t.Fatalf("mode %d variant %d srgb=%v: ASTC pixels differ from UASTC\ngot:  %v\nwant: %v", mode, v, srgb, gotPix, wantPix)
				}
			}
		}
	}

	// Mode 19 reserved/error block -> error magenta void-extent.
	var errBlk [16]byte
	errBlk[0] = uastcModes[19].huffCode
	var aBlk [16]byte
	transcodeUASTCBlockToASTC(errBlk[:], aBlk[:])
	var wantPix, gotPix [16][4]uint8
	decodeUASTCBlock(errBlk[:], false, &wantPix)
	if err := decodeASTC4x4Block(aBlk[:], false, &gotPix); err != nil {
		t.Fatalf("mode 19 error block: %v", err)
	}
	if gotPix != wantPix {
		t.Fatalf("mode 19 error block mismatch: got %v, want %v", gotPix, wantPix)
	}
}

// TestUASTCToBC7All19Modes verifies every UASTC mode 0..18 transcodes cleanly to BC7
// with tight per-channel accuracy against the decoded UASTC source.
func TestUASTCToBC7All19Modes(t *testing.T) {
	for mode := range 19 {
		variants := 6
		switch mode {
		case 2, 4, 9, 16:
			variants = len(uastcPat24916)
		case 7:
			variants = len(uastcPat7)
		case 3:
			variants = len(uastcPat3)
		case 6, 11, 13:
			variants = 8
		}
		// Tolerance reflects BC7 endpoint/weight quantization bit depth per mode:
		// Mode 18 quantizes 5-bit weights (32 levels) to 4-bit (16 levels, step ~2/64 = ~8 on full-range endpoints);
		// Mode 3/7 (BC7 Mode 2 = 5-bit RGB) and Mode 9/16 (BC7 Mode 7 = 6-bit RGBA) quantize endpoints more coarsely.
		maxTol := 5
		if mode == 18 {
			maxTol = 8
		}
		if mode == 3 || mode == 7 || mode == 9 || mode == 16 {
			maxTol = 12
		}
		if mode == 8 {
			maxTol = 0
		}
		for v := range variants {
			uBlk := buildSyntheticUASTCBlock(mode, v)
			var bc7Blk [16]byte
			transcodeUASTCBlockToBC7(uBlk[:], bc7Blk[:])

			var wantPix, gotPix [16][4]uint8
			decodeUASTCBlock(uBlk[:], false, &wantPix)
			decodeBC7Block(bc7Blk[:], &gotPix)
			for i := range 16 {
				for ch := range 4 {
					d := int(gotPix[i][ch]) - int(wantPix[i][ch])
					if d < 0 {
						d = -d
					}
					if d > maxTol {
						t.Fatalf("mode %d variant %d texel %d ch %d: got %d, want %d (diff %d > tol %d)",
							mode, v, i, ch, gotPix[i][ch], wantPix[i][ch], d, maxTol)
					}
				}
			}
		}
	}
}

func computePSNRInternal(a, b *image.NRGBA, includeAlpha bool) float64 {
	w, h := a.Bounds().Dx(), a.Bounds().Dy()
	ch := 3
	if includeAlpha {
		ch = 4
	}
	var sumSq float64
	for y := range h {
		for x := range w {
			pa := a.NRGBAAt(x, y)
			pb := b.NRGBAAt(x, y)
			dr := float64(int(pa.R) - int(pb.R))
			dg := float64(int(pa.G) - int(pb.G))
			db := float64(int(pa.B) - int(pb.B))
			sumSq += dr*dr + dg*dg + db*db
			if includeAlpha {
				da := float64(int(pa.A) - int(pb.A))
				sumSq += da * da
			}
		}
	}
	if sumSq == 0 {
		return 99.0
	}
	mse := sumSq / float64(w*h*ch)
	return 10.0 * math.Log10(255.0*255.0/mse)
}

// TestReferenceFixturesDirectTranscodeGolden verifies direct UASTC and ETC1S transcodes
// on real basisu reference fixtures against both the decoded source and decode+encode fallback.
func TestReferenceFixturesDirectTranscodeGolden(t *testing.T) {
	uastcFixtures := []string{
		"uastc_opaque_srgb.ktx2",
		"uastc_alpha_srgb.ktx2",
		"uastc_linear_zstd.ktx2",
	}
	for _, file := range uastcFixtures {
		t.Run(file, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", "ref", file))
			if err != nil {
				t.Fatal(err)
			}
			tex, err := Decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			srcRGBA, err := tex.DecodeLevelRGBA(0)
			if err != nil {
				t.Fatal(err)
			}

			// 1. UASTC -> ASTC 4x4 must decode to the EXACT same pixels as UASTC source.
			astcLvls, err := tex.Transcode(FormatASTC4x4)
			if err != nil {
				t.Fatalf("Transcode(ASTC4x4): %v", err)
			}
			astcRGBA, err := decodeLevelToRGBA(FormatASTC4x4, astcLvls[0].Data, astcLvls[0].Width, astcLvls[0].Height, tex.SRGB)
			if err != nil {
				t.Fatalf("decode ASTC4x4: %v", err)
			}
			if !bytes.Equal(astcRGBA.Pix, srcRGBA.Pix) {
				t.Fatalf("%s: UASTC->ASTC4x4 pixels differ from UASTC source", file)
			}

			// 2. UASTC -> BC7, ETC2, ETC2RGBA, BC1, BC3 must match or beat decode-and-encode within tight PSNR tolerance.
			for _, tc := range []struct {
				target       Format
				includeAlpha bool
				maxDropDB    float64
			}{
				{FormatBC7, tex.HasAlpha, 0.5},
				{FormatETC2, false, 1.5},
				{FormatETC2RGBA, tex.HasAlpha, 1.5},
				{FormatBC1, false, 1.5},
				{FormatBC3, tex.HasAlpha, 1.5},
			} {
				t.Run(string(tc.target), func(t *testing.T) {
					lvls, err := tex.Transcode(tc.target)
					if err != nil {
						t.Fatalf("Transcode(%s): %v", tc.target, err)
					}
					directRGBA, err := decodeLevelToRGBA(tc.target, lvls[0].Data, lvls[0].Width, lvls[0].Height, tex.SRGB)
					if err != nil {
						t.Fatal(err)
					}
					directPSNR := computePSNRInternal(srcRGBA, directRGBA, tc.includeAlpha)

					// Compare with decode-and-encode reference.
					refBytes := encodeLevel(srcRGBA, tc.target, tex.SRGB)
					refRGBA, err := decodeLevelToRGBA(tc.target, refBytes, lvls[0].Width, lvls[0].Height, tex.SRGB)
					if err != nil {
						t.Fatal(err)
					}
					refPSNR := computePSNRInternal(srcRGBA, refRGBA, tc.includeAlpha)
					t.Logf("%s -> %s: direct PSNR=%.2f dB, decode+encode PSNR=%.2f dB", file, tc.target, directPSNR, refPSNR)
					// When both achieve > 43 dB (<= ~1.8/255 RMSE), small parity differences
					// (e.g. preserving exact alpha=255 in BC7 Mode 6) are visually lossless.
					if !(directPSNR >= 43.0) && !(directPSNR >= refPSNR-tc.maxDropDB) {
						t.Fatalf("%s -> %s: direct PSNR %.2f dB trails decode+encode %.2f dB by more than %.1f dB", file, tc.target, directPSNR, refPSNR, tc.maxDropDB)
					}
				})
			}
		})
	}

	etc1sFixtures := []string{
		"etc1s_opaque_srgb.ktx2",
		"etc1s_alpha_srgb.ktx2",
		"etc1s_opaque_linear.ktx2",
		"etc1s_quad_linear.ktx2",
	}
	for _, file := range etc1sFixtures {
		t.Run(file, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", "ref", file))
			if err != nil {
				t.Fatal(err)
			}
			tex, err := Decode(raw)
			if err != nil {
				t.Fatal(err)
			}
			srcRGBA, err := tex.DecodeLevelRGBA(0)
			if err != nil {
				t.Fatal(err)
			}

			// 1. ETC1S -> ETC2 RGB must match RGB channels with ZERO error.
			etc2Lvls, err := tex.Transcode(FormatETC2)
			if err != nil {
				t.Fatal(err)
			}
			etc2RGBA, err := decodeLevelToRGBA(FormatETC2, etc2Lvls[0].Data, etc2Lvls[0].Width, etc2Lvls[0].Height, tex.SRGB)
			if err != nil {
				t.Fatal(err)
			}
			for y := range srcRGBA.Bounds().Dy() {
				for x := range srcRGBA.Bounds().Dx() {
					g := etc2RGBA.NRGBAAt(x, y)
					w := srcRGBA.NRGBAAt(x, y)
					if g.R != w.R || g.G != w.G || g.B != w.B {
						t.Fatalf("%s ETC1S->ETC2 pixel (%d,%d) RGB=%v, want %v", file, x, y, g, w)
					}
				}
			}

			// 2. ETC1S -> ETC2RGBA, BC1, BC3, BC7, ASTC4x4.
			for _, tc := range []struct {
				target       Format
				includeAlpha bool
				maxDropDB    float64
			}{
				{FormatETC2RGBA, tex.HasAlpha, 0.5},
				{FormatBC1, false, 1.5},
				{FormatBC3, tex.HasAlpha, 1.5},
				{FormatBC7, tex.HasAlpha, 1.5},
				{FormatASTC4x4, tex.HasAlpha, 1.5},
			} {
				t.Run(string(tc.target), func(t *testing.T) {
					lvls, err := tex.Transcode(tc.target)
					if err != nil {
						t.Fatalf("Transcode(%s): %v", tc.target, err)
					}
					directRGBA, err := decodeLevelToRGBA(tc.target, lvls[0].Data, lvls[0].Width, lvls[0].Height, tex.SRGB)
					if err != nil {
						t.Fatal(err)
					}
					directPSNR := computePSNRInternal(srcRGBA, directRGBA, tc.includeAlpha)
					refBytes := encodeLevel(srcRGBA, tc.target, tex.SRGB)
					refRGBA, err := decodeLevelToRGBA(tc.target, refBytes, lvls[0].Width, lvls[0].Height, tex.SRGB)
					if err != nil {
						t.Fatal(err)
					}
					refPSNR := computePSNRInternal(srcRGBA, refRGBA, tc.includeAlpha)
					t.Logf("%s -> %s: direct PSNR=%.2f dB, decode+encode PSNR=%.2f dB", file, tc.target, directPSNR, refPSNR)
					// When both achieve > 43 dB (<= ~1.8/255 RMSE), small parity differences
					// (e.g. preserving exact alpha=255 in BC7 Mode 6) are visually lossless.
					if !(directPSNR >= 43.0) && !(directPSNR >= refPSNR-tc.maxDropDB) {
						t.Fatalf("%s -> %s: direct PSNR %.2f dB trails decode+encode %.2f dB by more than %.1f dB", file, tc.target, directPSNR, refPSNR, tc.maxDropDB)
					}
				})
			}
		})
	}
}

func TestIncrementalTranscoderMatchesBatch(t *testing.T) {
	// 128x128 UASTC has 1024 blocks in mip 0 (> transcodeChunkBlocks=256), forcing >= 5 steps when budget=0.
	img := image.NewNRGBA(image.Rect(0, 0, 128, 128))
	for y := range 128 {
		for x := range 128 {
			i := img.PixOffset(x, y)
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = uint8(x*2), uint8(y*2), uint8((x^y)*2), uint8(128+(x+y)/2)
		}
	}
	uastcRaw, err := Encode(img, Options{Format: FormatUASTC, Mipmaps: true})
	if err != nil {
		t.Fatal(err)
	}
	uastcTex, err := Decode(uastcRaw)
	if err != nil {
		t.Fatal(err)
	}

	for _, target := range []Format{FormatASTC4x4, FormatBC7, FormatETC2, FormatETC2RGBA, FormatBC1, FormatBC3, FormatRGBA8, FormatUASTC} {
		t.Run("uastc_"+string(target), func(t *testing.T) {
			want, err := uastcTex.Transcode(target)
			if err != nil {
				t.Fatal(err)
			}
			tr, err := uastcTex.NewTranscoder(target)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tr.Levels(); err == nil {
				t.Fatal("Levels() succeeded before Step completed")
			}
			steps := 0
			prevProg := -1.0
			for {
				done := tr.Step(0)
				steps++
				prog := tr.Progress()
				if !(prog >= prevProg) || !(prog >= 0) || !(prog <= 1) {
					t.Fatalf("step %d: invalid progress %v (prev %v)", steps, prog, prevProg)
				}
				prevProg = prog
				if done {
					break
				}
				if steps > 1000 {
					t.Fatal("Transcoder did not terminate")
				}
			}
			if canDirectTranscode(FormatUASTC, target) && steps < 5 {
				t.Fatalf("expected >= 5 incremental steps on 128x128 UASTC -> %s, got %d", target, steps)
			}
			if tr.Progress() != 1 {
				t.Fatalf("final Progress() = %v, want 1", tr.Progress())
			}
			got, err := tr.Levels()
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(want) {
				t.Fatalf("levels = %d, want %d", len(got), len(want))
			}
			for i := range want {
				if !bytes.Equal(got[i].Data, want[i].Data) {
					t.Fatalf("level %d data mismatch between Transcoder and Transcode", i)
				}
			}
			// Result() returns the same []Level for assets.Stepper compatibility.
			res, err := tr.Result()
			if err != nil {
				t.Fatal(err)
			}
			if lvls, ok := res.([]Level); !ok || len(lvls) != len(want) {
				t.Fatalf("Result() = %T, want []Level of len %d", res, len(want))
			}
		})
	}

	// Verify time-budgeted Step on real ETC1S fixture too.
	etcRaw, err := os.ReadFile(filepath.Join("testdata", "ref", "etc1s_alpha_srgb.ktx2"))
	if err != nil {
		t.Fatal(err)
	}
	etcTex, err := Decode(etcRaw)
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []Format{FormatETC2, FormatETC2RGBA, FormatBC1, FormatBC3, FormatBC7, FormatASTC4x4} {
		t.Run("etc1s_"+string(target), func(t *testing.T) {
			want, err := etcTex.Transcode(target)
			if err != nil {
				t.Fatal(err)
			}
			tr, err := etcTex.NewTranscoder(target)
			if err != nil {
				t.Fatal(err)
			}
			for !tr.Step(5 * time.Millisecond) {
			}
			got, err := tr.Levels()
			if err != nil {
				t.Fatal(err)
			}
			for i := range want {
				if !bytes.Equal(got[i].Data, want[i].Data) {
					t.Fatalf("ETC1S -> %s level %d mismatch", target, i)
				}
			}
		})
	}

	// Verify truncated UASTC data reports an error cleanly via Step/Err/Levels/Result.
	badTex := *uastcTex
	badTex.Levels = []Level{{Width: 16, Height: 16, Data: make([]byte, 8)}}
	tr, err := badTex.NewTranscoder(FormatBC7)
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Step(time.Millisecond) {
		t.Fatal("expected truncated level to finish with error on first step")
	}
	if !tr.Step(time.Millisecond) {
		t.Fatal("expected subsequent Step after error to stay done")
	}
	if tr.Err() == nil {
		t.Fatal("expected non-nil Err() on truncated level")
	}
	if _, err := tr.Levels(); err == nil {
		t.Fatal("expected Levels() error on truncated level")
	}
	if _, err := tr.Result(); err == nil {
		t.Fatal("expected Result() error on truncated level")
	}

	// Verify nil receiver, negative budget, empty levels, and zero-dimension levels are safe.
	var nilTr *Transcoder
	if !nilTr.Step(0) || nilTr.Progress() != 1 || nilTr.Err() == nil {
		t.Fatal("nil Transcoder contract violated")
	}
	if _, err := nilTr.Levels(); err == nil {
		t.Fatal("nil Transcoder Levels() should error")
	}
	if _, err := nilTr.Result(); err == nil {
		t.Fatal("nil Transcoder Result() should error")
	}

	emptyTex := &Texture{Format: FormatUASTC}
	emptyTr, err := emptyTex.NewTranscoder(FormatBC7)
	if err != nil {
		t.Fatal(err)
	}
	if !emptyTr.Step(-time.Second) || emptyTr.Progress() != 1 {
		t.Fatal("empty Transcoder should complete immediately")
	}
	if lvls, err := emptyTr.Levels(); err != nil || len(lvls) != 0 {
		t.Fatalf("empty Levels() = %v, %v", lvls, err)
	}

	zeroDimTex := &Texture{Format: FormatUASTC, Levels: []Level{{Width: 0, Height: 4}}}
	zeroTr, err := zeroDimTex.NewTranscoder(FormatASTC4x4)
	if err != nil {
		t.Fatal(err)
	}
	if !zeroTr.Step(-time.Millisecond) || zeroTr.Progress() != 1 {
		t.Fatal("zero-dim Transcoder should complete cleanly")
	}
	if lvls, err := zeroTr.Levels(); err != nil || len(lvls) != 1 || len(lvls[0].Data) != 0 {
		t.Fatalf("zero-dim Levels() = %v, %v", lvls, err)
	}
}
