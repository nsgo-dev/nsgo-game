package sceneformat_test

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// pivotAtlas holds two frames of one walk cycle exported with different pivots, as a trimmed Aseprite or TexturePacker sheet gives them: stand's pivot is its bottom centre, lunge's sits off centre on a wider canvas.
func pivotAtlas() *sprite.Atlas {
	return &sprite.Atlas{
		Image: core.ImageSource{URI: "asset:hero.png"},
		Frames: map[string]sprite.Frame{
			"stand": {Name: "stand", W: 16, H: 32, Width: 16, Height: 32, PivotX: 8, PivotY: 32},
			"lunge": {Name: "lunge", X: 16, W: 40, H: 30, Width: 40, Height: 30, PivotX: 12, PivotY: 30},
		},
	}
}

func buildPivotScene(t *testing.T, src string) *sceneformat.BuiltScene {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(doc, sceneformat.AtlasMap{"hero": pivotAtlas()})
	if err != nil {
		t.Fatal(err)
	}
	return built
}

// assertPivotAt checks that sp draws about origin (ox, oy) and that this point of the frame lands on (x, y).
func assertPivotAt(t *testing.T, what string, sp *sprite.Sprite, ox, oy, x, y float32) {
	t.Helper()
	if sp.OriginX != ox || sp.OriginY != oy {
		t.Fatalf("%s: origin = (%v, %v), want (%v, %v)", what, sp.OriginX, sp.OriginY, ox, oy)
	}
	if got := sp.Transform().TransformPoint(math2d.Vec2{X: ox, Y: oy}); got != (math2d.Vec2{X: x, Y: y}) {
		t.Fatalf("%s: frame point (%v, %v) draws at %v, want (%v, %v)", what, ox, oy, got, x, y)
	}
}

func TestSceneSpriteDrawsAboutItsFramePivot(t *testing.T) {
	built := buildPivotScene(t, `version: 4
layers:
  - name: actors
    objects:
      - id: hero
        x: 100
        "y": 50
        sprite: {atlas: hero, frame: stand}
      - id: parent
        x: 10
        children:
          - id: child
            x: 5
            sprite: {atlas: hero, frame: stand}
`)
	assertPivotAt(t, "top-level hero", built.Object("hero").Sprite, 8, 32, 100, 50)
	assertPivotAt(t, "child", built.Object("child").Sprite, 8, 32, 15, 0)
}

func TestSceneSpriteOriginOverridesFramePivot(t *testing.T) {
	built := buildPivotScene(t, `version: 4
layers:
  - name: actors
    objects:
      - id: offset
        x: 100
        sprite: {atlas: hero, frame: stand}
        originX: 3
      - id: topLeft
        x: 100
        sprite: {atlas: hero, frame: stand, ignorePivot: true}
`)
	assertPivotAt(t, "originX set", built.Object("offset").Sprite, 3, 0, 100, 0)
	assertPivotAt(t, "ignorePivot", built.Object("topLeft").Sprite, 0, 0, 100, 0)

	offset := built.Object("offset")
	offset.Doc.Sprite.Frame = "lunge"
	offset.Sync()
	assertPivotAt(t, "originX set after a frame change", offset.Sprite, 3, 0, 100, 0)
	offset.SetSpriteFrame(pivotAtlas().Frames["stand"])
	assertPivotAt(t, "originX set after SetSpriteFrame", offset.Sprite, 3, 0, 100, 0)
	topLeft := built.Object("topLeft")
	topLeft.SetSpriteFrame(pivotAtlas().Frames["lunge"])
	assertPivotAt(t, "ignorePivot after SetSpriteFrame", topLeft.Sprite, 0, 0, 100, 0)
}

func TestSceneSpriteFrameChangeAppliesTheNewPivot(t *testing.T) {
	built := buildPivotScene(t, `version: 4
layers:
  - name: actors
    objects:
      - id: hero
        x: 100
        "y": 50
        sprite: {atlas: hero, frame: stand}
`)
	hero := built.Object("hero")
	hero.SetSpriteFrame(pivotAtlas().Frames["lunge"])
	if hero.Doc.Sprite.Frame != "lunge" || hero.Sprite.Frame.Name != "lunge" {
		t.Fatalf("SetSpriteFrame left frame %q, sprite %q", hero.Doc.Sprite.Frame, hero.Sprite.Frame.Name)
	}
	assertPivotAt(t, "after SetSpriteFrame", hero.Sprite, 12, 30, 100, 50)

	hero.Doc.Sprite.Frame = "stand"
	hero.Sync()
	assertPivotAt(t, "after a document frame change and Sync", hero.Sprite, 8, 32, 100, 50)

	hero.Doc.OriginX = 4
	hero.Sync()
	assertPivotAt(t, "after setting originX at runtime", hero.Sprite, 4, 0, 100, 50)
}

func TestInstancedSpritesDrawAboutTheirFramePivot(t *testing.T) {
	built := buildPivotScene(t, "version: 4\nlayers:\n  - name: actors\n")
	prefab, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: p
    objects:
      - id: body
        sprite: {atlas: hero, frame: lunge}
`))
	if err != nil {
		t.Fatal(err)
	}
	resolver := sceneformat.AtlasMap{"hero": pivotAtlas()}
	inst, err := built.Instantiate(prefab, resolver, sceneformat.InstanceOptions{Layer: "actors", X: 30, Y: 40})
	if err != nil {
		t.Fatal(err)
	}
	assertPivotAt(t, "instantiated", built.Object(inst.Prefix+"/body").Sprite, 12, 30, 30, 40)

	pool, err := built.NewInstancePool(prefab, resolver, sceneformat.InstanceOptions{Layer: "actors"})
	if err != nil {
		t.Fatal(err)
	}
	pooled, err := pool.Spawn(70, 80)
	if err != nil {
		t.Fatal(err)
	}
	assertPivotAt(t, "pooled", built.Object(pooled.Prefix+"/body").Sprite, 12, 30, 70, 80)
}

func TestSpriteIgnorePivotNeedsVersion4AndRoundTrips(t *testing.T) {
	const v3 = "version: 3\nlayers:\n  - name: a\n    objects:\n      - id: o\n        sprite: {atlas: hero, frame: stand, ignorePivot: true}\n"
	if _, err := sceneformat.Parse([]byte(v3)); err == nil || !strings.Contains(err.Error(), "ignorePivot needs version 4") {
		t.Fatalf("Parse of ignorePivot in version 3 = %v, want a version error", err)
	}
	doc, err := sceneformat.Parse([]byte(strings.Replace(v3, "version: 3", "version: 4", 1)))
	if err != nil {
		t.Fatal(err)
	}
	if !doc.Layers[0].Objects[0].Sprite.IgnorePivot {
		t.Fatal("Parse dropped ignorePivot")
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "ignorePivot: true") {
		t.Fatalf("Encode dropped ignorePivot:\n%s", out)
	}
	again, err := sceneformat.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if *again.Layers[0].Objects[0].Sprite != *doc.Layers[0].Objects[0].Sprite {
		t.Fatalf("round trip changed the sprite to %+v", *again.Layers[0].Objects[0].Sprite)
	}
}

func TestMergeKeepsOneSidesIgnorePivot(t *testing.T) {
	parse := func(extra string) *sceneformat.SceneDoc {
		doc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: a\n    objects:\n      - id: o\n        sprite: {atlas: hero, frame: stand" + extra + "}\n"))
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	base, ours, theirs := parse(""), parse(", ignorePivot: true"), parse("")
	theirs.Layers[0].Objects[0].Sprite.Frame = "lunge"
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("conflicts: %+v", res.Conflicts)
	}
	if got := *res.Doc.Layers[0].Objects[0].Sprite; got != (sceneformat.SpriteRef{Atlas: "hero", Frame: "lunge", IgnorePivot: true}) {
		t.Fatalf("merged sprite = %+v", got)
	}
}
