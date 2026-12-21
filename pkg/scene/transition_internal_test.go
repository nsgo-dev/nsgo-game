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

	t.Run("mid_transition_canvas_resize_reuses_and_releases_offscreens", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			tr   func() *Transition
		}{
			{"Dissolve", func() *Transition { return Dissolve(200*time.Millisecond, nil, 0.2) }},
			{"ShaderTransition", func() *Transition { return ShaderTransition(200*time.Millisecond, prog, nil) }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var (
					mgr  *Manager
					size *core.Signal[core.Size]
				)
				app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
					size = core.NewSignal(cx, core.Size{Width: 32, Height: 16})
					mgr = NewManager(cx)
					mgr.Switch(sceneA, nil)
					return core.Canvas{
						TestID: "stage",
						StyleFunc: func() core.Style {
							sz := size.Get()
							return core.Style{Width: core.Pt(sz.Width), Height: core.Pt(sz.Height)}
						},
						Draw: func(d *core.Drawing, sz core.Size) { mgr.Draw(d, sz, 0) },
					}
				})

				app.Post(func() {
					mgr.Switch(sceneB, tc.tr())
				})
				app.Settle()
				app.Advance(50 * time.Millisecond)

				oldOff, newOff, scope := mgr.trans.oldOff, mgr.trans.newOff, mgr.trans.scope
				if oldOff == nil || newOff == nil || scope == nil {
					t.Fatal("offscreens not allocated before resize")
				}
				oldID, newID := oldOff.ID(), newOff.ID()

				// Resize canvas mid-transition: must reuse the exact same offscreen IDs and update their logical size.
				app.Post(func() { size.Set(core.Size{Width: 64, Height: 48}) })
				app.Settle()
				app.Advance(50 * time.Millisecond)

				if mgr.trans.oldOff != oldOff || mgr.trans.newOff != newOff || oldOff.ID() != oldID || newOff.ID() != newID {
					t.Fatal("offscreens recreated on resize instead of resized in place")
				}
				if got := oldOff.Size(); got != (core.Size{Width: 64, Height: 48}) {
					t.Fatalf("resized offscreen size = %+v, want 64x48", got)
				}

				app.Advance(120 * time.Millisecond)
				if !oldOff.Released() || !newOff.Released() || !scope.Disposed() {
					t.Fatalf("after completion: oldRel=%v newRel=%v scopeDisp=%v",
						oldOff.Released(), newOff.Released(), scope.Disposed())
				}
			})
		}
	})

	t.Run("reentrant_transition_in_exit_or_resume_drains_cleanly_on_interrupt_and_chains_on_timer", func(t *testing.T) {
		var (
			mgr    *Manager
			scopes = map[string]*core.Scope{}
			trRefs []*activeTransition
		)
		var sceneC, sceneD *Controller
		sceneC = &Controller{
			Enter: func(cx *core.Scope) { scopes["C"] = cx },
			Draw:  func(d *core.Drawing, _ float64) { d.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, 32, 16) },
		}
		sceneD = &Controller{
			Enter: func(cx *core.Scope) { scopes["D"] = cx },
			Draw:  func(d *core.Drawing, _ float64) { d.SetFillColor(core.RGB(0xffff00)).FillRect(0, 0, 32, 16) },
		}
		chainOnExit := &Controller{
			Enter: func(cx *core.Scope) { scopes["chainExit"] = cx },
			Exit: func() {
				// Re-entrantly starts a ShaderTransition during Exit!
				mgr.Switch(sceneC, ShaderTransition(200*time.Millisecond, prog, nil))
				if mgr.trans != nil {
					trRefs = append(trRefs, mgr.trans)
				}
			},
			Draw: func(d *core.Drawing, _ float64) { d.SetFillColor(core.RGB(0xff0000)).FillRect(0, 0, 32, 16) },
		}

		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			mgr = NewManager(cx)
			mgr.Switch(chainOnExit, nil)
			return core.Canvas{
				TestID: "stage",
				Style:  core.Style{Width: core.Pt(32), Height: core.Pt(16)},
				Draw:   func(d *core.Drawing, size core.Size) { mgr.Draw(d, size, 0) },
			}
		})

		// 1. Interrupting Switch drains the re-entrant transition started inside chainOnExit.Exit cleanly!
		app.Post(func() { mgr.Switch(sceneB, ShaderTransition(200*time.Millisecond, prog, nil)) })
		app.Settle()
		app.Advance(50 * time.Millisecond)
		firstTrans := mgr.trans

		app.Post(func() { mgr.Switch(sceneD, nil) })
		app.Settle()

		if mgr.Transitioning() || mgr.Current() != sceneD {
			t.Fatalf("after interrupting Switch with re-entrant Exit transition: trans=%v cur==D:%v",
				mgr.Transitioning(), mgr.Current() == sceneD)
		}
		if !scopes["chainExit"].Disposed() || !scopes["C"].Disposed() || scopes["D"].Disposed() {
			t.Fatalf("scopes after drained interrupt: chainExit=%v C=%v D=%v",
				scopes["chainExit"].Disposed(), scopes["C"].Disposed(), scopes["D"].Disposed())
		}
		if firstTrans.scope != nil && !firstTrans.scope.Disposed() {
			t.Fatal("first transition scope leaked on interrupt")
		}
		for i, tr := range trRefs {
			if tr.scope != nil && !tr.scope.Disposed() {
				t.Fatalf("re-entrant transition %d scope leaked on interrupt", i)
			}
		}

		// 2. Natural timer completion preserves a chained transition started in Resume!
		var resumeChained bool
		baseChain := &Controller{
			Enter: func(cx *core.Scope) { scopes["baseChain"] = cx },
			Resume: func() {
				resumeChained = true
				mgr.Switch(sceneD, Crossfade(200*time.Millisecond))
			},
			Draw: func(d *core.Drawing, _ float64) { d.SetFillColor(core.RGB(0x112233)).FillRect(0, 0, 32, 16) },
		}
		ov := &Controller{
			Transparent: true,
			Enter:       func(cx *core.Scope) { scopes["ov"] = cx },
		}
		app.Post(func() {
			mgr.Switch(baseChain, nil)
			mgr.Push(ov)
			mgr.PopWithTransition(Crossfade(100 * time.Millisecond))
		})
		app.Settle()
		app.Advance(120 * time.Millisecond) // natural timer completion triggers baseChain.Resume -> Switch(sceneD, Crossfade(200ms))

		if !resumeChained || !mgr.Transitioning() || mgr.Current() != sceneD || !scopes["ov"].Disposed() {
			t.Fatalf("natural completion chained transition: chained=%v trans=%v cur==D:%v ovDisp=%v",
				resumeChained, mgr.Transitioning(), mgr.Current() == sceneD, scopes["ov"].Disposed())
		}
		app.Advance(220 * time.Millisecond)
		if mgr.Transitioning() || !scopes["baseChain"].Disposed() {
			t.Fatalf("chained transition did not complete cleanly: trans=%v baseDisp=%v",
				mgr.Transitioning(), scopes["baseChain"].Disposed())
		}
	})
}
