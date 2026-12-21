package editor

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const editorSparksYAML = "version: 1\nspace: world\nrate: 60\nmaxParticles: 32\nlifetimeMin: 5s\nlifetimeMax: 5s\nframeNames:\n  - torch\n"

func TestStepSceneEmittersAdvancesEffectObjects(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "EffectPreview",
		VirtualWidth:  320,
		VirtualHeight: 180,
		Layers: []sceneformat.LayerDoc{{
			Name:  "fx",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{
				ID:        "blast",
				Name:      "Blast",
				X:         100,
				Y:         60,
				Particles: &sceneformat.ParticlesRef{Effect: "fx/blast.effect.yaml", Atlas: "actors"},
			}},
		}},
	}
	resolver := sceneformat.FSAssets{
		FS: fstest.MapFS{
			"fx/sparks.particles.yaml": {Data: []byte(editorSparksYAML)},
			"fx/blast.effect.yaml":     {Data: []byte("version: 1\nemitters:\n  - file: fx/sparks.particles.yaml\n")},
		},
		Atlases: DemoAtlasMap(),
	}
	ed, err := New(doc, resolver)
	if err != nil {
		t.Fatal(err)
	}
	bo := ed.Built.Object("blast")
	if bo == nil || bo.Effect == nil {
		t.Fatalf("built object has no effect player: %+v", bo)
	}
	if !ed.sceneHasBuiltEmitters() {
		t.Fatal("a scene with an effect object reports no built emitters, so the edit viewport never steps it")
	}
	if bo.Effect.TotalCount() != 0 {
		t.Fatalf("effect has %d particles before stepping", bo.Effect.TotalCount())
	}
	ed.StepSceneEmitters(100 * time.Millisecond)
	if bo.Effect.TotalCount() == 0 {
		t.Fatal("StepSceneEmitters did not advance the effect object")
	}

	ed.SetCanvasSize(320, 180)
	ed.SetView2D(View2D{X: 160, Y: 90, Zoom: 1})
	var d core.Drawing
	ed.drawEditScene(&d, ed.Built, core.Size{Width: 320, Height: 180})
	if len(d.Vertices) == 0 {
		t.Fatal("drawEditScene drew nothing for a layer holding only an effect object")
	}
	ed.SetObjectHidden("blast", true)
	var hidden core.Drawing
	ed.drawEditScene(&hidden, ed.Built, core.Size{Width: 320, Height: 180})
	if len(hidden.Vertices) != 0 {
		t.Fatalf("a hidden effect object drew %d vertices", len(hidden.Vertices))
	}
	ed.SetObjectHidden("blast", false)

	reloaded, err := particles.UnmarshalConfigYAML([]byte("version: 1\nspace: world\nrate: 7\nmaxParticles: 32\nlifetimeMin: 5s\nlifetimeMax: 5s\nx: 12\nframeNames:\n  - torch\n"))
	if err != nil {
		t.Fatal(err)
	}
	count := bo.Effect.TotalCount()
	ed.hotReloadSceneEmitters("fx/sparks.particles.yaml", reloaded)
	em := bo.Effect.Emitters()[0]
	if em.Rate != 7 || em.X != 112 || em.Y != 60 || bo.Effect.TotalCount() != count {
		t.Fatalf("hot-reloaded effect emitter rate %v at (%v, %v) with %d particles, want rate 7 at (112, 60) keeping %d", em.Rate, em.X, em.Y, bo.Effect.TotalCount(), count)
	}
}

func TestStepTileAnimationsDoesNotStepEmitters(t *testing.T) {
	dir := t.TempDir()
	tsRel := "tilesets/water.tileset.yaml"
	ts, err := tilemap.EncodeTileset(&tilemap.TilesetDoc{
		Version:    1,
		Name:       "water",
		TileWidth:  16,
		TileHeight: 16,
		Image:      "art/tiles/water.png",
		Columns:    4,
		TileCount:  4,
		Tiles: []tilemap.TileDoc{{
			ID: 0,
			Animation: []tilemap.TileFrameDoc{
				{Tile: 0, Duration: 80 * time.Millisecond},
				{Tile: 1, Duration: 80 * time.Millisecond},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		tsRel:                      ts,
		"fx/sparks.particles.yaml": []byte(editorSparksYAML),
	}
	for rel, data := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "AnimatedTilesAndSparks",
		VirtualWidth:  160,
		VirtualHeight: 96,
		Layers: []sceneformat.LayerDoc{{
			Name:  "ground",
			Space: sceneformat.SpaceWorld,
			Tilemap: &sceneformat.TilemapDoc{
				TileWidth:   16,
				TileHeight:  16,
				Width:       2,
				Height:      1,
				TilesetFile: tsRel,
				Data:        []int{1, 0},
			},
			Objects: []sceneformat.ObjectDoc{{
				ID:        "sparks",
				X:         40,
				Y:         40,
				Particles: &sceneformat.ParticlesRef{File: "fx/sparks.particles.yaml", Atlas: "actors"},
			}},
		}},
	}
	ed, err := New(doc, &sceneformat.FSAssets{FS: os.DirFS(dir), Atlases: DemoAtlasMap()})
	if err != nil {
		t.Fatal(err)
	}
	if !ed.hasAnimatedTiles() {
		t.Fatal("scene has no animated tiles")
	}
	em := ed.Built.Object("sparks").Emitter
	const tick = 50 * time.Millisecond
	ed.StepSceneEmitters(tick)
	if em.Count() == 0 {
		t.Fatal("emitter did not emit")
	}
	oldest := em.Particles()[0].Age
	animRev := ed.TileAnimRevision()
	ed.StepTileAnimations(tick)
	if ed.TileAnimRevision() == animRev {
		t.Fatal("StepTileAnimations did not advance the animated tiles")
	}
	if got := em.Particles()[0].Age; got != oldest {
		t.Fatalf("StepTileAnimations stepped the placed emitter: oldest particle age %v, want %v", got, oldest)
	}
	ed.StepSceneEmitters(tick)
	if got := em.Particles()[0].Age; got != oldest+tick {
		t.Fatalf("oldest particle age %v after one more emitter tick, want %v", got, oldest+tick)
	}
}
