package meshopt_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"math/rand/v2"
	"slices"
	"testing"

	impl "github.com/nsgo-dev/nsgo-game/pkg/gltf/internal/meshopt"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf/meshopt"
)

func TestEncodeVertexBufferRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewPCG(5067, 1))
	for size := 4; size <= 64; size += 4 {
		for _, count := range []int{0, 1, 17, 300} {
			src := make([]byte, count*size)
			for i := 0; i < count; i++ {
				for k := 0; k < size; k += 4 {
					// Float columns next to slowly changing integers and noise, so both delta and xor channels are taken.
					var v uint32
					switch k / 4 % 3 {
					case 0:
						v = math.Float32bits(float32(float32(i%61)*0.73) - float32(k))
					case 1:
						v = uint32(i*(k+3) + rng.IntN(4))
					default:
						v = rng.Uint32()
					}
					binary.LittleEndian.PutUint32(src[i*size+k:], v)
				}
			}
			for version := 0; version <= 1; version++ {
				enc, err := meshopt.EncodeVertexBuffer(src, count, size, version)
				if err != nil {
					t.Fatalf("size %d count %d v%d: %v", size, count, version, err)
				}
				dst := make([]byte, count*size)
				if err := impl.DecodeVertexBuffer(dst, count, size, enc); err != nil {
					t.Fatalf("size %d count %d v%d: decode: %v", size, count, version, err)
				}
				if !bytes.Equal(dst, src) {
					t.Fatalf("size %d count %d v%d: decoded bytes differ from the source", size, count, version)
				}
			}
		}
	}
	if _, err := meshopt.EncodeVertexBuffer(make([]byte, 6), 1, 6, 0); !errors.Is(err, meshopt.ErrLayout) {
		t.Fatalf("size 6: got %v, want ErrLayout", err)
	}
}

func TestEncodeIndexStreamsRoundTrip(t *testing.T) {
	for _, size := range []int{2, 4} {
		indices := []uint32{0, 1, 2, 2, 1, 3, 4, 2, 3, 7, 5, 6, 6, 5, 2}
		src := make([]byte, len(indices)*size)
		for i, v := range indices {
			if size == 2 {
				binary.LittleEndian.PutUint16(src[2*i:], uint16(v))
			} else {
				binary.LittleEndian.PutUint32(src[4*i:], v)
			}
		}
		seq, err := meshopt.EncodeIndexSequence(src, len(indices), size)
		if err != nil {
			t.Fatal(err)
		}
		dst := make([]byte, len(src))
		if err := impl.DecodeIndexSequence(dst, len(indices), size, seq); err != nil || !bytes.Equal(dst, src) {
			t.Fatalf("size %d: index sequence round trip differs (err %v)", size, err)
		}
		tri, err := meshopt.EncodeIndexBuffer(src, len(indices), size)
		if err != nil {
			t.Fatal(err)
		}
		if err := impl.DecodeIndexBuffer(dst, len(indices), size, tri); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < len(indices); i += 3 {
			a, b := src[i*size:(i+3)*size], dst[i*size:(i+3)*size]
			if !bytes.Equal(a, b) && !bytes.Equal(a, slices.Concat(b[size:], b[:size])) && !bytes.Equal(a, slices.Concat(b[2*size:], b[:2*size])) {
				t.Fatalf("size %d: triangle %d is %x, want a rotation of %x", size, i/3, b, a)
			}
		}
	}
}

// TestFiltersMatchCompressGLB checks that the public filters write what the encoders behind gltf.CompressGLB write, and that the decoders accept it.
func TestFiltersMatchCompressGLB(t *testing.T) {
	const n = 5
	vecs := []float32{0, 0, 1, 1, 0.6, 0, 0.8, -1, 0, -1, 0, 1, 0.48, 0.6, -0.64, 1, 1, 0, 0, -1}
	quats := []float32{0, 0, 0, 1, 0, 0.6, 0, 0.8, 0.5, 0.5, 0.5, 0.5, 0, 0, -0.28, 0.96, 1, 0, 0, 0}
	colors := []float32{0, 0, 0, 1, 1, 1, 1, 1, 0.5, 0.25, 0.75, 0.5, 1, 0, 0, 0, 0.1, 0.9, 0.3, 0.7}
	for _, tc := range []struct {
		name          string
		stride        int
		public, inner func(dst []byte) error
		decode        func(dst []byte) error
	}{
		{"oct", 8, func(d []byte) error { return meshopt.EncodeFilterOct(d, n, 8, 12, vecs) }, func(d []byte) error { return impl.EncodeFilterOct(d, n, 8, 12, vecs) }, func(d []byte) error { return impl.DecodeFilterOct(d, n, 8) }},
		{"quat", 8, func(d []byte) error { return meshopt.EncodeFilterQuat(d, n, 8, 12, quats) }, func(d []byte) error { return impl.EncodeFilterQuat(d, n, 8, 12, quats) }, func(d []byte) error { return impl.DecodeFilterQuat(d, n, 8) }},
		{"exp separate", 16, func(d []byte) error { return meshopt.EncodeFilterExp(d, n, 16, 15, vecs, meshopt.ExpSeparate) }, func(d []byte) error { return impl.EncodeFilterExp(d, n, 16, 15, vecs, impl.ExpSeparate) }, func(d []byte) error { return impl.DecodeFilterExp(d, n, 16) }},
		{"exp shared vector", 16, func(d []byte) error { return meshopt.EncodeFilterExp(d, n, 16, 15, vecs, meshopt.ExpSharedVector) }, func(d []byte) error { return impl.EncodeFilterExp(d, n, 16, 15, vecs, impl.ExpSharedVector) }, func(d []byte) error { return impl.DecodeFilterExp(d, n, 16) }},
		{"exp shared component", 16, func(d []byte) error { return meshopt.EncodeFilterExp(d, n, 16, 15, vecs, meshopt.ExpSharedComponent) }, func(d []byte) error { return impl.EncodeFilterExp(d, n, 16, 15, vecs, impl.ExpSharedComponent) }, func(d []byte) error { return impl.DecodeFilterExp(d, n, 16) }},
		{"color", 4, func(d []byte) error { return meshopt.EncodeFilterColor(d, n, 4, 8, colors) }, func(d []byte) error { return impl.EncodeFilterColor(d, n, 4, 8, colors) }, func(d []byte) error { return impl.DecodeFilterColor(d, n, 4) }},
	} {
		got, want := make([]byte, n*tc.stride), make([]byte, n*tc.stride)
		if err := tc.public(got); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if err := tc.inner(want); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: public filter wrote %x, CompressGLB's encoder %x", tc.name, got, want)
		}
		if err := tc.decode(got); err != nil {
			t.Fatalf("%s: decode: %v", tc.name, err)
		}
	}
	if err := meshopt.EncodeFilterExp(make([]byte, 4), 1, 4, 15, vecs, meshopt.ExpSharedComponent+1); !errors.Is(err, meshopt.ErrLayout) {
		t.Fatalf("exp with an unknown mode: got %v, want ErrLayout", err)
	}
	if err := meshopt.EncodeFilterOct(make([]byte, 4), 1, 4, 9, vecs); !errors.Is(err, meshopt.ErrLayout) {
		t.Fatalf("oct with 9 bits in bytes: got %v, want ErrLayout", err)
	}
}
