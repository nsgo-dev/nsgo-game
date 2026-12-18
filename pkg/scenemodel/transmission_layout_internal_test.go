package scenemodel

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// TestTransDrawUniformWGSLPlacesTransParamsAfterPBRDrawUniform checks that the transmissive shader's TransPBRDrawUniform declares trans_params at render3d.PBRDrawUniformSize, the offset encodeTransDrawUniform writes it at, so growing the PBR draw uniform cannot silently shift the transmission factor onto another field.
func TestTransDrawUniformWGSLPlacesTransParamsAfterPBRDrawUniform(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		src := buildTransmissiveShaderPreludeWGSL(fallback)
		start := strings.Index(src, "struct TransPBRDrawUniform {")
		if start < 0 {
			t.Fatalf("fallback=%v: TransPBRDrawUniform not declared", fallback)
		}
		body := src[start:]
		body = body[strings.Index(body, "{")+1 : strings.Index(body, "}")]
		offset := 0
		found := false
		for _, line := range strings.Split(body, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			name, typ, ok := strings.Cut(strings.TrimSuffix(line, ","), ":")
			if !ok {
				t.Fatalf("fallback=%v: unexpected field line %q", fallback, line)
			}
			if strings.TrimSpace(name) == "trans_params" {
				found = true
				break
			}
			switch strings.TrimSpace(typ) {
			case "mat4x4<f32>":
				offset += 64
			case "vec4<f32>", "vec4<u32>":
				offset += 16
			default:
				t.Fatalf("fallback=%v: unexpected field type in %q", fallback, line)
			}
		}
		if !found {
			t.Fatalf("fallback=%v: trans_params not declared", fallback)
		}
		if offset != render3d.PBRDrawUniformSize {
			t.Fatalf("fallback=%v: trans_params at offset %d, encodeTransDrawUniform writes it at %d", fallback, offset, render3d.PBRDrawUniformSize)
		}
	}
}
