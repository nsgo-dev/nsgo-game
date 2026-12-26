package render3d

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"io"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	ddsMagicBytes    = "DDS "
	ddsHeaderSize    = 124
	ddsPixelFmtSize  = 32
	ddsDX10HeaderLen = 20

	maxDDSDimension  = 16384
	maxDDSMipCount   = 16
	maxDDSTotalBytes = 256 * 1024 * 1024

	ddsPixelFormatAlphaPixels = 0x1
	ddsPixelFormatAlpha       = 0x2
	ddsPixelFormatFourCC      = 0x4
	ddsPixelFormatRGB         = 0x40
	ddsPixelFormatLuminance   = 0x20000

	ddsCaps2Cubemap         = 0x200
	ddsCaps2CubemapAllFaces = 0xFC00
	ddsCaps2Volume          = 0x200000
	ddsDX10Dimension2D      = 3
	ddsDX10MiscTextureCube  = 0x4
	ddsD3DFMT_A16B16G16R16F = 113
	ddsD3DFMT_A32B32G32R32F = 116
	ddsDXGI_R32G32B32A32F   = 2
	ddsDXGI_R16G16B16A16F   = 10
	ddsDXGI_R8G8B8A8Unorm   = 28
	ddsDXGI_R8G8B8A8SRGB    = 29
	ddsDXGI_R8G8Unorm       = 49
	ddsDXGI_R8Unorm         = 61
	ddsDXGI_BC1Unorm        = 71
	ddsDXGI_BC1SRGB         = 72
	ddsDXGI_BC2Unorm        = 74
	ddsDXGI_BC2SRGB         = 75
	ddsDXGI_BC3Unorm        = 77
	ddsDXGI_BC3SRGB         = 78
	ddsDXGI_BC4Unorm        = 80
	ddsDXGI_BC5Unorm        = 83
	ddsDXGI_B8G8R8A8Unorm   = 87
	ddsDXGI_B8G8R8A8SRGB    = 91
	ddsDXGI_BC6HUF16        = 95
	ddsDXGI_BC6HSF16        = 96
	ddsDXGI_BC7Unorm        = 98
	ddsDXGI_BC7SRGB         = 99
)

func ddsFourCC(s string) uint32 {
	return uint32(s[0]) | uint32(s[1])<<8 | uint32(s[2])<<16 | uint32(s[3])<<24
}

// DDSFormat identifies a supported DDS pixel or block-compressed format.
type DDSFormat uint8

const (
	DDSFormatUnknown DDSFormat = iota
	DDSFormatRGBA8
	DDSFormatRGBA8SRGB
	DDSFormatBGRA8
	DDSFormatBGRA8SRGB
	DDSFormatR8
	DDSFormatRG8
	DDSFormatRGBA16F
	DDSFormatRGBA32F
	DDSFormatBC1
	DDSFormatBC1SRGB
	DDSFormatBC2
	DDSFormatBC2SRGB
	DDSFormatBC3
	DDSFormatBC3SRGB
	DDSFormatBC4
	DDSFormatBC5
	DDSFormatBC7
	DDSFormatBC7SRGB
	DDSFormatBC6HUF16
	DDSFormatBC6HSF16
)

// String returns the canonical name of f.
func (f DDSFormat) String() string {
	switch f {
	case DDSFormatRGBA8:
		return "RGBA8"
	case DDSFormatRGBA8SRGB:
		return "RGBA8_SRGB"
	case DDSFormatBGRA8:
		return "BGRA8"
	case DDSFormatBGRA8SRGB:
		return "BGRA8_SRGB"
	case DDSFormatR8:
		return "R8"
	case DDSFormatRG8:
		return "RG8"
	case DDSFormatRGBA16F:
		return "RGBA16F"
	case DDSFormatRGBA32F:
		return "RGBA32F"
	case DDSFormatBC1:
		return "BC1"
	case DDSFormatBC1SRGB:
		return "BC1_SRGB"
	case DDSFormatBC2:
		return "BC2"
	case DDSFormatBC2SRGB:
		return "BC2_SRGB"
	case DDSFormatBC3:
		return "BC3"
	case DDSFormatBC3SRGB:
		return "BC3_SRGB"
	case DDSFormatBC4:
		return "BC4"
	case DDSFormatBC5:
		return "BC5"
	case DDSFormatBC7:
		return "BC7"
	case DDSFormatBC7SRGB:
		return "BC7_SRGB"
	case DDSFormatBC6HUF16:
		return "BC6H_UF16"
	case DDSFormatBC6HSF16:
		return "BC6H_SF16"
	default:
		return "Unknown"
	}
}

// IsSRGB reports whether f uses the sRGB transfer function.
func (f DDSFormat) IsSRGB() bool {
	switch f {
	case DDSFormatRGBA8SRGB, DDSFormatBGRA8SRGB, DDSFormatBC1SRGB, DDSFormatBC2SRGB, DDSFormatBC3SRGB, DDSFormatBC7SRGB:
		return true
	default:
		return false
	}
}

// IsCompressed reports whether f stores 4x4 BCn texel blocks.
func (f DDSFormat) IsCompressed() bool {
	switch f {
	case DDSFormatBC1, DDSFormatBC1SRGB, DDSFormatBC2, DDSFormatBC2SRGB, DDSFormatBC3, DDSFormatBC3SRGB, DDSFormatBC4, DDSFormatBC5, DDSFormatBC7, DDSFormatBC7SRGB, DDSFormatBC6HUF16, DDSFormatBC6HSF16:
		return true
	default:
		return false
	}
}

// IsFloat reports whether f stores floating-point HDR channels (RGBA16F, RGBA32F, and the half-float BC6H blocks).
func (f DDSFormat) IsFloat() bool {
	switch f {
	case DDSFormatRGBA16F, DDSFormatRGBA32F, DDSFormatBC6HUF16, DDSFormatBC6HSF16:
		return true
	default:
		return false
	}
}

// BlockSize returns the texel block dimensions for f (4x4 for BC formats, 1x1 for uncompressed formats).
func (f DDSFormat) BlockSize() (int, int) {
	if f.IsCompressed() {
		return 4, 4
	}
	return 1, 1
}

// BytesPerBlock returns the byte size of one texel (or 4x4 block for compressed formats), or zero for unknown formats.
func (f DDSFormat) BytesPerBlock() int {
	switch f {
	case DDSFormatR8:
		return 1
	case DDSFormatRG8:
		return 2
	case DDSFormatRGBA8, DDSFormatRGBA8SRGB, DDSFormatBGRA8, DDSFormatBGRA8SRGB:
		return 4
	case DDSFormatRGBA16F, DDSFormatBC1, DDSFormatBC1SRGB, DDSFormatBC4:
		return 8
	case DDSFormatRGBA32F, DDSFormatBC2, DDSFormatBC2SRGB, DDSFormatBC3, DDSFormatBC3SRGB, DDSFormatBC5, DDSFormatBC7, DDSFormatBC7SRGB, DDSFormatBC6HUF16, DDSFormatBC6HSF16:
		return 16
	default:
		return 0
	}
}

// LevelByteSize returns the exact payload byte size for a w x h mip level in format f using overflow-safe uint64 arithmetic.
func (f DDSFormat) LevelByteSize(w, h int) uint64 {
	bpb := f.BytesPerBlock()
	if w <= 0 || h <= 0 || bpb == 0 {
		return 0
	}
	bw, bh := f.BlockSize()
	blocksW := (uint64(w) + uint64(bw) - 1) / uint64(bw)
	blocksH := (uint64(h) + uint64(bh) - 1) / uint64(bh)
	return blocksW * blocksH * uint64(bpb)
}

// GPUFormat returns the native NSGo [gpu.TextureFormat] matching f, or ([gpu.FormatUndefined], false) when f requires CPU decoding before GPU upload (such as BC2, BC4, BC5, and BC6H, which NSGo has no GPU format for).
func (f DDSFormat) GPUFormat() (gpu.TextureFormat, bool) {
	switch f {
	case DDSFormatRGBA8:
		return gpu.FormatRGBA8Unorm, true
	case DDSFormatRGBA8SRGB:
		return gpu.FormatRGBA8UnormSRGB, true
	case DDSFormatBGRA8:
		return gpu.FormatBGRA8Unorm, true
	case DDSFormatBGRA8SRGB:
		return gpu.FormatBGRA8UnormSRGB, true
	case DDSFormatR8:
		return gpu.FormatR8Unorm, true
	case DDSFormatRG8:
		return gpu.FormatRG8Unorm, true
	case DDSFormatRGBA16F:
		return gpu.FormatRGBA16Float, true
	case DDSFormatRGBA32F:
		return gpu.FormatRGBA32Float, true
	case DDSFormatBC1:
		return gpu.FormatBC1RGBAUnorm, true
	case DDSFormatBC1SRGB:
		return gpu.FormatBC1RGBAUnormSRGB, true
	case DDSFormatBC3:
		return gpu.FormatBC3RGBAUnorm, true
	case DDSFormatBC3SRGB:
		return gpu.FormatBC3RGBAUnormSRGB, true
	case DDSFormatBC7:
		return gpu.FormatBC7RGBAUnorm, true
	case DDSFormatBC7SRGB:
		return gpu.FormatBC7RGBAUnormSRGB, true
	default:
		return gpu.FormatUndefined, false
	}
}

func (f DDSFormat) withSRGB(srgb bool) DDSFormat {
	switch f {
	case DDSFormatRGBA8, DDSFormatRGBA8SRGB:
		if srgb {
			return DDSFormatRGBA8SRGB
		}
		return DDSFormatRGBA8
	case DDSFormatBGRA8, DDSFormatBGRA8SRGB:
		if srgb {
			return DDSFormatBGRA8SRGB
		}
		return DDSFormatBGRA8
	case DDSFormatBC1, DDSFormatBC1SRGB:
		if srgb {
			return DDSFormatBC1SRGB
		}
		return DDSFormatBC1
	case DDSFormatBC2, DDSFormatBC2SRGB:
		if srgb {
			return DDSFormatBC2SRGB
		}
		return DDSFormatBC2
	case DDSFormatBC3, DDSFormatBC3SRGB:
		if srgb {
			return DDSFormatBC3SRGB
		}
		return DDSFormatBC3
	case DDSFormatBC7, DDSFormatBC7SRGB:
		if srgb {
			return DDSFormatBC7SRGB
		}
		return DDSFormatBC7
	default:
		return f
	}
}

// DDSMip holds one mip level's dimensions and raw encoded byte payload.
type DDSMip struct {
	Width  int
	Height int
	Data   []byte
}

// DDSImage holds a parsed 2D or 6-face cubemap DirectDraw Surface (.dds) container
// supporting both legacy DX9 and DX10 headers.
//
// Faces has length 1 for 2D textures and length 6 for cubemaps in canonical
// Direct3D / WebGPU face order (+X, -X, +Y, -Y, +Z, -Z). Each face contains
// MipCount levels ordered from mip 0 (base) to MipCount-1 (smallest).
type DDSImage struct {
	Width         int
	Height        int
	MipCount      int
	FaceCount     int
	IsCubemap     bool
	Format        DDSFormat
	DX10          bool
	Premultiplied bool // true for legacy DX9 DXT2/DXT4 premultiplied-alpha containers
	Faces         [][]DDSMip
}

// DDSColorSpace selects whether [UploadDDS] and [UploadDDSCubemap] preserve the
// container's sRGB/linear flag or override it for color or data maps.
type DDSColorSpace uint8

const (
	// DDSColorSpaceAuto keeps the transfer function declared by the DDS header (default).
	DDSColorSpaceAuto DDSColorSpace = iota
	// DDSColorSpaceSRGB uploads color-capable formats (RGBA8, BGRA8, BC1, BC2, BC3, BC7) as sRGB.
	DDSColorSpaceSRGB
	// DDSColorSpaceLinear uploads the texture in a linear GPU format.
	DDSColorSpaceLinear
)

// DDSUpload configures [UploadDDS], [LoadDDSTexture], [UploadDDSCubemap], and [LoadDDSCubeTexture].
type DDSUpload struct {
	// Label names the texture (and cubemap sampler) in GPU capture tools.
	Label string
	// Retained keeps a CPU copy of every uploaded face and mip level so NSGo recreates the resource after a device loss.
	Retained bool
	// ForceRGBA8 decodes block-compressed or extended formats to RGBA8 on the CPU before uploading.
	//
	// HDR formats (RGBA16F, RGBA32F, BC6H) are clamped to [0, 1] per channel without tonemapping, and negative values become 0.
	ForceRGBA8 bool
	// ColorSpace overrides the DDS container's sRGB/linear flag when non-zero; [DDSColorSpaceAuto] uses the header's own format (useful for DX9 DDS files which carry no sRGB bit).
	ColorSpace DDSColorSpace
}

// DecodeDDSBytes decodes a DX9 or DX10 DDS container from data. Malformed,
// unsupported, truncated, or oversized files return an error wrapping [ErrInvalidTexture].
func DecodeDDSBytes(data []byte) (*DDSImage, error) {
	return DecodeDDS(bytes.NewReader(data))
}

// DecodeDDS decodes a DX9 or DX10 DDS container from r. It supports 2D textures, partial or full mipmap chains, and complete 6-face cubemaps across RGBA8, BGRA8, R8, RG8, RGBA16F, RGBA32F, BC1, BC2, BC3, BC4, BC5, BC6H (unsigned and signed), and BC7 formats. Malformed, truncated, or oversized streams fail before allocating mip buffers and return an error wrapping [ErrInvalidTexture].
func DecodeDDS(r io.Reader) (*DDSImage, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: nil DDS reader", ErrInvalidTexture)
	}
	br := bufio.NewReader(r)

	var head [4 + ddsHeaderSize]byte
	if _, err := io.ReadFull(br, head[:]); err != nil {
		return nil, fmt.Errorf("%w: read DDS header: %w", ErrInvalidTexture, err)
	}
	if string(head[0:4]) != ddsMagicBytes {
		return nil, fmt.Errorf("%w: missing DDS magic signature", ErrInvalidTexture)
	}

	hdr := head[4:]
	dwSize := binary.LittleEndian.Uint32(hdr[0:4])
	if dwSize != ddsHeaderSize {
		return nil, fmt.Errorf("%w: invalid DDS header size %d (want %d)", ErrInvalidTexture, dwSize, ddsHeaderSize)
	}
	dwHeight := binary.LittleEndian.Uint32(hdr[8:12])
	dwWidth := binary.LittleEndian.Uint32(hdr[12:16])
	dwDepth := binary.LittleEndian.Uint32(hdr[20:24])
	dwMipMapCount := binary.LittleEndian.Uint32(hdr[24:28])

	pf := hdr[72 : 72+ddsPixelFmtSize]
	pfSize := binary.LittleEndian.Uint32(pf[0:4])
	if pfSize != ddsPixelFmtSize {
		return nil, fmt.Errorf("%w: invalid DDS pixel format size %d (want %d)", ErrInvalidTexture, pfSize, ddsPixelFmtSize)
	}
	pfFlags := binary.LittleEndian.Uint32(pf[4:8])
	pfFourCC := binary.LittleEndian.Uint32(pf[8:12])
	pfBitCount := binary.LittleEndian.Uint32(pf[12:16])
	pfRMask := binary.LittleEndian.Uint32(pf[16:20])
	pfGMask := binary.LittleEndian.Uint32(pf[20:24])
	pfBMask := binary.LittleEndian.Uint32(pf[24:28])
	pfAMask := binary.LittleEndian.Uint32(pf[28:32])

	dwCaps2 := binary.LittleEndian.Uint32(hdr[108:112])

	if dwWidth == 0 || dwHeight == 0 || dwWidth > maxDDSDimension || dwHeight > maxDDSDimension {
		return nil, fmt.Errorf("%w: invalid DDS dimensions %dx%d", ErrInvalidTexture, dwWidth, dwHeight)
	}
	if dwCaps2&ddsCaps2Volume != 0 || dwDepth > 1 {
		return nil, fmt.Errorf("%w: 3D volume DDS textures are not supported", ErrInvalidTexture)
	}

	var (
		format        DDSFormat
		isDX10        bool
		isCubemap     bool
		premultiplied bool
		pack24BGR     bool
		pack24RGB     bool
		forceOpaqueA  bool
	)

	if pfFlags&ddsPixelFormatFourCC != 0 && pfFourCC == ddsFourCC("DX10") {
		isDX10 = true
		var dx10 [ddsDX10HeaderLen]byte
		if _, err := io.ReadFull(br, dx10[:]); err != nil {
			return nil, fmt.Errorf("%w: read DDS DX10 header: %w", ErrInvalidTexture, err)
		}
		dxgiFormat := binary.LittleEndian.Uint32(dx10[0:4])
		resDim := binary.LittleEndian.Uint32(dx10[4:8])
		miscFlag := binary.LittleEndian.Uint32(dx10[8:12])
		arraySize := binary.LittleEndian.Uint32(dx10[12:16])

		if resDim != ddsDX10Dimension2D {
			return nil, fmt.Errorf("%w: unsupported DDS DX10 resource dimension %d (only 2D/cubemap supported)", ErrInvalidTexture, resDim)
		}
		if arraySize != 1 {
			return nil, fmt.Errorf("%w: unsupported DDS DX10 arraySize %d (texture arrays are not supported)", ErrInvalidTexture, arraySize)
		}
		isCubemap = (miscFlag & ddsDX10MiscTextureCube) != 0
		var ok bool
		format, ok = ddsFormatFromDXGI(dxgiFormat)
		if !ok {
			return nil, fmt.Errorf("%w: unsupported DDS DXGI format %d", ErrInvalidTexture, dxgiFormat)
		}
	} else {
		if dwCaps2&ddsCaps2Cubemap != 0 {
			if (dwCaps2 & ddsCaps2CubemapAllFaces) != ddsCaps2CubemapAllFaces {
				return nil, fmt.Errorf("%w: incomplete DDS cubemap (caps2=0x%x, require all 6 faces)", ErrInvalidTexture, dwCaps2)
			}
			isCubemap = true
		}
		var err error
		format, premultiplied, pack24BGR, pack24RGB, forceOpaqueA, err = ddsFormatFromDX9(pfFlags, pfFourCC, pfBitCount, pfRMask, pfGMask, pfBMask, pfAMask)
		if err != nil {
			return nil, err
		}
	}

	if isCubemap && dwWidth != dwHeight {
		return nil, fmt.Errorf("%w: DDS cubemap faces must be square, got %dx%d", ErrInvalidTexture, dwWidth, dwHeight)
	}

	if dwMipMapCount == 0 {
		dwMipMapCount = 1
	}
	maxMips := gpu.MaxMipLevels(dwWidth, dwHeight)
	if dwMipMapCount > maxDDSMipCount || dwMipMapCount > maxMips {
		return nil, fmt.Errorf("%w: DDS mip count %d exceeds maximum %d for %dx%d", ErrInvalidTexture, dwMipMapCount, min(uint32(maxDDSMipCount), maxMips), dwWidth, dwHeight)
	}
	mipCount := int(dwMipMapCount)

	faceCount := 1
	if isCubemap {
		faceCount = 6
	}

	// Compute total on-disk bytes and total decoded bytes with overflow-safe uint64 math before allocating.
	var totalDiskBytes uint64
	var totalOutBytes uint64
	levelDiskBytes := make([]uint64, mipCount)
	levelOutBytes := make([]uint64, mipCount)
	for lvl := range mipCount {
		mw, mh := gpu.MipSize(dwWidth, dwHeight, uint32(lvl))
		outSz := format.LevelByteSize(int(mw), int(mh))
		if outSz == 0 {
			return nil, fmt.Errorf("%w: invalid DDS mip %d dimensions %dx%d", ErrInvalidTexture, lvl, mw, mh)
		}
		diskSz := outSz
		if pack24BGR || pack24RGB {
			diskSz = uint64(mw) * uint64(mh) * 3
		}
		levelDiskBytes[lvl] = diskSz
		levelOutBytes[lvl] = outSz
		if diskSz > maxDDSTotalBytes-totalDiskBytes {
			return nil, fmt.Errorf("%w: DDS payload size exceeds %d-byte limit", ErrInvalidTexture, maxDDSTotalBytes)
		}
		if outSz > maxDDSTotalBytes-totalOutBytes {
			return nil, fmt.Errorf("%w: DDS decoded size exceeds %d-byte limit", ErrInvalidTexture, maxDDSTotalBytes)
		}
		totalDiskBytes += diskSz
		totalOutBytes += outSz
	}
	if uint64(faceCount) > maxDDSTotalBytes/max(totalDiskBytes, 1) || uint64(faceCount)*totalDiskBytes > maxDDSTotalBytes {
		return nil, fmt.Errorf("%w: DDS payload size %d exceeds %d-byte limit", ErrInvalidTexture, uint64(faceCount)*totalDiskBytes, maxDDSTotalBytes)
	}
	if uint64(faceCount) > maxDDSTotalBytes/max(totalOutBytes, 1) || uint64(faceCount)*totalOutBytes > maxDDSTotalBytes {
		return nil, fmt.Errorf("%w: DDS decoded size %d exceeds %d-byte limit", ErrInvalidTexture, uint64(faceCount)*totalOutBytes, maxDDSTotalBytes)
	}
	totalDiskBytes *= uint64(faceCount)

	rem, hasRem := remainingReaderBytes(r, br)
	if hasRem && uint64(rem) < totalDiskBytes {
		return nil, fmt.Errorf("%w: truncated DDS payload: need %d bytes, have %d", ErrInvalidTexture, totalDiskBytes, rem)
	}

	faces := make([][]DDSMip, faceCount)
	var raw24 []byte
	for face := range faceCount {
		mips := make([]DDSMip, mipCount)
		for lvl := range mipCount {
			mw, mh := gpu.MipSize(dwWidth, dwHeight, uint32(lvl))
			diskSz := int(levelDiskBytes[lvl])
			outSz := int(levelOutBytes[lvl])
			var payload []byte
			if pack24BGR || pack24RGB {
				var src []byte
				if hasRem {
					if cap(raw24) < diskSz {
						raw24 = make([]byte, diskSz)
					}
					src = raw24[:diskSz]
					if _, err := io.ReadFull(br, src); err != nil {
						return nil, fmt.Errorf("%w: truncated DDS face %d mip %d: %w", ErrInvalidTexture, face, lvl, err)
					}
				} else {
					var err error
					src, err = readExactIncremental(br, diskSz)
					if err != nil {
						return nil, fmt.Errorf("%w: truncated DDS face %d mip %d: %w", ErrInvalidTexture, face, lvl, err)
					}
				}
				payload = make([]byte, outSz)
				nPix := int(mw) * int(mh)
				for i := range nPix {
					if pack24BGR {
						payload[i*4+0] = src[i*3+2]
						payload[i*4+1] = src[i*3+1]
						payload[i*4+2] = src[i*3+0]
					} else {
						payload[i*4+0] = src[i*3+0]
						payload[i*4+1] = src[i*3+1]
						payload[i*4+2] = src[i*3+2]
					}
					payload[i*4+3] = 255
				}
			} else {
				if hasRem {
					payload = make([]byte, outSz)
					if _, err := io.ReadFull(br, payload); err != nil {
						return nil, fmt.Errorf("%w: truncated DDS face %d mip %d: %w", ErrInvalidTexture, face, lvl, err)
					}
				} else {
					var err error
					payload, err = readExactIncremental(br, outSz)
					if err != nil {
						return nil, fmt.Errorf("%w: truncated DDS face %d mip %d: %w", ErrInvalidTexture, face, lvl, err)
					}
				}
				if forceOpaqueA {
					for i := 3; i < len(payload); i += 4 {
						payload[i] = 255
					}
				}
			}
			mips[lvl] = DDSMip{
				Width:  int(mw),
				Height: int(mh),
				Data:   payload,
			}
		}
		faces[face] = mips
	}

	return &DDSImage{
		Width:         int(dwWidth),
		Height:        int(dwHeight),
		MipCount:      mipCount,
		FaceCount:     faceCount,
		IsCubemap:     isCubemap,
		Format:        format,
		DX10:          isDX10,
		Premultiplied: premultiplied,
		Faces:         faces,
	}, nil
}

// readExactIncremental reads exactly n bytes from r while growing its buffer in
// bounded chunks so a truncated opaque stream declaring a huge payload fails on
// EOF without pre-allocating n bytes.
func readExactIncremental(r io.Reader, n int) ([]byte, error) {
	if n == 0 {
		return nil, nil
	}
	const initCap = 64 << 10
	buf := make([]byte, 0, min(n, initCap))
	for len(buf) < n {
		rem := n - len(buf)
		if cap(buf)-len(buf) == 0 {
			nextCap := min(n, max(cap(buf)*2, initCap))
			next := make([]byte, len(buf), nextCap)
			copy(next, buf)
			buf = next
		}
		step := min(rem, cap(buf)-len(buf))
		k, err := r.Read(buf[len(buf) : len(buf)+step])
		buf = buf[:len(buf)+k]
		if err != nil {
			if err == io.EOF && len(buf) == n {
				break
			}
			if err == io.EOF {
				return nil, io.ErrUnexpectedEOF
			}
			return nil, err
		}
	}
	return buf, nil
}

func ddsFormatFromDXGI(dxgi uint32) (DDSFormat, bool) {
	switch dxgi {
	case ddsDXGI_R32G32B32A32F:
		return DDSFormatRGBA32F, true
	case ddsDXGI_R16G16B16A16F:
		return DDSFormatRGBA16F, true
	case ddsDXGI_R8G8B8A8Unorm:
		return DDSFormatRGBA8, true
	case ddsDXGI_R8G8B8A8SRGB:
		return DDSFormatRGBA8SRGB, true
	case ddsDXGI_R8G8Unorm:
		return DDSFormatRG8, true
	case ddsDXGI_R8Unorm:
		return DDSFormatR8, true
	case ddsDXGI_BC1Unorm:
		return DDSFormatBC1, true
	case ddsDXGI_BC1SRGB:
		return DDSFormatBC1SRGB, true
	case ddsDXGI_BC2Unorm:
		return DDSFormatBC2, true
	case ddsDXGI_BC2SRGB:
		return DDSFormatBC2SRGB, true
	case ddsDXGI_BC3Unorm:
		return DDSFormatBC3, true
	case ddsDXGI_BC3SRGB:
		return DDSFormatBC3SRGB, true
	case ddsDXGI_BC4Unorm:
		return DDSFormatBC4, true
	case ddsDXGI_BC5Unorm:
		return DDSFormatBC5, true
	case ddsDXGI_B8G8R8A8Unorm:
		return DDSFormatBGRA8, true
	case ddsDXGI_B8G8R8A8SRGB:
		return DDSFormatBGRA8SRGB, true
	case ddsDXGI_BC7Unorm:
		return DDSFormatBC7, true
	case ddsDXGI_BC7SRGB:
		return DDSFormatBC7SRGB, true
	case ddsDXGI_BC6HUF16:
		return DDSFormatBC6HUF16, true
	case ddsDXGI_BC6HSF16:
		return DDSFormatBC6HSF16, true
	default:
		return DDSFormatUnknown, false
	}
}

func ddsFormatFromDX9(flags, fourCC, bitCount, rMask, gMask, bMask, aMask uint32) (format DDSFormat, premultiplied, pack24BGR, pack24RGB, forceOpaqueA bool, err error) {
	if flags&ddsPixelFormatFourCC != 0 {
		switch fourCC {
		case ddsFourCC("DXT1"):
			return DDSFormatBC1, false, false, false, false, nil
		case ddsFourCC("DXT2"):
			return DDSFormatBC2, true, false, false, false, nil
		case ddsFourCC("DXT3"):
			return DDSFormatBC2, false, false, false, false, nil
		case ddsFourCC("DXT4"):
			return DDSFormatBC3, true, false, false, false, nil
		case ddsFourCC("DXT5"):
			return DDSFormatBC3, false, false, false, false, nil
		case ddsFourCC("ATI1"), ddsFourCC("BC4U"):
			return DDSFormatBC4, false, false, false, false, nil
		case ddsFourCC("ATI2"), ddsFourCC("BC5U"):
			return DDSFormatBC5, false, false, false, false, nil
		case ddsD3DFMT_A16B16G16R16F:
			return DDSFormatRGBA16F, false, false, false, false, nil
		case ddsD3DFMT_A32B32G32R32F:
			return DDSFormatRGBA32F, false, false, false, false, nil
		default:
			return DDSFormatUnknown, false, false, false, false, fmt.Errorf("%w: unsupported DDS FourCC 0x%08x", ErrInvalidTexture, fourCC)
		}
	}

	if flags&ddsPixelFormatRGB != 0 {
		hasAlpha := flags&ddsPixelFormatAlphaPixels != 0 && aMask != 0
		switch bitCount {
		case 32:
			if rMask == 0x000000FF && gMask == 0x0000FF00 && bMask == 0x00FF0000 {
				if hasAlpha && aMask != 0xFF000000 {
					return DDSFormatUnknown, false, false, false, false, fmt.Errorf("%w: unsupported 32-bit DDS alpha mask 0x%08x", ErrInvalidTexture, aMask)
				}
				return DDSFormatRGBA8, false, false, false, !hasAlpha, nil
			}
			if rMask == 0x00FF0000 && gMask == 0x0000FF00 && bMask == 0x000000FF {
				if hasAlpha && aMask != 0xFF000000 {
					return DDSFormatUnknown, false, false, false, false, fmt.Errorf("%w: unsupported 32-bit DDS alpha mask 0x%08x", ErrInvalidTexture, aMask)
				}
				return DDSFormatBGRA8, false, false, false, !hasAlpha, nil
			}
		case 24:
			if rMask == 0x00FF0000 && gMask == 0x0000FF00 && bMask == 0x000000FF {
				return DDSFormatRGBA8, false, true, false, false, nil
			}
			if rMask == 0x000000FF && gMask == 0x0000FF00 && bMask == 0x00FF0000 {
				return DDSFormatRGBA8, false, false, true, false, nil
			}
		case 16:
			if rMask == 0x000000FF && gMask == 0x0000FF00 && bMask == 0 && aMask == 0 {
				return DDSFormatRG8, false, false, false, false, nil
			}
		}
		return DDSFormatUnknown, false, false, false, false, fmt.Errorf("%w: unsupported DDS RGB layout (%d-bit R=0x%x G=0x%x B=0x%x A=0x%x)", ErrInvalidTexture, bitCount, rMask, gMask, bMask, aMask)
	}

	if flags&ddsPixelFormatLuminance != 0 {
		// Map single-channel L8 luminance to R8 and L8A8 to RG8.
		if bitCount == 8 && rMask == 0xFF && aMask == 0 {
			return DDSFormatR8, false, false, false, false, nil
		}
		if bitCount == 16 && flags&ddsPixelFormatAlphaPixels != 0 && rMask == 0x00FF && aMask == 0xFF00 {
			return DDSFormatRG8, false, false, false, false, nil
		}
	}
	if flags&ddsPixelFormatAlpha != 0 {
		if bitCount == 8 && rMask == 0 && aMask == 0xFF {
			return DDSFormatR8, false, false, false, false, nil
		}
	}
	return DDSFormatUnknown, false, false, false, false, fmt.Errorf("%w: unsupported DDS pixel format (flags=0x%x, bits=%d)", ErrInvalidTexture, flags, bitCount)
}

func (d *DDSImage) validateLevel(face, mip int) (DDSMip, error) {
	if d == nil {
		return DDSMip{}, fmt.Errorf("%w: nil DDS image", ErrInvalidTexture)
	}
	if face < 0 || face >= len(d.Faces) {
		return DDSMip{}, fmt.Errorf("%w: DDS face %d out of range [0, %d)", ErrInvalidTexture, face, len(d.Faces))
	}
	if mip < 0 || mip >= len(d.Faces[face]) {
		return DDSMip{}, fmt.Errorf("%w: DDS mip %d out of range [0, %d)", ErrInvalidTexture, mip, len(d.Faces[face]))
	}
	m := d.Faces[face][mip]
	want := d.Format.LevelByteSize(m.Width, m.Height)
	if want == 0 || uint64(len(m.Data)) < want {
		return DDSMip{}, fmt.Errorf("%w: DDS face %d mip %d has %d bytes, need %d for %dx%d %s", ErrInvalidTexture, face, mip, len(m.Data), want, m.Width, m.Height, d.Format)
	}
	return m, nil
}

// DecodeRGBA decodes the specified face and mip level of d into a straight-alpha [*image.NRGBA]. Block-compressed BC1, BC3, and BC7 levels reuse pkg/ktx2's pure-Go block decoders; BC2, BC4, BC5, BC6H, BGRA8, R8, RG8, and float HDR levels are decoded directly in pure Go, float channels clamped to [0, 1] without tonemapping. Legacy DXT2/DXT4 premultiplied-alpha surfaces are unpremultiplied to straight alpha.
func (d *DDSImage) DecodeRGBA(face, mip int) (*image.NRGBA, error) {
	m, err := d.validateLevel(face, mip)
	if err != nil {
		return nil, err
	}
	return decodeDDSLevelRGBA(d.Format, d.Premultiplied, m)
}

func decodeDDSLevelRGBA(format DDSFormat, premultiplied bool, m DDSMip) (*image.NRGBA, error) {
	w, h := m.Width, m.Height
	if w <= 0 || h <= 0 || w > maxDDSDimension || h > maxDDSDimension || uint64(w)*uint64(h)*4 > maxDDSTotalBytes {
		return nil, fmt.Errorf("%w: DDS %dx%d RGBA decode exceeds %d-byte limit", ErrInvalidTexture, w, h, maxDDSTotalBytes)
	}
	var dst *image.NRGBA
	var err error
	switch format {
	case DDSFormatRGBA8, DDSFormatRGBA8SRGB:
		dst = image.NewNRGBA(image.Rect(0, 0, w, h))
		copy(dst.Pix, m.Data[:w*h*4])
	case DDSFormatBGRA8, DDSFormatBGRA8SRGB:
		dst = image.NewNRGBA(image.Rect(0, 0, w, h))
		n := w * h
		for i := range n {
			off := i * 4
			dst.Pix[off+0] = m.Data[off+2]
			dst.Pix[off+1] = m.Data[off+1]
			dst.Pix[off+2] = m.Data[off+0]
			dst.Pix[off+3] = m.Data[off+3]
		}
	case DDSFormatR8:
		dst = image.NewNRGBA(image.Rect(0, 0, w, h))
		n := w * h
		for i := range n {
			off := i * 4
			dst.Pix[off+0] = m.Data[i]
			dst.Pix[off+1] = 0
			dst.Pix[off+2] = 0
			dst.Pix[off+3] = 255
		}
	case DDSFormatRG8:
		dst = image.NewNRGBA(image.Rect(0, 0, w, h))
		n := w * h
		for i := range n {
			off := i * 4
			dst.Pix[off+0] = m.Data[i*2+0]
			dst.Pix[off+1] = m.Data[i*2+1]
			dst.Pix[off+2] = 0
			dst.Pix[off+3] = 255
		}
	case DDSFormatBC6HUF16, DDSFormatBC6HSF16:
		return decodeDDSLevelRGBA(DDSFormatRGBA16F, false, DDSMip{Width: w, Height: h, Data: decodeDDSBC6H(m.Data, w, h, format == DDSFormatBC6HSF16)})
	case DDSFormatRGBA16F:
		dst = image.NewNRGBA(image.Rect(0, 0, w, h))
		n := w * h
		for i := range n {
			sOff := i * 8
			dOff := i * 4
			dst.Pix[dOff+0] = floatToByte(float64(exrRadiance(float16ToFloat32(binary.LittleEndian.Uint16(m.Data[sOff+0:])))))
			dst.Pix[dOff+1] = floatToByte(float64(exrRadiance(float16ToFloat32(binary.LittleEndian.Uint16(m.Data[sOff+2:])))))
			dst.Pix[dOff+2] = floatToByte(float64(exrRadiance(float16ToFloat32(binary.LittleEndian.Uint16(m.Data[sOff+4:])))))
			dst.Pix[dOff+3] = floatToByte(float64(exrRadiance(float16ToFloat32(binary.LittleEndian.Uint16(m.Data[sOff+6:])))))
		}
	case DDSFormatRGBA32F:
		dst = image.NewNRGBA(image.Rect(0, 0, w, h))
		n := w * h
		for i := range n {
			sOff := i * 16
			dOff := i * 4
			dst.Pix[dOff+0] = floatToByte(float64(exrRadiance(math.Float32frombits(binary.LittleEndian.Uint32(m.Data[sOff+0:])))))
			dst.Pix[dOff+1] = floatToByte(float64(exrRadiance(math.Float32frombits(binary.LittleEndian.Uint32(m.Data[sOff+4:])))))
			dst.Pix[dOff+2] = floatToByte(float64(exrRadiance(math.Float32frombits(binary.LittleEndian.Uint32(m.Data[sOff+8:])))))
			dst.Pix[dOff+3] = floatToByte(float64(exrRadiance(math.Float32frombits(binary.LittleEndian.Uint32(m.Data[sOff+12:])))))
		}
	case DDSFormatBC1, DDSFormatBC1SRGB:
		dst, err = decodeKTX2BlockLevel(ktx2.FormatBC1, format.IsSRGB(), m)
	case DDSFormatBC3, DDSFormatBC3SRGB:
		dst, err = decodeKTX2BlockLevel(ktx2.FormatBC3, format.IsSRGB(), m)
	case DDSFormatBC7, DDSFormatBC7SRGB:
		dst, err = decodeKTX2BlockLevel(ktx2.FormatBC7, format.IsSRGB(), m)
	case DDSFormatBC2, DDSFormatBC2SRGB:
		dst = decodeDDSBC2(m.Data, w, h)
	case DDSFormatBC4:
		dst = decodeDDSBC4RGBA(m.Data, w, h)
	case DDSFormatBC5:
		dst = decodeDDSBC5RGBA(m.Data, w, h)
	default:
		return nil, fmt.Errorf("%w: unsupported DDS decode format %s", ErrInvalidTexture, format)
	}
	if err != nil {
		return nil, err
	}
	if premultiplied {
		unpremultiplyNRGBA(dst.Pix)
	}
	return dst, nil
}

func unpremultiplyNRGBA(pix []byte) {
	for i := 0; i+3 < len(pix); i += 4 {
		a := pix[i+3]
		switch a {
		case 0xff:
		case 0:
			pix[i+0], pix[i+1], pix[i+2] = 0, 0, 0
		default:
			au := uint32(a)
			pix[i+0] = uint8(min(255, (uint32(pix[i+0])*0xffff/au)>>8))
			pix[i+1] = uint8(min(255, (uint32(pix[i+1])*0xffff/au)>>8))
			pix[i+2] = uint8(min(255, (uint32(pix[i+2])*0xffff/au)>>8))
		}
	}
}

// decodeKTX2BlockLevel delegates BC1/BC3/BC7 decoding directly to pkg/ktx2.
func decodeKTX2BlockLevel(f ktx2.Format, srgb bool, m DDSMip) (*image.NRGBA, error) {
	tex := &ktx2.Texture{
		Format: f,
		SRGB:   srgb,
		Width:  m.Width,
		Height: m.Height,
		Levels: []ktx2.Level{{Width: m.Width, Height: m.Height, Data: m.Data}},
	}
	img, err := tex.DecodeLevelRGBA(0)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidTexture, err)
	}
	return img, nil
}

// ToHDRImage converts the specified face and mip level of d into a linear floating-point [*HDRImage] suitable for IBL. RGBA16F, RGBA32F, and BC6H levels preserve full floating-point radiance above 1.0 (clamping NaN/negative to 0 and +Inf to 65504); 8-bit and other BCn levels decode to linear [0, 1] RGB.
func (d *DDSImage) ToHDRImage(face, mip int) (*HDRImage, error) {
	m, err := d.validateLevel(face, mip)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidCubemap, err)
	}
	if err := validateHDRDimensions(m.Width, m.Height); err != nil {
		return nil, err
	}
	n := m.Width * m.Height
	rgb := make([][3]float32, n)
	switch d.Format {
	case DDSFormatRGBA16F, DDSFormatBC6HUF16, DDSFormatBC6HSF16:
		half := m.Data
		if d.Format != DDSFormatRGBA16F {
			half = decodeDDSBC6H(m.Data, m.Width, m.Height, d.Format == DDSFormatBC6HSF16)
		}
		for i := range n {
			off := i * 8
			rgb[i] = [3]float32{
				exrRadiance(float16ToFloat32(binary.LittleEndian.Uint16(half[off+0:]))),
				exrRadiance(float16ToFloat32(binary.LittleEndian.Uint16(half[off+2:]))),
				exrRadiance(float16ToFloat32(binary.LittleEndian.Uint16(half[off+4:]))),
			}
		}
	case DDSFormatRGBA32F:
		for i := range n {
			off := i * 16
			rgb[i] = [3]float32{
				exrRadiance(math.Float32frombits(binary.LittleEndian.Uint32(m.Data[off+0:]))),
				exrRadiance(math.Float32frombits(binary.LittleEndian.Uint32(m.Data[off+4:]))),
				exrRadiance(math.Float32frombits(binary.LittleEndian.Uint32(m.Data[off+8:]))),
			}
		}
	default:
		rgba, err := d.DecodeRGBA(face, mip)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidCubemap, err)
		}
		srgb := d.Format.IsSRGB()
		if srgb {
			ensureSRGBLUTs()
		}
		for i := range n {
			off := i * 4
			r, g, b := decodeTexelRGB(rgba.Pix[off+0], rgba.Pix[off+1], rgba.Pix[off+2], srgb)
			rgb[i] = [3]float32{float32(r), float32(g), float32(b)}
		}
	}
	return &HDRImage{
		Width:  m.Width,
		Height: m.Height,
		RGB:    rgb,
	}, nil
}

func (d *DDSImage) validateFaceMipChain(face int) error {
	if d == nil {
		return fmt.Errorf("%w: nil DDS image", ErrInvalidTexture)
	}
	if d.Width <= 0 || d.Width > maxDDSDimension || d.Height <= 0 || d.Height > maxDDSDimension {
		return fmt.Errorf("%w: invalid DDS dimensions %dx%d", ErrInvalidTexture, d.Width, d.Height)
	}
	if face < 0 || face >= len(d.Faces) {
		return fmt.Errorf("%w: DDS face %d out of range [0, %d)", ErrInvalidTexture, face, len(d.Faces))
	}
	levels := d.Faces[face]
	if len(levels) == 0 {
		return fmt.Errorf("%w: DDS face %d has no mip levels", ErrInvalidTexture, face)
	}
	maxMips := int(min(uint32(maxDDSMipCount), gpu.MaxMipLevels(uint32(d.Width), uint32(d.Height))))
	if len(levels) > maxMips {
		return fmt.Errorf("%w: DDS face %d has %d mip levels, max %d for %dx%d", ErrInvalidTexture, face, len(levels), maxMips, d.Width, d.Height)
	}
	for lvl, m := range levels {
		wantW, wantH := gpu.MipSize(uint32(d.Width), uint32(d.Height), uint32(lvl))
		if m.Width != int(wantW) || m.Height != int(wantH) {
			return fmt.Errorf("%w: DDS face %d mip %d has dimensions %dx%d, want %dx%d", ErrInvalidTexture, face, lvl, m.Width, m.Height, wantW, wantH)
		}
		if _, err := d.validateLevel(face, lvl); err != nil {
			return err
		}
	}
	return nil
}

// ToHDRCubemap converts a 6-face cubemap DDSImage (including all mip levels) into a linear floating-point [*HDRCubemap], preserving HDR radiance above 1.0 for RGBA16F, RGBA32F, and BC6H containers.
func (d *DDSImage) ToHDRCubemap() (*HDRCubemap, error) {
	if d == nil || !d.IsCubemap || len(d.Faces) != 6 || len(d.Faces[0]) == 0 {
		return nil, fmt.Errorf("%w: DDS image is not a 6-face cubemap", ErrInvalidCubemap)
	}
	if d.Width <= 0 || d.Width != d.Height {
		return nil, fmt.Errorf("%w: DDS cubemap faces must be square, got %dx%d", ErrInvalidCubemap, d.Width, d.Height)
	}
	mipCount := len(d.Faces[0])
	for face := range 6 {
		if len(d.Faces[face]) != mipCount {
			return nil, fmt.Errorf("%w: DDS cubemap face %d has %d mips, want %d", ErrInvalidCubemap, face, len(d.Faces[face]), mipCount)
		}
		if err := d.validateFaceMipChain(face); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidCubemap, err)
		}
	}
	cm := &HDRCubemap{Size: d.Width}
	if mipCount > 1 {
		cm.Mips = make([][6][][3]float32, mipCount-1)
	}
	for mip := range mipCount {
		var faces [6][][3]float32
		for face := range 6 {
			hdr, err := d.ToHDRImage(face, mip)
			if err != nil {
				return nil, err
			}
			faces[face] = hdr.RGB
		}
		if mip == 0 {
			cm.Faces = faces
		} else {
			cm.Mips[mip-1] = faces
		}
	}
	if err := cm.Validate(); err != nil {
		return nil, err
	}
	return cm, nil
}

// ToCubemap converts a 6-face cubemap DDSImage (including all mip levels) into
// an 8-bit [*Cubemap].
func (d *DDSImage) ToCubemap() (*Cubemap, error) {
	if d == nil || !d.IsCubemap || len(d.Faces) != 6 || len(d.Faces[0]) == 0 {
		return nil, fmt.Errorf("%w: DDS image is not a 6-face cubemap", ErrInvalidCubemap)
	}
	if d.Width <= 0 || d.Width != d.Height {
		return nil, fmt.Errorf("%w: DDS cubemap faces must be square, got %dx%d", ErrInvalidCubemap, d.Width, d.Height)
	}
	mipCount := len(d.Faces[0])
	for face := range 6 {
		if len(d.Faces[face]) != mipCount {
			return nil, fmt.Errorf("%w: DDS cubemap face %d has %d mips, want %d", ErrInvalidCubemap, face, len(d.Faces[face]), mipCount)
		}
		if err := d.validateFaceMipChain(face); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidCubemap, err)
		}
	}
	cm := &Cubemap{SRGB: d.Format.IsSRGB()}
	if mipCount > 1 {
		cm.Mips = make([][6]*image.RGBA, mipCount-1)
	}
	for mip := range mipCount {
		var faces [6]*image.RGBA
		for face := range 6 {
			nrgba, err := d.DecodeRGBA(face, mip)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrInvalidCubemap, err)
			}
			rgba := image.NewRGBA(nrgba.Rect)
			copy(rgba.Pix, nrgba.Pix)
			faces[face] = rgba
		}
		if mip == 0 {
			cm.Faces = faces
		} else {
			cm.Mips[mip-1] = faces
		}
	}
	if err := cm.Validate(); err != nil {
		return nil, err
	}
	return cm, nil
}

func resolveDDSFormat(base DDSFormat, cs DDSColorSpace) (DDSFormat, error) {
	switch cs {
	case DDSColorSpaceAuto:
		return base, nil
	case DDSColorSpaceSRGB:
		return base.withSRGB(true), nil
	case DDSColorSpaceLinear:
		return base.withSRGB(false), nil
	default:
		return DDSFormatUnknown, fmt.Errorf("%w: unknown DDS color space %d", ErrInvalidTexture, cs)
	}
}

type ddsUploadPlan struct {
	gpuFmt        gpu.TextureFormat
	mode          ddsUploadMode
	effective     DDSFormat
	premultiplied bool
}

type ddsUploadMode uint8

const (
	ddsUploadRaw           ddsUploadMode = iota // write DDSMip.Data verbatim
	ddsUploadDecodeRGBA8                        // decode to RGBA8
	ddsUploadDecodeR8                           // decode BC4 to R8Unorm
	ddsUploadDecodeRG8                          // decode BC5 to RG8Unorm
	ddsUploadFloat32To16F                       // downcast RGBA32F to RGBA16Float
	ddsUploadDecodeRGBA16F                      // decode BC6H to RGBA16Float
)

func (p ddsUploadPlan) decodedBytesPerPixel() uint64 {
	switch p.mode {
	case ddsUploadDecodeRGBA8:
		return 4
	case ddsUploadDecodeR8:
		return 1
	case ddsUploadDecodeRG8:
		return 2
	case ddsUploadFloat32To16F, ddsUploadDecodeRGBA16F:
		return 8
	default:
		return 0
	}
}

func checkDDSUploadDecodeBudget(plan ddsUploadPlan, faces [][]DDSMip) error {
	bpp := plan.decodedBytesPerPixel()
	if bpp == 0 {
		return nil
	}
	var total uint64
	for _, levels := range faces {
		for _, m := range levels {
			sz := uint64(m.Width) * uint64(m.Height) * bpp
			if sz > maxDDSTotalBytes-total {
				return fmt.Errorf("%w: DDS CPU decode across %d face(s) exceeds %d-byte limit", ErrInvalidTexture, len(faces), maxDDSTotalBytes)
			}
			total += sz
		}
	}
	return nil
}

func planDDSUpload(dev *gpu.Device, srcFormat DDSFormat, premultiplied bool, width, height int, opts DDSUpload) (ddsUploadPlan, error) {
	eff, err := resolveDDSFormat(srcFormat, opts.ColorSpace)
	if err != nil {
		return ddsUploadPlan{}, err
	}
	rgbaFmt := gpu.FormatRGBA8Unorm
	if eff.IsSRGB() {
		rgbaFmt = gpu.FormatRGBA8UnormSRGB
	}
	if opts.ForceRGBA8 || premultiplied {
		return ddsUploadPlan{gpuFmt: rgbaFmt, mode: ddsUploadDecodeRGBA8, effective: eff, premultiplied: premultiplied}, nil
	}

	switch eff {
	case DDSFormatBC1, DDSFormatBC1SRGB, DDSFormatBC3, DDSFormatBC3SRGB, DDSFormatBC7, DDSFormatBC7SRGB:
		if gpuFmt, ok := eff.GPUFormat(); ok && width%4 == 0 && height%4 == 0 && dev.SupportsCompressedFormat(gpuFmt) {
			return ddsUploadPlan{gpuFmt: gpuFmt, mode: ddsUploadRaw, effective: eff}, nil
		}
		return ddsUploadPlan{gpuFmt: rgbaFmt, mode: ddsUploadDecodeRGBA8, effective: eff}, nil
	case DDSFormatBC2, DDSFormatBC2SRGB:
		return ddsUploadPlan{gpuFmt: rgbaFmt, mode: ddsUploadDecodeRGBA8, effective: eff}, nil
	case DDSFormatBC4:
		return ddsUploadPlan{gpuFmt: gpu.FormatR8Unorm, mode: ddsUploadDecodeR8, effective: eff}, nil
	case DDSFormatBC5:
		return ddsUploadPlan{gpuFmt: gpu.FormatRG8Unorm, mode: ddsUploadDecodeRG8, effective: eff}, nil
	case DDSFormatBGRA8SRGB:
		if dev.SupportsFormat(gpu.FormatBGRA8UnormSRGB) {
			return ddsUploadPlan{gpuFmt: gpu.FormatBGRA8UnormSRGB, mode: ddsUploadRaw, effective: eff}, nil
		}
		return ddsUploadPlan{gpuFmt: gpu.FormatRGBA8UnormSRGB, mode: ddsUploadDecodeRGBA8, effective: eff}, nil
	case DDSFormatRGBA32F:
		if dev.SupportsFormatUsage(gpu.FormatRGBA32Float, gpu.FormatUsageSampled|gpu.FormatUsageFilterable) {
			return ddsUploadPlan{gpuFmt: gpu.FormatRGBA32Float, mode: ddsUploadRaw, effective: eff}, nil
		}
		if dev.SupportsFormat(gpu.FormatRGBA16Float) {
			return ddsUploadPlan{gpuFmt: gpu.FormatRGBA16Float, mode: ddsUploadFloat32To16F, effective: eff}, nil
		}
		return ddsUploadPlan{gpuFmt: gpu.FormatRGBA8Unorm, mode: ddsUploadDecodeRGBA8, effective: eff}, nil
	case DDSFormatBC6HUF16, DDSFormatBC6HSF16:
		// NSGo has no BC6H GPU format (https://github.com/nsgo-dev/nsgo/issues/5636), so BC6H always decodes on the CPU, keeping its half floats where the device has RGBA16Float.
		if dev.SupportsFormat(gpu.FormatRGBA16Float) {
			return ddsUploadPlan{gpuFmt: gpu.FormatRGBA16Float, mode: ddsUploadDecodeRGBA16F, effective: eff}, nil
		}
		return ddsUploadPlan{gpuFmt: gpu.FormatRGBA8Unorm, mode: ddsUploadDecodeRGBA8, effective: eff}, nil
	case DDSFormatRGBA16F:
		if dev.SupportsFormat(gpu.FormatRGBA16Float) {
			return ddsUploadPlan{gpuFmt: gpu.FormatRGBA16Float, mode: ddsUploadRaw, effective: eff}, nil
		}
		return ddsUploadPlan{gpuFmt: gpu.FormatRGBA8Unorm, mode: ddsUploadDecodeRGBA8, effective: eff}, nil
	default:
		if gpuFmt, ok := eff.GPUFormat(); ok {
			return ddsUploadPlan{gpuFmt: gpuFmt, mode: ddsUploadRaw, effective: eff}, nil
		}
		return ddsUploadPlan{gpuFmt: rgbaFmt, mode: ddsUploadDecodeRGBA8, effective: eff}, nil
	}
}

// float32ToHalfSignedFinite converts any float32 to a finite IEEE 754 binary16
// value preserving negative signs (mapping NaN to 0 and clamping magnitude to
// [-maxHDRChannel, +maxHDRChannel]) so signed float textures such as normal or
// velocity maps do not lose negative values on RGBA16Float fallback.
func float32ToHalfSignedFinite(f float32) uint16 {
	if math.IsNaN(float64(f)) || f == 0 {
		return 0
	}
	if f < 0 {
		return 0x8000 | float32ToHalfFinite(-f)
	}
	return float32ToHalfFinite(f)
}

func prepareDDSMipBytes(plan ddsUploadPlan, m DDSMip) ([]byte, uint32, error) {
	switch plan.mode {
	case ddsUploadRaw:
		var bytesPerRow uint32
		if plan.gpuFmt.IsCompressed() {
			bw, _ := plan.gpuFmt.BlockSize()
			bytesPerRow = (uint32(m.Width) + bw - 1) / bw * plan.gpuFmt.BytesPerBlock()
		} else {
			bytesPerRow = uint32(m.Width) * uint32(plan.effective.BytesPerBlock())
		}
		return m.Data, bytesPerRow, nil
	case ddsUploadDecodeR8:
		return decodeDDSBC4R8(m.Data, m.Width, m.Height), uint32(m.Width), nil
	case ddsUploadDecodeRG8:
		return decodeDDSBC5RG8(m.Data, m.Width, m.Height), uint32(m.Width * 2), nil
	case ddsUploadDecodeRGBA16F:
		return decodeDDSBC6H(m.Data, m.Width, m.Height, plan.effective == DDSFormatBC6HSF16), uint32(m.Width * 8), nil
	case ddsUploadFloat32To16F:
		n := m.Width * m.Height
		out := make([]byte, n*8)
		for i := range n {
			sOff := i * 16
			dOff := i * 8
			for ch := range 4 {
				f := math.Float32frombits(binary.LittleEndian.Uint32(m.Data[sOff+ch*4:]))
				binary.LittleEndian.PutUint16(out[dOff+ch*2:], float32ToHalfSignedFinite(f))
			}
		}
		return out, uint32(m.Width * 8), nil
	default: // ddsUploadDecodeRGBA8
		img, err := decodeDDSLevelRGBA(plan.effective, plan.premultiplied, m)
		if err != nil {
			return nil, 0, err
		}
		return img.Pix, uint32(img.Stride), nil
	}
}

// UploadDDS uploads a decoded 2D [*DDSImage] (with every mip level it holds) to dev, scoped to cx. Block-compressed formats supported by dev (BC1, BC3, BC7 with 4-aligned base dimensions) and float HDR formats (RGBA16F, RGBA32F) upload natively; BC6H decodes on the CPU to RGBA16Float, and other unsupported formats decode on the CPU, so every DDS loads on every backend. Passing a cubemap returns an error wrapping [ErrInvalidTexture] (use [UploadDDSCubemap] for cubemaps).
func UploadDDS(cx *core.Scope, dev *gpu.Device, img *DDSImage, opts DDSUpload) (*GPUTexture, error) {
	if img == nil || len(img.Faces) == 0 || len(img.Faces[0]) == 0 {
		return nil, fmt.Errorf("%w: invalid DDS image", ErrInvalidTexture)
	}
	if img.IsCubemap {
		return nil, fmt.Errorf("%w: DDS image is a cubemap (use UploadDDSCubemap)", ErrInvalidTexture)
	}
	if err := img.validateFaceMipChain(0); err != nil {
		return nil, err
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	plan, err := planDDSUpload(dev, img.Format, img.Premultiplied, img.Width, img.Height, opts)
	if err != nil {
		return nil, err
	}
	if err := checkDDSUploadDecodeBudget(plan, img.Faces[:1]); err != nil {
		return nil, err
	}

	levels := img.Faces[0]
	prepared := make([][]byte, len(levels))
	strides := make([]uint32, len(levels))
	for lvl, m := range levels {
		data, bpr, err := prepareDDSMipBytes(plan, m)
		if err != nil {
			return nil, err
		}
		prepared[lvl] = data
		strides[lvl] = bpr
	}

	w, h := uint32(img.Width), uint32(img.Height)
	label := opts.Label
	if label == "" {
		label = "render3d.dds"
	}
	tex, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     label,
		Dimension: gpu.Dim2D,
		Width:     w,
		Height:    h,
		MipLevels: uint32(len(levels)),
		Format:    plan.gpuFmt,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	for lvl := range prepared {
		dev.WriteTextureMip(tex, uint32(lvl), 0, prepared[lvl], strides[lvl])
	}
	gt := &GPUTexture{
		tex:       tex,
		width:     w,
		height:    h,
		mipLevels: uint32(len(levels)),
		format:    plan.gpuFmt,
	}
	gt.trackID = trackGPUResource(cx, GPUResource{
		Label:  label,
		Kind:   GPUResourceTexture,
		Bytes:  gt.ByteSize(),
		Format: plan.gpuFmt.String(),
		Owner:  "texture",
	})
	return gt, nil
}

// LoadDDSTexture decodes a 2D DDS stream from r and uploads it to dev, scoped to cx.
func LoadDDSTexture(cx *core.Scope, dev *gpu.Device, r io.Reader, opts DDSUpload) (*GPUTexture, error) {
	img, err := DecodeDDS(r)
	if err != nil {
		return nil, err
	}
	return UploadDDS(cx, dev, img, opts)
}

// LoadDDSFromBytes decodes a 2D DDS file from data and uploads it to dev, scoped to cx.
func LoadDDSFromBytes(cx *core.Scope, dev *gpu.Device, data []byte, opts DDSUpload) (*GPUTexture, error) {
	return LoadDDSTexture(cx, dev, bytes.NewReader(data), opts)
}

// UploadDDSCubemap uploads a decoded 6-face cubemap [*DDSImage] (with every face
// and mip level) to dev as a [*GPUCubemap], scoped to cx.
func UploadDDSCubemap(cx *core.Scope, dev *gpu.Device, img *DDSImage, opts DDSUpload) (*GPUCubemap, error) {
	if img == nil || !img.IsCubemap || len(img.Faces) != 6 || len(img.Faces[0]) == 0 {
		return nil, fmt.Errorf("%w: DDS image is not a valid 6-face cubemap", ErrInvalidCubemap)
	}
	if img.Width <= 0 || img.Width != img.Height {
		return nil, fmt.Errorf("%w: DDS cubemap faces must be square, got %dx%d", ErrInvalidCubemap, img.Width, img.Height)
	}
	mipCount := len(img.Faces[0])
	for face := range 6 {
		if len(img.Faces[face]) != mipCount {
			return nil, fmt.Errorf("%w: DDS cubemap face %d has %d mips, want %d", ErrInvalidCubemap, face, len(img.Faces[face]), mipCount)
		}
		if err := img.validateFaceMipChain(face); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidCubemap, err)
		}
	}
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	plan, err := planDDSUpload(dev, img.Format, img.Premultiplied, img.Width, img.Height, opts)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidCubemap, err)
	}
	if err := checkDDSUploadDecodeBudget(plan, img.Faces); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidCubemap, err)
	}

	prepared := make([][6][]byte, mipCount)
	strides := make([][6]uint32, mipCount)
	for face := range 6 {
		for lvl, m := range img.Faces[face] {
			data, bpr, err := prepareDDSMipBytes(plan, m)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrInvalidCubemap, err)
			}
			prepared[lvl][face] = data
			strides[lvl][face] = bpr
		}
	}

	size := uint32(img.Width)
	label := opts.Label
	if label == "" {
		label = "render3d.dds_cubemap"
	}
	tex, err := dev.CreateTexture(cx, gpu.TextureDesc{
		Label:     label,
		Dimension: gpu.DimCube,
		Width:     size,
		Height:    size,
		Layers:    6,
		MipLevels: uint32(mipCount),
		Format:    plan.gpuFmt,
		Usage:     gpu.TextureSampled | gpu.TextureCopyDst,
		Retained:  opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	for lvl := range mipCount {
		for face := range 6 {
			dev.WriteTextureMip(tex, uint32(lvl), uint32(face), prepared[lvl][face], strides[lvl][face])
		}
	}
	samp, err := dev.CreateSampler(cx, gpu.SamplerDesc{
		Label:        label + " sampler",
		MinFilter:    gpu.FilterLinear,
		MagFilter:    gpu.FilterLinear,
		MipmapFilter: gpu.FilterLinear,
		AddressU:     gpu.AddressClampToEdge,
		AddressV:     gpu.AddressClampToEdge,
		AddressW:     gpu.AddressClampToEdge,
		Retained:     opts.Retained,
	})
	if err != nil {
		_ = tex.Close()
		return nil, err
	}
	cmGPU := &GPUCubemap{
		tex:       tex,
		sampler:   samp,
		size:      size,
		mipLevels: uint32(mipCount),
		format:    plan.gpuFmt,
	}
	cmGPU.trackID = trackGPUResource(cx, GPUResource{
		Label:  label,
		Kind:   GPUResourceTexture,
		Bytes:  cmGPU.ByteSize(),
		Format: plan.gpuFmt.String(),
		Owner:  "skybox",
	})
	return cmGPU, nil
}

// LoadDDSCubeTexture decodes a 6-face cubemap DDS stream from r and uploads it to dev, scoped to cx.
func LoadDDSCubeTexture(cx *core.Scope, dev *gpu.Device, r io.Reader, opts DDSUpload) (*GPUCubemap, error) {
	img, err := DecodeDDS(r)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidCubemap, err)
	}
	return UploadDDSCubemap(cx, dev, img, opts)
}

// LoadDDSCubeFromBytes decodes a 6-face cubemap DDS file from data and uploads it to dev, scoped to cx.
func LoadDDSCubeFromBytes(cx *core.Scope, dev *gpu.Device, data []byte, opts DDSUpload) (*GPUCubemap, error) {
	return LoadDDSCubeTexture(cx, dev, bytes.NewReader(data), opts)
}

// --- Pure-Go BC2, BC4, and BC5 block decoders ---

func ddsRGB565To888(c uint16) (r, g, b uint8) {
	r5 := uint8((c >> 11) & 0x1F)
	g6 := uint8((c >> 5) & 0x3F)
	b5 := uint8(c & 0x1F)
	return (r5 << 3) | (r5 >> 2), (g6 << 2) | (g6 >> 4), (b5 << 3) | (b5 >> 2)
}

func decodeDDSBC2(raw []byte, width, height int) *image.NRGBA {
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	bw := (width + 3) / 4
	bh := (height + 3) / 4
	for by := range bh {
		for bx := range bw {
			off := (by*bw + bx) * 16
			if off+16 > len(raw) {
				break
			}
			alphaBits := binary.LittleEndian.Uint64(raw[off : off+8])
			c0 := binary.LittleEndian.Uint16(raw[off+8 : off+10])
			c1 := binary.LittleEndian.Uint16(raw[off+10 : off+12])
			indices := binary.LittleEndian.Uint32(raw[off+12 : off+16])
			r0, g0, b0 := ddsRGB565To888(c0)
			r1, g1, b1 := ddsRGB565To888(c1)
			pal := [4][3]uint8{
				{r0, g0, b0},
				{r1, g1, b1},
				{uint8((2*int(r0) + int(r1) + 1) / 3), uint8((2*int(g0) + int(g1) + 1) / 3), uint8((2*int(b0) + int(b1) + 1) / 3)},
				{uint8((int(r0) + 2*int(r1) + 1) / 3), uint8((int(g0) + 2*int(g1) + 1) / 3), uint8((int(b0) + 2*int(b1) + 1) / 3)},
			}
			for dy := range 4 {
				py := by*4 + dy
				if py >= height {
					continue
				}
				rowOff := py * dst.Stride
				for dx := range 4 {
					px := bx*4 + dx
					if px >= width {
						continue
					}
					i := dy*4 + dx
					c := pal[(indices>>(2*i))&3]
					a4 := uint8((alphaBits >> (4 * i)) & 0xF)
					dOff := rowOff + px*4
					dst.Pix[dOff+0] = c[0]
					dst.Pix[dOff+1] = c[1]
					dst.Pix[dOff+2] = c[2]
					dst.Pix[dOff+3] = (a4 << 4) | a4
				}
			}
		}
	}
	return dst
}

func decodeDDSBC4Block(src []byte) (vals [16]uint8) {
	v0, v1 := src[0], src[1]
	var pal [8]uint8
	pal[0] = v0
	pal[1] = v1
	if v0 > v1 {
		for k := 2; k < 8; k++ {
			pal[k] = uint8(((8-k)*int(v0) + (k-1)*int(v1) + 3) / 7)
		}
	} else {
		for k := 2; k < 6; k++ {
			pal[k] = uint8(((6-k)*int(v0) + (k-1)*int(v1) + 2) / 5)
		}
		pal[6] = 0
		pal[7] = 255
	}
	var bits uint64
	for i := range 6 {
		bits |= uint64(src[2+i]) << (8 * i)
	}
	for i := range 16 {
		vals[i] = pal[(bits>>(3*i))&7]
	}
	return vals
}

func decodeDDSBC4R8(raw []byte, width, height int) []byte {
	out := make([]byte, width*height)
	bw := (width + 3) / 4
	bh := (height + 3) / 4
	for by := range bh {
		for bx := range bw {
			off := (by*bw + bx) * 8
			if off+8 > len(raw) {
				break
			}
			vals := decodeDDSBC4Block(raw[off : off+8])
			for dy := range 4 {
				py := by*4 + dy
				if py >= height {
					continue
				}
				for dx := range 4 {
					px := bx*4 + dx
					if px >= width {
						continue
					}
					out[py*width+px] = vals[dy*4+dx]
				}
			}
		}
	}
	return out
}

func decodeDDSBC4RGBA(raw []byte, width, height int) *image.NRGBA {
	r8 := decodeDDSBC4R8(raw, width, height)
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i, v := range r8 {
		off := i * 4
		dst.Pix[off+0] = v
		dst.Pix[off+1] = 0
		dst.Pix[off+2] = 0
		dst.Pix[off+3] = 255
	}
	return dst
}

func decodeDDSBC5RG8(raw []byte, width, height int) []byte {
	out := make([]byte, width*height*2)
	bw := (width + 3) / 4
	bh := (height + 3) / 4
	for by := range bh {
		for bx := range bw {
			off := (by*bw + bx) * 16
			if off+16 > len(raw) {
				break
			}
			rVals := decodeDDSBC4Block(raw[off : off+8])
			gVals := decodeDDSBC4Block(raw[off+8 : off+16])
			for dy := range 4 {
				py := by*4 + dy
				if py >= height {
					continue
				}
				for dx := range 4 {
					px := bx*4 + dx
					if px >= width {
						continue
					}
					i := dy*4 + dx
					dOff := (py*width + px) * 2
					out[dOff+0] = rVals[i]
					out[dOff+1] = gVals[i]
				}
			}
		}
	}
	return out
}

func decodeDDSBC5RGBA(raw []byte, width, height int) *image.NRGBA {
	rg8 := decodeDDSBC5RG8(raw, width, height)
	dst := image.NewNRGBA(image.Rect(0, 0, width, height))
	n := width * height
	for i := range n {
		off := i * 4
		dst.Pix[off+0] = rg8[i*2+0]
		dst.Pix[off+1] = rg8[i*2+1]
		dst.Pix[off+2] = 0
		dst.Pix[off+3] = 255
	}
	return dst
}
