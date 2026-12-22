package sceneformat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"path"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// StreamStateVersion is the schema version of StreamStateSnapshot.
const StreamStateVersion = 1

// StreamStateSnapshot is the plain-text YAML/JSON save state for a streamed
// scene: current data layer states plus per-object persistent state overrides
// keyed by stable object ID.
type StreamStateSnapshot struct {
	// Version is StreamStateVersion (1).
	Version int `yaml:"version" json:"version"`
	// DataLayers records each declared data layer's runtime state.
	DataLayers map[string]DataLayerState `yaml:"dataLayers,omitempty" json:"dataLayers,omitempty"`
	// Objects records per-object overrides (destroyed, moved, component fields, switches, vars) keyed by stable object ID.
	Objects map[string]save.ObjectState `yaml:"objects,omitempty" json:"objects,omitempty"`
}

// EncodeStreamStateYAML validates and encodes snap as deterministic 2-space YAML.
func EncodeStreamStateYAML(snap StreamStateSnapshot) ([]byte, error) {
	if snap.Version == 0 {
		snap.Version = StreamStateVersion
	}
	if err := validateStreamStateSnapshot(snap); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(&snap)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("sceneformat: encode stream state: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("sceneformat: encode stream state: %w", err)
	}
	return buf.Bytes(), nil
}

// ParseStreamStateYAML decodes and validates a StreamStateSnapshot YAML document,
// refusing unknown fields and trailing documents.
func ParseStreamStateYAML(data []byte) (StreamStateSnapshot, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return StreamStateSnapshot{}, errors.New("sceneformat: empty stream state document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var snap StreamStateSnapshot
	if err := dec.Decode(&snap); err != nil {
		return StreamStateSnapshot{}, fmt.Errorf("sceneformat: decode stream state: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return StreamStateSnapshot{}, &loaderr.Error{Line: trailingDocumentLine(data), Problem: "sceneformat: unexpected trailing YAML document in stream state"}
		}
		return StreamStateSnapshot{}, fmt.Errorf("sceneformat: decode stream state: %w", err)
	}
	if err := validateStreamStateSnapshot(snap); err != nil {
		return StreamStateSnapshot{}, err
	}
	yamlzero.Normalize(&snap)
	return snap, nil
}

// EncodeStreamStateJSON validates and encodes snap as deterministic indented JSON.
func EncodeStreamStateJSON(snap StreamStateSnapshot) ([]byte, error) {
	if snap.Version == 0 {
		snap.Version = StreamStateVersion
	}
	if err := validateStreamStateSnapshot(snap); err != nil {
		return nil, err
	}
	out, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("sceneformat: encode stream state json: %w", err)
	}
	return append(out, '\n'), nil
}

// ParseStreamStateJSON decodes and validates a StreamStateSnapshot JSON document,
// refusing unknown fields.
func ParseStreamStateJSON(data []byte) (StreamStateSnapshot, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return StreamStateSnapshot{}, errors.New("sceneformat: empty stream state json")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var snap StreamStateSnapshot
	if err := dec.Decode(&snap); err != nil {
		return StreamStateSnapshot{}, fmt.Errorf("sceneformat: decode stream state json: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return StreamStateSnapshot{}, errors.New("sceneformat: unexpected trailing JSON data in stream state")
		}
		return StreamStateSnapshot{}, fmt.Errorf("sceneformat: decode stream state json: %w", err)
	}
	if err := validateStreamStateSnapshot(snap); err != nil {
		return StreamStateSnapshot{}, err
	}
	return snap, nil
}

func validateStreamStateSnapshot(snap StreamStateSnapshot) error {
	if snap.Version != StreamStateVersion {
		return fmt.Errorf("sceneformat: unsupported stream state version %d (want %d)", snap.Version, StreamStateVersion)
	}
	for name, st := range snap.DataLayers {
		if name == "" {
			return errors.New("sceneformat: stream state contains an empty data layer name")
		}
		if !st.valid() {
			return fmt.Errorf("sceneformat: stream state data layer %q has invalid state %q", name, st)
		}
	}
	return nil
}

// StreamerConfig configures a runtime Streamer for a partitioned scene.
type StreamerConfig struct {
	// FS holds the generated partition manifest, always-loaded scene, and cell
	// fragments (as written by WritePartition). Either FS or Result is required.
	FS fs.FS
	// ManifestPath is the slash-separated path to the PartitionManifest inside FS.
	// Defaults to DefaultPartitionManifestFile ("partition.manifest.yaml").
	ManifestPath string
	// Result optionally provides an in-memory PartitionResult directly instead
	// of reading files from FS (handy for tests and runtime partitioning).
	Result *PartitionResult
	// Resolver resolves atlases, materials, tilemaps, particles, and skeletons
	// for the base scene and streamed cells.
	Resolver AssetResolver
	// World optionally spawns ECS entities for always-loaded and streamed objects.
	World *entities.World
	// Signals optionally wires scene connections and receives runtime events.
	// When nil and Components is non-nil, NewStreamer creates a Signals bound
	// to BuiltScene (or World when non-nil).
	Signals *Signals
	// Components optionally validates components and runs ComponentType.Spawn
	// factories for streamed objects.
	Components *ComponentRegistry
	// Scripts optionally binds gameplay script controllers (from ObjectDoc.Script or components.script) to the entities spawned into World for always-loaded and streamed objects; unloading an object unbinds its script.
	Scripts ScriptBinder
	// Persistence optionally provides an external save.Persistence store for
	// per-object state overrides surviving unload/reload. When nil, Streamer
	// maintains an internal store accessible via Snapshot/Restore and helper methods.
	Persistence *save.Persistence
	// ScenePath identifies this scene inside Persistence. Defaults to
	// Manifest.Source, or "partitioned" when empty.
	ScenePath string
	// Workers sets the number of background reader goroutines per grid via
	// world3d.ChunkStreamer. When 0, cell reads run synchronously inside Update
	// (deterministic for tests).
	Workers int
	// MaxReadsPerFrame caps how many background cell reads are started per
	// Update call across all grids. Values <= 0 allow unlimited reads per frame.
	MaxReadsPerFrame int
	// MaxInstancesPerFrame caps how many objects are instanced on the game
	// thread per Update call. A large cell exceeding this budget stages across
	// multiple frames and appears atomically when all of its objects are ready.
	// Values <= 0 allow unlimited instances per frame.
	MaxInstancesPerFrame int
	// OnCellLoaded is called on the Update goroutine after a cell commits atomically into BuiltScene.
	OnCellLoaded func(key CellKey, objectIDs []string)
	// OnCellUnloaded is called on the Update/Close goroutine after a cell unloads from BuiltScene.
	OnCellUnloaded func(key CellKey, objectIDs []string)
	// OnWarning is called on the game goroutine for non-fatal runtime warnings
	// (such as a cross-cell connection firing while its target object is unloaded).
	OnWarning func(msg string)
	// OnError is called on the Update goroutine when reading or instancing a cell fails. A cell whose read fails is read again on the next Update; a cell whose instancing fails stays out of BuiltScene until it unloads and loads again. Neither keeps Waiting true.
	OnError func(key CellKey, err error)
	// FloatingOrigin optionally rebases always-loaded and streamed partition
	// cell root objects into floating-origin local coordinates on commit and
	// keeps committed cells synchronized across origin shifts.
	FloatingOrigin *world3d.FloatingOrigin
}

type cellLoadPayload struct {
	key  CellKey
	file string
	doc  *SceneDoc
}

// CellError reports a failure of a Streamer on one cell: reading its fragment, building one of its objects, or adding them to BuiltScene. Key is the cell and File its fragment's slash-separated path, inside StreamerConfig.FS as the Streamer reads it, or as the manifest names it when the cells come from StreamerConfig.Result. Every error StreamerConfig.OnError receives is a *CellError, and so is an error SetDataLayer returns for an object of a loaded cell. A *FieldError it wraps, such as the one an object's *ObjectError carries for a sprite frame its atlas lacks, has a Path into the fragment File, which PartitionScene wrote, not into the scene it partitioned. Its message is Err's.
type CellError struct {
	Key  CellKey
	File string
	Err  error
}

// Error returns Err's message.
func (e *CellError) Error() string { return e.Err.Error() }

// Unwrap returns Err, so errors.Is and errors.As reach the underlying failure.
func (e *CellError) Unwrap() error { return e.Err }

// cellFile returns the path inside StreamerConfig.FS of the cell fragment the manifest names as relFile: relFile joined to the manifest's directory, which is empty for StreamerConfig.Result.
func (s *Streamer) cellFile(relFile string) string {
	if s.baseDir != "" {
		return path.Join(s.baseDir, relFile)
	}
	return relFile
}

// cellObjectPath returns a lookup of an object's document path in the cell fragment doc, so an object's build failure carries a *FieldError into the fragment.
func cellObjectPath(doc *SceneDoc) func(id string) []string {
	return func(id string) []string { return docObjectPath(doc, -1, id) }
}

type stagingCellObject struct {
	layerName string
	doc       ObjectDoc
	objCount  int
}

type stagingCell struct {
	key          CellKey
	file         string
	doc          *SceneDoc
	pendingObjs  []stagingCellObject
	nextIdx      int
	staged       []*stagedObject
	expectedLive map[string]struct{}
	getters      *assetGetters
}

type committedCell struct {
	key           CellKey
	file          string
	doc           *SceneDoc
	origByID      map[string]*ObjectDoc
	parentByID    map[string]string
	layerByID     map[string]string
	layerByTopID  map[string]string
	topOrder      []string
	allOrder      []string
	liveIDs       map[string]struct{}
	appliedOrigin world3d.WorldPos64
}

type gridStream struct {
	grid     PartitionGrid
	files    map[CellCoord]string
	streamer *world3d.ChunkStreamer[*cellLoadPayload]
}

type externalConnTrack struct {
	conn       ConnectionDoc
	bound      bool
	warnCancel func()
}

// Streamer streams partitioned scene cells around any number of StreamingSources,
// loading cell fragments in the background via world3d.ChunkStreamer, instancing
// them across frames within per-frame read and instance budgets, committing each
// cell atomically when ready, managing data layers, persisting changed object
// state across unload/reload, and safely skipping cross-cell connections whose
// target is unloaded with a warning.
type Streamer struct {
	cfg       StreamerConfig
	manifest  *PartitionManifest
	baseDir   string
	scene     *BuiltScene
	signals   *Signals
	world     *entities.World
	compReg   *ComponentRegistry
	scripts   ScriptBinder
	persist   *save.Persistence
	scenePath string

	grids            []*gridStream
	cellEntries      map[CellKey]PartitionCellEntry
	staging          map[CellKey]*stagingCell
	committed        map[CellKey]*committedCell
	failed           map[CellKey]struct{}
	alwaysOrigByID   map[string]*ObjectDoc
	alwaysParentByID map[string]string
	alwaysLayerByID  map[string]string
	extConns         []*externalConnTrack

	lastSources []StreamingSource
	waitCells   []CellKey

	floatingOrigin      *world3d.FloatingOrigin
	originOffset        world3d.WorldPos64
	alwaysAppliedOrigin world3d.WorldPos64

	mu     sync.Mutex
	closed bool
}

// NewStreamer constructs a Streamer from cfg, builds the always-loaded scene
// fragment (applying any persisted overrides and initial data-layer states),
// and starts background ChunkStreamer workers when cfg.Workers > 0. Call Close
// when finished to capture state, stop workers, and unload remaining cells.
func NewStreamer(cfg StreamerConfig) (*Streamer, error) {
	if cfg.Result == nil && cfg.FS == nil {
		return nil, errors.New("sceneformat: streamer requires FS or Result")
	}

	var (
		manifest  *PartitionManifest
		alwaysDoc *SceneDoc
		baseDir   string
	)
	if cfg.Result != nil {
		if cfg.Result.Manifest == nil {
			return nil, errors.New("sceneformat: streamer Result has nil Manifest")
		}
		if err := validatePartitionManifest(cfg.Result.Manifest); err != nil {
			return nil, err
		}
		manifest = cfg.Result.Manifest
		if cfg.Result.AlwaysLoaded != nil {
			alwaysDoc = cfg.Result.AlwaysLoaded.Clone()
		}
	} else {
		mpath := cfg.ManifestPath
		if mpath == "" {
			mpath = DefaultPartitionManifestFile
		}
		raw, err := fs.ReadFile(cfg.FS, mpath)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: read partition manifest %q: %w", mpath, err)
		}
		m, err := ParsePartitionManifest(raw)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: parse partition manifest %q: %w", mpath, err)
		}
		manifest = m
		baseDir = path.Dir(mpath)
		if baseDir == "." {
			baseDir = ""
		}
		if manifest.AlwaysLoaded != "" {
			apath := manifest.AlwaysLoaded
			if baseDir != "" {
				apath = path.Join(baseDir, apath)
			}
			adata, err := fs.ReadFile(cfg.FS, apath)
			if err != nil {
				return nil, fmt.Errorf("sceneformat: read always-loaded scene %q: %w", apath, err)
			}
			adoc, err := ParseWith(adata, ParseOptions{File: apath})
			if err != nil {
				return nil, err
			}
			alwaysDoc = adoc
		}
	}

	if alwaysDoc == nil {
		alwaysDoc = &SceneDoc{
			Version:    manifest.SceneVersion,
			Partition:  manifest.Partition.Clone(),
			DataLayers: cloneDataLayers(manifest.DataLayers),
		}
	}

	persist := cfg.Persistence
	if persist == nil {
		persist = save.NewPersistence()
	}
	scenePath := cfg.ScenePath
	if scenePath == "" {
		scenePath = manifest.Source
	}
	if scenePath == "" {
		scenePath = "partitioned"
	}

	// Keep original always-loaded object docs for state diffing before applying persisted overrides.
	alwaysOrig := make(map[string]*ObjectDoc)
	alwaysParent := make(map[string]string)
	alwaysLayer := make(map[string]string)
	origClone := alwaysDoc.Clone()
	for li := range origClone.Layers {
		layerName := origClone.Layers[li].Name
		WalkObjects(origClone.Layers[li].Objects, func(o, parent *ObjectDoc) bool {
			alwaysOrig[o.ID] = o
			alwaysLayer[o.ID] = layerName
			if parent != nil {
				alwaysParent[o.ID] = parent.ID
			}
			return true
		})
	}

	var initialOrigin world3d.WorldPos64
	if cfg.FloatingOrigin != nil && validWorldPos64(cfg.FloatingOrigin.Origin) {
		initialOrigin = cfg.FloatingOrigin.Origin
	}

	effectiveAlways := ApplyPersistence(alwaysDoc, persist, scenePath)
	if initialOrigin != (world3d.WorldPos64{}) {
		for li := range effectiveAlways.Layers {
			if effectiveAlways.Layers[li].EffectiveSpace() != SpaceWorld {
				continue
			}
			for oi := range effectiveAlways.Layers[li].Objects {
				rebaseObjectDocFromOrigin(&effectiveAlways.Layers[li].Objects[oi], initialOrigin)
			}
		}
	}
	built, err := buildScene(effectiveAlways, cfg.Resolver, persist, scenePath)
	if err != nil {
		return nil, fmt.Errorf("sceneformat: build always-loaded scene: %w", err)
	}

	world := cfg.World
	compReg := cfg.Components
	sig := cfg.Signals
	if sig != nil {
		if world == nil && sig.world != nil {
			world = sig.world
		}
		if compReg == nil && sig.reg != nil {
			compReg = sig.reg
		}
	}
	if world != nil {
		spawned, err := SpawnEntitiesWith(built.Doc, world, SpawnOptions{Components: compReg, Scripts: cfg.Scripts})
		if err != nil {
			return nil, fmt.Errorf("sceneformat: spawn always-loaded entities: %w", err)
		}
		for id, e := range spawned {
			if bo := built.Objects[id]; bo != nil {
				bo.world = world
				bo.entity = e
				if cfg.Scripts != nil {
					if _, hasScript, _ := ExtractScript(bo.Doc); hasScript {
						bo.scripts = cfg.Scripts
					}
				}
			}
			if built.entityByObj == nil {
				built.entityByObj = make(map[string]entities.Entity)
			}
			built.entityByObj[id] = e
		}
		if sig == nil && compReg != nil {
			sig, err = Connect(built.Doc, compReg, built)
			if err != nil {
				return nil, fmt.Errorf("sceneformat: connect always-loaded signals: %w", err)
			}
			sig.world = world
			sig.entityOf = make(map[string]entities.Entity, len(spawned))
			sig.objectOf = make(map[entities.Entity]string, len(spawned))
			for id, e := range spawned {
				sig.entityOf[id] = e
				sig.objectOf[e] = id
			}
		}
	} else if sig == nil && compReg != nil {
		sig, err = Connect(built.Doc, compReg, built)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: connect always-loaded signals: %w", err)
		}
	}
	if sig != nil {
		built.trackSignals(sig)
		if built.Signals == nil {
			built.Signals = sig
		}
		if built.ScreenSignals == nil {
			built.ScreenSignals = sig
		}
	}

	st := &Streamer{
		cfg:                 cfg,
		manifest:            manifest,
		baseDir:             baseDir,
		scene:               built,
		signals:             sig,
		world:               world,
		compReg:             compReg,
		scripts:             cfg.Scripts,
		persist:             persist,
		scenePath:           scenePath,
		cellEntries:         make(map[CellKey]PartitionCellEntry, len(manifest.Cells)),
		staging:             make(map[CellKey]*stagingCell),
		committed:           make(map[CellKey]*committedCell),
		failed:              make(map[CellKey]struct{}),
		alwaysOrigByID:      alwaysOrig,
		alwaysParentByID:    alwaysParent,
		alwaysLayerByID:     alwaysLayer,
		floatingOrigin:      cfg.FloatingOrigin,
		originOffset:        initialOrigin,
		alwaysAppliedOrigin: initialOrigin,
	}

	// Index manifest cells per grid.
	filesByGrid := make(map[string]map[CellCoord]string)
	for _, entry := range manifest.Cells {
		key := entry.Key()
		st.cellEntries[key] = entry
		if filesByGrid[entry.Grid] == nil {
			filesByGrid[entry.Grid] = make(map[CellCoord]string)
		}
		filesByGrid[entry.Grid][key.Coord] = entry.File
	}

	// Prepare external (cross-cell) connection trackers.
	for _, c := range manifest.ExternalConnections {
		st.extConns = append(st.extConns, &externalConnTrack{conn: cloneConnection(c)})
	}
	st.reconcileExternalConnections()

	// Construct one world3d.ChunkStreamer per grid level.
	allGrids := manifest.Partition.AllGrids()
	st.grids = make([]*gridStream, 0, len(allGrids))
	for _, g := range allGrids {
		gFiles := filesByGrid[g.Name]
		gridName := g.Name
		gs := &gridStream{
			grid:  g,
			files: gFiles,
		}
		gs.streamer = world3d.NewChunkStreamer(world3d.ChunkStreamerConfig[*cellLoadPayload]{
			ChunkSize:    g.CellSize,
			LoadRadius:   g.LoadRadius,
			UnloadRadius: g.UnloadRadius,
			Workers:      cfg.Workers,
			Filter: func(coord world3d.ChunkCoord) bool {
				_, ok := gFiles[CellCoord{X: int(coord.X), Y: int(coord.Z)}]
				return ok
			},
			Loader: func(ctx context.Context, coord world3d.ChunkCoord) (*cellLoadPayload, error) {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				ck := CellKey{Grid: gridName, Coord: CellCoord{X: int(coord.X), Y: int(coord.Z)}}
				doc, err := st.readCellDoc(ctx, ck, gFiles[ck.Coord])
				if err != nil {
					return nil, err
				}
				return &cellLoadPayload{key: ck, file: st.cellFile(gFiles[ck.Coord]), doc: doc}, nil
			},
			OnLoad: func(_ world3d.ChunkCoord, payload *cellLoadPayload) {
				if payload != nil {
					st.enqueueStaging(payload)
				}
			},
			OnUnload: func(coord world3d.ChunkCoord, _ *cellLoadPayload) {
				ck := CellKey{Grid: gridName, Coord: CellCoord{X: int(coord.X), Y: int(coord.Z)}}
				st.unloadCell(ck)
			},
			OnError: func(coord world3d.ChunkCoord, err error) {
				ck := CellKey{Grid: gridName, Coord: CellCoord{X: int(coord.X), Y: int(coord.Z)}}
				st.failed[ck] = struct{}{}
				if st.cfg.OnError != nil {
					st.cfg.OnError(ck, &CellError{Key: ck, File: st.cellFile(gFiles[ck.Coord]), Err: err})
				}
			},
		})
		st.grids = append(st.grids, gs)
	}

	// Hook BuiltScene.SetDataLayer so toggling a data layer reconciles all committed cells too.
	built.dataLayerHooks = append(built.dataLayerHooks, st.reconcileCellsDataLayers)
	return st, nil
}

// Scene returns the live BuiltScene managed by s.
func (s *Streamer) Scene() *BuiltScene {
	if s == nil {
		return nil
	}
	return s.scene
}

// Signals returns the Signals bound to s, if any.
func (s *Streamer) Signals() *Signals {
	if s == nil {
		return nil
	}
	return s.signals
}

// Manifest returns the PartitionManifest driving s.
func (s *Streamer) Manifest() *PartitionManifest {
	if s == nil {
		return nil
	}
	return s.manifest
}

// SetFloatingOrigin attaches or detaches a world3d.FloatingOrigin on s.
// When origin is non-nil and its current Origin differs from s's cumulative
// rebase offset, already-committed world-space cell roots and always-loaded
// root objects are shifted immediately so all live world-space objects share
// origin's local frame.
//
// When a FloatingOrigin is attached, Update also automatically synchronizes
// with origin.Origin before committing cells. Call ShiftOrigin(shift)
// immediately after FloatingOrigin.Update (before Streamer.Update) rather than
// after Streamer.Update, or let Streamer.Update perform the sync on its own.
func (s *Streamer) SetFloatingOrigin(origin *world3d.FloatingOrigin) {
	if s == nil {
		return
	}
	s.floatingOrigin = origin
	if origin != nil {
		s.syncFloatingOrigin()
	}
}

// FloatingOrigin returns the world3d.FloatingOrigin attached to s, or nil.
func (s *Streamer) FloatingOrigin() *world3d.FloatingOrigin {
	if s == nil {
		return nil
	}
	return s.floatingOrigin
}

// ShiftOrigin translates all currently committed world-space partition cell
// root objects, always-loaded world-space root objects, always-loaded data
// layer blueprints/overrides, and associated Lights2D lights/occluders in
// s.Scene() by delta (additive shift: newPos = oldPos + delta), leaving
// SpaceScreen (HUD/UI) layers untouched. It also updates s's cumulative
// floating-origin offset so subsequently committed or reloaded cells spawn in
// the same rebased frame without double-shifting.
//
// Call ShiftOrigin(shift) immediately after FloatingOrigin.Update (before
// Streamer.Update) so Update does not auto-sync the same shift first. Zero or
// non-finite deltas are ignored.
func (s *Streamer) ShiftOrigin(delta math3d.Vec3) {
	if s == nil || s.scene == nil || delta == (math3d.Vec3{}) || !delta.IsFinite() {
		return
	}
	step := world3d.WorldPos64{X: float64(delta.X), Y: float64(delta.Y), Z: float64(delta.Z)}
	nextOrigin := s.originOffset.Sub(step)
	nextAlways := s.alwaysAppliedOrigin.Sub(step)
	s.shiftAllWorldObjects(s.alwaysAppliedOrigin, nextAlways, func(cc *committedCell) world3d.WorldPos64 {
		return cc.appliedOrigin.Sub(step)
	})
	s.originOffset = nextOrigin
	s.alwaysAppliedOrigin = nextAlways
}

func validWorldPos64(p world3d.WorldPos64) bool {
	return !math.IsNaN(p.X) && !math.IsInf(p.X, 0) &&
		!math.IsNaN(p.Y) && !math.IsInf(p.Y, 0) &&
		!math.IsNaN(p.Z) && !math.IsInf(p.Z, 0)
}

func (s *Streamer) isWorldSpaceLayer(layerName string) bool {
	if s == nil || s.scene == nil {
		return true
	}
	if bl := s.scene.Layer(layerName); bl != nil {
		return bl.Space == SpaceWorld
	}
	return true
}

func rebaseObjectDocFromOrigin(o *ObjectDoc, origin world3d.WorldPos64) {
	if o == nil || origin == (world3d.WorldPos64{}) {
		return
	}
	o.X = float32(float64(o.X) - origin.X)
	o.Y = float32(float64(o.Y) - origin.Y)
	o.PosZ = float32(float64(o.PosZ) - origin.Z)
}

func translateLights2DOccluders(occs []lights2d.Occluder, dx, dy float32) {
	if dx == 0 && dy == 0 {
		return
	}
	pdx, pdy := core.Points(dx), core.Points(dy)
	for i := range occs {
		for vi := range occs[i].Vertices {
			occs[i].Vertices[vi].X += pdx
			occs[i].Vertices[vi].Y += pdy
		}
		for si := range occs[i].Segments {
			occs[i].Segments[si].A.X += pdx
			occs[i].Segments[si].A.Y += pdy
			occs[i].Segments[si].B.X += pdx
			occs[i].Segments[si].B.Y += pdy
		}
	}
}

func (s *Streamer) canonicalWorldPos(id string, orig *ObjectDoc) (x, y, z float64, ok bool) {
	if orig == nil {
		return 0, 0, 0, false
	}
	x, y, z = float64(orig.X), float64(orig.Y), float64(orig.PosZ)
	if s.persist != nil {
		if st, found := s.persist.Object(s.scenePath, id); found {
			if st.X != nil {
				x = float64(*st.X)
			}
			if st.Y != nil {
				y = float64(*st.Y)
			}
			if st.PosZ != nil {
				z = float64(*st.PosZ)
			}
		}
	}
	return x, y, z, true
}

func (s *Streamer) syncFloatingOrigin() {
	if s == nil || s.floatingOrigin == nil {
		return
	}
	target := s.floatingOrigin.Origin
	if target == s.originOffset || !validWorldPos64(target) {
		return
	}
	s.shiftAllWorldObjects(s.alwaysAppliedOrigin, target, func(*committedCell) world3d.WorldPos64 {
		return target
	})
	s.originOffset = target
	s.alwaysAppliedOrigin = target
}

func (s *Streamer) shiftAllWorldObjects(prevAlways, nextAlways world3d.WorldPos64, nextCellOrigin func(*committedCell) world3d.WorldPos64) {
	if s == nil || s.scene == nil {
		return
	}
	var occShiftByID map[string][2]float32
	if s.scene.Lights2D != nil && len(s.scene.occluderOwner) > 0 {
		occShiftByID = make(map[string][2]float32)
	}

	// 1. Shift live always-loaded top-level world-space objects.
	for id, orig := range s.alwaysOrigByID {
		if s.alwaysParentByID[id] != "" || !s.isWorldSpaceLayer(s.alwaysLayerByID[id]) {
			continue
		}
		s.shiftLiveTopObject(id, orig, prevAlways, nextAlways, occShiftByID)
	}

	// 2. Keep always-loaded BuiltScene dataLayerBlueprints and dataLayerOverrides
	// synchronized with nextAlways so unloaded/reloaded always-loaded objects spawn
	// at exact rebased coordinates without drift.
	alwaysDiff := prevAlways.Sub(nextAlways)
	for i := range s.scene.dataLayerBlueprints {
		bp := &s.scene.dataLayerBlueprints[i]
		if bp.parentID != "" || !s.isWorldSpaceLayer(bp.layer) {
			continue
		}
		if orig := s.alwaysOrigByID[bp.doc.ID]; orig != nil {
			canonX, canonY, canonZ, _ := s.canonicalWorldPos(bp.doc.ID, orig)
			bp.doc.X = float32(canonX - nextAlways.X)
			bp.doc.Y = float32(canonY - nextAlways.Y)
			bp.doc.PosZ = float32(canonZ - nextAlways.Z)
		} else {
			bp.doc.X = float32(float64(bp.doc.X) + alwaysDiff.X)
			bp.doc.Y = float32(float64(bp.doc.Y) + alwaysDiff.Y)
			bp.doc.PosZ = float32(float64(bp.doc.PosZ) + alwaysDiff.Z)
		}
	}
	if len(s.scene.dataLayerOverrides) > 0 && alwaysDiff != (world3d.WorldPos64{}) {
		for id, st := range s.scene.dataLayerOverrides {
			if _, isAlways := s.alwaysOrigByID[id]; !isAlways {
				continue
			}
			if s.alwaysParentByID[id] != "" || !s.isWorldSpaceLayer(s.alwaysLayerByID[id]) {
				continue
			}
			updated := false
			if st.X != nil {
				v := float32(float64(*st.X) + alwaysDiff.X)
				st.X = &v
				updated = true
			}
			if st.Y != nil {
				v := float32(float64(*st.Y) + alwaysDiff.Y)
				st.Y = &v
				updated = true
			}
			if st.PosZ != nil {
				v := float32(float64(*st.PosZ) + alwaysDiff.Z)
				st.PosZ = &v
				updated = true
			}
			if updated {
				s.scene.dataLayerOverrides[id] = st
			}
		}
	}

	// 3. Shift committed partition cell top-level world-space objects.
	for _, cc := range s.committed {
		if cc == nil {
			continue
		}
		prevCC := cc.appliedOrigin
		nextCC := nextCellOrigin(cc)
		for _, topID := range cc.topOrder {
			if !s.isWorldSpaceLayer(cc.layerByTopID[topID]) {
				continue
			}
			s.shiftLiveTopObject(topID, cc.origByID[topID], prevCC, nextCC, occShiftByID)
		}
		cc.appliedOrigin = nextCC
	}

	// 4. Translate registered Lights2D occluders owned by any shifted object subtree in one O(N) pass.
	if len(occShiftByID) > 0 && s.scene.Lights2D != nil {
		limit := min(len(s.scene.occluderOwner), len(s.scene.Lights2D.Occluders))
		for i := range limit {
			if d, ok := occShiftByID[s.scene.occluderOwner[i]]; ok {
				translateLights2DOccluders(s.scene.Lights2D.Occluders[i:i+1], d[0], d[1])
			}
		}
	}
}

func (s *Streamer) shiftLiveTopObject(id string, orig *ObjectDoc, prevOrigin, nextOrigin world3d.WorldPos64, occShiftByID map[string][2]float32) {
	bo := s.scene.Objects[id]
	if bo.isDead() || bo.Doc == nil {
		return
	}
	diff := prevOrigin.Sub(nextOrigin)
	if diff == (world3d.WorldPos64{}) {
		return
	}
	dxFallback := float32(diff.X)
	dyFallback := float32(diff.Y)
	dzFallback := float32(diff.Z)

	oldX, oldY := bo.Doc.X, bo.Doc.Y
	canonX, canonY, canonZ, hasCanon := s.canonicalWorldPos(id, orig)
	if hasCanon {
		expX := float32(canonX - prevOrigin.X)
		expY := float32(canonY - prevOrigin.Y)
		expZ := float32(canonZ - prevOrigin.Z)
		if bo.Doc.X == expX {
			bo.Doc.X = float32(canonX - nextOrigin.X)
		} else {
			bo.Doc.X += dxFallback
		}
		if bo.Doc.Y == expY {
			bo.Doc.Y = float32(canonY - nextOrigin.Y)
		} else {
			bo.Doc.Y += dyFallback
		}
		if bo.Doc.PosZ == expZ {
			bo.Doc.PosZ = float32(canonZ - nextOrigin.Z)
		} else {
			bo.Doc.PosZ += dzFallback
		}
	} else {
		bo.Doc.X += dxFallback
		bo.Doc.Y += dyFallback
		bo.Doc.PosZ += dzFallback
	}
	bo.Sync()

	appliedDX := bo.Doc.X - oldX
	appliedDY := bo.Doc.Y - oldY
	if s.world != nil && bo.entity != entities.Zero && s.world.Alive(bo.entity) {
		if tr, ok := entities.Get[entities.Transform2D](s.world, bo.entity); ok && tr != nil {
			next := *tr
			if hasCanon {
				expX := float32(canonX - prevOrigin.X)
				expY := float32(canonY - prevOrigin.Y)
				if next.X == expX {
					next.X = float32(canonX - nextOrigin.X)
				} else {
					next.X += dxFallback
				}
				if next.Y == expY {
					next.Y = float32(canonY - nextOrigin.Y)
				} else {
					next.Y += dyFallback
				}
			} else {
				next.X += dxFallback
				next.Y += dyFallback
			}
			s.world.Hierarchy2D().SetLocal(bo.entity, next)
		}
	}
	if s.scene.Lights2D != nil && (appliedDX != 0 || appliedDY != 0) {
		var shiftSubtreeLights func(cur *BuiltObject)
		shiftSubtreeLights = func(cur *BuiltObject) {
			if cur.isDead() {
				return
			}
			if l := s.scene.lightByObj[cur.ID]; l != nil {
				l.X += appliedDX
				l.Y += appliedDY
			}
			if occShiftByID != nil {
				occShiftByID[cur.ID] = [2]float32{appliedDX, appliedDY}
			}
			for _, child := range cur.Children {
				shiftSubtreeLights(child)
			}
		}
		shiftSubtreeLights(bo)
	}
}

func (s *Streamer) appliedOriginForObject(id string) world3d.WorldPos64 {
	if _, ok := s.alwaysOrigByID[id]; ok {
		if s.alwaysParentByID[id] == "" && s.isWorldSpaceLayer(s.alwaysLayerByID[id]) {
			return s.alwaysAppliedOrigin
		}
		return world3d.WorldPos64{}
	}
	for _, cc := range s.committed {
		if cc == nil {
			continue
		}
		if _, ok := cc.origByID[id]; ok {
			if cc.parentByID[id] == "" && s.isWorldSpaceLayer(cc.layerByID[id]) {
				return cc.appliedOrigin
			}
			return world3d.WorldPos64{}
		}
	}
	return world3d.WorldPos64{}
}

// SetDataLayer sets the runtime state of declared data layer name on s.Scene()
// and updates both always-loaded objects and all currently loaded cells.
func (s *Streamer) SetDataLayer(name string, state DataLayerState) error {
	if s == nil || s.scene == nil {
		return errors.New("sceneformat: set data layer on nil Streamer")
	}
	return s.scene.SetDataLayer(name, state)
}

// Update advances cell streaming around sources:
//  1. Advances each grid's background ChunkStreamer in priority/distance/coord
//     order, unloading cells outside UnloadRadius of every source and capping
//     new background reads to MaxReadsPerFrame across all grids.
//  2. Stages up to MaxInstancesPerFrame objects on the game thread across
//     completed cells in deterministic priority/distance/grid/coord order,
//     committing each cell atomically into BuiltScene once all of its eligible
//     objects finish staging.
//  3. Updates PendingWaitCells for any Wait: true source whose cell is still loading.
//
// When a world3d.FloatingOrigin is attached, Update automatically synchronizes
// already-committed and newly committed world-space objects with its Origin.
// If calling ShiftOrigin(shift) explicitly after FloatingOrigin.Update, call it
// before Update rather than after Update.
func (s *Streamer) Update(sources []StreamingSource) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	s.syncFloatingOrigin()

	s.lastSources = slices.Clone(sources)
	plane := s.manifest.Partition.EffectivePlane()

	chunkSources := make([]world3d.ChunkSource, 0, len(sources))
	for _, src := range sources {
		sx, sy := src.planeCoords(plane)
		if !finite(sx, sy) {
			continue
		}
		chunkSources = append(chunkSources, world3d.ChunkSource{
			Pos:         world3d.WorldPos64{X: sx, Z: sy},
			RadiusScale: src.RadiusScale,
			Priority:    src.Priority,
		})
	}

	// 1. Advance background ChunkStreamers with shared MaxReadsPerFrame budget.
	readCap := s.cfg.MaxReadsPerFrame
	readsRemaining := readCap
	for _, gs := range s.grids {
		budget := -1
		if readCap > 0 {
			budget = max(0, readsRemaining)
		}
		started := gs.streamer.UpdateSourcesWithBudget(chunkSources, budget)
		if readCap > 0 {
			readsRemaining -= started
		}
	}

	// 2. Step game-thread object instancing budget across staged cells.
	s.stepStaging(sources)

	// 3. Recompute waiting cells for Wait: true sources.
	s.recomputeWaiting(sources)
}

// Waiting reports whether any StreamingSource with Wait: true is currently positioned in a manifest cell that has not yet finished loading and committing. A cell that failed to load or instance (see StreamerConfig.OnError) does not count, so a broken cell cannot stall a game that waits on it.
func (s *Streamer) Waiting() bool {
	if s == nil {
		return false
	}
	return len(s.waitCells) > 0
}

// PendingWaitCells returns the sorted list of manifest cells containing a
// Wait: true source that are still loading or staging.
func (s *Streamer) PendingWaitCells() []CellKey {
	if s == nil || len(s.waitCells) == 0 {
		return nil
	}
	return slices.Clone(s.waitCells)
}

// LoadedCells returns the sorted list of cells currently committed into BuiltScene.
func (s *Streamer) LoadedCells() []CellKey {
	if s == nil || len(s.committed) == 0 {
		return nil
	}
	out := make([]CellKey, 0, len(s.committed))
	for k := range s.committed {
		out = append(out, k)
	}
	slices.SortFunc(out, compareCellKey)
	return out
}

// StagingCells returns the sorted list of cells currently being instanced across frames.
func (s *Streamer) StagingCells() []CellKey {
	if s == nil || len(s.staging) == 0 {
		return nil
	}
	out := make([]CellKey, 0, len(s.staging))
	for k := range s.staging {
		out = append(out, k)
	}
	slices.SortFunc(out, compareCellKey)
	return out
}

// SetObjectState records a persistent state override for object id.
func (s *Streamer) SetObjectState(id string, st save.ObjectState) {
	if s == nil || s.persist == nil || id == "" {
		return
	}
	s.persist.SetObject(s.scenePath, id, st)
}

// ObjectState returns the persisted state override for object id.
func (s *Streamer) ObjectState(id string) (save.ObjectState, bool) {
	if s == nil || s.persist == nil || id == "" {
		return save.ObjectState{}, false
	}
	return s.persist.Object(s.scenePath, id)
}

// SetComponentField records a persistent component field override for object id
// and updates the live BuiltObject if currently loaded.
func (s *Streamer) SetComponentField(id, component, field string, value any) {
	if s == nil || id == "" || component == "" || field == "" {
		return
	}
	s.persist.SetComponentField(s.scenePath, id, component, field, value)
	if s.scene != nil {
		if bo := s.scene.Objects[id]; !bo.isDead() && bo.Doc != nil {
			if bo.Doc.Components == nil {
				bo.Doc.Components = make(map[string]any)
			}
			m, _ := bo.Doc.Components[component].(map[string]any)
			if m == nil {
				m = make(map[string]any)
				bo.Doc.Components[component] = m
			}
			m[field] = cloneAny(value)
		}
	}
}

// SetSwitch records a per-object boolean self switch for object id.
func (s *Streamer) SetSwitch(id, key string, value bool) {
	if s == nil || s.persist == nil || id == "" {
		return
	}
	s.persist.SetSwitch(s.scenePath, id, key, value)
}

// Switch returns the boolean self switch value for object id.
func (s *Streamer) Switch(id, key string) bool {
	if s == nil || s.persist == nil || id == "" {
		return false
	}
	return s.persist.Switch(s.scenePath, id, key)
}

// MarkDestroyed records object id as destroyed so it does not respawn when its
// cell reloads, and frees it from BuiltScene if currently loaded.
func (s *Streamer) MarkDestroyed(id string) {
	if s == nil || id == "" {
		return
	}
	s.persist.MarkDestroyed(s.scenePath, id)
	if s.scene != nil {
		s.scene.Free(id)
	}
}

// CaptureState captures any runtime changes (moved transforms, modified
// component fields, freed/destroyed objects) from all currently loaded objects
// into the persistence store.
func (s *Streamer) CaptureState() {
	if s == nil || s.scene == nil || s.persist == nil {
		return
	}
	for id, orig := range s.alwaysOrigByID {
		eff := s.effectiveOrigObjectState(id, s.alwaysOrigByID, s.alwaysParentByID)
		var origin world3d.WorldPos64
		if s.alwaysParentByID[id] == "" && s.isWorldSpaceLayer(s.alwaysLayerByID[id]) {
			origin = s.alwaysAppliedOrigin
		}
		s.captureLiveObject(id, orig, true, eff, origin)
	}
	for _, cc := range s.committed {
		s.captureCellState(cc)
	}
}

// Snapshot captures all current runtime changes and returns a deterministic
// StreamStateSnapshot suitable for saving to YAML or JSON.
func (s *Streamer) Snapshot() StreamStateSnapshot {
	if s == nil {
		return StreamStateSnapshot{Version: StreamStateVersion}
	}
	s.CaptureState()
	snap := StreamStateSnapshot{
		Version:    StreamStateVersion,
		DataLayers: s.scene.DataLayerStates(),
	}
	objs := s.persist.Scene(s.scenePath)
	if len(objs) > 0 {
		snap.Objects = objs
	}
	return snap
}

// Restore applies snap's data layer states and per-object state overrides onto
// s, updating currently loaded objects and any cells loaded subsequently.
func (s *Streamer) Restore(snap StreamStateSnapshot) error {
	if s == nil || s.scene == nil {
		return errors.New("sceneformat: restore on nil Streamer")
	}
	if err := validateStreamStateSnapshot(snap); err != nil {
		return err
	}
	// Validate data layer declarations before mutating persistence or live scene state.
	for _, name := range slices.Sorted(maps.Keys(snap.DataLayers)) {
		if _, ok := s.scene.dataLayerDecls[name]; !ok {
			return fmt.Errorf("sceneformat: unknown data layer %q", name)
		}
	}
	// Replace persisted state for this scene.
	s.persist.ClearScene(s.scenePath)
	for _, id := range slices.Sorted(maps.Keys(snap.Objects)) {
		s.persist.SetObject(s.scenePath, id, snap.Objects[id])
	}
	// Re-apply overrides onto currently live objects (destroying any marked Destroyed).
	for _, id := range slices.Sorted(maps.Keys(snap.Objects)) {
		st := snap.Objects[id]
		bo := s.scene.Objects[id]
		if bo.isDead() {
			continue
		}
		if st.Destroyed {
			s.scene.Free(id)
			continue
		}
		origin := s.appliedOriginForObject(id)
		if bo.Doc != nil {
			applyObjectStateToDoc(bo.Doc, st)
			if origin != (world3d.WorldPos64{}) {
				if st.X != nil {
					bo.Doc.X = float32(float64(bo.Doc.X) - origin.X)
				}
				if st.Y != nil {
					bo.Doc.Y = float32(float64(bo.Doc.Y) - origin.Y)
				}
				if st.PosZ != nil {
					bo.Doc.PosZ = float32(float64(bo.Doc.PosZ) - origin.Z)
				}
			}
			bo.Sync()
		}
		if s.world != nil && bo.entity != entities.Zero && s.world.Alive(bo.entity) {
			if st.X != nil || st.Y != nil || st.Rotation != nil {
				h := s.world.Hierarchy2D()
				var next entities.Transform2D
				if tr, ok := entities.Get[entities.Transform2D](s.world, bo.entity); ok && tr != nil {
					next = *tr
				}
				if st.X != nil {
					next.X = float32(float64(*st.X) - origin.X)
				}
				if st.Y != nil {
					next.Y = float32(float64(*st.Y) - origin.Y)
				}
				if st.Rotation != nil {
					next.Rotation = *st.Rotation
				}
				h.SetLocal(bo.entity, next)
			}
		}
	}
	if len(snap.DataLayers) > 0 {
		if err := s.scene.ApplyDataLayerStates(snap.DataLayers); err != nil {
			return err
		}
	}
	s.reconcileExternalConnections()
	return nil
}

// Close captures current state, cancels all background loads, waits for worker
// goroutines to exit, and unloads all remaining streamed cells cleanly.
func (s *Streamer) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.mu.Unlock()

	s.CaptureState()
	for _, gs := range s.grids {
		gs.streamer.Close()
	}
	for _, track := range s.extConns {
		if track.warnCancel != nil {
			track.warnCancel()
			track.warnCancel = nil
		}
	}
	clear(s.staging)
	clear(s.committed)
	s.waitCells = nil
}

func (s *Streamer) readCellDoc(ctx context.Context, key CellKey, relFile string) (*SceneDoc, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.cfg.Result != nil {
		doc, ok := s.cfg.Result.Cells[key]
		if !ok || doc == nil {
			return nil, fmt.Errorf("sceneformat: cell %+v missing from PartitionResult", key)
		}
		return doc.Clone(), nil
	}
	full := s.cellFile(relFile)
	data, err := fs.ReadFile(s.cfg.FS, full)
	if err != nil {
		return nil, fmt.Errorf("sceneformat: read cell %q: %w", full, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	doc, err := ParseWith(data, ParseOptions{File: full})
	if err != nil {
		return nil, err
	}
	return doc, nil
}

func (s *Streamer) isClosed() bool {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	return closed
}

func (s *Streamer) enqueueStaging(payload *cellLoadPayload) {
	key := payload.key
	if _, already := s.committed[key]; already {
		return
	}
	if _, already := s.staging[key]; already {
		return
	}
	delete(s.failed, key)
	s.staging[key] = s.buildStagingCell(key, payload.file, payload.doc)
}

func (s *Streamer) buildStagingCell(key CellKey, file string, doc *SceneDoc) *stagingCell {
	getters := makeAssetGetters(s.cfg.Resolver)
	sc := &stagingCell{
		key:          key,
		file:         file,
		doc:          doc,
		expectedLive: make(map[string]struct{}),
		getters:      &getters,
	}
	// Apply persisted overrides to a working copy so destroyed objects are omitted
	// and moved/modified objects spawn in their saved state.
	effectiveDoc := ApplyPersistence(doc, s.persist, s.scenePath)
	for li := range effectiveDoc.Layers {
		ld := &effectiveDoc.Layers[li]
		for oi := range ld.Objects {
			o := ld.Objects[oi]
			eff := s.scene.effectiveObjectState(o.DataLayers, DataLayerActive)
			if eff == DataLayerUnloaded {
				continue
			}
			o.Children = s.scene.filterActiveChildren(o.Children, eff)
			cnt := countObjects([]ObjectDoc{o})
			sc.pendingObjs = append(sc.pendingObjs, stagingCellObject{
				layerName: ld.Name,
				doc:       o,
				objCount:  cnt,
			})
			WalkObjects([]ObjectDoc{o}, func(cur, _ *ObjectDoc) bool {
				sc.expectedLive[cur.ID] = struct{}{}
				return true
			})
		}
	}
	return sc
}

func (s *Streamer) stepStaging(sources []StreamingSource) {
	if len(s.staging) == 0 {
		return
	}
	keys := make([]CellKey, 0, len(s.staging))
	for k := range s.staging {
		keys = append(keys, k)
	}
	s.sortCellKeysByPriority(keys, sources)

	budget := s.cfg.MaxInstancesPerFrame
	unlimited := budget <= 0
	spent := 0

	for _, key := range keys {
		sc, ok := s.staging[key]
		if !ok {
			continue
		}
		failed := false
		for sc.nextIdx < len(sc.pendingObjs) {
			item := sc.pendingObjs[sc.nextIdx]
			if !unlimited && spent > 0 && spent+item.objCount > budget {
				// Leave remaining objects of this cell for the next frame so the cell
				// never bursts past MaxInstancesPerFrame (always allow at least 1 subtree
				// when spent == 0 so a single large subtree makes progress).
				break
			}
			eff := s.scene.effectiveObjectState(item.doc.DataLayers, DataLayerActive)
			if eff != DataLayerUnloaded {
				stagedObj, err := s.scene.stageUnprefixedObject(
					item.layerName,
					"",
					item.doc,
					eff == DataLayerActive,
					s.cfg.Resolver,
					s.world,
					s.compReg,
					sc.getters,
					cellObjectPath(sc.doc),
				)
				if err != nil {
					failed = true
					delete(s.staging, key)
					s.failed[key] = struct{}{}
					if s.cfg.OnError != nil {
						s.cfg.OnError(key, &CellError{Key: key, File: sc.file, Err: err})
					}
					break
				}
				sc.staged = append(sc.staged, stagedObj)
			}
			spent += item.objCount
			sc.nextIdx++
			if !unlimited && spent >= budget {
				break
			}
		}
		if failed {
			continue
		}
		if sc.nextIdx >= len(sc.pendingObjs) {
			s.commitCell(sc)
		}
		if !unlimited && spent >= budget {
			break
		}
	}
}

// fragmentTargetsBuiltinGame reports whether a connection in the cell fragment doc whose to is GameTargetID names the built-in game target. PartitionScene keeps a connection to an object with that ID in a cell fragment only when the object is in the same fragment, so the target is built in exactly when the fragment holds no such object.
func fragmentTargetsBuiltinGame(doc *SceneDoc) bool {
	return !slices.Contains(collectDocObjectIDs(doc), GameTargetID)
}

func (s *Streamer) commitCell(sc *stagingCell) {
	delete(s.staging, sc.key)

	// Keep intra-cell connections whose endpoints are both actually staged for commit.
	stagedIDs := make(map[string]struct{}, len(sc.expectedLive))
	for _, stObj := range sc.staged {
		for id := range stObj.localObjs {
			stagedIDs[id] = struct{}{}
		}
	}
	var liveConns []ConnectionDoc
	builtinGame := fragmentTargetsBuiltinGame(sc.doc)
	for _, c := range sc.doc.Connections {
		if _, okFrom := stagedIDs[c.From]; !okFrom {
			continue
		}
		if _, okTo := stagedIDs[c.To]; !okTo && (!builtinGame || c.To != GameTargetID) {
			continue
		}
		liveConns = append(liveConns, cloneConnection(c))
	}

	s.syncFloatingOrigin()
	commitOrigin := s.originOffset
	if commitOrigin != (world3d.WorldPos64{}) {
		for _, stObj := range sc.staged {
			if stObj.parent == nil && stObj.layer != nil && stObj.layer.Space == SpaceWorld {
				oldX, oldY := stObj.doc.X, stObj.doc.Y
				rebaseObjectDocFromOrigin(&stObj.doc, commitOrigin)
				if stObj.rootBO != nil {
					if stObj.rootBO.Doc != nil && stObj.rootBO.Doc != &stObj.doc {
						rebaseObjectDocFromOrigin(stObj.rootBO.Doc, commitOrigin)
					}
					stObj.rootBO.Sync()
				}
				dx := stObj.doc.X - oldX
				dy := stObj.doc.Y - oldY
				if dx != 0 || dy != 0 {
					for i := range stObj.stagedLights {
						if l := stObj.stagedLights[i].light; l != nil {
							l.X += dx
							l.Y += dy
						}
					}
					for i := range stObj.stagedOccs {
						translateLights2DOccluders(stObj.stagedOccs[i].occs, dx, dy)
					}
				}
			}
		}
	}

	committedIDs, err := s.scene.commitStagedObjects(sc.staged, liveConns, s.cfg.Resolver, s.world, s.signals, s.scripts)
	if err != nil {
		s.failed[sc.key] = struct{}{}
		if s.cfg.OnError != nil {
			s.cfg.OnError(sc.key, &CellError{Key: sc.key, File: sc.file, Err: err})
		}
		return
	}

	cc := &committedCell{
		key:           sc.key,
		file:          sc.file,
		doc:           sc.doc,
		origByID:      make(map[string]*ObjectDoc),
		parentByID:    make(map[string]string),
		layerByID:     make(map[string]string),
		layerByTopID:  make(map[string]string),
		liveIDs:       make(map[string]struct{}, len(committedIDs)),
		appliedOrigin: commitOrigin,
	}
	for li := range sc.doc.Layers {
		ld := &sc.doc.Layers[li]
		for oi := range ld.Objects {
			top := &ld.Objects[oi]
			cc.layerByTopID[top.ID] = ld.Name
			cc.topOrder = append(cc.topOrder, top.ID)
			WalkObjects([]ObjectDoc{*top}, func(o, parent *ObjectDoc) bool {
				cp := o.Clone()
				cc.origByID[o.ID] = &cp
				cc.layerByID[o.ID] = ld.Name
				if parent != nil {
					cc.parentByID[o.ID] = parent.ID
				}
				cc.allOrder = append(cc.allOrder, o.ID)
				return true
			})
		}
	}
	for _, id := range committedIDs {
		cc.liveIDs[id] = struct{}{}
	}
	s.committed[sc.key] = cc
	s.reconcileExternalConnections()

	if s.cfg.OnCellLoaded != nil {
		s.cfg.OnCellLoaded(sc.key, committedIDs)
	}
}

func (s *Streamer) unloadCell(key CellKey) {
	delete(s.failed, key)
	if _, wasStaging := s.staging[key]; wasStaging {
		delete(s.staging, key)
		return
	}
	cc, ok := s.committed[key]
	if !ok {
		return
	}
	s.captureCellState(cc)

	unloadedIDs := make([]string, 0, len(cc.liveIDs))
	for id := range cc.liveIDs {
		unloadedIDs = append(unloadedIDs, id)
	}
	slices.Sort(unloadedIDs)

	// Free top-level objects of this cell (Free cascades to descendants and cleans up Signals/Physics/Lights2D/Entities).
	for _, topID := range cc.topOrder {
		s.scene.Free(topID)
	}
	// Clean any remaining live descendants (for example if a child was independently tracked).
	for _, id := range unloadedIDs {
		s.scene.Free(id)
	}
	delete(s.committed, key)
	s.reconcileExternalConnections()

	if s.cfg.OnCellUnloaded != nil {
		s.cfg.OnCellUnloaded(key, unloadedIDs)
	}
}

func (s *Streamer) captureCellState(cc *committedCell) {
	if cc == nil || s.scene == nil || s.persist == nil {
		return
	}
	for id, orig := range cc.origByID {
		_, wasExpectedLive := cc.liveIDs[id]
		eff := s.effectiveOrigObjectState(id, cc.origByID, cc.parentByID)
		var origin world3d.WorldPos64
		if cc.parentByID[id] == "" && s.isWorldSpaceLayer(cc.layerByID[id]) {
			origin = cc.appliedOrigin
		}
		s.captureLiveObject(id, orig, wasExpectedLive, eff, origin)
	}
}

func (s *Streamer) effectiveOrigObjectState(id string, origByID map[string]*ObjectDoc, parentByID map[string]string) DataLayerState {
	var chain []string
	cur := id
	for cur != "" && len(chain) <= len(origByID) {
		chain = append(chain, cur)
		cur = parentByID[cur]
	}
	eff := DataLayerActive
	for i := len(chain) - 1; i >= 0; i-- {
		if o := origByID[chain[i]]; o != nil {
			eff = s.scene.effectiveObjectState(o.DataLayers, eff)
			if eff == DataLayerUnloaded {
				return DataLayerUnloaded
			}
		}
	}
	return eff
}

func (s *Streamer) captureLiveObject(id string, orig *ObjectDoc, wasExpectedLive bool, effState DataLayerState, appliedOrigin world3d.WorldPos64) {
	if !wasExpectedLive {
		return
	}
	bo := s.scene.Objects[id]
	if bo.isDead() {
		// Object was eligible under its data layers (and ancestors' data layers) when loaded,
		// and was subsequently freed/destroyed.
		if effState != DataLayerUnloaded {
			s.persist.MarkDestroyed(s.scenePath, id)
		}
		return
	}
	if s.world != nil && bo.entity != entities.Zero && !s.world.Alive(bo.entity) {
		s.persist.MarkDestroyed(s.scenePath, id)
		return
	}
	existing, _ := s.persist.Object(s.scenePath, id)
	liveDoc := bo.Doc.Clone()
	canonX, canonY, canonZ, hasCanon := s.canonicalWorldPos(id, orig)
	expX := float32(canonX - appliedOrigin.X)
	expY := float32(canonY - appliedOrigin.Y)
	expZ := float32(canonZ - appliedOrigin.Z)
	// Sync moved Transform2D from ECS world if the entity's transform changed from its expected pose.
	if s.world != nil && bo.entity != entities.Zero && s.world.Alive(bo.entity) {
		if tr, ok := entities.Get[entities.Transform2D](s.world, bo.entity); ok && tr != nil {
			if appliedOrigin != (world3d.WorldPos64{}) && hasCanon {
				if tr.X != expX {
					liveDoc.X = tr.X
				}
				if tr.Y != expY {
					liveDoc.Y = tr.Y
				}
			} else if tr.X != orig.X || tr.Y != orig.Y {
				liveDoc.X = tr.X
				liveDoc.Y = tr.Y
			}
			if tr.Rotation != orig.Rotation {
				liveDoc.Rotation = tr.Rotation
			}
		}
	}
	if appliedOrigin != (world3d.WorldPos64{}) {
		if hasCanon && liveDoc.X == expX {
			liveDoc.X = float32(canonX)
		} else {
			liveDoc.X = float32(float64(liveDoc.X) + appliedOrigin.X)
		}
		if hasCanon && liveDoc.Y == expY {
			liveDoc.Y = float32(canonY)
		} else {
			liveDoc.Y = float32(float64(liveDoc.Y) + appliedOrigin.Y)
		}
		if hasCanon && liveDoc.PosZ == expZ {
			liveDoc.PosZ = float32(canonZ)
		} else {
			liveDoc.PosZ = float32(float64(liveDoc.PosZ) + appliedOrigin.Z)
		}
	}
	st, changed := diffObjectDocState(orig, &liveDoc, existing)
	if changed {
		s.persist.SetObject(s.scenePath, id, st)
	}
}

// reconcileCellsDataLayers is invoked when BuiltScene.SetDataLayer changes any
// data layer state. It unloads objects in committed cells whose effective state
// became DataLayerUnloaded (capturing overrides first), instances objects
// (including nested children with their own data layers) whose effective state
// transitioned from DataLayerUnloaded to Loaded/Active, and resets any
// mid-staging cells so they reflect the updated layer states.
func (s *Streamer) reconcileCellsDataLayers() error {
	if s == nil || s.scene == nil || s.isClosed() {
		return nil
	}
	// Reset any in-progress staging cells so they do not commit stale unloaded/inactive objects.
	for _, key := range s.StagingCells() {
		if sc := s.staging[key]; sc != nil {
			s.staging[key] = s.buildStagingCell(key, sc.file, sc.doc)
		}
	}

	persistLookup := func(id string) (save.ObjectState, bool) {
		return s.persist.Object(s.scenePath, id)
	}

	cellKeys := s.LoadedCells()
	for _, key := range cellKeys {
		cc := s.committed[key]
		if cc == nil {
			continue
		}
		getters := makeAssetGetters(s.cfg.Resolver)

		// 1. Unload objects (children before parents via reverse pre-order) whose effective state became unloaded.
		for i := len(cc.allOrder) - 1; i >= 0; i-- {
			id := cc.allOrder[i]
			orig := cc.origByID[id]
			if orig == nil {
				continue
			}
			eff := s.effectiveOrigObjectState(id, cc.origByID, cc.parentByID)
			if eff != DataLayerUnloaded {
				continue
			}
			bo := s.scene.Objects[id]
			if !bo.isDead() {
				// Capture live state for id and any live descendants before Free tears down the subtree.
				WalkObjects([]ObjectDoc{*orig}, func(o, _ *ObjectDoc) bool {
					if _, live := cc.liveIDs[o.ID]; live {
						if curOrig := cc.origByID[o.ID]; curOrig != nil {
							var origin world3d.WorldPos64
							if cc.parentByID[o.ID] == "" && s.isWorldSpaceLayer(cc.layerByID[o.ID]) {
								origin = cc.appliedOrigin
							}
							s.captureLiveObject(o.ID, curOrig, true, DataLayerUnloaded, origin)
						}
					}
					return true
				})
				s.scene.Free(id)
			}
			WalkObjects([]ObjectDoc{*orig}, func(o, _ *ObjectDoc) bool {
				delete(cc.liveIDs, o.ID)
				return true
			})
		}

		// 2. Instance objects (parents before children via forward pre-order) whose effective state is now loaded/active.
		var toStage []*stagedObject
		newlyLiveSet := make(map[string]struct{})
		for _, id := range cc.allOrder {
			if _, alreadyStaged := newlyLiveSet[id]; alreadyStaged {
				continue
			}
			orig := cc.origByID[id]
			if orig == nil {
				continue
			}
			eff := s.effectiveOrigObjectState(id, cc.origByID, cc.parentByID)
			if eff == DataLayerUnloaded {
				continue
			}
			if bo := s.scene.Objects[id]; !bo.isDead() {
				continue
			}
			parentID := cc.parentByID[id]
			if parentID != "" {
				if pbo := s.scene.Objects[parentID]; pbo.isDead() {
					continue
				}
			}
			objDoc := orig.Clone()
			if st, ok := s.persist.Object(s.scenePath, objDoc.ID); ok {
				if st.Destroyed {
					continue
				}
				applyObjectStateToDoc(&objDoc, st)
			}
			if parentID == "" && cc.appliedOrigin != (world3d.WorldPos64{}) && s.isWorldSpaceLayer(cc.layerByID[id]) {
				rebaseObjectDocFromOrigin(&objDoc, cc.appliedOrigin)
			}
			objDoc.Children = s.scene.filterActiveChildrenWithOverrides(objDoc.Children, eff, persistLookup)
			stagedObj, err := s.scene.stageUnprefixedObject(
				cc.layerByID[id],
				parentID,
				objDoc,
				eff == DataLayerActive,
				s.cfg.Resolver,
				s.world,
				s.compReg,
				&getters,
				cellObjectPath(cc.doc),
			)
			if err != nil {
				return &CellError{Key: key, File: cc.file, Err: err}
			}
			toStage = append(toStage, stagedObj)
			WalkObjects([]ObjectDoc{objDoc}, func(o, _ *ObjectDoc) bool {
				newlyLiveSet[o.ID] = struct{}{}
				return true
			})
		}

		if len(toStage) > 0 {
			// Wire only intra-cell connections where both endpoints are now live
			// AND at least one endpoint was newly instanced (avoiding duplicating
			// already-bound connections between existing live objects).
			nowLive := make(map[string]struct{}, len(cc.liveIDs)+len(newlyLiveSet))
			for id := range cc.liveIDs {
				nowLive[id] = struct{}{}
			}
			for id := range newlyLiveSet {
				nowLive[id] = struct{}{}
			}
			var conns []ConnectionDoc
			builtinGame := fragmentTargetsBuiltinGame(cc.doc)
			for _, c := range cc.doc.Connections {
				if _, okF := nowLive[c.From]; !okF {
					continue
				}
				if _, okT := nowLive[c.To]; !okT && (!builtinGame || c.To != GameTargetID) {
					continue
				}
				_, newF := newlyLiveSet[c.From]
				_, newT := newlyLiveSet[c.To]
				if !newF && !newT {
					continue
				}
				conns = append(conns, cloneConnection(c))
			}
			committedIDs, err := s.scene.commitStagedObjects(toStage, conns, s.cfg.Resolver, s.world, s.signals, s.scripts)
			if err != nil {
				return &CellError{Key: key, File: cc.file, Err: err}
			}
			for _, id := range committedIDs {
				cc.liveIDs[id] = struct{}{}
			}
		}
	}
	s.reconcileExternalConnections()
	return nil
}

// reconcileExternalConnections keeps cross-cell connections in sync with
// currently loaded objects: binds live-to-live connections on Signals, and
// attaches a warning listener for any live source targeting an unloaded object
// so emitting the event skips cleanly with a warning.
func (s *Streamer) reconcileExternalConnections() {
	if s.signals == nil || len(s.extConns) == 0 {
		return
	}
	for _, tr := range s.extConns {
		fromBO := s.scene.Objects[tr.conn.From]
		toBO := s.scene.Objects[tr.conn.To]
		fromLive := !fromBO.isDead()
		toLive := !toBO.isDead()

		if fromLive && toLive {
			if tr.warnCancel != nil {
				tr.warnCancel()
				tr.warnCancel = nil
			}
			if !tr.bound {
				if err := s.signals.Add(nil, []ConnectionDoc{tr.conn}); err == nil {
					tr.bound = true
				}
			}
			continue
		}

		// Target or source is unloaded: Signals.Remove already unwired any real binding.
		tr.bound = false

		if fromLive && !toLive {
			if tr.warnCancel == nil {
				conn := tr.conn
				cancel, err := s.signals.Listen(conn.From, conn.Event, func(Call) {
					s.warnf("sceneformat: skipping cross-cell connection (%q %s -> %q %s): target object %q is not loaded", conn.From, conn.Event, conn.To, conn.Handler, conn.To)
				}, ListenOptions{})
				if err == nil {
					tr.warnCancel = cancel
				}
			}
			continue
		}

		// Source itself is unloaded: cancel any warning listener.
		if tr.warnCancel != nil {
			tr.warnCancel()
			tr.warnCancel = nil
		}
	}
}

func (s *Streamer) warnf(format string, args ...any) {
	if s.cfg.OnWarning != nil {
		s.cfg.OnWarning(fmt.Sprintf(format, args...))
	}
}

func (s *Streamer) recomputeWaiting(sources []StreamingSource) {
	plane := s.manifest.Partition.EffectivePlane()
	var waiting []CellKey
	seen := make(map[CellKey]struct{})
	for _, src := range sources {
		if !src.Wait {
			continue
		}
		sx, sy := src.planeCoords(plane)
		if !finite(sx, sy) {
			continue
		}
		for _, gs := range s.grids {
			gp := gs.grid.Partition(plane)
			coord := gp.Coord(sx, sy)
			if _, exists := gs.files[coord]; !exists {
				continue
			}
			ck := CellKey{Grid: gs.grid.Name, Coord: coord}
			if _, loaded := s.committed[ck]; loaded {
				continue
			}
			if _, failed := s.failed[ck]; failed {
				continue
			}
			if _, dup := seen[ck]; dup {
				continue
			}
			seen[ck] = struct{}{}
			waiting = append(waiting, ck)
		}
	}
	slices.SortFunc(waiting, compareCellKey)
	s.waitCells = waiting
}

func (s *Streamer) sortCellKeysByPriority(keys []CellKey, sources []StreamingSource) {
	if len(keys) <= 1 {
		return
	}
	plane := s.manifest.Partition.EffectivePlane()
	gridSize := make(map[string]float64, len(s.grids))
	gridRadius := make(map[string]int, len(s.grids))
	for _, gs := range s.grids {
		gridSize[gs.grid.Name] = gs.grid.CellSize
		gridRadius[gs.grid.Name] = gs.grid.LoadRadius
	}
	type rank struct {
		priority int
		ownCell  bool
		distSq   float64
	}
	rankOf := func(k CellKey) rank {
		size := gridSize[k.Grid]
		loadR := gridRadius[k.Grid]
		cx := (float64(k.Coord.X) + 0.5) * size
		cy := (float64(k.Coord.Y) + 0.5) * size
		best := rank{priority: math.MinInt, distSq: math.Inf(1)}
		bestAny := rank{priority: math.MinInt, distSq: math.Inf(1)}
		covered := false
		gp := Partition{CellSize: size, LoadRadius: loadR, UnloadRadius: loadR, Plane: plane}
		for _, src := range sources {
			sx, sy := src.planeCoords(plane)
			if !finite(sx, sy) {
				continue
			}
			scale := src.RadiusScale
			if !(scale > 0) || math.IsInf(scale, 0) {
				scale = 1
			}
			center := gp.Coord(sx, sy)
			r := int(math.Ceil(float64(loadR) * scale))
			d2 := (cx-sx)*(cx-sx) + (cy-sy)*(cy-sy)
			cand := rank{priority: src.Priority, ownCell: k.Coord == center, distSq: d2}
			dx := k.Coord.X - center.X
			if dx < 0 {
				dx = -dx
			}
			dy := k.Coord.Y - center.Y
			if dy < 0 {
				dy = -dy
			}
			if max(dx, dy) <= r {
				if !covered || cand.priority > best.priority ||
					(cand.priority == best.priority && cand.ownCell && !best.ownCell) ||
					(cand.priority == best.priority && cand.ownCell == best.ownCell && cand.distSq < best.distSq) {
					best = cand
					covered = true
				}
			}
			if cand.priority > bestAny.priority ||
				(cand.priority == bestAny.priority && cand.ownCell && !bestAny.ownCell) ||
				(cand.priority == bestAny.priority && cand.ownCell == bestAny.ownCell && cand.distSq < bestAny.distSq) {
				bestAny = cand
			}
		}
		if covered {
			return best
		}
		return bestAny
	}
	slices.SortFunc(keys, func(a, b CellKey) int {
		ra, rb := rankOf(a), rankOf(b)
		if ra.priority != rb.priority {
			if ra.priority > rb.priority {
				return -1
			}
			return 1
		}
		if ra.ownCell != rb.ownCell {
			if ra.ownCell {
				return -1
			}
			return 1
		}
		if ra.distSq < rb.distSq {
			return -1
		}
		if ra.distSq > rb.distSq {
			return 1
		}
		return compareCellKey(a, b)
	})
}
