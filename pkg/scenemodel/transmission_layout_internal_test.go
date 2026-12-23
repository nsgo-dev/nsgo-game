package scenemodel

import (
	"strconv"
	"strings"
	"testing"
)

// wgslFieldOffset returns the byte offset of field in the first struct named structName in src, whose fields must all be mat4x4<f32>, vec4<f32> or vec4<u32>.
func wgslFieldOffset(t *testing.T, src, structName, field string) int {
	t.Helper()
	start := strings.Index(src, "struct "+structName+" {")
	if start < 0 {
		t.Fatalf("%s not declared", structName)
	}
	body := src[start:]
	body = body[strings.Index(body, "{")+1 : strings.Index(body, "}")]
	offset := 0
	for _, line := range strings.Split(body, "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		name, typ, ok := strings.Cut(strings.TrimSuffix(line, ","), ":")
		if !ok {
			t.Fatalf("%s: unexpected field line %q", structName, line)
		}
		if strings.TrimSpace(name) == field {
			return offset
		}
		switch strings.TrimSpace(typ) {
		case "mat4x4<f32>":
			offset += 64
		case "vec4<f32>", "vec4<u32>":
			offset += 16
		default:
			t.Fatalf("%s: unexpected field type in %q", structName, line)
		}
	}
	t.Fatalf("%s.%s not declared", structName, field)
	return 0
}

// TestTransDrawUniformWGSLPlacesTransParamsAfterPBRDrawUniform checks that the transmissive shader's TransPBRDrawUniform declares draw_ext at drawExtOffset and trans_params and volume_attenuation right after it, the offsets encodeTransDrawUniform writes them at, and ends at sceneTransDrawUniformSize, so growing the draw uniform cannot silently shift the transmission factor or the depth layer onto another field.
func TestTransDrawUniformWGSLPlacesTransParamsAfterPBRDrawUniform(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		src := buildTransmissiveShaderPreludeWGSL(fallback)
		for _, f := range []struct {
			field string
			want  int
		}{
			{"draw_ext", drawExtOffset},
			{"trans_params", sceneDrawUniformSize},
			{"volume_attenuation", sceneDrawUniformSize + 16},
		} {
			if got := wgslFieldOffset(t, src, "TransPBRDrawUniform", f.field); got != f.want {
				t.Errorf("fallback=%v: %s at offset %d, encodeTransDrawUniform writes it at %d", fallback, f.field, got, f.want)
			}
		}
		if end := wgslFieldOffset(t, src, "TransPBRDrawUniform", "volume_attenuation") + 16; end != sceneTransDrawUniformSize {
			t.Errorf("fallback=%v: TransPBRDrawUniform ends at %d, transmissive draw buffers hold %d bytes", fallback, end, sceneTransDrawUniformSize)
		}
		if !strings.Contains(src, "apply_depth_layer(camera.view_proj * world, camera.proj, pbr_draw.draw_ext.x)") {
			t.Errorf("fallback=%v: transmissive vertex stage does not apply draw_ext.x with apply_depth_layer", fallback)
		}
	}
}

// TestDrawUniformWGSLPlacesDrawExtAtDrawExtOffset checks that every shader that reads a part's depth layer from draw_ext declares it at drawExtOffset, where encodeDrawUniform writes it, that the declared block fits the sceneDrawUniformSize buffer Renderer binds, and that its vertex stage passes draw_ext.x to apply_depth_layer.
func TestDrawUniformWGSLPlacesDrawExtAtDrawExtOffset(t *testing.T) {
	sources := map[string]string{
		"depth prepass":              depthPrepassWGSL,
		"depth mask prepass":         depthMaskPrepassWGSL,
		"depth colored mask prepass": depthColoredMaskPrepassWGSL,
		"ssr":                        ssrNormalRoughnessWGSL,
	}
	for _, fallback := range []bool{false, true} {
		for _, colored := range []bool{false, true} {
			prelude := shaderPreludeWGSL(fallback, colored)
			name := "prelude fallback=" + strconv.FormatBool(fallback) + " colored=" + strconv.FormatBool(colored)
			sources[name] = prelude
			skinned, err := skinSceneShaderWGSL(prelude+litFragmentBodyWGSL+litFragmentTailWGSL, colored, false)
			if err != nil {
				t.Fatalf("%s: skinSceneShaderWGSL: %v", name, err)
			}
			sources["skinned "+name] = skinned
		}
		sources["instanced fallback="+strconv.FormatBool(fallback)] = instancedShaderPreludeWGSL(fallback)
	}
	for name, src := range sources {
		offset := wgslFieldOffset(t, src, "PBRDrawUniform", "draw_ext")
		if offset != drawExtOffset {
			t.Errorf("%s: draw_ext at offset %d, encodeDrawUniform writes it at %d", name, offset, drawExtOffset)
		}
		if offset+16 != sceneDrawUniformSize {
			t.Errorf("%s: PBRDrawUniform ends at %d, draw buffers hold %d bytes", name, offset+16, sceneDrawUniformSize)
		}
		if !strings.Contains(src, "camera.proj, pbr_draw.draw_ext.x)") {
			t.Errorf("%s: vertex stage does not apply draw_ext.x with apply_depth_layer", name)
		}
	}
}

// TestClippedDrawUniformWGSLPlacesClipPlanesAfterDrawExt checks that withSceneClipPlanesWGSL keeps each clipped shader's draw uniform in step with syncPartClipDraw, which writes clip_global right after the encoded draw uniform (sceneDrawUniformSize, or sceneTransDrawUniformSize for the transmissive shader), and that the clipped depth and SSR vertex stages still apply the depth layer.
func TestClippedDrawUniformWGSLPlacesClipPlanesAfterDrawExt(t *testing.T) {
	sources := map[string]string{
		"depth prepass":              depthPrepassWGSL,
		"depth mask prepass":         depthMaskPrepassWGSL,
		"depth colored mask prepass": depthColoredMaskPrepassWGSL,
		"ssr":                        ssrNormalRoughnessWGSL,
		"outline":                    outlineLitWGSL,
		"lit":                        shaderPreludeWGSL(false, false) + litFragmentBodyWGSL + litFragmentTailWGSL,
	}
	for name, src := range sources {
		clipped, err := withSceneClipPlanesWGSL(src)
		if err != nil {
			t.Fatalf("%s: withSceneClipPlanesWGSL: %v", name, err)
		}
		if got := wgslFieldOffset(t, clipped, "PBRDrawUniform", "clip_global"); got != sceneDrawUniformSize {
			t.Errorf("%s: clip_global at offset %d, syncPartClipDraw writes it at %d", name, got, sceneDrawUniformSize)
		}
		if strings.Contains(src, "pbr_draw.draw_ext.x)") && !strings.Contains(clipped, "camera.proj, pbr_draw.draw_ext.x)") {
			t.Errorf("%s: clipped vertex stage no longer applies draw_ext.x", name)
		}
	}
	clipped, err := withSceneClipPlanesWGSL(transmissiveShaderWGSLFor(false, false))
	if err != nil {
		t.Fatalf("transmissive: withSceneClipPlanesWGSL: %v", err)
	}
	if got := wgslFieldOffset(t, clipped, "TransPBRDrawUniform", "clip_global"); got != sceneTransDrawUniformSize {
		t.Errorf("transmissive: clip_global at offset %d, syncPartClipDraw writes it at %d", got, sceneTransDrawUniformSize)
	}
}
