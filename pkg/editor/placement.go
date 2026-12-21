package editor

import (
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

type placementPreviewState struct {
	path      string
	source    string
	fileHash  [32]byte
	hasHash   bool
	placement *procgen.Placement
	points    []procgen.PlacementPoint
	lastError string
	show      bool
	autoRerun bool
	cellScale float32
	rerunning bool
}

// OpenPlacementPreview loads a *.placement.yaml file, runs it against the open scene (including the active terrain heightmap if one is open), stores the preview points for viewport overlay drawing, and tracks the file for live rerun on disk or scene edits.
func (e *Editor) OpenPlacementPreview(placementPath string) error {
	if e == nil {
		return fmt.Errorf("editor: nil editor")
	}
	absPath := placementPath
	if !filepath.IsAbs(absPath) && e.ProjectPath != "" {
		absPath = filepath.Join(filepath.Dir(e.ProjectPath), filepath.FromSlash(placementPath))
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		e.placement.lastError = err.Error()
		e.notify()
		return err
	}
	p, err := procgen.ParsePlacement(data)
	if err != nil {
		e.placement.lastError = err.Error()
		e.notify()
		return err
	}
	source := filepath.ToSlash(placementPath)
	if rel, ok := e.projectRel(absPath); ok {
		source = rel
	}
	e.placement.path = absPath
	e.placement.source = source
	e.placement.fileHash = sha256.Sum256(data)
	e.placement.hasHash = true
	e.placement.placement = p
	e.placement.show = true
	e.placement.autoRerun = true
	if err := e.RerunPlacementPreview(); err != nil {
		return err
	}
	return nil
}

// SetPlacementPreview attaches an in-memory procgen.Placement for viewport preview and live rerun without requiring a file on disk.
func (e *Editor) SetPlacementPreview(p *procgen.Placement, source string) error {
	if e == nil {
		return fmt.Errorf("editor: nil editor")
	}
	if p == nil {
		e.ClosePlacementPreview()
		return nil
	}
	if err := p.Validate(); err != nil {
		e.placement.lastError = err.Error()
		e.notify()
		return err
	}
	e.placement.path = ""
	e.placement.source = source
	e.placement.hasHash = false
	e.placement.placement = p
	e.placement.show = true
	e.placement.autoRerun = true
	return e.RerunPlacementPreview()
}

// ClosePlacementPreview clears the active placement preview and hides its viewport overlay.
func (e *Editor) ClosePlacementPreview() {
	if e == nil {
		return
	}
	e.placement = placementPreviewState{}
	e.notify()
}

// ShowPlacementPreview reports whether the placement preview overlay is visible in the 2D/3D viewport.
func (e *Editor) ShowPlacementPreview() bool {
	return e != nil && e.placement.show && len(e.placement.points) > 0
}

// SetShowPlacementPreview toggles drawing the placement preview points in the viewport.
func (e *Editor) SetShowPlacementPreview(show bool) {
	if e == nil || e.placement.show == show {
		return
	}
	e.placement.show = show
	e.notify()
}

// SetPlacementCellScale sets an optional 2D cell-to-world multiplier used for 2D preview markers and ApplyPlacementPreview (0 means 1).
func (e *Editor) SetPlacementCellScale(scale float32) {
	if e == nil || math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) || scale < 0 {
		return
	}
	e.placement.cellScale = scale
	e.notify()
}

// PlacementPreviewPath returns the file path of the open placement preview, or "" when none is open or it was set in memory.
func (e *Editor) PlacementPreviewPath() string {
	if e == nil {
		return ""
	}
	return e.placement.path
}

// PlacementPreviewPoints returns a copy of the currently previewed placement points.
func (e *Editor) PlacementPreviewPoints() []procgen.PlacementPoint {
	if e == nil || len(e.placement.points) == 0 {
		return nil
	}
	return slices.Clone(e.placement.points)
}

// PlacementPreviewError returns the last placement parse or evaluation error, or "".
func (e *Editor) PlacementPreviewError() string {
	if e == nil {
		return ""
	}
	return e.placement.lastError
}

func (e *Editor) placementSceneOptions() sceneformat.PlacementSceneOptions {
	opts := sceneformat.PlacementSceneOptions{
		FS:         e.navMeshAssetFS(),
		Source:     e.placement.source,
		CellScaleX: e.placement.cellScale,
		CellScaleY: e.placement.cellScale,
	}
	if e.terrain != nil {
		if e.terrain.hm != nil {
			opts.Heightmap = e.terrain.hm
		}
		if len(e.terrain.foliage) > 0 {
			opts.DensityMaps = e.terrain.foliage
		}
	}
	return opts
}

// RerunPlacementPreview re-evaluates the attached placement against the current open scene and live terrain heightmap, updating preview points.
func (e *Editor) RerunPlacementPreview() error {
	if e == nil || e.placement.placement == nil {
		return nil
	}
	if e.placement.rerunning {
		return nil
	}
	e.placement.rerunning = true
	defer func() { e.placement.rerunning = false }()

	opts := e.placementSceneOptions()
	in, err := sceneformat.ExtractPlacementInput(e.Doc, opts)
	if err == nil {
		in, err = sceneformat.ResolvePlacementDensityMaps(e.placement.placement, in, opts)
	}
	if err != nil {
		e.placement.lastError = err.Error()
		e.placement.points = nil
		e.notify()
		return err
	}
	pts, err := e.placement.placement.Points(in)
	if err != nil {
		e.placement.lastError = err.Error()
		e.placement.points = nil
		e.notify()
		return err
	}
	e.placement.points = pts
	e.placement.lastError = ""
	e.notify()
	return nil
}

// maybeRerunPlacementPreview reruns the attached placement preview after any scene or terrain mutation when autoRerun is enabled.
func (e *Editor) maybeRerunPlacementPreview() {
	if e == nil || !e.placement.autoRerun || e.placement.placement == nil || e.placement.rerunning {
		return
	}
	_ = e.RerunPlacementPreview()
}

// checkPlacementDiskChanges reloads and reruns the attached *.placement.yaml when it changes on disk.
func (e *Editor) checkPlacementDiskChanges() bool {
	if e == nil || e.placement.path == "" || !e.placement.hasHash {
		return false
	}
	data, err := os.ReadFile(e.placement.path)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(data)
	if sum == e.placement.fileHash {
		return false
	}
	e.placement.fileHash = sum
	p, err := procgen.ParsePlacement(data)
	if err != nil {
		e.placement.lastError = err.Error()
		e.placement.points = nil
		e.notify()
		return true
	}
	e.placement.placement = p
	_ = e.RerunPlacementPreview()
	return true
}

// ApplyPlacementPreview runs the attached placement into the open scene as a clearly marked generated group via the editor's undo stack.
func (e *Editor) ApplyPlacementPreview() (*sceneformat.PlacementApplyResult, error) {
	if e == nil || e.Doc == nil {
		return nil, fmt.Errorf("editor: no scene is open")
	}
	if e.placement.placement == nil {
		return nil, fmt.Errorf("editor: no placement preview is open")
	}
	before := e.Doc.Clone()
	after := e.Doc.Clone()
	res, err := sceneformat.ApplyPlacement(after, e.placement.placement, e.placementSceneOptions())
	if err != nil {
		e.placement.lastError = err.Error()
		e.notify()
		return nil, err
	}
	e.placement.points = slices.Clone(res.Points)
	e.placement.lastError = ""
	e.History.Execute(&replaceSceneCmd{
		ed:     e,
		label:  "Apply placement " + res.GroupID,
		before: before,
		after:  after,
	})
	e.Status = fmt.Sprintf("Placed %d objects in %s", res.ObjectsPlaced, res.GroupID)
	return res, nil
}

// drawPlacementOverlay2D draws preview markers and orientation ticks for the active placement preview in the 2D edit viewport.
func (e *Editor) drawPlacementOverlay2D(d *core.Drawing, _ *sceneformat.BuiltScene) {
	if !e.ShowPlacementPreview() || d == nil || e.playing {
		return
	}
	toCanvas := e.layerAffineFor(sceneformat.SpaceWorld, 1, 1)
	scale := strokeScale(toCanvas)
	if scale <= 0 {
		scale = 1
	}
	cellScale := e.placement.cellScale
	if cellScale == 0 {
		cellScale = 1
	}
	pal := e.activePalette()
	fillCol := ui.Alpha(pal.Added.Fg, 0.72)
	strokeCol := ui.Alpha(pal.Accent.Edge, 0.92)
	r := float32(4.0) / scale
	lw := float32(1.25) / scale

	d.Save()
	applyAffine(d, toCanvas)
	d.SetFillColor(fillCol).SetStrokeColor(strokeCol).SetLineWidth(lw)
	for _, pt := range e.placement.points {
		x := pt.X * cellScale
		y := pt.Y * cellScale
		rad := r
		if pt.Scale > 0 {
			rad *= float32(math.Max(0.5, math.Min(2.0, float64(pt.Scale))))
		}
		d.BeginPath().Ellipse(x, y, rad, rad).Fill().Stroke()
		if pt.Rotation != 0 {
			ang := float64(pt.Rotation) * (math.Pi / 180.0)
			dx := float32(math.Cos(ang)) * rad * 1.8
			dy := float32(math.Sin(ang)) * rad * 1.8
			d.BeginPath().MoveTo(x, y).LineTo(x+dx, y+dy).Stroke()
		}
	}
	d.Restore()
}

// drawPlacementOverlay3D projects each active placement preview point onto the 3D viewport as a ground crosshair and aligned normal tick.
func (e *Editor) drawPlacementOverlay3D(d *core.Drawing, w, h float32) {
	if !e.ShowPlacementPreview() || d == nil || e.playing {
		return
	}
	pal := e.activePalette()
	markerCol := ui.Alpha(pal.Added.Fg, 0.9)
	normalCol := ui.Alpha(pal.Accent.Fg, 0.85)

	const arm float32 = 0.35
	const normalLen float32 = 0.9
	d.Save().SetStrokeColor(markerCol).SetLineWidth(1.5).BeginPath()
	hasMarker := false
	for _, pt := range e.placement.points {
		cx, cy, cz := pt.X, pt.Height+0.05, pt.Y
		if x0, y0, x1, y1, vis := e.Camera3D.projectSegment([3]float32{cx - arm, cy, cz}, [3]float32{cx + arm, cy, cz}, w, h); vis {
			d.MoveTo(x0, y0).LineTo(x1, y1)
			hasMarker = true
		}
		if x0, y0, x1, y1, vis := e.Camera3D.projectSegment([3]float32{cx, cy, cz - arm}, [3]float32{cx, cy, cz + arm}, w, h); vis {
			d.MoveTo(x0, y0).LineTo(x1, y1)
			hasMarker = true
		}
	}
	if hasMarker {
		d.Stroke()
	}
	d.Restore()

	d.Save().SetStrokeColor(normalCol).SetLineWidth(1.25).BeginPath()
	hasNorm := false
	for _, pt := range e.placement.points {
		nx, ny, nz := pt.Normal.X, pt.Normal.Y, pt.Normal.Z
		if nx == 0 && ny == 0 && nz == 0 {
			ny = 1
		}
		a := [3]float32{pt.X, pt.Height + 0.05, pt.Y}
		b := [3]float32{pt.X + nx*normalLen, pt.Height + 0.05 + ny*normalLen, pt.Y + nz*normalLen}
		if x0, y0, x1, y1, vis := e.Camera3D.projectSegment(a, b, w, h); vis {
			d.MoveTo(x0, y0).LineTo(x1, y1)
			hasNorm = true
		}
	}
	if hasNorm {
		d.Stroke()
	}
	d.Restore()
}
