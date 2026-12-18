package lightbake_test

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d/lightbake"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// tintedPlanesSceneYAML is issue #3817's tint repro extended to a hierarchy: under a sun from straight above, a black sky and the default ambient light, a group (its modulate is %q) holds a plane tinted red, a plane modulated green and a plain plane, all white, fully rough and with IOR 1.
const tintedPlanesSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  tonemapping: none
layers:
  - name: world
    objects:
      - id: group
        modulate: %q
        children:
          - {id: tinted, mesh: plane, x: -2, scaleX: 1.8, scaleZ: 1.8, tint: '#ff0000', material: materials/white.material.yaml}
          - {id: modulated, mesh: plane, scaleX: 1.8, scaleZ: 1.8, modulate: '#00ff00', material: materials/white.material.yaml}
          - {id: plain, mesh: plane, x: 2, scaleX: 1.8, scaleZ: 1.8, material: materials/white.material.yaml}
      - {id: sun, rotX: -1.5707963, light: {kind: directional, intensity: 2}}
`

// channelsMatch reports whether got is within 5% of want, or 0.01 of it for a dark channel, in every channel.
func channelsMatch(got, want math3d.Vec3) bool {
	for _, c := range [][2]float32{{got.X, want.X}, {got.Y, want.Y}, {got.Z, want.Z}} {
		if d := math.Abs(float64(c[0] - c[1])); d > 0.01 && d > 0.05*math.Abs(float64(c[1])) {
			return false
		}
	}
	return true
}

// TestRenderCameraObjectColorMatchesRasterizer checks #3817's tint and modulate repro: each plane path-traces in the rasterizer's hue, an object's tint colors only its own parts, and a parent's modulate colors every child.
func TestRenderCameraObjectColorMatchesRasterizer(t *testing.T) {
	const w, h = 48, 16
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Y: 3}, 1.5, 3, 0.01, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3{Z: -1})
	planes := []struct {
		name string
		at   math3d.Vec3
	}{{"tinted", math3d.Vec3{X: -2}}, {"modulated", math3d.Vec3{}}, {"plain", math3d.Vec3{X: 2}}}
	var plainUnderWhite math3d.Vec3
	for _, group := range []string{"#ffffff", "#8080ff"} {
		built := buildTestScene(t, fmt.Sprintf(tintedPlanesSceneYAML, group), whiteMatteFS)
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 32, DirectOnly: true, Seed: 3})
		if err != nil {
			t.Fatal(err)
		}
		raster := rasterLinear(t, built, cam, w, h)
		for _, p := range planes {
			tr, ra := blockMean(t, cam, w, h, 2, p.at, img.At), blockMean(t, cam, w, h, 2, p.at, raster)
			t.Logf("group %s, %s plane: pathtrace %.3f, raster %.3f", group, p.name, tr, ra)
			if !channelsMatch(tr, ra) {
				t.Errorf("group %s, %s plane: pathtrace %.3f, want the rasterizer's %.3f within 5%%", group, p.name, tr, ra)
			}
			if group == "#ffffff" && p.name == "plain" {
				plainUnderWhite = tr
			}
			if group == "#ffffff" && p.name == "tinted" && !(tr.X > 20*tr.Y && tr.X > 20*tr.Z) {
				t.Errorf("tinted plane %.3f, want red", tr)
			}
			if group == "#ffffff" && p.name == "modulated" && !(tr.Y > 20*tr.X && tr.Y > 20*tr.Z) {
				t.Errorf("modulated plane %.3f, want green", tr)
			}
			if group == "#8080ff" && p.name == "plain" && !(tr.Z > 3*tr.X && channelsMatch(math3d.Vec3{Z: tr.Z}, math3d.Vec3{Z: plainUnderWhite.Z})) {
				t.Errorf("plain plane under a #8080ff group %.3f, want blue at the white group's blue %.3f", tr, plainUnderWhite.Z)
			}
		}
	}
}

// blendCardSceneYAML is issue #3817's blend repro: an unlit #4080ff card in front of a lit red wall, seen straight on. %s is the card's blend mode.
const blendCardSceneYAML = `version: 4
environment:
  sky: {kind: color, color: "#000000"}
  tonemapping: none
layers:
  - name: world
    objects:
      - {id: wall, mesh: box, posZ: -1, scaleX: 6, scaleY: 6, scaleZ: 0.2, material: materials/red.material.yaml}
      - {id: card, mesh: plane, rotX: 1.5707963, scaleX: 1, scaleZ: 1, material: materials/card.material.yaml}
      - {id: sun, rotY: 0.3, light: {kind: directional, intensity: 2}}
`

// TestRenderCameraBlendModesMatchRasterizer checks #3817's blend cards: lighter adds the card to the wall behind it, multiply multiplies the wall by it, screen lightens the wall by it, each as the rasterizer composites it, where the path tracer used to draw the card opaque. Each card also leaves the wall around it unchanged, so it casts no shadow.
func TestRenderCameraBlendModesMatchRasterizer(t *testing.T) {
	const w, h = 24, 24
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 3}, 2, 1, 0.01, 50)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	for _, blend := range []string{"lighter", "multiply", "screen"} {
		mfs := fstest.MapFS{
			"materials/red.material.yaml":  {Data: []byte("type: material\nversion: 1\nbaseColor: '#c02010'\nroughness: 1\nior: 1\n")},
			"materials/card.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#4080ff'\nunlit: true\ndoubleSided: true\nblend: " + blend + "\n")},
		}
		built := buildTestScene(t, blendCardSceneYAML, mfs)
		img, err := lightbake.RenderCamera(built, cam, lightbake.CameraRenderOptions{Width: w, Height: h, Samples: 32, DirectOnly: true, Seed: 3})
		if err != nil {
			t.Fatal(err)
		}
		raster := rasterLinear(t, built, cam, w, h)
		for _, c := range []struct {
			name string
			at   math3d.Vec3
		}{{"card", math3d.Vec3{}}, {"wall beside the card", math3d.Vec3{X: 0.8, Y: 0.8, Z: -0.9}}} {
			tr, ra := blockMean(t, cam, w, h, 1, c.at, img.At), blockMean(t, cam, w, h, 1, c.at, raster)
			t.Logf("%s: %s pathtrace %.3f, raster %.3f", blend, c.name, tr, ra)
			if !channelsMatch(tr, ra) {
				t.Errorf("%s: %s path-traces %.3f, want the rasterizer's %.3f within 5%%", blend, c.name, tr, ra)
			}
		}
	}
}

// TestBakeSceneAppliesObjectColor checks that a white wall tinted red bakes the same lightmap as the same wall with the red material, so its bounce light carries the tint.
func TestBakeSceneAppliesObjectColor(t *testing.T) {
	atlas := func(wall, tint string) []byte {
		sceneYAML := strings.Replace(bounceWallSceneYAML, "material: materials/wall.material.yaml", "material: materials/"+wall+".material.yaml"+tint, 1)
		mfs := fstest.MapFS{
			"materials/floor.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 1\n")},
			"materials/white.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: '#ffffff'\nroughness: 1\n")},
			"materials/red.material.yaml":   {Data: []byte("type: material\nversion: 1\nbaseColor: '#c81e1e'\nroughness: 1\n")},
		}
		_, baked := bakeAndBuild(t, sceneYAML, mfs, 1)
		return baked.Files["scenes/card.lightmap_0.hdr"]
	}
	tinted, red, white := atlas("white", ", tint: '#c81e1e'"), atlas("red", ""), atlas("white", "")
	if len(tinted) == 0 {
		t.Fatal("no lightmap atlas")
	}
	if !bytes.Equal(tinted, red) {
		t.Error("the white wall tinted #c81e1e bakes a different lightmap from the #c81e1e wall")
	}
	if bytes.Equal(tinted, white) {
		t.Error("the tinted wall bakes the same lightmap as the untinted one")
	}
}
