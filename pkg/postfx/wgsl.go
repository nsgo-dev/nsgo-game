package postfx

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// wgslUniform describes one member of the fused WGSL struct Uniforms.
type wgslUniform struct {
	name string
	typ  string
}

type wgslEffectBuilder func(i int, inFn string, params []string) (uniforms []wgslUniform, body string)

// wgslBuiltinBuilders maps built-in non-textured templates to their WGSL pass builders.
// Chains containing custom Kage effects or textured effects (PaletteSwap, PaletteRamp)
// run their fused Kage program (c.program) directly through core.ShaderEffect and
// core.ScreenEffect, binding auxiliary textures on Images (image1..image3).
var wgslBuiltinBuilders = map[*effectTemplate]wgslEffectBuilder{
	&vignetteTemplate:                buildVignetteWGSL,
	&flashTemplate:                   buildFlashWGSL,
	&shakeTemplate:                   buildShakeWGSL,
	&bloomTemplate:                   buildBloomWGSL,
	&crtTemplate:                     buildCRTWGSL,
	&lensDistortionTemplate:          buildLensDistortionWGSL,
	&chromaticAberrationTemplate:     buildChromaticAberrationWGSL,
	&filmGrainTemplate:               buildFilmGrainWGSL,
	&colorVisionPassThroughTemplate:  buildColorVisionPassThroughWGSL,
	&colorVisionHighContrastTemplate: buildColorVisionHighContrastWGSL,
	&colorVisionMatrixTemplate:       buildColorVisionMatrixWGSL,
}

// overProgram returns the compiled shader program for core.ShaderEffect and
// core.ScreenEffect: nil for a nil or empty chain (zero-cost passthrough), the fused
// WGSL program for built-in non-textured chains, or the chain's fused Kage program for
// custom Kage and textured chains.
func (c *Chain) overProgram() *core.ShaderProgram {
	if c == nil || len(c.effects) == 0 {
		return nil
	}
	c.wgslOnce.Do(func() {
		src, ok := c.buildWGSL()
		if !ok {
			return
		}
		p, err := core.CompileWGSL(src)
		if err != nil {
			return
		}
		c.wgslSrc = src
		c.wgslProg = p
	})
	if c.wgslProg != nil {
		return c.wgslProg
	}
	return c.program
}

// buildWGSL fuses built-in non-textured effects into one WGSL program matching the Kage
// chain's semantics and uniform names (P{i}_{Name}).
func (c *Chain) buildWGSL() (string, bool) {
	if len(c.effects) == 0 {
		return "", false
	}
	var allUniforms []wgslUniform
	bodies := make([]string, len(c.effects))
	for i, e := range c.effects {
		tmpl, params := lookupBuiltinTemplate(e.Source)
		if tmpl == nil {
			return "", false
		}
		builder := wgslBuiltinBuilders[tmpl]
		if builder == nil {
			return "", false
		}
		inFn := "postfxInput"
		if i > 0 {
			inFn = declPrefix(i-1) + entryName
		}
		u, body := builder(i, inFn, params)
		allUniforms = append(allUniforms, u...)
		bodies[i] = body
	}

	var b strings.Builder
	if len(allUniforms) > 0 {
		b.WriteString("struct Uniforms {\n")
		for idx, u := range allUniforms {
			if idx > 0 {
				b.WriteString(",\n")
			}
			fmt.Fprintf(&b, "\t%s: %s", u.name, u.typ)
		}
		b.WriteString("\n}\n\n")
	}

	b.WriteString(`fn postfxInputSize() -> vec2f {
	return max(nsh.size * max(nsh.scale, 1.0), vec2f(1.0));
}

fn postfxInput(pos: vec2f) -> vec4f {
	let size = postfxInputSize();
	if (!(pos.x >= 0.0 && pos.y >= 0.0 && pos.x < size.x && pos.y < size.y)) {
		return vec4f(0.0);
	}
	let c = sample_content(pos / size);
	return vec4f(c.rgb * c.a, c.a);
}
`)

	for i, body := range bodies {
		fmt.Fprintf(&b, "\n// Effect %d.\n%s\n", i, body)
	}

	lastFn := declPrefix(len(c.effects)-1) + entryName
	fmt.Fprintf(&b, `
fn shade(uv: vec2f) -> vec4f {
	let size = postfxInputSize();
	let c = %s(uv * size);
	let a = clamp(c.a, 0.0, 1.0);
	if (a <= 0.0) {
		return vec4f(0.0);
	}
	return vec4f(clamp(c.rgb / a, vec3f(0.0), vec3f(1.0)), a);
}
`, lastFn)
	return b.String(), true
}

func buildVignetteWGSL(i int, inFn string, _ []string) ([]wgslUniform, string) {
	up, dp := uniformPrefix(i), declPrefix(i)
	uniforms := []wgslUniform{
		{name: up + "Strength", typ: "f32"},
		{name: up + "Radius", typ: "f32"},
		{name: up + "Softness", typ: "f32"},
		{name: up + "Color", typ: "vec3f"},
	}
	body := fmt.Sprintf(`fn %[1]sEffect(pos: vec2f) -> vec4f {
	let size = postfxInputSize();
	let d = length(pos - size * 0.5) / max(length(size) * 0.5, 0.0001);
	let t = clamp((d - uniforms.%[2]sRadius) / max(uniforms.%[2]sSoftness, 0.0001), 0.0, 1.0);
	let k = t * t * (3.0 - 2.0 * t) * clamp(uniforms.%[2]sStrength, 0.0, 1.0);
	let c = %[3]s(pos);
	return c + (vec4f(clamp(uniforms.%[2]sColor, vec3f(0.0), vec3f(1.0)) * c.a, c.a) - c) * k;
}`, dp, up, inFn)
	return uniforms, body
}

func buildFlashWGSL(i int, inFn string, _ []string) ([]wgslUniform, string) {
	up, dp := uniformPrefix(i), declPrefix(i)
	uniforms := []wgslUniform{
		{name: up + "Amount", typ: "f32"},
		{name: up + "Color", typ: "vec3f"},
	}
	body := fmt.Sprintf(`fn %[1]sEffect(pos: vec2f) -> vec4f {
	let size = postfxInputSize();
	let c = %[3]s(pos);
	if (!(pos.x >= 0.0 && pos.y >= 0.0 && pos.x < size.x && pos.y < size.y)) {
		return c;
	}
	return c + (vec4f(clamp(uniforms.%[2]sColor, vec3f(0.0), vec3f(1.0)), 1.0) - c) * clamp(uniforms.%[2]sAmount, 0.0, 1.0);
}`, dp, up, inFn)
	return uniforms, body
}

func buildShakeWGSL(i int, inFn string, _ []string) ([]wgslUniform, string) {
	up, dp := uniformPrefix(i), declPrefix(i)
	uniforms := []wgslUniform{
		{name: up + "Amplitude", typ: "f32"},
		{name: up + "Time", typ: "f32"},
		{name: up + "Frequency", typ: "f32"},
		{name: up + "Phase", typ: "vec4f"},
	}
	body := fmt.Sprintf(`fn %[1]sEffect(pos: vec2f) -> vec4f {
	let size = postfxInputSize();
	if (!(pos.x >= 0.0 && pos.y >= 0.0 && pos.x < size.x && pos.y < size.y)) {
		return vec4f(0.0);
	}
	let w = 6.2831853 * uniforms.%[2]sFrequency * uniforms.%[2]sTime;
	let o = vec2f(0.6 * sin(w + uniforms.%[2]sPhase.x) + 0.4 * sin(2.17 * w + uniforms.%[2]sPhase.y), 0.6 * sin(1.13 * w + uniforms.%[2]sPhase.z) + 0.4 * sin(2.71 * w + uniforms.%[2]sPhase.w));
	var d = o * uniforms.%[2]sAmplitude;
	if (!(abs(d.x) < 1e30 && abs(d.y) < 1e30)) {
		d = vec2f(0.0);
	}
	let p = pos - d;
	return %[3]s(max(min(p, size - vec2f(0.5)), vec2f(0.5)));
}`, dp, up, inFn)
	return uniforms, body
}

func buildBloomWGSL(i int, inFn string, _ []string) ([]wgslUniform, string) {
	up, dp := uniformPrefix(i), declPrefix(i)
	uniforms := []wgslUniform{
		{name: up + "Threshold", typ: "f32"},
		{name: up + "Intensity", typ: "f32"},
		{name: up + "Radius", typ: "f32"},
	}
	body := fmt.Sprintf(`fn %[1]sbright(c: vec4f, t: f32) -> vec4f {
	let l = dot(c.rgb, vec3f(0.2126, 0.7152, 0.0722));
	return c * clamp((l - t) / max(1.0 - t, 0.0001), 0.0, 1.0);
}

fn %[1]sEffect(pos: vec2f) -> vec4f {
	let c = %[3]s(pos);
	if (!(uniforms.%[2]sIntensity > 0.0)) {
		return c;
	}
	var t = uniforms.%[2]sThreshold;
	if (!(t > 0.0)) {
		t = 0.0;
	}
	if (t > 1.0) {
		t = 1.0;
	}
	var glow = %[1]sbright(c, t) * 4.0;
	for (var idx: i32 = 0; idx < 8; idx = idx + 1) {
		let a = f32(idx) * 0.7853981633974483;
		glow = glow + %[1]sbright(%[3]s(pos + vec2f(cos(a), sin(a)) * (uniforms.%[2]sRadius * 0.5)), t) * 2.0;
		let b = a + 0.39269908169872414;
		glow = glow + %[1]sbright(%[3]s(pos + vec2f(cos(b), sin(b)) * uniforms.%[2]sRadius), t);
	}
	glow = glow * (min(uniforms.%[2]sIntensity, 1000.0) / 28.0);
	let alpha = clamp(c.a + glow.a, 0.0, 1.0);
	return vec4f(min(c.rgb + glow.rgb, vec3f(alpha)), alpha);
}`, dp, up, inFn)
	return uniforms, body
}

func buildCRTWGSL(i int, inFn string, _ []string) ([]wgslUniform, string) {
	up, dp := uniformPrefix(i), declPrefix(i)
	uniforms := []wgslUniform{
		{name: up + "Curvature", typ: "f32"},
		{name: up + "Scanlines", typ: "f32"},
		{name: up + "Lines", typ: "f32"},
	}
	body := fmt.Sprintf(`fn %[1]sEffect(pos: vec2f) -> vec4f {
	let size = postfxInputSize();
	if (!(pos.x >= 0.0 && pos.y >= 0.0 && pos.x < size.x && pos.y < size.y)) {
		return vec4f(0.0);
	}
	var k = uniforms.%[2]sCurvature;
	if (!(k > 0.0)) {
		k = 0.0;
	}
	if (k > 4.0) {
		k = 4.0;
	}
	var s = uniforms.%[2]sScanlines;
	if (!(s > 0.0)) {
		s = 0.0;
	}
	if (s > 1.0) {
		s = 1.0;
	}
	if (!(size.x > 0.0 && size.y > 0.0)) {
		k = 0.0;
		s = 0.0;
	}
	var samplePos = pos;
	var uv = vec2f(0.0);
	if (k > 0.0 || s > 0.0) {
		uv = pos / size;
	}
	if (k > 0.0) {
		var p = uv * 2.0 - vec2f(1.0);
		p = vec2f(p.x * (1.0 + k * p.y * p.y), p.y * (1.0 + k * p.x * p.x));
		uv = p * 0.5 + vec2f(0.5);
		samplePos = uv * size;
		if (!(samplePos.x >= 0.0 && samplePos.x < size.x && samplePos.y >= 0.0 && samplePos.y < size.y)) {
			return vec4f(0.0, 0.0, 0.0, 1.0);
		}
	}
	var c = %[3]s(samplePos);
	if (s > 0.0) {
		var lines = uniforms.%[2]sLines;
		if (!(lines > 0.0)) {
			lines = size.y;
		}
		if (lines > 16384.0) {
			lines = 16384.0;
		}
		let factor = 1.0 - s * (0.5 - 0.5 * sin(6.283185307179586 * uv.y * lines));
		c = vec4f(c.rgb * factor, c.a);
	}
	return c;
}`, dp, up, inFn)
	return uniforms, body
}

func buildLensDistortionWGSL(i int, inFn string, _ []string) ([]wgslUniform, string) {
	up, dp := uniformPrefix(i), declPrefix(i)
	uniforms := []wgslUniform{
		{name: up + "K1", typ: "f32"},
		{name: up + "K2", typ: "f32"},
		{name: up + "Scale", typ: "f32"},
	}
	body := fmt.Sprintf(`fn %[1]sEffect(pos: vec2f) -> vec4f {
	let size = postfxInputSize();
	if (!(pos.x >= 0.0 && pos.y >= 0.0 && pos.x < size.x && pos.y < size.y)) {
		return vec4f(0.0);
	}
	var k1 = 0.0;
	if (uniforms.%[2]sK1 >= -16.0) {
		k1 = min(uniforms.%[2]sK1, 16.0);
	} else if (uniforms.%[2]sK1 < -16.0) {
		k1 = -16.0;
	}
	var k2 = 0.0;
	if (uniforms.%[2]sK2 >= -16.0) {
		k2 = min(uniforms.%[2]sK2, 16.0);
	} else if (uniforms.%[2]sK2 < -16.0) {
		k2 = -16.0;
	}
	var scale = uniforms.%[2]sScale;
	if (!(scale > 0.0)) {
		scale = 1.0;
	}
	if (scale < 0.0625) {
		scale = 0.0625;
	}
	if (scale > 16.0) {
		scale = 16.0;
	}
	let center = size * 0.5;
	let p = pos - center;
	let r = length(p) / max(length(size) * 0.5, 0.0001);
	let r2 = r * r;
	let factor = (1.0 + k1 * r2 + k2 * r2 * r2) / scale;
	return %[3]s(center + p * factor);
}`, dp, up, inFn)
	return uniforms, body
}

func buildChromaticAberrationWGSL(i int, inFn string, _ []string) ([]wgslUniform, string) {
	up, dp := uniformPrefix(i), declPrefix(i)
	uniforms := []wgslUniform{
		{name: up + "Amount", typ: "f32"},
		{name: up + "Center", typ: "vec2f"},
	}
	body := fmt.Sprintf(`fn %[1]sEffect(pos: vec2f) -> vec4f {
	let cg = %[3]s(pos);
	let amt = uniforms.%[2]sAmount;
	let size = postfxInputSize();
	if (!(abs(amt) < 1e30) || amt == 0.0 || !(size.x > 0.0 && size.y > 0.0)) {
		return cg;
	}
	var cuv = uniforms.%[2]sCenter;
	if (!(abs(cuv.x) < 1e6 && abs(cuv.y) < 1e6) || (cuv.x == 0.0 && cuv.y == 0.0)) {
		cuv = vec2f(0.5, 0.5);
	}
	let center = cuv * size;
	let d = pos - center;
	let halfDiag = max(length(size) * 0.5, 0.0001);
	let r = length(d) / halfDiag;
	let shift = clamp(amt * r * r, -1e6, 1e6);
	let cr = %[3]s(pos + d * shift);
	let cb = %[3]s(pos - d * shift);
	let a = clamp(cg.a, 0.0, 1.0);
	return vec4f(clamp(cr.r, 0.0, a), clamp(cg.g, 0.0, a), clamp(cb.b, 0.0, a), a);
}`, dp, up, inFn)
	return uniforms, body
}

func buildFilmGrainWGSL(i int, inFn string, _ []string) ([]wgslUniform, string) {
	up, dp := uniformPrefix(i), declPrefix(i)
	uniforms := []wgslUniform{
		{name: up + "Strength", typ: "f32"},
		{name: up + "Size", typ: "f32"},
		{name: up + "Seed", typ: "f32"},
		{name: up + "Frame", typ: "f32"},
	}
	body := fmt.Sprintf(`fn %[1]sfloorMod(x: f32, m: f32) -> f32 {
	return x - m * floor(x / m);
}

fn %[1]sgrainMix(h_in: f32) -> f32 {
	var h = %[1]sfloorMod(h_in * 1669.0 + 1013.0, 4096.0);
	var hi = floor(h / 64.0);
	var lo = h - hi * 64.0;
	var nlo = %[1]sfloorMod(hi + lo * lo * 7.0 + lo * 19.0 + 11.0, 64.0);
	h = lo * 64.0 + nlo;
	h = %[1]sfloorMod(h * 2893.0 + 1361.0, 4096.0);
	hi = floor(h / 64.0);
	lo = h - hi * 64.0;
	nlo = %[1]sfloorMod(hi + lo * lo * 13.0 + lo * 29.0 + 23.0, 64.0);
	return lo * 64.0 + nlo;
}

fn %[1]sEffect(pos: vec2f) -> vec4f {
	let c = %[3]s(pos);
	var s = uniforms.%[2]sStrength;
	if (!(s > 0.0)) {
		return c;
	}
	if (s > 1.0) {
		s = 1.0;
	}
	if (!(c.a > 0.0)) {
		return c;
	}
	var cell = uniforms.%[2]sSize;
	if (!(cell > 0.0 && cell < 1e30)) {
		cell = 1.0;
	}
	if (cell < 0.001) {
		cell = 0.001;
	}
	var seed = uniforms.%[2]sSeed;
	if (!(abs(seed) < 16777216.0)) {
		seed = 0.0;
	}
	var frame = uniforms.%[2]sFrame;
	if (!(abs(frame) < 16777216.0)) {
		frame = 0.0;
	}
	var qx = floor(pos.x / cell);
	if (!(abs(qx) < 16777216.0)) {
		qx = 0.0;
	}
	var qy = floor(pos.y / cell);
	if (!(abs(qy) < 16777216.0)) {
		qy = 0.0;
	}
	let cx = %[1]sfloorMod(qx, 4096.0);
	let cy = %[1]sfloorMod(qy, 4096.0);
	let s0 = %[1]sfloorMod(floor(seed), 4096.0);
	let s1 = %[1]sfloorMod(floor(seed / 4096.0), 4096.0);
	let f0 = %[1]sfloorMod(floor(frame), 4096.0);
	let f1 = %[1]sfloorMod(floor(frame / 4096.0), 4096.0);
	var h = %[1]sgrainMix(cx);
	h = %[1]sgrainMix(%[1]sfloorMod(h + cy, 4096.0));
	h = %[1]sgrainMix(%[1]sfloorMod(h + s0, 4096.0));
	h = %[1]sgrainMix(%[1]sfloorMod(h + f0, 4096.0));
	if (s1 != 0.0 || f1 != 0.0) {
		h = %[1]sgrainMix(%[1]sfloorMod(h + s1, 4096.0));
		h = %[1]sgrainMix(%[1]sfloorMod(h + f1, 4096.0));
	}
	let n = (h + 0.5) / 2048.0 - 1.0;
	let a = clamp(c.a, 0.0, 1.0);
	let rgb = clamp(c.rgb / c.a, vec3f(0.0), vec3f(1.0));
	let out = clamp(rgb + vec3f(n * s), vec3f(0.0), vec3f(1.0));
	return vec4f(out * a, a);
}`, dp, up, inFn)
	return uniforms, body
}

func buildColorVisionPassThroughWGSL(i int, inFn string, _ []string) ([]wgslUniform, string) {
	dp := declPrefix(i)
	return nil, fmt.Sprintf(`fn %sEffect(pos: vec2f) -> vec4f {
	return %s(pos);
}`, dp, inFn)
}

func buildColorVisionHighContrastWGSL(i int, inFn string, params []string) ([]wgslUniform, string) {
	dp := declPrefix(i)
	body := fmt.Sprintf(`fn %[1]sEffect(pos: vec2f) -> vec4f {
	let c = %[2]s(pos);
	if (!(c.a > 0.0)) {
		return c;
	}
	let rgb = clamp(c.rgb / c.a, vec3f(0.0), vec3f(1.0));
	let out = clamp((rgb - vec3f(0.5)) * %[3]s + vec3f(0.5), vec3f(0.0), vec3f(1.0));
	return vec4f(out * c.a, c.a);
}`, dp, inFn, strings.TrimPrefix(params[0], "+"))
	return nil, body
}

func buildColorVisionMatrixWGSL(i int, inFn string, params []string) ([]wgslUniform, string) {
	dp := declPrefix(i)
	body := fmt.Sprintf(`fn %[1]ssrgbToLinear(u: f32) -> f32 {
	if (u <= 0.04045) {
		return u / 12.92;
	}
	return pow((u + 0.055) / 1.055, 2.4);
}

fn %[1]slinearToSRGB(u: f32) -> f32 {
	if (u <= 0.0031308) {
		return 12.92 * u;
	}
	return 1.055 * pow(u, 1.0 / 2.4) - 0.055;
}

fn %[1]sEffect(pos: vec2f) -> vec4f {
	let c = %[2]s(pos);
	if (!(c.a > 0.0)) {
		return c;
	}
	let rgb = clamp(c.rgb / c.a, vec3f(0.0), vec3f(1.0));
	let lr = %[1]ssrgbToLinear(rgb.r);
	let lg = %[1]ssrgbToLinear(rgb.g);
	let lb = %[1]ssrgbToLinear(rgb.b);
	let sr = clamp(%[3]s * lr + %[4]s * lg + %[5]s * lb, 0.0, 1.0);
	let sg = clamp(%[6]s * lr + %[7]s * lg + %[8]s * lb, 0.0, 1.0);
	let sb = clamp(%[9]s * lr + %[10]s * lg + %[11]s * lb, 0.0, 1.0);
	let out = vec3f(clamp(%[1]slinearToSRGB(sr), 0.0, 1.0), clamp(%[1]slinearToSRGB(sg), 0.0, 1.0), clamp(%[1]slinearToSRGB(sb), 0.0, 1.0));
	return vec4f(out * c.a, c.a);
}`, dp, inFn,
		strings.TrimPrefix(params[0], "+"), strings.TrimPrefix(params[1], "+"), strings.TrimPrefix(params[2], "+"),
		strings.TrimPrefix(params[3], "+"), strings.TrimPrefix(params[4], "+"), strings.TrimPrefix(params[5], "+"),
		strings.TrimPrefix(params[6], "+"), strings.TrimPrefix(params[7], "+"), strings.TrimPrefix(params[8], "+"),
	)
	return nil, body
}
