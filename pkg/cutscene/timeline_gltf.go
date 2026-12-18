package cutscene

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

type gltfRestNode struct {
	node *scene3d.Node
	rest math3d.Transform
}

type gltfClipRuntime struct {
	trackIdx int
	clipIdx  int
	target   string
	clip     Clip
	model    *scenemodel.Model
	player   *anim3d.Player
	// retargeted is the clip a gltfSource clip plays, retargeted onto model's skeleton; player is nil then.
	retargeted   *anim3d.Clip
	touchedNodes []int
	morphs       []gltfMorphBinding
}

type gltfMorphBinding struct {
	node  int
	state *morphDrawableState
}

type gltfAnimTrackRuntime struct {
	trackIdx int
	target   string
	clips    []gltfClipRuntime
}

type gltfNodeSample struct {
	tr     math3d.Transform
	weight float64
}

func (p *TimelinePlayer) initGLTFAnimClip(ti, ci int, target string, cl Clip) (gltfClipRuntime, error) {
	clipPath := loaderr.Path("tracks", ti, "clips", ci, "gltfClip")
	if p.target.Scene3D == nil || p.target.Scene3D.Built == nil {
		return gltfClipRuntime{}, timelineFieldError(clipPath, fmt.Sprintf("cutscene: track %d clip %d: gltfClip %q requires Scene3DTarget.Built", ti, ci, cl.GLTFClip))
	}
	model := p.target.Scene3D.Built.Models[target]
	if model == nil || model.Doc == nil {
		return gltfClipRuntime{}, timelineFieldError(clipPath, fmt.Sprintf("cutscene: track %d clip %d: target %q is not a glTF model object", ti, ci, target))
	}
	if cl.GLTFSource != "" {
		return p.initRetargetedGLTFClip(ti, ci, target, cl, model)
	}
	animIdx := -1
	var available []string
	seenNames := make(map[string]bool)
	for i := range model.Doc.Animations {
		name := model.Doc.Animations[i].Name
		if name == cl.GLTFClip && animIdx < 0 {
			animIdx = i
		}
		if name != "" && !seenNames[name] {
			seenNames[name] = true
			available = append(available, fmt.Sprintf("%q", name))
		}
	}
	if animIdx < 0 {
		var detail string
		if len(available) == 0 {
			detail = "model has no named animations"
		} else {
			detail = "available: " + strings.Join(available, ", ")
		}
		return gltfClipRuntime{}, timelineFieldErrorWrap(
			clipPath,
			fmt.Sprintf("cutscene: track %d clip %d: gltfClip %q not found on model %q (%s)", ti, ci, cl.GLTFClip, target, detail),
			anim3d.ErrAnimationNotFound,
		)
	}
	player, err := anim3d.NewPlayer(model.Doc)
	if err != nil {
		return gltfClipRuntime{}, timelineFieldErrorWrap(clipPath, fmt.Sprintf("cutscene: track %d clip %d: gltfClip %q: %v", ti, ci, cl.GLTFClip, err), err)
	}
	player.SetLoop(cl.Loop)
	if err := player.Play(animIdx); err != nil {
		return gltfClipRuntime{}, timelineFieldErrorWrap(clipPath, fmt.Sprintf("cutscene: track %d clip %d: gltfClip %q: %v", ti, ci, cl.GLTFClip, err), err)
	}
	// Match the resource animation rule: an offset past the clip's end is an authoring mistake, not a silent clamp.
	if off := time.Duration(cl.ClipOffset); off > player.Duration() {
		return gltfClipRuntime{}, timelineFieldError(loaderr.Path("tracks", ti, "clips", ci, "clipOffset"), fmt.Sprintf("cutscene: track %d clip %d: clipOffset %v exceeds gltfClip %q duration %v", ti, ci, off, cl.GLTFClip, player.Duration()))
	}

	anim := &model.Doc.Animations[animIdx]
	seenNode := make(map[int]bool)
	var touched []int
	var morphs []gltfMorphBinding
	for _, ch := range anim.Channels {
		if ni := ch.TargetNode; ch.Path == gltf.PathWeights && ni >= 0 && ni < len(model.Nodes) && model.Nodes[ni] != nil {
			for _, d := range p.target.Scene3D.Built.Drawables {
				if d.Node != model.Nodes[ni] {
					continue
				}
				state := p.bindMorphDrawable(d)
				if state.gltfSum == nil {
					state.gltfSum = make([]float64, len(state.init))
				}
				morphs = append(morphs, gltfMorphBinding{ni, state})
			}
			continue
		}
		if ch.Path != gltf.PathTranslation && ch.Path != gltf.PathRotation && ch.Path != gltf.PathScale {
			continue
		}
		ni := ch.TargetNode
		if ni < 0 || ni >= len(model.Nodes) || model.Nodes[ni] == nil || seenNode[ni] {
			continue
		}
		seenNode[ni] = true
		touched = append(touched, ni)
	}
	slices.Sort(touched)

	p.saveGLTFRest(model, touched)
	return gltfClipRuntime{
		trackIdx:     ti,
		clipIdx:      ci,
		target:       target,
		clip:         cl,
		model:        model,
		player:       player,
		touchedNodes: touched,
		morphs:       morphs,
	}, nil
}

// saveGLTFRest records the local transform of every node of model that touched names before any clip moves it, once per node.
func (p *TimelinePlayer) saveGLTFRest(model *scenemodel.Model, touched []int) {
	if p.gltfRestByNode == nil {
		p.gltfRestByNode = make(map[*scene3d.Node]math3d.Transform)
	}
	for _, ni := range touched {
		n := model.Nodes[ni]
		if _, saved := p.gltfRestByNode[n]; !saved {
			p.gltfRestByNode[n] = n.Local
			p.gltfRestNodes = append(p.gltfRestNodes, gltfRestNode{node: n, rest: n.Local})
		}
	}
}

// initRetargetedGLTFClip prepares a gltfClip clip with gltfSource: it reads the source glTF and both bone maps from TimelineTarget.FS and retargets the named animation onto the target model's skeleton (the joints of all its skins) with anim3d.Retarget, once, so playback only samples the result. The source is sampled through an anim3d.Player, so STEP and CUBICSPLINE channels keep their exact values at the times retargetTimes picks.
func (p *TimelinePlayer) initRetargetedGLTFClip(ti, ci int, target string, cl Clip, model *scenemodel.Model) (gltfClipRuntime, error) {
	field := func(name string) string { return loaderr.Path("tracks", ti, "clips", ci, name) }
	prefix := fmt.Sprintf("cutscene: track %d clip %d", ti, ci)
	fsys := p.target.FS
	if fsys == nil {
		return gltfClipRuntime{}, timelineFieldError(field("gltfSource"), fmt.Sprintf("%s: gltfSource %q requires TimelineTarget.FS", prefix, cl.GLTFSource))
	}
	doc := p.gltfSources[cl.GLTFSource]
	if doc == nil {
		var err error
		if doc, err = gltf.LoadModelFS(fsys, cl.GLTFSource); err != nil {
			return gltfClipRuntime{}, timelineFieldErrorWrap(field("gltfSource"), fmt.Sprintf("%s: gltfSource: %v", prefix, err), err)
		}
		if p.gltfSources == nil {
			p.gltfSources = make(map[string]*gltf.Document)
		}
		p.gltfSources[cl.GLTFSource] = doc
	}
	animIdx := -1
	var available []string
	for i := range doc.Animations {
		name := doc.Animations[i].Name
		if name == cl.GLTFClip && animIdx < 0 {
			animIdx = i
		}
		if name != "" && !slices.Contains(available, fmt.Sprintf("%q", name)) {
			available = append(available, fmt.Sprintf("%q", name))
		}
	}
	if animIdx < 0 {
		detail := "it has no named animations"
		if len(available) > 0 {
			detail = "available: " + strings.Join(available, ", ")
		}
		return gltfClipRuntime{}, timelineFieldErrorWrap(field("gltfClip"), fmt.Sprintf("%s: gltfClip %q not found in gltfSource %q (%s)", prefix, cl.GLTFClip, cl.GLTFSource, detail), anim3d.ErrAnimationNotFound)
	}
	var sampler anim3d.RetargetSampler
	src, err := anim3d.ClipFromGLTF(doc, animIdx)
	if err != nil {
		return gltfClipRuntime{}, timelineFieldErrorWrap(field("gltfClip"), fmt.Sprintf("%s: gltfClip %q: %v", prefix, cl.GLTFClip, err), err)
	}
	srcRig, err := anim3d.NewRigAllSkins(doc)
	if err == nil {
		sampler, err = retargetSampler(doc, animIdx)
	}
	if err != nil {
		return gltfClipRuntime{}, timelineFieldErrorWrap(field("gltfSource"), fmt.Sprintf("%s: gltfSource %q: %v", prefix, cl.GLTFSource, err), err)
	}
	dstRig, err := anim3d.NewRigAllSkins(model.Doc)
	if err != nil {
		return gltfClipRuntime{}, timelineFieldErrorWrap(field("gltfClip"), fmt.Sprintf("%s: target %q: %v", prefix, target, err), err)
	}
	maps := [2]anim3d.BoneMap{}
	for i, f := range [2]struct{ name, path string }{{"sourceBoneMap", cl.SourceBoneMap}, {"boneMap", cl.BoneMap}} {
		data, err := fs.ReadFile(fsys, f.path)
		if err == nil {
			maps[i], err = anim3d.DecodeBoneMap(data)
		}
		if err != nil {
			return gltfClipRuntime{}, timelineFieldErrorWrap(field(f.name), fmt.Sprintf("%s: %s %s: %v", prefix, f.name, f.path, err), err)
		}
	}
	out, err := anim3d.Retarget(retargetTimes(doc, animIdx, src), srcRig, dstRig, &maps[0], &maps[1], anim3d.RetargetOptions{Sampler: sampler})
	if err != nil {
		name := "boneMap"
		if errors.Is(err, anim3d.ErrSourceBoneMap) {
			name = "sourceBoneMap"
		}
		return gltfClipRuntime{}, timelineFieldErrorWrap(field(name), fmt.Sprintf("%s: retarget gltfClip %q from %s onto %q: %v", prefix, cl.GLTFClip, cl.GLTFSource, target, err), err)
	}
	out.Loop = cl.Loop
	if off := time.Duration(cl.ClipOffset); off > out.Duration {
		return gltfClipRuntime{}, timelineFieldError(field("clipOffset"), fmt.Sprintf("%s: clipOffset %v exceeds gltfClip %q duration %v", prefix, off, cl.GLTFClip, out.Duration))
	}
	var touched []int
	for _, tr := range out.Tracks {
		if ni := tr.JointIndex; ni < len(model.Nodes) && model.Nodes[ni] != nil {
			touched = append(touched, ni)
		}
	}
	p.saveGLTFRest(model, touched)
	return gltfClipRuntime{trackIdx: ti, clipIdx: ci, target: target, clip: cl, model: model, retargeted: out, touchedNodes: touched}, nil
}

// retargetSampler poses doc's animation animIdx through a non-looping anim3d.Player, which evaluates STEP and CUBICSPLINE channels exactly.
func retargetSampler(doc *gltf.Document, animIdx int) (anim3d.RetargetSampler, error) {
	player, err := anim3d.NewPlayer(doc)
	if err == nil {
		player.SetLoop(false)
		err = player.Play(animIdx)
	}
	if err != nil {
		return nil, err
	}
	return anim3d.RetargetSamplerFunc(func(t time.Duration, local []math3d.Transform) {
		player.Seek(t)
		for i := range local {
			local[i] = player.LocalTransform(i)
		}
	}), nil
}

// retargetCubicRate is how many times per second retargetTimes samples a CUBICSPLINE channel between its keys.
const retargetCubicRate = 60

// retargetTimes returns src with one more track whose keys only set the times anim3d.Retarget samples the sampler at, since the retargeted clip interpolates linearly between them: every key, the instant before each STEP key so the previous value holds up to it, and retargetCubicRate times a second across a CUBICSPLINE channel's keys so its curve survives. The extra track's values are never read, because the sampler poses the source.
func retargetTimes(doc *gltf.Document, animIdx int, src *anim3d.Clip) *anim3d.Clip {
	if len(src.Tracks) == 0 {
		return src
	}
	var times []time.Duration
	// Rounding up keeps a key time at or after the key, so the Player has already stepped there and the nanosecond before it has not.
	at := func(sec float64) time.Duration { return time.Duration(math.Ceil(sec * float64(time.Second))) }
	for _, ch := range doc.Animations[animIdx].Channels {
		for k, kt := range ch.Times {
			t := at(float64(kt))
			times = append(times, t)
			if k == 0 {
				continue
			}
			switch ch.Interpolation {
			case gltf.InterpolationStep:
				times = append(times, t-1)
			case gltf.InterpolationCubicSpline:
				prev := float64(ch.Times[k-1])
				n := int(math.Ceil((float64(kt) - prev) * retargetCubicRate))
				for i := 1; i < n; i++ {
					times = append(times, at(prev+(float64(kt)-prev)*float64(i)/float64(n)))
				}
			}
		}
	}
	timing := anim3d.JointTrack{JointIndex: src.Tracks[0].JointIndex}
	for _, t := range times {
		timing.Rotations = append(timing.Rotations, anim3d.QuatKeyframe{Time: t, Value: math3d.QuatIdentity()})
	}
	slices.SortFunc(timing.Rotations, func(a, b anim3d.QuatKeyframe) int { return cmp.Compare(a.Time, b.Time) })
	out := *src
	out.Tracks = append(slices.Clone(src.Tracks), timing)
	return &out
}

func (p *TimelinePlayer) restoreGLTFNodes() {
	for _, rn := range p.gltfRestNodes {
		rn.node.SetLocal(rn.rest)
	}
}

func (p *TimelinePlayer) selectGLTFTrackClip(tr *gltfAnimTrackRuntime, at time.Duration) (*gltfClipRuntime, time.Duration, float64) {
	var lastEnded *gltfClipRuntime
	for i := range tr.clips {
		gc := &tr.clips[i]
		start := time.Duration(gc.clip.Start)
		dur := time.Duration(gc.clip.Duration)
		end := start + dur
		if at < start {
			break
		}
		active := at >= start && (at < end || (at == p.length && end == p.length))
		if active {
			local := at - start
			w := clipBlendWeight(local, dur, time.Duration(gc.clip.EaseIn), time.Duration(gc.clip.EaseOut), gc.clip.Easing)
			return gc, local, w
		}
		lastEnded = gc
	}
	if lastEnded != nil && lastEnded.clip.effectiveHold(false) && lastEnded.clip.EaseOut == 0 {
		return lastEnded, time.Duration(lastEnded.clip.Duration), 1
	}
	return nil, 0, 0
}

func gltfClipSampleTime(cl Clip, local time.Duration) time.Duration {
	var delta time.Duration
	if cl.Speed == nil || *cl.Speed == 1 {
		delta = local
	} else {
		scaled := float64(local) * float64(*cl.Speed)
		switch {
		case scaled >= float64(math.MaxInt64):
			delta = math.MaxInt64
		case scaled <= float64(math.MinInt64):
			delta = math.MinInt64
		default:
			delta = time.Duration(math.Round(scaled))
		}
	}
	off := time.Duration(cl.ClipOffset)
	if delta > 0 && off > math.MaxInt64-delta {
		return math.MaxInt64
	}
	if delta < 0 && off < math.MinInt64-delta {
		return math.MinInt64
	}
	return off + delta
}

func (p *TimelinePlayer) evalGLTFAnimations(at time.Duration) {
	if len(p.gltfTracks) == 0 {
		return
	}
	var nodeOrder []*scene3d.Node
	samples := make(map[*scene3d.Node][]gltfNodeSample)

	for ti := range p.gltfTracks {
		tr := &p.gltfTracks[ti]
		gc, local, weight := p.selectGLTFTrackClip(tr, at)
		if gc == nil || weight <= 0 {
			continue
		}
		at := gltfClipSampleTime(gc.clip, local)
		if gc.player != nil {
			gc.player.Seek(at)
			for _, binding := range gc.morphs {
				values := gc.player.MorphWeights(binding.node)
				ms := binding.state
				if len(values) != len(ms.cur) {
					continue
				}
				for i, v := range values {
					ms.gltfSum[i] += weight * float64(v)
				}
				ms.gltfWeight += weight
			}
		}
		for _, ni := range gc.touchedNodes {
			n := gc.model.Nodes[ni]
			if n == nil {
				continue
			}
			if _, exists := samples[n]; !exists {
				nodeOrder = append(nodeOrder, n)
			}
			var tr math3d.Transform
			if gc.retargeted != nil {
				tr = gc.retargeted.SampleJoint(ni, at)
			} else {
				tr = gc.player.LocalTransform(ni)
			}
			samples[n] = append(samples[n], gltfNodeSample{tr: tr, weight: weight})
		}
	}

	for _, n := range nodeOrder {
		n.SetLocal(blendGLTFTransforms(p.gltfRestByNode[n], samples[n]))
	}
}

func blendGLTFTransforms(rest math3d.Transform, samples []gltfNodeSample) math3d.Transform {
	switch len(samples) {
	case 0:
		return rest
	case 1:
		s := samples[0]
		if s.weight >= 1 {
			return s.tr
		}
		return rest.Lerp(s.tr, float32(s.weight))
	case 2:
		a, b := samples[0], samples[1]
		totalW := a.weight + b.weight
		if totalW <= 0 {
			return rest
		}
		combined := a.tr.Lerp(b.tr, float32(b.weight/totalW))
		if totalW < 1 {
			return rest.Lerp(combined, float32(totalW))
		}
		return combined
	default:
		var totalW float64
		for _, s := range samples {
			totalW += s.weight
		}
		if totalW <= 0 {
			return rest
		}
		invTotal := 1 / totalW
		refRot := rest.Rot.Norm()
		var pos, scale math3d.Vec3
		var rot math3d.Quat
		for _, s := range samples {
			nw := float32(s.weight * invTotal)
			pos = pos.Add(s.tr.Pos.Scale(nw))
			scale = scale.Add(s.tr.Scale.Scale(nw))
			q := s.tr.Rot.Norm()
			if q.Dot(refRot) < 0 {
				q = math3d.Quat{X: -q.X, Y: -q.Y, Z: -q.Z, W: -q.W}
			}
			rot.X += q.X * nw
			rot.Y += q.Y * nw
			rot.Z += q.Z * nw
			rot.W += q.W * nw
		}
		combined := math3d.Transform{
			Pos:   pos,
			Rot:   rot.Norm(),
			Scale: scale,
		}
		if totalW < 1 {
			return rest.Lerp(combined, float32(totalW))
		}
		return combined
	}
}
