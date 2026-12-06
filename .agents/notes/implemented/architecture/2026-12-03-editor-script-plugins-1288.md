# Agent Note: Editor script plugins: mod.yaml target, the scriptplugin adapter and the editor TSX module

Status: implemented

## Problem

Every editor extension was Go compiled into the editor binary, so a panel that lists tagged objects or a command that snaps the selection to a grid needed a Go module, a regenerated `editor.go` and a rebuilt editor. `pkg/modding` already runs sandboxed TSX with capabilities, fault isolation and reload, and [host modules](../feature/2026-11-27-modding-host-modules.md) let a host add typed modules gated by its own capabilities, but a mod could only target the running game, an editor plugin's contributions were fixed when it registered, and the editor had no way to turn one plugin off for a fault without editing `game.yaml` (#1288, part of #1266).

## Decision

A script plugin is a mod whose version 2 `mod.yaml` sets `target: editor`, in a directory of its own under `<project>/editor/plugins/`, and package `pkg/editor/scriptplugin` turns each one into an ordinary `editor.Plugin` named after its directory.

### mod.yaml target

- `ModManifest.Target` (`modding.Target`: `TargetGame`, the default when omitted, or `TargetEditor`) is a version 2 field, written after `description` and kept as written, so `target: game` and an omitted target both round-trip unchanged. A version 1 manifest refuses it, an unknown value is refused, and an editor target needs `entry` and refuses `contributes`, since content overlays are a game concept. `mod.v2.json` gains the field and `mod.v1.json` leaves it out.
- `ManagerOptions.Target` names the host a manager loads for. Discovery, `Install` and `Reload` refuse a mod of the other target with `ErrWrongTarget` (a `*loaderr.Error` on `target`), so a game never runs an editor plugin copied into its mods and the editor never runs a game mod.
- `Manager.Run(id, fn)` calls `fn` in a loaded mod's sandbox scope with the fault isolation hooks have: a panic or uncaught throw fails that mod alone and is returned. It is how a host calls a callback a mod handed to a host module.

### The adapter

- `scriptplugin.Host` owns one `modding.Manager` with `Target: TargetEditor`, the `"editor"` module and its five capabilities, and one editor. `Load` discovers the plugins, loads their scripts, and registers each with `Editor.RegisterPlugin`; a plugin whose `mod.yaml` or script fails is registered anyway, empty and with an `OnEnable` that returns the failure, so a project listing it shows why it cannot turn on rather than reporting it missing. A directory name that is not a valid plugin name is refused.
- A plugin's name is its directory's, and `game.yaml` lists it under `plugins:` without `module` (`project.Plugin.Module` is optional and omitted on marshal when empty, while an explicit empty `module: ""` or `module: null` is still refused to match `game.v2.json`'s `minLength: 1`). `Editor.SetPluginEnabled` omits `module` when `Plugin.Script` is set, `game plugin list` reads the plugin's `mod.yaml` version and displays `(script)`, and `game plugin sync`/`remove` skip script plugin entries instead of resolving them in `go.mod`.
- Contributions are read while the script loads: `registerPanel`, `registerCommand` and `registerContextAction` only work at load, since the editor takes a plugin's lists when it registers it. IDs follow the plugin name rule, which keeps test IDs and MCP tool names valid, and commands and context actions share one ID space, as the editor requires. The editor-side callbacks look their registration up by ID when they run, so a dock that still holds an old panel closure shows the reloaded view.
- `Host.Reload` reloads the mod and swaps the plugin's contributions with `Editor.ReplacePlugin`. A manifest that no longer validates is reported and the running version stays (`Manager.Reload` refuses before unloading); a script that fails to load leaves the plugin registered, empty and suspended.

### Capability consent, hot reload and editor integration

- **Per-user capability consent**: `EditorSettings.ScriptPluginConsent` (`editor-settings.v1.json` and `editor-settings.v2.json`) stores granted capability lists per `(project, plugin)` in the user's per-computer `editor.yaml`, never in `game.yaml`. When `scriptplugin.Options.RequireConsent` is set (the default in `editorcmd.AttachScriptPlugins`), `Host.Load` parses `mod.yaml` without executing unconsented scripts and registers a placeholder `editor.Plugin` (`Script: true`, `RequireConsent: true`, `Capabilities`, `OnConsent`). `Editor.syncPluginLifecycle`, `activePlugin` and `activePlugins` keep unconsented plugins inactive and enqueue `PluginConsentRequest` for `PluginConsentDialogView`. Approving persists consent to `editor.yaml` and runs `OnConsent` to load and activate the script; declining keeps the plugin off for the session without touching `game.yaml` or `editor.yaml`. Reloading a plugin whose `mod.yaml` requests a capability not yet consented unloads the old script before executing the new one and prompts again.
- **Watching and hot reload**: `Host.Watch`, `Host.WatchProject` and `Host.WatchDev` build on `hotreload.NewWatcher` to watch `<project>/editor/plugins/` off the editor goroutine and call `Host.Reload` (or install newly added / fixed plugin directories via `Manager.Install`) on the editor goroutine, keeping undo history intact and re-mounting panels and commands. `nsgo game dev` exports `NSGO_GAME_EDITOR_PLUGINS` (`hotreload.EditorPluginsDirEnv`, read by `hotreload.DevEditorPluginsDir`) whenever `<project>/editor/plugins/` exists.
- **Shipped editor & example**: `scriptplugin.Attach` follows `Editor.ProjectPath` switches via `Editor.Subscribe`, unloading and unregistering (`Editor.UnregisterPlugin`) the previous project's script plugins before loading and watching the new project's. `editorcmd.Show` calls `editorcmd.AttachScriptPlugins` beside `Serve`, and `editorcmd.Run` with `RequirePlugins` accepts a module-less `plugins:` entry when `scriptplugin.HasProjectPlugin` finds its `mod.yaml`. `examples/scriptplugin/` ships a runnable project with `editor/plugins/tidy/` demonstrating all five capabilities.

### Capabilities and undo

| Capability | Functions |
| --- | --- |
| `editor.panel` | `registerPanel(id, title, dock, view)` |
| `editor.command` | `registerCommand(id, label, run)` |
| `editor.contextAction` | `registerContextAction(target, id, label, run)` |
| `scene.read` | `selection()`, `object(id)`, `component(id, name)` |
| `scene.edit` | `setComponentField`, `moveObject`, `deleteObject` |

- The module declares all five as an any-of `Capabilities` list and every function checks its own with `ModAPI.RequireHost`. `scriptplugin.Capabilities()` lists them with their documentation in prompt order.
- Every edit goes through the `Editor` method of the same name, so it is one History entry. A command or context action runs inside `History.Group(label, …)` through `Manager.Run`, so its edits are one entry, and a throw rolls them back through `Group`'s error path. Scene edits are refused while a script loads, since its top level runs again on every reload.
- A command's or context action's agent tool is `AgentEdit` when the plugin holds `scene.edit` and `AgentRead` otherwise.
- A panel's view runs inside `core.Dynamic` over the editor's revision and the plugin's reload version, under a `core.Catch`: a script cannot read the editor's signals, so the view is rebuilt on every editor change rather than tracking finer state.

### Faults

- A callback that throws, or a view that throws while rendering, fails the mod (`Manager.Run` and `runMod`) and the host calls `Editor.SuspendPlugin(name, err)`: the plugin turns off for the session as a failing `OnEnable` does, `game.yaml` keeps listing it, and the status bar shows the error. A render fault is posted (`Scope.Post`) so the dock is not relaid out during rendering.
- `Editor.ReplacePlugin` checks the new version as `RegisterPlugin` checks a new plugin, with the old version's commands, shortcuts and tools not counted as taken, keeps the plugin's place, turns the old version off and the new one on, and clears a session suspension, so a reload is how a faulted plugin comes back. `RegisterPlugin` and `ReplacePlugin` share `preparePlugin` and `settlePlugin`.

## Alternatives considered

- **Record script plugin consent in `game.yaml` or key consent only by project ID**: simpler because `game.yaml` already lists enabled plugins. Rejected because consent is a per-user trust decision on one machine (committing it to `game.yaml` would auto-approve untrusted scripts for every collaborator), and keying only by `game.yaml`'s `id` would let a cloned untrusted repository spoof a trusted project's ID; keying by cleaned project directory path in per-user `editor.yaml` isolates trust per checkout.
- **Execute top-level script code during `Host.Load` and gate only command/panel callbacks on consent**: simpler lifecycle without deferred loading. Rejected because top-level code runs during `Load`, so an unconsented plugin could run code or call `scene.read` before the user approves it; reading `mod.yaml` during `DiscoverFS` and deferring `Manager.Load` until `OnConsent` guarantees zero script execution before approval.
- **Let scripts register contributions at any time and rebuild the editor plugin on each call**: closer to how a TSX app mounts views. Rejected because every registration would replace the plugin, running its lifecycle hooks and rebuilding the docks and MCP tools mid-callback; registering at load gives one replace per reload.
- **Turn a faulted plugin off with `SetPluginEnabled(name, false)`**: reuses an existing path. Rejected because it edits `game.yaml` as an undoable project edit, so a script bug would dirty the project and Undo would turn the faulty plugin back on.
- **Give scripts a revision signal and track reads finely instead of rebuilding panels on every change**: cheaper for large panels. Rejected for now because NSGo's sandbox gives scripts no way to read an editor signal reactively, and small panels are the target.
- **Keep the plugin name as the mod ID**: avoids a second name. Rejected because mod IDs allow dots, capitals and underscores that plugin names, test IDs and MCP tool names do not; the directory name is also what an author copies to install a plugin.

## Consequences

- **Benefits**: an author writes a panel, command or context action as a script under `editor/plugins/` with no Go module or rebuild, lists it in `game.yaml` without `module`, reviews and approves capabilities once per project in `editor.yaml`, and gets live hot reload in the editor and under `nsgo game dev` while keeping undo history; a faulty script turns off alone with its edits undone.
- **Costs**: `mod.v2.json`, `game.v2.json`, `editor-settings.v1.json` and `editor-settings.v2.json` gain fields in place; a script panel's view runs on every editor change; moving a project directory on disk requires re-consenting its script plugins once.
- **Verification**: `pkg/modding/target_test.go`, `pkg/project/project_test.go`, `pkg/editor/plugin_replace_test.go`, `pkg/editor/plugin_consent_test.go`, `pkg/editor/scriptplugin/scriptplugin_test.go`, `pkg/editor/scriptplugin/watch_consent_test.go` (consent gating, capability escalation, `WatchProject`, `WatchDev`, `Attach` project switches, and `examples/scriptplugin/`), `pkg/editor/editorcmd/editorcmd_test.go`, `internal/gamecli/dev_test.go`, `internal/gamecli/plugin_test.go`, `tools/gameschema/main_test.go`, `tools/gameschema/mod_test.go`, and `internal/repocheck`.
