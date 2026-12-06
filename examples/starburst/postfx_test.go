package main

import (
	"image/color"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/gametest"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestArenaPostFXOverMountsAroundCanvasAndExcludesHUD(t *testing.T) {
	app, gc := startStarburst(t)

	over := app.FindMounted("id:arena-postfx")
	if over.Shader == nil {
		t.Fatal("arena-postfx mounted no shader")
	}
	if over.Shader.Role != nsgotest.ShaderEffect || !over.Shader.WGSL {
		t.Fatalf("arena-postfx shader role=%v WGSL=%v, want ShaderEffect WGSL=true", over.Shader.Role, over.Shader.WGSL)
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
