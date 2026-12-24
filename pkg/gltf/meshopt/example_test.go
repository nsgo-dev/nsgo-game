package meshopt_test

import (
	"encoding/binary"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf/meshopt"
)

// Compress a bufferView of float positions with the lossless attribute codec, as a KHR_meshopt_compression ATTRIBUTES stream: the extension object records the stream's byteStride (12) and count beside it.
func ExampleEncodeVertexBuffer() {
	const count, stride = 64, 12
	view := make([]byte, count*stride)
	for i := 0; i < count; i++ {
		binary.LittleEndian.PutUint32(view[i*stride:], math.Float32bits(float32(i%8)))
		binary.LittleEndian.PutUint32(view[i*stride+4:], math.Float32bits(float32(i/8)))
		binary.LittleEndian.PutUint32(view[i*stride+8:], math.Float32bits(0))
	}
	stream, err := meshopt.EncodeVertexBuffer(view, count, stride, 1)
	if err != nil {
		panic(err)
	}
	fmt.Println("smaller than the view:", len(stream) < len(view))
	// Output: smaller than the view: true
}
