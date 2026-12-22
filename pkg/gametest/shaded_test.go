package gametest_test

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// errorsTB records Errorf instead of failing the test.
type errorsTB struct {
	testing.TB
	errs []string
}

func (e *errorsTB) Helper() {}

func (e *errorsTB) Errorf(format string, args ...any) {
	e.errs = append(e.errs, fmt.Sprintf(format, args...))
}

func TestAssertOpsGoldenFailsOnUnshadedOps(t *testing.T) {
	prog, err := core.CompileShader("package main\n\nfunc Fragment(dst vec4, pos vec2) vec4 {\n\treturn vec4(0, 1, 0, 1)\n}\n")
	if err != nil {
		t.Skipf("no shader compiler: %v", err)
	}
	// AssertGolden writes the golden under the working directory.
	t.Chdir(t.TempDir())
	t.Setenv("UPDATE_GOLDEN", "1")

	px := image.NewRGBA(image.Rect(0, 0, 2, 2))
	for i := range px.Pix {
		px.Pix[i] = 0xff
	}
	f := sprite.Frame{Name: "f", W: 2, H: 2, Width: 2, Height: 2}
	atlas := &sprite.Atlas{Image: core.ImageSource{Pixels: px}, Frames: map[string]sprite.Frame{"f": f}}
	s := sprite.NewSprite(f)
	m := sprite.Invert()
	d := core.NewDrawing(nil)
	(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&s}, ColorMatrix: &m}).Draw(d)

	tb := &errorsTB{TB: t}
	gametest.AssertOpsGolden(tb, "color-matrix", 2, 2, d)
	if len(tb.errs) != 0 {
		t.Errorf("AssertOpsGolden on a ColorMatrix sprite failed: %q", tb.errs)
	}

	d.DrawShader(prog.Paint(nil), 0, 0, 2, 2)
	tb = &errorsTB{TB: t}
	gametest.AssertOpsGolden(tb, "draw-shader", 2, 2, d)
	if len(tb.errs) != 1 || !strings.Contains(tb.errs[0], "DrawShader:1") || !strings.Contains(tb.errs[0], "nsgo_noshader") {
		t.Errorf("AssertOpsGolden on a DrawShader op reported %q, want one error naming DrawShader and nsgo_noshader", tb.errs)
	}
}
