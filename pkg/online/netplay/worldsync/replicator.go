package worldsync

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
)

// SyncMode controls when a synced component is transmitted by WorldReplicator.
type SyncMode = netplay.LayoutSyncMode

const (
	// Always replicates the component on every Sync tick (or every N ticks when WithEvery is set).
	Always SyncMode = netplay.SyncAlways
	// OnChange replicates the component only when its encoded bytes differ from the last replicated state.
	OnChange SyncMode = netplay.SyncOnChange
	// OnSpawn replicates the component once at spawn time (and in full snapshots for late joiners).
	OnSpawn SyncMode = netplay.SyncSpawn
	// Never excludes the component from replication so it remains purely local.
	Never SyncMode = netplay.SyncNever
)

// InterpolationMode controls how WorldMirror blends a synced component between snapshots.
type InterpolationMode = netplay.LayoutInterpolation

const (
	InterpolateNone    InterpolationMode = netplay.InterpolateNone
	InterpolateLinear  InterpolationMode = netplay.InterpolateLinear
	InterpolateSlerp   InterpolationMode = netplay.InterpolateSlerp
	InterpolateAngle   InterpolationMode = netplay.InterpolateAngle
	InterpolateStep    InterpolationMode = netplay.InterpolateStep
	InterpolateHermite InterpolationMode = netplay.InterpolateHermite
)

// FieldOwner controls which side may author a synced component.
type FieldOwner = netplay.LayoutFieldOwner

const (
	// OwnerServer means only the authoritative server may author this component (the default).
	OwnerServer FieldOwner = netplay.OwnerServer
	// OwnerClient means the entity's owning client may publish updates for this component,
	// subject to server validation via ReplicatorConfig.OnOwnerComponent.
	OwnerClient FieldOwner = netplay.OwnerClient
)

var (
	// ErrInvalidConfig reports an invalid ReplicatorConfig, WorldReplicator, or WorldMirror setup.
	ErrInvalidConfig = errors.New("worldsync: invalid replicator config")
	// ErrUnknownKind reports spawning or receiving an entity kind that is not registered in Prefabs.
	ErrUnknownKind = errors.New("worldsync: unknown prefab kind")
	// ErrSpawnLimitReached reports a server Spawn that would exceed ReplicatorConfig.SpawnLimit.
	ErrSpawnLimitReached = errors.New("worldsync: spawn limit reached")
	// ErrPrefabTableMismatch reports a client snapshot whose prefab table fingerprint differs from the client's registered Prefabs.
	ErrPrefabTableMismatch = errors.New("worldsync: prefab table mismatch")
	// ErrCodecNotFound reports syncing a component that has neither a LayoutCodec nor an entities.RegisterCodec registration on the world.
	ErrCodecNotFound = errors.New("worldsync: component codec not found")
	// ErrDuplicateComponent reports registering the same component name or Go type twice on one replicator or mirror.
	ErrDuplicateComponent = errors.New("worldsync: duplicate synced component")
	// ErrNotOwner reports publishing a client-owned component for an entity this client does not own.
	ErrNotOwner = errors.New("worldsync: client does not own entity")
)

// ReplicatorConfig configures both WorldReplicator (server) and WorldMirror (client).
// Both ends must register identical kind -> prefab-name tables; mismatches are reported
// via ErrPrefabTableMismatch rather than spawning the wrong prefab.
type ReplicatorConfig struct {
	// Prefabs maps each non-zero wire kind to the prefab spawned on server and clients.
	Prefabs map[uint16]*entities.Prefab
	// SpawnLimit caps the maximum number of live replicated entities the server may spawn;
	// 0 means unlimited, and negative values are refused.
	SpawnLimit int
	// Layouts optionally provides #1442 netplay.LayoutDocument metadata for quantized binary
	// layout codecs and default per-component sync, interpolation, cadence, and owner rules.
	Layouts *netplay.LayoutDocument
	// Document optionally provides a parsed net/replication.yaml document. When set, its
	// kind-to-prefab table is cross-checked against Prefabs, its SpawnLimit applies when
	// SpawnLimit is 0, and its component rules act as defaults for Sync and SyncFromDocument.
	Document *netplay.ReplicationDocument
	// OnSpawnData, when set on a WorldMirror, is invoked with the server's custom spawnData
	// immediately after spawning the prefab and applying initial synced components. Returning
	// an error destroys the newly spawned entity and reports the error from Poll.
	OnSpawnData func(kind uint16, entity entities.Entity, id netplay.EntityID, data []byte) error
	// OnOwnerComponent, when set on a WorldReplicator, validates a client-authored update to
	// an OwnerClient component after it is decoded onto entity in the server world. Returning
	// false restores the previous value and sends an authoritative correction to the owner;
	// mutating the component on entity and returning true clamps it and sends the clamped value.
	OnOwnerComponent func(peer netplay.PeerID, id netplay.EntityID, entity entities.Entity, component string) bool
	// TransformExtractor, when set on a WorldReplicator, extracts each entity's 2D/3D
	// world position from the ECS world during Spawn, Sync, and validated owner updates.
	// Extracted X and Y populate netplay.EntityState.X/Y so 2D netplay.GridInterest filters
	// worldsync entities automatically, and the full (x, y, z) tuple is cached for O(1)
	// zero-allocation lookup via WorldReplicator.Position3D (for netplay.GridInterest3D)
	// and WorldReplicator.EntityPosition.
	TransformExtractor func(w *entities.World, e entities.Entity) (x, y, z float32, ok bool)
	// WireVersion selects the worldsync Props wire framing version: 0 or WireFormatV1 (1)
	// writes UTF-8 component names; WireFormatV2 (2) writes compact uvarint component
	// ordinals verified by a combined prefab-and-component schema hash. Both WorldReplicator
	// and WorldMirror decode v1 and v2 frames seamlessly.
	WireVersion uint8
}

// PrefabsFromDocument builds a ReplicatorConfig from a parsed net/replication.yaml document
// and a map of prefab names to *entities.Prefab templates. It returns ErrInvalidConfig if
// doc is invalid or if any prefab named in doc is missing from byName.
func PrefabsFromDocument(doc *netplay.ReplicationDocument, byName map[string]*entities.Prefab) (ReplicatorConfig, error) {
	if doc == nil {
		return ReplicatorConfig{}, fmt.Errorf("%w: nil replication document", ErrInvalidConfig)
	}
	if err := doc.Validate(); err != nil {
		return ReplicatorConfig{}, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	prefabs := make(map[uint16]*entities.Prefab, len(doc.Prefabs))
	for _, entry := range doc.Prefabs {
		p := byName[entry.Prefab]
		if p == nil {
			return ReplicatorConfig{}, fmt.Errorf("%w: prefab %q (kind %d) not provided", ErrInvalidConfig, entry.Prefab, entry.Kind)
		}
		if p.Name() != entry.Prefab {
			return ReplicatorConfig{}, fmt.Errorf("%w: prefab for kind %d has name %q, want %q", ErrInvalidConfig, entry.Kind, p.Name(), entry.Prefab)
		}
		prefabs[entry.Kind] = p
	}
	return ReplicatorConfig{
		Prefabs:    prefabs,
		SpawnLimit: doc.SpawnLimit,
		Document:   doc,
	}, nil
}

type validatedConfig struct {
	prefabs     map[uint16]*entities.Prefab
	prefabNames map[uint16]string
	tableHash   uint64
	spawnLimit  int
	layouts     *netplay.LayoutDocument
	doc         *netplay.ReplicationDocument
	wireVersion uint8
}

func validateConfig(cfg ReplicatorConfig) (validatedConfig, error) {
	if cfg.SpawnLimit < 0 {
		return validatedConfig{}, fmt.Errorf("%w: spawn limit must be non-negative", ErrInvalidConfig)
	}
	wireVer := cfg.WireVersion
	if wireVer == 0 {
		wireVer = WireFormatV1
	}
	if wireVer != WireFormatV1 && wireVer != WireFormatV2 {
		return validatedConfig{}, fmt.Errorf("%w: unsupported wire version %d", ErrInvalidConfig, cfg.WireVersion)
	}
	if cfg.Layouts != nil {
		if err := cfg.Layouts.Validate(); err != nil {
			return validatedConfig{}, fmt.Errorf("%w: invalid layouts: %w", ErrInvalidConfig, err)
		}
	}
	if cfg.Document != nil {
		if err := cfg.Document.Validate(); err != nil {
			return validatedConfig{}, fmt.Errorf("%w: invalid replication document: %w", ErrInvalidConfig, err)
		}
	}

	prefabs := make(map[uint16]*entities.Prefab, len(cfg.Prefabs))
	names := make(map[uint16]string, len(cfg.Prefabs))
	for kind, p := range cfg.Prefabs {
		if kind == 0 {
			return validatedConfig{}, fmt.Errorf("%w: prefab kind 0 is reserved", ErrInvalidConfig)
		}
		if p == nil {
			return validatedConfig{}, fmt.Errorf("%w: prefab kind %d is nil", ErrInvalidConfig, kind)
		}
		if p.Name() == "" {
			return validatedConfig{}, fmt.Errorf("%w: prefab kind %d has empty name", ErrInvalidConfig, kind)
		}
		prefabs[kind] = p
		names[kind] = p.Name()
	}

	spawnLimit := cfg.SpawnLimit
	if cfg.Document != nil {
		docNames := cfg.Document.ReplicatorConfig().Prefabs
		if len(docNames) != len(names) {
			return validatedConfig{}, fmt.Errorf("%w: Prefabs has %d entries, replication document declares %d", ErrInvalidConfig, len(names), len(docNames))
		}
		for k, want := range docNames {
			if got, ok := names[k]; !ok || got != want {
				return validatedConfig{}, fmt.Errorf("%w: kind %d maps to %q, replication document declares %q", ErrInvalidConfig, k, got, want)
			}
		}
		if spawnLimit == 0 {
			spawnLimit = cfg.Document.SpawnLimit
		}
	}

	return validatedConfig{
		prefabs:     prefabs,
		prefabNames: names,
		tableHash:   netplay.PrefabTableHash(names),
		spawnLimit:  spawnLimit,
		layouts:     cfg.Layouts,
		doc:         cfg.Document,
		wireVersion: wireVer,
	}, nil
}

// SyncTarget is implemented by both *WorldReplicator and *WorldMirror so a game can
// share one component registration helper between server and client.
type SyncTarget interface {
	registerSpec(spec *syncedComponent) error
	hasComponent(name string) bool
	ecsWorld() *entities.World
	replicationDoc() *netplay.ReplicationDocument
	layoutDoc() *netplay.LayoutDocument
}

const interpSlotCount = maxInterpSnapshots + 1

type interpTrack interface {
	has(slot uint8) bool
	clearSlot(slot uint8)
	clearAll()
	copyAndApply(dstSlot, srcSlot uint8, w *entities.World, e entities.Entity)
	decodeAndApply(slot uint8, recordSample bool, data []byte, w *entities.World, e entities.Entity) error
	apply(w *entities.World, e entities.Entity, slot uint8)
	blendApply(w *entities.World, e entities.Entity, slot0, slot1 uint8, alpha float32)
	hermiteApply(w *entities.World, e entities.Entity, samples []interpSampleMeta, idx int, dtSec float64, alpha float32)
	extrapolateApply(w *entities.World, e entities.Entity, samples []interpSampleMeta, extrapTicks, dtSec, damping float64)
	beginConvergence()
	applyConvergence(w *entities.World, e entities.Entity, weight float32)
	resetConvergence()
}

type typedInterpTrack[T any] struct {
	values      [interpSlotCount]T
	present     [interpSlotCount]bool
	rvValues    [interpSlotCount]reflect.Value
	rvLast      reflect.Value
	rvReady     bool
	store       *entities.Store[T] // non-nil for non-Transform2D components to skip per-entity type-map lookup
	decode      func(data []byte) (T, error)
	decodeInto  func(data []byte, dst *T) error
	decodeECS   func(w *entities.World, e entities.Entity, data []byte) error
	lerp        func(a, b T, alpha float32) T
	lerpPtr     func(dst, a, b *T, alpha float32)
	lerpRV      func(dst, a, b reflect.Value, alpha float32)
	hermite     func(a, b T, dtSec float64, alpha float32) T
	catmullPtr  func(dst *T, hasPrev bool, prev *T, dtPrev float64, a, b *T, dtMid float64, hasNext bool, next *T, dtNext float64, alpha float32)
	extrapolate func(latest T, dtSec float64) T
	autoExtrap  func(dst, prev, latest *T, dtTicks, effTicks float64)

	scratch       T
	lastInterp    T
	hasLastInterp bool
	lastExtrap    T
	hasExtrap     bool
	convStart     T
	hasConvStart  bool
}

func (tr *typedInterpTrack[T]) ensureRV() {
	if tr.rvReady {
		return
	}
	for i := range tr.values {
		tr.rvValues[i] = reflect.ValueOf(&tr.values[i]).Elem()
	}
	tr.rvLast = reflect.ValueOf(&tr.lastInterp).Elem()
	tr.rvReady = true
}

func (tr *typedInterpTrack[T]) setValue(w *entities.World, e entities.Entity, v T) {
	if tr.store != nil {
		tr.store.Set(e, v)
		return
	}
	entities.Set[T](w, e, v)
}

func (tr *typedInterpTrack[T]) has(slot uint8) bool {
	return tr.present[slot]
}

func (tr *typedInterpTrack[T]) clearSlot(slot uint8) {
	tr.present[slot] = false
}

func (tr *typedInterpTrack[T]) clearAll() {
	tr.present = [interpSlotCount]bool{}
	tr.hasLastInterp = false
	tr.hasExtrap = false
	tr.hasConvStart = false
}

func (tr *typedInterpTrack[T]) copyAndApply(dstSlot, srcSlot uint8, w *entities.World, e entities.Entity) {
	v := tr.values[srcSlot]
	tr.values[dstSlot] = v
	tr.present[dstSlot] = true
	tr.setValue(w, e, v)
}

func (tr *typedInterpTrack[T]) decodeAndApply(slot uint8, recordSample bool, data []byte, w *entities.World, e entities.Entity) error {
	if tr.decodeInto != nil {
		if recordSample {
			var zero T
			tr.values[slot] = zero
			if err := tr.decodeInto(data, &tr.values[slot]); err != nil {
				return err
			}
			tr.present[slot] = true
			tr.setValue(w, e, tr.values[slot])
			return nil
		}
		var zero T
		tr.scratch = zero
		if err := tr.decodeInto(data, &tr.scratch); err != nil {
			return err
		}
		tr.setValue(w, e, tr.scratch)
		return nil
	}
	if tr.decode != nil {
		v, err := tr.decode(data)
		if err != nil {
			return err
		}
		tr.setValue(w, e, v)
		if recordSample {
			tr.values[slot] = v
			tr.present[slot] = true
		}
		return nil
	}
	if err := tr.decodeECS(w, e, data); err != nil {
		return err
	}
	if recordSample {
		if v, ok := entities.Get[T](w, e); ok {
			tr.values[slot] = *v
			tr.present[slot] = true
		}
	}
	return nil
}

func (tr *typedInterpTrack[T]) apply(w *entities.World, e entities.Entity, slot uint8) {
	if tr.present[slot] {
		v := tr.values[slot]
		tr.lastInterp = v
		tr.hasLastInterp = true
		tr.setValue(w, e, v)
	}
}

func (tr *typedInterpTrack[T]) blendApply(w *entities.World, e entities.Entity, slot0, slot1 uint8, alpha float32) {
	if !tr.present[slot1] {
		return
	}
	if !tr.present[slot0] {
		tr.lastInterp = tr.values[slot1]
	} else if tr.lerpRV != nil {
		if !tr.rvReady {
			tr.ensureRV()
		}
		if !(alpha >= 0.5) {
			tr.lastInterp = tr.values[slot0]
		} else {
			tr.lastInterp = tr.values[slot1]
		}
		tr.lerpRV(tr.rvLast, tr.rvValues[slot0], tr.rvValues[slot1], alpha)
	} else if tr.lerpPtr != nil {
		tr.lerpPtr(&tr.lastInterp, &tr.values[slot0], &tr.values[slot1], alpha)
	} else {
		tr.lastInterp = tr.lerp(tr.values[slot0], tr.values[slot1], alpha)
	}
	tr.hasLastInterp = true
	tr.setValue(w, e, tr.lastInterp)
}

func (tr *typedInterpTrack[T]) hermiteApply(w *entities.World, e entities.Entity, samples []interpSampleMeta, idx int, dtSec float64, alpha float32) {
	s0 := samples[idx]
	s1 := samples[idx+1]
	if !tr.present[s1.slot] {
		return
	}
	if !tr.present[s0.slot] {
		v := tr.values[s1.slot]
		tr.lastInterp = v
		tr.hasLastInterp = true
		tr.setValue(w, e, v)
		return
	}
	switch {
	case tr.hermite != nil:
		tr.lastInterp = tr.hermite(tr.values[s0.slot], tr.values[s1.slot], dtSec, alpha)
	case tr.catmullPtr != nil:
		var prev, next *T
		var hasPrev, hasNext bool
		var dtPrev, dtNext float64
		if idx > 0 && tr.present[samples[idx-1].slot] && samples[idx].ext > samples[idx-1].ext {
			hasPrev = true
			prev = &tr.values[samples[idx-1].slot]
			dtPrev = float64(samples[idx].ext - samples[idx-1].ext)
		}
		if idx+2 < len(samples) && tr.present[samples[idx+2].slot] && samples[idx+2].ext > samples[idx+1].ext {
			hasNext = true
			next = &tr.values[samples[idx+2].slot]
			dtNext = float64(samples[idx+2].ext - samples[idx+1].ext)
		}
		dtMid := float64(s1.ext - s0.ext)
		tr.catmullPtr(&tr.lastInterp, hasPrev, prev, dtPrev, &tr.values[s0.slot], &tr.values[s1.slot], dtMid, hasNext, next, dtNext, alpha)
	case tr.lerpPtr != nil:
		tr.lerpPtr(&tr.lastInterp, &tr.values[s0.slot], &tr.values[s1.slot], alpha)
	default:
		tr.lastInterp = tr.lerp(tr.values[s0.slot], tr.values[s1.slot], alpha)
	}
	tr.hasLastInterp = true
	tr.setValue(w, e, tr.lastInterp)
}

func (tr *typedInterpTrack[T]) extrapolateApply(w *entities.World, e entities.Entity, samples []interpSampleMeta, extrapTicks, dtSec, damping float64) {
	n := len(samples)
	if n == 0 {
		return
	}
	last := samples[n-1]
	if !tr.present[last.slot] {
		return
	}
	switch {
	case tr.extrapolate != nil:
		effDT := dtSec
		if damping > 0 && dtSec > 0 {
			expm1 := math.Expm1(-damping * dtSec)
			if isFiniteFloat64(expm1) {
				effDT = -expm1 / damping
			}
		}
		tr.lastExtrap = tr.extrapolate(tr.values[last.slot], effDT)
	case tr.autoExtrap != nil && n >= 2:
		prevSample := samples[n-2]
		if tr.present[prevSample.slot] && last.ext > prevSample.ext {
			dtTicks := float64(last.ext - prevSample.ext)
			effTicks := extrapTicks
			if damping > 0 && dtSec > 0 {
				expm1 := math.Expm1(-damping * dtSec)
				if isFiniteFloat64(expm1) {
					effTicks = extrapTicks * (-expm1 / (damping * dtSec))
				}
			}
			tr.autoExtrap(&tr.lastExtrap, &tr.values[prevSample.slot], &tr.values[last.slot], dtTicks, effTicks)
		} else {
			tr.lastExtrap = tr.values[last.slot]
		}
	default:
		tr.lastExtrap = tr.values[last.slot]
	}
	tr.hasExtrap = true
	tr.hasConvStart = false
	tr.setValue(w, e, tr.lastExtrap)
}

func (tr *typedInterpTrack[T]) beginConvergence() {
	if tr.hasExtrap {
		tr.convStart = tr.lastExtrap
		tr.hasConvStart = true
		tr.hasExtrap = false
	}
}

func (tr *typedInterpTrack[T]) applyConvergence(w *entities.World, e entities.Entity, weight float32) {
	if !tr.hasConvStart || !tr.hasLastInterp {
		return
	}
	if tr.lerpPtr != nil {
		tr.lerpPtr(&tr.lastExtrap, &tr.lastInterp, &tr.convStart, weight)
	} else {
		tr.lastExtrap = tr.lerp(tr.lastInterp, tr.convStart, weight)
	}
	tr.hasExtrap = true
	tr.setValue(w, e, tr.lastExtrap)
}

func (tr *typedInterpTrack[T]) resetConvergence() {
	tr.hasExtrap = false
	tr.hasConvStart = false
}

type syncedComponent struct {
	name            string
	ordinal         int
	interpIdx       int
	goType          reflect.Type
	mode            SyncMode
	interpolateMode InterpolationMode
	every           uint32
	owner           FieldOwner
	binary          bool

	has             func(w *entities.World, e entities.Entity) bool
	encodeAppend    func(dst []byte, w *entities.World, e entities.Entity) ([]byte, bool, error)
	decode          func(w *entities.World, e entities.Entity, data []byte) error
	remove          func(w *entities.World, e entities.Entity)
	capture         func(w *entities.World, e entities.Entity) (any, bool)
	restore         func(w *entities.World, e entities.Entity, val any, had bool)
	sameAsCached    func(w *entities.World, e entities.Entity, cc *compCache) (present bool, unchanged bool)
	updateCachedVal func(w *entities.World, e entities.Entity, cc *compCache)
	newInterpTrack  func() interpTrack
}

type syncOptions[T any] struct {
	name            string
	codec           LayoutCodec[T]
	hasCodec        bool
	owner           FieldOwner
	hasOwner        bool
	every           uint32
	hasEvery        bool
	interpolateMode InterpolationMode
	hasInterpolate  bool
	lerp            func(a, b T, alpha float32) T
	hermite         func(a, b T, dtSec float64, alpha float32) T
	hasHermite      bool
	extrapolate     func(latest T, dtSec float64) T
	hasExtrapolate  bool
}

// SyncOption configures a single synced component registered with Sync[T].
type SyncOption[T any] func(*syncOptions[T])

// WithName overrides the wire component name (defaults to entities.CodecName[T] or the Go type name).
func WithName[T any](name string) SyncOption[T] {
	return func(o *syncOptions[T]) {
		o.name = name
	}
}

// WithCodec registers an explicit binary LayoutCodec[T] (such as a #1442 layout or wire codec)
// that takes precedence over entities.RegisterCodec[T].
func WithCodec[T any](codec LayoutCodec[T]) SyncOption[T] {
	return func(o *syncOptions[T]) {
		o.codec = codec
		o.hasCodec = true
	}
}

// WithOwner sets the per-component authority owner (OwnerServer by default, or OwnerClient).
func WithOwner[T any](owner FieldOwner) SyncOption[T] {
	return func(o *syncOptions[T]) {
		o.owner = owner
		o.hasOwner = true
	}
}

// WithEvery limits replication of this component to at most once every ticks Sync ticks.
func WithEvery[T any](ticks uint32) SyncOption[T] {
	return func(o *syncOptions[T]) {
		o.every = ticks
		o.hasEvery = true
	}
}

// Interpolate enables client-side interpolation for this component using InterpolateLinear
// (or an explicit InterpolationMode via WithInterpolation).
func Interpolate[T any]() SyncOption[T] {
	return func(o *syncOptions[T]) {
		o.interpolateMode = InterpolateLinear
		o.hasInterpolate = true
	}
}

// WithInterpolation sets the client-side interpolation mode (InterpolateLinear,
// InterpolateHermite, InterpolateAngle, InterpolateSlerp, InterpolateStep, or
// InterpolateNone).
func WithInterpolation[T any](mode InterpolationMode) SyncOption[T] {
	return func(o *syncOptions[T]) {
		o.interpolateMode = mode
		o.hasInterpolate = true
	}
}

// WithLerp enables client-side interpolation with a custom blend function (for example quaternion slerp or custom shortest-arc blending). Hermite rendering keeps using fn unless WithHermite is also given, and extrapolation holds the latest snapshot unless WithExtrapolate is also given.
func WithLerp[T any](fn func(a, b T, alpha float32) T) SyncOption[T] {
	return func(o *syncOptions[T]) {
		o.lerp = fn
		o.interpolateMode = InterpolateLinear
		o.hasInterpolate = true
	}
}

// WithHermite enables velocity-aware cubic Hermite interpolation with a custom
// evaluator taking bracketing samples a, b, elapsed interval dtSec in seconds,
// and normalized alpha in [0, 1].
func WithHermite[T any](fn func(a, b T, dtSec float64, alpha float32) T) SyncOption[T] {
	return func(o *syncOptions[T]) {
		o.hermite = fn
		o.hasHermite = true
		o.interpolateMode = InterpolateHermite
		o.hasInterpolate = true
	}
}

// WithExtrapolate sets a custom dead-reckoning function used when InterpolationConfig.MaxExtrapolationTicks > 0 and renderTick advances beyond the latest buffered snapshot. If no interpolation option was specified, WithExtrapolate enables default InterpolateLinear tracking so snapshot samples are recorded for extrapolation. If omitted, float scalars and 2D/3D/N-D float structs without a WithLerp blend extrapolate automatically from their recent snapshot velocity when interpolation is enabled.
func WithExtrapolate[T any](fn func(latest T, dtSec float64) T) SyncOption[T] {
	return func(o *syncOptions[T]) {
		o.extrapolate = fn
		o.hasExtrapolate = true
		if !o.hasInterpolate {
			o.interpolateMode = InterpolateLinear
			o.hasInterpolate = true
		}
	}
}

// Sync registers component type T for replication on target (a *WorldReplicator or *WorldMirror).
//
// Codec selection order:
//  1. Explicit binary LayoutCodec[T] supplied with WithCodec.
//  2. Deterministic binary layout codec derived from ReplicatorConfig.Layouts when a matching LayoutField exists.
//  3. Registered entities component codec from entities.RegisterCodec[T] on target's world.
//
// If none exists, Sync returns ErrCodecNotFound. Components not registered with Sync stay local.
func Sync[T any](target SyncTarget, mode SyncMode, opts ...SyncOption[T]) error {
	if target == nil || target.ecsWorld() == nil {
		return fmt.Errorf("%w: nil sync target", ErrInvalidConfig)
	}
	var cfg syncOptions[T]
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	w := target.ecsWorld()
	t := reflect.TypeFor[T]()
	codecName, hasECSCodec := entities.CodecName[T](w)

	name := cfg.name
	if name == "" {
		if hasECSCodec {
			name = codecName
		} else {
			name = t.Name()
		}
	}
	if name == "" {
		return fmt.Errorf("%w: component type %s requires WithName or entities.RegisterCodec", ErrInvalidConfig, t)
	}
	if strings.TrimSpace(name) != name {
		return fmt.Errorf("%w: component name %q must not have surrounding whitespace", ErrInvalidConfig, name)
	}

	// Merge defaults from ReplicationDocument (net/replication.yaml) if declared.
	if doc := target.replicationDoc(); doc != nil {
		if entry, ok := doc.Component(name); ok {
			if mode == "" && entry.Sync != "" {
				mode = entry.Sync
			}
			if !cfg.hasInterpolate && entry.Interpolate != "" {
				cfg.interpolateMode = entry.Interpolate
				cfg.hasInterpolate = true
			}
			if !cfg.hasEvery && entry.Every != 0 {
				cfg.every = entry.Every
				cfg.hasEvery = true
			}
			if !cfg.hasOwner && entry.Owner != "" {
				cfg.owner = entry.Owner
				cfg.hasOwner = true
			}
		}
	}

	// Merge defaults and optional quantized binary layout codec from LayoutDocument (#1442).
	var layoutField *netplay.LayoutField
	if layouts := target.layoutDoc(); layouts != nil {
		if f, ok := findLayoutField(layouts, name); ok {
			layoutField = &f
			if mode == "" && f.Sync != "" {
				mode = f.Sync
			}
			if !cfg.hasInterpolate && f.Interpolate != "" {
				cfg.interpolateMode = f.Interpolate
				cfg.hasInterpolate = true
			}
			if !cfg.hasEvery && f.Every != 0 {
				cfg.every = f.Every
				cfg.hasEvery = true
			}
			if !cfg.hasOwner && f.Owner != "" {
				cfg.owner = f.Owner
				cfg.hasOwner = true
			}
		}
	}

	if mode == "" {
		mode = OnChange
	}
	switch mode {
	case Always, OnChange, OnSpawn, Never:
	default:
		return fmt.Errorf("%w: unknown sync mode %q", ErrInvalidConfig, mode)
	}

	owner := cfg.owner
	if owner == "" {
		owner = OwnerServer
	}
	switch owner {
	case OwnerServer, OwnerClient:
	default:
		return fmt.Errorf("%w: unknown owner %q", ErrInvalidConfig, owner)
	}
	switch cfg.interpolateMode {
	case "", InterpolateNone, InterpolateLinear, InterpolateSlerp, InterpolateAngle, InterpolateStep, InterpolateHermite:
	default:
		return fmt.Errorf("%w: unknown interpolation mode %q", ErrInvalidConfig, cfg.interpolateMode)
	}

	var codec LayoutCodec[T]
	var fastCodec layoutFastCodec[T]
	hasFastCodec := false
	useBinary := false
	if cfg.hasCodec {
		if !cfg.codec.valid() {
			return fmt.Errorf("%w: component %q layout codec requires both Encode and Decode", ErrInvalidConfig, name)
		}
		codec = cfg.codec
		useBinary = true
	} else if layoutField != nil {
		if fc, ok := layoutFastCodecFromField[T](*layoutField); ok {
			fastCodec = fc
			hasFastCodec = true
			useBinary = true
		}
	}

	if !useBinary && !hasECSCodec {
		return fmt.Errorf("%w: component %q (%s) has no layout codec or entities.RegisterCodec registration", ErrCodecNotFound, name, t)
	}

	if cfg.hasHermite && cfg.hermite == nil {
		return fmt.Errorf("%w: WithHermite requires a non-nil function", ErrInvalidConfig)
	}
	if cfg.hasExtrapolate && cfg.extrapolate == nil {
		return fmt.Errorf("%w: WithExtrapolate requires a non-nil function", ErrInvalidConfig)
	}

	lerpFn := cfg.lerp
	var lerpPtrFn func(dst, a, b *T, alpha float32)
	var lerpRVFn func(dst, a, b reflect.Value, alpha float32)
	if lerpFn == nil && cfg.hasInterpolate && cfg.interpolateMode != "" && cfg.interpolateMode != InterpolateNone {
		lerpMode := cfg.interpolateMode
		if lerpMode == InterpolateHermite {
			lerpMode = InterpolateLinear
		}
		lerpPtrFn = buildDefaultInterpolatorPtr[T](lerpMode)
		lerpRVFn = buildDefaultInterpolatorRV[T](lerpMode)
	}
	var catmullPtrFn func(dst *T, hasPrev bool, prev *T, dtPrev float64, a, b *T, dtMid float64, hasNext bool, next *T, dtNext float64, alpha float32)
	var autoExtrapFn func(dst, prev, latest *T, dtTicks, effTicks float64)
	if lerpPtrFn != nil && cfg.lerp == nil && cfg.interpolateMode != InterpolateSlerp && cfg.interpolateMode != InterpolateStep {
		if cfg.hermite == nil && cfg.interpolateMode != InterpolateAngle {
			catmullPtrFn = buildDefaultCatmullRomPtr[T]()
		}
		if cfg.extrapolate == nil {
			autoExtrapFn = buildDefaultExtrapolatorPtr[T](cfg.interpolateMode == InterpolateAngle)
		}
	}

	spec := &syncedComponent{
		name:            name,
		interpIdx:       -1,
		goType:          t,
		mode:            mode,
		interpolateMode: cfg.interpolateMode,
		every:           cfg.every,
		owner:           owner,
		binary:          useBinary,
		has: func(w *entities.World, e entities.Entity) bool {
			return entities.Has[T](w, e)
		},
		remove: func(w *entities.World, e entities.Entity) {
			entities.Remove[T](w, e)
		},
		capture: func(w *entities.World, e entities.Entity) (any, bool) {
			v, ok := entities.Get[T](w, e)
			if !ok {
				return nil, false
			}
			return *v, true
		},
		restore: func(w *entities.World, e entities.Entity, val any, had bool) {
			if !had {
				entities.Remove[T](w, e)
				return
			}
			entities.Set[T](w, e, val.(T))
		},
	}

	var cachedStore *entities.Store[T]
	if t != reflect.TypeFor[entities.Transform2D]() {
		cachedStore = entities.Component[T](w)
	}

	var decodeTyped func(data []byte) (T, error)
	var decodeIntoTyped func(data []byte, dst *T) error
	if hasFastCodec {
		encAppendPtr := fastCodec.encodeAppendPtr
		decInto := fastCodec.decodeInto
		decodeIntoTyped = decInto
		spec.encodeAppend = func(dst []byte, w *entities.World, e entities.Entity) ([]byte, bool, error) {
			var v *T
			var ok bool
			if cachedStore != nil {
				v, ok = cachedStore.Get(e)
			} else {
				v, ok = entities.Get[T](w, e)
			}
			if !ok {
				return nil, false, nil
			}
			data, err := encAppendPtr(dst, v)
			if err != nil {
				return nil, false, err
			}
			return data, true, nil
		}
		var decScratch T
		spec.decode = func(w *entities.World, e entities.Entity, data []byte) error {
			var zero T
			decScratch = zero
			if err := decInto(data, &decScratch); err != nil {
				return err
			}
			if cachedStore != nil {
				cachedStore.Set(e, decScratch)
			} else {
				entities.Set[T](w, e, decScratch)
			}
			return nil
		}
	} else if useBinary {
		decodeTyped = codec.Decode
		spec.encodeAppend = func(_ []byte, w *entities.World, e entities.Entity) ([]byte, bool, error) {
			v, ok := entities.Get[T](w, e)
			if !ok {
				return nil, false, nil
			}
			data, err := codec.Encode(*v)
			if err != nil {
				return nil, false, err
			}
			return data, true, nil
		}
		spec.decode = func(w *entities.World, e entities.Entity, data []byte) error {
			v, err := codec.Decode(data)
			if err != nil {
				return err
			}
			entities.Set[T](w, e, v)
			return nil
		}
	} else {
		ecsName := codecName
		spec.encodeAppend = func(_ []byte, w *entities.World, e entities.Entity) ([]byte, bool, error) {
			raw, ok, err := w.EncodeComponent(e, ecsName)
			if err != nil || !ok {
				return nil, ok, err
			}
			return []byte(raw), true, nil
		}
		spec.decode = func(w *entities.World, e entities.Entity, data []byte) error {
			return w.DecodeComponent(e, ecsName, json.RawMessage(data))
		}
		if eqFn := buildNoFloatEqual[T](t); eqFn != nil {
			spec.sameAsCached = func(w *entities.World, e entities.Entity, cc *compCache) (bool, bool) {
				var v *T
				var ok bool
				if cachedStore != nil {
					v, ok = cachedStore.Get(e)
				} else {
					v, ok = entities.Get[T](w, e)
				}
				if !ok {
					return false, cc.initialized && !cc.present
				}
				if cc.hasLastVal && cc.present {
					if ptr, valid := cc.lastVal.(*T); valid && eqFn(v, ptr) {
						return true, true
					}
				}
				return true, false
			}
			spec.updateCachedVal = func(w *entities.World, e entities.Entity, cc *compCache) {
				var v *T
				var ok bool
				if cachedStore != nil {
					v, ok = cachedStore.Get(e)
				} else {
					v, ok = entities.Get[T](w, e)
				}
				if !ok {
					cc.hasLastVal = false
					return
				}
				if ptr, valid := cc.lastVal.(*T); valid {
					*ptr = *v
				} else {
					cp := *v
					cc.lastVal = &cp
				}
				cc.hasLastVal = true
			}
		}
	}

	if lerpFn != nil || lerpPtrFn != nil {
		decECS := spec.decode
		hermiteFn := cfg.hermite
		extrapFn := cfg.extrapolate
		spec.newInterpTrack = func() interpTrack {
			return &typedInterpTrack[T]{
				store:       cachedStore,
				decode:      decodeTyped,
				decodeInto:  decodeIntoTyped,
				decodeECS:   decECS,
				lerp:        lerpFn,
				lerpPtr:     lerpPtrFn,
				lerpRV:      lerpRVFn,
				hermite:     hermiteFn,
				catmullPtr:  catmullPtrFn,
				extrapolate: extrapFn,
				autoExtrap:  autoExtrapFn,
			}
		}
	}

	return target.registerSpec(spec)
}

// SyncFromDocument registers every component declared in target's ReplicatorConfig.Document
// that is not already registered on target, using its registered entities.RegisterCodec
// codec on target's world. Call Sync[T] first for any component that needs a binary LayoutCodec
// or typed interpolation function, then call SyncFromDocument for the rest.
func SyncFromDocument(target SyncTarget) error {
	if target == nil || target.ecsWorld() == nil {
		return fmt.Errorf("%w: nil sync target", ErrInvalidConfig)
	}
	doc := target.replicationDoc()
	if doc == nil {
		return nil
	}
	w := target.ecsWorld()
	knownCodecs := make(map[string]bool)
	for _, n := range w.CodecNames() {
		knownCodecs[n] = true
	}
	for _, entry := range doc.Components {
		if target.hasComponent(entry.Name) {
			continue
		}
		if !knownCodecs[entry.Name] {
			return fmt.Errorf("%w: document component %q is not registered with entities.RegisterCodec", ErrCodecNotFound, entry.Name)
		}
		mode := entry.Sync
		if mode == "" {
			mode = OnChange
		}
		owner := entry.Owner
		if owner == "" {
			owner = OwnerServer
		}
		compName := entry.Name
		spec := &syncedComponent{
			name:            compName,
			interpIdx:       -1,
			mode:            mode,
			interpolateMode: entry.Interpolate,
			every:           entry.Every,
			owner:           owner,
			has: func(w *entities.World, e entities.Entity) bool {
				return w.HasCodec(e, compName)
			},
			encodeAppend: func(_ []byte, w *entities.World, e entities.Entity) ([]byte, bool, error) {
				raw, ok, err := w.EncodeComponent(e, compName)
				if err != nil || !ok {
					return nil, ok, err
				}
				return []byte(raw), true, nil
			},
			decode: func(w *entities.World, e entities.Entity, data []byte) error {
				return w.DecodeComponent(e, compName, json.RawMessage(data))
			},
			remove: func(w *entities.World, e entities.Entity) {
				_, _ = w.RemoveComponent(e, compName)
			},
			capture: func(w *entities.World, e entities.Entity) (any, bool) {
				raw, ok, err := w.EncodeComponent(e, compName)
				if err != nil || !ok {
					return nil, false
				}
				return slices.Clone([]byte(raw)), true
			},
			restore: func(w *entities.World, e entities.Entity, val any, had bool) {
				if !had {
					_, _ = w.RemoveComponent(e, compName)
					return
				}
				_ = w.DecodeComponent(e, compName, json.RawMessage(val.([]byte)))
			},
		}
		if err := target.registerSpec(spec); err != nil {
			return err
		}
	}
	return nil
}

func findLayoutField(doc *netplay.LayoutDocument, name string) (netplay.LayoutField, bool) {
	if doc == nil {
		return netplay.LayoutField{}, false
	}
	for _, layout := range doc.Layouts {
		for _, f := range layout.Fields {
			if f.Name == name {
				return f, true
			}
		}
	}
	return netplay.LayoutField{}, false
}

// SpawnOption configures a server-side WorldReplicator.Spawn call.
type SpawnOption func(*spawnParams)

type spawnParams struct {
	owner netplay.PeerID
	setup func(w *entities.World, e entities.Entity)
}

// WithOwnerPeer assigns initial client ownership to peer when spawning an entity.
// PeerID(0) (the default) leaves authority with the server.
func WithOwnerPeer(peer netplay.PeerID) SpawnOption {
	return func(p *spawnParams) {
		p.owner = peer
	}
}

// WithSetup runs fn on the newly spawned entity before its initial synced components
// are encoded and sent to peers.
func WithSetup(fn func(w *entities.World, e entities.Entity)) SpawnOption {
	return func(p *spawnParams) {
		prev := p.setup
		if prev == nil {
			p.setup = fn
			return
		}
		p.setup = func(w *entities.World, e entities.Entity) {
			prev(w, e)
			if fn != nil {
				fn(w, e)
			}
		}
	}
}

type compCache struct {
	initialized  bool
	present      bool
	data         []byte
	hasLastTick  bool
	lastSentTick uint32
	hasLastVal   bool
	lastVal      any
}

type serverRecord struct {
	netID         netplay.EntityID
	entity        entities.Entity
	kind          uint16
	hasSpawnData  bool
	spawnData     []byte
	compState     []compCache
	clientSeq     uint32
	hasClientSeq  bool
	correctionSeq uint32
	lastProps     []byte
}

type pos3Cache struct {
	x, y, z float32
	ok      bool
}

// WorldReplicator bridges an authoritative entities.World onto a netplay.ServerWorld.
// It spawns registered prefabs locally and replicates chosen components to connected peers,
// enforcing ReplicatorConfig.SpawnLimit and per-component owner rules.
type WorldReplicator struct {
	server *netplay.ServerWorld
	world  *entities.World
	cfg    validatedConfig

	onOwnerComponent   func(peer netplay.PeerID, id netplay.EntityID, entity entities.Entity, component string) bool
	transformExtractor func(w *entities.World, e entities.Entity) (x, y, z float32, ok bool)

	specs       []*syncedComponent
	specsByName map[string]*syncedComponent
	specsByType map[reflect.Type]*syncedComponent
	schemaHash  uint64

	byNet      map[netplay.EntityID]*serverRecord
	byECS      map[entities.Entity]netplay.EntityID
	positions  map[netplay.EntityID]pos3Cache
	sortedRecs []*serverRecord
	recsDirty  bool

	compScratch  []byte
	propsScratch []byte
	stateScratch netplay.EntityState
	frameScratch wireFrame
	seenEpoch    []uint32
	curEpoch     uint32

	unhookDestroy func()
	despawning    bool
}

// NewWorldReplicator creates an authoritative WorldReplicator bridging world onto server.
func NewWorldReplicator(server *netplay.ServerWorld, world *entities.World, cfg ReplicatorConfig) (*WorldReplicator, error) {
	if server == nil {
		return nil, fmt.Errorf("%w: nil ServerWorld", ErrInvalidConfig)
	}
	if world == nil {
		return nil, fmt.Errorf("%w: nil entities.World", ErrInvalidConfig)
	}
	vcfg, err := validateConfig(cfg)
	if err != nil {
		return nil, err
	}
	r := &WorldReplicator{
		server:             server,
		world:              world,
		cfg:                vcfg,
		onOwnerComponent:   cfg.OnOwnerComponent,
		transformExtractor: cfg.TransformExtractor,
		specs:              make([]*syncedComponent, 0),
		specsByName:        make(map[string]*syncedComponent),
		specsByType:        make(map[reflect.Type]*syncedComponent),
		schemaHash:         computeSchemaHash(vcfg.tableHash, nil),
		byNet:              make(map[netplay.EntityID]*serverRecord),
		byECS:              make(map[entities.Entity]netplay.EntityID),
		compScratch:        make([]byte, 0, 64),
		propsScratch:       make([]byte, 0, 128),
	}
	r.unhookDestroy = world.OnDestroy(func(e entities.Entity) {
		if r.despawning {
			return
		}
		if id, ok := r.byECS[e]; ok {
			delete(r.byECS, e)
			delete(r.byNet, id)
			delete(r.positions, id)
			r.recsDirty = true
			r.server.Despawn(id)
		}
	})
	server.OnOwnerUpdate = r.handleOwnerUpdate
	return r, nil
}

func (r *WorldReplicator) ecsWorld() *entities.World                    { return r.world }
func (r *WorldReplicator) replicationDoc() *netplay.ReplicationDocument { return r.cfg.doc }
func (r *WorldReplicator) layoutDoc() *netplay.LayoutDocument           { return r.cfg.layouts }
func (r *WorldReplicator) hasComponent(name string) bool {
	_, ok := r.specsByName[name]
	return ok
}

func (r *WorldReplicator) registerSpec(spec *syncedComponent) error {
	if _, dup := r.specsByName[spec.name]; dup {
		return fmt.Errorf("%w: %q", ErrDuplicateComponent, spec.name)
	}
	if spec.goType != nil {
		if _, dup := r.specsByType[spec.goType]; dup {
			return fmt.Errorf("%w: %s", ErrDuplicateComponent, spec.goType)
		}
		r.specsByType[spec.goType] = spec
	}
	r.specsByName[spec.name] = spec

	oldLen := len(r.specs)
	idx := 0
	for idx < oldLen && r.specs[idx].name < spec.name {
		idx++
	}
	r.specs = slices.Insert(r.specs, idx, spec)
	for i, s := range r.specs {
		s.ordinal = i
	}
	r.schemaHash = computeSchemaHash(r.cfg.tableHash, r.specs)
	if len(r.byNet) > 0 {
		for _, rec := range r.byNet {
			next := make([]compCache, len(r.specs))
			copy(next[:idx], rec.compState[:min(idx, len(rec.compState))])
			if idx < len(rec.compState) {
				copy(next[idx+1:], rec.compState[idx:])
			}
			rec.compState = next
		}
	}
	return nil
}

// TableHash returns the deterministic 64-bit fingerprint of the registered prefab table.
func (r *WorldReplicator) TableHash() uint64 { return r.cfg.tableHash }

// SchemaHash returns the deterministic 64-bit fingerprint combining the prefab
// table and sorted synced component ordinal table used by WireFormatV2 frames.
func (r *WorldReplicator) SchemaHash() uint64 { return r.schemaHash }

// SetTransformExtractor sets or replaces the 2D/3D transform extractor hook used
// to sync ECS positions into netplay.EntityState.X/Y and Position3D / EntityPosition.
func (r *WorldReplicator) SetTransformExtractor(fn func(w *entities.World, e entities.Entity) (x, y, z float32, ok bool)) {
	if r == nil {
		return
	}
	r.transformExtractor = fn
}

// EntityPosition returns the latest extracted 3D world position for netID (from
// ReplicatorConfig.TransformExtractor or SetTransformExtractor).
func (r *WorldReplicator) EntityPosition(id netplay.EntityID) (x, y, z float32, ok bool) {
	if r == nil {
		return 0, 0, 0, false
	}
	if p, exists := r.positions[id]; exists && p.ok {
		return p.x, p.y, p.z, true
	}
	return 0, 0, 0, false
}

// Position3D extracts e's cached 3D world position for use directly as
// netplay.GridInterest3D.Position without per-entity allocations.
func (r *WorldReplicator) Position3D(e netplay.EntityState) (x, y, z float32, ok bool) {
	return r.EntityPosition(e.ID)
}

// SetPriority configures entity netID's replication priority on the underlying ServerWorld.
func (r *WorldReplicator) SetPriority(netID netplay.EntityID, priority float32) bool {
	if r == nil || r.server == nil {
		return false
	}
	return r.server.SetPriority(netID, priority)
}

// SetUpdateFrequency caps entity netID's replication update rate in Hz on the underlying ServerWorld.
func (r *WorldReplicator) SetUpdateFrequency(netID netplay.EntityID, hz float32) bool {
	if r == nil || r.server == nil {
		return false
	}
	return r.server.SetUpdateFrequency(netID, hz)
}

// SetDormancy sets entity netID's replication dormancy mode on the underlying ServerWorld.
func (r *WorldReplicator) SetDormancy(netID netplay.EntityID, d netplay.Dormancy) bool {
	if r == nil || r.server == nil {
		return false
	}
	return r.server.SetDormancy(netID, d)
}

// SetDormant marks entity netID dormant (skipping ECS encoding and delta diffing) or wakes it.
func (r *WorldReplicator) SetDormant(netID netplay.EntityID, dormant bool) bool {
	if r == nil || r.server == nil {
		return false
	}
	return r.server.SetDormant(netID, dormant)
}

// FlushDormancy wakes entity netID for one replication Sync+Step and returns it to DormancyDormant.
func (r *WorldReplicator) FlushDormancy(netID netplay.EntityID) bool {
	if r == nil || r.server == nil {
		return false
	}
	return r.server.FlushDormancy(netID)
}

// Dormancy returns entity netID's current dormancy state on the underlying ServerWorld.
func (r *WorldReplicator) Dormancy(netID netplay.EntityID) (netplay.Dormancy, bool) {
	if r == nil || r.server == nil {
		return netplay.DormancyActive, false
	}
	return r.server.Dormancy(netID)
}

// Count returns the number of currently tracked live replicated entities.
func (r *WorldReplicator) Count() int { return len(r.byNet) }

// Entity returns the local entities.Entity mapped to netID.
func (r *WorldReplicator) Entity(netID netplay.EntityID) (entities.Entity, bool) {
	rec, ok := r.byNet[netID]
	if !ok {
		return entities.Zero, false
	}
	return rec.entity, true
}

// NetID returns the replicated netplay.EntityID mapped to e.
func (r *WorldReplicator) NetID(e entities.Entity) (netplay.EntityID, bool) {
	id, ok := r.byECS[e]
	return id, ok
}

// Kind returns the registered prefab kind of netID.
func (r *WorldReplicator) Kind(netID netplay.EntityID) (uint16, bool) {
	rec, ok := r.byNet[netID]
	if !ok {
		return 0, false
	}
	return rec.kind, true
}

// Spawn instantiates the registered prefab for kind in the server's entities.World,
// attaches optional custom spawnData and SpawnOptions (such as WithOwnerPeer or WithSetup),
// encodes initial synced components, and registers the entity in ServerWorld.
//
// Returns ErrUnknownKind if kind is not registered, or ErrSpawnLimitReached if spawning
// would exceed ReplicatorConfig.SpawnLimit.
func (r *WorldReplicator) Spawn(kind uint16, spawnData []byte, opts ...SpawnOption) (entities.Entity, netplay.EntityID, error) {
	prefab, ok := r.cfg.prefabs[kind]
	if !ok {
		return entities.Zero, 0, fmt.Errorf("%w: kind %d", ErrUnknownKind, kind)
	}
	if r.cfg.spawnLimit > 0 && len(r.byNet) >= r.cfg.spawnLimit {
		return entities.Zero, 0, fmt.Errorf("%w: limit %d", ErrSpawnLimitReached, r.cfg.spawnLimit)
	}
	var params spawnParams
	for _, opt := range opts {
		if opt != nil {
			opt(&params)
		}
	}

	e := prefab.Spawn(r.world)
	if e == entities.Zero {
		return entities.Zero, 0, fmt.Errorf("%w: prefab %q returned zero entity", ErrInvalidConfig, prefab.Name())
	}
	if params.setup != nil {
		params.setup(r.world, e)
		if !r.world.Alive(e) {
			return entities.Zero, 0, fmt.Errorf("%w: entity destroyed during spawn setup", ErrInvalidConfig)
		}
	}

	rec := &serverRecord{
		entity:       e,
		kind:         kind,
		hasSpawnData: len(spawnData) > 0,
		spawnData:    slices.Clone(spawnData),
		compState:    make([]compCache, len(r.specs)),
	}
	for i, spec := range r.specs {
		if spec.mode == Never {
			continue
		}
		data, present, err := spec.encodeAppend(r.compScratch[:0], r.world, e)
		if err != nil {
			r.world.Destroy(e)
			return entities.Zero, 0, fmt.Errorf("worldsync: encode initial %q on kind %d: %w", spec.name, kind, err)
		}
		cc := &rec.compState[i]
		cc.initialized = true
		cc.present = present
		if present && len(data) > 0 {
			cc.data = append(cc.data[:0], data...)
		}
		if present && spec.updateCachedVal != nil {
			spec.updateCachedVal(r.world, e, cc)
		}
	}

	props := r.buildPropsInto(r.propsScratch[:0], rec)
	rec.lastProps = append(rec.lastProps[:0], props...)

	var netOpts []netplay.SpawnOption
	if params.owner != 0 {
		netOpts = append(netOpts, netplay.Owner(params.owner))
	}
	compState := netplay.ComponentState{
		Kind:  kind,
		Props: rec.lastProps,
	}
	var cachedPos pos3Cache
	if r.transformExtractor != nil {
		if x, y, z, hasPos := r.transformExtractor(r.world, e); hasPos {
			compState.X = x
			compState.Y = y
			cachedPos = pos3Cache{x: x, y: y, z: z, ok: true}
		}
	}
	netID := r.server.Spawn(netplay.EntityState{
		ComponentState: compState,
	}, netOpts...)
	rec.netID = netID
	r.byNet[netID] = rec
	r.byECS[e] = netID
	if cachedPos.ok {
		if r.positions == nil {
			r.positions = make(map[netplay.EntityID]pos3Cache)
		}
		r.positions[netID] = cachedPos
	}
	r.recsDirty = true
	return e, netID, nil
}

// Despawn removes e from both ServerWorld and the server's entities.World.
func (r *WorldReplicator) Despawn(e entities.Entity) bool {
	id, ok := r.byECS[e]
	if !ok {
		return false
	}
	return r.DespawnID(id)
}

// DespawnID removes netID from ServerWorld and destroys its mapped entity in entities.World.
func (r *WorldReplicator) DespawnID(netID netplay.EntityID) bool {
	rec, ok := r.byNet[netID]
	if !ok {
		return false
	}
	delete(r.byNet, netID)
	delete(r.byECS, rec.entity)
	delete(r.positions, netID)
	r.recsDirty = true
	r.server.Despawn(netID)
	if r.world.Alive(rec.entity) {
		r.despawning = true
		r.world.Destroy(rec.entity)
		r.despawning = false
	}
	return true
}

// SetOwner transfers client ownership of netID to owner (PeerID(0) returns authority to server).
func (r *WorldReplicator) SetOwner(netID netplay.EntityID, owner netplay.PeerID) bool {
	if _, ok := r.byNet[netID]; !ok {
		return false
	}
	return r.server.SetOwner(netID, owner)
}

// SetEntityOwner transfers client ownership of entity e to owner (PeerID(0) returns authority to server).
func (r *WorldReplicator) SetEntityOwner(e entities.Entity, owner netplay.PeerID) bool {
	id, ok := r.byECS[e]
	if !ok {
		return false
	}
	return r.SetOwner(id, owner)
}

// SetPeerInputSeq records the latest input command sequence processed by the
// server for peer so subsequent snapshots echo it atomically via ServerWorld.
func (r *WorldReplicator) SetPeerInputSeq(peer netplay.PeerID, seq uint32) {
	if r == nil || r.server == nil {
		return
	}
	r.server.SetPeerInputSeq(peer, seq)
}

// PeerInputSeq returns the latest processed input sequence recorded for peer
// on the underlying ServerWorld.
func (r *WorldReplicator) PeerInputSeq(peer netplay.PeerID) (uint32, bool) {
	if r == nil || r.server == nil {
		return 0, false
	}
	return r.server.PeerInputSeq(peer)
}

func (r *WorldReplicator) buildPropsInto(buf []byte, rec *serverRecord) []byte {
	compCount := 0
	for i, spec := range r.specs {
		if spec.mode != Never && i < len(rec.compState) && rec.compState[i].initialized {
			compCount++
		}
	}

	var flags byte
	if rec.hasSpawnData {
		flags |= frameHasSpawnData
	}
	if compCount > 0 {
		flags |= frameHasComponents
	}
	if rec.hasClientSeq {
		flags |= frameHasClientSeq
	}
	if rec.correctionSeq > 0 {
		flags |= frameHasCorrectionSeq
	}

	useOrdinals := r.cfg.wireVersion == WireFormatV2
	if useOrdinals {
		buf = append(buf, frameMagic0, frameMagic1V2)
		buf = binary.LittleEndian.AppendUint64(buf, r.schemaHash)
	} else {
		buf = append(buf, frameMagic0, frameMagic1)
		buf = binary.LittleEndian.AppendUint64(buf, r.cfg.tableHash)
	}
	buf = append(buf, flags)

	if rec.hasClientSeq {
		buf = binary.AppendUvarint(buf, uint64(rec.clientSeq))
	}
	if rec.correctionSeq > 0 {
		buf = binary.AppendUvarint(buf, uint64(rec.correctionSeq))
	}
	if rec.hasSpawnData {
		buf = binary.AppendUvarint(buf, uint64(len(rec.spawnData)))
		buf = append(buf, rec.spawnData...)
	}
	if compCount > 0 {
		buf = binary.AppendUvarint(buf, uint64(compCount))
		for i, spec := range r.specs {
			if spec.mode == Never || i >= len(rec.compState) || !rec.compState[i].initialized {
				continue
			}
			cc := &rec.compState[i]
			var cf byte
			if !cc.present {
				cf |= compFlagRemoved
			}
			if spec.binary {
				cf |= compFlagBinary
			}
			if spec.owner == OwnerClient {
				cf |= compFlagClientOwned
			}
			buf = append(buf, cf)
			if useOrdinals {
				buf = binary.AppendUvarint(buf, uint64(spec.ordinal))
			} else {
				buf = binary.AppendUvarint(buf, uint64(len(spec.name)))
				buf = append(buf, spec.name...)
			}
			if cc.present {
				buf = binary.AppendUvarint(buf, uint64(len(cc.data)))
				buf = append(buf, cc.data...)
			}
		}
	}
	return buf
}

func (r *WorldReplicator) ensureSortedRecs() []*serverRecord {
	if !r.recsDirty {
		return r.sortedRecs
	}
	r.sortedRecs = r.sortedRecs[:0]
	for _, rec := range r.byNet {
		r.sortedRecs = append(r.sortedRecs, rec)
	}
	slices.SortFunc(r.sortedRecs, func(a, b *serverRecord) int {
		if a.netID < b.netID {
			return -1
		}
		if a.netID > b.netID {
			return 1
		}
		return 0
	})
	r.recsDirty = false
	return r.sortedRecs
}

// Sync reads dirty or due synced components from the server's entities.World and updates
// ServerWorld. Dead entities are automatically despawned. Call Step to run Sync followed
// by ServerWorld.Step.
func (r *WorldReplicator) Sync(tick uint32) error {
	recs := r.ensureSortedRecs()

	for _, rec := range recs {
		id := rec.netID
		if !r.world.Alive(rec.entity) {
			delete(r.byNet, id)
			delete(r.byECS, rec.entity)
			delete(r.positions, id)
			r.recsDirty = true
			r.server.Despawn(id)
			continue
		}
		if d, ok := r.server.Dormancy(id); ok && d == netplay.DormancyDormant {
			// Skip ECS component encoding and diffing while entity is dormant.
			continue
		}
		if !r.server.EntityInto(id, &r.stateScratch) {
			delete(r.byNet, id)
			delete(r.byECS, rec.entity)
			delete(r.positions, id)
			r.recsDirty = true
			continue
		}
		curState := &r.stateScratch

		posChanged := false
		if r.transformExtractor != nil {
			if x, y, z, hasPos := r.transformExtractor(r.world, rec.entity); hasPos {
				if r.positions == nil {
					r.positions = make(map[netplay.EntityID]pos3Cache)
				}
				r.positions[id] = pos3Cache{x: x, y: y, z: z, ok: true}
				if math.Float32bits(curState.X) != math.Float32bits(x) || math.Float32bits(curState.Y) != math.Float32bits(y) {
					curState.X = x
					curState.Y = y
					posChanged = true
				}
			} else if r.positions != nil {
				delete(r.positions, id)
			}
		}

		changed := false
		ownerCompServerOverride := false
		for i, spec := range r.specs {
			if spec.mode == Never || spec.mode == OnSpawn {
				continue
			}
			cc := &rec.compState[i]
			if spec.every > 1 && cc.hasLastTick && tick-cc.lastSentTick < spec.every {
				continue
			}
			if spec.sameAsCached != nil {
				present, unchanged := spec.sameAsCached(r.world, rec.entity, cc)
				if unchanged {
					if spec.mode == Always {
						cc.hasLastTick = true
						cc.lastSentTick = tick
					}
					continue
				}
				if !present {
					// Component was removed; no need to call encodeAppend.
					if spec.owner == OwnerClient && curState.Owner != 0 {
						ownerCompServerOverride = true
					}
					cc.initialized = true
					cc.present = false
					cc.data = cc.data[:0]
					cc.hasLastVal = false
					cc.hasLastTick = true
					cc.lastSentTick = tick
					changed = true
					continue
				}
			}
			data, present, err := spec.encodeAppend(r.compScratch[:0], r.world, rec.entity)
			if err != nil {
				return fmt.Errorf("worldsync: encode %q on entity %d: %w", spec.name, id, err)
			}
			if cap(data) > cap(r.compScratch) {
				r.compScratch = data[:0]
			}
			differs := !cc.initialized || present != cc.present || (present && !bytes.Equal(data, cc.data))
			if spec.mode == OnChange && !differs {
				if present && spec.updateCachedVal != nil {
					spec.updateCachedVal(r.world, rec.entity, cc)
				}
				continue
			}
			if differs || spec.mode == Always {
				if differs && spec.owner == OwnerClient && curState.Owner != 0 {
					ownerCompServerOverride = true
				}
				cc.initialized = true
				cc.present = present
				if present {
					cc.data = append(cc.data[:0], data...)
					if spec.updateCachedVal != nil {
						spec.updateCachedVal(r.world, rec.entity, cc)
					}
				} else {
					cc.data = cc.data[:0]
					cc.hasLastVal = false
				}
				cc.hasLastTick = true
				cc.lastSentTick = tick
				if differs {
					changed = true
				}
			}
		}

		if ownerCompServerOverride {
			rec.correctionSeq++
			changed = true
		}
		if !changed && !posChanged {
			continue
		}
		if changed {
			r.propsScratch = r.buildPropsInto(r.propsScratch[:0], rec)
			if !bytes.Equal(r.propsScratch, rec.lastProps) {
				rec.lastProps = append(rec.lastProps[:0], r.propsScratch...)
				curState.Props = rec.lastProps
				posChanged = true
			}
		}
		if posChanged {
			r.server.Update(id, *curState)
		}
	}
	return nil
}

// Step synchronizes entities.World into ServerWorld and then executes ServerWorld.Step(tick),
// processing incoming client acknowledgments and validated owner component updates and
// broadcasting full/delta snapshots to connected peers.
func (r *WorldReplicator) Step(tick uint32) error {
	if err := r.Sync(tick); err != nil {
		return err
	}
	return r.server.Step(tick)
}

func (r *WorldReplicator) handleOwnerUpdate(peer netplay.PeerID, id netplay.EntityID, next *netplay.EntityState) bool {
	rec, ok := r.byNet[id]
	if !ok || !r.world.Alive(rec.entity) {
		return false
	}
	cur, exists := r.server.Entity(id)
	if !exists {
		return false
	}
	// Preserve every authoritative EntityState field outside Props (including Kind)
	// so an owning client cannot forge entity kind or non-Props state.
	base := cur.ComponentState
	base.Kind = rec.kind

	rejectWithCorrection := func() bool {
		rec.correctionSeq++
		r.propsScratch = r.buildPropsInto(r.propsScratch[:0], rec)
		rec.lastProps = append(rec.lastProps[:0], r.propsScratch...)
		next.ComponentState = base
		next.Props = slices.Clone(rec.lastProps)
		return true
	}

	if err := checkFrameHeaderHash(next.Props, r.cfg.tableHash, r.schemaHash, id); err != nil {
		return rejectWithCorrection()
	}
	err := decodeWireFrameInto(next.Props, &r.frameScratch, r.specs, r.specsByName, &r.seenEpoch, &r.curEpoch, false)
	if err != nil || len(r.frameScratch.components) == 0 {
		return rejectWithCorrection()
	}

	// Reject any attempt by a client to write an unknown, server-owned, or wire-format-mismatched component.
	for i := range r.frameScratch.components {
		wc := &r.frameScratch.components[i]
		spec := wc.spec
		if spec == nil || spec.owner != OwnerClient || spec.mode == Never || spec.mode == OnSpawn {
			return rejectWithCorrection()
		}
		if !wc.removed && wc.binary != spec.binary {
			return rejectWithCorrection()
		}
	}

	anyCorrected := false
	for i := range r.frameScratch.components {
		wc := &r.frameScratch.components[i]
		spec := wc.spec
		prevVal, prevHad := spec.capture(r.world, rec.entity)
		if wc.removed {
			spec.remove(r.world, rec.entity)
		} else {
			if err := spec.decode(r.world, rec.entity, wc.data); err != nil {
				spec.restore(r.world, rec.entity, prevVal, prevHad)
				anyCorrected = true
				continue
			}
		}

		if r.onOwnerComponent != nil && !r.onOwnerComponent(peer, id, rec.entity, spec.name) {
			spec.restore(r.world, rec.entity, prevVal, prevHad)
			anyCorrected = true
			continue
		}

		encoded, present, err := spec.encodeAppend(r.compScratch[:0], r.world, rec.entity)
		if err != nil {
			spec.restore(r.world, rec.entity, prevVal, prevHad)
			anyCorrected = true
			continue
		}
		// If OnOwnerComponent clamped or modified the component, flag a correction so the
		// owning client snaps to the server's clamped value.
		if wc.removed != !present || (present && !bytes.Equal(encoded, wc.data)) {
			anyCorrected = true
		}

		cc := &rec.compState[spec.ordinal]
		cc.initialized = true
		cc.present = present
		if present {
			cc.data = append(cc.data[:0], encoded...)
			if spec.updateCachedVal != nil {
				spec.updateCachedVal(r.world, rec.entity, cc)
			}
		} else {
			cc.data = cc.data[:0]
			cc.hasLastVal = false
		}
	}

	if r.frameScratch.hasClientSeq {
		rec.hasClientSeq = true
		rec.clientSeq = r.frameScratch.clientSeq
	}
	if anyCorrected {
		rec.correctionSeq++
	}
	if r.transformExtractor != nil {
		if x, y, z, hasPos := r.transformExtractor(r.world, rec.entity); hasPos {
			if r.positions == nil {
				r.positions = make(map[netplay.EntityID]pos3Cache)
			}
			r.positions[id] = pos3Cache{x: x, y: y, z: z, ok: true}
			base.X = x
			base.Y = y
		} else if r.positions != nil {
			delete(r.positions, id)
		}
	}
	r.propsScratch = r.buildPropsInto(r.propsScratch[:0], rec)
	rec.lastProps = append(rec.lastProps[:0], r.propsScratch...)
	next.ComponentState = base
	next.Props = slices.Clone(rec.lastProps)
	return true
}

// Close detaches lifecycle hooks installed on world and server.
func (r *WorldReplicator) Close() {
	if r == nil {
		return
	}
	if r.unhookDestroy != nil {
		r.unhookDestroy()
		r.unhookDestroy = nil
	}
	if r.server != nil {
		r.server.OnOwnerUpdate = nil
	}
}

const maxInterpSnapshots = 32

type interpSampleMeta struct {
	tick uint32
	ext  int64
	slot uint8
}

type mirrorCompCache struct {
	valid   bool
	present bool
	data    []byte
}

type mirrorRecord struct {
	netID             netplay.EntityID
	entity            entities.Entity
	kind              uint16
	lastOwner         netplay.PeerID
	lastCorrectionSeq uint32
	clientSeq         uint32
	compState         []mirrorCompCache
	interpTracks      []interpTrack
	samples           []interpSampleMeta
	freeSlot          uint8
	nextUnused        uint8
	extrapActive      bool
	convActive        bool
	convStartAt       float64
	prediction        *entityPrediction
}

// WorldMirror mirrors a netplay.ClientWorld into a client entities.World, spawning
// registered prefabs by kind, applying synced components with optional interpolation,
// publishing client-owned components, and reporting unknown kinds or prefab table
// mismatches rather than silently dropping entities.
type WorldMirror struct {
	client *netplay.ClientWorld
	world  *entities.World
	cfg    validatedConfig

	onSpawnData func(kind uint16, entity entities.Entity, id netplay.EntityID, data []byte) error

	specs                []*syncedComponent
	interpSpecs          []*syncedComponent
	hasClientOwnedSpec   bool
	hasClientOwnedInterp bool
	specsByName          map[string]*syncedComponent
	specsByType          map[reflect.Type]*syncedComponent
	schemaHash           uint64

	byNet      map[netplay.EntityID]*mirrorRecord
	byECS      map[entities.Entity]netplay.EntityID
	sortedRecs []*mirrorRecord
	recsDirty  bool

	pendingSpawns      map[netplay.EntityID]netplay.EntityState
	pendingDespawns    []netplay.EntityID
	pendingOwnerChange map[netplay.EntityID]bool

	idsScratch        []netplay.EntityID
	frameScratch      wireFrame
	seenEpoch         []uint32
	curEpoch          uint32
	publishComps      []wireComponent
	publishBuf        []byte
	compScratch       []byte
	singleCompScratch []byte

	applied   int
	lastErr   error
	hasEpoch  bool
	lastEpoch uint32
	hasTick   bool
	lastTick  uint32
	lastExt   int64

	reconcileCfg       ReconciliationConfig
	interpCfg          InterpolationConfig
	smoothSpecs        []*smoothComponentSpec
	smoothByType       map[reflect.Type]*smoothComponentSpec
	nextInputSeq       uint32
	reconciliations    int
	lastReconcileError float32

	unhookDestroy func()
}

// NewWorldMirror creates a client WorldMirror mirroring client into world.
func NewWorldMirror(client *netplay.ClientWorld, world *entities.World, cfg ReplicatorConfig) (*WorldMirror, error) {
	if client == nil {
		return nil, fmt.Errorf("%w: nil ClientWorld", ErrInvalidConfig)
	}
	if world == nil {
		return nil, fmt.Errorf("%w: nil entities.World", ErrInvalidConfig)
	}
	vcfg, err := validateConfig(cfg)
	if err != nil {
		return nil, err
	}
	m := &WorldMirror{
		client:             client,
		world:              world,
		cfg:                vcfg,
		onSpawnData:        cfg.OnSpawnData,
		specs:              make([]*syncedComponent, 0),
		specsByName:        make(map[string]*syncedComponent),
		specsByType:        make(map[reflect.Type]*syncedComponent),
		schemaHash:         computeSchemaHash(vcfg.tableHash, nil),
		byNet:              make(map[netplay.EntityID]*mirrorRecord),
		byECS:              make(map[entities.Entity]netplay.EntityID),
		pendingSpawns:      make(map[netplay.EntityID]netplay.EntityState),
		pendingOwnerChange: make(map[netplay.EntityID]bool),
	}
	m.unhookDestroy = world.OnDestroy(func(e entities.Entity) {
		if id, ok := m.byECS[e]; ok {
			delete(m.byECS, e)
			delete(m.byNet, id)
			m.recsDirty = true
		}
	})
	client.OnSpawn = func(st netplay.EntityState) {
		m.pendingSpawns[st.ID] = st.Clone()
	}
	client.OnDespawn = func(id netplay.EntityID) {
		delete(m.pendingSpawns, id)
		m.pendingDespawns = append(m.pendingDespawns, id)
	}
	client.OnOwnerChanged = func(id netplay.EntityID, _, _ netplay.PeerID) {
		m.pendingOwnerChange[id] = true
	}
	return m, nil
}

func (m *WorldMirror) ecsWorld() *entities.World                    { return m.world }
func (m *WorldMirror) replicationDoc() *netplay.ReplicationDocument { return m.cfg.doc }
func (m *WorldMirror) layoutDoc() *netplay.LayoutDocument           { return m.cfg.layouts }
func (m *WorldMirror) hasComponent(name string) bool {
	_, ok := m.specsByName[name]
	return ok
}

func (m *WorldMirror) registerSpec(spec *syncedComponent) error {
	if _, dup := m.specsByName[spec.name]; dup {
		return fmt.Errorf("%w: %q", ErrDuplicateComponent, spec.name)
	}
	if spec.goType != nil {
		if _, dup := m.specsByType[spec.goType]; dup {
			return fmt.Errorf("%w: %s", ErrDuplicateComponent, spec.goType)
		}
		m.specsByType[spec.goType] = spec
	}
	m.specsByName[spec.name] = spec

	idx := 0
	for idx < len(m.specs) && m.specs[idx].name < spec.name {
		idx++
	}
	m.specs = slices.Insert(m.specs, idx, spec)
	for i, s := range m.specs {
		s.ordinal = i
	}
	m.schemaHash = computeSchemaHash(m.cfg.tableHash, m.specs)
	addedInterp := false
	if spec.owner == OwnerClient {
		m.hasClientOwnedSpec = true
	}
	if spec.newInterpTrack != nil {
		spec.interpIdx = len(m.interpSpecs)
		m.interpSpecs = append(m.interpSpecs, spec)
		if spec.owner == OwnerClient {
			m.hasClientOwnedInterp = true
		}
		addedInterp = true
	}
	if len(m.byNet) > 0 {
		for _, rec := range m.byNet {
			next := make([]mirrorCompCache, len(m.specs))
			copy(next[:idx], rec.compState[:min(idx, len(rec.compState))])
			if idx < len(rec.compState) {
				copy(next[idx+1:], rec.compState[idx:])
			}
			rec.compState = next
			if addedInterp {
				rec.interpTracks = append(rec.interpTracks, spec.newInterpTrack())
			}
		}
	}
	return nil
}

func (m *WorldMirror) newMirrorRecord(id netplay.EntityID, e entities.Entity, st netplay.EntityState, correctionSeq uint32) *mirrorRecord {
	var tracks []interpTrack
	if len(m.interpSpecs) > 0 {
		tracks = make([]interpTrack, len(m.interpSpecs))
		for i, spec := range m.interpSpecs {
			tracks[i] = spec.newInterpTrack()
		}
	}
	return &mirrorRecord{
		netID:             id,
		entity:            e,
		kind:              st.Kind,
		lastOwner:         st.Owner,
		lastCorrectionSeq: correctionSeq,
		compState:         make([]mirrorCompCache, len(m.specs)),
		interpTracks:      tracks,
		freeSlot:          0,
		nextUnused:        1,
	}
}

// TableHash returns the deterministic 64-bit fingerprint of the client's registered prefab table.
func (m *WorldMirror) TableHash() uint64 { return m.cfg.tableHash }

// SchemaHash returns the deterministic 64-bit fingerprint combining the prefab
// table and sorted synced component ordinal table used by WireFormatV2 frames.
func (m *WorldMirror) SchemaHash() uint64 { return m.schemaHash }

// Count returns the number of currently mirrored live entities.
func (m *WorldMirror) Count() int { return len(m.byNet) }

// Applied returns the number of snapshots applied during the most recent Poll call.
func (m *WorldMirror) Applied() int { return m.applied }

// Err returns the most recent error encountered by Poll, or nil when healthy.
func (m *WorldMirror) Err() error { return m.lastErr }

// Entity returns the local entities.Entity mapped to netID.
func (m *WorldMirror) Entity(netID netplay.EntityID) (entities.Entity, bool) {
	rec, ok := m.byNet[netID]
	if !ok {
		return entities.Zero, false
	}
	return rec.entity, true
}

// NetID returns the replicated netplay.EntityID mapped to e.
func (m *WorldMirror) NetID(e entities.Entity) (netplay.EntityID, bool) {
	id, ok := m.byECS[e]
	return id, ok
}

// Kind returns the registered prefab kind of netID.
func (m *WorldMirror) Kind(netID netplay.EntityID) (uint16, bool) {
	rec, ok := m.byNet[netID]
	if !ok {
		return 0, false
	}
	return rec.kind, true
}

// Poll drains snapshots from ClientWorld, spawns registered prefabs for new entities,
// applies synced components, despawns removed entities, and maintains the EntityID <-> entities.Entity
// mapping. Unknown kinds, prefab table mismatches, decode failures, and OnSpawnData errors
// are returned explicitly (and stored in Err) rather than silently dropped.
func (m *WorldMirror) Poll() error {
	m.applied = m.client.Poll()

	var firstErr error
	recordErr := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}

	if err := m.client.Err(); err != nil {
		recordErr(err)
	}

	// 1. Apply despawns first (including epoch resets and ClientWorld.Reset).
	for _, id := range m.pendingDespawns {
		if rec, ok := m.byNet[id]; ok {
			delete(m.byNet, id)
			delete(m.byECS, rec.entity)
			m.recsDirty = true
			if m.world.Alive(rec.entity) {
				m.world.Destroy(rec.entity)
			}
		}
	}
	m.pendingDespawns = m.pendingDespawns[:0]

	epoch, hasEpoch := m.client.Epoch()
	tick, hasLatest := m.client.LatestTick()
	if !hasLatest {
		// ClientWorld has no snapshots (initial state or after ClientWorld.Reset).
		m.resetEpochState()
		m.lastErr = firstErr
		return firstErr
	}

	if m.hasEpoch && (!hasEpoch || epoch != m.lastEpoch) {
		// Server epoch changed (restart/new match): reset tick timeline and clear any leftover entities.
		m.resetEpochState()
	}
	m.hasEpoch = hasEpoch
	m.lastEpoch = epoch

	if m.applied == 0 && len(m.pendingSpawns) == 0 && len(m.pendingOwnerChange) == 0 {
		m.lastErr = firstErr
		return firstErr
	}

	var ext int64
	if !m.hasTick {
		ext = int64(tick)
		m.hasTick = true
	} else {
		ext = m.lastExt + int64(int32(tick-m.lastTick))
	}
	m.lastTick = tick
	m.lastExt = ext

	// Fast steady-state path when there are no pending spawns: iterate cached sorted records directly.
	if len(m.pendingSpawns) == 0 {
		recs := m.ensureSortedRecs()
		for _, rec := range recs {
			id := rec.netID
			st, exists := m.client.Entity(id)
			if !exists {
				delete(m.pendingOwnerChange, id)
				continue
			}
			if err := checkFrameHeaderHash(st.Props, m.cfg.tableHash, m.schemaHash, id); err != nil {
				recordErr(err)
				continue
			}
			if err := decodeWireFrameInto(st.Props, &m.frameScratch, m.specs, m.specsByName, &m.seenEpoch, &m.curEpoch, false); err != nil {
				recordErr(fmt.Errorf("entity %d: %w", id, err))
				continue
			}
			ownerChanged := rec.lastOwner != st.Owner
			if len(m.pendingOwnerChange) > 0 {
				if m.pendingOwnerChange[id] {
					ownerChanged = true
					delete(m.pendingOwnerChange, id)
				}
			}
			if !m.world.Alive(rec.entity) {
				delete(m.byNet, id)
				delete(m.byECS, rec.entity)
				m.recsDirty = true
				continue
			}
			if rec.prediction != nil {
				if m.lostPredictionOwnership(id, rec.lastOwner, st.Owner, ownerChanged) {
					rec.dropPrediction()
				} else {
					rec.prediction.capturePreReconcile(m.world, rec.entity)
				}
			}
			if err := m.applyComponents(rec, st, &m.frameScratch, false, ownerChanged, tick, ext); err != nil {
				recordErr(err)
			} else if rec.prediction != nil {
				m.reconcilePredicted(rec)
			}
			rec.lastOwner = st.Owner
			if int32(m.frameScratch.correctionSeq-rec.lastCorrectionSeq) > 0 {
				rec.lastCorrectionSeq = m.frameScratch.correctionSeq
			}
		}
		m.lastErr = firstErr
		return firstErr
	}

	// Collect all live entity IDs to process in deterministic EntityID order:
	// newly spawned IDs plus currently mirrored IDs, reusing m.idsScratch.
	m.idsScratch = m.idsScratch[:0]
	for id := range m.byNet {
		m.idsScratch = append(m.idsScratch, id)
	}
	for id := range m.pendingSpawns {
		if _, exists := m.byNet[id]; !exists {
			m.idsScratch = append(m.idsScratch, id)
		}
	}
	slices.Sort(m.idsScratch)

	for _, id := range m.idsScratch {
		st, exists := m.client.Entity(id)
		if !exists {
			delete(m.pendingSpawns, id)
			delete(m.pendingOwnerChange, id)
			continue
		}

		if err := checkFrameHeaderHash(st.Props, m.cfg.tableHash, m.schemaHash, id); err != nil {
			delete(m.pendingSpawns, id)
			recordErr(err)
			continue
		}
		if err := decodeWireFrameInto(st.Props, &m.frameScratch, m.specs, m.specsByName, &m.seenEpoch, &m.curEpoch, false); err != nil {
			delete(m.pendingSpawns, id)
			recordErr(fmt.Errorf("entity %d: %w", id, err))
			continue
		}

		rec, mirrored := m.byNet[id]
		isNew := !mirrored
		if isNew {
			prefab, known := m.cfg.prefabs[st.Kind]
			if !known {
				delete(m.pendingSpawns, id)
				recordErr(fmt.Errorf("%w: kind %d (entity %d)", ErrUnknownKind, st.Kind, id))
				continue
			}
			e := prefab.Spawn(m.world)
			if e == entities.Zero {
				delete(m.pendingSpawns, id)
				recordErr(fmt.Errorf("%w: prefab %q returned zero entity", ErrInvalidConfig, prefab.Name()))
				continue
			}
			rec = m.newMirrorRecord(id, e, st, m.frameScratch.correctionSeq)
			if err := m.applyComponents(rec, st, &m.frameScratch, true, false, tick, ext); err != nil {
				if m.world.Alive(e) {
					m.world.Destroy(e)
				}
				delete(m.pendingSpawns, id)
				recordErr(err)
				continue
			}
			if m.frameScratch.hasSpawnData && m.onSpawnData != nil {
				if err := m.onSpawnData(st.Kind, e, id, slices.Clone(m.frameScratch.spawnData)); err != nil {
					if m.world.Alive(e) {
						m.world.Destroy(e)
					}
					delete(m.pendingSpawns, id)
					recordErr(err)
					continue
				}
			}
			delete(m.pendingSpawns, id)
			delete(m.pendingOwnerChange, id)
			if !m.world.Alive(e) {
				continue
			}
			m.byNet[id] = rec
			m.byECS[e] = id
			m.recsDirty = true
			continue
		}

		// Existing mirrored entity.
		ownerChanged := m.pendingOwnerChange[id] || rec.lastOwner != st.Owner
		delete(m.pendingOwnerChange, id)
		delete(m.pendingSpawns, id)
		if !m.world.Alive(rec.entity) {
			delete(m.byNet, id)
			delete(m.byECS, rec.entity)
			m.recsDirty = true
			continue
		}
		if rec.prediction != nil {
			if m.lostPredictionOwnership(id, rec.lastOwner, st.Owner, ownerChanged) {
				rec.dropPrediction()
			} else {
				rec.prediction.capturePreReconcile(m.world, rec.entity)
			}
		}
		if err := m.applyComponents(rec, st, &m.frameScratch, false, ownerChanged, tick, ext); err != nil {
			recordErr(err)
		} else if rec.prediction != nil {
			m.reconcilePredicted(rec)
		}
		rec.lastOwner = st.Owner
		if int32(m.frameScratch.correctionSeq-rec.lastCorrectionSeq) > 0 {
			rec.lastCorrectionSeq = m.frameScratch.correctionSeq
		}
	}

	m.lastErr = firstErr
	return firstErr
}

func (m *WorldMirror) ensureSortedRecs() []*mirrorRecord {
	if !m.recsDirty {
		return m.sortedRecs
	}
	m.sortedRecs = m.sortedRecs[:0]
	for _, rec := range m.byNet {
		m.sortedRecs = append(m.sortedRecs, rec)
	}
	slices.SortFunc(m.sortedRecs, func(a, b *mirrorRecord) int {
		if a.netID < b.netID {
			return -1
		}
		if a.netID > b.netID {
			return 1
		}
		return 0
	})
	m.recsDirty = false
	return m.sortedRecs
}

func (m *WorldMirror) resetEpochState() {
	if len(m.byNet) > 0 {
		m.idsScratch = m.idsScratch[:0]
		for id := range m.byNet {
			m.idsScratch = append(m.idsScratch, id)
		}
		slices.Sort(m.idsScratch)
		for _, id := range m.idsScratch {
			rec := m.byNet[id]
			delete(m.byNet, id)
			delete(m.byECS, rec.entity)
			if m.world.Alive(rec.entity) {
				m.world.Destroy(rec.entity)
			}
		}
	}
	m.sortedRecs = m.sortedRecs[:0]
	m.recsDirty = false
	clear(m.pendingOwnerChange)
	m.hasEpoch = false
	m.lastEpoch = 0
	m.hasTick = false
	m.lastTick = 0
	m.lastExt = 0
	m.nextInputSeq = 0
}

func (m *WorldMirror) applyRaw(rec *mirrorRecord, st netplay.EntityState, isNew, ownerChanged bool, tick uint32, ext int64) error {
	if err := decodeWireFrameInto(st.Props, &m.frameScratch, m.specs, m.specsByName, &m.seenEpoch, &m.curEpoch, false); err != nil {
		return err
	}
	return m.applyComponents(rec, st, &m.frameScratch, isNew, ownerChanged, tick, ext)
}

func (m *WorldMirror) applyComponents(rec *mirrorRecord, st netplay.EntityState, frame *wireFrame, isNew, ownerChanged bool, tick uint32, ext int64) error {
	locallyOwned := m.hasClientOwnedSpec && m.client.Owns(rec.netID)
	serverCorrected := int32(frame.correctionSeq-rec.lastCorrectionSeq) > 0
	isPredicted := rec.prediction != nil

	n := len(rec.samples)
	staleSample := n > 0 && ext < rec.samples[n-1].ext
	sameExt := n > 0 && rec.samples[n-1].ext == ext
	recordSample := !staleSample && len(rec.interpTracks) > 0
	prevHasSlot := n > 0
	var prevSlot uint8
	if prevHasSlot {
		prevSlot = rec.samples[n-1].slot
	}
	targetSlot := rec.freeSlot
	if recordSample {
		for _, tr := range rec.interpTracks {
			tr.clearSlot(targetSlot)
		}
	}

	anyInterpWritten := false
	for i := range frame.components {
		wc := &frame.components[i]
		spec := wc.spec
		if spec == nil {
			spec = m.specsByName[wc.name]
		}
		if spec == nil || spec.mode == Never {
			// Non-synced components stay local.
			continue
		}
		// Keep locally authored OwnerClient components on the owning peer unless this is
		// initial spawn, an ownership transition, or an authoritative server correction.
		if spec.owner == OwnerClient && locallyOwned && !isNew && !ownerChanged && !serverCorrected {
			continue
		}
		mc := &rec.compState[spec.ordinal]
		if wc.removed {
			spec.remove(m.world, rec.entity)
			if spec.interpIdx >= 0 {
				rec.interpTracks[spec.interpIdx].clearAll()
			}
			mc.valid = true
			mc.present = false
			mc.data = mc.data[:0]
			continue
		}
		if wc.binary != spec.binary {
			return fmt.Errorf("%w: component %q wire format mismatch (entity %d)", ErrMalformedPayload, spec.name, rec.netID)
		}

		sameBytes := !isNew && !ownerChanged && !serverCorrected && !isPredicted && mc.valid && mc.present && bytes.Equal(mc.data, wc.data)
		if spec.interpIdx >= 0 {
			tr := rec.interpTracks[spec.interpIdx]
			if sameBytes && prevHasSlot && tr.has(prevSlot) {
				if recordSample {
					tr.copyAndApply(targetSlot, prevSlot, m.world, rec.entity)
					anyInterpWritten = true
				} else {
					tr.apply(m.world, rec.entity, prevSlot)
				}
				continue
			}
			if err := tr.decodeAndApply(targetSlot, recordSample, wc.data, m.world, rec.entity); err != nil {
				return fmt.Errorf("worldsync: decode %q on entity %d: %w", spec.name, rec.netID, err)
			}
			mc.valid = true
			mc.present = true
			mc.data = append(mc.data[:0], wc.data...)
			if recordSample && tr.has(targetSlot) {
				anyInterpWritten = true
			}
			continue
		}
		if sameBytes {
			continue
		}
		if err := spec.decode(m.world, rec.entity, wc.data); err != nil {
			return fmt.Errorf("worldsync: decode %q on entity %d: %w", spec.name, rec.netID, err)
		}
		mc.valid = true
		mc.present = true
		mc.data = append(mc.data[:0], wc.data...)
	}

	if anyInterpWritten {
		switch {
		case sameExt:
			old := rec.samples[n-1].slot
			rec.samples[n-1].slot = targetSlot
			rec.freeSlot = old
		case n < maxInterpSnapshots:
			rec.samples = append(rec.samples, interpSampleMeta{
				tick: tick,
				ext:  ext,
				slot: targetSlot,
			})
			rec.freeSlot = rec.nextUnused
			rec.nextUnused++
		default:
			evicted := rec.samples[0].slot
			copy(rec.samples, rec.samples[1:])
			rec.samples[maxInterpSnapshots-1] = interpSampleMeta{
				tick: tick,
				ext:  ext,
				slot: targetSlot,
			}
			rec.freeSlot = evicted
		}
	}
	return nil
}

// Interpolate blends all interpolated synced components of mirrored entities at renderTick
// across buffered authoritative snapshots and writes the blended values into the client's
// entities.World. Client-owned components currently owned by this client and entities
// with active local client-side prediction are not overwritten.
//
// When InterpolationConfig.MaxExtrapolationTicks > 0, render ticks beyond the latest
// snapshot perform bounded dead-reckoning and smoothly converge when new snapshots arrive.
// Components registered with InterpolateHermite or WithHermite use cubic Hermite blending.
func (m *WorldMirror) Interpolate(renderTick float64) {
	m.interpolate(renderTick, m.interpCfg.Mode == netplay.SnapshotInterpolateHermite)
}

// InterpolateHermite blends all interpolated synced components of mirrored entities at
// renderTick using cubic Hermite splines (via WithHermite when supplied, or centered
// Catmull-Rom cubic Hermite over buffered samples for float scalars and 2D/3D/N-D float
// structs), with bounded extrapolation and smooth convergence when configured.
func (m *WorldMirror) InterpolateHermite(renderTick float64) {
	m.interpolate(renderTick, true)
}

// Publish encodes and sends all OwnerClient components for every mirrored entity currently
// owned by this client through ClientWorld.Publish. Returns how many entities were published.
func (m *WorldMirror) Publish() (int, error) {
	m.idsScratch = m.idsScratch[:0]
	for id := range m.byNet {
		if m.client.Owns(id) {
			m.idsScratch = append(m.idsScratch, id)
		}
	}
	slices.Sort(m.idsScratch)
	sent := 0
	for _, id := range m.idsScratch {
		if err := m.PublishEntity(id); err != nil {
			return sent, err
		}
		sent++
	}
	return sent, nil
}

// PublishEntity encodes and sends all OwnerClient components of netID from the client's
// entities.World to the server via ClientWorld.Publish. Returns ErrNotOwner if this client
// does not currently own netID.
func (m *WorldMirror) PublishEntity(netID netplay.EntityID) error {
	rec, ok := m.byNet[netID]
	if !ok || !m.world.Alive(rec.entity) || !m.client.Owns(netID) {
		return fmt.Errorf("%w: entity %d", ErrNotOwner, netID)
	}
	m.publishComps = m.publishComps[:0]
	m.compScratch = m.compScratch[:0]
	for _, spec := range m.specs {
		if spec.owner != OwnerClient || spec.mode == Never || spec.mode == OnSpawn {
			continue
		}
		data, present, err := spec.encodeAppend(m.singleCompScratch[:0], m.world, rec.entity)
		if err != nil {
			return fmt.Errorf("worldsync: encode owner component %q on entity %d: %w", spec.name, netID, err)
		}
		if !present {
			m.publishComps = append(m.publishComps, wireComponent{
				name:        spec.name,
				ordinal:     spec.ordinal,
				removed:     true,
				binary:      spec.binary,
				clientOwned: true,
			})
			continue
		}
		start := len(m.compScratch)
		m.compScratch = append(m.compScratch, data...)
		m.publishComps = append(m.publishComps, wireComponent{
			name:        spec.name,
			ordinal:     spec.ordinal,
			binary:      spec.binary,
			clientOwned: true,
			data:        m.compScratch[start:len(m.compScratch)],
		})
	}
	if len(m.publishComps) == 0 {
		return nil
	}
	rec.clientSeq++
	frameHash := m.cfg.tableHash
	if m.cfg.wireVersion == WireFormatV2 {
		frameHash = m.schemaHash
	}
	m.publishBuf = encodeWireFrameInto(m.publishBuf[:0], wireFrame{
		version:      m.cfg.wireVersion,
		tableHash:    frameHash,
		hasClientSeq: true,
		clientSeq:    rec.clientSeq,
		components:   m.publishComps,
	})
	st, ok := m.client.Entity(netID)
	if !ok {
		return fmt.Errorf("%w: entity %d", ErrNotOwner, netID)
	}
	st.Props = m.publishBuf
	if !m.client.Publish(netID, st) {
		return fmt.Errorf("%w: publish refused for entity %d", ErrNotOwner, netID)
	}
	return nil
}

// Close detaches callbacks installed on client and world.
func (m *WorldMirror) Close() {
	if m == nil {
		return
	}
	if m.unhookDestroy != nil {
		m.unhookDestroy()
		m.unhookDestroy = nil
	}
	if m.client == nil {
		return
	}
	m.client.OnSpawn = nil
	m.client.OnDespawn = nil
	m.client.OnOwnerChanged = nil
}
