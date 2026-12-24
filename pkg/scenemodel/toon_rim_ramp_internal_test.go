package scenemodel

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/gpu"
)

// TestToonRimDefaultsKeepTheFixedEdge checks that a toon rim without a color, edge or softness draws as the rim did before it had them: white, smoothstep(0.61, 0.69, 1 - N·V) times its strength (#4233).
func TestToonRimDefaultsKeepTheFixedEdge(t *testing.T) {
	ts := ToonShading{Rim: 0.5}
	strength := float32(math.Round(0.5*4095)) / 4095
	for _, ndv := range []float32{1, 0.6, 0.4, 0.35, 0.3, 0.2, 0, -0.5} {
		x := 1 - min(max(ndv, 0), 1)
		want := smoothstep32(0.61, 0.69, x) * strength
		got := toonRim(ts, ndv)
		if !(math.Abs(float64(got.X-want)) <= 1e-5) || got.X != got.Y || got.Y != got.Z {
			t.Fatalf("toonRim(rim 0.5, N·V %v) = %v, want white %v", ndv, got, want)
		}
	}
	if got := toonRim(ToonShading{}, 0); got != (math3d.Vec3{}) {
		t.Fatalf("toonRim(no rim) = %v, want none", got)
	}
	threshold, smooth := float32(0.3), float32(0)
	red := ToonShading{Rim: 1, CelRimColor: math3d.Vec3{X: 1}, RimThreshold: &threshold, RimSmoothness: &smooth}
	if got := toonRim(red, 0.69); got != (math3d.Vec3{X: 1}) {
		t.Fatalf("toonRim(red, edge 0.3, hard, 1 - N·V 0.31) = %v, want red", got)
	}
	if got := toonRim(red, 0.71); got != (math3d.Vec3{}) {
		t.Fatalf("toonRim(red, edge 0.3, hard, 1 - N·V 0.29) = %v, want none", got)
	}
	nan := float32(math.NaN())
	if th, sm := toonRimShape(ToonShading{RimThreshold: &nan, RimSmoothness: &nan}); th != resource.DefaultToonRimThreshold || sm != resource.DefaultToonRimSmoothness {
		t.Fatalf("toonRimShape(NaN) = %v, %v, want the defaults", th, sm)
	}
	big := float32(9)
	if th, sm := toonRimShape(ToonShading{RimThreshold: &big, RimSmoothness: &big}); th != 1 || sm != 0.5 {
		t.Fatalf("toonRimShape(9, 9) = %v, %v, want 1, 0.5", th, sm)
	}
}

// TestToonDrawExtEncoding pins what encodePartDrawUniform writes after the PBR draw uniform and draw_ext for a toon-sized buffer, and that a buffer of sceneDrawUniformSize keeps its size (#4233).
func TestToonDrawExtEncoding(t *testing.T) {
	ramp := &Texture{Name: "ramp"}
	threshold, smooth := float32(0.4), float32(0.1)
	m := &Material{Shading: MaterialToon, Toon: ToonShading{Rim: 1, CelRimColor: math3d.Vec3{X: 1, Y: 0.25}, RimThreshold: &threshold, RimSmoothness: &smooth, Ramp: ramp}}
	var u render3d.PBRDrawUniform
	if out := encodePartDrawUniform(&u, m, nil, make([]byte, sceneDrawUniformSize)); len(out) != sceneDrawUniformSize {
		t.Fatalf("scene-sized encode returned %d bytes, want %d", len(out), sceneDrawUniformSize)
	}
	out := encodePartDrawUniform(&u, m, nil, make([]byte, sceneToonDrawUniformSize))
	if len(out) != sceneToonDrawUniformSize {
		t.Fatalf("toon-sized encode returned %d bytes, want %d", len(out), sceneToonDrawUniformSize)
	}
	want := []float32{1, 0.25, 0, 0.4, 0.1, 1, 0, 0}
	for i, w := range want {
		if got := math.Float32frombits(binary.LittleEndian.Uint32(out[sceneDrawUniformSize+4*i:])); got != w {
			t.Fatalf("toon extension[%d] = %v, want %v", i, got, w)
		}
	}
	// A PBR material keeps its ramp out of the shader and its maps.
	pbr := &Material{Toon: m.Toon}
	if _, ext := toonDrawExt(pbr); ext[1] != 0 {
		t.Fatalf("PBR material ramp flag = %v, want 0", ext[1])
	}
	if maps := materialMaps(pbr); maps[materialMapMetallicRoughness] != nil {
		t.Fatalf("PBR material metallic-roughness slot = %v, want none", maps[materialMapMetallicRoughness])
	}
	mr := &Texture{Name: "mr"}
	m.MetallicRoughnessTexture, pbr.MetallicRoughnessTexture = mr, mr
	if maps, srgb := materialMaps(m), materialMapsSRGB(m); maps[materialMapMetallicRoughness] != ramp || !srgb[materialMapMetallicRoughness] {
		t.Fatalf("toon material metallic-roughness slot = %v (sRGB %v), want its ramp in sRGB", maps[materialMapMetallicRoughness], srgb[materialMapMetallicRoughness])
	}
	if maps, srgb := materialMaps(pbr), materialMapsSRGB(pbr); maps[materialMapMetallicRoughness] != mr || srgb[materialMapMetallicRoughness] {
		t.Fatalf("PBR material metallic-roughness slot = %v (sRGB %v), want its linear map", maps[materialMapMetallicRoughness], srgb[materialMapMetallicRoughness])
	}
	// Every non-transmissive part's buffer carries the extension, so a material that turns toon after registration still binds what the toon shader reads.
	if got := drawUniformSize(false, false); got != sceneToonDrawUniformSize {
		t.Fatalf("drawUniformSize(non-transmissive) = %d, want %d", got, sceneToonDrawUniformSize)
	}
	if got := drawUniformSize(true, false); got < sceneToonDrawUniformSize {
		t.Fatalf("drawUniformSize(transmissive) = %d, want at least %d", got, sceneToonDrawUniformSize)
	}
}

// TestToonShaderDeclaresDrawExtension checks that every toon and extended MToon shader variant reads toon_rim and toon_ext from a PBRDrawUniform declared once, with them after draw_ext at sceneDrawUniformSize, and compiles.
func TestToonShaderDeclaresDrawExtension(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		for _, colored := range []bool{false, true} {
			for name, src := range map[string]string{"toonShaderWGSL": toonShaderWGSL(fallback, false, colored), "mtoonShaderWGSL": mtoonShaderWGSL(fallback, false, colored)} {
				if strings.Count(src, toonDrawUniformTailWGSL) != 1 || strings.Contains(src, pbrDrawUniformTailWGSL) {
					t.Fatalf("%s(%v, false, %v) does not declare the toon draw extension once", name, fallback, colored)
				}
				if !strings.Contains(src, "toon.ramp_on = pbr_draw.toon_ext.y > 0.5;") || !strings.Contains(src, "sm_toon_rim(n, view_dir, rim_strength)") {
					t.Fatalf("%s(%v, false, %v) does not read the ramp flag and the cel rim from the extension", name, fallback, colored)
				}
				if _, err := gpu.CompileWGSL(src); err != nil {
					t.Fatalf("%s(%v, false, %v): %v", name, fallback, colored, err)
				}
			}
		}
	}
	// Two mat4s, six vec4s and draw_ext precede the extension: 2*64 + 7*16 bytes.
	if sceneDrawUniformSize != 2*64+7*16 {
		t.Fatalf("sceneDrawUniformSize = %d, want the toon extension right after draw_ext", sceneDrawUniformSize)
	}
}

// TestClippedToonShaderKeepsClipPlanesAfterExtParams checks that the clipped variant of every toon and extended MToon shader declares clip_global and clip_local right after ext_params and draw_ext, where syncPartClipDraw writes them for every part, and toon_rim and toon_ext after them at sceneClipDrawUniformSize, and compiles.
func TestClippedToonShaderKeepsClipPlanesAfterExtParams(t *testing.T) {
	const want = "\text_params: vec4<f32>,\n\tdraw_ext: vec4<f32>,\n\tclip_global: ClipPlanesUniform,\n\tclip_local: ClipPlanesUniform,\n\ttoon_rim: vec4<f32>,\n\ttoon_ext: vec4<f32>,\n}"
	for _, fallback := range []bool{false, true} {
		for _, colored := range []bool{false, true} {
			for name, src := range map[string]string{"toonShaderWGSL": toonShaderWGSL(fallback, false, colored), "mtoonShaderWGSL": mtoonShaderWGSL(fallback, false, colored)} {
				clipped, err := withSceneClipPlanesWGSL(src)
				if err != nil {
					t.Fatalf("%s(%v, false, %v): %v", name, fallback, colored, err)
				}
				if strings.Count(clipped, want) != 1 || strings.Count(clipped, "toon_rim: vec4<f32>,") != 1 {
					t.Fatalf("clipped %s(%v, false, %v) does not declare the clip planes before the toon extension", name, fallback, colored)
				}
				if _, err := gpu.CompileWGSL(clipped); err != nil {
					t.Fatalf("clipped %s(%v, false, %v): %v", name, fallback, colored, err)
				}
			}
		}
	}
}

// TestToonRampCoord checks that the ramp is read at clamped N·L, moved to its left end by a cast shadow.
func TestToonRampCoord(t *testing.T) {
	ts := ToonShading{}
	for _, tc := range []struct{ ndl, vis, want float32 }{{0.5, 1, 0.5}, {-0.3, 1, 0}, {1.4, 1, 1}, {0.8, 0, 0}} {
		if got := toonRampCoord(ts, tc.ndl, tc.vis); !(math.Abs(float64(got-tc.want)) <= 1e-6) {
			t.Fatalf("toonRampCoord(N·L %v, visibility %v) = %v, want %v", tc.ndl, tc.vis, got, tc.want)
		}
	}
	ts.RampFullRange = true
	for _, tc := range []struct{ ndl, vis, want float32 }{{1, 1, 1}, {0, 1, 0.5}, {-0.5, 1, 0.25}, {-1, 1, 0}, {0.8, 0, 0}} {
		if got := toonRampCoord(ts, tc.ndl, tc.vis); !(math.Abs(float64(got-tc.want)) <= 1e-6) {
			t.Fatalf("full-range toonRampCoord(N·L %v, visibility %v) = %v, want %v", tc.ndl, tc.vis, got, tc.want)
		}
	}
	m := &Material{Shading: MaterialToon, Toon: ToonShading{Ramp: &Texture{Name: "ramp"}, RampFullRange: true}}
	if _, ext := toonDrawExt(m); ext[1] != 2 {
		t.Fatalf("full-range ramp flag = %v, want 2", ext[1])
	}
}

// TestMapSamplerRepeatOverride checks that a map's repeat replaces the material's address modes and an unset one keeps them.
func TestMapSamplerRepeatOverride(t *testing.T) {
	base := render3d.SamplerLinearRepeat()
	if got := mapSampler(base, &resource.TextureMap{Texture: "a.png"}); got != base {
		t.Fatalf("mapSampler(unset repeat) = %+v, want the material's %+v", got, base)
	}
	off := false
	if got := mapSampler(base, &resource.TextureMap{Texture: "a.png", Repeat: &off}); got.AddressU != gpu.AddressClampToEdge || got.AddressV != gpu.AddressClampToEdge || got.MinFilter != base.MinFilter {
		t.Fatalf("mapSampler(repeat: false) = %+v, want clamped, filters kept", got)
	}
	clamped := base
	clamped.AddressU, clamped.AddressV = gpu.AddressClampToEdge, gpu.AddressClampToEdge
	on := true
	if got := mapSampler(clamped, &resource.TextureMap{Texture: "a.png", Repeat: &on}); got.AddressU != gpu.AddressRepeat || got.AddressV != gpu.AddressRepeat {
		t.Fatalf("mapSampler(repeat: true) on a clamped material = %+v, want repeating", got)
	}
}
