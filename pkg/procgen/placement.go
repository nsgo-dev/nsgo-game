package procgen

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"go.yaml.in/yaml/v3"
)

const fixPlacement = "write the placement file as version: 1 YAML with a seed and sampler or filter steps"

// PlacementVersion is the placement file schema version this package reads and writes.
const PlacementVersion = 1

// Sampler names: a step with one of these as its sampler creates a point set.
const (
	// SamplerGrid places points on a regular lattice of cells over the area.
	SamplerGrid = "grid"
	// SamplerPoisson fills the area with points no closer than the step's minDistance to each other (Poisson disk sampling).
	SamplerPoisson = "poisson"
	// SamplerShape places count random points inside the union of the step's shapes, optionally no closer than minDistance to each other.
	SamplerShape = "shape"
	// SamplerTiles places a point on every cell of the input tilemap's layer that holds a tile, or one of the step's tiles when it lists them, optionally keeping count of them.
	SamplerTiles = "tiles"
	// SamplerSurface scatters points across the input terrain heightmap's XZ footprint using density, spacing or minDistance, recording each point's terrain height and surface normal. With foliageSeed it scatters them as world3d.Scatter does for a foliage layer.
	SamplerSurface = "surface"
	// SamplerPath samples points at regular arc-length intervals along a named BezierPath from PlacementInput.Paths, shifted laterally by offset along the path normal.
	SamplerPath = "path"
)

// Filter names: a step with one of these as its filter reads the point set of an earlier step named by input and keeps some of its points.
const (
	// FilterDensity keeps each point with probability density, scaled by a density map when densityMap is set and by seeded noise when noiseFrequency is set.
	FilterDensity = "density"
	// FilterDistanceTo keeps the points whose nearest point in the set named by to lies between minDistance and maxDistance.
	FilterDistanceTo = "distanceTo"
	// FilterSubtract drops the points inside any of the step's shapes.
	FilterSubtract = "subtract"
	// FilterAttribute keeps the points whose cell in the input tilemap's layer holds a tile whose custom data attribute equals one of the step's values.
	FilterAttribute = "attribute"
	// FilterSlope keeps the points whose terrain surface slope in degrees lies between minSlope and maxSlope.
	FilterSlope = "slope"
	// FilterHeight keeps the points whose terrain elevation lies between minHeight and maxHeight.
	FilterHeight = "height"
)

// Placement is a procedural placement file, usually named *.placement.yaml: an ordered list of steps that each write a named point set, either by sampling an area or shapes or by filtering an earlier step's set, and optionally transform its points and name the prefabs to spawn at them, for example:
//
//	version: 1
//	seed: 7
//	steps:
//	  - id: scatter
//	    sampler: poisson
//	    minDistance: 2
//	  - id: trees
//	    filter: subtract
//	    input: scatter
//	    shapes:
//	      - circle: {x: 10, y: 10, radius: 4}
//	    rotation: [0, 360]
//	    prefab: tree
//
// Points runs the steps over an area and, for tiles and attribute steps, a tilemap.
type Placement struct {
	// Version is the schema version; it must equal PlacementVersion.
	Version int `yaml:"version"`
	// Seed seeds every step's random stream. Each step forks its own stream from Seed by its ID, so adding, removing or reordering steps leaves the points of the others unchanged.
	Seed uint64 `yaml:"seed"`
	// Steps lists the steps in the order Points runs them. A step may read only the sets of steps before it.
	Steps []PlacementStep `yaml:"steps"`
}

// PlacementStep is one step of a Placement. It has exactly one of Sampler and Filter; each field below names the samplers and filters that read it, and a field set on a step that does not read it is refused.
type PlacementStep struct {
	// ID names the step and the point set it writes; it must be non-empty and unique. It prefixes the IDs of the step's points and names the step's random stream.
	ID string `yaml:"id"`
	// Sampler selects how the step samples points: SamplerGrid, SamplerPoisson, SamplerShape, SamplerTiles, SamplerSurface or SamplerPath.
	Sampler string `yaml:"sampler,omitempty"`
	// Filter selects how the step filters the set named by Input: FilterDensity, FilterDistanceTo, FilterSubtract, FilterAttribute, FilterSlope or FilterHeight.
	Filter string `yaml:"filter,omitempty"`
	// Input names the earlier step whose set a filter reads; filters only, required.
	Input string `yaml:"input,omitempty"`
	// To names the earlier step whose set FilterDistanceTo measures distances to; required there.
	To string `yaml:"to,omitempty"`
	// Path names the BezierPath in PlacementInput.Paths that SamplerPath samples; required there.
	Path string `yaml:"path,omitempty"`
	// Spacing is the distance between samples: an integer of at least 1 for SamplerGrid (0 means 1), a positive arc-length interval along the curve for SamplerPath (required), or a positive world-space average spacing for SamplerSurface (equivalent to density = 1 / spacing^2).
	Spacing float64 `yaml:"spacing,omitempty"`
	// Offset shifts each SamplerPath point laterally along the path's right-hand normal (negative shifts left). Path only.
	Offset float64 `yaml:"offset,omitempty"`
	// Count is how many points to keep or place. A grid, tiles, surface or path step keeps Count of its points chosen at random (0 keeps all, and a Count above the number of points keeps all); a shape step places Count points and requires it.
	Count int `yaml:"count,omitempty"`
	// MinDistance is a distance in cells or world units: the minimum spacing between a poisson step's points (required, positive), Poisson disk spacing on a surface step, an optional minimum spacing between a shape step's points, or the distance below which FilterDistanceTo drops a point.
	MinDistance float64 `yaml:"minDistance,omitempty"`
	// MaxDistance is the distance above which FilterDistanceTo drops a point; 0 means no limit. FilterDistanceTo needs MinDistance or MaxDistance.
	MaxDistance float64 `yaml:"maxDistance,omitempty"`
	// Shapes are the areas a shape step samples inside (their union) or a subtract filter removes points from; required by both.
	Shapes []PlacementShape `yaml:"shapes,omitempty"`
	// Layer names the tile layer of the input tilemap that SamplerTiles samples and FilterAttribute reads; required by both.
	Layer string `yaml:"layer,omitempty"`
	// Tiles lists the global tile IDs (GIDs, without flip flags) whose cells SamplerTiles samples; empty means every cell that holds a tile. Tiles only.
	Tiles []uint32 `yaml:"tiles,omitempty,flow"`
	// Attribute names the custom data layer, declared by the input tilemap's tilesets, whose value FilterAttribute compares; required there.
	Attribute string `yaml:"attribute,omitempty"`
	// Values lists the strings, numbers or booleans FilterAttribute accepts: a point is kept when its cell's attribute equals one of them, numbers comparing by value whether written as integers or not. Required there.
	Values []any `yaml:"values,omitempty,flow"`
	// Density is the probability in (0, 1] that FilterDensity keeps a point (required there), or the candidate instances per square unit for SamplerSurface (positive).
	Density float64 `yaml:"density,omitempty"`
	// DensityMap names a grayscale density map in PlacementInput.DensityMaps (or on PlacementInput.Heightmap.FoliageDensity) that scales FilterDensity's keep probability at each point, or that thins a surface step with foliageSeed as a foliage layer's densityMap does. Density filters and surface steps with foliageSeed only.
	DensityMap string `yaml:"densityMap,omitempty"`
	// FoliageSeed makes a surface step with density or spacing scatter its points exactly as world3d.Scatter does for a foliage layer with this seed, instead of from the placement's seed: 16-unit chunks from the heightmap's minimum corner, each drawn from its own stream, with each point's rotation in [0, 360) degrees, its scale from the step's scale range, and its densityMap draw taken from the same stream. PlacementFromFoliage sets it so a converted foliage file places the instances the scene renderer draws. Surface only; it cannot be combined with minDistance or rotation.
	FoliageSeed *uint64 `yaml:"foliageSeed,omitempty"`
	// NoiseFrequency, when positive, scales FilterDensity's probability at each point by seeded simplex noise sampled at the point times NoiseFrequency and mapped to [0, 1], so points thin out in patches instead of evenly.
	NoiseFrequency float64 `yaml:"noiseFrequency,omitempty"`
	// MinSlope is the minimum terrain surface slope in degrees [0, 90] kept by FilterSlope.
	MinSlope *float64 `yaml:"minSlope,omitempty"`
	// MaxSlope is the maximum terrain surface slope in degrees [0, 90] kept by FilterSlope.
	MaxSlope *float64 `yaml:"maxSlope,omitempty"`
	// MinHeight is the minimum terrain elevation kept by FilterHeight.
	MinHeight *float64 `yaml:"minHeight,omitempty"`
	// MaxHeight is the maximum terrain elevation kept by FilterHeight.
	MaxHeight *float64 `yaml:"maxHeight,omitempty"`
	// Rotation is a [min, max] range in degrees; each point of the step gets a rotation drawn uniformly from it. Any step except a surface step with foliageSeed, which draws its own.
	Rotation []float64 `yaml:"rotation,omitempty,flow"`
	// Scale is a [min, max] range of positive factors; each point of the step gets a scale drawn uniformly from it, from the foliage stream on a surface step with foliageSeed. Any step.
	Scale []float64 `yaml:"scale,omitempty,flow"`
	// Jitter moves each point of the step by a random offset inside a circle of this radius in cells or world units. Any step.
	Jitter float64 `yaml:"jitter,omitempty"`
	// AlignToNormal blends each point's up vector from upright (+Y) at 0 to the terrain surface normal at 1 when a heightmap is supplied. Must be in [0, 1]. Any step.
	AlignToNormal float64 `yaml:"alignToNormal,omitempty"`
	// Tilt is a [min, max] range of angles in degrees, each in [0, 180]; each point of the step leans its up axis by an angle drawn uniformly from it about a horizontal axis of random direction, after Rotation and before AlignToNormal, so tilt: [0, 20] keeps every up axis within 20 degrees of the aligned up vector. Any step; read by 3D runners.
	Tilt []float64 `yaml:"tilt,omitempty,flow"`
	// HeightOffset is a [min, max] range in world units; each point of the step is raised by an offset drawn uniformly from it above its terrain height, so negative values sink it. Any step; read by 3D runners.
	HeightOffset []float64 `yaml:"heightOffset,omitempty,flow"`
	// Prefab names the one prefab to spawn at each of the step's points. A step with Prefab, Mesh, Tile or Spawn adds its points to Points' result; a step with none only feeds later steps.
	Prefab string `yaml:"prefab,omitempty"`
	// Mesh names the one 3D mesh or model path (such as "models/pine.glb" or "box") to spawn at each of the step's points.
	Mesh string `yaml:"mesh,omitempty"`
	// Tile is the global tile ID (GID, without flip flags) to spawn at each of the step's points.
	Tile uint32 `yaml:"tile,omitempty"`
	// Spawn is a weighted list of prefabs, meshes or tiles; each point spawns one of them, chosen at random by weight. It replaces Prefab, Mesh or Tile when a step spawns more than one kind.
	Spawn []PlacementSpawn `yaml:"spawn,omitempty"`
}

// PlacementShape is a circle or a polygon in cell coordinates; exactly one of its fields is set.
type PlacementShape struct {
	// Circle is a disc.
	Circle *PlacementCircle `yaml:"circle,omitempty,flow"`
	// Polygon lists at least three [x, y] vertices of a simple polygon, in either winding; a point is inside by the even-odd rule.
	Polygon [][2]float64 `yaml:"polygon,omitempty,flow"`
}

// PlacementCircle is a disc of Radius centered on X, Y.
type PlacementCircle struct {
	X      float64 `yaml:"x"`
	Y      float64 `yaml:"y"`
	Radius float64 `yaml:"radius"`
}

// PlacementSpawn is one entry of a step's weighted spawn list; exactly one of Prefab, Mesh or Tile is set.
type PlacementSpawn struct {
	// Prefab names the prefab to spawn.
	Prefab string `yaml:"prefab,omitempty"`
	// Mesh names the 3D mesh or model asset path to spawn.
	Mesh string `yaml:"mesh,omitempty"`
	// Tile is the global tile ID (GID, without flip flags) to spawn.
	Tile uint32 `yaml:"tile,omitempty"`
	// Weight is the entry's relative chance, a positive number; 0 or absent means 1.
	Weight float64 `yaml:"weight,omitempty"`
}

// PlacementPoint is one point a Placement step produced.
type PlacementPoint struct {
	// X and Y are the point's horizontal position in cells (2D) or world XZ units (on a heightmap, where Y is world Z).
	X, Y float32
	// Height is the terrain surface elevation (world Y) sampled from PlacementInput.Heightmap; 0 when no heightmap is supplied.
	Height float32
	// Rotation is the point's rotation in degrees (the yaw about its up axis in 3D); 0 unless a step set Rotation.
	Rotation float32
	// Tilt is how far in degrees the point leans its up axis away from Normal (or world up when Normal is zero); 0 unless a step set Tilt.
	Tilt float32
	// TiltAxis is the direction in degrees of the horizontal axis the point leans about, measured in the XZ plane from +X toward +Z; 0 unless a step set Tilt.
	TiltAxis float32
	// HeightOffset is the vertical offset in world units added to Height when the point spawns in 3D, negative to sink it; 0 unless a step set HeightOffset.
	HeightOffset float32
	// Scale is the point's uniform scale; 1 unless a step set Scale.
	Scale float32
	// Normal is the point's aligned up vector when PlacementInput.Heightmap is supplied (upright (0, 1, 0) unless AlignToNormal > 0), or the zero vector when no heightmap is supplied.
	Normal math3d.Vec3
	// ID identifies the point. A seamless step's point is named by the step's ID, an at sign and the world anchor it was sampled at, the same in Points and in every PointsForCell run: "trees@4,8" for the grid or tile cell (4, 8), "trees@3,-1-7" for the eighth point of poisson tile or surface chunk (3, -1), and "trees@12" for the thirteenth sample along a path. A point of a step that is not seamless (see PointsForCell) is named by the step's ID, a dash and its index within the step, such as "trees-3", or "trees@1,2-3" in a PointsForCell run for cell (1, 2).
	ID string
	// Step is the ID of the step that produced the point.
	Step string
	// Prefab is the prefab to spawn at the point, when the step spawns prefabs.
	Prefab string
	// Mesh is the 3D mesh or model path to spawn at the point, when the step spawns meshes.
	Mesh string
	// Tile is the global tile ID to spawn at the point, when the step spawns tiles.
	Tile uint32
}

// ParsePlacement decodes and validates a YAML placement file. Unknown fields and trailing YAML documents are rejected.
func ParsePlacement(data []byte) (*Placement, error) {
	p, err := parsePlacement(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixPlacement)
	}
	return p, nil
}

func parsePlacement(data []byte) (*Placement, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixPlacement, "procgen: empty placement document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var p Placement
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("procgen: decode placement: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the placement file; remove the trailing --- document", "procgen: unexpected trailing YAML document in placement")
		}
		return nil, fmt.Errorf("procgen: decode placement: %w", err)
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// EncodePlacement validates p and writes it as 2-space YAML with fields in a fixed order and steps in their given order, so ParsePlacement followed by EncodePlacement reproduces a file EncodePlacement wrote.
func EncodePlacement(p *Placement) ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(p); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("procgen: encode placement: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("procgen: encode placement: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate checks p against the version 1 schema: the version, at least one step and one that spawns, unique non-empty step IDs, exactly one known sampler or filter per step with the fields it reads and no others, inputs that name earlier steps, finite numbers in range, well-formed shapes, tile layers named where read, global tile IDs, attribute values that are strings, finite numbers or booleans, slope/height bounds, alignToNormal in [0, 1], tilt within [0, 180] degrees, finite heightOffset ranges, and at most one of prefab, mesh, tile or a weighted spawn list. It does not check external inputs (tilemap, heightmap, density maps or paths), which Points receives.
func (p *Placement) Validate() error {
	if p.Version != PlacementVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", PlacementVersion), "procgen: unsupported placement version %d (want %d)", p.Version, PlacementVersion)
	}
	if len(p.Steps) == 0 {
		return loaderr.Errorf("steps", "add at least one step under steps", "procgen: placement has no steps")
	}
	seen := make(map[string]bool, len(p.Steps))
	spawns := false
	for i := range p.Steps {
		s := &p.Steps[i]
		sPath := loaderr.Path("steps", i)
		if s.ID == "" {
			return loaderr.Errorf(loaderr.Join(sPath, "id"), "give the step a non-empty id", "procgen: placement step %d has no id", i)
		}
		if seen[s.ID] {
			return loaderr.Errorf(loaderr.Join(sPath, "id"), "give each step a unique id", "procgen: duplicate placement step %q", s.ID)
		}
		if err := s.validate(sPath, seen); err != nil {
			return err
		}
		seen[s.ID] = true
		spawns = spawns || s.spawns()
	}
	if !spawns {
		return loaderr.Errorf("steps", "give at least one step a prefab, mesh, tile or a spawn list", "procgen: no placement step spawns anything")
	}
	return nil
}

func (s *PlacementStep) spawns() bool {
	return s.Prefab != "" || s.Mesh != "" || s.Tile != 0 || len(s.Spawn) > 0
}

// stepField is one optional field of a step, with whether it is set, for refusing fields the step's sampler or filter does not read.
type stepField struct {
	name string
	set  bool
}

func (s *PlacementStep) kindFields() []stepField {
	return []stepField{
		{"input", s.Input != ""},
		{"to", s.To != ""},
		{"path", s.Path != ""},
		{"spacing", s.Spacing != 0},
		{"offset", s.Offset != 0},
		{"count", s.Count != 0},
		{"minDistance", s.MinDistance != 0},
		{"maxDistance", s.MaxDistance != 0},
		{"shapes", len(s.Shapes) > 0},
		{"density", s.Density != 0},
		{"densityMap", s.DensityMap != ""},
		{"foliageSeed", s.FoliageSeed != nil},
		{"noiseFrequency", s.NoiseFrequency != 0},
		{"layer", s.Layer != ""},
		{"tiles", len(s.Tiles) > 0},
		{"attribute", s.Attribute != ""},
		{"values", len(s.Values) > 0},
		{"minSlope", s.MinSlope != nil},
		{"maxSlope", s.MaxSlope != nil},
		{"minHeight", s.MinHeight != nil},
		{"maxHeight", s.MaxHeight != nil},
	}
}

// kindReads lists the kind-specific fields each sampler and filter reads.
var kindReads = map[string][]string{
	SamplerGrid:      {"spacing", "count"},
	SamplerPoisson:   {"minDistance"},
	SamplerShape:     {"shapes", "count", "minDistance"},
	SamplerTiles:     {"layer", "tiles", "count"},
	SamplerSurface:   {"density", "spacing", "minDistance", "count", "foliageSeed", "densityMap"},
	SamplerPath:      {"path", "spacing", "offset", "count"},
	FilterDensity:    {"input", "density", "densityMap", "noiseFrequency"},
	FilterDistanceTo: {"input", "to", "minDistance", "maxDistance"},
	FilterSubtract:   {"input", "shapes"},
	FilterAttribute:  {"input", "layer", "attribute", "values"},
	FilterSlope:      {"input", "minSlope", "maxSlope"},
	FilterHeight:     {"input", "minHeight", "maxHeight"},
}

func (s *PlacementStep) validate(sPath string, earlier map[string]bool) error {
	at := func(parts ...any) string { return loaderr.Join(sPath, parts...) }
	errf := func(path, fix, format string, args ...any) error {
		return loaderr.Errorf(path, fix, "procgen: placement step %q "+format, append([]any{s.ID}, args...)...)
	}
	var kind string
	switch {
	case s.Sampler != "" && s.Filter != "":
		return errf(at("filter"), "keep either sampler or filter, not both", "has both a sampler and a filter")
	case s.Sampler != "":
		kind = s.Sampler
		if kind != SamplerGrid && kind != SamplerPoisson && kind != SamplerShape && kind != SamplerTiles && kind != SamplerSurface && kind != SamplerPath {
			return errf(at("sampler"), fmt.Sprintf("set sampler to %s, %s, %s, %s, %s or %s", SamplerGrid, SamplerPoisson, SamplerShape, SamplerTiles, SamplerSurface, SamplerPath), "has unknown sampler %q", kind)
		}
	case s.Filter != "":
		kind = s.Filter
		if kind != FilterDensity && kind != FilterDistanceTo && kind != FilterSubtract && kind != FilterAttribute && kind != FilterSlope && kind != FilterHeight {
			return errf(at("filter"), fmt.Sprintf("set filter to %s, %s, %s, %s, %s or %s", FilterDensity, FilterDistanceTo, FilterSubtract, FilterAttribute, FilterSlope, FilterHeight), "has unknown filter %q", kind)
		}
	default:
		return errf(at("sampler"), "give the step a sampler, or a filter with an input", "has neither a sampler nor a filter")
	}
	reads := kindReads[kind]
	for _, f := range s.kindFields() {
		if f.set && !slices.Contains(reads, f.name) {
			return errf(at(f.name), fmt.Sprintf("remove %s, which a %s step does not read", f.name, kind), "sets %s, which %s does not read", f.name, kind)
		}
	}
	for _, f := range []struct {
		name string
		v    float64
	}{{"spacing", s.Spacing}, {"minDistance", s.MinDistance}, {"maxDistance", s.MaxDistance}, {"density", s.Density}, {"noiseFrequency", s.NoiseFrequency}, {"jitter", s.Jitter}, {"alignToNormal", s.AlignToNormal}} {
		if math.IsNaN(f.v) || math.IsInf(f.v, 0) || f.v < 0 {
			return errf(at(f.name), fmt.Sprintf("set %s to a finite number of 0 or more", f.name), "%s %v is negative or not finite", f.name, f.v)
		}
	}
	if math.IsNaN(s.Offset) || math.IsInf(s.Offset, 0) {
		return errf(at("offset"), "set offset to a finite number", "offset %v is not finite", s.Offset)
	}
	if s.AlignToNormal > 1 {
		return errf(at("alignToNormal"), "set alignToNormal to a number between 0 and 1", "alignToNormal %v is above 1", s.AlignToNormal)
	}
	if s.Filter != "" {
		if s.Input == "" {
			return errf(at("input"), "name the earlier step whose points this filter reads", "has no input")
		}
		if !earlier[s.Input] {
			return errf(at("input"), "name a step that comes before this one", "input %q is not an earlier step", s.Input)
		}
	}
	if s.Count < 0 {
		return errf(at("count"), "set count to 1 or more, or leave it out to keep every point", "count %d is negative", s.Count)
	}
	switch kind {
	case SamplerGrid:
		if s.Spacing != 0 && (s.Spacing < 1 || math.Trunc(s.Spacing) != s.Spacing) {
			return errf(at("spacing"), "set spacing to a whole number of 1 or more, or leave it out", "grid spacing %v is not a whole number of 1 or more", s.Spacing)
		}
	case SamplerPoisson:
		if s.MinDistance == 0 {
			return errf(at("minDistance"), "set minDistance to the spacing between points, above 0", "poisson sampler needs a minDistance above 0")
		}
	case SamplerShape:
		if s.Count == 0 {
			return errf(at("count"), "set count to the number of points to place inside the shapes", "shape sampler needs a count")
		}
	case SamplerSurface:
		modes := 0
		if s.Density > 0 {
			modes++
		}
		if s.Spacing > 0 {
			modes++
		}
		if s.MinDistance > 0 {
			modes++
		}
		if modes == 0 {
			return errf(at("density"), "set density, spacing or minDistance above 0", "surface sampler needs density, spacing or minDistance")
		}
		if modes > 1 {
			return errf(at("density"), "set only one of density, spacing or minDistance on a surface step", "surface sampler sets more than one of density, spacing and minDistance")
		}
		if s.FoliageSeed == nil && s.DensityMap != "" {
			return errf(at("densityMap"), "set foliageSeed to thin the surface step as a foliage layer does, or move densityMap to a density filter", "surface sampler sets densityMap without foliageSeed")
		}
		if s.FoliageSeed != nil && s.MinDistance > 0 {
			return errf(at("foliageSeed"), "use density or spacing with foliageSeed, or remove foliageSeed to sample with minDistance", "surface sampler with foliageSeed sets minDistance")
		}
		if s.FoliageSeed != nil && len(s.Rotation) > 0 {
			return errf(at("rotation"), "remove rotation; a surface step with foliageSeed draws each point's rotation itself", "surface sampler with foliageSeed sets rotation")
		}
	case SamplerPath:
		if s.Path == "" {
			return errf(at("path"), "name the path from the scene or PlacementInput.Paths", "path sampler has no path")
		}
		if s.Spacing == 0 {
			return errf(at("spacing"), "set spacing to the positive distance between samples along the path", "path sampler needs spacing above 0")
		}
	case FilterDensity:
		if s.Density == 0 || s.Density > 1 {
			return errf(at("density"), "set density to the chance of keeping a point, above 0 and at most 1", "density %v is not in (0, 1]", s.Density)
		}
	case FilterDistanceTo:
		if s.To == "" {
			return errf(at("to"), "name the earlier step to measure distances to", "has no to")
		}
		if !earlier[s.To] {
			return errf(at("to"), "name a step that comes before this one", "to %q is not an earlier step", s.To)
		}
		if s.MinDistance == 0 && s.MaxDistance == 0 {
			return errf(at("maxDistance"), "set minDistance, maxDistance or both", "distanceTo filter needs a minDistance or a maxDistance")
		}
		if s.MaxDistance != 0 && s.MaxDistance < s.MinDistance {
			return errf(at("maxDistance"), "set maxDistance to at least minDistance", "maxDistance %v is below minDistance %v", s.MaxDistance, s.MinDistance)
		}
	case FilterAttribute:
		if s.Attribute == "" {
			return errf(at("attribute"), "name the tileset custom data layer to compare", "has no attribute")
		}
		if len(s.Values) == 0 {
			return errf(at("values"), "list the attribute values to keep", "attribute filter needs values")
		}
		for j, v := range s.Values {
			if !validAttributeValue(v) {
				return errf(at("values", j), "use a string, a finite number or true or false; quote text that YAML reads as something else", "value %d %v is not a string, finite number or boolean", j, v)
			}
		}
	case FilterSlope:
		if s.MinSlope == nil && s.MaxSlope == nil {
			return errf(at("maxSlope"), "set minSlope, maxSlope or both in degrees [0, 90]", "slope filter needs minSlope or maxSlope")
		}
		if s.MinSlope != nil {
			v := *s.MinSlope
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 90 {
				return errf(at("minSlope"), "set minSlope to a finite angle in degrees between 0 and 90", "minSlope %v is not in [0, 90]", v)
			}
		}
		if s.MaxSlope != nil {
			v := *s.MaxSlope
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 90 {
				return errf(at("maxSlope"), "set maxSlope to a finite angle in degrees between 0 and 90", "maxSlope %v is not in [0, 90]", v)
			}
		}
		if s.MinSlope != nil && s.MaxSlope != nil && *s.MaxSlope < *s.MinSlope {
			return errf(at("maxSlope"), "set maxSlope to at least minSlope", "maxSlope %v is below minSlope %v", *s.MaxSlope, *s.MinSlope)
		}
	case FilterHeight:
		if s.MinHeight == nil && s.MaxHeight == nil {
			return errf(at("maxHeight"), "set minHeight, maxHeight or both", "height filter needs minHeight or maxHeight")
		}
		if s.MinHeight != nil && (math.IsNaN(*s.MinHeight) || math.IsInf(*s.MinHeight, 0)) {
			return errf(at("minHeight"), "set minHeight to a finite number", "minHeight %v is not finite", *s.MinHeight)
		}
		if s.MaxHeight != nil && (math.IsNaN(*s.MaxHeight) || math.IsInf(*s.MaxHeight, 0)) {
			return errf(at("maxHeight"), "set maxHeight to a finite number", "maxHeight %v is not finite", *s.MaxHeight)
		}
		if s.MinHeight != nil && s.MaxHeight != nil && *s.MaxHeight < *s.MinHeight {
			return errf(at("maxHeight"), "set maxHeight to at least minHeight", "maxHeight %v is below minHeight %v", *s.MaxHeight, *s.MinHeight)
		}
	}
	if (kind == SamplerTiles || kind == FilterAttribute) && s.Layer == "" {
		return errf(at("layer"), "name the tilemap tile layer to read", "%s needs a layer", kind)
	}
	for j, id := range s.Tiles {
		if id == 0 || id > tilemap.TileIDMask {
			return errf(at("tiles", j), fmt.Sprintf("list global tile IDs from 1 to %d, without flip flags", tilemap.TileIDMask), "tile %d is not a global tile ID", id)
		}
	}
	if (kind == SamplerShape || kind == FilterSubtract) && len(s.Shapes) == 0 {
		return errf(at("shapes"), "add at least one circle or polygon under shapes", "%s needs shapes", kind)
	}
	for j, sh := range s.Shapes {
		if err := sh.validate(loaderr.Join(sPath, "shapes", j)); err != nil {
			return err
		}
	}
	if err := validRange(s.Rotation, false); err != "" {
		return errf(at("rotation"), "write rotation as [min, max] degrees with min at most max", "rotation %s", err)
	}
	if err := validRange(s.Scale, true); err != "" {
		return errf(at("scale"), "write scale as [min, max] with 0 < min <= max", "scale %s", err)
	}
	if err := validRange(s.Tilt, false); err != "" {
		return errf(at("tilt"), "write tilt as [min, max] degrees with 0 <= min <= max <= 180", "tilt %s", err)
	}
	if len(s.Tilt) == 2 && (s.Tilt[0] < 0 || s.Tilt[1] > 180) {
		return errf(at("tilt"), "write tilt as [min, max] degrees with 0 <= min <= max <= 180", "tilt [%v, %v] is not within [0, 180]", s.Tilt[0], s.Tilt[1])
	}
	if err := validRange(s.HeightOffset, false); err != "" {
		return errf(at("heightOffset"), "write heightOffset as [min, max] world units with min at most max", "heightOffset %s", err)
	}
	spawnKinds := 0
	if s.Prefab != "" {
		spawnKinds++
	}
	if s.Mesh != "" {
		spawnKinds++
	}
	if s.Tile != 0 {
		if s.Tile > tilemap.TileIDMask {
			return errf(at("tile"), fmt.Sprintf("set tile to a global tile ID from 1 to %d, without flip flags", tilemap.TileIDMask), "tile %d is not a global tile ID", s.Tile)
		}
		spawnKinds++
	}
	if len(s.Spawn) > 0 {
		spawnKinds++
	}
	if spawnKinds > 1 {
		return errf(at("spawn"), "keep only one of prefab, mesh, tile or spawn on a step", "sets more than one of prefab, mesh, tile and spawn")
	}
	var total float64
	for j, e := range s.Spawn {
		entryKinds := 0
		if e.Prefab != "" {
			entryKinds++
		}
		if e.Mesh != "" {
			entryKinds++
		}
		if e.Tile != 0 {
			if e.Tile > tilemap.TileIDMask {
				return errf(at("spawn", j, "tile"), fmt.Sprintf("set tile to a global tile ID from 1 to %d, without flip flags", tilemap.TileIDMask), "spawn entry %d tile %d is not a global tile ID", j, e.Tile)
			}
			entryKinds++
		}
		if entryKinds == 0 {
			return errf(at("spawn", j, "prefab"), "name the prefab, mesh or tile to spawn", "spawn entry %d has no prefab, mesh or tile", j)
		}
		if entryKinds > 1 {
			return errf(at("spawn", j), "keep only one of prefab, mesh or tile in one spawn entry", "spawn entry %d sets more than one of prefab, mesh and tile", j)
		}
		if math.IsNaN(e.Weight) || math.IsInf(e.Weight, 0) || e.Weight < 0 {
			return errf(at("spawn", j, "weight"), "set weight to a positive number, or leave it out for 1", "spawn entry %d weight %v is negative or not finite", j, e.Weight)
		}
		// random.Stream.WeightedIndex panics when the weights add up to infinity.
		if total += e.Weight; math.IsInf(total, 0) {
			return errf(at("spawn", j, "weight"), "use smaller weights; only their ratios matter", "spawn weights add up to more than a float64 holds")
		}
	}
	return nil
}

// validAttributeValue reports whether v is a value FilterAttribute can compare: a string, a boolean, an integer or a finite float, the scalars YAML decodes into an any and the types tileset custom data holds.
func validAttributeValue(v any) bool {
	switch v := v.(type) {
	case string, bool, int:
		return true
	case float64:
		return !math.IsNaN(v) && !math.IsInf(v, 0)
	}
	return false
}

// validRange reports what is wrong with an optional [min, max] range, or "" when it is absent or valid.
func validRange(r []float64, positive bool) string {
	if len(r) == 0 {
		return ""
	}
	if len(r) != 2 {
		return fmt.Sprintf("has %d values, want 2", len(r))
	}
	for _, v := range r {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return "is not finite"
		}
	}
	if r[0] > r[1] {
		return fmt.Sprintf("min %v is above max %v", r[0], r[1])
	}
	if positive && r[0] <= 0 {
		return fmt.Sprintf("min %v is not above 0", r[0])
	}
	return ""
}

func (sh PlacementShape) validate(path string) error {
	switch {
	case sh.Circle != nil && len(sh.Polygon) > 0:
		return loaderr.Errorf(path, "keep either circle or polygon in one shape entry", "procgen: placement shape has both a circle and a polygon")
	case sh.Circle != nil:
		c := sh.Circle
		for _, v := range []float64{c.X, c.Y, c.Radius} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return loaderr.Errorf(loaderr.Join(path, "circle"), "use finite numbers", "procgen: placement circle is not finite")
			}
		}
		if c.Radius <= 0 {
			return loaderr.Errorf(loaderr.Join(path, "circle", "radius"), "set radius above 0", "procgen: placement circle radius %v is not above 0", c.Radius)
		}
	case len(sh.Polygon) > 0:
		if len(sh.Polygon) < 3 {
			return loaderr.Errorf(loaderr.Join(path, "polygon"), "list at least three [x, y] vertices", "procgen: placement polygon has %d vertices, want at least 3", len(sh.Polygon))
		}
		for _, v := range sh.Polygon {
			if math.IsNaN(v[0]) || math.IsInf(v[0], 0) || math.IsNaN(v[1]) || math.IsInf(v[1], 0) {
				return loaderr.Errorf(loaderr.Join(path, "polygon"), "use finite numbers", "procgen: placement polygon vertex is not finite")
			}
		}
	default:
		return loaderr.Errorf(path, "give the shape a circle or a polygon", "procgen: placement shape is empty")
	}
	return nil
}
