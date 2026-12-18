package scenemodel_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
)

// grayImage is a w by h single-channel height map whose texel at (x, y) is at(x, y).
func grayImage(w, h int, at func(x, y int) uint8) *image.Gray {
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetGray(x, y, color.Gray{Y: at(x, y)})
		}
	}
	return img
}

// bricksHeightMap is the relief bricksNormalMap shades: bricks at full height with bevelled edges, sunk mortar between them.
func bricksHeightMap() *image.Gray {
	const rowH, brickW, mortar, bevel = 32, 32, 2, 5
	return grayImage(64, 64, func(x, y int) uint8 {
		row := y / rowH
		by := y % rowH
		bx := (x + row*brickW/2) % brickW
		if by < mortar || bx < mortar {
			return 0
		}
		edge := min(by-mortar, rowH-1-by, bx-mortar, brickW-1-bx)
		if edge >= bevel {
			return 255
		}
		return uint8(128 + 127*edge/bevel)
	})
}

// parallaxFS is a project whose materials share a checker base color: materials/plain.material.yaml has nothing else, and materials/<name>.material.yaml adds the material lines extra[name], which may name textures/height.png (height) and textures/normal.png (normal).
func parallaxFS(t testing.TB, height, normal image.Image, extra map[string]string) fstest.MapFS {
	t.Helper()
	const base = "type: material\nversion: 1\nroughness: 0.8\nprocedural:\n  kind: checker\n  size: 64\n  scale: 8\n  colors: ['#d8d8d8', '#3a3a3a']\n"
	fsys := fstest.MapFS{"materials/plain.material.yaml": {Data: []byte(base)}}
	for name, lines := range extra {
		fsys["materials/"+name+".material.yaml"] = &fstest.MapFile{Data: []byte(base + lines)}
	}
	for path, img := range map[string]image.Image{"textures/height.png": height, "textures/normal.png": normal} {
		if img != nil {
			var buf bytes.Buffer
			writePNG(t, &buf, img)
			fsys[path] = &fstest.MapFile{Data: buf.Bytes()}
		}
	}
	return fsys
}

// floorSceneYAML is a 1 by 1 plane at height y drawn with material under a light from above.
func floorSceneYAML(material string, y float32) string {
	return fmt.Sprintf(`version: 4
layers:
  - name: level
    objects:
      - id: sun
        rotX: -1.1
        rotY: 0.3
        light:
          kind: directional
      - id: floor
        mesh: plane
        y: %g
        material: %s
`, y, material)
}

// grazingCamera looks down at the floor at about 20 degrees, where parallax shifts the texture most.
func grazingCamera(w, h int) *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 0.45, Z: 1.25}, math3d.DegToRad(40), float32(w)/float32(h), 0.05, 20)
	cam.LookAt(math3d.Vec3{Z: -0.1}, math3d.Vec3Up())
	return cam
}

var floorLight = normalMapLight(math3d.Vec3{X: 0.3, Y: -1, Z: -0.4})

// floorMismatch compares a and b where both draw the floor: it returns how many such pixels there are and how many of them differ by more than 8 in a channel.
func floorMismatch(a, b *image.RGBA) (both, differ int) {
	cr, cg, cb, _ := core.RGB(clearHex).Components()
	clear := color.RGBA{R: uint8(cr*255 + 0.5), G: uint8(cg*255 + 0.5), B: uint8(cb*255 + 0.5), A: 255}
	far := func(p, q color.RGBA) bool {
		for _, d := range [...]int{int(p.R) - int(q.R), int(p.G) - int(q.G), int(p.B) - int(q.B)} {
			if d > 8 || d < -8 {
				return true
			}
		}
		return false
	}
	for y := a.Rect.Min.Y; y < a.Rect.Max.Y; y++ {
		for x := a.Rect.Min.X; x < a.Rect.Max.X; x++ {
			pa, pb := a.RGBAAt(x, y), b.RGBAAt(x, y)
			if !far(pa, clear) || !far(pb, clear) {
				continue
			}
			both++
			if far(pa, pb) {
				differ++
			}
		}
	}
	return both, differ
}

// TestParallaxMatchesSunkenFloor checks the direction and depth of the parallax shift (#3872): a floor whose height map is black everywhere, carved scale deep, must look like the same floor without a height map lowered by scale (one texture repeat is one meter on the plane), and unlike it at its own height or raised by scale.
func TestParallaxMatchesSunkenFloor(t *testing.T) {
	const w, h = 96, 54
	const depth = 0.1
	fsys := parallaxFS(t, grayImage(4, 4, func(int, int) uint8 { return 0 }), nil, map[string]string{
		"carved": fmt.Sprintf("heightMap:\n  texture: textures/height.png\n  scale: %g\n", depth),
	})
	render := func(material string, y float32) *image.RGBA {
		return renderView(t, buildYAML(t, floorSceneYAML(material, y), fsys), grazingCamera(w, h), floorLight, w, h)
	}
	carved := render("materials/carved.material.yaml", 0)
	sunk := render("materials/plain.material.yaml", -depth)
	both, differ := floorMismatch(carved, sunk)
	if both < 600 || differ*50 > both {
		t.Errorf("carved floor differs from the sunken one in %d of the %d pixels both draw, want under 2%%", differ, both)
	}
	for _, y := range []float32{0, depth} {
		if both, differ := floorMismatch(carved, render("materials/plain.material.yaml", y)); differ*5 < both {
			t.Errorf("carved floor differs from a plain one at y %g in only %d of %d pixels, want the shift to show", y, differ, both)
		}
	}
}

// TestParallaxRendersThroughRenderer draws a bricks floor with its normal and height maps at a grazing angle against its golden image, checks that it differs from the same floor with only the normal map, and that a heightMap scale of 0 draws exactly as no heightMap, with and without a normal map (#3872).
func TestParallaxRendersThroughRenderer(t *testing.T) {
	const w, h = 64, 36
	fsys := parallaxFS(t, bricksHeightMap(), bricksNormalMap(), map[string]string{
		"bricks":      "normalMap:\n  texture: textures/normal.png\nheightMap:\n  texture: textures/height.png\n  scale: 0.04\n",
		"normalOnly":  "normalMap:\n  texture: textures/normal.png\n",
		"flatHeight":  "normalMap:\n  texture: textures/normal.png\nheightMap:\n  texture: textures/height.png\n  scale: 0\n",
		"heightZero":  "heightMap:\n  texture: textures/height.png\n  scale: 0\n",
		"fewerLayers": "normalMap:\n  texture: textures/normal.png\nheightMap:\n  texture: textures/height.png\n  scale: 0.04\n  minLayers: 2\n  maxLayers: 2\n",
	})
	render := func(name string) *image.RGBA {
		return renderView(t, buildYAML(t, floorSceneYAML("materials/"+name+".material.yaml", 0), fsys), grazingCamera(w, h), floorLight, w, h)
	}
	bricks := render("bricks")
	assertReference(t, gametest.GoldenPath("", "parallax_bricks"), bricks)
	normalOnly := render("normalOnly")
	if px, _ := imageDiff(bricks, normalOnly); px < 60 {
		t.Errorf("parallax bricks differ from the normal-mapped floor in %d pixels, want the relief to show", px)
	}
	if px, _ := imageDiff(render("flatHeight"), normalOnly); px != 0 {
		t.Errorf("heightMap scale 0 with a normal map differs from the normal map alone in %d pixels, want none", px)
	}
	if px, _ := imageDiff(render("heightZero"), render("plain")); px != 0 {
		t.Errorf("heightMap scale 0 differs from no heightMap in %d pixels, want none", px)
	}
	if px, _ := imageDiff(render("fewerLayers"), bricks); px == 0 {
		t.Error("two parallax layers draw exactly as the default layer counts, want the layer counts to reach the shader")
	}
}

// TestBuildCarriesHeightMap checks that a material file's heightMap reaches Material.HeightTexture and Material.Height with its defaults filled in, and gives the part tangents without a normal map (#3872).
func TestBuildCarriesHeightMap(t *testing.T) {
	fsys := parallaxFS(t, bricksHeightMap(), nil, map[string]string{
		"defaults": "heightMap:\n  texture: textures/height.png\n",
		"custom":   "heightMap:\n  texture: textures/height.png\n  scale: 0.02\n  minLayers: 4\n  maxLayers: 12\n",
	})
	for _, tc := range []struct {
		name                 string
		scale                float32
		minLayers, maxLayers uint32
	}{{"defaults", 0.05, 8, 32}, {"custom", 0.02, 4, 12}} {
		p := buildYAML(t, floorSceneYAML("materials/"+tc.name+".material.yaml", 0), fsys).Drawables[0].Parts[0]
		m := p.Material
		if m.HeightTexture == nil || m.Height.Scale != tc.scale || m.Height.MinLayers != tc.minLayers || m.Height.MaxLayers != tc.maxLayers {
			t.Errorf("%s: HeightTexture %v, Height %+v; want a texture at scale %g with layers %d-%d", tc.name, m.HeightTexture != nil, m.Height, tc.scale, tc.minLayers, tc.maxLayers)
		}
		if len(p.Mesh.Tangents) != len(p.Mesh.Positions) {
			t.Errorf("%s: %d tangents for %d positions", tc.name, len(p.Mesh.Tangents), len(p.Mesh.Positions))
		}
	}
}
