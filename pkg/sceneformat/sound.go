package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo-game/pkg/sound/acoustics3d"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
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
			{Name: "far", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10, Doc: "Maximum distance in world units at which attenuation reaches its far limit (and beyond which the emitter stops and holds no voice when farMode is cull; 0 disables distance limit)."},
			{Name: "farMode", Kind: FieldString, Default: "", Enum: soundFarModes, Doc: `Behavior at and beyond far: "cull" (default when empty) stops playback and releases the voice, while "clamp" keeps playing at the attenuation reached at far.`},
			{Name: "rolloff", Kind: FieldString, Default: "", Enum: audioListener2DRolloffs, Doc: `Optional distance attenuation curve override: "linear", "inverse", or "exponential" (empty uses resource or listener default).`},
			{Name: "rolloffFactor", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Optional rolloff steepness factor override (0 uses listener default)."},
			{Name: "panWidth", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10, Doc: "Optional 2D stereo pan width override in world units (0 uses listener default)."},
			{Name: "panningStrength", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Optional 2D stereo panning strength override in [0, 1] (0 plays centered)."},
			{Name: "innerConeAngle", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(maxConeAngleRad), Step: 0.1, Doc: "Optional directional inner cone angle in radians in [0, 2*Pi] (overrides resource cone)."},
			{Name: "outerConeAngle", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(maxConeAngleRad), Step: 0.1, Doc: "Optional directional outer cone angle in radians in [0, 2*Pi] (0 disables cone)."},
			{Name: "outerGain", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Cone gain multiplier in [0, 1] outside outerConeAngle."},
			{Name: "farCutoffHz", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 50, Doc: "Distance low-pass cutoff frequency in hertz reached at far (0 disables distance filtering)."},
			{Name: "doppler", Kind: FieldBool, Default: false, Doc: "Enables Doppler pitch shifting based on relative velocity to the listener."},
			{Name: "bus", Kind: FieldString, Default: "", Doc: "Optional mixer bus override (empty uses the sound resource bus)."},
			{Name: "volume", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Playback volume multiplier in [0, 1]."},
			{Name: "disableOcclusion", Kind: FieldBool, Default: false, Doc: "Opts this emitter out of acoustic occlusion and portal routing when true."},
			{Name: "sourceRadius", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Optional 3D emitter radius in world units for multi-ray soft-edge occlusion sampling (0 uses resource or engine default)."},
		},
	}
}

// AudioListener2DComponentName is the canonical scene YAML component key for a 2D positional audio listener attached to an object.
const AudioListener2DComponentName = "audio_listener2d"

var audioListener2DRolloffs = []string{"", "linear", "inverse", "exponential"}

var soundFarModes = []string{"", "cull", "clamp"}

// IsAudioListener2DComponent reports whether name is the built-in "audio_listener2d" component type.
func IsAudioListener2DComponent(name string) bool {
	return name == AudioListener2DComponentName
}

// AudioListener2DComponent returns the ComponentType schema for the built-in "audio_listener2d" component.
//
// Register it on a ComponentRegistry via RegisterAudioListener2DComponent so ParseWith validates
// listener fields and rejects unknown keys, invalid rolloff enums, or out-of-range values.
func AudioListener2DComponent() ComponentType {
	return ComponentType{
		Name: AudioListener2DComponentName,
		Doc:  "2D positional audio listener attached to an object; when current is true, supplies BuiltScene's active sound.Listener2D pose, velocity, and attenuation settings.",
		Fields: []Field{
			{Name: "current", Kind: FieldBool, Default: false, Doc: "Activates this 2D audio listener for the scene (when false, falls back to another current listener or the scene camera)."},
			{Name: "near", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Distance in world units up to which effects play at full volume (0 disables near plateau)."},
			{Name: "far", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10, Doc: "Distance in world units at and beyond which effects are silent (0 disables distance attenuation)."},
			{Name: "rolloff", Kind: FieldString, Default: "", Enum: audioListener2DRolloffs, Doc: `Distance attenuation curve: "linear" (default when empty), "inverse", or "exponential".`},
			{Name: "rolloffFactor", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Steepness factor for inverse (default 1 when 0) and exponential (default 2 when 0) rolloff curves."},
			{Name: "panWidth", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10, Doc: "Lateral distance in world units for full left/right stereo pan (0 uses far)."},
			{Name: "panningStrength", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Stereo panning strength multiplier in [0, 1] (0 plays centered, 1 uses full panning)."},
			{Name: "dopplerScale", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.1, Doc: "Doppler pitch shift multiplier (0 uses default 1)."},
			{Name: "speedOfSound", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 10, Doc: "Speed of sound in world units per second for Doppler math (0 uses default 343)."},
		},
	}
}

// RegisterAudioListener2DComponent registers the built-in "audio_listener2d" component type on reg.
func RegisterAudioListener2DComponent(reg *ComponentRegistry) error {
	return reg.Register(AudioListener2DComponent())
}

// AudioListener2DComponentRegistry returns a new ComponentRegistry pre-populated with the built-in "audio_listener2d" component.
func AudioListener2DComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterAudioListener2DComponent(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinAudioListener2DOnce sync.Once
	builtinAudioListener2DReg  *ComponentRegistry
)

func getBuiltinAudioListener2DReg() *ComponentRegistry {
	builtinAudioListener2DOnce.Do(func() {
		builtinAudioListener2DReg = AudioListener2DComponentRegistry()
	})
	return builtinAudioListener2DReg
}

// AudioListener2DSpec is the validated, resolved configuration of an object's built-in "audio_listener2d" component.
type AudioListener2DSpec struct {
	Current            bool
	Near               float32
	Far                float32
	Rolloff            sound.Rolloff
	HasRolloff         bool
	RolloffFactor      float32
	PanWidth           float32
	PanningStrength    float32
	HasPanningStrength bool
	DopplerScale       float32
	SpeedOfSound       float32
}

// AudioListener2D is a live 2D audio listener built from an object's built-in "audio_listener2d" component.
type AudioListener2D struct {
	Object  *BuiltObject
	ID      string
	Spec    AudioListener2DSpec
	Current bool
}

// Listener2D returns a sound.Listener2D positioned and rotated at l.Object's current world transform
// with l.Spec's attenuation, panning, and Doppler settings.
func (l *AudioListener2D) Listener2D() sound.Listener2D {
	if l == nil {
		return sound.Listener2D{}
	}
	var pos math2d.Vec2
	var rot float32
	if l.Object != nil {
		pos = l.Object.World.TransformPoint(math2d.V2(0, 0))
		if _, r, _, _, ok := l.Object.World.Decompose(); ok {
			rot = r
		} else {
			rot = float32(math.Atan2(float64(l.Object.World.B), float64(l.Object.World.A)))
		}
	}
	return sound.Listener2D{
		Position:           pos,
		Rotation:           rot,
		Near:               l.Spec.Near,
		Far:                l.Spec.Far,
		Rolloff:            l.Spec.Rolloff,
		RolloffFactor:      l.Spec.RolloffFactor,
		PanWidth:           l.Spec.PanWidth,
		HasPanningStrength: l.Spec.HasPanningStrength,
		PanningStrength:    l.Spec.PanningStrength,
		DopplerScale:       l.Spec.DopplerScale,
		SpeedOfSound:       l.Spec.SpeedOfSound,
	}
}

func checkAudioListener2DCrossFields(objID string, raw any) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	resolved, err := getBuiltinAudioListener2DReg().Resolve(AudioListener2DComponentName, m)
	if err != nil {
		return nil
	}
	near := float32(resolved["near"].(float64))
	far := float32(resolved["far"].(float64))
	if far > 0 && near > far {
		return &ComponentError{
			Object:    objID,
			Component: AudioListener2DComponentName,
			Field:     "near",
			Msg:       fmt.Sprintf("near %v must not exceed far %v", near, far),
		}
	}
	return nil
}

func resolveAudioListener2DComponent(objID string, raw any) (AudioListener2DSpec, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return AudioListener2DSpec{}, &ComponentError{
			Object:    objID,
			Component: AudioListener2DComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := getBuiltinAudioListener2DReg().Resolve(AudioListener2DComponentName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = objID
		}
		return AudioListener2DSpec{}, err
	}
	near := float32(resolved["near"].(float64))
	far := float32(resolved["far"].(float64))
	if far > 0 && near > far {
		return AudioListener2DSpec{}, &ComponentError{
			Object:    objID,
			Component: AudioListener2DComponentName,
			Field:     "near",
			Msg:       fmt.Sprintf("near %v must not exceed far %v", near, far),
		}
	}
	rolloff, hasRolloff := parseResourceRolloff(resolved["rolloff"].(string))
	return AudioListener2DSpec{
		Current:            resolved["current"].(bool),
		Near:               near,
		Far:                far,
		Rolloff:            rolloff,
		HasRolloff:         hasRolloff,
		RolloffFactor:      float32(resolved["rolloffFactor"].(float64)),
		PanWidth:           float32(resolved["panWidth"].(float64)),
		PanningStrength:    float32(resolved["panningStrength"].(float64)),
		HasPanningStrength: true,
		DopplerScale:       float32(resolved["dopplerScale"].(float64)),
		SpeedOfSound:       float32(resolved["speedOfSound"].(float64)),
	}, nil
}

// ExtractAudioListener2D extracts and validates the built-in "audio_listener2d" component on o.
// It returns ok=false when o has no "audio_listener2d" component.
func ExtractAudioListener2D(o *ObjectDoc) (AudioListener2DSpec, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return AudioListener2DSpec{}, false, nil
	}
	raw, has := o.Components[AudioListener2DComponentName]
	if !has {
		return AudioListener2DSpec{}, false, nil
	}
	spec, err := resolveAudioListener2DComponent(o.ID, raw)
	if err != nil {
		return AudioListener2DSpec{}, false, err
	}
	return spec, true, nil
}

func validateAudioListener2DMap(objID string, raw any, p []string, where string) error {
	if _, err := resolveAudioListener2DComponent(objID, raw); err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			if ce.Field != "" {
				return fieldErr(at(p, ce.Field), "sceneformat: %s %s.%s: %s", where, AudioListener2DComponentName, ce.Field, ce.Msg)
			}
			return fieldErr(p, "sceneformat: %s %s: %s", where, AudioListener2DComponentName, ce.Msg)
		}
		return fieldErr(p, "sceneformat: %s %s: %v", where, AudioListener2DComponentName, err)
	}
	return nil
}

func validateAudioListener2DComponents(doc *SceneDoc, skipObjectComponents bool) error {
	if doc == nil {
		return nil
	}
	if len(doc.Overrides) > 0 {
		for _, id := range slices.Sorted(maps.Keys(doc.Overrides)) {
			comps := doc.Overrides[id].Components
			if raw, has := comps[AudioListener2DComponentName]; has {
				if err := validateAudioListener2DMap(id, raw, []string{"overrides", id, "components", AudioListener2DComponentName}, fmt.Sprintf("override %q", id)); err != nil {
					return err
				}
			}
		}
	}
	var visit func(layerName string, base []string, objs []ObjectDoc) error
	visit = func(layerName string, base []string, objs []ObjectDoc) error {
		for i := range objs {
			o := &objs[i]
			op := append(base, smallItoa(i))
			if !skipObjectComponents && o.Components != nil {
				if raw, has := o.Components[AudioListener2DComponentName]; has {
					where := fmt.Sprintf("layer %q object %q", layerName, o.ID)
					if err := validateAudioListener2DMap(o.ID, raw, at(op, "components", AudioListener2DComponentName), where); err != nil {
						return err
					}
				}
			}
			if len(o.Overrides) > 0 {
				for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
					comps := o.Overrides[id].Components
					if raw, has := comps[AudioListener2DComponentName]; has {
						where := fmt.Sprintf("layer %q object %q override %q", layerName, o.ID, id)
						if err := validateAudioListener2DMap(o.ID+"/"+id, raw, at(op, "overrides", id, "components", AudioListener2DComponentName), where); err != nil {
							return err
						}
					}
				}
			}
			if len(o.Children) > 0 {
				if err := visit(layerName, append(op, "children"), o.Children); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if err := visit(l.Name, []string{"layers", smallItoa(li), "objects"}, l.Objects); err != nil {
			return err
		}
	}
	return nil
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
	Sound              string
	Autoplay           bool
	Loop               bool
	Near               float32
	Far                float32
	FarMode            string
	Rolloff            string
	RolloffFactor      float32
	PanWidth           float32
	HasPanningStrength bool
	PanningStrength    float32
	HasCone            bool
	HasOuterGain       bool
	InnerConeAngle     float32
	OuterConeAngle     float32
	OuterGain          float32
	FarCutoffHz        float32
	Doppler            bool
	Bus                string
	Volume             float32
	DisableOcclusion   bool
	SourceRadius       float32
}

// SoundAsset is a resolved playable sound returned by SoundResolver for a scene emitter. Supply either Effect or Cue (if both are set, Cue takes precedence); resource.Sound.LoadCue builds the Cue a .sound.yaml file describes. Resource optionally provides defaults from the parsed .sound.yaml file (spatial attenuation, cone, cutoff, doppler, and accessibility caption). An emitter play is captioned with the played Effect's own Caption, else the Cue's Caption, else the Resource's caption.
type SoundAsset struct {
	Effect   *sound.Effect
	Cue      *sound.Cue
	Resource *resource.Sound
}

// Valid reports whether a holds at least one playable Effect or Cue.
func (a SoundAsset) Valid() bool {
	return a.Cue != nil || a.Effect != nil
}

// playCaption returns the sound.PlayOptions caption for one emitter play of effect: empty when effect has its own caption (which then applies), else the Cue's caption, else the Resource's caption.
func (a SoundAsset) playCaption(effect *sound.Effect) sound.Caption {
	if effect == nil || strings.TrimSpace(effect.Caption.Key) != "" {
		return sound.Caption{}
	}
	if c := a.Cue.Caption(); strings.TrimSpace(c.Key) != "" {
		return c
	}
	if a.Resource != nil {
		return a.Resource.Caption.SoundCaption()
	}
	return sound.Caption{}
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

func checkSoundComponentCrossFields(objID string, raw any) error {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	resolved, err := getBuiltinSoundReg().Resolve(SoundComponentName, m)
	if err != nil {
		return nil
	}
	near := float32(resolved["near"].(float64))
	far := float32(resolved["far"].(float64))
	if far > 0 && near > far {
		return &ComponentError{
			Object:    objID,
			Component: SoundComponentName,
			Field:     "near",
			Msg:       fmt.Sprintf("near %v must not exceed far %v", near, far),
		}
	}
	innerCone := float32(resolved["innerConeAngle"].(float64))
	outerCone := float32(resolved["outerConeAngle"].(float64))
	_, hasInner := m["innerConeAngle"]
	_, hasOuter := m["outerConeAngle"]
	if (hasInner || hasOuter) && innerCone > outerCone {
		return &ComponentError{
			Object:    objID,
			Component: SoundComponentName,
			Field:     "innerConeAngle",
			Msg:       fmt.Sprintf("innerConeAngle %v must not exceed outerConeAngle %v", innerCone, outerCone),
		}
	}
	return nil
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
	innerCone := float32(resolved["innerConeAngle"].(float64))
	outerCone := float32(resolved["outerConeAngle"].(float64))
	outerGain := float32(resolved["outerGain"].(float64))
	_, hasInner := m["innerConeAngle"]
	_, hasOuter := m["outerConeAngle"]
	_, hasOuterGain := m["outerGain"]
	hasCone := hasInner || hasOuter
	if hasCone && innerCone > outerCone {
		return SoundEmitterSpec{}, &ComponentError{
			Object:    objID,
			Component: SoundComponentName,
			Field:     "innerConeAngle",
			Msg:       fmt.Sprintf("innerConeAngle %v must not exceed outerConeAngle %v", innerCone, outerCone),
		}
	}
	_, hasPanStrength := m["panningStrength"]
	panStrength := float32(0)
	if hasPanStrength {
		panStrength = float32(resolved["panningStrength"].(float64))
	}
	return SoundEmitterSpec{
		Sound:              pathStr,
		Autoplay:           resolved["autoplay"].(bool),
		Loop:               resolved["loop"].(bool),
		Near:               near,
		Far:                far,
		FarMode:            resolved["farMode"].(string),
		Rolloff:            resolved["rolloff"].(string),
		RolloffFactor:      float32(resolved["rolloffFactor"].(float64)),
		PanWidth:           float32(resolved["panWidth"].(float64)),
		HasPanningStrength: hasPanStrength,
		PanningStrength:    panStrength,
		HasCone:            hasCone,
		HasOuterGain:       hasOuterGain,
		InnerConeAngle:     innerCone,
		OuterConeAngle:     outerCone,
		OuterGain:          outerGain,
		FarCutoffHz:        float32(resolved["farCutoffHz"].(float64)),
		Doppler:            resolved["doppler"].(bool),
		Bus:                resolved["bus"].(string),
		Volume:             float32(resolved["volume"].(float64)),
		DisableOcclusion:   resolved["disableOcclusion"].(bool),
		SourceRadius:       float32(resolved["sourceRadius"].(float64)),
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
	spec := SoundEmitterSpec{
		Sound:            o.Sound.Sound,
		Autoplay:         o.Sound.Autoplay,
		Loop:             o.Sound.Loop,
		Near:             o.Sound.Near,
		Far:              o.Sound.Far,
		FarMode:          o.Sound.FarMode,
		Rolloff:          o.Sound.Rolloff,
		RolloffFactor:    o.Sound.RolloffFactor,
		PanWidth:         o.Sound.PanWidth,
		FarCutoffHz:      o.Sound.FarCutoffHz,
		Doppler:          o.Sound.Doppler,
		Bus:              o.Sound.Bus,
		Volume:           vol,
		DisableOcclusion: o.Sound.DisableOcclusion,
		SourceRadius:     o.Sound.SourceRadius,
	}
	if o.Sound.PanningStrength != nil {
		spec.HasPanningStrength = true
		spec.PanningStrength = *o.Sound.PanningStrength
	}
	if o.Sound.Cone != nil {
		spec.HasCone = true
		spec.HasOuterGain = true
		spec.InnerConeAngle = o.Sound.Cone.Inner
		spec.OuterConeAngle = o.Sound.Cone.Outer
		spec.OuterGain = o.Sound.Cone.OuterGain
	}
	return spec, true, nil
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

func parseFarMode(name string) (sound.FarMode, bool) {
	switch name {
	case "cull":
		return sound.FarModeCull, true
	case "clamp":
		return sound.FarModeClamp, true
	default:
		return sound.FarModeCull, false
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
	if r, ok := parseResourceRolloff(spec.Rolloff); ok {
		rolloff, hasRolloff = r, true
	}
	if spec.FarCutoffHz > 0 {
		farCutoffHz = spec.FarCutoffHz
	}
	if spec.Doppler {
		doppler = true
	}
	return near, far, farCutoffHz, rolloff, hasRolloff, doppler
}

func effectiveEmitterCone(spec SoundEmitterSpec, res *resource.Sound) (inner, outer, outerGain float32, ok bool) {
	if spec.HasCone {
		return spec.InnerConeAngle, spec.OuterConeAngle, spec.OuterGain, spec.OuterConeAngle > 0
	}
	if res != nil && res.Spatial != nil && res.Spatial.Cone != nil {
		c := res.Spatial.Cone
		og := c.OuterGain
		if spec.HasOuterGain {
			og = spec.OuterGain
		}
		return c.Inner, c.Outer, og, c.Outer > 0
	}
	return 0, 0, 0, false
}

func emitter2DForward(bo *BuiltObject) math2d.Vec2 {
	if bo == nil {
		return math2d.V2(1, 0)
	}
	fwd := bo.World.TransformVector(math2d.V2(1, 0))
	if isFinite(fwd.X) && isFinite(fwd.Y) && math.Hypot(float64(fwd.X), float64(fwd.Y)) > 1e-6 {
		return fwd
	}
	if bo.Doc != nil && isFinite(bo.Doc.Rotation) {
		sin, cos := math.Sincos(float64(bo.Doc.Rotation))
		return math2d.V2(float32(cos), float32(sin))
	}
	return math2d.V2(1, 0)
}

// SoundEmitter2D is a live 2D scene sound emitter built from ObjectDoc.Sound or components.sound.
// Update tracks the object's world position and velocity, culls playback outside Far so culled
// emitters hold no voice, and automatically restarts looping emitters when the listener returns.
type SoundEmitter2D struct {
	Object            *BuiltObject
	ID                string
	Spec              SoundEmitterSpec
	Asset             SoundAsset
	pb                *sound.Playback2D
	active            bool
	playedOnce        bool
	culled            bool
	pos               math2d.Vec2
	prevPos           math2d.Vec2
	hasPrevPos        bool
	vel               math2d.Vec2
	cutoffHz          float32
	occlusion         float32
	occlusionCutoffHz float32
	hasSceneOcclusion bool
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

// CutoffHz returns the emitter's latest computed low-pass cutoff in hertz (combining distance
// rolloff and 2D occlusion filtering; 0 when bypassed).
func (e *SoundEmitter2D) CutoffHz() float32 {
	if e == nil {
		return 0
	}
	return e.cutoffHz
}

// Occlusion returns the emitter's latest 2D occlusion factor in [0, 1] (0 clear, 1 fully occluded).
func (e *SoundEmitter2D) Occlusion() float32 {
	if e == nil {
		return 0
	}
	return e.occlusion
}

// SetOcclusion sets a 2D occlusion factor in [0, 1] and optional low-pass cutoff frequency in hertz
// on e and its active playback immediately.
func (e *SoundEmitter2D) SetOcclusion(factor, cutoffHz float32) {
	if e == nil {
		return
	}
	if !isFinite(factor) || factor <= 0 {
		factor = 0
	} else if factor > 1 {
		factor = 1
	}
	if !isFinite(cutoffHz) || cutoffHz <= 0 {
		cutoffHz = 0
	}
	e.occlusion = factor
	e.occlusionCutoffHz = cutoffHz
	e.hasSceneOcclusion = false
	if e.pb != nil && !e.pb.Ended() {
		e.pb.SetOcclusion(factor, cutoffHz)
		e.cutoffHz = e.pb.CutoffHz()
	}
}

func (e *SoundEmitter2D) occlusionDisabled() bool {
	if e == nil {
		return true
	}
	if e.Spec.DisableOcclusion {
		return true
	}
	return e.Asset.Resource != nil && e.Asset.Resource.Spatial != nil &&
		e.Asset.Resource.Spatial.Occlusion != nil && e.Asset.Resource.Spatial.Occlusion.Disabled
}

// Update refreshes e against listener over elapsed time dt: updates world position and velocity,
// stops and releases playback outside Far, restarts looping emitters on re-entry, and updates live
// pan, volume, directional cone, Doppler pitch, and distance low-pass cutoff.
func (e *SoundEmitter2D) Update(listener sound.Listener2D, dt time.Duration) {
	e.updateWithOcclusion(listener, dt, nil, false)
}

func (e *SoundEmitter2D) updateWithOcclusion(listener sound.Listener2D, dt time.Duration, occFn func(listenerPos, sourcePos core.Point) (factor, cutoffHz float32), fromScene bool) {
	if e == nil {
		return
	}
	if e.Object.isDead() {
		e.Stop()
		return
	}
	if e.Object != nil && !e.Object.Active() {
		e.hasPrevPos = false
		e.vel = math2d.Vec2{}
		if e.pb != nil {
			e.pb.Stop()
			e.pb = nil
		}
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
	farMode, hasFarMode := parseFarMode(e.Spec.FarMode)
	effFarMode := listener.FarMode
	if hasFarMode {
		effFarMode = farMode
	}
	d := math.Hypot(float64(pos.X)-float64(listener.Position.X), float64(pos.Y)-float64(listener.Position.Y))
	if far > 0 && (math.IsNaN(d) || (effFarMode != sound.FarModeClamp && d >= float64(far))) {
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

	if fromScene {
		if occFn != nil && !e.occlusionDisabled() {
			factor, cutoff := occFn(
				core.Point{X: core.Points(listener.Position.X), Y: core.Points(listener.Position.Y)},
				core.Point{X: core.Points(pos.X), Y: core.Points(pos.Y)},
			)
			if !isFinite(factor) || factor <= 0 {
				factor = 0
			} else if factor > 1 {
				factor = 1
			}
			if !isFinite(cutoff) || cutoff <= 0 {
				cutoff = 0
			}
			e.occlusion = factor
			e.occlusionCutoffHz = cutoff
			e.hasSceneOcclusion = true
		} else if e.hasSceneOcclusion {
			e.occlusion = 0
			e.occlusionCutoffHz = 0
			e.hasSceneOcclusion = false
		}
	}

	if e.occlusionCutoffHz > 0 && (e.cutoffHz <= 0 || e.occlusionCutoffHz < e.cutoffHz) {
		e.cutoffHz = e.occlusionCutoffHz
	}

	if !e.active || !e.Asset.Valid() {
		if e.pb != nil {
			e.pb.Stop()
			e.pb = nil
		}
		return
	}

	spatial := sound.Spatial2DOptions{
		Near:               near,
		Far:                far,
		HasFarMode:         hasFarMode,
		FarMode:            farMode,
		HasRolloff:         hasRolloff,
		Rolloff:            rolloff,
		RolloffFactor:      e.Spec.RolloffFactor,
		PanWidth:           e.Spec.PanWidth,
		HasPanningStrength: e.Spec.HasPanningStrength,
		PanningStrength:    e.Spec.PanningStrength,
		Velocity:           e.vel,
		Doppler:            doppler,
		FarCutoffHz:        farCutoffHz,
		Occlusion:          e.occlusion,
		OcclusionCutoffHz:  e.occlusionCutoffHz,
	}
	if inner, outer, outerGain, hasCone := effectiveEmitterCone(e.Spec, e.Asset.Resource); hasCone {
		spatial.SourceForward = emitter2DForward(e.Object)
		spatial.InnerConeAngle = inner
		spatial.OuterConeAngle = outer
		spatial.OuterGain = outerGain
	}

	if e.pb != nil && !e.pb.Ended() {
		e.pb.Update(listener, pos, e.vel, spatial, e.occlusion, e.occlusionCutoffHz)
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
			pb := pick.Clip.Effect.Play2DOptions(listener, pos, v, spatial, sound.PlayOptions{Owner: e.ID, Caption: e.Asset.playCaption(pick.Clip.Effect)})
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
		pb := e.Asset.Effect.Play2DOptions(listener, pos, v, spatial, sound.PlayOptions{Owner: e.ID, Caption: e.Asset.playCaption(e.Asset.Effect)})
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
	farMode, hasFarMode := parseFarMode(e.Spec.FarMode)
	effFarMode := listener.FarMode
	if hasFarMode {
		effFarMode = farMode
	}
	dx := float64(pos.X) - float64(listener.Position.X)
	dy := float64(pos.Y) - float64(listener.Position.Y)
	dz := float64(pos.Z) - float64(listener.Position.Z)
	d := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if far > 0 && (math.IsNaN(d) || (effFarMode != sound.FarModeClamp && d >= float64(far))) {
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
		HasFarMode:       hasFarMode,
		FarMode:          farMode,
		HasRolloff:       hasRolloff,
		Rolloff:          rolloff,
		RolloffFactor:    e.Spec.RolloffFactor,
		Velocity:         e.vel,
		Doppler:          doppler,
		FarCutoffHz:      farCutoffHz,
		DisableOcclusion: e.Spec.DisableOcclusion,
		SourceRadius:     e.Spec.SourceRadius,
	}
	if inner, outer, outerGain, hasCone := effectiveEmitterCone(e.Spec, e.Asset.Resource); hasCone {
		fwd := wt.Rot.RotateVec3(math3d.Vec3{Z: -1})
		spatial.SourceForward = sound.Vec3(fwd)
		spatial.InnerConeAngle = inner
		spatial.OuterConeAngle = outer
		spatial.OuterGain = outerGain
	}
	if e.Asset.Resource != nil && e.Asset.Resource.Spatial != nil {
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
			pb := pick.Clip.Effect.Play3DWith(pos, v, spatial, sound.PlayOptions{Owner: e.ID, Caption: e.Asset.playCaption(pick.Clip.Effect)})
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
		pb := e.Asset.Effect.Play3DWith(pos, v, spatial, sound.PlayOptions{Owner: e.ID, Caption: e.Asset.playCaption(e.Asset.Effect)})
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
// The zones' router takes SceneDoc.SoundZoneDefaultBus as its default bus.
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
		out.Zones = sound.NewZoneRouter(doc.SoundZoneDefaultBus, zones...)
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
		if !isFinite(openness) {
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
	sx, sy := o.EffectiveScaleX(), o.EffectiveScaleY()
	if _, _, sc, _, ok := world.Decompose(); ok {
		sx, sy = sc.X, sc.Y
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
	return sound.AcousticPortal{
		ID:       o.ID,
		ZoneA:    sp.ZoneA,
		ZoneB:    sp.ZoneB,
		Position: sound.Vec3(wt.Pos),
		Normal:   sound.Vec3(wt.Rot.RotateVec3(math3d.Vec3{Z: -1})),
		Up:       sound.Vec3(wt.Rot.RotateVec3(math3d.Vec3{Y: 1})),
		Width:    w,
		Height:   h,
		Openness: sp.EffectiveOpenness(),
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
			local := objectLocalAffine(o)
			world := local
			if !o.TopLevel {
				world = parent.Mul(local)
			}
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
		if s.onScreenPaused(em.Object, onScreenPauseSound) {
			em.hasPrevPos = false
			em.vel = math2d.Vec2{}
			if em.pb != nil {
				em.pb.Stop()
				em.pb = nil
			}
			continue
		}
		em.updateWithOcclusion(listener, dt, s.SoundOcclusion2D, true)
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

func extractSubtreeAudioListeners2D(layerName string, objs []*BuiltObject, attach bool) ([]*AudioListener2D, error) {
	var out []*AudioListener2D
	var visit func(list []*BuiltObject) error
	visit = func(list []*BuiltObject) error {
		for _, bo := range list {
			spec, has, err := ExtractAudioListener2D(bo.Doc)
			if err != nil {
				return objectErr(layerName, bo.ID, err)
			}
			if has {
				al := &AudioListener2D{
					Object:  bo,
					ID:      bo.ID,
					Spec:    spec,
					Current: spec.Current,
				}
				if attach {
					bo.AudioListener2D = al
				}
				out = append(out, al)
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

func extractBuiltAudioListeners2D(built *BuiltScene) ([]*AudioListener2D, error) {
	var out []*AudioListener2D
	for _, bl := range built.Layers {
		ls, err := extractSubtreeAudioListeners2D(bl.Name, bl.Objects, true)
		if err != nil {
			return nil, err
		}
		out = append(out, ls...)
	}
	return out, nil
}

func (s *BuiltScene) removeAudioListener2D(bo *BuiltObject) {
	if s == nil || bo == nil || bo.AudioListener2D == nil {
		return
	}
	al := bo.AudioListener2D
	bo.AudioListener2D = nil
	n := 0
	for _, cur := range s.AudioListeners2D {
		if cur == al {
			continue
		}
		s.AudioListeners2D[n] = cur
		n++
	}
	clear(s.AudioListeners2D[n:])
	s.AudioListeners2D = s.AudioListeners2D[:n]
	if s.listener2DSource == al {
		s.resetListener2DVelocity()
	}
}

// ActiveAudioListener2D returns the active "audio_listener2d" component marked Current on an alive,
// active object, or nil when none is active (causing BuiltScene.Update to fall back to Camera).
// When multiple listeners are marked Current, the first active one in document order wins.
func (s *BuiltScene) ActiveAudioListener2D() *AudioListener2D {
	if s == nil {
		return nil
	}
	for _, al := range s.AudioListeners2D {
		if al == nil || !al.Current || al.Object == nil || al.Object.isDead() || !al.Object.Active() {
			continue
		}
		return al
	}
	return nil
}

// SetCurrentAudioListener2D makes the "audio_listener2d" on objectID the scene's sole current 2D
// audio listener (or clears all listeners back to camera fallback when objectID is empty), resetting
// velocity tracking so switching listeners never causes a Doppler teleport spike.
// It reports whether objectID matched an existing listener (or was empty).
func (s *BuiltScene) SetCurrentAudioListener2D(objectID string) bool {
	if s == nil {
		return false
	}
	if objectID == "" {
		for _, al := range s.AudioListeners2D {
			if al != nil {
				al.Current = false
			}
		}
		s.resetListener2DVelocity()
		return true
	}
	var target *AudioListener2D
	for _, al := range s.AudioListeners2D {
		if al == nil || al.Object == nil || al.Object.isDead() {
			continue
		}
		if al.ID == objectID {
			target = al
			break
		}
	}
	if target == nil {
		return false
	}
	for _, al := range s.AudioListeners2D {
		if al != nil {
			al.Current = (al == target)
		}
	}
	s.resetListener2DVelocity()
	return true
}

type manualListener2DSource struct{}

func (s *BuiltScene) resetListener2DVelocity() {
	s.listener2DSource = nil
	s.listener2DPrevPos = math2d.Vec2{}
	s.listener2DHasPrev = false
	s.listener2DVel = math2d.Vec2{}
}

func (s *BuiltScene) trackListener2DVelocity(source any, pos math2d.Vec2, dt time.Duration) math2d.Vec2 {
	if !isFinite(pos.X) || !isFinite(pos.Y) {
		s.resetListener2DVelocity()
		return math2d.Vec2{}
	}
	if !s.listener2DHasPrev || s.listener2DSource != source {
		s.listener2DSource = source
		s.listener2DPrevPos = pos
		s.listener2DHasPrev = true
		s.listener2DVel = math2d.Vec2{}
		return math2d.Vec2{}
	}
	if dt <= 0 {
		s.listener2DPrevPos = pos
		s.listener2DVel = math2d.Vec2{}
		return math2d.Vec2{}
	}
	secs := dt.Seconds()
	vx := (float64(pos.X) - float64(s.listener2DPrevPos.X)) / secs
	vy := (float64(pos.Y) - float64(s.listener2DPrevPos.Y)) / secs
	s.listener2DPrevPos = pos
	if math.IsNaN(vx) || math.IsInf(vx, 0) || math.IsNaN(vy) || math.IsInf(vy, 0) {
		s.listener2DVel = math2d.Vec2{}
		return math2d.Vec2{}
	}
	v := math2d.V2(float32(vx), float32(vy))
	if !isFinite(v.X) || !isFinite(v.Y) {
		s.listener2DVel = math2d.Vec2{}
		return math2d.Vec2{}
	}
	s.listener2DVel = v
	return v
}

func (s *BuiltScene) resolveListener2D(dt time.Duration) sound.Listener2D {
	if s.SoundListener2D != nil {
		s.listener2DUsingComp = false
		s.listener2DSource = manualListener2DSource{}
		s.listener2DHasPrev = false
		s.listener2DVel = math2d.Vec2{}
		return *s.SoundListener2D
	}
	if al := s.ActiveAudioListener2D(); al != nil {
		if !s.listener2DUsingComp {
			if s.SoundMixer != nil {
				s.listener2DCameraBase = s.SoundMixer.Listener2D()
			} else {
				s.listener2DCameraBase = sound.Listener2D{}
			}
			s.listener2DUsingComp = true
		}
		l := al.Listener2D()
		l.Velocity = s.trackListener2DVelocity(al, l.Position, dt)
		s.listener2DLastComp = l
		return l
	}
	var l sound.Listener2D
	if s.listener2DUsingComp {
		if s.SoundMixer != nil && s.SoundMixer.Listener2D() != s.listener2DLastComp {
			l = s.SoundMixer.Listener2D()
		} else {
			l = s.listener2DCameraBase
		}
		s.listener2DUsingComp = false
	} else if s.SoundMixer != nil {
		l = s.SoundMixer.Listener2D()
	}
	if s.Camera != nil {
		l.Position = math2d.V2(s.Camera.X, s.Camera.Y)
		l.Rotation = s.Camera.Rotation
		l.Velocity = s.trackListener2DVelocity(s.Camera, l.Position, dt)
	} else {
		l.Velocity = math2d.Vec2{}
		s.resetListener2DVelocity()
	}
	return l
}

const (
	// DefaultSoundOcclusion2DFactor is the default single-wall occlusion factor in [0, 1] used by
	// PhysicsSoundOcclusion2D and Lights2DSoundOcclusion2D when SoundOcclusion2DConfig.FactorPerWall <= 0.
	DefaultSoundOcclusion2DFactor float32 = 0.5
	// DefaultSoundOcclusion2DCutoffHz is the default single-wall low-pass cutoff frequency in hertz used by
	// PhysicsSoundOcclusion2D and Lights2DSoundOcclusion2D when SoundOcclusion2DConfig.CutoffHz <= 0.
	DefaultSoundOcclusion2DCutoffHz float32 = 1200
)

// SoundOcclusion2DConfig configures attenuation and low-pass muffling per intersected obstacle for
// PhysicsSoundOcclusion2D and Lights2DSoundOcclusion2D.
type SoundOcclusion2DConfig struct {
	// FactorPerWall is the occlusion factor in [0, 1] applied for one blocking obstacle (<= 0 or
	// non-finite defaults to DefaultSoundOcclusion2DFactor, 0.5). Multiple obstacles compound via
	// 1 - (1 - FactorPerWall)^walls.
	FactorPerWall float32
	// CutoffHz is the low-pass cutoff frequency in hertz for one obstacle (<= 0 or non-finite
	// defaults to DefaultSoundOcclusion2DCutoffHz, 1200). Additional obstacles scale by 1 / sqrt(walls),
	// clamped to at least 120 Hz.
	CutoffHz float32
	// DisableLowPass disables occlusion low-pass filtering (always returning cutoffHz 0) when true.
	DisableLowPass bool
	// MaxWalls caps the number of obstacles counted along one listener-to-source segment (<= 0 defaults to 4).
	MaxWalls int
	// QueryMask selects which physics.World targets block sound in PhysicsSoundOcclusion2D
	// (0 defaults to physics.QueryBodies|physics.QueryTiles).
	QueryMask physics.QueryMask
	// LayerMask selects which physics.LayerMask layers block sound in PhysicsSoundOcclusion2D
	// (0 defaults to physics.LayerAll).
	LayerMask physics.LayerMask
	// LightMask selects which lights2d.Occluder masks block sound in Lights2DSoundOcclusion2D
	// (0 matches every occluder).
	LightMask uint32
	// IgnoreBody optionally skips specific physics bodies in PhysicsSoundOcclusion2D (for example the
	// listener's player collider or an emitter's own body).
	IgnoreBody func(*physics.Body) bool
}

func computeSoundOcclusion2D(walls int, cfg SoundOcclusion2DConfig) (factor, cutoffHz float32) {
	if walls <= 0 {
		return 0, 0
	}
	maxWalls := cfg.MaxWalls
	if maxWalls <= 0 {
		maxWalls = 4
	}
	if walls > maxWalls {
		walls = maxWalls
	}
	perWall := float64(cfg.FactorPerWall)
	if math.IsNaN(perWall) || math.IsInf(perWall, 0) || perWall <= 0 {
		perWall = float64(DefaultSoundOcclusion2DFactor)
	} else if perWall > 1 {
		perWall = 1
	}
	trans := math.Pow(1-perWall, float64(walls))
	factor = float32(min(max(1-trans, 0), 1))
	if cfg.DisableLowPass {
		return factor, 0
	}
	baseCutoff := float64(cfg.CutoffHz)
	if math.IsNaN(baseCutoff) || math.IsInf(baseCutoff, 0) || baseCutoff <= 0 {
		baseCutoff = float64(DefaultSoundOcclusion2DCutoffHz)
	}
	cutoff := baseCutoff / math.Sqrt(float64(walls))
	cutoffHz = float32(min(max(cutoff, 120.0), 20000.0))
	return factor, cutoffHz
}

// PhysicsSoundOcclusion2D returns a BuiltScene.SoundOcclusion2D callback backed by world.RaycastLayer.
// Distinct hit bodies (filtered by cfg.IgnoreBody) and solid tile hits compound occlusion gain and
// low-pass muffling according to cfg. A nil world returns a callback that always reports unobstructed (0, 0).
func PhysicsSoundOcclusion2D(world *physics.World, cfg SoundOcclusion2DConfig) func(listenerPos, sourcePos core.Point) (factor, cutoffHz float32) {
	if world == nil {
		return func(core.Point, core.Point) (float32, float32) { return 0, 0 }
	}
	mask := cfg.QueryMask
	if mask == 0 {
		mask = physics.QueryBodies | physics.QueryTiles
	}
	layerMask := cfg.LayerMask
	if layerMask == 0 {
		layerMask = physics.LayerAll
	}
	maxWalls := cfg.MaxWalls
	if maxWalls <= 0 {
		maxWalls = 4
	}
	return func(listenerPos, sourcePos core.Point) (float32, float32) {
		if !isFinite(float32(listenerPos.X)) || !isFinite(float32(listenerPos.Y)) ||
			!isFinite(float32(sourcePos.X)) || !isFinite(float32(sourcePos.Y)) {
			return 0, 0
		}
		if listenerPos == sourcePos {
			return 0, 0
		}
		hits := world.RaycastLayer(listenerPos, sourcePos, mask, layerMask)
		if len(hits) == 0 {
			return 0, 0
		}
		var seenBodies map[*physics.Body]struct{}
		walls := 0
		for _, h := range hits {
			if h.Body != nil {
				if cfg.IgnoreBody != nil && cfg.IgnoreBody(h.Body) {
					continue
				}
				if seenBodies == nil {
					seenBodies = make(map[*physics.Body]struct{}, 4)
				}
				if _, dup := seenBodies[h.Body]; dup {
					continue
				}
				seenBodies[h.Body] = struct{}{}
			}
			walls++
			if walls >= maxWalls {
				break
			}
		}
		return computeSoundOcclusion2D(walls, cfg)
	}
}

// Lights2DSoundOcclusion2D returns a BuiltScene.SoundOcclusion2D callback that tests the
// listener-to-source segment against lights.Occluders (built from built-in "occluder2d" components
// and tilemap occluders). Each intersected occluder counts as one wall up to cfg.MaxWalls.
// A nil lights scene returns a callback that always reports unobstructed (0, 0).
func Lights2DSoundOcclusion2D(lights *lights2d.Scene, cfg SoundOcclusion2DConfig) func(listenerPos, sourcePos core.Point) (factor, cutoffHz float32) {
	if lights == nil {
		return func(core.Point, core.Point) (float32, float32) { return 0, 0 }
	}
	maxWalls := cfg.MaxWalls
	if maxWalls <= 0 {
		maxWalls = 4
	}
	return func(listenerPos, sourcePos core.Point) (float32, float32) {
		if !isFinite(float32(listenerPos.X)) || !isFinite(float32(listenerPos.Y)) ||
			!isFinite(float32(sourcePos.X)) || !isFinite(float32(sourcePos.Y)) {
			return 0, 0
		}
		if listenerPos == sourcePos {
			return 0, 0
		}
		walls := 0
		for _, occ := range lights.Occluders {
			if cfg.LightMask != 0 && (occ.EffectiveLightMask()&cfg.LightMask) == 0 {
				continue
			}
			if occluderBlocksSegment2D(occ, listenerPos, sourcePos) {
				walls++
				if walls >= maxWalls {
					break
				}
			}
		}
		return computeSoundOcclusion2D(walls, cfg)
	}
}

func occluderBlocksSegment2D(occ lights2d.Occluder, from, to core.Point) bool {
	ax, ay := float64(from.X), float64(from.Y)
	bx, by := float64(to.X), float64(to.Y)
	for _, seg := range occ.Segments {
		if segmentsIntersect2D(ax, ay, bx, by, float64(seg.A.X), float64(seg.A.Y), float64(seg.B.X), float64(seg.B.Y)) {
			return true
		}
	}
	n := len(occ.Vertices)
	if n >= 2 {
		edges := n
		if n == 2 {
			edges = 1
		}
		for i := range edges {
			p0 := occ.Vertices[i]
			p1 := occ.Vertices[(i+1)%n]
			if segmentsIntersect2D(ax, ay, bx, by, float64(p0.X), float64(p0.Y), float64(p1.X), float64(p1.Y)) {
				return true
			}
		}
		if n >= 3 && pointInPolygon2D(ax, ay, occ.Vertices) {
			return true
		}
	}
	return false
}

func orient2D(ax, ay, bx, by, cx, cy float64) float64 {
	return (bx-ax)*(cy-ay) - (by-ay)*(cx-ax)
}

func pointOnSegment2D(px, py, ax, ay, bx, by, eps float64) bool {
	return px >= min(ax, bx)-eps && px <= max(ax, bx)+eps &&
		py >= min(ay, by)-eps && py <= max(ay, by)+eps
}

func segmentsIntersect2D(ax, ay, bx, by, cx, cy, dx, dy float64) bool {
	const relEps = 1e-9
	abLen := math.Hypot(bx-ax, by-ay)
	cdLen := math.Hypot(dx-cx, dy-cy)
	boxEps := relEps * max(abLen, cdLen)
	if max(ax, bx)+boxEps < min(cx, dx) || max(cx, dx)+boxEps < min(ax, bx) ||
		max(ay, by)+boxEps < min(cy, dy) || max(cy, dy)+boxEps < min(ay, by) {
		return false
	}
	if abLen == 0 && cdLen == 0 {
		return ax == cx && ay == cy
	}
	if abLen == 0 {
		return math.Abs(orient2D(cx, cy, dx, dy, ax, ay)) <= relEps*cdLen*cdLen &&
			pointOnSegment2D(ax, ay, cx, cy, dx, dy, relEps*cdLen)
	}
	if cdLen == 0 {
		return math.Abs(orient2D(ax, ay, bx, by, cx, cy)) <= relEps*abLen*abLen &&
			pointOnSegment2D(cx, cy, ax, ay, bx, by, relEps*abLen)
	}
	o1 := orient2D(ax, ay, bx, by, cx, cy)
	o2 := orient2D(ax, ay, bx, by, dx, dy)
	o3 := orient2D(cx, cy, dx, dy, ax, ay)
	o4 := orient2D(cx, cy, dx, dy, bx, by)
	if ((o1 > 0 && o2 < 0) || (o1 < 0 && o2 > 0)) &&
		((o3 > 0 && o4 < 0) || (o3 < 0 && o4 > 0)) {
		return true
	}
	areaEps := relEps * abLen * cdLen
	if math.Abs(o1) <= areaEps && pointOnSegment2D(cx, cy, ax, ay, bx, by, relEps*abLen) {
		return true
	}
	if math.Abs(o2) <= areaEps && pointOnSegment2D(dx, dy, ax, ay, bx, by, relEps*abLen) {
		return true
	}
	if math.Abs(o3) <= areaEps && pointOnSegment2D(ax, ay, cx, cy, dx, dy, relEps*cdLen) {
		return true
	}
	if math.Abs(o4) <= areaEps && pointOnSegment2D(bx, by, cx, cy, dx, dy, relEps*cdLen) {
		return true
	}
	return false
}

func pointInPolygon2D(px, py float64, verts []core.Point) bool {
	inside := false
	n := len(verts)
	j := n - 1
	for i := range n {
		xi, yi := float64(verts[i].X), float64(verts[i].Y)
		xj, yj := float64(verts[j].X), float64(verts[j].Y)
		if ((yi > py) != (yj > py)) && px < (xj-xi)*(py-yi)/(yj-yi)+xi {
			inside = !inside
		}
		j = i
	}
	return inside
}
