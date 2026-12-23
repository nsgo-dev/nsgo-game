package scenemodel

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func docHasFileDataLayer(doc *sceneformat.SceneDoc) bool {
	if doc == nil {
		return false
	}
	for i := range doc.DataLayers {
		if doc.DataLayers[i].File != "" {
			return true
		}
	}
	return false
}

func resolveFileDataLayers(doc *sceneformat.SceneDoc, models ModelResolver) (*sceneformat.SceneDoc, error) {
	sr, ok := models.(sceneformat.SceneResolver)
	if !ok {
		for _, dl := range doc.DataLayers {
			if dl.File != "" {
				return nil, fmt.Errorf("scenemodel: data layer %q file %q requires a ModelResolver that is also a sceneformat.SceneResolver", dl.Name, dl.File)
			}
		}
	}
	return sceneformat.Resolve(doc, sr)
}

// EffectiveDataLayerState returns the effective runtime state of name: the
// lower of its own state and every ancestor data layer's state.
func (b *Built) EffectiveDataLayerState(name string) sceneformat.DataLayerState {
	if b == nil || b.dataLayers == nil {
		return sceneformat.DataLayerActive
	}
	return b.dataLayers.layerState(name)
}

// DataLayerStates returns a snapshot map of all declared data layers and their
// current runtime states.
func (b *Built) DataLayerStates() map[string]sceneformat.DataLayerState {
	if b == nil || b.dataLayers == nil || len(b.dataLayers.states) == 0 {
		return nil
	}
	out := make(map[string]sceneformat.DataLayerState, len(b.dataLayers.states))
	maps.Copy(out, b.dataLayers.states)
	return out
}

// ApplyDataLayerStates restores a map of saved data layer states onto b in
// deterministic sorted order, rolling back all state changes if any transition fails.
func (b *Built) ApplyDataLayerStates(states map[string]sceneformat.DataLayerState) error {
	if b == nil {
		return errors.New("scenemodel: apply data layer states on nil Built")
	}
	if len(states) == 0 {
		return nil
	}
	dl := b.dataLayers
	if dl == nil {
		for _, name := range slices.Sorted(maps.Keys(states)) {
			return fmt.Errorf("scenemodel: unknown data layer %q", name)
		}
	}
	names := slices.Sorted(maps.Keys(states))
	for _, name := range names {
		if _, ok := dl.decls[name]; !ok {
			return fmt.Errorf("scenemodel: unknown data layer %q", name)
		}
		st := states[name]
		if !validDataLayerState(st) {
			return fmt.Errorf("scenemodel: data layer %q has invalid state %q", name, st)
		}
	}
	prev := maps.Clone(dl.states)
	for _, name := range names {
		dl.states[name] = states[name]
	}
	b.unloadDataLayerObjects()
	if err := b.loadDataLayerObjects(); err != nil {
		dl.states = prev
		b.unloadDataLayerObjects()
		_ = b.loadDataLayerObjects()
		dl.syncActive(b)
		return err
	}
	dl.syncActive(b)
	return nil
}
