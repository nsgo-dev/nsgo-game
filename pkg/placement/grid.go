package placement

import (
	"cmp"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
)

// Terrain is the map under a grid: which cells exist and which tags each has. Packages tileterrain and gridmapterrain implement it over a tilemap, with tags from tile flags and typed tile data, and over a 3D grid map; [Area] is a Terrain held in memory; and a game implements it over its own data, or wraps one of these, for tags from its state, such as the road its player built.
type Terrain interface {
	// Contains reports whether c is on the map. An object may cover only cells the map contains.
	Contains(c Cell) bool
	// HasTag reports whether c has tag. It is asked only about cells Contains reports.
	HasTag(c Cell, tag string) bool
}

// Area is a Terrain held in memory: a set of cells, each with its tags. The zero Area contains no cell.
type Area struct {
	cells map[Cell][]string
}

// Add puts c on the map, if it is not already, and gives it tags.
func (a *Area) Add(c Cell, tags ...string) {
	if a.cells == nil {
		a.cells = make(map[Cell][]string)
	}
	have := a.cells[c]
	for _, t := range tags {
		if !slices.Contains(have, t) {
			have = append(have, t)
		}
	}
	a.cells[c] = have
}

// AddRect adds the w by h cells whose top-left cell is min, each with tags.
func (a *Area) AddRect(min Cell, w, h int, tags ...string) {
	for y := range h {
		for x := range w {
			a.Add(Cell{min.X + x, min.Y + y}, tags...)
		}
	}
}

// Untag takes tags off c.
func (a *Area) Untag(c Cell, tags ...string) {
	have, ok := a.cells[c]
	if !ok {
		return
	}
	a.cells[c] = slices.DeleteFunc(have, func(t string) bool { return slices.Contains(tags, t) })
}

// Delete takes c off the map.
func (a *Area) Delete(c Cell) { delete(a.cells, c) }

// Contains reports whether c is on the map.
func (a *Area) Contains(c Cell) bool {
	_, ok := a.cells[c]
	return ok
}

// HasTag reports whether c has tag.
func (a *Area) HasTag(c Cell, tag string) bool { return slices.Contains(a.cells[c], tag) }

// Reason is why a cell, or a whole placement, is refused.
type Reason int

const (
	// Outside is a covered cell the terrain does not contain.
	Outside Reason = iota + 1
	// Occupied is a covered cell another object covers.
	Occupied
	// MissingTag is a covered cell without a tag the footprint requires.
	MissingTag
	// ForbiddenTag is a covered cell with a tag the footprint forbids.
	ForbiddenTag
	// NotAdjacent is a tag of the footprint's adjacent list that no cell next to the object has.
	NotAdjacent
	// RotationNotAllowed is a rotation the footprint does not allow.
	RotationNotAllowed
	// UnknownFootprint is a footprint name the grid's document does not declare.
	UnknownFootprint
	// UnknownObject is an ID no object on the grid has.
	UnknownObject
	// EntranceMissingTag is an entrance cell, next to the object, outside the terrain or without a tag its entrance requires.
	EntranceMissingTag
)

var reasonNames = [...]string{
	Outside:            "outside the map",
	Occupied:           "occupied",
	MissingTag:         "missing tag",
	ForbiddenTag:       "forbidden tag",
	NotAdjacent:        "not adjacent",
	RotationNotAllowed: "rotation not allowed",
	UnknownFootprint:   "unknown footprint",
	UnknownObject:      "unknown object",
	EntranceMissingTag: "entrance missing tag",
}

// String returns the reason in words, such as "occupied".
func (r Reason) String() string {
	if r > 0 && int(r) < len(reasonNames) {
		return reasonNames[r]
	}
	return fmt.Sprintf("Reason(%d)", int(r))
}

// Problem is one reason a placement is refused.
type Problem struct {
	// Cell is the refused cell: a covered cell, or for EntranceMissingTag the entrance cell. For NotAdjacent, RotationNotAllowed, UnknownFootprint and UnknownObject, which no one cell causes, it is the cell the object is placed at.
	Cell Cell
	// Reason is why.
	Reason Reason
	// Tag is the tag a MissingTag, ForbiddenTag, NotAdjacent or EntranceMissingTag problem is about.
	Tag string
}

// String describes the problem, such as "(3,1) missing tag soil".
func (p Problem) String() string {
	if p.Tag != "" {
		return fmt.Sprintf("(%d,%d) %s %s", p.Cell.X, p.Cell.Y, p.Reason, p.Tag)
	}
	return fmt.Sprintf("(%d,%d) %s", p.Cell.X, p.Cell.Y, p.Reason)
}

// Result is the outcome of checking a placement: the cells the object would cover and every problem with it.
type Result struct {
	// Cells are the cells the object would cover, in row order, for drawing it; nil when the footprint, rotation or object is unknown.
	Cells []Cell
	// Entrances are the entrance cells the object would have, in the order of its footprint's Entrances, for drawing them; nil when it has none or the footprint, rotation or object is unknown.
	Entrances []Cell
	// Problems are every reason the placement is refused: those of each covered cell in the order of Cells, then those of each entrance cell in the order of Entrances, then those of the footprint as a whole; empty when it is allowed.
	Problems []Problem
}

// OK reports whether the placement is allowed.
func (r Result) OK() bool { return len(r.Problems) == 0 }

// Blocked reports whether a problem of c itself (Outside, Occupied, MissingTag or ForbiddenTag of a covered cell, or EntranceMissingTag of an entrance cell) refuses c, so a preview can draw c in red and the rest of Cells and Entrances in green.
func (r Result) Blocked(c Cell) bool {
	return slices.ContainsFunc(r.Problems, func(p Problem) bool {
		switch p.Reason {
		case Outside, Occupied, MissingTag, ForbiddenTag, EntranceMissingTag:
			return p.Cell == c
		}
		return false
	})
}

// RefusedError is the error of a placement or move its Result refuses.
type RefusedError struct {
	// Footprint, At and Rotation are the refused placement.
	Footprint string
	At        Cell
	Rotation  int
	// Result lists its problems.
	Result Result
}

// Error names the placement and its first problem, and counts the rest.
func (e *RefusedError) Error() string {
	msg := fmt.Sprintf("placement: cannot place %q at (%d,%d) rotation %d: %s", e.Footprint, e.At.X, e.At.Y, e.Rotation, e.Result.Problems[0])
	if n := len(e.Result.Problems) - 1; n > 0 {
		msg += fmt.Sprintf(" and %d more", n)
	}
	return msg
}

var (
	// ErrDuplicateID is the error of placing an object with an ID already on the grid.
	ErrDuplicateID = errors.New("placement: an object with this ID is already placed")
	// ErrUnknownID is the error of moving or removing an ID no object on the grid has.
	ErrUnknownID = errors.New("placement: no object with this ID is placed")
)

// Placement is where one object is: its footprint, the cell its pivot is on, and its rotation.
type Placement struct {
	// Footprint names the object's footprint.
	Footprint string `yaml:"footprint"`
	// At is the cell the footprint's pivot is on.
	At Cell `yaml:"at,flow"`
	// Rotation is the object's rotation, from 0 to the lattice's turns minus one.
	Rotation int `yaml:"rotation,omitempty"`
}

// Grid holds the objects placed on one map, each under an ID of the game's choice, and which cells they cover. A Grid is not safe for concurrent use.
type Grid[ID cmp.Ordered] struct {
	cat     *catalog
	terrain Terrain
	cells   map[Cell]ID
	objects map[ID]Placement
}

// LatticeTerrain is a Terrain whose cells are of one lattice, such as a tilemap's, which are hex cells on a hexagonal map and square cells on any other.
type LatticeTerrain interface {
	Terrain
	// Lattice returns the lattice of the terrain's cells.
	Lattice() Lattice
}

// NewGrid returns an empty grid over terrain whose objects take their shapes from doc. It returns doc's validation error, an error when terrain is nil, and an error when terrain is a LatticeTerrain of another lattice than doc's.
func NewGrid[ID cmp.Ordered](doc *Document, terrain Terrain) (*Grid[ID], error) {
	cat, err := compile(doc)
	if err != nil {
		return nil, err
	}
	if terrain == nil {
		return nil, errors.New("placement: nil terrain")
	}
	if lt, ok := terrain.(LatticeTerrain); ok && lt.Lattice() != cat.lattice {
		return nil, fmt.Errorf("placement: the footprint document's lattice is %s and the terrain's is %s", cat.lattice, lt.Lattice())
	}
	return &Grid[ID]{cat: cat, terrain: terrain, cells: make(map[Cell]ID), objects: make(map[ID]Placement)}, nil
}

// Lattice returns the lattice of the grid's document.
func (g *Grid[ID]) Lattice() Lattice { return g.cat.lattice }

// Footprint returns a copy of the footprint name declares, and false when the grid's document declares none.
func (g *Grid[ID]) Footprint(name string) (Footprint, bool) {
	s, ok := g.cat.shapes[name]
	if !ok {
		return Footprint{}, false
	}
	return s.def.clone(), true
}

// At returns the ID of the object covering c, and false when no object covers it.
func (g *Grid[ID]) At(c Cell) (ID, bool) {
	id, ok := g.cells[c]
	return id, ok
}

// Get returns where the object id is, and false when no object has it.
func (g *Grid[ID]) Get(id ID) (Placement, bool) {
	p, ok := g.objects[id]
	return p, ok
}

// Cells returns the cells the object id covers, in row order, and nil when no object has it.
func (g *Grid[ID]) Cells(id ID) []Cell {
	p, ok := g.objects[id]
	if !ok {
		return nil
	}
	return g.cover(p)
}

// Entrances returns the entrance cells of the object id, turned with it, in the order of its footprint's Entrances, so a game can path to its doors; nil when no object has id or its footprint has no entrances.
func (g *Grid[ID]) Entrances(id ID) []Cell {
	p, ok := g.objects[id]
	if !ok {
		return nil
	}
	return offset(p.At, g.cat.shapes[p.Footprint].doors[p.Rotation])
}

// Len returns how many objects are placed.
func (g *Grid[ID]) Len() int { return len(g.objects) }

// All yields every placed object in increasing order of ID.
func (g *Grid[ID]) All() iter.Seq2[ID, Placement] {
	return func(yield func(ID, Placement) bool) {
		for _, id := range slices.Sorted(maps.Keys(g.objects)) {
			if !yield(id, g.objects[id]) {
				return
			}
		}
	}
}

// CanPlace checks placing a new object of footprint at a cell with a rotation, which may be any integer and counts modulo the lattice's turns.
func (g *Grid[ID]) CanPlace(footprint string, at Cell, rotation int) Result {
	return g.check(footprint, at, rotation, nil)
}

// CanMove checks moving the object id to a cell with a rotation; the cells it covers now do not block it.
func (g *Grid[ID]) CanMove(id ID, at Cell, rotation int) Result {
	p, ok := g.objects[id]
	if !ok {
		return Result{Problems: []Problem{{Cell: at, Reason: UnknownObject}}}
	}
	return g.check(p.Footprint, at, rotation, &id)
}

// check checks a placement; the cells self covers do not block it.
func (g *Grid[ID]) check(footprint string, at Cell, rotation int, self *ID) Result {
	s, ok := g.cat.shapes[footprint]
	if !ok {
		return Result{Problems: []Problem{{Cell: at, Reason: UnknownFootprint}}}
	}
	r := normalize(rotation, len(s.allowed))
	if !s.allowed[r] {
		return Result{Problems: []Problem{{Cell: at, Reason: RotationNotAllowed}}}
	}
	def := s.def
	res := Result{Cells: make([]Cell, len(s.cells[r]))}
	for i, rel := range s.cells[r] {
		c := at.Add(rel)
		res.Cells[i] = c
		if !g.terrain.Contains(c) {
			res.Problems = append(res.Problems, Problem{Cell: c, Reason: Outside})
			continue
		}
		if other, taken := g.cells[c]; taken && (self == nil || other != *self) {
			res.Problems = append(res.Problems, Problem{Cell: c, Reason: Occupied})
		}
		for _, tag := range def.Requires {
			if !g.terrain.HasTag(c, tag) {
				res.Problems = append(res.Problems, Problem{Cell: c, Reason: MissingTag, Tag: tag})
			}
		}
		for _, tag := range def.Forbids {
			if g.terrain.HasTag(c, tag) {
				res.Problems = append(res.Problems, Problem{Cell: c, Reason: ForbiddenTag, Tag: tag})
			}
		}
	}
	res.Entrances = offset(at, s.doors[r])
	for i, c := range res.Entrances {
		on := g.terrain.Contains(c)
		for _, tag := range def.Entrances[i].Requires {
			if !on || !g.terrain.HasTag(c, tag) {
				res.Problems = append(res.Problems, Problem{Cell: c, Reason: EntranceMissingTag, Tag: tag})
			}
		}
	}
	for _, tag := range def.Adjacent {
		if !slices.ContainsFunc(s.ring[r], func(rel Cell) bool {
			c := at.Add(rel)
			return g.terrain.Contains(c) && g.terrain.HasTag(c, tag)
		}) {
			res.Problems = append(res.Problems, Problem{Cell: at, Reason: NotAdjacent, Tag: tag})
		}
	}
	return res
}

// Change is one change to a grid: an object placed (Before nil), moved, or removed (After nil). It is an undo.Move[*Grid[ID]], so a game records it with an undo.History, which applies it.
type Change[ID cmp.Ordered] struct {
	// ID is the object's ID.
	ID ID
	// Before is where the object was, nil when the change places it.
	Before *Placement
	// After is where the object is after the change, nil when the change removes it.
	After *Placement
}

// Apply puts the object where After says. The grid must be as it was when the change was planned, as an undo history keeps it.
func (c Change[ID]) Apply(g *Grid[ID]) { g.set(c.ID, c.After) }

// Revert puts the object back where Before says.
func (c Change[ID]) Revert(g *Grid[ID]) { g.set(c.ID, c.Before) }

// PlanPlace checks placing a new object id of footprint at a cell with a rotation and returns the change that places it, without applying it. It returns ErrDuplicateID when id is already placed and a *RefusedError when the check fails.
func (g *Grid[ID]) PlanPlace(id ID, footprint string, at Cell, rotation int) (Change[ID], error) {
	if _, dup := g.objects[id]; dup {
		return Change[ID]{}, fmt.Errorf("%w: %v", ErrDuplicateID, id)
	}
	if res := g.CanPlace(footprint, at, rotation); !res.OK() {
		return Change[ID]{}, &RefusedError{Footprint: footprint, At: at, Rotation: rotation, Result: res}
	}
	return Change[ID]{ID: id, After: g.placement(footprint, at, rotation)}, nil
}

// PlanMove checks moving the object id to a cell with a rotation and returns the change that moves it, without applying it. It returns ErrUnknownID when no object has id and a *RefusedError when the check fails.
func (g *Grid[ID]) PlanMove(id ID, at Cell, rotation int) (Change[ID], error) {
	p, ok := g.objects[id]
	if !ok {
		return Change[ID]{}, fmt.Errorf("%w: %v", ErrUnknownID, id)
	}
	if res := g.CanMove(id, at, rotation); !res.OK() {
		return Change[ID]{}, &RefusedError{Footprint: p.Footprint, At: at, Rotation: rotation, Result: res}
	}
	return Change[ID]{ID: id, Before: &p, After: g.placement(p.Footprint, at, rotation)}, nil
}

// PlanRemove returns the change that removes the object id, without applying it, and ErrUnknownID when no object has id.
func (g *Grid[ID]) PlanRemove(id ID) (Change[ID], error) {
	p, ok := g.objects[id]
	if !ok {
		return Change[ID]{}, fmt.Errorf("%w: %v", ErrUnknownID, id)
	}
	return Change[ID]{ID: id, Before: &p}, nil
}

// Place places a new object id of footprint at a cell with a rotation, as PlanPlace checks it.
func (g *Grid[ID]) Place(id ID, footprint string, at Cell, rotation int) error {
	return g.apply(g.PlanPlace(id, footprint, at, rotation))
}

// Move moves the object id to a cell with a rotation, as PlanMove checks it.
func (g *Grid[ID]) Move(id ID, at Cell, rotation int) error {
	return g.apply(g.PlanMove(id, at, rotation))
}

// Remove removes the object id, and returns ErrUnknownID when no object has it.
func (g *Grid[ID]) Remove(id ID) error {
	return g.apply(g.PlanRemove(id))
}

func (g *Grid[ID]) apply(c Change[ID], err error) error {
	if err != nil {
		return err
	}
	c.Apply(g)
	return nil
}

func (g *Grid[ID]) placement(footprint string, at Cell, rotation int) *Placement {
	return &Placement{Footprint: footprint, At: at, Rotation: normalize(rotation, g.cat.lattice.Turns())}
}

// cover returns the cells p covers, in row order.
func (g *Grid[ID]) cover(p Placement) []Cell {
	return offset(p.At, g.cat.shapes[p.Footprint].cells[p.Rotation])
}

// offset returns rel moved by at, and nil when rel is empty.
func offset(at Cell, rel []Cell) []Cell {
	if len(rel) == 0 {
		return nil
	}
	out := make([]Cell, len(rel))
	for i, r := range rel {
		out[i] = at.Add(r)
	}
	return out
}

// set puts the object id at p, or removes it when p is nil.
func (g *Grid[ID]) set(id ID, p *Placement) {
	if old, ok := g.objects[id]; ok {
		for _, c := range g.cover(old) {
			if g.cells[c] == id {
				delete(g.cells, c)
			}
		}
		delete(g.objects, id)
	}
	if p == nil {
		return
	}
	for _, c := range g.cover(*p) {
		g.cells[c] = id
	}
	g.objects[id] = *p
}
