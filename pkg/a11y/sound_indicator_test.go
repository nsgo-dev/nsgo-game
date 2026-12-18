package a11y_test

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func renderIndicatorsImage(w, h int, bg core.Color, captions []a11y.Caption, opts a11y.SoundIndicatorStyle) *image.RGBA {
	d := core.NewDrawing(nil)
	if bg != 0 {
		d.SetFillColor(bg)
		d.FillRect(0, 0, float32(w), float32(h))
	}
	a11y.DrawSoundIndicators(d, float32(w), float32(h), captions, opts)
	return gametest.RenderOps(w, h, d)
}

func countNonBackground(img *image.RGBA, x0, y0, x1, y1 int, bg core.Color) int {
	br := uint8((bg >> 24) & 0xff)
	bgG := uint8((bg >> 16) & 0xff)
	bb := uint8((bg >> 8) & 0xff)
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if c.A > 0 && (c.R != br || c.G != bgG || c.B != bb) {
				count++
			}
		}
	}
	return count
}

func TestSoundIndicatorDrawsDirectionalArcsScaledByLoudness(t *testing.T) {
	const w, h = 320, 180
	bg := core.RGB(0x101420)

	// Loud important sound at left vs quiet important sound at right.
	captions := []a11y.Caption{
		{
			ID:        1,
			Text:      "Explosion",
			Kind:      a11y.CaptionImportant,
			Direction: -1,
			Angle:     float32(math.Pi),
			HasAngle:  true,
			Loudness:  1.0,
			Duration:  2 * time.Second,
			Remaining: 2 * time.Second,
		},
		{
			ID:        2,
			Text:      "Distant siren",
			Kind:      a11y.CaptionImportant,
			Direction: 1,
			Angle:     0,
			HasAngle:  true,
			Loudness:  0.2,
			Duration:  2 * time.Second,
			Remaining: 2 * time.Second,
		},
	}

	img := renderIndicatorsImage(w, h, bg, captions, a11y.SoundIndicatorStyle{})
	leftPixels := countNonBackground(img, 0, 0, w/2, h, bg)
	rightPixels := countNonBackground(img, w/2, 0, w, h, bg)
	if leftPixels == 0 || rightPixels == 0 {
		t.Fatalf("expected arcs on both left (%d px) and right (%d px)", leftPixels, rightPixels)
	}
	if leftPixels <= rightPixels {
		t.Errorf("louder left arc (%d px) should draw more pixels than quieter right arc (%d px)", leftPixels, rightPixels)
	}

	// Non-important SFX is ignored unless IncludeSFX is set.
	sfxOnly := []a11y.Caption{
		{
			ID:        3,
			Text:      "Footsteps",
			Kind:      a11y.CaptionSFX,
			Direction: -1,
			Angle:     float32(math.Pi),
			HasAngle:  true,
			Loudness:  0.8,
			Duration:  2 * time.Second,
			Remaining: 2 * time.Second,
		},
	}
	imgDefault := renderIndicatorsImage(w, h, bg, sfxOnly, a11y.SoundIndicatorStyle{})
	if px := countNonBackground(imgDefault, 0, 0, w, h, bg); px != 0 {
		t.Errorf("default SoundIndicatorStyle drew %d px for CaptionSFX, want 0", px)
	}
	imgSFX := renderIndicatorsImage(w, h, bg, sfxOnly, a11y.SoundIndicatorStyle{IncludeSFX: true})
	if px := countNonBackground(imgSFX, 0, 0, w/2, h, bg); px == 0 {
		t.Errorf("IncludeSFX drew 0 px for left CaptionSFX")
	}
}

func TestSoundIndicatorRespectsReduceMotionAndHighContrast(t *testing.T) {
	const w, h = 320, 180
	bg := core.RGB(0x101420)

	var assist *a11y.Assist
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		store := save.NewStorageSettingsStore(cx.Storage(), "test")
		assist = a11y.NewAssistFromSettings(cx, store)
		return core.View{}
	})
	app.Settle()

	fresh := []a11y.Caption{{
		ID:        1,
		Text:      "Hazard",
		Kind:      a11y.CaptionImportant,
		Direction: -1,
		Angle:     float32(math.Pi),
		HasAngle:  true,
		Loudness:  0.9,
		Duration:  2 * time.Second,
		Remaining: 2 * time.Second,
	}}
	aging := []a11y.Caption{{
		ID:        1,
		Text:      "Hazard",
		Kind:      a11y.CaptionImportant,
		Direction: -1,
		Angle:     float32(math.Pi),
		HasAngle:  true,
		Loudness:  0.9,
		Duration:  2 * time.Second,
		Remaining: 400 * time.Millisecond,
	}}

	// Normal motion: fresh and aging frames differ (pulse + fade).
	_ = assist.SetCaptionsEnabled(true)
	_ = assist.SetSFXCaptionsEnabled(true)
	_ = assist.SetReduceMotion(false)
	_ = assist.SetHighContrast(false)
	app.Settle()
	normalFresh := renderIndicatorsImage(w, h, bg, fresh, a11y.SoundIndicatorStyle{Assist: assist})
	normalAging := renderIndicatorsImage(w, h, bg, aging, a11y.SoundIndicatorStyle{Assist: assist})
	if bytes.Equal(normalFresh.Pix, normalAging.Pix) {
		t.Fatal("expected normal motion sound indicator to fade/pulse as caption ages")
	}

	// ReduceMotion: fresh and aging frames are pixel-identical (steady arc, no pulse or fade).
	_ = assist.SetReduceMotion(true)
	app.Settle()
	rmFresh := renderIndicatorsImage(w, h, bg, fresh, a11y.SoundIndicatorStyle{Assist: assist})
	rmAging := renderIndicatorsImage(w, h, bg, aging, a11y.SoundIndicatorStyle{Assist: assist})
	if !bytes.Equal(rmFresh.Pix, rmAging.Pix) {
		t.Fatal("ReduceMotion sound indicator changed pixels between fresh and aging caption")
	}

	// HighContrast: renders thicker, higher-contrast arc that differs from normal palette.
	_ = assist.SetHighContrast(true)
	app.Settle()
	hcImg := renderIndicatorsImage(w, h, bg, fresh, a11y.SoundIndicatorStyle{Assist: assist})
	if bytes.Equal(rmFresh.Pix, hcImg.Pix) {
		t.Fatal("HighContrast sound indicator rendered identically to normal palette")
	}
	if px := countNonBackground(hcImg, 0, 0, w/2, h, bg); px == 0 {
		t.Fatal("HighContrast sound indicator drew 0 pixels")
	}

	// Non-finite viewport or style values are guarded cleanly without panicking.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	d := core.NewDrawing(nil)
	a11y.DrawSoundIndicators(d, nan, h, fresh, a11y.SoundIndicatorStyle{})
	a11y.DrawSoundIndicators(d, w, inf, fresh, a11y.SoundIndicatorStyle{})
	if len(d.Ops) != 0 {
		t.Fatalf("non-finite viewport emitted %d draw ops, want 0", len(d.Ops))
	}
	a11y.DrawSoundIndicators(d, w, h, fresh, a11y.SoundIndicatorStyle{
		RingFraction: nan,
		MinThickness: inf,
		MaxThickness: inf,
		MinSweep:     inf,
		MaxSweep:     nan,
	})
	if len(d.Ops) == 0 {
		t.Fatal("expected fallback defaults when style fields are NaN/Inf")
	}
}

func TestSoundIndicatorViewMountsAndReactsToCaptionTrack(t *testing.T) {
	var (
		track  *a11y.CaptionTrack
		assist *a11y.Assist
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		store := save.NewStorageSettingsStore(cx.Storage(), "test")
		assist = a11y.NewAssistFromSettings(cx, store)
		_ = assist.SetCaptionsEnabled(true)
		_ = assist.SetSFXCaptionsEnabled(true)
		track = a11y.NewCaptionTrack(cx)
		return core.View{
			Style: core.Style{Width: core.Pt(320), Height: core.Pt(180)},
			Children: []core.Node{
				a11y.SoundIndicatorView(cx, track, a11y.SoundIndicatorStyle{Assist: assist}),
			},
		}
	})
	app.Settle()

	if !app.Exists("id:a11y-sound-indicator") {
		t.Fatal("SoundIndicatorView root not mounted")
	}
	if !app.Exists("id:a11y-sound-indicator-canvas") {
		t.Fatal("SoundIndicatorView canvas not mounted")
	}

	// Showing a directional important caption triggers canvas drawing.
	track.Show(a11y.Caption{
		Text:      "Boss roar",
		Kind:      a11y.CaptionImportant,
		Direction: -0.9,
		Angle:     float32(math.Pi),
		HasAngle:  true,
		Loudness:  0.95,
		Duration:  2 * time.Second,
	})
	app.Settle()

	canvas := app.Find("id:a11y-sound-indicator-canvas")
	if canvas == nil || len(canvas.Ops) == 0 {
		t.Fatal("expected SoundIndicatorView canvas to emit draw ops for active important caption")
	}

	// Expiring the caption clears the indicator drawing.
	track.Update(3 * time.Second)
	app.Settle()
	canvas = app.Find("id:a11y-sound-indicator-canvas")
	if canvas != nil && len(canvas.Ops) != 0 {
		t.Fatalf("expected 0 draw ops after caption expired, got %d", len(canvas.Ops))
	}
}

func TestGenerateSoundIndicatorScreenshots(t *testing.T) {
	if os.Getenv("UPDATE_SOUND_INDICATOR_SCREENSHOTS") != "1" {
		t.Skip("set UPDATE_SOUND_INDICATOR_SCREENSHOTS=1 to regenerate docs/screenshots/sound-indicator PNGs")
	}
	const w, h = 640, 360
	var assist *a11y.Assist
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		store := save.NewStorageSettingsStore(cx.Storage(), "test")
		assist = a11y.NewAssistFromSettings(cx, store)
		return core.View{}
	})
	app.Settle()

	captions := []a11y.Caption{
		{
			ID:        1,
			Text:      "Explosion",
			Kind:      a11y.CaptionImportant,
			Direction: -0.95,
			Angle:     float32(math.Pi), // left
			HasAngle:  true,
			Loudness:  1.0,
			Duration:  2 * time.Second,
			Remaining: 1900 * time.Millisecond,
		},
		{
			ID:        2,
			Text:      "Turret lock",
			Kind:      a11y.CaptionImportant,
			Direction: 0.7,
			Front:     0.7,
			Has3D:     true,
			Angle:     float32(-math.Pi / 4), // front-right
			HasAngle:  true,
			Loudness:  0.65,
			Duration:  2 * time.Second,
			Remaining: 1500 * time.Millisecond,
		},
		{
			ID:        3,
			Text:      "Footsteps",
			Kind:      a11y.CaptionSFX,
			Direction: 0.2,
			Front:     -0.95,
			Has3D:     true,
			Angle:     float32(math.Pi / 2), // behind
			HasAngle:  true,
			Loudness:  0.45,
			Duration:  2 * time.Second,
			Remaining: 1400 * time.Millisecond,
		},
	}

	writeShot := func(name string, bg core.Color, highContrast, reduceMotion bool) {
		_ = assist.SetCaptionsEnabled(true)
		_ = assist.SetSFXCaptionsEnabled(true)
		_ = assist.SetHighContrast(highContrast)
		_ = assist.SetReduceMotion(reduceMotion)
		app.Settle()
		d := core.NewDrawing(nil)
		// Subtle game-scene backdrop with center player reticle so the radial edge arcs read clearly.
		d.SetFillColor(bg)
		d.FillRect(0, 0, w, h)
		d.SetStrokeColor(core.RGBA(0x94A3B8, 0.25))
		d.SetLineWidth(1)
		d.BeginPath()
		d.Arc(w/2, h/2, 10, 0, float32(2*math.Pi), false)
		d.Stroke()
		d.BeginPath()
		d.MoveTo(w/2-16, h/2)
		d.LineTo(w/2+16, h/2)
		d.MoveTo(w/2, h/2-16)
		d.LineTo(w/2, h/2+16)
		d.Stroke()

		a11y.DrawSoundIndicators(d, w, h, captions, a11y.SoundIndicatorStyle{
			Assist:     assist,
			IncludeSFX: true,
		})
		img := gametest.RenderOps(w, h, d)
		dir := filepath.Join("..", "..", "docs", "screenshots", "sound-indicator")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeShot("normal.png", core.RGB(0x0F172A), false, false)
	writeShot("high-contrast-reduce-motion.png", core.RGB(0x1E293B), true, true)
}
