package tilemap_test

import (
	"bytes"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/fuzztest"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

func FuzzDecodeChunk(f *testing.F) {
	fuzztest.SeedGlob(f, "testdata/sample.chunk.yaml")
	f.Add([]byte(`{"version":1,"x":0,"y":0,"size":4,"runs":["0*16"]}`))
	f.Add([]byte("version: 1\nx: 0\n\"y\": 0\nsize: 4\nruns:\n  - 0*16\n"))
	f.Add([]byte("version: 1\nx: 0\n\"y\": 0\nsize: 256\nruns:\n  - 1*65536\n"))
	f.Add([]byte(""))

	f.Fuzz(func(t *testing.T, data []byte) {
		for _, format := range []tilemap.ChunkFormat{tilemap.ChunkFormatYAML, tilemap.ChunkFormatJSON} {
			var (
				ch  *tilemap.Chunk
				err error
			)
			fuzztest.CheckAlloc(t, "DecodeChunk", len(data), fuzztest.DefaultAllocMult, fuzztest.DefaultAllocFloor, func() {
				ch, err = tilemap.DecodeChunk(data, format)
			})
			if err != nil {
				continue
			}
			first, err := tilemap.EncodeChunk(ch, format)
			if err != nil {
				t.Fatalf("EncodeChunk(%v) of decoded chunk failed: %v", format, err)
			}
			again, err := tilemap.DecodeChunk(first, format)
			if err != nil {
				t.Fatalf("DecodeChunk(%v) of encoded output failed: %v\n%s", format, err, first)
			}
			second, err := tilemap.EncodeChunk(again, format)
			if err != nil {
				t.Fatalf("second EncodeChunk(%v) failed: %v", format, err)
			}
			if !bytes.Equal(first, second) {
				t.Fatalf("EncodeChunk(%v) non-deterministic:\n--- first ---\n%s\n--- second ---\n%s", format, first, second)
			}
		}
	})
}
