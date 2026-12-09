package gamewidget

import (
	"fmt"
	"strings"
	"testing"
)

func TestBindingsTypedAndFunc(t *testing.T) {
	b := NewBindings()
	b.Set("player.score", 42)
	if n, e := b.Int("player.score"); e != nil || n != 42 {
		t.Fatal(n, e)
	}
	b.Func("hud.visible", func() any { return true })
	if ok, e := b.Bool("hud.visible"); e != nil || !ok {
		t.Fatal(ok, e)
	}
	if _, e := b.String("player.score"); e == nil {
		t.Fatal("type mismatch accepted")
	}
}

func TestBindingsSubscribeAndValidation(t *testing.T) {
	b := NewBindings()
	var got any
	stop, err := b.Subscribe("player.score", func(value any) { got = value })
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Set("player.score", 7); err != nil || got != 7 {
		t.Fatalf("Set callback = %v, %v", got, err)
	}
	stop()
	if err := b.Set("player.score", 8); err != nil || got != 7 {
		t.Fatalf("callback remained after unsubscribe: %v, %v", got, err)
	}
	if b.Has("player.score") != true {
		t.Fatal("registered path not reported")
	}
	for _, path := range []string{"", " player.score", "player..score"} {
		err := b.Set(path, 1)
		if err == nil {
			t.Fatalf("invalid path %q accepted", path)
		}
		if path != "" && !strings.Contains(err.Error(), fmt.Sprintf("%q", path)) {
			t.Fatalf("error for %q does not name the path: %v", path, err)
		}
	}
}
