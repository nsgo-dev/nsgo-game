package sound

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/audio"
)

// Rolloff is how an effect's volume falls from Near to Far in a Listener2D or Listener3D.
type Rolloff uint8

const (
	// RolloffLinear falls in a straight line from full volume at Near to silence at Far.
	RolloffLinear Rolloff = iota
	// RolloffInverse falls as Near divided by the distance, as sound does in the open, rescaled to reach silence at Far: steep close to Near and gentle towards Far. With a Near of 0 it falls as RolloffLinear.
	RolloffInverse
	// RolloffExponential falls as (Near / distance)^factor (inverse-square by default when factor is 2), rescaled to reach silence at Far: steeper than RolloffInverse close to Near. With a Near of 0 it falls as ((Far - distance) / Far)^factor.
	RolloffExponential
)

// FarMode controls how distance attenuation behaves when a source is at or beyond Far.
type FarMode uint8

const (
	// FarModeCull silences a source at and beyond Far (rescaling inverse and exponential rolloff
	// curves to reach 0 at Far) so emitters beyond Far stop and hold no voice.
	FarModeCull FarMode = iota
	// FarModeClamp clamps the evaluated distance to Far so a source beyond Far keeps playing at
	// the unrescaled attenuation reached at Far (matching OpenAL, Web Audio, and Blender speakers).
	FarModeClamp
)

// Listener2D hears effects placed in a 2D world from where the camera looks, so an effect to the left of the camera plays panned left and an effect further away plays quieter. Its zero value hears every effect at full volume and centered.
//
// Distances are in world units, the same as the positions passed to Pan, Gain and Effect.PlayAt; the camera's zoom does not change them.
type Listener2D struct {
	// Position is where the listener is in the world, usually the 2D camera's center, as tilemap.Camera's X and Y.
	Position math2d.Vec2
	// Velocity is the listener's world-space velocity in world units per second, used for Doppler pitch shift when enabled on a Playback2D.
	Velocity math2d.Vec2
	// Rotation turns the listener clockwise in the world, in radians, as tilemap.Camera.Rotation turns the camera, so left and right are the view's; an infinite or NaN one counts as 0.
	Rotation float32
	// Near is the distance up to which an effect plays at full volume; a negative one or NaN counts as 0.
	Near float32
	// Far is the distance at which attenuation reaches its far limit (silent and culled when FarMode is FarModeCull; clamped when FarMode is FarModeClamp). A Far not greater than Near, infinite or NaN turns distance attenuation off, every effect playing at full volume.
	Far float32
	// FarMode controls behavior at and beyond Far: FarModeCull (default) silences beyond Far,
	// while FarModeClamp keeps playing at the unrescaled attenuation reached at Far.
	FarMode FarMode
	// Rolloff is how the volume falls between Near and Far.
	Rolloff Rolloff
	// RolloffFactor shapes the steepness of RolloffInverse (default 1 when <= 0 or non-finite)
	// and RolloffExponential (default 2 when <= 0 or non-finite). Ignored by RolloffLinear in
	// FarModeCull; scales the linear slope (default 1) in FarModeClamp.
	RolloffFactor float32
	// PanWidth is how far to the side of the listener, across the view, an effect pans fully left or right, panning in proportion closer in; 0, less or NaN takes Far, and with distance attenuation off every effect plays centered. An effect straight above or below the listener plays centered at any distance.
	PanWidth float32
	// HasPanningStrength selects PanningStrength even when PanningStrength is 0 (centered/mono panning).
	// When false and PanningStrength <= 0, panning strength defaults to 1 (full panning).
	HasPanningStrength bool
	// PanningStrength scales stereo pan in [0, 1] after clamping lateral offset to [-1, 1], preventing
	// harsh 100% hard-panning on off-screen 2D sounds. Positive finite values apply even when
	// HasPanningStrength is false; set HasPanningStrength: true with PanningStrength: 0 to center all sounds.
	PanningStrength float32
	// SpeedOfSound is the speed of sound in world units per second used for Doppler pitch shift; <= 0 or non-finite defaults to DefaultSpeedOfSound (343).
	SpeedOfSound float32
	// DopplerScale scales Doppler pitch shift on Play2D sources that opt into Doppler; <= 0 or non-finite defaults to 1.
	DopplerScale float32
}

// Spatial2D holds the computed 2D spatialization for a source relative to a Listener2D.
type Spatial2D struct {
	// Gain is the combined spatial attenuation in [0, 1] (distance * source cone).
	Gain float32
	// Pan is the stereo pan in [-1, 1] (-1 full left, 0 centered, +1 full right).
	Pan float32
	// Distance is the Euclidean distance from the listener to the source in world units (0 when NaN or infinite).
	Distance float32
}

// Spatialize2D computes 2D spatialization for a source at pos relative to l with opts.
func Spatialize2D(l Listener2D, pos math2d.Vec2, opts Spatial2DOptions) Spatial2D {
	return l.Spatialize(pos, opts)
}

func resolvePanningStrength(has bool, val float32) (float64, bool) {
	v := float64(val)
	if has {
		if math.IsNaN(v) || math.IsInf(v, 1) {
			return 1, true
		}
		if math.IsInf(v, -1) || v <= 0 {
			return 0, true
		}
		return min(v, 1), true
	}
	if v > 0 && !math.IsNaN(v) && !math.IsInf(v, 1) {
		return min(v, 1), true
	}
	return 1, false
}

func (l Listener2D) effectivePanningStrength(opts Spatial2DOptions) float64 {
	if s, ok := resolvePanningStrength(opts.HasPanningStrength, opts.PanningStrength); ok {
		return s
	}
	s, _ := resolvePanningStrength(l.HasPanningStrength, l.PanningStrength)
	return s
}

func (l Listener2D) effectivePanWidth(opts Spatial2DOptions, far float64, attenOn bool) float64 {
	if ow := float64(opts.PanWidth); ow > 0 && !math.IsNaN(ow) && !math.IsInf(ow, 1) {
		return ow
	}
	w := float64(l.PanWidth)
	if math.IsInf(w, 1) {
		return 0
	}
	if w > 0 && !math.IsNaN(w) {
		return w
	}
	if attenOn {
		return far
	}
	return 0
}

// Spatialize computes distance attenuation, optional directional source cone attenuation,
// stereo pan (scaled by PanningStrength), and Euclidean distance for a source at pos relative to l.
func (l Listener2D) Spatialize(pos math2d.Vec2, opts Spatial2DOptions) Spatial2D {
	near, far, rolloff, factor, farMode, attenOn := l.effectiveAttenuation(opts)

	dx := float64(pos.X) - float64(l.Position.X)
	dy := float64(pos.Y) - float64(l.Position.Y)
	d := math.Hypot(dx, dy)

	var distGain float64
	switch {
	case !attenOn:
		if math.IsNaN(d) {
			distGain = 0
		} else {
			distGain = 1
		}
	case math.IsNaN(d):
		distGain = 0
	case d <= near:
		distGain = 1
	case farMode == FarModeClamp:
		distGain = rolloffGainClamped(d, near, far, rolloff, factor)
	case d >= far:
		distGain = 0
	default:
		distGain = rolloffGain(d, near, far, rolloff, factor)
	}

	coneFactor := 1.0
	if distGain > 0 && !math.IsNaN(dx) && !math.IsNaN(dy) {
		coneFactor = sourceConeGain2D(dx, dy, opts)
	}
	gain := distGain * coneFactor
	if math.IsNaN(gain) {
		gain = 0
	} else {
		gain = min(max(gain, 0), 1)
	}

	var dist float32
	if !math.IsNaN(d) && !math.IsInf(d, 0) && d <= math.MaxFloat32 {
		dist = float32(d)
	}

	var pan float32
	width := l.effectivePanWidth(opts, far, attenOn)
	if width > 0 {
		vx, _ := l.toView(pos)
		p := vx / width
		if !math.IsNaN(p) {
			p = min(max(p, -1), 1) * l.effectivePanningStrength(opts)
			if !math.IsNaN(p) {
				pan = float32(min(max(p, -1), 1))
			}
		}
	}

	return Spatial2D{
		Gain:     float32(gain),
		Pan:      pan,
		Distance: dist,
	}
}

func norm2(x, y float64) (nx, ny float64, ok bool) {
	if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
		return 0, 0, false
	}
	m := max(math.Abs(x), math.Abs(y))
	if m <= 1e-12 {
		return 0, 0, false
	}
	sx, sy := x/m, y/m
	n := math.Hypot(sx, sy)
	if !(n > 0) || math.IsNaN(n) {
		return 0, 0, false
	}
	return sx / n, sy / n, true
}

// sourceConeGain2D returns the 2D directional emission cone gain in [0, 1].
// (dx, dy) is the offset from listener to source, so (-dx, -dy) points from source to listener.
func sourceConeGain2D(dx, dy float64, opts Spatial2DOptions) float64 {
	outer := float64(opts.OuterConeAngle)
	if !(outer > 0) || math.IsNaN(outer) || math.IsInf(outer, 0) {
		return 1
	}
	fwdX, fwdY, ok := norm2(float64(opts.SourceForward.X), float64(opts.SourceForward.Y))
	if !ok {
		return 1
	}
	var dirX, dirY float64
	if math.IsInf(dx, 0) || math.IsInf(dy, 0) {
		var ix, iy float64
		if math.IsInf(dx, 1) {
			ix = 1
		} else if math.IsInf(dx, -1) {
			ix = -1
		}
		if math.IsInf(dy, 1) {
			iy = 1
		} else if math.IsInf(dy, -1) {
			iy = -1
		}
		dirX, dirY, ok = norm2(ix, iy)
		if !ok {
			return 1
		}
	} else {
		dirX, dirY, ok = norm2(dx, dy)
		if !ok {
			return 1
		}
	}
	if outer > 2*math.Pi {
		outer = 2 * math.Pi
	}
	inner := float64(opts.InnerConeAngle)
	if !(inner > 0) || math.IsNaN(inner) {
		inner = 0
	} else if inner > outer {
		inner = outer
	}
	outerGain := float64(opts.OuterGain)
	if !(outerGain > 0) || math.IsNaN(outerGain) || math.IsInf(outerGain, -1) {
		outerGain = 0
	} else if outerGain > 1 || math.IsInf(outerGain, 1) {
		outerGain = 1
	}

	cosAngle := min(max(fwdX*(-dirX)+fwdY*(-dirY), -1), 1)
	angle := math.Acos(cosAngle)

	innerHalf := inner * 0.5
	outerHalf := outer * 0.5
	switch {
	case angle <= innerHalf:
		return 1
	case angle >= outerHalf:
		return outerGain
	default:
		t := (angle - innerHalf) / (outerHalf - innerHalf)
		return min(max(1+(outerGain-1)*t, 0), 1)
	}
}

// Pan returns where an effect at pos plays from, -1 for fully left through 0 for centered to 1 for fully right, as audio.Voice.Pan takes it: its offset across the view divided by PanWidth, clamped to [-1, 1] and scaled by PanningStrength. A pos with a NaN coordinate plays centered.
func (l Listener2D) Pan(pos math2d.Vec2) float32 {
	width := float64(l.PanWidth)
	if math.IsInf(width, 1) {
		return 0
	}
	if !(width > 0) {
		_, far, ok := l.span()
		if !ok {
			return 0
		}
		width = far
	}
	x, _ := l.toView(pos)
	p := x / width
	if math.IsNaN(p) {
		return 0
	}
	p = min(max(p, -1), 1) * l.effectivePanningStrength(Spatial2DOptions{})
	if math.IsNaN(p) {
		return 0
	}
	return float32(min(max(p, -1), 1))
}

// Gain returns the volume an effect at pos plays at, from 1 within Near to 0 at Far and beyond
// (or clamped at Far's unrescaled attenuation when FarMode is FarModeClamp), falling by Rolloff
// (shaped by RolloffFactor) between them. Rotation does not change it. A pos with a NaN coordinate
// is silent, and one with an infinite coordinate too unless attenuation is off or FarMode is FarModeClamp.
func (l Listener2D) Gain(pos math2d.Vec2) float32 {
	near, far, ok := l.span()
	if !ok {
		return 1
	}
	// Turning the view never changes the distance, so it is measured unturned, and a bad Rotation cannot silence an effect.
	d := math.Hypot(float64(pos.X)-float64(l.Position.X), float64(pos.Y)-float64(l.Position.Y))
	switch {
	case math.IsNaN(d):
		return 0
	case d <= near:
		return 1
	case l.FarMode == FarModeClamp:
		return float32(rolloffGainClamped(d, near, far, l.Rolloff, float64(l.RolloffFactor)))
	case d >= far:
		return 0
	}
	return float32(rolloffGain(d, near, far, l.Rolloff, float64(l.RolloffFactor)))
}

// rolloffGainClamped returns the unrescaled distance attenuation in [0, 1] for FarModeClamp,
// clamping d to [near, far] so a source at or beyond far keeps the gain reached at far.
func rolloffGainClamped(d, near, far float64, rolloff Rolloff, factor float64) float64 {
	dc := min(max(d, near), far)
	var g float64
	switch rolloff {
	case RolloffInverse:
		if !(factor > 0) || math.IsNaN(factor) || math.IsInf(factor, 0) {
			factor = 1
		}
		if near > 0 {
			g = near / (near + factor*(dc-near))
		} else {
			g = 1 - factor*(dc-near)/(far-near)
		}
	case RolloffExponential:
		if !(factor > 0) || math.IsNaN(factor) || math.IsInf(factor, 0) {
			factor = 2
		}
		if near > 0 {
			g = math.Pow(near/dc, factor)
		} else {
			g = math.Pow((far-dc)/far, factor)
		}
	default:
		if !(factor > 0) || math.IsNaN(factor) || math.IsInf(factor, 0) {
			factor = 1
		}
		g = 1 - factor*(dc-near)/(far-near)
	}
	if math.IsNaN(g) {
		return 0
	}
	return min(max(g, 0), 1)
}

// rolloffGain returns the distance attenuation in [0, 1] for d strictly between near and far
// (near >= 0, far > near, far finite). factor shapes RolloffInverse (default 1 when <= 0 or non-finite)
// and RolloffExponential (default 2 when <= 0 or non-finite).
func rolloffGain(d, near, far float64, rolloff Rolloff, factor float64) float64 {
	var g float64
	switch rolloff {
	case RolloffInverse:
		if near > 0 {
			if !(factor > 0) || math.IsNaN(factor) || math.IsInf(factor, 0) {
				factor = 1
			}
			rawD := near / (near + factor*(d-near))
			rawFar := near / (near + factor*(far-near))
			if denom := 1 - rawFar; denom > 0 {
				g = (rawD - rawFar) / denom
			} else {
				g = (far - d) / (far - near)
			}
		} else {
			g = (far - d) / (far - near)
		}
	case RolloffExponential:
		if !(factor > 0) || math.IsNaN(factor) || math.IsInf(factor, 0) {
			factor = 2
		}
		if near > 0 {
			rawD := math.Pow(near/d, factor)
			rawFar := math.Pow(near/far, factor)
			if denom := 1 - rawFar; denom > 0 {
				g = (rawD - rawFar) / denom
			} else {
				g = (far - d) / (far - near)
			}
		} else {
			g = math.Pow((far-d)/far, factor)
		}
	default:
		g = (far - d) / (far - near)
	}
	if math.IsNaN(g) {
		return 0
	}
	return min(max(g, 0), 1)
}

// Voice returns v with its volume scaled by Gain at pos and its pan set to Pan at pos, the voice an effect at pos plays with. Where the effect is silent, its volume is 0 and it is Muted, since audio plays a volume of 0 as full volume.
func (l Listener2D) Voice(pos math2d.Vec2, v audio.Voice) audio.Voice {
	v.Volume = voiceVolume(v.Volume) * l.Gain(pos)
	if !(v.Volume > 0) {
		v.Muted = true
	}
	v.Pan = l.Pan(pos)
	return v
}

// VoiceWithOptions returns v with its volume scaled by l.Spatialize(pos, opts).Gain and its pan
// set to l.Spatialize(pos, opts).Pan. Where the effect is silent, its volume is 0 and it is Muted.
func (l Listener2D) VoiceWithOptions(pos math2d.Vec2, v audio.Voice, opts Spatial2DOptions) audio.Voice {
	sp := l.Spatialize(pos, opts)
	v.Volume = voiceVolume(v.Volume) * sp.Gain
	if !(v.Volume > 0) {
		v.Muted = true
	}
	v.Pan = sp.Pan
	return v
}

// span returns Near and Far as float64, with ok false when attenuation is off.
func (l Listener2D) span() (near, far float64, ok bool) {
	near = float64(l.Near)
	if !(near > 0) {
		near = 0
	}
	far = float64(l.Far)
	if !(far > near) || math.IsInf(far, 1) {
		return 0, 0, false
	}
	return near, far, true
}

// toView returns pos's offset from the listener across (x, positive to the right) and down (y) the view, turned by Rotation as tilemap.Camera.WorldToView turns it. An infinite or NaN Rotation counts as 0.
func (l Listener2D) toView(pos math2d.Vec2) (x, y float64) {
	dx := float64(pos.X) - float64(l.Position.X)
	dy := float64(pos.Y) - float64(l.Position.Y)
	if l.Rotation == 0 || math.IsNaN(float64(l.Rotation)) || math.IsInf(float64(l.Rotation), 0) {
		return dx, dy
	}
	sin, cos := math.Sincos(float64(l.Rotation))
	return dx*cos + dy*sin, -dx*sin + dy*cos
}

// PlayAt plays the effect at pos in the world as l hears it: panned by l.Pan (adjusted by the mixer's mono and balance settings) and at v's volume times l.Gain, then the group's and the master volume, as Play does, and reports whether it played. It plays nothing where the effect is silent, beyond l's Far, and replaces v's pan. Use Effect.Play2D with Mixer.SetListener2D for playbacks whose pan, volume, and Doppler pitch follow a moving listener or source.
func (s *Effect) PlayAt(l Listener2D, pos math2d.Vec2, v audio.Voice) bool {
	return s.PlayAtWith(l, pos, v, PlayOptions{})
}

// PlayAtWith behaves like PlayAt while applying per-call concurrency, owner, and priority overrides from opts.
// Distance from l.Position to pos is recorded for ResolveFarthest concurrency groups.
func (s *Effect) PlayAtWith(l Listener2D, pos math2d.Vec2, v audio.Voice, opts PlayOptions) bool {
	if !s.playable() {
		return false
	}
	v = l.Voice(pos, v)
	if !(v.Volume > 0) {
		return false
	}
	d := math.Hypot(float64(pos.X)-float64(l.Position.X), float64(pos.Y)-float64(l.Position.Y))
	if math.IsNaN(d) || math.IsInf(d, 0) || d > math.MaxFloat32 {
		d = 0
	}
	_, ok := s.playInternal(v, float32(d), nil, nil, opts)
	if ok {
		s.emitCaption(v.Pan)
		var angle float32
		var hasAngle bool
		if vx, vy := l.toView(pos); !math.IsNaN(vx) && !math.IsNaN(vy) && math.Hypot(vx, vy) > 1e-6 {
			angle = float32(math.Atan2(vy, vx))
			hasAngle = true
		}
		loudness := v.Volume * s.m.gain(s.Group)
		s.emitCaptionEvent(opts, v.Pan, 0, angle, loudness, true, false, hasAngle)
	}
	return ok
}

// Spatial2DOptions customizes 2D spatialization for a single live Playback2D, such as per-source
// distance attenuation overrides, rolloff factor, panning strength/width, directional cones,
// Doppler tracking, and a distance low-pass cutoff.
type Spatial2DOptions struct {
	// Near overrides Listener2D.Near when > 0 and finite.
	Near float32
	// Far overrides Listener2D.Far when > 0 and finite.
	Far float32
	// HasFarMode selects FarMode over Listener2D.FarMode even when FarMode is FarModeCull.
	HasFarMode bool
	// FarMode overrides Listener2D.FarMode when HasFarMode is true or FarMode != FarModeCull.
	FarMode FarMode
	// HasRolloff selects Rolloff over Listener2D.Rolloff when true.
	HasRolloff bool
	// Rolloff overrides Listener2D.Rolloff when HasRolloff is true.
	Rolloff Rolloff
	// RolloffFactor overrides Listener2D.RolloffFactor when > 0 and finite.
	RolloffFactor float32
	// PanWidth overrides Listener2D.PanWidth when > 0 and finite.
	PanWidth float32
	// HasPanningStrength selects PanningStrength over Listener2D.PanningStrength even when PanningStrength is 0.
	HasPanningStrength bool
	// PanningStrength overrides Listener2D.PanningStrength in [0, 1] when HasPanningStrength is true or PanningStrength > 0.
	PanningStrength float32

	// SourceForward is the 2D direction a directional sound source emits toward.
	// When zero or non-finite, or when OuterConeAngle <= 0, the source is omnidirectional.
	SourceForward math2d.Vec2
	// InnerConeAngle is the full cone angle in radians (in [0, 2*Pi]) within which the directional
	// source plays at full cone gain (1). Clamped to [0, OuterConeAngle].
	InnerConeAngle float32
	// OuterConeAngle is the full cone angle in radians (in [0, 2*Pi]) beyond which the directional
	// source plays at OuterGain. Between InnerConeAngle and OuterConeAngle, cone gain interpolates
	// linearly from 1 to OuterGain. When <= 0, NaN, or infinite, directional cone attenuation is disabled.
	OuterConeAngle float32
	// OuterGain is the cone gain multiplier outside OuterConeAngle, clamped to [0, 1].
	OuterGain float32

	// Velocity is the source's initial 2D velocity in world units per second (used when Doppler is true).
	Velocity math2d.Vec2
	// Doppler enables live Doppler pitch shifting based on relative velocity between source and listener.
	Doppler bool
	// DopplerScale overrides Listener2D.DopplerScale when > 0 and finite.
	DopplerScale float32
	// FarCutoffHz is the distance low-pass cutoff frequency in hertz reached at Far; <= 0 disables distance filtering.
	FarCutoffHz float32
	// Occlusion is the initial 2D occlusion factor in [0, 1] (0 clear, 1 fully occluded) applied when
	// starting a Playback2D via Play2DOptions. Live updates can use Playback2D.SetOcclusion or Playback2D.Update.
	Occlusion float32
	// OcclusionCutoffHz is the initial 2D occlusion low-pass cutoff frequency in hertz (<= 0 disables
	// occlusion filtering) applied when starting a Playback2D via Play2DOptions.
	OcclusionCutoffHz float32
}

// SetListener2D sets the mixer's active 2D listener and refreshes every live Playback2D started
// through Effect.Play2D or Cue.Play2D: each playback updates its volume, live stereo pan, Doppler
// pitch rate (when enabled), and distance low-pass cutoff immediately.
func (m *Mixer) SetListener2D(l Listener2D) {
	if m == nil {
		return
	}
	m.listener2D = l
	for s := range m.sounds {
		if s.prune() == 0 {
			delete(m.sounds, s)
			continue
		}
		g := m.gain(s.Group)
		for _, p := range s.live {
			if p.spatial2D == nil {
				continue
			}
			p.spatial2D.listener = l
			p.spatial2D.recompute()
			p.distance = p.spatial2D.dist
			p.playback.SetVolume(p.effectiveVolume(g))
			setPlaybackPan(p.playback, m.effectivePan(p.spatial2D.pan))
			p.playback.SetCutoffHz(p.spatial2D.cutoffHz)
			if p.spatial2D.opts.Doppler {
				p.playback.SetRate(p.spatial2D.effectiveRate())
			}
		}
	}
	for _, f := range m.fading {
		if f.spatial2D == nil || ended(m.cx, f.playback) {
			continue
		}
		f.spatial2D.listener = l
		f.spatial2D.recompute()
		g := m.gain(f.effect.Group)
		f.playback.SetVolume(f.effectiveVolume(g))
		setPlaybackPan(f.playback, m.effectivePan(f.spatial2D.pan))
		f.playback.SetCutoffHz(f.spatial2D.cutoffHz)
		if f.spatial2D.opts.Doppler {
			f.playback.SetRate(f.spatial2D.effectiveRate())
		}
	}
}

// Listener2D returns the mixer's active 2D listener.
func (m *Mixer) Listener2D() Listener2D {
	if m == nil {
		return Listener2D{}
	}
	return m.listener2D
}

// Playback2D is a live 2D-positioned playback started by Effect.Play2D or Cue.Play2D.
// Moving the source via SetPosition, updating velocity via SetVelocity, or moving the listener via
// Mixer.SetListener2D recomputes its spatialization and updates its underlying audio.Playback volume,
// stereo pan, and (when Doppler is enabled) playback rate live while honoring mixer volumes,
// ducking, zones, mono/balance, pause, suspend, and background states.
//
// All methods on a nil or ended Playback2D are safe no-ops.
type Playback2D struct {
	effect            *Effect
	playback          voicePlayback
	entry             *playback
	fading            *fadingPlayback
	listener          Listener2D
	baseVolume        float32
	baseRate          float32
	dopplerRate       float32
	pos               math2d.Vec2
	vel               math2d.Vec2
	opts              Spatial2DOptions
	baseGain          float32
	gain              float32
	pan               float32
	dist              float32
	cutoffHz          float32
	occlusion         float32
	occlusionCutoffHz float32
}

func sanitizeOcclusion2D(factor, cutoffHz float32) (float32, float32) {
	if !finite32(factor) || factor <= 0 {
		factor = 0
	} else if factor > 1 {
		factor = 1
	}
	if !finite32(cutoffHz) || cutoffHz <= 0 {
		cutoffHz = 0
	}
	return factor, cutoffHz
}

// Play2D starts a live 2D playback of s at pos as l hears it, returning a Playback2D handle whose
// position, velocity, volume, stereo pan, and Doppler pitch can update while playing and refresh
// automatically on Mixer.SetListener2D. Like Effect.PlayAt, it starts nothing where silent or
// refused, returning an ended Playback2D holding no voice.
func (s *Effect) Play2D(l Listener2D, pos math2d.Vec2, v audio.Voice) *Playback2D {
	return s.Play2DOptions(l, pos, v, Spatial2DOptions{}, PlayOptions{})
}

// Play2DWith behaves like Play2D while applying per-call concurrency, owner, and priority overrides from opts.
func (s *Effect) Play2DWith(l Listener2D, pos math2d.Vec2, v audio.Voice, opts PlayOptions) *Playback2D {
	return s.Play2DOptions(l, pos, v, Spatial2DOptions{}, opts)
}

// Play2DOptions behaves like Play2DWith while also applying per-source 2D spatialization options
// such as distance attenuation overrides, Doppler tracking, and a distance low-pass cutoff.
func (s *Effect) Play2DOptions(l Listener2D, pos math2d.Vec2, v audio.Voice, spatial Spatial2DOptions, opts PlayOptions) *Playback2D {
	if !s.playable() {
		return &Playback2D{listener: l, pos: pos, vel: spatial.Velocity, opts: spatial, baseRate: voiceRate(v.Rate), dopplerRate: 1}
	}
	baseVol := voiceVolume(v.Volume)
	if v.Muted {
		baseVol = 0
	}
	occ, occCutoff := sanitizeOcclusion2D(spatial.Occlusion, spatial.OcclusionCutoffHz)
	pb := &Playback2D{
		effect:            s,
		listener:          l,
		baseVolume:        baseVol,
		baseRate:          voiceRate(v.Rate),
		dopplerRate:       1,
		pos:               pos,
		vel:               spatial.Velocity,
		opts:              spatial,
		occlusion:         occ,
		occlusionCutoffHz: occCutoff,
	}
	pb.recompute()
	_, ok := s.playInternal(v, pb.dist, nil, pb, opts)
	if ok {
		s.emitCaption(pb.pan)
		var angle float32
		var hasAngle bool
		if vx, vy := l.toView(pos); !math.IsNaN(vx) && !math.IsNaN(vy) && math.Hypot(vx, vy) > 1e-6 {
			angle = float32(math.Atan2(vy, vx))
			hasAngle = true
		}
		loudness := baseVol * pb.gain * s.m.gain(s.Group)
		s.emitCaptionEvent(opts, pb.pan, 0, angle, loudness, true, false, hasAngle)
	}
	return pb
}

// Play2D picks the cue's next variant and starts a live 2D playback of its effect at pos as l hears it.
func (c *Cue) Play2D(l Listener2D, pos math2d.Vec2) (CuePick, *Playback2D) {
	return c.Play2DOptions(l, pos, Spatial2DOptions{}, PlayOptions{})
}

// Play2DWith behaves like Cue.Play2D while applying per-call concurrency, owner, and priority overrides from opts.
func (c *Cue) Play2DWith(l Listener2D, pos math2d.Vec2, opts PlayOptions) (CuePick, *Playback2D) {
	return c.Play2DOptions(l, pos, Spatial2DOptions{}, opts)
}

// Play2DOptions behaves like Cue.Play2DWith while also applying per-source 2D spatialization options.
func (c *Cue) Play2DOptions(l Listener2D, pos math2d.Vec2, spatial Spatial2DOptions, opts PlayOptions) (CuePick, *Playback2D) {
	if c == nil {
		return CuePick{Index: -1}, &Playback2D{listener: l, pos: pos, vel: spatial.Velocity, opts: spatial, baseRate: 1, dopplerRate: 1}
	}
	pick := c.Pick()
	if !pick.Valid() || pick.Clip.Effect == nil {
		return pick, &Playback2D{listener: l, pos: pos, vel: spatial.Velocity, opts: spatial, baseRate: 1, dopplerRate: 1}
	}
	vol := float32(pick.Volume)
	if vol <= 0 {
		return pick, &Playback2D{listener: l, pos: pos, vel: spatial.Velocity, opts: spatial, baseRate: 1, dopplerRate: 1}
	}
	return pick, pick.Clip.Effect.Play2DOptions(l, pos, audio.Voice{Volume: vol, Rate: float32(pick.Pitch)}, spatial, c.mergePlayOptions(pick.Clip.Effect, opts))
}

func (l Listener2D) effectiveAttenuation(opts Spatial2DOptions) (near, far float64, rolloff Rolloff, factor float64, farMode FarMode, ok bool) {
	near = float64(l.Near)
	if on := float64(opts.Near); on > 0 && !math.IsInf(on, 1) {
		near = on
	}
	if !(near > 0) || math.IsInf(near, 1) {
		near = 0
	}
	far = float64(l.Far)
	if of := float64(opts.Far); of > 0 && !math.IsInf(of, 1) {
		far = of
	}
	farMode = l.FarMode
	if opts.HasFarMode || opts.FarMode != FarModeCull {
		farMode = opts.FarMode
	}
	if !(far > near) || math.IsInf(far, 1) {
		return 0, 0, l.Rolloff, 0, farMode, false
	}
	rolloff = l.Rolloff
	if opts.HasRolloff {
		rolloff = opts.Rolloff
	}
	factor = float64(l.RolloffFactor)
	if of := float64(opts.RolloffFactor); of > 0 && !math.IsInf(of, 1) {
		factor = of
	}
	return near, far, rolloff, factor, farMode, true
}

func (p *Playback2D) recompute() {
	l := p.listener
	near, far, _, _, _, attenOn := l.effectiveAttenuation(p.opts)

	sp := l.Spatialize(p.pos, p.opts)
	p.baseGain = sp.Gain
	occ := float64(p.occlusion)
	if math.IsNaN(occ) || occ <= 0 {
		occ = 0
	} else if occ >= 1 {
		occ = 1
	}
	gain := float64(sp.Gain) * (1 - occ)
	if math.IsNaN(gain) {
		gain = 0
	} else {
		gain = min(max(gain, 0), 1)
	}
	p.gain = float32(gain)
	p.pan = sp.Pan
	p.dist = sp.Distance

	var distCutoff float32
	if attenOn {
		dx := float64(p.pos.X) - float64(l.Position.X)
		dy := float64(p.pos.Y) - float64(l.Position.Y)
		distCutoff = DistanceCutoffHz(float32(math.Hypot(dx, dy)), float32(near), float32(far), p.opts.FarCutoffHz)
	}
	p.cutoffHz = minPositiveCutoff(distCutoff, p.occlusionCutoffHz)

	if p.opts.Doppler {
		scale := effectiveDopplerScale(l.DopplerScale, p.opts.DopplerScale)
		p.dopplerRate = DopplerFactor2D(l.Position, l.Velocity, p.pos, p.vel, l.SpeedOfSound, scale)
	} else {
		p.dopplerRate = 1
	}
}

func (p *Playback2D) effectiveRate() float32 {
	r := p.baseRate
	if !(r > 0) {
		r = 1
	}
	if p.opts.Doppler {
		r *= p.dopplerRate
	}
	return voiceRate(r)
}

// Position returns the playback's current 2D world position.
func (p *Playback2D) Position() math2d.Vec2 {
	if p == nil {
		return math2d.Vec2{}
	}
	return p.pos
}

// SetPosition moves the playback to pos, recomputes its 2D spatialization, and updates the
// underlying audio.Playback volume, pan, and (when Doppler is enabled) rate immediately.
func (p *Playback2D) SetPosition(pos math2d.Vec2) {
	if p == nil {
		return
	}
	p.pos = pos
	p.refresh()
}

// SetListener updates the 2D listener used by this playback and refreshes its volume, pan, Doppler rate, and cutoff.
func (p *Playback2D) SetListener(l Listener2D) {
	if p == nil {
		return
	}
	p.listener = l
	p.refresh()
}

// Velocity returns the playback's current 2D world velocity.
func (p *Playback2D) Velocity() math2d.Vec2 {
	if p == nil {
		return math2d.Vec2{}
	}
	return p.vel
}

// SetVelocity updates the playback's 2D world velocity and refreshes its Doppler rate when enabled.
func (p *Playback2D) SetVelocity(vel math2d.Vec2) {
	if p == nil {
		return
	}
	p.vel = vel
	p.refresh()
}

// Options returns the playback's per-source 2D spatialization options.
func (p *Playback2D) Options() Spatial2DOptions {
	if p == nil {
		return Spatial2DOptions{}
	}
	return p.opts
}

// SetOptions replaces the playback's per-source 2D spatialization options and refreshes immediately.
func (p *Playback2D) SetOptions(opts Spatial2DOptions) {
	if p == nil {
		return
	}
	prevDoppler := p.opts.Doppler
	p.opts = opts
	p.refresh()
	if prevDoppler && !opts.Doppler && !p.Ended() {
		p.playback.SetRate(p.effectiveRate())
	}
}

// Doppler reports whether Doppler pitch shifting is enabled on this playback.
func (p *Playback2D) Doppler() bool {
	if p == nil {
		return false
	}
	return p.opts.Doppler
}

// SetDoppler enables or disables Doppler pitch shifting on this playback and refreshes its rate.
func (p *Playback2D) SetDoppler(enabled bool) {
	if p == nil {
		return
	}
	prev := p.opts.Doppler
	p.opts.Doppler = enabled
	p.refresh()
	if prev && !enabled && !p.Ended() {
		p.playback.SetRate(p.effectiveRate())
	}
}

// FarCutoffHz returns the configured distance low-pass cutoff at Far (0 when disabled).
func (p *Playback2D) FarCutoffHz() float32 {
	if p == nil {
		return 0
	}
	return p.opts.FarCutoffHz
}

// SetFarCutoffHz sets the distance low-pass cutoff at Far and recomputes CutoffHz.
func (p *Playback2D) SetFarCutoffHz(hz float32) {
	if p == nil {
		return
	}
	p.opts.FarCutoffHz = hz
	p.refresh()
}

// CutoffHz returns the latest computed low-pass cutoff in hertz (combining distance rolloff and
// 2D occlusion filtering; 0 when bypassed).
func (p *Playback2D) CutoffHz() float32 {
	if p == nil {
		return 0
	}
	return p.cutoffHz
}

// SetOcclusion sets the 2D occlusion factor in [0, 1] (0 clear, 1 fully occluded; non-finite or
// negative clamps to 0 and > 1 clamps to 1) and an optional low-pass cutoff frequency in hertz
// (<= 0 or non-finite disables occlusion filtering). Gain scales by (1 - factor) and CutoffHz
// takes the lower positive cutoff between distance rolloff and occlusion, updating the underlying
// playback live.
func (p *Playback2D) SetOcclusion(factor, cutoffHz float32) {
	if p == nil {
		return
	}
	p.occlusion, p.occlusionCutoffHz = sanitizeOcclusion2D(factor, cutoffHz)
	p.refresh()
}

// Update updates the playback's listener, position, velocity, spatial options, and 2D occlusion
// in a single pass and refreshes the underlying audio voice once when any field changed.
func (p *Playback2D) Update(listener Listener2D, pos, vel math2d.Vec2, opts Spatial2DOptions, occlusion, occlusionCutoffHz float32) {
	if p == nil {
		return
	}
	occ, occCutoff := sanitizeOcclusion2D(occlusion, occlusionCutoffHz)
	if p.listener == listener && p.pos == pos && p.vel == vel && p.opts == opts &&
		p.occlusion == occ && p.occlusionCutoffHz == occCutoff {
		return
	}
	prevDoppler := p.opts.Doppler
	p.listener = listener
	p.pos = pos
	p.vel = vel
	p.opts = opts
	p.occlusion = occ
	p.occlusionCutoffHz = occCutoff
	p.refresh()
	if prevDoppler && !opts.Doppler && !p.Ended() {
		p.playback.SetRate(p.effectiveRate())
	}
}

// Occlusion returns the playback's current 2D occlusion factor in [0, 1] (0 clear, 1 fully occluded).
func (p *Playback2D) Occlusion() float32 {
	if p == nil {
		return 0
	}
	return p.occlusion
}

// OcclusionCutoffHz returns the playback's configured 2D occlusion low-pass cutoff in hertz (0 when disabled).
func (p *Playback2D) OcclusionCutoffHz() float32 {
	if p == nil {
		return 0
	}
	return p.occlusionCutoffHz
}

// Gain returns the playback's latest computed 2D spatial gain in [0, 1].
func (p *Playback2D) Gain() float32 {
	if p == nil {
		return 0
	}
	return p.gain
}

// Pan returns the playback's latest computed stereo pan in [-1, 1].
func (p *Playback2D) Pan() float32 {
	if p == nil {
		return 0
	}
	return p.pan
}

// Distance returns the playback's latest computed Euclidean distance to the listener.
func (p *Playback2D) Distance() float32 {
	if p == nil {
		return 0
	}
	return p.dist
}

// Rate returns the playback's effective playback rate including any active Doppler pitch shift.
func (p *Playback2D) Rate() float32 {
	if p == nil {
		return 0
	}
	return p.effectiveRate()
}

// SetRate updates the playback's base rate and reapplies Doppler scaling when enabled.
func (p *Playback2D) SetRate(rate float32) {
	if p == nil {
		return
	}
	p.baseRate = voiceRate(rate)
	if p.Ended() {
		return
	}
	p.playback.SetRate(p.effectiveRate())
}

// Stop stops the playback immediately. Calling Stop on a nil or already-ended Playback2D is a no-op.
func (p *Playback2D) Stop() {
	if p.Ended() {
		return
	}
	p.playback.Stop()
	p.effect.m.onPlaybackEnded()
}

// Ended reports whether the playback has finished, was stopped, or never started.
func (p *Playback2D) Ended() bool {
	if p == nil || p.playback == nil || p.effect == nil || p.effect.m == nil {
		return true
	}
	return ended(p.effect.m.cx, p.playback)
}

// Playing reports whether the playback is currently active.
func (p *Playback2D) Playing() bool { return !p.Ended() }

func (p *Playback2D) refresh() {
	if p == nil || p.effect == nil || p.effect.m == nil {
		return
	}
	p.recompute()
	if p.entry != nil {
		p.entry.distance = p.dist
	}
	if p.playback == nil || ended(p.effect.m.cx, p.playback) {
		return
	}
	g := p.effect.m.gain(p.effect.Group)
	var vol float32
	switch {
	case p.fading != nil:
		vol = p.fading.effectiveVolume(g)
	case p.entry != nil:
		vol = p.entry.effectiveVolume(g)
	default:
		vol = p.baseVolume * p.gain * g
	}
	p.playback.SetVolume(vol)
	setPlaybackPan(p.playback, p.effect.m.effectivePan(p.pan))
	p.playback.SetCutoffHz(p.cutoffHz)
	if p.opts.Doppler {
		p.playback.SetRate(p.effectiveRate())
	}
}

// PlayAt picks the cue's next variant, as Play does, and plays it at pos in the world as l hears it, as Effect.PlayAt does: at the variant's volume times l.Gain, panned by l.Pan, at the variant's pitch. It reports the pick and whether it played; beyond l's Far it plays nothing, though the pick still counts towards the cue's repeat avoidance.
func (c *Cue) PlayAt(l Listener2D, pos math2d.Vec2) (CuePick, bool) {
	return c.PlayAtWith(l, pos, PlayOptions{})
}

// PlayAtWith behaves like PlayAt while applying per-call concurrency, owner, and priority overrides from opts.
func (c *Cue) PlayAtWith(l Listener2D, pos math2d.Vec2, opts PlayOptions) (CuePick, bool) {
	if c == nil {
		return CuePick{Index: -1}, false
	}
	pick := c.Pick()
	if !pick.Valid() || pick.Clip.Effect == nil {
		return pick, false
	}
	vol := float32(pick.Volume)
	if vol <= 0 {
		return pick, false
	}
	return pick, pick.Clip.Effect.PlayAtWith(l, pos, audio.Voice{Volume: vol, Rate: float32(pick.Pitch)}, c.mergePlayOptions(pick.Clip.Effect, opts))
}
