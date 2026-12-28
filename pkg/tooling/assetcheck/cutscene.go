package assetcheck

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"go.yaml.in/yaml/v3"
)

type l10nIndex struct {
	tables int
	keys   map[string]bool
}

type modelNodeInfo struct {
	index     int
	name      string
	parent    int // parent glTF node index among built nodes, or -1 if direct child of the scene object
	scale     [3]float32
	hasCamera bool
}

type modelNodeIndex struct {
	nodes        map[int]*modelNodeInfo
	byName       map[string][]int
	docNodeCount int
	uniqueNames  []string
	allIndices   []int
}

type sceneObjInfo struct {
	hasCamera    bool
	modelCameras map[string]bool
	// modelCameraIDs maps a glTF node index to the ID suffix scenemodel registers for the camera on that node ("<name>" or "#<index>").
	modelCameraIDs map[int]string
	model          bool
	modelNodes     *modelNodeIndex
	hasPath3D      bool
	modelPath      string
	hasRagdoll3D   bool
	// parent is the ID of the object's parent object, or "" at the top of a layer.
	parent string
	// scale is the object's local scale (scaleX, scaleY, scaleZ, each 1 when unset).
	scale [3]float32
}

type sceneCutsceneInfo struct {
	version   int
	is3D      bool
	hasBody3D bool
	objects   map[string]sceneObjInfo
}

type resolvedTarget struct {
	ok          bool
	canonical   string
	parent      string
	scale       [3]float32
	isModelNode bool
	// modelObj and node are the model object ID and glTF node index of a resolved model node.
	modelObj         string
	node             int
	obj              sceneObjInfo
	hasCamera        bool
	modelObjID       string
	nodeRef          string
	ambiguousIndices []int
	nearest          []string
}

func parseModelNodeIndex(ref string) (int, bool) {
	if len(ref) < 2 || ref[0] != '#' {
		return -1, false
	}
	digits := ref[1:]
	idx, err := strconv.Atoi(digits)
	if err != nil || idx < 0 || strconv.Itoa(idx) != digits {
		return -1, false
	}
	return idx, true
}

// resolve looks up id in s: first as a scene object ID, then as a glTF model node path "<objectID>/<nodeName>" or "<objectID>/#<nodeIndex>" (trying the longest object ID first so instanced scene object IDs containing '/' and node names containing '/' both work).
func (s *sceneCutsceneInfo) resolve(id string) resolvedTarget {
	if s == nil || id == "" {
		return resolvedTarget{}
	}
	if o, ok := s.objects[id]; ok {
		return resolvedTarget{
			ok:        true,
			canonical: id,
			parent:    o.parent,
			scale:     o.scale,
			obj:       o,
			hasCamera: o.hasCamera,
		}
	}
	for i := len(id) - 1; i > 0; i-- {
		if id[i] != '/' {
			continue
		}
		prefix, suffix := id[:i], id[i+1:]
		if suffix == "" {
			continue
		}
		o, ok := s.objects[prefix]
		if !ok || !o.model || o.modelNodes == nil {
			continue
		}
		idx := o.modelNodes
		if ni, isIdx := parseModelNodeIndex(suffix); isIdx {
			if mn := idx.nodes[ni]; mn != nil {
				parent := prefix
				if mn.parent >= 0 {
					parent = fmt.Sprintf("%s/#%d", prefix, mn.parent)
				}
				return resolvedTarget{
					ok:          true,
					canonical:   fmt.Sprintf("%s/#%d", prefix, ni),
					parent:      parent,
					scale:       mn.scale,
					isModelNode: true,
					modelObj:    prefix,
					node:        ni,
					hasCamera:   mn.hasCamera,
				}
			}
			return resolvedTarget{
				modelObjID: prefix,
				nodeRef:    suffix,
				nearest:    nearestModelNodeNames(idx, suffix),
			}
		}
		matches := idx.byName[suffix]
		if len(matches) == 1 {
			ni := matches[0]
			mn := idx.nodes[ni]
			parent := prefix
			if mn.parent >= 0 {
				parent = fmt.Sprintf("%s/#%d", prefix, mn.parent)
			}
			return resolvedTarget{
				ok:          true,
				canonical:   fmt.Sprintf("%s/#%d", prefix, ni),
				parent:      parent,
				scale:       mn.scale,
				isModelNode: true,
				modelObj:    prefix,
				node:        ni,
				hasCamera:   mn.hasCamera,
			}
		}
		if len(matches) > 1 {
			return resolvedTarget{
				modelObjID:       prefix,
				nodeRef:          suffix,
				ambiguousIndices: matches,
			}
		}
		return resolvedTarget{
			modelObjID: prefix,
			nodeRef:    suffix,
			nearest:    nearestModelNodeNames(idx, suffix),
		}
	}
	return resolvedTarget{}
}

// parentOf returns the canonical parent key of canonical (a scene object ID or "<objID>/#<index>"), or "" at the top of a layer.
func (s *sceneCutsceneInfo) parentOf(canonical string) string {
	if s == nil || canonical == "" {
		return ""
	}
	if o, ok := s.objects[canonical]; ok {
		return o.parent
	}
	if res := s.resolve(canonical); res.ok {
		return res.parent
	}
	return ""
}

// scaleOf returns the local scale of canonical (a scene object ID or "<objID>/#<index>").
func (s *sceneCutsceneInfo) scaleOf(canonical string) [3]float32 {
	if s == nil || canonical == "" {
		return [3]float32{1, 1, 1}
	}
	if o, ok := s.objects[canonical]; ok {
		return o.scale
	}
	if res := s.resolve(canonical); res.ok {
		return res.scale
	}
	return [3]float32{1, 1, 1}
}

// isSelfOrDescendant reports whether canonical key child is ancestor or lies below it in the scene and model node hierarchy.
func (s *sceneCutsceneInfo) isSelfOrDescendant(child, ancestor string) bool {
	seen := make(map[string]bool)
	for cur := child; cur != "" && !seen[cur]; cur = s.parentOf(cur) {
		if cur == ancestor {
			return true
		}
		seen[cur] = true
	}
	return false
}

func nearestModelNodeNames(idx *modelNodeIndex, query string) []string {
	if idx == nil {
		return nil
	}
	const maxSuggestions = 3
	if len(idx.uniqueNames) == 0 {
		n := min(maxSuggestions, len(idx.allIndices))
		out := make([]string, n)
		for i := range n {
			out[i] = fmt.Sprintf("#%d", idx.allIndices[i])
		}
		return out
	}
	type scored struct {
		name     string
		dist     int
		noSubstr bool
	}
	qLower := strings.ToLower(query)
	cands := make([]scored, 0, len(idx.uniqueNames))
	for _, name := range idx.uniqueNames {
		cLower := strings.ToLower(name)
		d := nodeNameEditDistance(qLower, cLower)
		sub := len(qLower) >= 2 && (strings.Contains(cLower, qLower) || strings.Contains(qLower, cLower))
		cands = append(cands, scored{name: name, dist: d, noSubstr: !sub})
	}
	slices.SortFunc(cands, func(a, b scored) int {
		if c := cmp.Compare(a.dist, b.dist); c != 0 {
			return c
		}
		if a.noSubstr != b.noSubstr {
			if !a.noSubstr {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.name, b.name)
	})
	n := min(maxSuggestions, len(cands))
	out := make([]string, n)
	for i := range n {
		out[i] = cands[i].name
	}
	return out
}

// nodeNameEditDistance returns the optimal string alignment distance between a and b, counting insertions, deletions, substitutions and adjacent transpositions as 1 edit each.
func nodeNameEditDistance(a, b string) int {
	if a == b {
		return 0
	}
	ra, rb := []rune(a), []rune(b)
	la, lb := len(ra), len(rb)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev2 := make([]int, lb+1)
	prev := make([]int, lb+1)
	curr := make([]int, lb+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		curr[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			d := min(prev[j]+1, min(curr[j-1]+1, prev[j-1]+cost))
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				d = min(d, prev2[j-2]+1)
			}
			curr[j] = d
		}
		prev2, prev, curr = prev, curr, prev2
	}
	return prev[lb]
}

func (c *checker) reportMissingTarget(p string, line int, label, id, scene string, res resolvedTarget) {
	if res.modelObjID == "" {
		c.problem(p, line, "%s %q: scene %q has no object %q", label, id, scene, id)
		return
	}
	if len(res.ambiguousIndices) > 0 {
		alts := make([]string, len(res.ambiguousIndices))
		for i, ni := range res.ambiguousIndices {
			alts[i] = fmt.Sprintf("%q", fmt.Sprintf("%s/#%d", res.modelObjID, ni))
		}
		c.problem(p, line, "%s %q: model of %q in scene %q has multiple nodes named %q (use %s)", label, id, res.modelObjID, scene, res.nodeRef, strings.Join(alts, " or "))
		return
	}
	if len(res.nearest) > 0 {
		quoted := make([]string, len(res.nearest))
		for i, name := range res.nearest {
			quoted[i] = fmt.Sprintf("%q", name)
		}
		c.problem(p, line, "%s %q: model of %q in scene %q has no node %q (nearest: %s)", label, id, res.modelObjID, scene, res.nodeRef, strings.Join(quoted, ", "))
		return
	}
	c.problem(p, line, "%s %q: model of %q in scene %q has no node %q", label, id, res.modelObjID, scene, res.nodeRef)
}

func gltfNodeIsJoint(model *gltf.Document, ni int) bool {
	for si := range model.Skins {
		if slices.Contains(model.Skins[si].Joints, ni) {
			return true
		}
	}
	return false
}

func gltfConsumedLODSiblings(doc *gltf.Document, siblings []int, exclude map[int]bool) map[int]bool {
	type cand struct {
		idx   int
		level int
	}
	byBase := make(map[string][]cand)
	var order []string
	for _, ni := range siblings {
		if ni < 0 || ni >= len(doc.Nodes) || exclude[ni] {
			continue
		}
		gn := &doc.Nodes[ni]
		if len(gn.LODs) > 0 || gn.Name == "" || gn.Mesh < 0 || gn.Mesh >= len(doc.Meshes) {
			continue
		}
		base, lv, ok := gltf.ParseLODNodeName(gn.Name)
		if !ok {
			base = gn.Name
			lv = 0
		}
		if _, exists := byBase[base]; !exists {
			order = append(order, base)
		}
		byBase[base] = append(byBase[base], cand{idx: ni, level: lv})
	}
	var consumed map[int]bool
	for _, base := range order {
		cands := byBase[base]
		if len(cands) < 2 {
			continue
		}
		hasSuffixed := false
		for _, cd := range cands {
			if _, _, ok := gltf.ParseLODNodeName(doc.Nodes[cd.idx].Name); ok {
				hasSuffixed = true
				break
			}
		}
		if !hasSuffixed {
			continue
		}
		slices.SortStableFunc(cands, func(a, b cand) int { return cmp.Compare(a.level, b.level) })
		var levels []cand
		for _, cd := range cands {
			if len(levels) > 0 && levels[len(levels)-1].level == cd.level {
				continue
			}
			levels = append(levels, cd)
		}
		if len(levels) < 2 {
			continue
		}
		if consumed == nil {
			consumed = make(map[int]bool)
		}
		for _, cd := range levels[1:] {
			consumed[cd.idx] = true
		}
	}
	return consumed
}

// buildModelNodeIndex mirrors scenemodel.Build's traversal of model for an object with modelNode (empty for the whole active scene), recording every child scene3d node that Build creates in Built.Models.
func buildModelNodeIndex(model *gltf.Document, modelNode string) *modelNodeIndex {
	idx := &modelNodeIndex{
		nodes:        make(map[int]*modelNodeInfo),
		byName:       make(map[string][]int),
		docNodeCount: len(model.Nodes),
	}
	var msftConsumed map[int]bool
	for i := range model.Nodes {
		for _, id := range model.Nodes[i].LODs {
			if id >= 0 && id < len(model.Nodes) && id != i {
				if msftConsumed == nil {
					msftConsumed = make(map[int]bool)
				}
				msftConsumed[id] = true
			}
		}
	}
	emit := func(ni, parent int, hasCamera bool) {
		gn := &model.Nodes[ni]
		tr := gn.Transform()
		name := strings.TrimSpace(gn.Name)
		idx.nodes[ni] = &modelNodeInfo{
			index:     ni,
			name:      name,
			parent:    parent,
			scale:     [3]float32{tr.Scale.X, tr.Scale.Y, tr.Scale.Z},
			hasCamera: hasCamera,
		}
		if name != "" {
			idx.byName[name] = append(idx.byName[name], ni)
		}
	}
	seen := make(map[int]bool)
	// levels reports that ni may have _LOD<n> siblings.
	var walk func(ni, parent int, emitSelf, levels bool)
	walk = func(ni, parent int, emitSelf, levels bool) {
		if ni < 0 || ni >= len(model.Nodes) || seen[ni] {
			return
		}
		seen[ni] = true
		gn := &model.Nodes[ni]
		nextParent := parent
		if emitSelf {
			emit(ni, parent, gn.Camera >= 0 && gn.Camera < len(model.Cameras))
			nextParent = ni
		}
		childConsumed := gltfConsumedLODSiblings(model, gn.Children, msftConsumed)
		for _, ch := range gn.Children {
			if msftConsumed[ch] || childConsumed[ch] {
				continue
			}
			walk(ch, nextParent, true, len(childConsumed) > 0)
		}
		// The coarser LOD levels of ni with a node of their own stand beside it, and the nodes below its levels go under those or under ni, without their cameras.
		if len(gn.LODs) > 0 || levels {
			below := scenemodel.LODAlternateNodes(model, ni)
			// ownLevel reports whether n is a level of ni itself: only those stand beside ni.
			ownLevel := func(n int) bool {
				p, ok := below[n]
				return ok && p == gn.Parent
			}
			for _, ch := range slices.Sorted(maps.Keys(below)) {
				p := below[ch]
				switch {
				case ownLevel(ch):
					// The levels of a node the object itself stands for have no node a path reaches.
					if !emitSelf {
						continue
					}
					p = parent
				case p == ni, !emitSelf && ownLevel(p):
					p = nextParent
				}
				emit(ch, p, false)
			}
		}
	}
	if modelNode != "" {
		for ni := range model.Nodes {
			if model.Nodes[ni].Name == modelNode {
				walk(ni, -1, gltfNodeIsJoint(model, ni), true)
				break
			}
		}
	} else {
		var roots []int
		si := model.Scene
		if si < 0 || si >= len(model.Scenes) {
			si = 0
		}
		if si < len(model.Scenes) {
			roots = model.Scenes[si].Roots
		} else {
			for i := range model.Nodes {
				if model.Nodes[i].Parent < 0 {
					roots = append(roots, i)
				}
			}
		}
		consumed := gltfConsumedLODSiblings(model, roots, msftConsumed)
		for _, r := range roots {
			if msftConsumed[r] || consumed[r] {
				continue
			}
			walk(r, -1, true, len(consumed) > 0)
		}
	}
	idx.allIndices = slices.Sorted(maps.Keys(idx.nodes))
	for name, indices := range idx.byName {
		slices.Sort(indices)
		idx.byName[name] = indices
		if len(indices) == 1 {
			idx.uniqueNames = append(idx.uniqueNames, name)
		}
	}
	slices.Sort(idx.uniqueNames)
	return idx
}

// hasModelCamera reports whether target names a camera on a glTF node of a model object, written "<object>/<node>" as scenemodel registers it. An object from an instanced scene has an ID with a '/' in it ("<instance>/<id>") and a glTF node name may contain one too, so every split is tried, the longest object ID first.
func (s *sceneCutsceneInfo) hasModelCamera(target string) bool {
	for i := len(target) - 1; i > 0; i-- {
		if target[i] != '/' {
			continue
		}
		if o, ok := s.objects[target[:i]]; ok && o.model && o.modelCameras[target[i+1:]] {
			return true
		}
	}
	return false
}

// modelReachableNodes returns the nodes of model that scenemodel.Build walks for an object: modelNode (the first node with that name) and its descendants when modelNode is set, and otherwise the root nodes of the default scene (or of the first scene, or every parentless node when there are no scenes) and their descendants. Only cameras on these nodes reach Built.Cameras.
func modelReachableNodes(model *gltf.Document, modelNode string) map[int]bool {
	var roots []int
	if modelNode != "" {
		for i := range model.Nodes {
			if model.Nodes[i].Name == modelNode {
				roots = []int{i}
				break
			}
		}
	} else {
		si := model.Scene
		if si < 0 || si >= len(model.Scenes) {
			si = 0
		}
		if si < len(model.Scenes) {
			roots = model.Scenes[si].Roots
		} else {
			for i := range model.Nodes {
				if model.Nodes[i].Parent < 0 {
					roots = append(roots, i)
				}
			}
		}
	}
	seen := make(map[int]bool)
	stack := make([]int, 0, len(roots))
	for _, r := range roots {
		if r >= 0 && r < len(model.Nodes) && !seen[r] {
			seen[r] = true
			stack = append(stack, r)
		}
	}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, child := range model.Nodes[cur].Children {
			if child >= 0 && child < len(model.Nodes) && !seen[child] {
				seen[child] = true
				stack = append(stack, child)
			}
		}
	}
	return seen
}

// checkUseCameraTarget checks a useCamera clip's target the way the cutscene player looks it up: a scene object with a camera block, or a model camera by the exact ID scenemodel registers ("<object>/<name>" or "<object>/#<index>"). A node path that reaches a camera node under any other spelling does nothing at runtime, so it is reported with the ID to use.
func (c *checker) checkUseCameraTarget(p string, line int, clipName, target, scene string, sInfo *sceneCutsceneInfo) {
	if sInfo.hasModelCamera(target) {
		return
	}
	res := sInfo.resolve(target)
	if !res.ok {
		c.reportMissingTarget(p, line, "cutscene camera target", target, scene, res)
		return
	}
	if !res.isModelNode && res.hasCamera {
		return
	}
	if id, ok := sInfo.objects[res.modelObj].modelCameraIDs[res.node]; ok && res.isModelNode {
		c.problem(p, line, "cutscene clip %q: useCamera target %q in scene %q is a node path, not the camera's ID (use %q)", clipName, target, scene, res.modelObj+"/"+id)
		return
	}
	c.problem(p, line, "cutscene clip %q: useCamera target %q in scene %q is not a 3D camera object", clipName, target, scene)
}

func cutsceneClipName(cl *cutscene.Clip, ci int) string {
	if cl.ID != "" {
		return cl.ID
	}
	if cl.Label != "" {
		return cl.Label
	}
	return fmt.Sprintf("#%d", ci)
}

// checkCutscene checks the cutscene file at p: that cutscene.Parse accepts it, that its referenced video/audio files and scene file exist, that its actor, camera, useCamera, Path3D, ik, splineik, parent and stretch object IDs exist and match the scene's 2D/3D kind, that each ik track's upper, lower and end, or its chain, form a parent chain with uniform scale on upper or on every chain joint but the last two, that each splineik track's chain forms a parent chain of uniformly scaled joints along a Path3D, that each parent track names existing target and parent objects without cycles, that each stretch track's object and clip targets exist with no target at or below object, and that its dialogue line IDs exist in the project's localization string tables.
func (c *checker) checkCutscene(p string) {
	c.report.Cutscenes++
	data, ok := c.readFile(p)
	if !ok {
		return
	}
	doc, err := cutscene.Parse(data)
	if err != nil {
		c.yamlError(p, data, err)
		return
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		c.yamlError(p, data, err)
		return
	}
	lines := yamlLineCount(data)
	lineAt := func(steps ...string) int { return min(yamlLine(&root, steps), lines) }
	proj := c.projectRoot(path.Dir(p))

	if doc.EffectiveKind() == cutscene.KindVideo {
		if doc.Source != "" && !hasScheme(doc.Source) {
			c.fileRef(p, lineAt("source"), proj, doc.Source, "cutscene source")
		}
		return
	}

	var sInfo *sceneCutsceneInfo
	if doc.Scene != "" {
		if scenePath, ok := c.fileRef(p, lineAt("scene"), proj, doc.Scene, "cutscene scene"); ok {
			sInfo = c.loadSceneCutsceneInfo(scenePath, proj)
		}
	}

	checkClipDim := func(tIdx, cIdx string, cl *cutscene.Clip, ci int) {
		if sInfo == nil {
			return
		}
		clipName := cutsceneClipName(cl, ci)
		if cl.Action.Is3DOnly() {
			if sInfo.version < 4 {
				c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "action"), "cutscene clip %q: 3D action %q requires a version 4+ 3D scene, but %q is version %d", clipName, cl.Action, doc.Scene, sInfo.version)
			} else if !sInfo.is3D {
				c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "action"), "cutscene clip %q: 3D action %q cannot run in 2D scene %q", clipName, cl.Action, doc.Scene)
			}
		} else if cl.Action.Is2DOnly() && sInfo.is3D {
			c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "action"), "cutscene clip %q: 2D action %q cannot run in 3D scene %q", clipName, cl.Action, doc.Scene)
		}
	}

	var loc *l10nIndex
	for ti := range doc.Tracks {
		tr := &doc.Tracks[ti]
		tIdx := strconv.Itoa(ti)
		switch tr.Kind {
		case cutscene.TrackActor:
			if sInfo != nil {
				if res := sInfo.resolve(tr.Target); !res.ok {
					c.reportMissingTarget(p, lineAt("tracks", tIdx, "target"), "cutscene actor target", tr.Target, doc.Scene, res)
				}
			}
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				cIdx := strconv.Itoa(ci)
				checkClipDim(tIdx, cIdx, cl, ci)
				if cl.Path != "" && sInfo != nil {
					clipName := cutsceneClipName(cl, ci)
					obj, exists := sInfo.objects[cl.Path]
					if !exists {
						c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "path"), "cutscene clip %q: path %q: scene %q has no object %q", clipName, cl.Path, doc.Scene, cl.Path)
					} else if !obj.hasPath3D {
						c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "path"), "cutscene clip %q: path %q in scene %q is not a Path3D object", clipName, cl.Path, doc.Scene)
					}
				}
			}
		case cutscene.TrackCamera:
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				cIdx := strconv.Itoa(ci)
				checkClipDim(tIdx, cIdx, cl, ci)
				if cl.Target != "" && sInfo != nil {
					targetLine := lineAt("tracks", tIdx, "clips", cIdx, "target")
					if cl.Action == cutscene.ActionUseCamera {
						c.checkUseCameraTarget(p, targetLine, cutsceneClipName(cl, ci), cl.Target, doc.Scene, sInfo)
					} else if res := sInfo.resolve(cl.Target); !res.ok {
						c.reportMissingTarget(p, targetLine, "cutscene camera target", cl.Target, doc.Scene, res)
					}
				}
				if cl.Path != "" && sInfo != nil {
					clipName := cutsceneClipName(cl, ci)
					obj, exists := sInfo.objects[cl.Path]
					if !exists {
						c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "path"), "cutscene clip %q: path %q: scene %q has no object %q", clipName, cl.Path, doc.Scene, cl.Path)
					} else if !obj.hasPath3D {
						c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "path"), "cutscene clip %q: path %q in scene %q is not a Path3D object", clipName, cl.Path, doc.Scene)
					}
				}
			}
		case cutscene.TrackDialogue:
			if loc == nil {
				loc = c.l10nForProject(proj)
			}
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				if !loc.keys[cl.Line] {
					line := lineAt("tracks", tIdx, "clips", strconv.Itoa(ci), "line")
					if loc.tables == 0 {
						c.problem(p, line, "dialogue line %q: no localization tables found in project", cl.Line)
					} else {
						c.problem(p, line, "dialogue line %q: not found in localization tables", cl.Line)
					}
				}
			}
		case cutscene.TrackSound, cutscene.TrackMusic:
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				if !hasScheme(cl.Source) {
					c.fileRef(p, lineAt("tracks", tIdx, "clips", strconv.Itoa(ci), "source"), proj, cl.Source, "cutscene audio")
				}
			}
		case cutscene.TrackActivation:
			if sInfo != nil {
				if res := sInfo.resolve(tr.Target); !res.ok {
					c.reportMissingTarget(p, lineAt("tracks", tIdx, "target"), "cutscene activation target", tr.Target, doc.Scene, res)
				}
			}
		case cutscene.TrackAnimation:
			var animRes resolvedTarget
			if sInfo != nil {
				animRes = sInfo.resolve(tr.Target)
				if !animRes.ok {
					c.reportMissingTarget(p, lineAt("tracks", tIdx, "target"), "cutscene animation target", tr.Target, doc.Scene, animRes)
				}
			}
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				cIdx := strconv.Itoa(ci)
				if cl.GLTFClip != "" {
					isModel := !animRes.ok || (!animRes.isModelNode && animRes.obj.modelPath != "")
					if !isModel {
						c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "gltfClip"), "cutscene gltfClip %q: target %q in scene %q is not a model object", cl.GLTFClip, tr.Target, doc.Scene)
					}
					if cl.GLTFSource != "" {
						targetModel := ""
						if animRes.ok && isModel {
							targetModel = animRes.obj.modelPath
						}
						c.checkGLTFSourceClip(p, proj, cl, targetModel, func(field string) int { return lineAt("tracks", tIdx, "clips", cIdx, field) })
					}
					continue
				}
				line := lineAt("tracks", tIdx, "clips", cIdx, "animation")
				if animPath, ok := c.fileRef(p, line, proj, cl.Animation, "cutscene animation"); ok {
					if raw, rerr := fs.ReadFile(c.fsys, animPath); rerr == nil {
						anim, perr := resource.ParseAs[*resource.Animation](raw)
						if perr != nil {
							c.problem(p, line, "cutscene animation %q: %v", cl.Animation, perr)
						} else {
							if offset := time.Duration(cl.ClipOffset); offset.Seconds() > float64(anim.Length) {
								c.problem(p, lineAt("tracks", tIdx, "clips", strconv.Itoa(ci), "clipOffset"), "cutscene animation %q: clipOffset %v exceeds animation length %gs", cl.Animation, offset, anim.Length)
							}
							if sInfo != nil {
								for _, atr := range anim.Tracks {
									if atr.Target != "" {
										if res := sInfo.resolve(atr.Target); !res.ok {
											c.reportMissingTarget(p, line, fmt.Sprintf("cutscene animation %q target", cl.Animation), atr.Target, doc.Scene, res)
										}
									}
								}
							}
						}
					}
				}
			}
		case cutscene.TrackAim:
			if sInfo != nil {
				c.checkAimTrack(p, doc.Scene, sInfo, tr, tIdx, lineAt)
			}
		case cutscene.TrackCopy:
			if sInfo != nil {
				c.checkCopyTrack(p, doc.Scene, sInfo, tr, tIdx, lineAt)
			}
		case cutscene.TrackIK:
			if sInfo != nil {
				c.checkIKTrack(p, doc.Scene, sInfo, tr, tIdx, lineAt)
			}
		case cutscene.TrackSplineIK:
			if sInfo != nil {
				c.checkSplineIKTrack(p, doc.Scene, sInfo, tr, tIdx, lineAt)
			}
		case cutscene.TrackParent:
			if sInfo != nil {
				c.checkParentTrack(p, doc.Scene, sInfo, tr, tIdx, lineAt)
			}
		case cutscene.TrackSpring:
			if sInfo != nil {
				c.checkSpringTrack(p, doc.Scene, sInfo, tr, tIdx, lineAt)
			}
		case cutscene.TrackSimulation:
			if sInfo != nil {
				c.checkSimulationTrack(p, doc.Scene, sInfo, tIdx, lineAt)
			}
		case cutscene.TrackRagdoll:
			if sInfo != nil {
				c.checkRagdollTrack(p, doc.Scene, sInfo, tr, tIdx, lineAt)
			}
		case cutscene.TrackStretch:
			if sInfo != nil {
				c.checkStretchTrack(p, doc.Scene, sInfo, tr, tIdx, lineAt)
			}
		case cutscene.TrackControl:
			if tr.Target != "" && sInfo != nil {
				if res := sInfo.resolve(tr.Target); !res.ok {
					c.reportMissingTarget(p, lineAt("tracks", tIdx, "target"), "cutscene control target", tr.Target, doc.Scene, res)
				}
			}
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				cIdx := strconv.Itoa(ci)
				if cl.Target != "" && sInfo != nil {
					if res := sInfo.resolve(cl.Target); !res.ok {
						c.reportMissingTarget(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene control target", cl.Target, doc.Scene, res)
					}
				}
				if cl.Cutscene != "" {
					line := lineAt("tracks", tIdx, "clips", cIdx, "cutscene")
					if nestedPath, ok := c.fileRef(p, line, proj, cl.Cutscene, "cutscene nested"); ok {
						c.checkNestedCutsceneCycle(p, line, proj, nestedPath, []string{p}, 1, make(map[string]int))
					}
				}
				if cl.Particles != "" {
					line := lineAt("tracks", tIdx, "clips", cIdx, "particles")
					if partPath, ok := c.fileRef(p, line, proj, cl.Particles, "cutscene particles"); ok {
						c.checked[partPath] = true
						if raw, rerr := fs.ReadFile(c.fsys, partPath); rerr == nil {
							if _, perr := particles.UnmarshalConfigYAML(raw); perr != nil {
								c.problem(p, line, "cutscene particles %q: %v", cl.Particles, loaderr.WithFile(perr, partPath))
							}
						}
					}
				}
				if cl.Particles3D != "" {
					line := lineAt("tracks", tIdx, "clips", cIdx, "particles3d")
					if sInfo != nil {
						if sInfo.version < 4 {
							c.problem(p, line, "cutscene clip %q: particles3d requires a version 4+ 3D scene, but %q is version %d", cutsceneClipName(cl, ci), doc.Scene, sInfo.version)
						} else if !sInfo.is3D {
							c.problem(p, line, "cutscene clip %q: particles3d cannot run in 2D scene %q", cutsceneClipName(cl, ci), doc.Scene)
						}
					}
					if partPath, ok := c.fileRef(p, line, proj, cl.Particles3D, "cutscene particles3d"); ok {
						c.checked[partPath] = true
						if raw, rerr := fs.ReadFile(c.fsys, partPath); rerr == nil {
							if perr := c.parseParticles3D(partPath, raw); perr != nil {
								c.problem(p, line, "cutscene particles3d %q: %v", cl.Particles3D, loaderr.WithFile(perr, partPath))
							}
						}
					}
				}
			}
		default:
			if !cutscene.IsBuiltinTrackKind(tr.Kind) && tr.Target != "" && sInfo != nil {
				if res := sInfo.resolve(tr.Target); !res.ok {
					c.reportMissingTarget(p, lineAt("tracks", tIdx, "target"), fmt.Sprintf("cutscene %s target", tr.Kind), tr.Target, doc.Scene, res)
				}
			}
		}
	}
	if sInfo != nil && sInfo.version >= 4 && sInfo.is3D {
		c.checkParentTrackCycles(p, doc, sInfo, lineAt)
	}
	if sInfo != nil {
		c.checkDriverTracks(p, data, doc, sInfo, lineAt)
	}
}

// checkDriverTracks binds the cutscene's driver tracks against its scene as cutscene.NewTimelinePlayer does (objects named by target, expr and vars, a number-valued expression and no dependency cycle) and reports the first problem at its field.
func (c *checker) checkDriverTracks(p string, data []byte, doc cutscene.Cutscene, sInfo *sceneCutsceneInfo, lineAt func(...string) int) {
	// Report unknown model node paths with nearest existing node names before binding driver tracks.
	reportedModelNode := false
	for ti := range doc.Tracks {
		tr := &doc.Tracks[ti]
		if tr.Kind != cutscene.TrackDriver {
			continue
		}
		tIdx := strconv.Itoa(ti)
		if res := sInfo.resolve(tr.Target); !res.ok && res.modelObjID != "" {
			c.reportMissingTarget(p, lineAt("tracks", tIdx, "target"), "cutscene driver target", tr.Target, doc.Scene, res)
			reportedModelNode = true
		}
		for _, alias := range slices.Sorted(maps.Keys(tr.Vars)) {
			ref := tr.Vars[alias]
			obj := driverVarRefObject(ref)
			if obj == "" {
				continue
			}
			if res := sInfo.resolve(obj); !res.ok && res.modelObjID != "" {
				c.reportMissingTarget(p, lineAt("tracks", tIdx, "vars", alias), fmt.Sprintf("cutscene driver vars alias %q target", alias), obj, doc.Scene, res)
				reportedModelNode = true
			}
		}
	}
	if reportedModelNode {
		return
	}
	err := cutscene.CheckDriverTracks(doc, func(id string) bool {
		return sInfo.resolve(id).ok
	})
	if err == nil {
		return
	}
	line := 0
	if le, ok := loaderr.As(err); ok {
		line, _ = loaderr.FindField(data, le.Field)
	}
	c.problem(p, max(line, 1), "%v (scene %q)", err, doc.Scene)
}

func driverVarRefObject(ref string) string {
	last := strings.LastIndexByte(ref, '.')
	if last <= 0 {
		return ""
	}
	switch ref[last+1:] {
	case "x", "y", "posZ", "originX", "originY", "rotation", "rotX", "rotY", "rotZ", "scaleX", "scaleY", "scaleZ", "alpha":
		return ref[:last]
	}
	if prev := strings.LastIndexByte(ref[:last], '.'); prev > 0 {
		return ref[:prev]
	}
	return ""
}

// checkAimTrack checks an aim track against its cutscene's scene: the scene is a version 4+ 3D scene, target and every clip's target exist, and no clip's target is target or a descendant of it.
func (c *checker) checkAimTrack(p, scene string, sInfo *sceneCutsceneInfo, tr *cutscene.Track, tIdx string, lineAt func(...string) int) {
	if sInfo.version < 4 {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene aim track: aim tracks require a version 4+ 3D scene, but %q is version %d", scene, sInfo.version)
		return
	}
	if !sInfo.is3D {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene aim track: aim tracks cannot run in 2D scene %q", scene)
		return
	}
	targetRes := sInfo.resolve(tr.Target)
	if !targetRes.ok {
		c.reportMissingTarget(p, lineAt("tracks", tIdx, "target"), "cutscene aim target", tr.Target, scene, targetRes)
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		if cl.Target == "" {
			continue
		}
		cIdx := strconv.Itoa(ci)
		goalRes := sInfo.resolve(cl.Target)
		if !goalRes.ok {
			c.reportMissingTarget(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene aim target", cl.Target, scene, goalRes)
			continue
		}
		if !targetRes.ok {
			continue
		}
		if sInfo.isSelfOrDescendant(goalRes.canonical, targetRes.canonical) {
			c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene clip %q: aim target %q is the object or a descendant of %q", cutsceneClipName(cl, ci), cl.Target, tr.Target)
		}
	}
}

// checkIKTrack checks an ik track against its cutscene's scene: the scene is a version 4+ 3D scene, the named joints exist and form a direct-child chain, and every clip's target and poleTarget exist and are not part of the chain or below it.
func (c *checker) checkIKTrack(p, scene string, sInfo *sceneCutsceneInfo, tr *cutscene.Track, tIdx string, lineAt func(...string) int) {
	if sInfo.version < 4 {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene ik track: ik tracks require a version 4+ 3D scene, but %q is version %d", scene, sInfo.version)
		return
	}
	if !sInfo.is3D {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene ik track: ik tracks cannot run in 2D scene %q", scene)
		return
	}
	chainOK := true
	chain := tr.Chain
	if len(chain) == 0 {
		chain = []string{tr.Upper, tr.Lower, tr.End}
	}
	fields := make([]string, len(chain))
	if len(tr.Chain) == 0 {
		fields = []string{"upper", "lower", "end"}
	} else {
		for i := range fields {
			fields[i] = "chain[" + strconv.Itoa(i) + "]"
		}
	}
	resolved := make([]resolvedTarget, len(chain))
	for i, id := range chain {
		field := fields[i]
		lineField := []string{field}
		if len(tr.Chain) > 0 {
			lineField = []string{"chain", strconv.Itoa(i)}
		}
		res := sInfo.resolve(id)
		resolved[i] = res
		if !res.ok {
			c.reportMissingTarget(p, lineAt(append([]string{"tracks", tIdx}, lineField...)...), "cutscene ik "+field, id, scene, res)
			chainOK = false
		}
	}
	if chainOK {
		for i := 1; i < len(chain); i++ {
			if got := resolved[i].parent; got != resolved[i-1].canonical {
				lineField := []string{fields[i]}
				if len(tr.Chain) > 0 {
					lineField = []string{"chain", strconv.Itoa(i)}
				}
				c.problem(p, lineAt(append([]string{"tracks", tIdx}, lineField...)...), "cutscene ik %s %q: in scene %q it is not a child of %s %q", fields[i], chain[i], scene, fields[i-1], chain[i-1])
				chainOK = false
			}
		}
		if len(tr.Chain) == 0 {
			if sc := resolved[0].scale; !uniformScale3(sc) {
				c.problem(p, lineAt("tracks", tIdx, fields[0]), "cutscene ik upper %q: in scene %q it has non-uniform scale [%g, %g, %g]; an ik chain's upper joint must scale every axis alike", chain[0], scene, sc[0], sc[1], sc[2])
			}
		} else {
			// Every joint whose child is also turned (all but the last two) must scale alike, as cutscene.NewTimelinePlayer requires.
			for i, id := range chain[:len(chain)-2] {
				if sc := resolved[i].scale; !uniformScale3(sc) {
					c.problem(p, lineAt("tracks", tIdx, "chain", strconv.Itoa(i)), "cutscene ik chain[%d] %q: in scene %q it has non-uniform scale [%g, %g, %g]; every ik chain joint but the last two must scale every axis alike", i, id, scene, sc[0], sc[1], sc[2])
				}
			}
		}
	}
	rootField := "upper"
	if len(tr.Chain) > 0 {
		rootField = "root"
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		cIdx := strconv.Itoa(ci)
		for _, ref := range [...]struct{ field, label, id string }{{"target", "target", cl.Target}, {"poleTarget", "poleTarget", cl.PoleTarget}} {
			if ref.id == "" {
				continue
			}
			res := sInfo.resolve(ref.id)
			if !res.ok {
				c.reportMissingTarget(p, lineAt("tracks", tIdx, "clips", cIdx, ref.field), "cutscene ik "+ref.label, ref.id, scene, res)
				continue
			}
			if chainOK && sInfo.isSelfOrDescendant(res.canonical, resolved[0].canonical) {
				c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, ref.field), "cutscene clip %q: ik %s %q is part of the chain it poses (at or below %s %q)", cutsceneClipName(cl, ci), ref.label, ref.id, rootField, chain[0])
			}
		}
	}
}

// checkSplineIKTrack checks a splineik track against its cutscene's scene: the scene is a version 4+ 3D scene, every chain object exists and is the direct child of the one before, every joint but the tip scales every axis alike, and every clip's path is a Path3D object.
func (c *checker) checkSplineIKTrack(p, scene string, sInfo *sceneCutsceneInfo, tr *cutscene.Track, tIdx string, lineAt func(...string) int) {
	if sInfo.version < 4 {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene splineik track: splineik tracks require a version 4+ 3D scene, but %q is version %d", scene, sInfo.version)
		return
	}
	if !sInfo.is3D {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene splineik track: splineik tracks cannot run in 2D scene %q", scene)
		return
	}
	chainOK := true
	resolved := make([]resolvedTarget, len(tr.Chain))
	for k, id := range tr.Chain {
		res := sInfo.resolve(id)
		resolved[k] = res
		if !res.ok {
			c.reportMissingTarget(p, lineAt("tracks", tIdx, "chain", strconv.Itoa(k)), fmt.Sprintf("cutscene splineik chain[%d]", k), id, scene, res)
			chainOK = false
		}
	}
	if chainOK {
		for k := 1; k < len(tr.Chain); k++ {
			if got := resolved[k].parent; got != resolved[k-1].canonical {
				c.problem(p, lineAt("tracks", tIdx, "chain", strconv.Itoa(k)), "cutscene splineik chain[%d] %q: in scene %q it is not a child of chain[%d] %q", k, tr.Chain[k], scene, k-1, tr.Chain[k-1])
			}
		}
		for k, id := range tr.Chain[:len(tr.Chain)-1] {
			if sc := resolved[k].scale; !uniformScale3(sc) {
				c.problem(p, lineAt("tracks", tIdx, "chain", strconv.Itoa(k)), "cutscene splineik chain[%d] %q: in scene %q it has non-uniform scale [%g, %g, %g]; every splineik joint but the tip must scale every axis alike", k, id, scene, sc[0], sc[1], sc[2])
			}
		}
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		line := lineAt("tracks", tIdx, "clips", strconv.Itoa(ci), "path")
		obj, exists := sInfo.objects[cl.Path]
		if !exists {
			c.problem(p, line, "cutscene clip %q: path %q: scene %q has no object %q", cutsceneClipName(cl, ci), cl.Path, scene, cl.Path)
		} else if !obj.hasPath3D {
			c.problem(p, line, "cutscene clip %q: path %q in scene %q is not a Path3D object", cutsceneClipName(cl, ci), cl.Path, scene)
		}
	}
}

// checkParentTrack checks a parent track against its cutscene's scene: the scene is a version 4+ 3D scene, target and every clip's parent exist, and no clip's parent is target or a descendant of it.
func (c *checker) checkParentTrack(p, scene string, sInfo *sceneCutsceneInfo, tr *cutscene.Track, tIdx string, lineAt func(...string) int) {
	if sInfo.version < 4 {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene parent track: parent tracks require a version 4+ 3D scene, but %q is version %d", scene, sInfo.version)
		return
	}
	if !sInfo.is3D {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene parent track: parent tracks cannot run in 2D scene %q", scene)
		return
	}
	targetRes := sInfo.resolve(tr.Target)
	if !targetRes.ok {
		c.reportMissingTarget(p, lineAt("tracks", tIdx, "target"), "cutscene parent target", tr.Target, scene, targetRes)
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		cIdx := strconv.Itoa(ci)
		parentRes := sInfo.resolve(cl.Parent)
		if !parentRes.ok {
			c.reportMissingTarget(p, lineAt("tracks", tIdx, "clips", cIdx, "parent"), fmt.Sprintf("cutscene clip %q: parent", cutsceneClipName(cl, ci)), cl.Parent, scene, parentRes)
			continue
		}
		if !targetRes.ok {
			continue
		}
		if sInfo.isSelfOrDescendant(parentRes.canonical, targetRes.canonical) {
			c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "parent"), "cutscene clip %q: parent %q is target %q or a descendant of it (cycle)", cutsceneClipName(cl, ci), cl.Parent, tr.Target)
		}
	}
}

// checkParentTrackCycles checks for simultaneous cycles formed by two or more parent tracks together with the scene's authored hierarchy.
func (c *checker) checkParentTrackCycles(p string, doc cutscene.Cutscene, sInfo *sceneCutsceneInfo, lineAt func(...string) int) {
	var parentTrackIdx []int
	var times []time.Duration
	for ti := range doc.Tracks {
		tr := &doc.Tracks[ti]
		if tr.Kind != cutscene.TrackParent {
			continue
		}
		if !sInfo.resolve(tr.Target).ok {
			continue
		}
		parentTrackIdx = append(parentTrackIdx, ti)
		for ci := range tr.Clips {
			times = append(times, time.Duration(tr.Clips[ci].Start))
		}
	}
	if len(parentTrackIdx) < 2 {
		return
	}
	slices.Sort(times)
	times = slices.Compact(times)

	length := time.Duration(doc.Length)
	reported := make(map[[2]int]bool)
	for _, at := range times {
		dynamicParent := make(map[string]string)
		for _, ti := range parentTrackIdx {
			tr := &doc.Tracks[ti]
			targetCanon := sInfo.resolve(tr.Target).canonical
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				parentRes := sInfo.resolve(cl.Parent)
				if !parentRes.ok {
					continue
				}
				start := time.Duration(cl.Start)
				end := start + time.Duration(cl.Duration)
				if at < start {
					break
				}
				if at < end || (at == length && end == length) {
					// Skip direct authored cycles already reported by checkParentTrack.
					if sInfo.isSelfOrDescendant(parentRes.canonical, targetCanon) {
						break
					}
					seen := make(map[string]bool)
					for cur := parentRes.canonical; cur != "" && !seen[cur]; {
						if cur == targetCanon {
							key := [2]int{ti, ci}
							if !reported[key] {
								reported[key] = true
								c.problem(p, lineAt("tracks", strconv.Itoa(ti), "clips", strconv.Itoa(ci), "parent"), "cutscene clip %q: parent %q forms a cycle with target %q", cutsceneClipName(cl, ci), cl.Parent, tr.Target)
							}
							break
						}
						seen[cur] = true
						if dp, ok := dynamicParent[cur]; ok {
							cur = dp
						} else {
							cur = sInfo.parentOf(cur)
						}
					}
					dynamicParent[targetCanon] = parentRes.canonical
					break
				}
			}
		}
	}
}

// checkCopyTrack checks a copy track against its cutscene's scene: the scene is a version 4+ 3D scene, the constrained object and every clip's source exist, and no clip's source is the constrained object or one of its descendants.
func (c *checker) checkCopyTrack(p, scene string, sInfo *sceneCutsceneInfo, tr *cutscene.Track, tIdx string, lineAt func(...string) int) {
	if sInfo.version < 4 {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene copy track: copy tracks require a version 4+ 3D scene, but %q is version %d", scene, sInfo.version)
		return
	}
	if !sInfo.is3D {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene copy track: copy tracks cannot run in 2D scene %q", scene)
		return
	}
	targetRes := sInfo.resolve(tr.Target)
	if !targetRes.ok {
		c.reportMissingTarget(p, lineAt("tracks", tIdx, "target"), "cutscene copy target", tr.Target, scene, targetRes)
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		cIdx := strconv.Itoa(ci)
		srcRes := sInfo.resolve(cl.Target)
		if !srcRes.ok {
			c.reportMissingTarget(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene copy source", cl.Target, scene, srcRes)
			continue
		}
		if !targetRes.ok {
			continue
		}
		if sInfo.isSelfOrDescendant(srcRes.canonical, targetRes.canonical) {
			c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene clip %q: copy source %q is the constrained object %q or a descendant of it", cutsceneClipName(cl, ci), cl.Target, tr.Target)
		}
	}
}

// checkSimulationTrack checks a simulation track against its cutscene's scene: the scene is a version 4+ 3D scene, and warns when the scene has no body3d objects.
func (c *checker) checkSimulationTrack(p, scene string, sInfo *sceneCutsceneInfo, tIdx string, lineAt func(...string) int) {
	if sInfo.version < 4 {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene simulation track: simulation tracks require a version 4+ 3D scene, but %q is version %d", scene, sInfo.version)
		return
	}
	if !sInfo.is3D {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene simulation track: simulation tracks cannot run in 2D scene %q", scene)
		return
	}
	if !sInfo.hasBody3D {
		c.warning(p, lineAt("tracks", tIdx, "kind"), "cutscene simulation track: scene %q has no body3d objects", scene)
	}
}

// checkRagdollTrack checks a ragdoll track against its cutscene's scene: the scene is a version 4+ 3D scene and the target exists and carries a ragdoll3d component.
func (c *checker) checkRagdollTrack(p, scene string, sInfo *sceneCutsceneInfo, tr *cutscene.Track, tIdx string, lineAt func(...string) int) {
	if sInfo.version < 4 {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene ragdoll track: ragdoll tracks require a version 4+ 3D scene, but %q is version %d", scene, sInfo.version)
		return
	}
	if !sInfo.is3D {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene ragdoll track: ragdoll tracks cannot run in 2D scene %q", scene)
		return
	}
	res := sInfo.resolve(tr.Target)
	if !res.ok {
		c.reportMissingTarget(p, lineAt("tracks", tIdx, "target"), "cutscene ragdoll target", tr.Target, scene, res)
		return
	}
	if res.isModelNode || !res.obj.hasRagdoll3D {
		c.problem(p, lineAt("tracks", tIdx, "target"), "cutscene ragdoll target %q: object %q in scene %q has no ragdoll3d component", tr.Target, tr.Target, scene)
	}
}

// checkStretchTrack checks a stretch track against its cutscene's scene: the scene is a version 4+ 3D scene, object exists, and every clip's target exists and is not object or one of its descendants.
func (c *checker) checkStretchTrack(p, scene string, sInfo *sceneCutsceneInfo, tr *cutscene.Track, tIdx string, lineAt func(...string) int) {
	if sInfo.version < 4 {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene stretch track: stretch tracks require a version 4+ 3D scene, but %q is version %d", scene, sInfo.version)
		return
	}
	if !sInfo.is3D {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene stretch track: stretch tracks cannot run in 2D scene %q", scene)
		return
	}
	objRes := sInfo.resolve(tr.Object)
	if !objRes.ok {
		c.reportMissingTarget(p, lineAt("tracks", tIdx, "object"), "cutscene stretch object", tr.Object, scene, objRes)
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		if cl.Target == "" {
			continue
		}
		cIdx := strconv.Itoa(ci)
		goalRes := sInfo.resolve(cl.Target)
		if !goalRes.ok {
			c.reportMissingTarget(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene stretch target", cl.Target, scene, goalRes)
			continue
		}
		if !objRes.ok {
			continue
		}
		if sInfo.isSelfOrDescendant(goalRes.canonical, objRes.canonical) {
			c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene clip %q: stretch target %q is the object or a descendant of object %q", cutsceneClipName(cl, ci), cl.Target, tr.Object)
		}
	}
}

// uniformScale3 reports whether s scales every axis by the same amount, with the tolerance cutscene.NewTimelinePlayer uses for an ik track's upper joint.
func uniformScale3(s [3]float32) bool {
	const tol = 1e-4
	near := func(a, b float32) bool {
		d := math.Abs(float64(a - b))
		return d <= tol*math.Max(1, math.Max(math.Abs(float64(a)), math.Abs(float64(b))))
	}
	return near(s[0], s[1]) && near(s[1], s[2])
}

// checkNestedCutsceneCycle statically checks a control track's nested cutscene chain for non-timeline targets, cycles and excessive depth.
// done memoizes verified acyclic subgraphs by their maximum nested depth below targetPath so diamond DAGs run in O(V+E) time.
func (c *checker) checkNestedCutsceneCycle(originFile string, originLine int, proj, targetPath string, chain []string, depth int, done map[string]int) (int, bool) {
	if slices.Contains(chain, targetPath) {
		full := append(slices.Clone(chain), targetPath)
		c.problem(originFile, originLine, "nested cutscene cycle detected: %s", strings.Join(full, " -> "))
		return 0, false
	}
	if depth > cutscene.MaxNestingDepth {
		c.problem(originFile, originLine, "nested cutscene %q exceeds maximum nesting depth %d", targetPath, cutscene.MaxNestingDepth)
		return 0, false
	}
	if subDepth, cached := done[targetPath]; cached {
		if depth+subDepth > cutscene.MaxNestingDepth {
			c.problem(originFile, originLine, "nested cutscene %q exceeds maximum nesting depth %d", targetPath, cutscene.MaxNestingDepth)
			return 0, false
		}
		return subDepth, true
	}
	raw, err := fs.ReadFile(c.fsys, targetPath)
	if err != nil {
		return 0, true
	}
	doc, err := cutscene.Parse(raw)
	if err != nil {
		return 0, true
	}
	if doc.EffectiveKind() != cutscene.KindTimeline {
		c.problem(originFile, originLine, "nested cutscene %q must be a timeline cutscene, not video", targetPath)
		return 0, false
	}
	nextChain := append(slices.Clone(chain), targetPath)
	nextProj := c.projectRoot(path.Dir(targetPath))
	maxSub := 0
	allOK := true
	for ti := range doc.Tracks {
		tr := &doc.Tracks[ti]
		if tr.Kind != cutscene.TrackControl {
			continue
		}
		for ci := range tr.Clips {
			cl := &tr.Clips[ci]
			if cl.Cutscene == "" {
				continue
			}
			resolved, rerr := resolve(nextProj, cl.Cutscene)
			if rerr != nil {
				continue
			}
			childSub, ok := c.checkNestedCutsceneCycle(originFile, originLine, nextProj, resolved, nextChain, depth+1, done)
			if !ok {
				allOK = false
				continue
			}
			if childSub+1 > maxSub {
				maxSub = childSub + 1
			}
		}
	}
	if allOK {
		done[targetPath] = maxSub
	}
	return maxSub, allOK
}

// loadSceneCutsceneInfo returns version, 2D/3D kind and object metadata for the scene at scenePath (resolving inherited and instanced scenes), or nil if the scene does not parse or resolve (which checkScene reports on the scene itself).
func (c *checker) loadSceneCutsceneInfo(scenePath, proj string) *sceneCutsceneInfo {
	if info, ok := c.sceneInfo[scenePath]; ok {
		return info
	}
	data, err := fs.ReadFile(c.fsys, scenePath)
	if err != nil {
		c.sceneInfo[scenePath] = nil
		return nil
	}
	doc, err := sceneformat.Parse(data)
	if err != nil {
		c.sceneInfo[scenePath] = nil
		return nil
	}
	if doc.RefersToScenes() {
		projectFS := c.fsys
		if proj != "." {
			sub, err := fs.Sub(c.fsys, proj)
			if err != nil {
				c.sceneInfo[scenePath] = nil
				return nil
			}
			projectFS = sub
		}
		resolved, err := sceneformat.Resolve(doc, &sceneFiles{fsys: projectFS})
		if err != nil {
			c.sceneInfo[scenePath] = nil
			return nil
		}
		doc = resolved
	}
	objs := make(map[string]sceneObjInfo)
	hasBody3D := false
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, po *sceneformat.ObjectDoc) bool {
			if _, ok := o.Components[sceneformat.Body3DComponentName]; ok {
				hasBody3D = true
			}
			_, hasRagdoll := o.Components[sceneformat.Ragdoll3DComponentName]
			info := sceneObjInfo{
				hasCamera:    o.Camera != nil,
				hasPath3D:    o.Path3D != nil,
				modelPath:    o.Model,
				hasRagdoll3D: hasRagdoll,
			}
			if o.Model != "" && o.ModelMesh == "" {
				modelPath, resolveErr := resolve(proj, o.Model)
				if resolveErr != nil {
					modelPath = ""
				}
				if modelPath != "" {
					if model := c.loadModel(modelPath); model != nil {
						info.model = true
						info.modelNodes = buildModelNodeIndex(model, o.ModelNode)
						info.modelCameras = make(map[string]bool)
						info.modelCameraIDs = make(map[int]string)
						allowed := modelReachableNodes(model, o.ModelNode)
						for ni := range model.Nodes {
							n := &model.Nodes[ni]
							if allowed[ni] && n.Camera >= 0 && n.Camera < len(model.Cameras) {
								// Mirror scenemodel's modelCameraID: a name starting with '#' or containing '/' is written by index, so it cannot be read as another camera's index or as a child path.
								name := strings.TrimSpace(n.Name)
								named := name != "" && name[0] != '#' && !strings.Contains(name, "/")
								duplicate := false
								if named {
									for oi := range model.Nodes {
										if oi != ni && model.Nodes[oi].Camera >= 0 && strings.TrimSpace(model.Nodes[oi].Name) == name {
											duplicate = true
											break
										}
									}
									if !duplicate {
										info.modelCameras[name] = true
										info.modelCameraIDs[ni] = name
									}
								}
								if !named || duplicate {
									id := fmt.Sprintf("#%d", ni)
									info.modelCameras[id] = true
									info.modelCameraIDs[ni] = id
								}
							}
						}
					}
				}
			}
			if po != nil {
				info.parent = po.ID
			}
			info.scale = [3]float32{o.EffectiveScaleX(), o.EffectiveScaleY(), o.EffectiveScaleZ()}
			objs[o.ID] = info
			return true
		})
	}
	info := &sceneCutsceneInfo{
		version:   doc.Version,
		is3D:      cutscene.SceneIs3D(doc),
		hasBody3D: hasBody3D,
		objects:   objs,
	}
	c.sceneInfo[scenePath] = info
	return info
}

// l10nForProject discovers and caches all YAML localization string tables (l10n.ParseYAML) under project root proj.
func (c *checker) l10nForProject(proj string) *l10nIndex {
	if idx, ok := c.l10nByRoot[proj]; ok {
		return idx
	}
	idx := &l10nIndex{keys: make(map[string]bool)}
	c.l10nByRoot[proj] = idx
	for _, p := range c.otherYAMLs {
		if c.projectRoot(path.Dir(p)) != proj {
			continue
		}
		data, err := fs.ReadFile(c.fsys, p)
		if err != nil {
			continue
		}
		if !looksLikeL10nStringTable(data) {
			continue
		}
		tbl, err := l10n.ParseYAML(data)
		if err != nil {
			continue
		}
		idx.tables++
		for k := range tbl.Strings {
			idx.keys[k] = true
		}
		for k := range tbl.Plurals {
			idx.keys[k] = true
		}
	}
	return idx
}

func looksLikeL10nStringTable(data []byte) bool {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) == 0 {
		return false
	}
	m := root.Content[0]
	if m.Kind != yaml.MappingNode {
		return false
	}
	hasVersion, hasLocale := false, false
	for i := 0; i+1 < len(m.Content); i += 2 {
		switch m.Content[i].Value {
		case "version":
			hasVersion = true
		case "locale":
			hasLocale = true
		}
	}
	return hasVersion && hasLocale
}

// checkSpringTrack checks a spring track against its cutscene's scene, as cutscene.NewTimelinePlayer does: the scene is a version 4+ 3D scene, root, tip and every collider object exist, tip lies below root, every joint from root to the one before tip scales every axis alike, and no collider object is part of the chain.
func (c *checker) checkSpringTrack(p, scene string, sInfo *sceneCutsceneInfo, tr *cutscene.Track, tIdx string, lineAt func(...string) int) {
	if sInfo.version < 4 {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene spring track: spring tracks require a version 4+ 3D scene, but %q is version %d", scene, sInfo.version)
		return
	}
	if !sInfo.is3D {
		c.problem(p, lineAt("tracks", tIdx, "kind"), "cutscene spring track: spring tracks cannot run in 2D scene %q", scene)
		return
	}
	rootRes := sInfo.resolve(tr.Root)
	tipRes := sInfo.resolve(tr.Tip)
	chainOK := true
	if !rootRes.ok {
		c.reportMissingTarget(p, lineAt("tracks", tIdx, "root"), "cutscene spring root", tr.Root, scene, rootRes)
		chainOK = false
	}
	if !tipRes.ok {
		c.reportMissingTarget(p, lineAt("tracks", tIdx, "tip"), "cutscene spring tip", tr.Tip, scene, tipRes)
		chainOK = false
	}
	var colliders []cutscene.SpringCollider
	if tr.Spring != nil {
		colliders = tr.Spring.Colliders
	}
	colliderCanon := make([]string, len(colliders))
	for ci, col := range colliders {
		colRes := sInfo.resolve(col.Object)
		if !colRes.ok {
			c.reportMissingTarget(p, lineAt("tracks", tIdx, "spring", "colliders", strconv.Itoa(ci), "object"), "cutscene spring collider", col.Object, scene, colRes)
		} else {
			colliderCanon[ci] = colRes.canonical
		}
	}
	if !chainOK {
		return
	}
	// Walk up from tip to root through the scene and model node hierarchy; the chain is every node on the way.
	chain := []string{tipRes.canonical}
	for cur := tipRes.canonical; cur != rootRes.canonical; {
		parent := sInfo.parentOf(cur)
		if parent == "" || slices.Contains(chain, parent) {
			c.problem(p, lineAt("tracks", tIdx, "tip"), "cutscene spring tip %q: in scene %q it is not below root %q", tr.Tip, scene, tr.Root)
			return
		}
		chain = append(chain, parent)
		cur = parent
	}
	for _, cid := range chain[1:] {
		if sc := sInfo.scaleOf(cid); !uniformScale3(sc) {
			c.problem(p, lineAt("tracks", tIdx, "root"), "cutscene spring joint %q: in scene %q it has non-uniform scale [%g, %g, %g]; every spring joint from root to the one before tip must scale every axis alike", cid, scene, sc[0], sc[1], sc[2])
		}
	}
	for ci, col := range colliders {
		if colliderCanon[ci] != "" && slices.Contains(chain, colliderCanon[ci]) {
			c.problem(p, lineAt("tracks", tIdx, "spring", "colliders", strconv.Itoa(ci), "object"), "cutscene spring collider %q: it is part of the chain from root %q to tip %q", col.Object, tr.Root, tr.Tip)
		}
	}
}

// checkGLTFSourceClip checks a gltfClip clip that plays an animation from another model, as cutscene.NewTimelinePlayer does: gltfSource loads and has the animation gltfClip names, both bone maps exist and decode, and, when the target's model (targetModel, relative to proj, or "" when unknown) loads, anim3d.Retarget accepts the maps for both skeletons. lineOf returns the line of a clip field.
func (c *checker) checkGLTFSourceClip(p, proj string, cl *cutscene.Clip, targetModel string, lineOf func(field string) int) {
	var src *gltf.Document
	if srcPath, ok := c.fileRef(p, lineOf("gltfSource"), proj, cl.GLTFSource, "cutscene gltfSource"); ok {
		src = c.loadModel(srcPath)
	}
	animIdx := -1
	if src != nil {
		var names []string
		for i, a := range src.Animations {
			if a.Name == cl.GLTFClip && animIdx < 0 {
				animIdx = i
			}
			if a.Name != "" {
				names = append(names, strconv.Quote(a.Name))
			}
		}
		if animIdx < 0 {
			c.problem(p, lineOf("gltfClip"), "cutscene gltfClip %q: gltfSource %q has no animation of that name (it has %s)", cl.GLTFClip, cl.GLTFSource, cmp.Or(strings.Join(names, ", "), "none"))
		}
	}
	var maps [2]*anim3d.BoneMap
	fields := [2]string{"sourceBoneMap", "boneMap"}
	for i, ref := range [2]string{cl.SourceBoneMap, cl.BoneMap} {
		mp, ok := c.fileRef(p, lineOf(fields[i]), proj, ref, "cutscene "+fields[i])
		if !ok {
			continue
		}
		data, err := fs.ReadFile(c.fsys, mp)
		if err != nil {
			c.problem(p, lineOf(fields[i]), "cutscene %s %q: %v", fields[i], ref, err)
			continue
		}
		m, err := anim3d.DecodeBoneMap(data)
		if err != nil {
			if le, ok := loaderr.As(err); ok {
				c.problemAt(mp, le.Line, le.Column, "%s", le.Problem)
			} else {
				c.problem(mp, 0, "%v", err)
			}
			continue
		}
		maps[i] = &m
	}
	if animIdx < 0 || maps[0] == nil || maps[1] == nil || targetModel == "" {
		return
	}
	dstPath, err := resolve(proj, targetModel)
	if err != nil {
		return
	}
	dst := c.loadModel(dstPath)
	if dst == nil {
		return
	}
	clip, err := anim3d.ClipFromGLTF(src, animIdx)
	if err != nil {
		c.problem(p, lineOf("gltfClip"), "cutscene gltfClip %q: %v", cl.GLTFClip, err)
		return
	}
	srcRig, err := anim3d.NewRig(src, 0)
	if err != nil {
		c.problem(p, lineOf("gltfSource"), "cutscene gltfSource %q: %v", cl.GLTFSource, err)
		return
	}
	dstRig, err := anim3d.NewRig(dst, 0)
	if err != nil {
		c.problem(p, lineOf("boneMap"), "cutscene boneMap: target model %q: %v", targetModel, err)
		return
	}
	if _, err := anim3d.Retarget(clip, srcRig, dstRig, maps[0], maps[1], anim3d.RetargetOptions{}); err != nil {
		field := "boneMap"
		if errors.Is(err, anim3d.ErrSourceBoneMap) {
			field = "sourceBoneMap"
		}
		c.problem(p, lineOf(field), "cutscene gltfClip %q: %v", cl.GLTFClip, err)
	}
}
