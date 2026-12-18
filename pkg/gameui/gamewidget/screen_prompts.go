package gamewidget

import "github.com/nsgo-dev/nsgo-game/pkg/input"

// screenPrompt renders a binding using a sprite when available and the prompt's
// readable label otherwise. The enclosing screen refreshes it before layout.
type screenPrompt struct {
	action   string
	labelKey string
	caption  string
	icon     *SpriteRow
	text     *Label
}

func (p *screenPrompt) refresh(opts ScreenBuildOptions, tracker *input.DeviceTracker) {
	prompt := opts.Prompts.PromptForBindings(p.action, opts.Actions, tracker)
	p.icon.Hidden = true
	if prompt.Icon != "" && opts.PromptSprites != nil {
		img, src, ok := opts.PromptSprites(prompt.Icon)
		if ok {
			p.icon.Image, p.icon.Src, p.icon.HasImage = img, src, true
			p.icon.Hidden = false
		}
	}
	text := p.caption
	if p.icon.Hidden {
		binding := prompt.Label
		if binding == "" {
			binding = prompt.Glyph
		}
		switch {
		case text == "":
			text = binding
		case binding != "" && binding != text && binding != p.action:
			text = binding + " " + text
		}
	}
	p.text.Text = text
	p.text.Hidden = text == ""
}
