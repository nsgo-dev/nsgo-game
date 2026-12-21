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
// When dev is nil or lacks compute shader or 3D texture support, GPULiquidDomain
// falls back seamlessly to a CPU fluid3d.LiquidDomain.
type GPULiquidDomain struct {
	cx    *core.Scope
	dev   *gpu.Device
	label string

	cfg           fluid3d.LiquidConfig
	nx, ny, nz    int
	subDt         float32
	minH          float32
	jacobiIters   int
	stepCount     int
	particleCount int

	gpuActive bool
	cpuLiquid *fluid3d.LiquidDomain
	cpuSDF    []float32
	cpuPacked []byte

	// seeder reuses fluid3d.LiquidDomain's deterministic Fill/obstacle sampling for initial upload on GPU.
	seeder *fluid3d.LiquidDomain

	tex           *gpu.Texture
	packBytesPerR uint32
	packRowU32    uint32

	layout         *gpu.BindGroupLayout
	pipeClear      *gpu.ComputePipeline
	pipeP2G        *gpu.ComputePipeline
	pipeNormForces *gpu.ComputePipeline
	pipeDiv        *gpu.ComputePipeline
	pipeJacobi     *gpu.ComputePipeline
	pipeProj       *gpu.ComputePipeline
	pipeG2P        *gpu.ComputePipeline
	pipePack       *gpu.ComputePipeline

	paramsBuf   *gpu.Buffer
	particleBuf *gpu.Buffer
	accumVelBuf *gpu.Buffer
	accumWBuf   *gpu.Buffer
	velGridBuf  *gpu.Buffer
	savedVelBuf *gpu.Buffer
	liquidMask  *gpu.Buffer
	solidPhiBuf *gpu.Buffer
	divBuf      *gpu.Buffer
	pressA      *gpu.Buffer
	pressB      *gpu.Buffer
	packBuf     *gpu.Buffer

	groupA *gpu.BindGroup
	groupB *gpu.BindGroup

	closed bool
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
		cx:            cx,
		dev:           dev,
		label:         label,
		cfg:           norm,
		nx:            norm.NX,
		ny:            norm.NY,
		nz:            norm.NZ,
		subDt:         subDt,
		minH:          minH,
		jacobiIters:   iters,
		packBytesPerR: packBPR,
		packRowU32:    packBPR / 4,
	}

	if dev != nil && dev.SupportsCompute() && dev.SupportsTexture3D() {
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
// by Step, or nil when running without a 3D-texture-capable device or after Close.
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

// Reset removes all particles and resets StepCount to zero.
func (g *GPULiquidDomain) Reset() {
	if g == nil {
		return
	}
	g.stepCount = 0
	g.particleCount = 0
	if g.cpuLiquid != nil {
		g.cpuLiquid.Reset()
	}
	if g.seeder != nil {
		g.seeder.Reset()
	}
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

	if g.layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: g.label + " layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 7, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 8, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 9, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 10, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 11, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		},
	}); err != nil {
		return err
	}

	type pipeSpec struct {
		dst   **gpu.ComputePipeline
		entry string
		src   string
	}
	specs := []pipeSpec{
		{&g.pipeClear, "clear_grid", gpuLiquidCommonWGSL + "\n" + gpuLiquidClearWGSL},
		{&g.pipeP2G, "p2g_splat", gpuLiquidCommonWGSL + "\n" + gpuLiquidP2GWGSL},
		{&g.pipeNormForces, "norm_and_forces", gpuLiquidCommonWGSL + "\n" + gpuLiquidNormForcesWGSL},
		{&g.pipeDiv, "liquid_divergence", gpuLiquidCommonWGSL + "\n" + gpuLiquidDivWGSL},
		{&g.pipeJacobi, "liquid_jacobi", gpuLiquidCommonWGSL + "\n" + gpuLiquidJacobiWGSL},
		{&g.pipeProj, "liquid_project", gpuLiquidCommonWGSL + "\n" + gpuLiquidProjectWGSL},
		{&g.pipeG2P, "g2p_advect", gpuLiquidCommonWGSL + "\n" + gpuLiquidG2PAdvectWGSL},
		{&g.pipePack, "pack_liquid_sdf", gpuLiquidCommonWGSL + "\n" + gpuLiquidPackSDFWGSL},
	}
	for _, sp := range specs {
		mod, err := gpu.CompileWGSL(sp.src)
		if err != nil {
			return fmt.Errorf("gpufluid: compile GPU liquid shader %s: %w", sp.entry, err)
		}
		if *sp.dst, err = dev.CreateComputePipeline(cx, gpu.ComputePipelineDesc{
			Label:   g.label + " " + sp.entry,
			Compute: gpu.ShaderStage{Module: mod, EntryPoint: sp.entry},
			Layouts: []*gpu.BindGroupLayout{g.layout},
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

	makeGroup := func(label string, pIn, pOut *gpu.Buffer) (*gpu.BindGroup, error) {
		return dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
			Label:  label,
			Layout: g.layout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: g.paramsBuf, Size: gpuLiquidParamsSize},
				{Binding: 1, Buffer: g.particleBuf},
				{Binding: 2, Buffer: g.accumVelBuf},
				{Binding: 3, Buffer: g.accumWBuf},
				{Binding: 4, Buffer: g.velGridBuf},
				{Binding: 5, Buffer: g.savedVelBuf},
				{Binding: 6, Buffer: g.liquidMask},
				{Binding: 7, Buffer: g.solidPhiBuf},
				{Binding: 8, Buffer: g.divBuf},
				{Binding: 9, Buffer: pIn},
				{Binding: 10, Buffer: pOut},
				{Binding: 11, Buffer: g.packBuf},
			},
		})
	}
	if g.groupA, err = makeGroup(g.label+" groupA", g.pressA, g.pressB); err != nil {
		return err
	}
	if g.groupB, err = makeGroup(g.label+" groupB", g.pressB, g.pressA); err != nil {
		return err
	}
	return nil
}

// Step advances the liquid simulation by one fixed step and updates Texture()
// directly on the GPU via CopyBufferToTexture with zero CPU readbacks.
// On CPU fallback (UsesGPU() == false), enc may be nil.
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
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "gpufluid: nil encoder on GPU compute path"}
	}
	g.dev.WriteBuffer(g.paramsBuf, 0, g.encodeParams())

	wx := uint32((g.nx + gpuFluidWG - 1) / gpuFluidWG)
	wy := uint32((g.ny + gpuFluidWG - 1) / gpuFluidWG)
	wz := uint32((g.nz + gpuFluidWG - 1) / gpuFluidWG)
	pGroups := uint32((max(g.particleCount, 1) + gpuLiquidPartWG - 1) / gpuLiquidPartWG)

	pass := enc.BeginComputePass()
	for range g.cfg.Substeps {
		pass.SetPipeline(g.pipeClear)
		pass.SetBindGroup(0, g.groupA)
		pass.Dispatch(wx, wy, wz)

		if g.particleCount > 0 {
			pass.SetPipeline(g.pipeP2G)
			pass.SetBindGroup(0, g.groupA)
			pass.Dispatch(pGroups, 1, 1)
		}

		pass.SetPipeline(g.pipeNormForces)
		pass.SetBindGroup(0, g.groupA)
		pass.Dispatch(wx, wy, wz)

		pass.SetPipeline(g.pipeDiv)
		pass.SetBindGroup(0, g.groupA)
		pass.Dispatch(wx, wy, wz)

		pass.SetPipeline(g.pipeJacobi)
		for it := range g.jacobiIters {
			if it&1 == 0 {
				pass.SetBindGroup(0, g.groupA)
			} else {
				pass.SetBindGroup(0, g.groupB)
			}
			pass.Dispatch(wx, wy, wz)
		}

		pass.SetPipeline(g.pipeProj)
		pass.SetBindGroup(0, g.groupA)
		pass.Dispatch(wx, wy, wz)

		if g.particleCount > 0 {
			pass.SetPipeline(g.pipeG2P)
			pass.SetBindGroup(0, g.groupA)
			pass.Dispatch(pGroups, 1, 1)
		}
	}

	pass.SetPipeline(g.pipePack)
	pass.SetBindGroup(0, g.groupA)
	pass.Dispatch(wx, wy, wz)
	pass.End()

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
	g.stepCount++
	return nil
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
	if g.groupA != nil {
		_ = g.groupA.Close()
		g.groupA = nil
	}
	if g.groupB != nil {
		_ = g.groupB.Close()
		g.groupB = nil
	}
	for _, b := range []**gpu.Buffer{
		&g.packBuf, &g.pressB, &g.pressA, &g.divBuf, &g.solidPhiBuf,
		&g.liquidMask, &g.savedVelBuf, &g.velGridBuf, &g.accumWBuf,
		&g.accumVelBuf, &g.particleBuf, &g.paramsBuf,
	} {
		if *b != nil {
			_ = (*b).Close()
			*b = nil
		}
	}
	for _, p := range []**gpu.ComputePipeline{
		&g.pipePack, &g.pipeG2P, &g.pipeProj, &g.pipeJacobi,
		&g.pipeDiv, &g.pipeNormForces, &g.pipeP2G, &g.pipeClear,
	} {
		if *p != nil {
			_ = (*p).Close()
			*p = nil
		}
	}
	if g.layout != nil {
		_ = g.layout.Close()
		g.layout = nil
	}
	if g.tex != nil {
		_ = g.tex.Close()
		g.tex = nil
	}
	return nil
}
