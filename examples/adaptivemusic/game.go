package main

import (
	"embed"
	"fmt"
	"io/fs"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"
)

// VirtualWidth and VirtualHeight define the scene's default window dimensions.
const (
	VirtualWidth  = 720
	VirtualHeight = 420
)

//go:embed music
var musicFS embed.FS

// Controller owns the adaptive music player, mixer, game loop, and reactive view state.
type Controller struct {
	Mixer      *sound.Mixer
	Music      *sound.InteractiveMusic
	Piece      *resource.Music
	Loop       *gameloop.Loop
	LeadActive bool

	beatCount int
	barCount  int
	beatPulse float64

	frame  *core.Signal[uint64]
	status *core.Signal[string]
}

// Root is the NSGo root view for the adaptive music example.
func Root(cx *core.Scope) core.Node {
	_, node := NewView(cx)
	return node
}

// NewView loads music/level1.music.yaml, starts adaptive exploration music, and wires controls.
func NewView(cx *core.Scope) (*Controller, core.Node) {
	return newViewWithOptions(cx, sound.InteractiveOptions{
		ResolveSource: func(p string) audio.Source {
			data, err := fs.ReadFile(musicFS, p)
			if err != nil {
				return audio.Source{URI: "asset:" + p}
			}
			return audio.Source{Data: data}
		},
	})
}

func newViewWithOptions(cx *core.Scope, opts sound.InteractiveOptions) (*Controller, core.Node) {
	lib := resource.NewLibrary(musicFS)
	piece, err := lib.Music("music/level1.music.yaml")
	if err != nil {
		panic(fmt.Sprintf("load music/level1.music.yaml: %v", err))
	}

	mixer := sound.NewMixer(cx, "adaptivemusic")
	im := mixer.InteractiveWith("music", piece, opts)

	c := &Controller{
		Mixer:      mixer,
		Music:      im,
		Piece:      piece,
		LeadActive: true,
		frame:      core.NewSignal(cx, uint64(0)),
		status:     core.NewSignal(cx, ""),
	}

	im.OnBeat(func(beat int) {
		c.beatCount = beat
		c.beatPulse = 1.0
		c.syncStatus()
	})
	im.OnBar(func(bar int) {
		c.barCount = bar
		c.syncStatus()
	})

	_ = im.Play("explore")

	c.Loop = &gameloop.Loop{
		Rate:    60,
		OnPause: mixer.SetPaused,
		Update: func(dt time.Duration) {
			c.beatPulse = max(0, c.beatPulse-dt.Seconds()*3.5)
		},
		Draw: func(float64) {
			c.frame.Set(c.frame.GetUntracked() + 1)
			c.syncStatus()
		},
	}
	c.Loop.Run(cx)
	c.syncStatus()

	keyOpts := core.KeyOptions{When: core.KeyAlways}
	cx.OnKeyWith("space", keyOpts, func() {
		mixer.Unblock()
		c.ToggleCombat()
	})
	cx.OnKeyWith("c", keyOpts, func() {
		mixer.Unblock()
		c.EnterCombat()
	})
	cx.OnKeyWith("e", keyOpts, func() {
		mixer.Unblock()
		c.EnterExplore()
	})
	cx.OnKeyWith("l", keyOpts, func() {
		mixer.Unblock()
		c.ToggleLeadStem()
	})

	return c, c.view(cx)
}

// ToggleCombat switches between exploration and combat on the next bar.
func (c *Controller) ToggleCombat() {
	cur := c.Music.CurrentClip()
	pend := c.Music.PendingClip()
	if pend == "combat" || (pend == "" && (cur == "combat" || cur == "sting")) {
		c.EnterExplore()
		return
	}
	c.EnterCombat()
}

// EnterCombat queues a bar-synced transition into combat (via the stinger).
func (c *Controller) EnterCombat() {
	_ = c.Music.SwitchTo("combat")
	c.syncStatus()
}

// EnterExplore queues a bar-synced crossfade back into exploration.
func (c *Controller) EnterExplore() {
	_ = c.Music.SwitchTo("explore")
	c.syncStatus()
}

// ToggleLeadStem fades the combat lead stem smoothly in or out over 400ms.
func (c *Controller) ToggleLeadStem() {
	c.LeadActive = !c.LeadActive
	target := float32(0)
	if c.LeadActive {
		target = 1
	}
	c.Music.FadeStemVolume("combat", 1, target, 400*time.Millisecond)
	c.syncStatus()
}

func (c *Controller) syncStatus() {
	cur := c.Music.CurrentClip()
	pend := c.Music.PendingClip()
	lead := "ON"
	if !c.LeadActive {
		lead = "MUTED"
	}
	next := fmt.Sprintf("CLIP: %s", cur)
	if pend != "" {
		next += fmt.Sprintf(" -> %s (next bar)", pend)
	}
	next += fmt.Sprintf(" | BAR %d BEAT %d | LEAD STEM: %s", c.barCount+1, (c.beatCount%c.Piece.BeatsPerBar)+1, lead)
	if next != c.status.GetUntracked() {
		c.status.Set(next)
	}
}

func (c *Controller) drawScene(d *core.Drawing, size core.Size) {
	w, h := float32(size.Width), float32(size.Height)
	cur := c.Music.CurrentClip()
	bg := core.RGB(0x0B1F2A)
	accent := core.RGB(0x38BDF8)
	switch cur {
	case "combat":
		bg = core.RGB(0x2A0B14)
		accent = core.RGB(0xF43F5E)
	case "sting":
		bg = core.RGB(0x2B1D0A)
		accent = core.RGB(0xF59E0B)
	}
	d.SetFillColor(bg).FillRect(0, 0, w, h)

	// Draw 4 beat indicators across the center of the scene.
	per := max(1, c.Piece.BeatsPerBar)
	activeBeat := c.beatCount % per
	spacing := float32(64)
	startX := w/2 - spacing*float32(per-1)/2
	cy := h * 0.52
	for i := range per {
		cx := startX + float32(i)*spacing
		r := float32(16)
		col := core.RGBA(0xFFFFFF, 0.18)
		if i == activeBeat {
			r += float32(8 * c.beatPulse)
			col = accent
		}
		d.SetFillColor(col).BeginPath().Arc(cx, cy, r, 0, 2*math.Pi, false).Fill()
	}

	// Draw lead stem bar meter below the beat indicators.
	leadVol := c.Music.StemVolume("combat", 1)
	barW, barH := float32(180), float32(12)
	bx, by := w/2-barW/2, cy+52
	d.SetFillColor(core.RGBA(0xFFFFFF, 0.15)).FillRect(bx, by, barW, barH)
	fillW := float32(math.Round(float64(barW * leadVol)))
	if fillW > 0 {
		d.SetFillColor(accent).FillRect(bx, by, fillW, barH)
	}
}

func (c *Controller) view(cx *core.Scope) core.Node {
	return core.View{
		TestID: "adaptivemusic-root",
		Style: core.Style{
			Width:      core.Pct(100),
			Height:     core.Pct(100),
			Background: core.RGB(0x0B1F2A),
			Overflow:   core.Hidden,
		},
		Children: []core.Node{
			core.Canvas{
				TestID: "adaptivemusic-canvas",
				Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = c.frame.Get()
					c.drawScene(d, size)
				},
			},
			core.View{
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{
					Position:     core.Absolute,
					Top:          core.Pt(16),
					Left:         core.Pt(16),
					Padding:      core.Edges{Top: 8, Right: 12, Bottom: 8, Left: 12},
					Background:   core.RGBA(0x020617, 0.82),
					CornerRadius: 6,
				},
				Children: []core.Node{
					core.Text{
						TestID:      "adaptivemusic-status",
						ContentFunc: c.status.Get,
						Style: core.Style{
							FontFamily:  core.FontMonospace,
							FontVariant: core.FontTabularNums,
							Color:       core.RGB(0xF8FAFC),
							FontSize:    13,
						},
					},
					core.Text{
						Content: "Space/C: Combat (next bar via sting)  •  E: Explore  •  L: Fade Lead Stem",
						Style: core.Style{
							Color:    core.RGB(0x94A3B8),
							FontSize: 11,
						},
					},
				},
			},
		},
	}
}
