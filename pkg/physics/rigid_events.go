package physics

import "github.com/nsgo-dev/nsgo/core"

// ContactEventKind says whether a ContactEvent or SensorEvent reports a touch that began or one that ended.
type ContactEventKind uint8

const (
	// ContactBegin reports two bodies, or a body and Tiles, that touch after a Step and did not before it.
	ContactBegin ContactEventKind = iota
	// ContactEnd reports two bodies, or a body and Tiles, that touched before a Step and are now more than 0.25 px apart, or one of which left RigidWorld.Bodies, became a sensor or can no longer collide with the other.
	ContactEnd
)

// String returns "begin" or "end".
func (k ContactEventKind) String() string {
	switch k {
	case ContactBegin:
		return "begin"
	case ContactEnd:
		return "end"
	}
	return "unknown"
}

// ContactEvent reports a contact between two bodies of a RigidWorld, or between a body and its Tiles, that began or ended in the last Step. It is the 2D counterpart of physics3d.ContactEvent, which also reports contacts that stay and whose normal points the other way, from BodyB toward BodyA.
//
// BodyA and BodyB are in RigidWorld.Bodies order. A contact with Tiles has Tile set, BodyB nil and the body in BodyA, and the bodies touching any number of tiles count as one contact, so a crate sliding across a tiled floor begins touching it once. Col, Row and TileFlags name the tile the event's point is on.
//
// A ContactBegin event carries the point of the contact that was approaching fastest, the unit normal there pointing from BodyA toward BodyB (or the tile), and ApproachSpeed, how fast in pixels per second the two closed along the normal before the step resolved the contact, which is the impact speed for playing a sound or dealing damage. A ContactEnd event carries the bodies and, for Tiles, the last tile touched, with no point, normal or speed.
type ContactEvent struct {
	Kind         ContactEventKind
	BodyA, BodyB *RigidBody
	Tile         bool
	Col, Row     int
	TileFlags    TileFlags
	Point        core.Point
	// NormalX and NormalY form the unit contact normal from BodyA toward BodyB, or toward the tile.
	NormalX, NormalY float32
	ApproachSpeed    float32
}

// SensorEvent reports that a visitor body began or ended overlapping a sensor in the last Step, or left RigidWorld.Bodies while overlapping it. Visitors are non-sensor bodies by default, and also other sensors when Sensor.DetectSensors is true.
type SensorEvent struct {
	Kind    ContactEventKind
	Sensor  *RigidBody
	Visitor *RigidBody
}

// ContactEvents returns the contacts that began or ended in the most recent Step, in deterministic order: the ContactBegin events in the order the step found the contacts (pairs of bodies in RigidWorld.Bodies order, then each body with Tiles), then the ContactEnd events in the order the previous Step listed those contacts, then, in RigidWorld.Bodies order, a ContactBegin for each fast body continuous collision stopped at a surface it was not touching, which carries the speed it struck at. A contact the step did not find carries over while its bodies may still collide and are both asleep or not dynamic, or are still within 0.25 px of each other; it ends once they are farther apart, a body leaves RigidWorld.Bodies or becomes a sensor, or both become static or kinematic. The slice is reused by the next Step.
func (w *RigidWorld) ContactEvents() []ContactEvent {
	if w == nil {
		return nil
	}
	return w.contactEvents
}

// SensorEvents returns the sensor overlaps that began or ended in the most recent Step, tested at the bodies' poses at the end of the step: the ContactBegin events in pair order (by RigidWorld.Bodies index), then the ContactEnd events in the order the previous Step listed those overlaps. The slice is reused by the next Step.
func (w *RigidWorld) SensorEvents() []SensorEvent {
	if w == nil {
		return nil
	}
	return w.sensorEvents
}

// rigidTouch is a pair of bodies, or a body and the body that stands for Tiles in b, in contact, with the last tile touched.
type rigidTouch struct {
	a, b     *RigidBody
	col, row int
	flags    TileFlags
}

// rigidTouchKey names a contact between two bodies, or a body and Tiles, across steps.
type rigidTouchKey struct {
	a, b *RigidBody
}

// rigidSense is a sensor and a body overlapping it.
type rigidSense struct {
	sensor, visitor *RigidBody
}

// updateContactEvents compares this step's manifolds, before solving, with the contacts of the last step and records the contacts that began and ended. A contact this step's manifolds do not name lasts while touchLasts says it does. ignoredPairs are the pairs joints keep from colliding.
func (w *RigidWorld) updateContactEvents(manifolds []rigidManifold, ignoredPairs map[[2]*RigidBody]struct{}) {
	events := w.contactEvents[:0]
	index := w.scratch.touchIndex
	if index == nil {
		index = make(map[rigidTouchKey]int, len(w.touching))
		w.scratch.touchIndex = index
	}
	clear(index)
	for i, t := range w.touching {
		index[rigidTouchKey{a: t.a, b: t.b}] = i
	}
	matched := w.scratch.touchMatched[:0]
	for range w.touching {
		matched = append(matched, false)
	}
	next := w.scratch.touching[:0]
	for i := 0; i < len(manifolds); {
		a, b := manifolds[i].a, manifolds[i].b
		j := i + 1
		for j < len(manifolds) && manifolds[j].a == a && manifolds[j].b == b {
			j++
		}
		// The manifold approaching fastest, and its deepest point, name the contact; ties keep the first.
		best := i
		for k := i + 1; k < j; k++ {
			if manifolds[k].count > 0 && (manifolds[best].count == 0 || manifolds[k].approach > manifolds[best].approach) {
				best = k
			}
		}
		m := &manifolds[best]
		t := rigidTouch{a: a, b: b}
		isTile := w.isTileBody(b)
		if grid, g, ok := w.tileSlotFor(b); ok {
			t.col, t.row = g.cellAt(m.sub)
			t.flags = tileFlagsOn(grid, g, t.col, t.row)
		}
		if pi, ok := index[rigidTouchKey{a: a, b: b}]; ok {
			matched[pi] = true
		} else {
			p := 0
			for k := 1; k < m.count; k++ {
				if m.points[k].depth > m.points[p].depth {
					p = k
				}
			}
			events = append(events, ContactEvent{
				Kind:          ContactBegin,
				BodyA:         a,
				BodyB:         t.bodyB(w),
				Tile:          isTile,
				Col:           t.col,
				Row:           t.row,
				TileFlags:     t.flags,
				Point:         core.Point{X: core.Points(m.points[p].px), Y: core.Points(m.points[p].py)},
				NormalX:       float32(m.nx),
				NormalY:       float32(m.ny),
				ApproachSpeed: float32(max(0, m.approach)),
			})
		}
		next = append(next, t)
		i = j
	}
	for pi, t := range w.touching {
		if matched[pi] {
			continue
		}
		if w.touchLasts(&t, ignoredPairs) {
			next = append(next, t)
			continue
		}
		events = append(events, ContactEvent{
			Kind:      ContactEnd,
			BodyA:     t.a,
			BodyB:     t.bodyB(w),
			Tile:      w.isTileBody(t.b),
			Col:       t.col,
			Row:       t.row,
			TileFlags: t.flags,
		})
	}
	w.scratch.touchMatched = matched
	w.scratch.touching = w.touching
	w.touching = next
	w.contactEvents = events
}

// touchLasts reports whether contact t, which this step's manifolds do not name, still holds: both bodies are in the world and may still collide (neither is a sensor, they are not both static or kinematic, their layers interact, no joint keeps them apart, and a body touching Tiles is dynamic), and either neither is awake and dynamic, so the step did not test them and a sleeping contact carries over, or they are still within contactEndGap of each other, so a contact the solver lets drift a hair apart, or one continuous collision began at a gap, does not end and begin again.
func (w *RigidWorld) touchLasts(t *rigidTouch, ignoredPairs map[[2]*RigidBody]struct{}) bool {
	a, b := t.a, t.b
	if !w.inWorld(a) || !w.inWorld(b) || a.Sensor || b.Sensor || !rigidPairCandidate(a, b) || !bodiesMayCollide(a, b) {
		return false
	}
	if w.isTileBody(b) {
		if _, _, ok := w.tileSlotFor(b); a.fixed() || !ok {
			return false
		}
	}
	if w.isPairIgnored(a, b, ignoredPairs) || w.isOneWayPassThrough(a, b) {
		return false
	}
	if !w.isTileBody(b) && !w.shouldCollidePair(a, b) {
		return false
	}
	if len(w.scratch.preSolveDisabled) > 0 {
		if _, dis := w.scratch.preSolveDisabled[rigidTouchKey{a: a, b: b}]; dis {
			return false
		}
	}
	if !a.awakeDynamic() && !b.awakeDynamic() {
		return true
	}
	return w.touchNear(a, b)
}

// contactEndGap is how far apart two bodies, or a body and Tiles, may drift without a manifold before their contact ends: a little more than the gap continuous collision leaves (ccdImpactGap), so a contact it began at that gap lasts until the regular contacts name it.
const contactEndGap = 0.25

// touchNear reports whether body a is within contactEndGap of body b, or of a solid tile or the top of a one-way tile when b stands for Tiles, without their cores overlapping.
func (w *RigidWorld) touchNear(a, b *RigidBody) bool {
	if a.Shape.Kind == ShapeCompound || b.Shape.Kind == ShapeCompound {
		return w.touchNearCompound(a, b)
	}
	if a.Shape.Kind == ShapeChain {
		a, b = b, a
	}
	ha, ok := a.rigidHull()
	if !ok || !ha.finite() {
		return false
	}
	near := func(h *hull) bool {
		sep, _, _, _, ok := hullSeparation(&ha, h)
		return ok && sep <= contactEndGap
	}
	switch {
	case w.isTileBody(b):
		grid, g, ok := w.tileSlotFor(b)
		if !ok {
			return false
		}
		minX, minY, maxX, maxY := ha.bounds()
		minCol, minRow, maxCol, maxRow, ok := g.cellRange(minX-contactEndGap, minY-contactEndGap, maxX+contactEndGap, maxY+contactEndGap)
		if !ok {
			return false
		}
		cellLayers, hasCellLayers := grid.(TileGridCellLayers)
		for row := minRow; row <= maxRow; row++ {
			for col := minCol; col <= maxCol; col++ {
				if hasCellLayers {
					cl, cm := cellLayers.TileLayersAt(col, row)
					if !layersInteract(a.Layer, a.Mask, cl, cm) {
						continue
					}
				}
				flags := grid.TileFlagsAt(col, row)
				if flags&TileSolid == 0 && flags&TileOneWay == 0 {
					continue
				}
				th := g.cellHull(col, row)
				sep, n, _, _, ok := hullSeparation(&ha, &th)
				if !ok || sep > contactEndGap {
					continue
				}
				// A one-way tile holds only a body above it, whose normal toward the tile points down.
				if flags&TileSolid != 0 || n.y > 1-tileNormalTolerance {
					return true
				}
			}
		}
		return false
	case b.Shape.Kind == ShapeChain:
		if !b.hasLocal {
			return false
		}
		s, _ := b.poseShape()
		c := s.Chain
		if c.Empty() {
			return false
		}
		for i := range c.SegmentCount() {
			p0, p1 := c.Points[i], c.Points[(i+1)%len(c.Points)]
			if seg := segmentHull(vec2{float64(p0.X), float64(p0.Y)}, vec2{float64(p1.X), float64(p1.Y)}, 0); seg.finite() && near(&seg) {
				return true
			}
		}
		return false
	}
	hb, ok := b.rigidHull()
	return ok && hb.finite() && near(&hb)
}

func (w *RigidWorld) touchNearCompound(a, b *RigidBody) bool {
	if w.isTileBody(b) {
		grid, g, ok := w.tileSlotFor(b)
		if !ok {
			return false
		}
		children, px, py, ang, ok := a.rigidCompoundChildren()
		if !ok {
			return false
		}
		cellLayers, hasCellLayers := grid.(TileGridCellLayers)
		for i := range children {
			c := children[i]
			if c.Sensor || c.Shape.Empty() {
				continue
			}
			la := childEffectiveLayer(c.Layer, a.Layer)
			ma := childEffectiveMask(c.Mask, a.Mask)
			if !layersInteract(la, ma, b.Layer, b.Mask) {
				continue
			}
			ha, valid := childHullAt(c, px, py, ang)
			if !valid || !ha.hasArea() {
				continue
			}
			minX, minY, maxX, maxY := ha.bounds()
			minCol, minRow, maxCol, maxRow, ok := g.cellRange(minX-contactEndGap, minY-contactEndGap, maxX+contactEndGap, maxY+contactEndGap)
			if !ok {
				continue
			}
			for row := minRow; row <= maxRow; row++ {
				for col := minCol; col <= maxCol; col++ {
					if hasCellLayers {
						cl, cm := cellLayers.TileLayersAt(col, row)
						if !layersInteract(la, ma, cl, cm) {
							continue
						}
					}
					flags := grid.TileFlagsAt(col, row)
					if flags&TileSolid == 0 && flags&TileOneWay == 0 {
						continue
					}
					th := g.cellHull(col, row)
					sep, n, _, _, ok := hullSeparation(&ha, &th)
					if !ok || sep > contactEndGap {
						continue
					}
					if flags&TileSolid != 0 || n.y > 1-tileNormalTolerance {
						return true
					}
				}
			}
		}
		return false
	}

	var singleA, singleB [1]CompoundChild
	var childrenA, childrenB []CompoundChild
	var pxA, pyA, angA, pxB, pyB, angB float64
	isCompA := a.Shape.Kind == ShapeCompound
	isCompB := b.Shape.Kind == ShapeCompound
	if isCompA {
		var ok bool
		childrenA, pxA, pyA, angA, ok = a.rigidCompoundChildren()
		if !ok {
			return false
		}
	} else {
		childrenA = singleA[:]
	}
	if isCompB {
		var ok bool
		childrenB, pxB, pyB, angB, ok = b.rigidCompoundChildren()
		if !ok {
			return false
		}
	} else {
		childrenB = singleB[:]
	}
	nearHullChain := func(h *hull, ch *Chain) bool {
		if ch.Empty() {
			return false
		}
		for i := range ch.SegmentCount() {
			p0, p1 := ch.Points[i], ch.Points[(i+1)%len(ch.Points)]
			if seg := segmentHull(vec2{float64(p0.X), float64(p0.Y)}, vec2{float64(p1.X), float64(p1.Y)}, 0); seg.finite() {
				if sep, _, _, _, ok := hullSeparation(h, &seg); ok && sep <= contactEndGap {
					return true
				}
			}
		}
		return false
	}
	for ia := range childrenA {
		var la, ma LayerMask
		var ha hull
		var chainA *Chain
		if isCompA {
			ca := childrenA[ia]
			if ca.Sensor || ca.Shape.Empty() {
				continue
			}
			la, ma = childEffectiveLayer(ca.Layer, a.Layer), childEffectiveMask(ca.Mask, a.Mask)
			if ca.Shape.Kind == ShapeChain {
				wx, wy, wa := composeChildPose(pxA, pyA, angA, float64(ca.OffsetX), float64(ca.OffsetY), float64(ca.Angle))
				chainA = ca.Shape.transformed(wx, wy, wa).Chain
			} else {
				var ok bool
				if ha, ok = childHullAt(ca, pxA, pyA, angA); !ok {
					continue
				}
			}
		} else {
			la, ma = effectiveLayer(a.Layer), effectiveLayer(a.Mask)
			if a.Shape.Kind == ShapeChain {
				if a.hasLocal {
					s, _ := a.poseShape()
					chainA = s.Chain
				}
			} else {
				var ok bool
				if ha, ok = a.rigidHull(); !ok || !ha.finite() {
					continue
				}
			}
		}
		for ib := range childrenB {
			var lb, mb LayerMask
			var hb hull
			var chainB *Chain
			if isCompB {
				cb := childrenB[ib]
				if cb.Sensor || cb.Shape.Empty() {
					continue
				}
				lb, mb = childEffectiveLayer(cb.Layer, b.Layer), childEffectiveMask(cb.Mask, b.Mask)
				if (la&mb) == 0 || (lb&ma) == 0 {
					continue
				}
				if cb.Shape.Kind == ShapeChain {
					wx, wy, wa := composeChildPose(pxB, pyB, angB, float64(cb.OffsetX), float64(cb.OffsetY), float64(cb.Angle))
					chainB = cb.Shape.transformed(wx, wy, wa).Chain
				} else {
					var ok bool
					if hb, ok = childHullAt(cb, pxB, pyB, angB); !ok {
						continue
					}
				}
			} else {
				lb, mb = effectiveLayer(b.Layer), effectiveLayer(b.Mask)
				if (la&mb) == 0 || (lb&ma) == 0 {
					continue
				}
				if b.Shape.Kind == ShapeChain {
					if b.hasLocal {
						s, _ := b.poseShape()
						chainB = s.Chain
					}
				} else {
					var ok bool
					if hb, ok = b.rigidHull(); !ok || !hb.finite() {
						continue
					}
				}
			}
			switch {
			case chainA != nil && chainB != nil:
				continue
			case chainA != nil:
				if nearHullChain(&hb, chainA) {
					return true
				}
			case chainB != nil:
				if nearHullChain(&ha, chainB) {
					return true
				}
			default:
				if sep, _, _, _, ok := hullSeparation(&ha, &hb); ok && sep <= contactEndGap {
					return true
				}
			}
		}
	}
	return false
}

// bodyB returns t's second body, or nil when it is a sentinel body that stands for Tiles or TileLayers.
func (t *rigidTouch) bodyB(w *RigidWorld) *RigidBody {
	if w.isTileBody(t.b) {
		return nil
	}
	return t.b
}

// updateSensorEvents finds every sensor and qualifying overlapping body (non-sensor bodies, plus other sensors when DetectSensors is set) at the bodies' current poses and records the overlaps that began and ended since the last Step.
func (w *RigidWorld) updateSensorEvents() {
	events := w.sensorEvents[:0]
	anySensor := len(w.bp.sensorList) > 0
	if !anySensor {
		for _, b := range w.Bodies {
			if b != nil && b.hasAnySensor() {
				anySensor = true
				break
			}
		}
	}
	if !anySensor && len(w.sensing) == 0 {
		w.sensorEvents = events
		return
	}
	index := w.scratch.senseIndex
	if index == nil {
		index = make(map[rigidSense]int, len(w.sensing))
		w.scratch.senseIndex = index
	}
	clear(index)
	for i, s := range w.sensing {
		index[s] = i
	}
	matched := w.scratch.senseMatched[:0]
	for range w.sensing {
		matched = append(matched, false)
	}
	next := w.scratch.sensing[:0]
	if anySensor {
		buf := w.scratch.pairManifolds[:0]
		recordSense := func(s rigidSense) {
			if pi, ok := index[s]; ok {
				matched[pi] = true
			} else {
				events = append(events, SensorEvent{Kind: ContactBegin, Sensor: s.sensor, Visitor: s.visitor})
			}
			next = append(next, s)
		}
		for _, key := range w.bp.collectSensorPairs(w) {
			a, b := w.Bodies[int(key>>32)], w.Bodies[int(uint32(key))]
			if w.isPairIgnored(a, b, nil) || !w.shouldCollidePair(a, b) {
				continue
			}
			if a.Shape.Kind != ShapeCompound && b.Shape.Kind != ShapeCompound {
				if a.Sensor && b.Sensor {
					if !a.DetectSensors && !b.DetectSensors {
						continue
					}
					if buf = collideRigidPair(a, b, buf[:0]); len(buf) == 0 {
						continue
					}
					if a.DetectSensors {
						recordSense(rigidSense{sensor: a, visitor: b})
					}
					if b.DetectSensors {
						recordSense(rigidSense{sensor: b, visitor: a})
					}
					continue
				}
				if a.Sensor == b.Sensor {
					continue
				}
				if buf = collideRigidPair(a, b, buf[:0]); len(buf) == 0 {
					continue
				}
				s := rigidSense{sensor: a, visitor: b}
				if b.Sensor {
					s = rigidSense{sensor: b, visitor: a}
				}
				recordSense(s)
				continue
			}
			if a.hasAnySensor() && (b.hasAnySolid() || (a.DetectSensors && b.hasAnySensor())) && rigidSensorOverlaps(a, b) {
				recordSense(rigidSense{sensor: a, visitor: b})
			}
			if b.hasAnySensor() && (a.hasAnySolid() || (b.DetectSensors && a.hasAnySensor())) && rigidSensorOverlaps(b, a) {
				recordSense(rigidSense{sensor: b, visitor: a})
			}
		}
		w.scratch.pairManifolds = buf
	}
	for pi, s := range w.sensing {
		if !matched[pi] {
			events = append(events, SensorEvent{Kind: ContactEnd, Sensor: s.sensor, Visitor: s.visitor})
		}
	}
	w.scratch.senseMatched = matched
	w.scratch.sensing = w.sensing
	w.sensing = next
	w.sensorEvents = events
}
