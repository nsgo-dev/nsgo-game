package meshopt

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"math"
	"math/rand/v2"
	"testing"
)

func TestEncodeVertexBufferMatchesReferenceV0(t *testing.T) {
	got, err := EncodeVertexBuffer(refVertexBytes(), 4, 12, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, vertexDataV0) {
		t.Fatalf("encoded %x, want meshoptimizer's %x", got, vertexDataV0)
	}
}

// vertexInputs returns attribute-like buffers: smooth quantized values, constant columns, float positions and noise, so every control code and channel transform is exercised.
func vertexInputs(rng *rand.Rand, count, size int) map[string][]byte {
	smooth := make([]byte, count*size)
	floats := make([]byte, count*size)
	noise := make([]byte, count*size)
	constant := make([]byte, count*size)
	for i := 0; i < count; i++ {
		for k := 0; k < size; k += 4 {
			binary.LittleEndian.PutUint32(smooth[i*size+k:], uint32(i*(k+1)+rng.IntN(3)))
			f := float32(float32(i%97)*0.37) - float32(k)
			binary.LittleEndian.PutUint32(floats[i*size+k:], math.Float32bits(f))
			binary.LittleEndian.PutUint32(noise[i*size+k:], rng.Uint32())
			binary.LittleEndian.PutUint32(constant[i*size+k:], uint32(k)*0x01010101)
		}
	}
	return map[string][]byte{"smooth": smooth, "floats": floats, "noise": noise, "constant": constant}
}

func TestEncodeVertexBufferRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	for _, size := range []int{4, 8, 12, 16, 20, 32, 64, 256} {
		for _, count := range []int{0, 1, 2, 15, 16, 17, 255, 256, 257, 1000} {
			for name, src := range vertexInputs(rng, count, size) {
				for version := 0; version <= 1; version++ {
					enc, err := EncodeVertexBuffer(src, count, size, version)
					if err != nil {
						t.Fatalf("%s size %d count %d v%d: %v", name, size, count, version, err)
					}
					dst := make([]byte, count*size)
					if err := DecodeVertexBuffer(dst, count, size, enc); err != nil {
						t.Fatalf("%s size %d count %d v%d: decode: %v", name, size, count, version, err)
					}
					if !bytes.Equal(dst, src) {
						t.Fatalf("%s size %d count %d v%d: round trip differs", name, size, count, version)
					}
				}
			}
		}
	}
}

func TestEncodeVertexBufferCompresses(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	src := vertexInputs(rng, 4096, 12)["smooth"]
	for version := 0; version <= 1; version++ {
		enc, err := EncodeVertexBuffer(src, 4096, 12, version)
		if err != nil {
			t.Fatal(err)
		}
		if len(enc) > len(src)/2 {
			t.Fatalf("v%d: %d bytes from %d, want at most half", version, len(enc), len(src))
		}
	}
}

func TestEncodeVertexBufferRejectsLayout(t *testing.T) {
	for _, tc := range []struct{ count, size, version int }{{1, 6, 0}, {1, 260, 0}, {-1, 4, 0}, {1, 4, 2}, {2, 4, 0}} {
		if _, err := EncodeVertexBuffer(make([]byte, 4), tc.count, tc.size, tc.version); err != ErrLayout {
			t.Fatalf("%+v: got %v, want ErrLayout", tc, err)
		}
	}
}

func indexBytes(idx []uint32, size int) []byte {
	out := make([]byte, len(idx)*size)
	for i, v := range idx {
		writeIndex(out, i, size, v)
	}
	return out
}

// gridTriangles returns a w by h grid of quads as triangles, the vertex order a mesh optimizer leaves.
func gridTriangles(w, h int) []uint32 {
	var idx []uint32
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			a := uint32(y*(w+1) + x)
			b, c, d := a+1, a+uint32(w+1), a+uint32(w+2)
			idx = append(idx, a, c, b, b, c, d)
		}
	}
	return idx
}

// joinedPieces returns n grids of different sizes joined into one list, each numbering its vertices from 0 in order of first use, so every piece starts at (0, 1, 2).
func joinedPieces(n int) (joined []uint32, pieces [][]uint32) {
	for p := 0; p < n; p++ {
		piece := gridTriangles(6+p%5, 4+p%3)
		ids := map[uint32]uint32{}
		for i, v := range piece {
			if _, ok := ids[v]; !ok {
				ids[v] = uint32(len(ids))
			}
			piece[i] = ids[v]
		}
		pieces = append(pieces, piece)
		joined = append(joined, piece...)
	}
	return joined, pieces
}

func sameTrianglesUpToRotation(got, want []uint32) bool {
	if len(got) != len(want) {
		return false
	}
	for i := 0; i < len(want); i += 3 {
		g, w := got[i:i+3], want[i:i+3]
		if !(g[0] == w[0] && g[1] == w[1] && g[2] == w[2]) &&
			!(g[0] == w[1] && g[1] == w[2] && g[2] == w[0]) &&
			!(g[0] == w[2] && g[1] == w[0] && g[2] == w[1]) {
			return false
		}
	}
	return true
}

func TestEncodeIndexBufferRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	random := make([]uint32, 3*500)
	for i := range random {
		random[i] = uint32(rng.IntN(300))
	}
	large := make([]uint32, 3*64)
	for i := range large {
		large[i] = uint32(rng.IntN(1 << 30))
	}
	repeat := []uint32{0, 1, 2, 2, 1, 0, 0, 1, 2, 5, 5, 5, 0, 0, 0, 7, 3, 1}
	joined, _ := joinedPieces(8)
	cases := map[string][]uint32{
		"empty":  nil,
		"grid":   gridTriangles(40, 30),
		"random": random,
		"large":  large,
		"repeat": repeat,
		"tricky": {0, 1, 2, 2, 1, 3, 0, 1, 2, 2, 1, 5, 2, 1, 4},
		"fans":   {0, 1, 2, 0, 2, 3, 0, 3, 4, 0, 4, 5, 9, 8, 7, 100, 101, 102, 101, 100, 50},
		"joined": joined,
		// After the restart, 3 is both the next vertex and a FIFO entry of the first piece, and 9 is only a FIFO entry.
		"stale": {0, 1, 2, 3, 4, 5, 9, 4, 3, 0, 1, 2, 2, 1, 3, 9, 4, 3, 3, 4, 5, 0, 1, 2, 0, 1, 2},
		// The index that fills an empty FIFO.
		"max": {0, 1, 2, 3, 4, 5, 0, 1, 2, 7, 9, math.MaxUint32, 2, 1, math.MaxUint32},
	}
	for name, idx := range cases {
		for _, size := range []int{2, 4} {
			if size == 2 && (name == "large" || name == "max") {
				continue
			}
			enc, err := EncodeIndexBuffer(indexBytes(idx, size), len(idx), size)
			if err != nil {
				t.Fatalf("%s/%d: %v", name, size, err)
			}
			dst := make([]byte, len(idx)*size)
			if err := DecodeIndexBuffer(dst, len(idx), size, enc); err != nil {
				t.Fatalf("%s/%d: decode: %v", name, size, err)
			}
			if got := indicesFromBytes(dst, size); !sameTrianglesUpToRotation(got, idx) {
				t.Fatalf("%s/%d: decoded %v, want %v up to rotation", name, size, got, idx)
			}
		}
	}
	grid := gridTriangles(40, 30)
	enc, _ := EncodeIndexBuffer(indexBytes(grid, 4), len(grid), 4)
	if len(enc) > len(grid) {
		t.Fatalf("grid: %d bytes for %d indices, want at most one byte per index", len(enc), len(grid))
	}
}

func TestEncodeIndexBufferRestartMatchesReference(t *testing.T) {
	idx := []uint32{0, 1, 2, 2, 1, 3, 4, 5, 6, 0, 1, 2, 2, 1, 3, 4, 5, 6}
	want := append([]byte{0xe1, 0xf0, 0x10, 0xf0, 0xfe, 0x10, 0xf0, 0x00}, codeAux[:]...)
	for _, size := range []int{2, 4} {
		got, err := EncodeIndexBuffer(indexBytes(idx, size), len(idx), size)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("size %d: encoded %x, want meshoptimizer's %x", size, got, want)
		}
	}
}

func TestEncodeIndexBufferJoinedPieces(t *testing.T) {
	joined, pieces := joinedPieces(20)
	for _, size := range []int{2, 4} {
		enc, err := EncodeIndexBuffer(indexBytes(joined, size), len(joined), size)
		if err != nil {
			t.Fatal(err)
		}
		separate := 0
		for _, piece := range pieces {
			e, err := EncodeIndexBuffer(indexBytes(piece, size), len(piece), size)
			if err != nil {
				t.Fatal(err)
			}
			separate += len(e)
		}
		if len(enc) > separate {
			t.Fatalf("size %d: %d bytes joined, want at most the %d of the pieces encoded separately", size, len(enc), separate)
		}
	}
}

// TestEncodeIndexBufferWithoutRestartUnchanged pins the output, taken before the encoder wrote restarts, for lists where none applies.
func TestEncodeIndexBufferWithoutRestartUnchanged(t *testing.T) {
	rng := rand.New(rand.NewPCG(19, 20))
	random := make([]uint32, 3*500)
	for i := range random {
		random[i] = uint32(3 + rng.IntN(300))
	}
	h := sha256.New()
	for _, idx := range [][]uint32{
		gridTriangles(40, 30),
		random,
		// The first triangle, with next still at 0.
		{0, 1, 2, 0, 2, 3, 0, 3, 4, 9, 8, 7, 100, 101, 102},
		// (0, 1, 2) sharing an edge with a recent triangle.
		{0, 1, 2, 2, 1, 0, 0, 1, 2, 5, 5, 5, 3, 4, 6},
		// The same triangle rotated, or wound the other way.
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 1, 2, 0, 9, 10, 11, 12, 13, 14, 2, 0, 1, 15, 16, 17, 0, 2, 1},
		// (0, 1, 2) holding the next vertex, 1 or 2.
		{0, 7, 8, 0, 1, 2, 3, 4, 5},
		{0, 1, 7, 9, 0, 8, 0, 1, 2, 3, 4, 5},
	} {
		for _, size := range []int{2, 4} {
			enc, err := EncodeIndexBuffer(indexBytes(idx, size), len(idx), size)
			if err != nil {
				t.Fatal(err)
			}
			h.Write(enc)
		}
	}
	const want = "f6a8d614258a37a8b53f29441d41109811b131ad4a1603e1b506876405282981"
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		t.Fatalf("encoder output hash %s, want %s", got, want)
	}
}

func TestEncodeIndexSequenceRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	random := make([]uint32, 700)
	for i := range random {
		random[i] = uint32(rng.IntN(1 << 16))
	}
	for name, idx := range map[string][]uint32{
		"empty":     nil,
		"reference": {0, 1, 51, 2, 49, 1000},
		"lines":     {0, 1, 1, 2, 2, 3, 10, 11, 11, 12},
		"random":    random,
		"wrap":      {0xffffffff, 0, 0xfffffffe, 3},
	} {
		for _, size := range []int{2, 4} {
			if size == 2 && name == "wrap" {
				continue
			}
			enc, err := EncodeIndexSequence(indexBytes(idx, size), len(idx), size)
			if err != nil {
				t.Fatalf("%s/%d: %v", name, size, err)
			}
			dst := make([]byte, len(idx)*size)
			if err := DecodeIndexSequence(dst, len(idx), size, enc); err != nil {
				t.Fatalf("%s/%d: decode: %v", name, size, err)
			}
			if got := indicesFromBytes(dst, size); !equalU32(got, idx) {
				t.Fatalf("%s/%d: decoded %v, want %v", name, size, got, idx)
			}
		}
	}
	if _, err := EncodeIndexSequence(indexBytes([]uint32{0x60000000}, 4), 1, 4); err != ErrLayout {
		t.Fatalf("distant index: got %v, want ErrLayout", err)
	}
}

func unitVectors(rng *rand.Rand, n int) []float32 {
	out := make([]float32, 0, 4*n)
	axes := [][4]float32{{1, 0, 0, 1}, {-1, 0, 0, -1}, {0, 1, 0, 1}, {0, -1, 0, 1}, {0, 0, 1, -1}, {0, 0, -1, 1}}
	for _, a := range axes {
		out = append(out, a[:]...)
	}
	for len(out) < 4*n {
		// Uniform components and explicit float64 conversions keep the inputs the same on every architecture.
		x, y, z := float64(2*rng.Float64()-1), float64(2*rng.Float64()-1), float64(2*rng.Float64()-1)
		l := math.Sqrt(float64(x*x) + float64(y*y) + float64(z*z))
		if l < 1e-3 {
			continue
		}
		w := float32(1)
		if rng.IntN(2) == 0 {
			w = -1
		}
		out = append(out, float32(x/l), float32(y/l), float32(z/l), w)
	}
	return out
}

func readSnorm(e []byte, stride, c int) float32 {
	if stride == 4 {
		return max(float32(int8(e[c]))/127, -1)
	}
	return max(float32(int16(binary.LittleEndian.Uint16(e[2*c:])))/32767, -1)
}

func TestEncodeFilterOctErrorBound(t *testing.T) {
	rng := rand.New(rand.NewPCG(9, 10))
	src := unitVectors(rng, 2000)
	count := len(src) / 4
	for _, tc := range []struct{ stride, bits int }{{4, 8}, {4, 6}, {8, 10}, {8, 12}, {8, 16}} {
		dst := make([]byte, count*tc.stride)
		if err := EncodeFilterOct(dst, count, tc.stride, tc.bits, src); err != nil {
			t.Fatal(err)
		}
		if err := DecodeFilterOct(dst, count, tc.stride); err != nil {
			t.Fatal(err)
		}
		// The decoder rounds the normalized result to the component's full precision on top of the octahedral step.
		bound := 2.2/float64(int(1)<<(tc.bits-1)-1) + 1/float64(int(1)<<(tc.stride*2-1)-1)
		for i := 0; i < count; i++ {
			e := dst[i*tc.stride:]
			for c := 0; c < 3; c++ {
				if d := math.Abs(float64(readSnorm(e, tc.stride, c) - src[4*i+c])); !(d <= bound) {
					t.Fatalf("stride %d bits %d: vector %d component %d off by %g, bound %g", tc.stride, tc.bits, i, c, d, bound)
				}
			}
			if w := readSnorm(e, tc.stride, 3); w != src[4*i+3] {
				t.Fatalf("stride %d bits %d: vector %d w %g, want %g", tc.stride, tc.bits, i, w, src[4*i+3])
			}
		}
	}
}

func TestEncodeFilterQuatErrorBound(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 12))
	src := []float32{0, 0, 0, 1, 0, 0, 0, -1, 1, 0, 0, 0, 0.5, 0.5, 0.5, 0.5, -0.5, 0.5, -0.5, 0.5}
	for len(src) < 4*2000 {
		var q [4]float64
		var l float64
		for c := range q {
			q[c] = rng.NormFloat64()
			l += q[c] * q[c]
		}
		l = math.Sqrt(l)
		for c := range q {
			src = append(src, float32(q[c]/l))
		}
	}
	count := len(src) / 4
	for _, bits := range []int{8, 12, 16} {
		dst := make([]byte, count*8)
		if err := EncodeFilterQuat(dst, count, 8, bits, src); err != nil {
			t.Fatal(err)
		}
		if err := DecodeFilterQuat(dst, count, 8); err != nil {
			t.Fatal(err)
		}
		bound := 1/float64(int(1)<<(bits-1)-1) + 1/32767.0
		for i := 0; i < count; i++ {
			sign := float32(1)
			var dot float32
			for c := 0; c < 4; c++ {
				dot += readSnorm(dst[i*8:], 8, c) * src[4*i+c]
			}
			if dot < 0 {
				sign = -1
			}
			for c := 0; c < 4; c++ {
				if d := math.Abs(float64(readSnorm(dst[i*8:], 8, c) - sign*src[4*i+c])); !(d <= bound) {
					t.Fatalf("bits %d: quaternion %d component %d off by %g, bound %g", bits, i, c, d, bound)
				}
			}
		}
	}
}

func TestEncodeFilterExpErrorBound(t *testing.T) {
	rng := rand.New(rand.NewPCG(13, 14))
	const components = 3
	src := []float32{0, 0, 0, 1, -1, 0.5, 1e-30, -3e20, 7}
	for len(src) < components*1500 {
		src = append(src, float32(rng.NormFloat64()*math.Pow(10, float64(rng.IntN(7)-3))))
	}
	count := len(src) / components
	for _, mode := range []ExpMode{ExpSeparate, ExpSharedVector, ExpSharedComponent} {
		for _, bits := range []int{8, 15, 24} {
			dst := make([]byte, count*components*4)
			if err := EncodeFilterExp(dst, count, components*4, bits, src, mode); err != nil {
				t.Fatal(err)
			}
			exps := make([]int32, len(src))
			for i := range exps {
				exps[i] = int32(binary.LittleEndian.Uint32(dst[4*i:])) >> 24
			}
			if err := DecodeFilterExp(dst, count, components*4); err != nil {
				t.Fatal(err)
			}
			for i, want := range src {
				got := math.Float32frombits(binary.LittleEndian.Uint32(dst[4*i:]))
				// Half a mantissa step at the chosen exponent, or one step when the mantissa clamps at 24 bits.
				step := math.Ldexp(1, int(exps[i]))
				if d := math.Abs(float64(got - want)); !(d <= step) {
					t.Fatalf("mode %d bits %d: value %d is %g, want %g within %g", mode, bits, i, got, want, step)
				}
				if mode == ExpSeparate && want != 0 && math.Abs(float64(want)) > 1e-29 {
					if rel := math.Abs(float64(got-want)) / math.Abs(float64(want)); !(rel <= math.Ldexp(1, 1-bits)) {
						t.Fatalf("separate bits %d: value %d relative error %g", bits, i, rel)
					}
				}
			}
		}
	}
}

func TestEncodeFilterColorErrorBound(t *testing.T) {
	rng := rand.New(rand.NewPCG(15, 16))
	src := []float32{0, 0, 0, 0, 1, 1, 1, 1, 1, 0, 0, 1, 0, 1, 0, 0.5, 0, 0, 1, 0.25}
	for len(src) < 4*2000 {
		src = append(src, rng.Float32(), rng.Float32(), rng.Float32(), rng.Float32())
	}
	count := len(src) / 4
	for _, tc := range []struct{ stride, bits int }{{4, 8}, {4, 5}, {8, 10}, {8, 16}} {
		dst := make([]byte, count*tc.stride)
		if err := EncodeFilterColor(dst, count, tc.stride, tc.bits, src); err != nil {
			t.Fatal(err)
		}
		if err := DecodeFilterColor(dst, count, tc.stride); err != nil {
			t.Fatal(err)
		}
		full := float64(int(1)<<(tc.stride*2) - 1)
		step := 1 / float64(int(1)<<tc.bits-1)
		alphaStep := 1 / float64(int(1)<<(tc.bits-1)-1)
		for i := 0; i < count; i++ {
			for c := 0; c < 4; c++ {
				var raw float64
				if tc.stride == 4 {
					raw = float64(dst[i*4+c])
				} else {
					raw = float64(binary.LittleEndian.Uint16(dst[i*8+2*c:]))
				}
				bound := 1.5*step + 0.5/full
				if c == 3 {
					bound = 0.5*alphaStep + step + 0.5/full
				}
				if d := math.Abs(raw/full - float64(src[4*i+c])); !(d <= bound) {
					t.Fatalf("stride %d bits %d: color %d channel %d off by %g, bound %g", tc.stride, tc.bits, i, c, d, bound)
				}
			}
		}
	}
}

func TestEncodeFiltersRejectLayout(t *testing.T) {
	src := make([]float32, 8)
	dst := make([]byte, 16)
	for name, err := range map[string]error{
		"oct stride":   EncodeFilterOct(dst, 1, 6, 8, src),
		"oct bits":     EncodeFilterOct(dst, 1, 4, 9, src),
		"quat stride":  EncodeFilterQuat(dst, 1, 4, 8, src),
		"quat bits":    EncodeFilterQuat(dst, 1, 8, 3, src),
		"exp bits":     EncodeFilterExp(dst, 1, 4, 25, src, ExpSeparate),
		"exp mode":     EncodeFilterExp(dst, 1, 4, 8, src, ExpMode(9)),
		"color bits":   EncodeFilterColor(dst, 1, 4, 9, src),
		"color source": EncodeFilterColor(dst, 3, 4, 8, src),
	} {
		if err != ErrLayout {
			t.Fatalf("%s: got %v, want ErrLayout", name, err)
		}
	}
}

// TestEncodeGolden pins every encoder's output for fixed inputs so a change in rounding, mode choice or platform shows up; CI runs it on amd64 and arm64.
func TestEncodeGolden(t *testing.T) {
	rng := rand.New(rand.NewPCG(17, 18))
	h := sha256.New()
	write := func(b []byte, err error) {
		if err != nil {
			t.Fatal(err)
		}
		h.Write(b)
	}
	inputs := vertexInputs(rng, 600, 16)
	for _, name := range []string{"smooth", "floats", "noise", "constant"} {
		for version := 0; version <= 1; version++ {
			write(EncodeVertexBuffer(inputs[name], 600, 16, version))
		}
	}
	grid := gridTriangles(20, 10)
	write(EncodeIndexBuffer(indexBytes(grid, 4), len(grid), 4))
	write(EncodeIndexSequence(indexBytes(grid, 2), len(grid), 2))
	vectors := unitVectors(rng, 500)
	count := len(vectors) / 4
	filter := func(stride int, encode func(dst []byte) error) {
		dst := make([]byte, count*stride)
		write(dst, encode(dst))
	}
	filter(4, func(dst []byte) error { return EncodeFilterOct(dst, count, 4, 8, vectors) })
	filter(8, func(dst []byte) error { return EncodeFilterOct(dst, count, 8, 12, vectors) })
	filter(8, func(dst []byte) error { return EncodeFilterQuat(dst, count, 8, 12, vectors) })
	for _, mode := range []ExpMode{ExpSeparate, ExpSharedVector, ExpSharedComponent} {
		filter(16, func(dst []byte) error { return EncodeFilterExp(dst, count, 16, 15, vectors, mode) })
	}
	colors := make([]float32, len(vectors))
	for i, v := range vectors {
		colors[i] = float32(v*0.5) + 0.5
	}
	filter(4, func(dst []byte) error { return EncodeFilterColor(dst, count, 4, 8, colors) })
	filter(8, func(dst []byte) error { return EncodeFilterColor(dst, count, 8, 12, colors) })
	const want = "0a898d850ce529fdf639af60f5134ed87119502f45eb985c7c741aefd9d15a42"
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		t.Fatalf("encoder output hash %s, want %s", got, want)
	}
}

// FuzzEncodeIndexBuffer requires every triangle list, read from data as indices below 32 so the FIFOs keep hitting, to decode back to the same triangles up to rotation.
func FuzzEncodeIndexBuffer(f *testing.F) {
	f.Add([]byte{0, 1, 2, 2, 1, 3, 0, 1, 2, 2, 1, 5, 2, 1, 4})
	f.Add([]byte{0, 1, 2, 0, 2, 3, 0, 3, 4, 9, 8, 7, 5, 5, 5, 0, 0, 0})
	f.Add([]byte{0, 1, 2, 2, 1, 3, 4, 5, 6, 0, 1, 2, 2, 1, 3, 6, 5, 4, 0, 1, 2, 3, 4, 5})
	f.Add([]byte{0, 1, 2, 3, 4, 5, 9, 4, 3, 0, 1, 2, 9, 4, 3, 3, 4, 5, 0, 1, 2, 0, 1, 2})
	f.Fuzz(func(t *testing.T, data []byte) {
		idx := make([]uint32, len(data)/3*3)
		for i := range idx {
			idx[i] = uint32(data[i] & 31)
		}
		for _, size := range []int{2, 4} {
			enc, err := EncodeIndexBuffer(indexBytes(idx, size), len(idx), size)
			if err != nil {
				t.Fatal(err)
			}
			dst := make([]byte, len(idx)*size)
			if err := DecodeIndexBuffer(dst, len(idx), size, enc); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got := indicesFromBytes(dst, size); !sameTrianglesUpToRotation(got, idx) {
				t.Fatalf("decoded %v, want %v up to rotation", got, idx)
			}
		}
	})
}

// FuzzEncodeVertexBuffer requires data, read as elements of a fuzzed size, to decode back byte for byte with both attribute codec versions.
func FuzzEncodeVertexBuffer(f *testing.F) {
	f.Add(refVertexBytes(), uint8(12))
	f.Add(make([]byte, 64), uint8(4))
	f.Fuzz(func(t *testing.T, data []byte, size uint8) {
		s := max(4, int(size)&^3)
		n := len(data) / s
		for version := 0; version <= maxVertexVersion; version++ {
			enc, err := EncodeVertexBuffer(data, n, s, version)
			if err != nil {
				t.Fatal(err)
			}
			dst := make([]byte, n*s)
			if err := DecodeVertexBuffer(dst, n, s, enc); err != nil {
				t.Fatalf("version %d: decode: %v", version, err)
			}
			if !bytes.Equal(dst, data[:n*s]) {
				t.Fatalf("version %d: decoded bytes differ", version)
			}
		}
	})
}
