// Package meshopt is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package meshopt encodes the meshoptimizer bitstreams of the EXT_meshopt_compression and KHR_meshopt_compression glTF extensions in pure Go, for tools that compress buffer views with their own layout and filter choices: the attribute codec (versions 0 and 1), the triangle and index sequence codecs, and the octahedral, quaternion, exponential and color filters.
//
// These are the encoders gltf.CompressGLB uses, and every stream they write decodes with gltf.Load and gltf.DecompressGLB. Output depends only on the input, so it is byte-identical on every architecture.
package meshopt

import (
	impl "github.com/nsgo-dev/nsgo-game/pkg/gltf/internal/meshopt"
)

// ErrLayout reports an element size, count, bit count or input length the encoder cannot represent.
var ErrLayout = impl.ErrLayout

// ExpMode selects how [EncodeFilterExp] shares exponents between values.
type ExpMode = impl.ExpMode

const (
	// ExpSeparate gives every value its own exponent, bounding the relative error.
	ExpSeparate = impl.ExpSeparate
	// ExpSharedVector gives the components of one element a common exponent.
	ExpSharedVector = impl.ExpSharedVector
	// ExpSharedComponent gives each component a common exponent across all elements, so values land on one grid per component and equal inputs stay equal.
	ExpSharedComponent = impl.ExpSharedComponent
)

// EncodeVertexBuffer encodes count elements of size bytes (a multiple of 4, at most 256) from src with version 0 or 1 of the attribute codec, the bufferView mode ATTRIBUTES. Decoding gives back src byte for byte. Version 1 needs KHR_meshopt_compression; EXT_meshopt_compression reads only version 0.
func EncodeVertexBuffer(src []byte, count, size, version int) ([]byte, error) {
	return impl.EncodeVertexBuffer(src, count, size, version)
}

// EncodeIndexBuffer encodes count triangle-list indices of size bytes (2 or 4) from src with version 1 of the triangle codec, the bufferView mode TRIANGLES. Decoding returns the same triangles in the same order, each possibly rotated, which keeps its winding; use [EncodeIndexSequence] when the exact index order matters.
func EncodeIndexBuffer(src []byte, count, size int) ([]byte, error) {
	return impl.EncodeIndexBuffer(src, count, size)
}

// EncodeIndexSequence encodes count indices of size bytes (2 or 4) from src with version 1 of the index sequence codec, the bufferView mode INDICES. Decoding gives back src byte for byte. It fails with [ErrLayout] when an index is more than 2^30 away from both indices it can be coded against.
func EncodeIndexSequence(src []byte, count, size int) ([]byte, error) {
	return impl.EncodeIndexSequence(src, count, size)
}

// EncodeFilterOct writes into dst count unit vectors, 4 floats each from src, as octahedral coordinates of nbits bits (2 to 8 for stride 4, 2 to 16 for stride 8), the input of the OCTAHEDRAL filter, to be encoded with [EncodeVertexBuffer] at the same stride. The fourth float, such as a tangent's handedness, is stored at the full precision of the component. A decoded vector is within 2.2/(2^(nbits-1)-1) of the input in each component, plus the rounding to the component's precision.
func EncodeFilterOct(dst []byte, count, stride, nbits int, src []float32) error {
	return impl.EncodeFilterOct(dst, count, stride, nbits, src)
}

// EncodeFilterQuat writes into dst count unit quaternions, 4 floats (x, y, z, w) each from src, as the three smallest components of nbits bits (4 to 16) and the index of the largest in 4 signed 16-bit integers (stride 8), the input of the QUATERNION filter. A decoded quaternion is within about 1/(2^(nbits-1)-1) of the input, or of its negation, in each component.
func EncodeFilterQuat(dst []byte, count, stride, nbits int, src []float32) error {
	return impl.EncodeFilterQuat(dst, count, stride, nbits, src)
}

// EncodeFilterExp writes into dst count elements of stride bytes, each stride/4 floats from src, as 32-bit values with an 8-bit exponent and a signed mantissa of nbits bits (1 to 24), the input of the EXPONENTIAL filter. A value is within half a step of the mantissa at its exponent: 2^(e-nbits) for the exponent e that mode picks.
func EncodeFilterExp(dst []byte, count, stride, nbits int, src []float32, mode ExpMode) error {
	return impl.EncodeFilterExp(dst, count, stride, nbits, src, mode)
}

// EncodeFilterColor writes into dst count colors, 4 floats (r, g, b, a) in [0, 1] each from src, as YCoCg with nbits bits (2 to 8 for stride 4, 2 to 16 for stride 8) and alpha with nbits-1 bits, the input of the COLOR filter, which needs KHR_meshopt_compression. Red and green are within 1 step of nbits bits after rounding, blue within half a step, alpha within half a step of nbits-1 bits.
func EncodeFilterColor(dst []byte, count, stride, nbits int, src []float32) error {
	return impl.EncodeFilterColor(dst, count, stride, nbits, src)
}
