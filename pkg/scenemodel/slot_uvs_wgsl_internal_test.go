package scenemodel

import (
	"maps"
	"regexp"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/gpu"
)

// TestSlotUVShaderVariantsCompile checks that every shader a part's maps are drawn with has a slot-UV variant, with one UV set and with two, that NSGo's WGSL compiler accepts within its source limit, alone and clipped or flat-shaded, and that its fragment stage samples nothing at the one UV but the base color map.
func TestSlotUVShaderVariantsCompile(t *testing.T) {
	srcs := sceneShaderVariants(t)
	specular := map[string]string{}
	for name, src := range srcs {
		if !strings.HasPrefix(name, "lobe-mapped feature") {
			continue
		}
		spec, err := specularLayerFeaturesWGSL(src)
		if err != nil {
			t.Fatalf("specular layer %s: %v", name, err)
		}
		specular["specular-layer "+name] = spec
		if specular["lit decal specular-layer "+name], err = withSceneDecalsWGSL(spec); err != nil {
			t.Fatalf("lit decal specular layer %s: %v", name, err)
		}
	}
	maps.Copy(srcs, specular)
	oneUV := regexp.MustCompile(`\b(in\.uv|p_uv)\b`)
	unchanged := func(name string) bool {
		for _, s := range []string{"normal ", "id ", "depth "} {
			if strings.HasPrefix(name, s) {
				return true
			}
		}
		for _, s := range []string{"unlit", "outline", "prepass", "sky"} {
			if strings.Contains(name, s) {
				return true
			}
		}
		return false
	}
	compiled := 0
	for name, src := range srcs {
		if strings.HasPrefix(name, "clip ") || strings.Contains(name, "lightmap") || strings.Contains(name, "terrain") || strings.Contains(name, "foliage") {
			continue
		}
		for _, two := range []bool{false, true} {
			out, location, err := slotUVWGSL(src, two)
			if err != nil {
				t.Errorf("%s two=%v: %v", name, two, err)
				continue
			}
			if out == src {
				if !unchanged(name) {
					t.Errorf("%s has no slot-UV variant", name)
				}
				continue
			}
			compiled++
			if two && location < 3 {
				t.Errorf("%s: the second UV set is at location %d, over the mesh's attributes", name, location)
			}
			body := out[strings.Index(out, "@fragment\nfn fs_main("):]
			for line := range strings.Lines(body) {
				if oneUV.MatchString(line) {
					t.Errorf("%s two=%v still samples at the vertex UV: %s", name, two, strings.TrimSpace(line))
				}
			}
			variants := map[string]string{"": out}
			if clipped, err := withSceneClipPlanesWGSL(out); err != nil {
				t.Errorf("%s two=%v: clip: %v", name, two, err)
			} else {
				variants[" clipped"] = clipped
			}
			if flat, ok := flatShadedWGSL(out); ok {
				variants[" flat"] = flat
			}
			for v, src := range variants {
				if len(src) > litDecalShaderSizeLimit {
					t.Errorf("%s two=%v%s: %d bytes, over NSGo's %d", name, two, v, len(src), litDecalShaderSizeLimit)
				}
				if _, err := gpu.CompileWGSL(src); err != nil {
					t.Errorf("%s two=%v%s: CompileWGSL: %v", name, two, v, err)
				}
			}
		}
	}
	if compiled == 0 {
		t.Fatal("no shader has a slot-UV variant")
	}
}
