---
title: Game time
description: A game calendar, schedules and day and night.
group: UI & Gameplay
order: 79
---

`gametime` provides a deterministic in-game calendar clock, versioned YAML formats for calendars, daily actor schedules, and day-night lighting gradients, timed calendar events, 2D and 3D lighting helpers, and `flow.Vars` bindings for dialogue and quest conditions. Nothing in `gametime` reads the device wall clock.

```go
import "github.com/nsgo-dev/nsgo-game/pkg/gametime"
```

## Calendar YAML

A version 1 calendar defines the time units, active day window (such as 06:00 to 02:00 next morning), named seasons with day counts, weekday names, and the real-time duration of one in-game minute (`realPerGameMinute`):

```yaml
version: 1
minutesPerHour: 60
hoursPerDay: 24
dayStartHour: 6
dayEndHour: 26
realPerGameMinute: 10s
seasons:
  - name: spring
    days: 28
  - name: summer
    days: 28
  - name: autumn
    days: 28
  - name: winter
    days: 28
weekdays: [mon, tue, wed, thu, fri, sat, sun]
```

Load and encode calendars with `gametime.ParseCalendar`, `gametime.LoadCalendarFS`, and `gametime.EncodeCalendar`. Unknown fields, unsupported versions, and trailing YAML documents are refused with `*loaderr.Error` diagnostics, and `https://nsgo.games/schemas/calendar.v1.json` validates files in editors.

- `dayEndHour` may be written past `hoursPerDay` (for example `26` for 02:00 next morning) or wrapped (`2` when `dayStartHour` is `6`); omitting it runs a full `hoursPerDay`-hour day.
- `gametime.DefaultCalendar()` returns a ready-to-use 4-season, 28-day, 7-weekday calendar at 1 real second per game minute.

## Clock, loop integration, and process modes

Create a clock with `gametime.NewClock(cal)` (or construct a bare `gametime.Clock{DayLength: ..., DaysPerSeason: ..., Day: 1}` for a simple 24-hour clock). `Now()` returns a value `gametime.Date` holding `Year`, `Season`, `SeasonName`, `Day`, `Weekday`, `WeekdayName`, `Hour`, and `Minute`.

Time shorter than one in-game minute is preserved in `Partial`, and `StepAtRate` / `AttachLoop` keep exact rational sub-nanosecond progress (`1/Rate` seconds per step), so the same clock stepped at 30 Hz and 60 Hz reaches the exact same time and fires the exact same events.

```go
cal := gametime.DefaultCalendar()
clk, err := gametime.NewClock(cal)
if err != nil {
	panic(err)
}
loop := &gameloop.Loop{Rate: 60}
detach := clk.AttachLoop(loop)
defer detach()

// Run only while unpaused (default):
clk.SetProcessMode(entities.ProcessPausable)

// Or run while paused / always regardless of gameloop.Loop.Paused:
// clk.SetProcessMode(entities.ProcessWhenPaused)
// clk.SetProcessMode(entities.ProcessAlways)

loop.StepNow(60 * 90) // 90 real seconds -> 01:30
_ = clk.Now()
```

You can also register a clock directly on an `entities.Scheduler` with `clk.RegisterSystem(sched, "clock")` (honoring `clk.ProcessMode`), or call `clk.Step(dt)`, `clk.StepPaused(dt)`, and `clk.StepForPauseState(paused, dt)` directly. Call `clk.SetPaused(true)` to pause the clock itself independently of the loop.

Use `clk.SkipTo(hour)` (or `clk.SkipToTime(hour, minute)`) for sleeping until morning, and `clk.SkipDays(n)` to fast-forward whole days.

## Timed events

Register callbacks with `At("HH:MM", fn)`, `Every(days, fn)`, `OnSeason(fn)`, and `OnDayEnd(fn)`. Every event fires once per crossing in chronological order, even when a single `Step`, `SkipTo`, or `SkipDays` crosses multiple days or seasons.

```go
clk, _ := gametime.NewClock(gametime.DefaultCalendar())

morning, _ := clk.At("06:00", func(d gametime.Date) {
	fmt.Println("morning:", d)
})
defer morning.Cancel()

_, _ = clk.Every(1, func(d gametime.Date) {
	fmt.Println("grow crops on", d.SeasonName, "day", d.Day)
})
clk.OnSeason(func(d gametime.Date) {
	fmt.Println("new season:", d.SeasonName)
})

clk.SkipDays(3)
```

Callbacks may safely cancel their own or other handles, register new events (which begin firing on future crossings), pause the clock, or restore a snapshot.

## Daily schedules in YAML

A version 1 schedule file lists each actor's ordered `{at, days, season, place, activity}` entries (`https://nsgo.games/schemas/schedules.v1.json`) for NPC routines and shop hours:

```yaml
version: 1
actors:
  - actor: baker
    entries:
      - at: "06:00"
        place: home
        activity: wake
      - at: "08:00"
        days: [mon, tue, wed, thu, fri]
        place: bakery
        activity: open
      - at: "21:00"
        place: home
        activity: sleep
```

Parse with `gametime.ParseSchedules` or `gametime.LoadSchedulesFS`, optionally validate season and weekday names against a calendar with `book.ValidateWithCalendar(cal)`, and query with `book.Resolve(actor, date)` or `book.ResolveClock(actor, clk)`.

- `days` matches weekday names (such as `mon`) or one-based day-of-season numbers (`"15"`).
- Among entries matching `season` and `days` whose `at` time has been reached, the latest `at` wins; ties prefer higher specificity (`season` + `days`), then later entries in list order.
- `ResolveClock` respects calendars whose active day extends past midnight (for example 01:00 in a 06:00–02:00 day resolves after 21:00).

## Day-night lighting for 2D and 3D

A `DayNight` gradient holds ascending hour stops (`https://nsgo.games/schemas/daynight.v1.json`) for 2D ambient tint/darkness, 3D directional sun color, sun ray direction, and light intensities. `SampleClock(clk)` interpolates smoothly around the clock (including sub-minute `Partial` progress and wrap-around across midnight; when the calendar's `hoursPerDay` differs from the gradient's, the clock hour is rescaled so the same fraction of the day lands on the same stop) and applies directly to `lights2d.Scene.Ambient`. The 3D adapters live in `pkg/gametime/daynight3d`, so a 2D game, simulation or server that imports only `gametime` does not link the 3D renderer: `daynight3d.ApplyDirectional` sets a `render3d.DirectionalLight` and `daynight3d.ApplyLightRig` sets a `render3d.LightRig`:

```go
clk, _ := gametime.NewClock(gametime.DefaultCalendar())
clk.SkipTo(17)

dn := gametime.DefaultDayNight()
sample := dn.SampleClock(clk)

var scene2d lights2d.Scene
var sun render3d.DirectionalLight
var rig render3d.LightRig

sample.Apply2D(&scene2d)
daynight3d.ApplyDirectional(sample, &sun)
daynight3d.ApplyLightRig(sample, &rig)
```

Stops can also key the rest of a 3D time of day: `fogColor` and `fogDensity`, gradient sky `skyZenith` and `skyHorizon`, tone-mapping `exposure`, and a second directional light with `moonColor`, `moonDirection` and `moonIntensity`. Each is optional and is its own track: a stop that omits it does not key it, and `Sample` interpolates it between the nearest stops that do (colors in linear RGB, like `sunColor`), setting the sample's `HasFogColor`, `HasSkyZenith`, `HasExposure`, `HasMoon` and similar flags. A moon needs `moonDirection` and `moonIntensity` on at least one stop each. To drive a `scenemodel` scene, apply a sample to its environment before each prepared frame; the renderer reads the fog and exposure every frame and uploads a re-baked gradient sky, while image-based lighting keeps the sky the scene was built with unless the sky sets `update`:

```go
env := &built.Environment
daynight3d.ApplyFog(sample, &env.Fog)
daynight3d.ApplyExposure(sample, &env.ToneMap)
zenith, horizon := env.SkyZenith, env.SkyHorizon
daynight3d.ApplySkyGradient(sample, &zenith, &horizon)
if err := env.SetGradientSky(zenith, horizon); err != nil {
	return err
}
rig := built.LightRig()
daynight3d.ApplyLightRig(sample, &rig) // the moon becomes rig.Directional[1]
stats, err := renderer.Prepare(cam, rig)
```

[`examples/features/day-night`](../../../examples/features/day-night/README.md) shows the rendered 2D day-night ambient tint at noon, sunset, and midnight without external assets.

## Dialogue and quest variables

`gametime.VarDecls()` and `gametime.AppendVarDecls(doc)` declare the standard `flow.Vars` time variables (`time_year`, `time_season`, `time_season_index`, `time_day`, `time_weekday`, `time_weekday_index`, `time_hour`, `time_minute`). `clk.BindVars(vars)` keeps `vars` synchronized automatically whenever the clock advances, skips, or restores, so Yarn dialogue scripts and quest conditions can read `$time_season`, `$time_day`, and `$time_hour` directly:

```go
clk, _ := gametime.NewClock(gametime.DefaultCalendar())
vars, _ := flow.NewVars(gametime.AppendVarDecls(nil))
unbind, _ := clk.BindVars(vars)
defer unbind()

clk.SkipDays(30)
clk.SkipTo(18) // summer day 3, 18:00
season, _ := vars.String(gametime.VarSeason)
hour, _ := vars.Int(gametime.VarHour)
_, _ = season, hour
```

## Snapshots and restore

`clk.Snapshot()` returns a plain JSON- and YAML-serializable `gametime.Snapshot` (`SnapshotVersion = 1`) capturing year, season, day, minute, nanosecond `Partial`, monotonic day count, pause state, process mode, and rational sub-step fraction. `clk.Restore(snap)` validates the snapshot atomically and resumes stepping with exact parity without firing events for the restored timestamp.
