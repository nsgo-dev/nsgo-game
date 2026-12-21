package resource

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// TextureColorSpace says how a custom shader's texture parameter stores its values.
type TextureColorSpace string

const (
	// TextureColorSpaceDefault, the empty value, samples the stored values unchanged, as TextureColorSpaceLinear does.
	TextureColorSpaceDefault TextureColorSpace = ""
	// TextureColorSpaceLinear samples the stored values unchanged, for masks, noise and other data.
	TextureColorSpaceLinear TextureColorSpace = "linear"
	// TextureColorSpaceSRGB decodes sRGB-encoded color to linear light when the shader samples it, as built-in base color maps are.
	TextureColorSpaceSRGB TextureColorSpace = "srgb"
)

// ShaderTexture is one texture parameter of a custom material shader. YAML writes it as the image path, or as a mapping with path and colorSpace when the color space is set.
type ShaderTexture struct {
	// Path is the slash-separated path to the image, relative to the project root.
	Path string `yaml:"path" schema:"required"`
	// ColorSpace is srgb to sample the image decoded to linear light, or linear, like the empty default, to sample its stored values.
	ColorSpace TextureColorSpace `yaml:"colorSpace,omitempty" schema:"enum=srgb|linear"`
}

// MarshalYAML writes t as its path when ColorSpace is empty and as a path/colorSpace mapping otherwise.
func (t ShaderTexture) MarshalYAML() (any, error) {
	if t.ColorSpace == TextureColorSpaceDefault {
		return t.Path, nil
	}
	return struct {
		Path       string            `yaml:"path"`
		ColorSpace TextureColorSpace `yaml:"colorSpace"`
	}{t.Path, t.ColorSpace}, nil
}

// UnmarshalYAML reads an image path, or a mapping with path and an optional colorSpace and no other key.
func (t *ShaderTexture) UnmarshalYAML(value *yaml.Node) error {
	switch value.Kind {
	case yaml.ScalarNode:
		var p string
		if err := value.Decode(&p); err != nil {
			return err
		}
		*t = ShaderTexture{Path: p}
		return nil
	case yaml.MappingNode:
		var out ShaderTexture
		var seenPath, seenSpace bool
		for i := 0; i+1 < len(value.Content); i += 2 {
			key, val := value.Content[i], value.Content[i+1]
			switch key.Value {
			case "path":
				if seenPath {
					return &loaderr.Error{Line: key.Line, Column: key.Column, Problem: "duplicate shader texture key path", Fix: loaderr.FixDuplicateKey}
				}
				seenPath = true
				if err := val.Decode(&out.Path); err != nil {
					return err
				}
			case "colorSpace":
				if seenSpace {
					return &loaderr.Error{Line: key.Line, Column: key.Column, Problem: "duplicate shader texture key colorSpace", Fix: loaderr.FixDuplicateKey}
				}
				seenSpace = true
				if err := val.Decode(&out.ColorSpace); err != nil {
					return err
				}
			default:
				return &loaderr.Error{Line: key.Line, Column: key.Column, Problem: fmt.Sprintf("field %s not found in type resource.ShaderTexture", key.Value), Fix: loaderr.FixUnknownField}
			}
		}
		if !seenPath {
			return &loaderr.Error{Line: value.Line, Column: value.Column, Problem: "a shader texture mapping needs a path", Fix: "set path to the image, or write the path alone"}
		}
		*t = out
		return nil
	default:
		return &loaderr.Error{Line: value.Line, Column: value.Column, Problem: "a shader texture is an image path or a path/colorSpace mapping", Fix: "write the image path, or a mapping with path and colorSpace"}
	}
}

// valid reports whether c is one of the defined color spaces.
func (c TextureColorSpace) valid() bool {
	switch c {
	case TextureColorSpaceDefault, TextureColorSpaceLinear, TextureColorSpaceSRGB:
		return true
	}
	return false
}
