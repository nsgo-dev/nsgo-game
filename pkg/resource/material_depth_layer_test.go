package resource_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestMaterialDepthLayerRoundTrip(t *testing.T) {
	for _, src := range []string{
		"type: material\nversion: 1\ndepthLayer: 1\n",
		"type: material\nversion: 1\ndepthLayer: -16\n",
		"type: material\nversion: 1\ndepthLayer: 16\n",
		"type: material\nversion: 1\ndepthLayer: 0.5\n",
	} {
		r, err := resource.Parse([]byte(src))
		if err != nil {
			t.Fatalf("Parse(%q): %v", src, err)
		}
		out, err := resource.Encode(r)
		if err != nil {
			t.Fatalf("Encode(%q): %v", src, err)
		}
		if !strings.HasSuffix(string(out), "\n"+src) {
			t.Fatalf("Encode(Parse(%q)) = %q, want the source after the schema line", src, out)
		}
	}
	m, err := resource.ParseAs[*resource.Material]([]byte("type: material\nversion: 1\ndepthLayer: 2\n"))
	if err != nil {
		t.Fatal(err)
	}
	if m.DepthLayer != 2 {
		t.Fatalf("DepthLayer = %v, want 2", m.DepthLayer)
	}
}

func TestMaterialDepthLayerValidation(t *testing.T) {
	for _, tc := range []struct{ name, extra, field string }{
		{"above range", "depthLayer: 16.5\n", "depthLayer"},
		{"below range", "depthLayer: -17\n", "depthLayer"},
		{"NaN", "depthLayer: .nan\n", "depthLayer"},
		{"infinite", "depthLayer: .inf\n", "depthLayer"},
		{"shader with depthLayer", "shader: shaders/custom.wgsl\ndepthLayer: 1\n", "depthLayer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resource.Parse([]byte("type: material\nversion: 1\n" + tc.extra))
			var le *loaderr.Error
			if !errors.As(err, &le) || le.Field != tc.field {
				t.Fatalf("Parse error = %v, want *loaderr.Error with field %q", err, tc.field)
			}
		})
	}
}
