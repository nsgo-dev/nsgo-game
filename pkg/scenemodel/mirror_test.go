package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const mirrorWidth, mirrorHeight = 160, 120

// mirrorLights are the shadow-casting lights a mirrored box is checked under, each placed off the box's mirror plane so a caster drawn inside-out moves its shadow.
var mirrorLights = map[string]string{
	"directional": `
      - id: light
        rotX: -0.9
        rotY: 0.5
        light:
          kind: directional
          shadows: true`,
	"spot": `
      - id: light
        x: 1.2
        "y": 3
        posZ: 1.2
        rotX: -1.1
        rotY: 0.6
        light:
          kind: spot
          intensity: 30
          range: 12
          outerCone: 50
          shadows: true`,
	"point": `
      - id: light
        x: 1.4
        "y": 2.2
        posZ: 1
        light:
          kind: point
          intensity: 20
          range: 12
          shadows: true`,
}

// mirrorShapes are the ways a scene puts a unit box on the subject object: a primitive mesh, a CSG root and a primitive with a double-sided material.
var mirrorShapes = map[string]string{
	"mesh":        `mesh: box`,
	"csg":         "csg:\n          shape: box\n          size: [1, 1, 1]",
	"doubleSided": "mesh: box\n        material: materials/two.material.yaml",
}

// mirrorAssets holds the double-sided material mirrorShapes uses.
var mirrorAssets = fstest.MapFS{
	"materials/two.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Two\nbaseColor: '#c08040'\ndoubleSided: true\n")},
}

// mirrorDoc is a floor, light and camera with the subject at rotY 0.6 scaled by scaleX and scaleZ. A unit box is symmetric about every axis, so whatever the signs it is the same box and must render the same.
func mirrorDoc(t *testing.T, light, shape string, scaleX, scaleZ float32) *sceneformat.SceneDoc {
	t.Helper()
	src := fmt.Sprintf(`version: %d
name: Mirror
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane%s
      - id: cam
        "y": 2
        posZ: 3.5
        rotX: -0.45
        camera:
          current: true
      - id: subject
        "y": 0.5
        rotY: 0.6
        scaleX: %g
        scaleZ: %g
        %s
`, sceneformat.CurrentVersion, light, scaleX, scaleZ, shape)
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, src)
	}
	return doc
}

func renderMirror(t *testing.T, doc *sceneformat.SceneDoc) *image.RGBA {
	t.Helper()
	img, err := scenemodel.RenderImage(doc, scenemodel.NewAssets(mirrorAssets), scenemodel.RenderImageOptions{Width: mirrorWidth, Height: mirrorHeight})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	return img
}

// assertSameRender fails when more than a few edge pixels of got differ from want by more than a rounding step.
func assertSameRender(t *testing.T, name string, got, want *image.RGBA) {
	t.Helper()
	diff, n := gametest.DiffImageTolerant(got, want, 6)
	if limit := mirrorWidth * mirrorHeight / 200; n > limit {
		if dir := os.Getenv("MIRROR_TEST_OUT"); dir != "" {
			for suffix, img := range map[string]image.Image{"got": got, "want": want, "diff": diff} {
				f, err := os.Create(fmt.Sprintf("%s/%s.%s.png", dir, name, suffix))
				if err == nil {
					writePNG(t, f, img)
					_ = f.Close()
				}
			}
		}
		t.Errorf("%s: %d pixels differ from the unmirrored render, want at most %d", name, n, limit)
	}
}

// TestNegativeScaleRendersLikeTheUnmirroredBox renders a box mirrored on one axis (determinant negative) and on two (positive) under a directional, a spot and a point light with shadows, as a primitive, a CSG root and a double-sided primitive, and checks each matches the unmirrored box: same lit faces, no near faces culled, the same shadow (#3202).
func TestNegativeScaleRendersLikeTheUnmirroredBox(t *testing.T) {
	for lightName, light := range mirrorLights {
		for shapeName, shape := range mirrorShapes {
			want := renderMirror(t, mirrorDoc(t, light, shape, 1, 1))
			for _, m := range []struct {
				name           string
				scaleX, scaleZ float32
			}{{"mirrorX", -1, 1}, {"mirrorXZ", -1, -1}} {
				name := strings.Join([]string{lightName, shapeName, m.name}, ".")
				assertSameRender(t, name, renderMirror(t, mirrorDoc(t, light, shape, m.scaleX, m.scaleZ)), want)
			}
		}
	}
}

// mirrorModelDoc puts the test project's crate model (or its Lid node) at the origin scaled by scaleX in front of a camera on the Z axis, lit straight from above, so mirroring it in X mirrors the picture.
func mirrorModelDoc(t *testing.T, node string, scaleX float32) *sceneformat.SceneDoc {
	t.Helper()
	nodeLine := ""
	if node != "" {
		nodeLine = "\n        modelNode: " + node
	}
	src := fmt.Sprintf(`version: %d
name: MirrorModel
layers:
  - name: level
    objects:
      - id: light
        rotX: -1.5707964
        light:
          kind: directional
          intensity: 2
      - id: cam
        "y": 1.2
        posZ: 2.6
        rotX: -0.4
        camera:
          current: true
      - id: subject
        "y": 0.3
        rotY: 0.5
        scaleX: %g
        model: models/crate.glb%s
`, sceneformat.CurrentVersion, scaleX, nodeLine)
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, src)
	}
	return doc
}

// flipX returns img mirrored left to right.
func flipX(img *image.RGBA) *image.RGBA {
	b := img.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, img, b.Min, draw.Src)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			out.SetRGBA(x, y, img.RGBAAt(b.Max.X-1-(x-b.Min.X), y))
		}
	}
	return out
}

// TestNegativeScaleMirrorsAModel renders the textured crate model and its Lid model node at scaleX -1 and checks each is the left-right mirror image of the same model at scale 1 (#3202). The rotY 0.5 of the unmirrored model is the rotY -0.5 of the mirrored one, so the unmirrored reference uses -0.5.
func TestNegativeScaleMirrorsAModel(t *testing.T) {
	assets := scenemodel.NewAssets(os.DirFS(projectDir))
	render := func(doc *sceneformat.SceneDoc) *image.RGBA {
		img, err := scenemodel.RenderImage(doc, assets, scenemodel.RenderImageOptions{Width: mirrorWidth, Height: mirrorHeight})
		if err != nil {
			t.Fatalf("RenderImage: %v", err)
		}
		return img
	}
	for _, node := range []string{"", "Lid"} {
		ref := mirrorModelDoc(t, node, 1)
		ref.Layers[0].Objects[2].RotY = -0.5
		want := flipX(render(ref))
		assertSameRender(t, "model"+node, render(mirrorModelDoc(t, node, -1)), want)
	}
}

// mirrorLightmapFloor renders a floor plane scaled by scaleX that draws through the baked lightmap pipeline, lit by a uniform warm lightmap.
func mirrorLightmapFloor(t *testing.T, scaleX float32) *image.RGBA {
	t.Helper()
	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 0.7, Y: 0.3, Z: 0.05}
	}
	rgbmImg, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, rgbmImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	planeMesh, err := scenemodel.PrimitiveMesh("plane")
	if err != nil {
		t.Fatalf("PrimitiveMesh(plane): %v", err)
	}
	uv2Bin, err := render3d.EncodeUV2Buffer(planeMesh.UVs)
	if err != nil {
		t.Fatalf("EncodeUV2Buffer: %v", err)
	}
	sceneYAML := fmt.Sprintf(`version: %d
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        scaleX: %g
        scaleZ: 4
        lightmap:
          static: true
`, sceneformat.CurrentVersion, scaleX)
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(&render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases:   []render3d.LightmapAtlasDoc{{ID: "atlas0", Path: "scenes/test.lightmap_0.png", Width: lmSize, Height: lmSize, Encoding: "rgbm", RGBMMaxRange: 8}},
		Objects: []render3d.LightmapObjectDoc{{
			Object:    "floor",
			Atlas:     "atlas0",
			Scale:     render3d.LightmapVec2{1, 1},
			Intensity: 1,
			UV2:       render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: "scenes/test.uv2.bin", VertexCount: len(planeMesh.UVs)},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}
	fsys := fstest.MapFS{
		"scenes/test.scene.yaml":     {Data: []byte(sceneYAML)},
		"scenes/test.lightmaps.yaml": {Data: sidecarYAML},
		"scenes/test.lightmap_0.png": {Data: pngBuf.Bytes()},
		"scenes/test.uv2.bin":        {Data: uv2Bin},
	}
	built, err := scenemodel.BuildWith(doc, scene3d.NewNode("root"), scenemodel.NewAssets(fsys), scenemodel.BuildOptions{ScenePath: "scenes/test.scene.yaml"})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	if !built.HasLightmaps() {
		t.Fatal("the floor has no lightmap")
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 2.5, Z: 3.5}, math3d.DegToRad(50), float32(mirrorWidth)/mirrorHeight, 0.1, 20)
	cam.LookAt(math3d.Vec3{Y: 0.2}, math3d.Vec3Up())
	return renderSceneCamera(t, built, cam, mirrorWidth, mirrorHeight)
}

// TestNegativeScaleMirrorsALightmappedPart checks a part drawn through the baked lightmap pipeline keeps its front face when mirrored (#3202): a lightmapped floor at scaleX -4 renders like the one at scaleX 4 instead of being culled.
func TestNegativeScaleMirrorsALightmappedPart(t *testing.T) {
	assertSameRender(t, "lightmap", mirrorLightmapFloor(t, -4), mirrorLightmapFloor(t, 4))
}

// mirrorReproYAML is the scene from #3202: an unmirrored box, the same box mirrored by scaleX -1 and a mirrored CSG box, under a shadow-casting sun.
const mirrorReproYAML = `version: %d
name: MirrorWinding
layers:
  - name: level
    objects:
      - id: floor
        scaleX: 8
        scaleZ: 4
        mesh: plane
      - id: sun
        rotX: -0.9
        rotY: 0.5
        light:
          kind: directional
          shadows: true
      - id: cam
        "y": 2
        posZ: 5
        rotX: -0.35
        camera:
          current: true
      - id: box
        x: -2
        "y": 0.5
        rotY: 0.6
        mesh: box
      - id: box-mirrored
        "y": 0.5
        rotY: -0.6
        scaleX: -1
        mesh: box
      - id: csg-mirrored
        x: 2
        "y": 0.5
        rotY: -0.6
        scaleX: -1
        csg:
          shape: box
          size: [1, 1, 1]
`

// TestMirrorWindingGolden renders the #3202 scene and compares it with testdata/golden/mirror_winding.png, where the mirrored box and CSG box show their near faces, lit and shadowed like the unmirrored box. UPDATE_GOLDEN=1 rewrites the reference.
func TestMirrorWindingGolden(t *testing.T) {
	doc, err := sceneformat.Parse(fmt.Appendf(nil, mirrorReproYAML, sceneformat.CurrentVersion))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	img, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: 320, Height: 200})
	if err != nil {
		t.Fatalf("RenderImage: %v", err)
	}
	assertReference(t, gametest.GoldenPath("", "mirror_winding"), img)
}
