package project

import (
	"bytes"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// AssetsPlanFileName is the optional project-root asset work plan.
const AssetsPlanFileName = "assets.plan.yaml"

// AssetsPlanVersion is the assets.plan.yaml schema version.
const AssetsPlanVersion = 1

// AssetsPlanSchemaURL is the published JSON Schema for assets.plan.yaml.
const AssetsPlanSchemaURL = "https://nsgo.games/schemas/assets-plan.v1.json"

// AssetsPlanSchemaComment is the YAML language-server header emitted by EncodeAssetsPlan.
const AssetsPlanSchemaComment = "# yaml-language-server: $schema=" + AssetsPlanSchemaURL

// AssetsPlan records pending asset work in approval-scoped batches.
type AssetsPlan struct {
	Version int               `yaml:"version" schema:"required"`
	Batches []AssetsPlanBatch `yaml:"batches,omitempty"`
}

// AssetsPlanBatch groups work under one spend approval.
type AssetsPlanBatch struct {
	ID       string           `yaml:"id" schema:"required,minLength=1"`
	Approval string           `yaml:"approval" schema:"required,minLength=1"`
	Assets   []AssetsPlanItem `yaml:"assets" schema:"required,minItems=1"`
}

// AssetsPlanItem describes one asset still needed by the project.
type AssetsPlanItem struct {
	ID             string `yaml:"id" schema:"required,minLength=1"`
	Kind           string `yaml:"kind" schema:"required,enum=image|texture|sound|music|model|animation|tileset"`
	Target         string `yaml:"target" schema:"required,minLength=1"`
	Priority       string `yaml:"priority" schema:"required,enum=high|normal|low"`
	Placeholder    string `yaml:"placeholder,omitempty"`
	Notes          string `yaml:"notes,omitempty"`
	Status         string `yaml:"status,omitempty"`
	Generator      string `yaml:"generator,omitempty"`
	MaxRetries     int    `yaml:"maxRetries,omitempty"`
	Reuse          int    `yaml:"reuse,omitempty"`
	FallbackReason string `yaml:"fallbackReason,omitempty"`
}

// ParseAssetsPlan decodes and validates assets.plan.yaml.
func ParseAssetsPlan(data []byte) (*AssetsPlan, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(loaderr.Errorf("", "write assets.plan.yaml with version: 1", "project: empty assets plan"), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var plan AssetsPlan
	if err := dec.Decode(&plan); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("project: decode assets plan: %w", err), "", data, "check the YAML syntax and field names in assets.plan.yaml")
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(loaderr.Errorf("", "keep one YAML document in assets.plan.yaml", "project: assets plan has a trailing YAML document"), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("project: decode assets plan: %w", err), "", data, "remove trailing YAML content")
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, loaderr.Locate(err, "", data, "check the YAML syntax")
	}
	if err := validateAssetsPlanNode(&root); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	if err := ValidateAssetsPlan(&plan); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &plan, nil
}

// ValidateAssetsPlan checks the assets plan schema and semantic uniqueness rules.
func ValidateAssetsPlan(plan *AssetsPlan) error {
	if plan == nil {
		return loaderr.Errorf("", "pass a non-nil assets plan", "project: nil assets plan")
	}
	if plan.Version != AssetsPlanVersion {
		if plan.Version == 0 {
			return loaderr.Errorf("version", "add version: 1", "project: assets plan is missing version")
		}
		return loaderr.Errorf("version", "set version: 1", "project: unsupported assets plan version %d", plan.Version)
	}
	seenBatches := map[string]bool{}
	seenAssets := map[string]bool{}
	for bi, batch := range plan.Batches {
		bp := fmt.Sprintf("batches[%d]", bi)
		if err := nonEmptyField(bp+".id", batch.ID); err != nil {
			return err
		}
		if seenBatches[batch.ID] {
			return loaderr.Errorf(bp+".id", "give every batch a unique id", "project: duplicate assets plan batch %q", batch.ID)
		}
		seenBatches[batch.ID] = true
		if err := nonEmptyField(bp+".approval", batch.Approval); err != nil {
			return err
		}
		if len(batch.Assets) == 0 {
			return loaderr.Errorf(bp+".assets", "list at least one asset in each batch", "project: assets plan batch %q is empty", batch.ID)
		}
		for ai, asset := range batch.Assets {
			ap := fmt.Sprintf("%s.assets[%d]", bp, ai)
			if err := nonEmptyField(ap+".id", asset.ID); err != nil {
				return err
			}
			if seenAssets[asset.ID] {
				return loaderr.Errorf(ap+".id", "give every planned asset a unique id", "project: duplicate assets plan item %q", asset.ID)
			}
			seenAssets[asset.ID] = true
			if err := nonEmptyField(ap+".target", asset.Target); err != nil {
				return err
			}
			if path.IsAbs(asset.Target) || strings.Contains(asset.Target, "\\") || asset.Target == "." || strings.HasPrefix(path.Clean(asset.Target), "../") {
				return loaderr.Errorf(ap+".target", "use a project-relative slash path", "project: invalid assets plan target %q", asset.Target)
			}
			if !contains([]string{"image", "texture", "sound", "music", "model", "animation", "tileset"}, asset.Kind) {
				return loaderr.Errorf(ap+".kind", "choose image, texture, sound, music, model, animation, or tileset", "project: unsupported assets plan kind %q", asset.Kind)
			}
			if !contains([]string{"high", "normal", "low"}, asset.Priority) {
				return loaderr.Errorf(ap+".priority", "choose high, normal, or low", "project: unsupported assets plan priority %q", asset.Priority)
			}
			if asset.Status != "" && !contains([]string{"planned", "placeholder", "generating", "picked", "imported"}, asset.Status) {
				return loaderr.Errorf(ap+".status", "choose planned, placeholder, generating, picked, or imported", "project: unsupported assets plan status %q", asset.Status)
			}
			if asset.MaxRetries < 0 || asset.Reuse < 0 {
				return loaderr.Errorf(ap, "set maxRetries and reuse to non-negative integers", "project: assets plan retry and reuse counts must be non-negative")
			}
		}
	}
	return nil
}

func nonEmptyField(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return loaderr.Errorf(field, "write a non-empty value", "project: %s is empty", field)
	}
	return nil
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

// EncodeAssetsPlan validates and writes deterministic assets.plan.yaml.
func EncodeAssetsPlan(plan *AssetsPlan) ([]byte, error) {
	if err := ValidateAssetsPlan(plan); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(AssetsPlanSchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(plan); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("project: encode assets plan: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("project: encode assets plan: %w", err)
	}
	return buf.Bytes(), nil
}

func validateAssetsPlanNode(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return loaderr.Errorf("", "remove YAML anchors and aliases", "project: YAML anchors and aliases are not allowed in assets.plan.yaml")
	}
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			if seen[key.Value] {
				return loaderr.Errorf(key.Value, "remove duplicate keys", "project: duplicate assets plan key %q", key.Value)
			}
			seen[key.Value] = true
		}
	}
	for _, child := range n.Content {
		if err := validateAssetsPlanNode(child); err != nil {
			return err
		}
	}
	return nil
}
