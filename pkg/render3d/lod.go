package render3d

import "github.com/nsgo-dev/nsgo-game/pkg/math3d"

// LODLevel describes one mesh detail level for a [DrawItem], ordered from
// finest (index 0) to coarsest (last index).
//
// A level is eligible when its active thresholds are satisfied:
//   - If MaxDistance > 0, camera distance must be <= MaxDistance.
//   - If MinScreenRatio > 0, projected screen-height ratio must be >= MinScreenRatio.
//   - Leaving both zero marks an unbounded coarsest fallback level.
//
// Optional CrossFade sets a per-level relative transition band width in [0, 0.5]
// for smooth Bayer-dithered cross-fading to the next coarser level (#4290);
// zero falls back to the caller's or [Queue.LODCrossFade] width.
type LODLevel struct {
	MeshID         uint32
	MaxDistance    float32
	MinScreenRatio float32
	CrossFade      float32
	Triangles      uint32
	Vertices       uint32
	// Hidden marks a level at which the item draws nothing: [Queue.Build] culls the item while it selects the level, and draws only the other level's share while it cross-fades the level with one that is not hidden, as for a part a coarser level of its object drops or draws with another item. Shadow passes draw an item's finest level, so an item whose level 0 is hidden casts no shadow ([ShouldCastShadow]).
	Hidden bool
}

// LODCrossFadeSelection describes one or two adjacent [LODLevel] indices and
// their complementary 4x4 Bayer-dither fade weights returned by
// [SelectLODCrossFade] (#4290).
//
// Outside a transition band, SecondaryIndex is -1, PrimaryFade is 1, and
// SecondaryFade is 0. Inside a transition band between levels[PrimaryIndex]
// and levels[SecondaryIndex], PrimaryFade is in (0, 1), SecondaryFade equals
// 1 - PrimaryFade, and callers draw PrimaryIndex with InvertDither=false and
// SecondaryIndex with InvertDither=true so every 4x4 Bayer cell partitions
// cleanly with zero background holes and zero overlap.
type LODCrossFadeSelection struct {
	PrimaryIndex   int
	PrimaryFade    float32
	SecondaryIndex int
	SecondaryFade  float32
}

// CrossFading reports whether s selects two overlapping LOD levels.
func (s LODCrossFadeSelection) CrossFading() bool {
	return s.SecondaryIndex >= 0 && s.SecondaryFade > 0
}

// SelectLOD chooses the index of the appropriate [LODLevel] from levels
// (ordered finest to coarsest) given camera distance dist and projected
// screen-height ratio screenRatio.
//
// Threshold checks are skipped for any negative metric (dist < 0 disables
// MaxDistance checks; screenRatio < 0 disables MinScreenRatio checks) or when
// a level leaves that threshold <= 0.
//
// When 0 <= prevIndex < len(levels) and hysteresis > 0 (clamped to [0, 0.5]),
// transitions away from prevIndex require crossing the boundary by a relative
// deadband of hysteresis:
//   - Degrading to a coarser LOD requires exceeding MaxDistance*(1+h) or
//     falling below MinScreenRatio*(1-h).
//   - Upgrading to a finer LOD requires entering MaxDistance*(1-h) and
//     MinScreenRatio*(1+h).
//
// SelectLOD returns -1 when levels is empty.
func SelectLOD(levels []LODLevel, dist float32, screenRatio float32, hysteresis float32, prevIndex int) int {
	n := len(levels)
	if n == 0 {
		return -1
	}
	if n == 1 {
		return 0
	}

	raw := selectLODRaw(levels, dist, screenRatio)
	h := math3d.Clamp(hysteresis, 0, 0.5)
	if h == 0 || prevIndex < 0 || prevIndex >= n || raw == prevIndex {
		return raw
	}

	if raw > prevIndex {
		// Moving toward a coarser LOD: keep prevIndex while it still passes
		// with the relaxed outward deadband.
		if lodMatches(levels[prevIndex], dist, screenRatio, 1+h, 1-h) {
			return prevIndex
		}
		// Otherwise select the finest level in (prevIndex, raw] that satisfies
		// the relaxed threshold (falling back to raw).
		for i := prevIndex + 1; i < raw; i++ {
			if lodMatches(levels[i], dist, screenRatio, 1+h, 1-h) {
				return i
			}
		}
		return raw
	}

	// Moving toward a finer LOD (raw < prevIndex): only upgrade to a finer
	// level i if we have clearly crossed inside its tightened inward deadband.
	for i := raw; i < prevIndex; i++ {
		if lodMatches(levels[i], dist, screenRatio, 1-h, 1+h) {
			return i
		}
	}
	return prevIndex
}

// SelectLODCrossFade selects one or two adjacent [LODLevel]s from levels
// (ordered finest to coarsest) with optional smooth Bayer-dithered cross-fading
// across transition bands (#4290).
//
// crossFade specifies the default relative transition band width clamped to
// [0, 0.5] (non-finite or <= 0 disables queue-wide cross-fading). Any level
// with [LODLevel.CrossFade] > 0 overrides crossFade for its transition to the
// next coarser level.
//
// When no effective cross-fade width is active, SelectLODCrossFade matches
// [SelectLOD] identically (returning SecondaryIndex = -1, PrimaryFade = 1).
// When a level i < len(levels)-1 has effective width w > 0, it cross-fades
// smoothly into level i+1 across:
//   - Distance band [max(MaxDistance*(1-w), prevMaxDistance), MaxDistance],
//   - Screen-ratio band [MinScreenRatio, min(MinScreenRatio*(1+w), prevMinScreenRatio, 1)].
//
// Clamping against preceding thresholds prevents overlapping 3-way bands when
// adjacent thresholds are closely spaced. When both distance and screen-ratio
// thresholds are active on level i, the tighter (larger) progress t in (0, 1)
// drives the blend (PrimaryFade = 1 - t, SecondaryFade = t).
//
// SelectLODCrossFade returns PrimaryIndex = -1, SecondaryIndex = -1 when
// levels is empty.
func SelectLODCrossFade(levels []LODLevel, dist float32, screenRatio float32, hysteresis float32, crossFade float32, prevIndex int) LODCrossFadeSelection {
	n := len(levels)
	if n == 0 {
		return LODCrossFadeSelection{PrimaryIndex: -1, SecondaryIndex: -1}
	}
	if n == 1 {
		return LODCrossFadeSelection{PrimaryIndex: 0, PrimaryFade: 1, SecondaryIndex: -1}
	}

	defaultW := clampCrossFade(crossFade)
	anyCrossFade := defaultW > 0
	if !anyCrossFade {
		for i := 0; i < n-1; i++ {
			if clampCrossFade(levels[i].CrossFade) > 0 {
				anyCrossFade = true
				break
			}
		}
	}
	if !anyCrossFade {
		return LODCrossFadeSelection{
			PrimaryIndex:   SelectLOD(levels, dist, screenRatio, hysteresis, prevIndex),
			PrimaryFade:    1,
			SecondaryIndex: -1,
		}
	}

	raw := selectLODRaw(levels, dist, screenRatio)
	idx := raw

	// Preserve discrete hysteresis across boundaries whose exiting level has
	// cross-fade disabled, including multi-level jumps matching [SelectLOD].
	h := clampCrossFade(hysteresis)
	if h > 0 && prevIndex >= 0 && prevIndex < n && prevIndex != raw {
		if raw > prevIndex {
			if effectiveLevelCrossFade(levels[prevIndex], defaultW) == 0 && lodMatches(levels[prevIndex], dist, screenRatio, 1+h, 1-h) {
				idx = prevIndex
			} else {
				for i := prevIndex + 1; i < raw; i++ {
					if effectiveLevelCrossFade(levels[i], defaultW) == 0 && lodMatches(levels[i], dist, screenRatio, 1+h, 1-h) {
						idx = i
						break
					}
				}
			}
		} else {
			idx = prevIndex
			for i := raw; i < prevIndex; i++ {
				if effectiveLevelCrossFade(levels[i], defaultW) > 0 || lodMatches(levels[i], dist, screenRatio, 1-h, 1+h) {
					idx = i
					break
				}
			}
		}
	}

	if idx >= n-1 {
		return LODCrossFadeSelection{PrimaryIndex: idx, PrimaryFade: 1, SecondaryIndex: -1}
	}

	w := effectiveLevelCrossFade(levels[idx], defaultW)
	if w <= 0 {
		return LODCrossFadeSelection{PrimaryIndex: idx, PrimaryFade: 1, SecondaryIndex: -1}
	}

	lv := levels[idx]
	var tDist, tRatio float32

	if lv.MaxDistance > 0 && finite(lv.MaxDistance) && finite(dist) && dist >= 0 {
		dMax := lv.MaxDistance
		dStart := dMax * (1 - w)
		var prevMaxDist float32
		for j := idx - 1; j >= 0; j-- {
			if levels[j].MaxDistance > 0 && finite(levels[j].MaxDistance) && levels[j].MaxDistance < dMax {
				prevMaxDist = levels[j].MaxDistance
				break
			}
		}
		if dStart < prevMaxDist {
			dStart = prevMaxDist
		}
		if dMax > dStart && dist > dStart {
			tDist = math3d.Clamp((dist-dStart)/(dMax-dStart), 0, 1)
		}
	}

	if lv.MinScreenRatio > 0 && finite(lv.MinScreenRatio) && finite(screenRatio) && screenRatio >= 0 {
		rMin := lv.MinScreenRatio
		rTop := rMin * (1 + w)
		var prevMinRatio float32
		for j := idx - 1; j >= 0; j-- {
			if levels[j].MinScreenRatio > rMin && finite(levels[j].MinScreenRatio) {
				prevMinRatio = levels[j].MinScreenRatio
				break
			}
		}
		if prevMinRatio > 0 && rTop > prevMinRatio {
			rTop = prevMinRatio
		}
		if rMin < 1 && rTop > 1 {
			rTop = 1
		}
		if rTop > rMin && screenRatio < rTop {
			tRatio = math3d.Clamp((rTop-screenRatio)/(rTop-rMin), 0, 1)
		}
	}

	t := max(tDist, tRatio)
	if t <= 0 {
		return LODCrossFadeSelection{PrimaryIndex: idx, PrimaryFade: 1, SecondaryIndex: -1}
	}
	nextIdx := idx + 1
	for nextIdx < n-1 && !lodMatches(levels[nextIdx], dist, screenRatio, 1, 1) {
		nextIdx++
	}
	if t >= 1 || encodeDissolveU16(1-t) >= 65535 {
		return LODCrossFadeSelection{PrimaryIndex: nextIdx, PrimaryFade: 1, SecondaryIndex: -1}
	}
	if encodeDissolveU16Inverted(t) >= 65535 {
		return LODCrossFadeSelection{PrimaryIndex: idx, PrimaryFade: 1, SecondaryIndex: -1}
	}
	return LODCrossFadeSelection{
		PrimaryIndex:   idx,
		PrimaryFade:    1 - t,
		SecondaryIndex: nextIdx,
		SecondaryFade:  t,
	}
}

func clampCrossFade(w float32) float32 {
	if !finite(w) || w <= 0 {
		return 0
	}
	if w > 0.5 {
		return 0.5
	}
	return w
}

func effectiveLevelCrossFade(lv LODLevel, defaultW float32) float32 {
	if w := clampCrossFade(lv.CrossFade); w > 0 {
		return w
	}
	return defaultW
}

func selectLODRaw(levels []LODLevel, dist, screenRatio float32) int {
	for i, lv := range levels {
		if lodMatches(lv, dist, screenRatio, 1, 1) {
			return i
		}
	}
	return len(levels) - 1
}

func lodMatches(lv LODLevel, dist, screenRatio, distScale, ratioScale float32) bool {
	if lv.MaxDistance > 0 && dist >= 0 {
		if dist > lv.MaxDistance*distScale {
			return false
		}
	}
	if lv.MinScreenRatio > 0 && screenRatio >= 0 {
		if screenRatio < lv.MinScreenRatio*ratioScale {
			return false
		}
	}
	return true
}

// ProjectScreenRatio estimates the fraction of viewport height [0, 1] covered
// by the bounding sphere of bounds under viewProj. It returns 0 if bounds is
// empty or lies behind the camera.
func ProjectScreenRatio(bounds math3d.AABB, viewProj math3d.Mat4) float32 {
	if bounds.Empty() {
		return 0
	}
	return projectScreenRatioWithScaleY(bounds, viewProj, viewProj.Row(1).XYZ().Len())
}

func projectScreenRatioWithScaleY(bounds math3d.AABB, viewProj math3d.Mat4, scaleY float32) float32 {
	radius := bounds.HalfExtents().Len()
	if radius <= 0 {
		return 0
	}
	center := bounds.Center()
	clipW := viewProj[3]*center.X + viewProj[7]*center.Y + viewProj[11]*center.Z + viewProj[15]
	if clipW <= 1e-6 {
		// The center is at or behind the camera while the bounds still reach
		// the view (a floor or a giant body). Take the finest LOD rather than
		// the coarsest; the frustum culls what is wholly behind (#546).
		return 1
	}
	// Row 1 of P*V has XYZ length equal to the vertical projection scale
	// (f = cot(fovY/2) for perspective, 2/(top-bottom) for orthographic).
	// A sphere of radius r projects to NDC height 2*(scaleY*r)/w, which is
	// (scaleY*r)/w of the [-1, 1] viewport height.
	ratio := (scaleY * radius) / clipW
	return math3d.Clamp(ratio, 0, 1)
}

// ImpostorLODTier configures an optional octahedral impostor tier beyond a [LODGroup]'s
// 3D mesh [LODLevel]s.
type ImpostorLODTier struct {
	// Enabled activates the impostor tier; set false to disable impostor selection without clearing Atlas or distances.
	Enabled bool
	// Atlas optionally references the baked octahedral impostor atlas for this group.
	Atlas *ImpostorAtlas
	// StartDistance is the camera distance at which the impostor begins replacing the coarsest 3D mesh.
	// When <= 0 and the last mesh [LODLevel] sets MaxDistance > 0, that distance is used.
	StartDistance float32
	// MaxDistance is the maximum distance at which the impostor remains visible (0 = unbounded).
	MaxDistance float32
	// CrossFadeWidth is the optional transition band width in world units over [StartDistance, StartDistance+CrossFadeWidth]
	// for hole-free complementary Bayer-dithered cross-fading (#4290).
	CrossFadeWidth float32
	// FadeOutWidth is the optional fade-out band width in world units ending at MaxDistance.
	FadeOutWidth float32
	// MaxScreenRatio optionally switches to the impostor when projected screen-height ratio falls below this threshold in (0, 1].
	MaxScreenRatio float32
}

// LODSelection describes the resolved 3D mesh LOD index and/or octahedral impostor tier weights
// returned by [LODGroup.Select].
type LODSelection struct {
	// MeshIndex is the selected index into [LODGroup.Levels], or -1 when no 3D mesh should be drawn.
	MeshIndex int
	// MeshFade is the visibility/Bayer-dither fade factor in [0, 1] for MeshIndex (0 when MeshIndex < 0).
	MeshFade float32
	// UseImpostor reports whether the octahedral impostor tier should be drawn.
	UseImpostor bool
	// ImpostorFade is the visibility/Bayer-dither fade factor in [0, 1] for the impostor tier (0 when !UseImpostor).
	ImpostorFade float32
	// ImpostorCrossFadeIn is true while the impostor is cross-fading in against MeshIndex,
	// indicating callers should set [ImpostorInstance.DitherInvert] for complementary Bayer dithering (#4290).
	ImpostorCrossFadeIn bool
}

// LODGroup pairs ordered 3D mesh detail levels (finest to coarsest) with optional
// transition hysteresis and an optional distant octahedral [ImpostorLODTier].
type LODGroup struct {
	// Levels lists 3D mesh detail levels from finest (index 0) to coarsest.
	Levels []LODLevel
	// Hysteresis is the relative deadband in [0, 0.5] forwarded to [SelectLOD] for mesh transitions.
	Hysteresis float32
	// Impostor configures the optional distant octahedral impostor tier.
	Impostor ImpostorLODTier
}

// HasImpostor reports whether g has an active octahedral impostor tier.
func (g LODGroup) HasImpostor() bool {
	return g.Impostor.Enabled
}

// Select resolves the active 3D mesh [LODLevel] and/or octahedral impostor tier at camera
// distance dist and projected screen-height ratio screenRatio (pass negative metrics to disable
// that metric check, matching [SelectLOD]).
func (g LODGroup) Select(dist, screenRatio float32, prevMeshIndex int) LODSelection {
	meshIdx := SelectLOD(g.Levels, dist, screenRatio, g.Hysteresis, prevMeshIndex)
	if !g.HasImpostor() {
		if meshIdx < 0 {
			return LODSelection{MeshIndex: -1}
		}
		return LODSelection{MeshIndex: meshIdx, MeshFade: 1}
	}

	imp := g.Impostor
	if imp.MaxDistance > 0 && dist >= 0 && dist >= imp.MaxDistance {
		return LODSelection{MeshIndex: -1}
	}

	farFade := float32(1)
	if imp.MaxDistance > 0 && imp.FadeOutWidth > 0 && dist >= 0 {
		fadeStart := imp.MaxDistance - imp.FadeOutWidth
		if dist > fadeStart {
			t := math3d.Clamp((imp.MaxDistance-dist)/imp.FadeOutWidth, 0, 1)
			farFade = t * t * (3 - 2*t)
			if farFade <= 0 {
				return LODSelection{MeshIndex: -1}
			}
		}
	}

	// If there are no 3D mesh levels at all, always render the impostor within MaxDistance.
	if len(g.Levels) == 0 {
		return LODSelection{
			MeshIndex:    -1,
			UseImpostor:  true,
			ImpostorFade: farFade,
		}
	}

	// Screen-ratio trigger switches directly to the impostor tier.
	if imp.MaxScreenRatio > 0 && screenRatio >= 0 && screenRatio < imp.MaxScreenRatio {
		return LODSelection{
			MeshIndex:    -1,
			UseImpostor:  true,
			ImpostorFade: farFade,
		}
	}

	startDist := imp.StartDistance
	if startDist <= 0 {
		startDist = g.Levels[len(g.Levels)-1].MaxDistance
	}

	if startDist > 0 && dist >= 0 {
		crossFade := imp.CrossFadeWidth
		if crossFade < 0 {
			crossFade = 0
		}
		if dist <= startDist {
			return LODSelection{MeshIndex: meshIdx, MeshFade: 1}
		}
		if crossFade > 0 && dist < startDist+crossFade {
			t := math3d.Clamp((dist-startDist)/crossFade, 0, 1)
			s := t * t * (3 - 2*t)
			impFade := s * farFade
			meshFade := 1 - s
			if meshFade <= 0 {
				return LODSelection{
					MeshIndex:    -1,
					UseImpostor:  impFade > 0,
					ImpostorFade: impFade,
				}
			}
			activeMesh := meshIdx
			if activeMesh < 0 {
				activeMesh = len(g.Levels) - 1
			}
			return LODSelection{
				MeshIndex:           activeMesh,
				MeshFade:            meshFade,
				UseImpostor:         impFade > 0,
				ImpostorFade:        impFade,
				ImpostorCrossFadeIn: true,
			}
		}
		return LODSelection{
			MeshIndex:    -1,
			UseImpostor:  true,
			ImpostorFade: farFade,
		}
	}

	return LODSelection{MeshIndex: meshIdx, MeshFade: 1}
}
