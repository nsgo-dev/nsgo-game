# Agent Note: Model node IDs that read back as their node

Status: implemented

## Problem

`Model.NodeID` (`pkg/scenemodel/node_path.go`) wrote a built glTF node as `<objectID>/<name>` whenever its trimmed name was non-empty and unique, and `Built.NodePath` returns that ID. The reverse lookups read the part after the object ID differently: `Model.NodeIndex` takes a ref of the form `#<n>` as node index `n` before it looks at names, and `Built.Node` splits a path at a `/`. A node named `#3` therefore got the ID `<obj>/#3`, which resolves to node 3, and a node named `#x` or `#` got an ID that resolves to nothing. A name with a `/` only resolved while no object ID happened to match the part before it. `cutscene`'s spring track writes a parent's path with `NodePath` and resolves it again, so it could pick the wrong node.

## Decision

- `NodeID` writes a node by name only when the name reads back as that node: it is not empty, does not start with `#`, has no `/`, and `m.NodeIndex(name)` returns the node's own index (which also covers duplicates among built nodes). Every other node is written `<objectID>/#<index>`, which `NodeIndex` always reads back. So `NodeIndex` of the part after `<objectID>/` is the node's index for every built node.
- Resolution is unchanged: `Built.Node` still accepts an authored `<obj>/<name>` path for a name with a `/`, and a `#`-prefixed ref is still an index selector.
- `docs/en/cutscene.md` and `docs/zh/cutscene.md` state the rule in the node-path section.

## Alternatives considered

- Escape `#` and `/` in names (for example `\#3`): this keeps such nodes readable, but it adds an escape syntax to every node-path reader (`Built.Node`, `game check`, the timeline parser) for names glTF exporters rarely produce, while the index form already exists and is documented.
- Reject such names at build time: a glTF file is an import from another tool, and its node names are not ours to refuse.

## Consequences

- A node whose name starts with `#` or contains `/` now has a `#<index>` path, so its ID changes when nodes are reordered in the glTF file, as for unnamed and duplicate nodes.
- `modelCameraID` (`pkg/scenemodel/build.go`) builds model camera IDs with the same name-or-index scheme but its own duplicate check, and those IDs are map keys, not resolved through `NodeIndex`; a camera named `#5` can still share an ID with an unnamed camera on node 5.
- Testing: `TestNodeIDReadsBackAsItsNode` draws 500 models from names such as `#3`, ` #2 `, `#`, `#x`, `a/b`, blank and duplicate names, with some nodes unbuilt, and requires every built node's ID to resolve back to it through `NodeIndex`, `Built.Node` and `Built.NodePath`; `TestNodeIDNamesTheNodeWhenItCan` pins which names are kept. Both fail before this change.
