# Agent Note: project.ErrAtlasNotFound for an atlas name that matches nothing

Status: implemented

## Problem

`project.Resolver.Atlas` (`pkg/project/resolver.go`) reported an atlas name that matches no atlas JSON with a plain `fmt.Errorf` (nsgo-dev/nsgo-game#3713). `sceneformat.Build` wraps it in a `*FieldError` at the object's `sprite.atlas` inside an `*ObjectError`, so a tool can find the field, but it could not tell "no such atlas" from "the name is ambiguous" or "the atlas JSON or image does not load" without matching the message text. Frames already have `sceneformat.ErrMissingFrame` for the same purpose; atlases had nothing comparable, and downstream checkers kept a regex over the wording.

## Decision

- `project.ErrAtlasNotFound` is an exported sentinel. The no-match branch of `Resolver.Atlas` returns an unexported `*atlasNotFoundError` whose `Is` method matches it, modelled on `sceneformat`'s `missingFrameError`. Its `Error` text is the old message, character for character.
- `sceneformat.Build` already wraps the resolver's error with `%w` through `*ObjectError` and `*FieldError`, so `errors.Is(err, project.ErrAtlasNotFound)` holds on the build error too, with no change in `pkg/sceneformat`.
- The error also matches `fs.ErrNotExist`: a name that matches nothing means the atlas JSON does not exist anywhere in the project, which is what that sentinel says, and generic missing-file handling (such as Kiln's missing-asset diagnostic) then works unchanged. Before choosing it, the callers in this repository that branch on `fs.ErrNotExist` were checked: none sits on the path of an atlas lookup error. The resolvers that wrap another `Atlas` (`pkg/editor`, `pkg/sceneformat`) pass the error through, `pkg/assets` ignores the error of `AssetResolver.Atlas` and falls back on its own reads, and its retry logic (`isNotFoundError`) would only stop retrying, which is right for a name that matches no file.
- An ambiguous name and a load failure keep their own errors and do not match `ErrAtlasNotFound`. A load failure for a missing image already matched `fs.ErrNotExist` through its `*fs.PathError` and still does.
- `docs/en/project.md` and `docs/zh/project.md` describe the sentinel with the `Resolver`.

## Alternatives considered

- **Match only `ErrAtlasNotFound`**: the strictest contract, and a caller wanting `fs.ErrNotExist` could test both. It was not chosen because no caller in this repository is hurt by the extra match, the issue asks for generic missing-file handling to keep working, and a missing atlas JSON is a missing file.
- **Wrap the sentinel with `fmt.Errorf("...: %w", ErrAtlasNotFound)`**: no new type, but the message would have to change to end with the sentinel's text, which the issue rules out.
- **An exported error type carrying the name**: lets a caller read the name with `errors.As`, but the name is already in the `*FieldError`'s document path and the scene, and `ErrMissingFrame` set the precedent of a sentinel with an unexported type.

## Consequences

- **Benefits**: a checker can report a missing atlas as a missing asset with `errors.Is(err, project.ErrAtlasNotFound)` and drop its message regex.
- **Costs and known limits**: a caller that handles `fs.ErrNotExist` as "this path does not exist" now also sees a missing atlas, whose name is not a path relative to the scene; such a caller should test `ErrAtlasNotFound` first to give a better fix. Other `sceneformat.AssetResolver` implementations (`sceneformat.FSAssets`, the `pkg/assets` resolvers) do not return `ErrAtlasNotFound`.

## Verification

`TestResolverAtlasNotFoundMatchesErrAtlasNotFound` (`pkg/project/resolver_test.go`) checks a base name and a path that match nothing, an ambiguous name, an atlas whose image is missing and one whose frames do not parse: only the first two match `ErrAtlasNotFound` (and `fs.ErrNotExist`), from `Resolver.Atlas` and from `sceneformat.Build`'s `*FieldError` at `sprite.atlas`, and the message text is unchanged.
