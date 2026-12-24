package lights2d

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestShadowShadersCompileAndTranslateAllBackends(t *testing.T) {
	ptProg, ptErr := pointLightShadowShader()
	dirProg, dirErr := dirLightShadowShader()
	if errors.Is(ptErr, errors.ErrUnsupported) {
		if !errors.Is(dirErr, errors.ErrUnsupported) {
			t.Fatalf("expected dirLightShadowShader ErrUnsupported on noshader build, got %v", dirErr)
		}
		return
	}
	if ptErr != nil || ptProg == nil {
		t.Fatalf("pointLightShadowShader failed: prog=%v err=%v", ptProg, ptErr)
	}
	if dirErr != nil || dirProg == nil {
		t.Fatalf("dirLightShadowShader failed: prog=%v err=%v", dirProg, dirErr)
	}

	for _, tc := range []struct {
		name string
		prog *core.ShaderProgram
	}{
		{"pointLightShadowShader", ptProg},
		{"dirLightShadowShader", dirProg},
	} {
		if !tc.prog.HasUniform("ShadowParams") {
			t.Errorf("%s missing ShadowParams uniform", tc.name)
		}
		src, err := nsgotest.TranslateShader(tc.prog)
		if err != nil {
			t.Fatalf("TranslateShader(%s): %v", tc.name, err)
		}
		if src.MSL == "" || src.GLSL == "" || src.GLES == "" || src.HLSL == "" {
			t.Fatalf("TranslateShader(%s) empty backend output: msl=%d glsl=%d gles=%d hlsl=%d",
				tc.name, len(src.MSL), len(src.GLSL), len(src.GLES), len(src.HLSL))
		}
	}
}

func TestEncodeDecodeDist16Precision(t *testing.T) {
	for _, want := range []float64{0, 0.0001, 0.123456, 0.5, 0.789012, 0.9999, 1.0} {
		c := encodeDist16(want)
		if c.A != 255 {
			t.Fatalf("encodeDist16(%v).A = %d, want 255", want, c.A)
		}
		got := decodeDist16(c.R, c.G)
		if !(math.Abs(got-want) <= 1.0/65535.0+1e-9) {
			t.Errorf("decodeDist16(encodeDist16(%v)) = %v, diff=%g", want, got, math.Abs(got-want))
		}
	}
}
