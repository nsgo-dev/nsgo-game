package editor

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
)

// bakeExport3DState holds state for the in-editor 3D Bake, Path-Trace Render & GLB Export tool.
type bakeExport3DState struct {
	open             bool
	busy             bool
	status           string
	lastErr          string
	pathtrace        bool
	renderW          int
	renderH          int
	spp              int
	bounces          int
	lmRes            int
	lmTexelsPerUnit  float32
	lmSamples        int
	lmBounces        int
	lmDirectOnly     bool
	lmDirectional    bool
	lmDenoise        lightbake.DenoiseMode
	glbOut           string
	glbWithCut       bool
	glbFPS           int
	glbCameras       bool
	glbIncludeHidden bool
	glbFlatten       bool
	lastSkipped      []scenemodel.ExportSkipped
	previewImg       *image.RGBA
	previewVer       uint64
	lastOutputPath   string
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
	if e.bakeExport3D.lmTexelsPerUnit <= 0 {
		e.bakeExport3D.lmTexelsPerUnit = 8
	}
	if e.bakeExport3D.lmSamples <= 0 {
		e.bakeExport3D.lmSamples = 16
	}
	if e.bakeExport3D.lmBounces <= 0 {
		e.bakeExport3D.lmBounces = 2
	}
	if e.bakeExport3D.lmDenoise == "" {
		e.bakeExport3D.lmDenoise = lightbake.DenoiseATrous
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

// BakeExport3DBusy reports whether an async 3D bake, render, or export job is currently running.
func (e *Editor) BakeExport3DBusy() bool {
	return e != nil && e.bakeExport3D.busy
}

// LastGLBExportSkipped returns the skipped items reported by the most recent ExportSceneGLB3D run.
func (e *Editor) LastGLBExportSkipped() []scenemodel.ExportSkipped {
	if e == nil || len(e.bakeExport3D.lastSkipped) == 0 {
		return nil
	}
	out := make([]scenemodel.ExportSkipped, len(e.bakeExport3D.lastSkipped))
	copy(out, e.bakeExport3D.lastSkipped)
	return out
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

func (e *Editor) currentBakeSceneSnapshot() *sceneformat.SceneDoc {
	resolved := e.resolvedDoc()
	if resolved == nil {
		resolved = e.Doc
	}
	if resolved == nil {
		return nil
	}
	return resolved.Clone()
}

// BakeLightmaps3D bakes static lightmaps for the open 3D scene via lightbake.BakeScene, writes the *.lightmaps.yaml sidecar and atlas images to the project, and links Doc.Lightmaps to the written sidecar as an undoable edit.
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
	if opts.SidecarPath == "" {
		if e.Doc.Lightmaps != "" {
			opts.SidecarPath = e.Doc.Lightmaps
		} else {
			opts.SidecarPath = render3d.LightmapSidecarPath(relScene)
		}
	}
	res, err := bakeLightmapsCompute(e.currentBakeSceneSnapshot(), projDir, relScene, opts)
	if err != nil {
		return nil, err
	}
	e.applyBakeLightmapsResult(res)
	return res, nil
}

func bakeLightmapsCompute(doc *sceneformat.SceneDoc, projDir, relScene string, opts lightbake.Options) (*lightbake.BakeResult, error) {
	root, err := os.OpenRoot(projDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	res, err := lightbake.BakeScene(doc, scenemodel.NewAssets(root.FS()), relScene, opts)
	if err != nil {
		return nil, fmt.Errorf("editor: bake lightmaps: %w", err)
	}
	if err := res.WriteToRoot(root); err != nil {
		return nil, fmt.Errorf("editor: write lightmaps: %w", err)
	}
	return res, nil
}

func (e *Editor) applyBakeLightmapsResult(res *lightbake.BakeResult) {
	if e.Doc != nil && !e.playing {
		prevLM := e.Doc.Lightmaps
		e.History.Execute(&setSceneLightmapsCmd{ed: e, before: prevLM, after: res.SidecarPath})
	}
	e.s3d.files = nil
	e.s3d.stale = true
	e.filesRev++
	e.bakeExport3D.lastOutputPath = res.SidecarPath
	e.bakeExport3D.status = fmt.Sprintf("Baked %d atlas(es), %d object(s) -> %s", res.Stats.Atlases, res.Stats.Objects, res.SidecarPath)
	e.bakeExport3D.lastErr = ""
	e.Status = e.bakeExport3D.status
	e.notify()
}

// startBakeLightmaps3DAsync runs lightmap baking off the UI thread and commits the result on cx.
func (e *Editor) startBakeLightmaps3DAsync(cx *core.Scope) {
	if e == nil || e.Doc == nil || e.playing || e.Project == nil || e.ProjectPath == "" || e.bakeExport3D.busy {
		return
	}
	e.ensureBakeExport3DDefaults()
	projDir := filepath.Dir(e.ProjectPath)
	relScene := e.ScenePath
	if relScene == "" {
		relScene = "scenes/untitled.scene.yaml"
	}
	opts := lightbake.Options{
		Resolution:    e.bakeExport3D.lmRes,
		TexelsPerUnit: e.bakeExport3D.lmTexelsPerUnit,
		Samples:       e.bakeExport3D.lmSamples,
		Bounces:       e.bakeExport3D.lmBounces,
		DirectOnly:    e.bakeExport3D.lmDirectOnly,
		Directional:   e.bakeExport3D.lmDirectional,
		Denoise:       e.bakeExport3D.lmDenoise,
	}
	if e.Doc.Lightmaps != "" {
		opts.SidecarPath = e.Doc.Lightmaps
	} else {
		opts.SidecarPath = render3d.LightmapSidecarPath(relScene)
	}
	docSnap := e.currentBakeSceneSnapshot()
	e.bakeExport3D.busy = true
	e.bakeExport3D.lastErr = ""
	e.bakeExport3D.status = e.T("bake3d.running")
	e.notify()
	go func() {
		res, err := bakeLightmapsCompute(docSnap, projDir, relScene, opts)
		cx.Post(func() {
			e.bakeExport3D.busy = false
			if err != nil {
				e.bakeExport3D.lastErr = err.Error()
				e.report(err)
				e.notify()
				return
			}
			e.applyBakeLightmapsResult(res)
		})
	}()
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

// BakeSelectedCSG3D bakes the currently selected CSG object to a .glb model file beside the scene via scenemodel.BakeCSG and replaces its CSG block with a Model reference.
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
	obj, _ := e.FindResolvedObject(e.SelectedID)
	if obj == nil || obj.CSG == nil {
		return "", 0, fmt.Errorf("editor: object %q has no CSG block", e.SelectedID)
	}
	projDir := filepath.Dir(e.ProjectPath)
	selID := e.SelectedID
	dirRel := "models"
	if e.ScenePath != "" {
		dirRel = path.Dir(e.ScenePath)
	}
	relModel := path.Join(dirRel, sanitizeMaterialStem(selID)+".glb")
	tris, err := bakeCSGCompute(e.currentBakeSceneSnapshot(), projDir, selID, relModel)
	if err != nil {
		return "", 0, err
	}
	if err := e.applyBakeCSGResult(selID, relModel, tris); err != nil {
		return "", 0, err
	}
	return relModel, tris, nil
}

func bakeCSGCompute(doc *sceneformat.SceneDoc, projDir, selID, relModel string) (int, error) {
	root, err := os.OpenRoot(projDir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	glb, tris, err := scenemodel.BakeCSG(doc, selID, scenemodel.NewAssets(root.FS()))
	if err != nil {
		return 0, fmt.Errorf("editor: bake CSG: %w", err)
	}
	absModel := filepath.Join(projDir, filepath.FromSlash(relModel))
	if err := os.MkdirAll(filepath.Dir(absModel), 0o755); err != nil {
		return 0, err
	}
	if err := writeFileAtomic(absModel, glb); err != nil {
		return 0, err
	}
	return tris, nil
}

func (e *Editor) applyBakeCSGResult(selID, relModel string, tris int) error {
	if err := e.EditObjectDoc(selID, "Bake CSG to GLB", func(o *sceneformat.ObjectDoc) {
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
		return err
	}
	e.s3d.files = nil
	e.s3d.stale = true
	e.filesRev++
	e.bakeExport3D.lastOutputPath = relModel
	e.bakeExport3D.status = fmt.Sprintf("Baked CSG (%d tris) -> %s", tris, relModel)
	e.bakeExport3D.lastErr = ""
	e.Status = e.bakeExport3D.status
	e.notify()
	return nil
}

func (e *Editor) startBakeSelectedCSG3DAsync(cx *core.Scope) {
	if e == nil || e.Doc == nil || e.playing || e.Project == nil || e.ProjectPath == "" || e.SelectedID == "" || e.bakeExport3D.busy {
		return
	}
	obj, _ := e.FindResolvedObject(e.SelectedID)
	if obj == nil || obj.CSG == nil {
		return
	}
	projDir := filepath.Dir(e.ProjectPath)
	selID := e.SelectedID
	dirRel := "models"
	if e.ScenePath != "" {
		dirRel = path.Dir(e.ScenePath)
	}
	relModel := path.Join(dirRel, sanitizeMaterialStem(selID)+".glb")
	docSnap := e.currentBakeSceneSnapshot()
	e.bakeExport3D.busy = true
	e.bakeExport3D.lastErr = ""
	e.bakeExport3D.status = e.T("bake3d.running")
	e.notify()
	go func() {
		tris, err := bakeCSGCompute(docSnap, projDir, selID, relModel)
		cx.Post(func() {
			e.bakeExport3D.busy = false
			if err != nil {
				e.bakeExport3D.lastErr = err.Error()
				e.report(err)
				e.notify()
				return
			}
			if err := e.applyBakeCSGResult(selID, relModel, tris); err != nil {
				e.bakeExport3D.lastErr = err.Error()
				e.report(err)
				e.notify()
			}
		})
	}()
}

// ExportSceneGLB3D exports the open 3D scene (and optionally the open 3D timeline cutscene) to a standard glTF 2.0 binary (.glb) file inside the project via scenemodel.ExportGLB, preserving morph targets, cameras/visibility options, and recording any skipped items.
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
	var cutSnap *cutscene.Cutscene
	if withCutscene && e.cutscene.doc != nil && e.cutscene.doc.Kind == cutscene.KindTimeline {
		cutSnap = cloneCutscene(e.cutscene.doc)
	}
	sizeBytes, report, err := exportGLBCompute(
		e.currentBakeSceneSnapshot(),
		filepath.Dir(e.ProjectPath),
		relOut,
		cutSnap,
		e.cutsceneRelPath(),
		fps,
		e.bakeExport3D.glbCameras,
		e.bakeExport3D.glbIncludeHidden,
		e.bakeExport3D.glbFlatten && cutSnap == nil,
	)
	if err != nil {
		return "", err
	}
	e.applyExportGLBResult(relOut, sizeBytes, report)
	return relOut, nil
}

func exportGLBCompute(doc *sceneformat.SceneDoc, projDir, relOut string, cutDoc *cutscene.Cutscene, cutRel string, fps int, cameras, includeHidden, flatten bool) (int, scenemodel.ExportReport, error) {
	var report scenemodel.ExportReport
	assets := scenemodel.NewAssets(os.DirFS(projDir))
	sceneRoot := scene3d.NewNode("")
	built, err := scenemodel.BuildWith(doc, sceneRoot, assets, scenemodel.BuildOptions{MaterialVariants: true})
	if err != nil {
		return 0, report, fmt.Errorf("editor: export GLB build: %w", err)
	}
	exportOpts := scenemodel.ExportOptions{
		IncludeHidden: includeHidden,
		Flatten:       flatten,
		Cameras:       cameras,
		Report:        &report,
	}
	if cutDoc != nil {
		if fps <= 0 {
			fps = 24
		}
		player, err := cutscene.NewTimelinePlayer(*cutDoc, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Built: built,
				Doc:   doc,
			},
			FS:           os.DirFS(projDir),
			CutscenePath: cutRel,
		})
		if err != nil {
			return 0, report, fmt.Errorf("editor: export GLB cutscene: %w", err)
		}
		anim, err := cutscene.SampleGLTFAnimation(player, built, fps)
		if err != nil {
			return 0, report, fmt.Errorf("editor: export GLB sample animation: %w", err)
		}
		exportOpts.Animations = append(exportOpts.Animations, anim)
	}
	var buf bytes.Buffer
	if err := scenemodel.ExportGLB(built, &buf, exportOpts); err != nil {
		return 0, report, fmt.Errorf("editor: export GLB: %w", err)
	}
	absOut := filepath.Join(projDir, filepath.FromSlash(relOut))
	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return 0, report, err
	}
	if err := writeFileAtomic(absOut, buf.Bytes()); err != nil {
		return 0, report, err
	}
	return buf.Len(), report, nil
}

func (e *Editor) applyExportGLBResult(relOut string, sizeBytes int, report scenemodel.ExportReport) {
	e.filesRev++
	e.bakeExport3D.lastOutputPath = relOut
	e.bakeExport3D.lastSkipped = report.Skipped
	status := fmt.Sprintf("Exported GLB (%d KB, %d meshes) -> %s", (sizeBytes+1023)/1024, report.Meshes, relOut)
	if len(report.Skipped) > 0 {
		status += fmt.Sprintf(" (%d skipped)", len(report.Skipped))
	}
	e.bakeExport3D.status = status
	e.bakeExport3D.lastErr = ""
	e.Status = status
	e.notify()
}

func (e *Editor) startExportSceneGLB3DAsync(cx *core.Scope) {
	if e == nil || e.Doc == nil || e.playing || e.Project == nil || e.ProjectPath == "" || e.bakeExport3D.busy {
		return
	}
	e.ensureBakeExport3DDefaults()
	relOut := strings.TrimSpace(strings.ReplaceAll(e.bakeExport3D.glbOut, "\\", "/"))
	if relOut == "" {
		relOut = "exports/scene.glb"
	}
	if !strings.HasSuffix(strings.ToLower(relOut), ".glb") {
		relOut += ".glb"
	}
	if !fs.ValidPath(relOut) {
		e.report(fmt.Errorf("editor: invalid GLB output path %q", relOut))
		return
	}
	var cutSnap *cutscene.Cutscene
	if e.bakeExport3D.glbWithCut && e.cutscene.doc != nil && e.cutscene.doc.Kind == cutscene.KindTimeline {
		cutSnap = cloneCutscene(e.cutscene.doc)
	}
	docSnap := e.currentBakeSceneSnapshot()
	projDir := filepath.Dir(e.ProjectPath)
	cutRel := e.cutsceneRelPath()
	fps := e.bakeExport3D.glbFPS
	cams := e.bakeExport3D.glbCameras
	hidden := e.bakeExport3D.glbIncludeHidden
	flatten := e.bakeExport3D.glbFlatten && cutSnap == nil

	e.bakeExport3D.busy = true
	e.bakeExport3D.lastErr = ""
	e.bakeExport3D.status = e.T("bake3d.running")
	e.notify()
	go func() {
		sizeBytes, report, err := exportGLBCompute(docSnap, projDir, relOut, cutSnap, cutRel, fps, cams, hidden, flatten)
		cx.Post(func() {
			e.bakeExport3D.busy = false
			if err != nil {
				e.bakeExport3D.lastErr = err.Error()
				e.report(err)
				e.notify()
				return
			}
			e.applyExportGLBResult(relOut, sizeBytes, report)
		})
	}()
}

// RenderStill3D renders the open 3D scene through the current camera using either the CPU path tracer (lightbake.RenderCameraImage) or the software GPU rasterizer (scenemodel.NewImageRenderer), stores the preview image on Editor, and writes a PNG to renders/ when a project is open.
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
	docSnap := e.currentBakeSceneSnapshot()
	cam := e.EffectiveCamera3D(float32(width), float32(height))
	assets := scene3DAssets{models: e.ModelResolver, resolver: e.Resolver}
	projDir := ""
	if e.Project != nil && e.ProjectPath != "" {
		projDir = filepath.Dir(e.ProjectPath)
		assets.files = scenemodel.NewAssets(newConfinedProjectDirFS(projDir))
	}
	sceneStem := "scene"
	if e.ScenePath != "" {
		sceneStem = strings.TrimSuffix(path.Base(e.ScenePath), path.Ext(e.ScenePath))
		sceneStem = strings.TrimSuffix(sceneStem, ".scene")
	}
	img, outRel, err := renderStillCompute(docSnap, assets, cam, e.Shading3D, pathtrace, width, height, samples, bounces, projDir, sceneStem)
	if err != nil {
		e.bakeExport3D.lastErr = err.Error()
		e.notify()
		return nil, "", err
	}
	e.applyRenderStillResult(img, outRel, pathtrace, width, height, samples)
	return img, outRel, nil
}

func renderStillCompute(doc *sceneformat.SceneDoc, assets scene3DAssets, cam *scene3d.Camera, shading Shading3D, pathtrace bool, width, height, samples, bounces int, projDir, sceneStem string) (*image.RGBA, string, error) {
	world := scene3d.NewScene()
	built, err := scenemodel.Build(doc, world.Root(), assets)
	if err != nil {
		return nil, "", fmt.Errorf("editor: render still build: %w", err)
	}
	var img *image.RGBA
	if pathtrace {
		img, err = lightbake.RenderCameraImage(built, cam, lightbake.CameraRenderOptions{
			Width:      width,
			Height:     height,
			Samples:    samples,
			Bounces:    bounces,
			DirectOnly: bounces == 0,
			Seed:       1,
		})
	} else {
		smShading := scenemodel.ShadingLit
		switch shading {
		case Shading3DUnlit:
			smShading = scenemodel.ShadingUnlit
		case Shading3DNormal:
			smShading = scenemodel.ShadingNormal
		case Shading3DDepth:
			smShading = scenemodel.ShadingDepth
		case Shading3DObjectID:
			smShading = scenemodel.ShadingObjectID
		}
		ir, rerr := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{
			Width:   width,
			Height:  height,
			Shading: smShading,
		})
		if rerr != nil {
			return nil, "", fmt.Errorf("editor: render still init: %w", rerr)
		}
		defer ir.Close()
		img, err = ir.Render(cam)
	}
	if err != nil {
		return nil, "", fmt.Errorf("editor: render still: %w", err)
	}
	outRel := ""
	if projDir != "" {
		suffix := "raster"
		if pathtrace {
			suffix = "pathtrace"
		}
		outRel = fmt.Sprintf("renders/%s-%s.png", sceneStem, suffix)
		absOut := filepath.Join(projDir, filepath.FromSlash(outRel))
		if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
			return nil, "", fmt.Errorf("editor: save render dir: %w", err)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			return nil, "", fmt.Errorf("editor: encode render png: %w", err)
		}
		if err := writeFileAtomic(absOut, buf.Bytes()); err != nil {
			return nil, "", fmt.Errorf("editor: save render png: %w", err)
		}
	}
	return img, outRel, nil
}

func (e *Editor) applyRenderStillResult(img *image.RGBA, outRel string, pathtrace bool, width, height, samples int) {
	if outRel != "" {
		e.filesRev++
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
}

func (e *Editor) startRenderStill3DAsync(cx *core.Scope) {
	if e == nil || e.Doc == nil || e.bakeExport3D.busy {
		return
	}
	e.ensureBakeExport3DDefaults()
	pathtrace := e.bakeExport3D.pathtrace
	width := e.bakeExport3D.renderW
	height := e.bakeExport3D.renderH
	samples := e.bakeExport3D.spp
	bounces := e.bakeExport3D.bounces
	docSnap := e.currentBakeSceneSnapshot()
	cam := e.EffectiveCamera3D(float32(width), float32(height))
	shading := e.Shading3D
	assets := scene3DAssets{models: e.ModelResolver, resolver: e.Resolver}
	projDir := ""
	if e.Project != nil && e.ProjectPath != "" {
		projDir = filepath.Dir(e.ProjectPath)
		assets.files = scenemodel.NewAssets(newConfinedProjectDirFS(projDir))
	}
	sceneStem := "scene"
	if e.ScenePath != "" {
		sceneStem = strings.TrimSuffix(path.Base(e.ScenePath), path.Ext(e.ScenePath))
		sceneStem = strings.TrimSuffix(sceneStem, ".scene")
	}

	e.bakeExport3D.busy = true
	e.bakeExport3D.lastErr = ""
	e.bakeExport3D.status = e.T("bake3d.running")
	e.notify()
	go func() {
		img, outRel, err := renderStillCompute(docSnap, assets, cam, shading, pathtrace, width, height, samples, bounces, projDir, sceneStem)
		cx.Post(func() {
			e.bakeExport3D.busy = false
			if err != nil {
				e.bakeExport3D.lastErr = err.Error()
				e.report(err)
				e.notify()
				return
			}
			e.applyRenderStillResult(img, outRel, pathtrace, width, height, samples)
		})
	}()
}
