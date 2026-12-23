package sceneformat_test

import (
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

func TestEffectSlotsInterleaveWithSpritesByZ(t *testing.T) {
	// Effect has slot 0 at z: 10 (red) and slot 1 at z: 0 (blue).
	// Scene has a sprite at z: 5 (green).
	// Draw order must be: blue (z=0) -> green sprite (z=5) -> red (z=10).
	const effectYAML = `version: 1
emitters:
  - config:
      z: 10
      bursts:
        - time: 0s
          count: 1
      lifetimeMin: 1s
      lifetimeMax: 1s
      colorCurve:
        - {t: 0, color: "#ff0000"}
      frameNames: [dot]
      seed: 1
  - config:
      z: 0
      bursts:
        - time: 0s
          count: 1
      lifetimeMin: 1s
      lifetimeMax: 1s
      colorCurve:
        - {t: 0, color: "#0000ff"}
      frameNames: [dot]
      seed: 2
`
	fsys := fstest.MapFS{
		"fx/layered.effect.yaml": {Data: []byte(effectYAML)},
	}
	atlases := sceneformat.AtlasMap{
		"atlas": &sprite.Atlas{
			Image: core.ImageSource{URI: "atlas.png"},
			Frames: map[string]sprite.Frame{
				"dot": {Name: "dot", W: 8, H: 8, Width: 8, Height: 8},
			},
		},
	}

	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Effect Interleave",
		VirtualWidth:  100,
		VirtualHeight: 100,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "fx",
					X:  50,
					Y:  50,
					Particles: &sceneformat.ParticlesRef{
						Effect: "fx/layered.effect.yaml",
						Atlas:  "atlas",
					},
				},
				{
					ID:     "mid_sprite",
					X:      50,
					Y:      50,
					Z:      5,
					Sprite: &sceneformat.SpriteRef{Atlas: "atlas", Frame: "dot"},
					Tint:   "#00ff00",
				},
			},
		}},
	}

	built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys, Atlases: atlases})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Update(16 * time.Millisecond)

	d := &core.Drawing{}
	built.Draw(d)

	var order []string
	blue := core.Color(0x0000ffff)
	red := core.Color(0xff0000ff)
	for i := range d.Ops {
		op := &d.Ops[i]
		switch op.Kind {
		case core.DrawVertices:
			verts := d.MeshVertices(op)
			if len(verts) >= 6 {
				switch verts[0].Color {
				case blue:
					order = append(order, "blue(z=0)")
				case red:
					order = append(order, "red(z=10)")
				default:
					order = append(order, "sprite(z=5)")
				}
			}
		case core.DrawImage:
			order = append(order, "sprite(z=5)")
		}
	}
	want := []string{"blue(z=0)", "sprite(z=5)", "red(z=10)"}
	if len(order) != len(want) || order[0] != want[0] || order[1] != want[1] || order[2] != want[2] {
		t.Fatalf("scene draw order = %v, want %v", order, want)
	}
}

func TestEffectSlotsInterleaveWithSpritesByZOnYSortLayer(t *testing.T) {
	const effectYAML = `version: 1
emitters:
  - config:
      z: 10
      bursts:
        - time: 0s
          count: 1
      lifetimeMin: 1s
      lifetimeMax: 1s
      colorCurve:
        - {t: 0, color: "#ff0000"}
      frameNames: [dot]
      seed: 1
  - config:
      z: 0
      bursts:
        - time: 0s
          count: 1
      lifetimeMin: 1s
      lifetimeMax: 1s
      colorCurve:
        - {t: 0, color: "#0000ff"}
      frameNames: [dot]
      seed: 2
`
	fsys := fstest.MapFS{
		"fx/layered.effect.yaml": {Data: []byte(effectYAML)},
	}
	atlases := sceneformat.AtlasMap{
		"atlas": &sprite.Atlas{
			Image: core.ImageSource{URI: "atlas.png"},
			Frames: map[string]sprite.Frame{
				"dot": {Name: "dot", W: 8, H: 8, Width: 8, Height: 8},
			},
		},
	}

	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Effect Interleave YSort",
		VirtualWidth:  100,
		VirtualHeight: 100,
		Layers: []sceneformat.LayerDoc{{
			Name:  "main",
			YSort: true,
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "fx",
					X:  50,
					Y:  50,
					Particles: &sceneformat.ParticlesRef{
						Effect: "fx/layered.effect.yaml",
						Atlas:  "atlas",
					},
				},
				{
					ID:     "mid_sprite",
					X:      50,
					Y:      10, // smaller Y than fx, so only Z puts it between slot z=0 and slot z=10
					Z:      5,
					Sprite: &sceneformat.SpriteRef{Atlas: "atlas", Frame: "dot"},
					Tint:   "#00ff00",
				},
			},
		}},
	}

	built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fsys, Atlases: atlases})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Update(16 * time.Millisecond)

	d := &core.Drawing{}
	built.Draw(d)

	var order []string
	blue := core.Color(0x0000ffff)
	red := core.Color(0xff0000ff)
	for i := range d.Ops {
		op := &d.Ops[i]
		switch op.Kind {
		case core.DrawVertices:
			verts := d.MeshVertices(op)
			if len(verts) >= 6 {
				switch verts[0].Color {
				case blue:
					order = append(order, "blue(z=0)")
				case red:
					order = append(order, "red(z=10)")
				default:
					order = append(order, "sprite(z=5)")
				}
			}
		case core.DrawImage:
			order = append(order, "sprite(z=5)")
		}
	}
	want := []string{"blue(z=0)", "sprite(z=5)", "red(z=10)"}
	if len(order) != len(want) || order[0] != want[0] || order[1] != want[1] || order[2] != want[2] {
		t.Fatalf("YSort layer draw order = %v, want %v", order, want)
	}
}
