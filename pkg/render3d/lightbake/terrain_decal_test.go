package lightbake_test

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// terrainFS returns a 16 m terrain (worlds/ridge.terrain.yaml) with origin (-8, 0, -8): flat west of x = 2, then a 58° cliff rising east of it. Three layers are splatted west to east: grass (green) west of x = -3, dirt (brown) from x = -1, blended between by their height maps with height-blend contrast 0.5, and rock (grey, a striped albedo) east of x = 1.5, which slope triplanar projects on the cliff. foliage is extra YAML for the terrain's foliage list.
func terrainFS(t *testing.T, foliage string) fstest.MapFS {
	t.Helper()
	const n = 33
	hm := image.NewGray16(image.Rect(0, 0, n, n))
	for z := range n {
		for c := range n {
			x := -8 + 0.5*float64(c)
			h := max(0, x-2) * 1.6 / 10
			hm.SetGray16(c, z, color.Gray16{Y: uint16(math.Round(h * 65535))})
		}
	}
	const s = 64
	splat := image.NewNRGBA(image.Rect(0, 0, s, s))
	for y := range s {
		for c := range s {
			x := -8 + 16*(float64(c)+0.5)/s
			grass := math3d.Clamp(float32((-1-x)/2), 0, 1)
			rock := float32(0)
			if x > 1.5 {
				rock = 1
			}
			dirt := (1 - grass) * (1 - rock)
			splat.SetNRGBA(c, y, color.NRGBA{R: uint8(255 * grass), G: uint8(math.Round(float64(255 * dirt))), B: uint8(255 * rock), A: 0})
		}
	}
	stripes := func(vertical bool, lo, hi uint8) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, 8, 8))
		for y := range 8 {
			for x := range 8 {
				v := lo
				if (vertical && x/2%2 == 0) || (!vertical && y/2%2 == 0) {
					v = hi
				}
				img.SetNRGBA(x, y, color.NRGBA{R: v, G: v, B: v, A: 255})
			}
		}
		return img
	}
	mfs := fstest.MapFS{
		"worlds/ridge.terrain.yaml": {Data: []byte(`version: 1
name: Ridge
cellSize: 0.5
heightScale: 10
origin: [-8, 0, -8]
heightmap: worlds/height.png
splatMaps: [worlds/splat.png]
heightBlendContrast: 0.5
triplanar: {enabled: true, slopeThreshold: 0.7, slopeBlend: 0.15, sharpness: 4, scale: 0.25}
layers:
  - {name: grass, color: [0.2, 0.6, 0.15], height: worlds/grass_height.png, roughness: 0.9, uvScale: [8, 8]}
  - {name: dirt, color: [0.5, 0.3, 0.15], height: worlds/dirt_height.png, roughness: 0.9, uvScale: [8, 8]}
  - {name: rock, color: [0.6, 0.6, 0.6], albedo: worlds/rock.png, roughness: 0.8, uvScale: [4, 4]}
` + foliage)},
		"worlds/height.png":       {Data: encodePNG(t, hm)},
		"worlds/splat.png":        {Data: encodePNG(t, splat)},
		"worlds/grass_height.png": {Data: encodePNG(t, stripes(true, 40, 220))},
		"worlds/dirt_height.png":  {Data: encodePNG(t, stripes(false, 60, 200))},
		"worlds/rock.png":         {Data: encodePNG(t, stripes(true, 80, 255))},
	}
	for k, v := range whiteMatteFS {
		mfs[k] = v
	}
	return mfs
}

// terrainSceneYAML is the terrain of terrainFS under a sun from the north-west, with a black sky, no ambient light (which the rasterizer does not occlude) and no tone mapping; %s is extra objects.
const terrainSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: ground, terrain: worlds/ridge.terrain.yaml}
%s      - {id: sun, rotX: -0.9, rotY: -2.3, light: {kind: directional, intensity: 2}}
`

func terrainCamera() *scene3d.Camera {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: -9, Y: 9, Z: 9}, math3d.DegToRad(50), 1.5, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 1, Y: 1}, math3d.Vec3Up())
	return cam
}

// TestRenderCameraTracesTerrain checks #3815's terrain repro: a terrain path-traces where and as the rasterizer draws it, on its flat grass, across the height-blended grass-to-dirt boundary, and on the cliff, where slope triplanar projects the rock layer.
func TestRenderCameraTracesTerrain(t *testing.T) {
	built := buildTestScene(t, fmt.Sprintf(terrainSceneYAML, ""), terrainFS(t, ""))
	cam := terrainCamera()
	const w, h = 96, 64
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 64, DirectOnly: true, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	raster := rasterLinear(t, built, cam, w, h)
	for _, p := range []struct {
		name string
		at   math3d.Vec3
	}{
		{"grass", math3d.Vec3{X: -4, Z: 3}},
		{"grass-dirt boundary", math3d.Vec3{X: -2, Z: 2}},
		{"dirt", math3d.Vec3{X: 0, Z: 2}},
		{"cliff", math3d.Vec3{X: 4, Y: 3.2}},
		{"cliff top", math3d.Vec3{X: 6, Y: 6.4, Z: -2}},
	} {
		tr, ra := blockMean(t, cam, w, h, 2, p.at, img.At), blockMean(t, cam, w, h, 2, p.at, raster)
		t.Logf("%s: pathtrace %.3f, raster %.3f", p.name, tr, ra)
		if !(tr.X+tr.Y+tr.Z >= 0.05) {
			t.Errorf("%s: pathtrace %.3f, want the terrain", p.name, tr)
		}
		if !channelsMatch(tr, ra) {
			t.Errorf("%s: pathtrace %.3f, want the rasterizer's %.3f within 5%%", p.name, tr, ra)
		}
	}
}

// sunDirection returns the direction built's light lightID shines in.
func sunDirection(t *testing.T, built *scenemodel.Built, lightID string) math3d.Vec3 {
	t.Helper()
	for _, l := range built.Lights {
		if l.Object == lightID {
			return l.Node.WorldTransform().Rot.RotateVec3(math3d.Vec3{Z: -1}).Norm()
		}
	}
	t.Fatalf("no light %q", lightID)
	return math3d.Vec3{}
}

// TestRenderCameraTerrainShadowsAndBounces checks that a box on a terrain shades it and takes its color: the terrain is darker in the box's shadow than beside it, and the box's face turned away from the sun is lit green by the grass beneath.
func TestRenderCameraTerrainShadowsAndBounces(t *testing.T) {
	const box = "      - {id: box, mesh: box, x: -4, \"y\": 0.5, posZ: 2, material: materials/white.material.yaml}\n"
	built := buildTestScene(t, fmt.Sprintf(terrainSceneYAML, box), terrainFS(t, ""))
	cam := terrainCamera()
	const w, h = 96, 64
	opts := lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 64, Bounces: 2, Seed: 1}
	img, err := lightbake.RenderCamera(built, cam, opts)
	if err != nil {
		t.Fatal(err)
	}
	dir := sunDirection(t, built, "sun")
	center := math3d.Vec3{X: -4, Y: 0.5, Z: 2}
	shadow := center.Add(dir.Scale(0.5 / -dir.Y))
	lit := shadow.Add(math3d.Vec3{X: dir.Z, Z: -dir.X}.Norm().Scale(2.5))
	inShadow, beside := blockMean(t, cam, w, h, 1, shadow, img.At), blockMean(t, cam, w, h, 1, lit, img.At)
	t.Logf("terrain in the box's shadow %.3f, beside it %.3f", inShadow, beside)
	if !(inShadow.Y < 0.6*beside.Y) {
		t.Errorf("terrain in the box's shadow %.3f, want darker than %.3f beside it", inShadow, beside)
	}

	// The sun shines toward +Z, so the box's +Z face, which the camera sees, is turned away from it.
	face := center.Add(math3d.Vec3{Y: -0.3, Z: 0.5})
	bounced := blockMean(t, cam, w, h, 1, face, img.At)
	t.Logf("box face away from the sun %.3f", bounced)
	if !(bounced.Y > 1.3*bounced.X && bounced.Y > 1.3*bounced.Z) {
		t.Errorf("box face away from the sun %.3f, want it green from the grass", bounced)
	}
}

// shrubFoliage scatters magenta boxes over terrainFS every 3 m and places one more, larger, at (-4, 2).
const shrubFoliage = `foliage:
  - name: shrubs
    mesh: box
    material: materials/shrub.material.yaml
    spacing: 3
    minScale: 0.5
    maxScale: 0.8
    maxSlopeDeg: 30
    baseMaxDistance: 60
    seed: 7
    instances:
      - {position: [-4, 2], scale: 1.4}
`

// TestRenderCameraTracesFoliage checks that a terrain's foliage instances path-trace where the rasterizer draws them: nearly every pixel either renders in the shrubs' magenta lies within a pixel of one the other renders so, and the explicitly placed shrub is among them.
func TestRenderCameraTracesFoliage(t *testing.T) {
	mfs := terrainFS(t, shrubFoliage)
	mfs["materials/shrub.material.yaml"] = &fstest.MapFile{Data: []byte("type: material\nversion: 1\nbaseColor: '#cc22cc'\nroughness: 0.8\nior: 1\n")}
	built := buildTestScene(t, fmt.Sprintf(terrainSceneYAML, ""), mfs)
	cam := terrainCamera()
	const w, h = 96, 64
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 32, DirectOnly: true, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	raster := rasterLinear(t, built, cam, w, h)
	magenta := func(c math3d.Vec3) bool { return c.X > 0.02 && c.X > 3*c.Y && c.Z > 3*c.Y }
	traced, drawn := make([]bool, w*h), make([]bool, w*h)
	for y := range h {
		for x := range w {
			traced[y*w+x], drawn[y*w+x] = magenta(img.At(x, y)), magenta(raster(x, y))
		}
	}
	// matched counts the pixels set in a that have a pixel set in b within one pixel, so antialiased silhouettes, which differ between the renderers, do not count as misses.
	matched := func(a, b []bool) (set, near int) {
		for y := range h {
			for x := range w {
				if !a[y*w+x] {
					continue
				}
				set++
			search:
				for dy := -1; dy <= 1; dy++ {
					for dx := -1; dx <= 1; dx++ {
						if xx, yy := x+dx, y+dy; xx >= 0 && xx < w && yy >= 0 && yy < h && b[yy*w+xx] {
							near++
							break search
						}
					}
				}
			}
		}
		return set, near
	}
	nt, tNear := matched(traced, drawn)
	nd, dNear := matched(drawn, traced)
	t.Logf("shrub pixels: path traced %d (%d near rasterized ones), rasterized %d (%d near path-traced ones)", nt, tNear, nd, dNear)
	if nd < 20 || !(float64(tNear) >= 0.95*float64(nt)) || !(float64(dNear) >= 0.95*float64(nd)) {
		t.Errorf("shrub pixels: path traced %d (%d near rasterized ones), rasterized %d (%d near path-traced ones); want at least 20 rasterized and 95%% of each near the other's", nt, tNear, nd, dNear)
	}
	if c := blockMean(t, cam, w, h, 0, math3d.Vec3{X: -4, Y: 1.2, Z: 2}, img.At); !magenta(c) {
		t.Errorf("explicit shrub at (-4, 2) path-traces %.3f, want magenta", c)
	}
}

// decalSceneYAML is two white planes under a sun from the north with a black sky and no ambient light or tone mapping: west on the default layer and east on layer 4. Three 1 m decals project straight down: a red one on the west plane at x = -2, a white one with a normal map tilted toward +X on the west plane at x = -2.5, z = 2, and a red one masked to layer 2 on the east plane at x = 2.
const decalSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: west, mesh: plane, x: -2, scaleX: 4, scaleZ: 8, material: materials/white.material.yaml}
      - {id: east, mesh: plane, x: 2, scaleX: 4, scaleZ: 8, layers: 4, material: materials/white.material.yaml}
      - {id: red, x: -2, "y": 0.5, rotX: -1.5708, decal: {texture: fx/red.png, size: [1, 1, 2]}}
      - {id: bump, x: -2.5, "y": 0.5, posZ: 2, rotX: -1.5708, decal: {texture: fx/white.png, normal: fx/tilted.png, size: [1, 1, 2]}}
      - {id: masked, x: 2, "y": 0.5, rotX: -1.5708, decal: {texture: fx/red.png, size: [1, 1, 2], layers: 2}}
      - {id: sun, rotX: -0.9, light: {kind: directional, intensity: 2}}
`

// TestRenderCameraAppliesDecals checks #3815's decal repro: a decal path-traces as part of the lit surface it lands on, recoloring it without changing how it is lit, tilting its shading normal by its normal map, and skipping receivers outside its layer mask, which the rasterizer skips too.
func TestRenderCameraAppliesDecals(t *testing.T) {
	solid := func(c color.NRGBA) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
		for y := range 4 {
			for x := range 4 {
				img.SetNRGBA(x, y, c)
			}
		}
		return encodePNG(t, img)
	}
	mfs := fstest.MapFS{
		"fx/red.png":   {Data: solid(color.NRGBA{R: 255, A: 255})},
		"fx/white.png": {Data: solid(color.NRGBA{R: 255, G: 255, B: 255, A: 255})},
		// The tangent-space normal (0.8, 0, 0.6) tilts the surface 53° toward +X, away from the sun's plane, so it catches less light.
		"fx/tilted.png": {Data: solid(color.NRGBA{R: 230, G: 128, B: 204, A: 255})},
	}
	for k, v := range whiteMatteFS {
		mfs[k] = v
	}
	built := buildTestScene(t, decalSceneYAML, mfs)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 7, Z: 6}, math3d.DegToRad(50), 1.5, 0.1, 100)
	cam.LookAt(math3d.Vec3{Z: 0.5}, math3d.Vec3Up())
	const w, h = 96, 64
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 32, DirectOnly: true, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	raster := rasterLinear(t, built, cam, w, h)
	at := func(p math3d.Vec3) math3d.Vec3 { return blockMean(t, cam, w, h, 1, p, img.At) }

	plain := at(math3d.Vec3{X: -1, Z: -2})
	red := at(math3d.Vec3{X: -2})
	t.Logf("plain plane %.3f, red decal %.3f", plain, red)
	if !(red.X > 10*red.Y && red.X > 10*red.Z) || !(math.Abs(float64(red.X/plain.X-1)) <= 0.05) {
		t.Errorf("red decal path-traces %.3f, want red and lit like the plain plane's %.3f", red, plain)
	}

	bump := at(math3d.Vec3{X: -2.5, Z: 2})
	t.Logf("tilted normal map %.3f", bump)
	if !(bump.X < 0.8*plain.X) || !(math.Abs(float64(bump.X/bump.Z-1)) <= 0.05) {
		t.Errorf("tilted normal map path-traces %.3f, want white and darker than the plain plane's %.3f", bump, plain)
	}

	eastPlain, masked := math3d.Vec3{X: 3, Z: -2}, math3d.Vec3{X: 2}
	for _, r := range []struct {
		name string
		at   func(x, y int) math3d.Vec3
	}{{"pathtrace", img.At}, {"raster", raster}} {
		ref, got := blockMean(t, cam, w, h, 1, eastPlain, r.at), blockMean(t, cam, w, h, 1, masked, r.at)
		t.Logf("%s: east plane %.3f, under the masked decal %.3f", r.name, ref, got)
		if !channelsMatch(got, ref) {
			t.Errorf("%s: under the decal masked off the east plane's layer %.3f, want the plain %.3f", r.name, got, ref)
		}
	}
}

// regionDecalYAML is a white plane under a sun with a black sky, no ambient light and no tone mapping, and a 2 m decal projecting straight down whose region is the top-right cell of fx/sheet.png.
const regionDecalYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  ambientIntensity: 0
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: ground, mesh: plane, scaleX: 4, scaleZ: 4, material: materials/white.material.yaml}
      - {id: mark, "y": 0.5, rotX: -1.5708, decal: {texture: fx/sheet.png, size: [2, 2, 2], region: [0.5, 0, 0.5, 0.5]}}
      - {id: sun, rotX: -0.9, light: {kind: directional, intensity: 2}}
`

// TestRenderCameraAppliesDecalRegion checks that a decal's region path-traces as the rasterizer draws it (#4219): every part of the box takes the top-right cell of a 2x2 sheet of one-texel cells, with no bilinear blend from the other cells.
func TestRenderCameraAppliesDecalRegion(t *testing.T) {
	sheet := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	sheet.SetNRGBA(0, 0, color.NRGBA{R: 255, A: 255})
	sheet.SetNRGBA(1, 0, color.NRGBA{G: 255, A: 255})
	sheet.SetNRGBA(0, 1, color.NRGBA{B: 255, A: 255})
	sheet.SetNRGBA(1, 1, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	mfs := fstest.MapFS{"fx/sheet.png": {Data: encodePNG(t, sheet)}}
	for k, v := range whiteMatteFS {
		mfs[k] = v
	}
	built := buildTestScene(t, regionDecalYAML, mfs)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 5}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	const w, h = 48, 48
	img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 4, DirectOnly: true, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []math3d.Vec3{{}, {X: -0.8, Z: -0.8}, {X: 0.8, Z: -0.8}, {X: -0.8, Z: 0.8}, {X: 0.8, Z: 0.8}} {
		if c := blockMean(t, cam, w, h, 0, p, img.At); !(c.Y > 0.05 && c.Y > 20*c.X && c.Y > 20*c.Z) {
			t.Errorf("decal at %v path-traces %.4f, want the top-right cell's green", p, c)
		}
	}
}
