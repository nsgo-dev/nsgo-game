package assetcheck

import (
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// tilePhysicsUse is an object's component that reads the tile shapes of the tileset physics layer name out of tilemaps of its scene.
type tilePhysicsUse struct {
	object, component, name string
}

// tilePhysicsFault is a tilePhysicsUse whose name is a physics layer of no tileset of the tilemaps it reads: those of the scene layers named layers, whose tilesets have the physics layers declared.
type tilePhysicsFault struct {
	tilePhysicsUse
	layers, declared []string
}

// mapPhysicsLayers is what a map or YAML tileset file declares: the names of its tilesets' physics layers, with ok false when it does not load.
type mapPhysicsLayers struct {
	names []string
	ok    bool
}

// checkTilePhysicsLayers warns of every occluder2d and navregion2d of resolved, the scene doc resolves to (doc itself when it refers to no other scene), whose physicsLayer none of the tilesets it reads has. A fault an inherited scene or a sub-level holds unchanged is left to the check of that file; any other that doc does not write itself is reported at what brings it.
func (s *sceneCheck) checkTilePhysicsLayers(doc, resolved *sceneformat.SceneDoc, files *sceneFiles) {
	faults := s.tilePhysicsFaults(resolved, s.subLevelFiles[s.path])
	if len(faults) == 0 {
		return
	}
	own := make(map[string][]string)
	var walk func(objs []sceneformat.ObjectDoc, steps []string)
	walk = func(objs []sceneformat.ObjectDoc, steps []string) {
		for j := range objs {
			op := append(slices.Clip(steps), strconv.Itoa(j))
			own[objs[j].ID] = op
			walk(objs[j].Children, append(slices.Clip(op), "children"))
		}
	}
	for li := range doc.Layers {
		walk(doc.Layers[li].Objects, []string{"layers", strconv.Itoa(li), "objects"})
	}
	// sources are the scenes whose objects doc takes over under their own IDs, with the steps to the field that names each.
	type source struct {
		steps  []string
		ids    map[string]bool
		faults []tilePhysicsFault
	}
	var sources []source
	addSource := func(ref string, steps ...string) {
		if ref == "" {
			return
		}
		src, err := files.Scene(ref)
		if err != nil {
			return
		}
		if src, err = sceneformat.Resolve(src, files); err != nil {
			return
		}
		ids := make(map[string]bool)
		for li := range src.Layers {
			sceneformat.WalkObjects(src.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
				ids[o.ID] = true
				return true
			})
		}
		sources = append(sources, source{steps, ids, s.tilePhysicsFaults(src, s.subLevelFiles[path.Join(s.project, ref)])})
	}
	addSource(doc.Inherits, "inherits")
	for i := range doc.DataLayers {
		addSource(doc.DataLayers[i].File, "dataLayers", strconv.Itoa(i), "file")
	}
	overrides := s.overrides(doc)

	for _, f := range faults {
		at, written := own[f.object]
		if !written && slices.ContainsFunc(sources, func(src source) bool {
			return slices.ContainsFunc(src.faults, func(g tilePhysicsFault) bool { return g.tilePhysicsUse == f.tilePhysicsUse })
		}) {
			continue
		}
		if !written {
			i := slices.IndexFunc(overrides, func(ov objectOverride) bool {
				_, sets := ov.components[f.component]
				return ov.id == f.object && sets
			})
			if i >= 0 {
				at, written = overrides[i].steps, true
			}
		}
		object := f.object
		if written {
			at = append(slices.Clip(at), "components", f.component, "physicsLayer")
		} else {
			object = ""
			for _, src := range sources {
				if src.ids[f.object] {
					at = src.steps
				}
			}
			// The deepest instance whose ID prefixes the object's is the one whose scene holds it.
			walkInstances(doc, func(o *sceneformat.ObjectDoc, steps []string) {
				if strings.HasPrefix(f.object, o.ID+"/") && len(o.ID) > len(object) {
					at, object = append(slices.Clip(steps), "scene"), o.ID
				}
			})
		}
		line, col := s.pos(at...)
		s.report.Warnings = append(s.report.Warnings, Problem{File: s.path, Line: line, Column: col, Object: object, Message: f.message()})
	}
}

// message says what f is and what it does to the game.
func (f tilePhysicsFault) message() string {
	where := "layer " + strconv.Quote(f.layers[0]) + "'s tilemap"
	if len(f.layers) > 1 {
		where = "the tilemaps of layers " + quoteList(f.layers)
	}
	have := "none"
	if len(f.declared) > 0 {
		have = quoteList(f.declared)
	}
	effect := "no tile casts a shadow for it"
	if f.component == sceneformat.NavRegion2DComponentName {
		effect = "it cuts no tile out of the navigation mesh"
	}
	return fmt.Sprintf("object %q component %q field \"physicsLayer\": no tileset of %s has a physics layer %q (they have %s), so %s", f.object, f.component, where, f.name, have, effect)
}

// quoteList returns ss quoted and separated by commas.
func quoteList(ss []string) string {
	quoted := make([]string, len(ss))
	for i, v := range ss {
		quoted[i] = strconv.Quote(v)
	}
	return strings.Join(quoted, ", ")
}

// tilePhysicsFaults returns the faults of doc, a scene that refers to no other. subLevel leaves out the components that read every tilemap of the scene, since the scene that composes a sub-level adds its own.
func (s *sceneCheck) tilePhysicsFaults(doc *sceneformat.SceneDoc, subLevel bool) []tilePhysicsFault {
	var out []tilePhysicsFault
	for li := range doc.Layers {
		l := &doc.Layers[li]
		add := func(object, component, name, layer string) {
			if name == "" {
				return
			}
			targets, every := tilePhysicsTargets(doc, l, layer)
			if len(targets) == 0 || every && subLevel {
				return
			}
			f := tilePhysicsFault{tilePhysicsUse: tilePhysicsUse{object, component, name}}
			for _, target := range targets {
				declared := s.tilemapPhysicsLayers(layerTilemap(doc, target))
				if !declared.ok || slices.Contains(declared.names, name) {
					return
				}
				f.layers = append(f.layers, target.Name)
				for _, n := range declared.names {
					if !slices.Contains(f.declared, n) {
						f.declared = append(f.declared, n)
					}
				}
			}
			out = append(out, f)
		}
		sceneformat.WalkObjects(l.Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			// A component that does not extract has a fault of its own, which the scene format reports.
			if occ, ok, err := sceneformat.ExtractOccluder2D(o, nil); err == nil && ok && occ.Shape == "tilemap" {
				add(o.ID, sceneformat.Occluder2DComponentName, occ.PhysicsLayer, occ.Layer)
			}
			if nav, ok, err := sceneformat.ExtractNavRegion2D(o, nil); err == nil && ok && nav.SubtractTileCollision {
				add(o.ID, sceneformat.NavRegion2DComponentName, nav.PhysicsLayer, nav.TileLayer)
			}
			return true
		})
	}
	return out
}

// tilePhysicsTargets returns the layers of doc whose tilemaps a component of an object on own reads, chosen as sceneformat chooses them: the one it names, else own when it has a tilemap, else, with every set, each visible world-space one.
func tilePhysicsTargets(doc *sceneformat.SceneDoc, own *sceneformat.LayerDoc, name string) (targets []*sceneformat.LayerDoc, every bool) {
	if name != "" {
		i := slices.IndexFunc(doc.Layers, func(l sceneformat.LayerDoc) bool { return l.Name == name })
		if i < 0 || layerTilemap(doc, &doc.Layers[i]) == nil {
			return nil, false
		}
		return []*sceneformat.LayerDoc{&doc.Layers[i]}, false
	}
	if layerTilemap(doc, own) != nil {
		return []*sceneformat.LayerDoc{own}, false
	}
	for i := range doc.Layers {
		if l := &doc.Layers[i]; l.IsVisible() && l.EffectiveSpace() == sceneformat.SpaceWorld && layerTilemap(doc, l) != nil {
			targets = append(targets, l)
		}
	}
	return targets, true
}

// layerTilemap returns the tilemap of l that Build makes into a tilemap.Tilemap, following a ref, or nil: a grid of atlas frames becomes a sprite batch, which has no tilesets and no collision.
func layerTilemap(doc *sceneformat.SceneDoc, l *sceneformat.LayerDoc) *sceneformat.TilemapDoc {
	tm := l.Tilemap
	if tm.IsRef() {
		tm = doc.Tilemaps[tm.Ref]
	}
	if tm.IsExternal() || tm.HasTilesetFile() || tm.IsLayered() {
		return tm
	}
	return nil
}

// tilemapPhysicsLayers returns the physics layers of the tilesets of tm, a tilemap layerTilemap returned, loading its map or YAML tileset the first time. It reports nothing, since sceneCheck.tilemap checks those files.
func (s *sceneCheck) tilemapPhysicsLayers(tm *sceneformat.TilemapDoc) mapPhysicsLayers {
	ref := tm.TilesetFile
	if tm.IsExternal() {
		ref = tm.Source
	}
	p, err := resolve(s.project, ref)
	if err != nil {
		return mapPhysicsLayers{}
	}
	key := p + "\x00" + tm.Level
	if got, ok := s.mapPhysics[key]; ok {
		return got
	}
	var out mapPhysicsLayers
	if data, err := fs.ReadFile(s.fsys, p); err == nil {
		if tm.IsExternal() {
			out = s.loadMapPhysicsLayers(p, tm.Level, data)
		} else if ts, err := tilemap.ParseTileset(data); err == nil {
			out.ok = true
			for _, pl := range ts.PhysicsLayers {
				out.names = append(out.names, pl.Name)
			}
		}
	}
	s.mapPhysics[key] = out
	return out
}

// loadMapPhysicsLayers returns the physics layers of the tilesets of the Tiled map or LDtk project data at p, loaded as Build loads it.
func (c *checker) loadMapPhysicsLayers(p, level string, data []byte) mapPhysicsLayers {
	var m *tilemap.Tilemap
	var err error
	dir := path.Dir(p)
	switch strings.ToLower(path.Ext(p)) {
	case ".tmj", ".tmx":
		read := func(source string) ([]byte, error) {
			file, err := resolve(dir, source)
			if err != nil {
				return nil, err
			}
			return fs.ReadFile(c.fsys, file)
		}
		m, err = tilemap.LoadTiled(data, tilemap.TilesetLoader{
			LoadTileset:  read,
			LoadTemplate: read,
			LoadImage:    func(p string) (core.ImageSource, error) { return core.ImageSource{URI: p}, nil },
		})
	case ".ldtk":
		m, err = tilemap.LoadLDtkWith(data, level, c.ldtkOptions(dir))
	default:
		return mapPhysicsLayers{}
	}
	if err != nil {
		return mapPhysicsLayers{}
	}
	out := mapPhysicsLayers{ok: true}
	for _, pl := range m.PhysicsLayers() {
		out.names = append(out.names, pl.Name)
	}
	return out
}
