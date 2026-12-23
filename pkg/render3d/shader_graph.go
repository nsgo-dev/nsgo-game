package render3d

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ErrInvalidShaderGraph is wrapped by every error returned when validating, parsing, compiling, or updating a [ShaderGraph] or [NodeMaterial]. Those errors also match [ErrInvalidMaterial].
var ErrInvalidShaderGraph = errors.New("render3d: invalid shader graph")

// ShaderGraphError reports a structured validation, compilation, or runtime parameter error for a [ShaderGraph] or [NodeMaterial], identifying the offending node ID, socket name, and human-readable reason. It matches [ErrInvalidShaderGraph] and [ErrInvalidMaterial] via errors.Is.
type ShaderGraphError struct {
	Graph  string
	NodeID string
	Socket string
	Param  string
	Reason string
	Err    error
}

// Error formats the structured shader graph diagnostic.
func (e *ShaderGraphError) Error() string {
	var b strings.Builder
	b.WriteString("render3d: shader graph")
	if e.Graph != "" {
		fmt.Fprintf(&b, " %q", e.Graph)
	}
	if e.NodeID != "" {
		fmt.Fprintf(&b, " node %q", e.NodeID)
	}
	if e.Socket != "" {
		fmt.Fprintf(&b, " socket %q", e.Socket)
	}
	if e.Param != "" {
		fmt.Fprintf(&b, " param %q", e.Param)
	}
	b.WriteString(": ")
	if e.Reason != "" {
		b.WriteString(e.Reason)
	} else if e.Err != nil {
		b.WriteString(e.Err.Error())
	} else {
		b.WriteString("invalid shader graph")
	}
	return b.String()
}

// Unwrap returns the underlying error, if any.
func (e *ShaderGraphError) Unwrap() error { return e.Err }

// Is reports that every ShaderGraphError matches [ErrInvalidShaderGraph] and [ErrInvalidMaterial].
func (e *ShaderGraphError) Is(target error) bool {
	return target == ErrInvalidShaderGraph || target == ErrInvalidMaterial
}

// ShaderSocketType identifies the strongly typed value carried across a [ShaderGraph] edge or parameter.
type ShaderSocketType string

const (
	SocketFloat     ShaderSocketType = "float"
	SocketVec2      ShaderSocketType = "vec2"
	SocketVec3      ShaderSocketType = "vec3"
	SocketVec4      ShaderSocketType = "vec4"
	SocketColor     ShaderSocketType = "color"
	SocketBool      ShaderSocketType = "bool"
	SocketTexture2D ShaderSocketType = "texture2d"
	SocketSampler   ShaderSocketType = "sampler"
	SocketMat4      ShaderSocketType = "mat4"
)

// Valid reports whether t is a recognized [ShaderSocketType].
func (t ShaderSocketType) Valid() bool {
	switch t {
	case SocketFloat, SocketVec2, SocketVec3, SocketVec4, SocketColor, SocketBool, SocketTexture2D, SocketSampler, SocketMat4:
		return true
	default:
		return false
	}
}

// IsNumeric reports whether t is a scalar or float vector/color type (`float`, `vec2`, `vec3`, `vec4`, `color`).
func (t ShaderSocketType) IsNumeric() bool {
	switch t {
	case SocketFloat, SocketVec2, SocketVec3, SocketVec4, SocketColor:
		return true
	default:
		return false
	}
}

// IsVector reports whether t is a 2-, 3-, or 4-component float vector or RGBA color.
func (t ShaderSocketType) IsVector() bool {
	switch t {
	case SocketVec2, SocketVec3, SocketVec4, SocketColor:
		return true
	default:
		return false
	}
}

// IsUniform reports whether parameters of type t are packed into the material's std140 uniform buffer rather than bound as texture or sampler slots.
func (t ShaderSocketType) IsUniform() bool {
	switch t {
	case SocketFloat, SocketVec2, SocketVec3, SocketVec4, SocketColor, SocketBool, SocketMat4:
		return true
	default:
		return false
	}
}

// ComponentCount returns the number of float32 scalars in t (1 for float, 2..4 for vec2..4/color, 16 for mat4, 0 for bool/texture/sampler).
func (t ShaderSocketType) ComponentCount() int {
	switch t {
	case SocketFloat:
		return 1
	case SocketVec2:
		return 2
	case SocketVec3:
		return 3
	case SocketVec4, SocketColor:
		return 4
	case SocketMat4:
		return 16
	default:
		return 0
	}
}

// WGSLType returns the WGSL value type emitted for expressions of type t.
func (t ShaderSocketType) WGSLType() string {
	switch t {
	case SocketFloat:
		return "f32"
	case SocketVec2:
		return "vec2<f32>"
	case SocketVec3:
		return "vec3<f32>"
	case SocketVec4, SocketColor:
		return "vec4<f32>"
	case SocketBool:
		return "bool"
	case SocketTexture2D:
		return "texture_2d<f32>"
	case SocketSampler:
		return "sampler"
	case SocketMat4:
		return "mat4x4<f32>"
	default:
		return ""
	}
}

// UniformLayout returns the portable std140 alignment and byte size of t inside the ShaderGraphParams uniform struct.
//
// SocketVec3 is stored as a 16-byte vec4<f32> (.xyz payload) rather than vec3<f32> so Metal's 16-byte float3 struct layout matches WGSL, HLSL, GLSL, and the software GPU rasterizer byte-for-byte without trailing-word drift.
func (t ShaderSocketType) UniformLayout() (align, size int) {
	switch t {
	case SocketFloat, SocketBool:
		return 4, 4
	case SocketVec2:
		return 8, 8
	case SocketVec3, SocketVec4, SocketColor:
		return 16, 16
	case SocketMat4:
		return 16, 64
	default:
		return 0, 0
	}
}

// ShaderOutputMode selects the shading pipeline generated for a [ShaderGraph].
type ShaderOutputMode string

const (
	// ShaderOutputPBR compiles a physically-based metallic-roughness + clearcoat surface shader inheriting scene lights, shadows, IBL, and fog.
	ShaderOutputPBR ShaderOutputMode = "pbr"
	// ShaderOutputUnlit compiles an unlit / custom surface shader outputting color and opacity directly (with optional alpha-masking, blending, fog, and vertex displacement).
	ShaderOutputUnlit ShaderOutputMode = "unlit"
)

// Valid reports whether m is a recognized [ShaderOutputMode] (empty defaults to [ShaderOutputPBR]).
func (m ShaderOutputMode) Valid() bool {
	return m == "" || m == ShaderOutputPBR || m == ShaderOutputUnlit
}

// Effective returns m, defaulting empty to [ShaderOutputPBR].
func (m ShaderOutputMode) Effective() ShaderOutputMode {
	if m == "" {
		return ShaderOutputPBR
	}
	return m
}

// ShaderSpace identifies the coordinate space of vertex displacement supplied to `vertexOffset`.
type ShaderSpace string

const (
	// ShaderSpaceObject interprets vertexOffset in mesh object space before the model transform.
	ShaderSpaceObject ShaderSpace = "object"
	// ShaderSpaceWorld interprets vertexOffset in world space after the model transform.
	ShaderSpaceWorld ShaderSpace = "world"
)

// Valid reports whether s is a recognized [ShaderSpace] (empty defaults to [ShaderSpaceObject]).
func (s ShaderSpace) Valid() bool {
	return s == "" || s == ShaderSpaceObject || s == ShaderSpaceWorld
}

// Effective returns s, defaulting empty to [ShaderSpaceObject].
func (s ShaderSpace) Effective() ShaderSpace {
	if s == "" {
		return ShaderSpaceObject
	}
	return s
}

// ShaderCompareOp selects the comparison operator of a [NodeCompare] node.
type ShaderCompareOp string

const (
	CompareLess         ShaderCompareOp = "<"
	CompareLessEqual    ShaderCompareOp = "<="
	CompareGreater      ShaderCompareOp = ">"
	CompareGreaterEqual ShaderCompareOp = ">="
	CompareEqual        ShaderCompareOp = "=="
	CompareNotEqual     ShaderCompareOp = "!="
)

// Valid reports whether op is a supported [ShaderCompareOp].
func (op ShaderCompareOp) Valid() bool {
	switch op {
	case CompareLess, CompareLessEqual, CompareGreater, CompareGreaterEqual, CompareEqual, CompareNotEqual:
		return true
	default:
		return false
	}
}

// ShaderNoiseKind selects the procedural noise algorithm used by [NodeNoise2D] and [NodeNoise3D].
type ShaderNoiseKind string

const (
	NoiseValue    ShaderNoiseKind = "value"
	NoiseGradient ShaderNoiseKind = "gradient"
	NoiseSimplex  ShaderNoiseKind = "simplex"
)

// Valid reports whether k is a supported [ShaderNoiseKind] (empty defaults to [NoiseValue]).
func (k ShaderNoiseKind) Valid() bool {
	return k == "" || k == NoiseValue || k == NoiseGradient || k == NoiseSimplex
}

// Effective returns k, defaulting empty to [NoiseValue].
func (k ShaderNoiseKind) Effective() ShaderNoiseKind {
	if k == "" {
		return NoiseValue
	}
	return k
}

// ShaderNodeKind identifies the operation performed by one [ShaderNode].
type ShaderNodeKind string

const (
	// Constants & runtime parameters.
	NodeConstFloat ShaderNodeKind = "constFloat"
	NodeConstVec2  ShaderNodeKind = "constVec2"
	NodeConstVec3  ShaderNodeKind = "constVec3"
	NodeConstVec4  ShaderNodeKind = "constVec4"
	NodeConstColor ShaderNodeKind = "constColor"
	NodeConstBool  ShaderNodeKind = "constBool"
	NodeConstMat4  ShaderNodeKind = "constMat4"
	NodeParam      ShaderNodeKind = "param"

	// Built-in scene & geometry inputs.
	NodeTime            ShaderNodeKind = "time"
	NodeWorldPosition   ShaderNodeKind = "worldPosition"
	NodeViewPosition    ShaderNodeKind = "viewPosition"
	NodeObjectPosition  ShaderNodeKind = "objectPosition"
	NodeGeneratedUV     ShaderNodeKind = "generatedUV"
	NodeWorldNormal     ShaderNodeKind = "worldNormal"
	NodeViewNormal      ShaderNodeKind = "viewNormal"
	NodeUV              ShaderNodeKind = "uv"
	NodeVertexColor     ShaderNodeKind = "vertexColor"
	NodeVertexAttribute ShaderNodeKind = "vertexAttribute"
	NodeObjectRandom    ShaderNodeKind = "objectRandom"
	NodeCameraPosition  ShaderNodeKind = "cameraPosition"
	NodeViewDirection   ShaderNodeKind = "viewDirection"
	NodeFrontFacing     ShaderNodeKind = "frontFacing"

	// Math & trigonometry.
	NodeAdd        ShaderNodeKind = "add"
	NodeSub        ShaderNodeKind = "sub"
	NodeMul        ShaderNodeKind = "mul"
	NodeDiv        ShaderNodeKind = "div"
	NodeMod        ShaderNodeKind = "mod"
	NodeAbs        ShaderNodeKind = "abs"
	NodeNegate     ShaderNodeKind = "negate"
	NodeMin        ShaderNodeKind = "min"
	NodeMax        ShaderNodeKind = "max"
	NodeClamp      ShaderNodeKind = "clamp"
	NodeSaturate   ShaderNodeKind = "saturate"
	NodeFloor      ShaderNodeKind = "floor"
	NodeCeil       ShaderNodeKind = "ceil"
	NodeFract      ShaderNodeKind = "fract"
	NodePow        ShaderNodeKind = "pow"
	NodeSqrt       ShaderNodeKind = "sqrt"
	NodeExp        ShaderNodeKind = "exp"
	NodeLog        ShaderNodeKind = "log"
	NodeSign       ShaderNodeKind = "sign"
	NodeStep       ShaderNodeKind = "step"
	NodeSmoothstep ShaderNodeKind = "smoothstep"
	NodeMix        ShaderNodeKind = "mix"
	NodeLerp       ShaderNodeKind = NodeMix
	NodeRemap      ShaderNodeKind = "remap"
	NodeSin        ShaderNodeKind = "sin"
	NodeCos        ShaderNodeKind = "cos"
	NodeTan        ShaderNodeKind = "tan"
	NodeAtan2      ShaderNodeKind = "atan2"

	// Vector & matrix operations.
	NodeSplit          ShaderNodeKind = "split"
	NodeCombine        ShaderNodeKind = "combine"
	NodeSwizzle        ShaderNodeKind = "swizzle"
	NodeDot            ShaderNodeKind = "dot"
	NodeCross          ShaderNodeKind = "cross"
	NodeLength         ShaderNodeKind = "length"
	NodeDistance       ShaderNodeKind = "distance"
	NodeNormalize      ShaderNodeKind = "normalize"
	NodeReflect        ShaderNodeKind = "reflect"
	NodeTransformPoint ShaderNodeKind = "transformPoint"
	NodeTransformDir   ShaderNodeKind = "transformDir"

	// Shading, procedural, texture, and conditional operations.
	NodeFresnel         ShaderNodeKind = "fresnel"
	NodeNoise2D         ShaderNodeKind = "noise2d"
	NodeNoise3D         ShaderNodeKind = "noise3d"
	NodeFBM             ShaderNodeKind = "fbm"
	NodeSampleTexture2D ShaderNodeKind = "sampleTexture2d"
	NodeTriplanarSample ShaderNodeKind = "triplanarSample"
	NodeUVTransform     ShaderNodeKind = "uvTransform"
	NodeSelect          ShaderNodeKind = "select"
	NodeBranch          ShaderNodeKind = NodeSelect
	NodeCompare         ShaderNodeKind = "compare"

	// Graph outputs.
	NodeOutputPBR   ShaderNodeKind = "outputPBR"
	NodeOutputUnlit ShaderNodeKind = "outputUnlit"
)

// Valid reports whether k is a recognized [ShaderNodeKind].
func (k ShaderNodeKind) Valid() bool {
	switch k {
	case NodeConstFloat, NodeConstVec2, NodeConstVec3, NodeConstVec4, NodeConstColor, NodeConstBool, NodeConstMat4, NodeParam,
		NodeTime, NodeWorldPosition, NodeViewPosition, NodeObjectPosition, NodeGeneratedUV, NodeWorldNormal, NodeViewNormal, NodeUV, NodeVertexColor, NodeVertexAttribute, NodeObjectRandom, NodeCameraPosition, NodeViewDirection, NodeFrontFacing,
		NodeAdd, NodeSub, NodeMul, NodeDiv, NodeMod, NodeAbs, NodeNegate, NodeMin, NodeMax, NodeClamp, NodeSaturate, NodeFloor, NodeCeil, NodeFract, NodePow, NodeSqrt, NodeExp, NodeLog, NodeSign, NodeStep, NodeSmoothstep, NodeMix, NodeRemap, NodeSin, NodeCos, NodeTan, NodeAtan2,
		NodeSplit, NodeCombine, NodeSwizzle, NodeDot, NodeCross, NodeLength, NodeDistance, NodeNormalize, NodeReflect, NodeTransformPoint, NodeTransformDir,
		NodeFresnel, NodeNoise2D, NodeNoise3D, NodeFBM, NodeSampleTexture2D, NodeTriplanarSample, NodeUVTransform, NodeSelect, NodeCompare,
		NodeOutputPBR, NodeOutputUnlit:
		return true
	default:
		return false
	}
}

// Static graph and resource ceilings enforced by [ShaderGraph.Validate] and [ParseShaderGraph] before WGSL codegen or GPU allocation.
const (
	MaxShaderGraphNodes       = 512
	MaxShaderGraphEdges       = 2048
	MaxShaderGraphParams      = 128
	MaxShaderGraphTextures    = 16
	MaxShaderGraphSamplers    = 16
	MaxShaderGraphVertexAttrs = 4
)

// Canonical socket names on output nodes and common primitives.
//
// On [NodeOutputPBR], [SocketNormal] expects a world-space normal vector (which the compiler normalizes automatically); omit it to use the mesh's geometric world-space normal.
const (
	SocketOut                = "out"
	SocketAlbedo             = "albedo"
	SocketBaseColor          = "baseColor"
	SocketMetallic           = "metallic"
	SocketRoughness          = "roughness"
	SocketNormal             = "normal"
	SocketEmissive           = "emissive"
	SocketOpacity            = "opacity"
	SocketClearcoat          = "clearcoat"
	SocketClearcoatRoughness = "clearcoatRoughness"
	SocketAO                 = "ao"
	SocketVertexOffset       = "vertexOffset"
	SocketColorOut           = "color"
)

// ShaderFloatList is a float32 slice serialized in single-line YAML flow style `[a, b, ...]` with -0 normalized to 0.
type ShaderFloatList []float32

// ShaderParam declares one typed runtime-updatable parameter on a [ShaderGraph].
type ShaderParam struct {
	// Name is the unique parameter identifier used by [NodeParam] and [NodeMaterial.SetParam].
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Type is the parameter's socket type (float, vec2, vec3, vec4, color, bool, texture2d, sampler, or mat4).
	Type ShaderSocketType `yaml:"type" schema:"required,enum=float|vec2|vec3|vec4|color|bool|texture2d|sampler|mat4"`
	// Default holds the initial numeric components for float (1), vec2 (2), vec3 (3), vec4/color (4), or mat4 (16, column-major). Omit to use zero (opaque white for color, identity for mat4).
	Default ShaderFloatList `yaml:"default,omitempty"`
	// Bool holds the initial boolean value for bool parameters (defaults to false when omitted).
	Bool *bool `yaml:"bool,omitempty"`
	// Min is an optional inclusive lower bound checked on runtime updates for float and vector parameters.
	Min *float32 `yaml:"min,omitempty"`
	// Max is an optional inclusive upper bound checked on runtime updates for float and vector parameters.
	Max *float32 `yaml:"max,omitempty"`
}

// ShaderNode declares one typed computation, input, parameter reference, or output node in a [ShaderGraph].
type ShaderNode struct {
	// ID uniquely identifies the node within its [ShaderGraph].
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Kind selects the node's operation.
	Kind ShaderNodeKind `yaml:"kind" schema:"required,enum=constFloat|constVec2|constVec3|constVec4|constColor|constBool|constMat4|param|time|worldPosition|viewPosition|objectPosition|generatedUV|worldNormal|viewNormal|uv|vertexColor|vertexAttribute|objectRandom|cameraPosition|viewDirection|frontFacing|add|sub|mul|div|mod|abs|negate|min|max|clamp|saturate|floor|ceil|fract|pow|sqrt|exp|log|sign|step|smoothstep|mix|remap|sin|cos|tan|atan2|split|combine|swizzle|dot|cross|length|distance|normalize|reflect|transformPoint|transformDir|fresnel|noise2d|noise3d|fbm|sampleTexture2d|triplanarSample|uvTransform|select|compare|outputPBR|outputUnlit"`
	// Param names the [ShaderParam] referenced by a param node.
	Param string `yaml:"param,omitempty" schema:"minLength=1"`
	// Attribute names the per-vertex attribute referenced by a vertexAttribute node (such as "COLOR_0", "COLOR_1", "UV2", "TEXCOORD_1", or a custom attribute like "_MASK").
	Attribute string `yaml:"attribute,omitempty" schema:"minLength=1"`
	// Value holds the constant components for constFloat (1), constVec2 (2), constVec3 (3), constVec4/constColor (4), or constMat4 (16).
	Value ShaderFloatList `yaml:"value,omitempty"`
	// BoolValue holds the constant value for a constBool node.
	BoolValue *bool `yaml:"boolValue,omitempty"`
	// CompareOp selects the operator (<, <=, >, >=, ==, !=) for a compare node.
	CompareOp ShaderCompareOp `yaml:"compareOp,omitempty" schema:"enum=<|<=|>|>=|==|!="`
	// NoiseKind selects value, gradient, or simplex for noise2d/2D fbm and value or gradient for noise3d/3D fbm.
	NoiseKind ShaderNoiseKind `yaml:"noiseKind,omitempty" schema:"enum=value|gradient|simplex"`
	// Octaves sets the octave count (1..8, default 4) for an fbm node.
	Octaves int `yaml:"octaves,omitempty" schema:"minimum=1,maximum=8"`
	// Swizzle selects the 1..4 component mask (xyzw or rgba) for a swizzle node.
	Swizzle string `yaml:"swizzle,omitempty" schema:"minLength=1"`
	// OutputType selects the output type for a combine node (vec2, vec3, vec4, or color) or a vertexAttribute node (float, vec2, vec3, vec4, or color; defaults to vec4).
	OutputType ShaderSocketType `yaml:"outputType,omitempty" schema:"enum=float|vec2|vec3|vec4|color"`
	// Clamp clamps the output of a remap node to [outMin, outMax] when true.
	Clamp bool `yaml:"clamp,omitempty"`
	// Inputs provides optional inline numeric defaults for unconnected input sockets on this node.
	Inputs map[string]ShaderFloatList `yaml:"inputs,omitempty"`
}

// ShaderEdge connects one node's output socket to a downstream node's input socket.
type ShaderEdge struct {
	// FromNode is the ID of the upstream node.
	FromNode string `yaml:"fromNode" schema:"required,minLength=1"`
	// FromSocket is the output socket name on FromNode (such as "out", "rgb", "x", "a").
	FromSocket string `yaml:"fromSocket" schema:"required,minLength=1"`
	// ToNode is the ID of the downstream node.
	ToNode string `yaml:"toNode" schema:"required,minLength=1"`
	// ToSocket is the input socket name on ToNode.
	ToSocket string `yaml:"toSocket" schema:"required,minLength=1"`
}

// ShaderGraph is a declarative, strongly-typed node-based material and shader graph that validates statically and compiles deterministically to portable WGSL for [NodeMaterial].
//
// In [ShaderOutputPBR] mode, the output node's [SocketNormal] input expects a world-space normal vector (normalized automatically).
type ShaderGraph struct {
	// Version is the schema version; it must be [ShaderGraphVersion] (1).
	Version int `yaml:"version" schema:"required"`
	// Name labels the graph in diagnostics and GPU pipeline labels.
	Name string `yaml:"name,omitempty"`
	// OutputMode selects "pbr" (default) or "unlit" shading.
	OutputMode ShaderOutputMode `yaml:"outputMode,omitempty" schema:"enum=pbr|unlit"`
	// AlphaMode selects "opaque" (default), "mask", or "blend".
	AlphaMode string `yaml:"alphaMode,omitempty" schema:"enum=opaque|mask|blend"`
	// AlphaCutoff sets the discard threshold in [0, 1] when AlphaMode is "mask" (default 0.5).
	AlphaCutoff *float32 `yaml:"alphaCutoff,omitempty" schema:"minimum=0,maximum=1"`
	// DoubleSided disables back-face culling and flips geometric normals on back faces.
	DoubleSided bool `yaml:"doubleSided,omitempty"`
	// VertexOffsetSpace selects "object" (default) or "world" space for the vertexOffset output socket.
	VertexOffsetSpace ShaderSpace `yaml:"vertexOffsetSpace,omitempty" schema:"enum=object|world"`
	// Params declares typed runtime-updatable shader parameters.
	Params []ShaderParam `yaml:"params,omitempty" schema:"maxItems=128"`
	// Nodes holds all computation, input, parameter, and output nodes.
	Nodes []ShaderNode `yaml:"nodes" schema:"required,minItems=1,maxItems=512"`
	// Edges wires node output sockets into downstream node input sockets.
	Edges []ShaderEdge `yaml:"edges,omitempty" schema:"maxItems=2048"`
}

// NewShaderGraph constructs a new version 1 [ShaderGraph] with the given name and [ShaderOutputMode] (defaulting empty to [ShaderOutputPBR]).
func NewShaderGraph(name string, mode ShaderOutputMode) *ShaderGraph {
	return &ShaderGraph{
		Version:    ShaderGraphVersion,
		Name:       name,
		OutputMode: mode.Effective(),
	}
}

// AddParam appends a parameter declaration to g and returns g for chaining.
func (g *ShaderGraph) AddParam(p ShaderParam) *ShaderGraph {
	g.Params = append(g.Params, p)
	return g
}

// AddNode appends a node to g and returns g for chaining.
func (g *ShaderGraph) AddNode(n ShaderNode) *ShaderGraph {
	g.Nodes = append(g.Nodes, n)
	return g
}

// Connect appends a directed edge from (fromNode, fromSocket) to (toNode, toSocket) and returns g for chaining. An empty fromSocket defaults to [SocketOut] ("out").
func (g *ShaderGraph) Connect(fromNode, fromSocket, toNode, toSocket string) *ShaderGraph {
	if fromSocket == "" {
		fromSocket = SocketOut
	}
	g.Edges = append(g.Edges, ShaderEdge{
		FromNode:   fromNode,
		FromSocket: fromSocket,
		ToNode:     toNode,
		ToSocket:   toSocket,
	})
	return g
}

// EffectiveAlphaMode parses g.AlphaMode, defaulting empty to [AlphaOpaque].
func (g *ShaderGraph) EffectiveAlphaMode() (AlphaMode, error) {
	if g == nil {
		return AlphaOpaque, &ShaderGraphError{Reason: "nil shader graph"}
	}
	switch g.AlphaMode {
	case "", "opaque":
		return AlphaOpaque, nil
	case "mask":
		return AlphaMask, nil
	case "blend":
		return AlphaBlend, nil
	default:
		return AlphaOpaque, &ShaderGraphError{
			Graph:  g.Name,
			Reason: fmt.Sprintf("unknown alphaMode %q (want opaque, mask, or blend)", g.AlphaMode),
		}
	}
}

// EffectiveAlphaCutoff returns g.AlphaCutoff, defaulting nil to 0.5.
func (g *ShaderGraph) EffectiveAlphaCutoff() float32 {
	if g == nil || g.AlphaCutoff == nil {
		return 0.5
	}
	return *g.AlphaCutoff
}

// analyzedGraph holds the validated, topologically sorted, stage-partitioned, and type-resolved representation of a ShaderGraph.
type analyzedGraph struct {
	graph       *ShaderGraph
	alphaMode   AlphaMode
	outputMode  ShaderOutputMode
	offsetSpace ShaderSpace

	paramsByName map[string]ShaderParam
	nodesByID    map[string]ShaderNode
	outputID     string
	outputNode   ShaderNode

	// incoming[toNode][toSocket] = edge
	incoming map[string]map[string]ShaderEdge

	// topoOrder holds all node IDs in deterministic Kahn topological order (tie-broken by node ID).
	topoOrder []string

	// nodeOutTypes[nodeID][socketName] = resolved concrete ShaderSocketType.
	nodeOutTypes map[string]map[string]ShaderSocketType

	// nodePrimaryType[nodeID] = primary resolved type of the node (for polymorphic math/select/combine).
	nodePrimaryType map[string]ShaderSocketType

	// vertexNodes and fragmentNodes are the reachable subsets of topoOrder (excluding the output node itself) for the vertex and fragment stages, in deterministic topological order.
	vertexNodes   []string
	fragmentNodes []string

	// Stage usage flags for textures/samplers and vertex inputs.
	texStage            map[string]uint8 // paramName -> stageBitVertex | stageBitFragment
	sampStage           map[string]uint8 // paramName -> stageBitVertex | stageBitFragment
	usesDefSmp          uint8            // stage bits needing the default sampler
	fragUsesObjectPos   bool
	fragUsesGeneratedUV bool
	usesGeneratedUV     bool
	vertexAttrs         []string       // sorted unique named vertex attributes referenced in either stage
	vertexAttrIndex     map[string]int // attrName -> index in vertexAttrs
	fragVertexAttrs     map[string]bool
}

const (
	sgStageVertex   uint8 = 1 << 0
	sgStageFragment uint8 = 1 << 1
)

// Validate checks every structural, typing, acyclicity, parameter, and shader-stage rule on g without touching GPU pipelines. Every error wraps [ErrInvalidShaderGraph] (and [ErrInvalidMaterial]) as a [*ShaderGraphError].
func (g *ShaderGraph) Validate() error {
	_, err := analyzeShaderGraph(g)
	return err
}

func analyzeShaderGraph(g *ShaderGraph) (*analyzedGraph, error) {
	if g == nil {
		return nil, &ShaderGraphError{Reason: "nil shader graph"}
	}
	if g.Version != ShaderGraphVersion {
		return nil, &ShaderGraphError{
			Graph:  g.Name,
			Reason: fmt.Sprintf("unsupported shader graph version %d (want %d)", g.Version, ShaderGraphVersion),
		}
	}
	if !g.OutputMode.Valid() {
		return nil, &ShaderGraphError{
			Graph:  g.Name,
			Reason: fmt.Sprintf("unknown outputMode %q (want pbr or unlit)", g.OutputMode),
		}
	}
	alphaMode, err := g.EffectiveAlphaMode()
	if err != nil {
		return nil, err
	}
	if g.AlphaCutoff != nil {
		c := *g.AlphaCutoff
		if !finite(c) || c < 0 || c > 1 {
			return nil, &ShaderGraphError{
				Graph:  g.Name,
				Reason: fmt.Sprintf("alphaCutoff %v must be finite in [0, 1]", c),
			}
		}
	}
	if !g.VertexOffsetSpace.Valid() {
		return nil, &ShaderGraphError{
			Graph:  g.Name,
			Reason: fmt.Sprintf("unknown vertexOffsetSpace %q (want object or world)", g.VertexOffsetSpace),
		}
	}
	if len(g.Params) > MaxShaderGraphParams {
		return nil, &ShaderGraphError{
			Graph:  g.Name,
			Reason: fmt.Sprintf("graph declares %d params, exceeding limit %d", len(g.Params), MaxShaderGraphParams),
		}
	}
	if len(g.Nodes) > MaxShaderGraphNodes {
		return nil, &ShaderGraphError{
			Graph:  g.Name,
			Reason: fmt.Sprintf("graph declares %d nodes, exceeding limit %d", len(g.Nodes), MaxShaderGraphNodes),
		}
	}
	if len(g.Edges) > MaxShaderGraphEdges {
		return nil, &ShaderGraphError{
			Graph:  g.Name,
			Reason: fmt.Sprintf("graph declares %d edges, exceeding limit %d", len(g.Edges), MaxShaderGraphEdges),
		}
	}

	ag := &analyzedGraph{
		graph:           g,
		alphaMode:       alphaMode,
		outputMode:      g.OutputMode.Effective(),
		offsetSpace:     g.VertexOffsetSpace.Effective(),
		paramsByName:    make(map[string]ShaderParam, len(g.Params)),
		nodesByID:       make(map[string]ShaderNode, len(g.Nodes)),
		incoming:        make(map[string]map[string]ShaderEdge, len(g.Nodes)),
		nodeOutTypes:    make(map[string]map[string]ShaderSocketType, len(g.Nodes)),
		nodePrimaryType: make(map[string]ShaderSocketType, len(g.Nodes)),
		texStage:        make(map[string]uint8),
		sampStage:       make(map[string]uint8),
		vertexAttrIndex: make(map[string]int),
		fragVertexAttrs: make(map[string]bool),
	}

	// 1. Validate parameters and enforce portable texture/sampler binding ceilings.
	texCount := 0
	sampCount := 0
	for _, p := range g.Params {
		if err := validateShaderParam(g.Name, p); err != nil {
			return nil, err
		}
		if _, dup := ag.paramsByName[p.Name]; dup {
			return nil, &ShaderGraphError{
				Graph:  g.Name,
				Param:  p.Name,
				Reason: "duplicate parameter name",
			}
		}
		if p.Type == SocketTexture2D {
			texCount++
			if texCount > MaxShaderGraphTextures {
				return nil, &ShaderGraphError{
					Graph:  g.Name,
					Param:  p.Name,
					Reason: fmt.Sprintf("graph declares more than %d texture2d parameters (portable per-stage limit)", MaxShaderGraphTextures),
				}
			}
		} else if p.Type == SocketSampler {
			sampCount++
			if sampCount > MaxShaderGraphSamplers {
				return nil, &ShaderGraphError{
					Graph:  g.Name,
					Param:  p.Name,
					Reason: fmt.Sprintf("graph declares more than %d sampler parameters (portable per-stage limit)", MaxShaderGraphSamplers),
				}
			}
		}
		ag.paramsByName[p.Name] = p
	}

	// 2. Validate nodes and locate the single output node.
	if len(g.Nodes) == 0 {
		return nil, &ShaderGraphError{Graph: g.Name, Reason: "graph has no nodes"}
	}
	for _, n := range g.Nodes {
		if strings.TrimSpace(n.ID) == "" {
			return nil, &ShaderGraphError{Graph: g.Name, Reason: "node id must not be empty"}
		}
		if _, dup := ag.nodesByID[n.ID]; dup {
			return nil, &ShaderGraphError{Graph: g.Name, NodeID: n.ID, Reason: "duplicate node id"}
		}
		if !n.Kind.Valid() {
			return nil, &ShaderGraphError{Graph: g.Name, NodeID: n.ID, Reason: fmt.Sprintf("unknown node kind %q", n.Kind)}
		}
		if err := validateShaderNodeStatic(g.Name, n, ag.paramsByName); err != nil {
			return nil, err
		}
		ag.nodesByID[n.ID] = n
		if n.Kind == NodeOutputPBR || n.Kind == NodeOutputUnlit {
			if ag.outputID != "" {
				return nil, &ShaderGraphError{
					Graph:  g.Name,
					NodeID: n.ID,
					Reason: fmt.Sprintf("multiple output nodes (%q and %q)", ag.outputID, n.ID),
				}
			}
			ag.outputID = n.ID
			ag.outputNode = n
		}
	}
	if ag.outputID == "" {
		return nil, &ShaderGraphError{Graph: g.Name, Reason: "graph is missing an output node (outputPBR or outputUnlit)"}
	}
	if ag.outputMode == ShaderOutputPBR && ag.outputNode.Kind != NodeOutputPBR {
		return nil, &ShaderGraphError{
			Graph:  g.Name,
			NodeID: ag.outputID,
			Reason: fmt.Sprintf("outputMode is %q but output node kind is %q", ag.outputMode, ag.outputNode.Kind),
		}
	}
	if ag.outputMode == ShaderOutputUnlit && ag.outputNode.Kind != NodeOutputUnlit {
		return nil, &ShaderGraphError{
			Graph:  g.Name,
			NodeID: ag.outputID,
			Reason: fmt.Sprintf("outputMode is %q but output node kind is %q", ag.outputMode, ag.outputNode.Kind),
		}
	}

	// 3. Validate edges: node existence, duplicate input connections, and self-loops.
	adj := make(map[string][]string, len(g.Nodes))
	inDegree := make(map[string]int, len(g.Nodes))
	for id := range ag.nodesByID {
		inDegree[id] = 0
	}
	for _, e := range g.Edges {
		if e.FromNode == "" || e.ToNode == "" {
			return nil, &ShaderGraphError{Graph: g.Name, NodeID: e.ToNode, Socket: e.ToSocket, Reason: "edge must specify both fromNode and toNode"}
		}
		if e.FromSocket == "" || e.ToSocket == "" {
			return nil, &ShaderGraphError{Graph: g.Name, NodeID: e.ToNode, Socket: e.ToSocket, Reason: "edge must specify both fromSocket and toSocket"}
		}
		if _, ok := ag.nodesByID[e.FromNode]; !ok {
			return nil, &ShaderGraphError{Graph: g.Name, NodeID: e.FromNode, Socket: e.FromSocket, Reason: "edge references unknown source node"}
		}
		toNode, ok := ag.nodesByID[e.ToNode]
		if !ok {
			return nil, &ShaderGraphError{Graph: g.Name, NodeID: e.ToNode, Socket: e.ToSocket, Reason: "edge references unknown destination node"}
		}
		if e.FromNode == e.ToNode {
			return nil, &ShaderGraphError{Graph: g.Name, NodeID: e.ToNode, Socket: e.ToSocket, Reason: "cycle detected: node connects to itself"}
		}
		canonicalTo := canonicalInputSocket(toNode.Kind, e.ToSocket)
		if !isKnownInputSocket(toNode.Kind, e.ToSocket) {
			return nil, &ShaderGraphError{
				Graph:  g.Name,
				NodeID: e.ToNode,
				Socket: e.ToSocket,
				Reason: fmt.Sprintf("unknown input socket %q on %s node", e.ToSocket, toNode.Kind),
			}
		}
		inMap := ag.incoming[e.ToNode]
		if inMap == nil {
			inMap = make(map[string]ShaderEdge)
			ag.incoming[e.ToNode] = inMap
		}
		if prev, dup := inMap[canonicalTo]; dup {
			return nil, &ShaderGraphError{
				Graph:  g.Name,
				NodeID: e.ToNode,
				Socket: e.ToSocket,
				Reason: fmt.Sprintf("duplicate connection to input socket %q (already connected from %q.%s)", e.ToSocket, prev.FromNode, prev.FromSocket),
			}
		}
		inMap[canonicalTo] = e
		adj[e.FromNode] = append(adj[e.FromNode], e.ToNode)
		inDegree[e.ToNode]++
	}

	// 4. Deterministic Kahn topological sort (sorted ready queue by node ID).
	ready := make([]string, 0, len(g.Nodes))
	for id, deg := range inDegree {
		if deg == 0 {
			ready = append(ready, id)
		}
	}
	slices.Sort(ready)
	for id := range adj {
		slices.Sort(adj[id])
	}
	ag.topoOrder = make([]string, 0, len(g.Nodes))
	for len(ready) > 0 {
		cur := ready[0]
		ready = ready[1:]
		ag.topoOrder = append(ag.topoOrder, cur)
		for _, nxt := range adj[cur] {
			inDegree[nxt]--
			if inDegree[nxt] == 0 {
				// Insert keeping ready sorted for deterministic tie-breaking.
				idx, _ := slices.BinarySearch(ready, nxt)
				ready = slices.Insert(ready, idx, nxt)
			}
		}
	}
	if len(ag.topoOrder) != len(g.Nodes) {
		// Find lexicographically first node still in cycle for deterministic error reporting.
		cycleIDs := make([]string, 0)
		for id, deg := range inDegree {
			if deg > 0 {
				cycleIDs = append(cycleIDs, id)
			}
		}
		slices.Sort(cycleIDs)
		return nil, &ShaderGraphError{
			Graph:  g.Name,
			NodeID: cycleIDs[0],
			Reason: fmt.Sprintf("cycle detected involving node %q (%d nodes in cycle)", cycleIDs[0], len(cycleIDs)),
		}
	}

	// 5. Type inference & strict edge type checking in topological order.
	for _, id := range ag.topoOrder {
		n := ag.nodesByID[id]
		if err := ag.resolveNodeTypes(n); err != nil {
			return nil, err
		}
	}

	// 6. Stage reachability & stage validity checks.
	if err := ag.analyzeStages(); err != nil {
		return nil, err
	}

	return ag, nil
}

func validateShaderParam(graphName string, p ShaderParam) error {
	if !isValidWGSLIdentifier(p.Name) {
		return &ShaderGraphError{
			Graph:  graphName,
			Param:  p.Name,
			Reason: "parameter name must be a valid identifier (ASCII letters, digits, underscore; cannot start with digit or reserved prefix)",
		}
	}
	if strings.HasPrefix(p.Name, "sg_") {
		return &ShaderGraphError{
			Graph:  graphName,
			Param:  p.Name,
			Reason: "parameter name cannot start with reserved prefix \"sg_\"",
		}
	}
	if !p.Type.Valid() {
		return &ShaderGraphError{
			Graph:  graphName,
			Param:  p.Name,
			Reason: fmt.Sprintf("unknown parameter type %q", p.Type),
		}
	}
	if p.Min != nil && !finite(*p.Min) {
		return &ShaderGraphError{Graph: graphName, Param: p.Name, Reason: "min must be finite"}
	}
	if p.Max != nil && !finite(*p.Max) {
		return &ShaderGraphError{Graph: graphName, Param: p.Name, Reason: "max must be finite"}
	}
	if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
		return &ShaderGraphError{Graph: graphName, Param: p.Name, Reason: fmt.Sprintf("min (%v) exceeds max (%v)", *p.Min, *p.Max)}
	}

	switch p.Type {
	case SocketBool:
		if len(p.Default) != 0 {
			return &ShaderGraphError{Graph: graphName, Param: p.Name, Reason: "bool parameter cannot specify numeric default; use bool field"}
		}
		if p.Min != nil || p.Max != nil {
			return &ShaderGraphError{Graph: graphName, Param: p.Name, Reason: "bool parameter cannot specify min or max"}
		}
	case SocketTexture2D, SocketSampler:
		if len(p.Default) != 0 || p.Bool != nil || p.Min != nil || p.Max != nil {
			return &ShaderGraphError{Graph: graphName, Param: p.Name, Reason: fmt.Sprintf("%s parameter cannot specify default, bool, min, or max", p.Type)}
		}
	default:
		if p.Bool != nil {
			return &ShaderGraphError{Graph: graphName, Param: p.Name, Reason: fmt.Sprintf("%s parameter cannot specify bool default", p.Type)}
		}
		if p.Type == SocketMat4 && (p.Min != nil || p.Max != nil) {
			return &ShaderGraphError{Graph: graphName, Param: p.Name, Reason: "mat4 parameter cannot specify min or max"}
		}
		want := p.Type.ComponentCount()
		if len(p.Default) != 0 && len(p.Default) != want {
			return &ShaderGraphError{
				Graph:  graphName,
				Param:  p.Name,
				Reason: fmt.Sprintf("%s default expects %d components, got %d", p.Type, want, len(p.Default)),
			}
		}
		if len(p.Default) == 0 && (p.Min != nil || p.Max != nil) {
			eff := float32(0)
			if p.Type == SocketColor {
				eff = 1
			}
			if p.Min != nil && eff < *p.Min {
				return &ShaderGraphError{
					Graph:  graphName,
					Param:  p.Name,
					Reason: fmt.Sprintf("omitted %s default (%v) is below min (%v)", p.Type, eff, *p.Min),
				}
			}
			if p.Max != nil && eff > *p.Max {
				return &ShaderGraphError{
					Graph:  graphName,
					Param:  p.Name,
					Reason: fmt.Sprintf("omitted %s default (%v) exceeds max (%v)", p.Type, eff, *p.Max),
				}
			}
		}
		for i, v := range p.Default {
			if !finite(v) {
				return &ShaderGraphError{
					Graph:  graphName,
					Param:  p.Name,
					Reason: fmt.Sprintf("default[%d] is not finite (%v)", i, v),
				}
			}
			if p.Min != nil && v < *p.Min {
				return &ShaderGraphError{
					Graph:  graphName,
					Param:  p.Name,
					Reason: fmt.Sprintf("default[%d] (%v) is below min (%v)", i, v, *p.Min),
				}
			}
			if p.Max != nil && v > *p.Max {
				return &ShaderGraphError{
					Graph:  graphName,
					Param:  p.Name,
					Reason: fmt.Sprintf("default[%d] (%v) exceeds max (%v)", i, v, *p.Max),
				}
			}
		}
	}
	return nil
}

func validateShaderNodeStatic(graphName string, n ShaderNode, params map[string]ShaderParam) error {
	checkFloats := func(vals []float32, want int, label string) error {
		if len(vals) != want {
			return &ShaderGraphError{
				Graph:  graphName,
				NodeID: n.ID,
				Reason: fmt.Sprintf("%s expects %d components, got %d", label, want, len(vals)),
			}
		}
		for i, v := range vals {
			if !finite(v) {
				return &ShaderGraphError{
					Graph:  graphName,
					NodeID: n.ID,
					Reason: fmt.Sprintf("%s[%d] is not finite (%v)", label, i, v),
				}
			}
		}
		return nil
	}

	switch n.Kind {
	case NodeConstFloat:
		if err := checkFloats(n.Value, 1, "constFloat value"); err != nil {
			return err
		}
	case NodeConstVec2:
		if err := checkFloats(n.Value, 2, "constVec2 value"); err != nil {
			return err
		}
	case NodeConstVec3:
		if err := checkFloats(n.Value, 3, "constVec3 value"); err != nil {
			return err
		}
	case NodeConstVec4:
		if err := checkFloats(n.Value, 4, "constVec4 value"); err != nil {
			return err
		}
	case NodeConstColor:
		if err := checkFloats(n.Value, 4, "constColor value"); err != nil {
			return err
		}
	case NodeConstMat4:
		if err := checkFloats(n.Value, 16, "constMat4 value"); err != nil {
			return err
		}
	case NodeConstBool:
		if len(n.Value) != 0 {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: "constBool uses boolValue, not value"}
		}
	case NodeParam:
		if n.Param == "" {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: "param node requires non-empty param name"}
		}
		if _, ok := params[n.Param]; !ok {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Param: n.Param, Reason: "param node references undeclared parameter"}
		}
	case NodeCompare:
		if !n.CompareOp.Valid() {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: fmt.Sprintf("invalid compareOp %q (want <, <=, >, >=, ==, or !=)", n.CompareOp)}
		}
	case NodeNoise2D:
		if !n.NoiseKind.Valid() {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: fmt.Sprintf("invalid noiseKind %q (want value, gradient, or simplex)", n.NoiseKind)}
		}
	case NodeNoise3D:
		if !n.NoiseKind.Valid() || n.NoiseKind == NoiseSimplex {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: fmt.Sprintf("invalid noise3d noiseKind %q (want value or gradient)", n.NoiseKind)}
		}
	case NodeFBM:
		if !n.NoiseKind.Valid() {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: fmt.Sprintf("invalid fbm noiseKind %q (want value, gradient, or simplex for 2D / value or gradient for 3D)", n.NoiseKind)}
		}
		if n.Octaves < 0 || n.Octaves > 8 {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: fmt.Sprintf("fbm octaves %d must be in [1, 8] (or 0 for default 4)", n.Octaves)}
		}
	case NodeSwizzle:
		if len(n.Swizzle) < 1 || len(n.Swizzle) > 4 {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: fmt.Sprintf("swizzle %q must have 1..4 components", n.Swizzle)}
		}
		if _, err := parseSwizzle(n.Swizzle); err != nil {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: err.Error()}
		}
	case NodeCombine:
		if n.OutputType != "" && n.OutputType != SocketVec2 && n.OutputType != SocketVec3 && n.OutputType != SocketVec4 && n.OutputType != SocketColor {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: fmt.Sprintf("combine outputType %q must be vec2, vec3, vec4, or color", n.OutputType)}
		}
	case NodeVertexAttribute:
		if strings.TrimSpace(n.Attribute) == "" {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: "vertexAttribute node requires non-empty attribute name"}
		}
		if n.OutputType != "" && !n.OutputType.IsNumeric() {
			return &ShaderGraphError{Graph: graphName, NodeID: n.ID, Reason: fmt.Sprintf("vertexAttribute outputType %q must be float, vec2, vec3, vec4, or color", n.OutputType)}
		}
	}

	// Validate inline numeric defaults on n.Inputs (canonicalizing aliases and rejecting non-numeric sockets).
	if len(n.Inputs) > 0 {
		keys := make([]string, 0, len(n.Inputs))
		for k := range n.Inputs {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		seenCanon := make(map[string]string, len(keys))
		for _, sock := range keys {
			if !isKnownInputSocket(n.Kind, sock) {
				return &ShaderGraphError{
					Graph:  graphName,
					NodeID: n.ID,
					Socket: sock,
					Reason: fmt.Sprintf("unknown inline input socket %q on %s node", sock, n.Kind),
				}
			}
			canon := canonicalInputSocket(n.Kind, sock)
			if prev, dup := seenCanon[canon]; dup {
				return &ShaderGraphError{
					Graph:  graphName,
					NodeID: n.ID,
					Socket: sock,
					Reason: fmt.Sprintf("duplicate inline input socket %q (aliases %q)", sock, prev),
				}
			}
			seenCanon[canon] = sock
			if !isNumericInputSocket(n.Kind, canon) {
				return &ShaderGraphError{
					Graph:  graphName,
					NodeID: n.ID,
					Socket: sock,
					Reason: fmt.Sprintf("inline numeric default is not allowed on non-numeric socket %q", sock),
				}
			}
			vals := n.Inputs[sock]
			if len(vals) < 1 || len(vals) > 4 {
				return &ShaderGraphError{
					Graph:  graphName,
					NodeID: n.ID,
					Socket: sock,
					Reason: fmt.Sprintf("inline input %q must have 1..4 numeric components, got %d", sock, len(vals)),
				}
			}
			for i, v := range vals {
				if !finite(v) {
					return &ShaderGraphError{
						Graph:  graphName,
						NodeID: n.ID,
						Socket: sock,
						Reason: fmt.Sprintf("inline input %q[%d] is not finite (%v)", sock, i, v),
					}
				}
			}
		}
	}
	return nil
}

func canonicalInputSocket(kind ShaderNodeKind, sock string) string {
	if kind == NodeOutputPBR && sock == SocketBaseColor {
		return SocketAlbedo
	}
	return sock
}

func isKnownInputSocket(kind ShaderNodeKind, sock string) bool {
	switch kind {
	case NodeConstFloat, NodeConstVec2, NodeConstVec3, NodeConstVec4, NodeConstColor, NodeConstBool, NodeConstMat4, NodeParam,
		NodeTime, NodeWorldPosition, NodeViewPosition, NodeObjectPosition, NodeGeneratedUV, NodeWorldNormal, NodeViewNormal, NodeUV, NodeVertexColor, NodeVertexAttribute, NodeObjectRandom, NodeCameraPosition, NodeViewDirection, NodeFrontFacing:
		return false
	case NodeAdd, NodeSub, NodeMul, NodeDiv, NodeMod, NodeMin, NodeMax, NodePow:
		return sock == "a" || sock == "b"
	case NodeStep:
		return sock == "edge" || sock == "x"
	case NodeAtan2:
		return sock == "y" || sock == "x"
	case NodeAbs, NodeNegate, NodeSaturate, NodeFloor, NodeCeil, NodeFract, NodeSqrt, NodeExp, NodeLog, NodeSign, NodeSin, NodeCos, NodeTan:
		return sock == "in"
	case NodeClamp:
		return sock == "in" || sock == "min" || sock == "max"
	case NodeSmoothstep:
		return sock == "edge0" || sock == "edge1" || sock == "x"
	case NodeMix:
		return sock == "a" || sock == "b" || sock == "t"
	case NodeRemap:
		return sock == "in" || sock == "inMin" || sock == "inMax" || sock == "outMin" || sock == "outMax"
	case NodeSplit, NodeSwizzle, NodeLength, NodeNormalize:
		return sock == "in"
	case NodeCombine:
		return sock == "x" || sock == "y" || sock == "z" || sock == "w" || sock == "xy" || sock == "xyz"
	case NodeDot, NodeCross, NodeDistance:
		return sock == "a" || sock == "b"
	case NodeReflect:
		return sock == "i" || sock == "n"
	case NodeTransformPoint:
		return sock == "matrix" || sock == "point"
	case NodeTransformDir:
		return sock == "matrix" || sock == "dir"
	case NodeFresnel:
		return sock == "normal" || sock == "viewDir" || sock == "power" || sock == "bias" || sock == "scale"
	case NodeNoise2D:
		return sock == "uv" || sock == "scale"
	case NodeNoise3D:
		return sock == "pos" || sock == "scale"
	case NodeFBM:
		return sock == "pos" || sock == "scale" || sock == "lacunarity" || sock == "gain"
	case NodeSampleTexture2D:
		return sock == "texture" || sock == "sampler" || sock == "uv" || sock == "lod"
	case NodeTriplanarSample:
		return sock == "texture" || sock == "sampler" || sock == "worldPos" || sock == "worldNormal" || sock == "scale" || sock == "sharpness"
	case NodeUVTransform:
		return sock == "uv" || sock == "offset" || sock == "scale" || sock == "rotation" || sock == "pivot"
	case NodeSelect:
		return sock == "cond" || sock == "true" || sock == "false"
	case NodeCompare:
		return sock == "a" || sock == "b"
	case NodeOutputPBR:
		switch sock {
		case SocketAlbedo, SocketBaseColor, SocketMetallic, SocketRoughness, SocketNormal, SocketEmissive, SocketOpacity, SocketClearcoat, SocketClearcoatRoughness, SocketAO, SocketVertexOffset:
			return true
		}
		return false
	case NodeOutputUnlit:
		switch sock {
		case SocketColorOut, SocketOpacity, SocketVertexOffset:
			return true
		}
		return false
	default:
		return false
	}
}

func isNumericInputSocket(kind ShaderNodeKind, canonicalSock string) bool {
	switch kind {
	case NodeSampleTexture2D, NodeTriplanarSample:
		return canonicalSock != "texture" && canonicalSock != "sampler"
	case NodeTransformPoint, NodeTransformDir:
		return canonicalSock != "matrix"
	case NodeSelect:
		return canonicalSock != "cond"
	default:
		return true
	}
}

func nodeInlineInput(n ShaderNode, canonicalSock string) (ShaderFloatList, bool) {
	if len(n.Inputs) == 0 {
		return nil, false
	}
	if vals, ok := n.Inputs[canonicalSock]; ok {
		return vals, true
	}
	if n.Kind == NodeOutputPBR && canonicalSock == SocketAlbedo {
		if vals, ok := n.Inputs[SocketBaseColor]; ok {
			return vals, true
		}
	}
	return nil, false
}

func (ag *analyzedGraph) inputEdgeType(nodeID, socket string) (ShaderSocketType, bool, error) {
	n := ag.nodesByID[nodeID]
	canon := canonicalInputSocket(n.Kind, socket)
	inMap := ag.incoming[nodeID]
	if inMap != nil {
		if e, ok := inMap[canon]; ok {
			outMap := ag.nodeOutTypes[e.FromNode]
			t, exists := outMap[e.FromSocket]
			if !exists {
				srcNode := ag.nodesByID[e.FromNode]
				return "", false, &ShaderGraphError{
					Graph:  ag.graph.Name,
					NodeID: e.FromNode,
					Socket: e.FromSocket,
					Reason: fmt.Sprintf("unknown output socket %q on %s node", e.FromSocket, srcNode.Kind),
				}
			}
			return t, true, nil
		}
	}
	// Check inline default numeric value on the node (honoring canonicalized aliases).
	if vals, ok := nodeInlineInput(n, canon); ok {
		return socketTypeForWidth(len(vals)), true, nil
	}
	return "", false, nil
}

func socketTypeForWidth(w int) ShaderSocketType {
	switch w {
	case 1:
		return SocketFloat
	case 2:
		return SocketVec2
	case 3:
		return SocketVec3
	case 4:
		return SocketVec4
	default:
		return ""
	}
}

// resolveNumericBroadcast combines two numeric types allowing exact equality or safe scalar broadcast (Float with any vector/color). Mixing distinct vector widths (e.g. Vec2 + Vec3) or non-numeric types returns an error.
func resolveNumericBroadcast(a, b ShaderSocketType) (ShaderSocketType, bool) {
	if !a.IsNumeric() || !b.IsNumeric() {
		return "", false
	}
	if a == b {
		return a, true
	}
	if a == SocketFloat {
		return b, true
	}
	if b == SocketFloat {
		return a, true
	}
	return "", false
}

func (ag *analyzedGraph) expectType(nodeID, socket string, got, want ShaderSocketType) error {
	if got != want {
		return &ShaderGraphError{
			Graph:  ag.graph.Name,
			NodeID: nodeID,
			Socket: socket,
			Reason: fmt.Sprintf("type mismatch: connected %s, expected %s", got, want),
		}
	}
	return nil
}

func (ag *analyzedGraph) expectColorOrVec3(nodeID, socket string, got ShaderSocketType) error {
	if got != SocketVec3 && got != SocketColor {
		return &ShaderGraphError{
			Graph:  ag.graph.Name,
			NodeID: nodeID,
			Socket: socket,
			Reason: fmt.Sprintf("type mismatch: connected %s, expected vec3 or color", got),
		}
	}
	return nil
}

func (ag *analyzedGraph) resolveNodeTypes(n ShaderNode) error {
	outs := make(map[string]ShaderSocketType)
	setColor := func() {
		outs[SocketOut] = SocketColor
		outs["rgb"] = SocketVec3
		outs["r"] = SocketFloat
		outs["g"] = SocketFloat
		outs["b"] = SocketFloat
		outs["a"] = SocketFloat
		ag.nodePrimaryType[n.ID] = SocketColor
	}
	setSingle := func(t ShaderSocketType) {
		if t == SocketColor {
			setColor()
			return
		}
		outs[SocketOut] = t
		ag.nodePrimaryType[n.ID] = t
	}
	setSampledTex := func() {
		outs[SocketOut] = SocketVec4
		outs["rgba"] = SocketVec4
		outs["color"] = SocketColor
		outs["rgb"] = SocketVec3
		outs["r"] = SocketFloat
		outs["g"] = SocketFloat
		outs["b"] = SocketFloat
		outs["a"] = SocketFloat
		ag.nodePrimaryType[n.ID] = SocketVec4
	}

	reqInput := func(sock string) (ShaderSocketType, error) {
		t, ok, err := ag.inputEdgeType(n.ID, sock)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", &ShaderGraphError{
				Graph:  ag.graph.Name,
				NodeID: n.ID,
				Socket: sock,
				Reason: fmt.Sprintf("missing required input %q on %s node", sock, n.Kind),
			}
		}
		return t, nil
	}
	optInput := func(sock string, want ShaderSocketType) (ShaderSocketType, bool, error) {
		t, ok, err := ag.inputEdgeType(n.ID, sock)
		if err != nil {
			return "", false, err
		}
		if !ok {
			return want, false, nil
		}
		if err := ag.expectType(n.ID, sock, t, want); err != nil {
			return "", false, err
		}
		return t, true, nil
	}

	switch n.Kind {
	case NodeConstFloat:
		setSingle(SocketFloat)
	case NodeConstVec2:
		setSingle(SocketVec2)
	case NodeConstVec3:
		setSingle(SocketVec3)
	case NodeConstVec4:
		setSingle(SocketVec4)
	case NodeConstColor:
		setColor()
	case NodeConstBool:
		setSingle(SocketBool)
	case NodeConstMat4:
		setSingle(SocketMat4)
	case NodeParam:
		p := ag.paramsByName[n.Param]
		if p.Type == SocketColor {
			setColor()
		} else {
			setSingle(p.Type)
		}

	case NodeTime, NodeObjectRandom:
		setSingle(SocketFloat)
	case NodeWorldPosition, NodeViewPosition, NodeObjectPosition, NodeGeneratedUV, NodeWorldNormal, NodeViewNormal, NodeCameraPosition, NodeViewDirection:
		setSingle(SocketVec3)
	case NodeUV:
		setSingle(SocketVec2)
	case NodeVertexColor:
		setColor()
	case NodeVertexAttribute:
		ot := n.OutputType
		if ot == "" {
			ot = SocketVec4
		}
		switch ot {
		case SocketFloat:
			setSingle(SocketFloat)
		case SocketVec2:
			outs[SocketOut] = SocketVec2
			outs["xy"] = SocketVec2
			outs["x"] = SocketFloat
			outs["y"] = SocketFloat
			outs["r"] = SocketFloat
			outs["g"] = SocketFloat
			ag.nodePrimaryType[n.ID] = SocketVec2
		case SocketVec3:
			outs[SocketOut] = SocketVec3
			outs["rgb"] = SocketVec3
			outs["xy"] = SocketVec2
			outs["x"] = SocketFloat
			outs["y"] = SocketFloat
			outs["z"] = SocketFloat
			outs["r"] = SocketFloat
			outs["g"] = SocketFloat
			outs["b"] = SocketFloat
			ag.nodePrimaryType[n.ID] = SocketVec3
		case SocketColor:
			setColor()
			outs["rgba"] = SocketVec4
			outs["xy"] = SocketVec2
			outs["x"] = SocketFloat
			outs["y"] = SocketFloat
			outs["z"] = SocketFloat
			outs["w"] = SocketFloat
		default: // SocketVec4
			outs[SocketOut] = SocketVec4
			outs["rgba"] = SocketVec4
			outs["color"] = SocketColor
			outs["rgb"] = SocketVec3
			outs["xy"] = SocketVec2
			outs["x"] = SocketFloat
			outs["y"] = SocketFloat
			outs["z"] = SocketFloat
			outs["w"] = SocketFloat
			outs["r"] = SocketFloat
			outs["g"] = SocketFloat
			outs["b"] = SocketFloat
			outs["a"] = SocketFloat
			ag.nodePrimaryType[n.ID] = SocketVec4
		}
	case NodeFrontFacing:
		setSingle(SocketBool)

	case NodeAdd, NodeSub, NodeMul, NodeDiv, NodeMod, NodeMin, NodeMax, NodePow:
		ta, err := reqInput("a")
		if err != nil {
			return err
		}
		tb, err := reqInput("b")
		if err != nil {
			return err
		}
		res, ok := resolveNumericBroadcast(ta, tb)
		if !ok {
			return &ShaderGraphError{
				Graph:  ag.graph.Name,
				NodeID: n.ID,
				Socket: "b",
				Reason: fmt.Sprintf("type mismatch on %s: incompatible operand types %s and %s", n.Kind, ta, tb),
			}
		}
		setSingle(res)

	case NodeStep:
		te, err := reqInput("edge")
		if err != nil {
			return err
		}
		tx, err := reqInput("x")
		if err != nil {
			return err
		}
		res, ok := resolveNumericBroadcast(te, tx)
		if !ok {
			return &ShaderGraphError{
				Graph:  ag.graph.Name,
				NodeID: n.ID,
				Socket: "x",
				Reason: fmt.Sprintf("type mismatch on step: incompatible operand types %s and %s", te, tx),
			}
		}
		setSingle(res)

	case NodeAtan2:
		ty, err := reqInput("y")
		if err != nil {
			return err
		}
		tx, err := reqInput("x")
		if err != nil {
			return err
		}
		res, ok := resolveNumericBroadcast(ty, tx)
		if !ok {
			return &ShaderGraphError{
				Graph:  ag.graph.Name,
				NodeID: n.ID,
				Socket: "x",
				Reason: fmt.Sprintf("type mismatch on atan2: incompatible operand types %s and %s", ty, tx),
			}
		}
		setSingle(res)

	case NodeAbs, NodeNegate, NodeSaturate, NodeFloor, NodeCeil, NodeFract, NodeSqrt, NodeExp, NodeLog, NodeSign, NodeSin, NodeCos, NodeTan:
		ti, err := reqInput("in")
		if err != nil {
			return err
		}
		if !ti.IsNumeric() {
			return &ShaderGraphError{
				Graph:  ag.graph.Name,
				NodeID: n.ID,
				Socket: "in",
				Reason: fmt.Sprintf("type mismatch on %s: expected numeric type, got %s", n.Kind, ti),
			}
		}
		setSingle(ti)

	case NodeClamp:
		ti, err := reqInput("in")
		if err != nil {
			return err
		}
		tmin, err := reqInput("min")
		if err != nil {
			return err
		}
		tmax, err := reqInput("max")
		if err != nil {
			return err
		}
		r1, ok := resolveNumericBroadcast(ti, tmin)
		if !ok {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "min", Reason: fmt.Sprintf("type mismatch on clamp: %s vs %s", ti, tmin)}
		}
		res, ok := resolveNumericBroadcast(r1, tmax)
		if !ok {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "max", Reason: fmt.Sprintf("type mismatch on clamp: %s vs %s", r1, tmax)}
		}
		setSingle(res)

	case NodeSmoothstep:
		te0, err := reqInput("edge0")
		if err != nil {
			return err
		}
		te1, err := reqInput("edge1")
		if err != nil {
			return err
		}
		tx, err := reqInput("x")
		if err != nil {
			return err
		}
		r1, ok := resolveNumericBroadcast(te0, te1)
		if !ok {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "edge1", Reason: fmt.Sprintf("type mismatch on smoothstep: %s vs %s", te0, te1)}
		}
		res, ok := resolveNumericBroadcast(r1, tx)
		if !ok {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "x", Reason: fmt.Sprintf("type mismatch on smoothstep: %s vs %s", r1, tx)}
		}
		setSingle(res)

	case NodeMix:
		ta, err := reqInput("a")
		if err != nil {
			return err
		}
		tb, err := reqInput("b")
		if err != nil {
			return err
		}
		tt, err := reqInput("t")
		if err != nil {
			return err
		}
		rab, ok := resolveNumericBroadcast(ta, tb)
		if !ok {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "b", Reason: fmt.Sprintf("type mismatch on mix: %s vs %s", ta, tb)}
		}
		res, ok := resolveNumericBroadcast(rab, tt)
		if !ok {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "t", Reason: fmt.Sprintf("type mismatch on mix: %s vs %s", rab, tt)}
		}
		setSingle(res)

	case NodeRemap:
		socks := []string{"in", "inMin", "inMax", "outMin", "outMax"}
		var acc ShaderSocketType
		for i, s := range socks {
			ts, err := reqInput(s)
			if err != nil {
				return err
			}
			if !ts.IsNumeric() {
				return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: s, Reason: fmt.Sprintf("type mismatch on remap: expected numeric, got %s", ts)}
			}
			if i == 0 {
				acc = ts
				continue
			}
			next, ok := resolveNumericBroadcast(acc, ts)
			if !ok {
				return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: s, Reason: fmt.Sprintf("type mismatch on remap: %s vs %s", acc, ts)}
			}
			acc = next
		}
		setSingle(acc)

	case NodeSplit:
		ti, err := reqInput("in")
		if err != nil {
			return err
		}
		if !ti.IsVector() {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "in", Reason: fmt.Sprintf("split requires vec2/vec3/vec4/color input, got %s", ti)}
		}
		w := ti.ComponentCount()
		outs["x"] = SocketFloat
		outs["r"] = SocketFloat
		outs["y"] = SocketFloat
		outs["g"] = SocketFloat
		outs["xy"] = SocketVec2
		if w >= 3 {
			outs["z"] = SocketFloat
			outs["b"] = SocketFloat
			outs["xyz"] = SocketVec3
			outs["rgb"] = SocketVec3
		}
		if w >= 4 {
			outs["w"] = SocketFloat
			outs["a"] = SocketFloat
		}
		ag.nodePrimaryType[n.ID] = ti

	case NodeCombine:
		hasX, hasY, hasZ, hasW, hasXY, hasXYZ := false, false, false, false, false, false
		if _, ok, err := optInput("x", SocketFloat); err != nil {
			return err
		} else {
			hasX = ok
		}
		if _, ok, err := optInput("y", SocketFloat); err != nil {
			return err
		} else {
			hasY = ok
		}
		if _, ok, err := optInput("z", SocketFloat); err != nil {
			return err
		} else {
			hasZ = ok
		}
		if _, ok, err := optInput("w", SocketFloat); err != nil {
			return err
		} else {
			hasW = ok
		}
		if _, ok, err := optInput("xy", SocketVec2); err != nil {
			return err
		} else {
			hasXY = ok
		}
		if _, ok, err := optInput("xyz", SocketVec3); err != nil {
			return err
		} else {
			hasXYZ = ok
		}
		if hasXY && (hasX || hasY) {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "xy", Reason: "combine cannot set xy alongside x or y"}
		}
		if hasXYZ && (hasX || hasY || hasZ || hasXY) {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "xyz", Reason: "combine cannot set xyz alongside x, y, z, or xy"}
		}
		outType := n.OutputType
		if outType == "" {
			switch {
			case hasW || hasXYZ:
				outType = SocketVec4
			case hasZ || hasXY:
				outType = SocketVec3
			case hasX || hasY:
				outType = SocketVec2
			default:
				outType = SocketVec3
			}
		}
		if outType == SocketVec2 && (hasZ || hasW || hasXYZ) {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Reason: "combine with outputType vec2 cannot accept z, w, or xyz inputs"}
		}
		if outType == SocketVec3 && hasW {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "w", Reason: "combine with outputType vec3 cannot accept w input"}
		}
		setSingle(outType)

	case NodeSwizzle:
		ti, err := reqInput("in")
		if err != nil {
			return err
		}
		if !ti.IsNumeric() {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "in", Reason: fmt.Sprintf("swizzle requires numeric input, got %s", ti)}
		}
		indices, err := parseSwizzle(n.Swizzle)
		if err != nil {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Reason: err.Error()}
		}
		width := ti.ComponentCount()
		for _, idx := range indices {
			if idx >= width {
				return &ShaderGraphError{
					Graph:  ag.graph.Name,
					NodeID: n.ID,
					Socket: "in",
					Reason: fmt.Sprintf("swizzle %q accesses component %d on %s (width %d)", n.Swizzle, idx, ti, width),
				}
			}
		}
		setSingle(socketTypeForWidth(len(indices)))

	case NodeDot, NodeDistance:
		ta, err := reqInput("a")
		if err != nil {
			return err
		}
		tb, err := reqInput("b")
		if err != nil {
			return err
		}
		if !ta.IsVector() || ta != tb {
			return &ShaderGraphError{
				Graph:  ag.graph.Name,
				NodeID: n.ID,
				Socket: "b",
				Reason: fmt.Sprintf("%s requires matching vector inputs, got %s and %s", n.Kind, ta, tb),
			}
		}
		setSingle(SocketFloat)

	case NodeCross:
		ta, err := reqInput("a")
		if err != nil {
			return err
		}
		if err := ag.expectType(n.ID, "a", ta, SocketVec3); err != nil {
			return err
		}
		tb, err := reqInput("b")
		if err != nil {
			return err
		}
		if err := ag.expectType(n.ID, "b", tb, SocketVec3); err != nil {
			return err
		}
		setSingle(SocketVec3)

	case NodeLength:
		ti, err := reqInput("in")
		if err != nil {
			return err
		}
		if !ti.IsVector() {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "in", Reason: fmt.Sprintf("length requires vector input, got %s", ti)}
		}
		setSingle(SocketFloat)

	case NodeNormalize:
		ti, err := reqInput("in")
		if err != nil {
			return err
		}
		if !ti.IsVector() {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "in", Reason: fmt.Sprintf("normalize requires vector input, got %s", ti)}
		}
		setSingle(ti)

	case NodeReflect:
		ti, err := reqInput("i")
		if err != nil {
			return err
		}
		tn, err := reqInput("n")
		if err != nil {
			return err
		}
		if !ti.IsVector() || ti != tn {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "n", Reason: fmt.Sprintf("reflect requires matching vector inputs, got %s and %s", ti, tn)}
		}
		setSingle(ti)

	case NodeTransformPoint:
		tm, err := reqInput("matrix")
		if err != nil {
			return err
		}
		if err := ag.expectType(n.ID, "matrix", tm, SocketMat4); err != nil {
			return err
		}
		tp, err := reqInput("point")
		if err != nil {
			return err
		}
		if err := ag.expectType(n.ID, "point", tp, SocketVec3); err != nil {
			return err
		}
		setSingle(SocketVec3)

	case NodeTransformDir:
		tm, err := reqInput("matrix")
		if err != nil {
			return err
		}
		if err := ag.expectType(n.ID, "matrix", tm, SocketMat4); err != nil {
			return err
		}
		td, err := reqInput("dir")
		if err != nil {
			return err
		}
		if err := ag.expectType(n.ID, "dir", td, SocketVec3); err != nil {
			return err
		}
		setSingle(SocketVec3)

	case NodeFresnel:
		if _, _, err := optInput("normal", SocketVec3); err != nil {
			return err
		}
		if _, _, err := optInput("viewDir", SocketVec3); err != nil {
			return err
		}
		if _, _, err := optInput("power", SocketFloat); err != nil {
			return err
		}
		if _, _, err := optInput("bias", SocketFloat); err != nil {
			return err
		}
		if _, _, err := optInput("scale", SocketFloat); err != nil {
			return err
		}
		setSingle(SocketFloat)

	case NodeNoise2D:
		tuv, err := reqInput("uv")
		if err != nil {
			return err
		}
		if err := ag.expectType(n.ID, "uv", tuv, SocketVec2); err != nil {
			return err
		}
		if _, _, err := optInput("scale", SocketFloat); err != nil {
			return err
		}
		setSingle(SocketFloat)

	case NodeNoise3D:
		tp, err := reqInput("pos")
		if err != nil {
			return err
		}
		if err := ag.expectType(n.ID, "pos", tp, SocketVec3); err != nil {
			return err
		}
		if _, _, err := optInput("scale", SocketFloat); err != nil {
			return err
		}
		setSingle(SocketFloat)

	case NodeFBM:
		tp, err := reqInput("pos")
		if err != nil {
			return err
		}
		if tp != SocketVec2 && tp != SocketVec3 {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Socket: "pos", Reason: fmt.Sprintf("fbm pos requires vec2 or vec3, got %s", tp)}
		}
		if tp == SocketVec3 && n.NoiseKind == NoiseSimplex {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Reason: "3D fbm supports noiseKind value or gradient, not simplex"}
		}
		if _, _, err := optInput("scale", SocketFloat); err != nil {
			return err
		}
		if _, _, err := optInput("lacunarity", SocketFloat); err != nil {
			return err
		}
		if _, _, err := optInput("gain", SocketFloat); err != nil {
			return err
		}
		setSingle(SocketFloat)
		ag.nodePrimaryType[n.ID] = tp // remember 2D vs 3D input dimension for codegen

	case NodeSampleTexture2D:
		if err := ag.validateTextureAndSamplerInputs(n.ID); err != nil {
			return err
		}
		if _, _, err := optInput("uv", SocketVec2); err != nil {
			return err
		}
		if _, _, err := optInput("lod", SocketFloat); err != nil {
			return err
		}
		setSampledTex()

	case NodeTriplanarSample:
		if err := ag.validateTextureAndSamplerInputs(n.ID); err != nil {
			return err
		}
		if _, _, err := optInput("worldPos", SocketVec3); err != nil {
			return err
		}
		if _, _, err := optInput("worldNormal", SocketVec3); err != nil {
			return err
		}
		if _, _, err := optInput("scale", SocketFloat); err != nil {
			return err
		}
		if _, _, err := optInput("sharpness", SocketFloat); err != nil {
			return err
		}
		setSampledTex()

	case NodeUVTransform:
		if _, _, err := optInput("uv", SocketVec2); err != nil {
			return err
		}
		if _, _, err := optInput("offset", SocketVec2); err != nil {
			return err
		}
		if _, _, err := optInput("scale", SocketVec2); err != nil {
			return err
		}
		if _, _, err := optInput("rotation", SocketFloat); err != nil {
			return err
		}
		if _, _, err := optInput("pivot", SocketVec2); err != nil {
			return err
		}
		setSingle(SocketVec2)

	case NodeSelect:
		tc, err := reqInput("cond")
		if err != nil {
			return err
		}
		if err := ag.expectType(n.ID, "cond", tc, SocketBool); err != nil {
			return err
		}
		tt, err := reqInput("true")
		if err != nil {
			return err
		}
		tf, err := reqInput("false")
		if err != nil {
			return err
		}
		if tt == SocketTexture2D || tt == SocketSampler || tf == SocketTexture2D || tf == SocketSampler {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: n.ID, Reason: "select cannot operate on texture2d or sampler sockets"}
		}
		if tt != tf {
			return &ShaderGraphError{
				Graph:  ag.graph.Name,
				NodeID: n.ID,
				Socket: "false",
				Reason: fmt.Sprintf("select branches must have identical types, got %s and %s", tt, tf),
			}
		}
		if tt == SocketColor {
			setColor()
		} else {
			setSingle(tt)
		}

	case NodeCompare:
		ta, err := reqInput("a")
		if err != nil {
			return err
		}
		tb, err := reqInput("b")
		if err != nil {
			return err
		}
		if ta == SocketFloat && tb == SocketFloat {
			setSingle(SocketBool)
		} else if ta == SocketBool && tb == SocketBool && (n.CompareOp == CompareEqual || n.CompareOp == CompareNotEqual) {
			setSingle(SocketBool)
		} else {
			return &ShaderGraphError{
				Graph:  ag.graph.Name,
				NodeID: n.ID,
				Socket: "b",
				Reason: fmt.Sprintf("compare %q requires matching float operands (or bool for == / !=), got %s and %s", n.CompareOp, ta, tb),
			}
		}

	case NodeOutputPBR:
		if t, ok, err := ag.inputEdgeType(n.ID, SocketAlbedo); err != nil {
			return err
		} else if ok {
			if err := ag.expectColorOrVec3(n.ID, SocketAlbedo, t); err != nil {
				return err
			}
		}
		if t, ok, err := ag.inputEdgeType(n.ID, SocketEmissive); err != nil {
			return err
		} else if ok {
			if err := ag.expectColorOrVec3(n.ID, SocketEmissive, t); err != nil {
				return err
			}
		}
		for _, fs := range []string{SocketMetallic, SocketRoughness, SocketOpacity, SocketClearcoat, SocketClearcoatRoughness, SocketAO} {
			if _, _, err := optInput(fs, SocketFloat); err != nil {
				return err
			}
		}
		if _, _, err := optInput(SocketNormal, SocketVec3); err != nil {
			return err
		}
		if _, _, err := optInput(SocketVertexOffset, SocketVec3); err != nil {
			return err
		}

	case NodeOutputUnlit:
		if t, ok, err := ag.inputEdgeType(n.ID, SocketColorOut); err != nil {
			return err
		} else if ok {
			if err := ag.expectColorOrVec3(n.ID, SocketColorOut, t); err != nil {
				return err
			}
		}
		if _, _, err := optInput(SocketOpacity, SocketFloat); err != nil {
			return err
		}
		if _, _, err := optInput(SocketVertexOffset, SocketVec3); err != nil {
			return err
		}
	}

	ag.nodeOutTypes[n.ID] = outs
	return nil
}

func (ag *analyzedGraph) validateTextureAndSamplerInputs(nodeID string) error {
	inMap := ag.incoming[nodeID]
	texEdge, hasTex := inMap["texture"]
	if !hasTex {
		return &ShaderGraphError{
			Graph:  ag.graph.Name,
			NodeID: nodeID,
			Socket: "texture",
			Reason: "missing required texture2d parameter connection",
		}
	}
	texSrc := ag.nodesByID[texEdge.FromNode]
	texType, ok := ag.nodeOutTypes[texEdge.FromNode][texEdge.FromSocket]
	if !ok {
		return &ShaderGraphError{Graph: ag.graph.Name, NodeID: texEdge.FromNode, Socket: texEdge.FromSocket, Reason: "unknown output socket"}
	}
	if texType != SocketTexture2D || texSrc.Kind != NodeParam {
		return &ShaderGraphError{
			Graph:  ag.graph.Name,
			NodeID: nodeID,
			Socket: "texture",
			Reason: fmt.Sprintf("texture input must connect directly to a texture2d param node, got %s (%s)", texType, texSrc.Kind),
		}
	}
	if sampEdge, hasSamp := inMap["sampler"]; hasSamp {
		sampSrc := ag.nodesByID[sampEdge.FromNode]
		sampType, ok := ag.nodeOutTypes[sampEdge.FromNode][sampEdge.FromSocket]
		if !ok {
			return &ShaderGraphError{Graph: ag.graph.Name, NodeID: sampEdge.FromNode, Socket: sampEdge.FromSocket, Reason: "unknown output socket"}
		}
		if sampType != SocketSampler || sampSrc.Kind != NodeParam {
			return &ShaderGraphError{
				Graph:  ag.graph.Name,
				NodeID: nodeID,
				Socket: "sampler",
				Reason: fmt.Sprintf("sampler input must connect directly to a sampler param node, got %s (%s)", sampType, sampSrc.Kind),
			}
		}
	}
	return nil
}

func (ag *analyzedGraph) analyzeStages() error {
	vertexSet := make(map[string]bool)
	fragmentSet := make(map[string]bool)

	var mark func(id string, dst map[string]bool)
	mark = func(id string, dst map[string]bool) {
		if dst[id] {
			return
		}
		dst[id] = true
		for _, e := range ag.incoming[id] {
			mark(e.FromNode, dst)
		}
	}

	outIn := ag.incoming[ag.outputID]
	for sock, e := range outIn {
		if sock == SocketVertexOffset {
			mark(e.FromNode, vertexSet)
		} else {
			mark(e.FromNode, fragmentSet)
		}
	}

	// Preserve deterministic topological order for each stage and validate stage-only nodes.
	attrSet := make(map[string]bool)
	for _, id := range ag.topoOrder {
		if id == ag.outputID {
			continue
		}
		n := ag.nodesByID[id]
		if vertexSet[id] {
			if n.Kind == NodeFrontFacing {
				return &ShaderGraphError{
					Graph:  ag.graph.Name,
					NodeID: id,
					Reason: "frontFacing is fragment-only and cannot feed vertexOffset",
				}
			}
			ag.vertexNodes = append(ag.vertexNodes, id)
			ag.recordTextureStageUsage(n, sgStageVertex)
			if n.Kind == NodeGeneratedUV {
				ag.usesGeneratedUV = true
			}
			if n.Kind == NodeVertexAttribute {
				attrSet[n.Attribute] = true
			}
		}
		if fragmentSet[id] {
			ag.fragmentNodes = append(ag.fragmentNodes, id)
			ag.recordTextureStageUsage(n, sgStageFragment)
			if n.Kind == NodeObjectPosition {
				ag.fragUsesObjectPos = true
			}
			if n.Kind == NodeGeneratedUV {
				ag.usesGeneratedUV = true
				ag.fragUsesGeneratedUV = true
			}
			if n.Kind == NodeVertexAttribute {
				attrSet[n.Attribute] = true
				ag.fragVertexAttrs[n.Attribute] = true
			}
		}
	}
	if len(attrSet) > 0 {
		ag.vertexAttrs = make([]string, 0, len(attrSet))
		for name := range attrSet {
			ag.vertexAttrs = append(ag.vertexAttrs, name)
		}
		slices.Sort(ag.vertexAttrs)
		if len(ag.vertexAttrs) > MaxShaderGraphVertexAttrs {
			return &ShaderGraphError{
				Graph:  ag.graph.Name,
				Reason: fmt.Sprintf("graph references %d distinct vertex attributes, exceeding limit %d", len(ag.vertexAttrs), MaxShaderGraphVertexAttrs),
			}
		}
		for i, name := range ag.vertexAttrs {
			ag.vertexAttrIndex[name] = i
		}
	}
	// Also ensure total samplers (declared + implicit default sampler) fit within MaxShaderGraphSamplers.
	sampCount := 0
	for _, p := range ag.graph.Params {
		if p.Type == SocketSampler {
			sampCount++
		}
	}
	if ag.usesDefSmp != 0 && sampCount+1 > MaxShaderGraphSamplers {
		return &ShaderGraphError{
			Graph:  ag.graph.Name,
			Reason: fmt.Sprintf("graph uses %d samplers plus the implicit default sampler, exceeding limit %d", sampCount, MaxShaderGraphSamplers),
		}
	}
	return nil
}

func (ag *analyzedGraph) recordTextureStageUsage(n ShaderNode, stage uint8) {
	if n.Kind != NodeSampleTexture2D && n.Kind != NodeTriplanarSample {
		return
	}
	inMap := ag.incoming[n.ID]
	if te, ok := inMap["texture"]; ok {
		texParam := ag.nodesByID[te.FromNode].Param
		ag.texStage[texParam] |= stage
	}
	if se, ok := inMap["sampler"]; ok {
		sampParam := ag.nodesByID[se.FromNode].Param
		ag.sampStage[sampParam] |= stage
	} else {
		ag.usesDefSmp |= stage
	}
}

func parseSwizzle(s string) ([]int, error) {
	if len(s) < 1 || len(s) > 4 {
		return nil, fmt.Errorf("swizzle %q must have 1..4 components", s)
	}
	out := make([]int, len(s))
	useXYZW := false
	useRGBA := false
	for i := range len(s) {
		switch s[i] {
		case 'x':
			out[i] = 0
			useXYZW = true
		case 'y':
			out[i] = 1
			useXYZW = true
		case 'z':
			out[i] = 2
			useXYZW = true
		case 'w':
			out[i] = 3
			useXYZW = true
		case 'r':
			out[i] = 0
			useRGBA = true
		case 'g':
			out[i] = 1
			useRGBA = true
		case 'b':
			out[i] = 2
			useRGBA = true
		case 'a':
			out[i] = 3
			useRGBA = true
		default:
			return nil, fmt.Errorf("swizzle %q contains invalid component %q", s, s[i])
		}
	}
	if useXYZW && useRGBA {
		return nil, fmt.Errorf("swizzle %q mixes xyzw and rgba sets", s)
	}
	return out, nil
}

func isValidWGSLIdentifier(name string) bool {
	if name == "" || name == "_" || strings.HasPrefix(name, "__") {
		return false
	}
	for i := range len(name) {
		c := name[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isAlpha {
			return false
		}
		if !isAlpha && !isDigit {
			return false
		}
	}
	return !wgslReservedWord(name)
}

func wgslReservedWord(s string) bool {
	switch s {
	case "alias", "bool", "break", "case", "const", "const_assert", "continue", "continuing", "default",
		"diagnostic", "discard", "else", "enable", "f16", "f32", "false", "fn", "for", "i32", "if",
		"let", "loop", "mat2x2", "mat2x3", "mat2x4", "mat3x2", "mat3x3", "mat3x4", "mat4x2", "mat4x3",
		"mat4x4", "override", "requires", "return", "sampler", "sampler_comparison", "struct", "switch",
		"texture_2d", "texture_cube", "true", "u32", "var", "vec2", "vec3", "vec4", "while":
		return true
	default:
		return false
	}
}

// ShaderGraphObjectRandom returns a deterministic value in [0, 1) derived from an object identifier for [NodeObjectRandom], matching across the rasterizer and CPU path tracer.
func ShaderGraphObjectRandom(id string) float32 {
	if id == "" {
		return 0
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(id))
	// Use top 24 bits for an exact IEEE-754 float32 in [0, 1).
	return float32(h.Sum64()>>40) / float32(1<<24)
}

// ExtractMeshVertexAttribute reads the named per-vertex attribute at vertexIdx from m as a 4-component vector, matching both GPU vertex attribute packing ([PackMeshVertexAttributes]) and CPU evaluation.
//
// Recognized standard names:
//   - "COLOR_0", "color": LinearColors (or Colors decoded from sRGB to linear), defaulting to (1, 1, 1, 1).
//   - "COLOR_<k>" (k >= 1): ExtraColors[k-1], defaulting to (1, 1, 1, 1).
//   - "TEXCOORD_0", "uv", "UV", "UV0": UVs as (u, v, 0, 1), defaulting to (0, 0, 0, 1).
//   - "TEXCOORD_1", "uv2", "UV2": UV2s as (u, v, 0, 1), defaulting to (0, 0, 0, 1).
//   - "TEXCOORD_<k>" (k >= 2): ExtraUVs[k-2] as (u, v, 0, 1), defaulting to (0, 0, 0, 1).
//   - "TANGENT", "tangent": Tangents as (tx, ty, tz, sign), defaulting to (1, 0, 0, 1).
//   - Any other name: m.Custom[name] (padding missing components with 0 for Y/Z and 1 for W), defaulting to (0, 0, 0, 1).
func ExtractMeshVertexAttribute(m *Mesh, vertexIdx int, name string) math3d.Vec4 {
	if m == nil || vertexIdx < 0 || vertexIdx >= len(m.Positions) {
		return defaultVertexAttrValue(name)
	}
	switch name {
	case "TANGENT", "tangent":
		if vertexIdx < len(m.Tangents) {
			return m.Tangents[vertexIdx]
		}
		return math3d.Vec4{X: 1, W: 1}
	case "COLOR_0", "color":
		if vertexIdx < len(m.LinearColors) {
			return m.LinearColors[vertexIdx]
		}
		if vertexIdx < len(m.Colors) {
			rgba := colorToVec4(m.Colors[vertexIdx])
			return math3d.Vec4{
				X: SRGBToLinearChannel(rgba.X),
				Y: SRGBToLinearChannel(rgba.Y),
				Z: SRGBToLinearChannel(rgba.Z),
				W: rgba.W,
			}
		}
		return math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	case "TEXCOORD_0", "uv", "UV", "UV0":
		if vertexIdx < len(m.UVs) {
			uv := m.UVs[vertexIdx]
			return math3d.Vec4{X: uv.X, Y: uv.Y, Z: 0, W: 1}
		}
		return math3d.Vec4{W: 1}
	case "TEXCOORD_1", "uv2", "UV2":
		if vertexIdx < len(m.UV2s) {
			uv := m.UV2s[vertexIdx]
			return math3d.Vec4{X: uv.X, Y: uv.Y, Z: 0, W: 1}
		}
		return math3d.Vec4{W: 1}
	}
	if strings.HasPrefix(name, "COLOR_") {
		if idx, err := strconv.Atoi(strings.TrimPrefix(name, "COLOR_")); err == nil && idx >= 1 {
			if idx-1 < len(m.ExtraColors) && vertexIdx < len(m.ExtraColors[idx-1]) {
				return m.ExtraColors[idx-1][vertexIdx]
			}
			return math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
		}
	}
	if strings.HasPrefix(name, "TEXCOORD_") {
		if idx, err := strconv.Atoi(strings.TrimPrefix(name, "TEXCOORD_")); err == nil && idx >= 2 {
			if idx-2 < len(m.ExtraUVs) && vertexIdx < len(m.ExtraUVs[idx-2]) {
				uv := m.ExtraUVs[idx-2][vertexIdx]
				return math3d.Vec4{X: uv.X, Y: uv.Y, Z: 0, W: 1}
			}
			return math3d.Vec4{W: 1}
		}
	}
	if attr, ok := m.Custom[name]; ok && attr.Components >= 1 && attr.Components <= 4 {
		base := vertexIdx * attr.Components
		if base+attr.Components <= len(attr.Data) {
			out := math3d.Vec4{W: 1}
			out.X = attr.Data[base]
			if attr.Components >= 2 {
				out.Y = attr.Data[base+1]
			}
			if attr.Components >= 3 {
				out.Z = attr.Data[base+2]
			}
			if attr.Components >= 4 {
				out.W = attr.Data[base+3]
			}
			return out
		}
	}
	return defaultVertexAttrValue(name)
}

func defaultVertexAttrValue(name string) math3d.Vec4 {
	if name == "color" || strings.HasPrefix(name, "COLOR_") {
		return math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	}
	if name == "TANGENT" || name == "tangent" {
		return math3d.Vec4{X: 1, W: 1}
	}
	return math3d.Vec4{W: 1}
}

// ShaderGraphVertexAttrLayout returns the secondary vertex buffer layout (slot 1, @location(4..4+len(names)-1)) for a [NodeMaterial] compiled with [ShaderGraphCompileOptions.ExtraVertexAttributes] and the given sorted attribute names.
func ShaderGraphVertexAttrLayout(names []string) gpu.VertexBufferLayout {
	attrs := make([]gpu.VertexAttribute, len(names))
	for i := range names {
		attrs[i] = gpu.VertexAttribute{
			Format:   gpu.VertexFloat32x4,
			Offset:   uint64(i * 16),
			Location: uint32(4 + i),
		}
	}
	return gpu.VertexBufferLayout{
		Stride:     uint64(len(names) * 16),
		StepMode:   gpu.StepVertex,
		Attributes: attrs,
	}
}

// PackMeshVertexAttributes packs the named per-vertex attributes of m in order as interleaved float32x4 values matching [ShaderGraphVertexAttrLayout] for upload to a secondary GPU vertex buffer (slot 1).
func PackMeshVertexAttributes(m Mesh, names []string) []byte {
	if len(names) == 0 || len(m.Positions) == 0 {
		return nil
	}
	stride := len(names) * 16
	buf := make([]byte, len(m.Positions)*stride)
	for vi := range m.Positions {
		base := vi * stride
		for ai, name := range names {
			v := ExtractMeshVertexAttribute(&m, vi, name)
			off := base + ai*16
			binary.LittleEndian.PutUint32(buf[off+0:], math.Float32bits(v.X))
			binary.LittleEndian.PutUint32(buf[off+4:], math.Float32bits(v.Y))
			binary.LittleEndian.PutUint32(buf[off+8:], math.Float32bits(v.Z))
			binary.LittleEndian.PutUint32(buf[off+12:], math.Float32bits(v.W))
		}
	}
	return buf
}
