# Agent Note: audioconv keeps 16-bit samples exactly and reads multichannel WAV

Status: implemented

## Problem

`pkg/tooling/audioconv` decoded a 16-bit sample `v` as `v / 32768` but encoded with `round(s * 32767)`, so a decode and encode with nothing in between shrank every sample above about half scale by one step. Asset pipelines that pass untouched audio through (Kiln's `kiln audiopack`) could not promise identical output and pre-scaled samples by 32767/32768 to compensate. `DecodeWAV` and `Buffer.Validate` also refused anything but mono and stereo, so 5.1, 7.1 and ambisonic deliveries could not even be read for a downmix (#4131).

## Decision

- **One scale in both directions**: `DecodeWAV` maps a signed n-bit sample to `v / 2^(n-1)` and `EncodeWAV` writes `round(s * 32768)` clamped to [-32768, 32767] (`quantizeInt16` in `wav.go`). Every decoded 16-bit value encodes back to itself; +1.0 clamps to 32767. Only 16-bit is written, so 24- and 32-bit need no encoder change.
- **Channel count**: a `Buffer` holds 1 to `MaxChannels` (64) channels. `Resample` and `Process` work on any of them; `ConvertChannels` still targets only mono or stereo.
- **Speaker mask**: `Buffer.ChannelMask` is a `WAVE_FORMAT_EXTENSIBLE` channel mask, exported as `Speaker*` bits; channels take its set bits in increasing order. It is defined only for more than two channels, so mono and stereo always encode as the canonical 44-byte PCM header. `DecodeWAV` keeps only the 18 defined speaker bits and no more of them than there are channels (`fileChannelMask`), so every decoded buffer passes `Validate`, which refuses masks on mono or stereo, reserved bits and more speakers than channels.
- **Encoding**: more than two channels are written as `WAVE_FORMAT_EXTENSIBLE` (40-byte fmt chunk, PCM subformat, the buffer's mask), as the format requires for that many channels.
- **Downmix** (`ConvertChannels`, `channels.go`): stereo to mono stays the mean of the two channels. A buffer of more than two channels whose mask puts every channel on front left, right or centre, LFE, back or side speakers uses the ITU-R BS.775 gains: mono `0.7071 (L + R) + C + 0.5 (Ls + Rs)`, stereo `L + 0.7071 (C + Ls)` and `R + 0.7071 (C + Rs)`, LFE dropped; 7.1's back and side pairs both take the surround gains. Any other buffer of more than two channels mixes to mono as the mean of its channels and refuses a stereo downmix.
- **Game-facing gates**: `DecodeWAV`'s refusal of more than two channels was the only guard of three paths that write audio for the game, which plays only the first two channels of a WAV. The asset generator now refuses such generated WAVs itself (`decodeUntrustedAudio` in `pkg/editor/asset_gen.go`), as it does OGG. `game assets` (`Builder.audio` in `pkg/tooling/assetbuild/build.go`) and `game audio` (`internal/gamecli/audio.go`) refuse an input of more than two channels unless `channels` asks for 1 or 2, because `Process` keeps the input's channel count when none is set and a 5.1 file would otherwise ship with its centre and surrounds silently lost.

## Alternatives considered

### Use 32767 in both directions

Also round-trips exactly, and keeps +1.0 encodable without clamping. It makes -32768 decode below -1.0 and changes every value `DecodeWAV` has returned so far, which callers and tests already depend on, while the 32768 convention is the one most DSP libraries use.

### Guess a 5.1 layout for six channels without a mask

ffmpeg and others assume a default layout per channel count, which would downmix plain-PCM six-channel files too. A six-channel file can as well be ambisonics or six stems, and a wrong guess silently drops one channel as LFE; the issue asks for BS.775 only when the mask says so, so unpositioned files fall back to the mean.

### Normalize the BS.775 gains so a downmix never exceeds full scale

Keeps loud 5.1 material from clipping when encoded. The gains would then no longer be BS.775's, and `Process` already offers peak and RMS normalization after the downmix for callers who need headroom.

### Keep the mask on mono and stereo buffers

Would preserve an unusual mono or stereo mask (for example a mono file on the left speaker) through a round trip. It would also make re-encoded mono and stereo files `WAVE_FORMAT_EXTENSIBLE` whenever the source was, while nothing in the package reads a mask for two channels or fewer.

## Consequences

- **Benefits**: untouched 16-bit audio passes through decode and encode byte for byte when the source is in the layout `EncodeWAV` writes, and multichannel deliveries can be read, resampled and downmixed.
- **Costs**: 16-bit output differs by one step from earlier releases for samples above about half scale; BS.775 downmixes of loud material can exceed full scale and clamp unless normalized; reserved or surplus mask bits of a source file are not kept.
- **Testing**: `TestMultichannelAudioNeedsADownmix` and `TestAudioRefusesMoreThanTwoChannelsWithoutADownmix` cover the refusal and the stereo downmix with `channels: 2`; `TestWAV16BitRoundTripIsBitExact` round-trips all 65536 int16 values as mono, stereo and 5.1; `TestConvertChannelsBS775Downmix` checks 5.1, 5.1 side and 7.1 against the BS.775 table; `multichannel_test.go` also covers mask normalization, `Validate`, extensible encoding and `Process`.
