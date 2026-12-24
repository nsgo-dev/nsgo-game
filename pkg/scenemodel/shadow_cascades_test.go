package scenemodel

import (
	"fmt"
	"image"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// shadowCascadesScene is #3672's repro: a sun with shadow block SUN_SHADOW over a 100 m ground and a 1 m cube 5 m in front of a camera at eye height, so the cube's shadow edge lies near the camera while the ground reaches far beyond maxDistance.
func shadowCascadesScene(sunShadow string) string {
	return fmt.Sprintf(`version: 4
name: shadow_cascades
environment:
  ambientColor: "#202020"
  ambientIntensity: 1
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.9
        rotY: 0.6
        light:
          kind: directional
          intensity: 3
          shadows: true
          shadow: %s
      - id: ground
        mesh: plane
        scaleX: 100
        scaleZ: 100
      - id: cube
        mesh: box
        "y": 0.5
        posZ: -5
      - id: cam
        "y": 1.6
        rotX: -0.22
        camera:
          projection: perspective
          fov: 50
          far: 200
          current: true
`, sunShadow)
}

func renderShadowCascadesScene(t *testing.T, sunShadow string, w, h int) *image.RGBA {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(shadowCascadesScene(sunShadow)))
	if err != nil {
		t.Fatalf("Parse(%s): %v", sunShadow, err)
	}
	img, err := RenderImage(doc, nil, RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage(%s): %v", sunShadow, err)
	}
	return img
}

// penumbraPixels counts the pixels of img's lower half whose red channel lies strictly inside the middle 60% between the darkest shadow and the lit ground straight below the cube, the soft part of a shadow edge.
func penumbraPixels(img *image.RGBA) (count int, shadow, lit uint8) {
	b := img.Bounds()
	lit = img.RGBAAt(b.Dx()/2, b.Dy()-1).R
	shadow = 255
	for y := b.Dy() / 2; y < b.Dy(); y++ {
		for x := range b.Dx() {
			shadow = min(shadow, img.RGBAAt(x, y).R)
		}
	}
	span := float64(lit) - float64(shadow)
	lo, hi := float64(shadow)+0.2*span, float64(lit)-0.2*span
	for y := b.Dy() / 2; y < b.Dy(); y++ {
		for x := range b.Dx() {
			if r := float64(img.RGBAAt(x, y).R); r > lo && r < hi {
				count++
			}
		}
	}
	return count, shadow, lit
}

// TestShadowCascadesSharpenNearShadowGolden renders #3672's repro with shadow.cascades 0 and 4 under the same maxDistance on the software device, compares both with testdata/golden/shadow_cascades_{off,on}.png, and checks that the cascades leave far fewer soft pixels along the cube's shadow edge. UPDATE_GOLDEN=1 rewrites the references.
func TestShadowCascadesSharpenNearShadowGolden(t *testing.T) {
	const w, h = 64, 36
	single := renderShadowCascadesScene(t, "{maxDistance: 40}", w, h)
	cascaded := renderShadowCascadesScene(t, "{cascades: 4, maxDistance: 40}", w, h)
	gametest.AssertGoldenTolerant(t, gametest.GoldenPath("", "shadow_cascades_off"), single, gametest.GoldenTolerance{Channel: 3, MaxRatio: 0.005})
	gametest.AssertGoldenTolerant(t, gametest.GoldenPath("", "shadow_cascades_on"), cascaded, gametest.GoldenTolerance{Channel: 3, MaxRatio: 0.005})

	singleSoft, singleShadow, singleLit := penumbraPixels(single)
	cascadedSoft, cascadedShadow, cascadedLit := penumbraPixels(cascaded)
	t.Logf("soft pixels: single map %d (shadow %d, lit %d), 4 cascades %d (shadow %d, lit %d)", singleSoft, singleShadow, singleLit, cascadedSoft, cascadedShadow, cascadedLit)
	if int(singleLit)-int(singleShadow) < 60 || int(cascadedLit)-int(cascadedShadow) < 60 {
		t.Fatalf("shadow contrast too low to measure: single map %d..%d, cascades %d..%d", singleShadow, singleLit, cascadedShadow, cascadedLit)
	}
	if cascadedSoft*2 > singleSoft {
		t.Fatalf("soft shadow-edge pixels: %d with 4 cascades, %d with one map; want the cascades at most half", cascadedSoft, singleSoft)
	}
}

func TestShadowCascadesReplaceDirectionalMap(t *testing.T) {
	single, _ := newShadowSettingsRenderer(t, "\n          shadow: {maxDistance: 40}", "", "", RendererOptions{})
	cascaded, _ := newShadowSettingsRenderer(t, "\n          shadow: {cascades: 4, maxDistance: 40, opacity: 0.7}", "", "", RendererOptions{})
	if single.csm != nil || single.dirShadow == nil {
		t.Fatal("cascades: 0 must keep the single directional shadow map")
	}
	if cascaded.csm == nil || cascaded.dirShadow != nil {
		t.Fatal("cascades: 4 must replace the directional shadow map with a cascaded one")
	}
	if got := cascaded.csm.Config().CascadeCount; got != 4 {
		t.Fatalf("cascade count = %d, want 4", got)
	}

	// Before a frame ShadowInfo already reports the configured cascade and atlas sizes.
	info := cascaded.ShadowInfo().Directional
	if info.Active || info.Resolution != DefaultShadowResolution || info.AtlasWidth != 2*DefaultShadowResolution || info.AtlasHeight != 2*DefaultShadowResolution {
		t.Fatalf("ShadowInfo().Directional before Prepare = %+v, want an inactive 512-texel cascade in a 1024x1024 atlas", info)
	}
	// RenderStats.TextureBytes counts the 2x2 cascade atlas instead of one map.
	depth := func(res uint32) int64 { return int64(res) * int64(res) * 4 }
	if got, want := int64(cascaded.sceneTextureBytes())-int64(single.sceneTextureBytes()), depth(2*DefaultShadowResolution)-depth(DefaultShadowResolution); got != want {
		t.Fatalf("scene texture bytes difference = %d, want %d (the cascade atlas less one map)", got, want)
	}

	cam := shadowTestCamera()
	for _, r := range []*Renderer{single, cascaded} {
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
	}
	singleInfo, info := single.ShadowInfo().Directional, cascaded.ShadowInfo().Directional
	if !info.Active || info.TileCount != 4 {
		t.Fatalf("ShadowInfo().Directional = %+v, want 4 active cascades", info)
	}
	if singleInfo.TileCount != 1 || singleInfo.Cascades != ([4]ShadowCascadeInfo{}) {
		t.Fatalf("single map ShadowInfo().Directional = %+v, want one tile and no cascades", singleInfo)
	}
	prevFar := float32(0)
	for i, c := range info.Cascades {
		if !(c.Near >= prevFar-1e-4) || !(c.Far > c.Near) || !(c.TexelSize > 0) {
			t.Fatalf("cascade %d = %+v after far %v, want consecutive depth ranges with a texel size", i, c, prevFar)
		}
		prevFar = c.Far
	}
	if !(math.Abs(float64(prevFar-40)) <= 1e-3) {
		t.Fatalf("last cascade ends at %v, want maxDistance 40", prevFar)
	}
	if info.TexelSize != info.Cascades[0].TexelSize || info.Extent != info.TexelSize*float32(info.Resolution) {
		t.Fatalf("Extent %v TexelSize %v, want the nearest cascade's %v", info.Extent, info.TexelSize, info.Cascades[0].TexelSize)
	}
	if !(info.TexelSize*4 <= singleInfo.TexelSize) {
		t.Fatalf("nearest cascade texel %v m, single map texel %v m; want the cascade at least 4x finer", info.TexelSize, singleInfo.TexelSize)
	}
	if !(info.Cascades[3].TexelSize > info.Cascades[0].TexelSize) {
		t.Fatalf("cascade texels %+v, want farther cascades coarser", info.Cascades)
	}
	// shadow.opacity reaches the shaders as the cascaded shadow strength (scene_env.extra.w); the single map keeps it 0.
	if cascaded.csmStrength != 0.7 || single.csmStrength != 0 {
		t.Fatalf("cascaded shadow strength = %v (single map %v), want 0.7 (0)", cascaded.csmStrength, single.csmStrength)
	}
}

// TestCascadeCasterPaddingHoldsScene checks that every cascade's depth range reaches the corner of the visible scene nearest the light, so a tall occluder outside a cascade's sphere still casts into it.
func TestCascadeCasterPaddingHoldsScene(t *testing.T) {
	// With maxDistance 8 the nearest cascade's sphere ends below the cube's top, 2.5 m up, so only the padding keeps the cube in its depth range.
	r, _ := newShadowSettingsRenderer(t, "\n          shadow: {cascades: 4, maxDistance: 8}", "", "", RendererOptions{})
	if _, err := r.PrepareScene(shadowTestCamera()); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	bounds, ok := r.worldBounds()
	if !ok {
		t.Fatal("no visible bounds")
	}
	frame := r.csmFrame
	if frame.CascadeCount != 4 || !(frame.Config.CasterPadding > 0) {
		t.Fatalf("frame has %d cascades and caster padding %v, want 4 and a positive padding", frame.CascadeCount, frame.Config.CasterPadding)
	}
	for i := range frame.CascadeCount {
		lvp := frame.Cascades[i].LightViewProj
		for corner := range 8 {
			p := bounds.Min
			if corner&1 != 0 {
				p.X = bounds.Max.X
			}
			if corner&2 != 0 {
				p.Y = bounds.Max.Y
			}
			if corner&4 != 0 {
				p.Z = bounds.Max.Z
			}
			// NDC depth 0 is the near (light) plane: no visible point may lie in front of it.
			if z := lvp.TransformPoint(p).Z; !(z >= -1e-4) {
				t.Fatalf("cascade %d: scene corner %v at depth %v lies in front of the near plane", i, p, z)
			}
		}
	}
}
