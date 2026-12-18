package assetcheck_test

import (
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/assetcheck"
)

func TestCutsceneDriverTracksBindAgainstScene(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: cart
      - id: wheel
`
	cutscene := func(expr string) string {
		return `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 1s
tracks:
  - id: spin
    kind: driver
    target: wheel
    property: rotZ
    expr: "` + expr + `"
    clips:
      - {start: 0s, duration: 1s}
`
	}
	const cycle = `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 1s
tracks:
  - {id: a, kind: driver, target: cart, property: x, expr: "wheel.x", clips: [{start: 0s, duration: 1s}]}
  - {id: b, kind: driver, target: wheel, property: x, expr: "cart.x", clips: [{start: 0s, duration: 1s}]}
`
	fsys := fstest.MapFS{
		"nsgo.yaml":                     {Data: []byte("name: test\n")},
		"scenes/cart.scene.yaml":        {Data: []byte(scene)},
		"cutscenes/valid.cutscene.yaml": {Data: []byte(cutscene("-cart.x / 0.5"))},
		"cutscenes/ghost.cutscene.yaml": {Data: []byte(cutscene("-ghost.x / 0.5"))},
		"cutscenes/cycle.cutscene.yaml": {Data: []byte(cycle)},
	}
	rep, err := assetcheck.Check(fsys)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, p := range rep.Problems {
		got = append(got, p.String())
	}
	want := []string{
		`cutscenes/cycle.cutscene.yaml:6: cutscene: driver tracks depend on each other in a cycle: track 0 (a) -> track 1 (b) -> track 0 (a) (scene "scenes/cart.scene.yaml")`,
		`cutscenes/ghost.cutscene.yaml:10: cutscene: track 0 (driver): "ghost.x": scene has no object "ghost" (scene "scenes/cart.scene.yaml")`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("problems =\n%v\nwant\n%v", got, want)
	}
}
