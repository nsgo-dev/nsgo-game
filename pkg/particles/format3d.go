package particles

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// Schema3DURL is where the JSON Schema of version 1 3D particle emitter definitions is published.
const Schema3DURL = "https://nsgo.games/schemas/particles3d.v1.json"

type vec3Doc struct {
	X float32 `json:"x,omitempty" yaml:"x,omitempty"`
	Y float32 `json:"y,omitempty" yaml:"y,omitempty"`
	Z float32 `json:"z,omitempty" yaml:"z,omitempty"`
}

func vec3ToDoc(v math3d.Vec3) *vec3Doc {
	if v == (math3d.Vec3{}) {
		return nil
	}
	return &vec3Doc{X: v.X, Y: v.Y, Z: v.Z}
}

func vec3ToDocAlways(v math3d.Vec3) vec3Doc {
	return vec3Doc{X: v.X, Y: v.Y, Z: v.Z}
}

func vec3FromDoc(d *vec3Doc) math3d.Vec3 {
	if d == nil {
		return math3d.Vec3{}
	}
	return math3d.Vec3{X: d.X, Y: d.Y, Z: d.Z}
}

type quatDoc struct {
	X float32 `json:"x,omitempty" yaml:"x,omitempty"`
	Y float32 `json:"y,omitempty" yaml:"y,omitempty"`
	Z float32 `json:"z,omitempty" yaml:"z,omitempty"`
	W float32 `json:"w,omitempty" yaml:"w,omitempty"`
}

func quatToDoc(q math3d.Quat) *quatDoc {
	if q == (math3d.Quat{}) || q == math3d.QuatIdentity() {
		return nil
	}
	return &quatDoc{X: q.X, Y: q.Y, Z: q.Z, W: q.W}
}

func quatFromDoc(d *quatDoc) math3d.Quat {
	if d == nil {
		return math3d.Quat{}
	}
	return math3d.Quat{X: d.X, Y: d.Y, Z: d.Z, W: d.W}
}

type shape3DDoc struct {
	Kind   string  `json:"kind,omitempty" yaml:"kind,omitempty"`
	Radius float32 `json:"radius,omitempty" yaml:"radius,omitempty"`
	// InnerRadius is a pointer so a disc's innerRadius 0 is written and read back, while an omitted key keeps a circumference ring.
	InnerRadius *float32   `json:"innerRadius,omitempty" yaml:"innerRadius,omitempty"`
	Angle       float32    `json:"angle,omitempty" yaml:"angle,omitempty"`
	Length      float32    `json:"length,omitempty" yaml:"length,omitempty"`
	Width       float32    `json:"width,omitempty" yaml:"width,omitempty"`
	Height      float32    `json:"height,omitempty" yaml:"height,omitempty"`
	Depth       float32    `json:"depth,omitempty" yaml:"depth,omitempty"`
	EmitFrom    string     `json:"emitFrom,omitempty" yaml:"emitFrom,omitempty"`
	Thickness   *float32   `json:"thickness,omitempty" yaml:"thickness,omitempty"`
	Arc         *float32   `json:"arc,omitempty" yaml:"arc,omitempty"`
	Offset      *vec3Doc   `json:"offset,omitempty" yaml:"offset,omitempty"`
	Rotation    *quatDoc   `json:"rotation,omitempty" yaml:"rotation,omitempty"`
	Scale       *vec3Doc   `json:"scale,omitempty" yaml:"scale,omitempty"`
	Points      []vec3Doc  `json:"points,omitempty" yaml:"points,omitempty"`
	Normals     []vec3Doc  `json:"normals,omitempty" yaml:"normals,omitempty"`
	Colors      []docColor `json:"colors,omitempty" yaml:"colors,omitempty"`
	UVs         []uvDoc    `json:"uvs,omitempty" yaml:"uvs,omitempty"`
	PointCache  string     `json:"pointCache,omitempty" yaml:"pointCache,omitempty"`
	MeshPath    string     `json:"meshPath,omitempty" yaml:"meshPath,omitempty"`
}

// uvDoc is one point's texture coordinate.
type uvDoc struct {
	U float32 `json:"u,omitempty" yaml:"u,omitempty"`
	V float32 `json:"v,omitempty" yaml:"v,omitempty"`
}

type flipbook3DDoc struct {
	Columns     docInt  `json:"columns,omitempty" yaml:"columns,omitempty"`
	Rows        docInt  `json:"rows,omitempty" yaml:"rows,omitempty"`
	FPS         float32 `json:"fps,omitempty" yaml:"fps,omitempty"`
	Offset      float32 `json:"offset,omitempty" yaml:"offset,omitempty"`
	Loop        bool    `json:"loop,omitempty" yaml:"loop,omitempty"`
	RandomStart bool    `json:"randomStart,omitempty" yaml:"randomStart,omitempty"`
}

type sdfGrid3DDoc struct {
	Min       *vec3Doc  `json:"min,omitempty" yaml:"min,omitempty"`
	Max       *vec3Doc  `json:"max,omitempty" yaml:"max,omitempty"`
	SizeX     docInt    `json:"sizeX,omitempty" yaml:"sizeX,omitempty"`
	SizeY     docInt    `json:"sizeY,omitempty" yaml:"sizeY,omitempty"`
	SizeZ     docInt    `json:"sizeZ,omitempty" yaml:"sizeZ,omitempty"`
	File      string    `json:"file,omitempty" yaml:"file,omitempty"`
	Encoding  string    `json:"encoding,omitempty" yaml:"encoding,omitempty"`
	Distances []float32 `json:"distances,omitempty" yaml:"distances,omitempty"`
}

type heightGrid3DDoc struct {
	Origin      *vec3Doc  `json:"origin,omitempty" yaml:"origin,omitempty"`
	CellSize    float32   `json:"cellSize,omitempty" yaml:"cellSize,omitempty"`
	HeightScale float32   `json:"heightScale,omitempty" yaml:"heightScale,omitempty"`
	Cols        docInt    `json:"cols,omitempty" yaml:"cols,omitempty"`
	Rows        docInt    `json:"rows,omitempty" yaml:"rows,omitempty"`
	Heights     []float32 `json:"heights,omitempty" yaml:"heights,omitempty"`
}

type collider3DDoc struct {
	Kind         string           `json:"kind,omitempty" yaml:"kind,omitempty"`
	Position     *vec3Doc         `json:"position,omitempty" yaml:"position,omitempty"`
	Normal       *vec3Doc         `json:"normal,omitempty" yaml:"normal,omitempty"`
	Size         *vec3Doc         `json:"size,omitempty" yaml:"size,omitempty"`
	Radius       float32          `json:"radius,omitempty" yaml:"radius,omitempty"`
	Rotation     *quatDoc         `json:"rotation,omitempty" yaml:"rotation,omitempty"`
	Scale        float32          `json:"scale,omitempty" yaml:"scale,omitempty"`
	Mode         string           `json:"mode,omitempty" yaml:"mode,omitempty"`
	Bounce       float32          `json:"bounce,omitempty" yaml:"bounce,omitempty"`
	Friction     float32          `json:"friction,omitempty" yaml:"friction,omitempty"`
	Kill         bool             `json:"kill,omitempty" yaml:"kill,omitempty"`
	LifetimeLoss float32          `json:"lifetimeLoss,omitempty" yaml:"lifetimeLoss,omitempty"`
	MinKillSpeed float32          `json:"minKillSpeed,omitempty" yaml:"minKillSpeed,omitempty"`
	SDF          *sdfGrid3DDoc    `json:"sdf,omitempty" yaml:"sdf,omitempty"`
	HeightGrid   *heightGrid3DDoc `json:"heightGrid,omitempty" yaml:"heightGrid,omitempty"`
}

type vectorField3DDoc struct {
	Min      *vec3Doc  `json:"min,omitempty" yaml:"min,omitempty"`
	Max      *vec3Doc  `json:"max,omitempty" yaml:"max,omitempty"`
	SizeX    docInt    `json:"sizeX,omitempty" yaml:"sizeX,omitempty"`
	SizeY    docInt    `json:"sizeY,omitempty" yaml:"sizeY,omitempty"`
	SizeZ    docInt    `json:"sizeZ,omitempty" yaml:"sizeZ,omitempty"`
	File     string    `json:"file,omitempty" yaml:"file,omitempty"`
	Encoding string    `json:"encoding,omitempty" yaml:"encoding,omitempty"`
	Vectors  []vec3Doc `json:"vectors,omitempty" yaml:"vectors,omitempty"`
}

type attractor3DDoc struct {
	Kind           string            `json:"kind,omitempty" yaml:"kind,omitempty"`
	Position       *vec3Doc          `json:"position,omitempty" yaml:"position,omitempty"`
	Rotation       *quatDoc          `json:"rotation,omitempty" yaml:"rotation,omitempty"`
	Radius         float32           `json:"radius,omitempty" yaml:"radius,omitempty"`
	Size           *vec3Doc          `json:"size,omitempty" yaml:"size,omitempty"`
	Strength       float32           `json:"strength,omitempty" yaml:"strength,omitempty"`
	Attenuation    float32           `json:"attenuation,omitempty" yaml:"attenuation,omitempty"`
	Directionality float32           `json:"directionality,omitempty" yaml:"directionality,omitempty"`
	Direction      *vec3Doc          `json:"direction,omitempty" yaml:"direction,omitempty"`
	Tightness      float32           `json:"tightness,omitempty" yaml:"tightness,omitempty"`
	VectorField    *vectorField3DDoc `json:"vectorField,omitempty" yaml:"vectorField,omitempty"`
}

type turbulence3DDoc struct {
	Strength         float32   `json:"strength,omitempty" yaml:"strength,omitempty"`
	Scale            float32   `json:"scale,omitempty" yaml:"scale,omitempty"`
	Speed            float32   `json:"speed,omitempty" yaml:"speed,omitempty"`
	Seed             docUint64 `json:"seed,omitempty" yaml:"seed,omitempty"`
	Octaves          docInt    `json:"octaves,omitempty" yaml:"octaves,omitempty"`
	OctaveScale      float32   `json:"octaveScale,omitempty" yaml:"octaveScale,omitempty"`
	OctaveMultiplier float32   `json:"octaveMultiplier,omitempty" yaml:"octaveMultiplier,omitempty"`
	Scroll           *vec3Doc  `json:"scroll,omitempty" yaml:"scroll,omitempty"`
}

type velocityOverLifetime3DDoc struct {
	X     []floatStopDoc `json:"x,omitempty" yaml:"x,omitempty"`
	Y     []floatStopDoc `json:"y,omitempty" yaml:"y,omitempty"`
	Z     []floatStopDoc `json:"z,omitempty" yaml:"z,omitempty"`
	Space string         `json:"space,omitempty" yaml:"space,omitempty"`
}

type trail3DDoc struct {
	Mode           string         `json:"mode,omitempty" yaml:"mode,omitempty"`
	MaxPoints      docInt         `json:"maxPoints,omitempty" yaml:"maxPoints,omitempty"`
	Lifetime       docDuration    `json:"lifetime,omitempty" yaml:"lifetime,omitempty"`
	MinDistance    float32        `json:"minDistance,omitempty" yaml:"minDistance,omitempty"`
	Width          float32        `json:"width,omitempty" yaml:"width,omitempty"`
	RadialSegments docInt         `json:"radialSegments,omitempty" yaml:"radialSegments,omitempty"`
	WidthCurve     []floatStopDoc `json:"widthCurve,omitempty" yaml:"widthCurve,omitempty"`
	ColorCurve     []colorStopDoc `json:"colorCurve,omitempty" yaml:"colorCurve,omitempty"`
	Color          *docColor      `json:"color,omitempty" yaml:"color,omitempty"`
	Intensity      float32        `json:"intensity,omitempty" yaml:"intensity,omitempty"`
	IntensityCurve []floatStopDoc `json:"intensityCurve,omitempty" yaml:"intensityCurve,omitempty"`
}

type drawPass3DDoc struct {
	Kind        string    `json:"kind,omitempty" yaml:"kind,omitempty"`
	MeshPath    string    `json:"meshPath,omitempty" yaml:"meshPath,omitempty"`
	MeshPaths   []string  `json:"meshPaths,omitempty" yaml:"meshPaths,omitempty"`
	MeshWeights []float32 `json:"meshWeights,omitempty" yaml:"meshWeights,omitempty"`
	Material    string    `json:"material,omitempty" yaml:"material,omitempty"`
}

type bounds3DDoc struct {
	Center *vec3Doc `json:"center,omitempty" yaml:"center,omitempty"`
	Size   *vec3Doc `json:"size,omitempty" yaml:"size,omitempty"`
}

type subEmitter3DDoc struct {
	Mode            string       `json:"mode,omitempty" yaml:"mode,omitempty"`
	Amount          docInt       `json:"amount,omitempty" yaml:"amount,omitempty"`
	Frequency       float32      `json:"frequency,omitempty" yaml:"frequency,omitempty"`
	InheritVelocity float32      `json:"inheritVelocity,omitempty" yaml:"inheritVelocity,omitempty"`
	Config          *config3DDoc `json:"config,omitempty" yaml:"config,omitempty"`
}

type config3DDoc struct {
	Simulation           string                     `json:"simulation,omitempty" yaml:"simulation,omitempty"`
	FallbackMaxParticles docInt                     `json:"fallbackMaxParticles,omitempty" yaml:"fallbackMaxParticles,omitempty"`
	Version              docInt                     `json:"version,omitempty" yaml:"version,omitempty"`
	Position             *vec3Doc                   `json:"position,omitempty" yaml:"position,omitempty"`
	Direction            *vec3Doc                   `json:"direction,omitempty" yaml:"direction,omitempty"`
	DirectionMode        string                     `json:"directionMode,omitempty" yaml:"directionMode,omitempty"`
	Spherize             float32                    `json:"spherize,omitempty" yaml:"spherize,omitempty"`
	RandomizeDirection   float32                    `json:"randomizeDirection,omitempty" yaml:"randomizeDirection,omitempty"`
	Up                   *vec3Doc                   `json:"up,omitempty" yaml:"up,omitempty"`
	Rotation             *quatDoc                   `json:"rotation,omitempty" yaml:"rotation,omitempty"`
	Space                string                     `json:"space,omitempty" yaml:"space,omitempty"`
	Shape                *shape3DDoc                `json:"shape,omitempty" yaml:"shape,omitempty"`
	Billboard            string                     `json:"billboard,omitempty" yaml:"billboard,omitempty"`
	Blend                string                     `json:"blend,omitempty" yaml:"blend,omitempty"`
	AlphaCutoff          float32                    `json:"alphaCutoff,omitempty" yaml:"alphaCutoff,omitempty"`
	DepthWrite           *bool                      `json:"depthWrite,omitempty" yaml:"depthWrite,omitempty"`
	Sort                 string                     `json:"sort,omitempty" yaml:"sort,omitempty"`
	SortPriority         docInt                     `json:"sortPriority,omitempty" yaml:"sortPriority,omitempty"`
	StretchFactor        float32                    `json:"stretchFactor,omitempty" yaml:"stretchFactor,omitempty"`
	StretchMin           float32                    `json:"stretchMin,omitempty" yaml:"stretchMin,omitempty"`
	StretchMax           float32                    `json:"stretchMax,omitempty" yaml:"stretchMax,omitempty"`
	Axis                 *vec3Doc                   `json:"axis,omitempty" yaml:"axis,omitempty"`
	Rate                 float32                    `json:"rate,omitempty" yaml:"rate,omitempty"`
	RateCurve            []floatStopDoc             `json:"rateCurve,omitempty" yaml:"rateCurve,omitempty"`
	RateCurveDuration    docDuration                `json:"rateCurveDuration,omitempty" yaml:"rateCurveDuration,omitempty"`
	Bursts               []burstDoc                 `json:"bursts,omitempty" yaml:"bursts,omitempty"`
	Prewarm              docDuration                `json:"prewarm,omitempty" yaml:"prewarm,omitempty"`
	MaxParticles         docInt                     `json:"maxParticles,omitempty" yaml:"maxParticles,omitempty"`
	Overflow             string                     `json:"overflow,omitempty" yaml:"overflow,omitempty"`
	MaxTotalParticles    docInt                     `json:"maxTotalParticles,omitempty" yaml:"maxTotalParticles,omitempty"`
	LifetimeMin          docDuration                `json:"lifetimeMin,omitempty" yaml:"lifetimeMin,omitempty"`
	LifetimeMax          docDuration                `json:"lifetimeMax,omitempty" yaml:"lifetimeMax,omitempty"`
	SpeedMin             float32                    `json:"speedMin,omitempty" yaml:"speedMin,omitempty"`
	SpeedMax             float32                    `json:"speedMax,omitempty" yaml:"speedMax,omitempty"`
	Spread               float32                    `json:"spread,omitempty" yaml:"spread,omitempty"`
	Drag                 float32                    `json:"drag,omitempty" yaml:"drag,omitempty"`
	DragQuadratic        float32                    `json:"dragQuadratic,omitempty" yaml:"dragQuadratic,omitempty"`
	DragMultipliedBySize bool                       `json:"dragMultipliedBySize,omitempty" yaml:"dragMultipliedBySize,omitempty"`
	Gravity              *vec3Doc                   `json:"gravity,omitempty" yaml:"gravity,omitempty"`
	GravityScale         float32                    `json:"gravityScale,omitempty" yaml:"gravityScale,omitempty"`
	GravityScaleCurve    []floatStopDoc             `json:"gravityScaleCurve,omitempty" yaml:"gravityScaleCurve,omitempty"`
	VelocityOverLifetime *velocityOverLifetime3DDoc `json:"velocityOverLifetime,omitempty" yaml:"velocityOverLifetime,omitempty"`
	SpeedModifier        []floatStopDoc             `json:"speedModifier,omitempty" yaml:"speedModifier,omitempty"`
	LimitVelocity        *limitVelocityDoc          `json:"limitVelocity,omitempty" yaml:"limitVelocity,omitempty"`
	OrbitVelocity        []floatStopDoc             `json:"orbitVelocity,omitempty" yaml:"orbitVelocity,omitempty"`
	RadialAccel          []floatStopDoc             `json:"radialAccel,omitempty" yaml:"radialAccel,omitempty"`
	TangentialAccel      []floatStopDoc             `json:"tangentialAccel,omitempty" yaml:"tangentialAccel,omitempty"`
	Damping              []floatStopDoc             `json:"damping,omitempty" yaml:"damping,omitempty"`
	SizeMin              float32                    `json:"sizeMin,omitempty" yaml:"sizeMin,omitempty"`
	SizeMax              float32                    `json:"sizeMax,omitempty" yaml:"sizeMax,omitempty"`
	SizeScaleMin         *vec3Doc                   `json:"sizeScaleMin,omitempty" yaml:"sizeScaleMin,omitempty"`
	SizeScaleMax         *vec3Doc                   `json:"sizeScaleMax,omitempty" yaml:"sizeScaleMax,omitempty"`
	InitialRotationMin   float32                    `json:"initialRotationMin,omitempty" yaml:"initialRotationMin,omitempty"`
	InitialRotationMax   float32                    `json:"initialRotationMax,omitempty" yaml:"initialRotationMax,omitempty"`
	RotationSpeedMin     float32                    `json:"rotationSpeedMin,omitempty" yaml:"rotationSpeedMin,omitempty"`
	RotationSpeedMax     float32                    `json:"rotationSpeedMax,omitempty" yaml:"rotationSpeedMax,omitempty"`
	AngularVelocityMin   *vec3Doc                   `json:"angularVelocityMin,omitempty" yaml:"angularVelocityMin,omitempty"`
	AngularVelocityMax   *vec3Doc                   `json:"angularVelocityMax,omitempty" yaml:"angularVelocityMax,omitempty"`
	AlignToVelocity      bool                       `json:"alignToVelocity,omitempty" yaml:"alignToVelocity,omitempty"`
	SizeCurve            []floatStopDoc             `json:"sizeCurve,omitempty" yaml:"sizeCurve,omitempty"`
	SizeCurveMax         []floatStopDoc             `json:"sizeCurveMax,omitempty" yaml:"sizeCurveMax,omitempty"`
	AlphaCurve           []floatStopDoc             `json:"alphaCurve,omitempty" yaml:"alphaCurve,omitempty"`
	AlphaCurveMax        []floatStopDoc             `json:"alphaCurveMax,omitempty" yaml:"alphaCurveMax,omitempty"`
	RotationCurve        []floatStopDoc             `json:"rotationCurve,omitempty" yaml:"rotationCurve,omitempty"`
	RotationCurveMax     []floatStopDoc             `json:"rotationCurveMax,omitempty" yaml:"rotationCurveMax,omitempty"`
	ColorCurve           []colorStopDoc             `json:"colorCurve,omitempty" yaml:"colorCurve,omitempty"`
	StartColor           []colorStopDoc             `json:"startColor,omitempty" yaml:"startColor,omitempty"`
	Color                *docColor                  `json:"color,omitempty" yaml:"color,omitempty"`
	Intensity            float32                    `json:"intensity,omitempty" yaml:"intensity,omitempty"`
	IntensityCurve       []floatStopDoc             `json:"intensityCurve,omitempty" yaml:"intensityCurve,omitempty"`
	Flipbook             *flipbook3DDoc             `json:"flipbook,omitempty" yaml:"flipbook,omitempty"`
	CollisionRadius      float32                    `json:"collisionRadius,omitempty" yaml:"collisionRadius,omitempty"`
	Colliders            []collider3DDoc            `json:"colliders,omitempty" yaml:"colliders,omitempty"`
	Attractors           []attractor3DDoc           `json:"attractors,omitempty" yaml:"attractors,omitempty"`
	Turbulence           *turbulence3DDoc           `json:"turbulence,omitempty" yaml:"turbulence,omitempty"`
	Trail                *trail3DDoc                `json:"trail,omitempty" yaml:"trail,omitempty"`
	SubEmitters          []subEmitter3DDoc          `json:"subEmitters,omitempty" yaml:"subEmitters,omitempty"`
	DrawPasses           []drawPass3DDoc            `json:"drawPasses,omitempty" yaml:"drawPasses,omitempty"`
	Bounds               *bounds3DDoc               `json:"bounds,omitempty" yaml:"bounds,omitempty"`
	Seed                 docUint64                  `json:"seed,omitempty" yaml:"seed,omitempty"`
}

// MarshalConfig3DYAML encodes cfg as a versioned YAML 3D emitter definition (version: 1) with fixed key order and 2-space indentation, so saving the same Emitter3DConfig always yields the same bytes.
func MarshalConfig3DYAML(cfg Emitter3DConfig) ([]byte, error) {
	doc, err := config3DToDoc(cfg, 0, "")
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := root.Encode(yamlzero.Clean(doc)); err != nil {
		return nil, fmt.Errorf("particles: encode 3D config YAML: %w", err)
	}
	plainYAMLKeys(&root)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&root); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("particles: encode 3D config YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("particles: encode 3D config YAML: %w", err)
	}
	return buf.Bytes(), nil
}

// Config3DOptions controls how a 3D emitter definition is loaded.
type Config3DOptions struct {
	// ResolveMeshSurface returns the emission surface of the mesh asset that a "mesh" shape names by its project-relative meshPath, in the shape's own top-level or sub-emitter definition. Loading a definition with a mesh shape fails, naming the path, when it is nil, returns an error, or returns a surface without triangles.
	ResolveMeshSurface func(path string) (*MeshSurface3D, error)
}

// UnmarshalConfig3DYAML decodes a versioned YAML 3D emitter definition into an [Emitter3DConfig]. It refuses unknown fields, keys with no value, trailing YAML documents, unsupported versions, fractions in integer fields, shape fields that do not apply to the shape kind, excessive sub-emitter depth, non-finite numbers, and, in a simulation: gpu definition, the fields only the CPU simulator runs (see [ValidateGPUConfig3D]).
// It also refuses a "mesh" shape, whose surface only a resolver can load; use [UnmarshalConfig3DYAMLWith] for those.
func UnmarshalConfig3DYAML(data []byte) (Emitter3DConfig, error) {
	return UnmarshalConfig3DYAMLWith(data, Config3DOptions{})
}

// UnmarshalConfig3DYAMLWith is [UnmarshalConfig3DYAML] that loads the surface of every "mesh" shape through opts.ResolveMeshSurface.
func UnmarshalConfig3DYAMLWith(data []byte, opts Config3DOptions) (Emitter3DConfig, error) {
	cfg, err := unmarshalConfig3DYAML(data)
	if err == nil {
		err = resolveMeshShapes3D(&cfg, opts.ResolveMeshSurface, "")
	}
	if err != nil {
		return Emitter3DConfig{}, loaderr.Locate(err, "", data, fixConfig)
	}
	yamlzero.Normalize(&cfg)
	return cfg, nil
}

func unmarshalConfig3DYAML(data []byte) (Emitter3DConfig, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Emitter3DConfig{}, errors.New("particles: empty 3D config YAML")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return Emitter3DConfig{}, errors.New("particles: empty 3D config YAML")
		}
		return Emitter3DConfig{}, fmt.Errorf("particles: decode 3D config YAML: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return Emitter3DConfig{}, errors.New("particles: unexpected trailing YAML document in 3D config")
		}
		return Emitter3DConfig{}, fmt.Errorf("particles: decode 3D config YAML: %w", err)
	}
	if err := refuseYAMLNulls(&root); err != nil {
		return Emitter3DConfig{}, err
	}

	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	var doc config3DDoc
	if err := strict.Decode(&doc); err != nil {
		return Emitter3DConfig{}, fmt.Errorf("particles: decode 3D config YAML: %w", err)
	}
	if doc.Version != FormatVersion {
		return Emitter3DConfig{}, versionError(int(doc.Version))
	}
	return config3DFromDoc(&doc, 0, "")
}

// MarshalConfig3DJSON encodes cfg into the versioned JSON form of the 3D emitter definition (version: 1).
func MarshalConfig3DJSON(cfg Emitter3DConfig) ([]byte, error) {
	doc, err := config3DToDoc(cfg, 0, "")
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(doc, "", "  ")
}

// UnmarshalConfig3DJSON decodes the versioned JSON form of a 3D emitter definition into an [Emitter3DConfig].
// Like [UnmarshalConfig3DYAML], it refuses a "mesh" shape; use [UnmarshalConfig3DJSONWith] for those.
func UnmarshalConfig3DJSON(data []byte) (Emitter3DConfig, error) {
	return UnmarshalConfig3DJSONWith(data, Config3DOptions{})
}

// UnmarshalConfig3DJSONWith is [UnmarshalConfig3DJSON] that loads the surface of every "mesh" shape through opts.ResolveMeshSurface.
func UnmarshalConfig3DJSONWith(data []byte, opts Config3DOptions) (Emitter3DConfig, error) {
	cfg, err := unmarshalConfig3DJSON(data)
	if err == nil {
		err = resolveMeshShapes3D(&cfg, opts.ResolveMeshSurface, "")
	}
	if err != nil {
		return Emitter3DConfig{}, loaderr.Locate(err, "", data, fixConfig)
	}
	return cfg, nil
}

func unmarshalConfig3DJSON(data []byte) (Emitter3DConfig, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Emitter3DConfig{}, errors.New("particles: empty 3D config JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var doc config3DDoc
	if err := dec.Decode(&doc); err != nil {
		return Emitter3DConfig{}, fmt.Errorf("particles: decode 3D config JSON: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return Emitter3DConfig{}, errors.New("particles: unexpected trailing JSON data in 3D config")
		}
		return Emitter3DConfig{}, fmt.Errorf("particles: decode 3D config JSON: %w", err)
	}
	if doc.Version != FormatVersion {
		return Emitter3DConfig{}, versionError(int(doc.Version))
	}
	return config3DFromDoc(&doc, 0, "")
}

// LoadConfig3DFile reads and decodes a versioned YAML 3D emitter definition file from disk, loading the point caches its points shapes name and the binary field files its vector fields and SDF grids name relative to the working directory, the asset root of a game run from its project directory.
// Like [UnmarshalConfig3DYAML], it refuses a "mesh" shape; use [LoadConfig3DFileWith] for those.
func LoadConfig3DFile(path string) (Emitter3DConfig, error) {
	return LoadConfig3DFileWith(path, Config3DOptions{})
}

// LoadConfig3DFileWith is [LoadConfig3DFile] that loads the surface of every "mesh" shape through opts.ResolveMeshSurface.
func LoadConfig3DFileWith(path string, opts Config3DOptions) (Emitter3DConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Emitter3DConfig{}, loaderr.Locate(err, path, nil, fixReadConfig)
	}
	cfg, err := UnmarshalConfig3DYAMLWith(data, opts)
	if err != nil {
		return Emitter3DConfig{}, loaderr.WithFile(err, path)
	}
	readAsset := func(name string) ([]byte, error) { return os.ReadFile(filepath.FromSlash(name)) }
	if err := ResolvePointCaches3D(&cfg, readAsset); err != nil {
		return Emitter3DConfig{}, loaderr.Locate(err, path, data, "")
	}
	if hasFieldFiles3D(cfg) {
		if err := LoadFieldFiles3D(os.DirFS("."), &cfg); err != nil {
			return Emitter3DConfig{}, loaderr.Locate(err, path, data, "")
		}
	}
	return cfg, nil
}

// LoadConfig3DFS reads and decodes a versioned YAML 3D emitter definition file from fsys, loading the point caches its points shapes name and the binary field files its vector fields and SDF grids name from fsys too.
// Like [UnmarshalConfig3DYAML], it refuses a "mesh" shape; use [LoadConfig3DFSWith] for those.
func LoadConfig3DFS(fsys fs.FS, name string) (Emitter3DConfig, error) {
	return LoadConfig3DFSWith(fsys, name, Config3DOptions{})
}

// LoadConfig3DFSWith is [LoadConfig3DFS] that loads the surface of every "mesh" shape through opts.ResolveMeshSurface.
func LoadConfig3DFSWith(fsys fs.FS, name string, opts Config3DOptions) (Emitter3DConfig, error) {
	if fsys == nil {
		return Emitter3DConfig{}, loaderr.WithFile(loaderr.Errorf("", "pass a non-nil fs.FS", "particles: nil fs.FS"), name)
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return Emitter3DConfig{}, loaderr.Locate(err, name, nil, fixReadConfig)
	}
	cfg, err := UnmarshalConfig3DYAMLWith(data, opts)
	if err != nil {
		return Emitter3DConfig{}, loaderr.WithFile(err, name)
	}
	if err := ResolvePointCaches3D(&cfg, func(p string) ([]byte, error) { return fs.ReadFile(fsys, p) }); err != nil {
		return Emitter3DConfig{}, loaderr.Locate(err, name, data, "")
	}
	if err := LoadFieldFiles3D(fsys, &cfg); err != nil {
		return Emitter3DConfig{}, loaderr.Locate(err, name, data, "")
	}
	return cfg, nil
}

// SaveConfig3DFile writes cfg as a versioned YAML 3D emitter definition file to path.
func SaveConfig3DFile(path string, cfg Emitter3DConfig) error {
	data, err := MarshalConfig3DYAML(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func maxParticlesLimit3D(simulation string) int {
	if simulation == SimulationGPU {
		return MaxGPUParticlesLimit
	}
	return MaxParticlesLimit
}

func validateConfig3DLimits(simulation string, maxParticles, fallbackMaxParticles, maxTotalParticles int64, rate float32, lifetimeMin, lifetimeMax time.Duration, at string) error {
	if simulation != "" && simulation != SimulationCPU && simulation != SimulationGPU {
		return loaderr.Errorf(loaderr.Join(at, "simulation"), "set simulation to cpu or gpu", "particles: unknown simulation %q", simulation)
	}
	if fallbackMaxParticles < 0 {
		return loaderr.Errorf(loaderr.Join(at, "fallbackMaxParticles"), fmt.Sprintf("set fallbackMaxParticles to a whole number from 0 to %d", MaxParticlesLimit), "particles: fallbackMaxParticles must not be negative")
	}
	if fallbackMaxParticles > MaxParticlesLimit {
		return loaderr.Errorf(loaderr.Join(at, "fallbackMaxParticles"), fmt.Sprintf("set fallbackMaxParticles to at most %d", MaxParticlesLimit), "particles: fallbackMaxParticles %d exceeds limit %d", fallbackMaxParticles, MaxParticlesLimit)
	}
	maxLimit := int64(maxParticlesLimit3D(simulation))
	if maxParticles < 0 {
		return loaderr.Errorf(loaderr.Join(at, "maxParticles"), fmt.Sprintf("set maxParticles to a whole number from 0 to %d (0 defaults to %d)", maxLimit, defaultMaxParticles), "particles: maxParticles must not be negative")
	}
	if maxParticles > maxLimit {
		return loaderr.Errorf(loaderr.Join(at, "maxParticles"), fmt.Sprintf("set maxParticles to at most %d", maxLimit), "particles: maxParticles %d exceeds limit %d", maxParticles, maxLimit)
	}
	if maxTotalParticles < 0 {
		return loaderr.Errorf(loaderr.Join(at, "maxTotalParticles"), fmt.Sprintf("set maxTotalParticles to a whole number from 0 to %d", MaxParticlesLimit), "particles: maxTotalParticles must not be negative")
	}
	if maxTotalParticles > MaxParticlesLimit {
		return loaderr.Errorf(loaderr.Join(at, "maxTotalParticles"), fmt.Sprintf("set maxTotalParticles to at most %d", MaxParticlesLimit), "particles: maxTotalParticles %d exceeds limit %d", maxTotalParticles, MaxParticlesLimit)
	}
	if !isBadFloat(rate) {
		if rate < 0 {
			return loaderr.Errorf(loaderr.Join(at, "rate"), fmt.Sprintf("set rate to a number from 0 to %d", MaxRateLimit), "particles: rate %g must not be negative", rate)
		}
		if rate > MaxRateLimit {
			return loaderr.Errorf(loaderr.Join(at, "rate"), fmt.Sprintf("set rate to at most %d", MaxRateLimit), "particles: rate %g exceeds limit %d", rate, MaxRateLimit)
		}
	}
	if lifetimeMin < 0 {
		return loaderr.Errorf(loaderr.Join(at, "lifetimeMin"), "set lifetimeMin to a non-negative duration such as \"300ms\" (0 defaults to 1s)", "particles: lifetimeMin %v must not be negative", lifetimeMin)
	}
	if lifetimeMax < 0 {
		return loaderr.Errorf(loaderr.Join(at, "lifetimeMax"), "set lifetimeMax to a non-negative duration such as \"900ms\" (0 defaults to lifetimeMin)", "particles: lifetimeMax %v must not be negative", lifetimeMax)
	}
	return nil
}

func config3DToDoc(cfg Emitter3DConfig, depth int, at string) (*config3DDoc, error) {
	if depth > maxSubEmitterDepth3D {
		field := at
		if field == "" {
			field = "subEmitters"
		}
		return nil, loaderr.Errorf(field, "reduce sub-emitter nesting to at most 4 levels", "particles: 3D sub-emitter depth exceeds maximum (%d)", maxSubEmitterDepth3D)
	}
	if err := validateConfig3DLimits(cfg.Simulation, int64(cfg.MaxParticles), int64(cfg.FallbackMaxParticles), int64(cfg.MaxTotalParticles), cfg.Rate, cfg.LifetimeMin, cfg.LifetimeMax, at); err != nil {
		return nil, err
	}
	if cfg.CollisionRadius < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "collisionRadius"), "set collisionRadius to 0 or greater", "particles: collisionRadius must not be negative")
	}
	if cfg.AlphaCutoff < 0 || cfg.AlphaCutoff > 1 || isBadFloat(cfg.AlphaCutoff) {
		return nil, loaderr.Errorf(loaderr.Join(at, "alphaCutoff"), "set alphaCutoff to a finite number in [0, 1]", "particles: alphaCutoff %g must be in [0, 1]", cfg.AlphaCutoff)
	}
	if cfg.Intensity < 0 || isBadFloat(cfg.Intensity) {
		return nil, loaderr.Errorf(loaderr.Join(at, "intensity"), "set intensity to a finite number >= 0 (1 = default)", "particles: intensity %g must be finite and non-negative", cfg.Intensity)
	}
	for _, s := range cfg.IntensityCurve {
		if s.Value < 0 || isBadFloat(s.Value) || isBadFloat(s.T) {
			return nil, loaderr.Errorf(loaderr.Join(at, "intensityCurve"), "use finite non-negative values in intensityCurve", "particles: intensityCurve values must be finite and non-negative")
		}
	}
	if cfg.StretchMin < 0 || isBadFloat(cfg.StretchMin) {
		return nil, loaderr.Errorf(loaderr.Join(at, "stretchMin"), "set stretchMin to a finite number >= 0", "particles: stretchMin %g must be finite and non-negative", cfg.StretchMin)
	}
	if cfg.StretchMax < 0 || isBadFloat(cfg.StretchMax) {
		return nil, loaderr.Errorf(loaderr.Join(at, "stretchMax"), "set stretchMax to a finite number >= 0", "particles: stretchMax %g must be finite and non-negative", cfg.StretchMax)
	}
	if cfg.StretchMin > 0 && cfg.StretchMax > 0 && cfg.StretchMax < cfg.StretchMin {
		return nil, loaderr.Errorf(loaderr.Join(at, "stretchMax"), "set stretchMax >= stretchMin", "particles: stretchMax %g is less than stretchMin %g", cfg.StretchMax, cfg.StretchMin)
	}
	sortStr := ""
	switch cfg.Sort {
	case SortDefault:
	case SortDepth, SortOldestFirst, SortYoungestFirst, SortNone:
		sortStr = cfg.Sort.String()
	default:
		return nil, loaderr.Errorf(loaderr.Join(at, "sort"), "set sort to depth, oldestFirst, youngestFirst or none", "particles: unknown 3D sort mode %d", cfg.Sort)
	}
	if err := validateFlipbook3D(cfg.Flipbook, loaderr.Join(at, "flipbook")); err != nil {
		return nil, err
	}
	if err := validateTurbulence3D(cfg.Turbulence, loaderr.Join(at, "turbulence")); err != nil {
		return nil, err
	}
	if err := validateConfig3DFloats(cfg); err != nil {
		return nil, err
	}
	if cfg.DragQuadratic < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "dragQuadratic"), "set dragQuadratic to 0 or greater", "particles: dragQuadratic must not be negative")
	}
	if cfg.LimitVelocity.Dampen < 0 || cfg.LimitVelocity.Dampen > 1 {
		return nil, loaderr.Errorf(loaderr.Join(at, "limitVelocity", "dampen"), "set limitVelocity.dampen to a finite number in [0, 1]", "particles: limitVelocity dampen %g must be in [0, 1]", cfg.LimitVelocity.Dampen)
	}
	dirModeStr := ""
	switch cfg.DirectionMode {
	case DirectionModeFixed:
	case DirectionModeShapeNormal:
		dirModeStr = "shapeNormal"
	default:
		return nil, loaderr.Errorf(loaderr.Join(at, "directionMode"), "set directionMode to fixed or shapeNormal", "particles: unknown 3D direction mode %d", cfg.DirectionMode)
	}
	if cfg.Spherize < 0 || cfg.Spherize > 1 || isBadFloat(cfg.Spherize) {
		return nil, loaderr.Errorf(loaderr.Join(at, "spherize"), "set spherize to a finite number in [0, 1]", "particles: spherize %g must be in [0, 1]", cfg.Spherize)
	}
	if cfg.RandomizeDirection < 0 || cfg.RandomizeDirection > 1 || isBadFloat(cfg.RandomizeDirection) {
		return nil, loaderr.Errorf(loaderr.Join(at, "randomizeDirection"), "set randomizeDirection to a finite number in [0, 1]", "particles: randomizeDirection %g must be in [0, 1]", cfg.RandomizeDirection)
	}
	if cfg.RateCurveDuration < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "rateCurveDuration"), "set rateCurveDuration to a non-negative duration such as \"1s\"", "particles: rateCurveDuration %v must not be negative", cfg.RateCurveDuration)
	}
	if cfg.Prewarm < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "prewarm"), "set prewarm to a non-negative duration such as \"1.5s\"", "particles: prewarm %v must not be negative", cfg.Prewarm)
	}
	if err := validateSizeScale3D(cfg.SizeScaleMin, cfg.SizeScaleMax, at); err != nil {
		return nil, err
	}
	overflowStr := ""
	switch cfg.Overflow {
	case OverflowDrop:
	case OverflowKillOldest:
		overflowStr = "killOldest"
	default:
		return nil, loaderr.Errorf(loaderr.Join(at, "overflow"), "set overflow to drop or killOldest", "particles: unknown overflow policy %d", cfg.Overflow)
	}
	shapeDocVal, err := shape3DToDoc(cfg.Shape, loaderr.Join(at, "shape"))
	if err != nil {
		return nil, err
	}
	rateCurveDoc, err := floatCurveToDoc(cfg.RateCurve, loaderr.Join(at, "rateCurve"))
	if err != nil {
		return nil, err
	}
	bursts, err := burstsToDoc(cfg.Bursts, at)
	if err != nil {
		return nil, err
	}
	gravityScaleCurveDoc, err := floatCurveToDoc(cfg.GravityScaleCurve, loaderr.Join(at, "gravityScaleCurve"))
	if err != nil {
		return nil, err
	}
	var volDoc *velocityOverLifetime3DDoc
	if cfg.VelocityOverLifetime.active() || cfg.VelocityOverLifetime.Space != SpaceWorld {
		vxDoc, err := floatCurveToDoc(cfg.VelocityOverLifetime.X, loaderr.Join(at, "velocityOverLifetime", "x"))
		if err != nil {
			return nil, err
		}
		vyDoc, err := floatCurveToDoc(cfg.VelocityOverLifetime.Y, loaderr.Join(at, "velocityOverLifetime", "y"))
		if err != nil {
			return nil, err
		}
		vzDoc, err := floatCurveToDoc(cfg.VelocityOverLifetime.Z, loaderr.Join(at, "velocityOverLifetime", "z"))
		if err != nil {
			return nil, err
		}
		volDoc = &velocityOverLifetime3DDoc{
			X:     vxDoc,
			Y:     vyDoc,
			Z:     vzDoc,
			Space: cfg.VelocityOverLifetime.Space.String(),
		}
	}
	speedModifierDoc, err := floatCurveToDoc(cfg.SpeedModifier, loaderr.Join(at, "speedModifier"))
	if err != nil {
		return nil, err
	}
	var limitVelDoc *limitVelocityDoc
	if len(cfg.LimitVelocity.Speed) > 0 || cfg.LimitVelocity.Dampen != 0 {
		lvSpeedDoc, err := floatCurveToDoc(cfg.LimitVelocity.Speed, loaderr.Join(at, "limitVelocity", "speed"))
		if err != nil {
			return nil, err
		}
		limitVelDoc = &limitVelocityDoc{
			Speed:  lvSpeedDoc,
			Dampen: cfg.LimitVelocity.Dampen,
		}
	}
	orbitDoc, err := floatCurveToDoc(cfg.OrbitVelocity, loaderr.Join(at, "orbitVelocity"))
	if err != nil {
		return nil, err
	}
	radialDoc, err := floatCurveToDoc(cfg.RadialAccel, loaderr.Join(at, "radialAccel"))
	if err != nil {
		return nil, err
	}
	tangentialDoc, err := floatCurveToDoc(cfg.TangentialAccel, loaderr.Join(at, "tangentialAccel"))
	if err != nil {
		return nil, err
	}
	dampingDoc, err := floatCurveToDoc(cfg.Damping, loaderr.Join(at, "damping"))
	if err != nil {
		return nil, err
	}
	sizeCurveDoc, err := floatCurveToDoc(cfg.SizeCurve, loaderr.Join(at, "sizeCurve"))
	if err != nil {
		return nil, err
	}
	sizeCurveMaxDoc, err := floatCurveToDoc(cfg.SizeCurveMax, loaderr.Join(at, "sizeCurveMax"))
	if err != nil {
		return nil, err
	}
	alphaCurveDoc, err := floatCurveToDoc(cfg.AlphaCurve, loaderr.Join(at, "alphaCurve"))
	if err != nil {
		return nil, err
	}
	alphaCurveMaxDoc, err := floatCurveToDoc(cfg.AlphaCurveMax, loaderr.Join(at, "alphaCurveMax"))
	if err != nil {
		return nil, err
	}
	rotCurveDoc, err := floatCurveToDoc(cfg.RotationCurve, loaderr.Join(at, "rotationCurve"))
	if err != nil {
		return nil, err
	}
	rotCurveMaxDoc, err := floatCurveToDoc(cfg.RotationCurveMax, loaderr.Join(at, "rotationCurveMax"))
	if err != nil {
		return nil, err
	}
	colorCurveDoc, err := colorCurveToDoc(cfg.ColorCurve, loaderr.Join(at, "colorCurve"))
	if err != nil {
		return nil, err
	}
	startColorDoc, err := colorCurveToDoc(cfg.StartColor, loaderr.Join(at, "startColor"))
	if err != nil {
		return nil, err
	}
	intensityCurveDoc, err := floatCurveToDoc(cfg.IntensityCurve, loaderr.Join(at, "intensityCurve"))
	if err != nil {
		return nil, err
	}
	if depth == 0 && cfg.Simulation == SimulationGPU {
		if err := refuseCPUOnlyFields3D(cfg, at); err != nil {
			return nil, err
		}
	}
	doc := &config3DDoc{
		Simulation:           cfg.Simulation,
		FallbackMaxParticles: docInt(cfg.FallbackMaxParticles),
		Position:             vec3ToDoc(cfg.Position),
		Direction:            vec3ToDoc(cfg.Direction),
		DirectionMode:        dirModeStr,
		Spherize:             cfg.Spherize,
		RandomizeDirection:   cfg.RandomizeDirection,
		Up:                   vec3ToDoc(cfg.Up),
		Rotation:             quatToDoc(cfg.Rotation),
		Space:                cfg.Space.String(),
		Shape:                shapeDocVal,
		Billboard:            cfg.Billboard.String(),
		Blend:                cfg.Blend.String(),
		AlphaCutoff:          cfg.AlphaCutoff,
		DepthWrite:           cfg.DepthWrite,
		Sort:                 sortStr,
		SortPriority:         docInt(cfg.SortPriority),
		StretchFactor:        cfg.StretchFactor,
		StretchMin:           cfg.StretchMin,
		StretchMax:           cfg.StretchMax,
		Axis:                 vec3ToDoc(cfg.Axis),
		Rate:                 cfg.Rate,
		RateCurve:            rateCurveDoc,
		RateCurveDuration:    docDuration(cfg.RateCurveDuration),
		Bursts:               bursts,
		Prewarm:              docDuration(cfg.Prewarm),
		MaxParticles:         docInt(cfg.MaxParticles),
		Overflow:             overflowStr,
		MaxTotalParticles:    docInt(cfg.MaxTotalParticles),
		LifetimeMin:          docDuration(cfg.LifetimeMin),
		LifetimeMax:          docDuration(cfg.LifetimeMax),
		SpeedMin:             cfg.SpeedMin,
		SpeedMax:             cfg.SpeedMax,
		Spread:               cfg.Spread,
		Drag:                 cfg.Drag,
		DragQuadratic:        cfg.DragQuadratic,
		DragMultipliedBySize: cfg.DragMultipliedBySize,
		Gravity:              vec3ToDoc(cfg.Gravity),
		GravityScale:         cfg.GravityScale,
		GravityScaleCurve:    gravityScaleCurveDoc,
		VelocityOverLifetime: volDoc,
		SpeedModifier:        speedModifierDoc,
		LimitVelocity:        limitVelDoc,
		OrbitVelocity:        orbitDoc,
		RadialAccel:          radialDoc,
		TangentialAccel:      tangentialDoc,
		Damping:              dampingDoc,
		SizeMin:              cfg.SizeMin,
		SizeMax:              cfg.SizeMax,
		SizeScaleMin:         vec3ToDoc(cfg.SizeScaleMin),
		SizeScaleMax:         vec3ToDoc(cfg.SizeScaleMax),
		InitialRotationMin:   cfg.InitialRotationMin,
		InitialRotationMax:   cfg.InitialRotationMax,
		RotationSpeedMin:     cfg.RotationSpeedMin,
		RotationSpeedMax:     cfg.RotationSpeedMax,
		AngularVelocityMin:   vec3ToDoc(cfg.AngularVelocityMin),
		AngularVelocityMax:   vec3ToDoc(cfg.AngularVelocityMax),
		AlignToVelocity:      cfg.AlignToVelocity,
		SizeCurve:            sizeCurveDoc,
		SizeCurveMax:         sizeCurveMaxDoc,
		AlphaCurve:           alphaCurveDoc,
		AlphaCurveMax:        alphaCurveMaxDoc,
		RotationCurve:        rotCurveDoc,
		RotationCurveMax:     rotCurveMaxDoc,
		ColorCurve:           colorCurveDoc,
		StartColor:           startColorDoc,
		Intensity:            cfg.Intensity,
		IntensityCurve:       intensityCurveDoc,
		CollisionRadius:      cfg.CollisionRadius,
		Seed:                 docUint64(cfg.Seed),
	}
	if depth == 0 {
		doc.Version = FormatVersion
	}
	if cfg.Color != 0 {
		c := docColor(cfg.Color)
		doc.Color = &c
	}
	if cfg.Flipbook != (Flipbook3D{}) {
		doc.Flipbook = &flipbook3DDoc{
			Columns:     docInt(cfg.Flipbook.Columns),
			Rows:        docInt(cfg.Flipbook.Rows),
			FPS:         cfg.Flipbook.FPS,
			Offset:      cfg.Flipbook.Offset,
			Loop:        cfg.Flipbook.Loop,
			RandomStart: cfg.Flipbook.RandomStart,
		}
	}
	if len(cfg.Colliders) > 0 {
		doc.Colliders = make([]collider3DDoc, len(cfg.Colliders))
		for i, col := range cfg.Colliders {
			cd, err := collider3DToDoc(col, loaderr.Join(at, "colliders", i))
			if err != nil {
				return nil, err
			}
			doc.Colliders[i] = cd
		}
	}
	if len(cfg.Attractors) > 0 {
		doc.Attractors = make([]attractor3DDoc, len(cfg.Attractors))
		for i, att := range cfg.Attractors {
			ad, err := attractor3DToDoc(att, loaderr.Join(at, "attractors", i))
			if err != nil {
				return nil, err
			}
			doc.Attractors[i] = ad
		}
	}
	if cfg.Turbulence != (Turbulence3D{}) {
		doc.Turbulence = &turbulence3DDoc{
			Strength:         cfg.Turbulence.Strength,
			Scale:            cfg.Turbulence.Scale,
			Speed:            cfg.Turbulence.Speed,
			Seed:             docUint64(cfg.Turbulence.Seed),
			Octaves:          docInt(cfg.Turbulence.Octaves),
			OctaveScale:      cfg.Turbulence.OctaveScale,
			OctaveMultiplier: cfg.Turbulence.OctaveMultiplier,
			Scroll:           vec3ToDoc(cfg.Turbulence.Scroll),
		}
	}
	if cfg.Trail != nil {
		td, err := trail3DToDoc(*cfg.Trail, loaderr.Join(at, "trail"))
		if err != nil {
			return nil, err
		}
		doc.Trail = td
	}
	if len(cfg.SubEmitters) > 0 {
		doc.SubEmitters = make([]subEmitter3DDoc, len(cfg.SubEmitters))
		for i, rule := range cfg.SubEmitters {
			subAt := loaderr.Join(at, "subEmitters", i)
			if rule.Amount < 0 {
				return nil, loaderr.Errorf(loaderr.Join(subAt, "amount"), "set amount to a non-negative integer", "particles: sub-emitter amount must not be negative")
			}
			if rule.Amount > MaxParticlesLimit {
				return nil, loaderr.Errorf(loaderr.Join(subAt, "amount"), fmt.Sprintf("set amount to at most %d", MaxParticlesLimit), "particles: sub-emitter amount %d exceeds limit %d", rule.Amount, MaxParticlesLimit)
			}
			if rule.Frequency < 0 || isBadFloat(rule.Frequency) {
				return nil, loaderr.Errorf(loaderr.Join(subAt, "frequency"), "set frequency to a finite value >= 0", "particles: sub-emitter frequency must be finite and non-negative")
			}
			if rule.Frequency > MaxRateLimit {
				return nil, loaderr.Errorf(loaderr.Join(subAt, "frequency"), fmt.Sprintf("set frequency to at most %d", MaxRateLimit), "particles: sub-emitter frequency %g exceeds limit %d", rule.Frequency, MaxRateLimit)
			}
			if isBadFloat(rule.InheritVelocity) {
				return nil, loaderr.Errorf(loaderr.Join(subAt, "inheritVelocity"), "use a finite inheritVelocity", "particles: sub-emitter inheritVelocity must be finite")
			}
			childDoc, err := config3DToDoc(rule.Config, depth+1, loaderr.Join(subAt, "config"))
			if err != nil {
				return nil, err
			}
			doc.SubEmitters[i] = subEmitter3DDoc{
				Mode:            rule.Mode.String(),
				Amount:          docInt(rule.Amount),
				Frequency:       rule.Frequency,
				InheritVelocity: rule.InheritVelocity,
				Config:          childDoc,
			}
		}
	}
	if len(cfg.DrawPasses) > 0 {
		doc.DrawPasses = make([]drawPass3DDoc, len(cfg.DrawPasses))
		for i, dp := range cfg.DrawPasses {
			if err := validateDrawPass3D(dp, loaderr.Join(at, "drawPasses", i)); err != nil {
				return nil, err
			}
			var paths []string
			if len(dp.MeshPaths) > 0 {
				paths = append([]string(nil), dp.MeshPaths...)
			}
			var weights []float32
			if len(dp.MeshWeights) > 0 {
				weights = append([]float32(nil), dp.MeshWeights...)
			}
			doc.DrawPasses[i] = drawPass3DDoc{
				Kind:        dp.Kind.String(),
				MeshPath:    dp.MeshPath,
				MeshPaths:   paths,
				MeshWeights: weights,
				Material:    dp.Material,
			}
		}
	}
	if cfg.Bounds != nil {
		if err := validateBounds3D(*cfg.Bounds, loaderr.Join(at, "bounds")); err != nil {
			return nil, err
		}
		doc.Bounds = &bounds3DDoc{
			Center: vec3ToDoc(cfg.Bounds.Center),
			Size:   vec3ToDoc(cfg.Bounds.Size),
		}
	}
	return doc, nil
}

func config3DFromDoc(doc *config3DDoc, depth int, at string) (Emitter3DConfig, error) {
	if depth > maxSubEmitterDepth3D {
		field := at
		if field == "" {
			field = "subEmitters"
		}
		return Emitter3DConfig{}, loaderr.Errorf(field, "reduce sub-emitter nesting to at most 4 levels", "particles: 3D sub-emitter depth exceeds maximum (%d)", maxSubEmitterDepth3D)
	}
	if depth > 0 && doc.Version != 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "version"), "remove version from nested sub-emitter configs", "particles: nested 3D sub-emitter config must not carry a version key")
	}
	space, err := parseSimulationSpace(doc.Space)
	if err != nil {
		return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "space"), Problem: err.Error(), Expected: `"world" or "local"`, Fix: "set space to world or local, or remove it for world", Err: err}
	}
	dirMode, err := parseDirectionMode(doc.DirectionMode)
	if err != nil {
		return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "directionMode"), Problem: err.Error(), Expected: `"fixed" or "shapeNormal"`, Fix: "set directionMode to fixed or shapeNormal, or remove it for fixed", Err: err}
	}
	if doc.Spherize < 0 || doc.Spherize > 1 || isBadFloat(doc.Spherize) {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "spherize"), "set spherize to a finite number in [0, 1]", "particles: spherize %g must be in [0, 1]", doc.Spherize)
	}
	if doc.RandomizeDirection < 0 || doc.RandomizeDirection > 1 || isBadFloat(doc.RandomizeDirection) {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "randomizeDirection"), "set randomizeDirection to a finite number in [0, 1]", "particles: randomizeDirection %g must be in [0, 1]", doc.RandomizeDirection)
	}
	shape, err := shape3DFromDoc(doc.Shape, loaderr.Join(at, "shape"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	billboard, err := parseBillboardMode3D(doc.Billboard)
	if err != nil {
		return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "billboard"), Problem: err.Error(), Expected: `"spherical", "cylindrical", "stretched", "horizontal", "fixed" or "velocity"`, Fix: "set billboard to spherical, cylindrical, stretched, horizontal, fixed or velocity, or remove it for spherical", Err: err}
	}
	blend, err := parseParticleBlendMode(doc.Blend)
	if err != nil {
		return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "blend"), Problem: err.Error(), Expected: `"alpha", "additive", "premultiplied", "multiply" or "opaque"`, Fix: "set blend to alpha, additive, premultiplied, multiply or opaque, or remove it for alpha", Err: err}
	}
	sortMode, err := parseParticleSortMode(doc.Sort)
	if err != nil {
		return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "sort"), Problem: err.Error(), Expected: `"depth", "oldestFirst", "youngestFirst" or "none"`, Fix: "set sort to depth, oldestFirst, youngestFirst or none, or remove it for the blend default", Err: err}
	}
	if doc.AlphaCutoff < 0 || doc.AlphaCutoff > 1 || isBadFloat(doc.AlphaCutoff) {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "alphaCutoff"), "set alphaCutoff to a finite number in [0, 1]", "particles: alphaCutoff %g must be in [0, 1]", doc.AlphaCutoff)
	}
	if doc.Intensity < 0 || isBadFloat(doc.Intensity) {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "intensity"), "set intensity to a finite number >= 0 (1 = default)", "particles: intensity %g must be finite and non-negative", doc.Intensity)
	}
	if doc.StretchMin < 0 || isBadFloat(doc.StretchMin) {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "stretchMin"), "set stretchMin to a finite number >= 0", "particles: stretchMin %g must be finite and non-negative", doc.StretchMin)
	}
	if doc.StretchMax < 0 || isBadFloat(doc.StretchMax) {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "stretchMax"), "set stretchMax to a finite number >= 0", "particles: stretchMax %g must be finite and non-negative", doc.StretchMax)
	}
	if doc.StretchMin > 0 && doc.StretchMax > 0 && doc.StretchMax < doc.StretchMin {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "stretchMax"), "set stretchMax >= stretchMin", "particles: stretchMax %g is less than stretchMin %g", doc.StretchMax, doc.StretchMin)
	}
	overflow, err := parseOverflowPolicy(doc.Overflow)
	if err != nil {
		return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "overflow"), Problem: err.Error(), Expected: `"drop" or "killOldest"`, Fix: "set overflow to drop or killOldest, or remove it for drop", Err: err}
	}
	if time.Duration(doc.RateCurveDuration) < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "rateCurveDuration"), "set rateCurveDuration to a non-negative duration such as \"1s\"", "particles: rateCurveDuration %v must not be negative", time.Duration(doc.RateCurveDuration))
	}
	if time.Duration(doc.Prewarm) < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "prewarm"), "set prewarm to a non-negative duration such as \"1.5s\"", "particles: prewarm %v must not be negative", time.Duration(doc.Prewarm))
	}
	sizeScaleMin := vec3FromDoc(doc.SizeScaleMin)
	sizeScaleMax := vec3FromDoc(doc.SizeScaleMax)
	if err := validateSizeScale3D(sizeScaleMin, sizeScaleMax, at); err != nil {
		return Emitter3DConfig{}, err
	}
	rateCurve, err := floatCurveFromDoc(doc.RateCurve, loaderr.Join(at, "rateCurve"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	gravityScaleCurve, err := floatCurveFromDoc(doc.GravityScaleCurve, loaderr.Join(at, "gravityScaleCurve"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	var vol VelocityOverLifetime3D
	if doc.VelocityOverLifetime != nil {
		vx, err := floatCurveFromDoc(doc.VelocityOverLifetime.X, loaderr.Join(at, "velocityOverLifetime", "x"))
		if err != nil {
			return Emitter3DConfig{}, err
		}
		vy, err := floatCurveFromDoc(doc.VelocityOverLifetime.Y, loaderr.Join(at, "velocityOverLifetime", "y"))
		if err != nil {
			return Emitter3DConfig{}, err
		}
		vz, err := floatCurveFromDoc(doc.VelocityOverLifetime.Z, loaderr.Join(at, "velocityOverLifetime", "z"))
		if err != nil {
			return Emitter3DConfig{}, err
		}
		vSpace, err := parseSimulationSpace(doc.VelocityOverLifetime.Space)
		if err != nil {
			return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "velocityOverLifetime", "space"), Problem: err.Error(), Expected: `"world" or "local"`, Fix: "set space to world or local, or remove it for world", Err: err}
		}
		vol = VelocityOverLifetime3D{X: vx, Y: vy, Z: vz, Space: vSpace}
	}
	speedModifier, err := floatCurveFromDoc(doc.SpeedModifier, loaderr.Join(at, "speedModifier"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	var limitVel LimitVelocity
	if doc.LimitVelocity != nil {
		lvSpeed, err := floatCurveFromDoc(doc.LimitVelocity.Speed, loaderr.Join(at, "limitVelocity", "speed"))
		if err != nil {
			return Emitter3DConfig{}, err
		}
		if doc.LimitVelocity.Dampen < 0 || doc.LimitVelocity.Dampen > 1 || isBadFloat(doc.LimitVelocity.Dampen) {
			return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "limitVelocity", "dampen"), "set limitVelocity.dampen to a finite number in [0, 1]", "particles: limitVelocity dampen %g must be in [0, 1]", doc.LimitVelocity.Dampen)
		}
		limitVel = LimitVelocity{Speed: lvSpeed, Dampen: doc.LimitVelocity.Dampen}
	}
	orbitVelocity, err := floatCurveFromDoc(doc.OrbitVelocity, loaderr.Join(at, "orbitVelocity"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	radialAccel, err := floatCurveFromDoc(doc.RadialAccel, loaderr.Join(at, "radialAccel"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	tangentialAccel, err := floatCurveFromDoc(doc.TangentialAccel, loaderr.Join(at, "tangentialAccel"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	damping, err := floatCurveFromDoc(doc.Damping, loaderr.Join(at, "damping"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	sizeCurve, err := floatCurveFromDoc(doc.SizeCurve, loaderr.Join(at, "sizeCurve"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	sizeCurveMax, err := floatCurveFromDoc(doc.SizeCurveMax, loaderr.Join(at, "sizeCurveMax"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	alphaCurve, err := floatCurveFromDoc(doc.AlphaCurve, loaderr.Join(at, "alphaCurve"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	alphaCurveMax, err := floatCurveFromDoc(doc.AlphaCurveMax, loaderr.Join(at, "alphaCurveMax"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	rotCurve, err := floatCurveFromDoc(doc.RotationCurve, loaderr.Join(at, "rotationCurve"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	rotCurveMax, err := floatCurveFromDoc(doc.RotationCurveMax, loaderr.Join(at, "rotationCurveMax"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	colorCurve, err := colorCurveFromDoc(doc.ColorCurve, loaderr.Join(at, "colorCurve"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	startColor, err := colorCurveFromDoc(doc.StartColor, loaderr.Join(at, "startColor"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	intensityCurve, err := floatCurveFromDoc(doc.IntensityCurve, loaderr.Join(at, "intensityCurve"))
	if err != nil {
		return Emitter3DConfig{}, err
	}
	for _, s := range intensityCurve {
		if s.Value < 0 || isBadFloat(s.Value) || isBadFloat(s.T) {
			return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "intensityCurve"), "use finite non-negative values in intensityCurve", "particles: intensityCurve values must be finite and non-negative")
		}
	}
	if err := validateConfig3DLimits(doc.Simulation, int64(doc.MaxParticles), int64(doc.FallbackMaxParticles), int64(doc.MaxTotalParticles), doc.Rate, time.Duration(doc.LifetimeMin), time.Duration(doc.LifetimeMax), at); err != nil {
		return Emitter3DConfig{}, err
	}
	if doc.Drag < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "drag"), "set drag to 0 or greater", "particles: drag must not be negative")
	}
	if doc.DragQuadratic < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "dragQuadratic"), "set dragQuadratic to 0 or greater", "particles: dragQuadratic must not be negative")
	}
	if doc.Spread < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "spread"), "set spread to 0 or greater (in radians)", "particles: spread must not be negative")
	}
	if doc.CollisionRadius < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "collisionRadius"), "set collisionRadius to 0 or greater", "particles: collisionRadius must not be negative")
	}
	bursts, err := burstsFromDoc(doc.Bursts, at)
	if err != nil {
		return Emitter3DConfig{}, err
	}

	var flipbook Flipbook3D
	if doc.Flipbook != nil {
		flipbook = Flipbook3D{
			Columns:     int(doc.Flipbook.Columns),
			Rows:        int(doc.Flipbook.Rows),
			FPS:         doc.Flipbook.FPS,
			Offset:      doc.Flipbook.Offset,
			Loop:        doc.Flipbook.Loop,
			RandomStart: doc.Flipbook.RandomStart,
		}
		if err := validateFlipbook3D(flipbook, loaderr.Join(at, "flipbook")); err != nil {
			return Emitter3DConfig{}, err
		}
	}

	var colliders []Collider3D
	if len(doc.Colliders) > 0 {
		colliders = make([]Collider3D, len(doc.Colliders))
		for i := range doc.Colliders {
			c, err := collider3DFromDoc(&doc.Colliders[i], loaderr.Join(at, "colliders", i))
			if err != nil {
				return Emitter3DConfig{}, err
			}
			colliders[i] = c
		}
	}

	var attractors []Attractor3D
	if len(doc.Attractors) > 0 {
		attractors = make([]Attractor3D, len(doc.Attractors))
		for i := range doc.Attractors {
			a, err := attractor3DFromDoc(&doc.Attractors[i], loaderr.Join(at, "attractors", i))
			if err != nil {
				return Emitter3DConfig{}, err
			}
			attractors[i] = a
		}
	}

	var turb Turbulence3D
	if doc.Turbulence != nil {
		turb = Turbulence3D{
			Strength:         doc.Turbulence.Strength,
			Scale:            doc.Turbulence.Scale,
			Speed:            doc.Turbulence.Speed,
			Seed:             uint64(doc.Turbulence.Seed),
			Octaves:          int(doc.Turbulence.Octaves),
			OctaveScale:      doc.Turbulence.OctaveScale,
			OctaveMultiplier: doc.Turbulence.OctaveMultiplier,
			Scroll:           vec3FromDoc(doc.Turbulence.Scroll),
		}
		if err := validateTurbulence3D(turb, loaderr.Join(at, "turbulence")); err != nil {
			return Emitter3DConfig{}, err
		}
	}

	var trail *Trail3DConfig
	if doc.Trail != nil {
		tc, err := trail3DFromDoc(doc.Trail, loaderr.Join(at, "trail"))
		if err != nil {
			return Emitter3DConfig{}, err
		}
		trail = &tc
	}

	var subEmitters []SubEmitterRule3D
	if len(doc.SubEmitters) > 0 {
		subEmitters = make([]SubEmitterRule3D, len(doc.SubEmitters))
		for i := range doc.SubEmitters {
			sd := &doc.SubEmitters[i]
			subAt := loaderr.Join(at, "subEmitters", i)
			mode, err := parseSubEmitterMode3D(sd.Mode)
			if err != nil {
				return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(subAt, "mode"), Problem: err.Error(), Expected: `"atStart", "atEnd", "atCollision" or "constant"`, Fix: "set mode to atStart, atEnd, atCollision or constant", Err: err}
			}
			if int64(sd.Amount) < 0 {
				return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(subAt, "amount"), "set amount to a non-negative integer", "particles: sub-emitter amount must not be negative")
			}
			if int64(sd.Amount) > MaxParticlesLimit {
				return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(subAt, "amount"), fmt.Sprintf("set amount to at most %d", MaxParticlesLimit), "particles: sub-emitter amount %d exceeds limit %d", int64(sd.Amount), MaxParticlesLimit)
			}
			if sd.Frequency < 0 || isBadFloat(sd.Frequency) {
				return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(subAt, "frequency"), "set frequency to a finite value >= 0", "particles: sub-emitter frequency must be finite and non-negative")
			}
			if sd.Frequency > MaxRateLimit {
				return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(subAt, "frequency"), fmt.Sprintf("set frequency to at most %d", MaxRateLimit), "particles: sub-emitter frequency %g exceeds limit %d", sd.Frequency, MaxRateLimit)
			}
			if isBadFloat(sd.InheritVelocity) {
				return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(subAt, "inheritVelocity"), "use a finite inheritVelocity", "particles: sub-emitter inheritVelocity must be finite")
			}
			var childCfg Emitter3DConfig
			if sd.Config != nil {
				childCfg, err = config3DFromDoc(sd.Config, depth+1, loaderr.Join(subAt, "config"))
				if err != nil {
					return Emitter3DConfig{}, err
				}
			} else if depth+1 > maxSubEmitterDepth3D {
				return Emitter3DConfig{}, loaderr.Errorf(subAt, "reduce sub-emitter nesting to at most 4 levels", "particles: 3D sub-emitter depth exceeds maximum (%d)", maxSubEmitterDepth3D)
			}
			subEmitters[i] = SubEmitterRule3D{
				Mode:            mode,
				Config:          childCfg,
				Amount:          int(sd.Amount),
				Frequency:       sd.Frequency,
				InheritVelocity: sd.InheritVelocity,
			}
		}
	}

	var drawPasses []DrawPass3D
	if len(doc.DrawPasses) > 0 {
		drawPasses = make([]DrawPass3D, len(doc.DrawPasses))
		for i := range doc.DrawPasses {
			k, err := parseDrawPass3DKind(doc.DrawPasses[i].Kind)
			if err != nil {
				return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "drawPasses", i, "kind"), Problem: err.Error(), Expected: `"quad", "mesh" or "trail"`, Fix: "set draw pass kind to quad, mesh or trail", Err: err}
			}
			dp := DrawPass3D{
				Kind:        k,
				MeshPath:    doc.DrawPasses[i].MeshPath,
				MeshPaths:   append([]string(nil), doc.DrawPasses[i].MeshPaths...),
				MeshWeights: append([]float32(nil), doc.DrawPasses[i].MeshWeights...),
				Material:    doc.DrawPasses[i].Material,
			}
			if err := validateDrawPass3D(dp, loaderr.Join(at, "drawPasses", i)); err != nil {
				return Emitter3DConfig{}, err
			}
			drawPasses[i] = dp
		}
	}

	var bounds *Bounds3D
	if doc.Bounds != nil {
		b := Bounds3D{
			Center: vec3FromDoc(doc.Bounds.Center),
			Size:   vec3FromDoc(doc.Bounds.Size),
		}
		if err := validateBounds3D(b, loaderr.Join(at, "bounds")); err != nil {
			return Emitter3DConfig{}, err
		}
		bounds = &b
	}

	cfg := Emitter3DConfig{
		Simulation:           doc.Simulation,
		FallbackMaxParticles: int(doc.FallbackMaxParticles),
		Position:             vec3FromDoc(doc.Position),
		Direction:            vec3FromDoc(doc.Direction),
		DirectionMode:        dirMode,
		Spherize:             doc.Spherize,
		RandomizeDirection:   doc.RandomizeDirection,
		Up:                   vec3FromDoc(doc.Up),
		Rotation:             quatFromDoc(doc.Rotation),
		Space:                space,
		Shape:                shape,
		Billboard:            billboard,
		Blend:                blend,
		AlphaCutoff:          doc.AlphaCutoff,
		DepthWrite:           doc.DepthWrite,
		Sort:                 sortMode,
		SortPriority:         int(doc.SortPriority),
		StretchFactor:        doc.StretchFactor,
		StretchMin:           doc.StretchMin,
		StretchMax:           doc.StretchMax,
		Axis:                 vec3FromDoc(doc.Axis),
		Rate:                 doc.Rate,
		RateCurve:            rateCurve,
		RateCurveDuration:    time.Duration(doc.RateCurveDuration),
		Bursts:               bursts,
		Prewarm:              time.Duration(doc.Prewarm),
		MaxParticles:         int(doc.MaxParticles),
		Overflow:             overflow,
		MaxTotalParticles:    int(doc.MaxTotalParticles),
		LifetimeMin:          time.Duration(doc.LifetimeMin),
		LifetimeMax:          time.Duration(doc.LifetimeMax),
		SpeedMin:             doc.SpeedMin,
		SpeedMax:             doc.SpeedMax,
		Spread:               doc.Spread,
		Drag:                 doc.Drag,
		DragQuadratic:        doc.DragQuadratic,
		DragMultipliedBySize: doc.DragMultipliedBySize,
		Gravity:              vec3FromDoc(doc.Gravity),
		GravityScale:         doc.GravityScale,
		GravityScaleCurve:    gravityScaleCurve,
		VelocityOverLifetime: vol,
		SpeedModifier:        speedModifier,
		LimitVelocity:        limitVel,
		OrbitVelocity:        orbitVelocity,
		RadialAccel:          radialAccel,
		TangentialAccel:      tangentialAccel,
		Damping:              damping,
		SizeMin:              doc.SizeMin,
		SizeMax:              doc.SizeMax,
		SizeScaleMin:         sizeScaleMin,
		SizeScaleMax:         sizeScaleMax,
		InitialRotationMin:   doc.InitialRotationMin,
		InitialRotationMax:   doc.InitialRotationMax,
		RotationSpeedMin:     doc.RotationSpeedMin,
		RotationSpeedMax:     doc.RotationSpeedMax,
		AngularVelocityMin:   vec3FromDoc(doc.AngularVelocityMin),
		AngularVelocityMax:   vec3FromDoc(doc.AngularVelocityMax),
		AlignToVelocity:      doc.AlignToVelocity,
		SizeCurve:            sizeCurve,
		SizeCurveMax:         sizeCurveMax,
		AlphaCurve:           alphaCurve,
		AlphaCurveMax:        alphaCurveMax,
		RotationCurve:        rotCurve,
		RotationCurveMax:     rotCurveMax,
		ColorCurve:           colorCurve,
		StartColor:           startColor,
		Intensity:            doc.Intensity,
		IntensityCurve:       intensityCurve,
		Flipbook:             flipbook,
		CollisionRadius:      doc.CollisionRadius,
		Colliders:            colliders,
		Attractors:           attractors,
		Turbulence:           turb,
		Trail:                trail,
		SubEmitters:          subEmitters,
		DrawPasses:           drawPasses,
		Bounds:               bounds,
		Seed:                 uint64(doc.Seed),
	}
	if doc.Color != nil {
		cfg.Color = core.Color(*doc.Color)
	}
	if err := validateConfig3DFloats(cfg); err != nil {
		return Emitter3DConfig{}, loaderr.Errorf(at, "use finite numbers throughout the 3D emitter definition", "%w", err)
	}
	// Refused at load rather than when a device without compute falls back to the CPU, so whether a file loads never depends on the device.
	if depth == 0 && cfg.Simulation == SimulationGPU {
		if err := refuseCPUOnlyFields3D(cfg, at); err != nil {
			return Emitter3DConfig{}, err
		}
	}
	return cfg, nil
}

func validateBounds3D(b Bounds3D, at string) error {
	if !b.Center.IsFinite() {
		return loaderr.Errorf(loaderr.Join(at, "center"), "use finite coordinates for bounds.center", "particles: bounds center contains NaN or Inf")
	}
	if !b.Size.IsFinite() {
		return loaderr.Errorf(loaderr.Join(at, "size"), "use finite extents for bounds.size", "particles: bounds size contains NaN or Inf")
	}
	if b.Size.X < 0 || b.Size.Y < 0 || b.Size.Z < 0 {
		return loaderr.Errorf(loaderr.Join(at, "size"), "set bounds.size components to 0 or greater", "particles: bounds size must not be negative")
	}
	return nil
}

func validateSizeScale3D(lo, hi math3d.Vec3, at string) error {
	if !lo.IsFinite() {
		return loaderr.Errorf(loaderr.Join(at, "sizeScaleMin"), "use finite components for sizeScaleMin", "particles: sizeScaleMin contains NaN or Inf")
	}
	if !hi.IsFinite() {
		return loaderr.Errorf(loaderr.Join(at, "sizeScaleMax"), "use finite components for sizeScaleMax", "particles: sizeScaleMax contains NaN or Inf")
	}
	if lo.X < 0 || lo.Y < 0 || lo.Z < 0 {
		return loaderr.Errorf(loaderr.Join(at, "sizeScaleMin"), "set sizeScaleMin components to 0 or greater", "particles: sizeScaleMin must not be negative")
	}
	if hi.X < 0 || hi.Y < 0 || hi.Z < 0 {
		return loaderr.Errorf(loaderr.Join(at, "sizeScaleMax"), "set sizeScaleMax components to 0 or greater", "particles: sizeScaleMax must not be negative")
	}
	if (hi.X > 0 && hi.X < lo.X) || (hi.Y > 0 && hi.Y < lo.Y) || (hi.Z > 0 && hi.Z < lo.Z) {
		return loaderr.Errorf(loaderr.Join(at, "sizeScaleMax"), "set sizeScaleMax components >= sizeScaleMin or 0 to match sizeScaleMin", "particles: sizeScaleMax must not be less than sizeScaleMin")
	}
	return nil
}

func validateFlipbook3D(f Flipbook3D, at string) error {
	if f.Columns < 0 {
		return loaderr.Errorf(loaderr.Join(at, "columns"), "set columns to a non-negative integer", "particles: flipbook columns must not be negative")
	}
	if f.Rows < 0 {
		return loaderr.Errorf(loaderr.Join(at, "rows"), "set rows to a non-negative integer", "particles: flipbook rows must not be negative")
	}
	if f.FPS < 0 || isBadFloat(f.FPS) {
		return loaderr.Errorf(loaderr.Join(at, "fps"), "set fps to a finite number >= 0", "particles: flipbook fps must be finite and non-negative")
	}
	if f.Offset < 0 || isBadFloat(f.Offset) {
		return loaderr.Errorf(loaderr.Join(at, "offset"), "set offset to a finite number >= 0", "particles: flipbook offset must be finite and non-negative")
	}
	return nil
}

func validateTurbulence3D(t Turbulence3D, at string) error {
	if t.Strength < 0 || isBadFloat(t.Strength) {
		return loaderr.Errorf(loaderr.Join(at, "strength"), "set strength to a finite number >= 0", "particles: turbulence strength must be finite and non-negative")
	}
	if t.Scale < 0 || isBadFloat(t.Scale) {
		return loaderr.Errorf(loaderr.Join(at, "scale"), "set scale to a finite number >= 0", "particles: turbulence scale must be finite and non-negative")
	}
	if isBadFloat(t.Speed) {
		return loaderr.Errorf(loaderr.Join(at, "speed"), "set speed to a finite number", "particles: turbulence speed must be finite")
	}
	if t.Octaves < 0 || t.Octaves > 8 {
		return loaderr.Errorf(loaderr.Join(at, "octaves"), "set octaves to an integer in 1..8 (or omit for 1)", "particles: turbulence octaves %d must be in [0, 8]", t.Octaves)
	}
	if t.OctaveScale < 0 || isBadFloat(t.OctaveScale) {
		return loaderr.Errorf(loaderr.Join(at, "octaveScale"), "set octaveScale to a finite number >= 0 (0 defaults to 2)", "particles: turbulence octaveScale must be finite and non-negative")
	}
	if t.OctaveMultiplier < 0 || isBadFloat(t.OctaveMultiplier) {
		return loaderr.Errorf(loaderr.Join(at, "octaveMultiplier"), "set octaveMultiplier to a finite number >= 0 (0 defaults to 0.5)", "particles: turbulence octaveMultiplier must be finite and non-negative")
	}
	if !t.Scroll.IsFinite() {
		return loaderr.Errorf(loaderr.Join(at, "scroll"), "set scroll components to finite numbers", "particles: turbulence scroll must be finite")
	}
	return nil
}

func collider3DToDoc(c Collider3D, at string) (collider3DDoc, error) {
	if c.Bounce < 0 || isBadFloat(c.Bounce) {
		return collider3DDoc{}, loaderr.Errorf(loaderr.Join(at, "bounce"), "set bounce to a finite number >= 0", "particles: collider bounce must be finite and non-negative")
	}
	if c.Friction < 0 || c.Friction > 1 || isBadFloat(c.Friction) {
		return collider3DDoc{}, loaderr.Errorf(loaderr.Join(at, "friction"), "set friction to a finite number in [0, 1]", "particles: collider friction must be in [0, 1]")
	}
	if c.Radius < 0 || isBadFloat(c.Radius) {
		return collider3DDoc{}, loaderr.Errorf(loaderr.Join(at, "radius"), "set radius to a finite number >= 0", "particles: collider radius must be finite and non-negative")
	}
	if c.Size.X < 0 || c.Size.Y < 0 || c.Size.Z < 0 {
		return collider3DDoc{}, loaderr.Errorf(loaderr.Join(at, "size"), "set collider size components to >= 0", "particles: collider size must not be negative")
	}
	if !c.Position.IsFinite() || !c.Normal.IsFinite() || !c.Size.IsFinite() ||
		isBadFloat(c.Rotation.X) || isBadFloat(c.Rotation.Y) || isBadFloat(c.Rotation.Z) || isBadFloat(c.Rotation.W) {
		return collider3DDoc{}, loaderr.Errorf(at, "use finite numbers in collider definitions", "particles: collider contains NaN or Inf")
	}
	if c.Scale < 0 || isBadFloat(c.Scale) {
		return collider3DDoc{}, loaderr.Errorf(loaderr.Join(at, "scale"), "set scale to a finite number > 0, or remove it for 1", "particles: collider scale must be finite and non-negative")
	}
	if c.Scale != 0 && c.Kind != Collider3DSDF {
		return collider3DDoc{}, loaderr.Errorf(loaderr.Join(at, "scale"), "remove scale; only an sdf collider takes it", "particles: %s collider has a scale", c.Kind)
	}
	if c.LifetimeLoss < 0 || c.LifetimeLoss > 1 || isBadFloat(c.LifetimeLoss) {
		return collider3DDoc{}, loaderr.Errorf(loaderr.Join(at, "lifetimeLoss"), "set lifetimeLoss to a finite number in [0, 1]", "particles: collider lifetimeLoss must be in [0, 1]")
	}
	if c.MinKillSpeed < 0 || isBadFloat(c.MinKillSpeed) {
		return collider3DDoc{}, loaderr.Errorf(loaderr.Join(at, "minKillSpeed"), "set minKillSpeed to a finite number >= 0", "particles: collider minKillSpeed must be finite and non-negative")
	}
	modeStr := ""
	switch c.Mode {
	case CollideNone:
	case CollideBounce, CollideStop, CollideStick, CollideKill:
		modeStr = c.Mode.String()
	default:
		return collider3DDoc{}, loaderr.Errorf(loaderr.Join(at, "mode"), "set mode to bounce, stop, stick or kill", "particles: unknown 3D collider mode %d", c.Mode)
	}
	if c.Kill && c.Mode != CollideNone && c.Mode != CollideKill {
		return collider3DDoc{}, loaderr.Errorf(loaderr.Join(at, "kill"), "remove kill: true or set mode: kill", "particles: collider sets both kill: true and mode: %s", modeStr)
	}
	d := collider3DDoc{
		Kind:         c.Kind.String(),
		Position:     vec3ToDoc(c.Position),
		Normal:       vec3ToDoc(c.Normal),
		Size:         vec3ToDoc(c.Size),
		Radius:       c.Radius,
		Rotation:     quatToDoc(c.Rotation),
		Scale:        c.Scale,
		Mode:         modeStr,
		Bounce:       c.Bounce,
		Friction:     c.Friction,
		Kill:         c.Kill,
		LifetimeLoss: c.LifetimeLoss,
		MinKillSpeed: c.MinKillSpeed,
	}
	if c.SDF != nil {
		sdfAt := loaderr.Join(at, "sdf")
		if c.Kind != Collider3DSDF {
			return collider3DDoc{}, loaderr.Errorf(sdfAt, "use kind: sdf or remove sdf from this collider", "particles: %s collider does not accept an sdf grid", c.Kind)
		}
		if err := validateSDFGrid3D(c.SDF, sdfAt); err != nil {
			return collider3DDoc{}, err
		}
		d.SDF = &sdfGrid3DDoc{
			Min:   vec3ToDoc(c.SDF.Min),
			Max:   vec3ToDoc(c.SDF.Max),
			SizeX: docInt(c.SDF.SizeX),
			SizeY: docInt(c.SDF.SizeY),
			SizeZ: docInt(c.SDF.SizeZ),
		}
		if c.SDF.File != "" {
			d.SDF.File = c.SDF.File
			d.SDF.Encoding = fieldEncodingToDoc(c.SDF.Encoding)
		} else {
			d.SDF.Distances = append([]float32(nil), c.SDF.Distances...)
		}
	}
	if c.HeightGrid != nil {
		hgAt := loaderr.Join(at, "heightGrid")
		if c.Kind != Collider3DHeightField {
			return collider3DDoc{}, loaderr.Errorf(hgAt, "use kind: heightfield or remove heightGrid from this collider", "particles: %s collider does not accept a heightGrid", c.Kind)
		}
		if err := validateHeightGrid3D(c.HeightGrid, hgAt); err != nil {
			return collider3DDoc{}, err
		}
		d.HeightGrid = &heightGrid3DDoc{
			Origin:      vec3ToDoc(c.HeightGrid.Origin),
			CellSize:    c.HeightGrid.CellSize,
			HeightScale: c.HeightGrid.HeightScale,
			Cols:        docInt(c.HeightGrid.Cols),
			Rows:        docInt(c.HeightGrid.Rows),
			Heights:     append([]float32(nil), c.HeightGrid.Heights...),
		}
	}
	return d, nil
}

func collider3DFromDoc(d *collider3DDoc, at string) (Collider3D, error) {
	k, err := parseCollider3DKind(d.Kind)
	if err != nil {
		return Collider3D{}, &loaderr.Error{Field: loaderr.Join(at, "kind"), Problem: err.Error(), Expected: `"plane", "box", "sphere", "sdf", "heightfield" or "raycast"`, Fix: "set collider kind to plane, box, sphere, sdf, heightfield or raycast", Err: err}
	}
	var mode CollisionMode
	if d.Mode != "" {
		switch d.Mode {
		case "bounce":
			mode = CollideBounce
		case "stop":
			mode = CollideStop
		case "stick":
			mode = CollideStick
		case "kill":
			mode = CollideKill
		default:
			return Collider3D{}, &loaderr.Error{
				Field:    loaderr.Join(at, "mode"),
				Problem:  fmt.Sprintf("particles: unknown 3D collider mode %q", d.Mode),
				Expected: `"bounce", "stop", "stick" or "kill"`,
				Fix:      "set collider mode to bounce, stop, stick or kill",
			}
		}
	}
	c := Collider3D{
		Kind:         k,
		Position:     vec3FromDoc(d.Position),
		Normal:       vec3FromDoc(d.Normal),
		Size:         vec3FromDoc(d.Size),
		Radius:       d.Radius,
		Rotation:     quatFromDoc(d.Rotation),
		Scale:        d.Scale,
		Mode:         mode,
		Bounce:       d.Bounce,
		Friction:     d.Friction,
		Kill:         d.Kill,
		LifetimeLoss: d.LifetimeLoss,
		MinKillSpeed: d.MinKillSpeed,
	}
	if d.SDF != nil {
		enc, err := fieldEncodingFromDoc(d.SDF.File, d.SDF.Encoding, len(d.SDF.Distances) > 0, loaderr.Join(at, "sdf"), "distances")
		if err != nil {
			return Collider3D{}, err
		}
		c.SDF = &SDFGrid3D{
			Min:       vec3FromDoc(d.SDF.Min),
			Max:       vec3FromDoc(d.SDF.Max),
			SizeX:     int(d.SDF.SizeX),
			SizeY:     int(d.SDF.SizeY),
			SizeZ:     int(d.SDF.SizeZ),
			File:      d.SDF.File,
			Encoding:  enc,
			Distances: append([]float32(nil), d.SDF.Distances...),
		}
	}
	if d.HeightGrid != nil {
		c.HeightGrid = &HeightGrid3D{
			Origin:      vec3FromDoc(d.HeightGrid.Origin),
			CellSize:    d.HeightGrid.CellSize,
			HeightScale: d.HeightGrid.HeightScale,
			Cols:        int(d.HeightGrid.Cols),
			Rows:        int(d.HeightGrid.Rows),
			Heights:     append([]float32(nil), d.HeightGrid.Heights...),
		}
	}
	if _, err := collider3DToDoc(c, at); err != nil {
		return Collider3D{}, err
	}
	return c, nil
}

func validateSDFGrid3D(g *SDFGrid3D, at string) error {
	if g.SizeX < 2 || g.SizeY < 2 || g.SizeZ < 2 {
		return loaderr.Errorf(at, "set SDF sizeX, sizeY and sizeZ to at least 2", "particles: SDF grid dimensions must be at least 2")
	}
	if !g.Min.IsFinite() || !g.Max.IsFinite() || !(g.Max.X > g.Min.X && g.Max.Y > g.Min.Y && g.Max.Z > g.Min.Z) {
		return loaderr.Errorf(at, "set finite SDF min < max bounds", "particles: SDF grid bounds must be finite with min < max")
	}
	if err := validateFieldFile(g.File, g.Encoding, g.SizeX, g.SizeY, g.SizeZ, 1, at, "SDF"); err != nil {
		return err
	}
	n := len(g.Distances)
	if g.File != "" && n == 0 {
		// The distances live in File and are not loaded yet.
		return nil
	}
	if g.SizeX > n/g.SizeY || g.SizeX*g.SizeY > n/g.SizeZ || g.SizeX*g.SizeY*g.SizeZ != n {
		return loaderr.Errorf(at, "provide exactly sizeX*sizeY*sizeZ distances", "particles: SDF grid distance count %d does not match %dx%dx%d", n, g.SizeX, g.SizeY, g.SizeZ)
	}
	for _, v := range g.Distances {
		if isBadFloat(v) {
			return loaderr.Errorf(at, "use finite SDF distances", "particles: SDF grid contains NaN or Inf")
		}
	}
	return nil
}

func validateHeightGrid3D(h *HeightGrid3D, at string) error {
	if h.Cols < 2 || h.Rows < 2 {
		return loaderr.Errorf(at, "set heightGrid cols and rows to at least 2", "particles: heightGrid cols and rows must be at least 2")
	}
	if !(h.CellSize > 0) || isBadFloat(h.CellSize) || isBadFloat(h.HeightScale) || !h.Origin.IsFinite() {
		return loaderr.Errorf(at, "set finite heightGrid origin, heightScale and positive cellSize", "particles: invalid heightGrid parameters")
	}
	n := len(h.Heights)
	if h.Rows > n/h.Cols || h.Cols*h.Rows != n {
		return loaderr.Errorf(at, "provide exactly cols*rows heights", "particles: heightGrid height count %d does not match %dx%d", n, h.Cols, h.Rows)
	}
	for _, v := range h.Heights {
		if isBadFloat(v) {
			return loaderr.Errorf(at, "use finite heights", "particles: heightGrid contains NaN or Inf")
		}
	}
	return nil
}

func attractor3DToDoc(a Attractor3D, at string) (attractor3DDoc, error) {
	if a.Radius < 0 || isBadFloat(a.Radius) {
		return attractor3DDoc{}, loaderr.Errorf(loaderr.Join(at, "radius"), "set radius to a finite number >= 0", "particles: attractor radius must be finite and non-negative")
	}
	if a.Size.X < 0 || a.Size.Y < 0 || a.Size.Z < 0 {
		return attractor3DDoc{}, loaderr.Errorf(loaderr.Join(at, "size"), "set attractor size components to >= 0", "particles: attractor size must not be negative")
	}
	if isBadFloat(a.Strength) {
		return attractor3DDoc{}, loaderr.Errorf(loaderr.Join(at, "strength"), "set strength to a finite number", "particles: attractor strength must be finite")
	}
	if a.Attenuation < 0 || isBadFloat(a.Attenuation) {
		return attractor3DDoc{}, loaderr.Errorf(loaderr.Join(at, "attenuation"), "set attenuation to a finite number >= 0", "particles: attractor attenuation must be finite and non-negative")
	}
	if a.Directionality < 0 || a.Directionality > 1 || isBadFloat(a.Directionality) {
		return attractor3DDoc{}, loaderr.Errorf(loaderr.Join(at, "directionality"), "set directionality in [0, 1]", "particles: attractor directionality must be in [0, 1]")
	}
	if !a.Position.IsFinite() || !a.Size.IsFinite() || !a.Direction.IsFinite() ||
		isBadFloat(a.Rotation.X) || isBadFloat(a.Rotation.Y) || isBadFloat(a.Rotation.Z) || isBadFloat(a.Rotation.W) {
		return attractor3DDoc{}, loaderr.Errorf(at, "use finite numbers in attractor definitions", "particles: attractor contains NaN or Inf")
	}
	if a.Tightness < 0 || a.Tightness > 1 || isBadFloat(a.Tightness) {
		return attractor3DDoc{}, loaderr.Errorf(loaderr.Join(at, "tightness"), "set tightness in [0, 1]", "particles: attractor tightness must be in [0, 1]")
	}
	if a.Tightness != 0 && a.Kind != Attractor3DVectorField {
		return attractor3DDoc{}, loaderr.Errorf(loaderr.Join(at, "tightness"), "remove tightness; only a vectorField attractor takes it", "particles: %s attractor has a tightness", a.Kind)
	}
	d := attractor3DDoc{
		Kind:           a.Kind.String(),
		Position:       vec3ToDoc(a.Position),
		Rotation:       quatToDoc(a.Rotation),
		Radius:         a.Radius,
		Size:           vec3ToDoc(a.Size),
		Strength:       a.Strength,
		Attenuation:    a.Attenuation,
		Directionality: a.Directionality,
		Direction:      vec3ToDoc(a.Direction),
		Tightness:      a.Tightness,
	}
	if a.VectorField != nil {
		vfAt := loaderr.Join(at, "vectorField")
		if a.Kind != Attractor3DVectorField {
			return attractor3DDoc{}, loaderr.Errorf(vfAt, "use kind: vectorField or remove vectorField from this attractor", "particles: %s attractor does not accept a vectorField", a.Kind)
		}
		if err := validateVectorField3D(a.VectorField, vfAt); err != nil {
			return attractor3DDoc{}, err
		}
		d.VectorField = &vectorField3DDoc{
			Min:   vec3ToDoc(a.VectorField.Min),
			Max:   vec3ToDoc(a.VectorField.Max),
			SizeX: docInt(a.VectorField.SizeX),
			SizeY: docInt(a.VectorField.SizeY),
			SizeZ: docInt(a.VectorField.SizeZ),
		}
		if a.VectorField.File != "" {
			d.VectorField.File = a.VectorField.File
			d.VectorField.Encoding = fieldEncodingToDoc(a.VectorField.Encoding)
		} else {
			vecs := make([]vec3Doc, len(a.VectorField.Vectors))
			for i, v := range a.VectorField.Vectors {
				vecs[i] = vec3ToDocAlways(v)
			}
			d.VectorField.Vectors = vecs
		}
	}
	return d, nil
}

func attractor3DFromDoc(d *attractor3DDoc, at string) (Attractor3D, error) {
	k, err := parseAttractor3DKind(d.Kind)
	if err != nil {
		return Attractor3D{}, &loaderr.Error{Field: loaderr.Join(at, "kind"), Problem: err.Error(), Expected: `"sphere", "box" or "vectorField"`, Fix: "set attractor kind to sphere, box or vectorField", Err: err}
	}
	a := Attractor3D{
		Kind:           k,
		Position:       vec3FromDoc(d.Position),
		Rotation:       quatFromDoc(d.Rotation),
		Radius:         d.Radius,
		Size:           vec3FromDoc(d.Size),
		Strength:       d.Strength,
		Attenuation:    d.Attenuation,
		Directionality: d.Directionality,
		Direction:      vec3FromDoc(d.Direction),
		Tightness:      d.Tightness,
	}
	if d.VectorField != nil {
		enc, err := fieldEncodingFromDoc(d.VectorField.File, d.VectorField.Encoding, len(d.VectorField.Vectors) > 0, loaderr.Join(at, "vectorField"), "vectors")
		if err != nil {
			return Attractor3D{}, err
		}
		var vecs []math3d.Vec3
		if len(d.VectorField.Vectors) > 0 {
			vecs = make([]math3d.Vec3, len(d.VectorField.Vectors))
			for i, vd := range d.VectorField.Vectors {
				vecs[i] = math3d.Vec3{X: vd.X, Y: vd.Y, Z: vd.Z}
			}
		}
		a.VectorField = &VectorField3D{
			Min:      vec3FromDoc(d.VectorField.Min),
			Max:      vec3FromDoc(d.VectorField.Max),
			SizeX:    int(d.VectorField.SizeX),
			SizeY:    int(d.VectorField.SizeY),
			SizeZ:    int(d.VectorField.SizeZ),
			File:     d.VectorField.File,
			Encoding: enc,
			Vectors:  vecs,
		}
	}
	if _, err := attractor3DToDoc(a, at); err != nil {
		return Attractor3D{}, err
	}
	return a, nil
}

func validateVectorField3D(f *VectorField3D, at string) error {
	if f.SizeX < 2 || f.SizeY < 2 || f.SizeZ < 2 {
		return loaderr.Errorf(at, "set vectorField sizeX, sizeY and sizeZ to at least 2", "particles: vectorField dimensions must be at least 2")
	}
	if !f.Min.IsFinite() || !f.Max.IsFinite() || !(f.Max.X > f.Min.X && f.Max.Y > f.Min.Y && f.Max.Z > f.Min.Z) {
		return loaderr.Errorf(at, "set finite vectorField min < max bounds", "particles: vectorField bounds must be finite with min < max")
	}
	if err := validateFieldFile(f.File, f.Encoding, f.SizeX, f.SizeY, f.SizeZ, 3, at, "vectorField"); err != nil {
		return err
	}
	n := len(f.Vectors)
	if f.File != "" && n == 0 {
		// The vectors live in File and are not loaded yet.
		return nil
	}
	if f.SizeX > n/f.SizeY || f.SizeX*f.SizeY > n/f.SizeZ || f.SizeX*f.SizeY*f.SizeZ != n {
		return loaderr.Errorf(at, "provide exactly sizeX*sizeY*sizeZ vectors", "particles: vectorField vector count %d does not match %dx%dx%d", n, f.SizeX, f.SizeY, f.SizeZ)
	}
	for _, v := range f.Vectors {
		if !v.IsFinite() {
			return loaderr.Errorf(at, "use finite vectors in vectorField", "particles: vectorField contains NaN or Inf")
		}
	}
	return nil
}

// validateFieldFile checks a field's File and Encoding: File, when set, is a slash-separated project path and the grid's byte size fits an int; without File, Encoding stays float32, as only a file has an encoding.
func validateFieldFile(file string, enc FieldEncoding3D, sx, sy, sz, comps int, field, what string) error {
	if !enc.valid() {
		return loaderr.Errorf(loaderr.Join(field, "encoding"), "set encoding to float32 or float16", "particles: %s encoding %d is unknown", what, enc)
	}
	if file == "" {
		if enc != FieldFloat32 {
			return loaderr.Errorf(loaderr.Join(field, "encoding"), "remove encoding, or set file to the binary file it describes", "particles: %s has an encoding but no file", what)
		}
		return nil
	}
	if !validFieldFile(file) {
		return loaderr.Errorf(loaderr.Join(field, "file"), "write the field file's path from the project root with slashes, such as fields/wind.vf.bin", "particles: %s file %q must be a slash-separated path relative to the project root", what, file)
	}
	if _, ok := fieldByteLen(sx, sy, sz, comps, enc); !ok {
		return loaderr.Errorf(loaderr.Join(field, "file"), "use a smaller grid", "particles: %s grid %dx%dx%d is too large for a field file", what, sx, sy, sz)
	}
	return nil
}

// fieldEncodingToDoc returns enc's YAML name, or "" for the float32 default.
func fieldEncodingToDoc(enc FieldEncoding3D) string {
	if enc == FieldFloat32 {
		return ""
	}
	return enc.String()
}

// fieldEncodingFromDoc parses a field document's encoding and refuses a document that sets both file and its inline samples (named inline).
func fieldEncodingFromDoc(file, enc string, hasInline bool, field, inline string) (FieldEncoding3D, error) {
	if file != "" && hasInline {
		return 0, loaderr.Errorf(loaderr.Join(field, "file"), "remove "+inline+" or file; a field holds its samples in one of them", "particles: field sets both file and %s", inline)
	}
	if file == "" && enc != "" {
		return 0, loaderr.Errorf(loaderr.Join(field, "encoding"), "remove encoding, or set file to the binary file it describes", "particles: field has an encoding but no file")
	}
	e, err := parseFieldEncoding3D(enc)
	if err != nil {
		return 0, &loaderr.Error{Field: loaderr.Join(field, "encoding"), Problem: err.Error(), Expected: `"float32" or "float16"`, Fix: "set encoding to float32 or float16, or remove it for float32", Err: err}
	}
	return e, nil
}

func trail3DToDoc(t Trail3DConfig, at string) (*trail3DDoc, error) {
	if t.MaxPoints < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "maxPoints"), fmt.Sprintf("set maxPoints to a whole number from 0 to %d", MaxTrailPointsLimit), "particles: trail maxPoints must not be negative")
	}
	if t.MaxPoints > MaxTrailPointsLimit {
		return nil, loaderr.Errorf(loaderr.Join(at, "maxPoints"), fmt.Sprintf("set maxPoints to at most %d", MaxTrailPointsLimit), "particles: trail maxPoints %d exceeds limit %d", t.MaxPoints, MaxTrailPointsLimit)
	}
	if t.Lifetime < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "lifetime"), "set lifetime to 0 or greater", "particles: trail lifetime must not be negative")
	}
	if t.MinDistance < 0 || isBadFloat(t.MinDistance) {
		return nil, loaderr.Errorf(loaderr.Join(at, "minDistance"), "set minDistance to a finite number >= 0", "particles: trail minDistance must be finite and non-negative")
	}
	if t.Width < 0 || isBadFloat(t.Width) {
		return nil, loaderr.Errorf(loaderr.Join(at, "width"), "set width to a finite number >= 0", "particles: trail width must be finite and non-negative")
	}
	if t.RadialSegments < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "radialSegments"), "set radialSegments to a non-negative integer", "particles: trail radialSegments must not be negative")
	}
	if t.Intensity < 0 || isBadFloat(t.Intensity) {
		return nil, loaderr.Errorf(loaderr.Join(at, "intensity"), "set trail intensity to a finite number >= 0 (1 = default)", "particles: trail intensity must be finite and non-negative")
	}
	for _, s := range t.IntensityCurve {
		if s.Value < 0 || isBadFloat(s.Value) || isBadFloat(s.T) {
			return nil, loaderr.Errorf(loaderr.Join(at, "intensityCurve"), "use finite non-negative values in trail intensityCurve", "particles: trail intensityCurve values must be finite and non-negative")
		}
	}
	for _, s := range t.WidthCurve {
		if isBadFloat(s.T) || isBadFloat(s.Value) {
			return nil, loaderr.Errorf(loaderr.Join(at, "widthCurve"), "use finite numbers in trail widthCurve", "particles: trail widthCurve contains NaN or Inf")
		}
	}
	for _, s := range t.ColorCurve {
		if isBadFloat(s.T) {
			return nil, loaderr.Errorf(loaderr.Join(at, "colorCurve"), "use finite numbers in trail colorCurve", "particles: trail colorCurve contains NaN or Inf")
		}
	}
	wcDoc, err := floatCurveToDoc(t.WidthCurve, loaderr.Join(at, "widthCurve"))
	if err != nil {
		return nil, err
	}
	ccDoc, err := colorCurveToDoc(t.ColorCurve, loaderr.Join(at, "colorCurve"))
	if err != nil {
		return nil, err
	}
	icDoc, err := floatCurveToDoc(t.IntensityCurve, loaderr.Join(at, "intensityCurve"))
	if err != nil {
		return nil, err
	}
	d := &trail3DDoc{
		Mode:           t.Mode.String(),
		MaxPoints:      docInt(t.MaxPoints),
		Lifetime:       docDuration(t.Lifetime),
		MinDistance:    t.MinDistance,
		Width:          t.Width,
		RadialSegments: docInt(t.RadialSegments),
		WidthCurve:     wcDoc,
		ColorCurve:     ccDoc,
		Intensity:      t.Intensity,
		IntensityCurve: icDoc,
	}
	if t.Color != 0 {
		c := docColor(t.Color)
		d.Color = &c
	}
	return d, nil
}

func trail3DFromDoc(d *trail3DDoc, at string) (Trail3DConfig, error) {
	if int64(d.MaxPoints) < 0 {
		return Trail3DConfig{}, loaderr.Errorf(loaderr.Join(at, "maxPoints"), fmt.Sprintf("set maxPoints to a whole number from 0 to %d", MaxTrailPointsLimit), "particles: trail maxPoints must not be negative")
	}
	if int64(d.MaxPoints) > MaxTrailPointsLimit {
		return Trail3DConfig{}, loaderr.Errorf(loaderr.Join(at, "maxPoints"), fmt.Sprintf("set maxPoints to at most %d", MaxTrailPointsLimit), "particles: trail maxPoints %d exceeds limit %d", int64(d.MaxPoints), MaxTrailPointsLimit)
	}
	mode, err := parseTrail3DMode(d.Mode)
	if err != nil {
		return Trail3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "mode"), Problem: err.Error(), Expected: `"ribbon" or "tube"`, Fix: "set trail mode to ribbon or tube", Err: err}
	}
	wc, err := floatCurveFromDoc(d.WidthCurve, loaderr.Join(at, "widthCurve"))
	if err != nil {
		return Trail3DConfig{}, err
	}
	cc, err := colorCurveFromDoc(d.ColorCurve, loaderr.Join(at, "colorCurve"))
	if err != nil {
		return Trail3DConfig{}, err
	}
	ic, err := floatCurveFromDoc(d.IntensityCurve, loaderr.Join(at, "intensityCurve"))
	if err != nil {
		return Trail3DConfig{}, err
	}
	t := Trail3DConfig{
		Mode:           mode,
		MaxPoints:      int(d.MaxPoints),
		Lifetime:       time.Duration(d.Lifetime),
		MinDistance:    d.MinDistance,
		Width:          d.Width,
		RadialSegments: int(d.RadialSegments),
		WidthCurve:     wc,
		ColorCurve:     cc,
		Intensity:      d.Intensity,
		IntensityCurve: ic,
	}
	if d.Color != nil {
		t.Color = core.Color(*d.Color)
	}
	if _, err := trail3DToDoc(t, at); err != nil {
		return Trail3DConfig{}, err
	}
	return t, nil
}

func validateConfig3DFloats(cfg Emitter3DConfig) error {
	floats := []float32{
		cfg.Position.X, cfg.Position.Y, cfg.Position.Z,
		cfg.Direction.X, cfg.Direction.Y, cfg.Direction.Z,
		cfg.Spherize, cfg.RandomizeDirection,
		cfg.Up.X, cfg.Up.Y, cfg.Up.Z,
		cfg.Rotation.X, cfg.Rotation.Y, cfg.Rotation.Z, cfg.Rotation.W,
		cfg.StretchFactor, cfg.StretchMin, cfg.StretchMax,
		cfg.AlphaCutoff, cfg.Intensity,
		cfg.Axis.X, cfg.Axis.Y, cfg.Axis.Z,
		cfg.Rate, cfg.SpeedMin, cfg.SpeedMax, cfg.Spread, cfg.Drag, cfg.DragQuadratic,
		cfg.Gravity.X, cfg.Gravity.Y, cfg.Gravity.Z, cfg.GravityScale,
		cfg.LimitVelocity.Dampen,
		cfg.SizeMin, cfg.SizeMax,
		cfg.SizeScaleMin.X, cfg.SizeScaleMin.Y, cfg.SizeScaleMin.Z,
		cfg.SizeScaleMax.X, cfg.SizeScaleMax.Y, cfg.SizeScaleMax.Z,
		cfg.InitialRotationMin, cfg.InitialRotationMax,
		cfg.RotationSpeedMin, cfg.RotationSpeedMax,
		cfg.AngularVelocityMin.X, cfg.AngularVelocityMin.Y, cfg.AngularVelocityMin.Z,
		cfg.AngularVelocityMax.X, cfg.AngularVelocityMax.Y, cfg.AngularVelocityMax.Z,
		cfg.CollisionRadius,
		cfg.Shape.radius, cfg.Shape.innerRadius, cfg.Shape.angle, cfg.Shape.coneLength, cfg.Shape.width, cfg.Shape.height, cfg.Shape.depth,
		cfg.Shape.thickness, cfg.Shape.arc,
		cfg.Shape.Offset.X, cfg.Shape.Offset.Y, cfg.Shape.Offset.Z,
		cfg.Shape.Rotation.X, cfg.Shape.Rotation.Y, cfg.Shape.Rotation.Z, cfg.Shape.Rotation.W,
		cfg.Shape.Scale.X, cfg.Shape.Scale.Y, cfg.Shape.Scale.Z,
	}
	for _, v := range floats {
		if isBadFloat(v) {
			return errors.New("particles: 3D config contains NaN or Inf float value")
		}
	}
	for _, curve := range []FloatCurve{
		cfg.RateCurve, cfg.GravityScaleCurve,
		cfg.VelocityOverLifetime.X, cfg.VelocityOverLifetime.Y, cfg.VelocityOverLifetime.Z,
		cfg.SpeedModifier, cfg.LimitVelocity.Speed,
		cfg.OrbitVelocity, cfg.RadialAccel, cfg.TangentialAccel, cfg.Damping,
		cfg.SizeCurve, cfg.SizeCurveMax, cfg.AlphaCurve, cfg.AlphaCurveMax, cfg.RotationCurve, cfg.RotationCurveMax, cfg.IntensityCurve,
	} {
		for _, s := range curve {
			if isBadFloat(s.T) || isBadFloat(s.Value) {
				return errors.New("particles: float curve contains NaN or Inf")
			}
		}
	}
	for _, curve := range []ColorCurve{cfg.ColorCurve, cfg.StartColor} {
		for _, s := range curve {
			if isBadFloat(s.T) {
				return errors.New("particles: color curve contains NaN or Inf")
			}
		}
	}
	if cfg.Shape.kind == Shape3DPoints && cfg.Shape.points != nil {
		for _, p := range cfg.Shape.points.points {
			if !p.IsFinite() {
				return errors.New("particles: points shape contains NaN or Inf")
			}
		}
		for _, n := range cfg.Shape.points.normals {
			if !n.IsFinite() {
				return errors.New("particles: points shape normal contains NaN or Inf")
			}
		}
		for _, uv := range cfg.Shape.points.uvs {
			if isBadFloat(uv[0]) || isBadFloat(uv[1]) {
				return errors.New("particles: points shape uv contains NaN or Inf")
			}
		}
	}
	return nil
}

func shape3DAllowsEmitFrom(kind Shape3DKind, mode EmitFrom) bool {
	if mode == EmitFromDefault {
		return true
	}
	switch kind {
	case Shape3DSphere, Shape3DHemisphere:
		return mode == EmitFromVolume || mode == EmitFromShell
	case Shape3DBox:
		return mode == EmitFromVolume || mode == EmitFromSurface || mode == EmitFromEdges
	case Shape3DCone:
		return mode == EmitFromBase || mode == EmitFromVolume || mode == EmitFromSurface
	default:
		return false
	}
}

func shape3DAllowsArc(kind Shape3DKind) bool {
	return kind == Shape3DSphere || kind == Shape3DHemisphere || kind == Shape3DCone || kind == Shape3DRing
}

func shape3DAllowsThickness(kind Shape3DKind) bool {
	return kind == Shape3DSphere || kind == Shape3DHemisphere
}

// validateRingInner3D refuses a ring inner radius that is not finite, is negative, or exceeds the ring's radius, which sampling would otherwise clamp silently.
func validateRingInner3D(radius, inner float32, at string) error {
	if isBadFloat(inner) || inner < 0 || inner > radius {
		return loaderr.Errorf(loaderr.Join(at, "innerRadius"), "set innerRadius to a finite number between 0 and radius", "particles: ring innerRadius %g must be between 0 and radius %g", inner, radius)
	}
	return nil
}

func shape3DToDoc(s Shape3D, at string) (*shape3DDoc, error) {
	if !s.Offset.IsFinite() {
		return nil, loaderr.Errorf(loaderr.Join(at, "offset"), "use finite offset coordinates", "particles: 3D shape offset contains NaN or Inf")
	}
	if isBadFloat(s.Rotation.X) || isBadFloat(s.Rotation.Y) || isBadFloat(s.Rotation.Z) || isBadFloat(s.Rotation.W) {
		return nil, loaderr.Errorf(loaderr.Join(at, "rotation"), "use a finite rotation quaternion", "particles: 3D shape rotation contains NaN or Inf")
	}
	if !s.Scale.IsFinite() {
		return nil, loaderr.Errorf(loaderr.Join(at, "scale"), "use finite scale factors", "particles: 3D shape scale contains NaN or Inf")
	}

	d := &shape3DDoc{
		Offset:   vec3ToDoc(s.Offset),
		Rotation: quatToDoc(s.Rotation),
		Scale:    vec3ToDoc(s.Scale),
	}

	if s.EmitFrom != EmitFromDefault {
		if !shape3DAllowsEmitFrom(s.kind, s.EmitFrom) {
			return nil, loaderr.Errorf(loaderr.Join(at, "emitFrom"), "use an emitFrom mode supported by this 3D shape kind", "particles: a %s shape does not support emitFrom %q", s.String(), s.EmitFrom.String())
		}
		d.EmitFrom = s.EmitFrom.String()
	}

	if s.hasThickness {
		if !shape3DAllowsThickness(s.kind) {
			return nil, loaderr.Errorf(loaderr.Join(at, "thickness"), "thickness applies only to sphere and hemisphere shapes", "particles: a %s shape takes no thickness", s.String())
		}
		if isBadFloat(s.thickness) || s.thickness < 0 || s.thickness > 1 {
			return nil, loaderr.Errorf(loaderr.Join(at, "thickness"), "set thickness to a finite number in [0, 1]", "particles: 3D shape thickness %g must be in [0, 1]", s.thickness)
		}
		if s.EmitFrom == EmitFromShell && s.thickness > 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "thickness"), "remove thickness or set emitFrom to volume when thickness > 0", "particles: shell emitFrom cannot combine with positive thickness %g", s.thickness)
		}
		v := s.thickness
		d.Thickness = &v
	}

	if s.arc != 0 {
		if !shape3DAllowsArc(s.kind) {
			return nil, loaderr.Errorf(loaderr.Join(at, "arc"), "arc applies only to sphere, hemisphere, cone and ring shapes", "particles: a %s shape takes no arc", s.String())
		}
		if isBadFloat(s.arc) || s.arc <= 0 || s.arc > maxArcRadians {
			return nil, loaderr.Errorf(loaderr.Join(at, "arc"), "set arc in (0, 2π] radians, or 0 for a full circle", "particles: 3D shape arc %g must be in (0, 2π]", s.arc)
		}
		v := s.arc
		d.Arc = &v
	}

	if s.coneLength != 0 {
		if s.kind != Shape3DCone {
			return nil, loaderr.Errorf(loaderr.Join(at, "length"), "length applies only to cone shapes", "particles: a %s shape takes no length", s.String())
		}
		if isBadFloat(s.coneLength) || s.coneLength < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "length"), "set cone length to a finite number >= 0", "particles: cone length must not be negative")
		}
		d.Length = s.coneLength
	}

	switch s.kind {
	case Shape3DSphere:
		if s.radius < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "radius"), "set radius to 0 or greater", "particles: sphere radius must not be negative")
		}
		d.Kind = "sphere"
		d.Radius = s.radius
	case Shape3DHemisphere:
		if s.radius < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "radius"), "set radius to 0 or greater", "particles: hemisphere radius must not be negative")
		}
		d.Kind = "hemisphere"
		d.Radius = s.radius
	case Shape3DBox:
		if s.width < 0 || s.height < 0 || s.depth < 0 {
			return nil, loaderr.Errorf(at, "set box width, height and depth to 0 or greater", "particles: box dimensions must not be negative")
		}
		d.Kind = "box"
		d.Width = s.width
		d.Height = s.height
		d.Depth = s.depth
	case Shape3DCone:
		if s.radius < 0 || s.angle < 0 {
			return nil, loaderr.Errorf(at, "set cone radius and angle to 0 or greater", "particles: cone radius and angle must not be negative")
		}
		d.Kind = "cone"
		d.Radius = s.radius
		d.Angle = s.angle
	case Shape3DRing:
		if s.radius < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "radius"), "set radius to 0 or greater", "particles: ring radius must not be negative")
		}
		d.Kind = "ring"
		d.Radius = s.radius
		if s.hasInnerRadius {
			if err := validateRingInner3D(s.radius, s.innerRadius, at); err != nil {
				return nil, err
			}
			inner := normalizeZero32(s.innerRadius)
			d.InnerRadius = &inner
		}
	case Shape3DPoints:
		d.Kind = "points"
		if s.points != nil && s.points.cachePath != "" {
			if !validPointCachePath(s.points.cachePath) {
				return nil, loaderr.Errorf(loaderr.Join(at, "pointCache"), "use a slash-separated path relative to the asset root", "particles: pointCache %q must be a slash-separated path relative to the asset root", s.points.cachePath)
			}
			d.PointCache = s.points.cachePath
			break
		}
		if s.points != nil {
			if len(s.points.colors) > 0 {
				d.Colors = make([]docColor, len(s.points.colors))
				for i, c := range s.points.colors {
					d.Colors[i] = docColor(c)
				}
			}
			if len(s.points.uvs) > 0 {
				d.UVs = make([]uvDoc, len(s.points.uvs))
				for i, uv := range s.points.uvs {
					d.UVs[i] = uvDoc{U: uv[0], V: uv[1]}
				}
			}
			if len(s.points.points) > 0 {
				d.Points = make([]vec3Doc, len(s.points.points))
				for i, p := range s.points.points {
					d.Points[i] = vec3ToDocAlways(p)
				}
			}
			if len(s.points.normals) > 0 {
				d.Normals = make([]vec3Doc, len(s.points.normals))
				for i, n := range s.points.normals {
					d.Normals[i] = vec3ToDocAlways(n)
				}
			}
		}
	case Shape3DMesh:
		if s.mesh == nil || s.mesh.meshPath == "" {
			return nil, loaderr.Errorf(loaderr.Join(at, "meshPath"), "build the shape with MeshShape3D(path, surface) so the definition names the mesh it emits from", "particles: a mesh shape without meshPath cannot be saved")
		}
		d.Kind = "mesh"
		d.MeshPath = s.mesh.meshPath
	default:
		d.Kind = "point"
	}
	return d, nil
}

func shape3DFromDoc(d *shape3DDoc, at string) (Shape3D, error) {
	if d == nil {
		return Point3D(), nil
	}
	offset := vec3FromDoc(d.Offset)
	if !offset.IsFinite() {
		return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "offset"), "use finite offset coordinates", "particles: 3D shape offset contains NaN or Inf")
	}
	rot := quatFromDoc(d.Rotation)
	if isBadFloat(rot.X) || isBadFloat(rot.Y) || isBadFloat(rot.Z) || isBadFloat(rot.W) {
		return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "rotation"), "use a finite rotation quaternion", "particles: 3D shape rotation contains NaN or Inf")
	}
	scale := vec3FromDoc(d.Scale)
	if !scale.IsFinite() {
		return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "scale"), "use finite scale factors", "particles: 3D shape scale contains NaN or Inf")
	}
	emitFrom, err := parseEmitFrom3D(d.EmitFrom)
	if err != nil {
		return Shape3D{}, &loaderr.Error{Field: loaderr.Join(at, "emitFrom"), Problem: err.Error(), Expected: `"volume", "shell", "surface", "edges" or "base"`, Fix: "set emitFrom to a valid mode for this shape kind", Err: err}
	}

	shapeErr := func(format string, args ...any) error {
		return loaderr.Errorf(at, "use one of point, sphere, hemisphere, box, cone, ring, points or mesh with only the parameters that kind accepts", format, args...)
	}

	hasPointAttrs := len(d.Points) > 0 || len(d.Normals) > 0 || len(d.Colors) > 0 || len(d.UVs) > 0 || d.PointCache != ""
	hasPointsOrMesh := hasPointAttrs || d.MeshPath != ""
	if d.InnerRadius != nil && d.Kind != "ring" {
		return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "innerRadius"), "remove innerRadius or set kind to ring", "particles: a %s shape takes no innerRadius", d.Kind)
	}
	var out Shape3D
	switch d.Kind {
	case "", "point":
		if d.Radius != 0 || d.Angle != 0 || d.Length != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || hasPointsOrMesh {
			return Shape3D{}, shapeErr("particles: a point shape takes no parameters")
		}
		out = Point3D()
	case "sphere":
		if d.Angle != 0 || d.Length != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || hasPointsOrMesh {
			return Shape3D{}, shapeErr("particles: a sphere shape takes only radius (and optional emitFrom, thickness, arc)")
		}
		if d.Radius < 0 {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "radius"), "set radius to 0 or greater", "particles: sphere radius must not be negative")
		}
		out = Sphere(d.Radius)
	case "hemisphere":
		if d.Angle != 0 || d.Length != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || hasPointsOrMesh {
			return Shape3D{}, shapeErr("particles: a hemisphere shape takes only radius (and optional emitFrom, thickness, arc)")
		}
		if d.Radius < 0 {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "radius"), "set radius to 0 or greater", "particles: hemisphere radius must not be negative")
		}
		out = Hemisphere(d.Radius)
	case "ring":
		if d.Angle != 0 || d.Length != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || hasPointsOrMesh {
			return Shape3D{}, shapeErr("particles: a ring shape takes only radius (and optional innerRadius and arc)")
		}
		if d.Radius < 0 {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "radius"), "set radius to 0 or greater", "particles: ring radius must not be negative")
		}
		if d.InnerRadius == nil {
			out = Ring3D(d.Radius)
		} else {
			inner := normalizeZero32(*d.InnerRadius)
			if err := validateRingInner3D(d.Radius, inner, at); err != nil {
				return Shape3D{}, err
			}
			out = RingThick3D(d.Radius, inner)
		}
	case "box":
		if d.Radius != 0 || d.Angle != 0 || d.Length != 0 || hasPointsOrMesh {
			return Shape3D{}, shapeErr("particles: a box shape takes width, height and depth (and optional emitFrom)")
		}
		if d.Width < 0 || d.Height < 0 || d.Depth < 0 {
			return Shape3D{}, shapeErr("particles: box dimensions must not be negative")
		}
		out = Box(d.Width, d.Height, d.Depth)
	case "cone":
		if d.Width != 0 || d.Height != 0 || d.Depth != 0 || hasPointsOrMesh {
			return Shape3D{}, shapeErr("particles: a cone shape takes radius, angle and optional length, emitFrom and arc")
		}
		if d.Radius < 0 || d.Angle < 0 {
			return Shape3D{}, shapeErr("particles: cone radius and angle must not be negative")
		}
		if d.Length < 0 || isBadFloat(d.Length) {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "length"), "set cone length to a finite number >= 0", "particles: cone length must not be negative")
		}
		out = Cone(d.Radius, d.Angle)
		out.coneLength = normalizeZero32(d.Length)
	case "points":
		if d.Radius != 0 || d.Angle != 0 || d.Length != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || d.MeshPath != "" {
			return Shape3D{}, shapeErr("particles: a points shape takes only points with optional normals, colors and uvs, or a pointCache")
		}
		if d.PointCache != "" {
			if len(d.Points) > 0 || len(d.Normals) > 0 || len(d.Colors) > 0 || len(d.UVs) > 0 {
				return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "pointCache"), "remove the inline points, normals, colors and uvs, or remove pointCache", "particles: a points shape takes either inline points or a pointCache, not both")
			}
			if !validPointCachePath(d.PointCache) {
				return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "pointCache"), "use a slash-separated path relative to the asset root", "particles: pointCache %q must be a slash-separated path relative to the asset root", d.PointCache)
			}
			out = PointCacheShape3D(d.PointCache, PointCache{})
			break
		}
		if len(d.Normals) > 0 && len(d.Normals) != len(d.Points) {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "normals"), "provide one normal per point, or omit normals", "particles: points shape has %d normals for %d points", len(d.Normals), len(d.Points))
		}
		if len(d.Colors) > 0 && len(d.Colors) != len(d.Points) {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "colors"), "provide one color per point, or omit colors", "particles: points shape has %d colors for %d points", len(d.Colors), len(d.Points))
		}
		if len(d.UVs) > 0 && len(d.UVs) != len(d.Points) {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "uvs"), "provide one uv per point, or omit uvs", "particles: points shape has %d uvs for %d points", len(d.UVs), len(d.Points))
		}
		pts := make([]math3d.Vec3, len(d.Points))
		for i, p := range d.Points {
			v := math3d.Vec3{X: normalizeZero32(p.X), Y: normalizeZero32(p.Y), Z: normalizeZero32(p.Z)}
			if !v.IsFinite() {
				return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "points", i), "use finite point coordinates", "particles: points shape contains NaN or Inf")
			}
			pts[i] = v
		}
		pc := PointCache{Positions: pts}
		if len(d.Normals) > 0 {
			pc.Normals = make([]math3d.Vec3, len(d.Normals))
			for i, n := range d.Normals {
				v := math3d.Vec3{X: normalizeZero32(n.X), Y: normalizeZero32(n.Y), Z: normalizeZero32(n.Z)}
				if !v.IsFinite() {
					return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "normals", i), "use finite normal coordinates", "particles: points shape normal contains NaN or Inf")
				}
				pc.Normals[i] = v
			}
		}
		if len(d.Colors) > 0 {
			pc.Colors = make([]core.Color, len(d.Colors))
			for i, c := range d.Colors {
				pc.Colors[i] = core.Color(c)
			}
		}
		if len(d.UVs) > 0 {
			pc.UVs = make([][2]float32, len(d.UVs))
			for i, uv := range d.UVs {
				u, v := normalizeZero32(uv.U), normalizeZero32(uv.V)
				if isBadFloat(u) || isBadFloat(v) {
					return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "uvs", i), "use finite uv coordinates", "particles: points shape uv contains NaN or Inf")
				}
				pc.UVs[i] = [2]float32{u, v}
			}
		}
		out = PointCloud3D(pc)
	case "mesh":
		if d.Radius != 0 || d.Angle != 0 || d.Length != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || hasPointAttrs {
			return Shape3D{}, shapeErr("particles: a mesh shape takes only meshPath")
		}
		if d.MeshPath == "" {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "meshPath"), "set meshPath to the project-relative path of the model to emit from", "particles: a mesh shape needs meshPath")
		}
		out = MeshShape3D(d.MeshPath, nil)
	default:
		return Shape3D{}, shapeErr("particles: unknown 3D shape kind %q", d.Kind)
	}

	if emitFrom != EmitFromDefault {
		if !shape3DAllowsEmitFrom(out.kind, emitFrom) {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "emitFrom"), "use an emitFrom mode supported by this 3D shape kind", "particles: a %s shape does not support emitFrom %q", out.String(), emitFrom.String())
		}
		out.EmitFrom = emitFrom
	}
	if d.Thickness != nil {
		if !shape3DAllowsThickness(out.kind) {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "thickness"), "thickness applies only to sphere and hemisphere shapes", "particles: a %s shape takes no thickness", out.String())
		}
		th := normalizeZero32(*d.Thickness)
		if isBadFloat(th) || th < 0 || th > 1 {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "thickness"), "set thickness to a finite number in [0, 1]", "particles: 3D shape thickness %g must be in [0, 1]", th)
		}
		if emitFrom == EmitFromShell && th > 0 {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "thickness"), "remove thickness or set emitFrom to volume when thickness > 0", "particles: shell emitFrom cannot combine with positive thickness %g", th)
		}
		out.thickness = th
		out.hasThickness = true
	}
	if d.Arc != nil {
		if !shape3DAllowsArc(out.kind) {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "arc"), "arc applies only to sphere, hemisphere, cone and ring shapes", "particles: a %s shape takes no arc", out.String())
		}
		arc := normalizeZero32(*d.Arc)
		if isBadFloat(arc) || arc <= 0 || arc > maxArcRadians {
			return Shape3D{}, loaderr.Errorf(loaderr.Join(at, "arc"), "set arc in (0, 2π] radians, or remove it for a full circle", "particles: 3D shape arc %g must be in (0, 2π]", arc)
		}
		out.arc = arc
	}

	out.Offset = math3d.Vec3{X: normalizeZero32(offset.X), Y: normalizeZero32(offset.Y), Z: normalizeZero32(offset.Z)}
	out.Rotation = math3d.Quat{X: normalizeZero32(rot.X), Y: normalizeZero32(rot.Y), Z: normalizeZero32(rot.Z), W: normalizeZero32(rot.W)}
	out.Scale = math3d.Vec3{X: normalizeZero32(scale.X), Y: normalizeZero32(scale.Y), Z: normalizeZero32(scale.Z)}
	return out, nil
}

func parseBillboardMode3D(s string) (BillboardMode3D, error) {
	switch s {
	case "", "spherical":
		return BillboardSpherical, nil
	case "cylindrical":
		return BillboardCylindrical, nil
	case "stretched":
		return BillboardStretched, nil
	case "horizontal":
		return BillboardHorizontal, nil
	case "fixed":
		return BillboardFixed, nil
	case "velocity":
		return BillboardVelocity, nil
	default:
		return BillboardSpherical, fmt.Errorf("particles: unknown billboard mode %q", s)
	}
}

func parseParticleBlendMode(s string) (ParticleBlendMode, error) {
	switch s {
	case "", "alpha":
		return BlendAlpha, nil
	case "additive":
		return BlendAdditive, nil
	case "premultiplied":
		return BlendPremultiplied, nil
	case "multiply":
		return BlendMultiply, nil
	case "opaque":
		return BlendOpaque, nil
	default:
		return BlendAlpha, fmt.Errorf("particles: unknown blend mode %q", s)
	}
}

func parseParticleSortMode(s string) (ParticleSortMode, error) {
	switch s {
	case "":
		return SortDefault, nil
	case "depth":
		return SortDepth, nil
	case "oldestFirst":
		return SortOldestFirst, nil
	case "youngestFirst":
		return SortYoungestFirst, nil
	case "none":
		return SortNone, nil
	default:
		return SortDefault, fmt.Errorf("particles: unknown sort mode %q", s)
	}
}

func parseCollider3DKind(s string) (Collider3DKind, error) {
	switch s {
	case "", "plane":
		return Collider3DPlane, nil
	case "box":
		return Collider3DBox, nil
	case "sphere":
		return Collider3DSphere, nil
	case "sdf":
		return Collider3DSDF, nil
	case "heightfield":
		return Collider3DHeightField, nil
	case "raycast":
		return Collider3DRaycast, nil
	default:
		return Collider3DPlane, fmt.Errorf("particles: unknown 3D collider kind %q", s)
	}
}

func parseAttractor3DKind(s string) (Attractor3DKind, error) {
	switch s {
	case "", "sphere":
		return Attractor3DSphere, nil
	case "box":
		return Attractor3DBox, nil
	case "vectorField":
		return Attractor3DVectorField, nil
	default:
		return Attractor3DSphere, fmt.Errorf("particles: unknown 3D attractor kind %q", s)
	}
}

func parseTrail3DMode(s string) (Trail3DMode, error) {
	switch s {
	case "", "ribbon":
		return Trail3DRibbon, nil
	case "tube":
		return Trail3DTube, nil
	default:
		return Trail3DRibbon, fmt.Errorf("particles: unknown 3D trail mode %q", s)
	}
}

func parseSubEmitterMode3D(s string) (SubEmitterMode3D, error) {
	switch s {
	case "", "atStart":
		return SubEmitterAtStart, nil
	case "atEnd":
		return SubEmitterAtEnd, nil
	case "atCollision":
		return SubEmitterAtCollision, nil
	case "constant":
		return SubEmitterConstant, nil
	default:
		return SubEmitterAtStart, fmt.Errorf("particles: unknown 3D sub-emitter mode %q", s)
	}
}

func parseDrawPass3DKind(s string) (DrawPass3DKind, error) {
	switch s {
	case "", "quad":
		return DrawPass3DQuad, nil
	case "mesh":
		return DrawPass3DMesh, nil
	case "trail":
		return DrawPass3DTrail, nil
	default:
		return DrawPass3DQuad, fmt.Errorf("particles: unknown 3D draw pass kind %q", s)
	}
}

func validateDrawPass3D(dp DrawPass3D, at string) error {
	if dp.MeshPath != "" && len(dp.MeshPaths) > 0 {
		return loaderr.Errorf(at, "set either meshPath or meshPaths, not both", "particles: draw pass sets both meshPath and meshPaths")
	}
	for i, p := range dp.MeshPaths {
		if p == "" {
			return loaderr.Errorf(loaderr.Join(at, "meshPaths", i), "set every meshPaths entry to a non-empty asset path", "particles: draw pass meshPaths[%d] is empty", i)
		}
	}
	if len(dp.MeshWeights) > 0 {
		if len(dp.MeshPaths) == 0 {
			return loaderr.Errorf(loaderr.Join(at, "meshWeights"), "set meshPaths alongside meshWeights", "particles: draw pass meshWeights requires meshPaths")
		}
		if len(dp.MeshWeights) != len(dp.MeshPaths) {
			return loaderr.Errorf(loaderr.Join(at, "meshWeights"), "give one weight per entry in meshPaths", "particles: draw pass has %d meshWeights for %d meshPaths", len(dp.MeshWeights), len(dp.MeshPaths))
		}
		var sum float64
		for i, w := range dp.MeshWeights {
			if isBadFloat(w) || w < 0 {
				return loaderr.Errorf(loaderr.Join(at, "meshWeights", i), "use finite non-negative weights", "particles: draw pass meshWeights[%d] must be finite and >= 0", i)
			}
			sum += float64(w)
		}
		if !(sum > 0) {
			return loaderr.Errorf(loaderr.Join(at, "meshWeights"), "give at least one positive weight", "particles: draw pass meshWeights sum must be positive")
		}
	}
	return nil
}

// resolveMeshShapes3D loads the surface of every mesh shape in cfg and its sub-emitters that names a meshPath but has no surface yet, reporting problems at the shape's meshPath under the field path at.
func resolveMeshShapes3D(cfg *Emitter3DConfig, resolve func(path string) (*MeshSurface3D, error), at string) error {
	if s := cfg.Shape; s.kind == Shape3DMesh && s.mesh != nil && s.mesh.surface == nil && s.mesh.meshPath != "" {
		field := loaderr.Join(at, "shape", "meshPath")
		p := s.mesh.meshPath
		if resolve == nil {
			return loaderr.Errorf(field, "load the definition with Config3DOptions.ResolveMeshSurface set, as scenemodel.Assets does", "particles: mesh shape %q needs a mesh resolver to load its surface", p)
		}
		surf, err := resolve(p)
		if err != nil {
			return loaderr.Errorf(field, "point meshPath at a model file in the project", "particles: mesh shape %q: %w", p, err)
		}
		if surf.TriangleCount() == 0 {
			return loaderr.Errorf(field, "point meshPath at a model with triangle geometry", "particles: mesh shape %q has no triangles to emit from", p)
		}
		// Replace only the mesh data so the shape's emitFrom, offset, rotation and scale survive.
		cfg.Shape.mesh = &shape3DMeshData{meshPath: p, surface: surf}
	}
	for i := range cfg.SubEmitters {
		if err := resolveMeshShapes3D(&cfg.SubEmitters[i].Config, resolve, loaderr.Join(at, "subEmitters", i, "config")); err != nil {
			return err
		}
	}
	return nil
}
