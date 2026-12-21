### Added

- `pkg/modding`: persisted user-defined mod load ordering (`Manager.SetLoadOrder`, `Manager.LoadOrder`), content-override conflict inspection (`Manager.ContentConflicts`, `Manager.ContentOwner`, `ContentConflict`), opt-in additive YAML merging for `l10n` and `datatables` layers (`ModContributes.L10nMerge`, `ModContributes.DataTablesMerge`, `ManagerOptions.MergeYAML`, `ManagerOptions.DataTableKeys`), and Ed25519-signed `.zip` packaging and verified installation (`PackDirWithOptions`, `VerifyZip`, `VerifyZipReader`, `Manager.InstallZip`, `Manager.InstallZipReader`, `ParsePrivateKey`, `ParsePublicKey`) (#4420).
- `cmd/game`: `game mod pack -sign` for Ed25519-signed `.zip` mod archives and content-override conflict warnings in `game mod check -mods-dir` (#4420).
