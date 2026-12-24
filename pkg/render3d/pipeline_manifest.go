package render3d

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/gpu"
	"go.yaml.in/yaml/v3"
)

const (
	// PipelineManifestExt is the canonical filename suffix for YAML pipeline variant manifests.
	PipelineManifestExt = ".pipelines.yaml"

	// PipelineManifestVersion is the YAML pipeline variant manifest schema version this package reads and writes.
	PipelineManifestVersion = 1

	// PipelineManifestSchemaURL is where the JSON Schema of version 1 pipeline variant manifests is published.
	PipelineManifestSchemaURL = "https://nsgo.games/schemas/pipelines.v1.json"

	// PipelineManifestSchemaComment is the optional schema header comment pointing YAML editors at PipelineManifestSchemaURL.
	PipelineManifestSchemaComment = "# yaml-language-server: $schema=" + PipelineManifestSchemaURL
)

// ErrInvalidPipelineManifest is returned whenever a *.pipelines.yaml manifest fails parsing or validation.
var ErrInvalidPipelineManifest = errors.New("render3d: invalid pipeline manifest")

// PipelineKind names a GPU pipeline family listed in a PipelineManifest.
type PipelineKind string

const (
	PipelineKindMesh         PipelineKind = "mesh"
	PipelineKindSkinned      PipelineKind = "skinned"
	PipelineKindParticle     PipelineKind = "particle"
	PipelineKindBillboard    PipelineKind = "billboard"
	PipelineKindTransmission PipelineKind = "transmission"
	PipelineKindToon         PipelineKind = "toon"
	PipelineKindOutline      PipelineKind = "outline"
	PipelineKindSSAO         PipelineKind = "ssao"
	PipelineKindShadow       PipelineKind = "shadow"
	PipelineKindPost         PipelineKind = "post"
)

// PipelineManifest is a versioned, deterministic plain-text YAML document
// (*.pipelines.yaml) listing the GPU pipeline variants a scene or project uses
// so loading screens can pre-warm them smoothly without first-sighting hitches.
type PipelineManifest struct {
	// Version is the schema version; it must equal [PipelineManifestVersion] (1).
	Version int `yaml:"version" schema:"required"`
	// AppKey optionally records the shader or application version token used to namespace persistent pipeline caches.
	AppKey string `yaml:"appKey,omitempty"`
	// Variants lists the deduplicated GPU pipeline state permutations to pre-warm.
	Variants []PipelineVariant `yaml:"variants" schema:"required"`
}

// PipelineVariant describes one canonical GPU pipeline state permutation.
type PipelineVariant struct {
	// Kind selects the pipeline family (mesh, skinned, particle, billboard, transmission, toon, outline, ssao, shadow, or post).
	Kind PipelineKind `yaml:"kind" schema:"required,enum=mesh|skinned|particle|billboard|transmission|toon|outline|ssao|shadow|post"`
	// Shading selects the renderer shading mode (lit, unlit, wireframe, normal, depth, or object_id).
	Shading string `yaml:"shading,omitempty" schema:"enum=lit|unlit|wireframe|normal|depth|object_id"`
	// VertexAttributes lists required vertex input attributes (colored, tangents, uv2, skinned, instanced).
	VertexAttributes []string `yaml:"vertexAttributes,omitempty"`
	// MaterialFeatures lists active material/pass features (for example lightmap, clearcoat, sheen, transmission, alpha_mask, double_sided, shadows, ibl, fog).
	MaterialFeatures []string `yaml:"materialFeatures,omitempty"`
	// Blend selects color target blending (opaque, alpha, additive, multiply, screen, or premultiplied).
	Blend string `yaml:"blend,omitempty" schema:"enum=opaque|alpha|additive|multiply|screen|premultiplied"`
	// Cull selects face culling (back, front, or none).
	Cull string `yaml:"cull,omitempty" schema:"enum=back|front|none"`
	// FrontFace selects front-facing triangle winding (ccw or cw).
	FrontFace string `yaml:"frontFace,omitempty" schema:"enum=ccw|cw"`
	// DepthWrite controls whether fragments write depth; nil uses the blend mode's default.
	DepthWrite *bool `yaml:"depthWrite,omitempty"`
	// DepthCompare selects the depth comparison function (never, less, equal, less_equal, greater, not_equal, greater_equal, or always).
	DepthCompare string `yaml:"depthCompare,omitempty" schema:"enum=never|less|equal|less_equal|greater|not_equal|greater_equal|always"`
	// ReversedZ indicates reversed-Z depth conventions ([1, 0]).
	ReversedZ bool `yaml:"reversedZ,omitempty"`
	// SampleCount selects the MSAA sample count (1, 2, 4, or 8; 0 uses the renderer default).
	SampleCount int `yaml:"sampleCount,omitempty" schema:"minimum=0,maximum=8"`
	// ColorFormat names the render target color format (such as RGBA8Unorm, RGBA8UnormSRGB, BGRA8Unorm, or RGBA16Float).
	ColorFormat string `yaml:"colorFormat,omitempty" schema:"enum=RGBA8Unorm|RGBA8UnormSRGB|BGRA8Unorm|BGRA8UnormSRGB|RGBA16Float|RGBA32Float|RG11B10Float|RGB10A2Unorm|R8Unorm|RG8Unorm|R16Unorm|RG16Unorm|R32Float"`
	// DepthFormat names the depth attachment format (Depth24Plus, Depth24PlusStencil8, or Depth32Float).
	DepthFormat string `yaml:"depthFormat,omitempty" schema:"enum=Depth24Plus|Depth24PlusStencil8|Depth32Float"`
	// LinearOutput indicates linear HDR shader output without tone mapping or sRGB encoding.
	LinearOutput bool `yaml:"linearOutput,omitempty"`
}

// NewPipelineManifest returns an empty version 1 PipelineManifest.
func NewPipelineManifest() *PipelineManifest {
	return &PipelineManifest{
		Version:  PipelineManifestVersion,
		Variants: []PipelineVariant{},
	}
}

// Clone returns a deep copy of m, or nil if m is nil.
func (m *PipelineManifest) Clone() *PipelineManifest {
	if m == nil {
		return nil
	}
	out := &PipelineManifest{
		Version: m.Version,
		AppKey:  m.AppKey,
	}
	if m.Variants != nil {
		out.Variants = make([]PipelineVariant, len(m.Variants))
		for i, v := range m.Variants {
			out.Variants[i] = v.Clone()
		}
	}
	return out
}

// Clone returns a deep copy of v.
func (v PipelineVariant) Clone() PipelineVariant {
	out := v
	if len(v.VertexAttributes) > 0 {
		out.VertexAttributes = slices.Clone(v.VertexAttributes)
	}
	if len(v.MaterialFeatures) > 0 {
		out.MaterialFeatures = slices.Clone(v.MaterialFeatures)
	}
	if v.DepthWrite != nil {
		dw := *v.DepthWrite
		out.DepthWrite = &dw
	}
	return out
}

// Canonical returns a copy of v with sorted, deduplicated attribute and feature lists.
func (v PipelineVariant) Canonical() PipelineVariant {
	out := v.Clone()
	out.VertexAttributes = dedupSortedStrings(out.VertexAttributes)
	out.MaterialFeatures = dedupSortedStrings(out.MaterialFeatures)
	return out
}

// Key returns a deterministic canonical key uniquely identifying v's pipeline state.
func (v PipelineVariant) Key() string {
	c := v.Canonical()
	var b strings.Builder
	b.WriteString(string(c.Kind))
	b.WriteByte('|')
	b.WriteString(c.Shading)
	b.WriteByte('|')
	b.WriteString(strings.Join(c.VertexAttributes, ","))
	b.WriteByte('|')
	b.WriteString(strings.Join(c.MaterialFeatures, ","))
	b.WriteByte('|')
	b.WriteString(c.Blend)
	b.WriteByte('|')
	b.WriteString(c.Cull)
	b.WriteByte('|')
	b.WriteString(c.FrontFace)
	b.WriteByte('|')
	if c.DepthWrite == nil {
		b.WriteString("auto")
	} else if *c.DepthWrite {
		b.WriteString("true")
	} else {
		b.WriteString("false")
	}
	b.WriteByte('|')
	b.WriteString(c.DepthCompare)
	b.WriteByte('|')
	if c.ReversedZ {
		b.WriteByte('1')
	} else {
		b.WriteByte('0')
	}
	b.WriteByte('|')
	b.WriteString(strconv.Itoa(c.SampleCount))
	b.WriteByte('|')
	b.WriteString(c.ColorFormat)
	b.WriteByte('|')
	b.WriteString(c.DepthFormat)
	b.WriteByte('|')
	if c.LinearOutput {
		b.WriteByte('1')
	} else {
		b.WriteByte('0')
	}
	return b.String()
}

// Add inserts v in canonical form if an equivalent variant is not already present,
// reporting whether v was newly added.
func (m *PipelineManifest) Add(v PipelineVariant) bool {
	if m == nil {
		return false
	}
	if m.Version == 0 {
		m.Version = PipelineManifestVersion
	}
	c := v.Canonical()
	key := c.Key()
	for i := range m.Variants {
		if m.Variants[i].Key() == key {
			return false
		}
	}
	m.Variants = append(m.Variants, c)
	return true
}

// Merge adds every variant from other into m (deduplicating canonically) and
// returns the number of newly added variants.
func (m *PipelineManifest) Merge(other *PipelineManifest) int {
	if m == nil || other == nil {
		return 0
	}
	if m.Version == 0 {
		m.Version = PipelineManifestVersion
	}
	if m.AppKey == "" && other.AppKey != "" {
		m.AppKey = other.AppKey
	}
	seen := make(map[string]struct{}, len(m.Variants)+len(other.Variants))
	for i := range m.Variants {
		m.Variants[i] = m.Variants[i].Canonical()
		seen[m.Variants[i].Key()] = struct{}{}
	}
	added := 0
	for _, v := range other.Variants {
		c := v.Canonical()
		k := c.Key()
		if _, exists := seen[k]; exists {
			continue
		}
		seen[k] = struct{}{}
		m.Variants = append(m.Variants, c)
		added++
	}
	return added
}

// Sort canonicalizes, deduplicates, and deterministically sorts m.Variants in place.
func (m *PipelineManifest) Sort() {
	if m == nil {
		return
	}
	if len(m.Variants) == 0 {
		if m.Variants == nil {
			m.Variants = []PipelineVariant{}
		}
		return
	}
	type keyed struct {
		key string
		v   PipelineVariant
	}
	items := make([]keyed, len(m.Variants))
	for i, v := range m.Variants {
		c := v.Canonical()
		items[i] = keyed{key: c.Key(), v: c}
	}
	slices.SortFunc(items, func(a, b keyed) int {
		return cmp.Compare(a.key, b.key)
	})
	out := m.Variants[:0]
	for i, it := range items {
		if i > 0 && it.key == items[i-1].key {
			continue
		}
		out = append(out, it.v)
	}
	m.Variants = out
}

// Validate checks m's schema version, appKey, and every PipelineVariant entry,
// returning a structured *loaderr.Error wrapping ErrInvalidPipelineManifest on failure.
func (m *PipelineManifest) Validate() error {
	if m == nil {
		return loaderr.Errorf("", "pass a non-nil *render3d.PipelineManifest", "%w: nil pipeline manifest", ErrInvalidPipelineManifest)
	}
	if m.Version != PipelineManifestVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the pipeline manifest", PipelineManifestVersion), "%w: unsupported pipeline manifest version %d (want %d)", ErrInvalidPipelineManifest, m.Version, PipelineManifestVersion)
	}
	if m.AppKey != "" {
		if err := validatePipelineVersionToken(m.AppKey); err != nil {
			return loaderr.Errorf("appKey", "use a version token with A-Z, a-z, 0-9, '.', '_', '-', or '+' (no leading/trailing '.' or reserved names)", "%w: invalid appKey %q: %s", ErrInvalidPipelineManifest, m.AppKey, err)
		}
	}
	for i := range m.Variants {
		if err := m.Variants[i].validateAt(i); err != nil {
			return err
		}
	}
	return nil
}

// Validate checks v against the pipeline manifest schema.
func (v PipelineVariant) Validate() error {
	return v.validateAt(-1)
}

func (v PipelineVariant) validateAt(idx int) error {
	field := func(parts ...any) string {
		if idx < 0 {
			return loaderr.Path(parts...)
		}
		all := make([]any, 0, len(parts)+2)
		all = append(all, "variants", idx)
		all = append(all, parts...)
		return loaderr.Path(all...)
	}
	if !isValidPipelineKind(v.Kind) {
		return loaderr.Errorf(field("kind"), "set kind to one of mesh, skinned, particle, billboard, transmission, toon, outline, ssao, shadow, or post", "%w: unknown pipeline kind %q", ErrInvalidPipelineManifest, v.Kind)
	}
	if v.Shading != "" && !isValidPipelineShading(v.Shading) {
		return loaderr.Errorf(field("shading"), "set shading to one of lit, unlit, wireframe, normal, depth, or object_id", "%w: unknown shading %q", ErrInvalidPipelineManifest, v.Shading)
	}
	for ai, attr := range v.VertexAttributes {
		if !isValidPipelineVertexAttr(attr) {
			return loaderr.Errorf(field("vertexAttributes", ai), "set vertexAttributes entries to colored, tangents, uv2, skinned, or instanced", "%w: unknown vertex attribute %q", ErrInvalidPipelineManifest, attr)
		}
	}
	for fi, feat := range v.MaterialFeatures {
		if !isValidPipelineMaterialFeature(feat) {
			return loaderr.Errorf(field("materialFeatures", fi), "use supported material feature tokens (for example lightmap, clearcoat, sheen, transmission, alpha_mask, double_sided, shadows, ibl, fog)", "%w: unknown material feature %q", ErrInvalidPipelineManifest, feat)
		}
	}
	if v.Blend != "" && !isValidPipelineBlend(v.Blend) {
		return loaderr.Errorf(field("blend"), "set blend to one of opaque, alpha, additive, multiply, screen, or premultiplied", "%w: unknown blend mode %q", ErrInvalidPipelineManifest, v.Blend)
	}
	if v.Cull != "" && !isValidPipelineCull(v.Cull) {
		return loaderr.Errorf(field("cull"), "set cull to one of back, front, or none", "%w: unknown cull mode %q", ErrInvalidPipelineManifest, v.Cull)
	}
	if v.FrontFace != "" && v.FrontFace != "ccw" && v.FrontFace != "cw" {
		return loaderr.Errorf(field("frontFace"), "set frontFace to ccw or cw", "%w: unknown frontFace %q", ErrInvalidPipelineManifest, v.FrontFace)
	}
	if v.DepthCompare != "" && !isValidPipelineDepthCompare(v.DepthCompare) {
		return loaderr.Errorf(field("depthCompare"), "set depthCompare to one of never, less, equal, less_equal, greater, not_equal, greater_equal, or always", "%w: unknown depthCompare %q", ErrInvalidPipelineManifest, v.DepthCompare)
	}
	if v.SampleCount != 0 && v.SampleCount != 1 && v.SampleCount != 2 && v.SampleCount != 4 && v.SampleCount != 8 {
		return loaderr.Errorf(field("sampleCount"), "set sampleCount to 1, 2, 4, or 8 (or omit for default)", "%w: unsupported sampleCount %d", ErrInvalidPipelineManifest, v.SampleCount)
	}
	if v.ColorFormat != "" {
		if _, ok := ParsePipelineColorFormat(v.ColorFormat); !ok {
			return loaderr.Errorf(field("colorFormat"), "set colorFormat to a supported GPU color format such as RGBA8Unorm, RGBA8UnormSRGB, BGRA8Unorm, or RGBA16Float", "%w: unknown colorFormat %q", ErrInvalidPipelineManifest, v.ColorFormat)
		}
	}
	if v.DepthFormat != "" {
		if _, ok := ParsePipelineDepthFormat(v.DepthFormat); !ok {
			return loaderr.Errorf(field("depthFormat"), "set depthFormat to Depth24Plus, Depth24PlusStencil8, or Depth32Float", "%w: unknown depthFormat %q", ErrInvalidPipelineManifest, v.DepthFormat)
		}
	}
	return nil
}

// MarshalYAML validates m and encodes it in deterministic canonical order.
func (m PipelineManifest) MarshalYAML() (any, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	cp := m.Clone()
	cp.Sort()
	type rawPipelineManifest struct {
		Version  int               `yaml:"version"`
		AppKey   string            `yaml:"appKey,omitempty"`
		Variants []PipelineVariant `yaml:"variants"`
	}
	variants := cp.Variants
	if variants == nil {
		variants = []PipelineVariant{}
	}
	return rawPipelineManifest{
		Version:  cp.Version,
		AppKey:   cp.AppKey,
		Variants: variants,
	}, nil
}

// EncodePipelineManifest validates m and encodes it as deterministic 2-space YAML
// starting with PipelineManifestSchemaComment.
func EncodePipelineManifest(m *PipelineManifest) ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	cp := m.Clone()
	cp.Sort()
	var buf bytes.Buffer
	buf.WriteString(PipelineManifestSchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(*cp); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("%w: encode pipeline manifest: %w", ErrInvalidPipelineManifest, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("%w: encode pipeline manifest: %w", ErrInvalidPipelineManifest, err)
	}
	return buf.Bytes(), nil
}

// ParsePipelineManifest strictly decodes and validates a versioned *.pipelines.yaml
// document, refusing unknown fields, trailing documents, and invalid enum values
// with structured *loaderr.Error diagnostics wrapping ErrInvalidPipelineManifest.
func ParsePipelineManifest(data []byte) (*PipelineManifest, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(
			loaderr.Errorf("", fmt.Sprintf("add a pipeline manifest YAML document starting with version: %d", PipelineManifestVersion), "%w: empty pipeline manifest document", ErrInvalidPipelineManifest),
			"", data, "",
		)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc PipelineManifest
	if err := dec.Decode(&doc); err != nil {
		return nil, loaderr.Locate(
			fmt.Errorf("%w: decode pipeline manifest: %w", ErrInvalidPipelineManifest, err),
			"", data, "check the YAML syntax and field names in the pipeline manifest",
		)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(
				loaderr.Errorf("", "keep a single YAML document in the pipeline manifest and remove any --- separator", "%w: unexpected trailing YAML document in pipeline manifest", ErrInvalidPipelineManifest),
				"", data, "",
			)
		}
		return nil, loaderr.Locate(
			fmt.Errorf("%w: decode pipeline manifest: %w", ErrInvalidPipelineManifest, err),
			"", data, "remove trailing YAML content after the pipeline manifest",
		)
	}
	if err := doc.Validate(); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	doc.Sort()
	return &doc, nil
}

// LoadPipelineManifest reads, strictly parses, and validates a *.pipelines.yaml file from disk.
func LoadPipelineManifest(path string) (*PipelineManifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, loaderr.Locate(
			fmt.Errorf("%w: read pipeline manifest %q: %w", ErrInvalidPipelineManifest, path, err),
			path, nil, "check that the pipeline manifest file exists and is readable",
		)
	}
	m, err := ParsePipelineManifest(data)
	if err != nil {
		return nil, loaderr.WithFile(err, path)
	}
	return m, nil
}

// LoadPipelineManifestFS reads, strictly parses, and validates a *.pipelines.yaml file from fsys.
func LoadPipelineManifestFS(fsys fs.FS, name string) (*PipelineManifest, error) {
	if fsys == nil {
		return nil, loaderr.Locate(
			fmt.Errorf("%w: nil file system", ErrInvalidPipelineManifest),
			name, nil, "pass a non-nil fs.FS containing the pipeline manifest file",
		)
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, loaderr.Locate(
			fmt.Errorf("%w: read pipeline manifest %q: %w", ErrInvalidPipelineManifest, name, err),
			name, nil, "check that the pipeline manifest file exists and is readable",
		)
	}
	m, err := ParsePipelineManifest(data)
	if err != nil {
		return nil, loaderr.WithFile(err, name)
	}
	return m, nil
}

// SavePipelineManifest validates, canonically sorts, and atomically writes m as
// deterministic YAML to path with 0644 permissions and fsync durability.
func SavePipelineManifest(path string, m *PipelineManifest) error {
	data, err := EncodePipelineManifest(m)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("render3d: create pipeline manifest dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".pipelines-*.tmp")
	if err != nil {
		return fmt.Errorf("render3d: create temp pipeline manifest: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("render3d: write pipeline manifest: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("render3d: sync pipeline manifest: %w", err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("render3d: chmod pipeline manifest: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("render3d: close pipeline manifest: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("render3d: save pipeline manifest: %w", err)
	}
	return nil
}

// PipelineColorFormatName returns the canonical manifest name for a GPU color format,
// or "" for FormatUndefined or unsupported formats.
func PipelineColorFormatName(f gpu.TextureFormat) string {
	switch f {
	case gpu.FormatRGBA8Unorm,
		gpu.FormatRGBA8UnormSRGB,
		gpu.FormatBGRA8Unorm,
		gpu.FormatBGRA8UnormSRGB,
		gpu.FormatRGBA16Float,
		gpu.FormatRGBA32Float,
		gpu.FormatRG11B10Float,
		gpu.FormatRGB10A2Unorm,
		gpu.FormatR8Unorm,
		gpu.FormatRG8Unorm,
		gpu.FormatR16Unorm,
		gpu.FormatRG16Unorm,
		gpu.FormatR32Float:
		return f.String()
	default:
		return ""
	}
}

// ParsePipelineColorFormat parses a manifest colorFormat string into its gpu.TextureFormat.
func ParsePipelineColorFormat(name string) (gpu.TextureFormat, bool) {
	switch name {
	case "RGBA8Unorm":
		return gpu.FormatRGBA8Unorm, true
	case "RGBA8UnormSRGB":
		return gpu.FormatRGBA8UnormSRGB, true
	case "BGRA8Unorm":
		return gpu.FormatBGRA8Unorm, true
	case "BGRA8UnormSRGB":
		return gpu.FormatBGRA8UnormSRGB, true
	case "RGBA16Float":
		return gpu.FormatRGBA16Float, true
	case "RGBA32Float":
		return gpu.FormatRGBA32Float, true
	case "RG11B10Float":
		return gpu.FormatRG11B10Float, true
	case "RGB10A2Unorm":
		return gpu.FormatRGB10A2Unorm, true
	case "R8Unorm":
		return gpu.FormatR8Unorm, true
	case "RG8Unorm":
		return gpu.FormatRG8Unorm, true
	case "R16Unorm":
		return gpu.FormatR16Unorm, true
	case "RG16Unorm":
		return gpu.FormatRG16Unorm, true
	case "R32Float":
		return gpu.FormatR32Float, true
	default:
		return gpu.FormatUndefined, false
	}
}

// PipelineDepthFormatName returns the canonical manifest name for a GPU depth format,
// or "" for FormatUndefined or unsupported formats.
func PipelineDepthFormatName(f gpu.TextureFormat) string {
	switch f {
	case gpu.FormatDepth24Plus, gpu.FormatDepth24PlusStencil8, gpu.FormatDepth32Float:
		return f.String()
	default:
		return ""
	}
}

// ParsePipelineDepthFormat parses a manifest depthFormat string into its gpu.TextureFormat.
func ParsePipelineDepthFormat(name string) (gpu.TextureFormat, bool) {
	switch name {
	case "Depth24Plus":
		return gpu.FormatDepth24Plus, true
	case "Depth24PlusStencil8":
		return gpu.FormatDepth24PlusStencil8, true
	case "Depth32Float":
		return gpu.FormatDepth32Float, true
	default:
		return gpu.FormatUndefined, false
	}
}

func isValidPipelineKind(k PipelineKind) bool {
	switch k {
	case PipelineKindMesh, PipelineKindSkinned, PipelineKindParticle, PipelineKindBillboard,
		PipelineKindTransmission, PipelineKindToon, PipelineKindOutline, PipelineKindSSAO,
		PipelineKindShadow, PipelineKindPost:
		return true
	default:
		return false
	}
}

func isValidPipelineShading(s string) bool {
	switch s {
	case "lit", "unlit", "wireframe", "normal", "depth", "object_id":
		return true
	default:
		return false
	}
}

func isValidPipelineVertexAttr(s string) bool {
	switch s {
	case "colored", "tangents", "uv2", "skinned", "instanced":
		return true
	default:
		return false
	}
}

func isValidPipelineMaterialFeature(s string) bool {
	switch s {
	case "lightmap", "clearcoat", "clearcoat_maps", "sheen", "transmission", "specular", "iridescence",
		"anisotropy", "rim", "backlight", "subsurface", "lobe_maps", "mtoon",
		"alpha_mask", "alpha_blend", "alpha_hash", "double_sided", "triplanar",
		"emissive", "ibl", "fog", "shadows", "csm", "clustered",
		"textured", "flipbook", "hdr", "text", "sprite", "unlit_material":
		return true
	default:
		return false
	}
}

func isValidPipelineBlend(s string) bool {
	switch s {
	case "opaque", "alpha", "additive", "multiply", "screen", "premultiplied":
		return true
	default:
		return false
	}
}

func isValidPipelineCull(s string) bool {
	switch s {
	case "back", "front", "none":
		return true
	default:
		return false
	}
}

func isValidPipelineDepthCompare(s string) bool {
	switch s {
	case "never", "less", "equal", "less_equal", "greater", "not_equal", "greater_equal", "always":
		return true
	default:
		return false
	}
}

func dedupSortedStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}
