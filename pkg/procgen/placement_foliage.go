package procgen

import (
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// PlacementFromFoliage converts a validated world3d.FoliageDoc into an equivalent version 1 Placement pipeline whose layers become surface samplers, optional slope/height/densityMap filters, alignToNormal/scale/rotation transforms, and mesh spawns.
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

	p := &Placement{
		Version: PlacementVersion,
		Seed:    doc.Layers[0].Seed,
	}

	for _, l := range doc.Layers {
		hasSlope := l.MinSlopeDeg > 0 || l.MaxSlopeDeg > 0
		hasHeight := l.MinHeight != nil || l.MaxHeight != nil
		hasDensityMap := l.DensityMap != ""

		filterCount := 0
		if hasSlope {
			filterCount++
		}
		if hasHeight {
			filterCount++
		}
		if hasDensityMap {
			filterCount++
		}

		// Surface sampler step.
		surfaceStep := PlacementStep{
			Sampler: SamplerSurface,
		}
		if l.Density > 0 {
			surfaceStep.Density = float64(l.Density)
		} else if l.Spacing > 0 {
			surfaceStep.Spacing = float64(l.Spacing)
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
			if l.MinSlopeDeg > 0 {
				v := float64(l.MinSlopeDeg)
				step.MinSlope = &v
			}
			if l.MaxSlopeDeg > 0 {
				v := float64(l.MaxSlopeDeg)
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
		if hasDensityMap {
			step := PlacementStep{
				Filter:     FilterDensity,
				Density:    1,
				DensityMap: l.Name,
			}
			chain = append(chain, step)
		}

		// Assign intermediate IDs and inputs; the final step carries the layer's Name, transform, and mesh spawn.
		for k := 1; k < len(chain); k++ {
			chain[k].Input = chain[k-1].ID
			if k == len(chain)-1 {
				chain[k].ID = l.Name
			} else {
				chain[k].ID = allocID(l.Name + "-" + chain[k].Filter)
			}
		}

		final := &chain[len(chain)-1]
		final.Rotation = []float64{0, 360}
		minScale, maxScale := float64(l.MinScale), float64(l.MaxScale)
		if minScale > 0 || maxScale > 0 {
			if minScale <= 0 {
				minScale = maxScale
			}
			if maxScale <= 0 {
				maxScale = minScale
			}
			final.Scale = []float64{minScale, maxScale}
		}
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
