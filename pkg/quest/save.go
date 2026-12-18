package quest

import (
	"errors"

	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

// SavePart returns a save.Part (implementing save.StagedPart and save.Resetter) that saves and
// restores l through save.Game. Loading validates the snapshot before mutating l, and resets
// every quest to Inactive when loading an older save slot that omits this part.
func (l *Log) SavePart() save.Part {
	return save.StagedFuncPart(
		func() (Snapshot, error) {
			if l == nil {
				return Snapshot{}, errors.New("quest: nil log")
			}
			return l.Snapshot(), nil
		},
		func(s Snapshot) (func(), error) {
			if l == nil {
				return nil, errors.New("quest: nil log")
			}
			next, err := l.prepareRestore(s)
			if err != nil {
				return nil, err
			}
			return func() { l.quests = next }, nil
		},
		func() {
			if l != nil {
				l.quests = l.emptyProgress()
			}
		},
	)
}

// SavePartContent returns a save.Part like SavePart whose restores apply the book's declared renames and retirements, so a save holding quest or objective IDs a release removed still loads. onRestore, when non-nil, receives the changes each restore applied, so the game can grant the rewards of a quest that completed through a lowered count or show a notice after loading. Use SavePart for a strict restore that refuses such a save.
func (l *Log) SavePartContent(onRestore func(RestoreReport)) save.Part {
	return save.StagedFuncPart(
		func() (Snapshot, error) {
			if l == nil {
				return Snapshot{}, errors.New("quest: nil log")
			}
			return l.Snapshot(), nil
		},
		func(s Snapshot) (func(), error) {
			if l == nil {
				return nil, errors.New("quest: nil log")
			}
			next, report, err := l.prepareRestoreContent(s)
			if err != nil {
				return nil, err
			}
			return func() {
				l.quests = next
				if onRestore != nil {
					onRestore(report)
				}
			}, nil
		},
		func() {
			if l != nil {
				l.quests = l.emptyProgress()
			}
		},
	)
}
