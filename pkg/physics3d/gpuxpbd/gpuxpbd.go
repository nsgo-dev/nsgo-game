package gpuxpbd

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// VertexStride is the byte stride of each vertex written to VertexBuffer:
	// two vec4<f32> values (pos.xyz, u) and (normal.xyz, v).
	VertexStride = 32

	// MaxSphereColliders is the maximum number of analytic sphere colliders evaluated per step.
	MaxSphereColliders = 16
	// MaxPlaneColliders is the maximum number of analytic plane colliders evaluated per step.
	MaxPlaneColliders = 8

	workgroupSize          = 64
	defaultMaxWorkgroupDim = 65535

	particleStride    = 64
	distStride        = 32
	bendStride        = 32
	simParamsSize     = 64
	batchParamsSize   = 16
	colliderDataBytes = (MaxSphereColliders*2 + MaxPlaneColliders*2) * 16
	driveStride       = 16
)

// ErrInvalidConfig is returned when NewGPUSoftSim receives invalid inputs.
var ErrInvalidConfig = errors.New("gpuxpbd: invalid configuration")

// SphereCollider is an analytic sphere collider evaluated on both GPU and CPU paths.
type SphereCollider struct {
	Center   physics3d.Vec3
	Radius   float32
	Friction float32
}

// PlaneCollider is an analytic half-space collider enforcing dot(Normal, p) >= Offset.
type PlaneCollider struct {
	Normal   physics3d.Vec3
	Offset   float32
	Friction float32
}

// Options configures NewGPUSoftSim.
type Options struct {
	// Label names GPU buffers and pipelines in capture tools.
	Label string
	// Triangles lists vertex index triples for smooth vertex normal recomputation.
	// Use ClothGrid.Triangles() for cloth meshes created by SoftWorld.AddCloth.
	Triangles [][3]int
	// UVs supplies optional per-particle texture coordinates packed into vertex output.
	UVs [][2]float32
	// SphereColliders lists initial analytic sphere colliders (capped at MaxSphereColliders).
	SphereColliders []SphereCollider
	// PlaneColliders lists initial analytic plane colliders (capped at MaxPlaneColliders).
	PlaneColliders []PlaneCollider
	// MeshColliders lists initial static triangle-mesh colliders, such as a character or a prop for cloth to drape over (see SetMeshColliders).
	MeshColliders []*physics3d.TriMeshCollider
}

// VertexBufferLayout returns the default gpu.VertexBufferLayout matching VertexBuffer:
// location 0 = float32x3 position (offset 0), location 1 = float32x3 unit normal (offset 16).
// Callers reading the optional UVs packed into pos_u.w (offset 12) and norm_v.w (offset 28)
// can instead bind gpu.VertexFloat32x4 at offsets 0 and 16 with Stride = VertexStride.
func VertexBufferLayout() gpu.VertexBufferLayout {
	return gpu.VertexBufferLayout{
		Stride:   VertexStride,
		StepMode: gpu.StepVertex,
		Attributes: []gpu.VertexAttribute{
			{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0},
			{Format: gpu.VertexFloat32x3, Offset: 16, Location: 1},
		},
	}
}

// GPUSoftSim simulates a physics3d.SoftWorld on the GPU using graph-colored
// WGSL compute passes, writing positions and smooth vertex normals directly
// into a renderable GPU vertex buffer with zero per-frame CPU readbacks.
// When dev is nil or dev.SupportsCompute() is false, it falls back seamlessly
// to a CPU physics3d.SoftWorld.
//
// Both paths solve particles with SoftWorld.Gravity, SoftWorld.Wind, SoftWorld.Damping and each particle's own Wind and Damping; distance and tether constraints; dihedral bending constraints; kinematic pins (SetPinnedPositions); analytic sphere and plane colliders; and static triangle-mesh colliders, all with Coulomb friction. On a small cloth the GPU path stays within 1 mm of a SoftWorld given the same inputs, and within 1 cm over a mesh (see the parity tests), the gap being float32 against float64 arithmetic and, for meshes, the order in which a particle meets several triangles.
//
// The rest of SoftWorld is CPU-only, and GPUSoftSim ignores it on both paths: tetrahedral Volumes, closed-mesh Pressures, ShapeMatchings, tearing (DistanceConstraint.BreakStretch and MaxForce), Anchors (SetPinnedPositions moves pinned particles instead), Attachments, SoftWorld.World bodies and heightfields, AeroSurfaces, SelfContact, SweptSelfContact and ContactTriangles, forces from Particle.ApplyForce, particle Restitution and Layer/Mask filtering, and TriMeshCollider restitution, surface velocities and layers.
type GPUSoftSim struct {
	cx    *core.Scope
	dev   *gpu.Device
	label string

	gpuActive           bool
	maxWorkgroupsPerDim uint32
	nParticles          int
	nDist               int
	nBend               int
	nTris               int
	substeps            int
	iterations          int
	gravity             physics3d.Vec3
	wind                physics3d.Vec3
	damping             float32

	triangles [][3]int
	uvs       [][2]float32
	spheres   []SphereCollider
	planes    []PlaneCollider

	// pinned marks the particles fixed at creation, the only ones SetPinnedPositions moves.
	pinned []bool
	// particleWind and particleDamp mirror each particle's own Wind and Damping as uploaded to driveBuf.
	particleWind []physics3d.Vec3
	particleDamp []float32
	// driveActive makes predict read driveBuf; it switches on once any particle has its own wind or damping or a pin has moved.
	driveActive bool
	// meshes snapshots the mesh colliders, meshTris flattens them for the GPU, and maxRadius is the largest particle radius their grid is grown by.
	meshes    []meshSnapshot
	meshTris  []meshTriangle
	maxRadius float32

	// CPU fallback state (also holds initial vertex packing when !gpuActive).
	cpuWorld     *physics3d.SoftWorld
	cpuNormals   []physics3d.Vec3
	cpuVertBytes []byte
	// cpuPinAnchor maps a particle to the AnchorConstraint in cpuWorld that drives its kinematic pin, or -1.
	cpuPinAnchor []int

	// Shared vertex buffer (UsageStorage|UsageVertex|UsageCopySrc on GPU path;
	// UsageVertex|UsageCopyDst|UsageCopySrc on non-compute GPU fallback).
	vertexBuf *gpu.Buffer

	// GPU compute resources (allocated only when gpuActive).
	distBatches []physics3d.ConstraintColorBatch
	bendBatches []physics3d.ConstraintColorBatch

	simLayout        *gpu.BindGroupLayout
	constraintLayout *gpu.BindGroupLayout
	meshLayout       *gpu.BindGroupLayout
	batchLayout      *gpu.BindGroupLayout
	meshColLayout    *gpu.BindGroupLayout
	pipePredict      *gpu.ComputePipeline
	pipeZero         *gpu.ComputePipeline
	pipeDist         *gpu.ComputePipeline
	pipeBend         *gpu.ComputePipeline
	pipeCollide      *gpu.ComputePipeline
	pipeVel          *gpu.ComputePipeline
	pipeFaceN        *gpu.ComputePipeline
	pipePack         *gpu.ComputePipeline

	simParamsBuf *gpu.Buffer
	colliderBuf  *gpu.Buffer
	particleBuf  *gpu.Buffer
	distBuf      *gpu.Buffer
	distLamBuf   *gpu.Buffer
	bendBuf      *gpu.Buffer
	bendLamBuf   *gpu.Buffer
	triBuf       *gpu.Buffer
	faceNormBuf  *gpu.Buffer
	vertOffBuf   *gpu.Buffer
	vertTriBuf   *gpu.Buffer
	batchBuf     *gpu.Buffer
	driveBuf     *gpu.Buffer

	meshGridBuf    *gpu.Buffer
	meshTriBuf     *gpu.Buffer
	meshCellOffBuf *gpu.Buffer
	meshCellTriBuf *gpu.Buffer
	// retiredBufs and retiredGroups hold mesh collider resources outgrown by SetMeshColliders; work already submitted may still read them, so they are closed with s.
	retiredBufs   []*gpu.Buffer
	retiredGroups []*gpu.BindGroup

	simGroup        *gpu.BindGroup
	constraintGroup *gpu.BindGroup
	meshGroup       *gpu.BindGroup
	meshColGroup    *gpu.BindGroup
	distBatchGroups []*gpu.BindGroup
	bendBatchGroups []*gpu.BindGroup

	closed bool
}

func simLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " sim layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		},
	}
}

func meshColliderLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " mesh collider layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		},
	}
}

func constraintLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " constraint layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		},
	}
}

func meshLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " mesh layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
		},
	}
}

func batchLayoutDesc(label string) gpu.BindGroupLayoutDesc {
	return gpu.BindGroupLayoutDesc{
		Label: label + " batch layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
		},
	}
}

// NewGPUSoftSim creates a GPUSoftSim initialized from sw. When dev is non-nil
// and dev.SupportsCompute() is true, simulation runs in WGSL compute shaders;
// otherwise NewGPUSoftSim falls back cleanly to CPU simulation.
// Both GPU and CPU fallback paths solve the subset of sw listed on GPUSoftSim
// and omit the rest for consistent behavior. Constraints already Broken in sw
// stay inactive on both paths.
func NewGPUSoftSim(cx *core.Scope, dev *gpu.Device, sw *physics3d.SoftWorld, opts Options) (*GPUSoftSim, error) {
	if sw == nil || len(sw.Particles) == 0 {
		return nil, fmt.Errorf("%w: SoftWorld must contain at least one particle", ErrInvalidConfig)
	}
	label := opts.Label
	if label == "" {
		label = "physics3d.gpuxpbd"
	}
	substeps := sw.Substeps
	if substeps <= 0 {
		substeps = physics3d.DefaultSoftSubsteps
	}
	iters := sw.Iterations
	if iters <= 0 {
		iters = physics3d.DefaultSoftIterations
	}

	n := len(sw.Particles)
	tris := filterValidTriangles(n, opts.Triangles)
	uvs := make([][2]float32, n)
	for i := 0; i < min(len(opts.UVs), n); i++ {
		uvs[i] = opts.UVs[i]
	}

	s := &GPUSoftSim{
		cx:                  cx,
		dev:                 dev,
		label:               label,
		maxWorkgroupsPerDim: defaultMaxWorkgroupDim,
		nParticles:          n,
		substeps:            substeps,
		iterations:          iters,
		gravity:             sw.Gravity,
		wind:                sw.Wind,
		damping:             sw.Damping,
		triangles:           tris,
		nTris:               len(tris),
		uvs:                 uvs,
	}
	s.setCollidersInternal(opts.SphereColliders, opts.PlaneColliders)
	s.initParticleState(sw)
	s.setMeshes(opts.MeshColliders)

	if dev != nil && dev.SupportsCompute() {
		if lim := dev.Limits().MaxComputeWorkgroupsPerDim; lim > 0 {
			s.maxWorkgroupsPerDim = lim
		}
		s.gpuActive = true
		if err := s.initGPU(sw); err != nil {
			_ = s.Close()
			return nil, err
		}
		return s, nil
	}

	// Automatic CPU fallback when dev is nil or lacks compute shader support.
	s.cpuWorld = cloneSoftWorldForCPU(sw, substeps, iters)
	s.setCPUMeshWorld()
	s.cpuNormals = make([]physics3d.Vec3, n)
	s.cpuVertBytes = make([]byte, n*VertexStride)
	s.packCPUVertices()
	if dev != nil {
		vb, err := dev.CreateBuffer(cx, gpu.BufferDesc{
			Label: label + " vertices (cpu fallback)",
			Usage: gpu.UsageVertex | gpu.UsageCopyDst | gpu.UsageCopySrc,
			Data:  s.cpuVertBytes,
		})
		if err != nil {
			return nil, err
		}
		s.vertexBuf = vb
	}
	return s, nil
}

// UsesGPU reports whether s runs on GPU compute shaders (true) or CPU fallback (false).
func (s *GPUSoftSim) UsesGPU() bool { return s != nil && s.gpuActive }

// ParticleCount returns the number of simulated particles.
func (s *GPUSoftSim) ParticleCount() int {
	if s == nil {
		return 0
	}
	return s.nParticles
}

// VertexBuffer returns the GPU vertex buffer updated directly by compute passes
// (or uploaded on CPU fallback when a non-compute gpu.Device was provided).
// Returns nil when created with dev == nil or after Close.
func (s *GPUSoftSim) VertexBuffer() *gpu.Buffer {
	if s == nil || s.closed {
		return nil
	}
	return s.vertexBuf
}

// CPUWorld returns the fallback CPU SoftWorld when UsesGPU() is false, or nil on the GPU path.
func (s *GPUSoftSim) CPUWorld() *physics3d.SoftWorld {
	if s == nil || s.gpuActive {
		return nil
	}
	return s.cpuWorld
}

// CPUVertices returns the packed CPU vertex byte slice (VertexStride bytes per
// particle) when UsesGPU() is false, or nil on the GPU path.
func (s *GPUSoftSim) CPUVertices() []byte {
	if s == nil || s.gpuActive {
		return nil
	}
	return s.cpuVertBytes
}

// SetGravity updates the constant gravity acceleration.
func (s *GPUSoftSim) SetGravity(g physics3d.Vec3) {
	if s == nil {
		return
	}
	s.gravity = g
	if s.cpuWorld != nil {
		s.cpuWorld.Gravity = g
	}
}

// SetWind updates the constant wind acceleration.
func (s *GPUSoftSim) SetWind(w physics3d.Vec3) {
	if s == nil {
		return
	}
	s.wind = w
	if s.cpuWorld != nil {
		s.cpuWorld.Wind = w
	}
}

// SetSphereColliders replaces the active analytic sphere colliders (up to MaxSphereColliders).
func (s *GPUSoftSim) SetSphereColliders(spheres []SphereCollider) {
	if s == nil {
		return
	}
	s.setCollidersInternal(spheres, s.planes)
	if s.gpuActive && !s.closed && s.colliderBuf != nil {
		s.dev.WriteBuffer(s.colliderBuf, 0, s.encodeColliders())
	}
}

// SetPlaneColliders replaces the active analytic plane colliders (up to MaxPlaneColliders).
func (s *GPUSoftSim) SetPlaneColliders(planes []PlaneCollider) {
	if s == nil {
		return
	}
	s.setCollidersInternal(s.spheres, planes)
	if s.gpuActive && !s.closed && s.colliderBuf != nil {
		s.dev.WriteBuffer(s.colliderBuf, 0, s.encodeColliders())
	}
}

func (s *GPUSoftSim) setCollidersInternal(spheres []SphereCollider, planes []PlaneCollider) {
	if len(spheres) > MaxSphereColliders {
		spheres = spheres[:MaxSphereColliders]
	}
	if len(planes) > MaxPlaneColliders {
		planes = planes[:MaxPlaneColliders]
	}
	s.spheres = append(s.spheres[:0], spheres...)
	s.planes = append(s.planes[:0], planes...)
	for i := range s.planes {
		n := s.planes[i].Normal.Norm()
		if n.LenSq() == 0 {
			n = physics3d.Vec3{Y: 1}
		}
		s.planes[i].Normal = n
	}
}

func (s *GPUSoftSim) initGPU(sw *physics3d.SoftWorld) error {
	dev, cx := s.dev, s.cx
	var err error

	distCol := physics3d.ColorDistanceConstraintsSkipPinned(sw.Particles, sw.Distances)
	bendCol := physics3d.ColorBendingConstraintsSkipPinned(sw.Particles, sw.Bendings)
	s.distBatches = distCol.Batches
	s.bendBatches = bendCol.Batches
	s.nDist = len(distCol.Order)
	s.nBend = len(bendCol.Order)

	if s.simLayout, err = dev.CreateBindGroupLayoutDesc(cx, simLayoutDesc(s.label)); err != nil {
		return err
	}
	if s.constraintLayout, err = dev.CreateBindGroupLayoutDesc(cx, constraintLayoutDesc(s.label)); err != nil {
		return err
	}
	if s.meshLayout, err = dev.CreateBindGroupLayoutDesc(cx, meshLayoutDesc(s.label)); err != nil {
		return err
	}
	if s.batchLayout, err = dev.CreateBindGroupLayoutDesc(cx, batchLayoutDesc(s.label)); err != nil {
		return err
	}
	if s.meshColLayout, err = dev.CreateBindGroupLayoutDesc(cx, meshColliderLayoutDesc(s.label)); err != nil {
		return err
	}

	type pipeSpec struct {
		dst     **gpu.ComputePipeline
		entry   string
		src     string
		layouts []*gpu.BindGroupLayout
	}
	specs := []pipeSpec{
		{&s.pipePredict, "predict", xpbdSimBindingsWGSL + "\n" + xpbdPredictWGSL, []*gpu.BindGroupLayout{s.simLayout}},
		{&s.pipeZero, "zero_lambda", xpbdConstraintBindingsWGSL + "\n" + xpbdZeroLambdaWGSL, []*gpu.BindGroupLayout{s.constraintLayout}},
		{&s.pipeDist, "solve_distance", xpbdConstraintBindingsWGSL + "\n" + xpbdSolveDistWGSL, []*gpu.BindGroupLayout{s.constraintLayout, s.batchLayout}},
		{&s.pipeBend, "solve_bending", xpbdConstraintBindingsWGSL + "\n" + xpbdSolveBendWGSL, []*gpu.BindGroupLayout{s.constraintLayout, s.batchLayout}},
		{&s.pipeCollide, "collide", xpbdSimBindingsWGSL + xpbdMeshColliderBindingsWGSL + "\n" + xpbdCollideWGSL, []*gpu.BindGroupLayout{s.simLayout, s.meshColLayout}},
		{&s.pipeVel, "update_vel", xpbdSimBindingsWGSL + "\n" + xpbdUpdateVelWGSL, []*gpu.BindGroupLayout{s.simLayout}},
		{&s.pipeFaceN, "face_normals_pass", xpbdMeshBindingsWGSL + "\n" + xpbdFaceNormalsWGSL, []*gpu.BindGroupLayout{s.meshLayout}},
		{&s.pipePack, "pack_vertices", xpbdMeshBindingsWGSL + "\n" + xpbdPackVerticesWGSL, []*gpu.BindGroupLayout{s.meshLayout}},
	}
	for _, sp := range specs {
		mod, err := gpu.CompileWGSL(sp.src)
		if err != nil {
			return fmt.Errorf("gpuxpbd: compile shader %s: %w", sp.entry, err)
		}
		if *sp.dst, err = dev.CreateComputePipeline(cx, gpu.ComputePipelineDesc{
			Label:   s.label + " " + sp.entry,
			Compute: gpu.ShaderStage{Module: mod, EntryPoint: sp.entry},
			Layouts: sp.layouts,
		}); err != nil {
			return err
		}
	}

	if s.simParamsBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " sim params",
		Size:  simParamsSize,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	}); err != nil {
		return err
	}
	if s.colliderBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " colliders",
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Data:  s.encodeColliders(),
	}); err != nil {
		return err
	}
	if s.particleBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " particles",
		Usage: gpu.UsageStorage | gpu.UsageCopyDst | gpu.UsageCopySrc,
		Data:  s.encodeParticles(sw),
	}); err != nil {
		return err
	}
	if s.driveBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " drive",
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
		Data:  s.encodeDrive(),
	}); err != nil {
		return err
	}
	if err = s.uploadMeshColliders(); err != nil {
		return err
	}

	distData := encodeDistances(sw.Distances, distCol.Order)
	if s.distBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " distances",
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
		Data:  distData,
	}); err != nil {
		return err
	}
	if s.distLamBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " dist lambda",
		Size:  uint64(max(s.nDist, 1)) * 4,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}

	bendData := encodeBendings(sw.Bendings, bendCol.Order)
	if s.bendBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " bendings",
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
		Data:  bendData,
	}); err != nil {
		return err
	}
	if s.bendLamBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " bend lambda",
		Size:  uint64(max(s.nBend, 1)) * 4,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}

	// Build initial packed vertices so VertexBuffer is valid before the first Step.
	initNormals := sw.ComputeVertexNormals(s.triangles, nil)
	initVerts := make([]byte, s.nParticles*VertexStride)
	for i := range s.nParticles {
		writeVertex(initVerts[i*VertexStride:], sw.Particles[i].Pos, s.uvs[i][0], initNormals[i], s.uvs[i][1])
	}
	if s.vertexBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " vertices",
		Usage: gpu.UsageStorage | gpu.UsageVertex | gpu.UsageCopySrc | gpu.UsageCopyDst,
		Data:  initVerts,
	}); err != nil {
		return err
	}

	triBytes, vertOffBytes, vertTriBytes := encodeTopology(s.nParticles, s.triangles)
	if s.triBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " triangles",
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
		Data:  triBytes,
	}); err != nil {
		return err
	}
	if s.faceNormBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " face normals",
		Size:  uint64(max(s.nTris, 1)) * 16,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	if s.vertOffBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " vert offsets",
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
		Data:  vertOffBytes,
	}); err != nil {
		return err
	}
	if s.vertTriBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: s.label + " vert tris",
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
		Data:  vertTriBytes,
	}); err != nil {
		return err
	}

	if s.simGroup, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  s.label + " sim group",
		Layout: s.simLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: s.simParamsBuf, Size: simParamsSize},
			{Binding: 1, Buffer: s.particleBuf},
			{Binding: 2, Buffer: s.colliderBuf, Size: colliderDataBytes},
			{Binding: 3, Buffer: s.driveBuf},
		},
	}); err != nil {
		return err
	}
	if s.constraintGroup, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  s.label + " constraint group",
		Layout: s.constraintLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: s.simParamsBuf, Size: simParamsSize},
			{Binding: 1, Buffer: s.particleBuf},
			{Binding: 2, Buffer: s.distBuf},
			{Binding: 3, Buffer: s.distLamBuf},
			{Binding: 4, Buffer: s.bendBuf},
			{Binding: 5, Buffer: s.bendLamBuf},
		},
	}); err != nil {
		return err
	}
	if s.meshGroup, err = dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  s.label + " mesh group",
		Layout: s.meshLayout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: s.simParamsBuf, Size: simParamsSize},
			{Binding: 1, Buffer: s.particleBuf},
			{Binding: 2, Buffer: s.vertexBuf},
			{Binding: 3, Buffer: s.triBuf},
			{Binding: 4, Buffer: s.faceNormBuf},
			{Binding: 5, Buffer: s.vertOffBuf},
			{Binding: 6, Buffer: s.vertTriBuf},
		},
	}); err != nil {
		return err
	}

	// Pre-bake aligned uniform slices for every distance and bending color batch.
	totalBatches := len(s.distBatches) + len(s.bendBatches)
	if totalBatches > 0 {
		stride := uint64(batchParamsSize)
		if a := uint64(dev.Limits().MinUniformBufferAlignment); a > stride {
			stride = a
		}
		data := make([]byte, uint64(totalBatches)*stride)
		idx := 0
		for _, b := range s.distBatches {
			off := uint64(idx) * stride
			binary.LittleEndian.PutUint32(data[off:], uint32(b.Start))
			binary.LittleEndian.PutUint32(data[off+4:], uint32(b.End-b.Start))
			idx++
		}
		for _, b := range s.bendBatches {
			off := uint64(idx) * stride
			binary.LittleEndian.PutUint32(data[off:], uint32(b.Start))
			binary.LittleEndian.PutUint32(data[off+4:], uint32(b.End-b.Start))
			idx++
		}
		if s.batchBuf, err = dev.CreateBuffer(cx, gpu.BufferDesc{
			Label: s.label + " batches",
			Usage: gpu.UsageUniform | gpu.UsageCopyDst,
			Data:  data,
		}); err != nil {
			return err
		}
		s.distBatchGroups = make([]*gpu.BindGroup, len(s.distBatches))
		for i := range s.distBatches {
			bg, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
				Label:  s.label + " dist batch",
				Layout: s.batchLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: s.batchBuf, Offset: uint64(i) * stride, Size: batchParamsSize},
				},
			})
			if err != nil {
				return err
			}
			s.distBatchGroups[i] = bg
		}
		s.bendBatchGroups = make([]*gpu.BindGroup, len(s.bendBatches))
		for i := range s.bendBatches {
			slot := len(s.distBatches) + i
			bg, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
				Label:  s.label + " bend batch",
				Layout: s.batchLayout,
				Entries: []gpu.BindGroupEntry{
					{Binding: 0, Buffer: s.batchBuf, Offset: uint64(slot) * stride, Size: batchParamsSize},
				},
			})
			if err != nil {
				return err
			}
			s.bendBatchGroups[i] = bg
		}
	}
	return nil
}

// Step advances the simulation by dt. On compute-capable devices it records all
// XPBD substeps and vertex-normal packing into enc with zero CPU readbacks.
// On CPU fallback (when UsesGPU() is false), enc may be nil; Step advances the
// CPU SoftWorld, resolves analytic sphere/plane colliders with friction per
// substep, recomputes normals, and uploads the vertex buffer if a non-compute
// gpu.Device was provided.
func (s *GPUSoftSim) Step(enc *gpu.Encoder, dt time.Duration) error {
	if s == nil || s.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpuxpbd: simulation is closed"}
	}
	if dt <= 0 {
		return nil
	}
	if !s.gpuActive {
		s.stepCPU(dt)
		return nil
	}
	if enc == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "gpuxpbd: nil encoder on GPU compute path"}
	}
	pass := enc.BeginComputePass()
	err := s.Simulate(pass, dt)
	pass.End()
	return err
}

// Simulate records all GPU compute dispatches for one step of dt into pass.
// Returns gpu.ErrUnsupported when UsesGPU() is false (call Step instead for
// automatic CPU fallback).
func (s *GPUSoftSim) Simulate(pass *gpu.ComputePass, dt time.Duration) error {
	if s == nil || s.closed {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "gpuxpbd: simulation is closed"}
	}
	if !s.gpuActive {
		return gpu.Error{Code: gpu.ErrUnsupported, Message: "gpuxpbd: GPU compute not active on this device"}
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "gpuxpbd: nil compute pass"}
	}
	dtSec := dt.Seconds()
	if math.IsNaN(dtSec) || math.IsInf(dtSec, 0) || dtSec <= 0 {
		return nil
	}

	h := float32(dtSec / float64(s.substeps))
	invH := float32(1.0 / float64(h))
	invHSq := invH * invH
	dampFactor := float32(1.0)
	if s.damping > 0 {
		dampFactor = float32(1.0 / (1.0 + float64(s.damping)*float64(h)))
	}
	s.dev.WriteBuffer(s.simParamsBuf, 0, s.encodeSimParams(h, dampFactor, invH, invHSq))

	pWX, pWY := dispatch1DShape(s.nParticles, s.maxWorkgroupsPerDim)
	lamCount := max(s.nDist, s.nBend)
	lamWX, lamWY := dispatch1DShape(lamCount, s.maxWorkgroupsPerDim)
	hasColliders := len(s.spheres) > 0 || len(s.planes) > 0 || len(s.meshTris) > 0

	for range s.substeps {
		pass.SetPipeline(s.pipePredict)
		pass.SetBindGroup(0, s.simGroup)
		if err := pass.Dispatch(pWX, pWY, 1); err != nil {
			return err
		}

		if lamCount > 0 {
			pass.SetPipeline(s.pipeZero)
			pass.SetBindGroup(0, s.constraintGroup)
			if err := pass.Dispatch(lamWX, lamWY, 1); err != nil {
				return err
			}
		}

		for iter := range s.iterations {
			if len(s.distBatches) > 0 {
				pass.SetPipeline(s.pipeDist)
				pass.SetBindGroup(0, s.constraintGroup)
				for bIdx := range s.distBatches {
					bi := bIdx
					if iter&1 == 1 {
						bi = len(s.distBatches) - 1 - bIdx
					}
					cnt := s.distBatches[bi].End - s.distBatches[bi].Start
					wx, wy := dispatch1DShape(cnt, s.maxWorkgroupsPerDim)
					pass.SetBindGroup(1, s.distBatchGroups[bi])
					if err := pass.Dispatch(wx, wy, 1); err != nil {
						return err
					}
				}
			}
			if len(s.bendBatches) > 0 {
				pass.SetPipeline(s.pipeBend)
				pass.SetBindGroup(0, s.constraintGroup)
				for bi, batch := range s.bendBatches {
					cnt := batch.End - batch.Start
					wx, wy := dispatch1DShape(cnt, s.maxWorkgroupsPerDim)
					pass.SetBindGroup(1, s.bendBatchGroups[bi])
					if err := pass.Dispatch(wx, wy, 1); err != nil {
						return err
					}
				}
			}
			if hasColliders {
				pass.SetPipeline(s.pipeCollide)
				pass.SetBindGroup(0, s.simGroup)
				pass.SetBindGroup(1, s.meshColGroup)
				if err := pass.Dispatch(pWX, pWY, 1); err != nil {
					return err
				}
			}
		}

		pass.SetPipeline(s.pipeVel)
		pass.SetBindGroup(0, s.simGroup)
		if err := pass.Dispatch(pWX, pWY, 1); err != nil {
			return err
		}
	}

	if s.nTris > 0 {
		tWX, tWY := dispatch1DShape(s.nTris, s.maxWorkgroupsPerDim)
		pass.SetPipeline(s.pipeFaceN)
		pass.SetBindGroup(0, s.meshGroup)
		if err := pass.Dispatch(tWX, tWY, 1); err != nil {
			return err
		}
	}
	pass.SetPipeline(s.pipePack)
	pass.SetBindGroup(0, s.meshGroup)
	return pass.Dispatch(pWX, pWY, 1)
}

func (s *GPUSoftSim) stepCPU(dt time.Duration) {
	if s.cpuWorld == nil {
		return
	}
	if len(s.spheres) == 0 && len(s.planes) == 0 {
		s.cpuWorld.Step(dt)
	} else {
		// Step one substep at a time so analytic sphere/plane colliders and
		// Coulomb friction run per substep, matching the GPU solver loop.
		savedSubsteps := s.cpuWorld.Substeps
		substeps := savedSubsteps
		if substeps <= 0 {
			substeps = s.substeps
		}
		if substeps <= 0 {
			substeps = 1
		}
		subDt := dt / time.Duration(substeps)
		if subDt <= 0 {
			subDt = 1
		}
		h := float32(subDt.Seconds())
		invH := float32(1.0 / float64(h))
		s.cpuWorld.Substeps = 1
		pins := s.cpuPinPaths()
		for k := range substeps {
			pins.substep(s.cpuWorld, k, substeps)
			s.cpuWorld.Step(subDt)
			s.resolveCPUAnalyticColliders(invH)
		}
		s.cpuWorld.Substeps = savedSubsteps
	}
	s.packCPUVertices()
	if s.vertexBuf != nil && s.dev != nil {
		s.dev.WriteBuffer(s.vertexBuf, 0, s.cpuVertBytes)
	}
}

func (s *GPUSoftSim) resolveCPUAnalyticColliders(invH float32) {
	for i := range s.cpuWorld.Particles {
		p := &s.cpuWorld.Particles[i]
		if p.IsPinned() {
			continue
		}
		pos := p.Pos
		prev := p.PrevPos
		rad := p.Radius
		if rad < 1e-4 {
			rad = 1e-4
		}
		pFric := p.Friction
		if pFric < 0 {
			pFric = 0
		}
		hit := false

		for _, sp := range s.spheres {
			delta := pos.Sub(sp.Center)
			dist := delta.Len()
			minD := sp.Radius + rad
			if dist < minD {
				n := physics3d.Vec3{Y: 1}
				if dist > 1e-6 {
					n = delta.Scale(1 / dist)
				}
				depth := minD - dist
				pos = pos.Add(n.Scale(depth))
				pos = applyCPUFriction(pos, prev, n, depth, pFric, sp.Friction)
				hit = true
			}
		}
		for _, pl := range s.planes {
			n := pl.Normal
			signedD := n.Dot(pos) - pl.Offset - rad
			if signedD < 0 {
				depth := -signedD
				pos = pos.Add(n.Scale(depth))
				pos = applyCPUFriction(pos, prev, n, depth, pFric, pl.Friction)
				hit = true
			}
		}
		if hit {
			p.Pos = pos
			p.Vel = pos.Sub(prev).Scale(invH)
		}
	}
}

func applyCPUFriction(pos, prev, n physics3d.Vec3, depth, pFric, colFric float32) physics3d.Vec3 {
	if colFric <= 0 || pFric <= 0 {
		return pos
	}
	mu := float32(math.Sqrt(float64(pFric) * float64(colFric)))
	if mu <= 0 {
		return pos
	}
	disp := pos.Sub(prev)
	tang := disp.Sub(n.Scale(disp.Dot(n)))
	tLen := tang.Len()
	if tLen <= 1e-6 {
		return pos
	}
	maxSlide := mu * depth
	if tLen <= maxSlide {
		return pos.Sub(tang)
	}
	return pos.Sub(tang.Scale(maxSlide / tLen))
}

func (s *GPUSoftSim) packCPUVertices() {
	s.cpuNormals = s.cpuWorld.ComputeVertexNormals(s.triangles, s.cpuNormals)
	for i := range s.nParticles {
		writeVertex(s.cpuVertBytes[i*VertexStride:], s.cpuWorld.Particles[i].Pos, s.uvs[i][0], s.cpuNormals[i], s.uvs[i][1])
	}
}

// Close releases all GPU resources created by s. Calling Close more than once
// or on a nil receiver is safe and returns nil.
func (s *GPUSoftSim) Close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	for _, bg := range s.distBatchGroups {
		if bg != nil {
			_ = bg.Close()
		}
	}
	for _, bg := range s.bendBatchGroups {
		if bg != nil {
			_ = bg.Close()
		}
	}
	s.distBatchGroups = nil
	s.bendBatchGroups = nil
	for _, bg := range s.retiredGroups {
		_ = bg.Close()
	}
	s.retiredGroups = nil
	for _, b := range s.retiredBufs {
		_ = b.Close()
	}
	s.retiredBufs = nil
	for _, bg := range []**gpu.BindGroup{&s.meshColGroup, &s.meshGroup, &s.constraintGroup, &s.simGroup} {
		if *bg != nil {
			_ = (*bg).Close()
			*bg = nil
		}
	}
	for _, b := range []**gpu.Buffer{
		&s.meshCellTriBuf, &s.meshCellOffBuf, &s.meshTriBuf, &s.meshGridBuf, &s.driveBuf,
		&s.batchBuf, &s.vertTriBuf, &s.vertOffBuf, &s.faceNormBuf, &s.triBuf,
		&s.vertexBuf, &s.bendLamBuf, &s.bendBuf, &s.distLamBuf, &s.distBuf,
		&s.particleBuf, &s.colliderBuf, &s.simParamsBuf,
	} {
		if *b != nil {
			_ = (*b).Close()
			*b = nil
		}
	}
	for _, p := range []**gpu.ComputePipeline{
		&s.pipePack, &s.pipeFaceN, &s.pipeVel, &s.pipeCollide,
		&s.pipeBend, &s.pipeDist, &s.pipeZero, &s.pipePredict,
	} {
		if *p != nil {
			_ = (*p).Close()
			*p = nil
		}
	}
	for _, l := range []**gpu.BindGroupLayout{&s.meshColLayout, &s.batchLayout, &s.meshLayout, &s.constraintLayout, &s.simLayout} {
		if *l != nil {
			_ = (*l).Close()
			*l = nil
		}
	}
	return nil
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
	groups := uint64(count+workgroupSize-1) / workgroupSize
	if groups <= uint64(maxDim) {
		return uint32(groups), 1
	}
	wx := uint64(maxDim)
	wy := (groups + wx - 1) / wx
	return uint32(wx), uint32(wy)
}

func (s *GPUSoftSim) encodeSimParams(h, dampFactor, invH, invHSq float32) []byte {
	b := make([]byte, simParamsSize)
	ext := s.gravity.Add(s.wind)
	putF32(b[0:], ext.X)
	putF32(b[4:], ext.Y)
	putF32(b[8:], ext.Z)
	putF32(b[12:], h)
	putF32(b[16:], dampFactor)
	putF32(b[20:], invH)
	putF32(b[24:], invHSq)
	putF32(b[28:], s.damping)
	binary.LittleEndian.PutUint32(b[32:], uint32(s.nParticles))
	binary.LittleEndian.PutUint32(b[36:], uint32(s.nDist))
	binary.LittleEndian.PutUint32(b[40:], uint32(s.nBend))
	binary.LittleEndian.PutUint32(b[44:], uint32(s.nTris))
	binary.LittleEndian.PutUint32(b[48:], uint32(len(s.spheres)))
	binary.LittleEndian.PutUint32(b[52:], uint32(len(s.planes)))
	if s.driveActive {
		binary.LittleEndian.PutUint32(b[56:], 1)
	}
	return b
}

func (s *GPUSoftSim) encodeColliders() []byte {
	b := make([]byte, colliderDataBytes)
	off := 0
	for i := range MaxSphereColliders {
		if i < len(s.spheres) {
			sp := s.spheres[i]
			putF32(b[off:], sp.Center.X)
			putF32(b[off+4:], sp.Center.Y)
			putF32(b[off+8:], sp.Center.Z)
			putF32(b[off+12:], sp.Radius)
		}
		off += 16
	}
	for i := range MaxSphereColliders {
		if i < len(s.spheres) {
			putF32(b[off:], s.spheres[i].Friction)
		}
		off += 16
	}
	for i := range MaxPlaneColliders {
		if i < len(s.planes) {
			pl := s.planes[i]
			putF32(b[off:], pl.Normal.X)
			putF32(b[off+4:], pl.Normal.Y)
			putF32(b[off+8:], pl.Normal.Z)
			putF32(b[off+12:], pl.Offset)
		}
		off += 16
	}
	for i := range MaxPlaneColliders {
		if i < len(s.planes) {
			putF32(b[off:], s.planes[i].Friction)
		}
		off += 16
	}
	return b
}

func (s *GPUSoftSim) encodeParticles(sw *physics3d.SoftWorld) []byte {
	b := make([]byte, s.nParticles*particleStride)
	for i := range s.nParticles {
		p := &sw.Particles[i]
		off := i * particleStride
		invM := p.InvMass
		if p.Pinned || invM < 0 {
			invM = 0
		}
		putF32(b[off+0:], p.Pos.X)
		putF32(b[off+4:], p.Pos.Y)
		putF32(b[off+8:], p.Pos.Z)
		putF32(b[off+12:], invM)

		putF32(b[off+16:], p.PrevPos.X)
		putF32(b[off+20:], p.PrevPos.Y)
		putF32(b[off+24:], p.PrevPos.Z)
		putF32(b[off+28:], p.Radius)

		putF32(b[off+32:], p.Vel.X)
		putF32(b[off+36:], p.Vel.Y)
		putF32(b[off+40:], p.Vel.Z)
		putF32(b[off+44:], s.uvs[i][0])

		putF32(b[off+48:], s.uvs[i][1])
		putF32(b[off+52:], p.Friction)
	}
	return b
}

func encodeDistances(constraints []physics3d.DistanceConstraint, order []int) []byte {
	if len(order) == 0 {
		return make([]byte, distStride)
	}
	b := make([]byte, len(order)*distStride)
	for i, ci := range order {
		c := &constraints[ci]
		off := i * distStride
		binary.LittleEndian.PutUint32(b[off+0:], uint32(c.A))
		binary.LittleEndian.PutUint32(b[off+4:], uint32(c.B))
		if c.MaxOnly {
			binary.LittleEndian.PutUint32(b[off+8:], 1)
		}
		putF32(b[off+16:], c.RestLength)
		putF32(b[off+20:], c.Compliance)
	}
	return b
}

func normalizeAnglePi(a float32) float32 {
	f := float64(a)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	r := math.Mod(f, 2*math.Pi)
	if r > math.Pi {
		r -= 2 * math.Pi
	} else if r <= -math.Pi {
		r += 2 * math.Pi
	}
	out := float32(r)
	if out <= -float32(math.Pi) {
		out = float32(math.Pi)
	}
	return out
}

func encodeBendings(constraints []physics3d.BendingConstraint, order []int) []byte {
	if len(order) == 0 {
		return make([]byte, bendStride)
	}
	b := make([]byte, len(order)*bendStride)
	for i, ci := range order {
		c := &constraints[ci]
		off := i * bendStride
		binary.LittleEndian.PutUint32(b[off+0:], uint32(c.A))
		binary.LittleEndian.PutUint32(b[off+4:], uint32(c.B))
		binary.LittleEndian.PutUint32(b[off+8:], uint32(c.C))
		binary.LittleEndian.PutUint32(b[off+12:], uint32(c.D))
		putF32(b[off+16:], normalizeAnglePi(c.RestAngle))
		putF32(b[off+20:], c.Compliance)
	}
	return b
}

func encodeTopology(nVerts int, tris [][3]int) (triBytes, vertOffBytes, vertTriBytes []byte) {
	if len(tris) == 0 {
		triBytes = make([]byte, 16)
		vertOffBytes = make([]byte, (nVerts+1)*4)
		vertTriBytes = make([]byte, 4)
		return triBytes, vertOffBytes, vertTriBytes
	}
	triBytes = make([]byte, len(tris)*16)
	vertOff := make([]uint32, nVerts+1)
	for t, tri := range tris {
		off := t * 16
		binary.LittleEndian.PutUint32(triBytes[off+0:], uint32(tri[0]))
		binary.LittleEndian.PutUint32(triBytes[off+4:], uint32(tri[1]))
		binary.LittleEndian.PutUint32(triBytes[off+8:], uint32(tri[2]))
		vertOff[tri[0]+1]++
		vertOff[tri[1]+1]++
		vertOff[tri[2]+1]++
	}
	for v := range nVerts {
		vertOff[v+1] += vertOff[v]
	}
	totalRefs := int(vertOff[nVerts])
	vertTri := make([]uint32, max(totalRefs, 1))
	cursor := make([]uint32, nVerts)
	copy(cursor, vertOff[:nVerts])
	for t, tri := range tris {
		for k := range 3 {
			v := tri[k]
			vertTri[cursor[v]] = uint32(t)
			cursor[v]++
		}
	}

	vertOffBytes = make([]byte, len(vertOff)*4)
	for i, v := range vertOff {
		binary.LittleEndian.PutUint32(vertOffBytes[i*4:], v)
	}
	vertTriBytes = make([]byte, len(vertTri)*4)
	for i, v := range vertTri {
		binary.LittleEndian.PutUint32(vertTriBytes[i*4:], v)
	}
	return triBytes, vertOffBytes, vertTriBytes
}

func filterValidTriangles(nVerts int, tris [][3]int) [][3]int {
	if len(tris) == 0 {
		return nil
	}
	out := make([][3]int, 0, len(tris))
	for _, tri := range tris {
		a, b, c := tri[0], tri[1], tri[2]
		if a < 0 || a >= nVerts || b < 0 || b >= nVerts || c < 0 || c >= nVerts || a == b || a == c || b == c {
			continue
		}
		out = append(out, tri)
	}
	return out
}

func cloneSoftWorldForCPU(src *physics3d.SoftWorld, substeps, iters int) *physics3d.SoftWorld {
	dst := physics3d.NewSoftWorld()
	dst.Gravity = src.Gravity
	dst.Wind = src.Wind
	dst.Damping = src.Damping
	dst.Substeps = substeps
	dst.Iterations = iters
	dst.Workers = max(src.Workers, 1)
	dst.Particles = append([]physics3d.Particle(nil), src.Particles...)
	// The GPU mesh collider has no restitution or layer filtering, so the fallback's mesh World must not see them either.
	for i := range dst.Particles {
		dst.Particles[i].Restitution = 0
		dst.Particles[i].Layer = 0
		dst.Particles[i].Mask = 0
	}
	dst.Distances = append([]physics3d.DistanceConstraint(nil), src.Distances...)
	// The GPU solver has no breaking test, so the fallback never tears either.
	for i := range dst.Distances {
		dst.Distances[i].BreakStretch = 0
		dst.Distances[i].MaxForce = 0
	}
	dst.Bendings = append([]physics3d.BendingConstraint(nil), src.Bendings...)
	// Omit src.Volumes so GPU and CPU fallback paths solve the exact same constraint set.
	return dst
}

func writeVertex(dst []byte, pos physics3d.Vec3, u float32, norm physics3d.Vec3, v float32) {
	putF32(dst[0:], pos.X)
	putF32(dst[4:], pos.Y)
	putF32(dst[8:], pos.Z)
	putF32(dst[12:], u)
	putF32(dst[16:], norm.X)
	putF32(dst[20:], norm.Y)
	putF32(dst[24:], norm.Z)
	putF32(dst[28:], v)
}

func putF32(dst []byte, v float32) {
	binary.LittleEndian.PutUint32(dst, math.Float32bits(v))
}
