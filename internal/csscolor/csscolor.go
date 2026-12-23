// Package csscolor parses CSS colors in game data into concrete NSGo colors.
package csscolor

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// Parse reads a CSS color like core.ParseColor but refuses currentColor and color-mix() expressions over it. core.ParseColor returns those as deferred colors that only a widget scope can resolve; game data is drawn, baked, animated and serialized outside any scope, where reading a deferred color's channels panics or yields an unrelated color.
func Parse(s string) (core.Color, error) {
	c, err := core.ParseColor(s)
	if err != nil {
		return 0, err
	}
	if c.IsDeferred() {
		return 0, fmt.Errorf("%q is not a concrete color: currentColor has no value in game data", s)
	}
	return c, nil
}

// ParseLinearRGB reads a concrete CSS color into linear RGB float32 channels.
// CSS Color 4 color(srgb-linear r g b [/ alpha]) strings are parsed directly into
// finite, non-negative float32 channels without 8-bit sRGB quantization; all other
// CSS colors are parsed with Parse and decoded from sRGB to linear light.
func ParseLinearRGB(s string) ([3]float32, error) {
	trimmed := strings.TrimSpace(s)
	if open := strings.IndexByte(trimmed, '('); open > 0 && strings.HasSuffix(trimmed, ")") &&
		strings.EqualFold(trimmed[:open], "color") {
		return parseColorLinearSRGB(s, trimmed[open+1:len(trimmed)-1])
	}
	c, err := Parse(s)
	if err != nil {
		return [3]float32{}, err
	}
	r, g, b, _ := c.Components()
	return [3]float32{
		srgbToLinearChannel(float32(r)),
		srgbToLinearChannel(float32(g)),
		srgbToLinearChannel(float32(b)),
	}, nil
}

func parseColorLinearSRGB(raw, body string) ([3]float32, error) {
	colorPart, alphaPart, hasAlpha := strings.Cut(body, "/")
	if hasAlpha {
		if strings.Contains(alphaPart, "/") {
			return [3]float32{}, fmt.Errorf("csscolor: %q has multiple alpha separators", raw)
		}
		if !validCSSAlpha(strings.TrimSpace(alphaPart)) {
			return [3]float32{}, fmt.Errorf("csscolor: %q has invalid alpha %q", raw, strings.TrimSpace(alphaPart))
		}
	}
	fields := strings.Fields(colorPart)
	if len(fields) != 4 {
		return [3]float32{}, fmt.Errorf("csscolor: %q must have a color space and three channels", raw)
	}
	if !strings.EqualFold(fields[0], "srgb-linear") {
		return [3]float32{}, fmt.Errorf("csscolor: %q uses unsupported color space %q (want srgb-linear)", raw, fields[0])
	}
	var out [3]float32
	for i := range 3 {
		v, ok := parseLinearChannel(fields[i+1])
		if !ok {
			return [3]float32{}, fmt.Errorf("csscolor: %q has invalid linear channel %q (must be finite and non-negative)", raw, fields[i+1])
		}
		out[i] = v
	}
	return out, nil
}

func parseLinearChannel(tok string) (float32, bool) {
	if strings.EqualFold(tok, "none") {
		return 0, true
	}
	num, pct := strings.CutSuffix(tok, "%")
	if strings.ContainsAny(num, "_xXpP") {
		return 0, false
	}
	n, err := strconv.ParseFloat(num, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
		return 0, false
	}
	if pct {
		n /= 100
	}
	f := float32(n)
	if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) || f < 0 {
		return 0, false
	}
	if f == 0 {
		f = 0
	}
	return f, true
}

func validCSSAlpha(tok string) bool {
	if tok == "" {
		return false
	}
	if strings.EqualFold(tok, "none") {
		return true
	}
	num, _ := strings.CutSuffix(tok, "%")
	if strings.ContainsAny(num, "_xXpP") {
		return false
	}
	n, err := strconv.ParseFloat(num, 64)
	return err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
}

func srgbToLinearChannel(c float32) float32 {
	if c <= 0 || math.IsNaN(float64(c)) {
		return 0
	}
	if c >= 1 {
		return 1
	}
	if c <= 0.04045 {
		return c / 12.92
	}
	return float32(math.Pow(float64((c+0.055)/1.055), 2.4))
}
