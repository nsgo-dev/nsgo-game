package editor_test

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type pickFixtureGame struct {
	mu           sync.Mutex
	cam2D        *tilemap.Camera
	scene        *scene.Scene
	world        *entities.World
	physics      *physics.World
	loop         *gameloop.Loop
	bridge       *gamemcp.Bridge
	spriteEntity func(*sprite.Sprite) entities.Entity
	knight       entities.Entity
	slime        entities.Entity
	crate        entities.Entity
}

func newPickFixtureGame(t *testing.T) (*pickFixtureGame, *sceneformat.SceneDoc) {
	t.Helper()

	doc, err := sceneformat.Parse([]byte(`version: 2
name: Pick Level
virtualWidth: 640
virtualHeight: 360
backgroundColor: "#141824"
layers:
  - name: actors
    space: world
    order: 10
    objects:
      - id: knight
        name: Knight
        x: 200
        y: 180
        z: 10
      - id: slime
        name: Slime
        x: 200
        y: 180
        z: 5
      - id: crate
        name: Crate
        x: 200
        y: 180
        z: 1
`))
	if err != nil {
		t.Fatalf("parse pick fixture scene: %v", err)
	}

	cam := &tilemap.Camera{X: 320, Y: 180, Zoom: 1, Width: 640, Height: 360}
	sc := scene.NewScene(cam)
	actorsLayer := scene.NewLayer("actors", scene.SpaceWorld, 10)

	w := entities.NewWorld()
	spawned, err := sceneformat.SpawnEntities(doc, w)
	if err != nil {
		t.Fatalf("SpawnEntities: %v", err)
	}
	knight := spawned["knight"]
	slime := spawned["slime"]
	crate := spawned["crate"]

	// Place overlapping sprites for slime (Z=5) and knight (Z=10) at (200, 180),
	// and a physics body for crate overlapping the same point.
	slimeSp := sprite.NewSprite(sprite.Frame{Name: "slime", W: 32, H: 32, Width: 32, Height: 32})
	slimeSp.X, slimeSp.Y = 200, 180
	slimeSp.OriginX, slimeSp.OriginY = 16, 16
	slimeSp.Z = 5

	knightSp := sprite.NewSprite(sprite.Frame{Name: "knight", W: 32, H: 32, Width: 32, Height: 32})
	knightSp.X, knightSp.Y = 200, 180
	knightSp.OriginX, knightSp.OriginY = 16, 16
	knightSp.Z = 10

	actorsLayer.AddBatch(&sprite.Batch{Sprites: []*sprite.Sprite{&slimeSp, &knightSp}})
	sc.AddLayer(actorsLayer)

	pw := &physics.World{}
	crateBody := physics.NewBoxBody(184, 164, 32, 32)
	crateBody.Tag = "crate"
	crateBody.UserData = crate
	pw.Add(crateBody)

	loop := &gameloop.Loop{
		Rate: 60,
		Update: func(dt time.Duration) {
			cam.X += 1.5
		},
	}

	spriteEntity := func(sp *sprite.Sprite) entities.Entity {
		switch sp {
		case &knightSp:
			return knight
		case &slimeSp:
			return slime
		default:
			return entities.Zero
		}
	}

	bridge := gamemcp.New(gamemcp.Config{
		Scene:        sc,
		World:        w,
		Physics:      pw,
		Loop:         loop,
		CameraFunc:   func() *tilemap.Camera { return cam },
		SpriteEntity: spriteEntity,
	})

	return &pickFixtureGame{
		cam2D:        cam,
		scene:        sc,
		world:        w,
		physics:      pw,
		loop:         loop,
		bridge:       bridge,
		spriteEntity: spriteEntity,
		knight:       knight,
		slime:        slime,
		crate:        crate,
	}, doc
}

func (g *pickFixtureGame) startServer(t *testing.T) sdkmcp.Transport {
	t.Helper()
	srv := editor.NewRemoteBridgeServer(g.bridge, func(fn func()) {
		g.mu.Lock()
		defer g.mu.Unlock()
		fn()
	})
	clientT, serverT := sdkmcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Run(ctx, serverT)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return clientT
}

func TestRemotePickSelectAndAltClickCycleOverlappingHits(t *testing.T) {
	fg, doc := newPickFixtureGame(t)
	ed, err := editor.New(doc, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	ed.RemoteRefreshInterval = 5 * time.Second
	t.Cleanup(func() { _ = ed.Close() })

	if err := ed.ConnectRemote(context.Background(), fg.startServer(t)); err != nil {
		t.Fatalf("ConnectRemote: %v", err)
	}
	ed.SetSceneTreeTab(editor.SceneTreeLocal)
	ed.SetRemotePickMode(true)
	if !ed.RemotePickMode() {
		t.Fatal("RemotePickMode() = false, want true")
	}

	knightRef := gamemcp.FormatEntityRef(fg.knight)
	slimeRef := gamemcp.FormatEntityRef(fg.slime)
	crateRef := gamemcp.FormatEntityRef(fg.crate)

	// Plain click at (200, 180) picks topmost hit (Knight), switches to Remote tab, and inspects it.
	ed.HandleCanvasPressWithModifiers(200, 180, false, false, false)
	if ed.SceneTreeTab() != editor.SceneTreeRemote {
		t.Fatalf("SceneTreeTab = %v, want SceneTreeRemote", ed.SceneTreeTab())
	}
	snap := ed.RemoteSnapshot()
	if snap.SelectedRef != knightRef || snap.Inspected == nil || snap.Inspected.Ref != knightRef {
		t.Fatalf("after plain click: selected=%q inspected=%+v, want knight %q", snap.SelectedRef, snap.Inspected, knightRef)
	}
	if len(ed.RemotePickHits()) != 3 {
		t.Fatalf("RemotePickHits len = %d, want 3 overlapping hits", len(ed.RemotePickHits()))
	}

	// Alt-click cycles to 2nd overlapping hit (Slime).
	ed.HandleCanvasPressWithModifiers(200, 180, false, false, true)
	snap = ed.RemoteSnapshot()
	if snap.SelectedRef != slimeRef || snap.Inspected == nil || snap.Inspected.Ref != slimeRef {
		t.Fatalf("after 1st Alt-click: selected=%q, want slime %q", snap.SelectedRef, slimeRef)
	}

	// Second Alt-click cycles to 3rd overlapping hit (Crate physics body).
	ed.HandleCanvasPressWithModifiers(200, 180, false, false, true)
	snap = ed.RemoteSnapshot()
	if snap.SelectedRef != crateRef || snap.Inspected == nil || snap.Inspected.Ref != crateRef {
		t.Fatalf("after 2nd Alt-click: selected=%q, want crate %q", snap.SelectedRef, crateRef)
	}

	// Third Alt-click wraps around back to topmost hit (Knight).
	ed.HandleCanvasPressWithModifiers(200, 180, false, false, true)
	snap = ed.RemoteSnapshot()
	if snap.SelectedRef != knightRef {
		t.Fatalf("after 3rd Alt-click: selected=%q, want knight %q", snap.SelectedRef, knightRef)
	}

	// Clicking empty space clears selection.
	ed.HandleCanvasPressWithModifiers(20, 20, false, false, false)
	snap = ed.RemoteSnapshot()
	if snap.SelectedRef != "" || snap.Inspected != nil {
		t.Fatalf("after empty click: selected=%q inspected=%+v, want empty", snap.SelectedRef, snap.Inspected)
	}
}

func TestRemotePick2DCanvasWithLetterboxedViewport(t *testing.T) {
	fg, doc := newPickFixtureGame(t)
	// Configure a letterboxed viewport (640x360 virtual inside a 1280x960 window -> 120pt top/bottom bars, 2x scale)
	// so window coordinates differ from virtual game coordinates.
	vp := screen.Viewport{Width: 640, Height: 360, Mode: screen.ModeFit}
	fg.bridge = gamemcp.New(gamemcp.Config{
		Scene:        fg.scene,
		World:        fg.world,
		Physics:      fg.physics,
		Loop:         fg.loop,
		Viewport:     &vp,
		ViewSizeFunc: func() core.Size { return core.Size{Width: 1280, Height: 960} },
		CameraFunc:   func() *tilemap.Camera { return fg.cam2D },
		SpriteEntity: fg.spriteEntity,
	})

	ed, err := editor.New(doc, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	ed.RemoteRefreshInterval = 5 * time.Second
	t.Cleanup(func() { _ = ed.Close() })

	if err := ed.ConnectRemote(context.Background(), fg.startServer(t)); err != nil {
		t.Fatalf("ConnectRemote: %v", err)
	}
	ed.SetRemotePickMode(true)

	// Clicking virtual game coordinate (200, 180) on the editor's 2D canvas must pick the knight sprite
	// at world (200, 180) rather than double-mapping through the game's 1280x960 letterboxed window.
	ed.HandleCanvasPressWithModifiers(200, 180, false, false, false)
	knightRef := gamemcp.FormatEntityRef(fg.knight)
	snap := ed.RemoteSnapshot()
	if snap.SelectedRef != knightRef {
		t.Fatalf("letterboxed 2D canvas pick selected=%q, want knight %q", snap.SelectedRef, knightRef)
	}
}

func TestRemoteFreeCamera2DPanZoomAnd3DFlyRestore(t *testing.T) {
	// 1. 2D Free camera: pan, zoom, step game while overridden, then restore exact camera.
	fg, doc := newPickFixtureGame(t)
	ed, err := editor.New(doc, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	ed.RemoteRefreshInterval = 5 * time.Second
	t.Cleanup(func() { _ = ed.Close() })

	if err := ed.ConnectRemote(context.Background(), fg.startServer(t)); err != nil {
		t.Fatalf("ConnectRemote: %v", err)
	}

	if err := ed.SetRemoteFreeCamera(true); err != nil {
		t.Fatalf("SetRemoteFreeCamera(true): %v", err)
	}
	if !ed.RemoteFreeCamera() || ed.RemoteFreeCameraMode() != "2d" {
		t.Fatalf("freeCam active=%v mode=%q, want true/2d", ed.RemoteFreeCamera(), ed.RemoteFreeCameraMode())
	}

	if err := ed.RemotePanCamera2D(-40, 20); err != nil {
		t.Fatalf("RemotePanCamera2D: %v", err)
	}
	if err := ed.RemoteZoomCamera2D(320, 180, 2.0); err != nil {
		t.Fatalf("RemoteZoomCamera2D: %v", err)
	}

	fg.mu.Lock()
	override2D := fg.bridge.Camera()
	origCamX, origCamY, origCamZoom := fg.cam2D.X, fg.cam2D.Y, fg.cam2D.Zoom
	overX, overY, overZoom := override2D.X, override2D.Y, override2D.Zoom
	fg.mu.Unlock()

	if origCamX != 320 || origCamY != 180 || origCamZoom != 1 {
		t.Fatalf("game 2D camera mutated while overridden: (%v, %v, zoom=%v)", origCamX, origCamY, origCamZoom)
	}
	if !(math.Abs(float64(overX-360)) <= 1e-3) || !(math.Abs(float64(overY-160)) <= 1e-3) || !(math.Abs(float64(overZoom-2.0)) <= 1e-3) {
		t.Fatalf("override 2D camera = (%v, %v, zoom=%v), want (360, 160, zoom=2)", overX, overY, overZoom)
	}

	// Step remote game while overridden: game camera advances unaffected.
	if _, err := ed.RemoteStep(4); err != nil {
		t.Fatalf("RemoteStep: %v", err)
	}
	if err := ed.SetRemoteFreeCamera(false); err != nil {
		t.Fatalf("SetRemoteFreeCamera(false): %v", err)
	}
	if ed.RemoteFreeCamera() {
		t.Fatal("RemoteFreeCamera() = true after disable")
	}
	fg.mu.Lock()
	restored2D := fg.bridge.Camera()
	fg.mu.Unlock()
	if restored2D != fg.cam2D || !(math.Abs(float64(fg.cam2D.X-326)) <= 1e-3) {
		t.Fatalf("restored 2D camera = %p (X=%v), want gameCam %p (X=326)", restored2D, fg.cam2D.X, fg.cam2D)
	}

	// 2. 3D Free camera: fly look, fly move, and disconnect restores game camera.
	cam3D := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2, Z: 10}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	origPos3D, origRot3D := cam3D.Pos, cam3D.Rot
	var mu3D sync.Mutex
	bridge3D := gamemcp.New(gamemcp.Config{
		Camera3DFunc: func() *scene3d.Camera { return cam3D },
	})
	srv3D := editor.NewRemoteBridgeServer(bridge3D, func(fn func()) {
		mu3D.Lock()
		defer mu3D.Unlock()
		fn()
	})
	c3, s3 := sdkmcp.NewInMemoryTransports()
	ctx3, cancel3 := context.WithCancel(context.Background())
	done3 := make(chan struct{})
	go func() {
		defer close(done3)
		_ = srv3D.Run(ctx3, s3)
	}()
	t.Cleanup(func() {
		cancel3()
		<-done3
	})

	if err := ed.ConnectRemote(context.Background(), c3); err != nil {
		t.Fatalf("ConnectRemote 3D: %v", err)
	}
	if err := ed.SetRemoteFreeCamera(true); err != nil {
		t.Fatalf("SetRemoteFreeCamera(true) 3D: %v", err)
	}
	if ed.RemoteFreeCameraMode() != "3d" {
		t.Fatalf("3D free cam mode = %q, want 3d", ed.RemoteFreeCameraMode())
	}
	ed.FlySpeed3D = 10
	if err := ed.RemoteFlyMove3D(0, 0, 1, false, 500*time.Millisecond); err != nil {
		t.Fatalf("RemoteFlyMove3D: %v", err)
	}
	if err := ed.RemoteFlyLook3D(50, -25); err != nil {
		t.Fatalf("RemoteFlyLook3D: %v", err)
	}

	mu3D.Lock()
	over3D := bridge3D.Camera3D()
	overPosZ := over3D.Pos.Z
	mu3D.Unlock()
	if !(math.Abs(float64(overPosZ-5.0)) <= 0.05) {
		t.Fatalf("3D fly forward Z = %v, want ~5.0", overPosZ)
	}
	if cam3D.Pos != origPos3D || cam3D.Rot != origRot3D {
		t.Fatalf("game 3D camera mutated while overridden: pos=%+v rot=%+v", cam3D.Pos, cam3D.Rot)
	}

	// DisconnectRemote restores the game's 3D camera automatically.
	if err := ed.DisconnectRemote(); err != nil {
		t.Fatalf("DisconnectRemote 3D: %v", err)
	}
	mu3D.Lock()
	afterDisc := bridge3D.Camera3D()
	mu3D.Unlock()
	if afterDisc != cam3D {
		t.Fatalf("bridge3D.Camera3D() after disconnect = %p, want %p", afterDisc, cam3D)
	}
}

// TestRemotePickPlayBarBeforeAfterScreenshots captures before and after screenshots
// of the Remote Play bar (with Select and Free camera toggles) and a picked entity
// highlighted in the viewport, Remote tree, and live inspector.
func TestRemotePickPlayBarBeforeAfterScreenshots(t *testing.T) {
	fg, doc := newPickFixtureGame(t)
	ed, err := editor.New(doc, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	ed.RemoteRefreshInterval = 5 * time.Second
	ed.SetAppearance(editor.AppearanceDark)
	_ = ed.SetLanguage(editor.LanguageEnglish)
	t.Cleanup(func() { _ = ed.Close() })

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900))

	if err := ed.ConnectRemote(context.Background(), fg.startServer(t)); err != nil {
		t.Fatalf("ConnectRemote: %v", err)
	}
	settleRemoteUntil(t, app, "remote connected with Play bar toggles", func() bool {
		return ed.RemoteConnected() && len(ed.RemoteSnapshot().Entities) == 3
	})
	app.Find("id:remote-play-bar")
	app.Find("id:remote-pick-toggle")
	app.Find("id:remote-free-camera-toggle")

	// Before screenshot: Play bar with Select & Free camera toggles, nothing picked yet.
	app.Screenshot("remote-playbar-before-pick")

	// Enable Select mode and click the overlapping entity stack to pick Knight.
	app.Post(func() {
		ed.SetRemotePickMode(true)
	})
	app.Settle()

	hit, err := ed.RemotePickAt(200, 180, false)
	if err != nil {
		t.Fatalf("RemotePickAt: %v", err)
	}
	if hit == nil || hit.ObjectRef != "knight" {
		t.Fatalf("picked hit = %+v, want knight", hit)
	}
	settleRemoteUntil(t, app, "picked knight inspected in remote tree and inspector", func() bool {
		snap := ed.RemoteSnapshot()
		return snap.Inspected != nil && snap.SelectedRef == gamemcp.FormatEntityRef(fg.knight)
	})

	// After screenshot: Select toggle active, picked Knight highlighted in viewport, Remote tree, and live inspector.
	app.Screenshot("remote-playbar-after-pick")
}
