package gpufluid

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// jitterSubMul and jitterSrcMul are the substep and source multipliers of fluid3d.Domain's seeded per-cell jitter hash; the WGSL side holds the cell multipliers.
const (
	jitterSubMul = 0x9e3779b97f4a7c15
	jitterSrcMul = 0xbf58476d1ce4e5b9
)

const (
	gpuFluidMaxSources     = 16
	gpuFluidSourceSize     = 112 // 7 * vec4
	gpuFluidParamsSize     = 128 // 8 * vec4
	gpuFluidSubstepSize    = 16  // 1 * vec4<u32> per dynamic-offset slot
	gpuFluidWG             = 4
	defaultMaxWorkgroupDim = 65535
)

// GPUDomainOptions configures NewGPUDomain.
type GPUDomainOptions struct {
	// Label names the GPU buffers, texture, and pipelines in capture tools.
	Label string
	// LightDir is the initial domain-local direction toward the directional light
	// used for volumetric self-shadowing transmittance packed into channel B.
	// Zero disables self-shadowing (transmittance = 1).
	LightDir [3]float32
	// Extinction scales Beer-Lambert self-shadowing attenuation (default 0 = no attenuation).
	// Negative, NaN, or infinite values are sanitized to 0.
	Extinction float32
}

// GPUDomain runs a 3D Eulerian smoke/fire fluid simulation in WGSL compute shaders and updates a gpu.Dim3D FormatRGBA16Float texture directly (R = density, G = temperature, B = directional transmittance, A = 1) via CopyBufferToTexture with zero per-frame CPU readbacks; ReadGrids and WriteGrid reach the simulation grids between steps.
//
// GPU compute scope vs CPU fluid3d.Domain: each substep runs the CPU's passes in the CPU's order (velocity advection; up to 16 SourceSphere, SourceBox and SourceMask sources per Step, with the seeded per-cell jitter Vorticity adds inside them; buoyancy; vorticity confinement; Jacobi pressure projection; scalar advection, decay and fire combustion), then marches directional Beer-Lambert transmittance up to min(max(NX, NY, NZ), 64) steps. Sources past the 16th are skipped, Config.Obstacles are ignored, and EmitReplace cells are not held again after advection. Each distinct SourceMask uploads 4 bytes per cell in the Step that changes it.
//
// The GPU keeps velocity at cell centers where the CPU keeps it on staggered faces, so the two agree closely only in still air, where SourceMask emission, decay and burning match per voxel within 1e-5. Once gas moves, a 10x12x10 buoyant plume differs by up to 9% of its peak density per voxel after 3 steps whether or not vorticity is on, and the velocity vorticity confinement adds matches the CPU's within 0.035 m/s per voxel (cosine similarity 0.98).
//
// When dev is nil or lacks compute shader or 3D texture support, GPUDomain falls back seamlessly to a CPU fluid3d.Domain (uploading the 3D texture when SupportsTexture3D is true).
type GPUDomain struct {
	cx    *core.Scope
	dev   *gpu.Device
	label string

	cfg       fluid3d.Config
	nx        int
	ny        int
	nz        int
	subDt     float32
	stepCount int

	lightDir   [3]float32
	extinction float32

	gpuActive bool
	cpuDomain *fluid3d.Domain
	cpuTrans  []float32
	cpuPacked []byte

	tex           *gpu.Texture
	packBytesPerR uint32
	packRowU32    uint32

	simLayout    *gpu.BindGroupLayout
	packLayout   *gpu.BindGroupLayout
	pipeClear    *gpu.ComputePipeline
	pipeAdvVel   *gpu.ComputePipeline
	pipeDiv      *gpu.ComputePipeline
	pipeJacobi   *gpu.ComputePipeline
	pipeProj     *gpu.ComputePipeline
	pipeAdvScal  *gpu.ComputePipeline
	pipeCopyScal *gpu.ComputePipeline
	pipePack     *gpu.ComputePipeline
	pipeWrite    *gpu.ComputePipeline
	// pipeVort* are compiled only when Config.Vorticity > 0.
	pipeVortCurl  *gpu.ComputePipeline
	pipeVortForce *gpu.ComputePipeline
	pipeVortApply *gpu.ComputePipeline
	writeLayout   *gpu.BindGroupLayout

	paramsBuf *gpu.Buffer
	// substepBuf holds one jitter seed slot per substep, bound with a dynamic offset.
	substepBuf *gpu.Buffer
	velA       *gpu.Buffer
	velB       *gpu.Buffer
	scalarA    *gpu.Buffer
	scalarB    *gpu.Buffer
	divBuf     *gpu.Buffer
	pressA     *gpu.Buffer
	pressB     *gpu.Buffer
	sourcesBuf *gpu.Buffer
	packBuf    *gpu.Buffer
	// maskBuf holds maskCap sanitized SourceMask grids back to back; maskShadow is the last upload.
	maskBuf    *gpu.Buffer
	maskCap    int
	maskShadow []byte
	// retired keeps buffers and bind groups replaced by a larger mask buffer alive until Close, because encoders recorded before the growth may still reference them.
	retired []interface{ Close() error }

	// uniformAlign is the dynamic uniform offset stride; writeFieldBuf holds one GridField index per slot.
	uniformAlign  uint32
	writeFieldBuf *gpu.Buffer
	// stageBuf and writeGroup are allocated by the first WriteGrid.
	stageBuf   *gpu.Buffer
	writeGroup *gpu.BindGroup

	// simGroupA binds (pressA -> press_in, pressB -> press_out);
	// simGroupB swaps them for zero-copy Jacobi ping-pong.
	simGroupA *gpu.BindGroup
	simGroupB *gpu.BindGroup
	packGroup *gpu.BindGroup

	closed bool
}

func domainSimLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " sim layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 7, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 8, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 9, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 10, Visibility: gpu.StageCompute, Type: gpu.BindingUniform, HasDynamicOffset: true},
		},
	}
}

func domainPackLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " pack layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		},
	}
}

// NewGPUDomain validates cfg and allocates a GPUDomain on dev scoped to cx.
// When dev is nil or lacks compute or 3D texture support, NewGPUDomain falls
// back automatically to a CPU fluid3d.Domain.
func NewGPUDomain(cx *core.Scope, dev *gpu.Device, cfg fluid3d.Config, opts GPUDomainOptions) (*GPUDomain, error) {
	norm, err := cfg.Validate()
	if err != nil {
		return nil, err
	}
	label := opts.Label
	if label == "" {
		label = "fluid3d.gpu_domain"
	}
	subDt := 1 / float32(norm.StepRate*float32(norm.Substeps))
	packBPR := alignUp256(uint32(norm.NX * 8))
	ext := opts.Extinction
	if !isFinite32(ext) || ext < 0 {
		ext = 0
	}

	g := &GPUDomain{
		cx:            cx,
		dev:           dev,
		label:         label,
		cfg:           norm,
		nx:            norm.NX,
		ny:            norm.NY,
		nz:            norm.NZ,
		subDt:         subDt,
		lightDir:      normalizeLightDir(opts.LightDir),
		extinction:    ext,
		packBytesPerR: packBPR,
		packRowU32:    packBPR / 4,
	}

	if dev != nil && dev.SupportsCompute() && dev.SupportsTexture3D() {
		g.gpuActive = true
		if err := g.initGPU(); err != nil {
			_ = g.Close()
			return nil, err
		}
		return g, nil
	}

	// Automatic CPU fallback.
	dom, err := fluid3d.NewDomain(norm)
	if err != nil {
		return nil, err
	}
	g.cpuDomain = dom
	if dev != nil && dev.SupportsTexture3D() {
		tex, err := dev.CreateTexture(cx, gpu.TextureDesc{
			Label:     label + " volume3d (cpu fallback)",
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
func (g *GPUDomain) UsesGPU() bool { return g != nil && g.gpuActive }

// Dims returns the grid dimensions (NX, NY, NZ).
func (g *GPUDomain) Dims() (nx, ny, nz int) {
	if g == nil {
		return 0, 0, 0
	}
	return g.nx, g.ny, g.nz
}

// StepCount returns how many fixed steps g has executed.
func (g *GPUDomain) StepCount() int {
	if g == nil {
		return 0
	}
	return g.stepCount
}

// Texture returns the gpu.Dim3D FormatRGBA16Float volume texture updated by Step
// and Reset, or nil when running without a 3D-texture-capable device or after Close.
func (g *GPUDomain) Texture() *gpu.Texture {
	if g == nil || g.closed {
		return nil
	}
	return g.tex
}

// CPUDomain returns the fallback CPU fluid3d.Domain when UsesGPU() is false, or nil on the GPU path.
func (g *GPUDomain) CPUDomain() *fluid3d.Domain {
	if g == nil || g.gpuActive {
		return nil
	}
	return g.cpuDomain
}

// SetLighting updates the directional light vector and extinction coefficient
// used when packing Beer-Lambert transmittance into channel B of Texture().
func (g *GPUDomain) SetLighting(localToLight [3]float32, extinction float32) {
	if g == nil {
		return
	}
	g.lightDir = normalizeLightDir(localToLight)
	if !isFinite32(extinction) || extinction < 0 {
		extinction = 0
	}
	g.extinction = extinction
}

func (g *GPUDomain) initGPU() error {
	dev, cx := g.dev, g.cx
	var err error
	n := uint64(g.nx) * uint64(g.ny) * uint64(g.nz)

	if g.tex, err = dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     g.label + " volume3d",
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

	if g.simLayout, err = dev.CreateBindGroupLayoutDesc(cx, domainSimLayoutDesc(g.label)); err != nil {
		return err
	}
	if g.packLayout, err = dev.CreateBindGroupLayoutDesc(cx, domainPackLayoutDesc(g.label)); err != nil {
		return err
	}
	if g.writeLayout, err = dev.CreateBindGroupLayoutDesc(cx, domainWriteLayoutDesc(g.label)); err != nil {
		return err
	}
	g.uniformAlign = max(256, dev.Limits().MinUniformBufferAlignment)

	type pipeSpec struct {
		dst    **gpu.ComputePipeline
		entry  string
		src    string
		layout *gpu.BindGroupLayout
	}
	specs := []pipeSpec{
		{&g.pipeClear, "clear_domain", gpuDomainSimBindingsWGSL + "\n" + gpuDomainClearWGSL, g.simLayout},
		{&g.pipeAdvVel, "advect_vel_sources", gpuDomainSimBindingsWGSL + "\n" + gpuDomainAdvectVelSourcesWGSL, g.simLayout},
		{&g.pipeDiv, "divergence_pass", gpuDomainSimBindingsWGSL + "\n" + gpuDomainDivergenceWGSL, g.simLayout},
		{&g.pipeJacobi, "jacobi_pressure", gpuDomainSimBindingsWGSL + "\n" + gpuDomainJacobiWGSL, g.simLayout},
		{&g.pipeProj, "project_velocity", gpuDomainSimBindingsWGSL + "\n" + gpuDomainProjectWGSL, g.simLayout},
		{&g.pipeAdvScal, "advect_scalars", gpuDomainSimBindingsWGSL + "\n" + gpuDomainAdvectScalarsWGSL, g.simLayout},
		{&g.pipeCopyScal, "copy_scalars", gpuDomainSimBindingsWGSL + "\n" + gpuDomainCopyScalarsWGSL, g.simLayout},
		{&g.pipePack, "pack_volume", gpuDomainPackBindingsWGSL + "\n" + gpuDomainPackVolumeWGSL, g.packLayout},
		{&g.pipeWrite, "write_grid", gpuDomainWriteGridWGSL, g.writeLayout},
	}
	if g.cfg.Vorticity > 0 {
		specs = append(specs,
			pipeSpec{&g.pipeVortCurl, "vort_curl", gpuDomainSimBindingsWGSL + "\n" + gpuDomainVortCurlWGSL, g.simLayout},
			pipeSpec{&g.pipeVortForce, "vort_force", gpuDomainSimBindingsWGSL + "\n" + gpuDomainVortForceWGSL, g.simLayout},
			pipeSpec{&g.pipeVortApply, "vort_apply", gpuDomainSimBindingsWGSL + "\n" + gpuDomainVortApplyWGSL, g.simLayout},
		)
	}
	for _, sp := range specs {
		mod, err := gpu.CompileWGSL(sp.src)
		if err != nil {
			return fmt.Errorf("gpufluid: compile GPU domain shader %s: %w", sp.entry, err)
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
		Size:  gpuFluidParamsSize,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	}); err != nil {
		return err
	}
	if g.substepBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " substeps",
		Size:  uint64(fluid3d.MaxSubsteps) * uint64(g.uniformAlign),
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	}); err != nil {
		return err
	}
	if g.sourcesBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " sources",
		Size:  gpuFluidMaxSources * gpuFluidSourceSize,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	}); err != nil {
		return err
	}
	if g.velA, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " velA",
		Size:  n * 16,
		Usage: gpu.UsageStorage | gpu.UsageCopySrc,
	}); err != nil {
		return err
	}
	if g.velB, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " velB",
		Size:  n * 16,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	if g.scalarA, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " scalarA",
		Size:  n * 16,
		Usage: gpu.UsageStorage | gpu.UsageCopySrc,
	}); err != nil {
		return err
	}
	if g.scalarB, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " scalarB",
		Size:  n * 16,
		Usage: gpu.UsageStorage,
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
	if g.writeFieldBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " write fields",
		Size:  uint64(gridFieldCount) * uint64(g.uniformAlign),
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	}); err != nil {
		return err
	}
	dev.WriteBuffer(g.writeFieldBuf, 0, encodeWriteFields(g.uniformAlign))
	// WriteGrid can run before the first Step or Reset, and its kernel reads the grid dimensions from params.
	dev.WriteBuffer(g.paramsBuf, 0, g.encodeParams(0))
	packBytes := uint64(g.packBytesPerR) * uint64(g.ny) * uint64(g.nz)
	if g.packBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " pack",
		Size:  packBytes,
		Usage: gpu.UsageStorage | gpu.UsageCopySrc,
	}); err != nil {
		return err
	}

	if g.maskBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " masks",
		Size:  16,
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
	}); err != nil {
		return err
	}
	if err := g.createSimGroups(); err != nil {
		return err
	}
	if g.packGroup, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  g.label + " packGroup",
		Layout: g.packLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: g.paramsBuf, Size: gpuFluidParamsSize},
			{Binding: 1, Buffer: g.scalarA},
			{Binding: 2, Buffer: g.packBuf},
		},
	}); err != nil {
		return err
	}
	return nil
}

func (g *GPUDomain) createSimGroups() error {
	makeSimGroup := func(label string, pIn, pOut *gpu.Buffer) (*gpu.BindGroup, error) {
		return g.dev.CreateBindGroupDesc(g.cx, gpu.BindGroupDesc{
			Label:  label,
			Layout: g.simLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: g.paramsBuf, Size: gpuFluidParamsSize},
				{Binding: 1, Buffer: g.sourcesBuf, Size: gpuFluidMaxSources * gpuFluidSourceSize},
				{Binding: 2, Buffer: g.velA},
				{Binding: 3, Buffer: g.velB},
				{Binding: 4, Buffer: g.scalarA},
				{Binding: 5, Buffer: g.scalarB},
				{Binding: 6, Buffer: g.divBuf},
				{Binding: 7, Buffer: pIn},
				{Binding: 8, Buffer: pOut},
				{Binding: 9, Buffer: g.maskBuf},
				{Binding: 10, Buffer: g.substepBuf, Size: gpuFluidSubstepSize},
			},
		})
	}
	var err error
	if g.simGroupA, err = makeSimGroup(g.label+" simGroupA", g.pressA, g.pressB); err != nil {
		return err
	}
	g.simGroupB, err = makeSimGroup(g.label+" simGroupB", g.pressB, g.pressA)
	return err
}

// uploadMasks writes the sanitized SourceMask grids into maskBuf, growing it (and rebuilding the sim bind groups) when more masks arrive than it holds, and skips the upload when the grids match the previous Step's.
func (g *GPUDomain) uploadMasks(masks [][]float32) error {
	if len(masks) == 0 {
		return nil
	}
	n := g.nx * g.ny * g.nz
	if len(masks) > g.maskCap {
		buf, err := g.dev.CreateBuffer(g.cx, gpu.BufferDesc{
			Label: g.label + " masks",
			Size:  uint64(len(masks)) * uint64(n) * 4,
			Usage: gpu.UsageStorage | gpu.UsageCopyDst,
		})
		if err != nil {
			return err
		}
		g.retired = append(g.retired, g.simGroupA, g.simGroupB, g.maskBuf)
		g.maskBuf, g.maskCap, g.maskShadow = buf, len(masks), nil
		if err := g.createSimGroups(); err != nil {
			return err
		}
	}
	raw := make([]byte, len(masks)*n*4)
	for m, mask := range masks {
		base := m * n * 4
		for i, w := range mask {
			putF32LE(raw[base+i*4:], maskWeight(w))
		}
	}
	if bytes.Equal(raw, g.maskShadow) {
		return nil
	}
	g.dev.WriteBuffer(g.maskBuf, 0, raw)
	g.maskShadow = raw
	return nil
}

// Reset clears all simulation fields, updates Texture(), and resets StepCount
// to zero. On the GPU path enc must be non-nil to record the GPU clear pass.
func (g *GPUDomain) Reset(enc *gpu.Encoder) error {
	if g == nil || g.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpufluid: GPUDomain is closed"}
	}
	g.stepCount = 0
	if !g.gpuActive {
		if g.cpuDomain != nil {
			g.cpuDomain.Reset()
		}
		if g.tex != nil && g.dev != nil {
			g.uploadCPUTexture()
		}
		return nil
	}
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "gpufluid: nil encoder on GPU reset"}
	}
	g.dev.WriteBuffer(g.paramsBuf, 0, g.encodeParams(0))
	wx, wy, wz := g.dispatchDims()
	pass := enc.BeginComputePass()
	var err error
	pass.SetPipeline(g.pipeClear)
	pass.SetBindGroup(0, g.simGroupA, 0)
	err = pass.Dispatch(wx, wy, wz)
	if err == nil {
		pass.SetPipeline(g.pipePack)
		pass.SetBindGroup(0, g.packGroup)
		err = pass.Dispatch(wx, wy, wz)
	}
	pass.End()
	if err != nil {
		return err
	}
	g.copyPackedToTexture(enc)
	return nil
}

// Step advances the fluid simulation by one fixed step and updates Texture() directly on the GPU via CopyBufferToTexture with zero CPU readbacks. Step uploads its parameters and sources through the device queue, which applies every upload before the next submitted encoder runs, so submit enc before calling Step again. When UsesGPU() is false, enc may be nil and Step advances the CPU fallback fluid3d.Domain.
func (g *GPUDomain) Step(enc *gpu.Encoder, sources ...fluid3d.Source) error {
	if g == nil || g.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpufluid: GPUDomain is closed"}
	}
	if !g.gpuActive {
		g.cpuDomain.Step(sources...)
		g.stepCount = g.cpuDomain.StepCount()
		if g.tex != nil && g.dev != nil {
			g.uploadCPUTexture()
		}
		return nil
	}
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "gpufluid: nil encoder on GPU compute path"}
	}

	srcBytes, nSrc, masks := encodeGPUSources(sources, g.nx*g.ny*g.nz, g.cfg.FireEnabled())
	if err := g.uploadMasks(masks); err != nil {
		return err
	}
	if nSrc > 0 {
		g.dev.WriteBuffer(g.sourcesBuf, 0, srcBytes)
	}
	g.dev.WriteBuffer(g.paramsBuf, 0, g.encodeParams(nSrc))
	vortActive := g.pipeVortCurl != nil && g.nx >= 3 && g.ny >= 3 && g.nz >= 3
	if g.cfg.Vorticity > 0 {
		g.dev.WriteBuffer(g.substepBuf, 0, g.encodeSubsteps())
	}

	wx, wy, wz := g.dispatchDims()
	pass := enc.BeginComputePass()
	var err error
	for sub := range g.cfg.Substeps {
		off := uint32(sub) * g.uniformAlign
		pass.SetPipeline(g.pipeAdvVel)
		pass.SetBindGroup(0, g.simGroupA, off)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}

		if vortActive {
			for _, p := range []*gpu.ComputePipeline{g.pipeVortCurl, g.pipeVortForce, g.pipeVortApply} {
				pass.SetPipeline(p)
				pass.SetBindGroup(0, g.simGroupA, off)
				if err = pass.Dispatch(wx, wy, wz); err != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}

		pass.SetPipeline(g.pipeDiv)
		pass.SetBindGroup(0, g.simGroupA, off)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}

		// Even iteration count guarantees final pressure lands in pressA (bound as press_in in simGroupA).
		iters := g.cfg.PressureIterations
		if iters&1 == 1 {
			iters++
		}
		pass.SetPipeline(g.pipeJacobi)
		for it := range iters {
			if it&1 == 0 {
				pass.SetBindGroup(0, g.simGroupA, off)
			} else {
				pass.SetBindGroup(0, g.simGroupB, off)
			}
			if err = pass.Dispatch(wx, wy, wz); err != nil {
				break
			}
		}
		if err != nil {
			break
		}

		pass.SetPipeline(g.pipeProj)
		pass.SetBindGroup(0, g.simGroupA, off)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}

		pass.SetPipeline(g.pipeAdvScal)
		pass.SetBindGroup(0, g.simGroupA, off)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}

		pass.SetPipeline(g.pipeCopyScal)
		pass.SetBindGroup(0, g.simGroupA, off)
		if err = pass.Dispatch(wx, wy, wz); err != nil {
			break
		}
	}

	if err == nil {
		pass.SetPipeline(g.pipePack)
		pass.SetBindGroup(0, g.packGroup)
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
// buffer into the 3D texture on the GPU. NSGo currently rejects TextureStorageBinding
// on Dim3D textures (https://github.com/nsgo-dev/nsgo/issues/5317); once upstream
// adds 3D storage texture support, pack_volume can write to g.tex directly.
func (g *GPUDomain) copyPackedToTexture(enc *gpu.Encoder) {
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

func (g *GPUDomain) uploadCPUTexture() {
	g.cpuTrans = g.cpuDomain.ComputeLightTransmittance(g.cpuTrans, g.lightDir, g.extinction)
	dens := g.cpuDomain.Density()
	temp := g.cpuDomain.Temperature()
	oneH := float32ToFloat16(1.0)
	for i := range dens {
		off := i * 8
		binary.LittleEndian.PutUint16(g.cpuPacked[off+0:], float32ToFloat16(max(dens[i], 0)))
		binary.LittleEndian.PutUint16(g.cpuPacked[off+2:], float32ToFloat16(max(temp[i], 0)))
		binary.LittleEndian.PutUint16(g.cpuPacked[off+4:], float32ToFloat16(clamp32(g.cpuTrans[i], 0, 1)))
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

func (g *GPUDomain) dispatchDims() (uint32, uint32, uint32) {
	return uint32((g.nx + gpuFluidWG - 1) / gpuFluidWG),
		uint32((g.ny + gpuFluidWG - 1) / gpuFluidWG),
		uint32((g.nz + gpuFluidWG - 1) / gpuFluidWG)
}

func (g *GPUDomain) encodeParams(nSources int) []byte {
	b := make([]byte, gpuFluidParamsSize)
	binary.LittleEndian.PutUint32(b[0:], uint32(g.nx))
	binary.LittleEndian.PutUint32(b[4:], uint32(g.ny))
	binary.LittleEndian.PutUint32(b[8:], uint32(g.nz))
	binary.LittleEndian.PutUint32(b[12:], uint32(g.cfg.Boundary))

	putF32LE(b[16:], g.cfg.Size[0])
	putF32LE(b[20:], g.cfg.Size[1])
	putF32LE(b[24:], g.cfg.Size[2])
	putF32LE(b[28:], g.subDt)

	putF32LE(b[32:], float32(g.nx)/g.cfg.Size[0])
	putF32LE(b[36:], float32(g.ny)/g.cfg.Size[1])
	putF32LE(b[40:], float32(g.nz)/g.cfg.Size[2])
	putF32LE(b[44:], g.cfg.Vorticity)

	putF32LE(b[48:], g.cfg.Buoyancy)
	putF32LE(b[52:], g.cfg.HeatBuoyancy)
	putF32LE(b[56:], g.cfg.Dissipation)
	putF32LE(b[60:], g.cfg.Cooling)

	putF32LE(b[64:], g.cfg.ReactionSpeed)
	putF32LE(b[68:], g.cfg.FlameSmoke)
	putF32LE(b[72:], g.cfg.FlameHeat)
	putF32LE(b[76:], g.cfg.Ignition)

	putF32LE(b[80:], g.lightDir[0])
	putF32LE(b[84:], g.lightDir[1])
	putF32LE(b[88:], g.lightDir[2])
	putF32LE(b[92:], g.extinction)

	binary.LittleEndian.PutUint32(b[96:], g.packRowU32)
	binary.LittleEndian.PutUint32(b[100:], uint32(nSources))
	if g.cfg.FireEnabled() {
		binary.LittleEndian.PutUint32(b[104:], 1)
	}

	if v := g.cfg.Vorticity; v > 0 {
		// Same float32 rounding as fluid3d.Domain's confinement coefficient and source jitter amplitude.
		cellH := min(g.cfg.Size[0]/float32(g.nx), g.cfg.Size[1]/float32(g.ny), g.cfg.Size[2]/float32(g.nz))
		putF32LE(b[112:], float32(float32(float32(v*10.0)*cellH)*g.subDt))
		putF32LE(b[116:], float32(float32(v*3.0)*g.subDt))
	}
	return b
}

// encodeSubsteps returns one dynamic-offset slot per substep of the next Step holding Seed ^ subIndex*jitterSubMul, the part of fluid3d.Domain's per-cell jitter hash that varies by substep.
func (g *GPUDomain) encodeSubsteps() []byte {
	b := make([]byte, g.cfg.Substeps*int(g.uniformAlign))
	for sub := range g.cfg.Substeps {
		subIndex := uint64(g.stepCount*g.cfg.Substeps + sub)
		binary.LittleEndian.PutUint64(b[sub*int(g.uniformAlign):], g.cfg.Seed^(subIndex*jitterSubMul))
	}
	return b
}

// Close releases all GPU resources held by g. Calling Close multiple times or
// on a nil receiver is safe and returns nil.
func (g *GPUDomain) Close() error {
	if g == nil || g.closed {
		return nil
	}
	g.closed = true
	for _, r := range g.retired {
		_ = r.Close()
	}
	g.retired = nil
	for _, bg := range []**gpu.BindGroup{&g.writeGroup, &g.packGroup, &g.simGroupB, &g.simGroupA} {
		if *bg != nil {
			_ = (*bg).Close()
			*bg = nil
		}
	}
	for _, b := range []**gpu.Buffer{
		&g.substepBuf, &g.maskBuf, &g.stageBuf, &g.writeFieldBuf, &g.packBuf, &g.sourcesBuf, &g.pressB, &g.pressA, &g.divBuf,
		&g.scalarB, &g.scalarA, &g.velB, &g.velA, &g.paramsBuf,
	} {
		if *b != nil {
			_ = (*b).Close()
			*b = nil
		}
	}
	for _, p := range []**gpu.ComputePipeline{
		&g.pipeVortApply, &g.pipeVortForce, &g.pipeVortCurl, &g.pipeWrite, &g.pipePack, &g.pipeCopyScal, &g.pipeAdvScal, &g.pipeProj,
		&g.pipeJacobi, &g.pipeDiv, &g.pipeAdvVel, &g.pipeClear,
	} {
		if *p != nil {
			_ = (*p).Close()
			*p = nil
		}
	}
	for _, l := range []**gpu.BindGroupLayout{&g.writeLayout, &g.packLayout, &g.simLayout} {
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

// encodeGPUSources packs up to gpuFluidMaxSources sources with the rules fluid3d.Domain uses to skip invalid or no-op sources, and returns the distinct SourceMask grids in the order their records index them.
func encodeGPUSources(sources []fluid3d.Source, cells int, fire bool) ([]byte, int, [][]float32) {
	var out []byte
	var masks [][]float32
	count := 0
	for sIdx, src := range sources {
		if count >= gpuFluidMaxSources {
			break
		}
		if src.Shape > fluid3d.SourceMask || src.Mode > fluid3d.EmitReplace {
			continue
		}
		if !isFinite32(src.Rate) || src.Rate < 0 || !isFinite32(src.Temperature) || src.Temperature < 0 {
			continue
		}
		if !isFinite32(src.Velocity[0]) || !isFinite32(src.Velocity[1]) || !isFinite32(src.Velocity[2]) {
			continue
		}
		replace := src.Mode == fluid3d.EmitReplace
		rateOrDens := src.Rate
		if replace {
			if !isFinite32(src.Density) || src.Density < 0 {
				continue
			}
			rateOrDens = src.Density
		}
		fuel := src.Fuel
		if !isFinite32(fuel) || fuel < 0 {
			fuel = 0
		}
		if !fire {
			fuel = 0
		}
		if rateOrDens == 0 && src.Temperature == 0 && src.Velocity == ([3]float32{}) && fuel == 0 {
			continue
		}
		m := src.DomainToSource
		maskOffset := 0
		if src.Shape == fluid3d.SourceMask {
			if len(src.Mask) != cells {
				continue
			}
			slot := slices.IndexFunc(masks, func(have []float32) bool { return &have[0] == &src.Mask[0] })
			if slot < 0 {
				slot = len(masks)
				masks = append(masks, src.Mask)
			}
			maskOffset = slot * cells
			m = identityMat4()
		} else if !isFiniteMat4(m) {
			continue
		}
		if isZeroMat4(m) {
			m = identityMat4()
		}
		rec := make([]byte, gpuFluidSourceSize)
		for i := range 16 {
			putF32LE(rec[i*4:], m[i])
		}
		putF32LE(rec[64:], src.Velocity[0])
		putF32LE(rec[68:], src.Velocity[1])
		putF32LE(rec[72:], src.Velocity[2])
		putF32LE(rec[76:], rateOrDens)
		putF32LE(rec[80:], src.Temperature)
		putF32LE(rec[84:], fuel)
		putF32LE(rec[88:], float32(src.Shape))
		putF32LE(rec[92:], float32(src.Mode))
		binary.LittleEndian.PutUint64(rec[96:], uint64(sIdx)*jitterSrcMul)
		binary.LittleEndian.PutUint32(rec[104:], uint32(maskOffset))
		out = append(out, rec...)
		count++
	}
	return out, count, masks
}

// maskWeight clamps a SourceMask cell weight to [0, 1], treating NaN as 0, as fluid3d.Domain does.
func maskWeight(w float32) float32 {
	if !(w > 0) {
		return 0
	}
	return min(w, 1)
}

func alignUp256(n uint32) uint32 {
	if n == 0 {
		return 256
	}
	return (n + 255) &^ 255
}

func normalizeLightDir(v [3]float32) [3]float32 {
	if !isFinite32(v[0]) || !isFinite32(v[1]) || !isFinite32(v[2]) {
		return [3]float32{}
	}
	ls := v[0]*v[0] + v[1]*v[1] + v[2]*v[2]
	if ls <= 1e-12 {
		return [3]float32{}
	}
	inv := float32(1.0 / math.Sqrt(float64(ls)))
	return [3]float32{v[0] * inv, v[1] * inv, v[2] * inv}
}

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func isFiniteMat4(m [16]float32) bool {
	for _, v := range m {
		if !isFinite32(v) {
			return false
		}
	}
	return true
}

func isZeroMat4(m [16]float32) bool {
	for _, v := range m {
		if v != 0 {
			return false
		}
	}
	return true
}

func identityMat4() [16]float32 {
	return [16]float32{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

func clamp32(v, lo, hi float32) float32 {
	if !(v >= lo) {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func putF32LE(dst []byte, v float32) {
	binary.LittleEndian.PutUint32(dst, math.Float32bits(v))
}

func float32ToFloat16(v float32) uint16 {
	bits := math.Float32bits(v)
	sign := uint16((bits >> 16) & 0x8000)
	exp := int((bits>>23)&0xff) - 127
	mant := bits & 0x7fffff
	if exp == 128 {
		if mant != 0 {
			return 0
		}
		return sign | 0x7bff
	}
	if exp > 15 {
		return sign | 0x7bff
	}
	if exp < -14 {
		if exp < -24 {
			return sign
		}
		shift := uint(-14 - exp)
		m := uint16((mant | 0x800000) >> (shift + 13))
		return sign | m
	}
	return sign | uint16(exp+15)<<10 | uint16(mant>>13)
}
