# Agent Note: one list of full-window editor screens gates scene editing

Status: implemented

## Problem

The editor had no single notion of "a full-window screen covers the scene" (#4197). About a dozen gates in `pkg/editor` listed the screens by hand, and the lists disagreed. `notPlaying`, `canEdit`, `inEditor` and `hasProject` in `initBuiltinCommands` (`commands.go`) left out Data Table Review, Build & Release, the Asset Generator, HUD Layout and the cutscene editor, although `ui.go` renders each of them in place of the scene. Root shortcuts resolve to the best enabled command regardless of scope, so with one of those screens open and an object selected, Delete or Backspace removed the object from a scene nobody could see, and the Copy, Paste, Duplicate and object-adding commands stayed live in the palette and menus while the menubar already disabled the dock for the same screens.

## Decision

`(*Editor).fullWindowScreenOpen` in `pkg/editor/ui.go` is the one list: Start, First Run (plan, building, review), agent turn Review, Merge Conflict, Data Table Review, Changes, Code Review, Build & Release, References, Playtest Report, Asset Generator, HUD Layout, and the cutscene editor while Play is off. These gates call it and keep their own modal conditions next to the call:

- `notPlaying`, `inEditor`, `hasProject` (and through them `canEdit`), `CmdAgentPanel`, `CmdKeepAgentTurn` and `CmdRevertAgentTurn` in `commands.go`;
- `topLevelSettingsOpen` in `EditorView` and `handleGlobalModEnter` in `ui.go`;
- `dockHidden` in `menubar.go`, `reviewKeepShortcutAllowed` in `review.go`, `composerKeysBlocked`, `askInPlaceBlocked`, `askInPlaceKeyBlocked`, `regionCyclingBlocked`, `contextMenuBlocked`, `viewportVisibleOnScreen` and `sketchBlockedByScreen`.

Settings, the Shortcuts sheet, the Connect dialog, the command palette, plugin consent, permission drafts and pending turn prompts are modal, not full-window, so they stay explicit at each site. `reviewKeepShortcutAllowed` still returns true for the Review screen itself before consulting the list.

Gates that open or toggle one screen from another (`CmdBuildRelease`, `CmdFindUsages`, `CmdChanges`, `CmdReviewCode` and similar) keep their own narrower conditions, because they must work while some screen is open. The screen switch in `EditorView` and the menu fingerprint in `bindApplicationMenu` still name screens individually on purpose: one picks which screen to render, the other hashes state; neither is a gate.

## Alternatives considered

- **Add the missing screens to each list**: the smallest diff, but it keeps a dozen lists that the next full-window screen has to find, which is how they drifted apart in the first place.
- **Gate root shortcuts by command scope instead of by `Enabled`**: it would stop shortcuts only; the command palette and the application menu would still run editing commands on the hidden scene.

## Consequences

- A new full-window screen is added in one place, and every scene-level gate follows.
- Gates that had a shorter list now also block under the screens they missed: for example the agent composer and ask-in-place keys under First Run and Data Table Review, the object context menu under Code Review and the cutscene editor, and ⌘↵'s agent-turn keep under Changes, Playtest Report, HUD Layout and the cutscene editor. All of these screens already replaced the surfaces those gates protect.
- Save, Close Tab, Play, Run Game, Build Assets, the new-asset commands, the panel toggles and the rail tab commands are disabled while any full-window screen is open, not only the screens `notPlaying`, `inEditor` and `hasProject` used to list. HUD Layout and the cutscene editor save their own files, so ⌘S there only ever reached the hidden scene.
- `CmdHUDLayout` is gated by `notPlaying` but toggles a screen on the list, so it stays enabled while HUD Layout is open; otherwise ⌘⇧U and the menu item could not close it.
- `TestFullWindowScreensDisableSceneEditing` in `pkg/editor/full_window_screens_internal_test.go` opens each screen in turn and checks that Delete, Duplicate, Copy and Paste are disabled, that the Delete and Backspace shortcuts run nothing, that Delete is enabled again once the screen closes, and that `CmdHUDLayout` closes HUD Layout.
