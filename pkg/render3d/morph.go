package render3d

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// MorphTarget holds per-vertex displacement deltas for a single morph target. Positions, Normals and Tangents are optional: each is either empty or holds one delta per base vertex. A [github.com/nsgo-dev/nsgo-game/pkg/gltf.MorphTarget] maps directly to these fields.
type MorphTarget struct {
	Positions []math3d.Vec3
	Normals   []math3d.Vec3
	// Tangents holds xyz deltas for the base mesh's Tangents, as a glTF target's TANGENT does; the handedness in W is not morphed. [MorphTangents] applies them for a whole mesh against the morphed normals, and [EvalMorphVertexTangent] for one vertex.
	Tangents []math3d.Vec3
	// TexCoords holds deltas for the base mesh's UV sets, numbered as glTF TEXCOORD_n: TexCoords[0] for UVs, [1] for UV2s and [k] for ExtraUVs[k-2]. Each set is empty or holds one delta per base vertex, and adds nothing while the base lacks that set. [MorphTexCoords] applies them; [GPUMorphMesh] and [GPUMorphTable] draw set 0 morphed.
	TexCoords [][]math3d.Vec2
	// Colors holds linear RGBA deltas for the base mesh's vertex color sets, numbered as glTF COLOR_n: Colors[0] for the colors the mesh draws with (LinearColors, or scenemodel.Part.VertexColors) and [k] for ExtraColors[k-1]. Each set is empty or holds one delta per base vertex. [MorphColors] applies them.
	Colors [][]math3d.Vec4
}

// MorphMesh pairs a base [Mesh] with zero or more [MorphTarget] displacement deltas and optional initial Weights, ready to upload with [UploadMorphMesh]. Tangent deltas apply to Base.Tangents; a target's Tangents are ignored when the base has none.
//
// Each target's Positions, Normals, Tangents and each of its TexCoords and Colors sets must be empty or match len(Base.Positions) with finite values. When Weights is non-empty, its length must match len(Targets) and every weight must be finite.
type MorphMesh struct {
	Base    Mesh
	Targets []MorphTarget
	Weights []float32
}

// Validate reports whether m can be uploaded: a valid base [Mesh], morph target
// delta slices that are empty or match the base vertex count with finite values,
// and initial weights that are either empty or match the target count with
// finite values. Every error wraps [ErrInvalidMesh].
func (m MorphMesh) Validate() error {
	if err := m.Base.Validate(); err != nil {
		return err
	}
	n := len(m.Base.Positions)
	for ti, target := range m.Targets {
		if len(target.Positions) != 0 && len(target.Positions) != n {
			return fmt.Errorf("%w: morph target %d has %d position deltas for %d vertices", ErrInvalidMesh, ti, len(target.Positions), n)
		}
		if len(target.Normals) != 0 && len(target.Normals) != n {
			return fmt.Errorf("%w: morph target %d has %d normal deltas for %d vertices", ErrInvalidMesh, ti, len(target.Normals), n)
		}
		if len(target.Tangents) != 0 && len(target.Tangents) != n {
			return fmt.Errorf("%w: morph target %d has %d tangent deltas for %d vertices", ErrInvalidMesh, ti, len(target.Tangents), n)
		}
		for i, p := range target.Positions {
			if !finite3(p) {
				return fmt.Errorf("%w: morph target %d position delta %d is not finite", ErrInvalidMesh, ti, i)
			}
		}
		for i, v := range target.Normals {
			if !finite3(v) {
				return fmt.Errorf("%w: morph target %d normal delta %d is not finite", ErrInvalidMesh, ti, i)
			}
		}
		for i, v := range target.Tangents {
			if !finite3(v) {
				return fmt.Errorf("%w: morph target %d tangent delta %d is not finite", ErrInvalidMesh, ti, i)
			}
		}
		for set, uvs := range target.TexCoords {
			if len(uvs) != 0 && len(uvs) != n {
				return fmt.Errorf("%w: morph target %d has %d TEXCOORD_%d deltas for %d vertices", ErrInvalidMesh, ti, len(uvs), set, n)
			}
			for i, v := range uvs {
				if !finite(v.X) || !finite(v.Y) {
					return fmt.Errorf("%w: morph target %d TEXCOORD_%d delta %d is not finite", ErrInvalidMesh, ti, set, i)
				}
			}
		}
		for set, colors := range target.Colors {
			if len(colors) != 0 && len(colors) != n {
				return fmt.Errorf("%w: morph target %d has %d COLOR_%d deltas for %d vertices", ErrInvalidMesh, ti, len(colors), set, n)
			}
			for i, v := range colors {
				if !finite(v.X) || !finite(v.Y) || !finite(v.Z) || !finite(v.W) {
					return fmt.Errorf("%w: morph target %d COLOR_%d delta %d is not finite", ErrInvalidMesh, ti, set, i)
				}
			}
		}
	}
	if len(m.Weights) != 0 {
		if len(m.Weights) != len(m.Targets) {
			return fmt.Errorf("%w: %d initial weights for %d morph targets", ErrInvalidMesh, len(m.Weights), len(m.Targets))
		}
		for i, w := range m.Weights {
			if !finite(w) {
				return fmt.Errorf("%w: initial weight %d is not finite", ErrInvalidMesh, i)
			}
		}
	}
	return nil
}

// GPUMorphMesh is a [GPUMesh] whose vertex buffer is updated from a base mesh
// and morph target deltas whenever its weights change.
//
// It writes blended positions and renormalized normals into the same interleaved
// 32-byte [MeshVertexLayout] buffer that [GPUMesh] uses, so any pipeline built
// for [GPUMesh] draws a GPUMorphMesh without shader changes across every NSGo
// GPU backend (including WebGL 2 and OpenGL ES 3.0 without compute shaders).
//
// Call [GPUMorphMesh.SetWeights] when animation or gameplay updates morph
// weights, then [GPUMorphMesh.Update] on the engine goroutine before recording
// draws; Update is a no-op when weights have not changed. Use it from the
// engine goroutine, like the [gpu.Device] it came from.
type GPUMorphMesh struct {
	mesh          *GPUMesh
	basePositions []math3d.Vec3
	baseNormals   []math3d.Vec3
	baseUVs       []math3d.Vec2
	baseTangents  []math3d.Vec4
	targets       []MorphTarget
	weights       []float32
	blendedPos    []math3d.Vec3
	blendedNorm   []math3d.Vec3
	vertexBytes   []byte
	bounds        math3d.AABB
	cpuDirty      bool
	gpuDirty      bool
	// blendedUV holds UV set 0 morphed by the targets' TexCoords[0] deltas, or is nil while the vertex buffer takes baseUVs as they are.
	blendedUV []math3d.Vec2
}

// UploadMorphMesh validates m, blends its initial weights, and uploads its
// vertex buffer and optional index buffer onto dev, scoped to cx.
//
// A malformed mesh returns an error wrapping [ErrInvalidMesh] before any GPU
// resource is created; a device error is returned as reported by NSGo with no
// buffer left behind. Setting [MeshUpload.Retained] preserves the latest
// uploaded morphed vertex bytes across GPU device loss.
func UploadMorphMesh(cx *core.Scope, dev *gpu.Device, m MorphMesh, opts MeshUpload) (*GPUMorphMesh, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}

	n := len(m.Base.Positions)
	targets := make([]MorphTarget, len(m.Targets))
	for i, t := range m.Targets {
		targets[i] = MorphTarget{
			Positions: slices.Clone(t.Positions),
			Normals:   slices.Clone(t.Normals),
			Tangents:  slices.Clone(t.Tangents),
		}
		// The vertex buffer carries UV set 0 only, so only its deltas are kept.
		if len(t.TexCoords) > 0 && len(t.TexCoords[0]) != 0 {
			targets[i].TexCoords = [][]math3d.Vec2{slices.Clone(t.TexCoords[0])}
		}
	}
	weights := make([]float32, len(m.Targets))
	copy(weights, m.Weights)

	gm := &GPUMorphMesh{
		basePositions: slices.Clone(m.Base.Positions),
		baseNormals:   slices.Clone(m.Base.Normals),
		baseUVs:       slices.Clone(m.Base.UVs),
		baseTangents:  slices.Clone(m.Base.Tangents),
		targets:       targets,
		weights:       weights,
		blendedPos:    make([]math3d.Vec3, n),
		blendedNorm:   make([]math3d.Vec3, len(m.Base.Normals)),
		vertexBytes:   make([]byte, 0, n*MeshVertexStride),
		cpuDirty:      true,
	}
	if len(gm.baseUVs) > 0 && slices.ContainsFunc(targets, func(t MorphTarget) bool { return len(t.TexCoords) > 0 && len(t.TexCoords[0]) == len(gm.baseUVs) }) {
		gm.blendedUV = make([]math3d.Vec2, 0, len(gm.baseUVs))
	}
	gm.blendCPU()

	initial := Mesh{
		Positions: gm.blendedPos,
		Normals:   gm.blendedNorm,
		UVs:       gm.uvs(),
		Indices:   m.Base.Indices,
	}
	uploaded, err := uploadMesh(initial, opts, func(desc gpu.BufferDesc) (*gpu.Buffer, error) {
		return dev.CreateBuffer(cx, desc)
	})
	if err != nil {
		return nil, err
	}
	gm.mesh = uploaded
	gm.bounds = uploaded.bounds
	return gm, nil
}

// SetWeights updates the active morph target weights and marks the mesh dirty
// when any weight changes. Passing fewer weights than [GPUMorphMesh.TargetCount]
// (including nil) sets the remaining trailing weights to 0; passing more weights
// than targets, any non-finite weight, or calling on a nil receiver returns an
// error wrapping [ErrInvalidMesh] without modifying the current weights.
func (m *GPUMorphMesh) SetWeights(weights []float32) error {
	if m == nil {
		return fmt.Errorf("%w: nil morph mesh", ErrInvalidMesh)
	}
	if len(weights) > len(m.targets) {
		return fmt.Errorf("%w: %d weights for %d morph targets", ErrInvalidMesh, len(weights), len(m.targets))
	}
	for i, w := range weights {
		if !finite(w) {
			return fmt.Errorf("%w: morph weight %d is not finite", ErrInvalidMesh, i)
		}
	}

	changed := false
	for i := range m.weights {
		var next float32
		if i < len(weights) {
			next = weights[i]
		}
		if next != m.weights[i] {
			changed = true
			break
		}
	}
	if !changed {
		return nil
	}

	for i := range m.weights {
		if i < len(weights) {
			m.weights[i] = weights[i]
		} else {
			m.weights[i] = 0
		}
	}
	m.cpuDirty = true
	m.gpuDirty = true
	return nil
}

// TargetCount returns the number of morph targets on m, or 0 for a nil mesh.
func (m *GPUMorphMesh) TargetCount() int {
	if m == nil {
		return 0
	}
	return len(m.targets)
}

// Weights copies m's active morph weights into dst[:0] and returns the slice,
// reusing dst's backing array when it has enough capacity.
func (m *GPUMorphMesh) Weights(dst []float32) []float32 {
	if m == nil {
		return dst[:0]
	}
	return append(dst[:0], m.weights...)
}

// Dirty reports whether m has weight changes that have not yet been uploaded to
// the GPU vertex buffer via [GPUMorphMesh.Update].
func (m *GPUMorphMesh) Dirty() bool {
	return m != nil && m.gpuDirty
}

// Update blends any pending weight changes on the CPU and writes the updated
// interleaved vertex buffer onto dev, returning true when a GPU upload took
// place. It returns false without touching the GPU when weights have not
// changed or when dev or m is invalid; if the device is temporarily lost, m
// remains dirty so the next Update after restore uploads the pending weights.
func (m *GPUMorphMesh) Update(dev *gpu.Device) bool {
	if m == nil || !m.gpuDirty || dev == nil || !m.mesh.Valid() {
		return false
	}
	m.ensureBlended()
	blended := Mesh{
		Positions: m.blendedPos,
		Normals:   m.blendedNorm,
		UVs:       m.uvs(),
	}
	m.vertexBytes = blended.AppendVertexData(m.vertexBytes[:0])
	dev.WriteBuffer(m.mesh.VertexBuffer(), 0, m.vertexBytes)
	m.gpuDirty = false
	return true
}

// Tangents writes m's tangents for its current weights into dst[:0], reusing dst's backing array when it has enough capacity, and returns the slice: the base mesh's Tangents morphed as [MorphTangents] describes, against the blended normals. The vertex buffer has no tangent attribute, so a normal-mapped pipeline that reads tangents from a buffer of its own rewrites it from this after [GPUMorphMesh.Update]. It returns dst emptied when m is nil or its base mesh had no tangents.
func (m *GPUMorphMesh) Tangents(dst []math3d.Vec4) []math3d.Vec4 {
	if m == nil || len(m.baseTangents) == 0 {
		return dst[:0]
	}
	m.ensureBlended()
	return MorphTangents(dst, m.baseTangents, m.blendedNorm, m.targets, m.weights)
}

// Mesh returns the underlying [GPUMesh], or nil if m is nil.
func (m *GPUMorphMesh) Mesh() *GPUMesh {
	if m == nil {
		return nil
	}
	return m.mesh
}

// VertexBuffer returns the morphed interleaved vertex buffer, laid out as [MeshVertexLayout] describes.
func (m *GPUMorphMesh) VertexBuffer() *gpu.Buffer {
	if m == nil || m.mesh == nil {
		return nil
	}
	return m.mesh.VertexBuffer()
}

// IndexBuffer returns the index buffer, or nil for a non-indexed mesh.
func (m *GPUMorphMesh) IndexBuffer() *gpu.Buffer {
	if m == nil || m.mesh == nil {
		return nil
	}
	return m.mesh.IndexBuffer()
}

// IndexFormat returns the width of the index buffer's entries.
func (m *GPUMorphMesh) IndexFormat() gpu.IndexFormat {
	if m == nil || m.mesh == nil {
		return 0
	}
	return m.mesh.IndexFormat()
}

// Indexed reports whether the mesh draws through an index buffer.
func (m *GPUMorphMesh) Indexed() bool {
	return m != nil && m.mesh != nil && m.mesh.Indexed()
}

// VertexCount returns the number of vertices in the vertex buffer.
func (m *GPUMorphMesh) VertexCount() uint32 {
	if m == nil || m.mesh == nil {
		return 0
	}
	return m.mesh.VertexCount()
}

// IndexCount returns the number of indices, or zero for a non-indexed mesh.
func (m *GPUMorphMesh) IndexCount() uint32 {
	if m == nil || m.mesh == nil {
		return 0
	}
	return m.mesh.IndexCount()
}

// Triangles returns the number of triangles one draw of the mesh rasterizes.
func (m *GPUMorphMesh) Triangles() uint32 {
	if m == nil || m.mesh == nil {
		return 0
	}
	return m.mesh.Triangles()
}

// Bounds returns the object-space bounding box of the mesh for its current
// morph weights.
func (m *GPUMorphMesh) Bounds() math3d.AABB {
	if m == nil {
		return math3d.AABBEmpty()
	}
	m.ensureBlended()
	return m.bounds
}

// ByteSize returns the GPU memory the mesh's buffers hold, for [RenderStats] and [Budget] accounting.
func (m *GPUMorphMesh) ByteSize() uint64 {
	if m == nil {
		return 0
	}
	return m.mesh.ByteSize()
}

// Valid reports whether the mesh's GPU buffers are open and belong to a live device.
func (m *GPUMorphMesh) Valid() bool {
	return m != nil && m.mesh.Valid()
}

// Bind binds the vertex buffer to slot 0 and, for an indexed mesh, the index buffer to pass.
func (m *GPUMorphMesh) Bind(pass *gpu.RenderPass) {
	if m == nil {
		return
	}
	m.mesh.Bind(pass)
}

// Draw binds the mesh to pass and draws all of its triangles once.
func (m *GPUMorphMesh) Draw(pass *gpu.RenderPass) {
	if m == nil {
		return
	}
	m.mesh.Draw(pass)
}

// Close releases the mesh's GPU buffers now instead of when their scope is disposed. It is safe to call more than once.
func (m *GPUMorphMesh) Close() error {
	if m == nil {
		return nil
	}
	return m.mesh.Close()
}

func (m *GPUMorphMesh) ensureBlended() {
	if !m.cpuDirty {
		return
	}
	m.blendCPU()
}

func (m *GPUMorphMesh) blendCPU() {
	copy(m.blendedPos, m.basePositions)
	hasNormals := len(m.baseNormals) > 0
	if hasNormals {
		copy(m.blendedNorm, m.baseNormals)
	}

	morphedNormals := false
	for k, w := range m.weights {
		if w == 0 {
			continue
		}
		target := m.targets[k]
		if len(target.Positions) > 0 {
			for i, d := range target.Positions {
				m.blendedPos[i].X += d.X * w
				m.blendedPos[i].Y += d.Y * w
				m.blendedPos[i].Z += d.Z * w
			}
		}
		if hasNormals && len(target.Normals) > 0 {
			morphedNormals = true
			for i, d := range target.Normals {
				m.blendedNorm[i].X += d.X * w
				m.blendedNorm[i].Y += d.Y * w
				m.blendedNorm[i].Z += d.Z * w
			}
		}
	}

	if morphedNormals {
		for i := range m.blendedNorm {
			m.blendedNorm[i] = m.blendedNorm[i].Norm()
		}
	}
	if m.blendedUV != nil {
		m.blendedUV = MorphTexCoords(m.blendedUV, m.baseUVs, 0, m.targets, m.weights)
	}

	box := math3d.AABBEmpty()
	for _, p := range m.blendedPos {
		box = box.ExpandPoint(p)
	}
	m.bounds = box
	if m.mesh != nil {
		m.mesh.bounds = box
	}
	m.cpuDirty = false
}

// EvalMorphVertex evaluates morph target position and normal displacements for
// vertexIndex on the CPU, matching [GPUMorphMesh] and [MorphWGSL]. Normal
// renormalization runs only when at least one active target carries normal
// deltas, guarding against zero-length normals so NaN is never produced.
func EvalMorphVertex(basePos, baseNormal math3d.Vec3, vertexIndex int, targets []MorphTarget, weights []float32) (pos, normal math3d.Vec3) {
	pos, normal, _ = EvalMorphVertexTangent(basePos, baseNormal, math3d.Vec4{}, vertexIndex, targets, weights)
	return pos, normal
}

// EvalMorphVertexTangent evaluates morph target position, normal, and tangent
// displacements for vertexIndex on the CPU, matching [MorphWGSL]. Tangent W
// (handedness) is preserved from baseTangent.
func EvalMorphVertexTangent(basePos, baseNormal math3d.Vec3, baseTangent math3d.Vec4, vertexIndex int, targets []MorphTarget, weights []float32) (pos, normal math3d.Vec3, tangent math3d.Vec4) {
	pos = basePos
	normal = baseNormal
	t := math3d.Vec3{X: baseTangent.X, Y: baseTangent.Y, Z: baseTangent.Z}
	morphedNorm := false
	morphedTan := false
	n := min(len(targets), len(weights))
	for k := range n {
		w := weights[k]
		if w == 0 {
			continue
		}
		tgt := targets[k]
		if vertexIndex >= 0 && vertexIndex < len(tgt.Positions) {
			d := tgt.Positions[vertexIndex]
			pos.X += d.X * w
			pos.Y += d.Y * w
			pos.Z += d.Z * w
		}
		if vertexIndex >= 0 && vertexIndex < len(tgt.Normals) {
			morphedNorm = true
			d := tgt.Normals[vertexIndex]
			normal.X += d.X * w
			normal.Y += d.Y * w
			normal.Z += d.Z * w
		}
		if vertexIndex >= 0 && vertexIndex < len(tgt.Tangents) {
			morphedTan = true
			d := tgt.Tangents[vertexIndex]
			t.X += d.X * w
			t.Y += d.Y * w
			t.Z += d.Z * w
		}
	}
	if morphedNorm && normal.LenSq() > 1e-12 {
		normal = normal.Norm()
	}
	if morphedTan && t.LenSq() > 1e-12 {
		t = t.Norm()
	}
	tangent = math3d.Vec4{X: t.X, Y: t.Y, Z: t.Z, W: baseTangent.W}
	return pos, normal, tangent
}

// MorphTangents writes base's tangents morphed by targets at weights into dst[:0], reusing dst's backing array when it has enough capacity, and returns the slice. Each tangent's xyz gets the weighted Tangents deltas of the targets added, is made orthogonal to normals[i], the morphed normal, when normals holds one per tangent, and is normalized; W, the handedness, is kept, since glTF morphs only xyz. A tangent the deltas collapse onto its normal falls back to its base direction made orthogonal to that normal, or to any direction orthogonal to it. When no target with a non-zero weight has Tangents deltas, or Normals deltas while normals is given, base is copied as it is. Weights beyond len(targets) and targets beyond len(weights) are ignored, and a target whose Tangents do not hold one delta per base tangent adds nothing. dst must not share base's backing array.
func MorphTangents(dst, base []math3d.Vec4, normals []math3d.Vec3, targets []MorphTarget, weights []float32) []math3d.Vec4 {
	dst = append(dst[:0], base...)
	n := len(base)
	morphed := false
	for k, w := range weights {
		if w == 0 || k >= len(targets) {
			continue
		}
		t := &targets[k]
		if len(t.Normals) == n && len(normals) == n {
			morphed = true
		}
		if len(t.Tangents) != n {
			continue
		}
		morphed = true
		for i, d := range t.Tangents {
			dst[i].X += d.X * w
			dst[i].Y += d.Y * w
			dst[i].Z += d.Z * w
		}
	}
	if !morphed {
		return dst
	}
	for i := range dst {
		t := math3d.Vec3{X: dst[i].X, Y: dst[i].Y, Z: dst[i].Z}
		b := math3d.Vec3{X: base[i].X, Y: base[i].Y, Z: base[i].Z}
		var nrm math3d.Vec3
		if len(normals) == n {
			nrm = normals[i].Norm()
		}
		if nrm != (math3d.Vec3{}) {
			t = t.Sub(nrm.Scale(nrm.Dot(t)))
			b = b.Sub(nrm.Scale(nrm.Dot(b)))
			if t.LenSq() <= 1e-12 {
				t = b
			}
			if t.LenSq() <= 1e-12 {
				t = anyPerpendicular(nrm)
			}
		} else if t.LenSq() <= 1e-12 {
			t = b
		}
		t = t.Norm()
		dst[i] = math3d.Vec4{X: t.X, Y: t.Y, Z: t.Z, W: base[i].W}
	}
	return dst
}

// uvs returns the UV set 0 the vertex buffer holds: the blended one when a target has TexCoords[0] deltas, else the base one.
func (m *GPUMorphMesh) uvs() []math3d.Vec2 {
	if m.blendedUV != nil {
		return m.blendedUV
	}
	return m.baseUVs
}

// MorphTexCoords writes base, a mesh's UV set set as [MorphTarget].TexCoords numbers it, morphed by the targets' TexCoords[set] deltas at weights into dst[:0], reusing dst's backing array when it has enough capacity, and returns the slice: base[i] plus the sum of weights[k] * targets[k].TexCoords[set][i]. Weights beyond len(targets) and targets beyond len(weights) are ignored, and a target whose set does not hold one delta per base entry adds nothing. dst must not share base's backing array.
func MorphTexCoords(dst, base []math3d.Vec2, set int, targets []MorphTarget, weights []float32) []math3d.Vec2 {
	dst = append(dst[:0], base...)
	for k, w := range weights {
		if w == 0 || k >= len(targets) || set < 0 || set >= len(targets[k].TexCoords) || len(targets[k].TexCoords[set]) != len(base) {
			continue
		}
		for i, d := range targets[k].TexCoords[set] {
			dst[i].X += d.X * w
			dst[i].Y += d.Y * w
		}
	}
	return dst
}

// MorphColors writes base, a mesh's linear RGBA color set set as [MorphTarget].Colors numbers it, morphed by the targets' Colors[set] deltas at weights into dst[:0], reusing dst's backing array when it has enough capacity, and returns the slice: base[i] plus the sum of weights[k] * targets[k].Colors[set][i], each component clamped to [0, 1], the range of a glTF vertex color. When no target with a non-zero weight has deltas for the set, base is copied as it is. Weights beyond len(targets) and targets beyond len(weights) are ignored, and a target whose set does not hold one delta per base entry adds nothing. dst must not share base's backing array.
func MorphColors(dst, base []math3d.Vec4, set int, targets []MorphTarget, weights []float32) []math3d.Vec4 {
	dst = append(dst[:0], base...)
	morphed := false
	for k, w := range weights {
		if w == 0 || k >= len(targets) || set < 0 || set >= len(targets[k].Colors) || len(targets[k].Colors[set]) != len(base) {
			continue
		}
		morphed = true
		for i, d := range targets[k].Colors[set] {
			dst[i] = dst[i].Add(d.Scale(w))
		}
	}
	if morphed {
		for i, c := range dst {
			dst[i] = math3d.Vec4{X: clamp01(c.X), Y: clamp01(c.Y), Z: clamp01(c.Z), W: clamp01(c.W)}
		}
	}
	return dst
}
