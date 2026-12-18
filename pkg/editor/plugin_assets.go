package editor

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

// ImportInput is passed to AssetImporter.Import when the editor imports an asset owned by an enabled plugin.
type ImportInput struct {
	// ProjectRoot is the absolute path of the open project's root directory (the folder holding game.yaml).
	ProjectRoot string
	// Path is the clean slash-separated path of the source asset relative to ProjectRoot.
	Path string
	// SidecarPath is the clean slash-separated path of the asset's *.import.yaml sidecar relative to ProjectRoot.
	SidecarPath string
	// Settings holds the asset's resolved importer settings validated against AssetImporter.Settings, with declared defaults filled in.
	Settings map[string]any
	// Root is an os.Root scoped to ProjectRoot so the importer can read source files and write outputs confined inside the project.
	Root *os.Root
}

// ImportResult reports the project-relative files written by AssetImporter.Import.
type ImportResult struct {
	// Outputs lists the clean slash-separated paths, relative to ProjectRoot, of the plain-text or binary media files written by Import.
	// Every output must stay inside ProjectRoot (no ".." or symlink escape), exist as a regular file, and satisfy the repository's text-or-media rule.
	Outputs []string
}

// AssetImporter is a custom asset importer contributed by an editor plugin, active only while the plugin is on.
type AssetImporter struct {
	// ID identifies the importer within its plugin; the sidecar names it as "<plugin>.<id>".
	// It must be non-empty and contain no spaces, dots, or control characters.
	ID string
	// Extensions lists the lower-case file suffixes this importer handles, each starting with "." (such as ".skel.json" or ".ink"). A suffix ending in a built-in image, audio, font, or model extension (such as ".png" or ".hero.gltf") is refused.
	Extensions []string
	// Label is the asset drawer and inspector kind label shown for files handled by this importer, such as "Skeleton".
	Label string
	// LabelKey is an optional localization key in the plugin's catalog used in place of Label when present.
	LabelKey string
	// Settings declares the typed, range-checked settings shown in the import inspector and stored under plugin.settings in the *.import.yaml sidecar. Each field's Kind must be FieldBool, FieldInt, FieldFloat, FieldString, or FieldStringList; RegisterPlugin refuses any other kind.
	Settings []sceneformat.Field
	// Import imports the source file named by in.Path using in.Settings, writing only plain-text or binary media outputs inside the project root and returning their project-relative paths in ImportResult.Outputs.
	// ReimportAsset calls Import off the UI goroutine and cancels ctx when the build is cancelled, so Import must not touch the Editor and should return promptly once ctx is done.
	Import func(ctx context.Context, in ImportInput) (ImportResult, error)

	reg *sceneformat.ComponentRegistry
}

// AssetPreview is a custom thumbnail/preview renderer contributed by an editor plugin, active only while the plugin is on.
type AssetPreview struct {
	// Extensions lists the lower-case file suffixes this preview renders, each starting with "." (such as ".skel.json" or ".ink").
	Extensions []string
	// Draw paints a preview of the project-relative asset at path into d within (0, 0, w, h).
	// Returning false falls back to the editor's built-in preview.
	Draw func(ed *Editor, d *core.Drawing, path string, w, h float32) bool
}

// allowedBinaryMediaExtensions are binary media formats that AGENTS.md allows on disk (images, audio, fonts, model buffers, compressed textures).
var allowedBinaryMediaExtensions = map[string]bool{
	".png":   true,
	".jpg":   true,
	".jpeg":  true,
	".webp":  true,
	".gif":   true,
	".bmp":   true,
	".ktx2":  true,
	".dds":   true,
	".astc":  true,
	".basis": true,
	".qoi":   true,
	".wav":   true,
	".ogg":   true,
	".mp3":   true,
	".flac":  true,
	".aac":   true,
	".m4a":   true,
	".opus":  true,
	".ttf":   true,
	".otf":   true,
	".woff":  true,
	".woff2": true,
	".glb":   true,
	".bin":   true,
}

// refusedBinaryExtensions are binary container/serialization extensions refused even if their bytes happen to be UTF-8.
var refusedBinaryExtensions = map[string]bool{
	".gob":     true,
	".exe":     true,
	".dll":     true,
	".dylib":   true,
	".so":      true,
	".a":       true,
	".o":       true,
	".wasm":    true,
	".zip":     true,
	".tar":     true,
	".gz":      true,
	".zst":     true,
	".db":      true,
	".sqlite":  true,
	".sqlite3": true,
	".pb":      true,
	".cbor":    true,
	".msgpack": true,
	".bson":    true,
	".dat":     true,
}

func validatePluginExtension(ext string) error {
	if ext == "" || !strings.HasPrefix(ext, ".") || len(ext) < 2 {
		return fmt.Errorf("extension %q must start with '.' and have at least one character", ext)
	}
	if strings.ToLower(ext) != ext {
		return fmt.Errorf("extension %q must be lower-case", ext)
	}
	if strings.HasSuffix(ext, ".") || strings.Contains(ext, "..") {
		return fmt.Errorf("extension %q must not end with '.' or contain '..'", ext)
	}
	if strings.ContainsAny(ext, `/\`) {
		return fmt.Errorf("extension %q must not contain path separators", ext)
	}
	if strings.IndexFunc(ext, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("extension %q must have no spaces or control characters", ext)
	}
	if ext == importsettings.Suffix || ext == ".source.yaml" || ext == ".source.yml" {
		return fmt.Errorf("extension %q is reserved for sidecar files", ext)
	}
	return nil
}

func validateAndPreparePluginImporters(p *Plugin, where string) ([]AssetImporter, error) {
	if len(p.Importers) == 0 {
		return nil, nil
	}
	ids := make(map[string]struct{}, len(p.Importers))
	exts := make(map[string]string)
	out := make([]AssetImporter, len(p.Importers))
	for i, imp := range p.Importers {
		switch {
		case imp.ID == "":
			return nil, fmt.Errorf("%s: importer %d has no ID", where, i)
		case strings.Contains(imp.ID, "."):
			return nil, fmt.Errorf("%s: importer ID %q must not contain '.'", where, imp.ID)
		case strings.ContainsAny(imp.ID, `/\`):
			return nil, fmt.Errorf("%s: importer ID %q must not contain path separators", where, imp.ID)
		case strings.IndexFunc(imp.ID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0:
			return nil, fmt.Errorf("%s: importer ID %q must have no spaces or control characters", where, imp.ID)
		case strings.TrimSpace(imp.Label) == "" && strings.TrimSpace(imp.LabelKey) == "":
			return nil, fmt.Errorf("%s: importer %q has no label", where, imp.ID)
		case len(imp.Extensions) == 0:
			return nil, fmt.Errorf("%s: importer %q must declare at least one extension", where, imp.ID)
		case imp.Import == nil:
			return nil, fmt.Errorf("%s: importer %q has no Import function", where, imp.ID)
		}
		fullID := p.Name + "." + imp.ID
		if _, _, ok := importsettings.SplitImporter(fullID); !ok {
			return nil, fmt.Errorf("%s: importer identifier %q is not a valid \"<plugin>.<id>\" name", where, fullID)
		}
		if _, dup := ids[imp.ID]; dup {
			return nil, fmt.Errorf("%s: two importers have ID %q", where, imp.ID)
		}
		ids[imp.ID] = struct{}{}
		for _, ext := range imp.Extensions {
			if err := validatePluginExtension(ext); err != nil {
				return nil, fmt.Errorf("%s: importer %q: %w", where, imp.ID, err)
			}
			// Built-in formats stay on the `go tool game assets` route: the CLI only treats a file as plugin-owned once its sidecar names a plugin, so letting a plugin importer claim ".png" would make the editor and the CLI disagree about who imports it.
			if kind := AssetImportKindFor("x" + ext); kind != AssetImportNone {
				return nil, fmt.Errorf("%s: importer %q: extension %q is handled by the built-in %s importer", where, imp.ID, ext, kind)
			}
			if prev, dup := exts[ext]; dup {
				return nil, fmt.Errorf("%s: extension %q is claimed by both importer %q and %q", where, ext, prev, imp.ID)
			}
			exts[ext] = imp.ID
		}
		for _, f := range imp.Settings {
			switch f.Kind {
			case sceneformat.FieldBool, sceneformat.FieldInt, sceneformat.FieldFloat, sceneformat.FieldString, sceneformat.FieldStringList:
			default:
				return nil, fmt.Errorf("%s: importer %q setting %q has kind %s; import settings support only bool, int, float, string, and []string", where, imp.ID, f.Name, f.Kind)
			}
		}
		reg := sceneformat.NewComponentRegistry()
		if err := reg.Register(sceneformat.ComponentType{
			Name:   fullID,
			Fields: imp.Settings,
		}); err != nil {
			return nil, fmt.Errorf("%s: importer %q settings: %w", where, imp.ID, err)
		}
		ct, _ := reg.Lookup(fullID)
		cloned := imp
		cloned.Extensions = slices.Clone(imp.Extensions)
		cloned.Settings = ct.Fields
		cloned.reg = reg
		out[i] = cloned
	}
	return out, nil
}

func validateAndClonePluginPreviews(p *Plugin, where string) ([]AssetPreview, error) {
	if len(p.Previews) == 0 {
		return nil, nil
	}
	exts := make(map[string]int)
	out := make([]AssetPreview, len(p.Previews))
	for i, prev := range p.Previews {
		if len(prev.Extensions) == 0 {
			return nil, fmt.Errorf("%s: preview %d must declare at least one extension", where, i)
		}
		if prev.Draw == nil {
			return nil, fmt.Errorf("%s: preview %d has no Draw function", where, i)
		}
		for _, ext := range prev.Extensions {
			if err := validatePluginExtension(ext); err != nil {
				return nil, fmt.Errorf("%s: preview %d: %w", where, i, err)
			}
			if prevIdx, dup := exts[ext]; dup {
				return nil, fmt.Errorf("%s: preview extension %q is claimed by both preview %d and %d", where, ext, prevIdx, i)
			}
			exts[ext] = i
		}
		cloned := prev
		cloned.Extensions = slices.Clone(prev.Extensions)
		out[i] = cloned
	}
	return out, nil
}

// matchExtensionSuffix reports whether the lower-case base filename of relPath matches ext (e.g. ".skel.json" or ".ink").
// A file named literally ".ink" does not match ".ink"; there must be at least one character before the extension.
func matchExtensionSuffix(relPath, ext string) bool {
	if relPath == "" || ext == "" {
		return false
	}
	base := strings.ToLower(path.Base(strings.ReplaceAll(relPath, "\\", "/")))
	return len(base) > len(ext) && strings.HasSuffix(base, ext)
}

// matchPluginImporter finds the enabled plugin importer claiming relPath, preferring the longest matching extension suffix.
func (e *Editor) matchPluginImporter(relPath string) (*Plugin, *AssetImporter, bool) {
	if e == nil || relPath == "" || importsettings.IsSidecar(relPath) || importsettings.IsAssetSource(relPath) {
		return nil, nil, false
	}
	var bestPlug *Plugin
	var bestImp *AssetImporter
	bestLen := 0
	for _, p := range e.activePlugins() {
		for i := range p.Importers {
			imp := &p.Importers[i]
			for _, ext := range imp.Extensions {
				if len(ext) > bestLen && matchExtensionSuffix(relPath, ext) {
					bestLen = len(ext)
					bestPlug = p
					bestImp = imp
				}
			}
		}
	}
	if bestImp == nil {
		return nil, nil, false
	}
	return bestPlug, bestImp, true
}

// matchPluginPreview finds the enabled plugin preview claiming relPath, preferring the longest matching extension suffix.
func (e *Editor) matchPluginPreview(relPath string) (*Plugin, *AssetPreview, bool) {
	if e == nil || relPath == "" || importsettings.IsSidecar(relPath) || importsettings.IsAssetSource(relPath) {
		return nil, nil, false
	}
	var bestPlug *Plugin
	var bestPrev *AssetPreview
	bestLen := 0
	for _, p := range e.activePlugins() {
		for i := range p.Previews {
			prev := &p.Previews[i]
			for _, ext := range prev.Extensions {
				if len(ext) > bestLen && matchExtensionSuffix(relPath, ext) {
					bestLen = len(ext)
					bestPlug = p
					bestPrev = prev
				}
			}
		}
	}
	if bestPrev == nil {
		return nil, nil, false
	}
	return bestPlug, bestPrev, true
}

// AssetImporterFor returns the plugin name and a copy of the active plugin's AssetImporter claiming relPath, or false when no enabled plugin claims it.
func (e *Editor) AssetImporterFor(relPath string) (string, AssetImporter, bool) {
	plug, imp, ok := e.matchPluginImporter(relPath)
	if !ok {
		return "", AssetImporter{}, false
	}
	cp := *imp
	cp.Extensions = slices.Clone(imp.Extensions)
	cp.Settings = cloneSceneFields(imp.Settings)
	return plug.Name, cp, true
}

// AssetPreviewFor returns the plugin name and a copy of the active plugin's AssetPreview claiming relPath, or false when no enabled plugin claims it.
func (e *Editor) AssetPreviewFor(relPath string) (string, AssetPreview, bool) {
	plug, prev, ok := e.matchPluginPreview(relPath)
	if !ok {
		return "", AssetPreview{}, false
	}
	cp := *prev
	cp.Extensions = slices.Clone(prev.Extensions)
	return plug.Name, cp, true
}

// isPluginAssetPath reports whether relPath is claimed by any enabled plugin's importer or preview.
func (e *Editor) isPluginAssetPath(relPath string) bool {
	if _, _, ok := e.matchPluginImporter(relPath); ok {
		return true
	}
	_, _, ok := e.matchPluginPreview(relPath)
	return ok
}

// hasPluginSidecarOnDisk reports whether a readable *.import.yaml sidecar beside clean exists on disk and declares a plugin section.
func (e *Editor) hasPluginSidecarOnDisk(clean string) bool {
	if e == nil || e.Project == nil || e.ProjectPath == "" || clean == "" {
		return false
	}
	f, exists, err := e.AssetImportSettings(clean)
	return exists && err == nil && f != nil && f.Plugin != nil
}

// drawPluginAssetPreview invokes the active plugin preview for relPath if one is registered, returning true when it handled drawing.
func (e *Editor) drawPluginAssetPreview(d *core.Drawing, relPath string, w, h float32) bool {
	if e == nil || d == nil || relPath == "" {
		return false
	}
	_, prev, ok := e.matchPluginPreview(relPath)
	if !ok || prev.Draw == nil {
		return false
	}
	return prev.Draw(e, d, relPath, w, h)
}

// DrawAssetPreview paints the active plugin preview for relPath into d within (0, 0, w, h), returning true if a plugin handled drawing or false to fall back to the built-in preview.
func (e *Editor) DrawAssetPreview(d *core.Drawing, relPath string, w, h float32) bool {
	return e.drawPluginAssetPreview(d, relPath, w, h)
}

// RunAssetImporter runs the enabled plugin AssetImporter claiming relPath with its validated settings (from the *.import.yaml sidecar overlaid on declared defaults), enforcing that every returned output stays inside the project root and is a plain-text or allowed binary media file. It runs the importer on the caller's goroutine; ReimportAsset runs it off the UI goroutine instead.
func (e *Editor) RunAssetImporter(ctx context.Context, relPath string) (ImportResult, error) {
	job, err := e.preparePluginImport(relPath)
	if err != nil {
		return ImportResult{}, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	outputs, err := job.run(ctx)
	if err != nil {
		return ImportResult{}, err
	}
	e.afterPluginImport()
	return ImportResult{Outputs: outputs}, nil
}

// pluginImportJob is one plugin AssetImporter call resolved on the UI goroutine by preparePluginImport; run touches only the job, never the Editor, so it may execute on any goroutine.
type pluginImportJob struct {
	fullID string
	imp    *AssetImporter
	in     ImportInput
	root   *os.Root
}

// preparePluginImport resolves the importer, settings, and source file for relPath. It reads editor state and must run on the UI goroutine.
func (e *Editor) preparePluginImport(relPath string) (*pluginImportJob, error) {
	if e == nil || e.Project == nil || e.ProjectPath == "" {
		return nil, ErrNoProject
	}
	if e.playing {
		return nil, ErrPlaying
	}
	clean, err := normalizeProjectAssetPath(relPath)
	if err != nil {
		return nil, err
	}
	plug, imp, ok := e.matchPluginImporter(clean)
	if !ok {
		if f, exists, serr := e.AssetImportSettings(clean); exists && serr == nil && f != nil && f.Plugin != nil {
			reqPlug, _, _ := importsettings.SplitImporter(f.Plugin.Importer)
			return nil, fmt.Errorf("editor: %s requires plugin %q (%s)", clean, reqPlug, f.Plugin.Importer)
		}
		return nil, fmt.Errorf("editor: no enabled plugin importer handles %q", clean)
	}
	fullID := plug.Name + "." + imp.ID

	var rawSettings map[string]any
	sidecar, exists, sidecarErr := e.AssetImportSettings(clean)
	if sidecarErr != nil {
		return nil, fmt.Errorf("%s: %w", importsettings.Path(clean), sidecarErr)
	}
	if exists && sidecar != nil && sidecar.Plugin != nil {
		if sidecar.Plugin.Importer != fullID {
			return nil, fmt.Errorf("editor: %s sidecar names importer %q, but active plugin importer is %q", clean, sidecar.Plugin.Importer, fullID)
		}
		rawSettings = sidecar.Plugin.Settings
	}
	resolved, err := imp.reg.Resolve(fullID, rawSettings)
	if err != nil {
		return nil, fmt.Errorf("editor: %s plugin settings: %w", clean, err)
	}

	projectRoot := filepath.Dir(e.ProjectPath)
	root, err := os.OpenRoot(projectRoot)
	if err != nil {
		return nil, fmt.Errorf("editor: open project root: %w", err)
	}

	info, err := lstatNoSymlinks(root, clean)
	if err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("editor: source asset %q is not accessible inside the project root: %w", clean, err)
	}
	if !info.Mode().IsRegular() {
		_ = root.Close()
		return nil, fmt.Errorf("editor: source asset %q must be a regular file", clean)
	}

	return &pluginImportJob{
		fullID: fullID,
		imp:    imp,
		in: ImportInput{
			ProjectRoot: projectRoot,
			Path:        clean,
			SidecarPath: importsettings.Path(clean),
			Settings:    resolved,
			Root:        root,
		},
		root: root,
	}, nil
}

// run calls the importer and validates its outputs, closing the job's project root when done.
func (j *pluginImportJob) run(ctx context.Context) ([]string, error) {
	defer func() { _ = j.root.Close() }()
	res, err := j.imp.Import(ctx, j.in)
	if err != nil {
		return nil, err
	}
	validated, err := validatePluginImportOutputs(j.root, res.Outputs)
	if err != nil {
		return nil, fmt.Errorf("editor: importer %s: %w", j.fullID, err)
	}
	return validated, nil
}

// afterPluginImport refreshes the file listing, asset drawer, 3D build, project index, and Problems after an importer wrote outputs. It must run on the UI goroutine.
func (e *Editor) afterPluginImport() {
	e.filesRev++
	e.assetsRev++
	e.assetDrawer.drawerRev++
	e.invalidate3DBuild()
	e.invalidateProjectIndex()
	e.notify()
	e.CheckProblems()
}

// lstatNoSymlinks inspects clean inside root component by component using Lstat, refusing any symlink along the path.
func lstatNoSymlinks(root *os.Root, clean string) (fs.FileInfo, error) {
	parts := strings.Split(clean, "/")
	cur := ""
	for i, part := range parts {
		if i == 0 {
			cur = part
		} else {
			cur += "/" + part
		}
		info, err := root.Lstat(cur)
		if err != nil {
			return nil, err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("symlink %q is not allowed", cur)
		}
		if i == len(parts)-1 {
			return info, nil
		}
	}
	return nil, fs.ErrInvalid
}

func validatePluginImportOutputs(root *os.Root, outputs []string) ([]string, error) {
	seen := make(map[string]struct{}, len(outputs))
	out := make([]string, 0, len(outputs))
	for _, raw := range outputs {
		if raw == "" || strings.Contains(raw, "\\") || filepath.IsAbs(raw) || filepath.VolumeName(raw) != "" {
			return nil, fmt.Errorf("output path %q must be a slash-separated path relative to the project root", raw)
		}
		clean := path.Clean(raw)
		if !fs.ValidPath(clean) || clean == "." {
			return nil, fmt.Errorf("output path %q escapes the project root", raw)
		}
		if importsettings.IsSidecar(clean) || importsettings.IsAssetSource(clean) {
			return nil, fmt.Errorf("output path %q must not overwrite a sidecar file", clean)
		}
		info, err := lstatNoSymlinks(root, clean)
		if err != nil {
			return nil, fmt.Errorf("output %q is not accessible inside the project root: %w", clean, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("output %q must be a regular file", clean)
		}
		ext := strings.ToLower(path.Ext(clean))
		if refusedBinaryExtensions[ext] {
			return nil, fmt.Errorf("output %q has disallowed binary extension %q; plugin importers may only write plain-text or media files", clean, ext)
		}
		if !allowedBinaryMediaExtensions[ext] {
			data, err := root.ReadFile(clean)
			if err != nil {
				return nil, fmt.Errorf("read output %q: %w", clean, err)
			}
			if bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
				return nil, fmt.Errorf("output %q is binary (%q is not an allowed media extension); plugin importers may only write plain-text or media files", clean, ext)
			}
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out, nil
}

// SetPluginImportSetting validates value against the active plugin importer's declared Settings field and writes it under plugin.settings in relPath's version 2 sidecar as one undoable step.
func (e *Editor) SetPluginImportSetting(relPath, field string, value any) error {
	if e == nil || e.Project == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	if e.playing {
		return ErrPlaying
	}
	clean, err := normalizeProjectAssetPath(relPath)
	if err != nil {
		return err
	}
	plug, imp, ok := e.matchPluginImporter(clean)
	if !ok {
		if f, exists, serr := e.AssetImportSettings(clean); exists && serr == nil && f != nil && f.Plugin != nil {
			reqPlug, _, _ := importsettings.SplitImporter(f.Plugin.Importer)
			return fmt.Errorf("editor: %s requires plugin %q (%s); sidecar kept read-only", clean, reqPlug, f.Plugin.Importer)
		}
		return fmt.Errorf("editor: %q has no enabled plugin importer", relPath)
	}
	fullID := plug.Name + "." + imp.ID
	if sidecar, exists, serr := e.AssetImportSettings(clean); serr != nil {
		return fmt.Errorf("%s: %w", importsettings.Path(clean), serr)
	} else if exists && sidecar != nil && sidecar.Plugin != nil && sidecar.Plugin.Importer != fullID {
		return fmt.Errorf("editor: %s sidecar names importer %q, but active plugin importer is %q", clean, sidecar.Plugin.Importer, fullID)
	}
	norm, err := imp.reg.CheckField(fullID, field, value)
	if err != nil {
		return err
	}
	ct, _ := imp.reg.Lookup(fullID)
	fd, _ := ct.Field(field)
	stored := yamlSafeFieldValue(fd, norm)

	return e.EditAssetImportSettings(clean, fmt.Sprintf("Set %s.%s for %s", fullID, field, clean), func(f *importsettings.File) {
		f.Version = importsettings.CurrentVersion
		if f.Plugin == nil {
			f.Plugin = &importsettings.Plugin{Importer: fullID}
		}
		if f.Plugin.Importer == "" {
			f.Plugin.Importer = fullID
		}
		if f.Plugin.Settings == nil {
			f.Plugin.Settings = make(map[string]any)
		}
		f.Plugin.Settings[field] = stored
	})
}

// ResetPluginImportSetting removes field from plugin.settings in relPath's sidecar (falling back to the importer's declared default) as one undoable step.
func (e *Editor) ResetPluginImportSetting(relPath, field string) error {
	if e == nil || e.Project == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	if e.playing {
		return ErrPlaying
	}
	clean, err := normalizeProjectAssetPath(relPath)
	if err != nil {
		return err
	}
	plug, imp, ok := e.matchPluginImporter(clean)
	if !ok {
		if f, exists, serr := e.AssetImportSettings(clean); exists && serr == nil && f != nil && f.Plugin != nil {
			reqPlug, _, _ := importsettings.SplitImporter(f.Plugin.Importer)
			return fmt.Errorf("editor: %s requires plugin %q (%s); sidecar kept read-only", clean, reqPlug, f.Plugin.Importer)
		}
		return fmt.Errorf("editor: %q has no enabled plugin importer", relPath)
	}
	fullID := plug.Name + "." + imp.ID
	if sidecar, exists, serr := e.AssetImportSettings(clean); serr != nil {
		return fmt.Errorf("%s: %w", importsettings.Path(clean), serr)
	} else if exists && sidecar != nil && sidecar.Plugin != nil && sidecar.Plugin.Importer != fullID {
		return fmt.Errorf("editor: %s sidecar names importer %q, but active plugin importer is %q", clean, sidecar.Plugin.Importer, fullID)
	}
	ct, _ := imp.reg.Lookup(fullID)
	if _, exists := ct.Field(field); !exists {
		return fmt.Errorf("editor: importer %q has no setting %q", fullID, field)
	}
	return e.EditAssetImportSettings(clean, fmt.Sprintf("Reset %s.%s for %s", fullID, field, clean), func(f *importsettings.File) {
		if f.Plugin == nil || f.Plugin.Settings == nil {
			return
		}
		delete(f.Plugin.Settings, field)
		if len(f.Plugin.Settings) == 0 {
			f.Plugin.Settings = nil
		}
	})
}

func yamlSafeFieldValue(f sceneformat.Field, norm any) any {
	switch f.Kind {
	case sceneformat.FieldStringList:
		xs, _ := norm.([]string)
		out := make([]any, len(xs))
		for i, s := range xs {
			out[i] = s
		}
		return out
	case sceneformat.FieldPointList:
		pts, _ := norm.([][2]float64)
		out := make([]any, len(pts))
		for i, pt := range pts {
			out[i] = []any{pt[0], pt[1]}
		}
		return out
	case sceneformat.FieldVec3:
		v, _ := norm.([3]float64)
		return []any{v[0], v[1], v[2]}
	case sceneformat.FieldPoint:
		p, _ := norm.(sceneformat.Point)
		return map[string]any{"x": p.X, "y": p.Y}
	case sceneformat.FieldRect:
		r, _ := norm.(sceneformat.Rect)
		return map[string]any{"x": r.X, "y": r.Y, "width": r.Width, "height": r.Height}
	case sceneformat.FieldCircle:
		c, _ := norm.(sceneformat.Circle)
		return map[string]any{"x": c.X, "y": c.Y, "radius": c.Radius}
	case sceneformat.FieldPolygon:
		pts, _ := norm.([]sceneformat.Point)
		out := make([]any, len(pts))
		for i, p := range pts {
			out[i] = map[string]any{"x": p.X, "y": p.Y}
		}
		return out
	default:
		return norm
	}
}

func cloneSceneFields(src []sceneformat.Field) []sceneformat.Field {
	if len(src) == 0 {
		return nil
	}
	out := make([]sceneformat.Field, len(src))
	for i, f := range src {
		out[i] = f
		if f.Min != nil {
			v := *f.Min
			out[i].Min = &v
		}
		if f.Max != nil {
			v := *f.Max
			out[i].Max = &v
		}
		if len(f.Enum) > 0 {
			out[i].Enum = slices.Clone(f.Enum)
		}
		out[i].Default = clonePluginAny(f.Default)
	}
	return out
}

func clonePluginSettingsMap(src map[string]any) map[string]any {
	if src == nil {
		return nil
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = clonePluginAny(v)
	}
	return out
}

func clonePluginAny(v any) any {
	switch x := v.(type) {
	case []string:
		return slices.Clone(x)
	case [][2]float64:
		return slices.Clone(x)
	case []sceneformat.Point:
		return slices.Clone(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = clonePluginAny(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = clonePluginAny(val)
		}
		return out
	default:
		return v
	}
}

// firstPluginExtensionConflict checks whether enabling p conflicts with any extension already claimed by an active plugin.
func firstPluginExtensionConflict(p *Plugin, claimedImporters, claimedPreviews map[string]string) (PluginProblem, bool) {
	for _, imp := range p.Importers {
		for _, ext := range imp.Extensions {
			if owner, clash := claimedImporters[ext]; clash && owner != p.Name {
				return PluginProblem{
					Name:              p.Name,
					Module:            p.Module,
					Kind:              PluginProblemExtensionConflict,
					Detail:            fmt.Sprintf("importer extension %q is already claimed by plugin %q", ext, owner),
					ConflictExtension: ext,
					ConflictWith:      owner,
				}, true
			}
		}
	}
	for _, prev := range p.Previews {
		for _, ext := range prev.Extensions {
			if owner, clash := claimedPreviews[ext]; clash && owner != p.Name {
				return PluginProblem{
					Name:              p.Name,
					Module:            p.Module,
					Kind:              PluginProblemExtensionConflict,
					Detail:            fmt.Sprintf("preview extension %q is already claimed by plugin %q", ext, owner),
					ConflictExtension: ext,
					ConflictWith:      owner,
				}, true
			}
		}
	}
	return PluginProblem{}, false
}

func claimPluginExtensions(p *Plugin, claimedImporters, claimedPreviews map[string]string) {
	for _, imp := range p.Importers {
		for _, ext := range imp.Extensions {
			claimedImporters[ext] = p.Name
		}
	}
	for _, prev := range p.Previews {
		for _, ext := range prev.Extensions {
			claimedPreviews[ext] = p.Name
		}
	}
}

func formatPluginSettingValue(v any) string {
	switch x := v.(type) {
	case map[string]any:
		keys := slices.Sorted(maps.Keys(x))
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s=%s", k, formatPluginSettingValue(x[k])))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	case []any:
		parts := make([]string, len(x))
		for i, item := range x {
			parts[i] = formatPluginSettingValue(item)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	default:
		return fmt.Sprint(v)
	}
}
