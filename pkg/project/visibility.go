package project

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// VisibilityLayer assigns a human-readable visibility layer name (such as "p1", "p2", or "minimap")
// to a bit index in [0, 31], referenced by scene objects and layers and matched against viewport cull masks.
type VisibilityLayer struct {
	// Name uniquely identifies the visibility layer.
	Name string `yaml:"name" schema:"required"`
	// Bit is the visibility bit index in [0, 31], matching 1 << Bit.
	Bit int `yaml:"bit" schema:"minimum=0,maximum=31"`
}

func validateVisibilityLayers(layers []VisibilityLayer) error {
	if len(layers) == 0 {
		return nil
	}
	names := make(map[string]struct{}, len(layers))
	bits := make(map[int]string, len(layers))
	for i, l := range layers {
		prefix := fmt.Sprintf("visibilityLayers[%d]", i)
		if err := validateNameAt(prefix+".name", fmt.Sprintf("visibility layer %d", i), l.Name); err != nil {
			return err
		}
		if _, dup := names[l.Name]; dup {
			return loaderr.Errorf(prefix+".name", "give each visibility layer a unique name", "project: duplicate visibility layer %q", l.Name)
		}
		if l.Bit < 0 || l.Bit > 31 {
			return loaderr.Errorf(prefix+".bit", "set bit to an integer in [0, 31]", "project: visibility layer %q bit %d must be in [0, 31]", l.Name, l.Bit)
		}
		if prev, dup := bits[l.Bit]; dup {
			return loaderr.Errorf(prefix+".bit", "assign each visibility layer a unique bit in [0, 31]", "project: visibility layer %q reuses bit %d (already used by %q)", l.Name, l.Bit, prev)
		}
		names[l.Name] = struct{}{}
		bits[l.Bit] = l.Name
	}
	return nil
}

// VisibilityLayerTable returns the project's named visibility layer table, or nil when File.VisibilityLayers is empty.
func (f *File) VisibilityLayerTable() *sceneformat.VisibilityLayerTable {
	if f == nil || len(f.VisibilityLayers) == 0 {
		return nil
	}
	defs := make([]sceneformat.VisibilityLayerDef, len(f.VisibilityLayers))
	for i, l := range f.VisibilityLayers {
		defs[i] = sceneformat.VisibilityLayerDef{Name: l.Name, Bit: l.Bit}
	}
	t, err := sceneformat.NewVisibilityLayerTable(defs)
	if err != nil {
		return nil
	}
	return t
}

// VisibilityLayerMask resolves visibility layer names into a 32-bit bitmask.
func (f *File) VisibilityLayerMask(names ...string) (uint32, error) {
	return f.VisibilityLayerTable().Mask(names...)
}
