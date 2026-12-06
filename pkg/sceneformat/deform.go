package sceneformat

import (
	"reflect"
	"strconv"
)

// Deform kinds (DeformDoc.Kind).
const (
	// DeformTwist rotates each vertex about the axis by an angle that grows from the low end of the bounds to the high end.
	DeformTwist = "twist"
	// DeformBend bends the axis into a circular arc.
	DeformBend = "bend"
	// DeformTaper scales the cross-section perpendicular to the axis from the low end of the bounds to the high end.
	DeformTaper = "taper"
)

// DefaultDeformSlices is the number of bands a deform with Slices 0 cuts the mesh into along its axis before deforming it.
const DefaultDeformSlices = 16

// MaxDeformSlices is the largest DeformDoc.Slices a scene may set.
const MaxDeformSlices = 256

// DeformDoc is one deform applied to an object's built 3D mesh (ObjectDoc.Deform), in object space, over the mesh's bounds along Axis. Each deform in a list measures the bounds of its own input: the undeformed mesh for the first, the previous deform's result for each later one.
type DeformDoc struct {
	// Kind is "twist", "bend" or "taper".
	Kind string `yaml:"kind" schema:"required,enum=twist|bend|taper"`
	// Axis is the deform axis in object space: "x", "y" (the default when empty) or "z".
	Axis string `yaml:"axis,omitempty" schema:"enum=|x|y|z"`
	// Angle is the total twist or bend in degrees across the deformed range, which is the bounds along Axis narrowed by Limits (twist, bend). It must be finite. A twist turns counter-clockwise about +Axis; a bend curves +Axis towards the next axis: +X for axis y, +Y for axis x and +X for axis z.
	Angle float32 `yaml:"angle,omitempty"`
	// Factor is the taper: the cross-section perpendicular to Axis is scaled by 1+Factor at the high end of the deformed range relative to its low end, so -1 tapers to a point (taper). It must be finite and at least -1.
	Factor float32 `yaml:"factor,omitempty" schema:"minimum=-1"`
	// Limits restricts the deform to the fraction [lo, hi] of the bounds along Axis, default [0, 1], with 0 <= lo < hi <= 1. Below lo the mesh is unchanged; above hi it follows the end of the deformed range rigidly, as Blender's Simple Deform limits do.
	Limits *[2]float32 `yaml:"limits,omitempty"`
	// Slices cuts the mesh into this many bands along Axis before deforming it, so low-poly shapes bend smoothly: 0 uses 16 (DefaultDeformSlices) and 1 adds no cuts. At most 256 (MaxDeformSlices).
	Slices int `yaml:"slices,omitempty" schema:"minimum=0,maximum=256"`
}

// cloneDeforms returns a deep copy of ds, Limits included, keeping nil as nil.
func cloneDeforms(ds []DeformDoc) []DeformDoc {
	if ds == nil {
		return nil
	}
	out := make([]DeformDoc, len(ds))
	for i, d := range ds {
		out[i] = d
		out[i].Limits = clonePtr(d.Limits)
	}
	return out
}

// cloneDeformsPtr returns a deep copy of the override list p, keeping nil as nil and an empty list as an empty list.
func cloneDeformsPtr(p *[]DeformDoc) *[]DeformDoc {
	if p == nil {
		return nil
	}
	v := cloneDeforms(*p)
	if v == nil {
		v = []DeformDoc{}
	}
	return &v
}

// deformsEqual reports whether a and b hold the same deforms, treating nil and empty as equal.
func deformsEqual(a, b []DeformDoc) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

// validateDeform checks the deform list ds of the object at path: version 4, a known kind and axis, a finite angle and factor, factor >= -1, slices in range and limits inside [0, 1]. Whether the object has a geometry source a deform applies to is validateDeformSource's job, which sees the document's objects only.
func validateDeform(version int, path []string, where string, ds []DeformDoc) error {
	if len(ds) == 0 {
		return nil
	}
	if version < 4 {
		return fieldErr(at(path, "deform"), "sceneformat: %s: deform needs version 4, not %d", where, version)
	}
	for i, d := range ds {
		p := at(path, "deform", strconv.Itoa(i))
		switch d.Kind {
		case DeformTwist, DeformBend, DeformTaper:
		default:
			return fieldErr(at(p, "kind"), "sceneformat: %s deform kind %q must be twist, bend or taper", where, d.Kind)
		}
		switch d.Axis {
		case "", "x", "y", "z":
		default:
			return fieldErr(at(p, "axis"), "sceneformat: %s deform axis %q must be x, y or z", where, d.Axis)
		}
		if !isFinite(d.Angle) {
			return fieldErr(at(p, "angle"), "sceneformat: %s deform angle %v must be finite", where, d.Angle)
		}
		if !isFinite(d.Factor) || d.Factor < -1 {
			return fieldErr(at(p, "factor"), "sceneformat: %s deform factor %v must be finite and at least -1", where, d.Factor)
		}
		if d.Slices < 0 || d.Slices > MaxDeformSlices {
			return fieldErr(at(p, "slices"), "sceneformat: %s deform slices %d must be in [0, %d]", where, d.Slices, MaxDeformSlices)
		}
		if l := d.Limits; l != nil && (!isFinite(l[0]) || !isFinite(l[1]) || l[0] < 0 || l[1] > 1 || l[0] >= l[1]) {
			return fieldErr(at(p, "limits"), "sceneformat: %s deform limits %v must satisfy 0 <= lo < hi <= 1", where, *l)
		}
	}
	return nil
}

// validateDeformSource checks that an object in the document that sets deform draws a geometry source a deform applies to (a built-in primitive, a CSG root, or a glTF model with modelMesh), and that no CSG operand of a CSG combiner sets deform. It runs on objects in the document only: an override cannot see the object it changes, so Resolve's final validation checks the result.
func validateDeformSource(path []string, where string, o *ObjectDoc) error {
	if len(o.Deform) > 0 {
		supported := o.CSG != nil || o.Mesh != "" || (o.Model != "" && o.ModelMesh != "")
		if !supported || o.GridMap != "" || o.Terrain != "" || o.ModelNode != "" {
			return fieldErr(at(path, "deform"), "sceneformat: %s deform needs an object that draws a built-in primitive (mesh), a CSG root, or a glTF mesh (model with modelMesh)", where)
		}
	}
	if o.CSG == nil || o.CSG.Shape != "" {
		return nil
	}
	for i := range o.Children {
		c := &o.Children[i]
		if c.CSG != nil && len(c.Deform) > 0 {
			return fieldErr(at(path, "children", strconv.Itoa(i), "deform"), "sceneformat: %s CSG operand %q cannot set deform; set it on the CSG root %q", where, c.ID, o.ID)
		}
	}
	return nil
}
