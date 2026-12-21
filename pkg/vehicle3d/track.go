package vehicle3d

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"go.yaml.in/yaml/v3"
)

// TrackVersion is the Track schema version written by EncodeTrack / (*Track).Encode and accepted by ParseTrack.
const TrackVersion = 1

// TrackSchemaURL is where the JSON Schema of version 1 vehicle3d track documents is published.
const TrackSchemaURL = "https://nsgo.games/schemas/vehicle3d-track.v1.json"

// TrackSchemaComment is the first line EncodeTrack / (*Track).Encode writes so YAML language servers validate and complete track files automatically.
const TrackSchemaComment = "# yaml-language-server: $schema=" + TrackSchemaURL

const fixVehicleTrack = "write the vehicle track as version: 1 YAML matching " + TrackSchemaURL

// maxTrackCheckpoints bounds Track.Checkpoints so a malformed file cannot ask for unbounded trigger bodies.
const maxTrackCheckpoints = 256

// maxTrackWaypoints bounds Track.RacingLine so a malformed file cannot ask for unbounded AI waypoints.
const maxTrackWaypoints = 16384

// Track is a versioned racing circuit document: an ordered list of box checkpoint gates
// (checkpoint 0 is the start/finish line), an optional default lap count, and an optional
// AI racing line of waypoints with target speeds. Lengths are in meters and speeds in m/s.
type Track struct {
	// Version is the schema version; it must equal TrackVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Name optionally labels the track.
	Name string `yaml:"name,omitempty"`
	// Laps is the optional default number of laps for a race on this track (omitted or 0 defaults to 1 in NewRaceFromTrack; when set in YAML it must be >= 1).
	Laps int `yaml:"laps,omitempty" schema:"minimum=1"`
	// Checkpoints lists the checkpoint gates in track order (2 to 256 entries); index 0 is the start/finish line.
	Checkpoints []CheckpointGate `yaml:"checkpoints" schema:"required,minItems=2,maxItems=256"`
	// RacingLine optionally lists ordered waypoints along the track with target speeds for AI drivers (at most 16384 entries).
	RacingLine []Waypoint `yaml:"racingLine,omitempty" schema:"maxItems=16384"`
}

// CheckpointGate describes one static box trigger gate along a Track.
// Checkpoint 0 is the start/finish line.
type CheckpointGate struct {
	// Name optionally labels the gate, such as "start-finish" or "sector-1".
	Name string `yaml:"name,omitempty"`
	// Center is the gate's world-space center [x, y, z] in meters.
	Center [3]float32 `yaml:"center,flow" schema:"required,minItems=3,maxItems=3"`
	// HalfExtents are the box trigger's half-sizes [hx, hy, hz] in meters along its local axes (each > 0).
	HalfExtents [3]float32 `yaml:"halfExtents,flow" schema:"required,minItems=3,maxItems=3"`
	// Rotation is the gate's optional orientation quaternion [x, y, z, w]. Omitted (or zero in Go) defaults to the identity quaternion [0, 0, 0, 1].
	Rotation [4]float32 `yaml:"rotation,omitempty,flow" schema:"minItems=4,maxItems=4"`
}

// Waypoint is one sample on a Track's AI racing line.
type Waypoint struct {
	// Position is the waypoint's world-space coordinates [x, y, z] in meters.
	Position [3]float32 `yaml:"position,flow" schema:"required,minItems=3,maxItems=3"`
	// TargetSpeed is the desired vehicle speed in m/s at this waypoint (>= 0; 0 leaves the target speed unspecified).
	TargetSpeed float32 `yaml:"targetSpeed,omitempty" schema:"minimum=0"`
}

// Quat returns the gate's orientation as a unit physics3d.Quat, defaulting to physics3d.QuatIdentity() when Rotation is zero, degenerate, or non-finite.
func (g CheckpointGate) Quat() physics3d.Quat {
	q := sanitizeCheckpointRot(physics3d.Quat{X: g.Rotation[0], Y: g.Rotation[1], Z: g.Rotation[2], W: g.Rotation[3]})
	return q.Norm()
}

// Validate checks that t uses TrackVersion, has a non-negative lap count, 2 to 256 valid checkpoint gates, and at most 16384 valid racing-line waypoints.
func (t *Track) Validate() error {
	if t == nil {
		return loaderr.Errorf("", fixVehicleTrack, "vehicle3d: nil track")
	}
	if t.Version != TrackVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", TrackVersion), "vehicle3d: unsupported track version %d (want %d)", t.Version, TrackVersion)
	}
	if t.Laps < 0 {
		return loaderr.Errorf("laps", "set laps to an integer >= 1, or omit it", "vehicle3d: track laps %d must be >= 0", t.Laps)
	}
	if len(t.Checkpoints) < 2 {
		return loaderr.Errorf("checkpoints", "add at least 2 checkpoint gates under checkpoints", "vehicle3d: track needs at least 2 checkpoints, got %d", len(t.Checkpoints))
	}
	if len(t.Checkpoints) > maxTrackCheckpoints {
		return loaderr.Errorf("checkpoints", fmt.Sprintf("reduce checkpoints to at most %d entries", maxTrackCheckpoints), "vehicle3d: track has %d checkpoints (max %d)", len(t.Checkpoints), maxTrackCheckpoints)
	}
	for i := range t.Checkpoints {
		g := &t.Checkpoints[i]
		gPath := loaderr.Path("checkpoints", i)
		for j, c := range g.Center {
			if !finite(c) {
				return loaderr.Errorf(loaderr.Join(gPath, "center", j), "set center coordinates to finite numbers", "vehicle3d: checkpoint %d: center[%d] must be finite", i, j)
			}
		}
		for j, e := range g.HalfExtents {
			if err := positive(loaderr.Join(gPath, "halfExtents", j), fmt.Sprintf("halfExtents[%d]", j), e); err != nil {
				return err
			}
		}
		if g.Rotation != ([4]float32{}) {
			var lenSq float32
			for j, c := range g.Rotation {
				if !finite(c) {
					return loaderr.Errorf(loaderr.Join(gPath, "rotation", j), "set rotation quaternion components to finite numbers", "vehicle3d: checkpoint %d: rotation[%d] must be finite", i, j)
				}
				lenSq += float32(c * c)
			}
			if !finite(lenSq) || lenSq < 1e-6 {
				return loaderr.Errorf(loaderr.Join(gPath, "rotation"), "set rotation to a non-zero finite quaternion [x, y, z, w] such as [0, 0, 0, 1], or omit it", "vehicle3d: checkpoint %d has a degenerate rotation", i)
			}
		}
	}
	if len(t.RacingLine) > maxTrackWaypoints {
		return loaderr.Errorf("racingLine", fmt.Sprintf("reduce racingLine to at most %d waypoints", maxTrackWaypoints), "vehicle3d: track has %d racingLine waypoints (max %d)", len(t.RacingLine), maxTrackWaypoints)
	}
	for i, wp := range t.RacingLine {
		wPath := loaderr.Path("racingLine", i)
		for j, c := range wp.Position {
			if !finite(c) {
				return loaderr.Errorf(loaderr.Join(wPath, "position", j), "set position coordinates to finite numbers", "vehicle3d: racingLine[%d]: position[%d] must be finite", i, j)
			}
		}
		if err := nonNegative(loaderr.Join(wPath, "targetSpeed"), "targetSpeed", wp.TargetSpeed); err != nil {
			return err
		}
	}
	return nil
}

// ParseTrack decodes a YAML Track and validates it. Unknown fields, trailing YAML documents, explicit laps: 0, and explicit zero rotations are rejected with a *loaderr.Error carrying line, column, field path, and fix hint.
func ParseTrack(data []byte) (*Track, error) {
	tr, err := parseTrack(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixVehicleTrack)
	}
	return tr, nil
}

func parseTrack(data []byte) (*Track, error) {
	var tr Track
	if err := decodeStrict(data, &tr, fixVehicleTrack); err != nil {
		return nil, err
	}
	if err := tr.Validate(); err != nil {
		return nil, err
	}
	if err := checkExplicitTrackZeros(data, &tr); err != nil {
		return nil, err
	}
	// `racingLine: []` and `racingLine:` (null) both mean no racing line; keep one in-memory form so a parse, encode and parse round trip is lossless.
	if len(tr.RacingLine) == 0 {
		tr.RacingLine = nil
	}
	yamlzero.Normalize(&tr)
	return &tr, nil
}

// checkExplicitTrackZeros rejects explicit `laps: 0` or `rotation: [0, 0, 0, 0]` in YAML while allowing those fields to be omitted (which decode to Go zero values).
func checkExplicitTrackZeros(data []byte, tr *Track) error {
	needLaps := tr.Laps == 0
	needRot := false
	for i := range tr.Checkpoints {
		if tr.Checkpoints[i].Rotation == ([4]float32{}) {
			needRot = true
			break
		}
	}
	if !needLaps && !needRot {
		return nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil
	}
	root := resolveYAMLAlias(doc.Content[0])
	if root == nil || root.Kind != yaml.MappingNode {
		return nil
	}
	if needLaps {
		if lv := yamlMappingValue(root, "laps"); lv != nil && lv.Tag != "!!null" {
			return loaderr.Errorf("laps", "set laps to an integer >= 1, or omit it", "vehicle3d: track laps must be >= 1, got %d", tr.Laps)
		}
	}
	if needRot {
		if cps := yamlMappingValue(root, "checkpoints"); cps != nil && cps.Kind == yaml.SequenceNode {
			for idx, item := range cps.Content {
				if idx >= len(tr.Checkpoints) || tr.Checkpoints[idx].Rotation != ([4]float32{}) {
					continue
				}
				m := resolveYAMLAlias(item)
				if m == nil || m.Kind != yaml.MappingNode {
					continue
				}
				if rv := yamlMappingValue(m, "rotation"); rv != nil && rv.Tag != "!!null" {
					return loaderr.Errorf(loaderr.Path("checkpoints", idx, "rotation"), "set rotation to a non-zero finite quaternion [x, y, z, w] such as [0, 0, 0, 1], or omit it", "vehicle3d: checkpoint %d has a zero rotation", idx)
				}
			}
		}
	}
	return nil
}

func resolveYAMLAlias(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func yamlMappingValue(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return resolveYAMLAlias(m.Content[i+1])
		}
	}
	return nil
}

// trackEncode omits zero checkpoint rotations because yaml/v3 does not treat fixed-length arrays as empty for omitempty.
type trackEncode struct {
	Version     int                    `yaml:"version"`
	Name        string                 `yaml:"name,omitempty"`
	Laps        int                    `yaml:"laps,omitempty"`
	Checkpoints []checkpointGateEncode `yaml:"checkpoints"`
	RacingLine  []Waypoint             `yaml:"racingLine,omitempty"`
}

type checkpointGateEncode struct {
	Name        string      `yaml:"name,omitempty"`
	Center      [3]float32  `yaml:"center,flow"`
	HalfExtents [3]float32  `yaml:"halfExtents,flow"`
	Rotation    *[4]float32 `yaml:"rotation,omitempty,flow"`
}

// EncodeTrack validates t and serializes it as deterministic 2-space YAML prefixed with TrackSchemaComment that ParseTrack reads back unchanged.
func EncodeTrack(t *Track) ([]byte, error) {
	if err := t.Validate(); err != nil {
		return nil, err
	}
	clean := yamlzero.Clean(t)
	wire := trackEncode{
		Version:     clean.Version,
		Name:        clean.Name,
		Laps:        clean.Laps,
		Checkpoints: make([]checkpointGateEncode, len(clean.Checkpoints)),
		RacingLine:  clean.RacingLine,
	}
	for i := range clean.Checkpoints {
		g := clean.Checkpoints[i]
		eg := checkpointGateEncode{
			Name:        g.Name,
			Center:      g.Center,
			HalfExtents: g.HalfExtents,
		}
		if g.Rotation != ([4]float32{}) {
			rot := g.Rotation
			eg.Rotation = &rot
		}
		wire.Checkpoints[i] = eg
	}
	var buf bytes.Buffer
	buf.WriteString(TrackSchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&wire); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("vehicle3d: track: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("vehicle3d: track: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Encode validates t and serializes it as deterministic 2-space YAML prefixed with TrackSchemaComment; equivalent to EncodeTrack(t).
func (t *Track) Encode() ([]byte, error) {
	return EncodeTrack(t)
}

// AddToWorld adds one static box trigger body per checkpoint gate in t.Checkpoints order using AddCheckpointAt and returns them ready for NewRace.
// Returns nil when t or world is nil or t has no checkpoints.
func (t *Track) AddToWorld(world *physics3d.World) []*physics3d.Body {
	if t == nil || world == nil || len(t.Checkpoints) == 0 {
		return nil
	}
	bodies := make([]*physics3d.Body, len(t.Checkpoints))
	for i, g := range t.Checkpoints {
		shape := physics3d.BoxShape(physics3d.Box{
			HalfExtents: physics3d.Vec3{X: g.HalfExtents[0], Y: g.HalfExtents[1], Z: g.HalfExtents[2]},
		})
		pos := physics3d.Vec3{X: g.Center[0], Y: g.Center[1], Z: g.Center[2]}
		rot := physics3d.Quat{X: g.Rotation[0], Y: g.Rotation[1], Z: g.Rotation[2], W: g.Rotation[3]}
		bodies[i] = AddCheckpointAt(world, shape, pos, rot)
	}
	return bodies
}

// NewRaceFromTrack validates track, spawns its checkpoint gates as static trigger bodies in world via AddToWorld, and returns a Race configured for track.Laps (defaulting to 1 when track.Laps is 0).
// If world is nil or track is invalid, no bodies are added to world.
func NewRaceFromTrack(world *physics3d.World, track *Track) (*Race, error) {
	if world == nil {
		return nil, errors.New("vehicle3d: nil world")
	}
	if err := track.Validate(); err != nil {
		return nil, err
	}
	laps := track.Laps
	if laps == 0 {
		laps = 1
	}
	cps := track.AddToWorld(world)
	return NewRace(laps, cps...)
}
