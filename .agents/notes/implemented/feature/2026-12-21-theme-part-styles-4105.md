# Agent Note: Theme style boxes for widget parts

Status: implemented

## Problem

A theme style gave each widget type one style box per state, which drew only the widget's frame. A slider's track, fill and thumb, a toggle's switch track, knob and check mark, a progress bar's fill and a scroll container's scrollbar were drawn from theme colors alone, so a skinned UI kit (Godot's `grabber`, `slider`, `fill`, `checked` and `scroll` items, Unity UI sprites, kiln's `kiln uikit` output) could not give them art from a theme file (#4105).

## Decision

- **Model**: `gamewidget.WidgetStyle.Parts` maps a part name to a `PartStyle`, a `*StyleBox` per `Normal`, `Hover`, `Pressed` and `Disabled` state. `StyleParts(type)` lists the names each type draws: `track`, `fill` and `thumb` for `slider`; `track`, `knob` and `check` for `toggle`; `fill` for `progress_bar`; `track` and `thumb` for the new `scrollbar` style type.
- **Resolution**: `Theme.partBox` searches states in the order `widgetStyle` does (the shared `styleStates`) and, within a state, the variation before its bases, so a variation that sets one part inherits the others and the base's other states.
- **Drawing**: each part is drawn in the rectangle its colors fill today (the slider's track bar, the fill up to the value, a square around the knob circle at the value; the switch pill or checkbox square; the progress fill; the scrollbar track and thumb), so layout never changes and a part with no box keeps its color drawing. Art bigger than that rectangle uses the box's `expand`. `check` draws over the track while the toggle is checked, for both the checkbox mark and the switch's on track; `knob` applies only to switches. A progress bar's own `FillColor`, or its `Material` (the shader fill, or the fallback color when shaders are off), wins over the `fill` part, as its `TrackColor` wins over the style box. Parts draw through the same path as a widget's own box, with the widget's state and theme, so shader, material and backdrop boxes and `Theme.DisableShaders` apply to them too.
- **Scrollbars**: the `scrollbar` style takes only parts. A `Scroll` draws its scrollbars from it in its own disabled and hovered state, and pressed while the content is dragged, which is when the colored thumb turns accent. A `Tree` draws its scroll indicator from the same style in its hovered and disabled state (it has no drag), adding the track only when a track box is set because it draws none today. `ScrollbarVariation` on `Scroll` and `Tree` picks a variation.
- **Format**: theme files set `parts` under a type or variation, each part a map of state to style box name (`ThemePartStyle`). Loading refuses a part the type (or a variation's base type) does not draw, `parts` on a type that draws none, an unknown box name, and states or a font on a `scrollbar` style.

## Alternatives considered

- **Part keys directly on the widget style (`track:`, `thumb:` beside `normal:`)**: shorter files, but every new part would widen `WidgetStyle` for all types and the per-type check would be spread over fields.
- **Part states as `{box: name}` objects like widget states**: room for per-part text color or offset, which no part draws, at the cost of nesting in every kit file.
- **Fixed geometry from the art (thumb size from the image)**: lets art set the thumb size, but changes layout from a theme and breaks themes that render exactly as before; `expand` already lets art overhang.
- **A `scrollbarVariation` screen-file field**: screens would pick a scrollbar variation per node, but it touches the screen format, overrides and checks; the type-level style covers the issue and the Go field covers code.

## Consequences

- **Benefits**: a theme file skins sliders, toggles, checkboxes, progress fills and scrollbars entirely from images; themes without `parts` draw pixel for pixel as before.
- **Costs and known limits**: `WidgetStyle` holds a map and is no longer comparable. Screen files cannot choose a scrollbar variation. A scrollbar part keeps the 6-point scrollbar thickness unless its box expands.

## Verification

- `go tool nsgo test ./pkg/gameui/gamewidget`: `TestPartBoxResolution` covers state fallback, variation before base and unset parts; `TestThemeStyleParts*` renders slider, toggle, switch, progress bar, `Scroll` and `Tree` scrollbar parts per state, the thumb following the value, the scrollbar thumb following the offset and turning pressed while the content is dragged, and a shader part falling back under `Theme.DisableShaders`; `TestThemeWithoutPartsDrawsColors` matches a theme without parts pixel for pixel.
- `go tool nsgo test ./pkg/resource`: `TestThemePartsDrawFromImages` loads a theme file with image boxes for every part and checks the rendered pixels; `TestThemePartsRoundTripUnchanged` and the refusal cases cover the format.
