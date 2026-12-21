package pathfind3d

import (
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

const maxOffMeshWatchTiles3D int64 = 256

// TiledNavPathLink marks a segment in TiledNavPathResult.Path that traverses an off-mesh link.
// Path[StartIndex] is the link's 3D entry point on the mesh and Path[EndIndex] is its 3D exit point
// (with EndIndex == StartIndex + 1).
type TiledNavPathLink struct {
	// StartIndex is the index in TiledNavPathResult.Path where the off-mesh link begins.
	StartIndex int
	// EndIndex is the index in TiledNavPathResult.Path where the off-mesh link ends (StartIndex + 1).
	EndIndex int
	// FromPoly and ToPoly are the source and destination polygon references connected by the link.
	FromPoly NavPolyRef
	ToPoly   NavPolyRef
	// Start and End are the 3D world-space entry and exit positions of the traversed link direction.
	Start math3d.Vec3
	End   math3d.Vec3
	// Radius is the link's configured connection/entry radius.
	Radius float32
	// Area is the link's navigation area.
	Area NavArea
	// Flags are the link's flags (including NavLinkOffMesh).
	Flags uint32
	// LinkID is the link's configured identifier.
	LinkID int
	// UserData is the link's configured custom metadata.
	UserData any
}

type tiledOffMeshEntry3D struct {
	idx         int32 // unique positive ID into tm.offMeshByID
	rawStart    math3d.Vec3
	rawEnd      math3d.Vec3
	link        NavOffMeshLink
	filterFlags NavFlags
	watchTiles  []world3d.ChunkCoord
	globalWatch bool
	attached    bool
	fromCoord   world3d.ChunkCoord
	fromSlot    int32
	fromPoly    int32
	toCoord     world3d.ChunkCoord
	toSlot      int32
	toPoly      int32
	cost        float64
}

func (s *navTileSlot3D) removeOffMeshLink(offMeshIdx int32) {
	hasAny := false
	for _, l := range s.links {
		if l.offMesh && l.offMeshIdx == offMeshIdx {
			hasAny = true
			break
		}
	}
	if !hasAny {
		return
	}
	for i := range s.polyLinks {
		s.polyLinks[i] = s.polyLinks[i][:0]
	}
	kept := s.links[:0]
	for _, l := range s.links {
		if l.offMesh && l.offMeshIdx == offMeshIdx {
			continue
		}
		lid := len(kept)
		kept = append(kept, l)
		s.polyLinks[l.fromPoly] = append(s.polyLinks[l.fromPoly], lid)
	}
	s.links = kept
}

func (tm *TiledNavMesh) resolveLinkEndpoint(p math3d.Vec3, radius float32) (*navTileSlot3D, int32, math3d.Vec3, bool) {
	if !isFiniteVec3(p) {
		return nil, -1, math3d.Vec3{}, false
	}
	if ref, ok := tm.FindPolygon(p); ok {
		slot, poly := tm.resolveRef(ref)
		if slot != nil && poly != nil {
			snapped := p
			snapped.Y = poly.HeightAt(p.X, p.Z)
			return slot, ref.Poly, snapped, true
		}
	}
	if radius <= 0 {
		return nil, -1, math3d.Vec3{}, false
	}
	tol := tm.verticalTol()
	vExt := max(radius, tol)
	snapped, ref, ok := tm.NearestPointWithFilter(p, math3d.Vec3{X: radius, Y: vExt, Z: radius}, NavFilter{})
	if !ok {
		return nil, -1, math3d.Vec3{}, false
	}
	dx := float64(p.X - snapped.X)
	dz := float64(p.Z - snapped.Z)
	if math.Hypot(dx, dz) > float64(radius)+float64(sharedEdgeEps) {
		return nil, -1, math3d.Vec3{}, false
	}
	if math.Abs(float64(p.Y-snapped.Y)) > float64(vExt)+float64(sharedEdgeEps) {
		return nil, -1, math3d.Vec3{}, false
	}
	slot, poly := tm.resolveRef(ref)
	if slot == nil || poly == nil {
		return nil, -1, math3d.Vec3{}, false
	}
	return slot, ref.Poly, snapped, true
}

func (tm *TiledNavMesh) offMeshWatchCoords(start, end math3d.Vec3, radius float32) ([]world3d.ChunkCoord, bool) {
	r := float64(radius) + float64(sharedEdgeEps)*2
	var coords []world3d.ChunkCoord
	for _, p := range [2]math3d.Vec3{start, end} {
		fMinX := math.Floor((float64(p.X) - r - tm.originX) / tm.tileSize)
		fMaxX := math.Floor((float64(p.X) + r - tm.originX) / tm.tileSize)
		fMinZ := math.Floor((float64(p.Z) - r - tm.originZ) / tm.tileSize)
		fMaxZ := math.Floor((float64(p.Z) + r - tm.originZ) / tm.tileSize)
		if fMinX < float64(minNavTileCoord3D) || fMaxX > float64(maxNavTileCoord3D) ||
			fMinZ < float64(minNavTileCoord3D) || fMaxZ > float64(maxNavTileCoord3D) {
			return nil, true
		}
		spanX := int64(fMaxX) - int64(fMinX) + 1
		spanZ := int64(fMaxZ) - int64(fMinZ) + 1
		if spanX <= 0 || spanZ <= 0 || spanX > maxOffMeshWatchTiles3D || spanZ > maxOffMeshWatchTiles3D || spanX*spanZ > maxOffMeshWatchTiles3D {
			return nil, true
		}
		for tx := int64(fMinX); tx <= int64(fMaxX); tx++ {
			for tz := int64(fMinZ); tz <= int64(fMaxZ); tz++ {
				coords = append(coords, world3d.ChunkCoord{X: int32(tx), Z: int32(tz)})
			}
		}
	}
	slices.SortFunc(coords, compareChunkCoord)
	coords = slices.Compact(coords)
	if int64(len(coords)) > maxOffMeshWatchTiles3D {
		return nil, true
	}
	return coords, false
}

func (tm *TiledNavMesh) addTileOffMeshRef(coord world3d.ChunkCoord, idx int32) {
	ids := tm.tileOffMeshLinks[coord]
	pos, found := slices.BinarySearch(ids, idx)
	if found {
		return
	}
	tm.tileOffMeshLinks[coord] = slices.Insert(ids, pos, idx)
}

func (tm *TiledNavMesh) removeTileOffMeshRef(coord world3d.ChunkCoord, idx int32) {
	ids := tm.tileOffMeshLinks[coord]
	pos, found := slices.BinarySearch(ids, idx)
	if !found {
		return
	}
	ids = slices.Delete(ids, pos, pos+1)
	if len(ids) == 0 {
		delete(tm.tileOffMeshLinks, coord)
	} else {
		tm.tileOffMeshLinks[coord] = ids
	}
}

func (tm *TiledNavMesh) detachOffMeshEntry(e *tiledOffMeshEntry3D) {
	if e == nil || !e.attached {
		return
	}
	if int(e.fromSlot) >= 0 && int(e.fromSlot) < len(tm.slots) {
		if s := tm.slots[e.fromSlot]; s != nil {
			s.removeOffMeshLink(e.idx)
		}
	}
	if e.link.Bidirectional && e.toSlot != e.fromSlot && int(e.toSlot) >= 0 && int(e.toSlot) < len(tm.slots) {
		if s := tm.slots[e.toSlot]; s != nil {
			s.removeOffMeshLink(e.idx)
		}
	}
	e.attached = false
}

func (tm *TiledNavMesh) attachOffMeshEntry(e *tiledOffMeshEntry3D) bool {
	if e == nil || len(tm.tiles) == 0 {
		return false
	}
	if e.attached {
		tm.detachOffMeshEntry(e)
	}
	fromSlot, fromPoly, start, okFrom := tm.resolveLinkEndpoint(e.rawStart, e.link.Radius)
	toSlot, toPoly, end, okTo := tm.resolveLinkEndpoint(e.rawEnd, e.link.Radius)
	if !okFrom || !okTo {
		return false
	}
	if fromSlot.slotID == toSlot.slotID && fromPoly == toPoly && start.ApproxEqual(end, 1e-4) {
		return false
	}
	cost := float64(e.link.Cost)
	if !(cost > 0) || math.IsInf(cost, 0) || math.IsNaN(cost) {
		cost = dist3D(start, end)
	}
	cross := fromSlot.slotID != toSlot.slotID

	lid := len(fromSlot.links)
	fromSlot.links = append(fromSlot.links, tiledLink3D{
		fromPoly:   fromPoly,
		toSlot:     toSlot.slotID,
		toPoly:     toPoly,
		left:       start,
		right:      start,
		endPos:     end,
		cost:       cost,
		flags:      e.link.Flags,
		offMeshIdx: e.idx,
		linkID:     e.link.ID,
		cross:      cross,
		offMesh:    true,
	})
	fromSlot.polyLinks[fromPoly] = append(fromSlot.polyLinks[fromPoly], lid)

	if e.link.Bidirectional {
		rlid := len(toSlot.links)
		toSlot.links = append(toSlot.links, tiledLink3D{
			fromPoly:   toPoly,
			toSlot:     fromSlot.slotID,
			toPoly:     fromPoly,
			left:       end,
			right:      end,
			endPos:     start,
			cost:       cost,
			flags:      e.link.Flags,
			offMeshIdx: e.idx,
			linkID:     e.link.ID,
			cross:      cross,
			offMesh:    true,
		})
		toSlot.polyLinks[toPoly] = append(toSlot.polyLinks[toPoly], rlid)
	}

	e.attached = true
	e.fromCoord = fromSlot.coord
	e.fromSlot = fromSlot.slotID
	e.fromPoly = fromPoly
	e.toCoord = toSlot.coord
	e.toSlot = toSlot.slotID
	e.toPoly = toPoly
	e.cost = cost
	e.link.Start = start
	e.link.End = end
	return true
}

func (tm *TiledNavMesh) detachOffMeshLinksForCoords(coords []world3d.ChunkCoord) []int32 {
	if len(tm.offMeshLinks) == 0 || len(coords) == 0 {
		return nil
	}
	var ids []int32
	for _, c := range coords {
		ids = append(ids, tm.tileOffMeshLinks[c]...)
	}
	if len(tm.globalOffMeshLinks) > 0 {
		ids = append(ids, tm.globalOffMeshLinks...)
	}
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	for _, idx := range ids {
		if e := tm.offMeshByID[idx]; e != nil {
			tm.detachOffMeshEntry(e)
		}
	}
	return ids
}

func (tm *TiledNavMesh) attachOffMeshLinks(ids []int32) {
	for _, idx := range ids {
		if e := tm.offMeshByID[idx]; e != nil {
			tm.attachOffMeshEntry(e)
		}
	}
}

// AddOffMeshLink connects the 3D polygons containing (or within link.Radius of) link.Start and link.End
// with a directed (or bidirectional) off-mesh portal and automatically re-attaches it whenever touched
// tiles are replaced, rebuilt, removed and reloaded, or carved by dynamic obstacles.
// Returns false if tm is nil or empty, link coordinates or Radius are invalid, either endpoint cannot
// attach to the mesh, or both endpoints collapse to the same point on the same polygon.
func (tm *TiledNavMesh) AddOffMeshLink(link NavOffMeshLink) bool {
	if tm == nil || len(tm.tiles) == 0 {
		return false
	}
	if !isFinite32(link.Radius) || link.Radius < 0 {
		return false
	}
	if !isFiniteVec3(link.Start) || !isFiniteVec3(link.End) {
		return false
	}
	filterFlags := offMeshFilterFlags(link.Flags)
	stored := link
	stored.Flags = link.Flags | NavLinkOffMesh
	tm.nextOffMeshID++
	idx := tm.nextOffMeshID
	entry := &tiledOffMeshEntry3D{
		idx:         idx,
		rawStart:    link.Start,
		rawEnd:      link.End,
		link:        stored,
		filterFlags: filterFlags,
	}
	if !tm.attachOffMeshEntry(entry) {
		return false
	}
	watchTiles, globalWatch := tm.offMeshWatchCoords(link.Start, link.End, link.Radius)
	entry.watchTiles = watchTiles
	entry.globalWatch = globalWatch
	tm.offMeshLinks = append(tm.offMeshLinks, entry)
	tm.offMeshByID[idx] = entry
	if globalWatch {
		tm.globalOffMeshLinks = append(tm.globalOffMeshLinks, idx)
	} else {
		for _, c := range watchTiles {
			tm.addTileOffMeshRef(c, idx)
		}
	}

	touched := []world3d.ChunkCoord{entry.fromCoord}
	if entry.toCoord != entry.fromCoord {
		touched = append(touched, entry.toCoord)
		slices.SortFunc(touched, compareChunkCoord)
	}
	if tm.batchDepth > 0 {
		for _, c := range touched {
			tm.markDirtyBatch(c, NavTileUpdated)
		}
		return true
	}
	tm.revision++
	changes := make([]NavTileChange, len(touched))
	for i, c := range touched {
		tm.tileVersions[c]++
		changes[i] = NavTileChange{Coord: c, Kind: NavTileUpdated, Version: tm.tileVersions[c]}
	}
	tm.notifyChanges(changes)
	return true
}

// RemoveOffMeshLink removes all off-mesh links with LinkID == id from tm, bumps the mesh revision
// and affected tile versions, and notifies tile listeners / path watchers.
func (tm *TiledNavMesh) RemoveOffMeshLink(id int) bool {
	if tm == nil || len(tm.offMeshLinks) == 0 {
		return false
	}
	var touched []world3d.ChunkCoord
	kept := tm.offMeshLinks[:0]
	removedAny := false
	for _, e := range tm.offMeshLinks {
		if e.link.ID != id {
			kept = append(kept, e)
			continue
		}
		removedAny = true
		if e.attached {
			touched = append(touched, e.fromCoord)
			if e.toCoord != e.fromCoord {
				touched = append(touched, e.toCoord)
			}
			tm.detachOffMeshEntry(e)
		}
		delete(tm.offMeshByID, e.idx)
		if e.globalWatch {
			if pos, found := slices.BinarySearch(tm.globalOffMeshLinks, e.idx); found {
				tm.globalOffMeshLinks = slices.Delete(tm.globalOffMeshLinks, pos, pos+1)
			}
		} else {
			for _, c := range e.watchTiles {
				tm.removeTileOffMeshRef(c, e.idx)
			}
		}
	}
	if !removedAny {
		return false
	}
	clear(tm.offMeshLinks[len(kept):])
	tm.offMeshLinks = kept

	slices.SortFunc(touched, compareChunkCoord)
	touched = slices.Compact(touched)
	if tm.batchDepth > 0 {
		if len(touched) == 0 {
			tm.revision++
			return true
		}
		for _, c := range touched {
			tm.markDirtyBatch(c, NavTileUpdated)
		}
		return true
	}
	tm.revision++
	if len(touched) == 0 {
		return true
	}
	changes := make([]NavTileChange, len(touched))
	for i, c := range touched {
		tm.tileVersions[c]++
		changes[i] = NavTileChange{Coord: c, Kind: NavTileUpdated, Version: tm.tileVersions[c]}
	}
	tm.notifyChanges(changes)
	return true
}

// OffMeshLinks returns a copy of all off-mesh links registered on tm in insertion order.
func (tm *TiledNavMesh) OffMeshLinks() []NavOffMeshLink {
	if tm == nil || len(tm.offMeshLinks) == 0 {
		return nil
	}
	out := make([]NavOffMeshLink, len(tm.offMeshLinks))
	for i, e := range tm.offMeshLinks {
		out[i] = e.link
	}
	return out
}

// ClearOffMeshLinks removes all off-mesh links from tm and bumps the mesh revision when any were present.
func (tm *TiledNavMesh) ClearOffMeshLinks() {
	if tm == nil || len(tm.offMeshLinks) == 0 {
		return
	}
	var touched []world3d.ChunkCoord
	for _, e := range tm.offMeshLinks {
		if e.attached {
			touched = append(touched, e.fromCoord)
			if e.toCoord != e.fromCoord {
				touched = append(touched, e.toCoord)
			}
			tm.detachOffMeshEntry(e)
		}
	}
	tm.offMeshLinks = nil
	clear(tm.offMeshByID)
	clear(tm.tileOffMeshLinks)
	tm.globalOffMeshLinks = nil

	slices.SortFunc(touched, compareChunkCoord)
	touched = slices.Compact(touched)
	if tm.batchDepth > 0 {
		if len(touched) == 0 {
			tm.revision++
			return
		}
		for _, c := range touched {
			tm.markDirtyBatch(c, NavTileUpdated)
		}
		return
	}
	tm.revision++
	if len(touched) == 0 {
		return
	}
	changes := make([]NavTileChange, len(touched))
	for i, c := range touched {
		tm.tileVersions[c]++
		changes[i] = NavTileChange{Coord: c, Kind: NavTileUpdated, Version: tm.tileVersions[c]}
	}
	tm.notifyChanges(changes)
}

func (tm *TiledNavMesh) offMeshMeta(tl tiledLink3D) (radius float32, area NavArea, filterFlags NavFlags, userData any) {
	if e := tm.offMeshByID[tl.offMeshIdx]; e != nil {
		return e.link.Radius, e.link.Area, e.filterFlags, e.link.UserData
	}
	return 0, NavAreaDefault, offMeshFilterFlags(tl.flags), nil
}

func (tm *TiledNavMesh) offMeshLinkCost3D(tl tiledLink3D, filter NavFilter) (float64, bool) {
	_, area, filterFlags, _ := tm.offMeshMeta(tl)
	if !filter.Allows(area, filterFlags) {
		return 0, false
	}
	mult := filter.AreaCost(area)
	if mult <= 0 || math.IsNaN(mult) || math.IsInf(mult, 0) {
		return 0, false
	}
	base := tl.cost
	if !(base > 0) || math.IsNaN(base) || math.IsInf(base, 0) {
		base = dist3D(tl.left, tl.endPos)
	}
	c := base * mult
	if math.IsNaN(c) || math.IsInf(c, 0) {
		return 0, false
	}
	return c, true
}

func (tm *TiledNavMesh) buildTiledNavShortcuts3D(goal math3d.Vec3, minCost float64, filter NavFilter, dst []navShortcut3D) ([]navShortcut3D, bool) {
	dst = dst[:0]
	if len(tm.offMeshLinks) == 0 {
		return dst, false
	}
	addDir := func(fromSlotID, toSlotID, toPoly int32, start, end math3d.Vec3, e *tiledOffMeshEntry3D) bool {
		if fromSlotID < 0 || int(fromSlotID) >= len(tm.slots) || tm.slots[fromSlotID] == nil {
			return false
		}
		if toSlotID < 0 || int(toSlotID) >= len(tm.slots) {
			return false
		}
		dstSlot := tm.slots[toSlotID]
		if dstSlot == nil || toPoly < 0 || int(toPoly) >= len(dstSlot.polys) {
			return false
		}
		tp := &dstSlot.polys[toPoly]
		if !filter.Allows(tp.Area, tp.Flags) {
			return false
		}
		tc := filter.AreaCost(tp.Area)
		if tc <= 0 || math.IsNaN(tc) || math.IsInf(tc, 0) {
			return false
		}
		if !filter.Allows(e.link.Area, e.filterFlags) {
			return false
		}
		mult := filter.AreaCost(e.link.Area)
		if mult <= 0 || math.IsNaN(mult) || math.IsInf(mult, 0) {
			return false
		}
		effCost := e.cost * mult
		if math.IsNaN(effCost) || math.IsInf(effCost, 0) {
			return false
		}
		if effCost < float64(dist3D(start, end)*minCost)-1e-9 {
			if len(dst) >= 64 {
				return true
			}
			dst = append(dst, navShortcut3D{
				start:  start,
				end:    end,
				cost:   effCost,
				toGoal: float64(dist3D(end, goal) * minCost),
			})
		}
		return false
	}
	for _, e := range tm.offMeshLinks {
		if !e.attached {
			continue
		}
		if addDir(e.fromSlot, e.toSlot, e.toPoly, e.link.Start, e.link.End, e) {
			return dst[:0], true
		}
		if e.link.Bidirectional {
			if addDir(e.toSlot, e.fromSlot, e.fromPoly, e.link.End, e.link.Start, e) {
				return dst[:0], true
			}
		}
	}
	k := len(dst)
	if k <= 1 {
		return dst, false
	}
	for pass := 0; pass < k-1; pass++ {
		changed := false
		for i := range k {
			best := dst[i].toGoal
			endI := dst[i].end
			for j := range k {
				if i == j {
					continue
				}
				cand := float64(dist3D(endI, dst[j].start)*minCost) + dst[j].cost + dst[j].toGoal
				if cand < best-1e-12 {
					best = cand
					changed = true
				}
			}
			dst[i].toGoal = best
		}
		if !changed {
			break
		}
	}
	return dst, false
}

func bestPortalPointAndHeuristic3D(apex, fLeft, fRight, goal, pLeft, pRight math3d.Vec3, useFunnel bool, apexG, baseG, toCost, minCost float64, shortcuts []navShortcut3D, zeroH bool) (exitPt math3d.Vec3, g, h float64) {
	evalTarget := func(target math3d.Vec3) (math3d.Vec3, float64, float64) {
		var pt math3d.Vec3
		var cg float64
		if useFunnel {
			pt = funnelPortalPoint3D(apex, fLeft, fRight, target, pLeft, pRight)
			cg = funnelPointDist3D(apex, fLeft, fRight, pt, apexG, toCost)
		} else {
			pt = bestPortalPoint3D(apex, target, pLeft, pRight)
			cg = baseG + dist3D(apex, pt)*toCost
		}
		ch := heuristic3D(pt, goal, minCost, shortcuts, zeroH)
		return pt, cg, ch
	}
	exitPt, g, h = evalTarget(goal)
	if len(shortcuts) == 0 || zeroH {
		return exitPt, g, h
	}
	bestF := g + h
	for i := range shortcuts {
		pt, cg, ch := evalTarget(shortcuts[i].start)
		if cf := cg + ch; cf < bestF-1e-12 {
			bestF = cf
			exitPt, g, h = pt, cg, ch
		}
	}
	return exitPt, g, h
}

// finalizeTiledCorridor3D smooths and tightens a tiled 3D corridor, splitting cleanly across any
// off-mesh links so collinear link entry/exit vertices are never collapsed and returning the
// explicit path link metadata alongside any extra tiles visited during tightening.
func (tm *TiledNavMesh) finalizeTiledCorridor3D(
	out []math3d.Vec3,
	linksDst []TiledNavPathLink,
	extraTilesDst []world3d.ChunkCoord,
	corridor []NavPolyRef,
	polys []*NavPoly,
	chain []tiledLink3D,
	start, goal math3d.Vec3,
	filter NavFilter,
	q *TiledNavMeshQuery,
) ([]math3d.Vec3, []TiledNavPathLink, []world3d.ChunkCoord) {
	hasOffMesh := false
	for i := range chain {
		if chain[i].offMesh {
			hasOffMesh = true
			break
		}
	}
	if !hasOffMesh {
		segPts, extra := tm.smoothAndTightenSegment3D(out[:0], extraTilesDst[:0], corridor, polys, chain, start, goal, filter, q)
		return segPts, nil, extra
	}

	out = out[:0]
	linksDst = linksDst[:0]
	extraTilesDst = extraTilesDst[:0]

	var segScratch []math3d.Vec3
	if q != nil {
		segScratch = q.segPath[:0]
	}

	segStart := start
	segBegin := 0
	for i, tl := range chain {
		if !tl.offMesh {
			continue
		}
		var segPts []math3d.Vec3
		segPts, extraTilesDst = tm.smoothAndTightenSegment3D(segScratch[:0], extraTilesDst, corridor[segBegin:i+1], polys[segBegin:i+1], chain[segBegin:i], segStart, tl.left, filter, q)
		segScratch = segPts
		for _, pt := range segPts {
			if len(out) == 0 || !out[len(out)-1].ApproxEqual(pt, 1e-4) {
				out = append(out, pt)
			}
		}
		if len(out) == 0 || !out[len(out)-1].ApproxEqual(tl.left, 1e-4) {
			out = append(out, tl.left)
		} else {
			out[len(out)-1] = tl.left
		}
		startIdx := len(out) - 1
		out = append(out, tl.endPos)
		endIdx := len(out) - 1
		radius, area, _, userData := tm.offMeshMeta(tl)
		linksDst = append(linksDst, TiledNavPathLink{
			StartIndex: startIdx,
			EndIndex:   endIdx,
			FromPoly:   corridor[i],
			ToPoly:     corridor[i+1],
			Start:      tl.left,
			End:        tl.endPos,
			Radius:     radius,
			Area:       area,
			Flags:      tl.flags,
			LinkID:     tl.linkID,
			UserData:   userData,
		})
		segStart = tl.endPos
		segBegin = i + 1
	}

	var tailPts []math3d.Vec3
	tailPts, extraTilesDst = tm.smoothAndTightenSegment3D(segScratch[:0], extraTilesDst, corridor[segBegin:], polys[segBegin:], chain[segBegin:], segStart, goal, filter, q)
	if q != nil {
		q.segPath = tailPts[:0]
	}
	for _, pt := range tailPts {
		if len(out) == 0 || !out[len(out)-1].ApproxEqual(pt, 1e-4) {
			out = append(out, pt)
		}
	}
	return out, linksDst, extraTilesDst
}
