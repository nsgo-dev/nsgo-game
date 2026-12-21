# Agent Note: Assets plan generator owners, attempts, approval state and comment-keeping updates

Status: implemented

## Problem

`assets.plan.yaml` is the hand-off between a person who approves spending and the tools that make assets, but its fields were not machine-actionable (#4172). `generator` was free text, so kiln (which runs lines starting with `kiln`) and the editor (whose generators are MCP servers named in Settings > Tools) could not tell whose item it was. `maxRetries` had no attempt count, so kiln counted retries within one run and overloaded a non-empty `fallbackReason` to mean "given up". `approval` was a bare string with no state, so no tool could tell an approved batch from a proposed one. `EncodeAssetsPlan` writes a canonical document, so a tool that updated `status` erased the comments people wrote in the plan. Nothing outside tests read the plan; the [earlier proposal-fields note](2026-11-30-assets-plan-proposal-fields-1943.md) left pick updates and retry enforcement for later.

## Decision

- `generator` stays a string, defined as a command line whose first word names its owner: `kiln <command> [args...]` (run by `kiln plan -fulfil`), `editor <server>` (one generator server from Settings > Tools, run in the editor), or `plugin <plugin-id> [args...]` (run only by that editor plugin). The line must start with the owner followed by a space, a tab or the end; the rest splits with shell quoting rules and refuses unquoted shell syntax, the same rules `kiln plan` already applies. `project.ParseAssetsPlanGenerator` parses it, `ValidateAssetsPlan` refuses any other owner, and the published schema carries `project.AssetsPlanGeneratorPattern` so editors flag a wrong owner too.
- Items take `attempts`, a non-negative count of generator runs across runs of a tool, which the tool raises as it starts each run; `ValidateAssetsPlan` refuses `attempts > maxRetries + 1`. Exhausted attempts on an item that is not `picked` or `imported` mean the tool gave up; `fallbackReason` only explains why the placeholder ships.
- Batches take `approvalState`: `pending`, `approved` or `rejected`. Omitted means approved, which keeps every existing version 1 file's meaning (`approval` being present meant the batch was approved). `AssetsPlanBatch.Approved` reports it.
- `project.UpdateAssetsPlanItem(data, id, fn)` applies `fn` to one item and edits the parsed `yaml.Node` in place: unchanged value nodes, key order and every comment are kept, new fields go after the item's existing keys, and a cleared field's comments move above the next key (or below the item's last value). The result must load with `ParseAssetsPlan`. `EncodeAssetsPlan` stays canonical for writers that build a plan from scratch.
- The editor reads the plan. `GenerateAsset` refuses a target that a pending or rejected batch plans, before any generator call, and refuses to generate while the plan does not load. `PickGeneratedCandidate` marks every item targeting the picked asset `picked` (leaving `imported` alone) through `UpdateAssetsPlanItem`, as one more file of the pick's undoable step. `UndoPickedCandidate`, when the pick is no longer on top of History, gives those items back their earlier status on the current plan instead of restoring the whole file, so plan edits made since the pick survive.

## Alternatives considered

- **A structured generator, `{tool: kiln, args: [...]}`**: it is self-describing and needs no splitting rules. It would change the field's YAML type within version 1, breaking every plan kiln already reads and writes, for no gain over a first word that is checked as strictly.
- **A URI-like `kiln:texwood -seed 3`**: it marks the owner unambiguously, but kiln's existing lines are `kiln texwood ...`, and the first word already is the owner.
- **`approval: {by, state, budget}`**: it groups the approval's facts in one place, but it turns a required string into a mapping, a version 2 change with a migration for every existing plan. A sibling `approvalState` field adds the state without that. A budget is left out: a free-text budget is no more actionable than `notes`, and a numeric one needs a currency and a meter that no tool has yet.
- **Making `EncodeAssetsPlan` itself keep comments**: it has no source document to keep them from, and the format conformance tests rely on its canonical output.
- **Recording the editor's own generation attempts in `attempts`**: the editor's generation is a person's request, not an automatic retry, and writing the plan on every request would put a file change outside History.

## Consequences

- kiln, the editor and plugins can each tell their own items apart, and a tool that updates the plan keeps people's notes.
- A version 1 plan whose `generator` is free text, such as `mesh-gen`, no longer loads; it must be rewritten as `editor mesh-gen`, `kiln ...` or `plugin ...`. The field was documented as planning state only, and no tool ran such lines.
- `UpdateAssetsPlanItem` normalizes indentation to two spaces, and yaml.v3 may reflow a comment's position slightly (a cleared field's line comment becomes a head comment); every comment's text is kept.
- kiln can drop its in-run retry counting and its use of `fallbackReason` as "given up" once it moves to this version.
- The editor refuses to generate while `assets.plan.yaml` does not load, so a typo in the plan blocks generation until it is fixed; this is deliberate, since an unreadable plan cannot say whether spending was approved.
