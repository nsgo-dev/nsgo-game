//go:build !release

package categories

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/perception3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
)

// Ability returns a gamedebug.Category ("ability") that snapshots the picked entity's *ability.Caster: active cast/channel phase, elapsed steps, charges, cooldowns and recharge timers.
func Ability(lookup func(entity string) *ability.Caster) gamedebug.Category {
	return abilityCategory{lookup: lookup}
}

type abilityCategory struct {
	lookup func(string) *ability.Caster
}

func (abilityCategory) Name() string { return "ability" }

func (c abilityCategory) Snapshot(entity string) []gamedebug.Field {
	if c.lookup == nil {
		return nil
	}
	caster := c.lookup(entity)
	if caster == nil {
		return nil
	}
	st := caster.Snapshot()
	fields := make([]gamedebug.Field, 0, len(st.Abilities)+2)
	if st.Active != nil {
		fields = append(fields, gamedebug.Field{
			Name:  "active",
			Value: fmt.Sprintf("%s (%s, %d steps)", st.Active.Ability, string(st.Active.Phase), st.Active.Elapsed),
		})
	} else {
		fields = append(fields, gamedebug.Field{Name: "active", Value: "idle"})
	}
	for _, a := range st.Abilities {
		var parts []string
		parts = append(parts, fmt.Sprintf("charges=%d", a.Charges))
		if a.Cooldown > 0 {
			parts = append(parts, fmt.Sprintf("cd=%d", a.Cooldown))
		}
		if a.Recharge > 0 {
			parts = append(parts, fmt.Sprintf("recharge=%d", a.Recharge))
		}
		if a.Cooldown == 0 && a.Charges > 0 {
			parts = append(parts, "ready")
		}
		fields = append(fields, gamedebug.Field{
			Name:  a.ID,
			Value: strings.Join(parts, " "),
		})
	}
	return fields
}

// Stats returns a gamedebug.Category ("stats") that snapshots the picked entity's *stats.Sheet: current and base values, active modifiers, active gameplay effects, and active tags.
func Stats(lookup func(entity string) *stats.Sheet) gamedebug.Category {
	return statsCategory{lookup: lookup}
}

type statsCategory struct {
	lookup func(string) *stats.Sheet
}

func (statsCategory) Name() string { return "stats" }

func (c statsCategory) Snapshot(entity string) []gamedebug.Field {
	if c.lookup == nil {
		return nil
	}
	sheet := c.lookup(entity)
	if sheet == nil {
		return nil
	}
	names := sheet.Stats()
	mods := sheet.Modifiers()
	effects := sheet.ActiveEffects()
	tags := sheet.ActiveTags()
	fields := make([]gamedebug.Field, 0, len(names)+len(effects)+2)
	for _, name := range names {
		val := sheet.Value(name)
		base := sheet.Base(name)
		valStr := formatFloat(val)
		if math.Abs(val-base) > 1e-6 {
			valStr = fmt.Sprintf("%s (base %s)", valStr, formatFloat(base))
		}
		fields = append(fields, gamedebug.Field{Name: name, Value: valStr})
	}
	if len(mods) > 0 {
		fields = append(fields, gamedebug.Field{
			Name:  "modifiers",
			Value: strconv.Itoa(len(mods)),
		})
	}
	for _, ef := range effects {
		val := fmt.Sprintf("x%d", max(1, ef.Stacks))
		if ef.Remaining > 0 {
			val += fmt.Sprintf(" (%d steps)", ef.Remaining)
		}
		if ef.Suppressed {
			val += " [suppressed]"
		}
		fields = append(fields, gamedebug.Field{
			Name:  "effect:" + ef.Name,
			Value: val,
		})
	}
	if len(tags) > 0 {
		fields = append(fields, gamedebug.Field{
			Name:  "tags",
			Value: strings.Join(tags, ", "),
		})
	}
	return fields
}

// Perception returns a gamedebug.CategoryDrawer ("perception") that snapshots a 2D *ai.Perception's senses and memories and draws its sight cone, hearing radius, and remembered stimuli into a core.Drawing.
func Perception(lookup func(entity string) *ai.Perception) gamedebug.CategoryDrawer {
	return perceptionCategory{lookup: lookup}
}

type perceptionCategory struct {
	lookup func(string) *ai.Perception
}

func (perceptionCategory) Name() string { return "perception" }

func (c perceptionCategory) Snapshot(entity string) []gamedebug.Field {
	if c.lookup == nil {
		return nil
	}
	p := c.lookup(entity)
	if p == nil {
		return nil
	}
	mems := p.Memories()
	visibleCount := 0
	for _, m := range mems {
		if m.Visible {
			visibleCount++
		}
	}
	fields := make([]gamedebug.Field, 0, len(mems)+4)
	fields = append(fields,
		gamedebug.Field{Name: "pos", Value: fmt.Sprintf("(%.1f, %.1f)", p.Pos.X, p.Pos.Y)},
		gamedebug.Field{Name: "sight", Value: fmt.Sprintf("range=%.1f fov=%.0fdeg", p.Sight.Range, float64(p.Sight.HalfAngle)*2*180/math.Pi)},
		gamedebug.Field{Name: "hearing", Value: fmt.Sprintf("range=%.1f", p.Hearing.Range)},
		gamedebug.Field{Name: "memories", Value: fmt.Sprintf("%d (%d seen)", len(mems), visibleCount)},
	)
	for _, m := range mems {
		status := "remembered"
		if m.Visible {
			status = "seen"
		}
		fields = append(fields, gamedebug.Field{
			Name:  fmt.Sprintf("mem:%d", m.ID),
			Value: fmt.Sprintf("%s %s %s @(%.1f,%.1f) str=%.2f", status, m.Attitude.String(), m.Sense.String(), m.Pos.X, m.Pos.Y, m.Strength),
		})
	}
	return fields
}

func (c perceptionCategory) Draw(entity string, d *core.Drawing) {
	if c.lookup == nil || d == nil {
		return
	}
	p := c.lookup(entity)
	if p == nil {
		return
	}
	eyeX := float32(p.Pos.X + p.EyeOffset.X)
	eyeY := float32(p.Pos.Y + p.EyeOffset.Y)
	if !isFinite32(eyeX) || !isFinite32(eyeY) {
		return
	}

	// Sight cone
	if p.Sight.Range > 0 && isFinite32(p.Sight.Range) &&
		p.Sight.HalfAngle > 0 && isFinite32(p.Sight.HalfAngle) {
		fx, fy := float64(p.Facing.X), float64(p.Facing.Y)
		baseAngle := 0.0
		if !math.IsNaN(fx) && !math.IsInf(fx, 0) && !math.IsNaN(fy) && !math.IsInf(fy, 0) && (fx != 0 || fy != 0) {
			baseAngle = math.Atan2(fy, fx)
		}
		half := float64(p.Sight.HalfAngle)
		r := p.Sight.Range
		d.Save().SetStrokeColor(core.RGBA(0xF59E0B, 0.85)).SetLineWidth(1.5)
		if half >= math.Pi {
			d.BeginPath().Arc(eyeX, eyeY, r, 0, 2*math.Pi, false).Stroke()
		} else {
			a0, a1 := baseAngle-half, baseAngle+half
			d.BeginPath().
				MoveTo(eyeX, eyeY).
				LineTo(eyeX+r*float32(math.Cos(a0)), eyeY+r*float32(math.Sin(a0))).
				Arc(eyeX, eyeY, r, float32(a0), float32(a1), false).
				ClosePath().
				Stroke()
		}
		d.Restore()
	}

	// Hearing circle
	if p.Hearing.Range > 0 && isFinite32(p.Hearing.Range) {
		d.Save().SetStrokeColor(core.RGBA(0x38BDF8, 0.55)).SetLineWidth(1).
			BeginPath().Arc(eyeX, eyeY, p.Hearing.Range, 0, 2*math.Pi, false).Stroke().Restore()
	}

	// Remembered stimuli
	for _, m := range p.Memories() {
		mx, my := float32(m.Pos.X), float32(m.Pos.Y)
		if !isFinite32(mx) || !isFinite32(my) {
			continue
		}
		col := core.RGBA(0xF59E0B, 0.8)
		if m.Visible {
			col = core.RGB(0xEF4444)
		}
		d.Save().SetStrokeColor(col).SetLineWidth(1.5).
			BeginPath().MoveTo(eyeX, eyeY).LineTo(mx, my).Stroke().
			BeginPath().Arc(mx, my, 4, 0, 2*math.Pi, false).Stroke().
			Restore()
	}
}

// Perception3D returns a gamedebug.Category ("perception3d") that snapshots a 3D *perception3d.Perception's senses and memories.
func Perception3D(lookup func(entity string) *perception3d.Perception) gamedebug.Category {
	return perception3DCategory{lookup: lookup}
}

type perception3DCategory struct {
	lookup func(string) *perception3d.Perception
}

func (perception3DCategory) Name() string { return "perception3d" }

func (c perception3DCategory) Snapshot(entity string) []gamedebug.Field {
	if c.lookup == nil {
		return nil
	}
	p := c.lookup(entity)
	if p == nil {
		return nil
	}
	mems := p.Memories()
	visibleCount := 0
	for _, m := range mems {
		if m.Visible {
			visibleCount++
		}
	}
	fields := make([]gamedebug.Field, 0, len(mems)+4)
	fields = append(fields,
		gamedebug.Field{Name: "pos", Value: fmt.Sprintf("(%.1f, %.1f, %.1f)", p.Pos.X, p.Pos.Y, p.Pos.Z)},
		gamedebug.Field{Name: "sight", Value: fmt.Sprintf("range=%.1f fov=%.0fdeg", p.Sight.Range, float64(p.Sight.HalfAngle)*2*180/math.Pi)},
		gamedebug.Field{Name: "hearing", Value: fmt.Sprintf("range=%.1f", p.Hearing.Range)},
		gamedebug.Field{Name: "memories", Value: fmt.Sprintf("%d (%d seen)", len(mems), visibleCount)},
	)
	for _, m := range mems {
		status := "remembered"
		if m.Visible {
			status = "seen"
		}
		fields = append(fields, gamedebug.Field{
			Name:  fmt.Sprintf("mem:%d", m.ID),
			Value: fmt.Sprintf("%s %s %s @(%.1f,%.1f,%.1f) str=%.2f", status, m.Attitude.String(), m.Sense.String(), m.Pos.X, m.Pos.Y, m.Pos.Z, m.Strength),
		})
	}
	return fields
}

// NavAgent returns a gamedebug.CategoryDrawer ("nav") that snapshots a 2D *pathfind.NavAgent's state, corridor, velocity and replans, and draws its position, velocity vector, target reticle, and active path polyline.
func NavAgent(lookup func(entity string) *pathfind.NavAgent) gamedebug.CategoryDrawer {
	return navAgentCategory{lookup: lookup}
}

type navAgentCategory struct {
	lookup func(string) *pathfind.NavAgent
}

func (navAgentCategory) Name() string { return "nav" }

func (c navAgentCategory) Snapshot(entity string) []gamedebug.Field {
	if c.lookup == nil {
		return nil
	}
	a := c.lookup(entity)
	if a == nil {
		return nil
	}
	pos := a.Pos()
	vel := a.Vel()
	path := a.Path()
	corridor := a.CorridorRefs()
	fields := []gamedebug.Field{
		{Name: "state", Value: a.State().String()},
		{Name: "pos", Value: fmt.Sprintf("(%.1f, %.1f)", pos.X, pos.Y)},
		{Name: "vel", Value: fmt.Sprintf("(%.1f, %.1f)", vel.X, vel.Y)},
	}
	if a.HasTarget() {
		tgt := a.Target()
		fields = append(fields, gamedebug.Field{Name: "target", Value: fmt.Sprintf("(%.1f, %.1f)", tgt.X, tgt.Y)})
	}
	if corner, ok := a.NextCorner(); ok {
		fields = append(fields, gamedebug.Field{Name: "next_corner", Value: fmt.Sprintf("(%.1f, %.1f)", corner.X, corner.Y)})
	}
	fields = append(fields,
		gamedebug.Field{Name: "path", Value: fmt.Sprintf("%d pts (%d polys)", len(path), len(corridor))},
		gamedebug.Field{Name: "replans", Value: fmt.Sprintf("%d (repairs=%d)", a.ReplanCount(), a.LocalRepairCount())},
	)
	if link, ok := a.TraversingLink(); ok {
		fields = append(fields, gamedebug.Field{Name: "link", Value: fmt.Sprintf("id=%d offmesh=%v", link.LinkID, link.OffMesh)})
	}
	return fields
}

func (c navAgentCategory) Draw(entity string, d *core.Drawing) {
	if c.lookup == nil || d == nil {
		return
	}
	a := c.lookup(entity)
	if a == nil {
		return
	}
	pos := a.Pos()
	vel := a.Vel()
	path := a.Path()

	// Path polyline
	if len(path) >= 2 {
		d.Save().SetStrokeColor(core.RGB(0xA78BFA)).SetLineWidth(1.5).BeginPath()
		d.MoveTo(float32(path[0].X), float32(path[0].Y))
		for _, pt := range path[1:] {
			d.LineTo(float32(pt.X), float32(pt.Y))
		}
		d.Stroke().Restore()
	}

	// Agent body ring
	r := a.Config().Radius
	if r <= 0 {
		r = 6
	}
	d.Save().SetStrokeColor(core.RGB(0x38BDF8)).SetLineWidth(1.5).
		BeginPath().Arc(float32(pos.X), float32(pos.Y), r, 0, 2*math.Pi, false).Stroke().Restore()

	// Velocity vector
	if vel.X != 0 || vel.Y != 0 {
		d.Save().SetStrokeColor(core.RGB(0x22C55E)).SetLineWidth(1.5).
			BeginPath().MoveTo(float32(pos.X), float32(pos.Y)).
			LineTo(float32(pos.X)+float32(vel.X)*0.25, float32(pos.Y)+float32(vel.Y)*0.25).
			Stroke().Restore()
	}

	// Target reticle
	if a.HasTarget() {
		tgt := a.Target()
		tx, ty := float32(tgt.X), float32(tgt.Y)
		d.Save().SetStrokeColor(core.RGB(0xF59E0B)).SetLineWidth(1.5).
			BeginPath().MoveTo(tx-5, ty).LineTo(tx+5, ty).
			MoveTo(tx, ty-5).LineTo(tx, ty+5).Stroke().Restore()
	}
}

// NavAgent3D returns a gamedebug.Category ("nav3d") that snapshots a 3D *pathfind3d.NavAgent's state, position, target, velocity, path, corridor, and replans.
func NavAgent3D(lookup func(entity string) *pathfind3d.NavAgent) gamedebug.Category {
	return navAgent3DCategory{lookup: lookup}
}

type navAgent3DCategory struct {
	lookup func(string) *pathfind3d.NavAgent
}

func (navAgent3DCategory) Name() string { return "nav3d" }

func (c navAgent3DCategory) Snapshot(entity string) []gamedebug.Field {
	if c.lookup == nil {
		return nil
	}
	a := c.lookup(entity)
	if a == nil {
		return nil
	}
	pos := a.Pos()
	vel := a.Vel()
	path := a.Path()
	corridor := a.CorridorRefs()
	fields := []gamedebug.Field{
		{Name: "state", Value: a.State().String()},
		{Name: "pos", Value: fmt.Sprintf("(%.1f, %.1f, %.1f)", pos.X, pos.Y, pos.Z)},
		{Name: "vel", Value: fmt.Sprintf("(%.1f, %.1f, %.1f)", vel.X, vel.Y, vel.Z)},
	}
	if a.HasTarget() {
		tgt := a.Target()
		fields = append(fields, gamedebug.Field{Name: "target", Value: fmt.Sprintf("(%.1f, %.1f, %.1f)", tgt.X, tgt.Y, tgt.Z)})
	}
	if corner, ok := a.NextCorner(); ok {
		fields = append(fields, gamedebug.Field{Name: "next_corner", Value: fmt.Sprintf("(%.1f, %.1f, %.1f)", corner.X, corner.Y, corner.Z)})
	}
	fields = append(fields,
		gamedebug.Field{Name: "path", Value: fmt.Sprintf("%d pts (%d polys)", len(path), len(corridor))},
		gamedebug.Field{Name: "replans", Value: fmt.Sprintf("%d (repairs=%d)", a.ReplanCount(), a.LocalRepairCount())},
	)
	if link, ok := a.TraversingLink(); ok {
		fields = append(fields, gamedebug.Field{Name: "link", Value: fmt.Sprintf("id=%d offmesh=%v", link.LinkID, link.OffMesh)})
	}
	return fields
}

func formatFloat(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func isFinite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}
