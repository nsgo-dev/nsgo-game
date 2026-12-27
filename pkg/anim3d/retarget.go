package anim3d

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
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
	// Roles lists the profile's roles both maps name, in profile order; each drives one track of the result.
	Roles []string
	// Chains lists, sorted, the chains both maps name; each drives one track per destination chain bone.
	Chains []string
	// RootMotion reports whether the root role's translation was transferred, which needs the profile's first role (Hips in the built-in profiles) in both maps.
	RootMotion bool
	// RootScale is the factor the root's travel is scaled by: the destination's rest root height over the source's, or 1 when either is not above the origin or RootMotion is false.
	RootScale float32
}

// Retarget maps src, a clip whose joint indices are srcRig's, onto dstRig through two bone maps of the same profile, srcMap for srcRig's bone names and dstMap for dstRig's, and returns a new clip whose joint indices are dstRig's.
//
// src is read as players read a clip: a tracked joint takes its sampled transform, with an identity component for an empty channel (ClipFromGLTF seeds those from the rest pose), and an untracked joint keeps srcRig's rest transform. Rotations transfer in model space relative to each rig's rest pose: a mapped bone turns from its rest orientation by the same model-space rotation as its source bone turns from the source's rest orientation. Before that, each destination bone's rest orientation is turned so it points where the source bone points at rest (a T-pose clip plays as a T-pose on an A-pose rig), using the joint of the next mapped role down its line of first children in profile order, so a shoulder aims at its upper arm and a foot at its toes. In the humanoid profile the jaw, the eyes and every finger but the middle one branch off that line: the head never aims at them, and a hand aims along its middle finger. Roles without a mapped role down their line, such as the head, toes and fingertips, keep the correction of their nearest mapped ancestor role, and a root role (Hips) keeps its own orientation. When both maps name the profile's first role, its translation moves the destination root from its rest position by the source root's offset from its own, scaled by the ratio of the rigs' rest root heights (model-space Y, so both rigs are taken to stand on Y = 0; 1 when either is not above it). Root height needs only the root bone, unlike leg length, which rigs without feet lack. When either map lacks the root role, no root motion is transferred and the other roles still are.
//
// A chain both maps name (a tail, a wing) transfers whatever its two bone counts: each chain is measured along its rest joints and normalised to length 1, each destination bone takes the source chain's model-space rotation at the same share of the length, blended between the source bones around it, and its rest is corrected to point along the source chain there; the tip takes the source tip's rotation. A chain of one bone, such as a clavicle or a toe, points along the bone toward its farthest child bone in the rig for that correction, so a one-bone destination chain is turned to point where the source chain's first bone points at rest, and a one-bone source chain sets where every destination bone points; a chain of one bone without a child bone away from it keeps its rest orientation. Other translations and every scale keep the destination rest values, and destination bones without a role or chain keep their rest local transforms.
//
// Only roles and chains both maps name are transferred. A map that fails Validate, whose profile is unknown or differs from the other map's, with a role outside its profile or a bone its rig does not have is an error wrapping ErrRetarget and ErrSourceBoneMap or ErrTargetBoneMap. The result has src's name, duration, loop flag and events, and one track per driven destination joint, keyed at src's keyframe times or at opts.FrameRate.
func Retarget(src *Clip, srcRig, dstRig *Rig, srcMap, dstMap *BoneMap, opts RetargetOptions) (*Clip, error) {
	out, _, err := RetargetWithReport(src, srcRig, dstRig, srcMap, dstMap, opts)
	return out, err
}

// retargetMap is a bone map resolved against a rig: its profile, its roles' joints and its chains' joints from base to tip.
type retargetMap struct {
	profile BoneProfile
	bones   map[string]int
	chains  map[string][]int
}

// chainDrive is how one destination chain joint is driven: the model-space rotation of source joints a and b blended by w, after the rest correction corr.
type chainDrive struct {
	a, b int
	w    float32
	corr math3d.Quat
}

// RetargetWithReport is Retarget that also reports the roles and chains it transferred and whether, and by how much, it carried root motion.
func RetargetWithReport(src *Clip, srcRig, dstRig *Rig, srcMap, dstMap *BoneMap, opts RetargetOptions) (*Clip, RetargetReport, error) {
	var rep RetargetReport
	if src == nil || srcRig == nil || dstRig == nil || srcMap == nil || dstMap == nil {
		return nil, rep, fmt.Errorf("%w: nil clip, rig or bone map", ErrRetarget)
	}
	if opts.FrameRate < 0 || math.IsNaN(float64(opts.FrameRate)) || math.IsInf(float64(opts.FrameRate), 0) {
		return nil, rep, fmt.Errorf("%w: frame rate %v is not a positive finite number", ErrRetarget, opts.FrameRate)
	}
	sm, err := retargetBones(srcMap, srcRig, ErrSourceBoneMap, "source")
	if err != nil {
		return nil, rep, err
	}
	dm, err := retargetBones(dstMap, dstRig, ErrTargetBoneMap, "destination")
	if err != nil {
		return nil, rep, err
	}
	if sm.profile.Name != dm.profile.Name || !slices.Equal(sm.profile.Roles, dm.profile.Roles) {
		return nil, rep, fmt.Errorf("%w: %w: profile %q does not match the source's profile %q", ErrRetarget, ErrTargetBoneMap, dm.profile.Name, sm.profile.Name)
	}
	srcBones, dstBones := sm.bones, dm.bones
	for _, tr := range src.Tracks {
		if tr.JointIndex < 0 || tr.JointIndex >= srcRig.JointCount() {
			return nil, rep, fmt.Errorf("%w: clip %q track joint %d is outside the source rig's %d joints", ErrRetarget, src.Name, tr.JointIndex, srcRig.JointCount())
		}
	}
	profile := dm.profile
	var branch map[string]bool
	if profile.Name == ProfileHumanoid {
		branch = humanoidBranchRoles
	}
	var roles []string
	parentOf := make(map[string]string, len(profile.Roles))
	firstChild := make(map[string]string, len(profile.Roles))
	for _, r := range profile.Roles {
		parentOf[r.Name] = r.Parent
		if _, ok := firstChild[r.Parent]; r.Parent != "" && !ok && !branch[r.Name] {
			firstChild[r.Parent] = r.Name
		}
		if _, ok := srcBones[r.Name]; !ok {
			continue
		}
		if _, ok := dstBones[r.Name]; ok {
			roles = append(roles, r.Name)
		}
	}

	srcRest := srcRig.RestPose()
	dstRest := dstRig.RestPose()
	srcRestG := rigGlobals(srcRig, srcRest.Joints)
	dstRestG := rigGlobals(dstRig, dstRest.Joints)
	pos := func(g []math3d.Transform, bones map[string]int, role string) math3d.Vec3 { return g[bones[role]].Pos }

	// correction[role] turns the destination bone's rest orientation so it points where the source bone points at rest.
	correction := make(map[string]math3d.Quat, len(roles))
	for _, role := range roles {
		c := math3d.QuatIdentity()
		parent := parentOf[role]
		for p := parent; p != ""; p = parentOf[p] {
			if pc, ok := correction[p]; ok {
				c = pc
				break
			}
		}
		for aim := firstChild[role]; parent != "" && aim != ""; aim = firstChild[aim] {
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
	root := ""
	if len(profile.Roles) > 0 {
		root = profile.Roles[0].Name
	}
	rep.RootMotion = root != "" && slices.Contains(roles, root)
	rep.RootScale = 1
	var srcRootRest, dstRootRest math3d.Vec3
	if rep.RootMotion {
		srcRootRest = pos(srcRestG, srcBones, root)
		dstRootRest = pos(dstRestG, dstBones, root)
		if srcRootRest.Y > 1e-6 && dstRootRest.Y > 1e-6 {
			rep.RootScale = dstRootRest.Y / srcRootRest.Y
		}
	}

	// chains[j] drives destination chain joint j.
	chains := map[int]chainDrive{}
	for _, name := range slices.Sorted(maps.Keys(dm.chains)) {
		sc, ok := sm.chains[name]
		if !ok {
			continue
		}
		rep.Chains = append(rep.Chains, name)
		for i, d := range chainDrives(sc, dm.chains[name], srcRig, dstRig, srcRestG, dstRestG) {
			chains[dm.chains[name][i]] = d
		}
	}

	roleOfDst := make(map[int]string, len(roles))
	for _, role := range roles {
		roleOfDst[dstBones[role]] = role
	}
	times := retargetTimes(src, opts.FrameRate)
	out := &Clip{Name: src.Name, Duration: src.Duration, Loop: src.Loop, LoopMode: src.LoopMode, JointCount: dstRig.JointCount(), Events: slices.Clone(src.Events), Pair: clonePairing(src.Pair)}
	tracks := make(map[int]*JointTrack, len(roles)+len(chains))
	newTrack := func(j int, moves bool) {
		rest := dstRest.Joints[j]
		tr := &JointTrack{JointIndex: j, Translations: []Vec3Keyframe{{Value: rest.Pos}}, Scales: []Vec3Keyframe{{Value: rest.Scale}}}
		if moves {
			tr.Translations = make([]Vec3Keyframe, 0, len(times))
		}
		tr.Rotations = make([]QuatKeyframe, 0, len(times))
		tracks[j] = tr
	}
	for _, role := range roles {
		newTrack(dstBones[role], rep.RootMotion && role == root)
	}
	for j := range chains {
		newTrack(j, false)
	}
	srcLocal := make([]math3d.Transform, srcRig.JointCount())
	dstLocal := make([]math3d.Transform, dstRig.JointCount())
	dstG := make([]math3d.Transform, dstRig.JointCount())
	for _, t := range times {
		copy(srcLocal, srcRest.Joints)
		if opts.Sampler != nil {
			opts.Sampler.SampleLocal(t, srcLocal)
		} else {
			for i := range src.Tracks {
				tr := &src.Tracks[i]
				srcLocal[tr.JointIndex] = src.sampleTrack(tr, t)
			}
		}
		srcG := rigGlobals(srcRig, srcLocal)
		delta := func(s int) math3d.Quat { return srcG[s].Rot.Mul(srcRestG[s].Rot.Inverse()) }
		copy(dstLocal, dstRest.Joints)
		for _, j := range dstRig.evalOrder {
			parent := math3d.TransformIdentity()
			if p := dstRig.parents[j]; p >= 0 {
				parent = dstG[p]
			}
			role, isRole := roleOfDst[j]
			chain, isChain := chains[j]
			if isRole || isChain {
				var world math3d.Quat
				if isRole {
					world = delta(srcBones[role]).Mul(correction[role]).Mul(dstRestG[j].Rot)
				} else {
					d := delta(chain.a)
					if chain.w > 0 {
						d = d.Slerp(delta(chain.b), chain.w)
					}
					world = d.Mul(chain.corr).Mul(dstRestG[j].Rot)
				}
				dstLocal[j].Rot = parent.Rot.Inverse().Mul(world.Norm()).Norm()
				moves := isRole && rep.RootMotion && role == root
				if moves {
					target := dstRootRest.Add(srcG[srcBones[role]].Pos.Sub(srcRootRest).Scale(rep.RootScale))
					dstLocal[j].Pos = parent.Inverse().TransformPoint(target)
				}
				tr := tracks[j]
				q := dstLocal[j].Rot
				if n := len(tr.Rotations); n > 0 && tr.Rotations[n-1].Value.Dot(q) < 0 {
					q = math3d.Quat{X: -q.X, Y: -q.Y, Z: -q.Z, W: -q.W}
				}
				tr.Rotations = append(tr.Rotations, QuatKeyframe{Time: t, Value: q})
				if moves {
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

// chainParams returns the share of the chain's rest length at each of its joints, from 0 at the base to 1 at the tip; a chain of coincident joints is spread evenly.
func chainParams(chain []int, g []math3d.Transform) []float32 {
	t := make([]float32, len(chain))
	var total float32
	for i := 1; i < len(chain); i++ {
		total += g[chain[i]].Pos.Sub(g[chain[i-1]].Pos).Len()
		t[i] = total
	}
	for i := range t {
		if total > 1e-6 {
			t[i] /= total
		} else if len(chain) > 1 {
			t[i] = float32(i) / float32(len(chain)-1)
		}
	}
	return t
}

// chainDrives matches the destination chain dst to the source chain src by share of rest length. Destination segment i, from joint i to i+1, takes the source rotation at its midpoint, blended between the midpoints of the source segments around it (each turned by its base joint) and held beyond the first and last, and a correction from its rest direction to the source segment's direction there. The tip joint takes the source tip's rotation (the base's for a chain of one joint) and the correction before it. A chain of one joint has no segment, so its direction is the one restAim gives in its rig.
func chainDrives(src, dst []int, srcRig, dstRig *Rig, srcG, dstG []math3d.Transform) []chainDrive {
	st, dt := chainParams(src, srcG), chainParams(dst, dstG)
	n := len(src) - 1 // source segments
	mid := func(k int) float32 { return (st[k] + st[k+1]) / 2 }
	// srcFirst is the rest direction of the source's first bone, which drives the destination where the source has no segment or the destination has one bone.
	srcFirst, srcFirstOK := restAim(srcRig, srcG, src[0])
	if n > 0 {
		srcFirst, srcFirstOK = srcG[src[1]].Pos.Sub(srcG[src[0]].Pos), true
	}
	out := make([]chainDrive, len(dst))
	if len(dst) == 1 {
		corr := math3d.QuatIdentity()
		if dstDir, ok := restAim(dstRig, dstG, dst[0]); ok && srcFirstOK {
			corr = quatFromTo(dstDir, srcFirst, math3d.Vec3{})
		}
		out[0] = chainDrive{a: src[0], b: src[0], corr: corr}
		return out
	}
	corr := math3d.QuatIdentity()
	for i := range dst {
		if i == len(dst)-1 {
			out[i] = chainDrive{a: src[n], b: src[n], corr: corr}
			break
		}
		d := chainDrive{a: src[0], b: src[0]}
		dstDir := dstG[dst[i+1]].Pos.Sub(dstG[dst[i]].Pos)
		if n == 0 {
			if srcFirstOK {
				corr = quatFromTo(dstDir, srcFirst, math3d.Vec3{})
			}
		} else {
			u := (dt[i] + dt[i+1]) / 2
			switch {
			case u <= mid(0):
			case u >= mid(n-1):
				d.a, d.b = src[n-1], src[n-1]
			default:
				for k := 0; k < n-1; k++ {
					if u <= mid(k+1) {
						d.a, d.b = src[k], src[k+1]
						if span := mid(k+1) - mid(k); span > 1e-6 {
							d.w = (u - mid(k)) / span
						}
						break
					}
				}
			}
			seg := n - 1
			for k := range n {
				if u <= st[k+1] {
					seg = k
					break
				}
			}
			srcDir := srcG[src[seg+1]].Pos.Sub(srcG[src[seg]].Pos)
			corr = quatFromTo(dstDir, srcDir, math3d.Vec3{})
		}
		d.corr = corr
		out[i] = d
	}
	return out
}

// restAim returns the model-space direction from joint j to its farthest child bone in rig at the rest globals g, the direction of the bone that starts at j, and false when no child bone lies away from j. Taking the farthest child passes over helper joints close to j, such as twist or corrective bones, and only bones count, so a prop or socket node parented to j does not.
func restAim(rig *Rig, g []math3d.Transform, j int) (math3d.Vec3, bool) {
	var dir math3d.Vec3
	best := float32(1e-12)
	for c, p := range rig.parents {
		if p != j {
			continue
		}
		if b, ok := rig.BoneIndex(rig.names[c]); !ok || b != c {
			continue
		}
		if d := g[c].Pos.Sub(g[j].Pos); d.LenSq() > best {
			dir, best = d, d.LenSq()
		}
	}
	return dir, best > 1e-12
}

// retargetBones resolves m's profile, and its roles and chains to joint indices of rig; its errors wrap ErrRetarget and mapErr, the sentinel naming the map, and which names the rig.
func retargetBones(m *BoneMap, rig *Rig, mapErr error, which string) (retargetMap, error) {
	var rm retargetMap
	if err := m.Validate(); err != nil {
		return rm, fmt.Errorf("%w: %w: %w", ErrRetarget, mapErr, err)
	}
	p, err := m.ResolveProfile()
	if err != nil {
		return rm, fmt.Errorf("%w: %w: profile %q is not built in and the map lists no roles", ErrRetarget, mapErr, m.Profile)
	}
	rm.profile = p
	known := make(map[string]bool, len(p.Roles))
	for _, r := range p.Roles {
		known[r.Name] = true
	}
	rm.bones = make(map[string]int, len(m.Bones))
	for _, role := range slices.Sorted(maps.Keys(m.Bones)) {
		if !known[role] {
			return rm, fmt.Errorf("%w: %w: role %q is not a %s role", ErrRetarget, mapErr, role, p.Name)
		}
		j, ok := rig.BoneIndex(m.Bones[role])
		if !ok {
			return rm, fmt.Errorf("%w: %w: maps %s to bone %q, which the %s rig does not have", ErrRetarget, mapErr, role, m.Bones[role], which)
		}
		rm.bones[role] = j
	}
	rm.chains = make(map[string][]int, len(m.Chains))
	for _, name := range slices.Sorted(maps.Keys(m.Chains)) {
		for _, bone := range m.Chains[name] {
			j, ok := rig.BoneIndex(bone)
			if !ok {
				return rm, fmt.Errorf("%w: %w: maps chain %s to bone %q, which the %s rig does not have", ErrRetarget, mapErr, name, bone, which)
			}
			rm.chains[name] = append(rm.chains[name], j)
		}
	}
	return rm, nil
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
