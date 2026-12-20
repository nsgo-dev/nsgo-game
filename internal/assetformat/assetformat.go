// Package assetformat holds the asset format lists and setting validators that game.yaml asset targets (pkg/project) and per-asset import sidecars (pkg/importsettings) share, so the sidecar format does not depend on the game.yaml model (#4180).
package assetformat

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// TextureFormats are the KTX2 formats a texture target may name, as game tex's -format flag spells them.
var TextureFormats = []string{"rgba8", "bc1", "bc3", "bc7", "etc2", "etc2-rgba", "astc4x4", "uastc"}

// ModelTextureFormats are the Basis Universal KTX2 formats a model target or model sidecar may convert a glTF model's textures into (KHR_texture_basisu).
var ModelTextureFormats = []string{"uastc"}

// AudioFormats are the formats an audio target may name, as game audio's -format flag spells them.
var AudioFormats = []string{"wav", "aac", "mp3"}

// Platforms are the export preset platforms, each a name nsgo build -target accepts.
var Platforms = []string{"macos", "windows", "linux", "ios", "tvos", "watchos", "android", "harmonyos", "web", "miniprogram", "minigame"}

// MaxFontSize is the largest size in pixels a font target or a font's import settings may set: the width and height of a font's page, which each glyph must fit on.
const MaxFontSize = 2048

// ValidateFontSize checks the size of a font target or a font's import settings: 0, which keeps the default, up to MaxFontSize.
func ValidateFontSize(size int) error {
	if size < 0 || size > MaxFontSize {
		return fmt.Errorf("size %d must be from 0 to %d", size, MaxFontSize)
	}
	return nil
}

// ValidateFontChars checks the characters of a font target or a font's import settings: valid UTF-8 without control characters, line breaks included. The space is allowed.
func ValidateFontChars(chars string) error {
	if !utf8.ValidString(chars) {
		return errors.New("chars must be valid UTF-8")
	}
	if i := strings.IndexFunc(chars, unicode.IsControl); i >= 0 {
		return fmt.Errorf("chars holds the control character %q; list only characters to draw", chars[i:i+1])
	}
	return nil
}

// ValidateFontCharsFrom checks the charsFrom path list of a font target or a font's import settings: each entry a clean, non-empty, slash-separated relative file path inside the project, with no duplicates.
func ValidateFontCharsFrom(paths []string) error {
	seen := make(map[string]bool, len(paths))
	for i, p := range paths {
		if err := ValidateFile(p); err != nil {
			return fmt.Errorf("charsFrom[%d]: %w", i, err)
		}
		if seen[p] {
			return fmt.Errorf("charsFrom[%d]: duplicate path %q", i, p)
		}
		seen[p] = true
	}
	return nil
}

// ValidateFontCharsFile checks the charsFile path of a font target or a font's import settings: empty, or a clean, slash-separated relative file path inside the project.
func ValidateFontCharsFile(p string) error {
	if p == "" {
		return nil
	}
	if err := ValidateFile(p); err != nil {
		return fmt.Errorf("charsFile: %w", err)
	}
	return nil
}

// ValidateModelScale checks the scale of a model target or a model's import settings: a finite number that is not negative, 0 meaning the default.
func ValidateModelScale(scale float64) error {
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale < 0 {
		return fmt.Errorf("scale %v must be a finite number that is not negative", scale)
	}
	return nil
}

// ValidateModelTextureFormat checks the textureFormat of a model target or a model's import settings: empty (keep images as written) or one of ModelTextureFormats.
func ValidateModelTextureFormat(format string) error {
	if format == "" {
		return nil
	}
	if !slices.Contains(ModelTextureFormats, format) {
		return fmt.Errorf("textureFormat %q must be %s", format, strings.Join(ModelTextureFormats, ", "))
	}
	return nil
}

// ValidateFile checks that p is a path ValidatePath accepts that can name a file, so not the project directory itself.
func ValidateFile(p string) error {
	if p == "." {
		return errors.New(`path "." names the project directory, not a file`)
	}
	return ValidatePath(p)
}

// ValidatePath checks that p is a clean, non-empty, slash-separated path inside the project.
func ValidatePath(p string) error {
	switch {
	case p == "":
		return errors.New("path is required")
	case strings.Contains(p, `\`):
		return fmt.Errorf("path %q must use forward slashes", p)
	case !fs.ValidPath(p):
		return fmt.Errorf("path %q must be relative, clean and inside the project", p)
	}
	return nil
}
