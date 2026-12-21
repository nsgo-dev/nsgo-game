### Added

- `sceneformat`: `ParseObjectYAML` parses one object written as a mapping or a one-item sequence with the same checks `ParseWith` gives a scene's objects, reporting lines relative to the snippet, and `ParseObjectYAMLWithChildren` checks an object whose YAML leaves out the children it keeps (#4199).

### Fixed

- `editor`: merge Custom resolutions and agent merge suggestions are checked against the project's component registry and physics layers before the merged scene is written, and review hand edits and Paste object YAML parse objects by the same rules, so Paste now accepts the `- id:` form (#4199).
