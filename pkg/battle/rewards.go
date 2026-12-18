package battle

import (
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
)

// LevelUp reports one party member gaining a level from battle experience.
type LevelUp struct {
	// Fighter names the party member that leveled up.
	Fighter Ref
	// FighterID is the fighter's ID.
	FighterID string
	// FromLevel is the level immediately before this level-up.
	FromLevel int
	// Level is the new level reached.
	Level int
	// SkillsLearned are the skill IDs learned at Level.
	SkillsLearned []string
	// Stats are the class base stat values at Level.
	Stats map[string]int
}

// Rewards summarizes the experience, gold, item drops, and level-ups granted by a won battle.
type Rewards struct {
	// Experience is the total EXP awarded by defeated troop members.
	Experience int
	// Gold is the total gold awarded by defeated troop members.
	Gold int
	// Drops are the items rolled from defeated troop members' Drops tables.
	Drops []loot.Drop
	// LevelUps lists each level gained by party members with an attached Progression.
	LevelUps []LevelUp
}

// ClaimRewards computes and grants victory rewards once when Runner.Won is true. It sums Experience and Gold across defeated troop members, rolls each enemy's Drops table via Runner.LootRoller (or a temporary loot.Roller over Runner.LootLibrary and Runner.RNG), and awards Experience to living party members that have an attached Progression. Subsequent calls after RewardsClaimed becomes true return zero Rewards and nil error.
//
// ClaimRewards is all or nothing: it checks every Drops table name before rolling, and when awarding experience fails for any member it rolls back the members already awarded (progression, sheet and learned skills) and the loot stream and pity counters, so on an error nothing has changed and the call can be retried.
func (r *Runner) ClaimRewards() (Rewards, error) {
	if r == nil || !r.Won || r.RewardsClaimed {
		return Rewards{}, nil
	}

	roller := r.LootRoller
	if roller == nil && r.LootLibrary != nil {
		roller = loot.NewRoller(r.LootLibrary, r.RNG)
	}

	var out Rewards
	for _, enemy := range r.Troop {
		if enemy.Alive {
			continue
		}
		if enemy.Experience > 0 {
			out.Experience += enemy.Experience
		}
		if enemy.Gold > 0 {
			out.Gold += enemy.Gold
		}
		if enemy.Drops != "" && roller != nil && !roller.Library().Has(enemy.Drops) {
			return Rewards{}, fmt.Errorf("battle: roll drops %q: %w", enemy.Drops, loot.ErrUnknownTable)
		}
	}

	var lootState loot.State
	var streamState random.State
	if roller != nil {
		lootState = roller.State()
		streamState = roller.Stream().State()
		for _, enemy := range r.Troop {
			if enemy.Alive || enemy.Drops == "" {
				continue
			}
			drops, err := roller.Roll(enemy.Drops)
			if err != nil {
				return Rewards{}, errors.Join(fmt.Errorf("battle: roll drops %q: %w", enemy.Drops, err), rollbackLoot(roller, lootState, streamState))
			}
			out.Drops = append(out.Drops, drops...)
		}
	}

	if out.Experience > 0 {
		type memberState struct {
			index       int
			progression rpgdata.ProgressionSnapshot
			sheet       *stats.Snapshot
			skillIDs    []string
		}
		var awarded []memberState
		rollback := func() error {
			var errs []error
			for _, m := range slices.Backward(awarded) {
				f := &r.Party[m.index]
				if m.sheet != nil {
					errs = append(errs, f.Sheet.Restore(*m.sheet))
				}
				errs = append(errs, f.Progression.Restore(m.progression))
				f.SkillIDs = m.skillIDs
			}
			if roller != nil {
				errs = append(errs, rollbackLoot(roller, lootState, streamState))
			}
			return errors.Join(errs...)
		}
		for i := range r.Party {
			f := &r.Party[i]
			if !f.Alive || f.Progression == nil {
				continue
			}
			m := memberState{index: i, progression: f.Progression.Snapshot(), skillIDs: slices.Clone(f.SkillIDs)}
			if f.Sheet != nil {
				snap := f.Sheet.Snapshot()
				m.sheet = &snap
			}
			awarded = append(awarded, m)
			events, err := f.Progression.GainExperience(out.Experience, f.Sheet)
			if err != nil {
				return Rewards{}, errors.Join(fmt.Errorf("battle: award experience to %q: %w", f.ID, err), rollback())
			}
			for _, ev := range events {
				for _, sk := range ev.SkillsLearned {
					if !slices.Contains(f.SkillIDs, sk) {
						f.SkillIDs = append(f.SkillIDs, sk)
					}
				}
				out.LevelUps = append(out.LevelUps, LevelUp{
					Fighter:       Ref{Side: PartySide, Index: i},
					FighterID:     f.ID,
					FromLevel:     ev.FromLevel,
					Level:         ev.Level,
					SkillsLearned: slices.Clone(ev.SkillsLearned),
					Stats:         ev.Stats,
				})
			}
		}
	}

	r.RewardsClaimed = true
	return out, nil
}

// rollbackLoot puts roller's pity counters and stream back to the state captured before ClaimRewards rolled any table.
func rollbackLoot(roller *loot.Roller, st loot.State, stream random.State) error {
	roller.Stream().SetState(stream)
	return roller.SetState(st)
}
