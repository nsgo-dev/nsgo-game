package sceneformat

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"go.yaml.in/yaml/v3"
)

// PartitionManifestVersion is the YAML schema version of PartitionManifest.
const PartitionManifestVersion = 1

// DefaultPartitionManifestFile is the manifest file name written by WritePartition
// and read by NewStreamer when StreamerConfig.ManifestPath is empty.
const DefaultPartitionManifestFile = "partition.manifest.yaml"

// PartitionManifest describes the generated output of PartitionScene: the
// partition configuration, non-editor-only data layers, always-loaded scene
// fragment, per-cell scene fragments, and any cross-cell connections.
type PartitionManifest struct {
	// Version is PartitionManifestVersion (1).
	Version int `yaml:"version"`
	// Source is the slash-separated project path of the source scene, when provided.
	Source string `yaml:"source,omitempty"`
	// SceneVersion is the schema version of the partitioned SceneDoc fragments.
	SceneVersion int `yaml:"sceneVersion"`
	// Partition is the scene's partition grid configuration.
	Partition Partition `yaml:"partition"`
	// DataLayers lists the non-editor-only data layers declared by the source scene.
	DataLayers []DataLayerDoc `yaml:"dataLayers,omitempty"`
	// AlwaysLoaded is the relative path to the always-loaded scene fragment.
	AlwaysLoaded string `yaml:"alwaysLoaded,omitempty"`
	// Cells lists every generated non-empty cell fragment in deterministic (Grid, Y, X) order.
	Cells []PartitionCellEntry `yaml:"cells,omitempty"`
	// ExternalConnections lists connections whose endpoints live in different cells (or between a cell and alwaysLoaded).
	ExternalConnections []ConnectionDoc `yaml:"externalConnections,omitempty"`
}

// PartitionCellEntry describes one generated cell scene fragment in PartitionManifest.
type PartitionCellEntry struct {
	// Grid is "" for the primary grid or the PartitionGrid.Name for an extra grid.
	Grid string `yaml:"grid,omitempty"`
	// X and Y are the cell's integer grid coordinates.
	X int `yaml:"x"`
	Y int `yaml:"y"`
	// File is the slash-separated path of the cell fragment relative to the manifest directory.
	File string `yaml:"file"`
	// ObjectCount is the total number of objects (children included) stored in this cell fragment.
	ObjectCount int `yaml:"objectCount"`
	// ObjectIDs lists the object IDs stored in this cell fragment in document order.
	ObjectIDs []string `yaml:"objectIDs,omitempty"`
	// DataLayers lists the sorted unique data layers referenced by objects in this cell fragment.
	DataLayers []string `yaml:"dataLayers,omitempty"`
}

// Key returns the CellKey identifying e.
func (e PartitionCellEntry) Key() CellKey {
	return CellKey{Grid: e.Grid, Coord: CellCoord{X: e.X, Y: e.Y}}
}

// CellAssignment records where PartitionScene placed an object (and its descendants).
type CellAssignment struct {
	AlwaysLoaded bool
	Grid         string
	Coord        CellCoord
	Promoted     bool
}

// Key returns the CellKey for a non-AlwaysLoaded assignment.
func (a CellAssignment) Key() CellKey {
	return CellKey{Grid: a.Grid, Coord: a.Coord}
}

// PartitionOptions configures PartitionScene and CheckPartition.
type PartitionOptions struct {
	// Source optionally records the source scene's project-relative path in the generated manifest.
	Source string
	// ObjectBounds optionally supplies explicit local width and height (in world
	// units along the partition plane axes) for an object when not derivable
	// from built-in components (for example, from sprite atlas frame sizes).
	ObjectBounds func(o *ObjectDoc) (width, height float64, ok bool)
	// Resolver loads the models objects name in ObjectDoc.Model, so on an "xz" partition each such object is sized by the box of the geometry its model draws (every mesh of the model's default scene, or only its ModelNode subtree or its ModelMesh, as package scenemodel draws them), carried through the object's transforms. It is used as BuildPhysics3D uses its resolver: one implementing ModelResolver (such as *scenemodel.Assets) loads models through it, otherwise one implementing FileResolver (such as FSAssets or *project.Resolver) loads them with gltf.LoadModelFS from the project's files. Each model loads once per call, and a model that does not load fails the call. With nil, or a resolver implementing neither, a model object has no size of its own and is placed by its pivot. ObjectBounds, for an object it answers, takes precedence.
	Resolver any
	// Scenes optionally resolves scene references (Inherits, ObjectDoc.Scene,
	// DataLayerDoc.File) before partitioning when doc.RefersToScenes() is true.
	Scenes SceneResolver
}

// PartitionResult is the deterministic in-memory output of PartitionScene.
type PartitionResult struct {
	Manifest     *PartitionManifest
	AlwaysLoaded *SceneDoc
	Cells        map[CellKey]*SceneDoc
	Assignments  map[string]CellAssignment
}

// OverBudgetCell reports a cell whose object count exceeds its grid's configured MaxObjectsPerCell budget.
type OverBudgetCell struct {
	Grid        string
	Coord       CellCoord
	ObjectCount int
	Budget      int
}

// CrossCellConnection reports a connection whose target lives in a different cell and is not AlwaysLoaded.
type CrossCellConnection struct {
	Index      int
	Connection ConnectionDoc
	From       CellAssignment
	To         CellAssignment
}

// PartitionCheckReport is returned by CheckPartition for diagnostics in `game check`.
type PartitionCheckReport struct {
	OverBudgetCells      []OverBudgetCell
	CrossCellConnections []CrossCellConnection
}

// PartitionScene deterministically partitions a validated, resolved SceneDoc
// with a non-nil Partition section into an always-loaded base scene, per-cell
// scene fragments, and a PartitionManifest.
//
// Rules enforced:
//   - Objects belonging to editorOnly data layers (or child layers of editorOnly layers) are omitted from build output.
//   - Children stay in their parent's cell; assignment uses the combined world bounds of each top-level object and its descendants.
//   - Objects whose bounds exceed their grid's CellSize promote to the finest coarser grid that fits them, or to AlwaysLoaded if larger than every grid.
//   - Intra-cell connections remain in their cell fragment; always-loaded connections remain in AlwaysLoaded; cross-cell connections are recorded in Manifest.ExternalConnections.
func PartitionScene(doc *SceneDoc, opts PartitionOptions) (*PartitionResult, error) {
	if err := Validate(doc); err != nil {
		return nil, err
	}
	if doc.RefersToScenes() {
		if opts.Scenes == nil {
			return nil, errUnresolved
		}
		resolved, err := Resolve(doc, opts.Scenes)
		if err != nil {
			return nil, err
		}
		doc = resolved
	}
	if doc.Partition == nil {
		return nil, errors.New("sceneformat: scene declares no partition section")
	}

	part := doc.Partition
	plane := part.EffectivePlane()
	gridsBySize := part.AllGrids()

	// Identify all editor-only data layers (inheriting editorOnly from ancestors).
	editorOnly := effectiveEditorOnlyLayers(doc.DataLayers)
	keptDataLayers := make([]DataLayerDoc, 0, len(doc.DataLayers))
	for _, dl := range doc.DataLayers {
		if !editorOnly[dl.Name] {
			dl.File = ""
			keptDataLayers = append(keptDataLayers, dl)
		}
	}

	alwaysDoc := &SceneDoc{
		Version:             doc.Version,
		UID:                 doc.UID,
		Name:                doc.Name,
		NavMesh:             doc.NavMesh,
		VirtualWidth:        doc.VirtualWidth,
		VirtualHeight:       doc.VirtualHeight,
		BackgroundColor:     doc.BackgroundColor,
		AmbientColor:        doc.AmbientColor,
		SoundZoneDefaultBus: doc.SoundZoneDefaultBus,
		Lighting2D:          doc.Lighting2D.Clone(),
		Camera:              cloneCamera(doc.Camera),
		Environment:         doc.Environment.Clone(),
		Render:              doc.Render.Clone(),
		Physics3D:           doc.Physics3D.Clone(),
		Tilemaps:            cloneTilemaps(doc.Tilemaps),
		Parameters:          slices.Clone(doc.Parameters),
		Partition:           part.Clone(),
		DataLayers:          cloneDataLayers(keptDataLayers),
		Layers:              make([]LayerDoc, len(doc.Layers)),
	}
	for i := range doc.Layers {
		alwaysDoc.Layers[i] = cloneLayerFields(&doc.Layers[i])
	}

	type cellBuilder struct {
		key        CellKey
		layers     map[string][]ObjectDoc
		layerOrder []string
		objectIDs  []string
		dataLayers map[string]struct{}
		conns      []ConnectionDoc
	}
	cellMap := make(map[CellKey]*cellBuilder)
	getCell := func(key CellKey) *cellBuilder {
		cb, ok := cellMap[key]
		if !ok {
			cb = &cellBuilder{
				key:        key,
				layers:     make(map[string][]ObjectDoc),
				dataLayers: make(map[string]struct{}),
			}
			cellMap[key] = cb
		}
		return cb
	}

	assignments := make(map[string]CellAssignment)
	keptIDs := make(map[string]struct{})
	var models *physics3DAssetCache
	if plane == PartitionPlaneXZ {
		if c := newPhysics3DAssetCache(opts.Resolver); c.loadsModels() {
			models = c
		}
	}

	for li := range doc.Layers {
		ld := &doc.Layers[li]
		for oi := range ld.Objects {
			cleaned, keep := stripEditorOnlySubtree(&ld.Objects[oi], editorOnly)
			if !keep {
				continue
			}

			var assign CellAssignment
			if cleaned.AlwaysLoaded {
				assign = CellAssignment{AlwaysLoaded: true}
			} else {
				minX, minY, maxX, maxY, err := objectSubtreeBounds(&cleaned, plane, opts.ObjectBounds, models)
				if err != nil {
					return nil, err
				}
				w, h := maxX-minX, maxY-minY
				cx, cy := (minX+maxX)*0.5, (minY+maxY)*0.5

				chosen, promoted, ok := chooseGridForBounds(cleaned.Grid, w, h, *part, gridsBySize)
				if !ok {
					// Larger than every configured grid level: promote to alwaysLoaded.
					assign = CellAssignment{AlwaysLoaded: true, Promoted: true}
				} else {
					gPart := chosen.Partition(plane)
					assign = CellAssignment{
						Grid:     chosen.Name,
						Coord:    gPart.Coord(cx, cy),
						Promoted: promoted,
					}
				}
			}

			WalkObjects([]ObjectDoc{cleaned}, func(o, _ *ObjectDoc) bool {
				assignments[o.ID] = assign
				keptIDs[o.ID] = struct{}{}
				return true
			})

			if assign.AlwaysLoaded {
				alwaysDoc.Layers[li].Objects = append(alwaysDoc.Layers[li].Objects, cleaned)
				continue
			}

			cb := getCell(assign.Key())
			if _, exists := cb.layers[ld.Name]; !exists {
				cb.layerOrder = append(cb.layerOrder, ld.Name)
			}
			// Clear authoring-time Grid directives inside cell fragments (which have no Partition section)
			// so every generated cell fragment validates cleanly on standalone Encode/Parse.
			clearGridDirectives(&cleaned)
			cb.layers[ld.Name] = append(cb.layers[ld.Name], cleaned)
			WalkObjects([]ObjectDoc{cleaned}, func(o, _ *ObjectDoc) bool {
				cb.objectIDs = append(cb.objectIDs, o.ID)
				for _, dl := range o.DataLayers {
					cb.dataLayers[dl] = struct{}{}
				}
				return true
			})
		}
	}

	// Distribute connections across alwaysLoaded, intra-cell, and externalConnections.
	var extConns []ConnectionDoc
	gameIsBuiltin := !slices.Contains(collectDocObjectIDs(doc), GameTargetID)
	for _, c := range doc.Connections {
		_, fromKept := keptIDs[c.From]
		_, toKept := keptIDs[c.To]
		// A connection to the built-in game target has no object at its far end, so it travels with its source object.
		builtinTo := gameIsBuiltin && c.To == GameTargetID
		if !fromKept || (!toKept && !builtinTo) {
			continue // endpoint belonged to an editorOnly layer
		}
		fa := assignments[c.From]
		ta := assignments[c.To]
		if builtinTo {
			ta = fa
		}
		switch {
		case fa.AlwaysLoaded && ta.AlwaysLoaded:
			alwaysDoc.Connections = append(alwaysDoc.Connections, cloneConnection(c))
		case !fa.AlwaysLoaded && !ta.AlwaysLoaded && fa.Key() == ta.Key():
			cb := getCell(fa.Key())
			cb.conns = append(cb.conns, cloneConnection(c))
		default:
			extConns = append(extConns, cloneConnection(c))
		}
	}

	// Build layer metadata lookup for cell fragments (preserving layer order/space/order/visible without duplicating tilemaps).
	layerMeta := make(map[string]LayerDoc, len(doc.Layers))
	for i := range doc.Layers {
		l := cloneLayerFields(&doc.Layers[i])
		l.Tilemap = nil
		layerMeta[l.Name] = l
	}

	// Materialize deterministic sorted cell entries and SceneDoc fragments.
	keys := make([]CellKey, 0, len(cellMap))
	for k := range cellMap {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, compareCellKey)

	cells := make(map[CellKey]*SceneDoc, len(keys))
	entries := make([]PartitionCellEntry, 0, len(keys))
	for _, key := range keys {
		cb := cellMap[key]
		cellDoc := &SceneDoc{
			Version:     doc.Version,
			Name:        cellSceneName(doc.Name, key),
			DataLayers:  cloneDataLayers(keptDataLayers),
			Layers:      make([]LayerDoc, 0, len(cb.layerOrder)),
			Connections: cb.conns,
		}
		for _, lname := range cb.layerOrder {
			ld := layerMeta[lname]
			ld.Objects = cb.layers[lname]
			cellDoc.Layers = append(cellDoc.Layers, ld)
		}
		cells[key] = cellDoc

		dls := make([]string, 0, len(cb.dataLayers))
		for name := range cb.dataLayers {
			dls = append(dls, name)
		}
		slices.Sort(dls)

		entries = append(entries, PartitionCellEntry{
			Grid:        key.Grid,
			X:           key.Coord.X,
			Y:           key.Coord.Y,
			File:        cellRelativePath(key),
			ObjectCount: len(cb.objectIDs),
			ObjectIDs:   cb.objectIDs,
			DataLayers:  dls,
		})
	}

	manifest := &PartitionManifest{
		Version:             PartitionManifestVersion,
		Source:              opts.Source,
		SceneVersion:        doc.Version,
		Partition:           *part.Clone(),
		DataLayers:          cloneDataLayers(keptDataLayers),
		AlwaysLoaded:        "always_loaded.scene.yaml",
		Cells:               entries,
		ExternalConnections: extConns,
	}

	return &PartitionResult{
		Manifest:     manifest,
		AlwaysLoaded: alwaysDoc,
		Cells:        cells,
		Assignments:  assignments,
	}, nil
}

// CheckPartition analyzes a partitioned SceneDoc for cells exceeding their
// configured MaxObjectsPerCell budget and connections crossing cells unless
// their target is AlwaysLoaded.
func CheckPartition(doc *SceneDoc, opts PartitionOptions) (*PartitionCheckReport, error) {
	res, err := PartitionScene(doc, opts)
	if err != nil {
		return nil, err
	}
	report := &PartitionCheckReport{}

	for _, entry := range res.Manifest.Cells {
		g, ok := doc.Partition.Grid(entry.Grid)
		if !ok || g.MaxObjectsPerCell <= 0 {
			continue
		}
		if entry.ObjectCount > g.MaxObjectsPerCell {
			report.OverBudgetCells = append(report.OverBudgetCells, OverBudgetCell{
				Grid:        entry.Grid,
				Coord:       entry.Key().Coord,
				ObjectCount: entry.ObjectCount,
				Budget:      g.MaxObjectsPerCell,
			})
		}
	}

	for i, c := range doc.Connections {
		fa, fromOK := res.Assignments[c.From]
		ta, toOK := res.Assignments[c.To]
		if !fromOK || !toOK {
			continue
		}
		if ta.AlwaysLoaded {
			continue
		}
		if !fa.AlwaysLoaded && fa.Key() == ta.Key() {
			continue
		}
		report.CrossCellConnections = append(report.CrossCellConnections, CrossCellConnection{
			Index:      i,
			Connection: cloneConnection(c),
			From:       fa,
			To:         ta,
		})
	}
	return report, nil
}

// EncodePartitionManifest validates and encodes m as deterministic 2-space YAML.
func EncodePartitionManifest(m *PartitionManifest) ([]byte, error) {
	if err := validatePartitionManifest(m); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(m)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("sceneformat: encode partition manifest: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("sceneformat: encode partition manifest: %w", err)
	}
	return buf.Bytes(), nil
}

// ParsePartitionManifest decodes and validates a PartitionManifest YAML document,
// refusing unknown fields and trailing documents.
func ParsePartitionManifest(data []byte) (*PartitionManifest, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("sceneformat: empty partition manifest")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var m PartitionManifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("sceneformat: decode partition manifest: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, &loaderr.Error{Line: trailingDocumentLine(data), Problem: "sceneformat: unexpected trailing YAML document in partition manifest"}
		}
		return nil, fmt.Errorf("sceneformat: decode partition manifest: %w", err)
	}
	if err := validatePartitionManifest(&m); err != nil {
		return nil, err
	}
	yamlzero.Normalize(&m)
	return &m, nil
}

func validatePartitionManifest(m *PartitionManifest) error {
	if m == nil {
		return errors.New("sceneformat: nil partition manifest")
	}
	if m.Version != PartitionManifestVersion {
		return fmt.Errorf("sceneformat: unsupported partition manifest version %d (want %d)", m.Version, PartitionManifestVersion)
	}
	if m.SceneVersion < MinVersion || m.SceneVersion > CurrentVersion {
		return fmt.Errorf("sceneformat: partition manifest sceneVersion %d out of range [%d, %d]", m.SceneVersion, MinVersion, CurrentVersion)
	}
	if err := m.Partition.Validate(); err != nil {
		return err
	}
	if _, err := validateDataLayersDoc(m.DataLayers, true); err != nil {
		return err
	}
	if m.AlwaysLoaded != "" && !validFilePath(m.AlwaysLoaded) {
		return fmt.Errorf("sceneformat: partition manifest alwaysLoaded %q must be a relative slash-separated path", m.AlwaysLoaded)
	}
	seenCells := make(map[CellKey]struct{}, len(m.Cells))
	for i, c := range m.Cells {
		if c.Grid != "" {
			if _, ok := m.Partition.Grid(c.Grid); !ok {
				return fmt.Errorf("sceneformat: partition manifest cells[%d] references unknown grid %q", i, c.Grid)
			}
		}
		if c.File == "" || !validFilePath(c.File) {
			return fmt.Errorf("sceneformat: partition manifest cells[%d] file %q must be a relative slash-separated path", i, c.File)
		}
		key := c.Key()
		if _, dup := seenCells[key]; dup {
			return fmt.Errorf("sceneformat: partition manifest duplicate cell %+v", key)
		}
		seenCells[key] = struct{}{}
	}
	return nil
}

// WritePartition writes res's manifest, always-loaded scene, and all per-cell YAML fragments deterministically under dir, removing any stale generated cell files left over from earlier partition runs. It refuses a dir that holds a cells directory but no partition manifest, since that directory was not written by WritePartition. It returns the sorted list of written file paths relative to dir.
func WritePartition(res *PartitionResult, dir string) ([]string, error) {
	if res == nil || res.Manifest == nil {
		return nil, errors.New("sceneformat: nil PartitionResult")
	}
	if dir == "" {
		return nil, errors.New("sceneformat: empty partition output directory")
	}
	manifestBytes, err := EncodePartitionManifest(res.Manifest)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("sceneformat: create partition output directory: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("sceneformat: open partition output directory: %w", err)
	}
	defer func() { _ = root.Close() }()

	// Remove the stale generated cells directory so deleted or moved cells do not linger, but only from a directory an earlier WritePartition wrote, which holds its manifest, so a cells directory a person wrote is never deleted.
	if _, err := root.Lstat("cells"); err == nil {
		if _, err := root.Lstat(DefaultPartitionManifestFile); err != nil {
			return nil, fmt.Errorf("sceneformat: partition output directory %s holds a cells directory but no %s, so it was not written by WritePartition; choose an empty or earlier partition output directory", dir, DefaultPartitionManifestFile)
		}
		if err := root.RemoveAll("cells"); err != nil {
			return nil, fmt.Errorf("sceneformat: clean stale partition cells: %w", err)
		}
	}

	var written []string
	writeOne := func(rel string, data []byte) error {
		if !validFilePath(rel) {
			return fmt.Errorf("sceneformat: invalid partition output path %q", rel)
		}
		if subDir := path.Dir(rel); subDir != "." && subDir != "" {
			if err := root.MkdirAll(filepath.FromSlash(subDir), 0o755); err != nil {
				return err
			}
		}
		if err := root.WriteFile(filepath.FromSlash(rel), data, 0o644); err != nil {
			return err
		}
		written = append(written, rel)
		return nil
	}

	if err := writeOne(DefaultPartitionManifestFile, manifestBytes); err != nil {
		return nil, err
	}

	if res.AlwaysLoaded != nil && res.Manifest.AlwaysLoaded != "" {
		data, err := Encode(res.AlwaysLoaded)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: encode always-loaded fragment: %w", err)
		}
		if err := writeOne(res.Manifest.AlwaysLoaded, data); err != nil {
			return nil, err
		}
	}

	for _, entry := range res.Manifest.Cells {
		cellDoc := res.Cells[entry.Key()]
		if cellDoc == nil {
			continue
		}
		data, err := Encode(cellDoc)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: encode cell %s: %w", entry.File, err)
		}
		if err := writeOne(entry.File, data); err != nil {
			return nil, err
		}
	}

	slices.Sort(written)
	return written, nil
}

func effectiveEditorOnlyLayers(dls []DataLayerDoc) map[string]bool {
	if len(dls) == 0 {
		return nil
	}
	byName := make(map[string]DataLayerDoc, len(dls))
	for _, dl := range dls {
		byName[dl.Name] = dl
	}
	out := make(map[string]bool)
	for _, dl := range dls {
		cur := dl
		steps := 0
		for {
			if cur.EditorOnly {
				out[dl.Name] = true
				break
			}
			if cur.Parent == "" || steps >= len(dls) {
				break
			}
			steps++
			p, ok := byName[cur.Parent]
			if !ok {
				break
			}
			cur = p
		}
	}
	return out
}

func stripEditorOnlySubtree(o *ObjectDoc, editorOnly map[string]bool) (ObjectDoc, bool) {
	for _, dl := range o.DataLayers {
		if editorOnly[dl] {
			return ObjectDoc{}, false
		}
	}
	out := cloneObjectFields(o)
	if len(o.Children) > 0 {
		var kept []ObjectDoc
		for i := range o.Children {
			c, ok := stripEditorOnlySubtree(&o.Children[i], editorOnly)
			if ok {
				kept = append(kept, c)
			}
		}
		out.Children = kept
	}
	return out, true
}

func clearGridDirectives(o *ObjectDoc) {
	o.Grid = ""
	for i := range o.Children {
		clearGridDirectives(&o.Children[i])
	}
}

func chooseGridForBounds(requested string, width, height float64, part Partition, sortedGrids []PartitionGrid) (PartitionGrid, bool, bool) {
	startIdx := slices.IndexFunc(sortedGrids, func(g PartitionGrid) bool { return g.Name == requested })
	if startIdx < 0 {
		startIdx = 0
	}
	baseGrid := sortedGrids[startIdx]
	maxDim := max(width, height)
	if maxDim <= baseGrid.CellSize {
		return baseGrid, false, true
	}
	for i := startIdx + 1; i < len(sortedGrids); i++ {
		if maxDim <= sortedGrids[i].CellSize {
			return sortedGrids[i], true, true
		}
	}
	return PartitionGrid{}, true, false
}

func cellRelativePath(key CellKey) string {
	dir := key.Grid
	if dir == "" {
		dir = "default"
	}
	return path.Join("cells", dir, fmt.Sprintf("%d_%d.scene.yaml", key.Coord.X, key.Coord.Y))
}

func cellSceneName(base string, key CellKey) string {
	grid := key.Grid
	if grid == "" {
		grid = "default"
	}
	if base == "" {
		return fmt.Sprintf("cell_%s_%d_%d", grid, key.Coord.X, key.Coord.Y)
	}
	return fmt.Sprintf("%s [%s %d,%d]", base, grid, key.Coord.X, key.Coord.Y)
}

func applyAffine2D(m math2d.Affine, x, y float32) (float64, float64) {
	return float64(m.A*x + m.C*y + m.Tx), float64(m.B*x + m.D*y + m.Ty)
}

// objectSubtreeBounds computes the world-space axis-aligned bounding box [minX, maxX] x [minY, maxY] on the chosen partition plane ("xy" or "xz") for root and all its descendants. On "xz", models (when non-nil) loads the models objects name, which are then sized by their geometry; a model that does not load is an error naming its object.
func objectSubtreeBounds(root *ObjectDoc, plane string, customBounds func(*ObjectDoc) (float64, float64, bool), models *physics3DAssetCache) (minX, minY, maxX, maxY float64, err error) {
	hasBox := false
	expand := func(x0, y0, x1, y1 float64) {
		if !finite(x0, y0, x1, y1) {
			return
		}
		if x0 > x1 {
			x0, x1 = x1, x0
		}
		if y0 > y1 {
			y0, y1 = y1, y0
		}
		if !hasBox {
			minX, minY, maxX, maxY = x0, y0, x1, y1
			hasBox = true
			return
		}
		minX = min(minX, x0)
		minY = min(minY, y0)
		maxX = max(maxX, x1)
		maxY = max(maxY, y1)
	}

	if plane == PartitionPlaneXZ {
		var walk3D func(o *ObjectDoc, parentW math3d.Transform) error
		walk3D = func(o *ObjectDoc, parentW math3d.Transform) error {
			local := ObjectLocalTransform3D(o)
			world := parentW.Mul(local)
			lo, hi, err := localObjectBox3D(o, customBounds, models)
			if err != nil {
				return err
			}
			// All 8 corners go through world so a model's height counts once rotX or rotZ tilts it; the other shapes are flat (lo.Y == hi.Y), so theirs repeat 4 corners.
			p0 := world.TransformPoint(lo)
			cx0, cz0 := float64(p0.X), float64(p0.Z)
			cx1, cz1 := cx0, cz0
			for i := 1; i < 8; i++ {
				c := lo
				if i&1 != 0 {
					c.X = hi.X
				}
				if i&2 != 0 {
					c.Y = hi.Y
				}
				if i&4 != 0 {
					c.Z = hi.Z
				}
				pt := world.TransformPoint(c)
				px, pz := float64(pt.X), float64(pt.Z)
				cx0 = min(cx0, px)
				cz0 = min(cz0, pz)
				cx1 = max(cx1, px)
				cz1 = max(cz1, pz)
			}
			expand(cx0, cz0, cx1, cz1)
			for i := range o.Children {
				if err := walk3D(&o.Children[i], world); err != nil {
					return err
				}
			}
			return nil
		}
		if err := walk3D(root, math3d.TransformIdentity()); err != nil {
			return 0, 0, 0, 0, err
		}
		return minX, minY, maxX, maxY, nil
	}

	var walk2D func(o *ObjectDoc, parentW math2d.Affine)
	walk2D = func(o *ObjectDoc, parentW math2d.Affine) {
		local := o.LocalTransform()
		world := local
		if !o.TopLevel {
			world = parentW.Mul(local)
		}
		x0, y0, x1, y1 := objectLocalBounds2D(o, customBounds)
		// Transform all 4 corners of the local AABB through world so rotation & scale are exact.
		pts := [4][2]float32{
			{float32(x0), float32(y0)},
			{float32(x1), float32(y0)},
			{float32(x1), float32(y1)},
			{float32(x0), float32(y1)},
		}
		cx0, cy0 := applyAffine2D(world, pts[0][0], pts[0][1])
		cx1, cy1 := cx0, cy0
		for _, pt := range pts[1:] {
			px, py := applyAffine2D(world, pt[0], pt[1])
			cx0 = min(cx0, px)
			cy0 = min(cy0, py)
			cx1 = max(cx1, px)
			cy1 = max(cy1, py)
		}
		expand(cx0, cy0, cx1, cy1)
		for i := range o.Children {
			walk2D(&o.Children[i], world)
		}
	}
	walk2D(root, math2d.Identity())
	return minX, minY, maxX, maxY, nil
}

func objectLocalBounds2D(o *ObjectDoc, customBounds func(*ObjectDoc) (float64, float64, bool)) (minX, minY, maxX, maxY float64) {
	if customBounds != nil {
		if w, h, ok := customBounds(o); ok && finite(w, h) && w >= 0 && h >= 0 {
			return -w * 0.5, -h * 0.5, w * 0.5, h * 0.5
		}
	}
	has := false
	expand := func(x0, y0, x1, y1 float64) {
		if !finite(x0, y0, x1, y1) {
			return
		}
		if !has {
			minX, minY, maxX, maxY = x0, y0, x1, y1
			has = true
			return
		}
		minX = min(minX, x0)
		minY = min(minY, y0)
		maxX = max(maxX, x1)
		maxY = max(maxY, y1)
	}
	for _, cname := range []string{"collider2d", "trigger2d"} {
		if raw, ok := o.Components[cname]; ok {
			if m, ok := raw.(map[string]any); ok {
				ox, oy := mapFloat(m, "offsetX"), mapFloat(m, "offsetY")
				if off, ok := m["offset"].(map[string]any); ok {
					ox, oy = mapFloat(off, "x"), mapFloat(off, "y")
				}
				switch mapString(m, "shape") {
				case "", "box", "rect":
					w, h := mapFloat(m, "width"), mapFloat(m, "height")
					if w > 0 || h > 0 {
						expand(ox-w*0.5, oy-h*0.5, ox+w*0.5, oy+h*0.5)
					}
				case "circle":
					r := mapFloat(m, "radius")
					if r > 0 {
						expand(ox-r, oy-r, ox+r, oy+r)
					}
				case "capsule":
					r := mapFloat(m, "radius")
					h := mapFloat(m, "height")
					if r > 0 || h > 0 {
						hw := r
						hh := max(r, h*0.5)
						expand(ox-hw, oy-hh, ox+hw, oy+hh)
					}
				case "polygon", "chain":
					if pts, msg := checkPointList(m["points"]); msg == "" {
						for _, p := range pts {
							expand(ox+p[0], oy+p[1], ox+p[0], oy+p[1])
						}
					}
				}
			}
		}
	}
	if raw, ok := o.Components[OnScreenComponentName]; ok {
		if m, ok := raw.(map[string]any); ok {
			w, h := mapFloat(m, "width"), mapFloat(m, "height")
			if w > 0 || h > 0 {
				ox, oy := mapFloat(m, "x"), mapFloat(m, "y")
				expand(ox, oy, ox+w, oy+h)
			}
		}
	}
	if raw, ok := o.Components[Light2DComponentName]; ok {
		if m, ok := raw.(map[string]any); ok {
			if r := mapFloat(m, "radius"); r > 0 {
				expand(-r, -r, r, r)
			}
		}
	}
	if raw, ok := o.Components[Occluder2DComponentName]; ok {
		if m, ok := raw.(map[string]any); ok {
			w, h := mapFloat(m, "width"), mapFloat(m, "height")
			if w > 0 || h > 0 {
				expand(-w*0.5, -h*0.5, w*0.5, h*0.5)
			}
		}
	}
	if !has && o.Properties != nil {
		w, h := mapFloat(o.Properties, "width"), mapFloat(o.Properties, "height")
		if w > 0 || h > 0 {
			expand(-w*0.5, -h*0.5, w*0.5, h*0.5)
		}
	}
	if !has {
		return 0, 0, 0, 0
	}
	return minX, minY, maxX, maxY
}

// localObjectBox3D returns the box, in o's own frame before its transform, that o occupies on an "xz" partition: customBounds' width and depth when it answers for o, else the box of the geometry o's model draws when models is non-nil and the model has any, else localObjectSize3D's width and depth. Every box but a model's is flat at Y 0 and centered on o's origin.
func localObjectBox3D(o *ObjectDoc, customBounds func(*ObjectDoc) (float64, float64, bool), models *physics3DAssetCache) (lo, hi math3d.Vec3, err error) {
	flat := func(w, d float64) (math3d.Vec3, math3d.Vec3, error) {
		hw, hd := float32(w*0.5), float32(d*0.5)
		return math3d.Vec3{X: -hw, Z: -hd}, math3d.Vec3{X: hw, Z: hd}, nil
	}
	if customBounds != nil {
		if w, d, ok := customBounds(o); ok && finite(w, d) && w >= 0 && d >= 0 {
			return flat(w, d)
		}
	}
	if models != nil && o.Model != "" {
		box, ok, err := modelLocalBounds3D(o, models)
		if err != nil {
			return lo, hi, fmt.Errorf("sceneformat: partition: object %q: %w", o.ID, err)
		}
		if ok {
			return box.Min, box.Max, nil
		}
	}
	return flat(localObjectSize3D(o))
}

// modelLocalBounds3D returns the axis-aligned box, in o's own frame, of the geometry o's model draws: the meshes of every node of the model's default scene, or of the ModelNode subtree with that node's own transform replaced by o's, each placed by its node transforms, or the ModelMesh mesh at o's origin, as package scenemodel draws them. A skinned mesh counts in its bind pose. It reports false when that geometry has no vertices.
func modelLocalBounds3D(o *ObjectDoc, models *physics3DAssetCache) (math3d.AABB, bool, error) {
	doc, err := models.model(o.Model)
	if err != nil {
		return math3d.AABB{}, false, err
	}
	box := math3d.AABBEmpty()
	addMesh := func(mi int, m math3d.Mat4) {
		if mi < 0 || mi >= len(doc.Meshes) {
			return
		}
		for pi := range doc.Meshes[mi].Primitives {
			prim := &doc.Meshes[mi].Primitives[pi]
			if len(prim.Positions) == 0 || prim.Bounds.Empty() || !prim.Bounds.IsFinite() {
				continue
			}
			box = box.Union(prim.Bounds.Transform(m))
		}
	}
	if o.ModelMesh != "" {
		mi := slices.IndexFunc(doc.Meshes, func(m gltf.Mesh) bool { return m.Name == o.ModelMesh })
		if mi < 0 {
			return math3d.AABB{}, false, fmt.Errorf("model %q has no mesh %q", o.Model, o.ModelMesh)
		}
		addMesh(mi, math3d.Mat4Identity())
	} else if err := walkGLTFObjectNodes(doc, o.Model, o.ModelNode, func(ni int, m math3d.Mat4) {
		addMesh(doc.Nodes[ni].Mesh, m)
	}); err != nil {
		return math3d.AABB{}, false, err
	}
	if box.Empty() || !box.IsFinite() {
		return math3d.AABB{}, false, nil
	}
	return box, true, nil
}

// localObjectSize3D returns the width and depth of the shapes o declares itself (CSG, a box occluder, probes, a decal, a built-in mesh, or width and depth properties), centered on its origin.
func localObjectSize3D(o *ObjectDoc) (width, depth float64) {
	if o.CSG != nil {
		switch o.CSG.Shape {
		case "box", "plane":
			return float64(o.CSG.Size[0]), float64(o.CSG.Size[2])
		case "sphere", "cylinder", "cone", "capsule", "torus":
			d := float64(o.CSG.Radius) * 2
			return d, d
		}
	}
	if o.Occluder != nil && o.Occluder.Mode == OccluderBox {
		sz := o.Occluder.EffectiveSize()
		return float64(sz[0]), float64(sz[2])
	}
	if o.ReflectionProbe != nil && o.ReflectionProbe.Size != nil {
		return float64(o.ReflectionProbe.Size[0]), float64(o.ReflectionProbe.Size[2])
	}
	if o.PlanarReflectionProbe != nil && o.PlanarReflectionProbe.Size != nil {
		return float64(o.PlanarReflectionProbe.Size[0]), float64(o.PlanarReflectionProbe.Size[1])
	}
	if o.LightProbeGrid != nil && o.LightProbeGrid.Size != nil {
		return float64(o.LightProbeGrid.Size[0]), float64(o.LightProbeGrid.Size[2])
	}
	if o.Decal != nil && (o.Decal.Size[0] > 0 || o.Decal.Size[2] > 0) {
		return float64(o.Decal.Size[0]), float64(o.Decal.Size[2])
	}
	if o.Mesh != "" {
		// Built-in primitives are 1x1x1 (scaled by world ScaleX/ScaleZ by caller).
		return 1, 1
	}
	if o.Properties != nil {
		w := mapFloat(o.Properties, "width")
		d := mapFloat(o.Properties, "depth")
		if d == 0 {
			d = mapFloat(o.Properties, "height")
		}
		if w > 0 || d > 0 {
			return w, d
		}
	}
	return 0, float64(o.Depth)
}

func mapFloat(m map[string]any, key string) float64 {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch n := v.(type) {
	case float64:
		if finite(n) && n >= 0 {
			return n
		}
	case float32:
		if isFinite(n) && n >= 0 {
			return float64(n)
		}
	case int:
		if n >= 0 {
			return float64(n)
		}
	case int64:
		if n >= 0 {
			return float64(n)
		}
	case uint64:
		return float64(n)
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil && finite(f) && f >= 0 {
			return f
		}
	}
	return 0
}

func mapString(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}
