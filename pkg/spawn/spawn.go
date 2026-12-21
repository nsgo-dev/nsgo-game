// Package spawn is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package spawn schedules deterministic enemy spawn events from versioned YAML.
// A document defines named spawn points and paths, timed, sequential or player-called
// waves with groups and reward hooks, and keyframed curves for endless and survivors-like
// modes. A Director advances elapsed time without creating game entities itself.
package spawn

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"slices"
	"sort"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"go.yaml.in/yaml/v3"
)

const fixDocument = "fix the spawn YAML: version 1, a positive maxLive, valid points/paths, waves whose groups name an enemy with a positive count, and curves with increasing keyframes"

// CurrentVersion is the YAML spawn document version.
const CurrentVersion = 1

// SchemaURL is where the JSON Schema of version 1 spawn schedule files (*.spawn.yaml) is published.
const SchemaURL = "https://nsgo.games/schemas/spawn.v1.json"

// timeEps absorbs sub-nanosecond IEEE-754 accumulation drift when stepping at fixed rates
// such as 30 Hz (1/30) and 60 Hz (1/60) without shifting the stored elapsed clock.
const timeEps = 1e-9

// countEps absorbs sub-billionth rounding drift when flooring interval ratios and curve integrals.
const countEps = 1e-9

// Vec2 is a 2D position.
type Vec2 struct {
	// X is the horizontal coordinate.
	X float64 `yaml:"x"`
	// Y is the vertical coordinate.
	Y float64 `yaml:"y"`
}

// Rect is an axis-aligned view or spawn rectangle.
type Rect struct {
	// Min is the minimum (top-left in 2D screen coordinates) corner.
	Min Vec2 `yaml:"min"`
	// Max is the maximum (bottom-right in 2D screen coordinates) corner.
	Max Vec2 `yaml:"max"`
}

// Contains reports whether p lies inside r.
func (r Rect) Contains(p Vec2) bool {
	return p.X >= r.Min.X && p.X <= r.Max.X && p.Y >= r.Min.Y && p.Y <= r.Max.Y
}

// ClearMode determines how a wave starts and when it counts as cleared.
type ClearMode string

const (
	// ClearTimed starts the wave at elapsed run time At (default when Clear is empty).
	ClearTimed ClearMode = "timed"
	// ClearAllDead starts the wave At seconds after the preceding wave clears, and clears once every enemy it spawned is dead.
	ClearAllDead ClearMode = "allDead"
	// ClearCalled waits for Director.CallWave to start the wave, and clears once every enemy it spawned is dead.
	ClearCalled ClearMode = "called"
)

// SpawnShape selects the placement geometry of a SpawnAt specification.
type SpawnShape string

const (
	// ShapeRing places spawns on a circle around the target outside the view rectangle by Margin.
	ShapeRing SpawnShape = "ring"
	// ShapePoint places spawns at a named point from Document.Points (or one of several via Names) or an inline Point, optionally shifted by Step per spawn in a group.
	ShapePoint SpawnShape = "point"
	// ShapePath places spawns at the start (first point) of a named path from Document.Paths (or one of several via Names) and reports the path's waypoints in Spawn.Path.
	ShapePath SpawnShape = "path"
	// ShapeRectEdge places spawns along the edge of Rect (or the view rectangle passed to Step when Rect is omitted) expanded by Margin.
	ShapeRectEdge SpawnShape = "rectEdge"
)

// SpawnPick selects how a SpawnAt with several Names chooses the location of each spawn.
type SpawnPick string

const (
	// PickCycle (the default when Pick is empty) places the k-th spawn of a group or curve at Names[k % len(Names)], so the locations take turns.
	PickCycle SpawnPick = "cycle"
	// PickRandom places each spawn at a uniformly chosen entry of Names, drawn from the director's random stream so the same seed repeats the same choices.
	PickRandom SpawnPick = "random"
)

// SpawnAt describes where a wave group or curve places spawned enemies.
type SpawnAt struct {
	// Kind selects the placement geometry: "ring", "point", "path", or "rectEdge".
	Kind SpawnShape `yaml:"kind" schema:"required,enum=ring|point|path|rectEdge"`
	// Name references an entry in Document.Points (for kind "point") or Document.Paths (for kind "path").
	Name string `yaml:"name,omitempty"`
	// Names references several entries in Document.Points (for kind "point") or Document.Paths (for kind "path") instead of Name, chosen per spawn by Pick; a name may repeat to weight a random pick.
	Names []string `yaml:"names,omitempty" schema:"minItems=1"`
	// Pick selects how Names chooses each spawn's location: "cycle" (default) or "random"; it applies only with Names.
	Pick SpawnPick `yaml:"pick,omitempty" schema:"enum=cycle|random"`
	// Point is an inline position for kind "point" when Name and Names are omitted.
	Point *Vec2 `yaml:"point,omitempty"`
	// Step optionally shifts the k-th spawn of a group by (k * Step.X, k * Step.Y) for kind "point" with Name or Point (not Names).
	Step *Vec2 `yaml:"step,omitempty"`
	// Rect is an explicit rectangle for kind "rectEdge"; when omitted, the view rectangle passed to Step is used.
	Rect *Rect `yaml:"rect,omitempty"`
	// Margin is the distance outside the view or Rect for kind "ring" or "rectEdge", 0 or more.
	Margin float64 `yaml:"margin,omitempty" schema:"minimum=0"`
	// Edge optionally restricts kind "rectEdge" to one side: "any" (default), "top", "bottom", "left", or "right".
	Edge string `yaml:"edge,omitempty" schema:"enum=any|top|bottom|left|right"`
}

// Document defines named spawn points and paths, waves, endless curves, and the default live-enemy cap.
type Document struct {
	// Version is the schema version; it must equal CurrentVersion (1).
	Version int `yaml:"version" schema:"required"`
	// MaxLive is the default maximum number of live enemies allowed at once, 1 or more.
	MaxLive int `yaml:"maxLive" schema:"required,minimum=1"`
	// Points declares named 2D spawn points referenced by SpawnAt specs with kind "point".
	Points map[string]Vec2 `yaml:"points,omitempty"`
	// Paths declares named waypoint lists referenced by SpawnAt specs with kind "path": spawns start at the first point and carry the whole list in Spawn.Path.
	Paths map[string][]Vec2 `yaml:"paths,omitempty"`
	// Waves are timed, sequential (allDead), or player-called enemy waves.
	Waves []Wave `yaml:"waves,omitempty"`
	// Curves are time-based spawn streams for endless and survivors-like modes.
	Curves []Curve `yaml:"curves,omitempty"`
}

// Wave schedules groups of enemies with an optional clear condition and reward hook name.
type Wave struct {
	// Name optionally identifies the wave for UI or logging.
	Name string `yaml:"name,omitempty"`
	// At is when the wave starts in seconds: elapsed run time for timed waves, or delay after the previous wave clears (or after CallWave) for allDead and called waves.
	At float64 `yaml:"at,omitempty" schema:"minimum=0"`
	// Clear selects the wave's start and clear condition: "" or "timed" (default), "allDead", or "called".
	Clear ClearMode `yaml:"clear,omitempty" schema:"enum=timed|allDead|called"`
	// Duration optionally sets the seconds after a timed wave starts before it counts as cleared (0 clears once all its spawned enemies are dead).
	Duration float64 `yaml:"duration,omitempty" schema:"minimum=0"`
	// Reward is an optional hook name reported via Director.DrainRewards when the wave clears.
	Reward string `yaml:"reward,omitempty"`
	// Groups are the enemy groups this wave spawns.
	Groups []Group `yaml:"groups,omitempty"`
}

func (w Wave) clearMode() ClearMode {
	if w.Clear == "" {
		return ClearTimed
	}
	return w.Clear
}

// Group describes repeated enemy spawns: Count spawns of Enemy, starting Delay seconds after its wave
// starts and one more every Interval seconds (or all at once when Interval is 0), placed via SpawnAt
// or RingRadius beyond the view.
type Group struct {
	// Enemy is the enemy kind name emitted in Spawn.Enemy.
	Enemy string `yaml:"enemy" schema:"required"`
	// Count is how many enemies the group spawns, 1 or more.
	Count int `yaml:"count" schema:"required,minimum=1"`
	// Delay is the seconds from the wave's start to the group's first spawn, 0 or more.
	Delay float64 `yaml:"delay,omitempty" schema:"minimum=0"`
	// Interval is the seconds between consecutive spawns, 0 or more; 0 spawns all Count at once.
	Interval float64 `yaml:"interval,omitempty" schema:"minimum=0"`
	// RingRadius places spawns this far beyond the view rectangle when SpawnAt is omitted.
	RingRadius float64 `yaml:"ringRadius,omitempty" schema:"minimum=0"`
	// SpawnAt overrides the placement geometry for this group; when omitted, a ring around target with RingRadius is used.
	SpawnAt *SpawnAt `yaml:"spawnAt,omitempty"`
}

// Curve is a time-based spawn stream driven by keyframed spawn rates, enemy mixes, and optional live-cap curves.
type Curve struct {
	// Name optionally identifies the curve.
	Name string `yaml:"name,omitempty"`
	// MaxLive optionally overrides Document.MaxLive for this curve when keyframes do not set MaxLive.
	MaxLive int `yaml:"maxLive,omitempty" schema:"minimum=0"`
	// Budgets optionally caps the tracked live count per enemy kind for this curve.
	Budgets map[string]int `yaml:"budgets,omitempty"`
	// RingRadius places spawns this far beyond the view rectangle when SpawnAt is omitted.
	RingRadius float64 `yaml:"ringRadius,omitempty" schema:"minimum=0"`
	// SpawnAt overrides the placement geometry for this curve; when omitted, a ring around target with RingRadius is used.
	SpawnAt *SpawnAt `yaml:"spawnAt,omitempty"`
	// Keyframes define the curve's spawn rate, enemy mix weights, and optional live cap in strictly increasing At order.
	Keyframes []Keyframe `yaml:"keyframes" schema:"required,minItems=1"`
}

// Keyframe is one control point on a Curve at run time At seconds.
type Keyframe struct {
	// At is the run time in seconds where this keyframe takes effect, 0 or more.
	At float64 `yaml:"at" schema:"minimum=0"`
	// Rate is the spawn rate in enemies per second at At, linearly interpolated between adjacent keyframes.
	Rate float64 `yaml:"rate" schema:"minimum=0"`
	// Mix maps each enemy kind to its non-negative selection weight at At, linearly interpolated between adjacent keyframes.
	Mix map[string]float64 `yaml:"mix" schema:"required"`
	// MaxLive optionally sets the live-enemy cap at At, linearly interpolated between keyframes that set it.
	MaxLive int `yaml:"maxLive,omitempty" schema:"minimum=0"`
}

// Spawn is one emitted enemy event.
type Spawn struct {
	// Enemy is the spawned enemy kind name.
	Enemy string
	// Position is where to place the enemy.
	Position Vec2
	// Wave is the index of the wave in Document.Waves as written, or -1 for spawns emitted by a Curve.
	Wave int
	// Curve is the index of the curve in Document.Curves as written, or -1 for spawns emitted by a Wave.
	Curve int
	// SpawnPoint is the named point or path the spawn was placed at (SpawnAt.Name, or the entry Pick chose from SpawnAt.Names), or empty otherwise.
	SpawnPoint string
	// Path holds the waypoints of the path a kind "path" spawn starts on (Position is Path[0]), or nil for other placements. It shares storage with the director's copy of the document, so treat it as read-only.
	Path []Vec2
}

// WaveReward is emitted once when a wave with a non-empty Reward clears.
type WaveReward struct {
	// Wave is the index of the cleared wave in Document.Waves as written.
	Wave int `yaml:"wave"`
	// Reward is the wave's Reward hook name.
	Reward string `yaml:"reward"`
}

// Parse decodes and validates one versioned spawn document. It refuses unknown fields and a second YAML document, and returns a *loaderr.Error.
func Parse(data []byte) (*Document, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		e := loaderr.Errorf("", fmt.Sprintf("add version: %d and a positive maxLive", CurrentVersion), "spawn: empty document")
		e.Line = 1
		return nil, e
	}
	var d Document
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&d); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("spawn: decode: %w", err), "", data, fixDocument)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			err = loaderr.Errorf("", "keep one YAML document in the spawn file; remove the trailing --- document", "spawn: unexpected trailing YAML document")
		}
		return nil, loaderr.Locate(err, "", data, fixDocument)
	}
	if err := Validate(&d); err != nil {
		return nil, loaderr.Locate(err, "", data, fixDocument)
	}
	return &d, nil
}

// LoadFS reads, decodes, and validates the spawn file at name in fsys.
// Errors are *loaderr.Error values naming name.
func LoadFS(fsys fs.FS, name string) (*Document, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, loaderr.Locate(fmt.Errorf("spawn: read %s: %w", name, err), name, nil, "check that the spawn YAML file exists and is readable")
	}
	doc, err := Parse(data)
	if err != nil {
		return nil, loaderr.WithFile(err, name)
	}
	return doc, nil
}

// Encode validates and writes a deterministic spawn document.
func (d *Document) Encode() ([]byte, error) {
	if err := Validate(d); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	if err := e.Encode(d); err != nil {
		_ = e.Close()
		return nil, err
	}
	if err := e.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Validate checks version, maxLive, points, paths, waves, groups, curves, keyframes, and spawnAt specs.
func Validate(d *Document) error {
	if d == nil {
		return loaderr.Errorf("", "pass a non-nil *spawn.Document", "spawn: nil document")
	}
	if d.Version != CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", CurrentVersion), "spawn: unsupported version %d", d.Version)
	}
	if d.MaxLive < 1 {
		return loaderr.Errorf("maxLive", "set maxLive to the most enemies alive at once, 1 or more", "spawn: maxLive %d must be positive", d.MaxLive)
	}
	for _, name := range sortedKeys(d.Points) {
		if name == "" {
			return loaderr.Errorf("points", "give each named point a non-empty key", "spawn: point key must not be empty")
		}
		p := d.Points[name]
		if !finite(p.X) || !finite(p.Y) {
			return loaderr.Errorf("points."+name, "set x and y to finite numbers", "spawn: point %q has non-finite coordinates (%v, %v)", name, p.X, p.Y)
		}
	}
	for _, name := range sortedKeys(d.Paths) {
		if name == "" {
			return loaderr.Errorf("paths", "give each named path a non-empty key", "spawn: path key must not be empty")
		}
		pts := d.Paths[name]
		if len(pts) == 0 {
			return loaderr.Errorf("paths."+name, "add at least one waypoint to the path", "spawn: path %q must have at least one point", name)
		}
		for pi, p := range pts {
			if !finite(p.X) || !finite(p.Y) {
				return loaderr.Errorf(fmt.Sprintf("paths.%s[%d]", name, pi), "set x and y to finite numbers", "spawn: path %q point %d has non-finite coordinates (%v, %v)", name, pi, p.X, p.Y)
			}
		}
	}
	for wi, w := range d.Waves {
		wpath := fmt.Sprintf("waves[%d]", wi)
		if !nonNegative(w.At) {
			return loaderr.Errorf(wpath+".at", "set at to the wave's start in seconds, 0 or more", "spawn: wave %d at %v must be finite and non-negative", wi, w.At)
		}
		switch w.Clear {
		case "", ClearTimed, ClearAllDead, ClearCalled:
		default:
			return loaderr.Errorf(wpath+".clear", "set clear to timed, allDead, or called", "spawn: wave %d has unknown clear mode %q", wi, w.Clear)
		}
		if !nonNegative(w.Duration) {
			return loaderr.Errorf(wpath+".duration", "set duration to a finite non-negative number of seconds", "spawn: wave %d duration %v must be finite and non-negative", wi, w.Duration)
		}
		if w.Duration > 0 && w.clearMode() != ClearTimed {
			return loaderr.Errorf(wpath+".duration", "remove duration or set clear: timed", "spawn: wave %d duration only applies to timed waves, not %q", wi, w.Clear)
		}
		for gi, g := range w.Groups {
			path := fmt.Sprintf("%s.groups[%d]", wpath, gi)
			switch {
			case g.Enemy == "":
				return loaderr.Errorf(path+".enemy", "name the enemy the group spawns", "spawn: wave %d group %d has no enemy", wi, gi)
			case g.Count < 1:
				return loaderr.Errorf(path+".count", "set count to 1 or more", "spawn: wave %d group %d count %d must be positive", wi, gi, g.Count)
			case !nonNegative(g.Delay):
				return loaderr.Errorf(path+".delay", "set delay to the seconds before the first spawn, 0 or more", "spawn: wave %d group %d delay %v must be finite and non-negative", wi, gi, g.Delay)
			case !nonNegative(g.Interval):
				return loaderr.Errorf(path+".interval", "set interval to the seconds between spawns, 0 or more", "spawn: wave %d group %d interval %v must be finite and non-negative", wi, gi, g.Interval)
			case !nonNegative(g.RingRadius):
				return loaderr.Errorf(path+".ringRadius", "set ringRadius to a distance beyond the view, 0 or more", "spawn: wave %d group %d ringRadius %v must be finite and non-negative", wi, gi, g.RingRadius)
			case g.SpawnAt != nil && g.RingRadius > 0:
				return loaderr.Errorf(path+".ringRadius", "use spawnAt.margin instead of ringRadius when spawnAt is set", "spawn: wave %d group %d sets both ringRadius and spawnAt", wi, gi)
			}
			if g.SpawnAt != nil {
				if err := validateSpawnAt(d, g.SpawnAt, path+".spawnAt"); err != nil {
					return err
				}
			}
		}
	}
	for ci, c := range d.Curves {
		cpath := fmt.Sprintf("curves[%d]", ci)
		if c.MaxLive < 0 {
			return loaderr.Errorf(cpath+".maxLive", "set maxLive to 0 (use document maxLive) or a positive number", "spawn: curve %d maxLive %d must be non-negative", ci, c.MaxLive)
		}
		if !nonNegative(c.RingRadius) {
			return loaderr.Errorf(cpath+".ringRadius", "set ringRadius to a distance beyond the view, 0 or more", "spawn: curve %d ringRadius %v must be finite and non-negative", ci, c.RingRadius)
		}
		if c.SpawnAt != nil && c.RingRadius > 0 {
			return loaderr.Errorf(cpath+".ringRadius", "use spawnAt.margin instead of ringRadius when spawnAt is set", "spawn: curve %d sets both ringRadius and spawnAt", ci)
		}
		if c.SpawnAt != nil {
			if err := validateSpawnAt(d, c.SpawnAt, cpath+".spawnAt"); err != nil {
				return err
			}
		}
		for _, enemy := range sortedKeys(c.Budgets) {
			if enemy == "" {
				return loaderr.Errorf(cpath+".budgets", "use non-empty enemy names in budgets", "spawn: curve %d has empty enemy name in budgets", ci)
			}
			if c.Budgets[enemy] < 1 {
				return loaderr.Errorf(cpath+".budgets."+enemy, "set each enemy budget to 1 or more", "spawn: curve %d budget for %q (%d) must be positive", ci, enemy, c.Budgets[enemy])
			}
		}
		if len(c.Keyframes) == 0 {
			return loaderr.Errorf(cpath+".keyframes", "add at least one keyframe to the curve", "spawn: curve %d must have at least one keyframe", ci)
		}
		for ki, kf := range c.Keyframes {
			kpath := fmt.Sprintf("%s.keyframes[%d]", cpath, ki)
			if !nonNegative(kf.At) {
				return loaderr.Errorf(kpath+".at", "set at to a finite non-negative time in seconds", "spawn: curve %d keyframe %d at %v must be finite and non-negative", ci, ki, kf.At)
			}
			if ki > 0 && kf.At <= c.Keyframes[ki-1].At {
				return loaderr.Errorf(kpath+".at", "order keyframes by strictly increasing at times", "spawn: curve %d keyframe %d at %v must be greater than previous %v", ci, ki, kf.At, c.Keyframes[ki-1].At)
			}
			if !nonNegative(kf.Rate) {
				return loaderr.Errorf(kpath+".rate", "set rate to spawns per second, 0 or more", "spawn: curve %d keyframe %d rate %v must be finite and non-negative", ci, ki, kf.Rate)
			}
			if kf.MaxLive < 0 {
				return loaderr.Errorf(kpath+".maxLive", "set maxLive to 0 (omit) or a positive cap", "spawn: curve %d keyframe %d maxLive %d must be non-negative", ci, ki, kf.MaxLive)
			}
			positiveMix := false
			for _, enemy := range sortedKeys(kf.Mix) {
				if enemy == "" {
					return loaderr.Errorf(kpath+".mix", "use non-empty enemy names in mix", "spawn: curve %d keyframe %d has empty enemy name in mix", ci, ki)
				}
				w := kf.Mix[enemy]
				if !nonNegative(w) {
					return loaderr.Errorf(kpath+".mix."+enemy, "set mix weights to finite non-negative numbers", "spawn: curve %d keyframe %d mix[%q] %v must be finite and non-negative", ci, ki, enemy, w)
				}
				if w > 0 {
					positiveMix = true
				}
			}
			if kf.Rate > 0 && !positiveMix {
				return loaderr.Errorf(kpath+".mix", "add at least one enemy with a positive weight when rate > 0", "spawn: curve %d keyframe %d has rate %v but no positive mix weight", ci, ki, kf.Rate)
			}
		}
	}
	return nil
}

func validateSpawnAt(d *Document, at *SpawnAt, path string) error {
	if !nonNegative(at.Margin) {
		return loaderr.Errorf(path+".margin", "set margin to a finite non-negative distance", "spawn: %s margin %v must be finite and non-negative", path, at.Margin)
	}
	switch at.Pick {
	case "", PickCycle, PickRandom:
	default:
		return loaderr.Errorf(path+".pick", "set pick to cycle or random", "spawn: %s has unknown pick %q", path, at.Pick)
	}
	if at.Pick != "" && at.Names == nil {
		return loaderr.Errorf(path+".pick", "remove pick or list the locations under names", "spawn: %s pick applies only with names", path)
	}
	if at.Names != nil {
		if at.Kind == ShapeRing || at.Kind == ShapeRectEdge {
			return loaderr.Errorf(path+".names", "use names only with kind point or path", "spawn: %s kind %q does not accept names", path, at.Kind)
		}
		if len(at.Names) == 0 {
			return loaderr.Errorf(path+".names", "list at least one location under names, or remove names", "spawn: %s names must not be empty", path)
		}
		if at.Name != "" {
			return loaderr.Errorf(path+".name", "set either name or names, not both", "spawn: %s sets both name and names", path)
		}
	}
	switch at.Kind {
	case ShapeRing:
		if at.Name != "" || at.Point != nil || at.Step != nil || at.Rect != nil || at.Edge != "" {
			return loaderr.Errorf(path, "only kind and margin apply to ring spawnAt", "spawn: %s kind ring does not accept name, point, step, rect, or edge", path)
		}
	case ShapePoint:
		if at.Names != nil {
			if at.Point != nil || at.Step != nil {
				return loaderr.Errorf(path, "remove point and step when names lists the spawn points", "spawn: %s kind point with names does not accept point or step", path)
			}
			for i, name := range at.Names {
				if _, ok := d.Points[name]; !ok {
					return loaderr.Errorf(fmt.Sprintf("%s.names[%d]", path, i), "define the point under top-level points or fix the name", "spawn: %s references unknown point %q", path, name)
				}
			}
		} else {
			if (at.Name == "") == (at.Point == nil) {
				return loaderr.Errorf(path, "set either name (referencing points) or an inline point, not both", "spawn: %s kind point requires either name or point", path)
			}
			if at.Name != "" {
				if _, ok := d.Points[at.Name]; !ok {
					return loaderr.Errorf(path+".name", "define the point under top-level points or fix the name", "spawn: %s references unknown point %q", path, at.Name)
				}
			}
		}
		if at.Point != nil && (!finite(at.Point.X) || !finite(at.Point.Y)) {
			return loaderr.Errorf(path+".point", "set x and y to finite numbers", "spawn: %s point (%v, %v) must be finite", path, at.Point.X, at.Point.Y)
		}
		if at.Step != nil && (!finite(at.Step.X) || !finite(at.Step.Y)) {
			return loaderr.Errorf(path+".step", "set step x and y to finite numbers", "spawn: %s step (%v, %v) must be finite", path, at.Step.X, at.Step.Y)
		}
		if at.Rect != nil || at.Edge != "" || at.Margin != 0 {
			return loaderr.Errorf(path, "remove rect, edge, and margin from point spawnAt", "spawn: %s kind point does not accept rect, edge, or margin", path)
		}
	case ShapePath:
		if at.Names != nil {
			for i, name := range at.Names {
				if len(d.Paths[name]) == 0 {
					return loaderr.Errorf(fmt.Sprintf("%s.names[%d]", path, i), "define the path under top-level paths or fix the name", "spawn: %s references unknown path %q", path, name)
				}
			}
		} else {
			if at.Name == "" {
				return loaderr.Errorf(path+".name", "name a path declared under top-level paths", "spawn: %s kind path requires name or names", path)
			}
			if len(d.Paths[at.Name]) == 0 {
				return loaderr.Errorf(path+".name", "define the path under top-level paths or fix the name", "spawn: %s references unknown path %q", path, at.Name)
			}
		}
		if at.Point != nil || at.Step != nil || at.Rect != nil || at.Edge != "" || at.Margin != 0 {
			return loaderr.Errorf(path, "only kind and name or names apply to path spawnAt", "spawn: %s kind path does not accept point, step, rect, edge, or margin", path)
		}
	case ShapeRectEdge:
		if at.Name != "" || at.Point != nil || at.Step != nil {
			return loaderr.Errorf(path, "remove name, point, and step from rectEdge spawnAt", "spawn: %s kind rectEdge does not accept name, point, or step", path)
		}
		if at.Rect != nil {
			r := at.Rect
			if !finite(r.Min.X) || !finite(r.Min.Y) || !finite(r.Max.X) || !finite(r.Max.Y) {
				return loaderr.Errorf(path+".rect", "set rect min and max coordinates to finite numbers", "spawn: %s rect has non-finite coordinates", path)
			}
			if r.Min.X > r.Max.X || r.Min.Y > r.Max.Y {
				return loaderr.Errorf(path+".rect", "set rect min <= max on both axes", "spawn: %s rect min (%v,%v) exceeds max (%v,%v)", path, r.Min.X, r.Min.Y, r.Max.X, r.Max.Y)
			}
		}
		switch at.Edge {
		case "", "any", "top", "bottom", "left", "right":
		default:
			return loaderr.Errorf(path+".edge", "set edge to any, top, bottom, left, or right", "spawn: %s has unknown edge %q", path, at.Edge)
		}
	default:
		return loaderr.Errorf(path+".kind", "set kind to ring, point, path, or rectEdge", "spawn: %s has unknown kind %q", path, at.Kind)
	}
	return nil
}

func finite(v float64) bool      { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func nonNegative(v float64) bool { return v >= 0 && !math.IsInf(v, 0) }

func sortedKeys[V any](m map[string]V) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Director advances waves and curves and emits deterministic Spawn events without creating game entities.
type Director struct {
	doc     *Document
	stream  *random.Stream
	elapsed float64

	// order lists wave indexes for emission: timed waves by At (stable), preserving document order for sequential waves.
	order []int
	first []int
	next  []int

	waveCalled  []bool
	waveStarted []bool
	waveStart   []float64
	waveCleared []bool
	waveClear   []float64
	waveLive    []int

	curves         []curveSpec
	curveEmitted   []int
	scratchWeights []float64

	kindIndex map[string]int
	kindNames []string
	liveKind  []int

	pendingRewards []WaveReward

	live int
	// maxPerStep caps how many spawns one step emits, 0 when unbounded.
	maxPerStep int
	// maxLive overrides the document's maxLive, 0 when the document's value applies.
	maxLive int
}

// NewDirector returns a deterministic director for a deep copy of doc and stream. It panics if doc or stream is nil.
func NewDirector(doc *Document, stream *random.Stream) *Director {
	if doc == nil || stream == nil {
		panic("spawn: nil document or stream")
	}
	copyDoc := cloneDocument(doc)
	first := make([]int, len(copyDoc.Waves))
	order := make([]int, len(copyDoc.Waves))
	n := 0
	allTimed := true
	for i, w := range copyDoc.Waves {
		first[i] = n
		order[i] = i
		n += len(w.Groups)
		if w.clearMode() != ClearTimed {
			allTimed = false
		}
	}
	if allTimed {
		sort.SliceStable(order, func(i, j int) bool { return copyDoc.Waves[order[i]].At < copyDoc.Waves[order[j]].At })
	}

	kindSet := make(map[string]struct{})
	for _, c := range copyDoc.Curves {
		for name := range c.Budgets {
			kindSet[name] = struct{}{}
		}
	}
	kindNames := make([]string, 0, len(kindSet))
	for name := range kindSet {
		kindNames = append(kindNames, name)
	}
	slices.Sort(kindNames)
	kindIndex := make(map[string]int, len(kindNames))
	for i, name := range kindNames {
		kindIndex[name] = i
	}

	curves := make([]curveSpec, len(copyDoc.Curves))
	maxEnemies := 0
	for i, c := range copyDoc.Curves {
		curves[i] = compileCurve(c, kindIndex)
		if len(curves[i].enemies) > maxEnemies {
			maxEnemies = len(curves[i].enemies)
		}
	}

	return &Director{
		doc:            copyDoc,
		stream:         stream,
		order:          order,
		first:          first,
		next:           make([]int, n),
		waveCalled:     make([]bool, len(copyDoc.Waves)),
		waveStarted:    make([]bool, len(copyDoc.Waves)),
		waveStart:      make([]float64, len(copyDoc.Waves)),
		waveCleared:    make([]bool, len(copyDoc.Waves)),
		waveClear:      make([]float64, len(copyDoc.Waves)),
		waveLive:       make([]int, len(copyDoc.Waves)),
		curves:         curves,
		curveEmitted:   make([]int, len(curves)),
		scratchWeights: make([]float64, maxEnemies),
		kindIndex:      kindIndex,
		kindNames:      kindNames,
		liveKind:       make([]int, len(kindNames)),
	}
}

func cloneDocument(doc *Document) *Document {
	cp := &Document{
		Version: doc.Version,
		MaxLive: doc.MaxLive,
	}
	if len(doc.Points) > 0 {
		cp.Points = maps.Clone(doc.Points)
	}
	if len(doc.Paths) > 0 {
		cp.Paths = make(map[string][]Vec2, len(doc.Paths))
		for k, pts := range doc.Paths {
			cp.Paths[k] = append([]Vec2(nil), pts...)
		}
	}
	if len(doc.Waves) > 0 {
		cp.Waves = make([]Wave, len(doc.Waves))
		for i, w := range doc.Waves {
			cw := w
			if len(w.Groups) > 0 {
				cw.Groups = make([]Group, len(w.Groups))
				for gi, g := range w.Groups {
					cg := g
					cg.SpawnAt = cloneSpawnAt(g.SpawnAt)
					cw.Groups[gi] = cg
				}
			}
			cp.Waves[i] = cw
		}
	}
	if len(doc.Curves) > 0 {
		cp.Curves = make([]Curve, len(doc.Curves))
		for i, c := range doc.Curves {
			cc := c
			if len(c.Budgets) > 0 {
				cc.Budgets = maps.Clone(c.Budgets)
			}
			cc.SpawnAt = cloneSpawnAt(c.SpawnAt)
			if len(c.Keyframes) > 0 {
				cc.Keyframes = make([]Keyframe, len(c.Keyframes))
				for ki, kf := range c.Keyframes {
					ck := kf
					if len(kf.Mix) > 0 {
						ck.Mix = maps.Clone(kf.Mix)
					}
					cc.Keyframes[ki] = ck
				}
			}
			cp.Curves[i] = cc
		}
	}
	return cp
}

func cloneSpawnAt(at *SpawnAt) *SpawnAt {
	if at == nil {
		return nil
	}
	cp := *at
	if at.Point != nil {
		p := *at.Point
		cp.Point = &p
	}
	if at.Step != nil {
		s := *at.Step
		cp.Step = &s
	}
	if at.Rect != nil {
		r := *at.Rect
		cp.Rect = &r
	}
	if at.Names != nil {
		cp.Names = slices.Clone(at.Names)
	}
	return &cp
}

// Live returns the number of live entities the cap counts: the last SetLive value plus every spawn Step has emitted since.
func (d *Director) Live() int { return d.live }

// SetLive sets the live-entity count used by the cap, such as after enemies die. Negative values count as 0.
// Setting Live to 0 also clears tracked per-wave and per-kind live counts and settles cleared waves.
func (d *Director) SetLive(n int) {
	if n < 0 {
		n = 0
	}
	d.live = n
	if n == 0 {
		clear(d.waveLive)
		clear(d.liveKind)
		d.settleWaves()
	}
}

// LiveKind returns the tracked live count for enemy used against Curve.Budgets.
func (d *Director) LiveKind(enemy string) int {
	if idx, ok := d.kindIndex[enemy]; ok {
		return d.liveKind[idx]
	}
	return 0
}

// SetLiveKind sets the tracked live count for enemy used against Curve.Budgets. Negative values count as 0.
func (d *Director) SetLiveKind(enemy string, n int) {
	if n < 0 {
		n = 0
	}
	if idx, ok := d.kindIndex[enemy]; ok {
		d.liveKind[idx] = n
	}
}

// WaveLive returns the tracked live count of enemies from wave.
func (d *Director) WaveLive(wave int) int {
	if wave < 0 || wave >= len(d.waveLive) {
		return 0
	}
	return d.waveLive[wave]
}

// SetWaveLive sets the tracked live count of enemies from wave and settles it if cleared.
// Negative values count as 0.
func (d *Director) SetWaveLive(wave, n int) {
	if wave < 0 || wave >= len(d.waveLive) {
		return
	}
	if n < 0 {
		n = 0
	}
	d.waveLive[wave] = n
	d.settleWaves()
}

// SetMaxPerStep caps how many spawns one step emits, so a refill of the live cap spreads over several steps instead of arriving as one burst on the same ring at the same instant; 0 or less removes the cap. The spawns a step holds back stay due, so later steps emit them as room opens. The cap is runtime state, like the director's other settings, and is not part of State.
func (d *Director) SetMaxPerStep(n int) {
	if n < 0 {
		n = 0
	}
	d.maxPerStep = n
}

// MaxPerStep returns the per-step spawn cap, 0 when one step may emit as many spawns as the live cap allows.
func (d *Director) MaxPerStep() int { return d.maxPerStep }

// SetMaxLive replaces the document's maxLive while the director runs, so a game can grow or shrink the live cap with difficulty, time or the number of players; 0 or less restores the document's value. Lowering it below Live emits nothing until enough enemies die, and the spawns the cap holds back stay due. Like MaxPerStep it is runtime configuration and is not part of State.
func (d *Director) SetMaxLive(n int) {
	if n < 0 {
		n = 0
	}
	d.maxLive = n
}

// MaxLive returns the live cap a step applies: the SetMaxLive value when one is set, else the document's maxLive.
func (d *Director) MaxLive() int {
	if d.maxLive > 0 {
		return d.maxLive
	}
	return d.doc.MaxLive
}

// CurveMaxLive returns the effective live cap applied to curve at the current elapsed time:
// SetMaxLive when overridden at runtime, else the curve's keyframed or curve-level cap, else Document.MaxLive.
func (d *Director) CurveMaxLive(curve int) int {
	if d.maxLive > 0 || curve < 0 || curve >= len(d.curves) {
		return d.MaxLive()
	}
	if c := d.curves[curve].capAt(d.elapsed); c > 0 {
		return c
	}
	return d.doc.MaxLive
}

// NextCalledWave returns the index of the next uncalled ClearCalled wave, or -1 if none remain.
func (d *Director) NextCalledWave() int {
	for i, w := range d.doc.Waves {
		if w.clearMode() == ClearCalled && !d.waveCalled[i] {
			return i
		}
	}
	return -1
}

// CallWave starts the next uncalled ClearCalled wave and returns its document index and true,
// or (-1, false) when no uncalled ClearCalled wave remains.
func (d *Director) CallWave() (int, bool) {
	idx := d.NextCalledWave()
	if idx < 0 {
		return -1, false
	}
	d.waveCalled[idx] = true
	d.waveStart[idx] = d.elapsed + d.doc.Waves[idx].At
	if d.doc.Waves[idx].At == 0 {
		d.waveStarted[idx] = true
	}
	d.settleWaves()
	return idx, true
}

// WaveSpawning reports whether wave has been started or called and still has enemies left to emit.
func (d *Director) WaveSpawning(wave int) bool {
	if wave < 0 || wave >= len(d.doc.Waves) {
		return false
	}
	if !d.waveStarted[wave] && !d.waveCalled[wave] {
		return false
	}
	return !d.waveAllSpawned(wave)
}

// Spawning reports whether any started or called wave still has enemies left to emit.
func (d *Director) Spawning() bool {
	for i := range d.doc.Waves {
		if d.WaveSpawning(i) {
			return true
		}
	}
	return false
}

// WaveActive reports whether wave has started and has not yet cleared.
func (d *Director) WaveActive(wave int) bool {
	if wave < 0 || wave >= len(d.doc.Waves) {
		return false
	}
	return d.waveStarted[wave] && !d.waveCleared[wave]
}

// WaveCleared reports whether wave has cleared.
func (d *Director) WaveCleared(wave int) bool {
	if wave < 0 || wave >= len(d.doc.Waves) {
		return false
	}
	return d.waveCleared[wave]
}

// AllWavesCleared reports whether every wave in Document.Waves has cleared.
func (d *Director) AllWavesCleared() bool {
	for _, cleared := range d.waveCleared {
		if !cleared {
			return false
		}
	}
	return true
}

// NextWaveIn returns the next wave scheduled to start on time (a timed wave, a called wave
// with a start delay, or an allDead wave whose predecessor has cleared) and the seconds
// remaining until it starts.
func (d *Director) NextWaveIn() (wave int, wait float64, ok bool) {
	bestIdx := -1
	bestWait := 0.0
	for i, w := range d.doc.Waves {
		if d.waveStarted[i] {
			continue
		}
		var start float64
		switch w.clearMode() {
		case ClearTimed:
			start = w.At
		case ClearAllDead:
			if i > 0 && !d.waveCleared[i-1] {
				continue
			}
			if i == 0 {
				start = w.At
			} else {
				start = d.waveClear[i-1] + w.At
			}
		case ClearCalled:
			if !d.waveCalled[i] {
				continue
			}
			start = d.waveStart[i]
		}
		rem := start - d.elapsed
		if rem < 0 {
			rem = 0
		}
		if bestIdx < 0 || rem < bestWait {
			bestIdx = i
			bestWait = rem
		}
	}
	if bestIdx < 0 {
		return -1, 0, false
	}
	return bestIdx, bestWait, true
}

// DrainRewards returns and clears every pending WaveReward emitted by cleared waves.
func (d *Director) DrainRewards() []WaveReward {
	return d.AppendRewards(nil)
}

// AppendRewards appends pending WaveRewards to dst, clears the pending queue, and returns the extended slice.
func (d *Director) AppendRewards(dst []WaveReward) []WaveReward {
	if len(d.pendingRewards) == 0 {
		return dst
	}
	dst = append(dst, d.pendingRewards...)
	d.pendingRewards = d.pendingRewards[:0]
	return dst
}

// Step advances elapsed time by dt seconds and emits the spawns that are due, placed according
// to each group's or curve's SpawnAt (or RingPosition around target outside view). It never lets
// Live exceed MaxLive (or a curve's live cap), and emits at most MaxPerStep per step when set.
// A dt that is not positive and finite emits nothing. A game that steps every frame should call
// AppendStep with a reused buffer instead.
func (d *Director) Step(dt float64, view Rect, target Vec2) []Spawn {
	return d.AppendStep(nil, dt, view, target)
}

// AppendStep is Step writing into dst instead of a new slice, and returns the extended slice,
// so a game can reuse one buffer and allocate nothing while it emits spawns.
// Pass nil to start a new slice, as Step does.
func (d *Director) AppendStep(dst []Spawn, dt float64, view Rect, target Vec2) []Spawn {
	if !(dt > 0) || math.IsInf(dt, 0) {
		return dst
	}
	d.elapsed += dt
	d.activateWaves()

	emitted := 0
	stepCap := d.maxPerStep

	// Waves.
	waveLimit := d.MaxLive() - d.live
	if waveLimit < 0 {
		waveLimit = 0
	}
	if stepCap > 0 && waveLimit > stepCap {
		waveLimit = stepCap
	}
	for _, wi := range d.order {
		if !d.waveStarted[wi] {
			continue
		}
		w := d.doc.Waves[wi]
		wStart := d.waveStart[wi]
		for gi, g := range w.Groups {
			idx := d.first[wi] + gi
			k := d.next[idx]
			due := d.dueCount(g, wStart)
			for k < due && emitted < waveLimit {
				pos, pointName, waypoints := d.resolvePosition(g.SpawnAt, g.RingRadius, k, view, target)
				dst = append(dst, Spawn{
					Enemy:      g.Enemy,
					Position:   pos,
					Wave:       wi,
					Curve:      -1,
					SpawnPoint: pointName,
					Path:       waypoints,
				})
				k++
				emitted++
				d.live++
				d.waveLive[wi]++
				if ki, ok := d.kindIndex[g.Enemy]; ok {
					d.liveKind[ki]++
				}
			}
			d.next[idx] = k
		}
	}

	// Curves.
	for ci := range d.curves {
		cs := &d.curves[ci]
		due := cs.dueCount(d.elapsed)
		if d.curveEmitted[ci] >= due {
			continue
		}
		capNow := d.CurveMaxLive(ci)
		for d.curveEmitted[ci] < due && d.live < capNow && (stepCap == 0 || emitted < stepCap) {
			t := cs.spawnTime(d.curveEmitted[ci] + 1)
			enemy, kIdx, ok := cs.pickEnemy(d.stream, t, d.liveKind, d.scratchWeights)
			if !ok {
				break
			}
			pos, pointName, waypoints := d.resolvePosition(cs.curve.SpawnAt, cs.curve.RingRadius, d.curveEmitted[ci], view, target)
			dst = append(dst, Spawn{
				Enemy:      enemy,
				Position:   pos,
				Wave:       -1,
				Curve:      ci,
				SpawnPoint: pointName,
				Path:       waypoints,
			})
			d.curveEmitted[ci]++
			emitted++
			d.live++
			if kIdx >= 0 {
				d.liveKind[kIdx]++
			}
		}
	}

	d.settleWaves()
	return dst
}

// activateWaves starts every wave whose start condition has been met at d.elapsed.
func (d *Director) activateWaves() {
	for i, w := range d.doc.Waves {
		if d.waveStarted[i] {
			continue
		}
		switch w.clearMode() {
		case ClearTimed:
			if d.elapsed+timeEps >= w.At {
				d.waveStarted[i] = true
				d.waveStart[i] = w.At
			}
		case ClearAllDead:
			if i > 0 && !d.waveCleared[i-1] {
				continue
			}
			start := w.At
			if i > 0 {
				start = d.waveClear[i-1] + w.At
			}
			if d.elapsed+timeEps >= start {
				d.waveStarted[i] = true
				d.waveStart[i] = start
			}
		case ClearCalled:
			if d.waveCalled[i] && d.elapsed+timeEps >= d.waveStart[i] {
				d.waveStarted[i] = true
			}
		}
	}
}

func (d *Director) waveAllSpawned(wi int) bool {
	w := d.doc.Waves[wi]
	base := d.first[wi]
	for gi, g := range w.Groups {
		if d.next[base+gi] < g.Count {
			return false
		}
	}
	return true
}

func (d *Director) settleWaves() {
	for i, w := range d.doc.Waves {
		if d.waveCleared[i] || !d.waveStarted[i] {
			continue
		}
		if !d.waveAllSpawned(i) {
			continue
		}
		cleared := false
		switch w.clearMode() {
		case ClearTimed:
			if w.Duration > 0 {
				cleared = d.elapsed+timeEps >= d.waveStart[i]+w.Duration
			} else {
				cleared = d.waveLive[i] == 0
			}
		case ClearAllDead, ClearCalled:
			cleared = d.waveLive[i] == 0
		}
		if cleared {
			d.waveCleared[i] = true
			d.waveClear[i] = d.elapsed
			if w.Reward != "" {
				d.pendingRewards = append(d.pendingRewards, WaveReward{Wave: i, Reward: w.Reward})
			}
		}
	}
}

// SkipDue marks every spawn that is due at the current elapsed time as done, including the spawns
// the cap or the per-step limit held back, across both waves and curves, so a director that kept
// stepping while the game wanted no spawns does not release its whole backlog later. It returns
// how many spawns it dropped. Spawns that come due afterwards are emitted as usual.
func (d *Director) SkipDue() int {
	d.activateWaves()
	dropped := 0
	for _, wi := range d.order {
		if !d.waveStarted[wi] {
			continue
		}
		w := d.doc.Waves[wi]
		wStart := d.waveStart[wi]
		for gi, g := range w.Groups {
			idx := d.first[wi] + gi
			due := d.dueCount(g, wStart)
			if k := d.next[idx]; k < due {
				dropped += due - k
				d.next[idx] = due
			}
		}
	}
	for ci := range d.curves {
		due := d.curves[ci].dueCount(d.elapsed)
		if d.curveEmitted[ci] < due {
			dropped += due - d.curveEmitted[ci]
			d.curveEmitted[ci] = due
		}
	}
	d.settleWaves()
	return dropped
}

// dueCount returns how many spawns of g have come due since its wave started at waveStart:
// 0 before waveStart+Delay, the whole count when Interval is 0, else one more than the intervals
// that have passed, capped at Count.
func (d *Director) dueCount(g Group, waveStart float64) int {
	start := waveStart + g.Delay
	if d.elapsed+timeEps < start {
		return 0
	}
	if g.Interval <= 0 {
		return g.Count
	}
	elapsed := d.elapsed - start
	if elapsed < 0 {
		elapsed = 0
	}
	if n := math.Floor(elapsed/g.Interval+countEps) + 1; n < float64(g.Count) {
		return int(n)
	}
	return g.Count
}

// State returns a replay-safe snapshot of director state.
func (d *Director) State() State {
	st := State{
		Elapsed: d.elapsed,
		Next:    append([]int(nil), d.next...),
		Live:    d.live,
		Random:  d.stream.State(),
	}
	if len(d.doc.Waves) > 0 {
		st.WaveCalled = append([]bool(nil), d.waveCalled...)
		st.WaveStarted = append([]bool(nil), d.waveStarted...)
		st.WaveStart = append([]float64(nil), d.waveStart...)
		st.WaveCleared = append([]bool(nil), d.waveCleared...)
		st.WaveClear = append([]float64(nil), d.waveClear...)
		st.WaveLive = append([]int(nil), d.waveLive...)
	}
	if len(d.curveEmitted) > 0 {
		st.CurveEmitted = append([]int(nil), d.curveEmitted...)
	}
	if len(d.kindNames) > 0 {
		m := make(map[string]int, len(d.kindNames))
		for i, name := range d.kindNames {
			if d.liveKind[i] > 0 {
				m[name] = d.liveKind[i]
			}
		}
		if len(m) > 0 {
			st.LiveByKind = m
		}
	}
	if len(d.pendingRewards) > 0 {
		st.PendingRewards = append([]WaveReward(nil), d.pendingRewards...)
	}
	return st
}

// State is a serializable director snapshot for saves and replays.
type State struct {
	// Elapsed is the accumulated run time in seconds.
	Elapsed float64 `yaml:"elapsed"`
	// Next holds how many enemies each wave group has emitted so far.
	Next []int `yaml:"next"`
	// Live is the tracked total live-enemy count.
	Live int `yaml:"live"`
	// Random is the PRNG stream state.
	Random random.State `yaml:"random"`
	// WaveCalled records which waves have been called via CallWave.
	WaveCalled []bool `yaml:"waveCalled,omitempty"`
	// WaveStarted records which waves have started.
	WaveStarted []bool `yaml:"waveStarted,omitempty"`
	// WaveStart records the run time at which each wave started (or is scheduled to start).
	WaveStart []float64 `yaml:"waveStart,omitempty"`
	// WaveCleared records which waves have cleared.
	WaveCleared []bool `yaml:"waveCleared,omitempty"`
	// WaveClear records the run time at which each wave cleared.
	WaveClear []float64 `yaml:"waveClear,omitempty"`
	// WaveLive records the tracked live count per wave.
	WaveLive []int `yaml:"waveLive,omitempty"`
	// CurveEmitted records how many spawns each curve has emitted so far.
	CurveEmitted []int `yaml:"curveEmitted,omitempty"`
	// LiveByKind records the tracked live count per budgeted enemy kind.
	LiveByKind map[string]int `yaml:"liveByKind,omitempty"`
	// PendingRewards holds cleared-wave rewards not yet drained.
	PendingRewards []WaveReward `yaml:"pendingRewards,omitempty"`
}

// SetState restores a director snapshot taken from a director of the same document.
func (d *Director) SetState(s State) {
	d.elapsed = s.Elapsed
	d.next = make([]int, len(d.next))
	copy(d.next, s.Next)
	d.live = s.Live
	d.stream.SetState(s.Random)

	clear(d.waveCalled)
	copy(d.waveCalled, s.WaveCalled)
	clear(d.waveStarted)
	copy(d.waveStarted, s.WaveStarted)
	clear(d.waveStart)
	copy(d.waveStart, s.WaveStart)
	clear(d.waveCleared)
	copy(d.waveCleared, s.WaveCleared)
	clear(d.waveClear)
	copy(d.waveClear, s.WaveClear)
	clear(d.waveLive)
	copy(d.waveLive, s.WaveLive)

	clear(d.curveEmitted)
	copy(d.curveEmitted, s.CurveEmitted)

	clear(d.liveKind)
	for name, n := range s.LiveByKind {
		if idx, ok := d.kindIndex[name]; ok && n > 0 {
			d.liveKind[idx] = n
		}
	}

	d.pendingRewards = append(d.pendingRewards[:0], s.PendingRewards...)
}
