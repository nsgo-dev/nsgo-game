package assetcheck

import (
	"fmt"
	"io/fs"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/l10n"
	"github.com/nsgo-dev/game/pkg/loaderr"
	"github.com/nsgo-dev/game/pkg/particles"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"go.yaml.in/yaml/v3"
)

type l10nIndex struct {
	tables int
	keys   map[string]bool
}

type sceneObjInfo struct {
	hasCamera    bool
	modelCameras map[string]bool
	model        bool
	hasPath3D    bool
	modelPath    string
	hasRagdoll3D bool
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
				if _, ok := sInfo.objects[tr.Target]; !ok {
					c.problem(p, lineAt("tracks", tIdx, "target"), "cutscene actor target %q: scene %q has no object %q", tr.Target, doc.Scene, tr.Target)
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
					obj, exists := sInfo.objects[cl.Target]
					if !exists && cl.Action == cutscene.ActionUseCamera && sInfo.hasModelCamera(cl.Target) {
						exists = true
						obj = sceneObjInfo{hasCamera: true}
					}
					if !exists {
						c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene camera target %q: scene %q has no object %q", cl.Target, doc.Scene, cl.Target)
					} else if cl.Action == cutscene.ActionUseCamera && !obj.hasCamera {
						c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene clip %q: useCamera target %q in scene %q is not a 3D camera object", cutsceneClipName(cl, ci), cl.Target, doc.Scene)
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
				if _, ok := sInfo.objects[tr.Target]; !ok {
					c.problem(p, lineAt("tracks", tIdx, "target"), "cutscene activation target %q: scene %q has no object %q", tr.Target, doc.Scene, tr.Target)
				}
			}
		case cutscene.TrackAnimation:
			var animObj sceneObjInfo
			animObjExists := false
			if sInfo != nil {
				animObj, animObjExists = sInfo.objects[tr.Target]
				if !animObjExists {
					c.problem(p, lineAt("tracks", tIdx, "target"), "cutscene animation target %q: scene %q has no object %q", tr.Target, doc.Scene, tr.Target)
				}
			}
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				cIdx := strconv.Itoa(ci)
				if cl.GLTFClip != "" {
					if animObjExists && animObj.modelPath == "" {
						c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "gltfClip"), "cutscene gltfClip %q: target %q in scene %q is not a model object", cl.GLTFClip, tr.Target, doc.Scene)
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
										if _, exists := sInfo.objects[atr.Target]; !exists {
											c.problem(p, line, "cutscene animation %q target %q: scene %q has no object %q", cl.Animation, atr.Target, doc.Scene, atr.Target)
										}
									}
								}
							}
						}
					}
				}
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
				if _, ok := sInfo.objects[tr.Target]; !ok {
					c.problem(p, lineAt("tracks", tIdx, "target"), "cutscene control target %q: scene %q has no object %q", tr.Target, doc.Scene, tr.Target)
				}
			}
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				cIdx := strconv.Itoa(ci)
				if cl.Target != "" && sInfo != nil {
					if _, ok := sInfo.objects[cl.Target]; !ok {
						c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene control target %q: scene %q has no object %q", cl.Target, doc.Scene, cl.Target)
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
						if raw, rerr := fs.ReadFile(c.fsys, partPath); rerr == nil {
							if _, perr := particles.UnmarshalConfigYAML(raw); perr != nil {
								c.problem(p, line, "cutscene particles %q: %v", cl.Particles, perr)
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
						if raw, rerr := fs.ReadFile(c.fsys, partPath); rerr == nil {
							if _, perr := particles.UnmarshalConfig3DYAML(raw); perr != nil {
								c.problem(p, line, "cutscene particles3d %q: %v", cl.Particles3D, perr)
							}
						}
					}
				}
			}
		default:
			if !cutscene.IsBuiltinTrackKind(tr.Kind) && tr.Target != "" && sInfo != nil {
				if _, ok := sInfo.objects[tr.Target]; !ok {
					c.problem(p, lineAt("tracks", tIdx, "target"), "cutscene %s target %q: scene %q has no object %q", tr.Kind, tr.Target, doc.Scene, tr.Target)
				}
			}
		}
	}
	if sInfo != nil && sInfo.version >= 4 && sInfo.is3D {
		c.checkParentTrackCycles(p, doc, sInfo, lineAt)
	}
	if sInfo != nil {
		c.checkDriverTracks(p, data, doc, sInfo)
	}
}

// checkDriverTracks binds the cutscene's driver tracks against its scene as cutscene.NewTimelinePlayer does (objects named by target, expr and vars, a number-valued expression and no dependency cycle) and reports the first problem at its field.
func (c *checker) checkDriverTracks(p string, data []byte, doc cutscene.Cutscene, sInfo *sceneCutsceneInfo) {
	err := cutscene.CheckDriverTracks(doc, func(id string) bool {
		_, ok := sInfo.objects[id]
		return ok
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

// checkIKTrack checks an ik track against its cutscene's scene: the scene is a version 4+ 3D scene, the named joints exist and form a direct-child chain, and every clip's target exists and is not part of the chain or below it.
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
	for i, id := range chain {
		field := fields[i]
		lineField := []string{field}
		if len(tr.Chain) > 0 {
			lineField = []string{"chain", strconv.Itoa(i)}
		}
		if _, ok := sInfo.objects[id]; !ok {
			c.problem(p, lineAt(append([]string{"tracks", tIdx}, lineField...)...), "cutscene ik %s %q: scene %q has no object %q", field, id, scene, id)
			chainOK = false
		}
	}
	if chainOK {
		for i := 1; i < len(chain); i++ {
			if got := sInfo.objects[chain[i]].parent; got != chain[i-1] {
				lineField := []string{fields[i]}
				if len(tr.Chain) > 0 {
					lineField = []string{"chain", strconv.Itoa(i)}
				}
				c.problem(p, lineAt(append([]string{"tracks", tIdx}, lineField...)...), "cutscene ik %s %q: in scene %q it is not a child of %s %q", fields[i], chain[i], scene, fields[i-1], chain[i-1])
				chainOK = false
			}
		}
		if len(tr.Chain) == 0 {
			if sc := sInfo.objects[chain[0]].scale; !uniformScale3(sc) {
				c.problem(p, lineAt("tracks", tIdx, fields[0]), "cutscene ik upper %q: in scene %q it has non-uniform scale [%g, %g, %g]; an ik chain's upper joint must scale every axis alike", chain[0], scene, sc[0], sc[1], sc[2])
			}
		} else {
			// Every joint whose child is also turned (all but the last two) must scale alike, as cutscene.NewTimelinePlayer requires.
			for i, id := range chain[:len(chain)-2] {
				if sc := sInfo.objects[id].scale; !uniformScale3(sc) {
					c.problem(p, lineAt("tracks", tIdx, "chain", strconv.Itoa(i)), "cutscene ik chain[%d] %q: in scene %q it has non-uniform scale [%g, %g, %g]; every ik chain joint but the last two must scale every axis alike", i, id, scene, sc[0], sc[1], sc[2])
				}
			}
		}
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		if cl.Target == "" {
			continue
		}
		cIdx := strconv.Itoa(ci)
		if _, ok := sInfo.objects[cl.Target]; !ok {
			c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene ik target %q: scene %q has no object %q", cl.Target, scene, cl.Target)
			continue
		}
		if !chainOK {
			continue
		}
		seen := make(map[string]bool)
		for id := cl.Target; id != "" && !seen[id]; id = sInfo.objects[id].parent {
			seen[id] = true
			if id == chain[0] {
				if len(tr.Chain) == 0 {
					c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene clip %q: ik target %q is part of the chain it poses (at or below upper %q)", cutsceneClipName(cl, ci), cl.Target, chain[0])
				} else {
					c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene clip %q: ik target %q is part of the chain it poses (at or below root %q)", cutsceneClipName(cl, ci), cl.Target, chain[0])
				}
				break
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
	for k, id := range tr.Chain {
		if _, ok := sInfo.objects[id]; !ok {
			c.problem(p, lineAt("tracks", tIdx, "chain", strconv.Itoa(k)), "cutscene splineik chain[%d] %q: scene %q has no object %q", k, id, scene, id)
			chainOK = false
		}
	}
	if chainOK {
		for k := 1; k < len(tr.Chain); k++ {
			if got := sInfo.objects[tr.Chain[k]].parent; got != tr.Chain[k-1] {
				c.problem(p, lineAt("tracks", tIdx, "chain", strconv.Itoa(k)), "cutscene splineik chain[%d] %q: in scene %q it is not a child of chain[%d] %q", k, tr.Chain[k], scene, k-1, tr.Chain[k-1])
			}
		}
		for k, id := range tr.Chain[:len(tr.Chain)-1] {
			if sc := sInfo.objects[id].scale; !uniformScale3(sc) {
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
	_, targetExists := sInfo.objects[tr.Target]
	if !targetExists {
		c.problem(p, lineAt("tracks", tIdx, "target"), "cutscene parent target %q: scene %q has no object %q", tr.Target, scene, tr.Target)
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		cIdx := strconv.Itoa(ci)
		if _, ok := sInfo.objects[cl.Parent]; !ok {
			c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "parent"), "cutscene clip %q: parent %q: scene %q has no object %q", cutsceneClipName(cl, ci), cl.Parent, scene, cl.Parent)
			continue
		}
		if !targetExists {
			continue
		}
		seen := make(map[string]bool)
		for id := cl.Parent; id != "" && !seen[id]; id = sInfo.objects[id].parent {
			seen[id] = true
			if id == tr.Target {
				c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "parent"), "cutscene clip %q: parent %q is target %q or a descendant of it (cycle)", cutsceneClipName(cl, ci), cl.Parent, tr.Target)
				break
			}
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
		if _, ok := sInfo.objects[tr.Target]; !ok {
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
			for ci := range tr.Clips {
				cl := &tr.Clips[ci]
				if _, ok := sInfo.objects[cl.Parent]; !ok {
					continue
				}
				start := time.Duration(cl.Start)
				end := start + time.Duration(cl.Duration)
				if at < start {
					break
				}
				if at < end || (at == length && end == length) {
					// Skip direct authored cycles already reported by checkParentTrack.
					direct := false
					seenAuth := make(map[string]bool)
					for id := cl.Parent; id != "" && !seenAuth[id]; id = sInfo.objects[id].parent {
						seenAuth[id] = true
						if id == tr.Target {
							direct = true
							break
						}
					}
					if direct {
						break
					}
					seen := make(map[string]bool)
					for cur := cl.Parent; cur != "" && !seen[cur]; {
						if cur == tr.Target {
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
							cur = sInfo.objects[cur].parent
						}
					}
					dynamicParent[tr.Target] = cl.Parent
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
	_, targetOK := sInfo.objects[tr.Target]
	if !targetOK {
		c.problem(p, lineAt("tracks", tIdx, "target"), "cutscene copy target %q: scene %q has no object %q", tr.Target, scene, tr.Target)
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		cIdx := strconv.Itoa(ci)
		if _, ok := sInfo.objects[cl.Target]; !ok {
			c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene copy source %q: scene %q has no object %q", cl.Target, scene, cl.Target)
			continue
		}
		if !targetOK {
			continue
		}
		seen := make(map[string]bool)
		for id := cl.Target; id != "" && !seen[id]; id = sInfo.objects[id].parent {
			seen[id] = true
			if id == tr.Target {
				c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene clip %q: copy source %q is the constrained object %q or a descendant of it", cutsceneClipName(cl, ci), cl.Target, tr.Target)
				break
			}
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
	obj, ok := sInfo.objects[tr.Target]
	if !ok {
		c.problem(p, lineAt("tracks", tIdx, "target"), "cutscene ragdoll target %q: scene %q has no object %q", tr.Target, scene, tr.Target)
		return
	}
	if !obj.hasRagdoll3D {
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
	objOK := true
	if _, ok := sInfo.objects[tr.Object]; !ok {
		c.problem(p, lineAt("tracks", tIdx, "object"), "cutscene stretch object %q: scene %q has no object %q", tr.Object, scene, tr.Object)
		objOK = false
	}
	for ci := range tr.Clips {
		cl := &tr.Clips[ci]
		if cl.Target == "" {
			continue
		}
		cIdx := strconv.Itoa(ci)
		if _, ok := sInfo.objects[cl.Target]; !ok {
			c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene stretch target %q: scene %q has no object %q", cl.Target, scene, cl.Target)
			continue
		}
		if !objOK {
			continue
		}
		seen := make(map[string]bool)
		for id := cl.Target; id != "" && !seen[id]; id = sInfo.objects[id].parent {
			seen[id] = true
			if id == tr.Object {
				c.problem(p, lineAt("tracks", tIdx, "clips", cIdx, "target"), "cutscene clip %q: stretch target %q is the object or a descendant of object %q", cutsceneClipName(cl, ci), cl.Target, tr.Object)
				break
			}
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
						info.modelCameras = make(map[string]bool)
						allowed := modelReachableNodes(model, o.ModelNode)
						for ni := range model.Nodes {
							n := &model.Nodes[ni]
							if allowed[ni] && n.Camera >= 0 && n.Camera < len(model.Cameras) {
								name := strings.TrimSpace(n.Name)
								duplicate := false
								if name != "" {
									for oi := range model.Nodes {
										if oi != ni && model.Nodes[oi].Camera >= 0 && strings.TrimSpace(model.Nodes[oi].Name) == name {
											duplicate = true
											break
										}
									}
									if !duplicate {
										info.modelCameras[name] = true
									}
								}
								if name == "" || duplicate {
									info.modelCameras[fmt.Sprintf("#%d", ni)] = true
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
	chainOK := true
	for _, f := range []struct{ field, id string }{{"root", tr.Root}, {"tip", tr.Tip}} {
		if _, ok := sInfo.objects[f.id]; !ok {
			c.problem(p, lineAt("tracks", tIdx, f.field), "cutscene spring %s %q: scene %q has no object %q", f.field, f.id, scene, f.id)
			chainOK = false
		}
	}
	var colliders []cutscene.SpringCollider
	if tr.Spring != nil {
		colliders = tr.Spring.Colliders
	}
	for ci, col := range colliders {
		if _, ok := sInfo.objects[col.Object]; !ok {
			c.problem(p, lineAt("tracks", tIdx, "spring", "colliders", strconv.Itoa(ci), "object"), "cutscene spring collider %q: scene %q has no object %q", col.Object, scene, col.Object)
		}
	}
	if !chainOK {
		return
	}
	// Walk up from tip to root through the scene hierarchy; the chain is every object on the way.
	chain := []string{tr.Tip}
	for cur := tr.Tip; cur != tr.Root; {
		parent := sInfo.objects[cur].parent
		if parent == "" || slices.Contains(chain, parent) {
			c.problem(p, lineAt("tracks", tIdx, "tip"), "cutscene spring tip %q: in scene %q it is not below root %q", tr.Tip, scene, tr.Root)
			return
		}
		chain = append(chain, parent)
		cur = parent
	}
	for _, id := range chain[1:] {
		if sc := sInfo.objects[id].scale; !uniformScale3(sc) {
			c.problem(p, lineAt("tracks", tIdx, "root"), "cutscene spring joint %q: in scene %q it has non-uniform scale [%g, %g, %g]; every spring joint from root to the one before tip must scale every axis alike", id, scene, sc[0], sc[1], sc[2])
		}
	}
	for ci, col := range colliders {
		if slices.Contains(chain, col.Object) {
			c.problem(p, lineAt("tracks", tIdx, "spring", "colliders", strconv.Itoa(ci), "object"), "cutscene spring collider %q: it is part of the chain from root %q to tip %q", col.Object, tr.Root, tr.Tip)
		}
	}
}
