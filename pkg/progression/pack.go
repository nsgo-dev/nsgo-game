// Package progression is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package progression provides deterministic level-pack unlock rules.
package progression

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// FormatVersion is the current level-pack YAML schema version.
const FormatVersion = 1

// Pack is a versioned collection of level unlock records.
type Pack struct {
	Version int     `yaml:"version"`
	Levels  []Level `yaml:"levels"`
}

// Level describes a level's star target and unlock threshold.
type Level struct {
	ID       string `yaml:"id"`
	Stars    int    `yaml:"stars"`
	UnlockAt int    `yaml:"unlockAt,omitempty"`
}

const fixPack = "fix the level-pack YAML: version 1 and at least one level with a unique id and 1 to 3 stars"

// Parse decodes and validates one level-pack YAML document. It refuses unknown fields and a second YAML document, and returns a *loaderr.Error.
func Parse(data []byte) (Pack, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var p Pack
	if err := dec.Decode(&p); err != nil {
		return Pack{}, loaderr.Locate(fmt.Errorf("progression: decode: %w", err), "", data, fixPack)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			err = loaderr.Errorf("", "keep one YAML document in the level-pack file; remove the trailing --- document", "progression: unexpected trailing YAML document")
		}
		return Pack{}, loaderr.Locate(err, "", data, fixPack)
	}
	if err := p.Validate(); err != nil {
		return Pack{}, loaderr.Locate(err, "", data, fixPack)
	}
	return p, nil
}

// Validate reports a version other than FormatVersion, an empty pack, an empty, padded or repeated level ID, stars outside 1 to 3 and a negative unlockAt, as a *loaderr.Error naming the field.
func (p Pack) Validate() error {
	if p.Version != FormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", FormatVersion), "progression: unsupported version %d", p.Version)
	}
	if len(p.Levels) == 0 {
		return loaderr.Errorf("levels", "list at least one level", "progression: level pack is empty")
	}
	seen := map[string]bool{}
	for i, l := range p.Levels {
		path := fmt.Sprintf("levels[%d]", i)
		switch {
		case l.ID == "" || strings.TrimSpace(l.ID) != l.ID:
			return loaderr.Errorf(path+".id", "give the level a non-empty id without surrounding spaces", "progression: level %d has an empty or padded id %q", i, l.ID)
		case seen[l.ID]:
			return loaderr.Errorf(path+".id", "give each level a unique id", "progression: duplicate level id %q", l.ID)
		case l.Stars < 1 || l.Stars > 3:
			return loaderr.Errorf(path+".stars", "set stars to 1, 2 or 3", "progression: level %q stars %d must be 1..3", l.ID, l.Stars)
		case l.UnlockAt < 0:
			return loaderr.Errorf(path+".unlockAt", "set unlockAt to the stars needed, 0 or more", "progression: level %q unlockAt %d is negative", l.ID, l.UnlockAt)
		}
		seen[l.ID] = true
	}
	return nil
}

// Encode validates p and writes its deterministic YAML representation.
func Encode(p Pack) ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(p); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Unlocked reports whether the level id is available to a player who has collected stars stars in total: whether stars reaches its unlockAt. An unknown id is never unlocked.
func (p Pack) Unlocked(id string, stars int) bool {
	for _, l := range p.Levels {
		if l.ID == id {
			return stars >= l.UnlockAt
		}
	}
	return false
}
