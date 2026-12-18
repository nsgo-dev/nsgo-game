package loot

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

const fixPool = "write the draft pool document as version: 1 YAML with valid options and optional rarityCurve"

// PoolVersion is the draft pool document schema version that ParsePool accepts and EncodePool writes.
const PoolVersion = 1

// Limits that keep every draft pool bounded. ValidatePool refuses pools that exceed them.
const (
	// MaxPoolOptions is the largest number of options one Pool may declare.
	MaxPoolOptions = 4096
	// MaxRaritySteps is the largest number of level steps one Pool.RarityCurve may declare.
	MaxRaritySteps = 1024
)

// Pool is the root of a versioned YAML draft pool document.
type Pool struct {
	// Version is the schema version; it must equal PoolVersion (1).
	Version int `yaml:"version"`
	// Name, optional, identifies the pool (such as "upgrades" or "shop").
	Name string `yaml:"name,omitempty"`
	// LevelName, optional, names the progression axis that RarityCurve thresholds index (such as "level" or "wave"); empty defaults to "level".
	LevelName string `yaml:"levelName,omitempty"`
	// RarityCurve defines relative rarity weights from each At threshold onward, sorted by strictly increasing At. When empty, options draw by their own weights directly.
	RarityCurve []RarityStep `yaml:"rarityCurve,omitempty"`
	// Options are the draftable choices in the pool. Their IDs are unique.
	Options []Option `yaml:"options"`
}

// RarityStep sets the relative rarity weights from progression threshold At onward.
type RarityStep struct {
	// At is the minimum level (or wave, named by Pool.LevelName) at which these weights apply.
	At int `yaml:"at"`
	// Weights maps each rarity name to its non-negative relative weight at this threshold. At least one weight must be positive.
	Weights map[string]float64 `yaml:"weights"`
}

// Option is one draftable choice in a Pool.
type Option struct {
	// ID uniquely identifies the option within the pool.
	ID string `yaml:"id"`
	// Weight is the option's positive relative weight (within its rarity when RarityCurve is set, or across the pool otherwise). When Copies is positive, effective weight scales with remaining copies in stock.
	Weight float64 `yaml:"weight"`
	// Rarity, optional, names the option's rarity tier. It must be set and declared in RarityCurve whenever RarityCurve is non-empty.
	Rarity string `yaml:"rarity,omitempty"`
	// MaxRank is the maximum number of times the option can be taken; 0 means unlimited.
	MaxRank int `yaml:"maxRank,omitempty"`
	// Copies is the finite shared stock of the option in the pool; 0 means unlimited stock.
	Copies int `yaml:"copies,omitempty"`
	// Requires lists other options that must be held at least at the given rank before this option can be offered or taken.
	Requires []Requirement `yaml:"requires,omitempty"`
	// Excludes lists other option IDs that prevent this option from being offered or taken once any of them is held at rank 1 or higher.
	Excludes []string `yaml:"excludes,omitempty"`
}

// Requirement gates an Option on holding another option at a minimum rank.
type Requirement struct {
	// ID names the required option in the same pool.
	ID string `yaml:"id"`
	// Rank is the minimum rank required (at least 1).
	Rank int `yaml:"rank"`
}

// ParsePool decodes a YAML draft pool document and validates it. Unknown fields, duplicate keys and trailing YAML documents are rejected. Empty optional lists decode as nil, so the result equals the Pool that its EncodePool text parses to.
func ParsePool(data []byte) (*Pool, error) {
	pool, err := parsePoolDoc(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixPool)
	}
	return pool, nil
}

func parsePoolDoc(data []byte) (*Pool, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixPool, "loot: empty pool document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var pool Pool
	if err := dec.Decode(&pool); err != nil {
		return nil, fmt.Errorf("loot: decode pool: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the pool file; remove the trailing --- document", "loot: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("loot: decode pool: %w", err)
	}
	if err := ValidatePool(&pool); err != nil {
		return nil, err
	}
	normalizePool(&pool)
	return &pool, nil
}

func normalizePool(pool *Pool) {
	if len(pool.RarityCurve) == 0 {
		pool.RarityCurve = nil
	}
	for i := range pool.Options {
		o := &pool.Options[i]
		if len(o.Requires) == 0 {
			o.Requires = nil
		}
		if len(o.Excludes) == 0 {
			o.Excludes = nil
		}
	}
}

// EncodePool validates pool and writes it as deterministic 2-space YAML that ParsePool decodes to an equal Pool.
func EncodePool(pool *Pool) ([]byte, error) {
	if err := ValidatePool(pool); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(pool); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("loot: encode pool: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("loot: encode pool: %w", err)
	}
	return buf.Bytes(), nil
}

// ValidatePool checks pool against the version 1 draft pool schema: unique IDs, positive weights, valid ranks and copies, strictly increasing rarity curve thresholds, valid requires/excludes references without requirement cycles, and size limits.
func ValidatePool(pool *Pool) error {
	_, err := compilePool(pool)
	return err
}

type compiledRequirement struct {
	target int
	rank   int
}

type compiledOption struct {
	id       string
	weight   float64
	rarity   string
	rarityID int
	maxRank  int
	copies   int
	requires []compiledRequirement
	excludes []int
}

type compiledRarityStep struct {
	at      int
	weights []float64
}

type compiledPool struct {
	name        string
	levelName   string
	rarities    []string
	rarityCurve []compiledRarityStep
	options     []compiledOption
	byID        map[string]int
}

func compilePool(pool *Pool) (*compiledPool, error) {
	if pool == nil {
		return nil, loaderr.Errorf("", fixPool, "loot: nil pool")
	}
	if pool.Version != PoolVersion {
		return nil, loaderr.Errorf("version", fmt.Sprintf("set version to %d", PoolVersion), "loot: unsupported pool version %d (want %d)", pool.Version, PoolVersion)
	}
	if pool.Name != "" && !validName(pool.Name) {
		return nil, loaderr.Errorf("name", "remove leading and trailing spaces from name", "loot: pool name %q has surrounding spaces", pool.Name)
	}
	if pool.LevelName != "" && !validName(pool.LevelName) {
		return nil, loaderr.Errorf("levelName", "remove leading and trailing spaces from levelName", "loot: levelName %q has surrounding spaces", pool.LevelName)
	}
	if len(pool.Options) == 0 {
		return nil, loaderr.Errorf("options", "add at least one option under options", "loot: a pool needs at least one option")
	}
	if len(pool.Options) > MaxPoolOptions {
		return nil, loaderr.Errorf("options", fmt.Sprintf("keep at most %d options in one pool", MaxPoolOptions), "loot: pool has %d options, max is %d", len(pool.Options), MaxPoolOptions)
	}
	if len(pool.RarityCurve) > MaxRaritySteps {
		return nil, loaderr.Errorf("rarityCurve", fmt.Sprintf("keep at most %d steps in rarityCurve", MaxRaritySteps), "loot: rarityCurve has %d steps, max is %d", len(pool.RarityCurve), MaxRaritySteps)
	}

	cp := &compiledPool{
		name:      pool.Name,
		levelName: pool.LevelName,
		options:   make([]compiledOption, len(pool.Options)),
		byID:      make(map[string]int, len(pool.Options)),
	}
	if cp.levelName == "" {
		cp.levelName = "level"
	}

	// Validate rarityCurve first and collect declared rarities in deterministic sorted order.
	rarityIndex := map[string]int{}
	if len(pool.RarityCurve) > 0 {
		seenRarities := map[string]struct{}{}
		for i := range pool.RarityCurve {
			step := &pool.RarityCurve[i]
			sPath := loaderr.Path("rarityCurve", i)
			if step.At < 0 {
				return nil, loaderr.Errorf(loaderr.Join(sPath, "at"), "set at to a non-negative integer", "loot: rarityCurve[%d]: at %d must be >= 0", i, step.At)
			}
			if i > 0 && step.At <= pool.RarityCurve[i-1].At {
				return nil, loaderr.Errorf(loaderr.Join(sPath, "at"), "sort rarityCurve steps by strictly increasing at values", "loot: rarityCurve[%d]: at %d must be greater than previous at %d", i, step.At, pool.RarityCurve[i-1].At)
			}
			if len(step.Weights) == 0 {
				return nil, loaderr.Errorf(loaderr.Join(sPath, "weights"), "add at least one rarity weight under weights", "loot: rarityCurve[%d]: weights must not be empty", i)
			}
			keys := make([]string, 0, len(step.Weights))
			for k := range step.Weights {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			positive := false
			for _, k := range keys {
				if !validName(k) {
					return nil, loaderr.Errorf(loaderr.Join(sPath, "weights"), "give each rarity a non-empty name without surrounding spaces", "loot: rarityCurve[%d]: rarity name %q must be non-empty without surrounding spaces", i, k)
				}
				w := step.Weights[k]
				if w < 0 || w > MaxWeight || math.IsNaN(w) {
					return nil, loaderr.Errorf(loaderr.Join(sPath, "weights", k), fmt.Sprintf("set weight to a finite number in [0, %g]", MaxWeight), "loot: rarityCurve[%d]: rarity %q weight %v must be in [0, %g]", i, k, w, MaxWeight)
				}
				if w > 0 {
					positive = true
				}
				seenRarities[k] = struct{}{}
			}
			if !positive {
				return nil, loaderr.Errorf(loaderr.Join(sPath, "weights"), "give at least one rarity a positive weight", "loot: rarityCurve[%d]: at least one rarity weight must be positive", i)
			}
		}
		cp.rarities = make([]string, 0, len(seenRarities))
		for k := range seenRarities {
			cp.rarities = append(cp.rarities, k)
		}
		slices.Sort(cp.rarities)
		for i, k := range cp.rarities {
			rarityIndex[k] = i
		}
		cp.rarityCurve = make([]compiledRarityStep, len(pool.RarityCurve))
		for i := range pool.RarityCurve {
			step := &pool.RarityCurve[i]
			ws := make([]float64, len(cp.rarities))
			for rName, w := range step.Weights {
				ws[rarityIndex[rName]] = w
			}
			cp.rarityCurve[i] = compiledRarityStep{at: step.At, weights: ws}
		}
	}

	// Pass 1: validate option scalar fields and unique IDs.
	for i := range pool.Options {
		o := &pool.Options[i]
		oPath := loaderr.Path("options", i)
		if !validName(o.ID) {
			return nil, loaderr.Errorf(loaderr.Join(oPath, "id"), "give each option a non-empty id without surrounding spaces", "loot: options[%d]: id %q must be non-empty without surrounding spaces", i, o.ID)
		}
		if _, dup := cp.byID[o.ID]; dup {
			return nil, loaderr.Errorf(loaderr.Join(oPath, "id"), "give each option a unique id", "loot: options[%d]: duplicate option id %q", i, o.ID)
		}
		cp.byID[o.ID] = i

		if !validWeight(o.Weight) {
			return nil, loaderr.Errorf(loaderr.Join(oPath, "weight"), fmt.Sprintf("set weight to a finite number in (0, %g]", MaxWeight), "loot: option %q: weight %v must be in (0, %g]", o.ID, o.Weight, MaxWeight)
		}
		if o.Rarity != "" && !validName(o.Rarity) {
			return nil, loaderr.Errorf(loaderr.Join(oPath, "rarity"), "remove leading and trailing spaces from rarity", "loot: option %q: rarity %q has surrounding spaces", o.ID, o.Rarity)
		}
		rID := -1
		if len(cp.rarityCurve) > 0 {
			if o.Rarity == "" {
				return nil, loaderr.Errorf(loaderr.Join(oPath, "rarity"), "set rarity to a rarity declared in rarityCurve", "loot: option %q: rarity is required when rarityCurve is set", o.ID)
			}
			var ok bool
			rID, ok = rarityIndex[o.Rarity]
			if !ok {
				return nil, loaderr.Errorf(loaderr.Join(oPath, "rarity"), "set rarity to one of the rarities declared in rarityCurve", "loot: option %q: unknown rarity %q", o.ID, o.Rarity)
			}
		}
		if o.MaxRank < 0 || o.MaxRank > MaxCount {
			return nil, loaderr.Errorf(loaderr.Join(oPath, "maxRank"), fmt.Sprintf("set maxRank to an integer in [0, %d]", MaxCount), "loot: option %q: maxRank %d must be in [0, %d]", o.ID, o.MaxRank, MaxCount)
		}
		if o.Copies < 0 || o.Copies > MaxCount {
			return nil, loaderr.Errorf(loaderr.Join(oPath, "copies"), fmt.Sprintf("set copies to an integer in [0, %d]", MaxCount), "loot: option %q: copies %d must be in [0, %d]", o.ID, o.Copies, MaxCount)
		}

		cp.options[i] = compiledOption{
			id:       o.ID,
			weight:   o.Weight,
			rarity:   o.Rarity,
			rarityID: rID,
			maxRank:  o.MaxRank,
			copies:   o.Copies,
		}
	}

	// Pass 2: validate requires and excludes references.
	for i := range pool.Options {
		o := &pool.Options[i]
		oPath := loaderr.Path("options", i)
		co := &cp.options[i]

		reqSeen := make(map[string]struct{}, len(o.Requires))
		if len(o.Requires) > 0 {
			co.requires = make([]compiledRequirement, len(o.Requires))
			for j := range o.Requires {
				req := &o.Requires[j]
				rPath := loaderr.Join(oPath, "requires", j)
				if !validName(req.ID) {
					return nil, loaderr.Errorf(loaderr.Join(rPath, "id"), "name a valid option id in requires", "loot: option %q: requires[%d]: id %q must be non-empty without surrounding spaces", o.ID, j, req.ID)
				}
				if req.ID == o.ID {
					return nil, loaderr.Errorf(loaderr.Join(rPath, "id"), "remove the self-requirement", "loot: option %q: requires[%d]: option cannot require itself", o.ID, j)
				}
				if _, dup := reqSeen[req.ID]; dup {
					return nil, loaderr.Errorf(loaderr.Join(rPath, "id"), "remove the duplicate prerequisite", "loot: option %q: requires[%d]: duplicate requirement %q", o.ID, j, req.ID)
				}
				target, ok := cp.byID[req.ID]
				if !ok {
					return nil, loaderr.Errorf(loaderr.Join(rPath, "id"), "name an option id declared in this pool", "loot: option %q: requires[%d]: unknown option %q", o.ID, j, req.ID)
				}
				if req.Rank < 1 || req.Rank > MaxCount {
					return nil, loaderr.Errorf(loaderr.Join(rPath, "rank"), fmt.Sprintf("set rank to an integer in [1, %d]", MaxCount), "loot: option %q: requires[%d]: rank %d must be in [1, %d]", o.ID, j, req.Rank, MaxCount)
				}
				if maxR := cp.options[target].maxRank; maxR > 0 && req.Rank > maxR {
					return nil, loaderr.Errorf(loaderr.Join(rPath, "rank"), fmt.Sprintf("set rank to at most %d, the maxRank of %q", maxR, req.ID), "loot: option %q: requires[%d]: rank %d exceeds %q maxRank %d", o.ID, j, req.Rank, req.ID, maxR)
				}
				reqSeen[req.ID] = struct{}{}
				co.requires[j] = compiledRequirement{target: target, rank: req.Rank}
			}
		}

		excSeen := make(map[string]struct{}, len(o.Excludes))
		if len(o.Excludes) > 0 {
			co.excludes = make([]int, len(o.Excludes))
			for j, exID := range o.Excludes {
				ePath := loaderr.Join(oPath, "excludes", j)
				if !validName(exID) {
					return nil, loaderr.Errorf(ePath, "name a valid option id in excludes", "loot: option %q: excludes[%d]: id %q must be non-empty without surrounding spaces", o.ID, j, exID)
				}
				if exID == o.ID {
					return nil, loaderr.Errorf(ePath, "use maxRank: 1 instead of self-exclusion", "loot: option %q: excludes[%d]: option cannot exclude itself", o.ID, j)
				}
				if _, dup := excSeen[exID]; dup {
					return nil, loaderr.Errorf(ePath, "remove the duplicate exclusion", "loot: option %q: excludes[%d]: duplicate exclusion %q", o.ID, j, exID)
				}
				target, ok := cp.byID[exID]
				if !ok {
					return nil, loaderr.Errorf(ePath, "name an option id declared in this pool", "loot: option %q: excludes[%d]: unknown option %q", o.ID, j, exID)
				}
				if _, conflict := reqSeen[exID]; conflict {
					return nil, loaderr.Errorf(ePath, "remove the conflicting option from either requires or excludes", "loot: option %q: excludes[%d]: option %q is also in requires", o.ID, j, exID)
				}
				excSeen[exID] = struct{}{}
				co.excludes[j] = target
			}
		}
	}

	// Pass 3: refuse requirement cycles so every option's prerequisites are reachable.
	if err := cp.checkRequirementCycles(); err != nil {
		return nil, err
	}
	return cp, nil
}

func (cp *compiledPool) checkRequirementCycles() error {
	const (
		unvisited = iota
		visiting
		done
	)
	state := make([]uint8, len(cp.options))
	var visit func(i int, trail []string) error
	visit = func(i int, trail []string) error {
		switch state[i] {
		case done:
			return nil
		case visiting:
			return loaderr.Errorf(loaderr.Path("options", i, "requires"), "remove the cyclic requirement between options", "loot: option requirement cycle: %v -> %s", trail, cp.options[i].id)
		}
		state[i] = visiting
		trail = append(trail, cp.options[i].id)
		for _, req := range cp.options[i].requires {
			if err := visit(req.target, trail); err != nil {
				return err
			}
		}
		state[i] = done
		return nil
	}
	for i := range cp.options {
		if err := visit(i, nil); err != nil {
			return err
		}
	}
	return nil
}

// rarityWeightsAt returns the active rarity weights slice for level, or nil when the pool has no RarityCurve.
func (cp *compiledPool) rarityWeightsAt(level int) []float64 {
	if len(cp.rarityCurve) == 0 {
		return nil
	}
	best := 0
	for i := 1; i < len(cp.rarityCurve); i++ {
		if cp.rarityCurve[i].at <= level {
			best = i
		} else {
			break
		}
	}
	return cp.rarityCurve[best].weights
}
