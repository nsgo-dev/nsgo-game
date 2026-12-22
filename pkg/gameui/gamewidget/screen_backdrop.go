package gamewidget

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

// ScreenBackdropDoc declares a real-time backdrop blur and frosted-glass surface on a *.screen.yaml node.
type ScreenBackdropDoc struct {
	// BlurRadius is the Gaussian backdrop blur radius in virtual points (>= 0).
	BlurRadius float32 `yaml:"blurRadius,omitempty" schema:"minimum=0"`
	// Saturation scales backdrop color saturation (0 or 1 leaves saturation unchanged; positive values scale saturation).
	Saturation float32 `yaml:"saturation,omitempty" schema:"minimum=0"`
	// Tint is an optional CSS color string parsed with core.ParseColor overlaid on the blurred backdrop and used as the fallback fill when blur is unavailable.
	Tint string `yaml:"tint,omitempty"`
	// Material selects the Apple system backdrop material: ultra_thin (default), thin, regular, thick, or chrome.
	Material string `yaml:"material,omitempty" schema:"enum=ultra_thin|thin|regular|thick|chrome"`
	// GlassEffect enables native glass styling on supported platforms (keeping blurRadius as fallback).
	GlassEffect bool `yaml:"glassEffect,omitempty"`
}

func nodeSupportsBackdrop(t ScreenNodeType) bool {
	switch t {
	case NodeContainer, NodeVBox, NodeHBox, NodeGrid, NodeFlow, NodeAspectBox, NodeScroll, NodeTabs, NodeSplitContainer, NodeButton, NodeColorButton, NodeSpinBox, NodeColorRect:
		return true
	default:
		return false
	}
}

func validateScreenBackdrop(nodeID string, b *ScreenBackdropDoc, fieldPath func(...any) string) error {
	if b == nil {
		return nil
	}
	if !isNonNegFinite32(b.BlurRadius) {
		return loaderr.Errorf(fieldPath("backdrop", "blurRadius"), "set backdrop.blurRadius to a non-negative number", "gameui: node %q backdrop blurRadius must be non-negative, got %v", nodeID, b.BlurRadius)
	}
	if !isNonNegFinite32(b.Saturation) {
		return loaderr.Errorf(fieldPath("backdrop", "saturation"), "set backdrop.saturation to a non-negative number (0 or 1 leaves saturation unchanged)", "gameui: node %q backdrop saturation must be non-negative, got %v", nodeID, b.Saturation)
	}
	var tint core.Color
	if b.Tint != "" {
		c, err := csscolor.Parse(b.Tint)
		if err != nil {
			return loaderr.Errorf(fieldPath("backdrop", "tint"), "write backdrop.tint as a CSS color such as rgba(15,23,42,0.55) or #0f172a88", "gameui: node %q backdrop has invalid tint %q: %v", nodeID, b.Tint, err)
		}
		tint = c
	}
	var mat core.BackdropMaterial
	if b.Material != "" {
		m, ok := ParseBackdropMaterial(b.Material)
		if !ok {
			return loaderr.Errorf(fieldPath("backdrop", "material"), "use one of ultra_thin, thin, regular, thick, or chrome", "gameui: node %q backdrop has unknown material %q", nodeID, b.Material)
		}
		mat = m
	}
	eff := BackdropEffect{
		BlurRadius:  b.BlurRadius,
		Saturation:  b.Saturation,
		Tint:        tint,
		Material:    mat,
		GlassEffect: b.GlassEffect,
	}
	if !eff.Active() {
		return loaderr.Errorf(fieldPath("backdrop"), "set at least one effective property (blurRadius > 0, saturation != 1, visible tint, material other than ultra_thin, or glassEffect: true), or remove backdrop", "gameui: node %q backdrop must configure at least one active effect property", nodeID)
	}
	return nil
}

func cloneScreenBackdrop(b *ScreenBackdropDoc) *ScreenBackdropDoc {
	if b == nil {
		return nil
	}
	cp := *b
	return &cp
}

func canonicalizeScreenBackdrop(b *ScreenBackdropDoc) *ScreenBackdropDoc {
	return cloneScreenBackdrop(b)
}

func buildScreenBackdrop(nodeID string, doc *ScreenBackdropDoc) (*BackdropEffect, error) {
	if doc == nil {
		return nil, nil
	}
	eff := &BackdropEffect{
		BlurRadius:  doc.BlurRadius,
		Saturation:  doc.Saturation,
		GlassEffect: doc.GlassEffect,
	}
	if doc.Tint != "" {
		c, err := csscolor.Parse(doc.Tint)
		if err != nil {
			return nil, fmt.Errorf("gameui: node %q backdrop tint: %w", nodeID, err)
		}
		eff.Tint = c
	}
	if doc.Material != "" {
		if m, ok := ParseBackdropMaterial(doc.Material); ok {
			eff.Material = m
		}
	}
	return eff, nil
}

func setWidgetBackdrop(w Widget, eff *BackdropEffect) {
	switch v := w.(type) {
	case *Panel:
		v.Backdrop = eff
	case *VBox:
		v.Backdrop = eff
	case *HBox:
		v.Backdrop = eff
	case *Grid:
		v.Backdrop = eff
	case *Flow:
		v.Backdrop = eff
	case *AspectBox:
		v.Backdrop = eff
	case *Scroll:
		v.Backdrop = eff
	case *Tabs:
		v.Backdrop = eff
	case *Button:
		v.Backdrop = eff
	case *ColorRect:
		v.Backdrop = eff
	case *ScreenCanvas:
		v.Backdrop = eff
	case *SplitContainer:
		v.Backdrop = eff
	case *Tree:
		v.Backdrop = eff
	case *SpinBox:
		v.Backdrop = eff
	case *ColorPicker:
		v.Backdrop = eff
	case *ColorButton:
		v.Backdrop = eff
	}
}
