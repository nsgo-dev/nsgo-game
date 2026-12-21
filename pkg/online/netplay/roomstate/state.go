// Package roomstate is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package roomstate provides deterministic, view-filtered room state deltas: the non-entity state of a room (scores, timers, player names, ready flags, hands of cards) as named fields, each with a visibility, and JSON deltas of the fields changed since a version, filtered for one viewer at encode time.
package roomstate

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
)

// View selects which recipients may see a field.
type View uint8

const (
	// ViewAll fields are sent to every viewer.
	ViewAll View = iota
	// ViewOwner fields are sent only to the viewer whose owner ID equals the field's non-empty Owner.
	ViewOwner
	// ViewTeam fields are sent only to viewers whose team equals the field's non-empty Team.
	ViewTeam
	// ViewServer fields are never sent to any viewer.
	ViewServer
)

// Field is one state value and its visibility contract.
type Field struct {
	Value any
	View  View
	Owner string
	Team  string
}

// visibleTo reports whether a viewer with the given owner ID and team may see f. An empty Owner or Team matches no viewer, so a spectator without an ID or team never sees an owner or team field; a View outside the declared constants is visible to nobody.
func (f Field) visibleTo(owner, team string) bool {
	switch f.View {
	case ViewAll:
		return true
	case ViewOwner:
		return f.Owner != "" && f.Owner == owner
	case ViewTeam:
		return f.Team != "" && f.Team == team
	default:
		return false
	}
}

// sameVisibility reports whether a and b are visible to the same viewers.
func sameVisibility(a, b Field) bool {
	return a.View == b.View && a.Owner == b.Owner && a.Team == b.Team
}

// removal records a visibility a field lost at a version, so viewers that could see it receive a null marker.
type removal struct {
	vis Field
	at  uint64
}

// State stores JSON-compatible fields and the version each last changed at. The zero value is ready to use. A State is not safe for concurrent use.
type State struct {
	fields  map[string]Field
	dirty   map[string]uint64
	removed map[string][]removal
	version uint64
}

// New returns an empty state.
func New() *State { return &State{} }

func (s *State) init() {
	if s.fields == nil {
		s.fields = make(map[string]Field)
	}
	if s.dirty == nil {
		s.dirty = make(map[string]uint64)
	}
	if s.removed == nil {
		s.removed = make(map[string][]removal)
	}
}

// remove records that the viewers of old stop seeing field name at the current version.
func (s *State) remove(name string, old Field) {
	list := s.removed[name]
	for i := range list {
		if sameVisibility(list[i].vis, old) {
			list[i].at = s.version
			return
		}
	}
	s.removed[name] = append(list, removal{vis: Field{View: old.View, Owner: old.Owner, Team: old.Team}, at: s.version})
}

// Set publishes a field value and marks it dirty. Values must be JSON-marshalable; Set keeps value as given, so a slice or map mutated after Set is not marked dirty until Set is called again. Changing a field's view, owner or team sends a removal to the viewers that could see it before and can no longer.
func (s *State) Set(name string, value any, view View, owner, team string) {
	if s == nil || name == "" {
		return
	}
	s.init()
	s.version++
	f := Field{Value: value, View: view, Owner: owner, Team: team}
	if old, ok := s.fields[name]; ok && !sameVisibility(old, f) {
		s.remove(name, old)
	}
	s.fields[name] = f
	s.dirty[name] = s.version
}

// Delete removes a field; the next delta carries a null marker for it to the viewers that could see it. Deleting a field that does not exist does nothing.
func (s *State) Delete(name string) {
	if s == nil {
		return
	}
	old, ok := s.fields[name]
	if !ok {
		return
	}
	s.version++
	s.remove(name, old)
	delete(s.fields, name)
	s.dirty[name] = s.version
}

// Version returns the version of the latest change.
func (s *State) Version() uint64 {
	if s == nil {
		return 0
	}
	return s.version
}

// Delta returns deterministic JSON holding the fields changed after version after that the viewer with the given owner ID and team may see, as {"version":V,"fields":{...}} with keys in sorted order, and the current version V to pass as after next time. A field the viewer could see before and cannot now (deleted, or moved out of its view) appears as null. A field the viewer has never been able to see is omitted, so neither its value nor its existence reaches the viewer. Pass after 0 for a full state.
func (s *State) Delta(after uint64, owner, team string) ([]byte, uint64, error) {
	if s == nil {
		return []byte(`{"version":0,"fields":{}}`), 0, nil
	}
	keys := make([]string, 0, len(s.dirty))
	for k, v := range s.dirty {
		if v > after {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	fields := make(map[string]any, len(keys))
	for _, k := range keys {
		if f, ok := s.fields[k]; ok && f.visibleTo(owner, team) {
			fields[k] = f.Value
			continue
		}
		for _, r := range s.removed[k] {
			if r.at > after && r.vis.visibleTo(owner, team) {
				fields[k] = nil
				break
			}
		}
	}
	// encoding/json writes map keys in sorted order, which makes the bytes deterministic.
	b, err := json.Marshal(struct {
		Version uint64         `json:"version"`
		Fields  map[string]any `json:"fields"`
	}{s.version, fields})
	return b, s.version, err
}

type stateSnapshotField struct {
	Value any    `json:"value"`
	View  View   `json:"view"`
	Owner string `json:"owner,omitempty"`
	Team  string `json:"team,omitempty"`
}

type stateSnapshot struct {
	Version uint64                        `json:"version"`
	Fields  map[string]stateSnapshotField `json:"fields"`
}

// MarshalSnapshot encodes the complete State (including every field's View,
// Owner, and Team visibility contract) as deterministic JSON suitable for
// MigrationCheckpoint.RoomState during host migration.
func (s *State) MarshalSnapshot() ([]byte, error) {
	snap := stateSnapshot{
		Fields: make(map[string]stateSnapshotField),
	}
	if s != nil {
		snap.Version = s.version
		for k, f := range s.fields {
			snap.Fields[k] = stateSnapshotField(f)
		}
	}
	return json.Marshal(snap)
}

// UnmarshalSnapshot replaces s with the complete State encoded by
// MarshalSnapshot, refusing malformed JSON, null, non-object values, unknown
// fields, empty field names, or unknown View values.
func (s *State) UnmarshalSnapshot(data []byte) error {
	if s == nil {
		return ErrMalformedPacket
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return ErrMalformedPacket
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var snap stateSnapshot
	if err := dec.Decode(&snap); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return ErrTrailingBytes
	}
	fields := make(map[string]Field, len(snap.Fields))
	dirty := make(map[string]uint64, len(snap.Fields))
	ver := snap.Version
	if ver == 0 && len(snap.Fields) > 0 {
		ver = 1
	}
	for k, f := range snap.Fields {
		if k == "" || f.View > ViewServer {
			return ErrMalformedPacket
		}
		fields[k] = Field(f)
		dirty[k] = ver
	}
	s.fields = fields
	s.dirty = dirty
	s.removed = make(map[string][]removal)
	s.version = ver
	return nil
}
