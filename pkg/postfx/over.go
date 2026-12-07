package postfx

import "github.com/nsgo-dev/nsgo/core"

// Over draws Children (such as a game's core.Canvas, with HUD views kept outside) through a Chain using core.ShaderEffect, so Input(pos) reads what the children drew while they still receive touches, pointer input and layout.
//
// Every non-empty Chain — built-in effects, textured effects (PaletteSwap, PaletteRamp), custom Kage effects, and combinations of them — runs its compiled Kage program directly on targets whose core.ShaderEffect pictures views (macOS, iOS, Windows, Linux, Android and Web); HarmonyOS and mini programs show the children unchanged. A nil or empty Chain leaves Program nil so no offscreen picture is captured.
//
// MaxSampleOffset is at least Chain.MaxSampleOffset(Uniforms); set Over.MaxSampleOffset when an animated node drives a pass's sample reach (such as Shake or animated Bloom.Radius).
type Over struct {
	Chain        *Chain
	Uniforms     []core.Uniforms
	UniformsFunc func() []core.Uniforms
	// Textures overrides each textured effect's Texture, in the chain's order, as Chain.EffectImages takes them; a zero entry keeps the effect's own Texture. TexturesFunc, when set, follows the graph instead.
	Textures        []core.ImageSource
	TexturesFunc    func() []core.ImageSource
	Children        []core.Node
	MaxSampleOffset float64
	// OnError receives an error when the program cannot run or the platform does not draw shaders (matching errors.ErrUnsupported).
	OnError   func(error)
	Class     string
	Style     core.Style
	StyleFunc func() core.Style
	OnLayout  func(core.Bounds)
	Ref       *core.Ref
	TestID    string
}

// Render returns a core.ShaderEffect over Children with the chain's Kage program, uniforms, auxiliary textures and derived MaxSampleOffset.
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
			s.ImagesFunc = func() []core.ImageSource { return chain.EffectImages(fn()) }
		} else {
			s.Images = o.Chain.EffectImages(o.Textures)
		}
		if o.Chain.Len() > 0 {
			s.Program = o.Chain.program
		}
	} else {
		if len(o.Uniforms) > 0 {
			plain().Uniforms(o.Uniforms)
		}
		if len(o.Textures) > 0 {
			plain().EffectImages(o.Textures)
		}
	}
	s.MaxSampleOffset = offset
	return s
}

// OverScreen applies a Chain to the whole surface through core.ScreenEffect, for transitions and global looks.
//
// Like Over, every non-empty Chain (built-in, textured and custom Kage effects) runs its compiled Kage program on targets that picture the surface (macOS, iOS, Windows, Linux, Android and Web), while HarmonyOS and mini programs leave the surface unchanged. A nil or empty Chain leaves Program nil so no offscreen picture is captured.
type OverScreen struct {
	Chain        *Chain
	Uniforms     []core.Uniforms
	UniformsFunc func() []core.Uniforms
	// Textures overrides each textured effect's Texture, in the chain's order, as Chain.EffectImages takes them; a zero entry keeps the effect's own Texture. TexturesFunc, when set, follows the graph instead.
	Textures        []core.ImageSource
	TexturesFunc    func() []core.ImageSource
	MaxSampleOffset float64
	// OnError receives an error when the program cannot run or the platform does not draw shaders (matching errors.ErrUnsupported).
	OnError func(error)
}

// Render returns a core.ScreenEffect with the chain's Kage program, uniforms, auxiliary textures and derived MaxSampleOffset.
func (o OverScreen) Render(*core.Scope) core.Node {
	offset := sanitizeOffset(o.MaxSampleOffset)
	s := core.ScreenEffect{
		OnError: o.OnError,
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
			s.ImagesFunc = func() []core.ImageSource { return chain.EffectImages(fn()) }
		} else {
			s.Images = o.Chain.EffectImages(o.Textures)
		}
		if o.Chain.Len() > 0 {
			s.Program = o.Chain.program
		}
	} else {
		if len(o.Uniforms) > 0 {
			plain().Uniforms(o.Uniforms)
		}
		if len(o.Textures) > 0 {
			plain().EffectImages(o.Textures)
		}
	}
	s.MaxSampleOffset = offset
	return s
}
