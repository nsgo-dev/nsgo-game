package scenemodel

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// exportImage is a texture's picture as a GLB holds it, or why it has none.
type exportImage struct {
	bytes []byte
	key   exportImgKey
	err   error
}

// encodeExportImage is the picture of tex: the file it came from when it is unchanged, else a PNG.
func encodeExportImage(tex *Texture) exportImage {
	if raw, mime, ok := exportableEncodedImage(tex); ok {
		return exportImage{bytes: raw, key: exportImgKey{mime: mime, hash: sha256.Sum256(raw)}}
	}
	// Normalize through PixelBufferFromImageRGBA8 so PNG encoding matches the exact straight-alpha RGBA8 pixels Renderer uploads to the GPU (including JPEG and non-zero-origin sub-images).
	pb, err := render3d.PixelBufferFromImageRGBA8(tex.Image)
	if err != nil {
		return exportImage{err: err}
	}
	nrgba := &image.NRGBA{
		Pix:    pb.Pixels,
		Stride: pb.Stride,
		Rect:   image.Rect(0, 0, pb.Width, pb.Height),
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, nrgba); err != nil {
		return exportImage{err: fmt.Errorf("encode PNG: %w", err)}
	}
	return exportImage{bytes: buf.Bytes(), key: exportImgKey{mime: "image/png", hash: sha256.Sum256(buf.Bytes())}}
}

// encodeImages encodes, each on a core of its own, the textures every exported material writes, which take most of an export's time. exportImage encodes whatever is left out here when it comes to it, and alone reports an error.
func (e *glbExporter) encodeImages() {
	var texs []*Texture
	e.encodedImages = map[*Texture]exportImage{}
	for _, d := range e.built.Drawables {
		if d == nil || !e.nodeIncluded(d.Node) || d.LODLevel() > 0 && !e.opts.LODs {
			continue
		}
		for i := range d.Parts {
			m := &d.Parts[i].Material
			if m.Shader != nil || m.ShaderGraph != nil {
				continue
			}
			for _, tex := range [...]*Texture{m.BaseColorTexture, m.MetallicRoughnessTexture, m.NormalTexture, m.OcclusionTexture, m.EmissiveTexture} {
				if tex == nil || tex.Image == nil {
					continue
				}
				if _, ok := e.encodedImages[tex]; !ok {
					e.encodedImages[tex] = exportImage{}
					texs = append(texs, tex)
				}
			}
		}
	}
	if len(texs) < 2 {
		clear(e.encodedImages)
		return
	}
	imgs := make([]exportImage, len(texs))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), len(texs)) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < len(texs); i = int(next.Add(1)) - 1 {
				imgs[i] = encodeExportImage(texs[i])
			}
		})
	}
	wg.Wait()
	for i, tex := range texs {
		e.encodedImages[tex] = imgs[i]
	}
}
