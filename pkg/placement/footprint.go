package placement

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// Version is the footprint document schema version that Parse accepts and Encode writes.
const Version = 1

// SchemaURL is where the JSON Schema of version 1 footprint documents is published, for editors and AI tools to validate and complete them as they are written.
const SchemaURL = "https://nsgo.games/schemas/placement.v1.json"

// Limits that keep a footprint document bounded. Validate refuses a document that exceeds them.
const (
	// MaxFootprints is the most footprints one document may declare.
	MaxFootprints = 4096
	// MaxMaskSize is the most rows a mask may have and the most cells a row may have.
	MaxMaskSize = 64
	// MaxTags is the most tags one of a footprint's requires, forbids and adjacent lists, or one entrance's requires, may hold.
	MaxTags = 64
)

const fixDocument = "write the footprint document as version: 1 YAML with a lattice and a list of footprints"

// Document is the root of a versioned YAML footprint document: the shapes of the objects a game places on one kind of grid.
type Document struct {
	// Version is the schema version; it must equal Version (1).
	Version int `yaml:"version"`
	// Lattice is the shape of the grid's cells, square or hex, which decides how masks turn and which cells are next to each other.
	Lattice Lattice `yaml:"lattice"`
	// Footprints are the shapes, with unique names.
	Footprints []Footprint `yaml:"footprints"`
}

// Footprint is the shape of one kind of object and the rules for where it may go.
type Footprint struct {
	// Name identifies the footprint within its document, such as "farmhouse".
	Name string `yaml:"name"`
	// Mask is the cells the object covers, as rows of the same length: 'x' covers a cell and '.' leaves it empty (not '#', which starts a comment in YAML). Row i is the cells with Y = i and column j those with X = j, before the pivot is subtracted; on the hex lattice X is q and Y is r.
	Mask []string `yaml:"mask"`
	// Pivot is the mask cell, by column and row, that lands on the cell the object is placed at and that the object turns about. It need not be covered. Zero is the top-left cell.
	Pivot Cell `yaml:"pivot,omitempty,flow"`
	// Rotations are the rotations the object may take, in strictly increasing order: quarter turns 0 to 3 on the square lattice and sixth turns 0 to 5 on the hex lattice, clockwise. Empty allows only 0.
	Rotations []int `yaml:"rotations,omitempty,flow"`
	// Requires are tags every covered cell must have, such as soil.
	Requires []string `yaml:"requires,omitempty,flow"`
	// Forbids are tags no covered cell may have, such as water.
	Forbids []string `yaml:"forbids,omitempty,flow"`
	// Adjacent are tags each of which at least one cell next to the object, outside it, must have, such as road.
	Adjacent []string `yaml:"adjacent,omitempty,flow"`
	// Entrances are cells next to the object, outside it, that must each have their own tags, such as the road in front of a door. Unlike Adjacent, which any side of the object satisfies, an entrance is one cell, and it turns with the object.
	Entrances []Entrance `yaml:"entrances,omitempty"`
}

// Entrance is one cell next to a footprint, such as the cell in front of a door, and the tags it must have.
type Entrance struct {
	// Cell is the entrance cell, by column and row of the mask, as Pivot is: a cell the mask does not cover, next to one it covers. It may lie beyond the mask's rows and columns, so row -1 is just above the mask and a row equal to the mask's height just below it.
	Cell Cell `yaml:"cell,flow"`
	// Requires are tags the entrance cell must have, such as road. Empty marks the cell without a rule, for Grid.Entrances.
	Requires []string `yaml:"requires,omitempty,flow"`
}

// Parse decodes a YAML footprint document and validates it. Unknown fields, duplicate keys and trailing YAML documents are refused, with a *loaderr.Error naming the field.
func Parse(data []byte) (*Document, error) {
	doc, err := parse(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixDocument)
	}
	return doc, nil
}

func parse(data []byte) (*Document, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixDocument, "placement: empty footprint document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc Document
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("placement: decode footprints: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the file; remove the trailing --- document", "placement: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("placement: decode footprints: %w", err)
	}
	if err := Validate(&doc); err != nil {
		return nil, err
	}
	for i := range doc.Footprints {
		f := &doc.Footprints[i]
		f.Rotations = nilIfEmpty(f.Rotations)
		f.Requires = nilIfEmpty(f.Requires)
		f.Forbids = nilIfEmpty(f.Forbids)
		f.Adjacent = nilIfEmpty(f.Adjacent)
		f.Entrances = nilIfEmpty(f.Entrances)
		for j := range f.Entrances {
			f.Entrances[j].Requires = nilIfEmpty(f.Entrances[j].Requires)
		}
	}
	return &doc, nil
}

func nilIfEmpty[T any](s []T) []T {
	if len(s) == 0 {
		return nil
	}
	return s
}

// Encode validates doc and writes it as deterministic two-space YAML that Parse decodes to an equal Document.
func Encode(doc *Document) ([]byte, error) {
	if err := Validate(doc); err != nil {
		return nil, err
	}
	return encodeYAML(doc, "footprints")
}

func encodeYAML(v any, what string) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("placement: encode %s: %w", what, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("placement: encode %s: %w", what, err)
	}
	return buf.Bytes(), nil
}

// Validate checks doc against the version 1 schema: the version, a known lattice, unique names, rectangular masks of 'x' and '.' that cover at least one cell, a pivot inside the mask, rotations the lattice has, tag lists without blanks or duplicates, no tag both required and forbidden, entrance cells listed once each that the mask does not cover and that are next to a cell it covers, and the size limits.
func Validate(doc *Document) error {
	_, err := compile(doc)
	return err
}

// shape is a footprint ready for placement: the cells it covers relative to its pivot at each rotation, each list in row order.
type shape struct {
	def     *Footprint
	allowed []bool   // allowed[r] reports whether rotation r is allowed
	cells   [][]Cell // cells[r] is the cells at rotation r, in row order
	ring    [][]Cell // ring[r] is the cells next to cells[r] and outside it, in row order
	doors   [][]Cell // doors[r] is the entrance cells at rotation r, in the order of def.Entrances
}

// catalog is a validated document indexed by footprint name.
type catalog struct {
	lattice Lattice
	shapes  map[string]*shape
}

func compile(doc *Document) (*catalog, error) {
	if doc == nil {
		return nil, loaderr.Errorf("", fixDocument, "placement: nil footprint document")
	}
	if doc.Version != Version {
		return nil, loaderr.Errorf("version", fmt.Sprintf("set version to %d", Version), "placement: unsupported footprint document version %d (want %d)", doc.Version, Version)
	}
	turns := doc.Lattice.Turns()
	if turns == 0 {
		return nil, loaderr.Errorf("lattice", "set lattice to square or hex", "placement: unknown lattice %q", doc.Lattice)
	}
	if len(doc.Footprints) == 0 {
		return nil, loaderr.Errorf("footprints", "add at least one footprint under footprints", "placement: a document needs at least one footprint")
	}
	if len(doc.Footprints) > MaxFootprints {
		return nil, loaderr.Errorf("footprints", fmt.Sprintf("keep at most %d footprints in one document", MaxFootprints), "placement: document has %d footprints, max is %d", len(doc.Footprints), MaxFootprints)
	}
	cat := &catalog{lattice: doc.Lattice, shapes: make(map[string]*shape, len(doc.Footprints))}
	for i := range doc.Footprints {
		f := &doc.Footprints[i]
		s, err := compileFootprint(f, doc.Lattice, turns, loaderr.Path("footprints", i))
		if err != nil {
			return nil, err
		}
		if _, dup := cat.shapes[f.Name]; dup {
			return nil, loaderr.Errorf(loaderr.Path("footprints", i, "name"), "give each footprint a unique name", "placement: duplicate footprint name %q", f.Name)
		}
		cat.shapes[f.Name] = s
	}
	return cat, nil
}

func compileFootprint(f *Footprint, lattice Lattice, turns int, at string) (*shape, error) {
	if f.Name == "" || strings.TrimSpace(f.Name) != f.Name {
		return nil, loaderr.Errorf(loaderr.Join(at, "name"), "give the footprint a name without surrounding spaces", "placement: footprint name %q is empty or has surrounding spaces", f.Name)
	}
	if len(f.Mask) == 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "mask"), "add at least one mask row, such as xx", "placement: footprint %q has no mask", f.Name)
	}
	if len(f.Mask) > MaxMaskSize {
		return nil, loaderr.Errorf(loaderr.Join(at, "mask"), fmt.Sprintf("keep at most %d mask rows", MaxMaskSize), "placement: footprint %q has %d mask rows, max is %d", f.Name, len(f.Mask), MaxMaskSize)
	}
	width := len(f.Mask[0])
	var base []Cell
	for y, row := range f.Mask {
		field := loaderr.Join(at, "mask", y)
		if len(row) == 0 || len(row) > MaxMaskSize {
			return nil, loaderr.Errorf(field, fmt.Sprintf("give each mask row 1 to %d cells", MaxMaskSize), "placement: footprint %q mask row %d has %d cells", f.Name, y, len(row))
		}
		if len(row) != width {
			return nil, loaderr.Errorf(field, fmt.Sprintf("give every mask row %d cells, as the first row has", width), "placement: footprint %q mask row %d has %d cells, want %d", f.Name, y, len(row), width)
		}
		for x := range len(row) {
			switch row[x] {
			case 'x':
				base = append(base, Cell{x - f.Pivot.X, y - f.Pivot.Y})
			case '.':
			default:
				return nil, loaderr.Errorf(field, "write mask rows with 'x' for a covered cell and '.' for an empty one", "placement: footprint %q mask row %d has %q at column %d", f.Name, y, row[x], x)
			}
		}
	}
	if len(base) == 0 {
		return nil, loaderr.Errorf(loaderr.Join(at, "mask"), "mark at least one covered cell with 'x'", "placement: footprint %q mask covers no cell", f.Name)
	}
	if f.Pivot.X < 0 || f.Pivot.Y < 0 || f.Pivot.X >= width || f.Pivot.Y >= len(f.Mask) {
		return nil, loaderr.Errorf(loaderr.Join(at, "pivot"), fmt.Sprintf("set pivot to a mask cell, x 0 to %d and y 0 to %d", width-1, len(f.Mask)-1), "placement: footprint %q pivot (%d,%d) is outside its %dx%d mask", f.Name, f.Pivot.X, f.Pivot.Y, width, len(f.Mask))
	}
	// The shape keeps its own copy, so a grid's tag rules stay those it was built with when the caller later edits its document.
	def := f.clone()
	s := &shape{def: &def, allowed: make([]bool, turns), cells: make([][]Cell, turns), ring: make([][]Cell, turns), doors: make([][]Cell, turns)}
	if len(f.Rotations) == 0 {
		s.allowed[0] = true
	}
	for i, r := range f.Rotations {
		field := loaderr.Join(at, "rotations", i)
		if r < 0 || r >= turns {
			return nil, loaderr.Errorf(field, fmt.Sprintf("use rotations 0 to %d on the %s lattice", turns-1, lattice), "placement: footprint %q rotation %d is not one the %s lattice has", f.Name, r, lattice)
		}
		if i > 0 && r <= f.Rotations[i-1] {
			return nil, loaderr.Errorf(field, "list rotations once each in increasing order", "placement: footprint %q rotations are not strictly increasing", f.Name)
		}
		s.allowed[r] = true
	}
	lists := []struct {
		name string
		tags []string
	}{{"requires", f.Requires}, {"forbids", f.Forbids}, {"adjacent", f.Adjacent}}
	for _, l := range lists {
		if err := validateTags(f.Name, loaderr.Join(at, l.name), l.tags); err != nil {
			return nil, err
		}
	}
	for i, tag := range f.Forbids {
		if slices.Contains(f.Requires, tag) {
			return nil, loaderr.Errorf(loaderr.Join(at, "forbids", i), "remove the tag from requires or from forbids", "placement: footprint %q both requires and forbids %q", f.Name, tag)
		}
	}
	doors, err := compileEntrances(f, lattice, base, at)
	if err != nil {
		return nil, err
	}
	for r := range turns {
		if len(doors) > 0 {
			s.doors[r] = make([]Cell, len(doors))
			for i, d := range doors {
				s.doors[r][i] = lattice.Rotate(d, r)
			}
		}
		cells := make([]Cell, len(base))
		covered := make(map[Cell]bool, len(base))
		for i, c := range base {
			cells[i] = lattice.Rotate(c, r)
			covered[cells[i]] = true
		}
		sortCells(cells)
		var ring []Cell
		seen := make(map[Cell]bool)
		for _, c := range cells {
			for _, n := range lattice.Neighbors(c) {
				if !covered[n] && !seen[n] {
					seen[n] = true
					ring = append(ring, n)
				}
			}
		}
		sortCells(ring)
		s.cells[r], s.ring[r] = cells, ring
	}
	return s, nil
}

// compileEntrances validates f's entrances against its covered cells base, relative to the pivot, and returns their cells relative to the pivot, in the order of f.Entrances.
func compileEntrances(f *Footprint, lattice Lattice, base []Cell, at string) ([]Cell, error) {
	if len(f.Entrances) == 0 {
		return nil, nil
	}
	covered := make(map[Cell]bool, len(base))
	for _, c := range base {
		covered[c] = true
	}
	doors := make([]Cell, len(f.Entrances))
	for i, e := range f.Entrances {
		field := loaderr.Join(at, "entrances", i)
		d := Cell{e.Cell.X - f.Pivot.X, e.Cell.Y - f.Pivot.Y}
		if covered[d] {
			return nil, loaderr.Errorf(loaderr.Join(field, "cell"), "put the entrance on a cell next to the object that the mask does not cover", "placement: footprint %q entrance (%d,%d) is a cell the mask covers", f.Name, e.Cell.X, e.Cell.Y)
		}
		if !slices.ContainsFunc(lattice.Neighbors(d), func(n Cell) bool { return covered[n] }) {
			return nil, loaderr.Errorf(loaderr.Join(field, "cell"), "put the entrance on a cell next to one the mask covers", "placement: footprint %q entrance (%d,%d) is not next to a covered cell", f.Name, e.Cell.X, e.Cell.Y)
		}
		if slices.Contains(doors[:i], d) {
			return nil, loaderr.Errorf(loaderr.Join(field, "cell"), "list each entrance cell once, with all its tags", "placement: footprint %q lists entrance (%d,%d) twice", f.Name, e.Cell.X, e.Cell.Y)
		}
		if err := validateTags(f.Name, loaderr.Join(field, "requires"), e.Requires); err != nil {
			return nil, err
		}
		doors[i] = d
	}
	return doors, nil
}

// clone returns a copy of f that shares none of its slices.
func (f *Footprint) clone() Footprint {
	c := *f
	c.Mask = slices.Clone(f.Mask)
	c.Rotations = slices.Clone(f.Rotations)
	c.Requires = slices.Clone(f.Requires)
	c.Forbids = slices.Clone(f.Forbids)
	c.Adjacent = slices.Clone(f.Adjacent)
	if f.Entrances != nil {
		c.Entrances = make([]Entrance, len(f.Entrances))
		for i, e := range f.Entrances {
			c.Entrances[i] = Entrance{Cell: e.Cell, Requires: slices.Clone(e.Requires)}
		}
	}
	return c
}

func validateTags(name, field string, tags []string) error {
	if len(tags) > MaxTags {
		return loaderr.Errorf(field, fmt.Sprintf("keep at most %d tags in one list", MaxTags), "placement: footprint %q lists %d tags, max is %d", name, len(tags), MaxTags)
	}
	for i, tag := range tags {
		if tag == "" || strings.ContainsFunc(tag, unicode.IsSpace) {
			return loaderr.Errorf(loaderr.Join(field, i), "write tags as single words without spaces, such as soil", "placement: footprint %q tag %q is empty or has spaces", name, tag)
		}
		if slices.Contains(tags[:i], tag) {
			return loaderr.Errorf(loaderr.Join(field, i), "list each tag once", "placement: footprint %q lists tag %q twice", name, tag)
		}
	}
	return nil
}

func sortCells(cells []Cell) {
	slices.SortFunc(cells, func(a, b Cell) int {
		if a.less(b) {
			return -1
		}
		if b.less(a) {
			return 1
		}
		return 0
	})
}
