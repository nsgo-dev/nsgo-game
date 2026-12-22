package fluid3d

import "math"

const (
	// micTuning and micSafety are Bridson's modified incomplete Cholesky constants.
	micTuning = 0.97
	micSafety = 0.25
)

// liquidAt reports whether cell (i, j, k) is in the grid and liquid.
func (d *LiquidDomain) liquidAt(i, j, k int) bool {
	return i >= 0 && j >= 0 && k >= 0 && i < d.nx && j < d.ny && k < d.nz && d.liquid[d.cellIdx(i, j, k)]
}

func (d *LiquidDomain) cellCoords(c int) [3]int {
	return [3]int{c % d.nx, (c / d.nx) % d.ny, c / (d.nx * d.ny)}
}

// aPlus returns the matrix entry between liquid cell c and its neighbor one cell up axis b, zero when that neighbor is not liquid.
func (d *LiquidDomain) aPlus(c [3]int, b int, coef [3]float64) float64 {
	c[b]++
	if d.liquidAt(c[0], c[1], c[2]) {
		return -coef[b]
	}
	return 0
}

// project solves for a pressure that makes liquid cells divergence-free (or expand where particles are packed denser than seeded), with zero pressure in air and no flow through solid faces, and subtracts its gradient from the face velocities.
func (d *LiquidDomain) project(dt float32) {
	ppa := d.cfg.ParticlesPerAxis
	rest := float32(ppa * ppa * ppa)
	strides := [3]int{1, d.nx, d.nx * d.ny}
	var coef [3]float64
	for b := range 3 {
		coef[b] = float64(d.invH[b]) * float64(d.invH[b])
	}

	d.cells = d.cells[:0]
	for c := range d.n {
		if d.liquid[c] {
			d.cells = append(d.cells, int32(c))
		}
	}
	if len(d.slabMaxRHS) != d.nz {
		d.slabMaxRHS = make([]float64, d.nz)
	}
	clear(d.slabMaxRHS)
	plane := d.nx * d.ny
	d.runParallelRange(d.nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			var localMax float64
			base := k * plane
			for j := range d.ny {
				row := base + j*d.nx
				for i := range d.nx {
					c := row + i
					d.pressure[c] = 0
					if !d.liquid[c] {
						continue
					}
					cc := [3]int{i, j, k}
					var div float32
					var diag float64
					for b := range 3 {
						f := &d.face[b]
						hiC := cc
						hiC[b]++
						lo := f.idx(cc[0], cc[1], cc[2])
						hi := f.idx(hiC[0], hiC[1], hiC[2])
						div += float32((f.vel[hi] - f.vel[lo]) * d.invH[b])
						if !f.solid[lo] {
							diag += coef[b]
						}
						if !f.solid[hi] {
							diag += coef[b]
						}
					}
					// Packed cells expand; sparse cells contract only when no air borders them, since surface cells are partly empty.
					excess := clamp32(d.weight[c]/rest-1, -1, 1)
					if excess < 0 && d.bordersAir(cc) {
						excess = 0
					}
					target := float32(liquidDensityStiffness*excess) / dt
					d.rhs[c] = float64(target - div)
					d.precon[c] = diag
					localMax = max(localMax, math.Abs(d.rhs[c]))
				}
			}
			d.slabMaxRHS[k] = localMax
		}
	})
	var maxRHS float64
	for _, v := range d.slabMaxRHS {
		maxRHS = max(maxRHS, v)
	}
	if len(d.cells) == 0 || maxRHS == 0 {
		return
	}

	// MIC(0) preconditioner; precon first holds the diagonal.
	diag := d.aux
	for _, c32 := range d.cells {
		c := int(c32)
		diag[c] = d.precon[c]
	}
	for _, c32 := range d.cells {
		c := int(c32)
		cc := d.cellCoords(c)
		e := diag[c]
		for b := range 3 {
			lo := cc
			lo[b]--
			if !d.liquidAt(lo[0], lo[1], lo[2]) {
				continue
			}
			nb := c - strides[b]
			ap := -coef[b]
			pc := d.precon[nb]
			t := float64(ap * pc)
			e -= float64(t * t)
			var other float64
			for b2 := range 3 {
				if b2 != b {
					other += d.aPlus(lo, b2, coef)
				}
			}
			e -= float64(float64(float64(micTuning*ap)*other) * float64(pc*pc))
		}
		if e < float64(micSafety*diag[c]) {
			e = diag[c]
		}
		if e > 0 {
			d.precon[c] = 1 / math.Sqrt(e)
		} else {
			d.precon[c] = 0
		}
	}

	// Preconditioned conjugate gradient with zero initial pressure.
	r := d.resid
	z := d.aux
	s := d.search
	for _, c32 := range d.cells {
		r[c32] = d.rhs[c32]
	}
	d.applyPrecon(r, z, coef, strides)
	for _, c32 := range d.cells {
		s[c32] = z[c32]
	}
	sigma := d.dotCells(z, r)
	if !(sigma > 0) || math.IsNaN(sigma) || math.IsInf(sigma, 0) {
		return
	}
	tol := liquidPressureTolerance * maxRHS
	for range d.cfg.PressureIterations {
		d.applyA(s, z, coef, strides)
		denom := d.dotCells(z, s)
		if !(denom > 0) || math.IsNaN(denom) || math.IsInf(denom, 0) {
			break
		}
		alpha := sigma / denom
		if math.IsNaN(alpha) || math.IsInf(alpha, 0) {
			break
		}
		numTiles := (len(d.cells) + liquidDotTileSize - 1) / liquidDotTileSize
		if cap(d.tileScratch) < numTiles {
			d.tileScratch = make([]float64, numTiles)
		}
		tileMax := d.tileScratch[:numTiles]
		d.runParallelTasks(numTiles, func(t int) {
			lo := t * liquidDotTileSize
			hi := min(lo+liquidDotTileSize, len(d.cells))
			var localMax float64
			for idx := lo; idx < hi; idx++ {
				c32 := d.cells[idx]
				d.pressure[c32] += float64(alpha * s[c32])
				r[c32] -= float64(alpha * z[c32])
				localMax = max(localMax, math.Abs(r[c32]))
			}
			tileMax[t] = localMax
		})
		var maxR float64
		for _, v := range tileMax {
			maxR = max(maxR, v)
		}
		if maxR <= tol {
			break
		}
		d.applyPrecon(r, z, coef, strides)
		sigmaNew := d.dotCells(z, r)
		if !(sigmaNew > 0) || math.IsNaN(sigmaNew) || math.IsInf(sigmaNew, 0) {
			break
		}
		beta := sigmaNew / sigma
		sigma = sigmaNew
		d.runParallelRange(len(d.cells), func(lo, hi int) {
			for idx := lo; idx < hi; idx++ {
				c32 := d.cells[idx]
				s[c32] = z[c32] + float64(beta*s[c32])
			}
		})
	}

	// Subtract the pressure gradient on non-solid faces that border liquid; air cells hold zero pressure.
	for b := range 3 {
		f := &d.face[b]
		d.runParallelRange(f.dims[2], func(k0, k1 int) {
			for k := k0; k < k1; k++ {
				for j := range f.dims[1] {
					for i := range f.dims[0] {
						idx := f.idx(i, j, k)
						if f.solid[idx] || !d.isFluidFace(b, i, j, k) {
							continue
						}
						c := [3]int{i, j, k}
						hiP := d.pressureAt(c)
						c[b]--
						loP := d.pressureAt(c)
						f.vel[idx] -= float32(float64(hiP-loP) * float64(d.invH[b]))
					}
				}
			}
		})
	}
}

// bordersAir reports whether a non-solid face of cell c leads to a non-liquid cell.
func (d *LiquidDomain) bordersAir(c [3]int) bool {
	for b := range 3 {
		f := &d.face[b]
		hi := c
		hi[b]++
		lo := c
		lo[b]--
		if !f.solid[f.idx(c[0], c[1], c[2])] && !d.liquidAt(lo[0], lo[1], lo[2]) {
			return true
		}
		if !f.solid[f.idx(hi[0], hi[1], hi[2])] && !d.liquidAt(hi[0], hi[1], hi[2]) {
			return true
		}
	}
	return false
}

func (d *LiquidDomain) pressureAt(c [3]int) float64 {
	if !d.liquidAt(c[0], c[1], c[2]) {
		return 0
	}
	return d.pressure[d.cellIdx(c[0], c[1], c[2])]
}

// dotCells computes the inner product over d.cells using fixed-size canonical tiles
// reduced in ascending tile order so the floating-point sum is bit-identical for any d.Workers.
func (d *LiquidDomain) dotCells(a, b []float64) float64 {
	n := len(d.cells)
	if n == 0 {
		return 0
	}
	numTiles := (n + liquidDotTileSize - 1) / liquidDotTileSize
	if cap(d.tileScratch) < numTiles {
		d.tileScratch = make([]float64, numTiles)
	}
	tileSums := d.tileScratch[:numTiles]
	d.runParallelTasks(numTiles, func(t int) {
		lo := t * liquidDotTileSize
		hi := min(lo+liquidDotTileSize, n)
		var local float64
		for idx := lo; idx < hi; idx++ {
			c := d.cells[idx]
			local += float64(a[c] * b[c])
		}
		tileSums[t] = local
	})
	var sum float64
	for _, s := range tileSums {
		sum += s
	}
	return sum
}

// applyA computes out = A*x over liquid cells, where A is the negative Laplacian with Dirichlet air and Neumann solid faces.
func (d *LiquidDomain) applyA(x, out []float64, coef [3]float64, strides [3]int) {
	d.runParallelRange(len(d.cells), func(loIdx, hiIdx int) {
		for idx := loIdx; idx < hiIdx; idx++ {
			c := int(d.cells[idx])
			cc := d.cellCoords(c)
			var v, diag float64
			for b := range 3 {
				f := &d.face[b]
				hiC := cc
				hiC[b]++
				if !f.solid[f.idx(cc[0], cc[1], cc[2])] {
					diag += coef[b]
				}
				if !f.solid[f.idx(hiC[0], hiC[1], hiC[2])] {
					diag += coef[b]
				}
				lo := cc
				lo[b]--
				if d.liquidAt(lo[0], lo[1], lo[2]) {
					v -= float64(coef[b] * x[c-strides[b]])
				}
				if d.liquidAt(hiC[0], hiC[1], hiC[2]) {
					v -= float64(coef[b] * x[c+strides[b]])
				}
			}
			out[c] = v + float64(diag*x[c])
		}
	})
}

// applyPrecon solves L*L^T*z = r with the MIC(0) factor: a forward pass in cell order, then a backward pass in place.
func (d *LiquidDomain) applyPrecon(r, z []float64, coef [3]float64, strides [3]int) {
	for _, c32 := range d.cells {
		c := int(c32)
		cc := d.cellCoords(c)
		t := r[c]
		for b := range 3 {
			lo := cc
			lo[b]--
			if d.liquidAt(lo[0], lo[1], lo[2]) {
				nb := c - strides[b]
				t -= float64(float64(-coef[b]*d.precon[nb]) * z[nb])
			}
		}
		z[c] = float64(t * d.precon[c])
	}
	for n := len(d.cells) - 1; n >= 0; n-- {
		c := int(d.cells[n])
		cc := d.cellCoords(c)
		t := z[c]
		for b := range 3 {
			if ap := d.aPlus(cc, b, coef); ap != 0 {
				t -= float64(float64(ap*d.precon[c]) * z[c+strides[b]])
			}
		}
		z[c] = float64(t * d.precon[c])
	}
}

// gridToParticles blends the PIC velocity (the new grid velocity) with the FLIP velocity (the particle velocity plus the grid's change this step).
func (d *LiquidDomain) gridToParticles() {
	pic := d.cfg.PICBlend
	d.runParallelRange(len(d.pos), func(lo, hi int) {
		for i := lo; i < hi; i++ {
			g := d.gridCoord(d.pos[i])
			for a := range 3 {
				f := &d.face[a]
				fc := faceCoord(g, a)
				vNew := sampleGrid3D(f.vel, f.dims[0], f.dims[1], f.dims[2], fc[0], fc[1], fc[2], false)
				vOld := sampleGrid3D(f.saved, f.dims[0], f.dims[1], f.dims[2], fc[0], fc[1], fc[2], false)
				flip := d.vel[i][a] + (vNew - vOld)
				d.vel[i][a] = lerp32(flip, vNew, pic)
			}
		}
	})
}

func (d *LiquidDomain) sampleVelocity(p [3]float32) [3]float32 {
	g := d.gridCoord(p)
	var v [3]float32
	for a := range 3 {
		f := &d.face[a]
		fc := faceCoord(g, a)
		v[a] = sampleGrid3D(f.vel, f.dims[0], f.dims[1], f.dims[2], fc[0], fc[1], fc[2], false)
	}
	return v
}

// advectParticles moves particles through the grid velocity with midpoint RK2, keeps them inside closed walls and outside obstacles, and drains particles exiting open boundary faces.
func (d *LiquidDomain) advectParticles(dt float32) {
	halfDt := float32(dt * 0.5)
	if !d.hasOpenBoundary {
		d.runParallelRange(len(d.pos), func(lo, hi int) {
			for i := lo; i < hi; i++ {
				p0 := d.pos[i]
				v1 := d.sampleVelocity(p0)
				var mid, p [3]float32
				for a := range 3 {
					mid[a] = p0[a] + float32(halfDt*v1[a])
				}
				v2 := d.sampleVelocity(mid)
				for a := range 3 {
					p[a] = p0[a] + float32(dt*v2[a])
				}
				d.pos[i] = d.constrain(p0, p, &d.vel[i])
			}
		})
		return
	}

	nPos := len(d.pos)
	if cap(d.exited) < nPos {
		d.exited = make([]bool, nPos)
	}
	exited := d.exited[:nPos]
	d.runParallelRange(nPos, func(lo, hi int) {
		for i := lo; i < hi; i++ {
			p0 := d.pos[i]
			v1 := d.sampleVelocity(p0)
			var mid, p [3]float32
			for a := range 3 {
				mid[a] = p0[a] + float32(halfDt*v1[a])
			}
			v2 := d.sampleVelocity(mid)
			for a := range 3 {
				p[a] = p0[a] + float32(dt*v2[a])
			}
			if d.exitedOpenWall(p) {
				exited[i] = true
				continue
			}
			exited[i] = false
			p = d.constrain(p0, p, &d.vel[i])
			if d.exitedOpenWall(p) {
				exited[i] = true
				continue
			}
			d.pos[i] = p
		}
	})
	w := 0
	for i := range nPos {
		if exited[i] {
			continue
		}
		if w != i {
			d.pos[w] = d.pos[i]
			d.vel[w] = d.vel[i]
		}
		w++
	}
	d.pos = d.pos[:w]
	d.vel = d.vel[:w]
}

// constrain clamps p inside closed domain walls and pushes it out of obstacles, removing the relative velocity component into the surface it hit (and imparting moving obstacle normal velocity). A particle it cannot free keeps its previous position prev, which was valid.
func (d *LiquidDomain) constrain(prev, p [3]float32, v *[3]float32) [3]float32 {
	d.clampToWalls(&p, v)
	margin := float32(liquidPushMargin * d.minH)
	for range 4 {
		g := d.gridCoord(p)
		phi := d.nodePhi(g[0], g[1], g[2])
		if phi >= 0 {
			return p
		}
		var n [3]float32
		for a := range 3 {
			gp, gm := g, g
			gp[a] += 0.5
			gm[a] -= 0.5
			n[a] = float32((d.nodePhi(gp[0], gp[1], gp[2]) - d.nodePhi(gm[0], gm[1], gm[2])) * d.invH[a])
		}
		l := sqrt32(float32(float32(n[0]*n[0])+float32(n[1]*n[1])) + float32(n[2]*n[2]))
		if l == 0 {
			break
		}
		var obsVel [3]float32
		if d.hasDynamicSolids {
			obsVel = d.dynamicObstacleVelocityAt(p)
		}
		push := margin - phi
		var vRelN float32
		for a := range 3 {
			n[a] /= l
			p[a] += float32(push * n[a])
			vRelN += float32((v[a] - obsVel[a]) * n[a])
		}
		if vRelN < 0 {
			for a := range 3 {
				v[a] -= float32(vRelN * n[a])
			}
		}
		d.clampToWalls(&p, v)
	}
	g := d.gridCoord(p)
	if d.nodePhi(g[0], g[1], g[2]) >= 0 {
		return p
	}
	return prev
}

func (d *LiquidDomain) exitedOpenWall(p [3]float32) bool {
	for a := range 3 {
		if d.cfg.Boundaries[2*a] == BoundaryOpen && p[a] < -d.half[a] {
			return true
		}
		if d.cfg.Boundaries[2*a+1] == BoundaryOpen && p[a] > d.half[a] {
			return true
		}
	}
	return false
}

func (d *LiquidDomain) clampToWalls(p, v *[3]float32) {
	for a := range 3 {
		eps := float32(d.h[a] * 1e-3)
		lo := -d.half[a] + eps
		hi := d.half[a] - eps
		if d.cfg.Boundaries[2*a] == BoundaryClosed && p[a] < lo {
			p[a] = lo
			v[a] = max(v[a], 0)
		} else if d.cfg.Boundaries[2*a+1] == BoundaryClosed && p[a] > hi {
			p[a] = hi
			v[a] = min(v[a], 0)
		}
	}
}
