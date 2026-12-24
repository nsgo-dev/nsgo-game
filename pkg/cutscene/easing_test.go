package cutscene

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func TestEasingResourceModes(t *testing.T) {
	samples := []float64{0, .25, .5, .75, 1}
	for _, mode := range resource.Interps() {
		if !mode.Eases() {
			continue
		}
		for _, u := range samples {
			if got, want := Easing(mode).At(u), mode.Eval(u); got != want {
				t.Errorf("Easing(%q).At(%v) = %v, want %v", mode, u, got, want)
			}
		}
	}
	for _, u := range samples {
		if got, want := Easing("step").At(u), EaseHold.At(u); got != want {
			t.Errorf("step.At(%v) = %v, want hold's %v", u, got, want)
		}
	}
}

func TestClipBlendWeightStaysInUnitRangeWithOvershootingEasing(t *testing.T) {
	const dur = 2 * time.Second
	for _, easing := range []Easing{"back_in_out", "back_in", "back_out", "elastic_in", "elastic_out", "elastic_in_out"} {
		for local := time.Duration(0); local <= dur; local += 10 * time.Millisecond {
			w := clipBlendWeight(local, dur, 800*time.Millisecond, 800*time.Millisecond, easing)
			if !(w >= 0) || !(w <= 1) {
				t.Fatalf("%s: weight at %v = %v, want [0, 1]", easing, local, w)
			}
		}
	}
}

// The schema enum is a static tag, so this keeps it in step with the names Parse accepts when resource gains an interp.
func TestClipEasingSchemaEnumListsAcceptedNames(t *testing.T) {
	field, _ := reflect.TypeFor[Clip]().FieldByName("Easing")
	want := []string{string(EaseLinear), string(EaseIn), string(EaseOut), string(EaseInOut), string(EaseHold)}
	for _, mode := range resource.Interps() {
		if mode.Eases() && !slices.Contains(want, string(mode)) {
			want = append(want, string(mode))
		}
	}
	if got := field.Tag.Get("schema"); got != "enum="+strings.Join(want, "|") {
		t.Fatalf("Clip.Easing schema tag = %q, want %q", got, "enum="+strings.Join(want, "|"))
	}
}
