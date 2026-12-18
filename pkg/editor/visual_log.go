package editor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor/theme"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
)

// VisualLogEntitySummary summarizes one entity present in the editor's Visual Log panel.
type VisualLogEntitySummary struct {
	Entity   string              `json:"entity"`
	Entries  int                 `json:"entries"`
	Shapes   int                 `json:"shapes"`
	MaxLevel gamedebug.VLogLevel `json:"maxLevel,omitempty"`
}

type visualLogState struct {
	open           bool
	source         *gamedebug.VLog
	file           string
	entries        []gamedebug.VLogEntry
	shapes         []gamedebug.VLogShape
	search         string
	selectedEntity string
	category       string
	level          gamedebug.VLogLevel
	scrubStep      uint64
	scrubActive    bool
	minStep        uint64
	maxStep        uint64
	hasSteps       bool
	seq            uint64
}

// ReplayVLogPath returns the companion JSON Lines visual-log path alongside a .replay.yaml file.
func ReplayVLogPath(replayPath string) string {
	lower := strings.ToLower(replayPath)
	switch {
	case strings.HasSuffix(lower, ".replay.yaml"):
		return replayPath[:len(replayPath)-len(".replay.yaml")] + ".vlog.jsonl"
	case strings.HasSuffix(lower, ".replay.yml"):
		return replayPath[:len(replayPath)-len(".replay.yml")] + ".vlog.jsonl"
	default:
		return replayPath + ".vlog.jsonl"
	}
}

// PlayVLog returns the bounded gamedebug.VLog ring buffer attached to Play mode, lazily creating one with DefaultVLogCapacity if none is set.
func (e *Editor) PlayVLog() *gamedebug.VLog {
	if e == nil {
		return nil
	}
	if e.playVLog == nil {
		e.playVLog = gamedebug.NewVLog(gamedebug.DefaultVLogCapacity)
	}
	return e.playVLog
}

// SetPlayVLog attaches a custom gamedebug.VLog ring buffer to Play mode and refreshes the Visual Log panel from it.
func (e *Editor) SetPlayVLog(v *gamedebug.VLog) {
	if e == nil {
		return
	}
	e.playVLog = v
	e.LoadVisualLog(v)
}

// PlayLastVLogPath returns the project-relative path of the most recently saved companion .vlog.jsonl file, or empty.
func (e *Editor) PlayLastVLogPath() string {
	if e == nil {
		return ""
	}
	return e.playMarks.lastVLogPath
}

// VisualLogOpen reports whether the docked Visual Log panel is open.
func (e *Editor) VisualLogOpen() bool {
	if e == nil {
		return false
	}
	return e.visualLog.open
}

// SetVisualLogOpen opens or closes the docked Visual Log panel, refreshing from PlayVLog when opening with no loaded file.
func (e *Editor) SetVisualLogOpen(open bool) {
	if e == nil || e.visualLog.open == open {
		return
	}
	e.visualLog.open = open
	if open && len(e.visualLog.entries) == 0 && len(e.visualLog.shapes) == 0 && e.playVLog != nil {
		e.syncVisualLogFromSourceLocked(e.playVLog)
	}
	e.visualLog.seq++
	e.notify()
}

// LoadVisualLog snapshots entries and shapes from v into the Visual Log panel and keeps v as the live source for RefreshVisualLog.
func (e *Editor) LoadVisualLog(v *gamedebug.VLog) {
	if e == nil {
		return
	}
	e.visualLog.source = v
	e.visualLog.file = ""
	e.syncVisualLogFromSourceLocked(v)
	e.visualLog.seq++
	e.notify()
}

// RefreshVisualLog re-reads the attached gamedebug.VLog source (if any) into the Visual Log panel.
func (e *Editor) RefreshVisualLog() {
	if e == nil {
		return
	}
	src := e.visualLog.source
	if src == nil {
		src = e.playVLog
	}
	if src == nil {
		return
	}
	e.syncVisualLogFromSourceLocked(src)
	e.visualLog.seq++
	e.notify()
}

func (e *Editor) syncVisualLogFromSourceLocked(v *gamedebug.VLog) {
	if v == nil {
		e.visualLog.entries = nil
		e.visualLog.shapes = nil
		e.recomputeVisualLogBounds()
		return
	}
	e.visualLog.entries = v.Entries("", "", 0, 0)
	e.visualLog.shapes = v.Shapes("", 0, 0)
	e.recomputeVisualLogBounds()
}

// LoadVisualLogData loads explicit entries and shapes into the Visual Log panel (detaching any live source).
func (e *Editor) LoadVisualLogData(entries []gamedebug.VLogEntry, shapes []gamedebug.VLogShape) {
	if e == nil {
		return
	}
	e.visualLog.source = nil
	e.visualLog.file = ""
	e.visualLog.entries = cloneVLogEntries(entries)
	e.visualLog.shapes = cloneVLogShapes(shapes)
	e.recomputeVisualLogBounds()
	e.visualLog.seq++
	e.notify()
}

// LoadVisualLogFile reads a JSON Lines visual log file (written by gamedebug.VLog.WriteJSONL) into the Visual Log panel.
func (e *Editor) LoadVisualLogFile(path string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("editor: read visual log: %w", err)
	}
	entries, shapes, err := gamedebug.ReadVLog(bytes.NewReader(data))
	if err != nil {
		return err
	}
	e.visualLog.source = nil
	e.visualLog.file = path
	e.visualLog.entries = entries
	e.visualLog.shapes = shapes
	e.recomputeVisualLogBounds()
	e.visualLog.seq++
	e.notify()
	return nil
}

// SaveVisualLogFile writes the editor's currently loaded Visual Log records atomically to path as JSON Lines.
func (e *Editor) SaveVisualLogFile(path string) error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	if strings.TrimSpace(path) == "" {
		return errors.New("editor: visual log path is empty")
	}
	type headerLine struct {
		Format  string `json:"format"`
		Version int    `json:"version"`
	}
	type entryLine struct {
		Type string `json:"type"`
		gamedebug.VLogEntry
	}
	type shapeLine struct {
		Type string `json:"type"`
		gamedebug.VLogShape
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	if err := enc.Encode(headerLine{Format: gamedebug.VLogFormat, Version: gamedebug.VLogVersion}); err != nil {
		return err
	}
	for _, entry := range e.visualLog.entries {
		if entry.Level == "" {
			entry.Level = gamedebug.VLogInfo
		}
		if err := enc.Encode(entryLine{Type: "entry", VLogEntry: entry}); err != nil {
			return err
		}
	}
	for _, shape := range e.visualLog.shapes {
		if !isFiniteEditorVLogShape(shape) {
			continue
		}
		if err := enc.Encode(shapeLine{Type: "shape", VLogShape: shape}); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(path, buf.Bytes())
}

// RefreshRemoteVisualLog queries game_vlog_read over the connected remote MCP bridge and loads the returned entries and shapes.
func (e *Editor) RefreshRemoteVisualLog() error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	cs, ctx, err := e.remoteSession()
	if err != nil {
		return err
	}
	var res gamemcp.VLogReadResult
	if err := callRemoteToolJSON(ctx, cs, gamemcp.ToolVLogRead, map[string]any{}, &res); err != nil {
		return err
	}
	if !res.Configured {
		return errors.New("editor: remote game has no visual log configured")
	}
	e.LoadVisualLogData(res.Entries, res.Shapes)
	return nil
}

// VisualLogFile returns the file path of the currently loaded visual log, or empty if populated live.
func (e *Editor) VisualLogFile() string {
	if e == nil {
		return ""
	}
	return e.visualLog.file
}

// VisualLogSearch returns the entity list search filter text.
func (e *Editor) VisualLogSearch() string {
	if e == nil {
		return ""
	}
	return e.visualLog.search
}

// SetVisualLogSearch updates the entity list search filter text.
func (e *Editor) SetVisualLogSearch(query string) {
	if e == nil || e.visualLog.search == query {
		return
	}
	e.visualLog.search = query
	e.visualLog.seq++
	e.notify()
}

// VisualLogEntity returns the currently selected entity filter (empty matches all entities).
func (e *Editor) VisualLogEntity() string {
	if e == nil {
		return ""
	}
	return e.visualLog.selectedEntity
}

// SetVisualLogEntity sets the selected entity filter (empty matches all entities).
func (e *Editor) SetVisualLogEntity(entity string) {
	if e == nil || e.visualLog.selectedEntity == entity {
		return
	}
	e.visualLog.selectedEntity = entity
	e.visualLog.seq++
	e.notify()
}

// VisualLogCategory returns the active category filter (empty matches all categories).
func (e *Editor) VisualLogCategory() string {
	if e == nil {
		return ""
	}
	return e.visualLog.category
}

// SetVisualLogCategory sets the active category filter (empty matches all categories).
func (e *Editor) SetVisualLogCategory(category string) {
	if e == nil || e.visualLog.category == category {
		return
	}
	e.visualLog.category = category
	e.visualLog.seq++
	e.notify()
}

// VisualLogLevel returns the active severity level filter (empty matches all levels).
func (e *Editor) VisualLogLevel() gamedebug.VLogLevel {
	if e == nil {
		return ""
	}
	return e.visualLog.level
}

// SetVisualLogLevel sets the active severity level filter (empty matches all levels).
func (e *Editor) SetVisualLogLevel(level gamedebug.VLogLevel) {
	if e == nil || e.visualLog.level == level {
		return
	}
	e.visualLog.level = level
	e.visualLog.seq++
	e.notify()
}

// VisualLogStep returns the currently scrubbed fixed step in the Visual Log timeline.
func (e *Editor) VisualLogStep() uint64 {
	if e == nil {
		return 0
	}
	return e.visualLog.scrubStep
}

// VisualLogScrubActive reports whether timeline scrubbing is currently active.
func (e *Editor) VisualLogScrubActive() bool {
	if e == nil {
		return false
	}
	return e.visualLog.scrubActive && e.visualLog.hasSteps
}

// VisualLogStepRange returns the inclusive minimum and maximum fixed step present in the loaded Visual Log.
func (e *Editor) VisualLogStepRange() (minStep, maxStep uint64, ok bool) {
	if e == nil || !e.visualLog.hasSteps {
		return 0, 0, false
	}
	return e.visualLog.minStep, e.visualLog.maxStep, true
}

// SetVisualLogStep scrubs the Visual Log timeline to step (clamped to the loaded step range when non-empty) and redraws recorded shapes for that step over the viewport.
func (e *Editor) SetVisualLogStep(step uint64) {
	if e == nil {
		return
	}
	if !e.visualLog.hasSteps {
		e.visualLog.scrubStep = 0
		e.visualLog.scrubActive = false
		e.visualLog.seq++
		e.notify()
		return
	}
	if step < e.visualLog.minStep {
		step = e.visualLog.minStep
	}
	if step > e.visualLog.maxStep {
		step = e.visualLog.maxStep
	}
	e.visualLog.scrubStep = step
	e.visualLog.scrubActive = true
	e.visualLog.seq++
	e.notify()
}

// StepVisualLog moves the Visual Log scrub step backward or forward by delta within the loaded step range.
func (e *Editor) StepVisualLog(delta int64) {
	if e == nil || !e.visualLog.hasSteps {
		return
	}
	cur := e.visualLog.scrubStep
	var next uint64
	if delta < 0 {
		sub := uint64(-(delta + 1)) + 1
		if sub >= cur || cur-sub < e.visualLog.minStep {
			next = e.visualLog.minStep
		} else {
			next = cur - sub
		}
	} else {
		add := uint64(delta)
		if add >= e.visualLog.maxStep-cur {
			next = e.visualLog.maxStep
		} else {
			next = cur + add
		}
	}
	e.SetVisualLogStep(next)
}

func (e *Editor) recomputeVisualLogBounds() {
	var minS, maxS uint64
	has := false
	update := func(s uint64) {
		if !has {
			minS, maxS, has = s, s, true
			return
		}
		if s < minS {
			minS = s
		}
		if s > maxS {
			maxS = s
		}
	}
	for _, entry := range e.visualLog.entries {
		update(entry.Step)
	}
	for _, shape := range e.visualLog.shapes {
		update(shape.Step)
	}
	e.visualLog.minStep = minS
	e.visualLog.maxStep = maxS
	e.visualLog.hasSteps = has
	if !has {
		e.visualLog.scrubStep = 0
		e.visualLog.scrubActive = false
		return
	}
	if !e.visualLog.scrubActive || e.visualLog.scrubStep < minS || e.visualLog.scrubStep > maxS {
		e.visualLog.scrubStep = maxS
	}
	e.visualLog.scrubActive = true
}

// VisualLogEntities returns sorted entity summaries matching the current search query.
func (e *Editor) VisualLogEntities() []VisualLogEntitySummary {
	if e == nil {
		return nil
	}
	query := strings.ToLower(strings.TrimSpace(e.visualLog.search))
	byName := make(map[string]*VisualLogEntitySummary)
	for _, entry := range e.visualLog.entries {
		if entry.Entity == "" {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(entry.Entity), query) {
			continue
		}
		sum := byName[entry.Entity]
		if sum == nil {
			sum = &VisualLogEntitySummary{Entity: entry.Entity}
			byName[entry.Entity] = sum
		}
		sum.Entries++
		if vlogLevelRank(entry.Level) > vlogLevelRank(sum.MaxLevel) {
			sum.MaxLevel = entry.Level
		}
	}
	for _, shape := range e.visualLog.shapes {
		if shape.Entity == "" {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(shape.Entity), query) {
			continue
		}
		sum := byName[shape.Entity]
		if sum == nil {
			sum = &VisualLogEntitySummary{Entity: shape.Entity}
			byName[shape.Entity] = sum
		}
		sum.Shapes++
	}
	if len(byName) == 0 {
		return nil
	}
	out := make([]VisualLogEntitySummary, 0, len(byName))
	for _, sum := range byName {
		out = append(out, *sum)
	}
	slices.SortFunc(out, func(a, b VisualLogEntitySummary) int {
		return strings.Compare(a.Entity, b.Entity)
	})
	return out
}

// VisualLogCategories returns sorted distinct categories present in the loaded Visual Log.
func (e *Editor) VisualLogCategories() []string {
	if e == nil {
		return nil
	}
	seen := make(map[string]struct{})
	for _, entry := range e.visualLog.entries {
		if entry.Category != "" {
			seen[entry.Category] = struct{}{}
		}
	}
	for _, shape := range e.visualLog.shapes {
		if shape.Category != "" {
			seen[shape.Category] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for cat := range seen {
		out = append(out, cat)
	}
	slices.Sort(out)
	return out
}

// VisualLogQuery filters loaded Visual Log entries and shapes by entity, entity-name substring search, category, level, and inclusive fixed-step range (to == 0 means no upper bound).
func (e *Editor) VisualLogQuery(entity, search, category string, level gamedebug.VLogLevel, from, to uint64) ([]gamedebug.VLogEntry, []gamedebug.VLogShape) {
	if e == nil {
		return nil, nil
	}
	q := strings.ToLower(strings.TrimSpace(search))
	matchEntity := func(ent string) bool {
		if entity != "" && ent != entity {
			return false
		}
		if q != "" && !strings.Contains(strings.ToLower(ent), q) {
			return false
		}
		return true
	}
	inRange := func(step uint64) bool {
		return step >= from && (to == 0 || step <= to)
	}
	var entries []gamedebug.VLogEntry
	for _, entry := range e.visualLog.entries {
		if !matchEntity(entry.Entity) {
			continue
		}
		if category != "" && entry.Category != category {
			continue
		}
		if level != "" && entry.Level != level {
			continue
		}
		if !inRange(entry.Step) {
			continue
		}
		entries = append(entries, entry)
	}
	var shapes []gamedebug.VLogShape
	for _, shape := range e.visualLog.shapes {
		if !matchEntity(shape.Entity) {
			continue
		}
		if category != "" && shape.Category != "" && shape.Category != category {
			continue
		}
		if !inRange(shape.Step) {
			continue
		}
		shapes = append(shapes, shape)
	}
	return entries, shapes
}

// VisualLogVisibleEntries returns entries matching the panel's active entity, search, category, and level filters at the scrubbed step (or all steps if not scrubbing).
func (e *Editor) VisualLogVisibleEntries() []gamedebug.VLogEntry {
	if e == nil {
		return nil
	}
	var from, to uint64
	if e.visualLog.scrubActive && e.visualLog.hasSteps {
		from, to = e.visualLog.scrubStep, e.visualLog.scrubStep
	}
	entries, _ := e.VisualLogQuery(e.visualLog.selectedEntity, e.visualLog.search, e.visualLog.category, e.visualLog.level, from, to)
	return entries
}

// VisualLogShapesAtStep returns shapes recorded at step that match the panel's active entity, search, and category filters.
func (e *Editor) VisualLogShapesAtStep(step uint64) []gamedebug.VLogShape {
	if e == nil {
		return nil
	}
	_, shapes := e.VisualLogQuery(e.visualLog.selectedEntity, e.visualLog.search, e.visualLog.category, "", step, step)
	return shapes
}

// drawVisualLogOverlay2D draws recorded visual-log shapes for the scrubbed step over the 2D viewport using Spec palette tokens.
func (e *Editor) drawVisualLogOverlay2D(d *core.Drawing) {
	if e == nil || d == nil || !e.visualLog.hasSteps {
		return
	}
	if !e.visualLog.open && !e.visualLog.scrubActive {
		return
	}
	shapes := e.VisualLogShapesAtStep(e.visualLog.scrubStep)
	if len(shapes) == 0 {
		return
	}
	p := e.Palette(nil)
	var aff math2d.Affine
	if e.playing {
		aff = e.screenAffine()
	} else {
		aff = e.viewAffine()
	}
	scale := float32(math.Hypot(float64(aff.A), float64(aff.B)))
	if scale <= 1e-4 {
		scale = 1
	}
	lw := float32(2) / scale

	d.Save()
	applyAffine(d, aff)
	for _, sh := range shapes {
		col := visualLogShapeColor(p, sh)
		drawEditorVLogShape(d, p, sh, col, lw, scale)
	}
	d.Restore()

	// Draw a compact top-right Spec pill naming the scrubbed step and shape count.
	cw, _ := e.CanvasSize()
	if cw > 120 {
		label := e.T("visualLog.viewportPill",
			l10n.Param("step", fmt.Sprintf("%d", e.visualLog.scrubStep)),
			l10n.Param("count", fmt.Sprintf("%d", len(shapes))),
		)
		font := core.Font{Family: theme.FontFamilyMono, Size: 11, Weight: core.FontWeightSemibold}
		pillW := float32(len([]rune(label)))*7 + 20
		pillH := float32(22)
		px := cw - pillW - 12
		py := float32(12)
		d.Save().
			SetFillColor(p.PillBg).
			BeginPath().RoundRect(px, py, pillW, pillH, 6).Fill().
			SetStrokeColor(p.Accent.Edge).
			SetLineWidth(1).
			BeginPath().RoundRect(px, py, pillW, pillH, 6).Stroke().
			SetFillColor(p.TextPrimary).
			FillText(label, px+10, py+15, font).
			Restore()
	}
}

func visualLogShapeColor(p theme.Palette, sh gamedebug.VLogShape) core.Color {
	switch sh.Kind {
	case gamedebug.VLogShapePath:
		return p.Agent.Edge
	case gamedebug.VLogShapeArrow:
		return p.Added.Edge
	case gamedebug.VLogShapeCircle:
		return p.Warning.Edge
	case gamedebug.VLogShapeBox:
		return p.Changed.Edge
	case gamedebug.VLogShapeText:
		return p.TextPrimary
	default:
		return p.Accent.Edge
	}
}

func isFiniteEditorFloat32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func isFiniteEditorVLogShape(sh gamedebug.VLogShape) bool {
	if !isFiniteEditorFloat32(sh.Radius) {
		return false
	}
	for _, pt := range sh.Points {
		if !isFiniteEditorFloat32(pt[0]) || !isFiniteEditorFloat32(pt[1]) || !isFiniteEditorFloat32(pt[2]) {
			return false
		}
	}
	return true
}

func drawEditorVLogShape(d *core.Drawing, p theme.Palette, sh gamedebug.VLogShape, col core.Color, lw, scale float32) {
	if !isFiniteEditorVLogShape(sh) {
		return
	}
	switch sh.Kind {
	case gamedebug.VLogShapeLine:
		if len(sh.Points) < 2 {
			return
		}
		d.Save().SetStrokeColor(col).SetLineWidth(lw).
			BeginPath().MoveTo(sh.Points[0][0], sh.Points[0][1]).
			LineTo(sh.Points[1][0], sh.Points[1][1]).Stroke().Restore()
	case gamedebug.VLogShapeArrow:
		if len(sh.Points) < 2 {
			return
		}
		ax, ay := sh.Points[0][0], sh.Points[0][1]
		bx, by := sh.Points[1][0], sh.Points[1][1]
		dx, dy := bx-ax, by-ay
		dist := float32(math.Hypot(float64(dx), float64(dy)))
		d.Save().SetStrokeColor(col).SetLineWidth(lw).
			BeginPath().MoveTo(ax, ay).LineTo(bx, by)
		if dist > 1e-4 {
			head := min(dist*0.3, 10/scale)
			ux, uy := dx/dist, dy/dist
			px, py := -uy, ux
			d.MoveTo(bx-ux*head+px*head*0.5, by-uy*head+py*head*0.5).
				LineTo(bx, by).
				LineTo(bx-ux*head-px*head*0.5, by-uy*head-py*head*0.5)
		}
		d.Stroke().Restore()
	case gamedebug.VLogShapeCircle:
		if len(sh.Points) == 0 {
			return
		}
		r := sh.Radius
		if r <= 0 && len(sh.Points) >= 2 {
			r = float32(math.Hypot(float64(sh.Points[1][0]-sh.Points[0][0]), float64(sh.Points[1][1]-sh.Points[0][1])))
		}
		if r <= 0 {
			r = 12 / scale
		}
		d.Save().SetStrokeColor(col).SetLineWidth(lw).
			BeginPath().Arc(sh.Points[0][0], sh.Points[0][1], r, 0, 2*math.Pi, false).Stroke().Restore()
	case gamedebug.VLogShapeBox:
		if len(sh.Points) < 2 {
			return
		}
		minX := min(sh.Points[0][0], sh.Points[1][0])
		minY := min(sh.Points[0][1], sh.Points[1][1])
		w := max(sh.Points[0][0], sh.Points[1][0]) - minX
		h := max(sh.Points[0][1], sh.Points[1][1]) - minY
		if w <= 0 || h <= 0 {
			return
		}
		d.Save().SetStrokeColor(col).SetLineWidth(lw).
			StrokeRect(minX, minY, w, h).Restore()
	case gamedebug.VLogShapePath:
		if len(sh.Points) == 0 {
			return
		}
		d.Save().SetStrokeColor(col).SetLineWidth(lw).BeginPath()
		d.MoveTo(sh.Points[0][0], sh.Points[0][1])
		for _, pt := range sh.Points[1:] {
			d.LineTo(pt[0], pt[1])
		}
		d.Stroke()
		dotR := 3.5 / scale
		d.SetFillColor(col)
		for _, pt := range sh.Points {
			d.BeginPath().Arc(pt[0], pt[1], dotR, 0, 2*math.Pi, false).Fill()
		}
		d.Restore()
	case gamedebug.VLogShapeText:
		if len(sh.Points) == 0 || sh.Text == "" {
			return
		}
		x, y := sh.Points[0][0], sh.Points[0][1]
		font := core.Font{Family: theme.FontFamilyMono, Size: core.Points(11 / scale)}
		padX := 5 / scale
		padY := 3 / scale
		boxW := float32(len([]rune(sh.Text)))*(6.5/scale) + padX*2
		boxH := 16 / scale
		d.Save().
			SetFillColor(p.PillBg).
			BeginPath().RoundRect(x-padX, y-boxH+padY, boxW, boxH, 4/scale).Fill().
			SetStrokeColor(p.Accent.Edge).
			SetLineWidth(1/scale).
			BeginPath().RoundRect(x-padX, y-boxH+padY, boxW, boxH, 4/scale).Stroke().
			SetFillColor(col).
			FillText(sh.Text, x, y, font).
			Restore()
	default:
		if len(sh.Points) == 0 {
			return
		}
		r := 5 / scale
		d.Save().SetStrokeColor(col).SetLineWidth(lw)
		for _, pt := range sh.Points {
			d.BeginPath().MoveTo(pt[0]-r, pt[1]).LineTo(pt[0]+r, pt[1]).
				MoveTo(pt[0], pt[1]-r).LineTo(pt[0], pt[1]+r).Stroke()
		}
		d.Restore()
	}
}

func vlogLevelRank(level gamedebug.VLogLevel) int {
	switch level {
	case gamedebug.VLogError:
		return 3
	case gamedebug.VLogWarn:
		return 2
	case gamedebug.VLogInfo:
		return 1
	default:
		return 0
	}
}

func cloneVLogEntries(src []gamedebug.VLogEntry) []gamedebug.VLogEntry {
	if len(src) == 0 {
		return nil
	}
	dst := make([]gamedebug.VLogEntry, len(src))
	for i, e := range src {
		e.Fields = slices.Clone(e.Fields)
		dst[i] = e
	}
	return dst
}

func cloneVLogShapes(src []gamedebug.VLogShape) []gamedebug.VLogShape {
	if len(src) == 0 {
		return nil
	}
	dst := make([]gamedebug.VLogShape, len(src))
	for i, s := range src {
		s.Points = slices.Clone(s.Points)
		dst[i] = s
	}
	return dst
}
