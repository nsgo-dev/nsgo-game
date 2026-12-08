### Fixed

- `scenemodel`: `Model.NodeID` and `Built.NodePath` write a glTF node by its index (`<object>/#<index>`) when its name would not read back as that node, such as `#3`, which named node 3, a name with a `/`, or an empty or duplicate name, so every node path they return resolves to its own node (#3647).
