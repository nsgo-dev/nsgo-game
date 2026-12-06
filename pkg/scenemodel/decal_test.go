package scenemodel_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// decalRed is the texel of every decal texture decalImageResolver returns.
var decalRed = color.NRGBA{R: 220, G: 30, B: 30, A: 255}

// decalImageResolver resolves every image path to a 2x2 opaque decalRed texture and has no models.
type decalImageResolver struct{}

func (decalImageResolver) Model(string) (*gltf.Document, error) { return nil, errors.New("no models") }
func (decalImageResolver) Image(string) (image.Image, error) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetNRGBA(x, y, decalRed)
		}
	}
	return img, nil
}

// decalSceneYAML is a camera looking straight down at a receiver with a 1x1 decal projected down onto it from above. The %RECEIVER% and %DECAL% placeholders take extra receiver and decal fields.
const decalSceneYAML = `version: 4
name: DecalScene
layers:
  - name: main
    objects:
      - id: cam
        "y": 4
        rotX: -1.5708
        camera: {fov: 60, current: true}
      - id: sun
        "y": 3
        rotX: -1.2
        light: {kind: directional}
      - id: ground
        scaleX: 8
        scaleZ: 8
        %RECEIVER%
      - id: scorch
        "y": 0.5
        rotX: -1.5708
        decal: {texture: fx/scorch.png, size: [1, 1, 2]%DECAL%}
`

func decalScene(t *testing.T, receiver, decal string) *sceneformat.SceneDoc {
	t.Helper()
	src := strings.ReplaceAll(decalSceneYAML, "%RECEIVER%", receiver)
	src = strings.ReplaceAll(src, "%DECAL%", decal)
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return doc
}

func renderDecalScene(t *testing.T, doc *sceneformat.SceneDoc, opts scenemodel.RenderImageOptions) *image.RGBA {
	t.Helper()
	opts.Width, opts.Height = 64, 64
	img, err := scenemodel.RenderImage(doc, decalImageResolver{}, opts)
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	return img
}

// isDecalRed reports whether c is the red of decalRed rather than the white or grey of the receiver.
func isDecalRed(c color.RGBA) bool {
	return int(c.R) > 3*int(c.G) && int(c.R) > 3*int(c.B) && c.R > 100
}

// TestAuxiliaryShadingsSkipSceneDecal checks that the depth, normal and object ID passes draw no decal, which would blend its texture over the receiver's exact value.
func TestAuxiliaryShadingsSkipSceneDecal(t *testing.T) {
	src := strings.ReplaceAll(decalSceneYAML, "%RECEIVER%", "mesh: plane")
	bare, err := sceneformat.Parse([]byte(strings.Replace(src, "        decal: {texture: fx/scorch.png, size: [1, 1, 2]%DECAL%}\n", "", 1)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for _, shading := range []scenemodel.Shading{scenemodel.ShadingDepth, scenemodel.ShadingNormal, scenemodel.ShadingObjectID} {
		opts := scenemodel.RenderImageOptions{Shading: shading}
		want := renderDecalScene(t, bare, opts)
		if got := renderDecalScene(t, decalScene(t, "mesh: plane", ""), opts); !bytes.Equal(got.Pix, want.Pix) {
			t.Errorf("%s: the decal changes the image", shading)
		}
	}
}

func TestRendererDrawsSceneDecal(t *testing.T) {
	for _, msaa := range []int{1, 4} {
		img := renderDecalScene(t, decalScene(t, "mesh: plane", ""), scenemodel.RenderImageOptions{Shading: scenemodel.ShadingUnlit, MSAA: msaa})
		if c := img.RGBAAt(32, 32); !isDecalRed(c) {
			t.Errorf("MSAA %d: center pixel %v, want the decal's red", msaa, c)
		}
		// The 1x1 box covers about the middle seventh of the 4.6-unit-wide view, so a pixel a quarter in from the edge is bare ground.
		if c := img.RGBAAt(16, 32); isDecalRed(c) || c.G < 200 {
			t.Errorf("MSAA %d: pixel outside the decal box %v, want the white ground", msaa, c)
		}
	}
}

func TestRendererDrawsSceneDecalInLinearOutput(t *testing.T) {
	for _, msaa := range []int{1, 4} {
		ldr := renderDecalScene(t, decalScene(t, "mesh: plane", ""), scenemodel.RenderImageOptions{Shading: scenemodel.ShadingLit, MSAA: msaa})
		hdr := renderDecalScene(t, decalScene(t, "mesh: plane", ""), scenemodel.RenderImageOptions{Shading: scenemodel.ShadingLit, MSAA: msaa, HDR: true})
		lc, hc := ldr.RGBAAt(32, 32), hdr.RGBAAt(32, 32)
		if !isDecalRed(hc) {
			t.Fatalf("MSAA %d: HDR center pixel %v, want the decal's red", msaa, hc)
		}
		// Written without decoding, the sRGB texel would be encoded a second time on resolve and come out far brighter than the display path draws it.
		if d := int(hc.G) - int(lc.G); d > 12 || d < -12 {
			t.Errorf("MSAA %d: HDR center pixel %v, display-path pixel %v: green differs by %d", msaa, hc, lc, d)
		}
	}
}

func TestRendererDecalHonorsLayers(t *testing.T) {
	for _, tc := range []struct {
		name, decal string
		want        bool
	}{
		{"zero matches every layer", "", true},
		{"matching mask", ", layers: 6", true},
		{"other layer", ", layers: 1", false},
	} {
		img := renderDecalScene(t, decalScene(t, "mesh: plane\n        layers: 4", tc.decal), scenemodel.RenderImageOptions{Shading: scenemodel.ShadingUnlit})
		if got := isDecalRed(img.RGBAAt(32, 32)); got != tc.want {
			t.Errorf("%s: decal drawn = %v, want %v (center %v)", tc.name, got, tc.want, img.RGBAAt(32, 32))
		}
	}
}

func TestRendererDecalSkipsHiddenReceiver(t *testing.T) {
	img := renderDecalScene(t, decalScene(t, "mesh: plane\n        visible: false", ""), scenemodel.RenderImageOptions{Shading: scenemodel.ShadingUnlit})
	if c := img.RGBAAt(32, 32); isDecalRed(c) {
		t.Fatalf("center pixel %v, want no decal floating where the hidden ground would be", c)
	}
}

func TestRendererDecalWrapsCurvedReceiver(t *testing.T) {
	doc := decalScene(t, "mesh: plane", "")
	objs := doc.Layers[0].Objects
	objs[2] = sceneformat.ObjectDoc{ID: "ball", Y: 0.5, Mesh: "sphere"}
	doc.Layers[0].Objects = objs
	img := renderDecalScene(t, doc, scenemodel.RenderImageOptions{Shading: scenemodel.ShadingUnlit})
	// The sphere's top is the nearest surface under the camera, and the decal's 1x1 box covers the sphere's whole width there.
	for _, x := range []int{32, 28, 36} {
		if c := img.RGBAAt(x, 32); !isDecalRed(c) {
			t.Errorf("pixel (%d, 32) on the sphere is %v, want the decal's red", x, c)
		}
	}
}

func TestBuildResolvesSceneDecal(t *testing.T) {
	built, err := scenemodel.Build(decalScene(t, "mesh: plane", ""), scene3d.NewScene().Root(), decalImageResolver{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Decals) != 1 || built.Decals[0].Object != "scorch" {
		t.Fatalf("decals = %#v, want one decal for scorch", built.Decals)
	}
	d := built.Decals[0]
	if d.Texture == nil || d.Value.HalfExtents != (math3d.Vec3{X: 0.5, Y: 0.5, Z: 1}) || d.Value.LayerMask != scene3d.LayerAll {
		t.Fatalf("decal = %#v, want a resolved texture, half extents (0.5, 0.5, 1) and every layer", d)
	}
}

func TestBuildSceneDecalNearFarTrimDepth(t *testing.T) {
	built, err := scenemodel.Build(decalScene(t, "mesh: plane", ", near: 0.5, far: 1"), scene3d.NewScene().Root(), decalImageResolver{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	d := built.Decals[0]
	if d.Value.HalfExtents.Z != 0.25 {
		t.Fatalf("half depth = %v, want 0.25 for near 0.5 and far 1", d.Value.HalfExtents.Z)
	}
	// The box's front face is 1 unit above the node at y 0.5, so the trimmed box spans y 1.0 down to 0.5 and is centered at y 0.75.
	if pos := d.WorldTransform().Pos; !approxVec3(pos, math3d.Vec3{Y: 0.75}, 1e-4) {
		t.Fatalf("box center = %v, want (0, 0.75, 0)", pos)
	}
	img := renderDecalScene(t, decalScene(t, "mesh: plane", ", near: 0.5, far: 1"), scenemodel.RenderImageOptions{Shading: scenemodel.ShadingUnlit})
	if c := img.RGBAAt(32, 32); isDecalRed(c) {
		t.Fatalf("center pixel %v, want no decal on ground 0.5 below the trimmed box", c)
	}
}

func TestBuildSceneDecalRejectsEmptyDepth(t *testing.T) {
	_, err := scenemodel.Build(decalScene(t, "mesh: plane", ", near: 2"), scene3d.NewScene().Root(), decalImageResolver{})
	if err == nil || !strings.Contains(err.Error(), "decal.near") {
		t.Fatalf("Build error = %v, want a decal.near field error", err)
	}
}

func TestBuildSceneDecalRequiresImageResolver(t *testing.T) {
	_, err := scenemodel.Build(decalScene(t, "mesh: plane", ""), scene3d.NewScene().Root(), nil)
	if err == nil || !strings.Contains(err.Error(), "decal.texture") {
		t.Fatalf("Build error = %v, want decal.texture field", err)
	}
}

func approxVec3(a, b math3d.Vec3, eps float32) bool {
	d := a.Sub(b)
	return d.X < eps && d.X > -eps && d.Y < eps && d.Y > -eps && d.Z < eps && d.Z > -eps
}
