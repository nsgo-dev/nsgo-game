package ktx2

import (
	"errors"
	"fmt"
	"image"
)

// EncodeCubemap encodes faces, a cubemap's six square base images of one size in +X, -X, +Y, -Y, +Z, -Z order, as a KTX2 v2.0 cubemap (faceCount 6) in any format [Encode] writes, generating each face's mip chain down to 1x1 when opts.Mipmaps is set. Float cubemaps are encoded with [EncodeFloatCubemap].
func EncodeCubemap(faces [6]image.Image, opts Options) ([]byte, error) {
	format, vkFmt, err := encodeFormat(opts)
	if err != nil {
		return nil, err
	}
	var size int
	for i, img := range faces {
		if img == nil {
			return nil, fmt.Errorf("ktx2: cubemap face %d is nil", i)
		}
		b := img.Bounds()
		if b.Dx() <= 0 || b.Dx() != b.Dy() {
			return nil, fmt.Errorf("ktx2: cubemap face %d is %dx%d, not a non-empty square", i, b.Dx(), b.Dy())
		}
		if i == 0 {
			size = b.Dx()
		} else if b.Dx() != size {
			return nil, fmt.Errorf("ktx2: cubemap face %d is %dx%d, not %dx%d like face 0", i, b.Dx(), b.Dy(), size, size)
		}
	}
	if size > maxTextureDimension {
		return nil, errors.New("ktx2: cubemap faces exceed the maximum texture dimension")
	}

	var mips [6][]*image.NRGBA
	hasAlpha := false
	for i, img := range faces {
		if opts.Mipmaps {
			mips[i] = GenerateMipmaps(img, opts.SRGB)
		} else {
			mips[i] = []*image.NRGBA{ToNRGBA(img)}
		}
		hasAlpha = hasAlpha || imageHasAlpha(mips[i][0])
	}
	raw := make([][]byte, len(mips[0]))
	for lvl := range raw {
		var data []byte
		for face := range mips {
			data = append(data, encodeLevel(mips[face][lvl], format, opts.SRGB)...)
		}
		raw[lvl] = data
	}
	return assembleContainer(containerSpec{
		format:           format,
		vkFormat:         vkFmt,
		typeSize:         1,
		width:            size,
		height:           size,
		faces:            6,
		supercompression: opts.Supercompression,
		dfd:              buildDFD(format, opts.SRGB, hasAlpha),
		kvd:              buildKVD(opts.KVD),
	}, raw)
}
