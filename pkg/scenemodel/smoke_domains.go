package scenemodel

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/fluid3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// smokeCheckpointInterval is how often SmokeDomain snapshots its fluid grids during forward stepping,
// allowing backward SeekTime calls to restore the nearest checkpoint instead of always restarting from step 0.
const smokeCheckpointInterval = 12

type smokeCheckpoint struct {
	step int
	snap fluid3d.Snapshot
}

// SmokeDomain is a deterministic fixed-step 3D smoke and fire simulation domain built from a scene
// object (sceneformat.ObjectDoc.SmokeDomain), attached to its scene3d.Node and linked to its source nodes.
type SmokeDomain struct {
	// Node is the scene3d node placing, orienting, and sizing the smoke domain.
	Node *scene3d.Node
	// Object is the ID of the scene object declaring smokeDomain.
	Object string
	// Doc is a copy of the source smokeDomain definition.
	Doc sceneformat.SmokeDomainDoc
	// Sources holds the resolved scene3d.Node for each Doc.Sources entry (nil if unresolved).
	Sources []*scene3d.Node

	sim         *fluid3d.Domain
	checkpoints []smokeCheckpoint
	revision    uint64

	colorRGB [3]float32
	fire     *render3d.FogVolumeFire

	lightTrans   []float32
	lastLightDir [3]float32
	lastLightExt float32
	lastLightRev uint64
	hasLight     bool

	sourceBuf      []fluid3d.Source
	coupler        *physics3d.FluidBodyCoupler
	extraObstacles []fluid3d.Obstacle
	obstacleBuf    []fluid3d.Obstacle
}

func newSmokeDomain(o *sceneformat.ObjectDoc, n *scene3d.Node, objects map[string]*scene3d.Node) (*SmokeDomain, error) {
	doc := *o.SmokeDomain.Clone()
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
	boundary := fluid3d.BoundaryOpen
	if doc.EffectiveBoundary() == sceneformat.SmokeBoundaryClosed {
		boundary = fluid3d.BoundaryClosed
	}
	cfg := fluid3d.Config{
		Resolution:         doc.EffectiveResolution(),
		Size:               [3]float32{sx, sy, sz},
		StepRate:           doc.EffectiveStepRate(),
		Substeps:           doc.EffectiveSubsteps(),
		Seed:               doc.Seed,
		Boundary:           boundary,
		Buoyancy:           doc.Buoyancy,
		HeatBuoyancy:       doc.HeatBuoyancy,
		Vorticity:          doc.Vorticity,
		Dissipation:        doc.Dissipation,
		Cooling:            doc.Cooling,
		PressureIterations: doc.EffectivePressureIterations(),
	}
	if f := doc.Fire; f != nil {
		// Combustion follows the fire block even when its emission intensity is 0, so an unlit fire still burns fuel into smoke and heat.
		cfg.ReactionSpeed = f.ReactionSpeed
		cfg.FlameSmoke = f.FlameSmoke
		cfg.FlameHeat = f.FlameHeat
		cfg.Ignition = f.Ignition
	}
	sim, err := fluid3d.NewDomain(cfg)
	if err != nil {
		return nil, fmt.Errorf("smokeDomain: %w", err)
	}

	col := parseCSSLinearRGB(doc.EffectiveColor())
	var fire *render3d.FogVolumeFire
	if doc.Fire != nil && doc.Fire.EffectiveIntensity() > 0 {
		rampStrs := doc.Fire.EffectiveEmissionRamp()
		ramp := make([][3]float32, len(rampStrs))
		for i, s := range rampStrs {
			c := parseCSSLinearRGB(s)
			ramp[i] = [3]float32{c.X, c.Y, c.Z}
		}
		fire = &render3d.FogVolumeFire{
			Ignition:     doc.Fire.Ignition,
			Intensity:    doc.Fire.EffectiveIntensity(),
			EmissionRamp: ramp,
		}
	}

	// Build and BuildObject create every object's node before building any object, so objects already holds sources listed after the domain.
	srcs := make([]*scene3d.Node, len(doc.Sources))
	for i, s := range doc.Sources {
		if objects != nil {
			srcs[i] = objects[s.Object]
		}
	}

	return &SmokeDomain{
		Node:     n,
		Object:   o.ID,
		Doc:      doc,
		Sources:  srcs,
		sim:      sim,
		colorRGB: [3]float32{col.X, col.Y, col.Z},
		fire:     fire,
	}, nil
}

// Sim returns the underlying deterministic fluid3d.Domain holding the live density, temperature, and velocity grids.
func (d *SmokeDomain) Sim() *fluid3d.Domain {
	if d == nil {
		return nil
	}
	return d.sim
}

// StepCount returns how many fixed simulation steps d has advanced.
func (d *SmokeDomain) StepCount() int {
	if d == nil || d.sim == nil {
		return 0
	}
	return d.sim.StepCount()
}

// Revision returns a monotonically increasing counter incremented whenever d's simulation grids change.
func (d *SmokeDomain) Revision() uint64 {
	if d == nil {
		return 0
	}
	return d.revision
}

// SetDynamicObstacles updates caller-supplied moving or static solid obstacles (in domain-local meters)
// on the underlying smoke/fire simulation domain, merged with any coupled physics3d bodies on every step.
func (d *SmokeDomain) SetDynamicObstacles(obstacles []fluid3d.Obstacle) error {
	if d == nil || d.sim == nil {
		return nil
	}
	d.extraObstacles = append(d.extraObstacles[:0], obstacles...)
	return d.syncObstacles()
}

func (d *SmokeDomain) syncObstacles() error {
	if d == nil || d.sim == nil {
		return nil
	}
	if d.coupler == nil && len(d.extraObstacles) == 0 {
		return d.sim.SetDynamicObstacles(nil)
	}
	d.obstacleBuf = d.obstacleBuf[:0]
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

// CouplePhysics attaches a deterministic two-way physics3d.FluidBodyCoupler aligned to d's node
// world transform so rigid bodies act as moving obstacles in smoke/fire and receive aerodynamic drag.
func (d *SmokeDomain) CouplePhysics(world *physics3d.World, cfg ...physics3d.FluidCouplingConfig) *physics3d.FluidBodyCoupler {
	if d == nil || world == nil {
		return nil
	}
	var c physics3d.FluidCouplingConfig
	if len(cfg) > 0 {
		c = cfg[0]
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
func (d *SmokeDomain) Coupler() *physics3d.FluidBodyCoupler {
	if d == nil {
		return nil
	}
	return d.coupler
}

// Reset clears the simulation back to time zero and discards cached checkpoints.
func (d *SmokeDomain) Reset() {
	if d == nil || d.sim == nil {
		return
	}
	d.sim.Reset()
	d.checkpoints = d.checkpoints[:0]
	d.revision++
}

// SeekTime advances or rewinds d to simulation time t at its fixed StepRate.
// Seeking backwards restores the nearest cached checkpoint <= target step (or resets to step 0)
// and replays forward so any seek yields grids byte-identical to playing straight to t.
// Hidden or disabled domains do not step.
func (d *SmokeDomain) SeekTime(t time.Duration) {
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
		// Restore the latest checkpoint at or before targetStep, or reset to step 0.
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
		}
		d.revision++
	}

	for d.sim.StepCount() < targetStep {
		stepTime := float32(d.sim.StepCount()) / stepRate
		if d.coupler != nil || len(d.extraObstacles) > 0 {
			_ = d.syncObstacles()
		}
		active := d.collectActiveSources(stepTime)
		d.sim.Step(active...)
		if d.coupler != nil {
			d.coupler.ApplySmokeForces(d.sim, float32(1.0/float64(stepRate)))
		}
		d.revision++
		step := d.sim.StepCount()
		if step%smokeCheckpointInterval == 0 {
			if len(d.checkpoints) == 0 || d.checkpoints[len(d.checkpoints)-1].step < step {
				d.checkpoints = append(d.checkpoints, smokeCheckpoint{
					step: step,
					snap: d.sim.Snapshot(),
				})
			}
		}
	}
}

func (d *SmokeDomain) collectActiveSources(stepTime float32) []fluid3d.Source {
	d.sourceBuf = d.sourceBuf[:0]
	if d.Node == nil || len(d.Doc.Sources) == 0 {
		return d.sourceBuf
	}
	domWorld := d.Node.WorldMatrix()
	for i := range d.Doc.Sources {
		srcDoc := &d.Doc.Sources[i]
		if stepTime < srcDoc.Start || (srcDoc.End > 0 && stepTime >= srcDoc.End) {
			continue
		}
		var srcNode *scene3d.Node
		if i < len(d.Sources) {
			srcNode = d.Sources[i]
		}
		if srcNode == nil || !srcNode.EffectiveVisible() || !srcNode.EffectiveEnabled() {
			continue
		}
		srcWorld := srcNode.WorldMatrix()
		invSrc, ok := srcWorld.Inverse()
		if !ok {
			continue
		}
		domToSrc := invSrc.Mul(domWorld)
		shape := fluid3d.SourceSphere
		if srcDoc.EffectiveShape() == sceneformat.SmokeSourceBox {
			shape = fluid3d.SourceBox
		}
		mode := fluid3d.EmitAdd
		if srcDoc.EffectiveMode() == sceneformat.SmokeEmitReplace {
			mode = fluid3d.EmitReplace
		}
		d.sourceBuf = append(d.sourceBuf, fluid3d.Source{
			Shape:          shape,
			Mode:           mode,
			DomainToSource: [16]float32(domToSrc),
			Rate:           srcDoc.Rate,
			Density:        srcDoc.Density,
			Temperature:    srcDoc.Temperature,
			Velocity:       srcDoc.Velocity,
			Fuel:           srcDoc.Fuel,
		})
	}
	return d.sourceBuf
}

func (d *SmokeDomain) localLightDir(world math3d.Mat4, lights render3d.LightRig) [3]float32 {
	if len(lights.Directional) == 0 {
		return [3]float32{}
	}
	dl := lights.Directional[0]
	if dl.Intensity <= 0 || dl.Direction.LenSq() <= 1e-12 {
		return [3]float32{}
	}
	invWorld, ok := world.Inverse()
	if !ok {
		return [3]float32{}
	}
	sx := math3d.Vec3{X: world[0], Y: world[1], Z: world[2]}.Len()
	sy := math3d.Vec3{X: world[4], Y: world[5], Z: world[6]}.Len()
	sz := math3d.Vec3{X: world[8], Y: world[9], Z: world[10]}.Len()
	if sx <= 0 || sy <= 0 || sz <= 0 {
		return [3]float32{}
	}
	toLightWorld := dl.Direction.Norm().Scale(-1)
	local := invWorld.TransformDir(toLightWorld)
	// Undo non-uniform world scale so local is in domain-local meters (matching fluid3d's invDx/invDy/invDz).
	local = math3d.Vec3{X: local.X * sx, Y: local.Y * sy, Z: local.Z * sz}
	if local.LenSq() <= 1e-12 {
		return [3]float32{}
	}
	local = local.Norm()
	return [3]float32{local.X, local.Y, local.Z}
}

func (d *SmokeDomain) densityGrid(localToLight [3]float32, extinction float32) (*render3d.FogVolumeDensityGrid, bool) {
	nx, ny, nz := d.sim.Dims()
	changed := !d.hasLight || d.lastLightRev != d.revision || d.lastLightDir != localToLight || d.lastLightExt != extinction
	if changed {
		d.lightTrans = d.sim.ComputeLightTransmittance(d.lightTrans, localToLight, extinction)
		d.lastLightDir = localToLight
		d.lastLightExt = extinction
		d.lastLightRev = d.revision
		d.hasLight = true
	}
	return &render3d.FogVolumeDensityGrid{
		NX:                 nx,
		NY:                 ny,
		NZ:                 nz,
		Density:            d.sim.Density(),
		Temperature:        d.sim.Temperature(),
		LightTransmittance: d.lightTrans,
	}, changed
}

// RuntimeVolume evaluates d at its current world transform and simulation state as a density-textured render3d.FogVolume.
// tex3D may be nil for CPU-only EvaluateRay calls.
func (d *SmokeDomain) RuntimeVolume(tex3D *gpu.Texture, lights render3d.LightRig) (render3d.FogVolume, bool) {
	v, ok := d.MediumVolume()
	if !ok {
		return render3d.FogVolume{}, false
	}
	v.DensityVolume.Texture = tex3D
	v.DensityVolume.Grid, _ = d.densityGrid(d.localLightDir(v.Transform, lights), v.Density)
	if err := v.Validate(); err != nil {
		return render3d.FogVolume{}, false
	}
	return v, true
}

// MediumVolume evaluates d as [SmokeDomain.RuntimeVolume] does, but without the light transmittance through the smoke, for renderers that trace light through the volume themselves. It changes nothing in d; the volume's grid aliases the simulation's and is valid until d steps.
func (d *SmokeDomain) MediumVolume() (render3d.FogVolume, bool) {
	if d == nil || d.Node == nil || d.sim == nil || !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() {
		return render3d.FogVolume{}, false
	}
	density := d.Doc.EffectiveDensity()
	if density <= 0 && d.fire == nil {
		return render3d.FogVolume{}, false
	}
	world := d.Node.WorldMatrix()
	if _, ok := world.Inverse(); !ok {
		return render3d.FogVolume{}, false
	}
	nx, ny, nz := d.sim.Dims()
	v := render3d.FogVolume{
		Shape:      render3d.FogBox,
		Transform:  world,
		Density:    density,
		Color:      d.colorRGB,
		Anisotropy: d.Doc.Anisotropy,
		DensityVolume: &render3d.FogVolumeDensity{
			Grid: &render3d.FogVolumeDensityGrid{NX: nx, NY: ny, NZ: nz, Density: d.sim.Density(), Temperature: d.sim.Temperature()},
			Fire: d.fire,
		},
	}
	if err := v.Validate(); err != nil {
		return render3d.FogVolume{}, false
	}
	return v, true
}

// Time returns the timeline time last set by SeekTime (0 before any SeekTime call).
func (b *Built) Time() time.Duration {
	if b == nil {
		return 0
	}
	return b.seekTime
}

// SeekTime seeks every smoke domain in b to simulation time t, sets every sprite3d's animation time (Sprite3D.Time) to t, seeks auto-playing glTF default animations to t, and sets the time that a Renderer created with b gives custom shader materials as frame.time, from its next Prepare.
// Callers rendering a timeline (for example after cutscene.TimelinePlayer.Seek) call SeekTime with the timeline time, and a game calls it once a frame with its play time.
func (b *Built) SeekTime(t time.Duration) {
	if b == nil {
		return
	}
	b.seekTime = t
	b.seekSprites3D(t)
	b.seekGLTFAnimations(t)
	for _, sd := range b.SmokeDomains {
		sd.SeekTime(t)
	}
}
