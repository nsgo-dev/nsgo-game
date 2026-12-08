// Package postfx is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package postfx draws a game's frame through a chain of shader passes, in order, with uniforms animated on the platform's frame clock.
//
// An Effect is a fragment program in Kage, Go's syntax for shaders (core.CompileShader), that defines
//
//	func Effect(pos vec2) vec4
//
// the premultiplied color of the frame's point pos, in the frame's pixels from its top left corner, and reads the pass before it with Input(pos) and the frame's size in pixels with InputSize(). The first effect's Input reads the frame itself: the pixel under pos, transparent outside the frame. An effect that reads an extra texture, such as a palette, calls Texture(pos) and TextureSize(), bound to image1 through image3 in the chain's order (at most 3 textured effects per chain). Exported variables at the package level are the effect's uniforms.
//
// Compile fuses a chain's effects into one program, in which each effect's Input calls the effect before it, so the passes run in one draw with no texture between them: a pass that reads its input at several points runs the passes before it at each of them. View draws a frame, usually a pixel buffer the game writes (core.ImageSource.Pixels), through a chain.
package postfx

//go:generate go run ./internal/postfxgen

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// Effect is one pass of a chain.
type Effect struct {
	// Name names the effect in errors; the effect's index names it when empty.
	Name string
	// Source is the effect's Kage program, as the package documentation describes it.
	Source string
	// Reference draws the effect on the CPU for Chain.Reference: the premultiplied color, red, green, blue and alpha from 0 to 1, of the frame's point (x, y) given the pass before it and the effect's uniforms, by the names its source declares, as Chain.Reference is given them (Float reads a number). A uniform left out is 0, as on the GPU. It is nil for an effect that has none, which a chain draws on the GPU only.
	Reference func(in Input, u core.Uniforms, x, y float64) [4]float64
	// Texture is the effect's extra texture, read in its source with Texture(pos) and TextureSize(), and in its Reference with Input.TextureAt and Input.TextureSize. View, Over and OverScreen bind it automatically and may replace it via their Textures or TexturesFunc fields.
	Texture core.ImageSource
	// MaxSampleOffset is how far beyond each side of the box, in points, the effect reads from its input. Over and OverScreen sum this reach across the chain (and include static numeric Radius for Bloom and Amplitude for ShakeEffect) to size the captured picture's overflow margin. Must be finite and non-negative.
	MaxSampleOffset float64
}

// Chain is effects compiled into one program, which View, Over and OverScreen draw a frame or canvas through.
type Chain struct {
	program  *core.ShaderProgram
	source   string
	effects  []Effect
	uniforms []map[string]bool
	texSlots []int
	texCount int
}

// The names an effect's source declares or reads that the chain gives meaning to.
const (
	entryName       = "Effect"
	inputName       = "Input"
	inputSizeName   = "InputSize"
	textureName     = "Texture"
	textureSizeName = "TextureSize"
	fragmentName    = "Fragment"
	// maxEffectImages is the most extra textures a chain may bind besides image0 (the frame): NSGo shaders read image0 through image3.
	maxEffectImages = 3
)

type reservedNameMatcher struct{}

func (reservedNameMatcher) MatchString(s string) bool {
	if len(s) < 3 || (s[0] != 'p' && s[0] != 'P') {
		return false
	}
	i := 1
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i > 1 && i < len(s) && s[i] == '_'
}

type imageNameMatcher struct{}

func (imageNameMatcher) MatchString(s string) bool {
	if !strings.HasPrefix(s, "image") {
		return false
	}
	rest := s[len("image"):]
	switch {
	case strings.HasSuffix(rest, "At"):
		rest = rest[:len(rest)-2]
	case strings.HasSuffix(rest, "Size"):
		rest = rest[:len(rest)-4]
	default:
		return false
	}
	if len(rest) == 0 {
		return false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return false
		}
	}
	return true
}

// reservedName matches the names the chain gives effects' own declarations, which no source may use itself.
var reservedName reservedNameMatcher

// imageName matches the program's image functions, which only the chain reads.
var imageName imageNameMatcher

// viewNames are the built-ins that describe the view, in points, rather than the frame: an effect works in the frame's pixels, which its Reference can draw.
var viewNames = map[string]bool{"rectSize": true, "pixelScale": true}

// Compile compiles effects into a chain that draws them in order, the first over the frame and each next over the one before it. No effects make a chain that draws the frame as it is.
//
// Each effect's source is checked and compiled on its own first, so an error names the effect and gives the line and column in its source.
func Compile(effects ...Effect) (*Chain, error) {
	c := &Chain{
		effects:  slices.Clone(effects),
		uniforms: make([]map[string]bool, len(effects)),
		texSlots: make([]int, len(effects)),
	}
	var fused strings.Builder
	fused.WriteString("package main\n")
	for i, e := range effects {
		if math.IsNaN(e.MaxSampleOffset) || math.IsInf(e.MaxSampleOffset, 0) || e.MaxSampleOffset < 0 {
			return nil, fmt.Errorf("postfx: %s: MaxSampleOffset must be finite and non-negative, got %v", e.label(i), e.MaxSampleOffset)
		}
		if tmpl, params := lookupBuiltinTemplate(e.Source); tmpl != nil {
			slot := 0
			if tmpl.usesTexture {
				c.texCount++
				if c.texCount > maxEffectImages {
					return nil, fmt.Errorf("postfx: %s: a chain reads at most %d effect textures besides the frame", e.label(i), maxEffectImages)
				}
				slot = c.texCount
				c.texSlots[i] = slot
			}
			c.uniforms[i] = tmpl.uniformMap()
			fmt.Fprintf(&fused, "\n// Effect %d.\n%s\n", i, tmpl.render(i, slot, params))
			continue
		}
		tmpl, err := parseEffect(e.Source)
		if err != nil {
			return nil, fmt.Errorf("postfx: %s: %w", e.label(i), err)
		}
		slot := 0
		if tmpl.usesTexture {
			c.texCount++
			if c.texCount > maxEffectImages {
				return nil, fmt.Errorf("postfx: %s: a chain reads at most %d effect textures besides the frame", e.label(i), maxEffectImages)
			}
			slot = c.texCount
			c.texSlots[i] = slot
		}
		// The effect alone, with the frame as its input, keeps its source's lines and columns in the compiler's errors.
		suffix := alone
		if slot > 0 {
			suffix = aloneWithTexture
		}
		if _, err := core.CompileShader(e.Source + suffix); err != nil {
			return nil, fmt.Errorf("postfx: %s: %w", e.label(i), err)
		}
		c.uniforms[i] = tmpl.uniformMap()
		fmt.Fprintf(&fused, "\n// Effect %d.\n%s\n", i, tmpl.render(i, slot, nil))
	}
	last := inputOf(len(effects))
	fmt.Fprintf(&fused, `
// Fragment maps the view's points onto the frame's pixels and draws the last pass there.
func Fragment(dst vec4, pos vec2) vec4 {
	return %s(pos / rectSize() * image0Size())
}
`, last)
	c.source = fused.String()
	p, err := core.CompileShader(c.source)
	if err != nil {
		return nil, fmt.Errorf("postfx: chain: %w", err)
	}
	c.program = p
	return c, nil
}

// MustCompile is Compile for effects that are part of the program: it panics when they do not compile.
func MustCompile(effects ...Effect) *Chain {
	c, err := Compile(effects...)
	if err != nil {
		panic(err)
	}
	return c
}

// alone is what an effect's source is compiled with on its own: the frame as its input, and the entry point.
const alone = `

func Input(pos vec2) vec4 {
	return image0At(pos)
}

func InputSize() vec2 {
	return image0Size()
}

func Fragment(dst vec4, pos vec2) vec4 {
	return Effect(pos / rectSize() * image0Size())
}
`

// aloneWithTexture is alone plus an effect texture on image1, for compiling an effect that reads Texture or TextureSize on its own.
const aloneWithTexture = alone + `
func Texture(pos vec2) vec4 {
	return image1At(pos)
}

func TextureSize() vec2 {
	return image1Size()
}
`

// Len returns how many effects the chain draws.
func (c *Chain) Len() int { return len(c.effects) }

// Source returns the Kage program the chain's effects compile into, which is the same for the same effects.
func (c *Chain) Source() string { return c.source }

// Program returns the chain's compiled program, which reads the frame as image0, any textured effects' images as image1 through image3, and the effects' uniforms under the names Uniforms gives them.
func (c *Chain) Program() *core.ShaderProgram { return c.program }

// HasUniform reports whether effect i of the chain declares a uniform named name.
func (c *Chain) HasUniform(i int, name string) bool {
	return i >= 0 && i < len(c.uniforms) && c.uniforms[i][name]
}

// HasTexture reports whether effect i of the chain reads an extra texture through Texture or TextureSize.
func (c *Chain) HasTexture(i int) bool {
	return i >= 0 && i < len(c.texSlots) && c.texSlots[i] > 0
}

// EffectImages returns the auxiliary Images slice (image1 through image3 in chain order) for core.ShaderEffect and core.ScreenEffect, where image0 is the captured children or surface. A non-zero entry in perEffect[i] replaces effect i's own Texture. Returns nil when the chain has no textured effects. It panics when perEffect has more entries than the chain has effects, or when a non-zero entry targets an effect that reads no texture.
func (c *Chain) EffectImages(perEffect []core.ImageSource) []core.ImageSource {
	if len(perEffect) > len(c.effects) {
		panic(fmt.Sprintf("postfx: textures for %d effects, but the chain has %d", len(perEffect), len(c.effects)))
	}
	for i, src := range perEffect {
		if !isZeroImageSource(src) && c.texSlots[i] == 0 {
			panic(fmt.Sprintf("postfx: %s reads no texture", c.effects[i].label(i)))
		}
	}
	if c.texCount == 0 {
		return nil
	}
	out := make([]core.ImageSource, c.texCount)
	for i, slot := range c.texSlots {
		if slot == 0 {
			continue
		}
		src := c.effects[i].Texture
		if i < len(perEffect) && !isZeroImageSource(perEffect[i]) {
			src = perEffect[i]
		}
		out[slot-1] = src
	}
	return out
}

// Images returns the shader's Images slice for frame (image0) and each textured effect's image (image1 through image3 in chain order). A non-zero entry in perEffect[i] replaces effect i's own Texture. It panics when perEffect has more entries than the chain has effects, or when a non-zero entry targets an effect that reads no texture.
func (c *Chain) Images(frame core.ImageSource, perEffect []core.ImageSource) []core.ImageSource {
	aux := c.EffectImages(perEffect)
	out := make([]core.ImageSource, 1+len(aux))
	out[0] = frame
	copy(out[1:], aux)
	return out
}

// isZeroImageSource reports whether s names no image data, pixels, URI, offscreen canvas or variants.
func isZeroImageSource(s core.ImageSource) bool {
	return s.URI == "" && len(s.Data) == 0 && s.Pixels == nil && s.Offscreen == nil && len(s.Variants) == 0
}

// Uniforms returns the program's uniforms from each effect's own, in the chain's order: perEffect[i] sets effect i's uniforms by the names its source declares. A value is what core.Uniforms takes, an AnimatedNode among them, which follows the platform's frame clock. It panics when an effect has no uniform of a name, or when perEffect has more entries than the chain has effects.
func (c *Chain) Uniforms(perEffect []core.Uniforms) core.Uniforms {
	if len(perEffect) > len(c.effects) {
		panic(fmt.Sprintf("postfx: uniforms for %d effects, but the chain has %d", len(perEffect), len(c.effects)))
	}
	n := 0
	for _, u := range perEffect {
		n += len(u)
	}
	if n == 0 {
		return nil
	}
	out := make(core.Uniforms, n)
	for i, u := range perEffect {
		for name, v := range u {
			if !c.uniforms[i][name] {
				panic(fmt.Sprintf("postfx: %s has no uniform %s", c.effects[i].label(i), name))
			}
			out[uniformPrefix(i)+name] = v
		}
	}
	return out
}

// MaxSampleOffset returns how far beyond each side of the box, in points, the chain samples its input when drawn with perEffect's uniforms. It sums each effect's MaxSampleOffset, taking at least the static numeric Radius for Bloom (when Intensity is not statically 0 or less) and Amplitude for ShakeEffect. Non-finite, negative or animated uniform values contribute 0; set Over.MaxSampleOffset or Effect.MaxSampleOffset when an animated node drives the reach. Returns 0 for a nil chain.
func (c *Chain) MaxSampleOffset(perEffect []core.Uniforms) float64 {
	if c == nil {
		return 0
	}
	var total float64
	for i, e := range c.effects {
		off := sanitizeOffset(e.MaxSampleOffset)
		if i < len(perEffect) && len(perEffect[i]) > 0 {
			u := perEffect[i]
			switch e.Source {
			case shakeSource:
				if amp := sanitizeOffset(Float(u, "Amplitude")); amp > off {
					off = amp
				}
			case bloomSource:
				if iv, ok := u["Intensity"]; ok {
					active := animated(iv) || sanitizeOffset(Float(u, "Intensity")) > 0
					if active {
						if rad := sanitizeOffset(Float(u, "Radius")); rad > off {
							off = rad
						}
					}
				}
			}
		}
		total += off
	}
	return sanitizeOffset(total)
}

func sanitizeOffset(v float64) float64 {
	if !(v > 0) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

// label names effect i in errors.
func (e Effect) label(i int) string {
	if e.Name != "" {
		return fmt.Sprintf("effect %d (%s)", i, e.Name)
	}
	return fmt.Sprintf("effect %d", i)
}

// uniformPrefix and declPrefix start the names the chain gives effect i's uniforms and other declarations: a uniform's stays exported, as Kage's uniforms are.
func uniformPrefix(i int) string { return fmt.Sprintf("P%d_", i) }
func declPrefix(i int) string    { return fmt.Sprintf("p%d_", i) }

// inputOf returns what effect i reads as its input: the frame for the first, else the effect before it.
func inputOf(i int) string {
	if i == 0 {
		return "image0At"
	}
	return declPrefix(i-1) + entryName
}
