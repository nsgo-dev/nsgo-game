package editor

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// NewAssetKind identifies which authored YAML asset type the New Asset dialog creates.
type NewAssetKind string

const (
	// NewAssetNone means the New Asset dialog is closed.
	NewAssetNone NewAssetKind = ""
	// NewAssetRig creates a skeletal rig (*.skel.yaml) and opens it in the Rig Editor.
	NewAssetRig NewAssetKind = "rig"
	// NewAssetGridMap creates a 3D GridMap (*.gridmap.yaml) and opens it for 3D painting.
	NewAssetGridMap NewAssetKind = "gridmap"
	// NewAssetTileset creates a YAML tileset (*.tileset.yaml) and opens it in the Tileset Editor.
	NewAssetTileset NewAssetKind = "tileset"
)

// NewAssetDialogState is a snapshot of the New Asset dialog's fields.
type NewAssetDialogState struct {
	Kind        NewAssetKind
	Path        string
	Name        string
	Atlas       string
	MeshLibrary string
	CellSize    math3d.Vec3
	// TilesetSource is "image" or "atlas" when Kind == NewAssetTileset.
	TilesetSource string
	TilesetImage  string
	TileWidth     int
	TileHeight    int
	Columns       int
	TileCount     int
	Error         string
}

type newAssetDialogState struct {
	kind          NewAssetKind
	path          string
	name          string
	atlas         string
	meshLibrary   string
	cellSize      math3d.Vec3
	tilesetSource string
	tilesetImage  string
	tileWidth     int
	tileHeight    int
	columns       int
	tileCount     int
	errMsg        string
}

func validateProjectRelPath(relPath string) error {
	if relPath == "" {
		return errors.New("editor: path must not be empty")
	}
	if strings.ContainsRune(relPath, 0) || strings.ContainsRune(relPath, '\\') || filepath.VolumeName(relPath) != "" || filepath.IsAbs(relPath) {
		return fmt.Errorf("editor: path %q is outside the project", relPath)
	}
	if !fs.ValidPath(relPath) || relPath == "." {
		return fmt.Errorf("editor: path %q is outside the project", relPath)
	}
	return nil
}

func projectRelFromPath(projectPath, p string) (string, bool) {
	if projectPath == "" || p == "" {
		return "", false
	}
	root, err := filepath.Abs(filepath.Dir(projectPath))
	if err != nil {
		return "", false
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "", false
	}
	rel = filepath.ToSlash(rel)
	if !validScenePath(rel) {
		return "", false
	}
	return rel, true
}

// projectAssetPath validates relPath as a project-relative slash path inside the project root of projectPath and returns its absolute OS path.
func projectAssetPath(projectPath, relPath string) (string, error) {
	if strings.TrimSpace(projectPath) == "" {
		return "", errors.New("editor: no open project")
	}
	if err := validateProjectRelPath(relPath); err != nil {
		return "", err
	}
	rootDir, err := filepath.Abs(filepath.Dir(projectPath))
	if err != nil {
		return "", err
	}
	if root, openErr := os.OpenRoot(rootDir); openErr == nil {
		_ = root.Close()
	} else if !errors.Is(openErr, fs.ErrNotExist) {
		return "", openErr
	}
	target := filepath.Join(rootDir, filepath.FromSlash(relPath))
	rel, err := filepath.Rel(rootDir, target)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("editor: path %q is outside the project", relPath)
	}
	return target, nil
}

// newProjectAssetPath validates relPath inside the project root and refuses a path where an entry already exists.
func newProjectAssetPath(projectPath, relPath string) (string, error) {
	target, err := projectAssetPath(projectPath, relPath)
	if err != nil {
		return "", err
	}
	rootDir := filepath.Dir(projectPath)
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	if _, err := root.Lstat(relPath); err == nil {
		return "", fmt.Errorf("editor: %s already exists", relPath)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return target, nil
}

// writeNewProjectAsset creates parent directories and writes data to relPath inside projectPath's root directory using os.OpenRoot + O_CREATE|O_EXCL so path traversal, symlink escapes, and accidental overwrites are impossible.
func writeNewProjectAsset(projectPath, relPath string, data []byte) (string, error) {
	target, err := projectAssetPath(projectPath, relPath)
	if err != nil {
		return "", err
	}
	rootDir := filepath.Dir(projectPath)
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	if _, err := root.Lstat(relPath); err == nil {
		return "", fmt.Errorf("editor: %s already exists", relPath)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if dir := path.Dir(relPath); dir != "." && dir != "" {
		if err := root.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
	}
	f, err := root.OpenFile(relPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("editor: %s already exists", relPath)
		}
		return "", err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = root.Remove(relPath)
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(relPath)
		return "", err
	}
	return target, nil
}

// ProjectImageFiles returns the slash-separated project paths of image files (.png, .jpg, .jpeg, .webp, .gif) in the open project, sorted.
func (e *Editor) ProjectImageFiles() []string {
	if e == nil || e.ProjectPath == "" {
		return nil
	}
	files, err := e.ProjectFiles()
	if err != nil {
		return nil
	}
	var out []string
	for _, f := range files {
		if f.Dir {
			continue
		}
		switch strings.ToLower(path.Ext(f.Path)) {
		case ".png", ".jpg", ".jpeg", ".webp", ".gif":
			out = append(out, f.Path)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// ProjectModelFiles returns the slash-separated project paths of 3D model files (.gltf, .glb, .obj, .stl) in the open project, sorted.
func (e *Editor) ProjectModelFiles() []string {
	if e == nil || e.ProjectPath == "" {
		return nil
	}
	files, err := e.ProjectFiles()
	if err != nil {
		return nil
	}
	var out []string
	for _, f := range files {
		if f.Dir {
			continue
		}
		switch strings.ToLower(path.Ext(f.Path)) {
		case ".gltf", ".glb", ".obj", ".stl":
			out = append(out, f.Path)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// TilesetFiles returns the slash-separated project paths of YAML tileset files (*.tileset.yaml, *.tileset.yml) in the open project (plus the currently open tileset path if project-relative), sorted and deduplicated.
func (e *Editor) TilesetFiles() []string {
	if e == nil {
		return nil
	}
	var out []string
	if e.ProjectPath != "" {
		if files, err := e.ProjectFiles(); err == nil {
			for _, f := range files {
				if !f.Dir && isTilesetFile(f.Path) {
					out = append(out, f.Path)
				}
			}
		}
	}
	if p := e.TilesetPath(); p != "" && validScenePath(p) && isTilesetFile(p) {
		out = append(out, p)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func defaultAssetDir(dir, fallback string) string {
	dir = strings.TrimSpace(filepath.ToSlash(dir))
	dir = strings.Trim(dir, "/")
	if dir == "" || dir == "." {
		return fallback
	}
	if !fs.ValidPath(dir) {
		return fallback
	}
	return dir
}

// OpenNewAssetDialog opens the New Asset dialog for kind, pre-filling the target folder with dir (or a default folder when empty).
func (e *Editor) OpenNewAssetDialog(kind NewAssetKind, dir string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.ProjectPath == "" {
		return ErrNoProject
	}
	st := newAssetDialogState{
		kind:       kind,
		cellSize:   math3d.Vec3{X: 1, Y: 1, Z: 1},
		tileWidth:  16,
		tileHeight: 16,
	}
	switch kind {
	case NewAssetRig:
		folder := defaultAssetDir(dir, "rigs")
		st.path = path.Join(folder, "new.skel.yaml")
		st.atlas = e.defaultRigAtlasName()
	case NewAssetGridMap:
		folder := defaultAssetDir(dir, "levels")
		st.path = path.Join(folder, "new.gridmap.yaml")
		if models := e.ProjectModelFiles(); len(models) > 0 {
			st.meshLibrary = models[0]
		}
	case NewAssetTileset:
		folder := defaultAssetDir(dir, "tilesets")
		st.path = path.Join(folder, "new.tileset.yaml")
		images := e.ProjectImageFiles()
		atlases := e.atlasNames()
		if len(images) > 0 {
			st.tilesetSource = "image"
			st.tilesetImage = images[0]
		} else if len(atlases) > 0 {
			st.tilesetSource = "atlas"
			st.atlas = e.defaultTileAtlas()
		} else {
			st.tilesetSource = "image"
		}
	default:
		return fmt.Errorf("editor: unknown new asset kind %q", kind)
	}
	e.newAssetDialog = st
	e.notify()
	return nil
}

// CloseNewAssetDialog closes the New Asset dialog without creating a file.
func (e *Editor) CloseNewAssetDialog() {
	if e == nil || e.newAssetDialog.kind == NewAssetNone {
		return
	}
	e.newAssetDialog = newAssetDialogState{}
	e.notify()
}

// NewAssetDialogOpen reports whether the New Asset dialog is open.
func (e *Editor) NewAssetDialogOpen() bool {
	return e != nil && e.newAssetDialog.kind != NewAssetNone
}

// NewAssetDialogKind returns the asset kind currently shown by the New Asset dialog, or NewAssetNone when closed.
func (e *Editor) NewAssetDialogKind() NewAssetKind {
	if e == nil {
		return NewAssetNone
	}
	return e.newAssetDialog.kind
}

// NewAssetDialog returns a snapshot of the New Asset dialog's current fields.
func (e *Editor) NewAssetDialog() NewAssetDialogState {
	if e == nil {
		return NewAssetDialogState{}
	}
	d := e.newAssetDialog
	return NewAssetDialogState{
		Kind:          d.kind,
		Path:          d.path,
		Name:          d.name,
		Atlas:         d.atlas,
		MeshLibrary:   d.meshLibrary,
		CellSize:      d.cellSize,
		TilesetSource: d.tilesetSource,
		TilesetImage:  d.tilesetImage,
		TileWidth:     d.tileWidth,
		TileHeight:    d.tileHeight,
		Columns:       d.columns,
		TileCount:     d.tileCount,
		Error:         d.errMsg,
	}
}

// SetNewAssetPath updates the target project-relative file path in the New Asset dialog.
func (e *Editor) SetNewAssetPath(relPath string) {
	if e == nil || e.newAssetDialog.kind == NewAssetNone {
		return
	}
	e.newAssetDialog.path = relPath
	e.newAssetDialog.errMsg = ""
	e.notify()
}

// SetNewAssetName updates the optional asset display name in the New Asset dialog.
func (e *Editor) SetNewAssetName(name string) {
	if e == nil || e.newAssetDialog.kind == NewAssetNone {
		return
	}
	e.newAssetDialog.name = name
	e.newAssetDialog.errMsg = ""
	e.notify()
}

// SetNewAssetAtlas updates the selected source atlas name in the New Asset dialog (for rigs and atlas-backed tilesets).
func (e *Editor) SetNewAssetAtlas(atlas string) {
	if e == nil || e.newAssetDialog.kind == NewAssetNone {
		return
	}
	e.newAssetDialog.atlas = atlas
	e.newAssetDialog.errMsg = ""
	e.notify()
}

// SetNewAssetMeshLibrary updates the glTF mesh library path in the New Asset dialog (for GridMaps).
func (e *Editor) SetNewAssetMeshLibrary(meshLibrary string) {
	if e == nil || e.newAssetDialog.kind == NewAssetNone {
		return
	}
	e.newAssetDialog.meshLibrary = meshLibrary
	e.newAssetDialog.errMsg = ""
	e.notify()
}

// SetNewAssetCellSize updates the cell size in meters in the New Asset dialog (for GridMaps).
func (e *Editor) SetNewAssetCellSize(size math3d.Vec3) {
	if e == nil || e.newAssetDialog.kind == NewAssetNone {
		return
	}
	e.newAssetDialog.cellSize = size
	e.newAssetDialog.errMsg = ""
	e.notify()
}

// SetNewAssetTilesetSource selects "image" or "atlas" in the New Tileset dialog.
func (e *Editor) SetNewAssetTilesetSource(source string) {
	if e == nil || e.newAssetDialog.kind != NewAssetTileset {
		return
	}
	if source != "atlas" {
		source = "image"
	}
	e.newAssetDialog.tilesetSource = source
	e.newAssetDialog.errMsg = ""
	e.notify()
}

// SetNewAssetTilesetImage updates the source grid image path in the New Tileset dialog.
func (e *Editor) SetNewAssetTilesetImage(img string) {
	if e == nil || e.newAssetDialog.kind != NewAssetTileset {
		return
	}
	e.newAssetDialog.tilesetImage = img
	e.newAssetDialog.errMsg = ""
	e.notify()
}

// SetNewAssetTilesetTileSize updates the tile width and height in points in the New Tileset dialog.
func (e *Editor) SetNewAssetTilesetTileSize(w, h int) {
	if e == nil || e.newAssetDialog.kind != NewAssetTileset {
		return
	}
	e.newAssetDialog.tileWidth = w
	e.newAssetDialog.tileHeight = h
	e.newAssetDialog.errMsg = ""
	e.notify()
}

// SetNewAssetTilesetGrid updates the optional columns and tileCount overrides in the New Tileset dialog (0 infers from image dimensions).
func (e *Editor) SetNewAssetTilesetGrid(columns, tileCount int) {
	if e == nil || e.newAssetDialog.kind != NewAssetTileset {
		return
	}
	e.newAssetDialog.columns = columns
	e.newAssetDialog.tileCount = tileCount
	e.newAssetDialog.errMsg = ""
	e.notify()
}

// ConfirmNewAssetDialog creates the configured asset file on disk, opens it in its editor, closes the dialog, and returns any error.
func (e *Editor) ConfirmNewAssetDialog() error {
	if e == nil || e.newAssetDialog.kind == NewAssetNone {
		return errors.New("editor: new asset dialog is not open")
	}
	d := e.newAssetDialog
	relPath := strings.TrimSpace(d.path)
	var err error
	switch d.kind {
	case NewAssetRig:
		err = e.NewRigProjectFile(relPath, strings.TrimSpace(d.name), strings.TrimSpace(d.atlas))
	case NewAssetGridMap:
		err = e.NewGridMapProjectFile(relPath, strings.TrimSpace(d.meshLibrary), d.cellSize)
		if err == nil {
			e.SetViewMode(ViewMode3D)
			e.SetGridMapTool(GridMapToolPaint)
		}
	case NewAssetTileset:
		opts := NewTilesetOptions{
			Name:       strings.TrimSpace(d.name),
			TileWidth:  d.tileWidth,
			TileHeight: d.tileHeight,
		}
		if d.tilesetSource == "atlas" {
			opts.Atlas = strings.TrimSpace(d.atlas)
		} else {
			opts.Image = strings.TrimSpace(d.tilesetImage)
			opts.Columns = d.columns
			opts.TileCount = d.tileCount
		}
		err = e.NewTilesetProjectFile(relPath, opts)
	default:
		err = fmt.Errorf("editor: unknown new asset kind %q", d.kind)
	}
	if err != nil {
		e.newAssetDialog.errMsg = err.Error()
		e.notify()
		return err
	}
	e.newAssetDialog = newAssetDialogState{}
	e.notify()
	return nil
}

func (e *Editor) sceneHasRigRef(relPath string) bool {
	if e == nil || e.Doc == nil || relPath == "" {
		return false
	}
	found := false
	for i := range e.Doc.Layers {
		sceneformat.WalkObjects(e.Doc.Layers[i].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if raw, ok := o.Components[sceneformat.SkeletalComponentName]; ok {
				if m, ok := raw.(map[string]any); ok {
					if r, ok := m["rig"].(string); ok && r == relPath {
						found = true
						return false
					}
				}
			}
			return true
		})
		if found {
			return true
		}
	}
	return false
}

func (e *Editor) offerPlaceRigToast(relPath string) {
	if e == nil || e.Doc == nil || relPath == "" || e.sceneHasRigRef(relPath) {
		return
	}
	id := "place-new-rig:" + relPath
	e.ShowToast(Toast{
		ID:          id,
		Kind:        ToastSuccess,
		Message:     e.T("newAsset.savedRigPrompt", l10n.Param("file", relPath)),
		ActionLabel: e.T("newAsset.placeInScene"),
		OnAction: func() {
			cxPos, cyPos := e.defaultPlacePos()
			if _, err := e.PlaceOpenRig("", cxPos, cyPos); err != nil {
				e.report(err)
				return
			}
			e.DismissToastByID(id)
		},
	})
}

func (e *Editor) offerPlaceGridMapToast(relPath string) {
	if e == nil || e.Doc == nil || relPath == "" || e.findObjectForGridMap(relPath) != "" {
		return
	}
	id := "place-new-gridmap:" + relPath
	e.ShowToast(Toast{
		ID:          id,
		Kind:        ToastSuccess,
		Message:     e.T("newAsset.savedGridMapPrompt", l10n.Param("file", relPath)),
		ActionLabel: e.T("newAsset.placeInScene"),
		OnAction: func() {
			if _, err := e.PlaceOpenGridMap("", 0, 0, 0); err != nil {
				e.report(err)
				return
			}
			e.DismissToastByID(id)
		},
	})
}
