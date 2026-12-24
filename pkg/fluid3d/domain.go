package fluid3d

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
)

const (
	// pressureSOROmega is the over-relaxation factor for red-black Gauss-Seidel pressure projection.
	pressureSOROmega float32 = 1.4
	// parallelCellThreshold is the minimum total cell count before slab workers are spawned.
	parallelCellThreshold = 16384
	// minCellsPerWorker caps parallelism on medium grids so synchronization never dominates math.
	minCellsPerWorker = 32768
	// minScalarThreshold zeros subnormal / negligible scalar tails after decay for bit-clean grids.
	minScalarThreshold float32 = 1e-7
)

type fluidJobKind uint8

const (
	jobNone fluidJobKind = iota
	jobAdvectVelX
	jobAdvectVelY
	jobAdvectVelZ
	jobBuoyancy
	jobVortPass1
	jobVortPass2
	jobVortApply
	jobDivInit
	jobPressureRBGS
	jobGradXY
	jobGradZ
	jobAdvectScalars
	jobDecay
	jobBurn
)

type fluidStepPool struct {
	workers   int
	active    int
	kind      fluidJobKind
	zCount    int
	dt        float32
	wakeCh    []chan bool
	doneCh    chan struct{}
	rbCh      []chan struct{}
	rbArrived atomic.Int32
	wg        sync.WaitGroup
}

// Snapshot is an immutable deep copy of a Domain's simulation state at a specific step,
// used for deterministic checkpointing and timeline seeking.
type Snapshot struct {
	Step        int
	Density     []float32
	Temperature []float32
	VelX        []float32
	VelY        []float32
	VelZ        []float32
	// Fuel and Flame are nil unless the domain's Config.FireEnabled.
	Fuel  []float32
	Flame []float32
}

// Domain holds the grids and scratch buffers for a deterministic fixed-step 3D gas simulation.
type Domain struct {
	// Workers controls deterministic Z-slab CPU parallelism (initialized from Config.Workers).
	// Zero uses GOMAXPROCS automatically on large grids; 1 forces single-threaded execution;
	// values > 1 run up to Workers parallel Z-slab workers with bit-identical results.
	Workers int

	cfg Config
	nx  int
	ny  int
	nz  int
	n   int

	dx, dy, dz          float32
	invDx, invDy, invDz float32
	ax, ay, az          float32
	cellH               float32
	subDt               float32
	stepCount           int

	// Cell-centered scalar fields (size nx * ny * nz).
	density  []float32
	density2 []float32
	temp     []float32
	temp2    []float32
	// Fuel and flame are allocated only when cfg.FireEnabled; flame is rewritten by every burn pass.
	fuel  []float32
	fuel2 []float32
	flame []float32

	// MAC staggered velocity faces:
	// velX: (nx+1) * ny * nz
	// velY: nx * (ny+1) * nz
	// velZ: nx * ny * (nz+1)
	velX, velX2 []float32
	velY, velY2 []float32
	velZ, velZ2 []float32

	// Scratch buffers for pressure projection and vorticity confinement (size nx * ny * nz).
	div      []float32
	pressure []float32
	vortX    []float32
	vortY    []float32
	vortZ    []float32
	vortMag  []float32
	lightTau []float32

	// Solid obstacle masks and moving solid MAC face velocities (allocated lazily when obstacles exist).
	hasSolid        bool
	staticCellSolid []bool
	dynCellSolid    []bool
	cellSolid       []bool
	uSolid          []bool
	vSolid          []bool
	wSolid          []bool
	uSolidVel       []float32
	vSolidVel       []float32
	wSolidVel       []float32
	dynObstacles    []Obstacle

	pool fluidStepPool
}

// NewDomain validates cfg and allocates a zero-initialized simulation Domain.
func NewDomain(cfg Config) (*Domain, error) {
	norm, err := cfg.Validate()
	if err != nil {
		return nil, err
	}
	nx, ny, nz := norm.NX, norm.NY, norm.NZ
	n := nx * ny * nz
	dx := norm.Size[0] / float32(nx)
	dy := norm.Size[1] / float32(ny)
	dz := norm.Size[2] / float32(nz)
	invDx := 1 / dx
	invDy := 1 / dy
	invDz := 1 / dz
	cellH := dx
	if dy < cellH {
		cellH = dy
	}
	if dz < cellH {
		cellH = dz
	}
	subDt := 1 / float32(norm.StepRate*float32(norm.Substeps))

	uLen := (nx + 1) * ny * nz
	vLen := nx * (ny + 1) * nz
	wLen := nx * ny * (nz + 1)

	d := &Domain{
		Workers:  norm.Workers,
		cfg:      norm,
		nx:       nx,
		ny:       ny,
		nz:       nz,
		n:        n,
		dx:       dx,
		dy:       dy,
		dz:       dz,
		invDx:    invDx,
		invDy:    invDy,
		invDz:    invDz,
		ax:       float32(invDx * invDx),
		ay:       float32(invDy * invDy),
		az:       float32(invDz * invDz),
		cellH:    cellH,
		subDt:    subDt,
		density:  make([]float32, n),
		density2: make([]float32, n),
		temp:     make([]float32, n),
		temp2:    make([]float32, n),
		velX:     make([]float32, uLen),
		velX2:    make([]float32, uLen),
		velY:     make([]float32, vLen),
		velY2:    make([]float32, vLen),
		velZ:     make([]float32, wLen),
		velZ2:    make([]float32, wLen),
		div:      make([]float32, n),
		pressure: make([]float32, n),
		vortX:    make([]float32, n),
		vortY:    make([]float32, n),
		vortZ:    make([]float32, n),
		vortMag:  make([]float32, n),
		lightTau: make([]float32, n),
	}
	if norm.FireEnabled() {
		d.fuel = make([]float32, n)
		d.fuel2 = make([]float32, n)
		d.flame = make([]float32, n)
	}
	if len(norm.Obstacles) > 0 {
		if err := d.initStaticObstacles(norm.Obstacles); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// Config returns the normalized configuration used by d.
func (d *Domain) Config() Config { return d.cfg }

// Dims returns the grid resolution (NX, NY, NZ).
func (d *Domain) Dims() (nx, ny, nz int) { return d.nx, d.ny, d.nz }

// StepCount returns how many fixed steps d has advanced since creation or Reset.
func (d *Domain) StepCount() int { return d.stepCount }

// Time returns the simulated elapsed time in seconds (StepCount / StepRate).
func (d *Domain) Time() float64 {
	return float64(d.stepCount) / float64(d.cfg.StepRate)
}

// Density returns the live cell-centered smoke density grid (length NX*NY*NZ, indexed i + NX*(j + NY*k)).
func (d *Domain) Density() []float32 { return d.density }

// Temperature returns the live cell-centered temperature grid (length NX*NY*NZ).
func (d *Domain) Temperature() []float32 { return d.temp }

// Fuel returns the live cell-centered fuel grid (length NX*NY*NZ), or nil unless Config.FireEnabled.
func (d *Domain) Fuel() []float32 { return d.fuel }

// Flame returns the live cell-centered flame grid (length NX*NY*NZ), or nil unless Config.FireEnabled.
// Each value is the fraction of the maximum burn (ReactionSpeed * dt) its cell reached in the last substep, in [0, 1].
func (d *Domain) Flame() []float32 { return d.flame }

// VelX returns the MAC X-face velocity grid (length (NX+1)*NY*NZ, indexed i + (NX+1)*(j + NY*k)).
func (d *Domain) VelX() []float32 { return d.velX }

// VelY returns the MAC Y-face velocity grid (length NX*(NY+1)*NZ, indexed i + NX*(j + (NY+1)*k)).
func (d *Domain) VelY() []float32 { return d.velY }

// VelZ returns the MAC Z-face velocity grid (length NX*NY*(NZ+1), indexed i + NX*(j + NY*k)).
func (d *Domain) VelZ() []float32 { return d.velZ }

// Reset clears all simulation fields and resets StepCount to zero without reallocating grids.
func (d *Domain) Reset() {
	clear(d.density)
	clear(d.density2)
	clear(d.temp)
	clear(d.temp2)
	clear(d.fuel)
	clear(d.fuel2)
	clear(d.flame)
	clear(d.velX)
	clear(d.velX2)
	clear(d.velY)
	clear(d.velY2)
	clear(d.velZ)
	clear(d.velZ2)
	clear(d.div)
	clear(d.pressure)
	d.stepCount = 0
	if len(d.dynObstacles) > 0 || d.hasSolid {
		d.dynObstacles = d.dynObstacles[:0]
		if d.dynCellSolid != nil {
			clear(d.dynCellSolid)
		}
		if d.staticCellSolid != nil {
			copy(d.cellSolid, d.staticCellSolid)
			anyStatic := false
			for _, s := range d.staticCellSolid {
				if s {
					anyStatic = true
					break
				}
			}
			d.hasSolid = anyStatic
			if anyStatic {
				d.rebuildSolidFaces(nil)
			} else {
				clear(d.uSolid)
				clear(d.vSolid)
				clear(d.wSolid)
				clear(d.uSolidVel)
				clear(d.vSolidVel)
				clear(d.wSolidVel)
			}
		} else {
			d.hasSolid = false
		}
		d.enforceVelocityBoundaries()
	}
}

// Snapshot returns a deep copy of d's current simulation fields and step count.
func (d *Domain) Snapshot() Snapshot {
	dup := func(src []float32) []float32 {
		if src == nil {
			return nil
		}
		out := make([]float32, len(src))
		copy(out, src)
		return out
	}
	return Snapshot{
		Step:        d.stepCount,
		Density:     dup(d.density),
		Temperature: dup(d.temp),
		VelX:        dup(d.velX),
		VelY:        dup(d.velY),
		VelZ:        dup(d.velZ),
		Fuel:        dup(d.fuel),
		Flame:       dup(d.flame),
	}
}

// Restore loads a Snapshot produced by a domain with matching dimensions.
func (d *Domain) Restore(s Snapshot) bool {
	if s.Step < 0 ||
		len(s.Density) != len(d.density) ||
		len(s.Temperature) != len(d.temp) ||
		len(s.VelX) != len(d.velX) ||
		len(s.VelY) != len(d.velY) ||
		len(s.VelZ) != len(d.velZ) ||
		len(s.Fuel) != len(d.fuel) ||
		len(s.Flame) != len(d.flame) {
		return false
	}
	copy(d.density, s.Density)
	copy(d.temp, s.Temperature)
	copy(d.velX, s.VelX)
	copy(d.velY, s.VelY)
	copy(d.velZ, s.VelZ)
	copy(d.fuel, s.Fuel)
	copy(d.flame, s.Flame)
	clear(d.pressure)
	d.stepCount = s.Step
	return true
}

// Hash computes a deterministic 64-bit FNV-1a digest of the grid dimensions, step count,
// density, temperature, and MAC velocity grids using canonical IEEE-754 float32 bits,
// followed by the fuel and flame grids when Config.FireEnabled.
func (d *Domain) Hash() uint64 {
	h := detmath.NewHasher()
	h.WriteString("fluid3d.Domain.v1")
	h.WriteInt(d.nx)
	h.WriteInt(d.ny)
	h.WriteInt(d.nz)
	h.WriteInt(d.stepCount)
	for _, v := range d.density {
		h.WriteFloat32(v)
	}
	for _, v := range d.temp {
		h.WriteFloat32(v)
	}
	for _, v := range d.velX {
		h.WriteFloat32(v)
	}
	for _, v := range d.velY {
		h.WriteFloat32(v)
	}
	for _, v := range d.velZ {
		h.WriteFloat32(v)
	}
	for _, v := range d.fuel {
		h.WriteFloat32(v)
	}
	for _, v := range d.flame {
		h.WriteFloat32(v)
	}
	return h.Sum64()
}

// Step advances the fluid simulation by one fixed step (1 / StepRate seconds),
// injecting any active sources during each substep.
func (d *Domain) Step(sources ...Source) {
	d.beginStepWorkers()
	defer d.endStepWorkers()

	for sub := 0; sub < d.cfg.Substeps; sub++ {
		subIndex := uint64(d.stepCount*d.cfg.Substeps + sub)
		d.advectVelocity(d.subDt)
		if len(sources) > 0 {
			d.injectSources(sources, d.subDt, subIndex, false)
		}
		if d.cfg.Buoyancy != 0 || d.cfg.HeatBuoyancy != 0 {
			d.applyBuoyancy(d.subDt)
		}
		if d.cfg.Vorticity > 0 {
			d.applyVorticityConfinement(d.subDt)
		}
		d.enforceVelocityBoundaries()
		d.projectPressure()
		d.advectScalars(d.subDt)
		if d.cfg.Dissipation > 0 || d.cfg.Cooling > 0 {
			d.applyDecay(d.subDt)
		}
		if d.fuel != nil {
			d.dispatchZ(d.nz, jobBurn, d.subDt)
		}
		// Advection, decay and burning lower the cells a replace source just set, so hold them again; without replace sources this pass does nothing and existing configs stay bit-identical.
		if hasReplaceSource(sources) {
			d.injectSources(sources, d.subDt, subIndex, true)
		}
	}
	d.stepCount++
}

func (d *Domain) cellIdx(i, j, k int) int { return i + d.nx*(j+d.ny*k) }
func (d *Domain) uIdx(i, j, k int) int    { return i + (d.nx+1)*(j+d.ny*k) }
func (d *Domain) vIdx(i, j, k int) int    { return i + d.nx*(j+(d.ny+1)*k) }
func (d *Domain) wIdx(i, j, k int) int    { return i + d.nx*(j+d.ny*k) }

func (d *Domain) beginStepWorkers() {
	if d.Workers == 1 || d.nz < 2 || runtime.GOARCH == "wasm" {
		d.pool.workers = 1
		return
	}
	var workers int
	if d.Workers > 1 {
		maxW := max(64, runtime.GOMAXPROCS(0)*2)
		workers = min(d.Workers, maxW, d.nz)
	} else {
		workers = runtime.GOMAXPROCS(0)
		if d.n < parallelCellThreshold || workers <= 1 {
			d.pool.workers = 1
			return
		}
		if maxW := d.n / minCellsPerWorker; maxW < workers {
			workers = maxW
		}
		if workers > d.nz {
			workers = d.nz
		}
	}
	if workers <= 1 {
		d.pool.workers = 1
		return
	}
	if len(d.pool.wakeCh) < workers {
		d.pool.wakeCh = make([]chan bool, workers)
		d.pool.rbCh = make([]chan struct{}, workers)
		for i := range workers {
			d.pool.wakeCh[i] = make(chan bool, 1)
			d.pool.rbCh[i] = make(chan struct{}, 1)
		}
		d.pool.doneCh = make(chan struct{}, workers)
	}
	d.pool.workers = workers
	d.pool.wg.Add(workers - 1)
	for id := 1; id < workers; id++ {
		go stepWorkerLoop(d, id)
	}
}

func (d *Domain) endStepWorkers() {
	workers := d.pool.workers
	if workers <= 1 {
		return
	}
	for id := 1; id < workers; id++ {
		d.pool.wakeCh[id] <- false
	}
	d.pool.wg.Wait()
	d.pool.workers = 1
}

func stepWorkerLoop(d *Domain, id int) {
	defer d.pool.wg.Done()
	wake := d.pool.wakeCh[id]
	for <-wake {
		if id < d.pool.active {
			k0, k1 := slabRange(d.pool.zCount, d.pool.active, id)
			d.execJob(d.pool.kind, k0, k1, d.pool.active, id)
		}
		d.pool.doneCh <- struct{}{}
	}
}

func slabRange(zCount, workers, id int) (int, int) {
	base := zCount / workers
	rem := zCount % workers
	if id < rem {
		k0 := id * (base + 1)
		return k0, k0 + base + 1
	}
	k0 := rem*(base+1) + (id-rem)*base
	return k0, k0 + base
}

func (d *Domain) dispatchZ(zCount int, kind fluidJobKind, dt float32) {
	workers := d.pool.workers
	if workers <= 1 || zCount < 2 {
		d.pool.dt = dt
		d.execJob(kind, 0, zCount, 1, 0)
		return
	}
	active := workers
	if active > zCount {
		active = zCount
	}
	d.pool.kind = kind
	d.pool.zCount = zCount
	d.pool.dt = dt
	d.pool.active = active
	if kind == jobPressureRBGS {
		d.pool.rbArrived.Store(0)
	}
	for id := 1; id < workers; id++ {
		d.pool.wakeCh[id] <- true
	}

	k0, k1 := slabRange(zCount, active, 0)
	d.execJob(kind, k0, k1, active, 0)

	for id := 1; id < workers; id++ {
		<-d.pool.doneCh
	}
}

func (d *Domain) rbBarrier(active, id int) {
	if active <= 1 {
		return
	}
	if int(d.pool.rbArrived.Add(1)) == active {
		d.pool.rbArrived.Store(0)
		for w := 0; w < active; w++ {
			if w != id {
				d.pool.rbCh[w] <- struct{}{}
			}
		}
		return
	}
	<-d.pool.rbCh[id]
}

func (d *Domain) execJob(kind fluidJobKind, k0, k1, active, id int) {
	switch kind {
	case jobAdvectVelX:
		d.execAdvectVelX(k0, k1, d.pool.dt)
	case jobAdvectVelY:
		d.execAdvectVelY(k0, k1, d.pool.dt)
	case jobAdvectVelZ:
		d.execAdvectVelZ(k0, k1, d.pool.dt)
	case jobBuoyancy:
		d.execBuoyancy(k0, k1, d.pool.dt)
	case jobVortPass1:
		d.execVortPass1(k0, k1)
	case jobVortPass2:
		d.execVortPass2(k0, k1, d.pool.dt)
	case jobVortApply:
		d.execVortApply(k0, k1)
	case jobDivInit:
		d.execDivInit(k0, k1)
	case jobPressureRBGS:
		d.execPressureRBGS(k0, k1, active, id)
	case jobGradXY:
		d.execGradXY(k0, k1)
	case jobGradZ:
		d.execGradZ(k0, k1)
	case jobAdvectScalars:
		d.execAdvectScalars(k0, k1, d.pool.dt)
	case jobDecay:
		d.execDecay(k0, k1, d.pool.dt)
	case jobBurn:
		d.execBurn(k0, k1, d.pool.dt)
	}
}

// hasReplaceSource reports whether any source uses EmitReplace.
func hasReplaceSource(sources []Source) bool {
	for i := range sources {
		if sources[i].Mode == EmitReplace {
			return true
		}
	}
	return false
}

// injectSources writes sources into the grids. With holdOnly it only raises the density and temperature of EmitReplace sources' cells, leaving velocity and other sources alone.
func (d *Domain) injectSources(sources []Source, dt float32, subIndex uint64, holdOnly bool) {
	nx, ny, nz := d.nx, d.ny, d.nz
	invNX := 1 / float32(nx)
	invNY := 1 / float32(ny)
	invNZ := 1 / float32(nz)

	for sIdx := range sources {
		src := sources[sIdx]
		if !isFinite32(src.Rate) || src.Rate < 0 {
			continue
		}
		if !isFinite32(src.Temperature) || src.Temperature < 0 {
			continue
		}
		if !isFinite32(src.Velocity[0]) || !isFinite32(src.Velocity[1]) || !isFinite32(src.Velocity[2]) {
			continue
		}
		if src.Mode > EmitReplace {
			continue
		}
		fuelRate := src.Fuel
		if holdOnly || d.fuel == nil || !isFinite32(fuelRate) || fuelRate < 0 {
			fuelRate = 0
		}
		replace := src.Mode == EmitReplace
		if holdOnly && (!replace || (src.Density == 0 && src.Temperature == 0)) {
			continue
		}
		if replace && (!isFinite32(src.Density) || src.Density < 0) {
			continue
		}
		if !replace && src.Rate == 0 && src.Temperature == 0 && src.Velocity == ([3]float32{}) && fuelRate == 0 {
			continue
		}
		if replace && src.Density == 0 && src.Temperature == 0 && src.Velocity == ([3]float32{}) && fuelRate == 0 {
			continue
		}
		var mask []float32
		if src.Shape == SourceMask {
			if len(src.Mask) != d.n {
				continue
			}
			mask = src.Mask
		}
		m := src.DomainToSource
		if mask == nil && !isFiniteMat4(m) {
			continue
		}
		if isZeroMat4(m) {
			m = identityMat4()
		}
		// Compute tight cell AABB if DomainToSource is invertible, else scan all cells.
		i0, i1 := 0, nx
		j0, j1 := 0, ny
		k0, k1 := 0, nz
		if inv, ok := invertMat4(m); ok && mask == nil {
			minX, minY, minZ := float32(1e30), float32(1e30), float32(1e30)
			maxX, maxY, maxZ := float32(-1e30), float32(-1e30), float32(-1e30)
			for cx := -1; cx <= 1; cx += 2 {
				for cy := -1; cy <= 1; cy += 2 {
					for cz := -1; cz <= 1; cz += 2 {
						px, py, pz := transformPointMat4(inv, float32(cx)*0.5, float32(cy)*0.5, float32(cz)*0.5)
						if px < minX {
							minX = px
						}
						if px > maxX {
							maxX = px
						}
						if py < minY {
							minY = py
						}
						if py > maxY {
							maxY = py
						}
						if pz < minZ {
							minZ = pz
						}
						if pz > maxZ {
							maxZ = pz
						}
					}
				}
			}
			i0 = boundCellFloor(float64(minX+0.5)*float64(nx), nx)
			i1 = boundCellCeil(float64(maxX+0.5)*float64(nx), nx)
			j0 = boundCellFloor(float64(minY+0.5)*float64(ny), ny)
			j1 = boundCellCeil(float64(maxY+0.5)*float64(ny), ny)
			k0 = boundCellFloor(float64(minZ+0.5)*float64(nz), nz)
			k1 = boundCellCeil(float64(maxZ+0.5)*float64(nz), nz)
		}
		if i0 >= i1 || j0 >= j1 || k0 >= k1 {
			continue
		}

		rateDt := float32(src.Rate * dt)
		fuelDt := float32(fuelRate * dt)
		// Blend temperature and velocity smoothly toward the source's target values at a rate
		// invariant to substeps: alpha = (k*dt)/(1 + k*dt).
		heatRate := float32(60.0 * dt)
		heatAlpha := heatRate / (1 + heatRate)
		velRate := float32(10.0 * dt)
		velAlpha := velRate / (1 + velRate)
		// Seeded curl perturbation breaks symmetry in centered plumes when vorticity is enabled.
		jitterAmp := float32(float32(d.cfg.Vorticity*3.0) * dt)
		if src.NoJitter {
			jitterAmp = 0
		}

		for k := k0; k < k1; k++ {
			pz := float32((float32(k)+0.5)*invNZ) - 0.5
			for j := j0; j < j1; j++ {
				py := float32((float32(j)+0.5)*invNY) - 0.5
				rowOff := d.nx * (j + d.ny*k)
				for i := i0; i < i1; i++ {
					idx := rowOff + i
					if d.hasSolid && d.cellSolid[idx] {
						continue
					}
					var falloff float32
					if mask != nil {
						falloff = maskWeight(mask[idx])
					} else {
						px := float32((float32(i)+0.5)*invNX) - 0.5
						qx, qy, qz := transformPointMat4(m, px, py, pz)
						falloff = sourceFalloff(src.Shape, qx, qy, qz)
					}
					if !(falloff > 0) {
						continue
					}
					if replace {
						if target := float32(src.Density * falloff); target > d.density[idx] {
							d.density[idx] = target
						}
					} else if rateDt > 0 {
						d.density[idx] = d.density[idx] + float32(rateDt*falloff)
					}
					if fuelDt > 0 {
						d.fuel[idx] = d.fuel[idx] + float32(fuelDt*falloff)
					}
					if src.Temperature > 0 {
						targetT := float32(src.Temperature * falloff)
						curT := d.temp[idx]
						if targetT > curT {
							if replace {
								d.temp[idx] = targetT
							} else {
								d.temp[idx] = curT + float32(heatAlpha*(targetT-curT))
							}
						}
					}
					if holdOnly {
						continue
					}
					var jx, jy, jz float32
					if jitterAmp > 0 {
						jx, jy, jz = seededCellJitter(d.cfg.Seed, subIndex, uint64(sIdx), i, j, k)
						scale := float32(jitterAmp * falloff)
						jx = float32(jx * scale)
						jy = float32(jy * scale)
						jz = float32(jz * scale)
					}
					va := float32(velAlpha * falloff)
					if src.Velocity[0] != 0 || jx != 0 {
						u0 := d.uIdx(i, j, k)
						delta := float32(va*src.Velocity[0]) + jx
						half := float32(delta * 0.5)
						if !d.hasSolid || !d.uSolid[u0] {
							d.velX[u0] = d.velX[u0] + half
						}
						if !d.hasSolid || !d.uSolid[u0+1] {
							d.velX[u0+1] = d.velX[u0+1] + half
						}
					}
					if src.Velocity[1] != 0 || jy != 0 {
						v0 := d.vIdx(i, j, k)
						delta := float32(va*src.Velocity[1]) + jy
						half := float32(delta * 0.5)
						if !d.hasSolid || !d.vSolid[v0] {
							d.velY[v0] = d.velY[v0] + half
						}
						if !d.hasSolid || !d.vSolid[v0+d.nx] {
							d.velY[v0+d.nx] = d.velY[v0+d.nx] + half
						}
					}
					if src.Velocity[2] != 0 || jz != 0 {
						w0 := d.wIdx(i, j, k)
						delta := float32(va*src.Velocity[2]) + jz
						half := float32(delta * 0.5)
						if !d.hasSolid || !d.wSolid[w0] {
							d.velZ[w0] = d.velZ[w0] + half
						}
						if !d.hasSolid || !d.wSolid[w0+d.nx*d.ny] {
							d.velZ[w0+d.nx*d.ny] = d.velZ[w0+d.nx*d.ny] + half
						}
					}
				}
			}
		}
	}
}

// maskWeight clamps a SourceMask cell weight to [0, 1], treating NaN as 0.
func maskWeight(w float32) float32 {
	if !(w > 0) {
		return 0
	}
	if w > 1 {
		return 1
	}
	return w
}

func sourceFalloff(shape SourceShape, qx, qy, qz float32) float32 {
	switch shape {
	case SourceBox:
		ax := abs32(qx)
		ay := abs32(qy)
		az := abs32(qz)
		if ax >= 0.5 || ay >= 0.5 || az >= 0.5 {
			return 0
		}
		m := ax
		if ay > m {
			m = ay
		}
		if az > m {
			m = az
		}
		// Smooth edge over outer 20% of half-extent to avoid sharp voxel stair-stepping.
		dist := 0.5 - m
		if dist >= 0.1 {
			return 1
		}
		t := clamp32(float32(dist*10), 0, 1)
		return float32(float32(t*t) * (3 - float32(2*t)))
	default: // SourceSphere
		sx := float32(qx * 2)
		sy := float32(qy * 2)
		sz := float32(qz * 2)
		r2 := float32(float32(sx*sx)+float32(sy*sy)) + float32(sz*sz)
		if r2 >= 1 {
			return 0
		}
		// Flat-top core (r <= 0.6) with smooth cubic edge fade over [0.6, 1.0].
		if r2 <= 0.36 {
			return 1
		}
		t := clamp32(float32((1-r2)*1.5625), 0, 1) // 1 / 0.64 = 1.5625
		return float32(float32(t*t) * (3 - float32(2*t)))
	}
}

func seededCellJitter(seed, subIndex, srcIdx uint64, i, j, k int) (float32, float32, float32) {
	base := seed ^
		(subIndex * 0x9e3779b97f4a7c15) ^
		(srcIdx * 0xbf58476d1ce4e5b9) ^
		(uint64(i) * 0x94d049bb133111eb) ^
		(uint64(j) * 0xd6e8feb86659fd93) ^
		(uint64(k) * 0xa5a3564e27f8862d)
	h0 := splitMix64(base + 1)
	h1 := splitMix64(base + 2)
	h2 := splitMix64(base + 3)
	toUnit := func(h uint64) float32 {
		// Map top 24 bits deterministically to [-1, 1].
		u := float32(h>>40) / float32(1<<24)
		return float32(u*2) - 1
	}
	return toUnit(h0), float32(toUnit(h1) * 0.25), toUnit(h2)
}

func splitMix64(x uint64) uint64 {
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	return x ^ (x >> 31)
}

func (d *Domain) applyBuoyancy(dt float32) {
	d.dispatchZ(d.nz, jobBuoyancy, dt)
}

func (d *Domain) execBuoyancy(k0, k1 int, dt float32) {
	nx, ny := d.nx, d.ny
	bDens := float32(d.cfg.Buoyancy * float32(0.5*dt))
	bTemp := float32(d.cfg.HeatBuoyancy * float32(0.5*dt))
	dens := d.density
	temp := d.temp
	velY := d.velY
	for k := k0; k < k1; k++ {
		for j := 1; j < ny; j++ {
			cRow0 := nx * ((j - 1) + ny*k)
			cRow1 := cRow0 + nx
			vRow := nx * (j + (ny+1)*k)
			d0 := dens[cRow0 : cRow0+nx]
			d1 := dens[cRow1 : cRow1+nx]
			t0 := temp[cRow0 : cRow0+nx]
			t1 := temp[cRow1 : cRow1+nx]
			vy := velY[vRow : vRow+nx]
			for i := 0; i < nx; i++ {
				if d.hasSolid && d.vSolid[vRow+i] {
					continue
				}
				densSum := d0[i] + d1[i]
				tempSum := t0[i] + t1[i]
				acc := float32(bDens*densSum) + float32(bTemp*tempSum)
				vy[i] = vy[i] + acc
			}
		}
	}
}

func (d *Domain) applyVorticityConfinement(dt float32) {
	if d.nx < 3 || d.ny < 3 || d.nz < 3 {
		return
	}
	d.dispatchZ(d.nz, jobVortPass1, dt)
	d.dispatchZ(d.nz, jobVortPass2, dt)
	d.dispatchZ(d.nz, jobVortApply, dt)
}

func (d *Domain) execVortPass1(k0, k1 int) {
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	nx1 := nx + 1
	ny1 := ny + 1
	inv2Dx := float32(0.5 * d.invDx)
	inv2Dy := float32(0.5 * d.invDy)
	inv2Dz := float32(0.5 * d.invDz)
	velX, velY, velZ := d.velX, d.velY, d.velZ
	vortX, vortY, vortZ, vortMag := d.vortX, d.vortY, d.vortZ, d.vortMag

	for k := k0; k < k1; k++ {
		if k == 0 || k == nz-1 {
			base := k * plane
			clear(vortX[base : base+plane])
			clear(vortY[base : base+plane])
			clear(vortZ[base : base+plane])
			clear(vortMag[base : base+plane])
			continue
		}
		// j == 0 and j == ny-1 rows
		base0 := k * plane
		clear(vortX[base0 : base0+nx])
		clear(vortY[base0 : base0+nx])
		clear(vortZ[base0 : base0+nx])
		clear(vortMag[base0 : base0+nx])
		baseLast := base0 + (ny-1)*nx
		clear(vortX[baseLast : baseLast+nx])
		clear(vortY[baseLast : baseLast+nx])
		clear(vortZ[baseLast : baseLast+nx])
		clear(vortMag[baseLast : baseLast+nx])

		for j := 1; j < ny-1; j++ {
			row := base0 + j*nx
			vortX[row], vortY[row], vortZ[row], vortMag[row] = 0, 0, 0, 0
			vortX[row+nx-1], vortY[row+nx-1], vortZ[row+nx-1], vortMag[row+nx-1] = 0, 0, 0, 0

			// Precompute neighbor row bases for cellU, cellV, cellW.
			uRowJm := nx1 * ((j - 1) + ny*k)
			uRowJp := nx1 * ((j + 1) + ny*k)
			uRowKm := nx1 * (j + ny*(k-1))
			uRowKp := nx1 * (j + ny*(k+1))

			vRowK := nx * (j + ny1*k)
			vRowKm := nx * (j + ny1*(k-1))
			vRowKp := nx * (j + ny1*(k+1))

			wRowK := row
			wRowJm := row - nx
			wRowJp := row + nx

			for i := 1; i < nx-1; i++ {
				idx := row + i
				if d.hasSolid && d.cellSolid[idx] {
					vortX[idx], vortY[idx], vortZ[idx], vortMag[idx] = 0, 0, 0, 0
					continue
				}
				wJp := float32((velZ[wRowJp+i] + velZ[wRowJp+i+plane]) * 0.5)
				wJm := float32((velZ[wRowJm+i] + velZ[wRowJm+i+plane]) * 0.5)
				dwDy := float32((wJp - wJm) * inv2Dy)

				vKp := float32((velY[vRowKp+i] + velY[vRowKp+i+nx]) * 0.5)
				vKm := float32((velY[vRowKm+i] + velY[vRowKm+i+nx]) * 0.5)
				dvDz := float32((vKp - vKm) * inv2Dz)

				uKp := float32((velX[uRowKp+i] + velX[uRowKp+i+1]) * 0.5)
				uKm := float32((velX[uRowKm+i] + velX[uRowKm+i+1]) * 0.5)
				duDz := float32((uKp - uKm) * inv2Dz)

				wIp := float32((velZ[wRowK+i+1] + velZ[wRowK+i+1+plane]) * 0.5)
				wIm := float32((velZ[wRowK+i-1] + velZ[wRowK+i-1+plane]) * 0.5)
				dwDx := float32((wIp - wIm) * inv2Dx)

				vIp := float32((velY[vRowK+i+1] + velY[vRowK+i+1+nx]) * 0.5)
				vIm := float32((velY[vRowK+i-1] + velY[vRowK+i-1+nx]) * 0.5)
				dvDx := float32((vIp - vIm) * inv2Dx)

				uJp := float32((velX[uRowJp+i] + velX[uRowJp+i+1]) * 0.5)
				uJm := float32((velX[uRowJm+i] + velX[uRowJm+i+1]) * 0.5)
				duDy := float32((uJp - uJm) * inv2Dy)

				wx := dwDy - dvDz
				wy := duDz - dwDx
				wz := dvDx - duDy
				vortX[idx] = wx
				vortY[idx] = wy
				vortZ[idx] = wz
				if wx == 0 && wy == 0 && wz == 0 {
					vortMag[idx] = 0
				} else {
					magSq := float32(float32(wx*wx)+float32(wy*wy)) + float32(wz*wz)
					vortMag[idx] = sqrt32(magSq)
				}
			}
		}
	}
}

func (d *Domain) execVortPass2(k0, k1 int, dt float32) {
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	inv2Dx := float32(0.5 * d.invDx)
	inv2Dy := float32(0.5 * d.invDy)
	inv2Dz := float32(0.5 * d.invDz)
	coeff := float32(float32(float32(d.cfg.Vorticity*10.0)*d.cellH) * dt)
	vortX, vortY, vortZ, vortMag := d.vortX, d.vortY, d.vortZ, d.vortMag
	div, pressure, lightTau := d.div, d.pressure, d.lightTau

	for k := k0; k < k1; k++ {
		base := k * plane
		if k == 0 || k == nz-1 {
			clear(div[base : base+plane])
			clear(pressure[base : base+plane])
			clear(lightTau[base : base+plane])
			continue
		}
		clear(div[base : base+nx])
		clear(pressure[base : base+nx])
		clear(lightTau[base : base+nx])
		baseLast := base + (ny-1)*nx
		clear(div[baseLast : baseLast+nx])
		clear(pressure[baseLast : baseLast+nx])
		clear(lightTau[baseLast : baseLast+nx])

		for j := 1; j < ny-1; j++ {
			row := base + j*nx
			div[row], pressure[row], lightTau[row] = 0, 0, 0
			div[row+nx-1], pressure[row+nx-1], lightTau[row+nx-1] = 0, 0, 0
			for i := 1; i < nx-1; i++ {
				idx := row + i
				if d.hasSolid && d.cellSolid[idx] {
					div[idx] = 0
					pressure[idx] = 0
					lightTau[idx] = 0
					continue
				}
				gx := float32((vortMag[idx+1] - vortMag[idx-1]) * inv2Dx)
				gy := float32((vortMag[idx+nx] - vortMag[idx-nx]) * inv2Dy)
				gz := float32((vortMag[idx+plane] - vortMag[idx-plane]) * inv2Dz)
				if gx == 0 && gy == 0 && gz == 0 {
					div[idx] = 0
					pressure[idx] = 0
					lightTau[idx] = 0
					continue
				}
				gLen := sqrt32(float32(float32(gx*gx)+float32(gy*gy))+float32(gz*gz)) + 1e-5
				invLen := 1 / gLen
				nxv := float32(gx * invLen)
				nyv := float32(gy * invLen)
				nzv := float32(gz * invLen)

				wx, wy, wz := vortX[idx], vortY[idx], vortZ[idx]
				fx := float32(nyv*wz) - float32(nzv*wy)
				fy := float32(nzv*wx) - float32(nxv*wz)
				fz := float32(nxv*wy) - float32(nyv*wx)
				div[idx] = float32(fx * coeff)
				pressure[idx] = float32(fy * coeff)
				lightTau[idx] = float32(fz * coeff)
			}
		}
	}
}

func (d *Domain) execVortApply(k0, k1 int) {
	nx, ny := d.nx, d.ny
	velX, velY, velZ := d.velX, d.velY, d.velZ
	div, pressure, lightTau := d.div, d.pressure, d.lightTau
	for k := k0; k < k1; k++ {
		for j := 0; j < ny; j++ {
			cRow := nx * (j + ny*k)
			uRow := (nx + 1) * (j + ny*k)
			for i := 1; i < nx; i++ {
				if !d.hasSolid || !d.uSolid[uRow+i] {
					velX[uRow+i] = velX[uRow+i] + float32((div[cRow+i-1]+div[cRow+i])*0.5)
				}
			}
			if j > 0 {
				cRowPrev := cRow - nx
				vRow := nx * (j + (ny+1)*k)
				for i := 0; i < nx; i++ {
					if !d.hasSolid || !d.vSolid[vRow+i] {
						velY[vRow+i] = velY[vRow+i] + float32((pressure[cRowPrev+i]+pressure[cRow+i])*0.5)
					}
				}
			}
			if k > 0 {
				cRowPrev := nx * (j + ny*(k-1))
				wRow := cRow
				for i := 0; i < nx; i++ {
					if !d.hasSolid || !d.wSolid[wRow+i] {
						velZ[wRow+i] = velZ[wRow+i] + float32((lightTau[cRowPrev+i]+lightTau[cRow+i])*0.5)
					}
				}
			}
		}
	}
}

func (d *Domain) enforceVelocityBoundaries() {
	nx, ny, nz := d.nx, d.ny, d.nz
	if d.cfg.Boundary == BoundaryClosed {
		// Zero normal velocity on X walls.
		for k := 0; k < nz; k++ {
			for j := 0; j < ny; j++ {
				uRow := (nx + 1) * (j + ny*k)
				d.velX[uRow] = 0
				d.velX[uRow+nx] = 0
			}
		}
		// Zero normal velocity on Y walls.
		for k := 0; k < nz; k++ {
			vBottom := nx * (0 + (ny+1)*k)
			vTop := nx * (ny + (ny+1)*k)
			for i := 0; i < nx; i++ {
				d.velY[vBottom+i] = 0
				d.velY[vTop+i] = 0
			}
		}
		// Zero normal velocity on Z walls.
		plane := nx * ny
		wBack := plane * nz
		for idx := 0; idx < plane; idx++ {
			d.velZ[idx] = 0
			d.velZ[wBack+idx] = 0
		}
	}
	if d.hasSolid {
		for idx, s := range d.uSolid {
			if s {
				d.velX[idx] = d.uSolidVel[idx]
			}
		}
		for idx, s := range d.vSolid {
			if s {
				d.velY[idx] = d.vSolidVel[idx]
			}
		}
		for idx, s := range d.wSolid {
			if s {
				d.velZ[idx] = d.wSolidVel[idx]
			}
		}
	}
}

func (d *Domain) projectPressure() {
	d.dispatchZ(d.nz, jobDivInit, 0)
	if d.cfg.PressureIterations > 0 {
		d.dispatchZ(d.nz, jobPressureRBGS, 0)
	}
	d.dispatchZ(d.nz, jobGradXY, 0)
	d.dispatchZ(d.nz+1, jobGradZ, 0)
	d.enforceVelocityBoundaries()
}

func (d *Domain) execDivInit(k0, k1 int) {
	nx, ny := d.nx, d.ny
	plane := nx * ny
	invDx, invDy, invDz := d.invDx, d.invDy, d.invDz
	velX, velY, velZ := d.velX, d.velY, d.velZ
	div, pressure := d.div, d.pressure
	for k := k0; k < k1; k++ {
		for j := 0; j < ny; j++ {
			cRow := nx * (j + ny*k)
			uRow := (nx + 1) * (j + ny*k)
			vRow0 := nx * (j + (ny+1)*k)
			vRow1 := vRow0 + nx
			wRow0 := cRow
			wRow1 := wRow0 + plane
			for i := 0; i < nx; i++ {
				idx := cRow + i
				if d.hasSolid && d.cellSolid[idx] {
					div[idx] = 0
					pressure[idx] = 0
					continue
				}
				du := float32((velX[uRow+i+1] - velX[uRow+i]) * invDx)
				dv := float32((velY[vRow1+i] - velY[vRow0+i]) * invDy)
				dw := float32((velZ[wRow1+i] - velZ[wRow0+i]) * invDz)
				div[idx] = (du + dv) + dw
				pressure[idx] = 0
			}
		}
	}
}

func rbgsBoundaryCell(p, div []float32, idx, i, j, k, nx, ny, nz, plane int, ax, ay, az, omega float32, open bool) {
	var sum, diag float32
	if i > 0 {
		sum = sum + float32(ax*p[idx-1])
		diag = diag + ax
	} else if open {
		diag = diag + ax
	}
	if i+1 < nx {
		sum = sum + float32(ax*p[idx+1])
		diag = diag + ax
	} else if open {
		diag = diag + ax
	}
	if j > 0 {
		sum = sum + float32(ay*p[idx-nx])
		diag = diag + ay
	} else if open {
		diag = diag + ay
	}
	if j+1 < ny {
		sum = sum + float32(ay*p[idx+nx])
		diag = diag + ay
	} else if open {
		diag = diag + ay
	}
	if k > 0 {
		sum = sum + float32(az*p[idx-plane])
		diag = diag + az
	} else if open {
		diag = diag + az
	}
	if k+1 < nz {
		sum = sum + float32(az*p[idx+plane])
		diag = diag + az
	} else if open {
		diag = diag + az
	}
	if diag > 0 {
		pNew := (sum - div[idx]) / diag
		old := p[idx]
		p[idx] = old + float32(omega*(pNew-old))
	}
}

func (d *Domain) execPressureRBGS(k0, k1, active, id int) {
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	ax, ay, az := d.ax, d.ay, d.az
	open := d.cfg.Boundary == BoundaryOpen
	omega := pressureSOROmega
	p := d.pressure
	div := d.div
	iters := d.cfg.PressureIterations

	if d.hasSolid {
		solid := d.cellSolid
		for iter := 0; iter < iters; iter++ {
			for color := 0; color < 2; color++ {
				for k := k0; k < k1; k++ {
					for j := 0; j < ny; j++ {
						row := nx * (j + ny*k)
						startI := (j + k + color) & 1
						for i := startI; i < nx; i += 2 {
							rbgsSolidCell(p, div, solid, row+i, i, j, k, nx, ny, nz, plane, ax, ay, az, omega, open)
						}
					}
				}
				d.rbBarrier(active, id)
			}
		}
		return
	}

	// Precompute interior diagonal using the exact left-to-right float32 addition order
	// of the boundary loop so results are bit-identical.
	diagInterior := ((((ax + ax) + ay) + ay) + az) + az
	nxLast := nx - 1

	for iter := 0; iter < iters; iter++ {
		for color := 0; color < 2; color++ {
			for k := k0; k < k1; k++ {
				if k == 0 || k == nz-1 {
					for j := 0; j < ny; j++ {
						row := nx * (j + ny*k)
						startI := (j + k + color) & 1
						for i := startI; i < nx; i += 2 {
							rbgsBoundaryCell(p, div, row+i, i, j, k, nx, ny, nz, plane, ax, ay, az, omega, open)
						}
					}
					continue
				}
				// j == 0 boundary row
				{
					row := nx * (ny * k)
					startI := (k + color) & 1
					for i := startI; i < nx; i += 2 {
						rbgsBoundaryCell(p, div, row+i, i, 0, k, nx, ny, nz, plane, ax, ay, az, omega, open)
					}
				}
				// Interior j rows: 1 <= j < ny-1
				for j := 1; j < ny-1; j++ {
					row := nx * (j + ny*k)
					i := (j + k + color) & 1
					if i == 0 {
						rbgsBoundaryCell(p, div, row, 0, j, k, nx, ny, nz, plane, ax, ay, az, omega, open)
						i = 2
					}
					if i < nxLast {
						pCur := p[row : row+nx]
						pYm := p[row-nx : row]
						pYp := p[row+nx : row+2*nx]
						pZm := p[row-plane : row-plane+nx]
						pZp := p[row+plane : row+plane+nx]
						dCur := div[row : row+nx]
						nxLast2 := nxLast - 2
						for ; i < nxLast2; i += 4 {
							pMid := pCur[i+1]
							sum0 := float32(ax * pCur[i-1])
							sum0 = sum0 + float32(ax*pMid)
							sum0 = sum0 + float32(ay*pYm[i])
							sum0 = sum0 + float32(ay*pYp[i])
							sum0 = sum0 + float32(az*pZm[i])
							sum0 = sum0 + float32(az*pZp[i])

							i2 := i + 2
							sum1 := float32(ax * pMid)
							sum1 = sum1 + float32(ax*pCur[i2+1])
							sum1 = sum1 + float32(ay*pYm[i2])
							sum1 = sum1 + float32(ay*pYp[i2])
							sum1 = sum1 + float32(az*pZm[i2])
							sum1 = sum1 + float32(az*pZp[i2])

							pNew0 := (sum0 - dCur[i]) / diagInterior
							pNew1 := (sum1 - dCur[i2]) / diagInterior
							old0 := pCur[i]
							old1 := pCur[i2]
							pCur[i] = old0 + float32(omega*(pNew0-old0))
							pCur[i2] = old1 + float32(omega*(pNew1-old1))
						}
						for ; i < nxLast; i += 2 {
							sum := float32(ax * pCur[i-1])
							sum = sum + float32(ax*pCur[i+1])
							sum = sum + float32(ay*pYm[i])
							sum = sum + float32(ay*pYp[i])
							sum = sum + float32(az*pZm[i])
							sum = sum + float32(az*pZp[i])
							pNew := (sum - dCur[i]) / diagInterior
							old := pCur[i]
							pCur[i] = old + float32(omega*(pNew-old))
						}
					}
					if i == nxLast {
						rbgsBoundaryCell(p, div, row+nxLast, nxLast, j, k, nx, ny, nz, plane, ax, ay, az, omega, open)
					}
				}
				// j == ny-1 boundary row
				if ny > 1 {
					j := ny - 1
					row := nx * (j + ny*k)
					startI := (j + k + color) & 1
					for i := startI; i < nx; i += 2 {
						rbgsBoundaryCell(p, div, row+i, i, j, k, nx, ny, nz, plane, ax, ay, az, omega, open)
					}
				}
			}
			d.rbBarrier(active, id)
		}
	}
}

func (d *Domain) execGradXY(k0, k1 int) {
	nx, ny := d.nx, d.ny
	invDx, invDy := d.invDx, d.invDy
	open := d.cfg.Boundary == BoundaryOpen
	p := d.pressure
	velX, velY := d.velX, d.velY
	for k := k0; k < k1; k++ {
		for j := 0; j < ny; j++ {
			cRow := nx * (j + ny*k)
			uRow := (nx + 1) * (j + ny*k)
			for i := 1; i < nx; i++ {
				if !d.hasSolid || !d.uSolid[uRow+i] {
					velX[uRow+i] = velX[uRow+i] - float32((p[cRow+i]-p[cRow+i-1])*invDx)
				}
			}
			if open {
				if !d.hasSolid || !d.uSolid[uRow] {
					velX[uRow] = velX[uRow] - float32(p[cRow]*invDx)
				}
				if !d.hasSolid || !d.uSolid[uRow+nx] {
					velX[uRow+nx] = velX[uRow+nx] - float32(-p[cRow+nx-1]*invDx)
				}
			}
			if j > 0 {
				cRowPrev := cRow - nx
				vRow := nx * (j + (ny+1)*k)
				for i := 0; i < nx; i++ {
					if !d.hasSolid || !d.vSolid[vRow+i] {
						velY[vRow+i] = velY[vRow+i] - float32((p[cRow+i]-p[cRowPrev+i])*invDy)
					}
				}
			}
		}
		if open {
			cBottom := nx * (ny * k)
			vBottom := nx * ((ny + 1) * k)
			cTop := nx * ((ny - 1) + ny*k)
			vTop := nx * (ny + (ny+1)*k)
			for i := 0; i < nx; i++ {
				if !d.hasSolid || !d.vSolid[vBottom+i] {
					velY[vBottom+i] = velY[vBottom+i] - float32(p[cBottom+i]*invDy)
				}
				if !d.hasSolid || !d.vSolid[vTop+i] {
					velY[vTop+i] = velY[vTop+i] - float32(-p[cTop+i]*invDy)
				}
			}
		}
	}
}

func (d *Domain) execGradZ(k0, k1 int) {
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	invDz := d.invDz
	open := d.cfg.Boundary == BoundaryOpen
	p := d.pressure
	velZ := d.velZ
	for k := k0; k < k1; k++ {
		wPlane := k * plane
		if k > 0 && k < nz {
			cCur := k * plane
			cPrev := (k - 1) * plane
			for idx := 0; idx < plane; idx++ {
				if !d.hasSolid || !d.wSolid[wPlane+idx] {
					velZ[wPlane+idx] = velZ[wPlane+idx] - float32((p[cCur+idx]-p[cPrev+idx])*invDz)
				}
			}
		} else if open {
			if k == 0 {
				for idx := 0; idx < plane; idx++ {
					if !d.hasSolid || !d.wSolid[idx] {
						velZ[idx] = velZ[idx] - float32(p[idx]*invDz)
					}
				}
			} else {
				cLast := (nz - 1) * plane
				for idx := 0; idx < plane; idx++ {
					if !d.hasSolid || !d.wSolid[wPlane+idx] {
						velZ[wPlane+idx] = velZ[wPlane+idx] - float32(-p[cLast+idx]*invDz)
					}
				}
			}
		}
	}
}

func (d *Domain) advectVelocity(dt float32) {
	d.dispatchZ(d.nz, jobAdvectVelX, dt)
	d.dispatchZ(d.nz, jobAdvectVelY, dt)
	d.dispatchZ(d.nz+1, jobAdvectVelZ, dt)

	d.velX, d.velX2 = d.velX2, d.velX
	d.velY, d.velY2 = d.velY2, d.velY
	d.velZ, d.velZ2 = d.velZ2, d.velZ
}

func (d *Domain) execAdvectVelX(k0, k1 int, dt float32) {
	nx, ny, nz := d.nx, d.ny, d.nz
	nx1 := nx + 1
	ny1 := ny + 1
	plane := nx * ny
	dtInvDx := float32(dt * d.invDx)
	dtInvDy := float32(dt * d.invDy)
	dtInvDz := float32(dt * d.invDz)
	open := d.cfg.Boundary == BoundaryOpen
	velX, velY, velZ, velX2 := d.velX, d.velY, d.velZ, d.velX2

	for k := k0; k < k1; k++ {
		for j := 0; j < ny; j++ {
			uRow := nx1 * (j + ny*k)
			vRow0 := nx * (j + ny1*k)
			vRow1 := vRow0 + nx
			wRow0 := nx * (j + ny*k)
			wRow1 := wRow0 + plane

			// i == 0 boundary
			if d.hasSolid && d.uSolid[uRow] {
				velX2[uRow] = d.uSolidVel[uRow]
			} else {
				vx := velX[uRow]
				vy := float32(((velY[vRow0] + velY[vRow0]) + (velY[vRow1] + velY[vRow1])) * 0.25)
				vz := float32(((velZ[wRow0] + velZ[wRow0]) + (velZ[wRow1] + velZ[wRow1])) * 0.25)
				sx := -float32(vx * dtInvDx)
				sy := float32(j) - float32(vy*dtInvDy)
				sz := float32(k) - float32(vz*dtInvDz)
				velX2[uRow] = sampleGrid3D(velX, nx1, ny, nz, sx, sy, sz, open)
			}
			// Interior 1 <= i < nx
			for i := 1; i < nx; i++ {
				if d.hasSolid && d.uSolid[uRow+i] {
					velX2[uRow+i] = d.uSolidVel[uRow+i]
					continue
				}
				vx := velX[uRow+i]
				vy := float32(((velY[vRow0+i-1] + velY[vRow0+i]) + (velY[vRow1+i-1] + velY[vRow1+i])) * 0.25)
				vz := float32(((velZ[wRow0+i-1] + velZ[wRow0+i]) + (velZ[wRow1+i-1] + velZ[wRow1+i])) * 0.25)
				if vx == 0 && vy == 0 && vz == 0 {
					velX2[uRow+i] = 0
					continue
				}
				sx := float32(i) - float32(vx*dtInvDx)
				sy := float32(j) - float32(vy*dtInvDy)
				sz := float32(k) - float32(vz*dtInvDz)
				velX2[uRow+i] = sampleGrid3D(velX, nx1, ny, nz, sx, sy, sz, open)
			}
			// i == nx boundary
			if d.hasSolid && d.uSolid[uRow+nx] {
				velX2[uRow+nx] = d.uSolidVel[uRow+nx]
			} else {
				last := nx - 1
				vx := velX[uRow+nx]
				vy := float32(((velY[vRow0+last] + velY[vRow0+last]) + (velY[vRow1+last] + velY[vRow1+last])) * 0.25)
				vz := float32(((velZ[wRow0+last] + velZ[wRow0+last]) + (velZ[wRow1+last] + velZ[wRow1+last])) * 0.25)
				sx := float32(nx) - float32(vx*dtInvDx)
				sy := float32(j) - float32(vy*dtInvDy)
				sz := float32(k) - float32(vz*dtInvDz)
				velX2[uRow+nx] = sampleGrid3D(velX, nx1, ny, nz, sx, sy, sz, open)
			}
		}
	}
}

func (d *Domain) execAdvectVelY(k0, k1 int, dt float32) {
	nx, ny, nz := d.nx, d.ny, d.nz
	nx1 := nx + 1
	ny1 := ny + 1
	plane := nx * ny
	dtInvDx := float32(dt * d.invDx)
	dtInvDy := float32(dt * d.invDy)
	dtInvDz := float32(dt * d.invDz)
	open := d.cfg.Boundary == BoundaryOpen
	velX, velY, velZ, velY2 := d.velX, d.velY, d.velZ, d.velY2

	for k := k0; k < k1; k++ {
		for j := 0; j <= ny; j++ {
			vRow := nx * (j + ny1*k)
			jl := j - 1
			if jl < 0 {
				jl = 0
			}
			jr := j
			if jr >= ny {
				jr = ny - 1
			}
			uRowL := nx1 * (jl + ny*k)
			uRowR := nx1 * (jr + ny*k)
			wRowL := nx * (jl + ny*k)
			wRowR := nx * (jr + ny*k)
			for i := 0; i < nx; i++ {
				if d.hasSolid && d.vSolid[vRow+i] {
					velY2[vRow+i] = d.vSolidVel[vRow+i]
					continue
				}
				vy := velY[vRow+i]
				vx := float32(((velX[uRowL+i] + velX[uRowL+i+1]) + (velX[uRowR+i] + velX[uRowR+i+1])) * 0.25)
				vz := float32(((velZ[wRowL+i] + velZ[wRowR+i]) + (velZ[wRowL+i+plane] + velZ[wRowR+i+plane])) * 0.25)
				sx := float32(i) - float32(vx*dtInvDx)
				sy := float32(j) - float32(vy*dtInvDy)
				sz := float32(k) - float32(vz*dtInvDz)
				velY2[vRow+i] = sampleGrid3D(velY, nx, ny1, nz, sx, sy, sz, open)
			}
		}
	}
}

func (d *Domain) execAdvectVelZ(k0, k1 int, dt float32) {
	nx, ny, nz := d.nx, d.ny, d.nz
	nx1 := nx + 1
	ny1 := ny + 1
	nz1 := nz + 1
	dtInvDx := float32(dt * d.invDx)
	dtInvDy := float32(dt * d.invDy)
	dtInvDz := float32(dt * d.invDz)
	open := d.cfg.Boundary == BoundaryOpen
	velX, velY, velZ, velZ2 := d.velX, d.velY, d.velZ, d.velZ2

	for k := k0; k < k1; k++ {
		kl := k - 1
		if kl < 0 {
			kl = 0
		}
		kr := k
		if kr >= nz {
			kr = nz - 1
		}
		for j := 0; j < ny; j++ {
			wRow := nx * (j + ny*k)
			uRowL := nx1 * (j + ny*kl)
			uRowR := nx1 * (j + ny*kr)
			vRowL := nx * (j + ny1*kl)
			vRowR := nx * (j + ny1*kr)
			for i := 0; i < nx; i++ {
				if d.hasSolid && d.wSolid[wRow+i] {
					velZ2[wRow+i] = d.wSolidVel[wRow+i]
					continue
				}
				vz := velZ[wRow+i]
				vx := float32(((velX[uRowL+i] + velX[uRowL+i+1]) + (velX[uRowR+i] + velX[uRowR+i+1])) * 0.25)
				vy := float32(((velY[vRowL+i] + velY[vRowL+i+nx]) + (velY[vRowR+i] + velY[vRowR+i+nx])) * 0.25)
				sx := float32(i) - float32(vx*dtInvDx)
				sy := float32(j) - float32(vy*dtInvDy)
				sz := float32(k) - float32(vz*dtInvDz)
				velZ2[wRow+i] = sampleGrid3D(velZ, nx, ny, nz1, sx, sy, sz, open)
			}
		}
	}
}

func (d *Domain) advectScalars(dt float32) {
	d.dispatchZ(d.nz, jobAdvectScalars, dt)
	d.density, d.density2 = d.density2, d.density
	d.temp, d.temp2 = d.temp2, d.temp
	d.fuel, d.fuel2 = d.fuel2, d.fuel
}

func (d *Domain) execAdvectScalars(k0, k1 int, dt float32) {
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	nx1 := nx + 1
	ny1 := ny + 1
	dtInvDx := float32(dt * d.invDx)
	dtInvDy := float32(dt * d.invDy)
	dtInvDz := float32(dt * d.invDz)
	open := d.cfg.Boundary == BoundaryOpen
	maxX := float32(nx - 1)
	maxY := float32(ny - 1)
	maxZ := float32(nz - 1)
	velX, velY, velZ := d.velX, d.velY, d.velZ
	dens, dens2 := d.density, d.density2
	temp, temp2 := d.temp, d.temp2
	fuel, fuel2 := d.fuel, d.fuel2
	hasFuel := fuel != nil

	for k := k0; k < k1; k++ {
		for j := 0; j < ny; j++ {
			cRow := nx * (j + ny*k)
			uRow := nx1 * (j + ny*k)
			vRow0 := nx * (j + ny1*k)
			vRow1 := vRow0 + nx
			wRow0 := cRow
			wRow1 := wRow0 + plane
			for i := 0; i < nx; i++ {
				idx := cRow + i
				if d.hasSolid && d.cellSolid[idx] {
					dens2[idx] = 0
					temp2[idx] = 0
					if hasFuel {
						fuel2[idx] = 0
					}
					continue
				}
				vx := float32((velX[uRow+i] + velX[uRow+i+1]) * 0.5)
				vy := float32((velY[vRow0+i] + velY[vRow1+i]) * 0.5)
				vz := float32((velZ[wRow0+i] + velZ[wRow1+i]) * 0.5)

				if vx == 0 && vy == 0 && vz == 0 {
					dv := dens[idx]
					if dv == 0 {
						dv = 0
					}
					tv := temp[idx]
					if tv == 0 {
						tv = 0
					}
					dens2[idx] = dv
					temp2[idx] = tv
					if hasFuel {
						fv := fuel[idx]
						if fv == 0 {
							fv = 0
						}
						fuel2[idx] = fv
					}
					continue
				}
				sx := float32(i) - float32(vx*dtInvDx)
				sy := float32(j) - float32(vy*dtInvDy)
				sz := float32(k) - float32(vz*dtInvDz)
				if d.hasSolid {
					sx, sy, sz = d.clipScalarTraceAgainstSolids(i, j, k, sx, sy, sz)
				}
				if open && !(sx >= -0.5 && sx <= maxX+0.5 && sy >= -0.5 && sy <= maxY+0.5 && sz >= -0.5 && sz <= maxZ+0.5) {
					dens2[idx] = 0
					temp2[idx] = 0
					if hasFuel {
						fuel2[idx] = 0
					}
					continue
				}
				x := clamp32(sx, 0, maxX)
				y := clamp32(sy, 0, maxY)
				z := clamp32(sz, 0, maxZ)

				if d.hasSolid {
					dv, tv, fv := d.sampleScalarsSolidMasked(dens, temp, fuel, hasFuel, x, y, z, idx)
					dens2[idx] = dv
					temp2[idx] = tv
					if hasFuel {
						fuel2[idx] = fv
					}
					continue
				}

				i0 := int(x)
				j0 := int(y)
				k0s := int(z)
				i1 := i0 + 1
				if i1 >= nx {
					i1 = nx - 1
				}
				j1 := j0 + 1
				if j1 >= ny {
					j1 = ny - 1
				}
				k1s := k0s + 1
				if k1s >= nz {
					k1s = nz - 1
				}
				tx := x - float32(i0)
				ty := y - float32(j0)
				tz := z - float32(k0s)

				z0 := k0s * plane
				z1 := k1s * plane
				y0 := j0 * nx
				y1 := j1 * nx
				o000 := z0 + y0 + i0
				o100 := z0 + y0 + i1
				o010 := z0 + y1 + i0
				o110 := z0 + y1 + i1
				o001 := z1 + y0 + i0
				o101 := z1 + y0 + i1
				o011 := z1 + y1 + i0
				o111 := z1 + y1 + i1

				dc00 := lerp32(dens[o000], dens[o100], tx)
				dc10 := lerp32(dens[o010], dens[o110], tx)
				dc01 := lerp32(dens[o001], dens[o101], tx)
				dc11 := lerp32(dens[o011], dens[o111], tx)
				dens2[idx] = lerp32(lerp32(dc00, dc10, ty), lerp32(dc01, dc11, ty), tz)

				tc00 := lerp32(temp[o000], temp[o100], tx)
				tc10 := lerp32(temp[o010], temp[o110], tx)
				tc01 := lerp32(temp[o001], temp[o101], tx)
				tc11 := lerp32(temp[o011], temp[o111], tx)
				temp2[idx] = lerp32(lerp32(tc00, tc10, ty), lerp32(tc01, tc11, ty), tz)

				if hasFuel {
					fc00 := lerp32(fuel[o000], fuel[o100], tx)
					fc10 := lerp32(fuel[o010], fuel[o110], tx)
					fc01 := lerp32(fuel[o001], fuel[o101], tx)
					fc11 := lerp32(fuel[o011], fuel[o111], tx)
					fuel2[idx] = lerp32(lerp32(fc00, fc10, ty), lerp32(fc01, fc11, ty), tz)
				}
			}
		}
	}
}

func (d *Domain) applyDecay(dt float32) {
	d.dispatchZ(d.nz, jobDecay, dt)
}

func (d *Domain) execDecay(k0, k1 int, dt float32) {
	plane := d.nx * d.ny
	start := k0 * plane
	end := k1 * plane
	if d.cfg.Dissipation > 0 {
		densFactor := 1 / (1 + float32(d.cfg.Dissipation*dt))
		dens := d.density[start:end]
		for i, cur := range dens {
			v := float32(cur * densFactor)
			if v < minScalarThreshold {
				v = 0
			}
			dens[i] = v
		}
	}
	if d.cfg.Cooling > 0 {
		tempFactor := 1 / (1 + float32(d.cfg.Cooling*dt))
		temp := d.temp[start:end]
		for i, cur := range temp {
			v := float32(cur * tempFactor)
			if v < minScalarThreshold {
				v = 0
			}
			temp[i] = v
		}
	}
}

// execBurn burns fuel in cells at or above Ignition at a fixed ReactionSpeed, turning each burnt unit into
// FlameSmoke density and FlameHeat temperature, and records the burn intensity in the flame grid. It runs after
// decay so a flaming cell always ends the substep at or above Ignition.
func (d *Domain) execBurn(k0, k1 int, dt float32) {
	plane := d.nx * d.ny
	start := k0 * plane
	end := k1 * plane
	maxBurn := float32(d.cfg.ReactionSpeed * dt)
	invMaxBurn := 1 / maxBurn
	ignition := d.cfg.Ignition
	smoke := d.cfg.FlameSmoke
	heat := d.cfg.FlameHeat
	fuel := d.fuel[start:end]
	flame := d.flame[start:end]
	dens := d.density[start:end]
	temp := d.temp[start:end]
	for i, f := range fuel {
		if !(f > 0) || temp[i] < ignition {
			flame[i] = 0
			continue
		}
		burnt := maxBurn
		if f <= burnt {
			burnt = f
			fuel[i] = 0
		} else {
			left := f - burnt
			if left < minScalarThreshold {
				left = 0
			}
			fuel[i] = left
		}
		dens[i] = dens[i] + float32(burnt*smoke)
		temp[i] = temp[i] + float32(burnt*heat)
		flame[i] = clamp32(float32(burnt*invMaxBurn), 0, 1)
	}
}

func (d *Domain) cellU(i, j, k int) float32 {
	u := d.uIdx(i, j, k)
	return float32((d.velX[u] + d.velX[u+1]) * 0.5)
}

func (d *Domain) cellV(i, j, k int) float32 {
	v := d.vIdx(i, j, k)
	return float32((d.velY[v] + d.velY[v+d.nx]) * 0.5)
}

func (d *Domain) cellW(i, j, k int) float32 {
	w := d.wIdx(i, j, k)
	return float32((d.velZ[w] + d.velZ[w+d.nx*d.ny]) * 0.5)
}

// SampleDensity trilinearly samples d.Density at normalized UVW coordinates in [0, 1]^3.
func (d *Domain) SampleDensity(u, v, w float32) float32 {
	sx := float32(u*float32(d.nx)) - 0.5
	sy := float32(v*float32(d.ny)) - 0.5
	sz := float32(w*float32(d.nz)) - 0.5
	return sampleGrid3D(d.density, d.nx, d.ny, d.nz, sx, sy, sz, false)
}

// SampleTemperature trilinearly samples d.Temperature at normalized UVW coordinates in [0, 1]^3.
func (d *Domain) SampleTemperature(u, v, w float32) float32 {
	sx := float32(u*float32(d.nx)) - 0.5
	sy := float32(v*float32(d.ny)) - 0.5
	sz := float32(w*float32(d.nz)) - 0.5
	return sampleGrid3D(d.temp, d.nx, d.ny, d.nz, sx, sy, sz, false)
}

// SampleFuel trilinearly samples d.Fuel at normalized UVW coordinates in [0, 1]^3, or returns 0 unless Config.FireEnabled.
func (d *Domain) SampleFuel(u, v, w float32) float32 {
	if d.fuel == nil {
		return 0
	}
	sx := float32(u*float32(d.nx)) - 0.5
	sy := float32(v*float32(d.ny)) - 0.5
	sz := float32(w*float32(d.nz)) - 0.5
	return sampleGrid3D(d.fuel, d.nx, d.ny, d.nz, sx, sy, sz, false)
}

// SampleFlame trilinearly samples d.Flame at normalized UVW coordinates in [0, 1]^3, or returns 0 unless Config.FireEnabled.
func (d *Domain) SampleFlame(u, v, w float32) float32 {
	if d.flame == nil {
		return 0
	}
	sx := float32(u*float32(d.nx)) - 0.5
	sy := float32(v*float32(d.ny)) - 0.5
	sz := float32(w*float32(d.nz)) - 0.5
	return sampleGrid3D(d.flame, d.nx, d.ny, d.nz, sx, sy, sz, false)
}

// TotalDensity returns the sum of all cell densities in deterministic index order.
func (d *Domain) TotalDensity() float64 {
	var total float64
	for _, v := range d.density {
		total += float64(v)
	}
	return total
}

// DensityCentroid returns the density-weighted centroid in domain-local normalized coordinates [-0.5, 0.5]^3,
// or [0, 0, 0] when total density is zero.
func (d *Domain) DensityCentroid() [3]float32 {
	var sumW, sumX, sumY, sumZ float64
	nx, ny, nz := d.nx, d.ny, d.nz
	invNX := 1.0 / float64(nx)
	invNY := 1.0 / float64(ny)
	invNZ := 1.0 / float64(nz)
	for k := 0; k < nz; k++ {
		pz := (float64(k)+0.5)*invNZ - 0.5
		for j := 0; j < ny; j++ {
			py := (float64(j)+0.5)*invNY - 0.5
			row := nx * (j + ny*k)
			for i := 0; i < nx; i++ {
				w := float64(d.density[row+i])
				if w <= 0 {
					continue
				}
				px := (float64(i)+0.5)*invNX - 0.5
				sumW += w
				sumX += w * px
				sumY += w * py
				sumZ += w * pz
			}
		}
	}
	if sumW <= 0 {
		return [3]float32{}
	}
	return [3]float32{float32(sumX / sumW), float32(sumY / sumW), float32(sumZ / sumW)}
}

// MaxDivergence returns the maximum absolute cell velocity divergence |div(u)| across all cells.
func (d *Domain) MaxDivergence() float32 {
	var maxDiv float32
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	for k := 0; k < nz; k++ {
		for j := 0; j < ny; j++ {
			cRow := nx * (j + ny*k)
			uRow := (nx + 1) * (j + ny*k)
			vRow0 := nx * (j + (ny+1)*k)
			vRow1 := vRow0 + nx
			wRow0 := cRow
			wRow1 := wRow0 + plane
			for i := 0; i < nx; i++ {
				if d.hasSolid && d.cellSolid[cRow+i] {
					continue
				}
				du := float32((d.velX[uRow+i+1] - d.velX[uRow+i]) * d.invDx)
				dv := float32((d.velY[vRow1+i] - d.velY[vRow0+i]) * d.invDy)
				dw := float32((d.velZ[wRow1+i] - d.velZ[wRow0+i]) * d.invDz)
				v := abs32((du + dv) + dw)
				if v > maxDiv {
					maxDiv = v
				}
			}
		}
	}
	return maxDiv
}

// ComputeLightTransmittance precomputes per-cell Beer-Lambert light transmittance in [0, 1]
// toward localToLight (in domain-local coordinates, pointing toward the directional light)
// using a deterministic O(N) causal upwind slice sweep. When localToLight is zero or
// extinction <= 0, every cell receives 1.0. Reuses dst when it has sufficient capacity.
func (d *Domain) ComputeLightTransmittance(dst []float32, localToLight [3]float32, extinction float32) []float32 {
	if cap(dst) < d.n {
		dst = make([]float32, d.n)
	} else {
		dst = dst[:d.n]
	}
	lx, ly, lz := localToLight[0], localToLight[1], localToLight[2]
	if !isFinite32(lx) || !isFinite32(ly) || !isFinite32(lz) || !isFinite32(extinction) || extinction <= 0 {
		for i := range dst {
			dst[i] = 1
		}
		return dst
	}
	lenSq := float32(float32(lx*lx)+float32(ly*ly)) + float32(lz*lz)
	if lenSq <= 1e-12 {
		for i := range dst {
			dst[i] = 1
		}
		return dst
	}
	invL := 1 / sqrt32(lenSq)
	lx = float32(lx * invL)
	ly = float32(ly * invL)
	lz = float32(lz * invL)

	// Convert light direction to cell-index steps scaled so the dominant axis advances by exactly 1 cell.
	cx := float32(lx * d.invDx)
	cy := float32(ly * d.invDy)
	cz := float32(lz * d.invDz)
	ax, ay, az := abs32(cx), abs32(cy), abs32(cz)

	tau := d.lightTau
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny

	sampleSlice := func(grid []float32, axis, layer int, u, v float32) float32 {
		switch axis {
		case 0: // X slice at i = layer, (u=j, v=k)
			if u < -0.5 || u > float32(ny-1)+0.5 || v < -0.5 || v > float32(nz-1)+0.5 {
				return 0
			}
			u = clamp32(u, 0, float32(ny-1))
			v = clamp32(v, 0, float32(nz-1))
			j0 := int(u)
			k0 := int(v)
			j1 := min(j0+1, ny-1)
			k1 := min(k0+1, nz-1)
			fj := u - float32(j0)
			fk := v - float32(k0)
			c00 := grid[layer+nx*(j0+ny*k0)]
			c10 := grid[layer+nx*(j1+ny*k0)]
			c01 := grid[layer+nx*(j0+ny*k1)]
			c11 := grid[layer+nx*(j1+ny*k1)]
			return lerp32(lerp32(c00, c10, fj), lerp32(c01, c11, fj), fk)
		case 1: // Y slice at j = layer, (u=i, v=k)
			if u < -0.5 || u > float32(nx-1)+0.5 || v < -0.5 || v > float32(nz-1)+0.5 {
				return 0
			}
			u = clamp32(u, 0, float32(nx-1))
			v = clamp32(v, 0, float32(nz-1))
			i0 := int(u)
			k0 := int(v)
			i1 := min(i0+1, nx-1)
			k1 := min(k0+1, nz-1)
			fi := u - float32(i0)
			fk := v - float32(k0)
			c00 := grid[i0+nx*(layer+ny*k0)]
			c10 := grid[i1+nx*(layer+ny*k0)]
			c01 := grid[i0+nx*(layer+ny*k1)]
			c11 := grid[i1+nx*(layer+ny*k1)]
			return lerp32(lerp32(c00, c10, fi), lerp32(c01, c11, fi), fk)
		default: // Z slice at k = layer, (u=i, v=j)
			if u < -0.5 || u > float32(nx-1)+0.5 || v < -0.5 || v > float32(ny-1)+0.5 {
				return 0
			}
			u = clamp32(u, 0, float32(nx-1))
			v = clamp32(v, 0, float32(ny-1))
			i0 := int(u)
			j0 := int(v)
			i1 := min(i0+1, nx-1)
			j1 := min(j0+1, ny-1)
			fi := u - float32(i0)
			fj := v - float32(j0)
			base := layer * plane
			c00 := grid[base+i0+nx*j0]
			c10 := grid[base+i1+nx*j0]
			c01 := grid[base+i0+nx*j1]
			c11 := grid[base+i1+nx*j1]
			return lerp32(lerp32(c00, c10, fi), lerp32(c01, c11, fi), fj)
		}
	}

	if ax >= ay && ax >= az {
		stepSign := 1
		if cx < 0 {
			stepSign = -1
		}
		du := cy / ax
		dv := cz / ax
		ds := sqrt32(float32(float32(d.dx*d.dx)+float32(float32(du*d.dy)*float32(du*d.dy))) + float32(float32(dv*d.dz)*float32(dv*d.dz)))
		halfExtDs := float32(0.5 * float32(extinction*ds))
		iStart, iEnd, iInc := nx-1, -1, -1
		if stepSign < 0 {
			iStart, iEnd, iInc = 0, nx, 1
		}
		for i := iStart; i != iEnd; i += iInc {
			prevI := i + stepSign
			for k := 0; k < nz; k++ {
				for j := 0; j < ny; j++ {
					idx := i + nx*(j+ny*k)
					dCur := d.density[idx]
					if prevI < 0 || prevI >= nx {
						tVal := clamp32(float32(dCur*halfExtDs), 0, 80)
						tau[idx] = tVal
						dst[idx] = float32(math.Exp(float64(-tVal)))
						continue
					}
					pj := float32(j) + du
					pk := float32(k) + dv
					prevTau := sampleSlice(tau, 0, prevI, pj, pk)
					prevD := sampleSlice(d.density, 0, prevI, pj, pk)
					tVal := clamp32(prevTau+float32((dCur+prevD)*halfExtDs), 0, 80)
					tau[idx] = tVal
					dst[idx] = float32(math.Exp(float64(-tVal)))
				}
			}
		}
	} else if ay >= ax && ay >= az {
		stepSign := 1
		if cy < 0 {
			stepSign = -1
		}
		du := cx / ay
		dv := cz / ay
		ds := sqrt32(float32(float32(float32(du*d.dx)*float32(du*d.dx))+float32(d.dy*d.dy)) + float32(float32(dv*d.dz)*float32(dv*d.dz)))
		halfExtDs := float32(0.5 * float32(extinction*ds))
		jStart, jEnd, jInc := ny-1, -1, -1
		if stepSign < 0 {
			jStart, jEnd, jInc = 0, ny, 1
		}
		for j := jStart; j != jEnd; j += jInc {
			prevJ := j + stepSign
			for k := 0; k < nz; k++ {
				for i := 0; i < nx; i++ {
					idx := i + nx*(j+ny*k)
					dCur := d.density[idx]
					if prevJ < 0 || prevJ >= ny {
						tVal := clamp32(float32(dCur*halfExtDs), 0, 80)
						tau[idx] = tVal
						dst[idx] = float32(math.Exp(float64(-tVal)))
						continue
					}
					pi := float32(i) + du
					pk := float32(k) + dv
					prevTau := sampleSlice(tau, 1, prevJ, pi, pk)
					prevD := sampleSlice(d.density, 1, prevJ, pi, pk)
					tVal := clamp32(prevTau+float32((dCur+prevD)*halfExtDs), 0, 80)
					tau[idx] = tVal
					dst[idx] = float32(math.Exp(float64(-tVal)))
				}
			}
		}
	} else {
		stepSign := 1
		if cz < 0 {
			stepSign = -1
		}
		du := cx / az
		dv := cy / az
		ds := sqrt32(float32(float32(float32(du*d.dx)*float32(du*d.dx))+float32(float32(dv*d.dy)*float32(dv*d.dy))) + float32(d.dz*d.dz))
		halfExtDs := float32(0.5 * float32(extinction*ds))
		kStart, kEnd, kInc := nz-1, -1, -1
		if stepSign < 0 {
			kStart, kEnd, kInc = 0, nz, 1
		}
		for k := kStart; k != kEnd; k += kInc {
			prevK := k + stepSign
			for j := 0; j < ny; j++ {
				row := nx * (j + ny*k)
				for i := 0; i < nx; i++ {
					idx := row + i
					dCur := d.density[idx]
					if prevK < 0 || prevK >= nz {
						tVal := clamp32(float32(dCur*halfExtDs), 0, 80)
						tau[idx] = tVal
						dst[idx] = float32(math.Exp(float64(-tVal)))
						continue
					}
					pi := float32(i) + du
					pj := float32(j) + dv
					prevTau := sampleSlice(tau, 2, prevK, pi, pj)
					prevD := sampleSlice(d.density, 2, prevK, pi, pj)
					tVal := clamp32(prevTau+float32((dCur+prevD)*halfExtDs), 0, 80)
					tau[idx] = tVal
					dst[idx] = float32(math.Exp(float64(-tVal)))
				}
			}
		}
	}
	return dst
}

func sampleGrid3D(grid []float32, nx, ny, nz int, x, y, z float32, zeroOutside bool) float32 {
	maxX := float32(nx - 1)
	maxY := float32(ny - 1)
	maxZ := float32(nz - 1)
	if zeroOutside {
		if !(x >= -0.5 && x <= maxX+0.5 && y >= -0.5 && y <= maxY+0.5 && z >= -0.5 && z <= maxZ+0.5) {
			return 0
		}
	}
	x = clamp32(x, 0, maxX)
	y = clamp32(y, 0, maxY)
	z = clamp32(z, 0, maxZ)

	i0 := int(x)
	j0 := int(y)
	k0 := int(z)
	i1 := i0 + 1
	if i1 >= nx {
		i1 = nx - 1
	}
	j1 := j0 + 1
	if j1 >= ny {
		j1 = ny - 1
	}
	k1 := k0 + 1
	if k1 >= nz {
		k1 = nz - 1
	}
	tx := x - float32(i0)
	ty := y - float32(j0)
	tz := z - float32(k0)

	plane := nx * ny
	z0 := k0 * plane
	z1 := k1 * plane
	y0 := j0 * nx
	y1 := j1 * nx

	c000 := grid[z0+y0+i0]
	c100 := grid[z0+y0+i1]
	c010 := grid[z0+y1+i0]
	c110 := grid[z0+y1+i1]
	c001 := grid[z1+y0+i0]
	c101 := grid[z1+y0+i1]
	c011 := grid[z1+y1+i0]
	c111 := grid[z1+y1+i1]

	c00 := lerp32(c000, c100, tx)
	c10 := lerp32(c010, c110, tx)
	c01 := lerp32(c001, c101, tx)
	c11 := lerp32(c011, c111, tx)

	c0 := lerp32(c00, c10, ty)
	c1 := lerp32(c01, c11, ty)
	return lerp32(c0, c1, tz)
}

func lerp32(a, b, t float32) float32 {
	return a + float32(t*(b-a))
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

func boundCellFloor(v float64, n int) int {
	if math.IsNaN(v) || v <= 1 {
		return 0
	}
	if v >= float64(n+1) {
		return n
	}
	return clampInt(int(math.Floor(v))-1, 0, n)
}

func boundCellCeil(v float64, n int) int {
	if math.IsNaN(v) || v <= -1 {
		return 0
	}
	if v >= float64(n-1) {
		return n
	}
	return clampInt(int(math.Ceil(v))+1, 0, n)
}

func isFiniteMat4(m [16]float32) bool {
	for _, v := range m {
		if !isFinite32(v) {
			return false
		}
	}
	return true
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func sqrt32(v float32) float32 {
	if v <= 0 {
		return 0
	}
	return float32(math.Sqrt(float64(v)))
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

func transformPointMat4(m [16]float32, x, y, z float32) (ox, oy, oz float32) {
	ox = float32(float32(m[0]*x)+float32(m[4]*y)) + float32(m[8]*z) + m[12]
	oy = float32(float32(m[1]*x)+float32(m[5]*y)) + float32(m[9]*z) + m[13]
	oz = float32(float32(m[2]*x)+float32(m[6]*y)) + float32(m[10]*z) + m[14]
	return ox, oy, oz
}

func invertMat4(m [16]float32) ([16]float32, bool) {
	// Standard 4x4 cofactor inverse in float64 for clean AABB bounds estimation.
	var a [16]float64
	for i := range m {
		a[i] = float64(m[i])
	}
	var inv [16]float64
	inv[0] = a[5]*a[10]*a[15] - a[5]*a[11]*a[14] - a[9]*a[6]*a[15] + a[9]*a[7]*a[14] + a[13]*a[6]*a[11] - a[13]*a[7]*a[10]
	inv[4] = -a[4]*a[10]*a[15] + a[4]*a[11]*a[14] + a[8]*a[6]*a[15] - a[8]*a[7]*a[14] - a[12]*a[6]*a[11] + a[12]*a[7]*a[10]
	inv[8] = a[4]*a[9]*a[15] - a[4]*a[11]*a[13] - a[8]*a[5]*a[15] + a[8]*a[7]*a[13] + a[12]*a[5]*a[11] - a[12]*a[7]*a[9]
	inv[12] = -a[4]*a[9]*a[14] + a[4]*a[10]*a[13] + a[8]*a[5]*a[14] - a[8]*a[6]*a[13] - a[12]*a[5]*a[10] + a[12]*a[6]*a[9]

	inv[1] = -a[1]*a[10]*a[15] + a[1]*a[11]*a[14] + a[9]*a[2]*a[15] - a[9]*a[3]*a[14] - a[13]*a[2]*a[11] + a[13]*a[3]*a[10]
	inv[5] = a[0]*a[10]*a[15] - a[0]*a[11]*a[14] - a[8]*a[2]*a[15] + a[8]*a[3]*a[14] + a[12]*a[2]*a[11] - a[12]*a[3]*a[10]
	inv[9] = -a[0]*a[9]*a[15] + a[0]*a[11]*a[13] + a[8]*a[1]*a[15] - a[8]*a[3]*a[13] - a[12]*a[1]*a[11] + a[12]*a[3]*a[9]
	inv[13] = a[0]*a[9]*a[14] - a[0]*a[10]*a[13] - a[8]*a[1]*a[14] + a[8]*a[2]*a[13] + a[12]*a[1]*a[10] - a[12]*a[2]*a[9]

	inv[2] = a[1]*a[6]*a[15] - a[1]*a[7]*a[14] - a[5]*a[2]*a[15] + a[5]*a[3]*a[14] + a[13]*a[2]*a[7] - a[13]*a[3]*a[6]
	inv[6] = -a[0]*a[6]*a[15] + a[0]*a[7]*a[14] + a[4]*a[2]*a[15] - a[4]*a[3]*a[14] - a[12]*a[2]*a[7] + a[12]*a[3]*a[6]
	inv[10] = a[0]*a[5]*a[15] - a[0]*a[7]*a[13] - a[4]*a[1]*a[15] + a[4]*a[3]*a[13] + a[12]*a[1]*a[7] - a[12]*a[3]*a[5]
	inv[14] = -a[0]*a[5]*a[14] + a[0]*a[6]*a[13] + a[4]*a[1]*a[14] - a[4]*a[2]*a[13] - a[12]*a[1]*a[6] + a[12]*a[2]*a[5]

	inv[3] = -a[1]*a[6]*a[11] + a[1]*a[7]*a[10] + a[5]*a[2]*a[11] - a[5]*a[3]*a[10] - a[9]*a[2]*a[7] + a[9]*a[3]*a[6]
	inv[7] = a[0]*a[6]*a[11] - a[0]*a[7]*a[10] - a[4]*a[2]*a[11] + a[4]*a[3]*a[10] + a[8]*a[2]*a[7] - a[8]*a[3]*a[6]
	inv[11] = -a[0]*a[5]*a[11] + a[0]*a[7]*a[9] + a[4]*a[1]*a[11] - a[4]*a[3]*a[9] - a[8]*a[1]*a[7] + a[8]*a[3]*a[5]
	inv[15] = a[0]*a[5]*a[10] - a[0]*a[6]*a[9] - a[4]*a[1]*a[10] + a[4]*a[2]*a[9] + a[8]*a[1]*a[6] - a[8]*a[2]*a[5]

	det := a[0]*inv[0] + a[1]*inv[4] + a[2]*inv[8] + a[3]*inv[12]
	if math.IsNaN(det) || math.IsInf(det, 0) || math.Abs(det) < 1e-12 {
		return [16]float32{}, false
	}
	invDet := 1.0 / det
	var out [16]float32
	for i := range out {
		v := float32(inv[i] * invDet)
		if !isFinite32(v) {
			return [16]float32{}, false
		}
		out[i] = v
	}
	return out, true
}
