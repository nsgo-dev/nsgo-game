package fluid3d

import (
	"fmt"
	"math"
)

func (d *Domain) ensureSolidBuffers() {
	if d.staticCellSolid != nil {
		return
	}
	uLen := (d.nx + 1) * d.ny * d.nz
	vLen := d.nx * (d.ny + 1) * d.nz
	wLen := d.nx * d.ny * (d.nz + 1)
	d.staticCellSolid = make([]bool, d.n)
	d.dynCellSolid = make([]bool, d.n)
	d.cellSolid = make([]bool, d.n)
	d.uSolid = make([]bool, uLen)
	d.vSolid = make([]bool, vLen)
	d.wSolid = make([]bool, wLen)
	d.uSolidVel = make([]float32, uLen)
	d.vSolidVel = make([]float32, vLen)
	d.wSolidVel = make([]float32, wLen)
}

func (d *Domain) domainHalfExtents() [3]float32 {
	return [3]float32{
		float32(d.cfg.Size[0] * 0.5),
		float32(d.cfg.Size[1] * 0.5),
		float32(d.cfg.Size[2] * 0.5),
	}
}

func (d *Domain) initStaticObstacles(obstacles []Obstacle) error {
	if len(obstacles) == 0 {
		return nil
	}
	d.ensureSolidBuffers()
	half := d.domainHalfExtents()
	anySolid := false
	for k := range d.nz {
		pz := float32((float32(k)+0.5)*d.dz) - half[2]
		for j := range d.ny {
			py := float32((float32(j)+0.5)*d.dy) - half[1]
			row := d.nx * (j + d.ny*k)
			for i := range d.nx {
				px := float32((float32(i)+0.5)*d.dx) - half[0]
				phi, _, err := obstacleDistance(obstacles, [3]float32{px, py, pz})
				if err != nil {
					return err
				}
				solid := phi < 0
				d.staticCellSolid[row+i] = solid
				d.cellSolid[row+i] = solid
				if solid {
					anySolid = true
				}
			}
		}
	}
	d.hasSolid = anySolid
	if anySolid {
		d.rebuildSolidFaces(nil)
	}
	return nil
}

// SetDynamicObstacles updates per-step moving or deformable solid obstacles on d, merging
// them with any static Config.Obstacles. Passing nil or an empty slice clears dynamic
// obstacles back to static-only solids. Moving obstacles implementing MovingObstacle
// transfer their surface velocity (such as v + omega x r) onto adjacent MAC solid faces.
// Validation is atomic: if any obstacle is nil or returns NaN, d's obstacle state is unchanged.
func (d *Domain) SetDynamicObstacles(obstacles []Obstacle) error {
	for i, o := range obstacles {
		if o == nil {
			return fmt.Errorf("%w: dynamic obstacle %d is nil", ErrInvalidConfig, i)
		}
	}
	if len(obstacles) == 0 && len(d.cfg.Obstacles) == 0 {
		d.dynObstacles = d.dynObstacles[:0]
		if d.hasSolid {
			clear(d.dynCellSolid)
			clear(d.cellSolid)
			clear(d.uSolid)
			clear(d.vSolid)
			clear(d.wSolid)
			clear(d.uSolidVel)
			clear(d.vSolidVel)
			clear(d.wSolidVel)
			d.hasSolid = false
		}
		return nil
	}

	// Evaluate all dynamic obstacle SDFs into a temporary buffer before mutating d so any error leaves d unchanged.
	half := d.domainHalfExtents()
	var nextDyn []bool
	if len(obstacles) > 0 {
		nextDyn = make([]bool, d.n)
		for k := range d.nz {
			pz := float32((float32(k)+0.5)*d.dz) - half[2]
			for j := range d.ny {
				py := float32((float32(j)+0.5)*d.dy) - half[1]
				row := d.nx * (j + d.ny*k)
				for i := range d.nx {
					px := float32((float32(i)+0.5)*d.dx) - half[0]
					phi, _, err := obstacleDistance(obstacles, [3]float32{px, py, pz})
					if err != nil {
						return err
					}
					nextDyn[row+i] = phi < 0
				}
			}
		}
	}

	// Commit atomically after all SDF checks succeeded.
	d.ensureSolidBuffers()
	d.dynObstacles = append(d.dynObstacles[:0], obstacles...)

	anySolid := false
	if nextDyn == nil {
		clear(d.dynCellSolid)
		copy(d.cellSolid, d.staticCellSolid)
		for _, s := range d.cellSolid {
			if s {
				anySolid = true
				break
			}
		}
	} else {
		copy(d.dynCellSolid, nextDyn)
		for idx := range d.n {
			solid := d.staticCellSolid[idx] || nextDyn[idx]
			d.cellSolid[idx] = solid
			if solid {
				anySolid = true
			}
		}
	}
	d.hasSolid = anySolid
	if anySolid {
		d.rebuildSolidFaces(d.dynObstacles)
		d.clearSolidInteriorScalars()
		d.enforceVelocityBoundaries()
	} else {
		clear(d.uSolid)
		clear(d.vSolid)
		clear(d.wSolid)
		clear(d.uSolidVel)
		clear(d.vSolidVel)
		clear(d.wSolidVel)
	}
	return nil
}

// IsSolid reports whether grid cell (i, j, k) is currently occupied by a static or dynamic solid obstacle.
func (d *Domain) IsSolid(i, j, k int) bool {
	if !d.hasSolid || i < 0 || j < 0 || k < 0 || i >= d.nx || j >= d.ny || k >= d.nz {
		return false
	}
	return d.cellSolid[d.cellIdx(i, j, k)]
}

// SampleVelocity trilinearly samples d's MAC velocity field at domain-local point p (meters).
func (d *Domain) SampleVelocity(p [3]float32) [3]float32 {
	half := d.domainHalfExtents()
	gx := float32((p[0] + half[0]) * d.invDx)
	gy := float32((p[1] + half[1]) * d.invDy)
	gz := float32((p[2] + half[2]) * d.invDz)
	return [3]float32{
		sampleGrid3D(d.velX, d.nx+1, d.ny, d.nz, gx, gy-0.5, gz-0.5, false),
		sampleGrid3D(d.velY, d.nx, d.ny+1, d.nz, gx-0.5, gy, gz-0.5, false),
		sampleGrid3D(d.velZ, d.nx, d.ny, d.nz+1, gx-0.5, gy-0.5, gz, false),
	}
}

func (d *Domain) clearSolidInteriorScalars() {
	hasFuel := d.fuel != nil
	for idx, solid := range d.cellSolid {
		if !solid {
			continue
		}
		d.density[idx] = 0
		d.temp[idx] = 0
		if hasFuel {
			d.fuel[idx] = 0
			d.flame[idx] = 0
		}
	}
}

func (d *Domain) rebuildSolidFaces(dyn []Obstacle) {
	nx, ny, nz := d.nx, d.ny, d.nz
	half := d.domainHalfExtents()
	hasDyn := len(dyn) > 0
	hasStatic := len(d.cfg.Obstacles) > 0
	maxH := max(d.dx, d.dy, d.dz)
	velReach := float32(maxH * 1.5)

	sampleDynVel := func(pos [3]float32, bordersStatic bool) [3]float32 {
		if !hasDyn {
			return [3]float32{}
		}
		phiDyn, oi, err := obstacleDistance(dyn, pos)
		if err != nil || oi < 0 || phiDyn > velReach {
			return [3]float32{}
		}
		if bordersStatic && hasStatic {
			if phiStatic, _, errS := obstacleDistance(d.cfg.Obstacles, pos); errS == nil && phiStatic < phiDyn {
				return [3]float32{}
			}
		}
		return obstacleVelocityAt(dyn[oi], pos)
	}

	// X faces: (nx+1) * ny * nz
	for k := range nz {
		pz := float32((float32(k)+0.5)*d.dz) - half[2]
		for j := range ny {
			py := float32((float32(j)+0.5)*d.dy) - half[1]
			uRow := (nx + 1) * (j + ny*k)
			cRow := nx * (j + ny*k)
			for i := 0; i <= nx; i++ {
				loSolid := i > 0 && d.cellSolid[cRow+i-1]
				hiSolid := i < nx && d.cellSolid[cRow+i]
				solid := loSolid || hiSolid
				d.uSolid[uRow+i] = solid
				if solid && hasDyn {
					loDyn := i > 0 && d.dynCellSolid[cRow+i-1]
					hiDyn := i < nx && d.dynCellSolid[cRow+i]
					if loDyn || hiDyn {
						loStat := i > 0 && d.staticCellSolid[cRow+i-1]
						hiStat := i < nx && d.staticCellSolid[cRow+i]
						px := float32(float32(i)*d.dx) - half[0]
						d.uSolidVel[uRow+i] = sampleDynVel([3]float32{px, py, pz}, loStat || hiStat)[0]
					} else {
						d.uSolidVel[uRow+i] = 0
					}
				} else {
					d.uSolidVel[uRow+i] = 0
				}
			}
		}
	}

	// Y faces: nx * (ny+1) * nz
	for k := range nz {
		pz := float32((float32(k)+0.5)*d.dz) - half[2]
		for j := 0; j <= ny; j++ {
			py := float32(float32(j)*d.dy) - half[1]
			vRow := nx * (j + (ny+1)*k)
			for i := range nx {
				loIdx := i + nx*((j-1)+ny*k)
				hiIdx := i + nx*(j+ny*k)
				loSolid := j > 0 && d.cellSolid[loIdx]
				hiSolid := j < ny && d.cellSolid[hiIdx]
				solid := loSolid || hiSolid
				d.vSolid[vRow+i] = solid
				if solid && hasDyn {
					loDyn := j > 0 && d.dynCellSolid[loIdx]
					hiDyn := j < ny && d.dynCellSolid[hiIdx]
					if loDyn || hiDyn {
						loStat := j > 0 && d.staticCellSolid[loIdx]
						hiStat := j < ny && d.staticCellSolid[hiIdx]
						px := float32((float32(i)+0.5)*d.dx) - half[0]
						d.vSolidVel[vRow+i] = sampleDynVel([3]float32{px, py, pz}, loStat || hiStat)[1]
					} else {
						d.vSolidVel[vRow+i] = 0
					}
				} else {
					d.vSolidVel[vRow+i] = 0
				}
			}
		}
	}

	// Z faces: nx * ny * (nz+1)
	plane := nx * ny
	for k := 0; k <= nz; k++ {
		pz := float32(float32(k)*d.dz) - half[2]
		wPlane := k * plane
		for j := range ny {
			py := float32((float32(j)+0.5)*d.dy) - half[1]
			row := j * nx
			for i := range nx {
				loIdx := (k-1)*plane + row + i
				hiIdx := k*plane + row + i
				loSolid := k > 0 && d.cellSolid[loIdx]
				hiSolid := k < nz && d.cellSolid[hiIdx]
				solid := loSolid || hiSolid
				d.wSolid[wPlane+row+i] = solid
				if solid && hasDyn {
					loDyn := k > 0 && d.dynCellSolid[loIdx]
					hiDyn := k < nz && d.dynCellSolid[hiIdx]
					if loDyn || hiDyn {
						loStat := k > 0 && d.staticCellSolid[loIdx]
						hiStat := k < nz && d.staticCellSolid[hiIdx]
						px := float32((float32(i)+0.5)*d.dx) - half[0]
						d.wSolidVel[wPlane+row+i] = sampleDynVel([3]float32{px, py, pz}, loStat || hiStat)[2]
					} else {
						d.wSolidVel[wPlane+row+i] = 0
					}
				} else {
					d.wSolidVel[wPlane+row+i] = 0
				}
			}
		}
	}
}

func rbgsSolidCell(p, div []float32, solid []bool, idx, i, j, k, nx, ny, nz, plane int, ax, ay, az, omega float32, open bool) {
	if solid[idx] {
		p[idx] = 0
		return
	}
	var sum, diag float32
	if i > 0 {
		if !solid[idx-1] {
			sum = sum + float32(ax*p[idx-1])
			diag = diag + ax
		}
	} else if open {
		diag = diag + ax
	}
	if i+1 < nx {
		if !solid[idx+1] {
			sum = sum + float32(ax*p[idx+1])
			diag = diag + ax
		}
	} else if open {
		diag = diag + ax
	}
	if j > 0 {
		if !solid[idx-nx] {
			sum = sum + float32(ay*p[idx-nx])
			diag = diag + ay
		}
	} else if open {
		diag = diag + ay
	}
	if j+1 < ny {
		if !solid[idx+nx] {
			sum = sum + float32(ay*p[idx+nx])
			diag = diag + ay
		}
	} else if open {
		diag = diag + ay
	}
	if k > 0 {
		if !solid[idx-plane] {
			sum = sum + float32(az*p[idx-plane])
			diag = diag + az
		}
	} else if open {
		diag = diag + az
	}
	if k+1 < nz {
		if !solid[idx+plane] {
			sum = sum + float32(az*p[idx+plane])
			diag = diag + az
		}
	} else if open {
		diag = diag + az
	}
	if diag > 0 {
		pNew := (sum - div[idx]) / diag
		old := p[idx]
		p[idx] = old + float32(omega*(pNew-old))
	} else {
		p[idx] = 0
	}
}

// clipScalarTraceAgainstSolids clamps a semi-Lagrangian backtrace from cell (i,j,k) to (sx,sy,sz)
// so the ray never crosses through a solid cell (preventing scalar leakage across thin walls).
func (d *Domain) clipScalarTraceAgainstSolids(i, j, k int, sx, sy, sz float32) (float32, float32, float32) {
	ox, oy, oz := float32(i), float32(j), float32(k)
	dx, dy, dz := sx-ox, sy-oy, sz-oz
	maxStep := max(abs32(dx), abs32(dy), abs32(dz))
	if maxStep <= 0 {
		return ox, oy, oz
	}
	maxSteps := max(d.nx, d.ny, d.nz) * 2
	steps := clampInt(int(math.Ceil(float64(maxStep)*2.0)), 1, maxSteps)
	invSteps := 1 / float32(steps)
	prevX, prevY, prevZ := ox, oy, oz
	for s := 1; s <= steps; s++ {
		t := float32(s) * invSteps
		cx := ox + float32(dx*t)
		cy := oy + float32(dy*t)
		cz := oz + float32(dz*t)
		ci := int(math.Floor(float64(cx) + 0.5))
		cj := int(math.Floor(float64(cy) + 0.5))
		ck := int(math.Floor(float64(cz) + 0.5))
		if ci >= 0 && ci < d.nx && cj >= 0 && cj < d.ny && ck >= 0 && ck < d.nz {
			if d.cellSolid[d.cellIdx(ci, cj, ck)] {
				return prevX, prevY, prevZ
			}
		}
		prevX, prevY, prevZ = cx, cy, cz
	}
	return sx, sy, sz
}

// sampleScalarsSolidMasked performs trilinear interpolation excluding solid corners so solid
// interiors (zero) neither leak across thin walls nor falsely pull values from behind a wall.
func (d *Domain) sampleScalarsSolidMasked(
	dens, temp, fuel []float32,
	hasFuel bool,
	x, y, z float32,
	fallbackIdx int,
) (dv, tv, fv float32) {
	nx, ny, nz := d.nx, d.ny, d.nz
	plane := nx * ny
	i0 := int(x)
	j0 := int(y)
	k0 := int(z)
	i1 := min(i0+1, nx-1)
	j1 := min(j0+1, ny-1)
	k1 := min(k0+1, nz-1)
	tx := x - float32(i0)
	ty := y - float32(j0)
	tz := z - float32(k0)

	wx0, wx1 := 1-tx, tx
	wy0, wy1 := 1-ty, ty
	wz0, wz1 := 1-tz, tz

	z0, z1 := k0*plane, k1*plane
	y0, y1 := j0*nx, j1*nx
	idxs := [8]int{
		z0 + y0 + i0, z0 + y0 + i1,
		z0 + y1 + i0, z0 + y1 + i1,
		z1 + y0 + i0, z1 + y0 + i1,
		z1 + y1 + i0, z1 + y1 + i1,
	}
	ws := [8]float32{
		float32(float32(wx0*wy0) * wz0), float32(float32(wx1*wy0) * wz0),
		float32(float32(wx0*wy1) * wz0), float32(float32(wx1*wy1) * wz0),
		float32(float32(wx0*wy0) * wz1), float32(float32(wx1*wy0) * wz1),
		float32(float32(wx0*wy1) * wz1), float32(float32(wx1*wy1) * wz1),
	}
	var wSum, dSum, tSum, fSum float32
	for c := range 8 {
		ci := idxs[c]
		if d.cellSolid[ci] {
			continue
		}
		w := ws[c]
		wSum += w
		dSum += float32(w * dens[ci])
		tSum += float32(w * temp[ci])
		if hasFuel {
			fSum += float32(w * fuel[ci])
		}
	}
	if wSum <= 1e-12 {
		dv = dens[fallbackIdx]
		tv = temp[fallbackIdx]
		if hasFuel {
			fv = fuel[fallbackIdx]
		}
		return dv, tv, fv
	}
	invW := 1 / wSum
	dv = float32(dSum * invW)
	tv = float32(tSum * invW)
	if hasFuel {
		fv = float32(fSum * invW)
	}
	return dv, tv, fv
}
