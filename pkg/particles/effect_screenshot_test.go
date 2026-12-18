package particles_test

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// effectScreenshotDir holds the before/after pair the particles documentation embeds, with the effect and emitter files that produce them.
const effectScreenshotDir = "../../docs/screenshots/effect-playback"

const (
	effectScreenshotWidth  = 960
	effectScreenshotHeight = 540
	effectScreenshotAt     = 300 * time.Millisecond
)

// effectScreenshotMismatchShare is how many of the pair's pixels may differ from the committed PNG before the test fails. Trig and rounding in the particle simulation differ by an ulp between architectures, which nudges a small share of edges; the committed images are regenerated on one of them.
const effectScreenshotMismatchShare = 0.02

// effectScreenshotBackground is the dark backdrop the particles are lit against.
var effectScreenshotBackground = core.RGB(0x101418)

// TestEffectPlaybackScreenshots renders the committed before/after pair from the emitter and effect files beside them: before plays the single flash emitter a scene object could carry, and after plays the four-emitter explosion effect that binds its spark color curve to a parameter. It uses mcp.RenderRGBA's software rasterizer, so the pair renders without a window and only a few edge pixels move between architectures, and UPDATE_GOLDEN=1 regenerates it.
func TestEffectPlaybackScreenshots(t *testing.T) {
	atlas := effectScreenshotAtlas()
	before := renderEffectScreenshot(t, effectScreenshotBefore(t, atlas))
	after := renderEffectScreenshot(t, effectScreenshotAfter(t, atlas))
	assertEffectScreenshot(t, filepath.Join(effectScreenshotDir, "before.png"), before)
	assertEffectScreenshot(t, filepath.Join(effectScreenshotDir, "after.png"), after)
}

// assertEffectScreenshot compares got with the committed PNG, accepting the few edges an architecture's trig rounding moves and failing on a real change. UPDATE_GOLDEN=1 rewrites the PNG instead.
func assertEffectScreenshot(t *testing.T, path string, got *image.RGBA) {
	t.Helper()
	diff, mismatched, err := gametest.CompareGolden(got, path, gametest.ShouldUpdateGolden())
	if err != nil {
		t.Fatal(err)
	}
	budget := int(float64(got.Bounds().Dx()*got.Bounds().Dy()) * effectScreenshotMismatchShare)
	if mismatched <= budget {
		_ = os.Remove(strings.TrimSuffix(path, ".png") + ".got.png")
		_ = os.Remove(strings.TrimSuffix(path, ".png") + ".diff.png")
		return
	}
	var writeErrs []string
	for _, out := range []struct {
		path string
		img  image.Image
	}{{strings.TrimSuffix(path, ".png") + ".got.png", got}, {strings.TrimSuffix(path, ".png") + ".diff.png", diff}} {
		if err := gametest.WritePNG(out.path, out.img); err != nil {
			writeErrs = append(writeErrs, fmt.Sprintf("write %s: %v", out.path, err))
		}
	}
	t.Fatalf("screenshot mismatch for %s: %d pixels differ, over the %d-pixel budget (re-run with UPDATE_GOLDEN=1 if intentional; %s)", path, mismatched, budget, strings.Join(writeErrs, "; "))
}

// effectScreenshotBefore plays the emitter file that stands in for the single emitter a scene object could run before effects existed.
func effectScreenshotBefore(t *testing.T, atlas *sprite.Atlas) *particles.Emitter {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(effectScreenshotDir, "before.particles.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := particles.UnmarshalConfigYAML(data)
	if err != nil {
		t.Fatal(err)
	}
	em := particles.NewEmitter(cfg)
	em.Atlas = atlas
	em.Frames = effectScreenshotFrames(atlas, cfg.FrameNames)
	em.X, em.Y = effectScreenshotWidth/2, effectScreenshotHeight/2+40
	stepEffectScreenshot(em.Update, effectScreenshotAt)
	return em
}

// effectScreenshotAfter plays the four-emitter effect file through an EffectPlayer, as a scene object does after this change.
func effectScreenshotAfter(t *testing.T, atlas *sprite.Atlas) *particles.EffectPlayer {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(effectScreenshotDir, "explosion.effect.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	eff, err := particles.UnmarshalEffectYAML(data)
	if err != nil {
		t.Fatal(err)
	}
	p, err := particles.NewEffectPlayer(&eff, particles.EffectFiles{})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetAtlas(atlas); err != nil {
		t.Fatal(err)
	}
	if err := eff.SetParamValue("spark", "#ff7b00ff"); err != nil {
		t.Fatal(err)
	}
	p.Play(effectScreenshotWidth/2, effectScreenshotHeight/2+40)
	stepEffectScreenshot(p.Update, effectScreenshotAt)
	return p
}

// stepEffectScreenshot advances a player or emitter to total in small fixed steps, so particles emit and move as they do at the game's step rate instead of appearing all at once at the end.
func stepEffectScreenshot(update func(time.Duration), total time.Duration) {
	const step = 10 * time.Millisecond
	for remaining := total; remaining > 0; remaining -= step {
		update(min(step, remaining))
	}
}

// renderEffectScreenshot draws what plays into a drawing and rasterizes it over the backdrop.
func renderEffectScreenshot(t *testing.T, draw interface{ Draw(*core.Drawing) }) *image.RGBA {
	t.Helper()
	var d core.Drawing
	draw.Draw(&d)
	img, err := mcp.RenderRGBA(&d, effectScreenshotWidth, effectScreenshotHeight, effectScreenshotBackground)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Ops) == 0 {
		t.Fatal("nothing was drawn")
	}
	return img
}

// effectScreenshotFrames resolves the emitter's frame names in the atlas, in the order the emitter draws them.
func effectScreenshotFrames(atlas *sprite.Atlas, names []string) []sprite.Frame {
	out := make([]sprite.Frame, len(names))
	for i, name := range names {
		out[i] = atlas.Frames[name]
	}
	return out
}

// effectScreenshotAtlas returns a procedural two-frame atlas of premultiplied white soft discs, "glow" wide and "spark" tight, so particle colors show through the tint and no binary art is needed to regenerate the pair.
func effectScreenshotAtlas() *sprite.Atlas {
	const frame = 32
	sheet := image.NewRGBA(image.Rect(0, 0, 2*frame, frame))
	disc := func(x0 int, radius, falloff float64) {
		cx, cy := float64(x0)+frame/2, float64(frame)/2
		for y := range frame {
			for x := range frame {
				dx, dy := float64(x0+x)+0.5-cx, float64(y)+0.5-cy
				dist := dx*dx + dy*dy
				r2 := radius * radius
				if dist > r2 {
					continue
				}
				a := 1 - dist/r2
				if falloff > 0 {
					a = math.Pow(a, falloff)
				}
				v := uint8(a*255 + 0.5)
				at := sheet.PixOffset(x0+x, y)
				sheet.Pix[at], sheet.Pix[at+1], sheet.Pix[at+2], sheet.Pix[at+3] = v, v, v, v
			}
		}
	}
	disc(0, float64(frame)/2, 1.5)
	disc(frame, float64(frame)/2*0.75, 2)
	return &sprite.Atlas{
		Image: core.ImageSource{Pixels: sheet},
		Frames: map[string]sprite.Frame{
			"glow":  {X: 0, Y: 0, W: frame, H: frame, Width: frame, Height: frame},
			"spark": {X: frame, Y: 0, W: frame, H: frame, Width: frame, Height: frame},
		},
	}
}
