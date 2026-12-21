package rhythm

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

const fixChart = "write the chart as version: 1 YAML naming its beat map, with notes in time order"

// ChartVersion is the chart schema version this package reads and writes.
const ChartVersion = 1

// Limits a chart is validated against.
const (
	// MaxNotes is the most notes one chart may hold.
	MaxNotes = 10_000
	// MaxLanes is the most lanes a chart may use; a note's lane is 0 to MaxLanes-1.
	MaxLanes = 128
	// MaxLevel is the highest difficulty level a chart may give.
	MaxLevel = 99
)

// Chart is one difficulty of a track: the notes a player hits, as written in a versioned YAML file beside the track's beat map, such as night-drive-easy.chart.yaml.
//
//	version: 1
//	beatMap: night-drive.beatmap.yaml
//	id: easy
//	name: Easy
//	level: 2
//	notes:
//	  - {beat: 4, lane: 0}
//	  - {beat: 6, lane: 1, length: 2}
//
// A note's beat counts in the beats of the beat map, so a chart stays on the music through every tempo change. ParseChart and EncodeChart keep the fields in this order, a note to a line, and round-trip a valid chart unchanged; ValidatePlay checks a chart against the lanes and the end of the song a game plays it in.
type Chart struct {
	// Version is the schema version; it must be ChartVersion.
	Version int `yaml:"version" schema:"required"`
	// BeatMap is the track's beat map: a slash-separated path relative to the chart file's directory, such as night-drive.beatmap.yaml, with no .. element.
	BeatMap string `yaml:"beatMap" schema:"required,minLength=1"`
	// ID names the chart among the track's charts, such as in saved records; lower-case letters, digits and -, starting with a letter.
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Name is the difficulty's name a game shows, such as Easy.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Level is how hard the chart is, 1 to MaxLevel.
	Level int `yaml:"level" schema:"required,minimum=1,maximum=99"`
	// Notes are the notes in time order, and in lane order at one beat; 1 to MaxNotes of them.
	Notes []Note `yaml:"notes" schema:"required,minItems=1,maxItems=10000"`
}

// Note is a note to hit: in Lane, at Beat of the beat map, and held for Length beats when it is a hold note.
type Note struct {
	// Beat is when the note is hit, in beats, from 0 to MaxBeat.
	Beat float64 `yaml:"beat" schema:"required,minimum=0,maximum=1000000"`
	// Lane is the lane it falls in, 0 to MaxLanes-1, counted from the left.
	Lane int `yaml:"lane" schema:"required,minimum=0,maximum=127"`
	// Length is how many beats a hold note is held after Beat; 0, or none, for a tap. No other note of its lane starts before it ends.
	Length float64 `yaml:"length,omitempty" schema:"minimum=0"`
}

// noteFields is Note without its MarshalYAML, which encodes through it.
type noteFields Note

// MarshalYAML writes a note on one line, {beat: 4, lane: 1}, so a chart reads as a list of hits.
func (n Note) MarshalYAML() (any, error) {
	var node yaml.Node
	if err := node.Encode(noteFields(n)); err != nil {
		return nil, err
	}
	node.Style = yaml.FlowStyle
	return &node, nil
}

// End returns the beat the note ends at: Beat for a tap, Beat+Length for a hold.
func (n Note) End() float64 { return n.Beat + n.Length }

// chartIDPattern is what a chart's ID may be.
var chartIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// ParseChart decodes a YAML chart and validates it. Unknown fields, a second YAML document, anchors and aliases, and a fraction where a whole number belongs are refused.
func ParseChart(data []byte) (*Chart, error) {
	c, err := parseChart(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixChart)
	}
	return c, nil
}

func parseChart(data []byte) (*Chart, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixChart, "rhythm: empty chart")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Chart
	if err := dec.Decode(&c); err != nil {
		return nil, fmt.Errorf("rhythm: decode chart: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the chart; remove the trailing --- document", "rhythm: chart has a second YAML document")
		}
		return nil, fmt.Errorf("rhythm: decode chart: %w", err)
	}
	if err := requireIntegers(data, []string{"version", "level"}, map[string][]string{"notes": {"lane"}}); err != nil {
		return nil, err
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	yamlzero.Normalize(&c)
	return &c, nil
}

// EncodeChart validates c and writes it as deterministic 2-space YAML, ChartSchemaComment on its first line and a note to a line, that ParseChart reads back to an equal chart.
func EncodeChart(c *Chart) ([]byte, error) {
	if c == nil {
		return nil, errors.New("rhythm: nil chart")
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return encodeYAMLWithComment(ChartSchemaComment, c)
}

// Validate reports the first way c breaks the version 1 schema: a wrong version, a beat map path, ID, name or level missing or malformed, no notes or too many, a note out of range, out of order, or starting in a lane before the hold before it in that lane ends.
func (c *Chart) Validate() error {
	if c == nil {
		return loaderr.Errorf("", fixChart, "rhythm: nil chart")
	}
	switch {
	case c.Version != ChartVersion:
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", ChartVersion), "rhythm: chart version %d, want %d", c.Version, ChartVersion)
	case !validChartPath(c.BeatMap):
		return loaderr.Errorf("beatMap", "set beatMap to the beat map's slash-separated path from the chart's directory, such as song.beatmap.yaml", "rhythm: chart beatMap %q is not a relative path without .. elements", c.BeatMap)
	case !chartIDPattern.MatchString(c.ID):
		return loaderr.Errorf("id", "write id in lower-case letters, digits and -, starting with a letter", "rhythm: chart id %q is not lower-case letters, digits and -, starting with a letter", c.ID)
	case strings.TrimSpace(c.Name) == "":
		return loaderr.Errorf("name", "name the difficulty, such as Easy", "rhythm: chart %s has no name", c.ID)
	case c.Level < 1 || c.Level > MaxLevel:
		return loaderr.Errorf("level", fmt.Sprintf("set level to a whole number from 1 to %d", MaxLevel), "rhythm: chart %s: level %d is not within 1 to %d", c.ID, c.Level, MaxLevel)
	case len(c.Notes) == 0:
		return loaderr.Errorf("notes", "add at least one note", "rhythm: chart %s has no notes", c.ID)
	case len(c.Notes) > MaxNotes:
		return loaderr.Errorf("notes", fmt.Sprintf("keep at most %d notes", MaxNotes), "rhythm: chart %s: %d notes, at most %d", c.ID, len(c.Notes), MaxNotes)
	}
	// holdEnd is the beat the last note of each lane ends at; a tap ends where it starts, which the order check already passes.
	var holdEnd [MaxLanes]float64
	for i, n := range c.Notes {
		switch {
		case !finite(n.Beat) || n.Beat < 0 || n.Beat > MaxBeat:
			return loaderr.Errorf(loaderr.Path("notes", i, "beat"), fmt.Sprintf("set beat to a finite number in [0, %d]", MaxBeat), "rhythm: chart %s: notes[%d]: beat %v is not within 0 to %d", c.ID, i, n.Beat, MaxBeat)
		case n.Lane < 0 || n.Lane >= MaxLanes:
			return loaderr.Errorf(loaderr.Path("notes", i, "lane"), fmt.Sprintf("set lane to a whole number in [0, %d]", MaxLanes-1), "rhythm: chart %s: notes[%d]: lane %d is not within 0 to %d", c.ID, i, n.Lane, MaxLanes-1)
		case !finite(n.Length) || n.Length < 0 || n.End() > MaxBeat:
			return loaderr.Errorf(loaderr.Path("notes", i, "length"), fmt.Sprintf("set length to 0 or more beats, ending by beat %d", MaxBeat), "rhythm: chart %s: notes[%d]: length %v is not 0 or more beats ending by beat %d", c.ID, i, n.Length, MaxBeat)
		case i > 0 && !noteBefore(c.Notes[i-1], n):
			return loaderr.Errorf(loaderr.Path("notes", i, "beat"), "list notes in time order, and in lane order at one beat", "rhythm: chart %s: notes[%d] at beat %v in lane %d does not come after the note before it", c.ID, i, n.Beat, n.Lane)
		case n.Beat < holdEnd[n.Lane]:
			return loaderr.Errorf(loaderr.Path("notes", i, "beat"), "start a note after the hold before it in its lane ends", "rhythm: chart %s: notes[%d] at beat %v starts in lane %d before the hold there ends at beat %v", c.ID, i, n.Beat, n.Lane, holdEnd[n.Lane])
		}
		holdEnd[n.Lane] = n.End()
	}
	return nil
}

// ValidatePlay reports the first way c, valid or not, does not fit a game that plays it on lanes lanes in a song that ends at endBeat of the beat map: what Validate reports, a note in a lane past the last, or a note that starts at or after endBeat or is held past it.
func (c *Chart) ValidatePlay(lanes int, endBeat float64) error {
	if lanes < 1 || lanes > MaxLanes {
		return fmt.Errorf("rhythm: %d lanes is not within 1 to %d", lanes, MaxLanes)
	}
	if !finite(endBeat) || endBeat <= 0 || endBeat > MaxBeat {
		return fmt.Errorf("rhythm: end beat %v is not more than 0 and at most %d", endBeat, MaxBeat)
	}
	if err := c.Validate(); err != nil {
		return err
	}
	for i, n := range c.Notes {
		switch {
		case n.Lane >= lanes:
			return loaderr.Errorf(loaderr.Path("notes", i, "lane"), fmt.Sprintf("set lane to a whole number in [0, %d]", lanes-1), "rhythm: chart %s: notes[%d]: lane %d is not within 0 to %d", c.ID, i, n.Lane, lanes-1)
		case n.Beat >= endBeat:
			return loaderr.Errorf(loaderr.Path("notes", i, "beat"), fmt.Sprintf("place the note before the song's end at beat %v", endBeat), "rhythm: chart %s: notes[%d]: beat %v is not before the song's end at beat %v", c.ID, i, n.Beat, endBeat)
		case n.End() > endBeat:
			return loaderr.Errorf(loaderr.Path("notes", i, "length"), fmt.Sprintf("end the hold by the song's end at beat %v", endBeat), "rhythm: chart %s: notes[%d]: the hold ends at beat %v, after the song's end at beat %v", c.ID, i, n.End(), endBeat)
		}
	}
	return nil
}

// noteBefore reports whether a comes before b: at an earlier beat, or at the same beat in a lane to its left.
func noteBefore(a, b Note) bool {
	return a.Beat < b.Beat || a.Beat == b.Beat && a.Lane < b.Lane
}

// validChartPath reports whether p is a slash-separated relative path with no empty, . or .. element and no backslash, so it names the same file on every platform and stays inside the chart's directory.
func validChartPath(p string) bool {
	return p != "." && fs.ValidPath(p) && !strings.Contains(p, `\`)
}
