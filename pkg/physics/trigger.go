package physics

// TriggerEventKind reports whether a trigger-to-trigger overlap began, stayed, or ended during World.StepTriggers.
type TriggerEventKind uint8

const (
	// TriggerEnter fires on the first StepTriggers call where two triggers overlap.
	TriggerEnter TriggerEventKind = iota
	// TriggerStay fires on each subsequent StepTriggers call while two triggers remain overlapping.
	TriggerStay
	// TriggerExit fires once when two previously overlapping triggers separate or either leaves World.Triggers.
	TriggerExit
)

// String returns "enter", "stay", or "exit".
func (k TriggerEventKind) String() string {
	switch k {
	case TriggerEnter:
		return "enter"
	case TriggerStay:
		return "stay"
	case TriggerExit:
		return "exit"
	}
	return "unknown"
}

// TriggerAreaEvent reports one trigger-to-trigger overlap lifecycle transition recorded by World.StepTriggers.
// TriggerA and TriggerB are ordered canonically by their index in World.Triggers when active (and retain that
// order when reporting TriggerExit after removal).
type TriggerAreaEvent struct {
	Kind     TriggerEventKind
	TriggerA *Trigger
	TriggerB *Trigger
}

// Trigger is a non-solid sensor region that reports bodies (and other triggers) entering,
// staying inside, and exiting its Shape across World.StepTriggers calls.
//
// Layer and Mask follow the same rules as Body: zero values default to LayerAll,
// and two entities interact when both masks accept the other's layer.
// On the first step a matching body overlaps Shape, OnEnter is called once.
// On each subsequent step it continues overlapping, OnStay is called.
// On the first step it no longer overlaps (or has been removed from World.Bodies),
// OnExit is called once.
// Matching overlaps with other Triggers in World.Triggers invoke OnTriggerEnter,
// OnTriggerStay, and OnTriggerExit and are also returned by World.TriggerAreaEvents.
type Trigger struct {
	ID             int
	Tag            string
	Shape          Shape
	Layer          LayerMask
	Mask           LayerMask
	OnEnter        func(*Body)
	OnStay         func(*Body)
	OnExit         func(*Body)
	OnTriggerEnter func(*Trigger)
	OnTriggerStay  func(*Trigger)
	OnTriggerExit  func(*Trigger)
	Area           AreaSettings
	UserData       any

	// internalID is assigned by World or RigidWorld when ID is 0 so Restore matches pointers by identity without falling back to slice index.
	internalID uint64
}

type triggerEvent struct {
	fn   func(*Body)
	body *Body
}

type triggerAreaCallback struct {
	fn    func(*Trigger)
	other *Trigger
}

// TriggerAreaEvents returns the trigger-to-trigger overlap events recorded by the most recent
// World.StepTriggers call, in deterministic order: enter and stay events in canonical (i < j)
// World.Triggers index order, followed by exit events in the order those pairs were previously
// active. The returned slice is reused by the next StepTriggers call.
func (w *World) TriggerAreaEvents() []TriggerAreaEvent {
	if w == nil {
		return nil
	}
	return w.triggerAreaEvents
}

// AddTrigger appends non-nil triggers to w.Triggers.
func (w *World) AddTrigger(triggers ...*Trigger) {
	for _, tr := range triggers {
		if tr != nil {
			w.ensureTriggerID(tr)
			w.Triggers = append(w.Triggers, tr)
		}
	}
}

// RemoveTrigger deletes the first occurrence of tr from w.Triggers, preserving the order
// of remaining triggers, and clears its tracked body-overlap state. Any active trigger-to-trigger
// pairs involving tr will emit TriggerExit (and invoke OnTriggerExit on surviving partners) on
// the next StepTriggers call.
func (w *World) RemoveTrigger(tr *Trigger) bool {
	for i, existing := range w.Triggers {
		if existing == tr {
			w.Triggers = append(w.Triggers[:i], w.Triggers[i+1:]...)
			if w.triggerActive != nil {
				delete(w.triggerActive, tr)
			}
			return true
		}
	}
	return false
}

// StepTriggers evaluates every trigger in w.Triggers against w.Bodies and against every other
// trigger in w.Triggers in deterministic order, dispatching OnEnter/OnStay/OnExit and
// OnTriggerEnter/OnTriggerStay/OnTriggerExit callbacks and updating World.TriggerAreaEvents.
// Removing a body from w.Bodies or a trigger from w.Triggers causes exit events to fire on the
// next StepTriggers call.
func (w *World) StepTriggers() {
	if w == nil {
		return
	}
	areaEvents := w.triggerAreaEvents[:0]
	if len(w.Triggers) == 0 {
		clear(w.triggerActive)
		for _, pair := range w.triggerAreaActive {
			areaEvents = append(areaEvents, TriggerAreaEvent{
				Kind:     TriggerExit,
				TriggerA: pair[0],
				TriggerB: pair[1],
			})
		}
		clear(w.triggerAreaActive)
		w.triggerAreaActive = w.triggerAreaActive[:0]
		w.triggerAreaEvents = areaEvents
		return
	}
	if w.triggerActive == nil {
		w.triggerActive = make(map[*Trigger][]*Body, len(w.Triggers))
	}

	// Track which triggers remain registered so state for manually removed triggers is pruned.
	present := make(map[*Trigger]struct{}, len(w.Triggers))
	uniqueTriggers := make([]*Trigger, 0, len(w.Triggers))
	var events []triggerEvent

	for _, tr := range w.Triggers {
		if tr == nil {
			continue
		}
		if _, dup := present[tr]; !dup {
			present[tr] = struct{}{}
			uniqueTriggers = append(uniqueTriggers, tr)
		}

		prev := w.triggerActive[tr]
		prevSet := make(map[*Body]struct{}, len(prev))
		for _, b := range prev {
			prevSet[b] = struct{}{}
		}

		var curr []*Body
		currSet := make(map[*Body]struct{})
		if !tr.Shape.Empty() {
			for _, b := range w.Bodies {
				if b == nil || b.Shape.Empty() {
					continue
				}
				if _, dup := currSet[b]; dup {
					continue
				}
				if !shapeOverlapsTriggerFiltered(tr.Shape, tr.Layer, tr.Mask, b.Shape, b.Layer, b.Mask) {
					continue
				}
				currSet[b] = struct{}{}
				curr = append(curr, b)
				if _, was := prevSet[b]; was {
					if tr.OnStay != nil {
						events = append(events, triggerEvent{fn: tr.OnStay, body: b})
					}
				} else {
					if tr.OnEnter != nil {
						events = append(events, triggerEvent{fn: tr.OnEnter, body: b})
					}
				}
			}
		}

		for _, b := range prev {
			if _, still := currSet[b]; !still {
				if tr.OnExit != nil {
					events = append(events, triggerEvent{fn: tr.OnExit, body: b})
				}
			}
		}

		if len(curr) == 0 {
			delete(w.triggerActive, tr)
		} else {
			w.triggerActive[tr] = curr
		}
	}

	for tr := range w.triggerActive {
		if _, ok := present[tr]; !ok {
			delete(w.triggerActive, tr)
		}
	}

	// Evaluate trigger-to-trigger overlaps in canonical (i < j) World.Triggers order.
	var prevAreaMap map[[2]*Trigger]int
	var prevMatched []bool
	if len(w.triggerAreaActive) > 0 {
		prevAreaMap = make(map[[2]*Trigger]int, len(w.triggerAreaActive)*2)
		prevMatched = make([]bool, len(w.triggerAreaActive))
		for idx, pair := range w.triggerAreaActive {
			prevAreaMap[pair] = idx
			prevAreaMap[[2]*Trigger{pair[1], pair[0]}] = idx
		}
	}

	var nextAreaActive [][2]*Trigger
	var areaCallbacks []triggerAreaCallback
	for i := 0; i < len(uniqueTriggers); i++ {
		trA := uniqueTriggers[i]
		if trA.Shape.Empty() {
			continue
		}
		for j := i + 1; j < len(uniqueTriggers); j++ {
			trB := uniqueTriggers[j]
			if trB.Shape.Empty() {
				continue
			}
			if !shapeOverlapsTriggerPair(trA.Shape, trA.Layer, trA.Mask, trB.Shape, trB.Layer, trB.Mask) {
				continue
			}
			pair := [2]*Trigger{trA, trB}
			nextAreaActive = append(nextAreaActive, pair)
			if prevIdx, was := prevAreaMap[pair]; was {
				prevMatched[prevIdx] = true
				areaEvents = append(areaEvents, TriggerAreaEvent{
					Kind:     TriggerStay,
					TriggerA: trA,
					TriggerB: trB,
				})
				if trA.OnTriggerStay != nil {
					areaCallbacks = append(areaCallbacks, triggerAreaCallback{fn: trA.OnTriggerStay, other: trB})
				}
				if trB.OnTriggerStay != nil {
					areaCallbacks = append(areaCallbacks, triggerAreaCallback{fn: trB.OnTriggerStay, other: trA})
				}
			} else {
				areaEvents = append(areaEvents, TriggerAreaEvent{
					Kind:     TriggerEnter,
					TriggerA: trA,
					TriggerB: trB,
				})
				if trA.OnTriggerEnter != nil {
					areaCallbacks = append(areaCallbacks, triggerAreaCallback{fn: trA.OnTriggerEnter, other: trB})
				}
				if trB.OnTriggerEnter != nil {
					areaCallbacks = append(areaCallbacks, triggerAreaCallback{fn: trB.OnTriggerEnter, other: trA})
				}
			}
		}
	}

	for idx, pair := range w.triggerAreaActive {
		if prevMatched[idx] {
			continue
		}
		trA, trB := pair[0], pair[1]
		areaEvents = append(areaEvents, TriggerAreaEvent{
			Kind:     TriggerExit,
			TriggerA: trA,
			TriggerB: trB,
		})
		if _, ok := present[trA]; ok && trA.OnTriggerExit != nil {
			areaCallbacks = append(areaCallbacks, triggerAreaCallback{fn: trA.OnTriggerExit, other: trB})
		}
		if _, ok := present[trB]; ok && trB.OnTriggerExit != nil {
			areaCallbacks = append(areaCallbacks, triggerAreaCallback{fn: trB.OnTriggerExit, other: trA})
		}
	}

	w.triggerAreaActive = nextAreaActive
	w.triggerAreaEvents = areaEvents

	for _, ev := range events {
		ev.fn(ev.body)
	}
	for _, cb := range areaCallbacks {
		cb.fn(cb.other)
	}
}
