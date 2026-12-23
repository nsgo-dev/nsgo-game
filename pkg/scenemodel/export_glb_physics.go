package scenemodel

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// defaultMotorDriveDamping is written on velocity-only KHR_physics_rigid_bodies drives derived from sceneformat motors, which specify velocityTarget and maxForce without a damping field; in KHR_physics_rigid_bodies a zero damping exerts zero force.
const defaultMotorDriveDamping float32 = 1

type exportGLTFImplicitShapes struct {
	Shapes []exportGLTFImplicitShape `json:"shapes"`
}

type exportGLTFImplicitShape struct {
	Name     string                      `json:"name,omitempty"`
	Type     gltf.ImplicitShapeType      `json:"type"`
	Sphere   *exportGLTFImplicitSphere   `json:"sphere,omitempty"`
	Box      *exportGLTFImplicitBox      `json:"box,omitempty"`
	Capsule  *exportGLTFImplicitCapsule  `json:"capsule,omitempty"`
	Cylinder *exportGLTFImplicitCylinder `json:"cylinder,omitempty"`
	Plane    *exportGLTFImplicitPlane    `json:"plane,omitempty"`
}

type exportGLTFImplicitSphere struct {
	Radius float32 `json:"radius"`
}

type exportGLTFImplicitBox struct {
	Size [3]float32 `json:"size"`
}

type exportGLTFImplicitCapsule struct {
	Height       float32 `json:"height"`
	RadiusTop    float32 `json:"radiusTop"`
	RadiusBottom float32 `json:"radiusBottom"`
}

type exportGLTFImplicitCylinder struct {
	Height       float32 `json:"height"`
	RadiusTop    float32 `json:"radiusTop"`
	RadiusBottom float32 `json:"radiusBottom"`
}

type exportGLTFImplicitPlane struct {
	SizeX       float32 `json:"sizeX,omitempty"`
	SizeZ       float32 `json:"sizeZ,omitempty"`
	DoubleSided bool    `json:"doubleSided,omitempty"`
}

type exportGLTFPhysicsRoot struct {
	PhysicsMaterials []exportGLTFPhysicsMaterial `json:"physicsMaterials,omitempty"`
	CollisionFilters []exportGLTFPhysicsFilter   `json:"collisionFilters,omitempty"`
	PhysicsJoints    []exportGLTFPhysicsJoint    `json:"physicsJoints,omitempty"`
}

type exportGLTFPhysicsMaterial struct {
	Name               string              `json:"name,omitempty"`
	StaticFriction     *float32            `json:"staticFriction,omitempty"`
	DynamicFriction    *float32            `json:"dynamicFriction,omitempty"`
	Restitution        *float32            `json:"restitution,omitempty"`
	FrictionCombine    gltf.PhysicsCombine `json:"frictionCombine,omitempty"`
	RestitutionCombine gltf.PhysicsCombine `json:"restitutionCombine,omitempty"`
}

type exportGLTFPhysicsFilter struct {
	Name                  string   `json:"name,omitempty"`
	CollisionSystems      []string `json:"collisionSystems,omitempty"`
	CollideWithSystems    []string `json:"collideWithSystems,omitempty"`
	NotCollideWithSystems []string `json:"notCollideWithSystems,omitempty"`
}

type exportGLTFPhysicsJoint struct {
	Name   string                   `json:"name,omitempty"`
	Limits []exportGLTFPhysicsLimit `json:"limits,omitempty"`
	Drives []exportGLTFPhysicsDrive `json:"drives,omitempty"`
}

type exportGLTFPhysicsLimit struct {
	LinearAxes  []int    `json:"linearAxes,omitempty"`
	AngularAxes []int    `json:"angularAxes,omitempty"`
	Min         *float32 `json:"min,omitempty"`
	Max         *float32 `json:"max,omitempty"`
	Stiffness   *float32 `json:"stiffness,omitempty"`
	Damping     *float32 `json:"damping,omitempty"`
}

type exportGLTFPhysicsDrive struct {
	Type           gltf.PhysicsDriveType `json:"type"`
	Mode           gltf.PhysicsDriveMode `json:"mode"`
	Axis           int                   `json:"axis"`
	MaxForce       *float32              `json:"maxForce,omitempty"`
	PositionTarget *float32              `json:"positionTarget,omitempty"`
	VelocityTarget *float32              `json:"velocityTarget,omitempty"`
	Stiffness      *float32              `json:"stiffness,omitempty"`
	Damping        *float32              `json:"damping,omitempty"`
}

type exportGLTFNodePhysics struct {
	Motion   *exportGLTFPhysicsMotion    `json:"motion,omitempty"`
	Collider *exportGLTFPhysicsCollider  `json:"collider,omitempty"`
	Trigger  *exportGLTFPhysicsTrigger   `json:"trigger,omitempty"`
	Joint    *exportGLTFPhysicsNodeJoint `json:"joint,omitempty"`
}

type exportGLTFPhysicsMotion struct {
	IsKinematic        bool        `json:"isKinematic,omitempty"`
	Mass               *float32    `json:"mass,omitempty"`
	CenterOfMass       *[3]float32 `json:"centerOfMass,omitempty"`
	InertiaDiagonal    *[3]float32 `json:"inertiaDiagonal,omitempty"`
	InertiaOrientation *[4]float32 `json:"inertiaOrientation,omitempty"`
	LinearVelocity     *[3]float32 `json:"linearVelocity,omitempty"`
	AngularVelocity    *[3]float32 `json:"angularVelocity,omitempty"`
	GravityFactor      *float32    `json:"gravityFactor,omitempty"`
}

type exportGLTFPhysicsGeometry struct {
	Shape      *int `json:"shape,omitempty"`
	Mesh       *int `json:"mesh,omitempty"`
	Node       *int `json:"node,omitempty"`
	ConvexHull bool `json:"convexHull,omitempty"`
}

type exportGLTFPhysicsCollider struct {
	Geometry        exportGLTFPhysicsGeometry `json:"geometry"`
	PhysicsMaterial *int                      `json:"physicsMaterial,omitempty"`
	CollisionFilter *int                      `json:"collisionFilter,omitempty"`
}

type exportGLTFPhysicsTrigger struct {
	Geometry        *exportGLTFPhysicsGeometry `json:"geometry,omitempty"`
	Nodes           []int                      `json:"nodes,omitempty"`
	CollisionFilter *int                       `json:"collisionFilter,omitempty"`
}

type exportGLTFPhysicsNodeJoint struct {
	ConnectedNode   int  `json:"connectedNode"`
	Joint           int  `json:"joint"`
	EnableCollision bool `json:"enableCollision,omitempty"`
}

type exportPhysicsGeomPart struct {
	geom  exportGLTFPhysicsGeometry
	pos   math3d.Vec3
	rot   math3d.Quat
	scale math3d.Vec3
}

type glbPhysicsExporter struct {
	shapes    []exportGLTFImplicitShape
	materials []exportGLTFPhysicsMaterial
	filters   []exportGLTFPhysicsFilter
	joints    []exportGLTFPhysicsJoint

	shapeCache  map[string]int
	matCache    map[string]int
	filterCache map[string]int
	nodePhys    map[int]*exportGLTFNodePhysics
}

func newGLBPhysicsExporter() *glbPhysicsExporter {
	return &glbPhysicsExporter{
		shapeCache:  make(map[string]int),
		matCache:    make(map[string]int),
		filterCache: make(map[string]int),
		nodePhys:    make(map[int]*exportGLTFNodePhysics),
	}
}

func (p *glbPhysicsExporter) hasRootData() bool {
	return len(p.materials) > 0 || len(p.filters) > 0 || len(p.joints) > 0
}

func (p *glbPhysicsExporter) rootExtension() exportGLTFPhysicsRoot {
	return exportGLTFPhysicsRoot{
		PhysicsMaterials: p.materials,
		CollisionFilters: p.filters,
		PhysicsJoints:    p.joints,
	}
}

func (p *glbPhysicsExporter) addShape(s exportGLTFImplicitShape) int {
	b, _ := json.Marshal(s)
	key := string(b)
	if idx, ok := p.shapeCache[key]; ok {
		return idx
	}
	idx := len(p.shapes)
	p.shapes = append(p.shapes, s)
	p.shapeCache[key] = idx
	return idx
}

func (p *glbPhysicsExporter) addMaterial(m exportGLTFPhysicsMaterial) int {
	b, _ := json.Marshal(m)
	key := string(b)
	if idx, ok := p.matCache[key]; ok {
		return idx
	}
	idx := len(p.materials)
	p.materials = append(p.materials, m)
	p.matCache[key] = idx
	return idx
}

func (p *glbPhysicsExporter) addFilter(f exportGLTFPhysicsFilter) int {
	b, _ := json.Marshal(f)
	key := string(b)
	if idx, ok := p.filterCache[key]; ok {
		return idx
	}
	idx := len(p.filters)
	p.filters = append(p.filters, f)
	p.filterCache[key] = idx
	return idx
}

func (p *glbPhysicsExporter) addJoint(j exportGLTFPhysicsJoint) int {
	idx := len(p.joints)
	p.joints = append(p.joints, j)
	return idx
}

func (p *glbPhysicsExporter) nodeEntry(nodeIdx int) *exportGLTFNodePhysics {
	np, ok := p.nodePhys[nodeIdx]
	if !ok {
		np = &exportGLTFNodePhysics{}
		p.nodePhys[nodeIdx] = np
	}
	return np
}

var (
	exportPhysicsRegOnce sync.Once
	exportPhysicsReg     *sceneformat.ComponentRegistry
)

func getExportPhysicsReg() *sceneformat.ComponentRegistry {
	exportPhysicsRegOnce.Do(func() {
		exportPhysicsReg = sceneformat.NewComponentRegistry()
		if err := sceneformat.RegisterPhysicsComponents(exportPhysicsReg); err != nil {
			panic(err)
		}
	})
	return exportPhysicsReg
}

func (e *glbExporter) orderedPhysicsObjectIDs() []string {
	if len(e.built.objectOrder) > 0 {
		return e.built.objectOrder
	}
	nodes := orderedMapNodes(e.built.Objects)
	ids := make([]string, 0, len(nodes))
	for _, n := range nodes {
		if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok && o != nil {
			ids = append(ids, o.ID)
		}
	}
	return ids
}

func objectRefID(v any) string {
	switch r := v.(type) {
	case string:
		return r
	case sceneformat.ObjectRef:
		return r.ID
	default:
		return ""
	}
}

// preparePhysicsNodes marks nodes with 3D physics components (and bodies referenced by joints) as required so they are exported even when they draw no mesh.
func (e *glbExporter) preparePhysicsNodes(required *[]*scene3d.Node) {
	mark := func(n *scene3d.Node) {
		if n == nil || !e.nodeIncluded(n) || e.requiredNodes[n] {
			return
		}
		e.requiredNodes[n] = true
		*required = append(*required, n)
	}
	for _, id := range e.orderedPhysicsObjectIDs() {
		n := e.built.Objects[id]
		if n == nil || !e.nodeIncluded(n) {
			continue
		}
		o, _ := n.UserData.(*sceneformat.ObjectDoc)
		if o == nil || len(o.Components) == 0 {
			continue
		}
		_, hasBody := o.Components[sceneformat.Body3DComponentName]
		_, hasCol := o.Components[sceneformat.Collider3DComponentName]
		_, hasTrig := o.Components[sceneformat.Trigger3DComponentName]
		rawJoint, hasJoint := o.Components[sceneformat.Joint3DComponentName]
		if hasBody || hasCol || hasTrig {
			mark(n)
		}
		if hasJoint {
			if jm, ok := rawJoint.(map[string]any); ok {
				bodyA := objectRefID(jm["bodyA"])
				bodyB := objectRefID(jm["bodyB"])
				if bodyA == "" {
					bodyA = id
				}
				mark(e.built.Objects[bodyA])
				if bodyB != "" {
					mark(e.built.Objects[bodyB])
				}
			}
		}
	}
}

func (e *glbExporter) exportPhysics() error {
	if !e.opts.Physics {
		return nil
	}
	pe := newGLBPhysicsExporter()
	reg := getExportPhysicsReg()

	type pendingJoint struct {
		id  string
		doc *sceneformat.ObjectDoc
		n   *scene3d.Node
	}
	var joints []pendingJoint

	for _, id := range e.orderedPhysicsObjectIDs() {
		n := e.built.Objects[id]
		if n == nil || !e.nodeIncluded(n) {
			continue
		}
		o, _ := n.UserData.(*sceneformat.ObjectDoc)
		if o == nil || len(o.Components) == 0 {
			continue
		}
		if _, hasIgnore := o.Components[sceneformat.CollisionIgnore3DComponentName]; hasIgnore {
			e.addSkip("physics_collision_ignore", id, "collisionIgnore3d has no KHR_physics_rigid_bodies equivalent")
		}
		_, hasBody := o.Components[sceneformat.Body3DComponentName]
		_, hasCol := o.Components[sceneformat.Collider3DComponentName]
		_, hasTrig := o.Components[sceneformat.Trigger3DComponentName]
		if hasBody || hasCol || hasTrig {
			nodeIdx, ok := e.nodeIndex[n]
			if ok {
				if err := e.exportObjectPhysics(pe, reg, o, n, nodeIdx); err != nil {
					return err
				}
			}
		}
		if _, hasJoint := o.Components[sceneformat.Joint3DComponentName]; hasJoint {
			joints = append(joints, pendingJoint{id: id, doc: o, n: n})
		}
	}

	for _, pj := range joints {
		if err := e.exportJointPhysics(pe, reg, pj.doc, pj.n); err != nil {
			return err
		}
	}

	// Prune any empty node entries that were created without attaching anything.
	for idx, np := range pe.nodePhys {
		if np.Motion == nil && np.Collider == nil && np.Trigger == nil && np.Joint == nil {
			delete(pe.nodePhys, idx)
		}
	}

	if len(pe.nodePhys) == 0 && len(pe.shapes) == 0 && !pe.hasRootData() {
		return nil
	}

	e.physics = pe
	if len(pe.nodePhys) > 0 || pe.hasRootData() {
		e.extUsed[gltf.ExtPhysicsRigidBodies] = true
	}
	if len(pe.shapes) > 0 {
		e.extUsed[gltf.ExtImplicitShapes] = true
	}

	// Attach node extensions in deterministic node-index order.
	nodeIndices := make([]int, 0, len(pe.nodePhys))
	for idx := range pe.nodePhys {
		nodeIndices = append(nodeIndices, idx)
	}
	slices.Sort(nodeIndices)
	for _, idx := range nodeIndices {
		e.nodes[idx].Extensions = withExtension(e.nodes[idx].Extensions, gltf.ExtPhysicsRigidBodies, pe.nodePhys[idx])
	}
	return nil
}

func (e *glbExporter) exportObjectPhysics(pe *glbPhysicsExporter, reg *sceneformat.ComponentRegistry, o *sceneformat.ObjectDoc, n *scene3d.Node, nodeIdx int) error {
	rawBody, hasBody := o.Components[sceneformat.Body3DComponentName]
	rawCol, hasCol := o.Components[sceneformat.Collider3DComponentName]
	rawTrig, hasTrig := o.Components[sceneformat.Trigger3DComponentName]

	if hasTrig {
		rawTrigMap, err := asComponentMap(rawTrig)
		if err != nil {
			return fmt.Errorf("scenemodel: object %q trigger3d: %w", o.ID, err)
		}
		trigResolved, err := reg.Resolve(sceneformat.Trigger3DComponentName, rawTrigMap)
		if err != nil {
			return fmt.Errorf("scenemodel: object %q trigger3d: %w", o.ID, err)
		}
		e.recordSkippedTriggerAreaProps(o.ID, trigResolved)
		trigFilter := buildFilterFromResolved(trigResolved, nil)
		if err := e.exportColliderOrTrigger(pe, o, n, nodeIdx, trigResolved, true, nil, lazyFilter(pe, trigFilter), "_trigger"); err != nil {
			return err
		}
	}

	if !hasBody && !hasCol {
		return nil
	}

	var bodyResolved map[string]any
	var rawBodyMap map[string]any
	kind := "static"
	if hasBody {
		var err error
		rawBodyMap, err = asComponentMap(rawBody)
		if err != nil {
			return fmt.Errorf("scenemodel: object %q body3d: %w", o.ID, err)
		}
		bodyResolved, err = reg.Resolve(sceneformat.Body3DComponentName, rawBodyMap)
		if err != nil {
			return fmt.Errorf("scenemodel: object %q body3d: %w", o.ID, err)
		}
		kind = bodyResolved["kind"].(string)
	} else {
		bodyResolved, _ = reg.Resolve(sceneformat.Body3DComponentName, map[string]any{"kind": "static"})
	}

	var colResolved map[string]any
	if hasCol {
		rawColMap, err := asComponentMap(rawCol)
		if err != nil {
			return fmt.Errorf("scenemodel: object %q collider3d: %w", o.ID, err)
		}
		colResolved, err = reg.Resolve(sceneformat.Collider3DComponentName, rawColMap)
		if err != nil {
			return fmt.Errorf("scenemodel: object %q collider3d: %w", o.ID, err)
		}
	} else {
		colResolved, _ = reg.Resolve(sceneformat.Collider3DComponentName, nil)
	}

	if hasBody {
		e.recordSkippedBodyProps(o.ID, bodyResolved, rawBodyMap)
	}

	// Export motion for dynamic and kinematic bodies.
	if kind == "dynamic" || kind == "kinematic" {
		motion, err := buildExportPhysicsMotion(kind, bodyResolved)
		if err != nil {
			return fmt.Errorf("scenemodel: object %q body3d: %w", o.ID, err)
		}
		pe.nodeEntry(nodeIdx).Motion = motion
	}

	// Prepare physics material and collision filter lazily so triggers and skipped colliders never leave orphaned root entries.
	var getMat func() (*int, error)
	if hasBody {
		var resolvedMatIdx *int
		var resolvedMat bool
		getMat = func() (*int, error) {
			if !resolvedMat {
				resolvedMat = true
				mat, err := e.buildPhysicsMaterial(o.ID, bodyResolved, rawBodyMap)
				if err != nil {
					return nil, err
				}
				idx := pe.addMaterial(mat)
				resolvedMatIdx = &idx
			}
			return resolvedMatIdx, nil
		}
	}
	colFilter := buildFilterFromResolved(colResolved, bodyResolved)

	// Without collider3d, sceneformat builds the body's shape from the model's glTF collider nodes (body3d.modelColliders) rather than the default box, and those shapes have no implicit-shape equivalent here.
	if !hasCol && hasBody && bodyResolved["modelColliders"].(bool) && e.modelHasColliderNodes(o) {
		e.addSkip("physics_collider", o.ID, "model collider nodes (body3d.modelColliders) are not exported")
		return nil
	}

	isTrigger := (hasCol && colResolved["isTrigger"].(bool)) || kind == "trigger"
	return e.exportColliderOrTrigger(pe, o, n, nodeIdx, colResolved, isTrigger, getMat, lazyFilter(pe, colFilter), "_collider")
}

func lazyFilter(pe *glbPhysicsExporter, f *exportGLTFPhysicsFilter) func() *int {
	if f == nil {
		return nil
	}
	var cached *int
	return func() *int {
		if cached == nil {
			idx := pe.addFilter(*f)
			cached = &idx
		}
		return cached
	}
}

func (e *glbExporter) recordSkippedBodyProps(objID string, resolved, rawMap map[string]any) {
	if _, ok := rawMap["linearDamping"]; ok {
		e.addSkip("physics_property", objID, "linearDamping has no KHR_physics_rigid_bodies equivalent")
	}
	if _, ok := rawMap["angularDamping"]; ok {
		e.addSkip("physics_property", objID, "angularDamping has no KHR_physics_rigid_bodies equivalent")
	}
	if resolved["lockRotation"].(bool) {
		e.addSkip("physics_property", objID, "lockRotation has no KHR_physics_rigid_bodies equivalent")
	}
	for _, k := range []string{"lockLinearX", "lockLinearY", "lockLinearZ", "lockAngularX", "lockAngularY", "lockAngularZ"} {
		if resolved[k].(bool) {
			e.addSkip("physics_property", objID, k+" has no KHR_physics_rigid_bodies equivalent")
		}
	}
	if resolved["bullet"].(bool) {
		e.addSkip("physics_property", objID, "bullet CCD has no KHR_physics_rigid_bodies equivalent")
	}
	if !resolved["allowSleep"].(bool) {
		e.addSkip("physics_property", objID, "allowSleep has no KHR_physics_rigid_bodies equivalent")
	}
	if resolved["surfaceVelX"].(float64) != 0 || resolved["surfaceVelY"].(float64) != 0 || resolved["surfaceVelZ"].(float64) != 0 {
		e.addSkip("physics_property", objID, "surfaceVel has no KHR_physics_rigid_bodies equivalent")
	}
	if resolved["surfaceAngVx"].(float64) != 0 || resolved["surfaceAngVy"].(float64) != 0 || resolved["surfaceAngVz"].(float64) != 0 {
		e.addSkip("physics_property", objID, "surfaceAngVel has no KHR_physics_rigid_bodies equivalent")
	}
}

func (e *glbExporter) recordSkippedTriggerAreaProps(objID string, resolved map[string]any) {
	if m, _ := resolved["gravityMode"].(string); m != "" && m != "none" {
		e.addSkip("physics_property", objID, "trigger3d gravityMode has no KHR_physics_rigid_bodies equivalent")
	}
	if m, _ := resolved["linearDampingMode"].(string); m != "" && m != "none" {
		e.addSkip("physics_property", objID, "trigger3d linearDampingMode has no KHR_physics_rigid_bodies equivalent")
	}
	if m, _ := resolved["angularDampingMode"].(string); m != "" && m != "none" {
		e.addSkip("physics_property", objID, "trigger3d angularDampingMode has no KHR_physics_rigid_bodies equivalent")
	}
	if d, _ := resolved["fluidDensity"].(float64); d > 0 {
		e.addSkip("physics_property", objID, "trigger3d fluidDensity has no KHR_physics_rigid_bodies equivalent")
	}
}

func finiteVec3From64(name string, v [3]float64) ([3]float32, error) {
	out := [3]float32{cleanFloat32(float32(v[0])), cleanFloat32(float32(v[1])), cleanFloat32(float32(v[2]))}
	if !isFinite(out[0]) || !isFinite(out[1]) || !isFinite(out[2]) {
		return [3]float32{}, fmt.Errorf("%s %v must be finite", name, v)
	}
	return out, nil
}

func buildExportPhysicsMotion(kind string, resolved map[string]any) (*exportGLTFPhysicsMotion, error) {
	m := &exportGLTFPhysicsMotion{}
	if kind == "kinematic" {
		m.IsKinematic = true
	} else {
		mass := cleanFloat32(float32(resolved["mass"].(float64)))
		if !isFinite(mass) || mass < 0 {
			return nil, fmt.Errorf("mass %v must be finite and >= 0", mass)
		}
		m.Mass = &mass

		com := resolved["centerOfMass"].([3]float64)
		if com != ([3]float64{}) {
			v, err := finiteVec3From64("centerOfMass", com)
			if err != nil {
				return nil, err
			}
			m.CenterOfMass = &v
		}
		inertia := resolved["inertia"].([3]float64)
		if inertia != ([3]float64{}) {
			v, err := finiteVec3From64("inertia", inertia)
			if err != nil {
				return nil, err
			}
			if v[0] < 0 || v[1] < 0 || v[2] < 0 {
				return nil, fmt.Errorf("inertia %v must be >= 0", v)
			}
			m.InertiaDiagonal = &v
		}
		irot := resolved["inertiaRotation"].([3]float64)
		if irot != ([3]float64{}) {
			ir, err := finiteVec3From64("inertiaRotation", irot)
			if err != nil {
				return nil, err
			}
			q := eulerXYZToMathQuat(ir[0], ir[1], ir[2])
			qv := [4]float32{cleanFloat32(q.X), cleanFloat32(q.Y), cleanFloat32(q.Z), cleanFloat32(q.W)}
			m.InertiaOrientation = &qv
		}
		gs := cleanFloat32(float32(resolved["gravityScale"].(float64)))
		if !isFinite(gs) {
			return nil, fmt.Errorf("gravityScale %v must be finite", gs)
		}
		if gs != 1 {
			m.GravityFactor = &gs
		}
	}

	linVel, err := finiteVec3From64("linearVelocity", [3]float64{
		resolved["vx"].(float64),
		resolved["vy"].(float64),
		resolved["vz"].(float64),
	})
	if err != nil {
		return nil, err
	}
	if linVel != ([3]float32{}) {
		m.LinearVelocity = &linVel
	}
	angVel, err := finiteVec3From64("angularVelocity", [3]float64{
		resolved["angVx"].(float64),
		resolved["angVy"].(float64),
		resolved["angVz"].(float64),
	})
	if err != nil {
		return nil, err
	}
	if angVel != ([3]float32{}) {
		m.AngularVelocity = &angVel
	}
	return m, nil
}

func (e *glbExporter) buildPhysicsMaterial(objID string, bodyResolved, rawBodyMap map[string]any) (exportGLTFPhysicsMaterial, error) {
	friction := cleanFloat32(float32(bodyResolved["friction"].(float64)))
	restitution := cleanFloat32(float32(bodyResolved["restitution"].(float64)))
	if !isFinite(friction) || friction < 0 {
		return exportGLTFPhysicsMaterial{}, fmt.Errorf("scenemodel: object %q body3d friction %v must be finite and >= 0", objID, friction)
	}
	if !isFinite(restitution) || restitution < 0 {
		return exportGLTFPhysicsMaterial{}, fmt.Errorf("scenemodel: object %q body3d restitution %v must be finite and >= 0", objID, restitution)
	}
	staticFriction := friction
	var frictionCombine, restitutionCombine gltf.PhysicsCombine
	var name string

	matPath, _ := bodyResolved["physicsMaterial"].(string)
	if matPath == "" {
		matPath, _ = bodyResolved["material"].(string)
	}
	if matPath != "" {
		var pm *resource.PhysicsMaterial
		if pmr, ok := e.built.models.(sceneformat.PhysicsMaterialResolver); ok {
			var err error
			pm, err = pmr.PhysicsMaterial(matPath)
			if err != nil {
				e.addSkip("physics_material", objID, fmt.Sprintf("could not load physics material %q: %v", matPath, err))
			}
		} else {
			e.addSkip("physics_material", objID, fmt.Sprintf("physics material %q requires a PhysicsMaterialResolver", matPath))
		}
		if pm != nil {
			name = pm.Name
			if name == "" {
				name = matPath
			}
			if _, ok := rawBodyMap["friction"]; !ok && pm.Friction != nil {
				friction = cleanFloat32(*pm.Friction)
				staticFriction = friction
			}
			if _, ok := rawBodyMap["restitution"]; !ok && pm.Restitution != nil {
				restitution = cleanFloat32(*pm.Restitution)
			}
			if pm.StaticFriction != nil {
				staticFriction = cleanFloat32(*pm.StaticFriction)
			}
			frictionCombine = mapCombineMode(pm.FrictionCombine)
			restitutionCombine = mapCombineMode(pm.RestitutionCombine)
		}
	}

	return exportGLTFPhysicsMaterial{
		Name:               name,
		StaticFriction:     &staticFriction,
		DynamicFriction:    &friction,
		Restitution:        &restitution,
		FrictionCombine:    frictionCombine,
		RestitutionCombine: restitutionCombine,
	}, nil
}

func mapCombineMode(mode string) gltf.PhysicsCombine {
	switch mode {
	case "average":
		return gltf.PhysicsCombineAverage
	case "min":
		return gltf.PhysicsCombineMinimum
	case "max":
		return gltf.PhysicsCombineMaximum
	case "multiply":
		return gltf.PhysicsCombineMultiply
	default:
		return ""
	}
}

// buildFilterFromResolved matches sceneformat.resolveBodyAndColliderLayerMask3D: primary (collider3d/trigger3d) takes precedence over fallback (body3d).
func buildFilterFromResolved(primary, fallback map[string]any) *exportGLTFPhysicsFilter {
	layer, _ := primary["layer"].(string)
	mask, _ := primary["mask"].([]string)
	if fallback != nil {
		if layer == "" {
			if bodyLayer, _ := fallback["layer"].(string); bodyLayer != "" {
				layer = bodyLayer
			}
		}
		if len(mask) == 0 {
			if bodyMask, _ := fallback["mask"].([]string); len(bodyMask) > 0 {
				mask = bodyMask
			}
		}
	}
	if layer == "" && len(mask) == 0 {
		return nil
	}
	f := &exportGLTFPhysicsFilter{}
	if layer != "" {
		f.CollisionSystems = []string{layer}
	}
	if len(mask) > 0 {
		f.CollideWithSystems = slices.Clone(mask)
	}
	return f
}

func finiteColliderPose(objID string, resolved map[string]any) (math3d.Vec3, math3d.Quat, error) {
	off, err := finiteVec3From64("offset", [3]float64{
		resolved["offsetX"].(float64),
		resolved["offsetY"].(float64),
		resolved["offsetZ"].(float64),
	})
	if err != nil {
		return math3d.Vec3{}, math3d.Quat{}, fmt.Errorf("scenemodel: object %q collider %w", objID, err)
	}
	rotE, err := finiteVec3From64("rotation", [3]float64{
		resolved["rotX"].(float64),
		resolved["rotY"].(float64),
		resolved["rotZ"].(float64),
	})
	if err != nil {
		return math3d.Vec3{}, math3d.Quat{}, fmt.Errorf("scenemodel: object %q collider %w", objID, err)
	}
	return math3d.Vec3{X: off[0], Y: off[1], Z: off[2]}, eulerXYZToMathQuat(rotE[0], rotE[1], rotE[2]), nil
}

func (e *glbExporter) exportColliderOrTrigger(pe *glbPhysicsExporter, o *sceneformat.ObjectDoc, objNode *scene3d.Node, nodeIdx int, resolved map[string]any, isTrigger bool, getMat func() (*int, error), getFilter func() *int, suffix string) error {
	baseOffset, baseRot, err := finiteColliderPose(o.ID, resolved)
	if err != nil {
		return err
	}

	attachParts := func(parts []exportPhysicsGeomPart, entryPos math3d.Vec3, entryRot math3d.Quat, entryTrigger bool, forceChild bool, namePrefix string) error {
		for pi, part := range parts {
			pos := entryPos.Add(entryRot.RotateVec3(part.pos))
			rot := entryRot.Mul(part.rot).Norm()
			scale := part.scale
			if scale == (math3d.Vec3{}) {
				scale = math3d.Vec3One()
			}
			needsChild := forceChild || len(parts) > 1 || pos != (math3d.Vec3{}) || !isIdentityQuat(rot) || !isUnitScale(scale) ||
				(entryTrigger && pe.nodeEntry(nodeIdx).Trigger != nil) || (!entryTrigger && pe.nodeEntry(nodeIdx).Collider != nil)
			targetIdx := nodeIdx
			if needsChild {
				childName := namePrefix
				if len(parts) > 1 {
					childName = fmt.Sprintf("%s_%d", namePrefix, pi)
				}
				var err error
				targetIdx, err = e.addPhysicsChildNode(nodeIdx, childName, pos, rot, scale)
				if err != nil {
					return err
				}
			}
			var matIdx *int
			if !entryTrigger && getMat != nil {
				var err error
				matIdx, err = getMat()
				if err != nil {
					return err
				}
			}
			var filterIdx *int
			if getFilter != nil {
				filterIdx = getFilter()
			}
			attachGeometryToNode(pe, targetIdx, part.geom, entryTrigger, matIdx, filterIdx)
		}
		return nil
	}

	// Compound collider3d.shapes.
	if entries, _ := resolved["shapes"].([]map[string]any); len(entries) > 0 {
		for i, entry := range entries {
			entryOffset, entryRot, err := finiteColliderPose(o.ID, entry)
			if err != nil {
				return err
			}
			composedPos := baseOffset.Add(baseRot.RotateVec3(entryOffset))
			composedRot := baseRot.Mul(entryRot).Norm()
			entryTrigger := isTrigger
			if et, ok := entry["isTrigger"].(bool); ok && et {
				entryTrigger = true
			}
			parts, err := e.buildPhysicsGeometry(pe, o, objNode, nodeIdx, entry)
			if err != nil {
				return err
			}
			if len(parts) == 0 {
				continue
			}
			childPrefix := fmt.Sprintf("%s%s_%d", o.ID, suffix, i)
			if err := attachParts(parts, composedPos, composedRot, entryTrigger, len(entries) > 1, childPrefix); err != nil {
				return err
			}
		}
		return nil
	}

	parts, err := e.buildPhysicsGeometry(pe, o, objNode, nodeIdx, resolved)
	if err != nil {
		return err
	}
	if len(parts) == 0 {
		return nil
	}
	return attachParts(parts, baseOffset, baseRot, isTrigger, false, o.ID+suffix)
}

func attachGeometryToNode(pe *glbPhysicsExporter, nodeIdx int, geom exportGLTFPhysicsGeometry, isTrigger bool, matIdx, filterIdx *int) {
	np := pe.nodeEntry(nodeIdx)
	if isTrigger {
		g := geom
		np.Trigger = &exportGLTFPhysicsTrigger{
			Geometry:        &g,
			CollisionFilter: filterIdx,
		}
		return
	}
	np.Collider = &exportGLTFPhysicsCollider{
		Geometry:        geom,
		PhysicsMaterial: matIdx,
		CollisionFilter: filterIdx,
	}
}

func (e *glbExporter) buildPhysicsGeometry(pe *glbPhysicsExporter, o *sceneformat.ObjectDoc, objNode *scene3d.Node, nodeIdx int, resolved map[string]any) ([]exportPhysicsGeomPart, error) {
	shapeKind, _ := resolved["shape"].(string)
	if shapeKind == "" {
		shapeKind = "box"
	}
	single := func(g exportGLTFPhysicsGeometry, offsetY float32) []exportPhysicsGeomPart {
		return []exportPhysicsGeomPart{{
			geom:  g,
			pos:   math3d.Vec3{Y: offsetY},
			rot:   math3d.QuatIdentity(),
			scale: math3d.Vec3One(),
		}}
	}

	switch shapeKind {
	case "box":
		w := cleanFloat32(float32(resolved["width"].(float64)))
		h := cleanFloat32(float32(resolved["height"].(float64)))
		d := cleanFloat32(float32(resolved["depth"].(float64)))
		if !isFinite(w) || !isFinite(h) || !isFinite(d) || w <= 0 || h <= 0 || d <= 0 {
			return nil, fmt.Errorf("scenemodel: object %q box collider dimensions must be finite and positive", o.ID)
		}
		idx := pe.addShape(exportGLTFImplicitShape{
			Type: gltf.ImplicitBox,
			Box:  &exportGLTFImplicitBox{Size: [3]float32{w, h, d}},
		})
		return single(exportGLTFPhysicsGeometry{Shape: &idx}, 0), nil

	case "sphere":
		r := cleanFloat32(float32(resolved["radius"].(float64)))
		if !isFinite(r) || r <= 0 {
			return nil, fmt.Errorf("scenemodel: object %q sphere collider radius must be finite and positive", o.ID)
		}
		idx := pe.addShape(exportGLTFImplicitShape{
			Type:   gltf.ImplicitSphere,
			Sphere: &exportGLTFImplicitSphere{Radius: r},
		})
		return single(exportGLTFPhysicsGeometry{Shape: &idx}, 0), nil

	case "capsule":
		r := cleanFloat32(float32(resolved["radius"].(float64)))
		totalH := cleanFloat32(float32(resolved["height"].(float64)))
		if !isFinite(r) || !isFinite(totalH) || r <= 0 {
			return nil, fmt.Errorf("scenemodel: object %q capsule collider radius and height must be finite and radius positive", o.ID)
		}
		segH := cleanFloat32(totalH - 2*r)
		if segH <= 0 {
			// Degenerate capsule where caps overlap reduces to a sphere.
			idx := pe.addShape(exportGLTFImplicitShape{
				Type:   gltf.ImplicitSphere,
				Sphere: &exportGLTFImplicitSphere{Radius: r},
			})
			return single(exportGLTFPhysicsGeometry{Shape: &idx}, 0), nil
		}
		idx := pe.addShape(exportGLTFImplicitShape{
			Type: gltf.ImplicitCapsule,
			Capsule: &exportGLTFImplicitCapsule{
				Height:       segH,
				RadiusTop:    r,
				RadiusBottom: r,
			},
		})
		return single(exportGLTFPhysicsGeometry{Shape: &idx}, 0), nil

	case "taperedCapsule":
		rBot := cleanFloat32(float32(resolved["radius"].(float64)))
		rTop := cleanFloat32(float32(resolved["topRadius"].(float64)))
		totalH := cleanFloat32(float32(resolved["height"].(float64)))
		maxR := max(rBot, rTop)
		if !isFinite(rBot) || !isFinite(rTop) || !isFinite(totalH) || rBot < 0 || rTop < 0 || maxR <= 0 {
			return nil, fmt.Errorf("scenemodel: object %q taperedCapsule collider radius and height must be finite and radius positive", o.ID)
		}
		if totalH <= 2*maxR {
			idx := pe.addShape(exportGLTFImplicitShape{
				Type:   gltf.ImplicitSphere,
				Sphere: &exportGLTFImplicitSphere{Radius: maxR},
			})
			return single(exportGLTFPhysicsGeometry{Shape: &idx}, 0), nil
		}
		segH := cleanFloat32(totalH - rBot - rTop)
		midShiftY := cleanFloat32((rBot - rTop) * 0.5)
		idx := pe.addShape(exportGLTFImplicitShape{
			Type: gltf.ImplicitCapsule,
			Capsule: &exportGLTFImplicitCapsule{
				Height:       segH,
				RadiusTop:    rTop,
				RadiusBottom: rBot,
			},
		})
		return single(exportGLTFPhysicsGeometry{Shape: &idx}, midShiftY), nil

	case "cylinder":
		r := cleanFloat32(float32(resolved["radius"].(float64)))
		h := cleanFloat32(float32(resolved["height"].(float64)))
		if !isFinite(r) || !isFinite(h) || r <= 0 || h <= 0 {
			return nil, fmt.Errorf("scenemodel: object %q cylinder collider radius and height must be finite and positive", o.ID)
		}
		idx := pe.addShape(exportGLTFImplicitShape{
			Type: gltf.ImplicitCylinder,
			Cylinder: &exportGLTFImplicitCylinder{
				Height:       h,
				RadiusTop:    r,
				RadiusBottom: r,
			},
		})
		return single(exportGLTFPhysicsGeometry{Shape: &idx}, 0), nil

	case "taperedCylinder":
		rBot := cleanFloat32(float32(resolved["radius"].(float64)))
		rTop := cleanFloat32(float32(resolved["topRadius"].(float64)))
		h := cleanFloat32(float32(resolved["height"].(float64)))
		if !isFinite(rBot) || !isFinite(rTop) || !isFinite(h) || rBot < 0 || rTop < 0 || max(rBot, rTop) <= 0 || h <= 0 {
			return nil, fmt.Errorf("scenemodel: object %q taperedCylinder collider radius and height must be finite and positive", o.ID)
		}
		idx := pe.addShape(exportGLTFImplicitShape{
			Type: gltf.ImplicitCylinder,
			Cylinder: &exportGLTFImplicitCylinder{
				Height:       h,
				RadiusTop:    rTop,
				RadiusBottom: rBot,
			},
		})
		return single(exportGLTFPhysicsGeometry{Shape: &idx}, 0), nil

	case "cone":
		r := cleanFloat32(float32(resolved["radius"].(float64)))
		h := cleanFloat32(float32(resolved["height"].(float64)))
		if !isFinite(r) || !isFinite(h) || r <= 0 || h <= 0 {
			return nil, fmt.Errorf("scenemodel: object %q cone collider radius and height must be finite and positive", o.ID)
		}
		idx := pe.addShape(exportGLTFImplicitShape{
			Type: gltf.ImplicitCylinder,
			Cylinder: &exportGLTFImplicitCylinder{
				Height:       h,
				RadiusTop:    0,
				RadiusBottom: r,
			},
		})
		return single(exportGLTFPhysicsGeometry{Shape: &idx}, 0), nil

	case "convex", "trimesh":
		isConvex := shapeKind == "convex"
		if isConvex {
			if decompose, _ := resolved["decompose"].(bool); decompose {
				e.addSkip("physics_property", o.ID, "convex decompose has no KHR_physics_rigid_bodies equivalent")
			}
			if maxVerts, _ := resolved["maxVertices"].(int); maxVerts > 0 {
				e.addSkip("physics_property", o.ID, "convex maxVertices has no KHR_physics_rigid_bodies equivalent")
			}
		}
		if subNodeName, _ := resolved["node"].(string); subNodeName != "" {
			if parts := e.findModelSubNodeGeometry(o.ID, objNode, subNodeName, isConvex); len(parts) > 0 {
				return parts, nil
			}
			e.addSkip("physics_collider", o.ID, fmt.Sprintf("convex shape node %q has no exported mesh geometry", subNodeName))
			return nil, nil
		}
		if geom, ok := e.resolveNodeMeshGeometry(nodeIdx, isConvex); ok {
			return single(geom, 0), nil
		}
		// Under Flatten, a multi-node model's mesh nodes are root nodes rather than children of nodeIdx.
		if parts := e.findModelMeshParts(o.ID, objNode, isConvex); len(parts) > 0 {
			return parts, nil
		}
		e.addSkip("physics_collider", o.ID, fmt.Sprintf("%s collider has no exported mesh geometry", shapeKind))
		return nil, nil

	case "heightfield":
		e.addSkip("physics_collider", o.ID, "heightfield colliders have no KHR_physics_rigid_bodies equivalent")
		return nil, nil

	default:
		e.addSkip("physics_collider", o.ID, fmt.Sprintf("%s colliders have no KHR_physics_rigid_bodies equivalent", shapeKind))
		return nil, nil
	}
}

func (e *glbExporter) resolveNodeMeshGeometry(nodeIdx int, convexHull bool) (exportGLTFPhysicsGeometry, bool) {
	if e.nodes[nodeIdx].Mesh != nil {
		m := *e.nodes[nodeIdx].Mesh
		return exportGLTFPhysicsGeometry{Mesh: &m, ConvexHull: convexHull}, true
	}
	if meshNodeIdx, ok := e.meshNodeOf[nodeIdx]; ok && e.nodes[meshNodeIdx].Mesh != nil {
		m := *e.nodes[meshNodeIdx].Mesh
		return exportGLTFPhysicsGeometry{Mesh: &m, ConvexHull: convexHull}, true
	}
	if e.gltfNodeSubtreeHasMesh(nodeIdx) {
		n := nodeIdx
		return exportGLTFPhysicsGeometry{Node: &n, ConvexHull: convexHull}, true
	}
	return exportGLTFPhysicsGeometry{}, false
}

func (e *glbExporter) findModelSubNodeGeometry(objID string, objNode *scene3d.Node, subNodeName string, convexHull bool) []exportPhysicsGeomPart {
	m := e.built.Models[objID]
	if m == nil {
		return nil
	}
	for _, sn := range m.Nodes {
		if sn == nil || sn.Name != subNodeName {
			continue
		}
		idx, ok := e.nodeIndex[sn]
		if !ok {
			continue
		}
		geom, ok := e.resolveNodeMeshGeometry(idx, convexHull)
		if !ok {
			continue
		}
		pos, rot, scale := relativeNodeTransform(objNode, sn)
		return []exportPhysicsGeomPart{{geom: geom, pos: pos, rot: rot, scale: scale}}
	}
	return nil
}

// findModelMeshParts collects exported mesh nodes of a multi-node model relative to objNode, used when Flatten detaches model child nodes from objNode.
func (e *glbExporter) findModelMeshParts(objID string, objNode *scene3d.Node, convexHull bool) []exportPhysicsGeomPart {
	m := e.built.Models[objID]
	if m == nil {
		return nil
	}
	var parts []exportPhysicsGeomPart
	seen := make(map[*scene3d.Node]bool)
	for _, sn := range m.Nodes {
		if sn == nil || seen[sn] {
			continue
		}
		seen[sn] = true
		idx, ok := e.nodeIndex[sn]
		if !ok {
			continue
		}
		var meshIdx int
		switch {
		case e.nodes[idx].Mesh != nil:
			meshIdx = *e.nodes[idx].Mesh
		case e.meshNodeOf[idx] > 0 && e.nodes[e.meshNodeOf[idx]].Mesh != nil:
			meshIdx = *e.nodes[e.meshNodeOf[idx]].Mesh
		default:
			continue
		}
		pos, rot, scale := relativeNodeTransform(objNode, sn)
		parts = append(parts, exportPhysicsGeomPart{
			geom:  exportGLTFPhysicsGeometry{Mesh: &meshIdx, ConvexHull: convexHull},
			pos:   pos,
			rot:   rot,
			scale: scale,
		})
	}
	return parts
}

func relativeNodeTransform(parent, child *scene3d.Node) (math3d.Vec3, math3d.Quat, math3d.Vec3) {
	if parent == nil || child == nil || parent == child {
		return math3d.Vec3{}, math3d.QuatIdentity(), math3d.Vec3One()
	}
	var relMat math3d.Mat4
	if inv, ok := parent.WorldMatrix().Inverse(); ok {
		relMat = inv.Mul(child.WorldMatrix())
	} else {
		return math3d.Vec3{}, math3d.QuatIdentity(), math3d.Vec3One()
	}
	if pos, rot, scale, ok := relMat.Decompose(); ok {
		if pos.LenSq() < 1e-10 {
			pos = math3d.Vec3{}
		}
		rot = normalizeExportQuat(rot)
		if isIdentityQuat(rot) {
			rot = math3d.QuatIdentity()
		}
		if isUnitScale(scale) {
			scale = math3d.Vec3One()
		}
		return pos, rot, scale
	}
	pos, rot := relativeAttachmentTransform(parent, child.WorldTransform().Pos, normalizeExportQuat(child.WorldTransform().Rot))
	return pos, rot, math3d.Vec3One()
}

func isUnitScale(s math3d.Vec3) bool {
	return math.Abs(float64(s.X-1)) < 1e-5 && math.Abs(float64(s.Y-1)) < 1e-5 && math.Abs(float64(s.Z-1)) < 1e-5
}

// modelHasColliderNodes reports whether the model o draws has glTF collider nodes (gltf.ParseNodeCollider) that sceneformat builds a body3d's shape from when the object has no collider3d: among the nodes it shows (the modelNode subtree, or every node under the model's scene roots), those under no drawn skin joint, since scenemodel.BuildPhysics makes the others hitboxes and gives the body the default box when no node is left.
func (e *glbExporter) modelHasColliderNodes(o *sceneformat.ObjectDoc) bool {
	if o.Model == "" || o.ModelMesh != "" || e.built.models == nil {
		return false
	}
	doc, err := e.built.models.Model(o.Model)
	if err != nil || doc == nil {
		return false
	}
	isJoint := make(map[int]bool)
	for _, sk := range doc.Skins {
		for _, j := range sk.Joints {
			isJoint[j] = true
		}
	}
	inStack := make([]bool, len(doc.Nodes))
	// underJoint is whether a drawn ancestor of ni is a skin joint; a modelNode selection's root never counts as one, as in sceneformat.
	var walk func(ni int, underJoint, isRoot bool) bool
	walk = func(ni int, underJoint, isRoot bool) bool {
		if ni < 0 || ni >= len(doc.Nodes) || inStack[ni] {
			return false
		}
		inStack[ni] = true
		defer func() { inStack[ni] = false }()
		if !underJoint {
			if _, ok, err := gltf.ParseNodeCollider(doc.Nodes[ni]); ok && err == nil {
				return true
			}
		}
		childUnderJoint := underJoint || (isJoint[ni] && !isRoot)
		for _, c := range doc.Nodes[ni].Children {
			if walk(c, childUnderJoint, false) {
				return true
			}
		}
		return false
	}
	if o.ModelNode != "" {
		for i := range doc.Nodes {
			if doc.Nodes[i].Name == o.ModelNode {
				return walk(i, false, true)
			}
		}
		return false
	}
	si := doc.Scene
	if si < 0 || si >= len(doc.Scenes) {
		si = 0
	}
	var roots []int
	if si < len(doc.Scenes) {
		roots = doc.Scenes[si].Roots
	} else {
		for i := range doc.Nodes {
			if doc.Nodes[i].Parent < 0 {
				roots = append(roots, i)
			}
		}
	}
	for _, r := range roots {
		if walk(r, false, false) {
			return true
		}
	}
	return false
}

func (e *glbExporter) gltfNodeSubtreeHasMesh(nodeIdx int) bool {
	if e.nodes[nodeIdx].Mesh != nil {
		return true
	}
	for _, c := range e.nodes[nodeIdx].Children {
		if e.gltfNodeSubtreeHasMesh(c) {
			return true
		}
	}
	return false
}

func (e *glbExporter) addPhysicsChildNode(parentIdx int, name string, pos math3d.Vec3, rot math3d.Quat, scale math3d.Vec3) (int, error) {
	if scale == (math3d.Vec3{}) {
		scale = math3d.Vec3One()
	}
	gn, err := makeGLTFNode(name, math3d.Transform{Pos: pos, Rot: rot, Scale: scale})
	if err != nil {
		return -1, err
	}
	childIdx := len(e.nodes)
	e.nodes = append(e.nodes, gn)
	e.nodes[parentIdx].Children = append(e.nodes[parentIdx].Children, childIdx)
	return childIdx, nil
}

func (e *glbExporter) addPhysicsRootNode(name string, pos math3d.Vec3, rot math3d.Quat) (int, error) {
	gn, err := makeGLTFNode(name, math3d.Transform{Pos: pos, Rot: rot, Scale: math3d.Vec3One()})
	if err != nil {
		return -1, err
	}
	idx := len(e.nodes)
	e.nodes = append(e.nodes, gn)
	e.rootNodes = append(e.rootNodes, idx)
	return idx, nil
}

func validateJoint3DExportFields(objID string, resolved map[string]any, bodyAID, bodyBID string) error {
	if bodyAID == bodyBID {
		return fmt.Errorf("scenemodel: object %q joint3d: bodyA and bodyB must name different objects (both %q)", objID, bodyAID)
	}
	for _, f := range []string{
		"anchorX", "anchorY", "anchorZ", "axisX", "axisY", "axisZ",
		"min", "max", "limitRestitution", "limitStiffness", "limitDamping",
		"minDistance", "maxDistance", "stiffness", "damping",
		"motorTargetVel", "motorMax", "driveTarget", "driveStiffness", "driveDamping", "driveMax",
		"planeX", "planeY", "planeZ",
		"swingMin1", "swingMax1", "swingMin2", "swingMax2", "minTwist", "maxTwist",
		"breakForce", "breakTorque",
	} {
		v := cleanFloat32(float32(resolved[f].(float64)))
		if !isFinite(v) {
			return fmt.Errorf("scenemodel: object %q joint3d %s must be finite", objID, f)
		}
	}
	for _, f := range []string{"motorTargetVelVec", "driveTargetRot"} {
		if _, err := finiteVec3From64(f, resolved[f].([3]float64)); err != nil {
			return fmt.Errorf("scenemodel: object %q joint3d %w", objID, err)
		}
	}
	if resolved["min"].(float64) > resolved["max"].(float64) {
		return fmt.Errorf("scenemodel: object %q joint3d min (%v) must not exceed max (%v)", objID, resolved["min"], resolved["max"])
	}
	if resolved["minDistance"].(float64) > resolved["maxDistance"].(float64) {
		return fmt.Errorf("scenemodel: object %q joint3d minDistance (%v) must not exceed maxDistance (%v)", objID, resolved["minDistance"], resolved["maxDistance"])
	}
	if resolved["swingMin1"].(float64) > resolved["swingMax1"].(float64) {
		return fmt.Errorf("scenemodel: object %q joint3d swingMin1 (%v) must not exceed swingMax1 (%v)", objID, resolved["swingMin1"], resolved["swingMax1"])
	}
	if resolved["swingMin2"].(float64) > resolved["swingMax2"].(float64) {
		return fmt.Errorf("scenemodel: object %q joint3d swingMin2 (%v) must not exceed swingMax2 (%v)", objID, resolved["swingMin2"], resolved["swingMax2"])
	}
	if resolved["minTwist"].(float64) > resolved["maxTwist"].(float64) {
		return fmt.Errorf("scenemodel: object %q joint3d minTwist (%v) must not exceed maxTwist (%v)", objID, resolved["minTwist"], resolved["maxTwist"])
	}
	if resolved["kind"].(string) == "ball" && resolved["limits"].(bool) && resolved["max"].(float64) < 0 {
		return fmt.Errorf("scenemodel: object %q joint3d ball cone max (%v) must be non-negative", objID, resolved["max"])
	}
	return nil
}

func (e *glbExporter) exportJointPhysics(pe *glbPhysicsExporter, reg *sceneformat.ComponentRegistry, o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	raw := o.Components[sceneformat.Joint3DComponentName]
	rawMap, err := asComponentMap(raw)
	if err != nil {
		return fmt.Errorf("scenemodel: object %q joint3d: %w", o.ID, err)
	}
	resolved, err := reg.Resolve(sceneformat.Joint3DComponentName, rawMap)
	if err != nil {
		return fmt.Errorf("scenemodel: object %q joint3d: %w", o.ID, err)
	}
	kind := resolved["kind"].(string)

	switch kind {
	case "gear", "rackAndPinion", "pulley", "path":
		e.addSkip("physics_joint", o.ID, fmt.Sprintf("%s joints have no KHR_physics_rigid_bodies equivalent", kind))
		return nil
	}

	bodyARef, _ := resolved["bodyA"].(sceneformat.ObjectRef)
	bodyBRef, _ := resolved["bodyB"].(sceneformat.ObjectRef)
	bodyAID := bodyARef.ID
	if bodyAID == "" {
		bodyAID = o.ID
	}
	bodyBID := bodyBRef.ID

	if err := validateJoint3DExportFields(o.ID, resolved, bodyAID, bodyBID); err != nil {
		return err
	}

	nodeAObj := e.built.Objects[bodyAID]
	nodeAIdx, okA := e.nodeIndex[nodeAObj]
	if nodeAObj == nil || !okA {
		e.addSkip("physics_joint", o.ID, fmt.Sprintf("joint bodyA %q is not exported", bodyAID))
		return nil
	}
	var nodeBObj *scene3d.Node
	nodeBIdx := -1
	if bodyBID != "" {
		nodeBObj = e.built.Objects[bodyBID]
		var okB bool
		nodeBIdx, okB = e.nodeIndex[nodeBObj]
		if nodeBObj == nil || !okB {
			e.addSkip("physics_joint", o.ID, fmt.Sprintf("joint bodyB %q is not exported", bodyBID))
			return nil
		}
	}

	if resolved["breakForce"].(float64) > 0 || resolved["breakTorque"].(float64) > 0 {
		e.addSkip("physics_property", o.ID, "breakForce/breakTorque has no KHR_physics_rigid_bodies equivalent")
	}
	if resolved["limitRestitution"].(float64) > 0 && resolved["limitStiffness"].(float64) == 0 {
		e.addSkip("physics_property", o.ID, "limitRestitution has no KHR_physics_rigid_bodies equivalent")
	}

	worldJoint := n.WorldTransform()
	localAnchor := math3d.Vec3{
		X: float32(resolved["anchorX"].(float64)),
		Y: float32(resolved["anchorY"].(float64)),
		Z: float32(resolved["anchorZ"].(float64)),
	}
	worldAnchor := worldJoint.TransformPoint(localAnchor)
	jointWorldRot := normalizeExportQuat(worldJoint.Rot)

	hasAxis := hasRawKey(rawMap, "axisX") || hasRawKey(rawMap, "axisY") || hasRawKey(rawMap, "axisZ")
	localAxis := func(def math3d.Vec3) math3d.Vec3 {
		if !hasAxis {
			return def
		}
		v := math3d.Vec3{
			X: float32(resolved["axisX"].(float64)),
			Y: float32(resolved["axisY"].(float64)),
			Z: float32(resolved["axisZ"].(float64)),
		}
		if v.LenSq() <= 1e-12 {
			return def
		}
		return v.Norm()
	}

	frameLocalRot := math3d.QuatIdentity()
	var limits []exportGLTFPhysicsLimit
	var drives []exportGLTFPhysicsDrive

	limitStiff := cleanFloat32(float32(resolved["limitStiffness"].(float64)))
	limitDamp := cleanFloat32(float32(resolved["limitDamping"].(float64)))
	zero := float32(0)

	addSoftness := func(l *exportGLTFPhysicsLimit, stiff, damp float32) {
		if stiff > 0 {
			s, d := stiff, damp
			l.Stiffness = &s
			if d > 0 {
				l.Damping = &d
			}
		}
	}

	addAxisDrives := func(dType gltf.PhysicsDriveType, axis int) {
		driveStiff := cleanFloat32(float32(resolved["driveStiffness"].(float64)))
		driveDamp := cleanFloat32(float32(resolved["driveDamping"].(float64)))
		driveTarget := cleanFloat32(float32(resolved["driveTarget"].(float64)))
		driveMax := cleanFloat32(float32(resolved["driveMax"].(float64)))
		hasPosDrive := driveStiff > 0 || driveDamp > 0
		if hasPosDrive {
			d := exportGLTFPhysicsDrive{
				Type:           dType,
				Mode:           gltf.PhysicsDriveForce,
				Axis:           axis,
				PositionTarget: &driveTarget,
				Stiffness:      &driveStiff,
				Damping:        &driveDamp,
			}
			if driveMax > 0 {
				d.MaxForce = &driveMax
			}
			drives = append(drives, d)
		}
		motorMax := cleanFloat32(float32(resolved["motorMax"].(float64)))
		if motorMax > 0 {
			if hasPosDrive {
				e.addSkip("physics_property", o.ID, "simultaneous position drive and velocity motor on the same axis cannot both be expressed in KHR_physics_rigid_bodies")
				return
			}
			motorVel := cleanFloat32(float32(resolved["motorTargetVel"].(float64)))
			damp := defaultMotorDriveDamping
			d := exportGLTFPhysicsDrive{
				Type:           dType,
				Mode:           gltf.PhysicsDriveForce,
				Axis:           axis,
				VelocityTarget: &motorVel,
				Damping:        &damp,
				MaxForce:       &motorMax,
			}
			drives = append(drives, d)
		}
	}

	switch kind {
	case "fixed":
		limits = append(limits,
			exportGLTFPhysicsLimit{LinearAxes: []int{0, 1, 2}, Min: &zero, Max: &zero},
			exportGLTFPhysicsLimit{AngularAxes: []int{0, 1, 2}, Min: &zero, Max: &zero},
		)

	case "ball":
		frameLocalRot = quatFromTo(math3d.Vec3{Y: 1}, localAxis(math3d.Vec3{Y: 1}))
		limits = append(limits, exportGLTFPhysicsLimit{LinearAxes: []int{0, 1, 2}, Min: &zero, Max: &zero})
		if resolved["limits"].(bool) {
			coneMax := cleanFloat32(float32(resolved["max"].(float64)))
			l := exportGLTFPhysicsLimit{AngularAxes: []int{0, 2}, Max: &coneMax}
			addSoftness(&l, limitStiff, limitDamp)
			limits = append(limits, l)
		}

	case "hinge":
		frameLocalRot = quatFromTo(math3d.Vec3{Y: 1}, localAxis(math3d.Vec3{Y: 1}))
		limits = append(limits,
			exportGLTFPhysicsLimit{LinearAxes: []int{0, 1, 2}, Min: &zero, Max: &zero},
			exportGLTFPhysicsLimit{AngularAxes: []int{0, 2}, Min: &zero, Max: &zero},
		)
		if resolved["limits"].(bool) {
			lo := cleanFloat32(float32(resolved["min"].(float64)))
			hi := cleanFloat32(float32(resolved["max"].(float64)))
			l := exportGLTFPhysicsLimit{AngularAxes: []int{1}, Min: &lo, Max: &hi}
			addSoftness(&l, limitStiff, limitDamp)
			limits = append(limits, l)
		}
		addAxisDrives(gltf.PhysicsDriveAngular, 1)

	case "slider":
		frameLocalRot = quatFromTo(math3d.Vec3{X: 1}, localAxis(math3d.Vec3{X: 1}))
		limits = append(limits,
			exportGLTFPhysicsLimit{LinearAxes: []int{1, 2}, Min: &zero, Max: &zero},
			exportGLTFPhysicsLimit{AngularAxes: []int{0, 1, 2}, Min: &zero, Max: &zero},
		)
		if resolved["limits"].(bool) {
			lo := cleanFloat32(float32(resolved["min"].(float64)))
			hi := cleanFloat32(float32(resolved["max"].(float64)))
			l := exportGLTFPhysicsLimit{LinearAxes: []int{0}, Min: &lo, Max: &hi}
			addSoftness(&l, limitStiff, limitDamp)
			limits = append(limits, l)
		}
		addAxisDrives(gltf.PhysicsDriveLinear, 0)

	case "distance":
		minD := cleanFloat32(float32(resolved["minDistance"].(float64)))
		maxD := cleanFloat32(float32(resolved["maxDistance"].(float64)))
		l := exportGLTFPhysicsLimit{LinearAxes: []int{0, 1, 2}, Min: &minD, Max: &maxD}
		stiff := cleanFloat32(float32(resolved["stiffness"].(float64)))
		damp := cleanFloat32(float32(resolved["damping"].(float64)))
		addSoftness(&l, stiff, damp)
		limits = append(limits, l)

	case "swingTwist":
		twist := localAxis(math3d.Vec3{Y: 1})
		plane := math3d.Vec3{
			X: float32(resolved["planeX"].(float64)),
			Y: float32(resolved["planeY"].(float64)),
			Z: float32(resolved["planeZ"].(float64)),
		}
		frameLocalRot = basisQuatFromYX(twist, plane)
		limits = append(limits, exportGLTFPhysicsLimit{LinearAxes: []int{0, 1, 2}, Min: &zero, Max: &zero})

		// Match sceneformat's independent swing/twist limit enable rules.
		hasSwing := hasRawKey(rawMap, "swingMin1") || hasRawKey(rawMap, "swingMax1") || hasRawKey(rawMap, "swingMin2") || hasRawKey(rawMap, "swingMax2")
		hasTwist := hasRawKey(rawMap, "minTwist") || hasRawKey(rawMap, "maxTwist")
		var enableSwing, enableTwist bool
		if hasRawKey(rawMap, "limits") {
			if resolved["limits"].(bool) {
				if hasSwing || hasTwist {
					enableSwing, enableTwist = hasSwing, hasTwist
				} else {
					enableSwing, enableTwist = true, true
				}
			}
		} else {
			enableSwing, enableTwist = hasSwing, hasTwist
		}

		if enableTwist {
			tMin := cleanFloat32(float32(resolved["minTwist"].(float64)))
			tMax := cleanFloat32(float32(resolved["maxTwist"].(float64)))
			lt := exportGLTFPhysicsLimit{AngularAxes: []int{1}, Min: &tMin, Max: &tMax}
			addSoftness(&lt, limitStiff, limitDamp)
			limits = append(limits, lt)
		}
		if enableSwing {
			s1Min := cleanFloat32(float32(resolved["swingMin1"].(float64)))
			s1Max := cleanFloat32(float32(resolved["swingMax1"].(float64)))
			ls1 := exportGLTFPhysicsLimit{AngularAxes: []int{0}, Min: &s1Min, Max: &s1Max}
			addSoftness(&ls1, limitStiff, limitDamp)

			// Right-handed basis has Z = X x Y = -(twist x plane), so swing2 negates into +Z.
			s2Min := cleanFloat32(float32(-resolved["swingMax2"].(float64)))
			s2Max := cleanFloat32(float32(-resolved["swingMin2"].(float64)))
			ls2 := exportGLTFPhysicsLimit{AngularAxes: []int{2}, Min: &s2Min, Max: &s2Max}
			addSoftness(&ls2, limitStiff, limitDamp)
			limits = append(limits, ls1, ls2)
		}

		driveStiff := cleanFloat32(float32(resolved["driveStiffness"].(float64)))
		driveDamp := cleanFloat32(float32(resolved["driveDamping"].(float64)))
		hasPosDrive := driveStiff > 0 || driveDamp > 0
		if hasPosDrive {
			rotTarget := resolved["driveTargetRot"].([3]float64)
			targetAngles := mapEulerIntoFrame(
				[3]float32{float32(rotTarget[0]), float32(rotTarget[1]), float32(rotTarget[2])},
				frameLocalRot,
			)
			driveMax := cleanFloat32(float32(resolved["driveMax"].(float64)))
			for axis := range 3 {
				pt := cleanFloat32(targetAngles[axis])
				s, d := driveStiff, driveDamp
				dr := exportGLTFPhysicsDrive{
					Type:           gltf.PhysicsDriveAngular,
					Mode:           gltf.PhysicsDriveForce,
					Axis:           axis,
					PositionTarget: &pt,
					Stiffness:      &s,
					Damping:        &d,
				}
				if driveMax > 0 {
					mf := driveMax
					dr.MaxForce = &mf
				}
				drives = append(drives, dr)
			}
		}
		if motorMax := cleanFloat32(float32(resolved["motorMax"].(float64))); motorMax > 0 {
			if hasPosDrive {
				e.addSkip("physics_property", o.ID, "simultaneous orientation drive and angular velocity motor on swingTwist cannot both be expressed in KHR_physics_rigid_bodies")
			} else {
				mv := resolved["motorTargetVelVec"].([3]float64)
				localVel := math3d.Vec3{X: float32(mv[0]), Y: float32(mv[1]), Z: float32(mv[2])}
				frameVel := frameLocalRot.Inverse().RotateVec3(localVel)
				vels := [3]float32{cleanFloat32(frameVel.X), cleanFloat32(frameVel.Y), cleanFloat32(frameVel.Z)}
				for axis := range 3 {
					if vels[axis] == 0 {
						continue
					}
					vt := vels[axis]
					damp := defaultMotorDriveDamping
					mf := motorMax
					drives = append(drives, exportGLTFPhysicsDrive{
						Type:           gltf.PhysicsDriveAngular,
						Mode:           gltf.PhysicsDriveForce,
						Axis:           axis,
						VelocityTarget: &vt,
						Damping:        &damp,
						MaxForce:       &mf,
					})
				}
			}
		}

	case "sixDof":
		linAxes, _ := resolved["linear"].([]sceneformat.JointAxisDoc)
		angAxes, _ := resolved["angular"].([]sceneformat.JointAxisDoc)
		appendSixDOFAxes := func(axes []sceneformat.JointAxisDoc, isAngular bool) {
			for i, ax := range axes {
				if i >= 3 {
					break
				}
				if ax.LimitRestitution > 0 && ax.LimitStiffness == 0 {
					e.addSkip("physics_property", o.ID, "limitRestitution has no KHR_physics_rigid_bodies equivalent")
				}
				switch ax.Mode {
				case "locked":
					l := exportGLTFPhysicsLimit{Min: &zero, Max: &zero}
					if isAngular {
						l.AngularAxes = []int{i}
					} else {
						l.LinearAxes = []int{i}
					}
					limits = append(limits, l)
				case "limited":
					lo := cleanFloat32(float32(ax.Min))
					hi := cleanFloat32(float32(ax.Max))
					l := exportGLTFPhysicsLimit{Min: &lo, Max: &hi}
					if isAngular {
						l.AngularAxes = []int{i}
					} else {
						l.LinearAxes = []int{i}
					}
					addSoftness(&l, cleanFloat32(float32(ax.LimitStiffness)), cleanFloat32(float32(ax.LimitDamping)))
					limits = append(limits, l)
				}
				if ax.Drive == "position" || ax.Drive == "velocity" {
					dType := gltf.PhysicsDriveLinear
					if isAngular {
						dType = gltf.PhysicsDriveAngular
					}
					damp := cleanFloat32(float32(ax.Damping))
					dr := exportGLTFPhysicsDrive{
						Type: dType,
						Mode: gltf.PhysicsDriveForce,
						Axis: i,
					}
					if ax.Drive == "position" {
						pt := cleanFloat32(float32(ax.TargetPos))
						stiff := cleanFloat32(float32(ax.Stiffness))
						dr.PositionTarget = &pt
						dr.Stiffness = &stiff
						dr.Damping = &damp
					} else {
						vt := cleanFloat32(float32(ax.TargetVel))
						if damp == 0 {
							damp = defaultMotorDriveDamping
						}
						dr.VelocityTarget = &vt
						dr.Damping = &damp
					}
					if ax.MaxForce > 0 {
						mf := cleanFloat32(float32(ax.MaxForce))
						dr.MaxForce = &mf
					}
					drives = append(drives, dr)
				}
			}
		}
		appendSixDOFAxes(linAxes, false)
		appendSixDOFAxes(angAxes, true)
	}

	worldFrameRot := jointWorldRot.Mul(frameLocalRot).Norm()
	jointIdx := pe.addJoint(exportGLTFPhysicsJoint{
		Name:   o.ID,
		Limits: limits,
		Drives: drives,
	})

	// Place attachment frame on bodyB (or a static world anchor root node when bodyB is empty).
	var connectedNodeIdx int
	if nodeBObj == nil {
		var err error
		connectedNodeIdx, err = e.addPhysicsRootNode(o.ID+"_anchor", worldAnchor, worldFrameRot)
		if err != nil {
			return err
		}
	} else {
		relPosB, relRotB := relativeAttachmentTransform(nodeBObj, worldAnchor, worldFrameRot)
		if relPosB == (math3d.Vec3{}) && isIdentityQuat(relRotB) {
			connectedNodeIdx = nodeBIdx
		} else {
			var err error
			connectedNodeIdx, err = e.addPhysicsChildNode(nodeBIdx, o.ID+"_connected", relPosB, relRotB, math3d.Vec3One())
			if err != nil {
				return err
			}
		}
	}

	// Place joint node on bodyA.
	relPosA, relRotA := relativeAttachmentTransform(nodeAObj, worldAnchor, worldFrameRot)
	jointNodeIdx := nodeAIdx
	if relPosA != (math3d.Vec3{}) || !isIdentityQuat(relRotA) || pe.nodeEntry(nodeAIdx).Joint != nil {
		var err error
		jointNodeIdx, err = e.addPhysicsChildNode(nodeAIdx, o.ID+"_joint", relPosA, relRotA, math3d.Vec3One())
		if err != nil {
			return err
		}
	}

	pe.nodeEntry(jointNodeIdx).Joint = &exportGLTFPhysicsNodeJoint{
		ConnectedNode:   connectedNodeIdx,
		Joint:           jointIdx,
		EnableCollision: resolved["collideConnected"].(bool),
	}
	return nil
}

func relativeAttachmentTransform(bodyNode *scene3d.Node, worldPos math3d.Vec3, worldRot math3d.Quat) (math3d.Vec3, math3d.Quat) {
	wt := bodyNode.WorldTransform()
	bodyRot := normalizeExportQuat(wt.Rot)
	relRot := bodyRot.Inverse().Mul(worldRot).Norm()
	var relPos math3d.Vec3
	if inv, ok := bodyNode.WorldMatrix().Inverse(); ok {
		relPos = inv.TransformPoint(worldPos)
	} else {
		relPos = bodyRot.Inverse().RotateVec3(worldPos.Sub(wt.Pos))
	}
	if relPos.LenSq() < 1e-10 {
		relPos = math3d.Vec3{}
	}
	if isIdentityQuat(relRot) {
		relRot = math3d.QuatIdentity()
	}
	return relPos, relRot
}

func asComponentMap(raw any) (map[string]any, error) {
	if raw == nil {
		return nil, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("expected component mapping, got %T", raw)
	}
	return m, nil
}

func hasRawKey(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	_, ok := m[key]
	return ok
}

func eulerXYZToMathQuat(rx, ry, rz float32) math3d.Quat {
	if rx == 0 && ry == 0 && rz == 0 {
		return math3d.QuatIdentity()
	}
	qx := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, rx)
	qy := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, ry)
	qz := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, rz)
	return qz.Mul(qy).Mul(qx).Norm()
}

// mapEulerIntoFrame re-expresses an object-local XYZ Euler target rotation (Rz * Ry * Rx) in the joint attachment frame defined by frameLocalRot.
func mapEulerIntoFrame(euler [3]float32, frameLocalRot math3d.Quat) [3]float32 {
	if isIdentityQuat(frameLocalRot) || euler == ([3]float32{}) {
		return euler
	}
	q := eulerXYZToMathQuat(euler[0], euler[1], euler[2])
	qf := frameLocalRot.Inverse().Mul(q).Mul(frameLocalRot).Norm()
	return quatToEulerXYZ(qf)
}

func quatToEulerXYZ(q math3d.Quat) [3]float32 {
	q = normalizeExportQuat(q)
	x, y, z, w := float64(q.X), float64(q.Y), float64(q.Z), float64(q.W)
	// R = Rz * Ry * Rx
	sinY := 2 * (w*y - z*x)
	var rx, ry, rz float64
	if sinY >= 1-1e-6 {
		ry = math.Pi / 2
		rx = 0
		rz = 2 * math.Atan2(x, w)
	} else if sinY <= -1+1e-6 {
		ry = -math.Pi / 2
		rx = 0
		rz = -2 * math.Atan2(x, w)
	} else {
		ry = math.Asin(sinY)
		rx = math.Atan2(2*(w*x+y*z), 1-2*(x*x+y*y))
		rz = math.Atan2(2*(w*z+x*y), 1-2*(y*y+z*z))
	}
	return [3]float32{cleanFloat32(float32(rx)), cleanFloat32(float32(ry)), cleanFloat32(float32(rz))}
}

func isIdentityQuat(q math3d.Quat) bool {
	q = normalizeExportQuat(q)
	return math.Abs(float64(q.X)) < 1e-5 && math.Abs(float64(q.Y)) < 1e-5 && math.Abs(float64(q.Z)) < 1e-5 && math.Abs(float64(math.Abs(float64(q.W))-1)) < 1e-5
}

func quatFromTo(from, to math3d.Vec3) math3d.Quat {
	from = from.Norm()
	to = to.Norm()
	dot := from.Dot(to)
	if dot >= 1-1e-6 {
		return math3d.QuatIdentity()
	}
	if dot <= -1+1e-6 {
		ortho := math3d.Vec3{X: 1}
		if math.Abs(float64(from.X)) > 0.9 {
			ortho = math3d.Vec3{Z: 1}
		}
		axis := from.Cross(ortho).Norm()
		return math3d.QuatFromAxisAngle(axis, float32(math.Pi))
	}
	axis := from.Cross(to)
	w := float32(math.Sqrt(float64(from.LenSq()*to.LenSq()))) + dot
	return (math3d.Quat{X: axis.X, Y: axis.Y, Z: axis.Z, W: w}).Norm()
}

// basisQuatFromYX constructs a right-handed rotation quaternion whose +Y is yAxis and whose +X is xHint orthogonalized against yAxis.
func basisQuatFromYX(yAxis, xHint math3d.Vec3) math3d.Quat {
	y := yAxis.Norm()
	x := xHint.Sub(y.Scale(xHint.Dot(y)))
	if x.LenSq() <= 1e-12 {
		fallback := math3d.Vec3{X: 1}
		if math.Abs(float64(y.X)) > 0.9 {
			fallback = math3d.Vec3{Z: 1}
		}
		x = fallback.Sub(y.Scale(fallback.Dot(y)))
	}
	x = x.Norm()
	z := x.Cross(y).Norm()
	return quatFromBasis(x, y, z)
}

func quatFromBasis(x, y, z math3d.Vec3) math3d.Quat {
	trace := float64(x.X + y.Y + z.Z)
	var q math3d.Quat
	switch {
	case trace > 0:
		s := math.Sqrt(trace+1.0) * 2
		q = math3d.Quat{
			W: float32(0.25 * s),
			X: float32(float64(y.Z-z.Y) / s),
			Y: float32(float64(z.X-x.Z) / s),
			Z: float32(float64(x.Y-y.X) / s),
		}
	case x.X > y.Y && x.X > z.Z:
		s := math.Sqrt(1.0+float64(x.X-y.Y-z.Z)) * 2
		q = math3d.Quat{
			W: float32(float64(y.Z-z.Y) / s),
			X: float32(0.25 * s),
			Y: float32(float64(y.X+x.Y) / s),
			Z: float32(float64(z.X+x.Z) / s),
		}
	case y.Y > z.Z:
		s := math.Sqrt(1.0+float64(y.Y-x.X-z.Z)) * 2
		q = math3d.Quat{
			W: float32(float64(z.X-x.Z) / s),
			X: float32(float64(y.X+x.Y) / s),
			Y: float32(0.25 * s),
			Z: float32(float64(z.Y+y.Z) / s),
		}
	default:
		s := math.Sqrt(1.0+float64(z.Z-x.X-y.Y)) * 2
		q = math3d.Quat{
			W: float32(float64(x.Y-y.X) / s),
			X: float32(float64(z.X+x.Z) / s),
			Y: float32(float64(z.Y+y.Z) / s),
			Z: float32(0.25 * s),
		}
	}
	return q.Norm()
}
