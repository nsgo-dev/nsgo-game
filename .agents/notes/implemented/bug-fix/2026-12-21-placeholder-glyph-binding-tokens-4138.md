# Agent Note: Placeholder glyph set keyed by binding tokens

Status: implemented

## Problem

The placeholder pack's prompt glyph set keyed multi-word gamepad buttons by `game.yaml`'s camelCase names (`leftShoulder`, `dpadUp`), but `PromptForBindings` looks glyphs up by the token `promptToken` derives from a binding, which is the snake_case name `Actions.Save` writes (`left_shoulder`, `dpad_up`). Every shoulder, trigger, stick-click and d-pad binding missed the set and fell back to the table or the action name (#4138). The pack's icons (`gamepad_rightShoulder`) also disagreed with `DefaultPromptTable`'s (`gamepad_r1`, `gamepad_xbox_rb`), and the atlas had no frame for several default icons (`touch_back`, `touch_pause`, the brand shoulder icons), so a game drawing default prompts from the pack's atlas showed blanks. The input guide wrongly said tokens are written as in `game.yaml`.

## Decision

- A glyph-set token is the name `promptToken` returns for a binding: the key name, the key code, the mouse button name, `tap`, or the snake_case gamepad button name from `gamepadButtonNames`. `game.yaml`'s camelCase gamepad names are a project-file spelling only; the input guide says so.
- The pack's generator (`pkg/placeholder/internal/gen/prompts.go`) keys gamepad entries by those tokens and names icons as `DefaultPromptTable` does: `gamepad_<token>` for face, d-pad and menu buttons, `gamepad_l1`/`r1`/`l2`/`r2`/`l3`/`r3` for shoulders, triggers and stick clicks, and `gamepad_<brand>_<label>` for brand entries.
- Xbox, PlayStation and Nintendo entries cover shoulders and triggers (`LB`/`RB`/`LT`/`RT`, `L1`/`R1`/`L2`/`R2`, `L`/`R`/`ZL`/`ZR`), so a binding-derived prompt matches the brand label `DefaultPromptTable` already uses for `dash`.
- The atlas also draws the touch icons `DefaultPromptTable` names (`touch_back`, `touch_attack`, `touch_double_tap`, `touch_pause`) without glyph-set entries, since no binding produces those tokens.

## Testing

`pkg/input/placeholder_glyphs_test.go` loads `placeholder.PromptGlyphs` and checks three things: every non-keyboard token in the set is one `promptToken` produces for some touch, mouse or gamepad binding; `PromptForBindings` resolves every gamepad button for every gamepad device kind, every mouse button and a touch region through the set to an icon with an atlas frame; and every icon `DefaultPromptTable` names has a frame. `export_test.go` exposes `promptToken` and the default table's icons to that external test, so the checks follow `gamepadButtonNames` and `DefaultPromptTable` instead of a copied list. All three fail on the previous pack.

## Alternatives considered

1. **Make `PromptForBindings` also try the camelCase spelling**: would keep the old pack working. Rejected because it gives glyph sets two valid spellings per button, so a set could hold both with different art, and every hand-written set would still need to know which one wins.
2. **Keep the pack's icon names and document two schemes**: no atlas churn. Rejected because a tool generating replacement art could not match both the pack and `DefaultPromptTable`; one scheme lets a game swap the atlas without touching its table.
3. **Put the contract test in `pkg/placeholder`**: next to the existing atlas test. Rejected because it would need hand-copied lists of gamepad tokens and default actions that drift; only `pkg/input`'s test files can reach them.

## Consequences

- A game that installs the placeholder set gets a glyph for every gamepad button binding, and the atlas holds every icon the default table names.
- Glyph sets written against the old pack's camelCase tokens no longer match anything and need the snake_case tokens.
- `glyphs.png` changed, so `internal/releaseplan`'s placeholder digest table carries its new SHA-256.

Related: [2026-11-29-input-glyph-sets.md](../feature/2026-11-29-input-glyph-sets.md)
