package gltf_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
)

// compressLZFTest compresses src with a minimal spec-compliant LZF encoder
// exercising literals, short back-references, extended (len >= 9) matches, and
// overlapping RLE runs.
func compressLZFTest(src []byte) []byte {
	var out []byte
	var lit []byte
	flushLit := func() {
		for len(lit) > 0 {
			chunk := min(len(lit), 32)
			out = append(out, byte(chunk-1))
			out = append(out, lit[:chunk]...)
			lit = lit[chunk:]
		}
	}

	i := 0
	n := len(src)
	for i < n {
		// Search backward up to 8192 bytes for the longest match (>= 3 bytes).
		bestLen := 0
		bestDist := 0
		maxDist := min(i, 8192)
		maxMatch := min(n-i, 264) // max LZF match = 7 + 255 + 2 = 264
		for dist := 1; dist <= maxDist; dist++ {
			ml := 0
			for ml < maxMatch && src[i-dist+ml] == src[i+ml] {
				ml++
			}
			if ml >= 3 && ml > bestLen {
				bestLen = ml
				bestDist = dist
				if bestLen == maxMatch {
					break
				}
			}
		}
		if bestLen >= 3 {
			flushLit()
			off := bestDist - 1
			rem := bestLen - 2
			if rem < 7 {
				out = append(out, byte((rem<<5)|((off>>8)&0x1f)), byte(off&0xff))
			} else {
				out = append(out, byte((7<<5)|((off>>8)&0x1f)), byte(rem-7), byte(off&0xff))
			}
			i += bestLen
		} else {
			lit = append(lit, src[i])
			i++
		}
	}
	flushLit()
	return out
}

func makeSamplePCDASCII() []byte {
	// Include packed float32 rgb, normal_x/y/z, intensity, a multi-count extra
	// field (tag COUNT 2), a padding '_' field, and one NaN point that should be skipped.
	redBits := uint32(0x00FF0000)
	greenBits := uint32(0x0000FF00)
	redFloat := math.Float32frombits(redBits)
	greenFloat := math.Float32frombits(greenBits)

	return []byte(fmt.Sprintf(`# .PCD v0.7 - Point Cloud Data file format
VERSION 0.7
FIELDS x y z rgb normal_x normal_y normal_z intensity tag _
SIZE 4 4 4 4 4 4 4 4 4 4
TYPE F F F F F F F F I U
COUNT 1 1 1 1 1 1 1 1 2 1
WIDTH 3
HEIGHT 1
VIEWPOINT 1 2 3 0 0 0 1
POINTS 3
DATA ascii
1.5 -2.0 3.25 %.9g 0 1 0 0.75 10 20 0
nan nan nan 0 0 0 0 0 0 0 0
-4.0 5.5 6.0 %.9g 1 0 0 0.25 30 40 0
`, redFloat, greenFloat))
}

func makeSamplePCDBinary() []byte {
	hdr := `VERSION 0.7
FIELDS x y z rgba normal_x normal_y normal_z intensity extra
SIZE 4 4 4 4 4 4 4 4 2
TYPE F F F U F F F F I
COUNT 1 1 1 1 1 1 1 1 2
WIDTH 3
HEIGHT 1
VIEWPOINT 0 0 0 1 0 0 0
POINTS 3
DATA binary
`
	var buf bytes.Buffer
	buf.WriteString(hdr)
	writePt := func(x, y, z float32, rgba uint32, nx, ny, nz, intens float32, e0, e1 int16) {
		_ = binary.Write(&buf, binary.LittleEndian, x)
		_ = binary.Write(&buf, binary.LittleEndian, y)
		_ = binary.Write(&buf, binary.LittleEndian, z)
		_ = binary.Write(&buf, binary.LittleEndian, rgba)
		_ = binary.Write(&buf, binary.LittleEndian, nx)
		_ = binary.Write(&buf, binary.LittleEndian, ny)
		_ = binary.Write(&buf, binary.LittleEndian, nz)
		_ = binary.Write(&buf, binary.LittleEndian, intens)
		_ = binary.Write(&buf, binary.LittleEndian, e0)
		_ = binary.Write(&buf, binary.LittleEndian, e1)
	}
	writePt(1, 2, 3, 0x80FF4020, 0, 1, 0, 0.9, 7, 8)
	writePt(float32(math.NaN()), 0, 0, 0, 0, 0, 0, 0, 0, 0)
	writePt(-1, -2, -3, 0xFF102030, 0, 0, 1, 0.1, 9, 10)
	return buf.Bytes()
}

func makeSamplePCDBinaryCompressed() []byte {
	// 16 points with repeated values to exercise LZF extended back-references & RLE!
	const n = 16
	hdr := fmt.Sprintf(`VERSION 0.7
FIELDS x y z rgb normal_x normal_y normal_z intensity
SIZE 4 4 4 4 4 4 4 4
TYPE F F F U F F F F
COUNT 1 1 1 1 1 1 1 1
WIDTH %d
HEIGHT 1
VIEWPOINT 0 1 2 1 0 0 0
POINTS %d
DATA binary_compressed
`, n, n)

	// Column-major (SoA) layout per PCL binary_compressed spec!
	var soa bytes.Buffer
	for i := range n {
		_ = binary.Write(&soa, binary.LittleEndian, float32(i)*0.5) // x
	}
	for range n {
		_ = binary.Write(&soa, binary.LittleEndian, float32(2.0)) // y (repeated -> RLE!)
	}
	for i := range n {
		_ = binary.Write(&soa, binary.LittleEndian, float32(-i)) // z
	}
	for range n {
		_ = binary.Write(&soa, binary.LittleEndian, uint32(0x00112233)) // rgb
	}
	for range n {
		_ = binary.Write(&soa, binary.LittleEndian, float32(0)) // nx
	}
	for range n {
		_ = binary.Write(&soa, binary.LittleEndian, float32(1)) // ny
	}
	for range n {
		_ = binary.Write(&soa, binary.LittleEndian, float32(0)) // nz
	}
	for i := range n {
		_ = binary.Write(&soa, binary.LittleEndian, float32(i)/float32(n)) // intensity
	}

	raw := soa.Bytes()
	comp := compressLZFTest(raw)

	var out bytes.Buffer
	out.WriteString(hdr)
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(comp)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(raw)))
	out.Write(comp)
	return out.Bytes()
}

func TestLoadPCDAllEncodingsAndFields(t *testing.T) {
	t.Run("ascii", func(t *testing.T) {
		data := makeSamplePCDASCII()
		doc, err := gltf.LoadPCDBytes(data)
		if err != nil {
			t.Fatalf("LoadPCDBytes(ascii): %v", err)
		}
		if _, err := gltf.LoadPCD(bytes.NewReader(data)); err != nil {
			t.Fatalf("LoadPCD(ascii): %v", err)
		}
		fsys := fstest.MapFS{"scans/cloud.PCD": {Data: data}}
		if _, err := gltf.LoadModelFS(fsys, "scans/cloud.PCD"); err != nil {
			t.Fatalf("LoadModelFS(.PCD): %v", err)
		}

		prim := doc.Meshes[0].Primitives[0]
		if prim.Mode != gltf.ModePoints {
			t.Fatalf("mode = %d, want ModePoints", prim.Mode)
		}
		// 3 points declared, 1 NaN skipped -> 2 finite points.
		if len(prim.Positions) != 2 {
			t.Fatalf("len(Positions) = %d, want 2", len(prim.Positions))
		}
		if prim.Positions[0].X != 1.5 || prim.Positions[0].Y != -2.0 || prim.Positions[0].Z != 3.25 {
			t.Errorf("pos[0] = %v", prim.Positions[0])
		}
		if len(prim.Colors0) != 2 || !(prim.Colors0[0].X >= 0.99) || prim.Colors0[0].W != 1 || !(prim.Colors0[1].Y >= 0.99) {
			t.Errorf("unexpected colors: %+v", prim.Colors0)
		}
		if len(prim.Normals) != 2 || prim.Normals[0].Y != 1 || prim.Normals[1].X != 1 {
			t.Errorf("unexpected normals: %+v", prim.Normals)
		}
		intens, ok := prim.Custom["_intensity"]
		if !ok || len(intens.Data) != 2 || intens.Data[0] != 0.75 || intens.Data[1] != 0.25 {
			t.Errorf("unexpected _intensity: ok=%v attr=%+v", ok, intens)
		}
	})

	t.Run("binary", func(t *testing.T) {
		doc, err := gltf.LoadPCDBytes(makeSamplePCDBinary())
		if err != nil {
			t.Fatalf("LoadPCDBytes(binary): %v", err)
		}
		prim := doc.Meshes[0].Primitives[0]
		if len(prim.Positions) != 2 {
			t.Fatalf("len(Positions) = %d, want 2", len(prim.Positions))
		}
		// rgba 0x80FF4020 -> R=255, G=64, B=32, A=128
		c0 := prim.Colors0[0]
		if !(math.Abs(float64(c0.X-1)) <= 1e-3) || !(math.Abs(float64(c0.Y-64.0/255.0)) <= 1e-3) ||
			!(math.Abs(float64(c0.Z-32.0/255.0)) <= 1e-3) || !(math.Abs(float64(c0.W-128.0/255.0)) <= 1e-3) {
			t.Errorf("binary rgba[0] = %v", c0)
		}
	})

	t.Run("binary_compressed_lzf_soa", func(t *testing.T) {
		doc, err := gltf.LoadPCDBytes(makeSamplePCDBinaryCompressed())
		if err != nil {
			t.Fatalf("LoadPCDBytes(binary_compressed): %v", err)
		}
		prim := doc.Meshes[0].Primitives[0]
		if len(prim.Positions) != 16 {
			t.Fatalf("len(Positions) = %d, want 16", len(prim.Positions))
		}
		for i := range 16 {
			p := prim.Positions[i]
			if p.X != float32(i)*0.5 || p.Y != 2.0 || p.Z != float32(-i) {
				t.Fatalf("point %d pos = %v, want (%v, 2, %v)", i, p, float32(i)*0.5, float32(-i))
			}
			if prim.Normals[i].Y != 1 {
				t.Fatalf("point %d normal = %v, want (0,1,0)", i, prim.Normals[i])
			}
			c := prim.Colors0[i]
			if !(math.Abs(float64(c.X-0x11/255.0)) <= 1e-3) || !(math.Abs(float64(c.Y-0x22/255.0)) <= 1e-3) || !(math.Abs(float64(c.Z-0x33/255.0)) <= 1e-3) || c.W != 1 {
				t.Fatalf("point %d color = %v", i, c)
			}
		}
	})
	t.Run("binary_compressed_with_underscore_padding_fields", func(t *testing.T) {
		// Real PCL binary_compressed files declare "_" padding fields in header
		// (e.g. 16-byte SSE alignment) but omit "_" columns from the LZF SoA payload.
		const n = 4
		hdr := `VERSION 0.7
FIELDS x y z _ rgb _
SIZE 4 4 4 4 4 4
TYPE F F F U U U
COUNT 1 1 1 1 1 3
WIDTH 4
HEIGHT 1
POINTS 4
DATA binary_compressed
`
		var soa bytes.Buffer
		for i := range n {
			_ = binary.Write(&soa, binary.LittleEndian, float32(i+1))
		}
		for i := range n {
			_ = binary.Write(&soa, binary.LittleEndian, float32(i+10))
		}
		for i := range n {
			_ = binary.Write(&soa, binary.LittleEndian, float32(i+100))
		}
		for range n {
			_ = binary.Write(&soa, binary.LittleEndian, uint32(0x00FF8040))
		}
		raw := soa.Bytes()
		comp := compressLZFTest(raw)
		var buf bytes.Buffer
		buf.WriteString(hdr)
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(comp)))
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(raw)))
		buf.Write(comp)

		doc, err := gltf.LoadPCDBytes(buf.Bytes())
		if err != nil {
			t.Fatalf("LoadPCDBytes(binary_compressed with _ padding): %v", err)
		}
		prim := doc.Meshes[0].Primitives[0]
		if len(prim.Positions) != n || prim.Positions[3].X != 4 || prim.Positions[3].Y != 13 || prim.Positions[3].Z != 103 {
			t.Fatalf("unexpected positions: %+v", prim.Positions)
		}
		if len(prim.Colors0) != n || !(prim.Colors0[0].X >= 0.99) || !(math.Abs(float64(prim.Colors0[0].Y-128.0/255.0)) <= 1e-3) {
			t.Fatalf("unexpected colors: %+v", prim.Colors0)
		}
	})

	t.Run("ascii_organized_scan_nan_rgb_skipped", func(t *testing.T) {
		scan := []byte("VERSION 0.7\nFIELDS x y z rgb\nSIZE 4 4 4 4\nTYPE F F F F\nWIDTH 2\nHEIGHT 1\nPOINTS 2\nDATA ascii\nnan nan nan -nan\n1 2 3 0\n")
		doc, err := gltf.LoadPCDBytes(scan)
		if err != nil {
			t.Fatalf("LoadPCDBytes(organized nan -nan): %v", err)
		}
		if got := len(doc.Meshes[0].Primitives[0].Positions); got != 1 {
			t.Fatalf("len(Positions) = %d, want 1", got)
		}
	})
}

func TestLoadPCDRejectsMalformedAndAdversarial(t *testing.T) {
	t.Run("empty_and_missing_fields", func(t *testing.T) {
		if _, err := gltf.LoadPCDBytes(nil); err == nil {
			t.Fatal("expected error on empty input")
		}
		if _, err := gltf.LoadPCD(nil); err == nil {
			t.Fatal("expected error on nil reader")
		}
	})

	t.Run("truncated_huge_points_bounded_alloc", func(t *testing.T) {
		for _, enc := range []string{"ascii", "binary", "binary_compressed"} {
			hdr := []byte("VERSION 0.7\nFIELDS x y z rgb normal_x normal_y normal_z intensity\nSIZE 4 4 4 4 4 4 4 4\nTYPE F F F U F F F F\nWIDTH 1000000\nHEIGHT 1\nPOINTS 1000000\nDATA " + enc + "\n")
			fuzztest.CheckAlloc(t, "LoadPCDBytes/"+enc, len(hdr), 1024, 1<<20, func() {
				if _, err := gltf.LoadPCDBytes(hdr); err == nil {
					t.Errorf("expected error for truncated huge %s PCD", enc)
				}
			})
		}
	})

	t.Run("width_height_mismatch_and_overflow", func(t *testing.T) {
		bad := "VERSION 0.7\nFIELDS x y z\nSIZE 4 4 4\nTYPE F F F\nWIDTH 4\nHEIGHT 2\nPOINTS 5\nDATA ascii\n"
		if _, err := gltf.LoadPCDBytes([]byte(bad)); err == nil {
			t.Fatal("expected error on WIDTH*HEIGHT != POINTS")
		}
		ovf := "VERSION 0.7\nFIELDS x y z\nSIZE 4 4 4\nTYPE F F F\nWIDTH 3000000\nHEIGHT 3000000\nDATA binary\n"
		if _, err := gltf.LoadPCDBytes([]byte(ovf)); err == nil {
			t.Fatal("expected error on WIDTH*HEIGHT limit/overflow")
		}
	})

	t.Run("lzf_bomb_and_corrupt_backref", func(t *testing.T) {
		hdr := "VERSION 0.7\nFIELDS x y z\nSIZE 4 4 4\nTYPE F F F\nWIDTH 1\nHEIGHT 1\nPOINTS 1\nDATA binary_compressed\n"
		var bomb bytes.Buffer
		bomb.WriteString(hdr)
		_ = binary.Write(&bomb, binary.LittleEndian, uint32(4))
		_ = binary.Write(&bomb, binary.LittleEndian, uint32(1<<30)) // mismatched huge uncompressed size
		bomb.Write([]byte{0, 0, 0, 0})
		if _, err := gltf.LoadPCDBytes(bomb.Bytes()); err == nil {
			t.Fatal("expected error on LZF size mismatch bomb")
		}

		// Back-reference before start of output (op=0, ctrl=0x20, off=0 -> ref = -1).
		var badRef bytes.Buffer
		badRef.WriteString(hdr)
		_ = binary.Write(&badRef, binary.LittleEndian, uint32(2))
		_ = binary.Write(&badRef, binary.LittleEndian, uint32(12))
		badRef.Write([]byte{0x20, 0x00})
		if _, err := gltf.LoadPCDBytes(badRef.Bytes()); err == nil || !strings.Contains(err.Error(), "LZF") {
			t.Fatalf("expected LZF back-reference error, got %v", err)
		}
	})

	t.Run("all_nan_rejected", func(t *testing.T) {
		allNaN := "VERSION 0.7\nFIELDS x y z\nSIZE 4 4 4\nTYPE F F F\nWIDTH 1\nHEIGHT 1\nPOINTS 1\nDATA ascii\nnan nan nan\n"
		if _, err := gltf.LoadPCDBytes([]byte(allNaN)); err == nil {
			t.Fatal("expected error when all points are NaN")
		}
	})
}

func FuzzLoadPCD(f *testing.F) {
	f.Add(makeSamplePCDASCII())
	f.Add(makeSamplePCDBinary())
	f.Add(makeSamplePCDBinaryCompressed())
	f.Add([]byte{})
	f.Add([]byte("VERSION 0.7\nFIELDS x y z\nSIZE 4 4 4\nTYPE F F F\nWIDTH 1\nHEIGHT 1\nPOINTS 1\nDATA binary_compressed\n\x02\x00\x00\x00\x0c\x00\x00\x00\x20\x00"))

	f.Fuzz(func(t *testing.T, data []byte) {
		var (
			doc *gltf.Document
			err error
		)
		fuzztest.CheckAlloc(t, "LoadPCDBytes", len(data), 1024, 16<<20, func() {
			doc, err = gltf.LoadPCDBytes(data)
		})
		if err != nil || doc == nil {
			return
		}
		_ = doc.ComputeWorldMatrices()
	})
}
