//go:build !release

package mcp3d_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcp3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// buildLitSphere builds a scene with a sphere at the origin lit by one point light in front of it and to the upper right.
func buildLitSphere(t *testing.T) (*scene3d.Scene, *scenemodel.Built) {
	t.Helper()
	intensity := float32(30)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "lit",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "ball", Mesh: "sphere"},
				{ID: "lamp", X: 1.5, Y: 2, PosZ: 2.5, Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Intensity: &intensity}},
			},
		}},
	}
	sc := scene3d.NewScene()
	built, err := scenemodel.Build(doc, sc.Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sc.UpdateTransforms()
	if len(built.Drawables) == 0 || len(built.Drawables[0].Parts) == 0 || len(built.Lights) != 1 {
		t.Fatalf("built scene has %d drawables and %d lights, want a sphere and one light", len(built.Drawables), len(built.Lights))
	}
	return sc, built
}

func softwareShot(t *testing.T, b *mcp.Bridge, args string) (mcp3d.ScreenshotResult, *image.RGBA) {
	t.Helper()
	raw, err := b.CallTool(context.Background(), mcp3d.ToolScreenshot, json.RawMessage(args))
	if err != nil {
		t.Fatalf("game3d_screenshot %s: %v", args, err)
	}
	var res mcp3d.ScreenshotResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(res.PNGBase64)
	if err != nil {
		t.Fatalf("decode png_base64: %v", err)
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("png.Decode: %v", err)
	}
	img, ok := decoded.(*image.RGBA)
	if !ok {
		img = image.NewRGBA(decoded.Bounds())
		for y := range decoded.Bounds().Dy() {
			for x := range decoded.Bounds().Dx() {
				img.Set(x, y, decoded.At(x, y))
			}
		}
	}
	return res, img
}

func differingPixels(a, b *image.RGBA) int {
	if a.Bounds() != b.Bounds() {
		return a.Bounds().Dx() * a.Bounds().Dy()
	}
	n := 0
	for i := 0; i < len(a.Pix); i += 4 {
		if !bytes.Equal(a.Pix[i:i+4], b.Pix[i:i+4]) {
			n++
		}
	}
	return n
}

func TestScreenshotSoftwarePreviewShadesBuiltScene(t *testing.T) {
	sc, built := buildLitSphere(t)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(45), 4.0/3.0, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	b := mcp.New(mcp.Config{})
	if err := mcp3d.Attach(b, mcp3d.Config{Scene: sc, Built: built, Camera: cam}); err != nil {
		t.Fatalf("Attach: %v", err)
	}

	const clean = `{"width":96,"height":72,"wireframe":false}`
	res, base := softwareShot(t, b, clean)
	if res.Source != "software" || res.Width != 96 || res.Height != 72 || res.OverlaysDrawn.Meshes != 0 {
		t.Fatalf("clean software screenshot result = %+v", res)
	}
	// With no colour sky and no ScreenshotBackground, the frame is cleared to the documented dark slate #0d1322.
	if got := base.RGBAAt(0, 0); got.R != 0x0d || got.G != 0x13 || got.B != 0x22 || got.A != 0xff {
		t.Fatalf("corner pixel = %v, want the default background #0d1322", got)
	}
	if got := base.RGBAAt(48, 36); got == base.RGBAAt(0, 0) {
		t.Fatalf("centre pixel %v equals the background; the sphere was not shaded", got)
	}

	// A material colour change shows up in the shaded frame.
	built.Drawables[0].Parts[0].Material.BaseColor = math3d.Vec4{X: 0.9, Y: 0.1, Z: 0.1, W: 1}
	_, recolored := softwareShot(t, b, clean)
	if n := differingPixels(base, recolored); n < 50 {
		t.Fatalf("material colour change altered %d pixels, want the sphere to change", n)
	}

	// A light intensity change shows up too.
	dim := float32(2)
	built.Lights[0].Doc.Intensity = &dim
	_, dimmed := softwareShot(t, b, clean)
	if n := differingPixels(recolored, dimmed); n < 50 {
		t.Fatalf("light intensity change altered %d pixels, want the sphere to change", n)
	}

	// The wireframe overlay still draws over the shaded frame when asked.
	res, wired := softwareShot(t, b, `{"width":96,"height":72,"wireframe":true}`)
	if res.Source != "software" || res.OverlaysDrawn.Meshes == 0 || res.OverlaysDrawn.Lines == 0 {
		t.Fatalf("wireframe software screenshot result = %+v", res)
	}
	if n := differingPixels(dimmed, wired); n == 0 {
		t.Fatal("wireframe overlay did not change the shaded frame")
	}

	// Without an explicit wireframe argument the overlay keeps its existing default (on when CaptureFrame is nil).
	res, _ = softwareShot(t, b, `{"width":96,"height":72}`)
	if res.OverlaysDrawn.Meshes == 0 {
		t.Fatalf("default software screenshot drew no wireframe meshes: %+v", res)
	}

	// A resized request reuses the preview and returns the new size.
	res, resized := softwareShot(t, b, `{"width":64,"height":48,"wireframe":false}`)
	if res.Width != 64 || res.Height != 48 || resized.Bounds().Dx() != 64 || resized.Bounds().Dy() != 48 {
		t.Fatalf("resized software screenshot = %+v (%v)", res, resized.Bounds())
	}
}

func TestScreenshotSoftwarePreviewUsesSanitizedCamera(t *testing.T) {
	shot := func(fovy float32) *image.RGBA {
		sc, built := buildLitSphere(t)
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(45), 4.0/3.0, 0.1, 50)
		cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
		cam.Projection.FOVY = fovy
		b := mcp.New(mcp.Config{})
		if err := mcp3d.Attach(b, mcp3d.Config{Scene: sc, Built: built, Camera: cam}); err != nil {
			t.Fatalf("Attach: %v", err)
		}
		res, img := softwareShot(t, b, `{"width":96,"height":72,"wireframe":false}`)
		if res.Source != "software" {
			t.Fatalf("source = %q, want software", res.Source)
		}
		return img
	}
	// A NaN vertical field of view is a degenerate projection that scene3d does not repair but sanitizeCamera replaces with 60 degrees for the overlays; the shaded frame must be drawn through the same repaired camera.
	degenerate := shot(float32(math.NaN()))
	repaired := shot(math3d.DegToRad(60))
	if n := differingPixels(degenerate, repaired); n != 0 {
		t.Fatalf("shaded frame of a NaN-FOV camera differs from the sanitized 60-degree frame in %d pixels", n)
	}
}

// TestScreenshotSoftwarePreviewShowsThroughGlass renders a transmissive pane in front of a red backdrop: the software preview draws into the swapchain, so it must record the transmission background itself rather than show the pane over black.
func TestScreenshotSoftwarePreviewShowsThroughGlass(t *testing.T) {
	ambient := float32(0.8)
	doc := &sceneformat.SceneDoc{
		Version:     sceneformat.CurrentVersion,
		Name:        "glass",
		Environment: &sceneformat.EnvironmentDoc{AmbientColor: "#ffffff", AmbientIntensity: &ambient},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "backdrop", PosZ: -1, ScaleX: sceneformat.Float32(4), ScaleY: sceneformat.Float32(4), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox},
				{ID: "glass", ScaleX: sceneformat.Float32(2), ScaleY: sceneformat.Float32(2), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox},
			},
		}},
	}
	sc := scene3d.NewScene()
	built, err := scenemodel.Build(doc, sc.Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sc.UpdateTransforms()
	for _, d := range built.Drawables {
		m := &d.Parts[0].Material
		switch d.Object {
		case "backdrop":
			m.BaseColor = math3d.Vec4{X: 0.8, Y: 0.02, Z: 0.02, W: 1}
			m.Metallic = 0
		case "glass":
			m.BaseColor = math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
			m.Metallic, m.Roughness, m.Transmission = 0, 0.1, 1
		}
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(45), 1, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())

	b := mcp.New(mcp.Config{})
	if err := mcp3d.Attach(b, mcp3d.Config{Scene: sc, Built: built, Camera: cam}); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	_, img := softwareShot(t, b, `{"width":48,"height":48,"wireframe":false}`)
	if c := img.RGBAAt(24, 24); c.R < 90 || int(c.R) < 2*int(c.G)+10 || int(c.R) < 2*int(c.B)+10 {
		t.Fatalf("centre pixel = %v, want the red backdrop seen through the glass", c)
	}
}

// lodAlternateGLTF is a model of one triangle whose node Body has an MSFT_lod alternate with a child, Decals_LOD1, 50 to the right, which is drawn at level 1 only.
const lodAlternateGLTF = `{
  "asset": {"version": "2.0"}, "scene": 0, "scenes": [{"nodes": [0]}], "extensionsUsed": ["MSFT_lod"],
  "nodes": [
    {"name": "Body", "mesh": 0, "extensions": {"MSFT_lod": {"ids": [1]}}},
    {"name": "Body_LOD1", "mesh": 0, "children": [2]},
    {"name": "Decals_LOD1", "mesh": 0, "translation": [50, 0, 0]}
  ],
  "meshes": [{"primitives": [{"attributes": {"POSITION": 0}}]}],
  "accessors": [{"bufferView": 0, "componentType": 5126, "count": 3, "type": "VEC3", "min": [0, 0, 0], "max": [1, 1, 0]}],
  "bufferViews": [{"buffer": 0, "byteLength": 36}],
  "buffers": [{"byteLength": 36, "uri": "data:application/octet-stream;base64,AAAAAAAAAAAAAAAAAACAPwAAAAAAAAAAAAAAAAAAgD8AAAAA"}]
}`

// TestScreenshotWireframeLeavesOutCoarserLODNodes checks that the wireframe overlay, which draws the finest level, has no edges of a node drawn only at a coarser one (#5160).
func TestScreenshotWireframeLeavesOutCoarserLODNodes(t *testing.T) {
	sc := scene3d.NewScene()
	built, err := scenemodel.Build(&sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "body", Model: "body.gltf"}}}},
	}, sc.Root(), scenemodel.NewAssets(fstest.MapFS{"body.gltf": {Data: []byte(lodAlternateGLTF)}}))
	if err != nil {
		t.Fatal(err)
	}
	if len(built.Drawables) != 2 {
		t.Fatalf("%d drawables, want Body and Decals_LOD1", len(built.Drawables))
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(45), 4.0/3.0, 0.1, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	b := mcp.New(mcp.Config{})
	if err := mcp3d.Attach(b, mcp3d.Config{Scene: sc, Built: built, Camera: cam}); err != nil {
		t.Fatal(err)
	}
	if res, _ := softwareShot(t, b, `{"width":96,"height":72,"wireframe":true}`); res.OverlaysDrawn.Meshes != 1 {
		t.Fatalf("the wireframe has %d meshes, want Body's", res.OverlaysDrawn.Meshes)
	}
}
