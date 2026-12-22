# Agent Note: Unfetched Git LFS pointers in the audio and image loaders, named by file

Status: implemented

## Problem

`lfs.ContentError` built its `*loaderr.Error` with an empty `File`, so a caller that forwarded it reported `Git LFS pointer, content not fetched` without saying which file, and each caller wrapped it with the path by hand (`scenemodel.Assets` produced `scenemodel: image art/stone.png: Git LFS pointer…`, with no `File` for `loaderr.As` to read). The audio path never looked for a pointer: `audioconv.ReadWAVFile` handed the file straight to `DecodeWAV`, which failed with `not a RIFF/WAVE stream`, and the run-time `assets.Manager` and `assets.Group` handed sounds and images to the platform decoder, whose failure (`audio.Decode`, a failed image size or prefetch) pointed at the format instead of the missing `git lfs pull` (#4157).

## Decision

- `lfs.ContentErrorFile(path, data)` returns the unfetched-pointer `*loaderr.Error` with `File` set to `path`; `ContentError(data)` is `ContentErrorFile("", data)`, so existing callers keep their wording.
- `audioconv.DecodeWAV` reads up to `lfs.PointerPrefixSize`+1 bytes after a bad RIFF header and returns `lfs.ContentError` when they are a pointer; `ReadWAVFile` names the file with `loaderr.WithFile`. The extra byte keeps a longer stream from being cut to a prefix that parses as a pointer.
- `scenemodel.Assets` calls `ContentErrorFile` from its prefix check and returns the error as it is (it already names the file) for models, images, KTX2 textures, material textures and HDR panoramas.
- `pkg/assets` checks only after the platform refuses a source (`Manager.explainDecodeFailure`): bytes it already holds (inline or remote-fetched sounds, scene sound dependencies) are checked in place, and a URI the platform read is read again through the manager's or group's reader off the engine goroutine. The load then fails with the pointer error naming the URI (the platform's scaled image variant via `core.PickImageScale`), wrapped as `assets: sound "name": …`, `assets: image "name": …` or `assets: atlas "name": …`; a source that is not a pointer keeps its old error. Bytes a group keeps undecoded until drawn (an `AddImage` source with inline `Data`, a scene's image dependencies and atlas pages) are checked as soon as they are held, since no platform decode would fail at load.

## Alternatives considered

- **Changing `ContentError` to take the path**: one function instead of two, but every existing caller (`gltf`, `assetbuild`, `assetcheck`) would change for no behavior gain, and a decoder handed bytes has no path to pass.
- **Checking `ktx2.DecodeHeader` and `sound.DecodeWAV` too**: they are byte decoders with no file to name, and `pkg/lfs` imports `pkg/loaderr`, which links YAML, CSV and JSON; `go list -deps` showed both packages linking none of them before, so the check would grow every game that uses only those codecs. The file-level loaders above cover KTX2 and WAV files.
- **Checking every sound and image before the platform decodes it**: catches the pointer without a second read, but URI sources are read by the platform, so `pkg/assets` would read each file twice on every successful load. Checking only after a failure costs nothing when the content was fetched.

## Consequences

- **Benefits**: a fresh clone without `git lfs pull` fails a WAV, OGG, PNG or KTX2 load with `<file>: Git LFS pointer, content not fetched (sha256:…, size …); fix: run "git lfs pull" to fetch the content`, and `loaderr.As` finds the `File`.
- **Costs**: a sound or image the platform cannot decode is read once more to look for a pointer; when that read fails, the platform's error is reported unchanged. `scenemodel.Assets` pointer errors no longer carry the `scenemodel: <kind> <path>:` prefix, since `File` replaces it.
- **Verification**: `pkg/lfs` tests `ContentErrorFile`'s `File` and message; `pkg/tooling/audioconv` tests `ReadWAVFile` and `DecodeWAV` on a pointer and a longer non-WAV stream; `pkg/scenemodel` checks `File` on every run-time loader; `pkg/assets` tests a group's sound, image, inline image and atlas page, a scene's tileset image and atlas page, and `Manager.LoadSound` by URI, by bytes, and on a broken OGG that keeps `audio.Decode`.
