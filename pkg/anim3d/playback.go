package anim3d

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// Playback errors returned by glTF clip conversion and Player operations.
var (
	// ErrNilDocument is returned when a nil *gltf.Document is passed.
	ErrNilDocument = errors.New("anim3d: nil gltf document")
	// ErrInvalidAnimation is returned when an animation index is out of range.
	ErrInvalidAnimation = errors.New("anim3d: animation index out of range")
	// ErrAnimationNotFound is returned when no animation matches the given name.
	ErrAnimationNotFound = errors.New("anim3d: animation not found")
	// ErrInvalidSkin is returned when a skin index or skinned node is out of range.
	ErrInvalidSkin = errors.New("anim3d: skin index out of range")
	// ErrSkinBoneConflict is returned by NewRigAllSkins when two skins give one bone name to different nodes.
	ErrSkinBoneConflict = errors.New("anim3d: skins give one bone name to different nodes")
)

// ClipFromGLTF converts doc.Animations[animIndex] into an anim3d.Clip whose
// JointTrack indices match doc.Nodes indices (0..len(doc.Nodes)-1).
//
// For every node targeted by the animation, any TRS component not driven by a
// channel is seeded from that node's rest transform in doc so sampling preserves
// bone offsets and bind orientations. Untargeted nodes are omitted from Tracks
// so BoneMask and LayerStack overrides leave them untouched.
//
// KHR_animation_pointer channels are kept on Clip.Pointers; those that target
// a node's translation, rotation, scale or weights also drive Pose.Joints and
// Pose.Morphs, overriding an ordinary channel on the same node and path as
// Player does.
//
// CUBICSPLINE channels extract their keyframe values; use Player directly when exact TRS STEP or CUBICSPLINE interpolation or per-node world and skin joint matrices are needed. Any timed events stored in the animation's glTF extras (see LoadEventsFromGLTFExtras) are attached to the returned Clip, and paired-animation metadata in extras.nsgo_pair (see LoadPairsFromGLTFExtras) becomes Clip.Pair; malformed "events", "nsgo_events" or "nsgo_pair" entries return a *loaderr.Error instead of being dropped. Loop defaults to false.
func ClipFromGLTF(doc *gltf.Document, animIndex int) (*Clip, error) {
	return clipFromGLTF(doc, animIndex, false)
}

func clipFromGLTF(doc *gltf.Document, animIndex int, preserveCurves bool) (*Clip, error) {
	if doc == nil {
		return nil, ErrNilDocument
	}
	if animIndex < 0 || animIndex >= len(doc.Animations) {
		return nil, fmt.Errorf("%w: %d (count %d)", ErrInvalidAnimation, animIndex, len(doc.Animations))
	}

	anim := &doc.Animations[animIndex]
	trackByNode := make(map[int]*JointTrack)
	getTrack := func(nodeIdx int) *JointTrack {
		tr, ok := trackByNode[nodeIdx]
		if !ok {
			tr = &JointTrack{JointIndex: nodeIdx}
			trackByNode[nodeIdx] = tr
		}
		return tr
	}

	var curves map[int][]gltf.AnimationChannel
	var morphs []morphTrack
	var maxSec float32 = anim.Duration
	// KHR_animation_pointer channels that target a node's translation, rotation, scale or weights drive the same joint and morph state as ordinary channels, after them, as Player applies them, so the clip's Joints and Morphs match Player.Pose.
	channels := anim.Channels
	if nodePtrs := nodePointerChannels(anim.Pointers); len(nodePtrs) > 0 {
		channels = append(slices.Clip(anim.Channels), nodePtrs...)
	}
	for ci := range channels {
		ch := &channels[ci]
		if ch.TargetNode < 0 || ch.TargetNode >= len(doc.Nodes) {
			continue
		}
		n := len(ch.Times)
		if n == 0 || ch.Stride <= 0 {
			continue
		}
		if last := ch.Times[n-1]; last > maxSec {
			maxSec = last
		}

		isCubic := ch.Interpolation == gltf.InterpolationCubicSpline
		keyMult := 1
		if isCubic {
			keyMult = 3
		}
		if len(ch.Values) < n*keyMult*ch.Stride {
			continue
		}

		// Graph clips are private snapshots. Public clips keep editable keyframes as their only source of joint values.
		if preserveCurves && (isCubic || ch.Interpolation == gltf.InterpolationStep) &&
			((ch.Path == gltf.PathRotation && ch.Stride == 4) || ((ch.Path == gltf.PathTranslation || ch.Path == gltf.PathScale) && ch.Stride == 3)) {
			if curves == nil {
				curves = make(map[int][]gltf.AnimationChannel)
			}
			getTrack(ch.TargetNode)
			curve := *ch
			curve.Times = slices.Clone(ch.Times)
			curve.Values = slices.Clone(ch.Values)
			curves[ch.TargetNode] = append(curves[ch.TargetNode], curve)
			continue
		}

		valOffset := func(k int) int {
			if isCubic {
				return (k*3 + 1) * ch.Stride
			}
			return k * ch.Stride
		}

		switch ch.Path {
		case gltf.PathWeights:
			track := *ch
			track.Times = slices.Clone(ch.Times)
			track.Values = slices.Clone(ch.Values)
			morphs = append(morphs, morphTrack{channel: track, rest: gltf.ResolveWeights(doc, ch.TargetNode)})
		case gltf.PathTranslation:
			if ch.Stride < 3 {
				continue
			}
			tr := getTrack(ch.TargetNode)
			kfs := make([]Vec3Keyframe, n)
			for k := range n {
				off := valOffset(k)
				kfs[k] = Vec3Keyframe{
					Time:  durationFromSeconds(ch.Times[k]),
					Value: math3d.Vec3{X: ch.Values[off], Y: ch.Values[off+1], Z: ch.Values[off+2]},
				}
			}
			tr.Translations = kfs
		case gltf.PathRotation:
			if ch.Stride < 4 {
				continue
			}
			tr := getTrack(ch.TargetNode)
			kfs := make([]QuatKeyframe, n)
			for k := range n {
				off := valOffset(k)
				kfs[k] = QuatKeyframe{
					Time:  durationFromSeconds(ch.Times[k]),
					Value: math3d.Quat{X: ch.Values[off], Y: ch.Values[off+1], Z: ch.Values[off+2], W: ch.Values[off+3]}.Norm(),
				}
			}
			tr.Rotations = kfs
		case gltf.PathScale:
			if ch.Stride < 3 {
				continue
			}
			tr := getTrack(ch.TargetNode)
			kfs := make([]Vec3Keyframe, n)
			for k := range n {
				off := valOffset(k)
				kfs[k] = Vec3Keyframe{
					Time:  durationFromSeconds(ch.Times[k]),
					Value: math3d.Vec3{X: ch.Values[off], Y: ch.Values[off+1], Z: ch.Values[off+2]},
				}
			}
			tr.Scales = kfs
		}
	}

	nodeIndices := make([]int, 0, len(trackByNode))
	for idx := range trackByNode {
		nodeIndices = append(nodeIndices, idx)
	}
	sort.Ints(nodeIndices)

	tracks := make([]JointTrack, len(nodeIndices))
	for i, nodeIdx := range nodeIndices {
		tr := trackByNode[nodeIdx]
		rest := doc.Nodes[nodeIdx]
		if len(tr.Translations) == 0 {
			tr.Translations = []Vec3Keyframe{{Time: 0, Value: rest.Translation}}
		}
		if len(tr.Rotations) == 0 {
			tr.Rotations = []QuatKeyframe{{Time: 0, Value: rest.Rotation.Norm()}}
		}
		if len(tr.Scales) == 0 {
			tr.Scales = []Vec3Keyframe{{Time: 0, Value: rest.Scale}}
		}
		tracks[i] = *tr
	}

	var pointers []gltf.PointerChannel
	var pointerRest map[string][]float32
	for pi := range anim.Pointers {
		pch := &anim.Pointers[pi]
		n := len(pch.Times)
		if n == 0 || pch.Stride <= 0 || pch.Pointer == "" {
			continue
		}
		keyMult := 1
		if pch.Interpolation == gltf.InterpolationCubicSpline {
			keyMult = 3
		}
		if len(pch.Values) < n*keyMult*pch.Stride {
			continue
		}
		if last := pch.Times[n-1]; last > maxSec {
			maxSec = last
		}
		cp := *pch
		cp.Times = slices.Clone(pch.Times)
		cp.Values = slices.Clone(pch.Values)
		pointers = append(pointers, cp)
		if pointerRest == nil {
			pointerRest = make(map[string][]float32)
		}
		if _, exists := pointerRest[pch.Pointer]; !exists {
			pointerRest[pch.Pointer] = readDocumentPointer(doc, pch.Pointer, pch.Stride)
		}
	}

	clip := &Clip{
		Name:        anim.Name,
		Duration:    durationFromSeconds(maxSec),
		JointCount:  len(doc.Nodes),
		Tracks:      tracks,
		Pointers:    pointers,
		morphs:      morphs,
		curves:      curves,
		pointerRest: pointerRest,
	}

	if len(anim.Extras) > 0 {
		events, err := parseGLTFAnimationExtras(animIndex, anim.Extras, nil)
		if err != nil {
			return nil, err
		}
		clip.Events = events
		pairing, err := parseGLTFAnimationPair(animIndex, anim.Extras, nil)
		if err != nil {
			return nil, err
		}
		clip.Pair = pairing
	}

	return clip, nil
}

// nodePointerChannels converts the pointer channels that target a node's translation, rotation, scale or weights into ordinary node channels.
func nodePointerChannels(pointers []gltf.PointerChannel) []gltf.AnimationChannel {
	var out []gltf.AnimationChannel
	for i := range pointers {
		pch := &pointers[i]
		ni, prop, ok := parseNodePointer(pch.Pointer)
		if !ok {
			continue
		}
		var path gltf.TargetPath
		switch prop {
		case "translation":
			path = gltf.PathTranslation
		case "rotation":
			path = gltf.PathRotation
		case "scale":
			path = gltf.PathScale
		case "weights":
			path = gltf.PathWeights
		default:
			continue
		}
		out = append(out, gltf.AnimationChannel{
			TargetNode:    ni,
			Path:          path,
			Interpolation: pch.Interpolation,
			Times:         pch.Times,
			Values:        pch.Values,
			Stride:        pch.Stride,
		})
	}
	return out
}

// ClipsFromGLTF converts every animation in doc into an anim3d.Clip in document
// order.
func ClipsFromGLTF(doc *gltf.Document) ([]*Clip, error) {
	if doc == nil {
		return nil, ErrNilDocument
	}
	clips := make([]*Clip, len(doc.Animations))
	for i := range doc.Animations {
		clip, err := ClipFromGLTF(doc, i)
		if err != nil {
			return nil, err
		}
		clips[i] = clip
	}
	return clips, nil
}

type sceneNodeBinding struct {
	docIdx          int
	node            *scene3d.Node
	parent          *scene3d.Node
	parentBoundPrev bool // true when parent was already verified earlier in boundNodes (or is root)
}

type pointerNodeTarget struct {
	nodeIdx int
	path    gltf.TargetPath
}

// Player drives glTF 2.0 node and KHR_animation_pointer animation playback on
// fixed time.Duration steps matching gameloop.Loop.Update.
//
// Player evaluates translation, rotation (shortest-path quaternion Slerp for
// LINEAR and Hermite spline normalization for CUBICSPLINE), scale, morph target
// weight, and KHR_animation_pointer channels across STEP, LINEAR, and
// CUBICSPLINE interpolation modes. It maintains its own per-instance node
// transforms, world matrices, morph weights, and pointer values without
// mutating the underlying *gltf.Document, allowing multiple Players to animate
// the same loaded asset independently.
//
// Player also implements PoseSampler via Update and Pose.
type Player struct {
	doc *gltf.Document

	parents       []int
	evalOrder     []int
	skinMeshNodes []int

	hasMatrices bool
	hasWeights  bool
	hasPointers bool

	restLocal     []math3d.Transform
	restHasMatrix []bool
	restMatrix    []math3d.Mat4
	restWeights   [][]float32

	pointerKeys      []string
	pointerNodeLinks []pointerNodeTarget
	restPointers     [][]float32
	animPointerSlots [][]int

	animDurations []time.Duration

	local          []math3d.Transform
	localHasMatrix []bool
	localMatrix    []math3d.Mat4
	world          []math3d.Mat4
	weights        [][]float32
	pointers       [][]float32

	// Lazily allocated only when Crossfade / snapshot is used.
	blendLocal        []math3d.Transform
	blendHasMatrix    []bool
	blendMatrix       []math3d.Mat4
	blendWeights      [][]float32
	blendPointers     [][]float32
	snapshotLocal     []math3d.Transform
	snapshotHasMatrix []bool
	snapshotMatrix    []math3d.Mat4
	snapshotWeights   [][]float32
	snapshotPointers  [][]float32

	// Lazily allocated per-animation keyframe index cursors for O(1) sequential sampling.
	channelCursors [][]int
	pointerCursors [][]int

	// Cached scene node bindings for allocation-free ApplyToScene.
	boundScene *scene3d.Scene
	boundRoot  *scene3d.Node
	boundNodes []sceneNodeBinding

	// localValidForAnim tracks which animation's untouched rest state is currently
	// intact in p.local (-1 if invalid or mixed), avoiding full restLocal memmove
	// every frame during steady-state single-animation playback.
	localValidForAnim int

	animIndex int
	time      time.Duration
	phase     time.Duration
	playing   bool
	loop      bool
	loopMode  LoopMode
	speed     float32

	blending      bool
	blendElapsed  time.Duration
	blendDuration time.Duration
	prevAnim      int
	prevTime      time.Duration
	prevPhase     time.Duration
	hasSnapshot   bool
}

// NewPlayer creates a Player bound to doc's node hierarchy, skins, and
// animations. The player validates the node hierarchy (rejecting out-of-range
// children, multiple parents, and cycles), initializes all node transforms to
// doc's bind pose, and computes initial world matrices without mutating doc.
//
// Loop defaults to true and Speed defaults to 1.0. If doc contains animations,
// animation 0 is selected in the stopped state until Play or Crossfade is
// called.
func NewPlayer(doc *gltf.Document) (*Player, error) {
	if doc == nil {
		return nil, ErrNilDocument
	}

	n := len(doc.Nodes)
	parents, evalOrder, err := buildNodeOrder(doc.Nodes)
	if err != nil {
		return nil, err
	}

	hasMatrices := false
	hasWeights := false
	for i := range doc.Nodes {
		node := &doc.Nodes[i]
		if node.HasMatrix {
			hasMatrices = true
		}
		if len(node.Weights) > 0 || (node.Mesh >= 0 && node.Mesh < len(doc.Meshes) && len(doc.Meshes[node.Mesh].Weights) > 0) {
			hasWeights = true
		}
	}
	if !hasWeights {
		for ai := range doc.Animations {
			for ci := range doc.Animations[ai].Channels {
				if doc.Animations[ai].Channels[ci].Path == gltf.PathWeights {
					hasWeights = true
					break
				}
			}
			for pi := range doc.Animations[ai].Pointers {
				if _, prop, ok := parseNodePointer(doc.Animations[ai].Pointers[pi].Pointer); ok && prop == "weights" {
					hasWeights = true
					break
				}
			}
			if hasWeights {
				break
			}
		}
	}

	// Collect all KHR_animation_pointer tracks across doc.Animations into a sorted
	// table so evaluation, crossfading, and Stop run allocation-free with rest
	// defaults taken directly from doc without mutating doc.
	pointerStrides := make(map[string]int)
	for ai := range doc.Animations {
		for pi := range doc.Animations[ai].Pointers {
			pch := &doc.Animations[ai].Pointers[pi]
			if pch.Pointer == "" || pch.Stride <= 0 || len(pch.Times) == 0 {
				continue
			}
			if _, exists := pointerStrides[pch.Pointer]; !exists {
				pointerStrides[pch.Pointer] = pch.Stride
			}
		}
	}
	hasPointers := len(pointerStrides) > 0
	var (
		pointerKeys      []string
		pointerNodeLinks []pointerNodeTarget
		restPointers     [][]float32
		animPointerSlots [][]int
		pointers         [][]float32
	)
	if hasPointers {
		pointerKeys = make([]string, 0, len(pointerStrides))
		for k := range pointerStrides {
			pointerKeys = append(pointerKeys, k)
		}
		sort.Strings(pointerKeys)
		keyToSlot := make(map[string]int, len(pointerKeys))
		pointerNodeLinks = make([]pointerNodeTarget, len(pointerKeys))
		restPointers = make([][]float32, len(pointerKeys))
		pointers = make([][]float32, len(pointerKeys))
		for i, k := range pointerKeys {
			keyToSlot[k] = i
			restPointers[i] = readDocumentPointer(doc, k, pointerStrides[k])
			pointerNodeLinks[i] = pointerNodeTarget{nodeIdx: -1}
			if ni, prop, ok := parseNodePointer(k); ok && ni >= 0 && ni < n {
				switch prop {
				case "translation":
					pointerNodeLinks[i] = pointerNodeTarget{nodeIdx: ni, path: gltf.PathTranslation}
				case "rotation":
					pointerNodeLinks[i] = pointerNodeTarget{nodeIdx: ni, path: gltf.PathRotation}
				case "scale":
					pointerNodeLinks[i] = pointerNodeTarget{nodeIdx: ni, path: gltf.PathScale}
				case "weights":
					pointerNodeLinks[i] = pointerNodeTarget{nodeIdx: ni, path: gltf.PathWeights}
				}
			}
		}
		animPointerSlots = make([][]int, len(doc.Animations))
		for ai := range doc.Animations {
			pts := doc.Animations[ai].Pointers
			if len(pts) == 0 {
				continue
			}
			slots := make([]int, len(pts))
			for pi := range pts {
				if slot, ok := keyToSlot[pts[pi].Pointer]; ok {
					slots[pi] = slot
				} else {
					slots[pi] = -1
				}
			}
			animPointerSlots[ai] = slots
		}
	}

	restLocal := make([]math3d.Transform, n)
	var restHasMatrix []bool
	var restMatrix []math3d.Mat4
	if hasMatrices {
		restHasMatrix = make([]bool, n)
		restMatrix = make([]math3d.Mat4, n)
	}
	var restWeights [][]float32
	if hasWeights {
		restWeights = make([][]float32, n)
	}
	for i := range doc.Nodes {
		node := &doc.Nodes[i]
		tr := math3d.Transform{
			Pos:   node.Translation,
			Rot:   node.Rotation.Norm(),
			Scale: node.Scale,
		}
		if hasMatrices {
			if node.HasMatrix {
				restHasMatrix[i] = true
				restMatrix[i] = node.LocalMatrix
				if pos, rot, scale, ok := node.LocalMatrix.Decompose(); ok {
					tr = math3d.Transform{Pos: pos, Rot: rot, Scale: scale}
				}
			} else {
				restMatrix[i] = tr.ToMat4()
			}
		}
		restLocal[i] = tr
		if hasWeights {
			if len(node.Weights) > 0 {
				w := make([]float32, len(node.Weights))
				copy(w, node.Weights)
				restWeights[i] = w
			} else if node.Mesh >= 0 && node.Mesh < len(doc.Meshes) && len(doc.Meshes[node.Mesh].Weights) > 0 {
				mw := doc.Meshes[node.Mesh].Weights
				w := make([]float32, len(mw))
				copy(w, mw)
				restWeights[i] = w
			}
		}
	}

	var skinMeshNodes []int
	if len(doc.Skins) > 0 {
		skinMeshNodes = make([]int, len(doc.Skins))
		for i := range skinMeshNodes {
			skinMeshNodes[i] = -1
		}
		for i := range doc.Nodes {
			s := doc.Nodes[i].Skin
			if s >= 0 && s < len(skinMeshNodes) && skinMeshNodes[s] == -1 {
				skinMeshNodes[s] = i
			}
		}
	}

	animDurations := make([]time.Duration, len(doc.Animations))
	for i := range doc.Animations {
		animDurations[i] = animationDuration(&doc.Animations[i])
	}

	var localHasMatrix []bool
	var localMatrix []math3d.Mat4
	if hasMatrices {
		localHasMatrix = make([]bool, n)
		localMatrix = make([]math3d.Mat4, n)
	}
	var weights [][]float32
	if hasWeights {
		weights = make([][]float32, n)
	}

	p := &Player{
		doc:               doc,
		parents:           parents,
		evalOrder:         evalOrder,
		skinMeshNodes:     skinMeshNodes,
		hasMatrices:       hasMatrices,
		hasWeights:        hasWeights,
		hasPointers:       hasPointers,
		restLocal:         restLocal,
		restHasMatrix:     restHasMatrix,
		restMatrix:        restMatrix,
		restWeights:       restWeights,
		pointerKeys:       pointerKeys,
		pointerNodeLinks:  pointerNodeLinks,
		restPointers:      restPointers,
		animPointerSlots:  animPointerSlots,
		animDurations:     animDurations,
		local:             make([]math3d.Transform, n),
		localHasMatrix:    localHasMatrix,
		localMatrix:       localMatrix,
		world:             make([]math3d.Mat4, n),
		weights:           weights,
		pointers:          pointers,
		animIndex:         -1,
		localValidForAnim: -1,
		loop:              true,
		loopMode:          LoopRepeat,
		speed:             1,
		prevAnim:          -1,
	}
	if len(doc.Animations) > 0 {
		p.animIndex = 0
	}

	p.resetState(p.local, p.localHasMatrix, p.localMatrix, p.weights, p.pointers)
	p.computeWorldMatrices()
	return p, nil
}

// Play starts or resumes playback of doc.Animations[animIndex].
//
// Switching to a different animation resets Time to 0 (or to the animation's
// Duration when Loop is false and Speed is negative) and cancels any active
// crossfade. Calling Play with the already-selected animation resumes from the
// current Time if paused, or replays from the start (Duration when reversing a
// non-looping clip) if a non-looping clip has already finished. The pose and
// world transforms are evaluated immediately.
func (p *Player) Play(animIndex int) error {
	if p == nil || p.doc == nil {
		return ErrNilDocument
	}
	if animIndex < 0 || animIndex >= len(p.doc.Animations) {
		return fmt.Errorf("%w: %d (count %d)", ErrInvalidAnimation, animIndex, len(p.doc.Animations))
	}

	if animIndex != p.animIndex {
		p.animIndex = animIndex
		p.time = p.startTime(animIndex)
		p.phase = p.time
		p.clearCrossfade()
	} else if !p.playing && p.loopMode == LoopOnce {
		dur := p.animDurations[animIndex]
		if p.speed >= 0 && dur > 0 && p.time >= dur {
			p.time = 0
			p.phase = 0
		} else if p.speed < 0 && p.time <= 0 {
			p.time = dur
			p.phase = dur
		}
	}

	p.playing = true
	p.evaluate()
	return nil
}

// PlayByName finds the first animation in doc whose Name equals name and calls
// Play on it.
func (p *Player) PlayByName(name string) error {
	idx, err := p.findAnimation(name)
	if err != nil {
		return err
	}
	return p.Play(idx)
}

// Crossfade smoothly blends from the current pose into doc.Animations[animIndex]
// over duration.
//
// If duration <= 0, no animation is active yet, or animIndex is already the
// active animation, Crossfade switches immediately and resets Time to 0 (or
// Duration when Loop is false and Speed is negative). Interrupting an
// in-progress crossfade snapshots the current blended pose so transitions never
// pop.
func (p *Player) Crossfade(animIndex int, duration time.Duration) error {
	if p == nil || p.doc == nil {
		return ErrNilDocument
	}
	if animIndex < 0 || animIndex >= len(p.doc.Animations) {
		return fmt.Errorf("%w: %d (count %d)", ErrInvalidAnimation, animIndex, len(p.doc.Animations))
	}

	if duration <= 0 || p.animIndex < 0 || (animIndex == p.animIndex && p.playing) {
		p.animIndex = animIndex
		p.time = p.startTime(animIndex)
		p.phase = p.time
		p.clearCrossfade()
		p.playing = true
		p.evaluate()
		return nil
	}

	if p.blending || !p.playing {
		p.ensureSnapshotBuffers()
		copy(p.snapshotLocal, p.local)
		if p.hasMatrices {
			copy(p.snapshotHasMatrix, p.localHasMatrix)
			copy(p.snapshotMatrix, p.localMatrix)
		}
		if p.hasWeights {
			copyWeightSlices(p.snapshotWeights, p.weights)
		}
		if p.hasPointers {
			copyWeightSlices(p.snapshotPointers, p.pointers)
		}
		p.hasSnapshot = true
	} else {
		p.hasSnapshot = false
	}

	p.prevAnim = p.animIndex
	p.prevTime = p.time
	p.prevPhase = p.phase
	p.animIndex = animIndex
	p.time = p.startTime(animIndex)
	p.phase = p.time
	p.blending = true
	p.blendElapsed = 0
	p.blendDuration = duration
	p.playing = true
	p.evaluate()
	return nil
}

// CrossfadeByName finds the first animation in doc whose Name equals name and
// calls Crossfade on it over duration.
func (p *Player) CrossfadeByName(name string, duration time.Duration) error {
	idx, err := p.findAnimation(name)
	if err != nil {
		return err
	}
	return p.Crossfade(idx, duration)
}

// Pause halts playback while keeping the current Time, pose, and world
// transforms intact.
func (p *Player) Pause() {
	if p == nil {
		return
	}
	p.playing = false
}

// Stop halts playback, resets Time to 0, cancels any active crossfade, and
// restores all nodes to their rest (bind) pose.
func (p *Player) Stop() {
	if p == nil {
		return
	}
	p.playing = false
	p.time = 0
	p.phase = 0
	p.clearCrossfade()
	p.resetState(p.local, p.localHasMatrix, p.localMatrix, p.weights, p.pointers)
	p.computeWorldMatrices()
}

// Seek moves playback to t (wrapped into [0, Duration) for LoopRepeat, folded
// along the triangle wave for LoopPingPong, or clamped to [0, Duration] for
// LoopOnce) and immediately re-evaluates node transforms, world matrices, morph
// weights, and pointer tracks without changing Playing.
func (p *Player) Seek(t time.Duration) {
	if p == nil || p.animIndex < 0 || p.animIndex >= len(p.animDurations) {
		return
	}
	dur := p.animDurations[p.animIndex]
	if dur <= 0 {
		p.time = 0
		p.phase = 0
	} else {
		switch p.loopMode {
		case LoopRepeat:
			p.time = modDuration(t, dur)
			p.phase = p.time
		case LoopPingPong:
			p.phase = wrapPingPongPhase(t, dur)
			p.time = pingPongDuration(p.phase, dur)
		default:
			if t < 0 {
				t = 0
			} else if t > dur {
				t = dur
			}
			p.time = t
			p.phase = t
		}
	}
	p.evaluate()
}

// Step advances playback and any active crossfade by dt (matching
// gameloop.Loop.Update) and recomputes local node transforms, world matrices,
// morph weights, and pointer tracks.
//
// When paused, stopped, or given dt <= 0, Step is a no-op.
func (p *Player) Step(dt time.Duration) {
	if p == nil || !p.playing || dt <= 0 {
		return
	}
	if p.animIndex < 0 || p.animIndex >= len(p.doc.Animations) {
		return
	}

	delta := scalePlayerDuration(dt, p.speed)
	dur := p.animDurations[p.animIndex]
	nextTime, nextPhase, finished := advancePlayerTimeMode(p.time, p.phase, delta, dur, p.loopMode)
	p.time = nextTime
	p.phase = nextPhase

	if p.blending {
		if !p.hasSnapshot && p.prevAnim >= 0 && p.prevAnim < len(p.doc.Animations) {
			prevDur := p.animDurations[p.prevAnim]
			p.prevTime, p.prevPhase, _ = advancePlayerTimeMode(p.prevTime, p.prevPhase, delta, prevDur, p.loopMode)
		}
		p.blendElapsed += dt
		if p.blendElapsed >= p.blendDuration {
			p.clearCrossfade()
		}
	}

	p.evaluate()
	if finished && !p.blending {
		p.playing = false
	}
}

// Update advances playback by dt and returns the resulting node local Pose,
// implementing PoseSampler.
func (p *Player) Update(dt time.Duration) Pose {
	p.Step(dt)
	return p.Pose()
}

// Pose returns a snapshot of local transforms, morph weights, and evaluated
// KHR_animation_pointer values.
func (p *Player) Pose() Pose {
	if p == nil || (len(p.local) == 0 && !p.hasPointers) {
		return Pose{}
	}
	var joints []math3d.Transform
	if len(p.local) > 0 {
		joints = make([]math3d.Transform, len(p.local))
		copy(joints, p.local)
	}
	pose := Pose{Joints: joints}
	for node, w := range p.weights {
		if len(w) > 0 {
			pose.setMorph(node, slices.Clone(w), p.restWeights[node])
		}
	}
	if p.hasPointers {
		for i, k := range p.pointerKeys {
			if len(p.pointers[i]) > 0 {
				pose.setPointer(k, slices.Clone(p.pointers[i]), p.restPointers[i])
			}
		}
	}
	return pose
}

// PointerPose returns a copy of all currently evaluated KHR_animation_pointer
// samples in deterministic sorted pointer order, or nil when the glTF document
// contains no pointer animation tracks. Pass the result to
// scenemodel.Model.ApplyPointers or scenemodel.Built.ApplyPointers.
func (p *Player) PointerPose() []gltf.PointerSample {
	if p == nil || !p.hasPointers || len(p.pointerKeys) == 0 {
		return nil
	}
	out := make([]gltf.PointerSample, len(p.pointerKeys))
	for i, k := range p.pointerKeys {
		out[i] = gltf.PointerSample{
			Pointer: k,
			Values:  slices.Clone(p.pointers[i]),
		}
	}
	return out
}

// RestPointerPose returns the document's initial (rest) values for all
// KHR_animation_pointer paths targeted by any animation in doc, in sorted
// pointer order, without mutating doc.
func (p *Player) RestPointerPose() []gltf.PointerSample {
	if p == nil || !p.hasPointers || len(p.pointerKeys) == 0 {
		return nil
	}
	out := make([]gltf.PointerSample, len(p.pointerKeys))
	for i, k := range p.pointerKeys {
		out[i] = gltf.PointerSample{
			Pointer: k,
			Values:  slices.Clone(p.restPointers[i]),
		}
	}
	return out
}

// PointerValue returns a copy of the current evaluated value for pointer (e.g.
// "/materials/0/emissiveFactor") and true, or (nil, false) if doc has no
// animation targeting pointer.
func (p *Player) PointerValue(pointer string) ([]float32, bool) {
	if p == nil || !p.hasPointers {
		return nil, false
	}
	idx, ok := slices.BinarySearch(p.pointerKeys, pointer)
	if !ok {
		return nil, false
	}
	return slices.Clone(p.pointers[idx]), true
}

// SetLoop controls whether playback repeats at animation boundaries (true,
// equivalent to SetLoopMode(LoopRepeat)) or clamps and stops at the end (false,
// equivalent to SetLoopMode(LoopOnce)).
func (p *Player) SetLoop(loop bool) {
	if p == nil {
		return
	}
	if loop {
		p.SetLoopMode(LoopRepeat)
	} else {
		p.SetLoopMode(LoopOnce)
	}
}

// Loop reports whether playback loops continuously (LoopRepeat or LoopPingPong).
func (p *Player) Loop() bool {
	if p == nil {
		return false
	}
	return p.loopMode != LoopOnce
}

// SetLoopMode sets the playback loop mode (LoopOnce, LoopRepeat, or
// LoopPingPong). Invalid values default to LoopOnce.
func (p *Player) SetLoopMode(mode LoopMode) {
	if p == nil {
		return
	}
	switch mode {
	case LoopOnce, LoopRepeat, LoopPingPong:
	default:
		mode = LoopOnce
	}
	prevMode := p.loopMode
	p.loopMode = mode
	p.loop = mode != LoopOnce
	if mode == LoopPingPong && prevMode != LoopPingPong {
		p.phase = p.time
		p.prevPhase = p.prevTime
	} else if mode != LoopPingPong && prevMode == LoopPingPong {
		p.phase = p.time
		p.prevPhase = p.prevTime
	}
}

// LoopMode returns the active playback loop mode.
func (p *Player) LoopMode() LoopMode {
	if p == nil {
		return LoopOnce
	}
	return p.loopMode
}

// SetSpeed sets the playback speed multiplier. Negative values play in reverse;
// 0 freezes animation time while leaving crossfades able to finish. Non-finite
// values are ignored. When playing a non-looping animation parked at a clamped
// end (0 when flipping negative, or Duration when flipping positive), Time
// jumps to the opposite end and the pose is re-evaluated.
func (p *Player) SetSpeed(speed float32) {
	if p == nil || math.IsNaN(float64(speed)) || math.IsInf(float64(speed), 0) {
		return
	}
	prev := p.speed
	p.speed = speed
	if p.playing && p.loopMode == LoopOnce && p.animIndex >= 0 && p.animIndex < len(p.animDurations) {
		dur := p.animDurations[p.animIndex]
		if dur > 0 {
			if prev >= 0 && speed < 0 && p.time <= 0 {
				p.time = dur
				p.phase = dur
				p.evaluate()
			} else if prev <= 0 && speed > 0 && p.time >= dur {
				p.time = 0
				p.phase = 0
				p.evaluate()
			}
		}
	}
}

// startTime returns the starting playback timestamp for animIndex: Duration
// when playing a non-looping animation in reverse, and 0 otherwise.
func (p *Player) startTime(animIndex int) time.Duration {
	if p.loopMode == LoopOnce && p.speed < 0 && animIndex >= 0 && animIndex < len(p.animDurations) {
		return p.animDurations[animIndex]
	}
	return 0
}

// Speed returns the current playback speed multiplier.
func (p *Player) Speed() float32 {
	if p == nil {
		return 0
	}
	return p.speed
}

// Playing reports whether the player is actively advancing on Step calls.
func (p *Player) Playing() bool {
	if p == nil {
		return false
	}
	return p.playing
}

// AnimationIndex returns the active animation index, or -1 if doc has no
// animations.
func (p *Player) AnimationIndex() int {
	if p == nil {
		return -1
	}
	return p.animIndex
}

// AnimationName returns the name of the active animation, or "" if none is
// active or the animation is unnamed.
func (p *Player) AnimationName() string {
	if p == nil || p.doc == nil || p.animIndex < 0 || p.animIndex >= len(p.doc.Animations) {
		return ""
	}
	return p.doc.Animations[p.animIndex].Name
}

// Time returns the current playback timestamp of the active animation.
func (p *Player) Time() time.Duration {
	if p == nil {
		return 0
	}
	return p.time
}

// Duration returns the duration of the active animation, or 0 if none is
// active.
func (p *Player) Duration() time.Duration {
	if p == nil || p.animIndex < 0 || p.animIndex >= len(p.animDurations) {
		return 0
	}
	return p.animDurations[p.animIndex]
}

// IsCrossfading reports whether a crossfade transition is in progress.
func (p *Player) IsCrossfading() bool {
	if p == nil {
		return false
	}
	return p.blending
}

// CrossfadeProgress returns the normalized crossfade blend weight in [0, 1],
// or 1 when no crossfade is active.
func (p *Player) CrossfadeProgress() float32 {
	if p == nil || !p.blending || p.blendDuration <= 0 {
		return 1
	}
	return math3d.Clamp(float32(p.blendElapsed)/float32(p.blendDuration), 0, 1)
}

// NodeCount returns the number of nodes tracked by the player.
func (p *Player) NodeCount() int {
	if p == nil {
		return 0
	}
	return len(p.local)
}

// LocalTransform returns the current local TRS transform for nodeIndex, or
// TransformIdentity if nodeIndex is out of range.
func (p *Player) LocalTransform(nodeIndex int) math3d.Transform {
	if p == nil || nodeIndex < 0 || nodeIndex >= len(p.local) {
		return math3d.TransformIdentity()
	}
	return p.local[nodeIndex]
}

// LocalTransforms returns a copy of every node's current local TRS transform.
func (p *Player) LocalTransforms() []math3d.Transform {
	if p == nil || len(p.local) == 0 {
		return nil
	}
	out := make([]math3d.Transform, len(p.local))
	copy(out, p.local)
	return out
}

// WorldTransform returns the current world-space 4x4 matrix for nodeIndex, or
// Mat4Identity if nodeIndex is out of range.
func (p *Player) WorldTransform(nodeIndex int) math3d.Mat4 {
	if p == nil || nodeIndex < 0 || nodeIndex >= len(p.world) {
		return math3d.Mat4Identity()
	}
	return p.world[nodeIndex]
}

// WorldTransforms returns a copy of every node's current world-space 4x4
// transformation matrix.
func (p *Player) WorldTransforms() []math3d.Mat4 {
	if p == nil || len(p.world) == 0 {
		return nil
	}
	out := make([]math3d.Mat4, len(p.world))
	copy(out, p.world)
	return out
}

// MorphWeights returns a copy of the current morph target weights for
// nodeIndex, or nil if nodeIndex has no morph weights or is out of range.
func (p *Player) MorphWeights(nodeIndex int) []float32 {
	if p == nil || nodeIndex < 0 || nodeIndex >= len(p.weights) || len(p.weights[nodeIndex]) == 0 {
		return nil
	}
	out := make([]float32, len(p.weights[nodeIndex]))
	copy(out, p.weights[nodeIndex])
	return out
}

// SkinMatrices computes the glTF 2.0 joint skinning matrices for
// doc.Skins[skinIndex]:
//
//	jointMatrix[i] = inverse(worldMatrix[meshNode]) * worldMatrix[joint[i]] * inverseBindMatrix[i]
//
// where meshNode is the first node in doc.Nodes referencing skinIndex. If no
// node references skinIndex (or the mesh node's world matrix is singular),
// inverse(worldMatrix[meshNode]) is omitted and worldMatrix[joint[i]] *
// inverseBindMatrix[i] is returned directly.
//
// Use SkinMatricesInto to reuse a caller-owned buffer with zero heap
// allocations, and SkinMatricesForNode / SkinMatricesForNodeInto when multiple
// mesh nodes share the same skin index.
func (p *Player) SkinMatrices(skinIndex int) ([]math3d.Mat4, error) {
	return p.SkinMatricesInto(skinIndex, nil)
}

// SkinMatricesInto computes the glTF 2.0 joint skinning matrices for
// doc.Skins[skinIndex] into dst[:0], performing zero heap allocations when
// cap(dst) >= len(doc.Skins[skinIndex].Joints).
func (p *Player) SkinMatricesInto(skinIndex int, dst []math3d.Mat4) ([]math3d.Mat4, error) {
	if p == nil || p.doc == nil {
		return nil, ErrNilDocument
	}
	if skinIndex < 0 || skinIndex >= len(p.doc.Skins) {
		return nil, fmt.Errorf("%w: %d (count %d)", ErrInvalidSkin, skinIndex, len(p.doc.Skins))
	}

	meshNode := -1
	if skinIndex < len(p.skinMeshNodes) {
		meshNode = p.skinMeshNodes[skinIndex]
	}
	return p.computeSkinMatrices(skinIndex, meshNode, dst)
}

// SkinMatricesForNode computes the glTF 2.0 joint skinning matrices for the
// skin attached to doc.Nodes[meshNodeIndex], normalizing joint world matrices
// by inverse(worldMatrix[meshNodeIndex]).
func (p *Player) SkinMatricesForNode(meshNodeIndex int) ([]math3d.Mat4, error) {
	return p.SkinMatricesForNodeInto(meshNodeIndex, nil)
}

// SkinMatricesForNodeInto is like SkinMatricesForNode but writes into dst[:0],
// performing zero heap allocations when cap(dst) >= joint count.
func (p *Player) SkinMatricesForNodeInto(meshNodeIndex int, dst []math3d.Mat4) ([]math3d.Mat4, error) {
	if p == nil || p.doc == nil {
		return nil, ErrNilDocument
	}
	if meshNodeIndex < 0 || meshNodeIndex >= len(p.doc.Nodes) {
		return nil, fmt.Errorf("%w: mesh node %d out of range", ErrInvalidSkin, meshNodeIndex)
	}
	skinIndex := p.doc.Nodes[meshNodeIndex].Skin
	if skinIndex < 0 || skinIndex >= len(p.doc.Skins) {
		return nil, fmt.Errorf("%w: node %d has invalid skin %d", ErrInvalidSkin, meshNodeIndex, skinIndex)
	}
	return p.computeSkinMatrices(skinIndex, meshNodeIndex, dst)
}

func (p *Player) computeSkinMatrices(skinIndex, meshNode int, dst []math3d.Mat4) ([]math3d.Mat4, error) {
	skin := &p.doc.Skins[skinIndex]
	jointCount := len(skin.Joints)
	if jointCount == 0 {
		if dst == nil {
			return nil, nil
		}
		return dst[:0], nil
	}

	world := p.world
	var invMesh math3d.Mat4
	hasInvMesh := false
	if meshNode >= 0 && meshNode < len(world) {
		mw := &world[meshNode]
		if !isIdentityMat4(mw) {
			if inv, ok := mw.Inverse(); ok {
				invMesh = inv
				hasInvMesh = true
			}
		}
	}

	joints := skin.Joints
	ibms := skin.InverseBindMatrices
	var out []math3d.Mat4
	if cap(dst) >= jointCount {
		out = dst[:jointCount]
	} else {
		out = make([]math3d.Mat4, jointCount)
	}
	nWorld := uint(len(world))
	allWorldAffine := !p.hasMatrices
	invMeshAffine := hasInvMesh && isAffineMat4(invMesh)
	nIBM := len(ibms)

	if !hasInvMesh && allWorldAffine && nIBM >= jointCount {
		for i, jointNode := range joints {
			if uint(jointNode) >= nWorld {
				return nil, fmt.Errorf("anim3d: skin %d joint %d references out-of-range node %d", skinIndex, i, jointNode)
			}
			jw := &world[jointNode]
			ibm := &ibms[i]
			if ibm[3] == 0 && ibm[7] == 0 && ibm[11] == 0 && ibm[15] == 1 {
				mulAffineMat4Into(&out[i], jw, ibm)
			} else {
				out[i] = (*jw).Mul(*ibm)
			}
		}
		return out, nil
	}

	for i, jointNode := range joints {
		if uint(jointNode) >= nWorld {
			return nil, fmt.Errorf("anim3d: skin %d joint %d references out-of-range node %d", skinIndex, i, jointNode)
		}
		jw := &world[jointNode]
		jwAffine := allWorldAffine || isAffineMat4(*jw)
		var jm math3d.Mat4
		jmAffine := jwAffine
		if i < nIBM {
			ibm := &ibms[i]
			if isIdentityMat4(ibm) {
				jm = *jw
			} else if jwAffine && ibm[3] == 0 && ibm[7] == 0 && ibm[11] == 0 && ibm[15] == 1 {
				mulAffineMat4Into(&jm, jw, ibm)
				jmAffine = true
			} else {
				jm = (*jw).Mul(*ibm)
				jmAffine = isAffineMat4(jm)
			}
		} else {
			jm = *jw
		}
		if hasInvMesh {
			if invMeshAffine && jmAffine {
				mulAffineMat4Into(&out[i], &invMesh, &jm)
			} else {
				out[i] = invMesh.Mul(jm)
			}
		} else {
			out[i] = jm
		}
	}
	return out, nil
}

// ApplyToScene copies current local TRS transforms onto nodes in scene whose
// Name matches a named node in the glTF document, refreshes scene transforms,
// and returns the number of scene nodes updated.
func (p *Player) ApplyToScene(scene *scene3d.Scene) int {
	if p == nil || p.doc == nil || scene == nil || len(p.local) == 0 {
		return 0
	}

	root := scene.Root()
	valid := p.boundScene == scene && p.boundRoot == root && len(p.boundNodes) > 0
	if valid {
		for _, b := range p.boundNodes {
			if b.node.Name != p.doc.Nodes[b.docIdx].Name || b.node.Parent() != b.parent {
				valid = false
				break
			}
			if !b.parentBoundPrev && b.node != root && !b.node.IsDescendantOf(root) {
				valid = false
				break
			}
		}
	}

	if !valid {
		byName := make(map[string]*scene3d.Node, len(p.local))
		scene.Walk(func(n *scene3d.Node) bool {
			if n.Name != "" {
				if _, exists := byName[n.Name]; !exists {
					byName[n.Name] = n
				}
			}
			return true
		})

		p.boundNodes = p.boundNodes[:0]
		seenNodes := make(map[*scene3d.Node]struct{}, len(p.local))
		seenNodes[root] = struct{}{}
		for _, i := range p.evalOrder {
			name := p.doc.Nodes[i].Name
			if name == "" {
				continue
			}
			if sn, ok := byName[name]; ok {
				par := sn.Parent()
				_, parentVerified := seenNodes[par]
				p.boundNodes = append(p.boundNodes, sceneNodeBinding{
					docIdx:          i,
					node:            sn,
					parent:          par,
					parentBoundPrev: parentVerified,
				})
				seenNodes[sn] = struct{}{}
			}
		}
		p.boundScene = scene
		p.boundRoot = root
	}

	for _, b := range p.boundNodes {
		b.node.SetLocal(p.local[b.docIdx])
	}
	updated := len(p.boundNodes)
	if updated > 0 {
		scene.UpdateTransforms()
	}
	return updated
}

// ApplyToNodes copies current local TRS transforms by index onto nodes (where
// nodes[i] corresponds to doc.Nodes[i]) and returns the number of non-nil nodes
// updated.
func (p *Player) ApplyToNodes(nodes []*scene3d.Node) int {
	if p == nil || len(nodes) == 0 {
		return 0
	}
	limit := min(len(nodes), len(p.local))
	updated := 0
	for i := range limit {
		if nodes[i] != nil {
			nodes[i].SetLocal(p.local[i])
			updated++
		}
	}
	return updated
}

func (p *Player) findAnimation(name string) (int, error) {
	if p == nil || p.doc == nil {
		return -1, ErrNilDocument
	}
	for i := range p.doc.Animations {
		if p.doc.Animations[i].Name == name {
			return i, nil
		}
	}
	return -1, fmt.Errorf("%w: %q", ErrAnimationNotFound, name)
}

func (p *Player) clearCrossfade() {
	p.blending = false
	p.blendElapsed = 0
	p.blendDuration = 0
	p.prevAnim = -1
	p.prevTime = 0
	p.prevPhase = 0
	p.hasSnapshot = false
}

func (p *Player) ensureBlendBuffers() {
	n := len(p.local)
	if p.blendLocal == nil {
		p.blendLocal = make([]math3d.Transform, n)
	}
	if p.hasMatrices && p.blendHasMatrix == nil {
		p.blendHasMatrix = make([]bool, n)
		p.blendMatrix = make([]math3d.Mat4, n)
	}
	if p.hasWeights && p.blendWeights == nil {
		p.blendWeights = make([][]float32, n)
	}
	if p.hasPointers && p.blendPointers == nil {
		p.blendPointers = make([][]float32, len(p.pointerKeys))
	}
}

func (p *Player) ensureSnapshotBuffers() {
	n := len(p.local)
	if p.snapshotLocal == nil {
		p.snapshotLocal = make([]math3d.Transform, n)
	}
	if p.hasMatrices && p.snapshotHasMatrix == nil {
		p.snapshotHasMatrix = make([]bool, n)
		p.snapshotMatrix = make([]math3d.Mat4, n)
	}
	if p.hasWeights && p.snapshotWeights == nil {
		p.snapshotWeights = make([][]float32, n)
	}
	if p.hasPointers && p.snapshotPointers == nil {
		p.snapshotPointers = make([][]float32, len(p.pointerKeys))
	}
}

func (p *Player) channelCursorsFor(animIndex int) []int {
	if p.channelCursors == nil {
		p.channelCursors = make([][]int, len(p.doc.Animations))
	}
	if p.channelCursors[animIndex] == nil {
		p.channelCursors[animIndex] = make([]int, len(p.doc.Animations[animIndex].Channels))
	}
	return p.channelCursors[animIndex]
}

func (p *Player) pointerCursorsFor(animIndex int) []int {
	if p.pointerCursors == nil {
		p.pointerCursors = make([][]int, len(p.doc.Animations))
	}
	if p.pointerCursors[animIndex] == nil {
		p.pointerCursors[animIndex] = make([]int, len(p.doc.Animations[animIndex].Pointers))
	}
	return p.pointerCursors[animIndex]
}

func (p *Player) evaluate() {
	if p.animIndex < 0 || p.animIndex >= len(p.doc.Animations) {
		p.resetState(p.local, p.localHasMatrix, p.localMatrix, p.weights, p.pointers)
		p.computeWorldMatrices()
		return
	}

	if !p.blending {
		p.sampleAnimationInto(p.animIndex, p.time, p.local, p.localHasMatrix, p.localMatrix, p.weights, p.pointers)
		p.computeWorldMatrices()
		return
	}

	p.localValidForAnim = -1
	p.ensureBlendBuffers()
	alpha := p.CrossfadeProgress()
	p.sampleAnimationInto(p.animIndex, p.time, p.blendLocal, p.blendHasMatrix, p.blendMatrix, p.blendWeights, p.blendPointers)

	var prevLocal []math3d.Transform
	var prevHasMatrix []bool
	var prevMatrix []math3d.Mat4
	var prevWeights [][]float32
	var prevPointers [][]float32
	if p.hasSnapshot {
		prevLocal = p.snapshotLocal
		prevHasMatrix = p.snapshotHasMatrix
		prevMatrix = p.snapshotMatrix
		prevWeights = p.snapshotWeights
		prevPointers = p.snapshotPointers
	} else if p.prevAnim >= 0 && p.prevAnim < len(p.doc.Animations) {
		p.sampleAnimationInto(p.prevAnim, p.prevTime, p.local, p.localHasMatrix, p.localMatrix, p.weights, p.pointers)
		prevLocal = p.local
		prevHasMatrix = p.localHasMatrix
		prevMatrix = p.localMatrix
		prevWeights = p.weights
		prevPointers = p.pointers
	} else {
		prevLocal = p.restLocal
		prevHasMatrix = p.restHasMatrix
		prevMatrix = p.restMatrix
		prevWeights = p.restWeights
		prevPointers = p.restPointers
	}

	for i := range p.local {
		if p.hasMatrices && prevHasMatrix[i] && p.blendHasMatrix[i] && prevMatrix[i] == p.blendMatrix[i] {
			p.local[i] = p.blendLocal[i]
			p.localHasMatrix[i] = true
			p.localMatrix[i] = p.blendMatrix[i]
		} else {
			p.local[i] = prevLocal[i].Lerp(p.blendLocal[i], alpha)
			if p.hasMatrices {
				p.localHasMatrix[i] = false
			}
		}

		if p.hasWeights {
			pw := prevWeights[i]
			cw := p.blendWeights[i]
			wLen := max(len(pw), len(cw))
			if wLen == 0 {
				p.weights[i] = p.weights[i][:0]
			} else {
				dst := growFloat32(p.weights[i], wLen)
				for k := range wLen {
					var a, b float32
					if k < len(pw) {
						a = pw[k]
					}
					if k < len(cw) {
						b = cw[k]
					}
					dst[k] = math3d.Lerp(a, b, alpha)
				}
				p.weights[i] = dst
			}
		}
	}

	if p.hasPointers {
		for i, k := range p.pointerKeys {
			blendPointerSlices(k, prevPointers[i], p.blendPointers[i], alpha, &p.pointers[i])
		}
	}

	p.computeWorldMatrices()
}

func (p *Player) resetState(
	dstLocal []math3d.Transform,
	dstHasMatrix []bool,
	dstMatrix []math3d.Mat4,
	dstWeights [][]float32,
	dstPointers [][]float32,
) {
	if len(dstLocal) > 0 && len(p.local) > 0 && &dstLocal[0] == &p.local[0] {
		p.localValidForAnim = -1
	}
	copy(dstLocal, p.restLocal)
	if p.hasMatrices {
		copy(dstHasMatrix, p.restHasMatrix)
		copy(dstMatrix, p.restMatrix)
	}
	if p.hasWeights {
		copyWeightSlices(dstWeights, p.restWeights)
	}
	if p.hasPointers {
		copyWeightSlices(dstPointers, p.restPointers)
	}
}

func (p *Player) sampleAnimationInto(
	animIndex int,
	t time.Duration,
	dstLocal []math3d.Transform,
	dstHasMatrix []bool,
	dstMatrix []math3d.Mat4,
	dstWeights [][]float32,
	dstPointers [][]float32,
) {
	isMainLocal := len(dstLocal) > 0 && len(p.local) > 0 && &dstLocal[0] == &p.local[0]
	hasMatrices := p.hasMatrices
	hasWeights := p.hasWeights
	hasPointers := p.hasPointers

	if !hasMatrices && !hasWeights && !hasPointers {
		if !isMainLocal || p.localValidForAnim != animIndex {
			copy(dstLocal, p.restLocal)
		}
		anim := &p.doc.Animations[animIndex]
		cursors := p.channelCursorsFor(animIndex)
		tSec := t.Seconds()
		tBad := math.IsNaN(tSec) || math.IsInf(tSec, 0)
		nLocal := uint(len(dstLocal))

		// Cache keyframe bracket and interpolation fraction across channels sharing
		// the exact same Times backing slice (the common glTF export layout).
		var lastTimes []float32
		var lastKind uint8 // 1 = first key, 2 = last key, 3 = interior linear
		var lastIdx int
		var lastS float32

		for ci := range anim.Channels {
			ch := &anim.Channels[ci]
			nodeIdx := ch.TargetNode
			if uint(nodeIdx) >= nLocal {
				continue
			}
			if ch.Interpolation != gltf.InterpolationLinear {
				applyChannelSample(ch, tSec, &cursors[ci], &dstLocal[nodeIdx], nil, nil)
				continue
			}
			times := ch.Times
			n := len(times)
			stride := ch.Stride
			if n == 0 || stride <= 0 || len(ch.Values) < n*stride {
				continue
			}

			var kind uint8
			var idx int
			var s float32
			if len(lastTimes) == n && &times[0] == &lastTimes[0] {
				kind = lastKind
				idx = lastIdx
				s = lastS
			} else {
				if tBad || n == 1 || tSec <= float64(times[0]) {
					kind = 1
					idx = 0
				} else if tSec >= float64(times[n-1]) {
					kind = 2
					idx = n - 1
				} else {
					idx = findKeyframeIndex(times, tSec, &cursors[ci])
					t0 := float64(times[idx])
					t1 := float64(times[idx+1])
					dt := t1 - t0
					if dt <= 0 {
						kind = 1
					} else {
						kind = 3
						s = float32((tSec - t0) / dt)
						if s < 0 {
							s = 0
						} else if s > 1 {
							s = 1
						}
					}
				}
				lastTimes = times
				lastKind = kind
				lastIdx = idx
				lastS = s
			}

			vals := ch.Values
			dst := &dstLocal[nodeIdx]
			if kind != 3 {
				off := idx * stride
				switch ch.Path {
				case gltf.PathTranslation:
					if stride >= 3 {
						_ = vals[off+2]
						dst.Pos = math3d.Vec3{X: vals[off], Y: vals[off+1], Z: vals[off+2]}
					}
				case gltf.PathScale:
					if stride >= 3 {
						_ = vals[off+2]
						dst.Scale = math3d.Vec3{X: vals[off], Y: vals[off+1], Z: vals[off+2]}
					}
				case gltf.PathRotation:
					if stride >= 4 {
						_ = vals[off+3]
						dst.Rot = fastNormQuat(math3d.Quat{X: vals[off], Y: vals[off+1], Z: vals[off+2], W: vals[off+3]})
					}
				}
				continue
			}

			off0 := idx * stride
			off1 := off0 + stride
			switch ch.Path {
			case gltf.PathTranslation:
				if stride >= 3 {
					_ = vals[off1+2]
					x0, y0, z0 := vals[off0], vals[off0+1], vals[off0+2]
					dst.Pos = math3d.Vec3{
						X: x0 + (vals[off1]-x0)*s,
						Y: y0 + (vals[off1+1]-y0)*s,
						Z: z0 + (vals[off1+2]-z0)*s,
					}
				}
			case gltf.PathScale:
				if stride >= 3 {
					_ = vals[off1+2]
					x0, y0, z0 := vals[off0], vals[off0+1], vals[off0+2]
					dst.Scale = math3d.Vec3{
						X: x0 + (vals[off1]-x0)*s,
						Y: y0 + (vals[off1+1]-y0)*s,
						Z: z0 + (vals[off1+2]-z0)*s,
					}
				}
			case gltf.PathRotation:
				if stride >= 4 {
					_ = vals[off1+3]
					ax, ay, az, aw := vals[off0], vals[off0+1], vals[off0+2], vals[off0+3]
					cx, cy, cz, cw := vals[off1], vals[off1+1], vals[off1+2], vals[off1+3]
					al2 := ax*ax + ay*ay + az*az + aw*aw
					cl2 := cx*cx + cy*cy + cz*cz + cw*cw
					if al2 >= 1-1e-5 && al2 <= 1+1e-5 && cl2 >= 1-1e-5 && cl2 <= 1+1e-5 {
						dot := ax*cx + ay*cy + az*cz + aw*cw
						if dot < 0 {
							cx, cy, cz, cw = -cx, -cy, -cz, -cw
							dot = -dot
						}
						if dot > 0.9995 {
							rx := ax + (cx-ax)*s
							ry := ay + (cy-ay)*s
							rz := az + (cz-az)*s
							rw := aw + (cw-aw)*s
							inv := 1.5 - 0.5*(rx*rx+ry*ry+rz*rz+rw*rw)
							dst.Rot = math3d.Quat{X: rx * inv, Y: ry * inv, Z: rz * inv, W: rw * inv}
							break
						}
					}
					dst.Rot = fastSlerp(
						math3d.Quat{X: ax, Y: ay, Z: az, W: aw},
						math3d.Quat{X: cx, Y: cy, Z: cz, W: cw},
						s,
					)
				}
			}
		}
		if isMainLocal {
			p.localValidForAnim = animIndex
		}
		return
	}

	p.resetState(dstLocal, dstHasMatrix, dstMatrix, dstWeights, dstPointers)

	anim := &p.doc.Animations[animIndex]
	cursors := p.channelCursorsFor(animIndex)
	tSec := t.Seconds()
	nLocal := uint(len(dstLocal))
	for ci := range anim.Channels {
		ch := &anim.Channels[ci]
		nodeIdx := ch.TargetNode
		if uint(nodeIdx) >= nLocal {
			continue
		}
		var hm *bool
		if hasMatrices {
			hm = &dstHasMatrix[nodeIdx]
		}
		var w *[]float32
		if hasWeights {
			w = &dstWeights[nodeIdx]
		}
		applyChannelSample(ch, tSec, &cursors[ci], &dstLocal[nodeIdx], hm, w)
	}
	// Mirror Channels-animated node TRS/weights into any pointer slot targeting
	// the same node property before evaluating anim.Pointers, so PointerPose()
	// and crossfades agree with Channels when another animation in the same glTF
	// targets that node via KHR_animation_pointer.
	if p.hasPointers {
		for slot, link := range p.pointerNodeLinks {
			if link.nodeIdx < 0 || link.nodeIdx >= len(dstLocal) {
				continue
			}
			switch link.path {
			case gltf.PathTranslation:
				pos := dstLocal[link.nodeIdx].Pos
				dst := growFloat32(dstPointers[slot], 3)
				dst[0], dst[1], dst[2] = pos.X, pos.Y, pos.Z
				dstPointers[slot] = dst
			case gltf.PathRotation:
				rot := dstLocal[link.nodeIdx].Rot
				dst := growFloat32(dstPointers[slot], 4)
				dst[0], dst[1], dst[2], dst[3] = rot.X, rot.Y, rot.Z, rot.W
				dstPointers[slot] = dst
			case gltf.PathScale:
				sc := dstLocal[link.nodeIdx].Scale
				dst := growFloat32(dstPointers[slot], 3)
				dst[0], dst[1], dst[2] = sc.X, sc.Y, sc.Z
				dstPointers[slot] = dst
			case gltf.PathWeights:
				if hasWeights && len(dstWeights[link.nodeIdx]) > 0 {
					w := dstWeights[link.nodeIdx]
					dst := growFloat32(dstPointers[slot], len(w))
					copy(dst, w)
					dstPointers[slot] = dst
				}
			}
		}
	}
	if p.hasPointers && len(anim.Pointers) > 0 {
		slots := p.animPointerSlots[animIndex]
		pCursors := p.pointerCursorsFor(animIndex)
		for pi := range anim.Pointers {
			slot := slots[pi]
			if slot < 0 {
				continue
			}
			pch := &anim.Pointers[pi]
			if !samplePointerChannelInto(pch, tSec, &pCursors[pi], &dstPointers[slot]) {
				continue
			}
			link := p.pointerNodeLinks[slot]
			if link.nodeIdx >= 0 && link.nodeIdx < len(dstLocal) {
				var hm *bool
				if hasMatrices {
					hm = &dstHasMatrix[link.nodeIdx]
				}
				var w *[]float32
				if hasWeights {
					w = &dstWeights[link.nodeIdx]
				}
				applyRawValues(link.path, dstPointers[slot], &dstLocal[link.nodeIdx], hm, w)
			}
		}
	}
}

func isAffineMat4(m math3d.Mat4) bool {
	return m[3] == 0 && m[7] == 0 && m[11] == 0 && m[15] == 1
}

func isIdentityMat4(m *math3d.Mat4) bool {
	return m[0] == 1 && m[5] == 1 && m[10] == 1 && m[15] == 1 &&
		m[12] == 0 && m[13] == 0 && m[14] == 0 &&
		m[1] == 0 && m[2] == 0 && m[3] == 0 &&
		m[4] == 0 && m[6] == 0 && m[7] == 0 &&
		m[8] == 0 && m[9] == 0 && m[11] == 0
}

// mulAffineMat4Into computes dst = a * b for two column-major 4x4 affine
// matrices whose bottom row is (0, 0, 0, 1). dst may alias a or b.
func mulAffineMat4Into(dst, a, b *math3d.Mat4) {
	a0, a1, a2 := a[0], a[1], a[2]
	a4, a5, a6 := a[4], a[5], a[6]
	a8, a9, a10 := a[8], a[9], a[10]
	a12, a13, a14 := a[12], a[13], a[14]

	b0, b1, b2 := b[0], b[1], b[2]
	b4, b5, b6 := b[4], b[5], b[6]
	b8, b9, b10 := b[8], b[9], b[10]
	b12, b13, b14 := b[12], b[13], b[14]

	dst[0] = a0*b0 + a4*b1 + a8*b2
	dst[1] = a1*b0 + a5*b1 + a9*b2
	dst[2] = a2*b0 + a6*b1 + a10*b2
	dst[3] = 0

	dst[4] = a0*b4 + a4*b5 + a8*b6
	dst[5] = a1*b4 + a5*b5 + a9*b6
	dst[6] = a2*b4 + a6*b5 + a10*b6
	dst[7] = 0

	dst[8] = a0*b8 + a4*b9 + a8*b10
	dst[9] = a1*b8 + a5*b9 + a9*b10
	dst[10] = a2*b8 + a6*b9 + a10*b10
	dst[11] = 0

	dst[12] = a0*b12 + a4*b13 + a8*b14 + a12
	dst[13] = a1*b12 + a5*b13 + a9*b14 + a13
	dst[14] = a2*b12 + a6*b13 + a10*b14 + a14
	dst[15] = 1
}

// trsToMat4FastInto writes t's column-major 4x4 TRS matrix directly into dst
// without redundant sqrt on already-unit quaternions or unit-scale muls.
func trsToMat4FastInto(dst *math3d.Mat4, t *math3d.Transform) {
	q := t.Rot
	x, y, z, w := q.X, q.Y, q.Z, q.W
	if x == 0 && y == 0 && z == 0 && (w == 1 || w == -1 || w == 0) {
		dst[0], dst[1], dst[2], dst[3] = t.Scale.X, 0, 0, 0
		dst[4], dst[5], dst[6], dst[7] = 0, t.Scale.Y, 0, 0
		dst[8], dst[9], dst[10], dst[11] = 0, 0, t.Scale.Z, 0
		dst[12], dst[13], dst[14], dst[15] = t.Pos.X, t.Pos.Y, t.Pos.Z, 1
		return
	}
	lenSq := x*x + y*y + z*z + w*w
	if lenSq == 0 {
		dst[0], dst[1], dst[2], dst[3] = t.Scale.X, 0, 0, 0
		dst[4], dst[5], dst[6], dst[7] = 0, t.Scale.Y, 0, 0
		dst[8], dst[9], dst[10], dst[11] = 0, 0, t.Scale.Z, 0
		dst[12], dst[13], dst[14], dst[15] = t.Pos.X, t.Pos.Y, t.Pos.Z, 1
		return
	}
	diff := lenSq - 1
	if diff < -1e-5 || diff > 1e-5 {
		inv := float32(1 / math.Sqrt(float64(lenSq)))
		x *= inv
		y *= inv
		z *= inv
		w *= inv
	}
	xx, yy, zz := x*x, y*y, z*z
	xy, xz, yz := x*y, x*z, y*z
	wx, wy, wz := w*x, w*y, w*z

	r00, r10, r20 := 1-2*(yy+zz), 2*(xy+wz), 2*(xz-wy)
	r01, r11, r21 := 2*(xy-wz), 1-2*(xx+zz), 2*(yz+wx)
	r02, r12, r22 := 2*(xz+wy), 2*(yz-wx), 1-2*(xx+yy)

	sx, sy, sz := t.Scale.X, t.Scale.Y, t.Scale.Z
	if sx == 1 && sy == 1 && sz == 1 {
		dst[0], dst[1], dst[2], dst[3] = r00, r10, r20, 0
		dst[4], dst[5], dst[6], dst[7] = r01, r11, r21, 0
		dst[8], dst[9], dst[10], dst[11] = r02, r12, r22, 0
		dst[12], dst[13], dst[14], dst[15] = t.Pos.X, t.Pos.Y, t.Pos.Z, 1
		return
	}
	dst[0], dst[1], dst[2], dst[3] = r00*sx, r10*sx, r20*sx, 0
	dst[4], dst[5], dst[6], dst[7] = r01*sy, r11*sy, r21*sy, 0
	dst[8], dst[9], dst[10], dst[11] = r02*sz, r12*sz, r22*sz, 0
	dst[12], dst[13], dst[14], dst[15] = t.Pos.X, t.Pos.Y, t.Pos.Z, 1
}

// mulAffineTRSInto computes dst = parent * TRS(t) directly without staging an
// intermediate 4x4 matrix, exploiting identity-rotation and unit-scale fast paths.
// dst must not alias parent.
func mulAffineTRSInto(dst, parent *math3d.Mat4, t *math3d.Transform) {
	a0, a1, a2 := parent[0], parent[1], parent[2]
	a4, a5, a6 := parent[4], parent[5], parent[6]
	a8, a9, a10 := parent[8], parent[9], parent[10]
	px, py, pz := t.Pos.X, t.Pos.Y, t.Pos.Z

	q := t.Rot
	x, y, z, w := q.X, q.Y, q.Z, q.W
	if x == 0 && y == 0 && z == 0 && (w == 1 || w == -1 || w == 0) {
		sx, sy, sz := t.Scale.X, t.Scale.Y, t.Scale.Z
		if sx == 1 && sy == 1 && sz == 1 {
			dst[0], dst[1], dst[2], dst[3] = a0, a1, a2, 0
			dst[4], dst[5], dst[6], dst[7] = a4, a5, a6, 0
			dst[8], dst[9], dst[10], dst[11] = a8, a9, a10, 0
		} else {
			dst[0], dst[1], dst[2], dst[3] = a0*sx, a1*sx, a2*sx, 0
			dst[4], dst[5], dst[6], dst[7] = a4*sy, a5*sy, a6*sy, 0
			dst[8], dst[9], dst[10], dst[11] = a8*sz, a9*sz, a10*sz, 0
		}
		dst[12] = a0*px + a4*py + a8*pz + parent[12]
		dst[13] = a1*px + a5*py + a9*pz + parent[13]
		dst[14] = a2*px + a6*py + a10*pz + parent[14]
		dst[15] = 1
		return
	}

	lenSq := x*x + y*y + z*z + w*w
	if lenSq == 0 {
		sx, sy, sz := t.Scale.X, t.Scale.Y, t.Scale.Z
		dst[0], dst[1], dst[2], dst[3] = a0*sx, a1*sx, a2*sx, 0
		dst[4], dst[5], dst[6], dst[7] = a4*sy, a5*sy, a6*sy, 0
		dst[8], dst[9], dst[10], dst[11] = a8*sz, a9*sz, a10*sz, 0
		dst[12] = a0*px + a4*py + a8*pz + parent[12]
		dst[13] = a1*px + a5*py + a9*pz + parent[13]
		dst[14] = a2*px + a6*py + a10*pz + parent[14]
		dst[15] = 1
		return
	}
	diff := lenSq - 1
	if diff < -1e-5 || diff > 1e-5 {
		inv := float32(1 / math.Sqrt(float64(lenSq)))
		x *= inv
		y *= inv
		z *= inv
		w *= inv
	}
	xx, yy, zz := x*x, y*y, z*z
	xy, xz, yz := x*y, x*z, y*z
	wx, wy, wz := w*x, w*y, w*z

	b0, b1, b2 := 1-2*(yy+zz), 2*(xy+wz), 2*(xz-wy)
	b4, b5, b6 := 2*(xy-wz), 1-2*(xx+zz), 2*(yz+wx)
	b8, b9, b10 := 2*(xz+wy), 2*(yz-wx), 1-2*(xx+yy)

	sx, sy, sz := t.Scale.X, t.Scale.Y, t.Scale.Z
	if sx != 1 || sy != 1 || sz != 1 {
		b0 *= sx
		b1 *= sx
		b2 *= sx
		b4 *= sy
		b5 *= sy
		b6 *= sy
		b8 *= sz
		b9 *= sz
		b10 *= sz
	}

	dst[0] = a0*b0 + a4*b1 + a8*b2
	dst[1] = a1*b0 + a5*b1 + a9*b2
	dst[2] = a2*b0 + a6*b1 + a10*b2
	dst[3] = 0

	dst[4] = a0*b4 + a4*b5 + a8*b6
	dst[5] = a1*b4 + a5*b5 + a9*b6
	dst[6] = a2*b4 + a6*b5 + a10*b6
	dst[7] = 0

	dst[8] = a0*b8 + a4*b9 + a8*b10
	dst[9] = a1*b8 + a5*b9 + a9*b10
	dst[10] = a2*b8 + a6*b9 + a10*b10
	dst[11] = 0

	dst[12] = a0*px + a4*py + a8*pz + parent[12]
	dst[13] = a1*px + a5*py + a9*pz + parent[13]
	dst[14] = a2*px + a6*py + a10*pz + parent[14]
	dst[15] = 1
}

// fastNormQuat normalizes q while skipping math.Sqrt when q is already unit length.
func fastNormQuat(q math3d.Quat) math3d.Quat {
	lenSq := q.X*q.X + q.Y*q.Y + q.Z*q.Z + q.W*q.W
	if lenSq == 0 {
		return math3d.QuatIdentity()
	}
	diff := lenSq - 1
	if diff >= -1e-5 && diff <= 1e-5 {
		return q
	}
	inv := float32(1 / math.Sqrt(float64(lenSq)))
	return math3d.Quat{X: q.X * inv, Y: q.Y * inv, Z: q.Z * inv, W: q.W * inv}
}

// trsToMat4Fast converts a Transform whose Rot is typically already unit-length
// into a column-major 4x4 TRS matrix without redundant sqrt or unit-scale muls.
func trsToMat4Fast(t math3d.Transform) math3d.Mat4 {
	var out math3d.Mat4
	trsToMat4FastInto(&out, &t)
	return out
}

// fastSlerp computes shortest-path quaternion Slerp matching math3d.Quat.Slerp
// while avoiding redundant sqrt normalizations on already-unit keyframes, using
// a single Newton-Raphson inverse-sqrt step for near-coincident inputs (error
// < 2.4e-8), and replacing two math.Sin calls with one math.Sincos.
func fastSlerp(a, b math3d.Quat, t float32) math3d.Quat {
	ax, ay, az, aw := a.X, a.Y, a.Z, a.W
	al2 := ax*ax + ay*ay + az*az + aw*aw
	if al2 == 0 {
		ax, ay, az, aw = 0, 0, 0, 1
	} else if d := al2 - 1; d < -1e-5 || d > 1e-5 {
		inv := float32(1 / math.Sqrt(float64(al2)))
		ax, ay, az, aw = ax*inv, ay*inv, az*inv, aw*inv
	}
	if t <= 0 {
		return math3d.Quat{X: ax, Y: ay, Z: az, W: aw}
	}

	cx, cy, cz, cw := b.X, b.Y, b.Z, b.W
	cl2 := cx*cx + cy*cy + cz*cz + cw*cw
	if cl2 == 0 {
		cx, cy, cz, cw = 0, 0, 0, 1
	} else if d := cl2 - 1; d < -1e-5 || d > 1e-5 {
		inv := float32(1 / math.Sqrt(float64(cl2)))
		cx, cy, cz, cw = cx*inv, cy*inv, cz*inv, cw*inv
	}

	dot := ax*cx + ay*cy + az*cz + aw*cw
	if dot < 0 {
		cx, cy, cz, cw = -cx, -cy, -cz, -cw
		dot = -dot
	}
	if t >= 1 {
		return math3d.Quat{X: cx, Y: cy, Z: cz, W: cw}
	}
	if dot > 0.9995 {
		rx := ax + (cx-ax)*t
		ry := ay + (cy-ay)*t
		rz := az + (cz-az)*t
		rw := aw + (cw-aw)*t
		// For unit inputs with dot > 0.9995, lenSq lies in [0.99975, 1.00001],
		// so one Newton step 1.5 - 0.5*lenSq matches 1/sqrt(lenSq) to < 2.4e-8.
		inv := 1.5 - 0.5*(rx*rx+ry*ry+rz*rz+rw*rw)
		return math3d.Quat{X: rx * inv, Y: ry * inv, Z: rz * inv, W: rw * inv}
	}
	if dot > 1 {
		dot = 1
	}
	dot64 := float64(dot)
	theta := math.Acos(dot64)
	invSinTheta := 1.0 / math.Sqrt(1.0-dot64*dot64)
	sinT, cosT := math.Sincos(float64(t) * theta)
	s1 := float32(sinT * invSinTheta)
	s0 := float32(cosT - dot64*sinT*invSinTheta)
	return math3d.Quat{
		X: s0*ax + s1*cx,
		Y: s0*ay + s1*cy,
		Z: s0*az + s1*cz,
		W: s0*aw + s1*cw,
	}
}

func (p *Player) computeWorldMatrices() {
	local := p.local
	world := p.world
	parents := p.parents
	evalOrder := p.evalOrder
	if !p.hasMatrices {
		for _, idx := range evalOrder {
			parent := parents[idx]
			if parent < 0 {
				trsToMat4FastInto(&world[idx], &local[idx])
			} else {
				mulAffineTRSInto(&world[idx], &world[parent], &local[idx])
			}
		}
		return
	}
	localHasMatrix := p.localHasMatrix
	localMatrix := p.localMatrix
	for _, idx := range evalOrder {
		parent := parents[idx]
		if !localHasMatrix[idx] {
			if parent < 0 {
				trsToMat4FastInto(&world[idx], &local[idx])
			} else if isAffineMat4(world[parent]) {
				mulAffineTRSInto(&world[idx], &world[parent], &local[idx])
			} else {
				world[idx] = world[parent].Mul(trsToMat4Fast(local[idx]))
			}
			continue
		}
		localMat := &localMatrix[idx]
		if parent < 0 {
			world[idx] = *localMat
		} else if isAffineMat4(world[parent]) && isAffineMat4(*localMat) {
			mulAffineMat4Into(&world[idx], &world[parent], localMat)
		} else {
			world[idx] = world[parent].Mul(*localMat)
		}
	}
}

func keyValOffset(key, stride int, isCubic bool) int {
	if isCubic {
		return (key*3 + 1) * stride
	}
	return key * stride
}

// findKeyframeIndex returns the largest i in [0, len(times)-2] such that
// times[i] <= tSec < times[i+1], accelerating sequential playback via *cursor.
func findKeyframeIndex(times []float32, tSec float64, cursor *int) int {
	n := len(times)
	last := n - 2
	c := *cursor
	if c < 0 || c > last {
		c = 0
	}
	if float64(times[c]) <= tSec && tSec < float64(times[c+1]) {
		return c
	}
	if c < last && float64(times[c+1]) <= tSec && tSec < float64(times[c+2]) {
		c++
		*cursor = c
		return c
	}
	if c > 0 && float64(times[c-1]) <= tSec && tSec < float64(times[c]) {
		c--
		*cursor = c
		return c
	}
	// Fallback: binary search for smallest k such that times[k] > tSec.
	lo, hi := 0, n
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if float64(times[mid]) <= tSec {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	i := lo - 1
	if i < 0 {
		i = 0
	} else if i > last {
		i = last
	}
	*cursor = i
	return i
}

// applyChannelSample evaluates ch at tSec (in seconds) and writes the result
// directly into the target node's local TRS or morph target weights without
// heap allocations for TRS channels.
func applyChannelSample(
	ch *gltf.AnimationChannel,
	tSec float64,
	cursor *int,
	dstLocal *math3d.Transform,
	dstHasMatrix *bool,
	dstWeights *[]float32,
) {
	n := len(ch.Times)
	stride := ch.Stride
	if n == 0 || stride <= 0 {
		return
	}

	isCubic := ch.Interpolation == gltf.InterpolationCubicSpline
	keyMult := 1
	if isCubic {
		keyMult = 3
	}
	if len(ch.Values) < n*keyMult*stride {
		return
	}

	if math.IsNaN(tSec) || math.IsInf(tSec, 0) || tSec <= float64(ch.Times[0]) || n == 1 {
		off := keyValOffset(0, stride, isCubic)
		applyRawValues(ch.Path, ch.Values[off:off+stride], dstLocal, dstHasMatrix, dstWeights)
		return
	}
	if tSec >= float64(ch.Times[n-1]) {
		off := keyValOffset(n-1, stride, isCubic)
		applyRawValues(ch.Path, ch.Values[off:off+stride], dstLocal, dstHasMatrix, dstWeights)
		return
	}

	// Largest i such that Times[i] <= tSec < Times[i+1].
	i := findKeyframeIndex(ch.Times, tSec, cursor)

	if ch.Interpolation == gltf.InterpolationStep {
		off := keyValOffset(i, stride, isCubic)
		applyRawValues(ch.Path, ch.Values[off:off+stride], dstLocal, dstHasMatrix, dstWeights)
		return
	}

	t0 := float64(ch.Times[i])
	t1 := float64(ch.Times[i+1])
	dt := t1 - t0
	if dt <= 0 {
		off := keyValOffset(i, stride, isCubic)
		applyRawValues(ch.Path, ch.Values[off:off+stride], dstLocal, dstHasMatrix, dstWeights)
		return
	}
	s := float32((tSec - t0) / dt)
	s = math3d.Clamp(s, 0, 1)

	if isCubic {
		dt32 := float32(dt)
		v0Off := (i*3 + 1) * stride
		b0Off := (i*3 + 2) * stride
		a1Off := ((i+1)*3 + 0) * stride
		v1Off := ((i+1)*3 + 1) * stride

		s2 := s * s
		s3 := s2 * s
		h00 := 2*s3 - 3*s2 + 1
		h10 := (s3 - 2*s2 + s) * dt32
		h01 := -2*s3 + 3*s2
		h11 := (s3 - s2) * dt32
		vals := ch.Values

		switch ch.Path {
		case gltf.PathTranslation:
			if stride >= 3 {
				dstLocal.Pos = math3d.Vec3{
					X: h00*vals[v0Off] + h10*vals[b0Off] + h01*vals[v1Off] + h11*vals[a1Off],
					Y: h00*vals[v0Off+1] + h10*vals[b0Off+1] + h01*vals[v1Off+1] + h11*vals[a1Off+1],
					Z: h00*vals[v0Off+2] + h10*vals[b0Off+2] + h01*vals[v1Off+2] + h11*vals[a1Off+2],
				}
				if dstHasMatrix != nil {
					*dstHasMatrix = false
				}
			}
		case gltf.PathScale:
			if stride >= 3 {
				dstLocal.Scale = math3d.Vec3{
					X: h00*vals[v0Off] + h10*vals[b0Off] + h01*vals[v1Off] + h11*vals[a1Off],
					Y: h00*vals[v0Off+1] + h10*vals[b0Off+1] + h01*vals[v1Off+1] + h11*vals[a1Off+1],
					Z: h00*vals[v0Off+2] + h10*vals[b0Off+2] + h01*vals[v1Off+2] + h11*vals[a1Off+2],
				}
				if dstHasMatrix != nil {
					*dstHasMatrix = false
				}
			}
		case gltf.PathRotation:
			if stride >= 4 {
				// glTF 2.0 Appendix C: normalize the Hermite-interpolated quaternion.
				dstLocal.Rot = math3d.Quat{
					X: h00*vals[v0Off] + h10*vals[b0Off] + h01*vals[v1Off] + h11*vals[a1Off],
					Y: h00*vals[v0Off+1] + h10*vals[b0Off+1] + h01*vals[v1Off+1] + h11*vals[a1Off+1],
					Z: h00*vals[v0Off+2] + h10*vals[b0Off+2] + h01*vals[v1Off+2] + h11*vals[a1Off+2],
					W: h00*vals[v0Off+3] + h10*vals[b0Off+3] + h01*vals[v1Off+3] + h11*vals[a1Off+3],
				}.Norm()
				if dstHasMatrix != nil {
					*dstHasMatrix = false
				}
			}
		case gltf.PathWeights:
			if dstWeights != nil {
				dst := growFloat32(*dstWeights, stride)
				for k := range stride {
					dst[k] = h00*vals[v0Off+k] + h10*vals[b0Off+k] + h01*vals[v1Off+k] + h11*vals[a1Off+k]
				}
				*dstWeights = dst
			}
		}
		return
	}

	// LINEAR interpolation.
	off0 := i * stride
	off1 := (i + 1) * stride
	v0 := ch.Values[off0 : off0+stride]
	v1 := ch.Values[off1 : off1+stride]

	switch ch.Path {
	case gltf.PathTranslation:
		if stride >= 3 {
			a := math3d.Vec3{X: v0[0], Y: v0[1], Z: v0[2]}
			b := math3d.Vec3{X: v1[0], Y: v1[1], Z: v1[2]}
			dstLocal.Pos = a.Lerp(b, s)
			if dstHasMatrix != nil {
				*dstHasMatrix = false
			}
		}
	case gltf.PathScale:
		if stride >= 3 {
			a := math3d.Vec3{X: v0[0], Y: v0[1], Z: v0[2]}
			b := math3d.Vec3{X: v1[0], Y: v1[1], Z: v1[2]}
			dstLocal.Scale = a.Lerp(b, s)
			if dstHasMatrix != nil {
				*dstHasMatrix = false
			}
		}
	case gltf.PathRotation:
		if stride >= 4 {
			a := math3d.Quat{X: v0[0], Y: v0[1], Z: v0[2], W: v0[3]}
			b := math3d.Quat{X: v1[0], Y: v1[1], Z: v1[2], W: v1[3]}
			dstLocal.Rot = fastSlerp(a, b, s)
			if dstHasMatrix != nil {
				*dstHasMatrix = false
			}
		}
	case gltf.PathWeights:
		if dstWeights != nil {
			dst := growFloat32(*dstWeights, stride)
			for k := range stride {
				dst[k] = math3d.Lerp(v0[k], v1[k], s)
			}
			*dstWeights = dst
		}
	}
}

func applyRawValues(
	path gltf.TargetPath,
	vals []float32,
	dstLocal *math3d.Transform,
	dstHasMatrix *bool,
	dstWeights *[]float32,
) {
	switch path {
	case gltf.PathTranslation:
		if len(vals) >= 3 {
			dstLocal.Pos = math3d.Vec3{X: vals[0], Y: vals[1], Z: vals[2]}
			if dstHasMatrix != nil {
				*dstHasMatrix = false
			}
		}
	case gltf.PathScale:
		if len(vals) >= 3 {
			dstLocal.Scale = math3d.Vec3{X: vals[0], Y: vals[1], Z: vals[2]}
			if dstHasMatrix != nil {
				*dstHasMatrix = false
			}
		}
	case gltf.PathRotation:
		if len(vals) >= 4 {
			dstLocal.Rot = fastNormQuat(math3d.Quat{X: vals[0], Y: vals[1], Z: vals[2], W: vals[3]})
			if dstHasMatrix != nil {
				*dstHasMatrix = false
			}
		}
	case gltf.PathWeights:
		if dstWeights != nil {
			dst := growFloat32(*dstWeights, len(vals))
			copy(dst, vals)
			*dstWeights = dst
		}
	}
}

// buildNodeOrder validates the glTF node tree and returns each node's parent
// index (-1 for roots) and a parent-before-child topological evaluation order.
func buildNodeOrder(nodes []gltf.Node) (parents []int, evalOrder []int, err error) {
	n := len(nodes)
	if n == 0 {
		return nil, nil, nil
	}

	parents = make([]int, n)
	for i := range parents {
		parents[i] = -1
	}

	for parentIdx := range nodes {
		for _, childIdx := range nodes[parentIdx].Children {
			if childIdx < 0 || childIdx >= n {
				return nil, nil, fmt.Errorf("anim3d: node %d references out-of-range child %d", parentIdx, childIdx)
			}
			if childIdx == parentIdx {
				return nil, nil, fmt.Errorf("anim3d: node %d is a child of itself (cycle)", parentIdx)
			}
			if parents[childIdx] != -1 {
				return nil, nil, fmt.Errorf("anim3d: node %d has multiple parents (%d and %d)", childIdx, parents[childIdx], parentIdx)
			}
			parents[childIdx] = parentIdx
		}
	}

	// 0 = unvisited, 1 = visiting, 2 = visited
	state := make([]uint8, n)
	evalOrder = make([]int, 0, n)

	var visit func(idx int) error
	visit = func(idx int) error {
		switch state[idx] {
		case 1:
			return fmt.Errorf("anim3d: cycle detected involving node %d", idx)
		case 2:
			return fmt.Errorf("anim3d: node %d visited more than once", idx)
		}
		state[idx] = 1
		evalOrder = append(evalOrder, idx)
		for _, childIdx := range nodes[idx].Children {
			if err := visit(childIdx); err != nil {
				return err
			}
		}
		state[idx] = 2
		return nil
	}

	for i := range nodes {
		if parents[i] == -1 {
			if err := visit(i); err != nil {
				return nil, nil, err
			}
		}
	}
	for i, s := range state {
		if s != 2 {
			return nil, nil, fmt.Errorf("anim3d: cycle detected in node hierarchy at node %d", i)
		}
	}

	return parents, evalOrder, nil
}

func animationDuration(anim *gltf.Animation) time.Duration {
	if anim == nil {
		return 0
	}
	maxSec := anim.Duration
	for i := range anim.Channels {
		times := anim.Channels[i].Times
		if len(times) > 0 && times[len(times)-1] > maxSec {
			maxSec = times[len(times)-1]
		}
	}
	for i := range anim.Pointers {
		times := anim.Pointers[i].Times
		if len(times) > 0 && times[len(times)-1] > maxSec {
			maxSec = times[len(times)-1]
		}
	}
	return durationFromSeconds(maxSec)
}

func durationFromSeconds(sec float32) time.Duration {
	f := float64(sec)
	if sec <= 0 || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	ns := f * float64(time.Second)
	if ns >= float64(math.MaxInt64/2) {
		return time.Duration(math.MaxInt64 / 2)
	}
	return time.Duration(math.Round(ns))
}

func scalePlayerDuration(dt time.Duration, speed float32) time.Duration {
	if speed == 0 || dt == 0 {
		return 0
	}
	if speed == 1 {
		return dt
	}
	scaled := float64(dt) * float64(speed)
	const limit = float64(math.MaxInt64 / 2)
	if scaled >= limit {
		return time.Duration(math.MaxInt64 / 2)
	}
	if scaled <= -limit {
		return -time.Duration(math.MaxInt64 / 2)
	}
	return time.Duration(math.Round(scaled))
}

func advancePlayerTimeMode(curr, phase, delta, dur time.Duration, mode LoopMode) (nextTime, nextPhase time.Duration, finished bool) {
	if dur <= 0 {
		if mode != LoopOnce {
			return 0, 0, false
		}
		return 0, 0, delta != 0
	}
	switch mode {
	case LoopRepeat:
		t := modDuration(curr+delta, dur)
		return t, t, false
	case LoopPingPong:
		p := wrapPingPongPhase(phase+delta, dur)
		return pingPongDuration(p, dur), p, false
	default:
		next := curr + delta
		if delta > 0 && next >= dur {
			return dur, dur, true
		}
		if delta < 0 && next <= 0 {
			return 0, 0, true
		}
		if next < 0 {
			return 0, 0, false
		}
		if next > dur {
			return dur, dur, false
		}
		return next, next, false
	}
}

func copyWeightSlices(dst, src [][]float32) {
	for i := range dst {
		if len(src[i]) == 0 {
			dst[i] = dst[i][:0]
			continue
		}
		buf := growFloat32(dst[i], len(src[i]))
		copy(buf, src[i])
		dst[i] = buf
	}
}

func growFloat32(buf []float32, n int) []float32 {
	if cap(buf) >= n {
		return buf[:n]
	}
	return make([]float32, n)
}
