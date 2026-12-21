# Agent Note: Pure-Go Ogg Vorbis decoding and streamed software music

Status: implemented

## Problem

Games and tools could only use WAV, AAC or MP3: NSGo's platform players decode those, but not Ogg Vorbis on every target, and nothing in Go decoded it, so `pkg/sound` passed Ogg data to players that could not read it, `audioconv.ConvertFile` and its importers (`game audio`, `game assets`, the editor's `asset_read`) refused `.ogg`, and the software output decoded only WAV. A long music track decoded whole would also cost tens of megabytes of PCM (issue #4132).

## Decision

`internal/oggvorbis` decodes Ogg Vorbis in pure Go: an Ogg page and packet reader written from RFC 3533 (CRC check and resync, lost-page gaps, multiplexed streams skipped by serial, chained streams that keep one format) and a Vorbis I decoder ported from `github.com/jfreymuth/vorbis` v1.0.2 (MIT, licence in the package) and reworked for bounded, panic-free decoding of hostile input. `Reader` decodes as it reads; `DecodeAll` decodes a whole file.

- **Trimming like libvorbisfile**: output is trimmed at both ends by granule positions. To trim the start, `Reader` reads the packets up to the first granule position ahead as compressed bytes (at most `maxHeldBytes`), counts the frames they decode to from their block sizes, and drops the excess from the start, or from the end on a stream whose first granule page is also its last. It never holds more than one packet of PCM.
- **Invalid audio packets are skipped without resetting the overlap**, as libvorbis refuses them before touching its state; a gap from a lost page resets it.
- **`pkg/sound`**: `DecodeOgg` and `OggStream` expose decoding. With software output, `Music.Play`/`PlayLooped` stream an in-memory Ogg track: `startStreamVoice` gives the voice an `rtStream`, a single-producer single-consumer ring of at least half a second, filled by a goroutine that polls rather than being woken, so the audio thread only does atomic loads and stores and never allocates. Looping reopens the source and skips to the loop frame. The goroutine exits when the voice is stopped or its slot's `doneGen` passes its generation, and a decode error ends the track through `Music.OnError`. `LoadEffect` decodes Ogg effects whole. Without software output, `Mixer.platformSource` transcodes Ogg data to 16-bit WAV before `audio.NewPlayer`/`audio.LoadSound`, so bus effect chains apply to it as to any WAV.
- **`audioconv`**: `DecodeOgg`, plus `Decode`/`ReadFile`, which sniff the `OggS` capture pattern, back `ConvertFile`, `game audio`, `game assets` audio targets and `asset_read`. More than two channels fold to stereo (`oggvorbis.Stereo`), because the mixer and `audioconv.Buffer` carry mono or stereo only.

## Verification

Ten committed vectors (`internal/oggvorbis/testdata`, kept out of the module zip by a stub `go.mod`) cover mono, stereo and 5.1, 8 to 96 kHz, block sizes 256 to 2048, and libvorbis and ffmpeg encoders; each must match libvorbisfile's 16-bit output within 2 LSB at the exact length. Two LSB rather than one because floor 0 follows libvorbis's table approximations less closely. The nightly fuzz job decodes Xiph's test vectors against sox (libvorbisfile) and fuzzes `FuzzDecode` and `FuzzDecodeOgg`. `pkg/sound` tests check that streamed output equals the fully decoded voice sample for sample, including loops, and that the goroutine exits.

## Alternatives considered

### Import `github.com/jfreymuth/oggvorbis` as a module

Its strongest argument is that it is a maintained, small, pure-Go decoder. It was rejected because the change was to add no `go.mod` requirement; the codec was ported with its licence, and the container reader written from the RFC so resync, gaps, multiplexed and chained streams are handled in one place under this repository's tests.

### Decode the whole track before playing on software output

Simplest, and it reuses the `rtPCM` voice path unchanged. Rejected for music because a few minutes of stereo float32 is tens of megabytes per track, the cost the issue asks to avoid; effects, which are short, still decode whole.

### Wake the decoding goroutine from the audio thread through a channel

It would refill the ring sooner after a read. Rejected because a channel send can block or take a lock on the audio thread, which `rtEngine.render` must never do; polling every half chunk (about 46 ms at 22050 Hz) keeps the ring far ahead of playback.

### Hold decoded PCM while looking for the first granule position

The first version did this. It held a whole page of PCM, several seconds for low-bitrate files, so streaming memory depended on how the encoder paged the file; counting frames from block sizes gives the same trim from the compressed packets.

## Consequences

- Benefit: Ogg Vorbis plays on every target and in every audio tool without new dependencies, and streamed music holds its compressed file, a 16 Ki-frame-or-so ring and one packet of PCM.
- Cost: chained files whose links change sample rate or channel count stop with `ErrFormatChange` instead of resampling; without software output a transcoded Ogg track is held whole as WAV by the platform player; each loop pass re-parses the setup header (under a megabyte of short-lived allocation for low-bitrate files).
- MP3 and Opus are still not decoded in Go.
