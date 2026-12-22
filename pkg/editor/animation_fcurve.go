package editor

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// AnimationViewMode selects whether the animation (or cutscene) panel shows 1D dope-sheet lanes or the 2D F-Curve graph.
type AnimationViewMode int

const (
	// AnimationViewDopeSheet shows horizontal keyframe lanes per track.
	AnimationViewDopeSheet AnimationViewMode = iota
	// AnimationViewFCurve shows the interactive 2D Time vs Value F-Curve graph with draggable Bezier tangent handles.
	AnimationViewFCurve
)

// FCurveHandleMode selects how an editable Bezier key's incoming and outgoing tangent handles behave during editing.
type FCurveHandleMode string

const (
	// FCurveHandleAuto recomputes smooth Catmull-Rom-like clamped tangents from neighboring keys.
	FCurveHandleAuto FCurveHandleMode = "auto"
	// FCurveHandleAligned keeps In and Out handles collinear (opposite directions) while dragging either handle.
	FCurveHandleAligned FCurveHandleMode = "aligned"
	// FCurveHandleBroken lets In and Out handles move at independent angles and lengths.
	FCurveHandleBroken FCurveHandleMode = "broken"
	// FCurveHandleFlat constrains In and Out handles to zero slope (dv == 0).
	FCurveHandleFlat FCurveHandleMode = "flat"
	// FCurveHandleFree lets In and Out handles move freely and independently.
	FCurveHandleFree FCurveHandleMode = "free"
)

// Valid reports whether m is a supported F-Curve handle mode.
func (m FCurveHandleMode) Valid() bool {
	switch m {
	case FCurveHandleAuto, FCurveHandleAligned, FCurveHandleBroken, FCurveHandleFlat, FCurveHandleFree:
		return true
	default:
		return false
	}
}

// FCurveHandleKind identifies which tangent handle of a key is targeted.
type FCurveHandleKind int

const (
	FCurveHandleNone FCurveHandleKind = iota
	FCurveHandleIn
	FCurveHandleOut
)

// FCurveKeyRef identifies a numeric keyframe by its track and key index on the open clip.
type FCurveKeyRef struct {
	Track int
	Key   int
}

// FCurveViewport stores the visible time (X) and value (Y) domain of the 2D F-Curve graph canvas.
type FCurveViewport struct {
	TimeMin  float64
	TimeMax  float64
	ValueMin float64
	ValueMax float64
}

// Valid reports whether the viewport has finite positive spans on both axes.
func (v FCurveViewport) Valid() bool {
	return isFinite64(v.TimeMin) && isFinite64(v.TimeMax) &&
		isFinite64(v.ValueMin) && isFinite64(v.ValueMax) &&
		v.TimeMax > v.TimeMin && v.ValueMax > v.ValueMin
}

// TimeToX maps a clip time in seconds to a local canvas X coordinate inside [0, width].
func (v FCurveViewport) TimeToX(t float64, width float32) float32 {
	span := v.TimeMax - v.TimeMin
	if span <= 0 || width <= 0 {
		return 0
	}
	return float32((t - v.TimeMin) / span * float64(width))
}

// XToTime maps a local canvas X coordinate inside [0, width] back to a clip time in seconds.
func (v FCurveViewport) XToTime(x, width float32) float64 {
	if width <= 0 {
		return v.TimeMin
	}
	return v.TimeMin + float64(x)/float64(width)*(v.TimeMax-v.TimeMin)
}

// ValueToY maps a numeric key value to a local canvas Y coordinate inside [0, height] (higher values sit higher up).
func (v FCurveViewport) ValueToY(val float64, height float32) float32 {
	span := v.ValueMax - v.ValueMin
	if span <= 0 || height <= 0 {
		return 0
	}
	return float32((1 - (val-v.ValueMin)/span) * float64(height))
}

// YToValue maps a local canvas Y coordinate inside [0, height] back to a numeric value.
func (v FCurveViewport) YToValue(y, height float32) float64 {
	if height <= 0 {
		return v.ValueMin
	}
	return v.ValueMin + (1-float64(y)/float64(height))*(v.ValueMax-v.ValueMin)
}

type fcurveTrackKey struct {
	target   string
	property string
	key      int
}

type fcurveDragKind int

const (
	fcurveDragNone fcurveDragKind = iota
	fcurveDragHandle
	fcurveDragKeys
)

type fcurveDragState struct {
	kind          fcurveDragKind
	beforeClip    *resource.Animation
	beforeModes   map[fcurveTrackKey]FCurveHandleMode
	beforeSel     []FCurveKeyRef
	beforeSelKey  clipKeyRef
	track         int
	key           int
	handle        FCurveHandleKind
	startHandle   [2]float32
	dragKeys      []FCurveKeyRef
	changed       bool
	cutsceneBound bool
}

type fcurveEditorState struct {
	viewMode     AnimationViewMode
	viewport     FCurveViewport
	viewportInit bool
	hiddenTracks map[string]bool
	modes        map[fcurveTrackKey]FCurveHandleMode
	selKeys      []FCurveKeyRef
	drag         fcurveDragState
}

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func cleanCutsceneAnimPath(p string) string {
	cleaned := path.Clean(strings.TrimPrefix(strings.ReplaceAll(p, `\`, "/"), "/"))
	if cleaned == "." {
		return ""
	}
	return cleaned
}

func fcurveTrackID(tr resource.Track) string {
	return tr.Target + "\x00" + tr.Property
}

func fcurveKeyID(tr resource.Track, key int) fcurveTrackKey {
	return fcurveTrackKey{target: tr.Target, property: tr.Property, key: key}
}

func cloneFCurveModes(m map[fcurveTrackKey]FCurveHandleMode) map[fcurveTrackKey]FCurveHandleMode {
	if len(m) == 0 {
		return nil
	}
	return maps.Clone(m)
}

func cloneStringBoolMap(m map[string]bool) map[string]bool {
	if len(m) == 0 {
		return nil
	}
	return maps.Clone(m)
}

func shiftFCurveModesOnInsert(modes map[fcurveTrackKey]FCurveHandleMode, tr resource.Track, insertIdx, oldLen int) map[fcurveTrackKey]FCurveHandleMode {
	if len(modes) == 0 {
		return modes
	}
	for i := oldLen - 1; i >= insertIdx; i-- {
		oldKey := fcurveKeyID(tr, i)
		newKey := fcurveKeyID(tr, i+1)
		if m, ok := modes[oldKey]; ok {
			modes[newKey] = m
			delete(modes, oldKey)
		} else {
			delete(modes, newKey)
		}
	}
	delete(modes, fcurveKeyID(tr, insertIdx))
	return modes
}

func shiftFCurveModesOnDelete(modes map[fcurveTrackKey]FCurveHandleMode, tr resource.Track, delIdx, oldLen int) map[fcurveTrackKey]FCurveHandleMode {
	if len(modes) == 0 {
		return modes
	}
	delete(modes, fcurveKeyID(tr, delIdx))
	for i := delIdx + 1; i < oldLen; i++ {
		oldKey := fcurveKeyID(tr, i)
		newKey := fcurveKeyID(tr, i-1)
		if m, ok := modes[oldKey]; ok {
			modes[newKey] = m
			delete(modes, oldKey)
		} else {
			delete(modes, newKey)
		}
	}
	delete(modes, fcurveKeyID(tr, oldLen-1))
	return modes
}

func remapFCurveModesOnMove(modes map[fcurveTrackKey]FCurveHandleMode, tr resource.Track, oldIdx, newIdx, n int) map[fcurveTrackKey]FCurveHandleMode {
	if len(modes) == 0 || oldIdx == newIdx || oldIdx < 0 || newIdx < 0 || oldIdx >= n || newIdx >= n {
		return modes
	}
	movedMode, hasMoved := modes[fcurveKeyID(tr, oldIdx)]
	delete(modes, fcurveKeyID(tr, oldIdx))
	if oldIdx < newIdx {
		for i := oldIdx + 1; i <= newIdx; i++ {
			oldKey := fcurveKeyID(tr, i)
			dstKey := fcurveKeyID(tr, i-1)
			if m, ok := modes[oldKey]; ok {
				modes[dstKey] = m
				delete(modes, oldKey)
			} else {
				delete(modes, dstKey)
			}
		}
	} else {
		for i := oldIdx - 1; i >= newIdx; i-- {
			oldKey := fcurveKeyID(tr, i)
			dstKey := fcurveKeyID(tr, i+1)
			if m, ok := modes[oldKey]; ok {
				modes[dstKey] = m
				delete(modes, oldKey)
			} else {
				delete(modes, dstKey)
			}
		}
	}
	if hasMoved {
		modes[fcurveKeyID(tr, newIdx)] = movedMode
	} else {
		delete(modes, fcurveKeyID(tr, newIdx))
	}
	return modes
}

func deleteFCurveModesForTrack(modes map[fcurveTrackKey]FCurveHandleMode, tr resource.Track) {
	for k := range modes {
		if k.target == tr.Target && k.property == tr.Property {
			delete(modes, k)
		}
	}
}

func keyFloat64Exact(v float32) float64 {
	f, err := strconv.ParseFloat(strconv.FormatFloat(float64(v), 'g', -1, 32), 64)
	if err != nil {
		return float64(v)
	}
	return f
}

// clampInDt clamps an incoming handle's dt into [-segDt, 0] (or <= 0 when hasPrev is false) in float32 precision so resource.Animation.Validate accepts it.
func clampInDt(dt float32, hasPrev bool, prevTime, keyTime float32) float32 {
	if !isFinite32(dt) || dt > 0 {
		dt = 0
	}
	if !hasPrev {
		if dt == 0 {
			return 0
		}
		return dt
	}
	seg := keyFloat64Exact(keyTime) - keyFloat64Exact(prevTime)
	if seg <= 0 {
		return 0
	}
	if keyFloat64Exact(dt) < -seg {
		dt = float32(-seg)
		for keyFloat64Exact(dt) < -seg && dt < 0 {
			dt = math.Nextafter32(dt, 0)
		}
	}
	if dt == 0 {
		return 0
	}
	return dt
}

// clampOutDt clamps an outgoing handle's dt into [0, segDt] (or >= 0 when hasNext is false) in float32 precision so resource.Animation.Validate accepts it.
func clampOutDt(dt float32, hasNext bool, keyTime, nextTime float32) float32 {
	if !isFinite32(dt) || dt < 0 {
		dt = 0
	}
	if !hasNext {
		if dt == 0 {
			return 0
		}
		return dt
	}
	seg := keyFloat64Exact(nextTime) - keyFloat64Exact(keyTime)
	if seg <= 0 {
		return 0
	}
	if keyFloat64Exact(dt) > seg {
		dt = float32(seg)
		for keyFloat64Exact(dt) > seg && dt > 0 {
			dt = math.Nextafter32(dt, 0)
		}
	}
	if dt == 0 {
		return 0
	}
	return dt
}

// computeAutoTangents returns smooth Catmull-Rom-like clamped cubic Bezier handles [dt, dv] for keys[idx].
// Endpoints and local extrema get flat tangents (dv = 0) with 1/3 segment duration, producing classic smooth S-curves without overshoot.
func computeAutoTangents(keys []resource.Key, idx int, clipLength float32) (in, out *[2]float32) {
	n := len(keys)
	if idx < 0 || idx >= n {
		return nil, nil
	}
	k := keys[idx]
	if n == 1 {
		d := float32(min(max(float64(clipLength)/6, 0.05), 0.25))
		inV := [2]float32{-d, 0}
		outV := [2]float32{d, 0}
		return &inV, &outV
	}
	hasPrev := idx > 0
	hasNext := idx+1 < n
	var dtPrev, dtNext float64
	if hasPrev {
		dtPrev = keyFloat64Exact(k.Time) - keyFloat64Exact(keys[idx-1].Time)
	}
	if hasNext {
		dtNext = keyFloat64Exact(keys[idx+1].Time) - keyFloat64Exact(k.Time)
	}
	slope := 0.0
	if hasPrev && hasNext {
		dvPrev := keyFloat64Exact(k.Value) - keyFloat64Exact(keys[idx-1].Value)
		dvNext := keyFloat64Exact(keys[idx+1].Value) - keyFloat64Exact(k.Value)
		span := keyFloat64Exact(keys[idx+1].Time) - keyFloat64Exact(keys[idx-1].Time)
		// Only give a non-zero slope when the curve is locally monotonic across the key, preventing overshoot on peaks and valleys.
		if span > 0 && dvPrev*dvNext > 0 {
			slope = (keyFloat64Exact(keys[idx+1].Value) - keyFloat64Exact(keys[idx-1].Value)) / span
		}
	}

	var inDt, outDt float32
	if hasPrev {
		inDt = clampInDt(float32(-dtPrev/3), true, keys[idx-1].Time, k.Time)
	} else {
		inDt = float32(-dtNext / 3)
	}
	if hasNext {
		outDt = clampOutDt(float32(dtNext/3), true, k.Time, keys[idx+1].Time)
	} else {
		outDt = float32(dtPrev / 3)
	}
	inDv := float32(slope * float64(inDt))
	outDv := float32(slope * float64(outDt))
	if inDv == 0 {
		inDv = 0
	}
	if outDv == 0 {
		outDv = 0
	}
	inV := [2]float32{inDt, inDv}
	outV := [2]float32{outDt, outDv}
	return &inV, &outV
}

func isBezierKey(keys []resource.Key, idx int) bool {
	if idx < 0 || idx >= len(keys) {
		return false
	}
	if keys[idx].Interp == resource.InterpBezier {
		return true
	}
	if idx > 0 && keys[idx-1].Interp == resource.InterpBezier {
		return true
	}
	return false
}

// inferHandleMode infers a sensible FCurveHandleMode for a key when no explicit mode was recorded yet.
func inferHandleMode(k resource.Key) FCurveHandleMode {
	if k.In == nil && k.Out == nil {
		return FCurveHandleAuto
	}
	if (k.In == nil || k.In[1] == 0) && (k.Out == nil || k.Out[1] == 0) {
		return FCurveHandleFlat
	}
	if k.In != nil && k.Out != nil {
		ix, iy := float64(k.In[0]), float64(k.In[1])
		ox, oy := float64(k.Out[0]), float64(k.Out[1])
		li := math.Hypot(ix, iy)
		lo := math.Hypot(ox, oy)
		if li > 1e-6 && lo > 1e-6 {
			// Opposite unit vectors have dot product ~ -1.
			dot := (ix/li)*(ox/lo) + (iy/li)*(oy/lo)
			if dot <= -0.999 {
				return FCurveHandleAligned
			}
		}
	}
	return FCurveHandleBroken
}

func keyHasActiveInHandle(keys []resource.Key, idx int) bool {
	if idx < 0 || idx >= len(keys) {
		return false
	}
	return keys[idx].Interp == resource.InterpBezier || (idx > 0 && keys[idx-1].Interp == resource.InterpBezier)
}

func keyHasActiveOutHandle(keys []resource.Key, idx int) bool {
	if idx < 0 || idx >= len(keys) {
		return false
	}
	return keys[idx].Interp == resource.InterpBezier
}

// clampTrackBezierHandles ensures every non-nil Bezier handle on tr stays within its updated neighbor segment bounds.
func clampTrackBezierHandles(tr *resource.Track) {
	if tr == nil || tr.IsFrameTrack() || tr.IsColorTrack() {
		return
	}
	n := len(tr.Keys)
	for i := range n {
		k := &tr.Keys[i]
		if k.In != nil {
			dt := clampInDt(k.In[0], i > 0, prevKeyTime(tr.Keys, i), k.Time)
			if dt != k.In[0] {
				if k.In[0] != 0 && dt != 0 {
					// Scale dv proportionally to preserve tangent angle.
					ratio := float64(dt) / float64(k.In[0])
					k.In[1] = normZero32(float32(float64(k.In[1]) * ratio))
				}
				k.In[0] = normZero32(dt)
			}
		}
		if k.Out != nil {
			dt := clampOutDt(k.Out[0], i+1 < n, k.Time, nextKeyTime(tr.Keys, i))
			if dt != k.Out[0] {
				if k.Out[0] != 0 && dt != 0 {
					ratio := float64(dt) / float64(k.Out[0])
					k.Out[1] = normZero32(float32(float64(k.Out[1]) * ratio))
				}
				k.Out[0] = normZero32(dt)
			}
		}
	}
}

func prevKeyTime(keys []resource.Key, idx int) float32 {
	if idx > 0 && idx < len(keys) {
		return keys[idx-1].Time
	}
	return 0
}

func nextKeyTime(keys []resource.Key, idx int) float32 {
	if idx >= 0 && idx+1 < len(keys) {
		return keys[idx+1].Time
	}
	return 0
}

// recomputeAutoTangentsForTrack recomputes active In/Out handles on Bezier keys whose active handle mode is FCurveHandleAuto.
func recomputeAutoTangentsForTrack(tr *resource.Track, clipLength float32, modes map[fcurveTrackKey]FCurveHandleMode) {
	if tr == nil || tr.IsFrameTrack() || tr.IsColorTrack() {
		return
	}
	for i := range tr.Keys {
		k := &tr.Keys[i]
		if !isBezierKey(tr.Keys, i) {
			continue
		}
		mode, ok := modes[fcurveKeyID(*tr, i)]
		if !ok || mode != FCurveHandleAuto {
			continue
		}
		in, out := computeAutoTangents(tr.Keys, i, clipLength)
		k.In = in
		if keyHasActiveOutHandle(tr.Keys, i) {
			k.Out = out
		} else {
			k.Out = nil
		}
	}
}

// applyHandleDragToKey updates handle (In or Out) of tr.Keys[idx] to (dt, dv) while enforcing mode constraints and monotonic X clamping.
func applyHandleDragToKey(tr *resource.Track, idx int, clipLength float32, handle FCurveHandleKind, dt, dv float32, mode FCurveHandleMode) error {
	if !isFinite32(dt) || !isFinite32(dv) {
		return errors.New("editor: Bezier handle offset must be finite")
	}
	if tr == nil || idx < 0 || idx >= len(tr.Keys) {
		return fmt.Errorf("editor: key %d out of range", idx)
	}
	n := len(tr.Keys)
	k := &tr.Keys[idx]
	hasPrev := idx > 0
	hasNext := idx+1 < n

	if mode == FCurveHandleFlat {
		dv = 0
	}

	switch handle {
	case FCurveHandleIn:
		clampedDt := clampInDt(dt, hasPrev, prevKeyTime(tr.Keys, idx), k.Time)
		inV := [2]float32{normZero32(clampedDt), normZero32(dv)}
		k.In = &inV
		switch mode {
		case FCurveHandleFlat:
			if k.Out != nil {
				outV := [2]float32{clampOutDt(k.Out[0], hasNext, k.Time, nextKeyTime(tr.Keys, idx)), 0}
				k.Out = &outV
			}
		case FCurveHandleAligned, FCurveHandleAuto:
			inLen := math.Hypot(float64(inV[0]), float64(inV[1]))
			if inLen > 1e-6 {
				ux := -float64(inV[0]) / inLen
				uy := -float64(inV[1]) / inLen
				outLen := inLen
				if k.Out != nil {
					if l := math.Hypot(float64(k.Out[0]), float64(k.Out[1])); l > 1e-6 {
						outLen = l
					}
				} else if hasNext {
					outLen = (keyFloat64Exact(tr.Keys[idx+1].Time) - keyFloat64Exact(k.Time)) / 3
				}
				ox := ux * outLen
				oy := uy * outLen
				if hasNext {
					seg := keyFloat64Exact(tr.Keys[idx+1].Time) - keyFloat64Exact(k.Time)
					if ox > seg && ox > 0 {
						scale := seg / ox
						ox *= scale
						oy *= scale
					}
				}
				clampedOx := clampOutDt(float32(ox), hasNext, k.Time, nextKeyTime(tr.Keys, idx))
				if ox > 0 && float64(clampedOx) != ox {
					oy = oy * (float64(clampedOx) / ox)
				}
				outV := [2]float32{normZero32(clampedOx), normZero32(float32(oy))}
				if keyHasActiveOutHandle(tr.Keys, idx) {
					k.Out = &outV
				}
			}
		case FCurveHandleBroken, FCurveHandleFree:
			// Leave Out handle untouched.
		}
	case FCurveHandleOut:
		clampedDt := clampOutDt(dt, hasNext, k.Time, nextKeyTime(tr.Keys, idx))
		outV := [2]float32{normZero32(clampedDt), normZero32(dv)}
		k.Out = &outV
		switch mode {
		case FCurveHandleFlat:
			if k.In != nil {
				inV := [2]float32{clampInDt(k.In[0], hasPrev, prevKeyTime(tr.Keys, idx), k.Time), 0}
				k.In = &inV
			}
		case FCurveHandleAligned, FCurveHandleAuto:
			outLen := math.Hypot(float64(outV[0]), float64(outV[1]))
			if outLen > 1e-6 {
				ux := -float64(outV[0]) / outLen
				uy := -float64(outV[1]) / outLen
				inLen := outLen
				if k.In != nil {
					if l := math.Hypot(float64(k.In[0]), float64(k.In[1])); l > 1e-6 {
						inLen = l
					}
				} else if hasPrev {
					inLen = (keyFloat64Exact(k.Time) - keyFloat64Exact(tr.Keys[idx-1].Time)) / 3
				}
				ix := ux * inLen
				iy := uy * inLen
				if hasPrev {
					seg := keyFloat64Exact(k.Time) - keyFloat64Exact(tr.Keys[idx-1].Time)
					if ix < -seg && ix < 0 {
						scale := -seg / ix
						ix *= scale
						iy *= scale
					}
				}
				clampedIx := clampInDt(float32(ix), hasPrev, prevKeyTime(tr.Keys, idx), k.Time)
				if ix < 0 && float64(clampedIx) != ix {
					iy = iy * (float64(clampedIx) / ix)
				}
				inV := [2]float32{normZero32(clampedIx), normZero32(float32(iy))}
				k.In = &inV
			}
		case FCurveHandleBroken, FCurveHandleFree:
			// Leave In handle untouched.
		}
	default:
		return errors.New("editor: invalid Bezier handle kind")
	}
	_ = clipLength
	return nil
}

// AnimationViewMode returns whether the animation panel is showing Dope Sheet lanes or the F-Curve Graph.
func (e *Editor) AnimationViewMode() AnimationViewMode {
	if e == nil {
		return AnimationViewDopeSheet
	}
	return e.fcurve.viewMode
}

// SetAnimationViewMode switches the animation panel between Dope Sheet and F-Curve Graph views.
func (e *Editor) SetAnimationViewMode(mode AnimationViewMode) {
	if e == nil || e.fcurve.viewMode == mode {
		return
	}
	e.CancelFCurveDrag()
	e.fcurve.viewMode = mode
	if mode == AnimationViewFCurve && !e.fcurve.viewportInit {
		e.fitFCurveKeys(false)
	}
	e.notify()
}

// FCurveViewport returns the current Time/Value viewport of the F-Curve graph canvas.
func (e *Editor) FCurveViewport() FCurveViewport {
	if e == nil {
		return FCurveViewport{TimeMin: 0, TimeMax: 1, ValueMin: -1, ValueMax: 1}
	}
	if !e.fcurve.viewportInit || !e.fcurve.viewport.Valid() {
		return e.defaultFCurveViewport()
	}
	return e.fcurve.viewport
}

func (e *Editor) defaultFCurveViewport() FCurveViewport {
	length := e.clipLengthSeconds()
	if length <= 0 {
		length = 1
	}
	padT := max(length*0.05, 0.05)
	vp := FCurveViewport{
		TimeMin:  -padT,
		TimeMax:  length + padT,
		ValueMin: -1,
		ValueMax: 1,
	}
	if e.clip == nil {
		return vp
	}
	found := false
	minV, maxV := math.Inf(1), math.Inf(-1)
	for ti := range e.clip.Tracks {
		tr := &e.clip.Tracks[ti]
		if tr.IsFrameTrack() || tr.IsColorTrack() || len(tr.Keys) == 0 || !e.FCurveTrackVisible(ti) {
			continue
		}
		for _, k := range tr.Keys {
			v := animclip.KeyValue(k.Value)
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
			if k.In != nil {
				hv := v + animclip.KeyValue(k.In[1])
				minV = min(minV, hv)
				maxV = max(maxV, hv)
			}
			if k.Out != nil {
				hv := v + animclip.KeyValue(k.Out[1])
				minV = min(minV, hv)
				maxV = max(maxV, hv)
			}
			found = true
		}
	}
	if found {
		span := maxV - minV
		if span < 1e-4 {
			span = max(math.Abs(minV)*0.2, 1)
		}
		padV := span * 0.18
		vp.ValueMin = minV - padV
		vp.ValueMax = maxV + padV
	}
	return vp
}

// SetFCurveViewport sets the F-Curve graph's visible Time and Value ranges. Invalid or non-finite ranges are ignored.
func (e *Editor) SetFCurveViewport(vp FCurveViewport) {
	if e == nil || !vp.Valid() {
		return
	}
	e.fcurve.viewport = vp
	e.fcurve.viewportInit = true
	e.notify()
}

// ZoomFCurve scales the F-Curve viewport's Time and Value spans by factorX and factorY around (anchorTime, anchorValue).
// Factors < 1 zoom in; factors > 1 zoom out.
func (e *Editor) ZoomFCurve(factorX, factorY, anchorTime, anchorValue float64) {
	if e == nil {
		return
	}
	vp := e.FCurveViewport()
	if !isFinite64(factorX) || factorX <= 0 {
		factorX = 1
	}
	if !isFinite64(factorY) || factorY <= 0 {
		factorY = 1
	}
	if !isFinite64(anchorTime) {
		anchorTime = 0.5 * (vp.TimeMin + vp.TimeMax)
	}
	if !isFinite64(anchorValue) {
		anchorValue = 0.5 * (vp.ValueMin + vp.ValueMax)
	}
	const (
		minSpanT = 1e-3
		maxSpanT = 1e5
		minSpanV = 1e-4
		maxSpanV = 1e7
	)
	newSpanT := min(max((vp.TimeMax-vp.TimeMin)*factorX, minSpanT), maxSpanT)
	newSpanV := min(max((vp.ValueMax-vp.ValueMin)*factorY, minSpanV), maxSpanV)
	fracT := (anchorTime - vp.TimeMin) / (vp.TimeMax - vp.TimeMin)
	fracV := (anchorValue - vp.ValueMin) / (vp.ValueMax - vp.ValueMin)
	vp.TimeMin = anchorTime - fracT*newSpanT
	vp.TimeMax = vp.TimeMin + newSpanT
	vp.ValueMin = anchorValue - fracV*newSpanV
	vp.ValueMax = vp.ValueMin + newSpanV
	if !vp.Valid() {
		return
	}
	e.fcurve.viewport = vp
	e.fcurve.viewportInit = true
	e.notify()
}

// PanFCurve shifts the F-Curve viewport by (dt, dv) in time and value units.
func (e *Editor) PanFCurve(dt, dv float64) {
	if e == nil || !isFinite64(dt) || !isFinite64(dv) {
		return
	}
	vp := e.FCurveViewport()
	vp.TimeMin += dt
	vp.TimeMax += dt
	vp.ValueMin += dv
	vp.ValueMax += dv
	if !vp.Valid() {
		return
	}
	e.fcurve.viewport = vp
	e.fcurve.viewportInit = true
	e.notify()
}

// FitFCurveAll frames all visible numeric tracks and their Bezier handles in the F-Curve viewport.
func (e *Editor) FitFCurveAll() {
	if e == nil {
		return
	}
	e.fitFCurveKeys(false)
	e.notify()
}

// FitFCurveSelected frames the currently selected numeric keyframes (or all visible tracks when none are selected).
func (e *Editor) FitFCurveSelected() {
	if e == nil {
		return
	}
	e.fitFCurveKeys(true)
	e.notify()
}

func (e *Editor) fitFCurveKeys(selectedOnly bool) {
	if e == nil || e.clip == nil {
		e.fcurve.viewport = FCurveViewport{TimeMin: -0.05, TimeMax: 1.05, ValueMin: -1, ValueMax: 1}
		e.fcurve.viewportInit = true
		return
	}
	sel := e.SelectedFCurveKeys()
	if !selectedOnly || len(sel) == 0 {
		e.fcurve.viewport = e.defaultFCurveViewport()
		e.fcurve.viewportInit = true
		return
	}
	minT, maxT := math.Inf(1), math.Inf(-1)
	minV, maxV := math.Inf(1), math.Inf(-1)
	found := false
	for _, ref := range sel {
		if ref.Track < 0 || ref.Track >= len(e.clip.Tracks) {
			continue
		}
		tr := &e.clip.Tracks[ref.Track]
		if tr.IsFrameTrack() || tr.IsColorTrack() || ref.Key < 0 || ref.Key >= len(tr.Keys) {
			continue
		}
		k := tr.Keys[ref.Key]
		t := animclip.KeyValue(k.Time)
		v := animclip.KeyValue(k.Value)
		minT, maxT = min(minT, t), max(maxT, t)
		minV, maxV = min(minV, v), max(maxV, v)
		if k.In != nil {
			minT = min(minT, t+animclip.KeyValue(k.In[0]))
			minV = min(minV, v+animclip.KeyValue(k.In[1]))
			maxV = max(maxV, v+animclip.KeyValue(k.In[1]))
		}
		if k.Out != nil {
			maxT = max(maxT, t+animclip.KeyValue(k.Out[0]))
			minV = min(minV, v+animclip.KeyValue(k.Out[1]))
			maxV = max(maxV, v+animclip.KeyValue(k.Out[1]))
		}
		found = true
	}
	if !found {
		e.fcurve.viewport = e.defaultFCurveViewport()
		e.fcurve.viewportInit = true
		return
	}
	spanT := maxT - minT
	if spanT < 0.05 {
		spanT = max(e.clipLengthSeconds()*0.25, 0.25)
		center := 0.5 * (minT + maxT)
		minT, maxT = center-spanT*0.5, center+spanT*0.5
	}
	spanV := maxV - minV
	if spanV < 1e-4 {
		spanV = max(math.Abs(minV)*0.2, 1)
		center := 0.5 * (minV + maxV)
		minV, maxV = center-spanV*0.5, center+spanV*0.5
	}
	padT := spanT * 0.15
	padV := spanV * 0.2
	e.fcurve.viewport = FCurveViewport{
		TimeMin:  minT - padT,
		TimeMax:  maxT + padT,
		ValueMin: minV - padV,
		ValueMax: maxV + padV,
	}
	e.fcurve.viewportInit = true
}

// FCurveTrackVisible reports whether numeric track track is visible in the F-Curve graph.
func (e *Editor) FCurveTrackVisible(track int) bool {
	if e == nil || e.clip == nil || track < 0 || track >= len(e.clip.Tracks) {
		return false
	}
	tr := e.clip.Tracks[track]
	if tr.IsFrameTrack() || tr.IsColorTrack() {
		return false
	}
	if e.fcurve.hiddenTracks == nil {
		return true
	}
	return !e.fcurve.hiddenTracks[fcurveTrackID(tr)]
}

// SetFCurveTrackVisible shows or hides track in the F-Curve graph overlay.
func (e *Editor) SetFCurveTrackVisible(track int, visible bool) {
	if e == nil || e.clip == nil || track < 0 || track >= len(e.clip.Tracks) {
		return
	}
	tr := e.clip.Tracks[track]
	if tr.IsFrameTrack() || tr.IsColorTrack() {
		return
	}
	id := fcurveTrackID(tr)
	if visible {
		if e.fcurve.hiddenTracks != nil {
			delete(e.fcurve.hiddenTracks, id)
		}
	} else {
		if e.fcurve.hiddenTracks == nil {
			e.fcurve.hiddenTracks = make(map[string]bool)
		}
		e.fcurve.hiddenTracks[id] = true
	}
	e.notify()
}

// SelectedFCurveKeys returns the currently selected numeric keyframes in canonical (Track, Key) order.
func (e *Editor) SelectedFCurveKeys() []FCurveKeyRef {
	if e == nil || e.clip == nil {
		return nil
	}
	if len(e.fcurve.selKeys) > 0 {
		out := make([]FCurveKeyRef, 0, len(e.fcurve.selKeys))
		for _, ref := range e.fcurve.selKeys {
			if e.validNumericKey(ref.Track, ref.Key) {
				out = append(out, ref)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if ti, ki, ok := e.SelectedClipKey(); ok && e.validNumericKey(ti, ki) {
		return []FCurveKeyRef{{Track: ti, Key: ki}}
	}
	return nil
}

func (e *Editor) validNumericKey(track, key int) bool {
	if e == nil || e.clip == nil || track < 0 || track >= len(e.clip.Tracks) {
		return false
	}
	tr := e.clip.Tracks[track]
	return !tr.IsFrameTrack() && !tr.IsColorTrack() && key >= 0 && key < len(tr.Keys)
}

func normalizeFCurveKeyRefs(clip *resource.Animation, keys []FCurveKeyRef) []FCurveKeyRef {
	if clip == nil || len(keys) == 0 {
		return nil
	}
	out := make([]FCurveKeyRef, 0, len(keys))
	seen := make(map[FCurveKeyRef]bool, len(keys))
	for _, ref := range keys {
		if ref.Track < 0 || ref.Track >= len(clip.Tracks) {
			continue
		}
		tr := clip.Tracks[ref.Track]
		if tr.IsFrameTrack() || tr.IsColorTrack() || ref.Key < 0 || ref.Key >= len(tr.Keys) {
			continue
		}
		if seen[ref] {
			continue
		}
		seen[ref] = true
		out = append(out, ref)
	}
	slices.SortFunc(out, func(a, b FCurveKeyRef) int {
		if a.Track != b.Track {
			return a.Track - b.Track
		}
		return a.Key - b.Key
	})
	return out
}

// SetSelectedFCurveKeys replaces the F-Curve multi-key selection and keeps SelectedClipKey aligned with the primary key.
func (e *Editor) SetSelectedFCurveKeys(keys []FCurveKeyRef) {
	if e == nil {
		return
	}
	norm := normalizeFCurveKeyRefs(e.clip, keys)
	e.fcurve.selKeys = norm
	if len(norm) > 0 {
		e.selKey = clipKeyRef{track: norm[0].Track, key: norm[0].Key}
	} else {
		e.selKey = clipKeyRef{-1, -1}
	}
	e.notify()
}

// ToggleSelectFCurveKey toggles (track, key) inside the F-Curve multi-key selection.
func (e *Editor) ToggleSelectFCurveKey(track, key int) {
	if e == nil || !e.validNumericKey(track, key) {
		return
	}
	cur := e.SelectedFCurveKeys()
	ref := FCurveKeyRef{Track: track, Key: key}
	if idx := slices.Index(cur, ref); idx >= 0 {
		cur = slices.Delete(cur, idx, idx+1)
	} else {
		cur = append(cur, ref)
	}
	e.SetSelectedFCurveKeys(cur)
}

// ClearSelectedFCurveKeys clears the F-Curve and clip key selection.
func (e *Editor) ClearSelectedFCurveKeys() {
	if e == nil {
		return
	}
	e.fcurve.selKeys = nil
	e.selKey = clipKeyRef{-1, -1}
	e.notify()
}

// BoxSelectFCurveKeys selects all keys on visible numeric tracks whose (Time, Value) lies inside the rectangle [tMin, tMax] × [vMin, vMax].
// When additive is true, the matched keys are added to the existing selection.
func (e *Editor) BoxSelectFCurveKeys(tMin, tMax, vMin, vMax float64, additive bool) []FCurveKeyRef {
	if e == nil || e.clip == nil {
		return nil
	}
	if tMin > tMax {
		tMin, tMax = tMax, tMin
	}
	if vMin > vMax {
		vMin, vMax = vMax, vMin
	}
	var matched []FCurveKeyRef
	if additive {
		matched = append(matched, e.SelectedFCurveKeys()...)
	}
	for ti := range e.clip.Tracks {
		if !e.FCurveTrackVisible(ti) {
			continue
		}
		tr := &e.clip.Tracks[ti]
		for ki, k := range tr.Keys {
			t := animclip.KeyValue(k.Time)
			v := animclip.KeyValue(k.Value)
			if t >= tMin && t <= tMax && v >= vMin && v <= vMax {
				matched = append(matched, FCurveKeyRef{Track: ti, Key: ki})
			}
		}
	}
	e.SetSelectedFCurveKeys(matched)
	return e.SelectedFCurveKeys()
}

// KeyHandleMode returns the active Bezier handle mode of numeric key (track, key).
func (e *Editor) KeyHandleMode(track, key int) FCurveHandleMode {
	if !e.validNumericKey(track, key) {
		return FCurveHandleAuto
	}
	tr := e.clip.Tracks[track]
	if m, ok := e.fcurve.modes[fcurveKeyID(tr, key)]; ok && m.Valid() {
		return m
	}
	return inferHandleMode(tr.Keys[key])
}

func (e *Editor) setModeInMap(modes map[fcurveTrackKey]FCurveHandleMode, tr resource.Track, key int, mode FCurveHandleMode) map[fcurveTrackKey]FCurveHandleMode {
	if modes == nil {
		modes = make(map[fcurveTrackKey]FCurveHandleMode)
	}
	modes[fcurveKeyID(tr, key)] = mode
	return modes
}

func (e *Editor) applyKeyInterpToTrack(tr *resource.Track, key int, clipLen float32, interp resource.Interp, modes map[fcurveTrackKey]FCurveHandleMode) map[fcurveTrackKey]FCurveHandleMode {
	tr.Keys[key].Interp = interp
	if interp == resource.InterpBezier {
		in, out := computeAutoTangents(tr.Keys, key, clipLen)
		if tr.Keys[key].In == nil {
			tr.Keys[key].In = in
		}
		if tr.Keys[key].Out == nil {
			tr.Keys[key].Out = out
		}
		if _, has := modes[fcurveKeyID(*tr, key)]; !has {
			modes = e.setModeInMap(modes, *tr, key, FCurveHandleAuto)
		}
		if key+1 < len(tr.Keys) && tr.Keys[key+1].In == nil {
			nextIn, _ := computeAutoTangents(tr.Keys, key+1, clipLen)
			tr.Keys[key+1].In = nextIn
			if _, has := modes[fcurveKeyID(*tr, key+1)]; !has {
				modes = e.setModeInMap(modes, *tr, key+1, FCurveHandleAuto)
			}
		}
		return modes
	}
	// Switching away from Bezier removes any inactive handles so non-Bezier keys never persist dead in/out fields.
	tr.Keys[key].Out = nil
	if key == 0 || tr.Keys[key-1].Interp != resource.InterpBezier {
		tr.Keys[key].In = nil
		delete(modes, fcurveKeyID(*tr, key))
	}
	if key+1 < len(tr.Keys) && tr.Keys[key+1].Interp != resource.InterpBezier {
		tr.Keys[key+1].In = nil
		if tr.Keys[key+1].Out == nil {
			delete(modes, fcurveKeyID(*tr, key+1))
		}
	}
	return modes
}

func (e *Editor) applyHandleModeToTrackKey(tr *resource.Track, key int, clipLen float32, mode FCurveHandleMode, modes map[fcurveTrackKey]FCurveHandleMode) map[fcurveTrackKey]FCurveHandleMode {
	if !isBezierKey(tr.Keys, key) {
		return modes
	}
	k := &tr.Keys[key]
	hasOut := keyHasActiveOutHandle(tr.Keys, key)
	modes = e.setModeInMap(modes, *tr, key, mode)

	switch mode {
	case FCurveHandleAuto:
		in, out := computeAutoTangents(tr.Keys, key, clipLen)
		k.In = in
		if hasOut {
			k.Out = out
		} else {
			k.Out = nil
		}
	case FCurveHandleFlat:
		autoIn, autoOut := computeAutoTangents(tr.Keys, key, clipLen)
		if k.In == nil {
			v := [2]float32{autoIn[0], 0}
			k.In = &v
		} else {
			v := [2]float32{clampInDt(k.In[0], key > 0, prevKeyTime(tr.Keys, key), k.Time), 0}
			k.In = &v
		}
		if hasOut {
			if k.Out == nil {
				v := [2]float32{autoOut[0], 0}
				k.Out = &v
			} else {
				v := [2]float32{clampOutDt(k.Out[0], key+1 < len(tr.Keys), k.Time, nextKeyTime(tr.Keys, key)), 0}
				k.Out = &v
			}
		} else {
			k.Out = nil
		}
	case FCurveHandleAligned:
		outNonZero := hasOut && k.Out != nil && (k.Out[0] != 0 || k.Out[1] != 0)
		inNonZero := k.In != nil && (k.In[0] != 0 || k.In[1] != 0)
		if outNonZero {
			_ = applyHandleDragToKey(tr, key, clipLen, FCurveHandleOut, k.Out[0], k.Out[1], FCurveHandleAligned)
		} else if inNonZero {
			_ = applyHandleDragToKey(tr, key, clipLen, FCurveHandleIn, k.In[0], k.In[1], FCurveHandleAligned)
		} else {
			in, out := computeAutoTangents(tr.Keys, key, clipLen)
			k.In = in
			if hasOut {
				k.Out = out
			} else {
				k.Out = nil
			}
		}
		if !hasOut {
			k.Out = nil
		}
	case FCurveHandleBroken, FCurveHandleFree:
		if k.In == nil && (!hasOut || k.Out == nil) {
			in, out := computeAutoTangents(tr.Keys, key, clipLen)
			k.In = in
			if hasOut {
				k.Out = out
			}
		}
		if !hasOut {
			k.Out = nil
		}
	}
	return modes
}

// SetKeyHandleMode sets the Bezier handle mode of Bezier numeric key (track, key) as an undoable command.
// Switching to Auto recomputes smooth auto tangents; switching to Flat zeroes handle slopes; switching to Aligned aligns opposite handles collinearly.
func (e *Editor) SetKeyHandleMode(track, key int, mode FCurveHandleMode) error {
	if !mode.Valid() {
		return fmt.Errorf("editor: unknown F-Curve handle mode %q", mode)
	}
	if e == nil {
		return ErrNoClip
	}
	if e.playing {
		return ErrPlaying
	}
	if e.clip == nil {
		return ErrNoClip
	}
	e.CancelFCurveDrag()
	if !e.validNumericKey(track, key) {
		return fmt.Errorf("editor: numeric key (%d, %d) not found", track, key)
	}
	if !isBezierKey(e.clip.Tracks[track].Keys, key) {
		return fmt.Errorf("editor: key (%d, %d) does not use Bezier interpolation", track, key)
	}
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	nextClip := cloneClip(e.clip)
	nextModes := cloneFCurveModes(e.fcurve.modes)
	nextModes = e.applyHandleModeToTrackKey(&nextClip.Tracks[track], key, nextClip.Length, mode, nextModes)

	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return err
	}
	if reflect.DeepEqual(beforeClip, nextClip) && reflect.DeepEqual(beforeModes, nextModes) {
		return nil
	}
	e.History.Execute(&clipCmd{
		ed:          e,
		label:       "Set handle mode",
		before:      beforeClip,
		after:       nextClip,
		hasModes:    true,
		beforeModes: beforeModes,
		afterModes:  nextModes,
	})
	return nil
}

// SetKeysHandleMode sets the Bezier handle mode for all Bezier keys in keys as a single deterministic undoable command.
// Non-Bezier keys in keys are skipped without mutating their handles.
func (e *Editor) SetKeysHandleMode(keys []FCurveKeyRef, mode FCurveHandleMode) error {
	if !mode.Valid() {
		return fmt.Errorf("editor: unknown F-Curve handle mode %q", mode)
	}
	if e == nil || e.clip == nil {
		return ErrNoClip
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelFCurveDrag()
	norm := normalizeFCurveKeyRefs(e.clip, keys)
	if len(norm) == 0 {
		return nil
	}
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	nextClip := cloneClip(e.clip)
	nextModes := cloneFCurveModes(e.fcurve.modes)
	for _, ref := range norm {
		nextModes = e.applyHandleModeToTrackKey(&nextClip.Tracks[ref.Track], ref.Key, nextClip.Length, mode, nextModes)
	}
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return err
	}
	if reflect.DeepEqual(beforeClip, nextClip) && reflect.DeepEqual(beforeModes, nextModes) {
		return nil
	}
	e.History.Execute(&clipCmd{
		ed:          e,
		label:       "Set handle mode",
		before:      beforeClip,
		after:       nextClip,
		hasModes:    true,
		beforeModes: beforeModes,
		afterModes:  nextModes,
	})
	return nil
}

// SetKeysInterp sets the interpolation of one or more numeric keys in deterministic order as a single undoable command.
func (e *Editor) SetKeysInterp(keys []FCurveKeyRef, interp resource.Interp) error {
	if e == nil || e.clip == nil {
		return ErrNoClip
	}
	if interp != "" && !interp.Valid() {
		return fmt.Errorf("editor: unknown interpolation %q", interp)
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelFCurveDrag()
	if interp == resource.InterpLinear {
		interp = ""
	}
	norm := normalizeFCurveKeyRefs(e.clip, keys)
	if len(norm) == 0 {
		return nil
	}
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	nextClip := cloneClip(e.clip)
	nextModes := cloneFCurveModes(e.fcurve.modes)
	for _, ref := range norm {
		nextModes = e.applyKeyInterpToTrack(&nextClip.Tracks[ref.Track], ref.Key, nextClip.Length, interp, nextModes)
	}
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return err
	}
	if reflect.DeepEqual(beforeClip, nextClip) && reflect.DeepEqual(beforeModes, nextModes) {
		return nil
	}
	e.History.Execute(&clipCmd{
		ed:          e,
		label:       "Set key interpolation",
		before:      beforeClip,
		after:       nextClip,
		hasModes:    true,
		beforeModes: beforeModes,
		afterModes:  nextModes,
	})
	return nil
}

// DeleteFCurveKeys deletes one or more numeric keyframes across one or more tracks in a single undoable command.
func (e *Editor) DeleteFCurveKeys(keys []FCurveKeyRef) error {
	if e == nil || e.clip == nil {
		return ErrNoClip
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelFCurveDrag()
	norm := normalizeFCurveKeyRefs(e.clip, keys)
	if len(norm) == 0 {
		return nil
	}
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	beforeHidden := cloneStringBoolMap(e.fcurve.hiddenTracks)
	beforeSel := slices.Clone(e.fcurve.selKeys)
	beforeSelKey := e.selKey
	nextClip := cloneClip(e.clip)
	nextModes := cloneFCurveModes(e.fcurve.modes)
	nextHidden := cloneStringBoolMap(e.fcurve.hiddenTracks)

	// Delete in reverse (track, key) order so earlier indices remain valid.
	for i := len(norm) - 1; i >= 0; i-- {
		ref := norm[i]
		tr := &nextClip.Tracks[ref.Track]
		oldLen := len(tr.Keys)
		tr.Keys = slices.Delete(tr.Keys, ref.Key, ref.Key+1)
		if len(tr.Keys) == 0 {
			removed := *tr
			nextClip.Tracks = slices.Delete(nextClip.Tracks, ref.Track, ref.Track+1)
			deleteFCurveModesForTrack(nextModes, removed)
			delete(nextHidden, fcurveTrackID(removed))
		} else {
			nextModes = shiftFCurveModesOnDelete(nextModes, *tr, ref.Key, oldLen)
		}
	}
	for ti := range nextClip.Tracks {
		tr := &nextClip.Tracks[ti]
		if tr.IsFrameTrack() || tr.IsColorTrack() {
			continue
		}
		clampTrackBezierHandles(tr)
		recomputeAutoTangentsForTrack(tr, nextClip.Length, nextModes)
	}
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return err
	}
	e.History.Execute(&clipCmd{
		ed:           e,
		label:        "Delete keys",
		before:       beforeClip,
		after:        nextClip,
		hasModes:     true,
		beforeModes:  beforeModes,
		afterModes:   nextModes,
		hasHidden:    true,
		beforeHidden: beforeHidden,
		afterHidden:  nextHidden,
		hasSel:       true,
		beforeSel:    beforeSel,
		afterSel:     nil,
		beforeSelKey: beforeSelKey,
		afterSelKey:  clipKeyRef{-1, -1},
	})
	return nil
}

// SetKeyHandles sets the incoming and outgoing Bezier tangent handles [dt, dv] of Bezier numeric key (track, key) as an undoable command.
// Passing nil clears that handle; non-finite values, non-Bezier keys (when setting non-nil handles), or handles violating resource.Curve monotonicity bounds are rejected.
func (e *Editor) SetKeyHandles(track, key int, in, out *[2]float32) error {
	if e == nil || e.clip == nil {
		return ErrNoClip
	}
	if e.playing {
		return ErrPlaying
	}
	if in != nil && (!isFinite32(in[0]) || !isFinite32(in[1])) {
		return errors.New("editor: incoming Bezier handle must be finite")
	}
	if out != nil && (!isFinite32(out[0]) || !isFinite32(out[1])) {
		return errors.New("editor: outgoing Bezier handle must be finite")
	}
	if in != nil && in[0] > 0 {
		return fmt.Errorf("editor: incoming Bezier handle dt %v must be <= 0", in[0])
	}
	if out != nil && out[0] < 0 {
		return fmt.Errorf("editor: outgoing Bezier handle dt %v must be >= 0", out[0])
	}
	e.CancelFCurveDrag()
	if track < 0 || track >= len(e.clip.Tracks) {
		return fmt.Errorf("editor: clip has no track %d", track)
	}
	origTr := &e.clip.Tracks[track]
	if origTr.IsFrameTrack() || origTr.IsColorTrack() {
		return fmt.Errorf("editor: track %q does not support Bezier handles", origTr.Property)
	}
	if key < 0 || key >= len(origTr.Keys) {
		return fmt.Errorf("editor: track %q has no key %d", origTr.Property, key)
	}
	if (in != nil || out != nil) && !isBezierKey(origTr.Keys, key) {
		return fmt.Errorf("editor: key (%d, %d) does not use Bezier interpolation", track, key)
	}
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	nextClip := cloneClip(e.clip)
	nextModes := cloneFCurveModes(e.fcurve.modes)
	tr := &nextClip.Tracks[track]
	if in != nil {
		v := [2]float32{normZero32(in[0]), normZero32(in[1])}
		tr.Keys[key].In = &v
	} else {
		tr.Keys[key].In = nil
	}
	if out != nil {
		v := [2]float32{normZero32(out[0]), normZero32(out[1])}
		tr.Keys[key].Out = &v
	} else {
		tr.Keys[key].Out = nil
	}
	if in == nil && out == nil {
		delete(nextModes, fcurveKeyID(*tr, key))
	} else {
		prevMode := nextModes[fcurveKeyID(*tr, key)]
		if prevMode != FCurveHandleFree {
			inferred := inferHandleMode(tr.Keys[key])
			if inferred == FCurveHandleAuto {
				inferred = FCurveHandleBroken
			}
			nextModes = e.setModeInMap(nextModes, *tr, key, inferred)
		}
	}
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return err
	}
	if reflect.DeepEqual(beforeClip, nextClip) && reflect.DeepEqual(beforeModes, nextModes) {
		return nil
	}
	e.History.Execute(&clipCmd{
		ed:          e,
		label:       "Set key handles",
		before:      beforeClip,
		after:       nextClip,
		hasModes:    true,
		beforeModes: beforeModes,
		afterModes:  nextModes,
	})
	return nil
}

// ApplyAutoTangents computes smooth auto cubic Bezier tangents for the named Bezier keys on track (or every Bezier key on track when keys is empty) and sets their handle mode to Auto as one undoable command.
// Non-Bezier keys are skipped so dead tangent handles are never written to Linear, Smooth, or Step keys.
func (e *Editor) ApplyAutoTangents(track int, keys ...int) error {
	if e == nil || e.clip == nil {
		return ErrNoClip
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelFCurveDrag()
	if track < 0 || track >= len(e.clip.Tracks) {
		return fmt.Errorf("editor: clip has no track %d", track)
	}
	origTr := e.clip.Tracks[track]
	if origTr.IsFrameTrack() || origTr.IsColorTrack() {
		return fmt.Errorf("editor: track %q does not hold numeric keys", origTr.Property)
	}
	targets := keys
	if len(targets) == 0 {
		targets = make([]int, len(origTr.Keys))
		for i := range origTr.Keys {
			targets[i] = i
		}
	}
	refs := make([]FCurveKeyRef, 0, len(targets))
	for _, ki := range targets {
		if ki < 0 || ki >= len(origTr.Keys) {
			return fmt.Errorf("editor: track %q has no key %d", origTr.Property, ki)
		}
		refs = append(refs, FCurveKeyRef{Track: track, Key: ki})
	}
	return e.ApplyAutoTangentsForKeys(refs)
}

// ApplyAutoTangentsForKeys computes smooth auto cubic Bezier tangents for all Bezier keys in keys (or all Bezier keys across all numeric tracks when keys is empty) in one deterministic undoable command.
func (e *Editor) ApplyAutoTangentsForKeys(keys []FCurveKeyRef) error {
	if e == nil || e.clip == nil {
		return ErrNoClip
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelFCurveDrag()
	var norm []FCurveKeyRef
	if len(keys) == 0 {
		for ti, tr := range e.clip.Tracks {
			if tr.IsFrameTrack() || tr.IsColorTrack() {
				continue
			}
			for ki := range tr.Keys {
				norm = append(norm, FCurveKeyRef{Track: ti, Key: ki})
			}
		}
	} else {
		norm = normalizeFCurveKeyRefs(e.clip, keys)
	}
	if len(norm) == 0 {
		return nil
	}
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	nextClip := cloneClip(e.clip)
	nextModes := cloneFCurveModes(e.fcurve.modes)
	for _, ref := range norm {
		tr := &nextClip.Tracks[ref.Track]
		if !isBezierKey(tr.Keys, ref.Key) {
			continue
		}
		in, out := computeAutoTangents(tr.Keys, ref.Key, nextClip.Length)
		tr.Keys[ref.Key].In = in
		if keyHasActiveOutHandle(tr.Keys, ref.Key) {
			tr.Keys[ref.Key].Out = out
		} else {
			tr.Keys[ref.Key].Out = nil
		}
		nextModes = e.setModeInMap(nextModes, *tr, ref.Key, FCurveHandleAuto)
	}
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return err
	}
	if reflect.DeepEqual(beforeClip, nextClip) && reflect.DeepEqual(beforeModes, nextModes) {
		return nil
	}
	e.History.Execute(&clipCmd{
		ed:          e,
		label:       "Apply auto tangents",
		before:      beforeClip,
		after:       nextClip,
		hasModes:    true,
		beforeModes: beforeModes,
		afterModes:  nextModes,
	})
	return nil
}

// MoveFCurveKeys translates one or more numeric keyframes by (deltaTime, deltaValue) in one undoable command.
// Key times stay within [0, clip.Length], values respect property bounds, handles remain monotonic, and Auto-mode neighbors recompute smoothly.
func (e *Editor) MoveFCurveKeys(keys []FCurveKeyRef, deltaTime, deltaValue float64) error {
	if !isFinite64(deltaTime) || !isFinite64(deltaValue) {
		return errors.New("editor: key movement delta must be finite")
	}
	if e == nil || e.clip == nil {
		return ErrNoClip
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelFCurveDrag()
	norm := normalizeFCurveKeyRefs(e.clip, keys)
	if len(norm) == 0 {
		return errors.New("editor: no numeric keys selected to move")
	}
	if deltaTime == 0 && deltaValue == 0 {
		return nil
	}
	beforeClip := cloneClip(e.clip)
	beforeModes := cloneFCurveModes(e.fcurve.modes)
	beforeSel := slices.Clone(e.fcurve.selKeys)
	beforeSelKey := e.selKey
	nextClip, nextModes, nextSel, err := e.applyFCurveKeyMove(beforeClip, beforeModes, norm, deltaTime, deltaValue)
	if err != nil {
		return err
	}
	if reflect.DeepEqual(beforeClip, nextClip) {
		return nil
	}
	afterSelKey := clipKeyRef{-1, -1}
	if len(nextSel) > 0 {
		afterSelKey = clipKeyRef{track: nextSel[0].Track, key: nextSel[0].Key}
	}
	e.History.Execute(&clipCmd{
		ed:           e,
		label:        "Move keys",
		before:       beforeClip,
		after:        nextClip,
		hasModes:     true,
		beforeModes:  beforeModes,
		afterModes:   nextModes,
		hasSel:       true,
		beforeSel:    beforeSel,
		afterSel:     nextSel,
		beforeSelKey: beforeSelKey,
		afterSelKey:  afterSelKey,
	})
	return nil
}

// applyFCurveKeyMove returns a translated copy of baseClip, remapped handle modes, and updated key indices for movedKeys.
func (e *Editor) applyFCurveKeyMove(baseClip *resource.Animation, baseModes map[fcurveTrackKey]FCurveHandleMode, movedKeys []FCurveKeyRef, deltaTime, deltaValue float64) (*resource.Animation, map[fcurveTrackKey]FCurveHandleMode, []FCurveKeyRef, error) {
	nextClip := cloneClip(baseClip)
	nextModes := cloneFCurveModes(baseModes)
	if nextModes == nil {
		nextModes = make(map[fcurveTrackKey]FCurveHandleMode)
	}
	clipLen := keyFloat64Exact(nextClip.Length)
	// Clamp group deltaTime to the tightest [0, clipLen] bound across all moved keys so multi-key drags preserve relative spacing.
	clampedDeltaT := deltaTime
	minAllowedDT := math.Inf(-1)
	maxAllowedDT := math.Inf(1)
	// Group moved key indices per track.
	byTrack := make(map[int]map[int]bool)
	for _, ref := range movedKeys {
		if ref.Track < 0 || ref.Track >= len(nextClip.Tracks) {
			continue
		}
		tr := nextClip.Tracks[ref.Track]
		if ref.Key < 0 || ref.Key >= len(tr.Keys) {
			continue
		}
		kt := keyFloat64Exact(tr.Keys[ref.Key].Time)
		if -kt > minAllowedDT {
			minAllowedDT = -kt
		}
		if clipLen-kt < maxAllowedDT {
			maxAllowedDT = clipLen - kt
		}
		if byTrack[ref.Track] == nil {
			byTrack[ref.Track] = make(map[int]bool)
		}
		byTrack[ref.Track][ref.Key] = true
	}
	if minAllowedDT <= maxAllowedDT {
		clampedDeltaT = min(max(deltaTime, minAllowedDT), maxAllowedDT)
	}
	var nextSel []FCurveKeyRef
	for ti := range nextClip.Tracks {
		movedSet := byTrack[ti]
		if len(movedSet) == 0 {
			continue
		}
		tr := &nextClip.Tracks[ti]
		prop, err := animclip.Lookup(e.components, tr.Property)
		if err != nil {
			return nil, nil, nil, err
		}
		type taggedKey struct {
			k       resource.Key
			oldIdx  int
			mode    FCurveHandleMode
			hasMode bool
			moved   bool
		}
		items := make([]taggedKey, len(tr.Keys))
		for ki, k := range tr.Keys {
			mode, hasMode := nextModes[fcurveKeyID(*tr, ki)]
			moved := movedSet[ki]
			if moved {
				nt := keyFloat64Exact(k.Time) + clampedDeltaT
				nt = min(max(nt, 0), clipLen)
				k.Time = float32(nt)
				if keyFloat64Exact(k.Time) > clipLen {
					k.Time = nextClip.Length
				}
				if k.Time < 0 {
					k.Time = 0
				}
				nv := keyFloat64Exact(k.Value) + deltaValue
				switch prop.Kind {
				case animclip.KindBool:
					if nv >= 0.5 {
						nv = 1
					} else {
						nv = 0
					}
				case animclip.KindInt:
					nv = math.Round(nv)
				}
				if prop.Min != nil && nv < *prop.Min {
					nv = *prop.Min
				}
				if prop.Max != nil && nv > *prop.Max {
					nv = *prop.Max
				}
				k.Value = keyNumber(prop, nv)
			}
			items[ki] = taggedKey{k: k, oldIdx: ki, mode: mode, hasMode: hasMode, moved: moved}
		}
		slices.SortStableFunc(items, func(a, b taggedKey) int {
			if a.k.Time < b.k.Time {
				return -1
			}
			if a.k.Time > b.k.Time {
				return 1
			}
			return a.oldIdx - b.oldIdx
		})
		// Ensure strictly increasing timestamps without ever shifting unmoved neighbor keys.
		const eps = float32(1e-4)
		for i := 1; i < len(items); i++ {
			if items[i].k.Time > items[i-1].k.Time {
				continue
			}
			switch {
			case items[i].moved:
				candAfter := items[i-1].k.Time + eps
				if candAfter <= nextClip.Length && (i+1 == len(items) || candAfter < items[i+1].k.Time) {
					items[i].k.Time = candAfter
					continue
				}
				if items[i-1].moved {
					candPrev := items[i].k.Time - eps
					if candPrev >= 0 && (i-1 == 0 || candPrev > items[i-2].k.Time) {
						items[i-1].k.Time = candPrev
						continue
					}
				} else {
					candBefore := items[i-1].k.Time - eps
					if candBefore >= 0 && (i-1 == 0 || candBefore > items[i-2].k.Time) {
						items[i].k.Time = candBefore
						items[i-1], items[i] = items[i], items[i-1]
						continue
					}
				}
				return nil, nil, nil, fmt.Errorf("editor: track %q already has a key at %vs", tr.Property, items[i].k.Time)
			case items[i-1].moved:
				candPrev := items[i].k.Time - eps
				if candPrev >= 0 && (i-1 == 0 || candPrev > items[i-2].k.Time) {
					items[i-1].k.Time = candPrev
					continue
				}
				candAfter := items[i].k.Time + eps
				if candAfter <= nextClip.Length && (i+1 == len(items) || candAfter < items[i+1].k.Time) {
					items[i-1].k.Time = candAfter
					items[i-1], items[i] = items[i], items[i-1]
					continue
				}
				return nil, nil, nil, fmt.Errorf("editor: track %q already has a key at %vs", tr.Property, items[i].k.Time)
			default:
				return nil, nil, nil, fmt.Errorf("editor: track %q already has a key at %vs", tr.Property, items[i].k.Time)
			}
		}
		// Rebuild track keys & remap modes.
		for ki := range tr.Keys {
			delete(nextModes, fcurveKeyID(*tr, ki))
		}
		for newIdx, it := range items {
			tr.Keys[newIdx] = it.k
			if it.hasMode {
				nextModes[fcurveKeyID(*tr, newIdx)] = it.mode
			}
			if it.moved {
				nextSel = append(nextSel, FCurveKeyRef{Track: ti, Key: newIdx})
			}
		}
		clampTrackBezierHandles(tr)
		recomputeAutoTangentsForTrack(tr, nextClip.Length, nextModes)
	}
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return nil, nil, nil, err
	}
	nextSel = normalizeFCurveKeyRefs(nextClip, nextSel)
	return nextClip, nextModes, nextSel, nil
}

// FCurveDragging reports whether an interactive F-Curve key or Bezier handle drag is currently active.
func (e *Editor) FCurveDragging() bool {
	return e != nil && e.fcurve.drag.kind != fcurveDragNone
}

// BeginFCurveHandleDrag starts an interactive Bezier tangent handle drag on numeric key (track, key).
// Subsequent UpdateFCurveHandleDrag calls preview live; EndFCurveHandleDrag commits one coalesced undo command (or none on zero delta).
func (e *Editor) BeginFCurveHandleDrag(track, key int, handle FCurveHandleKind) error {
	if e == nil || e.clip == nil {
		return ErrNoClip
	}
	if e.playing {
		return ErrPlaying
	}
	if handle != FCurveHandleIn && handle != FCurveHandleOut {
		return errors.New("editor: invalid Bezier handle kind")
	}
	e.CancelFCurveDrag()
	if !e.validNumericKey(track, key) {
		return fmt.Errorf("editor: numeric key (%d, %d) not found", track, key)
	}
	keys := e.clip.Tracks[track].Keys
	if !isBezierKey(keys, key) || (handle == FCurveHandleOut && !keyHasActiveOutHandle(keys, key)) {
		return fmt.Errorf("editor: key (%d, %d) does not have an active Bezier handle", track, key)
	}
	k := keys[key]
	var start [2]float32
	if handle == FCurveHandleIn && k.In != nil {
		start = *k.In
	} else if handle == FCurveHandleOut && k.Out != nil {
		start = *k.Out
	} else {
		autoIn, autoOut := computeAutoTangents(keys, key, e.clip.Length)
		if handle == FCurveHandleIn && autoIn != nil {
			start = *autoIn
		} else if handle == FCurveHandleOut && autoOut != nil {
			start = *autoOut
		}
	}
	e.fcurve.drag = fcurveDragState{
		kind:          fcurveDragHandle,
		beforeClip:    cloneClip(e.clip),
		beforeModes:   cloneFCurveModes(e.fcurve.modes),
		beforeSel:     slices.Clone(e.fcurve.selKeys),
		beforeSelKey:  e.selKey,
		track:         track,
		key:           key,
		handle:        handle,
		startHandle:   start,
		cutsceneBound: e.CutsceneOpen() && e.cutscene.fcurveAnimPath != "",
	}
	e.notify()
	return nil
}

// UpdateFCurveHandleDrag sets the dragged Bezier handle's relative offset [dt, dv] from its keyframe while enforcing handle mode constraints and monotonic X clamping.
func (e *Editor) UpdateFCurveHandleDrag(dt, dv float32) error {
	if e == nil || e.fcurve.drag.kind != fcurveDragHandle {
		return errors.New("editor: no F-Curve handle drag is active")
	}
	if !isFinite32(dt) || !isFinite32(dv) {
		return errors.New("editor: Bezier handle offset must be finite")
	}
	d := &e.fcurve.drag
	nextClip := cloneClip(d.beforeClip)
	nextModes := cloneFCurveModes(d.beforeModes)
	tr := &nextClip.Tracks[d.track]
	mode := FCurveHandleAuto
	if m, ok := nextModes[fcurveKeyID(*tr, d.key)]; ok && m.Valid() {
		mode = m
	} else {
		mode = inferHandleMode(tr.Keys[d.key])
	}
	if err := applyHandleDragToKey(tr, d.key, nextClip.Length, d.handle, dt, dv, mode); err != nil {
		return err
	}
	// Manually dragging an Auto handle promotes it to Aligned so future neighbor edits preserve the user's tangent.
	if mode == FCurveHandleAuto {
		nextModes = e.setModeInMap(nextModes, *tr, d.key, FCurveHandleAligned)
	}
	if err := e.checkClip(nextClip, e.clipMeta.target); err != nil {
		return err
	}
	e.clip = nextClip
	e.fcurve.modes = nextModes
	d.changed = !reflect.DeepEqual(d.beforeClip, e.clip)
	e.refreshClipPreview()
	if d.cutsceneBound {
		e.refreshCutscenePreview()
	}
	e.notify()
	return nil
}

// EndFCurveHandleDrag finishes an active Bezier handle drag, recording a single coalesced undo command if the clip changed (zero entries on zero-delta click).
func (e *Editor) EndFCurveHandleDrag() error {
	if e == nil || e.fcurve.drag.kind != fcurveDragHandle {
		return nil
	}
	d := e.fcurve.drag
	e.fcurve.drag = fcurveDragState{}
	afterClip := cloneClip(e.clip)
	afterModes := cloneFCurveModes(e.fcurve.modes)
	if !d.changed || reflect.DeepEqual(d.beforeClip, afterClip) {
		// Restore exact pre-drag modes on zero-delta drag so clicking without moving leaves zero undo entries and unchanged mode.
		e.clip = d.beforeClip
		e.fcurve.modes = d.beforeModes
		e.refreshClipPreview()
		if d.cutsceneBound {
			e.refreshCutscenePreview()
		}
		e.notify()
		return nil
	}
	// Restore pre-drag state briefly so History.Execute's Do() runs cleanly through the standard command path.
	e.clip = d.beforeClip
	e.fcurve.modes = d.beforeModes
	e.History.Execute(&clipCmd{
		ed:          e,
		label:       "Drag Bezier handle",
		before:      d.beforeClip,
		after:       afterClip,
		hasModes:    true,
		beforeModes: d.beforeModes,
		afterModes:  afterModes,
	})
	return nil
}

// BeginFCurveKeyDrag starts an interactive single- or multi-key drag in time and value.
// When keys is empty, the current F-Curve selection (or SelectedClipKey) is dragged.
func (e *Editor) BeginFCurveKeyDrag(keys []FCurveKeyRef) error {
	if e == nil || e.clip == nil {
		return ErrNoClip
	}
	if e.playing {
		return ErrPlaying
	}
	e.CancelFCurveDrag()
	if len(keys) == 0 {
		keys = e.SelectedFCurveKeys()
	}
	norm := normalizeFCurveKeyRefs(e.clip, keys)
	if len(norm) == 0 {
		return errors.New("editor: no numeric keys selected to drag")
	}
	e.fcurve.drag = fcurveDragState{
		kind:          fcurveDragKeys,
		beforeClip:    cloneClip(e.clip),
		beforeModes:   cloneFCurveModes(e.fcurve.modes),
		beforeSel:     slices.Clone(e.fcurve.selKeys),
		beforeSelKey:  e.selKey,
		dragKeys:      norm,
		cutsceneBound: e.CutsceneOpen() && e.cutscene.fcurveAnimPath != "",
	}
	e.notify()
	return nil
}

// UpdateFCurveKeyDrag updates an active keyframe drag by cumulative (deltaTime, deltaValue) from the drag start.
func (e *Editor) UpdateFCurveKeyDrag(deltaTime, deltaValue float64) error {
	if e == nil || e.fcurve.drag.kind != fcurveDragKeys {
		return errors.New("editor: no F-Curve key drag is active")
	}
	if !isFinite64(deltaTime) || !isFinite64(deltaValue) {
		return errors.New("editor: key drag delta must be finite")
	}
	d := &e.fcurve.drag
	if deltaTime == 0 && deltaValue == 0 {
		e.clip = cloneClip(d.beforeClip)
		e.fcurve.modes = cloneFCurveModes(d.beforeModes)
		e.fcurve.selKeys = slices.Clone(d.beforeSel)
		e.selKey = d.beforeSelKey
		d.changed = false
		e.refreshClipPreview()
		if d.cutsceneBound {
			e.refreshCutscenePreview()
		}
		e.notify()
		return nil
	}
	nextClip, nextModes, nextSel, err := e.applyFCurveKeyMove(d.beforeClip, d.beforeModes, d.dragKeys, deltaTime, deltaValue)
	if err != nil {
		return err
	}
	e.clip = nextClip
	e.fcurve.modes = nextModes
	e.fcurve.selKeys = nextSel
	if len(nextSel) > 0 {
		e.selKey = clipKeyRef{track: nextSel[0].Track, key: nextSel[0].Key}
	}
	d.changed = !reflect.DeepEqual(d.beforeClip, e.clip)
	e.refreshClipPreview()
	if d.cutsceneBound {
		e.refreshCutscenePreview()
	}
	e.notify()
	return nil
}

// EndFCurveKeyDrag finishes an active keyframe drag, recording a single coalesced undo command if any key moved (zero entries on zero delta).
func (e *Editor) EndFCurveKeyDrag() error {
	if e == nil || e.fcurve.drag.kind != fcurveDragKeys {
		return nil
	}
	d := e.fcurve.drag
	e.fcurve.drag = fcurveDragState{}
	afterClip := cloneClip(e.clip)
	afterModes := cloneFCurveModes(e.fcurve.modes)
	afterSel := slices.Clone(e.fcurve.selKeys)
	if !d.changed || reflect.DeepEqual(d.beforeClip, afterClip) {
		e.clip = d.beforeClip
		e.fcurve.modes = d.beforeModes
		e.fcurve.selKeys = d.beforeSel
		e.selKey = d.beforeSelKey
		e.refreshClipPreview()
		if d.cutsceneBound {
			e.refreshCutscenePreview()
		}
		e.notify()
		return nil
	}
	e.clip = d.beforeClip
	e.fcurve.modes = d.beforeModes
	afterSelKey := clipKeyRef{-1, -1}
	if len(afterSel) > 0 {
		afterSelKey = clipKeyRef{track: afterSel[0].Track, key: afterSel[0].Key}
	}
	e.History.Execute(&clipCmd{
		ed:           e,
		label:        "Drag keys",
		before:       d.beforeClip,
		after:        afterClip,
		hasModes:     true,
		beforeModes:  d.beforeModes,
		afterModes:   afterModes,
		hasSel:       true,
		beforeSel:    d.beforeSel,
		afterSel:     afterSel,
		beforeSelKey: d.beforeSelKey,
		afterSelKey:  afterSelKey,
	})
	return nil
}

// CancelFCurveDrag aborts any active F-Curve key or Bezier handle drag and restores the pre-drag clip without recording history.
func (e *Editor) CancelFCurveDrag() bool {
	if e == nil || e.fcurve.drag.kind == fcurveDragNone {
		return false
	}
	d := e.fcurve.drag
	e.fcurve.drag = fcurveDragState{}
	e.clip = d.beforeClip
	e.fcurve.modes = d.beforeModes
	e.fcurve.selKeys = d.beforeSel
	e.selKey = d.beforeSelKey
	e.refreshClipPreview()
	if d.cutsceneBound {
		e.refreshCutscenePreview()
	}
	e.notify()
	return true
}

// --- Cutscene F-Curve Integration ---

// CutsceneViewMode returns whether the cutscene timeline drawer shows the clip timeline or the F-Curve graph.
func (e *Editor) CutsceneViewMode() AnimationViewMode {
	if e == nil {
		return AnimationViewDopeSheet
	}
	return e.cutscene.viewMode
}

// CutsceneHasCurveTracks reports whether the open timeline cutscene contains an animation track clip backed by a resource.Animation file.
func (e *Editor) CutsceneHasCurveTracks() bool {
	if e == nil {
		return false
	}
	doc := e.effectiveCutsceneDoc()
	if doc == nil || doc.EffectiveKind() != cutscene.KindTimeline {
		return false
	}
	for _, tr := range doc.Tracks {
		if tr.Kind != cutscene.TrackAnimation {
			continue
		}
		for _, cl := range tr.Clips {
			if cl.Animation != "" {
				return true
			}
		}
	}
	return false
}

// SetCutsceneViewMode toggles the cutscene timeline drawer between the clip timeline and the F-Curve graph.
// When switching to F-Curve view without an open animation clip, it automatically opens the selected (or first) TrackAnimation clip's animation resource; if opening fails, the view mode remains unchanged.
func (e *Editor) SetCutsceneViewMode(mode AnimationViewMode) {
	if e == nil {
		return
	}
	if mode == AnimationViewFCurve {
		if err := e.ensureCutsceneFCurveClipOpen(); err != nil {
			e.report(err)
			return
		}
		e.cutscene.viewMode = AnimationViewFCurve
		e.fitFCurveKeys(false)
	} else {
		e.CancelFCurveDrag()
		e.cutscene.viewMode = AnimationViewDopeSheet
	}
	e.cutscene.structRev++
	e.notify()
}

func (e *Editor) ensureCutsceneFCurveClipOpen() error {
	doc := e.effectiveCutsceneDoc()
	if doc == nil || doc.EffectiveKind() != cutscene.KindTimeline {
		return ErrNoCutscene
	}
	// If the currently selected cutscene clip is an animation clip with a resource file, prefer it.
	if ti, ci, cl, tr, ok := e.SelectedCutsceneClip(); ok && tr.Kind == cutscene.TrackAnimation && cl.Animation != "" {
		if e.clip == nil || e.cutscene.fcurveAnimPath != cleanCutsceneAnimPath(cl.Animation) {
			return e.OpenCutsceneClipFCurve(ti, ci)
		}
		return nil
	}
	if e.clip != nil {
		if _, ok := e.boundCutsceneAnimationClip(); ok {
			return nil
		}
	}
	for ti, tr := range doc.Tracks {
		if tr.Kind != cutscene.TrackAnimation {
			continue
		}
		for ci, cl := range tr.Clips {
			if cl.Animation != "" {
				return e.OpenCutsceneClipFCurve(ti, ci)
			}
		}
	}
	return errors.New("editor: cutscene has no animation track clip to edit in F-Curve view")
}

// OpenCutsceneClipFCurve loads the resource.Animation referenced by cutscene TrackAnimation clip (trackIdx, clipIdx) into the F-Curve editor and switches the cutscene drawer to F-Curve view as an undoable command.
func (e *Editor) OpenCutsceneClipFCurve(trackIdx, clipIdx int) error {
	if e == nil {
		return ErrNoCutscene
	}
	if e.playing {
		return ErrPlaying
	}
	doc := e.effectiveCutsceneDoc()
	if doc == nil {
		return ErrNoCutscene
	}
	if trackIdx < 0 || trackIdx >= len(doc.Tracks) {
		return fmt.Errorf("editor: cutscene has no track %d", trackIdx)
	}
	tr := doc.Tracks[trackIdx]
	if tr.Kind != cutscene.TrackAnimation {
		return fmt.Errorf("editor: cutscene track %d (%s) is not an animation track", trackIdx, tr.Kind)
	}
	if clipIdx < 0 || clipIdx >= len(tr.Clips) {
		return fmt.Errorf("editor: cutscene track %d has no clip %d", trackIdx, clipIdx)
	}
	cl := tr.Clips[clipIdx]
	if cl.Animation == "" {
		return errors.New("editor: cutscene animation clip has no animation resource path")
	}

	var data []byte
	var absPath string
	if e.ProjectPath != "" {
		abs, err := e.projectFile(cl.Animation)
		if err != nil {
			return err
		}
		if err := e.checkCutsceneProjectSymlink(abs, true); err != nil {
			return err
		}
		raw, err := os.ReadFile(abs)
		if err != nil {
			return err
		}
		data = raw
		absPath = abs
	} else if e.Clips != nil {
		clip, err := e.Clips.Animation(cl.Animation)
		if err != nil {
			return err
		}
		raw, err := resource.Encode(clip)
		if err != nil {
			return err
		}
		data = raw
	} else {
		return fmt.Errorf("editor: cannot load cutscene animation %q without an open project or Clips resolver", cl.Animation)
	}

	clip, err := resource.ParseAs[*resource.Animation](data)
	if err != nil {
		if absPath != "" {
			return fmt.Errorf("%s: %w", absPath, err)
		}
		return err
	}

	// Resolve target against the cutscene's target scene first so opening a cutscene F-Curve works even when the active scene tab is empty.
	target := tr.Target
	if target == "" {
		if cutScene, err := e.cutsceneTargetSceneDoc(doc); err == nil && cutScene != nil {
			for _, layer := range cutScene.Layers {
				if len(layer.Objects) > 0 {
					target = layer.Objects[0].ID
					break
				}
			}
		}
	}
	if target == "" {
		target = e.SelectedID
	}
	if target == "" && e.Doc != nil {
		for _, layer := range e.Doc.Layers {
			if len(layer.Objects) > 0 {
				target = layer.Objects[0].ID
				break
			}
		}
	}
	if err := e.checkClip(clip, target); err != nil {
		if absPath != "" {
			return fmt.Errorf("%s: %w", absPath, err)
		}
		return err
	}

	label := "Open cutscene F-Curve"
	if cl.Animation != "" {
		label += " " + path.Base(cleanCutsceneAnimPath(cl.Animation))
	}
	saved, _ := resource.Encode(clip)
	var diskSnap diskSnapshot
	if absPath != "" {
		diskSnap = makeDiskSnapshot(absPath, data)
	}
	bind := cutsceneFCurveBinding{
		viewMode: AnimationViewFCurve,
		trackIdx: trackIdx,
		clipIdx:  clipIdx,
		animPath: cleanCutsceneAnimPath(cl.Animation),
	}
	e.swapClipWithSavedAndCutsceneBinding(label, clip, clipMeta{path: absPath, target: target}, saved, diskSnap, bind)
	e.fitFCurveKeys(false)
	e.notify()
	return nil
}

func (e *Editor) boundCutsceneAnimationClip() (cutscene.Clip, bool) {
	if e == nil || e.cutscene.fcurveAnimPath == "" {
		return cutscene.Clip{}, false
	}
	doc := e.effectiveCutsceneDoc()
	if doc == nil || doc.EffectiveKind() != cutscene.KindTimeline {
		return cutscene.Clip{}, false
	}
	ti, ci := e.cutscene.fcurveTrackIdx, e.cutscene.fcurveClipIdx
	if ti < 0 || ti >= len(doc.Tracks) || doc.Tracks[ti].Kind != cutscene.TrackAnimation {
		return cutscene.Clip{}, false
	}
	if ci < 0 || ci >= len(doc.Tracks[ti].Clips) {
		return cutscene.Clip{}, false
	}
	cl := doc.Tracks[ti].Clips[ci]
	if cleanCutsceneAnimPath(cl.Animation) != e.cutscene.fcurveAnimPath {
		return cutscene.Clip{}, false
	}
	return cl, true
}

func (e *Editor) reconcileCutsceneFCurveBinding() {
	if e == nil || e.cutscene.fcurveAnimPath == "" {
		return
	}
	if _, ok := e.boundCutsceneAnimationClip(); ok {
		return
	}
	doc := e.effectiveCutsceneDoc()
	if doc != nil && doc.EffectiveKind() == cutscene.KindTimeline {
		foundTrack, foundClip, matches := -1, -1, 0
		for ti, tr := range doc.Tracks {
			if tr.Kind != cutscene.TrackAnimation {
				continue
			}
			for ci, cl := range tr.Clips {
				if cleanCutsceneAnimPath(cl.Animation) == e.cutscene.fcurveAnimPath {
					foundTrack, foundClip = ti, ci
					matches++
				}
			}
		}
		if matches == 1 {
			e.cutscene.fcurveTrackIdx = foundTrack
			e.cutscene.fcurveClipIdx = foundClip
			return
		}
	}
	e.cutscene.fcurveTrackIdx = -1
	e.cutscene.fcurveClipIdx = -1
	e.cutscene.fcurveAnimPath = ""
	if e.cutscene.viewMode == AnimationViewFCurve {
		e.cutscene.viewMode = AnimationViewDopeSheet
	}
}

// CutsceneClipLocalTime maps the cutscene timeline playhead into the bound animation clip's local time.
func (e *Editor) CutsceneClipLocalTime() time.Duration {
	if e == nil || e.clip == nil {
		return 0
	}
	cl, ok := e.boundCutsceneAnimationClip()
	if !ok {
		return e.ClipTime()
	}
	rel := e.CutsceneTime() - time.Duration(cl.Start)
	if rel < 0 {
		rel = 0
	}
	speed := 1.0
	if cl.Speed != nil && *cl.Speed > 0 {
		speed = float64(*cl.Speed)
	}
	local := time.Duration(float64(rel)*speed) + time.Duration(cl.ClipOffset)
	clipLen := animclip.Seconds(e.clip.Length)
	if clipLen <= 0 {
		return 0
	}
	if cl.Loop && local > clipLen {
		local %= clipLen
	}
	return clampDuration(local, clipLen)
}

// SeekCutsceneFromClipTime maps a local time in the bound cutscene animation clip back to the cutscene playhead.
func (e *Editor) SeekCutsceneFromClipTime(localTime time.Duration) {
	if e == nil {
		return
	}
	cl, ok := e.boundCutsceneAnimationClip()
	if !ok {
		e.SeekClip(localTime)
		return
	}
	speed := 1.0
	if cl.Speed != nil && *cl.Speed > 0 {
		speed = float64(*cl.Speed)
	}
	delta := localTime - time.Duration(cl.ClipOffset)
	if delta < 0 {
		delta = 0
	}
	cutTime := time.Duration(cl.Start) + time.Duration(float64(delta)/speed)
	e.SeekCutscene(cutTime)
	e.SeekClip(localTime)
}

// cutsceneClipOverlayFS serves the live in-memory edited animation clip at overlayPath on top of base FS so cutscene previews immediately reflect F-Curve Bezier handle edits before saving to disk.
type cutsceneClipOverlayFS struct {
	base        fs.FS
	overlayPath string
	data        []byte
}

func (f cutsceneClipOverlayFS) Open(name string) (fs.File, error) {
	cleaned := cleanCutsceneAnimPath(name)
	if cleaned != "" && cleaned == f.overlayPath {
		return &fcurveOverlayMemFile{name: path.Base(cleaned), r: bytes.NewReader(f.data), size: int64(len(f.data))}, nil
	}
	if f.base != nil {
		return f.base.Open(name)
	}
	return nil, fs.ErrNotExist
}

type fcurveOverlayMemFile struct {
	name string
	r    *bytes.Reader
	size int64
}

func (f *fcurveOverlayMemFile) Stat() (fs.FileInfo, error) {
	return fcurveOverlayFileInfo{f.name, f.size}, nil
}
func (f *fcurveOverlayMemFile) Read(p []byte) (int, error) { return f.r.Read(p) }
func (f *fcurveOverlayMemFile) Close() error               { return nil }

type fcurveOverlayFileInfo struct {
	name string
	size int64
}

func (fi fcurveOverlayFileInfo) Name() string       { return fi.name }
func (fi fcurveOverlayFileInfo) Size() int64        { return fi.size }
func (fi fcurveOverlayFileInfo) Mode() fs.FileMode  { return 0o444 }
func (fi fcurveOverlayFileInfo) ModTime() time.Time { return time.Time{} }
func (fi fcurveOverlayFileInfo) IsDir() bool        { return false }
func (fi fcurveOverlayFileInfo) Sys() any           { return nil }
