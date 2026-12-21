package particles

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// FormatVersion is the current schema version of an emitter definition, written by MarshalConfigYAML and MarshalConfigJSON and required by UnmarshalConfigYAML and UnmarshalConfigJSON.
const FormatVersion = 1

// SchemaURL is where the JSON Schema of version 1 2D particle emitter definitions is published.
const SchemaURL = "https://nsgo.games/schemas/particles.v1.json"

// Load-time ceilings enforced by the 2D, 3D, and effect file loaders, JSON schemas, and editor.
const (
	// MaxParticlesLimit is the maximum live-particle cap accepted in a 2D or CPU 3D emitter definition,
	// for fallbackMaxParticles and maxTotalParticles on 3D emitters, and for burst and sub-emitter counts.
	MaxParticlesLimit = 100_000
	// MaxGPUParticlesLimit is the maximum live-particle cap accepted in a 3D emitter definition with simulation: gpu.
	MaxGPUParticlesLimit = 1_000_000
	// MaxRateLimit is the maximum continuous emission rate (particles per second) accepted in a 2D or 3D emitter definition.
	MaxRateLimit = 100_000
	// MaxTrailPointsLimit is the maximum per-particle trail polyline vertex count accepted in a 2D or 3D emitter definition.
	MaxTrailPointsLimit = 512
)

// Fixes the definition's errors give.
const (
	fixConfig   = "correct the emitter definition as https://nsgo.games/docs/particles/ describes it"
	fixDuration = `write a duration string such as "500ms" or "1.5s"`
	fixColor    = `write a quoted color such as "#ff8800" or "#ff8800cc"`
)

// nodeError returns the *loaderr.Error for the YAML value n, at its line and column, whose problem is format formatted with args.
func nodeError(n *yaml.Node, fix, format string, args ...any) error {
	e := loaderr.Errorf("", fix, format, args...)
	e.Line, e.Column = n.Line, n.Column
	return e
}

// docInt is an integer field. The YAML decoder on its own truncates a float such as 1.9 to 1 when it fills an int, so docInt checks the value as written.
// Stored as int64 so values above 32-bit int range (such as 4000000000) still reach ceiling validation identically on 32-bit and 64-bit platforms.
type docInt int64

// UnmarshalYAML accepts only an integer such as 12; a value with a fraction or of another type is refused instead of being truncated.
func (n *docInt) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!int" {
		return nodeError(value, "write a whole number such as 12", "%q must be a whole number", value.Value)
	}
	var v int64
	if err := value.Decode(&v); err != nil {
		return nodeError(value, "write a whole number such as 12", "%q is not a whole number in range", value.Value)
	}
	*n = docInt(v)
	return nil
}

// docUint64 is an unsigned 64-bit integer field, checked as written for the same reason as docInt.
type docUint64 uint64

// UnmarshalYAML accepts only a non-negative integer; a value with a fraction or of another type is refused instead of being truncated.
func (n *docUint64) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!int" {
		return nodeError(value, "write a whole number such as 12", "%q must be a whole number", value.Value)
	}
	var v uint64
	if err := value.Decode(&v); err != nil {
		return nodeError(value, "write a whole number of at least 0", "%q must be a whole number of at least 0", value.Value)
	}
	*n = docUint64(v)
	return nil
}

type docDuration time.Duration

// MarshalYAML writes the duration in time.Duration.String form, such as "1.25s".
func (d docDuration) MarshalYAML() (any, error) {
	return time.Duration(d).String(), nil
}

// UnmarshalYAML accepts only a duration string such as "500ms" or "1.5s"; a bare number is refused because its unit would be ambiguous.
func (d *docDuration) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" {
		return nodeError(value, fixDuration, "duration %q must be a string such as \"500ms\" or \"1.5s\"", value.Value)
	}
	parsed, err := time.ParseDuration(value.Value)
	if err != nil {
		return nodeError(value, fixDuration, "invalid duration %q: %w", value.Value, err)
	}
	*d = docDuration(parsed)
	return nil
}

func (d docDuration) MarshalJSON() ([]byte, error) {
	td := time.Duration(d)
	if td == math.MinInt64 {
		return strconv.AppendInt(nil, int64(td), 10), nil
	}
	return json.Marshal(td.String())
}

func (d *docDuration) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*d = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		if s == "" {
			*d = 0
			return nil
		}
		parsed, err := time.ParseDuration(s)
		if err != nil {
			return fmt.Errorf("invalid duration %q: %w", s, err)
		}
		*d = docDuration(parsed)
		return nil
	}
	var ns int64
	if err := json.Unmarshal(trimmed, &ns); err != nil {
		return fmt.Errorf("invalid duration %s: %w", string(trimmed), err)
	}
	*d = docDuration(ns)
	return nil
}

type docColor core.Color

// hex returns the color as "#rrggbbaa" in lowercase.
func (c docColor) hex() string {
	var buf [9]byte
	buf[0] = '#'
	v := uint32(c)
	const digits = "0123456789abcdef"
	for i := range 8 {
		shift := uint((7 - i) * 4)
		buf[1+i] = digits[(v>>shift)&0xf]
	}
	return string(buf[:])
}

// parseHexColor parses "#rrggbb" (opaque) or "#rrggbbaa".
func parseHexColor(s string) (docColor, error) {
	if !strings.HasPrefix(s, "#") {
		return 0, fmt.Errorf("invalid color %q: must start with #", s)
	}
	hexPart := s[1:]
	if len(hexPart) != 6 && len(hexPart) != 8 {
		return 0, fmt.Errorf("invalid color %q: expected #rrggbb or #rrggbbaa", s)
	}
	v, err := strconv.ParseUint(hexPart, 16, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid color %q: %w", s, err)
	}
	if len(hexPart) == 6 {
		return docColor((uint32(v) << 8) | 0xff), nil
	}
	return docColor(uint32(v)), nil
}

func (c docColor) MarshalJSON() ([]byte, error) {
	return json.Marshal(c.hex())
}

// MarshalYAML writes the color as a double-quoted "#rrggbbaa" string, since an unquoted # would start a YAML comment.
func (c docColor) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Style: yaml.DoubleQuotedStyle, Value: c.hex()}, nil
}

// UnmarshalYAML accepts only a quoted "#rrggbb" or "#rrggbbaa" string.
func (c *docColor) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!str" {
		return nodeError(value, fixColor, "color %q must be a quoted string such as \"#ff8800\" or \"#ff8800cc\"", value.Value)
	}
	parsed, err := parseHexColor(value.Value)
	if err != nil {
		return nodeError(value, fixColor, "%w", err)
	}
	*c = parsed
	return nil
}

func (c *docColor) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*c = 0
		return nil
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*c = 0
			return nil
		}
		parsed, err := parseHexColor(s)
		if err != nil {
			return err
		}
		*c = parsed
		return nil
	}
	var raw uint32
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return fmt.Errorf("invalid color %s: %w", string(trimmed), err)
	}
	*c = docColor(raw)
	return nil
}

type floatStopDoc struct {
	T     float32 `json:"t" yaml:"t"`
	Value float32 `json:"value" yaml:"value"`
	Ease  string  `json:"ease,omitempty" yaml:"ease,omitempty"`
}

type colorStopDoc struct {
	T     float32  `json:"t" yaml:"t"`
	Color docColor `json:"color" yaml:"color"`
	Ease  string   `json:"ease,omitempty" yaml:"ease,omitempty"`
}

type shapeDoc struct {
	Kind           string    `json:"kind,omitempty" yaml:"kind,omitempty"`
	Radius         float32   `json:"radius,omitempty" yaml:"radius,omitempty"`
	InnerRadius    float32   `json:"innerRadius,omitempty" yaml:"innerRadius,omitempty"`
	Width          float32   `json:"width,omitempty" yaml:"width,omitempty"`
	Height         float32   `json:"height,omitempty" yaml:"height,omitempty"`
	Length         float32   `json:"length,omitempty" yaml:"length,omitempty"`
	EmitFrom       string    `json:"emitFrom,omitempty" yaml:"emitFrom,omitempty"`
	Arc            *float32  `json:"arc,omitempty" yaml:"arc,omitempty"`
	Offset         *vec2Doc  `json:"offset,omitempty" yaml:"offset,omitempty"`
	Rotation       float32   `json:"rotation,omitempty" yaml:"rotation,omitempty"`
	Scale          *vec2Doc  `json:"scale,omitempty" yaml:"scale,omitempty"`
	Points         []vec2Doc `json:"points,omitempty" yaml:"points,omitempty"`
	Normals        []vec2Doc `json:"normals,omitempty" yaml:"normals,omitempty"`
	Path           string    `json:"path,omitempty" yaml:"path,omitempty"`
	AlphaThreshold float32   `json:"alphaThreshold,omitempty" yaml:"alphaThreshold,omitempty"`
	Outline        bool      `json:"outline,omitempty" yaml:"outline,omitempty"`
}

type vec2Doc struct {
	X float32 `json:"x,omitempty" yaml:"x,omitempty"`
	Y float32 `json:"y,omitempty" yaml:"y,omitempty"`
}

type vectorField2DDoc struct {
	Min     *vec2Doc  `json:"min,omitempty" yaml:"min,omitempty"`
	Max     *vec2Doc  `json:"max,omitempty" yaml:"max,omitempty"`
	SizeX   docInt    `json:"sizeX,omitempty" yaml:"sizeX,omitempty"`
	SizeY   docInt    `json:"sizeY,omitempty" yaml:"sizeY,omitempty"`
	Vectors []vec2Doc `json:"vectors,omitempty" yaml:"vectors,omitempty"`
}

type attractor2DDoc struct {
	Kind           string            `json:"kind,omitempty" yaml:"kind,omitempty"`
	X              float32           `json:"x,omitempty" yaml:"x,omitempty"`
	Y              float32           `json:"y,omitempty" yaml:"y,omitempty"`
	Rotation       float32           `json:"rotation,omitempty" yaml:"rotation,omitempty"`
	Radius         float32           `json:"radius,omitempty" yaml:"radius,omitempty"`
	Width          float32           `json:"width,omitempty" yaml:"width,omitempty"`
	Height         float32           `json:"height,omitempty" yaml:"height,omitempty"`
	Strength       float32           `json:"strength,omitempty" yaml:"strength,omitempty"`
	RadialStrength float32           `json:"radialStrength,omitempty" yaml:"radialStrength,omitempty"`
	Attenuation    float32           `json:"attenuation,omitempty" yaml:"attenuation,omitempty"`
	DirectionX     float32           `json:"directionX,omitempty" yaml:"directionX,omitempty"`
	DirectionY     float32           `json:"directionY,omitempty" yaml:"directionY,omitempty"`
	Directionality float32           `json:"directionality,omitempty" yaml:"directionality,omitempty"`
	VectorField    *vectorField2DDoc `json:"vectorField,omitempty" yaml:"vectorField,omitempty"`
}

type turbulence2DDoc struct {
	Strength         float32   `json:"strength,omitempty" yaml:"strength,omitempty"`
	Scale            float32   `json:"scale,omitempty" yaml:"scale,omitempty"`
	Speed            float32   `json:"speed,omitempty" yaml:"speed,omitempty"`
	Seed             docUint64 `json:"seed,omitempty" yaml:"seed,omitempty"`
	Octaves          docInt    `json:"octaves,omitempty" yaml:"octaves,omitempty"`
	OctaveScale      float32   `json:"octaveScale,omitempty" yaml:"octaveScale,omitempty"`
	OctaveMultiplier float32   `json:"octaveMultiplier,omitempty" yaml:"octaveMultiplier,omitempty"`
	Scroll           *vec2Doc  `json:"scroll,omitempty" yaml:"scroll,omitempty"`
}

type velocityOverLifetime2DDoc struct {
	X     []floatStopDoc `json:"x,omitempty" yaml:"x,omitempty"`
	Y     []floatStopDoc `json:"y,omitempty" yaml:"y,omitempty"`
	Space string         `json:"space,omitempty" yaml:"space,omitempty"`
}

type limitVelocityDoc struct {
	Speed  []floatStopDoc `json:"speed,omitempty" yaml:"speed,omitempty"`
	Dampen float32        `json:"dampen,omitempty" yaml:"dampen,omitempty"`
}

type flipbook2DDoc struct {
	Enabled     bool     `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Columns     docInt   `json:"columns,omitempty" yaml:"columns,omitempty"`
	Rows        docInt   `json:"rows,omitempty" yaml:"rows,omitempty"`
	FPS         float32  `json:"fps,omitempty" yaml:"fps,omitempty"`
	Offset      float32  `json:"offset,omitempty" yaml:"offset,omitempty"`
	Loop        bool     `json:"loop,omitempty" yaml:"loop,omitempty"`
	RandomStart bool     `json:"randomStart,omitempty" yaml:"randomStart,omitempty"`
	FrameNames  []string `json:"frameNames,omitempty" yaml:"frameNames,omitempty"`
}

type collider2DDoc struct {
	Kind   string     `json:"kind,omitempty" yaml:"kind,omitempty"`
	Point  *[]float32 `json:"point,omitempty" yaml:"point,omitempty,flow"`
	Normal *[]float32 `json:"normal,omitempty" yaml:"normal,omitempty,flow"`
	X      float32    `json:"x,omitempty" yaml:"x,omitempty"`
	Y      float32    `json:"y,omitempty" yaml:"y,omitempty"`
	Width  float32    `json:"width,omitempty" yaml:"width,omitempty"`
	Height float32    `json:"height,omitempty" yaml:"height,omitempty"`
	Radius float32    `json:"radius,omitempty" yaml:"radius,omitempty"`
}

type collisionDoc struct {
	Enabled      bool            `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Mode         string          `json:"mode,omitempty" yaml:"mode,omitempty"`
	Bounce       float32         `json:"bounce,omitempty" yaml:"bounce,omitempty"`
	Friction     float32         `json:"friction,omitempty" yaml:"friction,omitempty"`
	Radius       float32         `json:"radius,omitempty" yaml:"radius,omitempty"`
	LifetimeLoss float32         `json:"lifetimeLoss,omitempty" yaml:"lifetimeLoss,omitempty"`
	MinKillSpeed float32         `json:"minKillSpeed,omitempty" yaml:"minKillSpeed,omitempty"`
	Colliders    []collider2DDoc `json:"colliders,omitempty" yaml:"colliders,omitempty"`
}

type trailDoc struct {
	MaxPoints     docInt         `json:"maxPoints,omitempty" yaml:"maxPoints,omitempty"`
	Lifetime      float32        `json:"lifetime,omitempty" yaml:"lifetime,omitempty"`
	MinDistance   float32        `json:"minDistance,omitempty" yaml:"minDistance,omitempty"`
	Width         float32        `json:"width,omitempty" yaml:"width,omitempty"`
	WidthCurve    []floatStopDoc `json:"widthCurve,omitempty" yaml:"widthCurve,omitempty"`
	ColorGradient []colorStopDoc `json:"colorGradient,omitempty" yaml:"colorGradient,omitempty"`
	Color         *docColor      `json:"color,omitempty" yaml:"color,omitempty"`
	TextureURI    string         `json:"textureURI,omitempty" yaml:"textureURI,omitempty"`
}

type subEmitterDoc struct {
	Trigger         string     `json:"trigger,omitempty" yaml:"trigger,omitempty"`
	BurstCount      docInt     `json:"burstCount,omitempty" yaml:"burstCount,omitempty"`
	InheritVelocity float32    `json:"inheritVelocity,omitempty" yaml:"inheritVelocity,omitempty"`
	Config          *configDoc `json:"config,omitempty" yaml:"config,omitempty"`
}

type burstDoc struct {
	Time        docDuration `json:"time,omitempty" yaml:"time,omitempty"`
	Count       docInt      `json:"count,omitempty" yaml:"count,omitempty"`
	CountMax    docInt      `json:"countMax,omitempty" yaml:"countMax,omitempty"`
	Cycles      docInt      `json:"cycles,omitempty" yaml:"cycles,omitempty"`
	Interval    docDuration `json:"interval,omitempty" yaml:"interval,omitempty"`
	Probability float32     `json:"probability,omitempty" yaml:"probability,omitempty"`
}

type configDoc struct {
	Version              docInt                     `json:"version,omitempty" yaml:"version,omitempty"`
	X                    float32                    `json:"x,omitempty" yaml:"x,omitempty"`
	Y                    float32                    `json:"y,omitempty" yaml:"y,omitempty"`
	Rotation             float32                    `json:"rotation,omitempty" yaml:"rotation,omitempty"`
	Space                string                     `json:"space,omitempty" yaml:"space,omitempty"`
	Shape                *shapeDoc                  `json:"shape,omitempty" yaml:"shape,omitempty"`
	Rate                 float32                    `json:"rate,omitempty" yaml:"rate,omitempty"`
	RateCurve            []floatStopDoc             `json:"rateCurve,omitempty" yaml:"rateCurve,omitempty"`
	RateCurveDuration    docDuration                `json:"rateCurveDuration,omitempty" yaml:"rateCurveDuration,omitempty"`
	Bursts               []burstDoc                 `json:"bursts,omitempty" yaml:"bursts,omitempty"`
	Prewarm              docDuration                `json:"prewarm,omitempty" yaml:"prewarm,omitempty"`
	MaxParticles         docInt                     `json:"maxParticles,omitempty" yaml:"maxParticles,omitempty"`
	Overflow             string                     `json:"overflow,omitempty" yaml:"overflow,omitempty"`
	LifetimeMin          docDuration                `json:"lifetimeMin,omitempty" yaml:"lifetimeMin,omitempty"`
	LifetimeMax          docDuration                `json:"lifetimeMax,omitempty" yaml:"lifetimeMax,omitempty"`
	SpeedMin             float32                    `json:"speedMin,omitempty" yaml:"speedMin,omitempty"`
	SpeedMax             float32                    `json:"speedMax,omitempty" yaml:"speedMax,omitempty"`
	AngleMin             float32                    `json:"angleMin,omitempty" yaml:"angleMin,omitempty"`
	AngleMax             float32                    `json:"angleMax,omitempty" yaml:"angleMax,omitempty"`
	AngleMode            string                     `json:"angleMode,omitempty" yaml:"angleMode,omitempty"`
	GravityX             float32                    `json:"gravityX,omitempty" yaml:"gravityX,omitempty"`
	GravityY             float32                    `json:"gravityY,omitempty" yaml:"gravityY,omitempty"`
	GravityScale         float32                    `json:"gravityScale,omitempty" yaml:"gravityScale,omitempty"`
	DampingMin           float32                    `json:"dampingMin,omitempty" yaml:"dampingMin,omitempty"`
	DampingMax           float32                    `json:"dampingMax,omitempty" yaml:"dampingMax,omitempty"`
	DampingCurve         []floatStopDoc             `json:"dampingCurve,omitempty" yaml:"dampingCurve,omitempty"`
	RadialAccelMin       float32                    `json:"radialAccelMin,omitempty" yaml:"radialAccelMin,omitempty"`
	RadialAccelMax       float32                    `json:"radialAccelMax,omitempty" yaml:"radialAccelMax,omitempty"`
	RadialAccelCurve     []floatStopDoc             `json:"radialAccelCurve,omitempty" yaml:"radialAccelCurve,omitempty"`
	TangentialAccelMin   float32                    `json:"tangentialAccelMin,omitempty" yaml:"tangentialAccelMin,omitempty"`
	TangentialAccelMax   float32                    `json:"tangentialAccelMax,omitempty" yaml:"tangentialAccelMax,omitempty"`
	TangentialAccelCurve []floatStopDoc             `json:"tangentialAccelCurve,omitempty" yaml:"tangentialAccelCurve,omitempty"`
	OrbitVelocityMin     float32                    `json:"orbitVelocityMin,omitempty" yaml:"orbitVelocityMin,omitempty"`
	OrbitVelocityMax     float32                    `json:"orbitVelocityMax,omitempty" yaml:"orbitVelocityMax,omitempty"`
	OrbitVelocityCurve   []floatStopDoc             `json:"orbitVelocityCurve,omitempty" yaml:"orbitVelocityCurve,omitempty"`
	VelocityOverLifetime *velocityOverLifetime2DDoc `json:"velocityOverLifetime,omitempty" yaml:"velocityOverLifetime,omitempty"`
	SpeedCurve           []floatStopDoc             `json:"speedCurve,omitempty" yaml:"speedCurve,omitempty"`
	LimitVelocity        *limitVelocityDoc          `json:"limitVelocity,omitempty" yaml:"limitVelocity,omitempty"`
	DragQuadratic        float32                    `json:"dragQuadratic,omitempty" yaml:"dragQuadratic,omitempty"`
	DragMultipliedBySize bool                       `json:"dragMultipliedBySize,omitempty" yaml:"dragMultipliedBySize,omitempty"`
	ScaleMin             float32                    `json:"scaleMin,omitempty" yaml:"scaleMin,omitempty"`
	ScaleMax             float32                    `json:"scaleMax,omitempty" yaml:"scaleMax,omitempty"`
	InitialRotationMin   float32                    `json:"initialRotationMin,omitempty" yaml:"initialRotationMin,omitempty"`
	InitialRotationMax   float32                    `json:"initialRotationMax,omitempty" yaml:"initialRotationMax,omitempty"`
	RotationSpeedMin     float32                    `json:"rotationSpeedMin,omitempty" yaml:"rotationSpeedMin,omitempty"`
	RotationSpeedMax     float32                    `json:"rotationSpeedMax,omitempty" yaml:"rotationSpeedMax,omitempty"`
	SizeCurve            []floatStopDoc             `json:"sizeCurve,omitempty" yaml:"sizeCurve,omitempty"`
	SizeCurveMax         []floatStopDoc             `json:"sizeCurveMax,omitempty" yaml:"sizeCurveMax,omitempty"`
	AlphaCurve           []floatStopDoc             `json:"alphaCurve,omitempty" yaml:"alphaCurve,omitempty"`
	AlphaCurveMax        []floatStopDoc             `json:"alphaCurveMax,omitempty" yaml:"alphaCurveMax,omitempty"`
	RotationCurve        []floatStopDoc             `json:"rotationCurve,omitempty" yaml:"rotationCurve,omitempty"`
	RotationCurveMax     []floatStopDoc             `json:"rotationCurveMax,omitempty" yaml:"rotationCurveMax,omitempty"`
	ColorCurve           []colorStopDoc             `json:"colorCurve,omitempty" yaml:"colorCurve,omitempty"`
	StartColor           []colorStopDoc             `json:"startColor,omitempty" yaml:"startColor,omitempty"`
	Seed                 docUint64                  `json:"seed,omitempty" yaml:"seed,omitempty"`
	Z                    docInt                     `json:"z,omitempty" yaml:"z,omitempty"`
	DrawOrder            string                     `json:"drawOrder,omitempty" yaml:"drawOrder,omitempty"`
	Blend                string                     `json:"blend,omitempty" yaml:"blend,omitempty"`
	AlignToVelocity      bool                       `json:"alignToVelocity,omitempty" yaml:"alignToVelocity,omitempty"`
	VelocityStretch      float32                    `json:"velocityStretch,omitempty" yaml:"velocityStretch,omitempty"`
	StretchMin           float32                    `json:"stretchMin,omitempty" yaml:"stretchMin,omitempty"`
	StretchMax           float32                    `json:"stretchMax,omitempty" yaml:"stretchMax,omitempty"`
	Flipbook             *flipbook2DDoc             `json:"flipbook,omitempty" yaml:"flipbook,omitempty"`
	Attractors           []attractor2DDoc           `json:"attractors,omitempty" yaml:"attractors,omitempty"`
	Turbulence           *turbulence2DDoc           `json:"turbulence,omitempty" yaml:"turbulence,omitempty"`
	FrameNames           []string                   `json:"frameNames,omitempty" yaml:"frameNames,omitempty"`
	Collision            *collisionDoc              `json:"collision,omitempty" yaml:"collision,omitempty"`
	Trail                *trailDoc                  `json:"trail,omitempty" yaml:"trail,omitempty"`
	SubEmitters          []subEmitterDoc            `json:"subEmitters,omitempty" yaml:"subEmitters,omitempty"`
}

// MarshalConfigYAML encodes cfg as a versioned YAML emitter definition (version: 1) with fixed key order and 2-space indentation, so saving the same Config always yields the same bytes.
func MarshalConfigYAML(cfg Config) ([]byte, error) {
	if out, ok, err := tryMarshalConfigYAMLFast(cfg); err != nil {
		return nil, err
	} else if ok {
		return out, nil
	}
	doc, err := configToDoc(cfg, true, 0, "")
	if err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := root.Encode(yamlzero.Clean(doc)); err != nil {
		return nil, fmt.Errorf("particles: encode config YAML: %w", err)
	}
	plainYAMLKeys(&root)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&root); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("particles: encode config YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("particles: encode config YAML: %w", err)
	}
	return buf.Bytes(), nil
}

// UnmarshalConfigYAML decodes a versioned YAML emitter definition into a Config. It refuses unknown fields, a key with no value, a second YAML document, a version other than FormatVersion or one inside a sub-emitter, an integer field written with a fraction, a shape size that does not apply to its kind, durations that are not strings such as "500ms", and colors that are not quoted "#rrggbb" or "#rrggbbaa" strings.
//
// Its errors are *loaderr.Error values that give the line and field of the problem and how to fix it; a caller that read data from a file names it with loaderr.WithFile, as LoadConfigFile does.
func UnmarshalConfigYAML(data []byte) (Config, error) {
	if cfg, ok := tryUnmarshalConfigYAMLFast(data); ok {
		return cfg, nil
	}
	cfg, err := unmarshalConfigYAML(data)
	if err != nil {
		return Config{}, loaderr.Locate(err, "", data, fixConfig)
	}
	yamlzero.Normalize(&cfg)
	return cfg, nil
}

func unmarshalConfigYAML(data []byte) (Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Config{}, errors.New("particles: empty config YAML")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return Config{}, errors.New("particles: empty config YAML")
		}
		return Config{}, fmt.Errorf("particles: decode config YAML: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return Config{}, errors.New("particles: unexpected trailing YAML document in config")
		}
		return Config{}, fmt.Errorf("particles: decode config YAML: %w", err)
	}
	if err := refuseYAMLNulls(&root); err != nil {
		return Config{}, err
	}

	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	var doc configDoc
	if err := strict.Decode(&doc); err != nil {
		return Config{}, fmt.Errorf("particles: decode config YAML: %w", err)
	}
	if doc.Version != FormatVersion {
		return Config{}, versionError(int(doc.Version))
	}
	return configFromDoc(&doc, 0, "")
}

// versionError is the error for a definition whose version is not FormatVersion.
func versionError(v int) error {
	return &loaderr.Error{Field: "version", Problem: fmt.Sprintf("particles: unsupported config version %d (want %d)", v, FormatVersion), Expected: strconv.Itoa(FormatVersion), Fix: fmt.Sprintf("set version: %d", FormatVersion)}
}

// plainYAMLKeys writes every mapping key without quotes. The encoder quotes "y" because YAML 1.1 read it as a boolean, but the schema's keys are all plain identifiers and YAML 1.2 (which the decoder follows) reads "y" as a string, so a hand-written `y: 120` saves back unchanged.
func plainYAMLKeys(n *yaml.Node) {
	if n.Kind == yaml.MappingNode {
		for i := 0; i < len(n.Content); i += 2 {
			n.Content[i].Style = 0
		}
	}
	for _, child := range n.Content {
		plainYAMLKeys(child)
	}
}

// refuseYAMLNulls rejects a mapping value or list item with no value. The schema has no field where null means anything, and the usual cause is an unquoted color such as `color: #ff8800`, which YAML reads as a comment. Aliases are not followed, since their anchors are checked where they are defined.
func refuseYAMLNulls(n *yaml.Node) error {
	switch n.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, child := range n.Content {
			if n.Kind == yaml.SequenceNode && isYAMLNull(child) {
				return nodeError(child, "give the list item a value, or remove it", "particles: line %d: list item has no value", child.Line)
			}
			if err := refuseYAMLNulls(child); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if isYAMLNull(value) {
				return nodeError(key, "give the key a value, or remove it; quote colors such as \"#ff8800\"", "particles: line %d: %q has no value (quote colors such as \"#ff8800\": an unquoted # starts a YAML comment)", key.Line, key.Value)
			}
			if err := refuseYAMLNulls(value); err != nil {
				return err
			}
		}
	}
	return nil
}

func isYAMLNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.ShortTag() == "!!null"
}

// MarshalConfigJSON encodes cfg into the versioned JSON form of the emitter definition (version: 1). Files people write use YAML (MarshalConfigYAML, SaveConfigFile); the JSON form is for programs that exchange definitions as JSON.
func MarshalConfigJSON(cfg Config) ([]byte, error) {
	doc, err := configToDoc(cfg, true, 0, "")
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(doc, "", "  ")
}

// UnmarshalConfigJSON decodes the versioned JSON form of an emitter definition into a Config. Its errors are *loaderr.Error values, as UnmarshalConfigYAML's are.
func UnmarshalConfigJSON(data []byte) (Config, error) {
	cfg, err := unmarshalConfigJSON(data)
	if err != nil {
		return Config{}, loaderr.Locate(err, "", data, fixConfig)
	}
	return cfg, nil
}

func unmarshalConfigJSON(data []byte) (Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Config{}, errors.New("particles: empty config JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var doc configDoc
	if err := dec.Decode(&doc); err != nil {
		return Config{}, fmt.Errorf("particles: decode config JSON: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return Config{}, errors.New("particles: unexpected trailing JSON data in config")
		}
		return Config{}, fmt.Errorf("particles: decode config JSON: %w", err)
	}
	if doc.Version != FormatVersion {
		return Config{}, versionError(int(doc.Version))
	}
	return configFromDoc(&doc, 0, "")
}

// fixReadConfig is the fix for an emitter definition that cannot be read.
const fixReadConfig = "check that the emitter definition exists at this path and can be read"

// LoadConfigFile reads and decodes a versioned YAML emitter definition file from disk, resolving any 2D image mask paths relative to the file's directory. Its errors are *loaderr.Error values that name path.
func LoadConfigFile(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, loaderr.Locate(err, path, nil, fixReadConfig)
	}
	cfg, err := UnmarshalConfigYAML(data)
	if err != nil {
		return Config{}, loaderr.WithFile(err, path)
	}
	if err := cfg.ResolveImageMasks(os.DirFS(filepath.Dir(path))); err != nil {
		return Config{}, loaderr.Locate(err, path, data, fixConfig)
	}
	return cfg, nil
}

// SaveConfigFile encodes cfg as a versioned YAML emitter definition and writes it to path.
func SaveConfigFile(path string, cfg Config) error {
	data, err := MarshalConfigYAML(cfg)
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// LoadConfigFS reads and decodes a versioned YAML emitter definition file from fsys, resolving any 2D image mask paths against fsys. Its errors are *loaderr.Error values that name the file.
func LoadConfigFS(fsys fs.FS, name string) (Config, error) {
	if fsys == nil {
		return Config{}, errors.New("particles: nil fs.FS")
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return Config{}, loaderr.Locate(err, name, nil, fixReadConfig)
	}
	cfg, err := UnmarshalConfigYAML(data)
	if err != nil {
		return Config{}, loaderr.WithFile(err, name)
	}
	if err := cfg.ResolveImageMasks(fsys); err != nil {
		return Config{}, loaderr.Locate(err, name, data, fixConfig)
	}
	return cfg, nil
}

func configToDoc(cfg Config, includeVersion bool, depth int, at string) (*configDoc, error) {
	if depth > maxSubEmitterDepth {
		return nil, fmt.Errorf("particles: sub-emitter nesting exceeds max depth %d", maxSubEmitterDepth)
	}
	if err := validateConfigFloats(cfg); err != nil {
		return nil, err
	}
	if err := validateConfigFeatures2D(cfg, at); err != nil {
		return nil, err
	}
	blendStr, err := blend2DName(cfg.Blend)
	if err != nil {
		return nil, err
	}
	drawOrderStr := ""
	switch cfg.DrawOrder {
	case DrawOrderOldestFirst:
	case DrawOrderYoungestFirst:
		drawOrderStr = "youngestFirst"
	default:
		return nil, loaderr.Errorf(loaderr.Join(at, "drawOrder"), "set drawOrder to oldestFirst or youngestFirst", "particles: unknown drawOrder %d", cfg.DrawOrder)
	}
	angleModeStr := ""
	switch cfg.AngleMode {
	case AngleModeFixed:
	case AngleModeRadial:
		angleModeStr = "radial"
	default:
		return nil, loaderr.Errorf(loaderr.Join(at, "angleMode"), "set angleMode to fixed or radial", "particles: unknown 2D angle mode %d", cfg.AngleMode)
	}
	overflowStr := ""
	switch cfg.Overflow {
	case OverflowDrop:
	case OverflowKillOldest:
		overflowStr = "killOldest"
	default:
		return nil, loaderr.Errorf(loaderr.Join(at, "overflow"), "set overflow to drop or killOldest", "particles: unknown overflow policy %d", cfg.Overflow)
	}
	shapeDocVal, err := shapeToDoc(cfg.Shape, loaderr.Join(at, "shape"))
	if err != nil {
		return nil, err
	}
	bursts, err := burstsToDoc(cfg.Bursts, at)
	if err != nil {
		return nil, err
	}
	rateCurveDoc, err := floatCurveToDoc(cfg.RateCurve, loaderr.Join(at, "rateCurve"))
	if err != nil {
		return nil, err
	}
	dampingCurveDoc, err := floatCurveToDoc(cfg.DampingCurve, loaderr.Join(at, "dampingCurve"))
	if err != nil {
		return nil, err
	}
	radialAccelCurveDoc, err := floatCurveToDoc(cfg.RadialAccelCurve, loaderr.Join(at, "radialAccelCurve"))
	if err != nil {
		return nil, err
	}
	tangentialAccelCurveDoc, err := floatCurveToDoc(cfg.TangentialAccelCurve, loaderr.Join(at, "tangentialAccelCurve"))
	if err != nil {
		return nil, err
	}
	orbitVelocityCurveDoc, err := floatCurveToDoc(cfg.OrbitVelocityCurve, loaderr.Join(at, "orbitVelocityCurve"))
	if err != nil {
		return nil, err
	}
	speedCurveDoc, err := floatCurveToDoc(cfg.SpeedCurve, loaderr.Join(at, "speedCurve"))
	if err != nil {
		return nil, err
	}
	var volDoc *velocityOverLifetime2DDoc
	if cfg.VelocityOverLifetime.active() || cfg.VelocityOverLifetime.Space != SpaceWorld {
		vxDoc, err := floatCurveToDoc(cfg.VelocityOverLifetime.X, loaderr.Join(at, "velocityOverLifetime", "x"))
		if err != nil {
			return nil, err
		}
		vyDoc, err := floatCurveToDoc(cfg.VelocityOverLifetime.Y, loaderr.Join(at, "velocityOverLifetime", "y"))
		if err != nil {
			return nil, err
		}
		volDoc = &velocityOverLifetime2DDoc{
			X:     vxDoc,
			Y:     vyDoc,
			Space: cfg.VelocityOverLifetime.Space.String(),
		}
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
	if cfg.Prewarm < 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "prewarm"), "use a non-negative duration such as 1.5s", "particles: prewarm %v must be non-negative", cfg.Prewarm)
	}
	doc := &configDoc{
		X:                    cfg.X,
		Y:                    cfg.Y,
		Rotation:             cfg.Rotation,
		Space:                cfg.Space.String(),
		Shape:                shapeDocVal,
		Rate:                 cfg.Rate,
		RateCurve:            rateCurveDoc,
		RateCurveDuration:    docDuration(cfg.RateCurveDuration),
		Bursts:               bursts,
		Prewarm:              docDuration(cfg.Prewarm),
		MaxParticles:         docInt(cfg.MaxParticles),
		Overflow:             overflowStr,
		LifetimeMin:          docDuration(cfg.LifetimeMin),
		LifetimeMax:          docDuration(cfg.LifetimeMax),
		SpeedMin:             cfg.SpeedMin,
		SpeedMax:             cfg.SpeedMax,
		AngleMin:             cfg.AngleMin,
		AngleMax:             cfg.AngleMax,
		AngleMode:            angleModeStr,
		GravityX:             cfg.GravityX,
		GravityY:             cfg.GravityY,
		GravityScale:         cfg.GravityScale,
		DampingMin:           cfg.DampingMin,
		DampingMax:           cfg.DampingMax,
		DampingCurve:         dampingCurveDoc,
		RadialAccelMin:       cfg.RadialAccelMin,
		RadialAccelMax:       cfg.RadialAccelMax,
		RadialAccelCurve:     radialAccelCurveDoc,
		TangentialAccelMin:   cfg.TangentialAccelMin,
		TangentialAccelMax:   cfg.TangentialAccelMax,
		TangentialAccelCurve: tangentialAccelCurveDoc,
		OrbitVelocityMin:     cfg.OrbitVelocityMin,
		OrbitVelocityMax:     cfg.OrbitVelocityMax,
		OrbitVelocityCurve:   orbitVelocityCurveDoc,
		VelocityOverLifetime: volDoc,
		SpeedCurve:           speedCurveDoc,
		LimitVelocity:        limitVelDoc,
		DragQuadratic:        cfg.DragQuadratic,
		DragMultipliedBySize: cfg.DragMultipliedBySize,
		ScaleMin:             cfg.ScaleMin,
		ScaleMax:             cfg.ScaleMax,
		InitialRotationMin:   cfg.InitialRotationMin,
		InitialRotationMax:   cfg.InitialRotationMax,
		RotationSpeedMin:     cfg.RotationSpeedMin,
		RotationSpeedMax:     cfg.RotationSpeedMax,
		SizeCurve:            sizeCurveDoc,
		SizeCurveMax:         sizeCurveMaxDoc,
		AlphaCurve:           alphaCurveDoc,
		AlphaCurveMax:        alphaCurveMaxDoc,
		RotationCurve:        rotCurveDoc,
		RotationCurveMax:     rotCurveMaxDoc,
		ColorCurve:           colorCurveDoc,
		StartColor:           startColorDoc,
		Seed:                 docUint64(cfg.Seed),
		Z:                    docInt(cfg.Z),
		DrawOrder:            drawOrderStr,
		Blend:                blendStr,
		AlignToVelocity:      cfg.AlignToVelocity,
		VelocityStretch:      cfg.VelocityStretch,
		StretchMin:           cfg.StretchMin,
		StretchMax:           cfg.StretchMax,
		FrameNames:           append([]string(nil), cfg.FrameNames...),
	}
	if cfg.Flipbook.Active() {
		doc.Flipbook = &flipbook2DDoc{
			Enabled:     cfg.Flipbook.Enabled,
			Columns:     docInt(cfg.Flipbook.Columns),
			Rows:        docInt(cfg.Flipbook.Rows),
			FPS:         cfg.Flipbook.FPS,
			Offset:      cfg.Flipbook.Offset,
			Loop:        cfg.Flipbook.Loop,
			RandomStart: cfg.Flipbook.RandomStart,
			FrameNames:  append([]string(nil), cfg.Flipbook.FrameNames...),
		}
	}
	if len(cfg.Attractors) > 0 {
		doc.Attractors = make([]attractor2DDoc, len(cfg.Attractors))
		for i, att := range cfg.Attractors {
			ad, err := attractor2DToDoc(att, loaderr.Join(at, "attractors", i))
			if err != nil {
				return nil, err
			}
			doc.Attractors[i] = ad
		}
	}
	if cfg.Turbulence != (Turbulence2D{}) {
		doc.Turbulence = &turbulence2DDoc{
			Strength:         cfg.Turbulence.Strength,
			Scale:            cfg.Turbulence.Scale,
			Speed:            cfg.Turbulence.Speed,
			Seed:             docUint64(cfg.Turbulence.Seed),
			Octaves:          docInt(cfg.Turbulence.Octaves),
			OctaveScale:      cfg.Turbulence.OctaveScale,
			OctaveMultiplier: cfg.Turbulence.OctaveMultiplier,
			Scroll:           vec2ToDoc(cfg.Turbulence.Scroll),
		}
	}
	if includeVersion {
		doc.Version = FormatVersion
	}

	col := cfg.Collision
	colAt := loaderr.Join(at, "collision")
	if isBadFloat(col.LifetimeLoss) || col.LifetimeLoss < 0 || col.LifetimeLoss > 1 {
		return nil, loaderr.Errorf(loaderr.Join(colAt, "lifetimeLoss"), "set lifetimeLoss to a finite number in [0, 1]", "particles: collision lifetimeLoss %g must be in [0, 1]", col.LifetimeLoss)
	}
	if isBadFloat(col.MinKillSpeed) || col.MinKillSpeed < 0 {
		return nil, loaderr.Errorf(loaderr.Join(colAt, "minKillSpeed"), "set minKillSpeed to a finite number >= 0", "particles: collision minKillSpeed %g must be non-negative", col.MinKillSpeed)
	}
	colDocs, err := colliders2DToDoc(col.Collider, loaderr.Join(colAt, "colliders"))
	if err != nil {
		return nil, err
	}
	if col.Enabled || col.Mode != CollideNone || col.Bounce != 0 || col.Friction != 0 || col.Radius != 0 || col.LifetimeLoss != 0 || col.MinKillSpeed != 0 || len(colDocs) > 0 {
		doc.Collision = &collisionDoc{
			Enabled:      col.Enabled,
			Mode:         col.Mode.String(),
			Bounce:       col.Bounce,
			Friction:     col.Friction,
			Radius:       col.Radius,
			LifetimeLoss: col.LifetimeLoss,
			MinKillSpeed: col.MinKillSpeed,
			Colliders:    colDocs,
		}
	}

	if cfg.Trail != nil {
		twc, err := floatCurveToDoc(cfg.Trail.WidthCurve, loaderr.Join(at, "trail", "widthCurve"))
		if err != nil {
			return nil, err
		}
		tcg, err := colorCurveToDoc(cfg.Trail.ColorGradient, loaderr.Join(at, "trail", "colorGradient"))
		if err != nil {
			return nil, err
		}
		jt := &trailDoc{
			MaxPoints:     docInt(cfg.Trail.MaxPoints),
			Lifetime:      cfg.Trail.Lifetime,
			MinDistance:   cfg.Trail.MinDistance,
			Width:         cfg.Trail.Width,
			WidthCurve:    twc,
			ColorGradient: tcg,
			TextureURI:    cfg.Trail.Texture.URI,
		}
		if cfg.Trail.Color != 0 {
			jc := docColor(cfg.Trail.Color)
			jt.Color = &jc
		}
		doc.Trail = jt
	}

	if len(cfg.SubEmitters) > 0 {
		doc.SubEmitters = make([]subEmitterDoc, len(cfg.SubEmitters))
		for i, rule := range cfg.SubEmitters {
			subDoc, err := configToDoc(rule.Config, false, depth+1, loaderr.Join(at, "subEmitters", i, "config"))
			if err != nil {
				return nil, err
			}
			doc.SubEmitters[i] = subEmitterDoc{
				Trigger:         rule.Trigger.String(),
				BurstCount:      docInt(rule.BurstCount),
				InheritVelocity: rule.InheritVelocity,
				Config:          subDoc,
			}
		}
	}
	return doc, nil
}

// configFromDoc builds the Config of doc, the definition at the field path at ("" for the top level), whose errors are *loaderr.Error values about fields under at.
func configFromDoc(doc *configDoc, depth int, at string) (Config, error) {
	if doc == nil {
		return Config{}, nil
	}
	if depth > maxSubEmitterDepth {
		return Config{}, loaderr.Errorf(at, fmt.Sprintf("nest sub-emitters at most %d deep", maxSubEmitterDepth), "particles: sub-emitter nesting exceeds max depth %d", maxSubEmitterDepth)
	}
	if depth > 0 && doc.Version != 0 {
		return Config{}, loaderr.Errorf(loaderr.Join(at, "version"), "remove version from the sub-emitter's config; only the top level has one", "particles: version is only allowed at the top level, not in a sub-emitter's config")
	}
	if err := validateConfigLimits2D(int64(doc.MaxParticles), doc.Rate, time.Duration(doc.LifetimeMin), time.Duration(doc.LifetimeMax), at); err != nil {
		return Config{}, err
	}
	if time.Duration(doc.Prewarm) < 0 {
		return Config{}, loaderr.Errorf(loaderr.Join(at, "prewarm"), "use a non-negative duration such as 1.5s", "particles: prewarm %v must be non-negative", time.Duration(doc.Prewarm))
	}
	space, err := parseSimulationSpace(doc.Space)
	if err != nil {
		return Config{}, &loaderr.Error{Field: loaderr.Join(at, "space"), Problem: err.Error(), Expected: `"world" or "local"`, Fix: "set space to world or local, or remove it for world", Err: err}
	}
	shape, err := shapeFromDoc(doc.Shape, loaderr.Join(at, "shape"))
	if err != nil {
		return Config{}, err
	}
	angleMode, err := parseAngleMode(doc.AngleMode)
	if err != nil {
		return Config{}, &loaderr.Error{Field: loaderr.Join(at, "angleMode"), Problem: err.Error(), Expected: `"fixed" or "radial"`, Fix: "set angleMode to fixed or radial, or remove it for fixed", Err: err}
	}
	blend, err := parseBlend2D(doc.Blend)
	if err != nil {
		return Config{}, &loaderr.Error{Field: loaderr.Join(at, "blend"), Problem: err.Error(), Expected: `"alpha", "additive", "multiply" or "screen"`, Fix: "set blend to alpha, additive, multiply or screen, or remove it for alpha", Err: err}
	}
	drawOrder, err := parseDrawOrder(doc.DrawOrder)
	if err != nil {
		return Config{}, &loaderr.Error{Field: loaderr.Join(at, "drawOrder"), Problem: err.Error(), Expected: `"oldestFirst" or "youngestFirst"`, Fix: "set drawOrder to oldestFirst or youngestFirst, or remove it for oldestFirst", Err: err}
	}
	overflow, err := parseOverflowPolicy(doc.Overflow)
	if err != nil {
		return Config{}, &loaderr.Error{Field: loaderr.Join(at, "overflow"), Problem: err.Error(), Expected: `"drop" or "killOldest"`, Fix: "set overflow to drop or killOldest, or remove it for drop", Err: err}
	}
	bursts, err := burstsFromDoc(doc.Bursts, at)
	if err != nil {
		return Config{}, err
	}
	rateCurve, err := floatCurveFromDoc(doc.RateCurve, loaderr.Join(at, "rateCurve"))
	if err != nil {
		return Config{}, err
	}
	dampingCurve, err := floatCurveFromDoc(doc.DampingCurve, loaderr.Join(at, "dampingCurve"))
	if err != nil {
		return Config{}, err
	}
	radialAccelCurve, err := floatCurveFromDoc(doc.RadialAccelCurve, loaderr.Join(at, "radialAccelCurve"))
	if err != nil {
		return Config{}, err
	}
	tangentialAccelCurve, err := floatCurveFromDoc(doc.TangentialAccelCurve, loaderr.Join(at, "tangentialAccelCurve"))
	if err != nil {
		return Config{}, err
	}
	orbitVelocityCurve, err := floatCurveFromDoc(doc.OrbitVelocityCurve, loaderr.Join(at, "orbitVelocityCurve"))
	if err != nil {
		return Config{}, err
	}
	speedCurve, err := floatCurveFromDoc(doc.SpeedCurve, loaderr.Join(at, "speedCurve"))
	if err != nil {
		return Config{}, err
	}
	var vol VelocityOverLifetime2D
	if doc.VelocityOverLifetime != nil {
		vx, err := floatCurveFromDoc(doc.VelocityOverLifetime.X, loaderr.Join(at, "velocityOverLifetime", "x"))
		if err != nil {
			return Config{}, err
		}
		vy, err := floatCurveFromDoc(doc.VelocityOverLifetime.Y, loaderr.Join(at, "velocityOverLifetime", "y"))
		if err != nil {
			return Config{}, err
		}
		vSpace, err := parseSimulationSpace(doc.VelocityOverLifetime.Space)
		if err != nil {
			return Config{}, &loaderr.Error{Field: loaderr.Join(at, "velocityOverLifetime", "space"), Problem: err.Error(), Expected: `"world" or "local"`, Fix: "set space to world or local, or remove it for world", Err: err}
		}
		vol = VelocityOverLifetime2D{X: vx, Y: vy, Space: vSpace}
	}
	var limitVel LimitVelocity
	if doc.LimitVelocity != nil {
		lvSpeed, err := floatCurveFromDoc(doc.LimitVelocity.Speed, loaderr.Join(at, "limitVelocity", "speed"))
		if err != nil {
			return Config{}, err
		}
		limitVel = LimitVelocity{Speed: lvSpeed, Dampen: doc.LimitVelocity.Dampen}
	}
	sizeCurve, err := floatCurveFromDoc(doc.SizeCurve, loaderr.Join(at, "sizeCurve"))
	if err != nil {
		return Config{}, err
	}
	sizeCurveMax, err := floatCurveFromDoc(doc.SizeCurveMax, loaderr.Join(at, "sizeCurveMax"))
	if err != nil {
		return Config{}, err
	}
	alphaCurve, err := floatCurveFromDoc(doc.AlphaCurve, loaderr.Join(at, "alphaCurve"))
	if err != nil {
		return Config{}, err
	}
	alphaCurveMax, err := floatCurveFromDoc(doc.AlphaCurveMax, loaderr.Join(at, "alphaCurveMax"))
	if err != nil {
		return Config{}, err
	}
	rotCurve, err := floatCurveFromDoc(doc.RotationCurve, loaderr.Join(at, "rotationCurve"))
	if err != nil {
		return Config{}, err
	}
	rotCurveMax, err := floatCurveFromDoc(doc.RotationCurveMax, loaderr.Join(at, "rotationCurveMax"))
	if err != nil {
		return Config{}, err
	}
	colorCurve, err := colorCurveFromDoc(doc.ColorCurve, loaderr.Join(at, "colorCurve"))
	if err != nil {
		return Config{}, err
	}
	startColor, err := colorCurveFromDoc(doc.StartColor, loaderr.Join(at, "startColor"))
	if err != nil {
		return Config{}, err
	}
	var flipbook Flipbook2D
	if doc.Flipbook != nil {
		flipbook = Flipbook2D{
			Enabled:     doc.Flipbook.Enabled,
			Columns:     int(doc.Flipbook.Columns),
			Rows:        int(doc.Flipbook.Rows),
			FPS:         doc.Flipbook.FPS,
			Offset:      doc.Flipbook.Offset,
			Loop:        doc.Flipbook.Loop,
			RandomStart: doc.Flipbook.RandomStart,
			FrameNames:  append([]string(nil), doc.Flipbook.FrameNames...),
		}
	}
	var attractors []Attractor2D
	if len(doc.Attractors) > 0 {
		attractors = make([]Attractor2D, len(doc.Attractors))
		for i := range doc.Attractors {
			a, err := attractor2DFromDoc(&doc.Attractors[i], loaderr.Join(at, "attractors", i))
			if err != nil {
				return Config{}, err
			}
			attractors[i] = a
		}
	}
	var turbulence Turbulence2D
	if doc.Turbulence != nil {
		turbulence = Turbulence2D{
			Strength:         doc.Turbulence.Strength,
			Scale:            doc.Turbulence.Scale,
			Speed:            doc.Turbulence.Speed,
			Seed:             uint64(doc.Turbulence.Seed),
			Octaves:          int(doc.Turbulence.Octaves),
			OctaveScale:      doc.Turbulence.OctaveScale,
			OctaveMultiplier: doc.Turbulence.OctaveMultiplier,
			Scroll:           vec2FromDoc(doc.Turbulence.Scroll),
		}
	}
	cfg := Config{
		X:                    doc.X,
		Y:                    doc.Y,
		Rotation:             doc.Rotation,
		Space:                space,
		Shape:                shape,
		Rate:                 doc.Rate,
		RateCurve:            rateCurve,
		RateCurveDuration:    time.Duration(doc.RateCurveDuration),
		Bursts:               bursts,
		Prewarm:              time.Duration(doc.Prewarm),
		MaxParticles:         int(doc.MaxParticles),
		Overflow:             overflow,
		LifetimeMin:          time.Duration(doc.LifetimeMin),
		LifetimeMax:          time.Duration(doc.LifetimeMax),
		SpeedMin:             doc.SpeedMin,
		SpeedMax:             doc.SpeedMax,
		AngleMin:             doc.AngleMin,
		AngleMax:             doc.AngleMax,
		AngleMode:            angleMode,
		GravityX:             doc.GravityX,
		GravityY:             doc.GravityY,
		GravityScale:         doc.GravityScale,
		DampingMin:           doc.DampingMin,
		DampingMax:           doc.DampingMax,
		DampingCurve:         dampingCurve,
		RadialAccelMin:       doc.RadialAccelMin,
		RadialAccelMax:       doc.RadialAccelMax,
		RadialAccelCurve:     radialAccelCurve,
		TangentialAccelMin:   doc.TangentialAccelMin,
		TangentialAccelMax:   doc.TangentialAccelMax,
		TangentialAccelCurve: tangentialAccelCurve,
		OrbitVelocityMin:     doc.OrbitVelocityMin,
		OrbitVelocityMax:     doc.OrbitVelocityMax,
		OrbitVelocityCurve:   orbitVelocityCurve,
		VelocityOverLifetime: vol,
		SpeedCurve:           speedCurve,
		LimitVelocity:        limitVel,
		DragQuadratic:        doc.DragQuadratic,
		DragMultipliedBySize: doc.DragMultipliedBySize,
		ScaleMin:             doc.ScaleMin,
		ScaleMax:             doc.ScaleMax,
		InitialRotationMin:   doc.InitialRotationMin,
		InitialRotationMax:   doc.InitialRotationMax,
		RotationSpeedMin:     doc.RotationSpeedMin,
		RotationSpeedMax:     doc.RotationSpeedMax,
		SizeCurve:            sizeCurve,
		SizeCurveMax:         sizeCurveMax,
		AlphaCurve:           alphaCurve,
		AlphaCurveMax:        alphaCurveMax,
		RotationCurve:        rotCurve,
		RotationCurveMax:     rotCurveMax,
		ColorCurve:           colorCurve,
		StartColor:           startColor,
		Seed:                 uint64(doc.Seed),
		Z:                    int(doc.Z),
		DrawOrder:            drawOrder,
		Blend:                blend,
		AlignToVelocity:      doc.AlignToVelocity,
		VelocityStretch:      doc.VelocityStretch,
		StretchMin:           doc.StretchMin,
		StretchMax:           doc.StretchMax,
		Flipbook:             flipbook,
		Attractors:           attractors,
		Turbulence:           turbulence,
		FrameNames:           append([]string(nil), doc.FrameNames...),
	}

	if doc.Collision != nil {
		colAt := loaderr.Join(at, "collision")
		mode, err := parseCollisionMode(doc.Collision.Mode)
		if err != nil {
			return Config{}, &loaderr.Error{Field: loaderr.Join(colAt, "mode"), Problem: err.Error(), Expected: `"none", "stop", "bounce", "kill" or "stick"`, Fix: "use one of the collision modes, or remove mode for none", Err: err}
		}
		if isBadFloat(doc.Collision.LifetimeLoss) || doc.Collision.LifetimeLoss < 0 || doc.Collision.LifetimeLoss > 1 {
			return Config{}, loaderr.Errorf(loaderr.Join(colAt, "lifetimeLoss"), "set lifetimeLoss to a finite number in [0, 1]", "particles: collision lifetimeLoss %g must be in [0, 1]", doc.Collision.LifetimeLoss)
		}
		if isBadFloat(doc.Collision.MinKillSpeed) || doc.Collision.MinKillSpeed < 0 {
			return Config{}, loaderr.Errorf(loaderr.Join(colAt, "minKillSpeed"), "set minKillSpeed to a finite number >= 0", "particles: collision minKillSpeed %g must be non-negative", doc.Collision.MinKillSpeed)
		}
		collider, err := colliders2DFromDoc(doc.Collision.Colliders, loaderr.Join(colAt, "colliders"))
		if err != nil {
			return Config{}, err
		}
		cfg.Collision = CollisionConfig{
			Enabled:      doc.Collision.Enabled,
			Mode:         mode,
			Bounce:       doc.Collision.Bounce,
			Friction:     doc.Collision.Friction,
			Radius:       doc.Collision.Radius,
			LifetimeLoss: doc.Collision.LifetimeLoss,
			MinKillSpeed: doc.Collision.MinKillSpeed,
			Collider:     collider,
		}
	}

	if doc.Trail != nil {
		if int64(doc.Trail.MaxPoints) < 0 {
			return Config{}, loaderr.Errorf(loaderr.Join(at, "trail", "maxPoints"), fmt.Sprintf("set maxPoints to a whole number from 0 to %d (0 defaults to %d)", MaxTrailPointsLimit, defaultTrailMaxPoints), "particles: trail maxPoints %d must not be negative", int64(doc.Trail.MaxPoints))
		}
		if int64(doc.Trail.MaxPoints) > MaxTrailPointsLimit {
			return Config{}, loaderr.Errorf(loaderr.Join(at, "trail", "maxPoints"), fmt.Sprintf("set maxPoints to at most %d", MaxTrailPointsLimit), "particles: trail maxPoints %d exceeds limit %d", int64(doc.Trail.MaxPoints), MaxTrailPointsLimit)
		}
		twc, err := floatCurveFromDoc(doc.Trail.WidthCurve, loaderr.Join(at, "trail", "widthCurve"))
		if err != nil {
			return Config{}, err
		}
		tcg, err := colorCurveFromDoc(doc.Trail.ColorGradient, loaderr.Join(at, "trail", "colorGradient"))
		if err != nil {
			return Config{}, err
		}
		tc := TrailConfig{
			MaxPoints:     int(doc.Trail.MaxPoints),
			Lifetime:      doc.Trail.Lifetime,
			MinDistance:   doc.Trail.MinDistance,
			Width:         doc.Trail.Width,
			WidthCurve:    twc,
			ColorGradient: tcg,
		}
		if doc.Trail.Color != nil {
			tc.Color = core.Color(*doc.Trail.Color)
		}
		if doc.Trail.TextureURI != "" {
			tc.Texture = core.ImageSource{URI: doc.Trail.TextureURI}
		}
		cfg.Trail = &tc
	}

	if len(doc.SubEmitters) > 0 {
		cfg.SubEmitters = make([]SubEmitterRule, len(doc.SubEmitters))
		for i, sub := range doc.SubEmitters {
			trig, err := parseSubEmitterTrigger(sub.Trigger)
			if err != nil {
				return Config{}, &loaderr.Error{Field: loaderr.Join(at, "subEmitters", i, "trigger"), Problem: err.Error(), Expected: `"birth", "death" or "collision"`, Fix: "use one of the triggers, or remove trigger for birth", Err: err}
			}
			var subCfg Config
			if sub.Config != nil {
				subCfg, err = configFromDoc(sub.Config, depth+1, loaderr.Join(at, "subEmitters", i, "config"))
				if err != nil {
					return Config{}, err
				}
			} else if depth+1 > maxSubEmitterDepth {
				return Config{}, loaderr.Errorf(loaderr.Join(at, "subEmitters", i), fmt.Sprintf("nest sub-emitters at most %d deep", maxSubEmitterDepth), "particles: sub-emitter nesting exceeds max depth %d", maxSubEmitterDepth)
			}
			if int64(sub.BurstCount) < 0 {
				return Config{}, loaderr.Errorf(loaderr.Join(at, "subEmitters", i, "burstCount"), fmt.Sprintf("set burstCount to a whole number from 0 to %d", MaxParticlesLimit), "particles: sub-emitter burstCount %d must not be negative", int64(sub.BurstCount))
			}
			if int64(sub.BurstCount) > MaxParticlesLimit {
				return Config{}, loaderr.Errorf(loaderr.Join(at, "subEmitters", i, "burstCount"), fmt.Sprintf("set burstCount to at most %d", MaxParticlesLimit), "particles: sub-emitter burstCount %d exceeds limit %d", int64(sub.BurstCount), MaxParticlesLimit)
			}
			cfg.SubEmitters[i] = SubEmitterRule{
				Trigger:         trig,
				Config:          subCfg,
				BurstCount:      int(sub.BurstCount),
				InheritVelocity: sub.InheritVelocity,
			}
		}
	}

	if err := validateConfigFloats(cfg); err != nil {
		return Config{}, loaderr.Errorf(at, "use finite numbers throughout the emitter definition", "%w", err)
	}
	if err := validateConfigFeatures2D(cfg, at); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func validateConfigLimits2D(maxParticles int64, rate float32, lifetimeMin, lifetimeMax time.Duration, at string) error {
	if maxParticles < 0 {
		return loaderr.Errorf(loaderr.Join(at, "maxParticles"), fmt.Sprintf("set maxParticles to a whole number from 0 to %d (0 defaults to %d)", MaxParticlesLimit, defaultMaxParticles), "particles: maxParticles %d must not be negative", maxParticles)
	}
	if maxParticles > MaxParticlesLimit {
		return loaderr.Errorf(loaderr.Join(at, "maxParticles"), fmt.Sprintf("set maxParticles to at most %d", MaxParticlesLimit), "particles: maxParticles %d exceeds limit %d", maxParticles, MaxParticlesLimit)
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
		return loaderr.Errorf(loaderr.Join(at, "lifetimeMax"), "set lifetimeMax to a non-negative duration such as \"700ms\" (0 defaults to lifetimeMin)", "particles: lifetimeMax %v must not be negative", lifetimeMax)
	}
	return nil
}

func validateConfigFeatures2D(cfg Config, at string) error {
	if err := validateConfigLimits2D(int64(cfg.MaxParticles), cfg.Rate, cfg.LifetimeMin, cfg.LifetimeMax, at); err != nil {
		return err
	}
	if cfg.RateCurveDuration < 0 {
		return loaderr.Errorf(loaderr.Join(at, "rateCurveDuration"), "set rateCurveDuration to a non-negative duration such as \"1s\"", "particles: rateCurveDuration %v must not be negative", cfg.RateCurveDuration)
	}
	if cfg.Trail != nil {
		if cfg.Trail.MaxPoints < 0 {
			return loaderr.Errorf(loaderr.Join(at, "trail", "maxPoints"), fmt.Sprintf("set maxPoints to a whole number from 0 to %d (0 defaults to %d)", MaxTrailPointsLimit, defaultTrailMaxPoints), "particles: trail maxPoints %d must not be negative", cfg.Trail.MaxPoints)
		}
		if cfg.Trail.MaxPoints > MaxTrailPointsLimit {
			return loaderr.Errorf(loaderr.Join(at, "trail", "maxPoints"), fmt.Sprintf("set maxPoints to at most %d", MaxTrailPointsLimit), "particles: trail maxPoints %d exceeds limit %d", cfg.Trail.MaxPoints, MaxTrailPointsLimit)
		}
	}
	for i, sub := range cfg.SubEmitters {
		if sub.BurstCount < 0 {
			return loaderr.Errorf(loaderr.Join(at, "subEmitters", i, "burstCount"), fmt.Sprintf("set burstCount to a whole number from 0 to %d", MaxParticlesLimit), "particles: sub-emitter burstCount %d must not be negative", sub.BurstCount)
		}
		if sub.BurstCount > MaxParticlesLimit {
			return loaderr.Errorf(loaderr.Join(at, "subEmitters", i, "burstCount"), fmt.Sprintf("set burstCount to at most %d", MaxParticlesLimit), "particles: sub-emitter burstCount %d exceeds limit %d", sub.BurstCount, MaxParticlesLimit)
		}
	}
	if cfg.ScaleMin < 0 {
		return loaderr.Errorf(loaderr.Join(at, "scaleMin"), "set scaleMin to 0 or greater", "particles: scaleMin must not be negative")
	}
	if cfg.ScaleMax < 0 {
		return loaderr.Errorf(loaderr.Join(at, "scaleMax"), "set scaleMax to 0 or greater", "particles: scaleMax must not be negative")
	}
	if cfg.ScaleMax > 0 && cfg.ScaleMax < cfg.ScaleMin {
		return loaderr.Errorf(loaderr.Join(at, "scaleMax"), "set scaleMax >= scaleMin or 0 to match scaleMin", "particles: scaleMax %g must not be less than scaleMin %g", cfg.ScaleMax, cfg.ScaleMin)
	}
	if cfg.VelocityStretch < 0 {
		return loaderr.Errorf(loaderr.Join(at, "velocityStretch"), "set velocityStretch to 0 or greater", "particles: velocityStretch must not be negative")
	}
	if cfg.StretchMin < 0 {
		return loaderr.Errorf(loaderr.Join(at, "stretchMin"), "set stretchMin to 0 or greater", "particles: stretchMin must not be negative")
	}
	if cfg.StretchMax < 0 {
		return loaderr.Errorf(loaderr.Join(at, "stretchMax"), "set stretchMax to 0 or greater", "particles: stretchMax must not be negative")
	}
	if cfg.StretchMin > 0 && cfg.StretchMax > 0 && cfg.StretchMax < cfg.StretchMin {
		return loaderr.Errorf(loaderr.Join(at, "stretchMax"), "set stretchMax >= stretchMin or 0 for uncapped", "particles: stretchMax %g must not be less than stretchMin %g", cfg.StretchMax, cfg.StretchMin)
	}
	if cfg.Flipbook.Columns < 0 {
		return loaderr.Errorf(loaderr.Join(at, "flipbook", "columns"), "set flipbook columns to a non-negative integer", "particles: flipbook columns must not be negative")
	}
	if cfg.Flipbook.Rows < 0 {
		return loaderr.Errorf(loaderr.Join(at, "flipbook", "rows"), "set flipbook rows to a non-negative integer", "particles: flipbook rows must not be negative")
	}
	if cfg.Flipbook.FPS < 0 {
		return loaderr.Errorf(loaderr.Join(at, "flipbook", "fps"), "set flipbook fps to 0 or greater", "particles: flipbook fps must not be negative")
	}
	if cfg.Flipbook.Offset < 0 {
		return loaderr.Errorf(loaderr.Join(at, "flipbook", "offset"), "set flipbook offset to 0 or greater", "particles: flipbook offset must not be negative")
	}
	if cfg.Turbulence.Strength < 0 {
		return loaderr.Errorf(loaderr.Join(at, "turbulence", "strength"), "set turbulence strength to 0 or greater", "particles: turbulence strength must not be negative")
	}
	if cfg.Turbulence.Scale < 0 {
		return loaderr.Errorf(loaderr.Join(at, "turbulence", "scale"), "set turbulence scale to 0 or greater", "particles: turbulence scale must not be negative")
	}
	if cfg.Turbulence.Octaves < 0 || cfg.Turbulence.Octaves > 8 {
		return loaderr.Errorf(loaderr.Join(at, "turbulence", "octaves"), "set turbulence octaves to an integer in 1..8 (or omit for 1)", "particles: turbulence octaves %d must be in [0, 8]", cfg.Turbulence.Octaves)
	}
	if cfg.Turbulence.OctaveScale < 0 {
		return loaderr.Errorf(loaderr.Join(at, "turbulence", "octaveScale"), "set turbulence octaveScale to 0 or greater (0 defaults to 2)", "particles: turbulence octaveScale must not be negative")
	}
	if cfg.Turbulence.OctaveMultiplier < 0 {
		return loaderr.Errorf(loaderr.Join(at, "turbulence", "octaveMultiplier"), "set turbulence octaveMultiplier to 0 or greater (0 defaults to 0.5)", "particles: turbulence octaveMultiplier must not be negative")
	}
	if cfg.DragQuadratic < 0 {
		return loaderr.Errorf(loaderr.Join(at, "dragQuadratic"), "set dragQuadratic to 0 or greater", "particles: dragQuadratic must not be negative")
	}
	if cfg.LimitVelocity.Dampen < 0 || cfg.LimitVelocity.Dampen > 1 {
		return loaderr.Errorf(loaderr.Join(at, "limitVelocity", "dampen"), "set limitVelocity.dampen to a finite number in [0, 1]", "particles: limitVelocity dampen %g must be in [0, 1]", cfg.LimitVelocity.Dampen)
	}
	if cfg.Shape.kind == shapeLine && cfg.Shape.length < 0 {
		return loaderr.Errorf(loaderr.Join(at, "shape", "length"), "set line length to 0 or greater", "particles: line shape length must not be negative")
	}
	if (cfg.Shape.kind == shapeCircle || cfg.Shape.kind == shapeRing) && cfg.Shape.innerRadius != 0 {
		if cfg.Shape.innerRadius < 0 {
			return loaderr.Errorf(loaderr.Join(at, "shape", "innerRadius"), "set innerRadius to 0 or greater", "particles: shape innerRadius must not be negative")
		}
		if cfg.Shape.radius <= 0 || cfg.Shape.innerRadius > cfg.Shape.radius {
			return loaderr.Errorf(loaderr.Join(at, "shape", "innerRadius"), "set innerRadius <= radius", "particles: shape innerRadius %g must not exceed radius %g", cfg.Shape.innerRadius, cfg.Shape.radius)
		}
	}
	return nil
}

func vec2ToDoc(v math2d.Vec2) *vec2Doc {
	if v == (math2d.Vec2{}) {
		return nil
	}
	return &vec2Doc{X: v.X, Y: v.Y}
}

func vec2FromDoc(d *vec2Doc) math2d.Vec2 {
	if d == nil {
		return math2d.Vec2{}
	}
	return math2d.Vec2{X: d.X, Y: d.Y}
}

func validateVectorField2D(f *VectorField2D, at string) error {
	if f.SizeX < 2 || f.SizeY < 2 {
		return loaderr.Errorf(at, "set vectorField sizeX and sizeY to at least 2", "particles: vectorField dimensions must be at least 2")
	}
	if isBadFloat(f.Min.X) || isBadFloat(f.Min.Y) || isBadFloat(f.Max.X) || isBadFloat(f.Max.Y) || !(f.Max.X > f.Min.X && f.Max.Y > f.Min.Y) {
		return loaderr.Errorf(at, "set finite vectorField min < max bounds", "particles: vectorField bounds must be finite with min < max")
	}
	n := len(f.Vectors)
	if f.SizeX > n/f.SizeY || f.SizeX*f.SizeY != n {
		return loaderr.Errorf(at, "provide exactly sizeX*sizeY vectors", "particles: vectorField vector count %d does not match %dx%d", n, f.SizeX, f.SizeY)
	}
	for _, v := range f.Vectors {
		if isBadFloat(v.X) || isBadFloat(v.Y) {
			return loaderr.Errorf(at, "use finite vectors in vectorField", "particles: vectorField contains NaN or Inf")
		}
	}
	return nil
}

func attractor2DToDoc(a Attractor2D, at string) (attractor2DDoc, error) {
	if a.Radius < 0 || isBadFloat(a.Radius) {
		return attractor2DDoc{}, loaderr.Errorf(at, "set radius to a finite number >= 0", "particles: attractor radius must be finite and non-negative")
	}
	if a.Width < 0 || a.Height < 0 || isBadFloat(a.Width) || isBadFloat(a.Height) {
		return attractor2DDoc{}, loaderr.Errorf(at, "set width and height to finite numbers >= 0", "particles: attractor width and height must be finite and non-negative")
	}
	if a.Attenuation < 0 || isBadFloat(a.Attenuation) {
		return attractor2DDoc{}, loaderr.Errorf(at, "set attenuation to a finite number >= 0", "particles: attractor attenuation must be finite and non-negative")
	}
	if a.Directionality < 0 || a.Directionality > 1 || isBadFloat(a.Directionality) {
		return attractor2DDoc{}, loaderr.Errorf(at, "set directionality in [0, 1]", "particles: attractor directionality must be in [0, 1]")
	}
	for _, v := range []float32{a.X, a.Y, a.Rotation, a.Strength, a.RadialStrength, a.DirectionX, a.DirectionY} {
		if isBadFloat(v) {
			return attractor2DDoc{}, loaderr.Errorf(at, "use finite numbers in attractor definitions", "particles: attractor contains NaN or Inf")
		}
	}
	d := attractor2DDoc{
		Kind:           a.Kind.String(),
		X:              a.X,
		Y:              a.Y,
		Rotation:       a.Rotation,
		Radius:         a.Radius,
		Width:          a.Width,
		Height:         a.Height,
		Strength:       a.Strength,
		RadialStrength: a.RadialStrength,
		Attenuation:    a.Attenuation,
		DirectionX:     a.DirectionX,
		DirectionY:     a.DirectionY,
		Directionality: a.Directionality,
	}
	if a.VectorField != nil {
		if err := validateVectorField2D(a.VectorField, loaderr.Join(at, "vectorField")); err != nil {
			return attractor2DDoc{}, err
		}
		vecs := make([]vec2Doc, len(a.VectorField.Vectors))
		for i, v := range a.VectorField.Vectors {
			vecs[i] = vec2Doc{X: v.X, Y: v.Y}
		}
		d.VectorField = &vectorField2DDoc{
			Min:     vec2ToDoc(a.VectorField.Min),
			Max:     vec2ToDoc(a.VectorField.Max),
			SizeX:   docInt(a.VectorField.SizeX),
			SizeY:   docInt(a.VectorField.SizeY),
			Vectors: vecs,
		}
	}
	return d, nil
}

func attractor2DFromDoc(d *attractor2DDoc, at string) (Attractor2D, error) {
	k, err := parseAttractor2DKind(d.Kind)
	if err != nil {
		return Attractor2D{}, &loaderr.Error{Field: loaderr.Join(at, "kind"), Problem: err.Error(), Expected: `"point", "vortex", "box" or "vectorField"`, Fix: "set attractor kind to point, vortex, box or vectorField", Err: err}
	}
	a := Attractor2D{
		Kind:           k,
		X:              d.X,
		Y:              d.Y,
		Rotation:       d.Rotation,
		Radius:         d.Radius,
		Width:          d.Width,
		Height:         d.Height,
		Strength:       d.Strength,
		RadialStrength: d.RadialStrength,
		Attenuation:    d.Attenuation,
		DirectionX:     d.DirectionX,
		DirectionY:     d.DirectionY,
		Directionality: d.Directionality,
	}
	if d.VectorField != nil {
		vecs := make([]math2d.Vec2, len(d.VectorField.Vectors))
		for i, vd := range d.VectorField.Vectors {
			vecs[i] = math2d.Vec2{X: vd.X, Y: vd.Y}
		}
		a.VectorField = &VectorField2D{
			Min:     vec2FromDoc(d.VectorField.Min),
			Max:     vec2FromDoc(d.VectorField.Max),
			SizeX:   int(d.VectorField.SizeX),
			SizeY:   int(d.VectorField.SizeY),
			Vectors: vecs,
		}
	}
	if _, err := attractor2DToDoc(a, at); err != nil {
		return Attractor2D{}, err
	}
	return a, nil
}

func validateConfigFloats(cfg Config) error {
	floats := []float32{
		cfg.X, cfg.Y, cfg.Rotation, cfg.Rate,
		cfg.SpeedMin, cfg.SpeedMax, cfg.AngleMin, cfg.AngleMax,
		cfg.GravityX, cfg.GravityY, cfg.GravityScale,
		cfg.DampingMin, cfg.DampingMax,
		cfg.RadialAccelMin, cfg.RadialAccelMax,
		cfg.TangentialAccelMin, cfg.TangentialAccelMax,
		cfg.OrbitVelocityMin, cfg.OrbitVelocityMax,
		cfg.LimitVelocity.Dampen, cfg.DragQuadratic,
		cfg.ScaleMin, cfg.ScaleMax,
		cfg.InitialRotationMin, cfg.InitialRotationMax,
		cfg.RotationSpeedMin, cfg.RotationSpeedMax,
		cfg.VelocityStretch, cfg.StretchMin, cfg.StretchMax,
		cfg.Flipbook.FPS, cfg.Flipbook.Offset,
		cfg.Turbulence.Strength, cfg.Turbulence.Scale, cfg.Turbulence.Speed,
		cfg.Turbulence.OctaveScale, cfg.Turbulence.OctaveMultiplier, cfg.Turbulence.Scroll.X, cfg.Turbulence.Scroll.Y,
		cfg.Shape.radius, cfg.Shape.innerRadius, cfg.Shape.width, cfg.Shape.height, cfg.Shape.length,
		cfg.Shape.arc, cfg.Shape.Offset.X, cfg.Shape.Offset.Y, cfg.Shape.Rotation, cfg.Shape.Scale.X, cfg.Shape.Scale.Y,
		cfg.Collision.Bounce, cfg.Collision.Friction, cfg.Collision.Radius,
		cfg.Collision.LifetimeLoss, cfg.Collision.MinKillSpeed,
	}
	for _, v := range floats {
		if isBadFloat(v) {
			return errors.New("particles: config contains NaN or Inf float value")
		}
	}
	if cfg.Shape.kind == shapePoints && cfg.Shape.points != nil {
		for _, p := range cfg.Shape.points.points {
			if isBadFloat(p.X) || isBadFloat(p.Y) {
				return errors.New("particles: points shape contains NaN or Inf")
			}
		}
		for _, n := range cfg.Shape.points.normals {
			if isBadFloat(n.X) || isBadFloat(n.Y) {
				return errors.New("particles: points shape normal contains NaN or Inf")
			}
		}
	}
	if cfg.Shape.kind == shapeImage && cfg.Shape.image != nil {
		if isBadFloat(cfg.Shape.image.alphaThreshold) {
			return errors.New("particles: image shape alphaThreshold contains NaN or Inf")
		}
	}
	for _, curve := range []FloatCurve{
		cfg.RateCurve,
		cfg.DampingCurve, cfg.RadialAccelCurve, cfg.TangentialAccelCurve,
		cfg.OrbitVelocityCurve, cfg.VelocityOverLifetime.X, cfg.VelocityOverLifetime.Y,
		cfg.SpeedCurve, cfg.LimitVelocity.Speed,
		cfg.SizeCurve, cfg.SizeCurveMax, cfg.AlphaCurve, cfg.AlphaCurveMax, cfg.RotationCurve, cfg.RotationCurveMax,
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
	for _, b := range cfg.Bursts {
		if isBadFloat(b.Probability) {
			return errors.New("particles: burst probability contains NaN or Inf")
		}
	}
	if cfg.Trail != nil {
		for _, v := range []float32{cfg.Trail.Lifetime, cfg.Trail.MinDistance, cfg.Trail.Width} {
			if isBadFloat(v) {
				return errors.New("particles: trail config contains NaN or Inf")
			}
		}
		for _, s := range cfg.Trail.WidthCurve {
			if isBadFloat(s.T) || isBadFloat(s.Value) {
				return errors.New("particles: trail width curve contains NaN or Inf")
			}
		}
		for _, s := range cfg.Trail.ColorGradient {
			if isBadFloat(s.T) {
				return errors.New("particles: trail color gradient contains NaN or Inf")
			}
		}
	}
	for _, sub := range cfg.SubEmitters {
		if isBadFloat(sub.InheritVelocity) {
			return errors.New("particles: sub-emitter inheritVelocity contains NaN or Inf")
		}
	}
	return nil
}

func shapeToDoc(s Shape, at string) (*shapeDoc, error) {
	if isBadFloat(s.Offset.X) || isBadFloat(s.Offset.Y) {
		return nil, loaderr.Errorf(loaderr.Join(at, "offset"), "use finite offset coordinates", "particles: shape offset contains NaN or Inf")
	}
	if isBadFloat(s.Rotation) {
		return nil, loaderr.Errorf(loaderr.Join(at, "rotation"), "use a finite rotation in radians", "particles: shape rotation contains NaN or Inf")
	}
	if isBadFloat(s.Scale.X) || isBadFloat(s.Scale.Y) {
		return nil, loaderr.Errorf(loaderr.Join(at, "scale"), "use finite scale factors", "particles: shape scale contains NaN or Inf")
	}

	d := &shapeDoc{
		Offset:   vec2ToDoc(s.Offset),
		Rotation: s.Rotation,
		Scale:    vec2ToDoc(s.Scale),
	}

	if s.arc != 0 {
		if s.kind != shapeCircle && s.kind != shapeRing {
			return nil, loaderr.Errorf(loaderr.Join(at, "arc"), "arc applies only to circle and ring shapes", "particles: a %s shape takes no arc", s.Kind())
		}
		if isBadFloat(s.arc) || s.arc <= 0 || s.arc > maxArcRadians {
			return nil, loaderr.Errorf(loaderr.Join(at, "arc"), "set arc in (0, 2π] radians, or 0 for a full circle", "particles: shape arc %g must be in (0, 2π]", s.arc)
		}
		v := s.arc
		d.Arc = &v
	}

	if s.EmitFrom != EmitFromDefault {
		if s.kind != shapeRect {
			return nil, loaderr.Errorf(loaderr.Join(at, "emitFrom"), "emitFrom applies only to rect shapes in 2D", "particles: a %s shape takes no emitFrom", s.Kind())
		}
		if s.EmitFrom != EmitFromVolume && s.EmitFrom != EmitFromOutline {
			return nil, loaderr.Errorf(loaderr.Join(at, "emitFrom"), "set emitFrom to volume or outline on a 2D rect shape", "particles: unsupported 2D rect emitFrom mode %q", s.EmitFrom.String())
		}
		d.EmitFrom = s.EmitFrom.String()
	}

	switch s.kind {
	case shapeCircle:
		d.Kind = "circle"
		d.Radius = s.radius
		d.InnerRadius = s.innerRadius
	case shapeRing:
		d.Kind = "ring"
		d.Radius = s.radius
		d.InnerRadius = s.innerRadius
	case shapeRect:
		d.Kind = "rect"
		d.Width = s.width
		d.Height = s.height
	case shapeLine:
		d.Kind = "line"
		d.Length = s.length
	case shapePoints:
		d.Kind = "points"
		if s.points == nil || len(s.points.points) == 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "points"), "provide at least one point for a points shape", "particles: points shape requires at least one point")
		}
		if len(s.points.points) > maxShapePoints {
			return nil, loaderr.Errorf(loaderr.Join(at, "points"), fmt.Sprintf("provide at most %d points", maxShapePoints), "particles: points shape exceeds max count %d", maxShapePoints)
		}
		if len(s.points.normals) > 0 && len(s.points.normals) != len(s.points.points) {
			return nil, loaderr.Errorf(loaderr.Join(at, "normals"), "provide one normal per point, or omit normals", "particles: points shape has %d normals for %d points", len(s.points.normals), len(s.points.points))
		}
		d.Points = make([]vec2Doc, len(s.points.points))
		for i, p := range s.points.points {
			if isBadFloat(p.X) || isBadFloat(p.Y) {
				return nil, loaderr.Errorf(loaderr.Join(at, "points", i), "use finite point coordinates", "particles: points shape contains NaN or Inf")
			}
			d.Points[i] = vec2Doc{X: p.X, Y: p.Y}
		}
		if len(s.points.normals) > 0 {
			d.Normals = make([]vec2Doc, len(s.points.normals))
			for i, n := range s.points.normals {
				if isBadFloat(n.X) || isBadFloat(n.Y) {
					return nil, loaderr.Errorf(loaderr.Join(at, "normals", i), "use finite normal coordinates", "particles: points shape normal contains NaN or Inf")
				}
				d.Normals[i] = vec2Doc{X: n.X, Y: n.Y}
			}
		}
	case shapeImage:
		d.Kind = "image"
		if s.image == nil || !validRelativeAssetPath(s.image.path) {
			return nil, loaderr.Errorf(loaderr.Join(at, "path"), "write a slash-separated relative image path without . or .. elements", "particles: image shape requires a valid relative path")
		}
		if isBadFloat(s.image.alphaThreshold) || s.image.alphaThreshold < 0 || s.image.alphaThreshold > 1 {
			return nil, loaderr.Errorf(loaderr.Join(at, "alphaThreshold"), "set alphaThreshold to a finite number in [0, 1]", "particles: image shape alphaThreshold must be in [0, 1]")
		}
		d.Path = s.image.path
		d.AlphaThreshold = s.image.alphaThreshold
		d.Outline = s.image.outline
	default:
		d.Kind = "point"
	}
	return d, nil
}

func shapeFromDoc(js *shapeDoc, at string) (Shape, error) {
	if js == nil {
		return Point(), nil
	}
	offset := vec2FromDoc(js.Offset)
	if isBadFloat(offset.X) || isBadFloat(offset.Y) {
		return Shape{}, loaderr.Errorf(loaderr.Join(at, "offset"), "use finite offset coordinates", "particles: shape offset contains NaN or Inf")
	}
	if isBadFloat(js.Rotation) {
		return Shape{}, loaderr.Errorf(loaderr.Join(at, "rotation"), "use a finite rotation in radians", "particles: shape rotation contains NaN or Inf")
	}
	scale := vec2FromDoc(js.Scale)
	if isBadFloat(scale.X) || isBadFloat(scale.Y) {
		return Shape{}, loaderr.Errorf(loaderr.Join(at, "scale"), "use finite scale factors", "particles: shape scale contains NaN or Inf")
	}
	emitFrom, err := parseEmitFrom2D(js.EmitFrom)
	if err != nil {
		return Shape{}, &loaderr.Error{Field: loaderr.Join(at, "emitFrom"), Problem: err.Error(), Expected: `"volume" or "outline"`, Fix: "set emitFrom to volume or outline (on rect shapes only)", Err: err}
	}

	hasPointsFields := len(js.Points) > 0 || len(js.Normals) > 0
	hasImageFields := js.Path != "" || js.AlphaThreshold != 0 || js.Outline

	checkNoEmitFrom := func(kind string) error {
		if emitFrom != EmitFromDefault {
			return loaderr.Errorf(loaderr.Join(at, "emitFrom"), "emitFrom applies only to rect shapes in 2D", "particles: a %s shape takes no emitFrom", kind)
		}
		return nil
	}
	checkNoArc := func(kind string) error {
		if js.Arc != nil {
			return loaderr.Errorf(loaderr.Join(at, "arc"), "arc applies only to circle and ring shapes", "particles: a %s shape takes no arc", kind)
		}
		return nil
	}

	var out Shape
	switch js.Kind {
	case "", "point":
		if js.Radius != 0 || js.InnerRadius != 0 || js.Width != 0 || js.Height != 0 || js.Length != 0 || hasPointsFields || hasImageFields {
			return Shape{}, loaderr.Errorf(at, "use one of point, circle, ring, rect, line, points or image with only the parameters that kind accepts", "particles: a point shape takes no radius, innerRadius, width, height, length, points or image fields")
		}
		if err := checkNoEmitFrom("point"); err != nil {
			return Shape{}, err
		}
		if err := checkNoArc("point"); err != nil {
			return Shape{}, err
		}
		out = Point()

	case "circle", "ring":
		if js.Width != 0 || js.Height != 0 || js.Length != 0 || hasPointsFields || hasImageFields {
			return Shape{}, loaderr.Errorf(at, "use radius (and optional innerRadius and arc) for circle and ring shapes", "particles: a %s shape takes radius (and optional innerRadius), not width, height, length, points or image fields", js.Kind)
		}
		if err := checkNoEmitFrom(js.Kind); err != nil {
			return Shape{}, err
		}
		var arc float32
		if js.Arc != nil {
			arc = *js.Arc
			if isBadFloat(arc) || arc <= 0 || arc > maxArcRadians {
				return Shape{}, loaderr.Errorf(loaderr.Join(at, "arc"), "set arc in (0, 2π] radians, or remove it for a full circle", "particles: shape arc %g must be in (0, 2π]", arc)
			}
		}
		if js.Kind == "circle" {
			out = Shape{kind: shapeCircle, radius: js.Radius, innerRadius: js.InnerRadius, arc: arc}
		} else {
			out = Shape{kind: shapeRing, radius: js.Radius, innerRadius: js.InnerRadius, arc: arc}
		}

	case "rect":
		if js.Radius != 0 || js.InnerRadius != 0 || js.Length != 0 || hasPointsFields || hasImageFields {
			return Shape{}, loaderr.Errorf(at, "use width and height (and optional emitFrom) for a rect shape", "particles: a rect shape takes width and height, not radius, innerRadius, length, points or image fields")
		}
		if err := checkNoArc("rect"); err != nil {
			return Shape{}, err
		}
		out = Rect(js.Width, js.Height)
		out.EmitFrom = emitFrom

	case "line":
		if js.Radius != 0 || js.InnerRadius != 0 || js.Width != 0 || js.Height != 0 || hasPointsFields || hasImageFields {
			return Shape{}, loaderr.Errorf(at, "use length for a line shape", "particles: a line shape takes length, not radius, innerRadius, width, height, points or image fields")
		}
		if err := checkNoEmitFrom("line"); err != nil {
			return Shape{}, err
		}
		if err := checkNoArc("line"); err != nil {
			return Shape{}, err
		}
		out = Line(js.Length)

	case "points":
		if js.Radius != 0 || js.InnerRadius != 0 || js.Width != 0 || js.Height != 0 || js.Length != 0 || hasImageFields {
			return Shape{}, loaderr.Errorf(at, "use points (and optional normals) for a points shape", "particles: a points shape takes only points and optional normals")
		}
		if err := checkNoEmitFrom("points"); err != nil {
			return Shape{}, err
		}
		if err := checkNoArc("points"); err != nil {
			return Shape{}, err
		}
		if len(js.Points) == 0 {
			return Shape{}, loaderr.Errorf(loaderr.Join(at, "points"), "provide at least one point for a points shape", "particles: points shape requires at least one point")
		}
		if len(js.Points) > maxShapePoints {
			return Shape{}, loaderr.Errorf(loaderr.Join(at, "points"), fmt.Sprintf("provide at most %d points", maxShapePoints), "particles: points shape exceeds max count %d", maxShapePoints)
		}
		if len(js.Normals) > 0 && len(js.Normals) != len(js.Points) {
			return Shape{}, loaderr.Errorf(loaderr.Join(at, "normals"), "provide one normal per point, or omit normals", "particles: points shape has %d normals for %d points", len(js.Normals), len(js.Points))
		}
		pts := make([]math2d.Vec2, len(js.Points))
		for i, p := range js.Points {
			if isBadFloat(p.X) || isBadFloat(p.Y) {
				return Shape{}, loaderr.Errorf(loaderr.Join(at, "points", i), "use finite point coordinates", "particles: points shape contains NaN or Inf")
			}
			pts[i] = math2d.Vec2{X: normalizeZero32(p.X), Y: normalizeZero32(p.Y)}
		}
		if len(js.Normals) > 0 {
			norms := make([]math2d.Vec2, len(js.Normals))
			for i, n := range js.Normals {
				if isBadFloat(n.X) || isBadFloat(n.Y) {
					return Shape{}, loaderr.Errorf(loaderr.Join(at, "normals", i), "use finite normal coordinates", "particles: points shape normal contains NaN or Inf")
				}
				norms[i] = math2d.Vec2{X: normalizeZero32(n.X), Y: normalizeZero32(n.Y)}
			}
			out = PointsWithNormals(pts, norms)
		} else {
			out = Points(pts)
		}

	case "image":
		if js.Radius != 0 || js.InnerRadius != 0 || js.Width != 0 || js.Height != 0 || js.Length != 0 || hasPointsFields {
			return Shape{}, loaderr.Errorf(at, "use path (and optional alphaThreshold and outline) for an image shape", "particles: an image shape takes only path, alphaThreshold and outline")
		}
		if err := checkNoEmitFrom("image"); err != nil {
			return Shape{}, err
		}
		if err := checkNoArc("image"); err != nil {
			return Shape{}, err
		}
		if !validRelativeAssetPath(js.Path) {
			return Shape{}, loaderr.Errorf(loaderr.Join(at, "path"), "write a slash-separated relative image path without . or .. elements", "particles: invalid image shape path %q", js.Path)
		}
		if isBadFloat(js.AlphaThreshold) || js.AlphaThreshold < 0 || js.AlphaThreshold > 1 {
			return Shape{}, loaderr.Errorf(loaderr.Join(at, "alphaThreshold"), "set alphaThreshold to a finite number in [0, 1]", "particles: image shape alphaThreshold %g must be in [0, 1]", js.AlphaThreshold)
		}
		out = ImageShape(js.Path, normalizeZero32(js.AlphaThreshold), js.Outline, nil)

	default:
		return Shape{}, loaderr.Errorf(at, "use one of point, circle, ring, rect, line, points or image", "particles: unknown shape kind %q", js.Kind)
	}

	out.Offset = math2d.Vec2{X: normalizeZero32(offset.X), Y: normalizeZero32(offset.Y)}
	out.Rotation = normalizeZero32(js.Rotation)
	out.Scale = math2d.Vec2{X: normalizeZero32(scale.X), Y: normalizeZero32(scale.Y)}
	return out, nil
}

func normalizeZero32(v float32) float32 {
	if v == 0 {
		return 0
	}
	return v
}

func parseSimulationSpace(s string) (SimulationSpace, error) {
	switch s {
	case "", "world":
		return SpaceWorld, nil
	case "local":
		return SpaceLocal, nil
	default:
		return SpaceWorld, fmt.Errorf("particles: unknown simulation space %q", s)
	}
}

func parseCollisionMode(s string) (CollisionMode, error) {
	switch s {
	case "", "none":
		return CollideNone, nil
	case "stop":
		return CollideStop, nil
	case "bounce":
		return CollideBounce, nil
	case "kill":
		return CollideKill, nil
	case "stick":
		return CollideStick, nil
	default:
		return CollideNone, fmt.Errorf("particles: unknown collision mode %q", s)
	}
}

func hasSerializableCollider2D(c Collider) bool {
	if c == nil {
		return false
	}
	switch v := c.(type) {
	case *PlaneCollider:
		return v != nil
	case *RectCollider:
		return v != nil
	case *CircleCollider:
		return v != nil
	case MultiCollider:
		for _, sub := range v {
			if hasSerializableCollider2D(sub) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

func colliders2DToDoc(c Collider, at string) ([]collider2DDoc, error) {
	if c == nil {
		return nil, nil
	}
	var out []collider2DDoc
	var appendOne func(col Collider) error
	appendOne = func(col Collider) error {
		if col == nil {
			return nil
		}
		switch v := col.(type) {
		case MultiCollider:
			for _, sub := range v {
				if err := appendOne(sub); err != nil {
					return err
				}
			}
		case *PlaneCollider:
			if v == nil {
				return nil
			}
			colAt := loaderr.Join(at, len(out))
			if isBadFloat(v.X) || isBadFloat(v.Y) {
				return loaderr.Errorf(loaderr.Join(colAt, "point"), "use finite [x, y] coordinates for a plane collider", "particles: plane collider point contains NaN or Inf")
			}
			if isBadFloat(v.NX) || isBadFloat(v.NY) {
				return loaderr.Errorf(loaderr.Join(colAt, "normal"), "use finite [nx, ny] normal components for a plane collider", "particles: plane collider normal contains NaN or Inf")
			}
			if v.NX*v.NX+v.NY*v.NY <= 1e-12 {
				return loaderr.Errorf(loaderr.Join(colAt, "normal"), "set a non-zero outward normal such as [0, -1]", "particles: plane collider normal must be non-zero")
			}
			n := []float32{v.NX, v.NY}
			d := collider2DDoc{
				Kind:   "plane",
				Normal: &n,
			}
			if v.X != 0 || v.Y != 0 {
				p := []float32{v.X, v.Y}
				d.Point = &p
			}
			out = append(out, d)
		case *RectCollider:
			if v == nil {
				return nil
			}
			colAt := loaderr.Join(at, len(out))
			if isBadFloat(v.X) || isBadFloat(v.Y) || isBadFloat(v.W) || isBadFloat(v.H) {
				return loaderr.Errorf(colAt, "use finite numbers in rect collider", "particles: rect collider contains NaN or Inf")
			}
			if !(v.W > 0) {
				return loaderr.Errorf(loaderr.Join(colAt, "width"), "set width to a finite number > 0", "particles: rect collider width must be positive")
			}
			if !(v.H > 0) {
				return loaderr.Errorf(loaderr.Join(colAt, "height"), "set height to a finite number > 0", "particles: rect collider height must be positive")
			}
			out = append(out, collider2DDoc{
				Kind:   "rect",
				X:      v.X,
				Y:      v.Y,
				Width:  v.W,
				Height: v.H,
			})
		case *CircleCollider:
			if v == nil {
				return nil
			}
			colAt := loaderr.Join(at, len(out))
			if isBadFloat(v.X) || isBadFloat(v.Y) || isBadFloat(v.Radius) {
				return loaderr.Errorf(colAt, "use finite numbers in circle collider", "particles: circle collider contains NaN or Inf")
			}
			if !(v.Radius > 0) {
				return loaderr.Errorf(loaderr.Join(colAt, "radius"), "set radius to a finite number > 0", "particles: circle collider radius must be positive")
			}
			out = append(out, collider2DDoc{
				Kind:   "circle",
				X:      v.X,
				Y:      v.Y,
				Radius: v.Radius,
			})
		}
		return nil
	}
	if err := appendOne(c); err != nil {
		return nil, err
	}
	return out, nil
}

func colliders2DFromDoc(docs []collider2DDoc, at string) (Collider, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	out := make(MultiCollider, 0, len(docs))
	for i := range docs {
		d := &docs[i]
		colAt := loaderr.Join(at, i)
		switch d.Kind {
		case "plane":
			if d.X != 0 || d.Y != 0 || d.Width != 0 || d.Height != 0 || d.Radius != 0 {
				return nil, loaderr.Errorf(colAt, "a plane collider accepts only point and normal", "particles: plane collider does not accept x, y, width, height or radius")
			}
			var px, py float32
			if d.Point != nil {
				if len(*d.Point) != 2 {
					return nil, loaderr.Errorf(loaderr.Join(colAt, "point"), "write point as [x, y]", "particles: plane collider point must have 2 numbers")
				}
				px, py = (*d.Point)[0], (*d.Point)[1]
				if isBadFloat(px) || isBadFloat(py) {
					return nil, loaderr.Errorf(loaderr.Join(colAt, "point"), "use finite [x, y] coordinates for a plane collider", "particles: plane collider point contains NaN or Inf")
				}
			}
			if d.Normal == nil || len(*d.Normal) != 2 {
				return nil, loaderr.Errorf(loaderr.Join(colAt, "normal"), "write a non-zero outward normal as [nx, ny]", "particles: plane collider requires normal [nx, ny]")
			}
			nx, ny := (*d.Normal)[0], (*d.Normal)[1]
			if isBadFloat(nx) || isBadFloat(ny) {
				return nil, loaderr.Errorf(loaderr.Join(colAt, "normal"), "use finite [nx, ny] normal components for a plane collider", "particles: plane collider normal contains NaN or Inf")
			}
			if nx*nx+ny*ny <= 1e-12 {
				return nil, loaderr.Errorf(loaderr.Join(colAt, "normal"), "set a non-zero outward normal such as [0, -1]", "particles: plane collider normal must be non-zero")
			}
			out = append(out, &PlaneCollider{X: px, Y: py, NX: nx, NY: ny})
		case "rect":
			if d.Point != nil || d.Normal != nil || d.Radius != 0 {
				return nil, loaderr.Errorf(colAt, "a rect collider accepts only x, y, width and height", "particles: rect collider does not accept point, normal or radius")
			}
			if isBadFloat(d.X) || isBadFloat(d.Y) || isBadFloat(d.Width) || isBadFloat(d.Height) {
				return nil, loaderr.Errorf(colAt, "use finite numbers in rect collider", "particles: rect collider contains NaN or Inf")
			}
			if !(d.Width > 0) {
				return nil, loaderr.Errorf(loaderr.Join(colAt, "width"), "set width to a finite number > 0", "particles: rect collider width must be positive")
			}
			if !(d.Height > 0) {
				return nil, loaderr.Errorf(loaderr.Join(colAt, "height"), "set height to a finite number > 0", "particles: rect collider height must be positive")
			}
			out = append(out, &RectCollider{X: d.X, Y: d.Y, W: d.Width, H: d.Height})
		case "circle":
			if d.Point != nil || d.Normal != nil || d.Width != 0 || d.Height != 0 {
				return nil, loaderr.Errorf(colAt, "a circle collider accepts only x, y and radius", "particles: circle collider does not accept point, normal, width or height")
			}
			if isBadFloat(d.X) || isBadFloat(d.Y) || isBadFloat(d.Radius) {
				return nil, loaderr.Errorf(colAt, "use finite numbers in circle collider", "particles: circle collider contains NaN or Inf")
			}
			if !(d.Radius > 0) {
				return nil, loaderr.Errorf(loaderr.Join(colAt, "radius"), "set radius to a finite number > 0", "particles: circle collider radius must be positive")
			}
			out = append(out, &CircleCollider{X: d.X, Y: d.Y, Radius: d.Radius})
		default:
			return nil, &loaderr.Error{
				Field:    loaderr.Join(colAt, "kind"),
				Problem:  fmt.Sprintf("particles: unknown 2D collider kind %q", d.Kind),
				Expected: `"plane", "rect" or "circle"`,
				Fix:      "set collider kind to plane, rect or circle",
			}
		}
	}
	return out, nil
}

func parseSubEmitterTrigger(s string) (SubEmitterTrigger, error) {
	switch s {
	case "", "birth":
		return TriggerOnBirth, nil
	case "death":
		return TriggerOnDeath, nil
	case "collision":
		return TriggerOnCollision, nil
	default:
		return TriggerOnBirth, fmt.Errorf("particles: unknown sub-emitter trigger %q", s)
	}
}

func burstsToDoc(bursts []Burst, at string) ([]burstDoc, error) {
	if len(bursts) == 0 {
		return nil, nil
	}
	out := make([]burstDoc, len(bursts))
	for i, b := range bursts {
		if b.Time < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "time"), "use a non-negative duration such as \"0s\" or \"250ms\"", "particles: burst time %v must be non-negative", b.Time)
		}
		if b.Count < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "count"), "use a non-negative whole number", "particles: burst count %d must be non-negative", b.Count)
		}
		if b.Count > MaxParticlesLimit {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "count"), fmt.Sprintf("set count to at most %d", MaxParticlesLimit), "particles: burst count %d exceeds limit %d", b.Count, MaxParticlesLimit)
		}
		if b.CountMax < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "countMax"), "use a non-negative whole number >= count", "particles: burst countMax %d must be non-negative", b.CountMax)
		}
		if b.CountMax > MaxParticlesLimit {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "countMax"), fmt.Sprintf("set countMax to at most %d", MaxParticlesLimit), "particles: burst countMax %d exceeds limit %d", b.CountMax, MaxParticlesLimit)
		}
		if b.CountMax > 0 && b.CountMax < b.Count {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "countMax"), "set countMax >= count or 0 for a fixed count", "particles: burst countMax %d must not be less than count %d", b.CountMax, b.Count)
		}
		if b.Interval < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "interval"), "use a non-negative duration such as \"500ms\"", "particles: burst interval %v must be non-negative", b.Interval)
		}
		if isBadFloat(b.Probability) || b.Probability < 0 || b.Probability > 1 {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "probability"), "set probability to a finite number in [0, 1]", "particles: burst probability %g must be in [0, 1]", b.Probability)
		}
		out[i] = burstDoc{
			Time:        docDuration(b.Time),
			Count:       docInt(b.Count),
			CountMax:    docInt(b.CountMax),
			Cycles:      docInt(b.Cycles),
			Interval:    docDuration(b.Interval),
			Probability: b.Probability,
		}
	}
	return out, nil
}

func burstsFromDoc(docs []burstDoc, at string) ([]Burst, error) {
	if len(docs) == 0 {
		return nil, nil
	}
	out := make([]Burst, len(docs))
	for i, b := range docs {
		if time.Duration(b.Time) < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "time"), "use a non-negative duration such as \"0s\" or \"250ms\"", "particles: burst time %v must be non-negative", time.Duration(b.Time))
		}
		if int64(b.Count) < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "count"), "use a non-negative whole number", "particles: burst count %d must be non-negative", int64(b.Count))
		}
		if int64(b.Count) > MaxParticlesLimit {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "count"), fmt.Sprintf("set count to at most %d", MaxParticlesLimit), "particles: burst count %d exceeds limit %d", int64(b.Count), MaxParticlesLimit)
		}
		if int64(b.CountMax) < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "countMax"), "use a non-negative whole number >= count", "particles: burst countMax %d must be non-negative", int64(b.CountMax))
		}
		if int64(b.CountMax) > MaxParticlesLimit {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "countMax"), fmt.Sprintf("set countMax to at most %d", MaxParticlesLimit), "particles: burst countMax %d exceeds limit %d", int64(b.CountMax), MaxParticlesLimit)
		}
		if int64(b.CountMax) > 0 && int64(b.CountMax) < int64(b.Count) {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "countMax"), "set countMax >= count or 0 for a fixed count", "particles: burst countMax %d must not be less than count %d", int64(b.CountMax), int64(b.Count))
		}
		if time.Duration(b.Interval) < 0 {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "interval"), "use a non-negative duration such as \"500ms\"", "particles: burst interval %v must be non-negative", time.Duration(b.Interval))
		}
		if isBadFloat(b.Probability) || b.Probability < 0 || b.Probability > 1 {
			return nil, loaderr.Errorf(loaderr.Join(at, "bursts", i, "probability"), "set probability to a finite number in [0, 1]", "particles: burst probability %g must be in [0, 1]", b.Probability)
		}
		out[i] = Burst{
			Time:        time.Duration(b.Time),
			Count:       int(b.Count),
			CountMax:    int(b.CountMax),
			Cycles:      int(b.Cycles),
			Interval:    time.Duration(b.Interval),
			Probability: b.Probability,
		}
	}
	return out, nil
}

func floatCurveToDoc(c FloatCurve, at string) ([]floatStopDoc, error) {
	if len(c) == 0 {
		return nil, nil
	}
	out := make([]floatStopDoc, len(c))
	for i, s := range c {
		easeName, err := curveEaseDocName(s.Ease)
		if err != nil {
			return nil, &loaderr.Error{Field: loaderr.Join(at, i, "ease"), Problem: err.Error(), Expected: `"linear", "step", "smooth", "easeIn" or "easeOut"`, Fix: "set ease to linear, step, smooth, easeIn or easeOut", Err: err}
		}
		out[i] = floatStopDoc{T: s.T, Value: s.Value, Ease: easeName}
	}
	return out, nil
}

func floatCurveFromDoc(stops []floatStopDoc, at string) (FloatCurve, error) {
	if len(stops) == 0 {
		return nil, nil
	}
	out := make(FloatCurve, len(stops))
	for i, s := range stops {
		ease, err := parseCurveEase(s.Ease)
		if err != nil {
			return nil, &loaderr.Error{Field: loaderr.Join(at, i, "ease"), Problem: err.Error(), Expected: `"linear", "step", "smooth", "easeIn" or "easeOut"`, Fix: "set ease to linear, step, smooth, easeIn or easeOut, or remove it for linear", Err: err}
		}
		out[i] = FloatStop{T: s.T, Value: s.Value, Ease: ease}
	}
	return out, nil
}

func colorCurveToDoc(c ColorCurve, at string) ([]colorStopDoc, error) {
	if len(c) == 0 {
		return nil, nil
	}
	out := make([]colorStopDoc, len(c))
	for i, s := range c {
		easeName, err := curveEaseDocName(s.Ease)
		if err != nil {
			return nil, &loaderr.Error{Field: loaderr.Join(at, i, "ease"), Problem: err.Error(), Expected: `"linear", "step", "smooth", "easeIn" or "easeOut"`, Fix: "set ease to linear, step, smooth, easeIn or easeOut", Err: err}
		}
		out[i] = colorStopDoc{T: s.T, Color: docColor(s.Color), Ease: easeName}
	}
	return out, nil
}

func colorCurveFromDoc(stops []colorStopDoc, at string) (ColorCurve, error) {
	if len(stops) == 0 {
		return nil, nil
	}
	out := make(ColorCurve, len(stops))
	for i, s := range stops {
		ease, err := parseCurveEase(s.Ease)
		if err != nil {
			return nil, &loaderr.Error{Field: loaderr.Join(at, i, "ease"), Problem: err.Error(), Expected: `"linear", "step", "smooth", "easeIn" or "easeOut"`, Fix: "set ease to linear, step, smooth, easeIn or easeOut, or remove it for linear", Err: err}
		}
		out[i] = ColorStop{T: s.T, Color: core.Color(s.Color), Ease: ease}
	}
	return out, nil
}

// ReloadConfig applies cfg to a running Emitter without resetting live particles, PRNG state, attachment callbacks, or runtime colliders.
func (e *Emitter) ReloadConfig(cfg Config) {
	cloned := cfg.clone()

	if e.attachFn == nil && e.attachTransformFn == nil {
		e.X = cloned.X
		e.Y = cloned.Y
	}
	if e.attachTransformFn == nil {
		e.Rotation = cloned.Rotation
	}
	e.Space = cloned.Space
	e.Shape = cloned.Shape
	e.Rate = cloned.Rate
	e.RateCurve = cloned.RateCurve
	e.RateCurveDuration = cloned.RateCurveDuration
	e.Bursts = cloned.Bursts
	e.Prewarm = cloned.Prewarm
	if len(e.burstFired) > len(e.Bursts) {
		clear(e.burstFired[len(e.Bursts):])
		e.burstFired = e.burstFired[:len(e.Bursts)]
	}
	e.MaxParticles = cloned.MaxParticles
	e.Overflow = cloned.Overflow
	e.LifetimeMin = cloned.LifetimeMin
	e.LifetimeMax = cloned.LifetimeMax
	e.SpeedMin = cloned.SpeedMin
	e.SpeedMax = cloned.SpeedMax
	e.AngleMin = cloned.AngleMin
	e.AngleMax = cloned.AngleMax
	e.AngleMode = cloned.AngleMode
	e.GravityX = cloned.GravityX
	e.GravityY = cloned.GravityY
	e.GravityScale = cloned.GravityScale
	e.DampingMin = cloned.DampingMin
	e.DampingMax = cloned.DampingMax
	e.DampingCurve = cloned.DampingCurve
	e.RadialAccelMin = cloned.RadialAccelMin
	e.RadialAccelMax = cloned.RadialAccelMax
	e.RadialAccelCurve = cloned.RadialAccelCurve
	e.TangentialAccelMin = cloned.TangentialAccelMin
	e.TangentialAccelMax = cloned.TangentialAccelMax
	e.TangentialAccelCurve = cloned.TangentialAccelCurve
	e.OrbitVelocityMin = cloned.OrbitVelocityMin
	e.OrbitVelocityMax = cloned.OrbitVelocityMax
	e.OrbitVelocityCurve = cloned.OrbitVelocityCurve
	e.VelocityOverLifetime = cloned.VelocityOverLifetime
	e.SpeedCurve = cloned.SpeedCurve
	e.LimitVelocity = cloned.LimitVelocity
	e.DragQuadratic = cloned.DragQuadratic
	e.DragMultipliedBySize = cloned.DragMultipliedBySize
	e.ScaleMin = cloned.ScaleMin
	e.ScaleMax = cloned.ScaleMax
	e.InitialRotationMin = cloned.InitialRotationMin
	e.InitialRotationMax = cloned.InitialRotationMax
	e.RotationSpeedMin = cloned.RotationSpeedMin
	e.RotationSpeedMax = cloned.RotationSpeedMax
	e.SizeCurve = cloned.SizeCurve
	e.SizeCurveMax = cloned.SizeCurveMax
	e.AlphaCurve = cloned.AlphaCurve
	e.AlphaCurveMax = cloned.AlphaCurveMax
	e.RotationCurve = cloned.RotationCurve
	e.RotationCurveMax = cloned.RotationCurveMax
	e.ColorCurve = cloned.ColorCurve
	e.StartColor = cloned.StartColor
	e.Seed = cloned.Seed
	e.Z = cloned.Z
	e.DrawOrder = cloned.DrawOrder
	e.Blend = cloned.Blend
	e.AlignToVelocity = cloned.AlignToVelocity
	e.VelocityStretch = cloned.VelocityStretch
	e.StretchMin = cloned.StretchMin
	e.StretchMax = cloned.StretchMax
	e.Flipbook = cloned.Flipbook
	e.Attractors = cloned.Attractors
	e.Turbulence = cloned.Turbulence

	if e.Atlas != nil && len(cloned.FrameNames) > 0 {
		if resolved := resolveAtlasFrames(e.Atlas, cloned.FrameNames); len(resolved) > 0 {
			e.Frames = resolved
		}
	}
	if e.Atlas != nil && len(cloned.Flipbook.FrameNames) > 0 {
		if resolved := resolveAtlasFrames(e.Atlas, cloned.Flipbook.FrameNames); len(resolved) > 0 {
			e.Flipbook.Frames = resolved
		}
	}

	// Replace file-authored colliders when cfg defines them; when cfg defines none,
	// preserve a runtime-set Collider while clearing a collider that came from an earlier config.
	prevCollider := e.Collision.Collider
	wasLoaded := sameColliderRef(prevCollider, e.loadedCollider)
	e.Collision = cloned.Collision
	if e.Collision.Collider != nil {
		e.loadedCollider = e.Collision.Collider
	} else if !wasLoaded && prevCollider != nil {
		e.Collision.Collider = prevCollider
		e.loadedCollider = nil
	} else {
		e.loadedCollider = nil
	}

	if cloned.Trail != nil {
		e.AttachTrail(*cloned.Trail)
	} else if e.Trail != nil {
		e.DetachTrail()
	}

	e.SubEmitters = cloned.SubEmitters
	if len(e.children) > len(e.SubEmitters) {
		clear(e.children[len(e.SubEmitters):])
		e.children = e.children[:len(e.SubEmitters)]
	}
	for i := range e.children {
		if e.children[i] != nil && i < len(e.SubEmitters) {
			e.children[i].ReloadConfig(e.childConfig(i, e.SubEmitters[i].Config))
			if e.Atlas != nil && (len(e.SubEmitters[i].Config.FrameNames) > 0 || len(e.SubEmitters[i].Config.Flipbook.FrameNames) > 0) {
				e.bindChildAtlas(e.children[i], e.SubEmitters[i].Config.FrameNames, e.SubEmitters[i].Config.Flipbook.FrameNames)
			}
		}
	}

	// Re-evaluate curves on live particles so visual updates appear immediately.
	for i := range e.particles {
		e.evalCurves(&e.particles[i])
	}
}

// HotConfig holds a live, versioned emitter Config and pushes hot-reloaded definitions to bound Emitters.
// It is composable with file-watching hot-reload hooks via ReloadHook.
type HotConfig struct {
	mu       sync.Mutex
	path     string
	cfg      Config
	version  uint64
	emitters []*Emitter
	onReload func(Config)
	pending  *Config
}

// NewHotConfig creates a HotConfig initialized with initial.
func NewHotConfig(initial Config) *HotConfig {
	return &HotConfig{
		cfg:     initial.clone(),
		version: 1,
	}
}

// LoadHotConfigFile loads a versioned YAML emitter definition from path and returns a HotConfig bound to that file path.
func LoadHotConfigFile(path string) (*HotConfig, error) {
	cfg, err := LoadConfigFile(path)
	if err != nil {
		return nil, err
	}
	return &HotConfig{
		path:    path,
		cfg:     cfg,
		version: 1,
	}, nil
}

// Bind registers e to receive config updates whenever Apply, ReloadBytes, ReloadFile, or Flush runs,
// and immediately applies the current config to e.
func (h *HotConfig) Bind(e *Emitter) {
	if e == nil {
		return
	}
	h.mu.Lock()
	for _, existing := range h.emitters {
		if existing == e {
			h.mu.Unlock()
			return
		}
	}
	h.emitters = append(h.emitters, e)
	cfg := h.cfg.clone()
	h.mu.Unlock()
	e.ReloadConfig(cfg)
}

// Unbind removes e from receiving further hot-reload updates.
func (h *HotConfig) Unbind(e *Emitter) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, existing := range h.emitters {
		if existing == e {
			copy(h.emitters[i:], h.emitters[i+1:])
			h.emitters[len(h.emitters)-1] = nil
			h.emitters = h.emitters[:len(h.emitters)-1]
			return
		}
	}
}

// OnReload sets an optional callback invoked after a config reload succeeds.
func (h *HotConfig) OnReload(fn func(Config)) {
	h.mu.Lock()
	h.onReload = fn
	h.mu.Unlock()
}

// Config returns a copy of the currently active Config.
func (h *HotConfig) Config() Config {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg.clone()
}

// Version returns the monotonic reload counter (starts at 1 and increments on each successful reload).
func (h *HotConfig) Version() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.version
}

// Apply updates the stored Config and reloads all bound Emitters immediately.
func (h *HotConfig) Apply(cfg Config) {
	cloned := cfg.clone()
	h.mu.Lock()
	h.cfg = cloned
	h.version++
	emitters := append([]*Emitter(nil), h.emitters...)
	cb := h.onReload
	h.mu.Unlock()

	for _, e := range emitters {
		e.ReloadConfig(cloned)
	}
	if cb != nil {
		cb(cloned.clone())
	}
}

// ReloadBytes decodes a versioned YAML emitter definition and, if valid, applies the new Config to all bound Emitters. An invalid definition returns an error and leaves the current Config and Emitters unchanged.
func (h *HotConfig) ReloadBytes(data []byte) error {
	cfg, err := UnmarshalConfigYAML(data)
	if err != nil {
		return err
	}
	h.Apply(cfg)
	return nil
}

// ReloadFile reads a versioned YAML emitter definition from path (or the stored file path if path is empty) and applies it.
func (h *HotConfig) ReloadFile(path string) error {
	h.mu.Lock()
	if path == "" {
		path = h.path
	} else {
		h.path = path
	}
	h.mu.Unlock()
	if path == "" {
		return errors.New("particles: no config file path configured")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return loaderr.Locate(err, path, nil, fixReadConfig)
	}
	return loaderr.WithFile(h.ReloadBytes(data), path)
}

// ReloadHook returns a file-change callback suitable for plugging into hot-reload watchers (such as tooling/hotreload).
func (h *HotConfig) ReloadHook() func(path string) error {
	return func(path string) error {
		return h.ReloadFile(path)
	}
}

// StageBytes decodes a versioned YAML emitter definition from a background watcher thread without touching Emitters yet. Call Flush from the game loop thread to apply the staged config safely.
func (h *HotConfig) StageBytes(data []byte) error {
	cfg, err := UnmarshalConfigYAML(data)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.pending = &cfg
	h.mu.Unlock()
	return nil
}

// Flush applies any config staged via StageBytes to all bound Emitters and reports whether a reload occurred.
func (h *HotConfig) Flush() bool {
	h.mu.Lock()
	p := h.pending
	h.pending = nil
	h.mu.Unlock()
	if p == nil {
		return false
	}
	h.Apply(*p)
	return true
}

// --- Direct canonical YAML fast-path encoder and decoder ---

func isSafePlainParticleStr(s string) bool {
	if len(s) == 0 {
		return false
	}
	// Reject strings that YAML 1.1/1.2 would quote or parse as bool/null/number/comment/collection.
	c0 := s[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z') || c0 == '_') {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' || c == '/' || (c == ':' && i+1 < len(s))) {
			return false
		}
	}
	switch s {
	case "y", "Y", "n", "N",
		"yes", "Yes", "YES", "no", "No", "NO",
		"true", "True", "TRUE", "false", "False", "FALSE",
		"on", "On", "ON", "off", "Off", "OFF",
		"null", "Null", "NULL":
		return false
	}
	return true
}

func isSafePlainDurationStr(s string) bool {
	if len(s) == 0 {
		return false
	}
	c0 := s[0]
	if !(c0 >= '0' && c0 <= '9') {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || c == '.' || c == 'n' || c == 'u' || c == 'm' || c == 's' || c == 'h') {
			return false
		}
	}
	return true
}

func appendYAMLIndent(dst []byte, n int) []byte {
	const spaces = "                                                                "
	for n > len(spaces) {
		dst = append(dst, spaces...)
		n -= len(spaces)
	}
	return append(dst, spaces[:n]...)
}

func appendYAMLFloat32(dst []byte, v float32) []byte {
	if v == 0 {
		return append(dst, '0')
	}
	return strconv.AppendFloat(dst, float64(v), 'g', -1, 32)
}

func appendYAMLColor(dst []byte, c core.Color) []byte {
	var buf [11]byte
	buf[0] = '"'
	buf[1] = '#'
	v := uint32(c)
	const digits = "0123456789abcdef"
	for i := range 8 {
		buf[2+i] = digits[(v>>uint((7-i)*4))&0xf]
	}
	buf[10] = '"'
	return append(dst, buf[:]...)
}

func appendYAMLFloatCurve(dst []byte, indent int, key string, curve FloatCurve) []byte {
	if len(curve) == 0 {
		return dst
	}
	dst = appendYAMLIndent(dst, indent)
	dst = append(dst, key...)
	dst = append(dst, ":\n"...)
	for _, s := range curve {
		dst = appendYAMLIndent(dst, indent+2)
		dst = append(dst, "- t: "...)
		dst = appendYAMLFloat32(dst, s.T)
		dst = append(dst, '\n')
		dst = appendYAMLIndent(dst, indent+4)
		dst = append(dst, "value: "...)
		dst = appendYAMLFloat32(dst, s.Value)
		dst = append(dst, '\n')
	}
	return dst
}

func appendYAMLColorCurve(dst []byte, indent int, key string, curve ColorCurve) []byte {
	if len(curve) == 0 {
		return dst
	}
	dst = appendYAMLIndent(dst, indent)
	dst = append(dst, key...)
	dst = append(dst, ":\n"...)
	for _, s := range curve {
		dst = appendYAMLIndent(dst, indent+2)
		dst = append(dst, "- t: "...)
		dst = appendYAMLFloat32(dst, s.T)
		dst = append(dst, '\n')
		dst = appendYAMLIndent(dst, indent+4)
		dst = append(dst, "color: "...)
		dst = appendYAMLColor(dst, s.Color)
		dst = append(dst, '\n')
	}
	return dst
}

func hasBurstControls(bursts []Burst) bool {
	for _, b := range bursts {
		if b.CountMax != 0 || b.Probability != 0 {
			return true
		}
	}
	return false
}

func hasCurveEase(cfg Config) bool {
	for _, curve := range []FloatCurve{cfg.SizeCurve, cfg.AlphaCurve, cfg.RotationCurve} {
		for _, s := range curve {
			if s.Ease != EaseLinear {
				return true
			}
		}
	}
	for _, s := range cfg.ColorCurve {
		if s.Ease != EaseLinear {
			return true
		}
	}
	if cfg.Trail != nil {
		for _, s := range cfg.Trail.WidthCurve {
			if s.Ease != EaseLinear {
				return true
			}
		}
		for _, s := range cfg.Trail.ColorGradient {
			if s.Ease != EaseLinear {
				return true
			}
		}
	}
	return false
}

func tryMarshalConfigYAMLFast(cfg Config) ([]byte, bool, error) {
	buf := make([]byte, 0, 1024)
	var ok bool
	var err error
	buf, ok, err = appendConfigYAML(buf, cfg, true, 0, 0, "")
	if err != nil {
		return nil, false, err
	}
	if !ok {
		return nil, false, nil
	}
	return buf, true, nil
}

func appendConfigYAML(dst []byte, cfg Config, includeVersion bool, depth, indent int, at string) ([]byte, bool, error) {
	if depth > maxSubEmitterDepth {
		return nil, false, fmt.Errorf("particles: sub-emitter nesting exceeds max depth %d", maxSubEmitterDepth)
	}
	if cfg.Blend != core.CompositeSourceOver || cfg.DrawOrder != DrawOrderOldestFirst || cfg.AngleMode != AngleModeFixed || cfg.AlignToVelocity || cfg.VelocityStretch != 0 ||
		cfg.StretchMin != 0 || cfg.StretchMax != 0 ||
		cfg.GravityScale != 0 || len(cfg.DampingCurve) > 0 || len(cfg.RadialAccelCurve) > 0 || len(cfg.TangentialAccelCurve) > 0 ||
		cfg.OrbitVelocityMin != 0 || cfg.OrbitVelocityMax != 0 || len(cfg.OrbitVelocityCurve) > 0 ||
		cfg.VelocityOverLifetime.active() || cfg.VelocityOverLifetime.Space != SpaceWorld || len(cfg.SpeedCurve) > 0 ||
		len(cfg.LimitVelocity.Speed) > 0 || cfg.LimitVelocity.Dampen != 0 || cfg.DragQuadratic != 0 || cfg.DragMultipliedBySize ||
		len(cfg.RateCurve) > 0 || cfg.RateCurveDuration != 0 || cfg.Prewarm != 0 || cfg.Overflow != OverflowDrop ||
		cfg.ScaleMin != 0 || cfg.ScaleMax != 0 ||
		len(cfg.SizeCurveMax) > 0 || len(cfg.AlphaCurveMax) > 0 || len(cfg.RotationCurveMax) > 0 || len(cfg.StartColor) > 0 ||
		cfg.Flipbook.Active() || cfg.Flipbook.Columns != 0 || cfg.Flipbook.Rows != 0 || cfg.Flipbook.FPS != 0 || cfg.Flipbook.Offset != 0 ||
		len(cfg.Attractors) > 0 || cfg.Turbulence != (Turbulence2D{}) ||
		cfg.Shape.kind == shapeLine || cfg.Shape.kind == shapePoints || cfg.Shape.kind == shapeImage ||
		cfg.Shape.innerRadius != 0 || cfg.Shape.EmitFrom != EmitFromDefault || cfg.Shape.arc != 0 || cfg.Shape.hasTransform() ||
		hasBurstControls(cfg.Bursts) || hasCurveEase(cfg) {
		return nil, false, nil
	}
	if err := validateConfigFloats(cfg); err != nil {
		return nil, false, err
	}
	if err := validateConfigFeatures2D(cfg, at); err != nil {
		return nil, false, err
	}
	for i, b := range cfg.Bursts {
		if b.Time < 0 {
			return nil, false, fmt.Errorf("particles: burst[%d] time %v must be non-negative", i, b.Time)
		}
		if b.Count < 0 {
			return nil, false, loaderr.Errorf(loaderr.Join(at, "bursts", i, "count"), "use a non-negative whole number", "particles: burst count %d must be non-negative", b.Count)
		}
		if b.Count > MaxParticlesLimit {
			return nil, false, loaderr.Errorf(loaderr.Join(at, "bursts", i, "count"), fmt.Sprintf("set count to at most %d", MaxParticlesLimit), "particles: burst count %d exceeds limit %d", b.Count, MaxParticlesLimit)
		}
		if b.Interval < 0 {
			return nil, false, fmt.Errorf("particles: burst[%d] interval %v must be non-negative", i, b.Interval)
		}
	}

	if includeVersion {
		dst = appendYAMLIndent(dst, indent)
		dst = append(dst, "version: "...)
		dst = strconv.AppendInt(dst, FormatVersion, 10)
		dst = append(dst, '\n')
	}
	appendF32 := func(key string, v float32) {
		if v == 0 {
			return
		}
		dst = appendYAMLIndent(dst, indent)
		dst = append(dst, key...)
		dst = append(dst, ": "...)
		dst = appendYAMLFloat32(dst, v)
		dst = append(dst, '\n')
	}
	appendF32("x", cfg.X)
	appendF32("y", cfg.Y)
	appendF32("rotation", cfg.Rotation)

	space := cfg.Space.String()
	dst = appendYAMLIndent(dst, indent)
	dst = append(dst, "space: "...)
	dst = append(dst, space...)
	dst = append(dst, '\n')

	// Shape is always written (shapeToDoc always returns non-nil with kind).
	dst = appendYAMLIndent(dst, indent)
	dst = append(dst, "shape:\n"...)
	dst = appendYAMLIndent(dst, indent+2)
	switch cfg.Shape.kind {
	case shapeCircle:
		dst = append(dst, "kind: circle\n"...)
		if cfg.Shape.radius != 0 {
			dst = appendYAMLIndent(dst, indent+2)
			dst = append(dst, "radius: "...)
			dst = appendYAMLFloat32(dst, cfg.Shape.radius)
			dst = append(dst, '\n')
		}
	case shapeRing:
		dst = append(dst, "kind: ring\n"...)
		if cfg.Shape.radius != 0 {
			dst = appendYAMLIndent(dst, indent+2)
			dst = append(dst, "radius: "...)
			dst = appendYAMLFloat32(dst, cfg.Shape.radius)
			dst = append(dst, '\n')
		}
	case shapeRect:
		dst = append(dst, "kind: rect\n"...)
		if cfg.Shape.width != 0 {
			dst = appendYAMLIndent(dst, indent+2)
			dst = append(dst, "width: "...)
			dst = appendYAMLFloat32(dst, cfg.Shape.width)
			dst = append(dst, '\n')
		}
		if cfg.Shape.height != 0 {
			dst = appendYAMLIndent(dst, indent+2)
			dst = append(dst, "height: "...)
			dst = appendYAMLFloat32(dst, cfg.Shape.height)
			dst = append(dst, '\n')
		}
	default:
		dst = append(dst, "kind: point\n"...)
	}

	appendF32("rate", cfg.Rate)

	if len(cfg.Bursts) > 0 {
		dst = appendYAMLIndent(dst, indent)
		dst = append(dst, "bursts:\n"...)
		for _, b := range cfg.Bursts {
			first := true
			itemPrefix := func(key string) {
				if first {
					dst = appendYAMLIndent(dst, indent+2)
					dst = append(dst, "- "...)
					first = false
				} else {
					dst = appendYAMLIndent(dst, indent+4)
				}
				dst = append(dst, key...)
				dst = append(dst, ": "...)
			}
			if b.Time != 0 {
				s := b.Time.String()
				if !isSafePlainDurationStr(s) {
					return nil, false, nil
				}
				itemPrefix("time")
				dst = append(dst, s...)
				dst = append(dst, '\n')
			}
			if b.Count != 0 {
				itemPrefix("count")
				dst = strconv.AppendInt(dst, int64(b.Count), 10)
				dst = append(dst, '\n')
			}
			if b.Cycles != 0 {
				itemPrefix("cycles")
				dst = strconv.AppendInt(dst, int64(b.Cycles), 10)
				dst = append(dst, '\n')
			}
			if b.Interval != 0 {
				s := b.Interval.String()
				if !isSafePlainDurationStr(s) {
					return nil, false, nil
				}
				itemPrefix("interval")
				dst = append(dst, s...)
				dst = append(dst, '\n')
			}
			if first {
				dst = appendYAMLIndent(dst, indent+2)
				dst = append(dst, "- {}\n"...)
			}
		}
	}

	if cfg.MaxParticles != 0 {
		dst = appendYAMLIndent(dst, indent)
		dst = append(dst, "maxParticles: "...)
		dst = strconv.AppendInt(dst, int64(cfg.MaxParticles), 10)
		dst = append(dst, '\n')
	}
	if cfg.LifetimeMin != 0 {
		s := cfg.LifetimeMin.String()
		if !isSafePlainDurationStr(s) {
			return nil, false, nil
		}
		dst = appendYAMLIndent(dst, indent)
		dst = append(dst, "lifetimeMin: "...)
		dst = append(dst, s...)
		dst = append(dst, '\n')
	}
	if cfg.LifetimeMax != 0 {
		s := cfg.LifetimeMax.String()
		if !isSafePlainDurationStr(s) {
			return nil, false, nil
		}
		dst = appendYAMLIndent(dst, indent)
		dst = append(dst, "lifetimeMax: "...)
		dst = append(dst, s...)
		dst = append(dst, '\n')
	}

	appendF32("speedMin", cfg.SpeedMin)
	appendF32("speedMax", cfg.SpeedMax)
	appendF32("angleMin", cfg.AngleMin)
	appendF32("angleMax", cfg.AngleMax)
	appendF32("gravityX", cfg.GravityX)
	appendF32("gravityY", cfg.GravityY)
	appendF32("dampingMin", cfg.DampingMin)
	appendF32("dampingMax", cfg.DampingMax)
	appendF32("radialAccelMin", cfg.RadialAccelMin)
	appendF32("radialAccelMax", cfg.RadialAccelMax)
	appendF32("tangentialAccelMin", cfg.TangentialAccelMin)
	appendF32("tangentialAccelMax", cfg.TangentialAccelMax)
	appendF32("initialRotationMin", cfg.InitialRotationMin)
	appendF32("initialRotationMax", cfg.InitialRotationMax)
	appendF32("rotationSpeedMin", cfg.RotationSpeedMin)
	appendF32("rotationSpeedMax", cfg.RotationSpeedMax)

	dst = appendYAMLFloatCurve(dst, indent, "sizeCurve", cfg.SizeCurve)
	dst = appendYAMLFloatCurve(dst, indent, "alphaCurve", cfg.AlphaCurve)
	dst = appendYAMLFloatCurve(dst, indent, "rotationCurve", cfg.RotationCurve)
	dst = appendYAMLColorCurve(dst, indent, "colorCurve", cfg.ColorCurve)

	if cfg.Seed != 0 {
		dst = appendYAMLIndent(dst, indent)
		dst = append(dst, "seed: "...)
		dst = strconv.AppendUint(dst, cfg.Seed, 10)
		dst = append(dst, '\n')
	}
	if cfg.Z != 0 {
		dst = appendYAMLIndent(dst, indent)
		dst = append(dst, "z: "...)
		dst = strconv.AppendInt(dst, int64(cfg.Z), 10)
		dst = append(dst, '\n')
	}
	if len(cfg.FrameNames) > 0 {
		dst = appendYAMLIndent(dst, indent)
		dst = append(dst, "frameNames:\n"...)
		for _, fn := range cfg.FrameNames {
			if !isSafePlainParticleStr(fn) {
				return nil, false, nil
			}
			dst = appendYAMLIndent(dst, indent+2)
			dst = append(dst, "- "...)
			dst = append(dst, fn...)
			dst = append(dst, '\n')
		}
	}

	col := cfg.Collision
	if col.LifetimeLoss != 0 || col.MinKillSpeed != 0 || hasSerializableCollider2D(col.Collider) {
		return nil, false, nil
	}
	if col.Enabled || col.Mode != CollideNone || col.Bounce != 0 || col.Friction != 0 || col.Radius != 0 {
		dst = appendYAMLIndent(dst, indent)
		dst = append(dst, "collision:\n"...)
		if col.Enabled {
			dst = appendYAMLIndent(dst, indent+2)
			dst = append(dst, "enabled: true\n"...)
		}
		dst = appendYAMLIndent(dst, indent+2)
		dst = append(dst, "mode: "...)
		dst = append(dst, col.Mode.String()...)
		dst = append(dst, '\n')
		if col.Bounce != 0 {
			dst = appendYAMLIndent(dst, indent+2)
			dst = append(dst, "bounce: "...)
			dst = appendYAMLFloat32(dst, col.Bounce)
			dst = append(dst, '\n')
		}
		if col.Friction != 0 {
			dst = appendYAMLIndent(dst, indent+2)
			dst = append(dst, "friction: "...)
			dst = appendYAMLFloat32(dst, col.Friction)
			dst = append(dst, '\n')
		}
		if col.Radius != 0 {
			dst = appendYAMLIndent(dst, indent+2)
			dst = append(dst, "radius: "...)
			dst = appendYAMLFloat32(dst, col.Radius)
			dst = append(dst, '\n')
		}
	}

	if cfg.Trail != nil {
		tr := cfg.Trail
		if tr.Texture.URI != "" && !isSafePlainParticleStr(tr.Texture.URI) {
			return nil, false, nil
		}
		allZero := tr.MaxPoints == 0 && tr.Lifetime == 0 && tr.MinDistance == 0 && tr.Width == 0 &&
			len(tr.WidthCurve) == 0 && len(tr.ColorGradient) == 0 && tr.Color == 0 && tr.Texture.URI == ""
		if allZero {
			dst = appendYAMLIndent(dst, indent)
			dst = append(dst, "trail: {}\n"...)
		} else {
			dst = appendYAMLIndent(dst, indent)
			dst = append(dst, "trail:\n"...)
			if tr.MaxPoints != 0 {
				dst = appendYAMLIndent(dst, indent+2)
				dst = append(dst, "maxPoints: "...)
				dst = strconv.AppendInt(dst, int64(tr.MaxPoints), 10)
				dst = append(dst, '\n')
			}
			if tr.Lifetime != 0 {
				dst = appendYAMLIndent(dst, indent+2)
				dst = append(dst, "lifetime: "...)
				dst = appendYAMLFloat32(dst, tr.Lifetime)
				dst = append(dst, '\n')
			}
			if tr.MinDistance != 0 {
				dst = appendYAMLIndent(dst, indent+2)
				dst = append(dst, "minDistance: "...)
				dst = appendYAMLFloat32(dst, tr.MinDistance)
				dst = append(dst, '\n')
			}
			if tr.Width != 0 {
				dst = appendYAMLIndent(dst, indent+2)
				dst = append(dst, "width: "...)
				dst = appendYAMLFloat32(dst, tr.Width)
				dst = append(dst, '\n')
			}
			dst = appendYAMLFloatCurve(dst, indent+2, "widthCurve", tr.WidthCurve)
			dst = appendYAMLColorCurve(dst, indent+2, "colorGradient", tr.ColorGradient)
			if tr.Color != 0 {
				dst = appendYAMLIndent(dst, indent+2)
				dst = append(dst, "color: "...)
				dst = appendYAMLColor(dst, tr.Color)
				dst = append(dst, '\n')
			}
			if tr.Texture.URI != "" {
				dst = appendYAMLIndent(dst, indent+2)
				dst = append(dst, "textureURI: "...)
				dst = append(dst, tr.Texture.URI...)
				dst = append(dst, '\n')
			}
		}
	}

	if len(cfg.SubEmitters) > 0 {
		dst = appendYAMLIndent(dst, indent)
		dst = append(dst, "subEmitters:\n"...)
		for i, rule := range cfg.SubEmitters {
			dst = appendYAMLIndent(dst, indent+2)
			dst = append(dst, "- trigger: "...)
			dst = append(dst, rule.Trigger.String()...)
			dst = append(dst, '\n')
			if rule.BurstCount != 0 {
				dst = appendYAMLIndent(dst, indent+4)
				dst = append(dst, "burstCount: "...)
				dst = strconv.AppendInt(dst, int64(rule.BurstCount), 10)
				dst = append(dst, '\n')
			}
			if rule.InheritVelocity != 0 {
				dst = appendYAMLIndent(dst, indent+4)
				dst = append(dst, "inheritVelocity: "...)
				dst = appendYAMLFloat32(dst, rule.InheritVelocity)
				dst = append(dst, '\n')
			}
			dst = appendYAMLIndent(dst, indent+4)
			dst = append(dst, "config:\n"...)
			var ok bool
			var err error
			dst, ok, err = appendConfigYAML(dst, rule.Config, false, depth+1, indent+6, loaderr.Join(at, "subEmitters", i, "config"))
			if err != nil {
				return nil, false, err
			}
			if !ok {
				return nil, false, nil
			}
		}
	}
	return dst, true, nil
}

type particleYAMLScanner struct {
	data []byte
	pos  int
}

func (s *particleYAMLScanner) skipIgnorable() bool {
	for s.pos < len(s.data) {
		p := s.pos
		for p < len(s.data) && s.data[p] == ' ' {
			p++
		}
		if p >= len(s.data) {
			s.pos = p
			return true
		}
		if s.data[p] == '\n' {
			s.pos = p + 1
			continue
		}
		if s.data[p] == '\r' {
			if p+1 < len(s.data) && s.data[p+1] == '\n' {
				s.pos = p + 2
				continue
			}
			return false
		}
		if s.data[p] == '#' {
			for p < len(s.data) && s.data[p] != '\n' {
				if s.data[p] == '\r' {
					if p+1 < len(s.data) && s.data[p+1] == '\n' {
						p++
						break
					}
					return false
				}
				if (s.data[p] < 0x20 && s.data[p] != '\t') || s.data[p] >= 0x7f {
					return false
				}
				p++
			}
			if p < len(s.data) {
				p++
			}
			s.pos = p
			continue
		}
		if s.data[p] == '\t' {
			return false
		}
		break
	}
	return true
}

func (s *particleYAMLScanner) peekLine() (indent int, line []byte, nextPos int, ok bool) {
	if !s.skipIgnorable() {
		return 0, nil, 0, false
	}
	if s.pos >= len(s.data) {
		return -1, nil, s.pos, true
	}
	p := s.pos
	for p < len(s.data) && s.data[p] == ' ' {
		p++
	}
	indent = p - s.pos
	start := p
	for p < len(s.data) && s.data[p] != '\n' {
		if s.data[p] == '\r' {
			if p+1 < len(s.data) && s.data[p+1] == '\n' {
				break
			}
			return 0, nil, 0, false
		}
		if s.data[p] < 0x20 || s.data[p] >= 0x7f {
			return 0, nil, 0, false
		}
		p++
	}
	end := p
	if p < len(s.data) && s.data[p] == '\r' {
		p++
	}
	if p < len(s.data) && s.data[p] == '\n' {
		p++
	}
	line = s.data[start:end]
	// Reject document separators, anchors, tags, or trailing inline comments in fast path.
	if len(line) >= 3 && ((line[0] == '-' && line[1] == '-' && line[2] == '-') || (line[0] == '.' && line[1] == '.' && line[2] == '.')) {
		return 0, nil, 0, false
	}
	// Trim trailing spaces (but bail if inline comment # outside quoted string).
	for len(line) > 0 && line[len(line)-1] == ' ' {
		line = line[:len(line)-1]
	}
	return indent, line, p, true
}

func splitYAMLKV(line []byte) (key, val []byte, ok bool) {
	colon := bytes.IndexByte(line, ':')
	if colon <= 0 {
		return nil, nil, false
	}
	key = line[:colon]
	for _, b := range key {
		if !((b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')) {
			return nil, nil, false
		}
	}
	rest := line[colon+1:]
	if len(rest) == 0 {
		return key, nil, true
	}
	if rest[0] != ' ' {
		return nil, nil, false
	}
	i := 0
	for i < len(rest) && rest[i] == ' ' {
		i++
	}
	val = rest[i:]
	if len(val) == 0 {
		return key, nil, true
	}
	// Bail on anchors/aliases/tags/flow/comments (except quoted color "#...").
	if val[0] == '&' || val[0] == '*' || val[0] == '!' || val[0] == '[' || val[0] == '{' || val[0] == '|' || val[0] == '>' || val[0] == '\'' || val[0] == '#' {
		return nil, nil, false
	}
	if val[0] != '"' && (bytes.IndexByte(val, '#') >= 0 || bytes.Contains(val, []byte(": ")) || val[len(val)-1] == ':') {
		return nil, nil, false
	}
	return key, val, true
}

func parseFastInt(val []byte) (int, bool) {
	if len(val) == 0 {
		return 0, false
	}
	neg := false
	i := 0
	if val[0] == '-' {
		neg = true
		i = 1
		if i >= len(val) {
			return 0, false
		}
	}
	// Decline leading-zero integers (such as 010, -010, 00, 08) so yaml.v3 resolves them identically.
	if val[i] == '0' && len(val)-i > 1 {
		return 0, false
	}
	var n int64
	for ; i < len(val); i++ {
		c := val[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		if n > (math.MaxInt64-9)/10 {
			return 0, false
		}
		n = n*10 + int64(c-'0')
	}
	if neg {
		n = -n
	}
	if n < math.MinInt || n > math.MaxInt {
		return 0, false
	}
	return int(n), true
}

func parseFastUint64(val []byte) (uint64, bool) {
	if len(val) == 0 {
		return 0, false
	}
	if val[0] == '0' && len(val) > 1 {
		return 0, false
	}
	var n uint64
	for _, c := range val {
		if c < '0' || c > '9' {
			return 0, false
		}
		if n > (math.MaxUint64-9)/10 {
			return 0, false
		}
		n = n*10 + uint64(c-'0')
	}
	return n, true
}

func parseFastFloat32(val []byte) (float32, bool) {
	if len(val) == 0 {
		return 0, false
	}
	body := val
	if body[0] == '-' || body[0] == '+' {
		body = body[1:]
		if len(body) == 0 {
			return 0, false
		}
	}
	// Decline leading-zero integers/octal/hex/binary (such as 010, 08, 00, 0x10) so yaml.v3 handles them identically.
	if body[0] == '0' && len(body) > 1 && body[1] != '.' {
		return 0, false
	}
	hasDigit := false
	for _, c := range body {
		switch {
		case c >= '0' && c <= '9':
			hasDigit = true
		case c == '.', c == 'e', c == 'E', c == '+', c == '-':
		default:
			return 0, false
		}
	}
	if !hasDigit {
		return 0, false
	}
	f, err := strconv.ParseFloat(string(val), 64)
	if err != nil {
		return 0, false
	}
	f32 := float32(f)
	if isBadFloat(f32) {
		return 0, false
	}
	if f32 == 0 {
		f32 = 0 // normalize -0 to +0
	}
	return f32, true
}

func parseFastDuration(val []byte) (time.Duration, bool) {
	if len(val) == 0 {
		return 0, false
	}
	raw := val
	if raw[0] == '"' {
		if len(raw) < 3 || raw[len(raw)-1] != '"' {
			return 0, false
		}
		raw = raw[1 : len(raw)-1]
	} else {
		// Must not look like a bare number (YAML would tag as !!int/!!float and docDuration refuses bare numbers).
		hasUnit := false
		for _, c := range raw {
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
				hasUnit = true
				break
			}
		}
		if !hasUnit {
			return 0, false
		}
	}
	d, err := time.ParseDuration(string(raw))
	if err != nil {
		return 0, false
	}
	return d, true
}

func parseFastColor(val []byte) (core.Color, bool) {
	if len(val) < 9 || val[0] != '"' || val[len(val)-1] != '"' {
		return 0, false
	}
	inner := val[1 : len(val)-1]
	if inner[0] != '#' || (len(inner) != 7 && len(inner) != 9) {
		return 0, false
	}
	var u uint32
	for _, c := range inner[1:] {
		var d uint32
		switch {
		case c >= '0' && c <= '9':
			d = uint32(c - '0')
		case c >= 'a' && c <= 'f':
			d = uint32(c-'a') + 10
		case c >= 'A' && c <= 'F':
			d = uint32(c-'A') + 10
		default:
			return 0, false
		}
		u = (u << 4) | d
	}
	if len(inner) == 7 {
		u = (u << 8) | 0xff
	}
	return core.Color(u), true
}

func parseFastPlainString(val []byte) (string, bool) {
	if len(val) == 0 {
		return "", false
	}
	if val[0] == '"' {
		if len(val) < 2 || val[len(val)-1] != '"' {
			return "", false
		}
		inner := val[1 : len(val)-1]
		if bytes.IndexByte(inner, '\\') >= 0 || bytes.IndexByte(inner, '"') >= 0 {
			return "", false
		}
		return string(inner), true
	}
	s := string(val)
	if !isSafePlainParticleStr(s) {
		return "", false
	}
	return s, true
}

func tryUnmarshalConfigYAMLFast(data []byte) (Config, bool) {
	sc := particleYAMLScanner{data: data}
	cfg, ok := sc.parseConfig(0, 0, true)
	if !ok {
		return Config{}, false
	}
	if !sc.skipIgnorable() || sc.pos != len(sc.data) {
		return Config{}, false
	}
	return cfg, true
}

func (s *particleYAMLScanner) parseFloatCurve(parentIndent int) (FloatCurve, bool) {
	var out FloatCurve
	itemIndent := -1
	for {
		ind, line, nextPos, ok := s.peekLine()
		if !ok {
			return nil, false
		}
		if ind < 0 || ind <= parentIndent {
			break
		}
		if itemIndent < 0 {
			itemIndent = ind
		} else if ind != itemIndent {
			return nil, false
		}
		if len(line) < 2 || line[0] != '-' || line[1] != ' ' {
			return nil, false
		}
		s.pos = nextPos
		var stop FloatStop
		seenT, seenV := false, false
		rest := line[2:]
		extra := 0
		for extra < len(rest) && rest[extra] == ' ' {
			extra++
		}
		keyIndent := itemIndent + 2 + extra
		k, v, ok := splitYAMLKV(rest[extra:])
		if !ok || len(v) == 0 {
			return nil, false
		}
		switch string(k) {
		case "t":
			f, ok := parseFastFloat32(v)
			if !ok {
				return nil, false
			}
			stop.T = f
			seenT = true
		case "value":
			f, ok := parseFastFloat32(v)
			if !ok {
				return nil, false
			}
			stop.Value = f
			seenV = true
		default:
			return nil, false
		}
		// Remaining fields of this stop must align with the first key's column.
		for {
			cind, cline, cnext, cok := s.peekLine()
			if !cok {
				return nil, false
			}
			if cind < 0 || cind <= itemIndent {
				break
			}
			if cind != keyIndent {
				return nil, false
			}
			ck, cv, cok := splitYAMLKV(cline)
			if !cok || len(cv) == 0 {
				return nil, false
			}
			s.pos = cnext
			switch string(ck) {
			case "t":
				if seenT {
					return nil, false
				}
				f, ok := parseFastFloat32(cv)
				if !ok {
					return nil, false
				}
				stop.T = f
				seenT = true
			case "value":
				if seenV {
					return nil, false
				}
				f, ok := parseFastFloat32(cv)
				if !ok {
					return nil, false
				}
				stop.Value = f
				seenV = true
			default:
				return nil, false
			}
		}
		out = append(out, stop)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func (s *particleYAMLScanner) parseColorCurve(parentIndent int) (ColorCurve, bool) {
	var out ColorCurve
	itemIndent := -1
	for {
		ind, line, nextPos, ok := s.peekLine()
		if !ok {
			return nil, false
		}
		if ind < 0 || ind <= parentIndent {
			break
		}
		if itemIndent < 0 {
			itemIndent = ind
		} else if ind != itemIndent {
			return nil, false
		}
		if len(line) < 2 || line[0] != '-' || line[1] != ' ' {
			return nil, false
		}
		s.pos = nextPos
		var stop ColorStop
		seenT, seenC := false, false
		rest := line[2:]
		extra := 0
		for extra < len(rest) && rest[extra] == ' ' {
			extra++
		}
		keyIndent := itemIndent + 2 + extra
		k, v, ok := splitYAMLKV(rest[extra:])
		if !ok || len(v) == 0 {
			return nil, false
		}
		switch string(k) {
		case "t":
			f, ok := parseFastFloat32(v)
			if !ok {
				return nil, false
			}
			stop.T = f
			seenT = true
		case "color":
			c, ok := parseFastColor(v)
			if !ok {
				return nil, false
			}
			stop.Color = c
			seenC = true
		default:
			return nil, false
		}
		for {
			cind, cline, cnext, cok := s.peekLine()
			if !cok {
				return nil, false
			}
			if cind < 0 || cind <= itemIndent {
				break
			}
			if cind != keyIndent {
				return nil, false
			}
			ck, cv, cok := splitYAMLKV(cline)
			if !cok || len(cv) == 0 {
				return nil, false
			}
			s.pos = cnext
			switch string(ck) {
			case "t":
				if seenT {
					return nil, false
				}
				f, ok := parseFastFloat32(cv)
				if !ok {
					return nil, false
				}
				stop.T = f
				seenT = true
			case "color":
				if seenC {
					return nil, false
				}
				c, ok := parseFastColor(cv)
				if !ok {
					return nil, false
				}
				stop.Color = c
				seenC = true
			default:
				return nil, false
			}
		}
		out = append(out, stop)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func (s *particleYAMLScanner) parseBursts(parentIndent int) ([]Burst, bool) {
	var out []Burst
	itemIndent := -1
	for {
		ind, line, nextPos, ok := s.peekLine()
		if !ok {
			return nil, false
		}
		if ind < 0 || ind <= parentIndent {
			break
		}
		if itemIndent < 0 {
			itemIndent = ind
		} else if ind != itemIndent {
			return nil, false
		}
		if len(line) < 2 || line[0] != '-' || line[1] != ' ' {
			return nil, false
		}
		s.pos = nextPos
		var b Burst
		var seen uint8
		applyField := func(k, v []byte) bool {
			switch string(k) {
			case "time":
				if seen&1 != 0 {
					return false
				}
				d, ok := parseFastDuration(v)
				if !ok || d < 0 {
					return false
				}
				b.Time = d
				seen |= 1
			case "count":
				if seen&2 != 0 {
					return false
				}
				n, ok := parseFastInt(v)
				if !ok || n < 0 || n > MaxParticlesLimit {
					return false
				}
				b.Count = n
				seen |= 2
			case "cycles":
				if seen&4 != 0 {
					return false
				}
				n, ok := parseFastInt(v)
				if !ok {
					return false
				}
				b.Cycles = n
				seen |= 4
			case "interval":
				if seen&8 != 0 {
					return false
				}
				d, ok := parseFastDuration(v)
				if !ok || d < 0 {
					return false
				}
				b.Interval = d
				seen |= 8
			default:
				return false
			}
			return true
		}
		rest := line[2:]
		extra := 0
		for extra < len(rest) && rest[extra] == ' ' {
			extra++
		}
		keyIndent := itemIndent + 2 + extra
		k, v, ok := splitYAMLKV(rest[extra:])
		if !ok || len(v) == 0 || !applyField(k, v) {
			return nil, false
		}
		for {
			cind, cline, cnext, cok := s.peekLine()
			if !cok {
				return nil, false
			}
			if cind < 0 || cind <= itemIndent {
				break
			}
			if cind != keyIndent {
				return nil, false
			}
			ck, cv, cok := splitYAMLKV(cline)
			if !cok || len(cv) == 0 || !applyField(ck, cv) {
				return nil, false
			}
			s.pos = cnext
		}
		out = append(out, b)
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func (s *particleYAMLScanner) parseConfig(expectedIndent, depth int, requireVersion bool) (Config, bool) {
	if depth > maxSubEmitterDepth {
		return Config{}, false
	}
	var cfg Config
	var seenVersion bool
	var seenKeys uint64
	hasAny := false
	actualIndent := -1

	for {
		ind, line, nextPos, ok := s.peekLine()
		if !ok {
			return Config{}, false
		}
		if ind < 0 {
			break
		}
		if actualIndent < 0 {
			if ind < expectedIndent {
				break
			}
			actualIndent = ind
		} else if ind < actualIndent {
			break
		} else if ind > actualIndent {
			return Config{}, false
		}
		k, v, ok := splitYAMLKV(line)
		if !ok {
			return Config{}, false
		}
		s.pos = nextPos
		hasAny = true

		checkBit := func(bit uint) bool {
			mask := uint64(1) << bit
			if seenKeys&mask != 0 {
				return false
			}
			seenKeys |= mask
			return true
		}

		switch string(k) {
		case "version":
			if !requireVersion || !checkBit(0) || len(v) == 0 {
				return Config{}, false
			}
			ver, ok := parseFastInt(v)
			if !ok || ver != FormatVersion {
				return Config{}, false
			}
			seenVersion = true
		case "x":
			if !checkBit(1) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.X = f
		case "y":
			if !checkBit(2) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.Y = f
		case "rotation":
			if !checkBit(3) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.Rotation = f
		case "space":
			if !checkBit(4) || len(v) == 0 {
				return Config{}, false
			}
			sp, err := parseSimulationSpace(string(v))
			if err != nil {
				return Config{}, false
			}
			cfg.Space = sp
		case "shape":
			if !checkBit(5) || len(v) != 0 {
				return Config{}, false
			}
			var sd shapeDoc
			var sSeen uint8
			hasChild := false
			childIndent := -1
			for {
				cind, cline, cnext, cok := s.peekLine()
				if !cok {
					return Config{}, false
				}
				if cind < 0 || cind <= actualIndent {
					break
				}
				if childIndent < 0 {
					childIndent = cind
				} else if cind != childIndent {
					return Config{}, false
				}
				ck, cv, cok := splitYAMLKV(cline)
				if !cok || len(cv) == 0 {
					return Config{}, false
				}
				s.pos = cnext
				hasChild = true
				switch string(ck) {
				case "kind":
					if sSeen&1 != 0 {
						return Config{}, false
					}
					sd.Kind = string(cv)
					sSeen |= 1
				case "radius":
					if sSeen&2 != 0 {
						return Config{}, false
					}
					f, ok := parseFastFloat32(cv)
					if !ok {
						return Config{}, false
					}
					sd.Radius = f
					sSeen |= 2
				case "width":
					if sSeen&4 != 0 {
						return Config{}, false
					}
					f, ok := parseFastFloat32(cv)
					if !ok {
						return Config{}, false
					}
					sd.Width = f
					sSeen |= 4
				case "height":
					if sSeen&8 != 0 {
						return Config{}, false
					}
					f, ok := parseFastFloat32(cv)
					if !ok {
						return Config{}, false
					}
					sd.Height = f
					sSeen |= 8
				default:
					return Config{}, false
				}
			}
			if !hasChild {
				return Config{}, false
			}
			sh, err := shapeFromDoc(&sd, "shape")
			if err != nil {
				return Config{}, false
			}
			cfg.Shape = sh
		case "rate":
			if !checkBit(6) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.Rate = f
		case "bursts":
			if !checkBit(7) || len(v) != 0 {
				return Config{}, false
			}
			bs, ok := s.parseBursts(actualIndent)
			if !ok {
				return Config{}, false
			}
			cfg.Bursts = bs
		case "maxParticles":
			if !checkBit(8) || len(v) == 0 {
				return Config{}, false
			}
			n, ok := parseFastInt(v)
			if !ok {
				return Config{}, false
			}
			cfg.MaxParticles = n
		case "lifetimeMin":
			if !checkBit(9) || len(v) == 0 {
				return Config{}, false
			}
			d, ok := parseFastDuration(v)
			if !ok {
				return Config{}, false
			}
			cfg.LifetimeMin = d
		case "lifetimeMax":
			if !checkBit(10) || len(v) == 0 {
				return Config{}, false
			}
			d, ok := parseFastDuration(v)
			if !ok {
				return Config{}, false
			}
			cfg.LifetimeMax = d
		case "speedMin":
			if !checkBit(11) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.SpeedMin = f
		case "speedMax":
			if !checkBit(12) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.SpeedMax = f
		case "angleMin":
			if !checkBit(13) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.AngleMin = f
		case "angleMax":
			if !checkBit(14) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.AngleMax = f
		case "gravityX":
			if !checkBit(15) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.GravityX = f
		case "gravityY":
			if !checkBit(16) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.GravityY = f
		case "dampingMin":
			if !checkBit(17) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.DampingMin = f
		case "dampingMax":
			if !checkBit(18) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.DampingMax = f
		case "radialAccelMin":
			if !checkBit(19) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.RadialAccelMin = f
		case "radialAccelMax":
			if !checkBit(20) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.RadialAccelMax = f
		case "tangentialAccelMin":
			if !checkBit(21) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.TangentialAccelMin = f
		case "tangentialAccelMax":
			if !checkBit(22) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.TangentialAccelMax = f
		case "initialRotationMin":
			if !checkBit(23) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.InitialRotationMin = f
		case "initialRotationMax":
			if !checkBit(24) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.InitialRotationMax = f
		case "rotationSpeedMin":
			if !checkBit(25) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.RotationSpeedMin = f
		case "rotationSpeedMax":
			if !checkBit(26) || len(v) == 0 {
				return Config{}, false
			}
			f, ok := parseFastFloat32(v)
			if !ok {
				return Config{}, false
			}
			cfg.RotationSpeedMax = f
		case "sizeCurve":
			if !checkBit(27) || len(v) != 0 {
				return Config{}, false
			}
			fc, ok := s.parseFloatCurve(actualIndent)
			if !ok {
				return Config{}, false
			}
			cfg.SizeCurve = fc
		case "alphaCurve":
			if !checkBit(28) || len(v) != 0 {
				return Config{}, false
			}
			fc, ok := s.parseFloatCurve(actualIndent)
			if !ok {
				return Config{}, false
			}
			cfg.AlphaCurve = fc
		case "rotationCurve":
			if !checkBit(29) || len(v) != 0 {
				return Config{}, false
			}
			fc, ok := s.parseFloatCurve(actualIndent)
			if !ok {
				return Config{}, false
			}
			cfg.RotationCurve = fc
		case "colorCurve":
			if !checkBit(30) || len(v) != 0 {
				return Config{}, false
			}
			cc, ok := s.parseColorCurve(actualIndent)
			if !ok {
				return Config{}, false
			}
			cfg.ColorCurve = cc
		case "seed":
			if !checkBit(31) || len(v) == 0 {
				return Config{}, false
			}
			u, ok := parseFastUint64(v)
			if !ok {
				return Config{}, false
			}
			cfg.Seed = u
		case "z":
			if !checkBit(32) || len(v) == 0 {
				return Config{}, false
			}
			n, ok := parseFastInt(v)
			if !ok {
				return Config{}, false
			}
			cfg.Z = n
		case "frameNames":
			if !checkBit(33) || len(v) != 0 {
				return Config{}, false
			}
			var names []string
			itemInd := -1
			for {
				cind, cline, cnext, cok := s.peekLine()
				if !cok {
					return Config{}, false
				}
				if cind < 0 || cind <= actualIndent {
					break
				}
				if itemInd < 0 {
					itemInd = cind
				} else if cind != itemInd {
					return Config{}, false
				}
				if len(cline) < 2 || cline[0] != '-' || cline[1] != ' ' {
					return Config{}, false
				}
				item := bytes.TrimLeft(cline[2:], " ")
				str, ok := parseFastPlainString(item)
				if !ok {
					return Config{}, false
				}
				s.pos = cnext
				names = append(names, str)
			}
			if len(names) == 0 {
				return Config{}, false
			}
			cfg.FrameNames = names
		case "collision":
			if !checkBit(34) || len(v) != 0 {
				return Config{}, false
			}
			var col CollisionConfig
			var cSeen uint8
			hasChild := false
			childIndent := -1
			for {
				cind, cline, cnext, cok := s.peekLine()
				if !cok {
					return Config{}, false
				}
				if cind < 0 || cind <= actualIndent {
					break
				}
				if childIndent < 0 {
					childIndent = cind
				} else if cind != childIndent {
					return Config{}, false
				}
				ck, cv, cok := splitYAMLKV(cline)
				if !cok || len(cv) == 0 {
					return Config{}, false
				}
				s.pos = cnext
				hasChild = true
				switch string(ck) {
				case "enabled":
					if cSeen&1 != 0 {
						return Config{}, false
					}
					switch string(cv) {
					case "true":
						col.Enabled = true
					case "false":
						col.Enabled = false
					default:
						return Config{}, false
					}
					cSeen |= 1
				case "mode":
					if cSeen&2 != 0 {
						return Config{}, false
					}
					m, err := parseCollisionMode(string(cv))
					if err != nil {
						return Config{}, false
					}
					col.Mode = m
					cSeen |= 2
				case "bounce":
					if cSeen&4 != 0 {
						return Config{}, false
					}
					f, ok := parseFastFloat32(cv)
					if !ok {
						return Config{}, false
					}
					col.Bounce = f
					cSeen |= 4
				case "friction":
					if cSeen&8 != 0 {
						return Config{}, false
					}
					f, ok := parseFastFloat32(cv)
					if !ok {
						return Config{}, false
					}
					col.Friction = f
					cSeen |= 8
				case "radius":
					if cSeen&16 != 0 {
						return Config{}, false
					}
					f, ok := parseFastFloat32(cv)
					if !ok {
						return Config{}, false
					}
					col.Radius = f
					cSeen |= 16
				default:
					return Config{}, false
				}
			}
			if !hasChild {
				return Config{}, false
			}
			cfg.Collision = col
		case "trail":
			if !checkBit(35) || len(v) != 0 {
				return Config{}, false
			}
			var tc TrailConfig
			var tSeen uint16
			hasChild := false
			tInd := -1
			for {
				cind, cline, cnext, cok := s.peekLine()
				if !cok {
					return Config{}, false
				}
				if cind < 0 || cind <= actualIndent {
					break
				}
				if tInd < 0 {
					tInd = cind
				} else if cind != tInd {
					return Config{}, false
				}
				ck, cv, cok := splitYAMLKV(cline)
				if !cok {
					return Config{}, false
				}
				s.pos = cnext
				hasChild = true
				switch string(ck) {
				case "maxPoints":
					if tSeen&1 != 0 || len(cv) == 0 {
						return Config{}, false
					}
					n, ok := parseFastInt(cv)
					if !ok {
						return Config{}, false
					}
					tc.MaxPoints = n
					tSeen |= 1
				case "lifetime":
					if tSeen&2 != 0 || len(cv) == 0 {
						return Config{}, false
					}
					f, ok := parseFastFloat32(cv)
					if !ok {
						return Config{}, false
					}
					tc.Lifetime = f
					tSeen |= 2
				case "minDistance":
					if tSeen&4 != 0 || len(cv) == 0 {
						return Config{}, false
					}
					f, ok := parseFastFloat32(cv)
					if !ok {
						return Config{}, false
					}
					tc.MinDistance = f
					tSeen |= 4
				case "width":
					if tSeen&8 != 0 || len(cv) == 0 {
						return Config{}, false
					}
					f, ok := parseFastFloat32(cv)
					if !ok {
						return Config{}, false
					}
					tc.Width = f
					tSeen |= 8
				case "widthCurve":
					if tSeen&16 != 0 || len(cv) != 0 {
						return Config{}, false
					}
					fc, ok := s.parseFloatCurve(tInd)
					if !ok {
						return Config{}, false
					}
					tc.WidthCurve = fc
					tSeen |= 16
				case "colorGradient":
					if tSeen&32 != 0 || len(cv) != 0 {
						return Config{}, false
					}
					cc, ok := s.parseColorCurve(tInd)
					if !ok {
						return Config{}, false
					}
					tc.ColorGradient = cc
					tSeen |= 32
				case "color":
					if tSeen&64 != 0 || len(cv) == 0 {
						return Config{}, false
					}
					c, ok := parseFastColor(cv)
					if !ok {
						return Config{}, false
					}
					tc.Color = c
					tSeen |= 64
				case "textureURI":
					if tSeen&128 != 0 || len(cv) == 0 {
						return Config{}, false
					}
					uri, ok := parseFastPlainString(cv)
					if !ok {
						return Config{}, false
					}
					tc.Texture = core.ImageSource{URI: uri}
					tSeen |= 128
				default:
					return Config{}, false
				}
			}
			if !hasChild {
				return Config{}, false
			}
			cfg.Trail = &tc
		case "subEmitters":
			if !checkBit(36) || len(v) != 0 || depth >= maxSubEmitterDepth {
				return Config{}, false
			}
			var subs []SubEmitterRule
			itemInd := -1
			for {
				cind, cline, cnext, cok := s.peekLine()
				if !cok {
					return Config{}, false
				}
				if cind < 0 || cind <= actualIndent {
					break
				}
				if itemInd < 0 {
					itemInd = cind
				} else if cind != itemInd {
					return Config{}, false
				}
				if len(cline) < 2 || cline[0] != '-' || cline[1] != ' ' {
					return Config{}, false
				}
				s.pos = cnext
				var rule SubEmitterRule
				var rSeen uint8
				applySub := func(rk, rv []byte, fieldIndent int) bool {
					switch string(rk) {
					case "trigger":
						if rSeen&1 != 0 || len(rv) == 0 {
							return false
						}
						tr, err := parseSubEmitterTrigger(string(rv))
						if err != nil {
							return false
						}
						rule.Trigger = tr
						rSeen |= 1
					case "burstCount":
						if rSeen&2 != 0 || len(rv) == 0 {
							return false
						}
						n, ok := parseFastInt(rv)
						if !ok {
							return false
						}
						rule.BurstCount = n
						rSeen |= 2
					case "inheritVelocity":
						if rSeen&4 != 0 || len(rv) == 0 {
							return false
						}
						f, ok := parseFastFloat32(rv)
						if !ok {
							return false
						}
						rule.InheritVelocity = f
						rSeen |= 4
					case "config":
						if rSeen&8 != 0 || len(rv) != 0 {
							return false
						}
						subCfg, ok := s.parseConfig(fieldIndent+1, depth+1, false)
						if !ok {
							return false
						}
						rule.Config = subCfg
						rSeen |= 8
					default:
						return false
					}
					return true
				}
				rest := cline[2:]
				extra := 0
				for extra < len(rest) && rest[extra] == ' ' {
					extra++
				}
				keyIndent := itemInd + 2 + extra
				rk, rv, rok := splitYAMLKV(rest[extra:])
				if !rok || !applySub(rk, rv, keyIndent) {
					return Config{}, false
				}
				for {
					find, fline, fnext, fok := s.peekLine()
					if !fok {
						return Config{}, false
					}
					if find < 0 || find <= itemInd {
						break
					}
					if find != keyIndent {
						return Config{}, false
					}
					fk, fv, fok := splitYAMLKV(fline)
					if !fok {
						return Config{}, false
					}
					s.pos = fnext
					if !applySub(fk, fv, find) {
						return Config{}, false
					}
				}
				subs = append(subs, rule)
			}
			if len(subs) == 0 {
				return Config{}, false
			}
			cfg.SubEmitters = subs
		default:
			return Config{}, false
		}
	}

	if !hasAny {
		return Config{}, false
	}
	if requireVersion && !seenVersion {
		return Config{}, false
	}
	if validateConfigFeatures2D(cfg, "") != nil {
		return Config{}, false
	}
	return cfg, true
}
