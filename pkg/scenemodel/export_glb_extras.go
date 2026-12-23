package scenemodel

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// GLBScene is one glTF scene [ExportOptions.Scenes] writes.
type GLBScene struct {
	// Name is written to the glTF scene's name field.
	Name string
	// Nodes are the nodes of the Built exported as the scene's root nodes, each with the part of its subtree the export keeps, in order. A node that exports nothing, such as a hidden one, adds no root.
	Nodes []*scene3d.Node
	// Extras, when not empty, is written as the glTF scene's extras, which gltf.Load reads into gltf.Scene.Extras, and must be valid JSON; JSON null writes no extras.
	Extras json.RawMessage
}

// writesExtras reports that raw, extras from the caller or the Built, holds a value ExportGLB writes: empty extras and JSON null write none, so the glTF object carries no "extras": null.
func writesExtras(raw []byte) bool {
	return len(raw) > 0 && !bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// exportExtras returns the extras written for the glTF object what: user, which must be valid JSON, with the keys of generated, the extras ExportGLB writes for the object on its own (nil, or a value marshaling to a JSON object or null), set over it. User must be a JSON object when generated has keys.
func exportExtras(what string, user json.RawMessage, generated any) (json.RawMessage, error) {
	if !json.Valid(user) {
		return nil, fmt.Errorf("scenemodel: %s extras are not valid JSON", what)
	}
	var gen map[string]json.RawMessage
	if generated != nil {
		data, err := json.Marshal(generated)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: %s extras: %w", what, err)
		}
		if err := json.Unmarshal(data, &gen); err != nil {
			return nil, fmt.Errorf("scenemodel: %s extras: %w", what, err)
		}
	}
	if len(gen) == 0 {
		return slices.Clone(user), nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(user, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("scenemodel: %s extras must be a JSON object to hold %v", what, slices.Sorted(maps.Keys(gen)))
	}
	maps.Copy(obj, gen)
	data, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: %s extras: %w", what, err)
	}
	return data, nil
}

// sceneExportRoots checks opts.Scenes and opts.DefaultScene and returns the scenes' nodes in order, each once, as the export roots, or nil without Scenes.
func (e *glbExporter) sceneExportRoots() ([]*scene3d.Node, error) {
	scenes := e.opts.Scenes
	if len(scenes) == 0 {
		if e.opts.DefaultScene != 0 {
			return nil, fmt.Errorf("scenemodel: ExportOptions.DefaultScene %d needs ExportOptions.Scenes", e.opts.DefaultScene)
		}
		return nil, nil
	}
	if e.keepLayerTree {
		return nil, errors.New("scenemodel: ExportOptions.Scenes cannot be combined with EncodeGLB's layer tree")
	}
	if e.opts.DefaultScene < 0 || e.opts.DefaultScene >= len(scenes) {
		return nil, fmt.Errorf("scenemodel: ExportOptions.DefaultScene %d is out of range for %d scenes", e.opts.DefaultScene, len(scenes))
	}
	roots := []*scene3d.Node{}
	listed := make(map[*scene3d.Node]bool)
	for si, s := range scenes {
		if len(s.Extras) > 0 && !json.Valid(s.Extras) {
			return nil, fmt.Errorf("scenemodel: scene %d (%q) extras are not valid JSON", si, s.Name)
		}
		inScene := make(map[*scene3d.Node]bool, len(s.Nodes))
		for ni, n := range s.Nodes {
			if n == nil {
				return nil, fmt.Errorf("scenemodel: scene %d (%q) node %d is nil", si, s.Name, ni)
			}
			if inScene[n] {
				return nil, fmt.Errorf("scenemodel: scene %d (%q) lists node %q twice", si, s.Name, n.Name)
			}
			inScene[n] = true
			if !listed[n] {
				listed[n] = true
				roots = append(roots, n)
			}
		}
	}
	for _, n := range roots {
		if hasAncestorIn(n, listed) {
			return nil, fmt.Errorf("scenemodel: scene node %q is under another scene node", n.Name)
		}
	}
	e.sceneRoots = make(map[*scene3d.Node][]int, len(roots))
	for _, n := range roots {
		e.sceneRoots[n] = nil
	}
	return roots, nil
}

// recordRootSource records, when the export writes Scenes and r is a scene node, the glTF root nodes added to e.rootNodes from index start on as the roots exported for r.
func (e *glbExporter) recordRootSource(r *scene3d.Node, start int) {
	if _, ok := e.sceneRoots[r]; ok {
		e.sceneRoots[r] = slices.Clone(e.rootNodes[start:])
	}
}

// exportScenes returns the glTF scenes the export writes: the single scene "Scene" holding every root node without opts.Scenes, otherwise one per entry holding the root nodes exported for its nodes, in their order, followed by those exported for no scene node, in export order.
func (e *glbExporter) exportScenes() []exportGLTFScene {
	if len(e.opts.Scenes) == 0 {
		return []exportGLTFScene{{Name: "Scene", Nodes: e.rootNodes}}
	}
	fromScene := make(map[int]bool, len(e.rootNodes))
	for _, idxs := range e.sceneRoots {
		for _, idx := range idxs {
			fromScene[idx] = true
		}
	}
	var shared []int
	for _, idx := range e.rootNodes {
		if !fromScene[idx] {
			shared = append(shared, idx)
		}
	}
	out := make([]exportGLTFScene, len(e.opts.Scenes))
	for si, s := range e.opts.Scenes {
		gs := exportGLTFScene{Name: s.Name}
		if writesExtras(s.Extras) {
			gs.Extras = s.Extras
		}
		for _, n := range s.Nodes {
			gs.Nodes = append(gs.Nodes, e.sceneRoots[n]...)
		}
		gs.Nodes = append(gs.Nodes, shared...)
		out[si] = gs
	}
	return out
}

// checkSceneSkins returns an error when a scene written for opts.Scenes holds a skinned node whose skin has a joint outside that scene, as when the joints sit under a node only another scene lists: glTF 2.0 requires the common ancestor of a skin's joints to belong to every scene holding a node that uses the skin, and the Khronos glTF-Validator reports NODE_SKIN_NO_SCENE otherwise.
func (e *glbExporter) checkSceneSkins() error {
	if len(e.opts.Scenes) == 0 {
		return nil
	}
	for si, gs := range e.exportScenes() {
		in := make(map[int]bool, len(e.nodes))
		var mark func(i int)
		mark = func(i int) {
			if in[i] {
				return
			}
			in[i] = true
			for _, c := range e.nodes[i].Children {
				mark(c)
			}
		}
		for _, r := range gs.Nodes {
			mark(r)
		}
		for i, gn := range e.nodes {
			if !in[i] || gn.Skin == nil {
				continue
			}
			skin := e.skins[*gn.Skin]
			for _, j := range skin.Joints {
				if !in[j] {
					return fmt.Errorf("scenemodel: scene %d (%q) holds skinned node %q, but joint %q of its skin %q is not in the scene; list the scene node holding the joints in this scene too", si, gs.Name, gn.Name, e.nodes[j].Name, skin.Name)
				}
			}
		}
	}
	return nil
}
