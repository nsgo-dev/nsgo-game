package deck

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// CardSetFormatVersion is the version of the card-set YAML schema.
const CardSetFormatVersion = 1

// CardSetSchemaURL is where the JSON Schema of version 1 card-set files is published.
const CardSetSchemaURL = "https://nsgo.games/schemas/cardset.v1.json"

// CardSetSchemaComment is the first line [EncodeCardSet] writes so YAML language servers validate and complete card-set files automatically.
const CardSetSchemaComment = "# yaml-language-server: $schema=" + CardSetSchemaURL

// CardSet is a versioned collection of card definitions.
type CardSet struct {
	// Version is the card-set format version; only 1 is supported.
	Version int `yaml:"version"`
	// Cards are the card definitions, each with an id unique in the set.
	Cards []Definition `yaml:"cards"`
}

// Definition describes a card independently of a running deck.
type Definition struct {
	// ID identifies the card, unique within the set; upgrade and the game's decks name cards by it.
	ID string `yaml:"id"`
	// Name is the card's display name or the localization key of it, such as card.strike.
	Name string `yaml:"name"`
	// Cost is the energy Deck.Play pays for the card once energy is on; 0 or more.
	Cost int `yaml:"cost"`
	// Type is the game's card type, such as attack, skill or power.
	Type string `yaml:"type"`
	// Rarity is the game's rarity tier, such as common, uncommon or rare.
	Rarity string `yaml:"rarity"`
	// Target is who the card's effects aim at: self, one_enemy, all_enemies or random; empty leaves it to the game.
	Target string `yaml:"target"`
	// Keywords are the card's keywords, such as exhaust, retain or ethereal.
	Keywords []string `yaml:"keywords,omitempty"`
	// Upgrade is the id of the card in the same set this card becomes when upgraded.
	Upgrade string `yaml:"upgrade,omitempty"`
	// Effects are the operations playing the card performs, in order.
	Effects []Effect `yaml:"effects,omitempty"`
	// Art is the card's image: a slash-separated path relative to the card set's directory, such as art/strike.png, which LoadCardSetFS checks exists. Deck's rules ignore it.
	Art string `yaml:"art,omitempty"`
	// Text is the card's rules text or the localization key of it, such as "Deal {amount} damage." or card.strike.text. Its {name} placeholders name the card's effect arguments as TextArgs lists them, so an upgrade that changes an amount keeps its text in step. Deck's rules ignore it.
	Text string `yaml:"text,omitempty"`
	// Flavor is the card's flavour text or the localization key of it. Deck's rules ignore it.
	Flavor string `yaml:"flavor,omitempty"`
	// Attrs are game-defined attributes, such as faction, set or artist, for the game and its tools to read. Deck's rules ignore them.
	Attrs map[string]string `yaml:"attrs,omitempty"`
}

// Effect is a registered card operation and its named arguments.
type Effect struct {
	// Op is the operation: damage, block, draw or apply.
	Op string `yaml:"op"`
	// Args are the operation's named arguments, such as amount, which the game's handler reads.
	Args map[string]any `yaml:"args,omitempty"`
}

var (
	targets    = []string{"self", "one_enemy", "all_enemies", "random"}
	operations = []string{"damage", "block", "draw", "apply"}
)

// Targets returns the values Definition.Target accepts besides empty.
func Targets() []string { return slices.Clone(targets) }

// Operations returns the effect operations a card set may name.
func Operations() []string { return slices.Clone(operations) }

// ParseCardSet decodes and validates one card-set YAML document. Unknown fields, operations, versions and trailing documents are refused. It does not look for art files, having no file system to find them in; LoadCardSetFS does.
func ParseCardSet(data []byte) (*CardSet, error) {
	set, err := parseCardSet(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixCardSetDoc)
	}
	return set, nil
}

// LoadCardSetFS reads the card set at name from fsys, parses it with ParseCardSet and checks that the art of every card is a file in fsys, resolving it against the directory of name. Its errors are *loaderr.Error values that name the file and, for a problem in it, the line.
func LoadCardSetFS(fsys fs.FS, name string) (*CardSet, error) {
	if fsys == nil {
		return nil, errors.New("cards/deck: nil fs.FS")
	}
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, loaderr.Locate(err, name, nil, "check that the card set exists at this path")
	}
	set, err := parseCardSet(data)
	if err == nil {
		err = set.checkArt(fsys, path.Dir(name))
	}
	if err != nil {
		return nil, loaderr.Locate(err, name, data, fixCardSetDoc)
	}
	return set, nil
}

// fixCardSetDoc is the fix a load error suggests when the error names none of its own.
const fixCardSetDoc = "correct the card set to match its version 1 schema in https://nsgo.games/docs/formats/"

func parseCardSet(data []byte) (*CardSet, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixCardSetDoc, "cards/deck: empty card-set document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var set CardSet
	if err := dec.Decode(&set); err != nil {
		return nil, fmt.Errorf("cards/deck: decode card set: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the card-set file; remove the trailing --- document", "cards/deck: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("cards/deck: decode trailing document: %w", err)
	}
	if err := set.Validate(); err != nil {
		return nil, err
	}
	yamlzero.Normalize(&set)
	return &set, nil
}

// EncodeCardSet validates and writes a card-set in deterministic YAML, with a yaml-language-server schema comment on the first line.
func EncodeCardSet(set *CardSet) ([]byte, error) {
	if set == nil {
		return nil, errors.New("cards/deck: nil card set")
	}
	if err := set.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(CardSetSchemaComment)
	buf.WriteByte('\n')
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(*set)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("cards/deck: encode card set: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("cards/deck: encode card set: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate checks schema values, registered operations, that every upgrade names a card in the set, that every art path is relative and clean, that every placeholder of a text names an effect argument, and that no attribute name is empty. It does not look for the art files; LoadCardSetFS does.
func (set *CardSet) Validate() error {
	if set.Version != CardSetFormatVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", CardSetFormatVersion), "cards/deck: unsupported card-set version %d", set.Version)
	}
	seen := make(map[string]bool, len(set.Cards))
	for i := range set.Cards {
		card := &set.Cards[i]
		path := fmt.Sprintf("cards[%d]", i)
		if card.ID == "" || seen[card.ID] {
			return loaderr.Errorf(path+".id", "give every card a unique non-empty id", "cards/deck: invalid card id %q", card.ID)
		}
		seen[card.ID] = true
		if card.Cost < 0 {
			return loaderr.Errorf(path+".cost", "set a non-negative cost", "cards/deck: card %q has negative cost", card.ID)
		}
		if card.Target != "" && !slices.Contains(targets, card.Target) {
			return loaderr.Errorf(path+".target", "use self, one_enemy, all_enemies or random", "cards/deck: card %q has unknown target %q", card.ID, card.Target)
		}
		for ei, effect := range card.Effects {
			if !slices.Contains(operations, effect.Op) {
				return loaderr.Errorf(fmt.Sprintf("%s.effects[%d].op", path, ei), "use damage, block, draw or apply", "cards/deck: card %q uses unknown operation %q", card.ID, effect.Op)
			}
		}
		if err := card.validatePresentation(path); err != nil {
			return err
		}
	}
	for i := range set.Cards {
		card := &set.Cards[i]
		if card.Upgrade != "" && !seen[card.Upgrade] {
			return loaderr.Errorf(fmt.Sprintf("cards[%d].upgrade", i), "name the id of a card in this set", "cards/deck: card %q upgrades to unknown card %q", card.ID, card.Upgrade)
		}
	}
	return nil
}
