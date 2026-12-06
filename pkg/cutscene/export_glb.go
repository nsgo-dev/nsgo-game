package cutscene

import (
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/scenemodel"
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
// consecutive keyframes have a non-negative dot product), and scale (VEC3).
//
// When the cutscene contains camera clips, SampleGLTFAnimation also records the evaluated
// TimelinePlayer.Camera3D() pose at each sample on an extra CameraNode named
// "cutscene_camera" with translation and rotation channels.
//
// After sampling, p.Reset() is called and all sampled Built node transforms are restored
// to their values before sampling.
//
// Track properties that core glTF 2.0 does not represent are not exported: activation/
// visibility, animated FOV, dialogue, sound, music, signals, and anim3d skeletal state
// playback.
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

	defer func() {
		p.Reset()
		for i, n := range nodes {
			n.Local = origLocal[i]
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

	var camPos []math3d.Vec3
	var camRot []math3d.Quat
	var firstCamProj scene3d.Projection
	gotCam := false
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

		if hasCamClips {
			cam, ok := p.Camera3D()
			if ok {
				if !isFiniteVec3(cam.Pos) || !isFiniteQuat(cam.Rot) {
					return scenemodel.GLBAnimation{}, fmt.Errorf("cutscene: non-finite camera pose at sample %d (%v)", s, dur)
				}
				if !gotCam {
					firstCamProj = cam.Projection
					gotCam = true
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
		Name:  animName,
		Times: times,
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
