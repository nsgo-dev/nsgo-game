package render3d

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"go.yaml.in/yaml/v3"
)

const (
	// LightmapSidecarVersion is the baked scene lightmap sidecar YAML schema version this package reads and writes.
	LightmapSidecarVersion = 1

	// LightmapSidecarSchemaURL is where the JSON Schema of version 1 baked lightmap sidecar YAML files is published.
	LightmapSidecarSchemaURL = "https://nsgo.games/schemas/lightmaps.v1.json"

	// LightmapSidecarSchemaComment is the first line [EncodeLightmapSidecar] writes so YAML editors and AI tools validate and complete baked lightmap sidecar files.
	LightmapSidecarSchemaComment = "# yaml-language-server: $schema=" + LightmapSidecarSchemaURL

	// LightmapSidecarSuffix is the suffix used for baked scene lightmap sidecar files beside a scene (for example "scenes/level.lightmaps.yaml").
	LightmapSidecarSuffix = ".lightmaps.yaml"

	// MaxShadowmaskChannels is the maximum number of mixed lights packed into one RGBA8 shadowmask atlas (R, G, B, A).
	MaxShadowmaskChannels = 4
)

// LightmapSidecarPath returns the default slash-separated lightmap sidecar path beside scenePath
// (for example "scenes/level.scene.yaml" -> "scenes/level.lightmaps.yaml").
func LightmapSidecarPath(scenePath string) string {
	dir := path.Dir(scenePath)
	base := path.Base(scenePath)
	if base == "" || base == "." || base == "/" {
		return "scene" + LightmapSidecarSuffix
	}
	lower := strings.ToLower(base)
	stem := base
	for _, suf := range []string{".scene.yaml", ".scene.yml", ".yaml", ".yml"} {
		if strings.HasSuffix(lower, suf) {
			stem = base[:len(base)-len(suf)]
			break
		}
	}
	if stem == "" {
		stem = "scene"
	}
	if dir == "." {
		return stem + LightmapSidecarSuffix
	}
	return path.Join(dir, stem+LightmapSidecarSuffix)
}

// LightmapVec2 is a 2-component float32 vector serialized in compact single-line flow style [x, y]
// in baked lightmap sidecar YAML files.
type LightmapVec2 [2]float32

// MarshalYAML encodes v in compact single-line flow style [x, y], normalizing -0 to 0.
func (v LightmapVec2) MarshalYAML() (any, error) {
	return probeFlowNode([]float32{cleanZero32(v[0]), cleanZero32(v[1])})
}

// LightmapUV2SourceKind selects where a lightmapped object's secondary UV2 coordinates come from.
type LightmapUV2SourceKind string

const (
	// LightmapUV2TexCoord1 reads UV2 from the model's existing glTF TEXCOORD_1 attribute.
	LightmapUV2TexCoord1 LightmapUV2SourceKind = "texcoord1"
	// LightmapUV2Bin reads generated little-endian float32x2 UV2 coordinates from a glTF-style .bin buffer file.
	LightmapUV2Bin LightmapUV2SourceKind = "bin"
)

// LightmapAtlasDoc describes one baked lightmap atlas image written beside a scene.
type LightmapAtlasDoc struct {
	// ID uniquely identifies this atlas within the sidecar (for example "atlas0").
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Path is the slash-separated path from the project root to the atlas image (PNG for rgbm/rgbd/srgb/linear, or .hdr for Radiance HDR).
	Path string `yaml:"path" schema:"required,minLength=1"`
	// DirectionalPath is an optional slash-separated path from the project root to the companion L1 SH directional atlas PNG when directional lightmaps were baked.
	DirectionalPath string `yaml:"directionalPath,omitempty"`
	// ShadowmaskPath is an optional slash-separated path from the project root to the companion 4-channel linear RGBA8 shadowmask atlas PNG when mixed lights were baked.
	ShadowmaskPath string `yaml:"shadowmaskPath,omitempty"`
	// ShadowmaskLights lists up to 4 scene light object IDs assigned to the R, G, B, and A channels of ShadowmaskPath in order.
	ShadowmaskLights []string `yaml:"shadowmaskLights,omitempty" schema:"maxItems=4"`
	// Width is the atlas width in texels (must be positive).
	Width int `yaml:"width" schema:"required,minimum=1"`
	// Height is the atlas height in texels (must be positive).
	Height int `yaml:"height" schema:"required,minimum=1"`
	// Encoding specifies how texels store linear irradiance: "rgbm", "hdr", "linear", "srgb", or "rgbd".
	Encoding string `yaml:"encoding" schema:"required,enum=rgbm|hdr|linear|srgb|rgbd"`
	// RGBMMaxRange is the HDR peak scale for "rgbm" atlases; 0 defaults to DefaultRGBMMaxRange (8.0).
	RGBMMaxRange float32 `yaml:"rgbmMaxRange,omitempty" schema:"minimum=0"`
}

// LightmapUV2Doc describes where a baked object's secondary lightmap UV coordinates are stored.
type LightmapUV2Doc struct {
	// Source selects "texcoord1" (the model's TEXCOORD_1) or "bin" (a generated float32x2 binary buffer).
	Source LightmapUV2SourceKind `yaml:"source" schema:"required,enum=texcoord1|bin"`
	// Buffer is the slash-separated path from the project root to the little-endian float32x2 .bin file when Source is "bin".
	Buffer string `yaml:"buffer,omitempty"`
	// ByteOffset is the byte offset of this entry's UV2 slice inside Buffer (a non-negative multiple of 8).
	ByteOffset int `yaml:"byteOffset,omitempty" schema:"minimum=0"`
	// VertexCount is the number of float32x2 UV2 coordinates stored at ByteOffset when Source is "bin".
	VertexCount int `yaml:"vertexCount,omitempty" schema:"minimum=0"`
	// PerCorner reports that the generated UV2 entries correspond 1:1 to triangle corners (expanded from an indexed mesh along UV chart seams) rather than original mesh vertices.
	PerCorner bool `yaml:"perCorner,omitempty"`
}

// LightmapObjectDoc binds one static scene object (or one part of a multi-part object) to its baked lightmap region and UV2 source.
type LightmapObjectDoc struct {
	// Object is the scene object ID (for example "room" or "wall_north").
	Object string `yaml:"object" schema:"required,minLength=1"`
	// Part is the 0-based part index within the object's drawables/parts when an object draws more than one part; 0 for the first or only part.
	Part int `yaml:"part,omitempty" schema:"minimum=0"`
	// Atlas is the ID of an entry in LightmapSidecarDoc.Atlases.
	Atlas string `yaml:"atlas" schema:"required,minLength=1"`
	// Scale scales UV2 into the atlas sub-rectangle (uv * scale + offset); both components must be finite and positive.
	Scale LightmapVec2 `yaml:"scale" schema:"required"`
	// Offset offsets scaled UV2 into the atlas sub-rectangle; both components must be finite.
	Offset LightmapVec2 `yaml:"offset" schema:"required"`
	// Intensity scales decoded irradiance when drawing; must be finite and non-negative.
	Intensity float32 `yaml:"intensity" schema:"required,minimum=0"`
	// Encoding optionally overrides the atlas encoding ("rgbm", "hdr", "linear", "srgb", "rgbd"); empty inherits the atlas encoding.
	Encoding string `yaml:"encoding,omitempty" schema:"enum=rgbm|hdr|linear|srgb|rgbd"`
	// UV2 specifies whether lightmap coordinates come from the model's TEXCOORD_1 or a generated .bin buffer.
	UV2 LightmapUV2Doc `yaml:"uv2" schema:"required"`
}

// LightmapSidecarDoc is the versioned YAML sidecar (<scene>.lightmaps.yaml) written by
// `game bake lightmaps` and read at runtime by scenemodel and validated by `game check`.
type LightmapSidecarDoc struct {
	// Version is the schema version; it must be LightmapSidecarVersion (1).
	Version int `yaml:"version" schema:"required"`
	// SceneHash is the deterministic digest of the scene's lighting-relevant state when baked, checked by `game check` to detect stale lightmaps.
	SceneHash string `yaml:"sceneHash" schema:"required,minLength=1"`
	// Directional reports whether companion directional (L1 SH) atlases were baked alongside the irradiance atlases.
	Directional bool `yaml:"directional,omitempty"`
	// ProbeGrid is an optional slash-separated path from the project root to a baked LightProbeGrid YAML file (*.probes.yaml) generated for dynamic objects.
	ProbeGrid string `yaml:"probeGrid,omitempty"`
	// Atlases lists the baked lightmap atlas files referenced by Objects.
	Atlases []LightmapAtlasDoc `yaml:"atlases" schema:"required"`
	// Objects lists the per-object baked lightmap bindings in deterministic order.
	Objects []LightmapObjectDoc `yaml:"objects" schema:"required"`
}

// ParseSidecarLightmapEncoding parses a sidecar encoding string ("rgbm", "hdr", "linear", "srgb", "rgbd")
// into a runtime [LightmapEncoding] ("hdr" maps to [LightmapLinear] for RGBA16F HDR upload).
func ParseSidecarLightmapEncoding(s string) (LightmapEncoding, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "hdr", "linear":
		return LightmapLinear, nil
	case "srgb":
		return LightmapSRGB, nil
	case "rgbm":
		return LightmapRGBM, nil
	case "rgbd":
		return LightmapRGBD, nil
	default:
		return LightmapLinear, fmt.Errorf("%w: unknown sidecar lightmap encoding %q", ErrInvalidLightmap, s)
	}
}

func validSidecarEncoding(s string) bool {
	switch s {
	case "rgbm", "hdr", "linear", "srgb", "rgbd":
		return true
	default:
		return false
	}
}

const maxSidecarAtlasDim = 16384

func validSidecarProjectPath(p string) bool {
	return p != "" && p != "." && fs.ValidPath(p) && !strings.ContainsRune(p, '\\')
}

// ValidateLightmapSidecarDoc validates d against the version 1 baked lightmap sidecar schema.
// Every error wraps [ErrInvalidLightmap].
func ValidateLightmapSidecarDoc(d *LightmapSidecarDoc) error {
	if d == nil {
		return loaderr.Errorf("", "pass a non-nil *render3d.LightmapSidecarDoc to ValidateLightmapSidecarDoc", "%w: nil lightmap sidecar document", ErrInvalidLightmap)
	}
	if d.Version != LightmapSidecarVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the lightmap sidecar file", LightmapSidecarVersion), "%w: unsupported lightmap sidecar version %d (want %d)", ErrInvalidLightmap, d.Version, LightmapSidecarVersion)
	}
	if strings.TrimSpace(d.SceneHash) == "" {
		return loaderr.Errorf("sceneHash", "set sceneHash to the baked scene digest (or rebake with game bake lightmaps)", "%w: lightmap sidecar sceneHash is required", ErrInvalidLightmap)
	}
	if d.ProbeGrid != "" && !validSidecarProjectPath(d.ProbeGrid) {
		return loaderr.Errorf("probeGrid", "set probeGrid to a slash-separated path relative to the project root", "%w: invalid probeGrid path %q", ErrInvalidLightmap, d.ProbeGrid)
	}
	atlasIDs := make(map[string]bool, len(d.Atlases))
	for i, a := range d.Atlases {
		prefix := fmt.Sprintf("atlases[%d]", i)
		if strings.TrimSpace(a.ID) == "" {
			return loaderr.Errorf(prefix+".id", "set a non-empty unique id for each atlas", "%w: atlas %d id is empty", ErrInvalidLightmap, i)
		}
		if atlasIDs[a.ID] {
			return loaderr.Errorf(prefix+".id", "give each atlas a unique id", "%w: duplicate atlas id %q", ErrInvalidLightmap, a.ID)
		}
		atlasIDs[a.ID] = true
		if !validSidecarProjectPath(a.Path) {
			return loaderr.Errorf(prefix+".path", "set path to a slash-separated path relative to the project root", "%w: atlas %q has invalid path %q", ErrInvalidLightmap, a.ID, a.Path)
		}
		if a.DirectionalPath != "" && !validSidecarProjectPath(a.DirectionalPath) {
			return loaderr.Errorf(prefix+".directionalPath", "set directionalPath to a slash-separated path relative to the project root", "%w: atlas %q has invalid directionalPath %q", ErrInvalidLightmap, a.ID, a.DirectionalPath)
		}
		if a.ShadowmaskPath != "" && !validSidecarProjectPath(a.ShadowmaskPath) {
			return loaderr.Errorf(prefix+".shadowmaskPath", "set shadowmaskPath to a slash-separated path relative to the project root", "%w: atlas %q has invalid shadowmaskPath %q", ErrInvalidLightmap, a.ID, a.ShadowmaskPath)
		}
		if len(a.ShadowmaskLights) > MaxShadowmaskChannels {
			return loaderr.Errorf(prefix+".shadowmaskLights", fmt.Sprintf("list at most %d mixed light IDs in shadowmaskLights (R, G, B, A channels)", MaxShadowmaskChannels), "%w: atlas %q has %d shadowmaskLights (max %d)", ErrInvalidLightmap, a.ID, len(a.ShadowmaskLights), MaxShadowmaskChannels)
		}
		if len(a.ShadowmaskLights) > 0 && a.ShadowmaskPath == "" {
			return loaderr.Errorf(prefix+".shadowmaskPath", "set shadowmaskPath when shadowmaskLights is non-empty", "%w: atlas %q lists shadowmaskLights without shadowmaskPath", ErrInvalidLightmap, a.ID)
		}
		if len(a.ShadowmaskLights) > 0 {
			seenLights := make(map[string]bool, len(a.ShadowmaskLights))
			for li, lid := range a.ShadowmaskLights {
				if strings.TrimSpace(lid) == "" {
					return loaderr.Errorf(fmt.Sprintf("%s.shadowmaskLights[%d]", prefix, li), "set each shadowmaskLights entry to a non-empty scene light object ID", "%w: atlas %q shadowmaskLights[%d] is empty", ErrInvalidLightmap, a.ID, li)
				}
				if seenLights[lid] {
					return loaderr.Errorf(fmt.Sprintf("%s.shadowmaskLights[%d]", prefix, li), "list each mixed light ID at most once per atlas", "%w: atlas %q has duplicate shadowmask light ID %q", ErrInvalidLightmap, a.ID, lid)
				}
				seenLights[lid] = true
			}
		}
		if a.Width <= 0 || a.Width > maxSidecarAtlasDim {
			return loaderr.Errorf(prefix+".width", "set width to a positive integer up to 16384", "%w: atlas %q width %d must be in [1, %d]", ErrInvalidLightmap, a.ID, a.Width, maxSidecarAtlasDim)
		}
		if a.Height <= 0 || a.Height > maxSidecarAtlasDim {
			return loaderr.Errorf(prefix+".height", "set height to a positive integer up to 16384", "%w: atlas %q height %d must be in [1, %d]", ErrInvalidLightmap, a.ID, a.Height, maxSidecarAtlasDim)
		}
		if !validSidecarEncoding(a.Encoding) {
			return loaderr.Errorf(prefix+".encoding", "set encoding to one of rgbm, hdr, linear, srgb, or rgbd", "%w: atlas %q has unknown encoding %q", ErrInvalidLightmap, a.ID, a.Encoding)
		}
		if !finite(a.RGBMMaxRange) || a.RGBMMaxRange < 0 {
			return loaderr.Errorf(prefix+".rgbmMaxRange", "set rgbmMaxRange to a finite non-negative number", "%w: atlas %q rgbmMaxRange %v must be finite and non-negative", ErrInvalidLightmap, a.ID, a.RGBMMaxRange)
		}
	}
	type objPartKey struct {
		object string
		part   int
	}
	seenObjs := make(map[objPartKey]bool, len(d.Objects))
	for i, o := range d.Objects {
		prefix := fmt.Sprintf("objects[%d]", i)
		if strings.TrimSpace(o.Object) == "" {
			return loaderr.Errorf(prefix+".object", "set object to the scene object ID", "%w: lightmap object entry %d has empty object ID", ErrInvalidLightmap, i)
		}
		if o.Part < 0 {
			return loaderr.Errorf(prefix+".part", "set part to a non-negative integer", "%w: lightmap object %q part %d must be non-negative", ErrInvalidLightmap, o.Object, o.Part)
		}
		key := objPartKey{object: o.Object, part: o.Part}
		if seenObjs[key] {
			return loaderr.Errorf(prefix+".object", "keep at most one lightmap entry per object and part index", "%w: duplicate lightmap entry for object %q part %d", ErrInvalidLightmap, o.Object, o.Part)
		}
		seenObjs[key] = true
		if !atlasIDs[o.Atlas] {
			return loaderr.Errorf(prefix+".atlas", "reference an atlas id declared in atlases", "%w: lightmap object %q references unknown atlas %q", ErrInvalidLightmap, o.Object, o.Atlas)
		}
		if !finite(o.Scale[0]) || !finite(o.Scale[1]) || o.Scale[0] <= 0 || o.Scale[1] <= 0 {
			return loaderr.Errorf(prefix+".scale", "set scale to two finite positive numbers [sx, sy]", "%w: lightmap object %q scale %v must be finite and positive", ErrInvalidLightmap, o.Object, o.Scale)
		}
		if !finite(o.Offset[0]) || !finite(o.Offset[1]) {
			return loaderr.Errorf(prefix+".offset", "set offset to two finite numbers [ox, oy]", "%w: lightmap object %q offset %v must be finite", ErrInvalidLightmap, o.Object, o.Offset)
		}
		if !finite(o.Intensity) || o.Intensity < 0 {
			return loaderr.Errorf(prefix+".intensity", "set intensity to a finite non-negative number", "%w: lightmap object %q intensity %v must be finite and non-negative", ErrInvalidLightmap, o.Object, o.Intensity)
		}
		if o.Encoding != "" && !validSidecarEncoding(o.Encoding) {
			return loaderr.Errorf(prefix+".encoding", "set encoding to one of rgbm, hdr, linear, srgb, or rgbd (or omit to inherit the atlas encoding)", "%w: lightmap object %q has unknown encoding %q", ErrInvalidLightmap, o.Object, o.Encoding)
		}
		switch o.UV2.Source {
		case LightmapUV2TexCoord1:
			if o.UV2.Buffer != "" {
				return loaderr.Errorf(prefix+".uv2.buffer", "remove uv2.buffer when uv2.source is texcoord1", "%w: lightmap object %q sets uv2.buffer with texcoord1 source", ErrInvalidLightmap, o.Object)
			}
			if o.UV2.ByteOffset != 0 || o.UV2.VertexCount != 0 || o.UV2.PerCorner {
				return loaderr.Errorf(prefix+".uv2", "omit byteOffset, vertexCount, and perCorner when uv2.source is texcoord1", "%w: lightmap object %q sets bin buffer fields with texcoord1 source", ErrInvalidLightmap, o.Object)
			}
		case LightmapUV2Bin:
			if !validSidecarProjectPath(o.UV2.Buffer) {
				return loaderr.Errorf(prefix+".uv2.buffer", "set uv2.buffer to a slash-separated path relative to the project root", "%w: lightmap object %q has invalid uv2.buffer %q", ErrInvalidLightmap, o.Object, o.UV2.Buffer)
			}
			if o.UV2.ByteOffset < 0 || o.UV2.ByteOffset%8 != 0 {
				return loaderr.Errorf(prefix+".uv2.byteOffset", "set uv2.byteOffset to a non-negative multiple of 8", "%w: lightmap object %q uv2.byteOffset %d must be a non-negative multiple of 8", ErrInvalidLightmap, o.Object, o.UV2.ByteOffset)
			}
			if o.UV2.VertexCount <= 0 {
				return loaderr.Errorf(prefix+".uv2.vertexCount", "set uv2.vertexCount to a positive integer", "%w: lightmap object %q uv2.vertexCount %d must be positive", ErrInvalidLightmap, o.Object, o.UV2.VertexCount)
			}
		default:
			return loaderr.Errorf(prefix+".uv2.source", "set uv2.source to texcoord1 or bin", "%w: lightmap object %q has unknown uv2.source %q", ErrInvalidLightmap, o.Object, o.UV2.Source)
		}
	}
	return nil
}

// ParseLightmapSidecar strictly decodes and validates a versioned baked lightmap sidecar YAML file,
// refusing unknown fields, trailing documents, invalid versions, and malformed atlas or object entries.
func ParseLightmapSidecar(data []byte) (*LightmapSidecarDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("add a lightmap sidecar YAML document starting with version: %d", LightmapSidecarVersion), "%w: empty lightmap sidecar document", ErrInvalidLightmap), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc LightmapSidecarDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("%w: decode lightmap sidecar: %w", ErrInvalidLightmap, err), "", data, "check the YAML syntax and field names in the lightmap sidecar file")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document in the lightmap sidecar file and remove any --- separator", "%w: unexpected trailing YAML document in lightmap sidecar", ErrInvalidLightmap), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("%w: decode lightmap sidecar: %w", ErrInvalidLightmap, err), "", data, "remove trailing YAML content after the lightmap sidecar")
	}
	if err := ValidateLightmapSidecarDoc(&doc); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	yamlzero.Normalize(&doc)
	return &doc, nil
}

// EncodeLightmapSidecar validates d and serializes it as deterministic 2-space YAML starting with
// [LightmapSidecarSchemaComment]. A round trip through [ParseLightmapSidecar] and EncodeLightmapSidecar
// produces identical bytes.
func EncodeLightmapSidecar(d *LightmapSidecarDoc) ([]byte, error) {
	if err := ValidateLightmapSidecarDoc(d); err != nil {
		return nil, err
	}
	cp := *d
	cp.Atlases = make([]LightmapAtlasDoc, len(d.Atlases))
	for i, a := range d.Atlases {
		a.RGBMMaxRange = cleanZero32(a.RGBMMaxRange)
		if len(a.ShadowmaskLights) > 0 {
			a.ShadowmaskLights = slices.Clone(a.ShadowmaskLights)
		}
		cp.Atlases[i] = a
	}
	cp.Objects = make([]LightmapObjectDoc, len(d.Objects))
	for i, o := range d.Objects {
		o.Scale = LightmapVec2{cleanZero32(o.Scale[0]), cleanZero32(o.Scale[1])}
		o.Offset = LightmapVec2{cleanZero32(o.Offset[0]), cleanZero32(o.Offset[1])}
		o.Intensity = cleanZero32(o.Intensity)
		cp.Objects[i] = o
	}
	var buf bytes.Buffer
	buf.WriteString(LightmapSidecarSchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&cp); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("%w: encode lightmap sidecar: %w", ErrInvalidLightmap, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("%w: encode lightmap sidecar: %w", ErrInvalidLightmap, err)
	}
	return buf.Bytes(), nil
}

// LoadLightmapSidecarFS reads and parses a baked lightmap sidecar YAML file from fsys.
func LoadLightmapSidecarFS(fsys fs.FS, name string) (*LightmapSidecarDoc, error) {
	if fsys == nil {
		return nil, loaderr.Locate(errors.New("render3d: nil file system"), name, nil, "pass a non-nil fs.FS containing the lightmap sidecar file")
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, loaderr.Locate(fmt.Errorf("render3d: read lightmap sidecar %q: %w", name, err), name, nil, "check that the lightmap sidecar file exists and is readable")
	}
	doc, err := ParseLightmapSidecar(data)
	if err != nil {
		return nil, loaderr.WithFile(err, name)
	}
	return doc, nil
}

// EncodeUV2Buffer packs secondary UV2 coordinates into a tightly packed glTF-style little-endian
// float32x2 binary buffer (8 bytes per vertex), normalizing -0 to +0.
func EncodeUV2Buffer(uvs []math3d.Vec2) ([]byte, error) {
	out := make([]byte, len(uvs)*8)
	for i, uv := range uvs {
		if !finite(uv.X) || !finite(uv.Y) {
			return nil, fmt.Errorf("%w: UV2[%d] = %v is not finite", ErrInvalidLightmap, i, uv)
		}
		binary.LittleEndian.PutUint32(out[i*8:], math.Float32bits(cleanZero32(uv.X)))
		binary.LittleEndian.PutUint32(out[i*8+4:], math.Float32bits(cleanZero32(uv.Y)))
	}
	return out, nil
}

// DecodeUV2Buffer reads vertexCount little-endian float32x2 UV2 coordinates starting at byteOffset
// from a glTF-style binary buffer data.
func DecodeUV2Buffer(data []byte, byteOffset, vertexCount int) ([]math3d.Vec2, error) {
	if byteOffset < 0 || byteOffset%8 != 0 {
		return nil, fmt.Errorf("%w: UV2 byteOffset %d must be a non-negative multiple of 8", ErrInvalidLightmap, byteOffset)
	}
	if vertexCount <= 0 {
		return nil, fmt.Errorf("%w: UV2 vertexCount %d must be positive", ErrInvalidLightmap, vertexCount)
	}
	if uint64(vertexCount) > uint64(len(data)-min(byteOffset, len(data)))/8 {
		return nil, fmt.Errorf("%w: UV2 buffer has %d bytes, need %d for offset %d and %d vertices", ErrInvalidLightmap, len(data), uint64(byteOffset)+uint64(vertexCount)*8, byteOffset, vertexCount)
	}
	out := make([]math3d.Vec2, vertexCount)
	for i := range vertexCount {
		off := byteOffset + i*8
		u := math.Float32frombits(binary.LittleEndian.Uint32(data[off:]))
		v := math.Float32frombits(binary.LittleEndian.Uint32(data[off+4:]))
		if !finite(u) || !finite(v) {
			return nil, fmt.Errorf("%w: UV2[%d] = (%v, %v) is not finite", ErrInvalidLightmap, i, u, v)
		}
		out[i] = math3d.Vec2{X: cleanZero32(u), Y: cleanZero32(v)}
	}
	return out, nil
}
