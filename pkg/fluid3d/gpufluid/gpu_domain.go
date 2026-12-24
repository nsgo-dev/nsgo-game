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
	gpuFluidParamsSize     = 224 // 14 * vec4
	gpuFluidSubstepSize    = 16  // 1 * vec4<u32> per dynamic-offset slot
	gpuFluidWG             = 4
	defaultMaxWorkgroupDim = 65535
)

// pressureSOROmega is fluid3d.Domain's over-relaxation factor for its red-black Gauss-Seidel pressure solve.
const pressureSOROmega float32 = 1.4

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
// GPU compute scope vs CPU fluid3d.Domain: each substep runs the CPU's passes in the CPU's order (velocity advection; up to 16 SourceSphere, SourceBox and SourceMask sources per Step, with the seeded per-cell jitter Vorticity adds inside them; buoyancy; vorticity confinement; pressure projection; scalar advection, decay and fire combustion), then marches directional Beer-Lambert transmittance up to min(max(NX, NY, NZ), 64) steps. Sources past the 16th are skipped, Config.Obstacles are ignored, and EmitReplace cells are not held again after advection. Each distinct SourceMask uploads 4 bytes per cell in the Step that changes it.
//
// The discretisation is the CPU's: velocity lives on a staggered MAC grid (X, Y and Z velocities on the cell faces normal to them, scalars at cell centers), every pass uses the CPU's stencils, boundary rules and float32 constants, and pressure is solved from zero each substep with Config.PressureIterations red-black Gauss-Seidel sweeps over-relaxed by 1.4. A red-black sweep updates each colour from the other only, so its result does not depend on the order the GPU visits cells in, and both paths solve the same discrete equations. They are not guaranteed to be bit-identical: GPU compilers may fuse multiply-adds and WGSL allows division and square roots a few ULP off, and the differences grow as the gas moves. After 30 steps of a buoyant SourceMask plume with vorticity and source jitter in open air, and of a closed-box fire fed over two substeps, every grid differs from the CPU's by at most 3e-6 of its peak per voxel on Apple and AMD GPUs, and not at all on the software renderer.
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

	simLayout   *gpu.BindGroupLayout
	packLayout  *gpu.BindGroupLayout
	pipeClear   *gpu.ComputePipeline
	pipeAdvVel  *gpu.ComputePipeline
	pipeInjScal *gpu.ComputePipeline
	pipeInjVel  *gpu.ComputePipeline
	pipeDiv     *gpu.ComputePipeline
	pipeRBRed   *gpu.ComputePipeline
	pipeRBBlack *gpu.ComputePipeline
	pipeProj    *gpu.ComputePipeline
	pipeAdvScal *gpu.ComputePipeline
	pipeCommit  *gpu.ComputePipeline
	pipePack    *gpu.ComputePipeline
	pipeWrite   *gpu.ComputePipeline
	pipeRead    *gpu.ComputePipeline
	// pipeVort* are compiled only when Config.Vorticity > 0.
	pipeVortCurl  *gpu.ComputePipeline
	pipeVortForce *gpu.ComputePipeline
	pipeVortApply *gpu.ComputePipeline
	writeLayout   *gpu.BindGroupLayout
	readLayout    *gpu.BindGroupLayout

	paramsBuf *gpu.Buffer
	// substepBuf holds one jitter seed slot per substep, bound with a dynamic offset.
	substepBuf *gpu.Buffer
	// velA holds the MAC face velocities between substeps (X faces, then Y, then Z); velB is the substep's working copy.
	velA       *gpu.Buffer
	velB       *gpu.Buffer
	scalarA    *gpu.Buffer
	scalarB    *gpu.Buffer
	divBuf     *gpu.Buffer
	pressBuf   *gpu.Buffer
	sourcesBuf *gpu.Buffer
	packBuf    *gpu.Buffer
	// maskBuf holds maskCap sanitized SourceMask grids back to back; maskShadow is the last upload.
	maskBuf    *gpu.Buffer
	maskCap    int
	maskShadow []byte
	// retired keeps buffers and bind groups replaced by a larger mask buffer alive until Close, because encoders recorded before the growth may still reference them.
	retired []interface{ Close() error }

	// uniformAlign is the dynamic uniform offset stride; writeFieldBuf holds one GridField index and write operation per slot.
	uniformAlign  uint32
	writeFieldBuf *gpu.Buffer
	// stageBuf and writeGroup are allocated by the first WriteGrid.
	stageBuf   *gpu.Buffer
	writeGroup *gpu.BindGroup
	// faceStageBuf is allocated by the first WriteFaceVelocity.
	faceStageBuf *gpu.Buffer
	// readBuf holds the scalar grids ReadGridFields unpacks from scalarA, one after another; it and readGroup are allocated by the first call that needs them.
	readBuf   *gpu.Buffer
	readGroup *gpu.BindGroup

	simGroup  *gpu.BindGroup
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
			{Binding: 8, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 9, Visibility: gpu.StageCompute, Type: gpu.BindingUniform, HasDynamicOffset: true},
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
	if g.readLayout, err = dev.CreateBindGroupLayoutDesc(cx, domainReadLayoutDesc(g.label)); err != nil {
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
		{&g.pipeAdvVel, "advect_vel", gpuDomainSimBindingsWGSL + "\n" + gpuDomainAdvectVelWGSL, g.simLayout},
		{&g.pipeInjScal, "inject_scalars", gpuDomainSimBindingsWGSL + "\n" + gpuDomainInjectScalarsWGSL, g.simLayout},
		{&g.pipeInjVel, "inject_vel_buoyancy", gpuDomainSimBindingsWGSL + "\n" + gpuDomainInjectVelWGSL, g.simLayout},
		{&g.pipeDiv, "divergence_pass", gpuDomainSimBindingsWGSL + "\n" + gpuDomainDivergenceWGSL, g.simLayout},
		{&g.pipeRBRed, "rbgs_red", gpuDomainSimBindingsWGSL + "\n" + gpuDomainRBGSWGSL, g.simLayout},
		{&g.pipeRBBlack, "rbgs_black", gpuDomainSimBindingsWGSL + "\n" + gpuDomainRBGSWGSL, g.simLayout},
		{&g.pipeProj, "project_velocity", gpuDomainSimBindingsWGSL + "\n" + gpuDomainProjectWGSL, g.simLayout},
		{&g.pipeAdvScal, "advect_scalars", gpuDomainSimBindingsWGSL + "\n" + gpuDomainAdvectScalarsWGSL, g.simLayout},
		{&g.pipeCommit, "commit_state", gpuDomainSimBindingsWGSL + "\n" + gpuDomainCommitWGSL, g.simLayout},
		{&g.pipePack, "pack_volume", gpuDomainPackBindingsWGSL + "\n" + gpuDomainPackVolumeWGSL, g.packLayout},
		{&g.pipeWrite, "write_grid", gpuDomainWriteGridWGSL, g.writeLayout},
		{&g.pipeRead, "read_scalar", gpuDomainReadScalarWGSL, g.readLayout},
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
	faces := uint64(g.faceCount())
	if g.velA, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " velA",
		Size:  faces * 4,
		Usage: gpu.UsageStorage | gpu.UsageCopySrc | gpu.UsageCopyDst,
	}); err != nil {
		return err
	}
	if g.velB, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " velB",
		Size:  faces * 4,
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
	if g.pressBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " pressure",
		Size:  n * 4,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	if g.writeFieldBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " write fields",
		Size:  uint64(gridFieldCount*gridWriteOps) * uint64(g.uniformAlign),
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
	if err := g.createSimGroup(); err != nil {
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

func (g *GPUDomain) createSimGroup() error {
	var err error
	g.simGroup, err = g.dev.CreateBindGroupDesc(g.cx, gpu.BindGroupDesc{
		Label:  g.label + " simGroup",
		Layout: g.simLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: g.paramsBuf, Size: gpuFluidParamsSize},
			{Binding: 1, Buffer: g.sourcesBuf, Size: gpuFluidMaxSources * gpuFluidSourceSize},
			{Binding: 2, Buffer: g.velA},
			{Binding: 3, Buffer: g.velB},
			{Binding: 4, Buffer: g.scalarA},
			{Binding: 5, Buffer: g.scalarB},
			{Binding: 6, Buffer: g.divBuf},
			{Binding: 7, Buffer: g.pressBuf},
			{Binding: 8, Buffer: g.maskBuf},
			{Binding: 9, Buffer: g.substepBuf, Size: gpuFluidSubstepSize},
		},
	})
	return err
}

// uploadMasks writes the sanitized SourceMask grids into maskBuf, growing it (and rebuilding the sim bind group) when more masks arrive than it holds, and skips the upload when the grids match the previous Step's.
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
		g.retired = append(g.retired, g.simGroup, g.maskBuf)
		g.maskBuf, g.maskCap, g.maskShadow = buf, len(masks), nil
		if err := g.createSimGroup(); err != nil {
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
	fx, fy, fz := g.faceDispatchDims()
	cx, cy, cz := g.dispatchDims()
	pass := enc.BeginComputePass()
	var err error
	pass.SetPipeline(g.pipeClear)
	pass.SetBindGroup(0, g.simGroup, 0)
	err = pass.Dispatch(fx, fy, fz)
	if err == nil {
		pass.SetPipeline(g.pipePack)
		pass.SetBindGroup(0, g.packGroup)
		err = pass.Dispatch(cx, cy, cz)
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

	type dispatch struct {
		pipe    *gpu.ComputePipeline
		x, y, z uint32
	}
	cx, cy, cz := g.dispatchDims()
	fx, fy, fz := g.faceDispatchDims()
	rx := uint32(((g.nx+1)/2 + gpuFluidWG - 1) / gpuFluidWG)
	// One substep in fluid3d.Domain.Step's order; the last pass copies the result into velA and scalarA.
	var sub []dispatch
	sub = append(sub, dispatch{g.pipeAdvVel, fx, fy, fz})
	if nSrc > 0 {
		sub = append(sub, dispatch{g.pipeInjScal, cx, cy, cz})
	}
	sub = append(sub, dispatch{g.pipeInjVel, fx, fy, fz})
	if vortActive {
		sub = append(sub, dispatch{g.pipeVortCurl, cx, cy, cz}, dispatch{g.pipeVortForce, cx, cy, cz}, dispatch{g.pipeVortApply, fx, fy, fz})
	}
	sub = append(sub, dispatch{g.pipeDiv, cx, cy, cz})
	for range g.cfg.PressureIterations {
		sub = append(sub, dispatch{g.pipeRBRed, rx, cy, cz}, dispatch{g.pipeRBBlack, rx, cy, cz})
	}
	sub = append(sub, dispatch{g.pipeProj, fx, fy, fz}, dispatch{g.pipeAdvScal, cx, cy, cz}, dispatch{g.pipeCommit, fx, fy, fz})

	pass := enc.BeginComputePass()
	var err error
	for s := range g.cfg.Substeps {
		off := uint32(s) * g.uniformAlign
		for _, d := range sub {
			pass.SetPipeline(d.pipe)
			pass.SetBindGroup(0, g.simGroup, off)
			if err = pass.Dispatch(d.x, d.y, d.z); err != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}

	if err == nil {
		pass.SetPipeline(g.pipePack)
		pass.SetBindGroup(0, g.packGroup)
		err = pass.Dispatch(cx, cy, cz)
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

// faceCount returns the number of MAC faces in velA: (NX+1)*NY*NZ X faces, NX*(NY+1)*NZ Y faces and NX*NY*(NZ+1) Z faces.
func (g *GPUDomain) faceCount() int {
	return (g.nx+1)*g.ny*g.nz + g.nx*(g.ny+1)*g.nz + g.nx*g.ny*(g.nz+1)
}

// faceDispatchDims covers (NX+1, NY+1, NZ+1) invocations, one per face index of every axis.
func (g *GPUDomain) faceDispatchDims() (uint32, uint32, uint32) {
	return uint32((g.nx + gpuFluidWG) / gpuFluidWG),
		uint32((g.ny + gpuFluidWG) / gpuFluidWG),
		uint32((g.nz + gpuFluidWG) / gpuFluidWG)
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
	dt := g.subDt
	putF32LE(b[28:], dt)

	// Every constant below is rounded to float32 the way fluid3d.Domain rounds it, so the kernels start from the CPU's values.
	dx := g.cfg.Size[0] / float32(g.nx)
	dy := g.cfg.Size[1] / float32(g.ny)
	dz := g.cfg.Size[2] / float32(g.nz)
	invDx, invDy, invDz := 1/dx, 1/dy, 1/dz
	putF32LE(b[32:], invDx)
	putF32LE(b[36:], invDy)
	putF32LE(b[40:], invDz)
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
		cellH := min(dx, dy, dz)
		putF32LE(b[112:], float32(float32(float32(v*10.0)*cellH)*dt))
		putF32LE(b[116:], float32(float32(v*3.0)*dt))
	}

	uLen := (g.nx + 1) * g.ny * g.nz
	vLen := g.nx * (g.ny + 1) * g.nz
	binary.LittleEndian.PutUint32(b[128:], uint32(uLen))
	binary.LittleEndian.PutUint32(b[132:], uint32(uLen+vLen))
	binary.LittleEndian.PutUint32(b[136:], uint32(g.faceCount()))

	putF32LE(b[144:], float32(dt*invDx))
	putF32LE(b[148:], float32(dt*invDy))
	putF32LE(b[152:], float32(dt*invDz))
	putF32LE(b[156:], pressureSOROmega)

	heatRate := float32(60.0 * dt)
	velRate := float32(10.0 * dt)
	putF32LE(b[160:], heatRate/(1+heatRate))
	putF32LE(b[164:], velRate/(1+velRate))
	putF32LE(b[168:], float32(g.cfg.Buoyancy*float32(0.5*dt)))
	putF32LE(b[172:], float32(g.cfg.HeatBuoyancy*float32(0.5*dt)))

	putF32LE(b[176:], 1/(1+float32(g.cfg.Dissipation*dt)))
	putF32LE(b[180:], 1/(1+float32(g.cfg.Cooling*dt)))
	if g.cfg.FireEnabled() {
		maxBurn := float32(g.cfg.ReactionSpeed * dt)
		putF32LE(b[184:], maxBurn)
		putF32LE(b[188:], 1/maxBurn)
	}

	putF32LE(b[192:], float32(invDx*invDx))
	putF32LE(b[196:], float32(invDy*invDy))
	putF32LE(b[200:], float32(invDz*invDz))

	putF32LE(b[208:], 1/float32(g.nx))
	putF32LE(b[212:], 1/float32(g.ny))
	putF32LE(b[216:], 1/float32(g.nz))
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
	for _, bg := range []**gpu.BindGroup{&g.readGroup, &g.writeGroup, &g.packGroup, &g.simGroup} {
		if *bg != nil {
			_ = (*bg).Close()
			*bg = nil
		}
	}
	for _, b := range []**gpu.Buffer{
		&g.substepBuf, &g.maskBuf, &g.readBuf, &g.faceStageBuf, &g.stageBuf, &g.writeFieldBuf, &g.packBuf, &g.sourcesBuf, &g.pressBuf, &g.divBuf,
		&g.scalarB, &g.scalarA, &g.velB, &g.velA, &g.paramsBuf,
	} {
		if *b != nil {
			_ = (*b).Close()
			*b = nil
		}
	}
	for _, p := range []**gpu.ComputePipeline{
		&g.pipeVortApply, &g.pipeVortForce, &g.pipeVortCurl, &g.pipeRead, &g.pipeWrite, &g.pipePack, &g.pipeCommit, &g.pipeAdvScal, &g.pipeProj,
		&g.pipeRBBlack, &g.pipeRBRed, &g.pipeDiv, &g.pipeInjVel, &g.pipeInjScal, &g.pipeAdvVel, &g.pipeClear,
	} {
		if *p != nil {
			_ = (*p).Close()
			*p = nil
		}
	}
	for _, l := range []**gpu.BindGroupLayout{&g.readLayout, &g.writeLayout, &g.packLayout, &g.simLayout} {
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
		if src.NoJitter {
			binary.LittleEndian.PutUint32(rec[108:], 1)
		}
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
