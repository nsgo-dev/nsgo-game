package uiassets

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/nsgo-dev/game/pkg/animclip"
	"github.com/nsgo-dev/game/pkg/gameui"
)

// BindScreen returns an animclip.Binder that drives nodes in screen by node ID.
// Every track must name a canvas node ID present in screen and a property from animclip.ScreenProperties.
func BindScreen(screen *gameui.BuiltScreen) animclip.Binder {
	return func(target string, p animclip.Property) (func(float64), error) {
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
		tr := gameui.WidgetTransform(w)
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
// them to the screen with animclip.ScreenProperties and BindScreen.
func ScreenAnimations(clips animclip.ClipResolver) func(screen *gameui.BuiltScreen, name, path string) (gameui.ScreenClip, error) {
	props := animclip.ScreenProperties()
	return func(screen *gameui.BuiltScreen, _, path string) (gameui.ScreenClip, error) {
		if clips == nil {
			return nil, errors.New("uiassets: nil clip resolver")
		}
		clip, err := clips.Animation(path)
		if err != nil {
			return nil, err
		}
		return animclip.NewPlayerProps(clip, props, BindScreen(screen))
	}
}

// BindScreenAnimations loads every clip declared in screen.Doc.Animations from clips, validates
// and binds each against animclip.ScreenProperties and BindScreen, and registers them on screen so
// screen.Play(name) plays them and delivers clip events to screen.OnEvent.
func BindScreenAnimations(screen *gameui.BuiltScreen, clips animclip.ClipResolver) error {
	if screen == nil || screen.Doc == nil {
		return errors.New("uiassets: nil screen")
	}
	if len(screen.Doc.Animations) == 0 {
		return nil
	}
	loader := ScreenAnimations(clips)
	for _, name := range slices.Sorted(maps.Keys(screen.Doc.Animations)) {
		path := screen.Doc.Animations[name]
		player, err := loader(screen, name, path)
		if err != nil {
			return fmt.Errorf("uiassets: screen animation %q (%s): %w", name, path, err)
		}
		screen.SetAnimation(name, player)
	}
	return nil
}
