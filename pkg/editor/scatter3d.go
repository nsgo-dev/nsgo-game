package editor

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

const scatter3DTag = "scatter3d"

// ScatterBrush3DMode selects whether the 3D foliage/prop scatter brush is off,
// painting new explicit instances, or erasing existing scattered instances.
type ScatterBrush3DMode int

const (
	// ScatterBrushOff leaves normal 3D viewport selection, gizmos, and navigation active.
	ScatterBrushOff ScatterBrush3DMode = iota
	// ScatterBrushPaint scatters explicit foliage or prop instances onto hit surfaces.
	ScatterBrushPaint
	// ScatterBrushErase removes explicit foliage or scattered prop instances within Radius.
	ScatterBrushErase
)

// String returns a human-readable label for m.
func (m ScatterBrush3DMode) String() string {
	switch m {
	case ScatterBrushOff:
		return "Off"
	case ScatterBrushPaint:
		return "Paint"
	case ScatterBrushErase:
		return "Erase"
	default:
		return "Unknown"
	}
}

// ScatterTarget3D selects whether the 3D scatter brush writes explicit terrain
// foliage instances (world3d.FoliageLayerDoc.Instances), 3D scene prop objects
// (sceneformat.ObjectDoc), or chooses automatically from the hit surface.
type ScatterTarget3D int

const (
	// ScatterTargetAuto writes explicit terrain foliage instances when hitting an open terrain
	// with a foliage layer and no explicit prop asset override, and places scene prop objects
	// when hitting arbitrary 3D scene meshes or when a prop asset is configured.
	ScatterTargetAuto ScatterTarget3D = iota
	// ScatterTargetFoliage always targets the open terrain's selected FoliageLayerDoc.Instances.
	ScatterTargetFoliage
	// ScatterTargetProp always places and erases 3D scene prop objects (on terrain or arbitrary meshes).
	ScatterTargetProp
)

// String returns a human-readable label for t.
func (t ScatterTarget3D) String() string {
	switch t {
	case ScatterTargetAuto:
		return "Auto"
	case ScatterTargetFoliage:
		return "Foliage"
	case ScatterTargetProp:
		return "Props"
	default:
		return "Unknown"
	}
}

// ScatterBrush3D configures the direct 3D foliage and prop scatter brush.
type ScatterBrush3D struct {
	// Mode activates painting or erasing (ScatterBrushOff disables scatter brushing).
	Mode ScatterBrush3DMode
	// Target selects automatic, terrain foliage, or scene prop placement.
	Target ScatterTarget3D
	// Radius is the world-space brush radius in meters (> 0; defaults to 5 when <= 0).
	Radius float32
	// Density is the target candidate instances per square meter (> 0; defaults to 0.5 when <= 0).
	Density float32
	// MinSpacing is the minimum Euclidean distance between instances in meters (>= 0; clamped to 0 when < 0; DefaultScatterBrush3D sets 1.0).
	MinSpacing float32
	// MinSlope is the minimum allowed surface slope angle from +Y in degrees [0, 90].
	MinSlope float32
	// MaxSlope is the maximum allowed surface slope angle from +Y in degrees [0, 90] (defaults to 45 when < 0 or non-finite, or 90 when both MinSlope and MaxSlope are 0; DefaultScatterBrush3D sets 45).
	MaxSlope float32
	// AlignToNormal blends instance up-axis alignment from upright +Y (0) to hit surface normal (1).
	AlignToNormal float32
	// ScaleMin is the minimum uniform scale (> 0; defaults to 0.8 when <= 0).
	ScaleMin float32
	// ScaleMax is the maximum uniform scale (>= ScaleMin; defaults to 1.2 when <= 0).
	ScaleMax float32
	// YawMin is the minimum random yaw rotation about the aligned up axis in radians.
	YawMin float32
	// YawMax is the maximum random yaw rotation about the aligned up axis in radians (>= YawMin; defaults to 2*pi when non-finite; DefaultScatterBrush3D sets 2*pi).
	YawMax float32
	// Seed seeds deterministic candidate positions, scales, and yaw rotations.
	Seed uint64
	// FoliageIndex selects the foliage layer in TerrainDoc.Foliage when targeting terrain foliage.
	FoliageIndex int
	// PropMesh selects a built-in primitive mesh name (e.g. "cylinder", "box", "sphere") for placed scene props.
	PropMesh string
	// PropModel selects a project-relative 3D model path (e.g. "models/rock.glb") for placed scene props.
	PropModel string
	// PropMaterial optionally overrides the material file for placed scene props.
	PropMaterial string
	// PropScene optionally instances a scene/prefab file for placed scene props.
	PropScene string
	// LayerName optionally selects the destination scene layer for placed props (defaults to ActiveLayer or first world layer).
	LayerName string
}

// DefaultScatterBrush3D returns sensible defaults for the 3D foliage and prop scatter brush.
func DefaultScatterBrush3D() ScatterBrush3D {
	return ScatterBrush3D{
		Mode:          ScatterBrushOff,
		Target:        ScatterTargetAuto,
		Radius:        5,
		Density:       0.5,
		MinSpacing:    1.0,
		MinSlope:      0,
		MaxSlope:      45,
		AlignToNormal: 0.5,
		ScaleMin:      0.8,
		ScaleMax:      1.2,
		YawMin:        0,
		YawMax:        float32(2 * math.Pi),
		Seed:          1,
		PropMesh:      "",
	}
}

func normalizeScatterBrush3D(b ScatterBrush3D) ScatterBrush3D {
	if b.Mode < ScatterBrushOff || b.Mode > ScatterBrushErase {
		b.Mode = ScatterBrushOff
	}
	if b.Target < ScatterTargetAuto || b.Target > ScatterTargetProp {
		b.Target = ScatterTargetAuto
	}
	if !finite32(b.Radius) || b.Radius <= 0 {
		b.Radius = 5
	}
	if !finite32(b.Density) || b.Density <= 0 {
		b.Density = 0.5
	}
	if !finite32(b.MinSpacing) || b.MinSpacing < 0 {
		b.MinSpacing = 0
	}
	if !finite32(b.MinSlope) || b.MinSlope < 0 {
		b.MinSlope = 0
	} else if b.MinSlope > 90 {
		b.MinSlope = 90
	}
	if !finite32(b.MaxSlope) || b.MaxSlope < 0 {
		b.MaxSlope = 45
	} else if b.MaxSlope > 90 {
		b.MaxSlope = 90
	}
	if b.MinSlope == 0 && b.MaxSlope == 0 {
		b.MaxSlope = 90
	}
	if b.MaxSlope < b.MinSlope {
		b.MaxSlope = b.MinSlope
	}
	b.AlignToNormal = clamp01f32(b.AlignToNormal)
	if !finite32(b.ScaleMin) || b.ScaleMin <= 0 {
		b.ScaleMin = 0.8
	}
	if !finite32(b.ScaleMax) || b.ScaleMax <= 0 {
		b.ScaleMax = max(b.ScaleMin, float32(1.2))
	}
	if b.ScaleMax < b.ScaleMin {
		b.ScaleMax = b.ScaleMin
	}
	if !finite32(b.YawMin) {
		b.YawMin = 0
	}
	if !finite32(b.YawMax) {
		b.YawMax = float32(2 * math.Pi)
	}
	if b.YawMax < b.YawMin {
		b.YawMax = b.YawMin
	}
	if b.FoliageIndex < 0 {
		b.FoliageIndex = 0
	}
	b.PropMesh = strings.TrimSpace(b.PropMesh)
	b.PropModel = strings.TrimSpace(b.PropModel)
	b.PropMaterial = strings.TrimSpace(b.PropMaterial)
	b.PropScene = strings.TrimSpace(b.PropScene)
	b.LayerName = strings.TrimSpace(b.LayerName)
	return b
}

// ScatterHit3D describes a surface intersection for the 3D scatter brush.
type ScatterHit3D struct {
	Point     math3d.Vec3
	Normal    math3d.Vec3
	OnTerrain bool
	ObjectID  string
}

type scatter3DState struct {
	brush    ScatterBrush3D
	stroke   *scatter3DStroke
	hoverOK  bool
	hoverHit ScatterHit3D
}

type scatterPropRecord struct {
	layerIdx int
	objIdx   int
	doc      sceneformat.ObjectDoc
}

const maxScatterInstancesPerStroke = 1024

type scatter3DStroke struct {
	brush         ScatterBrush3D
	target        ScatterTarget3D // resolved to ScatterTargetFoliage or ScatterTargetProp
	lastPos       math3d.Vec3
	dabIndex      uint64
	placedCount   int
	usedIDs       map[string]struct{}
	nextIDSeq     int
	terrainState  *terrainState
	foliageIndex  int
	foliageBefore []world3d.FoliageInstanceDoc
	addedProps    []scatterPropRecord
	removedProps  []scatterPropRecord
}

// ScatterBrush3D returns the active 3D scatter brush configuration.
func (e *Editor) ScatterBrush3D() ScatterBrush3D {
	if e == nil {
		return DefaultScatterBrush3D()
	}
	return e.scatter3D.brush
}

// SetScatterBrush3D updates the 3D scatter brush configuration, ending any active stroke first.
func (e *Editor) SetScatterBrush3D(b ScatterBrush3D) {
	if e == nil {
		return
	}
	e.endScatter3DStrokeForChange()
	b = normalizeScatterBrush3D(b)
	e.scatter3D.brush = b
	if b.Mode != ScatterBrushOff {
		e.endTerrainStrokeForChange()
		e.terrainBrush.Mode = TerrainBrushNone
		if e.Tool == ToolPlace {
			e.Tool = ToolSelect
		}
		e.cancelActive3DInteractions()
		e.CancelComponentGizmoDrag3D()
		e.CancelPluginDrag3D()
		e.ClearPluginHover3D()
		e.Status = "Scatter Brush: " + b.Mode.String()
	} else {
		e.scatter3D.hoverOK = false
	}
	e.notify()
}

// SetScatterBrush3DMode switches the 3D scatter brush mode while keeping its other parameters.
func (e *Editor) SetScatterBrush3DMode(mode ScatterBrush3DMode) {
	if e == nil {
		return
	}
	b := e.scatter3D.brush
	b.Mode = mode
	e.SetScatterBrush3D(b)
}

// Scatter3DStrokeActive reports whether a 3D scatter brush stroke is currently in progress.
func (e *Editor) Scatter3DStrokeActive() bool {
	return e != nil && e.scatter3D.stroke != nil
}

// TerrainFoliageInstances returns a copy of the explicit hand-placed instances
// for the named foliage layer on the open terrain, or nil when not found.
func (e *Editor) TerrainFoliageInstances(name string) []world3d.FoliageInstanceDoc {
	if !e.TerrainOpen() {
		return nil
	}
	for i := range e.terrain.doc.Foliage {
		if e.terrain.doc.Foliage[i].Name == name {
			return slices.Clone(e.terrain.doc.Foliage[i].Instances)
		}
	}
	return nil
}

// ScatteredProps3D returns pointers to all scene objects placed by the 3D scatter brush.
func (e *Editor) ScatteredProps3D() []*sceneformat.ObjectDoc {
	if e == nil || e.Doc == nil {
		return nil
	}
	var out []*sceneformat.ObjectDoc
	for li := range e.Doc.Layers {
		for oi := range e.Doc.Layers[li].Objects {
			o := &e.Doc.Layers[li].Objects[oi]
			if isScatteredProp3D(o) {
				out = append(out, o)
			}
		}
	}
	return out
}

func isScatteredProp3D(o *sceneformat.ObjectDoc) bool {
	return o != nil && slices.Contains(o.Groups, scatter3DTag)
}

// RaycastScatterSurface3D casts a ray from the 3D viewport camera through pixel
// (sx, sy) and returns the nearest surface hit across both arbitrary 3D scene
// meshes and any open terrain, skipping hidden/locked objects and previously
// scattered props so instances land cleanly on the underlying surface.
func (e *Editor) RaycastScatterSurface3D(sx, sy, w, h float32) (ScatterHit3D, bool) {
	if e == nil || w <= 0 || h <= 0 || !finite32(sx) || !finite32(sy) {
		return ScatterHit3D{}, false
	}
	orig32, dir32 := e.Camera3D.ScreenRay(sx, sy, w, h)
	ray := math3d.Ray{
		Origin: math3d.Vec3{X: orig32[0], Y: orig32[1], Z: orig32[2]},
		Dir:    math3d.Vec3{X: dir32[0], Y: dir32[1], Z: dir32[2]},
	}
	return e.raycastScatterSurfaceRay(ray, 50000)
}

func (e *Editor) raycastScatterSurfaceRay(ray math3d.Ray, maxDist float32) (ScatterHit3D, bool) {
	if e == nil || maxDist <= 0 {
		return ScatterHit3D{}, false
	}
	dirLen := ray.Dir.Len()
	if !finite32(dirLen) || dirLen <= 1e-7 {
		return ScatterHit3D{}, false
	}
	unitRay := math3d.Ray{
		Origin: ray.Origin,
		Dir:    ray.Dir.Scale(1 / dirLen),
	}

	var best ScatterHit3D
	bestT := maxDist + 1
	found := false

	// 1. Check all scene 3D meshes and scene-attached terrains via scene3d world raycast.
	if e.Doc != nil {
		s := e.scene3D()
		if s != nil && s.world != nil {
			for _, hit := range s.world.Raycast(unitRay, math.MaxUint32) {
				if hit.T < 0 || hit.T > maxDist || hit.T >= bestT {
					continue
				}
				var objID string
				isTerrain := false
				if d, ok := scene3d.AttachmentAs[*scenemodel.Drawable](hit.Node, scenemodel.AttachmentKey); ok {
					objID = d.Object
				} else if tr, ok := scene3d.AttachmentAs[*scenemodel.Terrain](hit.Node, scenemodel.TerrainAttachmentKey); ok {
					objID = tr.Object
					isTerrain = true
				} else {
					continue
				}
				owner := e.docObjectFor(objID)
				if owner == "" || e.pickBlocked3D(owner) {
					continue
				}
				if obj, _ := e.FindResolvedObject(owner); isScatteredProp3D(obj) {
					continue
				}
				n := hit.Normal
				if n.LenSq() < 1e-12 {
					n = math3d.Vec3Up()
				} else {
					n = n.Norm()
					if n.Dot(unitRay.Dir) > 0 {
						n = n.Neg()
					}
				}
				bestT = hit.T
				best = ScatterHit3D{
					Point:     hit.Point,
					Normal:    n,
					OnTerrain: isTerrain,
					ObjectID:  owner,
				}
				found = true
				break
			}
		}
	}

	// 2. Also check standalone open terrain not attached to the 3D scene build.
	if e.TerrainOpen() && !e.isOpenTerrainInScene3D() {
		localRay := unitRay
		localMaxDist := maxDist
		worldMat := e.activeTerrainWorldMatrix()
		hasWorld := worldMat != math3d.Mat4Identity()
		var normalMat math3d.Mat4
		hasNormalMat := false
		if hasWorld {
			if inv, ok := worldMat.Inverse(); ok {
				lo := inv.TransformPoint(unitRay.Origin)
				ld := inv.TransformDir(unitRay.Dir)
				if l := ld.Len(); l > 1e-12 {
					localRay = math3d.Ray{Origin: lo, Dir: ld.Scale(1 / l)}
					localMaxDist = maxDist * l
				}
				normalMat = inv.Transpose()
				hasNormalMat = true
			}
		}
		if hit, ok := e.terrain.hm.Raycast(localRay, localMaxDist); ok {
			pt := hit.Point
			n := hit.Normal
			if hasWorld {
				pt = worldMat.TransformPoint(pt)
				if hasNormalMat {
					n = normalMat.TransformDir(n)
				} else {
					n = worldMat.TransformDir(n)
				}
			}
			if n.LenSq() < 1e-12 {
				n = math3d.Vec3Up()
			} else {
				n = n.Norm()
				if n.Dot(unitRay.Dir) > 0 {
					n = n.Neg()
				}
			}
			t := pt.Sub(unitRay.Origin).Len()
			if t <= maxDist && (!found || t < bestT) {
				bestT = t
				best = ScatterHit3D{
					Point:     pt,
					Normal:    n,
					OnTerrain: true,
					ObjectID:  e.terrain.objectID,
				}
				found = true
			}
		}
	}

	return best, found
}

// SetScatter3DHoverAt updates the 3D scatter brush cursor preview at viewport pixel (sx, sy).
func (e *Editor) SetScatter3DHoverAt(sx, sy, w, h float32) {
	if e == nil || e.scatter3D.brush.Mode == ScatterBrushOff || e.playing {
		return
	}
	hit, ok := e.RaycastScatterSurface3D(sx, sy, w, h)
	changed := ok != e.scatter3D.hoverOK || (ok && !hit.Point.ApproxEqual(e.scatter3D.hoverHit.Point, 1e-3))
	e.scatter3D.hoverOK = ok
	if ok {
		e.scatter3D.hoverHit = hit
	}
	if changed {
		e.notify()
	}
}

// ClearScatter3DHover hides the 3D scatter brush cursor preview.
func (e *Editor) ClearScatter3DHover() {
	if e == nil || !e.scatter3D.hoverOK {
		return
	}
	e.scatter3D.hoverOK = false
	e.notify()
}

func (e *Editor) resolveScatterTarget(b ScatterBrush3D, onTerrain bool) ScatterTarget3D {
	if b.Target == ScatterTargetFoliage {
		return ScatterTargetFoliage
	}
	if b.Target == ScatterTargetProp {
		return ScatterTargetProp
	}
	hasExplicitProp := b.PropMesh != "" || b.PropModel != "" || b.PropScene != ""
	if onTerrain && !hasExplicitProp && e.TerrainOpen() && len(e.terrain.doc.Foliage) > 0 {
		return ScatterTargetFoliage
	}
	return ScatterTargetProp
}

// BeginScatter3DStrokeAt raycasts pixel (sx, sy) against terrain and 3D scene
// meshes and starts a scatter paint/erase stroke at the hit surface.
func (e *Editor) BeginScatter3DStrokeAt(sx, sy, w, h float32) bool {
	hit, ok := e.RaycastScatterSurface3D(sx, sy, w, h)
	if !ok {
		return false
	}
	e.scatter3D.hoverOK = true
	e.scatter3D.hoverHit = hit
	return e.BeginScatter3DStroke(hit.Point, hit.Normal, hit.OnTerrain)
}

// ContinueScatter3DStrokeAt raycasts pixel (sx, sy) and extends the active
// 3D scatter stroke to the new hit surface.
func (e *Editor) ContinueScatter3DStrokeAt(sx, sy, w, h float32) {
	if !e.Scatter3DStrokeActive() {
		return
	}
	hit, ok := e.RaycastScatterSurface3D(sx, sy, w, h)
	if !ok {
		return
	}
	e.scatter3D.hoverOK = true
	e.scatter3D.hoverHit = hit
	e.ContinueScatter3DStroke(hit.Point, hit.Normal, hit.OnTerrain)
}

// BeginScatter3DStroke starts a 3D scatter brush stroke at world surface point
// pos with unit surface normal, applying the first dab immediately.
func (e *Editor) BeginScatter3DStroke(pos, normal math3d.Vec3, onTerrain bool) bool {
	if e == nil || e.playing || e.HistoryPreviewActive() || e.scatter3D.stroke != nil {
		return false
	}
	if !finiteVec3(pos) {
		return false
	}
	b := normalizeScatterBrush3D(e.scatter3D.brush)
	if b.Mode == ScatterBrushOff {
		return false
	}
	if !finiteVec3(normal) || normal.LenSq() < 1e-12 {
		normal = math3d.Vec3Up()
	} else {
		normal = normal.Norm()
	}
	target := e.resolveScatterTarget(b, onTerrain)
	stroke := &scatter3DStroke{
		brush:   b,
		target:  target,
		lastPos: pos,
	}
	if target == ScatterTargetFoliage {
		if !e.TerrainOpen() || len(e.terrain.doc.Foliage) == 0 {
			return false
		}
		flIdx := clampInt(b.FoliageIndex, 0, len(e.terrain.doc.Foliage)-1)
		stroke.terrainState = e.terrain
		stroke.foliageIndex = flIdx
		stroke.foliageBefore = slices.Clone(e.terrain.doc.Foliage[flIdx].Instances)
	} else {
		if e.Doc == nil {
			return false
		}
		stroke.usedIDs = e.collectUsedObjectIDs()
	}
	e.scatter3D.stroke = stroke
	if e.applyScatter3DDab(pos, normal, onTerrain) {
		e.flushScatter3DStrokeVisuals(stroke)
	}
	e.notify()
	return true
}

// ContinueScatter3DStroke extends the active 3D scatter brush stroke to pos,
// spacing intermediate dabs when dragging quickly.
func (e *Editor) ContinueScatter3DStroke(pos, normal math3d.Vec3, onTerrain bool) {
	if !e.Scatter3DStrokeActive() || !finiteVec3(pos) {
		return
	}
	if !finiteVec3(normal) || normal.LenSq() < 1e-12 {
		normal = math3d.Vec3Up()
	} else {
		normal = normal.Norm()
	}
	s := e.scatter3D.stroke
	delta := pos.Sub(s.lastPos)
	dist := delta.Len()
	step := max(s.brush.Radius*0.5, float32(0.25))
	changed := false
	if dist <= step {
		changed = e.applyScatter3DDab(pos, normal, onTerrain)
	} else {
		n := clampInt(int(math.Ceil(float64(dist/step))), 1, 32)
		for i := 1; i <= n; i++ {
			frac := float32(i) / float32(n)
			p := s.lastPos.Add(delta.Scale(frac))
			if e.applyScatter3DDab(p, normal, onTerrain) {
				changed = true
			}
		}
	}
	s.lastPos = pos
	if changed {
		e.flushScatter3DStrokeVisuals(s)
	}
	e.notify()
}

// EndScatter3DStroke commits the active 3D scatter stroke as a single undoable
// History command, returning false on a zero-delta no-op stroke.
func (e *Editor) EndScatter3DStroke() bool {
	if !e.Scatter3DStrokeActive() {
		return false
	}
	s := e.scatter3D.stroke
	e.scatter3D.stroke = nil

	if s.target == ScatterTargetFoliage {
		t := s.terrainState
		if t == nil || t.doc == nil || s.foliageIndex < 0 || s.foliageIndex >= len(t.doc.Foliage) {
			return false
		}
		after := slices.Clone(t.doc.Foliage[s.foliageIndex].Instances)
		if slices.Equal(s.foliageBefore, after) {
			return false
		}
		t.nextStateID++
		label := "Scatter Foliage " + t.doc.Foliage[s.foliageIndex].Name
		if s.brush.Mode == ScatterBrushErase {
			label = "Erase Foliage " + t.doc.Foliage[s.foliageIndex].Name
		}
		cmd := &scatter3DFoliageCmd{
			ed:            e,
			state:         t,
			foliageIndex:  s.foliageIndex,
			label:         label,
			beforeStateID: t.curStateID,
			afterStateID:  t.nextStateID,
			before:        s.foliageBefore,
			after:         after,
		}
		e.History.Execute(cmd)
		return true
	}

	if len(s.addedProps) == 0 && len(s.removedProps) == 0 {
		return false
	}
	label := "Scatter Props"
	if s.brush.Mode == ScatterBrushErase {
		label = "Erase Scattered Props"
	}
	cmd := &scatter3DPropCmd{
		ed:      e,
		label:   label,
		added:   s.addedProps,
		removed: s.removedProps,
	}
	// Changes are already applied live; push via History with Do() idempotent.
	cmd.applied = true
	e.History.Execute(cmd)
	return true
}

// CancelScatter3DStroke aborts the active 3D scatter stroke and restores all
// modified instances without recording a History entry.
func (e *Editor) CancelScatter3DStroke() {
	if !e.Scatter3DStrokeActive() {
		return
	}
	s := e.scatter3D.stroke
	e.scatter3D.stroke = nil

	if s.target == ScatterTargetFoliage {
		t := s.terrainState
		if t != nil && t.doc != nil && s.foliageIndex >= 0 && s.foliageIndex < len(t.doc.Foliage) {
			t.doc.Foliage[s.foliageIndex].Instances = s.foliageBefore
			e.syncTerrainFoliageInstances(t)
		}
		e.notify()
		return
	}

	// Undo live prop additions or removals.
	if len(s.addedProps) > 0 {
		e.removeScatterProps(s.addedProps)
	}
	if len(s.removedProps) > 0 {
		e.restoreScatterProps(s.removedProps)
	}
	e.Rebuild()
	e.notify()
}

func (e *Editor) endScatter3DStrokeForChange() {
	if e != nil && e.Scatter3DStrokeActive() {
		e.EndScatter3DStroke()
	}
}

func (e *Editor) flushScatter3DStrokeVisuals(s *scatter3DStroke) {
	if e == nil || s == nil {
		return
	}
	if s.target == ScatterTargetFoliage {
		e.syncTerrainFoliageInstances(s.terrainState)
		return
	}
	e.Rebuild()
}

func (e *Editor) applyScatter3DDab(pos, normal math3d.Vec3, onTerrain bool) bool {
	s := e.scatter3D.stroke
	if s == nil {
		return false
	}
	dabIdx := s.dabIndex
	s.dabIndex++

	if s.target == ScatterTargetFoliage {
		return e.applyScatterFoliageDab(s, pos, normal, dabIdx)
	}
	return e.applyScatterPropDab(s, pos, normal, onTerrain, dabIdx)
}

func (e *Editor) applyScatterFoliageDab(s *scatter3DStroke, pos, normal math3d.Vec3, dabIdx uint64) bool {
	t := s.terrainState
	if t == nil || t.hm == nil || t.doc == nil || s.foliageIndex < 0 || s.foliageIndex >= len(t.doc.Foliage) {
		return false
	}
	fl := &t.doc.Foliage[s.foliageIndex]
	hm := t.hm
	b := s.brush

	worldMat := e.activeTerrainWorldMatrix()
	hasWorld := worldMat != math3d.Mat4Identity()
	var invMat, normalMat math3d.Mat4
	hasInv := false
	if hasWorld {
		if inv, ok := worldMat.Inverse(); ok {
			invMat = inv
			normalMat = inv.Transpose()
			hasInv = true
		}
	}

	toWorldPos := func(px, pz float32) (math3d.Vec3, bool) {
		hy, ok := hm.HeightAt(px, pz)
		if !ok {
			hy = hm.Origin.Y
		}
		lp := math3d.Vec3{X: px, Y: hy, Z: pz}
		if hasWorld {
			return worldMat.TransformPoint(lp), ok
		}
		return lp, ok
	}

	rSq := b.Radius * b.Radius
	if b.Mode == ScatterBrushErase {
		changed := false
		kept := fl.Instances[:0]
		for _, inst := range fl.Instances {
			wp, _ := toWorldPos(inst.Position[0], inst.Position[1])
			if wp.Sub(pos).LenSq() <= rSq {
				changed = true
				continue
			}
			kept = append(kept, inst)
		}
		if changed {
			fl.Instances = slices.Clone(kept)
		}
		return changed
	}

	if s.placedCount >= maxScatterInstancesPerStroke {
		return false
	}

	var existingWorld []math3d.Vec3
	spacingSq := b.MinSpacing * b.MinSpacing
	if spacingSq > 0 && len(fl.Instances) > 0 {
		existingWorld = make([]math3d.Vec3, len(fl.Instances))
		for i, ex := range fl.Instances {
			existingWorld[i], _ = toWorldPos(ex.Position[0], ex.Position[1])
		}
	}

	tangent, bitangent := scatterTangentBasis(normal)
	maxReachSq := (b.Radius * 1.35) * (b.Radius * 1.35)
	candidates := scatterCandidateCount(b.Radius, b.Density)
	rng := newScatterRNG(b.Seed, pos, dabIdx)
	changed := false

	for range candidates {
		if s.placedCount >= maxScatterInstancesPerStroke {
			break
		}
		u1 := rng.float32()
		u2 := rng.float32()
		yawRand := rng.float32()
		scaleRand := rng.float32()

		dist := b.Radius * float32(math.Sqrt(float64(u1)))
		theta := u2 * (2 * math.Pi)
		ox := dist * float32(math.Cos(float64(theta)))
		oz := dist * float32(math.Sin(float64(theta)))

		sampleWorld := pos.Add(tangent.Scale(ox)).Add(bitangent.Scale(oz))
		sampleLocal := sampleWorld
		if hasWorld && hasInv {
			sampleLocal = invMat.TransformPoint(sampleWorld)
		}
		px, pz := sampleLocal.X, sampleLocal.Z

		wp, ok := toWorldPos(px, pz)
		if !ok {
			continue
		}
		if wp.Sub(pos).LenSq() > maxReachSq {
			continue
		}
		n := hm.NormalAt(px, pz)
		if hasWorld {
			if hasInv {
				n = normalMat.TransformDir(n)
			} else {
				n = worldMat.TransformDir(n)
			}
		}
		if n.LenSq() < 1e-12 {
			n = math3d.Vec3Up()
		} else {
			n = n.Norm()
		}
		if !scatterSlopeAllowed(n, b.MinSlope, b.MaxSlope) {
			continue
		}
		if spacingSq > 0 {
			tooClose := false
			for _, ex := range existingWorld {
				if ex.Sub(wp).LenSq() < spacingSq {
					tooClose = true
					break
				}
			}
			if tooClose {
				continue
			}
		}
		yaw := b.YawMin + (b.YawMax-b.YawMin)*yawRand
		scale := b.ScaleMin + (b.ScaleMax-b.ScaleMin)*scaleRand
		fl.Instances = append(fl.Instances, world3d.FoliageInstanceDoc{
			Position: [2]float32{px, pz},
			Yaw:      yaw,
			Scale:    scale,
		})
		if spacingSq > 0 {
			existingWorld = append(existingWorld, wp)
		}
		s.placedCount++
		changed = true
	}
	return changed
}

func (e *Editor) applyScatterPropDab(s *scatter3DStroke, pos, normal math3d.Vec3, onTerrain bool, dabIdx uint64) bool {
	if e.Doc == nil || len(e.Doc.Layers) == 0 {
		return false
	}
	b := s.brush
	rSq := b.Radius * b.Radius

	if b.Mode == ScatterBrushErase {
		changed := false
		for li := range e.Doc.Layers {
			objs := e.Doc.Layers[li].Objects
			// Walk backwards so recorded indices restore accurately when re-inserted in reverse.
			for oi := len(objs) - 1; oi >= 0; oi-- {
				o := &objs[oi]
				if !isScatteredProp3D(o) {
					continue
				}
				dx := o.X - pos.X
				dy := o.Y - pos.Y
				dz := o.PosZ - pos.Z
				if dx*dx+dy*dy+dz*dz <= rSq {
					s.removedProps = append(s.removedProps, scatterPropRecord{
						layerIdx: li,
						objIdx:   oi,
						doc:      cloneObjectDoc(*o),
					})
					objs = append(objs[:oi], objs[oi+1:]...)
					changed = true
				}
			}
			e.Doc.Layers[li].Objects = objs
		}
		return changed
	}

	if s.placedCount >= maxScatterInstancesPerStroke {
		return false
	}

	layerIdx := e.scatterTargetLayerIndex(b.LayerName)
	if layerIdx < 0 {
		return false
	}

	// Collect existing scattered prop positions for MinSpacing checks.
	var existing []math3d.Vec3
	spacingSq := b.MinSpacing * b.MinSpacing
	if spacingSq > 0 {
		for li := range e.Doc.Layers {
			for oi := range e.Doc.Layers[li].Objects {
				o := &e.Doc.Layers[li].Objects[oi]
				if isScatteredProp3D(o) {
					existing = append(existing, math3d.Vec3{X: o.X, Y: o.Y, Z: o.PosZ})
				}
			}
		}
	}

	tangent, bitangent := scatterTangentBasis(normal)
	candidates := scatterCandidateCount(b.Radius, b.Density)
	rng := newScatterRNG(b.Seed, pos, dabIdx)
	probeOffset := max(b.Radius*1.5, float32(4.0))
	probeMaxDist := probeOffset * 2.5
	maxReachSq := (b.Radius * 1.35) * (b.Radius * 1.35)
	changed := false

	meshName, modelPath, matPath, scenePath := e.resolveScatterPropAsset(b)

	for range candidates {
		if s.placedCount >= maxScatterInstancesPerStroke {
			break
		}
		u1 := rng.float32()
		u2 := rng.float32()
		yawRand := rng.float32()
		scaleRand := rng.float32()

		dist := b.Radius * float32(math.Sqrt(float64(u1)))
		theta := u2 * (2 * math.Pi)
		ox := dist * float32(math.Cos(float64(theta)))
		oz := dist * float32(math.Sin(float64(theta)))

		sampleBase := pos.Add(tangent.Scale(ox)).Add(bitangent.Scale(oz))
		probeRay := math3d.Ray{
			Origin: sampleBase.Add(normal.Scale(probeOffset)),
			Dir:    normal.Scale(-1),
		}
		hit, ok := e.raycastScatterSurfaceRay(probeRay, probeMaxDist)
		if !ok {
			continue
		}
		if hit.Point.Sub(pos).LenSq() > maxReachSq {
			continue
		}
		if !scatterSlopeAllowed(hit.Normal, b.MinSlope, b.MaxSlope) {
			continue
		}
		if spacingSq > 0 {
			tooClose := false
			for _, ex := range existing {
				if ex.Sub(hit.Point).LenSq() < spacingSq {
					tooClose = true
					break
				}
			}
			if tooClose {
				continue
			}
		}

		yaw := b.YawMin + (b.YawMax-b.YawMin)*yawRand
		scale := b.ScaleMin + (b.ScaleMax-b.ScaleMin)*scaleRand
		rx, ry, rz := scatterAlignedEuler(hit.Normal, b.AlignToNormal, yaw)

		id := e.nextScatterPropID(s)
		obj := sceneformat.ObjectDoc{
			ID:       id,
			X:        hit.Point.X,
			Y:        hit.Point.Y,
			PosZ:     hit.Point.Z,
			RotX:     rx,
			RotY:     ry,
			RotZ:     rz,
			ScaleX:   sceneformat.Float32(scale),
			ScaleY:   sceneformat.Float32(scale),
			ScaleZ:   sceneformat.Float32(scale),
			Mesh:     meshName,
			Model:    modelPath,
			Material: matPath,
			Scene:    scenePath,
			Groups:   []string{scatter3DTag},
		}
		objIdx := len(e.Doc.Layers[layerIdx].Objects)
		e.Doc.Layers[layerIdx].Objects = append(e.Doc.Layers[layerIdx].Objects, obj)
		s.addedProps = append(s.addedProps, scatterPropRecord{
			layerIdx: layerIdx,
			objIdx:   objIdx,
			doc:      cloneObjectDoc(obj),
		})
		if spacingSq > 0 {
			existing = append(existing, hit.Point)
		}
		s.placedCount++
		changed = true
	}

	return changed
}

func (e *Editor) resolveScatterPropAsset(b ScatterBrush3D) (meshName, modelPath, matPath, scenePath string) {
	if b.PropScene != "" {
		return "", "", "", b.PropScene
	}
	if b.PropModel != "" {
		return "", b.PropModel, b.PropMaterial, ""
	}
	if b.PropMesh != "" {
		return b.PropMesh, "", b.PropMaterial, ""
	}
	if e.TerrainOpen() && len(e.terrain.doc.Foliage) > 0 {
		flIdx := clampInt(b.FoliageIndex, 0, len(e.terrain.doc.Foliage)-1)
		fl := e.terrain.doc.Foliage[flIdx]
		if fl.Mesh != "" {
			if sceneformat.IsModelPath(fl.Mesh) {
				return "", fl.Mesh, fl.Material, ""
			}
			return fl.Mesh, "", fl.Material, ""
		}
	}
	return "cylinder", "", b.PropMaterial, ""
}

func (e *Editor) scatterTargetLayerIndex(layerName string) int {
	if e.Doc == nil || len(e.Doc.Layers) == 0 {
		return -1
	}
	if layerName != "" {
		for i := range e.Doc.Layers {
			if e.Doc.Layers[i].Name == layerName {
				return i
			}
		}
	}
	if e.ActiveLayer != "" {
		for i := range e.Doc.Layers {
			if e.Doc.Layers[i].Name == e.ActiveLayer && e.Doc.Layers[i].EffectiveSpace() != sceneformat.SpaceScreen {
				return i
			}
		}
	}
	for i := range e.Doc.Layers {
		if e.Doc.Layers[i].EffectiveSpace() != sceneformat.SpaceScreen {
			return i
		}
	}
	return 0
}

func (e *Editor) collectUsedObjectIDs() map[string]struct{} {
	used := make(map[string]struct{})
	addDoc := func(doc *sceneformat.SceneDoc) {
		if doc == nil {
			return
		}
		for li := range doc.Layers {
			sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
				if o.ID != "" {
					used[o.ID] = struct{}{}
				}
				return true
			})
		}
	}
	addDoc(e.Doc)
	if e.Built != nil && e.Built.Doc != nil && e.Built.Doc != e.Doc {
		addDoc(e.Built.Doc)
	}
	return used
}

func (e *Editor) nextScatterPropID(s *scatter3DStroke) string {
	if s.usedIDs == nil {
		s.usedIDs = e.collectUsedObjectIDs()
	}
	for {
		s.nextIDSeq++
		id := fmt.Sprintf("scatter_%d", s.nextIDSeq)
		if _, exists := s.usedIDs[id]; !exists {
			s.usedIDs[id] = struct{}{}
			return id
		}
	}
}

func (e *Editor) syncTerrainFoliageInstances(ts *terrainState) {
	if e == nil || ts == nil || ts.doc == nil || e.s3d.built == nil {
		return
	}
	for _, bt := range e.s3d.built.TerrainList {
		if !e.terrainStateMatchesSceneTerrain(ts, bt) {
			continue
		}
		for _, bf := range bt.Foliage {
			if bf == nil {
				continue
			}
			for i := range ts.doc.Foliage {
				if ts.doc.Foliage[i].Name == bf.Name {
					bf.Doc.Instances = slices.Clone(ts.doc.Foliage[i].Instances)
					break
				}
			}
		}
		_ = bt.RebuildFoliage()
	}
}

func (e *Editor) removeScatterProps(recs []scatterPropRecord) {
	if e == nil || e.Doc == nil {
		return
	}
	ids := make(map[string]struct{}, len(recs))
	for _, r := range recs {
		ids[r.doc.ID] = struct{}{}
	}
	for li := range e.Doc.Layers {
		objs := e.Doc.Layers[li].Objects
		dst := objs[:0]
		for _, o := range objs {
			if _, drop := ids[o.ID]; drop {
				continue
			}
			dst = append(dst, o)
		}
		e.Doc.Layers[li].Objects = dst
	}
}

func (e *Editor) restoreScatterProps(recs []scatterPropRecord) {
	if e == nil || e.Doc == nil {
		return
	}
	// Restore in reverse removal order so original indices remain valid.
	for i := len(recs) - 1; i >= 0; i-- {
		r := recs[i]
		if r.layerIdx < 0 || r.layerIdx >= len(e.Doc.Layers) {
			continue
		}
		objs := e.Doc.Layers[r.layerIdx].Objects
		idx := clampInt(r.objIdx, 0, len(objs))
		cp := cloneObjectDoc(r.doc)
		objs = append(objs, sceneformat.ObjectDoc{})
		copy(objs[idx+1:], objs[idx:])
		objs[idx] = cp
		e.Doc.Layers[r.layerIdx].Objects = objs
	}
}

// --- Undo/Redo Commands ---

type scatter3DFoliageCmd struct {
	ed            *Editor
	state         *terrainState
	foliageIndex  int
	label         string
	beforeStateID uint64
	afterStateID  uint64
	before        []world3d.FoliageInstanceDoc
	after         []world3d.FoliageInstanceDoc
}

func (c *scatter3DFoliageCmd) Label() string { return c.label }

func (c *scatter3DFoliageCmd) Do() {
	if c.state == nil || c.state.doc == nil || c.foliageIndex < 0 || c.foliageIndex >= len(c.state.doc.Foliage) {
		return
	}
	c.state.doc.Foliage[c.foliageIndex].Instances = slices.Clone(c.after)
	c.state.curStateID = c.afterStateID
	if c.ed != nil {
		c.ed.syncTerrainFoliageInstances(c.state)
	}
}

func (c *scatter3DFoliageCmd) Undo() {
	if c.state == nil || c.state.doc == nil || c.foliageIndex < 0 || c.foliageIndex >= len(c.state.doc.Foliage) {
		return
	}
	c.state.doc.Foliage[c.foliageIndex].Instances = slices.Clone(c.before)
	c.state.curStateID = c.beforeStateID
	if c.ed != nil {
		c.ed.syncTerrainFoliageInstances(c.state)
	}
}

type scatter3DPropCmd struct {
	ed      *Editor
	label   string
	added   []scatterPropRecord
	removed []scatterPropRecord
	applied bool
}

func (c *scatter3DPropCmd) Label() string { return c.label }

func (c *scatter3DPropCmd) Do() {
	if c.ed == nil || c.ed.Doc == nil {
		return
	}
	if c.applied {
		c.applied = false
		return
	}
	if len(c.removed) > 0 {
		c.ed.removeScatterProps(c.removed)
	}
	for _, r := range c.added {
		if r.layerIdx < 0 || r.layerIdx >= len(c.ed.Doc.Layers) {
			continue
		}
		c.ed.Doc.Layers[r.layerIdx].Objects = append(c.ed.Doc.Layers[r.layerIdx].Objects, cloneObjectDoc(r.doc))
	}
	c.ed.Rebuild()
}

func (c *scatter3DPropCmd) Undo() {
	if c.ed == nil || c.ed.Doc == nil {
		return
	}
	if len(c.added) > 0 {
		c.ed.removeScatterProps(c.added)
	}
	if len(c.removed) > 0 {
		c.ed.restoreScatterProps(c.removed)
	}
	c.ed.Rebuild()
}

// --- Math & Deterministic PRNG Helpers ---

type scatterRNG struct {
	state uint64
}

func newScatterRNG(seed uint64, pos math3d.Vec3, dabIdx uint64) scatterRNG {
	qx := uint64(int64(math.Round(float64(pos.X) * 100)))
	qy := uint64(int64(math.Round(float64(pos.Y) * 100)))
	qz := uint64(int64(math.Round(float64(pos.Z) * 100)))
	s := seed ^ (qx * 0x9e3779b97f4a7c15) ^ (qy * 0xbf58476d1ce4e5b9) ^ (qz * 0x94d049bb133111eb) ^ (dabIdx * 0x517cc1b727220a95)
	if s == 0 {
		s = 0x9e3779b97f4a7c15
	}
	return scatterRNG{state: s}
}

func (r *scatterRNG) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *scatterRNG) float32() float32 {
	return float32(r.next()>>40) * (1.0 / (1 << 24))
}

func scatterCandidateCount(radius, density float32) int {
	area := math.Pi * float64(radius) * float64(radius)
	raw := math.Round(area * float64(density))
	if math.IsNaN(raw) || raw < 1 {
		return 1
	}
	if math.IsInf(raw, 0) || raw >= 256 {
		return 256
	}
	return int(raw)
}

func scatterSlopeAllowed(normal math3d.Vec3, minSlopeDeg, maxSlopeDeg float32) bool {
	ny := math3d.Clamp(normal.Y, -1, 1)
	slopeDeg := float32(math.Acos(float64(ny)) * 180.0 / math.Pi)
	return slopeDeg >= minSlopeDeg-1e-3 && slopeDeg <= maxSlopeDeg+1e-3
}

func scatterTangentBasis(normal math3d.Vec3) (tangent, bitangent math3d.Vec3) {
	if normal.LenSq() < 1e-12 {
		normal = math3d.Vec3Up()
	} else {
		normal = normal.Norm()
	}
	ref := math3d.Vec3Up()
	if math.Abs(float64(normal.Y)) > 0.99 {
		ref = math3d.Vec3{X: 1}
	}
	tangent = ref.Cross(normal).Norm()
	bitangent = normal.Cross(tangent).Norm()
	return tangent, bitangent
}

func shortestArcQuat3D(from, to math3d.Vec3) math3d.Quat {
	from = from.Norm()
	to = to.Norm()
	d := from.Dot(to)
	if d >= 1-1e-6 {
		return math3d.QuatIdentity()
	}
	if d <= -1+1e-6 {
		axis := math3d.Vec3{X: 1}.Cross(from)
		if axis.LenSq() < 1e-6 {
			axis = math3d.Vec3{Z: 1}.Cross(from)
		}
		return math3d.QuatFromAxisAngle(axis.Norm(), math.Pi)
	}
	c := from.Cross(to)
	q := math3d.Quat{X: c.X, Y: c.Y, Z: c.Z, W: 1 + d}
	return q.Norm()
}

func scatterAlignedEuler(normal math3d.Vec3, align, yaw float32) (rx, ry, rz float32) {
	up := math3d.Vec3Up()
	rot := math3d.QuatFromAxisAngle(up, yaw)
	if align > 0 && normal.LenSq() >= 1e-12 {
		tilt := shortestArcQuat3D(up, normal.Norm())
		if align < 1 {
			tilt = math3d.QuatIdentity().Slerp(tilt, align)
		}
		rot = tilt.Mul(rot).Norm()
	}
	bx := rot.RotateVec3(math3d.Vec3{X: 1})
	by := rot.RotateVec3(math3d.Vec3{Y: 1})
	bz := rot.RotateVec3(math3d.Vec3{Z: 1})
	m := mat3FromBasis(
		[3]float64{float64(bx.X), float64(bx.Y), float64(bx.Z)},
		[3]float64{float64(by.X), float64(by.Y), float64(by.Z)},
		[3]float64{float64(bz.X), float64(bz.Y), float64(bz.Z)},
	)
	erx, ery, erz := eulerXYZFromMat3(m)
	return float32(erx), float32(ery), float32(erz)
}

func finiteVec3(v math3d.Vec3) bool {
	return finite32(v.X) && finite32(v.Y) && finite32(v.Z)
}

// drawScatterBrush3D draws the 3D scatter brush cursor ring aligned to the hovered surface normal.
func (e *Editor) drawScatterBrush3D(d *core.Drawing, w, h float32) {
	if e == nil || e.playing || e.scatter3D.brush.Mode == ScatterBrushOff || !e.scatter3D.hoverOK {
		return
	}
	spec := e.activePalette()
	ringColor := ui.Alpha(spec.Added.Fg, 0.95)
	if e.scatter3D.brush.Mode == ScatterBrushErase {
		ringColor = ui.Alpha(spec.Removed.Fg, 0.95)
	}
	hit := e.scatter3D.hoverHit
	radius := e.scatter3D.brush.Radius
	if radius <= 0 {
		radius = 5
	}
	tangent, bitangent := scatterTangentBasis(hit.Normal)
	const ringSteps = 32
	ringPt := func(i int) [3]float32 {
		a := (2 * math.Pi * float64(i)) / ringSteps
		p := hit.Point.
			Add(tangent.Scale(float32(math.Cos(a)) * radius)).
			Add(bitangent.Scale(float32(math.Sin(a)) * radius)).
			Add(hit.Normal.Scale(0.05))
		return [3]float32{p.X, p.Y, p.Z}
	}
	d.Save().SetStrokeColor(ringColor).SetLineWidth(2.0).BeginPath()
	hasSeg := false
	prev := ringPt(0)
	for i := 1; i <= ringSteps; i++ {
		cur := ringPt(i % ringSteps)
		if x0, y0, x1, y1, vis := e.Camera3D.projectSegment(prev, cur, w, h); vis {
			d.MoveTo(x0, y0).LineTo(x1, y1)
			hasSeg = true
		}
		prev = cur
	}
	if hasSeg {
		d.Stroke()
	}
	d.Restore()
}
