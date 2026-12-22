package scenemodel

import (
	"sync"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/postfx"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

// Lens holds the resolved camera lens and film-response post-processing settings built from sceneformat.EnvironmentDoc.Lens.
type Lens struct {
	// HasDistortion reports whether radial lens distortion is enabled (non-zero K1 or K2, or Scale != 1).
	HasDistortion bool
	// K1 is the quadratic radial distortion coefficient (positive for barrel, negative for pincushion).
	K1 float64
	// K2 is the quartic radial distortion coefficient (positive for barrel, negative for pincushion).
	K2 float64
	// Scale is the distortion zoom factor (default 1; above 1 zooms in, below 1 zooms out).
	Scale float64

	// HasChromaticAberration reports whether radial chromatic aberration is enabled (ChromaticAberration != 0).
	HasChromaticAberration bool
	// ChromaticAberration is the radial RGB fringe offset as a fraction of the half-diagonal at the corners.
	ChromaticAberration float64

	// HasVignette reports whether vignette is enabled (VignetteStrength > 0).
	HasVignette bool
	// VignetteStrength is how far the corners turn toward VignetteColor, in [0, 1].
	VignetteStrength float64
	// VignetteRadius is the normalized distance from center where vignette begins (default 0.5).
	VignetteRadius float64
	// VignetteSoftness is the normalized distance over which vignette eases in (default 0.5).
	VignetteSoftness float64
	// VignetteColor is the sRGB color the corners turn toward (default black).
	VignetteColor core.Color

	// HasGrain reports whether seeded film grain is enabled (GrainStrength > 0).
	HasGrain bool
	// GrainStrength is the zero-mean luminance noise amplitude, in [0, 1].
	GrainStrength float64
	// GrainSize is the grain cell size in frame pixels (default 1).
	GrainSize float64
	// GrainSeed is the deterministic noise seed (>= 0).
	GrainSeed int
}

const (
	lensMaskDistortion uint8 = 1 << iota
	lensMaskChromaticAberration
	lensMaskVignette
	lensMaskGrain
)

type cachedLensChain struct {
	once  sync.Once
	chain *postfx.Chain
}

// lensChainCache compiles each non-empty combination of the four lens effects at most once, keeping *core.ShaderProgram pointer identity stable across frames.
var lensChainCache [16]cachedLensChain

func compiledLensChain(mask uint8) *postfx.Chain {
	if mask == 0 || int(mask) >= len(lensChainCache) {
		return nil
	}
	entry := &lensChainCache[mask]
	entry.once.Do(func() {
		var effects []postfx.Effect
		if mask&lensMaskDistortion != 0 {
			effects = append(effects, postfx.LensDistortionEffect())
		}
		if mask&lensMaskChromaticAberration != 0 {
			effects = append(effects, postfx.ChromaticAberrationEffect())
		}
		if mask&lensMaskVignette != 0 {
			effects = append(effects, postfx.VignetteEffect())
		}
		if mask&lensMaskGrain != 0 {
			effects = append(effects, postfx.FilmGrainEffect())
		}
		entry.chain = postfx.MustCompile(effects...)
	})
	return entry.chain
}

func resolveEnvironmentLens(doc *sceneformat.LensDoc) (Lens, bool) {
	if doc == nil {
		return Lens{}, false
	}
	var out Lens
	if d := doc.Distortion; d != nil {
		out.K1 = float64(d.K1)
		out.K2 = float64(d.K2)
		out.Scale = float64(d.EffectiveScale())
		out.HasDistortion = d.K1 != 0 || d.K2 != 0 || d.EffectiveScale() != 1
	}
	if doc.ChromaticAberration != 0 {
		out.ChromaticAberration = float64(doc.ChromaticAberration)
		out.HasChromaticAberration = true
	}
	if v := doc.Vignette; v != nil {
		out.VignetteStrength = float64(v.Strength)
		out.VignetteRadius = float64(v.EffectiveRadius())
		out.VignetteSoftness = float64(v.EffectiveSoftness())
		c, err := csscolor.Parse(v.EffectiveColor())
		if err != nil {
			c = core.RGB(0x000000)
		}
		out.VignetteColor = c
		out.HasVignette = v.Strength > 0
	}
	if g := doc.Grain; g != nil {
		out.GrainStrength = float64(g.Strength)
		out.GrainSize = float64(g.EffectiveSize())
		out.GrainSeed = g.Seed
		out.HasGrain = g.Strength > 0
	}
	has := out.HasDistortion || out.HasChromaticAberration || out.HasVignette || out.HasGrain
	return out, has
}

// lensGrainFrameWrap is 2^24, the bound past which postfx.FilmGrainEffect resets its Frame uniform to 0.
const lensGrainFrameWrap = 1 << 24

// LensChain builds the postfx chain and per-effect uniforms for e.Lens at the given frame index, containing only the enabled effects in a fixed order: lens distortion, chromatic aberration, vignette, film grain. It returns (nil, nil) when the scene has no lens block or none of its effects are enabled.
//
// PostTarget and ImageRenderer execute Environment.Lens natively on the GPU via render3d.LensPass inside their PostComposer pipeline (with ImageRenderer falling back to LensChain on a full-frame canvas for cropped Region renders). LensChain remains available for 2D postfx integration (postfx.View / postfx.Over / postfx.OverScreen) and headless CPU reference rendering (Chain.Reference(frame, width, height, uniforms)). frame feeds the film grain pass's Frame uniform so a rendered sequence gets moving, reproducible grain. LensChain reduces frame modulo 2^24 (lensGrainFrameWrap): postfx.FilmGrainEffect resets a Frame whose magnitude reaches 2^24, the first integer a float32 uniform cannot step by one, to 0, which would freeze the grain after about 77 hours at 60 fps; wrapping keeps it moving.
func (e Environment) LensChain(frame int) (*postfx.Chain, []core.Uniforms) {
	if !e.HasLens {
		return nil, nil
	}
	var mask uint8
	var uniforms []core.Uniforms
	if e.Lens.HasDistortion {
		mask |= lensMaskDistortion
		uniforms = append(uniforms, core.Uniforms{
			"K1":    e.Lens.K1,
			"K2":    e.Lens.K2,
			"Scale": e.Lens.Scale,
		})
	}
	if e.Lens.HasChromaticAberration {
		mask |= lensMaskChromaticAberration
		uniforms = append(uniforms, core.Uniforms{
			"Amount": e.Lens.ChromaticAberration,
		})
	}
	if e.Lens.HasVignette {
		mask |= lensMaskVignette
		uniforms = append(uniforms, core.Uniforms{
			"Strength": e.Lens.VignetteStrength,
			"Radius":   e.Lens.VignetteRadius,
			"Softness": e.Lens.VignetteSoftness,
			"Color":    e.Lens.VignetteColor,
		})
	}
	if e.Lens.HasGrain {
		mask |= lensMaskGrain
		uniforms = append(uniforms, core.Uniforms{
			"Strength": e.Lens.GrainStrength,
			"Size":     e.Lens.GrainSize,
			"Seed":     e.Lens.GrainSeed,
			"Frame":    frame % lensGrainFrameWrap,
		})
	}
	if mask == 0 {
		return nil, nil
	}
	return compiledLensChain(mask), uniforms
}

// ToRender3D converts l into a native GPU [render3d.LensConfig] for [render3d.LensPass],
// wrapping frame modulo 2^24 (lensGrainFrameWrap) to match [Environment.LensChain].
func (l Lens) ToRender3D(frame int) render3d.LensConfig {
	var cfg render3d.LensConfig
	if l.HasDistortion {
		cfg.DistortionK1 = float32(l.K1)
		cfg.DistortionK2 = float32(l.K2)
		cfg.DistortionScale = float32(l.Scale)
	}
	if l.HasChromaticAberration {
		cfg.ChromaticAberration = float32(l.ChromaticAberration)
	}
	if l.HasVignette {
		r, g, b, _ := l.VignetteColor.Components()
		cfg.VignetteStrength = float32(l.VignetteStrength)
		cfg.VignetteRadius = float32(l.VignetteRadius)
		cfg.VignetteSoftness = float32(l.VignetteSoftness)
		cfg.VignetteColor = math3d.Vec3{X: float32(r), Y: float32(g), Z: float32(b)}
	}
	if l.HasGrain {
		cfg.GrainStrength = float32(l.GrainStrength)
		cfg.GrainSize = float32(l.GrainSize)
		cfg.GrainSeed = l.GrainSeed
		cfg.GrainFrame = frame % lensGrainFrameWrap
	}
	return cfg
}

// LensConfig returns the native GPU [render3d.LensConfig] for e.Lens at frame.
// When e.HasLens is false, the zero config (with Active() == false) is returned.
func (e Environment) LensConfig(frame int) render3d.LensConfig {
	if !e.HasLens {
		return render3d.LensConfig{}
	}
	return e.Lens.ToRender3D(frame)
}
