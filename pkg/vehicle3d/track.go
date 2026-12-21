package vehicle3d

import (
	"bytes"
	"errors"
	"fmt"
	"io"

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

// maxTrackMergeDepth bounds recursive YAML alias and merge-key (<<) traversal.
const maxTrackMergeDepth = 32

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
	if q.IsIdentity() {
		return physics3d.QuatIdentity()
	}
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

// ParseTrack decodes a YAML Track and validates it. Unknown fields, trailing YAML documents, fractional integer fields, omitted or null required vector fields, explicit laps: 0/null, and explicit zero/null rotations are rejected with a *loaderr.Error carrying line, column, field path, and fix hint.
func ParseTrack(data []byte) (*Track, error) {
	tr, err := parseTrack(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixVehicleTrack)
	}
	return tr, nil
}

type trackYAMLRefs struct {
	lapsNode *yaml.Node
	rotNodes map[int]*yaml.Node
}

func parseTrack(data []byte) (*Track, error) {
	refs, err := validateTrackYAML(data)
	if err != nil {
		return nil, err
	}
	var tr Track
	if err := decodeStrict(data, &tr, fixVehicleTrack); err != nil {
		return nil, err
	}
	if err := tr.Validate(); err != nil {
		return nil, err
	}
	if refs.lapsNode != nil && tr.Laps == 0 {
		return nil, &loaderr.Error{
			Line:    refs.lapsNode.Line,
			Column:  refs.lapsNode.Column,
			Field:   "laps",
			Problem: fmt.Sprintf("vehicle3d: track laps must be >= 1, got %d", tr.Laps),
			Fix:     "set laps to an integer >= 1, or omit it",
		}
	}
	for i := range tr.Checkpoints {
		if rv, ok := refs.rotNodes[i]; ok && tr.Checkpoints[i].Rotation == ([4]float32{}) {
			return nil, &loaderr.Error{
				Line:    rv.Line,
				Column:  rv.Column,
				Field:   loaderr.Path("checkpoints", i, "rotation"),
				Problem: fmt.Sprintf("vehicle3d: checkpoint %d has a zero rotation", i),
				Fix:     "set rotation to a non-zero finite quaternion [x, y, z, w] such as [0, 0, 0, 1], or omit it",
			}
		}
	}
	// `racingLine: []` and omitted `racingLine` both mean no racing line; keep one in-memory form so a parse, encode and parse round trip is lossless.
	if len(tr.RacingLine) == 0 {
		tr.RacingLine = nil
	}
	yamlzero.Normalize(&tr)
	return &tr, nil
}

// validateTrackYAML inspects the YAML AST before yaml.v3 struct decoding so required fields (center, halfExtents, position), integer tags (version, laps), exact array lengths, and explicit null/zero optional fields produce precise *loaderr.Error diagnostics even through YAML anchors and merge keys (<<).
func validateTrackYAML(data []byte) (trackYAMLRefs, error) {
	var refs trackYAMLRefs
	if len(bytes.TrimSpace(data)) == 0 {
		return refs, loaderr.Errorf("", fixVehicleTrack, "vehicle3d: empty document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return refs, loaderr.Errorf("", fixVehicleTrack, "vehicle3d: empty document")
		}
		return refs, fmt.Errorf("vehicle3d: decode: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return refs, loaderr.Errorf("", "keep one YAML document in the file; remove the trailing --- document", "vehicle3d: unexpected trailing YAML document")
		}
		return refs, fmt.Errorf("vehicle3d: decode: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return refs, loaderr.Errorf("", fixVehicleTrack, "vehicle3d: empty document")
	}
	root := resolveYAMLAlias(doc.Content[0], 0)
	if root == nil || root.Kind != yaml.MappingNode || isYAMLNull(root) {
		return refs, &loaderr.Error{
			Line:    nodeLine(root, doc.Content[0]),
			Column:  nodeCol(root, doc.Content[0]),
			Problem: "vehicle3d: track document must be a YAML mapping",
			Fix:     fixVehicleTrack,
		}
	}

	if v, ok := yamlMappingValue(root, "version"); ok {
		if v == nil || v.Kind != yaml.ScalarNode || v.ShortTag() != "!!int" {
			return refs, &loaderr.Error{
				Line:    nodeLine(v, root),
				Column:  nodeCol(v, root),
				Field:   "version",
				Problem: fmt.Sprintf("vehicle3d: track version must be an integer (%d), got %q", TrackVersion, nodeValue(v)),
				Fix:     fmt.Sprintf("set version to %d", TrackVersion),
			}
		}
	}
	if lv, ok := yamlMappingValue(root, "laps"); ok {
		if lv == nil || isYAMLNull(lv) {
			return refs, &loaderr.Error{
				Line:    nodeLine(lv, root),
				Column:  nodeCol(lv, root),
				Field:   "laps",
				Problem: "vehicle3d: track laps must be an integer >= 1, not null",
				Fix:     "set laps to an integer >= 1, or omit it",
			}
		}
		if lv.Kind != yaml.ScalarNode || lv.ShortTag() != "!!int" {
			return refs, &loaderr.Error{
				Line:    lv.Line,
				Column:  lv.Column,
				Field:   "laps",
				Problem: fmt.Sprintf("vehicle3d: track laps must be an integer >= 1, got %q", lv.Value),
				Fix:     "set laps to an integer >= 1, or omit it",
			}
		}
		refs.lapsNode = lv
	}

	if cps, ok := yamlMappingValue(root, "checkpoints"); ok {
		if cps == nil || isYAMLNull(cps) || cps.Kind != yaml.SequenceNode {
			return refs, &loaderr.Error{
				Line:    nodeLine(cps, root),
				Column:  nodeCol(cps, root),
				Field:   "checkpoints",
				Problem: "vehicle3d: checkpoints must be a YAML sequence of checkpoint gate mappings",
				Fix:     "add at least 2 checkpoint gates under checkpoints",
			}
		}
		for idx, item := range cps.Content {
			gPath := loaderr.Path("checkpoints", idx)
			m := resolveYAMLAlias(item, 0)
			if m == nil || m.Kind != yaml.MappingNode || isYAMLNull(m) {
				return refs, &loaderr.Error{
					Line:    nodeLine(m, item),
					Column:  nodeCol(m, item),
					Field:   gPath,
					Problem: fmt.Sprintf("vehicle3d: checkpoint %d must be a YAML mapping", idx),
					Fix:     "write each checkpoint as a mapping with center and halfExtents",
				}
			}
			cv, cOk := yamlMappingValue(m, "center")
			if !cOk || cv == nil || isYAMLNull(cv) {
				return refs, &loaderr.Error{
					Line:    nodeLine(cv, m),
					Column:  nodeCol(cv, m),
					Field:   loaderr.Join(gPath, "center"),
					Problem: fmt.Sprintf("vehicle3d: checkpoint %d is missing required center", idx),
					Fix:     "set center to a 3-element array [x, y, z]",
				}
			}
			if cv.Kind != yaml.SequenceNode || len(cv.Content) != 3 {
				return refs, &loaderr.Error{
					Line:    cv.Line,
					Column:  cv.Column,
					Field:   loaderr.Join(gPath, "center"),
					Problem: fmt.Sprintf("vehicle3d: checkpoint %d: center must be a 3-element array [x, y, z]", idx),
					Fix:     "set center to 3 finite numbers [x, y, z]",
				}
			}

			hv, hOk := yamlMappingValue(m, "halfExtents")
			if !hOk || hv == nil || isYAMLNull(hv) {
				return refs, &loaderr.Error{
					Line:    nodeLine(hv, m),
					Column:  nodeCol(hv, m),
					Field:   loaderr.Join(gPath, "halfExtents"),
					Problem: fmt.Sprintf("vehicle3d: checkpoint %d is missing required halfExtents", idx),
					Fix:     "set halfExtents to a 3-element array [hx, hy, hz] with positive values",
				}
			}
			if hv.Kind != yaml.SequenceNode || len(hv.Content) != 3 {
				return refs, &loaderr.Error{
					Line:    hv.Line,
					Column:  hv.Column,
					Field:   loaderr.Join(gPath, "halfExtents"),
					Problem: fmt.Sprintf("vehicle3d: checkpoint %d: halfExtents must be a 3-element array [hx, hy, hz]", idx),
					Fix:     "set halfExtents to 3 positive finite numbers [hx, hy, hz]",
				}
			}

			if rv, rOk := yamlMappingValue(m, "rotation"); rOk {
				if rv == nil || isYAMLNull(rv) {
					return refs, &loaderr.Error{
						Line:    nodeLine(rv, m),
						Column:  nodeCol(rv, m),
						Field:   loaderr.Join(gPath, "rotation"),
						Problem: fmt.Sprintf("vehicle3d: checkpoint %d: rotation must be a 4-element quaternion [x, y, z, w], not null", idx),
						Fix:     "set rotation to a non-zero finite quaternion [x, y, z, w] such as [0, 0, 0, 1], or omit it",
					}
				}
				if rv.Kind != yaml.SequenceNode || len(rv.Content) != 4 {
					return refs, &loaderr.Error{
						Line:    rv.Line,
						Column:  rv.Column,
						Field:   loaderr.Join(gPath, "rotation"),
						Problem: fmt.Sprintf("vehicle3d: checkpoint %d: rotation must be a 4-element quaternion [x, y, z, w]", idx),
						Fix:     "set rotation to 4 finite numbers [x, y, z, w] such as [0, 0, 0, 1], or omit it",
					}
				}
				if refs.rotNodes == nil {
					refs.rotNodes = make(map[int]*yaml.Node)
				}
				refs.rotNodes[idx] = rv
			}
		}
	}

	if rl, ok := yamlMappingValue(root, "racingLine"); ok {
		if rl == nil || isYAMLNull(rl) || rl.Kind != yaml.SequenceNode {
			return refs, &loaderr.Error{
				Line:    nodeLine(rl, root),
				Column:  nodeCol(rl, root),
				Field:   "racingLine",
				Problem: "vehicle3d: racingLine must be a YAML sequence of waypoint mappings",
				Fix:     "set racingLine to a list of waypoints with position, or omit it",
			}
		}
		for idx, item := range rl.Content {
			wPath := loaderr.Path("racingLine", idx)
			m := resolveYAMLAlias(item, 0)
			if m == nil || m.Kind != yaml.MappingNode || isYAMLNull(m) {
				return refs, &loaderr.Error{
					Line:    nodeLine(m, item),
					Column:  nodeCol(m, item),
					Field:   wPath,
					Problem: fmt.Sprintf("vehicle3d: racingLine[%d] must be a YAML mapping", idx),
					Fix:     "write each racingLine waypoint as a mapping with position",
				}
			}
			pv, pOk := yamlMappingValue(m, "position")
			if !pOk || pv == nil || isYAMLNull(pv) {
				return refs, &loaderr.Error{
					Line:    nodeLine(pv, m),
					Column:  nodeCol(pv, m),
					Field:   loaderr.Join(wPath, "position"),
					Problem: fmt.Sprintf("vehicle3d: racingLine[%d] is missing required position", idx),
					Fix:     "set position to a 3-element array [x, y, z]",
				}
			}
			if pv.Kind != yaml.SequenceNode || len(pv.Content) != 3 {
				return refs, &loaderr.Error{
					Line:    pv.Line,
					Column:  pv.Column,
					Field:   loaderr.Join(wPath, "position"),
					Problem: fmt.Sprintf("vehicle3d: racingLine[%d]: position must be a 3-element array [x, y, z]", idx),
					Fix:     "set position to 3 finite numbers [x, y, z]",
				}
			}
		}
	}

	return refs, nil
}

func isYAMLNull(n *yaml.Node) bool {
	return n == nil || n.ShortTag() == "!!null"
}

func nodeLine(primary, fallback *yaml.Node) int {
	if primary != nil && primary.Line > 0 {
		return primary.Line
	}
	if fallback != nil && fallback.Line > 0 {
		return fallback.Line
	}
	return 1
}

func nodeCol(primary, fallback *yaml.Node) int {
	if primary != nil && primary.Column > 0 {
		return primary.Column
	}
	if fallback != nil && fallback.Column > 0 {
		return fallback.Column
	}
	return 1
}

func nodeValue(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	return n.Value
}

func resolveYAMLAlias(n *yaml.Node, depth int) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		if depth >= maxTrackMergeDepth {
			return nil
		}
		n = n.Alias
		depth++
	}
	return n
}

// yamlMappingValue looks up key in m, resolving YAML merge keys (<<) with direct keys
// taking precedence over merged keys and earlier merge sources taking precedence over later ones.
func yamlMappingValue(m *yaml.Node, key string) (*yaml.Node, bool) {
	return yamlMappingValueDepth(m, key, 0, make(map[*yaml.Node]bool))
}

func yamlMappingValueDepth(m *yaml.Node, key string, depth int, active map[*yaml.Node]bool) (*yaml.Node, bool) {
	m = resolveYAMLAlias(m, depth)
	if m == nil || m.Kind != yaml.MappingNode || depth >= maxTrackMergeDepth || active[m] {
		return nil, false
	}
	active[m] = true
	defer delete(active, m)

	var merges []*yaml.Node
	for i := 0; i+1 < len(m.Content); i += 2 {
		k, v := m.Content[i], m.Content[i+1]
		if k.Kind == yaml.ScalarNode && k.ShortTag() == "!!merge" {
			merges = append(merges, v)
			continue
		}
		if k.Kind == yaml.ScalarNode && k.Value == key {
			return resolveYAMLAlias(v, depth+1), true
		}
	}
	for _, mv := range merges {
		resolved := resolveYAMLAlias(mv, depth+1)
		if resolved == nil {
			continue
		}
		switch resolved.Kind {
		case yaml.MappingNode:
			if v, ok := yamlMappingValueDepth(resolved, key, depth+1, active); ok {
				return v, true
			}
		case yaml.SequenceNode:
			for _, item := range resolved.Content {
				if v, ok := yamlMappingValueDepth(item, key, depth+1, active); ok {
					return v, true
				}
			}
		}
	}
	return nil, false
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
