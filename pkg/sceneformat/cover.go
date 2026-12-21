package sceneformat

import (
	"fmt"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// CoverPointComponentName is the canonical scene YAML component key for authored cover points.
const CoverPointComponentName = "cover_point"

// CoverPointComponent returns the ComponentType schema for authoring ai.CoverPoint objects in scene YAML.
//
// Register it on a ComponentRegistry via RegisterCoverPoint so ParseWith validates cover_point fields
// and rejects unknown keys, wrong types, or out-of-range facing components.
func CoverPointComponent() ComponentType {
	return ComponentType{
		Name: CoverPointComponentName,
		Doc:  "Tactical cover point with facing direction, cover height (half or full), and optional tags.",
		Fields: []Field{
			{
				Name:    "height",
				Kind:    FieldString,
				Default: "full",
				Doc:     `Cover height: "half" or "full".`,
			},
			{
				Name:    "facingX",
				Kind:    FieldFloat,
				Default: 0.0,
				Min:     Float64(-1),
				Max:     Float64(1),
				Step:    0.1,
				Doc:     "X component of the cover facing direction (pointing toward the obstacle).",
			},
			{
				Name:    "facingY",
				Kind:    FieldFloat,
				Default: -1.0,
				Min:     Float64(-1),
				Max:     Float64(1),
				Step:    0.1,
				Doc:     "Y (or 3D Z) component of the cover facing direction (pointing toward the obstacle).",
			},
			{
				Name:    "tags",
				Kind:    FieldString,
				Default: "",
				Doc:     "Optional comma-separated tactical tags.",
			},
		},
	}
}

// RegisterCoverPoint registers the built-in "cover_point" component type on reg.
func RegisterCoverPoint(reg *ComponentRegistry) error {
	return reg.Register(CoverPointComponent())
}

// ExtractCoverPoints extracts all authored "cover_point" components from doc in deterministic
// document order (including nested child objects, composing parent 2D transforms).
//
// Each extracted CoverPoint receives a sequential 1-based ID, normalized world-space Facing
// (rotated by composed object rotation), validated CoverHeight ("half" or "full"), and parsed Tags.
func ExtractCoverPoints(doc *SceneDoc) ([]ai.CoverPoint, error) {
	if doc == nil {
		return nil, nil
	}
	reg := NewComponentRegistry()
	reg.MustRegister(CoverPointComponent())

	var out []ai.CoverPoint
	var nextID uint64 = 1

	var visit func(objs []ObjectDoc, parentAffine math2d.Affine, parentZ float32) error
	visit = func(objs []ObjectDoc, parentAffine math2d.Affine, parentZ float32) error {
		for i := range objs {
			o := &objs[i]
			local := objectLocalAffine(o)
			world := local
			if !o.TopLevel {
				world = parentAffine.Mul(local)
			}
			worldZ := parentZ + o.PosZ

			if raw, ok := o.Components[CoverPointComponentName]; ok {
				cp, err := decodeCoverPoint(reg, o.ID, raw, world, worldZ, nextID)
				if err != nil {
					return err
				}
				out = append(out, cp)
				nextID++
			}
			if len(o.Children) > 0 {
				if err := visit(o.Children, world, worldZ); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for li := range doc.Layers {
		if err := visit(doc.Layers[li].Objects, math2d.Identity(), 0); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ExtractBuiltCoverPoints extracts all authored "cover_point" components from a resolved BuiltScene.
func ExtractBuiltCoverPoints(scene *BuiltScene) ([]ai.CoverPoint, error) {
	if scene == nil || scene.Doc == nil {
		return nil, nil
	}
	return ExtractCoverPoints(scene.Doc)
}

func objectLocalAffine(o *ObjectDoc) math2d.Affine {
	return o.LocalTransform()
}

// coverPointFields holds one cover_point component's validated, dimension-independent fields.
type coverPointFields struct {
	height ai.CoverHeight
	facing [2]float32
	tags   []string
}

func resolveCoverPointFields(reg *ComponentRegistry, objectID string, raw any) (coverPointFields, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return coverPointFields{}, &ComponentError{
			Object:    objectID,
			Component: CoverPointComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := reg.Resolve(CoverPointComponentName, m)
	if err != nil {
		if ce, ok := err.(*ComponentError); ok {
			ce.Object = objectID
		}
		return coverPointFields{}, err
	}

	heightStr, _ := resolved["height"].(string)
	height, ok := ai.ParseCoverHeight(heightStr)
	if !ok {
		return coverPointFields{}, &ComponentError{
			Object:    objectID,
			Component: CoverPointComponentName,
			Field:     "height",
			Msg:       fmt.Sprintf(`must be "half" or "full", got %q`, heightStr),
		}
	}

	fx, _ := resolved["facingX"].(float64)
	fy, _ := resolved["facingY"].(float64)

	var tags []string
	if rawTags, _ := resolved["tags"].(string); rawTags != "" {
		for part := range strings.SplitSeq(rawTags, ",") {
			if trimmed := strings.TrimSpace(part); trimmed != "" {
				tags = append(tags, trimmed)
			}
		}
	}
	return coverPointFields{height: height, facing: [2]float32{float32(fx), float32(fy)}, tags: tags}, nil
}

func decodeCoverPoint(
	reg *ComponentRegistry,
	objectID string,
	raw any,
	world math2d.Affine,
	worldZ float32,
	id uint64,
) (ai.CoverPoint, error) {
	f, err := resolveCoverPointFields(reg, objectID, raw)
	if err != nil {
		return ai.CoverPoint{}, err
	}
	facing := world.TransformVector(math2d.Vec2{X: f.facing[0], Y: f.facing[1]})
	if math.Hypot(float64(facing.X), float64(facing.Y)) <= 1e-6 {
		return ai.CoverPoint{}, &ComponentError{
			Object:    objectID,
			Component: CoverPointComponentName,
			Msg:       "facing vector (facingX, facingY) must be non-zero",
		}
	}
	facing = facing.Normalize()

	return ai.CoverPoint{
		ID:        id,
		Pos:       world.TransformPoint(math2d.Zero()),
		Facing:    facing,
		Height:    f.height,
		Elevation: worldZ,
		Tags:      f.tags,
	}, nil
}

// ExtractCoverPoints3D extracts all authored "cover_point" components from a Y-up 3D scene in deterministic document order, placing each at its object's composed 3D world transform (x, y, posZ, rotX, rotY, rotZ and scale, as ObjectLocalTransform3D reads them) instead of the 2D transform ExtractCoverPoints uses.
//
// The points follow package cover3d's convention, so they can be queried together with cover3d.FromWorld output or promoted with tactical3d.CoverPointsFrom2D: Pos holds the world (X, Z), Elevation the world Y, and Facing the horizontal unit direction into the obstacle. A cover point's local facing is (facingX, 0, facingY), turned by the object's world rotation and scale and projected onto the XZ plane; a facing that ends up vertical is an error. IDs are sequential from 1.
func ExtractCoverPoints3D(doc *SceneDoc) ([]ai.CoverPoint, error) {
	if doc == nil {
		return nil, nil
	}
	reg := NewComponentRegistry()
	reg.MustRegister(CoverPointComponent())

	var out []ai.CoverPoint
	err := walkObjectsWorld3D(doc, func(o *ObjectDoc, world math3d.Transform) error {
		raw, ok := o.Components[CoverPointComponentName]
		if !ok {
			return nil
		}
		f, err := resolveCoverPointFields(reg, o.ID, raw)
		if err != nil {
			return err
		}
		pos := world.Pos
		if !pos.IsFinite() {
			return &ComponentError{
				Object:    o.ID,
				Component: CoverPointComponentName,
				Msg:       "world position overflows float32",
			}
		}
		dir := world.TransformDir(math3d.Vec3{X: f.facing[0], Z: f.facing[1]})
		h := math.Hypot(float64(dir.X), float64(dir.Z))
		if !(h > 1e-6) || math.IsInf(h, 0) {
			return &ComponentError{
				Object:    o.ID,
				Component: CoverPointComponentName,
				Msg:       "facing vector (facingX, facingY) must be non-zero and stay horizontal in the object's 3D world transform",
			}
		}
		out = append(out, ai.CoverPoint{
			ID:        uint64(len(out)) + 1,
			Pos:       math2d.Vec2{X: pos.X, Y: pos.Z},
			Facing:    math2d.Vec2{X: float32(float64(dir.X) / h), Y: float32(float64(dir.Z) / h)},
			Height:    f.height,
			Elevation: pos.Y,
			Tags:      f.tags,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ExtractBuiltCoverPoints3D extracts all authored "cover_point" components from a resolved 3D BuiltScene, as ExtractCoverPoints3D does.
func ExtractBuiltCoverPoints3D(scene *BuiltScene) ([]ai.CoverPoint, error) {
	if scene == nil || scene.Doc == nil {
		return nil, nil
	}
	return ExtractCoverPoints3D(scene.Doc)
}
