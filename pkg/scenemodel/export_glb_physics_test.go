package scenemodel_test

import (
	"bytes"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const exportPhysicsScene = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        scaleX: 10
        scaleY: 0.5
        scaleZ: 10
        components:
          body3d:
            kind: static
            friction: 0.8
            restitution: 0.2
            layer: ground
            mask: [props, player]
          collider3d:
            shape: box
            width: 1
            height: 1
            depth: 1
      - id: crate
        "y": 2
        mesh: box
        components:
          body3d:
            kind: dynamic
            mass: 12.5
            gravityScale: 0.5
            centerOfMass: [0.1, -0.2, 0.3]
            inertia: [2.0, 3.0, 4.0]
            inertiaRotation: [0, 0.5, 0]
            vx: 1.5
            vy: -0.5
            vz: 0.25
            angVx: 0.1
            angVy: 0.2
            angVz: 0.3
            physicsMaterial: materials/rubber.physics.yaml
            layer: props
          collider3d:
            shape: box
            width: 1.2
            height: 0.8
            depth: 1.5
      - id: elevator
        x: 3
        "y": 1
        mesh: box
        components:
          body3d:
            kind: kinematic
            vy: 2.0
          collider3d:
            shape: box
            width: 2
            height: 0.2
            depth: 2
      - id: ball
        x: -2
        "y": 3
        mesh: sphere
        components:
          body3d:
            kind: dynamic
            mass: 2.0
          collider3d:
            shape: sphere
            radius: 0.6
      - id: pill
        x: -4
        "y": 2
        mesh: capsule
        components:
          body3d:
            kind: dynamic
            mass: 4.0
          collider3d:
            shape: capsule
            radius: 0.4
            height: 1.8
      - id: barrel
        x: -6
        "y": 2
        mesh: cylinder
        components:
          body3d:
            kind: dynamic
            mass: 8.0
          collider3d:
            shape: cylinder
            radius: 0.5
            height: 1.4
      - id: cone_obj
        x: -8
        "y": 2
        mesh: cylinder
        components:
          body3d:
            kind: static
          collider3d:
            shape: cone
            radius: 0.5
            height: 1.2
      - id: tapered_cap
        x: -10
        "y": 2
        components:
          body3d:
            kind: dynamic
            mass: 3.0
          collider3d:
            shape: taperedCapsule
            radius: 0.4
            topRadius: 0.2
            height: 1.6
      - id: tapered_cyl
        x: -12
        "y": 2
        components:
          body3d:
            kind: dynamic
            mass: 3.5
          collider3d:
            shape: taperedCylinder
            radius: 0.5
            topRadius: 0.25
            height: 1.5
      - id: hull_rock
        x: 5
        "y": 2
        mesh: box
        components:
          body3d:
            kind: dynamic
            mass: 5.0
          collider3d:
            shape: convex
      - id: static_mesh
        x: 7
        "y": 1
        mesh: box
        components:
          body3d:
            kind: static
          collider3d:
            shape: trimesh
      - id: sensor_zone
        x: 0
        "y": 1
        components:
          trigger3d:
            shape: sphere
            radius: 2.5
            layer: sensor
            mask: [player]
      - id: offset_col
        x: 9
        "y": 1
        components:
          body3d:
            kind: static
          collider3d:
            shape: box
            width: 1
            height: 2
            depth: 3
            offsetY: 0.5
            rotY: 0.75
      - id: compound_body
        x: 11
        "y": 1
        components:
          body3d:
            kind: dynamic
            mass: 6.0
          collider3d:
            shapes:
              - shape: box
                width: 1
                height: 1
                depth: 1
                offsetX: -0.5
              - shape: sphere
                radius: 0.4
                offsetX: 0.5
      - id: hinge_joint
        x: 0
        "y": 2
        components:
          joint3d:
            kind: hinge
            bodyA: crate
            bodyB: floor
            axisY: 1
            limits: true
            min: -1.2
            max: 1.5
            limitStiffness: 40
            limitDamping: 3
            driveTarget: 0.5
            driveStiffness: 20
            driveDamping: 2
            driveMax: 50
            collideConnected: true
      - id: slider_joint
        x: 3
        "y": 2
        components:
          joint3d:
            kind: slider
            bodyA: ball
            bodyB: elevator
            axisX: 1
            limits: true
            min: -0.5
            max: 2.5
      - id: world_fixed
        x: -4
        "y": 2
        components:
          joint3d:
            kind: fixed
            bodyA: pill
      - id: sixdof_joint
        x: -6
        "y": 2
        components:
          joint3d:
            kind: sixDof
            bodyA: barrel
            bodyB: floor
            linear:
              - mode: locked
              - mode: limited
                min: -1.0
                max: 1.0
              - mode: free
            angular:
              - mode: locked
              - mode: limited
                min: -0.5
                max: 0.75
                drive: position
                stiffness: 30
                damping: 4
                targetPos: 0.25
                maxForce: 15
              - mode: free
      - id: ball_joint
        x: -10
        "y": 2
        components:
          joint3d:
            kind: ball
            bodyA: tapered_cap
            bodyB: floor
            limits: true
            max: 0.8
      - id: distance_joint
        x: -12
        "y": 2
        components:
          joint3d:
            kind: distance
            bodyA: tapered_cyl
            bodyB: floor
            minDistance: 0.5
            maxDistance: 2.0
            stiffness: 25
            damping: 1.5
      - id: swing_twist_joint
        x: -12
        "y": 3
        components:
          joint3d:
            kind: swingTwist
            bodyA: tapered_cyl
            bodyB: tapered_cap
            limits: true
            minTwist: -0.4
            maxTwist: 0.6
            swingMin1: -0.5
            swingMax1: 0.5
            swingMin2: -0.3
            swingMax2: 0.7
`

const rubberPhysicsMaterialYAML = `type: physicsMaterial
version: 1
name: rubber
friction: 0.9
staticFriction: 1.1
restitution: 0.85
frictionCombine: max
restitutionCombine: multiply
`

func TestExportGLBPhysicsRoundTrip(t *testing.T) {
	fs := fstest.MapFS{
		"materials/rubber.physics.yaml": {Data: []byte(rubberPhysicsMaterialYAML)},
	}
	built := buildYAML(t, exportPhysicsScene, fs)

	// Without ExportOptions.Physics, no physics extensions or physics skips are emitted.
	var plainReport scenemodel.ExportReport
	plainBytes := exportBytes(t, built, scenemodel.ExportOptions{Report: &plainReport})
	plainDoc, err := gltf.Load(plainBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load plain: %v", err)
	}
	if p, err := plainDoc.PhysicsRigidBodies(); err != nil || p != nil {
		t.Fatalf("without Physics: PhysicsRigidBodies = %+v, %v; want nil, nil", p, err)
	}
	if slices.Contains(plainDoc.ExtensionsUsed, gltf.ExtPhysicsRigidBodies) || slices.Contains(plainDoc.ExtensionsUsed, gltf.ExtImplicitShapes) {
		t.Fatalf("without Physics: extensionsUsed = %v", plainDoc.ExtensionsUsed)
	}
	if len(plainReport.Skipped) != 0 {
		t.Fatalf("without Physics: unexpected skips %+v", plainReport.Skipped)
	}

	// Verify byte-identical output compared to exporting the same scene stripped of physics components.
	for _, flatten := range []bool{false, true} {
		var report scenemodel.ExportReport
		opts := scenemodel.ExportOptions{Physics: true, Flatten: flatten, Report: &report}
		data := exportBytes(t, built, opts)
		if again := exportBytes(t, built, opts); !bytes.Equal(data, again) {
			t.Fatalf("flatten=%v: ExportGLB with Physics is not deterministic", flatten)
		}
		if len(report.Skipped) != 0 {
			t.Fatalf("flatten=%v: unexpected skips %+v", flatten, report.Skipped)
		}

		doc, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatalf("flatten=%v: gltf.Load: %v", flatten, err)
		}
		if !slices.Contains(doc.ExtensionsUsed, gltf.ExtPhysicsRigidBodies) {
			t.Fatalf("flatten=%v: missing %s in extensionsUsed %v", flatten, gltf.ExtPhysicsRigidBodies, doc.ExtensionsUsed)
		}
		if !slices.Contains(doc.ExtensionsUsed, gltf.ExtImplicitShapes) {
			t.Fatalf("flatten=%v: missing %s in extensionsUsed %v", flatten, gltf.ExtImplicitShapes, doc.ExtensionsUsed)
		}

		phys, err := doc.PhysicsRigidBodies()
		if err != nil {
			t.Fatalf("flatten=%v: PhysicsRigidBodies: %v", flatten, err)
		}
		if phys == nil {
			t.Fatalf("flatten=%v: PhysicsRigidBodies returned nil", flatten)
		}

		nodeByName := make(map[string]int, len(doc.Nodes))
		for i, n := range doc.Nodes {
			if n.Name != "" {
				nodeByName[n.Name] = i
			}
		}

		// 1. Static floor: no motion, box collider (1,1,1), material friction=0.8 restitution=0.2, filter ground -> [props, player].
		floorIdx, ok := nodeByName["floor"]
		if !ok {
			t.Fatalf("flatten=%v: missing floor node", flatten)
		}
		floorNP := phys.Node(floorIdx)
		if floorNP == nil || floorNP.Motion != nil || floorNP.Collider == nil {
			t.Fatalf("flatten=%v: floor physics = %+v", flatten, floorNP)
		}
		floorShape := phys.Shapes[floorNP.Collider.Geometry.Shape]
		if floorShape.Type != gltf.ImplicitBox || floorShape.Size != (math3d.Vec3{X: 1, Y: 1, Z: 1}) {
			t.Fatalf("flatten=%v: floor shape = %+v", flatten, floorShape)
		}
		floorMat := phys.Materials[floorNP.Collider.PhysicsMaterial]
		if !approx32(floorMat.DynamicFriction, 0.8) || !approx32(floorMat.Restitution, 0.2) {
			t.Fatalf("flatten=%v: floor material = %+v", flatten, floorMat)
		}
		floorFilter := phys.CollisionFilters[floorNP.Collider.CollisionFilter]
		if !slices.Equal(floorFilter.CollisionSystems, []string{"ground"}) || !slices.Equal(floorFilter.CollideWithSystems, []string{"props", "player"}) {
			t.Fatalf("flatten=%v: floor filter = %+v", flatten, floorFilter)
		}

		// 2. Dynamic crate: mass 12.5, gravityFactor 0.5, COM, inertia, inertiaOrientation, velocities, rubber material, box (1.2, 0.8, 1.5).
		crateNP := phys.Node(nodeByName["crate"])
		if crateNP == nil || crateNP.Motion == nil || crateNP.Collider == nil {
			t.Fatalf("flatten=%v: crate physics = %+v", flatten, crateNP)
		}
		cm := crateNP.Motion
		if cm.IsKinematic || !cm.HasMass || !approx32(cm.Mass, 12.5) || !approx32(cm.GravityFactor, 0.5) {
			t.Fatalf("flatten=%v: crate motion = %+v", flatten, cm)
		}
		if !cm.HasCenterOfMass || !vec3Approx(cm.CenterOfMass, math3d.Vec3{X: 0.1, Y: -0.2, Z: 0.3}) {
			t.Fatalf("flatten=%v: crate COM = %+v", flatten, cm.CenterOfMass)
		}
		if !cm.HasInertia || !vec3Approx(cm.InertiaDiagonal, math3d.Vec3{X: 2, Y: 3, Z: 4}) {
			t.Fatalf("flatten=%v: crate inertia = %+v", flatten, cm.InertiaDiagonal)
		}
		wantQ := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5)
		if !(math.Abs(float64(cm.InertiaOrientation.X-wantQ.X)) <= 1e-4) || !(math.Abs(float64(cm.InertiaOrientation.Y-wantQ.Y)) <= 1e-4) || !(math.Abs(float64(cm.InertiaOrientation.Z-wantQ.Z)) <= 1e-4) || !(math.Abs(float64(cm.InertiaOrientation.W-wantQ.W)) <= 1e-4) {
			t.Fatalf("flatten=%v: crate inertiaOrientation = %+v, want %+v", flatten, cm.InertiaOrientation, wantQ)
		}
		if !vec3Approx(cm.LinearVelocity, math3d.Vec3{X: 1.5, Y: -0.5, Z: 0.25}) || !vec3Approx(cm.AngularVelocity, math3d.Vec3{X: 0.1, Y: 0.2, Z: 0.3}) {
			t.Fatalf("flatten=%v: crate vel = %+v / %+v", flatten, cm.LinearVelocity, cm.AngularVelocity)
		}
		crateMat := phys.Materials[crateNP.Collider.PhysicsMaterial]
		if crateMat.Name != "rubber" || !approx32(crateMat.DynamicFriction, 0.9) || !approx32(crateMat.StaticFriction, 1.1) || !approx32(crateMat.Restitution, 0.85) || crateMat.FrictionCombine != gltf.PhysicsCombineMaximum || crateMat.RestitutionCombine != gltf.PhysicsCombineMultiply {
			t.Fatalf("flatten=%v: crate rubber material = %+v", flatten, crateMat)
		}
		crateShape := phys.Shapes[crateNP.Collider.Geometry.Shape]
		if crateShape.Type != gltf.ImplicitBox || !vec3Approx(crateShape.Size, math3d.Vec3{X: 1.2, Y: 0.8, Z: 1.5}) {
			t.Fatalf("flatten=%v: crate shape = %+v", flatten, crateShape)
		}

		// 3. Kinematic elevator.
		elevNP := phys.Node(nodeByName["elevator"])
		if elevNP == nil || elevNP.Motion == nil || !elevNP.Motion.IsKinematic || !approx32(elevNP.Motion.LinearVelocity.Y, 2.0) {
			t.Fatalf("flatten=%v: elevator motion = %+v", flatten, elevNP)
		}

		// 4. Sphere collider.
		ballNP := phys.Node(nodeByName["ball"])
		ballShape := phys.Shapes[ballNP.Collider.Geometry.Shape]
		if ballShape.Type != gltf.ImplicitSphere || !approx32(ballShape.Radius, 0.6) {
			t.Fatalf("flatten=%v: ball shape = %+v", flatten, ballShape)
		}

		// 5. Capsule collider: total height 1.8, radius 0.4 => segment height 1.0.
		pillNP := phys.Node(nodeByName["pill"])
		pillShape := phys.Shapes[pillNP.Collider.Geometry.Shape]
		if pillShape.Type != gltf.ImplicitCapsule || !approx32(pillShape.Height, 1.0) || !approx32(pillShape.RadiusTop, 0.4) || !approx32(pillShape.RadiusBottom, 0.4) {
			t.Fatalf("flatten=%v: pill shape = %+v", flatten, pillShape)
		}

		// 6. Cylinder collider.
		barrelNP := phys.Node(nodeByName["barrel"])
		barrelShape := phys.Shapes[barrelNP.Collider.Geometry.Shape]
		if barrelShape.Type != gltf.ImplicitCylinder || !approx32(barrelShape.Height, 1.4) || !approx32(barrelShape.RadiusTop, 0.5) || !approx32(barrelShape.RadiusBottom, 0.5) {
			t.Fatalf("flatten=%v: barrel shape = %+v", flatten, barrelShape)
		}

		// 7. Cone collider (cylinder with radiusTop=0).
		coneNP := phys.Node(nodeByName["cone_obj"])
		coneShape := phys.Shapes[coneNP.Collider.Geometry.Shape]
		if coneShape.Type != gltf.ImplicitCylinder || !approx32(coneShape.Height, 1.2) || coneShape.RadiusTop != 0 || !approx32(coneShape.RadiusBottom, 0.5) {
			t.Fatalf("flatten=%v: cone shape = %+v", flatten, coneShape)
		}

		// 7b. Tapered capsule and tapered cylinder.
		tcChild := phys.Node(nodeByName["tapered_cap_collider"])
		if tcChild == nil || tcChild.Collider == nil {
			t.Fatalf("flatten=%v: tapered_cap_collider missing", flatten)
		}
		tcShape := phys.Shapes[tcChild.Collider.Geometry.Shape]
		if tcShape.Type != gltf.ImplicitCapsule || !approx32(tcShape.Height, 1.0) || !approx32(tcShape.RadiusTop, 0.2) || !approx32(tcShape.RadiusBottom, 0.4) {
			t.Fatalf("flatten=%v: tapered_cap shape = %+v", flatten, tcShape)
		}
		tcylNP := phys.Node(nodeByName["tapered_cyl"])
		tcylShape := phys.Shapes[tcylNP.Collider.Geometry.Shape]
		if tcylShape.Type != gltf.ImplicitCylinder || !approx32(tcylShape.Height, 1.5) || !approx32(tcylShape.RadiusTop, 0.25) || !approx32(tcylShape.RadiusBottom, 0.5) {
			t.Fatalf("flatten=%v: tapered_cyl shape = %+v", flatten, tcylShape)
		}

		// 8. Convex hull collider referencing mesh with convexHull=true.
		hullNP := phys.Node(nodeByName["hull_rock"])
		if hullNP == nil || hullNP.Collider == nil || hullNP.Collider.Geometry.Mesh < 0 || !hullNP.Collider.Geometry.ConvexHull {
			t.Fatalf("flatten=%v: hull_rock collider = %+v", flatten, hullNP)
		}

		// 9. TriMesh collider referencing mesh with convexHull=false.
		triNP := phys.Node(nodeByName["static_mesh"])
		if triNP == nil || triNP.Collider == nil || triNP.Collider.Geometry.Mesh < 0 || triNP.Collider.Geometry.ConvexHull {
			t.Fatalf("flatten=%v: static_mesh collider = %+v", flatten, triNP)
		}

		// 10. Trigger zone (no visual mesh, still exported).
		sensorIdx, ok := nodeByName["sensor_zone"]
		if !ok {
			t.Fatalf("flatten=%v: missing sensor_zone node", flatten)
		}
		sensorNP := phys.Node(sensorIdx)
		if sensorNP == nil || sensorNP.Trigger == nil || !sensorNP.Trigger.HasGeometry {
			t.Fatalf("flatten=%v: sensor_zone physics = %+v", flatten, sensorNP)
		}
		sensorShape := phys.Shapes[sensorNP.Trigger.Geometry.Shape]
		if sensorShape.Type != gltf.ImplicitSphere || !approx32(sensorShape.Radius, 2.5) {
			t.Fatalf("flatten=%v: sensor shape = %+v", flatten, sensorShape)
		}

		// 11. Offset + rotated collider sits on a child node under offset_col.
		offChildIdx, ok := nodeByName["offset_col_collider"]
		if !ok {
			t.Fatalf("flatten=%v: missing offset_col_collider child node", flatten)
		}
		if doc.Nodes[offChildIdx].Parent != nodeByName["offset_col"] {
			t.Fatalf("flatten=%v: offset_col_collider parent = %d, want %d", flatten, doc.Nodes[offChildIdx].Parent, nodeByName["offset_col"])
		}
		if !approx32(doc.Nodes[offChildIdx].Translation.Y, 0.5) {
			t.Fatalf("flatten=%v: offset_col_collider translation = %+v", flatten, doc.Nodes[offChildIdx].Translation)
		}
		offNP := phys.Node(offChildIdx)
		if offNP == nil || offNP.Collider == nil {
			t.Fatalf("flatten=%v: offset_col_collider physics = %+v", flatten, offNP)
		}

		// 12. Compound body has two child collider nodes.
		compIdx := nodeByName["compound_body"]
		if phys.Node(compIdx) == nil || phys.Node(compIdx).Motion == nil || !approx32(phys.Node(compIdx).Motion.Mass, 6.0) {
			t.Fatalf("flatten=%v: compound_body motion = %+v", flatten, phys.Node(compIdx))
		}
		c0, ok0 := nodeByName["compound_body_collider_0"]
		c1, ok1 := nodeByName["compound_body_collider_1"]
		if !ok0 || !ok1 || doc.Nodes[c0].Parent != compIdx || doc.Nodes[c1].Parent != compIdx {
			t.Fatalf("flatten=%v: compound children missing or wrong parent", flatten)
		}
		if phys.Shapes[phys.Node(c0).Collider.Geometry.Shape].Type != gltf.ImplicitBox || phys.Shapes[phys.Node(c1).Collider.Geometry.Shape].Type != gltf.ImplicitSphere {
			t.Fatalf("flatten=%v: compound child shapes wrong", flatten)
		}

		// 13. Joints: verify hinge, slider, world-anchored fixed, and sixDof.
		jointByName := make(map[string]gltf.PhysicsJoint, len(phys.Joints))
		for _, j := range phys.Joints {
			jointByName[j.Name] = j
		}
		if len(jointByName) != 7 {
			t.Fatalf("flatten=%v: joints = %d, want 7", flatten, len(jointByName))
		}

		hj := jointByName["hinge_joint"]
		if len(hj.Limits) != 3 || len(hj.Drives) != 1 {
			t.Fatalf("flatten=%v: hinge_joint = %+v", flatten, hj)
		}
		hLim := hj.Limits[2]
		if !slices.Equal(hLim.AngularAxes, []int{1}) || !hLim.HasMin || !approx32(hLim.Min, -1.2) || !hLim.HasMax || !approx32(hLim.Max, 1.5) || !hLim.HasStiffness || !approx32(hLim.Stiffness, 40) || !approx32(hLim.Damping, 3) {
			t.Fatalf("flatten=%v: hinge limit = %+v", flatten, hLim)
		}
		hDrive := hj.Drives[0]
		if hDrive.Type != gltf.PhysicsDriveAngular || hDrive.Axis != 1 || !approx32(hDrive.PositionTarget, 0.5) || !approx32(hDrive.Stiffness, 20) || !approx32(hDrive.Damping, 2) || !hDrive.HasMaxForce || !approx32(hDrive.MaxForce, 50) {
			t.Fatalf("flatten=%v: hinge drive = %+v", flatten, hDrive)
		}
		// Check EnableCollision on hinge node joint.
		foundHingeNode := false
		for _, np := range phys.Nodes {
			if np.Joint != nil && phys.Joints[np.Joint.Joint].Name == "hinge_joint" {
				foundHingeNode = true
				if !np.Joint.EnableCollision {
					t.Fatalf("flatten=%v: hinge_joint EnableCollision = false, want true", flatten)
				}
			}
		}
		if !foundHingeNode {
			t.Fatalf("flatten=%v: no node joint references hinge_joint", flatten)
		}

		sj := jointByName["slider_joint"]
		if len(sj.Limits) != 3 || !slices.Equal(sj.Limits[2].LinearAxes, []int{0}) || !approx32(sj.Limits[2].Min, -0.5) || !approx32(sj.Limits[2].Max, 2.5) {
			t.Fatalf("flatten=%v: slider_joint = %+v", flatten, sj)
		}

		fj := jointByName["world_fixed"]
		if len(fj.Limits) != 2 || !slices.Equal(fj.Limits[0].LinearAxes, []int{0, 1, 2}) || !slices.Equal(fj.Limits[1].AngularAxes, []int{0, 1, 2}) {
			t.Fatalf("flatten=%v: world_fixed = %+v", flatten, fj)
		}
		if _, ok := nodeByName["world_fixed_anchor"]; !ok {
			t.Fatalf("flatten=%v: missing world_fixed_anchor static root node", flatten)
		}

		sd := jointByName["sixdof_joint"]
		if len(sd.Limits) != 4 || len(sd.Drives) != 1 {
			t.Fatalf("flatten=%v: sixdof_joint = %+v", flatten, sd)
		}
		if !slices.Equal(sd.Limits[1].LinearAxes, []int{1}) || !approx32(sd.Limits[1].Min, -1.0) || !approx32(sd.Limits[1].Max, 1.0) {
			t.Fatalf("flatten=%v: sixdof linear limit = %+v", flatten, sd.Limits[1])
		}
		if !slices.Equal(sd.Limits[3].AngularAxes, []int{1}) || !approx32(sd.Limits[3].Min, -0.5) || !approx32(sd.Limits[3].Max, 0.75) {
			t.Fatalf("flatten=%v: sixdof angular limit = %+v", flatten, sd.Limits[3])
		}
		if sd.Drives[0].Type != gltf.PhysicsDriveAngular || sd.Drives[0].Axis != 1 || !approx32(sd.Drives[0].PositionTarget, 0.25) || !approx32(sd.Drives[0].Stiffness, 30) {
			t.Fatalf("flatten=%v: sixdof drive = %+v", flatten, sd.Drives[0])
		}

		bj := jointByName["ball_joint"]
		if len(bj.Limits) != 2 || !slices.Equal(bj.Limits[1].AngularAxes, []int{0, 2}) || !approx32(bj.Limits[1].Max, 0.8) {
			t.Fatalf("flatten=%v: ball_joint = %+v", flatten, bj)
		}

		dj := jointByName["distance_joint"]
		if len(dj.Limits) != 1 || !slices.Equal(dj.Limits[0].LinearAxes, []int{0, 1, 2}) || !approx32(dj.Limits[0].Min, 0.5) || !approx32(dj.Limits[0].Max, 2.0) || !approx32(dj.Limits[0].Stiffness, 25) || !approx32(dj.Limits[0].Damping, 1.5) {
			t.Fatalf("flatten=%v: distance_joint = %+v", flatten, dj)
		}

		stj := jointByName["swing_twist_joint"]
		if len(stj.Limits) != 4 || !approx32(stj.Limits[1].Min, -0.4) || !approx32(stj.Limits[1].Max, 0.6) || !approx32(stj.Limits[2].Min, -0.5) || !approx32(stj.Limits[2].Max, 0.5) || !approx32(stj.Limits[3].Min, -0.7) || !approx32(stj.Limits[3].Max, 0.3) {
			t.Fatalf("flatten=%v: swing_twist_joint = %+v", flatten, stj)
		}
	}
}

const exportPhysicsSkippedScene = `version: 4
layers:
  - name: world
    objects:
      - id: body_a
        mesh: box
        components:
          body3d:
            kind: dynamic
            mass: 2.0
            linearDamping: 0.2
            angularDamping: 0.3
            lockRotation: true
            bullet: true
            allowSleep: false
            surfaceVelX: 1.5
          collider3d:
            shape: convex
            decompose: true
      - id: body_b
        x: 3
        mesh: box
        components:
          body3d:
            kind: dynamic
            mass: 3.0
          collider3d:
            shape: box
      - id: ghost_convex
        x: 6
        components:
          body3d:
            kind: static
          collider3d:
            shape: convex
      - id: terrain_col
        x: 9
        components:
          body3d:
            kind: static
          collider3d:
            shape: heightfield
            terrain: ground.terrain.yaml
      - id: water_zone
        x: 12
        components:
          trigger3d:
            shape: box
            gravityMode: replace
            fluidDensity: 1000
      - id: gear_joint
        components:
          joint3d:
            kind: gear
            bodyA: body_a
            bodyB: body_b
            ratio: 2.0
      - id: breakable_hinge
        components:
          joint3d:
            kind: hinge
            bodyA: body_a
            bodyB: body_b
            limits: true
            min: -1.0
            max: 1.0
            limitRestitution: 0.5
            breakForce: 100
      - id: ignore_pair
        components:
          collisionIgnore3d:
            bodyA: body_a
            bodyB: body_b
`

func TestExportGLBPhysicsSkipped(t *testing.T) {
	built := buildYAML(t, exportPhysicsSkippedScene, nil)

	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Physics: true, Report: &report})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if _, err := doc.PhysicsRigidBodies(); err != nil {
		t.Fatalf("PhysicsRigidBodies: %v", err)
	}

	hasSkip := func(kind, target string) bool {
		for _, s := range report.Skipped {
			if s.Kind == kind && s.Target == target {
				return true
			}
		}
		return false
	}

	for _, want := range []struct {
		kind, target string
	}{
		{"physics_property", "body_a"},
		{"physics_collider", "ghost_convex"},
		{"physics_collider", "terrain_col"},
		{"physics_property", "water_zone"},
		{"physics_joint", "gear_joint"},
		{"physics_property", "breakable_hinge"},
		{"physics_collision_ignore", "ignore_pair"},
	} {
		if !hasSkip(want.kind, want.target) {
			t.Errorf("expected skipped entry (%q, %q), got %+v", want.kind, want.target, report.Skipped)
		}
	}
}

func TestExportGLBPhysicsDefaultUnchanged(t *testing.T) {
	const withPhysics = `version: 4
layers:
  - name: world
    objects:
      - id: box
        mesh: box
        components:
          body3d:
            kind: dynamic
            mass: 5
          collider3d:
            shape: box
`
	const withoutPhysics = `version: 4
layers:
  - name: world
    objects:
      - id: box
        mesh: box
`
	b1 := buildYAML(t, withPhysics, nil)
	b2 := buildYAML(t, withoutPhysics, nil)
	out1 := exportBytes(t, b1, scenemodel.ExportOptions{})
	out2 := exportBytes(t, b2, scenemodel.ExportOptions{})
	if !bytes.Equal(out1, out2) {
		t.Fatalf("default ExportGLB output differs when physics components are present (len %d vs %d)", len(out1), len(out2))
	}
}

func approx32(a, b float32) bool {
	return math.Abs(float64(a-b)) <= 1e-4
}

func vec3Approx(a, b math3d.Vec3) bool {
	return approx32(a.X, b.X) && approx32(a.Y, b.Y) && approx32(a.Z, b.Z)
}

func TestExportGLBPhysicsFilterPrecedence(t *testing.T) {
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: wall
        mesh: box
        components:
          body3d:
            kind: static
            layer: body_layer
            mask: [body_mask]
          collider3d:
            shape: box
            layer: col_layer
            mask: [col_mask_a, col_mask_b]
`
	built := buildYAML(t, sceneYAML, nil)
	data := exportBytes(t, built, scenemodel.ExportOptions{Physics: true})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	phys, err := doc.PhysicsRigidBodies()
	if err != nil {
		t.Fatal(err)
	}
	np := phys.Node(0)
	if np == nil || np.Collider == nil || np.Collider.CollisionFilter < 0 {
		t.Fatalf("expected collider with collision filter, got %+v", np)
	}
	f := phys.CollisionFilters[np.Collider.CollisionFilter]
	if !slices.Equal(f.CollisionSystems, []string{"col_layer"}) || !slices.Equal(f.CollideWithSystems, []string{"col_mask_a", "col_mask_b"}) {
		t.Fatalf("collider3d must take precedence over body3d, got %+v", f)
	}
}

func TestExportGLBPhysicsNoOrphanedMaterialsOrExtensions(t *testing.T) {
	// 1. A scene with only a skipped heightfield collider emits no physics extension or extensionsUsed entry.
	const heightfieldOnly = `version: 4
layers:
  - name: world
    objects:
      - id: ground
        mesh: box
        components:
          body3d:
            kind: static
            friction: 0.7
            layer: terrain
          collider3d:
            shape: heightfield
            terrain: ground.terrain.yaml
`
	builtHF := buildYAML(t, heightfieldOnly, nil)
	var report scenemodel.ExportReport
	dataHF := exportBytes(t, builtHF, scenemodel.ExportOptions{Physics: true, Report: &report})
	docHF, err := gltf.Load(dataHF, nil)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(docHF.ExtensionsUsed, gltf.ExtPhysicsRigidBodies) || slices.Contains(docHF.ExtensionsUsed, gltf.ExtImplicitShapes) {
		t.Fatalf("heightfield-only scene should not declare physics extensions, got %v", docHF.ExtensionsUsed)
	}
	if p, err := docHF.PhysicsRigidBodies(); err != nil || p != nil {
		t.Fatalf("heightfield-only PhysicsRigidBodies = %+v, %v; want nil, nil", p, err)
	}

	// 2. A trigger collider on a body3d does not emit an orphaned physicsMaterial.
	const triggerOnly = `version: 4
layers:
  - name: world
    objects:
      - id: zone
        components:
          body3d:
            kind: trigger
            friction: 0.9
          collider3d:
            shape: sphere
            radius: 1.5
            isTrigger: true
`
	builtTrig := buildYAML(t, triggerOnly, nil)
	dataTrig := exportBytes(t, builtTrig, scenemodel.ExportOptions{Physics: true})
	docTrig, err := gltf.Load(dataTrig, nil)
	if err != nil {
		t.Fatal(err)
	}
	physTrig, err := docTrig.PhysicsRigidBodies()
	if err != nil {
		t.Fatal(err)
	}
	if len(physTrig.Materials) != 0 {
		t.Fatalf("trigger-only scene should have 0 physicsMaterials, got %+v", physTrig.Materials)
	}
}

func TestExportGLBPhysicsSwingTwistLimitsAndMotor(t *testing.T) {
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: a
        mesh: box
        components:
          body3d: {kind: dynamic, mass: 2}
          collider3d: {shape: box}
      - id: b
        x: 2
        mesh: box
        components:
          body3d: {kind: static}
          collider3d: {shape: box}
      - id: twist_only
        components:
          joint3d:
            kind: swingTwist
            bodyA: a
            bodyB: b
            minTwist: -0.5
            maxTwist: 0.5
            motorTargetVelVec: [0, 3.0, 0]
            motorMax: 15
      - id: rotated_drive
        components:
          joint3d:
            kind: swingTwist
            bodyA: a
            bodyB: b
            axisX: 1
            axisY: 0
            axisZ: 0
            driveTargetRot: [0.5, 0, 0]
            driveStiffness: 10
            driveDamping: 1
`
	built := buildYAML(t, sceneYAML, nil)
	data := exportBytes(t, built, scenemodel.ExportOptions{Physics: true})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	phys, err := doc.PhysicsRigidBodies()
	if err != nil {
		t.Fatal(err)
	}
	joints := map[string]gltf.PhysicsJoint{}
	for _, j := range phys.Joints {
		joints[j.Name] = j
	}

	// twist_only omitted "limits" and authored only minTwist/maxTwist: must emit only linear lock + twist limit (2 limits, not 4).
	tj := joints["twist_only"]
	if len(tj.Limits) != 2 || !slices.Equal(tj.Limits[1].AngularAxes, []int{1}) || !approx32(tj.Limits[1].Min, -0.5) || !approx32(tj.Limits[1].Max, 0.5) {
		t.Fatalf("twist_only limits = %+v, want linear lock + twist limit only", tj.Limits)
	}
	if len(tj.Drives) != 1 || tj.Drives[0].Axis != 1 || !approx32(tj.Drives[0].VelocityTarget, 3.0) || !(tj.Drives[0].Damping > 0) || !tj.Drives[0].HasMaxForce || !approx32(tj.Drives[0].MaxForce, 15) {
		t.Fatalf("twist_only motor drive = %+v", tj.Drives)
	}

	// rotated_drive rotates twist axis from +Y to +X, so a 0.5 rad X rotation maps to axis 1 (frame +Y = twist axis).
	rj := joints["rotated_drive"]
	if len(rj.Drives) != 3 || !approx32(rj.Drives[1].PositionTarget, 0.5) {
		t.Fatalf("rotated_drive drives = %+v, want positionTarget 0.5 on twist axis 1", rj.Drives)
	}
}

func TestExportGLBPhysicsMultiNodeModelFlattenAndSubNode(t *testing.T) {
	// Build a two-node glTF model: PartA at x=2, PartB at y=3.
	const modelScene = `version: 4
layers:
  - name: model
    objects:
      - id: PartA
        x: 2
        mesh: box
      - id: PartB
        "y": 3
        mesh: sphere
`
	modelBuilt := buildYAML(t, modelScene, nil)
	modelGLB := exportBytes(t, modelBuilt, scenemodel.ExportOptions{})
	fs := fstest.MapFS{"models/two.glb": {Data: modelGLB}}

	// 1. Multi-node model with convex collider under Flatten: true exports child collider nodes at each mesh's relative transform.
	const flatScene = `version: 4
layers:
  - name: world
    objects:
      - id: prop
        x: 10
        model: models/two.glb
        components:
          body3d: {kind: dynamic, mass: 4}
          collider3d: {shape: convex, maxVertices: 16}
`
	builtFlat := buildYAML(t, flatScene, fs)
	var flatReport scenemodel.ExportReport
	dataFlat := exportBytes(t, builtFlat, scenemodel.ExportOptions{Physics: true, Flatten: true, Report: &flatReport})
	docFlat, err := gltf.Load(dataFlat, nil)
	if err != nil {
		t.Fatal(err)
	}
	physFlat, err := docFlat.PhysicsRigidBodies()
	if err != nil {
		t.Fatal(err)
	}
	nodeByName := map[string]int{}
	for i, n := range docFlat.Nodes {
		nodeByName[n.Name] = i
	}
	c0, ok0 := nodeByName["prop_collider_0"]
	c1, ok1 := nodeByName["prop_collider_1"]
	if !ok0 || !ok1 {
		t.Fatalf("expected flattened multi-node collider children prop_collider_0 and prop_collider_1, nodes = %v", nodeByName)
	}
	if !approx32(docFlat.Nodes[c0].Translation.X, 2) || !approx32(docFlat.Nodes[c1].Translation.Y, 3) {
		t.Fatalf("flattened collider child offsets = %v / %v, want x=2 and y=3", docFlat.Nodes[c0].Translation, docFlat.Nodes[c1].Translation)
	}
	if physFlat.Node(c0).Collider == nil || physFlat.Node(c0).Collider.Geometry.Mesh < 0 || !physFlat.Node(c0).Collider.Geometry.ConvexHull {
		t.Fatalf("prop_collider_0 = %+v", physFlat.Node(c0))
	}
	foundMaxVertsSkip := false
	for _, s := range flatReport.Skipped {
		if s.Kind == "physics_property" && s.Target == "prop" && strings.Contains(s.Detail, "maxVertices") {
			foundMaxVertsSkip = true
		}
	}
	if !foundMaxVertsSkip {
		t.Fatalf("expected maxVertices skip in report, got %+v", flatReport.Skipped)
	}

	// 2. Compound collider3d.shapes[].node preserves the sub-node's relative transform composed with entry offset.
	const subNodeScene = `version: 4
layers:
  - name: world
    objects:
      - id: prop
        model: models/two.glb
        components:
          body3d: {kind: static}
          collider3d:
            shapes:
              - shape: convex
                node: PartA
                offsetZ: 1.0
`
	builtSub := buildYAML(t, subNodeScene, fs)
	dataSub := exportBytes(t, builtSub, scenemodel.ExportOptions{Physics: true})
	docSub, err := gltf.Load(dataSub, nil)
	if err != nil {
		t.Fatal(err)
	}
	physSub, err := docSub.PhysicsRigidBodies()
	if err != nil {
		t.Fatal(err)
	}
	subIdx := -1
	for i, n := range docSub.Nodes {
		if n.Name == "prop_collider_0" {
			subIdx = i
			break
		}
	}
	if subIdx < 0 {
		t.Fatalf("expected prop_collider_0 child node")
	}
	if !vec3Approx(docSub.Nodes[subIdx].Translation, math3d.Vec3{X: 2, Y: 0, Z: 1}) {
		t.Fatalf("shapes[].node composed translation = %+v, want (2, 0, 1)", docSub.Nodes[subIdx].Translation)
	}
	if physSub.Node(subIdx) == nil || physSub.Node(subIdx).Collider == nil || !physSub.Node(subIdx).Collider.Geometry.ConvexHull {
		t.Fatalf("shapes[].node collider = %+v", physSub.Node(subIdx))
	}
}

func TestExportGLBPhysicsVelocityMotorDampingAndSixDofVelocity(t *testing.T) {
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: a
        mesh: box
        components:
          body3d: {kind: dynamic, mass: 2}
          collider3d: {shape: box}
      - id: b
        x: 2
        mesh: box
        components:
          body3d: {kind: static}
          collider3d: {shape: box}
      - id: motor_hinge
        components:
          joint3d:
            kind: hinge
            bodyA: a
            bodyB: b
            motorTargetVel: 4.0
            motorMax: 30
      - id: both_hinge
        components:
          joint3d:
            kind: hinge
            bodyA: a
            bodyB: b
            driveTarget: 1.0
            driveStiffness: 10
            motorTargetVel: 2.0
            motorMax: 15
      - id: vel_sixdof
        components:
          joint3d:
            kind: sixDof
            bodyA: a
            bodyB: b
            linear:
              - mode: free
                drive: velocity
                stiffness: 99
                damping: 5
                targetVel: 2.5
                maxForce: 40
              - mode: free
              - mode: free
`
	built := buildYAML(t, sceneYAML, nil)
	var report scenemodel.ExportReport
	data := exportBytes(t, built, scenemodel.ExportOptions{Physics: true, Report: &report})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	phys, err := doc.PhysicsRigidBodies()
	if err != nil {
		t.Fatal(err)
	}
	joints := map[string]gltf.PhysicsJoint{}
	for _, j := range phys.Joints {
		joints[j.Name] = j
	}

	mh := joints["motor_hinge"]
	if len(mh.Drives) != 1 || !approx32(mh.Drives[0].VelocityTarget, 4.0) || !(mh.Drives[0].Damping > 0) || mh.Drives[0].Stiffness != 0 || !approx32(mh.Drives[0].MaxForce, 30) {
		t.Fatalf("motor_hinge drives = %+v", mh.Drives)
	}

	sd := joints["vel_sixdof"]
	if len(sd.Drives) != 1 || sd.Drives[0].Stiffness != 0 || !approx32(sd.Drives[0].VelocityTarget, 2.5) || !approx32(sd.Drives[0].Damping, 5) {
		t.Fatalf("vel_sixdof drives = %+v, want stiffness=0 on velocity drive", sd.Drives)
	}

	foundConflictSkip := false
	for _, s := range report.Skipped {
		if s.Kind == "physics_property" && s.Target == "both_hinge" {
			foundConflictSkip = true
		}
	}
	if !foundConflictSkip {
		t.Fatalf("expected simultaneous drive+motor skip on both_hinge, got %+v", report.Skipped)
	}
}

func TestExportGLBPhysicsValidationAndObjectRef(t *testing.T) {
	// 1. Joint referencing bodyA/bodyB as sceneformat.ObjectRef keeps non-drawable bodies exported.
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "a", Components: map[string]any{"body3d": map[string]any{"kind": "dynamic", "mass": 1.0}}},
				{ID: "b", X: 2, Components: map[string]any{"body3d": map[string]any{"kind": "static"}}},
				{ID: "j", Components: map[string]any{"joint3d": map[string]any{
					"kind":  "fixed",
					"bodyA": sceneformat.ObjectRef{ID: "a"},
					"bodyB": sceneformat.ObjectRef{ID: "b"},
				}}},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	data := exportBytes(t, built, scenemodel.ExportOptions{Physics: true})
	loaded, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	phys, err := loaded.PhysicsRigidBodies()
	if err != nil || len(phys.Joints) != 1 {
		t.Fatalf("ObjectRef joint export = %+v, %v; want 1 joint", phys, err)
	}

	// 2. Invalid joint range (min > max) returns an error instead of writing invalid GLB.
	badDoc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "a", Mesh: "box", Components: map[string]any{"body3d": map[string]any{"kind": "dynamic", "mass": 1.0}}},
				{ID: "b", X: 2, Mesh: "box", Components: map[string]any{"body3d": map[string]any{"kind": "static"}}},
				{ID: "bad_j", Components: map[string]any{"joint3d": map[string]any{
					"kind": "hinge", "bodyA": "a", "bodyB": "b", "limits": true, "min": 2.0, "max": -1.0,
				}}},
			},
		}},
	}
	badBuilt, err := scenemodel.Build(badDoc, scene3d.NewNode(""), nil)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := scenemodel.ExportGLB(badBuilt, &buf, scenemodel.ExportOptions{Physics: true}); err == nil {
		t.Fatal("expected error for hinge joint with min > max, got nil")
	}
}

// TestExportGLBPhysicsModelCollidersSkipped checks that a body3d without collider3d on a model with glTF collider nodes, whose shape sceneformat builds from those nodes, is reported as skipped instead of exporting the default box collider.
func TestExportGLBPhysicsModelCollidersSkipped(t *testing.T) {
	data := cupModelGLTF(t, []any{
		map[string]any{"name": "Cup", "mesh": 0},
		map[string]any{"name": "Floor-convcolonly", "mesh": 0, "translation": []float64{0, 0.1, 0}, "scale": []float64{2, 0.2, 1}},
	})
	built := buildYAML(t, `version: 4
layers:
  - name: world
    objects:
      - id: cup
        model: models/cup.gltf
        components:
          body3d: {kind: dynamic, mass: 1}
`, fstest.MapFS{"models/cup.gltf": &fstest.MapFile{Data: data}})
	var report scenemodel.ExportReport
	doc, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{Physics: true, Report: &report}), nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	phys, err := doc.PhysicsRigidBodies()
	if err != nil || phys == nil {
		t.Fatalf("PhysicsRigidBodies = %v, %v", phys, err)
	}
	var hasMotion bool
	for _, np := range phys.Nodes {
		if np.Collider != nil {
			t.Fatalf("node %d has collider %+v, want none for model collider nodes", np.Node, np.Collider)
		}
		hasMotion = hasMotion || np.Motion != nil
	}
	if !hasMotion {
		t.Fatalf("no node has motion, want the cup body's")
	}
	if !slices.ContainsFunc(report.Skipped, func(s scenemodel.ExportSkipped) bool { return s.Kind == "physics_collider" && s.Target == "cup" }) {
		t.Fatalf("Skipped = %+v, want physics_collider for cup", report.Skipped)
	}
}

// TestExportGLBPhysicsJointColliderNodesKeepBox checks that a body3d without collider3d whose model has collider nodes only under a skin joint, which BuildPhysics makes hitboxes while the body keeps the default box, still exports that box collider.
func TestExportGLBPhysicsJointColliderNodesKeepBox(t *testing.T) {
	data := skinnedModelGLTF(t, []any{
		map[string]any{"name": "Armature", "children": []int{1}},
		map[string]any{"name": "Hips", "children": []int{2}},
		map[string]any{"name": "Hips-boxcolonly", "mesh": 0},
	}, []int{1})
	built := buildYAML(t, `version: 4
layers:
  - name: world
    objects:
      - id: hero
        model: models/hero.gltf
        components:
          body3d: {kind: dynamic, mass: 1}
`, fstest.MapFS{"models/hero.gltf": &fstest.MapFile{Data: data}})
	var report scenemodel.ExportReport
	doc, err := gltf.Load(exportBytes(t, built, scenemodel.ExportOptions{Physics: true, Report: &report}), nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	phys, err := doc.PhysicsRigidBodies()
	if err != nil || phys == nil {
		t.Fatalf("PhysicsRigidBodies = %v, %v", phys, err)
	}
	if !slices.ContainsFunc(phys.Nodes, func(np gltf.NodePhysics) bool { return np.Collider != nil }) {
		t.Fatalf("no node has a collider, want the hero body's default box")
	}
	if slices.ContainsFunc(report.Skipped, func(s scenemodel.ExportSkipped) bool { return s.Kind == "physics_collider" && s.Target == "hero" }) {
		t.Fatalf("Skipped = %+v, want no physics_collider for hero", report.Skipped)
	}
}
