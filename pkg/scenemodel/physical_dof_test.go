package scenemodel_test

import (
	"bytes"
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// physicalDOFDoc is a black scene seen through a 50 mm lens at the origin looking down -Z: a wide bar 20 m away and a thin card, lit by white ambient light only.
func physicalDOFDoc(dof *sceneformat.DOFDoc, cardZ float32) *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Physical DOF",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#000000"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(1),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "bar", X: 3, PosZ: -20, ScaleX: sceneformat.Float32(4), ScaleY: sceneformat.Float32(30), ScaleZ: sceneformat.Float32(0.1), Mesh: sceneformat.MeshBox},
				{ID: "card", X: -0.12, PosZ: cardZ, ScaleX: sceneformat.Float32(0.08), ScaleY: sceneformat.Float32(0.08), ScaleZ: sceneformat.Float32(0.01), Mesh: sceneformat.MeshBox},
				{ID: "cam", Camera: &sceneformat.Camera3DDoc{FocalLength: sceneformat.Float32(50), Near: sceneformat.Float32(0.1), Far: sceneformat.Float32(100), Current: true, DOF: dof}},
			},
		}},
	}
}

// changedPerRow counts the pixels of r whose RGB differs from sharp by more than 8 in some channel, per row of r, which grows with the blur radius.
func changedPerRow(got, sharp *image.RGBA, r image.Rectangle) float64 {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := got.PixOffset(x, y)
			for c := range 3 {
				if d := int(got.Pix[i+c]) - int(sharp.Pix[i+c]); d > 8 || d < -8 {
					n++
					break
				}
			}
		}
	}
	return float64(n) / float64(r.Dy())
}

func TestCameraDepthOfFieldFStopFollowsThinLens(t *testing.T) {
	c := &scenemodel.Camera{Doc: sceneformat.Camera3DDoc{FocalLength: sceneformat.Float32(50), DOF: &sceneformat.DOFDoc{FocusDistance: 2, FStop: 4}}}
	cam := c.SceneCamera(1.5)
	cfg, ok := c.DepthOfField(cam, 3)
	if !ok {
		t.Fatal("fStop DepthOfField returned disabled")
	}
	// A 36 x 24 mm sensor fills a 1.5 frame: the blur disc at infinity is 50^2 / (4 * 1950) mm across, over a 24 mm tall frame.
	if want := float32(50*50) / (4 * 1950) / 2 / 24; !math3d.ApproxEqual(cfg.LensBlur, want, want*1e-3) {
		t.Fatalf("LensBlur = %v, want %v", cfg.LensBlur, want)
	}
	if cfg.FocusDistance != 2 {
		t.Fatalf("FocusDistance = %v, want 2", cfg.FocusDistance)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("fStop config invalid: %v", err)
	}
	c.Doc.DOF.FStop = 2
	if half, _ := c.DepthOfField(cam, 1); !math3d.ApproxEqual(half.LensBlur, 2*cfg.LensBlur, cfg.LensBlur*1e-3) {
		t.Fatalf("halving the f-number gives LensBlur %v, want %v", half.LensBlur, 2*cfg.LensBlur)
	}
	// A camera authored with fov takes the focal length of a 24 mm tall frame.
	fov := &scenemodel.Camera{Doc: sceneformat.Camera3DDoc{FOV: sceneformat.Float32(c.Doc.FOVYDegrees(1.5)), DOF: &sceneformat.DOFDoc{FocusDistance: 2, FStop: 2}}}
	if got, _ := fov.DepthOfField(fov.SceneCamera(1.5), 1); !math3d.ApproxEqual(got.LensBlur, 2*cfg.LensBlur, cfg.LensBlur*1e-3) {
		t.Fatalf("fov camera LensBlur = %v, want %v", got.LensBlur, 2*cfg.LensBlur)
	}
	// Focusing no farther than the focal length has no sharp image.
	c.Doc.DOF.FocusDistance = 0.04
	if _, ok := c.DepthOfField(cam, 1); ok {
		t.Fatal("focus inside the focal length should disable depth of field")
	}
}

func TestCameraDepthOfFieldFocusObjectReadsDepth(t *testing.T) {
	built, err := scenemodel.Build(physicalDOFDoc(&sceneformat.DOFDoc{FocusObject: "card", FStop: 2}, -3), scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cfg, ok := built.ActiveDepthOfField(1.5, 1)
	if !ok || !math3d.ApproxEqual(cfg.FocusDistance, 3, 1e-4) {
		t.Fatalf("focusObject DepthOfField = %+v, enabled=%v, want focus 3", cfg, ok)
	}
	built.Objects["card"].SetPosition(math3d.Vec3{X: 5, Z: -1.5})
	if cfg, _ := built.ActiveDepthOfField(1.5, 1); !math3d.ApproxEqual(cfg.FocusDistance, 1.5, 1e-4) {
		t.Fatalf("moved focusObject focus = %v, want 1.5 along the view direction", cfg.FocusDistance)
	}
	// An object behind the camera focuses at the near plane.
	built.Objects["card"].SetPosition(math3d.Vec3{Z: 4})
	if cfg, _ := built.ActiveDepthOfField(1.5, 1); !math3d.ApproxEqual(cfg.FocusDistance, 0.1, 1e-4) {
		t.Fatalf("focusObject behind the camera focus = %v, want the near plane 0.1", cfg.FocusDistance)
	}
}

func TestRenderImageFStopBlurScalesWithApertureAndResolution(t *testing.T) {
	render := func(fStop float32, w, h int) (blurred, sharp *image.RGBA) {
		t.Helper()
		opts := scenemodel.RenderImageOptions{Width: w, Height: h}
		return renderImage(t, physicalDOFDoc(&sceneformat.DOFDoc{FocusDistance: 0.5, FStop: fStop}, -40), nil, opts),
			renderImage(t, physicalDOFDoc(nil, -40), nil, opts)
	}
	// The bar's two edges spread by the blur radius, so the summed difference from the sharp render per row grows with it.
	blur := func(fStop float32, w, h int) float64 {
		blurred, sharp := render(fStop, w, h)
		r := image.Rect(0, h/4, w, h*3/4)
		return float64(regionDiff(blurred, sharp, r)) / float64(3*255*r.Dy())
	}
	base := blur(2, 64, 36)
	if !(base >= 1) {
		t.Fatalf("f/2 spreads %.2f pixels per row, want a visible blur", base)
	}
	if wide := blur(1, 64, 36); !(wide >= 1.6*base) || !(wide <= 2.5*base) {
		t.Fatalf("f/1 spreads %.2f pixels per row against %.2f at f/2, want about twice", wide, base)
	}
	if large := blur(2, 128, 72); !(large >= 1.6*base) || !(large <= 2.5*base) {
		t.Fatalf("f/2 at 128x72 spreads %.2f pixels per row against %.2f at 64x36, want about twice", large, base)
	}
	a, _ := render(2, 64, 36)
	b, _ := render(2, 64, 36)
	if !bytes.Equal(a.Pix, b.Pix) {
		t.Fatal("two fStop renders differ")
	}
}

// A background at twice the focus distance has a thin-lens radius of half LensBlur, so it must blur as much as the practical ramp that gives the bar the same radius, not stay sharp because the gather's rings never reach its CoC.
func TestRenderImageFStopMatchesEquivalentPracticalBlur(t *testing.T) {
	const w, h = 128, 72
	opts := scenemodel.RenderImageOptions{Width: w, Height: h}
	lens := physicalDOFDoc(&sceneformat.DOFDoc{FocusDistance: 10, FStop: 0.05}, -20)
	built, err := scenemodel.Build(lens, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cfg, ok := built.ActiveDepthOfField(float32(w)/h, 1)
	if !ok {
		t.Fatal("fStop camera has no depth of field")
	}
	// The practical ramp's CoC at the bar is (20 - 10) / 20, as the thin lens's is, and its radius at CoC 1 is LensBlur of the height.
	practical := physicalDOFDoc(&sceneformat.DOFDoc{FocusDistance: 10, FocusRange: 20, MaxBlur: cfg.LensBlur * h}, -20)
	sharp := renderImage(t, physicalDOFDoc(nil, -20), nil, opts)
	r := image.Rect(0, h/4, w, h*3/4)
	spread := func(doc *sceneformat.SceneDoc) float64 {
		return float64(regionDiff(renderImage(t, doc, nil, opts), sharp, r)) / float64(3*255*r.Dy())
	}
	want := spread(practical)
	if !(want >= 1) {
		t.Fatalf("practical blur of %.1f pixels spreads %.2f pixels per row, want a visible blur", cfg.LensBlur*h, want)
	}
	if got := spread(lens); !(got >= 0.8*want) || !(got <= 1.25*want) {
		t.Fatalf("fStop spreads %.2f pixels per row, want about the %.2f of the equivalent practical blur", got, want)
	}
}

func TestRenderSceneCameraFocusObjectKeepsMovingObjectSharp(t *testing.T) {
	const w, h, cardCenterX = 64, 36, 21
	build := func(dof *sceneformat.DOFDoc) (*scenemodel.Built, *scenemodel.ImageRenderer) {
		t.Helper()
		built, err := scenemodel.Build(physicalDOFDoc(dof, -1), scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h})
		if err != nil {
			t.Fatalf("NewImageRenderer: %v", err)
		}
		t.Cleanup(ir.Close)
		return built, ir
	}
	// f/0.5 gives the fixed-focus card a blur of a few pixels, well above the faint one-pixel ring the gather leaves around a sharp edge.
	tracked, trackedIR := build(&sceneformat.DOFDoc{FocusObject: "card", FStop: 0.5})
	fixed, fixedIR := build(&sceneformat.DOFDoc{FocusDistance: 1, FStop: 0.5})
	sharp, sharpIR := build(nil)
	// The card keeps its size on screen as it moves away, so only its focus changes from frame to frame.
	for frame, z := range []float32{1, 2, 3} {
		var imgs [3]*image.RGBA
		for i, s := range []struct {
			built *scenemodel.Built
			ir    *scenemodel.ImageRenderer
		}{{tracked, trackedIR}, {fixed, fixedIR}, {sharp, sharpIR}} {
			card := s.built.Objects["card"]
			card.SetPosition(math3d.Vec3{X: -0.12 * z, Z: -z})
			card.SetScale(math3d.Vec3{X: 0.08 * z, Y: 0.08 * z, Z: 0.01})
			img, err := s.ir.RenderSceneCamera()
			if err != nil {
				t.Fatalf("frame %d RenderSceneCamera: %v", frame, err)
			}
			imgs[i] = img
		}
		cardRect := image.Rect(0, 0, w/2, h)
		trackedBlur, fixedBlur := regionDiff(imgs[0], imgs[2], cardRect), regionDiff(imgs[1], imgs[2], cardRect)
		// The bokeh gather spreads a sharp edge by a faint pixel over the blurred black behind it, so the tracked card is held to a sixth of the fixed-focus blur rather than none.
		if !(z <= 1) && trackedBlur*6 > fixedBlur {
			t.Fatalf("frame %d: the tracked card differs by %d from the sharp render, and by %d with focus fixed at 1 m", frame, trackedBlur, fixedBlur)
		}
		if got, want := imgs[0].RGBAAt(cardCenterX, h/2), imgs[2].RGBAAt(cardCenterX, h/2); got != want {
			t.Fatalf("frame %d: tracked card center = %v, want %v from the sharp render", frame, got, want)
		}
		if changedPerRow(imgs[0], imgs[2], image.Rect(w/2, 0, w, h)) == 0 {
			t.Fatalf("frame %d: the far bar stays sharp while focus tracks the card", frame)
		}
	}
}

// A focusObject that starts inside an fStop camera's focal length disables depth of field for that pose only; the renderer still sets up the depth-of-field path for later frames.
func TestRenderSceneCameraFocusObjectStartingInsideFocalLength(t *testing.T) {
	const w, h = 64, 36
	build := func(dof *sceneformat.DOFDoc) (*scenemodel.Built, *scenemodel.ImageRenderer) {
		t.Helper()
		doc := physicalDOFDoc(dof, 0)
		doc.Layers[0].Objects[2].Camera.FocalLength = sceneformat.Float32(200)
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		ir, err := scenemodel.NewImageRenderer(built, scenemodel.RenderImageOptions{Width: w, Height: h})
		if err != nil {
			t.Fatalf("NewImageRenderer: %v", err)
		}
		t.Cleanup(ir.Close)
		return built, ir
	}
	tracked, trackedIR := build(&sceneformat.DOFDoc{FocusObject: "card", FStop: 1})
	if _, ok := tracked.ActiveDepthOfField(float32(w)/h, 1); ok {
		t.Fatal("a focus at the near plane inside the 200 mm focal length should disable depth of field for the first pose")
	}
	sharp, sharpIR := build(nil)
	var imgs [2]*image.RGBA
	for i, s := range []struct {
		built *scenemodel.Built
		ir    *scenemodel.ImageRenderer
	}{{tracked, trackedIR}, {sharp, sharpIR}} {
		s.built.Objects["card"].SetPosition(math3d.Vec3{X: -0.12, Z: -1})
		img, err := s.ir.RenderSceneCamera()
		if err != nil {
			t.Fatalf("RenderSceneCamera: %v", err)
		}
		imgs[i] = img
	}
	if changedPerRow(imgs[0], imgs[1], image.Rect(w/2, 0, w, h)) == 0 {
		t.Fatal("the far bar stays sharp once the card moves out to 1 m")
	}
}
