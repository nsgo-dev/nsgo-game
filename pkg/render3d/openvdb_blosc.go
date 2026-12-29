package render3d

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"

	"github.com/klauspost/compress/zlib"
)

const (
	bloscHeaderSize   = 16
	bloscFlagShuffle  = 0x01
	bloscFlagMemcpyed = 0x02
	bloscFlagBitShuf  = 0x04
	bloscFlagNoSplit  = 0x10

	bloscCodecBloscLZ = 0
	bloscCodecLZ4     = 1
	bloscCodecSnappy  = 2
	bloscCodecZlib    = 3
	bloscCodecZstd    = 4

	bloscMaxSplits     = 16
	bloscMinBufferSize = 128
)

// decompressBlosc decodes a Blosc 1.x compressed buffer into dst (whose length
// must match the Blosc header's nbytes). Supports MEMCPYED, LZ4/LZ4HC, and Zlib
// codecs with optional byte-shuffle or bit-shuffle. Unsupported codecs (BloscLZ,
// Snappy, Zstd) return an error wrapping [ErrInvalidOpenVDB].
func decompressBlosc(src, dst []byte) error {
	if len(src) < bloscHeaderSize {
		return fmt.Errorf("%w: blosc chunk truncated (%d bytes, need at least %d)", ErrInvalidOpenVDB, len(src), bloscHeaderSize)
	}
	if src[0] == 0 || src[0] > 2 {
		return fmt.Errorf("%w: unsupported blosc format version %d", ErrInvalidOpenVDB, src[0])
	}
	flags := src[2]
	typeSize := int(src[3])
	nbytes := int(binary.LittleEndian.Uint32(src[4:8]))
	blockSize := int(binary.LittleEndian.Uint32(src[8:12]))
	cbytes := int(binary.LittleEndian.Uint32(src[12:16]))

	if nbytes != len(dst) {
		return fmt.Errorf("%w: blosc uncompressed size %d does not match expected %d", ErrInvalidOpenVDB, nbytes, len(dst))
	}
	if cbytes < bloscHeaderSize || cbytes > len(src) {
		return fmt.Errorf("%w: blosc compressed size %d out of range [16, %d]", ErrInvalidOpenVDB, cbytes, len(src))
	}
	if nbytes == 0 {
		return nil
	}

	if flags&bloscFlagMemcpyed != 0 {
		if bloscHeaderSize+nbytes > len(src) {
			return fmt.Errorf("%w: blosc memcpyed payload truncated (need %d bytes, have %d)", ErrInvalidOpenVDB, bloscHeaderSize+nbytes, len(src))
		}
		copy(dst, src[bloscHeaderSize:bloscHeaderSize+nbytes])
		return nil
	}

	if blockSize <= 0 || blockSize > nbytes {
		if blockSize <= 0 {
			return fmt.Errorf("%w: invalid blosc blocksize %d", ErrInvalidOpenVDB, blockSize)
		}
		// Blosc may store blocksize larger than nbytes for small inputs; clamp to nbytes.
		blockSize = nbytes
	}
	if typeSize <= 0 {
		typeSize = 1
	}

	compCode := (flags & 0xE0) >> 5
	switch compCode {
	case bloscCodecLZ4, bloscCodecZlib:
	case bloscCodecBloscLZ:
		return fmt.Errorf("%w: unsupported blosc codec blosclz", ErrInvalidOpenVDB)
	case bloscCodecSnappy:
		return fmt.Errorf("%w: unsupported blosc codec snappy", ErrInvalidOpenVDB)
	case bloscCodecZstd:
		return fmt.Errorf("%w: unsupported blosc codec zstd", ErrInvalidOpenVDB)
	default:
		return fmt.Errorf("%w: unsupported blosc codec id %d", ErrInvalidOpenVDB, compCode)
	}

	nblocks := (nbytes + blockSize - 1) / blockSize
	bstartsEnd := bloscHeaderSize + nblocks*4
	if bstartsEnd > cbytes {
		return fmt.Errorf("%w: blosc block offset table truncated (%d blocks)", ErrInvalidOpenVDB, nblocks)
	}

	doShuffle := (flags&bloscFlagShuffle) != 0 && typeSize > 1
	doBitShuffle := (flags & bloscFlagBitShuf) != 0
	dontSplit := (flags & bloscFlagNoSplit) != 0

	var tmp []byte
	if doShuffle || doBitShuffle {
		tmp = make([]byte, blockSize)
	}

	for b := range nblocks {
		bstart := int(int32(binary.LittleEndian.Uint32(src[bloscHeaderSize+b*4:])))
		if bstart < bstartsEnd || bstart >= cbytes {
			return fmt.Errorf("%w: blosc block %d offset %d out of range [%d, %d)", ErrInvalidOpenVDB, b, bstart, bstartsEnd, cbytes)
		}

		outOff := b * blockSize
		bsize := blockSize
		leftover := false
		if outOff+bsize > nbytes {
			bsize = nbytes - outOff
			leftover = true
		}

		nsplits := 1
		if !dontSplit && !leftover && typeSize <= bloscMaxSplits && (bsize/typeSize) >= bloscMinBufferSize {
			nsplits = typeSize
		}
		neblock := bsize / nsplits
		if neblock*nsplits != bsize {
			return fmt.Errorf("%w: blosc block %d size %d not divisible by %d splits", ErrInvalidOpenVDB, b, bsize, nsplits)
		}

		blockDst := dst[outOff : outOff+bsize]
		useTmp := doShuffle || (doBitShuffle && bsize >= typeSize)
		target := blockDst
		if useTmp {
			target = tmp[:bsize]
		}

		pos := bstart
		for s := range nsplits {
			if pos+4 > cbytes {
				return fmt.Errorf("%w: blosc block %d split %d truncated", ErrInvalidOpenVDB, b, s)
			}
			scbytes := int(int32(binary.LittleEndian.Uint32(src[pos:])))
			pos += 4
			if scbytes < 0 || scbytes > cbytes-pos {
				return fmt.Errorf("%w: blosc block %d split %d compressed size %d out of bounds", ErrInvalidOpenVDB, b, s, scbytes)
			}
			splitSrc := src[pos : pos+scbytes]
			pos += scbytes
			splitDst := target[s*neblock : (s+1)*neblock]

			if scbytes == neblock {
				copy(splitDst, splitSrc)
				continue
			}
			switch compCode {
			case bloscCodecLZ4:
				if err := decompressLZ4Block(splitSrc, splitDst); err != nil {
					return fmt.Errorf("%w: blosc lz4 block %d split %d: %w", ErrInvalidOpenVDB, b, s, err)
				}
			case bloscCodecZlib:
				if err := decompressZlibExact(splitSrc, splitDst); err != nil {
					return fmt.Errorf("%w: blosc zlib block %d split %d: %w", ErrInvalidOpenVDB, b, s, err)
				}
			}
		}

		if doShuffle {
			bloscByteUnshuffle(target, blockDst, typeSize)
		} else if doBitShuffle && bsize >= typeSize {
			bloscBitUnshuffle(target, blockDst, typeSize)
		}
	}
	return nil
}

// bloscByteUnshuffle reverses Blosc byte-shuffling for elements of width typeSize.
func bloscByteUnshuffle(src, dst []byte, typeSize int) {
	nelems := len(src) / typeSize
	for i := range nelems {
		base := i * typeSize
		for s := range typeSize {
			dst[base+s] = src[s*nelems+i]
		}
	}
	rem := nelems * typeSize
	if rem < len(src) {
		copy(dst[rem:], src[rem:])
	}
}

// bloscBitUnshuffle reverses Blosc bit-shuffling for elements of width typeSize.
// Matches c-blosc: bit-shuffling is only applied when totalElems is a multiple of 8;
// otherwise the block is stored unshuffled verbatim.
func bloscBitUnshuffle(src, dst []byte, typeSize int) {
	totalElems := len(src) / typeSize
	if totalElems == 0 || totalElems%8 != 0 {
		copy(dst, src)
		return
	}
	n := totalElems
	nbyteRow := n / 8
	clear(dst[:n*typeSize])
	for b := range typeSize {
		for k := range 8 {
			planeOff := (b*8 + k) * nbyteRow
			bitMask := byte(1 << k)
			for byteIdx := range nbyteRow {
				v := src[planeOff+byteIdx]
				if v == 0 {
					continue
				}
				elemBase := byteIdx * 8
				for bit := range 8 {
					if v&(1<<bit) != 0 {
						dst[(elemBase+bit)*typeSize+b] |= bitMask
					}
				}
			}
		}
	}
	rem := n * typeSize
	if rem < len(src) {
		copy(dst[rem:], src[rem:])
	}
}

// decompressLZ4Block decodes a raw LZ4 block into dst and verifies that the
// decompressed output fills dst exactly.
func decompressLZ4Block(src, dst []byte) error {
	si, di := 0, 0
	sn, dn := len(src), len(dst)
	for si < sn {
		token := src[si]
		si++

		litLen := int(token >> 4)
		if litLen == 15 {
			for {
				if si >= sn {
					return fmt.Errorf("truncated literal length")
				}
				b := int(src[si])
				si++
				litLen += b
				if litLen > dn-di {
					return fmt.Errorf("literal length %d exceeds output capacity %d", litLen, dn-di)
				}
				if b != 255 {
					break
				}
			}
		}
		if litLen > sn-si {
			return fmt.Errorf("truncated literals (need %d, have %d)", litLen, sn-si)
		}
		if litLen > dn-di {
			return fmt.Errorf("literals overflow output (%d > %d)", litLen, dn-di)
		}
		copy(dst[di:di+litLen], src[si:si+litLen])
		si += litLen
		di += litLen

		if si == sn {
			break
		}
		if si+2 > sn {
			return fmt.Errorf("truncated match offset")
		}
		offset := int(binary.LittleEndian.Uint16(src[si : si+2]))
		si += 2
		if offset == 0 || offset > di {
			return fmt.Errorf("invalid match offset %d at output position %d", offset, di)
		}

		matchLen := int(token&0x0F) + 4
		if token&0x0F == 15 {
			for {
				if si >= sn {
					return fmt.Errorf("truncated match length")
				}
				b := int(src[si])
				si++
				matchLen += b
				if matchLen > dn-di {
					return fmt.Errorf("match length %d exceeds output capacity %d", matchLen, dn-di)
				}
				if b != 255 {
					break
				}
			}
		}
		if matchLen > dn-di {
			return fmt.Errorf("match overflows output (%d > %d)", matchLen, dn-di)
		}
		matchSrc := di - offset
		if offset >= matchLen {
			copy(dst[di:di+matchLen], dst[matchSrc:matchSrc+matchLen])
			di += matchLen
		} else {
			for range matchLen {
				dst[di] = dst[matchSrc]
				di++
				matchSrc++
			}
		}
	}
	if di != dn {
		return fmt.Errorf("decoded %d bytes, expected %d", di, dn)
	}
	return nil
}

// decompressZlibExact inflates a zlib stream into dst and requires an exact
// length match without trailing uncompressed bytes.
func decompressZlibExact(src, dst []byte) error {
	zr, err := zlib.NewReader(bytes.NewReader(src))
	if err != nil {
		return err
	}
	defer zr.Close()
	if _, err := io.ReadFull(zr, dst); err != nil {
		return err
	}
	var extra [1]byte
	n, err := zr.Read(extra[:])
	if n > 0 {
		return fmt.Errorf("zlib stream produced more than %d bytes", len(dst))
	}
	if err != nil && err != io.EOF {
		return err
	}
	return nil
}
