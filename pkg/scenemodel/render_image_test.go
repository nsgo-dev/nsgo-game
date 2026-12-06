package scenemodel_test

import (
	"bytes"
	"image"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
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
