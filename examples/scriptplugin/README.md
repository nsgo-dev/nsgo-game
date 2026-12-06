# Script Plugin Example

This example project demonstrates a sandboxed TSX editor plugin (`target: editor`) loaded directly from `editor/plugins/tidy/` without writing Go code, regenerating `editor.go`, or rebuilding the editor.

## What `tidy` contributes

- **Selection Info** panel (`editor.panel`, `scene.read`): docks on the right and displays the current selection count and each selected object's position.
- **Snap Selection to 8px Grid** command (`editor.command`, `scene.read`, `scene.edit`): snaps all selected objects to an 8-pixel grid in a single undoable step.
- **Heal Selection** command (`editor.command`, `scene.read`, `scene.edit`): increments `health.hp` on selected objects that have a `health` component.
- **Move to Origin** object context action (`editor.contextAction`, `scene.edit`): moves the targeted object to `(0, 0)` in one undoable step.

## Files

| Path | Purpose |
| --- | --- |
| `game.yaml` | Enables `tidy` under top-level `plugins:` with no `module` |
| `scenes/room.yaml` | Sample scene with off-grid objects (`hero`, `crate`, `lamp`) |
| `editor/plugins/tidy/mod.yaml` | Version 2 mod manifest with `target: editor` and requested capabilities |
| `editor/plugins/tidy/plugin.tsx` | Sandboxed TSX plugin registering the panel, commands, and context action |

## Try it

Open this directory with the scene editor:

```sh
go tool game editor examples/scriptplugin
```

On first launch, the editor shows a capability consent dialog listing the five capabilities `tidy` requests and saves your choice in your per-user editor settings (`editor.yaml`), not in `game.yaml`. Edit `editor/plugins/tidy/plugin.tsx` while the editor is open to see the plugin hot-reload while preserving undo history.
