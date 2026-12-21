package bullets

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

const fixBullets = "write the bullet pattern file as version: 1 YAML with valid patterns"

// FormatVersion is the pattern file schema version that Parse accepts and Encode writes.
const FormatVersion = 1

// MaxCount is the most bullets one shot of a pattern may fire.
const MaxCount = 4096

// MinInterval is the shortest Interval a pattern may have, other than 0: shorter intervals would fire thousands of shots a frame.
const MinInterval = time.Millisecond

// Kind is how a pattern places the bullets of a shot.
type Kind string

const (
	// Ring fires Count bullets spaced evenly around a full turn, the first at Angle, turned by Spin more each shot.
	Ring Kind = "ring"
	// Spiral is a ring that turns by Spin (which must not be 0) each shot, so short intervals trace spiral arms: one arm per bullet of Count.
	Spiral Kind = "spiral"
	// Aimed fires Count bullets spread evenly across Spread degrees, centered on the direction from the emitter to its target, turned by Angle and by Spin each shot.
	Aimed Kind = "aimed"
)

// File is a pattern file: a schema version and its patterns, in the order written.
type File struct {
	// Version is the schema version; it must equal FormatVersion.
	Version int `yaml:"version"`
	// Patterns are the file's patterns, each with a unique name.
	Patterns []Pattern `yaml:"patterns"`
}

// Pattern is one bullet pattern: how its shots place, aim and time their bullets, and how those bullets move, live and look.
type Pattern struct {
	// Name identifies the pattern in its file; it must be unique and not empty.
	Name string `yaml:"name"`
	// Kind is how a shot places its bullets: Ring, Spiral or Aimed.
	Kind Kind `yaml:"kind"`
	// Frame is the name of the atlas frame that draws each bullet; an empty Frame spawns bullets that move and collide but draw nothing.
	Frame string `yaml:"frame,omitempty"`
	// Count is the number of bullets each shot fires, from 1 to MaxCount.
	Count int `yaml:"count"`
	// Speed is each bullet's starting speed in points a second.
	Speed float32 `yaml:"speed"`
	// SpeedJitter varies each bullet's starting speed by a random amount in [-SpeedJitter, SpeedJitter), never below 0.
	SpeedJitter float32 `yaml:"speedJitter,omitempty"`
	// SpeedCurve, when not empty, multiplies the starting speed of the bullets of a shot by index: bullet i of a shot starts at Speed times SpeedCurve[i % len(SpeedCurve)], before SpeedJitter. A curve shorter than Count repeats around the shot, so a ring of 40 bullets with a curve of 8 multipliers fires a five-petalled flower, and a curve as long as Count gives each bullet of an aimed fan its own speed. Each multiplier is finite and not negative, and the curve holds at most MaxCount of them.
	SpeedCurve []float32 `yaml:"speedCurve,omitempty,flow"`
	// Angle is the direction of a shot's first bullet in degrees, clockwise from +X; for Aimed, it turns the whole burst from the target's direction.
	Angle float32 `yaml:"angle,omitempty"`
	// Spread is the arc in degrees an Aimed burst covers, from its first bullet to its last; it applies to Aimed only, and must be above 0 when Count is above 1.
	Spread float32 `yaml:"spread,omitempty"`
	// AngleJitter turns each bullet by a random amount in [-AngleJitter, AngleJitter) degrees.
	AngleJitter float32 `yaml:"angleJitter,omitempty"`
	// Spin turns each shot by this many degrees more than the one before.
	Spin float32 `yaml:"spin,omitempty"`
	// Sweep swings each shot back and forth by up to this many degrees on top of Angle and Spin: a shot fired t after the pattern's first shot turns by Sweep * sin(2π t / SweepPeriod), clockwise first when Sweep is positive. It needs a SweepPeriod.
	Sweep float32 `yaml:"sweep,omitempty"`
	// SweepPeriod is how long one back-and-forth swing of Sweep takes; it is set exactly when Sweep is not 0.
	SweepPeriod time.Duration `yaml:"sweepPeriod,omitempty"`
	// Shots is the number of shots the pattern fires; 0 fires until the emitter is stopped.
	Shots int `yaml:"shots"`
	// Delay is the time before the first shot.
	Delay time.Duration `yaml:"delay,omitempty"`
	// Interval is the time between shots; it must be at least MinInterval, or 0 when Shots is 1.
	Interval time.Duration `yaml:"interval,omitempty"`
	// Lifetime is how long each bullet lives; 0 keeps it until it leaves the field's bounds or is removed.
	Lifetime time.Duration `yaml:"lifetime,omitempty"`
	// Accel changes each bullet's speed by this many points a second, each second; a bullet slowed to 0 stops.
	Accel float32 `yaml:"accel,omitempty"`
	// Turn curves each bullet's path by this many degrees a second, clockwise when positive.
	Turn float32 `yaml:"turn,omitempty"`
	// Radius is each bullet's hit radius in points, which the field also uses to tell when a bullet has left its bounds.
	Radius float32 `yaml:"radius,omitempty"`
	// FaceHeading turns each bullet's sprite to the direction it moves, for bullets whose picture has a front.
	FaceHeading bool `yaml:"faceHeading,omitempty"`
	// Z orders the bullets' sprites in the field's batch.
	Z int `yaml:"z,omitempty"`
	// Then, when set, splits each bullet into a sub-pattern: see Then.
	Then *Then `yaml:"then,omitempty"`
}

// Then splits a bullet into another pattern of its file, such as a shell that bursts into a ring.
//
// When the bullet has lived After, or its Lifetime when After is 0, its field removes it and starts the named pattern where it is, turned to its heading: a Ring or Spiral sub-pattern's Angle counts from the heading, and an Aimed one aims along it. The sub-pattern runs its whole schedule, Delay, Shots and Interval, from that spot, drawing its jitter from a stream seeded by the parent emitter's stream, so the same seed spawns the same children. A bullet removed earlier, by leaving the field's bounds, by Field.RemoveFunc or by Field.Clear, does not split.
type Then struct {
	// Pattern names the sub-pattern; it must be another pattern of the same file that fires a limited number of Shots, and following Then from it must never lead back.
	Pattern string `yaml:"pattern"`
	// After is how long the bullet lives before it splits; 0 splits it at the end of its Lifetime, which must then be set. It must not be longer than a set Lifetime.
	After time.Duration `yaml:"after,omitempty"`
}

// Parse decodes and validates a YAML pattern file. Unknown fields, trailing YAML documents and invalid patterns are refused.
func Parse(data []byte) (*File, error) {
	f, err := parseFile(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixBullets)
	}
	return f, nil
}

func parseFile(data []byte) (*File, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixBullets, "bullets: empty pattern file")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f File
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("bullets: decode: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the pattern file; remove the trailing --- document", "bullets: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("bullets: decode: %w", err)
	}
	if err := f.Validate(); err != nil {
		return nil, err
	}
	for i := range f.Patterns {
		if len(f.Patterns[i].SpeedCurve) == 0 {
			f.Patterns[i].SpeedCurve = nil
		}
	}
	yamlzero.Normalize(&f)
	return &f, nil
}

// Encode validates f and writes it as YAML with 2-space indents, its fields in a fixed order and optional fields left out when zero, so encoding the same file always gives the same bytes and Parse reads them back unchanged.
func Encode(f *File) ([]byte, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(f)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("bullets: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("bullets: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate checks the file's version, that its pattern names are unique, that each pattern is valid, and that each Then names a pattern of the file with a limited number of shots without leading back to itself.
func (f *File) Validate() error {
	if f == nil {
		return loaderr.Errorf("", fixBullets, "bullets: nil pattern file")
	}
	if f.Version != FormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", FormatVersion), "bullets: unsupported version %d (want %d)", f.Version, FormatVersion)
	}
	seen := make(map[string]bool, len(f.Patterns))
	for i := range f.Patterns {
		p := &f.Patterns[i]
		pPath := loaderr.Path("patterns", i)
		if err := p.validateAt(pPath, fmt.Sprintf("bullets: patterns[%d]: ", i)); err != nil {
			return err
		}
		if seen[p.Name] {
			return loaderr.Errorf(loaderr.Join(pPath, "name"), "give each pattern a unique name", "bullets: patterns[%d]: duplicate name %q", i, p.Name)
		}
		seen[p.Name] = true
	}
	return f.validateThen()
}

// validateThen checks that each pattern's Then names another pattern of the file that fires a limited number of shots, and that following Then from any pattern never leads back to it.
func (f *File) validateThen() error {
	index := make(map[string]int, len(f.Patterns))
	for i := range f.Patterns {
		index[f.Patterns[i].Name] = i
	}
	for i := range f.Patterns {
		p := &f.Patterns[i]
		if p.Then == nil {
			continue
		}
		field := loaderr.Join(loaderr.Path("patterns", i), "then", "pattern")
		j, ok := index[p.Then.Pattern]
		if !ok {
			return loaderr.Errorf(field, "name a pattern of this file in then.pattern", "bullets: patterns[%d]: pattern %q splits into unknown pattern %q", i, p.Name, p.Then.Pattern)
		}
		if f.Patterns[j].Shots == 0 {
			return loaderr.Errorf(field, fmt.Sprintf("set shots of pattern %q above 0, or split into another pattern", p.Then.Pattern), "bullets: patterns[%d]: pattern %q splits into pattern %q, which fires unlimited shots", i, p.Name, p.Then.Pattern)
		}
		// Each pattern has at most one Then, so the patterns reachable from i form a chain; it is a cycle through i when it comes back to i within len(f.Patterns) links.
		chain := []string{p.Name}
		for k, n := j, 0; n < len(f.Patterns); n++ {
			chain = append(chain, f.Patterns[k].Name)
			if k == i {
				return loaderr.Errorf(field, "split into a pattern that does not lead back to this one", "bullets: patterns[%d]: then forms a cycle: %s", i, strings.Join(chain, " -> "))
			}
			next := f.Patterns[k].Then
			if next == nil {
				break
			}
			if k, ok = index[next.Pattern]; !ok {
				break
			}
		}
	}
	return nil
}

// Pattern returns the file's pattern named name, or nil and false when it has none.
func (f *File) Pattern(name string) (*Pattern, bool) {
	for i := range f.Patterns {
		if f.Patterns[i].Name == name {
			return &f.Patterns[i], true
		}
	}
	return nil, false
}

// Validate checks that p names itself, has a known kind, fires 1 to MaxCount bullets a shot, has finite numbers in range, pairs Sweep with SweepPeriod, gives Then a pattern name and a split time within the bullet's life, and times its shots so that they end or repeat after an interval of at least MinInterval. Whether Then's pattern exists is checked by File.Validate.
func (p *Pattern) Validate() error {
	return p.validateAt("", "")
}

func (p *Pattern) validateAt(base, prefix string) error {
	if p.Name == "" {
		return loaderr.Errorf(loaderr.Join(base, "name"), "give the pattern a non-empty name", "%spattern has no name", prefix)
	}
	switch p.Kind {
	case Ring, Spiral, Aimed:
	default:
		return loaderr.Errorf(loaderr.Join(base, "kind"), "set kind to ring, spiral or aimed", "%spattern %q: unknown kind %q (want ring, spiral or aimed)", prefix, p.Name, p.Kind)
	}
	if p.Count < 1 || p.Count > MaxCount {
		return loaderr.Errorf(loaderr.Join(base, "count"), fmt.Sprintf("set count to an integer in [1, %d]", MaxCount), "%spattern %q: count %d out of range [1, %d]", prefix, p.Name, p.Count, MaxCount)
	}
	for _, v := range []struct {
		name     string
		value    float32
		positive bool
	}{
		{"speed", p.Speed, true},
		{"speedJitter", p.SpeedJitter, true},
		{"angle", p.Angle, false},
		{"spread", p.Spread, true},
		{"angleJitter", p.AngleJitter, true},
		{"spin", p.Spin, false},
		{"sweep", p.Sweep, false},
		{"accel", p.Accel, false},
		{"turn", p.Turn, false},
		{"radius", p.Radius, true},
	} {
		if !finite(v.value) {
			return loaderr.Errorf(loaderr.Join(base, v.name), fmt.Sprintf("set %s to a finite number", v.name), "%spattern %q: %s %v is not finite", prefix, p.Name, v.name, v.value)
		}
		if v.positive && v.value < 0 {
			return loaderr.Errorf(loaderr.Join(base, v.name), fmt.Sprintf("set %s to a non-negative number", v.name), "%spattern %q: %s %v is negative", prefix, p.Name, v.name, v.value)
		}
	}
	if len(p.SpeedCurve) > MaxCount {
		return loaderr.Errorf(loaderr.Join(base, "speedCurve"), fmt.Sprintf("give speedCurve at most %d multipliers", MaxCount), "%spattern %q: speedCurve has %d multipliers, more than %d", prefix, p.Name, len(p.SpeedCurve), MaxCount)
	}
	for i, m := range p.SpeedCurve {
		if !finite(m) || m < 0 {
			return loaderr.Errorf(loaderr.Join(base, "speedCurve", i), "set each speedCurve multiplier to a finite, non-negative number", "%spattern %q: speedCurve[%d] %v is not a finite, non-negative number", prefix, p.Name, i, m)
		}
	}
	if p.Spread > 360 {
		return loaderr.Errorf(loaderr.Join(base, "spread"), "set spread to at most 360 degrees", "%spattern %q: spread %v is above 360", prefix, p.Name, p.Spread)
	}
	if p.Kind != Aimed && p.Spread != 0 {
		return loaderr.Errorf(loaderr.Join(base, "spread"), "remove spread or change kind to aimed", "%spattern %q: spread applies to aimed patterns only", prefix, p.Name)
	}
	if p.Kind == Aimed && p.Count > 1 && p.Spread == 0 {
		return loaderr.Errorf(loaderr.Join(base, "spread"), "set spread above 0 for a multi-bullet aimed pattern", "%spattern %q: an aimed pattern of %d bullets needs a spread above 0", prefix, p.Name, p.Count)
	}
	if p.Kind == Spiral && p.Spin == 0 {
		return loaderr.Errorf(loaderr.Join(base, "spin"), "set spin to a non-zero number of degrees for a spiral pattern", "%spattern %q: a spiral needs a spin other than 0", prefix, p.Name)
	}
	if p.Shots < 0 {
		return loaderr.Errorf(loaderr.Join(base, "shots"), "set shots to 0 (unlimited) or a positive integer", "%spattern %q: shots %d is negative", prefix, p.Name, p.Shots)
	}
	if p.Delay < 0 {
		return loaderr.Errorf(loaderr.Join(base, "delay"), "set delay to a non-negative duration", "%spattern %q: delay, interval and lifetime must not be negative", prefix, p.Name)
	}
	if p.Interval < 0 {
		return loaderr.Errorf(loaderr.Join(base, "interval"), "set interval to a non-negative duration", "%spattern %q: delay, interval and lifetime must not be negative", prefix, p.Name)
	}
	if p.Lifetime < 0 {
		return loaderr.Errorf(loaderr.Join(base, "lifetime"), "set lifetime to a non-negative duration", "%spattern %q: delay, interval and lifetime must not be negative", prefix, p.Name)
	}
	if p.SweepPeriod < 0 {
		return loaderr.Errorf(loaderr.Join(base, "sweepPeriod"), "set sweepPeriod to a positive duration", "%spattern %q: sweepPeriod %v is negative", prefix, p.Name, p.SweepPeriod)
	}
	if p.Sweep != 0 && p.SweepPeriod == 0 {
		return loaderr.Errorf(loaderr.Join(base, "sweepPeriod"), "set sweepPeriod to how long one swing of the sweep takes", "%spattern %q: a sweep needs a sweepPeriod above 0", prefix, p.Name)
	}
	if p.Sweep == 0 && p.SweepPeriod != 0 {
		return loaderr.Errorf(loaderr.Join(base, "sweep"), "set sweep to the degrees each swing turns, or remove sweepPeriod", "%spattern %q: sweepPeriod %v has no sweep", prefix, p.Name, p.SweepPeriod)
	}
	if t := p.Then; t != nil {
		if t.Pattern == "" {
			return loaderr.Errorf(loaderr.Join(base, "then", "pattern"), "name the pattern the bullet splits into", "%spattern %q: then names no pattern", prefix, p.Name)
		}
		if t.After < 0 {
			return loaderr.Errorf(loaderr.Join(base, "then", "after"), "set then.after to a non-negative duration", "%spattern %q: then.after %v is negative", prefix, p.Name, t.After)
		}
		if t.After == 0 && p.Lifetime == 0 {
			return loaderr.Errorf(loaderr.Join(base, "then", "after"), "set then.after above 0, or set lifetime so the bullet splits when it ends", "%spattern %q: then needs an after or a lifetime above 0", prefix, p.Name)
		}
		if p.Lifetime > 0 && t.After > p.Lifetime {
			return loaderr.Errorf(loaderr.Join(base, "then", "after"), "set then.after to at most the lifetime", "%spattern %q: then.after %v is longer than lifetime %v, so the bullet expires before it splits", prefix, p.Name, t.After, p.Lifetime)
		}
	}
	if p.Shots != 1 && p.Interval == 0 {
		return loaderr.Errorf(loaderr.Join(base, "interval"), fmt.Sprintf("set interval to at least %v, or set shots to 1", MinInterval), "%spattern %q: %s shots need an interval above 0", prefix, p.Name, shotsName(p.Shots))
	}
	if p.Interval != 0 && p.Interval < MinInterval {
		return loaderr.Errorf(loaderr.Join(base, "interval"), fmt.Sprintf("set interval to at least %v", MinInterval), "%spattern %q: interval %v is below the minimum of %v", prefix, p.Name, p.Interval, MinInterval)
	}
	return nil
}

func shotsName(n int) string {
	if n == 0 {
		return "unlimited"
	}
	return fmt.Sprint(n)
}

func finite(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}
