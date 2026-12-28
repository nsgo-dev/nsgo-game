package cutscene

import (
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const (
	// MinGLTFExportFPS is the lowest sampling rate accepted by SampleGLTFAnimation.
	MinGLTFExportFPS = 1
	// MaxGLTFExportFPS is the highest sampling rate accepted by SampleGLTFAnimation.
	MaxGLTFExportFPS = 240
	// CutsceneCameraNodeName is the glTF node name emitted for a cutscene with camera clips.
	CutsceneCameraNodeName = "cutscene_camera"
)

// SampleGLTFAnimation samples a 3D timeline cutscene at fps frames per second across
// [0, p.Length()] by seeking p to k/fps for k = 0..ceil(Length*fps) (clamping the final
// sample to Length). For every scene3d.Node reached from b.Layers whose local transform
// changes at any sample, it emits LINEAR glTF channels for the paths that change:
// translation (VEC3), rotation (VEC4 unit quaternion with hemisphere continuity so
// consecutive keyframes have a non-negative dot product), and scale (VEC3). For every
// drawable in b.Drawables whose morph target weights change, such as through morph.*
// animation tracks, it emits a weights channel on the drawable's node holding
// Drawable.MorphWeights at each sample.
//
// When the cutscene contains camera clips, SampleGLTFAnimation also records the evaluated
// TimelinePlayer.Camera3D() pose at each sample on an extra CameraNode named
// "cutscene_camera" with translation and rotation channels.
//
// After sampling, p.Reset() is called and all sampled Built node transforms and morph
// weights are restored to their values before sampling.
//
// Only node translation, rotation and scale, morph weights and the cutscene camera's pose are exported. Timeline properties that core glTF 2.0 channels do not represent are dropped: material.*, alpha, light.*, camera.* lens keys and other component properties on animation and driver tracks, activation (visibility) tracks, animated FOV or projection, actor anim3d states, dialogue, sound, music, particles and custom clips. The markers of signal tracks, nested cutscenes' included, become GLBAnimation.Events at their time from the cutscene's start, with their Args as the event's Data, which ExportGLB writes to the animation's extras.nsgo_events for anim3d.ClipFromGLTF to read; a marker after the end of the cutscene or of its nested clip never fires and is left out. GLBAnimation.Skipped lists each dropped track of the cutscene and of its nested cutscenes, once per object and property or track kind, in track order, and ExportGLB copies it into ExportOptions.Report.Skipped.
func SampleGLTFAnimation(p *TimelinePlayer, b *scenemodel.Built, fps int) (scenemodel.GLBAnimation, error) {
	if p == nil {
		return scenemodel.GLBAnimation{}, errors.New("cutscene: SampleGLTFAnimation requires a non-nil TimelinePlayer")
	}
	if b == nil {
		return scenemodel.GLBAnimation{}, errors.New("cutscene: SampleGLTFAnimation requires a non-nil scenemodel.Built")
	}
	if fps < MinGLTFExportFPS || fps > MaxGLTFExportFPS {
		return scenemodel.GLBAnimation{}, fmt.Errorf("cutscene: fps must be between %d and %d, got %d", MinGLTFExportFPS, MaxGLTFExportFPS, fps)
	}
	if !p.mode3D {
		return scenemodel.GLBAnimation{}, errors.New("cutscene: SampleGLTFAnimation requires a 3D timeline player")
	}

	nodes := collectBuiltNodes3D(b)
	origLocal := make([]math3d.Transform, len(nodes))
	origRotNorm := make([]math3d.Quat, len(nodes))
	for i, n := range nodes {
		origLocal[i] = n.Local
		origRotNorm[i] = normalizeQuat(n.Local.Rot)
	}

	// A drawable's own weights come before those of its LOD levels, the order they are restored in.
	var morphs []*sampledMorph
	var origWeights [][]float32
	for _, d := range b.Drawables {
		if w := d.MorphWeights(); len(w) > 0 {
			morphs = append(morphs, &sampledMorph{d: d, node: d.Node})
			origWeights = append(origWeights, w)
		}
		for k, ln := range d.LODNodes {
			if ln.Node != nil {
				m := &sampledMorph{d: d, node: ln.Node, level: k, own: d.LODMorphWeights(k) != nil}
				morphs = append(morphs, m)
				origWeights = append(origWeights, m.weights())
			}
		}
	}

	defer func() {
		p.Reset()
		for i, n := range nodes {
			n.Local = origLocal[i]
		}
		for i, m := range morphs {
			if m.level == 0 {
				_ = m.d.SetMorphWeights(origWeights[i])
			} else if m.own {
				_ = m.d.SetLODMorphWeights(m.level, origWeights[i])
			}
		}
	}()

	times, durs := buildSampleSchedule(p.Length(), fps)
	numSamples := len(durs)

	hasCamClips := false
	for _, tr := range p.camTracks {
		if len(tr.Clips) > 0 {
			hasCamClips = true
			break
		}
	}

	posSamples := make([][]math3d.Vec3, len(nodes))
	rotSamples := make([][]math3d.Quat, len(nodes))
	scaleSamples := make([][]math3d.Vec3, len(nodes))
	for i := range nodes {
		posSamples[i] = make([]math3d.Vec3, numSamples)
		rotSamples[i] = make([]math3d.Quat, numSamples)
		scaleSamples[i] = make([]math3d.Vec3, numSamples)
	}
	posChanged := make([]bool, len(nodes))
	rotChanged := make([]bool, len(nodes))
	scaleChanged := make([]bool, len(nodes))
	weightSamples := make([][][]float32, len(morphs))
	weightsChanged := make([]bool, len(morphs))
	for i := range morphs {
		weightSamples[i] = make([][]float32, numSamples)
	}

	var camPos []math3d.Vec3
	var camRot []math3d.Quat
	var firstCamProj scene3d.Projection
	gotCam := false
	camProjChanged := false
	if hasCamClips {
		camPos = make([]math3d.Vec3, numSamples)
		camRot = make([]math3d.Quat, numSamples)
	}

	for s, dur := range durs {
		p.Seek(dur)
		for i, n := range nodes {
			loc := n.Local
			if !isFiniteVec3(loc.Pos) || !isFiniteQuat(loc.Rot) || !isFiniteVec3(loc.Scale) {
				return scenemodel.GLBAnimation{}, fmt.Errorf("cutscene: non-finite transform on node %q at sample %d (%v)", n.Name, s, dur)
			}
			q := normalizeQuat(loc.Rot)
			if s > 0 && rotSamples[i][s-1].Dot(q) < 0 {
				q = math3d.Quat{X: -q.X, Y: -q.Y, Z: -q.Z, W: -q.W}
			}
			posSamples[i][s] = loc.Pos
			rotSamples[i][s] = q
			scaleSamples[i][s] = loc.Scale

			if s == 0 {
				posChanged[i] = vec3Differs(loc.Pos, origLocal[i].Pos)
				rotChanged[i] = quatDiffers(q, origRotNorm[i])
				scaleChanged[i] = vec3Differs(loc.Scale, origLocal[i].Scale)
			} else {
				if !posChanged[i] && vec3Differs(loc.Pos, posSamples[i][0]) {
					posChanged[i] = true
				}
				if !rotChanged[i] && quatDiffers(q, rotSamples[i][0]) {
					rotChanged[i] = true
				}
				if !scaleChanged[i] && vec3Differs(loc.Scale, scaleSamples[i][0]) {
					scaleChanged[i] = true
				}
			}
		}

		for i, m := range morphs {
			w := m.weights()
			m.sampleOwn = m.sampleOwn || m.level > 0 && m.d.LODMorphWeights(m.level) != nil
			ref := origWeights[i]
			if s > 0 {
				ref = weightSamples[i][0]
			}
			if !weightsChanged[i] && weightsDiffer(w, ref) {
				weightsChanged[i] = true
			}
			weightSamples[i][s] = w
		}

		if hasCamClips {
			cam, ok := p.Camera3D()
			if ok {
				if !isFiniteVec3(cam.Pos) || !isFiniteQuat(cam.Rot) {
					return scenemodel.GLBAnimation{}, fmt.Errorf("cutscene: non-finite camera pose at sample %d (%v)", s, dur)
				}
				if !gotCam {
					firstCamProj = cam.Projection
					gotCam = true
				} else if cam.Projection != firstCamProj {
					camProjChanged = true
				}
				q := normalizeQuat(cam.Rot)
				if s > 0 && camRot[s-1].Dot(q) < 0 {
					q = math3d.Quat{X: -q.X, Y: -q.Y, Z: -q.Z, W: -q.W}
				}
				camPos[s] = cam.Pos
				camRot[s] = q
			}
		}
	}

	animName := cutsceneAnimName(p.target.CutscenePath)
	anim := scenemodel.GLBAnimation{
		Name:    animName,
		Times:   times,
		Events:  p.gltfSignalEvents(0, p.length),
		Skipped: p.unexportedGLTFTracks(""),
	}
	if camProjChanged {
		anim.Skipped = append(anim.Skipped, scenemodel.ExportSkipped{Kind: "animation_channel", Target: CutsceneCameraNodeName, Detail: "camera field of view or projection changes; only the first sample's projection is exported"})
	}

	for i, n := range nodes {
		if posChanged[i] {
			anim.Channels = append(anim.Channels, scenemodel.GLBChannel{
				Node:         n,
				Path:         scenemodel.GLBPathTranslation,
				Translations: posSamples[i],
			})
		}
		if rotChanged[i] {
			anim.Channels = append(anim.Channels, scenemodel.GLBChannel{
				Node:      n,
				Path:      scenemodel.GLBPathRotation,
				Rotations: rotSamples[i],
			})
		}
		if scaleChanged[i] {
			anim.Channels = append(anim.Channels, scenemodel.GLBChannel{
				Node:   n,
				Path:   scenemodel.GLBPathScale,
				Scales: scaleSamples[i],
			})
		}
	}

	for i, m := range morphs {
		if weightsChanged[i] && m.node != nil && (m.level == 0 || m.sampleOwn) {
			anim.Channels = append(anim.Channels, scenemodel.GLBChannel{
				Node:    m.node,
				Path:    scenemodel.GLBPathWeights,
				Weights: weightSamples[i],
			})
		}
	}

	if hasCamClips && gotCam {
		anim.CameraNode = &scenemodel.GLBCameraNode{
			Name:        CutsceneCameraNodeName,
			Translation: camPos[0],
			Rotation:    camRot[0],
			Projection:  firstCamProj,
		}
		anim.Channels = append(anim.Channels,
			scenemodel.GLBChannel{
				NodeName:     CutsceneCameraNodeName,
				Path:         scenemodel.GLBPathTranslation,
				Translations: camPos,
			},
			scenemodel.GLBChannel{
				NodeName:  CutsceneCameraNodeName,
				Path:      scenemodel.GLBPathRotation,
				Rotations: camRot,
			},
		)
	}

	return anim, nil
}

// unexportedGLTFTracks lists the tracks of p that SampleGLTFAnimation cannot represent as glTF node channels, in track order, once per object and property or track kind; prefix starts each Detail and names the nested cutscene the tracks come from.
func (p *TimelinePlayer) unexportedGLTFTracks(prefix string) []scenemodel.ExportSkipped {
	var out []scenemodel.ExportSkipped
	seen := make(map[[2]string]bool)
	add := func(target, key, detail string) {
		if seen[[2]string{target, key}] {
			return
		}
		seen[[2]string{target, key}] = true
		out = append(out, scenemodel.ExportSkipped{Kind: "animation_channel", Target: target, Detail: prefix + detail})
	}
	trackTarget := func(ti int, tr *Track) string {
		switch {
		case tr.Target != "":
			return tr.Target
		case tr.ID != "":
			return tr.ID
		}
		return fmt.Sprintf("track %d", ti)
	}
	for ti := range p.c.Tracks {
		tr := &p.c.Tracks[ti]
		switch tr.Kind {
		case TrackAnimation:
			for _, ac := range p.animClips {
				if ac.trackIdx != ti {
					continue
				}
				for ai := range ac.anim.Tracks {
					atr := &ac.anim.Tracks[ai]
					if animNodeChannel(atr.Property) != 0 || strings.HasPrefix(atr.Property, animclip.PropertyMorphPrefix) {
						continue
					}
					objID := atr.Target
					if objID == "" {
						objID = ac.target
					}
					add(objID, atr.Property, fmt.Sprintf("track %d %s: %s", ti, atr.Property, unexportedPropertyReason(atr.Property)))
				}
			}
		case TrackDriver:
			if animNodeChannel(tr.Property) == 0 {
				add(tr.Target, tr.Property, fmt.Sprintf("track %d driver %s: %s", ti, tr.Property, unexportedPropertyReason(tr.Property)))
			}
		case TrackActivation:
			add(tr.Target, string(tr.Kind), fmt.Sprintf("track %d activation: visibility changes are not exported", ti))
		case TrackActor:
			for ci := range tr.Clips {
				if tr.Clips[ci].State != "" {
					add(tr.Target, "state", fmt.Sprintf("track %d actor states: anim3d state playback is not exported", ti))
					break
				}
			}
		case TrackSignal:
			// Markers that fire are exported as clip events.
		case TrackDialogue, TrackSound, TrackMusic:
			add(trackTarget(ti, tr), string(tr.Kind), fmt.Sprintf("track %d %s: not representable in glTF", ti, tr.Kind))
		case TrackControl:
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				switch {
				case cl.Cutscene != "":
					for _, nc := range p.nestedCutscenes {
						if nc.trackIdx == ti && nc.clipIdx == ci {
							for _, sk := range nc.player.unexportedGLTFTracks(fmt.Sprintf("%snested cutscene %q ", prefix, cl.Cutscene)) {
								add(sk.Target, sk.Detail, strings.TrimPrefix(sk.Detail, prefix))
							}
						}
					}
				case cl.Particles != "" || cl.Particles3D != "":
					target := cl.Target
					if target == "" {
						target = trackTarget(ti, tr)
					}
					add(target, "particles", fmt.Sprintf("track %d control: particles are not exported", ti))
				default:
					add(trackTarget(ti, tr), "control", fmt.Sprintf("track %d control: custom clips are not exported", ti))
				}
			}
		case TrackCamera, TrackIK, TrackAim, TrackSplineIK, TrackRagdoll, TrackCopy, TrackParent, TrackSpring, TrackSimulation, TrackStretch:
			// These tracks move node transforms or the camera pose, which are sampled.
		default:
			add(trackTarget(ti, tr), string(tr.Kind), fmt.Sprintf("track %d %s: custom track kinds are not exported", ti, tr.Kind))
		}
	}
	return out
}

// gltfSignalEvents returns the markers of p's signal tracks, then those of its nested cutscenes, as clip events at offset plus their time in seconds, with Args as Data, leaving out the markers after end, which playback never reaches. Track order is kept, so SortClipEvents leaves markers at one time in the order they fire.
func (p *TimelinePlayer) gltfSignalEvents(offset, end time.Duration) []anim3d.ClipEvent {
	var out []anim3d.ClipEvent
	for ti := range p.c.Tracks {
		tr := &p.c.Tracks[ti]
		if tr.Kind != TrackSignal {
			continue
		}
		for _, m := range tr.Markers {
			at := time.Duration(m.At)
			if at > end {
				continue
			}
			out = append(out, anim3d.ClipEvent{Time: float32((offset + at).Seconds()), Name: m.Name, Data: cloneAnyMap(m.Args)})
		}
	}
	for i := range p.nestedCutscenes {
		nc := &p.nestedCutscenes[i]
		start := time.Duration(nc.clip.Start)
		if start > end {
			continue
		}
		childEnd := min(time.Duration(nc.clip.Duration), nc.player.length, end-start)
		out = append(out, nc.player.gltfSignalEvents(offset+start, childEnd)...)
	}
	return out
}

// unexportedPropertyReason says why an animation or driver property that does not drive a node transform channel is not exported.
func unexportedPropertyReason(property string) string {
	switch {
	case strings.HasPrefix(property, "material."):
		return "material animation is not exported"
	case property == "alpha":
		return "alpha fades are not exported"
	case strings.HasPrefix(property, "light."):
		return "light animation is not exported"
	case strings.HasPrefix(property, "camera."):
		return "camera lens animation is not exported"
	}
	return "only node translation, rotation and scale are exported"
}

// buildSampleSchedule returns strictly increasing float32 timestamps and matching Seek
// durations for k = 0..ceil(length*fps), clamping the last sample to length.
func buildSampleSchedule(length time.Duration, fps int) ([]float32, []time.Duration) {
	if length <= 0 {
		return []float32{0}, []time.Duration{0}
	}
	lenNs := int64(length)
	sec := lenNs / int64(time.Second)
	rem := lenNs % int64(time.Second)
	extra := (rem*int64(fps) + int64(time.Second) - 1) / int64(time.Second)
	lastK := sec*int64(fps) + extra

	times := make([]float32, 0, lastK+1)
	durs := make([]time.Duration, 0, lastK+1)
	for k := int64(0); k <= lastK; k++ {
		var dur time.Duration
		var t float32
		if k == lastK {
			dur = length
			t = float32(length.Seconds())
		} else {
			dur = time.Duration(math.Round(float64(k) * float64(time.Second) / float64(fps)))
			if dur > length {
				dur = length
				t = float32(length.Seconds())
			} else {
				t = float32(float64(k) / float64(fps))
			}
		}
		if len(times) > 0 && t <= times[len(times)-1] {
			durs[len(durs)-1] = dur
			continue
		}
		times = append(times, t)
		durs = append(durs, dur)
	}
	return times, durs
}

func collectBuiltNodes3D(b *scenemodel.Built) []*scene3d.Node {
	if len(b.Layers) == 0 {
		return nil
	}
	names := make([]string, 0, len(b.Layers))
	for name := range b.Layers {
		names = append(names, name)
	}
	slices.Sort(names)

	nodeToLayer := make(map[*scene3d.Node]bool, len(b.Layers))
	var parent *scene3d.Node
	for _, name := range names {
		n := b.Layers[name]
		if n == nil {
			continue
		}
		nodeToLayer[n] = true
		if parent == nil && n.Parent() != nil {
			parent = n.Parent()
		}
	}

	layerRoots := make([]*scene3d.Node, 0, len(b.Layers))
	addedLayer := make(map[*scene3d.Node]bool, len(b.Layers))
	if parent != nil {
		for _, ch := range parent.Children() {
			if nodeToLayer[ch] && !addedLayer[ch] {
				layerRoots = append(layerRoots, ch)
				addedLayer[ch] = true
			}
		}
	}
	for _, name := range names {
		n := b.Layers[name]
		if n != nil && !addedLayer[n] {
			layerRoots = append(layerRoots, n)
			addedLayer[n] = true
		}
	}

	var out []*scene3d.Node
	visited := make(map[*scene3d.Node]bool)
	var walk func(n *scene3d.Node)
	walk = func(n *scene3d.Node) {
		if n == nil || visited[n] {
			return
		}
		visited[n] = true
		out = append(out, n)
		for _, ch := range n.Children() {
			walk(ch)
		}
	}
	for _, lr := range layerRoots {
		walk(lr)
	}
	return out
}

func cutsceneAnimName(cutscenePath string) string {
	p := strings.TrimSpace(cutscenePath)
	if p == "" {
		return "cutscene"
	}
	base := path.Base(strings.ReplaceAll(p, "\\", "/"))
	name := strings.TrimSuffix(base, ".cutscene.yaml")
	name = strings.TrimSuffix(name, ".yaml")
	name = strings.TrimSuffix(name, ".yml")
	if name == "" || name == "." || name == "/" {
		return base
	}
	return name
}

func normalizeQuat(q math3d.Quat) math3d.Quat {
	lenSq := q.LenSq()
	if lenSq < 1e-12 {
		return math3d.QuatIdentity()
	}
	inv := float32(1.0 / math.Sqrt(float64(lenSq)))
	return math3d.Quat{X: q.X * inv, Y: q.Y * inv, Z: q.Z * inv, W: q.W * inv}
}

// sampledMorph is a drawable whose morph weights SampleGLTFAnimation samples, or with a level above 0 a coarser LOD level of it at the node it is drawn at.
type sampledMorph struct {
	d     *scenemodel.Drawable
	node  *scene3d.Node
	level int
	// own and sampleOwn report that the level had weights of its own before sampling and at a sample; a level that only follows the drawable gets no channel.
	own, sampleOwn bool
}

// weights returns a copy of the weights m is drawn with.
func (m *sampledMorph) weights() []float32 {
	if m.level > 0 {
		if w := m.d.LODMorphWeights(m.level); w != nil {
			return w
		}
	}
	return m.d.MorphWeights()
}

func weightsDiffer(a, b []float32) bool {
	if len(a) != len(b) {
		return true
	}
	for i := range a {
		if math.Abs(float64(a[i]-b[i])) > 1e-6 {
			return true
		}
	}
	return false
}

func vec3Differs(a, b math3d.Vec3) bool {
	return a.Sub(b).LenSq() > 1e-12
}

func quatDiffers(a, b math3d.Quat) bool {
	if a.Dot(b) < 0 {
		b = math3d.Quat{X: -b.X, Y: -b.Y, Z: -b.Z, W: -b.W}
	}
	dx := a.X - b.X
	dy := a.Y - b.Y
	dz := a.Z - b.Z
	dw := a.W - b.W
	return dx*dx+dy*dy+dz*dz+dw*dw > 1e-12
}

func isFiniteFloat32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func isFiniteVec3(v math3d.Vec3) bool {
	return isFiniteFloat32(v.X) && isFiniteFloat32(v.Y) && isFiniteFloat32(v.Z)
}

func isFiniteQuat(q math3d.Quat) bool {
	return isFiniteFloat32(q.X) && isFiniteFloat32(q.Y) && isFiniteFloat32(q.Z) && isFiniteFloat32(q.W)
}
