package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidWireframe is wrapped by validation and lifecycle errors returned by
// [WireframeMaterial.Validate], [NewWireframePipeline], and [WireframePipeline].
var ErrInvalidWireframe = errors.New("render3d: invalid wireframe")

// Interleaved vertex layout written by [WireframeMesh.AppendVertexData] and described
// by [WireframeVertexLayout]: position (12 bytes), normal (12 bytes), barycentric (12 bytes).
const (
	// WireframeVertexStride is the byte size of one interleaved wireframe vertex.
	WireframeVertexStride = 36

	// WireframePositionOffset is the byte offset of the float32x3 position.
	WireframePositionOffset = 0
	// WireframeNormalOffset is the byte offset of the float32x3 normal.
	WireframeNormalOffset = 12
	// WireframeBaryOffset is the byte offset of the float32x3 barycentric coordinate.
	WireframeBaryOffset = 24

	// WireframePositionLocation is the shader @location of position.
	WireframePositionLocation = 0
	// WireframeNormalLocation is the shader @location of normal.
	WireframeNormalLocation = 1
	// WireframeBaryLocation is the shader @location of the triangle barycentric coordinate.
	WireframeBaryLocation = 2

	wireframeResourceOwner        = "wireframe"
	wireframeDrawUniformSize      = 112
	wireframeRingDefaultCap       = 64
	wireframeRingUnframedMaxSlots = 256
	wireframeRingMaxSlots         = 16384
	wireframeUnframedRetiredCap   = 16
	defaultWireframeLineWidth     = 1.5
)

// WireframeMesh is non-indexed triangle-list geometry expanded with per-corner
// barycentric coordinates ((1,0,0), (0,1,0), (0,0,1)) for portable fragment-shader
// wireframe rendering without hardware PolygonModeLine.
type WireframeMesh struct {
	Positions []math3d.Vec3
	Normals   []math3d.Vec3
	Bary      []math3d.Vec3
	Groups    []MeshGroup
}

// BuildWireframeMesh expands every triangle of m into three unique vertices with
// barycentric corner coordinates (1,0,0), (0,1,0), (0,0,1). Works on both indexed
// and non-indexed [Mesh] values and preserves [Mesh.Groups] ranges.
func BuildWireframeMesh(m Mesh) (WireframeMesh, error) {
	if err := m.Validate(); err != nil {
		return WireframeMesh{}, err
	}
	hasNormals := len(m.Normals) == len(m.Positions)
	var triCount int
	if m.Indexed() {
		triCount = len(m.Indices) / 3
	} else {
		triCount = len(m.Positions) / 3
	}
	if triCount == 0 {
		return WireframeMesh{}, fmt.Errorf("%w: mesh has no triangles", ErrInvalidMesh)
	}
	vertCount := triCount * 3
	wm := WireframeMesh{
		Positions: make([]math3d.Vec3, vertCount),
		Bary:      make([]math3d.Vec3, vertCount),
		Groups:    slices.Clone(m.Groups),
	}
	if hasNormals {
		wm.Normals = make([]math3d.Vec3, vertCount)
	}
	baryCorners := [3]math3d.Vec3{
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 0, Y: 0, Z: 1},
	}
	for t := range triCount {
		base := t * 3
		for c := range 3 {
			var srcIdx uint32
			if m.Indexed() {
				srcIdx = m.Indices[base+c]
			} else {
				srcIdx = uint32(base + c)
			}
			wm.Positions[base+c] = m.Positions[srcIdx]
			if hasNormals {
				wm.Normals[base+c] = m.Normals[srcIdx]
			}
			wm.Bary[base+c] = baryCorners[c]
		}
	}
	return wm, nil
}

// Validate checks that m holds at least one valid triangle with finite positions,
// optional matching normals, matching finite barycentric coordinates, and valid draw groups.
func (m WireframeMesh) Validate() error {
	n := len(m.Positions)
	if n == 0 || n%3 != 0 {
		return fmt.Errorf("%w: wireframe vertex count %d must be a positive multiple of 3", ErrInvalidMesh, n)
	}
	if uint64(n) > math.MaxUint32 {
		return fmt.Errorf("%w: wireframe vertex count %d exceeds uint32 range", ErrInvalidMesh, n)
	}
	if len(m.Bary) != n {
		return fmt.Errorf("%w: %d barycentric coords for %d positions", ErrInvalidMesh, len(m.Bary), n)
	}
	if len(m.Normals) != 0 && len(m.Normals) != n {
		return fmt.Errorf("%w: %d normals for %d positions", ErrInvalidMesh, len(m.Normals), n)
	}
	for i, p := range m.Positions {
		if !finite3(p) {
			return fmt.Errorf("%w: position %d is not finite", ErrInvalidMesh, i)
		}
	}
	for i, b := range m.Bary {
		if !finite3(b) {
			return fmt.Errorf("%w: barycentric %d is not finite", ErrInvalidMesh, i)
		}
	}
	for i, nrm := range m.Normals {
		if !finite3(nrm) {
			return fmt.Errorf("%w: normal %d is not finite", ErrInvalidMesh, i)
		}
	}
	for i, g := range m.Groups {
		if g.MaterialIndex < 0 {
			return fmt.Errorf("%w: group %d has negative material index %d", ErrInvalidMesh, i, g.MaterialIndex)
		}
		if g.Start%3 != 0 || g.Count%3 != 0 {
			return fmt.Errorf("%w: group %d range [%d, +%d) is not triangle-aligned", ErrInvalidMesh, i, g.Start, g.Count)
		}
		if uint64(g.Start)+uint64(g.Count) > uint64(n) {
			return fmt.Errorf("%w: group %d range [%d, +%d) exceeds vertex count %d", ErrInvalidMesh, i, g.Start, g.Count, n)
		}
	}
	return nil
}

// Bounds returns the axis-aligned bounding box of m's positions.
func (m WireframeMesh) Bounds() math3d.AABB {
	b := math3d.AABBEmpty()
	for _, p := range m.Positions {
		b = b.ExpandPoint(p)
	}
	return b
}

// VertexDataSize returns the byte size written by [WireframeMesh.AppendVertexData].
func (m WireframeMesh) VertexDataSize() int {
	return len(m.Positions) * WireframeVertexStride
}

// AppendVertexData appends m's interleaved vertex data matching [WireframeVertexLayout]
// to dst and returns the extended slice.
func (m WireframeMesh) AppendVertexData(dst []byte) []byte {
	start := len(dst)
	dst = grow(dst, m.VertexDataSize())
	out := dst[start:]
	hasNormals := len(m.Normals) == len(m.Positions)
	for i, p := range m.Positions {
		v := out[i*WireframeVertexStride : (i+1)*WireframeVertexStride]
		putVec3(v[WireframePositionOffset:], p)
		if hasNormals {
			putVec3(v[WireframeNormalOffset:], m.Normals[i])
		} else {
			clear(v[WireframeNormalOffset:WireframeBaryOffset])
		}
		putVec3(v[WireframeBaryOffset:], m.Bary[i])
	}
	return dst
}

// WireframeVertexLayout returns the vertex buffer layout expected by [WireframePipeline]:
// stride 36 bytes with position at @location(0), normal at @location(1), and barycentric at @location(2).
func WireframeVertexLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   WireframeVertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: WireframePositionOffset, Location: WireframePositionLocation},
			{Format: gpu.VertexFloat32x3, Offset: WireframeNormalOffset, Location: WireframeNormalLocation},
			{Format: gpu.VertexFloat32x3, Offset: WireframeBaryOffset, Location: WireframeBaryLocation},
		},
	}
}

// GPUWireframeMesh is a [WireframeMesh] uploaded to a GPU vertex buffer.
type GPUWireframeMesh struct {
	vertices    *gpu.Buffer
	vertexCount uint32
	bounds      math3d.AABB
	groups      []MeshGroup
	vbTrackID   uint64
}

// UploadWireframeMesh validates m and uploads its interleaved barycentric vertex buffer
// to dev, owned by cx.
func UploadWireframeMesh(cx *core.Scope, dev *gpu.Device, m WireframeMesh, opts MeshUpload) (*GPUWireframeMesh, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is disposed", ErrInvalidWireframe)
	}
	var (
		buf     *gpu.Buffer
		trackID uint64
		err     error
	)
	data := m.AppendVertexData(nil)
	runInScope(cx, func() {
		buf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
			Label:    bufferLabel(opts.Label, "wireframe vertices"),
			Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
			Data:     data,
			Retained: opts.Retained,
		})
		if err == nil {
			trackID = trackGPUResource(cx, GPUResource{
				Label: bufferLabel(opts.Label, "wireframe vertices"),
				Kind:  GPUResourceBuffer,
				Bytes: buf.Size(),
				Owner: wireframeResourceOwner,
			})
		}
	})
	if err != nil {
		return nil, err
	}
	return &GPUWireframeMesh{
		vertices:    buf,
		vertexCount: uint32(len(m.Positions)),
		bounds:      m.Bounds(),
		groups:      slices.Clone(m.Groups),
		vbTrackID:   trackID,
	}, nil
}

// VertexBuffer returns the underlying vertex buffer, or nil for a nil receiver.
func (g *GPUWireframeMesh) VertexBuffer() *gpu.Buffer {
	if g == nil {
		return nil
	}
	return g.vertices
}

// VertexCount returns the number of expanded vertices in g.
func (g *GPUWireframeMesh) VertexCount() uint32 {
	if g == nil {
		return 0
	}
	return g.vertexCount
}

// Triangles returns the number of triangles in g.
func (g *GPUWireframeMesh) Triangles() uint32 {
	if g == nil {
		return 0
	}
	return g.vertexCount / 3
}

// Bounds returns the object-space bounding box of g.
func (g *GPUWireframeMesh) Bounds() math3d.AABB {
	if g == nil {
		return math3d.AABBEmpty()
	}
	return g.bounds
}

// Groups returns a defensive copy of g's draw groups.
func (g *GPUWireframeMesh) Groups() []MeshGroup {
	if g == nil || len(g.groups) == 0 {
		return nil
	}
	return slices.Clone(g.groups)
}

// ByteSize returns the GPU buffer size held by g.
func (g *GPUWireframeMesh) ByteSize() uint64 {
	if g == nil || g.vertices == nil {
		return 0
	}
	return g.vertices.Size()
}

// Valid reports whether g's vertex buffer is open and belongs to a live device.
func (g *GPUWireframeMesh) Valid() bool {
	return g != nil && g.vertices.Valid()
}

// Bind binds g's vertex buffer to slot 0 on pass.
func (g *GPUWireframeMesh) Bind(pass *gpu.RenderPass) {
	if pass == nil || !g.Valid() {
		return
	}
	pass.SetVertexBuffer(0, g.vertices, 0)
}

// Draw binds g and draws all of its expanded wireframe triangles.
func (g *GPUWireframeMesh) Draw(pass *gpu.RenderPass) {
	if pass == nil || !g.Valid() {
		return
	}
	g.Bind(pass)
	pass.Draw(g.vertexCount, 0)
}

// DrawRange binds g and draws up to count vertices starting at first.
func (g *GPUWireframeMesh) DrawRange(pass *gpu.RenderPass, first, count uint32) {
	if pass == nil || !g.Valid() || count == 0 || first >= g.vertexCount {
		return
	}
	if count > g.vertexCount-first {
		count = g.vertexCount - first
	}
	g.Bind(pass)
	pass.Draw(count, first)
}

// DrawGroup binds g and draws the [MeshGroup] at groupIdx.
func (g *GPUWireframeMesh) DrawGroup(pass *gpu.RenderPass, groupIdx int) {
	if pass == nil || !g.Valid() || groupIdx < 0 || groupIdx >= len(g.groups) {
		return
	}
	grp := g.groups[groupIdx]
	g.DrawRange(pass, grp.Start, grp.Count)
}

// Close releases g's GPU vertex buffer and untracks it from [Resources].
func (g *GPUWireframeMesh) Close() error {
	if g == nil {
		return nil
	}
	untrackGPUResource(g.vbTrackID)
	g.vbTrackID = 0
	if g.vertices == nil {
		return nil
	}
	err := g.vertices.Close()
	g.vertices = nil
	return err
}

// WireframeMaterial configures portable barycentric wireframe rendering.
type WireframeMaterial struct {
	// Color is the linear RGBA wireframe edge color and opacity (RGB >= 0, A in [0, 1]).
	// DefaultWireframeMaterial sets [1, 1, 1, 1].
	Color [4]float32
	// LineWidth is the edge thickness in pixels; 0 defaults to 1.5, positive values clamp to >= 0.5.
	LineWidth float32
	// FillColor is the linear RGB interior fill color used when FillOpacity > 0.
	FillColor [3]float32
	// FillOpacity controls interior opacity in [0, 1]: 0 renders transparent wireframe-only
	// (discarding interior pixels), > 0 renders solid or translucent interior fill with crisp edges.
	FillOpacity float32
	// DoubleSided disables backface culling.
	DoubleSided bool
	// DepthWrite optionally overrides depth writes (nil defaults to true when opaque
	// fill or opaque wireframe-only with depth test enabled, false otherwise).
	DepthWrite *bool
	// NoDepthTest disables depth testing (gpu.CompareAlways).
	NoDepthTest bool
}

// DefaultWireframeMaterial returns a crisp opaque white wireframe-only material
// with LineWidth 1.5 pixels and transparent interior (FillOpacity 0).
func DefaultWireframeMaterial() WireframeMaterial {
	return WireframeMaterial{
		Color:     [4]float32{1, 1, 1, 1},
		LineWidth: defaultWireframeLineWidth,
	}
}

// Validate checks that m's color, line width, and fill settings are valid.
// Every error wraps [ErrInvalidWireframe].
func (m WireframeMaterial) Validate() error {
	for i := range 3 {
		if !finite(m.Color[i]) || m.Color[i] < 0 {
			return fmt.Errorf("%w: Color[%d] = %v must be finite and non-negative", ErrInvalidWireframe, i, m.Color[i])
		}
		if !finite(m.FillColor[i]) || m.FillColor[i] < 0 {
			return fmt.Errorf("%w: FillColor[%d] = %v must be finite and non-negative", ErrInvalidWireframe, i, m.FillColor[i])
		}
	}
	if !finite(m.Color[3]) || m.Color[3] < 0 || m.Color[3] > 1 {
		return fmt.Errorf("%w: Color[3] = %v must be finite in [0, 1]", ErrInvalidWireframe, m.Color[3])
	}
	if !finite(m.LineWidth) || m.LineWidth < 0 {
		return fmt.Errorf("%w: LineWidth = %v must be finite and non-negative", ErrInvalidWireframe, m.LineWidth)
	}
	if !finite(m.FillOpacity) || m.FillOpacity < 0 || m.FillOpacity > 1 {
		return fmt.Errorf("%w: FillOpacity = %v must be finite in [0, 1]", ErrInvalidWireframe, m.FillOpacity)
	}
	return nil
}

const wireframeWGSL = CameraWGSL + `
struct WireframeDrawUniform {
	model: mat4x4<f32>,
	edge_color: vec4<f32>,
	fill_color: vec4<f32>, // rgb=fill color, a=fill opacity
	params: vec4<f32>,     // x=line_width, yzw=unused
}

@group(1) @binding(0) var<uniform> wf_draw: WireframeDrawUniform;

struct WireframeVertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) bary: vec3<f32>,
}

struct WireframeVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) bary: vec3<f32>,
}

@vertex
fn vs_main(in: WireframeVertexIn) -> WireframeVertexOut {
	var out: WireframeVertexOut;
	let world = wf_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = camera.view_proj * world;
	out.bary = in.bary;
	return out;
}

fn wf_linear_to_srgb_ch(c: f32) -> f32 {
	let v = clamp(c, 0.0, 1.0);
	if (v <= 0.0031308) {
		return v * 12.92;
	}
	return 1.055 * pow(max(v, 1e-5), 1.0 / 2.4) - 0.055;
}

fn wf_linear_to_srgb(rgb: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(
		wf_linear_to_srgb_ch(rgb.x),
		wf_linear_to_srgb_ch(rgb.y),
		wf_linear_to_srgb_ch(rgb.z),
	);
}

fn wf_edge_alpha(bary: vec3<f32>, line_width: f32) -> f32 {
	let fw = fwidth(bary);
	let fw_sum = fw.x + fw.y + fw.z;
	let w = max(line_width, 0.5);
	if (fw_sum > 1e-6) {
		let safe_fw = max(fw, vec3<f32>(1e-5));
		let dist_px = bary / safe_fw;
		let min_dist = min(dist_px.x, min(dist_px.y, dist_px.z));
		let half_w = w * 0.5;
		let e0 = max(half_w - 0.5, 0.0);
		let e1 = half_w + 0.5;
		return 1.0 - smoothstep(e0, e1, min_dist);
	}
	// Software backend fallback where screen-space derivatives are zero.
	let min_bary = min(bary.x, min(bary.y, bary.z));
	let fw_bary = clamp(0.035 * w, 0.02, 0.16);
	let e0 = fw_bary * 0.6;
	let e1 = fw_bary;
	return 1.0 - smoothstep(e0, e1, min_bary);
}

fn wf_shade(bary: vec3<f32>) -> vec4<f32> {
	let edge = wf_edge_alpha(bary, wf_draw.params.x);
	let ea = clamp(edge * wf_draw.edge_color.a, 0.0, 1.0);
	let fa = clamp(wf_draw.fill_color.a, 0.0, 1.0);
	if (fa <= 0.0) {
		if (ea < 0.01) {
			discard;
		}
		return vec4<f32>(wf_draw.edge_color.rgb, ea);
	}
	let out_a = clamp(ea + fa * (1.0 - ea), 0.0, 1.0);
	if (out_a < 0.01) {
		discard;
	}
	let rgb = (wf_draw.edge_color.rgb * ea + wf_draw.fill_color.rgb * fa * (1.0 - ea)) / max(out_a, 1e-5);
	return vec4<f32>(rgb, out_a);
}

@fragment
fn fs_main(in: WireframeVertexOut) -> @location(0) vec4<f32> {
	let c = wf_shade(in.bary);
	return vec4<f32>(wf_linear_to_srgb(c.rgb), c.a);
}

@fragment
fn fs_linear(in: WireframeVertexOut) -> @location(0) vec4<f32> {
	return wf_shade(in.bary);
}
`

// WireframePipelineOptions configures [NewWireframePipeline].
type WireframePipelineOptions struct {
	// Label prefixes debug labels on GPU resources and pipelines.
	Label string
	// ColorFormat sets the color attachment format; gpu.FormatUndefined defaults to dev.SurfaceFormat().
	// An sRGB format selects linear fragment output so the hardware encodes gamma once.
	ColorFormat gpu.TextureFormat
	// DepthFormat enables depth testing when non-zero.
	DepthFormat gpu.TextureFormat
	// SampleCount sets the MSAA sample count (0 or 1 disables multisampling).
	SampleCount int
	// LinearOutput outputs linear RGB without software sRGB encoding (for HDR targets).
	LinearOutput bool
	// ReversedZ selects gpu.CompareGreater depth comparison instead of gpu.CompareLess.
	ReversedZ bool
	// BlendState optionally overrides alpha blending; nil uses gpu.BlendAlpha() when blending is active.
	BlendState *gpu.BlendState
	// DoubleSided forces double-sided rendering across all draws on this pipeline (OR'd with WireframeMaterial.DoubleSided).
	DoubleSided bool
	// CullFront culls front faces instead of back faces.
	CullFront bool
	// Mirrored flips baseline front-face winding parity (XOR'd with negative-determinant model matrices).
	Mirrored bool
	// DepthWrite optionally sets the default depth-write behavior when WireframeMaterial.DepthWrite is nil.
	DepthWrite *bool
	// NoDepthTest forces depth testing off across all draws on this pipeline (OR'd with WireframeMaterial.NoDepthTest).
	NoDepthTest bool
	// Retained opts allocated GPU resources and pipelines into automatic device-loss restoration.
	Retained bool
}

type wireframePipeKey struct {
	blended     bool
	doubleSided bool
	cullFront   bool
	mirrored    bool
	depthWrite  bool
	noDepthTest bool
}

type wireframePipeEntry struct {
	key     wireframePipeKey
	pipe    *gpu.Pipeline
	trackID uint64
}

type wireframeRetired struct {
	scope   *core.Scope
	buf     *gpu.Buffer
	group   *gpu.BindGroup
	trackID uint64
}

// WireframePipeline renders portable anti-aliased barycentric wireframes across
// WebGPU, Metal, Vulkan, D3D12, GLES3, and [gpu.NewSoftwareRenderer] without
// requiring hardware PolygonModeLine.
type WireframePipeline struct {
	cx          *core.Scope
	baseScope   *core.Scope
	dev         *gpu.Device
	camLayout   *gpu.BindGroupLayout
	label       string
	colorFmt    gpu.TextureFormat
	depthFmt    gpu.TextureFormat
	sampleCount int
	linearOut   bool
	reversedZ   bool
	blendState  *gpu.BlendState
	defaultOpts WireframePipelineOptions
	retained    bool
	closed      bool

	drawLayout *gpu.BindGroupLayout
	shaderMod  *gpu.ShaderModule

	ringScope    *core.Scope
	ringBuf      *gpu.Buffer
	ringBG       *gpu.BindGroup
	ringAlign    uint64
	ringCap      int
	ringCursor   int
	pinnedSlot   int
	ringTrackID  uint64
	frameStarted bool

	pipes   []wireframePipeEntry
	retired []wireframeRetired
	scratch [wireframeDrawUniformSize]byte
}

// NewWireframePipeline creates a [WireframePipeline] on dev scoped to cx using
// camLayout at [CameraGroup] (@group(0)).
func NewWireframePipeline(cx *core.Scope, dev *gpu.Device, camLayout *gpu.BindGroupLayout, opts WireframePipelineOptions) (*WireframePipeline, error) {
	if dev == nil || dev.IsLost() {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil or lost device"}
	}
	if cx != nil && cx.Disposed() {
		return nil, fmt.Errorf("%w: scope is disposed", ErrInvalidWireframe)
	}
	if camLayout == nil || !camLayout.Valid() {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: invalid camera bind group layout"}
	}

	label := opts.Label
	if label == "" {
		label = "render3d.wireframe"
	}
	colorFmt := opts.ColorFormat
	if colorFmt == gpu.FormatUndefined {
		colorFmt = dev.SurfaceFormat()
		if colorFmt == gpu.FormatUndefined {
			colorFmt = gpu.FormatRGBA8Unorm
		}
	}
	sampleCount := ClampSampleCount(dev, opts.SampleCount)
	if sampleCount < 1 {
		sampleCount = 1
	}

	mod, err := compileCachedWGSL(wireframeWGSL)
	if err != nil {
		return nil, fmt.Errorf("%w: compile wireframe shader: %v", ErrInvalidWireframe, err)
	}

	minAlign := uint64(dev.Limits().MinUniformBufferAlignment)
	if minAlign < 256 {
		minAlign = 256
	}
	align := alignUpU64(wireframeDrawUniformSize, minAlign)

	baseScope := ownedChildScope(cx)
	var blendCopy *gpu.BlendState
	if opts.BlendState != nil {
		bc := *opts.BlendState
		blendCopy = &bc
	}
	p := &WireframePipeline{
		cx:          cx,
		baseScope:   baseScope,
		dev:         dev,
		camLayout:   camLayout,
		label:       label,
		colorFmt:    colorFmt,
		depthFmt:    opts.DepthFormat,
		sampleCount: sampleCount,
		linearOut:   opts.LinearOutput || colorFmt.IsSRGB(),
		reversedZ:   opts.ReversedZ,
		blendState:  blendCopy,
		defaultOpts: opts,
		retained:    opts.Retained,
		shaderMod:   mod,
		ringAlign:   align,
		ringCap:     wireframeRingDefaultCap,
		pinnedSlot:  -1,
	}

	var initErr error
	runInScope(baseScope, func() {
		p.drawLayout, initErr = dev.CreateBindGroupLayoutDesc(baseScope, gpu.BindGroupLayoutDesc{
			Label: label + ".draw.layout",
			Entries: []gpu.BindGroupLayoutEntry{
				{
					Binding:          0,
					Visibility:       gpu.StageVertex | gpu.StageFragment,
					Type:             gpu.BindingUniform,
					HasDynamicOffset: true,
				},
			},
		})
	})
	if initErr != nil {
		_ = p.Close()
		return nil, initErr
	}

	if err := p.initRing(); err != nil {
		_ = p.Close()
		return nil, err
	}

	defDW := !opts.NoDepthTest
	if opts.DepthWrite != nil {
		defDW = *opts.DepthWrite
	}
	initKey := wireframePipeKey{
		blended:     true,
		doubleSided: opts.DoubleSided,
		cullFront:   opts.CullFront,
		mirrored:    opts.Mirrored,
		depthWrite:  defDW,
		noDepthTest: opts.NoDepthTest,
	}
	if _, err := p.pipelineFor(initKey); err != nil {
		_ = p.Close()
		return nil, err
	}

	if baseScope != nil {
		runInScope(baseScope, func() {
			baseScope.Cleanup(func() {
				_ = p.Close()
			})
		})
	}
	return p, nil
}

func (p *WireframePipeline) initRing() error {
	sc := ownedChildScope(p.baseScope)
	total := uint64(p.ringCap) * p.ringAlign
	var (
		buf *gpu.Buffer
		bg  *gpu.BindGroup
		err error
	)
	runInScope(sc, func() {
		buf, err = p.dev.CreateBuffer(sc, gpu.BufferDesc{
			Label:    p.label + ".ring",
			Size:     total,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		bg, err = p.dev.CreateBindGroupDesc(sc, gpu.BindGroupDesc{
			Label:  p.label + ".ring.bg",
			Layout: p.drawLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: buf, Size: wireframeDrawUniformSize},
			},
		})
	})
	if err != nil {
		if bg != nil {
			_ = bg.Close()
		}
		if buf != nil {
			_ = buf.Close()
		}
		disposeScope(sc)
		return err
	}
	runInScope(sc, func() {
		p.ringTrackID = trackGPUResource(sc, GPUResource{
			Label: p.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: total,
			Owner: wireframeResourceOwner,
		})
	})
	p.ringScope = sc
	p.ringBuf = buf
	p.ringBG = bg
	p.ringCursor = 0
	p.pinnedSlot = -1
	return nil
}

func (p *WireframePipeline) allocUniformSlot() (*gpu.BindGroup, uint32, error) {
	if p.ringBuf == nil || !p.ringBuf.Valid() || p.ringBG == nil || !p.ringBG.Valid() {
		return nil, 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: wireframe uniform ring is not valid"}
	}
	if p.ringCursor >= p.ringCap {
		if !p.frameStarted && p.ringCap >= wireframeRingUnframedMaxSlots {
			p.ringCursor = 0
			if p.pinnedSlot == 0 && p.ringCap > 1 {
				p.ringCursor = 1
			}
		} else {
			newCap := p.ringCap * 2
			if newCap < wireframeRingDefaultCap {
				newCap = wireframeRingDefaultCap
			}
			if !p.frameStarted && newCap > wireframeRingUnframedMaxSlots {
				newCap = wireframeRingUnframedMaxSlots
			}
			if newCap > wireframeRingMaxSlots {
				return nil, 0, fmt.Errorf("%w: draw uniform ring exceeded %d slots in one frame", ErrInvalidWireframe, wireframeRingMaxSlots)
			}
			if err := p.growRing(newCap); err != nil {
				return nil, 0, err
			}
		}
	}
	slot := p.ringCursor
	p.ringCursor++
	if p.pinnedSlot < 0 {
		p.pinnedSlot = slot
	}
	return p.ringBG, uint32(uint64(slot) * p.ringAlign), nil
}

func (p *WireframePipeline) growRing(newCap int) error {
	nextScope := ownedChildScope(p.baseScope)
	newBytes := uint64(newCap) * p.ringAlign
	var (
		nextBuf     *gpu.Buffer
		nextBG      *gpu.BindGroup
		nextTrackID uint64
		err         error
	)
	runInScope(nextScope, func() {
		nextBuf, err = p.dev.CreateBuffer(nextScope, gpu.BufferDesc{
			Label:    p.label + ".ring",
			Size:     newBytes,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: p.retained,
		})
		if err != nil {
			return
		}
		nextBG, err = p.dev.CreateBindGroupDesc(nextScope, gpu.BindGroupDesc{
			Label:  p.label + ".ring.bg",
			Layout: p.drawLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: nextBuf, Size: wireframeDrawUniformSize},
			},
		})
		if err != nil {
			return
		}
		nextTrackID = trackGPUResource(nextScope, GPUResource{
			Label: p.label + ".ring",
			Kind:  GPUResourceBuffer,
			Bytes: newBytes,
			Owner: wireframeResourceOwner,
		})
	})
	if err != nil {
		untrackGPUResource(nextTrackID)
		if nextBG != nil {
			_ = nextBG.Close()
		}
		if nextBuf != nil {
			_ = nextBuf.Close()
		}
		disposeScope(nextScope)
		return err
	}
	p.retire(wireframeRetired{scope: p.ringScope, buf: p.ringBuf, group: p.ringBG, trackID: p.ringTrackID})
	p.ringScope = nextScope
	p.ringBuf = nextBuf
	p.ringBG = nextBG
	p.ringTrackID = nextTrackID
	p.ringCap = newCap
	p.ringCursor = 0
	p.pinnedSlot = -1
	return nil
}

func (p *WireframePipeline) retire(item wireframeRetired) {
	p.retired = append(p.retired, item)
	if !p.frameStarted && len(p.retired) > wireframeUnframedRetiredCap {
		old := p.retired[0]
		copy(p.retired, p.retired[1:])
		p.retired[len(p.retired)-1] = wireframeRetired{}
		p.retired = p.retired[:len(p.retired)-1]
		untrackGPUResource(old.trackID)
		if old.group != nil {
			_ = old.group.Close()
		}
		if old.buf != nil {
			_ = old.buf.Close()
		}
		disposeScope(old.scope)
	}
}

func (p *WireframePipeline) flushRetired() error {
	var err error
	for i := range p.retired {
		item := p.retired[i]
		untrackGPUResource(item.trackID)
		if item.group != nil {
			err = errors.Join(err, item.group.Close())
		}
		if item.buf != nil {
			err = errors.Join(err, item.buf.Close())
		}
		disposeScope(item.scope)
		p.retired[i] = wireframeRetired{}
	}
	p.retired = p.retired[:0]
	return err
}

func (p *WireframePipeline) pipelineFor(key wireframePipeKey) (*gpu.Pipeline, error) {
	for i := range p.pipes {
		if p.pipes[i].key == key && p.pipes[i].pipe.Valid() {
			return p.pipes[i].pipe, nil
		}
	}

	fragEntry := "fs_main"
	if p.linearOut {
		fragEntry = "fs_linear"
	}

	target := gpu.ColorTargetState{Format: p.colorFmt, WriteMask: gpu.ColorWriteAll}
	if key.blended {
		if p.blendState != nil {
			bc := *p.blendState
			target.Blend = &bc
		} else {
			target.Blend = gpu.BlendAlpha()
		}
	}

	cull := gpu.CullBack
	if key.cullFront {
		cull = gpu.CullFront
	} else if key.doubleSided {
		cull = gpu.CullNone
	}
	frontFace := gpu.FrontCCW
	if key.mirrored {
		frontFace = gpu.FrontCW
	}

	pipeLabel := p.label + ".pipeline"
	desc := gpu.PipelineDesc{
		Label:         pipeLabel,
		Vertex:        gpu.ShaderStage{Module: p.shaderMod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: p.shaderMod, EntryPoint: fragEntry},
		Layouts:       []*gpu.BindGroupLayout{CameraGroup: p.camLayout, 1: p.drawLayout},
		VertexBuffers: []gpu.VertexBufferLayout{WireframeVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: frontFace, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		SampleCount:   p.sampleCount,
		Retained:      p.retained,
	}
	if p.depthFmt != gpu.FormatUndefined {
		cmp := DepthCompare(p.reversedZ)
		if key.noDepthTest {
			cmp = gpu.CompareAlways
		}
		desc.DepthStencil = &gpu.DepthStencilState{
			Format:       p.depthFmt,
			DepthWrite:   key.depthWrite,
			DepthCompare: cmp,
		}
	}

	var (
		pipe    *gpu.Pipeline
		trackID uint64
		err     error
	)
	runInScope(p.baseScope, func() {
		pipe, err = p.dev.CreatePipeline(p.baseScope, desc)
		if err == nil {
			trackID = trackGPUPipeline(p.baseScope, pipeLabel, wireframeResourceOwner)
		}
	})
	if err != nil {
		return nil, err
	}
	for i := range p.pipes {
		if p.pipes[i].key == key {
			untrackGPUResource(p.pipes[i].trackID)
			if p.pipes[i].pipe != nil {
				_ = p.pipes[i].pipe.Close()
			}
			p.pipes[i] = wireframePipeEntry{key: key, pipe: pipe, trackID: trackID}
			return pipe, nil
		}
	}
	p.pipes = append(p.pipes, wireframePipeEntry{key: key, pipe: pipe, trackID: trackID})
	return pipe, nil
}

func (p *WireframePipeline) encodeUniform(model math3d.Mat4, mat WireframeMaterial) []byte {
	out := p.scratch[:]
	off := 0
	put := func(f float32) {
		if !finite(f) {
			f = 0
		}
		binary.LittleEndian.PutUint32(out[off:], math.Float32bits(f))
		off += 4
	}
	if !finiteMat4(model) {
		model = math3d.Mat4Identity()
	}
	for _, f := range model {
		put(f)
	}
	put(max(mat.Color[0], 0))
	put(max(mat.Color[1], 0))
	put(max(mat.Color[2], 0))
	put(unlitClamp01(mat.Color[3]))

	put(max(mat.FillColor[0], 0))
	put(max(mat.FillColor[1], 0))
	put(max(mat.FillColor[2], 0))
	put(unlitClamp01(mat.FillOpacity))

	lw := mat.LineWidth
	if lw <= 0 {
		lw = defaultWireframeLineWidth
	}
	if lw < 0.5 {
		lw = 0.5
	}
	put(lw)
	put(0)
	put(0)
	put(0)
	return out
}

// SetDevice updates the live GPU device handle associated with p after a GPU
// device loss and restore (when p was created with Retained: true).
func (p *WireframePipeline) SetDevice(dev *gpu.Device) {
	if p == nil || p.closed {
		return
	}
	p.dev = dev
}

// BeginFrame resets the dynamic uniform ring cursor for a new frame and releases
// GPU resources retired by earlier ring growth. Call once per submitted frame.
func (p *WireframePipeline) BeginFrame() {
	if p == nil || p.closed {
		return
	}
	_ = p.flushRetired()
	p.frameStarted = true
	p.ringCursor = 0
	p.pinnedSlot = -1
}

// Valid reports whether p is open and backed by live GPU resources on a live device.
func (p *WireframePipeline) Valid() bool {
	if p == nil || p.closed || p.dev == nil || p.dev.IsLost() {
		return false
	}
	if p.cx != nil && p.cx.Disposed() {
		return false
	}
	return p.ringBuf.Valid() && p.ringBG.Valid() && p.drawLayout.Valid()
}

// Draw records one [GPUWireframeMesh] draw with mat into pass. The caller must have
// already bound [CameraBuffer.BindGroup] at [CameraGroup] (@group(0)) on pass.
func (p *WireframePipeline) Draw(pass *gpu.RenderPass, mesh *GPUWireframeMesh, model math3d.Mat4, mat WireframeMaterial) error {
	if !p.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: wireframe pipeline is not valid"}
	}
	if pass == nil {
		return fmt.Errorf("%w: nil render pass", ErrInvalidWireframe)
	}
	if !mesh.Valid() {
		return fmt.Errorf("%w: wireframe mesh is not valid", ErrInvalidWireframe)
	}
	if err := mat.Validate(); err != nil {
		return err
	}

	doubleSided := mat.DoubleSided || p.defaultOpts.DoubleSided
	noDepth := mat.NoDepthTest || p.defaultOpts.NoDepthTest
	blended := mat.FillOpacity < 1 || p.blendState != nil
	depthWrite := !noDepth && (mat.FillOpacity >= 1 || (mat.FillOpacity <= 0 && mat.Color[3] >= 1))
	if p.defaultOpts.DepthWrite != nil {
		depthWrite = *p.defaultOpts.DepthWrite
	}
	if mat.DepthWrite != nil {
		depthWrite = *mat.DepthWrite
	}
	key := wireframePipeKey{
		blended:     blended,
		doubleSided: doubleSided,
		cullFront:   p.defaultOpts.CullFront,
		mirrored:    p.defaultOpts.Mirrored != (matcapMat3Det(model) < 0),
		depthWrite:  depthWrite,
		noDepthTest: noDepth,
	}

	pipe, err := p.pipelineFor(key)
	if err != nil {
		return err
	}
	ringBG, off, err := p.allocUniformSlot()
	if err != nil {
		return err
	}
	data := p.encodeUniform(model, mat)
	p.dev.WriteBuffer(p.ringBuf, uint64(off), data)

	pass.SetPipeline(pipe)
	pass.SetBindGroup(1, ringBG, off)
	mesh.Draw(pass)
	return nil
}

// Close releases all GPU buffers, bind groups, layouts, and pipelines owned by p.
// Safe to call on nil or more than once.
func (p *WireframePipeline) Close() error {
	if p == nil || p.closed {
		return nil
	}
	p.closed = true
	var err error
	err = errors.Join(err, p.flushRetired())
	for i := range p.pipes {
		untrackGPUResource(p.pipes[i].trackID)
		if p.pipes[i].pipe != nil {
			err = errors.Join(err, p.pipes[i].pipe.Close())
		}
		p.pipes[i] = wireframePipeEntry{}
	}
	p.pipes = nil

	untrackGPUResource(p.ringTrackID)
	p.ringTrackID = 0
	if p.ringBG != nil {
		err = errors.Join(err, p.ringBG.Close())
		p.ringBG = nil
	}
	if p.ringBuf != nil {
		err = errors.Join(err, p.ringBuf.Close())
		p.ringBuf = nil
	}
	disposeScope(p.ringScope)
	p.ringScope = nil

	if p.drawLayout != nil {
		err = errors.Join(err, p.drawLayout.Close())
		p.drawLayout = nil
	}
	disposeScope(p.baseScope)
	p.baseScope = nil
	return err
}
