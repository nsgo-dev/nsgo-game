//go:build release

package gamedebug_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
)

type releaseCategory struct{ t *testing.T }

func (c releaseCategory) Name() string { c.t.Error("Category.Name called in release build"); return "" }
func (c releaseCategory) Snapshot(string) []gamedebug.Field {
	c.t.Error("Category.Snapshot called in release build")
	return nil
}

func TestReleaseVLogIsNoOp(t *testing.T) {
	l := gamedebug.NewVLog(8)
	l.Log(1, "enemy", "ai", gamedebug.VLogWarn, "blocked")
	l.Logf(1, "enemy", "ai", gamedebug.VLogError, "step %d", 1)
	l.Snapshot(1, "enemy", releaseCategory{t})
	l.Shape(1, "enemy", "path", [][3]float32{{1, 2, 3}})
	l.Line(1, "enemy", [3]float32{0, 0, 0}, [3]float32{1, 1, 0})
	l.Arrow(1, "enemy", [3]float32{0, 0, 0}, [3]float32{1, 1, 0})
	l.Circle(1, "enemy", [3]float32{0, 0, 0}, 5)
	l.Box(1, "enemy", [3]float32{0, 0, 0}, [3]float32{1, 1, 0})
	l.Path(1, "enemy", [][3]float32{{0, 0, 0}, {1, 1, 0}})
	l.Text(1, "enemy", [3]float32{0, 0, 0}, "hi")
	if l.Entries("", "", 0, 0) != nil || l.FilterEntries("", "", "", 0, 0) != nil || l.Shapes("", 0, 0) != nil {
		t.Fatal("release VLog returned records")
	}
	if l.Entities() != nil || l.Categories() != nil {
		t.Fatal("release VLog returned entities or categories")
	}
	if _, _, ok := l.StepRange(); ok {
		t.Fatal("release VLog StepRange returned ok=true")
	}
	l.Clear()
	var b bytes.Buffer
	if err := l.WriteJSONL(&b); err != nil || b.Len() != 0 {
		t.Fatalf("release WriteJSONL wrote %q, err %v; want nothing", b.String(), err)
	}
	if err := l.LoadJSONL(strings.NewReader("")); err == nil {
		t.Fatal("release LoadJSONL succeeded, want an error")
	}
	if _, _, err := gamedebug.ReadVLog(strings.NewReader("")); err == nil {
		t.Fatal("release ReadVLog succeeded, want an error")
	}
}
