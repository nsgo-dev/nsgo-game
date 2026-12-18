package match3

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// FormatVersion is the current match-3 level YAML schema version.
const FormatVersion = 1

// SchemaURL is where the JSON Schema of version 1 match-3 level files is published.
const SchemaURL = "https://nsgo.games/schemas/match3.v1.json"

// SchemaComment is the first line [EncodeLevel] writes so YAML language servers
// validate and complete match-3 level files automatically.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

const fixLevelDoc = "correct the match3 level document to match its version 1 schema in https://nsgo.games/docs/match3/"

// maxBoardDimension caps Width and Height in Level.Validate to prevent excessive
// memory allocation from malformed level files.
const maxBoardDimension = 128

// BlockerKind identifies the behavior of a blocker placed on a board cell.
type BlockerKind string

const (
	// BlockerNone indicates no foreground blocker on a cell.
	BlockerNone BlockerKind = ""
	// BlockerJelly is an underlay beneath a piece; it allows swapping, matching,
	// and gravity, and takes 1 damage when a piece on its cell is cleared or hit
	// by a special.
	BlockerJelly BlockerKind = "jelly"
	// BlockerIce encases a cell so its piece cannot swap, match, or fall; it
	// takes 1 damage from orthogonally adjacent matches or direct special hits.
	BlockerIce BlockerKind = "ice"
	// BlockerChain locks a piece in place so it cannot swap or fall, while still
	// allowing it to participate in matches; matching it or hitting it with a
	// special damages the chain by 1 instead of clearing the piece.
	BlockerChain BlockerKind = "chain"
	// BlockerCrate is a solid obstacle occupying a cell (holding no piece); it
	// blocks straight gravity and takes 1 damage from orthogonally adjacent
	// matches or direct special hits.
	BlockerCrate BlockerKind = "crate"
)

// GoalKind identifies a level win condition.
type GoalKind string

const (
	// GoalScore requires reaching at least Target total score.
	GoalScore GoalKind = "score"
	// GoalCollect requires clearing at least Target pieces of Color.
	GoalCollect GoalKind = "collect"
	// GoalClearJelly requires clearing every jelly underlay on the board.
	GoalClearJelly GoalKind = "clear_jelly"
	// GoalBringDown requires dropping at least Target bring-down items onto exit cells.
	GoalBringDown GoalKind = "bring_down"
	// GoalClearBlocker requires destroying at least Target blockers of kind Blocker.
	GoalClearBlocker GoalKind = "clear_blocker"
)

// Level is a validated version-one match-3 level definition.
type Level struct {
	// Version is the level format version and must be 1.
	Version int `yaml:"version" schema:"required,minimum=1,maximum=1"`
	// ID is an optional stable identifier for the level.
	ID string `yaml:"id,omitempty"`
	// Name is an optional display name for the level.
	Name string `yaml:"name,omitempty"`
	// Width is the number of board columns and must be at least 3.
	Width int `yaml:"width" schema:"required,minimum=3"`
	// Height is the number of board rows and must be at least 3.
	Height int `yaml:"height" schema:"required,minimum=3"`
	// Colors lists the distinct piece color names (at least 3), assigned 1-based IDs in order.
	Colors []string `yaml:"colors" schema:"required,minItems=3"`
	// Seed is the default RNG seed used when NewBoard is given a nil random.Stream.
	Seed uint64 `yaml:"seed,omitempty"`
	// Moves is the maximum number of player swaps allowed (0 when using only TimeLimit).
	Moves int `yaml:"moves,omitempty" schema:"minimum=0"`
	// TimeLimit is the maximum play duration allowed (0 when using only Moves).
	TimeLimit time.Duration `yaml:"timeLimit,omitempty"`
	// Mask defines playable cells ('.') and holes ('X'), one row string per board row.
	// When omitted, all Width*Height cells are playable.
	Mask []string `yaml:"mask,omitempty"`
	// Layout optionally specifies initial cell contents, one space-separated row per board row.
	// Tokens are '.' (empty or hole), '?' (seeded fill), 'item' (bring-down item),
	// '<color>' (normal piece), '<color>:<special>' (colored special), or 'special:<special>'
	// (colorless special such as 'special:color'). When omitted, the board uses seeded fill.
	Layout []string `yaml:"layout,omitempty"`
	// Spawners optionally configures per-column spawn rows, color weights, or disabled columns.
	Spawners []SpawnerDoc `yaml:"spawners,omitempty"`
	// Blockers places jelly underlays and foreground blockers (ice, chain, crate) with hit points.
	Blockers []BlockerDoc `yaml:"blockers,omitempty"`
	// Exits overrides the cells that collect bring-down items. When omitted, the bottom-most
	// playable cell in each column acts as an exit.
	Exits []PointDoc `yaml:"exits,omitempty"`
	// Goals lists one or more win conditions that must all be satisfied to win the level.
	Goals []GoalDoc `yaml:"goals" schema:"required,minItems=1"`
}

// SpawnerDoc configures how pieces spawn in one column.
type SpawnerDoc struct {
	// Column is the zero-based column index.
	Column int `yaml:"column" schema:"minimum=0"`
	// Row is the zero-based row at which pieces enter (default 0).
	Row int `yaml:"row,omitempty" schema:"minimum=0"`
	// Disabled stops this column from spawning new pieces when true.
	Disabled bool `yaml:"disabled,omitempty"`
	// Weights optionally assigns positive integer spawn weights per color name.
	// When omitted, all colors spawn with equal weight.
	Weights map[string]int `yaml:"weights,omitempty"`
}

// BlockerDoc places one blocker or jelly underlay on a board cell.
type BlockerDoc struct {
	// X is the zero-based column coordinate.
	X int `yaml:"x" schema:"minimum=0"`
	// Y is the zero-based row coordinate.
	Y int `yaml:"y" schema:"minimum=0"`
	// Kind is the blocker type: jelly, ice, chain, or crate.
	Kind BlockerKind `yaml:"kind" schema:"required,enum=jelly|ice|chain|crate"`
	// HP is the blocker's starting hit points (at least 1).
	HP int `yaml:"hp" schema:"required,minimum=1"`
}

// PointDoc is a zero-based cell coordinate in YAML.
type PointDoc struct {
	// X is the zero-based column coordinate.
	X int `yaml:"x" schema:"minimum=0"`
	// Y is the zero-based row coordinate.
	Y int `yaml:"y" schema:"minimum=0"`
}

// GoalDoc describes one level win condition.
type GoalDoc struct {
	// Kind is the goal type: score, collect, clear_jelly, bring_down, or clear_blocker.
	Kind GoalKind `yaml:"kind" schema:"required,enum=score|collect|clear_jelly|bring_down|clear_blocker"`
	// Target is the required count or score (omitted or 0 for clear_jelly, which clears all jelly).
	Target int `yaml:"target,omitempty" schema:"minimum=0"`
	// Color names the piece color for a collect goal.
	Color string `yaml:"color,omitempty"`
	// Blocker names the blocker kind for a clear_blocker goal.
	Blocker BlockerKind `yaml:"blocker,omitempty" schema:"enum=jelly|ice|chain|crate"`
}

// ColorID returns the 1-based color ID for name, or 0 if name is not in l.Colors.
func (l Level) ColorID(name string) int {
	for i, c := range l.Colors {
		if c == name {
			return i + 1
		}
	}
	return 0
}

// ColorName returns the color name for a 1-based color ID, or "" if out of range.
func (l Level) ColorName(id int) string {
	if id < 1 || id > len(l.Colors) {
		return ""
	}
	return l.Colors[id-1]
}

// IsHole reports whether (x, y) is a masked-out hole according to l.Mask.
func (l Level) IsHole(x, y int) bool {
	if x < 0 || y < 0 || x >= l.Width || y >= l.Height {
		return true
	}
	if len(l.Mask) == 0 {
		return false
	}
	if y >= len(l.Mask) || x >= len(l.Mask[y]) {
		return true
	}
	return l.Mask[y][x] == 'X'
}

// ParseLevel decodes and validates a version-one match-3 level YAML document.
// Unknown fields, duplicate keys, and trailing documents are refused.
func ParseLevel(data []byte) (Level, error) {
	return ParseLevelWith(data, "")
}

// ParseLevelWith is [ParseLevel] with an optional source file name attached to errors.
func ParseLevelWith(data []byte, file string) (Level, error) {
	lvl, err := parseLevel(data)
	if err != nil {
		return Level{}, loaderr.Locate(err, file, data, fixLevelDoc)
	}
	return lvl, nil
}

// LoadLevelFS reads and parses a match-3 level YAML file from fsys.
func LoadLevelFS(fsys fs.FS, name string) (Level, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return Level{}, fmt.Errorf("match3: read %s: %w", name, err)
	}
	return ParseLevelWith(data, name)
}

func parseLevel(data []byte) (Level, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Level{}, loaderr.Errorf("", fixLevelDoc, "match3: empty level document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var l Level
	if err := dec.Decode(&l); err != nil {
		return Level{}, fmt.Errorf("match3: decode level: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Level{}, loaderr.Errorf("", "keep one YAML document in the level file; remove the trailing --- document", "match3: unexpected trailing YAML document")
		}
		return Level{}, fmt.Errorf("match3: decode level: %w", err)
	}
	if err := l.Validate(); err != nil {
		return Level{}, err
	}
	return l, nil
}

// EncodeLevel validates l and writes it in canonical 2-space YAML with a
// yaml-language-server schema comment on the first line.
func EncodeLevel(l Level) ([]byte, error) {
	if err := l.Validate(); err != nil {
		return nil, err
	}
	norm := l.canonicalCopy()
	var buf bytes.Buffer
	buf.WriteString(SchemaComment)
	buf.WriteByte('\n')
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&norm); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("match3: encode level: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("match3: encode level: %w", err)
	}
	return buf.Bytes(), nil
}

func (l Level) canonicalCopy() Level {
	out := l
	if len(l.Colors) > 0 {
		out.Colors = slices.Clone(l.Colors)
	}
	if len(l.Mask) > 0 {
		out.Mask = slices.Clone(l.Mask)
	}
	if len(l.Layout) > 0 {
		out.Layout = make([]string, len(l.Layout))
		for i, row := range l.Layout {
			out.Layout[i] = strings.Join(strings.Fields(row), " ")
		}
	}
	if len(l.Spawners) > 0 {
		out.Spawners = make([]SpawnerDoc, len(l.Spawners))
		for i, sp := range l.Spawners {
			cp := sp
			if len(sp.Weights) > 0 {
				cp.Weights = maps.Clone(sp.Weights)
			}
			out.Spawners[i] = cp
		}
		slices.SortFunc(out.Spawners, func(a, b SpawnerDoc) int {
			return cmp.Compare(a.Column, b.Column)
		})
	}
	if len(l.Blockers) > 0 {
		out.Blockers = slices.Clone(l.Blockers)
		slices.SortFunc(out.Blockers, func(a, b BlockerDoc) int {
			if c := cmp.Compare(a.Y, b.Y); c != 0 {
				return c
			}
			if c := cmp.Compare(a.X, b.X); c != 0 {
				return c
			}
			return cmp.Compare(a.Kind, b.Kind)
		})
	}
	if len(l.Exits) > 0 {
		out.Exits = slices.Clone(l.Exits)
		slices.SortFunc(out.Exits, func(a, b PointDoc) int {
			if c := cmp.Compare(a.Y, b.Y); c != 0 {
				return c
			}
			return cmp.Compare(a.X, b.X)
		})
	}
	if len(l.Goals) > 0 {
		out.Goals = slices.Clone(l.Goals)
	}
	return out
}

// Validate checks l's version, dimensions, colors, limits, mask, spawners,
// blockers, layout tokens, exits, and goals.
func (l Level) Validate() error {
	if l.Version != FormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", FormatVersion), "match3: unsupported level version %d (want %d)", l.Version, FormatVersion)
	}
	if l.Width < 3 {
		return loaderr.Errorf("width", "set width to an integer >= 3", "match3: width %d must be at least 3", l.Width)
	}
	if l.Width > maxBoardDimension {
		return loaderr.Errorf("width", fmt.Sprintf("set width to an integer <= %d", maxBoardDimension), "match3: width %d exceeds maximum %d", l.Width, maxBoardDimension)
	}
	if l.Height < 3 {
		return loaderr.Errorf("height", "set height to an integer >= 3", "match3: height %d must be at least 3", l.Height)
	}
	if l.Height > maxBoardDimension {
		return loaderr.Errorf("height", fmt.Sprintf("set height to an integer <= %d", maxBoardDimension), "match3: height %d exceeds maximum %d", l.Height, maxBoardDimension)
	}
	maxInt := int(^uint(0) >> 1)
	if l.Width > maxInt/l.Height {
		return loaderr.Errorf("width", "reduce width or height so width*height fits in an int", "match3: level dimensions %dx%d overflow", l.Width, l.Height)
	}

	if len(l.Colors) < 3 {
		return loaderr.Errorf("colors", "list at least 3 distinct color names", "match3: colors must have at least 3 entries, got %d", len(l.Colors))
	}
	colorSet := make(map[string]int, len(l.Colors))
	for i, c := range l.Colors {
		cPath := loaderr.Path("colors", i)
		if err := validateColorName(c); err != nil {
			return loaderr.Errorf(cPath, "use a non-empty color name without spaces, ':', '.', '?', 'item', or 'special'", "match3: colors[%d]: %v", i, err)
		}
		if _, dup := colorSet[c]; dup {
			return loaderr.Errorf(cPath, "make every entry in colors unique", "match3: duplicate color %q", c)
		}
		colorSet[c] = i + 1
	}

	if l.Moves < 0 {
		return loaderr.Errorf("moves", "set moves to a non-negative integer", "match3: moves %d must be non-negative", l.Moves)
	}
	if l.TimeLimit < 0 {
		return loaderr.Errorf("timeLimit", "set timeLimit to a non-negative duration such as 60s", "match3: timeLimit %v must be non-negative", l.TimeLimit)
	}
	if l.Moves == 0 && l.TimeLimit == 0 {
		return loaderr.Errorf("moves", "set moves > 0 or timeLimit > 0", "match3: level must set a positive moves or timeLimit")
	}

	if len(l.Mask) > 0 {
		if len(l.Mask) != l.Height {
			return loaderr.Errorf("mask", fmt.Sprintf("provide %d rows in mask to match height", l.Height), "match3: mask has %d rows, want %d", len(l.Mask), l.Height)
		}
		playable := 0
		for y, row := range l.Mask {
			if len(row) != l.Width {
				return loaderr.Errorf(loaderr.Path("mask", y), fmt.Sprintf("use %d characters ('.' or 'X') per mask row", l.Width), "match3: mask[%d] has length %d, want %d", y, len(row), l.Width)
			}
			for x := range l.Width {
				switch row[x] {
				case '.':
					playable++
				case 'X':
				default:
					return loaderr.Errorf(loaderr.Path("mask", y), "use '.' for playable cells and 'X' for holes", "match3: mask[%d][%d] has invalid character %q", y, x, row[x])
				}
			}
		}
		if playable < 3 {
			return loaderr.Errorf("mask", "leave at least 3 playable cells ('.') in mask", "match3: mask leaves only %d playable cells (need at least 3)", playable)
		}
	}

	seenSpawner := make(map[int]bool, len(l.Spawners))
	for i, sp := range l.Spawners {
		spPath := loaderr.Path("spawners", i)
		if sp.Column < 0 || sp.Column >= l.Width {
			return loaderr.Errorf(loaderr.Join(spPath, "column"), fmt.Sprintf("set column in [0, %d)", l.Width), "match3: spawner column %d out of bounds [0, %d)", sp.Column, l.Width)
		}
		if seenSpawner[sp.Column] {
			return loaderr.Errorf(loaderr.Join(spPath, "column"), "configure each column at most once in spawners", "match3: duplicate spawner for column %d", sp.Column)
		}
		seenSpawner[sp.Column] = true
		if sp.Row < 0 || sp.Row >= l.Height {
			return loaderr.Errorf(loaderr.Join(spPath, "row"), fmt.Sprintf("set row in [0, %d)", l.Height), "match3: spawner row %d out of bounds [0, %d)", sp.Row, l.Height)
		}
		if !sp.Disabled {
			hasPlayable := false
			for y := sp.Row; y < l.Height; y++ {
				if !l.IsHole(sp.Column, y) {
					hasPlayable = true
					break
				}
			}
			if !hasPlayable {
				return loaderr.Errorf(spPath, "point the spawner at a column with a playable cell at or below row, or set disabled: true", "match3: spawner at column %d row %d has no playable cells below it", sp.Column, sp.Row)
			}
		}
		weightSum := 0
		for colorName, w := range sp.Weights {
			if _, ok := colorSet[colorName]; !ok {
				return loaderr.Errorf(loaderr.Join(spPath, "weights", colorName), "use only color names declared in colors", "match3: spawner column %d weight references unknown color %q", sp.Column, colorName)
			}
			if w <= 0 {
				return loaderr.Errorf(loaderr.Join(spPath, "weights", colorName), "set spawner color weights to positive integers", "match3: spawner column %d weight for %q must be positive, got %d", sp.Column, colorName, w)
			}
			if w > maxInt-weightSum {
				return loaderr.Errorf(loaderr.Join(spPath, "weights", colorName), "reduce spawner color weights so their sum fits in an int", "match3: spawner column %d weights overflow", sp.Column)
			}
			weightSum += w
		}
	}

	jellyCells := make(map[Point]bool)
	fgBlockers := make(map[Point]BlockerKind)
	blockerCounts := make(map[BlockerKind]int)
	for i, bl := range l.Blockers {
		blPath := loaderr.Path("blockers", i)
		if bl.X < 0 || bl.X >= l.Width || bl.Y < 0 || bl.Y >= l.Height {
			return loaderr.Errorf(blPath, "place blockers within board bounds", "match3: blocker at (%d,%d) is out of bounds %dx%d", bl.X, bl.Y, l.Width, l.Height)
		}
		if l.IsHole(bl.X, bl.Y) {
			return loaderr.Errorf(blPath, "place blockers only on playable cells ('.'), not holes ('X')", "match3: blocker at (%d,%d) sits on a hole", bl.X, bl.Y)
		}
		if bl.HP < 1 {
			return loaderr.Errorf(loaderr.Join(blPath, "hp"), "set blocker hp to an integer >= 1", "match3: blocker at (%d,%d) has hp %d (must be >= 1)", bl.X, bl.Y, bl.HP)
		}
		p := Point{X: bl.X, Y: bl.Y}
		switch bl.Kind {
		case BlockerJelly:
			if jellyCells[p] {
				return loaderr.Errorf(blPath, "list at most one jelly underlay per cell", "match3: duplicate jelly at (%d,%d)", bl.X, bl.Y)
			}
			jellyCells[p] = true
			blockerCounts[BlockerJelly]++
		case BlockerIce, BlockerChain, BlockerCrate:
			if prev, exists := fgBlockers[p]; exists {
				return loaderr.Errorf(blPath, "place at most one foreground blocker (ice, chain, crate) per cell", "match3: cell (%d,%d) already has foreground blocker %q", bl.X, bl.Y, prev)
			}
			fgBlockers[p] = bl.Kind
			blockerCounts[bl.Kind]++
		default:
			return loaderr.Errorf(loaderr.Join(blPath, "kind"), "set blocker kind to jelly, ice, chain, or crate", "match3: unknown blocker kind %q", bl.Kind)
		}
	}

	itemCount := 0
	if len(l.Layout) > 0 {
		if len(l.Layout) != l.Height {
			return loaderr.Errorf("layout", fmt.Sprintf("provide %d rows in layout to match height", l.Height), "match3: layout has %d rows, want %d", len(l.Layout), l.Height)
		}
		for y, row := range l.Layout {
			tokens := strings.Fields(row)
			if len(tokens) != l.Width {
				return loaderr.Errorf(loaderr.Path("layout", y), fmt.Sprintf("provide %d space-separated cell tokens per row", l.Width), "match3: layout[%d] has %d tokens, want %d", y, len(tokens), l.Width)
			}
			for x, tok := range tokens {
				p := Point{X: x, Y: y}
				isHole := l.IsHole(x, y)
				isCrate := fgBlockers[p] == BlockerCrate
				if tok == "." {
					continue
				}
				if isHole {
					return loaderr.Errorf(loaderr.Path("layout", y), "use '.' for masked-out hole cells in layout", "match3: layout[%d][%d] places %q on a hole", y, x, tok)
				}
				if isCrate {
					return loaderr.Errorf(loaderr.Path("layout", y), "use '.' for crate cells in layout because crates occupy the cell", "match3: layout[%d][%d] places %q inside a crate", y, x, tok)
				}
				if tok == "?" {
					continue
				}
				if tok == "item" {
					itemCount++
					continue
				}
				if _, err := parseLayoutToken(tok, colorSet); err != nil {
					return loaderr.Errorf(loaderr.Path("layout", y), "use '.', '?', 'item', '<color>', '<color>:<special>', or 'special:<special>'", "match3: layout[%d][%d]: %v", y, x, err)
				}
			}
		}
	}

	seenExit := make(map[Point]bool, len(l.Exits))
	for i, ex := range l.Exits {
		exPath := loaderr.Path("exits", i)
		if ex.X < 0 || ex.X >= l.Width || ex.Y < 0 || ex.Y >= l.Height {
			return loaderr.Errorf(exPath, "place exits within board bounds", "match3: exit at (%d,%d) is out of bounds %dx%d", ex.X, ex.Y, l.Width, l.Height)
		}
		if l.IsHole(ex.X, ex.Y) {
			return loaderr.Errorf(exPath, "place exits only on playable cells ('.')", "match3: exit at (%d,%d) sits on a hole", ex.X, ex.Y)
		}
		p := Point(ex)
		if seenExit[p] {
			return loaderr.Errorf(exPath, "list each exit cell at most once", "match3: duplicate exit at (%d,%d)", ex.X, ex.Y)
		}
		seenExit[p] = true
	}

	if len(l.Goals) == 0 {
		return loaderr.Errorf("goals", "add at least one goal (score, collect, clear_jelly, bring_down, or clear_blocker)", "match3: level must define at least one goal")
	}
	type goalKey struct {
		kind    GoalKind
		color   string
		blocker BlockerKind
	}
	seenGoals := make(map[goalKey]bool, len(l.Goals))
	for i, g := range l.Goals {
		gPath := loaderr.Path("goals", i)
		switch g.Kind {
		case GoalScore:
			if g.Target < 1 {
				return loaderr.Errorf(loaderr.Join(gPath, "target"), "set target to a positive integer", "match3: score goal target %d must be >= 1", g.Target)
			}
			if g.Color != "" || g.Blocker != "" {
				return loaderr.Errorf(gPath, "omit color and blocker on score goals", "match3: score goal must not set color or blocker")
			}
		case GoalCollect:
			if g.Target < 1 {
				return loaderr.Errorf(loaderr.Join(gPath, "target"), "set target to a positive integer", "match3: collect goal target %d must be >= 1", g.Target)
			}
			if _, ok := colorSet[g.Color]; !ok {
				return loaderr.Errorf(loaderr.Join(gPath, "color"), "set color to a name listed in colors", "match3: collect goal references unknown color %q", g.Color)
			}
			if g.Blocker != "" {
				return loaderr.Errorf(loaderr.Join(gPath, "blocker"), "omit blocker on collect goals", "match3: collect goal must not set blocker")
			}
		case GoalClearJelly:
			if g.Target != 0 {
				return loaderr.Errorf(loaderr.Join(gPath, "target"), "omit target on clear_jelly goals (it always clears all jelly)", "match3: clear_jelly goal must omit target, got %d", g.Target)
			}
			if g.Color != "" || g.Blocker != "" {
				return loaderr.Errorf(gPath, "omit color and blocker on clear_jelly goals", "match3: clear_jelly goal must not set color or blocker")
			}
			if len(jellyCells) == 0 {
				return loaderr.Errorf(gPath, "place at least one jelly blocker on the board for a clear_jelly goal", "match3: clear_jelly goal requires at least one jelly blocker")
			}
		case GoalBringDown:
			if g.Target < 1 {
				return loaderr.Errorf(loaderr.Join(gPath, "target"), "set target to a positive integer", "match3: bring_down goal target %d must be >= 1", g.Target)
			}
			if g.Color != "" || g.Blocker != "" {
				return loaderr.Errorf(gPath, "omit color and blocker on bring_down goals", "match3: bring_down goal must not set color or blocker")
			}
			if itemCount < g.Target {
				return loaderr.Errorf(gPath, "place at least target 'item' tokens in layout for a bring_down goal", "match3: bring_down goal requires %d items in layout, found %d", g.Target, itemCount)
			}
		case GoalClearBlocker:
			if g.Target < 1 {
				return loaderr.Errorf(loaderr.Join(gPath, "target"), "set target to a positive integer", "match3: clear_blocker goal target %d must be >= 1", g.Target)
			}
			if g.Color != "" {
				return loaderr.Errorf(loaderr.Join(gPath, "color"), "omit color on clear_blocker goals", "match3: clear_blocker goal must not set color")
			}
			switch g.Blocker {
			case BlockerJelly, BlockerIce, BlockerChain, BlockerCrate:
			default:
				return loaderr.Errorf(loaderr.Join(gPath, "blocker"), "set blocker to jelly, ice, chain, or crate", "match3: clear_blocker goal has invalid blocker %q", g.Blocker)
			}
			if blockerCounts[g.Blocker] < g.Target {
				return loaderr.Errorf(gPath, "place at least target blockers of the requested kind on the board", "match3: clear_blocker goal requires %d %s blockers, found %d", g.Target, g.Blocker, blockerCounts[g.Blocker])
			}
		default:
			return loaderr.Errorf(loaderr.Join(gPath, "kind"), "set goal kind to score, collect, clear_jelly, bring_down, or clear_blocker", "match3: unknown goal kind %q", g.Kind)
		}
		gk := goalKey{kind: g.Kind, color: g.Color, blocker: g.Blocker}
		if seenGoals[gk] {
			return loaderr.Errorf(gPath, "define each distinct goal at most once", "match3: duplicate %s goal", g.Kind)
		}
		seenGoals[gk] = true
	}
	return nil
}

func validateColorName(name string) error {
	if name == "" {
		return fmt.Errorf("color name is empty")
	}
	if name == "." || name == "?" || name == "item" || name == "special" {
		return fmt.Errorf("color name %q is reserved", name)
	}
	if strings.ContainsAny(name, " \t\r\n:") {
		return fmt.Errorf("color name %q contains whitespace or ':'", name)
	}
	return nil
}

func parseLayoutToken(tok string, colorSet map[string]int) (Piece, error) {
	if tok == "." {
		return Piece{}, nil
	}
	if tok == "item" {
		return Piece{Item: true}, nil
	}
	if colorName, specName, hasColon := strings.Cut(tok, ":"); hasColon {
		if specName == "" {
			return Piece{}, fmt.Errorf("empty special name in token %q", tok)
		}
		if colorName == "special" {
			return Piece{Special: SpecialKind(specName)}, nil
		}
		id, ok := colorSet[colorName]
		if !ok {
			return Piece{}, fmt.Errorf("unknown color %q in token %q", colorName, tok)
		}
		return Piece{Color: id, Special: SpecialKind(specName)}, nil
	}
	id, ok := colorSet[tok]
	if !ok {
		return Piece{}, fmt.Errorf("unknown color %q", tok)
	}
	return Piece{Color: id}, nil
}
