# Agent Note: `game plugin new` scaffold

Status: implemented

## Problem

The only reference for writing a Go plugin was Field Medic, whose `health` and `healthplugin` packages live inside the game's own module, predate `plugin.yaml`, `gameplugin.Plugin` and the editor's API and engine checks, and are wired by a hand-written `cmd/editor`. A plugin author had to reverse-engineer the runtime/editor package split, the manifest and the `gameeditor` wiring before `game plugin add` would accept the module.

## Decision

`game plugin new <name> [-module m] [-kind both|runtime|editor|mod] [-dir d]` (`internal/gamecli/plugin_new.go`) writes a standalone plugin module that is correct by construction, for the manifest of [plugin-manifest-format](2026-11-27-plugin-manifest-format.md) and the wiring of [game-yaml-v2-and-plugin-sync](../architecture/2026-12-01-game-yaml-v2-and-plugin-sync.md):

- **Names**: the name follows `manifest.ValidateName` and must start with a letter; the runtime package is the name without dashes (`my-kit` → `mykit`) and the editor package that plus `editor`, so the import alias `game plugin sync` derives from the last path element (`defaultImportIdent`) is the package name. A name whose package would be a Go keyword, a predeclared identifier, `main`, `testdata` or `vendor` is refused, and so is one whose package a rendered Go file imports and also declares or imports under the same name in another way (`pluginPackageClash` parses each rendered file), such as `host` or `overview`, since the scaffold would not build.
- **Directory**: `-dir` defaults to `./<name>`; an existing non-empty directory is refused before anything is written, and `writeProject` removes what it wrote if writing fails partway.
- **go.mod and go.sum** are the default project template's (`_templates/projects/starter`), rendered with the plugin's module path, so the module starts from the same NSGo and dependency versions a new game does. `pluginNew` then runs `go get -tool github.com/nsgo-dev/game/cmd/game@<this command's version>` and `go mod tidy` through `runGo`, as `game new` does, which moves the requirement to the running CLI's version and drops what the plugin does not import.
- **plugin.yaml** is built as a `manifest.Manifest` and written with `manifest.Encode` behind the schema comment, so it is valid and canonical by construction. `engine` is the minor release series of the required game version (`>=X.Y.0 <X.(Y+1).0`); a development build, whose version is `main`, takes the series of the game version the default template's `go.mod` pins (`pluginEngine`). `contributes` lists exactly what the templates register.
- **Templates** live under `internal/gamecli/_templates/plugin`, embedded with `all:` so the `.github` workflow is included. Go sources use `{% %}` delimiters, since Go composite literals and generic instantiations are full of `{{` and `[[`, and every rendered `.go` file goes through `go/format` so the kind-dependent imports come out gofmt-sorted.
- **Kinds**: `both` writes the runtime entry (a component with one `value` field, a `Spawn` factory, a snapshot codec and `func Plugin() gameplugin.Plugin`) and the editor entry (`func Plugin() editor.Plugin` with an Overview panel and a Reset command served as `plugin.<name>.reset`); `runtime` and `editor` write one half each, the editor-only entry using a Snap command on the selection since it has no component. `mod` calls `runModNew`, the same scaffold as `game mod new`, so there is one script mod template.
- **Tests in the scaffold**: each entry's test parses `../plugin.yaml` and compares `name`, `module`, `api`, its `entries` path and `contributes` (components; panels, tools, commands and agent tools) with what its `Plugin()` registers. The editor entry's test copies `testdata/project` (a version 2 `game.yaml` listing the plugin and a main scene), opens it, checks the plugin is active with no `PluginProblems`, and runs the command through `Editor.ExecuteCommand` and back with `History.Undo`.
- **CI in the scaffold** runs `go mod tidy -diff`, `go tool nsgo check`, `go tool game plugin check` and `go tool nsgo test ./...`, on runner labels the author can override through repository variables, as the game projects' workflow does; this repository's Depot rule does not apply to it.

## Testing

`internal/gamecli/plugin_new_test.go` checks each kind's file list, the `go` steps, the canonical `plugin.yaml`, fixture `game.yaml` and scene, and every refusal (bad names, clashes, a non-empty directory, flags for other verbs). Two long tests build against this checkout: `TestPluginNewScaffoldsBuildVetAndTest` builds, vets, runs the tests of and runs `game plugin check` on each Go kind (and runs `game plugin check` and `game mod test` on the `mod` kind), and `TestPluginNewAddsToANewGameAndOpensInItsEditor` adds a `both` scaffold to a `game new` project with `game plugin add` through a `replace`, then runs the project's `TestEditorOpensTheProject` under `gameeditor`, which fails on a plugin `game.yaml` lists that the editor lacks.

## Alternatives considered

- **A minimal go.mod with only `module` and `go` lines, relying on `go get` and `go mod tidy`**: smallest file. Rejected because nothing builds until both commands have succeeded, so the build tests could not run against this checkout without first resolving every requirement from the network.
- **`text/template` with the default `{{ }}` delimiters, as the generate templates use**: consistent with `_templates/generate`. Rejected because the plugin sources hold several composite literals (`[]editor.Panel{{...}}`) that would each need escaping; `[[ ]]` was tried first and collides with `entities.Get[pkg.State]`.
- **A `-kind mod` template of its own writing `index.tsx`**, as the issue first proposed: rejected so `game mod new` and `game plugin new -kind mod` cannot drift; the comment on the issue asked for one of the two.
- **Comparing `contributes` with the code only in generated tests instead of in the CLI**: initially deferred while `game plugin check` did not exist; superseded by [game-plugin-check](2026-12-06-game-plugin-check.md), which implements `game plugin check` and wires it into the scaffold's workflow and acceptance test.

## Consequences

- **Benefits**: a plugin author starts from a module that `game plugin add` accepts and that builds, vets, tests green and passes `game plugin check`; the manifest, the entries and the generated tests stay consistent because one function (`pluginContributes`) and the templates name the same IDs.
- **Costs**: the scaffold's `go.mod` and `go.sum` follow the default template's, so a template re-pin changes what a new plugin starts from until `go mod tidy` runs; the engine constraint of a development build follows the template's pinned version rather than an actual release.
