package quest

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// Renames declares quest and objective IDs a release renamed, so a save recorded under the old IDs still restores. It is read from the renamed section of a version 2 quest book.
type Renames struct {
	// Quests maps an old quest ID to the quest that replaced it, which must be a quest of this book.
	Quests map[string]string `yaml:"quests,omitempty"`
	// Objectives lists objectives renamed within one quest. Quest names the quest's current ID, and From must not be an objective of it.
	Objectives []ObjectiveRename `yaml:"objectives,omitempty"`
}

// ObjectiveRename renames one objective within a quest.
type ObjectiveRename struct {
	// Quest is the quest's current ID.
	Quest string `yaml:"quest"`
	// From is the objective's old ID, which the quest must not define now.
	From string `yaml:"from"`
	// To is the objective it became, which must be an objective of Quest directly or through another rename.
	To string `yaml:"to"`
}

// Retirements declares quests and objectives a release removed, so a save recorded under them still restores: progress kept for a renamed responsibility and dropped, with a report, otherwise.
type Retirements struct {
	// Quests lists retired quest IDs, which the book must not define now; their saved progress is dropped.
	Quests []string `yaml:"quests,omitempty,flow"`
	// Objectives lists objectives retired within one quest; their saved progress moves to Replacement when one is declared and is dropped otherwise.
	Objectives []ObjectiveRetirement `yaml:"objectives,omitempty"`
}

// ObjectiveRetirement retires one objective within a quest.
type ObjectiveRetirement struct {
	// Quest is the quest's current ID.
	Quest string `yaml:"quest"`
	// ID is the objective's retired ID, which the quest must not define now.
	ID string `yaml:"id"`
	// Replacement is the objective the saved progress counts toward; empty drops the progress.
	Replacement string `yaml:"replacement,omitempty"`
}

// objectiveRules are the objective renames and retirements of one quest, ready to resolve a saved objective ID: renamed and replacement map an old ID to the one it became, and drops holds the IDs whose progress is dropped.
type objectiveRules struct {
	renamed     map[string]string
	replacement map[string]string
	drops       map[string]struct{}
}

// resolve follows id through the renamed and replacement entries until it reaches an objective of the quest or a dropped ID. It reports an error for a cycle.
func (r *objectiveRules) resolve(id string) (target string, drop bool, err error) {
	seen := make(map[string]struct{}, len(r.renamed)+len(r.replacement)+1)
	cur := id
	for {
		if _, cycle := seen[cur]; cycle {
			return "", false, fmt.Errorf("rename cycle at %q", cur)
		}
		seen[cur] = struct{}{}
		if next, ok := r.renamed[cur]; ok {
			cur = next
			continue
		}
		if next, ok := r.replacement[cur]; ok {
			cur = next
			continue
		}
		if _, dropped := r.drops[cur]; dropped {
			return "", true, nil
		}
		return cur, false, nil
	}
}

func (r *objectiveRules) has(id string) bool {
	if _, ok := r.renamed[id]; ok {
		return true
	}
	if _, ok := r.replacement[id]; ok {
		return true
	}
	_, drop := r.drops[id]
	return drop
}

// questRules returns the objective rules of the quest with the current ID questID, or an empty set when the book declares none.
func (b *Book) questRules(questID string) objectiveRules {
	r := objectiveRules{}
	if b.Renamed != nil {
		for _, o := range b.Renamed.Objectives {
			if o.Quest != questID {
				continue
			}
			if r.renamed == nil {
				r.renamed = map[string]string{}
			}
			r.renamed[o.From] = o.To
		}
	}
	if b.Retired != nil {
		for _, o := range b.Retired.Objectives {
			if o.Quest != questID {
				continue
			}
			if o.Replacement != "" {
				if r.replacement == nil {
					r.replacement = map[string]string{}
				}
				r.replacement[o.ID] = o.Replacement
				continue
			}
			if r.drops == nil {
				r.drops = map[string]struct{}{}
			}
			r.drops[o.ID] = struct{}{}
		}
	}
	return r
}

// resolveQuestID follows id through the book's quest renames and reports the quest it names now, or that it was retired.
func (b *Book) resolveQuestID(id string) (target string, retired bool, err error) {
	seen := make(map[string]struct{}, 1)
	cur := id
	for {
		if _, cycle := seen[cur]; cycle {
			return "", false, fmt.Errorf("rename cycle at %q", cur)
		}
		seen[cur] = struct{}{}
		if b.Renamed != nil {
			if next, ok := b.Renamed.Quests[cur]; ok {
				cur = next
				continue
			}
		}
		if b.Retired != nil {
			for _, retiredID := range b.Retired.Quests {
				if retiredID == cur {
					return "", true, nil
				}
			}
		}
		return cur, false, nil
	}
}

// validateContent checks the renamed and retired sections of a book. Every old ID must resolve to a current quest or objective so a save recorded under it restores, and a version 1 book must not declare any.
func validateContent(b *Book, index map[string]int) error {
	if b.Renamed == nil && b.Retired == nil {
		return nil
	}
	if b.Version == MinVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d to declare renamed or retired content, or remove the sections", FormatVersion), "%w: version %d does not support renamed or retired content (use version %d)", ErrInvalidBook, b.Version, FormatVersion)
	}
	r := b.Renamed
	if r == nil {
		r = &Renames{}
	}
	rt := b.Retired
	if rt == nil {
		rt = &Retirements{}
	}
	retiredQuests := make(map[string]int, len(rt.Quests))
	for i, id := range rt.Quests {
		field := loaderr.Path("retired", "quests", i)
		if err := validID(id); err != nil {
			return loaderr.Errorf(field, "give the retired quest a non-empty id without leading or trailing spaces", "%w: retired quest %d id: %v", ErrInvalidBook, i, err)
		}
		if _, dup := retiredQuests[id]; dup {
			return loaderr.Errorf(field, "list each retired quest once", "%w: retired quest %q is listed twice", ErrInvalidBook, id)
		}
		retiredQuests[id] = i
		if _, defined := index[id]; defined {
			return loaderr.Errorf(field, "remove the retired entry or the quest of the same id", "%w: retired quest %q is still defined in the book", ErrInvalidBook, id)
		}
		if _, renamed := r.Quests[id]; renamed {
			return loaderr.Errorf(field, "keep the id in renamed or retired, not both", "%w: quest %q is listed as renamed and retired", ErrInvalidBook, id)
		}
	}
	for old, to := range r.Quests {
		field := loaderr.Path("renamed", "quests", old)
		if err := validID(old); err != nil {
			return loaderr.Errorf(field, "name an old quest id without leading or trailing spaces", "%w: renamed quest id: %v", ErrInvalidBook, err)
		}
		if _, defined := index[old]; defined {
			return loaderr.Errorf(field, "remove the renamed entry or the quest of the same id", "%w: renamed quest %q is still defined in the book", ErrInvalidBook, old)
		}
		if err := validID(to); err != nil {
			return loaderr.Errorf(field, "set the rename target to a non-empty quest id without leading or trailing spaces", "%w: renamed quest %q target: %v", ErrInvalidBook, old, err)
		}
	}
	// Every old quest ID must end at a current quest through any chain of renames.
	for old := range r.Quests {
		seen := make(map[string]struct{}, len(r.Quests)+1)
		cur := old
		for {
			if _, cycle := seen[cur]; cycle {
				return loaderr.Errorf(loaderr.Path("renamed", "quests", old), "break the rename cycle so every old quest id ends at a quest of the book", "%w: rename cycle at %q", ErrInvalidBook, cur)
			}
			seen[cur] = struct{}{}
			next, ok := r.Quests[cur]
			if !ok {
				break
			}
			cur = next
		}
		if _, ok := index[cur]; !ok {
			return loaderr.Errorf(loaderr.Path("renamed", "quests", old), "name a quest declared in this book, directly or through another rename", "%w: quest %q resolves to %q, which the book does not define", ErrInvalidBook, old, cur)
		}
	}
	questRules := make(map[string]*objectiveRules, len(index))
	ruleOf := func(quest, field string) (*objectiveRules, error) {
		if _, ok := index[quest]; !ok {
			return nil, loaderr.Errorf(field, "name a quest declared in this book", "%w: content update names unknown quest %q", ErrInvalidBook, quest)
		}
		rules := questRules[quest]
		if rules == nil {
			rules = &objectiveRules{}
			questRules[quest] = rules
		}
		return rules, nil
	}
	for i, o := range r.Objectives {
		field := loaderr.Path("renamed", "objectives", i)
		rules, err := ruleOf(o.Quest, field)
		if err != nil {
			return err
		}
		if err := validID(o.From); err != nil {
			return loaderr.Errorf(loaderr.Join(field, "from"), "name the objective's old id without leading or trailing spaces", "%w: renamed objective %d from: %v", ErrInvalidBook, i, err)
		}
		if err := validID(o.To); err != nil {
			return loaderr.Errorf(loaderr.Join(field, "to"), "set the rename target to a non-empty objective id without leading or trailing spaces", "%w: renamed objective %d to: %v", ErrInvalidBook, i, err)
		}
		if questHasObjective(b.Quests[index[o.Quest]], o.From) {
			return loaderr.Errorf(loaderr.Join(field, "from"), "remove the renamed entry or the objective of the same id", "%w: quest %q still defines objective %q", ErrInvalidBook, o.Quest, o.From)
		}
		if rules.has(o.From) {
			return loaderr.Errorf(loaderr.Join(field, "from"), "list each old objective id once in this quest", "%w: quest %q lists objective %q twice", ErrInvalidBook, o.Quest, o.From)
		}
		if rules.renamed == nil {
			rules.renamed = map[string]string{}
		}
		rules.renamed[o.From] = o.To
	}
	for i, o := range rt.Objectives {
		field := loaderr.Path("retired", "objectives", i)
		rules, err := ruleOf(o.Quest, field)
		if err != nil {
			return err
		}
		if err := validID(o.ID); err != nil {
			return loaderr.Errorf(loaderr.Join(field, "id"), "give the retired objective a non-empty id without leading or trailing spaces", "%w: retired objective %d id: %v", ErrInvalidBook, i, err)
		}
		if questHasObjective(b.Quests[index[o.Quest]], o.ID) {
			return loaderr.Errorf(loaderr.Join(field, "id"), "remove the retired entry or the objective of the same id", "%w: quest %q still defines objective %q", ErrInvalidBook, o.Quest, o.ID)
		}
		if rules.has(o.ID) {
			return loaderr.Errorf(loaderr.Join(field, "id"), "list each old objective id once in this quest", "%w: quest %q lists objective %q twice", ErrInvalidBook, o.Quest, o.ID)
		}
		if o.Replacement != "" {
			if err := validID(o.Replacement); err != nil {
				return loaderr.Errorf(loaderr.Join(field, "replacement"), "set replacement to a non-empty objective id without leading or trailing spaces, or omit it", "%w: retired objective %d replacement: %v", ErrInvalidBook, i, err)
			}
			if rules.replacement == nil {
				rules.replacement = map[string]string{}
			}
			rules.replacement[o.ID] = o.Replacement
		} else {
			if rules.drops == nil {
				rules.drops = map[string]struct{}{}
			}
			rules.drops[o.ID] = struct{}{}
		}
	}
	// Every declared objective ID must end at an objective the quest defines now, or at a dropped ID.
	for quest, rules := range questRules {
		q := &b.Quests[index[quest]]
		for _, old := range rules.ids() {
			target, drop, err := rules.resolve(old)
			if err != nil {
				return loaderr.Errorf(loaderr.Path("renamed", "objectives"), "break the rename cycle so every old objective id ends at an objective of the quest", "%w: quest %q: %v", ErrInvalidBook, quest, err)
			}
			if drop {
				if _, renamed := rules.renamed[old]; renamed {
					return loaderr.Errorf(loaderr.Path("renamed", "objectives"), "name an objective the quest defines now or map the id to one", "%w: quest %q: objective %q has no replacement", ErrInvalidBook, quest, old)
				}
				continue
			}
			if !questHasObjective(*q, target) {
				return loaderr.Errorf(loaderr.Path("renamed", "objectives"), "name an objective the quest defines now, directly or through a rename or replacement", "%w: quest %q: objective %q resolves to %q, which the quest does not define", ErrInvalidBook, quest, old, target)
			}
		}
	}
	return nil
}

// ids returns the old IDs the rules mention, sorted for deterministic validation messages.
func (r *objectiveRules) ids() []string {
	out := make([]string, 0, len(r.renamed)+len(r.replacement)+len(r.drops))
	for id := range r.renamed {
		out = append(out, id)
	}
	for id := range r.replacement {
		out = append(out, id)
	}
	for id := range r.drops {
		out = append(out, id)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// questHasObjective reports whether q defines an objective with id.
func questHasObjective(q Quest, id string) bool {
	for _, o := range q.Objectives {
		if o.ID == id {
			return true
		}
	}
	return false
}
