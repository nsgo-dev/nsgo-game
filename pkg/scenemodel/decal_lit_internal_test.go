package scenemodel

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// litDecalShaderSizeLimit is NSGo's per-pipeline shader source limit, which every lit decal variant must stay within.
const litDecalShaderSizeLimit = 256 << 10

// TestLitDecalShaderVariantsCompile turns every lit part, normal-mapped, feature, normal-mapped feature, toon, terrain, transmissive and PBR lightmap shader into its lit decal variant and compiles it, for both light paths, both outputs and with and without vertex colors, within NSGo's shader size limit.
func TestLitDecalShaderVariantsCompile(t *testing.T) {
	check := func(name, src string, edit func(string) (string, error)) {
		t.Helper()
		if strings.Contains(src, "scene_decals") {
			t.Fatalf("%s: the shader without lit decals already calls scene_decals", name)
		}
		out, err := edit(src)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(out) > litDecalShaderSizeLimit {
			t.Errorf("%s: lit decal variant is %d bytes, over NSGo's %d", name, len(out), litDecalShaderSizeLimit)
		}
		if _, err := gpu.CompileWGSL(out); err != nil {
			t.Errorf("%s: lit decal variant (%d bytes) does not compile: %v", name, len(out), err)
		}
	}
	for _, fallback := range []bool{false, true} {
		for _, linear := range []bool{false, true} {
			for _, colored := range []bool{false, true} {
				tag := fmt.Sprintf("fallback=%v linear=%v colored=%v", fallback, linear, colored)
				lit, _, _, _ := sceneShaders(ShadingLit, fallback, linear, colored)
				normal, err := applyNormalMapWGSLEdits(lit, colored)
				if err != nil {
					t.Fatal(err)
				}
				feat, _ := featureLitShader(fallback, linear, colored)
				featNormal, err := normalMappedFeaturesWGSL(feat, colored)
				if err != nil {
					t.Fatal(err)
				}
				check("lit "+tag, lit, withSceneDecalsWGSL)
				check("normal-mapped "+tag, normal, withSceneDecalsWGSL)
				check("feature "+tag, feat, withSceneDecalsWGSL)
				check("normal-mapped feature "+tag, featNormal, withSceneDecalsWGSL)
				check("toon "+tag, toonShaderWGSL(fallback, linear, colored), withSceneDecalsWGSL)
			}
			tag := fmt.Sprintf("fallback=%v linear=%v", fallback, linear)
			terrain, _ := terrainShaderWGSLFor(ShadingLit, fallback, linear)
			check("terrain "+tag, terrain, withSceneDecalsTerrainWGSL)
			check("transmissive "+tag, transmissiveShaderWGSLFor(fallback, linear), withSceneDecalsWGSL)
		}
	}
	for name, src := range map[string]string{
		"lightmap":                render3d.PBRLightmapWGSL(),
		"linear lightmap":         render3d.PBRLightmapLinearWGSL(),
		"colored lightmap":        render3d.PBRLightmapColoredWGSL(),
		"colored linear lightmap": render3d.PBRLightmapColoredLinearWGSL(),
	} {
		check(name, src, withSceneDecalsLightmapWGSL)
	}
	// The variants fade on the geometric normal: geom_n where the stage has it, n in the toon and transmissive stages.
	lit, _, _, _ := sceneShaders(ShadingLit, false, false, false)
	if out, _ := withSceneDecalsWGSL(lit); !strings.Contains(out, "scene_decals(in.world_pos, n, geom_n, base.rgb,") {
		t.Error("the lit variant does not fade on geom_n")
	}
	if out, _ := withSceneDecalsWGSL(toonShaderWGSL(false, false, false)); !strings.Contains(out, "scene_decals(in.world_pos, n, n, base.rgb,") {
		t.Error("the toon variant does not fade on n")
	}
	if out, _ := withSceneDecalsWGSL(transmissiveShaderWGSLFor(false, false)); !strings.Contains(out, "scene_decals(in.world_pos, n, n, base.rgb,") {
		t.Error("the transmissive variant does not fade on n")
	}
	if out, _ := withSceneDecalsLightmapWGSL(render3d.PBRLightmapWGSL()); !strings.Contains(out, "scene_decals(in.world_pos, n, geom_n, base_color.rgb,") {
		t.Error("the lightmap variant does not fade on geom_n")
	}
	if _, err := withSceneDecalsWGSL(unlitFragmentBodyWGSL); err == nil {
		t.Error("withSceneDecalsWGSL accepted a shader with no lit fragment stage")
	}
}

// TestPackDecalAtlas packs two textures and a missing one: each lands in its own rectangle with a one-texel border repeating its edge, and textures that do not fit are halved until they do.
func TestPackDecalAtlas(t *testing.T) {
	solid := func(w, h int, c color.NRGBA) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := range h {
			for x := range w {
				img.SetNRGBA(x, y, c)
			}
		}
		return img
	}
	red, blue := color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 128}
	atlas, rects := packDecalAtlas([]image.Image{solid(4, 2, red), nil, solid(3, 3, blue)}, 64)
	if len(rects) != 3 || !rects[1].Empty() {
		t.Fatalf("rects = %v, want an empty one for the missing texture", rects)
	}
	if rects[0].Dx() != 4 || rects[0].Dy() != 2 || rects[2].Dx() != 3 || rects[2].Dy() != 3 {
		t.Fatalf("rects = %v, want 4x2 and 3x3", rects)
	}
	if rects[0].Inset(-1).Overlaps(rects[2].Inset(-1)) {
		t.Fatalf("bordered rects %v and %v overlap", rects[0], rects[2])
	}
	for i, want := range map[int]color.NRGBA{0: red, 2: blue} {
		r := rects[i].Inset(-1)
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				if got := atlas.NRGBAAt(x, y); got != want {
					t.Fatalf("texture %d: atlas texel (%d, %d) = %v, want %v through its border", i, x, y, got, want)
				}
			}
		}
	}
	again, againRects := packDecalAtlas([]image.Image{solid(4, 2, red), nil, solid(3, 3, blue)}, 64)
	if string(again.Pix) != string(atlas.Pix) || fmt.Sprint(againRects) != fmt.Sprint(rects) {
		t.Fatal("packing the same textures twice gives a different atlas")
	}
	small, smallRects := packDecalAtlas([]image.Image{solid(16, 16, red)}, 8)
	if b := small.Rect; b.Dx() > 8 || b.Dy() > 8 || smallRects[0].Dx() != 4 {
		t.Fatalf("a 16x16 texture in an 8-texel atlas packs into %v at %v, want it halved twice to 4x4", b, smallRects[0])
	}
}
