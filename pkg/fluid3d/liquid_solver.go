package fluid3d

import "math"

// advance runs one FLIP step of dt seconds: particles to grid, forces, pressure projection with a free surface, grid to particles, particle advection, and optional secondary whitewater.
func (d *LiquidDomain) advance(dt float32) {
	d.bucketParticlesZ()
	d.markLiquid()
	d.particlesToGrid()
	for a := range 3 {
		f := &d.face[a]
		d.extrapolate(f)
		applySolidFaces(f)
		copy(f.saved, f.vel)
	}
	d.applyGravity(dt)
	if d.cfg.SurfaceTension > 0 {
		d.applySurfaceTension(dt)
	}
	if d.cfg.Vorticity > 0 || d.cfg.Whitewater.Enabled {
		d.computeLiquidVorticity()
		if d.cfg.Vorticity > 0 {
			d.applyLiquidVorticityConfinement(dt)
		}
	}
	if d.cfg.Viscosity > 0 || d.cfg.ViscosityField != nil {
		d.applyViscosity(dt)
	}
	d.project(dt)
	for a := range 3 {
		f := &d.face[a]
		d.markFluidFaces(a)
		d.extrapolate(f)
		applySolidFaces(f)
	}
	d.gridToParticles()
	d.advectParticles(dt)
	if d.cfg.Whitewater.Enabled {
		d.stepWhitewater(dt)
	}
}

// markLiquid flags non-solid cells holding at least one particle and splats the particle density used for volume correction.
func (d *LiquidDomain) markLiquid() {
	clear(d.count)
	clear(d.weight)
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	// Count particles and flag liquid cells per Z-slice (strictly disjoint Z-planes).
	d.runParallelRange(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for _, pi := range d.zBucketItems[d.zBucketStart[k]:d.zBucketStart[k+1]] {
				g := d.gridCoord(d.pos[pi])
				i := clampInt(int(g[0]), 0, nx-1)
				j := clampInt(int(g[1]), 0, ny-1)
				d.count[i+nx*(j+ny*k)]++
			}
			base := k * plane
			for off := range plane {
				c := base + off
				d.liquid[c] = d.count[c] > 0 && !d.cellSolid[c]
			}
		}
	})
	// Splat particle density weights in 3 disjoint Z-slice color passes so every cell receives
	// additions in the exact same deterministic order regardless of d.Workers.
	dims := [3]int{nx, ny, nz}
	d.runZColorPasses(func(k int) {
		for _, pi := range d.zBucketItems[d.zBucketStart[k]:d.zBucketStart[k+1]] {
			g := d.gridCoord(d.pos[pi])
			splatTrilinear(d.weight, nil, dims, g[0]-0.5, g[1]-0.5, g[2]-0.5, 1, true)
		}
	})
}

// splatTrilinear adds val (and the weight itself to wgrid when non-nil) to the eight grid samples around index coordinate (x, y, z). Samples outside the grid are skipped, or with clampEdges folded onto the nearest edge sample so a particle's whole weight stays in the grid.
func splatTrilinear(grid, wgrid []float32, dims [3]int, x, y, z, val float32, clampEdges bool) {
	fx, fy, fz := float32(math.Floor(float64(x))), float32(math.Floor(float64(y))), float32(math.Floor(float64(z)))
	i0, j0, k0 := int(fx), int(fy), int(fz)
	tx, ty, tz := x-fx, y-fy, z-fz
	for dk := range 2 {
		k := k0 + dk
		if k < 0 || k >= dims[2] {
			if !clampEdges {
				continue
			}
			k = clampInt(k, 0, dims[2]-1)
		}
		wz := tz
		if dk == 0 {
			wz = 1 - tz
		}
		for dj := range 2 {
			j := j0 + dj
			if j < 0 || j >= dims[1] {
				if !clampEdges {
					continue
				}
				j = clampInt(j, 0, dims[1]-1)
			}
			wy := ty
			if dj == 0 {
				wy = 1 - ty
			}
			for di := range 2 {
				i := i0 + di
				if i < 0 || i >= dims[0] {
					if !clampEdges {
						continue
					}
					i = clampInt(i, 0, dims[0]-1)
				}
				wx := tx
				if di == 0 {
					wx = 1 - tx
				}
				w := float32(float32(wx*wy) * wz)
				idx := i + dims[0]*(j+dims[1]*k)
				grid[idx] += float32(w * val)
				if wgrid != nil {
					wgrid[idx] += w
				}
			}
		}
	}
}

// faceCoord converts a grid coordinate to face-grid index coordinates for axis a, whose faces sit at integer a and half-integer other axes.
func faceCoord(g [3]float32, a int) [3]float32 {
	out := [3]float32{g[0] - 0.5, g[1] - 0.5, g[2] - 0.5}
	out[a] = g[a]
	return out
}

func (d *LiquidDomain) particlesToGrid() {
	for a := range 3 {
		f := &d.face[a]
		clear(f.vel)
		clear(f.w)
	}
	// Deterministic 3-color Z-slice scatter: every particle in Z-slice k only writes to
	// Z-slices {k-1, k, k+1} (X/Y faces) or {k, k+1} (Z faces), so slices with the same
	// k%3 are strictly disjoint and produce bit-identical sums for any d.Workers.
	d.runZColorPasses(func(k int) {
		for _, pi := range d.zBucketItems[d.zBucketStart[k]:d.zBucketStart[k+1]] {
			g := d.gridCoord(d.pos[pi])
			v := d.vel[pi]
			for a := range 3 {
				f := &d.face[a]
				fc := faceCoord(g, a)
				splatTrilinear(f.vel, f.w, f.dims, fc[0], fc[1], fc[2], v[a], false)
			}
		}
	})
	for a := range 3 {
		f := &d.face[a]
		plane := f.dims[0] * f.dims[1]
		d.runParallelRange(f.dims[2], func(k0, k1 int) {
			start := k0 * plane
			end := k1 * plane
			for idx := start; idx < end; idx++ {
				w := f.w[idx]
				f.valid[idx] = w > 0 && !f.solid[idx]
				if f.valid[idx] {
					f.vel[idx] /= w
				} else {
					f.vel[idx] = 0
				}
			}
		})
	}
}

func applySolidFaces(f *faceGrid) {
	for idx, s := range f.solid {
		if s {
			f.vel[idx] = f.solidVel[idx]
		}
	}
}

// extrapolate extends valid face velocities into invalid faces one layer at a time, averaging valid neighbors; each layer reads only the previous one, so the result does not depend on loop order.
func (d *LiquidDomain) extrapolate(f *faceGrid) {
	nx, ny, nz := f.dims[0], f.dims[1], f.dims[2]
	if cap(d.slabChanged) < nz {
		d.slabChanged = make([]bool, nz)
	}
	slabChanged := d.slabChanged[:nz]
	plane := nx * ny
	for range liquidExtrapolationLayers {
		copy(f.next, f.valid)
		clear(slabChanged)
		d.runParallelRange(nz, func(k0, k1 int) {
			for k := k0; k < k1; k++ {
				localChanged := false
				for j := range ny {
					for i := range nx {
						idx := f.idx(i, j, k)
						if f.valid[idx] || f.solid[idx] {
							continue
						}
						var sum float32
						cnt := 0
						add := func(ii, jj, kk int) {
							if ii < 0 || jj < 0 || kk < 0 || ii >= nx || jj >= ny || kk >= nz {
								return
							}
							n := f.idx(ii, jj, kk)
							if f.valid[n] {
								sum += f.vel[n]
								cnt++
							}
						}
						add(i-1, j, k)
						add(i+1, j, k)
						add(i, j-1, k)
						add(i, j+1, k)
						add(i, j, k-1)
						add(i, j, k+1)
						if cnt > 0 {
							f.tmp[idx] = sum / float32(cnt)
							f.next[idx] = true
							localChanged = true
						}
					}
				}
				slabChanged[k] = localChanged
			}
		})
		changed := false
		for k := range nz {
			if slabChanged[k] {
				changed = true
				break
			}
		}
		if !changed {
			return
		}
		d.runParallelRange(nz, func(k0, k1 int) {
			start := k0 * plane
			end := k1 * plane
			for idx := start; idx < end; idx++ {
				if f.next[idx] && !f.valid[idx] {
					f.vel[idx] = f.tmp[idx]
				}
			}
		})
		f.valid, f.next = f.next, f.valid
	}
}

func (d *LiquidDomain) applyGravity(dt float32) {
	for a := range 3 {
		dv := float32(d.cfg.Gravity[a] * dt)
		if dv == 0 {
			continue
		}
		f := &d.face[a]
		plane := f.dims[0] * f.dims[1]
		d.runParallelRange(f.dims[2], func(k0, k1 int) {
			start := k0 * plane
			end := k1 * plane
			for idx := start; idx < end; idx++ {
				if !f.solid[idx] {
					f.vel[idx] += dv
				}
			}
		})
	}
}

// isFluidFace reports whether face idx of axis a is non-solid and borders at least one liquid cell.
func (d *LiquidDomain) isFluidFace(a, i, j, k int) bool {
	c := [3]int{i, j, k}
	if c[a] < [3]int{d.nx, d.ny, d.nz}[a] && d.liquid[d.cellIdx(c[0], c[1], c[2])] {
		return true
	}
	c[a]--
	return c[a] >= 0 && d.liquid[d.cellIdx(c[0], c[1], c[2])]
}

func (d *LiquidDomain) markFluidFaces(a int) {
	f := &d.face[a]
	d.runParallelRange(f.dims[2], func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := range f.dims[1] {
				for i := range f.dims[0] {
					idx := f.idx(i, j, k)
					f.valid[idx] = !f.solid[idx] && d.isFluidFace(a, i, j, k)
				}
			}
		}
	})
}

// applyViscosity solves (I - nu*dt*Laplacian) u = u* on fluid faces with fixed Jacobi iterations; solid faces hold their no-slip velocity and air faces keep their extrapolated velocity.
func (d *LiquidDomain) applyViscosity(dt float32) {
	const maxViscCoef float32 = 1e6
	viscFn := d.cfg.ViscosityField
	for a := range 3 {
		d.markFluidFaces(a)
		f := &d.face[a]
		nx, ny, nz := f.dims[0], f.dims[1], f.dims[2]
		if viscFn == nil {
			var coef [3]float32
			var diag float32 = 1
			for b := range 3 {
				c := float32(float32(d.cfg.Viscosity*dt) * float32(d.invH[b]*d.invH[b]))
				if !isFinite32(c) || c > maxViscCoef {
					c = maxViscCoef
				}
				coef[b] = c
				diag += float32(2 * c)
			}
			// The splat weights are no longer needed after particlesToGrid, so they hold the right-hand side.
			copy(f.w, f.vel)
			for range liquidViscosityIterations {
				copy(f.tmp, f.vel)
				d.runParallelRange(nz, func(k0, k1 int) {
					for k := k0; k < k1; k++ {
						for j := range ny {
							for i := range nx {
								idx := f.idx(i, j, k)
								if !f.valid[idx] {
									continue
								}
								sum := f.w[idx]
								nb := func(b, off int) float32 {
									c := [3]int{i, j, k}
									c[b] += off
									if c[b] < 0 || c[b] >= f.dims[b] {
										return 0
									}
									return f.tmp[f.idx(c[0], c[1], c[2])]
								}
								for b := range 3 {
									sum += float32(coef[b] * (nb(b, -1) + nb(b, 1)))
								}
								f.vel[idx] = sum / diag
							}
						}
					}
				})
			}
			applySolidFaces(f)
			continue
		}

		// Spatially varying viscosity: sample ViscosityField once per fluid face before the Jacobi iterations.
		if len(f.visc) != len(f.vel) {
			f.visc = make([]float32, len(f.vel))
		}
		var invH2 [3]float32
		maxInvH2 := float32(0)
		for b := range 3 {
			invH2[b] = float32(d.invH[b] * d.invH[b])
			if invH2[b] > maxInvH2 {
				maxInvH2 = invH2[b]
			}
		}
		maxNuDt := maxViscCoef / max(maxInvH2, 1)
		d.runParallelRange(nz, func(k0, k1 int) {
			for k := k0; k < k1; k++ {
				for j := range ny {
					for i := range nx {
						idx := f.idx(i, j, k)
						if !f.valid[idx] {
							f.visc[idx] = 0
							continue
						}
						nu := viscFn(d.faceWorldPos(a, i, j, k))
						if !isFinite32(nu) || nu <= 0 {
							f.visc[idx] = 0
							continue
						}
						nuDt := float32(nu * dt)
						if !isFinite32(nuDt) || nuDt > maxNuDt {
							nuDt = maxNuDt
						}
						f.visc[idx] = nuDt
					}
				}
			}
		})
		copy(f.w, f.vel)
		for range liquidViscosityIterations {
			copy(f.tmp, f.vel)
			d.runParallelRange(nz, func(k0, k1 int) {
				for k := k0; k < k1; k++ {
					for j := range ny {
						for i := range nx {
							idx := f.idx(i, j, k)
							if !f.valid[idx] {
								continue
							}
							nuDt := f.visc[idx]
							if nuDt <= 0 {
								f.vel[idx] = f.w[idx]
								continue
							}
							var coef [3]float32
							var diag float32 = 1
							for b := range 3 {
								c := float32(nuDt * invH2[b])
								if !isFinite32(c) || c > maxViscCoef {
									c = maxViscCoef
								}
								coef[b] = c
								diag += float32(2 * c)
							}
							sum := f.w[idx]
							nb := func(b, off int) float32 {
								c := [3]int{i, j, k}
								c[b] += off
								if c[b] < 0 || c[b] >= f.dims[b] {
									return 0
								}
								return f.tmp[f.idx(c[0], c[1], c[2])]
							}
							for b := range 3 {
								sum += float32(coef[b] * (nb(b, -1) + nb(b, 1)))
							}
							f.vel[idx] = sum / diag
						}
					}
				}
			})
		}
		applySolidFaces(f)
	}
}
