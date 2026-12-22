package shaderref

import (
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
)

// paints returns n distinct paints of one program, or skips the test in a build without the shader compiler.
func paints(t *testing.T, n int) []core.ShaderPaint {
	t.Helper()
	prog, err := core.CompileShader("package main\n\nvar V float\n\nfunc Fragment(dst vec4, pos vec2) vec4 {\n\treturn vec4(V)\n}\n")
	if err != nil {
		t.Skipf("no shader compiler: %v", err)
	}
	out := make([]core.ShaderPaint, n)
	for i := range out {
		out[i] = prog.Paint(core.Uniforms{"V": float64(i)})
	}
	return out
}

func reset() {
	enabled.Store(false)
	cur, prev = nil, nil
}

// The tests share the package's registry, so none of them is parallel.

func TestRegisterBeforeEnableKeepsNothing(t *testing.T) {
	t.Cleanup(reset)
	p := paints(t, 1)[0]
	reset()
	Register(p, func(image.Image) *image.RGBA { return nil })
	if _, ok := Lookup(p); ok {
		t.Fatal("Lookup found a paint registered before Enable")
	}
	Enable()
	if !Enabled() {
		t.Fatal("Enabled() = false after Enable")
	}
	Register(p, func(image.Image) *image.RGBA { return nil })
	if _, ok := Lookup(p); !ok {
		t.Fatal("Lookup missed a paint registered after Enable")
	}
	Register(core.ShaderPaint{}, func(image.Image) *image.RGBA { return nil })
	if _, ok := Lookup(core.ShaderPaint{}); ok {
		t.Fatal("Lookup found the zero paint")
	}
}

func TestLookupKeepsWhatItFinds(t *testing.T) {
	t.Cleanup(reset)
	ps := paints(t, 3*keep)
	reset()
	Enable()
	fn := func(image.Image) *image.RGBA { return nil }
	first, used := ps[0], ps[1]
	Register(first, fn)
	Register(used, fn)
	// Fill two generations, looking up used once per generation: first falls out, used stays.
	for i, p := range ps[2 : 2*keep+2] {
		Register(p, fn)
		if i%keep == keep/2 {
			if _, ok := Lookup(used); !ok {
				t.Fatalf("Lookup lost a paint it found %d registrations ago", keep/2)
			}
		}
	}
	if _, ok := Lookup(used); !ok {
		t.Error("Lookup lost a paint looked up in every generation")
	}
	if _, ok := Lookup(first); ok {
		t.Error("Lookup still has a paint registered two generations ago and never looked up")
	}
	if n := len(cur) + len(prev); n > 2*keep {
		t.Errorf("registry holds %d paints, want at most %d", n, 2*keep)
	}
}
