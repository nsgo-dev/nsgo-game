package scenemodel

import (
	"errors"
	"fmt"
	"time"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/particles"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
)

// Emitter3D is a scene object's CPU-simulated 3D particle emitter.
// The Node transform is sampled before each step, so moving the object updates
// the emitter origin and orientation while world-space particles keep their
// existing positions.
type Emitter3D struct {
	Object    string
	Node      *scene3d.Node
	Emitter   *particles.Emitter3D
	Autostart bool
	Running   bool

	position  math3d.Vec3
	direction math3d.Vec3
	up        math3d.Vec3
	rotation  math3d.Quat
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
	if cfg.Seed == 0 {
		// A zero seed is valid in the file format but should still map to a
		// stable non-zero stream when a scene object owns the emitter.
		cfg.Seed = 1
	}
	em := &Emitter3D{
		Object:    o.ID,
		Node:      n,
		Emitter:   particles.NewEmitter3D(cfg),
		Autostart: o.Particles3D.Autostart,
		Running:   o.Particles3D.Autostart,
		position:  cfg.Position,
		direction: cfg.Direction,
		up:        cfg.Up,
		rotation:  cfg.Rotation,
	}
	b.built.Emitters3D = append(b.built.Emitters3D, em)
	return nil
}

// StepParticles advances every running emitter by dt and ages stopped emitters without emitting.
func (b *Built) StepParticles(dt time.Duration) {
	if b == nil || dt <= 0 {
		return
	}
	for _, em := range b.Emitters3D {
		if em == nil || em.Emitter == nil {
			continue
		}
		em.applyTransform()
		if em.Running {
			em.Emitter.Step(dt)
		} else {
			em.Emitter.Advance(dt)
		}
	}
}

// SeekParticles resets every emitter and replays fixed steps up to t. A stopped emitter remains empty unless it already has live particles from a prior run.
func (b *Built) SeekParticles(t, step time.Duration) {
	if b == nil || t < 0 || step <= 0 {
		return
	}
	for _, em := range b.Emitters3D {
		if em == nil || em.Emitter == nil {
			continue
		}
		em.Emitter.Reset()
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

// StartEmitter starts the emitter attached to objectID. It returns an error when the object has no particles3d field.
func (b *Built) StartEmitter(objectID string) error {
	em := b.emitter3D(objectID)
	if em == nil {
		return fmt.Errorf("%w: %q", errEmitterNotFound, objectID)
	}
	em.Running = true
	return nil
}

// StopEmitter stops new emission for objectID while allowing live particles to expire.
func (b *Built) StopEmitter(objectID string) error {
	em := b.emitter3D(objectID)
	if em == nil {
		return fmt.Errorf("%w: %q", errEmitterNotFound, objectID)
	}
	em.Running = false
	return nil
}

func (b *Built) emitter3D(objectID string) *Emitter3D {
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
	em.Emitter.Rotation = world.Rot.Mul(em.rotation)
	if em.Emitter.Space == particles.SpaceLocal {
		em.Emitter.Direction = em.direction
		em.Emitter.Up = em.up
	} else {
		em.Emitter.Direction = world.Rot.RotateVec3(em.direction)
		em.Emitter.Up = world.Rot.RotateVec3(em.up)
	}
}
