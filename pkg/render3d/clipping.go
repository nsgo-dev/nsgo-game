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

// MaxClipPlanes is the maximum number of active world-space clipping planes supported in one [ClipPlanes] uniform block.
const MaxClipPlanes = 8

// ClipPlanesUniformSize is the byte size of the 16-byte-aligned uniform block [ClipPlanes.Encode] writes, matching struct ClipPlanesUniform in [ClipPlanesStructWGSL]: one vec4<u32> header (count, intersection, 0, 0) followed by [MaxClipPlanes] vec4<f32> plane equations (nx, ny, nz, d) = 144 bytes.
const ClipPlanesUniformSize = 16 + MaxClipPlanes*16

// ErrInvalidClipPlane is wrapped by validation errors returned by [ClipPlane.Validate], [ClipPlanes.Validate], [NewGPUClipPlanes], and [GPUClipPlanes.Update].
var ErrInvalidClipPlane = errors.New("render3d: invalid clip plane")

// ClipPlane is a world-space clipping half-space defined by:
//
//	dot(worldPos, Normal) + Distance >= 0
//
// Fragments whose world position satisfies dot(worldPos, Normal) + Distance < 0 are discarded.
type ClipPlane struct {
	Normal   math3d.Vec3
	Distance float32
}

// NewClipPlane returns a normalized [ClipPlane] from normal and distance (scaling both Normal and Distance by 1/|Normal| so the half-space boundary is preserved and [ClipPlane.SignedDistance] returns Euclidean distance). If normal is zero or non-finite, or distance is non-finite, NewClipPlane returns the zero [ClipPlane].
func NewClipPlane(normal math3d.Vec3, distance float32) ClipPlane {
	p, ok := (ClipPlane{Normal: normal, Distance: distance}).Normalized()
	if !ok {
		return ClipPlane{}
	}
	return p
}

// ClipPlaneFromPointNormal returns a unit-normal [ClipPlane] passing through point whose kept half-space lies in the direction of normal (dot(worldPos - point, unitNormal) >= 0). Returns the zero [ClipPlane] when point or normal is non-finite or normal is zero.
func ClipPlaneFromPointNormal(point, normal math3d.Vec3) ClipPlane {
	if !finite3(point) || !finite3(normal) {
		return ClipPlane{}
	}
	lenSq := normal.LenSq()
	if lenSq <= 1e-12 || math.IsInf(float64(lenSq), 0) {
		return ClipPlane{}
	}
	n := normal.Scale(float32(1.0 / math.Sqrt(float64(lenSq))))
	d := -n.Dot(point)
	if !finite3(n) || !finite(d) {
		return ClipPlane{}
	}
	return ClipPlane{Normal: n, Distance: d}
}

// Validate checks that Normal is finite and non-zero and that Distance is finite. Every error wraps [ErrInvalidClipPlane].
func (p ClipPlane) Validate() error {
	if !finite3(p.Normal) || p.Normal.LenSq() <= 1e-12 || math.IsInf(float64(p.Normal.LenSq()), 0) {
		return fmt.Errorf("%w: normal %v must be finite and non-zero", ErrInvalidClipPlane, p.Normal)
	}
	if !finite(p.Distance) {
		return fmt.Errorf("%w: distance %v must be finite", ErrInvalidClipPlane, p.Distance)
	}
	if _, ok := p.Normalized(); !ok {
		return fmt.Errorf("%w: normalized plane overflows float32", ErrInvalidClipPlane)
	}
	return nil
}

// Normalized returns p with Normal scaled to unit length and Distance scaled by the same factor, and true; it returns (ClipPlane{}, false) when p has a zero or non-finite normal or non-finite distance.
func (p ClipPlane) Normalized() (ClipPlane, bool) {
	if !finite3(p.Normal) || !finite(p.Distance) {
		return ClipPlane{}, false
	}
	lenSq := p.Normal.LenSq()
	if lenSq <= 1e-12 || math.IsInf(float64(lenSq), 0) {
		return ClipPlane{}, false
	}
	invLen := float32(1.0 / math.Sqrt(float64(lenSq)))
	n := p.Normal.Scale(invLen)
	d := p.Distance * invLen
	if !finite3(n) || !finite(d) {
		return ClipPlane{}, false
	}
	return ClipPlane{Normal: n, Distance: d}, true
}

// SignedDistance evaluates dot(worldPos, n) + d using p's normalized plane equation, returning 0 when p is invalid.
func (p ClipPlane) SignedDistance(worldPos math3d.Vec3) float32 {
	np, ok := p.Normalized()
	if !ok {
		return 0
	}
	return worldPos.Dot(np.Normal) + np.Distance
}

// Clips reports whether worldPos lies on the clipped side (dot(worldPos, n) + d < 0) of p. Invalid or zero-normal planes never clip.
func (p ClipPlane) Clips(worldPos math3d.Vec3) bool {
	np, ok := p.Normalized()
	if !ok {
		return false
	}
	return worldPos.Dot(np.Normal)+np.Distance < 0
}

// ClipPlanes configures up to [MaxClipPlanes] arbitrary world-space clipping planes.
//
// In union mode (Intersection == false, default), a fragment is discarded if ANY active plane clips it (dot(worldPos, n) + d < 0).
// In intersection mode (Intersection == true), a fragment is discarded ONLY if ALL active planes clip it (when at least one plane is active).
// When ClipShadows is true, shadow casters route through the fragment-stage cutout shadow pass so shadows match the clipped geometry; when false, shadow maps retain full unclipped shadows.
type ClipPlanes struct {
	Planes       []ClipPlane
	Intersection bool
	ClipShadows  bool
}

// Validate checks that len(c.Planes) <= [MaxClipPlanes] and every plane passes [ClipPlane.Validate]. Every error wraps [ErrInvalidClipPlane].
func (c ClipPlanes) Validate() error {
	if len(c.Planes) > MaxClipPlanes {
		return fmt.Errorf("%w: %d clip planes exceed MaxClipPlanes (%d)", ErrInvalidClipPlane, len(c.Planes), MaxClipPlanes)
	}
	for i, p := range c.Planes {
		if err := p.Validate(); err != nil {
			return fmt.Errorf("%w: plane[%d]: %v", ErrInvalidClipPlane, i, err)
		}
	}
	return nil
}

// Sanitized returns a copy of c retaining up to [MaxClipPlanes] valid normalized planes (skipping zero-normal or non-finite planes so malformed inputs never upload NaN/Inf to the GPU).
func (c ClipPlanes) Sanitized() ClipPlanes {
	out := ClipPlanes{
		Intersection: c.Intersection,
		ClipShadows:  c.ClipShadows,
	}
	if len(c.Planes) == 0 {
		return out
	}
	planes := make([]ClipPlane, 0, min(len(c.Planes), MaxClipPlanes))
	for _, p := range c.Planes {
		if len(planes) >= MaxClipPlanes {
			break
		}
		if np, ok := p.Normalized(); ok {
			planes = append(planes, np)
		}
	}
	out.Planes = planes
	return out
}

// Clone returns a deep copy of c with an independent Planes backing slice.
func (c ClipPlanes) Clone() ClipPlanes {
	out := ClipPlanes{
		Intersection: c.Intersection,
		ClipShadows:  c.ClipShadows,
	}
	if len(c.Planes) > 0 {
		out.Planes = append([]ClipPlane(nil), c.Planes...)
	}
	return out
}

// Equal reports whether c and other have identical Intersection, ClipShadows, and Planes slices.
func (c ClipPlanes) Equal(other ClipPlanes) bool {
	if c.Intersection != other.Intersection || c.ClipShadows != other.ClipShadows || len(c.Planes) != len(other.Planes) {
		return false
	}
	for i := range c.Planes {
		if c.Planes[i] != other.Planes[i] {
			return false
		}
	}
	return true
}

// ActiveCount returns the number of valid planes in c (up to [MaxClipPlanes]).
func (c ClipPlanes) ActiveCount() int {
	n := 0
	for _, p := range c.Planes {
		if n >= MaxClipPlanes {
			break
		}
		if _, ok := p.Normalized(); ok {
			n++
		}
	}
	return n
}

// Active reports whether c contains at least one valid clipping plane.
func (c ClipPlanes) Active() bool {
	return c.ActiveCount() > 0
}

// ShouldClip evaluates c at worldPos using the exact same sanitized plane equations and union/intersection semantics as clip_planes_should_discard in [ClipPlanesStructWGSL].
func (c ClipPlanes) ShouldClip(worldPos math3d.Vec3) bool {
	count := 0
	if c.Intersection {
		for _, p := range c.Planes {
			if count >= MaxClipPlanes {
				break
			}
			np, ok := p.Normalized()
			if !ok {
				continue
			}
			count++
			if !(worldPos.Dot(np.Normal)+np.Distance < 0) {
				return false
			}
		}
		return count > 0
	}
	for _, p := range c.Planes {
		if count >= MaxClipPlanes {
			break
		}
		np, ok := p.Normalized()
		if !ok {
			continue
		}
		count++
		if worldPos.Dot(np.Normal)+np.Distance < 0 {
			return true
		}
	}
	return false
}

// Encode writes c into dst[:ClipPlanesUniformSize] in the 16-byte-aligned little-endian layout declared by [ClipPlanesStructWGSL], sanitizing and normalizing planes and zeroing unused slots. It panics if len(dst) < [ClipPlanesUniformSize].
func (c ClipPlanes) Encode(dst []byte) []byte {
	if len(dst) < ClipPlanesUniformSize {
		panic("render3d: ClipPlanes.Encode: dst shorter than ClipPlanesUniformSize")
	}
	dst = dst[:ClipPlanesUniformSize]
	clear(dst)
	var count uint32
	for _, p := range c.Planes {
		if int(count) >= MaxClipPlanes {
			break
		}
		np, ok := p.Normalized()
		if !ok {
			continue
		}
		off := 16 + int(count)*16
		putVec4(dst[off:off+16], math3d.Vec4{X: np.Normal.X, Y: np.Normal.Y, Z: np.Normal.Z, W: np.Distance})
		count++
	}
	binary.LittleEndian.PutUint32(dst[0:4], count)
	if c.Intersection {
		binary.LittleEndian.PutUint32(dst[4:8], 1)
	}
	return dst
}

// AppendUniformData appends c's [ClipPlanesUniformSize]-byte uniform block to dst without allocating when dst has sufficient spare capacity.
func (c ClipPlanes) AppendUniformData(dst []byte) []byte {
	start := len(dst)
	dst = grow(dst, ClipPlanesUniformSize)
	c.Encode(dst[start : start+ClipPlanesUniformSize])
	return dst
}

// ClipPlanesStructWGSL declares struct ClipPlanesUniform and the portable clip_planes_should_discard(cp, world_pos) helper matching [ClipPlanes.ShouldClip].
const ClipPlanesStructWGSL = `struct ClipPlanesUniform {
	params: vec4<u32>,
	planes: array<vec4<f32>, 8>,
}

fn clip_planes_should_discard(cp: ClipPlanesUniform, world_pos: vec3<f32>) -> bool {
	let count = min(cp.params.x, 8u);
	if (count == 0u) {
		return false;
	}
	if (cp.params.y != 0u) {
		for (var i: u32 = 0u; i < 8u; i = i + 1u) {
			if (i >= count) {
				break;
			}
			let p = cp.planes[i];
			if (!(dot(world_pos, p.xyz) + p.w < 0.0)) {
				return false;
			}
		}
		return true;
	}
	for (var i: u32 = 0u; i < 8u; i = i + 1u) {
		if (i >= count) {
			break;
		}
		let p = cp.planes[i];
		if (dot(world_pos, p.xyz) + p.w < 0.0) {
			return true;
		}
	}
	return false;
}
`

// ClipPlanesWGSLAt declares [ClipPlanesStructWGSL], a uniform binding clip_planes at @group(group) @binding(binding), and clip_planes_discard(world_pos) -> bool.
func ClipPlanesWGSLAt(group, binding uint32) string {
	return fmt.Sprintf(`%s
@group(%d) @binding(%d) var<uniform> clip_planes: ClipPlanesUniform;

fn clip_planes_discard(world_pos: vec3<f32>) -> bool {
	return clip_planes_should_discard(clip_planes, world_pos);
}
`, ClipPlanesStructWGSL, group, binding)
}

// ClipPlanesWGSLForGroup returns [ClipPlanesWGSLAt](group, 0).
func ClipPlanesWGSLForGroup(group uint32) string {
	return ClipPlanesWGSLAt(group, 0)
}

// ClipPlanesBufferOptions configures [NewGPUClipPlanes].
type ClipPlanesBufferOptions struct {
	// Label prefixes GPU debug labels. Defaults to "render3d.clip_planes".
	Label string
	// Retained keeps a CPU shadow copy of the uniform buffer and bind group across GPU device loss.
	Retained bool
}

// GPUClipPlanes owns a scope-managed uniform buffer ([ClipPlanesUniformSize] bytes), bind group layout, and bind group exposing [ClipPlanes] to built-in [render3d] pipelines (via MaterialPipelineOptions.ClipPlanesLayout, ExtendedMaterialPipelineOptions.ClipPlanesLayout, OpticalMaterialPipelineOptions.ClipPlanesLayout, LitPBRPipelineOptions.ClipPlanesLayout, UnlitPipelineOptions.ClipPlanesLayout, or ToonPipelineOptions.ClipPlanesLayout).
type GPUClipPlanes struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	layout  *gpu.BindGroupLayout
	group   *gpu.BindGroup
	planes  ClipPlanes
	scratch [ClipPlanesUniformSize]byte
	trackID uint64
}

// ClipPlanesBindGroupLayout creates a single-binding fragment uniform bind group layout matching [ClipPlanesWGSLForGroup].
func ClipPlanesBindGroupLayout(cx *core.Scope, dev *gpu.Device) (*gpu.BindGroupLayout, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidClipPlane)
	}
	var layout *gpu.BindGroupLayout
	var err error
	runInScope(cx, func() {
		layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
			Label: "render3d.clip_planes.layout",
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:    0,
				Visibility: gpu.StageFragment,
				Type:       gpu.BindingUniform,
			}},
		})
	})
	return layout, err
}

// NewGPUClipPlanes creates a scope-owned [GPUClipPlanes] initialized with initial on dev. Invalid or zero-normal planes in initial are sanitized cleanly during upload; pass [ClipPlanes.Validate] first if strict rejection is desired.
func NewGPUClipPlanes(cx *core.Scope, dev *gpu.Device, initial ClipPlanes, opts ClipPlanesBufferOptions) (*GPUClipPlanes, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: owning scope is disposed", ErrInvalidClipPlane)
	}
	label := opts.Label
	if label == "" {
		label = "render3d.clip_planes"
	}

	san := initial.Sanitized()
	child := ownedChildScope(cx)
	g := &GPUClipPlanes{
		scope:  child,
		planes: san,
	}
	ok := false
	defer func() {
		if !ok {
			_ = g.Close()
		}
	}()

	san.Encode(g.scratch[:])
	var err error
	runInScope(child, func() {
		g.buf, err = dev.CreateBuffer(child, gpu.BufferDesc{
			Label:    label + ".uniforms",
			Size:     ClipPlanesUniformSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Data:     g.scratch[:],
			Retained: opts.Retained,
		})
		if err != nil {
			return
		}
		g.layout, err = dev.CreateBindGroupLayoutDesc(child, gpu.BindGroupLayoutDesc{
			Label:    label + ".layout",
			Retained: opts.Retained,
			Entries: []gpu.BindGroupLayoutEntry{{
				Binding:    0,
				Visibility: gpu.StageFragment,
				Type:       gpu.BindingUniform,
			}},
		})
		if err != nil {
			return
		}
		g.group, err = dev.CreateBindGroupDesc(child, gpu.BindGroupDesc{
			Label:  label + ".group",
			Layout: g.layout,
			Entries: []gpu.BindGroupEntry{{
				Binding: 0,
				Buffer:  g.buf,
				Size:    ClipPlanesUniformSize,
			}},
		})
	})
	if err != nil {
		return nil, err
	}
	g.trackID = trackGPUResource(child, GPUResource{
		Label: label + ".uniforms",
		Kind:  GPUResourceBuffer,
		Bytes: g.buf.Size(),
		Owner: "clip_planes",
	})
	ok = true
	return g, nil
}

// Update writes planes into g's uniform buffer on dev without reallocating GPU objects. Invalid or zero-normal planes are skipped cleanly during encoding.
func (g *GPUClipPlanes) Update(dev *gpu.Device, planes ClipPlanes) error {
	if !g.Valid() {
		return fmt.Errorf("%w: clip planes buffer is not valid", ErrInvalidClipPlane)
	}
	if dev == nil || dev.IsLost() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	san := planes.Sanitized()
	san.Encode(g.scratch[:])
	dev.WriteBuffer(g.buf, 0, g.scratch[:])
	g.planes = san
	return nil
}

// Layout returns the bind group layout to pass as ClipPlanesLayout in pipeline options, or nil for a nil receiver.
func (g *GPUClipPlanes) Layout() *gpu.BindGroupLayout {
	if g == nil {
		return nil
	}
	return g.layout
}

// BindGroup returns the underlying bind group, or nil for a nil receiver.
func (g *GPUClipPlanes) BindGroup() *gpu.BindGroup {
	if g == nil {
		return nil
	}
	return g.group
}

// UniformBuffer returns the underlying uniform buffer, or nil for a nil receiver.
func (g *GPUClipPlanes) UniformBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.buf
}

// BindAt binds g at bind group slot group on pass. Records nothing when g is invalid or pass is nil.
func (g *GPUClipPlanes) BindAt(pass *gpu.RenderPass, group uint32) {
	if !g.Valid() || pass == nil {
		return
	}
	pass.SetBindGroup(group, g.group)
}

// Planes returns a defensive copy of the most recently uploaded [ClipPlanes].
func (g *GPUClipPlanes) Planes() ClipPlanes {
	if g == nil {
		return ClipPlanes{}
	}
	return g.planes.Clone()
}

// ByteSize returns the GPU buffer memory held by g, or zero for a nil receiver.
func (g *GPUClipPlanes) ByteSize() uint64 {
	if g == nil || g.buf == nil {
		return 0
	}
	return g.buf.Size()
}

// Valid reports whether g's uniform buffer, layout, and bind group are open on a live device.
func (g *GPUClipPlanes) Valid() bool {
	return g != nil && g.buf != nil && g.buf.Valid() && g.layout != nil && g.layout.Valid() && g.group != nil && g.group.Valid()
}

// Close releases all GPU resources owned by g. Safe to call on nil or more than once.
func (g *GPUClipPlanes) Close() error {
	if g == nil {
		return nil
	}
	untrackGPUResource(g.trackID)
	g.trackID = 0
	var err error
	if g.group != nil {
		err = errors.Join(err, g.group.Close())
		g.group = nil
	}
	if g.layout != nil {
		err = errors.Join(err, g.layout.Close())
		g.layout = nil
	}
	if g.buf != nil {
		err = errors.Join(err, g.buf.Close())
		g.buf = nil
	}
	if g.scope != nil {
		g.scope.Dispose()
		g.scope = nil
	}
	return err
}

// injectClipPlanesWGSL injects ClipPlanesWGSLForGroup(group) before the first @fragment entry point and inserts a clip_planes_discard(in.world_pos) check immediately after discardAnchor (which must sit after all uniform-control-flow textureSample/derivative calls).
func injectClipPlanesWGSL(src string, group uint32, discardAnchor string) (string, error) {
	fragIdx := strings.Index(src, "\n@fragment\n")
	if fragIdx < 0 {
		return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: shader has no @fragment stage for clip planes"}
	}
	anchorIdx := strings.Index(src[fragIdx:], discardAnchor)
	if anchorIdx < 0 {
		return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: shader has no discard anchor for clip planes"}
	}
	insertAt := fragIdx + anchorIdx + len(discardAnchor)
	clipCheck := "\tif (clip_planes_discard(in.world_pos)) {\n\t\tdiscard;\n\t}\n"
	return src[:fragIdx] + "\n" + ClipPlanesWGSLForGroup(group) + src[fragIdx:insertAt] + clipCheck + src[insertAt:], nil
}

// materialWithClipPlanes injects world-space clipping plane evaluation into MaterialWGSL / ExtendedMaterialWGSL / OpticalMaterialWGSL shaders after uniform-control-flow texture sampling and visibility dither discards.
func materialWithClipPlanes(src string, group uint32) (string, error) {
	const anchor = "\tlet vis_dissolve = material.visibility.y & 65535u;\n"
	fragIdx := strings.Index(src, "\n@fragment\n")
	if fragIdx < 0 {
		return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: material shader has no @fragment stage for clip planes"}
	}
	// Insert right before vis_dissolve (which is after all textureSample/dpdx/dpdy and alpha-mask/alpha-hash discards).
	anchorIdx := strings.Index(src[fragIdx:], anchor)
	if anchorIdx < 0 {
		return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: material shader has no anchor for clip planes"}
	}
	insertAt := fragIdx + anchorIdx
	clipCheck := "\tif (clip_planes_discard(in.world_pos)) {\n\t\tdiscard;\n\t}\n"
	return src[:fragIdx] + "\n" + ClipPlanesWGSLForGroup(group) + src[fragIdx:insertAt] + clipCheck + src[insertAt:], nil
}

// litPBRWithClipPlanes injects world-space clipping plane evaluation into LitPBRWGSL variants.
func litPBRWithClipPlanes(src string, group uint32) (string, error) {
	const anchor = "\tlet vis_dissolve = pbr_draw.visibility.y & 65535u;\n"
	fragIdx := strings.Index(src, "\n@fragment\n")
	if fragIdx < 0 {
		return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: lit PBR shader has no @fragment stage for clip planes"}
	}
	anchorIdx := strings.Index(src[fragIdx:], anchor)
	if anchorIdx < 0 {
		return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: lit PBR shader has no anchor for clip planes"}
	}
	insertAt := fragIdx + anchorIdx
	clipCheck := "\tif (clip_planes_discard(in.world_pos)) {\n\t\tdiscard;\n\t}\n"
	return src[:fragIdx] + "\n" + ClipPlanesWGSLForGroup(group) + src[fragIdx:insertAt] + clipCheck + src[insertAt:], nil
}

// unlitWithClipPlanes transforms UnlitWGSL to forward world_pos from vs_main and discard clipped fragments in both fs_main and fs_linear after uniform-control-flow textureSample.
func unlitWithClipPlanes(group uint32) (string, error) {
	src := UnlitWGSL
	const oldOut = `struct UnlitVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
}`
	const newOut = `struct UnlitVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) color: vec4<f32>,
	@location(2) world_pos: vec3<f32>,
}`
	if !strings.Contains(src, oldOut) {
		return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: unlit shader missing UnlitVertexOut"}
	}
	src = strings.Replace(src, oldOut, newOut, 1)

	const oldVS = "\tout.color = in.color;\n\treturn out;\n}"
	const newVS = "\tout.color = in.color;\n\tout.world_pos = in.pos;\n\treturn out;\n}"
	if !strings.Contains(src, oldVS) {
		return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: unlit shader missing vs_main return"}
	}
	src = strings.Replace(src, oldVS, newVS, 1)

	fragIdx := strings.Index(src, "\n@fragment\n")
	if fragIdx < 0 {
		return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: unlit shader missing @fragment"}
	}
	src = src[:fragIdx] + "\n" + ClipPlanesWGSLForGroup(group) + src[fragIdx:]

	const sampleLine = "\tlet texel = textureSample(unlit_tex, unlit_samp, in.uv);\n"
	const sampleClip = "\tlet texel = textureSample(unlit_tex, unlit_samp, in.uv);\n\tif (clip_planes_discard(in.world_pos)) {\n\t\tdiscard;\n\t}\n"
	if strings.Count(src, sampleLine) != 2 {
		return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: unlit shader missing fragment sample anchors"}
	}
	src = strings.ReplaceAll(src, sampleLine, sampleClip)
	return src, nil
}

// toonWithClipPlanes injects world-space clipping plane evaluation into ToonWGSL or ToonOutlineWGSL shaders at @group(group).
func toonWithClipPlanes(src string, group uint32) (string, error) {
	if strings.Contains(src, "fn fs_outline(") {
		const oldOut = `struct ToonOutlineOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
}`
		const newOut = `struct ToonOutlineOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) color: vec4<f32>,
	@location(1) world_pos: vec3<f32>,
}`
		if !strings.Contains(src, oldOut) {
			return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: toon outline shader missing ToonOutlineOut"}
		}
		src = strings.Replace(src, oldOut, newOut, 1)
		const oldVS = "\tout.color = toon_outline_color(raw_n);\n\treturn out;"
		const newVS = "\tout.color = toon_outline_color(raw_n);\n\tout.world_pos = world_pos;\n\treturn out;"
		if !strings.Contains(src, oldVS) {
			return "", gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: toon outline shader missing vs_outline"}
		}
		src = strings.Replace(src, oldVS, newVS, 1)
		const oldFS = "fn fs_outline(in: ToonOutlineOut) -> @location(0) vec4<f32> {\n"
		return injectClipPlanesWGSL(src, group, oldFS)
	}
	// Insert after matcap_sample so every textureSample in ToonWGSL executes in uniform control flow.
	const anchor = "\tlet matcap_sample = textureSample(matcap_tex, matcap_samp, matcap_uv);\n"
	return injectClipPlanesWGSL(src, group, anchor)
}

// shadowClipUniformSize is the byte size of the paired primary + secondary clip plane uniform block used by clipped shadow cutout passes (2 * ClipPlanesUniformSize = 288 bytes).
const shadowClipUniformSize = 2 * ClipPlanesUniformSize

// shadowClipUniformKey is the encoded bytes of a shadow caster's active primary and secondary clipping planes, used to deduplicate dynamic-offset clip slots across draws and cascades in a frame.
type shadowClipUniformKey [shadowClipUniformSize]byte

func shadowCutoutHasActiveClip(c ShadowCutout) bool {
	return (c.ClipPlanes != nil && c.ClipPlanes.ClipShadows && c.ClipPlanes.Active()) ||
		(c.SecondaryClipPlanes != nil && c.SecondaryClipPlanes.ClipShadows && c.SecondaryClipPlanes.Active())
}

func encodeShadowClipPlanes(c ShadowCutout) shadowClipUniformKey {
	var key shadowClipUniformKey
	if c.ClipPlanes != nil && c.ClipPlanes.ClipShadows && c.ClipPlanes.Active() {
		c.ClipPlanes.Encode(key[:ClipPlanesUniformSize])
	}
	if c.SecondaryClipPlanes != nil && c.SecondaryClipPlanes.ClipShadows && c.SecondaryClipPlanes.Active() {
		c.SecondaryClipPlanes.Encode(key[ClipPlanesUniformSize:])
	}
	return key
}

// shadowClipFragmentWGSL is the clipped shadow cutout fragment entry fs_shadow_cutout with the cutout texture/sampler at @group(%[1]d) and the paired ShadowClipUniform at @group(%[2]d) @binding(0). Clipping runs before textureSampleLevel so clipped shadow fragments exit immediately.
const shadowClipFragmentWGSL = `
` + ClipPlanesStructWGSL + `
struct ShadowClipUniform {
	primary: ClipPlanesUniform,
	secondary: ClipPlanesUniform,
}

@group(%[1]d) @binding(0) var shadow_cutout_tex: texture_2d<f32>;
@group(%[1]d) @binding(1) var shadow_cutout_samp: sampler;
@group(%[2]d) @binding(0) var<uniform> shadow_clip: ShadowClipUniform;

fn shadow_cutout_hash(frag_xy: vec2<f32>) -> f32 {
	let p = floor(frag_xy);
	return fract(52.9829189 * fract(dot(p, vec2<f32>(0.06711056, 0.00583715))));
}

fn shadow_cutout_triplanar_weights(local_n: vec3<f32>) -> vec3<f32> {
	var n = vec3<f32>(0.0, 1.0, 0.0);
	let len2 = dot(local_n, local_n);
	if (len2 > 1e-12 && len2 < 1e30) {
		n = local_n / sqrt(len2);
	}
	let an = max(abs(n), vec3<f32>(0.0001, 0.0001, 0.0001));
	let pw = pow(an, vec3<f32>(4.0, 4.0, 4.0));
	let sum = max(pw.x + pw.y + pw.z, 1e-6);
	return pw / sum;
}

@fragment
fn fs_shadow_cutout(in: ShadowCutoutVertexOut) {
	if (clip_planes_should_discard(shadow_clip.primary, in.world_pos) || clip_planes_should_discard(shadow_clip.secondary, in.world_pos)) {
		discard;
	}
	var texel: vec4<f32>;
	if (in.params.z > 0.5) {
		let tw = shadow_cutout_triplanar_weights(in.local_normal);
		let scale = in.uv_transform.xy;
		let offset = in.uv_transform.zw;
		let uv_x = vec2<f32>(in.local_pos.z, -in.local_pos.y) * scale + offset;
		let uv_y = vec2<f32>(in.local_pos.x, in.local_pos.z) * scale + offset;
		let uv_z = vec2<f32>(in.local_pos.x, -in.local_pos.y) * scale + offset;
		texel = textureSampleLevel(shadow_cutout_tex, shadow_cutout_samp, uv_x, 0.0) * tw.x
			+ textureSampleLevel(shadow_cutout_tex, shadow_cutout_samp, uv_y, 0.0) * tw.y
			+ textureSampleLevel(shadow_cutout_tex, shadow_cutout_samp, uv_z, 0.0) * tw.z;
	} else {
		texel = textureSampleLevel(shadow_cutout_tex, shadow_cutout_samp, in.uv, 0.0);
	}
	let alpha = in.params.x * texel.a;
	if (in.params.y > 0.0 && alpha < in.params.y) {
		discard;
	}
	if (in.params.w > 0.5 && alpha <= shadow_cutout_hash(in.clip.xy)) {
		discard;
	}
}
`

const shadowCutoutClippedCommonWGSL = `struct ShadowCutoutVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct ShadowCutoutColoredVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
	@location(3) color: vec4<f32>,
}

struct ShadowCutoutVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
	@location(1) local_pos: vec3<f32>,
	@location(2) local_normal: vec3<f32>,
	@location(3) params: vec4<f32>,
	@location(4) uv_transform: vec4<f32>,
	@location(5) world_pos: vec3<f32>,
}

fn shadow_cutout_vertex(clip: vec4<f32>, world_pos: vec3<f32>, pos: vec3<f32>, normal: vec3<f32>, uv: vec2<f32>, color_alpha: f32, params: vec4<f32>, uv_transform: vec4<f32>) -> ShadowCutoutVertexOut {
	var out: ShadowCutoutVertexOut;
	out.clip = clip;
	out.uv = uv * uv_transform.xy + uv_transform.zw;
	out.local_pos = pos;
	out.local_normal = normal;
	out.params = vec4<f32>(params.x * color_alpha, params.y, params.z, params.w);
	out.uv_transform = uv_transform;
	out.world_pos = world_pos;
	return out;
}
`

func shadowCutoutClippedWGSL(casterWGSL string, texGroup int) string {
	return shadowCutoutClippedCommonWGSL + casterWGSL + fmt.Sprintf(shadowClipFragmentWGSL, texGroup, texGroup+1)
}

type shadowClipRetiredBuf struct {
	buf     *gpu.Buffer
	group   *gpu.BindGroup
	trackID uint64
}

// shadowClipState lazily manages clipped cutout shadow pipelines and a dynamic-offset clip uniform ring inside shadowCutoutCasters so unclipped shadow maps allocate zero extra GPU resources.
type shadowClipState struct {
	shader       string
	layout       *gpu.BindGroupLayout
	buf          *gpu.Buffer
	bufTrackID   uint64
	group        *gpu.BindGroup
	stride       uint64
	capacity     int
	used         int
	slots        map[shadowClipUniformKey]uint32
	pipes        [2][shadowCutoutPipeCount]*gpu.Pipeline
	pipeTrackIDs [2][shadowCutoutPipeCount]uint64
	retired      []shadowClipRetiredBuf
	initialized  bool
}

func (s *shadowClipState) resetSlots() {
	if s == nil {
		return
	}
	s.used = 0
	clear(s.slots)
	for i := range s.retired {
		if s.retired[i].group != nil {
			_ = s.retired[i].group.Close()
		}
		if s.retired[i].buf != nil {
			_ = s.retired[i].buf.Close()
		}
		if s.retired[i].trackID != 0 {
			untrackGPUResource(s.retired[i].trackID)
		}
		s.retired[i] = shadowClipRetiredBuf{}
	}
	s.retired = s.retired[:0]
}

func (s *shadowClipState) ensure(cx *core.Scope, dev *gpu.Device, label string, retained bool) bool {
	if s.initialized && s.layout.Valid() && s.buf.Valid() && s.group.Valid() {
		return true
	}
	if dev == nil || dev.IsLost() || (cx != nil && cx.Disposed()) {
		return false
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	stride := ((shadowClipUniformSize + align - 1) / align) * align
	initialCap := 16
	var (
		layout *gpu.BindGroupLayout
		buf    *gpu.Buffer
		bg     *gpu.BindGroup
		err    error
	)
	layout = s.layout
	runInScope(cx, func() {
		if layout == nil || !layout.Valid() {
			layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
				Label:    label + " clip layout",
				Retained: retained,
				Entries: []gpu.BindGroupLayoutEntry{{
					Binding:          0,
					Visibility:       gpu.StageFragment,
					Type:             gpu.BindingUniform,
					HasDynamicOffset: true,
				}},
			})
			if err != nil {
				return
			}
		}
		buf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    label + " clip uniforms",
			Size:     stride * uint64(initialCap),
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: retained,
		})
		if err != nil {
			return
		}
		bg, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
			Label:   label + " clip group",
			Layout:  layout,
			Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: buf, Size: shadowClipUniformSize}},
		})
		if err != nil {
			_ = buf.Close()
			buf = nil
		}
	})
	if err != nil || layout == nil || buf == nil || bg == nil {
		if layout != nil && layout != s.layout {
			s.layout = layout
		}
		return false
	}
	if s.layout != nil && s.layout != layout {
		_ = s.layout.Close()
	}
	s.layout = layout
	if s.buf != nil || s.group != nil || s.bufTrackID != 0 {
		s.retired = append(s.retired, shadowClipRetiredBuf{buf: s.buf, group: s.group, trackID: s.bufTrackID})
	}
	s.buf = buf
	s.bufTrackID = trackGPUResource(cx, GPUResource{
		Label: label + " clip uniforms",
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: "shadow_map",
	})
	s.group = bg
	s.stride = stride
	s.capacity = initialCap
	s.used = 0
	s.slots = make(map[shadowClipUniformKey]uint32)
	s.initialized = true
	return true
}

func (s *shadowClipState) grow(cx *core.Scope, dev *gpu.Device, label string, retained bool) bool {
	if dev == nil || dev.IsLost() || (cx != nil && cx.Disposed()) {
		return false
	}
	newCap := s.capacity * 2
	if newCap < 16 {
		newCap = 16
	}
	var (
		buf *gpu.Buffer
		bg  *gpu.BindGroup
		err error
	)
	runInScope(cx, func() {
		buf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    label + " clip uniforms",
			Size:     s.stride * uint64(newCap),
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: retained,
		})
		if err != nil {
			return
		}
		bg, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
			Label:   label + " clip group",
			Layout:  s.layout,
			Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: buf, Size: shadowClipUniformSize}},
		})
		if err != nil {
			_ = buf.Close()
			buf = nil
		}
	})
	if err != nil || buf == nil || bg == nil {
		return false
	}
	// Retire old buffer/group rather than closing mid-encoder.
	if s.buf != nil || s.group != nil || s.bufTrackID != 0 {
		s.retired = append(s.retired, shadowClipRetiredBuf{buf: s.buf, group: s.group, trackID: s.bufTrackID})
	}
	// Re-upload active entries into the new buffer so deduplicated slots remain valid.
	for key, off := range s.slots {
		dev.WriteBuffer(buf, uint64(off), key[:])
	}
	s.buf = buf
	s.bufTrackID = trackGPUResource(cx, GPUResource{
		Label: label + " clip uniforms",
		Kind:  GPUResourceBuffer,
		Bytes: buf.Size(),
		Owner: "shadow_map",
	})
	s.group = bg
	s.capacity = newCap
	return true
}

func (s *shadowClipState) slotOffset(cx *core.Scope, dev *gpu.Device, label string, retained bool, cut ShadowCutout) (uint32, bool) {
	if !s.ensure(cx, dev, label, retained) {
		return 0, false
	}
	key := encodeShadowClipPlanes(cut)
	if off, ok := s.slots[key]; ok {
		return off, true
	}
	if s.used >= s.capacity {
		if !s.grow(cx, dev, label, retained) {
			return 0, false
		}
	}
	byteOff := uint64(s.used) * s.stride
	dev.WriteBuffer(s.buf, byteOff, key[:])
	off := uint32(byteOff)
	s.slots[key] = off
	s.used++
	return off, true
}

func (s *shadowClipState) pipeline(cx *core.Scope, dev *gpu.Device, label string, base gpu.PipelineDesc, pre []*gpu.BindGroupLayout, casterLayout, texLayout *gpu.BindGroupLayout, colored bool, mode ShadowMode, mirrored bool) *gpu.Pipeline {
	if dev == nil || dev.IsLost() || (cx != nil && cx.Disposed()) {
		return nil
	}
	variant := shadowCutoutPipeCull
	if base.Primitive.CullMode != gpu.CullNone {
		if mode.DoubleSided() {
			variant = shadowCutoutPipeDoubleSided
		} else if mirrored {
			variant = shadowCutoutPipeMirrored
		}
	}
	ci := 0
	if colored {
		ci = 1
	}
	if p := s.pipes[ci][variant]; p != nil {
		if p.Valid() {
			return p
		}
		_ = p.Close()
		s.pipes[ci][variant] = nil
		if id := s.pipeTrackIDs[ci][variant]; id != 0 {
			untrackGPUResource(id)
			s.pipeTrackIDs[ci][variant] = 0
		}
	}
	mod, err := compileCachedWGSL(s.shader)
	if err != nil {
		return nil
	}
	desc := base
	desc.Label = label + " clip pipeline"
	vertexEntry, layout := "vs_shadow_cutout", MeshVertexLayout()
	if colored {
		vertexEntry, layout = "vs_shadow_cutout_colored", ColoredVertexLayout()
		desc.Label += " colored"
	}
	desc.Vertex = gpu.ShaderStage{Module: mod, EntryPoint: vertexEntry}
	desc.Fragment = gpu.ShaderStage{Module: mod, EntryPoint: "fs_shadow_cutout"}
	desc.VertexBuffers = []gpu.VertexBufferLayout{layout}
	desc.Layouts = append(append([]*gpu.BindGroupLayout(nil), pre...), casterLayout, texLayout, s.layout)
	switch variant {
	case shadowCutoutPipeDoubleSided:
		desc.Label += " double-sided"
		desc.Primitive.CullMode = gpu.CullNone
	case shadowCutoutPipeMirrored:
		desc.Label += " mirrored"
		desc.Primitive.FrontFace = gpu.FrontCW
	}
	var p *gpu.Pipeline
	runInScope(cx, func() {
		p, err = dev.CreatePipeline(cx, desc)
	})
	if err != nil || p == nil {
		return nil
	}
	s.pipes[ci][variant] = p
	s.pipeTrackIDs[ci][variant] = trackGPUResource(cx, GPUResource{
		Label: desc.Label,
		Kind:  GPUResourcePipeline,
		Owner: "shadow_map",
	})
	return p
}

func (s *shadowClipState) pipelineCount() int {
	if s == nil {
		return 0
	}
	n := 0
	for _, row := range s.pipes {
		for _, p := range row {
			if p != nil {
				n++
			}
		}
	}
	return n
}

func (s *shadowClipState) close() error {
	if s == nil {
		return nil
	}
	var err error
	for i := range s.retired {
		if s.retired[i].group != nil {
			err = errors.Join(err, s.retired[i].group.Close())
		}
		if s.retired[i].buf != nil {
			err = errors.Join(err, s.retired[i].buf.Close())
		}
		if s.retired[i].trackID != 0 {
			untrackGPUResource(s.retired[i].trackID)
		}
	}
	s.retired = nil
	for i := range s.pipes {
		for j, p := range s.pipes[i] {
			if p != nil {
				err = errors.Join(err, p.Close())
				s.pipes[i][j] = nil
			}
			if s.pipeTrackIDs[i][j] != 0 {
				untrackGPUResource(s.pipeTrackIDs[i][j])
				s.pipeTrackIDs[i][j] = 0
			}
		}
	}
	if s.group != nil {
		err = errors.Join(err, s.group.Close())
	}
	if s.buf != nil {
		err = errors.Join(err, s.buf.Close())
	}
	if s.bufTrackID != 0 {
		untrackGPUResource(s.bufTrackID)
		s.bufTrackID = 0
	}
	if s.layout != nil {
		err = errors.Join(err, s.layout.Close())
	}
	s.group, s.buf, s.layout = nil, nil, nil
	s.slots = nil
	s.used, s.capacity = 0, 0
	s.initialized = false
	return err
}

// EvaluateUnlitAt evaluates [EvaluateUnlit] after testing mat.ClipPlanes at worldPos. When mat.ClipPlanes is non-nil and clips worldPos, it returns UnlitSample{Discarded: true}.
func EvaluateUnlitAt(mat UnlitMaterial, worldPos math3d.Vec3, texLinear, vertexColor [4]float32) UnlitSample {
	if mat.ClipPlanes != nil && mat.ClipPlanes.ShouldClip(worldPos) {
		return UnlitSample{Discarded: true}
	}
	return EvaluateUnlit(mat, texLinear, vertexColor)
}
