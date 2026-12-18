package main

import (
	"image"
	"image/color"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

// The player's frames are drawn by code, so the template loads no sprite sheet; the tiles are tilesets/terrain.png, which the area scenes' tileset names. Replace newPlayerAtlas with sprite.LoadAtlas when you add art.

// artTile is the size in pixels of a player frame.
const artTile = 16

var (
	colWoodDark  = color.RGBA{0x8a, 0x5a, 0x32, 0xff}
	colCloak     = color.RGBA{0x7c, 0x5c, 0xd6, 0xff}
	colCloakDark = color.RGBA{0x52, 0x3a, 0x9e, 0xff}
	colFace      = color.RGBA{0xff, 0xe0, 0xbd, 0xff}
	colEye       = color.RGBA{0x1d, 0x1b, 0x2e, 0xff}
	colGlow      = color.RGBA{0xff, 0xd1, 0x4d, 0xff}
)

// newPlayerAtlas draws the player's frames, a small lantern bearer in a violet cloak, and the run cycle that plays while it moves on the ground.
func newPlayerAtlas() *sprite.Atlas {
	names := []string{"stand", "run1", "run2", "jump", "dash"}
	img := image.NewRGBA(image.Rect(0, 0, artTile*len(names), artTile))
	frames := make(map[string]sprite.Frame, len(names))
	for i, name := range names {
		drawPlayerFrame(img, i*artTile, i)
		frames[name] = sprite.Frame{Name: name, X: float32(i * artTile), W: artTile, H: artTile, Width: artTile, Height: artTile, PivotX: artTile / 2, PivotY: artTile}
	}
	step := 120 * time.Millisecond
	return &sprite.Atlas{
		Image:  core.ImageSource{Pixels: img},
		Frames: frames,
		Animations: map[string]sprite.Animation{
			"run": {Loop: true, Frames: []sprite.AnimationFrame{
				{Frame: frames["run1"], Duration: step},
				{Frame: frames["stand"], Duration: step},
				{Frame: frames["run2"], Duration: step},
				{Frame: frames["stand"], Duration: step},
			}},
		},
	}
}

// drawPlayerFrame draws pose 0 (standing), 1 and 2 (striding), 3 (in the air) or 4 (dashing, leaning forward with the cloak streaming behind) at x offset ox, facing right.
func drawPlayerFrame(img *image.RGBA, ox, pose int) {
	set := func(x, y int, c color.RGBA) { img.SetRGBA(ox+x, y, c) }
	// Hood and face.
	for y := 3; y < 9; y++ {
		for x := 4; x < 12; x++ {
			set(x, y, colCloak)
		}
	}
	for y := 5; y < 9; y++ {
		for x := 6; x < 11; x++ {
			set(x, y, colFace)
		}
	}
	set(9, 6, colEye)
	// Cloak.
	for y := 9; y < 14; y++ {
		for x := 4 - (y-9)/3; x < 12+(y-9)/3; x++ {
			c := colCloak
			if x < 6 {
				c = colCloakDark
			}
			set(x, y, c)
		}
	}
	// Feet.
	feet := [5][2]int{{5, 9}, {4, 10}, {6, 8}, {5, 10}, {3, 8}}[pose]
	footY := 15
	if pose >= 3 {
		footY = 14
	}
	for _, x := range feet {
		set(x, footY, colEye)
		set(x+1, footY, colEye)
		set(x, footY-1, colCloakDark)
	}
	if pose == 4 {
		// The cloak streams out behind a dash.
		for y := 9; y < 13; y++ {
			for x := 0; x < 4; x++ {
				set(x, y, colCloakDark)
			}
		}
	}
	// The lantern, held out in front.
	ly := 9
	if pose >= 3 {
		ly = 7
	}
	for y := ly; y < ly+3; y++ {
		for x := 12; x < 15; x++ {
			set(x, y, colGlow)
		}
	}
	set(13, ly-1, colWoodDark)
}
