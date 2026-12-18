package mergegame

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/idle"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// GeneratorsVersion is the current generators YAML schema version.
const GeneratorsVersion = 1

// GeneratorsSchemaURL is where the JSON Schema of version 1 generators files is published.
const GeneratorsSchemaURL = "https://nsgo.games/schemas/mergegenerators.v1.json"

// GeneratorsSchemaComment is the first line EncodeGenerators writes, which points YAML editors at GeneratorsSchemaURL.
const GeneratorsSchemaComment = "# yaml-language-server: $schema=" + GeneratorsSchemaURL

// fixGenerators is the fix of a generators error that names none of its own.
const fixGenerators = "fix the generators YAML"

// Generators is a versioned list of the board items that produce other items when tapped, as a game's data/generators.yaml holds it.
type Generators struct {
	// Version is the format version and must be GeneratorsVersion.
	Version int `yaml:"version" schema:"required,const=1"`
	// Generators lists at least one generator, each for a different item.
	Generators []Generator `yaml:"generators" schema:"required,minItems=1"`
}

// Generator is a board item that, when tapped, spends energy and one of its charges to drop one item picked by weight from its outputs.
type Generator struct {
	// Item is the board item that acts as this generator.
	Item Item `yaml:",inline"`
	// Energy is how much of the player's energy one tap spends, 0 or more.
	Energy int `yaml:"energy" schema:"required,minimum=0"`
	// Charges is how many taps the generator holds when full, at least 1.
	Charges int `yaml:"charges" schema:"required,minimum=1"`
	// Recharge is how long the generator takes to regain one charge, positive and a whole number of seconds; it keeps running while the game is closed.
	Recharge time.Duration `yaml:"recharge" schema:"required"`
	// Outputs lists at least one item the generator may drop, each with a positive weight and a different item.
	Outputs []Output `yaml:"outputs" schema:"required,minItems=1"`
}

// Output is one item a generator may drop and its weight relative to the generator's other outputs.
type Output struct {
	// Item is the dropped item.
	Item Item `yaml:",inline"`
	// Weight is the output's relative chance, at least 1.
	Weight int `yaml:"weight" schema:"required,minimum=1"`
}

// ParseGenerators decodes and validates one canonical generators YAML document. Its errors are *loaderr.Error values naming the field at fault. It does not check that the items exist; see [Generators.Check].
func ParseGenerators(data []byte) (Generators, error) {
	var g Generators
	if err := decodeYAML(data, &g, "generators", fixGenerators); err != nil {
		return Generators{}, err
	}
	if err := g.Validate(); err != nil {
		return Generators{}, loaderr.Locate(err, "", data, fixGenerators)
	}
	return g, nil
}

// EncodeGenerators validates g and writes its deterministic YAML representation after GeneratorsSchemaComment.
func EncodeGenerators(g Generators) ([]byte, error) {
	if err := g.Validate(); err != nil {
		return nil, err
	}
	return encodeYAML(GeneratorsSchemaComment, g)
}

// Validate reports whether g has a supported version and well-formed generators, each for a different item.
func (g Generators) Validate() error {
	if g.Version != GeneratorsVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", GeneratorsVersion), "mergegame: unsupported generators version %d, want %d", g.Version, GeneratorsVersion)
	}
	if len(g.Generators) == 0 {
		return loaderr.Errorf("generators", "list at least one generator", "mergegame: at least one generator is required")
	}
	seen := map[Item]bool{}
	for i, gen := range g.Generators {
		field := loaderr.Path("generators", i)
		if err := gen.Item.validate(field); err != nil {
			return err
		}
		if seen[gen.Item] {
			return loaderr.Errorf(loaderr.Join(field, "tier"), "list each generator item once", "mergegame: generator %s is listed twice", gen.Item)
		}
		seen[gen.Item] = true
		if gen.Energy < 0 {
			return loaderr.Errorf(loaderr.Join(field, "energy"), "set energy to 0 or more", "mergegame: generator %s has negative energy %d", gen.Item, gen.Energy)
		}
		if gen.Charges < 1 {
			return loaderr.Errorf(loaderr.Join(field, "charges"), "set charges to 1 or more", "mergegame: generator %s needs at least one charge", gen.Item)
		}
		if gen.Recharge <= 0 || gen.Recharge%time.Second != 0 {
			return loaderr.Errorf(loaderr.Join(field, "recharge"), "write a positive whole number of seconds, such as 2m0s", "mergegame: generator %s has recharge %s", gen.Item, gen.Recharge)
		}
		if len(gen.Outputs) == 0 {
			return loaderr.Errorf(loaderr.Join(field, "outputs"), "list at least one output", "mergegame: generator %s has no outputs", gen.Item)
		}
		outSeen := map[Item]bool{}
		for oi, out := range gen.Outputs {
			of := loaderr.Join(field, "outputs", oi)
			if err := out.Item.validate(of); err != nil {
				return err
			}
			if outSeen[out.Item] {
				return loaderr.Errorf(loaderr.Join(of, "tier"), "list each output item once and raise its weight instead", "mergegame: generator %s lists output %s twice", gen.Item, out.Item)
			}
			outSeen[out.Item] = true
			if out.Weight < 1 {
				return loaderr.Errorf(loaderr.Join(of, "weight"), "set weight to 1 or more", "mergegame: generator %s output %s has weight %d", gen.Item, out.Item, out.Weight)
			}
		}
	}
	return nil
}

// Check reports the first generator or output of g whose item is not a tier of chains, as a *loaderr.Error naming its field.
func (g Generators) Check(chains Document) error {
	for i, gen := range g.Generators {
		field := loaderr.Path("generators", i)
		if err := gen.Item.check(chains, field); err != nil {
			return err
		}
		for oi, out := range gen.Outputs {
			if err := out.Item.check(chains, loaderr.Join(field, "outputs", oi)); err != nil {
				return err
			}
		}
	}
	return nil
}

// Generator returns the generator whose item is it. It reports false when it is not a generator.
func (g Generators) Generator(it Item) (Generator, bool) {
	for _, gen := range g.Generators {
		if gen.Item == it {
			return gen, true
		}
	}
	return Generator{}, false
}

// Meter returns a full charge meter for gen, which holds Charges taps and regains one every Recharge, also while the game is closed. Persist it with [idle.Meter.State].
func (gen Generator) Meter() idle.Meter {
	return idle.Meter{Max: gen.Charges, Interval: gen.Recharge, ValueNow: gen.Charges}
}
