package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// Vertex inputs a custom WGSL material reads beyond [MeshVertexLayout] (#4247).
const (
	// VertexInputSlot is the vertex buffer slot a [GPUVertexInputs] binds to, after the [GPUMesh] at slot 0.
	VertexInputSlot = 1
	// VertexInputFirstLocation is the shader @location of a material's first declared [VertexInput]; the next ones follow in declaration order, after [MeshUVLocation].
	VertexInputFirstLocation = MeshUVLocation + 1
	// MaxVertexInputs is the most vertex inputs a custom material may declare, so the 3 mesh attributes and the inputs stay within the 16 vertex attributes every NSGo backend offers with room to spare.
	MaxVertexInputs = 8
)

// ErrInvalidVertexInput is wrapped by every error [ParseVertexInput], [ValidateVertexInputs] and [UploadVertexInputs] return for an unknown, malformed or repeated vertex input, or for source data that does not match the mesh.
var ErrInvalidVertexInput = errors.New("render3d: invalid vertex input")

// VertexInputKind selects the mesh data a [VertexInput] reads.
type VertexInputKind uint8

const (
	// VertexInputUV1 reads the second UV set, [Mesh].UV2s (glTF TEXCOORD_1), as vec2<f32>; a mesh without one reads (0, 0).
	VertexInputUV1 VertexInputKind = iota + 1
	// VertexInputColor0 reads the linear vertex colors (glTF COLOR_0), [Mesh].LinearColors or else [Mesh].Colors converted from sRGB, as vec4<f32>; a mesh without colors reads opaque white.
	VertexInputColor0
	// VertexInputJoints0 reads the four joint indices of each vertex (glTF JOINTS_0), [VertexInputSource].Joints, as vec4<u32>; a mesh without joints reads zeros.
	VertexInputJoints0
	// VertexInputWeights0 reads the four joint weights of each vertex (glTF WEIGHTS_0), [VertexInputSource].Weights, as vec4<f32>; a mesh without weights reads zeros.
	VertexInputWeights0
	// VertexInputCustom reads the [Mesh].Custom attribute named [VertexInput].Name as vec4<f32>. As GPU vertex fetch does, the components the attribute lacks read 0 and a missing fourth component reads 1, so a mesh without the attribute reads (0, 0, 0, 1).
	VertexInputCustom
)

// VertexInput is one per-vertex attribute a custom WGSL material's vertex stage reads after the position, normal and UV of [MeshVertexLayout] (see [CustomShaderDesc].VertexInputs). Its text form, which [ParseVertexInput] reads and [VertexInput.String] writes, is "uv1", "color0", "joints0", "weights0" or "custom:" followed by a [Mesh].Custom name such as "custom:_WIND".
type VertexInput struct {
	Kind VertexInputKind
	// Name is the [Mesh].Custom attribute a [VertexInputCustom] input reads, starting with an underscore; it is empty for every other kind.
	Name string
}

// vertexInputCustomPrefix starts the text form of a [VertexInputCustom] input.
const vertexInputCustomPrefix = "custom:"

// ParseVertexInput reads the text form of a vertex input (see [VertexInput]). Every error wraps [ErrInvalidVertexInput].
func ParseVertexInput(s string) (VertexInput, error) {
	switch s {
	case "uv1":
		return VertexInput{Kind: VertexInputUV1}, nil
	case "color0":
		return VertexInput{Kind: VertexInputColor0}, nil
	case "joints0":
		return VertexInput{Kind: VertexInputJoints0}, nil
	case "weights0":
		return VertexInput{Kind: VertexInputWeights0}, nil
	}
	if name, ok := strings.CutPrefix(s, vertexInputCustomPrefix); ok {
		in := VertexInput{Kind: VertexInputCustom, Name: name}
		if err := in.Validate(); err != nil {
			return VertexInput{}, err
		}
		return in, nil
	}
	return VertexInput{}, fmt.Errorf("%w: %q is not uv1, color0, joints0, weights0 or custom:<name>", ErrInvalidVertexInput, s)
}

// String returns the text form of in that [ParseVertexInput] reads.
func (in VertexInput) String() string {
	switch in.Kind {
	case VertexInputUV1:
		return "uv1"
	case VertexInputColor0:
		return "color0"
	case VertexInputJoints0:
		return "joints0"
	case VertexInputWeights0:
		return "weights0"
	case VertexInputCustom:
		return vertexInputCustomPrefix + in.Name
	}
	return fmt.Sprintf("VertexInput(%d)", uint8(in.Kind))
}

// Validate reports whether in is a known kind and, for [VertexInputCustom], names an attribute that starts with an underscore followed by letters, digits or underscores, as [Mesh].Custom and glTF application attributes are named. Every error wraps [ErrInvalidVertexInput].
func (in VertexInput) Validate() error {
	switch in.Kind {
	case VertexInputUV1, VertexInputColor0, VertexInputJoints0, VertexInputWeights0:
		if in.Name != "" {
			return fmt.Errorf("%w: %s takes no name", ErrInvalidVertexInput, in)
		}
		return nil
	case VertexInputCustom:
		if len(in.Name) < 2 || in.Name[0] != '_' {
			return fmt.Errorf("%w: custom attribute name %q must start with an underscore followed by its name", ErrInvalidVertexInput, in.Name)
		}
		for _, r := range in.Name {
			if !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
				return fmt.Errorf("%w: custom attribute name %q may hold only letters, digits and underscores", ErrInvalidVertexInput, in.Name)
			}
		}
		return nil
	}
	return fmt.Errorf("%w: unknown kind %d", ErrInvalidVertexInput, uint8(in.Kind))
}

// format returns the vertex format in is stored as.
func (in VertexInput) format() gpu.VertexFormat {
	switch in.Kind {
	case VertexInputUV1:
		return gpu.VertexFloat32x2
	case VertexInputJoints0:
		return gpu.VertexUint32x4
	}
	return gpu.VertexFloat32x4
}

// size returns the byte size of in inside one vertex of a [GPUVertexInputs] buffer.
func (in VertexInput) size() uint64 {
	if in.Kind == VertexInputUV1 {
		return 8
	}
	return 16
}

// ValidateVertexInputs reports whether inputs can be declared by one material: at most [MaxVertexInputs] valid inputs, none repeated. Every error wraps [ErrInvalidVertexInput].
func ValidateVertexInputs(inputs []VertexInput) error {
	if len(inputs) > MaxVertexInputs {
		return fmt.Errorf("%w: %d inputs exceed MaxVertexInputs (%d)", ErrInvalidVertexInput, len(inputs), MaxVertexInputs)
	}
	for i, in := range inputs {
		if err := in.Validate(); err != nil {
			return err
		}
		for _, prev := range inputs[:i] {
			if prev == in {
				return fmt.Errorf("%w: %s is declared twice", ErrInvalidVertexInput, in)
			}
		}
	}
	return nil
}

// VertexInputStride returns the byte size of one vertex in the buffer [UploadVertexInputs] writes for inputs: 8 bytes for uv1 and 16 for every other input, in declaration order.
func VertexInputStride(inputs []VertexInput) uint64 {
	var n uint64
	for _, in := range inputs {
		n += in.size()
	}
	return n
}

// VertexInputLayout returns the vertex buffer layout of a [GPUVertexInputs] holding inputs, for [gpu.PipelineDesc].VertexBuffers at [VertexInputSlot]: input i at @location([VertexInputFirstLocation] + i), interleaved in declaration order, as float32x2 (uv1), uint32x4 (joints0) or float32x4 (every other input). Each call returns a fresh Attributes slice.
func VertexInputLayout(inputs []VertexInput) gpu.VertexBufferLayout {
	attrs := make([]gpu.VertexAttribute, len(inputs))
	var off uint64
	for i, in := range inputs {
		attrs[i] = gpu.VertexAttribute{Format: in.format(), Offset: off, Location: uint32(VertexInputFirstLocation + i)}
		off += in.size()
	}
	return gpu.VertexBufferLayout{Stride: off, StepMode: gpu.StepVertex, Attributes: attrs}
}

// VertexInputSource is the per-vertex data [UploadVertexInputs] reads: Mesh for uv1, color0 and custom inputs, and Joints and Weights, which a [Mesh] does not carry, for joints0 and weights0. Joints and Weights are each empty or hold one entry per vertex of Mesh.
type VertexInputSource struct {
	Mesh    Mesh
	Joints  [][4]uint16
	Weights []math3d.Vec4
}

// Validate reports whether src can be uploaded: Mesh passes [Mesh.Validate], and Joints and Weights are empty or match its vertex count with finite weights. Mesh errors wrap [ErrInvalidMesh]; joint and weight errors wrap [ErrInvalidVertexInput].
func (src VertexInputSource) Validate() error {
	if err := src.Mesh.Validate(); err != nil {
		return err
	}
	n := len(src.Mesh.Positions)
	if len(src.Joints) != 0 && len(src.Joints) != n {
		return fmt.Errorf("%w: %d joints for %d vertices", ErrInvalidVertexInput, len(src.Joints), n)
	}
	if len(src.Weights) != 0 && len(src.Weights) != n {
		return fmt.Errorf("%w: %d weights for %d vertices", ErrInvalidVertexInput, len(src.Weights), n)
	}
	for i, w := range src.Weights {
		if !finite(w.X) || !finite(w.Y) || !finite(w.Z) || !finite(w.W) {
			return fmt.Errorf("%w: weight %d is not finite", ErrInvalidVertexInput, i)
		}
	}
	return nil
}

// AppendVertexInputData appends one interleaved vertex per vertex of src.Mesh holding inputs, laid out as [VertexInputLayout] describes, and returns the extended slice. Data a mesh lacks reads the defaults each [VertexInputKind] documents. It does not validate src or inputs: call [VertexInputSource.Validate] and [ValidateVertexInputs] first.
func AppendVertexInputData(dst []byte, inputs []VertexInput, src VertexInputSource) []byte {
	stride := int(VertexInputStride(inputs))
	n := len(src.Mesh.Positions)
	start := len(dst)
	dst = grow(dst, stride*n)
	out := dst[start:]
	m := src.Mesh
	off := 0
	for _, in := range inputs {
		for i := range n {
			v := out[i*stride+off:]
			switch in.Kind {
			case VertexInputUV1:
				var uv math3d.Vec2
				if len(m.UV2s) == n {
					uv = m.UV2s[i]
				}
				binary.LittleEndian.PutUint32(v[0:], math.Float32bits(uv.X))
				binary.LittleEndian.PutUint32(v[4:], math.Float32bits(uv.Y))
			case VertexInputColor0:
				putVec4(v, vertexColor0(m, i))
			case VertexInputJoints0:
				var j [4]uint16
				if len(src.Joints) == n {
					j = src.Joints[i]
				}
				for c := range 4 {
					binary.LittleEndian.PutUint32(v[c*4:], uint32(j[c]))
				}
			case VertexInputWeights0:
				var w math3d.Vec4
				if len(src.Weights) == n {
					w = src.Weights[i]
				}
				putVec4(v, w)
			case VertexInputCustom:
				putVec4(v, vertexCustom(m.Custom, in.Name, n, i))
			}
		}
		off += int(in.size())
	}
	return dst
}

// vertexColor0 returns vertex i's linear color: m.LinearColors when they cover every vertex, else m.Colors decoded from sRGB, else opaque white.
func vertexColor0(m Mesh, i int) math3d.Vec4 {
	n := len(m.Positions)
	if len(m.LinearColors) == n {
		return m.LinearColors[i]
	}
	if len(m.Colors) == n {
		r, g, b, a := m.Colors[i].Components()
		return math3d.Vec4{X: float32(srgbToLinear(r)), Y: float32(srgbToLinear(g)), Z: float32(srgbToLinear(b)), W: float32(a)}
	}
	return math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
}

// vertexCustom returns vertex i's values of the custom attribute name, with missing components 0 and a missing fourth component 1.
func vertexCustom(attrs map[string]VertexAttribute, name string, n, i int) math3d.Vec4 {
	vals := [4]float32{0, 0, 0, 1}
	if a, ok := attrs[name]; ok && a.Components >= 1 && a.Components <= 4 && len(a.Data) == a.Components*n {
		copy(vals[:], a.Data[i*a.Components:(i+1)*a.Components])
	}
	return math3d.Vec4{X: vals[0], Y: vals[1], Z: vals[2], W: vals[3]}
}

// GPUVertexInputs is the vertex buffer of a custom material's declared [VertexInput] values for one mesh, which [CustomMaterial.DrawWithInputs] binds at [VertexInputSlot] next to the [GPUMesh] at slot 0. Its buffer belongs to the scope passed to [UploadVertexInputs] and is released when that scope is disposed or when [GPUVertexInputs.Close] is called.
type GPUVertexInputs struct {
	buf         *gpu.Buffer
	inputs      []VertexInput
	vertexCount uint32
	trackID     uint64
}

// UploadVertexInputs validates inputs and src and creates the vertex buffer of inputs for src's vertices on dev, scoped to cx. Errors wrap [ErrInvalidVertexInput] or [ErrInvalidMesh] before anything is created; a device error is returned as the [gpu.Error] NSGo reports.
func UploadVertexInputs(cx *core.Scope, dev *gpu.Device, inputs []VertexInput, src VertexInputSource, opts MeshUpload) (*GPUVertexInputs, error) {
	if len(inputs) == 0 {
		return nil, fmt.Errorf("%w: no inputs", ErrInvalidVertexInput)
	}
	if err := ValidateVertexInputs(inputs); err != nil {
		return nil, err
	}
	if err := src.Validate(); err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	label := bufferLabel(opts.Label, "vertex inputs")
	buf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label:    label,
		Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
		Data:     AppendVertexInputData(nil, inputs, src),
		Retained: opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	g := &GPUVertexInputs{buf: buf, inputs: append([]VertexInput(nil), inputs...), vertexCount: uint32(len(src.Mesh.Positions))}
	g.trackID = trackGPUResource(cx, GPUResource{Label: label, Kind: GPUResourceBuffer, Bytes: buf.Size(), Owner: "mesh"})
	return g, nil
}

// Buffer returns the interleaved vertex buffer, laid out as [VertexInputLayout] describes for [GPUVertexInputs.Inputs].
func (g *GPUVertexInputs) Buffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.buf
}

// Inputs returns a copy of the inputs the buffer holds, in order.
func (g *GPUVertexInputs) Inputs() []VertexInput {
	if g == nil {
		return nil
	}
	return append([]VertexInput(nil), g.inputs...)
}

// VertexCount returns the number of vertices the buffer holds.
func (g *GPUVertexInputs) VertexCount() uint32 {
	if g == nil {
		return 0
	}
	return g.vertexCount
}

// ByteSize returns the GPU memory the buffer holds, or zero for a nil receiver.
func (g *GPUVertexInputs) ByteSize() uint64 {
	if g == nil {
		return 0
	}
	return g.buf.Size()
}

// Valid reports whether the buffer is open and belongs to a live device.
func (g *GPUVertexInputs) Valid() bool {
	return g != nil && g.buf.Valid()
}

// matches reports whether g holds exactly inputs for vertexCount vertices.
func (g *GPUVertexInputs) matches(inputs []VertexInput, vertexCount uint32) bool {
	if !g.Valid() || g.vertexCount != vertexCount || len(g.inputs) != len(inputs) {
		return false
	}
	for i := range inputs {
		if g.inputs[i] != inputs[i] {
			return false
		}
	}
	return true
}

// Close releases the buffer now instead of when its scope is disposed. It is safe to call on a nil receiver and more than once.
func (g *GPUVertexInputs) Close() error {
	if g == nil {
		return nil
	}
	untrackGPUResource(g.trackID)
	g.trackID = 0
	return g.buf.Close()
}
