package gametime

import (
	"errors"

	"github.com/nsgo-dev/nsgo-game/pkg/flow"
)

// Standard flow.Vars variable names exposed by [VarDecls], [Date.SyncVars], and [Clock.BindVars] so Yarn dialogue scripts, quest conditions, and expressions can query the in-game date and time.
const (
	// VarYear is the integer calendar year variable ("time_year").
	VarYear = "time_year"
	// VarSeason is the string season name variable ("time_season").
	VarSeason = "time_season"
	// VarSeasonIndex is the zero-based integer season index variable ("time_season_index").
	VarSeasonIndex = "time_season_index"
	// VarDay is the one-based integer day-of-season variable ("time_day").
	VarDay = "time_day"
	// VarWeekday is the string weekday name variable ("time_weekday").
	VarWeekday = "time_weekday"
	// VarWeekdayIndex is the zero-based integer weekday index variable ("time_weekday_index").
	VarWeekdayIndex = "time_weekday_index"
	// VarHour is the integer hour-of-day variable ("time_hour").
	VarHour = "time_hour"
	// VarMinute is the integer minute-of-hour variable ("time_minute").
	VarMinute = "time_minute"
)

// VarDecls returns the [flow.VarDecl] declarations for all calendar date/time variables so games can include them in a [flow.VarsDoc] before creating a [flow.Vars] store.
func VarDecls() []flow.VarDecl {
	return []flow.VarDecl{
		{Name: VarYear, Kind: flow.VarInt, Default: 1, Doc: "Current in-game calendar year."},
		{Name: VarSeason, Kind: flow.VarString, Default: "", Doc: "Current in-game season name."},
		{Name: VarSeasonIndex, Kind: flow.VarInt, Default: 0, Doc: "Zero-based current in-game season index."},
		{Name: VarDay, Kind: flow.VarInt, Default: 1, Doc: "One-based current day within the season."},
		{Name: VarWeekday, Kind: flow.VarString, Default: "", Doc: "Current in-game weekday name."},
		{Name: VarWeekdayIndex, Kind: flow.VarInt, Default: 0, Doc: "Zero-based current in-game weekday index."},
		{Name: VarHour, Kind: flow.VarInt, Default: 0, Doc: "Current in-game hour of the day."},
		{Name: VarMinute, Kind: flow.VarInt, Default: 0, Doc: "Current in-game minute of the hour."},
	}
}

// AppendVarDecls returns a copy of doc (or a fresh version-1 [flow.VarsDoc] if doc is nil) with any missing gametime variable declarations from [VarDecls] appended.
func AppendVarDecls(doc *flow.VarsDoc) *flow.VarsDoc {
	out := &flow.VarsDoc{Version: flow.VarsFormatVersion}
	if doc != nil {
		out.Version = doc.Version
		if out.Version == 0 {
			out.Version = flow.VarsFormatVersion
		}
		if len(doc.Vars) > 0 {
			out.Vars = make([]flow.VarDecl, len(doc.Vars))
			copy(out.Vars, doc.Vars)
		}
	}
	for _, decl := range VarDecls() {
		if !out.Has(decl.Name) {
			out.Vars = append(out.Vars, decl)
		}
	}
	return out
}

// VarsMap returns a map of all calendar date/time variables for expression evaluators and dialogue runners.
func (d Date) VarsMap() map[string]any {
	return map[string]any{
		VarYear:         d.Year,
		VarSeason:       d.SeasonName,
		VarSeasonIndex:  d.Season,
		VarDay:          d.Day,
		VarWeekday:      d.WeekdayName,
		VarWeekdayIndex: d.Weekday,
		VarHour:         d.Hour,
		VarMinute:       d.Minute,
	}
}

// SyncVars writes every declared gametime variable present in vars to the values in d. Variables not declared in vars are skipped, so games may declare only the subset they read. Passing a nil vars store is a no-op.
func (d Date) SyncVars(vars *flow.Vars) error {
	if vars == nil {
		return nil
	}
	entries := [8]struct {
		name string
		val  any
	}{
		{VarYear, d.Year},
		{VarSeason, d.SeasonName},
		{VarSeasonIndex, d.Season},
		{VarDay, d.Day},
		{VarWeekday, d.WeekdayName},
		{VarWeekdayIndex, d.Weekday},
		{VarHour, d.Hour},
		{VarMinute, d.Minute},
	}
	for _, e := range entries {
		if !vars.Has(e.name) {
			continue
		}
		if err := vars.Set(e.name, e.val); err != nil {
			return err
		}
	}
	return nil
}

// SyncVars writes c.Now() into every declared gametime variable in vars. Passing a nil clock or nil vars store is a no-op.
func (c *Clock) SyncVars(vars *flow.Vars) error {
	if c == nil || vars == nil {
		return nil
	}
	return c.Now().SyncVars(vars)
}

// BindVars immediately synchronizes c.Now() into vars and keeps vars updated whenever Step, SkipTo, SkipDays, or Restore changes c.Now(). Calling the returned unbind function stops automatic updates.
func (c *Clock) BindVars(vars *flow.Vars) (unbind func(), err error) {
	if c == nil {
		return func() {}, errors.New("gametime: nil clock")
	}
	if vars == nil {
		return func() {}, errors.New("gametime: nil flow.Vars")
	}
	now := c.Now()
	if err := now.SyncVars(vars); err != nil {
		return func() {}, err
	}
	rt := c.ensureRuntime()
	rt.nextID++
	b := &varsBinding{
		id:       rt.nextID,
		vars:     vars,
		active:   true,
		synced:   true,
		lastDate: now,
	}
	rt.bindings = append(rt.bindings, b)
	return func() {
		b.active = false
		b.vars = nil
		rt.compact()
	}, nil
}

func (c *Clock) syncBoundVars() {
	if c == nil || c.rt == nil || len(c.rt.bindings) == 0 {
		return
	}
	now := c.Now()
	for i := 0; i < len(c.rt.bindings); i++ {
		b := c.rt.bindings[i]
		if !b.active || b.vars == nil {
			continue
		}
		if b.synced && b.lastDate == now {
			continue
		}
		b.lastDate = now
		b.synced = true
		_ = now.SyncVars(b.vars)
	}
}
