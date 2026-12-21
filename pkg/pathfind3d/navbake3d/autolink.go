package navbake3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
)

// generateAutoLinks detects ledge drop-down and gap jump off-mesh links from simplified contour
// borders using the solid heightfield hf for obstruction and headroom clearance checks and the
// eroded compact heightfield chf for walkable landing surfaces.
func generateAutoLinks(hf *heightfield, chf *compactHeightfield, contours []contour, a AgentType, cfg AutoLinkConfig, startID int) []OffMeshLink {
	if !cfg.enabled() || len(contours) == 0 || hf == nil || chf == nil {
		return nil
	}
	cs, ch := chf.cs, chf.ch
	walkHeight := int32(math.Ceil(float64(a.Height / ch)))
	if walkHeight < 1 {
		walkHeight = 1
	}

	spacing := cfg.SampleSpacing
	if spacing <= 0 {
		spacing = max(a.Radius*2, cs*2)
	}
	if spacing < cs {
		spacing = cs
	}
	dedupDist := max(spacing*0.75, cs*2)
	dedupDistSq := float64(dedupDist) * float64(dedupDist)
	linkRadius := noNegZero(max(a.Radius, cs))

	// Horizontal reach for ledge drops: enough to cross both eroded margins across a cliff edge.
	dropReach := max(a.Radius*2+cs*4, a.Radius*3, 1.5)
	probeStep := cs * 0.5
	if probeStep <= 0 {
		probeStep = 0.1
	}

	gridCol := func(wx, wz float32) (int, int, bool) {
		ix := int(math.Floor(float64((wx - chf.bmin[0]) / cs)))
		iz := int(math.Floor(float64((wz - chf.bmin[2]) / cs)))
		if ix < 0 || iz < 0 || ix >= chf.width || iz >= chf.depth {
			return 0, 0, false
		}
		return ix, iz, true
	}

	spanWorldY := func(cellY int32) float32 {
		return chf.bmin[1] + float32(float32(cellY)*ch)
	}

	worldToCellY := func(wy float32) int32 {
		return int32(math.Round(float64((wy - hf.bmin.Y) / ch)))
	}

	// columnObstructed reports whether any solid span in hf column (ix, iz) overlaps (botCell, topCell).
	columnObstructed := func(ix, iz int, botCell, topCell int32) bool {
		if ix < 0 || iz < 0 || ix >= hf.width || iz >= hf.depth {
			return true
		}
		for si := hf.heads[ix+iz*hf.width]; si >= 0; si = hf.pool[si].next {
			s := hf.pool[si]
			if s.smax > botCell && s.smin < topCell {
				return true
			}
		}
		return false
	}

	// findWalkableSpanAt returns the walkable span in column (ix, iz) whose height is closest to
	// refY within maxDY (preferring region prefReg when > 0).
	findWalkableSpanAt := func(ix, iz int, refY, maxDY float32, prefReg int32) (float32, int32, bool) {
		col := ix + iz*chf.width
		start := chf.cellIndex[col]
		end := start + chf.cellCount[col]
		bestY := float32(0)
		bestReg := int32(0)
		bestDY := maxDY + 1
		found := false
		for i := start; i < end; i++ {
			reg := chf.spans[i].reg
			if reg == 0 {
				continue
			}
			y := spanWorldY(chf.spans[i].y)
			dy := float32(math.Abs(float64(y - refY)))
			if dy > maxDY {
				continue
			}
			if !found || dy < bestDY || (dy == bestDY && prefReg > 0 && reg == prefReg && bestReg != prefReg) {
				found = true
				bestDY = dy
				bestY = y
				bestReg = reg
			}
		}
		return bestY, bestReg, found
	}

	// hasWalkableNear reports whether column (ix, iz) holds any walkable span within maxDY of refY.
	hasWalkableNear := func(ix, iz int, refY, maxDY float32) bool {
		_, _, ok := findWalkableSpanAt(ix, iz, refY, maxDY, 0)
		return ok
	}

	// dropClearanceOK checks solid-heightfield clearance along a drop from startPt to endPt and
	// along the vertical drop shaft above endPt.
	dropClearanceOK := func(startPt, endPt math3d.Vec3) bool {
		startCellY := worldToCellY(startPt.Y)
		endCellY := worldToCellY(endPt.Y)
		dx := float64(endPt.X - startPt.X)
		dz := float64(endPt.Z - startPt.Z)
		distXZ := math.Hypot(dx, dz)
		steps := max(int(math.Ceil(distXZ/float64(probeStep))), 2)
		for k := 0; k <= steps; k++ {
			t := float64(k) / float64(steps)
			wx := startPt.X + float32(dx*t)
			wz := startPt.Z + float32(dz*t)
			ix, iz, ok := gridCol(wx, wz)
			if !ok {
				return false
			}
			// Parabolic trajectory stays near startPt.Y while stepping off the ledge, then drops to endPt.Y.
			y := startPt.Y - float32(float64(startPt.Y-endPt.Y)*t*t)
			botCell := worldToCellY(y)
			if t <= 0.5 && botCell < startCellY {
				botCell = startCellY
			}
			if columnObstructed(ix, iz, botCell+1, botCell+walkHeight) {
				return false
			}
		}
		// Check vertical shaft directly above landing point up to start height + agent height.
		eix, eiz, ok := gridCol(endPt.X, endPt.Z)
		if !ok {
			return false
		}
		if columnObstructed(eix, eiz, endCellY+1, startCellY+walkHeight) {
			return false
		}
		return true
	}

	// jumpClearanceAndGapOK verifies that a jump from startPt to endPt crosses a genuine non-walkable
	// gap and maintains full agent headroom along its trajectory without hitting solid obstacles.
	jumpClearanceAndGapOK := func(startPt, endPt math3d.Vec3) bool {
		dx := float64(endPt.X - startPt.X)
		dz := float64(endPt.Z - startPt.Z)
		distXZ := math.Hypot(dx, dz)
		if distXZ <= float64(cs)*0.5 {
			return false
		}
		steps := max(int(math.Ceil(distXZ/float64(probeStep))), 4)
		arc := float32(0)
		if cfg.MaxJumpHeight > 0 {
			arc = min(cfg.MaxJumpHeight*0.5, 0.5)
		}
		gapTol := max(a.MaxClimb, ch*2)
		hasGap := false
		for k := 0; k <= steps; k++ {
			t := float64(k) / float64(steps)
			wx := startPt.X + float32(dx*t)
			wz := startPt.Z + float32(dz*t)
			ix, iz, ok := gridCol(wx, wz)
			if !ok {
				return false
			}
			linY := startPt.Y + float32(float64(endPt.Y-startPt.Y)*t)
			if k > 0 && k < steps && !hasWalkableNear(ix, iz, linY, gapTol) {
				hasGap = true
			}
			y := linY + float32(4.0*t*(1.0-t)*float64(arc))
			botCell := worldToCellY(y)
			if columnObstructed(ix, iz, botCell+1, botCell+walkHeight) {
				return false
			}
		}
		return hasGap
	}

	dist3DSq := func(p, q math3d.Vec3) float64 {
		dx := float64(p.X - q.X)
		dy := float64(p.Y - q.Y)
		dz := float64(p.Z - q.Z)
		return float64(dx*dx) + float64(dy*dy) + float64(dz*dz)
	}

	var links []OffMeshLink
	nextID := startID

	isDuplicate := func(s, e math3d.Vec3, bidir bool) bool {
		for i := range links {
			es := links[i].Start.Vec3()
			ee := links[i].End.Vec3()
			if dist3DSq(s, es) < dedupDistSq && dist3DSq(e, ee) < dedupDistSq {
				if bidir && !links[i].Bidirectional {
					links[i].Bidirectional = true
				}
				return true
			}
			if (links[i].Bidirectional || bidir) && dist3DSq(s, ee) < dedupDistSq && dist3DSq(e, es) < dedupDistSq {
				if bidir && !links[i].Bidirectional {
					links[i].Bidirectional = true
				}
				return true
			}
		}
		return false
	}

	addLink := func(s, e math3d.Vec3, bidir bool, kind string) {
		if isDuplicate(s, e, bidir) {
			return
		}
		links = append(links, OffMeshLink{
			ID:            nextID,
			Start:         point(s),
			End:           point(e),
			Radius:        linkRadius,
			Bidirectional: bidir,
			Area:          pathfind3d.NavAreaJump,
			Flags:         uint32(pathfind3d.NavFlagJump),
			UserData:      kind,
		})
		nextID++
	}

	maxJumpUp := cfg.MaxJumpHeight + ch*0.5
	maxJumpDown := cfg.MaxDropHeight + ch*0.5
	if cfg.MaxDropHeight <= 0 {
		maxJumpDown = max(cfg.MaxJumpHeight, a.MaxClimb) + ch*0.5
	}

	for ci := range contours {
		c := &contours[ci]
		nv := len(c.verts)
		if nv < 3 {
			continue
		}
		for ei := range nv {
			v0 := c.verts[ei]
			// Only probe region border edges (reg == 0); internal edges between regions are already connected.
			if v0.reg != 0 {
				continue
			}
			v1 := c.verts[(ei+1)%nv]
			p0 := chf.world([3]int32{v0.x, v0.y, v0.z})
			p1 := chf.world([3]int32{v1.x, v1.y, v1.z})
			edx := float64(p1.X - p0.X)
			edz := float64(p1.Z - p0.Z)
			edgeLen := math.Hypot(edx, edz)
			if edgeLen < float64(cs)*0.5 {
				continue
			}
			// Outer contour winds with positive contourArea2, so outward normal pointing off the ledge is (-edz, +edx) / edgeLen.
			nx := float32(-edz / edgeLen)
			nz := float32(edx / edgeLen)

			nSamples := max(int(math.Floor(edgeLen/float64(spacing))), 1)
			for si := range nSamples {
				t := (float64(si) + 0.5) / float64(nSamples)
				bx := p0.X + float32(edx*t)
				by := p0.Y + float32(float64(p1.Y-p0.Y)*t)
				bz := p0.Z + float32(edz*t)

				// Inset slightly inward along -outNormal so the start point sits squarely on a walkable span.
				var startPt math3d.Vec3
				foundStart := false
				for _, inset := range [3]float32{cs * 0.5, cs * 0.25, cs} {
					sx := bx - float32(nx*inset)
					sz := bz - float32(nz*inset)
					ix, iz, ok := gridCol(sx, sz)
					if !ok {
						continue
					}
					if sy, _, wok := findWalkableSpanAt(ix, iz, by, max(a.MaxClimb, ch*2), c.reg); wok {
						startPt = math3d.Vec3{X: sx, Y: sy, Z: sz}
						foundStart = true
						break
					}
				}
				if !foundStart {
					continue
				}

				// 1. Ledge drop-down probe (one-way, lower floor below startPt).
				if cfg.MaxDropHeight > 0 {
					startDist := max(a.Radius*0.5, cs)
					for d := startDist; d <= dropReach+1e-4; d += probeStep {
						px := startPt.X + float32(nx*d)
						pz := startPt.Z + float32(nz*d)
						ix, iz, ok := gridCol(px, pz)
						if !ok {
							break
						}
						col := ix + iz*chf.width
						bestY := float32(0)
						bestFound := false
						for i := chf.cellIndex[col]; i < chf.cellIndex[col]+chf.cellCount[col]; i++ {
							if chf.spans[i].reg == 0 {
								continue
							}
							sy := spanWorldY(chf.spans[i].y)
							drop := startPt.Y - sy
							if drop > a.MaxClimb && drop <= cfg.MaxDropHeight+ch*0.5 {
								// Prefer the highest valid floor below the ledge so multi-story drops land on the next floor down.
								if !bestFound || sy > bestY {
									bestFound = true
									bestY = sy
								}
							}
						}
						if !bestFound {
							continue
						}
						endPt := math3d.Vec3{X: px, Y: bestY, Z: pz}
						// Nudge landing point slightly further onto the landing surface if still on the same surface height.
						if nx2, nz2 := px+float32(nx*cs*0.5), pz+float32(nz*cs*0.5); true {
							if ix2, iz2, ok2 := gridCol(nx2, nz2); ok2 {
								if sy2, _, wok2 := findWalkableSpanAt(ix2, iz2, bestY, ch*1.5, 0); wok2 {
									endPt = math3d.Vec3{X: nx2, Y: sy2, Z: nz2}
								}
							}
						}
						if dropClearanceOK(startPt, endPt) {
							addLink(startPt, endPt, false, "drop")
							break
						}
					}
				}

				// 2. Gap jump probe (across a non-walkable gap up to MaxJumpDistance).
				if cfg.MaxJumpDistance > 0 {
					seenGap := false
					gapTol := max(a.MaxClimb, ch*2)
					for d := probeStep; d <= cfg.MaxJumpDistance+1e-4; d += probeStep {
						px := startPt.X + float32(nx*d)
						pz := startPt.Z + float32(nz*d)
						ix, iz, ok := gridCol(px, pz)
						if !ok {
							break
						}
						if !seenGap {
							if !hasWalkableNear(ix, iz, startPt.Y, gapTol) {
								seenGap = true
							}
							continue
						}
						col := ix + iz*chf.width
						bestY := float32(0)
						bestAbsDY := float32(math.Inf(1))
						bestFound := false
						for i := chf.cellIndex[col]; i < chf.cellIndex[col]+chf.cellCount[col]; i++ {
							if chf.spans[i].reg == 0 {
								continue
							}
							sy := spanWorldY(chf.spans[i].y)
							dy := sy - startPt.Y
							if dy > maxJumpUp || -dy > maxJumpDown {
								continue
							}
							absDY := float32(math.Abs(float64(dy)))
							if !bestFound || absDY < bestAbsDY {
								bestFound = true
								bestAbsDY = absDY
								bestY = sy
							}
						}
						if !bestFound {
							continue
						}
						endPt := math3d.Vec3{X: px, Y: bestY, Z: pz}
						// Nudge landing point slightly further onto the target surface while staying within MaxJumpDistance.
						if d+cs*0.5 <= cfg.MaxJumpDistance {
							nx2, nz2 := px+float32(nx*cs*0.5), pz+float32(nz*cs*0.5)
							if ix2, iz2, ok2 := gridCol(nx2, nz2); ok2 {
								if sy2, _, wok2 := findWalkableSpanAt(ix2, iz2, bestY, ch*1.5, 0); wok2 {
									dy2 := sy2 - startPt.Y
									if dy2 <= maxJumpUp && -dy2 <= maxJumpDown {
										endPt = math3d.Vec3{X: nx2, Y: sy2, Z: nz2}
									}
								}
							}
						}
						if math.Hypot(float64(endPt.X-startPt.X), float64(endPt.Z-startPt.Z)) > float64(cfg.MaxJumpDistance)+1e-4 {
							continue
						}
						if !jumpClearanceAndGapOK(startPt, endPt) {
							continue
						}
						bidir := false
						if cfg.BidirectionalJumps {
							revDY := startPt.Y - endPt.Y
							if revDY <= maxJumpUp && -revDY <= maxJumpDown && jumpClearanceAndGapOK(endPt, startPt) {
								bidir = true
							}
						}
						addLink(startPt, endPt, bidir, "jump")
						break
					}
				}
			}
		}
	}

	return links
}
