package scenemodel

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// GLTFAnimation drives one 3D model object's built-in "gltfAnimation" component
// at build time (at Config.StartTime) and in play mode.
type GLTFAnimation struct {
	// Object is the ID of the scene object that declared the gltfAnimation component.
	Object string
	// Node is the scene object's 3D node.
	Node *scene3d.Node
	// Model is the built glTF model driven by this animation.
	Model *Model
	// Config holds the resolved gltfAnimation component fields.
	Config sceneformat.GLTFAnimationConfig

	clips   []gltfAnimClipState
	playing bool
}

type gltfAnimNodeTarget struct {
	nodeIdx int
	hasT    bool
	hasR    bool
	hasS    bool
}

type gltfAnimMorphTarget struct {
	nodeIdx int
	// level is the coarser LOD level of drawables that nodeIdx is, 0 for the drawables themselves.
	level     int
	drawables []*Drawable
}

type gltfAnimClipState struct {
	name           string
	animIndex      int
	player         *anim3d.Player
	touchedNodes   []gltfAnimNodeTarget
	morphTargets   []gltfAnimMorphTarget
	pointerNames   []string
	pointerSamples []gltf.PointerSample
}

// Playing reports whether playback is currently advancing on Step / Built.StepAnimations.
func (a *GLTFAnimation) Playing() bool {
	return a != nil && a.playing
}

// Play starts or resumes playback of every clip in a.
func (a *GLTFAnimation) Play() {
	if a == nil || len(a.clips) == 0 {
		return
	}
	a.playing = true
	for i := range a.clips {
		_ = a.clips[i].player.Play(a.clips[i].animIndex)
	}
	a.apply()
}

// Pause halts playback of every clip in a while keeping the current pose intact.
func (a *GLTFAnimation) Pause() {
	if a == nil {
		return
	}
	a.playing = false
	for i := range a.clips {
		a.clips[i].player.Pause()
	}
}

// Seek seeks every clip in a to clip time t (wrapping when Config.Loop is true or
// clamping to [0, Duration] when false) and applies the resulting pose to the model's
// nodes, morph weights, and animation pointers.
func (a *GLTFAnimation) Seek(t time.Duration) {
	if a == nil || len(a.clips) == 0 {
		return
	}
	for i := range a.clips {
		a.clips[i].player.Seek(t)
	}
	a.apply()
}

// Step advances every playing clip in a by dt and applies the resulting pose.
// When paused or given dt <= 0, Step is a no-op.
func (a *GLTFAnimation) Step(dt time.Duration) {
	if a == nil || !a.playing || dt <= 0 || len(a.clips) == 0 {
		return
	}
	anyPlaying := false
	for i := range a.clips {
		a.clips[i].player.Step(dt)
		if a.clips[i].player.Playing() {
			anyPlaying = true
		}
	}
	a.apply()
	a.playing = anyPlaying
}

func (a *GLTFAnimation) seekFromSceneTime(t time.Duration) {
	if a == nil || len(a.clips) == 0 {
		return
	}
	for i := range a.clips {
		start := gltfAnimClipStartTime(a.Config, a.clips[i].player.Duration())
		clipTime := start
		if a.Config.AutoPlay {
			clipTime = addScaledDuration(start, t, a.Config.Speed)
		}
		a.clips[i].player.Seek(clipTime)
	}
	a.apply()
}

func (a *GLTFAnimation) apply() {
	if a == nil || a.Model == nil {
		return
	}
	for i := range a.clips {
		cl := &a.clips[i]
		for _, tgt := range cl.touchedNodes {
			if tgt.nodeIdx < 0 || tgt.nodeIdx >= len(a.Model.Nodes) {
				continue
			}
			node := a.Model.Nodes[tgt.nodeIdx]
			if node == nil {
				continue
			}
			src := cl.player.LocalTransform(tgt.nodeIdx)
			tr := node.Local
			if tgt.hasT {
				tr.Pos = src.Pos
			}
			if tgt.hasR {
				tr.Rot = src.Rot
			}
			if tgt.hasS {
				tr.Scale = src.Scale
			}
			node.SetLocal(tr)
		}
		cl.applyMorphs(false)
		if len(cl.pointerNames) > 0 {
			samples := cl.pointerSamples[:0]
			for _, ptr := range cl.pointerNames {
				if vals, ok := cl.player.PointerValue(ptr); ok && len(vals) > 0 {
					samples = append(samples, gltf.PointerSample{Pointer: ptr, Values: vals})
				}
			}
			cl.pointerSamples = samples
			if len(samples) > 0 {
				a.Model.ApplyPointers(samples)
			}
		}
	}
	// A drawable's weights drive its levels too, so the levels take theirs after every clip has set the drawables'.
	for i := range a.clips {
		a.clips[i].applyMorphs(true)
	}
}

// applyMorphs sets the sampled morph weights of the clip's drawables, or with levels those of their coarser LOD levels.
func (cl *gltfAnimClipState) applyMorphs(levels bool) {
	for _, mt := range cl.morphTargets {
		if levels != (mt.level > 0) {
			continue
		}
		weights := cl.player.MorphWeights(mt.nodeIdx)
		if len(weights) == 0 {
			continue
		}
		for _, d := range mt.drawables {
			_ = d.setMorphWeightsAt(mt.level, weights)
		}
	}
}

// GLTFAnimation returns the built glTF animation attached to objectID, or nil when none exists.
func (b *Built) GLTFAnimation(objectID string) *GLTFAnimation {
	if b == nil {
		return nil
	}
	for _, a := range b.GLTFAnimations {
		if a != nil && a.Object == objectID {
			return a
		}
	}
	return nil
}

// StepAnimations advances every playing glTF default animation in b by dt and
// updates skinned node bounds when any animation stepped.
func (b *Built) StepAnimations(dt time.Duration) {
	if b == nil || dt <= 0 || len(b.GLTFAnimations) == 0 {
		return
	}
	stepped := false
	for _, a := range b.GLTFAnimations {
		if a == nil || !a.playing || len(a.clips) == 0 {
			continue
		}
		a.Step(dt)
		stepped = true
	}
	if stepped {
		b.UpdateSkinBounds()
	}
}

func (b *Built) seekGLTFAnimations(t time.Duration) {
	if b == nil || len(b.GLTFAnimations) == 0 {
		return
	}
	applied := false
	for _, a := range b.GLTFAnimations {
		if a == nil || len(a.clips) == 0 {
			continue
		}
		a.seekFromSceneTime(t)
		applied = true
	}
	if applied {
		b.UpdateSkinBounds()
	}
}

func (b *builder) buildGLTFAnimation(o *sceneformat.ObjectDoc, n *scene3d.Node) error {
	cfg, has, err := sceneformat.ResolveGLTFAnimationComponent(o)
	if err != nil {
		return &objectFieldError{
			field: "components",
			path:  []string{sceneformat.GLTFAnimationComponentName},
			err:   err,
		}
	}
	if !has {
		return nil
	}
	if len(cfg.Clips) == 0 {
		return &objectFieldError{
			field: "components",
			path:  []string{sceneformat.GLTFAnimationComponentName, "clip"},
			err:   errors.New("gltfAnimation requires at least one clip name"),
		}
	}
	model := b.built.Models[o.ID]
	if model == nil || model.Doc == nil {
		return &objectFieldError{
			field: "components",
			path:  []string{sceneformat.GLTFAnimationComponentName},
			err:   errors.New("gltfAnimation requires a glTF model on this object"),
		}
	}

	modelNodeIdx := -1
	if o.ModelNode != "" {
		modelNodeIdx = FindNode(model.Doc, o.ModelNode)
	}

	clips := make([]gltfAnimClipState, 0, len(cfg.Clips))
	for _, clipName := range cfg.Clips {
		animIdx := findGLTFAnimationIndex(model.Doc, clipName)
		if animIdx < 0 {
			return &objectFieldError{
				field: "components",
				path:  []string{sceneformat.GLTFAnimationComponentName, "clip"},
				err:   fmt.Errorf("gltfAnimation clip %q not found on model %q (%s): %w", clipName, o.Model, formatAvailableGLTFAnimations(model.Doc), anim3d.ErrAnimationNotFound),
			}
		}
		player, err := anim3d.NewPlayer(model.Doc)
		if err != nil {
			return &objectFieldError{
				field: "components",
				path:  []string{sceneformat.GLTFAnimationComponentName, "clip"},
				err:   fmt.Errorf("gltfAnimation clip %q: %w", clipName, err),
			}
		}
		player.SetLoop(cfg.Loop)
		player.SetSpeed(float32(cfg.Speed))
		if err := player.Play(animIdx); err != nil {
			return &objectFieldError{
				field: "components",
				path:  []string{sceneformat.GLTFAnimationComponentName, "clip"},
				err:   fmt.Errorf("gltfAnimation clip %q: %w", clipName, err),
			}
		}
		player.Seek(gltfAnimClipStartTime(cfg, player.Duration()))
		if !cfg.AutoPlay {
			player.Pause()
		}

		cl := buildGLTFAnimClipState(clipName, animIdx, player, model, n, modelNodeIdx)
		clips = append(clips, cl)
	}

	ga := &GLTFAnimation{
		Object:  o.ID,
		Node:    n,
		Model:   model,
		Config:  cfg,
		clips:   clips,
		playing: cfg.AutoPlay && len(clips) > 0,
	}
	ga.apply()
	b.built.GLTFAnimations = append(b.built.GLTFAnimations, ga)
	return nil
}

func buildGLTFAnimClipState(
	name string,
	animIdx int,
	player *anim3d.Player,
	model *Model,
	objNode *scene3d.Node,
	modelNodeIdx int,
) gltfAnimClipState {
	anim := &model.Doc.Animations[animIdx]
	nodeTargets := make(map[int]*gltfAnimNodeTarget)
	morphByNode := make(map[int][]*Drawable)
	morphLevels := make(map[int]int)
	seenMorphDrawable := make(map[int]map[*Drawable]bool)

	markNode := func(ni int, path gltf.TargetPath) {
		if ni < 0 || ni >= len(model.Nodes) || model.Nodes[ni] == nil {
			return
		}
		tgt := nodeTargets[ni]
		if tgt == nil {
			tgt = &gltfAnimNodeTarget{nodeIdx: ni}
			nodeTargets[ni] = tgt
		}
		switch path {
		case gltf.PathTranslation:
			tgt.hasT = true
		case gltf.PathRotation:
			tgt.hasR = true
		case gltf.PathScale:
			tgt.hasS = true
		}
	}

	bindMorph := func(ni int) {
		if ni < 0 || ni >= len(model.Doc.Nodes) {
			return
		}
		var targetNode *scene3d.Node
		if ni < len(model.Nodes) {
			targetNode = model.Nodes[ni]
		}
		if targetNode == nil && ni == modelNodeIdx {
			targetNode = objNode
		}
		if targetNode == nil {
			return
		}
		for _, d := range model.drawables {
			if d.Node != targetNode {
				level := d.lodLevelAt(targetNode)
				if level == 0 {
					continue
				}
				morphLevels[ni] = level
			}
			seen := seenMorphDrawable[ni]
			if seen == nil {
				seen = make(map[*Drawable]bool)
				seenMorphDrawable[ni] = seen
			}
			if !seen[d] {
				seen[d] = true
				morphByNode[ni] = append(morphByNode[ni], d)
			}
		}
	}

	for _, ch := range anim.Channels {
		switch ch.Path {
		case gltf.PathWeights:
			bindMorph(ch.TargetNode)
		case gltf.PathTranslation, gltf.PathRotation, gltf.PathScale:
			markNode(ch.TargetNode, ch.Path)
		}
	}

	var pointerNames []string
	if len(anim.Pointers) > 0 {
		seenPtr := make(map[string]bool, len(anim.Pointers))
		for _, pch := range anim.Pointers {
			if pch.Pointer == "" || pch.Stride <= 0 || len(pch.Times) == 0 || seenPtr[pch.Pointer] {
				continue
			}
			seenPtr[pch.Pointer] = true
			if ni, prop, ok := parseGLTFNodePointerPath(pch.Pointer); ok {
				switch prop {
				case "weights":
					bindMorph(ni)
					continue
				case "translation":
					markNode(ni, gltf.PathTranslation)
					continue
				case "rotation":
					markNode(ni, gltf.PathRotation)
					continue
				case "scale":
					markNode(ni, gltf.PathScale)
					continue
				}
			}
			pointerNames = append(pointerNames, pch.Pointer)
		}
		slices.Sort(pointerNames)
	}

	touchedNodes := make([]gltfAnimNodeTarget, 0, len(nodeTargets))
	for _, tgt := range nodeTargets {
		touchedNodes = append(touchedNodes, *tgt)
	}
	slices.SortFunc(touchedNodes, func(a, b gltfAnimNodeTarget) int {
		return cmp.Compare(a.nodeIdx, b.nodeIdx)
	})

	morphTargets := make([]gltfAnimMorphTarget, 0, len(morphByNode))
	for ni, drawables := range morphByNode {
		morphTargets = append(morphTargets, gltfAnimMorphTarget{
			nodeIdx:   ni,
			level:     morphLevels[ni],
			drawables: drawables,
		})
	}
	slices.SortFunc(morphTargets, func(a, b gltfAnimMorphTarget) int {
		return cmp.Compare(a.nodeIdx, b.nodeIdx)
	})

	return gltfAnimClipState{
		name:           name,
		animIndex:      animIdx,
		player:         player,
		touchedNodes:   touchedNodes,
		morphTargets:   morphTargets,
		pointerNames:   pointerNames,
		pointerSamples: make([]gltf.PointerSample, 0, len(pointerNames)),
	}
}

func gltfAnimClipStartTime(cfg sceneformat.GLTFAnimationConfig, dur time.Duration) time.Duration {
	if !cfg.HasStartTime && !cfg.Loop && cfg.Speed < 0 {
		return dur
	}
	return gltfAnimDurationFromSeconds(cfg.StartTime)
}

func findGLTFAnimationIndex(doc *gltf.Document, name string) int {
	if doc == nil {
		return -1
	}
	for i := range doc.Animations {
		if doc.Animations[i].Name == name {
			return i
		}
	}
	return -1
}

func formatAvailableGLTFAnimations(doc *gltf.Document) string {
	if doc == nil {
		return "model has no named animations"
	}
	var available []string
	seen := make(map[string]bool)
	for i := range doc.Animations {
		name := doc.Animations[i].Name
		if name != "" && !seen[name] {
			seen[name] = true
			available = append(available, fmt.Sprintf("%q", name))
		}
	}
	if len(available) == 0 {
		return "model has no named animations"
	}
	return "available: " + strings.Join(available, ", ")
}

func parseGLTFNodePointerPath(ptr string) (nodeIdx int, prop string, ok bool) {
	if !strings.HasPrefix(ptr, "/nodes/") {
		return -1, "", false
	}
	rest := strings.TrimPrefix(ptr, "/nodes/")
	idxStr, prop, found := strings.Cut(rest, "/")
	if !found || strings.Contains(prop, "/") || idxStr == "" {
		return -1, "", false
	}
	n := 0
	for i := range len(idxStr) {
		c := idxStr[i]
		if c < '0' || c > '9' {
			return -1, "", false
		}
		if i == 0 && c == '0' && len(idxStr) > 1 {
			return -1, "", false
		}
		n = n*10 + int(c-'0')
	}
	return n, prop, true
}

func gltfAnimDurationFromSeconds(sec float64) time.Duration {
	if sec <= 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		return 0
	}
	ns := sec * float64(time.Second)
	if ns >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return time.Duration(math.Round(ns))
}

func addScaledDuration(base, dt time.Duration, speed float64) time.Duration {
	if speed == 0 || dt == 0 || math.IsNaN(speed) || math.IsInf(speed, 0) {
		return base
	}
	scaled := float64(dt) * speed
	var delta time.Duration
	switch {
	case scaled >= float64(math.MaxInt64):
		delta = math.MaxInt64
	case scaled <= float64(math.MinInt64):
		delta = math.MinInt64
	default:
		delta = time.Duration(math.Round(scaled))
	}
	if delta > 0 && base > math.MaxInt64-delta {
		return math.MaxInt64
	}
	if delta < 0 && base < math.MinInt64-delta {
		return math.MinInt64
	}
	return base + delta
}
