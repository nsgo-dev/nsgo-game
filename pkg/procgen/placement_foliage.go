package procgen

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// PlacementFromFoliage converts a validated world3d.FoliageDoc into an equivalent version 1 Placement pipeline whose layers become surface samplers, optional slope and height filters, alignToNormal transforms, and mesh spawns.
//
// Each layer's surface step carries the layer's own seed as foliageSeed, with its density or spacing, scale range and densityMap (named after the layer, so PlacementInput.DensityMaps or Heightmap.FoliageDensity supplies it), so its points are the instances world3d.Scatter places for that layer, with the same rotations and scales. Slope and height limits become filters only for the ends the layer sets: an omitted limit is open and an explicit 0 is a bound, as in world3d.
//
// Existing *.foliage.yaml files keep working through world3d.ParseFoliage and world3d.Scatter; PlacementFromFoliage bridges them into the unified placement pipeline so they can be inspected, composed with exclusion shapes or paths, or run per streamed cell.
func PlacementFromFoliage(doc *world3d.FoliageDoc) (*Placement, error) {
	if doc == nil {
		return nil, fmt.Errorf("procgen: nil foliage document")
	}
	if err := world3d.ValidateFoliage(doc); err != nil {
		return nil, err
	}

	used := make(map[string]bool, len(doc.Layers)*4)
	for _, l := range doc.Layers {
		used[l.Name] = true
	}
	allocID := func(base string) string {
		if !used[base] {
			used[base] = true
			return base
		}
		for n := 2; ; n++ {
			cand := fmt.Sprintf("%s-%d", base, n)
			if !used[cand] {
				used[cand] = true
				return cand
			}
		}
	}

	// Every surface step is seeded by its layer's foliageSeed, so the placement's own seed only reaches steps added to the converted placement later.
	p := &Placement{Version: PlacementVersion}

	for _, l := range doc.Layers {
		hasSlope := l.MinSlopeDeg != nil || l.MaxSlopeDeg != nil
		hasHeight := l.MinHeight != nil || l.MaxHeight != nil

		filterCount := 0
		if hasSlope {
			filterCount++
		}
		if hasHeight {
			filterCount++
		}

		// Surface sampler step: the layer's candidates, thinned by its density map, with their rotations and scales.
		seed := l.Seed
		surfaceStep := PlacementStep{
			Sampler:     SamplerSurface,
			FoliageSeed: &seed,
		}
		if l.Density > 0 {
			surfaceStep.Density = float64(l.Density)
		} else if l.Spacing > 0 {
			surfaceStep.Spacing = float64(l.Spacing)
		}
		minScale, maxScale := float64(l.MinScale), float64(l.MaxScale)
		if minScale > 0 || maxScale > 0 {
			if minScale <= 0 {
				minScale = maxScale
			}
			if maxScale <= 0 {
				maxScale = minScale
			}
			surfaceStep.Scale = []float64{minScale, maxScale}
		}
		if l.DensityMap != "" {
			surfaceStep.DensityMap = l.Name
		}
		if filterCount == 0 {
			surfaceStep.ID = l.Name
		} else {
			surfaceStep.ID = allocID(l.Name + "-surface")
		}

		var chain []PlacementStep
		chain = append(chain, surfaceStep)
		prevID := surfaceStep.ID

		if hasSlope {
			step := PlacementStep{
				Filter: FilterSlope,
				Input:  prevID,
			}
			if l.MinSlopeDeg != nil {
				v := float64(*l.MinSlopeDeg)
				step.MinSlope = &v
			}
			if l.MaxSlopeDeg != nil {
				v := float64(*l.MaxSlopeDeg)
				step.MaxSlope = &v
			}
			chain = append(chain, step)
		}
		if hasHeight {
			step := PlacementStep{
				Filter: FilterHeight,
			}
			if l.MinHeight != nil {
				v := float64(*l.MinHeight)
				step.MinHeight = &v
			}
			if l.MaxHeight != nil {
				v := float64(*l.MaxHeight)
				step.MaxHeight = &v
			}
			chain = append(chain, step)
		}

		// Assign intermediate IDs and inputs; the final step carries the layer's Name, alignment, and mesh spawn.
		for k := 1; k < len(chain); k++ {
			chain[k].Input = chain[k-1].ID
			if k == len(chain)-1 {
				chain[k].ID = l.Name
			} else {
				chain[k].ID = allocID(l.Name + "-" + chain[k].Filter)
			}
		}

		final := &chain[len(chain)-1]
		if l.AlignToNormal > 0 {
			final.AlignToNormal = float64(l.AlignToNormal)
		}
		final.Mesh = l.Mesh

		p.Steps = append(p.Steps, chain...)
	}

	if err := p.Validate(); err != nil {
		return nil, err
	}
	return p, nil
}
