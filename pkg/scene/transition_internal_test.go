package scene

import (
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestManagerOffscreenTransitionReuseAndZeroLeaks(t *testing.T) {
	prog, err := core.CompileShader(`package main
var Progress float
func Fragment(dst vec4, pos vec2) vec4 {
	sz := max(rectSize(), vec2(1))
	uv := clamp(pos/sz, vec2(0), vec2(0.999999))
	return mix(image0At(uv*image0Size()), image1At(uv*image1Size()), clamp(Progress, 0, 1))
}
`)
	if errors.Is(err, errors.ErrUnsupported) {
		t.Skip("shaders disabled under nsgo_noshader")
	}
	if err != nil {
		t.Fatalf("CompileShader: %v", err)
	}

	sceneA := &Controller{
		Draw: func(d *core.Drawing, _ float64) { d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 32, 16) },
	}
	sceneB := &Controller{
		Draw: func(d *core.Drawing, _ float64) { d.SetFillColor(core.RGB(0x0000ff)).FillRect(0, 0, 32, 16) },
	}

	t.Run("completion_and_interruption_release_offscreens", func(t *testing.T) {
		var mgr *Manager
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = NewManager(cx)
			mgr.Switch(sceneA, nil)
			return core.Canvas{
				TestID: "stage",
				Style:  core.Style{Width: core.Pt(32), Height: core.Pt(16)},
				Draw:   func(d *core.Drawing, size core.Size) { mgr.Draw(d, size, 0) },
			}
		})

		sharedTr := ShaderTransition(200*time.Millisecond, prog, nil)

		// 1. Run transition to completion: verify offscreen IDs are reused across frames and released on completion.
		app.Post(func() { mgr.Switch(sceneB, sharedTr) })
		app.Settle()
		app.Advance(50 * time.Millisecond)

		at := mgr.trans
		if at == nil || at.oldOff == nil || at.newOff == nil || at.scope == nil {
			t.Fatal("expected activeTransition offscreens to be allocated after draw")
		}
		oldOff, newOff, scope := at.oldOff, at.newOff, at.scope
		oldID, newID := oldOff.ID(), newOff.ID()
		ver1 := oldOff.Version()

		// Next frame must reuse the exact same offscreen IDs with incremented versions.
		app.Advance(50 * time.Millisecond)
		if mgr.trans.oldOff != oldOff || mgr.trans.newOff != newOff || oldOff.ID() != oldID || newOff.ID() != newID {
			t.Fatal("offscreen canvases were recreated instead of reused across frames")
		}
		if oldOff.Version() <= ver1 {
			t.Fatalf("offscreen version did not advance: %d -> %d", ver1, oldOff.Version())
		}

		// Finish transition: both offscreens must be released and transition scope disposed.
		app.Advance(120 * time.Millisecond)
		if !oldOff.Released() || !newOff.Released() || !scope.Disposed() {
			t.Fatalf("after completion: oldRel=%v newRel=%v scopeDisp=%v, want all true",
				oldOff.Released(), newOff.Released(), scope.Disposed())
		}

		// 2. Reuse the same *Transition for Dissolve & interrupt mid-flight with PushWithTransition: must release cleanly.
		diss := Dissolve(200*time.Millisecond, nil, 0.2)
		app.Post(func() { mgr.Switch(sceneA, diss) })
		app.Settle()
		app.Advance(60 * time.Millisecond)

		at2 := mgr.trans
		if at2 == nil || at2.oldOff == nil || at2.newOff == nil || at2.scope == nil {
			t.Fatal("expected Dissolve offscreens to be allocated at p>0")
		}
		oldOff2, newOff2, scope2 := at2.oldOff, at2.newOff, at2.scope

		// Interrupt with PushWithTransition(sceneB, sharedTr).
		app.Post(func() { mgr.PushWithTransition(sceneB, sharedTr) })
		app.Settle()
		if !oldOff2.Released() || !newOff2.Released() || !scope2.Disposed() {
			t.Fatalf("after interruption: oldRel=%v newRel=%v scopeDisp=%v, want all true",
				oldOff2.Released(), newOff2.Released(), scope2.Disposed())
		}

		// Interrupt push transition with PopWithTransition(nil).
		app.Advance(50 * time.Millisecond)
		at3 := mgr.trans
		oldOff3, newOff3, scope3 := at3.oldOff, at3.newOff, at3.scope
		app.Post(func() { mgr.PopWithTransition(nil) })
		app.Settle()
		if !oldOff3.Released() || !newOff3.Released() || !scope3.Disposed() {
			t.Fatalf("after PopWithTransition interrupt: oldRel=%v newRel=%v scopeDisp=%v",
				oldOff3.Released(), newOff3.Released(), scope3.Disposed())
		}
	})

	t.Run("manager_disposal_releases_offscreens", func(t *testing.T) {
		var shown *core.Signal[bool]
		var mgr *Manager
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			shown = core.NewSignal(cx, true)
			return core.Show{
				When: shown.Get,
				Then: func(scx *core.Scope) core.Node {
					mgr = NewManager(scx)
					mgr.Switch(sceneA, nil)
					return core.Canvas{
						TestID: "stage",
						Style:  core.Style{Width: core.Pt(32), Height: core.Pt(16)},
						Draw:   func(d *core.Drawing, size core.Size) { mgr.Draw(d, size, 0) },
					}
				},
			}
		})

		app.Post(func() { mgr.Switch(sceneB, ShaderTransition(300*time.Millisecond, prog, nil)) })
		app.Settle()
		app.Advance(60 * time.Millisecond)

		oldOff, newOff, scope := mgr.trans.oldOff, mgr.trans.newOff, mgr.trans.scope
		if oldOff == nil || newOff == nil || scope == nil {
			t.Fatal("offscreens not allocated before Manager disposal")
		}

		app.Post(func() { shown.Set(false) })
		app.Settle()
		if !oldOff.Released() || !newOff.Released() || !scope.Disposed() {
			t.Fatalf("after Manager disposal: oldRel=%v newRel=%v scopeDisp=%v",
				oldOff.Released(), newOff.Released(), scope.Disposed())
		}
	})
}
