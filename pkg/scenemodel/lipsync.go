package scenemodel

import (
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

// LipSyncPreset selects a standard morph target naming convention for LipSyncBinder.
type LipSyncPreset string

const (
	// LipSyncPresetAuto detects Oculus, VRM, or ARKit morph target names automatically on each bound mesh.
	LipSyncPresetAuto LipSyncPreset = "auto"
	// LipSyncPresetOculus maps the 15 standard visemes to Oculus/OVRLipSync names ("viseme_sil", "viseme_aa", ...).
	LipSyncPresetOculus LipSyncPreset = "oculus"
	// LipSyncPresetVRM maps visemes to VRM 1.0 ("aa", "ih", "ou", "ee", "oh") and VRM 0.x ("A", "I", "U", "E", "O", "Fcl_MTH_*") blendshape names.
	LipSyncPresetVRM LipSyncPreset = "vrm"
	// LipSyncPresetARKit maps visemes and JawOpen to Apple ARKit facial blendshape names ("jawOpen", "mouthFunnel", "mouthPucker", ...).
	LipSyncPresetARKit LipSyncPreset = "arkit"
)

const (
	defLipSyncAttackMs  = 25.0
	defLipSyncReleaseMs = 75.0
	visemeSourceJawOpen = int(sound.VisemeCount)
	visemeSourceCount   = int(sound.VisemeCount) + 1
)

// LipSyncTarget maps a viseme (or "JawOpen") onto one named morph target with an optional weight multiplier.
type LipSyncTarget struct {
	// Name is the morph target name on the mesh (matched via exact name or decimal index fallback).
	Name string
	// Weight scales the source viseme weight before writing to this morph target (<= 0 defaults to 1).
	Weight float32
}

// LipSyncOptions configures a LipSyncBinder.
type LipSyncOptions struct {
	// Preset selects a built-in morph naming convention (defaults to LipSyncPresetAuto when Preset is empty and Custom is empty).
	Preset LipSyncPreset
	// Custom overrides or defines per-viseme morph mappings. Keys are canonical viseme names
	// ("sil", "PP", "FF", "TH", "DD", "kk", "CH", "SS", "nn", "RR", "aa", "E", "ih", "oh", "ou") or "JawOpen" / "jawOpen".
	Custom map[string][]LipSyncTarget
	// AttackMs is the rise smoothing time constant in milliseconds (0 uses 25ms; negative snaps immediately).
	AttackMs float64
	// ReleaseMs is the fall smoothing time constant in milliseconds (0 uses 75ms; negative snaps immediately).
	ReleaseMs float64
	// Scale multiplies all driven lip-sync morph weights (<= 0 defaults to 1).
	Scale float32
	// MaxWeight clamps each driven morph weight (<= 0 defaults to 1).
	MaxWeight float32
	// Additive adds lip-sync weights on top of existing morph target weights instead of replacing the bound targets.
	Additive bool
}

type lipSyncSourceMapping struct {
	source int // 0..VisemeCount-1 for sound.Viseme, visemeSourceJawOpen for JawOpen
	scale  float32
}

type lipSyncSlot struct {
	targetIdx   int
	name        string
	sources     []lipSyncSourceMapping
	baseline    float32
	current     float32
	lastBase    float32
	lastWritten float32
	hasWritten  bool
}

type lipSyncMeshBinding struct {
	drawable *Drawable
	gpuMesh  *render3d.GPUMorphMesh
	slots    []lipSyncSlot
	work     []float32
}

// LipSyncBinder maps sound.VisemeWeights (live from sound.Analyzer or precomputed in sound.VisemeTrack)
// onto named morph targets on one or more scenemodel.Drawable or render3d.GPUMorphMesh instances,
// with configurable naming presets, custom mappings, and attack/release smoothing.
//
// Unrelated morph targets on the bound meshes (such as eye blinks or expressions) are preserved.
type LipSyncBinder struct {
	opts     LipSyncOptions
	bindings []lipSyncMeshBinding
	snap     sound.AnalyzerSnapshot
}

// NewLipSyncBinder creates a LipSyncBinder targeting a single Drawable.
func NewLipSyncBinder(drawable *Drawable, opts LipSyncOptions) *LipSyncBinder {
	if drawable == nil {
		return NewLipSyncBinderDrawables(nil, opts)
	}
	return NewLipSyncBinderDrawables([]*Drawable{drawable}, opts)
}

// NewLipSyncBinderDrawables creates a LipSyncBinder targeting all non-nil Drawables with morph targets.
func NewLipSyncBinderDrawables(drawables []*Drawable, opts LipSyncOptions) *LipSyncBinder {
	norm := normalizeLipSyncOptions(opts)
	b := &LipSyncBinder{opts: norm}
	for _, d := range drawables {
		if d == nil {
			continue
		}
		names := d.MorphTargetNames()
		if len(names) == 0 {
			continue
		}
		slots := buildLipSyncSlots(names, d.morphWeights, norm)
		if len(slots) == 0 {
			continue
		}
		b.bindings = append(b.bindings, lipSyncMeshBinding{
			drawable: d,
			slots:    slots,
			work:     make([]float32, len(names)),
		})
	}
	return b
}

// NewLipSyncBinderMorphMesh creates a LipSyncBinder targeting a standalone render3d.GPUMorphMesh
// whose morph targets are named by targetNames in target index order.
func NewLipSyncBinderMorphMesh(mesh *render3d.GPUMorphMesh, targetNames []string, opts LipSyncOptions) *LipSyncBinder {
	norm := normalizeLipSyncOptions(opts)
	b := &LipSyncBinder{opts: norm}
	if mesh == nil || mesh.TargetCount() == 0 {
		return b
	}
	n := mesh.TargetCount()
	names := make([]string, n)
	for i := range n {
		if i < len(targetNames) {
			names[i] = targetNames[i]
		}
	}
	baseline := mesh.Weights(nil)
	slots := buildLipSyncSlots(names, baseline, norm)
	if len(slots) == 0 {
		return b
	}
	b.bindings = append(b.bindings, lipSyncMeshBinding{
		gpuMesh: mesh,
		slots:   slots,
		work:    make([]float32, n),
	})
	return b
}

// HasBindings reports whether b matched at least one morph target on its bound meshes.
func (b *LipSyncBinder) HasBindings() bool {
	return b != nil && len(b.bindings) > 0
}

// BoundTargets returns the sorted unique morph target names driven by b.
func (b *LipSyncBinder) BoundTargets() []string {
	if b == nil || len(b.bindings) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	for i := range b.bindings {
		for _, s := range b.bindings[i].slots {
			seen[s.name] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

// Weights returns a map of current smoothed lip-sync weights for all bound morph targets.
func (b *LipSyncBinder) Weights() map[string]float32 {
	if b == nil || len(b.bindings) == 0 {
		return nil
	}
	out := make(map[string]float32)
	for i := range b.bindings {
		for _, s := range b.bindings[i].slots {
			if prev, ok := out[s.name]; !ok || s.current > prev {
				out[s.name] = s.current
			}
		}
	}
	return out
}

// Apply updates all bound morph targets toward weights with attack/release smoothing over dt.
// Passing dt <= 0 snaps immediately without smoothing lag.
func (b *LipSyncBinder) Apply(weights sound.VisemeWeights, dt time.Duration) {
	if b == nil || len(b.bindings) == 0 {
		return
	}
	b.apply(weights, dt, dt <= 0)
}

// ApplyImmediate snaps all bound morph targets directly to weights without attack/release lag,
// making timeline Seek deterministic regardless of prior playback history.
func (b *LipSyncBinder) ApplyImmediate(weights sound.VisemeWeights) {
	if b == nil || len(b.bindings) == 0 {
		return
	}
	b.apply(weights, 0, true)
}

// ApplyAnalyzer reads the latest snapshot from a (zero-alloc via SnapshotInto) and applies its viseme weights.
func (b *LipSyncBinder) ApplyAnalyzer(a *sound.Analyzer, dt time.Duration) {
	if b == nil || len(b.bindings) == 0 {
		return
	}
	if a == nil {
		b.Apply(sound.SilenceVisemeWeights(), dt)
		return
	}
	a.SnapshotInto(&b.snap)
	b.Apply(b.snap.Visemes, dt)
}

// ApplyTrack samples track at timestamp at and applies the resulting viseme weights.
// Passing dt <= 0 snaps immediately (ideal for deterministic seeking).
func (b *LipSyncBinder) ApplyTrack(track sound.VisemeTrack, at, dt time.Duration) {
	if b == nil || len(b.bindings) == 0 {
		return
	}
	b.Apply(track.Sample(at), dt)
}

// Reset zeroes all smoothed lip-sync state and restores bound morph targets to their initial baselines.
func (b *LipSyncBinder) Reset() {
	if b == nil || len(b.bindings) == 0 {
		return
	}
	for i := range b.bindings {
		mb := &b.bindings[i]
		b.readCurrentWeights(mb)
		for si := range mb.slots {
			mb.slots[si].current = 0
			mb.slots[si].hasWritten = false
			mb.work[mb.slots[si].targetIdx] = mb.slots[si].baseline
		}
		b.writeCurrentWeights(mb)
	}
}

func (b *LipSyncBinder) apply(weights sound.VisemeWeights, dt time.Duration, immediate bool) {
	var srcVals [visemeSourceCount]float32
	for i := range sound.VisemeCount {
		v := weights.Weights[i]
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
			v = 0
		}
		srcVals[i] = v
	}
	jaw := weights.JawOpen
	if math.IsNaN(float64(jaw)) || math.IsInf(float64(jaw), 0) || jaw < 0 {
		jaw = 0
	}
	srcVals[visemeSourceJawOpen] = jaw

	var atkCoef, relCoef float64
	if !immediate {
		dtMs := dt.Seconds() * 1000.0
		if b.opts.AttackMs > 0 {
			atkCoef = math.Exp(-dtMs / b.opts.AttackMs)
		}
		if b.opts.ReleaseMs > 0 {
			relCoef = math.Exp(-dtMs / b.opts.ReleaseMs)
		}
	}

	scale := b.opts.Scale
	maxW := b.opts.MaxWeight
	additive := b.opts.Additive

	for i := range b.bindings {
		mb := &b.bindings[i]
		b.readCurrentWeights(mb)
		for si := range mb.slots {
			sl := &mb.slots[si]
			var target float32
			for _, m := range sl.sources {
				if v := srcVals[m.source] * m.scale; v > target {
					target = v
				}
			}
			target *= scale
			if target < 0 {
				target = 0
			} else if target > maxW {
				target = maxW
			}
			if immediate {
				sl.current = target
			} else {
				coef := relCoef
				if target > sl.current {
					coef = atkCoef
				}
				next := float64(target) + coef*(float64(sl.current)-float64(target))
				if next < 1e-6 {
					next = 0
				}
				sl.current = float32(next)
			}
			if additive {
				base := mb.work[sl.targetIdx]
				if sl.hasWritten && base == sl.lastWritten {
					base = sl.lastBase
				}
				v := base + sl.current
				if v > maxW {
					v = maxW
				}
				if v < 0 {
					v = 0
				}
				sl.lastBase = base
				sl.lastWritten = v
				sl.hasWritten = true
				mb.work[sl.targetIdx] = v
			} else {
				sl.hasWritten = false
				mb.work[sl.targetIdx] = sl.current
			}
		}
		b.writeCurrentWeights(mb)
	}
}

func (b *LipSyncBinder) readCurrentWeights(mb *lipSyncMeshBinding) {
	if mb.drawable != nil {
		copy(mb.work, mb.drawable.morphWeights)
		return
	}
	if mb.gpuMesh != nil {
		mb.work = mb.gpuMesh.Weights(mb.work[:0])
	}
}

func (b *LipSyncBinder) writeCurrentWeights(mb *lipSyncMeshBinding) {
	if mb.drawable != nil {
		_ = mb.drawable.SetMorphWeights(mb.work)
		return
	}
	if mb.gpuMesh != nil {
		_ = mb.gpuMesh.SetWeights(mb.work)
	}
}

func normalizeLipSyncOptions(opts LipSyncOptions) LipSyncOptions {
	if opts.Preset == "" && len(opts.Custom) == 0 {
		opts.Preset = LipSyncPresetAuto
	}
	if math.IsNaN(opts.AttackMs) || math.IsInf(opts.AttackMs, 0) || opts.AttackMs == 0 {
		opts.AttackMs = defLipSyncAttackMs
	}
	if math.IsNaN(opts.ReleaseMs) || math.IsInf(opts.ReleaseMs, 0) || opts.ReleaseMs == 0 {
		opts.ReleaseMs = defLipSyncReleaseMs
	}
	if math.IsNaN(float64(opts.Scale)) || math.IsInf(float64(opts.Scale), 0) || opts.Scale <= 0 {
		opts.Scale = 1
	}
	if math.IsNaN(float64(opts.MaxWeight)) || math.IsInf(float64(opts.MaxWeight), 0) || opts.MaxWeight <= 0 {
		opts.MaxWeight = 1
	}
	return opts
}

func parseLipSyncSourceKey(key string) (int, bool) {
	if key == "JawOpen" || key == "jawOpen" {
		return visemeSourceJawOpen, true
	}
	if v, ok := sound.ParseViseme(key); ok {
		return int(v), true
	}
	return -1, false
}

func buildLipSyncSlots(targetNames []string, baseline []float32, opts LipSyncOptions) []lipSyncSlot {
	// Resolve preset rules (with Custom overriding specific sources).
	rules := resolveLipSyncRules(targetNames, opts)
	if len(rules) == 0 {
		return nil
	}

	// Group matched sources by morph target index in deterministic order.
	byIndex := make(map[int]*lipSyncSlot)
	for src := range visemeSourceCount {
		for _, t := range rules[src] {
			idx := resolveMorphTargetIndex(targetNames, t.Name)
			if idx < 0 || idx >= len(targetNames) {
				continue
			}
			w := t.Weight
			if math.IsNaN(float64(w)) || math.IsInf(float64(w), 0) || w <= 0 {
				w = 1
			}
			sl := byIndex[idx]
			if sl == nil {
				var base float32
				if idx < len(baseline) {
					base = baseline[idx]
				}
				name := targetNames[idx]
				if name == "" {
					name = t.Name
				}
				sl = &lipSyncSlot{
					targetIdx: idx,
					name:      name,
					baseline:  base,
				}
				byIndex[idx] = sl
			}
			sl.sources = append(sl.sources, lipSyncSourceMapping{
				source: src,
				scale:  w,
			})
		}
	}
	if len(byIndex) == 0 {
		return nil
	}
	indices := slices.Sorted(maps.Keys(byIndex))
	slots := make([]lipSyncSlot, 0, len(indices))
	for _, idx := range indices {
		slots = append(slots, *byIndex[idx])
	}
	return slots
}

func resolveLipSyncRules(targetNames []string, opts LipSyncOptions) [visemeSourceCount][]LipSyncTarget {
	var rules [visemeSourceCount][]LipSyncTarget
	switch opts.Preset {
	case LipSyncPresetOculus:
		rules = oculusLipSyncRules()
	case LipSyncPresetVRM:
		rules = vrmLipSyncRules()
	case LipSyncPresetARKit:
		rules = arkitLipSyncRules()
	case LipSyncPresetAuto:
		oculus := oculusLipSyncRules()
		vrm := vrmLipSyncRules()
		arkit := arkitLipSyncRules()
		nOculus := countRuleMatches(targetNames, oculus)
		nVRM := countRuleMatches(targetNames, vrm)
		nARKit := countRuleMatches(targetNames, arkit)
		switch {
		case nOculus > 0 && nOculus >= nVRM && nOculus >= nARKit:
			rules = oculus
		case nVRM > 0 && nVRM >= nARKit:
			rules = vrm
		default:
			rules = arkit
		}
	}
	for k, targets := range opts.Custom {
		src, ok := parseLipSyncSourceKey(k)
		if !ok {
			continue
		}
		rules[src] = slices.Clone(targets)
	}
	return rules
}

func countRuleMatches(targetNames []string, rules [visemeSourceCount][]LipSyncTarget) int {
	matched := make(map[int]struct{})
	for src := range visemeSourceCount {
		for _, t := range rules[src] {
			if idx := resolveMorphTargetIndex(targetNames, t.Name); idx >= 0 {
				matched[idx] = struct{}{}
			}
		}
	}
	return len(matched)
}

func oculusLipSyncRules() [visemeSourceCount][]LipSyncTarget {
	var r [visemeSourceCount][]LipSyncTarget
	for v := range sound.VisemeCount {
		r[v] = []LipSyncTarget{{Name: "viseme_" + v.String(), Weight: 1}}
	}
	r[visemeSourceJawOpen] = []LipSyncTarget{{Name: "jawOpen", Weight: 1}, {Name: "JawOpen", Weight: 1}}
	return r
}

func vrmLipSyncRules() [visemeSourceCount][]LipSyncTarget {
	var r [visemeSourceCount][]LipSyncTarget
	addVRM := func(src int, w float32, names ...string) {
		for _, name := range names {
			r[src] = append(r[src], LipSyncTarget{Name: name, Weight: w})
		}
	}
	addVRM(int(sound.VisemeAA), 1.0, "aa", "A", "Fcl_MTH_A")
	addVRM(int(sound.VisemeIH), 1.0, "ih", "I", "Fcl_MTH_I")
	addVRM(int(sound.VisemeOU), 1.0, "ou", "U", "Fcl_MTH_U")
	addVRM(int(sound.VisemeE), 1.0, "ee", "E", "Fcl_MTH_E")
	addVRM(int(sound.VisemeOH), 1.0, "oh", "O", "Fcl_MTH_O")

	// Map consonants softly onto VRM 5-vowel targets so speech stays expressive.
	addVRM(int(sound.VisemeSS), 0.35, "ih", "I", "Fcl_MTH_I")
	addVRM(int(sound.VisemeCH), 0.35, "ih", "I", "Fcl_MTH_I")
	addVRM(int(sound.VisemeFF), 0.30, "ee", "E", "Fcl_MTH_E")
	addVRM(int(sound.VisemeTH), 0.30, "ee", "E", "Fcl_MTH_E")
	addVRM(int(sound.VisemeDD), 0.25, "ee", "E", "Fcl_MTH_E")
	addVRM(int(sound.VisemeKK), 0.25, "aa", "A", "Fcl_MTH_A")
	addVRM(int(sound.VisemeNN), 0.20, "ih", "I", "Fcl_MTH_I")
	addVRM(int(sound.VisemeRR), 0.35, "ou", "U", "Fcl_MTH_U")
	return r
}

func arkitLipSyncRules() [visemeSourceCount][]LipSyncTarget {
	var r [visemeSourceCount][]LipSyncTarget
	r[visemeSourceJawOpen] = []LipSyncTarget{{Name: "jawOpen", Weight: 1.0}}
	r[int(sound.VisemeAA)] = []LipSyncTarget{
		{Name: "jawOpen", Weight: 0.85},
		{Name: "mouthLowerDownLeft", Weight: 0.30},
		{Name: "mouthLowerDownRight", Weight: 0.30},
	}
	r[int(sound.VisemeOH)] = []LipSyncTarget{
		{Name: "mouthFunnel", Weight: 0.75},
		{Name: "jawOpen", Weight: 0.45},
	}
	r[int(sound.VisemeOU)] = []LipSyncTarget{
		{Name: "mouthPucker", Weight: 0.85},
		{Name: "mouthFunnel", Weight: 0.35},
		{Name: "jawOpen", Weight: 0.20},
	}
	r[int(sound.VisemeE)] = []LipSyncTarget{
		{Name: "mouthStretchLeft", Weight: 0.45},
		{Name: "mouthStretchRight", Weight: 0.45},
		{Name: "jawOpen", Weight: 0.40},
	}
	r[int(sound.VisemeIH)] = []LipSyncTarget{
		{Name: "mouthSmileLeft", Weight: 0.40},
		{Name: "mouthSmileRight", Weight: 0.40},
		{Name: "jawOpen", Weight: 0.20},
	}
	r[int(sound.VisemePP)] = []LipSyncTarget{
		{Name: "mouthClose", Weight: 0.80},
		{Name: "mouthPressLeft", Weight: 0.60},
		{Name: "mouthPressRight", Weight: 0.60},
	}
	r[int(sound.VisemeFF)] = []LipSyncTarget{
		{Name: "mouthRollLower", Weight: 0.65},
		{Name: "mouthUpperUpLeft", Weight: 0.25},
		{Name: "mouthUpperUpRight", Weight: 0.25},
	}
	r[int(sound.VisemeSS)] = []LipSyncTarget{
		{Name: "mouthStretchLeft", Weight: 0.35},
		{Name: "mouthStretchRight", Weight: 0.35},
		{Name: "mouthUpperUpLeft", Weight: 0.25},
		{Name: "mouthUpperUpRight", Weight: 0.25},
		{Name: "mouthClose", Weight: 0.20},
	}
	r[int(sound.VisemeCH)] = []LipSyncTarget{
		{Name: "mouthFunnel", Weight: 0.55},
		{Name: "mouthShrugUpper", Weight: 0.30},
	}
	r[int(sound.VisemeTH)] = []LipSyncTarget{
		{Name: "tongueOut", Weight: 0.45},
		{Name: "jawOpen", Weight: 0.20},
	}
	r[int(sound.VisemeDD)] = []LipSyncTarget{{Name: "jawOpen", Weight: 0.25}}
	r[int(sound.VisemeNN)] = []LipSyncTarget{{Name: "jawOpen", Weight: 0.22}}
	r[int(sound.VisemeKK)] = []LipSyncTarget{{Name: "jawOpen", Weight: 0.28}}
	r[int(sound.VisemeRR)] = []LipSyncTarget{
		{Name: "mouthPucker", Weight: 0.45},
		{Name: "mouthFunnel", Weight: 0.30},
	}
	return r
}
