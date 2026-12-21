package text

import (
	"math"
	"unicode"
)

const (
	defaultFitMinScaleRatio = float32(0.1)
	fitBoxSearchIterations  = 20
	tabStopEpsilon          = float32(1e-4)
)

// tabConfig holds resolved tab stop settings in layout points.
type tabConfig struct {
	tabWidth float32
	tabStops []float32
}

func (tc tabConfig) scaled(ratio float32) tabConfig {
	if ratio == 1 || !finite32(ratio) || ratio <= 0 {
		return tc
	}
	out := tabConfig{tabWidth: tc.tabWidth * ratio}
	if len(tc.tabStops) > 0 {
		out.tabStops = make([]float32, len(tc.tabStops))
		for i, s := range tc.tabStops {
			if finite32(s) && s > 0 {
				out.tabStops[i] = s * ratio
			}
		}
	}
	return out
}

// nextTabStop returns the horizontal (or vertical, in vertical writing mode)
// coordinate after a '\t' character starting at pen.
//
// Explicit positive TabStops strictly greater than pen take precedence; when
// pen is past the last explicit stop (or none are set), pen advances to the
// next multiple of TabWidth when > 0, or otherwise to the next multiple of
// 4 * spaceAdv (falling back to 16 points if spaceAdv <= 0).
func nextTabStop(pen float32, tc tabConfig, spaceAdv float32) float32 {
	if !finite32(pen) || pen < 0 {
		pen = 0
	}
	threshold := pen + tabStopEpsilon

	bestStop := float32(math.Inf(1))
	foundStop := false
	for _, stop := range tc.tabStops {
		if finite32(stop) && stop > threshold && stop < bestStop {
			bestStop = stop
			foundStop = true
		}
	}
	if foundStop {
		return bestStop
	}

	interval := tc.tabWidth
	if !finite32(interval) || interval <= 0 {
		if finite32(spaceAdv) && spaceAdv > 0 {
			interval = spaceAdv * 4
		} else {
			interval = 16
		}
	}
	step := math.Floor(float64(threshold)/float64(interval)) + 1
	next := step * float64(interval)
	if math.IsNaN(next) || math.IsInf(next, 0) || next > math.MaxFloat32 {
		return pen
	}
	return float32(next)
}

// sanitizeNonNegFinite32 returns v when finite and > 0, otherwise 0.
func sanitizeNonNegFinite32(v float32) float32 {
	if !finite32(v) || v <= 0 {
		return 0
	}
	return v
}

// resolveFitMinScale returns the validated lower scale bound in (0, baseScale].
func resolveFitMinScale(baseScale, minScale float32) float32 {
	if !finite32(baseScale) || baseScale <= 0 {
		return 0
	}
	if !finite32(minScale) || minScale <= 0 {
		return baseScale * defaultFitMinScaleRatio
	}
	if minScale > baseScale {
		return baseScale
	}
	return minScale
}

// fitBoxScale deterministically binary-searches the largest scale in
// [resolveFitMinScale(baseScale, minScale), baseScale] for which fits returns
// true. If even the minimum scale fails fits, it returns that minimum scale so
// callers can fall back to Overrun truncation.
func fitBoxScale(baseScale, minScale float32, fits func(scale float32) bool) float32 {
	if !finite32(baseScale) || baseScale <= 0 {
		return baseScale
	}
	lo := resolveFitMinScale(baseScale, minScale)
	hi := baseScale
	if fits(hi) {
		return hi
	}
	if lo >= hi || !fits(lo) {
		return lo
	}
	for range fitBoxSearchIterations {
		mid := lo + (hi-lo)*0.5
		if fits(mid) {
			lo = mid
		} else {
			hi = mid
		}
	}
	return lo
}

// maxLinesForHeight returns how many lines of height lineH separated by
// lineSpacing fit within maxH, always at least 1 when maxH > 0 and lineH > 0.
func maxLinesForHeight(maxH, lineH, lineSpacing float32) int {
	if !finite32(maxH) || maxH <= 0 || !finite32(lineH) || lineH <= 0 {
		return 0
	}
	if !finite32(lineSpacing) {
		lineSpacing = 0
	}
	step := lineH + lineSpacing
	if step <= 0 {
		return 1
	}
	n := int(math.Floor(float64((maxH + lineSpacing + 1e-4) / step)))
	if n < 1 {
		return 1
	}
	return n
}

// effectiveCapLines merges explicit maxLines with an optional height-derived
// line cap when overrun truncation is active.
func effectiveCapLines(maxLines int, maxHeight, lineH, lineSpacing float32, overrun Overrun) int {
	capLines := maxLines
	if maxHeight > 0 && overrun != OverrunNone {
		hCap := maxLinesForHeight(maxHeight, lineH, lineSpacing)
		if hCap > 0 && (capLines <= 0 || hCap < capLines) {
			capLines = hCap
		}
	}
	return capLines
}

// isCJKJustifyRune reports whether r participates in inter-character
// justification when a wrapped line contains no spaces.
func isCJKJustifyRune(r rune) bool {
	if unicode.Is(unicode.Han, r) ||
		unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Hangul, r) {
		return true
	}
	return (r >= 0x3000 && r <= 0x303F) ||
		(r >= 0x31F0 && r <= 0x31FF) ||
		(r >= 0xFF00 && r <= 0xFFEF)
}

// justifyPlan describes extra horizontal (or vertical) spacing distributed
// across a soft-wrapped line for AlignJustify.
type justifyPlan struct {
	active   bool
	perGap   float32
	useSpace bool
	// gapAfter marks each rune/cluster index i after which perGap is added
	// when useSpace is false (inter-character CJK justification), or marks
	// interior space indices when useSpace is true.
	gapMask []bool
}

// buildRuneJustifyPlan computes extra spacing gaps for a visual rune sequence
// to flush it to targetWidth. Spaces before the last '\t' are never stretched
// so explicit tab stops remain aligned.
func buildRuneJustifyPlan(runes []rune, lineW, targetWidth float32) justifyPlan {
	extra := targetWidth - lineW
	if !finite32(extra) || extra <= 1e-4 || len(runes) < 2 {
		return justifyPlan{}
	}

	// Find the index after the last tab, if any.
	startIdx := 0
	for i, r := range runes {
		if r == '\t' {
			startIdx = i + 1
		}
	}
	if startIdx >= len(runes)-1 {
		return justifyPlan{}
	}

	// Trim leading/trailing spaces within the justifiable tail so margins stay flush.
	firstNonSpace := -1
	lastNonSpace := -1
	for i := startIdx; i < len(runes); i++ {
		if runes[i] != ' ' && runes[i] != '\t' {
			if firstNonSpace < 0 {
				firstNonSpace = i
			}
			lastNonSpace = i
		}
	}
	if firstNonSpace < 0 || lastNonSpace <= firstNonSpace {
		return justifyPlan{}
	}

	// Primary strategy: distribute leftover width across interior ASCII spaces.
	spaceCount := 0
	for i := firstNonSpace + 1; i < lastNonSpace; i++ {
		if runes[i] == ' ' {
			spaceCount++
		}
	}
	if spaceCount > 0 {
		mask := make([]bool, len(runes))
		for i := firstNonSpace + 1; i < lastNonSpace; i++ {
			if runes[i] == ' ' {
				mask[i] = true
			}
		}
		return justifyPlan{
			active:   true,
			perGap:   extra / float32(spaceCount),
			useSpace: true,
			gapMask:  mask,
		}
	}

	// Fallback for spaceless lines: distribute across inter-character CJK gaps.
	cjkGaps := 0
	for i := firstNonSpace; i < lastNonSpace; i++ {
		if isCJKJustifyRune(runes[i]) || isCJKJustifyRune(runes[i+1]) {
			cjkGaps++
		}
	}
	if cjkGaps == 0 {
		return justifyPlan{}
	}
	mask := make([]bool, len(runes))
	for i := firstNonSpace; i < lastNonSpace; i++ {
		if isCJKJustifyRune(runes[i]) || isCJKJustifyRune(runes[i+1]) {
			mask[i] = true
		}
	}
	return justifyPlan{
		active:   true,
		perGap:   extra / float32(cjkGaps),
		useSpace: false,
		gapMask:  mask,
	}
}

// buildClusterJustifyPlan computes extra spacing gaps for a grapheme-cluster
// sequence (used by vertical platform layout where each cluster may span
// multiple runes, such as combining marks or emoji sequences).
func buildClusterJustifyPlan(clusters []string, lineW, targetWidth float32) justifyPlan {
	extra := targetWidth - lineW
	if !finite32(extra) || extra <= 1e-4 || len(clusters) < 2 {
		return justifyPlan{}
	}
	startIdx := 0
	for i, cl := range clusters {
		if cl == "\t" {
			startIdx = i + 1
		}
	}
	if startIdx >= len(clusters)-1 {
		return justifyPlan{}
	}
	firstNonSpace, lastNonSpace := -1, -1
	for i := startIdx; i < len(clusters); i++ {
		if clusters[i] != " " && clusters[i] != "\t" {
			if firstNonSpace < 0 {
				firstNonSpace = i
			}
			lastNonSpace = i
		}
	}
	if firstNonSpace < 0 || lastNonSpace <= firstNonSpace {
		return justifyPlan{}
	}
	spaceCount := 0
	for i := firstNonSpace + 1; i < lastNonSpace; i++ {
		if clusters[i] == " " {
			spaceCount++
		}
	}
	if spaceCount > 0 {
		mask := make([]bool, len(clusters))
		for i := firstNonSpace + 1; i < lastNonSpace; i++ {
			if clusters[i] == " " {
				mask[i] = true
			}
		}
		return justifyPlan{
			active:   true,
			perGap:   extra / float32(spaceCount),
			useSpace: true,
			gapMask:  mask,
		}
	}
	clusterCJK := func(cl string) bool {
		for _, r := range cl {
			if isCJKJustifyRune(r) {
				return true
			}
		}
		return false
	}
	cjkGaps := 0
	for i := firstNonSpace; i < lastNonSpace; i++ {
		if clusterCJK(clusters[i]) || clusterCJK(clusters[i+1]) {
			cjkGaps++
		}
	}
	if cjkGaps == 0 {
		return justifyPlan{}
	}
	mask := make([]bool, len(clusters))
	for i := firstNonSpace; i < lastNonSpace; i++ {
		if clusterCJK(clusters[i]) || clusterCJK(clusters[i+1]) {
			mask[i] = true
		}
	}
	return justifyPlan{
		active:   true,
		perGap:   extra / float32(cjkGaps),
		useSpace: false,
		gapMask:  mask,
	}
}
