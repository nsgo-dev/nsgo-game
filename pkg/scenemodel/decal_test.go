package scenemodel_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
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

// decalDentPath is the normal map decalNormalResolver returns a dome for.
const decalDentPath = "fx/dent.png"

// decalNormalResolver resolves decalDentPath to a 32x32 normal map of a round dome filling the middle of the decal, flat around it, and every other path as decalImageResolver does.
type decalNormalResolver struct{ decalImageResolver }

func (r decalNormalResolver) Image(path string) (image.Image, error) {
	if path != decalDentPath {
		return r.decalImageResolver.Image(path)
	}
	const dim = 32
	img := image.NewNRGBA(image.Rect(0, 0, dim, dim))
	for y := range dim {
		for x := range dim {
			// u grows right and v grows up in the image, as the normal map's X and Y do.
			u := (float64(x)+0.5)/dim*2 - 1
			v := 1 - (float64(y)+0.5)/dim*2
			nx, ny, nz := 0.0, 0.0, 1.0
			if u*u+v*v < 0.64 {
				nx, ny = u, v
				l := math.Sqrt(nx*nx + ny*ny + nz*nz)
				nx, ny, nz = nx/l, ny/l, nz/l
			}
			enc := func(c float64) uint8 { return uint8(math.Round((c*0.5 + 0.5) * 255)) }
			img.SetNRGBA(x, y, color.NRGBA{R: enc(nx), G: enc(ny), B: enc(nz), A: 255})
		}
	}
	return img, nil
}

// normalDecalScene is decalScene's ground under a low sun with a 3x3 decal, with the dome normal map when normal is true.
func normalDecalScene(t *testing.T, normal bool) *sceneformat.SceneDoc {
	t.Helper()
	extra := ""
	if normal {
		extra = ", normal: " + decalDentPath
	}
	src := strings.ReplaceAll(decalSceneYAML, "%RECEIVER%", "mesh: plane")
	src = strings.ReplaceAll(src, "size: [1, 1, 2]%DECAL%", "size: [3, 3, 2]"+extra)
	// A low sun, 30 degrees above the ground, leaves the flat decal room to brighten where the dome faces it.
	src = strings.ReplaceAll(src, "rotX: -1.2", "rotX: -0.52")
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return doc
}

func renderNormalDecalScene(t *testing.T, normal bool, opts scenemodel.RenderImageOptions) *image.RGBA {
	t.Helper()
	opts.Width, opts.Height = 64, 64
	img, err := scenemodel.RenderImage(normalDecalScene(t, normal), decalNormalResolver{}, opts)
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	return img
}

func decalPixelSum(c color.RGBA) int { return int(c.R) + int(c.G) + int(c.B) }

// TestRendererShadesSceneDecalNormalMap draws a decal whose normal map is a dome under the scene's sun, which shines from the +Z side, the bottom of the downward view (#3702). The dome's slope facing the sun is brighter and the slope facing away darker than the same decal without the normal map, in the display and the linear HDR path; the unlit view ignores the normal map.
func TestRendererShadesSceneDecalNormalMap(t *testing.T) {
	// The 3x3 box covers about 42 of the 64 pixels across; the dome fills its middle 80%, about 16 pixels either side of the center.
	const cx, near, far = 32, 32 + 9, 32 - 9
	for _, tc := range []struct {
		name string
		opts scenemodel.RenderImageOptions
	}{
		{"display", scenemodel.RenderImageOptions{Shading: scenemodel.ShadingLit}},
		{"hdr", scenemodel.RenderImageOptions{Shading: scenemodel.ShadingLit, HDR: true}},
	} {
		flat := renderNormalDecalScene(t, false, tc.opts)
		bumpy := renderNormalDecalScene(t, true, tc.opts)
		if tc.name == "display" {
			assertReference(t, gametest.GoldenPath("", "decal_normal_map"), bumpy)
		}
		if f, b := decalPixelSum(flat.RGBAAt(cx, near)), decalPixelSum(bumpy.RGBAAt(cx, near)); b <= f+15 {
			t.Errorf("%s: slope facing the sun sums to %d, %d without the normal map; want it clearly brighter", tc.name, b, f)
		}
		if f, b := decalPixelSum(flat.RGBAAt(cx, far)), decalPixelSum(bumpy.RGBAAt(cx, far)); b >= f-15 {
			t.Errorf("%s: slope facing away sums to %d, %d without the normal map; want it clearly darker", tc.name, b, f)
		}
		// Outside the dome the normal map is flat, and outside the decal the ground is untouched.
		for _, p := range [][2]int{{cx, 32 + 19}, {4, 4}} {
			fc, bc := flat.RGBAAt(p[0], p[1]), bumpy.RGBAAt(p[0], p[1])
			if d := decalPixelSum(bc) - decalPixelSum(fc); d > 6 || d < -6 {
				t.Errorf("%s: pixel %v is %v with the normal map, %v without; want them equal", tc.name, p, bc, fc)
			}
		}
	}
	unlit := scenemodel.RenderImageOptions{Shading: scenemodel.ShadingUnlit}
	if got, want := renderNormalDecalScene(t, true, unlit), renderNormalDecalScene(t, false, unlit); !bytes.Equal(got.Pix, want.Pix) {
		t.Error("unlit: the normal map changes the image")
	}
}

func TestBuildResolvesSceneDecalNormalMap(t *testing.T) {
	built, err := scenemodel.Build(normalDecalScene(t, true), scene3d.NewScene().Root(), decalNormalResolver{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if n := built.Decals[0].Normal; n == nil || n.Bounds().Dx() != 32 {
		t.Fatalf("Normal = %v, want the 32x32 dome", n)
	}
}
