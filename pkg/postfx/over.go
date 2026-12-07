package postfx

import "github.com/nsgo-dev/nsgo/core"

// Over draws Children (such as a game's core.Canvas, with HUD views kept outside) through a Chain using core.ShaderEffect, so Input(pos) reads what the children drew while they still receive touches, pointer input and layout.
//
// Built-in non-textured chains run as a fused WGSL program; chains containing custom Kage effects or textured effects (PaletteSwap, PaletteRamp) run their fused Kage program directly with auxiliary textures bound to image1 through image3. Targets whose core.ShaderEffect pictures views (macOS, iOS, Windows, Linux, Android and Web) run the chain on the GPU; HarmonyOS and mini programs show the children unchanged.
//
// MaxSampleOffset is at least Chain.MaxSampleOffset(Uniforms); set Over.MaxSampleOffset when an animated node drives a pass's sample reach (such as Shake or animated Bloom.Radius).
type Over struct {
	Chain        *Chain
	Uniforms     []core.Uniforms
	UniformsFunc func() []core.Uniforms
	// Textures overrides each textured effect's Texture, in the chain's order, as Chain.Images takes them; a zero entry keeps the effect's own Texture. TexturesFunc, when set, follows the graph instead.
	Textures        []core.ImageSource
	TexturesFunc    func() []core.ImageSource
	Children        []core.Node
	MaxSampleOffset float64
	// OnError receives an error when the shader cannot run or the platform does not draw shader effects.
	OnError   func(error)
	Class     string
	Style     core.Style
	StyleFunc func() core.Style
	OnLayout  func(core.Bounds)
	Ref       *core.Ref
	TestID    string
}

// Render returns a core.ShaderEffect over Children with the chain's program, uniforms, auxiliary textures and derived MaxSampleOffset.
func (o Over) Render(*core.Scope) core.Node {
	offset := sanitizeOffset(o.MaxSampleOffset)
	s := core.ShaderEffect{
		Children:  o.Children,
		OnError:   o.OnError,
		Class:     o.Class,
		Style:     o.Style,
		StyleFunc: o.StyleFunc,
		OnLayout:  o.OnLayout,
		Ref:       o.Ref,
		TestID:    o.TestID,
	}
	if o.Chain != nil {
		if chainOff := o.Chain.MaxSampleOffset(o.Uniforms); chainOff > offset {
			offset = chainOff
		}
		s.Uniforms = o.Chain.Uniforms(o.Uniforms)
		if o.UniformsFunc != nil {
			chain, fn := o.Chain, o.UniformsFunc
			s.UniformsFunc = func() core.Uniforms { return chain.Uniforms(fn()) }
		}
		if o.TexturesFunc != nil {
			chain, fn := o.Chain, o.TexturesFunc
			s.ImagesFunc = func() []core.ImageSource { return chain.effectImages(fn()) }
		} else {
			s.Images = o.Chain.effectImages(o.Textures)
		}
		s.Program = o.Chain.overProgram()
	} else {
		if len(o.Uniforms) > 0 {
			plain().Uniforms(o.Uniforms)
		}
		if len(o.Textures) > 0 {
			plain().effectImages(o.Textures)
		}
	}
	s.MaxSampleOffset = offset
	return s
}

// OverScreen applies a Chain to the whole surface through core.ScreenEffect, for transitions and global looks.
//
// Like Over, every compiled chain (built-in, custom Kage, and textured) runs on targets that picture the surface (macOS, iOS, Windows, Linux, Android and Web), while HarmonyOS and mini programs leave the surface unchanged.
type OverScreen struct {
	Chain        *Chain
	Uniforms     []core.Uniforms
	UniformsFunc func() []core.Uniforms
	// Textures overrides each textured effect's Texture, in the chain's order, as Chain.Images takes them; a zero entry keeps the effect's own Texture. TexturesFunc, when set, follows the graph instead.
	Textures        []core.ImageSource
	TexturesFunc    func() []core.ImageSource
	MaxSampleOffset float64
	// OnError receives an error when the shader cannot run or the platform does not draw shader effects.
	OnError func(error)
}

// Render returns a core.ScreenEffect with the chain's program, uniforms, auxiliary textures and derived MaxSampleOffset.
func (o OverScreen) Render(*core.Scope) core.Node {
	offset := sanitizeOffset(o.MaxSampleOffset)
	s := core.ScreenEffect{OnError: o.OnError}
	if o.Chain != nil {
		if chainOff := o.Chain.MaxSampleOffset(o.Uniforms); chainOff > offset {
			offset = chainOff
		}
		s.Uniforms = o.Chain.Uniforms(o.Uniforms)
		if o.UniformsFunc != nil {
			chain, fn := o.Chain, o.UniformsFunc
			s.UniformsFunc = func() core.Uniforms { return chain.Uniforms(fn()) }
		}
		if o.TexturesFunc != nil {
			chain, fn := o.Chain, o.TexturesFunc
			s.ImagesFunc = func() []core.ImageSource { return chain.effectImages(fn()) }
		} else {
			s.Images = o.Chain.effectImages(o.Textures)
		}
		s.Program = o.Chain.overProgram()
	} else {
		if len(o.Uniforms) > 0 {
			plain().Uniforms(o.Uniforms)
		}
		if len(o.Textures) > 0 {
			plain().effectImages(o.Textures)
		}
	}
	s.MaxSampleOffset = offset
	return s
}

// effectImages validates perEffect textures and returns the auxiliary images for
// core.ShaderEffect / core.ScreenEffect (image1..image3, omitting slot 0 which
// holds the captured picture). Returns nil when the chain reads no extra textures.
func (c *Chain) effectImages(perEffect []core.ImageSource) []core.ImageSource {
	all := c.Images(core.ImageSource{}, perEffect)
	if len(all) <= 1 {
		return nil
	}
	return all[1:]
}
