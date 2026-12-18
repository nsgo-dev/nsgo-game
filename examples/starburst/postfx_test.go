package main

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const postfxScreenshotDir = "../../docs/screenshots/postfx-over-starburst"

func TestArenaPostFXOverMountsAroundCanvasAndExcludesHUD(t *testing.T) {
	app, gc := startStarburst(t)

	over := app.FindMounted("id:arena-postfx")
	if over.Shader == nil {
		t.Fatal("arena-postfx mounted no shader")
	}
	if over.Shader.Role != nsgotest.ShaderEffect || over.Shader.WGSL {
		t.Fatalf("arena-postfx shader role=%v WGSL=%v, want Kage ShaderEffect (WGSL=false)", over.Shader.Role, over.Shader.WGSL)
	}
	if over.Shader.Pictures == 0 {
		t.Fatal("arena-postfx shader does not sample children")
	}
	if over.Shader.Overflow != 8 {
		t.Fatalf("arena-postfx Overflow = %v, want 8", over.Shader.Overflow)
	}
	if len(over.Shader.Nodes) < 7 {
		t.Fatalf("arena-postfx animated node count = %d, want >= 7 (Shake + Flash)", len(over.Shader.Nodes))
	}

	// Verify arena-canvas is inside arena-postfx while HUD controls stay outside it.
	var contains func(v *nsgotest.View, testID string) bool
	contains = func(v *nsgotest.View, testID string) bool {
		if v == nil {
			return false
		}
		if v.Props.TestID == testID {
			return true
		}
		for _, c := range v.Children {
			if contains(c, testID) {
				return true
			}
		}
		return false
	}
	if !contains(over, "arena-canvas") {
		t.Fatal("arena-canvas is not a descendant of arena-postfx")
	}
	if contains(over, "btn-stress") {
		t.Fatal("HUD button btn-stress should be outside arena-postfx")
	}

	// Trigger Nova and render the canvas frame through arenaPostFX().Reference to verify visible shake + flash output.
	app.Post(func() {
		gc.Loop.SetPaused(true)
		gc.Arena.TriggerNova()
		gc.Arena.Step(FixedDT)
		gc.frameSig.Set(gc.frameSig.GetUntracked() + 1)
		gc.syncUI()
	})
	app.Settle()

	if off := gc.Arena.Camera.ShakeOffset(); off.X != 0 || off.Y != 0 {
		t.Fatalf("Camera.ShakeOffset = %+v, want zero while postfx.Over drives screen shake", off)
	}

	canvas := app.Find("arena-canvas")
	before := gametest.RenderOps(480, 270, canvas.Drawing, gametest.RenderOptions{
		Background: color.RGBA{R: 0x04, G: 0x07, B: 0x0E, A: 0xFF},
	})
	after, err := arenaPostFX().Reference(before, 480, 270, []core.Uniforms{
		{"Amplitude": 7.0, "Time": 0.04, "Frequency": 12.0, "Phase": []float64{0.3, 1.1, 2.2, 0.7}},
		{"Amount": 0.28, "Color": core.RGB(0x38BDF8)},
	})
	if err != nil {
		t.Fatalf("arenaPostFX().Reference failed: %v", err)
	}
	changed := 0
	for i := 0; i < len(before.Pix); i += 4 {
		if before.Pix[i] != after.Pix[i] || before.Pix[i+1] != after.Pix[i+1] || before.Pix[i+2] != after.Pix[i+2] {
			changed++
		}
	}
	if changed < 480*270/2 {
		t.Fatalf("postfx shake+flash changed only %d pixels, want visible full-canvas change", changed)
	}

	// Advance frame clock to confirm animated uniforms run without error.
	app.Advance(100 * time.Millisecond)
}

func scaleNearest2x(src *image.RGBA) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w*2, h*2))
	for y := range h {
		for x := range w {
			c := src.RGBAAt(x, y)
			dst.SetRGBA(x*2, y*2, c)
			dst.SetRGBA(x*2+1, y*2, c)
			dst.SetRGBA(x*2, y*2+1, c)
			dst.SetRGBA(x*2+1, y*2+1, c)
		}
	}
	return dst
}

func writePostFXScreenshotPNG(t *testing.T, path string, img *image.RGBA) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(path), err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	if err := png.Encode(f, img); err != nil {
		_ = f.Close()
		t.Fatalf("encode %s: %v", path, err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close %s: %v", path, err)
	}
}

// TestArenaPostFXOverScreenshots renders the Starburst arena canvas during an active Nova pulse before and after its postfx.Over chain (ShakeEffect + FlashEffect), optionally updating docs/screenshots/postfx-over-starburst when UPDATE_POSTFX_SCREENSHOTS=1.
func TestArenaPostFXOverScreenshots(t *testing.T) {
	app, gc := startStarburst(t, nsgotest.Size(core.Points(VirtualWidth), core.Points(VirtualHeight)), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	app.Post(func() {
		gc.Loop.SetPaused(true)
		gc.Arena.SetStressMode(true)
		for range 55 {
			gc.Arena.Step(FixedDT)
		}
		gc.Arena.TriggerNova()
		for range 4 {
			gc.Arena.Step(FixedDT)
		}
		gc.frameSig.Set(gc.frameSig.GetUntracked() + 1)
		gc.syncUI()
	})
	app.Settle()

	canvas := app.Find("arena-canvas")
	w, h := int(VirtualWidth), int(VirtualHeight)
	before := gametest.RenderOps(w, h, canvas.Drawing, gametest.RenderOptions{
		Background: color.RGBA{R: 0x04, G: 0x07, B: 0x0E, A: 0xFF},
	})
	after, err := arenaPostFX().Reference(before, w, h, []core.Uniforms{
		{"Amplitude": 7.0, "Time": 0.04, "Frequency": 12.0, "Phase": []float64{0.3, 1.1, 2.2, 0.7}},
		{"Amount": 0.28, "Color": core.RGB(0x38BDF8)},
	})
	if err != nil {
		t.Fatalf("arenaPostFX().Reference failed: %v", err)
	}

	changed := 0
	for i := 0; i < len(before.Pix); i += 4 {
		if before.Pix[i] != after.Pix[i] || before.Pix[i+1] != after.Pix[i+1] || before.Pix[i+2] != after.Pix[i+2] {
			changed++
		}
	}
	if changed < w*h/2 {
		t.Fatalf("postfx shake+flash changed only %d pixels, want visible full-canvas change", changed)
	}

	if os.Getenv("UPDATE_POSTFX_SCREENSHOTS") == "1" {
		writePostFXScreenshotPNG(t, filepath.Join(postfxScreenshotDir, "before.png"), scaleNearest2x(before))
		writePostFXScreenshotPNG(t, filepath.Join(postfxScreenshotDir, "after.png"), scaleNearest2x(after))
	}
}
