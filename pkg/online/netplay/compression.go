package netplay

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"sync"

	"github.com/klauspost/compress/flate"
)

const (
	// DefaultCompressionMinSize is the minimum payload size in bytes that transports compress when CompressionConfig.Enabled is true and MinSize is zero.
	DefaultCompressionMinSize = 256

	// maxPooledCompressBuf caps the capacity of buffers returned to compressBufPool so an occasional multi-megabyte message does not pin large buffers indefinitely.
	maxPooledCompressBuf = 64 << 10

	// compressScratchSize is the stack/pooled chunk size used while copying inflated bytes under an output cap.
	compressScratchSize = 4096
)

// ErrDecompressionLimit is returned when an inflated payload exceeds its configured maximum size.
var ErrDecompressionLimit = errors.New("netplay: inflated payload exceeds cap")

// CompressionConfig controls optional payload deflate compression.
//
// On transports (Auth.Compression, DialOptions.Compression, RelayTransportConfig.Compression, and SetCompression), compression is opt-in: the zero value leaves outgoing compression disabled while UDP and relay receivers still inflate compressed packets sent by peers. Setting Enabled to true compresses outgoing messages of at least MinSize bytes (DefaultCompressionMinSize when zero) whenever deflate strictly reduces their size, and enables RFC 7692 permessage-deflate negotiation on WebSocket transports.
type CompressionConfig struct {
	// Enabled turns on outgoing compression on transports and RFC 7692 permessage-deflate negotiation on WebSocket transports.
	Enabled bool
	// MinSize is the smallest payload in bytes eligible for compression. On transports, zero defaults to DefaultCompressionMinSize (256) when Enabled is true.
	MinSize int
	// MaxInflated caps the uncompressed size in bytes accepted by a decoder to defend against decompression bombs. Zero uses the transport's own payload ceiling.
	MaxInflated int
	// Level is the compress/flate level from 1 (BestSpeed) to 9 (BestCompression); zero uses flate.DefaultCompression.
	Level int
}

// Validate reports an error unless MinSize and MaxInflated are non-negative and Level is a deflate level from 0 to 9.
func (c CompressionConfig) Validate() error {
	if c.MinSize < 0 || c.MaxInflated < 0 {
		return fmt.Errorf("netplay: invalid compression limits")
	}
	if c.Level < 0 || c.Level > 9 {
		return fmt.Errorf("netplay: invalid compression level")
	}
	return nil
}

func (c CompressionConfig) effectiveMinSize() int {
	if c.MinSize <= 0 {
		return DefaultCompressionMinSize
	}
	return c.MinSize
}

func (c CompressionConfig) effectiveMaxInflated(ceiling int) int {
	if c.MaxInflated > 0 && c.MaxInflated < ceiling {
		return c.MaxInflated
	}
	return ceiling
}

func (c CompressionConfig) effectiveLevel() int {
	if c.Level == 0 {
		return flate.DefaultCompression
	}
	return c.Level
}

var (
	// flateWriterPools caches *flate.Writer instances per level: index 0 is flate.DefaultCompression, indices 1..9 are levels 1..9.
	flateWriterPools [10]sync.Pool
	flateReaderPool  sync.Pool
	compressBufPool  sync.Pool
	scratchBufPool   sync.Pool
	bytesReaderPool  sync.Pool
	wsFlatePool      sync.Pool
)

// emptyFlateReader is a stateless io.Reader + io.ByteReader that immediately returns io.EOF,
// allowing pooled flate readers to release their reference to the previous payload without allocating.
type emptyFlateReader struct{}

func (emptyFlateReader) Read([]byte) (int, error) { return 0, io.EOF }
func (emptyFlateReader) ReadByte() (byte, error)  { return 0, io.EOF }

var emptyFlateSrc emptyFlateReader

func flateWriterPoolIndex(level int) int {
	if level >= 1 && level <= 9 {
		return level
	}
	return 0
}

func getFlateWriter(dst io.Writer, level int) (*flate.Writer, error) {
	idx := flateWriterPoolIndex(level)
	if v := flateWriterPools[idx].Get(); v != nil {
		w := v.(*flate.Writer)
		w.Reset(dst)
		return w, nil
	}
	return flate.NewWriter(dst, level)
}

func putFlateWriter(w *flate.Writer, level int) {
	if w == nil {
		return
	}
	w.Reset(io.Discard)
	flateWriterPools[flateWriterPoolIndex(level)].Put(w)
}

func getFlateReader(src io.Reader) io.ReadCloser {
	if v := flateReaderPool.Get(); v != nil {
		r := v.(io.ReadCloser)
		if resetter, ok := r.(flate.Resetter); ok && resetter.Reset(src, nil) == nil {
			return r
		}
	}
	return flate.NewReader(src)
}

func putFlateReader(r io.ReadCloser) {
	if r == nil {
		return
	}
	if resetter, ok := r.(flate.Resetter); ok {
		if resetter.Reset(emptyFlateSrc, nil) == nil {
			flateReaderPool.Put(r)
		}
	}
}

func getCompressBuf() *bytes.Buffer {
	if v := compressBufPool.Get(); v != nil {
		b := v.(*bytes.Buffer)
		b.Reset()
		return b
	}
	return new(bytes.Buffer)
}

func putCompressBuf(b *bytes.Buffer) {
	if b == nil {
		return
	}
	if b.Cap() > maxPooledCompressBuf {
		return
	}
	b.Reset()
	compressBufPool.Put(b)
}

func getScratchBuf() *[]byte {
	if v := scratchBufPool.Get(); v != nil {
		return v.(*[]byte)
	}
	b := make([]byte, compressScratchSize)
	return &b
}

func putScratchBuf(b *[]byte) {
	if b != nil {
		scratchBufPool.Put(b)
	}
}

// CompressPayload compresses payload when it meets MinSize, returning the payload (compressed only when deflate strictly reduces its size) and whether compression was applied.
func CompressPayload(c CompressionConfig, p []byte) ([]byte, bool, error) {
	if err := c.Validate(); err != nil {
		return nil, false, err
	}
	if len(p) < c.MinSize {
		return slices.Clone(p), false, nil
	}
	level := c.effectiveLevel()
	buf := getCompressBuf()
	defer putCompressBuf(buf)

	w, err := getFlateWriter(buf, level)
	if err != nil {
		return nil, false, err
	}
	if _, err := w.Write(p); err != nil {
		putFlateWriter(w, level)
		return nil, false, err
	}
	if err := w.Close(); err != nil {
		putFlateWriter(w, level)
		return nil, false, err
	}
	putFlateWriter(w, level)

	if buf.Len() >= len(p) {
		return slices.Clone(p), false, nil
	}
	return slices.Clone(buf.Bytes()), true, nil
}

// compressForTransport compresses p for a datagram transport when c.Enabled is true and p meets c.effectiveMinSize(), returning p untouched when compression is disabled, skipped, or does not shrink the payload.
func compressForTransport(c CompressionConfig, p []byte) ([]byte, bool) {
	if !c.Enabled || c.Validate() != nil || len(p) < c.effectiveMinSize() {
		return p, false
	}
	level := c.effectiveLevel()
	buf := getCompressBuf()
	defer putCompressBuf(buf)

	w, err := getFlateWriter(buf, level)
	if err != nil {
		return p, false
	}
	if _, err := w.Write(p); err != nil {
		putFlateWriter(w, level)
		return p, false
	}
	if err := w.Close(); err != nil {
		putFlateWriter(w, level)
		return p, false
	}
	putFlateWriter(w, level)

	if buf.Len() >= len(p) {
		return p, false
	}
	return slices.Clone(buf.Bytes()), true
}

// DecompressPayload inflates a raw deflate payload with an output cap of max bytes (0 means unbounded). It stops reading as soon as output reaches max+1 bytes so a decompression bomb cannot allocate unbounded memory.
func DecompressPayload(p []byte, max int) ([]byte, error) {
	if max < 0 {
		return nil, fmt.Errorf("netplay: invalid compression limits")
	}
	var br *bytes.Reader
	if v := bytesReaderPool.Get(); v != nil {
		br = v.(*bytes.Reader)
		br.Reset(p)
	} else {
		br = bytes.NewReader(p)
	}
	out, err := inflateBounded(br, max)
	br.Reset(nil)
	bytesReaderPool.Put(br)
	return out, err
}

func inflateBounded(src io.Reader, max int) ([]byte, error) {
	r := getFlateReader(src)
	defer putFlateReader(r)

	buf := getCompressBuf()
	defer putCompressBuf(buf)

	scratchPtr := getScratchBuf()
	defer putScratchBuf(scratchPtr)
	scratch := *scratchPtr

	if max > 0 {
		limit := int64(max)
		if limit < math.MaxInt64 {
			limit++
		}
		var written int64
		for written < limit {
			chunk := scratch
			if rem := limit - written; rem < int64(len(chunk)) {
				chunk = chunk[:rem]
			}
			n, err := r.Read(chunk)
			if n > 0 {
				buf.Write(chunk[:n])
				written += int64(n)
				if buf.Len() > max {
					return nil, ErrDecompressionLimit
				}
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
		}
	} else {
		for {
			n, err := r.Read(scratch)
			if n > 0 {
				buf.Write(scratch[:n])
			}
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
		}
	}
	if err := r.Close(); err != nil {
		return nil, err
	}
	return slices.Clone(buf.Bytes()), nil
}

// wsFlateSyncTail is the 4-byte sync-flush trailer stripped by RFC 7692 §7.2.1.
var wsFlateSyncTail = [4]byte{0x00, 0x00, 0xff, 0xff}

// wsFlateDecodeTail appends the RFC 7692 §7.2.2 4-byte sync-flush trailer plus an empty final stored deflate block (BFINAL=1, BTYPE=00, LEN=0, NLEN=0xFFFF) so compress/flate's reader terminates cleanly with io.EOF.
var wsFlateDecodeTail = [9]byte{0x00, 0x00, 0xff, 0xff, 0x01, 0x00, 0x00, 0xff, 0xff}

// wsFlateReader streams data followed by wsFlateDecodeTail without copying data. Implementing io.ByteReader satisfies flate.Reader directly so compress/flate does not allocate an internal bufio.Reader per message.
type wsFlateReader struct {
	data    []byte
	tailPos int
}

func (r *wsFlateReader) Read(p []byte) (int, error) {
	if len(r.data) > 0 {
		n := copy(p, r.data)
		r.data = r.data[n:]
		return n, nil
	}
	if r.tailPos < len(wsFlateDecodeTail) {
		n := copy(p, wsFlateDecodeTail[r.tailPos:])
		r.tailPos += n
		return n, nil
	}
	return 0, io.EOF
}

func (r *wsFlateReader) ReadByte() (byte, error) {
	if len(r.data) > 0 {
		b := r.data[0]
		r.data = r.data[1:]
		return b, nil
	}
	if r.tailPos < len(wsFlateDecodeTail) {
		b := wsFlateDecodeTail[r.tailPos]
		r.tailPos++
		return b, nil
	}
	return 0, io.EOF
}

// compressWSMessage compresses a WebSocket message payload according to RFC 7692 §7.2.1 (permessage-deflate with no_context_takeover). It returns p untouched with compressed=false when compression is disabled, below MinSize, or does not shrink p.
func compressWSMessage(c CompressionConfig, p []byte) ([]byte, bool) {
	if !c.Enabled || c.Validate() != nil || len(p) < c.effectiveMinSize() {
		return p, false
	}
	level := c.effectiveLevel()
	buf := getCompressBuf()
	defer putCompressBuf(buf)

	w, err := getFlateWriter(buf, level)
	if err != nil {
		return p, false
	}
	if _, err := w.Write(p); err != nil {
		putFlateWriter(w, level)
		return p, false
	}
	if err := w.Flush(); err != nil {
		putFlateWriter(w, level)
		return p, false
	}
	putFlateWriter(w, level)

	raw := buf.Bytes()
	if len(raw) < len(wsFlateSyncTail) || !bytes.Equal(raw[len(raw)-len(wsFlateSyncTail):], wsFlateSyncTail[:]) {
		return p, false
	}
	trimmed := raw[:len(raw)-len(wsFlateSyncTail)]
	if len(trimmed) >= len(p) {
		return p, false
	}
	return slices.Clone(trimmed), true
}

// decompressWSMessage inflates a WebSocket permessage-deflate message payload according to RFC 7692 §7.2.2 with a strict output cap of max bytes.
func decompressWSMessage(p []byte, max int) ([]byte, error) {
	if max <= 0 {
		return nil, fmt.Errorf("netplay: invalid compression limits")
	}
	if len(p) == 0 {
		return nil, ErrInvalidPacket
	}
	var wsr *wsFlateReader
	if v := wsFlatePool.Get(); v != nil {
		wsr = v.(*wsFlateReader)
		wsr.data = p
		wsr.tailPos = 0
	} else {
		wsr = &wsFlateReader{data: p}
	}
	out, err := inflateBounded(wsr, max)
	wsr.data = nil
	wsr.tailPos = 0
	wsFlatePool.Put(wsr)
	return out, err
}
