package animclip

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
)

var screenProperties = []Property{
	{Name: "x", Kind: KindFloat, Doc: "Horizontal transform offset in virtual points."},
	{Name: "y", Kind: KindFloat, Doc: "Vertical transform offset in virtual points."},
	{Name: "scaleX", Kind: KindFloat, Doc: "Horizontal scale about the node's pivot; negative mirrors."},
	{Name: "scaleY", Kind: KindFloat, Doc: "Vertical scale about the node's pivot; negative mirrors."},
	{Name: "rotation", Kind: KindFloat, Doc: "Clockwise rotation in radians about the node's pivot."},
	{Name: "alpha", Kind: KindFloat, Min: ptr(0), Max: ptr(1), Doc: "Opacity from 0 to 1."},
	{Name: "visible", Kind: KindBool, Doc: "Whether the node is visible (1) or hidden (0)."},
}

// ScreenProperties returns the gameui screen node properties an animation clip can key:
// x, y, scaleX, scaleY, rotation, alpha, and visible.
func ScreenProperties() []Property {
	out := make([]Property, len(screenProperties))
	for i, p := range screenProperties {
		out[i] = cloneProperty(p)
	}
	return out
}

// BindScreen returns a Binder that drives nodes in screen by node ID.
// Every track must name a canvas node ID present in screen and a property from ScreenProperties.
func BindScreen(screen *gamewidget.BuiltScreen) Binder {
	return func(target string, p Property) (func(float64), error) {
		if screen == nil {
			return nil, errors.New("nil screen")
		}
		if target == "" {
			return nil, errors.New("screen track requires a target node id")
		}
		w := screen.Widget(target)
		if w == nil {
			return nil, fmt.Errorf("screen has no node %q", target)
		}
		if p.Name == "visible" {
			return func(v float64) {
				screen.SetHidden(target, v < 0.5)
			}, nil
		}
		tr := gamewidget.WidgetTransform(w)
		if tr == nil {
			return nil, fmt.Errorf("screen node %q does not support transforms", target)
		}
		switch p.Name {
		case "x":
			return func(v float64) { tr.X = float32(v) }, nil
		case "y":
			return func(v float64) { tr.Y = float32(v) }, nil
		case "scaleX":
			return func(v float64) { tr.SetScaleX(float32(v)) }, nil
		case "scaleY":
			return func(v float64) { tr.SetScaleY(float32(v)) }, nil
		case "rotation":
			return func(v float64) { tr.Rotation = float32(v) }, nil
		case "alpha":
			return func(v float64) { tr.SetAlpha(float32(v)) }, nil
		default:
			return nil, fmt.Errorf("unsupported screen property %q", p.Name)
		}
	}
}

// ScreenAnimations returns a loader callback for gameui.ScreenBuildOptions.Animations that resolves
// *.animation.yaml clips from clips (such as a *resource.Library or animclip.ClipMap) and binds
// them to the screen with ScreenProperties and BindScreen.
func ScreenAnimations(clips ClipResolver) func(screen *gamewidget.BuiltScreen, name, path string) (gamewidget.ScreenClip, error) {
	props := ScreenProperties()
	return func(screen *gamewidget.BuiltScreen, _, path string) (gamewidget.ScreenClip, error) {
		if clips == nil {
			return nil, errors.New("animclip: nil clip resolver")
		}
		clip, err := clips.Animation(path)
		if err != nil {
			return nil, err
		}
		return NewPlayerProps(clip, props, BindScreen(screen))
	}
}

// BindScreenAnimations loads every clip declared in screen.Doc.Animations from clips, validates
// and binds each against ScreenProperties and BindScreen, and registers them on screen so
// screen.Play(name) plays them and delivers clip events to screen.OnEvent.
func BindScreenAnimations(screen *gamewidget.BuiltScreen, clips ClipResolver) error {
	if screen == nil || screen.Doc == nil {
		return errors.New("animclip: nil screen")
	}
	if len(screen.Doc.Animations) == 0 {
		return nil
	}
	loader := ScreenAnimations(clips)
	for _, name := range slices.Sorted(maps.Keys(screen.Doc.Animations)) {
		path := screen.Doc.Animations[name]
		player, err := loader(screen, name, path)
		if err != nil {
			return fmt.Errorf("animclip: screen animation %q (%s): %w", name, path, err)
		}
		screen.SetAnimation(name, player)
	}
	return nil
}
