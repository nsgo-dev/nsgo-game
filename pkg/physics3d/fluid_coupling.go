package physics3d

import (
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
)

const (
	defaultLiquidDensity  float32 = 1000.0
	defaultGasDensity     float32 = 1.2
	defaultLinearDrag     float32 = 1.0
	defaultAngularDrag    float32 = 0.5
	defaultPressureScale  float32 = 1.0
	defaultCouplingMaxAcc float32 = 200.0
	defaultCouplingSample         = 3
)

// FluidCouplingConfig configures deterministic two-way coupling between a physics3d.World
// and a fluid3d.LiquidDomain or fluid3d.Domain.
type FluidCouplingConfig struct {
	// DomainOrigin is the fluid domain's center in world coordinates (meters).
	DomainOrigin Vec3
	// DomainRot is the fluid domain's world orientation (zero or identity leaves it axis-aligned).
	DomainRot Quat
	// FluidDensity is the fluid's mass density in kg/m^3; 0 defaults to 1000 for liquid and 1.2 for gas.
	FluidDensity float32
	// LinearDrag scales linear hydrodynamic drag; 0 defaults to 1.0 (negative disables drag).
	LinearDrag float32
	// AngularDrag scales angular hydrodynamic drag; 0 defaults to 0.5 (negative disables angular drag).
	AngularDrag float32
	// PressureScale scales quadratic current/pressure push from relative fluid flow; 0 defaults to 1.0 (negative disables it).
	PressureScale float32
	// ExcludeStatic omits static bodies from obstacle voxelization when true.
	ExcludeStatic bool
	// ExcludeKinematic omits kinematic bodies from obstacle voxelization when true.
	ExcludeKinematic bool
	// LayerMask restricts coupling to bodies whose Layer overlaps LayerMask; 0 defaults to LayerAll.
	LayerMask LayerMask
	// MaxAccel caps hydrodynamic acceleration (m/s^2) applied to any body per step; 0 defaults to 200.
	MaxAccel float32
	// SamplesPerAxis sets the deterministic quadrature resolution per axis inside each body's bounds;
	// 0 defaults to 3 (clamped to [2, 6]).
	SamplesPerAxis int
}

func (c FluidCouplingConfig) effectiveFluidDensity(isLiquid bool) float32 {
	if isFinite32(c.FluidDensity) && c.FluidDensity > 0 {
		return c.FluidDensity
	}
	if isLiquid {
		return defaultLiquidDensity
	}
	return defaultGasDensity
}

func (c FluidCouplingConfig) effectiveLinearDrag() float32 {
	if !isFinite32(c.LinearDrag) || c.LinearDrag < 0 {
		return 0
	}
	if c.LinearDrag == 0 {
		return defaultLinearDrag
	}
	return c.LinearDrag
}

func (c FluidCouplingConfig) effectiveAngularDrag() float32 {
	if !isFinite32(c.AngularDrag) || c.AngularDrag < 0 {
		return 0
	}
	if c.AngularDrag == 0 {
		return defaultAngularDrag
	}
	return c.AngularDrag
}

func (c FluidCouplingConfig) effectivePressureScale() float32 {
	if !isFinite32(c.PressureScale) || c.PressureScale < 0 {
		return 0
	}
	if c.PressureScale == 0 {
		return defaultPressureScale
	}
	return c.PressureScale
}

func (c FluidCouplingConfig) effectiveMaxAccel() float32 {
	if isFinite32(c.MaxAccel) && c.MaxAccel > 0 {
		return c.MaxAccel
	}
	return defaultCouplingMaxAcc
}

func (c FluidCouplingConfig) effectiveSamples() int {
	if c.SamplesPerAxis <= 0 {
		return defaultCouplingSample
	}
	return clampInt(c.SamplesPerAxis, 2, 6)
}

func (c FluidCouplingConfig) effectiveLayerMask() LayerMask {
	if c.LayerMask == 0 {
		return LayerAll
	}
	return c.LayerMask
}

// FluidBodyCoupler bridges a physics3d.World with fluid3d.LiquidDomain and fluid3d.Domain
// for deterministic two-way rigid-body/fluid coupling: rigid bodies rasterize into moving
// fluid3d obstacles with exact linear + angular surface velocities, and integrated buoyancy,
// fluid drag, and current impulses are applied back to dynamic rigid bodies.
type FluidBodyCoupler struct {
	world       *World
	cfg         FluidCouplingConfig
	obstacleBuf []fluid3d.Obstacle
}

// NewFluidBodyCoupler creates a deterministic two-way coupler bound to world.
func NewFluidBodyCoupler(world *World, cfg FluidCouplingConfig) *FluidBodyCoupler {
	return &FluidBodyCoupler{
		world: world,
		cfg:   cfg,
	}
}

// Config returns the coupler's current configuration.
func (c *FluidBodyCoupler) Config() FluidCouplingConfig {
	if c == nil {
		return FluidCouplingConfig{}
	}
	return c.cfg
}

// SetConfig updates the coupler's configuration.
func (c *FluidBodyCoupler) SetConfig(cfg FluidCouplingConfig) {
	if c == nil {
		return
	}
	c.cfg = cfg
}

// bodyFluidObstacle adapts a physics3d.Body's shape and rigid velocity into a
// deterministic fluid3d.MovingObstacle in domain-local coordinates.
type bodyFluidObstacle struct {
	shape  Shape
	bounds Box
	com    Vec3
	linVel Vec3
	angVel Vec3
	moving bool
}

func (o bodyFluidObstacle) SignedDistance(p [3]float32) float32 {
	return shapeSignedDistance3D(o.shape, o.bounds, Vec3{X: p[0], Y: p[1], Z: p[2]})
}

func (o bodyFluidObstacle) VelocityAt(p [3]float32) [3]float32 {
	if !o.moving {
		return [3]float32{}
	}
	rx := p[0] - o.com.X
	ry := p[1] - o.com.Y
	rz := p[2] - o.com.Z
	wx, wy, wz := o.angVel.X, o.angVel.Y, o.angVel.Z
	cx := float32(wy*rz) - float32(wz*ry)
	cy := float32(wz*rx) - float32(wx*rz)
	cz := float32(wx*ry) - float32(wy*rx)
	return [3]float32{
		o.linVel.X + cx,
		o.linVel.Y + cy,
		o.linVel.Z + cz,
	}
}

func boxSDF(b Box, rot Quat, hasRot bool, p Vec3) float32 {
	d := p.Sub(b.Center)
	if hasRot {
		d = rot.Conjugate().RotateVec(d)
	}
	qx := abs32(d.X) - b.HalfExtents.X
	qy := abs32(d.Y) - b.HalfExtents.Y
	qz := abs32(d.Z) - b.HalfExtents.Z
	var outSq float32
	if qx > 0 {
		outSq += float32(qx * qx)
	}
	if qy > 0 {
		outSq += float32(qy * qy)
	}
	if qz > 0 {
		outSq += float32(qz * qz)
	}
	inside := qx
	if qy > inside {
		inside = qy
	}
	if qz > inside {
		inside = qz
	}
	if inside > 0 {
		inside = 0
	}
	return sqrt32(outSq) + inside
}

func shapeSignedDistance3D(s Shape, fallbackBounds Box, p Vec3) float32 {
	switch s.Kind {
	case ShapeSphere:
		d := p.Sub(s.Sphere.Center)
		dist := sqrt32(float32(float32(d.X*d.X)+float32(d.Y*d.Y)) + float32(d.Z*d.Z))
		return dist - s.Sphere.Radius
	case ShapeBox:
		rot, hasRot := s.orientedBox()
		return boxSDF(s.Box, rot, hasRot, p)
	case ShapeCapsule:
		closest := closestPointOnSegment(s.Capsule.A, s.Capsule.B, p)
		d := p.Sub(closest)
		dist := sqrt32(float32(float32(d.X*d.X)+float32(d.Y*d.Y)) + float32(d.Z*d.Z))
		return dist - s.Capsule.Radius
	case ShapeCylinder:
		c := s.Cylinder
		axis := c.B.Sub(c.A)
		segLen := axis.Len()
		if segLen <= 1e-6 || c.Radius <= 0 {
			return boxSDF(fallbackBounds, Quat{}, false, p)
		}
		invLen := 1 / segLen
		u := Vec3{X: float32(axis.X * invLen), Y: float32(axis.Y * invLen), Z: float32(axis.Z * invLen)}
		mid := c.A.Add(c.B).Scale(0.5)
		rel := p.Sub(mid)
		hHalf := float32(segLen * 0.5)
		ax := float32(float32(rel.X*u.X)+float32(rel.Y*u.Y)) + float32(rel.Z*u.Z)
		radX := rel.X - float32(ax*u.X)
		radY := rel.Y - float32(ax*u.Y)
		radZ := rel.Z - float32(ax*u.Z)
		rad := sqrt32(float32(float32(radX*radX)+float32(radY*radY)) + float32(radZ*radZ))
		dr := rad - c.Radius
		da := abs32(ax) - hHalf
		var outSq float32
		if dr > 0 {
			outSq += float32(dr * dr)
		}
		if da > 0 {
			outSq += float32(da * da)
		}
		inside := dr
		if da > inside {
			inside = da
		}
		if inside > 0 {
			inside = 0
		}
		return sqrt32(outSq) + inside
	case ShapeConvexHull:
		g := s.Hull.geom
		if g == nil || len(g.faces) == 0 {
			return boxSDF(fallbackBounds, Quat{}, false, p)
		}
		d := toDV(normalizedQuat(s.Rot).Conjugate().RotateVec(p.Sub(s.Hull.Center)))
		maxPlane := math.Inf(-1)
		for _, f := range g.faces {
			dist := f.n.dot(d) - f.d
			if dist > maxPlane {
				maxPlane = dist
			}
		}
		return float32(maxPlane)
	case ShapeCompound:
		if len(s.Children) == 0 {
			return boxSDF(fallbackBounds, Quat{}, false, p)
		}
		best := float32(math.MaxFloat32)
		anySolid := false
		for _, child := range s.Children {
			if child.Trigger {
				continue
			}
			cs := child.LocalShape()
			d := shapeSignedDistance3D(cs, cs.Bounds(), p)
			if d < best {
				best = d
				anySolid = true
			}
		}
		if !anySolid {
			return math.MaxFloat32
		}
		return best
	default:
		return boxSDF(fallbackBounds, Quat{}, false, p)
	}
}

func (c *FluidBodyCoupler) domainTransform() (origin Vec3, rot, invRot Quat, hasRot bool) {
	origin = c.cfg.DomainOrigin
	if !isFiniteVec(origin) {
		origin = Vec3{}
	}
	if !isFiniteQuat(c.cfg.DomainRot) || c.cfg.DomainRot.IsIdentity() {
		return origin, QuatIdentity(), QuatIdentity(), false
	}
	rot = normalizedQuat(c.cfg.DomainRot)
	return origin, rot, rot.Conjugate(), true
}

func (c *FluidBodyCoupler) worldToDomainPoint(p, origin Vec3, invRot Quat, hasRot bool) Vec3 {
	rel := p.Sub(origin)
	if hasRot {
		return invRot.RotateVec(rel)
	}
	return rel
}

func (c *FluidBodyCoupler) worldToDomainVec(v Vec3, invRot Quat, hasRot bool) Vec3 {
	if hasRot {
		return invRot.RotateVec(v)
	}
	return v
}

func (c *FluidBodyCoupler) domainToWorldPoint(p, origin Vec3, rot Quat, hasRot bool) Vec3 {
	if hasRot {
		return rot.RotateVec(p).Add(origin)
	}
	return p.Add(origin)
}

func (c *FluidBodyCoupler) domainToWorldVec(v Vec3, rot Quat, hasRot bool) Vec3 {
	if hasRot {
		return rot.RotateVec(v)
	}
	return v
}

func (c *FluidBodyCoupler) bodyDomainShape(b *Body, origin Vec3, invRot Quat, hasRot bool) Shape {
	domPos := c.worldToDomainPoint(b.Pos, origin, invRot, hasRot)
	domRot := normalizedQuat(b.Rot)
	if hasRot {
		domRot = invRot.Mul(domRot).Norm()
	}
	return b.Shape.Transformed(domPos, domRot)
}

func (c *FluidBodyCoupler) bodyMatchesLayer(b *Body) bool {
	bodyLayer := b.Layer
	if bodyLayer == 0 {
		bodyLayer = LayerAll
	}
	return bodyLayer&c.cfg.effectiveLayerMask() != 0
}

// BuildObstacles rasterizes eligible physics3d.World bodies (in deterministic World.Bodies order)
// that overlap a fluid domain of size domainSize (centered at DomainOrigin) into moving fluid3d.Obstacles.
func (c *FluidBodyCoupler) BuildObstacles(domainSize [3]float32) []fluid3d.Obstacle {
	if c == nil || c.world == nil {
		return nil
	}
	origin, _, invRot, hasRot := c.domainTransform()
	domBox := Box{
		HalfExtents: Vec3{
			X: float32(domainSize[0] * 0.5),
			Y: float32(domainSize[1] * 0.5),
			Z: float32(domainSize[2] * 0.5),
		},
	}
	c.obstacleBuf = c.obstacleBuf[:0]
	for _, b := range c.world.Bodies() {
		if b == nil || b.IsTrigger || !isFiniteVec(b.Pos) {
			continue
		}
		if b.Static && c.cfg.ExcludeStatic {
			continue
		}
		if b.Kinematic && c.cfg.ExcludeKinematic {
			continue
		}
		if !c.bodyMatchesLayer(b) {
			continue
		}
		domShape := c.bodyDomainShape(b, origin, invRot, hasRot)
		bounds := domShape.Bounds()
		if !aabbOverlap(bounds, domBox) {
			continue
		}
		obs := bodyFluidObstacle{
			shape:  domShape,
			bounds: bounds,
			com:    c.worldToDomainPoint(b.WorldCenterOfMass(), origin, invRot, hasRot),
			moving: !b.Static,
		}
		if obs.moving {
			if isFiniteVec(b.Vel) {
				obs.linVel = c.worldToDomainVec(b.Vel, invRot, hasRot)
			}
			if isFiniteVec(b.AngVel) {
				obs.angVel = c.worldToDomainVec(b.AngVel, invRot, hasRot)
			}
		}
		c.obstacleBuf = append(c.obstacleBuf, obs)
	}
	return c.obstacleBuf
}

// SyncLiquid updates liquid's dynamic obstacles from the world's current body poses and velocities.
func (c *FluidBodyCoupler) SyncLiquid(liquid *fluid3d.LiquidDomain) error {
	if c == nil || c.world == nil || liquid == nil {
		return nil
	}
	obs := c.BuildObstacles(liquid.Config().Size)
	return liquid.SetDynamicObstacles(obs)
}

// SyncSmoke updates smoke's dynamic obstacles from the world's current body poses and velocities.
func (c *FluidBodyCoupler) SyncSmoke(smoke *fluid3d.Domain) error {
	if c == nil || c.world == nil || smoke == nil {
		return nil
	}
	obs := c.BuildObstacles(smoke.Config().Size)
	return smoke.SetDynamicObstacles(obs)
}

// ApplyLiquidForces integrates displaced fluid volume, Archimedes buoyancy, linear/angular fluid drag,
// and current push from liquid onto dynamic bodies in world for step duration dt (seconds).
func (c *FluidBodyCoupler) ApplyLiquidForces(liquid *fluid3d.LiquidDomain, dt float32) {
	if c == nil || c.world == nil || liquid == nil || !isFinite32(dt) || dt <= 0 {
		return
	}
	lcfg := liquid.Config()
	nx, ny, nz := liquid.Dims()
	if nx <= 0 || ny <= 0 || nz <= 0 {
		return
	}
	hx := lcfg.Size[0] / float32(nx)
	hy := lcfg.Size[1] / float32(ny)
	hz := lcfg.Size[2] / float32(nz)
	invHx, invHy, invHz := 1/hx, 1/hy, 1/hz
	halfX := float32(lcfg.Size[0] * 0.5)
	halfY := float32(lcfg.Size[1] * 0.5)
	halfZ := float32(lcfg.Size[2] * 0.5)

	origin, rot, invRot, hasRot := c.domainTransform()
	domBox := Box{HalfExtents: Vec3{X: halfX, Y: halfY, Z: halfZ}}
	fluidDensity := c.cfg.effectiveFluidDensity(true)
	linDrag := c.cfg.effectiveLinearDrag()
	angDrag := c.cfg.effectiveAngularDrag()
	pressScale := c.cfg.effectivePressureScale()
	maxAccel := c.cfg.effectiveMaxAccel()
	samples := c.cfg.effectiveSamples()
	invSamples := 1 / float32(samples)

	layerFill := make([]float32, ny)
	layerVel := make([]Vec3, ny)

	for _, b := range c.world.Bodies() {
		if b == nil || b.Static || b.Kinematic || b.IsTrigger || b.InvMass <= 0 || !isFinite32(b.Mass) || b.Mass <= 0 || !isFiniteVec(b.Pos) {
			continue
		}
		if !c.bodyMatchesLayer(b) {
			continue
		}
		domShape := c.bodyDomainShape(b, origin, invRot, hasRot)
		bounds := domShape.Bounds()
		if !aabbOverlap(bounds, domBox) {
			continue
		}
		bodyVol := shapeVolume3D(domShape)
		if !(bodyVol > 0) || math.IsNaN(bodyVol) || math.IsInf(bodyVol, 0) {
			he := bounds.HalfExtents
			bodyVol = 8.0 * float64(he.X) * float64(he.Y) * float64(he.Z)
		}
		if !(bodyVol > 0) {
			continue
		}

		bMin := bounds.Min()
		bMax := bounds.Max()
		i0 := clampInt(int(math.Floor(float64((bMin.X+halfX)*invHx))), 0, nx-1)
		i1 := clampInt(int(math.Floor(float64((bMax.X+halfX)*invHx))), 0, nx-1)
		j0 := clampInt(int(math.Floor(float64((bMin.Y+halfY)*invHy))), 0, ny-1)
		j1 := clampInt(int(math.Floor(float64((bMax.Y+halfY)*invHy))), 0, ny-1)
		k0 := clampInt(int(math.Floor(float64((bMin.Z+halfZ)*invHz))), 0, nz-1)
		k1 := clampInt(int(math.Floor(float64((bMax.Z+halfZ)*invHz))), 0, nz-1)

		si0, si1 := max(i0-1, 0), min(i1+1, nx-1)
		sj0, sj1 := max(j0-1, 0), min(j1+1, ny-1)
		sk0, sk1 := max(k0-1, 0), min(k1+1, nz-1)

		anyLiquid := false
		for j := sj0; j <= sj1; j++ {
			py := float32((float32(j)+0.5)*hy) - halfY
			nonSolid := 0
			liqCells := 0
			var fillSum float32
			var vxSum, vySum, vzSum, velW float32
			for k := sk0; k <= sk1; k++ {
				pz := float32((float32(k)+0.5)*hz) - halfZ
				for i := si0; i <= si1; i++ {
					if liquid.IsSolid(i, j, k) {
						continue
					}
					nonSolid++
					if liquid.IsLiquid(i, j, k) {
						liqCells++
						cf := liquid.CellFillFraction(i, j, k)
						if cf < 0.25 {
							cf = 0.25
						}
						fillSum += cf
						px := float32((float32(i)+0.5)*hx) - halfX
						sv := liquid.SampleVelocity([3]float32{px, py, pz})
						vxSum += float32(sv[0] * cf)
						vySum += float32(sv[1] * cf)
						vzSum += float32(sv[2] * cf)
						velW += cf
					}
				}
			}
			if nonSolid > 0 && liqCells > 0 {
				anyLiquid = true
				cov := float32(liqCells) / float32(nonSolid)
				avgFill := fillSum / float32(liqCells)
				layerFill[j] = clamp32(float32(cov*avgFill), 0, 1)
				if velW > 0 {
					invW := 1 / velW
					layerVel[j] = Vec3{
						X: float32(vxSum * invW),
						Y: float32(vySum * invW),
						Z: float32(vzSum * invW),
					}
				} else {
					layerVel[j] = Vec3{}
				}
			} else {
				layerFill[j] = 0
				layerVel[j] = Vec3{}
			}
		}
		if !anyLiquid {
			continue
		}

		// Boost submerged interior layers below a full liquid surface layer to full coverage
		// so hydrostatic Archimedes buoyancy matches fluid depth cleanly.
		highestLiq := -1
		for j := sj1; j >= sj0; j-- {
			if layerFill[j] > 0 {
				highestLiq = j
				break
			}
		}
		for j := sj0; j < highestLiq; j++ {
			if layerFill[j] > 0.35 {
				layerFill[j] = 1
			}
		}

		sampleLayer := func(yDom float32) (float32, Vec3) {
			if yDom < -halfY || yDom > halfY {
				return 0, Vec3{}
			}
			gy := float32((yDom+halfY)*invHy) - 0.5
			if gy < float32(sj0) {
				if sj0 == 0 {
					return layerFill[0], layerVel[0]
				}
				return 0, Vec3{}
			}
			if gy > float32(sj1) {
				return 0, Vec3{}
			}
			jLo := clampInt(int(math.Floor(float64(gy))), sj0, sj1)
			jHi := min(jLo+1, sj1)
			t := clamp32(gy-float32(jLo), 0, 1)
			f := layerFill[jLo] + float32(t*(layerFill[jHi]-layerFill[jLo]))
			vLo, vHi := layerVel[jLo], layerVel[jHi]
			v := Vec3{
				X: vLo.X + float32(t*(vHi.X-vLo.X)),
				Y: vLo.Y + float32(t*(vHi.Y-vLo.Y)),
				Z: vLo.Z + float32(t*(vHi.Z-vLo.Z)),
			}
			return clamp32(f, 0, 1), v
		}

		// Deterministic S x S x S quadrature over the body's domain-local AABB.
		spanX := bMax.X - bMin.X
		spanY := bMax.Y - bMin.Y
		spanZ := bMax.Z - bMin.Z
		insideCount := 0
		var subSum float32
		var buoyX, buoyY, buoyZ float32
		var fvx, fvy, fvz float32
		for qz := range samples {
			pz := bMin.Z + float32(float32(float32(qz)+0.5)*invSamples*spanZ)
			for qy := range samples {
				py := bMin.Y + float32(float32(float32(qy)+0.5)*invSamples*spanY)
				for qx := range samples {
					px := bMin.X + float32(float32(float32(qx)+0.5)*invSamples*spanX)
					pt := Vec3{X: px, Y: py, Z: pz}
					if !shapeContainsPoint(domShape, pt) {
						continue
					}
					insideCount++
					if abs32(px) > halfX || abs32(py) > halfY || abs32(pz) > halfZ {
						continue
					}
					sf, lv := sampleLayer(py)
					if sf <= 0 {
						continue
					}
					subSum += sf
					buoyX += float32(px * sf)
					buoyY += float32(py * sf)
					buoyZ += float32(pz * sf)
					fvx += float32(lv.X * sf)
					fvy += float32(lv.Y * sf)
					fvz += float32(lv.Z * sf)
				}
			}
		}
		if insideCount == 0 {
			comDom := c.worldToDomainPoint(b.WorldCenterOfMass(), origin, invRot, hasRot)
			insideCount = 1
			if abs32(comDom.X) <= halfX && abs32(comDom.Y) <= halfY && abs32(comDom.Z) <= halfZ {
				sf, lv := sampleLayer(comDom.Y)
				if sf > 0 {
					subSum = sf
					buoyX, buoyY, buoyZ = float32(comDom.X*sf), float32(comDom.Y*sf), float32(comDom.Z*sf)
					fvx, fvy, fvz = float32(lv.X*sf), float32(lv.Y*sf), float32(lv.Z*sf)
				}
			}
		}
		if !(subSum > 0) {
			continue
		}

		subFrac := clamp32(subSum/float32(insideCount), 0, 1)
		invSub := 1 / subSum
		buoyCenterDom := Vec3{
			X: float32(buoyX * invSub),
			Y: float32(buoyY * invSub),
			Z: float32(buoyZ * invSub),
		}
		fluidVelDom := Vec3{
			X: float32(fvx * invSub),
			Y: float32(fvy * invSub),
			Z: float32(fvz * invSub),
		}
		buoyCenterWorld := c.domainToWorldPoint(buoyCenterDom, origin, rot, hasRot)
		fluidVelWorld := c.domainToWorldVec(fluidVelDom, rot, hasRot)

		// Archimedes buoyancy opposing effective gravity.
		gWorld := c.world.Gravity
		if gWorld == (Vec3{}) {
			gWorld = c.domainToWorldVec(Vec3{X: lcfg.Gravity[0], Y: lcfg.Gravity[1], Z: lcfg.Gravity[2]}, rot, hasRot)
		}
		gWorld = gWorld.Scale(b.EffectiveGravityScale())
		displacedVol := float32(float64(subFrac) * bodyVol)
		buoyScale := -float32(fluidDensity * displacedVol)
		buoyForce := gWorld.Scale(buoyScale)
		maxForce := float32(b.Mass * maxAccel)
		if bfLen := buoyForce.Len(); bfLen > maxForce && bfLen > 0 {
			buoyForce = buoyForce.Scale(maxForce / bfLen)
		}
		buoyImpulse := buoyForce.Scale(dt)
		if isFiniteVec(buoyImpulse) && isFiniteVec(buoyCenterWorld) {
			b.ApplyImpulseAtPoint(buoyImpulse, buoyCenterWorld)
		}

		// Implicitly damped linear drag + fluid current push (unconditionally stable).
		bodyDensity := float32(float64(b.Mass) / bodyVol)
		if !(bodyDensity > 1) || !isFinite32(bodyDensity) {
			bodyDensity = 1
		}
		densityRatio := clamp32(fluidDensity/bodyDensity, 0.1, 10.0)
		if linDrag > 0 {
			vRel := fluidVelWorld.Sub(b.Vel)
			relSpeed := vRel.Len()
			kLin := float32(float32(subFrac*linDrag) * densityRatio)
			if pressScale > 0 {
				kLin = float32(kLin * (1 + float32(float32(0.5*relSpeed)*pressScale)))
			}
			kDt := float32(kLin * dt)
			alpha := dragAlpha(kDt, 0.95)
			dv := vRel.Scale(alpha)
			maxDv := float32(maxAccel * dt)
			if !isFinite32(maxDv) {
				maxDv = math.MaxFloat32
			}
			if dvLen := dv.Len(); dvLen > maxDv && dvLen > 0 {
				dv = dv.Scale(maxDv / dvLen)
			}
			dragImpulse := dv.Scale(b.Mass)
			if isFiniteVec(dragImpulse) {
				b.ApplyImpulse(dragImpulse)
			}
		}

		// Implicit angular drag damping spin inside fluid.
		if angDrag > 0 && !b.allAngularLocked() {
			kAng := float32(float32(subFrac*angDrag) * densityRatio)
			kDt := float32(kAng * dt)
			alphaAng := dragAlpha(kDt, 0.95)
			if alphaAng > 0 && isFiniteVec(b.AngVel) {
				dw := maskAngularVec(b.AngVel.Scale(-alphaAng), b.effectiveDOFLocks())
				nextAng := b.AngVel.Add(dw)
				if isFiniteVec(nextAng) && dw != (Vec3{}) {
					b.AngVel = nextAng
				}
			}
		}
	}
}

// StepLiquid executes one deterministic two-way coupled fixed step between liquid and world:
// syncs rigid bodies into liquid as moving obstacles, steps liquid (with optional sources),
// applies integrated buoyancy/drag/current impulses back to dynamic bodies, and steps world
// by liquid's fixed step duration (1 / StepRate).
func (c *FluidBodyCoupler) StepLiquid(liquid *fluid3d.LiquidDomain, sources ...fluid3d.LiquidSource) error {
	if c == nil || c.world == nil || liquid == nil {
		return nil
	}
	if err := c.SyncLiquid(liquid); err != nil {
		return err
	}
	liquid.Step(sources...)
	dtSec := float32(1.0 / float64(liquid.Config().StepRate))
	c.ApplyLiquidForces(liquid, dtSec)
	stepDur := time.Duration(math.Round(float64(time.Second) / float64(liquid.Config().StepRate)))
	if stepDur <= 0 {
		stepDur = time.Second / 24
	}
	c.world.Step(stepDur)
	return nil
}

// ApplySmokeForces applies aerodynamic fluid drag and flow push from a smoke/fire Domain onto
// overlapping dynamic bodies in world for step duration dt (seconds).
func (c *FluidBodyCoupler) ApplySmokeForces(smoke *fluid3d.Domain, dt float32) {
	if c == nil || c.world == nil || smoke == nil || !isFinite32(dt) || dt <= 0 {
		return
	}
	scfg := smoke.Config()
	nx, ny, nz := smoke.Dims()
	if nx <= 0 || ny <= 0 || nz <= 0 {
		return
	}
	hx := scfg.Size[0] / float32(nx)
	hy := scfg.Size[1] / float32(ny)
	hz := scfg.Size[2] / float32(nz)
	halfX := float32(scfg.Size[0] * 0.5)
	halfY := float32(scfg.Size[1] * 0.5)
	halfZ := float32(scfg.Size[2] * 0.5)

	origin, rot, invRot, hasRot := c.domainTransform()
	domBox := Box{HalfExtents: Vec3{X: halfX, Y: halfY, Z: halfZ}}
	gasDensity := c.cfg.effectiveFluidDensity(false)
	linDrag := c.cfg.effectiveLinearDrag()
	angDrag := c.cfg.effectiveAngularDrag()
	pressScale := c.cfg.effectivePressureScale()
	maxAccel := c.cfg.effectiveMaxAccel()

	for _, b := range c.world.Bodies() {
		if b == nil || b.Static || b.Kinematic || b.IsTrigger || b.InvMass <= 0 || !isFinite32(b.Mass) || b.Mass <= 0 || !isFiniteVec(b.Pos) {
			continue
		}
		if !c.bodyMatchesLayer(b) {
			continue
		}
		domShape := c.bodyDomainShape(b, origin, invRot, hasRot)
		bounds := domShape.Bounds()
		if !aabbOverlap(bounds, domBox) {
			continue
		}
		comDom := c.worldToDomainPoint(b.WorldCenterOfMass(), origin, invRot, hasRot)
		// Sample surrounding non-solid fluid shell around body AABB for flow velocity.
		bMin, bMax := bounds.Min(), bounds.Max()
		offsets := [6]Vec3{
			{X: bMin.X - hx, Y: comDom.Y, Z: comDom.Z},
			{X: bMax.X + hx, Y: comDom.Y, Z: comDom.Z},
			{X: comDom.X, Y: bMin.Y - hy, Z: comDom.Z},
			{X: comDom.X, Y: bMax.Y + hy, Z: comDom.Z},
			{X: comDom.X, Y: comDom.Y, Z: bMin.Z - hz},
			{X: comDom.X, Y: comDom.Y, Z: bMax.Z + hz},
		}
		var vxSum, vySum, vzSum float32
		count := 0
		for _, pt := range offsets {
			if abs32(pt.X) > halfX || abs32(pt.Y) > halfY || abs32(pt.Z) > halfZ {
				continue
			}
			sv := smoke.SampleVelocity([3]float32{pt.X, pt.Y, pt.Z})
			vxSum += sv[0]
			vySum += sv[1]
			vzSum += sv[2]
			count++
		}
		if count == 0 {
			continue
		}
		invC := 1 / float32(count)
		gasVelDom := Vec3{X: float32(vxSum * invC), Y: float32(vySum * invC), Z: float32(vzSum * invC)}
		gasVelWorld := c.domainToWorldVec(gasVelDom, rot, hasRot)
		vRel := gasVelWorld.Sub(b.Vel)
		relSpeed := vRel.Len()
		if relSpeed <= 1e-5 {
			continue
		}
		bodyVol := shapeVolume3D(domShape)
		if !(bodyVol > 0) {
			he := bounds.HalfExtents
			bodyVol = 8.0 * float64(he.X) * float64(he.Y) * float64(he.Z)
		}
		if !(bodyVol > 0) {
			continue
		}
		bodyDensity := float32(float64(b.Mass) / bodyVol)
		if !(bodyDensity > 1) || !isFinite32(bodyDensity) {
			bodyDensity = 1
		}
		ratio := clamp32(gasDensity/bodyDensity, 1e-3, 10.0)
		if linDrag > 0 {
			kLin := float32(linDrag * ratio)
			if pressScale > 0 {
				kLin = float32(kLin * (1 + float32(float32(0.5*relSpeed)*pressScale)))
			}
			kDt := float32(kLin * dt)
			alpha := dragAlpha(kDt, 0.9)
			dv := vRel.Scale(alpha)
			maxDv := float32(maxAccel * dt)
			if !isFinite32(maxDv) {
				maxDv = math.MaxFloat32
			}
			if dvLen := dv.Len(); dvLen > maxDv && dvLen > 0 {
				dv = dv.Scale(maxDv / dvLen)
			}
			imp := dv.Scale(b.Mass)
			if isFiniteVec(imp) {
				b.ApplyImpulse(imp)
			}
		}
		if angDrag > 0 && !b.allAngularLocked() {
			kDt := float32(float32(angDrag*ratio) * dt)
			alphaAng := dragAlpha(kDt, 0.9)
			if alphaAng > 0 && isFiniteVec(b.AngVel) {
				dw := maskAngularVec(b.AngVel.Scale(-alphaAng), b.effectiveDOFLocks())
				nextAng := b.AngVel.Add(dw)
				if isFiniteVec(nextAng) && dw != (Vec3{}) {
					b.AngVel = nextAng
				}
			}
		}
	}
}

// dragAlpha computes kDt / (1 + kDt) clamped to [0, maxAlpha], saturating smoothly to maxAlpha
// if kDt overflows to +Inf rather than producing Inf/Inf = NaN.
func dragAlpha(kDt, maxAlpha float32) float32 {
	if math.IsNaN(float64(kDt)) || kDt <= 0 {
		return 0
	}
	if !isFinite32(kDt) || kDt >= 1e6 {
		return maxAlpha
	}
	return clamp32(kDt/(1+kDt), 0, maxAlpha)
}

// StepSmoke executes one deterministic two-way coupled fixed step between smoke and world.
func (c *FluidBodyCoupler) StepSmoke(smoke *fluid3d.Domain, sources ...fluid3d.Source) error {
	if c == nil || c.world == nil || smoke == nil {
		return nil
	}
	if err := c.SyncSmoke(smoke); err != nil {
		return err
	}
	smoke.Step(sources...)
	dtSec := float32(1.0 / float64(smoke.Config().StepRate))
	c.ApplySmokeForces(smoke, dtSec)
	stepDur := time.Duration(math.Round(float64(time.Second) / float64(smoke.Config().StepRate)))
	if stepDur <= 0 {
		stepDur = time.Second / 24
	}
	c.world.Step(stepDur)
	return nil
}
