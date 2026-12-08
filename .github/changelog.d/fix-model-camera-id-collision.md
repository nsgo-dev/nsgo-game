### Fixed

- `scenemodel`: a glTF model camera keeps its node name in its ID (`<object>/<name>`) only when the name is not empty, does not start with `#`, has no `/` and is unique among the model's camera nodes, and is written `<object>/#<index>` otherwise, so a camera named like `#5` no longer shares an ID with the unnamed camera on node 5 and silently replaces it (#3652).
