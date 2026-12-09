package editor

import (
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// bakeExport3DState holds state for the in-editor 3D Bake, Path-Trace Render & GLB Export tool.
type bakeExport3DState struct {
	open           bool
	busy           bool
	status         string
	lastErr        string
	pathtrace      bool
	renderW        int
	renderH        int
	spp            int
	bounces        int
	lmRes          int
	lmSamples      int
	lmBounces      int
	glbOut         string
	glbWithCut     bool
	glbFPS         int
	previewImg     *image.RGBA
	previewVer     uint64
	lastOutputPath string
}

func (e *Editor) ensureBakeExport3DDefaults() {
	if e.bakeExport3D.renderW <= 0 {
		e.bakeExport3D.renderW = 640
	}
	if e.bakeExport3D.renderH <= 0 {
		e.bakeExport3D.renderH = 360
	}
	if e.bakeExport3D.spp <= 0 {
		e.bakeExport3D.spp = 16
	}
	if e.bakeExport3D.bounces <= 0 {
		e.bakeExport3D.bounces = 2
	}
	if e.bakeExport3D.lmRes <= 0 {
		e.bakeExport3D.lmRes = 512
	}
	if e.bakeExport3D.lmSamples <= 0 {
		e.bakeExport3D.lmSamples = 16
	}
	if e.bakeExport3D.lmBounces <= 0 {
		e.bakeExport3D.lmBounces = 2
	}
	if e.bakeExport3D.glbFPS <= 0 {
		e.bakeExport3D.glbFPS = 24
	}
	if e.bakeExport3D.glbOut == "" {
		stem := "scene"
		if e.ScenePath != "" {
			stem = strings.TrimSuffix(path.Base(e.ScenePath), path.Ext(e.ScenePath))
			stem = strings.TrimSuffix(stem, ".scene")
		}
		e.bakeExport3D.glbOut = "exports/" + stem + ".glb"
	}
}

// BakeExport3DOpen reports whether the 3D Bake, Render & Export panel is open.
func (e *Editor) BakeExport3DOpen() bool {
	return e != nil && e.bakeExport3D.open
}

// SetBakeExport3DOpen opens or closes the 3D Bake, Render & Export panel.
func (e *Editor) SetBakeExport3DOpen(open bool) {
	if e == nil {
		return
	}
	if open {
		e.ensureBakeExport3DDefaults()
	}
	if e.bakeExport3D.open == open {
		return
	}
	e.bakeExport3D.open = open
	e.notify()
}

// BakeLightmaps3D bakes static lightmaps for the open 3D scene via lightbake.BakeScene,
// writes the *.lightmaps.yaml sidecar and atlas images to the project, and links
// Doc.Lightmaps to the written sidecar as an undoable edit.
func (e *Editor) BakeLightmaps3D(opts lightbake.Options) (*lightbake.BakeResult, error) {
	if e == nil || e.Doc == nil {
		return nil, errors.New("editor: no scene open")
	}
	if e.playing {
		return nil, ErrPlaying
	}
	if e.Project == nil || e.ProjectPath == "" {
		return nil, ErrNoProject
	}
	projDir := filepath.Dir(e.ProjectPath)
	relScene := e.ScenePath
	if relScene == "" {
		relScene = "scenes/untitled.scene.yaml"
	}
	root, err := os.OpenRoot(projDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	resolved := e.resolvedDoc()
	if resolved == nil {
		resolved = e.Doc
	}
	if opts.SidecarPath == "" {
		if e.Doc.Lightmaps != "" {
			opts.SidecarPath = e.Doc.Lightmaps
		} else {
			opts.SidecarPath = render3d.LightmapSidecarPath(relScene)
		}
	}
	res, err := lightbake.BakeScene(resolved, scenemodel.NewAssets(root.FS()), relScene, opts)
	if err != nil {
		return nil, fmt.Errorf("editor: bake lightmaps: %w", err)
	}
	if err := res.WriteToRoot(root); err != nil {
		return nil, fmt.Errorf("editor: write lightmaps: %w", err)
	}
	prevLM := e.Doc.Lightmaps
	e.History.Execute(&setSceneLightmapsCmd{ed: e, before: prevLM, after: res.SidecarPath})
	e.s3d.files = nil
	e.s3d.stale = true
	e.filesRev++
	e.bakeExport3D.lastOutputPath = res.SidecarPath
	e.bakeExport3D.status = fmt.Sprintf("Baked %d atlas(es), %d object(s) -> %s", res.Stats.Atlases, res.Stats.Objects, res.SidecarPath)
	e.bakeExport3D.lastErr = ""
	e.Status = e.bakeExport3D.status
	e.notify()
	return res, nil
}

type setSceneLightmapsCmd struct {
	ed     *Editor
	before string
	after  string
}

func (c *setSceneLightmapsCmd) Label() string { return "Set scene lightmaps" }
func (c *setSceneLightmapsCmd) Do() {
	c.ed.Doc.Lightmaps = c.after
	c.ed.s3d.stale = true
}
func (c *setSceneLightmapsCmd) Undo() {
	c.ed.Doc.Lightmaps = c.before
	c.ed.s3d.stale = true
}

// BakeSelectedCSG3D bakes the currently selected CSG object to a .glb model file beside
// the scene via scenemodel.BakeCSG and replaces its CSG block with a Model reference.
func (e *Editor) BakeSelectedCSG3D() (string, int, error) {
	if e == nil || e.Doc == nil {
		return "", 0, errors.New("editor: no scene open")
	}
	if e.playing {
		return "", 0, ErrPlaying
	}
	if e.Project == nil || e.ProjectPath == "" {
		return "", 0, ErrNoProject
	}
	if e.SelectedID == "" {
		return "", 0, errors.New("editor: select a CSG object first")
	}
	obj, _, _ := e.FindObject(e.SelectedID)
	if obj == nil || obj.CSG == nil {
		return "", 0, fmt.Errorf("editor: object %q has no CSG block", e.SelectedID)
	}
	projDir := filepath.Dir(e.ProjectPath)
	root, err := os.OpenRoot(projDir)
	if err != nil {
		return "", 0, err
	}
	defer root.Close()
	resolved := e.resolvedDoc()
	if resolved == nil {
		resolved = e.Doc
	}
	glb, tris, err := scenemodel.BakeCSG(resolved, e.SelectedID, scenemodel.NewAssets(root.FS()))
	if err != nil {
		return "", 0, fmt.Errorf("editor: bake CSG: %w", err)
	}
	dirRel := "models"
	if e.ScenePath != "" {
		dirRel = path.Dir(e.ScenePath)
	}
	relModel := path.Join(dirRel, sanitizeMaterialStem(e.SelectedID)+".glb")
	absModel := filepath.Join(projDir, filepath.FromSlash(relModel))
	if err := os.MkdirAll(filepath.Dir(absModel), 0o755); err != nil {
		return "", 0, err
	}
	if err := writeFileAtomic(absModel, glb); err != nil {
		return "", 0, err
	}
	if err := e.EditObjectDoc(e.SelectedID, "Bake CSG to GLB", func(o *sceneformat.ObjectDoc) {
		o.CSG = nil
		o.Subdivide = nil
		o.Model = relModel
		filtered := o.Children[:0]
		for _, ch := range o.Children {
			if ch.CSG == nil {
				filtered = append(filtered, ch)
			}
		}
		o.Children = filtered
	}); err != nil {
		return "", 0, err
	}
	e.s3d.files = nil
	e.s3d.stale = true
	e.filesRev++
	e.bakeExport3D.lastOutputPath = relModel
	e.bakeExport3D.status = fmt.Sprintf("Baked CSG (%d tris) -> %s", tris, relModel)
	e.bakeExport3D.lastErr = ""
	e.Status = e.bakeExport3D.status
	e.notify()
	return relModel, tris, nil
}

// ExportSceneGLB3D exports the open 3D scene (and optionally the open 3D timeline cutscene)
// to a standard glTF 2.0 binary (.glb) file inside the project via scenemodel.EncodeGLB.
func (e *Editor) ExportSceneGLB3D(relOut string, withCutscene bool, fps int) (string, error) {
	if e == nil || e.Doc == nil {
		return "", errors.New("editor: no scene open")
	}
	if e.playing {
		return "", ErrPlaying
	}
	if e.Project == nil || e.ProjectPath == "" {
		return "", ErrNoProject
	}
	relOut = strings.TrimSpace(strings.ReplaceAll(relOut, "\\", "/"))
	if relOut == "" {
		e.ensureBakeExport3DDefaults()
		relOut = e.bakeExport3D.glbOut
	}
	if !strings.HasSuffix(strings.ToLower(relOut), ".glb") {
		relOut += ".glb"
	}
	if !fs.ValidPath(relOut) {
		return "", fmt.Errorf("editor: invalid GLB output path %q", relOut)
	}
	projDir := filepath.Dir(e.ProjectPath)
	assets := scenemodel.NewAssets(os.DirFS(projDir))
	resolved := e.resolvedDoc()
	if resolved == nil {
		resolved = e.Doc
	}
	sceneRoot := scene3d.NewNode("")
	built, err := scenemodel.Build(resolved, sceneRoot, assets)
	if err != nil {
		return "", fmt.Errorf("editor: export GLB build: %w", err)
	}
	var exportOpts scenemodel.GLBExportOptions
	if withCutscene && e.cutscene.doc != nil && e.cutscene.doc.Kind == cutscene.KindTimeline {
		if fps <= 0 {
			fps = 24
		}
		player, err := cutscene.NewTimelinePlayer(*e.cutscene.doc, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Built: built,
				Doc:   resolved,
			},
			FS:           os.DirFS(projDir),
			CutscenePath: e.cutsceneRelPath(),
		})
		if err != nil {
			return "", fmt.Errorf("editor: export GLB cutscene: %w", err)
		}
		anim, err := cutscene.SampleGLTFAnimation(player, built, fps)
		if err != nil {
			return "", fmt.Errorf("editor: export GLB sample animation: %w", err)
		}
		exportOpts.Animations = append(exportOpts.Animations, anim)
	}
	glb, err := scenemodel.EncodeGLB(built, exportOpts)
	if err != nil {
		return "", fmt.Errorf("editor: encode GLB: %w", err)
	}
	absOut := filepath.Join(projDir, filepath.FromSlash(relOut))
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return "", err
	}
	if err := writeFileAtomic(absOut, glb); err != nil {
		return "", err
	}
	e.filesRev++
	e.bakeExport3D.lastOutputPath = relOut
	e.bakeExport3D.status = fmt.Sprintf("Exported GLB (%d KB) -> %s", (len(glb)+1023)/1024, relOut)
	e.bakeExport3D.lastErr = ""
	e.Status = e.bakeExport3D.status
	e.notify()
	return relOut, nil
}

// RenderStill3D renders the open 3D scene through the current camera using either the CPU
// path tracer (lightbake.RenderCameraImage) or the software GPU rasterizer (scenemodel.RenderImage),
// stores the preview image on Editor, and writes a PNG to renders/ when a project is open.
func (e *Editor) RenderStill3D(pathtrace bool, width, height, samples, bounces int) (*image.RGBA, string, error) {
	if e == nil || e.Doc == nil {
		return nil, "", errors.New("editor: no scene open")
	}
	if width <= 0 {
		width = 640
	}
	if height <= 0 {
		height = 360
	}
	if samples <= 0 {
		samples = 16
	}
	if bounces < 0 {
		bounces = 0
	}
	resolved := e.resolvedDoc()
	if resolved == nil {
		resolved = e.Doc
	}
	assets := scene3DAssets{models: e.ModelResolver, resolver: e.Resolver}
	if e.ProjectPath != "" {
		assets.files = scenemodel.NewAssets(newConfinedProjectDirFS(filepath.Dir(e.ProjectPath)))
	}
	var img *image.RGBA
	var err error
	if pathtrace {
		world := scene3d.NewScene()
		built, berr := scenemodel.Build(resolved, world.Root(), assets)
		if berr != nil {
			return nil, "", fmt.Errorf("editor: pathtrace build: %w", berr)
		}
		cam := e.EffectiveCamera3D(float32(width), float32(height))
		img, err = lightbake.RenderCameraImage(built, cam, lightbake.CameraRenderOptions{
			Width:      width,
			Height:     height,
			Samples:    samples,
			Bounces:    bounces,
			DirectOnly: bounces == 0,
			Seed:       1,
		})
	} else {
		img, err = scenemodel.RenderImage(resolved, assets, scenemodel.RenderImageOptions{
			Width:  width,
			Height: height,
		})
	}
	if err != nil {
		e.bakeExport3D.lastErr = err.Error()
		e.notify()
		return nil, "", fmt.Errorf("editor: render still: %w", err)
	}
	outRel := ""
	if e.Project != nil && e.ProjectPath != "" {
		stem := "scene"
		if e.ScenePath != "" {
			stem = strings.TrimSuffix(path.Base(e.ScenePath), path.Ext(e.ScenePath))
			stem = strings.TrimSuffix(stem, ".scene")
		}
		suffix := "raster"
		if pathtrace {
			suffix = "pathtrace"
		}
		outRel = fmt.Sprintf("renders/%s-%s.png", stem, suffix)
		absOut := filepath.Join(filepath.Dir(e.ProjectPath), filepath.FromSlash(outRel))
		if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err == nil {
			if f, ferr := os.Create(absOut); ferr == nil {
				_ = png.Encode(f, img)
				_ = f.Close()
				e.filesRev++
			}
		}
	}
	e.bakeExport3D.previewImg = img
	e.bakeExport3D.previewVer++
	e.bakeExport3D.lastOutputPath = outRel
	modeLabel := "Raster"
	if pathtrace {
		modeLabel = fmt.Sprintf("Path-Trace (%d spp)", samples)
	}
	if outRel != "" {
		e.bakeExport3D.status = fmt.Sprintf("%s %dx%d -> %s", modeLabel, width, height, outRel)
	} else {
		e.bakeExport3D.status = fmt.Sprintf("%s %dx%d", modeLabel, width, height)
	}
	e.bakeExport3D.lastErr = ""
	e.Status = e.bakeExport3D.status
	e.notify()
	return img, outRel, nil
}
