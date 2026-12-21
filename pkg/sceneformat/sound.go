package sceneformat

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/sound/acoustics3d"
	"github.com/nsgo-dev/nsgo/audio"
)

// SoundComponentName is the canonical scene YAML component key for placed 2D and 3D sound emitters.
const SoundComponentName = "sound"

// IsSoundComponent reports whether name is the built-in "sound" component type.
func IsSoundComponent(name string) bool {
	return name == SoundComponentName
}

// SoundComponent returns the ComponentType schema for the built-in "sound" component, which places
// a positional 2D or 3D sound emitter referencing a .sound.yaml resource or audio clip on an object.
//
// Register it on a ComponentRegistry via RegisterSoundComponent so ParseWith validates sound fields
// and rejects unknown keys, wrong types, or out-of-range values.
func SoundComponent() ComponentType {
	return ComponentType{
		Name: SoundComponentName,
		Doc:  "Positional 2D or 3D sound emitter referencing a .sound.yaml resource or audio clip.",
		Fields: []Field{
			{Name: "sound", Kind: FieldString, Default: "", Doc: "Project-relative path to a .sound.yaml resource or audio clip."},
			{Name: "autoplay", Kind: FieldBool, Default: false, Doc: "Starts playing automatically while the listener is within far range."},
			{Name: "loop", Kind: FieldBool, Default: false, Doc: "Repeats playback until stopped or culled beyond far range."},
			{Name: "near", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Distance in world units up to which the emitter plays at full volume (0 uses resource or listener default)."},
			{Name: "far", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10, Doc: "Maximum distance in world units beyond which the emitter stops and holds no voice (0 disables culling)."},
			{Name: "farCutoffHz", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 50, Doc: "Distance low-pass cutoff frequency in hertz reached at far (0 disables distance filtering)."},
			{Name: "doppler", Kind: FieldBool, Default: false, Doc: "Enables Doppler pitch shifting based on relative velocity to the listener."},
			{Name: "bus", Kind: FieldString, Default: "", Doc: "Optional mixer bus override (empty uses the sound resource bus)."},
			{Name: "volume", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Playback volume multiplier in [0, 1]."},
			{Name: "disableOcclusion", Kind: FieldBool, Default: false, Doc: "Opts this 3D emitter out of acoustic occlusion and portal routing when true."},
			{Name: "sourceRadius", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Optional 3D emitter radius in world units for multi-ray soft-edge occlusion sampling (0 uses resource or engine default)."},
		},
	}
}

// RegisterSoundComponent registers the built-in "sound" component type on reg.
func RegisterSoundComponent(reg *ComponentRegistry) error {
	return reg.Register(SoundComponent())
}

// SoundComponentRegistry returns a new ComponentRegistry pre-populated with the built-in "sound" component.
func SoundComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterSoundComponent(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinSoundOnce sync.Once
	builtinSoundReg  *ComponentRegistry
)

func getBuiltinSoundReg() *ComponentRegistry {
	builtinSoundOnce.Do(func() {
		builtinSoundReg = SoundComponentRegistry()
	})
	return builtinSoundReg
}

// SoundEmitterSpec is the validated, resolved configuration of an object's sound emitter, whether
// authored via ObjectDoc.Sound or via the registered "sound" component.
type SoundEmitterSpec struct {
	Sound            string
	Autoplay         bool
	Loop             bool
	Near             float32
	Far              float32
	FarCutoffHz      float32
	Doppler          bool
	Bus              string
	Volume           float32
	DisableOcclusion bool
	SourceRadius     float32
}

// SoundAsset is a resolved playable sound returned by SoundResolver for a scene emitter.
// Supply either Effect or Cue (if both are set, Cue takes precedence). Resource optionally
// provides defaults from the parsed .sound.yaml file (spatial attenuation, cone, cutoff, doppler).
type SoundAsset struct {
	Effect   *sound.Effect
	Cue      *sound.Cue
	Resource *resource.Sound
}

// Valid reports whether a holds at least one playable Effect or Cue.
func (a SoundAsset) Valid() bool {
	return a.Cue != nil || a.Effect != nil
}

// SoundResolver may optionally be implemented by an AssetResolver to load sound emitters
// referenced by ObjectDoc.Sound or the built-in "sound" component.
type SoundResolver interface {
	Sound(path string) (SoundAsset, error)
}

// SoundMap is a SoundResolver backed by a map of project-relative sound paths to SoundAsset values.
type SoundMap map[string]SoundAsset

// Sound returns the resolved SoundAsset for path, or an error when absent or empty.
func (m SoundMap) Sound(path string) (SoundAsset, error) {
	a, ok := m[path]
	if !ok || !a.Valid() {
		return SoundAsset{}, fmt.Errorf("sound %q not found", path)
	}
	return a, nil
}

func resolveSoundComponent(objID string, raw any) (SoundEmitterSpec, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return SoundEmitterSpec{}, &ComponentError{
			Object:    objID,
			Component: SoundComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := getBuiltinSoundReg().Resolve(SoundComponentName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = objID
		}
		return SoundEmitterSpec{}, err
	}
	pathStr := resolved["sound"].(string)
	if pathStr == "" || !validFilePath(pathStr) {
		return SoundEmitterSpec{}, &ComponentError{
			Object:    objID,
			Component: SoundComponentName,
			Field:     "sound",
			Msg:       fmt.Sprintf("sound %q must be a slash-separated path relative to the project root", pathStr),
		}
	}
	near := float32(resolved["near"].(float64))
	far := float32(resolved["far"].(float64))
	if far > 0 && near > far {
		return SoundEmitterSpec{}, &ComponentError{
			Object:    objID,
			Component: SoundComponentName,
			Field:     "near",
			Msg:       fmt.Sprintf("near %v must not exceed far %v", near, far),
		}
	}
	return SoundEmitterSpec{
		Sound:            pathStr,
		Autoplay:         resolved["autoplay"].(bool),
		Loop:             resolved["loop"].(bool),
		Near:             near,
		Far:              far,
		FarCutoffHz:      float32(resolved["farCutoffHz"].(float64)),
		Doppler:          resolved["doppler"].(bool),
		Bus:              resolved["bus"].(string),
		Volume:           float32(resolved["volume"].(float64)),
		DisableOcclusion: resolved["disableOcclusion"].(bool),
		SourceRadius:     float32(resolved["sourceRadius"].(float64)),
	}, nil
}

// ExtractSoundEmitter extracts and validates the sound emitter configured on o (either via
// ObjectDoc.Sound or via o.Components["sound"]). It returns ok=false when o has neither.
func ExtractSoundEmitter(o *ObjectDoc) (SoundEmitterSpec, bool, error) {
	if o == nil {
		return SoundEmitterSpec{}, false, nil
	}
	raw, hasComp := o.Components[SoundComponentName]
	if o.Sound != nil && hasComp {
		return SoundEmitterSpec{}, false, fmt.Errorf("sceneformat: object %q sets both sound and components.%s", o.ID, SoundComponentName)
	}
	if hasComp {
		spec, err := resolveSoundComponent(o.ID, raw)
		if err != nil {
			return SoundEmitterSpec{}, false, err
		}
		return spec, true, nil
	}
	if o.Sound == nil {
		return SoundEmitterSpec{}, false, nil
	}
	vol := o.Sound.Volume
	if vol == 0 {
		vol = 1
	}
	return SoundEmitterSpec{
		Sound:            o.Sound.Sound,
		Autoplay:         o.Sound.Autoplay,
		Loop:             o.Sound.Loop,
		Near:             o.Sound.Near,
		Far:              o.Sound.Far,
		FarCutoffHz:      o.Sound.FarCutoffHz,
		Doppler:          o.Sound.Doppler,
		Bus:              o.Sound.Bus,
		Volume:           vol,
		DisableOcclusion: o.Sound.DisableOcclusion,
		SourceRadius:     o.Sound.SourceRadius,
	}, true, nil
}

func parseResourceRolloff(name string) (sound.Rolloff, bool) {
	switch name {
	case "linear":
		return sound.RolloffLinear, true
	case "inverse":
		return sound.RolloffInverse, true
	case "exponential":
		return sound.RolloffExponential, true
	default:
		return sound.RolloffLinear, false
	}
}

func effectiveEmitterParams(spec SoundEmitterSpec, res *resource.Sound, listenerNear, listenerFar float32) (near, far, farCutoffHz float32, rolloff sound.Rolloff, hasRolloff, doppler bool) {
	near = listenerNear
	far = listenerFar
	if res != nil {
		doppler = res.Doppler
		if res.Spatial != nil {
			if res.Spatial.Near > 0 {
				near = res.Spatial.Near
			}
			if res.Spatial.Far > 0 {
				far = res.Spatial.Far
			}
			if r, ok := parseResourceRolloff(res.Spatial.Rolloff); ok {
				rolloff, hasRolloff = r, true
			}
			if res.Spatial.FarCutoffHz > 0 {
				farCutoffHz = res.Spatial.FarCutoffHz
			}
		}
	}
	if spec.Near > 0 {
		near = spec.Near
	}
	if spec.Far > 0 {
		far = spec.Far
	}
	if spec.FarCutoffHz > 0 {
		farCutoffHz = spec.FarCutoffHz
	}
	if spec.Doppler {
		doppler = true
	}
	return near, far, farCutoffHz, rolloff, hasRolloff, doppler
}

// SoundEmitter2D is a live 2D scene sound emitter built from ObjectDoc.Sound or components.sound.
// Update tracks the object's world position and velocity, culls playback outside Far so culled
// emitters hold no voice, and automatically restarts looping emitters when the listener returns.
type SoundEmitter2D struct {
	Object     *BuiltObject
	ID         string
	Spec       SoundEmitterSpec
	Asset      SoundAsset
	pb         *sound.Playback2D
	active     bool
	playedOnce bool
	culled     bool
	pos        math2d.Vec2
	prevPos    math2d.Vec2
	hasPrevPos bool
	vel        math2d.Vec2
	cutoffHz   float32
}

func newSoundEmitter2D(bo *BuiltObject, spec SoundEmitterSpec, asset SoundAsset) *SoundEmitter2D {
	pos := math2d.Vec2{}
	if bo != nil {
		pos = bo.World.TransformPoint(math2d.V2(0, 0))
	}
	return &SoundEmitter2D{
		Object: bo,
		ID:     bo.ID,
		Spec:   spec,
		Asset:  asset,
		active: spec.Autoplay,
		pos:    pos,
	}
}

// Play activates the emitter so it starts on the next Update while within range.
func (e *SoundEmitter2D) Play() {
	if e == nil {
		return
	}
	e.active = true
	e.playedOnce = false
}

// Stop stops any active playback immediately and deactivates the emitter so it holds no voice.
func (e *SoundEmitter2D) Stop() {
	if e == nil {
		return
	}
	e.active = false
	if e.pb != nil {
		e.pb.Stop()
		e.pb = nil
	}
}

// Playing reports whether the emitter currently holds an active playing voice.
func (e *SoundEmitter2D) Playing() bool {
	return e != nil && e.pb != nil && e.pb.Playing()
}

// Culled reports whether the emitter was outside its Far range on the most recent Update.
func (e *SoundEmitter2D) Culled() bool {
	return e != nil && e.culled
}

// Playback returns the active *sound.Playback2D handle, or nil when stopped or culled outside Far.
func (e *SoundEmitter2D) Playback() *sound.Playback2D {
	if e == nil || e.pb == nil || e.pb.Ended() {
		return nil
	}
	return e.pb
}

// Position returns the emitter's latest world-space 2D position.
func (e *SoundEmitter2D) Position() math2d.Vec2 {
	if e == nil {
		return math2d.Vec2{}
	}
	return e.pos
}

// Velocity returns the emitter's latest estimated world-space 2D velocity.
func (e *SoundEmitter2D) Velocity() math2d.Vec2 {
	if e == nil {
		return math2d.Vec2{}
	}
	return e.vel
}

// CutoffHz returns the emitter's latest computed distance low-pass cutoff in hertz (0 when bypassed).
func (e *SoundEmitter2D) CutoffHz() float32 {
	if e == nil {
		return 0
	}
	return e.cutoffHz
}

// Update refreshes e against listener over elapsed time dt: updates world position and velocity,
// stops and releases playback outside Far, restarts looping emitters on re-entry, and updates live
// pan, volume, Doppler pitch, and distance low-pass cutoff.
func (e *SoundEmitter2D) Update(listener sound.Listener2D, dt time.Duration) {
	if e == nil {
		return
	}
	if e.Object.isDead() {
		e.Stop()
		return
	}
	pos := e.Object.World.TransformPoint(math2d.V2(0, 0))
	if e.hasPrevPos && dt > 0 {
		secs := dt.Seconds()
		vx := (float64(pos.X) - float64(e.prevPos.X)) / secs
		vy := (float64(pos.Y) - float64(e.prevPos.Y)) / secs
		if !math.IsNaN(vx) && !math.IsInf(vx, 0) && !math.IsNaN(vy) && !math.IsInf(vy, 0) {
			e.vel = math2d.V2(float32(vx), float32(vy))
		} else {
			e.vel = math2d.Vec2{}
		}
	} else if !e.hasPrevPos {
		e.vel = math2d.Vec2{}
	}
	e.pos = pos
	e.prevPos = pos
	e.hasPrevPos = true

	near, far, farCutoffHz, rolloff, hasRolloff, doppler := effectiveEmitterParams(e.Spec, e.Asset.Resource, listener.Near, listener.Far)
	d := math.Hypot(float64(pos.X)-float64(listener.Position.X), float64(pos.Y)-float64(listener.Position.Y))
	if far > 0 && (math.IsNaN(d) || d >= float64(far)) {
		e.culled = true
		e.cutoffHz = farCutoffHz
		if e.pb != nil {
			e.pb.Stop()
			e.pb = nil
		}
		return
	}
	e.culled = false
	e.cutoffHz = sound.DistanceCutoffHz(float32(d), near, far, farCutoffHz)

	if !e.active || !e.Asset.Valid() {
		if e.pb != nil {
			e.pb.Stop()
			e.pb = nil
		}
		return
	}

	spatial := sound.Spatial2DOptions{
		Near:        near,
		Far:         far,
		HasRolloff:  hasRolloff,
		Rolloff:     rolloff,
		Velocity:    e.vel,
		Doppler:     doppler,
		FarCutoffHz: farCutoffHz,
	}

	if e.pb != nil && !e.pb.Ended() {
		e.pb.SetOptions(spatial)
		e.pb.SetVelocity(e.vel)
		e.pb.SetPosition(pos)
		e.pb.SetListener(listener)
		e.cutoffHz = e.pb.CutoffHz()
		return
	}
	e.pb = nil
	if !e.Spec.Loop && e.playedOnce {
		return
	}
	e.start(listener, pos, spatial)
}

func (e *SoundEmitter2D) start(listener sound.Listener2D, pos math2d.Vec2, spatial sound.Spatial2DOptions) {
	vol := e.Spec.Volume
	if !(vol > 0) {
		return
	}
	if e.Asset.Cue != nil {
		pick := e.Asset.Cue.Pick()
		if pick.Valid() && pick.Clip.Effect != nil {
			v := audio.Voice{
				Volume: vol * float32(pick.Volume),
				Rate:   float32(pick.Pitch),
				Loop:   e.Spec.Loop,
			}
			if !(v.Volume > 0) {
				return
			}
			pb := pick.Clip.Effect.Play2DOptions(listener, pos, v, spatial, sound.PlayOptions{Owner: e.ID})
			if pb != nil && pb.Playing() {
				e.pb = pb
				e.playedOnce = true
				e.cutoffHz = pb.CutoffHz()
			}
		}
		return
	}
	if e.Asset.Effect != nil {
		v := audio.Voice{
			Volume: vol,
			Loop:   e.Spec.Loop,
		}
		pb := e.Asset.Effect.Play2DOptions(listener, pos, v, spatial, sound.PlayOptions{Owner: e.ID})
		if pb != nil && pb.Playing() {
			e.pb = pb
			e.playedOnce = true
			e.cutoffHz = pb.CutoffHz()
		}
	}
}

// SoundEmitter3D is a live 3D scene sound emitter attached to a scene3d.Node (under
// scene3d.AttachmentSoundEmitter). Update follows the node's world transform, culls playback
// beyond Far so culled emitters hold no voice, and restarts looping emitters on re-entry.
type SoundEmitter3D struct {
	Node       *scene3d.Node
	ID         string
	Spec       SoundEmitterSpec
	Asset      SoundAsset
	pb         *sound.Playback3D
	active     bool
	playedOnce bool
	culled     bool
	pos        sound.Vec3
	prevPos    sound.Vec3
	hasPrevPos bool
	vel        sound.Vec3
	cutoffHz   float32
}

// Play activates the 3D emitter so it starts on the next Update while within range.
func (e *SoundEmitter3D) Play() {
	if e == nil {
		return
	}
	e.active = true
	e.playedOnce = false
}

// Stop stops any active playback immediately and deactivates the emitter so it holds no voice.
func (e *SoundEmitter3D) Stop() {
	if e == nil {
		return
	}
	e.active = false
	if e.pb != nil {
		e.pb.Stop()
		e.pb = nil
	}
}

// Playing reports whether the emitter currently holds an active playing voice.
func (e *SoundEmitter3D) Playing() bool {
	return e != nil && e.pb != nil && e.pb.Playing()
}

// Culled reports whether the emitter was outside its Far range on the most recent Update.
func (e *SoundEmitter3D) Culled() bool {
	return e != nil && e.culled
}

// Playback returns the active *sound.Playback3D handle, or nil when stopped or culled outside Far.
func (e *SoundEmitter3D) Playback() *sound.Playback3D {
	if e == nil || e.pb == nil || e.pb.Ended() {
		return nil
	}
	return e.pb
}

// Position returns the emitter's latest world-space 3D position.
func (e *SoundEmitter3D) Position() sound.Vec3 {
	if e == nil {
		return sound.Vec3{}
	}
	return e.pos
}

// Velocity returns the emitter's latest estimated world-space 3D velocity.
func (e *SoundEmitter3D) Velocity() sound.Vec3 {
	if e == nil {
		return sound.Vec3{}
	}
	return e.vel
}

// CutoffHz returns the emitter's latest computed distance low-pass cutoff in hertz (0 when bypassed).
func (e *SoundEmitter3D) CutoffHz() float32 {
	if e == nil {
		return 0
	}
	return e.cutoffHz
}

// Update refreshes e against listener over elapsed time dt: reads Node.WorldTransform, estimates
// velocity for Doppler, stops and releases playback outside Far, restarts looping emitters on
// re-entry, and updates live volume, pan, Doppler pitch, and distance cutoff.
// Call Mixer.SetListener3D(listener) before or via SoundScene3D.Update so the mixer shares listener.
func (e *SoundEmitter3D) Update(listener sound.Listener3D, dt time.Duration) {
	if e == nil || e.Node == nil {
		return
	}
	if !e.Node.EffectiveEnabled() {
		e.hasPrevPos = false
		e.vel = sound.Vec3{}
		if e.pb != nil {
			e.pb.Stop()
			e.pb = nil
		}
		return
	}
	wt := e.Node.WorldTransform()
	pos := sound.Vec3(wt.Pos)
	if e.hasPrevPos && dt > 0 {
		secs := dt.Seconds()
		vx := (float64(pos.X) - float64(e.prevPos.X)) / secs
		vy := (float64(pos.Y) - float64(e.prevPos.Y)) / secs
		vz := (float64(pos.Z) - float64(e.prevPos.Z)) / secs
		if !math.IsNaN(vx) && !math.IsInf(vx, 0) &&
			!math.IsNaN(vy) && !math.IsInf(vy, 0) &&
			!math.IsNaN(vz) && !math.IsInf(vz, 0) {
			e.vel = sound.V3(float32(vx), float32(vy), float32(vz))
		} else {
			e.vel = sound.Vec3{}
		}
	} else if !e.hasPrevPos {
		e.vel = sound.Vec3{}
	}
	e.pos = pos
	e.prevPos = pos
	e.hasPrevPos = true

	near, far, farCutoffHz, rolloff, hasRolloff, doppler := effectiveEmitterParams(e.Spec, e.Asset.Resource, listener.Near, listener.Far)
	dx := float64(pos.X) - float64(listener.Position.X)
	dy := float64(pos.Y) - float64(listener.Position.Y)
	dz := float64(pos.Z) - float64(listener.Position.Z)
	d := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if far > 0 && (math.IsNaN(d) || d >= float64(far)) {
		e.culled = true
		e.cutoffHz = farCutoffHz
		if e.pb != nil {
			e.pb.Stop()
			e.pb = nil
		}
		return
	}
	e.culled = false
	e.cutoffHz = sound.DistanceCutoffHz(float32(d), near, far, farCutoffHz)

	if !e.active || !e.Asset.Valid() {
		if e.pb != nil {
			e.pb.Stop()
			e.pb = nil
		}
		return
	}

	spatial := sound.Spatial3DOptions{
		Near:             near,
		Far:              far,
		HasRolloff:       hasRolloff,
		Rolloff:          rolloff,
		Velocity:         e.vel,
		Doppler:          doppler,
		FarCutoffHz:      farCutoffHz,
		DisableOcclusion: e.Spec.DisableOcclusion,
		SourceRadius:     e.Spec.SourceRadius,
	}
	if e.Asset.Resource != nil && e.Asset.Resource.Spatial != nil {
		if cone := e.Asset.Resource.Spatial.Cone; cone != nil {
			fwd := wt.Rot.RotateVec3(math3d.Vec3{Z: -1})
			spatial.SourceForward = sound.Vec3(fwd)
			spatial.InnerConeAngle = cone.Inner
			spatial.OuterConeAngle = cone.Outer
			spatial.OuterGain = cone.OuterGain
		}
		if occ := e.Asset.Resource.Spatial.Occlusion; occ != nil {
			if occ.Disabled {
				spatial.DisableOcclusion = true
			}
			if spatial.SourceRadius <= 0 && occ.SourceRadius > 0 {
				spatial.SourceRadius = occ.SourceRadius
			}
			if occ.SampleRays > 0 {
				spatial.SampleRays = occ.SampleRays
			}
		}
	}

	if e.pb != nil && !e.pb.Ended() {
		e.pb.SetOptions(spatial)
		e.pb.SetVelocity(e.vel)
		e.pb.SetPosition(pos)
		e.cutoffHz = e.pb.CutoffHz()
		return
	}
	e.pb = nil
	if !e.Spec.Loop && e.playedOnce {
		return
	}
	e.start(pos, spatial)
}

func (e *SoundEmitter3D) start(pos sound.Vec3, spatial sound.Spatial3DOptions) {
	vol := e.Spec.Volume
	if !(vol > 0) {
		return
	}
	if e.Asset.Cue != nil {
		pick := e.Asset.Cue.Pick()
		if pick.Valid() && pick.Clip.Effect != nil {
			v := audio.Voice{
				Volume: vol * float32(pick.Volume),
				Rate:   float32(pick.Pitch),
				Loop:   e.Spec.Loop,
			}
			if !(v.Volume > 0) {
				return
			}
			pb := pick.Clip.Effect.Play3DWith(pos, v, spatial, sound.PlayOptions{Owner: e.ID})
			if pb != nil && pb.Playing() {
				e.pb = pb
				e.playedOnce = true
				e.cutoffHz = pb.CutoffHz()
			}
		}
		return
	}
	if e.Asset.Effect != nil {
		v := audio.Voice{
			Volume: vol,
			Loop:   e.Spec.Loop,
		}
		pb := e.Asset.Effect.Play3DWith(pos, v, spatial, sound.PlayOptions{Owner: e.ID})
		if pb != nil && pb.Playing() {
			e.pb = pb
			e.playedOnce = true
			e.cutoffHz = pb.CutoffHz()
		}
	}
}

// SoundPortal3D is a live 3D acoustic portal built from ObjectDoc.SoundPortal and attached to a
// scene3d.Node under scene3d.AttachmentSoundPortal.
type SoundPortal3D struct {
	Node   *scene3d.Node
	ID     string
	Portal sound.AcousticPortal
}

// SoundScene3D holds the 3D sound emitters, sound zones, acoustic portals, acoustic materials,
// and optional AcousticEngine built from a SceneDoc and its Nodes3D.
type SoundScene3D struct {
	Emitters    []*SoundEmitter3D
	ByID        map[string]*SoundEmitter3D
	Zones       *sound.ZoneRouter
	Portals     []*SoundPortal3D
	PortalsByID map[string]*SoundPortal3D
	Materials   map[string]sound.AcousticMaterial
	Acoustics   *sound.AcousticEngine
	Mixer       *sound.Mixer
	Software    *sound.SoftwareMixer
}

// Resolve converts m into a sound.AcousticMaterial, starting from Preset (or DefaultAcousticMaterial)
// and applying any explicitly set Transmission, Absorption, or LowPassHz overrides.
func (m *AcousticMaterialDoc) Resolve() sound.AcousticMaterial {
	if m == nil {
		return sound.DefaultAcousticMaterial()
	}
	mat := sound.DefaultAcousticMaterial()
	if m.Preset != "" {
		if preset, ok := sound.AcousticMaterialByName(m.Preset); ok {
			mat = preset
		}
	}
	if m.Transmission != nil {
		mat.Transmission = *m.Transmission
	}
	if m.Absorption != nil {
		mat.Absorption = *m.Absorption
	}
	if m.LowPassHz != nil {
		mat.LowPassHz = *m.LowPassHz
	}
	return mat
}

// BuildSoundEmitters3D builds all 3D sound emitters (from ObjectDoc.Sound and components.sound),
// sound zones (from ObjectDoc.SoundZone), acoustic portals (from ObjectDoc.SoundPortal), and
// collider acoustic materials (from ObjectDoc.AcousticMaterial) from doc against the node tree
// nodes built by BuildNodes3D, attaching each *SoundEmitter3D, sound.Zone, and *SoundPortal3D to
// its *scene3d.Node under scene3d.AttachmentSoundEmitter, AttachmentSoundZone, and AttachmentSoundPortal.
func BuildSoundEmitters3D(doc *SceneDoc, nodes *Nodes3D, resolver SoundResolver) (*SoundScene3D, error) {
	if doc == nil || nodes == nil {
		return &SoundScene3D{
			ByID:        map[string]*SoundEmitter3D{},
			PortalsByID: map[string]*SoundPortal3D{},
			Materials:   map[string]sound.AcousticMaterial{},
		}, nil
	}
	out := &SoundScene3D{
		ByID:        map[string]*SoundEmitter3D{},
		PortalsByID: map[string]*SoundPortal3D{},
		Materials:   map[string]sound.AcousticMaterial{},
	}
	cache := map[string]SoundAsset{}
	resolve := func(p string) (SoundAsset, error) {
		if resolver == nil {
			return SoundAsset{}, nil
		}
		if a, ok := cache[p]; ok {
			return a, nil
		}
		a, err := resolver.Sound(p)
		if err != nil {
			return SoundAsset{}, fmt.Errorf("sceneformat: resolve sound %q: %w", p, err)
		}
		cache[p] = a
		return a, nil
	}

	var zones []sound.Zone
	for li := range doc.Layers {
		l := &doc.Layers[li]
		var walkErr error
		WalkObjects(l.Objects, func(o, _ *ObjectDoc) bool {
			node := nodes.Objects[o.ID]
			spec, hasEmitter, err := ExtractSoundEmitter(o)
			if err != nil {
				walkErr = objectErr(l.Name, o.ID, err)
				return false
			}
			if hasEmitter && node != nil {
				asset, rerr := resolve(spec.Sound)
				if rerr != nil {
					walkErr = objectErr(l.Name, o.ID, rerr)
					return false
				}
				em := &SoundEmitter3D{
					Node:   node,
					ID:     o.ID,
					Spec:   spec,
					Asset:  asset,
					active: spec.Autoplay,
					pos:    sound.Vec3(node.WorldTransform().Pos),
				}
				node.SetAttachment(scene3d.AttachmentSoundEmitter, em)
				out.Emitters = append(out.Emitters, em)
				out.ByID[o.ID] = em
			}
			if o.SoundZone != nil && node != nil {
				z := buildSoundZone3D(o, node.WorldTransform())
				node.SetAttachment(scene3d.AttachmentSoundZone, z)
				zones = append(zones, z)
			}
			if o.SoundPortal != nil && node != nil {
				p := buildSoundPortal3D(o, node.WorldTransform())
				sp := &SoundPortal3D{Node: node, ID: o.ID, Portal: p}
				node.SetAttachment(scene3d.AttachmentSoundPortal, sp)
				out.Portals = append(out.Portals, sp)
				out.PortalsByID[o.ID] = sp
			}
			if o.AcousticMaterial != nil {
				out.Materials[o.ID] = o.AcousticMaterial.Resolve()
			}
			return true
		})
		if walkErr != nil {
			return nil, walkErr
		}
	}
	if len(zones) > 0 {
		out.Zones = sound.NewZoneRouter("", zones...)
	}
	return out, nil
}

// EnablePhysicsAcoustics installs a physics3d-backed sound.AcousticEngine on s (and on s.Mixer
// when set), automatically binding s.Zones, s.Portals, and s.Materials (keyed by physics3d.Body.Tag)
// so Update drives live occlusion, obstruction, doorway portal routing, and early reflections.
func (s *SoundScene3D) EnablePhysicsAcoustics(world *physics3d.World, layerMask physics3d.LayerMask, cfg sound.AcousticConfig) *sound.AcousticEngine {
	if s == nil {
		return nil
	}
	var lookup func(physics3d.RaycastHit) sound.AcousticMaterial
	if len(s.Materials) > 0 {
		mats := s.Materials
		lookup = func(h physics3d.RaycastHit) sound.AcousticMaterial {
			if h.Body != nil && h.Body.Tag != "" {
				if mat, ok := mats[h.Body.Tag]; ok {
					return mat
				}
			}
			return sound.DefaultAcousticMaterial()
		}
	}
	cfg.Occluder = acoustics3d.NewPhysics3DOccluder(world, layerMask, lookup)
	eng := sound.NewAcousticEngine(cfg)
	if s.Zones != nil {
		eng.SetZoneRouter(s.Zones)
	}
	if len(s.Portals) > 0 {
		portals := make([]sound.AcousticPortal, len(s.Portals))
		for i, p := range s.Portals {
			portals[i] = p.Portal
		}
		eng.SetPortals(portals...)
	}
	s.Acoustics = eng
	if s.Mixer != nil {
		s.Mixer.SetAcoustics(eng)
	}
	return eng
}

// SetPortalOpenness updates the openness in [0, 1] of portal id on both s.PortalsByID and s.Acoustics,
// returning whether a matching portal was found.
func (s *SoundScene3D) SetPortalOpenness(id string, openness float32) bool {
	if s == nil || id == "" {
		return false
	}
	found := false
	if sp, ok := s.PortalsByID[id]; ok && sp != nil {
		if openness != openness {
			openness = 0
		} else {
			openness = min(max(openness, 0), 1)
		}
		sp.Portal.Openness = openness
		found = true
	}
	if s.Acoustics != nil && s.Acoustics.SetPortalOpenness(id, openness) {
		found = true
	}
	return found
}

// Update refreshes Mixer's 3D listener (when Mixer is set), updates every 3D sound emitter,
// steps SoundZones against listener.Position, syncs dynamic SoundPortal transforms, and steps
// 3D acoustic propagation (occlusion, obstruction, portals, and early reflections) when Acoustics is set.
func (s *SoundScene3D) Update(listener sound.Listener3D, dt time.Duration) {
	if s == nil {
		return
	}
	if s.Acoustics != nil {
		if s.Zones != nil {
			s.Acoustics.SetZoneRouter(s.Zones)
		}
		for _, sp := range s.Portals {
			if sp == nil || sp.Node == nil {
				continue
			}
			wt := sp.Node.WorldTransform()
			pos := sound.Vec3(wt.Pos)
			nrm := sound.Vec3(wt.Rot.RotateVec3(math3d.Vec3{Z: -1}))
			up := sound.Vec3(wt.Rot.RotateVec3(math3d.Vec3{Y: 1}))
			sp.Portal.Position = pos
			sp.Portal.Normal = nrm
			sp.Portal.Up = up
			s.Acoustics.SetPortalTransform(sp.ID, pos, nrm, up)
		}
		if s.Mixer != nil && s.Mixer.Acoustics() != s.Acoustics {
			s.Mixer.SetAcoustics(s.Acoustics)
		}
	}
	if s.Mixer != nil {
		s.Mixer.SetListener3D(listener)
	}
	for _, em := range s.Emitters {
		em.Update(listener, dt)
	}
	if s.Zones != nil {
		s.Zones.Step3D(listener.Position, dt)
		if s.Mixer != nil {
			s.Zones.ApplyMixer(s.Mixer)
			if buses := s.emitterBuses(); len(buses) > 0 {
				s.Zones.ApplyMixerSends(s.Mixer, buses...)
			}
		}
		if s.Software != nil {
			s.Zones.ApplySoftware(s.Software)
		}
	}
	if s.Acoustics != nil {
		if s.Mixer != nil {
			s.Mixer.StepAcoustics(dt)
			for _, em := range s.Emitters {
				if em != nil && em.pb != nil && !em.pb.Ended() {
					em.cutoffHz = em.pb.CutoffHz()
				}
			}
		} else {
			s.Acoustics.StepListener(listener, dt)
		}
	}
}

func (s *SoundScene3D) emitterBuses() []string {
	if s == nil || len(s.Emitters) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	add := func(bus string) {
		if bus == "" {
			return
		}
		if _, ok := seen[bus]; !ok {
			seen[bus] = struct{}{}
			out = append(out, bus)
		}
	}
	for _, em := range s.Emitters {
		if em == nil {
			continue
		}
		add(em.Spec.Bus)
		if em.Asset.Effect != nil {
			add(em.Asset.Effect.Group)
		}
		if em.Asset.Resource != nil {
			add(em.Asset.Resource.Bus)
		}
	}
	return out
}

// StopAll stops every 3D sound emitter in s so no active playbacks remain.
func (s *SoundScene3D) StopAll() {
	if s == nil {
		return
	}
	for _, em := range s.Emitters {
		em.Stop()
	}
}

func buildSoundZone2D(o *ObjectDoc, world math2d.Affine) sound.Zone {
	z := o.SoundZone
	pos := world.TransformPoint(math2d.V2(0, 0))
	_, _, _, sx, sy, ok := decomposeTRS(world)
	if !ok {
		sx, sy = o.EffectiveScaleX(), o.EffectiveScaleY()
	}
	sx, sy = float32(math.Abs(float64(sx))), float32(math.Abs(float64(sy)))
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	var shape sound.ZoneShape
	if z.Radius > 0 {
		r := z.Radius * max(sx, sy)
		shape = sound.CircleZone{Center: pos, Radius: r}
	} else {
		w, h := z.Size[0], z.Size[1]
		if w > 0 || h > 0 {
			if w <= 0 {
				w = 1
			}
			if h <= 0 {
				h = 1
			}
			w *= sx
			h *= sy
		} else {
			w, h = sx, sy
		}
		shape = sound.RectZone{
			X:      pos.X - w*0.5,
			Y:      pos.Y - h*0.5,
			Width:  w,
			Height: h,
		}
	}
	return sound.Zone{
		Name:                o.ID,
		Shape:               shape,
		Bus:                 z.Bus,
		ReverbSend:          z.ReverbSend,
		SendBus:             z.SendBus,
		Fade:                time.Duration(float64(z.Fade) * float64(time.Second)),
		Priority:            z.Priority,
		Absorption:          z.Absorption,
		EarlyReflectionGain: z.EarlyReflections,
	}
}

func buildSoundZone3D(o *ObjectDoc, wt math3d.Transform) sound.Zone {
	z := o.SoundZone
	pos := sound.Vec3(wt.Pos)
	sx := float32(math.Abs(float64(wt.Scale.X)))
	sy := float32(math.Abs(float64(wt.Scale.Y)))
	sz := float32(math.Abs(float64(wt.Scale.Z)))
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	if sz == 0 {
		sz = 1
	}
	var shape sound.ZoneShape
	if z.Radius > 0 {
		r := z.Radius * max(sx, max(sy, sz))
		shape = sound.SphereZone{Center: pos, Radius: r}
	} else {
		w, h, d := z.Size[0], z.Size[1], z.Size[2]
		if w > 0 || h > 0 || d > 0 {
			if w <= 0 {
				w = 1
			}
			if h <= 0 {
				h = 1
			}
			if d <= 0 {
				d = 1
			}
			w *= sx
			h *= sy
			d *= sz
		} else {
			w, h, d = sx, sy, sz
			if o.Depth > 0 {
				d = o.Depth * sz
			}
		}
		shape = sound.BoxZoneFromCenterSize(pos, sound.V3(w, h, d))
	}
	return sound.Zone{
		Name:                o.ID,
		Shape:               shape,
		Bus:                 z.Bus,
		ReverbSend:          z.ReverbSend,
		SendBus:             z.SendBus,
		Fade:                time.Duration(float64(z.Fade) * float64(time.Second)),
		Priority:            z.Priority,
		Absorption:          z.Absorption,
		EarlyReflectionGain: z.EarlyReflections,
	}
}

func buildSoundPortal3D(o *ObjectDoc, wt math3d.Transform) sound.AcousticPortal {
	sp := o.SoundPortal
	sx := float32(math.Abs(float64(wt.Scale.X)))
	sy := float32(math.Abs(float64(wt.Scale.Y)))
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	w, h := sp.Size[0], sp.Size[1]
	if w > 0 || h > 0 {
		if w <= 0 {
			w = 2
		}
		if h <= 0 {
			h = 2.5
		}
		w *= sx
		h *= sy
	} else {
		w, h = 2*sx, 2.5*sy
	}
	var closedMat sound.AcousticMaterial
	if sp.ClosedMaterial != "" {
		if mat, ok := sound.AcousticMaterialByName(sp.ClosedMaterial); ok {
			closedMat = mat
		}
	}
	return sound.AcousticPortal{
		ID:             o.ID,
		ZoneA:          sp.ZoneA,
		ZoneB:          sp.ZoneB,
		Position:       sound.Vec3(wt.Pos),
		Normal:         sound.Vec3(wt.Rot.RotateVec3(math3d.Vec3{Z: -1})),
		Up:             sound.Vec3(wt.Rot.RotateVec3(math3d.Vec3{Y: 1})),
		Width:          w,
		Height:         h,
		Openness:       sp.EffectiveOpenness(),
		ClosedMaterial: closedMat,
	}
}

// ExtractSoundPortals3D extracts all ObjectDoc.SoundPortal apertures from doc in document order.
func ExtractSoundPortals3D(doc *SceneDoc) []sound.AcousticPortal {
	if doc == nil {
		return nil
	}
	var out []sound.AcousticPortal
	var visit func(objs []ObjectDoc, parent math3d.Transform)
	visit = func(objs []ObjectDoc, parent math3d.Transform) {
		for i := range objs {
			o := &objs[i]
			local := ObjectLocalTransform3D(o)
			world := composeTransform3D(parent, local)
			if o.SoundPortal != nil {
				out = append(out, buildSoundPortal3D(o, world))
			}
			if len(o.Children) > 0 {
				visit(o.Children, world)
			}
		}
	}
	for li := range doc.Layers {
		visit(doc.Layers[li].Objects, math3d.TransformIdentity())
	}
	return out
}

// ExtractAcousticMaterials extracts all ObjectDoc.AcousticMaterial entries from doc keyed by object ID.
func ExtractAcousticMaterials(doc *SceneDoc) map[string]sound.AcousticMaterial {
	if doc == nil {
		return nil
	}
	out := map[string]sound.AcousticMaterial{}
	for li := range doc.Layers {
		WalkObjects(doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			if o.AcousticMaterial != nil {
				out[o.ID] = o.AcousticMaterial.Resolve()
			}
			return true
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ExtractSoundZones2D extracts all ObjectDoc.SoundZone regions from doc in document order as 2D sound.Zone values.
func ExtractSoundZones2D(doc *SceneDoc) []sound.Zone {
	if doc == nil {
		return nil
	}
	var out []sound.Zone
	var visit func(objs []ObjectDoc, parent math2d.Affine)
	visit = func(objs []ObjectDoc, parent math2d.Affine) {
		for i := range objs {
			o := &objs[i]
			world := parent.Mul(objectLocalAffine(o))
			if o.SoundZone != nil {
				out = append(out, buildSoundZone2D(o, world))
			}
			if len(o.Children) > 0 {
				visit(o.Children, world)
			}
		}
	}
	for li := range doc.Layers {
		visit(doc.Layers[li].Objects, math2d.Identity())
	}
	return out
}

// ExtractSoundZones3D extracts all ObjectDoc.SoundZone regions from doc in document order as 3D sound.Zone values.
func ExtractSoundZones3D(doc *SceneDoc) []sound.Zone {
	if doc == nil {
		return nil
	}
	var out []sound.Zone
	var visit func(objs []ObjectDoc, parent math3d.Transform)
	visit = func(objs []ObjectDoc, parent math3d.Transform) {
		for i := range objs {
			o := &objs[i]
			local := ObjectLocalTransform3D(o)
			world := composeTransform3D(parent, local)
			if o.SoundZone != nil {
				out = append(out, buildSoundZone3D(o, world))
			}
			if len(o.Children) > 0 {
				visit(o.Children, world)
			}
		}
	}
	for li := range doc.Layers {
		visit(doc.Layers[li].Objects, math3d.TransformIdentity())
	}
	return out
}

func extractSubtreeSoundEmitters2D(layerName string, objs []*BuiltObject, resolver AssetResolver, attach bool) ([]*SoundEmitter2D, error) {
	sr, hasSR := resolver.(SoundResolver)
	cache := map[string]SoundAsset{}
	resolve := func(p string) (SoundAsset, error) {
		if !hasSR {
			return SoundAsset{}, nil
		}
		if a, ok := cache[p]; ok {
			return a, nil
		}
		a, err := sr.Sound(p)
		if err != nil {
			return SoundAsset{}, fmt.Errorf("sceneformat: resolve sound %q: %w", p, err)
		}
		cache[p] = a
		return a, nil
	}
	var out []*SoundEmitter2D
	var visit func(list []*BuiltObject) error
	visit = func(list []*BuiltObject) error {
		for _, bo := range list {
			spec, has, err := ExtractSoundEmitter(bo.Doc)
			if err != nil {
				return objectErr(layerName, bo.ID, err)
			}
			if has {
				asset, err := resolve(spec.Sound)
				if err != nil {
					return objectErr(layerName, bo.ID, err)
				}
				em := newSoundEmitter2D(bo, spec, asset)
				if attach {
					bo.SoundEmitter = em
				}
				out = append(out, em)
			}
			if len(bo.Children) > 0 {
				if err := visit(bo.Children); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := visit(objs); err != nil {
		return nil, err
	}
	return out, nil
}

func extractBuiltSoundEmitters2D(built *BuiltScene, resolver AssetResolver) ([]*SoundEmitter2D, error) {
	var out []*SoundEmitter2D
	for _, bl := range built.Layers {
		ems, err := extractSubtreeSoundEmitters2D(bl.Name, bl.Objects, resolver, true)
		if err != nil {
			return nil, err
		}
		out = append(out, ems...)
	}
	return out, nil
}

// BindSounds resolves all unbound 2D sound emitters on s using resolver.
func (s *BuiltScene) BindSounds(resolver SoundResolver) error {
	if s == nil || resolver == nil {
		return nil
	}
	cache := map[string]SoundAsset{}
	for _, em := range s.SoundEmitters {
		if em == nil {
			continue
		}
		if a, ok := cache[em.Spec.Sound]; ok {
			em.Asset = a
			continue
		}
		a, err := resolver.Sound(em.Spec.Sound)
		if err != nil {
			return fmt.Errorf("sceneformat: object %q resolve sound %q: %w", em.ID, em.Spec.Sound, err)
		}
		cache[em.Spec.Sound] = a
		em.Asset = a
	}
	return nil
}

// UpdateSounds refreshes SoundMixer's 2D listener (when set), updates every 2D sound emitter against
// listener over dt (handling live pan, Doppler, distance cutoff, and distance culling beyond Far),
// and steps SoundZones against listener.Position.
func (s *BuiltScene) UpdateSounds(listener sound.Listener2D, dt time.Duration) {
	if s == nil {
		return
	}
	if s.SoundMixer != nil {
		s.SoundMixer.SetListener2D(listener)
	}
	for _, em := range s.SoundEmitters {
		if em == nil || em.Object.isDead() {
			if em != nil {
				em.Stop()
			}
			continue
		}
		em.Update(listener, dt)
	}
	if s.SoundZones != nil {
		s.SoundZones.Step2D(listener.Position, dt)
		if s.SoundMixer != nil {
			s.SoundZones.ApplyMixer(s.SoundMixer)
			if buses := s.emitterBuses(); len(buses) > 0 {
				s.SoundZones.ApplyMixerSends(s.SoundMixer, buses...)
			}
		}
		if s.SoundSoftware != nil {
			s.SoundZones.ApplySoftware(s.SoundSoftware)
		}
	}
}

func (s *BuiltScene) emitterBuses() []string {
	if s == nil || len(s.SoundEmitters) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	add := func(bus string) {
		if bus == "" {
			return
		}
		if _, ok := seen[bus]; !ok {
			seen[bus] = struct{}{}
			out = append(out, bus)
		}
	}
	for _, em := range s.SoundEmitters {
		if em == nil {
			continue
		}
		add(em.Spec.Bus)
		if em.Asset.Effect != nil {
			add(em.Asset.Effect.Group)
		}
		if em.Asset.Resource != nil {
			add(em.Asset.Resource.Bus)
		}
	}
	return out
}

// StopSounds stops every 2D sound emitter in s so no active playbacks remain.
func (s *BuiltScene) StopSounds() {
	if s == nil {
		return
	}
	for _, em := range s.SoundEmitters {
		if em != nil {
			em.Stop()
		}
	}
}

func (s *BuiltScene) removeSoundEmitter(bo *BuiltObject) {
	if s == nil || bo == nil || bo.SoundEmitter == nil {
		return
	}
	em := bo.SoundEmitter
	em.Stop()
	bo.SoundEmitter = nil
	n := 0
	for _, cur := range s.SoundEmitters {
		if cur == em {
			continue
		}
		s.SoundEmitters[n] = cur
		n++
	}
	clear(s.SoundEmitters[n:])
	s.SoundEmitters = s.SoundEmitters[:n]
}
