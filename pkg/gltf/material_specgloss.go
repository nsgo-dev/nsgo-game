package gltf

import (
	"encoding/json"
	"fmt"
	"image"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ExtMaterialsPBRSpecularGlossiness names the archived Khronos KHR_materials_pbrSpecularGlossiness extension, which [Load] converts to metallic-roughness and records in [Material.ConvertedFrom].
const ExtMaterialsPBRSpecularGlossiness = "KHR_materials_pbrSpecularGlossiness"

// dielectricSpecular is the F0 reflectance of a non-metal (IOR 1.5) that the metallic-roughness model assumes.
const dielectricSpecular = 0.04

// specGlossSampleLimit caps how many texels per axis are read when averaging a specularGlossinessTexture, so a large texture costs no more than a small one.
const specGlossSampleLimit = 256

type rawSpecGlossExt struct {
	DiffuseFactor             json.RawMessage `json:"diffuseFactor"`
	DiffuseTexture            json.RawMessage `json:"diffuseTexture"`
	SpecularFactor            json.RawMessage `json:"specularFactor"`
	GlossinessFactor          json.RawMessage `json:"glossinessFactor"`
	SpecularGlossinessTexture json.RawMessage `json:"specularGlossinessTexture"`
}

// convertSpecularGlossiness replaces mat's metallic-roughness inputs with an approximation of the specular-glossiness payload raw. It follows the Babylon.js glTF exporter: metallic is solved from the perceived brightness of diffuse and specular, base colour blends the diffuse and specular colours by metallic, and roughness is 1 - glossiness. A specularGlossinessTexture cannot become a metallicRoughness texture without re-encoding pixels, so its average specular and glossiness are folded into the factors instead; when its image cannot be decoded the factors are used alone.
func (d *Document) convertSpecularGlossiness(mat *Material, raw json.RawMessage) error {
	ext := ExtMaterialsPBRSpecularGlossiness
	if !isJSONObject(raw) {
		return fmt.Errorf("%s must be a JSON object", ext)
	}
	var r rawSpecGlossExt
	if err := json.Unmarshal(raw, &r); err != nil {
		return fmt.Errorf("parse %s: %w", ext, err)
	}
	diffuse := [4]float32{1, 1, 1, 1}
	if err := parseUnitVector(ext, "diffuseFactor", r.DiffuseFactor, diffuse[:]); err != nil {
		return err
	}
	specular := [3]float32{1, 1, 1}
	if err := parseUnitVector(ext, "specularFactor", r.SpecularFactor, specular[:]); err != nil {
		return err
	}
	glossiness := float32(1)
	if len(r.GlossinessFactor) > 0 {
		v, err := parseExtScalar(ext, "glossinessFactor", r.GlossinessFactor)
		if err != nil {
			return err
		}
		if v < 0 || v > 1 {
			return fmt.Errorf("%s glossinessFactor %g must be in [0, 1]", ext, v)
		}
		glossiness = v
	}
	diffuseTex, err := d.parseExtTextureRef(ext, "diffuseTexture", r.DiffuseTexture, false)
	if err != nil {
		return err
	}
	sgTex, err := d.parseExtTextureRef(ext, "specularGlossinessTexture", r.SpecularGlossinessTexture, false)
	if err != nil {
		return err
	}
	if sgTex != nil {
		if avgSpec, avgGloss, ok := d.averageSpecularGlossiness(sgTex.TextureIndex); ok {
			for i := range specular {
				specular[i] *= avgSpec[i]
			}
			glossiness *= avgGloss
		}
	}

	base, metallic := specularToMetallic([3]float32{diffuse[0], diffuse[1], diffuse[2]}, specular)
	mat.BaseColorFactor = math3d.Vec4{X: base[0], Y: base[1], Z: base[2], W: diffuse[3]}
	mat.BaseColorTexture = diffuseTex
	mat.MetallicFactor = metallic
	mat.RoughnessFactor = 1 - glossiness
	mat.MetallicRoughnessTexture = nil
	mat.ConvertedFrom = ext
	return nil
}

// specularToMetallic solves the metallic factor and base colour that best reproduce a diffuse and specular colour pair under the metallic-roughness model.
func specularToMetallic(diffuse, specular [3]float32) (base [3]float32, metallic float32) {
	oneMinusSpec := 1 - float64(max(specular[0], specular[1], specular[2]))
	m := solveMetallic(perceivedBrightness(diffuse), perceivedBrightness(specular), oneMinusSpec)
	const eps = 1e-6
	fromDiffuse := oneMinusSpec / (1 - dielectricSpecular) / max(1-m, eps)
	fromSpecular := 1 / max(m, eps)
	t := m * m
	for i := range base {
		d := float64(diffuse[i]) * fromDiffuse
		s := (float64(specular[i]) - dielectricSpecular*(1-m)) * fromSpecular
		base[i] = float32(math.Min(math.Max(d+(s-d)*t, 0), 1))
	}
	return base, float32(m)
}

func solveMetallic(diffuse, specular, oneMinusSpec float64) float64 {
	if specular < dielectricSpecular {
		return 0
	}
	const a = dielectricSpecular
	b := diffuse*oneMinusSpec/(1-a) + specular - 2*a
	c := a - specular
	disc := b*b - 4*a*c
	return math.Min(math.Max((-b+math.Sqrt(disc))/(2*a), 0), 1)
}

func perceivedBrightness(c [3]float32) float64 {
	r, g, b := float64(c[0]), float64(c[1]), float64(c[2])
	return math.Sqrt(0.299*r*r + 0.587*g*g + 0.114*b*b)
}

// averageSpecularGlossiness returns the mean linear specular colour and mean glossiness of the texture at textureIndex, reporting false when its image is missing or cannot be decoded.
func (d *Document) averageSpecularGlossiness(textureIndex int) (spec [3]float32, gloss float32, ok bool) {
	src := d.Textures[textureIndex].ImageIndex()
	if src < 0 || src >= len(d.Images) {
		return spec, 0, false
	}
	img, err := d.DecodeImage(src)
	if err != nil {
		return spec, 0, false
	}
	b := img.Bounds()
	if b.Empty() {
		return spec, 0, false
	}
	stepX := max(1, (b.Dx()+specGlossSampleLimit-1)/specGlossSampleLimit)
	stepY := max(1, (b.Dy()+specGlossSampleLimit-1)/specGlossSampleLimit)
	var sum [4]float64
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			r, g, bl, a := straightRGBA(img, x, y)
			sum[0] += srgbToLinear(r)
			sum[1] += srgbToLinear(g)
			sum[2] += srgbToLinear(bl)
			sum[3] += a
			n++
		}
	}
	for i := range spec {
		spec[i] = float32(sum[i] / float64(n))
	}
	return spec, float32(sum[3] / float64(n)), true
}

// straightRGBA returns the non-premultiplied channels of img at (x, y) in [0, 1]; the specular colour must survive texels whose glossiness (alpha) is 0.
func straightRGBA(img image.Image, x, y int) (r, g, b, a float64) {
	if n, isNRGBA := img.(*image.NRGBA); isNRGBA {
		c := n.NRGBAAt(x, y)
		return float64(c.R) / 255, float64(c.G) / 255, float64(c.B) / 255, float64(c.A) / 255
	}
	if n, isNRGBA64 := img.(*image.NRGBA64); isNRGBA64 {
		c := n.NRGBA64At(x, y)
		return float64(c.R) / 65535, float64(c.G) / 65535, float64(c.B) / 65535, float64(c.A) / 65535
	}
	pr, pg, pb, pa := img.At(x, y).RGBA()
	if pa == 0 {
		return 0, 0, 0, 0
	}
	fa := float64(pa)
	return float64(pr) / fa, float64(pg) / fa, float64(pb) / fa, fa / 65535
}

func srgbToLinear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

// parseUnitVector fills out from the JSON number array raw when present, requiring len(out) finite components in [0, 1].
func parseUnitVector(ext, field string, raw json.RawMessage, out []float32) error {
	if len(raw) == 0 {
		return nil
	}
	var vals []float32
	if isJSONNull(raw) || json.Unmarshal(raw, &vals) != nil || len(vals) != len(out) {
		return fmt.Errorf("%s %s must be an array of %d numbers", ext, field, len(out))
	}
	for i, v := range vals {
		if !finite32(v) || v < 0 || v > 1 {
			return fmt.Errorf("%s %s[%d] %g must be in [0, 1]", ext, field, i, v)
		}
	}
	copy(out, vals)
	return nil
}
