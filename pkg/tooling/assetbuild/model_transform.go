package assetbuild

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// pruneSkippedNodes removes every node whose name is listed in skipNodes along
// with its descendants, and remaps every node-index reference across scenes,
// parent children, skins, MSFT_lod, VRMC_springBone, and animations. It returns
// oldToNew (mapping each original node index to its new index or -1 if removed)
// and origAnimIndices (mapping each surviving animation entry in doc["animations"]
// back to its index in parsedDoc.Animations). When no node matches skipNodes,
// oldToNew is nil and doc is left untouched.
func pruneSkippedNodes(doc map[string]any, skipNodes []string) (oldToNew []int, origAnimIndices []int, err error) {
	rawNodes := objects(doc["nodes"])
	if len(rawNodes) == 0 || len(skipNodes) == 0 {
		return nil, nil, nil
	}
	skipSet := make(map[string]bool, len(skipNodes))
	for _, name := range skipNodes {
		skipSet[name] = true
	}

	removed := make([]bool, len(rawNodes))
	var queue []int
	for i, n := range rawNodes {
		if name, ok := n["name"].(string); ok && skipSet[name] {
			removed[i] = true
			queue = append(queue, i)
		}
	}
	if len(queue) == 0 {
		return nil, nil, nil
	}

	// Transitively mark every descendant of a skipped node as removed.
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		children, _ := rawNodes[cur]["children"].([]any)
		for _, c := range children {
			idx, err := anyInt(c)
			if err != nil || idx < 0 || idx >= len(rawNodes) {
				continue
			}
			if !removed[idx] {
				removed[idx] = true
				queue = append(queue, idx)
			}
		}
	}

	oldToNew = make([]int, len(rawNodes))
	keptCount := 0
	for i := range rawNodes {
		if removed[i] {
			oldToNew[i] = -1
		} else {
			oldToNew[i] = keptCount
			keptCount++
		}
	}

	// Track skins still referenced by at least one kept node.
	rawSkins := objects(doc["skins"])
	usedSkins := make(map[int]bool, len(rawSkins))
	for i, n := range rawNodes {
		if removed[i] {
			continue
		}
		if _, has := n["skin"]; has {
			si, err := intField(n, "skin", -1)
			if err != nil {
				return nil, nil, fmt.Errorf("nodes[%d]: %w", i, err)
			}
			if si >= 0 && si < len(rawSkins) {
				usedSkins[si] = true
			}
		}
	}

	skinOldToNew := make([]int, len(rawSkins))
	for i := range skinOldToNew {
		skinOldToNew[i] = -1
	}
	var newSkins []any
	for si, skin := range rawSkins {
		if !usedSkins[si] {
			continue
		}
		rawJoints, _ := skin["joints"].([]any)
		remappedJoints := make([]any, len(rawJoints))
		for ji, jv := range rawJoints {
			jIdx, err := anyInt(jv)
			if err != nil || jIdx < 0 || jIdx >= len(oldToNew) {
				return nil, nil, fmt.Errorf("skins[%d].joints[%d]: invalid node index %v", si, ji, jv)
			}
			newIdx := oldToNew[jIdx]
			if newIdx < 0 {
				nodeName, _ := rawNodes[jIdx]["name"].(string)
				return nil, nil, fmt.Errorf("skipNodes: cannot skip node %q (index %d): referenced as a joint by skin %d", nodeName, jIdx, si)
			}
			remappedJoints[ji] = json.Number(strconv.Itoa(newIdx))
		}
		skin["joints"] = remappedJoints
		if _, hasSkel := skin["skeleton"]; hasSkel {
			skelIdx, err := intField(skin, "skeleton", -1)
			if err == nil && skelIdx >= 0 && skelIdx < len(oldToNew) && oldToNew[skelIdx] >= 0 {
				skin["skeleton"] = json.Number(strconv.Itoa(oldToNew[skelIdx]))
			} else {
				delete(skin, "skeleton")
			}
		}
		skinOldToNew[si] = len(newSkins)
		newSkins = append(newSkins, skin)
	}
	if len(newSkins) > 0 {
		doc["skins"] = newSkins
	} else {
		delete(doc, "skins")
	}

	// Rebuild nodes array with remapped children, skins, and MSFT_lod extensions.
	newNodes := make([]any, 0, keptCount)
	for i, node := range rawNodes {
		if removed[i] {
			continue
		}
		if rawChildren, ok := node["children"].([]any); ok {
			var remapped []any
			for _, c := range rawChildren {
				idx, err := anyInt(c)
				if err == nil && idx >= 0 && idx < len(oldToNew) && oldToNew[idx] >= 0 {
					remapped = append(remapped, json.Number(strconv.Itoa(oldToNew[idx])))
				}
			}
			if len(remapped) > 0 {
				node["children"] = remapped
			} else {
				delete(node, "children")
			}
		}
		if _, hasSkin := node["skin"]; hasSkin {
			si, err := intField(node, "skin", -1)
			if err == nil && si >= 0 && si < len(skinOldToNew) && skinOldToNew[si] >= 0 {
				node["skin"] = json.Number(strconv.Itoa(skinOldToNew[si]))
			} else {
				delete(node, "skin")
			}
		}
		remapNodeLODExtension(node, oldToNew)
		newNodes = append(newNodes, node)
	}
	if len(newNodes) > 0 {
		doc["nodes"] = newNodes
	} else {
		delete(doc, "nodes")
	}

	// Remap scenes[*].nodes.
	for _, scene := range objects(doc["scenes"]) {
		rawRoots, ok := scene["nodes"].([]any)
		if !ok {
			continue
		}
		var remapped []any
		for _, r := range rawRoots {
			idx, err := anyInt(r)
			if err == nil && idx >= 0 && idx < len(oldToNew) && oldToNew[idx] >= 0 {
				remapped = append(remapped, json.Number(strconv.Itoa(oldToNew[idx])))
			}
		}
		if len(remapped) > 0 {
			scene["nodes"] = remapped
		} else {
			delete(scene, "nodes")
		}
	}

	// Remap root VRMC_springBone node references if present.
	if err := remapSpringBoneExtension(doc, oldToNew); err != nil {
		return nil, nil, err
	}

	// Remap animations[*].channels and drop channels targeting skipped nodes.
	rawAnims := objects(doc["animations"])
	if len(rawAnims) > 0 {
		var newAnims []any
		for ai, anim := range rawAnims {
			if remapRawAnimation(anim, oldToNew) {
				newAnims = append(newAnims, anim)
				origAnimIndices = append(origAnimIndices, ai)
			}
		}
		if len(newAnims) > 0 {
			doc["animations"] = newAnims
		} else {
			delete(doc, "animations")
		}
	}

	return oldToNew, origAnimIndices, nil
}

func remapNodeLODExtension(node map[string]any, oldToNew []int) {
	exts, _ := node["extensions"].(map[string]any)
	if exts == nil {
		return
	}
	lod, _ := exts[gltf.ExtMSFTLOD].(map[string]any)
	if lod == nil {
		return
	}
	rawIDs, _ := lod["ids"].([]any)
	var remapped []any
	var keptIdx []int
	for k, v := range rawIDs {
		idx, err := anyInt(v)
		if err == nil && idx >= 0 && idx < len(oldToNew) && oldToNew[idx] >= 0 {
			remapped = append(remapped, json.Number(strconv.Itoa(oldToNew[idx])))
			keptIdx = append(keptIdx, k)
		}
	}
	if len(remapped) > 0 {
		lod["ids"] = remapped
		if extras, ok := node["extras"].(map[string]any); ok {
			if rawCov, ok := extras["MSFT_screencoverage"].([]any); ok && len(rawCov) > 0 {
				newCov := make([]any, 0, 1+len(keptIdx))
				newCov = append(newCov, rawCov[0])
				for _, k := range keptIdx {
					if k+1 < len(rawCov) {
						newCov = append(newCov, rawCov[k+1])
					}
				}
				extras["MSFT_screencoverage"] = newCov
			}
		}
		return
	}
	delete(exts, gltf.ExtMSFTLOD)
	if len(exts) == 0 {
		delete(node, "extensions")
	}
	if extras, ok := node["extras"].(map[string]any); ok {
		delete(extras, "MSFT_screencoverage")
		if len(extras) == 0 {
			delete(node, "extras")
		}
	}
}

func remapSpringBoneExtension(doc map[string]any, oldToNew []int) error {
	exts, _ := doc["extensions"].(map[string]any)
	if exts == nil {
		return nil
	}
	sb, _ := exts[gltf.ExtVRMCSpringBone].(map[string]any)
	if sb == nil {
		return nil
	}
	rawColliders := objects(sb["colliders"])
	colliderRemap := make([]int, len(rawColliders))
	for i := range colliderRemap {
		colliderRemap[i] = -1
	}
	var newColliders []any
	for ci, col := range rawColliders {
		idx, err := intField(col, "node", -1)
		if err != nil || idx < 0 || idx >= len(oldToNew) || oldToNew[idx] < 0 {
			continue
		}
		col["node"] = json.Number(strconv.Itoa(oldToNew[idx]))
		colliderRemap[ci] = len(newColliders)
		newColliders = append(newColliders, col)
	}
	if len(newColliders) > 0 {
		sb["colliders"] = newColliders
	} else {
		delete(sb, "colliders")
	}

	rawGroups := objects(sb["colliderGroups"])
	groupRemap := make([]int, len(rawGroups))
	for i := range groupRemap {
		groupRemap[i] = -1
	}
	var newGroups []any
	for gi, grp := range rawGroups {
		rawList, _ := grp["colliders"].([]any)
		var remapped []any
		for _, v := range rawList {
			ci, err := anyInt(v)
			if err == nil && ci >= 0 && ci < len(colliderRemap) && colliderRemap[ci] >= 0 {
				remapped = append(remapped, json.Number(strconv.Itoa(colliderRemap[ci])))
			}
		}
		if len(remapped) > 0 {
			grp["colliders"] = remapped
			groupRemap[gi] = len(newGroups)
			newGroups = append(newGroups, grp)
		}
	}
	if len(newGroups) > 0 {
		sb["colliderGroups"] = newGroups
	} else {
		delete(sb, "colliderGroups")
	}

	rawSprings := objects(sb["springs"])
	var newSprings []any
	for _, sp := range rawSprings {
		rawJoints := objects(sp["joints"])
		var keptJoints []any
		for _, j := range rawJoints {
			idx, err := intField(j, "node", -1)
			if err == nil && idx >= 0 && idx < len(oldToNew) && oldToNew[idx] >= 0 {
				j["node"] = json.Number(strconv.Itoa(oldToNew[idx]))
				keptJoints = append(keptJoints, j)
			}
		}
		if len(keptJoints) == 0 {
			continue
		}
		sp["joints"] = keptJoints
		if _, hasCenter := sp["center"]; hasCenter {
			cIdx, err := intField(sp, "center", -1)
			if err == nil && cIdx >= 0 && cIdx < len(oldToNew) && oldToNew[cIdx] >= 0 {
				sp["center"] = json.Number(strconv.Itoa(oldToNew[cIdx]))
			} else {
				delete(sp, "center")
			}
		}
		if rawCGs, ok := sp["colliderGroups"].([]any); ok {
			var remapped []any
			for _, v := range rawCGs {
				gi, err := anyInt(v)
				if err == nil && gi >= 0 && gi < len(groupRemap) && groupRemap[gi] >= 0 {
					remapped = append(remapped, json.Number(strconv.Itoa(groupRemap[gi])))
				}
			}
			if len(remapped) > 0 {
				sp["colliderGroups"] = remapped
			} else {
				delete(sp, "colliderGroups")
			}
		}
		newSprings = append(newSprings, sp)
	}
	if len(newSprings) > 0 {
		sb["springs"] = newSprings
	} else {
		delete(sb, "springs")
	}
	return nil
}

// remapRawAnimation updates node references in anim's channels, removes
// channels targeting skipped nodes, compacts samplers, and reports whether any
// channel remains.
func remapRawAnimation(anim map[string]any, oldToNew []int) bool {
	rawChannels := objects(anim["channels"])
	rawSamplers := objects(anim["samplers"])
	if len(rawChannels) == 0 {
		return false
	}
	samplerRemap := make([]int, len(rawSamplers))
	for i := range samplerRemap {
		samplerRemap[i] = -1
	}
	var newChannels []any
	var newSamplers []any
	for _, ch := range rawChannels {
		target, _ := ch["target"].(map[string]any)
		if target == nil {
			continue
		}
		if _, hasNode := target["node"]; hasNode {
			idx, err := intField(target, "node", -1)
			if err != nil || idx < 0 || idx >= len(oldToNew) || oldToNew[idx] < 0 {
				continue
			}
			target["node"] = json.Number(strconv.Itoa(oldToNew[idx]))
		} else if p, _ := target["path"].(string); p == "pointer" {
			exts, _ := target["extensions"].(map[string]any)
			ptrExt, _ := exts[gltf.ExtAnimationPointer].(map[string]any)
			if ptrStr, ok := ptrExt["pointer"].(string); ok {
				remapped, keep := remapNodePointer(ptrStr, oldToNew)
				if !keep {
					continue
				}
				ptrExt["pointer"] = remapped
			}
		}
		si, err := intField(ch, "sampler", -1)
		if err != nil || si < 0 || si >= len(rawSamplers) {
			continue
		}
		if samplerRemap[si] < 0 {
			samplerRemap[si] = len(newSamplers)
			newSamplers = append(newSamplers, rawSamplers[si])
		}
		ch["sampler"] = json.Number(strconv.Itoa(samplerRemap[si]))
		newChannels = append(newChannels, ch)
	}
	if len(newChannels) == 0 {
		return false
	}
	anim["channels"] = newChannels
	anim["samplers"] = newSamplers
	return true
}

// remapNodePointer remaps a KHR_animation_pointer JSON pointer targeting
// "/nodes/<idx>/..." through oldToNew. Non-node pointers pass through
// unchanged; pointers targeting a removed node return ("", false).
func remapNodePointer(pointer string, oldToNew []int) (string, bool) {
	if oldToNew == nil {
		return pointer, true
	}
	rest, ok := strings.CutPrefix(pointer, "/nodes/")
	if !ok {
		return pointer, true
	}
	idxStr, suffix, hasSuffix := strings.Cut(rest, "/")
	if !hasSuffix || idxStr == "" {
		return pointer, true
	}
	idx, err := strconv.Atoi(idxStr)
	if err != nil || idx < 0 || idx >= len(oldToNew) || strconv.Itoa(idx) != idxStr {
		return pointer, true
	}
	newIdx := oldToNew[idx]
	if newIdx < 0 {
		return "", false
	}
	return "/nodes/" + strconv.Itoa(newIdx) + "/" + suffix, true
}

func anyInt(v any) (int, error) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, fmt.Errorf("%v is not a number", v)
	}
	i, err := n.Int64()
	if err != nil || i < 0 || i > 1<<40 {
		return 0, fmt.Errorf("%s is not a non-negative integer", n)
	}
	return int(i), nil
}

// processModelAnimations applies Model.Clips (renaming, loop extras, frame
// slicing) and Model.FPS (keyframe resampling) to doc's animations, appending
// any newly sampled float32 time/value accessors into bin, doc["bufferViews"],
// and doc["accessors"].
func processModelAnimations(
	doc map[string]any,
	parsedDoc *gltf.Document,
	bin []byte,
	nodeRemap []int,
	origAnimIndices []int,
	clips []importsettings.ModelClip,
	fps float32,
) ([]byte, error) {
	if len(clips) == 0 && fps <= 0 {
		return bin, nil
	}
	for _, c := range clips {
		if len(c.Slices) > 0 && fps <= 0 {
			return nil, fmt.Errorf("clips: animation %q defines slices, which require model.fps > 0", c.From)
		}
	}

	// Build lookup from source animation name to ModelClip and validate that every
	// named source animation exists in the input model.
	origNames := make(map[string]bool, len(parsedDoc.Animations))
	for _, a := range parsedDoc.Animations {
		if a.Name != "" {
			origNames[a.Name] = true
		}
	}
	clipByFrom := make(map[string]importsettings.ModelClip, len(clips))
	for _, c := range clips {
		if !origNames[c.From] {
			return nil, fmt.Errorf("clips: animation %q not found in model", c.From)
		}
		clipByFrom[c.From] = c
	}

	rawAnims := objects(doc["animations"])
	if len(rawAnims) == 0 {
		return bin, nil
	}
	if origAnimIndices == nil {
		origAnimIndices = make([]int, len(rawAnims))
		for i := range rawAnims {
			origAnimIndices[i] = i
		}
	}

	writer := &animBufferWriter{
		bin:       bin,
		views:     objects(doc["bufferViews"]),
		accessors: objects(doc["accessors"]),
	}

	var outAnims []any
	for i, rawAnim := range rawAnims {
		origIdx := origAnimIndices[i]
		parsedAnim := &parsedDoc.Animations[origIdx]
		srcName := parsedAnim.Name
		clip, hasClip := clipByFrom[srcName]

		if hasClip && len(clip.Slices) > 0 {
			for _, sl := range clip.Slices {
				tStart := float64(sl.Start) / float64(fps)
				if sl.Start > 0 && tStart > float64(parsedAnim.Duration)+1e-4 {
					return nil, fmt.Errorf("clips: slice %q start frame %d (%.3fs) exceeds animation %q duration (%.3fs)", sl.Name, sl.Start, tStart, srcName, parsedAnim.Duration)
				}
				nFrames := sl.End - sl.Start + 1
				srcTimes := make([]float32, 0, nFrames)
				outTimes := make([]float32, 0, nFrames)
				for k := range nFrames {
					outT := float32(float64(k) / float64(fps))
					if len(outTimes) > 0 && outT <= outTimes[len(outTimes)-1] {
						continue
					}
					srcTimes = append(srcTimes, float32(float64(sl.Start+k)/float64(fps)))
					outTimes = append(outTimes, outT)
				}
				animObj := writer.buildSlicedAnimation(parsedAnim, rawAnim, nodeRemap, sl.Name, sl.Loop, srcTimes, outTimes)
				if animObj != nil {
					outAnims = append(outAnims, animObj)
				}
			}
			continue
		}

		targetName := srcName
		var targetLoop *bool
		if hasClip {
			if clip.Name != "" {
				targetName = clip.Name
			}
			targetLoop = clip.Loop
		}

		if fps > 0 {
			animObj := writer.buildResampledAnimation(parsedAnim, rawAnim, nodeRemap, targetName, targetLoop, fps)
			if animObj != nil {
				outAnims = append(outAnims, animObj)
			}
			continue
		}

		// No slicing and no resampling: preserve existing channels/samplers verbatim,
		// updating only name and optional extras.loop.
		if targetName != "" {
			rawAnim["name"] = targetName
		}
		applyLoopExtra(rawAnim, targetLoop)
		outAnims = append(outAnims, rawAnim)
	}

	if len(outAnims) > 0 {
		doc["animations"] = outAnims
	} else {
		delete(doc, "animations")
	}

	if writer.wrote {
		doc["bufferViews"] = toAny(writer.views)
		doc["accessors"] = toAny(writer.accessors)
		buffers := objects(doc["buffers"])
		if len(buffers) == 0 {
			doc["buffers"] = []any{map[string]any{"byteLength": json.Number(strconv.Itoa(len(writer.bin)))}}
		} else {
			buffers[0]["byteLength"] = json.Number(strconv.Itoa(len(writer.bin)))
			doc["buffers"] = toAny(buffers)
		}
	}

	return writer.bin, nil
}

type animBufferWriter struct {
	bin       []byte
	views     []map[string]any
	accessors []map[string]any
	wrote     bool
}

func (w *animBufferWriter) appendFloats(vals []float32, accType string, count int, withMinMax bool) int {
	w.wrote = true
	w.bin = align(w.bin, 4)
	offset := len(w.bin)
	for _, v := range vals {
		if v == 0 {
			v = 0
		}
		w.bin = binary.LittleEndian.AppendUint32(w.bin, math.Float32bits(v))
	}
	byteLen := len(vals) * 4
	bvIdx := len(w.views)
	w.views = append(w.views, map[string]any{
		"buffer":     json.Number("0"),
		"byteOffset": json.Number(strconv.Itoa(offset)),
		"byteLength": json.Number(strconv.Itoa(byteLen)),
	})
	acc := map[string]any{
		"bufferView":    json.Number(strconv.Itoa(bvIdx)),
		"componentType": json.Number("5126"),
		"count":         json.Number(strconv.Itoa(count)),
		"type":          accType,
	}
	if withMinMax && len(vals) > 0 {
		lo, hi := vals[0], vals[0]
		for _, v := range vals[1:] {
			if v < lo {
				lo = v
			}
			if v > hi {
				hi = v
			}
		}
		if lo == 0 {
			lo = 0
		}
		if hi == 0 {
			hi = 0
		}
		acc["min"] = []any{floatJSONNumber(lo)}
		acc["max"] = []any{floatJSONNumber(hi)}
	}
	accIdx := len(w.accessors)
	w.accessors = append(w.accessors, acc)
	return accIdx
}

func floatJSONNumber(v float32) json.Number {
	if v == 0 {
		return json.Number("0")
	}
	return json.Number(strconv.FormatFloat(float64(v), 'g', -1, 32))
}

func (w *animBufferWriter) buildSlicedAnimation(
	parsedAnim *gltf.Animation,
	rawAnim map[string]any,
	nodeRemap []int,
	name string,
	loop *bool,
	srcTimes, outTimes []float32,
) map[string]any {
	timeAcc := -1
	ensureTimeAcc := func() int {
		if timeAcc < 0 {
			timeAcc = w.appendFloats(outTimes, "SCALAR", len(outTimes), true)
		}
		return timeAcc
	}

	var channels []any
	var samplers []any

	for i := range parsedAnim.Channels {
		ch := &parsedAnim.Channels[i]
		targetNode := ch.TargetNode
		if targetNode >= 0 && nodeRemap != nil {
			targetNode = nodeRemap[targetNode]
			if targetNode < 0 {
				continue
			}
		}
		vals, accType, count, interp := sampleChannelGrid(ch, srcTimes)
		if len(vals) == 0 {
			continue
		}
		inAcc := ensureTimeAcc()
		outAcc := w.appendFloats(vals, accType, count, false)
		samplerIdx := len(samplers)
		samplers = append(samplers, map[string]any{
			"input":         json.Number(strconv.Itoa(inAcc)),
			"output":        json.Number(strconv.Itoa(outAcc)),
			"interpolation": interp,
		})
		target := map[string]any{"path": string(ch.Path)}
		if targetNode >= 0 {
			target["node"] = json.Number(strconv.Itoa(targetNode))
		}
		channels = append(channels, map[string]any{
			"sampler": json.Number(strconv.Itoa(samplerIdx)),
			"target":  target,
		})
	}

	for i := range parsedAnim.Pointers {
		pch := &parsedAnim.Pointers[i]
		ptr, keep := remapNodePointer(pch.Pointer, nodeRemap)
		if !keep {
			continue
		}
		vals, accType, count, interp := samplePointerGrid(pch, srcTimes)
		if len(vals) == 0 {
			continue
		}
		inAcc := ensureTimeAcc()
		outAcc := w.appendFloats(vals, accType, count, false)
		samplerIdx := len(samplers)
		samplers = append(samplers, map[string]any{
			"input":         json.Number(strconv.Itoa(inAcc)),
			"output":        json.Number(strconv.Itoa(outAcc)),
			"interpolation": interp,
		})
		channels = append(channels, map[string]any{
			"sampler": json.Number(strconv.Itoa(samplerIdx)),
			"target": map[string]any{
				"path": "pointer",
				"extensions": map[string]any{
					gltf.ExtAnimationPointer: map[string]any{"pointer": ptr},
				},
			},
		})
	}

	if len(channels) == 0 {
		return nil
	}
	out := map[string]any{
		"channels": channels,
		"samplers": samplers,
	}
	if name != "" {
		out["name"] = name
	}
	copyExtras(out, rawAnim)
	applyLoopExtra(out, loop)
	return out
}

func (w *animBufferWriter) buildResampledAnimation(
	parsedAnim *gltf.Animation,
	rawAnim map[string]any,
	nodeRemap []int,
	name string,
	loop *bool,
	fps float32,
) map[string]any {
	type gridKey struct {
		start uint32
		end   uint32
		count int
	}
	timeAccs := map[gridKey]int{}
	timeAccFor := func(times []float32) int {
		k := gridKey{
			start: math.Float32bits(times[0]),
			end:   math.Float32bits(times[len(times)-1]),
			count: len(times),
		}
		if acc, ok := timeAccs[k]; ok {
			return acc
		}
		acc := w.appendFloats(times, "SCALAR", len(times), true)
		timeAccs[k] = acc
		return acc
	}

	var channels []any
	var samplers []any

	for i := range parsedAnim.Channels {
		ch := &parsedAnim.Channels[i]
		targetNode := ch.TargetNode
		if targetNode >= 0 && nodeRemap != nil {
			targetNode = nodeRemap[targetNode]
			if targetNode < 0 {
				continue
			}
		}
		grid := resampleTimeGrid(ch.Times, fps)
		if len(grid) == 0 {
			continue
		}
		vals, accType, count, interp := sampleChannelGrid(ch, grid)
		if len(vals) == 0 {
			continue
		}
		inAcc := timeAccFor(grid)
		outAcc := w.appendFloats(vals, accType, count, false)
		samplerIdx := len(samplers)
		samplers = append(samplers, map[string]any{
			"input":         json.Number(strconv.Itoa(inAcc)),
			"output":        json.Number(strconv.Itoa(outAcc)),
			"interpolation": interp,
		})
		target := map[string]any{"path": string(ch.Path)}
		if targetNode >= 0 {
			target["node"] = json.Number(strconv.Itoa(targetNode))
		}
		channels = append(channels, map[string]any{
			"sampler": json.Number(strconv.Itoa(samplerIdx)),
			"target":  target,
		})
	}

	for i := range parsedAnim.Pointers {
		pch := &parsedAnim.Pointers[i]
		ptr, keep := remapNodePointer(pch.Pointer, nodeRemap)
		if !keep {
			continue
		}
		grid := resampleTimeGrid(pch.Times, fps)
		if len(grid) == 0 {
			continue
		}
		vals, accType, count, interp := samplePointerGrid(pch, grid)
		if len(vals) == 0 {
			continue
		}
		inAcc := timeAccFor(grid)
		outAcc := w.appendFloats(vals, accType, count, false)
		samplerIdx := len(samplers)
		samplers = append(samplers, map[string]any{
			"input":         json.Number(strconv.Itoa(inAcc)),
			"output":        json.Number(strconv.Itoa(outAcc)),
			"interpolation": interp,
		})
		channels = append(channels, map[string]any{
			"sampler": json.Number(strconv.Itoa(samplerIdx)),
			"target": map[string]any{
				"path": "pointer",
				"extensions": map[string]any{
					gltf.ExtAnimationPointer: map[string]any{"pointer": ptr},
				},
			},
		})
	}

	if len(channels) == 0 {
		return nil
	}
	out := map[string]any{
		"channels": channels,
		"samplers": samplers,
	}
	if name != "" {
		out["name"] = name
	}
	copyExtras(out, rawAnim)
	applyLoopExtra(out, loop)
	return out
}

func resampleTimeGrid(orig []float32, fps float32) []float32 {
	if len(orig) == 0 || fps <= 0 {
		return nil
	}
	first := orig[0]
	last := orig[len(orig)-1]
	if last <= first {
		return []float32{first}
	}
	t0 := float64(first)
	tLast := float64(last)
	step := 1.0 / float64(fps)
	est := math.Ceil((tLast - t0) * float64(fps))
	capHint := 2
	if est > 2 && est < 1<<20 {
		capHint = int(est) + 1
	}
	times := make([]float32, 0, capHint)
	times = append(times, first)
	for k := 1; ; k++ {
		t := t0 + float64(k)*step
		if t >= tLast {
			break
		}
		t32 := float32(t)
		if t32 >= last {
			break
		}
		if t32 <= times[len(times)-1] {
			next := math.Nextafter32(times[len(times)-1], last)
			if next >= last {
				break
			}
			nextK := int(math.Floor((float64(next) - t0) * float64(fps)))
			if nextK > k {
				k = nextK
			}
			continue
		}
		times = append(times, t32)
	}
	if times[len(times)-1] < last {
		times = append(times, last)
	}
	return times
}

func sampleChannelGrid(ch *gltf.AnimationChannel, times []float32) (vals []float32, accType string, count int, interp string) {
	if len(times) == 0 || ch.Stride <= 0 {
		return nil, "", 0, ""
	}
	interp = "LINEAR"
	if ch.Interpolation == gltf.InterpolationStep {
		interp = "STEP"
	}
	switch ch.Path {
	case gltf.PathTranslation:
		vals = make([]float32, 0, len(times)*3)
		for _, t := range times {
			s := ch.Sample(t)
			vals = append(vals, s.Translation.X, s.Translation.Y, s.Translation.Z)
		}
		return vals, "VEC3", len(times), interp
	case gltf.PathScale:
		vals = make([]float32, 0, len(times)*3)
		for _, t := range times {
			s := ch.Sample(t)
			vals = append(vals, s.Scale.X, s.Scale.Y, s.Scale.Z)
		}
		return vals, "VEC3", len(times), interp
	case gltf.PathRotation:
		vals = make([]float32, 0, len(times)*4)
		var prev math3d.Quat
		for i, t := range times {
			q := ch.Sample(t).Rotation.Norm()
			if i > 0 && prev.Dot(q) < 0 {
				q = math3d.Quat{X: -q.X, Y: -q.Y, Z: -q.Z, W: -q.W}
			}
			prev = q
			vals = append(vals, q.X, q.Y, q.Z, q.W)
		}
		return vals, "VEC4", len(times), interp
	case gltf.PathWeights:
		vals = make([]float32, 0, len(times)*ch.Stride)
		for _, t := range times {
			s := ch.Sample(t)
			if len(s.Weights) != ch.Stride {
				return nil, "", 0, ""
			}
			vals = append(vals, s.Weights...)
		}
		return vals, "SCALAR", len(times) * ch.Stride, interp
	default:
		return nil, "", 0, ""
	}
}

func isNodeRotationPointer(pointer string) bool {
	if !strings.HasPrefix(pointer, "/nodes/") {
		return false
	}
	idxStr, prop, ok := strings.Cut(pointer[len("/nodes/"):], "/")
	if !ok || idxStr == "" || prop != "rotation" {
		return false
	}
	idx, err := strconv.Atoi(idxStr)
	return err == nil && idx >= 0 && strconv.Itoa(idx) == idxStr
}

func samplePointerGrid(pch *gltf.PointerChannel, times []float32) (vals []float32, accType string, count int, interp string) {
	if len(times) == 0 || pch.Stride <= 0 {
		return nil, "", 0, ""
	}
	interp = "LINEAR"
	if pch.Interpolation == gltf.InterpolationStep {
		interp = "STEP"
	}
	isRot := pch.Stride == 4 && isNodeRotationPointer(pch.Pointer)
	vals = make([]float32, 0, len(times)*pch.Stride)
	var prev math3d.Quat
	for i, t := range times {
		s := pch.Sample(t)
		if len(s) != pch.Stride {
			return nil, "", 0, ""
		}
		if isRot {
			q := math3d.Quat{X: s[0], Y: s[1], Z: s[2], W: s[3]}.Norm()
			if i > 0 && prev.Dot(q) < 0 {
				q = math3d.Quat{X: -q.X, Y: -q.Y, Z: -q.Z, W: -q.W}
			}
			prev = q
			vals = append(vals, q.X, q.Y, q.Z, q.W)
		} else {
			vals = append(vals, s...)
		}
	}
	if strings.HasSuffix(pch.Pointer, "/weights") {
		return vals, "SCALAR", len(times) * pch.Stride, interp
	}
	switch pch.Stride {
	case 1:
		return vals, "SCALAR", len(times), interp
	case 2:
		return vals, "VEC2", len(times), interp
	case 3:
		return vals, "VEC3", len(times), interp
	case 4:
		return vals, "VEC4", len(times), interp
	default:
		return vals, "SCALAR", len(times) * pch.Stride, interp
	}
}

func copyExtras(dst, src map[string]any) {
	if src == nil {
		return
	}
	if extras, ok := src["extras"]; ok {
		if m, ok := extras.(map[string]any); ok {
			dst["extras"] = maps.Clone(m)
		} else {
			dst["extras"] = extras
		}
	}
}

func applyLoopExtra(anim map[string]any, loop *bool) {
	if loop == nil {
		return
	}
	var extras map[string]any
	if existing, ok := anim["extras"].(map[string]any); ok && existing != nil {
		extras = maps.Clone(existing)
	} else {
		extras = map[string]any{}
	}
	extras["loop"] = *loop
	anim["extras"] = extras
}
