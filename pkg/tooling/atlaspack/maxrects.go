package atlaspack

import (
	"image"
	"math"
)

// bin packs non-overlapping rectangles into a fixed width and height using the MaxRects Best Short Side Fit heuristic without rotation.
type bin struct {
	width, height int
	free          []image.Rectangle
	added         []image.Rectangle // reusable scratch buffer for split rectangles
}

func newBin(width, height int) *bin {
	return &bin{
		width:  width,
		height: height,
		free:   []image.Rectangle{image.Rect(0, 0, width, height)},
	}
}

// insert places a w by h rectangle in the bin and returns its top-left corner, or false when no free rectangle fits it.
func (b *bin) insert(w, h int) (image.Point, bool) {
	bestShort := math.MaxInt
	bestLong := math.MaxInt
	bestPos := image.Point{}
	found := false

	for _, r := range b.free {
		dx := r.Max.X - r.Min.X
		dy := r.Max.Y - r.Min.Y
		if dx < w || dy < h {
			continue
		}
		remX := dx - w
		remY := dy - h
		shortFit := min(remX, remY)
		longFit := max(remX, remY)
		if !found ||
			shortFit < bestShort ||
			(shortFit == bestShort && longFit < bestLong) ||
			(shortFit == bestShort && longFit == bestLong && r.Min.Y < bestPos.Y) ||
			(shortFit == bestShort && longFit == bestLong && r.Min.Y == bestPos.Y && r.Min.X < bestPos.X) {
			bestShort = shortFit
			bestLong = longFit
			bestPos = r.Min
			found = true
		}
	}
	if !found {
		return image.Point{}, false
	}

	placed := image.Rectangle{Min: bestPos, Max: image.Point{X: bestPos.X + w, Y: bestPos.Y + h}}
	// Partition b.free in place into kept (non-overlapping) and newly split rectangles.
	// Because b.free is already maximally pruned and every split rect is a strict subset of
	// an existing rect, no kept rect can ever be contained in another kept rect or in any split rect.
	keptLen := 0
	added := b.added[:0]
	for _, f := range b.free {
		if f.Max.X <= placed.Min.X || placed.Max.X <= f.Min.X || f.Max.Y <= placed.Min.Y || placed.Max.Y <= f.Min.Y {
			b.free[keptLen] = f
			keptLen++
			continue
		}
		if placed.Min.X > f.Min.X {
			added = append(added, image.Rectangle{Min: f.Min, Max: image.Point{X: placed.Min.X, Y: f.Max.Y}})
		}
		if placed.Max.X < f.Max.X {
			added = append(added, image.Rectangle{Min: image.Point{X: placed.Max.X, Y: f.Min.Y}, Max: f.Max})
		}
		if placed.Min.Y > f.Min.Y {
			added = append(added, image.Rectangle{Min: f.Min, Max: image.Point{X: f.Max.X, Y: placed.Min.Y}})
		}
		if placed.Max.Y < f.Max.Y {
			added = append(added, image.Rectangle{Min: image.Point{X: f.Min.X, Y: placed.Max.Y}, Max: f.Max})
		}
	}

	// Prune newly split rects against each other first (keeping the first copy of equal pairs).
	prunedAdded := added[:0]
	for i := range len(added) {
		r := added[i]
		contained := false
		for _, o := range prunedAdded {
			if o.Min.X <= r.Min.X && o.Min.Y <= r.Min.Y && r.Max.X <= o.Max.X && r.Max.Y <= o.Max.Y {
				contained = true
				break
			}
		}
		if !contained {
			for j := i + 1; j < len(added); j++ {
				o := added[j]
				if o.Min.X <= r.Min.X && o.Min.Y <= r.Min.Y && r.Max.X <= o.Max.X && r.Max.Y <= o.Max.Y && r != o {
					contained = true
					break
				}
			}
		}
		if !contained {
			prunedAdded = append(prunedAdded, r)
		}
	}

	// Append surviving split rects that are not contained in any kept rect.
	kept := b.free[:keptLen]
	origKept := kept
	for _, r := range prunedAdded {
		contained := false
		for _, o := range origKept {
			if o.Min.X <= r.Min.X && o.Min.Y <= r.Min.Y && r.Max.X <= o.Max.X && r.Max.Y <= o.Max.Y {
				contained = true
				break
			}
		}
		if !contained {
			kept = append(kept, r)
		}
	}
	b.free = kept
	b.added = added[:0]
	return bestPos, true
}
