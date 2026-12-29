# Agent Note: Buttons stay outside the view TouchControls claims

Status: implemented

## Problem

`TouchControls.Attach` makes its view claim the finger on a control (see [2026-11-27-website-playground-mobile-play.md](../feature/2026-11-27-website-playground-mobile-play.md)), so scroll views around it stay still. Since v0.8.0 NSGo cancels the press under every claim, on the claiming view, inside it and around it, and drops new presses there until the claim ends. A tap on a menu under the stick's zone does nothing, whether the stick is drawn or not; so does a mouse click there, and a second finger on any HUD button while the first holds the stick. With v0.7.0 all of them arrived.

## Decision

`Attach` keeps its claims, and a game keeps its buttons out of their reach:

- Buttons go in a view beside the attached one, laid over it. `coop2d` does this for its room's buttons, as `action3d` does.
- Taps on the attached view itself are read from `OnTouch`. `farm2d` does this for its tiles, as `rpg2d` does.
- A game with no scroll view around it may set the view's `Responder` to nil after `Attach`. On the web, NSGo keeps a drag that starts on a view with `OnTouch` from scrolling the page without any claim.

`TestTouchControlsAttachAndPresses` pins both halves: what the claim blocks and which presses it costs.

The remedy for the cost is NSGo's: a claim that blocks scrolling and leaves the press alone. Once `core.TouchClaim` offers one, `Attach` asks for it and the presses that test counts as lost arrive.

## Alternatives considered

- Claim only once the finger has moved. A tap would survive, but NSGo's native backends block scroll views from the engine's answer to the touch, which comes after the platform has handled that move. A fast push of the stick would pass the scroll view's threshold first, and the scroll view would take the finger. `nsgotest` answers at once, so no test here would show it. A second finger's press would still be lost while the stick is pushed.
- Drop the claims from `Attach`. Every press arrives, but a game in a scroll view on iOS, Android, Windows or Linux scrolls while the stick is dragged.
- Call the view's `OnPress` from the touch when the finger lifts without moving. It cannot reach buttons inside the view, and repeats NSGo's hit testing, disabled state and press slop.

## Consequences

A game that presses buttons through the attached view, as one drawing its menus on a single canvas does, needs the third option until NSGo changes.
