# Agent Note: `scene.Manager.View` hides its canvases from assistive technology

Status: implemented

## Problem

`Manager.View` mounts a `core.Canvas` for every 2D scene and one more for the transition overlay, and `core.Canvas` always mounts as `RoleImage`. A game drawn through the host therefore had two or more unlabelled full-screen images in the accessibility tree, which axe reports as `role-img-alt`, and `HostOptions` offered no way to change that (#4959). Wrapping the whole host in a view with `AccessibilityElementsHidden` also hid `HostOptions.Children`, the HUD and controls that must stay accessible.

## Decision

`HostOptions.CanvasElementsHidden` hides the canvas of every 2D scene (including the canvas of a scene that sets both `View` and `Draw` or `Scene`) from assistive technology. The transition overlay is hidden whatever the option says: it only repeats the scenes' pixels during a transition and is blank otherwise, so it never carries meaning of its own. `HostOptions.Children` and the nodes a `Controller.View` returns are untouched.

Each hidden canvas sits alone in a `core.View` with `ImportantForAccessibility: core.ImportantNoHideDescendants`, which every NSGo backend maps from `ViewProps.ElementsHidden` (`aria-hidden` on the web). The wrapper takes the canvas's style (absolute fill, and `PointerEventsNone` where the canvas had it), so layout, hit testing and the stage's `Manager.Actions` see the same geometry, and presses on a 2D scene still bubble to the stage. Without the option the scene canvas mounts exactly as before, with no wrapper.

## Alternatives considered

### Set `core.Canvas.ElementsHidden` on the canvases

NSGo added `Canvas.ElementsHidden` for exactly this case (nsgo-dev/nsgo#5462, with the Android follow-up nsgo-dev/nsgo#5477); it needs no extra view and no wrapper in the tree. Not used yet because the NSGo version this module pins predates both pull requests, and moving to a newer NSGo main is a dependency change of its own with its own review. Once the pinned NSGo has the field, the wrapper in `hideFromAccessibility` can be replaced by setting it, with the same public option and the same tests.

### Add `HostOptions.CanvasLabel` to announce the scene as one image

The issue offered it for games that want the scene read as a picture. Not added: the host stacks one canvas per mounted 2D scene, so one label would be announced once per pushed overlay, and no caller has asked for it.

### Hide the transition overlay only when the option is set

Keeps the host's tree identical for callers who do not opt in. Rejected because the overlay is never meaningful, so an unlabelled image there is a defect in every game, and hiding it costs one view per host.

## Consequences

- **Benefits**: a game whose scene is described by native views or a HUD passes axe's `role-img-alt` with one field, and its HUD stays reachable; every host loses the overlay's unlabelled image without opting in.
- **Costs**: every host has one more view around the transition overlay, and with the option each 2D scene has one more view around its canvas; code that walks the tree from a scene canvas to its entry view finds the wrapper as its parent.
- **Verification**: `pkg/scene/view_switch_a11y_test.go` checks, with the option, that the base scene's canvas, a mixed `View` + `Draw` scene's canvas, an incoming scene's canvas mid-`Fade` and the overlay are hidden while `HostOptions.Children` and the mixed scene's native view are not, and that a tap still reaches `Manager.Actions`; without it, that the scene canvas stays an exposed `RoleImage` and the overlay is hidden.
