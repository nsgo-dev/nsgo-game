# Day-night lighting tint feature example

This sample drives `lights2d.Scene.Ambient` and, through `daynight3d.ApplyDirectional`, `render3d.DirectionalLight` from a `gametime.Clock` and `gametime.DefaultDayNight()` without external assets. See the [gametime guide](../../../docs/public/en/gametime.md) for calendar, schedule, and lighting schemas.

```go
cal := gametime.DefaultCalendar()
clk, _ := gametime.NewClock(cal)
dn := gametime.DefaultDayNight()

scene2d := &lights2d.Scene{
	Lights: []*lights2d.Light{
		lights2d.NewLight(96, 100, 72, core.RGBA(0xffc266, 0.85)),
		lights2d.NewLight(230, 112, 64, core.RGBA(0xffae42, 0.80)),
	},
}
var sun render3d.DirectionalLight

// Noon (12:00): clear daylight, transparent 2D ambient overlay, high 3D sun intensity.
clk.SkipTo(12)
sample := dn.SampleClock(clk)
sample.Apply2D(scene2d)
daynight3d.ApplyDirectional(sample, &sun)

// Sunset (17:30) and midnight (00:00): warm amber dusk then deep indigo night over point lights.
clk.SkipToTime(17, 30)
dn.SampleClock(clk).Apply2D(scene2d)
```

## Before and after screenshots

Rendered headlessly by `TestDayNightRenderedTintBeforeAfter` in `pkg/gametime/daynight_test.go` (`UPDATE_DAYNIGHT_SCREENSHOTS=1`):

| Noon (12:00 — before tint) | Sunset (17:30 — warm golden tint) | Midnight (00:00 — night darkness + lanterns) |
| --- | --- | --- |
| ![Noon daylight](../../../docs/screenshots/day-night/noon.png) | ![Sunset warm tint](../../../docs/screenshots/day-night/sunset.png) | ![Midnight night tint](../../../docs/screenshots/day-night/midnight.png) |
