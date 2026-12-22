package fluid3d

import "fmt"

// WhitewaterKind classifies a secondary whitewater particle emitted by LiquidDomain.
type WhitewaterKind uint8

const (
	// WhitewaterFoam rides along the liquid free surface with fluid drag.
	WhitewaterFoam WhitewaterKind = iota
	// WhitewaterSpray travels ballistically in air under gravity.
	WhitewaterSpray
	// WhitewaterBubble rises through submerged liquid with buoyancy until reaching the surface.
	WhitewaterBubble
)

// String returns "foam", "spray", "bubble", or "unknown".
func (k WhitewaterKind) String() string {
	switch k {
	case WhitewaterFoam:
		return "foam"
	case WhitewaterSpray:
		return "spray"
	case WhitewaterBubble:
		return "bubble"
	default:
		return "unknown"
	}
}

// WhitewaterConfig configures deterministic secondary foam, spray, and bubble emission on LiquidDomain.
type WhitewaterConfig struct {
	// Enabled activates secondary whitewater emission and advection.
	Enabled bool
	// MaxParticles caps active whitewater particles (0 defaults to DefaultMaxWhitewater when Enabled).
	MaxParticles int
	// EmitRate scales whitewater particles emitted per turbulent or cresting liquid particle per second (0 defaults to 8).
	EmitRate float32
	// MinSpeed is the minimum liquid particle speed in m/s that triggers crest/trapped-air emission (0 defaults to 1.5).
	MinSpeed float32
	// MinVorticity is the minimum curl magnitude (1/s) contributing to vorticity-driven whitewater emission (0 defaults to 4.0).
	MinVorticity float32
	// Lifetime is the base particle lifetime in seconds (0 defaults to 1.5).
	Lifetime float32
	// FoamDrag is the velocity blending rate (1/s) pulling surface foam toward the local liquid velocity (0 defaults to 6.0).
	FoamDrag float32
	// BubbleBuoyancy scales upward bubble buoyancy against Gravity (0 defaults to 0.5).
	BubbleBuoyancy float32
}

func (c WhitewaterConfig) validate() (WhitewaterConfig, error) {
	out := c
	if !out.Enabled {
		return out, nil
	}
	if out.MaxParticles == 0 {
		out.MaxParticles = DefaultMaxWhitewater
	}
	if out.MaxParticles < 1 || out.MaxParticles > MaxWhitewaterParticles {
		return WhitewaterConfig{}, fmt.Errorf("%w: whitewater.maxParticles %d must be in [1, %d]", ErrInvalidConfig, out.MaxParticles, MaxWhitewaterParticles)
	}
	if out.EmitRate == 0 {
		out.EmitRate = 8
	}
	if out.MinSpeed == 0 {
		out.MinSpeed = 1.5
	}
	if out.MinVorticity == 0 {
		out.MinVorticity = 4.0
	}
	if out.Lifetime == 0 {
		out.Lifetime = 1.5
	}
	if out.FoamDrag == 0 {
		out.FoamDrag = 6.0
	}
	if out.BubbleBuoyancy == 0 {
		out.BubbleBuoyancy = 0.5
	}
	for _, f := range []struct {
		name string
		val  float32
	}{
		{"whitewater.emitRate", out.EmitRate},
		{"whitewater.minSpeed", out.MinSpeed},
		{"whitewater.minVorticity", out.MinVorticity},
		{"whitewater.lifetime", out.Lifetime},
		{"whitewater.foamDrag", out.FoamDrag},
		{"whitewater.bubbleBuoyancy", out.BubbleBuoyancy},
	} {
		if !isFinite32(f.val) || f.val < 0 {
			return WhitewaterConfig{}, fmt.Errorf("%w: %s %v must be finite and non-negative", ErrInvalidConfig, f.name, f.val)
		}
	}
	return out, nil
}

// WhitewaterParticle is one secondary foam, spray, or bubble particle in domain-local meters.
type WhitewaterParticle struct {
	Pos    [3]float32
	Vel    [3]float32
	Age    float32
	MaxAge float32
	Kind   WhitewaterKind
}

// Whitewater returns the live secondary whitewater particles in deterministic order; callers must not change its length.
func (d *LiquidDomain) Whitewater() []WhitewaterParticle { return d.whitewater }

// WhitewaterCount returns the number of active secondary whitewater particles.
func (d *LiquidDomain) WhitewaterCount() int { return len(d.whitewater) }

// IsSolid reports whether cell (i, j, k) is occupied by a static or dynamic solid obstacle.
func (d *LiquidDomain) IsSolid(i, j, k int) bool {
	if i < 0 || j < 0 || k < 0 || i >= d.nx || j >= d.ny || k >= d.nz {
		return false
	}
	return d.cellSolid[d.cellIdx(i, j, k)]
}

// IsLiquid reports whether cell (i, j, k) currently contains liquid particles.
func (d *LiquidDomain) IsLiquid(i, j, k int) bool {
	return d.liquidAt(i, j, k)
}

// CellFillFraction returns the estimated liquid fill fraction of cell (i, j, k) in [0, 1].
func (d *LiquidDomain) CellFillFraction(i, j, k int) float32 {
	if i < 0 || j < 0 || k < 0 || i >= d.nx || j >= d.ny || k >= d.nz {
		return 0
	}
	c := d.cellIdx(i, j, k)
	if d.cellSolid[c] || !d.liquid[c] {
		return 0
	}
	ppa := d.cfg.ParticlesPerAxis
	rest := float32(ppa * ppa * ppa)
	return clamp32(d.weight[c]/rest, 0, 1)
}

// SampleVelocity trilinearly samples d's MAC grid velocity at domain-local point p (meters).
func (d *LiquidDomain) SampleVelocity(p [3]float32) [3]float32 {
	return d.sampleVelocity(p)
}

func (d *LiquidDomain) faceWorldPos(a, i, j, k int) [3]float32 {
	px := float32((float32(i)+0.5)*d.h[0]) - d.half[0]
	py := float32((float32(j)+0.5)*d.h[1]) - d.half[1]
	pz := float32((float32(k)+0.5)*d.h[2]) - d.half[2]
	switch a {
	case 0:
		px = float32(float32(i)*d.h[0]) - d.half[0]
	case 1:
		py = float32(float32(j)*d.h[1]) - d.half[1]
	default:
		pz = float32(float32(k)*d.h[2]) - d.half[2]
	}
	return [3]float32{px, py, pz}
}

func (d *LiquidDomain) dynamicObstacleVelocityAt(p [3]float32) [3]float32 {
	if len(d.dynObstacles) == 0 {
		return [3]float32{}
	}
	maxH := max(d.h[0], d.h[1], d.h[2])
	phi, oi, err := obstacleDistance(d.dynObstacles, p)
	if err != nil || oi < 0 || phi > float32(maxH*1.5) {
		return [3]float32{}
	}
	return obstacleVelocityAt(d.dynObstacles[oi], p)
}

func (d *LiquidDomain) rebuildFaceSolids(dyn []Obstacle) {
	dims := [3]int{d.nx, d.ny, d.nz}
	hasDyn := len(dyn) > 0
	hasStatic := len(d.cfg.Obstacles) > 0
	maxH := max(d.h[0], d.h[1], d.h[2])
	velReach := float32(maxH * 1.5)
	for a := range 3 {
		f := &d.face[a]
		loClosed := d.cfg.Boundaries[2*a] == BoundaryClosed
		hiClosed := d.cfg.Boundaries[2*a+1] == BoundaryClosed
		d.runParallelRange(f.dims[2], func(k0, k1 int) {
			for k := k0; k < k1; k++ {
				for j := range f.dims[1] {
					for i := range f.dims[0] {
						c := [3]int{i, j, k}
						hi := c[a]
						var solid, dynSolid, statSolid bool
						if hi == 0 {
							hiIdx := d.cellIdx(c[0], c[1], c[2])
							solid = loClosed || d.cellSolid[hiIdx]
							dynSolid = !loClosed && d.dynCellSolid[hiIdx]
							statSolid = loClosed || d.staticCellSolid[hiIdx]
						} else if hi == dims[a] {
							lo := c
							lo[a]--
							loIdx := d.cellIdx(lo[0], lo[1], lo[2])
							solid = hiClosed || d.cellSolid[loIdx]
							dynSolid = !hiClosed && d.dynCellSolid[loIdx]
							statSolid = hiClosed || d.staticCellSolid[loIdx]
						} else {
							lo := c
							lo[a]--
							loIdx := d.cellIdx(lo[0], lo[1], lo[2])
							hiIdx := d.cellIdx(c[0], c[1], c[2])
							solid = d.cellSolid[loIdx] || d.cellSolid[hiIdx]
							dynSolid = d.dynCellSolid[loIdx] || d.dynCellSolid[hiIdx]
							statSolid = d.staticCellSolid[loIdx] || d.staticCellSolid[hiIdx]
						}
						idx := f.idx(i, j, k)
						f.solid[idx] = solid
						if solid && hasDyn && dynSolid {
							pos := d.faceWorldPos(a, i, j, k)
							phiDyn, oi, err := obstacleDistance(dyn, pos)
							if err == nil && oi >= 0 && phiDyn <= velReach {
								useDyn := true
								if statSolid && hasStatic {
									if phiStat, _, errS := obstacleDistance(d.cfg.Obstacles, pos); errS == nil && phiStat < phiDyn {
										useDyn = false
									}
								}
								if useDyn {
									f.solidVel[idx] = obstacleVelocityAt(dyn[oi], pos)[a]
								} else {
									f.solidVel[idx] = 0
								}
							} else {
								f.solidVel[idx] = 0
							}
						} else {
							f.solidVel[idx] = 0
						}
					}
				}
			}
		})
	}
}

// SetDynamicObstacles updates per-step moving solid obstacles on d, merging them with
// any static LiquidConfig.Obstacles. Moving obstacles implementing MovingObstacle
// transfer their surface velocity (such as v + omega x r) onto adjacent MAC solid faces,
// and any liquid particles now inside a dynamic obstacle are pushed out along its SDF
// gradient with the obstacle's normal velocity (draining particles pushed across open walls).
// Validation is atomic: if any obstacle is nil or returns NaN, d's obstacle state is unchanged.
func (d *LiquidDomain) SetDynamicObstacles(obstacles []Obstacle) error {
	for i, o := range obstacles {
		if o == nil {
			return fmt.Errorf("%w: dynamic obstacle %d is nil", ErrInvalidConfig, i)
		}
	}

	nx, ny, nz := d.nx, d.ny, d.nz
	var nextDynPhi []float32
	if len(obstacles) > 0 {
		nextDynPhi = make([]float32, len(d.solidPhi))
		for k := 0; k <= nz; k++ {
			pz := float32(float32(k)*d.h[2]) - d.half[2]
			for j := 0; j <= ny; j++ {
				py := float32(float32(j)*d.h[1]) - d.half[1]
				for i := 0; i <= nx; i++ {
					px := float32(float32(i)*d.h[0]) - d.half[0]
					phi, _, err := obstacleDistance(obstacles, [3]float32{px, py, pz})
					if err != nil {
						return err
					}
					nextDynPhi[i+(nx+1)*(j+(ny+1)*k)] = phi
				}
			}
		}
	}

	// Commit atomically after all node evaluations succeeded.
	d.dynObstacles = append(d.dynObstacles[:0], obstacles...)
	d.hasDynamicSolids = len(obstacles) > 0

	if !d.hasDynamicSolids {
		copy(d.solidPhi, d.staticSolidPhi)
		clear(d.dynCellSolid)
		copy(d.cellSolid, d.staticCellSolid)
	} else {
		for idx, phi := range nextDynPhi {
			sPhi := d.staticSolidPhi[idx]
			if phi < sPhi {
				d.solidPhi[idx] = phi
			} else {
				d.solidPhi[idx] = sPhi
			}
		}
		nx1, ny1, nz1 := nx+1, ny+1, nz+1
		d.runParallelRange(nz, func(k0, k1 int) {
			for k := k0; k < k1; k++ {
				for j := range ny {
					for i := range nx {
						idx := d.cellIdx(i, j, k)
						dynSolid := sampleGrid3D(nextDynPhi, nx1, ny1, nz1, float32(i)+0.5, float32(j)+0.5, float32(k)+0.5, false) < 0
						d.dynCellSolid[idx] = dynSolid
						d.cellSolid[idx] = d.staticCellSolid[idx] || dynSolid
					}
				}
			}
		})
	}
	d.rebuildFaceSolids(d.dynObstacles)

	// Push any particles penetrated by newly moved obstacles out along the obstacle normal
	// and impart the obstacle's normal velocity so moving solids splash and displace liquid cleanly.
	if d.hasDynamicSolids && len(d.pos) > 0 {
		d.pushPenetratingParticles()
	}
	return nil
}

func (d *LiquidDomain) pushPenetratingParticles() {
	margin := float32(liquidPushMargin * d.minH)
	nPos := len(d.pos)
	var exited []bool
	if d.hasOpenBoundary {
		if cap(d.exited) < nPos {
			d.exited = make([]bool, nPos)
		}
		exited = d.exited[:nPos]
	}
	d.runParallelRange(nPos, func(lo, hi int) {
		for i := lo; i < hi; i++ {
			if exited != nil {
				exited[i] = false
			}
			p := d.pos[i]
			g := d.gridCoord(p)
			if d.nodePhi(g[0], g[1], g[2]) >= 0 {
				continue
			}
			v := d.vel[i]
			for range 6 {
				g = d.gridCoord(p)
				phi := d.nodePhi(g[0], g[1], g[2])
				if phi >= 0 {
					break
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
				obsVel := d.dynamicObstacleVelocityAt(p)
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
				if exited != nil && d.exitedOpenWall(p) {
					exited[i] = true
					break
				}
				d.clampToWalls(&p, &v)
			}
			if exited != nil && !exited[i] && d.exitedOpenWall(p) {
				exited[i] = true
			}
			d.pos[i] = p
			d.vel[i] = v
		}
	})
	if exited != nil {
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
}

// applySurfaceTension adds continuum surface force (CSF) cohesion/curvature acceleration on
// free-surface MAC faces using the normalized particle weight field.
func (d *LiquidDomain) applySurfaceTension(dt float32) {
	if d.nx < 3 || d.ny < 3 || d.nz < 3 {
		return
	}
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	ppa := d.cfg.ParticlesPerAxis
	invRest := 1 / float32(ppa*ppa*ppa)
	phi := d.surfPhi
	nxF, nyF, nzF := d.surfNX, d.surfNY, d.surfNZ
	curv := d.surfCurv

	// Pass 1: normalized liquid fill fraction per cell; extrapolate from non-solid neighbors
	// into solid cells so submerged solid walls do not look like air (avoiding artificial wall repulsion).
	d.runParallelRange(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			base := k * plane
			for j := range ny {
				row := base + j*nx
				for i := range nx {
					c := row + i
					if !d.cellSolid[c] {
						phi[c] = clamp32(float32(d.weight[c]*invRest), 0, 1)
						continue
					}
					var sum float32
					cnt := 0
					addNb := func(ii, jj, kk int) {
						if ii < 0 || jj < 0 || kk < 0 || ii >= nx || jj >= ny || kk >= nz {
							return
						}
						nb := d.cellIdx(ii, jj, kk)
						if !d.cellSolid[nb] {
							sum += clamp32(float32(d.weight[nb]*invRest), 0, 1)
							cnt++
						}
					}
					addNb(i-1, j, k)
					addNb(i+1, j, k)
					addNb(i, j-1, k)
					addNb(i, j+1, k)
					addNb(i, j, k-1)
					addNb(i, j, k+1)
					if cnt > 0 {
						phi[c] = sum / float32(cnt)
					} else {
						phi[c] = 0
					}
				}
			}
		}
	})

	// Pass 2: unit surface normal n = grad(phi) / |grad(phi)| on non-solid cells.
	inv2H := [3]float32{float32(0.5 * d.invH[0]), float32(0.5 * d.invH[1]), float32(0.5 * d.invH[2])}
	gradEps := float32(0.1 / d.minH)
	d.runParallelRange(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := range ny {
				row := nx * (j + ny*k)
				for i := range nx {
					c := row + i
					if d.cellSolid[c] {
						nxF[c], nyF[c], nzF[c] = 0, 0, 0
						continue
					}
					im := max(i-1, 0)
					ip := min(i+1, nx-1)
					jm := max(j-1, 0)
					jp := min(j+1, ny-1)
					km := max(k-1, 0)
					kp := min(k+1, nz-1)
					gx := float32((phi[row+ip] - phi[row+im]) * inv2H[0])
					gy := float32((phi[i+nx*(jp+ny*k)] - phi[i+nx*(jm+ny*k)]) * inv2H[1])
					gz := float32((phi[i+nx*(j+ny*kp)] - phi[i+nx*(j+ny*km)]) * inv2H[2])
					mag := sqrt32(float32(float32(gx*gx)+float32(gy*gy)) + float32(gz*gz))
					if mag <= gradEps {
						nxF[c], nyF[c], nzF[c] = 0, 0, 0
						continue
					}
					invM := 1 / mag
					nxF[c] = float32(gx * invM)
					nyF[c] = float32(gy * invM)
					nzF[c] = float32(gz * invM)
				}
			}
		}
	})

	// Pass 3: mean curvature kappa = -div(n), clamped to [-2/minH, 2/minH] for stability.
	maxCurv := float32(2.0 / d.minH)
	d.runParallelRange(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			for j := range ny {
				row := nx * (j + ny*k)
				for i := range nx {
					c := row + i
					if d.cellSolid[c] || !d.liquid[c] {
						curv[c] = 0
						continue
					}
					im := max(i-1, 0)
					ip := min(i+1, nx-1)
					jm := max(j-1, 0)
					jp := min(j+1, ny-1)
					km := max(k-1, 0)
					kp := min(k+1, nz-1)
					dnx := float32((nxF[row+ip] - nxF[row+im]) * inv2H[0])
					dny := float32((nyF[i+nx*(jp+ny*k)] - nyF[i+nx*(jm+ny*k)]) * inv2H[1])
					dnz := float32((nzF[i+nx*(j+ny*kp)] - nzF[i+nx*(j+ny*km)]) * inv2H[2])
					kVal := -((dnx + dny) + dnz)
					curv[c] = clamp32(kVal, -maxCurv, maxCurv)
				}
			}
		}
	})

	// Pass 4: apply CSF impulse dv = dt * sigma * kappa_face * (dphi / dh) on non-solid fluid faces.
	sigmaDt := float32(d.cfg.SurfaceTension * dt)
	maxDv := float32(0.5 * d.minH / max(dt, 1e-4))
	if !isFinite32(sigmaDt) {
		sigmaDt = maxDv
	}
	strides := [3]int{1, nx, plane}
	for a := range 3 {
		f := &d.face[a]
		invHa := d.invH[a]
		stride := strides[a]
		d.runParallelRange(f.dims[2], func(k0, k1 int) {
			for k := k0; k < k1; k++ {
				for j := range f.dims[1] {
					for i := range f.dims[0] {
						c := [3]int{i, j, k}
						if c[a] == 0 || c[a] == [3]int{nx, ny, nz}[a] {
							continue
						}
						idx := f.idx(i, j, k)
						if f.solid[idx] {
							continue
						}
						hiCell := d.cellIdx(c[0], c[1], c[2])
						loCell := hiCell - stride
						if !d.liquid[loCell] && !d.liquid[hiCell] {
							continue
						}
						gradPhi := float32((phi[hiCell] - phi[loCell]) * invHa)
						if gradPhi == 0 {
							continue
						}
						kFace := float32((curv[loCell] + curv[hiCell]) * 0.5)
						if kFace == 0 {
							continue
						}
						sk := float32(sigmaDt * kFace)
						if !isFinite32(sk) {
							if kFace > 0 {
								sk = maxDv
							} else {
								sk = -maxDv
							}
						}
						dv := float32(sk * gradPhi)
						if !isFinite32(dv) {
							if (sk > 0) == (gradPhi > 0) {
								dv = maxDv
							} else {
								dv = -maxDv
							}
						}
						dv = clamp32(dv, -maxDv, maxDv)
						f.vel[idx] += dv
					}
				}
			}
		})
	}
}

// computeLiquidVorticity computes cell-centered curl omega = curl(u) and |omega| on interior liquid cells.
func (d *LiquidDomain) computeLiquidVorticity() {
	if d.nx < 3 || d.ny < 3 || d.nz < 3 {
		clear(d.vortMag)
		return
	}
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	inv2H := [3]float32{float32(0.5 * d.invH[0]), float32(0.5 * d.invH[1]), float32(0.5 * d.invH[2])}
	fu, fv, fw := &d.face[0], &d.face[1], &d.face[2]

	d.runParallelRange(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			base := k * plane
			if k == 0 || k == nz-1 {
				clear(d.vortX[base : base+plane])
				clear(d.vortY[base : base+plane])
				clear(d.vortZ[base : base+plane])
				clear(d.vortMag[base : base+plane])
				continue
			}
			for j := range ny {
				row := base + j*nx
				if j == 0 || j == ny-1 {
					clear(d.vortX[row : row+nx])
					clear(d.vortY[row : row+nx])
					clear(d.vortZ[row : row+nx])
					clear(d.vortMag[row : row+nx])
					continue
				}
				d.vortX[row], d.vortY[row], d.vortZ[row], d.vortMag[row] = 0, 0, 0, 0
				d.vortX[row+nx-1], d.vortY[row+nx-1], d.vortZ[row+nx-1], d.vortMag[row+nx-1] = 0, 0, 0, 0
				for i := 1; i < nx-1; i++ {
					idx := row + i
					if d.cellSolid[idx] || !d.liquid[idx] {
						d.vortX[idx], d.vortY[idx], d.vortZ[idx], d.vortMag[idx] = 0, 0, 0, 0
						continue
					}
					cellU := func(ii, jj, kk int) float32 {
						u := fu.idx(ii, jj, kk)
						return float32((fu.vel[u] + fu.vel[u+1]) * 0.5)
					}
					cellV := func(ii, jj, kk int) float32 {
						v := fv.idx(ii, jj, kk)
						return float32((fv.vel[v] + fv.vel[v+nx]) * 0.5)
					}
					cellW := func(ii, jj, kk int) float32 {
						w := fw.idx(ii, jj, kk)
						return float32((fw.vel[w] + fw.vel[w+plane]) * 0.5)
					}
					dwDy := float32((cellW(i, j+1, k) - cellW(i, j-1, k)) * inv2H[1])
					dvDz := float32((cellV(i, j, k+1) - cellV(i, j, k-1)) * inv2H[2])
					duDz := float32((cellU(i, j, k+1) - cellU(i, j, k-1)) * inv2H[2])
					dwDx := float32((cellW(i+1, j, k) - cellW(i-1, j, k)) * inv2H[0])
					dvDx := float32((cellV(i+1, j, k) - cellV(i-1, j, k)) * inv2H[0])
					duDy := float32((cellU(i, j+1, k) - cellU(i, j-1, k)) * inv2H[1])

					wx := dwDy - dvDz
					wy := duDz - dwDx
					wz := dvDx - duDy
					d.vortX[idx] = wx
					d.vortY[idx] = wy
					d.vortZ[idx] = wz
					if wx == 0 && wy == 0 && wz == 0 {
						d.vortMag[idx] = 0
					} else {
						d.vortMag[idx] = sqrt32(float32(float32(wx*wx)+float32(wy*wy)) + float32(wz*wz))
					}
				}
			}
		}
	})
}

// applyLiquidVorticityConfinement matches Domain's vorticity confinement on non-solid fluid MAC faces.
func (d *LiquidDomain) applyLiquidVorticityConfinement(dt float32) {
	if d.nx < 3 || d.ny < 3 || d.nz < 3 {
		return
	}
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	inv2H := [3]float32{float32(0.5 * d.invH[0]), float32(0.5 * d.invH[1]), float32(0.5 * d.invH[2])}
	coeff := float32(float32(d.cfg.Vorticity*d.minH) * dt)

	d.runParallelRange(nz, func(k0, k1 int) {
		for k := k0; k < k1; k++ {
			base := k * plane
			if k == 0 || k == nz-1 {
				clear(d.vortFX[base : base+plane])
				clear(d.vortFY[base : base+plane])
				clear(d.vortFZ[base : base+plane])
				continue
			}
			for j := range ny {
				row := base + j*nx
				if j == 0 || j == ny-1 {
					clear(d.vortFX[row : row+nx])
					clear(d.vortFY[row : row+nx])
					clear(d.vortFZ[row : row+nx])
					continue
				}
				d.vortFX[row], d.vortFY[row], d.vortFZ[row] = 0, 0, 0
				d.vortFX[row+nx-1], d.vortFY[row+nx-1], d.vortFZ[row+nx-1] = 0, 0, 0
				for i := 1; i < nx-1; i++ {
					idx := row + i
					if d.cellSolid[idx] || !d.liquid[idx] {
						d.vortFX[idx], d.vortFY[idx], d.vortFZ[idx] = 0, 0, 0
						continue
					}
					gx := float32((d.vortMag[idx+1] - d.vortMag[idx-1]) * inv2H[0])
					gy := float32((d.vortMag[idx+nx] - d.vortMag[idx-nx]) * inv2H[1])
					gz := float32((d.vortMag[idx+plane] - d.vortMag[idx-plane]) * inv2H[2])
					if gx == 0 && gy == 0 && gz == 0 {
						d.vortFX[idx], d.vortFY[idx], d.vortFZ[idx] = 0, 0, 0
						continue
					}
					gLen := sqrt32(float32(float32(gx*gx)+float32(gy*gy))+float32(gz*gz)) + 1e-5
					invLen := 1 / gLen
					nxv := float32(gx * invLen)
					nyv := float32(gy * invLen)
					nzv := float32(gz * invLen)

					wx, wy, wz := d.vortX[idx], d.vortY[idx], d.vortZ[idx]
					fx := float32(nyv*wz) - float32(nzv*wy)
					fy := float32(nzv*wx) - float32(nxv*wz)
					fz := float32(nxv*wy) - float32(nyv*wx)
					d.vortFX[idx] = float32(fx * coeff)
					d.vortFY[idx] = float32(fy * coeff)
					d.vortFZ[idx] = float32(fz * coeff)
				}
			}
		}
	})

	forces := [3][]float32{d.vortFX, d.vortFY, d.vortFZ}
	strides := [3]int{1, nx, plane}
	for a := range 3 {
		f := &d.face[a]
		fc := forces[a]
		stride := strides[a]
		d.runParallelRange(f.dims[2], func(k0, k1 int) {
			for k := k0; k < k1; k++ {
				for j := range f.dims[1] {
					for i := range f.dims[0] {
						c := [3]int{i, j, k}
						if c[a] == 0 || c[a] == [3]int{nx, ny, nz}[a] {
							continue
						}
						idx := f.idx(i, j, k)
						if f.solid[idx] {
							continue
						}
						hiCell := d.cellIdx(c[0], c[1], c[2])
						loCell := hiCell - stride
						if !d.liquid[loCell] && !d.liquid[hiCell] {
							continue
						}
						f.vel[idx] += float32((fc[loCell] + fc[hiCell]) * 0.5)
					}
				}
			}
		})
	}
}

// stepWhitewater deterministically emits foam, spray, and bubble particles in high-vorticity,
// high-speed cresting, or trapped-air regions, advects existing particles according to their
// physical regime, ages out expired particles, and drains particles exiting open walls.
func (d *LiquidDomain) stepWhitewater(dt float32) {
	cfg := d.cfg.Whitewater
	d.wwSubStep++
	subIdx := d.wwSubStep
	ppa := d.cfg.ParticlesPerAxis
	invRest := 1 / float32(ppa*ppa*ppa)
	vMin := cfg.MinSpeed
	vortMin := cfg.MinVorticity
	invVRange := 1 / (vMin + 1)
	invVortRange := 1 / (vortMin + 1)
	rateDt := float32(cfg.EmitRate * dt)

	// 1. Advect, classify, and age existing whitewater particles.
	nWW := len(d.whitewater)
	if cap(d.wwExited) < nWW {
		d.wwExited = make([]bool, nWW)
	}
	dead := d.wwExited[:nWW]
	grav := d.cfg.Gravity
	foamAlpha := clamp32(float32(cfg.FoamDrag*dt)/(1+float32(cfg.FoamDrag*dt)), 0, 1)
	bubbleAlpha := clamp32(float32(float32(cfg.FoamDrag*1.5)*dt)/(1+float32(float32(cfg.FoamDrag*1.5)*dt)), 0, 1)

	d.runParallelRange(nWW, func(lo, hi int) {
		for idx := lo; idx < hi; idx++ {
			w := d.whitewater[idx]
			w.Age += dt
			if w.Age >= w.MaxAge {
				dead[idx] = true
				continue
			}
			g := d.gridCoord(w.Pos)
			c := d.cellOf(g)
			cc := d.cellCoords(c)
			fill := float32(0)
			if !d.cellSolid[c] {
				fill = clamp32(float32(d.weight[c]*invRest), 0, 1)
			}
			// Reclassify dynamically by local liquid fill and surface proximity.
			if !d.liquid[c] && fill < 0.2 {
				w.Kind = WhitewaterSpray
			} else if d.bordersAir(cc) || fill < 0.85 {
				w.Kind = WhitewaterFoam
			} else {
				w.Kind = WhitewaterBubble
			}

			switch w.Kind {
			case WhitewaterSpray:
				for a := range 3 {
					w.Vel[a] += float32(grav[a] * dt)
					w.Pos[a] += float32(w.Vel[a] * dt)
				}
			case WhitewaterFoam:
				vf := d.sampleVelocity(w.Pos)
				for a := range 3 {
					w.Vel[a] = lerp32(w.Vel[a], vf[a], foamAlpha)
					w.Pos[a] += float32(w.Vel[a] * dt)
				}
			case WhitewaterBubble:
				vf := d.sampleVelocity(w.Pos)
				for a := range 3 {
					buoy := -float32(grav[a] * cfg.BubbleBuoyancy)
					w.Vel[a] = lerp32(w.Vel[a], vf[a], bubbleAlpha) + float32(buoy*dt)
					w.Pos[a] += float32(w.Vel[a] * dt)
				}
			}

			if d.hasOpenBoundary && d.exitedOpenWall(w.Pos) {
				dead[idx] = true
				continue
			}
			w.Pos = d.constrain(d.whitewater[idx].Pos, w.Pos, &w.Vel)
			if d.hasOpenBoundary && d.exitedOpenWall(w.Pos) {
				dead[idx] = true
				continue
			}
			dead[idx] = false
			d.whitewater[idx] = w
		}
	})

	// Compact surviving whitewater particles in ascending index order.
	keep := 0
	for i := range nWW {
		if dead[i] {
			continue
		}
		if keep != i {
			d.whitewater[keep] = d.whitewater[i]
		}
		keep++
	}
	d.whitewater = d.whitewater[:keep]

	// 2. Emit new whitewater particles deterministically up to MaxParticles.
	if rateDt <= 0 || len(d.whitewater) >= cfg.MaxParticles || len(d.pos) == 0 {
		return
	}
	for pi := range d.pos {
		if len(d.whitewater) >= cfg.MaxParticles {
			break
		}
		p := d.pos[pi]
		v := d.vel[pi]
		g := d.gridCoord(p)
		c := d.cellOf(g)
		if d.cellSolid[c] {
			continue
		}
		speed := sqrt32(float32(float32(v[0]*v[0])+float32(v[1]*v[1])) + float32(v[2]*v[2]))
		vort := float32(0)
		if len(d.vortMag) == d.n {
			vort = d.vortMag[c]
		}
		if speed < vMin && vort < vortMin {
			continue
		}
		phiK := clamp32(float32((speed-vMin)*invVRange), 0, 1)
		phiW := clamp32(float32((vort-vortMin)*invVortRange), 0, 1)
		pot := max(phiK, phiW)
		if pot <= 0 {
			continue
		}
		cc := d.cellCoords(c)
		fill := clamp32(float32(d.weight[c]*invRest), 0, 1)
		isSurface := d.bordersAir(cc) || fill < 0.85
		// Boost emission on fast cresting surface regions and turbulent shear regions.
		boost := float32(0.5)
		if isSurface {
			boost = 1.0
		} else if phiW > 0 {
			boost = 0.75
		}
		expected := float32(float32(pot*boost) * rateDt)
		h := splitMix64(d.cfg.Seed ^ (subIdx * 0x9e3779b97f4a7c15) ^ (uint64(pi) * 0xbf58476d1ce4e5b9))
		u := float32(h>>40) / float32(1<<24)
		if u >= expected {
			continue
		}
		// Compute deterministic jitter offset and lifetime variation.
		h1 := splitMix64(h + 1)
		h2 := splitMix64(h + 2)
		h3 := splitMix64(h + 3)
		h4 := splitMix64(h + 4)
		toSigned := func(x uint64) float32 {
			return float32(float32(x>>40)/float32(1<<24)*2) - 1
		}
		jitter := float32(d.minH * 0.25)
		wp := [3]float32{
			p[0] + float32(toSigned(h1)*jitter),
			p[1] + float32(toSigned(h2)*jitter),
			p[2] + float32(toSigned(h3)*jitter),
		}
		wv := [3]float32{
			v[0] + float32(toSigned(h2)*0.15),
			v[1] + float32(toSigned(h3)*0.15),
			v[2] + float32(toSigned(h1)*0.15),
		}
		lifeScale := float32(0.7) + float32(float32(h4>>40)/float32(1<<24)*0.6)
		maxAge := float32(cfg.Lifetime * lifeScale)
		if maxAge < dt {
			maxAge = dt
		}
		kind := WhitewaterBubble
		if fill < 0.35 {
			kind = WhitewaterSpray
		} else if isSurface {
			kind = WhitewaterFoam
		}
		wp = d.constrain(p, wp, &wv)
		if d.hasOpenBoundary && d.exitedOpenWall(wp) {
			continue
		}
		d.whitewater = append(d.whitewater, WhitewaterParticle{
			Pos:    wp,
			Vel:    wv,
			Age:    0,
			MaxAge: maxAge,
			Kind:   kind,
		})
	}
}
