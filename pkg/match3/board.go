package match3

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

const maxCascadeSteps = 256

// Point identifies a cell by its zero-based column (X) and row (Y).
// Row 0 is the top edge; gravity pulls pieces toward increasing Y.
type Point struct {
	X int `json:"x" yaml:"x"`
	Y int `json:"y" yaml:"y"`
}

// Adjacent reports whether a and b are orthogonally adjacent.
func Adjacent(a, b Point) bool {
	return abs(a.X-b.X)+abs(a.Y-b.Y) == 1
}

// Blocker holds a cell's foreground blocker (ice, chain, or crate) and remaining HP.
type Blocker struct {
	Kind BlockerKind `json:"kind,omitempty" yaml:"kind,omitempty"`
	HP   int         `json:"hp,omitempty" yaml:"hp,omitempty"`
}

// Cell holds the complete state of one board coordinate.
type Cell struct {
	// Hole is true when this coordinate is masked out of the board.
	Hole bool `json:"hole,omitempty" yaml:"hole,omitempty"`
	// Piece is the piece currently occupying this cell (empty when Piece.Empty()).
	Piece Piece `json:"piece,omitempty" yaml:"piece,omitempty"`
	// Jelly is the remaining hit points of the jelly underlay beneath this cell (0 if none).
	Jelly int `json:"jelly,omitempty" yaml:"jelly,omitempty"`
	// Blocker is the foreground blocker (ice, chain, or crate) on this cell, if any.
	Blocker Blocker `json:"blocker,omitempty" yaml:"blocker,omitempty"`
}

// CanSwap reports whether the piece on c can be swapped by the player.
func (c Cell) CanSwap() bool {
	return !c.Hole && !c.Piece.Empty() && c.Blocker.HP == 0
}

// CanFall reports whether the piece on c can move under gravity.
func (c Cell) CanFall() bool {
	return !c.Hole && !c.Piece.Empty() && c.Blocker.HP == 0
}

// BlocksGravity reports whether c stops pieces from falling vertically through it.
func (c Cell) BlocksGravity() bool {
	return c.Blocker.HP > 0
}

// CanMatch reports whether the piece on c can participate in a color match.
func (c Cell) CanMatch() bool {
	if c.Hole || c.Piece.Empty() || c.Piece.Item || c.Piece.Color <= 0 {
		return false
	}
	return c.Blocker.HP == 0 || c.Blocker.Kind == BlockerChain
}

// GoalProgress reports live progress toward one level goal.
type GoalProgress struct {
	Goal     GoalDoc
	Current  int
	Target   int
	Complete bool
}

// Option configures [NewBoard].
type Option func(*boardConfig)

type boardConfig struct {
	rules *RuleSet
}

// WithRules configures a custom [RuleSet] for special creation, triggers,
// combinations, and scoring. When omitted, [DefaultRules] is used.
func WithRules(rules *RuleSet) Option {
	return func(cfg *boardConfig) {
		cfg.rules = rules
	}
}

type colSpawner struct {
	row         int
	disabled    bool
	colors      []int
	cumWeights  []int
	totalWeight int
}

// Board holds the complete deterministic state of a running match-3 level.
type Board struct {
	level           Level
	rules           *RuleSet
	rng             *random.Stream
	width           int
	height          int
	cells           []Cell
	spawners        []colSpawner
	exits           map[Point]bool
	initialJelly    int
	score           int
	movesLeft       int
	timeLeft        time.Duration
	maxCombo        int
	totalMatches    int
	totalSwaps      int
	reshuffles      int
	collected       map[int]int
	blockersCleared map[BlockerKind]int
	itemsCollected  int
}

// NewBoard validates level, constructs a deterministic Board drawing from rng
// (or random.New(level.Seed) when rng is nil), and populates the initial grid.
// When level.Layout is omitted, the seeded fill guarantees no initial matches
// and at least one valid move whenever the board geometry permits one.
func NewBoard(level Level, rng *random.Stream, opts ...Option) (*Board, error) {
	if err := level.Validate(); err != nil {
		return nil, err
	}
	var cfg boardConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	rules := cfg.rules.Clone()
	if rng == nil {
		rng = random.New(level.Seed)
	}

	b := &Board{
		level:           level.canonicalCopy(),
		rules:           rules,
		rng:             rng,
		width:           level.Width,
		height:          level.Height,
		cells:           make([]Cell, level.Width*level.Height),
		spawners:        buildSpawners(level),
		exits:           buildExits(level),
		movesLeft:       level.Moves,
		timeLeft:        level.TimeLimit,
		collected:       make(map[int]int),
		blockersCleared: make(map[BlockerKind]int),
	}

	for y := range b.height {
		for x := range b.width {
			if level.IsHole(x, y) {
				b.cells[b.idx(x, y)].Hole = true
			}
		}
	}

	for _, bl := range level.Blockers {
		cell := &b.cells[b.idx(bl.X, bl.Y)]
		if bl.Kind == BlockerJelly {
			cell.Jelly = bl.HP
			b.initialJelly++
		} else {
			cell.Blocker = Blocker{Kind: bl.Kind, HP: bl.HP}
		}
	}

	if len(level.Layout) > 0 {
		colorSet := make(map[string]int, len(level.Colors))
		for i, name := range level.Colors {
			colorSet[name] = i + 1
		}
		var randomCells []Point
		for y, row := range level.Layout {
			tokens := strings.Fields(row)
			for x, tok := range tokens {
				if tok == "?" {
					randomCells = append(randomCells, Point{X: x, Y: y})
					continue
				}
				p, err := parseLayoutToken(tok, colorSet)
				if err != nil {
					return nil, err
				}
				b.cells[b.idx(x, y)].Piece = p
			}
		}
		for _, pt := range randomCells {
			b.cells[b.idx(pt.X, pt.Y)].Piece = Piece{Color: b.drawMatchFreeColorAt(pt)}
		}
	} else {
		b.fillPlayable()
	}

	return b, nil
}

func buildSpawners(level Level) []colSpawner {
	colorSet := make(map[string]int, len(level.Colors))
	allColors := make([]int, len(level.Colors))
	for i, name := range level.Colors {
		colorSet[name] = i + 1
		allColors[i] = i + 1
	}

	spawners := make([]colSpawner, level.Width)
	for x := range level.Width {
		cum := make([]int, len(allColors))
		for i := range allColors {
			cum[i] = i + 1
		}
		spawners[x] = colSpawner{
			row:         0,
			colors:      allColors,
			cumWeights:  cum,
			totalWeight: len(allColors),
		}
	}
	for _, doc := range level.Spawners {
		sp := colSpawner{
			row:      doc.Row,
			disabled: doc.Disabled,
		}
		if len(doc.Weights) > 0 {
			for i, name := range level.Colors {
				if w, ok := doc.Weights[name]; ok && w > 0 {
					sp.colors = append(sp.colors, i+1)
					sp.totalWeight += w
					sp.cumWeights = append(sp.cumWeights, sp.totalWeight)
				}
			}
		}
		if len(sp.colors) == 0 {
			sp.colors = allColors
			sp.cumWeights = spawners[doc.Column].cumWeights
			sp.totalWeight = len(allColors)
		}
		spawners[doc.Column] = sp
	}
	return spawners
}

func buildExits(level Level) map[Point]bool {
	exits := make(map[Point]bool)
	if len(level.Exits) > 0 {
		for _, ex := range level.Exits {
			exits[Point(ex)] = true
		}
		return exits
	}
	for x := range level.Width {
		for y := level.Height - 1; y >= 0; y-- {
			if !level.IsHole(x, y) {
				exits[Point{X: x, Y: y}] = true
				break
			}
		}
	}
	return exits
}

func (b *Board) idx(x, y int) int {
	return y*b.width + x
}

// Level returns a copy of the level definition backing b.
func (b *Board) Level() Level { return b.level.canonicalCopy() }

// Width returns the number of columns on b.
func (b *Board) Width() int { return b.width }

// Height returns the number of rows on b.
func (b *Board) Height() int { return b.height }

// InBounds reports whether p lies within [0, Width) x [0, Height).
func (b *Board) InBounds(p Point) bool {
	return p.X >= 0 && p.Y >= 0 && p.X < b.width && p.Y < b.height
}

// CellAt returns the cell at p, or a Hole cell if p is out of bounds.
func (b *Board) CellAt(p Point) Cell {
	if !b.InBounds(p) {
		return Cell{Hole: true}
	}
	return b.cells[b.idx(p.X, p.Y)]
}

// PieceAt returns the piece at p, or an empty Piece if p is out of bounds or a hole.
func (b *Board) PieceAt(p Point) Piece {
	return b.CellAt(p).Piece
}

// IsHole reports whether p is out of bounds or masked out as a hole.
func (b *Board) IsHole(p Point) bool {
	return b.CellAt(p).Hole
}

// IsExit reports whether p is an exit cell that collects bring-down items.
func (b *Board) IsExit(p Point) bool {
	return b.exits[p]
}

// Score returns the cumulative score earned on b.
func (b *Board) Score() int { return b.score }

// MovesLeft returns the remaining swap budget (0 on time-only levels).
func (b *Board) MovesLeft() int { return b.movesLeft }

// TimeLeft returns the remaining time budget (0 on move-only levels).
func (b *Board) TimeLeft() time.Duration { return b.timeLeft }

// MaxCombo returns the highest cascade combo depth reached so far.
func (b *Board) MaxCombo() int { return b.maxCombo }

// TotalMatches returns the total number of match groups cleared so far.
func (b *Board) TotalMatches() int { return b.totalMatches }

// TotalSwaps returns the total number of valid player swaps completed so far.
func (b *Board) TotalSwaps() int { return b.totalSwaps }

// Reshuffles returns the number of deadlock reshuffles performed so far.
func (b *Board) Reshuffles() int { return b.reshuffles }

// ItemsCollected returns the number of bring-down items delivered to exit cells.
func (b *Board) ItemsCollected() int { return b.itemsCollected }

// CollectedColor returns the number of cleared pieces of 1-based color id.
func (b *Board) CollectedColor(color int) int { return b.collected[color] }

// BlockersCleared returns how many blockers of kind have been destroyed so far.
func (b *Board) BlockersCleared(kind BlockerKind) int { return b.blockersCleared[kind] }

// RemainingJelly returns the number of cells that still have jelly HP > 0.
func (b *Board) RemainingJelly() int {
	n := 0
	for i := range b.cells {
		if b.cells[i].Jelly > 0 {
			n++
		}
	}
	return n
}

// AdvanceTime decrements TimeLeft by dt on timed levels (clamped at 0).
func (b *Board) AdvanceTime(dt time.Duration) {
	if dt <= 0 || b.level.TimeLimit <= 0 || b.Finished() {
		return
	}
	if dt >= b.timeLeft {
		b.timeLeft = 0
	} else {
		b.timeLeft -= dt
	}
}

// Goals returns live progress for every goal defined on the level.
func (b *Board) Goals() []GoalProgress {
	out := make([]GoalProgress, len(b.level.Goals))
	remJelly := b.RemainingJelly()
	for i, g := range b.level.Goals {
		gp := GoalProgress{Goal: g, Target: g.Target}
		switch g.Kind {
		case GoalScore:
			gp.Current = b.score
			gp.Complete = gp.Current >= gp.Target
		case GoalCollect:
			cid := b.level.ColorID(g.Color)
			gp.Current = b.collected[cid]
			gp.Complete = gp.Current >= gp.Target
		case GoalClearJelly:
			gp.Target = b.initialJelly
			gp.Current = b.initialJelly - remJelly
			if gp.Current < 0 {
				gp.Current = 0
			}
			gp.Complete = remJelly == 0
		case GoalBringDown:
			gp.Current = b.itemsCollected
			gp.Complete = gp.Current >= gp.Target
		case GoalClearBlocker:
			gp.Current = b.blockersCleared[g.Blocker]
			gp.Complete = gp.Current >= gp.Target
		}
		out[i] = gp
	}
	return out
}

// GoalProgress returns the mean completion ratio across all level goals in [0, 1].
func (b *Board) GoalProgress() float64 {
	goals := b.Goals()
	if len(goals) == 0 {
		return 1
	}
	var sum float64
	for _, g := range goals {
		if g.Complete || g.Target <= 0 {
			sum += 1
			continue
		}
		r := float64(g.Current) / float64(g.Target)
		if r > 1 {
			r = 1
		}
		sum += r
	}
	return sum / float64(len(goals))
}

// Won reports whether every level goal is satisfied.
func (b *Board) Won() bool {
	for _, g := range b.Goals() {
		if !g.Complete {
			return false
		}
	}
	return true
}

// Lost reports whether a move or time limit expired before all goals were met.
func (b *Board) Lost() bool {
	if b.Won() {
		return false
	}
	if b.level.Moves > 0 && b.movesLeft <= 0 {
		return true
	}
	if b.level.TimeLimit > 0 && b.timeLeft <= 0 {
		return true
	}
	return false
}

// Finished reports whether the level has ended in either a win or a loss.
func (b *Board) Finished() bool {
	return b.Won() || b.Lost()
}

// Clone returns a deep copy of b including its RNG state and RuleSet.
func (b *Board) Clone() *Board {
	if b == nil {
		return nil
	}
	rng := random.New(0)
	rng.SetState(b.rng.State())
	return &Board{
		level:           b.level.canonicalCopy(),
		rules:           b.rules.Clone(),
		rng:             rng,
		width:           b.width,
		height:          b.height,
		cells:           slices.Clone(b.cells),
		spawners:        b.spawners,
		exits:           maps.Clone(b.exits),
		initialJelly:    b.initialJelly,
		score:           b.score,
		movesLeft:       b.movesLeft,
		timeLeft:        b.timeLeft,
		maxCombo:        b.maxCombo,
		totalMatches:    b.totalMatches,
		totalSwaps:      b.totalSwaps,
		reshuffles:      b.reshuffles,
		collected:       maps.Clone(b.collected),
		blockersCleared: maps.Clone(b.blockersCleared),
		itemsCollected:  b.itemsCollected,
	}
}

// StateKey returns a canonical deterministic string representing the board grid,
// blockers, jelly, score, goal counters, and remaining limits (suitable for solver visited sets).
func (b *Board) StateKey() string {
	var sb strings.Builder
	sb.Grow(b.width*b.height*4 + 64)
	sb.WriteString(strconv.Itoa(b.movesLeft))
	sb.WriteByte('|')
	sb.WriteString(strconv.FormatInt(int64(b.timeLeft), 10))
	sb.WriteByte('|')
	sb.WriteString(strconv.Itoa(b.score))
	sb.WriteByte('|')
	sb.WriteString(strconv.Itoa(b.itemsCollected))
	sb.WriteByte('|')
	for cid := 1; cid <= len(b.level.Colors); cid++ {
		if n := b.collected[cid]; n > 0 {
			sb.WriteString(strconv.Itoa(cid))
			sb.WriteByte('=')
			sb.WriteString(strconv.Itoa(n))
			sb.WriteByte(';')
		}
	}
	sb.WriteByte('|')
	for _, kind := range [4]BlockerKind{BlockerChain, BlockerCrate, BlockerIce, BlockerJelly} {
		if n := b.blockersCleared[kind]; n > 0 {
			sb.WriteString(string(kind))
			sb.WriteByte('=')
			sb.WriteString(strconv.Itoa(n))
			sb.WriteByte(';')
		}
	}
	sb.WriteByte('|')
	for i := range b.cells {
		c := &b.cells[i]
		if c.Hole {
			sb.WriteByte('#')
			continue
		}
		if c.Piece.Item {
			sb.WriteByte('@')
		} else {
			sb.WriteString(strconv.Itoa(c.Piece.Color))
			if c.Piece.Special != SpecialNone {
				sb.WriteByte(':')
				sb.WriteString(string(c.Piece.Special))
			}
		}
		if c.Jelly > 0 {
			sb.WriteByte('j')
			sb.WriteString(strconv.Itoa(c.Jelly))
		}
		if c.Blocker.HP > 0 {
			sb.WriteByte('b')
			sb.WriteString(string(c.Blocker.Kind))
			sb.WriteString(strconv.Itoa(c.Blocker.HP))
		}
		sb.WriteByte(',')
	}
	return sb.String()
}

// FindMatches detects all horizontal, vertical, L, and T match groups on b,
// sorted deterministically by top-left cell coordinate.
func (b *Board) FindMatches() []Match {
	return b.findMatches(Point{}, Point{}, false)
}

type straightRun struct {
	horiz bool
	color int
	fixed int // y for horiz, x for vert
	start int // x0 for horiz, y0 for vert
	end   int // x1 (inclusive) for horiz, y1 (inclusive) for vert
	cells []Point
}

func (b *Board) findMatches(swapA, swapB Point, hasSwap bool) []Match {
	var runs []straightRun

	// Horizontal runs.
	for y := range b.height {
		x := 0
		for x < b.width {
			c := b.cells[b.idx(x, y)]
			if !c.CanMatch() {
				x++
				continue
			}
			col := c.Piece.Color
			end := x + 1
			for end < b.width {
				nc := b.cells[b.idx(end, y)]
				if !nc.CanMatch() || nc.Piece.Color != col {
					break
				}
				end++
			}
			if end-x >= 3 {
				pts := make([]Point, 0, end-x)
				for cx := x; cx < end; cx++ {
					pts = append(pts, Point{X: cx, Y: y})
				}
				runs = append(runs, straightRun{
					horiz: true,
					color: col,
					fixed: y,
					start: x,
					end:   end - 1,
					cells: pts,
				})
			}
			x = end
		}
	}

	// Vertical runs.
	for x := range b.width {
		y := 0
		for y < b.height {
			c := b.cells[b.idx(x, y)]
			if !c.CanMatch() {
				y++
				continue
			}
			col := c.Piece.Color
			end := y + 1
			for end < b.height {
				nc := b.cells[b.idx(x, end)]
				if !nc.CanMatch() || nc.Piece.Color != col {
					break
				}
				end++
			}
			if end-y >= 3 {
				pts := make([]Point, 0, end-y)
				for cy := y; cy < end; cy++ {
					pts = append(pts, Point{X: x, Y: cy})
				}
				runs = append(runs, straightRun{
					horiz: false,
					color: col,
					fixed: x,
					start: y,
					end:   end - 1,
					cells: pts,
				})
			}
			y = end
		}
	}

	if len(runs) == 0 {
		return nil
	}

	// Group runs of the same color that share at least one cell into connected components.
	cellToRuns := make(map[Point][]int, len(runs)*3)
	for i, r := range runs {
		for _, p := range r.cells {
			cellToRuns[p] = append(cellToRuns[p], i)
		}
	}

	visited := make([]bool, len(runs))
	var matches []Match

	for i := range runs {
		if visited[i] {
			continue
		}
		comp := []int{i}
		visited[i] = true
		for head := 0; head < len(comp); head++ {
			cur := runs[comp[head]]
			for _, p := range cur.cells {
				for _, nb := range cellToRuns[p] {
					if !visited[nb] && runs[nb].color == cur.color {
						visited[nb] = true
						comp = append(comp, nb)
					}
				}
			}
		}

		matches = append(matches, b.classifyComponent(runs, comp, swapA, swapB, hasSwap))
	}

	slices.SortFunc(matches, func(a, c Match) int {
		if len(a.Cells) == 0 || len(c.Cells) == 0 {
			return cmp.Compare(len(a.Cells), len(c.Cells))
		}
		return comparePoint(a.Cells[0], c.Cells[0])
	})
	return matches
}

func (b *Board) classifyComponent(runs []straightRun, comp []int, swapA, swapB Point, hasSwap bool) Match {
	var hRuns, vRuns []straightRun
	cellCount := make(map[Point]int)
	maxRun := 0
	color := runs[comp[0]].color

	for _, idx := range comp {
		r := runs[idx]
		if len(r.cells) > maxRun {
			maxRun = len(r.cells)
		}
		if r.horiz {
			hRuns = append(hRuns, r)
		} else {
			vRuns = append(vRuns, r)
		}
		for _, p := range r.cells {
			cellCount[p]++
		}
	}

	cells := make([]Point, 0, len(cellCount))
	var intersections []Point
	for p, cnt := range cellCount {
		cells = append(cells, p)
		if cnt > 1 {
			intersections = append(intersections, p)
		}
	}
	slices.SortFunc(cells, comparePoint)
	slices.SortFunc(intersections, comparePoint)

	var shape Shape
	var orient Orientation

	switch {
	case len(hRuns) > 0 && len(vRuns) == 0:
		orient = OrientationHorizontal
		switch {
		case maxRun >= 5:
			shape = ShapeLine5
		case maxRun == 4:
			shape = ShapeLine4
		default:
			shape = ShapeLine3
		}
	case len(vRuns) > 0 && len(hRuns) == 0:
		orient = OrientationVertical
		switch {
		case maxRun >= 5:
			shape = ShapeLine5
		case maxRun == 4:
			shape = ShapeLine4
		default:
			shape = ShapeLine3
		}
	default:
		orient = OrientationBoth
		switch {
		case maxRun >= 5:
			shape = ShapeLine5
		case len(hRuns) == 1 && len(vRuns) == 1 && len(intersections) == 1:
			hr := hRuns[0]
			vr := vRuns[0]
			ix := intersections[0]
			hEnd := ix.X == hr.start || ix.X == hr.end
			vEnd := ix.Y == vr.start || ix.Y == vr.end
			if hEnd && vEnd {
				shape = ShapeL
			} else {
				shape = ShapeT
			}
		default:
			shape = ShapeT
		}
	}

	origin := b.pickMatchOrigin(cells, intersections, swapA, swapB, hasSwap)
	return Match{
		Shape:       shape,
		Orientation: orient,
		Color:       color,
		Cells:       cells,
		Origin:      origin,
	}
}

func (b *Board) pickMatchOrigin(cells, intersections []Point, swapA, swapB Point, hasSwap bool) Point {
	isUnchained := func(p Point) bool {
		return b.CellAt(p).Blocker.HP == 0
	}
	if hasSwap {
		if slices.Contains(cells, swapB) && isUnchained(swapB) {
			return swapB
		}
		if slices.Contains(cells, swapA) && isUnchained(swapA) {
			return swapA
		}
	}
	for _, p := range intersections {
		if isUnchained(p) {
			return p
		}
	}
	mid := cells[len(cells)/2]
	if isUnchained(mid) {
		return mid
	}
	for _, p := range cells {
		if isUnchained(p) {
			return p
		}
	}
	return cells[0]
}

func (b *Board) comboFor(pa, pb Piece) (ComboRule, bool) {
	if pa.Item || pb.Item {
		return nil, false
	}
	if pa.Special == SpecialNone && pb.Special == SpecialNone {
		return nil, false
	}
	// If only one piece is special, only combos explicitly registered with SpecialNone match (e.g. SpecialColor + regular).
	rule, ok := b.rules.combos[makeComboKey(pa.Special, pb.Special)]
	return rule, ok
}

// CanSwap reports whether swapping a and b is legal and produces either a match
// or a registered special combination, without mutating b or advancing its RNG.
func (b *Board) CanSwap(a, c Point) bool {
	if b == nil || b.Finished() || !b.InBounds(a) || !b.InBounds(c) || !Adjacent(a, c) {
		return false
	}
	ca := b.cells[b.idx(a.X, a.Y)]
	cc := b.cells[b.idx(c.X, c.Y)]
	if !ca.CanSwap() || !cc.CanSwap() {
		return false
	}
	if _, ok := b.comboFor(ca.Piece, cc.Piece); ok {
		return true
	}
	if ca.Piece.Color == cc.Piece.Color && ca.Piece.Item == cc.Piece.Item {
		return false
	}
	ai, ci := b.idx(a.X, a.Y), b.idx(c.X, c.Y)
	b.cells[ai].Piece, b.cells[ci].Piece = b.cells[ci].Piece, b.cells[ai].Piece
	matched := b.hasAnyMatch()
	b.cells[ai].Piece, b.cells[ci].Piece = b.cells[ci].Piece, b.cells[ai].Piece
	return matched
}

func (b *Board) hasAnyMatch() bool {
	for y := range b.height {
		for x := 0; x <= b.width-3; x++ {
			c0 := b.cells[b.idx(x, y)]
			if !c0.CanMatch() {
				continue
			}
			c1 := b.cells[b.idx(x+1, y)]
			c2 := b.cells[b.idx(x+2, y)]
			if c1.CanMatch() && c2.CanMatch() && c1.Piece.Color == c0.Piece.Color && c2.Piece.Color == c0.Piece.Color {
				return true
			}
		}
	}
	for x := range b.width {
		for y := 0; y <= b.height-3; y++ {
			c0 := b.cells[b.idx(x, y)]
			if !c0.CanMatch() {
				continue
			}
			c1 := b.cells[b.idx(x, y+1)]
			c2 := b.cells[b.idx(x, y+2)]
			if c1.CanMatch() && c2.CanMatch() && c1.Piece.Color == c0.Piece.Color && c2.Piece.Color == c0.Piece.Color {
				return true
			}
		}
	}
	return false
}

// Swap exchanges adjacent cells a and c, resolves every resulting match, special
// creation, special trigger chain, blocker hit, item collection, gravity fall,
// spawn, and subsequent cascade wave, and returns the step-by-step [Resolution].
//
// If the swap is illegal or creates neither a match nor a special combination,
// the board is left unchanged and Resolution.Valid is false.
func (b *Board) Swap(a, c Point) Resolution {
	res := Resolution{A: a, B: c}
	if b == nil || b.Finished() || !b.InBounds(a) || !b.InBounds(c) || !Adjacent(a, c) {
		return res
	}
	ai, ci := b.idx(a.X, a.Y), b.idx(c.X, c.Y)
	if !b.cells[ai].CanSwap() || !b.cells[ci].CanSwap() {
		return res
	}

	origA, origC := b.cells[ai].Piece, b.cells[ci].Piece
	comboRule, isCombo := b.comboFor(origA, origC)
	if !isCombo && origA.Color == origC.Color && origA.Item == origC.Item {
		return res
	}

	// Perform the swap.
	b.cells[ai].Piece, b.cells[ci].Piece = origC, origA

	var matches []Match
	if !isCombo {
		matches = b.findMatches(a, c, true)
		if len(matches) == 0 {
			b.cells[ai].Piece, b.cells[ci].Piece = origA, origC
			return res
		}
	}

	res.Valid = true
	b.totalSwaps++

	combo := 0
	for stepIdx := 0; stepIdx < maxCascadeSteps; stepIdx++ {
		if stepIdx > 0 {
			matches = b.findMatches(Point{}, Point{}, false)
			if len(matches) == 0 {
				break
			}
			isCombo = false
			comboRule = nil
		}

		combo++
		if combo > b.maxCombo {
			b.maxCombo = combo
		}
		b.totalMatches += len(matches)

		step := b.resolveStep(combo, a, c, isCombo, comboRule, matches)
		res.Steps = append(res.Steps, step)
		res.TotalScore += step.Score
	}

	if b.level.Moves > 0 && b.movesLeft > 0 {
		b.movesLeft--
	}
	return res
}

type pendingTrigger struct {
	origin      Point
	piece       Piece
	targetColor int
}

func (b *Board) resolveStep(combo int, swapA, swapB Point, isCombo bool, comboRule ComboRule, matches []Match) Step {
	step := Step{
		Combo:   combo,
		Matches: matches,
	}

	// Track cells affected in this step.
	toClear := make(map[Point]bool)
	createdAt := make(map[Point]CreatedSpecial)
	fgDamaged := make(map[Point]int) // damage count to foreground blocker
	jellyHit := make(map[Point]bool)
	triggered := make(map[Point]bool)
	var queue []pendingTrigger

	// 1. Handle special-swap combination (Step 1 only).
	if isCombo && comboRule != nil {
		pa := b.cells[b.idx(swapA.X, swapA.Y)].Piece
		pb := b.cells[b.idx(swapB.X, swapB.Y)].Piece
		// After the swap, origA is at swapB and origC is at swapA.
		outcome := comboRule(ComboContext{
			Board:  b,
			A:      swapA,
			B:      swapB,
			PieceA: pa,
			PieceB: pb,
		})
		affected := sortUniquePoints(outcome.Cells, b)
		primaryKind := pb.Special
		partnerKind := pa.Special
		if primaryKind == SpecialNone {
			primaryKind, partnerKind = partnerKind, primaryKind
		}
		triggered[swapA] = true
		triggered[swapB] = true
		step.SpecialsTriggered = append(step.SpecialsTriggered, TriggeredSpecial{
			Origin:      swapB,
			Kind:        primaryKind,
			Partner:     partnerKind,
			TargetColor: outcome.TargetColor,
			Cells:       affected,
		})
		for _, p := range affected {
			b.applyBlastToCell(p, createdAt, toClear, fgDamaged, jellyHit, triggered, &queue)
		}
		for _, ex := range outcome.ExtraTriggers {
			if !b.InBounds(ex.Origin) || b.IsHole(ex.Origin) {
				continue
			}
			queue = append(queue, pendingTrigger{
				origin: ex.Origin,
				piece:  ex.Piece,
			})
		}
	}

	// 2. Process normal matches: create specials, mark clears, damage chains and adjacent ice/crates.
	adjDamaged := make(map[Point]bool)
	for _, m := range matches {
		if rule, ok := b.rules.creations[m.Shape]; ok && rule != nil {
			if specPiece, spawn := rule(m); spawn && !specPiece.Empty() {
				if b.CellAt(m.Origin).Blocker.HP == 0 {
					if _, taken := createdAt[m.Origin]; !taken {
						cs := CreatedSpecial{At: m.Origin, Piece: specPiece, Shape: m.Shape}
						createdAt[m.Origin] = cs
						step.SpecialsCreated = append(step.SpecialsCreated, cs)
					}
				}
			}
		}

		for _, p := range m.Cells {
			cell := b.CellAt(p)
			if cell.Blocker.Kind == BlockerChain && cell.Blocker.HP > 0 {
				// Matching a chained piece damages the chain instead of clearing the piece.
				fgDamaged[p]++
			} else {
				toClear[p] = true
				if cell.Jelly > 0 {
					jellyHit[p] = true
				}
				if cell.Piece.Special != SpecialNone && !triggered[p] {
					queue = append(queue, pendingTrigger{origin: p, piece: cell.Piece})
				}
			}

			// Damage orthogonally adjacent ice and crates once per step from matches.
			for _, d := range [4]Point{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				np := Point{X: p.X + d.X, Y: p.Y + d.Y}
				if !b.InBounds(np) || adjDamaged[np] {
					continue
				}
				nc := b.CellAt(np)
				if nc.Blocker.HP > 0 && (nc.Blocker.Kind == BlockerIce || nc.Blocker.Kind == BlockerCrate) {
					adjDamaged[np] = true
					fgDamaged[np]++
				}
			}
		}
	}

	// 3. Resolve queued special chain reactions in deterministic FIFO order.
	for head := 0; head < len(queue); head++ {
		tr := queue[head]
		if triggered[tr.origin] {
			continue
		}
		triggered[tr.origin] = true
		rule, ok := b.rules.triggers[tr.piece.Special]
		if !ok || rule == nil {
			continue
		}
		rawCells := rule(TriggerContext{
			Board:       b,
			Origin:      tr.origin,
			Piece:       tr.piece,
			TargetColor: tr.targetColor,
		})
		affected := sortUniquePoints(rawCells, b)
		step.SpecialsTriggered = append(step.SpecialsTriggered, TriggeredSpecial{
			Origin:      tr.origin,
			Kind:        tr.piece.Special,
			TargetColor: tr.targetColor,
			Cells:       affected,
		})
		for _, p := range affected {
			b.applyBlastToCell(p, createdAt, toClear, fgDamaged, jellyHit, triggered, &queue)
		}
	}

	// 4. Apply piece clears in deterministic row-major order.
	clearedPts := make([]Point, 0, len(toClear))
	for p := range toClear {
		clearedPts = append(clearedPts, p)
	}
	slices.SortFunc(clearedPts, comparePoint)
	for _, p := range clearedPts {
		cell := &b.cells[b.idx(p.X, p.Y)]
		if cell.Piece.Empty() || cell.Piece.Item {
			continue
		}
		step.Cleared = append(step.Cleared, ClearedCell{At: p, Piece: cell.Piece})
		if cell.Piece.Color > 0 {
			b.collected[cell.Piece.Color]++
		}
		if cell.Jelly > 0 {
			jellyHit[p] = true
		}
		cell.Piece = Piece{}
	}

	// 5. Place newly created specials (protected from this step's clears/triggers).
	slices.SortFunc(step.SpecialsCreated, func(a, c CreatedSpecial) int {
		return comparePoint(a.At, c.At)
	})
	for _, cs := range step.SpecialsCreated {
		b.cells[b.idx(cs.At.X, cs.At.Y)].Piece = cs.Piece
	}

	// 6. Apply foreground blocker and jelly damage in deterministic order.
	for p, dmg := range fgDamaged {
		if dmg <= 0 {
			continue
		}
		cell := &b.cells[b.idx(p.X, p.Y)]
		if cell.Blocker.HP <= 0 {
			continue
		}
		kind := cell.Blocker.Kind
		applied := min(dmg, cell.Blocker.HP)
		cell.Blocker.HP -= applied
		destroyed := cell.Blocker.HP == 0
		if destroyed {
			cell.Blocker = Blocker{}
			b.blockersCleared[kind]++
		}
		step.BlockerDamage = append(step.BlockerDamage, BlockerHit{
			At:          p,
			Kind:        kind,
			Damage:      applied,
			RemainingHP: cell.Blocker.HP,
			Destroyed:   destroyed,
		})
	}
	for p := range jellyHit {
		cell := &b.cells[b.idx(p.X, p.Y)]
		if cell.Jelly <= 0 {
			continue
		}
		cell.Jelly--
		destroyed := cell.Jelly == 0
		if destroyed {
			b.blockersCleared[BlockerJelly]++
		}
		step.BlockerDamage = append(step.BlockerDamage, BlockerHit{
			At:          p,
			Kind:        BlockerJelly,
			Damage:      1,
			RemainingHP: cell.Jelly,
			Destroyed:   destroyed,
		})
	}
	slices.SortFunc(step.BlockerDamage, func(a, c BlockerHit) int {
		if d := comparePoint(a.At, c.At); d != 0 {
			return d
		}
		return cmp.Compare(a.Kind, c.Kind)
	})

	// 7. Collect any bring-down items already on exits, apply gravity, and repeat
	// until no newly fallen item rests on an exit cell.
	step.ItemsCollected = append(step.ItemsCollected, b.collectExitItems()...)
	falls, spawns := b.applyGravity()
	step.Falls = falls
	step.Spawns = spawns
	for {
		extra := b.collectExitItems()
		if len(extra) == 0 {
			break
		}
		step.ItemsCollected = append(step.ItemsCollected, extra...)
		moreFalls, moreSpawns := b.applyGravity()
		step.Falls = append(step.Falls, moreFalls...)
		step.Spawns = append(step.Spawns, moreSpawns...)
	}
	slices.SortFunc(step.ItemsCollected, comparePoint)

	// 8. Compute step score and add to board total.
	step.Score = b.rules.scoring(step)
	b.score += step.Score
	return step
}

func (b *Board) applyBlastToCell(
	p Point,
	createdAt map[Point]CreatedSpecial,
	toClear map[Point]bool,
	fgDamaged map[Point]int,
	jellyHit map[Point]bool,
	triggered map[Point]bool,
	queue *[]pendingTrigger,
) {
	if !b.InBounds(p) {
		return
	}
	cell := b.CellAt(p)
	if cell.Hole {
		return
	}
	if cell.Blocker.HP > 0 {
		fgDamaged[p]++
		return
	}
	if cell.Jelly > 0 {
		jellyHit[p] = true
	}
	if cell.Piece.Empty() || cell.Piece.Item {
		return
	}
	if _, justCreated := createdAt[p]; justCreated {
		return
	}
	toClear[p] = true
	if cell.Piece.Special != SpecialNone && !triggered[p] {
		*queue = append(*queue, pendingTrigger{origin: p, piece: cell.Piece})
	}
}

func (b *Board) collectExitItems() []Point {
	var collected []Point
	for p := range b.exits {
		cell := &b.cells[b.idx(p.X, p.Y)]
		if !cell.Hole && cell.Piece.Item && cell.Blocker.HP == 0 {
			cell.Piece = Piece{}
			b.itemsCollected++
			collected = append(collected, p)
		}
	}
	slices.SortFunc(collected, comparePoint)
	return collected
}

type fallTrack struct {
	from    Point
	spawned bool
	col     int
}

func (b *Board) applyGravity() ([]Fall, []Spawn) {
	tracks := make([]fallTrack, len(b.cells))
	for y := range b.height {
		for x := range b.width {
			tracks[b.idx(x, y)] = fallTrack{from: Point{X: x, Y: y}}
		}
	}
	spawnedCount := make([]int, b.width)
	maxPasses := b.width*b.height + 4

	for range maxPasses {
		moved := false

		// Pass A: vertical compaction within each column, crossing holes, stopping at fixed blockers.
		for x := range b.width {
			var emptyRows []int
			for y := b.height - 1; y >= 0; y-- {
				i := b.idx(x, y)
				c := b.cells[i]
				if c.Hole {
					continue
				}
				if c.BlocksGravity() {
					emptyRows = emptyRows[:0]
					continue
				}
				if c.Piece.Empty() {
					emptyRows = append(emptyRows, y)
					continue
				}
				if len(emptyRows) > 0 {
					dstY := emptyRows[0]
					emptyRows = emptyRows[1:]
					dstIdx := b.idx(x, dstY)
					b.cells[dstIdx].Piece = c.Piece
					b.cells[i].Piece = Piece{}
					tracks[dstIdx] = tracks[i]
					tracks[i] = fallTrack{from: Point{X: x, Y: y}}
					emptyRows = append(emptyRows, y)
					moved = true
				}
			}
		}

		// Pass B: column spawners fill reachable empty cells above the first fixed blocker.
		for x := range b.width {
			sp := b.spawners[x]
			if sp.disabled {
				continue
			}
			var emptyRows []int
			for y := sp.row; y < b.height; y++ {
				c := b.cells[b.idx(x, y)]
				if c.Hole {
					continue
				}
				if c.BlocksGravity() {
					break
				}
				if c.Piece.Empty() {
					emptyRows = append(emptyRows, y)
				}
			}
			for i := len(emptyRows) - 1; i >= 0; i-- {
				toY := emptyRows[i]
				dstIdx := b.idx(x, toY)
				colID := b.drawColor(x)
				b.cells[dstIdx].Piece = Piece{Color: colID}
				tracks[dstIdx] = fallTrack{
					from:    Point{X: x, Y: sp.row - 1 - spawnedCount[x]},
					spawned: true,
					col:     x,
				}
				spawnedCount[x]++
				moved = true
			}
		}

		// Pass C: diagonal slide into empty cells tucked under fixed blockers.
		slid := false
		for y := b.height - 1; y >= 1; y-- {
			for x := range b.width {
				dstIdx := b.idx(x, y)
				dst := b.cells[dstIdx]
				if dst.Hole || dst.BlocksGravity() || !dst.Piece.Empty() {
					continue
				}
				// Try top-left then top-right deterministically.
				for _, dx := range [2]int{-1, 1} {
					sx, sy := x+dx, y-1
					if sx < 0 || sx >= b.width {
						continue
					}
					srcIdx := b.idx(sx, sy)
					src := b.cells[srcIdx]
					if !src.CanFall() {
						continue
					}
					b.cells[dstIdx].Piece = src.Piece
					b.cells[srcIdx].Piece = Piece{}
					tracks[dstIdx] = tracks[srcIdx]
					tracks[srcIdx] = fallTrack{from: Point{X: sx, Y: sy}}
					slid = true
					moved = true
					break
				}
			}
		}
		if !moved && !slid {
			break
		}
	}

	var falls []Fall
	var spawns []Spawn
	for y := b.height - 1; y >= 0; y-- {
		for x := range b.width {
			i := b.idx(x, y)
			c := b.cells[i]
			if c.Hole || c.Piece.Empty() {
				continue
			}
			tr := tracks[i]
			to := Point{X: x, Y: y}
			if tr.spawned {
				spawns = append(spawns, Spawn{
					From:   tr.from,
					To:     to,
					Column: tr.col,
					Piece:  c.Piece,
				})
			} else if tr.from != to {
				falls = append(falls, Fall{
					From:  tr.from,
					To:    to,
					Piece: c.Piece,
				})
			}
		}
	}
	return falls, spawns
}

// ValidMoves returns every legal swap on b ranked by descending immediate step-1
// score, breaking ties by combo status and then coordinate order.
func (b *Board) ValidMoves() []Move {
	if b == nil || b.Finished() {
		return nil
	}
	var moves []Move
	for y := range b.height {
		for x := range b.width {
			a := Point{X: x, Y: y}
			if !b.cells[b.idx(x, y)].CanSwap() {
				continue
			}
			for _, nb := range [2]Point{{X: x + 1, Y: y}, {X: x, Y: y + 1}} {
				if !b.InBounds(nb) || !b.cells[b.idx(nb.X, nb.Y)].CanSwap() {
					continue
				}
				if mv, ok := b.evaluateSwap(a, nb); ok {
					moves = append(moves, mv)
				}
			}
		}
	}
	slices.SortFunc(moves, func(a, c Move) int {
		if d := cmp.Compare(c.Score, a.Score); d != 0 {
			return d
		}
		if a.IsCombo != c.IsCombo {
			if a.IsCombo {
				return -1
			}
			return 1
		}
		if d := cmp.Compare(shapeRank(c.MaxShape), shapeRank(a.MaxShape)); d != 0 {
			return d
		}
		if d := comparePoint(a.A, c.A); d != 0 {
			return d
		}
		return comparePoint(a.B, c.B)
	})
	return moves
}

func (b *Board) evaluateSwap(a, c Point) (Move, bool) {
	ai, ci := b.idx(a.X, a.Y), b.idx(c.X, c.Y)
	origA, origC := b.cells[ai].Piece, b.cells[ci].Piece
	comboRule, isCombo := b.comboFor(origA, origC)
	if !isCombo && origA.Color == origC.Color && origA.Item == origC.Item {
		return Move{}, false
	}

	b.cells[ai].Piece, b.cells[ci].Piece = origC, origA
	defer func() {
		b.cells[ai].Piece, b.cells[ci].Piece = origA, origC
	}()

	var matches []Match
	if !isCombo {
		matches = b.findMatches(a, c, true)
		if len(matches) == 0 {
			return Move{}, false
		}
	}

	// Estimate immediate step-1 score without mutating RNG or permanent board state.
	sim := Step{Combo: 1, Matches: matches}
	cleared := make(map[Point]bool)
	var maxShape Shape
	if isCombo && comboRule != nil {
		out := comboRule(ComboContext{
			Board:  b,
			A:      a,
			B:      c,
			PieceA: b.cells[ai].Piece,
			PieceB: b.cells[ci].Piece,
		})
		pts := sortUniquePoints(out.Cells, b)
		sim.SpecialsTriggered = append(sim.SpecialsTriggered, TriggeredSpecial{
			Origin: c,
			Cells:  pts,
		})
		for _, p := range pts {
			cell := b.CellAt(p)
			if cell.Blocker.HP > 0 {
				sim.BlockerDamage = append(sim.BlockerDamage, BlockerHit{At: p, Kind: cell.Blocker.Kind, Damage: 1})
			} else if !cell.Piece.Empty() && !cell.Piece.Item {
				cleared[p] = true
			}
		}
		for _, ex := range out.ExtraTriggers {
			sim.SpecialsTriggered = append(sim.SpecialsTriggered, TriggeredSpecial{Origin: ex.Origin, Kind: ex.Piece.Special})
		}
	}
	for _, m := range matches {
		if shapeRank(m.Shape) > shapeRank(maxShape) {
			maxShape = m.Shape
		}
		for _, p := range m.Cells {
			cell := b.CellAt(p)
			if cell.Blocker.Kind == BlockerChain && cell.Blocker.HP > 0 {
				sim.BlockerDamage = append(sim.BlockerDamage, BlockerHit{At: p, Kind: BlockerChain, Damage: 1})
			} else {
				cleared[p] = true
				if cell.Piece.Special != SpecialNone {
					sim.SpecialsTriggered = append(sim.SpecialsTriggered, TriggeredSpecial{Origin: p, Kind: cell.Piece.Special})
				}
			}
		}
	}
	for p := range cleared {
		sim.Cleared = append(sim.Cleared, ClearedCell{At: p, Piece: b.CellAt(p).Piece})
		if b.CellAt(p).Jelly > 0 {
			sim.BlockerDamage = append(sim.BlockerDamage, BlockerHit{At: p, Kind: BlockerJelly, Damage: 1})
		}
	}

	return Move{
		A:        a,
		B:        c,
		Score:    b.rules.scoring(sim),
		MaxShape: maxShape,
		IsCombo:  isCombo,
	}, true
}

// Hint returns the highest-scoring legal swap on b, or (Move{}, false) when b is dead or finished.
func (b *Board) Hint() (Move, bool) {
	moves := b.ValidMoves()
	if len(moves) == 0 {
		return Move{}, false
	}
	return moves[0], true
}

// Dead reports whether b has no legal swap available.
func (b *Board) Dead() bool {
	if b == nil {
		return true
	}
	for y := range b.height {
		for x := range b.width {
			a := Point{X: x, Y: y}
			if !b.cells[b.idx(x, y)].CanSwap() {
				continue
			}
			for _, nb := range [2]Point{{X: x + 1, Y: y}, {X: x, Y: y + 1}} {
				if !b.InBounds(nb) || !b.cells[b.idx(nb.X, nb.Y)].CanSwap() {
					continue
				}
				if b.canSwapIgnoringFinished(a, nb) {
					return false
				}
			}
		}
	}
	return true
}

func (b *Board) canSwapIgnoringFinished(a, c Point) bool {
	ai, ci := b.idx(a.X, a.Y), b.idx(c.X, c.Y)
	ca, cc := b.cells[ai], b.cells[ci]
	if !ca.CanSwap() || !cc.CanSwap() {
		return false
	}
	if _, ok := b.comboFor(ca.Piece, cc.Piece); ok {
		return true
	}
	if ca.Piece.Color == cc.Piece.Color && ca.Piece.Item == cc.Piece.Item {
		return false
	}
	b.cells[ai].Piece, b.cells[ci].Piece = cc.Piece, ca.Piece
	matched := b.hasAnyMatch()
	b.cells[ai].Piece, b.cells[ci].Piece = ca.Piece, cc.Piece
	return matched
}

// EnsurePlayable checks whether b is deadlocked on an active board; if so, it
// calls [Board.Reshuffle] and reports whether a reshuffle occurred.
func (b *Board) EnsurePlayable() bool {
	if b == nil || b.Finished() || !b.Dead() {
		return false
	}
	return b.Reshuffle()
}

// Reshuffle deterministically rearranges movable pieces using b's random.Stream
// while keeping all holes, blockers (jelly, ice, chain, crate), immovable pieces,
// and bring-down items fixed in place. The resulting layout has no immediate
// matches and at least one valid move whenever the open cells permit one.
func (b *Board) Reshuffle() bool {
	if b == nil {
		return false
	}
	var freePts []Point
	var freePieces []Piece
	for y := range b.height {
		for x := range b.width {
			c := b.cells[b.idx(x, y)]
			if c.CanSwap() && !c.Piece.Item {
				freePts = append(freePts, Point{X: x, Y: y})
				freePieces = append(freePieces, c.Piece)
			}
		}
	}
	if len(freePts) < 2 {
		return false
	}

	// 1. Try Fisher-Yates shuffles preserving the exact multiset of existing pieces & specials.
	perm := slices.Clone(freePieces)
	for range 64 {
		for i := len(perm) - 1; i > 0; i-- {
			j := b.rng.Intn(i + 1)
			perm[i], perm[j] = perm[j], perm[i]
		}
		for i, p := range freePts {
			b.cells[b.idx(p.X, p.Y)].Piece = perm[i]
		}
		if !b.hasAnyMatch() && !b.Dead() {
			b.reshuffles++
			return true
		}
	}

	// 2. Fallback: refill non-special free pieces with match-free seeded draws (preserving specials).
	var specials []Piece
	for _, pc := range freePieces {
		if pc.Special != SpecialNone {
			specials = append(specials, pc)
		}
	}
	for range 64 {
		for _, p := range freePts {
			b.cells[b.idx(p.X, p.Y)].Piece = Piece{}
		}
		// Place preserved specials at seeded distinct slots.
		order := make([]int, len(freePts))
		for i := range order {
			order[i] = i
		}
		for i := len(order) - 1; i > 0; i-- {
			j := b.rng.Intn(i + 1)
			order[i], order[j] = order[j], order[i]
		}
		for i, sp := range specials {
			pt := freePts[order[i]]
			b.cells[b.idx(pt.X, pt.Y)].Piece = sp
		}
		for i := len(specials); i < len(order); i++ {
			pt := freePts[order[i]]
			b.cells[b.idx(pt.X, pt.Y)].Piece = Piece{Color: b.drawMatchFreeColorAt(pt)}
		}
		if !b.hasAnyMatch() && !b.Dead() {
			b.reshuffles++
			return true
		}
	}

	// 3. Deterministic constructive fallback: preserve specials, ensure no matches, and plant a 1-swap pattern if geometry allows.
	for _, p := range freePts {
		b.cells[b.idx(p.X, p.Y)].Piece = Piece{}
	}
	for i, sp := range specials {
		pt := freePts[i]
		b.cells[b.idx(pt.X, pt.Y)].Piece = sp
	}
	for i := len(specials); i < len(freePts); i++ {
		pt := freePts[i]
		b.cells[b.idx(pt.X, pt.Y)].Piece = Piece{Color: b.drawMatchFreeColorAt(pt)}
	}
	if b.plantPlayablePattern() && !b.hasAnyMatch() && !b.Dead() {
		b.reshuffles++
		return true
	}
	// Restore original pieces if geometry truly cannot form any valid swap.
	for i, p := range freePts {
		b.cells[b.idx(p.X, p.Y)].Piece = freePieces[i]
	}
	return false
}

func (b *Board) fillPlayable() {
	var fillable []Point
	for y := range b.height {
		for x := range b.width {
			c := b.cells[b.idx(x, y)]
			if !c.Hole && c.Blocker.Kind != BlockerCrate {
				fillable = append(fillable, Point{X: x, Y: y})
			}
		}
	}
	for range 64 {
		for _, p := range fillable {
			b.cells[b.idx(p.X, p.Y)].Piece = Piece{}
		}
		for _, p := range fillable {
			b.cells[b.idx(p.X, p.Y)].Piece = Piece{Color: b.drawMatchFreeColorAt(p)}
		}
		if !b.hasAnyMatch() && !b.Dead() {
			return
		}
	}
	// Deterministic fallback.
	for _, p := range fillable {
		b.cells[b.idx(p.X, p.Y)].Piece = Piece{}
	}
	for _, p := range fillable {
		b.cells[b.idx(p.X, p.Y)].Piece = Piece{Color: b.drawMatchFreeColorAt(p)}
	}
	b.plantPlayablePattern()
}

// plantPlayablePattern looks for a 4-cell L-quad or straight 4-cell strip of free
// regular swappable cells (never overwriting bring-down items or special pieces)
// where placing color c1 on three of them and swapping the adjacent pair forms a
// 3-match without creating an immediate match.
func (b *Board) plantPlayablePattern() bool {
	for y := range b.height {
		for x := range b.width {
			candidates := [][4]Point{
				{{x, y}, {x + 1, y}, {x + 1, y + 1}, {x + 1, y + 2}},
				{{x, y}, {x, y + 1}, {x + 1, y + 1}, {x + 2, y + 1}},
				{{x, y}, {x + 1, y}, {x + 2, y}, {x + 3, y}},
				{{x, y}, {x, y + 1}, {x, y + 2}, {x, y + 3}},
			}
			for _, pts := range candidates {
				ok := true
				for _, p := range pts {
					if !b.InBounds(p) {
						ok = false
						break
					}
					c := b.cells[b.idx(p.X, p.Y)]
					if !c.CanSwap() || c.Piece.Item || c.Piece.Special != SpecialNone {
						ok = false
						break
					}
				}
				if !ok {
					continue
				}
				orig := [4]Piece{
					b.cells[b.idx(pts[0].X, pts[0].Y)].Piece,
					b.cells[b.idx(pts[1].X, pts[1].Y)].Piece,
					b.cells[b.idx(pts[2].X, pts[2].Y)].Piece,
					b.cells[b.idx(pts[3].X, pts[3].Y)].Piece,
				}
				for c1 := 1; c1 <= len(b.level.Colors); c1++ {
					for c2 := 1; c2 <= len(b.level.Colors); c2++ {
						if c1 == c2 {
							continue
						}
						b.cells[b.idx(pts[0].X, pts[0].Y)].Piece = Piece{Color: c1}
						b.cells[b.idx(pts[1].X, pts[1].Y)].Piece = Piece{Color: c2}
						b.cells[b.idx(pts[2].X, pts[2].Y)].Piece = Piece{Color: c1}
						b.cells[b.idx(pts[3].X, pts[3].Y)].Piece = Piece{Color: c1}
						if !b.hasAnyMatch() && !b.Dead() {
							return true
						}
					}
				}
				for i, p := range pts {
					b.cells[b.idx(p.X, p.Y)].Piece = orig[i]
				}
			}
		}
	}
	return false
}

func (b *Board) drawColor(col int) int {
	sp := b.spawners[col]
	if sp.totalWeight <= 0 || len(sp.colors) == 0 {
		return b.rng.Intn(len(b.level.Colors)) + 1
	}
	roll := b.rng.Intn(sp.totalWeight)
	for i, cw := range sp.cumWeights {
		if roll < cw {
			return sp.colors[i]
		}
	}
	return sp.colors[len(sp.colors)-1]
}

func (b *Board) drawMatchFreeColorAt(p Point) int {
	nColors := len(b.level.Colors)
	choices := make([]int, 0, nColors)
	for c := 1; c <= nColors; c++ {
		if !b.wouldMakeMatchAt(p, c) {
			choices = append(choices, c)
		}
	}
	if len(choices) == 0 {
		return b.drawColor(p.X)
	}
	return choices[b.rng.Intn(len(choices))]
}

func (b *Board) wouldMakeMatchAt(p Point, color int) bool {
	same := func(x, y int) bool {
		if x < 0 || y < 0 || x >= b.width || y >= b.height {
			return false
		}
		c := b.cells[b.idx(x, y)]
		return c.CanMatch() && c.Piece.Color == color
	}
	// Horizontal 3-in-a-row patterns involving p.
	if (same(p.X-1, p.Y) && same(p.X-2, p.Y)) ||
		(same(p.X+1, p.Y) && same(p.X+2, p.Y)) ||
		(same(p.X-1, p.Y) && same(p.X+1, p.Y)) {
		return true
	}
	// Vertical 3-in-a-row patterns involving p.
	if (same(p.X, p.Y-1) && same(p.X, p.Y-2)) ||
		(same(p.X, p.Y+1) && same(p.X, p.Y+2)) ||
		(same(p.X, p.Y-1) && same(p.X, p.Y+1)) {
		return true
	}
	return false
}

func (b *Board) mostCommonColor() int {
	counts := make([]int, len(b.level.Colors)+1)
	for i := range b.cells {
		c := b.cells[i]
		if !c.Hole && !c.Piece.Empty() && !c.Piece.Item && c.Piece.Color > 0 && c.Piece.Color <= len(b.level.Colors) {
			counts[c.Piece.Color]++
		}
	}
	bestColor := 0
	bestCount := 0
	for col := 1; col < len(counts); col++ {
		if counts[col] > bestCount {
			bestCount = counts[col]
			bestColor = col
		}
	}
	return bestColor
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
