package gltf

import (
	"encoding/json"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// ExtVRMCSpringBone is the VRM 1.0 glTF extension name for secondary-motion spring bones.
	ExtVRMCSpringBone = "VRMC_springBone"

	// ExtVRMCSpringBoneExtendedCollider is the VRM 1.0 glTF extension name for
	// extended spring-bone collider shapes (plane, inside sphere, and inside capsule).
	ExtVRMCSpringBoneExtendedCollider = "VRMC_springBone_extended_collider"

	// VRMCSpringBoneSpecVersion is the VRMC_springBone specification version supported by this package.
	VRMCSpringBoneSpecVersion = "1.0"
)

// VRMCColliderKind identifies the collision volume shape of a VRMC_springBone collider.
type VRMCColliderKind string

const (
	// VRMCColliderSphere is a sphere collider defined by Offset and Radius in bone local space.
	VRMCColliderSphere VRMCColliderKind = "sphere"
	// VRMCColliderCapsule is a capsule collider between Offset and Tail with Radius in bone local space.
	VRMCColliderCapsule VRMCColliderKind = "capsule"
	// VRMCColliderPlane is a half-space plane collider through Offset with outward Normal in bone local space.
	VRMCColliderPlane VRMCColliderKind = "plane"
)

// VRMCColliderShape describes one VRMC_springBone collider shape in its attached node's local space.
type VRMCColliderShape struct {
	// Kind selects which shape fields are active (sphere, capsule, or plane).
	Kind VRMCColliderKind
	// Offset is the sphere center, capsule start point, or point on the plane in node local space.
	Offset math3d.Vec3
	// Radius is the sphere or capsule radius (>= 0). Unused for plane colliders.
	Radius float32
	// Tail is the capsule end point in node local space. Unused for sphere and plane colliders.
	Tail math3d.Vec3
	// Normal is the unit outward plane normal in node local space. Unused for sphere and capsule colliders.
	Normal math3d.Vec3
	// Inside keeps joints inside the sphere or capsule volume when set via VRMC_springBone_extended_collider.
	Inside bool
}

// VRMCCollider attaches a VRMCColliderShape to Node (an index into Document.Nodes).
type VRMCCollider struct {
	Node  int
	Shape VRMCColliderShape
}

// VRMCColliderGroup groups reusable indices into VRMCSpringBone.Colliders.
type VRMCColliderGroup struct {
	Name      string
	Colliders []int
}

// VRMCSpringJoint configures one joint in a VRMCSpring chain.
type VRMCSpringJoint struct {
	// Node is the joint's index into Document.Nodes.
	Node int
	// HitRadius is the joint's collision radius (>= 0, default 0).
	HitRadius float32
	// Stiffness is the restoring force toward the rest pose (>= 0, default 1).
	Stiffness float32
	// GravityPower is the magnitude of gravity applied along GravityDir (>= 0, default 0).
	GravityPower float32
	// GravityDir is the unit world-space gravity direction (default (0, -1, 0)).
	GravityDir math3d.Vec3
	// DragForce is the per-step velocity damping factor in [0, 1] (default 0.5).
	DragForce float32
}

// VRMCSpring defines one secondary-motion bone chain, its collider groups, and
// its optional simulation center node.
type VRMCSpring struct {
	Name           string
	Joints         []VRMCSpringJoint
	ColliderGroups []int
	// Center is the optional simulation-space node index, or -1 when omitted (world space).
	Center int
}

// VRMCSpringBone holds the parsed root VRMC_springBone extension of a glTF Document.
type VRMCSpringBone struct {
	SpecVersion    string
	Colliders      []VRMCCollider
	ColliderGroups []VRMCColliderGroup
	Springs        []VRMCSpring
}

type rawVRMCSpringBone struct {
	SpecVersion    *string           `json:"specVersion"`
	Colliders      []json.RawMessage `json:"colliders"`
	ColliderGroups []json.RawMessage `json:"colliderGroups"`
	Springs        []json.RawMessage `json:"springs"`
}

type rawVRMCCollider struct {
	Node       *int                       `json:"node"`
	Shape      json.RawMessage            `json:"shape"`
	Extensions map[string]json.RawMessage `json:"extensions"`
}

type rawVRMCExtendedCollider struct {
	SpecVersion *string         `json:"specVersion"`
	Shape       json.RawMessage `json:"shape"`
}

type rawVRMCColliderShape struct {
	Sphere  json.RawMessage `json:"sphere"`
	Capsule json.RawMessage `json:"capsule"`
	Plane   json.RawMessage `json:"plane"`
}

type rawVRMCSphere struct {
	Offset json.RawMessage `json:"offset"`
	Radius *float32        `json:"radius"`
	Inside bool            `json:"inside"`
}

type rawVRMCCapsule struct {
	Offset json.RawMessage `json:"offset"`
	Radius *float32        `json:"radius"`
	Tail   json.RawMessage `json:"tail"`
	Inside bool            `json:"inside"`
}

type rawVRMCPlane struct {
	Offset json.RawMessage `json:"offset"`
	Normal json.RawMessage `json:"normal"`
}

type rawVRMCColliderGroup struct {
	Name      string `json:"name"`
	Colliders []*int `json:"colliders"`
}

type rawVRMCSpring struct {
	Name           string            `json:"name"`
	Joints         []json.RawMessage `json:"joints"`
	ColliderGroups []*int            `json:"colliderGroups"`
	Center         *int              `json:"center"`
}

type rawVRMCSpringJoint struct {
	Node         *int            `json:"node"`
	HitRadius    *float32        `json:"hitRadius"`
	Stiffness    *float32        `json:"stiffness"`
	GravityPower *float32        `json:"gravityPower"`
	GravityDir   json.RawMessage `json:"gravityDir"`
	DragForce    *float32        `json:"dragForce"`
}

const fixVRMCSpringBone = `export a valid VRMC_springBone extension with specVersion "1.0" and valid node, collider, and colliderGroup indices`

// SpringBone parses and validates the document's root VRMC_springBone extension.
// It returns (nil, nil) when the document carries neither VRMC_springBone nor a
// legacy VRM 0.x extension. Unknown specVersion values, legacy VRM 0.x
// extensions (including secondaryAnimation), and invalid node, collider,
// colliderGroup, or parameter values return a descriptive *loaderr.Error.
func (d *Document) SpringBone() (*VRMCSpringBone, error) {
	if d == nil {
		return nil, fmt.Errorf("gltf: nil document")
	}
	rawExt, ok := d.Extensions[ExtVRMCSpringBone]
	if !ok {
		if rawVRM, hasLegacyVRM := d.Extensions["VRM"]; hasLegacyVRM {
			vrmPath := loaderr.Path("extensions", "VRM")
			if isJSONObject(rawVRM) {
				var legacy struct {
					SecondaryAnimation json.RawMessage `json:"secondaryAnimation"`
				}
				if err := json.Unmarshal(rawVRM, &legacy); err == nil && len(legacy.SecondaryAnimation) > 0 && !isJSONNull(legacy.SecondaryAnimation) {
					vrmPath = loaderr.Path(vrmPath, "secondaryAnimation")
				}
			}
			return nil, loaderr.Errorf(vrmPath, fixVRMCSpringBone, "gltf: legacy VRM 0.x extension is not supported; export with %s specVersion %q", ExtVRMCSpringBone, VRMCSpringBoneSpecVersion)
		}
		return nil, nil
	}
	base := loaderr.Path("extensions", ExtVRMCSpringBone)
	if !isJSONObject(rawExt) {
		return nil, loaderr.Errorf(base, fixVRMCSpringBone, "gltf: %s must be a JSON object", ExtVRMCSpringBone)
	}
	var raw rawVRMCSpringBone
	if err := json.Unmarshal(rawExt, &raw); err != nil {
		return nil, loaderr.Errorf(base, fixVRMCSpringBone, "gltf: parse %s: %w", ExtVRMCSpringBone, err)
	}
	if raw.SpecVersion == nil || *raw.SpecVersion == "" {
		return nil, loaderr.Errorf(loaderr.Path(base, "specVersion"), fixVRMCSpringBone, "gltf: %s missing required specVersion", ExtVRMCSpringBone)
	}
	if *raw.SpecVersion != VRMCSpringBoneSpecVersion {
		return nil, loaderr.Errorf(
			loaderr.Path(base, "specVersion"),
			fixVRMCSpringBone,
			"gltf: unsupported %s specVersion %q (supported: %q)",
			ExtVRMCSpringBone,
			*raw.SpecVersion,
			VRMCSpringBoneSpecVersion,
		)
	}

	out := &VRMCSpringBone{
		SpecVersion: *raw.SpecVersion,
	}

	if len(raw.Colliders) > 0 {
		out.Colliders = make([]VRMCCollider, len(raw.Colliders))
		for i, rawCol := range raw.Colliders {
			cPath := loaderr.Path(base, "colliders", i)
			if !isJSONObject(rawCol) {
				return nil, loaderr.Errorf(cPath, fixVRMCSpringBone, "gltf: %s collider %d must be a JSON object", ExtVRMCSpringBone, i)
			}
			var rc rawVRMCCollider
			if err := json.Unmarshal(rawCol, &rc); err != nil {
				return nil, loaderr.Errorf(cPath, fixVRMCSpringBone, "gltf: parse %s collider %d: %w", ExtVRMCSpringBone, i, err)
			}
			if rc.Node == nil {
				return nil, loaderr.Errorf(loaderr.Path(cPath, "node"), fixVRMCSpringBone, "gltf: %s collider %d missing required node", ExtVRMCSpringBone, i)
			}
			nodeIdx := *rc.Node
			if nodeIdx < 0 || nodeIdx >= len(d.Nodes) {
				return nil, loaderr.Errorf(loaderr.Path(cPath, "node"), fixVRMCSpringBone, "gltf: %s collider %d node %d out of range [0, %d)", ExtVRMCSpringBone, i, nodeIdx, len(d.Nodes))
			}

			var shape VRMCColliderShape
			if extRaw, hasExt := rc.Extensions[ExtVRMCSpringBoneExtendedCollider]; hasExt {
				extPath := loaderr.Path(cPath, "extensions", ExtVRMCSpringBoneExtendedCollider)
				s, err := parseVRMCExtendedCollider(extRaw, extPath)
				if err != nil {
					return nil, err
				}
				shape = s
			} else {
				s, err := parseVRMCColliderShape(rc.Shape, loaderr.Path(cPath, "shape"), false)
				if err != nil {
					return nil, err
				}
				shape = s
			}
			out.Colliders[i] = VRMCCollider{
				Node:  nodeIdx,
				Shape: shape,
			}
		}
	}

	if len(raw.ColliderGroups) > 0 {
		out.ColliderGroups = make([]VRMCColliderGroup, len(raw.ColliderGroups))
		for i, rawGrp := range raw.ColliderGroups {
			gPath := loaderr.Path(base, "colliderGroups", i)
			if !isJSONObject(rawGrp) {
				return nil, loaderr.Errorf(gPath, fixVRMCSpringBone, "gltf: %s colliderGroup %d must be a JSON object", ExtVRMCSpringBone, i)
			}
			var rg rawVRMCColliderGroup
			if err := json.Unmarshal(rawGrp, &rg); err != nil {
				return nil, loaderr.Errorf(gPath, fixVRMCSpringBone, "gltf: parse %s colliderGroup %d: %w", ExtVRMCSpringBone, i, err)
			}
			var indices []int
			if len(rg.Colliders) > 0 {
				indices = make([]int, len(rg.Colliders))
				for j, idxPtr := range rg.Colliders {
					if idxPtr == nil {
						return nil, loaderr.Errorf(loaderr.Path(gPath, "colliders", j), fixVRMCSpringBone, "gltf: %s colliderGroup %d collider %d is null", ExtVRMCSpringBone, i, j)
					}
					idx := *idxPtr
					if idx < 0 || idx >= len(out.Colliders) {
						return nil, loaderr.Errorf(loaderr.Path(gPath, "colliders", j), fixVRMCSpringBone, "gltf: %s colliderGroup %d collider index %d out of range [0, %d)", ExtVRMCSpringBone, i, idx, len(out.Colliders))
					}
					indices[j] = idx
				}
			}
			out.ColliderGroups[i] = VRMCColliderGroup{
				Name:      rg.Name,
				Colliders: indices,
			}
		}
	}

	if len(raw.Springs) > 0 {
		out.Springs = make([]VRMCSpring, len(raw.Springs))
		for i, rawSpr := range raw.Springs {
			sPath := loaderr.Path(base, "springs", i)
			if !isJSONObject(rawSpr) {
				return nil, loaderr.Errorf(sPath, fixVRMCSpringBone, "gltf: %s spring %d must be a JSON object", ExtVRMCSpringBone, i)
			}
			var rs rawVRMCSpring
			if err := json.Unmarshal(rawSpr, &rs); err != nil {
				return nil, loaderr.Errorf(sPath, fixVRMCSpringBone, "gltf: parse %s spring %d: %w", ExtVRMCSpringBone, i, err)
			}
			if len(rs.Joints) == 0 {
				return nil, loaderr.Errorf(loaderr.Path(sPath, "joints"), fixVRMCSpringBone, "gltf: %s spring %d requires a non-empty joints array", ExtVRMCSpringBone, i)
			}
			joints := make([]VRMCSpringJoint, len(rs.Joints))
			for j, rawJoint := range rs.Joints {
				jPath := loaderr.Path(sPath, "joints", j)
				if !isJSONObject(rawJoint) {
					return nil, loaderr.Errorf(jPath, fixVRMCSpringBone, "gltf: %s spring %d joint %d must be a JSON object", ExtVRMCSpringBone, i, j)
				}
				var rj rawVRMCSpringJoint
				if err := json.Unmarshal(rawJoint, &rj); err != nil {
					return nil, loaderr.Errorf(jPath, fixVRMCSpringBone, "gltf: parse %s spring %d joint %d: %w", ExtVRMCSpringBone, i, j, err)
				}
				if rj.Node == nil {
					return nil, loaderr.Errorf(loaderr.Path(jPath, "node"), fixVRMCSpringBone, "gltf: %s spring %d joint %d missing required node", ExtVRMCSpringBone, i, j)
				}
				nodeIdx := *rj.Node
				if nodeIdx < 0 || nodeIdx >= len(d.Nodes) {
					return nil, loaderr.Errorf(loaderr.Path(jPath, "node"), fixVRMCSpringBone, "gltf: %s spring %d joint %d node %d out of range [0, %d)", ExtVRMCSpringBone, i, j, nodeIdx, len(d.Nodes))
				}

				joint := VRMCSpringJoint{
					Node:       nodeIdx,
					HitRadius:  0,
					Stiffness:  1,
					GravityDir: math3d.Vec3{Y: -1},
					DragForce:  0.5,
				}
				if rj.HitRadius != nil {
					if !isFiniteF32(*rj.HitRadius) || *rj.HitRadius < 0 {
						return nil, loaderr.Errorf(loaderr.Path(jPath, "hitRadius"), fixVRMCSpringBone, "gltf: %s spring %d joint %d hitRadius %v must be finite and non-negative", ExtVRMCSpringBone, i, j, *rj.HitRadius)
					}
					joint.HitRadius = *rj.HitRadius
				}
				if rj.Stiffness != nil {
					if !isFiniteF32(*rj.Stiffness) || *rj.Stiffness < 0 {
						return nil, loaderr.Errorf(loaderr.Path(jPath, "stiffness"), fixVRMCSpringBone, "gltf: %s spring %d joint %d stiffness %v must be finite and non-negative", ExtVRMCSpringBone, i, j, *rj.Stiffness)
					}
					joint.Stiffness = *rj.Stiffness
				}
				if rj.GravityPower != nil {
					if !isFiniteF32(*rj.GravityPower) || *rj.GravityPower < 0 {
						return nil, loaderr.Errorf(loaderr.Path(jPath, "gravityPower"), fixVRMCSpringBone, "gltf: %s spring %d joint %d gravityPower %v must be finite and non-negative", ExtVRMCSpringBone, i, j, *rj.GravityPower)
					}
					joint.GravityPower = *rj.GravityPower
				}
				if len(rj.GravityDir) > 0 && !isJSONNull(rj.GravityDir) {
					v, err := parseVRMCVec3(rj.GravityDir, loaderr.Path(jPath, "gravityDir"))
					if err != nil {
						return nil, err
					}
					if v.LenSq() > 1e-12 {
						v = v.Norm()
					}
					joint.GravityDir = v
				}
				if rj.DragForce != nil {
					if !isFiniteF32(*rj.DragForce) || *rj.DragForce < 0 || *rj.DragForce > 1 {
						return nil, loaderr.Errorf(loaderr.Path(jPath, "dragForce"), fixVRMCSpringBone, "gltf: %s spring %d joint %d dragForce %v must be in [0, 1]", ExtVRMCSpringBone, i, j, *rj.DragForce)
					}
					joint.DragForce = *rj.DragForce
				}
				joints[j] = joint
			}

			var groups []int
			if len(rs.ColliderGroups) > 0 {
				groups = make([]int, len(rs.ColliderGroups))
				for j, gPtr := range rs.ColliderGroups {
					if gPtr == nil {
						return nil, loaderr.Errorf(loaderr.Path(sPath, "colliderGroups", j), fixVRMCSpringBone, "gltf: %s spring %d colliderGroup %d is null", ExtVRMCSpringBone, i, j)
					}
					gIdx := *gPtr
					if gIdx < 0 || gIdx >= len(out.ColliderGroups) {
						return nil, loaderr.Errorf(loaderr.Path(sPath, "colliderGroups", j), fixVRMCSpringBone, "gltf: %s spring %d colliderGroup index %d out of range [0, %d)", ExtVRMCSpringBone, i, gIdx, len(out.ColliderGroups))
					}
					groups[j] = gIdx
				}
			}

			centerIdx := -1
			if rs.Center != nil {
				if *rs.Center < 0 || *rs.Center >= len(d.Nodes) {
					return nil, loaderr.Errorf(loaderr.Path(sPath, "center"), fixVRMCSpringBone, "gltf: %s spring %d center node %d out of range [0, %d)", ExtVRMCSpringBone, i, *rs.Center, len(d.Nodes))
				}
				centerIdx = *rs.Center
			}

			out.Springs[i] = VRMCSpring{
				Name:           rs.Name,
				Joints:         joints,
				ColliderGroups: groups,
				Center:         centerIdx,
			}
		}
	}

	return out, nil
}

func parseVRMCExtendedCollider(rawExt json.RawMessage, extPath string) (VRMCColliderShape, error) {
	if !isJSONObject(rawExt) {
		return VRMCColliderShape{}, loaderr.Errorf(extPath, fixVRMCSpringBone, "gltf: %s must be a JSON object", ExtVRMCSpringBoneExtendedCollider)
	}
	var raw rawVRMCExtendedCollider
	if err := json.Unmarshal(rawExt, &raw); err != nil {
		return VRMCColliderShape{}, loaderr.Errorf(extPath, fixVRMCSpringBone, "gltf: parse %s: %w", ExtVRMCSpringBoneExtendedCollider, err)
	}
	if raw.SpecVersion == nil || *raw.SpecVersion == "" {
		return VRMCColliderShape{}, loaderr.Errorf(loaderr.Path(extPath, "specVersion"), fixVRMCSpringBone, "gltf: %s missing required specVersion", ExtVRMCSpringBoneExtendedCollider)
	}
	if *raw.SpecVersion != VRMCSpringBoneSpecVersion {
		return VRMCColliderShape{}, loaderr.Errorf(
			loaderr.Path(extPath, "specVersion"),
			fixVRMCSpringBone,
			"gltf: unsupported %s specVersion %q (supported: %q)",
			ExtVRMCSpringBoneExtendedCollider,
			*raw.SpecVersion,
			VRMCSpringBoneSpecVersion,
		)
	}
	return parseVRMCColliderShape(raw.Shape, loaderr.Path(extPath, "shape"), true)
}

func parseVRMCColliderShape(rawShape json.RawMessage, shapePath string, allowInside bool) (VRMCColliderShape, error) {
	if len(rawShape) == 0 || !isJSONObject(rawShape) {
		return VRMCColliderShape{}, loaderr.Errorf(shapePath, fixVRMCSpringBone, "gltf: %s collider shape must be a JSON object", ExtVRMCSpringBone)
	}
	var rs rawVRMCColliderShape
	if err := json.Unmarshal(rawShape, &rs); err != nil {
		return VRMCColliderShape{}, loaderr.Errorf(shapePath, fixVRMCSpringBone, "gltf: parse %s collider shape: %w", ExtVRMCSpringBone, err)
	}
	hasSphere := len(rs.Sphere) > 0 && !isJSONNull(rs.Sphere)
	hasCapsule := len(rs.Capsule) > 0 && !isJSONNull(rs.Capsule)
	hasPlane := len(rs.Plane) > 0 && !isJSONNull(rs.Plane)
	count := 0
	if hasSphere {
		count++
	}
	if hasCapsule {
		count++
	}
	if hasPlane {
		count++
	}
	if count != 1 {
		return VRMCColliderShape{}, loaderr.Errorf(shapePath, fixVRMCSpringBone, "gltf: %s collider shape must define exactly one of sphere, capsule, or plane", ExtVRMCSpringBone)
	}

	switch {
	case hasSphere:
		p := loaderr.Path(shapePath, "sphere")
		if !isJSONObject(rs.Sphere) {
			return VRMCColliderShape{}, loaderr.Errorf(p, fixVRMCSpringBone, "gltf: %s sphere collider must be a JSON object", ExtVRMCSpringBone)
		}
		var sp rawVRMCSphere
		if err := json.Unmarshal(rs.Sphere, &sp); err != nil {
			return VRMCColliderShape{}, loaderr.Errorf(p, fixVRMCSpringBone, "gltf: parse %s sphere collider: %w", ExtVRMCSpringBone, err)
		}
		var off math3d.Vec3
		if len(sp.Offset) > 0 && !isJSONNull(sp.Offset) {
			var err error
			off, err = parseVRMCVec3(sp.Offset, loaderr.Path(p, "offset"))
			if err != nil {
				return VRMCColliderShape{}, err
			}
		}
		var radius float32
		if sp.Radius != nil {
			if !isFiniteF32(*sp.Radius) || *sp.Radius < 0 {
				return VRMCColliderShape{}, loaderr.Errorf(loaderr.Path(p, "radius"), fixVRMCSpringBone, "gltf: %s sphere radius %v must be finite and non-negative", ExtVRMCSpringBone, *sp.Radius)
			}
			radius = *sp.Radius
		}
		return VRMCColliderShape{
			Kind:   VRMCColliderSphere,
			Offset: off,
			Radius: radius,
			Inside: allowInside && sp.Inside,
		}, nil

	case hasCapsule:
		p := loaderr.Path(shapePath, "capsule")
		if !isJSONObject(rs.Capsule) {
			return VRMCColliderShape{}, loaderr.Errorf(p, fixVRMCSpringBone, "gltf: %s capsule collider must be a JSON object", ExtVRMCSpringBone)
		}
		var cp rawVRMCCapsule
		if err := json.Unmarshal(rs.Capsule, &cp); err != nil {
			return VRMCColliderShape{}, loaderr.Errorf(p, fixVRMCSpringBone, "gltf: parse %s capsule collider: %w", ExtVRMCSpringBone, err)
		}
		var off, tail math3d.Vec3
		if len(cp.Offset) > 0 && !isJSONNull(cp.Offset) {
			var err error
			off, err = parseVRMCVec3(cp.Offset, loaderr.Path(p, "offset"))
			if err != nil {
				return VRMCColliderShape{}, err
			}
		}
		if len(cp.Tail) > 0 && !isJSONNull(cp.Tail) {
			var err error
			tail, err = parseVRMCVec3(cp.Tail, loaderr.Path(p, "tail"))
			if err != nil {
				return VRMCColliderShape{}, err
			}
		}
		var radius float32
		if cp.Radius != nil {
			if !isFiniteF32(*cp.Radius) || *cp.Radius < 0 {
				return VRMCColliderShape{}, loaderr.Errorf(loaderr.Path(p, "radius"), fixVRMCSpringBone, "gltf: %s capsule radius %v must be finite and non-negative", ExtVRMCSpringBone, *cp.Radius)
			}
			radius = *cp.Radius
		}
		return VRMCColliderShape{
			Kind:   VRMCColliderCapsule,
			Offset: off,
			Tail:   tail,
			Radius: radius,
			Inside: allowInside && cp.Inside,
		}, nil

	default: // plane
		p := loaderr.Path(shapePath, "plane")
		if !isJSONObject(rs.Plane) {
			return VRMCColliderShape{}, loaderr.Errorf(p, fixVRMCSpringBone, "gltf: %s plane collider must be a JSON object", ExtVRMCSpringBone)
		}
		var pl rawVRMCPlane
		if err := json.Unmarshal(rs.Plane, &pl); err != nil {
			return VRMCColliderShape{}, loaderr.Errorf(p, fixVRMCSpringBone, "gltf: parse %s plane collider: %w", ExtVRMCSpringBone, err)
		}
		var off math3d.Vec3
		if len(pl.Offset) > 0 && !isJSONNull(pl.Offset) {
			var err error
			off, err = parseVRMCVec3(pl.Offset, loaderr.Path(p, "offset"))
			if err != nil {
				return VRMCColliderShape{}, err
			}
		}
		normal := math3d.Vec3{Y: 1}
		if len(pl.Normal) > 0 && !isJSONNull(pl.Normal) {
			v, err := parseVRMCVec3(pl.Normal, loaderr.Path(p, "normal"))
			if err != nil {
				return VRMCColliderShape{}, err
			}
			if v.LenSq() < 1e-12 {
				return VRMCColliderShape{}, loaderr.Errorf(loaderr.Path(p, "normal"), fixVRMCSpringBone, "gltf: %s plane normal must be non-zero", ExtVRMCSpringBone)
			}
			normal = v.Norm()
		}
		return VRMCColliderShape{
			Kind:   VRMCColliderPlane,
			Offset: off,
			Normal: normal,
		}, nil
	}
}

func parseVRMCVec3(raw json.RawMessage, fieldPath string) (math3d.Vec3, error) {
	var vals []*float32
	if err := json.Unmarshal(raw, &vals); err != nil {
		return math3d.Vec3{}, loaderr.Errorf(fieldPath, fixVRMCSpringBone, "gltf: %s must be a 3-element numeric array: %w", fieldPath, err)
	}
	if len(vals) != 3 {
		return math3d.Vec3{}, loaderr.Errorf(fieldPath, fixVRMCSpringBone, "gltf: %s must have 3 elements, got %d", fieldPath, len(vals))
	}
	for i, v := range vals {
		if v == nil {
			return math3d.Vec3{}, loaderr.Errorf(fieldPath, fixVRMCSpringBone, "gltf: %s[%d] must be a finite number, not null", fieldPath, i)
		}
		if !isFiniteF32(*v) {
			return math3d.Vec3{}, loaderr.Errorf(fieldPath, fixVRMCSpringBone, "gltf: %s[%d] must be finite", fieldPath, i)
		}
	}
	return math3d.Vec3{X: *vals[0], Y: *vals[1], Z: *vals[2]}, nil
}

func isFiniteF32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}
