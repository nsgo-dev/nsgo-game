package ktx2

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/klauspost/compress/zlib"
	"github.com/klauspost/compress/zstd"
)

// Zstandard and ZLIB supercompression helpers for KTX2 level payloads
// (SupercompressionZstandard = 2, SupercompressionZLIB = 3).

const (
	zstdMagic            uint32 = 0xFD2FB528
	zstdSkippableMagicLo uint32 = 0x184D2A50
	zstdMaxWindowSize    uint64 = 128 * 1024 * 1024 // 128 MiB safety cap
)

var (
	zstdDecOnce sync.Once
	zstdDec     *zstd.Decoder
	zstdDecErr  error
)

func sharedZstdDecoder() (*zstd.Decoder, error) {
	zstdDecOnce.Do(func() {
		zstdDec, zstdDecErr = zstd.NewReader(
			nil,
			zstd.WithDecoderMaxWindow(zstdMaxWindowSize),
			zstd.WithDecodeAllCapLimit(true),
		)
	})
	return zstdDec, zstdDecErr
}

// decompressZstd decodes one or more concatenated RFC 8878 Zstandard frames
// (skipping skippable frames) while enforcing a strict maximum output size.
func decompressZstd(src []byte, maxOut uint64) ([]byte, error) {
	if len(src) < 4 {
		return nil, errors.New("ktx2/zstd: truncated frame")
	}
	dec, err := sharedZstdDecoder()
	if err != nil {
		return nil, fmt.Errorf("ktx2/zstd: %w", err)
	}
	out := make([]byte, 0, maxOut)
	out, err = dec.DecodeAll(src, out)
	if err != nil {
		return nil, fmt.Errorf("ktx2/zstd: %w", err)
	}
	return out, nil
}

var (
	zlibReaderPool sync.Pool
	zlibWriterPool sync.Pool
)

func compressZLIB(data []byte) ([]byte, error) {
	var zbuf bytes.Buffer
	zw, _ := zlibWriterPool.Get().(*zlib.Writer)
	if zw == nil {
		zw = zlib.NewWriter(&zbuf)
	} else {
		zw.Reset(&zbuf)
	}
	_, writeErr := zw.Write(data)
	closeErr := zw.Close()
	zw.Reset(io.Discard)
	zlibWriterPool.Put(zw)
	if writeErr != nil {
		return nil, writeErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	return zbuf.Bytes(), nil
}

func decompressZLIB(src []byte, maxOut uint64) ([]byte, error) {
	br := bytes.NewReader(src)
	var zr io.ReadCloser
	var err error
	if pooled := zlibReaderPool.Get(); pooled != nil {
		if resetter, ok := pooled.(zlib.Resetter); ok {
			if err = resetter.Reset(br, nil); err == nil {
				zr = pooled.(io.ReadCloser)
			}
		}
	}
	if zr == nil {
		zr, err = zlib.NewReader(br)
		if err != nil {
			return nil, fmt.Errorf("ktx2/zlib: %w", err)
		}
	}
	// One buffer sized for the whole level, plus one byte to detect overflow, instead of io.ReadAll's repeated growth.
	out := make([]byte, maxOut+1)
	n, readErr := io.ReadFull(zr, out)
	closeErr := zr.Close()
	if readErr == io.ErrUnexpectedEOF || readErr == io.EOF {
		if closeErr != nil {
			return nil, fmt.Errorf("ktx2/zlib: %w", closeErr)
		}
		zlibReaderPool.Put(zr)
		return out[:n], nil
	}
	if readErr != nil {
		return nil, fmt.Errorf("ktx2/zlib: %w", readErr)
	}
	zlibReaderPool.Put(zr)
	if uint64(n) > maxOut {
		return nil, fmt.Errorf("ktx2/zlib: decompressed output exceeds limit %d", maxOut)
	}
	return out[:n], nil
}
