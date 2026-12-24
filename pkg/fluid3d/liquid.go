package fluid3d

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/internal/detmath"
)

// Liquid domain limits and defaults.
const (
	// DefaultLiquidSubsteps is the default number of substeps per fixed liquid step; each substep is split further when particles would cross more than one cell.
	DefaultLiquidSubsteps = 2
	// DefaultParticlesPerAxis is the default number of particles seeded per cell along each axis (8 per cell).
	DefaultParticlesPerAxis = 2
	// MaxParticlesPerAxis is the upper cap on LiquidConfig.ParticlesPerAxis.
	MaxParticlesPerAxis = 4
	// DefaultLiquidPressureIterations is the default iteration cap of the preconditioned conjugate gradient pressure solve.
	DefaultLiquidPressureIterations = 200
	// MaxLiquidPressureIterations is the upper cap on LiquidConfig.PressureIterations.
	MaxLiquidPressureIterations = 2000
	// MaxLiquidParticles is the upper cap on LiquidConfig.MaxParticles.
	MaxLiquidParticles = 1 << 22
	// DefaultMaxWhitewater is the default cap on active secondary whitewater particles when Whitewater.Enabled is true.
	DefaultMaxWhitewater = 16384
	// MaxWhitewaterParticles is the upper cap on WhitewaterConfig.MaxParticles.
	MaxWhitewaterParticles = 1 << 20
)

const (
	// liquidMaxSplits caps how many CFL splits one substep may take.
	liquidMaxSplits = 8
	// liquidExtrapolationLayers is how many face layers velocities are extended into air.
	liquidExtrapolationLayers = 4
	// liquidViscosityIterations is the Jacobi iteration count of the implicit viscosity solve.
	liquidViscosityIterations = 20
	// liquidDensityStiffness scales the divergence target that pushes overfilled cells apart to keep volume.
	liquidDensityStiffness float32 = 0.5
	// liquidPressureTolerance is the PCG stopping residual relative to the largest right-hand side.
	liquidPressureTolerance = 1e-6
	// liquidPushMargin is how far, in cells, a particle is pushed past an obstacle surface.
	liquidPushMargin float32 = 0.05
)

// LiquidConfig configures a fixed-resolution FLIP liquid Domain with a free surface.
type LiquidConfig struct {
	// NX, NY, NZ set explicit grid dimensions when any is non-zero; otherwise GridDims(Resolution, Size) derives them.
	NX, NY, NZ int
	// Resolution sets the cell count along the longest axis when NX, NY, NZ are all zero (zero defaults to DefaultResolution).
	Resolution int
	// Size sets the domain's extents in meters; the domain spans [-Size/2, Size/2] in domain-local coordinates, and zero components default to 1.
	Size [3]float32
	// StepRate sets fixed simulation steps per second; zero defaults to DefaultStepRate (24).
	StepRate float32
	// Substeps splits each fixed step into this many substeps; zero defaults to DefaultLiquidSubsteps.
	Substeps int
	// Seed initializes the deterministic jitter of seeded particles.
	Seed uint64
	// Gravity is the acceleration in m/s^2 in domain-local axes, such as {0, -9.81, 0}.
	Gravity [3]float32
	// Viscosity is the kinematic viscosity in m^2/s, solved implicitly; zero disables it unless ViscosityField is set.
	Viscosity float32
	// ViscosityField optionally provides spatially varying kinematic viscosity in m^2/s at domain-local point p (negative or non-finite values fall back to 0). When nil, uniform Viscosity is used.
	ViscosityField func(p [3]float32) float32
	// SurfaceTension is the continuum surface tension coefficient (gamma/rho in m^3/s^2); zero disables surface tension.
	SurfaceTension float32
	// Vorticity is the vorticity confinement strength on fluid faces; zero disables vorticity confinement.
	Vorticity float32
	// PICBlend in [0, 1] mixes the grid velocity into particle velocities each step: 0 is pure FLIP (lively, noisier), 1 is pure PIC (damped).
	PICBlend float32
	// ParticlesPerAxis is the number of particles seeded per cell along each axis; zero defaults to DefaultParticlesPerAxis.
	ParticlesPerAxis int
	// PressureIterations caps the conjugate gradient pressure iterations; zero defaults to DefaultLiquidPressureIterations.
	PressureIterations int
	// MaxParticles caps the particle count; sources stop emitting at the cap. Zero defaults to the grid's cell count times ParticlesPerAxis^3, within MaxLiquidParticles.
	MaxParticles int
	// Boundaries selects BoundaryClosed (the zero value, default) or BoundaryOpen independently for each of the six outer faces indexed by FaceMinX..FaceMaxZ. Open faces enforce atmospheric (zero-Dirichlet) pressure and drain particles that exit them.
	Boundaries [6]Boundary
	// Whitewater optionally configures secondary foam, spray, and bubble emission and advection.
	Whitewater WhitewaterConfig
	// Obstacles are static solids, sampled once on the grid nodes by NewLiquidDomain, which rejects an obstacle that passes through a cell without covering any of its nodes. Additional moving solids can be updated per step via SetDynamicObstacles.
	Obstacles []Obstacle
	// Workers controls deterministic parallel CPU execution (3-color Z-slice P2G bucketed scatter,
	// parallel grid forces/pressure/extrapolation, parallel G2P/advection, and parallel SurfaceSDF).
	// Values <= 1 run single-threaded; values > 1 use up to min(Workers, max(64, 2*GOMAXPROCS))
	// goroutines. Results and Hash() are bit-identical for any value of Workers.
	Workers int
}

// Validate checks cfg and returns a normalized copy with defaults populated.
func (cfg LiquidConfig) Validate() (LiquidConfig, error) {
	grid, err := Config{NX: cfg.NX, NY: cfg.NY, NZ: cfg.NZ, Resolution: cfg.Resolution, Size: cfg.Size, StepRate: cfg.StepRate, Substeps: 1}.Validate()
	if err != nil {
		return LiquidConfig{}, err
	}
	out := cfg
	out.NX, out.NY, out.NZ = grid.NX, grid.NY, grid.NZ
	out.Resolution, out.Size, out.StepRate = grid.Resolution, grid.Size, grid.StepRate
	if out.Substeps == 0 {
		out.Substeps = DefaultLiquidSubsteps
	}
	if out.Substeps < 1 || out.Substeps > MaxSubsteps {
		return LiquidConfig{}, fmt.Errorf("%w: substeps %d must be in [1, %d]", ErrInvalidConfig, out.Substeps, MaxSubsteps)
	}
	for a, g := range out.Gravity {
		if !isFinite32(g) {
			return LiquidConfig{}, fmt.Errorf("%w: gravity[%d] %v must be finite", ErrInvalidConfig, a, g)
		}
	}
	if !isFinite32(out.Viscosity) || out.Viscosity < 0 {
		return LiquidConfig{}, fmt.Errorf("%w: viscosity %v must be finite and non-negative", ErrInvalidConfig, out.Viscosity)
	}
	if !isFinite32(out.SurfaceTension) || out.SurfaceTension < 0 {
		return LiquidConfig{}, fmt.Errorf("%w: surfaceTension %v must be finite and non-negative", ErrInvalidConfig, out.SurfaceTension)
	}
	if !isFinite32(out.Vorticity) || out.Vorticity < 0 {
		return LiquidConfig{}, fmt.Errorf("%w: vorticity %v must be finite and non-negative", ErrInvalidConfig, out.Vorticity)
	}
	for f, b := range out.Boundaries {
		if b > BoundaryOpen {
			return LiquidConfig{}, fmt.Errorf("%w: boundaries[%d] %d is invalid", ErrInvalidConfig, f, b)
		}
	}
	ww, err := out.Whitewater.validate()
	if err != nil {
		return LiquidConfig{}, err
	}
	out.Whitewater = ww
	if !(out.PICBlend >= 0 && out.PICBlend <= 1) {
		return LiquidConfig{}, fmt.Errorf("%w: picBlend %v must be in [0, 1]", ErrInvalidConfig, out.PICBlend)
	}
	if out.ParticlesPerAxis == 0 {
		out.ParticlesPerAxis = DefaultParticlesPerAxis
	}
	if out.ParticlesPerAxis < 1 || out.ParticlesPerAxis > MaxParticlesPerAxis {
		return LiquidConfig{}, fmt.Errorf("%w: particlesPerAxis %d must be in [1, %d]", ErrInvalidConfig, out.ParticlesPerAxis, MaxParticlesPerAxis)
	}
	if out.PressureIterations == 0 {
		out.PressureIterations = DefaultLiquidPressureIterations
	}
	if out.PressureIterations < 1 || out.PressureIterations > MaxLiquidPressureIterations {
		return LiquidConfig{}, fmt.Errorf("%w: pressureIterations %d must be in [1, %d]", ErrInvalidConfig, out.PressureIterations, MaxLiquidPressureIterations)
	}
	if out.MaxParticles == 0 {
		ppa := out.ParticlesPerAxis
		out.MaxParticles = min(out.NX*out.NY*out.NZ*ppa*ppa*ppa, MaxLiquidParticles)
	}
	if out.MaxParticles < 1 || out.MaxParticles > MaxLiquidParticles {
		return LiquidConfig{}, fmt.Errorf("%w: maxParticles %d must be in [1, %d]", ErrInvalidConfig, out.MaxParticles, MaxLiquidParticles)
	}
	for i, o := range out.Obstacles {
		if o == nil {
			return LiquidConfig{}, fmt.Errorf("%w: obstacle %d is nil", ErrInvalidConfig, i)
		}
	}
	out.Obstacles = append([]Obstacle(nil), out.Obstacles...)
	return out, nil
}

// LiquidSource seeds liquid particles inside a sphere (an ellipsoid with radii HalfExtents) or a box, in domain-local meters. Fill seeds it once; passed to LiquidDomain.Step it is an inflow that tops up every cell it covers and drives the liquid there at Velocity.
type LiquidSource struct {
	// Shape selects SourceSphere or SourceBox.
	Shape SourceShape
	// Center is the source's center in domain-local meters.
	Center [3]float32
	// HalfExtents are the box half extents or ellipsoid radii in meters.
	HalfExtents [3]float32
	// Velocity is the initial (Fill) or driven (Step) particle velocity in m/s.
	Velocity [3]float32
}

// Validate reports whether s has a known shape, finite values, and positive extents.
func (s LiquidSource) Validate() error {
	if s.Shape > SourceBox {
		return fmt.Errorf("%w: liquid source shape %d is unknown", ErrInvalidConfig, s.Shape)
	}
	for a := range 3 {
		if !isFinite32(s.Center[a]) || !isFinite32(s.Velocity[a]) {
			return fmt.Errorf("%w: liquid source center and velocity must be finite", ErrInvalidConfig)
		}
		if !isFinite32(s.HalfExtents[a]) || s.HalfExtents[a] <= 0 {
			return fmt.Errorf("%w: liquid source halfExtents[%d] %v must be finite and positive", ErrInvalidConfig, a, s.HalfExtents[a])
		}
	}
	return nil
}

func (s LiquidSource) contains(p [3]float32) bool {
	var q [3]float32
	for a := range 3 {
		q[a] = (p[a] - s.Center[a]) / s.HalfExtents[a]
	}
	if s.Shape == SourceBox {
		return abs32(q[0]) <= 1 && abs32(q[1]) <= 1 && abs32(q[2]) <= 1
	}
	return float32(float32(q[0]*q[0])+float32(q[1]*q[1]))+float32(q[2]*q[2]) <= 1
}

// LiquidSnapshot is a deep copy of a LiquidDomain's particles and secondary whitewater at a specific step.
type LiquidSnapshot struct {
	Step              int
	Positions         [][3]float32
	Velocities        [][3]float32
	Whitewater        []WhitewaterParticle
	WhitewaterSubStep uint64
}

// LiquidDomain is a deterministic fixed-step FLIP liquid: particles carry the liquid and its velocity, and a MAC grid with a free surface, static obstacles, and closed walls enforces incompressibility. Setting Workers > 1 runs deterministic parallel Z-slice bucketed P2G, grid, G2P, advection, and SurfaceSDF passes with bit-identical results regardless of Workers or GOMAXPROCS.
type LiquidDomain struct {
	// Workers controls deterministic parallel CPU execution (initialized from LiquidConfig.Workers).
	// Values <= 1 run single-threaded; values > 1 use up to Workers goroutines with bit-identical output.
	Workers int

	cfg        LiquidConfig
	nx, ny, nz int
	n          int
	h          [3]float32
	invH       [3]float32
	half       [3]float32
	minH       float32
	subDt      float32
	stepCount  int

	pos [][3]float32
	vel [][3]float32

	// solidPhi holds the combined (static + dynamic) obstacle signed distance at the (nx+1)*(ny+1)*(nz+1) grid nodes.
	staticSolidPhi   []float32
	solidPhi         []float32
	dynObstacles     []Obstacle
	hasDynamicSolids bool
	hasOpenBoundary  bool
	staticCellSolid  []bool
	dynCellSolid     []bool
	cellSolid        []bool
	liquid           []bool
	count            []int32
	weight           []float32

	// face holds the three MAC face grids: X faces (nx+1)*ny*nz, Y faces nx*(ny+1)*nz, Z faces nx*ny*(nz+1).
	face [3]faceGrid

	// Optional buffers for vorticity confinement, surface tension, and secondary whitewater.
	vortX, vortY, vortZ, vortMag []float32
	vortFX, vortFY, vortFZ       []float32
	surfPhi                      []float32
	surfNX, surfNY, surfNZ       []float32
	surfCurv                     []float32
	whitewater                   []WhitewaterParticle
	exited                       []bool
	wwExited                     []bool
	wwSubStep                    uint64

	pressure []float64
	rhs      []float64
	resid    []float64
	aux      []float64
	search   []float64
	precon   []float64
	cells    []int32

	bucketStart []int32
	bucketItems []int32
	sdfPass     surfaceSDFPass

	pZ           []int32
	zBucketStart []int32
	zBucketItems []int32
	localZCounts []int32
	tileScratch  []float64
	slabChanged  []bool
	slabMaxRHS   []float64
}

type faceGrid struct {
	dims     [3]int
	vel      []float32
	saved    []float32
	w        []float32
	tmp      []float32
	visc     []float32
	valid    []bool
	next     []bool
	solid    []bool
	solidVel []float32
}

func newFaceGrid(nx, ny, nz int) faceGrid {
	n := nx * ny * nz
	return faceGrid{
		dims:     [3]int{nx, ny, nz},
		vel:      make([]float32, n),
		saved:    make([]float32, n),
		w:        make([]float32, n),
		tmp:      make([]float32, n),
		valid:    make([]bool, n),
		next:     make([]bool, n),
		solid:    make([]bool, n),
		solidVel: make([]float32, n),
	}
}

func (f *faceGrid) idx(i, j, k int) int { return i + f.dims[0]*(j+f.dims[1]*k) }

// NewLiquidDomain validates cfg, samples its obstacles on the grid, and returns an empty liquid domain.
func NewLiquidDomain(cfg LiquidConfig) (*LiquidDomain, error) {
	norm, err := cfg.Validate()
	if err != nil {
		return nil, err
	}
	nx, ny, nz := norm.NX, norm.NY, norm.NZ
	d := &LiquidDomain{Workers: norm.Workers, cfg: norm, nx: nx, ny: ny, nz: nz, n: nx * ny * nz}
	dims := [3]int{nx, ny, nz}
	for a := range 3 {
		d.h[a] = norm.Size[a] / float32(dims[a])
		d.invH[a] = 1 / d.h[a]
		d.half[a] = float32(norm.Size[a] * 0.5)
	}
	d.minH = min(d.h[0], d.h[1], d.h[2])
	d.subDt = 1 / float32(norm.StepRate*float32(norm.Substeps))

	for _, b := range norm.Boundaries {
		if b == BoundaryOpen {
			d.hasOpenBoundary = true
			break
		}
	}

	d.staticSolidPhi = make([]float32, (nx+1)*(ny+1)*(nz+1))
	d.solidPhi = make([]float32, (nx+1)*(ny+1)*(nz+1))
	for k := 0; k <= nz; k++ {
		for j := 0; j <= ny; j++ {
			for i := 0; i <= nx; i++ {
				p := [3]float32{
					float32(float32(i)*d.h[0]) - d.half[0],
					float32(float32(j)*d.h[1]) - d.half[1],
					float32(float32(k)*d.h[2]) - d.half[2],
				}
				phi, _, err := obstacleDistance(norm.Obstacles, p)
				if err != nil {
					return nil, err
				}
				idx := i + (nx+1)*(j+(ny+1)*k)
				d.staticSolidPhi[idx] = phi
				d.solidPhi[idx] = phi
			}
		}
	}

	d.staticCellSolid = make([]bool, d.n)
	d.dynCellSolid = make([]bool, d.n)
	d.cellSolid = make([]bool, d.n)
	for k := range nz {
		for j := range ny {
			for i := range nx {
				if err := d.checkResolved(i, j, k); err != nil {
					return nil, err
				}
				solid := d.nodePhi(float32(i)+0.5, float32(j)+0.5, float32(k)+0.5) < 0
				idx := d.cellIdx(i, j, k)
				d.staticCellSolid[idx] = solid
				d.cellSolid[idx] = solid
			}
		}
	}
	d.liquid = make([]bool, d.n)
	d.count = make([]int32, d.n)
	d.weight = make([]float32, d.n)
	d.face[0] = newFaceGrid(nx+1, ny, nz)
	d.face[1] = newFaceGrid(nx, ny+1, nz)
	d.face[2] = newFaceGrid(nx, ny, nz+1)
	d.rebuildFaceSolids(nil)
	if norm.Vorticity > 0 || norm.Whitewater.Enabled {
		d.vortX = make([]float32, d.n)
		d.vortY = make([]float32, d.n)
		d.vortZ = make([]float32, d.n)
		d.vortMag = make([]float32, d.n)
	}
	if norm.Vorticity > 0 {
		d.vortFX = make([]float32, d.n)
		d.vortFY = make([]float32, d.n)
		d.vortFZ = make([]float32, d.n)
	}
	if norm.SurfaceTension > 0 {
		d.surfPhi = make([]float32, d.n)
		d.surfNX = make([]float32, d.n)
		d.surfNY = make([]float32, d.n)
		d.surfNZ = make([]float32, d.n)
		d.surfCurv = make([]float32, d.n)
	}
	d.pressure = make([]float64, d.n)
	d.rhs = make([]float64, d.n)
	d.resid = make([]float64, d.n)
	d.aux = make([]float64, d.n)
	d.search = make([]float64, d.n)
	d.precon = make([]float64, d.n)
	d.bucketStart = make([]int32, d.n+1)
	d.zBucketStart = make([]int32, nz+1)
	d.slabMaxRHS = make([]float64, nz)
	return d, nil
}

// obstacleDistance returns the smallest signed distance of obstacles at p and the index of the obstacle that gives it, or -1 when there are none.
func obstacleDistance(obstacles []Obstacle, p [3]float32) (float32, int, error) {
	phi, nearest := float32(math.MaxFloat32), -1
	for oi, o := range obstacles {
		v := o.SignedDistance(p)
		if math.IsNaN(float64(v)) {
			return 0, 0, fmt.Errorf("%w: obstacle %d returned NaN at %v", ErrInvalidConfig, oi, p)
		}
		if v < phi {
			phi, nearest = v, oi
		}
	}
	return phi, nearest, nil
}

// checkResolved rejects an obstacle that contains the center of cell (i, j, k) while all eight corner nodes of the cell lie outside every obstacle. The node-sampled field cannot see such a feature, so liquid would pass through it.
func (d *LiquidDomain) checkResolved(i, j, k int) error {
	if len(d.cfg.Obstacles) == 0 {
		return nil
	}
	nx1, ny1 := d.nx+1, d.ny+1
	for c := range 8 {
		ci, cj, ck := i+c&1, j+(c>>1)&1, k+(c>>2)&1
		if d.solidPhi[ci+nx1*(cj+ny1*ck)] < 0 {
			return nil
		}
	}
	p := [3]float32{
		float32((float32(i)+0.5)*d.h[0]) - d.half[0],
		float32((float32(j)+0.5)*d.h[1]) - d.half[1],
		float32((float32(k)+0.5)*d.h[2]) - d.half[2],
	}
	phi, oi, err := obstacleDistance(d.cfg.Obstacles, p)
	if err != nil {
		return err
	}
	if phi < 0 {
		return fmt.Errorf("%w: obstacle %d is thinner than the grid resolves at %v; make it at least a cell thick or raise the resolution", ErrInvalidConfig, oi, p)
	}
	return nil
}

// Config returns the normalized configuration used by d.
func (d *LiquidDomain) Config() LiquidConfig { return d.cfg }

// Dims returns the grid resolution (NX, NY, NZ).
func (d *LiquidDomain) Dims() (nx, ny, nz int) { return d.nx, d.ny, d.nz }

// StepCount returns how many fixed steps d has advanced since creation or Reset.
func (d *LiquidDomain) StepCount() int { return d.stepCount }

// Time returns the simulated elapsed time in seconds (StepCount / StepRate).
func (d *LiquidDomain) Time() float64 { return float64(d.stepCount) / float64(d.cfg.StepRate) }

// ParticleCount returns the number of liquid particles.
func (d *LiquidDomain) ParticleCount() int { return len(d.pos) }

// Positions returns the live particle positions in domain-local meters; callers must not change its length.
func (d *LiquidDomain) Positions() [][3]float32 { return d.pos }

// Velocities returns the live particle velocities in m/s, parallel to Positions.
func (d *LiquidDomain) Velocities() [][3]float32 { return d.vel }

// ObstacleDistance trilinearly samples the grid-resolved obstacle signed distance at p (domain-local meters): negative inside an obstacle.
func (d *LiquidDomain) ObstacleDistance(p [3]float32) float32 {
	g := d.gridCoord(p)
	return d.nodePhi(g[0], g[1], g[2])
}

// Reset removes every particle and secondary whitewater particle, restores static-only obstacles, and resets StepCount to zero.
func (d *LiquidDomain) Reset() {
	d.pos = d.pos[:0]
	d.vel = d.vel[:0]
	d.whitewater = d.whitewater[:0]
	d.wwSubStep = 0
	d.stepCount = 0
	if d.hasDynamicSolids || len(d.dynObstacles) > 0 {
		d.dynObstacles = d.dynObstacles[:0]
		d.hasDynamicSolids = false
		copy(d.solidPhi, d.staticSolidPhi)
		copy(d.cellSolid, d.staticCellSolid)
		clear(d.dynCellSolid)
		d.rebuildFaceSolids(nil)
	}
	for a := range 3 {
		clear(d.face[a].vel)
		clear(d.face[a].saved)
	}
}

// Snapshot returns a deep copy of d's particles, secondary whitewater, and step count.
func (d *LiquidDomain) Snapshot() LiquidSnapshot {
	var ww []WhitewaterParticle
	if len(d.whitewater) > 0 {
		ww = append([]WhitewaterParticle(nil), d.whitewater...)
	}
	return LiquidSnapshot{
		Step:              d.stepCount,
		Positions:         append([][3]float32(nil), d.pos...),
		Velocities:        append([][3]float32(nil), d.vel...),
		Whitewater:        ww,
		WhitewaterSubStep: d.wwSubStep,
	}
}

// Restore loads a LiquidSnapshot; it returns false when the snapshot is malformed, exceeds MaxParticles,
// or supplies whitewater state to a domain with Whitewater disabled.
func (d *LiquidDomain) Restore(s LiquidSnapshot) bool {
	if s.Step < 0 || len(s.Positions) != len(s.Velocities) || len(s.Positions) > d.cfg.MaxParticles {
		return false
	}
	if !d.cfg.Whitewater.Enabled && (len(s.Whitewater) > 0 || s.WhitewaterSubStep != 0) {
		return false
	}
	if d.cfg.Whitewater.Enabled && len(s.Whitewater) > d.cfg.Whitewater.MaxParticles {
		return false
	}
	d.pos = append(d.pos[:0], s.Positions...)
	d.vel = append(d.vel[:0], s.Velocities...)
	d.whitewater = append(d.whitewater[:0], s.Whitewater...)
	d.wwSubStep = s.WhitewaterSubStep
	d.stepCount = s.Step
	return true
}

// Hash computes a deterministic 64-bit FNV-1a digest of the grid dimensions, step count, and particle positions and velocities (plus secondary whitewater state when enabled).
func (d *LiquidDomain) Hash() uint64 {
	h := detmath.NewHasher()
	h.WriteString("fluid3d.LiquidDomain.v1")
	h.WriteInt(d.nx)
	h.WriteInt(d.ny)
	h.WriteInt(d.nz)
	h.WriteInt(d.stepCount)
	h.WriteInt(len(d.pos))
	for i := range d.pos {
		for a := range 3 {
			h.WriteFloat32(d.pos[i][a])
			h.WriteFloat32(d.vel[i][a])
		}
	}
	if d.cfg.Whitewater.Enabled {
		h.WriteUint64(d.wwSubStep)
		h.WriteInt(len(d.whitewater))
		for i := range d.whitewater {
			w := d.whitewater[i]
			for a := range 3 {
				h.WriteFloat32(w.Pos[a])
				h.WriteFloat32(w.Vel[a])
			}
			h.WriteFloat32(w.Age)
			h.WriteFloat32(w.MaxAge)
			h.WriteInt(int(w.Kind))
		}
	}
	return h.Sum64()
}

// Fill seeds particles at ParticlesPerAxis^3 jittered positions per cell inside src, skipping solids, and returns how many it added before reaching MaxParticles.
func (d *LiquidDomain) Fill(src LiquidSource) (int, error) {
	if err := src.Validate(); err != nil {
		return 0, err
	}
	before := len(d.pos)
	d.emit(src, 0, math.MaxUint64, true)
	return len(d.pos) - before, nil
}

// Step advances the liquid by one fixed step (1 / StepRate seconds). Each source tops up the cells it covers to ParticlesPerAxis^3 particles and sets the velocity of particles inside it; invalid sources are skipped.
func (d *LiquidDomain) Step(sources ...LiquidSource) {
	for sub := range d.cfg.Substeps {
		subIndex := uint64(d.stepCount*d.cfg.Substeps + sub)
		if len(sources) > 0 {
			d.countParticles()
			for si, src := range sources {
				if src.Validate() == nil {
					d.emit(src, uint64(si), subIndex, false)
				}
			}
		}
		splits := d.cflSplits(d.subDt)
		dt := d.subDt / float32(splits)
		for range splits {
			d.advance(dt)
		}
	}
	d.stepCount++
}

func (d *LiquidDomain) cellIdx(i, j, k int) int { return i + d.nx*(j+d.ny*k) }

// gridCoord converts domain-local meters to grid coordinates in cell units, where cell i spans [i, i+1].
func (d *LiquidDomain) gridCoord(p [3]float32) [3]float32 {
	return [3]float32{
		float32((p[0] + d.half[0]) * d.invH[0]),
		float32((p[1] + d.half[1]) * d.invH[1]),
		float32((p[2] + d.half[2]) * d.invH[2]),
	}
}

func (d *LiquidDomain) nodePhi(gx, gy, gz float32) float32 {
	return sampleGrid3D(d.solidPhi, d.nx+1, d.ny+1, d.nz+1, gx, gy, gz, false)
}

// cellOf returns the clamped cell index containing grid coordinate g.
func (d *LiquidDomain) cellOf(g [3]float32) int {
	i := clampInt(int(g[0]), 0, d.nx-1)
	j := clampInt(int(g[1]), 0, d.ny-1)
	k := clampInt(int(g[2]), 0, d.nz-1)
	return d.cellIdx(i, j, k)
}

func (d *LiquidDomain) countParticles() {
	clear(d.count)
	for i := range d.pos {
		d.count[d.cellOf(d.gridCoord(d.pos[i]))]++
	}
}

// emit seeds particles of src. With fill set it seeds every slot; otherwise it tops each cell up to the per-cell target and drives particles already inside src.
func (d *LiquidDomain) emit(src LiquidSource, srcIdx, subIndex uint64, fill bool) {
	if !fill {
		for i := range d.pos {
			if src.contains(d.pos[i]) {
				d.vel[i] = src.Velocity
			}
		}
	}
	ppa := d.cfg.ParticlesPerAxis
	target := int32(ppa * ppa * ppa)
	var lo, hi [3]int
	dims := [3]int{d.nx, d.ny, d.nz}
	for a := range 3 {
		lo[a] = clampInt(int(math.Floor(float64((src.Center[a]-src.HalfExtents[a]+d.half[a])*d.invH[a]))), 0, dims[a]-1)
		hi[a] = clampInt(int(math.Floor(float64((src.Center[a]+src.HalfExtents[a]+d.half[a])*d.invH[a]))), 0, dims[a]-1)
	}
	invPPA := 1 / float32(ppa)
	for k := lo[2]; k <= hi[2]; k++ {
		for j := lo[1]; j <= hi[1]; j++ {
			for i := lo[0]; i <= hi[0]; i++ {
				c := d.cellIdx(i, j, k)
				if d.cellSolid[c] {
					continue
				}
				missing := target
				if !fill {
					missing = target - d.count[c]
				}
				for slot := int32(0); slot < target && missing > 0; slot++ {
					if len(d.pos) >= d.cfg.MaxParticles {
						return
					}
					sx, sy, sz := int(slot)%ppa, (int(slot)/ppa)%ppa, int(slot)/(ppa*ppa)
					jx, jy, jz := seededCellJitter(d.cfg.Seed, subIndex, srcIdx*uint64(target)+uint64(slot), i, j, k)
					// Jitter within the middle half of each sub-cell keeps seeded particles apart; seededCellJitter already scales jy to [-0.25, 0.25].
					g := [3]float32{
						float32(i) + float32((float32(sx)+0.5+float32(jx*0.25))*invPPA),
						float32(j) + float32((float32(sy)+0.5+jy)*invPPA),
						float32(k) + float32((float32(sz)+0.5+float32(jz*0.25))*invPPA),
					}
					p := [3]float32{
						float32(g[0]*d.h[0]) - d.half[0],
						float32(g[1]*d.h[1]) - d.half[1],
						float32(g[2]*d.h[2]) - d.half[2],
					}
					if !src.contains(p) || d.nodePhi(g[0], g[1], g[2]) < 0 {
						continue
					}
					d.pos = append(d.pos, p)
					d.vel = append(d.vel, src.Velocity)
					d.count[c]++
					missing--
				}
			}
		}
	}
}

// cflSplits returns how many pieces dt needs so no particle crosses more than one cell per piece.
func (d *LiquidDomain) cflSplits(dt float32) int {
	var vmax2 float32
	for i := range d.vel {
		v := d.vel[i]
		vmax2 = max(vmax2, float32(float32(v[0]*v[0])+float32(v[1]*v[1]))+float32(v[2]*v[2]))
	}
	g := d.cfg.Gravity
	gmag := sqrt32(float32(float32(g[0]*g[0])+float32(g[1]*g[1])) + float32(g[2]*g[2]))
	travel := float32((sqrt32(vmax2) + float32(gmag*dt)) * dt)
	splits := int(math.Ceil(float64(travel / d.minH)))
	return clampInt(splits, 1, liquidMaxSplits)
}
