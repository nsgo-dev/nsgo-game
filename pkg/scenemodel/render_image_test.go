package scenemodel_test

import (
	"bytes"
	"image"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// renderImageDoc is a lit scene with a solid `sky: color` background, a shadow-casting sun, a box over a floor and two cameras.
func renderImageDoc(shadows bool) *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "Render Image",
		Environment: &sceneformat.EnvironmentDoc{
			Sky:              &sceneformat.SkyDoc{Kind: sceneformat.SkyColor, Color: "#3366ff"},
			AmbientColor:     "#ffffff",
			AmbientIntensity: sceneformat.Float32(0.1),
		},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sun", RotX: -1.2, RotY: 0.3, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3), Shadows: shadows}},
				{ID: "floor", ScaleX: sceneformat.Float32(12), ScaleZ: sceneformat.Float32(12), Mesh: sceneformat.MeshPlane},
				{ID: "box", Y: 0.75, ScaleX: sceneformat.Float32(1.5), ScaleY: sceneformat.Float32(1.5), ScaleZ: sceneformat.Float32(1.5), Mesh: sceneformat.MeshBox},
				{ID: "cam_main", Y: 3, PosZ: 5, RotX: -0.5, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(50), Current: true}},
				{ID: "cam_top", Y: 8, RotX: -1.5, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, FOV: sceneformat.Float32(50)}},
			},
		}},
	}
}

func TestRenderImageMatchesSceneRenderPath(t *testing.T) {
	const w, h = 96, 64
	doc := renderImageDoc(true)
	got, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	if b := got.Bounds(); b.Dx() != w || b.Dy() != h {
		t.Fatalf("RenderImage size = %dx%d, want %dx%d", b.Dx(), b.Dy(), w, h)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	// The reference path records shadows and clears to the scene's sky color, as the editor viewport does.
	want := renderSceneWithCamera(t, built, w, h, cam)
	if !bytes.Equal(got.Pix, want.Pix) {
		t.Fatal("RenderImage differs from the shadowed, sky-cleared scene render")
	}
	if c := got.RGBAAt(0, 0); c.R == 0 && c.G == 0 && c.B == 0 {
		t.Fatalf("top-left pixel = %v, want the scene's sky color, not black", c)
	}
}

func TestRenderImageAppliesVignetteScreenEffect(t *testing.T) {
	const w, h = 96, 64
	plainDoc := renderImageDoc(false)
	vignetteDoc := renderImageDoc(false)
	vignetteDoc.Environment.ScreenEffects = []sceneformat.ScreenEffectDoc{{
		Effect:   "vignette",
		Uniforms: map[string]any{"strength": 1.0, "radius": 0.2, "softness": 0.4},
	}}
	plain, err := scenemodel.RenderImage(plainDoc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage plain: %v", err)
	}
	effected, err := scenemodel.RenderImage(vignetteDoc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage vignette: %v", err)
	}
	if got, want := effected.RGBAAt(w/2, h/2), plain.RGBAAt(w/2, h/2); got != want {
		t.Fatalf("vignette center pixel = %v, want unchanged %v", got, want)
	}
	corner, plainCorner := effected.RGBAAt(0, 0), plain.RGBAAt(0, 0)
	if corner == plainCorner || corner.R >= plainCorner.R || corner.G >= plainCorner.G || corner.B >= plainCorner.B {
		t.Fatalf("vignette corner = %v, want darker than %v", corner, plainCorner)
	}
	built, err := scenemodel.Build(vignetteDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	base := renderSceneWithCamera(t, built, w, h, cam)
	viaHelper, err := built.ApplyScreenEffects(base)
	if err != nil {
		t.Fatalf("ApplyScreenEffects: %v", err)
	}
	if !bytes.Equal(effected.Pix, viaHelper.Pix) {
		t.Fatal("RenderImage and ApplyScreenEffects differ")
	}
}

func TestRenderImageDrawsShadows(t *testing.T) {
	const w, h = 96, 64
	lit, err := scenemodel.RenderImage(renderImageDoc(true), nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage with shadows: %v", err)
	}
	plain, err := scenemodel.RenderImage(renderImageDoc(false), nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage without shadows: %v", err)
	}
	if bytes.Equal(lit.Pix, plain.Pix) {
		t.Fatal("a shadow-casting sun renders the same as one without shadows")
	}
}

func TestRenderImageCameraSelection(t *testing.T) {
	const w, h = 48, 32
	main, err := scenemodel.RenderImage(renderImageDoc(false), nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage active camera: %v", err)
	}
	top, err := scenemodel.RenderImage(renderImageDoc(false), nil, scenemodel.RenderImageOptions{Width: w, Height: h, CameraID: "cam_top"})
	if err != nil {
		t.Fatalf("RenderImage cam_top: %v", err)
	}
	if bytes.Equal(main.Pix, top.Pix) {
		t.Fatal("CameraID cam_top renders the same frame as the active camera")
	}
	if _, err := scenemodel.RenderImage(renderImageDoc(false), nil, scenemodel.RenderImageOptions{Width: w, Height: h, CameraID: "missing"}); err == nil || !strings.Contains(err.Error(), "camera not found: missing") {
		t.Fatalf("RenderImage missing camera error = %v, want camera not found", err)
	}
	noCam := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Name: "Empty", Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "box", Mesh: sceneformat.MeshBox}}}}}
	if _, err := scenemodel.RenderImage(noCam, nil, scenemodel.RenderImageOptions{Width: w, Height: h}); err == nil || !strings.Contains(err.Error(), "no active camera") {
		t.Fatalf("RenderImage without camera error = %v, want no active camera", err)
	}
	if _, err := scenemodel.RenderImage(nil, nil, scenemodel.RenderImageOptions{}); err == nil {
		t.Fatal("RenderImage(nil) succeeded, want error")
	}
}

func TestRenderImageSSRRejectsMSAA(t *testing.T) {
	doc := renderImageDoc(false)
	doc.Environment.SSR = &sceneformat.SSRDoc{}
	if _, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: 32, Height: 24, MSAA: 4}); err == nil || !strings.Contains(err.Error(), "SSR requires MSAA=1") {
		t.Fatalf("RenderImage SSR MSAA error = %v", err)
	}
}

func TestRenderImageMSAADrawsScene(t *testing.T) {
	const w, h = 96, 64
	single, err := scenemodel.RenderImage(renderImageDoc(true), nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage msaa 1: %v", err)
	}
	multi, err := scenemodel.RenderImage(renderImageDoc(true), nil, scenemodel.RenderImageOptions{Width: w, Height: h, MSAA: 4})
	if err != nil {
		t.Fatalf("RenderImage msaa 4: %v", err)
	}
	// The box sits at the frame's center: a 4x frame must draw it as the single-sampled frame does, not leave only the sky.
	if got, want := multi.RGBAAt(w/2, h/2), single.RGBAAt(w/2, h/2); got != want {
		t.Fatalf("msaa 4 center pixel = %v, want %v from the single-sampled frame", got, want)
	}
	if multi.RGBAAt(w/2, h/2) == multi.RGBAAt(0, 0) {
		t.Fatal("msaa 4 center pixel equals the sky, want the box")
	}
}

// withDOF returns doc with dof set on the camera object id.
func withDOF(doc *sceneformat.SceneDoc, id string, dof *sceneformat.DOFDoc) *sceneformat.SceneDoc {
	for i := range doc.Layers[0].Objects {
		if o := &doc.Layers[0].Objects[i]; o.ID == id {
			o.Camera.DOF = dof
		}
	}
	return doc
}

// focusOnBox focuses cam_main on the front of renderImageDoc's box, about 5 units away, with a narrow range so the horizon and the box's far edges blur.
func focusOnBox() *sceneformat.DOFDoc {
	return &sceneformat.DOFDoc{FocusDistance: 5, FocusRange: 0.5, MaxBlur: 6}
}

// regionDiff sums the absolute RGB differences between a and b over r.
func regionDiff(a, b *image.RGBA, r image.Rectangle) int {
	sum := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			i := a.PixOffset(x, y)
			for c := range 3 {
				sum += max(int(a.Pix[i+c])-int(b.Pix[i+c]), int(b.Pix[i+c])-int(a.Pix[i+c]))
			}
		}
	}
	return sum
}

func TestRenderImageDepthOfFieldBlursOutOfFocus(t *testing.T) {
	plain := renderImage(t, renderImageDoc(true), nil, scenemodel.RenderImageOptions{})
	focused := renderImage(t, withDOF(renderImageDoc(true), "cam_main", focusOnBox()), nil, scenemodel.RenderImageOptions{})
	defocused := renderImage(t, withDOF(renderImageDoc(true), "cam_main", &sceneformat.DOFDoc{FocusDistance: 30, FocusRange: 0.5, MaxBlur: 6}), nil, scenemodel.RenderImageOptions{})
	// The horizon, far behind the focus distance, blurs.
	if d := regionDiff(focused, plain, image.Rect(0, 0, postW, 12)); d == 0 {
		t.Fatal("depth of field focused on the box leaves the far horizon unchanged")
	}
	// The box stays close to the sharp render when it is in focus, and blurs when the focus is far behind it.
	box := image.Rect(postW/2-14, postH/2-12, postW/2+14, postH/2+12)
	if f, d := regionDiff(focused, plain, box), regionDiff(defocused, plain, box); f*2 > d {
		t.Fatalf("box region differs from the sharp render by %d in focus and %d out of focus, want the in-focus difference under half", f, d)
	}
	if got, want := focused.RGBAAt(postW/2, postH/2), plain.RGBAAt(postW/2, postH/2); got != want {
		t.Fatalf("in-focus box center = %v, want %v from the sharp render", got, want)
	}
	again := renderImage(t, withDOF(renderImageDoc(true), "cam_main", focusOnBox()), nil, scenemodel.RenderImageOptions{})
	if !bytes.Equal(focused.Pix, again.Pix) {
		d, x, y := maxChannelDiff(focused, again)
		t.Fatalf("two depth-of-field renders differ by %d at (%d, %d)", d, x, y)
	}
	// maxBlur 0 disables the pass, so the frame is the direct render byte for byte.
	off := renderImage(t, withDOF(renderImageDoc(true), "cam_main", &sceneformat.DOFDoc{FocusDistance: 5, FocusRange: 0.5}), nil, scenemodel.RenderImageOptions{})
	if !bytes.Equal(off.Pix, plain.Pix) {
		t.Fatal("dof with maxBlur 0 changes the frame")
	}
}

func TestRenderImageDepthOfFieldFollowsCameraID(t *testing.T) {
	opts := scenemodel.RenderImageOptions{CameraID: "cam_top"}
	plainTop := renderImage(t, renderImageDoc(true), nil, opts)
	// cam_main's dof does not apply to a render through cam_top.
	if got := renderImage(t, withDOF(renderImageDoc(true), "cam_main", focusOnBox()), nil, opts); !bytes.Equal(got.Pix, plainTop.Pix) {
		t.Fatal("cam_main's dof changes a render through cam_top")
	}
	if got := renderImage(t, withDOF(renderImageDoc(true), "cam_top", &sceneformat.DOFDoc{FocusDistance: 2, FocusRange: 0.5, MaxBlur: 6}), nil, opts); bytes.Equal(got.Pix, plainTop.Pix) {
		t.Fatal("cam_top's dof leaves a render through cam_top unchanged")
	}
}

func TestRenderImageDepthOfFieldWithAdjustments(t *testing.T) {
	graded := renderImage(t, gradedDoc(reproAdjust()), nil, scenemodel.RenderImageOptions{})
	blurred := renderImage(t, withDOF(gradedDoc(reproAdjust()), "cam_main", focusOnBox()), nil, scenemodel.RenderImageOptions{})
	if regionDiff(blurred, graded, image.Rect(0, 0, postW, 12)) == 0 {
		t.Fatal("a graded scene drops the camera's depth of field")
	}
	if got, want := blurred.RGBAAt(postW/2, postH/2), graded.RGBAAt(postW/2, postH/2); got != want {
		t.Fatalf("graded in-focus box center = %v, want %v", got, want)
	}
	hdr := renderImage(t, withDOF(renderImageDoc(true), "cam_main", focusOnBox()), nil, scenemodel.RenderImageOptions{HDR: true})
	plainHDR := renderImage(t, renderImageDoc(true), nil, scenemodel.RenderImageOptions{HDR: true})
	if bytes.Equal(hdr.Pix, plainHDR.Pix) {
		t.Fatal("RenderImageOptions.HDR drops the camera's depth of field")
	}
}

// TestRenderImageAuxiliaryShadingsSkipDepthOfField checks that the depth, normal and object ID passes ignore the camera's depth of field, so a blur cannot blend two surfaces' values into one no surface has, including under MSAA, which depth of field refuses.
func TestRenderImageAuxiliaryShadingsSkipDepthOfField(t *testing.T) {
	for _, shading := range []scenemodel.Shading{scenemodel.ShadingDepth, scenemodel.ShadingNormal, scenemodel.ShadingObjectID} {
		t.Run(shading.String(), func(t *testing.T) {
			opts := scenemodel.RenderImageOptions{Shading: shading}
			plain := renderImage(t, renderImageDoc(true), nil, opts)
			blurred := renderImage(t, withDOF(renderImageDoc(true), "cam_main", &sceneformat.DOFDoc{FocusDistance: 30, FocusRange: 0.5, MaxBlur: 6}), nil, opts)
			if !bytes.Equal(blurred.Pix, plain.Pix) {
				d, x, y := maxChannelDiff(blurred, plain)
				t.Fatalf("the camera's depth of field changes the %s pass by %d at (%d, %d)", shading, d, x, y)
			}
			if _, err := scenemodel.RenderImage(withDOF(renderImageDoc(false), "cam_main", focusOnBox()), nil, scenemodel.RenderImageOptions{Width: 48, Height: 32, MSAA: 4, Shading: shading}); err != nil {
				t.Fatalf("RenderImage %s with a depth of field camera and MSAA 4: %v", shading, err)
			}
		})
	}
}

func TestRenderImageDepthOfFieldRejectsMSAA(t *testing.T) {
	for _, tc := range []struct {
		name string
		doc  *sceneformat.SceneDoc
		opts scenemodel.RenderImageOptions
	}{
		{"direct", renderImageDoc(false), scenemodel.RenderImageOptions{Width: 48, Height: 32, MSAA: 4}},
		{"hdr", renderImageDoc(false), scenemodel.RenderImageOptions{Width: 48, Height: 32, MSAA: 4, HDR: true}},
		{"adjustments", gradedDoc(reproAdjust()), scenemodel.RenderImageOptions{Width: 48, Height: 32, MSAA: 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := withDOF(tc.doc, "cam_main", focusOnBox())
			if _, err := scenemodel.RenderImage(doc, nil, tc.opts); err == nil || !strings.Contains(err.Error(), "depth of field requires MSAA 1") {
				t.Fatalf("RenderImage DOF with MSAA error = %v", err)
			}
		})
	}
}

// An ImageRenderer draws the same frame as RenderImage on every call, on the plain path, on the HDR path a graded scene takes, with the camera's depth of field on both paths and with a render region, and follows a node moved between calls.
func TestImageRendererRendersBuiltSceneRepeatedly(t *testing.T) {
	const w, h = 48, 32
	for name, tc := range map[string]struct {
		doc  func() *sceneformat.SceneDoc
		opts scenemodel.RenderImageOptions
	}{
		"plain":      {func() *sceneformat.SceneDoc { return renderImageDoc(false) }, scenemodel.RenderImageOptions{Width: w, Height: h}},
		"graded":     {func() *sceneformat.SceneDoc { return gradedDoc(reproAdjust()) }, scenemodel.RenderImageOptions{Width: w, Height: h}},
		"dof":        {func() *sceneformat.SceneDoc { return withDOF(renderImageDoc(false), "cam_main", focusOnBox()) }, scenemodel.RenderImageOptions{Width: w, Height: h}},
		"graded dof": {func() *sceneformat.SceneDoc { return withDOF(gradedDoc(reproAdjust()), "cam_main", focusOnBox()) }, scenemodel.RenderImageOptions{Width: w, Height: h}},
		"region":     {func() *sceneformat.SceneDoc { return renderImageDoc(false) }, scenemodel.RenderImageOptions{Width: w, Height: h, Region: image.Rect(8, 4, 40, 28)}},
	} {
		t.Run(name, func(t *testing.T) {
			want, err := scenemodel.RenderImage(tc.doc(), nil, tc.opts)
			if err != nil {
				t.Fatalf("RenderImage: %v", err)
			}
			built, err := scenemodel.Build(tc.doc(), scene3d.NewScene().Root(), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			renderer, err := scenemodel.NewImageRenderer(built, tc.opts)
			if err != nil {
				t.Fatalf("NewImageRenderer: %v", err)
			}
			defer renderer.Close()
			render := func() []byte {
				t.Helper()
				img, err := renderer.RenderSceneCamera()
				if err != nil {
					t.Fatalf("RenderSceneCamera: %v", err)
				}
				return img.Pix
			}
			for i := range 2 {
				if got := render(); !bytes.Equal(got, want.Pix) {
					t.Fatalf("render %d differs from RenderImage", i)
				}
			}
			box := built.Objects["box"]
			box.SetPosition(box.Local.Pos.Add(math3d.Vec3{X: 1.5}))
			if got := render(); bytes.Equal(got, want.Pix) {
				t.Fatal("moving the box between renders left the frame unchanged")
			}
		})
	}
}

// Render draws from a caller's camera, such as one a timeline posed, crops it to the render region without modifying it, and matches RenderSceneCamera when given the scene camera on a scene without depth of field.
func TestImageRendererRenderFromCamera(t *testing.T) {
	const w, h = 48, 32
	opts := scenemodel.RenderImageOptions{Width: w, Height: h, Region: image.Rect(8, 4, 40, 28)}
	built, err := scenemodel.Build(renderImageDoc(false), scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	renderer, err := scenemodel.NewImageRenderer(built, opts)
	if err != nil {
		t.Fatalf("NewImageRenderer: %v", err)
	}
	defer renderer.Close()
	want, err := renderer.RenderSceneCamera()
	if err != nil {
		t.Fatalf("RenderSceneCamera: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("scene has no active camera")
	}
	before := *cam
	got, err := renderer.Render(cam)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if *cam != before {
		t.Fatalf("Render modified the camera: %+v, want %+v", *cam, before)
	}
	if got.Bounds() != image.Rect(0, 0, 32, 24) || !bytes.Equal(got.Pix, want.Pix) {
		t.Fatalf("Render from the scene camera = %v image differing from RenderSceneCamera", got.Bounds())
	}
	if _, err := renderer.Render(nil); err == nil {
		t.Fatal("Render(nil) succeeded")
	}
}

// vignetteScreenEffect is the strong vignette the screen-effect tests add, dark enough to change the corner of any frame.
func vignetteScreenEffect() []sceneformat.ScreenEffectDoc {
	return []sceneformat.ScreenEffectDoc{{Effect: "vignette", Uniforms: map[string]any{"strength": 1.0, "radius": 0.2, "softness": 0.4}}}
}

func TestRenderImageAppliesScreenEffectsOnHDRPath(t *testing.T) {
	const w, h = 96, 64
	for _, tc := range []struct {
		name   string
		adjust bool
		opts   scenemodel.RenderImageOptions
	}{
		{name: "adjustments", adjust: true, opts: scenemodel.RenderImageOptions{Width: w, Height: h}},
		{name: "opts.HDR", opts: scenemodel.RenderImageOptions{Width: w, Height: h, HDR: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plainDoc, vignetteDoc := renderImageDoc(false), renderImageDoc(false)
			if tc.adjust {
				plainDoc.Environment.Adjustments = &sceneformat.ColorAdjustDoc{Brightness: 1}
				vignetteDoc.Environment.Adjustments = &sceneformat.ColorAdjustDoc{Brightness: 1}
			}
			vignetteDoc.Environment.ScreenEffects = vignetteScreenEffect()
			plain, err := scenemodel.RenderImage(plainDoc, nil, tc.opts)
			if err != nil {
				t.Fatalf("RenderImage plain: %v", err)
			}
			effected, err := scenemodel.RenderImage(vignetteDoc, nil, tc.opts)
			if err != nil {
				t.Fatalf("RenderImage vignette: %v", err)
			}
			if got, want := effected.RGBAAt(w/2, h/2), plain.RGBAAt(w/2, h/2); got != want {
				t.Fatalf("vignette center pixel = %v, want unchanged %v", got, want)
			}
			corner, plainCorner := effected.RGBAAt(0, 0), plain.RGBAAt(0, 0)
			if corner.R >= plainCorner.R || corner.G >= plainCorner.G || corner.B >= plainCorner.B {
				t.Fatalf("plain corner %v vignette corner %v, want the vignette to darken it", plainCorner, corner)
			}
		})
	}
}

func TestRendererApplyScreenEffectsMatchesRenderImage(t *testing.T) {
	const w, h = 96, 64
	doc := renderImageDoc(false)
	doc.Environment.ScreenEffects = vignetteScreenEffect()
	want, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam, ok := built.ActiveCamera(float32(w) / h)
	if !ok {
		t.Fatal("ActiveCamera returned none")
	}
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	r.SetViewport(w, h)
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := dev.BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x000000))}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.DrawSky(pass)
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	frame := image.NewRGBA(src.Bounds())
	copy(frame.Pix, src.Pix)
	got, err := r.ApplyScreenEffects(frame)
	if err != nil {
		t.Fatalf("Renderer.ApplyScreenEffects: %v", err)
	}
	if !bytes.Equal(got.Pix, want.Pix) {
		d, x, y := maxChannelDiff(got, want)
		t.Fatalf("Renderer.ApplyScreenEffects differs from RenderImage by %d at (%d, %d)", d, x, y)
	}

	// A closed or nil renderer has no scene, so it returns the frame untouched.
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	untouched := image.NewRGBA(image.Rect(0, 0, w, h))
	copy(untouched.Pix, src.Pix)
	for name, rr := range map[string]*scenemodel.Renderer{"closed": r, "nil": nil} {
		out, err := rr.ApplyScreenEffects(untouched)
		if err != nil || out != untouched || !bytes.Equal(out.Pix, src.Pix) {
			t.Fatalf("%s Renderer.ApplyScreenEffects = (%p, %v), want the frame unchanged", name, out, err)
		}
	}
}

const reproVignetteSceneYAML = `version: 4
name: vignette-repro
environment:
  sky: {kind: color, color: '#8899aa'}
  tonemapping: aces
  screenEffects:
    - effect: vignette
      uniforms: {strength: 0.8, radius: 0.3, softness: 0.6}
layers:
  - name: world
    objects:
      - id: cam
        y: 1.5
        posZ: 5
        camera: {fov: 50, near: 0.1, far: 50, current: true}
      - id: sun
        rotX: -0.7
        light: {kind: directional, color: '#ffffff', intensity: 2}
      - id: box
        mesh: box
`

func TestRenderImageVignetteReproGolden(t *testing.T) {
	const w, h = 96, 64
	doc, err := sceneformat.Parse([]byte(reproVignetteSceneYAML))
	if err != nil {
		t.Fatalf("Parse repro scene: %v", err)
	}
	plainDoc := doc.Clone()
	plainDoc.Environment.ScreenEffects = nil

	plain, err := scenemodel.RenderImage(plainDoc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage plain: %v", err)
	}
	got, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage vignette repro: %v", err)
	}
	assertReference(t, gametest.GoldenPath("", "vignette_repro"), got)

	if center, plainCenter := got.RGBAAt(w/2, h/2), plain.RGBAAt(w/2, h/2); center != plainCenter {
		t.Fatalf("repro vignette center pixel = %v, want unchanged %v", center, plainCenter)
	}
	if corner, plainCorner := got.RGBAAt(0, 0), plain.RGBAAt(0, 0); corner.R >= plainCorner.R || corner.G >= plainCorner.G || corner.B >= plainCorner.B {
		t.Fatalf("repro vignette corner = %v, want darker than %v", corner, plainCorner)
	}

	// Empty ScreenEffects renders byte-identically to absent ScreenEffects.
	emptyDoc := plainDoc.Clone()
	emptyDoc.Environment.ScreenEffects = []sceneformat.ScreenEffectDoc{}
	empty, err := scenemodel.RenderImage(emptyDoc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage empty screenEffects: %v", err)
	}
	if !bytes.Equal(empty.Pix, plain.Pix) {
		t.Fatal("empty screenEffects differs from absent screenEffects")
	}
}

func TestRenderImageScreenEffectsSkipAuxiliaryAndPreserveRegion(t *testing.T) {
	const w, h = 96, 64
	plainDoc := renderImageDoc(false)
	fxDoc := renderImageDoc(false)
	fxDoc.Environment.ScreenEffects = vignetteScreenEffect()

	for _, shading := range []scenemodel.Shading{scenemodel.ShadingDepth, scenemodel.ShadingNormal, scenemodel.ShadingObjectID} {
		plain, err := scenemodel.RenderImage(plainDoc, nil, scenemodel.RenderImageOptions{Width: w, Height: h, Shading: shading})
		if err != nil {
			t.Fatalf("RenderImage plain %s: %v", shading, err)
		}
		got, err := scenemodel.RenderImage(fxDoc, nil, scenemodel.RenderImageOptions{Width: w, Height: h, Shading: shading})
		if err != nil {
			t.Fatalf("RenderImage fx %s: %v", shading, err)
		}
		if !bytes.Equal(got.Pix, plain.Pix) {
			t.Fatalf("auxiliary shading %s was altered by screenEffects", shading)
		}
	}

	// Cropped Region render with vignette must match the same rectangle of the full frame.
	rect := image.Rect(0, 0, 32, 24)
	full, err := scenemodel.RenderImage(fxDoc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage full: %v", err)
	}
	cropped, err := scenemodel.RenderImage(fxDoc, nil, scenemodel.RenderImageOptions{Width: w, Height: h, Region: rect})
	if err != nil {
		t.Fatalf("RenderImage region: %v", err)
	}
	if diff, at := maxRegionDiff(cropped, full, rect); diff > 1 {
		t.Fatalf("region vignette differs from full frame by %d at %v", diff, at)
	}
}

func TestScreenEffectsEdgeCasesAndValidation(t *testing.T) {
	doc := renderImageDoc(false)
	doc.Environment.ScreenEffects = []sceneformat.ScreenEffectDoc{{
		Effect:   "vignette",
		Uniforms: map[string]any{"strength": int8(1), "radius": uint8(0), "softness": float32(0.4), "color": "#000000"},
	}}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build with integer uniform types: %v", err)
	}
	if out, err := built.ApplyScreenEffects(nil); err != nil || out != nil {
		t.Fatalf("ApplyScreenEffects(nil) = (%v, %v), want (nil, nil)", out, err)
	}
	empty := image.NewRGBA(image.Rect(0, 0, 0, 0))
	if out, err := built.ApplyScreenEffects(empty); err != nil || out != empty {
		t.Fatalf("ApplyScreenEffects(empty) = (%p, %v), want (%p, nil)", out, err, empty)
	}
	var nilBuilt *scenemodel.Built
	frame := image.NewRGBA(image.Rect(0, 0, 4, 4))
	if out, err := nilBuilt.ApplyScreenEffects(frame); err != nil || out != frame {
		t.Fatalf("nil Built.ApplyScreenEffects = (%p, %v), want (%p, nil)", out, err, frame)
	}

	for _, tc := range []struct {
		name string
		fx   []sceneformat.ScreenEffectDoc
	}{
		{name: "unknown effect", fx: []sceneformat.ScreenEffectDoc{{Effect: "unknown"}}},
		{name: "unknown uniform", fx: []sceneformat.ScreenEffectDoc{{Effect: "vignette", Uniforms: map[string]any{"bogus": 1.0}}}},
		{name: "non-string color", fx: []sceneformat.ScreenEffectDoc{{Effect: "vignette", Uniforms: map[string]any{"color": 123}}}},
		{name: "bad color", fx: []sceneformat.ScreenEffectDoc{{Effect: "vignette", Uniforms: map[string]any{"color": "not-a-color"}}}},
		{name: "NaN uniform", fx: []sceneformat.ScreenEffectDoc{{Effect: "vignette", Uniforms: map[string]any{"strength": math.NaN()}}}},
		{name: "Inf uniform", fx: []sceneformat.ScreenEffectDoc{{Effect: "vignette", Uniforms: map[string]any{"radius": math.Inf(1)}}}},
		{name: "non-numeric uniform", fx: []sceneformat.ScreenEffectDoc{{Effect: "vignette", Uniforms: map[string]any{"softness": "bad"}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := renderImageDoc(false)
			bad.Environment.ScreenEffects = tc.fx
			if _, err := scenemodel.Build(bad, scene3d.NewScene().Root(), nil); err == nil {
				t.Fatalf("Build(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestScreenEffectsComposeWithEnvironmentLens(t *testing.T) {
	const w, h = 96, 64
	doc := renderImageDoc(false)
	doc.Environment.Lens = &sceneformat.LensDoc{
		Distortion:          &sceneformat.LensDistortionDoc{K1: 0.08, Scale: sceneformat.Float32(1.2)},
		ChromaticAberration: 0.004,
		Grain:               &sceneformat.FilmGrainDoc{Strength: 0.06, Seed: 3},
	}
	doc.Environment.ScreenEffects = vignetteScreenEffect()

	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build with lens + screenEffects: %v", err)
	}
	if !built.Environment.HasLens {
		t.Fatal("Environment.HasLens = false, want true")
	}
	lensChain, lensUniforms := built.Environment.LensChain(0)
	if lensChain == nil || lensChain.Len() != 3 || len(lensUniforms) != 3 {
		t.Fatalf("LensChain(0) = (%v, len %d), want 3 effects", lensChain, len(lensUniforms))
	}
	if built.Environment.ScreenEffects == nil || built.Environment.ScreenEffects.Len() != 1 {
		t.Fatalf("Environment.ScreenEffects = %v, want 1 effect", built.Environment.ScreenEffects)
	}

	raw := renderBuiltWithRenderer(t, built, w, h)
	withLens, err := lensChain.Reference(raw, w, h, lensUniforms)
	if err != nil {
		t.Fatalf("LensChain.Reference: %v", err)
	}
	composed, err := built.ApplyScreenEffects(withLens)
	if err != nil {
		t.Fatalf("ApplyScreenEffects after LensChain: %v", err)
	}
	if bytes.Equal(withLens.Pix, raw.Pix) {
		t.Fatal("LensChain did not modify frame")
	}
	if bytes.Equal(composed.Pix, withLens.Pix) {
		t.Fatal("ApplyScreenEffects did not modify lens-processed frame")
	}
	cornerLens, cornerComposed := withLens.RGBAAt(0, 0), composed.RGBAAt(0, 0)
	if cornerComposed.R >= cornerLens.R && cornerComposed.G >= cornerLens.G && cornerComposed.B >= cornerLens.B {
		t.Fatalf("vignette after lens did not darken corner: lens=%v composed=%v", cornerLens, cornerComposed)
	}
}
