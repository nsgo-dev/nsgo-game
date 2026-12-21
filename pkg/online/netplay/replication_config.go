package netplay

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// ReplicationConfigVersion is the version of the world replication configuration YAML format (net/replication.yaml).
const ReplicationConfigVersion = 1

// ReplicationSchemaURL is where the JSON Schema of version 1 world replication configuration files (net/replication.yaml) is published.
const ReplicationSchemaURL = "https://nsgo.games/schemas/replication.v1.json"

// ReplicationSchemaComment is the yaml-language-server header line EncodeReplicationYAML writes at the top of a replication configuration file.
const ReplicationSchemaComment = "# yaml-language-server: $schema=" + ReplicationSchemaURL

// ReplicatedPrefab maps a stable non-zero wire kind number to the name of the prefab spawned on server and clients.
type ReplicatedPrefab struct {
	// Kind is the non-zero wire kind number that identifies this prefab in snapshots.
	Kind uint16 `yaml:"kind" schema:"required,minimum=1"`
	// Prefab is the non-empty prefab name registered on both server and clients.
	Prefab string `yaml:"prefab" schema:"required,minLength=1"`
}

// ReplicatedComponent declares one ECS component type replicated for spawned entities, its sync cadence, optional interpolation, and per-component authority owner.
type ReplicatedComponent struct {
	// Name is the component's registered codec or type name (unique within the file).
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Sync controls when the component is sent: always, on_change (default when empty), spawn, or never.
	Sync LayoutSyncMode `yaml:"sync,omitempty" schema:"enum=always|on_change|spawn|never"`
	// Interpolate controls how clients blend the component between snapshots: none, linear, slerp, angle, step, or hermite.
	Interpolate LayoutInterpolation `yaml:"interpolate,omitempty" schema:"enum=none|linear|slerp|angle|step|hermite"`
	// Every, when non-zero, limits updates of this component to at most once every N ticks.
	Every uint32 `yaml:"every,omitempty" schema:"minimum=0"`
	// Owner controls which side may author this component: server (default when empty) or client.
	Owner LayoutFieldOwner `yaml:"owner,omitempty" schema:"enum=server|client"`
}

// ReplicationDocument is a versioned world replication configuration file (net/replication.yaml) listing spawnable prefab kinds, the optional spawn limit, and synced components.
type ReplicationDocument struct {
	// Version is the schema version; it must be ReplicationConfigVersion (1).
	Version int `yaml:"version" schema:"required"`
	// SpawnLimit caps the maximum number of live replicated entities the server may spawn; 0 means unlimited.
	SpawnLimit int `yaml:"spawnLimit,omitempty" schema:"minimum=0"`
	// Prefabs maps non-zero wire kind numbers to prefab names, sorted by kind when encoded.
	Prefabs []ReplicatedPrefab `yaml:"prefabs" schema:"required"`
	// Components lists the component types synced for replicated entities, sorted by name when encoded.
	Components []ReplicatedComponent `yaml:"components,omitempty"`
}

const fixReplication = "write the replication config as version: 1 YAML with prefabs (kind and prefab name) and optional spawnLimit and components"

// Validate checks that d uses ReplicationConfigVersion, has a non-negative SpawnLimit, has unique non-zero prefab kinds with valid names, and has uniquely named components with valid sync, interpolation, and owner rules. Errors are *loaderr.Error values naming the field at fault.
func (d *ReplicationDocument) Validate() error {
	if d == nil {
		return loaderr.Errorf("", fixReplication, "netplay: nil replication document")
	}
	if d.Version != ReplicationConfigVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", ReplicationConfigVersion), "netplay: replication config version must be %d", ReplicationConfigVersion)
	}
	if d.SpawnLimit < 0 {
		return loaderr.Errorf("spawnLimit", "set spawnLimit to 0 (unlimited) or a positive integer", "netplay: spawnLimit must be non-negative")
	}
	if d.Prefabs == nil {
		return loaderr.Errorf("prefabs", "declare prefabs as a YAML list (use [] if none)", "netplay: replication config requires a prefabs list")
	}

	kinds := make(map[uint16]struct{}, len(d.Prefabs))
	for i, p := range d.Prefabs {
		at := loaderr.Path("prefabs", i)
		if p.Kind == 0 {
			return loaderr.Errorf(loaderr.Join(at, "kind"), "give each prefab a non-zero kind number (1..65535)", "netplay: prefab kind must be non-zero")
		}
		if _, dup := kinds[p.Kind]; dup {
			return loaderr.Errorf(loaderr.Join(at, "kind"), "give each prefab entry a unique kind number", "netplay: duplicate prefab kind %d", p.Kind)
		}
		kinds[p.Kind] = struct{}{}
		if p.Prefab == "" || strings.TrimSpace(p.Prefab) != p.Prefab {
			return loaderr.Errorf(loaderr.Join(at, "prefab"), "set prefab to a non-empty name without surrounding whitespace", "netplay: prefab kind %d has invalid name %q", p.Kind, p.Prefab)
		}
	}

	comps := make(map[string]struct{}, len(d.Components))
	for i, c := range d.Components {
		at := loaderr.Path("components", i)
		if c.Name == "" || strings.TrimSpace(c.Name) != c.Name {
			return loaderr.Errorf(loaderr.Join(at, "name"), "set name to a non-empty component name without surrounding whitespace", "netplay: invalid component name %q", c.Name)
		}
		if _, dup := comps[c.Name]; dup {
			return loaderr.Errorf(loaderr.Join(at, "name"), "list each synced component name at most once", "netplay: duplicate synced component %q", c.Name)
		}
		comps[c.Name] = struct{}{}
		switch c.Sync {
		case "", SyncAlways, SyncOnChange, SyncSpawn, SyncNever:
		default:
			return loaderr.Errorf(loaderr.Join(at, "sync"), "set sync to always, on_change, spawn or never", "netplay: component %q has unknown sync mode %q", c.Name, c.Sync)
		}
		switch c.Interpolate {
		case "", InterpolateNone, InterpolateLinear, InterpolateSlerp, InterpolateAngle, InterpolateStep, InterpolateHermite:
		default:
			return loaderr.Errorf(loaderr.Join(at, "interpolate"), "set interpolate to none, linear, slerp, angle, step or hermite", "netplay: component %q has unknown interpolation %q", c.Name, c.Interpolate)
		}
		switch c.Owner {
		case "", OwnerServer, OwnerClient:
		default:
			return loaderr.Errorf(loaderr.Join(at, "owner"), "set owner to server or client", "netplay: component %q has unknown owner %q", c.Name, c.Owner)
		}
	}
	return nil
}

// ParseReplicationYAML reads a ReplicationDocument from YAML, refusing unknown fields and trailing documents, and validates it. Its errors are *loaderr.Error values carrying line and field location.
func ParseReplicationYAML(data []byte) (*ReplicationDocument, error) {
	doc, err := parseReplicationYAML(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixReplication)
	}
	return doc, nil
}

func parseReplicationYAML(data []byte) (*ReplicationDocument, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc ReplicationDocument
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, loaderr.Errorf("", fixReplication, "netplay: empty replication document")
		}
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err != nil {
			return nil, err
		}
		return nil, &loaderr.Error{
			Line:    extra.Line,
			Column:  extra.Column,
			Problem: "netplay: unexpected second YAML document",
			Fix:     "keep one YAML document in the replication config file",
		}
	}
	if err := doc.Validate(); err != nil {
		return nil, err
	}
	return &doc, nil
}

// EncodeReplicationYAML validates doc and writes deterministic two-space YAML with the schema comment header, prefabs sorted by ascending kind, and components sorted by ascending name.
func EncodeReplicationYAML(doc *ReplicationDocument) ([]byte, error) {
	if err := doc.Validate(); err != nil {
		return nil, err
	}
	norm := ReplicationDocument{
		Version:    doc.Version,
		SpawnLimit: doc.SpawnLimit,
		Prefabs:    slices.Clone(doc.Prefabs),
		Components: slices.Clone(doc.Components),
	}
	if norm.Prefabs == nil {
		norm.Prefabs = []ReplicatedPrefab{}
	}
	slices.SortFunc(norm.Prefabs, func(a, b ReplicatedPrefab) int {
		return cmp.Compare(a.Kind, b.Kind)
	})
	slices.SortFunc(norm.Components, func(a, b ReplicatedComponent) int {
		return cmp.Compare(a.Name, b.Name)
	})

	var b bytes.Buffer
	b.WriteString(ReplicationSchemaComment)
	b.WriteByte('\n')
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(&norm); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// ReplicatorConfig converts d into a ReplicatorConfig carrying its kind-to-prefab-name map and SpawnLimit.
func (d *ReplicationDocument) ReplicatorConfig() ReplicatorConfig {
	if d == nil {
		return ReplicatorConfig{}
	}
	prefabs := make(map[uint16]string, len(d.Prefabs))
	for _, p := range d.Prefabs {
		prefabs[p.Kind] = p.Prefab
	}
	return ReplicatorConfig{
		Prefabs:    prefabs,
		SpawnLimit: d.SpawnLimit,
	}
}

// Component returns the synced component rule for name and whether d declares one.
func (d *ReplicationDocument) Component(name string) (ReplicatedComponent, bool) {
	if d == nil {
		return ReplicatedComponent{}, false
	}
	for _, c := range d.Components {
		if c.Name == name {
			return c, true
		}
	}
	return ReplicatedComponent{}, false
}

// PrefabTableHash returns a deterministic 64-bit fingerprint of d's sorted kind-to-prefab-name table, matching PrefabTableHash(d.ReplicatorConfig().Prefabs).
func (d *ReplicationDocument) PrefabTableHash() uint64 {
	if d == nil {
		return PrefabTableHash(nil)
	}
	return PrefabTableHash(d.ReplicatorConfig().Prefabs)
}

// PrefabTableHash computes a deterministic 64-bit SHA-256-derived fingerprint of a kind-to-prefab-name table. Server and client compare this hash to report prefab table drift instead of spawning the wrong prefab.
func PrefabTableHash(prefabs map[uint16]string) uint64 {
	h := sha256.New()
	_, _ = h.Write([]byte("nsgo-netplay-prefabs-v1\n"))
	kinds := make([]uint16, 0, len(prefabs))
	for k := range prefabs {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	var buf [6]byte
	for _, k := range kinds {
		name := prefabs[k]
		binary.LittleEndian.PutUint16(buf[0:2], k)
		binary.LittleEndian.PutUint32(buf[2:6], uint32(len(name)))
		_, _ = h.Write(buf[:])
		_, _ = h.Write([]byte(name))
		_, _ = h.Write([]byte{'\n'})
	}
	sum := h.Sum(nil)
	return binary.LittleEndian.Uint64(sum[:8])
}
