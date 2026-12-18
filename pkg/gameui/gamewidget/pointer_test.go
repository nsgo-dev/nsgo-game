package gamewidget_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"testing"
)

func TestResolvePointerFilter(t *testing.T) {
	if !gamewidget.ResolvePointerFilter(gamewidget.PointerStop, true).Consumed {
		t.Fatal("stop did not consume")
	}
	if gamewidget.ResolvePointerFilter(gamewidget.PointerPass, true).Consumed {
		t.Fatal("pass consumed")
	}
	if gamewidget.ResolvePointerFilter(gamewidget.PointerIgnore, true).Hit {
		t.Fatal("ignore hit")
	}
}

func TestPointerFilterShouldConsumeMatchesResolve(t *testing.T) {
	for _, f := range []gamewidget.PointerFilter{gamewidget.PointerStop, gamewidget.PointerPass, gamewidget.PointerIgnore} {
		if got, want := f.ShouldConsume(), gamewidget.ResolvePointerFilter(f, true).Consumed; got != want {
			t.Fatalf("filter %d: ShouldConsume = %v, ResolvePointerFilter consumed = %v", f, got, want)
		}
	}
}

func TestParsePointerFilter(t *testing.T) {
	for _, test := range []struct {
		value string
		want  gamewidget.PointerFilter
	}{
		{"", gamewidget.PointerStop},
		{"stop", gamewidget.PointerStop},
		{"pass", gamewidget.PointerPass},
		{"ignore", gamewidget.PointerIgnore},
	} {
		got, ok := gamewidget.ParsePointerFilter(test.value)
		if !ok || got != test.want {
			t.Fatalf("ParsePointerFilter(%q) = %v, %v, want %v, true", test.value, got, ok, test.want)
		}
	}
	if _, ok := gamewidget.ParsePointerFilter("bubble"); ok {
		t.Fatal("unknown pointer filter accepted")
	}
}
