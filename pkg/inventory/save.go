package inventory

import (
	"errors"

	"github.com/nsgo-dev/nsgo-game/pkg/save/savepart"
)

// SavePart returns a savepart.Part (structurally implementing save.Part, save.StagedPart and
// save.Resetter) that saves and restores c through save.Game. Loading validates every slot before
// mutating c, and resets c to empty when loading an older save slot that omits this part.
func (c *Container) SavePart() savepart.Part {
	return savepart.StagedFuncPart(
		func() (ContainerState, error) {
			if c == nil {
				return ContainerState{}, errors.New("inventory: nil container")
			}
			return c.Snapshot(), nil
		},
		func(st ContainerState) (func(), error) {
			if c == nil {
				return nil, errors.New("inventory: nil container")
			}
			slots, err := c.prepareRestore(st)
			if err != nil {
				return nil, err
			}
			return func() { c.slots = slots }, nil
		},
		func() {
			if c != nil {
				c.slots = make([]Stack, len(c.slots))
			}
		},
	)
}

// SavePartContent returns a savepart.Part like SavePart whose restores apply the catalog's declared renames and retirements, so a save holding an item ID a release removed still loads. onRestore, when non-nil, receives the changes each restore applied, so the game can grant the declared refunds or show a notice after loading. Use SavePart for a strict restore that refuses such a save.
func (c *Container) SavePartContent(onRestore func(RestoreReport)) savepart.Part {
	return savepart.StagedFuncPart(
		func() (ContainerState, error) {
			if c == nil {
				return ContainerState{}, errors.New("inventory: nil container")
			}
			return c.Snapshot(), nil
		},
		func(st ContainerState) (func(), error) {
			if c == nil {
				return nil, errors.New("inventory: nil container")
			}
			slots, report, err := c.prepareMigrated(st, c.catalog.rename, c.catalog.drops)
			if err != nil {
				return nil, err
			}
			return func() {
				c.slots = slots
				if onRestore != nil {
					onRestore(report)
				}
			}, nil
		},
		func() {
			if c != nil {
				c.slots = make([]Stack, len(c.slots))
			}
		},
	)
}

// SavePart returns a savepart.Part (structurally implementing save.Part, save.StagedPart and
// save.Resetter) that saves and restores e through save.Game. Loading validates every slot before
// mutating e, and resets e to empty when loading an older save slot that omits this part.
func (e *Equipment) SavePart() savepart.Part {
	return savepart.StagedFuncPart(
		func() (EquipmentState, error) {
			if e == nil {
				return EquipmentState{}, errors.New("inventory: nil equipment")
			}
			return e.Snapshot(), nil
		},
		func(st EquipmentState) (func(), error) {
			if e == nil {
				return nil, errors.New("inventory: nil equipment")
			}
			items, data, err := e.prepareRestore(st)
			if err != nil {
				return nil, err
			}
			return func() {
				e.items = items
				e.data = data
			}, nil
		},
		func() {
			if e != nil {
				e.items = make([]string, len(e.slots))
				e.data = make([]StackData, len(e.slots))
			}
		},
	)
}

// SavePartContent returns a savepart.Part like SavePart whose restores apply the catalog's declared renames and retirements, so a save holding an item ID a release removed still loads. onRestore, when non-nil, receives the changes each restore applied, so the game can grant the declared refunds or show a notice after loading. Use SavePart for a strict restore that refuses such a save.
func (e *Equipment) SavePartContent(onRestore func(RestoreReport)) savepart.Part {
	return savepart.StagedFuncPart(
		func() (EquipmentState, error) {
			if e == nil {
				return EquipmentState{}, errors.New("inventory: nil equipment")
			}
			return e.Snapshot(), nil
		},
		func(st EquipmentState) (func(), error) {
			if e == nil {
				return nil, errors.New("inventory: nil equipment")
			}
			items, data, report, err := e.prepareMigrated(st, e.catalog.rename, e.catalog.drops)
			if err != nil {
				return nil, err
			}
			return func() {
				e.items = items
				e.data = data
				if onRestore != nil {
					onRestore(report)
				}
			}, nil
		},
		func() {
			if e != nil {
				e.items = make([]string, len(e.slots))
				e.data = make([]StackData, len(e.slots))
			}
		},
	)
}
