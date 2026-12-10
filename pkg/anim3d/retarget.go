package anim3d

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/game/pkg/math3d"
)

var (
	// ErrRetarget is wrapped by every error Retarget returns for a clip, rig or bone map it cannot use.
	ErrRetarget = errors.New("anim3d: retarget")
	// ErrSourceBoneMap and ErrTargetBoneMap are wrapped, beside ErrRetarget, by the Retarget errors a bone map causes, naming the source or the destination map so a caller can point at the file at fault.
	ErrSourceBoneMap = errors.New("source bone map")
	ErrTargetBoneMap = errors.New("destination bone map")
)

// RetargetOptions tunes Retarget. The zero value samples the source clip at its own keyframe times.
type RetargetOptions struct {
	// FrameRate, when positive, samples the source clip at this many frames per second (and at its end) instead of at the union of its keyframe times.
	FrameRate float32
	// Sampler, when set, poses the source instead of the clip's tracks. The clip still supplies the name, duration, loop flag, events and keyframe times.
	Sampler RetargetSampler
}

// RetargetSampler poses a retarget source: SampleLocal receives local holding the source rig's rest pose and overwrites the joints the source animates at time t. Use one to retarget STEP and CUBICSPLINE glTF clips at their exact values through a Player with looping off, which Seek(t)s and copies its LocalTransforms into local.
type RetargetSampler interface {
	SampleLocal(t time.Duration, local []math3d.Transform)
}

// RetargetSamplerFunc adapts a function to RetargetSampler.
type RetargetSamplerFunc func(t time.Duration, local []math3d.Transform)

// SampleLocal calls f(t, local).
func (f RetargetSamplerFunc) SampleLocal(t time.Duration, local []math3d.Transform) { f(t, local) }

// RetargetReport says what RetargetWithReport transferred.
type RetargetReport struct {
	// Roles lists the humanoid roles both maps name, in HumanoidBones order; each drives one track of the result.
	Roles []string
	// RootMotion reports whether the Hips translation was transferred, which needs Hips in both maps.
	RootMotion bool
	// RootScale is the factor the Hips travel is scaled by: the destination's rest hip height over the source's, or 1 when either is not above the origin or RootMotion is false.
	RootScale float32
}

// humanoidParent is each humanoid role's parent role, and humanoidAim lists, per role, the roles below it whose joint its bone points at, nearest first. A role with no aim role mapped in both rigs keeps its parent role's rest correction.
var (
	humanoidParent = map[string]string{
		"Spine": "Hips", "Chest": "Spine", "Neck": "Chest", "Head": "Neck",
		"LeftUpperArm": "Chest", "LeftLowerArm": "LeftUpperArm", "LeftHand": "LeftLowerArm",
		"RightUpperArm": "Chest", "RightLowerArm": "RightUpperArm", "RightHand": "RightLowerArm",
		"LeftUpperLeg": "Hips", "LeftLowerLeg": "LeftUpperLeg", "LeftFoot": "LeftLowerLeg",
		"RightUpperLeg": "Hips", "RightLowerLeg": "RightUpperLeg", "RightFoot": "RightLowerLeg",
	}
	humanoidAim = map[string][]string{
		"Spine": {"Chest", "Neck", "Head"}, "Chest": {"Neck", "Head"}, "Neck": {"Head"},
		"LeftUpperArm": {"LeftLowerArm", "LeftHand"}, "LeftLowerArm": {"LeftHand"},
		"RightUpperArm": {"RightLowerArm", "RightHand"}, "RightLowerArm": {"RightHand"},
		"LeftUpperLeg": {"LeftLowerLeg", "LeftFoot"}, "LeftLowerLeg": {"LeftFoot"},
		"RightUpperLeg": {"RightLowerLeg", "RightFoot"}, "RightLowerLeg": {"RightFoot"},
	}
)

// Retarget maps src, a clip whose joint indices are srcRig's, onto dstRig through two humanoid bone maps, srcMap for srcRig's bone names and dstMap for dstRig's, and returns a new clip whose joint indices are dstRig's.
//
// src is read as players read a clip: a tracked joint takes its sampled transform, with an identity component for an empty channel (ClipFromGLTF seeds those from the rest pose), and an untracked joint keeps srcRig's rest transform. Rotations transfer in model space relative to each rig's rest pose: a mapped bone turns from its rest orientation by the same model-space rotation as its source bone turns from the source's rest orientation. Before that, each destination bone's rest orientation is turned so it points where the source bone points at rest (a T-pose clip plays as a T-pose on an A-pose rig), using the joint of the next mapped role down the chain; hands, feet and the head keep their parent role's correction, and Hips keeps its own orientation. When both maps name Hips, the Hips translation moves the destination hips from their rest position by the source hips' offset from theirs, scaled by the ratio of the rigs' rest hip heights (model-space Y, so both rigs are taken to stand on Y = 0; 1 when either is not above it). Hip height needs only the Hips bone, unlike leg length, which rigs without feet lack. When either map lacks Hips, no root motion is transferred and the other roles still are. Other translations and every scale keep the destination rest values, and destination bones without a role keep their rest local transforms.
//
// Only roles both maps name are transferred. A map that fails Validate, whose profile is not humanoid, with a role outside HumanoidBones or a bone its rig does not have is an error wrapping ErrRetarget and ErrSourceBoneMap or ErrTargetBoneMap. The result has src's name, duration, loop flag and events, and one track per mapped destination joint, keyed at src's keyframe times or at opts.FrameRate.
func Retarget(src *Clip, srcRig, dstRig *Rig, srcMap, dstMap *BoneMap, opts RetargetOptions) (*Clip, error) {
	out, _, err := RetargetWithReport(src, srcRig, dstRig, srcMap, dstMap, opts)
	return out, err
}

// RetargetWithReport is Retarget that also reports the roles it transferred and whether, and by how much, it carried root motion.
func RetargetWithReport(src *Clip, srcRig, dstRig *Rig, srcMap, dstMap *BoneMap, opts RetargetOptions) (*Clip, RetargetReport, error) {
	var rep RetargetReport
	if src == nil || srcRig == nil || dstRig == nil || srcMap == nil || dstMap == nil {
		return nil, rep, fmt.Errorf("%w: nil clip, rig or bone map", ErrRetarget)
	}
	if opts.FrameRate < 0 || math.IsNaN(float64(opts.FrameRate)) || math.IsInf(float64(opts.FrameRate), 0) {
		return nil, rep, fmt.Errorf("%w: frame rate %v is not a positive finite number", ErrRetarget, opts.FrameRate)
	}
	srcBones, err := retargetBones(srcMap, srcRig, ErrSourceBoneMap, "source")
	if err != nil {
		return nil, rep, err
	}
	dstBones, err := retargetBones(dstMap, dstRig, ErrTargetBoneMap, "destination")
	if err != nil {
		return nil, rep, err
	}
	for _, tr := range src.Tracks {
		if tr.JointIndex < 0 || tr.JointIndex >= srcRig.JointCount() {
			return nil, rep, fmt.Errorf("%w: clip %q track joint %d is outside the source rig's %d joints", ErrRetarget, src.Name, tr.JointIndex, srcRig.JointCount())
		}
	}
	var roles []string
	for _, role := range HumanoidBones {
		if _, ok := srcBones[role]; !ok {
			continue
		}
		if _, ok := dstBones[role]; ok {
			roles = append(roles, role)
		}
	}

	srcRest := srcRig.RestPose()
	dstRest := dstRig.RestPose()
	srcRestG := rigGlobals(srcRig, srcRest.Joints)
	dstRestG := rigGlobals(dstRig, dstRest.Joints)
	pos := func(g []math3d.Transform, bones map[string]int, role string) math3d.Vec3 { return g[bones[role]].Pos }

	// correction[role] turns the destination bone's rest orientation so it points where the source bone points at rest.
	correction := make(map[string]math3d.Quat, len(roles))
	for _, role := range HumanoidBones {
		if !slices.Contains(roles, role) {
			continue
		}
		c := math3d.QuatIdentity()
		if parent := humanoidParent[role]; parent != "" {
			if pc, ok := correction[parent]; ok {
				c = pc
			}
		}
		for _, aim := range humanoidAim[role] {
			if slices.Contains(roles, aim) {
				srcDir := pos(srcRestG, srcBones, aim).Sub(pos(srcRestG, srcBones, role))
				dstDir := pos(dstRestG, dstBones, aim).Sub(pos(dstRestG, dstBones, role))
				c = quatFromTo(dstDir, srcDir, math3d.Vec3{})
				break
			}
		}
		correction[role] = c
	}
	rep.Roles = roles
	rep.RootMotion = slices.Contains(roles, "Hips")
	rep.RootScale = 1
	var srcHipsRest, dstHipsRest math3d.Vec3
	if rep.RootMotion {
		srcHipsRest = pos(srcRestG, srcBones, "Hips")
		dstHipsRest = pos(dstRestG, dstBones, "Hips")
		if srcHipsRest.Y > 1e-6 && dstHipsRest.Y > 1e-6 {
			rep.RootScale = dstHipsRest.Y / srcHipsRest.Y
		}
	}

	roleOfDst := make(map[int]string, len(roles))
	for _, role := range roles {
		roleOfDst[dstBones[role]] = role
	}
	times := retargetTimes(src, opts.FrameRate)
	out := &Clip{Name: src.Name, Duration: src.Duration, Loop: src.Loop, JointCount: dstRig.JointCount(), Events: slices.Clone(src.Events)}
	tracks := make(map[int]*JointTrack, len(roles))
	for _, role := range roles {
		j := dstBones[role]
		rest := dstRest.Joints[j]
		tr := &JointTrack{JointIndex: j, Translations: []Vec3Keyframe{{Value: rest.Pos}}, Scales: []Vec3Keyframe{{Value: rest.Scale}}}
		if role == "Hips" {
			tr.Translations = make([]Vec3Keyframe, 0, len(times))
		}
		tr.Rotations = make([]QuatKeyframe, 0, len(times))
		tracks[j] = tr
	}
	srcLocal := make([]math3d.Transform, srcRig.JointCount())
	dstLocal := make([]math3d.Transform, dstRig.JointCount())
	dstG := make([]math3d.Transform, dstRig.JointCount())
	for _, t := range times {
		copy(srcLocal, srcRest.Joints)
		if opts.Sampler != nil {
			opts.Sampler.SampleLocal(t, srcLocal)
		} else {
			for _, tr := range src.Tracks {
				srcLocal[tr.JointIndex] = sampleTrack(tr, t)
			}
		}
		srcG := rigGlobals(srcRig, srcLocal)
		copy(dstLocal, dstRest.Joints)
		for _, j := range dstRig.evalOrder {
			parent := math3d.TransformIdentity()
			if p := dstRig.parents[j]; p >= 0 {
				parent = dstG[p]
			}
			if role, ok := roleOfDst[j]; ok {
				s := srcBones[role]
				delta := srcG[s].Rot.Mul(srcRestG[s].Rot.Inverse())
				world := delta.Mul(correction[role]).Mul(dstRestG[j].Rot).Norm()
				dstLocal[j].Rot = parent.Rot.Inverse().Mul(world).Norm()
				if role == "Hips" {
					target := dstHipsRest.Add(srcG[s].Pos.Sub(srcHipsRest).Scale(rep.RootScale))
					dstLocal[j].Pos = parent.Inverse().TransformPoint(target)
				}
				tr := tracks[j]
				q := dstLocal[j].Rot
				if n := len(tr.Rotations); n > 0 && tr.Rotations[n-1].Value.Dot(q) < 0 {
					q = math3d.Quat{X: -q.X, Y: -q.Y, Z: -q.Z, W: -q.W}
				}
				tr.Rotations = append(tr.Rotations, QuatKeyframe{Time: t, Value: q})
				if role == "Hips" {
					tr.Translations = append(tr.Translations, Vec3Keyframe{Time: t, Value: dstLocal[j].Pos})
				}
			}
			dstG[j] = parent.Mul(dstLocal[j])
		}
	}
	for _, j := range slices.Sorted(maps.Keys(tracks)) {
		out.Tracks = append(out.Tracks, *tracks[j])
	}
	return out, rep, nil
}

// retargetBones resolves m's roles to joint indices of rig; its errors wrap ErrRetarget and mapErr, the sentinel naming the map, and which names the rig.
func retargetBones(m *BoneMap, rig *Rig, mapErr error, which string) (map[string]int, error) {
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %w: %w", ErrRetarget, mapErr, err)
	}
	if m.Profile != "humanoid" {
		return nil, fmt.Errorf("%w: %w: profile %q is not humanoid", ErrRetarget, mapErr, m.Profile)
	}
	bones := make(map[string]int, len(m.Bones))
	for _, role := range slices.Sorted(maps.Keys(m.Bones)) {
		if !slices.Contains(HumanoidBones, role) {
			return nil, fmt.Errorf("%w: %w: role %q is not a humanoid role", ErrRetarget, mapErr, role)
		}
		j, ok := rig.BoneIndex(m.Bones[role])
		if !ok {
			return nil, fmt.Errorf("%w: %w: maps %s to bone %q, which the %s rig does not have", ErrRetarget, mapErr, role, m.Bones[role], which)
		}
		bones[role] = j
	}
	return bones, nil
}

// rigGlobals returns the model-space transform of every joint of rig for the local transforms local.
func rigGlobals(rig *Rig, local []math3d.Transform) []math3d.Transform {
	g := make([]math3d.Transform, len(local))
	for _, j := range rig.evalOrder {
		if p := rig.parents[j]; p >= 0 {
			g[j] = g[p].Mul(local[j])
		} else {
			g[j] = local[j]
		}
	}
	return g
}

// retargetTimes returns the sorted, distinct times Retarget samples src at: 0, every keyframe time within the clip and its end, or every 1/fps and the end when fps is positive.
func retargetTimes(src *Clip, fps float32) []time.Duration {
	end := max(src.Duration, 0)
	times := []time.Duration{0, end}
	if fps > 0 {
		step := float64(time.Second) / float64(fps)
		for i := 1; ; i++ {
			t := time.Duration(math.Round(float64(i) * step))
			if t >= end {
				break
			}
			times = append(times, t)
		}
	} else {
		for _, tr := range src.Tracks {
			for _, k := range tr.Translations {
				times = append(times, k.Time)
			}
			for _, k := range tr.Rotations {
				times = append(times, k.Time)
			}
			for _, k := range tr.Scales {
				times = append(times, k.Time)
			}
		}
	}
	times = slices.DeleteFunc(times, func(t time.Duration) bool { return t < 0 || t > end })
	slices.Sort(times)
	return slices.Compact(times)
}
