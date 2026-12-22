package scenemodel

import (
	"fmt"
	pathpkg "path"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// lightProjectorTexture loads a spot or point light's projector cookie asset.
// Spot lights accept standard 2D images (PNG, JPEG, WebP, KTX2). Point lights accept single-image cubemap layouts (6x1/1x6 strip, 4x3/3x4 cross) or ANSI/IESNA LM-63 .ies photometric profiles baked into a 6x1 sRGB cubemap strip.
func (b *builder) lightProjectorTexture(kind sceneformat.LightKind, projectorPath string) (*Texture, error) {
	if strings.EqualFold(pathpkg.Ext(projectorPath), ".ies") {
		if kind != sceneformat.LightPoint {
			return nil, fmt.Errorf("scenemodel: IES photometric profile %q is only supported on point lights", projectorPath)
		}
		key := fileTexKey{
			path:           projectorPath,
			sampler:        render3d.SamplerLinearClamp(),
			mipmaps:        false,
			explicitFilter: true,
		}
		return b.materialTexture(key, func() (*Texture, error) {
			return loadIESProjectorTexture(b.models, key)
		})
	}

	tex, err := b.fileTexture(projectorPath, render3d.SamplerLinearClamp(), false, true)
	if err != nil {
		return nil, err
	}
	if kind == sceneformat.LightPoint {
		w, h, err := projectorTextureDimensions(tex)
		if err != nil {
			return nil, err
		}
		if err := render3d.ValidatePointCookieDimensions(w, h); err != nil {
			return nil, err
		}
	}
	return tex, nil
}

func loadIESProjectorTexture(models ModelResolver, key fileTexKey) (*Texture, error) {
	br, ok := models.(BytesResolver)
	if !ok || br == nil {
		return nil, fmt.Errorf("scenemodel: IES projector %q requires a BytesResolver", key.path)
	}
	raw, err := br.Bytes(key.path)
	if err != nil {
		return nil, err
	}
	prof, err := render3d.ParseIES(raw)
	if err != nil {
		return nil, err
	}
	strip, err := prof.ToCubemapStrip(render3d.DefaultIESCookieFaceSize)
	if err != nil {
		return nil, err
	}
	return &Texture{
		Name:    key.path,
		Image:   strip,
		Sampler: key.sampler,
		Mipmaps: false,
		key:     textureKey{file: key, valid: true},
	}, nil
}

func projectorTextureDimensions(t *Texture) (w, h int, err error) {
	if t == nil {
		return 0, 0, fmt.Errorf("scenemodel: nil projector texture")
	}
	if t.KTX2 != nil && len(t.KTX2.Bytes) > 0 {
		hdr, _, err := ktx2.DecodeHeader(t.KTX2.Bytes)
		if err != nil {
			return 0, 0, err
		}
		return int(hdr.PixelWidth), int(hdr.PixelHeight), nil
	}
	if t.Image == nil {
		return 0, 0, fmt.Errorf("scenemodel: projector texture %q has no image data", t.Name)
	}
	b := t.Image.Bounds()
	return b.Dx(), b.Dy(), nil
}
