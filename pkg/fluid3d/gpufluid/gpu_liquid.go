package gpufluid

import (
	"encoding/binary"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	gpuLiquidParamsSize   = 96 // 6 * vec4
	gpuLiquidParticleSize = 32 // 2 * vec4<f32>
	gpuLiquidPartWG       = 64
	gpuLiquidDefaultIters = 24
)

// GPULiquidOptions configures NewGPULiquidDomain.
type GPULiquidOptions struct {
	// Label names GPU buffers, texture, and pipelines in capture tools.
	Label string
	// PressureIterations overrides the GPU Jacobi pressure iteration count (0 defaults to 24).
	PressureIterations int
}

// GPULiquidDomain runs a 3D FLIP/PIC liquid simulation in WGSL compute shaders
// and packs a 3D signed-distance and occupancy volume (R = SDF, G = occupancy,
// B = 0, A = 1) directly into a gpu.Dim3D FormatRGBA16Float texture via
// CopyBufferToTexture with zero per-frame CPU readbacks.
//
// GPU compute scope vs CPU fluid3d.LiquidDomain: particles are seeded via Fill,
// and Step rejects non-empty per-step LiquidSource inflows with gpu.ErrUnsupported
// on the GPU path. The GPU solver runs fixed-point P2G splatting (clamped to
// [-64, 64] m/s per axis to prevent i32 accumulation overflow), gravity,
// two-layer free-surface velocity extrapolation, Jacobi pressure projection,
// RK2 particle advection with obstacle SDF push-out, and SDF packing; implicit
// viscosity and adaptive CFL substep splitting run on CPU fluid3d.LiquidDomain only.
//
// When dev is nil or lacks compute shader or 3D texture support, GPULiquidDomain
// falls back seamlessly to a CPU fluid3d.LiquidDomain.
type GPULiquidDomain struct {
	cx    *core.Scope
	dev   *gpu.Device
	label string

	cfg                 fluid3d.LiquidConfig
	nx, ny, nz          int
	subDt               float32
	minH                float32
	jacobiIters         int
	stepCount           int
	particleCount       int
	maxWorkgroupsPerDim uint32

	gpuActive bool
	cpuLiquid *fluid3d.LiquidDomain
	cpuSDF    []float32
	cpuPacked []byte

	// seeder reuses fluid3d.LiquidDomain's deterministic Fill/obstacle sampling for initial upload on GPU.
	seeder *fluid3d.LiquidDomain

	tex           *gpu.Texture
	packBytesPerR uint32
	packRowU32    uint32

	p2gLayout        *gpu.BindGroupLayout
	extrapLayout     *gpu.BindGroupLayout
	pressureLayout   *gpu.BindGroupLayout
	advectPackLayout *gpu.BindGroupLayout
	pipeClear        *gpu.ComputePipeline
	pipeP2G          *gpu.ComputePipeline
	pipeNormForces   *gpu.ComputePipeline
	pipeExtrap       *gpu.ComputePipeline
	pipeDiv          *gpu.ComputePipeline
	pipeJacobi       *gpu.ComputePipeline
	pipeProj         *gpu.ComputePipeline
	pipeG2P          *gpu.ComputePipeline
	pipePack         *gpu.ComputePipeline

	paramsBuf   *gpu.Buffer
	particleBuf *gpu.Buffer
	accumVelBuf *gpu.Buffer
	accumWBuf   *gpu.Buffer
	velGridBuf  *gpu.Buffer
	velTmpBuf   *gpu.Buffer
	savedVelBuf *gpu.Buffer
	liquidMask  *gpu.Buffer
	solidPhiBuf *gpu.Buffer
	divBuf      *gpu.Buffer
	pressA      *gpu.Buffer
	pressB      *gpu.Buffer
	packBuf     *gpu.Buffer

	p2gGroup          *gpu.BindGroup
	extrapVelGroupA   *gpu.BindGroup
	extrapVelGroupB   *gpu.BindGroup
	extrapSavedGroupA *gpu.BindGroup
	extrapSavedGroupB *gpu.BindGroup
	pressGroupA       *gpu.BindGroup
	pressGroupB       *gpu.BindGroup
	advectPackGroup   *gpu.BindGroup

	closed bool
}

func liquidP2GLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " p2g layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 7, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		},
	}
}

func liquidExtrapolateLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " extrapolate layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		},
	}
}

func liquidPressureLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " pressure layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		},
	}
}

func liquidAdvectPackLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " advect/pack layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		},
	}
}

// NewGPULiquidDomain validates cfg and allocates a GPULiquidDomain on dev
// scoped to cx. When dev is nil or lacks compute or 3D texture support, it
// falls back automatically to a CPU fluid3d.LiquidDomain.
func NewGPULiquidDomain(cx *core.Scope, dev *gpu.Device, cfg fluid3d.LiquidConfig, opts GPULiquidOptions) (*GPULiquidDomain, error) {
	seeder, err := fluid3d.NewLiquidDomain(cfg)
	if err != nil {
		return nil, err
	}
	norm := seeder.Config()
	label := opts.Label
	if label == "" {
		label = "fluid3d.gpu_liquid"
	}
	iters := opts.PressureIterations
	if iters <= 0 {
		iters = gpuLiquidDefaultIters
	}
	if iters&1 == 1 {
		iters++
	}
	hx := norm.Size[0] / float32(norm.NX)
	hy := norm.Size[1] / float32(norm.NY)
	hz := norm.Size[2] / float32(norm.NZ)
	minH := min(hx, hy, hz)
	subDt := 1 / float32(norm.StepRate*float32(norm.Substeps))
	packBPR := alignUp256(uint32(norm.NX * 8))

	g := &GPULiquidDomain{
		cx:                  cx,
		dev:                 dev,
		label:               label,
		cfg:                 norm,
		nx:                  norm.NX,
		ny:                  norm.NY,
		nz:                  norm.NZ,
		subDt:               subDt,
		minH:                minH,
		jacobiIters:         iters,
		maxWorkgroupsPerDim: defaultMaxWorkgroupDim,
		packBytesPerR:       packBPR,
		packRowU32:          packBPR / 4,
	}

	if dev != nil && dev.SupportsCompute() && dev.SupportsTexture3D() {
		if lim := dev.Limits().MaxComputeWorkgroupsPerDim; lim > 0 {
			g.maxWorkgroupsPerDim = lim
		}
		g.gpuActive = true
		g.seeder = seeder
		if err := g.initGPU(); err != nil {
			_ = g.Close()
			return nil, err
		}
		return g, nil
	}

	// Automatic CPU fallback.
	g.cpuLiquid = seeder
	if dev != nil && dev.SupportsTexture3D() {
		tex, err := dev.CreateTexture(cx, gpu.TextureDesc{
			Label:     label + " sdf3d (cpu fallback)",
			Dimension: gpu.Dim3D,
			Width:     uint32(g.nx),
			Height:    uint32(g.ny),
			Depth:     uint32(g.nz),
			MipLevels: 1,
			Format:    gpu.FormatRGBA16Float,
			Usage:     gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureCopySrc,
		})
		if err != nil {
			return nil, err
		}
		g.tex = tex
		g.cpuPacked = make([]byte, g.nx*g.ny*g.nz*8)
	}
	return g, nil
}

// UsesGPU reports whether g runs in GPU compute shaders (true) or CPU fallback (false).
func (g *GPULiquidDomain) UsesGPU() bool { return g != nil && g.gpuActive }

// Dims returns the grid dimensions (NX, NY, NZ).
func (g *GPULiquidDomain) Dims() (nx, ny, nz int) {
	if g == nil {
		return 0, 0, 0
	}
	return g.nx, g.ny, g.nz
}

// ParticleCount returns the number of active liquid particles.
func (g *GPULiquidDomain) ParticleCount() int {
	if g == nil {
		return 0
	}
	if !g.gpuActive && g.cpuLiquid != nil {
		return g.cpuLiquid.ParticleCount()
	}
	return g.particleCount
}

// StepCount returns how many fixed steps g has executed.
func (g *GPULiquidDomain) StepCount() int {
	if g == nil {
		return 0
	}
	return g.stepCount
}

// Texture returns the gpu.Dim3D FormatRGBA16Float SDF/occupancy texture updated
// by Step and Reset, or nil when running without a 3D-texture-capable device or after Close.
func (g *GPULiquidDomain) Texture() *gpu.Texture {
	if g == nil || g.closed {
		return nil
	}
	return g.tex
}

// CPUDomain returns the fallback CPU fluid3d.LiquidDomain when UsesGPU() is false, or nil on the GPU path.
func (g *GPULiquidDomain) CPUDomain() *fluid3d.LiquidDomain {
	if g == nil || g.gpuActive {
		return nil
	}
	return g.cpuLiquid
}

// ParticleBuffer returns the GPU particle storage buffer (32 bytes per particle:
// pos_pad vec4<f32>, vel_pad vec4<f32>) on the GPU path, or nil on CPU fallback / after Close.
func (g *GPULiquidDomain) ParticleBuffer() *gpu.Buffer {
	if g == nil || g.closed || !g.gpuActive {
		return nil
	}
	return g.particleBuf
}

// Fill seeds liquid particles inside src. On the GPU path the newly seeded
// particles are uploaded to the GPU particle buffer once with no readbacks.
func (g *GPULiquidDomain) Fill(src fluid3d.LiquidSource) (int, error) {
	if g == nil || g.closed {
		return 0, gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpufluid: GPULiquidDomain is closed"}
	}
	if !g.gpuActive {
		return g.cpuLiquid.Fill(src)
	}
	before := g.seeder.ParticleCount()
	added, err := g.seeder.Fill(src)
	if err != nil || added == 0 {
		return added, err
	}
	pos := g.seeder.Positions()
	vel := g.seeder.Velocities()
	raw := make([]byte, added*gpuLiquidParticleSize)
	for i := range added {
		p := pos[before+i]
		v := vel[before+i]
		off := i * gpuLiquidParticleSize
		putF32LE(raw[off+0:], p[0])
		putF32LE(raw[off+4:], p[1])
		putF32LE(raw[off+8:], p[2])
		putF32LE(raw[off+12:], 1)
		putF32LE(raw[off+16:], v[0])
		putF32LE(raw[off+20:], v[1])
		putF32LE(raw[off+24:], v[2])
		putF32LE(raw[off+28:], 0)
	}
	g.dev.WriteBuffer(g.particleBuf, uint64(before)*gpuLiquidParticleSize, raw)
	g.particleCount = g.seeder.ParticleCount()
	return added, nil
}

// Reset removes all particles, clears Texture() back to empty air SDF, and
// resets StepCount to zero. On the GPU path enc must be non-nil to record the
// clear/pack compute passes; on CPU fallback enc may be nil.
func (g *GPULiquidDomain) Reset(enc *gpu.Encoder) error {
	if g == nil || g.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpufluid: GPULiquidDomain is closed"}
	}
	g.stepCount = 0
	g.particleCount = 0
	if !g.gpuActive {
		if g.cpuLiquid != nil {
			g.cpuLiquid.Reset()
		}
		if g.tex != nil && g.dev != nil {
			g.uploadCPUSDFTexture()
		}
		return nil
	}
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "gpufluid: nil encoder on GPU liquid reset"}
	}
	if g.seeder != nil {
		g.seeder.Reset()
	}
	g.dev.WriteBuffer(g.paramsBuf, 0, g.encodeParams())
	wx, wy, wz := g.dispatchGridDims()
	pass := enc.BeginComputePass()
	var err error
	pass.SetPipeline(g.pipeClear)
	pass.SetBindGroup(0, g.p2gGroup)
	err = pass.Dispatch(wx, wy, wz)
	if err == nil {
		pass.SetPipeline(g.pipePack)
		pass.SetBindGroup(0, g.advectPackGroup)
		err = pass.Dispatch(wx, wy, wz)
	}
	pass.End()
	if err != nil {
		return err
	}
	g.copyPackedToTexture(enc)
	return nil
}

func (g *GPULiquidDomain) initGPU() error {
	dev, cx := g.dev, g.cx
	var err error
	n := uint64(g.nx) * uint64(g.ny) * uint64(g.nz)

	if g.tex, err = dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     g.label + " sdf3d",
		Dimension: gpu.Dim3D,
		Width:     uint32(g.nx),
		Height:    uint32(g.ny),
		Depth:     uint32(g.nz),
		MipLevels: 1,
		Format:    gpu.FormatRGBA16Float,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst | gpu.TextureCopySrc,
	}); err != nil {
		return err
	}

	if g.p2gLayout, err = dev.CreateBindGroupLayoutDesc(cx, liquidP2GLayoutDesc(g.label)); err != nil {
		return err
	}
	if g.extrapLayout, err = dev.CreateBindGroupLayoutDesc(cx, liquidExtrapolateLayoutDesc(g.label)); err != nil {
		return err
	}
	if g.pressureLayout, err = dev.CreateBindGroupLayoutDesc(cx, liquidPressureLayoutDesc(g.label)); err != nil {
		return err
	}
	if g.advectPackLayout, err = dev.CreateBindGroupLayoutDesc(cx, liquidAdvectPackLayoutDesc(g.label)); err != nil {
		return err
	}

	type pipeSpec struct {
		dst    **gpu.ComputePipeline
		entry  string
		src    string
		layout *gpu.BindGroupLayout
	}
	specs := []pipeSpec{
		{&g.pipeClear, "clear_grid", gpuLiquidP2GBindingsWGSL + "\n" + gpuLiquidClearWGSL, g.p2gLayout},
		{&g.pipeP2G, "p2g_splat", gpuLiquidP2GBindingsWGSL + "\n" + gpuLiquidP2GWGSL, g.p2gLayout},
		{&g.pipeNormForces, "norm_and_forces", gpuLiquidP2GBindingsWGSL + "\n" + gpuLiquidNormForcesWGSL, g.p2gLayout},
		{&g.pipeExtrap, "extrapolate_vel", gpuLiquidExtrapolateBindingsWGSL + "\n" + gpuLiquidExtrapolateWGSL, g.extrapLayout},
		{&g.pipeDiv, "liquid_divergence", gpuLiquidPressureBindingsWGSL + "\n" + gpuLiquidDivWGSL, g.pressureLayout},
		{&g.pipeJacobi, "liquid_jacobi", gpuLiquidPressureBindingsWGSL + "\n" + gpuLiquidJacobiWGSL, g.pressureLayout},
		{&g.pipeProj, "liquid_project", gpuLiquidPressureBindingsWGSL + "\n" + gpuLiquidProjectWGSL, g.pressureLayout},
		{&g.pipeG2P, "g2p_advect", gpuLiquidAdvectPackBindingsWGSL + "\n" + gpuLiquidG2PAdvectWGSL, g.advectPackLayout},
		{&g.pipePack, "pack_liquid_sdf", gpuLiquidAdvectPackBindingsWGSL + "\n" + gpuLiquidPackSDFWGSL, g.advectPackLayout},
	}
	for _, sp := range specs {
		mod, err := gpu.CompileWGSL(sp.src)
		if err != nil {
			return fmt.Errorf("gpufluid: compile GPU liquid shader %s: %w", sp.entry, err)
		}
		if *sp.dst, err = dev.CreateComputePipeline(cx, gpu.ComputePipelineDesc{
			Label:   g.label + " " + sp.entry,
			Compute: gpu.ShaderStage{Module: mod, EntryPoint: sp.entry},
			Layouts: []*gpu.BindGroupLayout{sp.layout},
		}); err != nil {
			return err
		}
	}

	if g.paramsBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " params",
		Size:  gpuLiquidParamsSize,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	}); err != nil {
		return err
	}
	if g.particleBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " particles",
		Size:  uint64(max(g.cfg.MaxParticles, 1)) * gpuLiquidParticleSize,
		Usage: gpu.UsageStorage | gpu.UsageCopyDst | gpu.UsageCopySrc,
	}); err != nil {
		return err
	}
	if g.accumVelBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " accumVel",
		Size:  n * 3 * 4,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	if g.accumWBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " accumW",
		Size:  n * 4,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	if g.velGridBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " velGrid",
		Size:  n * 16,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	if g.velTmpBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " velTmp",
		Size:  n * 16,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	if g.savedVelBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " savedVel",
		Size:  n * 16,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	if g.liquidMask, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " liquidMask",
		Size:  n * 4,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}

	// Sample cell-centered obstacle SDF once from seeder via exported ObstacleDistance.
	hx := g.cfg.Size[0] / float32(g.nx)
	hy := g.cfg.Size[1] / float32(g.ny)
	hz := g.cfg.Size[2] / float32(g.nz)
	halfX := g.cfg.Size[0] * 0.5
	halfY := g.cfg.Size[1] * 0.5
	halfZ := g.cfg.Size[2] * 0.5
	solidBytes := make([]byte, n*4)
	for k := range g.nz {
		pz := (float32(k)+0.5)*hz - halfZ
		for j := range g.ny {
			py := (float32(j)+0.5)*hy - halfY
			for i := range g.nx {
				px := (float32(i)+0.5)*hx - halfX
				phi := g.seeder.ObstacleDistance([3]float32{px, py, pz})
				putF32LE(solidBytes[(i+g.nx*(j+g.ny*k))*4:], phi)
			}
		}
	}
	if g.solidPhiBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " solidPhi",
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
		Data:  solidBytes,
	}); err != nil {
		return err
	}
	if g.divBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " div",
		Size:  n * 4,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	if g.pressA, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " pressA",
		Size:  n * 4,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	if g.pressB, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " pressB",
		Size:  n * 4,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	packBytes := uint64(g.packBytesPerR) * uint64(g.ny) * uint64(g.nz)
	if g.packBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " pack",
		Size:  packBytes,
		Usage: gpu.UsageStorage | gpu.UsageCopySrc,
	}); err != nil {
		return err
	}

	if g.p2gGroup, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  g.label + " p2g group",
		Layout: g.p2gLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: g.paramsBuf, Size: gpuLiquidParamsSize},
			{Binding: 1, Buffer: g.particleBuf},
			{Binding: 2, Buffer: g.accumVelBuf},
			{Binding: 3, Buffer: g.accumWBuf},
			{Binding: 4, Buffer: g.velGridBuf},
			{Binding: 5, Buffer: g.savedVelBuf},
			{Binding: 6, Buffer: g.liquidMask},
			{Binding: 7, Buffer: g.solidPhiBuf},
		},
	}); err != nil {
		return err
	}

	makeExtrapGroup := func(label string, vIn, vOut *gpu.Buffer) (*gpu.BindGroup, error) {
		return dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
			Label:  label,
			Layout: g.extrapLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: g.paramsBuf, Size: gpuLiquidParamsSize},
				{Binding: 1, Buffer: vIn},
				{Binding: 2, Buffer: vOut},
				{Binding: 3, Buffer: g.solidPhiBuf},
			},
		})
	}
	if g.extrapVelGroupA, err = makeExtrapGroup(g.label+" extrapVelA", g.velGridBuf, g.velTmpBuf); err != nil {
		return err
	}
	if g.extrapVelGroupB, err = makeExtrapGroup(g.label+" extrapVelB", g.velTmpBuf, g.velGridBuf); err != nil {
		return err
	}
	if g.extrapSavedGroupA, err = makeExtrapGroup(g.label+" extrapSavedA", g.savedVelBuf, g.velTmpBuf); err != nil {
		return err
	}
	if g.extrapSavedGroupB, err = makeExtrapGroup(g.label+" extrapSavedB", g.velTmpBuf, g.savedVelBuf); err != nil {
		return err
	}

	makePressGroup := func(label string, pIn, pOut *gpu.Buffer) (*gpu.BindGroup, error) {
		return dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
			Label:  label,
			Layout: g.pressureLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: g.paramsBuf, Size: gpuLiquidParamsSize},
				{Binding: 1, Buffer: g.velGridBuf},
				{Binding: 2, Buffer: g.liquidMask},
				{Binding: 3, Buffer: g.solidPhiBuf},
				{Binding: 4, Buffer: g.divBuf},
				{Binding: 5, Buffer: pIn},
				{Binding: 6, Buffer: pOut},
			},
		})
	}
	if g.pressGroupA, err = makePressGroup(g.label+" pressGroupA", g.pressA, g.pressB); err != nil {
		return err
	}
	if g.pressGroupB, err = makePressGroup(g.label+" pressGroupB", g.pressB, g.pressA); err != nil {
		return err
	}

	if g.advectPackGroup, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  g.label + " advect/pack group",
		Layout: g.advectPackLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: g.paramsBuf, Size: gpuLiquidParamsSize},
			{Binding: 1, Buffer: g.particleBuf},
			{Binding: 2, Buffer: g.velGridBuf},
			{Binding: 3, Buffer: g.savedVelBuf},
			{Binding: 4, Buffer: g.liquidMask},
			{Binding: 5, Buffer: g.solidPhiBuf},
			{Binding: 6, Buffer: g.packBuf},
		},
	}); err != nil {
		return err
	}
	return nil
}

// Step advances the liquid simulation by one fixed step and updates Texture()
// directly on the GPU via CopyBufferToTexture with zero CPU readbacks.
// On the GPU path, passing non-empty sources returns gpu.ErrUnsupported (seed
// particles with Fill instead, or use CPU fluid3d.LiquidDomain for dynamic inflows).
// On CPU fallback (UsesGPU() == false), enc may be nil and sources are forwarded
// to fluid3d.LiquidDomain.Step.
func (g *GPULiquidDomain) Step(enc *gpu.Encoder, sources ...fluid3d.LiquidSource) error {
	if g == nil || g.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpufluid: GPULiquidDomain is closed"}
	}
	if !g.gpuActive {
		g.cpuLiquid.Step(sources...)
		g.stepCount = g.cpuLiquid.StepCount()
		if g.tex != nil && g.dev != nil {
			g.uploadCPUSDFTexture()
		}
		return nil
	}
	if len(sources) > 0 {
		return gpu.Error{
			Code:    gpu.ErrUnsupported,
			Message: "gpufluid: per-step LiquidSource inflows are unsupported on the GPU compute path; seed with Fill or use CPU fluid3d.LiquidDomain",
		}
	}
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "gpufluid: nil encoder on GPU compute path"}
	}
	g.dev.WriteBuffer(g.paramsBuf, 0, g.encodeParams())

	wx, wy, wz := g.dispatchGridDims()
	pWX, pWY := dispatch1DShape(g.particleCount, g.maxWorkgroupsPerDim)

	pass := enc.BeginComputePass()
	var err error
	for range g.cfg.Substeps {
		pass.SetPipeline(g.pipeClear)
		pass.SetBindGroup(0, g.p2gGroup)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}

		if g.particleCount > 0 {
			pass.SetPipeline(g.pipeP2G)
			pass.SetBindGroup(0, g.p2gGroup)
			if err = pass.Dispatch(pWX, pWY, 1); err != nil {
				break
			}
		}

		pass.SetPipeline(g.pipeNormForces)
		pass.SetBindGroup(0, g.p2gGroup)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}

		// Extrapolate both saved_vel and vel_grid two cell layers into air so
		// divergence sees free-surface motion instead of stationary air walls
		// and FLIP (v_new - v_old) stays consistent at the free surface.
		pass.SetPipeline(g.pipeExtrap)
		pass.SetBindGroup(0, g.extrapSavedGroupA)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}
		pass.SetBindGroup(0, g.extrapSavedGroupB)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}
		pass.SetBindGroup(0, g.extrapVelGroupA)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}
		pass.SetBindGroup(0, g.extrapVelGroupB)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}

		pass.SetPipeline(g.pipeDiv)
		pass.SetBindGroup(0, g.pressGroupA)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}

		pass.SetPipeline(g.pipeJacobi)
		for it := range g.jacobiIters {
			if it&1 == 0 {
				pass.SetBindGroup(0, g.pressGroupA)
			} else {
				pass.SetBindGroup(0, g.pressGroupB)
			}
			if err = pass.Dispatch(wx, wy, wz); err != nil {
				break
			}
		}
		if err != nil {
			break
		}

		pass.SetPipeline(g.pipeProj)
		pass.SetBindGroup(0, g.pressGroupA)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}

		// Extrapolate projected liquid velocities two layers into air before G2P/RK2 advection.
		pass.SetPipeline(g.pipeExtrap)
		pass.SetBindGroup(0, g.extrapVelGroupA)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}
		pass.SetBindGroup(0, g.extrapVelGroupB)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}

		if g.particleCount > 0 {
			pass.SetPipeline(g.pipeG2P)
			pass.SetBindGroup(0, g.advectPackGroup)
			if err = pass.Dispatch(pWX, pWY, 1); err != nil {
				break
			}
		}
	}

	if err == nil {
		pass.SetPipeline(g.pipePack)
		pass.SetBindGroup(0, g.advectPackGroup)
		err = pass.Dispatch(wx, wy, wz)
	}
	pass.End()
	if err != nil {
		return err
	}

	g.copyPackedToTexture(enc)
	g.stepCount++
	return nil
}

// copyPackedToTexture copies the 256-byte-row-aligned packed RGBA16F storage
// buffer into the 3D SDF texture on the GPU. NSGo currently rejects
// TextureStorageBinding on Dim3D textures (https://github.com/nsgo-dev/nsgo/issues/5317);
// once upstream adds 3D storage texture support, pack_liquid_sdf can write directly to g.tex.
func (g *GPULiquidDomain) copyPackedToTexture(enc *gpu.Encoder) {
	enc.CopyBufferToTexture(
		gpu.BufferCopy{
			Buffer: g.packBuf,
			Layout: gpu.DataLayout{
				BytesPerRow:  g.packBytesPerR,
				RowsPerImage: uint32(g.ny),
			},
		},
		gpu.TextureCopy{Texture: g.tex},
		uint32(g.nx), uint32(g.ny), uint32(g.nz),
	)
}

func (g *GPULiquidDomain) dispatchGridDims() (uint32, uint32, uint32) {
	return uint32((g.nx + gpuFluidWG - 1) / gpuFluidWG),
		uint32((g.ny + gpuFluidWG - 1) / gpuFluidWG),
		uint32((g.nz + gpuFluidWG - 1) / gpuFluidWG)
}

// dispatch1DShape maps a 1D work item count into a 2D (wx, wy) workgroup grid
// whose X and Y dimensions never exceed maxDim (e.g. MaxComputeWorkgroupsPerDim).
func dispatch1DShape(count int, maxDim uint32) (uint32, uint32) {
	if count <= 0 {
		return 1, 1
	}
	if maxDim == 0 {
		maxDim = defaultMaxWorkgroupDim
	}
	groups := uint64(count+gpuLiquidPartWG-1) / gpuLiquidPartWG
	if groups <= uint64(maxDim) {
		return uint32(groups), 1
	}
	wx := uint64(maxDim)
	wy := (groups + wx - 1) / wx
	return uint32(wx), uint32(wy)
}

func (g *GPULiquidDomain) uploadCPUSDFTexture() {
	g.cpuSDF = g.cpuLiquid.SurfaceSDF(g.cpuSDF, 0)
	zeroH := float32ToFloat16(0)
	oneH := float32ToFloat16(1)
	for i, sdf := range g.cpuSDF {
		off := i * 8
		occ := float32(0)
		if sdf < 0 {
			occ = 1
		}
		binary.LittleEndian.PutUint16(g.cpuPacked[off+0:], float32ToFloat16(sdf))
		binary.LittleEndian.PutUint16(g.cpuPacked[off+2:], float32ToFloat16(occ))
		binary.LittleEndian.PutUint16(g.cpuPacked[off+4:], zeroH)
		binary.LittleEndian.PutUint16(g.cpuPacked[off+6:], oneH)
	}
	g.dev.WriteTextureRegion(gpu.TextureWrite{
		Texture: g.tex,
		Width:   uint32(g.nx),
		Height:  uint32(g.ny),
		Depth:   uint32(g.nz),
	}, g.cpuPacked, gpu.DataLayout{
		BytesPerRow:  uint32(g.nx * 8),
		RowsPerImage: uint32(g.ny),
	})
}

func (g *GPULiquidDomain) encodeParams() []byte {
	b := make([]byte, gpuLiquidParamsSize)
	binary.LittleEndian.PutUint32(b[0:], uint32(g.nx))
	binary.LittleEndian.PutUint32(b[4:], uint32(g.ny))
	binary.LittleEndian.PutUint32(b[8:], uint32(g.nz))
	binary.LittleEndian.PutUint32(b[12:], uint32(g.particleCount))

	putF32LE(b[16:], g.cfg.Size[0])
	putF32LE(b[20:], g.cfg.Size[1])
	putF32LE(b[24:], g.cfg.Size[2])
	putF32LE(b[28:], g.subDt)

	putF32LE(b[32:], float32(g.nx)/g.cfg.Size[0])
	putF32LE(b[36:], float32(g.ny)/g.cfg.Size[1])
	putF32LE(b[40:], float32(g.nz)/g.cfg.Size[2])
	putF32LE(b[44:], g.minH)

	putF32LE(b[48:], g.cfg.Size[0]*0.5)
	putF32LE(b[52:], g.cfg.Size[1]*0.5)
	putF32LE(b[56:], g.cfg.Size[2]*0.5)
	putF32LE(b[60:], g.cfg.PICBlend)

	ppa := g.cfg.ParticlesPerAxis
	rest := float32(ppa * ppa * ppa)
	putF32LE(b[64:], g.cfg.Gravity[0])
	putF32LE(b[68:], g.cfg.Gravity[1])
	putF32LE(b[72:], g.cfg.Gravity[2])
	putF32LE(b[76:], rest)

	binary.LittleEndian.PutUint32(b[80:], g.packRowU32)
	binary.LittleEndian.PutUint32(b[84:], uint32(g.nx*g.ny*g.nz))
	return b
}

// Close releases all GPU resources held by g. Calling Close multiple times or
// on a nil receiver is safe and returns nil.
func (g *GPULiquidDomain) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	for _, bg := range []**gpu.BindGroup{
		&g.advectPackGroup, &g.pressGroupB, &g.pressGroupA,
		&g.extrapSavedGroupB, &g.extrapSavedGroupA,
		&g.extrapVelGroupB, &g.extrapVelGroupA, &g.p2gGroup,
	} {
		if *bg != nil {
			_ = (*bg).Close()
			*bg = nil
		}
	}
	for _, b := range []**gpu.Buffer{
		&g.packBuf, &g.pressB, &g.pressA, &g.divBuf, &g.solidPhiBuf,
		&g.liquidMask, &g.savedVelBuf, &g.velTmpBuf, &g.velGridBuf,
		&g.accumWBuf, &g.accumVelBuf, &g.particleBuf, &g.paramsBuf,
	} {
		if *b != nil {
			_ = (*b).Close()
			*b = nil
		}
	}
	for _, p := range []**gpu.ComputePipeline{
		&g.pipePack, &g.pipeG2P, &g.pipeProj, &g.pipeJacobi,
		&g.pipeDiv, &g.pipeExtrap, &g.pipeNormForces, &g.pipeP2G, &g.pipeClear,
	} {
		if *p != nil {
			_ = (*p).Close()
			*p = nil
		}
	}
	for _, l := range []**gpu.BindGroupLayout{
		&g.advectPackLayout, &g.pressureLayout, &g.extrapLayout, &g.p2gLayout,
	} {
		if *l != nil {
			_ = (*l).Close()
			*l = nil
		}
	}
	if g.tex != nil {
		_ = g.tex.Close()
		g.tex = nil
	}
	return nil
}
