# Agent Note: Asset groups manifest

Status: implemented

## Problem

Asset groups are currently assembled through Go calls, so a project cannot declare reusable include and exclude globs or labels in a reviewable text file.

## Decision

Add a strict version 1 `assets/groups.yaml` parser and canonical encoder. A manifest declares named groups, relative include and exclude globs, and optional labels. Validation rejects unknown fields, duplicate group names, a label repeated within one group, names and labels with surrounding spaces, malformed globs, and globs that are not clean relative slash paths (absolute, on a Windows drive or UNC share, parent-traversing, or with `.`, repeated or trailing slashes) before any filesystem is mounted. Groups may share labels, since a label names a logical set across groups. The encoder writes a `yaml-language-server` schema line, and the JSON Schema is published as `assets-groups.v1.json` like every other authored format.

## Alternatives considered

Parsing directly into manager state would couple a file format to the current per-group loading implementation and make future shared reference counting harder to evolve. This slice keeps the document contract independent so matching and cache lifetime can build on it.

## Consequences

Tools and editors can validate and round-trip group declarations now. `Manager.LoadGroupsFile` and `LoadLabel` load the manifest at run time ([asset groups manifest loading](2026-12-21-asset-groups-manifest-loading-4169.md)).

## Verification

`go tool nsgo test ./pkg/assets -run TestGroups` covers the parser, canonical round trip and invalid field paths; `go run ./tools/gameschema -check`, `TestAssetGroupsSchemaAcceptsTestdataAndRefusesBadValues` in the tools module and `TestEveryFormattestFormatHasASchemaOrAReason` cover the published schema.
