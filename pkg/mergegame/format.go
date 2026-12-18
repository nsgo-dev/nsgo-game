// Package mergegame is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package mergegame holds the data and rules of a merge game: chains of tiers that two equal items merge up, generators that spend energy and charges to drop weighted items, orders that pay coins and XP for items, and a board of cells with locked regions, sell and undo, which saves to YAML after every move.
//
// The chain, generator, order and board documents are versioned YAML that refuses unknown fields and saves the same bytes for the same value; docs/public/en/formats.md describes each one.
package mergegame

import (
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// FormatVersion is the current merge-chain YAML schema version.
const FormatVersion = 1

// SchemaURL is where the JSON Schema of version 1 merge-chain files is published.
const SchemaURL = "https://nsgo.games/schemas/mergechains.v1.json"

// SchemaComment is the first line Encode writes, which points YAML editors at SchemaURL.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

// Document is a versioned collection of merge chains.
type Document struct {
	// Version is the format version and must be FormatVersion.
	Version int `yaml:"version" schema:"required,const=1"`
	// Chains lists at least one chain, each with a unique ID.
	Chains []Chain `yaml:"chains" schema:"required,minItems=1"`
}

// Chain describes the ordered tiers in one progression path.
type Chain struct {
	// ID is the chain's non-empty identifier without surrounding spaces, unique within the document.
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Tiers lists at least two tiers from lowest to highest, each with an ID unique within the chain.
	Tiers []Tier `yaml:"tiers" schema:"required,minItems=2"`
}

// Tier is one merge progression level and its value.
type Tier struct {
	// ID is the tier's non-empty identifier without surrounding spaces.
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Value is the tier's non-negative sell value.
	Value int `yaml:"value" schema:"required,minimum=0"`
}

// Parse decodes and validates one canonical merge-chain YAML document. Its errors are *loaderr.Error values naming the field at fault.
func Parse(data []byte) (Document, error) {
	var d Document
	if err := decodeYAML(data, &d, "merge chains", fixChains); err != nil {
		return Document{}, err
	}
	if err := d.Validate(); err != nil {
		return Document{}, loaderr.Locate(err, "", data, fixChains)
	}
	return d, nil
}

// fixChains is the fix of a merge-chains error that names none of its own.
const fixChains = "fix the merge chains YAML"

// Validate reports whether d has a supported version and unique valid chains and tiers.
func (d Document) Validate() error {
	if d.Version != FormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", FormatVersion), "mergegame: unsupported version %d, want %d", d.Version, FormatVersion)
	}
	if len(d.Chains) == 0 {
		return loaderr.Errorf("chains", "list at least one chain", "mergegame: at least one chain is required")
	}
	seen := map[string]bool{}
	for ci, c := range d.Chains {
		if !validID(c.ID) {
			return loaderr.Errorf(loaderr.Path("chains", ci, "id"), "write a non-empty id without surrounding spaces", "mergegame: chains[%d].id must be non-empty and trimmed", ci)
		}
		if seen[c.ID] {
			return loaderr.Errorf(loaderr.Path("chains", ci, "id"), "give each chain its own id", "mergegame: duplicate chain %q", c.ID)
		}
		seen[c.ID] = true
		if len(c.Tiers) < 2 {
			return loaderr.Errorf(loaderr.Path("chains", ci, "tiers"), "list at least two tiers", "mergegame: chain %q needs at least two tiers", c.ID)
		}
		tierSeen := map[string]bool{}
		for ti, t := range c.Tiers {
			field := loaderr.Path("chains", ci, "tiers", ti)
			if !validID(t.ID) {
				return loaderr.Errorf(loaderr.Join(field, "id"), "write a non-empty id without surrounding spaces", "mergegame: chain %q tier %d has an invalid id", c.ID, ti)
			}
			if tierSeen[t.ID] {
				return loaderr.Errorf(loaderr.Join(field, "id"), "give each tier of a chain its own id", "mergegame: chain %q repeats tier %q", c.ID, t.ID)
			}
			tierSeen[t.ID] = true
			if t.Value < 0 {
				return loaderr.Errorf(loaderr.Join(field, "value"), "set value to 0 or more", "mergegame: chain %q tier %q has negative value", c.ID, t.ID)
			}
		}
	}
	return nil
}

// Encode validates d and writes its deterministic YAML representation after SchemaComment.
func Encode(d Document) ([]byte, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML(SchemaComment, d)
}

// Next returns the tier immediately after tierID in chainID. It reports false when the tier is the chain's final tier or either ID is unknown.
func (d Document) Next(chainID, tierID string) (Tier, bool) {
	c, i, ok := d.find(chainID, tierID)
	if !ok || i+1 >= len(c.Tiers) {
		return Tier{}, false
	}
	return c.Tiers[i+1], true
}

// Tier returns the tier tierID of chainID. It reports false when either ID is unknown.
func (d Document) Tier(chainID, tierID string) (Tier, bool) {
	c, i, ok := d.find(chainID, tierID)
	if !ok {
		return Tier{}, false
	}
	return c.Tiers[i], true
}

// find returns the chain chainID and the index of its tier tierID.
func (d Document) find(chainID, tierID string) (Chain, int, bool) {
	for _, c := range d.Chains {
		if c.ID != chainID {
			continue
		}
		for i, t := range c.Tiers {
			if t.ID == tierID {
				return c, i, true
			}
		}
		return Chain{}, 0, false
	}
	return Chain{}, 0, false
}

// ChainIDs returns chain IDs in document order.
func (d Document) ChainIDs() []string {
	out := make([]string, len(d.Chains))
	for i, c := range d.Chains {
		out[i] = c.ID
	}
	return out
}

// SortedChainIDs returns a stable alphabetical copy of chain IDs.
func (d Document) SortedChainIDs() []string { out := d.ChainIDs(); slices.Sort(out); return out }
