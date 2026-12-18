// Package savepart is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package savepart defines the JSON-backed save-part interfaces and typed
// function adapters shared by headless gameplay packages (such as stats,
// inventory and ability) and save.Game without importing NSGo's UI or
// audio runtime.
//
// Every Part, StagedPart and Resetter returned here structurally satisfies the
// matching interface in github.com/nsgo-dev/nsgo-game/pkg/save, so gameplay
// subsystems can register their SavePart directly on save.Game while keeping
// their own dependency graph NSGo-free.
package savepart

import "encoding/json"

// Part is one named subsystem of a game that can be saved into and restored from a save slot.
type Part interface {
	// SaveState returns a JSON-encodable snapshot of the part's current state.
	SaveState() (any, error)
	// LoadState replaces the part's state from raw JSON previously written by SaveState (after any per-part migrations).
	LoadState(raw json.RawMessage) error
}

// StagedPart is an optional interface a Part may implement so save.Game.Load can validate and decode
// raw JSON into staging state without mutating live state. save.Game.Load calls PrepareLoad on every
// StagedPart before applying any part; once every part succeeds, it calls each returned apply
// function in registration order.
type StagedPart interface {
	Part
	PrepareLoad(raw json.RawMessage) (apply func(), err error)
}

// Resetter is an optional interface a Part may implement to reset its state to its defaults when
// loading an older save slot that does not contain the part.
type Resetter interface {
	ResetState()
}

// FuncPart adapts a typed save/load callback pair into a Part.
// JSON decoding happens before loadFn runs. When resetFn is provided, the part also implements Resetter.
func FuncPart[T any](saveFn func() (T, error), loadFn func(T) error, resetFn ...func()) Part {
	if saveFn == nil || loadFn == nil {
		panic("savepart: FuncPart requires non-nil saveFn and loadFn")
	}
	var reset func()
	if len(resetFn) > 0 {
		reset = resetFn[0]
	}
	if reset != nil {
		return &resetFuncPart[T]{funcPart: funcPart[T]{saveFn: saveFn, loadFn: loadFn}, resetFn: reset}
	}
	return &funcPart[T]{saveFn: saveFn, loadFn: loadFn}
}

type funcPart[T any] struct {
	saveFn func() (T, error)
	loadFn func(T) error
}

func (f *funcPart[T]) SaveState() (any, error) {
	return f.saveFn()
}

func (f *funcPart[T]) LoadState(raw json.RawMessage) error {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	return f.loadFn(v)
}

type resetFuncPart[T any] struct {
	funcPart[T]
	resetFn func()
}

func (r *resetFuncPart[T]) ResetState() {
	r.resetFn()
}

// StagedFuncPart adapts a typed save/prepare callback pair into a StagedPart.
// prepareFn validates the decoded T without mutating live state and returns an apply function
// invoked only after every part in save.Game.Load has passed validation. When resetFn is provided,
// the returned part also implements Resetter.
func StagedFuncPart[T any](saveFn func() (T, error), prepareFn func(T) (func(), error), resetFn ...func()) StagedPart {
	if saveFn == nil || prepareFn == nil {
		panic("savepart: StagedFuncPart requires non-nil saveFn and prepareFn")
	}
	var reset func()
	if len(resetFn) > 0 {
		reset = resetFn[0]
	}
	if reset != nil {
		return &resetStagedFuncPart[T]{stagedFuncPart: stagedFuncPart[T]{saveFn: saveFn, prepareFn: prepareFn}, resetFn: reset}
	}
	return &stagedFuncPart[T]{saveFn: saveFn, prepareFn: prepareFn}
}

type stagedFuncPart[T any] struct {
	saveFn    func() (T, error)
	prepareFn func(T) (func(), error)
}

func (f *stagedFuncPart[T]) SaveState() (any, error) {
	return f.saveFn()
}

func (f *stagedFuncPart[T]) LoadState(raw json.RawMessage) error {
	apply, err := f.PrepareLoad(raw)
	if err != nil {
		return err
	}
	if apply != nil {
		apply()
	}
	return nil
}

func (f *stagedFuncPart[T]) PrepareLoad(raw json.RawMessage) (func(), error) {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, err
	}
	return f.prepareFn(v)
}

type resetStagedFuncPart[T any] struct {
	stagedFuncPart[T]
	resetFn func()
}

func (r *resetStagedFuncPart[T]) ResetState() {
	r.resetFn()
}
