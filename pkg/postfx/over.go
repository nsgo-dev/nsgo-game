package postfx

import "github.com/nsgo-dev/nsgo/core"

// Over draws Children (such as a game's core.Canvas, with HUD views kept outside) through a Chain using core.ShaderEffect, so Input(pos) reads what the children drew while they still receive touches, pointer input and layout.
//
// Chains composed of the built-in non-textured effects (Bloom, CRT, LensDistortionEffect, ChromaticAberrationEffect, FilmGrainEffect, VignetteEffect, FlashEffect, ShakeEffect and ColorVisionEffect) compile to a fused WGSL program and run on targets whose core.ShaderEffect pictures views (macOS, iOS, Windows, Linux, Android and Web); HarmonyOS and mini programs show the children unchanged. Chains that include custom Kage effects or textured effects (PaletteSwap, PaletteRamp) leave the children unchanged until NSGo accepts Kage programs and extra textures in core.ShaderEffect (tracked in nsgo#2686).
//
// MaxSampleOffset is at least Chain.MaxSampleOffset(Uniforms); set Over.MaxSampleOffset when an animated node drives a pass's sample reach (such as Shake or animated Bloom.Radius).
type Over struct {
	Chain           *Chain
	Uniforms        []core.Uniforms
	UniformsFunc    func() []core.Uniforms
	Children        []core.Node
	MaxSampleOffset float64
	Class           string
	Style           core.Style
	StyleFunc       func() core.Style
	OnLayout        func(core.Bounds)
	Ref             *core.Ref
	TestID          string
}

// Render returns a core.ShaderEffect over Children with the chain's program, uniforms and derived MaxSampleOffset.
func (o Over) Render(*core.Scope) core.Node {
	offset := sanitizeOffset(o.MaxSampleOffset)
	s := core.ShaderEffect{
		Children:  o.Children,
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
		s.Program = o.Chain.overProgram()
	} else if len(o.Uniforms) > 0 {
		plain().Uniforms(o.Uniforms)
	}
	s.MaxSampleOffset = offset
	return s
}

// OverScreen applies a Chain to the whole surface through core.ScreenEffect, for transitions and global looks.
//
// Like Over, chains of built-in non-textured effects run on targets that picture the surface (macOS, iOS, Windows, Linux, Android and Web), while HarmonyOS, mini programs, custom Kage effects and textured effects leave the surface unchanged until nsgo#2686 lands.
type OverScreen struct {
	Chain           *Chain
	Uniforms        []core.Uniforms
	UniformsFunc    func() []core.Uniforms
	MaxSampleOffset float64
}

// Render returns a core.ScreenEffect with the chain's program, uniforms and derived MaxSampleOffset.
func (o OverScreen) Render(*core.Scope) core.Node {
	offset := sanitizeOffset(o.MaxSampleOffset)
	s := core.ScreenEffect{}
	if o.Chain != nil {
		if chainOff := o.Chain.MaxSampleOffset(o.Uniforms); chainOff > offset {
			offset = chainOff
		}
		s.Uniforms = o.Chain.Uniforms(o.Uniforms)
		if o.UniformsFunc != nil {
			chain, fn := o.Chain, o.UniformsFunc
			s.UniformsFunc = func() core.Uniforms { return chain.Uniforms(fn()) }
		}
		s.Program = o.Chain.overProgram()
	} else if len(o.Uniforms) > 0 {
		plain().Uniforms(o.Uniforms)
	}
	s.MaxSampleOffset = offset
	return s
}
