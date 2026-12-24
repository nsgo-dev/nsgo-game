package gltf

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/glb"
	"github.com/nsgo-dev/nsgo-game/internal/khrphysics"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const fixSetPhysicsRigidBodies = "correct the PhysicsRigidBodies passed to SetPhysicsRigidBodies (indices in range, finite numbers, the shapes, limits and drives the draft specification allows)"

// SetPhysicsRigidBodies returns the binary glTF 2.0 (.glb) data with its KHR_physics_rigid_bodies and KHR_implicit_shapes data replaced by p, the inverse of Document.PhysicsRigidBodies: the root extensions, each node's KHR_physics_rigid_bodies extension, and the two names in extensionsUsed, added when written and removed, along with any entry in extensionsRequired, when not. A nil p, or one without materials, filters, joints, shapes and nodes, removes both extensions, and data is returned unchanged when it has neither. Every other JSON member keeps its bytes and the BIN chunk is copied as it is; trailing GLB chunks other than BIN are not kept.
//
// p is validated as Document.PhysicsRigidBodies validates a loaded file: indices in range, finite numbers, well-formed shapes, limits and drives, and compound triggers made of descendant trigger nodes. Nodes must be in ascending node order without repeats, as PhysicsRigidBodies returns them. The root KHR_physics_rigid_bodies extension is written when Materials, CollisionFilters or Joints is non-nil, and KHR_implicit_shapes when Shapes is. Values are written even when they equal the reader's defaults, except that these are left out: a motion's GravityFactor of 1, an identity or all-zero InertiaOrientation and zero velocities, a joint limit's zero Damping, and a joint drive's zero targets, Stiffness and Damping. A PhysicsMotion built by hand therefore needs GravityFactor 1 for full gravity. A shape is written as its Raw JSON, keeping any extras in it, while Raw still parses to the shape's fields; otherwise a known type is written from its fields, and a type this package does not know is an error.
func SetPhysicsRigidBodies(data []byte, p *PhysicsRigidBodies) ([]byte, error) {
	jsonChunk, bin, err := parseGLB(data)
	if err != nil {
		return nil, err
	}
	root, err := parseJSONObject(jsonChunk)
	if err != nil {
		return nil, fmt.Errorf("gltf: SetPhysicsRigidBodies: parse JSON: %w", err)
	}
	var nodes []json.RawMessage
	if raw, ok := root.get("nodes"); ok {
		if err := json.Unmarshal(raw, &nodes); err != nil {
			return nil, fmt.Errorf("gltf: SetPhysicsRigidBodies: parse nodes: %w", err)
		}
	}
	enc, err := encodePhysicsRigidBodies(p, len(nodes))
	if err != nil {
		return nil, err
	}

	changed := false
	nodesChanged := false
	for i, raw := range nodes {
		want, has := enc.nodes[i]
		obj, err := parseJSONObject(raw)
		if err != nil {
			return nil, fmt.Errorf("gltf: SetPhysicsRigidBodies: parse node %d: %w", i, err)
		}
		edited, err := obj.setExtension(ExtPhysicsRigidBodies, want, has)
		if err != nil {
			return nil, fmt.Errorf("gltf: SetPhysicsRigidBodies: node %d extensions: %w", i, err)
		}
		if edited {
			nodes[i] = obj.bytes()
			nodesChanged = true
		}
	}
	if nodesChanged {
		root.setRaw("nodes", jsonArray(nodes))
		changed = true
	}
	for _, ext := range []struct {
		name string
		raw  json.RawMessage
	}{{ExtImplicitShapes, enc.shapes}, {ExtPhysicsRigidBodies, enc.root}} {
		edited, err := root.setExtension(ext.name, ext.raw, ext.raw != nil)
		if err != nil {
			return nil, fmt.Errorf("gltf: SetPhysicsRigidBodies: root extensions: %w", err)
		}
		changed = changed || edited
	}
	written := map[string]bool{
		ExtPhysicsRigidBodies: enc.root != nil || len(enc.nodes) > 0,
		ExtImplicitShapes:     enc.shapes != nil,
	}
	for _, key := range []string{"extensionsUsed", "extensionsRequired"} {
		var names []string
		raw, present := root.get(key)
		if present {
			if err := json.Unmarshal(raw, &names); err != nil {
				return nil, fmt.Errorf("gltf: SetPhysicsRigidBodies: parse %s: %w", key, err)
			}
		}
		updated := slices.Clone(names)
		for _, name := range []string{ExtPhysicsRigidBodies, ExtImplicitShapes} {
			switch {
			case !written[name]:
				updated = slices.DeleteFunc(updated, func(n string) bool { return n == name })
			case key == "extensionsUsed" && !slices.Contains(updated, name):
				updated = append(updated, name)
			}
		}
		if slices.Equal(names, updated) {
			continue
		}
		changed = true
		if len(updated) == 0 {
			root.del(key)
		} else if err := root.set(key, updated); err != nil {
			return nil, err
		}
	}
	if !changed {
		return data, nil
	}
	out := root.bytes()
	if !enc.empty {
		if err := checkPhysicsJSON(out); err != nil {
			var le *loaderr.Error
			if errors.As(err, &le) {
				fixed := *le
				fixed.Fix = fixSetPhysicsRigidBodies
				return nil, &fixed
			}
			return nil, fmt.Errorf("gltf: SetPhysicsRigidBodies: %w", err)
		}
	}
	return glb.Encode(out, bin)
}

// setExtension sets the member name of the object's extensions to raw when set is true, and otherwise removes it, along with the extensions member when nothing is left in it. Extension names match exactly, as a map of them decodes. It reports whether the object changed.
func (o *jsonObject) setExtension(name string, raw json.RawMessage, set bool) (bool, error) {
	var exts jsonObject
	if rawExts, ok := o.get("extensions"); ok && !isJSONNull(rawExts) {
		var err error
		if exts, err = parseJSONObject(rawExts); err != nil {
			return false, err
		}
	}
	isName := func(m jsonMember) bool { return m.key == name }
	if !set {
		if !slices.ContainsFunc(exts, isName) {
			return false, nil
		}
		exts = slices.DeleteFunc(exts, isName)
		if len(exts) == 0 {
			o.del("extensions")
			return true, nil
		}
	} else if i := slices.IndexFunc(exts, isName); i >= 0 {
		exts[i].value = raw
		exts = append(exts[:i+1], slices.DeleteFunc(exts[i+1:], isName)...)
	} else {
		exts = append(exts, jsonMember{name, raw})
	}
	o.setRaw("extensions", exts.bytes())
	return true, nil
}

// encodedPhysics is PhysicsRigidBodies as the JSON SetPhysicsRigidBodies writes: nil root or shapes when that extension is not written.
type encodedPhysics struct {
	root   json.RawMessage
	shapes json.RawMessage
	nodes  map[int]json.RawMessage
	empty  bool
}

func encodePhysicsRigidBodies(p *PhysicsRigidBodies, nodeCount int) (encodedPhysics, error) {
	if p == nil || len(p.Materials)+len(p.CollisionFilters)+len(p.Joints)+len(p.Shapes)+len(p.Nodes) == 0 {
		return encodedPhysics{empty: true}, nil
	}
	var enc encodedPhysics
	if p.Shapes != nil {
		shapes := make([]json.RawMessage, len(p.Shapes))
		for i, s := range p.Shapes {
			raw, err := encodeImplicitShape(s)
			if err != nil {
				return enc, fmt.Errorf("gltf: SetPhysicsRigidBodies: shape %d: %w", i, err)
			}
			shapes[i] = raw
		}
		raw, err := json.Marshal(struct {
			Shapes []json.RawMessage `json:"shapes"`
		}{shapes})
		if err != nil {
			return enc, fmt.Errorf("gltf: SetPhysicsRigidBodies: shapes: %w", err)
		}
		enc.shapes = raw
	}
	if p.Materials != nil || p.CollisionFilters != nil || p.Joints != nil {
		raw, err := json.Marshal(encodePhysicsRoot(p))
		if err != nil {
			return enc, fmt.Errorf("gltf: SetPhysicsRigidBodies: %s: %w", ExtPhysicsRigidBodies, err)
		}
		enc.root = raw
	}
	enc.nodes = make(map[int]json.RawMessage, len(p.Nodes))
	for i, np := range p.Nodes {
		if np.Node < 0 || np.Node >= nodeCount {
			return enc, fmt.Errorf("gltf: SetPhysicsRigidBodies: Nodes[%d] names node %d, out of range [0, %d)", i, np.Node, nodeCount)
		}
		if i > 0 && np.Node <= p.Nodes[i-1].Node {
			return enc, fmt.Errorf("gltf: SetPhysicsRigidBodies: Nodes[%d] names node %d after node %d; list nodes in ascending order, each once", i, np.Node, p.Nodes[i-1].Node)
		}
		raw, err := json.Marshal(encodeNodePhysics(np))
		if err != nil {
			return enc, fmt.Errorf("gltf: SetPhysicsRigidBodies: node %d: %w", np.Node, err)
		}
		enc.nodes[np.Node] = raw
	}
	return enc, nil
}

// encodeImplicitShape returns s's Raw JSON while it still parses to s, and otherwise the JSON of s's fields.
func encodeImplicitShape(s ImplicitShape) (json.RawMessage, error) {
	if len(s.Raw) > 0 && json.Valid(s.Raw) {
		wrapped := append(append([]byte(`{"shapes":[`), s.Raw...), "]}"...)
		if got, err := parseImplicitShapes(wrapped); err == nil && len(got) == 1 {
			a, b := got[0], s
			a.Raw, b.Raw = nil, nil
			if reflect.DeepEqual(a, b) {
				return s.Raw, nil
			}
		}
	}
	w := khrphysics.ImplicitShape{Name: s.Name, Type: string(s.Type)}
	switch s.Type {
	case ImplicitSphere:
		w.Sphere = &khrphysics.Sphere{Radius: s.Radius}
	case ImplicitBox:
		w.Box = &khrphysics.Box{Size: vec3Array(s.Size)}
	case ImplicitCapsule:
		w.Capsule = &khrphysics.Capsule{Height: s.Height, RadiusTop: s.RadiusTop, RadiusBottom: s.RadiusBottom}
	case ImplicitCylinder:
		w.Cylinder = &khrphysics.Cylinder{Height: s.Height, RadiusTop: s.RadiusTop, RadiusBottom: s.RadiusBottom}
	case ImplicitPlane:
		w.Plane = &khrphysics.Plane{SizeX: s.SizeX, SizeZ: s.SizeZ, DoubleSided: s.DoubleSided}
	default:
		return nil, fmt.Errorf("type %q is not one this package writes, and Raw does not describe the shape", s.Type)
	}
	return json.Marshal(w)
}

func vec3Array(v math3d.Vec3) [3]float32 { return [3]float32{v.X, v.Y, v.Z} }

// optFloat returns a pointer to v when set is true, and nil otherwise.
func optFloat(v float32, set bool) *float32 {
	if !set {
		return nil
	}
	return &v
}

// optIndex returns a pointer to i when it is an index (>= 0), and nil otherwise.
func optIndex(i int) *int {
	if i < 0 {
		return nil
	}
	return &i
}

func encodePhysicsRoot(p *PhysicsRigidBodies) khrphysics.Root {
	var root khrphysics.Root
	for _, m := range p.Materials {
		root.PhysicsMaterials = append(root.PhysicsMaterials, khrphysics.Material{
			Name:               m.Name,
			StaticFriction:     optFloat(m.StaticFriction, true),
			DynamicFriction:    optFloat(m.DynamicFriction, true),
			Restitution:        optFloat(m.Restitution, true),
			FrictionCombine:    string(m.FrictionCombine),
			RestitutionCombine: string(m.RestitutionCombine),
		})
	}
	for _, f := range p.CollisionFilters {
		root.CollisionFilters = append(root.CollisionFilters, khrphysics.Filter(f))
	}
	for _, j := range p.Joints {
		joint := khrphysics.Joint{Name: j.Name}
		for _, l := range j.Limits {
			joint.Limits = append(joint.Limits, khrphysics.Limit{
				LinearAxes:  l.LinearAxes,
				AngularAxes: l.AngularAxes,
				Min:         optFloat(l.Min, l.HasMin),
				Max:         optFloat(l.Max, l.HasMax),
				Stiffness:   optFloat(l.Stiffness, l.HasStiffness),
				Damping:     optFloat(l.Damping, l.Damping != 0),
			})
		}
		for _, d := range j.Drives {
			joint.Drives = append(joint.Drives, khrphysics.Drive{
				Type:           string(d.Type),
				Mode:           string(d.Mode),
				Axis:           d.Axis,
				MaxForce:       optFloat(d.MaxForce, d.HasMaxForce),
				PositionTarget: optFloat(d.PositionTarget, d.PositionTarget != 0),
				VelocityTarget: optFloat(d.VelocityTarget, d.VelocityTarget != 0),
				Stiffness:      optFloat(d.Stiffness, d.Stiffness != 0),
				Damping:        optFloat(d.Damping, d.Damping != 0),
			})
		}
		root.PhysicsJoints = append(root.PhysicsJoints, joint)
	}
	return root
}

func encodePhysicsGeometry(g PhysicsGeometry) khrphysics.Geometry {
	return khrphysics.Geometry{Shape: optIndex(g.Shape), Mesh: optIndex(g.Mesh), Node: optIndex(g.Node), ConvexHull: g.ConvexHull}
}

func encodeNodePhysics(np NodePhysics) khrphysics.Node {
	var out khrphysics.Node
	if m := np.Motion; m != nil {
		mo := &khrphysics.Motion{
			IsKinematic:   m.IsKinematic,
			Mass:          optFloat(m.Mass, m.HasMass),
			GravityFactor: optFloat(m.GravityFactor, m.GravityFactor != 1),
		}
		vec := func(v math3d.Vec3, set bool) *[3]float32 {
			if !set {
				return nil
			}
			a := vec3Array(v)
			return &a
		}
		mo.CenterOfMass = vec(m.CenterOfMass, m.HasCenterOfMass)
		mo.InertiaDiagonal = vec(m.InertiaDiagonal, m.HasInertia)
		mo.LinearVelocity = vec(m.LinearVelocity, m.LinearVelocity != (math3d.Vec3{}))
		mo.AngularVelocity = vec(m.AngularVelocity, m.AngularVelocity != (math3d.Vec3{}))
		if q := m.InertiaOrientation; q != math3d.QuatIdentity() && q != (math3d.Quat{}) {
			mo.InertiaOrientation = &[4]float32{q.X, q.Y, q.Z, q.W}
		}
		out.Motion = mo
	}
	if c := np.Collider; c != nil {
		out.Collider = &khrphysics.Collider{
			Geometry:        encodePhysicsGeometry(c.Geometry),
			PhysicsMaterial: optIndex(c.PhysicsMaterial),
			CollisionFilter: optIndex(c.CollisionFilter),
		}
	}
	if t := np.Trigger; t != nil {
		tr := &khrphysics.Trigger{Nodes: t.Nodes, CollisionFilter: optIndex(t.CollisionFilter)}
		if t.HasGeometry {
			g := encodePhysicsGeometry(t.Geometry)
			tr.Geometry = &g
		}
		out.Trigger = tr
	}
	if j := np.Joint; j != nil {
		out.Joint = &khrphysics.NodeJoint{ConnectedNode: j.ConnectedNode, Joint: j.Joint, EnableCollision: j.EnableCollision}
	}
	return out
}

// checkPhysicsJSON runs Document.PhysicsRigidBodies over the nodes, mesh count and extensions of a glTF JSON document, without loading the rest of it.
func checkPhysicsJSON(jsonChunk []byte) error {
	var raw struct {
		Meshes []json.RawMessage `json:"meshes"`
		Nodes  []struct {
			Children   []int                      `json:"children"`
			Extensions map[string]json.RawMessage `json:"extensions"`
		} `json:"nodes"`
		Extensions map[string]json.RawMessage `json:"extensions"`
	}
	if err := json.Unmarshal(jsonChunk, &raw); err != nil {
		return err
	}
	d := &Document{Meshes: make([]Mesh, len(raw.Meshes)), Nodes: make([]Node, len(raw.Nodes)), Extensions: raw.Extensions}
	for i, n := range raw.Nodes {
		d.Nodes[i].Parent = -1
		d.Nodes[i].Extensions = n.Extensions
	}
	for i, n := range raw.Nodes {
		for _, c := range n.Children {
			if c >= 0 && c < len(d.Nodes) && c != i {
				d.Nodes[c].Parent = i
			}
		}
	}
	_, err := d.PhysicsRigidBodies()
	return err
}
