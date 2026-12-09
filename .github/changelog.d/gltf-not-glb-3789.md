### Fixed

- `gltf`: `LoadFS`, `LoadFSWithOptions` and `LoadModelFS` report a `.glb` file that does not start with the `glTF` magic (an HTML page, a renamed file, a download cut short) as not a binary glTF file, or not a complete one, with a fix to re-export or re-download it, instead of as invalid JSON at 1:1; `Load` reports data that is neither a GLB container nor a JSON object the same way, and a `.gltf` file with a real syntax error still reports it at its line and column (#3789).
