package sceneformat_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestBody3DControlsAxisLocksSurfaceVelBulletAllowSleep(t *testing.T) {
	const raw = `version: 4
layers:
  - name: main
    objects:
      - id: conveyor
        y: -0.5
        components:
          body3d:
            version: 1
            kind: static
            friction: 0.9
            surfaceVelX: 3.5
            surfaceVelY: 0
            surfaceVelZ: 0
            surfaceAngVy: 0.25
          collider3d:
            version: 1
            shape: box
            width: 20
            height: 1
            depth: 20
      - id: crate
        y: 0.52
        posZ: 2.0
        components:
          body3d:
            version: 1
            kind: dynamic
            mass: 2.0
            friction: 0.9
            linearDamping: 0.0
            angularDamping: 0.0
            vx: 0.5
            vy: 0
            vz: 4.0
            angVx: 2.0
            angVy: 3.0
            angVz: 1.5
            bullet: true
            allowSleep: false
            lockLinearZ: true
            lockAngularX: true
            lockAngularY: true
          collider3d:
            version: 1
            shape: box
            width: 1
            height: 1
            depth: 1
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if err := sceneformat.Validate(doc); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if err := sceneformat.ValidateComponents(doc, sceneformat.PhysicsComponentRegistry()); err != nil {
		t.Fatalf("ValidateComponents: %v", err)
	}
	cloned := doc.Clone()
	if err := sceneformat.Validate(cloned); err != nil {
		t.Fatalf("Clone.Validate: %v", err)
	}
	if err := sceneformat.ValidateComponents(cloned, sceneformat.PhysicsComponentRegistry()); err != nil {
		t.Fatalf("Clone.ValidateComponents: %v", err)
	}

	// Verify both BuildPhysics (BuiltScene path) and BuildPhysics3D (Nodes3D path).
	built, err := sceneformat.Build(cloned, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}

	conveyor := ps.Bodies3D["conveyor"]
	crate := ps.Bodies3D["crate"]
	if conveyor == nil || crate == nil {
		t.Fatalf("missing bodies: conveyor=%v crate=%v", conveyor, crate)
	}
	if conveyor.SurfaceVel != (physics3d.Vec3{X: 3.5}) || conveyor.SurfaceAngularVel != (physics3d.Vec3{Y: 0.25}) {
		t.Fatalf("conveyor SurfaceVel/SurfaceAngularVel = (%+v, %+v), want ({3.5 0 0}, {0 0.25 0})", conveyor.SurfaceVel, conveyor.SurfaceAngularVel)
	}
	if !crate.Bullet {
		t.Fatal("expected crate.Bullet == true")
	}
	if crate.AllowSleep {
		t.Fatal("expected crate.AllowSleep == false")
	}
	wantDOFs := physics3d.LockLinearZ | physics3d.LockAngularX | physics3d.LockAngularY
	if crate.AllowedDOFs != wantDOFs {
		t.Fatalf("crate.AllowedDOFs = %v, want %v", crate.AllowedDOFs, wantDOFs)
	}
	if crate.Vel.Z != 0 || crate.Vel.X != 0.5 {
		t.Fatalf("crate initial Vel = %+v, want X=0.5 Z=0", crate.Vel)
	}
	if crate.AngVel.X != 0 || crate.AngVel.Y != 0 || crate.AngVel.Z != 1.5 {
		t.Fatalf("crate initial AngVel = %+v, want (0, 0, 1.5)", crate.AngVel)
	}

	const dt = time.Second / 60
	for range 60 {
		ps.Step(dt)
	}
	if !(math.Abs(float64(crate.Pos.Z-2.0)) <= 1e-4) {
		t.Fatalf("locked Z drifted to %v", crate.Pos.Z)
	}
	if !(crate.Pos.X >= 1.5) {
		t.Fatalf("conveyor did not move crate in +X: Pos=%+v Vel=%+v", crate.Pos, crate.Vel)
	}
	if crate.Sleeping {
		t.Fatal("allowSleep: false body fell asleep")
	}

	// Nodes3D path must wire the exact same fields.
	nodes, err := sceneformat.BuildNodes3D(cloned, scene3d.NewNode(""))
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	w3d, err := sceneformat.BuildPhysics3D(nodes, nil, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics3D: %v", err)
	}
	nCrate := w3d.Bodies["crate"]
	nBelt := w3d.Bodies["conveyor"]
	if nCrate == nil || nBelt == nil {
		t.Fatalf("BuildPhysics3D missing bodies: belt=%v crate=%v", nBelt, nCrate)
	}
	if !nCrate.Bullet || nCrate.AllowSleep || nCrate.AllowedDOFs != wantDOFs || nBelt.SurfaceVel != (physics3d.Vec3{X: 3.5}) {
		t.Fatalf("BuildPhysics3D mismatch: bullet=%v allowSleep=%v dofs=%v beltSV=%+v", nCrate.Bullet, nCrate.AllowSleep, nCrate.AllowedDOFs, nBelt.SurfaceVel)
	}
}

func TestBody3DControlsRejectInvalidTypesAndUnknownFields(t *testing.T) {
	for _, tc := range []struct {
		name string
		yaml string
	}{
		{
			name: "non-bool bullet",
			yaml: "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: a\n        components:\n          body3d:\n            bullet: yes_please\n",
		},
		{
			name: "non-bool lockLinearX",
			yaml: "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: a\n        components:\n          body3d:\n            lockLinearX: 1\n",
		},
		{
			name: "non-number surfaceVelX",
			yaml: "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: a\n        components:\n          body3d:\n            surfaceVelX: fast\n",
		},
		{
			name: "unknown field",
			yaml: "version: 4\nlayers:\n  - name: main\n    objects:\n      - id: a\n        components:\n          body3d:\n            lockLinearW: true\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(tc.yaml))
			if err != nil {
				return
			}
			if err := sceneformat.ValidateComponents(doc, sceneformat.PhysicsComponentRegistry()); err == nil {
				t.Fatalf("ValidateComponents succeeded for %s, want error", tc.name)
			}
		})
	}
}

func TestBody3DAllowSleepDefaultVsExplicitFalse(t *testing.T) {
	const raw = `version: 4
layers:
  - name: main
    objects:
      - id: floor
        y: -0.5
        components:
          body3d:
            version: 1
            kind: static
          collider3d:
            version: 1
            shape: box
            width: 20
            height: 1
            depth: 20
      - id: sleeper
        x: -2
        y: 0.5
        components:
          body3d:
            version: 1
            kind: dynamic
            mass: 1.0
          collider3d:
            version: 1
            shape: box
            width: 1
            height: 1
            depth: 1
      - id: insomniac
        x: 2
        y: 0.5
        components:
          body3d:
            version: 1
            kind: dynamic
            mass: 1.0
            allowSleep: false
          collider3d:
            version: 1
            shape: box
            width: 1
            height: 1
            depth: 1
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	sleeper := ps.Bodies3D["sleeper"]
	insomniac := ps.Bodies3D["insomniac"]
	if !sleeper.AllowSleep {
		t.Fatal("omitted allowSleep did not default to true")
	}
	if insomniac.AllowSleep {
		t.Fatal("explicit allowSleep: false did not disable AllowSleep")
	}
	const dt = time.Second / 60
	for range 90 {
		ps.Step(dt)
	}
	if !sleeper.Sleeping {
		t.Fatal("body with omitted allowSleep did not fall asleep")
	}
	if insomniac.Sleeping {
		t.Fatal("body with allowSleep: false fell asleep")
	}
}

func TestBody3DTriMeshSurfaceVelWiringAcrossBuilders(t *testing.T) {
	const raw = `version: 4
layers:
  - name: main
    objects:
      - id: beltMesh
        mesh: box
        y: -0.5
        scaleX: 10
        scaleY: 1
        scaleZ: 4
        components:
          body3d:
            version: 1
            kind: static
            friction: 0.85
            surfaceVelX: 4.5
            surfaceVelZ: -1.0
            surfaceAngVy: 0.3
          collider3d:
            version: 1
            shape: trimesh
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if err := sceneformat.ValidateComponents(doc, sceneformat.PhysicsComponentRegistry()); err != nil {
		t.Fatalf("ValidateComponents: %v", err)
	}
	wantSV := physics3d.Vec3{X: 4.5, Z: -1.0}
	wantSAV := physics3d.Vec3{Y: 0.3}

	// 1. BuildPhysics path.
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	if tms := ps.World3D.TriMeshes(); len(tms) != 1 || tms[0].SurfaceVel != wantSV || tms[0].SurfaceAngularVel != wantSAV {
		t.Fatalf("BuildPhysics TriMesh surface vel mismatch: %+v", tms)
	}

	// 2. Cloth3D BuildStaticColliders3D path.
	sc, err := sceneformat.BuildStaticColliders3D(doc, nil, nil, nil)
	if err != nil {
		t.Fatalf("BuildStaticColliders3D: %v", err)
	}
	if len(sc.TriMeshes) != 1 || sc.TriMeshes[0].SurfaceVel != wantSV || sc.TriMeshes[0].SurfaceAngularVel != wantSAV {
		t.Fatalf("BuildStaticColliders3D TriMesh surface vel mismatch: %+v", sc.TriMeshes)
	}

	// 3. Ragdoll AddStaticColliders3D path.
	wRag := physics3d.NewWorld()
	if err := sceneformat.AddStaticColliders3D(wRag, doc, sceneformat.StaticColliders3DOptions{}); err != nil {
		t.Fatalf("AddStaticColliders3D: %v", err)
	}
	if tms := wRag.TriMeshes(); len(tms) != 1 || tms[0].SurfaceVel != wantSV || tms[0].SurfaceAngularVel != wantSAV {
		t.Fatalf("AddStaticColliders3D TriMesh surface vel mismatch: %+v", tms)
	}
}
