package fluid3d

import (
	"math"
	"runtime"
	"sync"

	"github.com/nsgo-dev/game/internal/detmath"
)

const (
	// pressureSOROmega is the over-relaxation factor for red-black Gauss-Seidel pressure projection.
	pressureSOROmega float32 = 1.4
	// parallelCellThreshold is the minimum total cell count before slab workers are spawned.
	parallelCellThreshold = 16384
	// minScalarThreshold zeros subnormal / negligible scalar tails after decay for bit-clean grids.
	minScalarThreshold float32 = 1e-7
)

// Snapshot is an immutable deep copy of a Domain's simulation state at a specific step,
// used for deterministic checkpointing and timeline seeking.
type Snapshot struct {
	Step        int
	Density     []float32
	Temperature []float32
	VelX        []float32
	VelY        []float32
	VelZ        []float32
}

// Domain holds the grids and scratch buffers for a deterministic fixed-step 3D gas simulation.
type Domain struct {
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

	return &Domain{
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
	}, nil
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
	clear(d.velX)
	clear(d.velX2)
	clear(d.velY)
	clear(d.velY2)
	clear(d.velZ)
	clear(d.velZ2)
	clear(d.div)
	clear(d.pressure)
	d.stepCount = 0
}

// Snapshot returns a deep copy of d's current simulation fields and step count.
func (d *Domain) Snapshot() Snapshot {
	dup := func(src []float32) []float32 {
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
	}
}

// Restore loads a Snapshot produced by a domain with matching dimensions.
func (d *Domain) Restore(s Snapshot) bool {
	if s.Step < 0 ||
		len(s.Density) != len(d.density) ||
		len(s.Temperature) != len(d.temp) ||
		len(s.VelX) != len(d.velX) ||
		len(s.VelY) != len(d.velY) ||
		len(s.VelZ) != len(d.velZ) {
		return false
	}
	copy(d.density, s.Density)
	copy(d.temp, s.Temperature)
	copy(d.velX, s.VelX)
	copy(d.velY, s.VelY)
	copy(d.velZ, s.VelZ)
	clear(d.pressure)
	d.stepCount = s.Step
	return true
}

// Hash computes a deterministic 64-bit FNV-1a digest of the grid dimensions, step count,
// density, temperature, and MAC velocity grids using canonical IEEE-754 float32 bits.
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
	return h.Sum64()
}

// Step advances the fluid simulation by one fixed step (1 / StepRate seconds),
// injecting any active sources during each substep.
func (d *Domain) Step(sources ...Source) {
	for sub := 0; sub < d.cfg.Substeps; sub++ {
		subIndex := uint64(d.stepCount*d.cfg.Substeps + sub)
		d.advectVelocity(d.subDt)
		if len(sources) > 0 {
			d.injectSources(sources, d.subDt, subIndex)
		}
		if d.cfg.Buoyancy > 0 || d.cfg.HeatBuoyancy > 0 {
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
	}
	d.stepCount++
}

func (d *Domain) cellIdx(i, j, k int) int { return i + d.nx*(j+d.ny*k) }
func (d *Domain) uIdx(i, j, k int) int    { return i + (d.nx+1)*(j+d.ny*k) }
func (d *Domain) vIdx(i, j, k int) int    { return i + d.nx*(j+(d.ny+1)*k) }
func (d *Domain) wIdx(i, j, k int) int    { return i + d.nx*(j+d.ny*k) }

// parallelZ executes fn(kStart, kEnd) across deterministic Z-slab partitions.
// Callers must ensure writes in [kStart, kEnd) never alias another slab.
func (d *Domain) parallelZ(zCount int, fn func(k0, k1 int)) {
	workers := runtime.GOMAXPROCS(0)
	if d.n < parallelCellThreshold || workers <= 1 || zCount < 2 {
		fn(0, zCount)
		return
	}
	if workers > zCount {
		workers = zCount
	}
	var wg sync.WaitGroup
	wg.Add(workers)
	base := zCount / workers
	rem := zCount % workers
	k := 0
	for w := 0; w < workers; w++ {
		span := base
		if w < rem {
			span++
		}
		k0, k1 := k, k+span
		k = k1
		go func(a, b int) {
			defer wg.Done()
			fn(a, b)
		}(k0, k1)
	}
	wg.Wait()
}

func (d *Domain) injectSources(sources []Source, dt float32, subIndex uint64) {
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
		if src.Rate == 0 && src.Temperature == 0 && src.Velocity == ([3]float32{}) {
			continue
		}
		m := src.DomainToSource
		if !isFiniteMat4(m) {
			continue
		}
		if isZeroMat4(m) {
			m = identityMat4()
		}
		// Compute tight cell AABB if DomainToSource is invertible, else scan all cells.
		i0, i1 := 0, nx
		j0, j1 := 0, ny
		k0, k1 := 0, nz
		if inv, ok := invertMat4(m); ok {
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
		// Blend temperature and velocity smoothly toward the source's target values at a rate
		// invariant to substeps: alpha = (k*dt)/(1 + k*dt).
		heatRate := float32(60.0 * dt)
		heatAlpha := heatRate / (1 + heatRate)
		velRate := float32(10.0 * dt)
		velAlpha := velRate / (1 + velRate)
		// Seeded curl perturbation breaks symmetry in centered plumes when vorticity is enabled.
		jitterAmp := float32(float32(d.cfg.Vorticity*3.0) * dt)

		for k := k0; k < k1; k++ {
			pz := float32((float32(k)+0.5)*invNZ) - 0.5
			for j := j0; j < j1; j++ {
				py := float32((float32(j)+0.5)*invNY) - 0.5
				rowOff := d.nx * (j + d.ny*k)
				for i := i0; i < i1; i++ {
					px := float32((float32(i)+0.5)*invNX) - 0.5
					qx, qy, qz := transformPointMat4(m, px, py, pz)
					falloff := sourceFalloff(src.Shape, qx, qy, qz)
					if !(falloff > 0) {
						continue
					}
					idx := rowOff + i
					if rateDt > 0 {
						d.density[idx] = d.density[idx] + float32(rateDt*falloff)
					}
					if src.Temperature > 0 {
						targetT := float32(src.Temperature * falloff)
						curT := d.temp[idx]
						if targetT > curT {
							d.temp[idx] = curT + float32(heatAlpha*(targetT-curT))
						}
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
						d.velX[u0] = d.velX[u0] + half
						d.velX[u0+1] = d.velX[u0+1] + half
					}
					if src.Velocity[1] != 0 || jy != 0 {
						v0 := d.vIdx(i, j, k)
						delta := float32(va*src.Velocity[1]) + jy
						half := float32(delta * 0.5)
						d.velY[v0] = d.velY[v0] + half
						d.velY[v0+d.nx] = d.velY[v0+d.nx] + half
					}
					if src.Velocity[2] != 0 || jz != 0 {
						w0 := d.wIdx(i, j, k)
						delta := float32(va*src.Velocity[2]) + jz
						half := float32(delta * 0.5)
						d.velZ[w0] = d.velZ[w0] + half
						d.velZ[w0+d.nx*d.ny] = d.velZ[w0+d.nx*d.ny] + half
					}
				}
			}
		}
	}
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
	nx, ny, nz := d.nx, d.ny, d.nz
	bDens := float32(d.cfg.Buoyancy * float32(0.5*dt))
	bTemp := float32(d.cfg.HeatBuoyancy * float32(0.5*dt))
	d.parallelZ(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := 1; j < ny; j++ {
				cRow0 := nx * ((j - 1) + ny*k)
				cRow1 := nx * (j + ny*k)
				vRow := nx * (j + (ny+1)*k)
				for i := 0; i < nx; i++ {
					densSum := d.density[cRow0+i] + d.density[cRow1+i]
					tempSum := d.temp[cRow0+i] + d.temp[cRow1+i]
					acc := float32(bDens*densSum) + float32(bTemp*tempSum)
					d.velY[vRow+i] = d.velY[vRow+i] + acc
				}
			}
		}
	})
}

func (d *Domain) applyVorticityConfinement(dt float32) {
	nx, ny, nz := d.nx, d.ny, d.nz
	if nx < 3 || ny < 3 || nz < 3 {
		return
	}
	inv2Dx := float32(0.5 * d.invDx)
	inv2Dy := float32(0.5 * d.invDy)
	inv2Dz := float32(0.5 * d.invDz)

	// Pass 1: compute vorticity omega = curl(u_cell) and |omega|.
	d.parallelZ(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := 0; j < ny; j++ {
				row := nx * (j + ny*k)
				if k == 0 || k == nz-1 || j == 0 || j == ny-1 {
					for i := 0; i < nx; i++ {
						idx := row + i
						d.vortX[idx] = 0
						d.vortY[idx] = 0
						d.vortZ[idx] = 0
						d.vortMag[idx] = 0
					}
					continue
				}
				d.vortX[row] = 0
				d.vortY[row] = 0
				d.vortZ[row] = 0
				d.vortMag[row] = 0
				d.vortX[row+nx-1] = 0
				d.vortY[row+nx-1] = 0
				d.vortZ[row+nx-1] = 0
				d.vortMag[row+nx-1] = 0

				for i := 1; i < nx-1; i++ {
					// Cell-centered velocity components at neighbor cells.
					dwDy := float32((d.cellW(i, j+1, k) - d.cellW(i, j-1, k)) * inv2Dy)
					dvDz := float32((d.cellV(i, j, k+1) - d.cellV(i, j, k-1)) * inv2Dz)
					duDz := float32((d.cellU(i, j, k+1) - d.cellU(i, j, k-1)) * inv2Dz)
					dwDx := float32((d.cellW(i+1, j, k) - d.cellW(i-1, j, k)) * inv2Dx)
					dvDx := float32((d.cellV(i+1, j, k) - d.cellV(i-1, j, k)) * inv2Dx)
					duDy := float32((d.cellU(i, j+1, k) - d.cellU(i, j-1, k)) * inv2Dy)

					wx := dwDy - dvDz
					wy := duDz - dwDx
					wz := dvDx - duDy
					idx := row + i
					d.vortX[idx] = wx
					d.vortY[idx] = wy
					d.vortZ[idx] = wz
					magSq := float32(float32(wx*wx)+float32(wy*wy)) + float32(wz*wz)
					d.vortMag[idx] = sqrt32(magSq)
				}
			}
		}
	})

	// Pass 2: compute confinement force per cell into (div, pressure, lightTau) scratch and apply to MAC faces.
	// Using existing scratch slices (div = fx, pressure = fy, lightTau = fz) keeps zero extra allocations.
	// Scale user-facing vorticity (typically 0..1) by 10 to match Fedkiw's confinement strength scale.
	coeff := float32(float32(float32(d.cfg.Vorticity*10.0)*d.cellH) * dt)
	d.parallelZ(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := 0; j < ny; j++ {
				row := nx * (j + ny*k)
				if k == 0 || k == nz-1 || j == 0 || j == ny-1 {
					for i := 0; i < nx; i++ {
						idx := row + i
						d.div[idx] = 0
						d.pressure[idx] = 0
						d.lightTau[idx] = 0
					}
					continue
				}
				d.div[row], d.pressure[row], d.lightTau[row] = 0, 0, 0
				d.div[row+nx-1], d.pressure[row+nx-1], d.lightTau[row+nx-1] = 0, 0, 0
				for i := 1; i < nx-1; i++ {
					idx := row + i
					gx := float32((d.vortMag[idx+1] - d.vortMag[idx-1]) * inv2Dx)
					gy := float32((d.vortMag[idx+nx] - d.vortMag[idx-nx]) * inv2Dy)
					gz := float32((d.vortMag[idx+nx*ny] - d.vortMag[idx-nx*ny]) * inv2Dz)
					gLen := sqrt32(float32(float32(gx*gx)+float32(gy*gy))+float32(gz*gz)) + 1e-5
					invLen := 1 / gLen
					nxv := float32(gx * invLen)
					nyv := float32(gy * invLen)
					nzv := float32(gz * invLen)

					wx, wy, wz := d.vortX[idx], d.vortY[idx], d.vortZ[idx]
					fx := float32(nyv*wz) - float32(nzv*wy)
					fy := float32(nzv*wx) - float32(nxv*wz)
					fz := float32(nxv*wy) - float32(nyv*wx)
					d.div[idx] = float32(fx * coeff)
					d.pressure[idx] = float32(fy * coeff)
					d.lightTau[idx] = float32(fz * coeff)
				}
			}
		}
	})

	// Apply cell forces symmetrically to interior MAC faces (parallelized by Z).
	d.parallelZ(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := 0; j < ny; j++ {
				cRow := nx * (j + ny*k)
				uRow := (nx + 1) * (j + ny*k)
				for i := 1; i < nx; i++ {
					d.velX[uRow+i] = d.velX[uRow+i] + float32((d.div[cRow+i-1]+d.div[cRow+i])*0.5)
				}
				if j > 0 {
					cRowPrev := nx * ((j - 1) + ny*k)
					vRow := nx * (j + (ny+1)*k)
					for i := 0; i < nx; i++ {
						d.velY[vRow+i] = d.velY[vRow+i] + float32((d.pressure[cRowPrev+i]+d.pressure[cRow+i])*0.5)
					}
				}
				if k > 0 {
					cRowPrev := nx * (j + ny*(k-1))
					wRow := nx * (j + ny*k)
					for i := 0; i < nx; i++ {
						d.velZ[wRow+i] = d.velZ[wRow+i] + float32((d.lightTau[cRowPrev+i]+d.lightTau[cRow+i])*0.5)
					}
				}
			}
		}
	})
}

func (d *Domain) enforceVelocityBoundaries() {
	if d.cfg.Boundary != BoundaryClosed {
		return
	}
	nx, ny, nz := d.nx, d.ny, d.nz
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

func (d *Domain) projectPressure() {
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	invDx, invDy, invDz := d.invDx, d.invDy, d.invDz

	// Compute velocity divergence per cell and zero initial pressure guess.
	d.parallelZ(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := 0; j < ny; j++ {
				cRow := nx * (j + ny*k)
				uRow := (nx + 1) * (j + ny*k)
				vRow0 := nx * (j + (ny+1)*k)
				vRow1 := vRow0 + nx
				wRow0 := cRow
				wRow1 := wRow0 + plane
				for i := 0; i < nx; i++ {
					du := float32((d.velX[uRow+i+1] - d.velX[uRow+i]) * invDx)
					dv := float32((d.velY[vRow1+i] - d.velY[vRow0+i]) * invDy)
					dw := float32((d.velZ[wRow1+i] - d.velZ[wRow0+i]) * invDz)
					idx := cRow + i
					d.div[idx] = (du + dv) + dw
					d.pressure[idx] = 0
				}
			}
		}
	})

	ax, ay, az := d.ax, d.ay, d.az
	open := d.cfg.Boundary == BoundaryOpen
	omega := pressureSOROmega

	// Red-black Gauss-Seidel iterations: color 0 = (i+j+k)%2==0, color 1 = (i+j+k)%2==1.
	// Opposite colors have no read/write overlap, so Z-slab parallelism is bit-identical to sequential.
	for iter := 0; iter < d.cfg.PressureIterations; iter++ {
		for color := 0; color < 2; color++ {
			d.parallelZ(nz, func(k0, k1 int) {
				for k := k0; k < k1; k++ {
					for j := 0; j < ny; j++ {
						row := nx * (j + ny*k)
						startI := (j + k + color) & 1
						for i := startI; i < nx; i += 2 {
							idx := row + i
							var sum, diag float32
							if i > 0 {
								sum = sum + float32(ax*d.pressure[idx-1])
								diag = diag + ax
							} else if open {
								diag = diag + ax
							}
							if i+1 < nx {
								sum = sum + float32(ax*d.pressure[idx+1])
								diag = diag + ax
							} else if open {
								diag = diag + ax
							}
							if j > 0 {
								sum = sum + float32(ay*d.pressure[idx-nx])
								diag = diag + ay
							} else if open {
								diag = diag + ay
							}
							if j+1 < ny {
								sum = sum + float32(ay*d.pressure[idx+nx])
								diag = diag + ay
							} else if open {
								diag = diag + ay
							}
							if k > 0 {
								sum = sum + float32(az*d.pressure[idx-plane])
								diag = diag + az
							} else if open {
								diag = diag + az
							}
							if k+1 < nz {
								sum = sum + float32(az*d.pressure[idx+plane])
								diag = diag + az
							} else if open {
								diag = diag + az
							}
							if diag > 0 {
								pNew := (sum - d.div[idx]) / diag
								old := d.pressure[idx]
								d.pressure[idx] = old + float32(omega*(pNew-old))
							}
						}
					}
				}
			})
		}
	}

	// Subtract pressure gradient from MAC velocity faces.
	d.parallelZ(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := 0; j < ny; j++ {
				cRow := nx * (j + ny*k)
				uRow := (nx + 1) * (j + ny*k)
				for i := 1; i < nx; i++ {
					d.velX[uRow+i] = d.velX[uRow+i] - float32((d.pressure[cRow+i]-d.pressure[cRow+i-1])*invDx)
				}
				if open {
					d.velX[uRow] = d.velX[uRow] - float32(d.pressure[cRow]*invDx)
					d.velX[uRow+nx] = d.velX[uRow+nx] - float32(-d.pressure[cRow+nx-1]*invDx)
				}
				if j > 0 {
					cRowPrev := cRow - nx
					vRow := nx * (j + (ny+1)*k)
					for i := 0; i < nx; i++ {
						d.velY[vRow+i] = d.velY[vRow+i] - float32((d.pressure[cRow+i]-d.pressure[cRowPrev+i])*invDy)
					}
				}
			}
			if open {
				cBottom := nx * (0 + ny*k)
				vBottom := nx * (0 + (ny+1)*k)
				cTop := nx * ((ny - 1) + ny*k)
				vTop := nx * (ny + (ny+1)*k)
				for i := 0; i < nx; i++ {
					d.velY[vBottom+i] = d.velY[vBottom+i] - float32(d.pressure[cBottom+i]*invDy)
					d.velY[vTop+i] = d.velY[vTop+i] - float32(-d.pressure[cTop+i]*invDy)
				}
			}
		}
	})

	d.parallelZ(nz+1, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			wPlane := k * plane
			if k > 0 && k < nz {
				cCur := k * plane
				cPrev := (k - 1) * plane
				for idx := 0; idx < plane; idx++ {
					d.velZ[wPlane+idx] = d.velZ[wPlane+idx] - float32((d.pressure[cCur+idx]-d.pressure[cPrev+idx])*invDz)
				}
			} else if open {
				if k == 0 {
					for idx := 0; idx < plane; idx++ {
						d.velZ[idx] = d.velZ[idx] - float32(d.pressure[idx]*invDz)
					}
				} else {
					cLast := (nz - 1) * plane
					for idx := 0; idx < plane; idx++ {
						d.velZ[wPlane+idx] = d.velZ[wPlane+idx] - float32(-d.pressure[cLast+idx]*invDz)
					}
				}
			}
		}
	})
	d.enforceVelocityBoundaries()
}

func (d *Domain) advectVelocity(dt float32) {
	nx, ny, nz := d.nx, d.ny, d.nz
	dtInvDx := float32(dt * d.invDx)
	dtInvDy := float32(dt * d.invDy)
	dtInvDz := float32(dt * d.invDz)
	open := d.cfg.Boundary == BoundaryOpen

	// Advect velX on (nx+1) x ny x nz.
	d.parallelZ(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := 0; j < ny; j++ {
				uRow := (nx + 1) * (j + ny*k)
				for i := 0; i <= nx; i++ {
					vx := d.velX[uRow+i]
					il := i - 1
					if il < 0 {
						il = 0
					}
					ir := i
					if ir >= nx {
						ir = nx - 1
					}
					v00 := d.velY[d.vIdx(il, j, k)]
					v10 := d.velY[d.vIdx(ir, j, k)]
					v01 := d.velY[d.vIdx(il, j+1, k)]
					v11 := d.velY[d.vIdx(ir, j+1, k)]
					vy := float32(((v00 + v10) + (v01 + v11)) * 0.25)

					w00 := d.velZ[d.wIdx(il, j, k)]
					w10 := d.velZ[d.wIdx(ir, j, k)]
					w01 := d.velZ[d.wIdx(il, j, k+1)]
					w11 := d.velZ[d.wIdx(ir, j, k+1)]
					vz := float32(((w00 + w10) + (w01 + w11)) * 0.25)

					sx := float32(i) - float32(vx*dtInvDx)
					sy := float32(j) - float32(vy*dtInvDy)
					sz := float32(k) - float32(vz*dtInvDz)
					d.velX2[uRow+i] = sampleGrid3D(d.velX, nx+1, ny, nz, sx, sy, sz, open)
				}
			}
		}
	})

	// Advect velY on nx x (ny+1) x nz.
	d.parallelZ(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := 0; j <= ny; j++ {
				vRow := nx * (j + (ny+1)*k)
				jl := j - 1
				if jl < 0 {
					jl = 0
				}
				jr := j
				if jr >= ny {
					jr = ny - 1
				}
				for i := 0; i < nx; i++ {
					vy := d.velY[vRow+i]
					u00 := d.velX[d.uIdx(i, jl, k)]
					u10 := d.velX[d.uIdx(i+1, jl, k)]
					u01 := d.velX[d.uIdx(i, jr, k)]
					u11 := d.velX[d.uIdx(i+1, jr, k)]
					vx := float32(((u00 + u10) + (u01 + u11)) * 0.25)

					w00 := d.velZ[d.wIdx(i, jl, k)]
					w10 := d.velZ[d.wIdx(i, jr, k)]
					w01 := d.velZ[d.wIdx(i, jl, k+1)]
					w11 := d.velZ[d.wIdx(i, jr, k+1)]
					vz := float32(((w00 + w10) + (w01 + w11)) * 0.25)

					sx := float32(i) - float32(vx*dtInvDx)
					sy := float32(j) - float32(vy*dtInvDy)
					sz := float32(k) - float32(vz*dtInvDz)
					d.velY2[vRow+i] = sampleGrid3D(d.velY, nx, ny+1, nz, sx, sy, sz, open)
				}
			}
		}
	})

	// Advect velZ on nx x ny x (nz+1).
	d.parallelZ(nz+1, func(k0, k1 int) {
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
				for i := 0; i < nx; i++ {
					vz := d.velZ[wRow+i]
					u00 := d.velX[d.uIdx(i, j, kl)]
					u10 := d.velX[d.uIdx(i+1, j, kl)]
					u01 := d.velX[d.uIdx(i, j, kr)]
					u11 := d.velX[d.uIdx(i+1, j, kr)]
					vx := float32(((u00 + u10) + (u01 + u11)) * 0.25)

					v00 := d.velY[d.vIdx(i, j, kl)]
					v10 := d.velY[d.vIdx(i, j+1, kl)]
					v01 := d.velY[d.vIdx(i, j, kr)]
					v11 := d.velY[d.vIdx(i, j+1, kr)]
					vy := float32(((v00 + v10) + (v01 + v11)) * 0.25)

					sx := float32(i) - float32(vx*dtInvDx)
					sy := float32(j) - float32(vy*dtInvDy)
					sz := float32(k) - float32(vz*dtInvDz)
					d.velZ2[wRow+i] = sampleGrid3D(d.velZ, nx, ny, nz+1, sx, sy, sz, open)
				}
			}
		}
	})

	d.velX, d.velX2 = d.velX2, d.velX
	d.velY, d.velY2 = d.velY2, d.velY
	d.velZ, d.velZ2 = d.velZ2, d.velZ
}

func (d *Domain) advectScalars(dt float32) {
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	dtInvDx := float32(dt * d.invDx)
	dtInvDy := float32(dt * d.invDy)
	dtInvDz := float32(dt * d.invDz)
	open := d.cfg.Boundary == BoundaryOpen

	d.parallelZ(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := 0; j < ny; j++ {
				cRow := nx * (j + ny*k)
				uRow := (nx + 1) * (j + ny*k)
				vRow0 := nx * (j + (ny+1)*k)
				vRow1 := vRow0 + nx
				wRow0 := cRow
				wRow1 := wRow0 + plane
				for i := 0; i < nx; i++ {
					vx := float32((d.velX[uRow+i] + d.velX[uRow+i+1]) * 0.5)
					vy := float32((d.velY[vRow0+i] + d.velY[vRow1+i]) * 0.5)
					vz := float32((d.velZ[wRow0+i] + d.velZ[wRow1+i]) * 0.5)

					sx := float32(i) - float32(vx*dtInvDx)
					sy := float32(j) - float32(vy*dtInvDy)
					sz := float32(k) - float32(vz*dtInvDz)

					idx := cRow + i
					d.density2[idx] = sampleGrid3D(d.density, nx, ny, nz, sx, sy, sz, open)
					d.temp2[idx] = sampleGrid3D(d.temp, nx, ny, nz, sx, sy, sz, open)
				}
			}
		}
	})

	d.density, d.density2 = d.density2, d.density
	d.temp, d.temp2 = d.temp2, d.temp
}

func (d *Domain) applyDecay(dt float32) {
	densFactor := 1 / (1 + float32(d.cfg.Dissipation*dt))
	tempFactor := 1 / (1 + float32(d.cfg.Cooling*dt))
	nx, ny, nz := d.nx, d.ny, d.nz
	d.parallelZ(nz, func(k0, k1 int) {
		start := k0 * nx * ny
		end := k1 * nx * ny
		for idx := start; idx < end; idx++ {
			if d.cfg.Dissipation > 0 {
				v := float32(d.density[idx] * densFactor)
				if v < minScalarThreshold {
					v = 0
				}
				d.density[idx] = v
			}
			if d.cfg.Cooling > 0 {
				v := float32(d.temp[idx] * tempFactor)
				if v < minScalarThreshold {
					v = 0
				}
				d.temp[idx] = v
			}
		}
	})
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
