package scenemodel

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const liquidCheckpointInterval = 12

type liquidCheckpoint struct {
	step int
	snap fluid3d.LiquidSnapshot
}

// LiquidDomain is a deterministic fixed-step 3D FLIP/PIC liquid simulation domain built from
// a scene object (sceneformat.ObjectDoc.LiquidDomain), attached to its scene3d.Node and linked
// to its source and obstacle nodes, with optional two-way physics3d.World coupling.
type LiquidDomain struct {
	// Node is the scene3d node placing, orienting, and sizing the liquid domain.
	Node *scene3d.Node
	// Object is the ID of the scene object declaring liquidDomain.
	Object string
	// Doc is a copy of the source liquidDomain definition.
	Doc sceneformat.LiquidDomainDoc
	// Sources holds the resolved scene3d.Node for each Doc.Sources entry (nil if unresolved).
	Sources []*scene3d.Node
	// Obstacles holds the resolved scene3d.Node for each Doc.Obstacles entry (nil if unresolved).
	Obstacles []*scene3d.Node

	sim         *fluid3d.LiquidDomain
	checkpoints []liquidCheckpoint
	revision    uint64
	colorRGB    [3]float32

	coupler        *physics3d.FluidBodyCoupler
	extraObstacles []fluid3d.Obstacle
	obstacleBuf    []fluid3d.Obstacle
	sourceBuf      []fluid3d.LiquidSource
	prevObsPos     [][3]float32
	hasPrevObs     []bool
}

// BuildLiquidDomains constructs runtime *LiquidDomain instances for every object in b that
// declares ObjectDoc.LiquidDomain, in depth-first document order, linking source and obstacle
// nodes and seeding any LiquidSourceFill sources.
func BuildLiquidDomains(b *Built) ([]*LiquidDomain, error) {
	if b == nil {
		return nil, nil
	}
	var out []*LiquidDomain
	for _, id := range b.objectOrder {
		node := b.Objects[id]
		if node == nil {
			continue
		}
		doc, _ := node.UserData.(*sceneformat.ObjectDoc)
		if doc == nil || doc.LiquidDomain == nil {
			continue
		}
		ld, err := NewLiquidDomain(doc, node, b.Objects)
		if err != nil {
			return nil, fmt.Errorf("object %q: %w", id, err)
		}
		out = append(out, ld)
	}
	return out, nil
}

// NewLiquidDomain builds a runtime LiquidDomain from a single scene ObjectDoc and its scene3d.Node.
func NewLiquidDomain(o *sceneformat.ObjectDoc, n *scene3d.Node, objects map[string]*scene3d.Node) (*LiquidDomain, error) {
	if o == nil || o.LiquidDomain == nil || n == nil {
		return nil, fmt.Errorf("liquidDomain: object, liquidDomain doc, and node are required")
	}
	doc := *o.LiquidDomain.Clone()
	world := n.WorldMatrix()
	sx := math3d.Vec3{X: world[0], Y: world[1], Z: world[2]}.Len()
	sy := math3d.Vec3{X: world[4], Y: world[5], Z: world[6]}.Len()
	sz := math3d.Vec3{X: world[8], Y: world[9], Z: world[10]}.Len()
	if sx <= 0 {
		sx = 1
	}
	if sy <= 0 {
		sy = 1
	}
	if sz <= 0 {
		sz = 1
	}

	var bounds [6]fluid3d.Boundary
	if b := doc.Boundaries; b != nil {
		if b.MinX == sceneformat.LiquidBoundaryOpen {
			bounds[fluid3d.FaceMinX] = fluid3d.BoundaryOpen
		}
		if b.MaxX == sceneformat.LiquidBoundaryOpen {
			bounds[fluid3d.FaceMaxX] = fluid3d.BoundaryOpen
		}
		if b.MinY == sceneformat.LiquidBoundaryOpen {
			bounds[fluid3d.FaceMinY] = fluid3d.BoundaryOpen
		}
		if b.MaxY == sceneformat.LiquidBoundaryOpen {
			bounds[fluid3d.FaceMaxY] = fluid3d.BoundaryOpen
		}
		if b.MinZ == sceneformat.LiquidBoundaryOpen {
			bounds[fluid3d.FaceMinZ] = fluid3d.BoundaryOpen
		}
		if b.MaxZ == sceneformat.LiquidBoundaryOpen {
			bounds[fluid3d.FaceMaxZ] = fluid3d.BoundaryOpen
		}
	}

	var ww fluid3d.WhitewaterConfig
	if w := doc.Whitewater; w != nil && w.Enabled {
		ww = fluid3d.WhitewaterConfig{
			Enabled:        true,
			MaxParticles:   w.MaxParticles,
			EmitRate:       w.EmitRate,
			MinSpeed:       w.MinSpeed,
			MinVorticity:   w.MinVorticity,
			Lifetime:       w.Lifetime,
			FoamDrag:       w.FoamDrag,
			BubbleBuoyancy: w.BubbleBuoyancy,
		}
	}

	sim, err := fluid3d.NewLiquidDomain(fluid3d.LiquidConfig{
		Resolution:         doc.EffectiveResolution(),
		Size:               [3]float32{sx, sy, sz},
		StepRate:           doc.EffectiveStepRate(),
		Substeps:           doc.EffectiveSubsteps(),
		Seed:               doc.Seed,
		Gravity:            doc.EffectiveGravity(),
		Viscosity:          doc.Viscosity,
		SurfaceTension:     doc.SurfaceTension,
		Vorticity:          doc.Vorticity,
		PICBlend:           doc.EffectivePICBlend(),
		ParticlesPerAxis:   doc.EffectiveParticlesPerAxis(),
		PressureIterations: doc.EffectivePressureIterations(),
		MaxParticles:       doc.MaxParticles,
		Boundaries:         bounds,
		Whitewater:         ww,
	})
	if err != nil {
		return nil, fmt.Errorf("liquidDomain: %w", err)
	}

	srcs := make([]*scene3d.Node, len(doc.Sources))
	for i, s := range doc.Sources {
		if objects != nil {
			srcs[i] = objects[s.Object]
		}
	}
	obs := make([]*scene3d.Node, len(doc.Obstacles))
	for i, id := range doc.Obstacles {
		if objects != nil {
			obs[i] = objects[id]
		}
	}
	col := parseCSSLinearRGB(doc.EffectiveColor())

	ld := &LiquidDomain{
		Node:       n,
		Object:     o.ID,
		Doc:        doc,
		Sources:    srcs,
		Obstacles:  obs,
		sim:        sim,
		colorRGB:   [3]float32{col.X, col.Y, col.Z},
		prevObsPos: make([][3]float32, len(obs)),
		hasPrevObs: make([]bool, len(obs)),
	}
	if err := ld.syncObstacles(0); err != nil {
		return nil, fmt.Errorf("liquidDomain: %w", err)
	}
	ld.applyInitialFills()
	return ld, nil
}

// Sim returns the underlying deterministic fluid3d.LiquidDomain.
func (d *LiquidDomain) Sim() *fluid3d.LiquidDomain {
	if d == nil {
		return nil
	}
	return d.sim
}

// StepCount returns how many fixed simulation steps d has advanced.
func (d *LiquidDomain) StepCount() int {
	if d == nil || d.sim == nil {
		return 0
	}
	return d.sim.StepCount()
}

// Revision returns a monotonically increasing counter incremented whenever d's state changes.
func (d *LiquidDomain) Revision() uint64 {
	if d == nil {
		return 0
	}
	return d.revision
}

// ColorRGB returns the parsed linear RGB tint color of d.
func (d *LiquidDomain) ColorRGB() [3]float32 {
	if d == nil {
		return [3]float32{}
	}
	return d.colorRGB
}

// ParticleCount returns the number of active liquid particles.
func (d *LiquidDomain) ParticleCount() int {
	if d == nil || d.sim == nil {
		return 0
	}
	return d.sim.ParticleCount()
}

// Positions returns the live liquid particle positions in domain-local meters.
func (d *LiquidDomain) Positions() [][3]float32 {
	if d == nil || d.sim == nil {
		return nil
	}
	return d.sim.Positions()
}

// Velocities returns the live liquid particle velocities in domain-local meters per second.
func (d *LiquidDomain) Velocities() [][3]float32 {
	if d == nil || d.sim == nil {
		return nil
	}
	return d.sim.Velocities()
}

// Whitewater returns the live secondary foam, spray, and bubble particles.
func (d *LiquidDomain) Whitewater() []fluid3d.WhitewaterParticle {
	if d == nil || d.sim == nil {
		return nil
	}
	return d.sim.Whitewater()
}

// WhitewaterCount returns the number of active secondary whitewater particles.
func (d *LiquidDomain) WhitewaterCount() int {
	if d == nil || d.sim == nil {
		return 0
	}
	return d.sim.WhitewaterCount()
}

// SurfaceSDF writes the liquid surface signed-distance grid into dst and returns it.
func (d *LiquidDomain) SurfaceSDF(dst []float32, radius float32) []float32 {
	if d == nil || d.sim == nil {
		return dst[:0]
	}
	return d.sim.SurfaceSDF(dst, radius)
}

// SetDynamicObstacles sets additional caller-supplied dynamic obstacles (in domain-local meters)
// merged with any Doc.Obstacles nodes and coupled physics3d bodies on every step.
func (d *LiquidDomain) SetDynamicObstacles(obstacles []fluid3d.Obstacle) error {
	if d == nil || d.sim == nil {
		return nil
	}
	d.extraObstacles = append(d.extraObstacles[:0], obstacles...)
	return d.syncObstacles(0)
}

// CouplePhysics attaches a deterministic two-way physics3d.FluidBodyCoupler aligned to d's node
// world transform, defaulting FluidDensity to Doc.EffectiveFluidDensity(). Passing an optional
// FluidCouplingConfig overrides drag, layer mask, and quadrature settings.
func (d *LiquidDomain) CouplePhysics(world *physics3d.World, cfg ...physics3d.FluidCouplingConfig) *physics3d.FluidBodyCoupler {
	if d == nil || world == nil {
		return nil
	}
	var c physics3d.FluidCouplingConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	if c.FluidDensity == 0 {
		c.FluidDensity = d.Doc.EffectiveFluidDensity()
	}
	if d.Node != nil {
		wt := d.Node.WorldTransform()
		c.DomainOrigin = physics3d.Vec3{X: wt.Pos.X, Y: wt.Pos.Y, Z: wt.Pos.Z}
		c.DomainRot = normPhysicsQuat(wt.Rot)
	}
	d.coupler = physics3d.NewFluidBodyCoupler(world, c)
	return d.coupler
}

// Coupler returns the attached FluidBodyCoupler, or nil if CouplePhysics has not been called.
func (d *LiquidDomain) Coupler() *physics3d.FluidBodyCoupler {
	if d == nil {
		return nil
	}
	return d.coupler
}

// Reset clears the simulation back to time zero, discards cached checkpoints, and re-seeds any fill sources.
func (d *LiquidDomain) Reset() {
	if d == nil || d.sim == nil {
		return
	}
	d.sim.Reset()
	d.checkpoints = d.checkpoints[:0]
	for i := range d.hasPrevObs {
		d.hasPrevObs[i] = false
	}
	_ = d.syncObstacles(0)
	d.applyInitialFills()
	d.revision++
}

// Step advances d by one fixed step (1 / StepRate seconds), syncing scene obstacle nodes and
// any coupled physics3d.World bodies before stepping and applying hydrodynamic impulses back
// to the coupled world after stepping. Hidden or disabled domains do not step.
func (d *LiquidDomain) Step() error {
	if d == nil || d.sim == nil || d.Node == nil || !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() {
		return nil
	}
	stepRate := d.Doc.EffectiveStepRate()
	dtSec := float32(1.0 / float64(stepRate))
	if err := d.syncObstacles(dtSec); err != nil {
		return err
	}
	stepTime := float32(d.sim.StepCount()) / stepRate
	active := d.collectActiveInflows(stepTime)
	d.sim.Step(active...)
	if d.coupler != nil {
		d.coupler.ApplyLiquidForces(d.sim, dtSec)
	}
	d.revision++
	step := d.sim.StepCount()
	if step%liquidCheckpointInterval == 0 {
		if len(d.checkpoints) == 0 || d.checkpoints[len(d.checkpoints)-1].step < step {
			d.checkpoints = append(d.checkpoints, liquidCheckpoint{
				step: step,
				snap: d.sim.Snapshot(),
			})
		}
	}
	return nil
}

// SeekTime advances or rewinds d to simulation time t at its fixed StepRate, using cached
// checkpoints so backward seeks reproduce the exact state of playing straight to t.
func (d *LiquidDomain) SeekTime(t time.Duration) {
	if d == nil || d.sim == nil || d.Node == nil || !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() {
		return
	}
	if t < 0 {
		t = 0
	}
	stepRate := d.Doc.EffectiveStepRate()
	targetStep := int(math.Floor(t.Seconds()*float64(stepRate) + 1e-6))
	if targetStep < 0 {
		targetStep = 0
	}
	if targetStep > fluid3d.MaxSteps {
		targetStep = fluid3d.MaxSteps
	}
	cur := d.sim.StepCount()
	if targetStep == cur {
		return
	}
	if targetStep < cur {
		for i := range d.hasPrevObs {
			d.hasPrevObs[i] = false
		}
		restored := false
		for i := len(d.checkpoints) - 1; i >= 0; i-- {
			if d.checkpoints[i].step <= targetStep {
				if d.sim.Restore(d.checkpoints[i].snap) {
					d.checkpoints = d.checkpoints[:i+1]
					restored = true
					break
				}
			}
		}
		if !restored {
			d.sim.Reset()
			d.checkpoints = d.checkpoints[:0]
			_ = d.syncObstacles(0)
			d.applyInitialFills()
		}
		d.revision++
	}
	for d.sim.StepCount() < targetStep {
		_ = d.Step()
	}
}

func (d *LiquidDomain) syncObstacles(dtSec float32) error {
	d.obstacleBuf = d.obstacleBuf[:0]
	if d.Node != nil && len(d.Obstacles) > 0 {
		domWT := d.Node.WorldTransform()
		domRot := domWT.Rot
		if domRot.LenSq() <= 1e-12 {
			domRot = math3d.QuatIdentity()
		} else {
			domRot = domRot.Norm()
		}
		invDomRot := domRot.Conj()
		for i, obsNode := range d.Obstacles {
			if obsNode == nil || !obsNode.EffectiveVisible() || !obsNode.EffectiveEnabled() {
				continue
			}
			wt := obsNode.WorldTransform()
			rel := invDomRot.RotateVec3(wt.Pos.Sub(domWT.Pos))
			center := [3]float32{rel.X, rel.Y, rel.Z}
			hx := float32(math.Abs(float64(wt.Scale.X)) * 0.5)
			hy := float32(math.Abs(float64(wt.Scale.Y)) * 0.5)
			hz := float32(math.Abs(float64(wt.Scale.Z)) * 0.5)
			if hx <= 0 {
				hx = 0.5
			}
			if hy <= 0 {
				hy = 0.5
			}
			if hz <= 0 {
				hz = 0.5
			}
			var shape fluid3d.Obstacle
			obsRot := wt.Rot
			if obsRot.LenSq() <= 1e-12 {
				obsRot = math3d.QuatIdentity()
			} else {
				obsRot = obsRot.Norm()
			}
			relRot := invDomRot.Mul(obsRot).Norm()
			if math.Abs(float64(relRot.X)) > 1e-5 || math.Abs(float64(relRot.Y)) > 1e-5 || math.Abs(float64(relRot.Z)) > 1e-5 {
				shape = orientedBoxObstacle{
					center:      center,
					halfExtents: [3]float32{hx, hy, hz},
					invRot:      relRot.Conj(),
				}
			} else {
				shape = fluid3d.ObstacleBox{Center: center, HalfExtents: [3]float32{hx, hy, hz}}
			}
			var linVel [3]float32
			if dtSec > 0 && d.hasPrevObs[i] {
				invDt := 1 / dtSec
				linVel = [3]float32{
					float32((center[0] - d.prevObsPos[i][0]) * invDt),
					float32((center[1] - d.prevObsPos[i][1]) * invDt),
					float32((center[2] - d.prevObsPos[i][2]) * invDt),
				}
			}
			d.prevObsPos[i] = center
			d.hasPrevObs[i] = true
			if linVel != ([3]float32{}) {
				d.obstacleBuf = append(d.obstacleBuf, fluid3d.RigidObstacle{
					Shape:     shape,
					Pivot:     center,
					LinearVel: linVel,
				})
			} else {
				d.obstacleBuf = append(d.obstacleBuf, shape)
			}
		}
	}
	if d.coupler != nil {
		if d.Node != nil {
			wt := d.Node.WorldTransform()
			cfg := d.coupler.Config()
			cfg.DomainOrigin = physics3d.Vec3{X: wt.Pos.X, Y: wt.Pos.Y, Z: wt.Pos.Z}
			cfg.DomainRot = normPhysicsQuat(wt.Rot)
			d.coupler.SetConfig(cfg)
		}
		d.obstacleBuf = append(d.obstacleBuf, d.coupler.BuildObstacles(d.sim.Config().Size)...)
	}
	if len(d.extraObstacles) > 0 {
		d.obstacleBuf = append(d.obstacleBuf, d.extraObstacles...)
	}
	return d.sim.SetDynamicObstacles(d.obstacleBuf)
}

func (d *LiquidDomain) buildLiquidSource(srcDoc *sceneformat.LiquidSourceDoc, srcNode *scene3d.Node) (fluid3d.LiquidSource, bool) {
	if d.Node == nil || srcNode == nil || !srcNode.EffectiveVisible() || !srcNode.EffectiveEnabled() {
		return fluid3d.LiquidSource{}, false
	}
	domWT := d.Node.WorldTransform()
	domRot := domWT.Rot
	if domRot.LenSq() <= 1e-12 {
		domRot = math3d.QuatIdentity()
	} else {
		domRot = domRot.Norm()
	}
	invDomRot := domRot.Conj()
	srcWT := srcNode.WorldTransform()
	rel := invDomRot.RotateVec3(srcWT.Pos.Sub(domWT.Pos))
	hx := float32(math.Abs(float64(srcWT.Scale.X)) * 0.5)
	hy := float32(math.Abs(float64(srcWT.Scale.Y)) * 0.5)
	hz := float32(math.Abs(float64(srcWT.Scale.Z)) * 0.5)
	if hx <= 0 {
		hx = 0.5
	}
	if hy <= 0 {
		hy = 0.5
	}
	if hz <= 0 {
		hz = 0.5
	}
	shape := fluid3d.SourceSphere
	if srcDoc.EffectiveShape() == sceneformat.LiquidSourceBox {
		shape = fluid3d.SourceBox
	}
	return fluid3d.LiquidSource{
		Shape:       shape,
		Center:      [3]float32{rel.X, rel.Y, rel.Z},
		HalfExtents: [3]float32{hx, hy, hz},
		Velocity:    srcDoc.Velocity,
	}, true
}

func (d *LiquidDomain) applyInitialFills() {
	if d.Node == nil || d.sim == nil {
		return
	}
	for i := range d.Doc.Sources {
		srcDoc := &d.Doc.Sources[i]
		if srcDoc.EffectiveMode() != sceneformat.LiquidSourceFill {
			continue
		}
		if i >= len(d.Sources) {
			continue
		}
		if ls, ok := d.buildLiquidSource(srcDoc, d.Sources[i]); ok {
			_, _ = d.sim.Fill(ls)
		}
	}
}

func (d *LiquidDomain) collectActiveInflows(stepTime float32) []fluid3d.LiquidSource {
	d.sourceBuf = d.sourceBuf[:0]
	if d.Node == nil || len(d.Doc.Sources) == 0 {
		return d.sourceBuf
	}
	for i := range d.Doc.Sources {
		srcDoc := &d.Doc.Sources[i]
		if srcDoc.EffectiveMode() != sceneformat.LiquidSourceInflow {
			continue
		}
		if stepTime < srcDoc.Start || (srcDoc.End > 0 && stepTime >= srcDoc.End) {
			continue
		}
		if i >= len(d.Sources) {
			continue
		}
		if ls, ok := d.buildLiquidSource(srcDoc, d.Sources[i]); ok {
			d.sourceBuf = append(d.sourceBuf, ls)
		}
	}
	return d.sourceBuf
}

type orientedBoxObstacle struct {
	center      [3]float32
	halfExtents [3]float32
	invRot      math3d.Quat
}

func (o orientedBoxObstacle) SignedDistance(p [3]float32) float32 {
	rel := math3d.Vec3{
		X: p[0] - o.center[0],
		Y: p[1] - o.center[1],
		Z: p[2] - o.center[2],
	}
	local := o.invRot.RotateVec3(rel)
	qx := float32(math.Abs(float64(local.X))) - o.halfExtents[0]
	qy := float32(math.Abs(float64(local.Y))) - o.halfExtents[1]
	qz := float32(math.Abs(float64(local.Z))) - o.halfExtents[2]
	ox := max(qx, 0)
	oy := max(qy, 0)
	oz := max(qz, 0)
	out := float32(math.Sqrt(float64(ox)*float64(ox) + float64(oy)*float64(oy) + float64(oz)*float64(oz)))
	in := min(max(qx, max(qy, qz)), 0)
	return out + in
}
