package resource

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
)

// PhysicsMaterial holds the surface properties of rigid bodies: friction, bounce and damping. A field left out keeps the body's own value when applied. StaticFriction, FrictionCombine and RestitutionCombine apply to 3D bodies only; 2D bodies keep one friction coefficient combined by geometric mean.
type PhysicsMaterial struct {
	Header `yaml:",inline"`
	// Name is an optional human-readable name.
	Name string `yaml:"name,omitempty"`
	// Friction is the Coulomb friction coefficient; it must be finite and non-negative.
	Friction *float32 `yaml:"friction,omitempty"`
	// Restitution is the bounce from 0, which stops dead, to 1, which bounces back fully.
	Restitution *float32 `yaml:"restitution,omitempty"`
	// LinearDamping and AngularDamping slow movement and spin each second; they must be finite and non-negative.
	LinearDamping  *float32 `yaml:"linearDamping,omitempty"`
	AngularDamping *float32 `yaml:"angularDamping,omitempty"`
	// StaticFriction is the friction coefficient that keeps a resting 3D contact from starting to slide; it must be finite and non-negative, and a value below Friction acts as Friction.
	StaticFriction *float32 `yaml:"staticFriction,omitempty"`
	// FrictionCombine and RestitutionCombine choose how this surface's coefficients meet another's at a 3D contact: average, min, max or multiply. Left out, friction takes the geometric mean and restitution the larger value; when the two surfaces ask for different modes, max wins over multiply, multiply over min and min over average.
	FrictionCombine    string `yaml:"frictionCombine,omitempty" schema:"enum=average|min|max|multiply"`
	RestitutionCombine string `yaml:"restitutionCombine,omitempty" schema:"enum=average|min|max|multiply"`
}

// Kind returns KindPhysicsMaterial.
func (p *PhysicsMaterial) Kind() Kind { return KindPhysicsMaterial }

// Validate checks the header and the ranges.
func (p *PhysicsMaterial) Validate() error {
	if p == nil {
		return loaderr.Errorf("", "pass a non-nil *resource.PhysicsMaterial to Validate", "resource: nil physics material")
	}
	if err := p.Header.validate(KindPhysicsMaterial); err != nil {
		return err
	}
	if p.Friction != nil {
		if err := checkNonNegative("friction", "physics material friction", *p.Friction); err != nil {
			return err
		}
	}
	if p.Restitution != nil {
		if err := checkUnit("restitution", "physics material restitution", *p.Restitution); err != nil {
			return err
		}
	}
	if p.LinearDamping != nil {
		if err := checkNonNegative("linearDamping", "physics material linearDamping", *p.LinearDamping); err != nil {
			return err
		}
	}
	if p.AngularDamping != nil {
		if err := checkNonNegative("angularDamping", "physics material angularDamping", *p.AngularDamping); err != nil {
			return err
		}
	}
	if p.StaticFriction != nil {
		if err := checkNonNegative("staticFriction", "physics material staticFriction", *p.StaticFriction); err != nil {
			return err
		}
	}
	if err := checkCombineMode("frictionCombine", p.FrictionCombine); err != nil {
		return err
	}
	return checkCombineMode("restitutionCombine", p.RestitutionCombine)
}

func checkCombineMode(field, v string) error {
	if _, ok := physics3d.ParseCombineMode(v); !ok {
		return loaderr.Errorf(field, fmt.Sprintf("set %s to average, min, max or multiply, or leave it out", field), "resource: physics material %s %q is not a combine mode", field, v)
	}
	return nil
}

// ApplyTo sets the fields the material holds on body, leaving the others as they are.
func (p *PhysicsMaterial) ApplyTo(body *physics.RigidBody) {
	if p == nil || body == nil {
		return
	}
	if p.Friction != nil {
		body.Friction = *p.Friction
	}
	if p.Restitution != nil {
		body.Restitution = *p.Restitution
	}
	if p.LinearDamping != nil {
		body.LinearDamping = *p.LinearDamping
	}
	if p.AngularDamping != nil {
		body.AngularDamping = *p.AngularDamping
	}
}

// ApplyTo3D sets the fields the material holds on a 3D physics body, leaving the others as they are. A combine mode left out leaves the body's mode unchanged too.
func (p *PhysicsMaterial) ApplyTo3D(body *physics3d.Body) {
	if p == nil || body == nil {
		return
	}
	if p.Friction != nil {
		body.Friction = *p.Friction
	}
	if p.Restitution != nil {
		body.Restitution = *p.Restitution
	}
	if p.LinearDamping != nil {
		body.LinearDamping = *p.LinearDamping
	}
	if p.AngularDamping != nil {
		body.AngularDamping = *p.AngularDamping
	}
	if p.StaticFriction != nil {
		body.StaticFriction = *p.StaticFriction
	}
	if m, ok := physics3d.ParseCombineMode(p.FrictionCombine); ok && p.FrictionCombine != "" {
		body.FrictionCombine = m
	}
	if m, ok := physics3d.ParseCombineMode(p.RestitutionCombine); ok && p.RestitutionCombine != "" {
		body.RestitutionCombine = m
	}
}
