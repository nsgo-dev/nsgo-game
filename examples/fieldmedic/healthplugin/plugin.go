// Package healthplugin is Field Medic's scene editor plugin for its health component (package health): a Ward panel listing every patient's hit points with a button that heals them all in one undoable step, an inspector that edits a patient's hit points with a bar of what is left, and an Admit tool that places a new patient where the viewport is pressed. The game's own editor command (cmd/editor) registers it, and game.yaml turns it on under plugins:.
package healthplugin

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"maps"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/examples/fieldmedic/health"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"go.yaml.in/yaml/v3"
)

// Name is the plugin's name, which game.yaml lists under plugins: to turn it on.
const Name = "health"

// AdmitHP is the hit points of a patient the Admit tool places.
const AdmitHP = 5

// Plugin returns the health plugin, for Editor.RegisterPlugin.
func Plugin() editor.Plugin {
	return editor.Plugin{
		Name:   Name,
		Module: health.Module,
		API:    gameplugin.APIVersion,
		Panels: []editor.Panel{{
			ID:    "ward",
			Title: "Ward",
			Dock:  editor.DockRight,
			View:  wardPanel,
		}},
		FieldDrawers: []editor.FieldDrawer{{
			Name:  "health.bar",
			Kinds: []sceneformat.FieldKind{sceneformat.FieldInt},
			View:  hpBarDrawer,
		}},
		Tools: []editor.PluginTool{{
			ID:    "admit",
			Label: "Admit",
			Press: admit,
			Draw:  drawPatients,
		}},
		Commands: []editor.PluginCommand{{
			ID:          "heal_all",
			Label:       "Heal All",
			Description: "Set every patient's hit points to its max as one undoable step.",
			Action:      editor.AgentEdit,
			Enabled: func(ed *editor.Editor) bool {
				return !ed.Playing() && len(health.Objects(ed.Doc)) > 0
			},
			Run: HealAll,
		}},
		ContextActions: []editor.ContextAction{{
			ID:     "heal",
			Label:  "Heal",
			Target: editor.TargetObject,
			Action: editor.AgentEdit,
			Applies: func(ed *editor.Editor, t editor.ContextRef) bool {
				o, _ := ed.FindResolvedObject(t.ObjectID)
				if o == nil || o.Components == nil {
					return false
				}
				_, ok := o.Components[health.Name]
				return ok
			},
			Run: func(ed *editor.Editor, t editor.ContextRef) error {
				return Heal(ed, t.ObjectID)
			},
		}},
		Importers: []editor.AssetImporter{{
			ID:         "roster",
			Extensions: []string{".ward.csv"},
			Label:      "Ward Roster",
			Settings: []sceneformat.Field{
				{
					Name:    "defaultMax",
					Kind:    sceneformat.FieldInt,
					Default: health.DefaultMax,
					Min:     sceneformat.Float64(1),
					Max:     sceneformat.Float64(health.Limit),
					Step:    1,
					Doc:     "Default maximum hit points when a roster row omits max.",
				},
				{
					Name:    "includeHealthy",
					Kind:    sceneformat.FieldBool,
					Default: true,
					Doc:     "Include full-health patients in the imported ward roster.",
				},
			},
			Import: importWardRoster,
		}},
		Previews: []editor.AssetPreview{{
			Extensions: []string{".ward.csv"},
			Draw:       drawWardRosterPreview,
		}},
	}
}

// stats reads the health of the patient objectID as the game does, through health.Read: an unset field reads its default and hp is capped at max. It returns zero stats when objectID is not a top-level object or its component does not match the type.
func stats(ed *editor.Editor, objectID string) health.Stats {
	o, _, _ := ed.FindObject(objectID)
	if o == nil {
		return health.Stats{}
	}
	s, _, _ := health.Read(o)
	return s
}

// Summary returns the Ward panel's list: each patient's ID with its hit points and max, in scene order, one per line.
func Summary(ed *editor.Editor) string {
	var rows []string
	for _, id := range health.Objects(ed.Doc) {
		s := stats(ed, id)
		rows = append(rows, fmt.Sprintf("%s %d/%d", id, s.HP, s.Max))
	}
	if len(rows) == 0 {
		return "No patients"
	}
	return strings.Join(rows, "\n")
}

// Bar returns a text bar of s: ten cells, filled in proportion to the hit points left.
func Bar(s health.Stats) string {
	const cells = 10
	filled := 0
	if s.Max > 0 {
		filled = min(cells, max(0, (s.HP*cells+s.Max-1)/s.Max))
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", cells-filled)
}

func wardPanel(cx *core.Scope, ed *editor.Editor, rev *core.Signal[uint64]) core.Node {
	return core.View{
		Style: core.Style{Gap: 6},
		Children: []core.Node{
			core.Text{
				TestID:      "health-ward",
				Style:       core.Style{FontFamily: core.FontMonospace, FontSize: 12},
				ContentFunc: func() string { _ = rev.Get(); return Summary(ed) },
			},
			ui.Button{
				TestID: "health-heal-all",
				Text:   "Heal All",
				Disabled: func() bool {
					_ = rev.Get()
					return ed.Playing() || len(health.Objects(ed.Doc)) == 0
				},
				OnPress: func() { ed.Report(HealAll(ed)) },
			},
		},
	}
}

func hpBarDrawer(cx *core.Scope, ed *editor.Editor, rev *core.Signal[uint64], f editor.FieldRef) core.Node {
	var lo, hi float64
	if f.Field.Min != nil {
		lo = *f.Field.Min
	}
	if f.Field.Max != nil {
		hi = *f.Field.Max
	} else {
		hi = health.Limit
	}
	return core.View{
		Style: core.Style{Gap: 4},
		Children: []core.Node{
			ui.NumberInput{
				TestID:   "health-hp",
				Label:    "Hit points",
				Step:     1,
				Min:      lo,
				Max:      hi,
				Disabled: f.Disabled,
				Value: func() float64 {
					_ = rev.Get()
					n, _ := f.Get().(int)
					return float64(n)
				},
				OnChange: func(v float64) {
					if f.Field.Min != nil && v < *f.Field.Min {
						v = *f.Field.Min
					}
					if f.Field.Max != nil && v > *f.Field.Max {
						v = *f.Field.Max
					}
					f.Set(int(math.Round(v)))
				},
			},
			core.Text{
				TestID: "health-bar",
				Style:  core.Style{FontFamily: core.FontMonospace, FontSize: 12},
				ContentFunc: func() string {
					_ = rev.Get()
					s := stats(ed, f.ObjectID)
					return fmt.Sprintf("%s %d of %d", Bar(s), s.HP, s.Max)
				},
			},
		},
	}
}

// worldLayer reports whether layer draws in world space, under the scene's camera, rather than in screen space.
func worldLayer(layer *sceneformat.LayerDoc) bool {
	return layer.EffectiveSpace() == sceneformat.SpaceWorld
}

// admit places a patient with AdmitHP hit points where the viewport is pressed, on the active layer: at the world point under the press on a world-space layer, and at the point of the scene's screen under it on a screen-space one.
func admit(ed *editor.Editor, x, y float32) {
	wx, wy := ed.CanvasToWorld(x, y)
	if ed.Doc != nil {
		for i := range ed.Doc.Layers {
			if ed.Doc.Layers[i].Name == ed.ActiveLayer && !worldLayer(&ed.Doc.Layers[i]) {
				wx, wy = ed.CanvasToScreen(x, y)
			}
		}
	}
	_, err := ed.PlaceObject(ed.ActiveLayer, sceneformat.ObjectDoc{
		Name:       "Patient",
		X:          wx,
		Y:          wy,
		Components: map[string]any{health.Name: map[string]any{health.FieldHP: AdmitHP}},
	})
	ed.Report(err)
}

// OutlineHalf is half the side of the square the Admit tool outlines each patient with, in world units.
const OutlineHalf = 12

// drawPatients outlines every patient while the Admit tool is active, red when it is at a quarter of its max or below. A tool draws in canvas coordinates, so each corner of a patient goes through the editor's 2D view, from the world on a world-space layer (Editor.WorldToCanvas) and from the scene's screen on a screen-space one (Editor.ScreenToCanvas), and the outline pans, zooms and turns with the patient.
func drawPatients(ed *editor.Editor, d *core.Drawing) {
	if ed.Doc == nil {
		return
	}
	for li := range ed.Doc.Layers {
		layer := &ed.Doc.Layers[li]
		world := worldLayer(layer)
		for i := range layer.Objects {
			o := &layer.Objects[i]
			s, ok, err := health.Read(o)
			if !ok || err != nil {
				continue
			}
			color := core.RGBA(0x22C55E, 1)
			if s.HP*4 <= s.Max {
				color = core.RGBA(0xEF4444, 1)
			}
			d.SetStrokeColor(color).BeginPath()
			corners := [4][2]float32{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}}
			for k, c := range corners {
				x, y := o.X+c[0]*OutlineHalf, o.Y+c[1]*OutlineHalf
				if world {
					x, y = ed.WorldToCanvas(x, y)
				} else {
					x, y = ed.ScreenToCanvas(x, y)
				}
				if k == 0 {
					d.MoveTo(x, y)
				} else {
					d.LineTo(x, y)
				}
			}
			d.ClosePath().Stroke()
		}
	}
}

// Heal sets patient objectID's hit points to its max as one undoable step, and returns editor.ErrPlaying while the scene plays. A patient already at its max is left as it is without adding a step.
func Heal(ed *editor.Editor, objectID string) error {
	if ed.Playing() {
		return editor.ErrPlaying
	}
	o, _, _ := ed.FindObject(objectID)
	if o == nil {
		return fmt.Errorf("health: object %q not found", objectID)
	}
	s, ok, err := health.Read(o)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("health: object %q has no %s component", objectID, health.Name)
	}
	if s.HP >= s.Max {
		return nil
	}
	return ed.SetComponentField(objectID, health.Name, health.FieldHP, s.Max)
}

// HealAll sets every patient's hit points to its max as one undoable step, and returns editor.ErrPlaying while the scene plays. Patients already at their max are left as they are, and it adds no step when every patient is.
func HealAll(ed *editor.Editor) error {
	if ed.Playing() {
		return editor.ErrPlaying
	}
	cmd := &healAll{ed: ed}
	for _, id := range health.Objects(ed.Doc) {
		s := stats(ed, id)
		if s.HP >= s.Max {
			continue
		}
		o, _, _ := ed.FindObject(id)
		cmd.ids = append(cmd.ids, id)
		cmd.before = append(cmd.before, o.Components[health.Name])
		cmd.max = append(cmd.max, s.Max)
	}
	if len(cmd.ids) == 0 {
		return nil
	}
	ed.History.Execute(cmd)
	return nil
}

// healAll sets the hit points of ids to max, and puts back each patient's component exactly as it was before: the same mapping, or the null a scene writes as `health:` with no fields.
type healAll struct {
	ed     *editor.Editor
	ids    []string
	max    []int
	before []any
}

func (c *healAll) Label() string { return "Heal All" }

// Do gives each patient's health component a new mapping with hp set to its max, so the mapping Undo puts back is not changed under it.
func (c *healAll) Do() {
	for i, id := range c.ids {
		o, _, _ := c.ed.FindObject(id)
		if o == nil {
			continue
		}
		old, _ := c.before[i].(map[string]any)
		next := make(map[string]any, len(old)+1)
		maps.Copy(next, old)
		next[health.FieldHP] = c.max[i]
		o.Components[health.Name] = next
	}
}

func (c *healAll) Undo() {
	for i, id := range c.ids {
		if o, _, _ := c.ed.FindObject(id); o != nil {
			o.Components[health.Name] = c.before[i]
		}
	}
}

// wardRoster is the plain-text YAML document importWardRoster writes beside a .ward.csv roster as <name>.roster.yaml.
type wardRoster struct {
	Version  int             `yaml:"version"`
	Patients []rosterPatient `yaml:"patients"`
}

// rosterPatient is one imported roster row, with hp clamped to [0, max].
type rosterPatient struct {
	ID  string `yaml:"id"`
	HP  int    `yaml:"hp"`
	Max int    `yaml:"max"`
}

// importWardRoster imports a CSV patient roster ("id,hp[,max]") into a plain-text YAML summary beside it.
func importWardRoster(_ context.Context, in editor.ImportInput) (editor.ImportResult, error) {
	raw, err := in.Root.ReadFile(in.Path)
	if err != nil {
		return editor.ImportResult{}, err
	}
	defaultMax, _ := in.Settings["defaultMax"].(int)
	if defaultMax <= 0 {
		defaultMax = health.DefaultMax
	}
	includeHealthy, ok := in.Settings["includeHealthy"].(bool)
	if !ok {
		includeHealthy = true
	}
	r := csv.NewReader(bytes.NewReader(raw))
	r.FieldsPerRecord = -1
	rows, err := r.ReadAll()
	if err != nil {
		return editor.ImportResult{}, fmt.Errorf("health.roster: parse %s: %w", in.Path, err)
	}
	roster := wardRoster{Version: 1, Patients: []rosterPatient{}}
	for i, row := range rows {
		if len(row) < 2 {
			continue
		}
		id := strings.TrimSpace(row[0])
		if id == "" || (i == 0 && strings.EqualFold(id, "id")) {
			continue
		}
		hp, err := strconv.Atoi(strings.TrimSpace(row[1]))
		if err != nil {
			return editor.ImportResult{}, fmt.Errorf("health.roster: row %d hp: %w", i+1, err)
		}
		maxHP := defaultMax
		if len(row) >= 3 && strings.TrimSpace(row[2]) != "" {
			maxHP, err = strconv.Atoi(strings.TrimSpace(row[2]))
			if err != nil {
				return editor.ImportResult{}, fmt.Errorf("health.roster: row %d max: %w", i+1, err)
			}
		}
		maxHP = max(maxHP, 1)
		hp = min(max(hp, 0), maxHP)
		if !includeHealthy && hp == maxHP {
			continue
		}
		roster.Patients = append(roster.Patients, rosterPatient{ID: id, HP: hp, Max: maxHP})
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(roster); err != nil {
		return editor.ImportResult{}, fmt.Errorf("health.roster: encode %s: %w", in.Path, err)
	}
	if err := enc.Close(); err != nil {
		return editor.ImportResult{}, fmt.Errorf("health.roster: encode %s: %w", in.Path, err)
	}
	outRel := strings.TrimSuffix(in.Path, ".ward.csv") + ".roster.yaml"
	if err := in.Root.WriteFile(outRel, b.Bytes(), 0o644); err != nil {
		return editor.ImportResult{}, err
	}
	return editor.ImportResult{Outputs: []string{outRel}}, nil
}

// drawWardRosterPreview draws a medical cross badge for .ward.csv assets in the asset drawer.
func drawWardRosterPreview(_ *editor.Editor, d *core.Drawing, _ string, w, h float32) bool {
	if w < 8 || h < 8 {
		return false
	}
	side := min(w, h) * 0.56
	arm := side * 0.34
	cx, cy := w/2, h/2
	d.SetFillColor(core.RGBA(0xEF4444, 1))
	d.FillRect(cx-arm/2, cy-side/2, arm, side)
	d.FillRect(cx-side/2, cy-arm/2, side, arm)
	return true
}
