package sceneformat_test

import (
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"testing"
)

func TestBehaviorComponentSchemas(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	if err := sceneformat.RegisterInputBehaviorComponents(reg); err != nil {
		t.Fatal(err)
	}
	if err := sceneformat.RegisterBehaviorComponents(reg); err != nil {
		t.Fatalf("motion behaviors collide with input behaviors: %v", err)
	}
	for _, n := range sceneformat.InputBehaviorComponentNames() {
		if _, ok := reg.Lookup(n); !ok {
			t.Fatalf("missing %s", n)
		}
	}
	_, ok := sceneformat.InputBehaviorComponent("unknown")
	if ok {
		t.Fatal("unknown behavior accepted")
	}
}
