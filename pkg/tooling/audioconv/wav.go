package audioconv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	"github.com/nsgo-dev/nsgo-game/internal/wavsmpl"
	"github.com/nsgo-dev/nsgo-game/pkg/lfs"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// maxWAVChunkSize caps a single WAVE chunk the decoder will buffer, so a malformed
// or hostile header cannot exhaust memory before the stream is known to be short.
const maxWAVChunkSize = 256 << 20

// wavChunkPrealloc is the largest buffer readWAVChunk allocates before the stream has delivered any bytes.
const wavChunkPrealloc = 64 << 10

// wavExtensibleFmtSize is the size of a WAVE_FORMAT_EXTENSIBLE fmt chunk, the longest fmt chunk the decoder reads fields from.
const wavExtensibleFmtSize = 40

const (
	waveFormatPCM        uint16 = 1
	waveFormatIEEEFloat  uint16 = 3
	waveFormatExtensible uint16 = 0xFFFE
)

// KSDATAFORMAT_SUBTYPE_PCM and KSDATAFORMAT_SUBTYPE_IEEE_FLOAT GUIDs (little-endian).
var (
	guidSubformatPCM = [16]byte{
		0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00,
		0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71,
	}
	guidSubformatIEEEFloat = [16]byte{
		0x03, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00,
		0x80, 0x00, 0x00, 0xAA, 0x00, 0x38, 0x9B, 0x71,
	}
)

// ReadWAVFile reads and decodes a WAV file from disk. A Git LFS pointer whose content was not fetched is reported as the *loaderr.Error lfs.ContentErrorFile returns for path.
func ReadWAVFile(path string) (*Buffer, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf, err := DecodeWAV(f)
	return buf, loaderr.WithFile(err, path)
}

// WriteWAVFile encodes buf as a 16-bit PCM WAV file at path.
func WriteWAVFile(path string, buf *Buffer) error {
	var out bytes.Buffer
	if err := EncodeWAV(&out, buf); err != nil {
		return err
	}
	return os.WriteFile(path, out.Bytes(), 0o644)
}

// DecodeWAV reads a RIFF/WAVE stream containing 8-bit unsigned, 16-bit signed, 24-bit signed, 32-bit signed, or 32-bit/64-bit IEEE float PCM audio of 1 to MaxChannels channels. A signed n-bit sample v becomes v / 2^(n-1), so EncodeWAV writes every sample of a 16-bit stream back as the value it was read from. The channel mask of a WAVE_FORMAT_EXTENSIBLE stream of more than two channels becomes the Buffer's ChannelMask, keeping its defined speaker bits and no more of them than there are channels. The first forward loop of a smpl chunk becomes the Buffer's Loop when it lies inside the audio. A stream that is a Git LFS pointer whose content was not fetched is reported as lfs.ContentError reports it, rather than as a stream that is not RIFF/WAVE.
func DecodeWAV(r io.Reader) (*Buffer, error) {
	var header [12]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, fmt.Errorf("audioconv: wav header: %w", err)
	}
	if string(header[0:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		// Read one byte past the pointer limit, so a longer stream is never mistaken for a pointer.
		rest, _ := io.ReadAll(io.LimitReader(r, lfs.PointerPrefixSize-int64(len(header))+1))
		if err := lfs.ContentError(append(header[:], rest...)); err != nil {
			return nil, err
		}
		return nil, errors.New("audioconv: not a RIFF/WAVE stream")
	}

	var (
		hasFmt        bool
		audioFormat   uint16
		channels      uint16
		sampleRate    uint32
		bitsPerSample uint16
		channelMask   uint32

		hasData bool
		rawData []byte

		loop    wavsmpl.Loop
		hasLoop bool
	)

	var chunkHdr [8]byte
	for {
		_, err := io.ReadFull(r, chunkHdr[:])
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("audioconv: wav chunk header: %w", err)
		}
		id := string(chunkHdr[0:4])
		size := binary.LittleEndian.Uint32(chunkHdr[4:8])

		switch id {
		case "fmt ":
			if size < 16 {
				return nil, fmt.Errorf("audioconv: fmt chunk too small (%d bytes)", size)
			}
			if size > maxWAVChunkSize {
				return nil, fmt.Errorf("audioconv: fmt chunk of %d bytes exceeds the %d-byte limit", size, maxWAVChunkSize)
			}
			// The decoder reads at most the 40 bytes of a WAVE_FORMAT_EXTENSIBLE header; the rest of a longer chunk is skipped rather than buffered, since its size is untrusted.
			var fmtBuf [wavExtensibleFmtSize]byte
			chunk := fmtBuf[:min(size, wavExtensibleFmtSize)]
			if _, err := io.ReadFull(r, chunk); err != nil {
				return nil, fmt.Errorf("audioconv: fmt chunk: %w", err)
			}
			if _, err := io.CopyN(io.Discard, r, int64(size)-int64(len(chunk))); err != nil {
				return nil, fmt.Errorf("audioconv: fmt chunk: %w", err)
			}
			audioFormat = binary.LittleEndian.Uint16(chunk[0:2])
			channels = binary.LittleEndian.Uint16(chunk[2:4])
			sampleRate = binary.LittleEndian.Uint32(chunk[4:8])
			bitsPerSample = binary.LittleEndian.Uint16(chunk[14:16])
			channelMask = 0

			if audioFormat == waveFormatExtensible {
				if len(chunk) < wavExtensibleFmtSize {
					return nil, fmt.Errorf("audioconv: extensible fmt chunk too small (%d bytes)", len(chunk))
				}
				channelMask = binary.LittleEndian.Uint32(chunk[20:24])
				var subGUID [16]byte
				copy(subGUID[:], chunk[24:40])
				switch subGUID {
				case guidSubformatPCM:
					audioFormat = waveFormatPCM
				case guidSubformatIEEEFloat:
					audioFormat = waveFormatIEEEFloat
				default:
					return nil, errors.New("audioconv: unsupported WAVE_FORMAT_EXTENSIBLE subformat")
				}
			}
			hasFmt = true

		case "data":
			// The chunk size is untrusted: bound it, and grow the buffer with the bytes that arrive rather than allocating the declared size, so a short or hostile stream cannot ask for hundreds of megabytes it does not hold.
			if size > maxWAVChunkSize {
				return nil, fmt.Errorf("audioconv: data chunk of %d bytes exceeds the %d-byte limit", size, maxWAVChunkSize)
			}
			var err error
			if rawData, err = readWAVChunk(r, size); err != nil {
				return nil, fmt.Errorf("audioconv: data chunk: %w", err)
			}
			hasData = true

		case "smpl":
			// Loop points are optional metadata: a chunk too large to be a sampler chunk with a few loops (wavsmpl.MaxSize) is skipped, as an unknown chunk is.
			if size > wavsmpl.MaxSize || hasLoop {
				if _, err := io.CopyN(io.Discard, r, int64(size)); err != nil {
					return nil, fmt.Errorf("audioconv: skip chunk %q: %w", id, err)
				}
				break
			}
			chunk := make([]byte, size)
			if _, err := io.ReadFull(r, chunk); err != nil {
				return nil, fmt.Errorf("audioconv: smpl chunk: %w", err)
			}
			loop, hasLoop = wavsmpl.Parse(chunk)

		default:
			if _, err := io.CopyN(io.Discard, r, int64(size)); err != nil {
				return nil, fmt.Errorf("audioconv: skip chunk %q: %w", id, err)
			}
		}

		// RIFF chunks are padded to an even byte boundary.
		if size%2 == 1 {
			var pad [1]byte
			if _, err := io.ReadFull(r, pad[:]); err != nil && err != io.EOF {
				return nil, fmt.Errorf("audioconv: chunk pad: %w", err)
			}
		}
	}

	if !hasFmt {
		return nil, errors.New("audioconv: wav missing fmt chunk")
	}
	if !hasData {
		return nil, errors.New("audioconv: wav missing data chunk")
	}
	if sampleRate == 0 {
		return nil, errors.New("audioconv: wav sample rate is 0")
	}
	if channels < 1 || channels > MaxChannels {
		return nil, fmt.Errorf("audioconv: unsupported channel count %d (want 1 to %d)", channels, MaxChannels)
	}

	samples, err := decodePCMSamples(rawData, audioFormat, bitsPerSample, int(channels))
	if err != nil {
		return nil, err
	}
	out := &Buffer{
		SampleRate:  int(sampleRate),
		Channels:    int(channels),
		ChannelMask: fileChannelMask(channelMask, int(channels)),
		Samples:     samples,
	}
	if hasLoop && loop.Within(out.Frames()) {
		out.Loop = &Loop{Start: loop.Start, End: loop.End}
	}
	return out, nil
}

// readWAVChunk reads a chunk body of the declared size. It starts with a buffer of at most wavChunkPrealloc bytes and doubles it, never past size, only once the stream has filled it, so memory follows the bytes that arrive rather than the size a header claims. It returns io.ErrUnexpectedEOF when the stream ends first.
func readWAVChunk(r io.Reader, size uint32) ([]byte, error) {
	buf := make([]byte, 0, min(size, wavChunkPrealloc))
	for uint32(len(buf)) < size {
		if len(buf) == cap(buf) {
			grown := make([]byte, len(buf), min(uint64(size), 2*uint64(cap(buf))))
			copy(grown, buf)
			buf = grown
		}
		n, err := io.ReadFull(r, buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if err == io.EOF {
			return nil, io.ErrUnexpectedEOF
		}
		if err != nil {
			return nil, err
		}
	}
	return buf, nil
}

func decodePCMSamples(raw []byte, audioFormat, bitsPerSample uint16, channels int) ([]float64, error) {
	bytesPerSample := int(bitsPerSample) / 8
	if bitsPerSample%8 != 0 || bytesPerSample == 0 {
		return nil, fmt.Errorf("audioconv: unsupported bit depth %d", bitsPerSample)
	}
	frameSize := bytesPerSample * channels
	if len(raw)%frameSize != 0 {
		return nil, fmt.Errorf("audioconv: data length %d is not aligned to frame size %d", len(raw), frameSize)
	}
	count := len(raw) / bytesPerSample
	out := make([]float64, count)

	switch audioFormat {
	case waveFormatPCM:
		switch bitsPerSample {
		case 8:
			for i, b := range raw {
				out[i] = (float64(b) - 128.0) / 128.0
			}
		case 16:
			for i := range count {
				off := i * 2
				v := int16(binary.LittleEndian.Uint16(raw[off : off+2]))
				out[i] = float64(v) / 32768.0
			}
		case 24:
			for i := range count {
				off := i * 3
				u := uint32(raw[off]) | uint32(raw[off+1])<<8 | uint32(raw[off+2])<<16
				// Sign-extend 24-bit signed integer via arithmetic shift.
				v := int32(u<<8) >> 8
				out[i] = float64(v) / 8388608.0
			}
		case 32:
			for i := range count {
				off := i * 4
				v := int32(binary.LittleEndian.Uint32(raw[off : off+4]))
				out[i] = float64(v) / 2147483648.0
			}
		default:
			return nil, fmt.Errorf("audioconv: unsupported PCM bit depth %d", bitsPerSample)
		}

	case waveFormatIEEEFloat:
		switch bitsPerSample {
		case 32:
			for i := range count {
				off := i * 4
				bits := binary.LittleEndian.Uint32(raw[off : off+4])
				out[i] = float64(math.Float32frombits(bits))
			}
		case 64:
			for i := range count {
				off := i * 8
				bits := binary.LittleEndian.Uint64(raw[off : off+8])
				out[i] = math.Float64frombits(bits)
			}
		default:
			return nil, fmt.Errorf("audioconv: unsupported IEEE float bit depth %d", bitsPerSample)
		}

	default:
		return nil, fmt.Errorf("audioconv: unsupported WAV audio format %d", audioFormat)
	}

	return out, nil
}

// EncodeWAV writes buf as a 16-bit signed little-endian PCM RIFF/WAVE stream, followed by a smpl chunk holding buf.Loop as a forward loop that repeats forever when it is set. It is EncodeWAVBits with 16 bits: mono and stereo use the plain PCM fmt chunk, more channels use WAVE_FORMAT_EXTENSIBLE with buf.ChannelMask, and a sample s becomes round(s * 32768), clamped to [-32768, 32767], the inverse of DecodeWAV's scale.
func EncodeWAV(w io.Writer, buf *Buffer) error {
	return EncodeWAVBits(w, buf, 16)
}

// EncodeWAVBits writes buf as an integer PCM RIFF/WAVE stream with bits bits per sample, followed by a smpl chunk holding buf.Loop as a forward loop that repeats forever when it is set. bits is 8 (unsigned, silence at 128), 16, 24 or 32 (signed little-endian), the integer widths DecodeWAV reads. Mono and stereo use the plain PCM fmt chunk; more channels use WAVE_FORMAT_EXTENSIBLE with buf.ChannelMask.
//
// Every width scales a sample s to round(s * 2^(bits-1)), the inverse of DecodeWAV's scale for that width, so decoding such a file and encoding it again at the same width returns the same bytes. Samples outside [-1, 1], including infinities, clamp to the width's lowest or highest code instead of wrapping, and NaN writes silence. A data chunk of odd length, which 8- and 24-bit mono audio of an odd frame count has, is followed by the pad byte RIFF requires.
func EncodeWAVBits(w io.Writer, buf *Buffer, bits int) error {
	switch bits {
	case 8, 16, 24, 32:
	default:
		return fmt.Errorf("audioconv: unsupported PCM bit depth %d for encoding (want 8, 16, 24 or 32)", bits)
	}
	if err := buf.Validate(); err != nil {
		return err
	}
	bytesPerSample := bits / 8

	extensible := buf.Channels > 2
	fmtSize := 16
	if extensible {
		fmtSize = wavExtensibleFmtSize
	}
	hdr := make([]byte, 12+8+fmtSize+8)

	var smpl []byte
	if buf.Loop != nil {
		smpl = wavsmpl.Chunk(buf.SampleRate, wavsmpl.Loop{Start: buf.Loop.Start, End: buf.Loop.End})
	}
	dataSize64 := uint64(len(buf.Samples)) * uint64(bytesPerSample)
	pad := dataSize64 % 2
	if dataSize64 > math.MaxUint32-uint64(len(hdr)-8)-pad-uint64(len(smpl)) {
		return errors.New("audioconv: audio buffer exceeds 4 GiB RIFF WAV limit")
	}
	dataSize := uint32(dataSize64)
	riffSize := uint32(len(hdr)-8) + dataSize + uint32(pad) + uint32(len(smpl))
	blockAlign := uint16(buf.Channels * bytesPerSample)
	byteRate := uint32(buf.SampleRate) * uint32(blockAlign)

	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], riffSize)
	copy(hdr[8:12], "WAVE")

	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], uint32(fmtSize))
	f := hdr[20 : 20+fmtSize]
	binary.LittleEndian.PutUint16(f[0:2], waveFormatPCM)
	binary.LittleEndian.PutUint16(f[2:4], uint16(buf.Channels))
	binary.LittleEndian.PutUint32(f[4:8], uint32(buf.SampleRate))
	binary.LittleEndian.PutUint32(f[8:12], byteRate)
	binary.LittleEndian.PutUint16(f[12:14], blockAlign)
	binary.LittleEndian.PutUint16(f[14:16], uint16(bits))
	if extensible {
		binary.LittleEndian.PutUint16(f[0:2], waveFormatExtensible)
		binary.LittleEndian.PutUint16(f[16:18], wavExtensibleFmtSize-18) // cbSize: the extension's length
		binary.LittleEndian.PutUint16(f[18:20], uint16(bits))            // valid bits per sample
		binary.LittleEndian.PutUint32(f[20:24], buf.ChannelMask)
		copy(f[24:40], guidSubformatPCM[:])
	}

	d := hdr[20+fmtSize:]
	copy(d[0:4], "data")
	binary.LittleEndian.PutUint32(d[4:8], dataSize)

	if _, err := w.Write(hdr); err != nil {
		return fmt.Errorf("audioconv: write wav header: %w", err)
	}

	// Write PCM samples in chunks to keep allocations small.
	const chunkSamples = 4096
	var pcm [chunkSamples * 4]byte
	for i := 0; i < len(buf.Samples); i += chunkSamples {
		end := min(i+chunkSamples, len(buf.Samples))
		src := buf.Samples[i:end]
		switch bits {
		case 8:
			for j, s := range src {
				pcm[j] = byte(quantizePCM(s, 1<<7) + 128)
			}
		case 16:
			for j, s := range src {
				binary.LittleEndian.PutUint16(pcm[j*2:], uint16(quantizeInt16(s)))
			}
		case 24:
			for j, s := range src {
				v := quantizePCM(s, 1<<23)
				pcm[j*3], pcm[j*3+1], pcm[j*3+2] = byte(v), byte(v>>8), byte(v>>16)
			}
		case 32:
			for j, s := range src {
				binary.LittleEndian.PutUint32(pcm[j*4:], uint32(quantizePCM(s, 1<<31)))
			}
		}
		if _, err := w.Write(pcm[:len(src)*bytesPerSample]); err != nil {
			return fmt.Errorf("audioconv: write wav data: %w", err)
		}
	}
	if pad != 0 {
		if _, err := w.Write([]byte{0}); err != nil {
			return fmt.Errorf("audioconv: write wav data pad: %w", err)
		}
	}
	if smpl != nil {
		if _, err := w.Write(smpl); err != nil {
			return fmt.Errorf("audioconv: write wav smpl chunk: %w", err)
		}
	}
	return nil
}

// quantizeInt16 maps s to a 16-bit sample on DecodeWAV's scale, round(s * 32768) clamped to [-32768, 32767], so every sample decoded from 16-bit PCM encodes back to the value it came from. NaN becomes 0.
func quantizeInt16(s float64) int16 {
	if math.IsNaN(s) {
		return 0
	}
	return int16(min(max(math.Round(s*32768), math.MinInt16), math.MaxInt16))
}

// quantizePCM returns round(s * scale) clamped to the signed integer range [-scale, scale-1], where scale is 2^(bits-1) for a bits-wide sample; NaN is 0.
func quantizePCM(s, scale float64) int32 {
	if math.IsNaN(s) {
		return 0
	}
	v := math.Round(s * scale)
	if v >= scale {
		return int32(scale - 1)
	}
	if v < -scale {
		return int32(-scale)
	}
	return int32(v)
}
