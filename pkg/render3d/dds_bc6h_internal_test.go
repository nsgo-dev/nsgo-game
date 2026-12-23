package render3d

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"os"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

type bc6hReference struct {
	signed bool
	mode   string
	block  []byte
	texels [16][3]uint16
}

// loadBC6HReference reads testdata/bc6h/reference.txt, whose header comment says where its decoded texels come from.
func loadBC6HReference(t *testing.T) []bc6hReference {
	t.Helper()
	f, err := os.Open("testdata/bc6h/reference.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var refs []bc6hReference
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1024), 1024)
	for line := 1; sc.Scan(); line++ {
		text := sc.Text()
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		fields := strings.Fields(text)
		if len(fields) != 3+16 {
			t.Fatalf("reference line %d has %d fields, want 19", line, len(fields))
		}
		r := bc6hReference{mode: fields[1]}
		switch fields[0] {
		case "uf16":
		case "sf16":
			r.signed = true
		default:
			t.Fatalf("reference line %d: unknown format %q", line, fields[0])
		}
		if r.block, err = hex.DecodeString(fields[2]); err != nil || len(r.block) != 16 {
			t.Fatalf("reference line %d: bad block %q: %v", line, fields[2], err)
		}
		for i := range 16 {
			raw, err := hex.DecodeString(fields[3+i])
			if err != nil || len(raw) != 6 {
				t.Fatalf("reference line %d: bad texel %q: %v", line, fields[3+i], err)
			}
			for ch := range 3 {
				r.texels[i][ch] = binary.BigEndian.Uint16(raw[ch*2:])
			}
		}
		refs = append(refs, r)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return refs
}

func TestDecodeBC6HBlockMatchesReference(t *testing.T) {
	refs := loadBC6HReference(t)
	covered := map[string]int{}
	for i, r := range refs {
		var got [16][3]uint16
		decodeBC6HBlock(r.block, r.signed, &got)
		if got != r.texels {
			for px := range 16 {
				if got[px] != r.texels[px] {
					t.Errorf("block %d (%s signed=%v %x) texel %d = %04x, want %04x", i, r.mode, r.signed, r.block, px, got[px], r.texels[px])
					break
				}
			}
		}
		format := "uf16"
		if r.signed {
			format = "sf16"
		}
		covered[format+" "+r.mode]++
	}
	for _, format := range []string{"uf16", "sf16"} {
		for _, mode := range []string{"mode1", "mode2", "mode3", "mode4", "mode5", "mode6", "mode7", "mode8", "mode9", "mode10", "mode11", "mode12", "mode13", "mode14", "reserved"} {
			if covered[format+" "+mode] == 0 {
				t.Errorf("reference covers no %s %s block", format, mode)
			}
		}
	}
}

func TestBC6HModeLayoutsFillTheHeader(t *testing.T) {
	for i, m := range bc6hModes {
		bits := m.modeBits
		for _, s := range m.segs {
			bits += int(s.n)
		}
		want := 82
		if m.regions == 1 {
			want = 65
		}
		if bits != want {
			t.Errorf("mode %d header has %d bits, want %d", i+1, bits, want)
		}
	}
}

func TestDecodeDDSBC6HCropsPartialBlocks(t *testing.T) {
	refs := loadBC6HReference(t)
	// Four distinct non-zero blocks laid out 2x2 cover a 6x5 level whose right and bottom blocks are partial.
	var picked []bc6hReference
	for _, r := range refs {
		if !r.signed && r.mode != "reserved" && r.texels[0] != r.texels[15] {
			picked = append(picked, r)
		}
		if len(picked) == 4 {
			break
		}
	}
	var raw []byte
	for _, r := range picked {
		raw = append(raw, r.block...)
	}
	const w, h = 6, 5
	out := decodeDDSBC6H(raw, w, h, false)
	if len(out) != w*h*8 {
		t.Fatalf("decoded %d bytes, want %d", len(out), w*h*8)
	}
	for y := range h {
		for x := range w {
			r := picked[(y/4)*2+x/4]
			want := r.texels[(y%4)*4+x%4]
			off := (y*w + x) * 8
			got := [3]uint16{binary.LittleEndian.Uint16(out[off:]), binary.LittleEndian.Uint16(out[off+2:]), binary.LittleEndian.Uint16(out[off+4:])}
			if got != want || binary.LittleEndian.Uint16(out[off+6:]) != 0x3C00 {
				t.Fatalf("texel (%d,%d) = %04x alpha %04x, want %04x alpha 3c00", x, y, got, binary.LittleEndian.Uint16(out[off+6:]), want)
			}
		}
	}
}

func TestUploadDDSBC6HKeepsSignedHalves(t *testing.T) {
	var ref bc6hReference
	for _, r := range loadBC6HReference(t) {
		if r.signed && r.mode == "mode1" && r.texels[0][0]&0x8000 != 0 {
			ref = r
			break
		}
	}
	if ref.block == nil {
		t.Fatal("reference has no sf16 mode1 block with a negative red texel")
	}
	sr := gpu.NewSoftwareRenderer(1, 1, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	plan, err := planDDSUpload(sr.Device(), DDSFormatBC6HSF16, false, 4, 4, DDSUpload{})
	if err != nil {
		t.Fatal(err)
	}
	if plan.gpuFmt != gpu.FormatRGBA16Float || plan.decodedBytesPerPixel() != 8 {
		t.Fatalf("plan = %s with %d bytes per pixel, want RGBA16Float with 8", plan.gpuFmt, plan.decodedBytesPerPixel())
	}
	data, stride, err := prepareDDSMipBytes(plan, DDSMip{Width: 4, Height: 4, Data: ref.block})
	if err != nil {
		t.Fatal(err)
	}
	if stride != 32 || len(data) != 128 {
		t.Fatalf("prepared %d bytes with stride %d, want 128 with 32", len(data), stride)
	}
	for i, want := range ref.texels {
		for ch := range 3 {
			if got := binary.LittleEndian.Uint16(data[i*8+ch*2:]); got != want[ch] {
				t.Fatalf("texel %d channel %d = %04x, want %04x", i, ch, got, want[ch])
			}
		}
	}
}
