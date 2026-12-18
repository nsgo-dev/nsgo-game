package placement

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// LayoutVersion is the layout document schema version that ParseLayout accepts and EncodeLayout writes.
const LayoutVersion = 1

const fixLayout = "write the layout as version: 1 YAML with a list of objects in increasing order of id"

// Layout is the root of a versioned YAML layout document: the objects placed on one grid, for a save or a level's starting state. Grid.Layout writes one and Grid.Load restores it.
type Layout[ID cmp.Ordered] struct {
	// Version is the schema version; it must equal LayoutVersion (1).
	Version int `yaml:"version"`
	// Objects are the placed objects in strictly increasing order of ID, so the same grid always saves the same bytes.
	Objects []Object[ID] `yaml:"objects"`
}

// Object is one placed object of a Layout.
type Object[ID cmp.Ordered] struct {
	// ID is the object's ID.
	ID ID `yaml:"id"`
	// Placement is where it is.
	Placement `yaml:",inline"`
}

// ParseLayout decodes a YAML layout document and validates it, as ValidateLayout does. Unknown fields, duplicate keys and trailing YAML documents are refused, with a *loaderr.Error naming the field. Footprint names are checked when Grid.Load restores the layout.
func ParseLayout[ID cmp.Ordered](data []byte) (*Layout[ID], error) {
	l, err := parseLayout[ID](data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixLayout)
	}
	return l, nil
}

func parseLayout[ID cmp.Ordered](data []byte) (*Layout[ID], error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixLayout, "placement: empty layout document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var l Layout[ID]
	if err := dec.Decode(&l); err != nil {
		return nil, fmt.Errorf("placement: decode layout: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the file; remove the trailing --- document", "placement: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("placement: decode layout: %w", err)
	}
	if err := ValidateLayout(&l); err != nil {
		return nil, err
	}
	if len(l.Objects) == 0 {
		l.Objects = nil
	}
	return &l, nil
}

// EncodeLayout validates l and writes it as deterministic two-space YAML that ParseLayout decodes to an equal Layout.
func EncodeLayout[ID cmp.Ordered](l *Layout[ID]) ([]byte, error) {
	if err := ValidateLayout(l); err != nil {
		return nil, err
	}
	if l.Objects == nil {
		// Write an empty list rather than null, so the field is always there to read.
		c := *l
		c.Objects = []Object[ID]{}
		l = &c
	}
	return encodeYAML(l, "layout")
}

// ValidateLayout checks l against the version 1 schema: the version, a footprint name on every object, rotations that are not negative, and IDs in strictly increasing order.
func ValidateLayout[ID cmp.Ordered](l *Layout[ID]) error {
	if l == nil {
		return loaderr.Errorf("", fixLayout, "placement: nil layout")
	}
	if l.Version != LayoutVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", LayoutVersion), "placement: unsupported layout version %d (want %d)", l.Version, LayoutVersion)
	}
	for i, o := range l.Objects {
		if o.Footprint == "" {
			return loaderr.Errorf(loaderr.Path("objects", i, "footprint"), "name the object's footprint", "placement: object %v has no footprint", o.ID)
		}
		if o.Rotation < 0 {
			return loaderr.Errorf(loaderr.Path("objects", i, "rotation"), "write the rotation as a number of clockwise turns from 0", "placement: object %v has negative rotation %d", o.ID, o.Rotation)
		}
		if i > 0 && cmp.Compare(o.ID, l.Objects[i-1].ID) <= 0 {
			return loaderr.Errorf(loaderr.Path("objects", i, "id"), "list objects once each in increasing order of id", "placement: object %v is not after object %v", o.ID, l.Objects[i-1].ID)
		}
	}
	return nil
}

// Layout returns the grid's objects as a layout document, in increasing order of ID.
func (g *Grid[ID]) Layout() *Layout[ID] {
	l := &Layout[ID]{Version: LayoutVersion}
	for id, p := range g.All() {
		l.Objects = append(l.Objects, Object[ID]{ID: id, Placement: p})
	}
	return l
}

// Load replaces the grid's objects with those of l, checking each against the grid's footprints, terrain and the objects before it as Place does. It changes nothing when l is invalid or any object is refused, and returns a *loaderr.Error naming the object.
func (g *Grid[ID]) Load(l *Layout[ID]) error {
	if err := ValidateLayout(l); err != nil {
		return err
	}
	next := &Grid[ID]{cat: g.cat, terrain: g.terrain, cells: make(map[Cell]ID), objects: make(map[ID]Placement)}
	turns := g.cat.lattice.Turns()
	for i, o := range l.Objects {
		if o.Rotation >= turns {
			return loaderr.Errorf(loaderr.Path("objects", i, "rotation"), fmt.Sprintf("use rotations 0 to %d on the %s lattice", turns-1, g.cat.lattice), "placement: object %v has rotation %d, which the %s lattice does not have", o.ID, o.Rotation, g.cat.lattice)
		}
		if err := next.Place(o.ID, o.Footprint, o.At, o.Rotation); err != nil {
			field := loaderr.Path("objects", i)
			var refused *RefusedError
			if errors.As(err, &refused) && refused.Result.Problems[0].Reason == UnknownFootprint {
				field = loaderr.Path("objects", i, "footprint")
			}
			return loaderr.Errorf(field, "move or remove the object so it fits the map and the objects before it", "placement: object %v: %w", o.ID, err)
		}
	}
	g.cells, g.objects = next.cells, next.objects
	return nil
}
