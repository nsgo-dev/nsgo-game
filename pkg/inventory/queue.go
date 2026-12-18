package inventory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/idle"
	"github.com/nsgo-dev/nsgo-game/pkg/save/savepart"
	"go.yaml.in/yaml/v3"
)

// QueueStateVersion is the QueueState format version written by Queue.Snapshot and accepted by Queue.Restore and strict JSON/YAML decoding.
const QueueStateVersion = 1

var (
	// ErrUnknownOrder reports a craft order ID not found in a Queue.
	ErrUnknownOrder = errors.New("inventory: unknown craft order")
	// ErrInvalidQueueState reports a malformed, unsupported-version, or inconsistent QueueState.
	ErrInvalidQueueState = errors.New("inventory: invalid craft queue state")
)

// CraftOrder is one pending or completed crafting order managed by a Queue.
type CraftOrder struct {
	// ID is the deterministic sequential order identifier within its Queue (such as "craft-1").
	ID string `json:"id" yaml:"id"`
	// Recipe is the RecipeDef.ID being crafted.
	Recipe string `json:"recipe" yaml:"recipe"`
	// Duration is the total craft time declared by the recipe when the order started; 0 for instant crafts.
	Duration time.Duration `json:"duration,omitempty" yaml:"duration,omitempty"`
	// Remaining is how much craft time remains; 0 when the order is completed.
	Remaining time.Duration `json:"remaining,omitempty" yaml:"remaining,omitempty"`
	// Refund holds the exact stacks consumed when the order started (including resolved items and per-stack data for tag inputs), returned if the order is cancelled.
	Refund []Stack `json:"refund,omitempty" yaml:"refund,omitempty"`
	// Outputs holds the item stacks this order produces upon collection.
	Outputs []Stack `json:"outputs" yaml:"outputs"`
}

func (o CraftOrder) clone() CraftOrder {
	if o.Refund != nil {
		ref := make([]Stack, len(o.Refund))
		for i, s := range o.Refund {
			ref[i] = s.Clone()
		}
		o.Refund = ref
	}
	if o.Outputs != nil {
		outs := make([]Stack, len(o.Outputs))
		for i, s := range o.Outputs {
			outs[i] = s.Clone()
		}
		o.Outputs = outs
	}
	return o
}

// Validate reports whether o has valid identifiers, non-negative durations, and valid stacks.
func (o CraftOrder) Validate() error {
	if !validName(o.ID) {
		return fmt.Errorf("%w: invalid order id %q", ErrInvalidQueueState, o.ID)
	}
	if !validName(o.Recipe) {
		return fmt.Errorf("%w: order %q has invalid recipe id %q", ErrInvalidQueueState, o.ID, o.Recipe)
	}
	if o.Duration < 0 {
		return fmt.Errorf("%w: order %q has negative duration %v", ErrInvalidQueueState, o.ID, o.Duration)
	}
	if o.Remaining < 0 {
		return fmt.Errorf("%w: order %q has negative remaining %v", ErrInvalidQueueState, o.ID, o.Remaining)
	}
	if o.Remaining > o.Duration {
		return fmt.Errorf("%w: order %q remaining %v exceeds duration %v", ErrInvalidQueueState, o.ID, o.Remaining, o.Duration)
	}
	if len(o.Outputs) == 0 {
		return fmt.Errorf("%w: order %q has no outputs", ErrInvalidQueueState, o.ID)
	}
	for i, s := range o.Refund {
		if s.Empty() {
			return fmt.Errorf("%w: order %q refund %d is empty", ErrInvalidQueueState, o.ID, i)
		}
	}
	for i, s := range o.Outputs {
		if s.Empty() {
			return fmt.Errorf("%w: order %q output %d is empty", ErrInvalidQueueState, o.ID, i)
		}
	}
	return nil
}

type craftOrderWire struct {
	ID        string  `json:"id" yaml:"id"`
	Recipe    string  `json:"recipe" yaml:"recipe"`
	Duration  string  `json:"duration,omitempty" yaml:"duration,omitempty"`
	Remaining string  `json:"remaining,omitempty" yaml:"remaining,omitempty"`
	Refund    []Stack `json:"refund,omitempty" yaml:"refund,omitempty"`
	Outputs   []Stack `json:"outputs" yaml:"outputs"`
}

func (o CraftOrder) toWire() (craftOrderWire, error) {
	if err := o.Validate(); err != nil {
		return craftOrderWire{}, err
	}
	w := craftOrderWire{
		ID:      o.ID,
		Recipe:  o.Recipe,
		Refund:  o.clone().Refund,
		Outputs: o.clone().Outputs,
	}
	if o.Duration > 0 {
		w.Duration = o.Duration.String()
	}
	if o.Remaining > 0 {
		w.Remaining = o.Remaining.String()
	}
	return w, nil
}

func (w craftOrderWire) toOrder() (CraftOrder, error) {
	var dur, rem time.Duration
	var err error
	if w.Duration != "" {
		dur, err = time.ParseDuration(w.Duration)
		if err != nil {
			return CraftOrder{}, fmt.Errorf("%w: order %q duration %q: %v", ErrInvalidQueueState, w.ID, w.Duration, err)
		}
	}
	if w.Remaining != "" {
		rem, err = time.ParseDuration(w.Remaining)
		if err != nil {
			return CraftOrder{}, fmt.Errorf("%w: order %q remaining %q: %v", ErrInvalidQueueState, w.ID, w.Remaining, err)
		}
	}
	o := CraftOrder{
		ID:        w.ID,
		Recipe:    w.Recipe,
		Duration:  dur,
		Remaining: rem,
		Refund:    w.Refund,
		Outputs:   w.Outputs,
	}
	if err := o.Validate(); err != nil {
		return CraftOrder{}, err
	}
	return o.clone(), nil
}

// MarshalJSON encodes o with human-readable duration strings.
func (o CraftOrder) MarshalJSON() ([]byte, error) {
	w, err := o.toWire()
	if err != nil {
		return nil, err
	}
	return json.Marshal(w)
}

// UnmarshalJSON decodes o strictly from JSON, refusing unknown fields, null values and invalid durations.
func (o *CraftOrder) UnmarshalJSON(data []byte) error {
	var w craftOrderWire
	if err := decodeStrictJSON(data, &w); err != nil {
		return err
	}
	next, err := w.toOrder()
	if err != nil {
		return err
	}
	*o = next
	return nil
}

// MarshalYAML encodes o deterministically with fixed field order and human-readable duration strings.
func (o CraftOrder) MarshalYAML() (any, error) {
	return o.toWire()
}

// UnmarshalYAML decodes o strictly from YAML, refusing unknown fields, null values and invalid durations.
func (o *CraftOrder) UnmarshalYAML(n *yaml.Node) error {
	var w craftOrderWire
	if err := decodeStrictYAMLNode(n, &w); err != nil {
		return err
	}
	next, err := w.toOrder()
	if err != nil {
		return err
	}
	*o = next
	return nil
}

// QueueState is the versioned persisted state of a Queue that encodes deterministically to JSON or YAML.
type QueueState struct {
	// Version is QueueStateVersion (1).
	Version int `json:"version" yaml:"version"`
	// NextID is the next sequential order number (at least 1).
	NextID int `json:"nextId" yaml:"nextId"`
	// Pending holds in-progress and waiting orders in FIFO order.
	Pending []CraftOrder `json:"pending,omitempty" yaml:"pending,omitempty"`
	// Completed holds finished orders waiting to be collected.
	Completed []CraftOrder `json:"completed,omitempty" yaml:"completed,omitempty"`
	// Jobs holds the backing idle.JobsState when the Queue runs in real-time offline mode.
	Jobs *idle.JobsState `json:"jobs,omitempty" yaml:"jobs,omitempty"`
}

// Validate reports whether s is a well-formed version 1 QueueState.
func (s QueueState) Validate() error {
	if s.Version != QueueStateVersion {
		return fmt.Errorf("%w: unsupported queue state version %d (want %d)", ErrInvalidQueueState, s.Version, QueueStateVersion)
	}
	if s.NextID < 1 {
		return fmt.Errorf("%w: nextId %d must be >= 1", ErrInvalidQueueState, s.NextID)
	}
	seen := make(map[string]struct{}, len(s.Pending)+len(s.Completed))
	checkNextID := func(id string) error {
		if rest, ok := strings.CutPrefix(id, "craft-"); ok {
			if n, err := strconv.Atoi(rest); err == nil && n >= s.NextID {
				return fmt.Errorf("%w: order id %q collides with nextId %d", ErrInvalidQueueState, id, s.NextID)
			}
		}
		return nil
	}
	for _, o := range s.Pending {
		if err := o.Validate(); err != nil {
			return err
		}
		if err := checkNextID(o.ID); err != nil {
			return err
		}
		if _, dup := seen[o.ID]; dup {
			return fmt.Errorf("%w: duplicate order id %q", ErrInvalidQueueState, o.ID)
		}
		seen[o.ID] = struct{}{}
	}
	for _, o := range s.Completed {
		if err := o.Validate(); err != nil {
			return err
		}
		if err := checkNextID(o.ID); err != nil {
			return err
		}
		if o.Remaining != 0 {
			return fmt.Errorf("%w: completed order %q has non-zero remaining %v", ErrInvalidQueueState, o.ID, o.Remaining)
		}
		if _, dup := seen[o.ID]; dup {
			return fmt.Errorf("%w: duplicate order id %q", ErrInvalidQueueState, o.ID)
		}
		seen[o.ID] = struct{}{}
	}
	if s.Jobs != nil {
		if err := s.Jobs.Validate(); err != nil {
			return fmt.Errorf("%w: jobs: %v", ErrInvalidQueueState, err)
		}
	}
	return nil
}

func (s QueueState) normalized() QueueState {
	if len(s.Pending) == 0 {
		s.Pending = nil
	} else {
		p := make([]CraftOrder, len(s.Pending))
		for i, o := range s.Pending {
			p[i] = o.clone()
		}
		s.Pending = p
	}
	if len(s.Completed) == 0 {
		s.Completed = nil
	} else {
		c := make([]CraftOrder, len(s.Completed))
		for i, o := range s.Completed {
			c[i] = o.clone()
		}
		s.Completed = c
	}
	if s.Jobs != nil {
		cp := *s.Jobs
		if len(cp.Jobs) > 0 {
			cp.Jobs = slices.Clone(cp.Jobs)
		}
		s.Jobs = &cp
	}
	return s
}

// MarshalJSON encodes s deterministically. It returns an error if s fails Validate.
func (s QueueState) MarshalJSON() ([]byte, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	type plain QueueState
	return json.Marshal(plain(s.normalized()))
}

// UnmarshalJSON decodes s strictly from JSON, refusing unknown fields, null values, trailing data and invalid states.
func (s *QueueState) UnmarshalJSON(data []byte) error {
	type plain QueueState
	var v plain
	if err := decodeStrictJSON(data, &v); err != nil {
		return err
	}
	next := QueueState(v).normalized()
	if err := next.Validate(); err != nil {
		return err
	}
	*s = next
	return nil
}

// MarshalYAML encodes s deterministically with fixed field order. It returns an error if s fails Validate.
func (s QueueState) MarshalYAML() (any, error) {
	if err := s.Validate(); err != nil {
		return nil, err
	}
	type plain QueueState
	return plain(s.normalized()), nil
}

// UnmarshalYAML decodes s strictly from YAML, refusing unknown fields, null values and invalid states.
func (s *QueueState) UnmarshalYAML(n *yaml.Node) error {
	type plain QueueState
	var v plain
	if err := decodeStrictYAMLNode(n, &v); err != nil {
		return err
	}
	next := QueueState(v).normalized()
	if err := next.Validate(); err != nil {
		return err
	}
	*s = next
	return nil
}

// Queue manages timed crafting orders from one Book against one Catalog.
//
// Created with NewQueue, it advances deterministically on the fixed loop via Step(dt).
// Created with NewRealtimeQueue or NewQueueWithJobs, its pending orders are tracked in an idle.Jobs schedule so crafting continues on the wall clock while the app is closed, completing orders in finish order via Sync(now).
//
// A real-time Queue owns its idle.Jobs schedule exclusively: Sync collects every finished job in it, and Snapshot, Restore and SavePart save and replace the whole schedule, so do not share that schedule with other subsystems.
type Queue struct {
	catalog   *Catalog
	book      *Book
	jobs      *idle.Jobs
	nextID    int
	pending   []CraftOrder
	completed []CraftOrder
}

// NewQueue returns an empty fixed-loop crafting queue for catalog and book.
func NewQueue(catalog *Catalog, book *Book) (*Queue, error) {
	if catalog == nil {
		return nil, errors.New("inventory: nil catalog")
	}
	if book == nil {
		return nil, errors.New("inventory: nil recipe book")
	}
	return &Queue{
		catalog: catalog,
		book:    book,
		nextID:  1,
	}, nil
}

// NewRealtimeQueue returns an empty crafting queue backed by its own idle.Jobs schedule (using optional clock as a trusted time source) so crafts finish on the wall clock while the app is closed.
func NewRealtimeQueue(catalog *Catalog, book *Book, clock idle.TimeSource) (*Queue, error) {
	return NewQueueWithJobs(catalog, book, &idle.Jobs{Clock: clock})
}

// NewQueueWithJobs returns an empty crafting queue backed by jobs (allocating a fresh idle.Jobs when jobs is nil). The queue owns jobs exclusively; see Queue.
func NewQueueWithJobs(catalog *Catalog, book *Book, jobs *idle.Jobs) (*Queue, error) {
	q, err := NewQueue(catalog, book)
	if err != nil {
		return nil, err
	}
	if jobs == nil {
		jobs = &idle.Jobs{}
	}
	q.jobs = jobs
	return q, nil
}

// Catalog returns the item catalog used by q.
func (q *Queue) Catalog() *Catalog { return q.catalog }

// Book returns the recipe book used by q.
func (q *Queue) Book() *Book { return q.book }

// Jobs returns the backing idle.Jobs schedule, or nil for a fixed-loop Queue.
func (q *Queue) Jobs() *idle.Jobs { return q.jobs }

// Pending returns copies of all pending (in-progress and waiting) orders in FIFO order.
func (q *Queue) Pending() []CraftOrder {
	if q == nil || len(q.pending) == 0 {
		return nil
	}
	out := make([]CraftOrder, len(q.pending))
	for i, o := range q.pending {
		out[i] = o.clone()
	}
	return out
}

// Completed returns copies of all completed orders waiting to be collected, in completion order.
func (q *Queue) Completed() []CraftOrder {
	if q == nil || len(q.completed) == 0 {
		return nil
	}
	out := make([]CraftOrder, len(q.completed))
	for i, o := range q.completed {
		out[i] = o.clone()
	}
	return out
}

// Enqueue consumes recipeID's inputs atomically from from and adds a new craft order to q.
// For a fixed-loop queue (NewQueue), time advances via Step(dt).
// For a real-time queue with a configured idle.Jobs.Clock, Enqueue reads Clock; otherwise call EnqueueAt with an explicit timestamp.
func (q *Queue) Enqueue(recipeID string, from ...*Container) (CraftOrder, Plan, error) {
	return q.EnqueueAt(recipeID, time.Time{}, from...)
}

// EnqueueAt consumes recipeID's inputs atomically from from and adds a new craft order at wall-clock timestamp now (ignored by fixed-loop queues).
// On any error (unknown recipe, missing inputs, invalid timestamp, catalog mismatch), both containers and q are left unchanged.
func (q *Queue) EnqueueAt(recipeID string, now time.Time, from ...*Container) (CraftOrder, Plan, error) {
	if q == nil {
		return CraftOrder{}, Plan{}, errors.New("inventory: nil craft queue")
	}
	r, ok := q.book.def(recipeID)
	if !ok {
		return CraftOrder{}, Plan{}, fmt.Errorf("%w: %q", ErrUnknownRecipe, recipeID)
	}
	if len(from) == 0 {
		return CraftOrder{}, Plan{}, errors.New("inventory: enqueue needs at least one source container")
	}
	for _, c := range from {
		if c == nil || c.catalog == nil {
			return CraftOrder{}, Plan{}, errors.New("inventory: nil container")
		}
		if c.catalog != q.catalog {
			return CraftOrder{}, Plan{}, ErrCatalogMismatch
		}
	}
	// Resolve outputs before mutating containers so invalid recipe outputs never consume inputs.
	outputs := make([]Stack, len(r.Outputs))
	for i, o := range r.Outputs {
		def, ok := q.catalog.def(o.Item)
		if !ok {
			return CraftOrder{}, Plan{}, fmt.Errorf("%w: %q", ErrUnknownItem, o.Item)
		}
		resolved, err := def.resolveData(o.Data)
		if err != nil {
			return CraftOrder{}, Plan{}, err
		}
		outputs[i] = Stack{Item: o.Item, Count: o.Quantity(), Data: resolved}
	}

	// Validate real-time preconditions before mutating containers or q.jobs so errors leave both unchanged.
	orderID := fmt.Sprintf("craft-%d", q.nextID)
	needsJob := q.jobs != nil && (len(q.pending) > 0 || r.Time > 0)
	if needsJob {
		if now.IsZero() && q.jobs.Clock == nil && q.jobs.Seen.IsZero() {
			return CraftOrder{}, Plan{}, fmt.Errorf("%w: real-time craft queue needs a non-zero timestamp or Clock", idle.ErrInvalidJob)
		}
		if _, exists := q.jobs.Get(orderID); exists {
			return CraftOrder{}, Plan{}, fmt.Errorf("%w: %q", idle.ErrJobExists, orderID)
		}
	}

	run, err := Exchange{
		From: from,
		Take: r.Inputs,
	}.simulate()
	if err != nil {
		return CraftOrder{}, Plan{}, err
	}
	if len(run.plan.Missing) > 0 {
		m := run.plan.Missing[0]
		return CraftOrder{}, run.plan, fmt.Errorf("%w: have %d of %s, want %d", ErrNotEnough, m.Have, m.Input.label(), m.Want)
	}

	order := CraftOrder{
		ID:        orderID,
		Recipe:    r.ID,
		Duration:  r.Time,
		Remaining: r.Time,
		Refund:    coalesceTakenStacks(run.plan.Taken),
		Outputs:   outputs,
	}

	if needsJob {
		prevSeen := q.jobs.Seen
		effNow := now
		if effNow.IsZero() && q.jobs.Clock != nil {
			effNow = q.jobs.Clock.Now()
		}
		var priorRem time.Duration
		if len(q.pending) > 0 {
			priorRem = q.jobs.Remaining(q.pending[len(q.pending)-1].ID, effNow)
		}
		if priorRem > time.Duration(math.MaxInt64)-r.Time {
			q.jobs.Seen = prevSeen
			return CraftOrder{}, run.plan, fmt.Errorf("%w: craft queue duration overflow", idle.ErrInvalidJob)
		}
		if err := q.jobs.Start(order.ID, priorRem+r.Time, effNow); err != nil {
			q.jobs.Seen = prevSeen
			return CraftOrder{}, run.plan, err
		}
	}

	for i, real := range run.reals {
		real.slots = run.shadows[i].slots
	}

	q.nextID++
	if len(q.pending) == 0 && r.Time == 0 {
		order.Remaining = 0
		q.completed = append(q.completed, order)
	} else {
		q.pending = append(q.pending, order)
	}
	return order.clone(), run.plan, nil
}

// Step advances a fixed-loop queue by dt, moving finished orders to Completed and returning them in completion order.
// Surplus time after one order completes carries over to the next order in FIFO order. Non-positive dt does nothing.
// SpeedUp and Cancel can also finish orders at the head of a fixed-loop queue; those orders go straight to Completed without being returned by Step, so read Completed rather than Step's result to find every order ready to collect.
func (q *Queue) Step(dt time.Duration) []CraftOrder {
	if q == nil || dt <= 0 || len(q.pending) == 0 {
		return nil
	}
	var done []CraftOrder
	rem := dt
	for len(q.pending) > 0 {
		head := &q.pending[0]
		if head.Remaining <= rem {
			rem -= head.Remaining
			head.Remaining = 0
			finished := *head
			q.pending = q.pending[1:]
			q.completed = append(q.completed, finished)
			done = append(done, finished.clone())
			continue
		}
		head.Remaining -= rem
		break
	}
	return done
}

// Sync collects every craft job finished at or before now from q's backing idle.Jobs schedule, moves those orders from Pending to Completed in completion order, refreshes remaining durations on active orders, and returns the newly completed orders.
func (q *Queue) Sync(now time.Time) []CraftOrder {
	if q == nil || q.jobs == nil {
		return nil
	}
	finishedJobs := q.jobs.Collect(now)
	var done []CraftOrder
	for _, job := range finishedJobs {
		if order, ok := q.CompleteJob(job.ID); ok {
			done = append(done, order)
		}
	}
	q.refreshPendingRemaining(now)
	return done
}

// CompleteJob marks pending order id as completed immediately, moves it to Completed and, in a real-time queue, removes its job from the backing idle.Jobs schedule.
func (q *Queue) CompleteJob(orderID string) (CraftOrder, bool) {
	if q == nil {
		return CraftOrder{}, false
	}
	for i, o := range q.pending {
		if o.ID == orderID {
			if q.jobs != nil {
				q.jobs.Cancel(orderID)
			}
			o.Remaining = 0
			q.pending = slices.Delete(q.pending, i, i+1)
			q.completed = append(q.completed, o)
			return o.clone(), true
		}
	}
	return CraftOrder{}, false
}

func (q *Queue) refreshPendingRemaining(now time.Time) {
	if q.jobs == nil || len(q.pending) == 0 {
		return
	}
	prevCum := time.Duration(0)
	for i := range q.pending {
		cum := q.jobs.Remaining(q.pending[i].ID, now)
		if i == 0 {
			q.pending[i].Remaining = min(cum, q.pending[i].Duration)
		} else {
			seg := max(cum-prevCum, 0)
			q.pending[i].Remaining = min(seg, q.pending[i].Duration)
		}
		prevCum = cum
	}
}

// Remaining reports how much time remains until order id completes (including any orders queued ahead of it).
// For a real-time queue, it queries the backing idle.Jobs at now; for a fixed-loop queue, it sums remaining durations up through order id.
func (q *Queue) Remaining(orderID string, now time.Time) time.Duration {
	if q == nil {
		return 0
	}
	if q.jobs != nil {
		return q.jobs.Remaining(orderID, now)
	}
	var total time.Duration
	for _, o := range q.pending {
		if total > time.Duration(math.MaxInt64)-o.Remaining {
			total = time.Duration(math.MaxInt64)
		} else {
			total += o.Remaining
		}
		if o.ID == orderID {
			return total
		}
	}
	return 0
}

// SpeedUp reduces pending order id's remaining duration by d and reports whether the order was shortened.
// In a real-time queue, orders queued behind id are also shifted earlier by the saved duration.
func (q *Queue) SpeedUp(orderID string, d time.Duration) bool {
	if q == nil || d <= 0 {
		return false
	}
	idx := -1
	for i, o := range q.pending {
		if o.ID == orderID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	if q.jobs != nil {
		before, ok := q.jobs.Get(orderID)
		if !ok {
			return false
		}
		capD := d
		if idx > 0 {
			if prev, hasPrev := q.jobs.Get(q.pending[idx-1].ID); hasPrev {
				seg := max(before.FinishedAt().Sub(prev.FinishedAt()), 0)
				if seg <= 0 {
					return false
				}
				capD = min(capD, seg)
			}
		}
		if !q.jobs.SpeedUp(orderID, capD) {
			return false
		}
		after, _ := q.jobs.Get(orderID)
		saved := before.Duration - after.Duration
		if saved <= 0 {
			return false
		}
		for j := idx + 1; j < len(q.pending); j++ {
			q.jobs.SpeedUp(q.pending[j].ID, saved)
		}
		q.pending[idx].Remaining = max(q.pending[idx].Remaining-saved, 0)
		return true
	}
	if q.pending[idx].Remaining <= 0 {
		return false
	}
	q.pending[idx].Remaining = max(q.pending[idx].Remaining-d, 0)
	if idx == 0 && q.pending[0].Remaining == 0 {
		for len(q.pending) > 0 && q.pending[0].Remaining == 0 {
			finished := q.pending[0]
			q.pending = q.pending[1:]
			q.completed = append(q.completed, finished)
		}
	}
	return true
}

// Cancel removes pending order id from q and, when refundTo is non-empty, atomically returns its consumed input stacks into refundTo.
// If refundTo lacks room, Cancel returns ErrFull and leaves both refundTo and q unchanged.
func (q *Queue) Cancel(orderID string, refundTo ...*Container) (CraftOrder, error) {
	if q == nil {
		return CraftOrder{}, errors.New("inventory: nil craft queue")
	}
	idx := -1
	for i, o := range q.pending {
		if o.ID == orderID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return CraftOrder{}, fmt.Errorf("%w: %q", ErrUnknownOrder, orderID)
	}
	order := q.pending[idx]
	if len(refundTo) > 0 {
		for _, c := range refundTo {
			if c == nil || c.catalog == nil {
				return CraftOrder{}, errors.New("inventory: nil container")
			}
			if c.catalog != q.catalog {
				return CraftOrder{}, ErrCatalogMismatch
			}
		}
		if len(order.Refund) > 0 {
			if _, err := (Exchange{To: refundTo, Give: order.Refund}).Apply(); err != nil {
				return CraftOrder{}, err
			}
		}
	}
	if q.jobs != nil {
		thisRem := q.jobs.Remaining(orderID, time.Time{})
		var saved time.Duration
		if idx == 0 {
			saved = thisRem
		} else if prev, hasPrev := q.jobs.Get(q.pending[idx-1].ID); hasPrev {
			saved = max(thisRem-prev.Remaining(q.jobs.Seen), 0)
		} else {
			saved = thisRem
		}
		q.jobs.Cancel(orderID)
		if saved > 0 {
			for j := idx + 1; j < len(q.pending); j++ {
				q.jobs.SpeedUp(q.pending[j].ID, saved)
			}
		}
	}
	q.pending = slices.Delete(q.pending, idx, idx+1)
	if q.jobs == nil && idx == 0 {
		for len(q.pending) > 0 && q.pending[0].Remaining == 0 {
			finished := q.pending[0]
			q.pending = q.pending[1:]
			q.completed = append(q.completed, finished)
		}
	}
	return order.clone(), nil
}

// Collect delivers completed orders' outputs into to in FIFO order, removing each delivered order from Completed.
// Each order is delivered atomically; if an order does not fit, it and all later completed orders remain in Completed and Collect returns the already-collected orders together with ErrFull.
func (q *Queue) Collect(to ...*Container) ([]CraftOrder, error) {
	if q == nil {
		return nil, errors.New("inventory: nil craft queue")
	}
	if len(to) == 0 {
		return nil, errors.New("inventory: collect needs at least one destination container")
	}
	for _, c := range to {
		if c == nil || c.catalog == nil {
			return nil, errors.New("inventory: nil container")
		}
		if c.catalog != q.catalog {
			return nil, ErrCatalogMismatch
		}
	}
	var collected []CraftOrder
	for len(q.completed) > 0 {
		head := q.completed[0]
		if _, err := (Exchange{To: to, Give: head.Outputs}).Apply(); err != nil {
			return collected, err
		}
		q.completed = q.completed[1:]
		collected = append(collected, head.clone())
	}
	return collected, nil
}

// CollectOne delivers one completed order's outputs into to atomically and removes it from Completed.
// On any error (unknown order, ErrFull), containers and q remain unchanged.
func (q *Queue) CollectOne(orderID string, to ...*Container) (CraftOrder, error) {
	if q == nil {
		return CraftOrder{}, errors.New("inventory: nil craft queue")
	}
	if len(to) == 0 {
		return CraftOrder{}, errors.New("inventory: collect needs at least one destination container")
	}
	for _, c := range to {
		if c == nil || c.catalog == nil {
			return CraftOrder{}, errors.New("inventory: nil container")
		}
		if c.catalog != q.catalog {
			return CraftOrder{}, ErrCatalogMismatch
		}
	}
	idx := -1
	for i, o := range q.completed {
		if o.ID == orderID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return CraftOrder{}, fmt.Errorf("%w: %q", ErrUnknownOrder, orderID)
	}
	order := q.completed[idx]
	if _, err := (Exchange{To: to, Give: order.Outputs}).Apply(); err != nil {
		return CraftOrder{}, err
	}
	q.completed = slices.Delete(q.completed, idx, idx+1)
	return order.clone(), nil
}

// Snapshot returns q's versioned persisted state (including backing idle.JobsState when running in real-time mode).
func (q *Queue) Snapshot() QueueState {
	if q == nil {
		return QueueState{Version: QueueStateVersion, NextID: 1}
	}
	st := QueueState{
		Version:   QueueStateVersion,
		NextID:    q.nextID,
		Pending:   q.Pending(),
		Completed: q.Completed(),
	}
	if q.jobs != nil {
		js := q.jobs.State()
		st.Jobs = &js
	}
	return st
}

// Restore replaces q's pending and completed orders (and backing idle.Jobs when present) from st after validating every order against q's catalog and book.
// On any error q is left unchanged.
func (q *Queue) Restore(st QueueState) error {
	nextID, pending, completed, jobsState, err := q.prepareRestore(st)
	if err != nil {
		return err
	}
	if jobsState != nil && q.jobs != nil {
		if err := q.jobs.Restore(*jobsState); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidQueueState, err)
		}
	} else if q.jobs != nil {
		_ = q.jobs.Restore(idle.JobsState{Version: idle.JobsStateVersion})
	}
	q.nextID = nextID
	q.pending = pending
	q.completed = completed
	return nil
}

func (q *Queue) prepareRestore(st QueueState) (int, []CraftOrder, []CraftOrder, *idle.JobsState, error) {
	if q == nil {
		return 0, nil, nil, nil, errors.New("inventory: nil craft queue")
	}
	if err := st.Validate(); err != nil {
		return 0, nil, nil, nil, err
	}
	validateOrders := func(orders []CraftOrder) ([]CraftOrder, error) {
		if len(orders) == 0 {
			return nil, nil
		}
		out := make([]CraftOrder, len(orders))
		for i, o := range orders {
			if !q.book.Has(o.Recipe) {
				return nil, fmt.Errorf("%w: %q in order %q", ErrUnknownRecipe, o.Recipe, o.ID)
			}
			oc := o.clone()
			for j, s := range oc.Refund {
				def, ok := q.catalog.def(s.Item)
				if !ok {
					return nil, fmt.Errorf("%w: %q in order %q refund %d", ErrUnknownItem, s.Item, o.ID, j)
				}
				resolved, err := def.resolveData(s.Data)
				if err != nil {
					return nil, fmt.Errorf("order %q refund %d: %w", o.ID, j, err)
				}
				oc.Refund[j].Data = resolved
			}
			for j, s := range oc.Outputs {
				def, ok := q.catalog.def(s.Item)
				if !ok {
					return nil, fmt.Errorf("%w: %q in order %q output %d", ErrUnknownItem, s.Item, o.ID, j)
				}
				resolved, err := def.resolveData(s.Data)
				if err != nil {
					return nil, fmt.Errorf("order %q output %d: %w", o.ID, j, err)
				}
				oc.Outputs[j].Data = resolved
			}
			out[i] = oc
		}
		return out, nil
	}
	pending, err := validateOrders(st.Pending)
	if err != nil {
		return 0, nil, nil, nil, err
	}
	completed, err := validateOrders(st.Completed)
	if err != nil {
		return 0, nil, nil, nil, err
	}
	if q.jobs != nil && len(pending) > 0 {
		owned := make(map[string]struct{})
		if st.Jobs != nil {
			for _, job := range st.Jobs.Jobs {
				owned[job.ID] = struct{}{}
			}
		}
		for _, o := range pending {
			if _, ok := owned[o.ID]; !ok {
				return 0, nil, nil, nil, fmt.Errorf("%w: pending order %q has no job in the real-time schedule", ErrInvalidQueueState, o.ID)
			}
		}
	}
	var jobsState *idle.JobsState
	if st.Jobs != nil {
		cp := *st.Jobs
		if len(cp.Jobs) > 0 {
			cp.Jobs = slices.Clone(cp.Jobs)
		}
		jobsState = &cp
	}
	return st.NextID, pending, completed, jobsState, nil
}

// SavePart returns a savepart.Part (structurally implementing save.Part, save.StagedPart and save.Resetter) that saves and restores q through save.Game.
// Loading validates the entire QueueState before mutating q, and resets q to empty when loading an older save slot that omits this part.
func (q *Queue) SavePart() savepart.Part {
	return savepart.StagedFuncPart(
		func() (QueueState, error) {
			if q == nil {
				return QueueState{}, errors.New("inventory: nil craft queue")
			}
			return q.Snapshot(), nil
		},
		func(st QueueState) (func(), error) {
			nextID, pending, completed, jobsState, err := q.prepareRestore(st)
			if err != nil {
				return nil, err
			}
			return func() {
				if jobsState != nil && q.jobs != nil {
					_ = q.jobs.Restore(*jobsState)
				} else if q.jobs != nil {
					_ = q.jobs.Restore(idle.JobsState{Version: idle.JobsStateVersion})
				}
				q.nextID = nextID
				q.pending = pending
				q.completed = completed
			}, nil
		},
		func() {
			if q != nil {
				q.nextID = 1
				q.pending = nil
				q.completed = nil
				if q.jobs != nil {
					_ = q.jobs.Restore(idle.JobsState{Version: idle.JobsStateVersion})
				}
			}
		},
	)
}

func coalesceTakenStacks(taken []TakenStack) []Stack {
	if len(taken) == 0 {
		return nil
	}
	out := make([]Stack, 0, len(taken))
	for _, t := range taken {
		merged := false
		for i := range out {
			if out[i].Item == t.Stack.Item && out[i].Data.Equal(t.Stack.Data) {
				out[i].Count += t.Stack.Count
				merged = true
				break
			}
		}
		if !merged {
			out = append(out, t.Stack.Clone())
		}
	}
	return out
}

func decodeStrictJSON(data []byte, dst any) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return fmt.Errorf("%w: empty JSON", ErrInvalidQueueState)
	}
	if bytes.Equal(trimmed, []byte("null")) {
		return fmt.Errorf("%w: null JSON value", ErrInvalidQueueState)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidQueueState, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("%w: unexpected trailing JSON data", ErrInvalidQueueState)
	}
	return nil
}

func decodeStrictYAMLNode(n *yaml.Node, dst any) error {
	if n == nil || n.Kind == 0 || n.ShortTag() == "!!null" {
		return fmt.Errorf("%w: null YAML value", ErrInvalidQueueState)
	}
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("%w: expected YAML mapping", ErrInvalidQueueState)
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	if err := enc.Encode(n); err != nil {
		_ = enc.Close()
		return fmt.Errorf("%w: %v", ErrInvalidQueueState, err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidQueueState, err)
	}
	dec := yaml.NewDecoder(&buf)
	dec.KnownFields(true)
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidQueueState, err)
	}
	return nil
}
