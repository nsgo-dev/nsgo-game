package editor

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// SubLevelInfo describes one file-backed World Layer / Sub-Level declared in
// the open scene's DataLayers (DataLayerDoc.File != "").
type SubLevelInfo struct {
	// Name is DataLayerDoc.Name.
	Name string
	// File is the project-relative slash-separated path (DataLayerDoc.File).
	File string
	// Parent is DataLayerDoc.Parent, if any.
	Parent string
	// State is the authored initial runtime state from DataLayerDoc.EffectiveState().
	State sceneformat.DataLayerState
	// EditorOnly reports whether DataLayerDoc.EditorOnly is set.
	EditorOnly bool
	// Loaded reports whether this sub-level is currently loaded in the editor viewports.
	Loaded bool
	// Visible reports whether this sub-level is currently visible in the 2D/3D viewports.
	Visible bool
	// Locked reports whether this sub-level is locked against viewport edits.
	Locked bool
	// Dirty reports whether the in-memory sub-level document differs from its opened/saved YAML.
	Dirty bool
	// Active reports whether newly placed objects target this sub-level.
	Active bool
	// LoadErr holds any error encountered while reading or parsing File.
	LoadErr string
	// ObjectCount is the total number of objects currently held by the sub-level document.
	ObjectCount int
}

type subLevelEntry struct {
	name       string
	file       string
	absPath    string
	parent     string
	state      sceneformat.DataLayerState
	editorOnly bool
	doc        *sceneformat.SceneDoc
	savedBytes []byte
	loaded     bool
	visible    bool
	locked     bool
	loadErr    error
}

func (sl *subLevelEntry) dirty() bool {
	if sl == nil || sl.doc == nil {
		return false
	}
	data, err := sceneformat.Encode(sl.doc)
	if err != nil {
		return true
	}
	return !bytes.Equal(data, sl.savedBytes)
}

func (sl *subLevelEntry) objectCount() int {
	if sl == nil || sl.doc == nil {
		return 0
	}
	n := 0
	for li := range sl.doc.Layers {
		sceneformat.WalkObjects(sl.doc.Layers[li].Objects, func(_, _ *sceneformat.ObjectDoc) bool {
			n++
			return true
		})
	}
	return n
}

type subLevelWorkspace struct {
	order   []string
	byName  map[string]*subLevelEntry
	byFile  map[string]*subLevelEntry
	version uint64
}

func (w *subLevelWorkspace) anyDirty() bool {
	if w == nil {
		return false
	}
	for _, name := range w.order {
		if w.byName[name].dirty() {
			return true
		}
	}
	return false
}

func (e *Editor) hasSubLevels() bool {
	return e != nil && e.subLevels != nil && len(e.subLevels.order) > 0
}

func (e *Editor) subLevelPathToAbs(rel string) string {
	if e == nil {
		return ""
	}
	return e.subLevelPathToAbsFor(rel, e.FilePath)
}

func (e *Editor) subLevelPathToAbsFor(rel, scenePath string) string {
	if e == nil || rel == "" {
		return ""
	}
	if abs, err := e.projectFile(rel); err == nil {
		return abs
	}
	if scenePath != "" {
		// Standalone scene opened without a game.yaml project: resolve relative to the scene's directory or parent if rel already includes the scene's directory.
		sceneDir := filepath.Dir(scenePath)
		cand := filepath.Join(sceneDir, filepath.FromSlash(rel))
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
		parentDir := filepath.Dir(sceneDir)
		candParent := filepath.Join(parentDir, filepath.FromSlash(rel))
		if _, err := os.Stat(candParent); err == nil {
			return candParent
		}
		return cand
	}
	return ""
}

func (e *Editor) loadSubLevelEntry(sl *subLevelEntry) {
	if sl == nil {
		return
	}
	sl.loadErr = nil
	if sl.absPath == "" {
		sl.absPath = e.subLevelPathToAbs(sl.file)
	}
	if sl.absPath != "" {
		data, err := os.ReadFile(sl.absPath)
		if err == nil {
			// Parse standalone sub-levels without Components so cross-sublevel
			// FieldObject references defer validation to the composed scene.
			doc, perr := sceneformat.ParseWith(data, sceneformat.ParseOptions{
				File:          sl.file,
				PhysicsLayers: e.PhysicsLayers(),
			})
			if perr != nil {
				sl.loadErr = perr
				return
			}
			enc, eerr := sceneformat.Encode(doc)
			if eerr != nil {
				sl.loadErr = eerr
				return
			}
			sl.doc = doc
			sl.savedBytes = enc
			return
		} else if !os.IsNotExist(err) {
			sl.loadErr = err
			return
		}
	}
	if sr, ok := e.Resolver.(sceneformat.SceneResolver); ok {
		doc, err := sr.Scene(sl.file)
		if err != nil {
			sl.loadErr = err
			return
		}
		cloned := doc.Clone()
		enc, eerr := sceneformat.Encode(cloned)
		if eerr != nil {
			sl.loadErr = eerr
			return
		}
		sl.doc = cloned
		sl.savedBytes = enc
		return
	}
	if sl.absPath != "" {
		_, err := os.ReadFile(sl.absPath)
		sl.loadErr = err
	} else {
		sl.loadErr = fmt.Errorf("editor: sub-level %q file %q cannot be resolved", sl.name, sl.file)
	}
}

// syncSubLevels reconciles e.subLevels against e.Doc.DataLayers (entries with File != "").
// Existing entries with the same name and file keep their in-memory doc, dirty state,
// loaded/visible/locked flags.
func (e *Editor) syncSubLevels() {
	if e == nil || e.Doc == nil {
		e.subLevels = nil
		e.activeSubLevel = ""
		return
	}
	var fileDLs []sceneformat.DataLayerDoc
	for _, dl := range e.Doc.DataLayers {
		if dl.File != "" {
			fileDLs = append(fileDLs, dl)
		}
	}
	if len(fileDLs) == 0 {
		e.subLevels = nil
		e.activeSubLevel = ""
		return
	}
	old := e.subLevels
	next := &subLevelWorkspace{
		order:  make([]string, 0, len(fileDLs)),
		byName: make(map[string]*subLevelEntry, len(fileDLs)),
		byFile: make(map[string]*subLevelEntry, len(fileDLs)),
	}
	if old != nil {
		next.version = old.version
	}
	for _, dl := range fileDLs {
		var entry *subLevelEntry
		if old != nil {
			if prev := old.byName[dl.Name]; prev != nil && prev.file == dl.File {
				entry = prev
				entry.parent = dl.Parent
				entry.state = dl.EffectiveState()
				entry.editorOnly = dl.EditorOnly
				if entry.absPath == "" {
					entry.absPath = e.subLevelPathToAbs(dl.File)
				}
				if entry.doc == nil {
					e.loadSubLevelEntry(entry)
				}
			}
		}
		if entry == nil {
			entry = &subLevelEntry{
				name:       dl.Name,
				file:       dl.File,
				absPath:    e.subLevelPathToAbs(dl.File),
				parent:     dl.Parent,
				state:      dl.EffectiveState(),
				editorOnly: dl.EditorOnly,
				loaded:     dl.EffectiveState() != sceneformat.DataLayerUnloaded,
				visible:    true,
			}
			// Always parse the sub-level document even when initially unloaded
			// so liveResolver can validate cross-sublevel connections and
			// subLevelHoldsID prevents ID collisions against unloaded files.
			e.loadSubLevelEntry(entry)
		}
		next.order = append(next.order, dl.Name)
		next.byName[dl.Name] = entry
		next.byFile[dl.File] = entry
	}
	e.subLevels = next
	if e.activeSubLevel != "" && next.byName[e.activeSubLevel] == nil {
		e.activeSubLevel = ""
	}
}

// SubLevels returns a snapshot of all file-backed World Layers / Sub-Levels
// declared in the open scene's DataLayers, in declaration order.
func (e *Editor) SubLevels() []SubLevelInfo {
	if e == nil || e.subLevels == nil || len(e.subLevels.order) == 0 {
		return nil
	}
	out := make([]SubLevelInfo, 0, len(e.subLevels.order))
	for _, name := range e.subLevels.order {
		sl := e.subLevels.byName[name]
		if sl == nil {
			continue
		}
		var errStr string
		if sl.loadErr != nil {
			errStr = sl.loadErr.Error()
		}
		out = append(out, SubLevelInfo{
			Name:        sl.name,
			File:        sl.file,
			Parent:      sl.parent,
			State:       sl.state,
			EditorOnly:  sl.editorOnly,
			Loaded:      sl.loaded,
			Visible:     sl.visible,
			Locked:      sl.locked,
			Dirty:       sl.dirty(),
			Active:      e.activeSubLevel == sl.name,
			LoadErr:     errStr,
			ObjectCount: sl.objectCount(),
		})
	}
	return out
}

// ActiveSubLevel returns the name of the active target sub-level for newly
// placed objects, or "" when newly placed objects go into the persistent root scene.
func (e *Editor) ActiveSubLevel() string {
	if e == nil {
		return ""
	}
	return e.activeSubLevel
}

// SetActiveSubLevel chooses the target sub-level for newly placed objects
// ("" targets the persistent root scene).
func (e *Editor) SetActiveSubLevel(name string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if name == "" {
		if e.activeSubLevel != "" {
			e.activeSubLevel = ""
			e.syncActiveTab()
			e.notify()
		}
		return nil
	}
	if e.subLevels == nil || e.subLevels.byName[name] == nil {
		return fmt.Errorf("editor: unknown sub-level %q", name)
	}
	if e.activeSubLevel != name {
		e.activeSubLevel = name
		e.syncActiveTab()
		e.notify()
	}
	return nil
}

// SetSubLevelVisible shows or hides a sub-level in the 2D and 3D viewports
// without modifying any scene file.
func (e *Editor) SetSubLevelVisible(name string, visible bool) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.subLevels == nil {
		return fmt.Errorf("editor: unknown sub-level %q", name)
	}
	sl := e.subLevels.byName[name]
	if sl == nil {
		return fmt.Errorf("editor: unknown sub-level %q", name)
	}
	if sl.visible == visible {
		return nil
	}
	sl.visible = visible
	e.subLevels.version++
	e.applySubLevelHiddenToBuilt(e.Built)
	e.s3d.stale = true
	e.syncActiveTab()
	e.notify()
	return nil
}

// SetSubLevelLoaded loads or unloads a sub-level in the editor's 2D and 3D
// viewports. Unloading a dirty sub-level keeps its unsaved edits in memory so
// reloading restores them without data loss.
func (e *Editor) SetSubLevelLoaded(name string, loaded bool) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.subLevels == nil {
		return fmt.Errorf("editor: unknown sub-level %q", name)
	}
	sl := e.subLevels.byName[name]
	if sl == nil {
		return fmt.Errorf("editor: unknown sub-level %q", name)
	}
	if sl.loaded == loaded {
		return nil
	}
	if loaded && sl.doc == nil {
		e.loadSubLevelEntry(sl)
		if sl.loadErr != nil {
			return sl.loadErr
		}
	}
	sl.loaded = loaded
	e.subLevels.version++
	e.s3d.stale = true
	e.Rebuild()
	e.pruneSelection()
	e.syncActiveTab()
	e.notify()
	return nil
}

// SetSubLevelLocked locks or unlocks a sub-level against viewport picking and
// manipulation in the editor session.
func (e *Editor) SetSubLevelLocked(name string, locked bool) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.subLevels == nil {
		return fmt.Errorf("editor: unknown sub-level %q", name)
	}
	sl := e.subLevels.byName[name]
	if sl == nil {
		return fmt.Errorf("editor: unknown sub-level %q", name)
	}
	if sl.locked == locked {
		return nil
	}
	sl.locked = locked
	e.syncActiveTab()
	e.notify()
	return nil
}

// SubLevelDirty reports whether the named sub-level has unsaved edits.
func (e *Editor) SubLevelDirty(name string) bool {
	if e == nil || e.subLevels == nil {
		return false
	}
	return e.subLevels.byName[name].dirty()
}

// AnySubLevelDirty reports whether any sub-level of the active scene has unsaved edits.
func (e *Editor) AnySubLevelDirty() bool {
	if e == nil || e.subLevels == nil {
		return false
	}
	return e.subLevels.anyDirty()
}

// ObjectSubLevel returns the name of the loaded sub-level that owns object id,
// or "" when id belongs to the persistent root scene or is not found.
func (e *Editor) ObjectSubLevel(id string) string {
	if e == nil || id == "" {
		return ""
	}
	if locateObject(e.Doc, id).obj != nil {
		return ""
	}
	if sl, _, _ := e.locateSubLevelObject(id); sl != nil {
		return sl.name
	}
	return ""
}

func (e *Editor) subLevelDocForFile(relPath string) (*sceneformat.SceneDoc, bool) {
	if e == nil || e.subLevels == nil || relPath == "" {
		return nil, false
	}
	sl := e.subLevels.byFile[relPath]
	if sl == nil {
		return nil, false
	}
	if sl.doc != nil {
		return sl.doc, true
	}
	if !sl.loaded {
		ver := sceneformat.CurrentVersion
		if e.Doc != nil && e.Doc.Version > 0 {
			ver = e.Doc.Version
		}
		return &sceneformat.SceneDoc{Version: ver}, true
	}
	return nil, false
}

// unloadedSubLevels returns the names of the file-backed sub-levels the author unloaded in the editor, or nil when every sub-level is loaded.
func (e *Editor) unloadedSubLevels() map[string]bool {
	if !e.hasSubLevels() {
		return nil
	}
	var out map[string]bool
	for _, name := range e.subLevels.order {
		if sl := e.subLevels.byName[name]; sl != nil && !sl.loaded {
			if out == nil {
				out = make(map[string]bool)
			}
			out[name] = true
		}
	}
	return out
}

// docForEditorBuild returns a copy of doc whose DataLayerDoc.State values
// reflect the editor's current per-sub-level loaded/unloaded toggles so
// BuiltScene and scenemodel.Build honor editor load state while keeping
// cross-sublevel connections valid during Resolve.
func (e *Editor) docForEditorBuild(doc *sceneformat.SceneDoc) *sceneformat.SceneDoc {
	if e == nil || doc == nil || !e.hasSubLevels() || len(doc.DataLayers) == 0 {
		return doc
	}
	needsOverride := false
	for i := range doc.DataLayers {
		dl := &doc.DataLayers[i]
		if dl.File == "" {
			continue
		}
		sl := e.subLevels.byName[dl.Name]
		if sl == nil {
			continue
		}
		eff := dl.EffectiveState()
		if !sl.loaded && eff != sceneformat.DataLayerUnloaded {
			needsOverride = true
			break
		}
		if sl.loaded && eff == sceneformat.DataLayerUnloaded {
			needsOverride = true
			break
		}
	}
	if !needsOverride {
		return doc
	}
	cloned := doc.Clone()
	for i := range cloned.DataLayers {
		dl := &cloned.DataLayers[i]
		if dl.File == "" {
			continue
		}
		sl := e.subLevels.byName[dl.Name]
		if sl == nil {
			continue
		}
		if !sl.loaded {
			dl.State = sceneformat.DataLayerUnloaded
		} else if dl.EffectiveState() == sceneformat.DataLayerUnloaded {
			dl.State = sceneformat.DataLayerActive
		}
	}
	return cloned
}

func (e *Editor) locateSubLevelObject(id string) (*subLevelEntry, objectLoc, string) {
	if e == nil || e.subLevels == nil || id == "" {
		return nil, objectLoc{layer: -1, index: -1}, ""
	}
	for _, name := range e.subLevels.order {
		sl := e.subLevels.byName[name]
		if sl == nil || !sl.loaded || sl.doc == nil {
			continue
		}
		if loc := locateObject(sl.doc, id); loc.obj != nil {
			return sl, loc, sl.doc.Layers[loc.layer].Name
		}
	}
	return nil, objectLoc{layer: -1, index: -1}, ""
}

// findObjectWithLayer finds id in e.Doc or any loaded sub-level, returning the
// mutable ObjectDoc and its layer name.
func (e *Editor) findObjectWithLayer(id string) (*sceneformat.ObjectDoc, string) {
	if e == nil || id == "" {
		return nil, ""
	}
	if loc := locateObject(e.Doc, id); loc.obj != nil {
		return loc.obj, e.Doc.Layers[loc.layer].Name
	}
	if _, loc, layerName := e.locateSubLevelObject(id); loc.obj != nil {
		return loc.obj, layerName
	}
	return nil, ""
}

// findObjectOwnerDoc returns e.Doc when id lives in the persistent root scene,
// or the owning loaded sub-level's *sceneformat.SceneDoc, or nil when not found.
func (e *Editor) findObjectOwnerDoc(id string) *sceneformat.SceneDoc {
	if e == nil || id == "" {
		return nil
	}
	if locateObject(e.Doc, id).obj != nil {
		return e.Doc
	}
	if sl, loc, _ := e.locateSubLevelObject(id); sl != nil && loc.obj != nil {
		return sl.doc
	}
	return nil
}

// objectPathAny returns the ancestor path (root-first, ending with id) inside
// whichever document (persistent root or loaded sub-level) owns id.
func (e *Editor) objectPathAny(id string) []*sceneformat.ObjectDoc {
	owner := e.findObjectOwnerDoc(id)
	if owner == nil {
		return nil
	}
	return objectPath(owner, id)
}

func (e *Editor) checkSubLevelLock(id string) error {
	if e.objectSubLevelLocked(id) {
		return fmt.Errorf("editor: object %q belongs to a locked sub-level", id)
	}
	return nil
}

func (e *Editor) subLevelHoldsID(id string) bool {
	if e == nil || e.subLevels == nil || id == "" {
		return false
	}
	for _, name := range e.subLevels.order {
		sl := e.subLevels.byName[name]
		if sl != nil && sl.doc != nil && docHoldsID(sl.doc, id) {
			return true
		}
	}
	return false
}

func (e *Editor) objectSubLevelHidden(id string) bool {
	if e == nil || e.subLevels == nil || id == "" {
		return false
	}
	sl, _, _ := e.locateSubLevelObject(id)
	return sl != nil && !sl.visible
}

func (e *Editor) objectSubLevelLocked(id string) bool {
	if e == nil || e.subLevels == nil || id == "" {
		return false
	}
	sl, _, _ := e.locateSubLevelObject(id)
	return sl != nil && sl.locked
}

func (e *Editor) objectSubLevelFrozen(id string) bool {
	if e == nil || e.subLevels == nil || id == "" {
		return false
	}
	sl, _, _ := e.locateSubLevelObject(id)
	return sl != nil && (!sl.visible || sl.locked)
}

func (e *Editor) anySubLevelHidden() bool {
	if e == nil || e.subLevels == nil {
		return false
	}
	for _, name := range e.subLevels.order {
		if sl := e.subLevels.byName[name]; sl != nil && sl.loaded && !sl.visible {
			return true
		}
	}
	return false
}

func (e *Editor) applySubLevelHiddenToBuilt(built *sceneformat.BuiltScene) {
	if e == nil || built == nil || e.subLevels == nil {
		return
	}
	for _, name := range e.subLevels.order {
		sl := e.subLevels.byName[name]
		if sl == nil || !sl.loaded || sl.doc == nil {
			continue
		}
		hidden := !sl.visible
		for li := range sl.doc.Layers {
			sceneformat.WalkObjects(sl.doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
				if bo := built.Objects[o.ID]; bo != nil {
					bo.Hidden = hidden
				}
				return true
			})
		}
	}
}

// SaveSubLevel encodes and atomically writes the named sub-level file when it
// has unsaved changes (or does not exist yet on disk), leaving all other
// sub-levels and the persistent root scene untouched.
func (e *Editor) SaveSubLevel(name string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.subLevels == nil {
		return fmt.Errorf("editor: unknown sub-level %q", name)
	}
	sl := e.subLevels.byName[name]
	if sl == nil {
		return fmt.Errorf("editor: unknown sub-level %q", name)
	}
	if sl.doc == nil {
		return nil
	}
	if sl.absPath == "" {
		sl.absPath = e.subLevelPathToAbs(sl.file)
	}
	if sl.absPath == "" {
		return fmt.Errorf("editor: sub-level %q (%q) has no file path to save to", name, sl.file)
	}
	if !sl.dirty() && fileExists(sl.absPath) {
		return nil
	}
	data, err := sceneformat.Encode(sl.doc)
	if err != nil {
		return fmt.Errorf("editor: encode sub-level %q: %w", name, err)
	}
	if err := os.MkdirAll(filepath.Dir(sl.absPath), 0o755); err != nil {
		return err
	}
	if err := e.saveWriter()(sl.absPath, data); err != nil {
		return err
	}
	sl.savedBytes = append([]byte(nil), data...)
	e.filesRev++
	e.snapshotProjectTree()
	e.invalidateProjectIndex()
	e.rebuildDependentTabs(e.activeTabID())
	e.Status = "Saved sub-level " + sl.file
	e.notify()
	e.NotifyAutomationFileChanged(sl.absPath)
	return nil
}

// SaveDirtySubLevels writes ONLY modified sub-level files of the open scene,
// leaving untouched sub-level files and the persistent root scene byte-for-byte
// unchanged on disk. It returns the number of sub-level files written.
func (e *Editor) SaveDirtySubLevels() (int, error) {
	if e == nil || e.subLevels == nil {
		return 0, nil
	}
	n, err := e.saveDirtySubLevelsIn(e.subLevels, e.FilePath)
	if err != nil {
		return n, err
	}
	if n > 0 {
		e.RefreshChangesCount()
		e.recordSaveSucceeded()
		e.notify()
	}
	return n, nil
}

func (e *Editor) saveDirtySubLevelsIn(w *subLevelWorkspace, scenePath string) (int, error) {
	if e == nil || w == nil {
		return 0, nil
	}
	savedCount := 0
	for _, name := range w.order {
		sl := w.byName[name]
		if sl == nil || sl.doc == nil || !sl.dirty() {
			continue
		}
		if sl.absPath == "" {
			sl.absPath = e.subLevelPathToAbsFor(sl.file, scenePath)
		}
		if sl.absPath == "" {
			return savedCount, fmt.Errorf("editor: sub-level %q (%q) has no file path to save to", name, sl.file)
		}
		data, err := sceneformat.Encode(sl.doc)
		if err != nil {
			return savedCount, fmt.Errorf("editor: encode sub-level %q: %w", name, err)
		}
		if err := os.MkdirAll(filepath.Dir(sl.absPath), 0o755); err != nil {
			return savedCount, err
		}
		if err := e.saveWriter()(sl.absPath, data); err != nil {
			return savedCount, err
		}
		sl.savedBytes = append([]byte(nil), data...)
		savedCount++
		e.NotifyAutomationFileChanged(sl.absPath)
	}
	if savedCount > 0 {
		e.filesRev++
		e.snapshotProjectTree()
		e.invalidateProjectIndex()
		e.rebuildDependentTabs(e.activeTabID())
	}
	return savedCount, nil
}

func (e *Editor) subLevelDocByName(name string) (*sceneformat.SceneDoc, error) {
	if name == "" {
		if e.Doc == nil {
			return nil, errors.New("editor: no scene open")
		}
		return e.Doc, nil
	}
	if e.subLevels == nil {
		return nil, fmt.Errorf("editor: unknown sub-level %q", name)
	}
	sl := e.subLevels.byName[name]
	if sl == nil {
		return nil, fmt.Errorf("editor: unknown sub-level %q", name)
	}
	if !sl.loaded || sl.doc == nil {
		return nil, fmt.Errorf("editor: sub-level %q is unloaded", name)
	}
	if sl.locked {
		return nil, fmt.Errorf("editor: sub-level %q is locked", name)
	}
	return sl.doc, nil
}

func (e *Editor) subLevelDocUnchecked(name string) *sceneformat.SceneDoc {
	if name == "" {
		return e.Doc
	}
	if e.subLevels == nil {
		return nil
	}
	if sl := e.subLevels.byName[name]; sl != nil {
		return sl.doc
	}
	return nil
}

func docLayerIndex(doc *sceneformat.SceneDoc, name string) int {
	if doc == nil {
		return -1
	}
	for i := range doc.Layers {
		if doc.Layers[i].Name == name {
			return i
		}
	}
	return -1
}

// placeObjectInSubLevel places obj into the active sub-level as an undoable command.
func (e *Editor) placeObjectInSubLevel(subLevelName, layerName string, obj sceneformat.ObjectDoc) (string, error) {
	targetDoc, err := e.subLevelDocByName(subLevelName)
	if err != nil {
		return "", err
	}
	targetLayer := layerName
	if targetLayer == "" {
		targetLayer = e.ActiveLayer
	}
	if targetLayer == "" && len(targetDoc.Layers) > 0 {
		targetLayer = targetDoc.Layers[0].Name
	}
	if targetLayer == "" {
		targetLayer = "main"
	}

	placed := cloneObjectDoc(obj)
	if placed.Prefab != "" {
		if pf, ok := e.Prefabs[placed.Prefab]; ok {
			applyPrefabDefaults(&placed, pf)
		}
	}
	if placed.ID == "" {
		base := placed.Name
		if base == "" && placed.Prefab != "" {
			base = placed.Prefab
		}
		if base == "" && placed.Sprite != nil {
			base = placed.Sprite.Frame
		}
		placed.ID = e.generateObjectID(base)
	}
	var invalid error
	sceneformat.WalkObjects([]sceneformat.ObjectDoc{placed}, func(o, _ *sceneformat.ObjectDoc) bool {
		invalid = validateObjectForEditor(o)
		return invalid == nil
	})
	if invalid != nil {
		return "", invalid
	}
	if err := sceneformat.CheckObjectTree(&placed); err != nil {
		return "", err
	}
	if e.components != nil {
		if err := e.validatePlacedObjectComponents(&placed); err != nil {
			return "", err
		}
	}

	placedIDs := make(map[string]struct{})
	var dupID string
	sceneformat.WalkObjects([]sceneformat.ObjectDoc{placed}, func(o, _ *sceneformat.ObjectDoc) bool {
		if _, seen := placedIDs[o.ID]; seen || e.objectIDInUse(o.ID) {
			dupID = o.ID
			return false
		}
		placedIDs[o.ID] = struct{}{}
		return true
	})
	if dupID != "" {
		return "", fmt.Errorf("editor: duplicate object id %q", dupID)
	}

	cmd := &placeSubLevelObjectCmd{
		ed:              e,
		subLevel:        subLevelName,
		layerName:       targetLayer,
		obj:             placed,
		prevSelected:    e.SelectedID,
		prevSelectedIDs: e.SelectedIDs(),
	}
	e.History.Execute(cmd)
	return placed.ID, nil
}

type placeSubLevelObjectCmd struct {
	ed              *Editor
	subLevel        string
	layerName       string
	obj             sceneformat.ObjectDoc
	prevSelected    string
	prevSelectedIDs []string
	createdLayer    bool
}

func (c *placeSubLevelObjectCmd) Label() string { return "Place " + c.obj.ID }

func (c *placeSubLevelObjectCmd) Do() {
	doc := c.ed.subLevelDocUnchecked(c.subLevel)
	if doc == nil {
		return
	}
	li := docLayerIndex(doc, c.layerName)
	c.createdLayer = false
	if li < 0 {
		doc.Layers = append(doc.Layers, sceneformat.LayerDoc{Name: c.layerName, Space: sceneformat.SpaceWorld})
		li = len(doc.Layers) - 1
		c.createdLayer = true
	}
	doc.Layers[li].Objects = append(doc.Layers[li].Objects, cloneObjectDoc(c.obj))
	if c.ed.subLevels != nil {
		c.ed.subLevels.version++
	}
	c.ed.setSelectionQuiet([]string{c.obj.ID}, c.obj.ID)
	c.ed.Status = "Placed " + c.obj.ID + " in " + c.subLevel
}

func (c *placeSubLevelObjectCmd) Undo() {
	doc := c.ed.subLevelDocUnchecked(c.subLevel)
	if doc == nil {
		return
	}
	li := docLayerIndex(doc, c.layerName)
	if li >= 0 {
		objs := doc.Layers[li].Objects
		for i := len(objs) - 1; i >= 0; i-- {
			if objs[i].ID == c.obj.ID {
				doc.Layers[li].Objects = slices.Delete(objs, i, i+1)
				break
			}
		}
		if c.createdLayer && len(doc.Layers[li].Objects) == 0 {
			doc.Layers = slices.Delete(doc.Layers, li, li+1)
		}
	}
	if c.ed.subLevels != nil {
		c.ed.subLevels.version++
	}
	c.ed.setSelectionQuiet(c.prevSelectedIDs, c.prevSelected)
	c.ed.Status = "Undid place " + c.obj.ID
}

// deleteObjectInSubLevel removes object id from its owning loaded sub-level as an undoable command.
func (e *Editor) deleteObjectInSubLevel(id string) (bool, error) {
	sl, loc, layerName := e.locateSubLevelObject(id)
	if sl == nil || loc.obj == nil {
		return false, nil
	}
	if sl.locked {
		return true, fmt.Errorf("editor: sub-level %q is locked", sl.name)
	}
	cmd := &deleteSubLevelObjectCmd{
		ed:              e,
		subLevel:        sl.name,
		layerName:       layerName,
		index:           loc.index,
		obj:             cloneObjectDoc(*loc.obj),
		prevSelected:    e.SelectedID,
		prevSelectedIDs: e.SelectedIDs(),
	}
	if loc.parent != nil {
		cmd.parent = loc.parent.ID
	}
	e.History.Execute(cmd)
	return true, nil
}

type deleteSubLevelObjectCmd struct {
	ed              *Editor
	subLevel        string
	layerName       string
	parent          string
	index           int
	obj             sceneformat.ObjectDoc
	prevSelected    string
	prevSelectedIDs []string
}

func (c *deleteSubLevelObjectCmd) Label() string { return "Delete " + c.obj.ID }

func (c *deleteSubLevelObjectCmd) Do() {
	doc := c.ed.subLevelDocUnchecked(c.subLevel)
	if doc == nil {
		return
	}
	removeSubLevelObjectFromDoc(doc, c.layerName, c.parent, c.obj.ID)
	if c.ed.subLevels != nil {
		c.ed.subLevels.version++
	}
	c.ed.Status = "Deleted " + c.obj.ID
}

func (c *deleteSubLevelObjectCmd) Undo() {
	doc := c.ed.subLevelDocUnchecked(c.subLevel)
	if doc == nil {
		return
	}
	insertSubLevelObjectIntoDoc(doc, c.layerName, c.parent, c.index, cloneObjectDoc(c.obj))
	if c.ed.subLevels != nil {
		c.ed.subLevels.version++
	}
	c.ed.setSelectionQuiet(c.prevSelectedIDs, c.prevSelected)
	c.ed.Status = "Restored " + c.obj.ID
}

func removeSubLevelObjectFromDoc(doc *sceneformat.SceneDoc, layerName, parentID, objID string) {
	if doc == nil {
		return
	}
	if parentID != "" {
		if ploc := locateObject(doc, parentID); ploc.obj != nil {
			for i := range ploc.obj.Children {
				if ploc.obj.Children[i].ID == objID {
					ploc.obj.Children = slices.Delete(ploc.obj.Children, i, i+1)
					if len(ploc.obj.Children) == 0 {
						ploc.obj.Children = nil
					}
					return
				}
			}
		}
		return
	}
	li := docLayerIndex(doc, layerName)
	if li < 0 {
		return
	}
	for i := range doc.Layers[li].Objects {
		if doc.Layers[li].Objects[i].ID == objID {
			doc.Layers[li].Objects = slices.Delete(doc.Layers[li].Objects, i, i+1)
			if len(doc.Layers[li].Objects) == 0 {
				doc.Layers[li].Objects = nil
			}
			return
		}
	}
}

func insertSubLevelObjectIntoDoc(doc *sceneformat.SceneDoc, layerName, parentID string, index int, obj sceneformat.ObjectDoc) bool {
	if doc == nil {
		return false
	}
	if parentID != "" {
		if ploc := locateObject(doc, parentID); ploc.obj != nil {
			if index < 0 || index > len(ploc.obj.Children) {
				index = len(ploc.obj.Children)
			}
			ploc.obj.Children = slices.Insert(ploc.obj.Children, index, obj)
			return false
		}
	}
	li := docLayerIndex(doc, layerName)
	created := false
	if li < 0 {
		doc.Layers = append(doc.Layers, sceneformat.LayerDoc{Name: layerName, Space: sceneformat.SpaceWorld})
		li = len(doc.Layers) - 1
		created = true
	}
	if index < 0 || index > len(doc.Layers[li].Objects) {
		index = len(doc.Layers[li].Objects)
	}
	doc.Layers[li].Objects = slices.Insert(doc.Layers[li].Objects, index, obj)
	return created
}

type subLevelMoveItem struct {
	objID          string
	fromSubLevel   string
	fromLayer      string
	fromParent     string
	fromIndex      int
	toLayer        string
	origObj        sceneformat.ObjectDoc
	movedObj       sceneformat.ObjectDoc
	createdToLayer bool
}

type moveObjectsSubLevelCmd struct {
	ed       *Editor
	toSub    string
	items    []subLevelMoveItem
	selID    string
	selIDs   []string
	labelStr string
}

func (c *moveObjectsSubLevelCmd) Label() string { return c.labelStr }

func (c *moveObjectsSubLevelCmd) Do() {
	dst := c.ed.subLevelDocUnchecked(c.toSub)
	if dst == nil {
		return
	}
	for i := range c.items {
		it := &c.items[i]
		src := c.ed.subLevelDocUnchecked(it.fromSubLevel)
		if src == nil {
			continue
		}
		removeSubLevelObjectFromDoc(src, it.fromLayer, it.fromParent, it.objID)
		it.createdToLayer = insertSubLevelObjectIntoDoc(dst, it.toLayer, "", -1, cloneObjectDoc(it.movedObj))
	}
	if c.ed.subLevels != nil {
		c.ed.subLevels.version++
	}
	c.ed.setSelectionQuiet(c.selIDs, c.selID)
	targetLabel := c.toSub
	if targetLabel == "" {
		targetLabel = "persistent scene"
	}
	c.ed.Status = fmt.Sprintf("Moved %d object(s) to %s", len(c.items), targetLabel)
}

func (c *moveObjectsSubLevelCmd) Undo() {
	dst := c.ed.subLevelDocUnchecked(c.toSub)
	if dst == nil {
		return
	}
	for i := len(c.items) - 1; i >= 0; i-- {
		it := &c.items[i]
		removeSubLevelObjectFromDoc(dst, it.toLayer, "", it.objID)
		if it.createdToLayer {
			if li := docLayerIndex(dst, it.toLayer); li >= 0 && len(dst.Layers[li].Objects) == 0 {
				dst.Layers = slices.Delete(dst.Layers, li, li+1)
			}
		}
		if src := c.ed.subLevelDocUnchecked(it.fromSubLevel); src != nil {
			insertSubLevelObjectIntoDoc(src, it.fromLayer, it.fromParent, it.fromIndex, cloneObjectDoc(it.origObj))
		}
	}
	if c.ed.subLevels != nil {
		c.ed.subLevels.version++
	}
	c.ed.setSelectionQuiet(c.selIDs, c.selID)
	c.ed.Status = "Undid sub-level move"
}

// MoveObjectsToSubLevel moves the named objects between the persistent root
// scene ("") and any loaded, unlocked sub-level as one undoable History step.
func (e *Editor) MoveObjectsToSubLevel(ids []string, targetSubLevel string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if e.playing {
		return ErrPlaying
	}
	if e.HistoryPreviewActive() {
		return ErrHistoryPreview
	}
	if len(ids) == 0 {
		return errors.New("editor: no objects to move")
	}
	if _, err := e.subLevelDocByName(targetSubLevel); err != nil {
		return err
	}

	seen := make(map[string]struct{}, len(ids))
	var uniqueIDs []string
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		uniqueIDs = append(uniqueIDs, id)
	}
	if len(uniqueIDs) == 0 {
		return errors.New("editor: no objects to move")
	}

	var items []subLevelMoveItem
	for _, id := range uniqueIDs {
		if err := e.checkAgentTouchLockSubtree(id); err != nil {
			return err
		}
		var (
			fromSub   string
			loc       objectLoc
			layerName string
		)
		if rootLoc := locateObject(e.Doc, id); rootLoc.obj != nil {
			fromSub = ""
			loc = rootLoc
			layerName = e.Doc.Layers[rootLoc.layer].Name
		} else if sl, slLoc, slLayer := e.locateSubLevelObject(id); sl != nil && slLoc.obj != nil {
			if sl.locked {
				return fmt.Errorf("editor: sub-level %q is locked", sl.name)
			}
			fromSub = sl.name
			loc = slLoc
			layerName = slLayer
		} else {
			return fmt.Errorf("editor: object %q not found in persistent scene or loaded sub-levels", id)
		}
		if fromSub == targetSubLevel {
			continue
		}
		// Skip objects whose ancestor is already included in uniqueIDs so subtrees move intact once.
		origObj := cloneObjectDoc(*loc.obj)
		movedObj := cloneObjectDoc(*loc.obj)
		if loc.parent != nil {
			srcDoc := e.subLevelDocUnchecked(fromSub)
			ancPath := objectPath(srcDoc, id)
			ancSelected := false
			for _, anc := range ancPath[:len(ancPath)-1] {
				if _, ok := seen[anc.ID]; ok {
					ancSelected = true
					break
				}
			}
			if ancSelected {
				continue
			}
			// Bake parent world transform into the moved top-level copy so it keeps its world position.
			if len(ancPath) > 1 {
				kept, err := keepWorldTransform(ancPath[:len(ancPath)-1], nil, loc.obj)
				if err != nil {
					return fmt.Errorf("editor: cannot move child object %q to sub-level: %w", id, err)
				}
				kept.apply(&movedObj)
			}
		}
		parentID := ""
		if loc.parent != nil {
			parentID = loc.parent.ID
		}
		items = append(items, subLevelMoveItem{
			objID:        id,
			fromSubLevel: fromSub,
			fromLayer:    layerName,
			fromParent:   parentID,
			fromIndex:    loc.index,
			toLayer:      layerName,
			origObj:      origObj,
			movedObj:     movedObj,
		})
	}
	if len(items) == 0 {
		return nil
	}

	targetName := targetSubLevel
	if targetName == "" {
		targetName = "Persistent"
	}
	e.History.Execute(&moveObjectsSubLevelCmd{
		ed:       e,
		toSub:    targetSubLevel,
		items:    items,
		selID:    e.SelectedID,
		selIDs:   e.SelectedIDs(),
		labelStr: fmt.Sprintf("Move %d object(s) to %s", len(items), targetName),
	})
	return nil
}

// MoveSelectedToSubLevel moves all currently selected objects into targetSubLevel
// ("" for the persistent root scene) as one undoable command.
func (e *Editor) MoveSelectedToSubLevel(targetSubLevel string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	ids := e.SelectedIDs()
	if len(ids) == 0 && e.SelectedID != "" {
		ids = []string{e.SelectedID}
	}
	return e.MoveObjectsToSubLevel(ids, targetSubLevel)
}

func subLevelShortFile(rel string) string {
	if rel == "" {
		return ""
	}
	return path.Base(rel)
}

func (e *Editor) subLevelsRev() uint64 {
	if e == nil || e.subLevels == nil {
		return 0
	}
	return e.subLevels.version
}
