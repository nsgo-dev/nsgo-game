package scenemodel

import (
	"errors"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// Emitter3D is a scene object's CPU-simulated 3D particle emitter. The Node's world transform is sampled before each step and before drawing: it moves the emitter origin and composes the node rotation with the file's `rotation`, so world-space particles keep their existing positions while new ones spawn from the new pose, and local-space particles follow the node.
type Emitter3D struct {
	Object         string
	Node           *scene3d.Node
	Emitter        *particles.Emitter3D
	Texture        *Texture
	Autostart      bool
	Running        bool
	OnFinished     string
	Finished       bool
	OnFinishedFunc func()

	started  bool
	position math3d.Vec3
	rotation math3d.Quat
}

var errEmitterNotFound = errors.New("scenemodel: 3D particle emitter not found")

func (b *builder) particles3D(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	resolver, ok := b.models.(Particles3DResolver)
	if !ok {
		return &objectFieldError{field: "particles3d", path: []string{"file"}, err: fmt.Errorf("particles3d %q requires a ModelResolver that is also a Particles3DResolver", o.Particles3D.File)}
	}
	cfg, err := resolver.Particles3D(o.Particles3D.File)
	if err != nil {
		return &objectFieldError{field: "particles3d", path: []string{"file"}, err: err}
	}
	var tex *Texture
	hasGeom := o.Mesh != "" || o.Model != "" || o.GridMap != "" || o.Terrain != "" || o.CSG != nil
	if o.Material != "" && !hasGeom {
		mat, _, _, err := b.fileMaterial(o.Material)
		if err != nil {
			return &objectFieldError{field: "material", err: err}
		}
		tex = mat.BaseColorTexture
	} else {
		for _, dp := range cfg.DrawPasses {
			if dp.Kind == particles.DrawPass3DQuad && dp.Material != "" {
				mat, _, _, err := b.fileMaterial(dp.Material)
				if err != nil {
					return &objectFieldError{field: "particles3d", path: []string{"file"}, err: err}
				}
				tex = mat.BaseColorTexture
				break
			}
		}
	}
	initCfg := cfg
	initCfg.Prewarm = 0
	em := &Emitter3D{
		Object:     o.ID,
		Node:       n,
		Emitter:    particles.NewEmitter3D(initCfg),
		Texture:    tex,
		Autostart:  o.Particles3D.Autostart,
		Running:    o.Particles3D.Autostart,
		OnFinished: o.Particles3D.OnFinished,
		started:    o.Particles3D.Autostart,
		position:   cfg.Position,
		rotation:   cfg.Rotation,
	}
	em.Emitter.Prewarm = cfg.Prewarm
	em.applyTransform()
	if cfg.Prewarm > 0 && em.Autostart {
		em.Emitter.Seek(cfg.Prewarm, particles.DefaultPrewarmStep)
	}
	b.built.Emitters3D = append(b.built.Emitters3D, em)
	return nil
}

// StepParticles advances every running emitter by dt and ages stopped emitters without emitting.
func (b *Built) StepParticles(dt time.Duration) {
	if b == nil || dt <= 0 {
		return
	}
	write := 0
	for _, em := range b.Emitters3D {
		if em == nil || em.Emitter == nil {
			b.Emitters3D[write] = em
			write++
			continue
		}
		if em.Finished {
			b.Emitters3D[write] = em
			write++
			continue
		}
		em.applyTransform()
		if em.Running {
			em.Emitter.Step(dt)
		} else {
			if em.Emitter.Active() {
				em.Emitter.Advance(dt)
			}
			if em.started && !em.Emitter.Active() {
				em.Finished = true
				if em.OnFinishedFunc != nil {
					em.OnFinishedFunc()
				}
				if !em.Finished {
					b.Emitters3D[write] = em
					write++
					continue
				}
				switch em.OnFinished {
				case "hide", "disable":
					if em.Node != nil {
						em.Node.Visible = false
					}
				case "destroy":
					if em.Node != nil {
						em.Node.Visible = false
					}
					continue
				}
			}
		}
		b.Emitters3D[write] = em
		write++
	}
	clear(b.Emitters3D[write:])
	b.Emitters3D = b.Emitters3D[:write]
}

// SeekParticles resets every emitter, restores its run state to Autostart, and replays fixed steps up to t, so the same scene seeked to the same t and step always reaches the same pose. Emitters without autostart stay empty; call StartEmitter after the seek to resume them.
func (b *Built) SeekParticles(t, step time.Duration) {
	if b == nil || t < 0 || step <= 0 {
		return
	}
	for _, em := range b.Emitters3D {
		if em == nil || em.Emitter == nil {
			continue
		}
		em.Emitter.Reset()
		em.Running = em.Autostart
		em.started = em.Autostart
		em.Finished = false
		em.applyTransform()
	}
	for elapsed := time.Duration(0); elapsed < t; {
		dt := step
		if remaining := t - elapsed; remaining < dt {
			dt = remaining
		}
		b.StepParticles(dt)
		elapsed += dt
	}
}

// Emitter3D returns the 3D particle emitter attached to objectID, or nil when none exists.
func (b *Built) Emitter3D(objectID string) *Emitter3D {
	if b == nil {
		return nil
	}
	for _, em := range b.Emitters3D {
		if em != nil && em.Object == objectID {
			return em
		}
	}
	return nil
}

// StartEmitter starts the emitter attached to objectID. Starting a stopped emitter restarts its scheduled bursts, so they count from the start rather than from when the scene was built and a one-shot burst plays again. It returns an error when the object has no particles3d field.
func (b *Built) StartEmitter(objectID string) error {
	em := b.Emitter3D(objectID)
	if em == nil {
		return fmt.Errorf("%w: %q", errEmitterNotFound, objectID)
	}
	if !em.Running && em.Emitter != nil {
		em.Emitter.RestartBursts()
		if em.Emitter.Prewarm > 0 && !em.Emitter.Active() {
			em.applyTransform()
			em.Emitter.Seek(em.Emitter.Prewarm, particles.DefaultPrewarmStep)
		}
	}
	em.Running = true
	em.started = true
	em.Finished = false
	return nil
}

// StopEmitter stops new emission for objectID while allowing live particles to expire.
func (b *Built) StopEmitter(objectID string) error {
	em := b.Emitter3D(objectID)
	if em == nil {
		return fmt.Errorf("%w: %q", errEmitterNotFound, objectID)
	}
	em.Running = false
	return nil
}

// ClearEmitter clears all live particles, sub-emitters, and trails for objectID without changing its Running state.
func (b *Built) ClearEmitter(objectID string) error {
	em := b.Emitter3D(objectID)
	if em == nil {
		return fmt.Errorf("%w: %q", errEmitterNotFound, objectID)
	}
	if em.Emitter != nil {
		em.Emitter.Clear()
	}
	return nil
}

// StopAndClearEmitter stops emission and immediately clears all live particles, sub-emitters, and trails for objectID.
func (b *Built) StopAndClearEmitter(objectID string) error {
	em := b.Emitter3D(objectID)
	if em == nil {
		return fmt.Errorf("%w: %q", errEmitterNotFound, objectID)
	}
	em.Running = false
	em.Finished = true
	if em.Emitter != nil {
		em.Emitter.Clear()
	}
	return nil
}

func (em *Emitter3D) applyTransform() {
	if em == nil || em.Node == nil || em.Emitter == nil {
		return
	}
	world := em.Node.WorldTransform()
	local := em.position
	local.X *= world.Scale.X
	local.Y *= world.Scale.Y
	local.Z *= world.Scale.Z
	em.Emitter.Position = world.Pos.Add(world.Rot.RotateVec3(local))
	// Direction and Up stay in the file's emitter frame: Emitter3D applies Rotation to spawn offsets and velocities in world space and to live particles in local space, so the node rotation belongs in Rotation alone. A zero file rotation means identity, which Mul would otherwise turn into a zero quaternion.
	rot := em.rotation
	if rot == (math3d.Quat{}) {
		rot = math3d.QuatIdentity()
	}
	em.Emitter.Rotation = world.Rot.Mul(rot)
}
