package rts

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"go.yaml.in/yaml/v3"
)

const fixMapDoc = "write the RTS map as version: 1 YAML matching https://nsgo.games/schemas/rts-map.v1.json"

// MapVersion is the RTS map document schema version this package reads and writes.
const MapVersion = 1

// MapSchemaURL is where the JSON Schema of version 1 RTS map documents is published.
const MapSchemaURL = "https://nsgo.games/schemas/rts-map.v1.json"

// MapSchemaComment is the first line (*Map).Encode writes so YAML language servers validate and complete RTS map files automatically.
const MapSchemaComment = "# yaml-language-server: $schema=" + MapSchemaURL

// MapDoc is the versioned plain-text YAML document form of an RTS Map, storing per-cell flags and optional cliff levels as compact run-length encoded tokens in row-major order.
type MapDoc struct {
	// Version is the schema version; it must equal MapVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Name is an optional human-readable name for the map.
	Name string `yaml:"name,omitempty"`
	// Width is the map width in grid columns (at least 1, with Width*Height <= MaxMapCells).
	Width int `yaml:"width" schema:"required,minimum=1"`
	// Height is the map height in grid rows (at least 1, with Width*Height <= MaxMapCells).
	Height int `yaml:"height" schema:"required,minimum=1"`
	// CellSize is the width and height of one grid cell in world units (must be positive and finite).
	CellSize float32 `yaml:"cellSize" schema:"required,exclusiveMinimum=0"`
	// Origin is the optional world-space [x, y] top-left corner of cell (0, 0); omitted defaults to [0, 0].
	Origin []float32 `yaml:"origin,omitempty,flow" schema:"minItems=2,maxItems=2"`
	// FlagRuns holds run-length encoded cell flag tokens in row-major order whose counts sum to Width*Height. Each token is "<flags>" or "<flags>*<count>", where <flags> is "." for no flags or any non-duplicate combination of w (walkable), b (buildable), v (vision blocker), c (cliff), and r (ramp).
	FlagRuns []string `yaml:"flagRuns" schema:"required,minItems=1"`
	// CliffRuns optionally holds run-length encoded integer cliff levels ("<level>" or "<level>*<count>", level in -128..127) in row-major order whose counts sum to Width*Height; omitted when every cell is at cliff level 0.
	CliffRuns []string `yaml:"cliffRuns,omitempty"`
	// StartLocations lists named spawn locations in world coordinates.
	StartLocations []StartLocation `yaml:"startLocations,omitempty"`
	// Resources lists named resource sites in world coordinates.
	Resources []ResourceSite `yaml:"resources,omitempty"`
}

// ParseMap decodes and validates a YAML RTS map document. Unknown fields, trailing YAML documents, and invalid values fail with a *loaderr.Error carrying line, column, field path, and fix hint.
func ParseMap(data []byte) (*Map, error) {
	return ParseMapWith(data, "")
}

// ParseMapWith is ParseMap with an optional source file path attached to errors.
func ParseMapWith(data []byte, file string) (*Map, error) {
	m, err := parseMap(data)
	if err != nil {
		return nil, loaderr.Locate(err, file, data, fixMapDoc)
	}
	return m, nil
}

// LoadMap reads and parses an RTS map document from path on the local filesystem.
func LoadMap(path string) (*Map, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseMapWith(data, path)
}

// LoadMapFS reads and parses an RTS map document named name from fsys.
func LoadMapFS(fsys fs.FS, name string) (*Map, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	return ParseMapWith(data, name)
}

func parseMap(data []byte) (*Map, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixMapDoc, "rts: empty map document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc MapDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("rts: decode map: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, &loaderr.Error{
				Line:    trailingDocumentLine(data),
				Problem: "rts: unexpected trailing YAML document in map file",
				Fix:     "keep one YAML document in the map file; remove the trailing --- document",
			}
		}
		return nil, fmt.Errorf("rts: decode map: %w", err)
	}
	yamlzero.Normalize(&doc)
	return MapFromDoc(&doc)
}

// MapFromDoc validates doc and builds a runtime *Map from it.
func MapFromDoc(doc *MapDoc) (*Map, error) {
	if err := validateMapDoc(doc); err != nil {
		return nil, err
	}
	totalCells := doc.Width * doc.Height
	flags := make([]CellFlags, totalCells)
	pos := 0
	for _, tok := range doc.FlagRuns {
		f, count, err := parseFlagRunToken(tok)
		if err != nil {
			return nil, err
		}
		for k := range count {
			flags[pos+k] = f
		}
		pos += count
	}

	var cliffs []int8
	if len(doc.CliffRuns) > 0 {
		hasNonZero := false
		cliffs = make([]int8, totalCells)
		cpos := 0
		for _, tok := range doc.CliffRuns {
			lvl, count, err := parseCliffRunToken(tok)
			if err != nil {
				return nil, err
			}
			if lvl != 0 {
				hasNonZero = true
				for k := range count {
					cliffs[cpos+k] = lvl
				}
			}
			cpos += count
		}
		if !hasNonZero {
			cliffs = nil
		}
	}

	var origin math2d.Vec2
	if len(doc.Origin) == 2 {
		origin = math2d.Vec2{X: doc.Origin[0], Y: doc.Origin[1]}
	}

	m := &Map{
		Version:        doc.Version,
		Name:           doc.Name,
		Width:          doc.Width,
		Height:         doc.Height,
		CellSize:       doc.CellSize,
		Origin:         origin,
		StartLocations: append([]StartLocation(nil), doc.StartLocations...),
		Resources:      append([]ResourceSite(nil), doc.Resources...),
		flags:          flags,
		cliffs:         cliffs,
	}
	yamlzero.Normalize(m)
	return m, nil
}

// ToDoc converts m into its canonical deterministic MapDoc representation after validating m.
func (m *Map) ToDoc() (*MapDoc, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	clean := yamlzero.Clean(m)
	totalCells := clean.Width * clean.Height

	var flagRuns []string
	if len(clean.flags) == totalCells {
		flagRuns = encodeFlagRuns(clean.flags)
	} else {
		flagRuns = []string{formatFlagRunToken(DefaultCellFlags, totalCells)}
	}

	var cliffRuns []string
	if len(clean.cliffs) == totalCells && hasNonZeroCliffs(clean.cliffs) {
		cliffRuns = encodeCliffRuns(clean.cliffs)
	}

	var origin []float32
	if clean.Origin.X != 0 || clean.Origin.Y != 0 {
		origin = []float32{clean.Origin.X, clean.Origin.Y}
	}

	doc := &MapDoc{
		Version:        clean.Version,
		Name:           clean.Name,
		Width:          clean.Width,
		Height:         clean.Height,
		CellSize:       clean.CellSize,
		Origin:         origin,
		FlagRuns:       flagRuns,
		CliffRuns:      cliffRuns,
		StartLocations: append([]StartLocation(nil), clean.StartLocations...),
		Resources:      append([]ResourceSite(nil), clean.Resources...),
	}
	return doc, nil
}

// Encode validates m and writes it as deterministic 2-space YAML prefixed with MapSchemaComment.
func (m *Map) Encode() ([]byte, error) {
	doc, err := m.ToDoc()
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(MapSchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(doc)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("rts: encode map: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("rts: encode map: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate reports the first problem with m as a *loaderr.Error naming the offending field.
func (m *Map) Validate() error {
	if m == nil {
		return loaderr.Errorf("", fixMapDoc, "rts: nil map document")
	}
	if err := validateMapHeader(m.Version, m.Width, m.Height, m.CellSize); err != nil {
		return err
	}
	if !finite(m.Origin.X) {
		return loaderr.Errorf("origin[0]", "set origin[0] to a finite number", "rts: map origin X must be finite, got %v", m.Origin.X)
	}
	if !finite(m.Origin.Y) {
		return loaderr.Errorf("origin[1]", "set origin[1] to a finite number", "rts: map origin Y must be finite, got %v", m.Origin.Y)
	}
	totalCells := m.Width * m.Height
	if len(m.flags) != 0 && len(m.flags) != totalCells {
		return loaderr.Errorf("flagRuns", fmt.Sprintf("ensure cell flags cover all %d cells", totalCells), "rts: map has %d flag cells, want %d", len(m.flags), totalCells)
	}
	for i, f := range m.flags {
		if f&^allCellFlags != 0 {
			return loaderr.Errorf("flagRuns", "use only defined CellFlags bits", "rts: cell %d has unknown flag bits 0x%x", i, uint8(f&^allCellFlags))
		}
	}
	if len(m.cliffs) != 0 && len(m.cliffs) != totalCells {
		return loaderr.Errorf("cliffRuns", fmt.Sprintf("ensure cliff levels cover all %d cells", totalCells), "rts: map has %d cliff cells, want %d", len(m.cliffs), totalCells)
	}
	return validateMapSites(m.Width, m.Height, m.CellSize, m.Origin, m.StartLocations, m.Resources)
}

func validateMapDoc(doc *MapDoc) error {
	if doc == nil {
		return loaderr.Errorf("", fixMapDoc, "rts: nil map document")
	}
	if err := validateMapHeader(doc.Version, doc.Width, doc.Height, doc.CellSize); err != nil {
		return err
	}
	var origin math2d.Vec2
	if doc.Origin != nil {
		if len(doc.Origin) != 2 {
			return loaderr.Errorf("origin", "provide exactly 2 finite numbers [x, y] for origin or omit it", "rts: map origin has %d values, want 2", len(doc.Origin))
		}
		if !finite(doc.Origin[0]) {
			return loaderr.Errorf("origin[0]", "set origin[0] to a finite number", "rts: map origin[0] must be finite, got %v", doc.Origin[0])
		}
		if !finite(doc.Origin[1]) {
			return loaderr.Errorf("origin[1]", "set origin[1] to a finite number", "rts: map origin[1] must be finite, got %v", doc.Origin[1])
		}
		origin = math2d.Vec2{X: doc.Origin[0], Y: doc.Origin[1]}
	}

	expectedCells := doc.Width * doc.Height
	if len(doc.FlagRuns) == 0 {
		return loaderr.Errorf("flagRuns", fmt.Sprintf("provide flagRuns tokens whose counts sum to %d", expectedCells), "rts: map flagRuns must not be empty")
	}
	total := 0
	for i, tok := range doc.FlagRuns {
		_, count, err := parseFlagRunToken(tok)
		if err != nil {
			return loaderr.Errorf(loaderr.Path("flagRuns", i), `write each run as "<flags>" or "<flags>*<count>" using "." or letters from "wbvcr"`, "rts: invalid flag run token %q: %v", tok, err)
		}
		if count > expectedCells-total {
			return loaderr.Errorf(loaderr.Path("flagRuns", i), fmt.Sprintf("adjust flagRuns counts so they sum to %d", expectedCells), "rts: flagRuns exceed map cell count (%d)", expectedCells)
		}
		total += count
	}
	if total != expectedCells {
		return loaderr.Errorf("flagRuns", fmt.Sprintf("adjust flagRuns counts so they sum to %d", expectedCells), "rts: flagRuns cover %d cells, want %d", total, expectedCells)
	}

	if len(doc.CliffRuns) > 0 {
		cliffTotal := 0
		for i, tok := range doc.CliffRuns {
			_, count, err := parseCliffRunToken(tok)
			if err != nil {
				return loaderr.Errorf(loaderr.Path("cliffRuns", i), fmt.Sprintf(`write each run as "<level>" or "<level>*<count>" with level in %d..%d`, MinCliffLevel, MaxCliffLevel), "rts: invalid cliff run token %q: %v", tok, err)
			}
			if count > expectedCells-cliffTotal {
				return loaderr.Errorf(loaderr.Path("cliffRuns", i), fmt.Sprintf("adjust cliffRuns counts so they sum to %d", expectedCells), "rts: cliffRuns exceed map cell count (%d)", expectedCells)
			}
			cliffTotal += count
		}
		if cliffTotal != expectedCells {
			return loaderr.Errorf("cliffRuns", fmt.Sprintf("adjust cliffRuns counts so they sum to %d", expectedCells), "rts: cliffRuns cover %d cells, want %d", cliffTotal, expectedCells)
		}
	}

	return validateMapSites(doc.Width, doc.Height, doc.CellSize, origin, doc.StartLocations, doc.Resources)
}

func validateMapHeader(version, width, height int, cellSize float32) error {
	if version != MapVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", MapVersion), "rts: unsupported map version %d (want %d)", version, MapVersion)
	}
	if width <= 0 {
		return loaderr.Errorf("width", "set width to a positive integer", "rts: map width must be positive, got %d", width)
	}
	if height <= 0 {
		return loaderr.Errorf("height", "set height to a positive integer", "rts: map height must be positive, got %d", height)
	}
	if height > MaxMapCells/width {
		return loaderr.Errorf("height", fmt.Sprintf("keep width * height at most %d", MaxMapCells), "rts: map size %dx%d exceeds maximum %d cells", width, height, MaxMapCells)
	}
	if !(cellSize > 0) || !finite(cellSize) {
		return loaderr.Errorf("cellSize", "set cellSize to a positive finite number", "rts: map cellSize must be positive and finite, got %v", cellSize)
	}
	return nil
}

func validateMapSites(width, height int, cellSize float32, origin math2d.Vec2, starts []StartLocation, resources []ResourceSite) error {
	minX := origin.X
	minY := origin.Y
	spanX := float32(float32(width) * cellSize)
	spanY := float32(float32(height) * cellSize)
	maxX := origin.X + spanX
	maxY := origin.Y + spanY
	if !finite(spanX) || !finite(maxX) || !(maxX > minX) {
		return loaderr.Errorf("cellSize", "use smaller width, origin, or cellSize so the map X extent stays finite in float32", "rts: map world X extent [%v, %v) is not representable in float32", minX, maxX)
	}
	if !finite(spanY) || !finite(maxY) || !(maxY > minY) {
		return loaderr.Errorf("cellSize", "use smaller height, origin, or cellSize so the map Y extent stays finite in float32", "rts: map world Y extent [%v, %v) is not representable in float32", minY, maxY)
	}

	seenStarts := make(map[string]bool, len(starts))
	for i, s := range starts {
		base := loaderr.Path("startLocations", i)
		if s.Name == "" {
			return loaderr.Errorf(loaderr.Join(base, "name"), "give the start location a non-empty name", "rts: startLocations[%d] has no name", i)
		}
		if seenStarts[s.Name] {
			return loaderr.Errorf(loaderr.Join(base, "name"), "give each start location a unique name", "rts: duplicate start location name %q", s.Name)
		}
		seenStarts[s.Name] = true
		if s.Team < 0 {
			return loaderr.Errorf(loaderr.Join(base, "team"), "set team to a non-negative integer", "rts: start location %q has negative team %d", s.Name, s.Team)
		}
		if !finite(s.X) {
			return loaderr.Errorf(loaderr.Join(base, "x"), "set x to a finite coordinate inside map bounds", "rts: start location %q has non-finite x %v", s.Name, s.X)
		}
		if !finite(s.Y) {
			return loaderr.Errorf(loaderr.Join(base, "y"), "set y to a finite coordinate inside map bounds", "rts: start location %q has non-finite y %v", s.Name, s.Y)
		}
		if _, in := cellAt(math2d.Vec2{X: s.X, Y: minY}, origin, cellSize, width, height); !in {
			return loaderr.Errorf(loaderr.Join(base, "x"), fmt.Sprintf("place x within [%v, %v)", minX, maxX), "rts: start location %q x=%v is outside map bounds [%v, %v)", s.Name, s.X, minX, maxX)
		}
		if _, in := cellAt(math2d.Vec2{X: minX, Y: s.Y}, origin, cellSize, width, height); !in {
			return loaderr.Errorf(loaderr.Join(base, "y"), fmt.Sprintf("place y within [%v, %v)", minY, maxY), "rts: start location %q y=%v is outside map bounds [%v, %v)", s.Name, s.Y, minY, maxY)
		}
	}

	seenResources := make(map[string]bool, len(resources))
	for i, r := range resources {
		base := loaderr.Path("resources", i)
		if r.Name == "" {
			return loaderr.Errorf(loaderr.Join(base, "name"), "give the resource site a non-empty name", "rts: resources[%d] has no name", i)
		}
		if seenResources[r.Name] {
			return loaderr.Errorf(loaderr.Join(base, "name"), "give each resource site a unique name", "rts: duplicate resource site name %q", r.Name)
		}
		seenResources[r.Name] = true
		if r.Kind == "" {
			return loaderr.Errorf(loaderr.Join(base, "kind"), "set kind to a non-empty resource type name", "rts: resource site %q has no kind", r.Name)
		}
		if r.Amount < 0 {
			return loaderr.Errorf(loaderr.Join(base, "amount"), "set amount to a non-negative integer", "rts: resource site %q has negative amount %d", r.Name, r.Amount)
		}
		if !finite(r.X) {
			return loaderr.Errorf(loaderr.Join(base, "x"), "set x to a finite coordinate inside map bounds", "rts: resource site %q has non-finite x %v", r.Name, r.X)
		}
		if !finite(r.Y) {
			return loaderr.Errorf(loaderr.Join(base, "y"), "set y to a finite coordinate inside map bounds", "rts: resource site %q has non-finite y %v", r.Name, r.Y)
		}
		if _, in := cellAt(math2d.Vec2{X: r.X, Y: minY}, origin, cellSize, width, height); !in {
			return loaderr.Errorf(loaderr.Join(base, "x"), fmt.Sprintf("place x within [%v, %v)", minX, maxX), "rts: resource site %q x=%v is outside map bounds [%v, %v)", r.Name, r.X, minX, maxX)
		}
		if _, in := cellAt(math2d.Vec2{X: minX, Y: r.Y}, origin, cellSize, width, height); !in {
			return loaderr.Errorf(loaderr.Join(base, "y"), fmt.Sprintf("place y within [%v, %v)", minY, maxY), "rts: resource site %q y=%v is outside map bounds [%v, %v)", r.Name, r.Y, minY, maxY)
		}
	}
	return nil
}

func encodeFlagRuns(flags []CellFlags) []string {
	if len(flags) == 0 {
		return nil
	}
	runs := make([]string, 0, 16)
	cur := flags[0] & allCellFlags
	count := 1
	for i := 1; i < len(flags); i++ {
		f := flags[i] & allCellFlags
		if f == cur {
			count++
			continue
		}
		runs = append(runs, formatFlagRunToken(cur, count))
		cur = f
		count = 1
	}
	runs = append(runs, formatFlagRunToken(cur, count))
	return runs
}

func formatFlagRunToken(f CellFlags, count int) string {
	s := f.String()
	if count == 1 {
		return s
	}
	return s + "*" + strconv.Itoa(count)
}

func parseFlagRunToken(tok string) (CellFlags, int, error) {
	flagStr, countStr, hasStar := strings.Cut(tok, "*")
	if flagStr == "" {
		return 0, 0, fmt.Errorf("missing cell flags")
	}
	var flags CellFlags
	if flagStr != "." {
		for i := range len(flagStr) {
			var bit CellFlags
			switch flagStr[i] {
			case 'w':
				bit = CellWalkable
			case 'b':
				bit = CellBuildable
			case 'v':
				bit = CellVisionBlocker
			case 'c':
				bit = CellCliff
			case 'r':
				bit = CellRamp
			default:
				return 0, 0, fmt.Errorf("unknown flag character %q", flagStr[i])
			}
			if flags&bit != 0 {
				return 0, 0, fmt.Errorf("duplicate flag character %q", flagStr[i])
			}
			flags |= bit
		}
	}
	count, err := parseRunCount(countStr, hasStar)
	if err != nil {
		return 0, 0, err
	}
	return flags, count, nil
}

func hasNonZeroCliffs(cliffs []int8) bool {
	for _, c := range cliffs {
		if c != 0 {
			return true
		}
	}
	return false
}

func encodeCliffRuns(cliffs []int8) []string {
	if len(cliffs) == 0 {
		return nil
	}
	runs := make([]string, 0, 16)
	cur := cliffs[0]
	count := 1
	for i := 1; i < len(cliffs); i++ {
		if cliffs[i] == cur {
			count++
			continue
		}
		runs = append(runs, formatCliffRunToken(cur, count))
		cur = cliffs[i]
		count = 1
	}
	runs = append(runs, formatCliffRunToken(cur, count))
	return runs
}

func formatCliffRunToken(level int8, count int) string {
	s := strconv.Itoa(int(level))
	if count == 1 {
		return s
	}
	return s + "*" + strconv.Itoa(count)
}

func parseCliffRunToken(tok string) (int8, int, error) {
	lvlStr, countStr, hasStar := strings.Cut(tok, "*")
	if lvlStr == "" {
		return 0, 0, fmt.Errorf("missing cliff level")
	}
	if lvlStr[0] == '+' {
		return 0, 0, fmt.Errorf("invalid cliff level %q", lvlStr)
	}
	lvl, err := strconv.ParseInt(lvlStr, 10, 8)
	if err != nil {
		return 0, 0, fmt.Errorf("invalid cliff level %q (want %d..%d)", lvlStr, MinCliffLevel, MaxCliffLevel)
	}
	count, err := parseRunCount(countStr, hasStar)
	if err != nil {
		return 0, 0, err
	}
	return int8(lvl), count, nil
}

func parseRunCount(countStr string, hasStar bool) (int, error) {
	if !hasStar {
		return 1, nil
	}
	if countStr == "" || countStr[0] < '1' || countStr[0] > '9' {
		return 0, fmt.Errorf("invalid run count %q", countStr)
	}
	count, err := strconv.Atoi(countStr)
	if err != nil || count < 1 {
		return 0, fmt.Errorf("invalid run count %q", countStr)
	}
	return count, nil
}

func trailingDocumentLine(data []byte) int {
	sawContent := false
	for i, line := range bytes.Split(data, []byte("\n")) {
		if rest, ok := bytes.CutPrefix(line, []byte("---")); ok && (len(rest) == 0 || rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\r') {
			if sawContent {
				return i + 1
			}
			continue
		}
		if t := bytes.TrimSpace(line); len(t) > 0 && t[0] != '#' {
			sawContent = true
		}
	}
	return 0
}
