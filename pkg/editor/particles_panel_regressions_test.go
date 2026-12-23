package editor_test

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const annulusEmitterYAML = `version: 1
shape:
  kind: ring
  radius: 40
  innerRadius: 20
rate: 50
`

const lineEmitterYAML = `version: 1
shape:
  kind: line
  length: 64
rate: 50
`

func startParticlePanel(t *testing.T, yaml string) (*editor.Editor, *nsgotest.App, *[]byte) {
	t.Helper()
	ed, err := editor.New(nil, sceneformat.AtlasMap{"fx": testParticleAtlas()})
	if err != nil {
		t.Fatal(err)
	}
	saved := new([]byte)
	ed.OnSaveParticleEmitter = func(data []byte) error {
		*saved = append([]byte(nil), data...)
		return nil
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1400, 900))
	app.Post(func() {
		if err := ed.OpenParticleEmitterYAML([]byte(yaml)); err != nil {
			t.Errorf("OpenParticleEmitterYAML: %v", err)
		}
	})
	app.Settle()
	if !app.Exists("id:particles-panel") {
		t.Fatal("Particle Emitter panel did not open")
	}
	return ed, app, saved
}

func typeParticleNumber(app *nsgotest.App, id, value string) {
	app.Clear(id)
	app.Type(id, value)
	app.Submit(id)
	app.Settle()
}

func savedParticleShape(t *testing.T, app *nsgotest.App, saved *[]byte) particles.Shape {
	t.Helper()
	*saved = nil
	app.Press("id:particles-save")
	app.Settle()
	if len(*saved) == 0 {
		t.Fatal("Save Emitter did not write the emitter")
	}
	cfg, err := particles.UnmarshalConfigYAML(*saved)
	if err != nil {
		t.Fatalf("saved emitter does not load: %v\n%s", err, *saved)
	}
	return cfg.Shape
}

// Issue #4566: editing a radius kept no inner radius, so a filled annulus became a thin ring edge.
func TestParticlePanelKeepsAndEditsAnnulusInnerRadius(t *testing.T) {
	ed, app, saved := startParticlePanel(t, annulusEmitterYAML)
	if !app.Exists("id:particles-shape-inner-radius") {
		t.Fatal("ring with an inner radius shows no inner radius field")
	}

	typeParticleNumber(app, "id:particles-shape-radius", "41")
	if sh := ed.ParticleEmitter().Shape; sh != particles.Annulus(20, 41) {
		t.Fatalf("shape after radius edit = (%q, r=%v, in=%v), want ring 41 with inner 20", sh.Kind(), sh.Radius(), sh.InnerRadius())
	}
	if sh := savedParticleShape(t, app, saved); sh != particles.Annulus(20, 41) {
		t.Fatalf("saved shape = (%q, r=%v, in=%v), want ring 41 with inner 20\n%s", sh.Kind(), sh.Radius(), sh.InnerRadius(), *saved)
	}

	typeParticleNumber(app, "id:particles-shape-inner-radius", "25")
	if got := ed.ParticleEmitter().Shape.InnerRadius(); got != 25 {
		t.Fatalf("inner radius after edit = %v, want 25", got)
	}
	app.Post(func() { ed.Undo() })
	app.Settle()
	if got := ed.ParticleEmitter().Shape.InnerRadius(); got != 20 {
		t.Fatalf("inner radius after Undo = %v, want 20", got)
	}
	app.Post(func() { ed.Redo() })
	app.Settle()
	if got := ed.ParticleEmitter().Shape.InnerRadius(); got != 25 {
		t.Fatalf("inner radius after Redo = %v, want 25", got)
	}

	// The inner radius is held to the radius, from either field.
	typeParticleNumber(app, "id:particles-shape-inner-radius", "99")
	if sh := ed.ParticleEmitter().Shape; sh.InnerRadius() != 41 || sh.Radius() != 41 {
		t.Fatalf("inner radius past the radius = (r=%v, in=%v), want both 41", sh.Radius(), sh.InnerRadius())
	}
	typeParticleNumber(app, "id:particles-shape-radius", "30")
	if sh := ed.ParticleEmitter().Shape; sh != particles.Annulus(30, 30) {
		t.Fatalf("radius below the inner radius = (r=%v, in=%v), want both 30", sh.Radius(), sh.InnerRadius())
	}

	// A circle annulus keeps its kind through a radius edit and a save.
	app.Post(func() {
		if err := ed.SetParticleShape(particles.Circle(30).WithInnerRadius(10)); err != nil {
			t.Errorf("SetParticleShape: %v", err)
		}
	})
	app.Settle()
	typeParticleNumber(app, "id:particles-shape-radius", "35")
	if sh := savedParticleShape(t, app, saved); sh != particles.Circle(35).WithInnerRadius(10) {
		t.Fatalf("saved circle annulus = (%q, r=%v, in=%v), want circle 35 with inner 10\n%s", sh.Kind(), sh.Radius(), sh.InnerRadius(), *saved)
	}
}

// Issue #4566: a line shape had no kind option or length field.
func TestParticlePanelShowsAndEditsLineShape(t *testing.T) {
	ed, app, saved := startParticlePanel(t, lineEmitterYAML)
	if got := allText(app.Find("id:particles-shape-kind")); !strings.Contains(got, "line") {
		t.Fatalf("kind select shows %q for a line shape, want line", got)
	}
	if !app.Exists("id:particles-shape-length") {
		t.Fatal("line shape shows no length field")
	}
	typeParticleNumber(app, "id:particles-shape-length", "80")
	if sh := ed.ParticleEmitter().Shape; sh != particles.Line(80) {
		t.Fatalf("shape after length edit = (%q, len=%v), want line 80", sh.Kind(), sh.Length())
	}
	if sh := savedParticleShape(t, app, saved); sh != particles.Line(80) {
		t.Fatalf("saved shape = (%q, len=%v), want line 80\n%s", sh.Kind(), sh.Length(), *saved)
	}
}

func TestSetParticleShapeValidatesInnerRadiusAndLength(t *testing.T) {
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenParticleEmitterYAML([]byte(annulusEmitterYAML)); err != nil {
		t.Fatal(err)
	}
	nan := float32(math.NaN())
	for name, sh := range map[string]particles.Shape{
		"inner past radius": particles.Circle(10).WithInnerRadius(20),
		"NaN inner radius":  particles.Ring(10).WithInnerRadius(nan),
		"negative length":   particles.Line(-1),
		"NaN length":        particles.Line(nan),
	} {
		if err := ed.SetParticleShape(sh); err == nil {
			t.Errorf("SetParticleShape(%s) = nil, want an error", name)
		}
	}
	if sh := ed.ParticleEmitter().Shape; sh != particles.Annulus(20, 40) {
		t.Fatalf("refused shapes changed the emitter to %+v", sh)
	}
	if err := ed.SetParticleShape(particles.Circle(10).WithInnerRadius(10)); err != nil {
		t.Fatalf("SetParticleShape(inner == radius) = %v", err)
	}
}

// Issue #4566: hot reload restored the old rotation and overwrote the object's z override.
func TestParticleHotReloadKeepsObjectRotationAndZ(t *testing.T) {
	dir := writeEditorProject(t)
	emitterRel := "fx/sparks.particles.yaml"
	emitterAbs := filepath.Join(dir, filepath.FromSlash(emitterRel))
	if err := os.MkdirAll(filepath.Dir(emitterAbs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(emitterAbs, []byte(sampleEmitterYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	atlases := testResolver()
	atlases["fx"] = testParticleAtlas()
	ed, err := editor.New(nil, sceneformat.FSAssets{FS: os.DirFS(dir), Atlases: atlases})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}
	id, err := ed.PlaceParticles("", emitterRel, "fx", 120, 80)
	if err != nil {
		t.Fatalf("PlaceParticles: %v", err)
	}
	if err := ed.SetObjectZ(id, 5); err != nil {
		t.Fatalf("SetObjectZ: %v", err)
	}
	if err := ed.RotateObject(id, 0.5); err != nil {
		t.Fatalf("RotateObject: %v", err)
	}
	if err := ed.OpenParticleEmitterProjectFile(emitterRel); err != nil {
		t.Fatalf("OpenParticleEmitterProjectFile: %v", err)
	}

	near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-5 }
	check := func(when string, wantRot float32) {
		t.Helper()
		bo := ed.Built.Object(id)
		if bo == nil || bo.Emitter == nil {
			t.Fatalf("%s: placed object has no built emitter", when)
		}
		if !near(bo.Emitter.Rotation, wantRot) {
			t.Fatalf("%s: emitter rotation = %v, want object rotation 0.5 + file rotation = %v", when, bo.Emitter.Rotation, wantRot)
		}
		if bo.Emitter.Z != 5 {
			t.Fatalf("%s: emitter Z = %d, want the object's z override 5", when, bo.Emitter.Z)
		}
		if !bo.Sync() {
			t.Fatalf("%s: Sync returned false", when)
		}
		if !near(bo.Emitter.Rotation, wantRot) {
			t.Fatalf("%s: emitter rotation after Sync = %v, want %v", when, bo.Emitter.Rotation, wantRot)
		}
	}
	check("before editing", 0.5)
	if err := ed.SetParticleRotation(1.25); err != nil {
		t.Fatalf("SetParticleRotation: %v", err)
	}
	check("after SetParticleRotation", 1.75)
	if err := ed.SetParticleZ(9); err != nil {
		t.Fatalf("SetParticleZ: %v", err)
	}
	check("after SetParticleZ", 1.75)
	if !ed.Undo() || !ed.Undo() {
		t.Fatal("Undo failed")
	}
	check("after Undo", 0.5)
}

// Issue #4566: with an animated tile in the scene, the tile loop stepped the whole BuiltScene too, so placed emitters ran at double speed and placed effects only animated then.
func TestEditViewportStepsPlacedEmittersOnceWithAnimatedTiles(t *testing.T) {
	dir := t.TempDir()
	files := map[string][]byte{
		"fx/still.particles.yaml": []byte(`version: 1
rate: 0
maxParticles: 4
lifetimeMin: 10s
lifetimeMax: 10s
bursts:
  - time: 0s
    count: 1
`),
		"fx/glow.effect.yaml": []byte(`version: 1
emitters:
  - config:
      rate: 10
      lifetimeMin: 500ms
      lifetimeMax: 500ms
    duration: 10s
`),
	}
	ts, err := tilemap.EncodeTileset(&tilemap.TilesetDoc{
		Version: 1, Name: "water", TileWidth: 16, TileHeight: 16, Image: "art/tiles/water.png", Columns: 4, TileCount: 4,
		Tiles: []tilemap.TileDoc{{ID: 0, Animation: []tilemap.TileFrameDoc{
			{Tile: 0, Duration: 100 * time.Millisecond},
			{Tile: 1, Duration: 100 * time.Millisecond},
		}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	files["tilesets/water.tileset.yaml"] = ts
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	fxLayer := sceneformat.LayerDoc{
		Name:  "fx",
		Space: sceneformat.SpaceWorld,
		Objects: []sceneformat.ObjectDoc{
			{ID: "still", X: 40, Y: 40, Particles: &sceneformat.ParticlesRef{File: "fx/still.particles.yaml"}},
			{ID: "glow", X: 80, Y: 40, Particles: &sceneformat.ParticlesRef{Effect: "fx/glow.effect.yaml"}},
		},
	}
	waterLayer := sceneformat.LayerDoc{
		Name:  "water",
		Space: sceneformat.SpaceWorld,
		Tilemap: &sceneformat.TilemapDoc{
			TileWidth: 16, TileHeight: 16, Width: 1, Height: 1,
			TilesetFile: "tilesets/water.tileset.yaml",
			TileLayers:  []sceneformat.TileLayerDoc{{Name: "surface", Rows: []string{"0"}}},
		},
	}

	for _, tc := range []struct {
		name   string
		layers []sceneformat.LayerDoc
	}{
		{"with animated tiles", []sceneformat.LayerDoc{waterLayer, fxLayer}},
		{"without animated tiles", []sceneformat.LayerDoc{fxLayer}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Name: "Pool", VirtualWidth: 160, VirtualHeight: 90, Layers: tc.layers}
			ed, err := editor.New(doc, sceneformat.FSAssets{FS: os.DirFS(dir)})
			if err != nil {
				t.Fatal(err)
			}
			ed.PlayRate = 60
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return editor.EditorView(cx, ed)
			}, nsgotest.Size(1280, 760))
			app.Settle()

			still, glow := ed.Built.Object("still"), ed.Built.Object("glow")
			if still == nil || still.Emitter == nil || glow == nil || glow.Effect == nil {
				t.Fatalf("scene did not build its emitter and effect: still=%+v glow=%+v", still, glow)
			}
			ageBefore := time.Duration(0)
			if ps := still.Emitter.Particles(); len(ps) > 0 {
				ageBefore = ps[0].Age
			}
			effectBefore := glow.Effect.Elapsed()
			if l := ed.Built.Layer("water"); l != nil && (l.Map == nil || l.Map.Tilesets[0].Animations[0] == nil) {
				t.Fatal("water layer built no animated tile")
			}

			app.Advance(time.Second)

			ps := still.Emitter.Particles()
			if len(ps) != 1 {
				t.Fatalf("still emitter has %d particles, want its one burst particle", len(ps))
			}
			if got := ps[0].Age - ageBefore; got < 900*time.Millisecond || got > 1100*time.Millisecond {
				t.Fatalf("one second advanced the placed emitter by %v, want 1s", got)
			}
			if got := glow.Effect.Elapsed() - effectBefore; got < 900*time.Millisecond || got > 1100*time.Millisecond {
				t.Fatalf("one second advanced the placed effect by %v, want 1s", got)
			}
		})
	}
}

// Issue #4566: size and kind edits rebuilt the shape from scratch, dropping its arc, emitFrom, offset, rotation, and scale, which the panel has no controls for.
func TestParticlePanelSizeEditsKeepShapeSettings(t *testing.T) {
	ed, app, saved := startParticlePanel(t, `version: 1
shape:
  kind: ring
  radius: 40
  innerRadius: 10
  arc: 1.5
  offset: {x: 4, y: -2}
  rotation: 0.5
  scale: {x: 2, y: 1}
rate: 50
`)
	keep := func(sh particles.Shape) particles.Shape {
		return sh.WithOffset(math2d.Vec2{X: 4, Y: -2}).WithRotation(0.5).WithScale(math2d.Vec2{X: 2, Y: 1})
	}
	typeParticleNumber(app, "id:particles-shape-radius", "45")
	if want := keep(particles.Annulus(10, 45).Arc(1.5)); savedParticleShape(t, app, saved) != want {
		t.Fatalf("saved ring after radius edit lost its settings:\n%s", *saved)
	}
	typeParticleNumber(app, "id:particles-shape-inner-radius", "12")
	if want := keep(particles.Annulus(12, 45).Arc(1.5)); ed.ParticleEmitter().Shape != want {
		t.Fatalf("ring after inner radius edit = %+v, want %+v", ed.ParticleEmitter().Shape, want)
	}

	app.Press("id:particles-shape-kind")
	app.Press("role:option rect")
	app.Settle()
	if want := keep(particles.Rect(24, 16)); ed.ParticleEmitter().Shape != want {
		t.Fatalf("rect from ring = %+v, want the default rect with the transform and no arc", ed.ParticleEmitter().Shape)
	}
	app.Post(func() {
		if err := ed.SetParticleShape(keep(particles.Rect(24, 16).Outline())); err != nil {
			t.Errorf("SetParticleShape: %v", err)
		}
	})
	app.Settle()
	typeParticleNumber(app, "id:particles-shape-width", "30")
	typeParticleNumber(app, "id:particles-shape-height", "20")
	if want := keep(particles.Rect(30, 20).Outline()); savedParticleShape(t, app, saved) != want {
		t.Fatalf("saved rect after size edits lost its settings:\n%s", *saved)
	}

	app.Press("id:particles-shape-kind")
	app.Press("role:option line")
	app.Settle()
	typeParticleNumber(app, "id:particles-shape-length", "50")
	if want := keep(particles.Line(50)); savedParticleShape(t, app, saved) != want {
		t.Fatalf("saved line from rect = %+v, want the transform and no emitFrom:\n%s", ed.ParticleEmitter().Shape, *saved)
	}
}

// Issue #4566: the kind select showed nothing for a file whose shape the panel cannot build.
func TestParticlePanelShowsPointsShapeKind(t *testing.T) {
	ed, app, _ := startParticlePanel(t, `version: 1
shape:
  kind: points
  points: [{x: 1, y: 2}, {x: -3, y: 4}]
rate: 50
`)
	if got := allText(app.Find("id:particles-shape-kind")); !strings.Contains(got, "points") {
		t.Fatalf("kind select shows %q for a points shape, want points", got)
	}
	if got := ed.ParticleEmitter().Shape; got.Kind() != "points" || len(got.Points()) != 2 {
		t.Fatalf("opened shape = %+v, want the two points", got)
	}
}
