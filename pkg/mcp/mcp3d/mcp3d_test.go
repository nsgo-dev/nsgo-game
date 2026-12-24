//go:build !release

package mcp3d_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcp3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestAttachNilBridgeIsNoOp(t *testing.T) {
	if err := mcp3d.Attach(nil, mcp3d.Config{}); err != nil {
		t.Fatalf("Attach(nil): %v", err)
	}
}

func TestAttach3DToolsWithNSGoTest(t *testing.T) {
	// Build a 3D scene with hierarchy, tags, sockets, bounds, collider, and drawable material.
	sc := scene3d.NewScene()
	hero := scene3d.NewNode("hero")
	hero.SetPosition(math3d.Vec3{X: 0, Y: 1, Z: 0})
	hero.SetLocalBounds(math3d.AABB{
		Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5},
		Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
	})
	hero.AddTag("player")
	hero.UserData = &sceneformat.ObjectDoc{
		ID:       "hero",
		Model:    "models/hero.glb",
		Material: "materials/hero.material.yaml",
	}
	hero.SetAttachment(scenemodel.AttachmentKey, &scenemodel.Drawable{
		Node:   hero,
		Object: "hero",
		Parts: []scenemodel.Part{{
			Mesh: render3d.Mesh{
				Positions: []math3d.Vec3{
					{X: -0.5, Y: -0.5, Z: 0.5},
					{X: 0.5, Y: -0.5, Z: 0.5},
					{X: 0, Y: 0.5, Z: 0.5},
				},
			},
			Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 0.2, Y: 0.8, Z: 0.4, W: 1},
				Metallic:  0.1,
				Roughness: 0.6,
				AlphaMode: render3d.AlphaOpaque,
			},
		}},
	})
	if err := sc.Root().AddChild(hero); err != nil {
		t.Fatal(err)
	}

	hand := hero.DefineSocket("hand_r", math3d.Transform{
		Pos:   math3d.Vec3{X: 0.4, Y: 0, Z: 0},
		Rot:   math3d.QuatIdentity(),
		Scale: math3d.Vec3One(),
	})
	_ = hand
	sword := scene3d.NewNode("sword")
	sword.SetLocalBounds(math3d.AABB{
		Min: math3d.Vec3{X: -0.1, Y: -0.1, Z: -0.5},
		Max: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.5},
	})
	if err := hero.Attach("hand_r", sword); err != nil {
		t.Fatal(err)
	}

	hiddenNode := scene3d.NewNode("hidden_marker")
	hiddenNode.Visible = false
	if err := sc.Root().AddChild(hiddenNode); err != nil {
		t.Fatal(err)
	}
	sc.UpdateTransforms()

	cam := scene3d.NewPerspectiveCamera(
		math3d.Vec3{X: 0, Y: 1, Z: 6},
		math3d.DegToRad(50),
		16.0/9.0,
		0.1,
		50.0,
	)
	cam.LookAt(math3d.Vec3{X: 0, Y: 1, Z: 0}, math3d.Vec3Up())

	sideCam := scene3d.NewPerspectiveCamera(
		math3d.Vec3{X: 4, Y: 2, Z: 4},
		math3d.DegToRad(45),
		16.0/9.0,
		0.2,
		12.0,
	)
	sideCam.LookAt(math3d.Vec3{X: 0, Y: 1, Z: 0}, math3d.Vec3Up())

	// Build a physics3d world with a ground floor and a dynamic box resting on it.
	pw := physics3d.NewWorld()
	ground := physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
		physics3d.Vec3{X: 0, Y: -0.5, Z: 0},
	)
	ground.Tag = "ground"
	groundBody := pw.AddBody(ground)

	crate := physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{X: 0, Y: 0.55, Z: 0},
		2.0,
	)
	crate.Tag = "crate"
	crateBody := pw.AddBody(crate)

	sensor := physics3d.NewStaticBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 0.75}),
		physics3d.Vec3{X: 3, Y: 1, Z: 0},
	)
	sensor.IsTrigger = true
	sensor.Tag = "goal_zone"
	pw.AddBody(sensor)

	// Step physics so crate settles into contact with ground.
	for range 30 {
		pw.Step(time.Second / 60)
	}

	shotDir := t.TempDir()

	var rootScope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootScope = cx
		bridge, err := mcp.Attach(cx, mcp.Config{ScreenshotDir: shotDir})
		if err != nil {
			t.Errorf("mcp.Attach: %v", err)
			return core.View{}
		}
		if err := mcp3d.Attach(bridge, mcp3d.Config{
			Scene:        sc,
			Camera:       cam,
			ExtraCameras: func() []*scene3d.Camera { return []*scene3d.Camera{sideCam} },
			Physics:      pw,
			ViewSizeFunc: func() core.Size { return core.Size{Width: 320, Height: 180} },
		}); err != nil {
			t.Errorf("mcp3d.Attach: %v", err)
		}
		return core.View{}
	})

	call := func(tool string, args string) (json.RawMessage, error) {
		var raw json.RawMessage
		var err error
		app.Post(func() {
			var payload json.RawMessage
			if args != "" {
				payload = json.RawMessage(args)
			}
			raw, err = automation.Call(rootScope, t.Context(), tool, payload)
		})
		app.Settle()
		return raw, err
	}

	// 1. List nodes (all + filtered).
	raw, err := call(mcp3d.ToolNodesList, `{}`)
	if err != nil {
		t.Fatalf("game3d_nodes_list: %v", err)
	}
	var listRes struct {
		Nodes    []mcp3d.Node `json:"nodes"`
		Total    int          `json:"total"`
		Returned int          `json:"returned"`
	}
	if err := json.Unmarshal(raw, &listRes); err != nil {
		t.Fatalf("unmarshal nodes list: %v (%s)", err, raw)
	}
	if listRes.Total < 5 || listRes.Returned != listRes.Total {
		t.Fatalf("unexpected node counts: total=%d returned=%d", listRes.Total, listRes.Returned)
	}

	raw, err = call(mcp3d.ToolNodesList, `{"tag":"player","visible_only":true}`)
	if err != nil {
		t.Fatalf("filtered nodes list: %v", err)
	}
	if err := json.Unmarshal(raw, &listRes); err != nil {
		t.Fatal(err)
	}
	if len(listRes.Nodes) != 1 || listRes.Nodes[0].Path != "root/hero" {
		t.Fatalf("filtered nodes = %+v, want single root/hero", listRes.Nodes)
	}

	// 2. Inspect hero node (transform, bounds, sockets, model, material, tags, children).
	raw, err = call(mcp3d.ToolNodeInspect, `{"path":"root/hero"}`)
	if err != nil {
		t.Fatalf("game3d_node_inspect: %v", err)
	}
	var heroNode mcp3d.Node
	if err := json.Unmarshal(raw, &heroNode); err != nil {
		t.Fatal(err)
	}
	if heroNode.ID == 0 || heroNode.Model != "models/hero.glb" || heroNode.Material != "materials/hero.material.yaml" {
		t.Fatalf("heroNode metadata = %+v", heroNode)
	}
	if !heroNode.HasBounds || heroNode.MeshCount != 1 || heroNode.TriangleCount != 1 || heroNode.MaterialInfo == nil {
		t.Fatalf("heroNode geometry/material = %+v", heroNode)
	}
	if len(heroNode.Sockets) != 1 || heroNode.Sockets[0].Name != "hand_r" || len(heroNode.Sockets[0].Attached) != 1 || heroNode.Sockets[0].Attached[0] != "root/hero/hand_r/sword" {
		t.Fatalf("heroNode sockets = %+v", heroNode.Sockets)
	}
	if _, err := call(mcp3d.ToolNodeInspect, `{"path":"root/missing"}`); !errors.Is(err, mcp3d.ErrNotFound) {
		t.Fatalf("missing node err = %v, want ErrNotFound", err)
	}

	// 3. Camera pose, projection, and 6 frustum planes.
	raw, err = call(mcp3d.ToolCamera, `{}`)
	if err != nil {
		t.Fatalf("game3d_camera: %v", err)
	}
	var camRes mcp3d.Camera
	if err := json.Unmarshal(raw, &camRes); err != nil {
		t.Fatal(err)
	}
	if camRes.Projection != "perspective" || !(camRes.FOV >= 49.9) || !(camRes.FOV <= 50.1) {
		t.Fatalf("camera projection/fov = %+v", camRes)
	}
	if len(camRes.Frustum) != 6 || camRes.Frustum[0].Name != "left" || camRes.Frustum[5].Name != "far" {
		t.Fatalf("camera frustum = %+v", camRes.Frustum)
	}

	// 4. Raycast from screen center hits hero (scene3d) and crate (physics3d).
	raw, err = call(mcp3d.ToolRaycast, `{"x":160,"y":90,"width":320,"height":180,"all":true}`)
	if err != nil {
		t.Fatalf("screen raycast: %v", err)
	}
	var rayRes struct {
		Hit  *mcp3d.Hit  `json:"hit"`
		Hits []mcp3d.Hit `json:"hits"`
	}
	if err := json.Unmarshal(raw, &rayRes); err != nil {
		t.Fatal(err)
	}
	if rayRes.Hit == nil || len(rayRes.Hits) == 0 {
		t.Fatalf("expected raycast hits, got %s", raw)
	}
	sawHero := false
	for _, h := range rayRes.Hits {
		if h.Source == "scene3d" && h.NodePath == "root/hero" {
			sawHero = true
		}
	}
	if !sawHero {
		t.Fatalf("screen raycast missed root/hero: %+v", rayRes.Hits)
	}

	// World raycast straight down hits the dynamic crate in physics3d.
	raw, err = call(mcp3d.ToolRaycast, `{"origin":{"x":0,"y":3,"z":0},"direction":{"x":0,"y":-1,"z":0},"source":"physics3d"}`)
	if err != nil {
		t.Fatalf("world physics raycast: %v", err)
	}
	if err := json.Unmarshal(raw, &rayRes); err != nil {
		t.Fatal(err)
	}
	if rayRes.Hit == nil || rayRes.Hit.Source != "physics3d" || rayRes.Hit.BodyID != crateBody.ID || rayRes.Hit.BodyTag != "crate" {
		t.Fatalf("physics raycast hit = %+v, want crate body %d", rayRes.Hit, crateBody.ID)
	}

	// Raycast pointing up into empty space returns no hit.
	raw, err = call(mcp3d.ToolRaycast, `{"origin":{"x":0,"y":5,"z":0},"direction":{"x":0,"y":1,"z":0}}`)
	if err != nil {
		t.Fatalf("miss raycast: %v", err)
	}
	rayRes = struct {
		Hit  *mcp3d.Hit  `json:"hit"`
		Hits []mcp3d.Hit `json:"hits"`
	}{}
	if err := json.Unmarshal(raw, &rayRes); err != nil {
		t.Fatal(err)
	}
	if rayRes.Hit != nil || len(rayRes.Hits) != 0 {
		t.Fatalf("expected empty hit, got %+v", rayRes)
	}

	// 5. List physics3d bodies including active contacts.
	raw, err = call(mcp3d.ToolBodiesList, `{}`)
	if err != nil {
		t.Fatalf("game3d_bodies_list: %v", err)
	}
	var bodiesRes struct {
		Bodies         []mcp3d.Body `json:"bodies"`
		Total          int          `json:"total"`
		Returned       int          `json:"returned"`
		ActiveContacts int          `json:"active_contacts"`
	}
	if err := json.Unmarshal(raw, &bodiesRes); err != nil {
		t.Fatal(err)
	}
	if bodiesRes.Total != 3 || bodiesRes.ActiveContacts < 1 {
		t.Fatalf("bodiesRes = total:%d activeContacts:%d", bodiesRes.Total, bodiesRes.ActiveContacts)
	}
	foundCrateContact := false
	for _, b := range bodiesRes.Bodies {
		if b.ID == crateBody.ID {
			if b.Kind != "dynamic" || b.Shape.Kind != "box" {
				t.Fatalf("crate body = %+v", b)
			}
			for _, c := range b.Contacts {
				if c.OtherBodyID == groundBody.ID {
					foundCrateContact = true
				}
			}
		}
	}
	if !foundCrateContact {
		t.Fatalf("expected crate contact with ground body %d, got %+v", groundBody.ID, bodiesRes.Bodies)
	}

	// 6. 3D screenshot PNG with wireframe overlays (bounds, colliders, frusta, grid, axes).
	raw, err = call(mcp3d.ToolScreenshot, `{"width":240,"height":135,"bounds":true,"colliders":true,"frusta":true,"grid":true,"axes":true}`)
	if err != nil {
		t.Fatalf("game3d_screenshot: %v", err)
	}
	var shotRes mcp3d.ScreenshotResult
	if err := json.Unmarshal(raw, &shotRes); err != nil {
		t.Fatal(err)
	}
	if shotRes.Width != 240 || shotRes.Height != 135 || shotRes.Format != "png" || shotRes.Bytes == 0 || shotRes.PNGBase64 == "" {
		t.Fatalf("invalid screenshot metadata: %+v", shotRes)
	}
	if shotRes.OverlaysDrawn.Bounds == 0 || shotRes.OverlaysDrawn.Colliders == 0 || shotRes.OverlaysDrawn.Frusta == 0 || shotRes.OverlaysDrawn.Meshes == 0 || shotRes.OverlaysDrawn.Lines == 0 {
		t.Fatalf("expected non-zero overlay counts, got %+v", shotRes.OverlaysDrawn)
	}
	pngData, err := base64.StdEncoding.DecodeString(shotRes.PNGBase64)
	if err != nil {
		t.Fatalf("decode png_base64: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	if img.Bounds().Dx() != 240 || img.Bounds().Dy() != 135 {
		t.Fatalf("decoded png size = %v, want 240x135", img.Bounds())
	}
	// Verify at least one drawn pixel differs from the background color.
	bg := img.At(0, 0)
	nonBG := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			if img.At(x, y) != bg {
				nonBG++
			}
		}
	}
	if nonBG == 0 {
		t.Fatal("3D wireframe screenshot is blank (all pixels equal background)")
	}

	// Write screenshot to confined ScreenshotDir path, and verify path escapes are rejected.
	raw, err = call(mcp3d.ToolScreenshot, `{"width":160,"height":90,"bounds":true,"path":"captures/frame.png"}`)
	if err != nil {
		t.Fatalf("game3d_screenshot to path: %v", err)
	}
	shotRes = mcp3d.ScreenshotResult{}
	if err := json.Unmarshal(raw, &shotRes); err != nil {
		t.Fatal(err)
	}
	if shotRes.Path != "captures/frame.png" || shotRes.PNGBase64 != "" {
		t.Fatalf("path screenshot result = %+v", shotRes)
	}
	if _, err := os.Stat(filepath.Join(shotDir, "captures", "frame.png")); err != nil {
		t.Fatalf("expected PNG written to ScreenshotDir: %v", err)
	}
	for _, bad := range []struct{ tool, args string }{
		{mcp3d.ToolScreenshot, `{"path":"../escape.png"}`},
		{mcp3d.ToolScreenshot, `{"path":"frame.jpg"}`},
		{mcp3d.ToolNodeInspect, `{"path":"root/hero"} trailing`},
		{mcp3d.ToolRaycast, `{"x":10,"y":20,"origin":{"x":0,"y":0,"z":0},"direction":{"x":0,"y":0,"z":-1}}`},
		{mcp3d.ToolCamera, `{"extra":1}`},
	} {
		if _, err := call(bad.tool, bad.args); err == nil {
			t.Errorf("%s unexpectedly accepted %s", bad.tool, bad.args)
		}
	}
}

func TestScreenshotWithCaptureFrameAndCustomProvider(t *testing.T) {
	p := fake3D{nodes: []mcp3d.Node{{
		Path:      "world/box",
		Name:      "Box",
		BoundsMin: mcp3d.Vec3{X: -1, Y: -1, Z: -1},
		BoundsMax: mcp3d.Vec3{X: 1, Y: 1, Z: 1},
	}}}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	b := mcp.New(mcp.Config{})
	err := mcp3d.Attach(b, mcp3d.Config{
		Provider: p,
		Camera:   cam,
		CaptureFrame: func(_ context.Context, w, h int) (*image.RGBA, error) {
			img := image.NewRGBA(image.Rect(0, 0, w, h))
			for y := range h {
				for x := range w {
					img.SetRGBA(x, y, color.RGBA{R: 16, G: 24, B: 48, A: 255})
				}
			}
			return img, nil
		},
	})
	if err != nil {
		t.Fatalf("Attach: %v", err)
	}

	raw, err := b.CallTool(context.Background(), mcp3d.ToolScreenshot, json.RawMessage(`{"width":120,"height":120,"bounds":true}`))
	if err != nil {
		t.Fatalf("screenshot with CaptureFrame: %v", err)
	}
	var res mcp3d.ScreenshotResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if res.OverlaysDrawn.Bounds != 1 || res.Bytes == 0 {
		t.Fatalf("unexpected screenshot result: %+v", res)
	}
}

func Test3DEdgeCasesSecurityAndCameraOverride(t *testing.T) {
	sc := scene3d.NewScene()
	// Duplicate names, empty names, colliding literal "box#1", and a node with NaN bounds.
	b1 := scene3d.NewNode("box")
	b2 := scene3d.NewNode("box")
	bLit := scene3d.NewNode("box#1")
	empty1 := scene3d.NewNode("")
	empty2 := scene3d.NewNode("")
	nanNode := scene3d.NewNode("nan_bounds")
	nanVal := float32(math.NaN())
	nanNode.SetLocalBounds(math3d.AABB{
		Min: math3d.Vec3{X: nanVal, Y: 0, Z: 0},
		Max: math3d.Vec3{X: 1, Y: 1, Z: 1},
	})
	for _, n := range []*scene3d.Node{b1, b2, bLit, empty1, empty2, nanNode} {
		if err := sc.Root().AddChild(n); err != nil {
			t.Fatal(err)
		}
	}
	sc.UpdateTransforms()

	gm := world3d.NewGridMap(math3d.Vec3{X: 1, Y: 1, Z: 1}, nil)
	gm.SetCell(world3d.GridCoord{X: 0, Y: 0, Z: -3}, 1, 0)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.5, Z: 4}, math3d.DegToRad(60), 16.0/9.0, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 0, Y: 0.5, Z: -3}, math3d.Vec3Up())

	pw := physics3d.NewWorld()
	pw.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 1, Y: 1, Z: 1}}),
		physics3d.Vec3{X: 0, Y: 0.5, Z: -1},
	))

	shotDir := t.TempDir()
	outsideDir := t.TempDir()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outsideDir, filepath.Join(shotDir, "escape_link")); err != nil {
			t.Fatalf("symlink: %v", err)
		}
	}

	b := mcp.New(mcp.Config{
		ScreenshotDir: shotDir,
		Camera3D:      cam,
	})
	if err := mcp3d.Attach(b, mcp3d.Config{
		Scene:    sc,
		Camera:   cam,
		Physics:  pw,
		GridMaps: map[string]*world3d.GridMap{"arena": gm},
	}); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	ctx := context.Background()

	// 1. Unique node paths (no collision with literal "box#1"), GridMap present, NaN bounds omitted.
	raw, err := b.CallTool(ctx, mcp3d.ToolNodesList, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("nodes list: %v", err)
	}
	var listRes struct {
		Nodes []mcp3d.Node `json:"nodes"`
		Total int          `json:"total"`
	}
	if err := json.Unmarshal(raw, &listRes); err != nil {
		t.Fatal(err)
	}
	seenPaths := make(map[string]bool, len(listRes.Nodes))
	sawGridMap := false
	for _, n := range listRes.Nodes {
		if seenPaths[n.Path] {
			t.Fatalf("duplicate node path %q", n.Path)
		}
		seenPaths[n.Path] = true
		if n.Path == "gridmap/arena" && n.Kind == "gridmap" && n.HasBounds {
			sawGridMap = true
		}
		if n.Name == "nan_bounds" && n.HasBounds {
			t.Fatalf("node with NaN bounds must not report HasBounds=true: %+v", n)
		}
	}
	if !sawGridMap {
		t.Fatalf("expected gridmap/arena node, got %+v", listRes.Nodes)
	}

	// Huge limit with non-zero offset must not overflow; explicit limit=0 and negative limit must fail.
	hugeLimit := `{"offset":1,"limit":` + strconv.Itoa(math.MaxInt) + `}`
	if _, err := b.CallTool(ctx, mcp3d.ToolNodesList, json.RawMessage(hugeLimit)); err != nil {
		t.Fatalf("huge limit nodes list: %v", err)
	}
	if _, err := b.CallTool(ctx, mcp3d.ToolBodiesList, json.RawMessage(hugeLimit)); err != nil {
		t.Fatalf("huge limit bodies list: %v", err)
	}
	for _, bad := range []string{`{"limit":0}`, `{"limit":-1}`, `{"offset":-1}`} {
		if _, err := b.CallTool(ctx, mcp3d.ToolNodesList, json.RawMessage(bad)); err == nil {
			t.Errorf("nodes_list accepted %s", bad)
		}
		if _, err := b.CallTool(ctx, mcp3d.ToolBodiesList, json.RawMessage(bad)); err == nil {
			t.Errorf("bodies_list accepted %s", bad)
		}
	}

	// 2. Camera frustum inward normal signs & normalization + game_camera_override interaction.
	raw, err = b.CallTool(ctx, mcp3d.ToolCamera, nil)
	if err != nil {
		t.Fatalf("game3d_camera: %v", err)
	}
	var camRes mcp3d.Camera
	if err := json.Unmarshal(raw, &camRes); err != nil {
		t.Fatal(err)
	}
	// A point 3 units directly in front of the camera must be strictly inside all 6 inward-pointing planes.
	testPt := math3d.Vec3{
		X: camRes.Position.X + camRes.Forward.X*3,
		Y: camRes.Position.Y + camRes.Forward.Y*3,
		Z: camRes.Position.Z + camRes.Forward.Z*3,
	}
	for _, pl := range camRes.Frustum {
		nLen := math.Sqrt(float64(pl.Normal.X*pl.Normal.X + pl.Normal.Y*pl.Normal.Y + pl.Normal.Z*pl.Normal.Z))
		if !(math.Abs(nLen-1) <= 1e-3) {
			t.Errorf("frustum plane %q not unit length: %v", pl.Name, nLen)
		}
		dist := pl.Normal.X*testPt.X + pl.Normal.Y*testPt.Y + pl.Normal.Z*testPt.Z + pl.Distance
		if !(dist > 0) {
			t.Errorf("point in front of camera has non-positive signed distance %v on plane %q", dist, pl.Name)
		}
	}

	// Enable detached camera override and confirm game3d_camera reflects it, then restore.
	if _, err := b.CallTool(ctx, mcp.ToolCameraOverride, json.RawMessage(`{"enabled":true,"position":{"x":9,"y":8,"z":7},"fov":40}`)); err != nil {
		t.Fatalf("enable camera override: %v", err)
	}
	raw, err = b.CallTool(ctx, mcp3d.ToolCamera, nil)
	if err != nil {
		t.Fatalf("game3d_camera under override: %v", err)
	}
	if err := json.Unmarshal(raw, &camRes); err != nil {
		t.Fatal(err)
	}
	if !(math.Abs(float64(camRes.Position.X-9)) <= 1e-2) || !(math.Abs(float64(camRes.FOV-40)) <= 0.5) {
		t.Fatalf("game3d_camera did not reflect override: %+v", camRes)
	}
	if _, err := b.CallTool(ctx, mcp.ToolCameraOverride, json.RawMessage(`{"enabled":false}`)); err != nil {
		t.Fatalf("disable camera override: %v", err)
	}

	// 3. Raycast edge cases: huge direction vector normalizes cleanly, hits both physics3d and gridmap in closest-first order.
	raw, err = b.CallTool(ctx, mcp3d.ToolRaycast, json.RawMessage(`{"origin":{"x":0.5,"y":0.5,"z":3},"direction":{"x":0,"y":0,"z":-1e38},"all":true}`))
	if err != nil {
		t.Fatalf("huge direction raycast: %v", err)
	}
	var rayRes struct {
		Hit  *mcp3d.Hit  `json:"hit"`
		Hits []mcp3d.Hit `json:"hits"`
	}
	if err := json.Unmarshal(raw, &rayRes); err != nil {
		t.Fatal(err)
	}
	if len(rayRes.Hits) < 2 || rayRes.Hits[0].Source != "physics3d" || rayRes.Hits[1].Source != "world3d" || !(rayRes.Hits[0].Distance < rayRes.Hits[1].Distance) {
		t.Fatalf("expected physics3d before world3d gridmap hit, got %+v", rayRes.Hits)
	}

	// Zero-length direction and invalid max_distance are refused.
	for _, bad := range []string{
		`{"origin":{"x":0,"y":0,"z":0},"direction":{"x":0,"y":0,"z":0}}`,
		`{"origin":{"x":0,"y":0,"z":0},"direction":{"x":0,"y":0,"z":-1},"max_distance":0}`,
		`{"origin":{"x":0,"y":0,"z":0},"direction":{"x":0,"y":0,"z":-1},"max_distance":-5}`,
	} {
		if _, err := b.CallTool(ctx, mcp3d.ToolRaycast, json.RawMessage(bad)); err == nil {
			t.Errorf("raycast accepted invalid args: %s", bad)
		}
	}

	// 4. Screenshot path confinement (traversal, abs, backslash, colon, NUL byte, symlink escape) & DoS dim guards.
	badShots := []string{
		`{"path":"../escape.png"}`,
		`{"path":"sub/../escape.png"}`,
		`{"path":"/tmp/abs.png"}`,
		`{"path":"a\\b.png"}`,
		`{"path":"C:drive.png"}`,
		`{"path":"bad\u0000.png"}`,
		`{"width":0,"height":0}`,
		`{"width":8193,"height":100}`,
		`{"width":5000,"height":5000}`,
		`{"width":100}`,
	}
	if runtime.GOOS != "windows" {
		badShots = append(badShots, `{"path":"escape_link/out.png"}`)
	}
	for _, bad := range badShots {
		if _, err := b.CallTool(ctx, mcp3d.ToolScreenshot, json.RawMessage(bad)); err == nil {
			t.Errorf("screenshot accepted dangerous/invalid args: %s", bad)
		}
	}
	// Verify symlink target outside ScreenshotDir remained untouched.
	if entries, err := os.ReadDir(outsideDir); err != nil || len(entries) != 0 {
		t.Fatalf("outsideDir was written through symlink! entries=%v err=%v", entries, err)
	}

	// Screenshot succeeds cleanly even with nan_bounds node in scene!
	if _, err := b.CallTool(ctx, mcp3d.ToolScreenshot, json.RawMessage(`{"width":120,"height":90,"bounds":true,"colliders":true}`)); err != nil {
		t.Fatalf("screenshot with NaN node bounds failed: %v", err)
	}

	// Degenerate zero camera fills defaults; NaN camera position is refused cleanly.
	zeroCam := &scene3d.Camera{}
	bZero := mcp.New(mcp.Config{})
	if err := mcp3d.Attach(bZero, mcp3d.Config{Camera: zeroCam}); err != nil {
		t.Fatal(err)
	}
	if _, err := bZero.CallTool(ctx, mcp3d.ToolCamera, nil); err != nil {
		t.Fatalf("zero camera failed: %v", err)
	}
	nanCam := &scene3d.Camera{Pos: math3d.Vec3{X: nanVal}}
	bNaN := mcp.New(mcp.Config{})
	if err := mcp3d.Attach(bNaN, mcp3d.Config{Camera: nanCam}); err != nil {
		t.Fatal(err)
	}
	if _, err := bNaN.CallTool(ctx, mcp3d.ToolCamera, nil); err == nil {
		t.Fatal("expected error for NaN camera position")
	}
	if _, err := bNaN.CallTool(ctx, mcp3d.ToolScreenshot, json.RawMessage(`{"width":64,"height":64}`)); err == nil {
		t.Fatal("expected screenshot error for NaN camera position")
	}
}
