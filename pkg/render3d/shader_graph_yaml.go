package render3d

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

const (
	// ShaderGraphVersion is the declarative shader graph YAML schema version this package reads and writes.
	ShaderGraphVersion = 1

	// ShaderGraphSchemaURL is where the JSON Schema of version 1 shader graph YAML files is published.
	ShaderGraphSchemaURL = "https://nsgo.games/schemas/shadergraph.v1.json"

	// ShaderGraphSchemaComment is the first line [EncodeShaderGraph] writes so YAML editors and AI tools validate and complete shader graph files.
	ShaderGraphSchemaComment = "# yaml-language-server: $schema=" + ShaderGraphSchemaURL
)

// MarshalYAML encodes v in compact single-line flow style `[a, b, ...]`, normalizing -0 to 0 for deterministic output.
func (v ShaderFloatList) MarshalYAML() (any, error) {
	cleaned := make([]float32, len(v))
	for i, x := range v {
		cleaned[i] = cleanZero32(x)
	}
	return probeFlowNode(cleaned)
}

// ParseShaderGraph strictly decodes and validates a versioned `.shadergraph.yaml` document, refusing unknown fields, trailing YAML documents, unsupported versions, type mismatches, cycles, and stage-invalid connections. Every error wraps [ErrInvalidShaderGraph] (and [ErrInvalidMaterial]) with line/column diagnostics via [loaderr].
func ParseShaderGraph(data []byte) (*ShaderGraph, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(
			loaderr.Errorf("", fmt.Sprintf("add a shader graph YAML document starting with version: %d", ShaderGraphVersion), "%w: empty shader graph document", ErrInvalidShaderGraph),
			"", data, "",
		)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc ShaderGraph
	if err := dec.Decode(&doc); err != nil {
		return nil, loaderr.Locate(
			fmt.Errorf("%w: decode shader graph: %w", ErrInvalidShaderGraph, err),
			"", data, "check the YAML syntax and field names in the shader graph file",
		)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(
				loaderr.Errorf("", "keep a single YAML document in the shader graph file and remove any --- separator", "%w: unexpected trailing YAML document in shader graph", ErrInvalidShaderGraph),
				"", data, "",
			)
		}
		return nil, loaderr.Locate(
			fmt.Errorf("%w: decode shader graph: %w", ErrInvalidShaderGraph, err),
			"", data, "remove trailing YAML content after the shader graph",
		)
	}
	if err := doc.Validate(); err != nil {
		field, fix := shaderGraphLoadErrHint(&doc, err)
		return nil, loaderr.Locate(loaderr.Errorf(field, fix, "%w", err), "", data, fix)
	}
	yamlzero.Normalize(&doc)
	return &doc, nil
}

// EncodeShaderGraph validates g and serializes it as deterministic 2-space YAML starting with [ShaderGraphSchemaComment]. A round trip through [ParseShaderGraph] and EncodeShaderGraph produces identical bytes.
func EncodeShaderGraph(g *ShaderGraph) ([]byte, error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	normalized := normalizeShaderGraphForEncode(g)
	var buf bytes.Buffer
	buf.WriteString(ShaderGraphSchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(normalized); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("%w: encode shader graph: %w", ErrInvalidShaderGraph, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("%w: encode shader graph: %w", ErrInvalidShaderGraph, err)
	}
	return buf.Bytes(), nil
}

func cleanPtrF32(p *float32) *float32 {
	if p == nil {
		return nil
	}
	v := cleanZero32(*p)
	return &v
}

func normalizeShaderGraphForEncode(g *ShaderGraph) *ShaderGraph {
	out := *g
	out.AlphaCutoff = cleanPtrF32(g.AlphaCutoff)
	if len(g.Params) > 0 {
		out.Params = make([]ShaderParam, len(g.Params))
		for i, p := range g.Params {
			p.Min = cleanPtrF32(p.Min)
			p.Max = cleanPtrF32(p.Max)
			out.Params[i] = p
		}
	}
	return &out
}

// LoadShaderGraphFS reads, strictly parses, and validates a `.shadergraph.yaml` file from fsys.
func LoadShaderGraphFS(fsys fs.FS, name string) (*ShaderGraph, error) {
	if fsys == nil {
		return nil, loaderr.Locate(
			fmt.Errorf("%w: nil file system", ErrInvalidShaderGraph),
			name, nil, "pass a non-nil fs.FS containing the shader graph file",
		)
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, loaderr.Locate(
			fmt.Errorf("%w: read shader graph %q: %w", ErrInvalidShaderGraph, name, err),
			name, nil, "check that the shader graph file exists and is readable",
		)
	}
	g, err := ParseShaderGraph(data)
	if err != nil {
		return nil, loaderr.WithFile(err, name)
	}
	return g, nil
}

func shaderGraphLoadErrHint(g *ShaderGraph, err error) (field, fix string) {
	var sge *ShaderGraphError
	if !errors.As(err, &sge) {
		return "", "fix the shader graph validation error"
	}
	if g != nil && g.Version != ShaderGraphVersion {
		return "version", fmt.Sprintf("set version: %d at the top of the shader graph file", ShaderGraphVersion)
	}
	if sge.Param != "" && g != nil {
		for i, p := range g.Params {
			if p.Name == sge.Param {
				return fmt.Sprintf("params[%d]", i), "fix the parameter declaration in params"
			}
		}
		return "params", "declare or fix the parameter referenced in params"
	}
	if sge.NodeID != "" && g != nil {
		for i, n := range g.Nodes {
			if n.ID == sge.NodeID {
				return fmt.Sprintf("nodes[%d]", i), "fix the node configuration or its incoming edges"
			}
		}
		return "nodes", "ensure every edge references an existing node id in nodes"
	}
	if g != nil && len(g.Nodes) == 0 {
		return "nodes", "add at least one output node (outputPBR or outputUnlit) under nodes"
	}
	return "", "fix the shader graph validation error"
}
