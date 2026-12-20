package flow

import (
	"errors"

	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/save/savepart"
)

// SavePart returns m.Part as a save.Part.
//
// Deprecated: Use Machine.Part, which returns the same part without linking pkg/save.
func (m *Machine[S]) SavePart() save.Part {
	return m.Part()
}

// Part returns a savepart.Part (structurally implementing save.Part, save.StagedPart and save.Resetter) that saves and restores m through save.Game. Loading validates the snapshot before mutating m, and resets m to its unstarted initial state when loading an older save slot that omits this part.
func (m *Machine[S]) Part() savepart.Part {
	return savepart.StagedFuncPart(
		func() (MachineSnapshot[S], error) {
			if m == nil {
				return MachineSnapshot[S]{}, errors.New("flow: nil machine")
			}
			return m.Snapshot(), nil
		},
		func(snap MachineSnapshot[S]) (func(), error) {
			if err := m.validateRestore(snap); err != nil {
				return nil, err
			}
			return func() { m.commitRestore(snap) }, nil
		},
		func() {
			if m != nil {
				m.resetState()
			}
		},
	)
}

// SavePart returns r.Part as a save.Part.
//
// Deprecated: Use EventRunner.Part, which returns the same part without linking pkg/save.
func (r *EventRunner) SavePart() save.Part {
	return r.Part()
}

// Part returns a savepart.Part (structurally implementing save.Part, save.StagedPart and save.Resetter) that saves and restores r through save.Game. Loading validates the snapshot against r's document before mutating r, and resets r to idle with empty self switches and variables when loading an older save slot.
func (r *EventRunner) Part() savepart.Part {
	return savepart.StagedFuncPart(
		func() (EventSnapshot, error) {
			if r == nil {
				return EventSnapshot{}, errors.New("flow: nil event runner")
			}
			return r.Snapshot(), nil
		},
		func(snap EventSnapshot) (func(), error) {
			if r == nil {
				return nil, errors.New("flow: nil event runner")
			}
			testCopy := NewEventRunnerWith(r.doc, r.opts)
			if err := testCopy.Restore(snap); err != nil {
				return nil, err
			}
			return func() {
				_ = r.Restore(snap)
			}, nil
		},
		func() {
			if r != nil {
				_ = r.Restore(EventSnapshot{Version: EventSnapshotVersion, Page: -1})
			}
		},
	)
}
