package particles

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// SimulationCPU, like an empty Emitter3DConfig.Simulation, runs a definition on an [Emitter3D].
	SimulationCPU = "cpu"
	// SimulationGPU runs a definition on a [GPUEmitter3D] where the device has compute shaders.
	SimulationGPU = "gpu"
)

const (
	gpuSimStateStride = 80  // pos_age, vel_life, attrs, scale_curve, tint: five vec4<f32>
	gpuSimSpawnStride = 96  // a particle's state and its slot
	gpuSimParamsSize  = 336 // the Params uniform in gpuSimCommonWGSL
	gpuSimWorkgroup   = 64
	// gpuSimSpawnSlotOff is the byte offset of a spawn record's slot; spawnSuperseded there marks a record a later spawn of the same slot replaced, which the spawn shader skips as out of range.
	gpuSimSpawnSlotOff = 80
	spawnSuperseded    = math.MaxUint32
	gpuSimSortPair     = 8  // a (key, slot) pair of u32s, or two u32 ping-pong scan slots
	gpuSimSortStage    = 16 // the SortStep / CompactStep uniform
	gpuSimIndirectSize = 20 // DrawIndexedIndirect arguments: 5 little-endian u32s
)

// GPUEmitter3DOptions configures [NewGPUEmitter3D].
type GPUEmitter3DOptions struct {
	// Label names the GPU buffers and pipelines in capture tools.
	Label string
}

// GPUEmitter3D simulates an [Emitter3DConfig]'s particles in compute shaders, so the per-frame cost of stepping and packing every live particle lands on the GPU instead of the engine goroutine.
//
// Emission stays on the CPU: Step and Burst draw each new particle's shape position, velocity, lifetime, size and rotation from the same seeded PCG stream, in the same order, as an [Emitter3D] with the same config, and upload only those new particles. The GPU ages, integrates, expires and packs every slot, and the CPU never reads particle data back. Count comes from lifetimes the CPU already knows, so it matches an Emitter3D's count within one step.
//
// Unless Blend is [BlendAdditive], Simulate sorts the slots back to front with a bitonic sort in compute shaders before packing them, as [Emitter3D.SortByDepth] does on the CPU, so alpha-blended effects draw in depth order; additive effects, whose order does not matter, are packed in slot order.
//
// GPU results are not bit-identical across vendors: treat a GPUEmitter3D as visual only and keep it out of replay state checks. Per-particle reads such as [Emitter3D.Particle] do not exist here.
//
// Use it on the engine goroutine, like the [gpu.Device] it came from. Its buffers and pipelines belong to the scope passed to [NewGPUEmitter3D].
type GPUEmitter3D struct {
	// ReduceFlashes, when set, is asked during Burst and Simulate; while it reports true, bursts are rate-limited to MaxReducedBurstsPerSecond per simulated second, opacity is capped at ReducedFlashAlpha and saturated reds are desaturated, as on [Emitter3D].
	ReduceFlashes func() bool

	cfg      Emitter3DConfig
	spawner  *Emitter3D
	capacity int

	free       []int32
	deaths     deathHeap
	slotGen    []uint64
	slotAlive  []bool
	ageQ       []liveSlotEntry
	ageHead    int
	liveCount  int
	nextGen    uint64
	now        float64
	emitAcc    float64
	elapsed    time.Duration
	burstTimes []time.Duration
	burstFired []int64

	ops          []gpuSimOp
	spawnBytes   []byte
	clearPending bool
	// pending maps a slot to the index of its queued spawn record, or -1; a slot spawned again before Simulate marks its earlier record superseded, so the queue never holds more than one record per slot.
	pending    []int32
	superseded int

	cx              *core.Scope
	dev             *gpu.Device
	label           string
	layout          *gpu.BindGroupLayout
	pipeClear       *gpu.ComputePipeline
	pipeSim         *gpu.ComputePipeline
	pipeSpawn       *gpu.ComputePipeline
	pipePack        *gpu.ComputePipeline
	pipeKeys        *gpu.ComputePipeline
	pipeSort        *gpu.ComputePipeline
	pipeCompactInit *gpu.ComputePipeline
	pipeCompactStep *gpu.ComputePipeline
	sortLay         *gpu.BindGroupLayout
	// keys holds the (key, slot) pairs the sort orders (sortN pairs, a power of two) for alpha-blended emitters, or two capacity-length ping-pong u32 halves for additive alive-list prefix-sum compaction.
	keys            *gpu.Buffer
	sortN           int
	compactFinalOff uint32
	sortStages      *gpu.Buffer
	sortGroups      []*gpu.BindGroup
	state           *gpu.Buffer
	instances       *gpu.Buffer
	indirect        *gpu.Buffer
	spawns          *gpu.Buffer
	stops           *gpu.Buffer
	quadVB          *gpu.Buffer
	quadIB          *gpu.Buffer
	params          []*gpu.Buffer
	groups          []*gpu.BindGroup
	spawnCap        int
	curveOff        [4]uint32
	curveLen        [4]uint32
	curveMaxOff     [4]uint32
	curveMaxLen     [4]uint32
	paramData       [gpuSimParamsSize]byte
}

type gpuSimOp struct {
	dt         float32
	spawnOff   uint32
	spawnCount uint32
}

type particleDeath struct {
	at   float64
	slot int32
	gen  uint64
}

type liveSlotEntry struct {
	slot int32
	gen  uint64
}

// deathHeap is a min-heap of live slots by the simulated time they expire, typed so pushing and popping allocate nothing.
type deathHeap []particleDeath

func (h *deathHeap) push(d particleDeath) {
	*h = append(*h, d)
	s := *h
	for i := len(s) - 1; i > 0; {
		parent := (i - 1) / 2
		if s[parent].at <= s[i].at {
			break
		}
		s[parent], s[i] = s[i], s[parent]
		i = parent
	}
}

func (h *deathHeap) pop() particleDeath {
	s := *h
	top := s[0]
	n := len(s) - 1
	s[0] = s[n]
	s = s[:n]
	for i := 0; ; {
		least, l, r := i, 2*i+1, 2*i+2
		if l < n && s[l].at < s[least].at {
			least = l
		}
		if r < n && s[r].at < s[least].at {
			least = r
		}
		if least == i {
			break
		}
		s[i], s[least] = s[least], s[i]
		i = least
	}
	*h = s
	return top
}

// gpuSorts reports whether cfg's particles are depth-sorted before drawing: SortDepth (the default for every blend except additive and opaque).
func gpuSorts(cfg Emitter3DConfig) bool { return cfg.EffectiveSort() == SortDepth }

// gpuSortSize returns the padded length of the bitonic sort over capacity slots, the next power of two.
func gpuSortSize(capacity int) int {
	n := 1
	for n < capacity {
		n <<= 1
	}
	return n
}

// ValidateGPUConfig3D reports whether dev can simulate cfg with [NewGPUEmitter3D], naming the field to change when it cannot.
func ValidateGPUConfig3D(dev *gpu.Device, cfg Emitter3DConfig) error {
	if dev == nil {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: nil device"}
	}
	if !dev.SupportsCompute() {
		return gpu.Error{Code: gpu.ErrUnsupported, Message: "particles: GPU simulation needs compute shaders, which this device lacks"}
	}
	if err := refuseCPUOnlyFields3D(cfg, ""); err != nil {
		return err
	}
	return validateGPULimits3D(dev.Limits(), cfg)
}

// refuseCPUOnlyFields3D returns an error naming the first field cfg sets that only the CPU simulator runs, under the path at of the definition, or nil when the compute shaders run all of cfg.
func refuseCPUOnlyFields3D(cfg Emitter3DConfig, at string) error {
	if field := gpuUnsupportedField3D(cfg); field != "" {
		return loaderr.Errorf(loaderr.Join(at, field), fmt.Sprintf("remove %s or set simulation: cpu", field),
			"particles: GPU simulation does not run %s; the CPU simulator does", field)
	}
	return nil
}

// validateGPULimits3D reports whether a device with lim can hold cfg's slots, naming maxParticles when it cannot.
func validateGPULimits3D(lim gpu.Limits, cfg Emitter3DConfig) error {
	capacity := cfg.MaxParticles
	if capacity <= 0 {
		capacity = defaultMaxParticles
	}
	sorts := gpuSorts(cfg)
	// fit is the largest maxParticles every check below passes, which each refusal suggests, so following one refusal's fix never meets another.
	fit := uint64(math.MaxUint64)
	if limit := lim.MaxStorageBufferBindingSize; limit > 0 {
		fit = limit / gpuSimSpawnStride
	}
	if limit := lim.MaxComputeWorkgroupsPerDim; limit > 0 {
		slots := uint64(limit) * gpuSimWorkgroup
		if sorts {
			slots = gpuSortFit(slots)
		}
		fit = min(fit, slots)
	}
	// A burst of every slot queues one spawn record per slot, the largest per-particle binding, so it sets the limit rather than the state.
	if limit := lim.MaxStorageBufferBindingSize; limit > 0 && uint64(capacity)*gpuSimSpawnStride > limit {
		return loaderr.Errorf("maxParticles", fmt.Sprintf("lower maxParticles to %d or less for this device", fit),
			"particles: maxParticles %d needs %d bytes of spawn records, over this device's %d-byte storage binding limit", capacity, uint64(capacity)*gpuSimSpawnStride, limit)
	}
	if limit := lim.MaxComputeWorkgroupsPerDim; limit > 0 && gpuSimGroups(capacity) > limit {
		return loaderr.Errorf("maxParticles", fmt.Sprintf("lower maxParticles to %d or less for this device", fit),
			"particles: maxParticles %d needs %d compute workgroups, over this device's limit of %d", capacity, gpuSimGroups(capacity), limit)
	}
	if sorts {
		// The sort pads the slots to a power of two, whose workgroups may pass the dispatch limit the slots themselves stay within; its 8-byte pairs stay under the storage limit the 96-byte spawn records already checked.
		n := gpuSortSize(capacity)
		if limit := lim.MaxComputeWorkgroupsPerDim; limit > 0 && gpuSimGroups(n) > limit {
			return loaderr.Errorf("maxParticles", fmt.Sprintf("lower maxParticles to %d or less, or set blend: additive, for this device", fit),
				"particles: depth-sorting maxParticles %d needs %d compute workgroups, over this device's limit of %d", capacity, gpuSimGroups(n), limit)
		}
	}
	return nil
}

// gpuSortFit returns the largest power of two at most limit, the most slots a sort within limit entries can hold.
func gpuSortFit(limit uint64) uint64 {
	n := uint64(1)
	for n*2 <= limit {
		n *= 2
	}
	return n
}

// gpuUnsupportedField3D returns the definition key of the first field cfg sets that the compute shaders do not simulate, or "" when the GPU path runs all of cfg.
func gpuUnsupportedField3D(cfg Emitter3DConfig) string {
	switch {
	case cfg.Billboard == BillboardHorizontal || cfg.Billboard == BillboardFixed || cfg.Billboard == BillboardVelocity:
		return "billboard"
	case cfg.StretchMin > 0:
		return "stretchMin"
	case cfg.StretchMax > 0:
		return "stretchMax"
	case cfg.Intensity > 0 && cfg.Intensity != 1:
		return "intensity"
	case len(cfg.IntensityCurve) > 0:
		return "intensityCurve"
	case cfg.Sort == SortOldestFirst || cfg.Sort == SortYoungestFirst:
		return "sort"
	case cfg.MaxTotalParticles > 0:
		return "maxTotalParticles"
	case cfg.GravityScale != 0:
		return "gravityScale"
	case len(cfg.GravityScaleCurve) > 0:
		return "gravityScaleCurve"
	case cfg.VelocityOverLifetime.active():
		return "velocityOverLifetime"
	case len(cfg.SpeedModifier) > 0:
		return "speedModifier"
	case cfg.LimitVelocity.active():
		return "limitVelocity"
	case cfg.DragQuadratic > 0:
		return "dragQuadratic"
	case cfg.DragMultipliedBySize:
		return "dragMultipliedBySize"
	case len(cfg.OrbitVelocity) > 0:
		return "orbitVelocity"
	case len(cfg.RadialAccel) > 0:
		return "radialAccel"
	case len(cfg.TangentialAccel) > 0:
		return "tangentialAccel"
	case len(cfg.Damping) > 0:
		return "damping"
	case cfg.AngularVelocityMin != (math3d.Vec3{}):
		return "angularVelocityMin"
	case cfg.AngularVelocityMax != (math3d.Vec3{}):
		return "angularVelocityMax"
	case cfg.AlignToVelocity:
		return "alignToVelocity"
	case cfg.Flipbook.Active():
		return "flipbook"
	case len(cfg.Colliders) > 0:
		return "colliders"
	case len(cfg.Attractors) > 0:
		return "attractors"
	case cfg.Turbulence.active():
		return "turbulence"
	case cfg.Trail != nil:
		return "trail"
	case len(cfg.SubEmitters) > 0:
		return "subEmitters"
	case len(cfg.DrawPasses) > 0:
		return "drawPasses"
	}
	return ""
}

// NewGPUEmitter3D creates the compute pipelines and buffers that simulate cfg on dev, scoped to cx. It returns the error of [ValidateGPUConfig3D] when dev cannot simulate cfg.
func NewGPUEmitter3D(cx *core.Scope, dev *gpu.Device, cfg Emitter3DConfig, opts GPUEmitter3DOptions) (*GPUEmitter3D, error) {
	if err := ValidateGPUConfig3D(dev, cfg); err != nil {
		return nil, err
	}
	label := opts.Label
	if label == "" {
		label = "particles3d gpu"
	}
	g := &GPUEmitter3D{
		cfg:   cfg.clone(),
		cx:    cx,
		dev:   dev,
		label: label,
	}
	g.capacity = cfg.MaxParticles
	if g.capacity <= 0 {
		g.capacity = defaultMaxParticles
	}
	// The spawner keeps the config and the PRNG; capping it at one particle keeps its arrays sized to one batch of spawns rather than to the whole effect.
	g.spawner = NewEmitter3D(cfg)
	g.spawner.MaxParticles = 1
	g.resetSlots()

	if err := g.createResources(); err != nil {
		_ = g.Close()
		return nil, err
	}
	return g, nil
}

func (g *GPUEmitter3D) createResources() error {
	dev, cx := g.dev, g.cx
	var err error
	if g.layout, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: g.label + " layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 2, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 3, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 4, Visibility: gpu.StageCompute, Type: gpu.BindingStorageRead},
			{Binding: 5, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
			{Binding: 6, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		},
	}); err != nil {
		return err
	}
	sorts := gpuSorts(g.cfg)
	if g.sortLay, err = dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label: g.label + " stage layout",
		Entries: []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageCompute, Type: gpu.BindingUniform},
			{Binding: 1, Visibility: gpu.StageCompute, Type: gpu.BindingStorage},
		},
	}); err != nil {
		return err
	}
	type pipeline struct {
		dst    **gpu.ComputePipeline
		entry  string
		mod    int // index into srcs
		layout *gpu.BindGroupLayout
	}
	// The entries that share the Params and particle bindings live in one module; sort_step and compact_step bind the scratch buffer and get their own.
	simSrc := gpuSimCommonWGSL + "\n" + gpuSimClearWGSL + "\n" + gpuSimStepWGSL + "\n" + gpuSimSpawnWGSL + "\n" + gpuSimPackWGSL
	pipes := []pipeline{
		{&g.pipeClear, "clear_particles", 0, g.layout},
		{&g.pipeSim, "simulate", 0, g.layout},
		{&g.pipeSpawn, "spawn", 0, g.layout},
		{&g.pipePack, "pack", 0, g.layout},
	}
	var srcs []string
	if sorts {
		srcs = []string{simSrc + "\n" + gpuSimSortKeysWGSL, gpuSimSortStepWGSL}
		pipes = append(pipes,
			pipeline{&g.pipeKeys, "sort_keys", 0, g.layout},
			pipeline{&g.pipeSort, "sort_step", 1, g.sortLay})
	} else {
		srcs = []string{simSrc + "\n" + gpuSimCompactInitWGSL, gpuSimCompactStepWGSL}
		pipes = append(pipes,
			pipeline{&g.pipeCompactInit, "compact_init", 0, g.layout},
			pipeline{&g.pipeCompactStep, "compact_step", 1, g.sortLay})
	}
	mods := make([]*gpu.ShaderModule, len(srcs))
	for i, src := range srcs {
		mod, err := gpu.CompileWGSL(src)
		if err != nil {
			return fmt.Errorf("particles: compile GPU simulation shader: %w", err)
		}
		mods[i] = mod
	}
	for _, p := range pipes {
		var err error
		if *p.dst, err = dev.CreateComputePipeline(cx, gpu.ComputePipelineDesc{
			Label:   g.label + " " + p.entry,
			Compute: gpu.ShaderStage{Module: mods[p.mod], EntryPoint: p.entry},
			Layouts: []*gpu.BindGroupLayout{p.layout},
		}); err != nil {
			return err
		}
	}
	if err := g.createSortResources(sorts); err != nil {
		return err
	}
	if g.state, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " state",
		Size:  uint64(g.capacity) * gpuSimStateStride,
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
	}); err != nil {
		return err
	}
	if g.instances, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " instances",
		Size:  uint64(g.capacity) * ParticleInstanceStride,
		Usage: gpu.UsageStorage | gpu.UsageVertex | gpu.UsageCopySrc,
	}); err != nil {
		return err
	}
	if g.indirect, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " indirect",
		Usage: gpu.UsageStorage | gpu.UsageIndirect | gpu.UsageCopySrc | gpu.UsageCopyDst,
		Data:  indirectInitBytes(),
	}); err != nil {
		return err
	}
	if g.stops, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " curves",
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
		Data:  g.curveBytes(),
	}); err != nil {
		return err
	}
	if g.quadVB, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " quad vertices",
		Usage: gpu.UsageVertex | gpu.UsageCopyDst,
		Data:  unitQuadVertexBytes(),
	}); err != nil {
		return err
	}
	if g.quadIB, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " quad indices",
		Usage: gpu.UsageIndex | gpu.UsageCopyDst,
		Data:  unitQuadIndexBytes(),
	}); err != nil {
		return err
	}
	return g.ensureSpawnCapacity(gpuSimWorkgroup)
}

// indirectInitBytes returns the initial 20-byte DrawIndexedIndirect arguments: 6 quad indices, 0 live instances.
func indirectInitBytes() []byte {
	b := make([]byte, gpuSimIndirectSize)
	binary.LittleEndian.PutUint32(b[0:], 6)
	return b
}

// createSortResources creates the scratch buffer and pre-baked stage uniforms/bind groups: bitonic sort stages for alpha-blended emitters, or Hillis-Steele prefix-sum compaction stages for additive emitters. Both depend only on capacity, so they are written once here and every Simulate reuses them.
func (g *GPUEmitter3D) createSortResources(sorts bool) error {
	dev, cx := g.dev, g.cx
	g.sortN = 0
	g.compactFinalOff = 0
	pairs := g.capacity
	if sorts {
		g.sortN = gpuSortSize(g.capacity)
		pairs = g.sortN
	}
	var err error
	if g.keys, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " sort keys",
		Size:  uint64(pairs) * gpuSimSortPair,
		Usage: gpu.UsageStorage,
	}); err != nil {
		return err
	}
	type stage struct{ a, b, c, d uint32 }
	var stages []stage
	if sorts {
		for k := 2; k <= g.sortN; k <<= 1 {
			for j := k >> 1; j > 0; j >>= 1 {
				stages = append(stages, stage{uint32(k), uint32(j), uint32(g.sortN), 0})
			}
		}
	} else {
		n := uint32(g.capacity)
		step := 0
		for d := uint32(1); d < n; d <<= 1 {
			srcOff := uint32(step&1) * n
			dstOff := uint32(1-(step&1)) * n
			stages = append(stages, stage{n, d, srcOff, dstOff})
			step++
		}
		g.compactFinalOff = uint32(step&1) * n
	}
	if len(stages) == 0 {
		// A single slot is already sorted and compacted.
		return nil
	}
	stride := uint64(gpuSimSortStage)
	if a := uint64(dev.Limits().MinUniformBufferAlignment); a > stride {
		stride = a
	}
	data := make([]byte, uint64(len(stages))*stride)
	for i, st := range stages {
		off := uint64(i) * stride
		binary.LittleEndian.PutUint32(data[off:], st.a)
		binary.LittleEndian.PutUint32(data[off+4:], st.b)
		binary.LittleEndian.PutUint32(data[off+8:], st.c)
		binary.LittleEndian.PutUint32(data[off+12:], st.d)
	}
	if g.sortStages, err = dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: g.label + " stages",
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Data:  data,
	}); err != nil {
		return err
	}
	g.sortGroups = make([]*gpu.BindGroup, 0, len(stages))
	for i := range stages {
		bg, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
			Label:  g.label + " stage",
			Layout: g.sortLay,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: g.sortStages, Offset: uint64(i) * stride, Size: gpuSimSortStage},
				{Binding: 1, Buffer: g.keys},
			},
		})
		if err != nil {
			return err
		}
		g.sortGroups = append(g.sortGroups, bg)
	}
	return nil
}

// curveBytes lays the size, alpha, rotation, color and max curves out as pairs of vec4<f32>: (t, value, ease, 0) then (r, g, b, a) in bytes.
func (g *GPUEmitter3D) curveBytes() []byte {
	var out []byte
	put := func(vals ...float32) {
		for _, v := range vals {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(v))
		}
	}
	var n uint32
	for i, c := range []FloatCurve{g.cfg.SizeCurve, g.cfg.AlphaCurve, g.cfg.RotationCurve} {
		g.curveOff[i], g.curveLen[i] = n, uint32(len(c))
		for _, s := range c {
			put(s.T, s.Value, float32(s.Ease), 0, 0, 0, 0, 0)
			n++
		}
	}
	g.curveOff[3], g.curveLen[3] = n, uint32(len(g.cfg.ColorCurve))
	for _, s := range g.cfg.ColorCurve {
		r, gr, b, a := unpackColor(s.Color)
		put(s.T, 0, float32(s.Ease), 0, r, gr, b, a)
		n++
	}
	for i, c := range []FloatCurve{g.cfg.SizeCurveMax, g.cfg.AlphaCurveMax, g.cfg.RotationCurveMax} {
		g.curveMaxOff[i], g.curveMaxLen[i] = n, uint32(len(c))
		for _, s := range c {
			put(s.T, s.Value, float32(s.Ease), 0, 0, 0, 0, 0)
			n++
		}
	}
	if len(out) == 0 {
		put(0, 0, 0, 0, 0, 0, 0, 0)
	}
	return out
}

// ensureSpawnCapacity grows the spawn buffer to hold n records, at most one per slot, and rebuilds the bind groups around it. On failure it leaves the current buffer and bind groups in place.
func (g *GPUEmitter3D) ensureSpawnCapacity(n int) error {
	if g.spawns != nil && n <= g.spawnCap {
		return nil
	}
	next := min(max(n, 2*g.spawnCap), g.capacity)
	next = max(next, n, gpuSimWorkgroup)
	buf, err := g.dev.CreateBuffer(g.cx, gpu.BufferDesc{
		Label: g.label + " spawns",
		Size:  uint64(next) * gpuSimSpawnStride,
		Usage: gpu.UsageStorage | gpu.UsageCopyDst,
	})
	if err != nil {
		return err
	}
	old, oldCap := g.spawns, g.spawnCap
	g.spawns, g.spawnCap = buf, next
	// Every bind group names the spawn buffer, so they are rebuilt around the new one before the old ones close.
	groups := make([]*gpu.BindGroup, 0, len(g.params))
	for i := range g.params {
		bg, err := g.bindGroup(g.params[i])
		if err != nil {
			for _, made := range groups {
				_ = made.Close()
			}
			_ = buf.Close()
			g.spawns, g.spawnCap = old, oldCap
			return err
		}
		groups = append(groups, bg)
	}
	for _, bg := range g.groups {
		_ = bg.Close()
	}
	g.groups = groups
	if old != nil {
		_ = old.Close()
	}
	return nil
}

func (g *GPUEmitter3D) bindGroup(params *gpu.Buffer) (*gpu.BindGroup, error) {
	return g.dev.CreateBindGroupDesc(g.cx, gpu.BindGroupDesc{
		Label:  g.label + " group",
		Layout: g.layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: params, Size: gpuSimParamsSize},
			{Binding: 1, Buffer: g.state},
			{Binding: 2, Buffer: g.instances},
			{Binding: 3, Buffer: g.spawns},
			{Binding: 4, Buffer: g.stops},
			{Binding: 5, Buffer: g.keys},
			{Binding: 6, Buffer: g.indirect},
		},
	})
}

// ensureParamSlots keeps n uniform buffers, each with its bind group, so every dispatch recorded in one Simulate reads its own parameters.
func (g *GPUEmitter3D) ensureParamSlots(n int) error {
	for len(g.params) < n {
		buf, err := g.dev.CreateBuffer(g.cx, gpu.BufferDesc{
			Label: g.label + " params",
			Size:  gpuSimParamsSize,
			Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		})
		if err != nil {
			return err
		}
		bg, err := g.bindGroup(buf)
		if err != nil {
			_ = buf.Close()
			return err
		}
		g.params = append(g.params, buf)
		g.groups = append(g.groups, bg)
	}
	return nil
}

func (g *GPUEmitter3D) resetSlots() {
	if cap(g.free) < g.capacity {
		g.free = make([]int32, g.capacity)
	}
	g.free = g.free[:g.capacity]
	// Slots pop from the end, so slot 0 is used first.
	for i := range g.free {
		g.free[i] = int32(g.capacity - 1 - i)
	}
	g.deaths = g.deaths[:0]
	if len(g.slotGen) != g.capacity {
		g.slotGen = make([]uint64, g.capacity)
		g.slotAlive = make([]bool, g.capacity)
	} else {
		clear(g.slotGen)
		clear(g.slotAlive)
	}
	g.ageQ = g.ageQ[:0]
	g.ageHead = 0
	g.liveCount = 0
	g.nextGen = 0
	if len(g.pending) != g.capacity {
		g.pending = make([]int32, g.capacity)
	}
	for i := range g.pending {
		g.pending[i] = -1
	}
	g.superseded = 0
}

// Config returns a deep copy of the emitter's configuration, with its current Position and Rotation.
func (g *GPUEmitter3D) Config() Emitter3DConfig {
	cfg := g.cfg.clone()
	cfg.Position = g.spawner.Position
	cfg.Rotation = g.spawner.Rotation
	return cfg
}

// SetTransform moves the emitter: new particles spawn from position and rotation, and in SpaceLocal every live particle follows them.
func (g *GPUEmitter3D) SetTransform(position math3d.Vec3, rotation math3d.Quat) {
	g.spawner.Position = position
	g.spawner.Rotation = rotation
}

// Update advances live particles by dt and emits new ones at Rate; it is [GPUEmitter3D.Step].
func (g *GPUEmitter3D) Update(dt time.Duration) { g.Step(dt) }

// Step queues a simulation step of dt and the particles emitted at Rate and by scheduled Bursts during it; the next [GPUEmitter3D.Simulate] runs them. Non-positive dt does nothing. Each queued step holds a small uniform buffer until Simulate records it, so call Simulate every frame the emitter steps, also while it is off screen and not drawn.
func (g *GPUEmitter3D) Step(dt time.Duration) { g.step(dt, true) }

// Advance queues a simulation step of dt that emits nothing, so a stopped effect's particles age out.
func (g *GPUEmitter3D) Advance(dt time.Duration) { g.step(dt, false) }

func (g *GPUEmitter3D) step(dt time.Duration, emit bool) {
	if dt <= 0 {
		return
	}
	dtSec := float32(dt.Seconds())
	g.now += float64(dtSec)
	for len(g.deaths) > 0 && g.deaths[0].at <= g.now {
		d := g.deaths.pop()
		if g.slotAlive[d.slot] && g.slotGen[d.slot] == d.gen {
			g.slotAlive[d.slot] = false
			g.liveCount--
			g.free = append(g.free, d.slot)
		}
	}
	g.ops = append(g.ops, gpuSimOp{dt: dtSec, spawnOff: uint32(len(g.spawnBytes) / gpuSimSpawnStride)})

	if emit {
		if rate := effectiveRate(g.cfg.Rate, g.cfg.RateCurve, g.cfg.RateCurveDuration, g.elapsed, dt); rate > 0 {
			g.emitAcc += rate * dt.Seconds()
			if g.emitAcc >= 1 {
				n := int(g.emitAcc)
				g.emitAcc -= float64(n)
				if g.cfg.Overflow == OverflowKillOldest {
					n = min(n, g.capacity)
				} else {
					n = min(n, len(g.free))
				}
				g.emitWithParams(n, EmitParams3D{})
			}
		}
	}
	if math.MaxInt64-g.elapsed < dt {
		g.elapsed = math.MaxInt64
	} else {
		g.elapsed += dt
	}
	if emit && len(g.cfg.Bursts) > 0 {
		g.fireScheduledBursts()
	}
}

// fireScheduledBursts queues the particles of every scheduled burst firing that has come due by the emitter's elapsed time into the step just queued, drawing probability and count rolls from the spawner's PRNG in the same order [Emitter3D] does.
func (g *GPUEmitter3D) fireScheduledBursts() {
	g.burstFired = resizeBurstFired(g.burstFired, len(g.cfg.Bursts))
	reduce := g.ReduceFlashes != nil && g.ReduceFlashes()
	s := g.spawner
	for i, b := range g.cfg.Bursts {
		due := takeDueBurstFirings(b, g.elapsed, &g.burstFired[i])
		if due == 0 || g.burstRoom() <= 0 {
			continue
		}
		prob := burstProbability(b)
		hasProb := prob > 0 && prob < 1
		hasRange := b.CountMax > b.Count
		if !reduce && !hasProb && !hasRange {
			g.emitWithParams(burstSpawnCount(due, b.Count, g.burstRoom()), EmitParams3D{})
			continue
		}
		for range min(due, maxBurstDueIters) {
			room := g.burstRoom()
			if room <= 0 {
				break
			}
			if hasProb {
				s.initRNG()
				if s.rng.Float32() >= prob {
					continue
				}
			}
			n := b.Count
			if hasRange {
				s.initRNG()
				n = burstRangeCount(b, s.rng)
			}
			if n <= 0 {
				continue
			}
			if reduce && !allowReducedBurst(&g.burstTimes, g.elapsed) {
				break
			}
			g.emitWithParams(min(n, room), EmitParams3D{})
		}
	}
}

// burstRoom returns how many particles g may emit now under MaxParticles and Overflow.
func (g *GPUEmitter3D) burstRoom() int {
	if g.cfg.Overflow == OverflowKillOldest {
		return g.capacity
	}
	return len(g.free)
}

// Burst queues up to count new particles, respecting MaxParticles and Overflow, without stepping. While ReduceFlashes reports true, bursts are rate-limited to MaxReducedBurstsPerSecond per simulated second.
func (g *GPUEmitter3D) Burst(count int) {
	g.Emit(count, EmitParams3D{})
}

// Emit queues up to count new particles with per-call overrides in p while leaving the emitter's own transform and configuration unchanged.
// It respects MaxParticles, Overflow, and ReduceFlashes identically to Burst.
func (g *GPUEmitter3D) Emit(count int, p EmitParams3D) {
	if count <= 0 {
		return
	}
	if g.cfg.Overflow == OverflowKillOldest {
		count = min(count, g.capacity)
	} else {
		count = min(count, len(g.free))
	}
	if count <= 0 {
		return
	}
	if g.ReduceFlashes != nil && g.ReduceFlashes() && !allowReducedBurst(&g.burstTimes, g.elapsed) {
		return
	}
	g.ops = append(g.ops, gpuSimOp{spawnOff: uint32(len(g.spawnBytes) / gpuSimSpawnStride)})
	g.emitWithParams(count, p)
}

func (g *GPUEmitter3D) allocSlot() int32 {
	if len(g.free) > 0 {
		slot := g.free[len(g.free)-1]
		g.free = g.free[:len(g.free)-1]
		return slot
	}
	for g.ageHead < len(g.ageQ) {
		e := g.ageQ[g.ageHead]
		g.ageHead++
		if g.slotAlive[e.slot] && g.slotGen[e.slot] == e.gen {
			g.slotAlive[e.slot] = false
			g.liveCount--
			return e.slot
		}
	}
	return -1
}

func (g *GPUEmitter3D) compactSlotQueues() {
	if len(g.deaths) > g.capacity*2 {
		w := 0
		for _, d := range g.deaths {
			if g.slotAlive[d.slot] && g.slotGen[d.slot] == d.gen {
				g.deaths[w] = d
				w++
			}
		}
		g.deaths = g.deaths[:w]
		// Rebuild min-heap in O(n).
		s := g.deaths
		for start := len(s)/2 - 1; start >= 0; start-- {
			for i := start; ; {
				least, l, r := i, 2*i+1, 2*i+2
				if l < len(s) && s[l].at < s[least].at {
					least = l
				}
				if r < len(s) && s[r].at < s[least].at {
					least = r
				}
				if least == i {
					break
				}
				s[i], s[least] = s[least], s[i]
				i = least
			}
		}
	}
	if g.ageHead > 0 && (g.ageHead >= g.capacity || len(g.ageQ) > g.capacity*2) {
		w := 0
		for i := g.ageHead; i < len(g.ageQ); i++ {
			e := g.ageQ[i]
			if g.slotAlive[e.slot] && g.slotGen[e.slot] == e.gen {
				g.ageQ[w] = e
				w++
			}
		}
		g.ageQ = g.ageQ[:w]
		g.ageHead = 0
	}
}

// emitWithParams draws n particles from the spawner's PRNG into allocated slots and appends them to the last queued op.
func (g *GPUEmitter3D) emitWithParams(n int, p EmitParams3D) {
	if n <= 0 {
		return
	}
	s := g.spawner
	s.count = 0
	s.emitBatchWithParams(n, math3d.Vec3{}, false, math3d.Vec3{}, nil, p)
	killOldest := g.cfg.Overflow == OverflowKillOldest
	spawned := 0
	for i := range n {
		slot := g.allocSlot()
		if slot < 0 {
			break
		}
		g.nextGen++
		gen := g.nextGen
		g.slotGen[slot] = gen
		g.slotAlive[slot] = true
		g.liveCount++
		g.deaths.push(particleDeath{at: g.now + float64(s.life[i]), slot: slot, gen: gen})
		if killOldest {
			g.ageQ = append(g.ageQ, liveSlotEntry{slot: slot, gen: gen})
		}
		// A later spawn overwrites the whole slot and pack runs only after every queued op, so the slot's earlier record is skipped.
		if prev := g.pending[slot]; prev >= 0 {
			binary.LittleEndian.PutUint32(g.spawnBytes[int(prev)*gpuSimSpawnStride+gpuSimSpawnSlotOff:], spawnSuperseded)
			g.superseded++
		}
		g.pending[slot] = int32(len(g.spawnBytes) / gpuSimSpawnStride)
		ss := s.sizeScaleAt(i)
		var cf float32
		if i < len(s.curveFactor) {
			cf = s.curveFactor[i]
		}
		var cm uint8
		var sc core.Color
		if i < len(s.colorMode) {
			cm = s.colorMode[i]
			sc = s.startColor[i]
		}
		r, gr, b, a := float32(255), float32(255), float32(255), float32(255)
		if cm != colorModeNone {
			r, gr, b, a = unpackColor(sc)
		}
		g.spawnBytes = appendSpawn(g.spawnBytes, s.pos[i], s.vel[i], s.life[i], s.baseSize[i], s.initRot[i], s.rotSpeed[i], s.invLife[i], ss.X, ss.Y, cf, float32(cm), r, gr, b, a, uint32(slot))
		spawned++
	}
	s.count = 0
	g.ops[len(g.ops)-1].spawnCount += uint32(spawned)
	if killOldest {
		g.compactSlotQueues()
	}
}

func appendSpawn(dst []byte, pos, vel math3d.Vec3, life, baseSize, initRot, rotSpeed, invLife, scaleX, scaleY, curveFactor, colorMode, r, g, b, a float32, slot uint32) []byte {
	for _, v := range [...]float32{
		pos.X, pos.Y, pos.Z, 0,
		vel.X, vel.Y, vel.Z, life,
		baseSize, initRot, rotSpeed, invLife,
		scaleX, scaleY, curveFactor, colorMode,
		r, g, b, a,
	} {
		dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(v))
	}
	dst = binary.LittleEndian.AppendUint32(dst, slot)
	return append(dst, make([]byte, 12)...)
}

// Count returns the number of live particles.
func (g *GPUEmitter3D) Count() int { return g.liveCount }

// Active reports whether the emitter has at least one live particle.
func (g *GPUEmitter3D) Active() bool { return g.liveCount > 0 }

// Capacity returns MaxParticles, the number of slots Draw draws.
func (g *GPUEmitter3D) Capacity() int { return g.capacity }

// Clear removes every live particle and resets the emission accumulator without reseeding the PRNG; the next Simulate clears the GPU state.
func (g *GPUEmitter3D) Clear() {
	g.resetSlots()
	g.now = 0
	g.emitAcc = 0
	g.elapsed = 0
	g.burstTimes = g.burstTimes[:0]
	clear(g.burstFired)
	g.ops = g.ops[:0]
	g.spawnBytes = g.spawnBytes[:0]
	g.clearPending = true
}

// compactSpawns drops superseded spawn records, keeping each op's records in order, so the queue holds at most one record per slot.
func (g *GPUEmitter3D) compactSpawns() {
	if g.superseded == 0 {
		return
	}
	w := 0
	for i := range g.ops {
		op := &g.ops[i]
		start := w
		for r := int(op.spawnOff); r < int(op.spawnOff+op.spawnCount); r++ {
			rec := g.spawnBytes[r*gpuSimSpawnStride : (r+1)*gpuSimSpawnStride]
			slot := binary.LittleEndian.Uint32(rec[gpuSimSpawnSlotOff:])
			if slot == spawnSuperseded {
				continue
			}
			if w != r {
				copy(g.spawnBytes[w*gpuSimSpawnStride:], rec)
			}
			g.pending[slot] = int32(w)
			w++
		}
		op.spawnOff, op.spawnCount = uint32(start), uint32(w-start)
	}
	g.spawnBytes = g.spawnBytes[:w*gpuSimSpawnStride]
	g.superseded = 0
}

// dropQueue forgets the queued ops and spawn records once Simulate has recorded them.
func (g *GPUEmitter3D) dropQueue() {
	for r := 0; r < len(g.spawnBytes)/gpuSimSpawnStride; r++ {
		slot := binary.LittleEndian.Uint32(g.spawnBytes[r*gpuSimSpawnStride+gpuSimSpawnSlotOff:])
		if slot != spawnSuperseded {
			g.pending[slot] = -1
		}
	}
	g.superseded = 0
	g.ops = g.ops[:0]
	g.spawnBytes = g.spawnBytes[:0]
}

// Reset clears every particle and reseeds the PRNG from Seed, so later steps replay the same emission.
func (g *GPUEmitter3D) Reset() {
	g.Clear()
	g.spawner.Reset()
}

// Simulate records every step and burst queued since the last call into pass, then packs every slot into the instance buffer facing (camRight, camUp) for [GPUEmitter3D.Draw], live particles first and, unless Blend is additive, back to front from camPos along camForward. Record it before the render pass that draws the emitter, and every frame the emitter steps, drawn or not, so the queue stays one frame long.
func (g *GPUEmitter3D) Simulate(pass *gpu.ComputePass, camPos, camForward, camRight, camUp math3d.Vec3) error {
	if !g.Valid() {
		return gpu.Error{Code: gpu.ErrDeviceLost, Message: "particles: GPUEmitter3D is not valid"}
	}
	if pass == nil {
		return gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "particles: nil compute pass"}
	}
	slots := len(g.ops) + 1
	if g.clearPending {
		slots++
	}
	if err := g.ensureParamSlots(slots); err != nil {
		return err
	}
	g.compactSpawns()
	if err := g.ensureSpawnCapacity(len(g.spawnBytes) / gpuSimSpawnStride); err != nil {
		return err
	}
	if len(g.spawnBytes) > 0 {
		g.dev.WriteBuffer(g.spawns, 0, g.spawnBytes)
	}
	g.fillStaticParams(camPos, camForward, camRight, camUp)
	groups := gpuSimGroups(g.capacity)

	slot := 0
	if g.clearPending {
		g.writeParams(slot, gpuSimOp{})
		pass.SetPipeline(g.pipeClear)
		pass.SetBindGroup(0, g.groups[slot])
		if err := pass.Dispatch(groups, 1, 1); err != nil {
			return err
		}
		slot++
	}
	for _, op := range g.ops {
		g.writeParams(slot, op)
		if op.dt > 0 {
			pass.SetPipeline(g.pipeSim)
			pass.SetBindGroup(0, g.groups[slot])
			if err := pass.Dispatch(groups, 1, 1); err != nil {
				return err
			}
		}
		if op.spawnCount > 0 {
			pass.SetPipeline(g.pipeSpawn)
			pass.SetBindGroup(0, g.groups[slot])
			if err := pass.Dispatch(gpuSimGroups(int(op.spawnCount)), 1, 1); err != nil {
				return err
			}
		}
		slot++
	}
	g.writeParams(slot, gpuSimOp{})
	if g.sortN > 0 {
		pass.SetPipeline(g.pipeKeys)
		pass.SetBindGroup(0, g.groups[slot])
		sortGroups := gpuSimGroups(g.sortN)
		if err := pass.Dispatch(sortGroups, 1, 1); err != nil {
			return err
		}
		if len(g.sortGroups) > 0 {
			pass.SetPipeline(g.pipeSort)
		}
		for _, bg := range g.sortGroups {
			pass.SetBindGroup(0, bg)
			if err := pass.Dispatch(sortGroups, 1, 1); err != nil {
				return err
			}
		}
	} else {
		pass.SetPipeline(g.pipeCompactInit)
		pass.SetBindGroup(0, g.groups[slot])
		if err := pass.Dispatch(groups, 1, 1); err != nil {
			return err
		}
		if len(g.sortGroups) > 0 {
			pass.SetPipeline(g.pipeCompactStep)
		}
		for _, bg := range g.sortGroups {
			pass.SetBindGroup(0, bg)
			if err := pass.Dispatch(groups, 1, 1); err != nil {
				return err
			}
		}
	}
	pass.SetPipeline(g.pipePack)
	pass.SetBindGroup(0, g.groups[slot])
	if err := pass.Dispatch(groups, 1, 1); err != nil {
		return err
	}

	g.clearPending = false
	g.dropQueue()
	return nil
}

// fillStaticParams writes the parameters every dispatch of one Simulate shares: curves, color, billboard, camera, emitter transform and sorting.
func (g *GPUEmitter3D) fillStaticParams(camPos, camForward, camRight, camUp math3d.Vec3) {
	b := g.paramData[:]
	clear(b)
	putF := func(off int, vals ...float32) {
		for i, v := range vals {
			binary.LittleEndian.PutUint32(b[off+4*i:], math.Float32bits(v))
		}
	}
	putU := func(off int, vals ...uint32) {
		for i, v := range vals {
			binary.LittleEndian.PutUint32(b[off+4*i:], v)
		}
	}
	reduce := g.ReduceFlashes != nil && g.ReduceFlashes()
	alphaCap := float32(1)
	var reduceFlag uint32
	if reduce {
		alphaCap, reduceFlag = ReducedFlashAlpha, 1
	}
	stretch := g.cfg.StretchFactor
	if stretch <= 0 {
		stretch = defaultStretchFactor
	}
	putF(16, 1, alphaCap, stretch, 0)
	putU(32, uint32(g.capacity), 0, 0, uint32(g.cfg.Billboard))

	local := g.cfg.Space == SpaceLocal
	var localFlag, rotFlag uint32
	var rotM math3d.Mat3
	if local {
		localFlag = 1
		if m, ok := quatRotationMatrix(g.spawner.Rotation); ok {
			rotM, rotFlag = m, 1
		}
	}
	putU(48, localFlag, rotFlag, reduceFlag, 0)
	putU(64, g.curveOff[:]...)
	putU(80, g.curveLen[:]...)
	r, gr, bl, a := unpackColor(g.spawner.baseColor())
	putF(96, r, gr, bl, a)

	cRight, cUp, cBack := orthonormalCameraAxes(camRight, camUp)
	putF(112, cRight.X, cRight.Y, cRight.Z, 0)
	putF(128, cUp.X, cUp.Y, cUp.Z, 0)
	putF(144, cBack.X, cBack.Y, cBack.Z, 0)
	if g.cfg.Billboard == BillboardCylindrical {
		cylRight, cylUp := cylindricalAxes(g.cfg.Axis, cRight, cBack)
		putF(160, cylRight.X, cylRight.Y, cylRight.Z, 0)
		putF(176, cylUp.X, cylUp.Y, cylUp.Z, 0)
	}
	putF(192, rotM[0], rotM[1], rotM[2], 0)
	putF(208, rotM[3], rotM[4], rotM[5], 0)
	putF(224, rotM[6], rotM[7], rotM[8], 0)
	p := g.spawner.Position
	putF(240, p.X, p.Y, p.Z, 0)
	var sortFlag uint32
	if g.sortN > 0 {
		sortFlag = 1
	}
	putU(256, uint32(g.sortN), sortFlag, g.compactFinalOff, 0)
	fwd, ok := unitVec3(camForward)
	if !ok {
		fwd = math3d.Vec3Forward()
	}
	putF(272, camPos.X, camPos.Y, camPos.Z, 0)
	putF(288, fwd.X, fwd.Y, fwd.Z, 0)
	putU(304, g.curveMaxOff[:]...)
	putU(320, g.curveMaxLen[:]...)
}

// writeParams fills op's step fields into the shared parameters and uploads them to uniform slot.
func (g *GPUEmitter3D) writeParams(slot int, op gpuSimOp) {
	b := g.paramData[:]
	// Non-finite drag and gravity are ignored, as the CPU step ignores them.
	damp := float32(1)
	if g.cfg.Drag > 0 && !isBadFloat(g.cfg.Drag) {
		damp = float32(math.Exp(float64(-g.cfg.Drag * op.dt)))
	}
	var grav math3d.Vec3
	if g.cfg.Gravity.IsFinite() {
		grav = g.cfg.Gravity
	}
	// Gravity is a world-space acceleration; SpaceLocal velocities live in the emitter's rotated frame, so turn it into that frame as Emitter3D.step does.
	if g.cfg.Space == SpaceLocal {
		if rotM, hasRot := quatRotationMatrix(g.spawner.Rotation); hasRot {
			grav = rotM.Transpose().MulVec3(grav)
		}
	}
	for i, v := range [...]float32{grav.X * op.dt, grav.Y * op.dt, grav.Z * op.dt, op.dt} {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(v))
	}
	binary.LittleEndian.PutUint32(b[16:], math.Float32bits(damp))
	binary.LittleEndian.PutUint32(b[36:], op.spawnOff)
	binary.LittleEndian.PutUint32(b[40:], op.spawnCount)
	g.dev.WriteBuffer(g.params[slot], 0, b)
}

// Draw binds the unit quad and the compacted instance buffer Simulate packed, then records one [gpu.RenderPass.DrawIndexedIndirect] whose instanceCount the GPU wrote during Simulate so only live particles are drawn with no CPU readback. The pass needs a pipeline built with [ParticleVertexLayouts], such as [NewParticlePipeline]'s, and its bind groups set.
func (g *GPUEmitter3D) Draw(pass *gpu.RenderPass) {
	if pass == nil || !g.Valid() {
		return
	}
	pass.SetVertexBuffer(0, g.quadVB, 0)
	pass.SetVertexBuffer(1, g.instances, 0)
	pass.SetIndexBuffer(g.quadIB, gpu.IndexUint16, 0)
	_ = pass.DrawIndexedIndirect(g.indirect, 0)
}

// InstanceBuffer returns the storage and vertex buffer Simulate packs, with live [ParticleInstanceStride] instances compacted at [0, liveCount) and zeroed slots after them.
func (g *GPUEmitter3D) InstanceBuffer() *gpu.Buffer { return g.instances }

// IndirectBuffer returns the 20-byte storage and indirect buffer holding the [gpu.RenderPass.DrawIndexedIndirect] arguments ({indexCount=6, instanceCount=liveCount, firstIndex=0, baseVertex=0, firstInstance=0}) written by Simulate on the GPU.
func (g *GPUEmitter3D) IndirectBuffer() *gpu.Buffer { return g.indirect }

// Valid reports whether the emitter's buffers and pipelines are open on a live device.
func (g *GPUEmitter3D) Valid() bool {
	if g == nil || !g.state.Valid() || !g.instances.Valid() || !g.indirect.Valid() || !g.spawns.Valid() || !g.stops.Valid() || !g.keys.Valid() ||
		!g.quadVB.Valid() || !g.quadIB.Valid() || !g.pipeClear.Valid() || !g.pipeSim.Valid() || !g.pipeSpawn.Valid() || !g.pipePack.Valid() {
		return false
	}
	if g.sortN > 0 {
		return g.pipeKeys.Valid() && g.pipeSort.Valid() && (len(g.sortGroups) == 0 || g.sortStages.Valid())
	}
	return g.pipeCompactInit.Valid() && g.pipeCompactStep.Valid() && (len(g.sortGroups) == 0 || g.sortStages.Valid())
}

// Sorted reports whether Simulate sorts the particles back to front, which it does unless Blend is additive.
func (g *GPUEmitter3D) Sorted() bool { return g.sortN > 0 }

// ByteSize returns the GPU memory the emitter's buffers hold.
func (g *GPUEmitter3D) ByteSize() uint64 {
	if g == nil {
		return 0
	}
	n := g.state.Size() + g.instances.Size() + g.indirect.Size() + g.spawns.Size() + g.stops.Size() + g.keys.Size() + g.quadVB.Size() + g.quadIB.Size()
	if g.sortStages != nil {
		n += g.sortStages.Size()
	}
	for _, p := range g.params {
		n += p.Size()
	}
	return n
}

// Close releases the emitter's GPU resources now rather than when its scope is disposed. It is safe to call more than once.
func (g *GPUEmitter3D) Close() error {
	if g == nil {
		return nil
	}
	var errs []error
	for _, bg := range g.groups {
		errs = append(errs, bg.Close())
	}
	for _, p := range g.params {
		errs = append(errs, p.Close())
	}
	for _, bg := range g.sortGroups {
		errs = append(errs, bg.Close())
	}
	g.groups, g.params, g.sortGroups = nil, nil, nil
	for _, b := range []*gpu.Buffer{g.state, g.instances, g.indirect, g.spawns, g.stops, g.keys, g.sortStages, g.quadVB, g.quadIB} {
		errs = append(errs, b.Close())
	}
	for _, p := range []*gpu.ComputePipeline{g.pipeClear, g.pipeSim, g.pipeSpawn, g.pipePack, g.pipeKeys, g.pipeSort, g.pipeCompactInit, g.pipeCompactStep} {
		errs = append(errs, p.Close())
	}
	errs = append(errs, g.layout.Close(), g.sortLay.Close())
	return errors.Join(errs...)
}

func gpuSimGroups(n int) uint32 {
	return uint32((n + gpuSimWorkgroup - 1) / gpuSimWorkgroup)
}
