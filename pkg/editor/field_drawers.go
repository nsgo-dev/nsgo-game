package editor

import (
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

type fieldDrawerLookupStatus uint8

const (
	fieldDrawerOK fieldDrawerLookupStatus = iota
	fieldDrawerUnknown
	fieldDrawerKindMismatch
)

type fieldDrawerProblemKey struct {
	owner string
	field string
	hint  string
}

type fieldDrawerProblemEntry struct {
	key     fieldDrawerProblemKey
	kind    sceneformat.FieldKind
	status  fieldDrawerLookupStatus
	problem assetcheck.Problem
}

type fieldDrawerCallOpts struct {
	testID      string
	label       string
	objectID    string
	component   string
	handlerName string
	field       sceneformat.Field
	disabled    func() bool
	get         func() any
	set         func(any)
	commitLive  bool
}

func (f FieldRef) controlTestID() string {
	if f.testID != "" {
		return f.testID
	}
	if f.Component != "" {
		return "inspector-comp-" + f.Component + "-" + f.Field.Name
	}
	return f.Field.Name
}

func (f FieldRef) controlLabel() string {
	if f.label != "" {
		return f.label
	}
	if f.Component != "" {
		return f.Component + "." + f.Field.Name
	}
	return f.Field.Name
}

func parseEditorHint(hint string) (name, arg string) {
	name, arg, _ = strings.Cut(hint, ":")
	return name, arg
}

var builtinFieldDrawers = []FieldDrawer{
	{
		Name:  "multiline",
		Kinds: []sceneformat.FieldKind{sceneformat.FieldString},
		View:  multilineFieldDrawer,
	},
	{
		Name:  "color",
		Kinds: []sceneformat.FieldKind{sceneformat.FieldString, sceneformat.FieldColor},
		View:  colorFieldDrawer,
	},
	{
		Name:  "angle",
		Kinds: []sceneformat.FieldKind{sceneformat.FieldFloat, sceneformat.FieldInt},
		View:  angleFieldDrawer,
	},
	{
		Name:  "asset",
		Kinds: []sceneformat.FieldKind{sceneformat.FieldString, sceneformat.FieldScene, sceneformat.FieldResource},
		View:  assetFieldDrawer,
	},
	{
		Name:  "object",
		Kinds: []sceneformat.FieldKind{sceneformat.FieldString, sceneformat.FieldObject},
		View:  objectFieldDrawer,
	},
}

func (e *Editor) hasRegisteredFieldDrawerName(name string) bool {
	for i := range builtinFieldDrawers {
		if builtinFieldDrawers[i].Name == name {
			return true
		}
	}
	if e == nil {
		return false
	}
	for _, p := range e.plugins {
		for i := range p.FieldDrawers {
			if p.FieldDrawers[i].Name == name {
				return true
			}
		}
	}
	return false
}

func (e *Editor) findFieldDrawerByName(name string) (*FieldDrawer, string) {
	for i := range builtinFieldDrawers {
		if builtinFieldDrawers[i].Name == name {
			return &builtinFieldDrawers[i], "builtin"
		}
	}
	if e == nil {
		return nil, ""
	}
	for _, p := range e.activePlugins() {
		for i := range p.FieldDrawers {
			if p.FieldDrawers[i].Name == name {
				return &p.FieldDrawers[i], p.Name
			}
		}
	}
	return nil, ""
}

func (e *Editor) lookupFieldDrawer(hint string, kind sceneformat.FieldKind) (*FieldDrawer, string, string, fieldDrawerLookupStatus) {
	name, arg := parseEditorHint(hint)
	if name == "" {
		return nil, "", arg, fieldDrawerUnknown
	}
	drawer, owner := e.findFieldDrawerByName(name)
	if drawer == nil {
		return nil, "", arg, fieldDrawerUnknown
	}
	if !slices.Contains(drawer.Kinds, kind) {
		return drawer, owner, arg, fieldDrawerKindMismatch
	}
	return drawer, owner, arg, fieldDrawerOK
}

// fieldDrawerSchemaTag encodes the resolved drawer owner and lookup status for schema keys so toggling a plugin between active, unknown, and kind-mismatched remounts the row.
func (e *Editor) fieldDrawerSchemaTag(hint string, kind sceneformat.FieldKind) string {
	_, owner, _, st := e.lookupFieldDrawer(hint, kind)
	switch st {
	case fieldDrawerOK:
		return owner + "\x00" + hint
	case fieldDrawerKindMismatch:
		return "fallback:mismatch\x00" + owner + "\x00" + hint
	default:
		return "fallback:unknown\x00" + hint
	}
}

// defaultFieldDrawerHint returns the built-in drawer hint used automatically when a typed
// reference or color field does not specify an explicit Field.Editor override.
func defaultFieldDrawerHint(f sceneformat.Field) string {
	switch f.Kind {
	case sceneformat.FieldObject:
		return "object"
	case sceneformat.FieldScene:
		return "asset:.scene.yaml,.scene.yml"
	case sceneformat.FieldResource:
		if exts := resourceKindExtensions(f.ResourceKind); exts != "" {
			return "asset:" + exts
		}
		return "asset"
	case sceneformat.FieldColor:
		return "color"
	default:
		return ""
	}
}

func resourceKindExtensions(kind string) string {
	switch kind {
	case "material":
		return ".material.yaml,.material.yml"
	case "curve":
		return ".curve.yaml,.curve.yml"
	case "gradient":
		return ".gradient.yaml,.gradient.yml"
	case "animation":
		return ".animation.yaml,.animation.yml"
	case "theme":
		return ".theme.yaml,.theme.yml"
	case "busLayout":
		return ".buslayout.yaml,.buslayout.yml"
	case "physicsMaterial":
		return ".physicsmaterial.yaml,.physicsmaterial.yml"
	case "animgraph":
		return ".animgraph.yaml,.animgraph.yml"
	case "bt", "behaviorTree":
		return ".bt.yaml,.bt.yml"
	case "dialogue", "yarn":
		return ".yarn"
	case "sound":
		return ".sound.yaml,.sound.yml"
	case "music":
		return ".music.yaml,.music.yml"
	case "labelStyle":
		return ".labelstyle.yaml,.labelstyle.yml"
	case "soundBlend":
		return ".soundblend.yaml,.soundblend.yml"
	case "image":
		return ".png,.jpg,.jpeg,.gif,.webp,.hdr"
	case "atlas":
		return ".json"
	case "particles":
		return ".particles.yaml,.particles.yml"
	case "effect":
		return ".effect.yaml,.effect.yml"
	case "model":
		return ".gltf,.glb,.obj,.stl"
	case "tileset":
		return ".tileset.yaml,.tileset.yml"
	case "tilemap":
		return ".tmj,.tmx,.ldtk"
	case "states":
		return ".states.yaml,.states.yml"
	case "screen":
		return ".screen.yaml,.screen.yml"
	case "cutscene":
		return ".cutscene.yaml,.cutscene.yml"
	case "skeleton":
		return ".skel.yaml,.skel.yml"
	case "gridmap":
		return ".gridmap.yaml,.gridmap.yml"
	case "terrain":
		return ".terrain.yaml,.terrain.yml"
	case "foliage":
		return ".foliage.yaml,.foliage.yml"
	default:
		return ""
	}
}

// fieldDrawerControl resolves opts.field.Editor against built-in and active plugin drawers, or falls back to the built-in typed drawer for FieldObject, FieldScene, FieldResource and FieldColor when Field.Editor is empty.
// When a matching drawer accepts opts.field.Kind, it renders and returns it with true.
// When opts.field.Editor is unknown or mismatches the field kind, it records a deduplicated
// problem for the Problems panel and returns (nil, false) so the caller falls back to the default control.
func (e *Editor) fieldDrawerControl(cx *core.Scope, rev *core.Signal[uint64], opts fieldDrawerCallOpts) (core.Node, bool) {
	hint := opts.field.Editor
	explicit := hint != ""
	if !explicit {
		hint = defaultFieldDrawerHint(opts.field)
		if hint == "" {
			return nil, false
		}
	}
	drawer, _, arg, status := e.lookupFieldDrawer(hint, opts.field.Kind)
	if status != fieldDrawerOK {
		if explicit {
			e.recordFieldDrawerProblem(cx, opts, drawer, status)
		}
		return nil, false
	}
	disabled := opts.disabled
	if disabled == nil {
		disabled = func() bool { return false }
	}
	ref := FieldRef{
		ObjectID:   opts.objectID,
		Component:  opts.component,
		Field:      opts.field,
		Arg:        arg,
		Disabled:   disabled,
		Get:        opts.get,
		Set:        opts.set,
		testID:     opts.testID,
		label:      opts.label,
		commitLive: opts.commitLive,
	}
	var node core.Node
	if cx != nil {
		cx.Untrack(func() {
			node = drawer.View(cx, e, rev, ref)
		})
	} else {
		node = drawer.View(cx, e, rev, ref)
	}
	if node == nil {
		return nil, false
	}
	return node, true
}

func (e *Editor) drawerProblemFile(fallback string) string {
	if e != nil && e.ScenePath != "" {
		if e.ProjectPath != "" && filepath.IsAbs(e.ScenePath) {
			if rel, err := filepath.Rel(filepath.Dir(e.ProjectPath), e.ScenePath); err == nil && !strings.HasPrefix(rel, "..") {
				return filepath.ToSlash(rel)
			}
		}
		return filepath.ToSlash(e.ScenePath)
	}
	if e != nil && e.Project != nil && e.ProjectPath != "" {
		return project.FileName
	}
	if fallback != "" {
		return fallback
	}
	return "inspector"
}

func formatFieldKinds(kinds []sceneformat.FieldKind) string {
	parts := make([]string, len(kinds))
	for i, k := range kinds {
		parts[i] = k.String()
	}
	return strings.Join(parts, ", ")
}

func (e *Editor) recordFieldDrawerProblem(cx *core.Scope, opts fieldDrawerCallOpts, drawer *FieldDrawer, status fieldDrawerLookupStatus) {
	if e == nil {
		return
	}
	ownerKey := opts.component
	subject := fmt.Sprintf("component %q field %q", opts.component, opts.field.Name)
	if opts.handlerName != "" {
		ownerKey = "handler:" + opts.handlerName
		subject = fmt.Sprintf("handler %q param %q", opts.handlerName, opts.field.Name)
	}
	key := fieldDrawerProblemKey{
		owner: ownerKey,
		field: opts.field.Name,
		hint:  opts.field.Editor,
	}

	e.problems.mu.Lock()
	if _, seen := e.problems.drawerProblemKeys[key]; seen {
		e.problems.mu.Unlock()
		return
	}
	var msg string
	switch status {
	case fieldDrawerKindMismatch:
		drawerName, _ := parseEditorHint(opts.field.Editor)
		msg = fmt.Sprintf("warning: %s: editor drawer %q does not support kind %s (supports %s; using default control)", subject, drawerName, opts.field.Kind, formatFieldKinds(drawer.Kinds))
	default:
		msg = fmt.Sprintf("warning: %s: unknown editor hint %q (using default control)", subject, opts.field.Editor)
	}
	prob := assetcheck.Problem{
		File:    e.drawerProblemFile(ownerKey),
		Message: msg,
	}
	if e.problems.drawerProblemKeys == nil {
		e.problems.drawerProblemKeys = make(map[fieldDrawerProblemKey]struct{})
	}
	e.problems.drawerProblemKeys[key] = struct{}{}
	e.problems.drawerProblemEntries = append(e.problems.drawerProblemEntries, fieldDrawerProblemEntry{
		key:     key,
		kind:    opts.field.Kind,
		status:  status,
		problem: prob,
	})
	e.problems.drawerProblems = append(e.problems.drawerProblems, prob)
	e.recomputeVisibleProblemsLocked()
	e.problems.version++
	scope := e.problems.scope
	e.problems.mu.Unlock()

	if cx != nil {
		cx.Post(func() { e.notify() })
	} else if scope != nil {
		scope.Post(func() { e.notify() })
	}
}

func (e *Editor) clearDrawerProblems() {
	if e == nil {
		return
	}
	e.problems.mu.Lock()
	if len(e.problems.drawerProblems) == 0 && len(e.problems.drawerProblemKeys) == 0 {
		e.problems.mu.Unlock()
		return
	}
	e.problems.drawerProblems = nil
	e.problems.drawerProblemEntries = nil
	e.problems.drawerProblemKeys = nil
	e.recomputeVisibleProblemsLocked()
	e.problems.version++
	e.problems.mu.Unlock()
}

// pruneResolvedDrawerProblems drops any recorded drawer hint warning whose drawer now resolves or whose lookup status changed (for example unknown -> kind mismatch when a plugin is enabled).
func (e *Editor) pruneResolvedDrawerProblems() {
	if e == nil {
		return
	}
	e.problems.mu.Lock()
	defer e.problems.mu.Unlock()
	if len(e.problems.drawerProblemEntries) == 0 {
		return
	}
	var keptEntries []fieldDrawerProblemEntry
	var keptProblems []assetcheck.Problem
	keptKeys := make(map[fieldDrawerProblemKey]struct{}, len(e.problems.drawerProblemEntries))
	changed := false
	for _, entry := range e.problems.drawerProblemEntries {
		if _, _, _, status := e.lookupFieldDrawer(entry.key.hint, entry.kind); status == fieldDrawerOK || status != entry.status {
			changed = true
			continue
		}
		keptEntries = append(keptEntries, entry)
		keptProblems = append(keptProblems, entry.problem)
		keptKeys[entry.key] = struct{}{}
	}
	if !changed {
		return
	}
	e.problems.drawerProblemEntries = keptEntries
	e.problems.drawerProblems = keptProblems
	if len(keptKeys) == 0 {
		e.problems.drawerProblemKeys = nil
	} else {
		e.problems.drawerProblemKeys = keptKeys
	}
	e.recomputeVisibleProblemsLocked()
	e.problems.version++
}

// --- Built-in field drawers ---

func multilineFieldDrawer(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], f FieldRef) core.Node {
	testID := f.controlTestID()
	label := f.controlLabel()
	minH := core.Points(68)
	if f.Arg != "" {
		if rows, err := strconv.Atoi(f.Arg); err == nil && rows > 0 {
			minH = min(core.Points(240), max(core.Points(48), core.Points(rows)*20+12))
		}
	}
	current := func() string {
		s, _ := f.Get().(string)
		return s
	}
	if f.commitLive {
		return specInputField(cx, ed, ui.Input{
			TestID:    testID,
			Label:     label,
			Multiline: true,
			Disabled:  f.Disabled,
			Style:     core.Style{Width: core.Pct(100), MinHeight: core.Pt(minH)},
			Value:     current,
			OnChange: func(text string) {
				if f.Disabled() {
					return
				}
				f.Set(text)
			},
		})
	}
	draft := core.NewSignal(cx, current())
	dirty := core.NewSignal(cx, false)
	synced := core.NewMemo(cx, func() string {
		_ = rev.Get()
		return current()
	})
	cx.Effect(func() {
		cur := synced.Get()
		cx.Untrack(func() {
			draft.Set(cur)
			dirty.Set(false)
		})
	})
	commit := func(text string) {
		dirty.Set(false)
		if f.Disabled() {
			draft.Set(current())
			return
		}
		draft.Set(text)
		if text == current() {
			return
		}
		f.Set(text)
	}
	return specInputField(cx, ed, ui.Input{
		TestID:    testID,
		Label:     label,
		Multiline: true,
		Disabled:  f.Disabled,
		Style:     core.Style{Width: core.Pct(100), MinHeight: core.Pt(minH)},
		Value: func() string {
			_ = rev.Get()
			if dirty.Get() {
				return draft.Get()
			}
			return current()
		},
		OnFocus: func() {
			if !dirty.Get() {
				draft.Set(current())
			}
		},
		OnChange: func(text string) {
			draft.Set(text)
			dirty.Set(true)
		},
		OnSubmit: func(text string) {
			commit(text)
		},
		OnBlur: func() {
			if dirty.Get() {
				commit(draft.Get())
			}
		},
	})
}

func colorFieldDrawer(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], f FieldRef) core.Node {
	testID := f.controlTestID()
	label := f.controlLabel()
	current := func() string {
		s, _ := f.Get().(string)
		return s
	}
	pickerOpen := core.NewSignal(cx, false)
	pendingColor := core.NewSignal(cx, "")
	draft := core.NewSignal(cx, current())
	dirty := core.NewSignal(cx, false)
	synced := core.NewMemo(cx, func() string {
		_ = rev.Get()
		return current()
	})
	cx.Effect(func() {
		cur := synced.Get()
		cx.Untrack(func() {
			draft.Set(cur)
			dirty.Set(false)
		})
	})

	commitText := func(raw string) {
		dirty.Set(false)
		if f.Disabled() {
			draft.Set(current())
			return
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed != "" {
			if _, err := csscolor.Parse(trimmed); err != nil {
				ed.Report(fmt.Errorf("%s", ed.T("fieldDrawer.invalidColor", l10n.Param("value", trimmed))))
				draft.Set(current())
				return
			}
		}
		draft.Set(trimmed)
		if trimmed == current() {
			return
		}
		f.Set(trimmed)
	}

	well := ui.ColorWell{
		TestID: testID + "-well",
		Label:  ed.T("fieldDrawer.colorPicker", l10n.Param("field", label)),
		Value: func() core.Color {
			_ = rev.Get()
			raw := pendingColor.Get()
			if raw == "" {
				raw = current()
			}
			if raw != "" {
				if c, err := csscolor.Parse(raw); err == nil {
					return c
				}
			}
			return core.Transparent
		},
		Open: func() bool {
			return !f.Disabled() && pickerOpen.Get()
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if f.Disabled() {
				pendingColor.Set("")
				pickerOpen.Set(false)
				return
			}
			if !open {
				if pending := pendingColor.Get(); pending != "" {
					pendingColor.Set("")
					f.Set(pending)
				}
			}
			pickerOpen.Set(open)
		},
		Picker: ui.ColorPicker{
			TestID:   testID + "-picker",
			Format:   base.ColorFormatHex,
			NoAlpha:  f.Arg == "noalpha" || f.Arg == "rgb",
			Disabled: f.Disabled,
			OnChange: func(_ core.Color, formatted string) {
				if f.Disabled() {
					return
				}
				pendingColor.Set(formatted)
			},
			OnChangeEnd: func(_ core.Color, formatted string) {
				pendingColor.Set("")
				if f.Disabled() {
					return
				}
				f.Set(formatted)
			},
		},
	}

	input := specInputField(cx, ed, ui.Input{
		TestID:      testID,
		Label:       label,
		Placeholder: ed.T("fieldDrawer.colorPlaceholder"),
		Disabled:    f.Disabled,
		Value: func() string {
			_ = rev.Get()
			if dirty.Get() {
				return draft.Get()
			}
			return current()
		},
		OnFocus: func() {
			if !dirty.Get() {
				draft.Set(current())
			}
		},
		OnChange: func(text string) {
			draft.Set(text)
			dirty.Set(true)
			if f.commitLive && !f.Disabled() {
				trimmed := strings.TrimSpace(text)
				if trimmed == text {
					if trimmed == "" {
						f.Set("")
					} else if _, err := csscolor.Parse(trimmed); err == nil {
						f.Set(trimmed)
					}
				}
			}
		},
		OnSubmit: func(text string) {
			draft.Set(text)
			commitText(text)
		},
		OnBlur: func() {
			if dirty.Get() {
				commitText(draft.Get())
			}
		},
	})

	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        6,
		},
		Children: []core.Node{
			well,
			core.View{
				Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Children: []core.Node{input},
			},
		},
	}
}

func angleFieldDrawer(cx *core.Scope, ed *Editor, rev *core.Signal[uint64], f FieldRef) core.Node {
	testID := f.controlTestID()
	label := f.controlLabel()
	isInt := f.Field.Kind == sceneformat.FieldInt
	isRad := !isInt && f.Arg == "rad"

	toDeg := func(stored float64) float64 {
		if isRad {
			return stored * 180 / math.Pi
		}
		return stored
	}
	fromDeg := func(deg float64) float64 {
		if isRad {
			return deg * math.Pi / 180
		}
		return deg
	}
	clampStored := func(v float64) float64 {
		if f.Field.Min != nil && v < *f.Field.Min {
			v = *f.Field.Min
		}
		if f.Field.Max != nil && v > *f.Field.Max {
			v = *f.Field.Max
		}
		return v
	}

	var lo, hi float64
	if f.Field.Min != nil && f.Field.Max != nil && *f.Field.Max > *f.Field.Min {
		lo, hi = toDeg(*f.Field.Min), toDeg(*f.Field.Max)
	}
	step := float64(1)
	if f.Field.Step > 0 {
		step = toDeg(f.Field.Step)
	}

	currentDeg := func() float64 {
		_ = rev.Get()
		v, ok := anyToFloat64(f.Get())
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0
		}
		deg := toDeg(v)
		if math.IsNaN(deg) || math.IsInf(deg, 0) {
			return 0
		}
		return deg
	}

	spec := ed.Palette(cx)
	dial := core.Canvas{
		TestID: testID + "-dial",
		Style:  core.Style{Width: core.Pt(24), Height: core.Pt(24), FlexShrink: core.NoShrink},
		Draw: func(d *core.Drawing, sz core.Size) {
			pal := ed.Palette(cx)
			deg := currentDeg()
			rad := deg * math.Pi / 180
			cxPt := float32(sz.Width) / 2
			cyPt := float32(sz.Height) / 2
			r := min(cxPt, cyPt) - 2
			if r < 2 {
				return
			}
			d.SetStrokeColor(pal.LineRaised).SetLineWidth(1.5)
			d.BeginPath().Arc(cxPt, cyPt, r, 0, float32(2*math.Pi), false).Stroke()
			ex := cxPt + float32(math.Cos(rad))*(r-1.5)
			ey := cyPt + float32(math.Sin(rad))*(r-1.5)
			d.SetStrokeColor(pal.Accent.Fg).SetLineWidth(2).SetLineCap(core.CapRound)
			d.BeginPath().MoveTo(cxPt, cyPt).LineTo(ex, ey).Stroke()
			d.SetFillColor(pal.Accent.Fg).BeginPath().Arc(cxPt, cyPt, 2, 0, float32(2*math.Pi), false).Fill()
		},
	}

	num := ui.NumberInput{
		TestID: testID,
		Label:  label,
		Min:    lo,
		Max:    hi,
		Step:   step,
		Format: func(v float64) string {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return "0"
			}
			r := math.Round(v*1000) / 1000
			if r == 0 {
				r = 0
			}
			return strconv.FormatFloat(r, 'g', -1, 64)
		},
		Disabled: f.Disabled,
		Value:    currentDeg,
		OnChange: func(deg float64) {
			if f.Disabled() || math.IsNaN(deg) || math.IsInf(deg, 0) {
				return
			}
			stored := clampStored(fromDeg(deg))
			if math.IsNaN(stored) || math.IsInf(stored, 0) {
				return
			}
			if isInt {
				f.Set(int(math.Round(stored)))
				return
			}
			f.Set(stored)
		},
	}

	return core.View{
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        6,
		},
		Children: []core.Node{
			dial,
			core.View{
				Style:    core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
				Children: []core.Node{num},
			},
			core.Text{
				Content: "°",
				Style:   core.Style{FontSize: 12, Color: spec.TextMuted, FlexShrink: core.NoShrink},
			},
		},
	}
}

func parseAssetExtensions(arg string) []string {
	if arg == "" {
		return nil
	}
	var exts []string
	for part := range strings.SplitSeq(arg, ",") {
		p := strings.ToLower(strings.TrimSpace(part))
		if p == "" {
			continue
		}
		if !strings.HasPrefix(p, ".") {
			p = "." + p
		}
		exts = append(exts, p)
	}
	return exts
}

func assetFieldDrawer(_ *core.Scope, ed *Editor, rev *core.Signal[uint64], f FieldRef) core.Node {
	testID := f.controlTestID()
	label := f.controlLabel()
	exts := parseAssetExtensions(f.Arg)
	var filesKey string
	var cachedFiles []string

	current := func() string {
		s, _ := f.Get().(string)
		return s
	}

	return ui.Select[string]{
		TestID:      testID,
		Label:       label,
		Placeholder: ed.T("inspector.none"),
		Searchable:  true,
		Disabled:    f.Disabled,
		Style:       core.Style{Width: core.Pct(100)},
		OptionsFunc: func() []ui.Option[string] {
			_ = rev.Get()
			cur := current()
			if key := ed.ProjectPath + "\x00" + strconv.FormatUint(ed.filesRev, 10); key != filesKey {
				filesKey = key
				cachedFiles = nil
				if files, err := ed.ProjectFiles(); err == nil {
					for _, pf := range files {
						if pf.Dir {
							continue
						}
						if len(exts) > 0 {
							lower := strings.ToLower(pf.Path)
							matched := false
							for _, ext := range exts {
								if strings.HasSuffix(lower, ext) {
									matched = true
									break
								}
							}
							if !matched {
								continue
							}
						}
						cachedFiles = append(cachedFiles, pf.Path)
					}
				}
			}
			opts := make([]ui.Option[string], 0, len(cachedFiles)+1)
			listed := false
			for _, p := range cachedFiles {
				listed = listed || p == cur
				opts = append(opts, ui.Option[string]{Value: p, Label: p})
			}
			if cur != "" && !listed {
				opts = append([]ui.Option[string]{{Value: cur, Label: cur}}, opts...)
			}
			return opts
		},
		Value: current,
		OnChange: func(v string) {
			if f.Disabled() {
				return
			}
			f.Set(v)
		},
		OnClear: func() {
			if f.Disabled() {
				return
			}
			f.Set("")
		},
	}
}

func parseObjectComponentFilter(arg string) []string {
	if arg == "" {
		return nil
	}
	var comps []string
	for part := range strings.SplitSeq(arg, ",") {
		if p := strings.TrimSpace(part); p != "" {
			comps = append(comps, p)
		}
	}
	return comps
}

func objectFieldDrawer(_ *core.Scope, ed *Editor, rev *core.Signal[uint64], f FieldRef) core.Node {
	testID := f.controlTestID()
	label := f.controlLabel()
	compFilter := parseObjectComponentFilter(f.Arg)

	current := func() string {
		s, _ := f.Get().(string)
		return s
	}

	return ui.Select[string]{
		TestID:      testID,
		Label:       label,
		Placeholder: ed.T("inspector.none"),
		Searchable:  true,
		Disabled:    f.Disabled,
		Style:       core.Style{Width: core.Pct(100)},
		OptionsFunc: func() []ui.Option[string] {
			_ = rev.Get()
			cur := current()
			ids := ed.SceneObjectIDs()
			opts := make([]ui.Option[string], 0, len(ids)+1)
			listed := false
			for _, id := range ids {
				if len(compFilter) > 0 {
					obj, _ := ed.FindResolvedObject(id)
					if obj == nil {
						continue
					}
					matched := false
					for _, comp := range compFilter {
						if _, ok := obj.Components[comp]; ok {
							matched = true
							break
						}
					}
					if !matched {
						continue
					}
				}
				listed = listed || id == cur
				opts = append(opts, ui.Option[string]{Value: id, Label: id})
			}
			if cur != "" && !listed {
				opts = append([]ui.Option[string]{{Value: cur, Label: cur}}, opts...)
			}
			return opts
		},
		Value: current,
		OnChange: func(v string) {
			if f.Disabled() {
				return
			}
			f.Set(v)
		},
		OnClear: func() {
			if f.Disabled() {
				return
			}
			f.Set("")
		},
	}
}
