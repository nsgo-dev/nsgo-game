# Agent Note: Build tags that leave the FLAC, Ogg Opus and Ogg Vorbis decoders out

Status: implemented

## Problem

`pkg/sound` picks a decoder from a source's first bytes at run time, so the calls to the FLAC and Ogg Opus decoders are reachable from every `Mixer` and the linker keeps both modules. A web game that ships only MP3 or synthesised PCM downloads about 450 KB of Brotli-compressed decoder it never runs (#5188). The Ogg Vorbis decoder added about 34 KB more the same way (#5333).

## Decision

`nsgo_noflac` and `nsgo_noopus` each replace one decoder's file (`flac_stream.go`, `opus_stream.go`) with a stub (`*_stream_off.go`) that keeps the exported names, so code that mentions `NewFLACStream` compiles under either tag. The stub's constructor and `Decode` function return a `*StreamError` wrapping both `ErrUnsupportedFormat`, the package's word for a codec it does not read, and `audio.NotSupported`, on which `Mixer.LoadEffect` and `Music` already fall back to the platform. The decoding paths therefore need no branch of their own. The one place that promises a stream before opening it, `InteractiveMusic.canStreamPath`, asks the `flacLinked`, `opusLinked` and `vorbisLinked` constants, so a clip in a format left out loads as a scheduled `audio.Sound` like any other clip the package cannot decode.

Sniffing stays in every build. Without it an Ogg Opus file would pass for Ogg Vorbis and fail in that decoder instead of reaching the platform's.

`nsgo_novorbis` does the same for Ogg Vorbis, one level lower: `vorbis.go` and `vorbis_off.go` hold the only references to `internal/oggvorbis`, and `OggStream`, the streamed voices and the WAV transcoding are written against them. The exported code therefore exists once, and its constructors return the stub's error, which wraps the same two values. `audioconv`, which runs only in the tools, keeps using the decoder directly.

The tags are chosen by the app. `nsgo build` can add its own size tags because it sees which `core` calls an app makes; which formats a game's audio files use is not visible in its code.

## Alternatives considered

- Register decoders by import, as `image` does. It is the usual Go shape, but every app that plays FLAC or Opus today would have to add an import or lose the format silently, and the default must not change.
- Leave the exported names out under the tags. A caller of `NewFLACStream` would then stop compiling, unlike `core.CompileShader` and `gpu.CompileKage` under NSGo's `nsgo_nokage`.
- One tag for all decoders. Leaving out Opus alone saves about 410 KB and FLAC alone about 55 KB, and a game that ships only Opus should still be able to drop FLAC.

## Consequences

Without the tags nothing changes. With them, sources in those formats lose what only software decoding gives: live bus effects and sample-locked streaming, and playback at all where the platform does not read the format.

Related: [the decoders themselves](2026-12-23-sound-streaming-opus-flac-wav-4423.md).

## Verification

`TestSizeTagsLeaveDecodersOut` lists the js/wasm dependencies of `pkg/sound` under each tag. `TestLeftOutDecodersFallBackToThePlatform` runs with all three tags set, in its own step of `ci.yml`, and checks that effects, music and interactive clips reach the platform with their bytes unchanged. Tests that need a FLAC or Opus fixture skip themselves in a build without that decoder, and the files that test Ogg Vorbis are left out with it.
