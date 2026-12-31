# Agent Note: save envelope without encoding/json/v2

Status: implemented

## Problem

`parseEnvelopeFast` read the envelope of a save with `encoding/json/v2` and `encoding/json/jsontext`. A release build of NSGo sets `GOEXPERIMENT=nojsonv2` to link the smaller `encoding/json`, but only when no package outside the standard library imports those two, since they do not build without the experiment. The import in `pkg/save` turned that off for every game that saves, and the Brotli-compressed web module of one game grew from 6075.8 KB to 6185 KB (#5309).

## Decision

- `parseEnvelopeFast` is again a scanner over the top level of the envelope that finds the bounds of `data` in one pass and hands each other field to `encoding/json`. It still copies no `data`, refuses duplicate and unknown fields, and gives a syntax error its line.
- `TestSavesDoNotImportJSONv2` lists what `pkg/save` depends on for js/wasm and fails when any package outside the standard library imports either of the two.
- `Store.encodePayload` still streams into one buffer.

## Alternatives considered

### Decoding the envelope into a struct with `json.RawMessage`

This needs no scanner, but `encoding/json` checks the input once before decoding and copies `data` into the `RawMessage`, which for a save of several megabytes is a second pass and a copy of that size.

### A build tag that picks the parser

`goexperiment.jsonv2` could choose between two parsers, but both would need the same tests, and the release build would run the one that development does not.

## Consequences

The package keeps about 150 lines of scanner that the standard library could replace. When `encoding/json/v2` leaves its experiment, or NSGo stops turning it off for releases, the scanner and the test can go together.
