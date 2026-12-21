### Added

- `pkg/assets`: `Manager.LoadGroupsFile` and `LoadGroupsFileURIs` register the groups of `assets/groups.yaml` with each file as `asset:<path>` bytes, `GroupsFile.Expand` reports a glob that matches no built asset by group, and `Manager.LoadLabel` loads a label's groups as a `GroupSet` that keeps a shared group while another label holds it and reads a file two groups select once (#4169).
- `pkg/tooling/manifest`: `game assets` and `game manifest` check a root `groups.yaml` against the scanned assets and embed it in the generated package as `GroupsYAML` instead of listing it as an asset (#4169).
