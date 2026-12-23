package render3d_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"runtime"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func encodeJPEGBytes(t *testing.T, img image.Image, quality int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func injectJPEGSegments(jpegBytes []byte, segments ...[]byte) []byte {
	// Insert right after SOI (0xFF 0xD8).
	var out bytes.Buffer
	out.Write(jpegBytes[:2])
	for _, seg := range segments {
		out.Write(seg)
	}
	out.Write(jpegBytes[2:])
	return out.Bytes()
}

func makeJPEGAppSegment(marker byte, payload []byte) []byte {
	var out bytes.Buffer
	out.WriteByte(0xFF)
	out.WriteByte(marker)
	var lb [2]byte
	binary.BigEndian.PutUint16(lb[:], uint16(len(payload)+2))
	out.Write(lb[:])
	out.Write(payload)
	return out.Bytes()
}

func makeXMPApp1(xmp string) []byte {
	payload := append([]byte("http://ns.adobe.com/xap/1.0/\x00"), []byte(xmp)...)
	return makeJPEGAppSegment(0xE1, payload)
}

func makeISO21496App2(multiChannel bool, baseHeadroom, altHeadroom float64, gMin, gMax, gamma, baseOff, altOff [3]float64) []byte {
	const scale = 1000000
	var body bytes.Buffer
	body.WriteString("urn:iso:std:iso:ts:21496:-1\x00")
	writeU16 := func(v uint16) { _ = binary.Write(&body, binary.BigEndian, v) }
	writeU32 := func(v uint32) { _ = binary.Write(&body, binary.BigEndian, v) }
	writeI32 := func(v int32) { _ = binary.Write(&body, binary.BigEndian, v) }

	writeU16(0) // min_version
	writeU16(0) // writer_version
	flags := byte(0)
	chCount := 1
	if multiChannel {
		flags |= 0x80
		chCount = 3
	}
	body.WriteByte(flags)
	writeU32(uint32(math.Round(baseHeadroom * scale)))
	writeU32(scale)
	writeU32(uint32(math.Round(altHeadroom * scale)))
	writeU32(scale)
	for ch := range chCount {
		writeI32(int32(math.Round(gMin[ch] * scale)))
		writeU32(scale)
		writeI32(int32(math.Round(gMax[ch] * scale)))
		writeU32(scale)
		writeU32(uint32(math.Round(gamma[ch] * scale)))
		writeU32(scale)
		writeI32(int32(math.Round(baseOff[ch] * scale)))
		writeU32(scale)
		writeI32(int32(math.Round(altOff[ch] * scale)))
		writeU32(scale)
	}
	return makeJPEGAppSegment(0xE2, body.Bytes())
}

func makeISO21496VersionOnlyApp2() []byte {
	payload := append([]byte("urn:iso:std:iso:ts:21496:-1\x00"), 0, 0, 0, 0)
	return makeJPEGAppSegment(0xE2, payload)
}

// buildUltraHDRMPF builds a complete UltraHDR JPEG combining primaryJPEG (with optional extra APP segments)
// and gainMapJPEG via an APP2 MPF directory (either little-endian "II" or big-endian "MM").
func buildUltraHDRMPF(primaryJPEG, gainMapJPEG []byte, bigEndian bool, extraPrimarySegs ...[]byte) []byte {
	var bo binary.ByteOrder = binary.LittleEndian
	endianTag := [2]byte{'I', 'I'}
	if bigEndian {
		bo = binary.BigEndian
		endianTag = [2]byte{'M', 'M'}
	}

	// Build MPF TIFF block with 3 IFD entries (Version, NumberOfImages=2, MPEntry=32 bytes).
	// Layout inside TIFF (starting right after "MPF\x00"):
	// [0..8): TIFF header (endian, 42, ifdOffset=8)
	// [8..10): entryCount = 3
	// [10..46): 3 * 12-byte entries
	// [46..50): nextIFD = 0
	// [50..82): 2 * 16-byte MP entries
	buildMPFSeg := func(primarySize, gainMapOffsetFromTIFF, gainMapSize uint32) []byte {
		var tiff [82]byte
		copy(tiff[0:2], endianTag[:])
		bo.PutUint16(tiff[2:4], 42)
		bo.PutUint32(tiff[4:8], 8)
		bo.PutUint16(tiff[8:10], 3)

		// Entry 0: MPFVersion (0xB000), UNDEFINED(7), count 4, "0100"
		bo.PutUint16(tiff[10:12], 0xB000)
		bo.PutUint16(tiff[12:14], 7)
		bo.PutUint32(tiff[14:18], 4)
		copy(tiff[18:22], "0100")

		// Entry 1: NumberOfImages (0xB001), LONG(4), count 1, value 2
		bo.PutUint16(tiff[22:24], 0xB001)
		bo.PutUint16(tiff[24:26], 4)
		bo.PutUint32(tiff[26:30], 1)
		bo.PutUint32(tiff[30:34], 2)

		// Entry 2: MPEntry (0xB002), UNDEFINED(7), count 32, offset 50
		bo.PutUint16(tiff[34:36], 0xB002)
		bo.PutUint16(tiff[36:38], 7)
		bo.PutUint32(tiff[38:42], 32)
		bo.PutUint32(tiff[42:46], 50)

		// MP Entry 0: primary
		bo.PutUint32(tiff[50:54], 0x00030000)
		bo.PutUint32(tiff[54:58], primarySize)
		bo.PutUint32(tiff[58:62], 0)

		// MP Entry 1: gain map
		bo.PutUint32(tiff[66:70], 0)
		bo.PutUint32(tiff[70:74], gainMapSize)
		bo.PutUint32(tiff[74:78], gainMapOffsetFromTIFF)

		payload := append([]byte("MPF\x00"), tiff[:]...)
		return makeJPEGAppSegment(0xE2, payload)
	}

	// Calculate exact offset of TIFF header inside the final primary JPEG.
	dummyMPF := buildMPFSeg(0, 0, 0)
	segsBeforeMPF := 0
	for _, s := range extraPrimarySegs {
		segsBeforeMPF += len(s)
	}
	// Primary file layout: SOI (2) + extraPrimarySegs + dummyMPF (2 marker + 2 len + 4 "MPF\x00" + 82 tiff) + primaryJPEG[2:]
	tiffStart := 2 + segsBeforeMPF + 8
	primaryTotal := len(primaryJPEG) + segsBeforeMPF + len(dummyMPF)
	mpfSeg := buildMPFSeg(uint32(primaryTotal), uint32(primaryTotal-tiffStart), uint32(len(gainMapJPEG)))

	var allSegs bytes.Buffer
	for _, s := range extraPrimarySegs {
		allSegs.Write(s)
	}
	allSegs.Write(mpfSeg)
	fullPrimary := injectJPEGSegments(primaryJPEG, allSegs.Bytes())
	return append(fullPrimary, gainMapJPEG...)
}

func uhdrSolidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func uhdrSolidGray(w, h int, v uint8) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = v
	}
	return img
}

func TestDecodeUltraHDRXMPAndISO21496(t *testing.T) {
	baseWhite := encodeJPEGBytes(t, uhdrSolidNRGBA(16, 8, color.NRGBA{255, 255, 255, 255}), 100)
	gainMaxGray := encodeJPEGBytes(t, uhdrSolidGray(16, 8, 255), 100)
	gainHalfGray := encodeJPEGBytes(t, uhdrSolidGray(8, 4, 128), 100) // half-res gain map

	t.Run("XMP scalar attributes and MPF little-endian", func(t *testing.T) {
		xmp := `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/"
    hdrgm:Version="1.0"
    hdrgm:GainMapMin="0.0"
    hdrgm:GainMapMax="3.0"
    hdrgm:Gamma="1.0"
    hdrgm:OffsetSDR="0.015625"
    hdrgm:OffsetHDR="0.015625"
    hdrgm:HDRCapacityMin="0.0"
    hdrgm:HDRCapacityMax="3.0"
    hdrgm:BaseRenditionIsHDR="False"/>
 </rdf:RDF>
</x:xmpmeta>
<?xpacket end="w"?>`
		gm := injectJPEGSegments(gainMaxGray, makeXMPApp1(xmp))
		uhdr := buildUltraHDRMPF(baseWhite, gm, false)

		if !render3d.IsUltraHDR(uhdr) {
			t.Fatal("IsUltraHDR returned false")
		}
		hdr, err := render3d.DecodeUltraHDRBytes(uhdr)
		if err != nil {
			t.Fatalf("DecodeUltraHDRBytes: %v", err)
		}
		if err := hdr.Validate(); err != nil {
			t.Fatalf("Validate: %v", err)
		}
		if hdr.Width != 16 || hdr.Height != 8 {
			t.Fatalf("size = %dx%d, want 16x8", hdr.Width, hdr.Height)
		}
		// Exact analytical formula: (1.0 + 1/64) * 2^3 - 1/64 = 8.109375.
		const want = 8.109375
		got := hdr.At(8, 4)
		for ch := range 3 {
			if !(math.Abs(float64(got[ch])-want) <= 0.05) {
				t.Fatalf("channel %d = %v, want ~%v", ch, got[ch], want)
			}
		}

		// Also test DisplayHDRHeadroom = 2.0 (log2=1 -> weight=1/3 -> 2^(3/3) = 2.0 -> (1+1/64)*2 - 1/64 = 2.015625).
		hdrHalf, err := render3d.DecodeUltraHDRBytesWithOptions(uhdr, render3d.UltraHDROptions{DisplayHDRHeadroom: 2.0})
		if err != nil {
			t.Fatalf("DisplayHDRHeadroom: %v", err)
		}
		gotHalf := hdrHalf.At(8, 4)
		if !(math.Abs(float64(gotHalf[0])-2.015625) <= 0.05) {
			t.Fatalf("headroom 2.0 channel 0 = %v, want ~2.015625", gotHalf[0])
		}
	})

	t.Run("XMP per-channel rdf:Seq with RGB gain map and MPF big-endian", func(t *testing.T) {
		// RGB gain map: R=255, G=128 (~0.502), B=0
		gainRGB := encodeJPEGBytes(t, uhdrSolidNRGBA(16, 8, color.NRGBA{255, 128, 0, 255}), 100)
		xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:Version="1.0" hdrgm:HDRCapacityMin="0" hdrgm:HDRCapacityMax="4">
   <hdrgm:GainMapMin><rdf:Seq><rdf:li>0</rdf:li><rdf:li>0</rdf:li><rdf:li>0</rdf:li></rdf:Seq></hdrgm:GainMapMin>
   <hdrgm:GainMapMax><rdf:Seq><rdf:li>4.0</rdf:li><rdf:li>2.0</rdf:li><rdf:li>3.0</rdf:li></rdf:Seq></hdrgm:GainMapMax>
   <hdrgm:Gamma><rdf:Seq><rdf:li>1.0</rdf:li><rdf:li>1.0</rdf:li><rdf:li>1.0</rdf:li></rdf:Seq></hdrgm:Gamma>
   <hdrgm:OffsetSDR><rdf:Seq><rdf:li>0</rdf:li><rdf:li>0</rdf:li><rdf:li>0</rdf:li></rdf:Seq></hdrgm:OffsetSDR>
   <hdrgm:OffsetHDR><rdf:Seq><rdf:li>0</rdf:li><rdf:li>0</rdf:li><rdf:li>0</rdf:li></rdf:Seq></hdrgm:OffsetHDR>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>`
		gm := injectJPEGSegments(gainRGB, makeXMPApp1(xmp))
		uhdr := buildUltraHDRMPF(baseWhite, gm, true)

		hdr, err := render3d.DecodeUltraHDR(bytes.NewReader(uhdr))
		if err != nil {
			t.Fatalf("DecodeUltraHDR (rdf:Seq): %v", err)
		}
		got := hdr.At(4, 4)
		// R: 1 * 2^4 = 16.0; G: 1 * 2^(2 * 128/255) ~= 2.005; B: 1 * 2^0 = 1.0
		if !(math.Abs(float64(got[0])-16.0) <= 0.3) || !(math.Abs(float64(got[1])-2.0) <= 0.1) || !(math.Abs(float64(got[2])-1.0) <= 0.05) {
			t.Fatalf("per-channel HDR = %v, want ~[16 2 1]", got)
		}
	})

	t.Run("ISO 21496-1 APP2 binary metadata with half-res upsampled gain map and Gamma=2.0", func(t *testing.T) {
		isoSec := makeISO21496App2(false, 0.0, 4.0, [3]float64{0}, [3]float64{4.0}, [3]float64{2.0}, [3]float64{0}, [3]float64{0})
		gm := injectJPEGSegments(gainHalfGray, isoSec)
		uhdr := buildUltraHDRMPF(baseWhite, gm, false, makeISO21496VersionOnlyApp2())

		hdr, err := render3d.DecodeUltraHDRBytes(uhdr)
		if err != nil {
			t.Fatalf("DecodeUltraHDRBytes (ISO 21496-1): %v", err)
		}
		// g ~= 128/255 = 0.50196, gamma = 2.0 -> logRecovery = g^(1/2) ~= 0.7085
		// logBoost = 4.0 * 0.7085 = 2.834 -> exp2(2.834) ~= 7.13
		want := math.Exp2(4.0 * math.Sqrt(128.0/255.0))
		got := hdr.At(8, 4)
		if !(math.Abs(float64(got[0])-want) <= 0.15) {
			t.Fatalf("ISO 21496-1 upsampled HDR = %v, want ~%v", got[0], want)
		}
	})

	t.Run("ISO 21496-1 3-channel and half-res gradient upsampling", func(t *testing.T) {
		// 8x4 half-res RGB gain map ramping left (0) to right (255) on R in 2px bands (aligned with 4:2:0 chroma), constant 128 on G, 0 on B.
		grad := image.NewNRGBA(image.Rect(0, 0, 8, 4))
		for y := range 4 {
			for x := range 8 {
				r := uint8((x / 2) * 85)
				grad.SetNRGBA(x, y, color.NRGBA{r, 128, 0, 255})
			}
		}
		gmJPEG := encodeJPEGBytes(t, grad, 100)
		iso := makeISO21496App2(true, 0.0, 3.0, [3]float64{0, 0, 0}, [3]float64{3.0, 2.0, 1.0}, [3]float64{1, 1, 1}, [3]float64{0, 0, 0}, [3]float64{0, 0, 0})
		uhdr := buildUltraHDRMPF(baseWhite, injectJPEGSegments(gmJPEG, iso), false)

		hdr, err := render3d.DecodeUltraHDRBytes(uhdr)
		if err != nil {
			t.Fatalf("ISO 21496-1 3-channel: %v", err)
		}
		left := hdr.At(0, 4)
		mid := hdr.At(8, 4)
		right := hdr.At(15, 4)
		if !(left[0] < mid[0] && mid[0] < right[0] && right[0] > 6.5) {
			t.Fatalf("upsampled R gradient not monotonic to >6.5: left=%v mid=%v right=%v", left[0], mid[0], right[0])
		}
		if !(math.Abs(float64(mid[1])-2.0) <= 0.2) || !(math.Abs(float64(mid[2])-1.0) <= 0.1) {
			t.Fatalf("3-channel G/B mismatch: mid=%v", mid)
		}
	})

	t.Run("BaseRenditionIsHDR (Adobe XMP positive bounds and ISO 21496-1 negative bounds) and trailing NUL", func(t *testing.T) {
		// Adobe XMP 1.0: GainMapMin/Max are ALWAYS in SDR->HDR direction (positive [0, 3]) even when BaseRenditionIsHDR="True".
		// With Gamma=2.0 and gainMap pixel=128 (~0.50196): logBoost = 3.0 * sqrt(128/255) ~= 2.1255.
		// Full HDR (headroom=0): weight=0 -> exact base (1.0), even with OffsetSDR != OffsetHDR (no offset bias!).
		// SDR headroom (headroom=1.0): weight=-1 -> exp2(-logBoost) ~= 0.2292.
		xmp := "<x:xmpmeta xmlns:x=\"adobe:ns:meta/\"><rdf:RDF xmlns:rdf=\"http://www.w3.org/1999/02/22-rdf-syntax-ns#\"><rdf:Description xmlns:hdrgm=\"http://ns.adobe.com/hdr-gain-map/1.0/\" hdrgm:Version=\"1.0\" hdrgm:GainMapMin=\"0.0\" hdrgm:GainMapMax=\"3.0\" hdrgm:Gamma=\"2.0\" hdrgm:OffsetSDR=\"0.015625\" hdrgm:OffsetHDR=\"0.0\" hdrgm:HDRCapacityMin=\"0.0\" hdrgm:HDRCapacityMax=\"3.0\" hdrgm:BaseRenditionIsHDR=\"True\"/></rdf:RDF></x:xmpmeta>\x00\x00\x00"
		gm := injectJPEGSegments(encodeJPEGBytes(t, uhdrSolidGray(16, 8, 128), 100), makeXMPApp1(xmp))
		uhdr := buildUltraHDRMPF(baseWhite, gm, false)

		// Default headroom=0 -> weight=0 -> exact base 1.0 (no OffsetSDR - OffsetHDR bias).
		hdrFull, err := render3d.DecodeUltraHDRBytes(uhdr)
		if err != nil {
			t.Fatalf("Adobe XMP BaseRenditionIsHDR full: %v", err)
		}
		if !(math.Abs(float64(hdrFull.At(4, 4)[0])-1.0) <= 1e-3) {
			t.Fatalf("Adobe XMP BaseRenditionIsHDR full = %v, want exact ~1.0 (no offset bias)", hdrFull.At(4, 4)[0])
		}
		// Headroom=1.0 (SDR) -> (1.0 + 0.0) * exp2(-3.0 * sqrt(128/255)) - 1/64
		wantSDR := math.Exp2(-3.0*math.Sqrt(128.0/255.0)) - 1.0/64.0
		hdrSDR, err := render3d.DecodeUltraHDRBytesWithOptions(uhdr, render3d.UltraHDROptions{DisplayHDRHeadroom: 1.0})
		if err != nil {
			t.Fatalf("Adobe XMP BaseRenditionIsHDR SDR headroom: %v", err)
		}
		if !(math.Abs(float64(hdrSDR.At(4, 4)[0])-wantSDR) <= 0.03) {
			t.Fatalf("Adobe XMP BaseRenditionIsHDR SDR = %v, want ~%v", hdrSDR.At(4, 4)[0], wantSDR)
		}

		// ISO/TS 21496-1: baseHeadroom=3, altHeadroom=0, gain_map_min=-3, gain_map_max=0 (base->alt direction), Gamma=2.0.
		iso := makeISO21496App2(false, 3.0, 0.0, [3]float64{-3.0}, [3]float64{0.0}, [3]float64{2.0}, [3]float64{0}, [3]float64{0})
		uhdrISO := buildUltraHDRMPF(baseWhite, injectJPEGSegments(encodeJPEGBytes(t, uhdrSolidGray(16, 8, 0), 100), iso), false)
		isoFull, err := render3d.DecodeUltraHDRBytes(uhdrISO)
		if err != nil {
			t.Fatalf("ISO BaseRenditionIsHDR full: %v", err)
		}
		if !(math.Abs(float64(isoFull.At(4, 4)[0])-1.0) <= 1e-3) {
			t.Fatalf("ISO BaseRenditionIsHDR full = %v, want ~1.0", isoFull.At(4, 4)[0])
		}
		isoSDR, err := render3d.DecodeUltraHDRBytesWithOptions(uhdrISO, render3d.UltraHDROptions{DisplayHDRHeadroom: 1.0})
		if err != nil {
			t.Fatalf("ISO BaseRenditionIsHDR SDR: %v", err)
		}
		if !(math.Abs(float64(isoSDR.At(4, 4)[0])-0.125) <= 0.03) {
			t.Fatalf("ISO BaseRenditionIsHDR SDR = %v, want ~0.125", isoSDR.At(4, 4)[0])
		}
	})

	t.Run("Weight zero with asymmetric offsets and degenerate capacity", func(t *testing.T) {
		// OffsetSDR=0.25, OffsetHDR=0.0; DisplayHDRHeadroom=1.0 (weight=0) must return exact base 1.0 (not 1.25!).
		xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:Version="1.0" hdrgm:GainMapMax="3.0" hdrgm:OffsetSDR="0.25" hdrgm:OffsetHDR="0.0" hdrgm:HDRCapacityMin="0.0" hdrgm:HDRCapacityMax="3.0"/></rdf:RDF></x:xmpmeta>`
		gm := injectJPEGSegments(gainMaxGray, makeXMPApp1(xmp))
		uhdr := buildUltraHDRMPF(baseWhite, gm, false)
		sdrOut, err := render3d.DecodeUltraHDRBytesWithOptions(uhdr, render3d.UltraHDROptions{DisplayHDRHeadroom: 1.0})
		if err != nil {
			t.Fatalf("weight=0: %v", err)
		}
		if !(math.Abs(float64(sdrOut.At(4, 4)[0])-1.0) <= 1e-3) {
			t.Fatalf("weight=0 with asymmetric offsets = %v, want 1.0", sdrOut.At(4, 4)[0])
		}

		// Degenerate HDRCapacityMin == HDRCapacityMax == 0 -> weight = 0 -> base unchanged.
		xmpDegen := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:Version="1.0" hdrgm:GainMapMax="3.0" hdrgm:HDRCapacityMin="0.0" hdrgm:HDRCapacityMax="0.0"/></rdf:RDF></x:xmpmeta>`
		uhdrDegen := buildUltraHDRMPF(baseWhite, injectJPEGSegments(gainMaxGray, makeXMPApp1(xmpDegen)), false)
		degenOut, err := render3d.DecodeUltraHDRBytes(uhdrDegen)
		if err != nil {
			t.Fatalf("degenerate capacity: %v", err)
		}
		if !(math.Abs(float64(degenOut.At(4, 4)[0])-1.0) <= 1e-3) {
			t.Fatalf("degenerate capacity = %v, want 1.0", degenOut.At(4, 4)[0])
		}
	})

	t.Run("Container Directory sequential padding with trailing MotionPhoto and post-EOI multi-JPEG fallback", func(t *testing.T) {
		secXMP := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:Version="1.0" hdrgm:GainMapMax="2.0" hdrgm:OffsetSDR="0" hdrgm:OffsetHDR="0"/></rdf:RDF></x:xmpmeta>`
		gm := injectJPEGSegments(gainMaxGray, makeXMPApp1(secXMP))
		const primaryPadding = 16
		motionPhoto := []byte("ftypmp42-fake-trailing-motion-photo-video-payload-1234567890")
		primXMP := fmt.Sprintf(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:Container="http://ns.google.com/photos/1.0/container/" xmlns:Item="http://ns.google.com/photos/1.0/container/item/"><Container:Directory><rdf:Seq><rdf:li rdf:parseType="Resource"><Container:Item Item:Semantic="Primary" Item:Mime="image/jpeg" Item:Padding="%d"/></rdf:li><rdf:li rdf:parseType="Resource"><Container:Item Item:Semantic="GainMap" Item:Mime="image/jpeg" Item:Length="%d"/></rdf:li><rdf:li rdf:parseType="Resource"><Container:Item Item:Semantic="MotionPhoto" Item:Mime="video/mp4" Item:Length="%d"/></rdf:li></rdf:Seq></Container:Directory></rdf:Description></rdf:RDF></x:xmpmeta>`, primaryPadding, len(gm), len(motionPhoto))
		var full bytes.Buffer
		full.Write(injectJPEGSegments(baseWhite, makeXMPApp1(primXMP)))
		full.Write(make([]byte, primaryPadding))
		full.Write(gm)
		full.Write(motionPhoto)

		hdr, err := render3d.DecodeUltraHDRBytes(full.Bytes())
		if err != nil {
			t.Fatalf("Container:Directory with Padding+MotionPhoto: %v", err)
		}
		if !(math.Abs(float64(hdr.At(4, 4)[0])-4.0) <= 0.1) {
			t.Fatalf("Container:Directory HDR = %v, want ~4.0", hdr.At(4, 4)[0])
		}

		// Post-EOI multi-JPEG fallback: an unrelated secondary JPEG (e.g. depth map) precedes the actual GainMap JPEG.
		dummyDepth := encodeJPEGBytes(t, uhdrSolidGray(4, 4, 64), 90)
		var multi bytes.Buffer
		multi.Write(baseWhite)
		multi.Write(dummyDepth)
		multi.Write(gm)
		hdrMulti, err := render3d.DecodeUltraHDRBytes(multi.Bytes())
		if err != nil {
			t.Fatalf("post-EOI multi-JPEG fallback: %v", err)
		}
		if !(math.Abs(float64(hdrMulti.At(4, 4)[0])-4.0) <= 0.1) {
			t.Fatalf("post-EOI multi-JPEG HDR = %v, want ~4.0", hdrMulti.At(4, 4)[0])
		}
	})

	t.Run("Container Directory fallback without MPF and IBL pipeline integration", func(t *testing.T) {
		secXMP := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:Version="1.0" hdrgm:GainMapMax="2.0" hdrgm:OffsetSDR="0" hdrgm:OffsetHDR="0"/></rdf:RDF></x:xmpmeta>`
		gm := injectJPEGSegments(gainMaxGray, makeXMPApp1(secXMP))
		primXMP := fmt.Sprintf(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:Container="http://ns.google.com/photos/1.0/container/" xmlns:Item="http://ns.google.com/photos/1.0/container/item/"><Container:Directory><rdf:Seq><rdf:li rdf:parseType="Resource"><Container:Item Item:Semantic="Primary" Item:Mime="image/jpeg"/></rdf:li><rdf:li rdf:parseType="Resource"><Container:Item Item:Semantic="GainMap" Item:Mime="image/jpeg" Item:Length="%d"/></rdf:li></rdf:Seq></Container:Directory></rdf:Description></rdf:RDF></x:xmpmeta>`, len(gm))
		uhdr := append(injectJPEGSegments(baseWhite, makeXMPApp1(primXMP)), gm...)

		// DecodeHDR auto-detects UltraHDR JPEG and feeds CubemapFromHDR + SH + Prefilter + UploadCubemapHDR.
		hdrViaAuto, err := render3d.DecodeHDR(bytes.NewReader(uhdr))
		if err != nil {
			t.Fatalf("DecodeHDR auto-detect UltraHDR: %v", err)
		}
		if got := hdrViaAuto.At(0, 0); !(math.Abs(float64(got[0])-4.0) <= 0.1) {
			t.Fatalf("DecodeHDR auto UltraHDR = %v, want ~4.0", got)
		}

		cube, err := render3d.CubemapFromHDR(bytes.NewReader(uhdr), 8)
		if err != nil {
			t.Fatalf("CubemapFromHDR(UltraHDR): %v", err)
		}
		if _, err := render3d.ComputeIrradianceSHHDR(cube); err != nil {
			t.Fatalf("ComputeIrradianceSHHDR: %v", err)
		}
		pref, err := render3d.PrefilterEnvironmentHDR(cube, render3d.PrefilterOptions{BaseSize: 8, MipLevels: 3, SampleCount: 8})
		if err != nil {
			t.Fatalf("PrefilterEnvironmentHDR: %v", err)
		}
		sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
		t.Cleanup(sr.Close)
		gpuCube, err := render3d.UploadCubemapHDR(nil, sr.Device(), pref, render3d.CubemapUpload{Label: "ultrahdr-ibl"})
		if err != nil {
			t.Fatalf("UploadCubemapHDR: %v", err)
		}
		defer gpuCube.Close()
		if gpuCube.Format() != gpu.FormatRGBA16Float {
			t.Fatalf("IBL cubemap format = %s, want RGBA16Float", gpuCube.Format())
		}
	})
}

func TestDecodeUltraHDRRejectsMalformedAndAdversarial(t *testing.T) {
	baseWhite := encodeJPEGBytes(t, uhdrSolidNRGBA(8, 8, color.NRGBA{255, 255, 255, 255}), 90)
	gainGray := encodeJPEGBytes(t, uhdrSolidGray(8, 8, 200), 90)

	if _, err := render3d.DecodeUltraHDR(nil); !errors.Is(err, render3d.ErrInvalidCubemap) {
		t.Fatalf("nil reader: err = %v", err)
	}
	if render3d.IsUltraHDR(baseWhite) {
		t.Fatal("plain SDR JPEG reported as UltraHDR")
	}
	if _, err := render3d.DecodeUltraHDRBytes(baseWhite); !errors.Is(err, render3d.ErrInvalidCubemap) {
		t.Fatalf("plain SDR JPEG: err = %v, want ErrInvalidCubemap", err)
	}

	makeBadXMP := func(xmp string) []byte {
		gm := injectJPEGSegments(gainGray, makeXMPApp1(xmp))
		return buildUltraHDRMPF(baseWhite, gm, false)
	}

	badCases := map[string][]byte{
		"empty":            nil,
		"not jpeg":         []byte("not a jpeg"),
		"no metadata":      buildUltraHDRMPF(baseWhite, gainGray, false),
		"zero gamma":       makeBadXMP(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:GainMapMax="3.0" hdrgm:Gamma="0"/></rdf:RDF></x:xmpmeta>`),
		"nan gamma":        makeBadXMP(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:GainMapMax="3.0" hdrgm:Gamma="NaN"/></rdf:RDF></x:xmpmeta>`),
		"overflow gainmax": makeBadXMP(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:GainMapMax="2000.0"/></rdf:RDF></x:xmpmeta>`),
		"max < min":        makeBadXMP(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:GainMapMin="4.0" hdrgm:GainMapMax="2.0"/></rdf:RDF></x:xmpmeta>`),
		"bad version":      makeBadXMP(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:Version="9.9" hdrgm:GainMapMax="2.0"/></rdf:RDF></x:xmpmeta>`),
		"xxe doctype":      makeBadXMP(`<!DOCTYPE foo [<!ENTITY xxe "boom">]><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:GainMapMax="2.0"/></rdf:RDF></x:xmpmeta>`),
		"seq > 3 items":    makeBadXMP(`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/"><hdrgm:GainMapMax><rdf:Seq><rdf:li>1</rdf:li><rdf:li>2</rdf:li><rdf:li>3</rdf:li><rdf:li>4</rdf:li></rdf:Seq></hdrgm:GainMapMax></rdf:Description></rdf:RDF></x:xmpmeta>`),
		"mid-stream SOI":   []byte{0xFF, 0xD8, 0xFF, 0xD8, 0xFF, 0xD9},
		"iso zero denom": func() []byte {
			iso := makeISO21496App2(false, 0, 2, [3]float64{0}, [3]float64{2}, [3]float64{1}, [3]float64{0}, [3]float64{0})
			// Corrupt baseHeadroom denominator to 0 (offset: 2 marker + 2 len + 28 prefix + 4 ver + 1 flags + 4 num = 41).
			binary.BigEndian.PutUint32(iso[41:45], 0)
			return buildUltraHDRMPF(baseWhite, injectJPEGSegments(gainGray, iso), false)
		}(),
	}

	for name, data := range badCases {
		t.Run(name, func(t *testing.T) {
			if _, err := render3d.DecodeUltraHDRBytes(data); !errors.Is(err, render3d.ErrInvalidCubemap) {
				t.Fatalf("err = %v, want ErrInvalidCubemap", err)
			}
		})
	}

	// Forged huge SOF dimensions inside primary JPEG must fail before allocating pixels.
	t.Run("forged huge SOF dimensions", func(t *testing.T) {
		forged := bytes.Clone(baseWhite)
		// Locate SOF0 (0xFF 0xC0) and overwrite height/width to 16000x16000.
		idx := bytes.Index(forged, []byte{0xFF, 0xC0})
		if idx < 0 || idx+9 >= len(forged) {
			t.Fatal("SOF0 marker not found in base JPEG")
		}
		binary.BigEndian.PutUint16(forged[idx+5:idx+7], 16000)
		binary.BigEndian.PutUint16(forged[idx+7:idx+9], 16000)
		xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:GainMapMax="2.0"/></rdf:RDF></x:xmpmeta>`
		uhdr := buildUltraHDRMPF(forged, injectJPEGSegments(gainGray, makeXMPApp1(xmp)), false)

		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := render3d.DecodeUltraHDRBytes(uhdr)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, render3d.ErrInvalidCubemap) {
			t.Fatalf("forged SOF err = %v, want ErrInvalidCubemap", err)
		}
		if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 {
			t.Fatalf("forged SOF allocated %d bytes before failing", grew)
		}
	})

	// Container padding (e.g. 2 MiB trailing bytes) must NOT bypass independent per-JPEG expansion ratio checks.
	t.Run("container padding does not bypass expansion ratio", func(t *testing.T) {
		forged := bytes.Clone(baseWhite)
		idx := bytes.Index(forged, []byte{0xFF, 0xC0})
		if idx < 0 || idx+9 >= len(forged) {
			t.Fatal("SOF0 marker not found in base JPEG")
		}
		// 4096x4096 (16M pixels -> 256 MiB est) passes validateHDRDimensions (<=64M) but exceeds 512x of ~600-byte primary JPEG!
		binary.BigEndian.PutUint16(forged[idx+5:idx+7], 4096)
		binary.BigEndian.PutUint16(forged[idx+7:idx+9], 4096)
		xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:GainMapMax="2.0"/></rdf:RDF></x:xmpmeta>`
		uhdr := buildUltraHDRMPF(forged, injectJPEGSegments(gainGray, makeXMPApp1(xmp)), false)
		// Append 2 MiB of trailing padding (would make 2 MiB * 512 = 1 GiB > 256 MiB if checked against len(data)).
		padded := append(uhdr, make([]byte, 2<<20)...)

		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, err := render3d.DecodeUltraHDRBytes(padded)
		runtime.ReadMemStats(&after)
		if !errors.Is(err, render3d.ErrInvalidCubemap) {
			t.Fatalf("padded forged SOF err = %v, want ErrInvalidCubemap", err)
		}
		if grew := after.TotalAlloc - before.TotalAlloc; grew > 4<<20 {
			t.Fatalf("padded forged SOF allocated %d bytes before failing", grew)
		}
	})
}

func FuzzDecodeUltraHDR(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0xFF, 0xD8, 0xFF, 0xD9})
	var baseBuf, gainBuf bytes.Buffer
	_ = jpeg.Encode(&baseBuf, uhdrSolidNRGBA(4, 4, color.NRGBA{200, 150, 100, 255}), &jpeg.Options{Quality: 90})
	_ = jpeg.Encode(&gainBuf, uhdrSolidGray(4, 4, 200), &jpeg.Options{Quality: 90})
	xmp := `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description xmlns:hdrgm="http://ns.adobe.com/hdr-gain-map/1.0/" hdrgm:GainMapMax="2.0"/></rdf:RDF></x:xmpmeta>`
	f.Add(buildUltraHDRMPF(baseBuf.Bytes(), injectJPEGSegments(gainBuf.Bytes(), makeXMPApp1(xmp)), false))
	f.Add(buildUltraHDRMPF(baseBuf.Bytes(), injectJPEGSegments(gainBuf.Bytes(), makeISO21496App2(false, 0, 2, [3]float64{0}, [3]float64{2}, [3]float64{1}, [3]float64{0}, [3]float64{0})), true))

	f.Fuzz(func(t *testing.T, data []byte) {
		img, err := render3d.DecodeUltraHDRBytes(data)
		if err != nil {
			if !errors.Is(err, render3d.ErrInvalidCubemap) {
				t.Fatalf("error %v does not wrap ErrInvalidCubemap", err)
			}
			return
		}
		if err := img.Validate(); err != nil {
			t.Fatalf("decoded UltraHDR image failed Validate: %v", err)
		}
	})
}
