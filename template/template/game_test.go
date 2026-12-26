package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

const step = time.Second / 60

func launch(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *starterGame) {
	t.Helper()
	var g *starterGame
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return root(cx, func(sg *starterGame) { g = sg })
	}, opts...)
	if g == nil {
		t.Fatal("the game did not start")
	}
	return app, g
}

func startGame(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *starterGame) {
	t.Helper()
	app, g := launch(t, opts...)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
	}
	return app, g
}

func TestGameAdvancesAndDrawsSprite(t *testing.T) {
	app, _ := startGame(t)
	app.Find("text:Score: 0")

	firstView := app.Find("game-canvas")
	first, ok := spriteDrawOp(firstView.Drawing)
	if !ok {
		t.Fatal("expected initial canvas drawing to include a sprite DrawImageFrom op")
	}

	app.Advance(500 * time.Millisecond)

	laterView := app.Find("game-canvas")
	later, ok := spriteDrawOp(laterView.Drawing)
	if !ok {
		t.Fatal("expected updated canvas drawing to include a sprite DrawImageFrom op")
	}
	if first.X == later.X && first.Y == later.Y && firstView.Drawing.OpImageIndex(&first) == laterView.Drawing.OpImageIndex(&later) {
		t.Fatalf("expected sprite draw op to change after advancing time, still %+v", later)
	}
}

func TestTapScoresAndResetClearsScore(t *testing.T) {
	app, _ := startGame(t)
	app.Find("text:Score: 0")

	app.Press("game-canvas")
	app.Find("text:Score: 1")

	app.Press("game-canvas")
	app.Find("text:Score: 2")

	app.Press("role:button Reset")
	app.Find("text:Score: 0")
}

func TestDeviceLanguageSelectsChineseStrings(t *testing.T) {
	app, _ := startGame(t, nsgotest.Environment(core.Environment{Locale: "zh-CN"}))
	app.Find("text:得分：0")
	app.Find("text:点击任意位置反向")
	app.Find("role:button 重置")
}

func TestSpriteStaysInsideArenaAndReversesOnTap(t *testing.T) {
	g := newStarterGame(nil)
	g.resize(200, 160)

	vxBefore := g.vx
	g.tap()
	if g.vx != -vxBefore {
		t.Fatalf("vx after tap = %v, want %v", g.vx, -vxBefore)
	}

	half := float32(spriteSize) / 2
	step := time.Second / 60
	for range 600 {
		g.update(step)
		if !(g.x >= half) || !(g.x <= g.width-half) || !(g.y >= half) || !(g.y <= g.height-half) {
			t.Fatalf("sprite left arena: (%v, %v) outside [%v,%v]x[%v,%v]", g.x, g.y, half, g.width-half, half, g.height-half)
		}
	}
}

func spriteDrawOp(d *core.Drawing) (core.DrawOp, bool) {
	for i := range d.Ops {
		if op := d.Ops[i]; op.Kind == core.DrawImage {
			if img := d.Image(&op); img != nil {
				return op, true
			}
		}
	}
	return core.DrawOp{}, false
}

func TestCanvasResolutionScaleFollowsDeviceQuality(t *testing.T) {
	lowApp := nsgotest.Start(t, Root, nsgotest.Environment(core.Environment{
		OS:          core.OSAndroid,
		Idiom:       core.IdiomPhone,
		DeviceModel: "Samsung SM-A045F",
		OSVersion:   core.OSVersion{Major: 33},
	}))
	if got := lowApp.Find("game-canvas").ResolutionScale; got != 0.5 {
		t.Fatalf("low-end Android canvas resolution scale = %v, want 0.5", got)
	}

	highApp := nsgotest.Start(t, Root, nsgotest.Environment(core.Environment{
		OS:          core.OSIOS,
		Idiom:       core.IdiomPhone,
		DeviceModel: "iPhone15,2",
	}))
	if got := highApp.Find("game-canvas").ResolutionScale; got != 1 {
		t.Fatalf("recent iPhone canvas resolution scale = %v, want 1", got)
	}
}
