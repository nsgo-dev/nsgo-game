package particles

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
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
	Kind     string    `json:"kind,omitempty" yaml:"kind,omitempty"`
	Radius   float32   `json:"radius,omitempty" yaml:"radius,omitempty"`
	Angle    float32   `json:"angle,omitempty" yaml:"angle,omitempty"`
	Width    float32   `json:"width,omitempty" yaml:"width,omitempty"`
	Height   float32   `json:"height,omitempty" yaml:"height,omitempty"`
	Depth    float32   `json:"depth,omitempty" yaml:"depth,omitempty"`
	Points   []vec3Doc `json:"points,omitempty" yaml:"points,omitempty"`
	Normals  []vec3Doc `json:"normals,omitempty" yaml:"normals,omitempty"`
	MeshPath string    `json:"meshPath,omitempty" yaml:"meshPath,omitempty"`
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
	Kind       string           `json:"kind,omitempty" yaml:"kind,omitempty"`
	Position   *vec3Doc         `json:"position,omitempty" yaml:"position,omitempty"`
	Normal     *vec3Doc         `json:"normal,omitempty" yaml:"normal,omitempty"`
	Size       *vec3Doc         `json:"size,omitempty" yaml:"size,omitempty"`
	Radius     float32          `json:"radius,omitempty" yaml:"radius,omitempty"`
	Rotation   *quatDoc         `json:"rotation,omitempty" yaml:"rotation,omitempty"`
	Bounce     float32          `json:"bounce,omitempty" yaml:"bounce,omitempty"`
	Friction   float32          `json:"friction,omitempty" yaml:"friction,omitempty"`
	Kill       bool             `json:"kill,omitempty" yaml:"kill,omitempty"`
	SDF        *sdfGrid3DDoc    `json:"sdf,omitempty" yaml:"sdf,omitempty"`
	HeightGrid *heightGrid3DDoc `json:"heightGrid,omitempty" yaml:"heightGrid,omitempty"`
}

type vectorField3DDoc struct {
	Min     *vec3Doc  `json:"min,omitempty" yaml:"min,omitempty"`
	Max     *vec3Doc  `json:"max,omitempty" yaml:"max,omitempty"`
	SizeX   docInt    `json:"sizeX,omitempty" yaml:"sizeX,omitempty"`
	SizeY   docInt    `json:"sizeY,omitempty" yaml:"sizeY,omitempty"`
	SizeZ   docInt    `json:"sizeZ,omitempty" yaml:"sizeZ,omitempty"`
	Vectors []vec3Doc `json:"vectors,omitempty" yaml:"vectors,omitempty"`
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
	VectorField    *vectorField3DDoc `json:"vectorField,omitempty" yaml:"vectorField,omitempty"`
}

type turbulence3DDoc struct {
	Strength float32   `json:"strength,omitempty" yaml:"strength,omitempty"`
	Scale    float32   `json:"scale,omitempty" yaml:"scale,omitempty"`
	Speed    float32   `json:"speed,omitempty" yaml:"speed,omitempty"`
	Seed     docUint64 `json:"seed,omitempty" yaml:"seed,omitempty"`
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
}

type drawPass3DDoc struct {
	Kind     string `json:"kind,omitempty" yaml:"kind,omitempty"`
	MeshPath string `json:"meshPath,omitempty" yaml:"meshPath,omitempty"`
	Material string `json:"material,omitempty" yaml:"material,omitempty"`
}

type subEmitter3DDoc struct {
	Mode            string       `json:"mode,omitempty" yaml:"mode,omitempty"`
	Amount          docInt       `json:"amount,omitempty" yaml:"amount,omitempty"`
	Frequency       float32      `json:"frequency,omitempty" yaml:"frequency,omitempty"`
	InheritVelocity float32      `json:"inheritVelocity,omitempty" yaml:"inheritVelocity,omitempty"`
	Config          *config3DDoc `json:"config,omitempty" yaml:"config,omitempty"`
}

type config3DDoc struct {
	Simulation           string            `json:"simulation,omitempty" yaml:"simulation,omitempty"`
	FallbackMaxParticles docInt            `json:"fallbackMaxParticles,omitempty" yaml:"fallbackMaxParticles,omitempty"`
	Version              docInt            `json:"version,omitempty" yaml:"version,omitempty"`
	Position             *vec3Doc          `json:"position,omitempty" yaml:"position,omitempty"`
	Direction            *vec3Doc          `json:"direction,omitempty" yaml:"direction,omitempty"`
	Up                   *vec3Doc          `json:"up,omitempty" yaml:"up,omitempty"`
	Rotation             *quatDoc          `json:"rotation,omitempty" yaml:"rotation,omitempty"`
	Space                string            `json:"space,omitempty" yaml:"space,omitempty"`
	Shape                *shape3DDoc       `json:"shape,omitempty" yaml:"shape,omitempty"`
	Billboard            string            `json:"billboard,omitempty" yaml:"billboard,omitempty"`
	Blend                string            `json:"blend,omitempty" yaml:"blend,omitempty"`
	StretchFactor        float32           `json:"stretchFactor,omitempty" yaml:"stretchFactor,omitempty"`
	Axis                 *vec3Doc          `json:"axis,omitempty" yaml:"axis,omitempty"`
	Rate                 float32           `json:"rate,omitempty" yaml:"rate,omitempty"`
	MaxParticles         docInt            `json:"maxParticles,omitempty" yaml:"maxParticles,omitempty"`
	MaxTotalParticles    docInt            `json:"maxTotalParticles,omitempty" yaml:"maxTotalParticles,omitempty"`
	LifetimeMin          docDuration       `json:"lifetimeMin,omitempty" yaml:"lifetimeMin,omitempty"`
	LifetimeMax          docDuration       `json:"lifetimeMax,omitempty" yaml:"lifetimeMax,omitempty"`
	SpeedMin             float32           `json:"speedMin,omitempty" yaml:"speedMin,omitempty"`
	SpeedMax             float32           `json:"speedMax,omitempty" yaml:"speedMax,omitempty"`
	Spread               float32           `json:"spread,omitempty" yaml:"spread,omitempty"`
	Drag                 float32           `json:"drag,omitempty" yaml:"drag,omitempty"`
	Gravity              *vec3Doc          `json:"gravity,omitempty" yaml:"gravity,omitempty"`
	OrbitVelocity        []floatStopDoc    `json:"orbitVelocity,omitempty" yaml:"orbitVelocity,omitempty"`
	RadialAccel          []floatStopDoc    `json:"radialAccel,omitempty" yaml:"radialAccel,omitempty"`
	TangentialAccel      []floatStopDoc    `json:"tangentialAccel,omitempty" yaml:"tangentialAccel,omitempty"`
	Damping              []floatStopDoc    `json:"damping,omitempty" yaml:"damping,omitempty"`
	SizeMin              float32           `json:"sizeMin,omitempty" yaml:"sizeMin,omitempty"`
	SizeMax              float32           `json:"sizeMax,omitempty" yaml:"sizeMax,omitempty"`
	InitialRotationMin   float32           `json:"initialRotationMin,omitempty" yaml:"initialRotationMin,omitempty"`
	InitialRotationMax   float32           `json:"initialRotationMax,omitempty" yaml:"initialRotationMax,omitempty"`
	RotationSpeedMin     float32           `json:"rotationSpeedMin,omitempty" yaml:"rotationSpeedMin,omitempty"`
	RotationSpeedMax     float32           `json:"rotationSpeedMax,omitempty" yaml:"rotationSpeedMax,omitempty"`
	AngularVelocityMin   *vec3Doc          `json:"angularVelocityMin,omitempty" yaml:"angularVelocityMin,omitempty"`
	AngularVelocityMax   *vec3Doc          `json:"angularVelocityMax,omitempty" yaml:"angularVelocityMax,omitempty"`
	AlignToVelocity      bool              `json:"alignToVelocity,omitempty" yaml:"alignToVelocity,omitempty"`
	SizeCurve            []floatStopDoc    `json:"sizeCurve,omitempty" yaml:"sizeCurve,omitempty"`
	AlphaCurve           []floatStopDoc    `json:"alphaCurve,omitempty" yaml:"alphaCurve,omitempty"`
	RotationCurve        []floatStopDoc    `json:"rotationCurve,omitempty" yaml:"rotationCurve,omitempty"`
	ColorCurve           []colorStopDoc    `json:"colorCurve,omitempty" yaml:"colorCurve,omitempty"`
	Color                *docColor         `json:"color,omitempty" yaml:"color,omitempty"`
	Flipbook             *flipbook3DDoc    `json:"flipbook,omitempty" yaml:"flipbook,omitempty"`
	CollisionRadius      float32           `json:"collisionRadius,omitempty" yaml:"collisionRadius,omitempty"`
	Colliders            []collider3DDoc   `json:"colliders,omitempty" yaml:"colliders,omitempty"`
	Attractors           []attractor3DDoc  `json:"attractors,omitempty" yaml:"attractors,omitempty"`
	Turbulence           *turbulence3DDoc  `json:"turbulence,omitempty" yaml:"turbulence,omitempty"`
	Trail                *trail3DDoc       `json:"trail,omitempty" yaml:"trail,omitempty"`
	SubEmitters          []subEmitter3DDoc `json:"subEmitters,omitempty" yaml:"subEmitters,omitempty"`
	DrawPasses           []drawPass3DDoc   `json:"drawPasses,omitempty" yaml:"drawPasses,omitempty"`
	Seed                 docUint64         `json:"seed,omitempty" yaml:"seed,omitempty"`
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

// UnmarshalConfig3DYAML decodes a versioned YAML 3D emitter definition into an [Emitter3DConfig].
// It refuses unknown fields, keys with no value, trailing YAML documents, unsupported versions, fractions in integer fields, shape fields that do not apply to the shape kind, excessive sub-emitter depth, and non-finite numbers.
func UnmarshalConfig3DYAML(data []byte) (Emitter3DConfig, error) {
	cfg, err := unmarshalConfig3DYAML(data)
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
func UnmarshalConfig3DJSON(data []byte) (Emitter3DConfig, error) {
	cfg, err := unmarshalConfig3DJSON(data)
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

// LoadConfig3DFile reads and decodes a versioned YAML 3D emitter definition file from disk.
func LoadConfig3DFile(path string) (Emitter3DConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Emitter3DConfig{}, loaderr.Locate(err, path, nil, fixReadConfig)
	}
	cfg, err := UnmarshalConfig3DYAML(data)
	if err != nil {
		return Emitter3DConfig{}, loaderr.WithFile(err, path)
	}
	return cfg, nil
}

// LoadConfig3DFS reads and decodes a versioned YAML 3D emitter definition file from fsys.
func LoadConfig3DFS(fsys fs.FS, name string) (Emitter3DConfig, error) {
	if fsys == nil {
		return Emitter3DConfig{}, loaderr.WithFile(loaderr.Errorf("", "pass a non-nil fs.FS", "particles: nil fs.FS"), name)
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return Emitter3DConfig{}, loaderr.Locate(err, name, nil, fixReadConfig)
	}
	cfg, err := UnmarshalConfig3DYAML(data)
	if err != nil {
		return Emitter3DConfig{}, loaderr.WithFile(err, name)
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

func config3DToDoc(cfg Emitter3DConfig, depth int, at string) (*config3DDoc, error) {
	if depth > maxSubEmitterDepth3D {
		field := at
		if field == "" {
			field = "subEmitters"
		}
		return nil, loaderr.Errorf(field, "reduce sub-emitter nesting to at most 4 levels", "particles: 3D sub-emitter depth exceeds maximum (%d)", maxSubEmitterDepth3D)
	}
	if cfg.Simulation != "" && cfg.Simulation != "cpu" && cfg.Simulation != "gpu" {
		return nil, loaderr.Errorf(loaderr.Join(at, "simulation"), "set simulation to cpu or gpu", "particles: unknown simulation %q", cfg.Simulation)
	}
	if cfg.FallbackMaxParticles < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "fallbackMaxParticles"), "set fallbackMaxParticles to a non-negative integer", "particles: fallbackMaxParticles must not be negative")
	}
	if cfg.MaxParticles < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "maxParticles"), "set maxParticles to a non-negative integer", "particles: maxParticles must not be negative")
	}
	if cfg.MaxTotalParticles < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "maxTotalParticles"), "set maxTotalParticles to a non-negative integer", "particles: maxTotalParticles must not be negative")
	}
	if cfg.CollisionRadius < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "collisionRadius"), "set collisionRadius to 0 or greater", "particles: collisionRadius must not be negative")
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
	doc := &config3DDoc{
		Simulation:           cfg.Simulation,
		FallbackMaxParticles: docInt(cfg.FallbackMaxParticles),
		Position:             vec3ToDoc(cfg.Position),
		Direction:            vec3ToDoc(cfg.Direction),
		Up:                   vec3ToDoc(cfg.Up),
		Rotation:             quatToDoc(cfg.Rotation),
		Space:                cfg.Space.String(),
		Shape:                shape3DToDoc(cfg.Shape),
		Billboard:            cfg.Billboard.String(),
		Blend:                cfg.Blend.String(),
		StretchFactor:        cfg.StretchFactor,
		Axis:                 vec3ToDoc(cfg.Axis),
		Rate:                 cfg.Rate,
		MaxParticles:         docInt(cfg.MaxParticles),
		MaxTotalParticles:    docInt(cfg.MaxTotalParticles),
		LifetimeMin:          docDuration(cfg.LifetimeMin),
		LifetimeMax:          docDuration(cfg.LifetimeMax),
		SpeedMin:             cfg.SpeedMin,
		SpeedMax:             cfg.SpeedMax,
		Spread:               cfg.Spread,
		Drag:                 cfg.Drag,
		Gravity:              vec3ToDoc(cfg.Gravity),
		OrbitVelocity:        floatCurveToDoc(cfg.OrbitVelocity),
		RadialAccel:          floatCurveToDoc(cfg.RadialAccel),
		TangentialAccel:      floatCurveToDoc(cfg.TangentialAccel),
		Damping:              floatCurveToDoc(cfg.Damping),
		SizeMin:              cfg.SizeMin,
		SizeMax:              cfg.SizeMax,
		InitialRotationMin:   cfg.InitialRotationMin,
		InitialRotationMax:   cfg.InitialRotationMax,
		RotationSpeedMin:     cfg.RotationSpeedMin,
		RotationSpeedMax:     cfg.RotationSpeedMax,
		AngularVelocityMin:   vec3ToDoc(cfg.AngularVelocityMin),
		AngularVelocityMax:   vec3ToDoc(cfg.AngularVelocityMax),
		AlignToVelocity:      cfg.AlignToVelocity,
		SizeCurve:            floatCurveToDoc(cfg.SizeCurve),
		AlphaCurve:           floatCurveToDoc(cfg.AlphaCurve),
		RotationCurve:        floatCurveToDoc(cfg.RotationCurve),
		ColorCurve:           colorCurveToDoc(cfg.ColorCurve),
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
			Strength: cfg.Turbulence.Strength,
			Scale:    cfg.Turbulence.Scale,
			Speed:    cfg.Turbulence.Speed,
			Seed:     docUint64(cfg.Turbulence.Seed),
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
			if rule.Frequency < 0 || isBadFloat(rule.Frequency) {
				return nil, loaderr.Errorf(loaderr.Join(subAt, "frequency"), "set frequency to a finite value >= 0", "particles: sub-emitter frequency must be finite and non-negative")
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
			doc.DrawPasses[i] = drawPass3DDoc{
				Kind:     dp.Kind.String(),
				MeshPath: dp.MeshPath,
				Material: dp.Material,
			}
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
	shape, err := shape3DFromDoc(doc.Shape)
	if err != nil {
		return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "shape"), Problem: err.Error(), Fix: "use one of point, sphere, hemisphere, box, cone, ring, points or mesh with only the parameters that kind accepts", Err: err}
	}
	billboard, err := parseBillboardMode3D(doc.Billboard)
	if err != nil {
		return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "billboard"), Problem: err.Error(), Expected: `"spherical", "cylindrical" or "stretched"`, Fix: "set billboard to spherical, cylindrical or stretched, or remove it for spherical", Err: err}
	}
	blend, err := parseParticleBlendMode(doc.Blend)
	if err != nil {
		return Emitter3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "blend"), Problem: err.Error(), Expected: `"alpha", "additive" or "premultiplied"`, Fix: "set blend to alpha, additive or premultiplied, or remove it for alpha", Err: err}
	}
	if doc.Simulation != "" && doc.Simulation != "cpu" && doc.Simulation != "gpu" {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "simulation"), "set simulation to cpu or gpu", "particles: unknown simulation %q", doc.Simulation)
	}
	if doc.FallbackMaxParticles < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "fallbackMaxParticles"), "set fallbackMaxParticles to a non-negative integer", "particles: fallbackMaxParticles must not be negative")
	}
	if doc.MaxParticles < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "maxParticles"), "set maxParticles to a non-negative integer", "particles: maxParticles must not be negative")
	}
	if doc.MaxTotalParticles < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "maxTotalParticles"), "set maxTotalParticles to a non-negative integer", "particles: maxTotalParticles must not be negative")
	}
	if doc.Drag < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "drag"), "set drag to 0 or greater", "particles: drag must not be negative")
	}
	if doc.Spread < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "spread"), "set spread to 0 or greater (in radians)", "particles: spread must not be negative")
	}
	if doc.CollisionRadius < 0 {
		return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(at, "collisionRadius"), "set collisionRadius to 0 or greater", "particles: collisionRadius must not be negative")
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
			Strength: doc.Turbulence.Strength,
			Scale:    doc.Turbulence.Scale,
			Speed:    doc.Turbulence.Speed,
			Seed:     uint64(doc.Turbulence.Seed),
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
			if sd.Amount < 0 {
				return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(subAt, "amount"), "set amount to a non-negative integer", "particles: sub-emitter amount must not be negative")
			}
			if sd.Frequency < 0 || isBadFloat(sd.Frequency) {
				return Emitter3DConfig{}, loaderr.Errorf(loaderr.Join(subAt, "frequency"), "set frequency to a finite value >= 0", "particles: sub-emitter frequency must be finite and non-negative")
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
			drawPasses[i] = DrawPass3D{
				Kind:     k,
				MeshPath: doc.DrawPasses[i].MeshPath,
				Material: doc.DrawPasses[i].Material,
			}
		}
	}

	cfg := Emitter3DConfig{
		Simulation:           doc.Simulation,
		FallbackMaxParticles: int(doc.FallbackMaxParticles),
		Position:             vec3FromDoc(doc.Position),
		Direction:            vec3FromDoc(doc.Direction),
		Up:                   vec3FromDoc(doc.Up),
		Rotation:             quatFromDoc(doc.Rotation),
		Space:                space,
		Shape:                shape,
		Billboard:            billboard,
		Blend:                blend,
		StretchFactor:        doc.StretchFactor,
		Axis:                 vec3FromDoc(doc.Axis),
		Rate:                 doc.Rate,
		MaxParticles:         int(doc.MaxParticles),
		MaxTotalParticles:    int(doc.MaxTotalParticles),
		LifetimeMin:          time.Duration(doc.LifetimeMin),
		LifetimeMax:          time.Duration(doc.LifetimeMax),
		SpeedMin:             doc.SpeedMin,
		SpeedMax:             doc.SpeedMax,
		Spread:               doc.Spread,
		Drag:                 doc.Drag,
		Gravity:              vec3FromDoc(doc.Gravity),
		OrbitVelocity:        floatCurveFromDoc(doc.OrbitVelocity),
		RadialAccel:          floatCurveFromDoc(doc.RadialAccel),
		TangentialAccel:      floatCurveFromDoc(doc.TangentialAccel),
		Damping:              floatCurveFromDoc(doc.Damping),
		SizeMin:              doc.SizeMin,
		SizeMax:              doc.SizeMax,
		InitialRotationMin:   doc.InitialRotationMin,
		InitialRotationMax:   doc.InitialRotationMax,
		RotationSpeedMin:     doc.RotationSpeedMin,
		RotationSpeedMax:     doc.RotationSpeedMax,
		AngularVelocityMin:   vec3FromDoc(doc.AngularVelocityMin),
		AngularVelocityMax:   vec3FromDoc(doc.AngularVelocityMax),
		AlignToVelocity:      doc.AlignToVelocity,
		SizeCurve:            floatCurveFromDoc(doc.SizeCurve),
		AlphaCurve:           floatCurveFromDoc(doc.AlphaCurve),
		RotationCurve:        floatCurveFromDoc(doc.RotationCurve),
		ColorCurve:           colorCurveFromDoc(doc.ColorCurve),
		Flipbook:             flipbook,
		CollisionRadius:      doc.CollisionRadius,
		Colliders:            colliders,
		Attractors:           attractors,
		Turbulence:           turb,
		Trail:                trail,
		SubEmitters:          subEmitters,
		DrawPasses:           drawPasses,
		Seed:                 uint64(doc.Seed),
	}
	if doc.Color != nil {
		cfg.Color = core.Color(*doc.Color)
	}
	if err := validateConfig3DFloats(cfg); err != nil {
		return Emitter3DConfig{}, loaderr.Errorf(at, "use finite numbers throughout the 3D emitter definition", "%w", err)
	}
	return cfg, nil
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
	d := collider3DDoc{
		Kind:     c.Kind.String(),
		Position: vec3ToDoc(c.Position),
		Normal:   vec3ToDoc(c.Normal),
		Size:     vec3ToDoc(c.Size),
		Radius:   c.Radius,
		Rotation: quatToDoc(c.Rotation),
		Bounce:   c.Bounce,
		Friction: c.Friction,
		Kill:     c.Kill,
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
			Min:       vec3ToDoc(c.SDF.Min),
			Max:       vec3ToDoc(c.SDF.Max),
			SizeX:     docInt(c.SDF.SizeX),
			SizeY:     docInt(c.SDF.SizeY),
			SizeZ:     docInt(c.SDF.SizeZ),
			Distances: append([]float32(nil), c.SDF.Distances...),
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
	c := Collider3D{
		Kind:     k,
		Position: vec3FromDoc(d.Position),
		Normal:   vec3FromDoc(d.Normal),
		Size:     vec3FromDoc(d.Size),
		Radius:   d.Radius,
		Rotation: quatFromDoc(d.Rotation),
		Bounce:   d.Bounce,
		Friction: d.Friction,
		Kill:     d.Kill,
	}
	if d.SDF != nil {
		c.SDF = &SDFGrid3D{
			Min:       vec3FromDoc(d.SDF.Min),
			Max:       vec3FromDoc(d.SDF.Max),
			SizeX:     int(d.SDF.SizeX),
			SizeY:     int(d.SDF.SizeY),
			SizeZ:     int(d.SDF.SizeZ),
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
	n := len(g.Distances)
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
	}
	if a.VectorField != nil {
		vfAt := loaderr.Join(at, "vectorField")
		if a.Kind != Attractor3DVectorField {
			return attractor3DDoc{}, loaderr.Errorf(vfAt, "use kind: vectorField or remove vectorField from this attractor", "particles: %s attractor does not accept a vectorField", a.Kind)
		}
		if err := validateVectorField3D(a.VectorField, vfAt); err != nil {
			return attractor3DDoc{}, err
		}
		vecs := make([]vec3Doc, len(a.VectorField.Vectors))
		for i, v := range a.VectorField.Vectors {
			vecs[i] = vec3ToDocAlways(v)
		}
		d.VectorField = &vectorField3DDoc{
			Min:     vec3ToDoc(a.VectorField.Min),
			Max:     vec3ToDoc(a.VectorField.Max),
			SizeX:   docInt(a.VectorField.SizeX),
			SizeY:   docInt(a.VectorField.SizeY),
			SizeZ:   docInt(a.VectorField.SizeZ),
			Vectors: vecs,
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
	}
	if d.VectorField != nil {
		vecs := make([]math3d.Vec3, len(d.VectorField.Vectors))
		for i, vd := range d.VectorField.Vectors {
			vecs[i] = math3d.Vec3{X: vd.X, Y: vd.Y, Z: vd.Z}
		}
		a.VectorField = &VectorField3D{
			Min:     vec3FromDoc(d.VectorField.Min),
			Max:     vec3FromDoc(d.VectorField.Max),
			SizeX:   int(d.VectorField.SizeX),
			SizeY:   int(d.VectorField.SizeY),
			SizeZ:   int(d.VectorField.SizeZ),
			Vectors: vecs,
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
	n := len(f.Vectors)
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

func trail3DToDoc(t Trail3DConfig, at string) (*trail3DDoc, error) {
	if t.MaxPoints < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "maxPoints"), "set maxPoints to a non-negative integer", "particles: trail maxPoints must not be negative")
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
	d := &trail3DDoc{
		Mode:           t.Mode.String(),
		MaxPoints:      docInt(t.MaxPoints),
		Lifetime:       docDuration(t.Lifetime),
		MinDistance:    t.MinDistance,
		Width:          t.Width,
		RadialSegments: docInt(t.RadialSegments),
		WidthCurve:     floatCurveToDoc(t.WidthCurve),
		ColorCurve:     colorCurveToDoc(t.ColorCurve),
	}
	if t.Color != 0 {
		c := docColor(t.Color)
		d.Color = &c
	}
	return d, nil
}

func trail3DFromDoc(d *trail3DDoc, at string) (Trail3DConfig, error) {
	mode, err := parseTrail3DMode(d.Mode)
	if err != nil {
		return Trail3DConfig{}, &loaderr.Error{Field: loaderr.Join(at, "mode"), Problem: err.Error(), Expected: `"ribbon" or "tube"`, Fix: "set trail mode to ribbon or tube", Err: err}
	}
	t := Trail3DConfig{
		Mode:           mode,
		MaxPoints:      int(d.MaxPoints),
		Lifetime:       time.Duration(d.Lifetime),
		MinDistance:    d.MinDistance,
		Width:          d.Width,
		RadialSegments: int(d.RadialSegments),
		WidthCurve:     floatCurveFromDoc(d.WidthCurve),
		ColorCurve:     colorCurveFromDoc(d.ColorCurve),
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
		cfg.Up.X, cfg.Up.Y, cfg.Up.Z,
		cfg.Rotation.X, cfg.Rotation.Y, cfg.Rotation.Z, cfg.Rotation.W,
		cfg.StretchFactor,
		cfg.Axis.X, cfg.Axis.Y, cfg.Axis.Z,
		cfg.Rate, cfg.SpeedMin, cfg.SpeedMax, cfg.Spread, cfg.Drag,
		cfg.Gravity.X, cfg.Gravity.Y, cfg.Gravity.Z,
		cfg.SizeMin, cfg.SizeMax,
		cfg.InitialRotationMin, cfg.InitialRotationMax,
		cfg.RotationSpeedMin, cfg.RotationSpeedMax,
		cfg.AngularVelocityMin.X, cfg.AngularVelocityMin.Y, cfg.AngularVelocityMin.Z,
		cfg.AngularVelocityMax.X, cfg.AngularVelocityMax.Y, cfg.AngularVelocityMax.Z,
		cfg.CollisionRadius,
		cfg.Shape.radius, cfg.Shape.angle, cfg.Shape.width, cfg.Shape.height, cfg.Shape.depth,
	}
	for _, v := range floats {
		if isBadFloat(v) {
			return errors.New("particles: 3D config contains NaN or Inf float value")
		}
	}
	for _, curve := range []FloatCurve{
		cfg.OrbitVelocity, cfg.RadialAccel, cfg.TangentialAccel, cfg.Damping,
		cfg.SizeCurve, cfg.AlphaCurve, cfg.RotationCurve,
	} {
		for _, s := range curve {
			if isBadFloat(s.T) || isBadFloat(s.Value) {
				return errors.New("particles: float curve contains NaN or Inf")
			}
		}
	}
	for _, s := range cfg.ColorCurve {
		if isBadFloat(s.T) {
			return errors.New("particles: color curve contains NaN or Inf")
		}
	}
	if cfg.Shape.kind == shape3DPoints && cfg.Shape.points != nil {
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
	}
	return nil
}

func shape3DToDoc(s Shape3D) *shape3DDoc {
	switch s.kind {
	case shape3DSphere:
		return &shape3DDoc{Kind: "sphere", Radius: s.radius}
	case shape3DHemisphere:
		return &shape3DDoc{Kind: "hemisphere", Radius: s.radius}
	case shape3DBox:
		return &shape3DDoc{Kind: "box", Width: s.width, Height: s.height, Depth: s.depth}
	case shape3DCone:
		return &shape3DDoc{Kind: "cone", Radius: s.radius, Angle: s.angle}
	case shape3DRing:
		return &shape3DDoc{Kind: "ring", Radius: s.radius}
	case shape3DPoints:
		d := &shape3DDoc{Kind: "points"}
		if s.points != nil {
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
		return d
	case shape3DMesh:
		d := &shape3DDoc{Kind: "mesh"}
		if s.mesh != nil {
			d.MeshPath = s.mesh.meshPath
		}
		return d
	default:
		return &shape3DDoc{Kind: "point"}
	}
}

func shape3DFromDoc(d *shape3DDoc) (Shape3D, error) {
	if d == nil {
		return Point3D(), nil
	}
	hasPointsOrMesh := len(d.Points) > 0 || len(d.Normals) > 0 || d.MeshPath != ""
	switch d.Kind {
	case "", "point":
		if d.Radius != 0 || d.Angle != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || hasPointsOrMesh {
			return Shape3D{}, errors.New("particles: a point shape takes no parameters")
		}
		return Point3D(), nil
	case "sphere":
		if d.Angle != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || hasPointsOrMesh {
			return Shape3D{}, errors.New("particles: a sphere shape takes only radius")
		}
		if d.Radius < 0 {
			return Shape3D{}, errors.New("particles: sphere radius must not be negative")
		}
		return Sphere(d.Radius), nil
	case "hemisphere":
		if d.Angle != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || hasPointsOrMesh {
			return Shape3D{}, errors.New("particles: a hemisphere shape takes only radius")
		}
		if d.Radius < 0 {
			return Shape3D{}, errors.New("particles: hemisphere radius must not be negative")
		}
		return Hemisphere(d.Radius), nil
	case "ring":
		if d.Angle != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || hasPointsOrMesh {
			return Shape3D{}, errors.New("particles: a ring shape takes only radius")
		}
		if d.Radius < 0 {
			return Shape3D{}, errors.New("particles: ring radius must not be negative")
		}
		return Ring3D(d.Radius), nil
	case "box":
		if d.Radius != 0 || d.Angle != 0 || hasPointsOrMesh {
			return Shape3D{}, errors.New("particles: a box shape takes width, height and depth only")
		}
		if d.Width < 0 || d.Height < 0 || d.Depth < 0 {
			return Shape3D{}, errors.New("particles: box dimensions must not be negative")
		}
		return Box(d.Width, d.Height, d.Depth), nil
	case "cone":
		if d.Width != 0 || d.Height != 0 || d.Depth != 0 || hasPointsOrMesh {
			return Shape3D{}, errors.New("particles: a cone shape takes radius and angle only")
		}
		if d.Radius < 0 || d.Angle < 0 {
			return Shape3D{}, errors.New("particles: cone radius and angle must not be negative")
		}
		return Cone(d.Radius, d.Angle), nil
	case "points":
		if d.Radius != 0 || d.Angle != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || d.MeshPath != "" {
			return Shape3D{}, errors.New("particles: a points shape takes only points and optional normals")
		}
		if len(d.Normals) > 0 && len(d.Normals) != len(d.Points) {
			return Shape3D{}, fmt.Errorf("particles: points shape has %d normals for %d points", len(d.Normals), len(d.Points))
		}
		pts := make([]math3d.Vec3, len(d.Points))
		for i, p := range d.Points {
			v := math3d.Vec3{X: p.X, Y: p.Y, Z: p.Z}
			if !v.IsFinite() {
				return Shape3D{}, errors.New("particles: points shape contains NaN or Inf")
			}
			pts[i] = v
		}
		if len(d.Normals) > 0 {
			norms := make([]math3d.Vec3, len(d.Normals))
			for i, n := range d.Normals {
				v := math3d.Vec3{X: n.X, Y: n.Y, Z: n.Z}
				if !v.IsFinite() {
					return Shape3D{}, errors.New("particles: points shape normal contains NaN or Inf")
				}
				norms[i] = v
			}
			return PointsWithNormals3D(pts, norms), nil
		}
		return Points3D(pts), nil
	case "mesh":
		if d.Radius != 0 || d.Angle != 0 || d.Width != 0 || d.Height != 0 || d.Depth != 0 || len(d.Points) > 0 || len(d.Normals) > 0 {
			return Shape3D{}, errors.New("particles: a mesh shape takes only meshPath")
		}
		return MeshShape3D(d.MeshPath, nil), nil
	default:
		return Shape3D{}, fmt.Errorf("particles: unknown 3D shape kind %q", d.Kind)
	}
}

func parseBillboardMode3D(s string) (BillboardMode3D, error) {
	switch s {
	case "", "spherical":
		return BillboardSpherical, nil
	case "cylindrical":
		return BillboardCylindrical, nil
	case "stretched":
		return BillboardStretched, nil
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
	default:
		return BlendAlpha, fmt.Errorf("particles: unknown blend mode %q", s)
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
