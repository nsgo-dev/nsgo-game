package scenemodel

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

var (
	wgslFnDecl = regexp.MustCompile(`\bfn\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
	wgslCall   = regexp.MustCompile(`\b([A-Za-z_][A-Za-z0-9_]*)\s*\(`)
)

// wgslLaterCalls returns "caller -> callee" for every call in src to a function declared after the function that makes it. WGSL allows it, but the MSL NSGo generates for Metal does not forward-declare functions (nsgo-dev/nsgo#4252), so such a shader fails to compile on the hardware device (#3940).
func wgslLaterCalls(src string) []string {
	src = stripWGSLComments(src)
	decls := wgslFnDecl.FindAllStringSubmatchIndex(src, -1)
	declared := make(map[string]int, len(decls))
	for i, d := range decls {
		declared[src[d[2]:d[3]]] = i
	}
	var out []string
	for i, d := range decls {
		end := len(src)
		if i+1 < len(decls) {
			end = decls[i+1][0]
		}
		seen := map[string]bool{}
		for _, m := range wgslCall.FindAllStringSubmatch(src[d[1]:end], -1) {
			if j, ok := declared[m[1]]; ok && j > i && !seen[m[1]] {
				seen[m[1]] = true
				out = append(out, src[d[2]:d[3]]+" -> "+m[1])
			}
		}
	}
	return out
}

// sceneShaderVariants returns the assembled source of every shader variant Renderer compiles for its part, feature, toon, terrain, foliage, transmissive, lightmap, outline, depth prepass and sky pipelines, with and without lit decals.
func sceneShaderVariants(t *testing.T) map[string]string {
	t.Helper()
	srcs := map[string]string{
		"sky":                        sceneSkyboxWGSL,
		"sky linear":                 sceneSkyboxLinearWGSL,
		"outline":                    outlineLitWGSL,
		"outline linear":             outlineLinearWGSL,
		"outline unlit":              outlineUnlitWGSL,
		"depth prepass":              depthPrepassWGSL,
		"depth mask prepass":         depthMaskPrepassWGSL,
		"depth colored mask prepass": depthColoredMaskPrepassWGSL,
		"terrain depth prepass":      terrainDepthPrepassWGSL,
		"foliage depth prepass":      foliageDepthPrepassWGSL,
		"foliage depth mask prepass": foliageDepthMaskPrepassWGSL,
		"foliage shadow solid":       foliageShadowSolidWGSL,
		"foliage shadow mask":        foliageShadowMaskWGSL,
		"lightmap":                   render3d.PBRLightmapWGSL(),
		"lightmap linear":            render3d.PBRLightmapLinearWGSL(),
		"lightmap colored":           render3d.PBRLightmapColoredWGSL(),
		"lightmap colored linear":    render3d.PBRLightmapColoredLinearWGSL(),
		"ssr normal roughness":       ssrNormalRoughnessWGSL,
	}
	// add records src as name, its clipped variant when src carries PBRDrawUniform/TransPBRDrawUniform, and when decals edits it for lit decals, its lit decal (and clipped lit decal) variants.
	addClip := func(name, src string) {
		if !strings.Contains(src, "struct PBRDrawUniform {") && !strings.Contains(src, "struct TransPBRDrawUniform {") {
			return
		}
		if !strings.Contains(src, "let vis_dissolve = pbr_draw.visibility.y & 65535u;") && !strings.Contains(src, "fn vs_depth(in: DepthVertexIn) -> @builtin(position) vec4<f32> {") {
			return
		}
		clipped, err := withSceneClipPlanesWGSL(src)
		if err != nil {
			t.Fatalf("clip %s: %v", name, err)
		}
		srcs["clip "+name] = clipped
	}
	for _, name := range []string{"outline", "outline linear", "outline unlit", "depth prepass", "depth mask prepass", "depth colored mask prepass", "ssr normal roughness"} {
		addClip(name, srcs[name])
	}
	add := func(name, src string, decals func(string) (string, error)) {
		srcs[name] = src
		addClip(name, src)
		if decals == nil {
			return
		}
		out, err := decals(src)
		if err != nil {
			t.Fatalf("lit decal %s: %v", name, err)
		}
		srcs["lit decal "+name] = out
		addClip("lit decal "+name, out)
	}
	for name, src := range srcs {
		if strings.HasPrefix(name, "lightmap") {
			add(name, src, withSceneDecalsLightmapWGSL)
		}
	}
	for _, fallback := range []bool{false, true} {
		for _, linear := range []bool{false, true} {
			tag := fmt.Sprintf(" fallback=%v linear=%v", fallback, linear)
			for s := range Shading(shadingCount) {
				var decals, terrainDecals func(string) (string, error)
				if s == ShadingLit {
					decals, terrainDecals = withSceneDecalsWGSL, withSceneDecalsTerrainWGSL
				}
				for _, colored := range []bool{false, true} {
					ctag := fmt.Sprintf("%s colored=%v", tag, colored)
					lit, _, unlit, _ := sceneShaders(s, fallback, linear, colored)
					add(s.String()+ctag, lit, decals)
					add(s.String()+" unlit material"+ctag, unlit, nil)
				}
				terrain, _ := terrainShaderWGSLFor(s, fallback, linear)
				add(s.String()+" terrain"+tag, terrain, terrainDecals)
				foliage, _, foliageUnlit, _ := foliageShadersFor(s, fallback, linear)
				add(s.String()+" foliage"+tag, foliage, nil)
				add(s.String()+" foliage unlit material"+tag, foliageUnlit, nil)
			}
			for _, colored := range []bool{false, true} {
				ctag := fmt.Sprintf("%s colored=%v", tag, colored)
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
				add("normal-mapped"+ctag, normal, withSceneDecalsWGSL)
				add("feature"+ctag, feat, withSceneDecalsWGSL)
				add("normal-mapped feature"+ctag, featNormal, withSceneDecalsWGSL)
				for _, normalMapped := range []bool{false, true} {
					lobe, err := lobeMappedFeaturesWGSL(feat, normalMapped)
					if err != nil {
						t.Fatal(err)
					}
					name := "lobe-mapped feature" + ctag
					if normalMapped {
						if lobe, err = normalMappedFeaturesWGSL(lobe, colored); err != nil {
							t.Fatal(err)
						}
						name = "lobe-mapped normal-mapped feature" + ctag
					}
					add(name, lobe, withSceneDecalsWGSL)
				}
				for _, normalMapped := range []bool{false, true} {
					cc, err := clearcoatMappedWGSL(lit, normalMapped)
					if err != nil {
						t.Fatal(err)
					}
					name := "clearcoat-mapped" + ctag
					if normalMapped {
						if cc, err = applyNormalMapWGSLEdits(cc, colored); err != nil {
							t.Fatal(err)
						}
						name = "clearcoat-mapped normal-mapped" + ctag
					}
					add(name, cc, withSceneDecalsWGSL)
				}
				add("toon"+ctag, toonShaderWGSL(fallback, linear, colored), withSceneDecalsWGSL)
			}
			add("transmissive"+tag, transmissiveShaderWGSLFor(fallback, linear), withSceneDecalsWGSL)
		}
	}
	return srcs
}

// TestShaderFunctionsAreDeclaredBeforeUse checks that no function in any shader variant Renderer compiles calls a function declared after it (#3940).
func TestShaderFunctionsAreDeclaredBeforeUse(t *testing.T) {
	srcs := sceneShaderVariants(t)
	for _, name := range []string{
		"lit fallback=false linear=false colored=false",
		"toon fallback=true linear=true colored=true",
		"lit decal toon fallback=false linear=false colored=false",
		"transmissive fallback=false linear=false",
		"lit decal lightmap",
		"clip outline",
		"clip depth prepass",
		"clip depth mask prepass",
		"clip depth colored mask prepass",
		"clip ssr normal roughness",
		"clip transmissive fallback=false linear=false",
	} {
		if _, ok := srcs[name]; !ok {
			t.Fatalf("no %q shader variant", name)
		}
	}
	for name, src := range srcs {
		if !wgslFnDecl.MatchString(src) {
			t.Errorf("%s: no function found", name)
		}
		if calls := wgslLaterCalls(src); len(calls) > 0 {
			t.Errorf("%s calls functions declared later: %s", name, strings.Join(calls, ", "))
		}
	}
}

func TestWGSLLaterCalls(t *testing.T) {
	src := "fn a() -> f32 { return b(); } // c()\nfn b() -> f32 { return 1.0; }\nfn c() -> f32 { return a() + b(); }"
	if got := wgslLaterCalls(src); len(got) != 1 || got[0] != "a -> b" {
		t.Fatalf("wgslLaterCalls = %v, want [a -> b]", got)
	}
}
