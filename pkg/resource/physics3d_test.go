package resource_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestPhysicsMaterialApplyTo3D(t *testing.T) {
	pm, err := resource.ParseAs[*resource.PhysicsMaterial](readTestdata(t, "ice.physics.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	body := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{}, 1)
	body.AngularDamping = 0.3
	pm.ApplyTo3D(&body)
	if body.Friction != 0.02 || body.Restitution != 0.1 || body.LinearDamping != 0.05 || body.AngularDamping != 0.3 {
		t.Fatalf("ApplyTo3D body = friction %v restitution %v linear %v angular %v",
			body.Friction, body.Restitution, body.LinearDamping, body.AngularDamping)
	}
	// Nil safety.
	var nilPM *resource.PhysicsMaterial
	nilPM.ApplyTo3D(&body)
	pm.ApplyTo3D(nil)

	// Library.PhysicsMaterial resolves shared .physics.yaml resources.
	lib := resource.NewLibrary(libraryFS())
	loaded, err := lib.PhysicsMaterial("res/ice.physics.yaml")
	if err != nil {
		t.Fatalf("Library.PhysicsMaterial: %v", err)
	}
	if loaded.Friction == nil || *loaded.Friction != 0.02 {
		t.Fatalf("loaded ice friction = %v, want 0.02", loaded.Friction)
	}
}

func TestPhysicsMaterialStaticFrictionAndCombineModes(t *testing.T) {
	pm, err := resource.ParseAs[*resource.PhysicsMaterial]([]byte(`type: physicsMaterial
version: 1
name: Rubber
friction: 0.8
staticFriction: 1.1
frictionCombine: max
restitutionCombine: min
`))
	if err != nil {
		t.Fatal(err)
	}
	body := physics3d.NewDynamicBody(physics3d.SphereShape(physics3d.Sphere{Radius: 0.5}), physics3d.Vec3{}, 1)
	pm.ApplyTo3D(&body)
	if body.StaticFriction != 1.1 || body.FrictionCombine != physics3d.CombineMax || body.RestitutionCombine != physics3d.CombineMin {
		t.Fatalf("ApplyTo3D body = static %v friction combine %v restitution combine %v", body.StaticFriction, body.FrictionCombine, body.RestitutionCombine)
	}

	// A material without combine modes leaves the body's own.
	plain, err := resource.ParseAs[*resource.PhysicsMaterial]([]byte("type: physicsMaterial\nversion: 1\nfriction: 0.4\n"))
	if err != nil {
		t.Fatal(err)
	}
	plain.ApplyTo3D(&body)
	if body.FrictionCombine != physics3d.CombineMax || body.StaticFriction != 1.1 {
		t.Fatalf("material without combine modes changed the body: combine %v static %v", body.FrictionCombine, body.StaticFriction)
	}

	clone := resource.Clone(pm)
	*clone.StaticFriction = 2
	if *pm.StaticFriction != 1.1 {
		t.Fatal("Clone shares StaticFriction with the original")
	}

	for _, bad := range []string{
		"type: physicsMaterial\nversion: 1\nfrictionCombine: geometric\n",
		"type: physicsMaterial\nversion: 1\nrestitutionCombine: Max\n",
		"type: physicsMaterial\nversion: 1\nstaticFriction: -1\n",
	} {
		if _, err := resource.ParseAs[*resource.PhysicsMaterial]([]byte(bad)); err == nil {
			t.Errorf("ParseAs accepted %q", bad)
		}
	}
}
