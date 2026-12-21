# Agent Note: audioconv writes 8-, 24- and 32-bit PCM WAV

Status: implemented

## Problem

`audioconv.DecodeWAV` in `pkg/tooling/audioconv/wav.go` reads 8-bit unsigned and 16-, 24- and 32-bit signed PCM, but `EncodeWAV` hardcoded 16 bits (#4134). Tools that target retro or size-constrained games, which ship 8-bit unsigned PCM, had to write the RIFF header and quantize samples themselves, including the unsigned offset and clamping.

## Decision

`EncodeWAVBits(w io.Writer, buf *Buffer, bits int) error` writes integer PCM at 8, 16, 24 or 32 bits, the integer widths `DecodeWAV` reads; `EncodeWAV` is `EncodeWAVBits(w, buf, 16)` and its bytes do not change.

- **Scale**: 8, 24 and 32 bits quantize a sample `s` to `round(s * 2^(bits-1))` clamped to `[-2^(bits-1), 2^(bits-1)-1]` (`quantizePCM`), the exact inverse of `DecodeWAV`'s divisor for that width, so decoding a file of one of these widths and encoding it again at the same width returns identical bytes. 8 bits then adds 128, so silence is 128 and the codes span 0 to 255. 16 bits keeps `quantizeInt16`'s `round(s * 32767)`, so the two 16-bit paths stay identical; making the 16-bit scale symmetric is #4131's change.
- **Out of range**: values past full scale, including infinities, clamp to the lowest or highest code; NaN writes silence, as `quantizeInt16` already did.
- **Layout**: the same 44-byte canonical header with `WAVE_FORMAT_PCM` (1) for every width, `blockAlign = channels * bits/8` and `byteRate = sampleRate * blockAlign`. A data chunk of odd length (8- or 24-bit mono with an odd frame count, which 16-bit can never produce) is followed by a zero pad byte counted in the RIFF size, so the `smpl` chunk after it stays on the even boundary RIFF requires and `DecodeWAV` reads the loop back.
- **Validation**: an unsupported width fails before anything is written.

## Alternatives considered

### An options struct (`EncodeWAVOptions{Bits: 8}`)

It leaves room for dither or float output without another function. Neither is asked for, the package has no dither, and a single integer is what every caller would set; a struct can still be added beside `EncodeWAVBits` if a second option appears.

### Use `round(s * 32768)` for 16 bits in `EncodeWAVBits` now

It would make every width exact today, but then `EncodeWAVBits(…, 16)` and `EncodeWAV` would write different bytes for the same buffer, and changing `EncodeWAV`'s output is #4131's decision, which also covers multichannel decoding. Keeping one 16-bit quantizer lets #4131 fix both paths in one place.

### `WAVE_FORMAT_EXTENSIBLE` for 24 and 32 bits

Microsoft's guidance prefers the extensible header above 16 bits, but plain PCM headers at 24 and 32 bits are what most tools write and every common reader accepts, and `DecodeWAV` reads both. The plain header keeps one layout for all widths.

## Consequences

- **Benefits**: tools can write 8-bit unsigned sound effects and lossless 24- and 32-bit masters without hand-written RIFF code, and 8-, 24- and 32-bit files pass through decode and encode unchanged.
- **Costs**: `EncodeWAVBits` at 16 bits is not yet a lossless round trip; that waits on #4131.
- **Testing**: `pkg/tooling/audioconv/wav_bits_test.go` round-trips every 8-bit byte value in mono and stereo, extreme and mid-range 24- and 32-bit values, checks header fields, clamping of ±2, ±Inf and NaN at each width, the odd-length pad with a loop, byte equality of `EncodeWAVBits(…, 16)` with `EncodeWAV`, and rejection of unsupported widths; `ExampleEncodeWAVBits` shows 8-bit output.
