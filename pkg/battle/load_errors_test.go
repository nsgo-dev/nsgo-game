package battle_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/battle"
)

func TestParseRulesLoadErrors(t *testing.T) {
	cases := []struct {
		name  string
		data  string
		field string
	}{
		{"wrong version", "version: 2\n", "version"},
		{"invalid turnMode", "version: 1\nturnMode: realtime\n", "turnMode"},
		{"criticalChance over 1", "version: 1\ncriticalChance: 1.5\n", "criticalChance"},
		{"negative escapeChance", "version: 1\nescapeChance: -0.2\n", "escapeChance"},
		{"invalid hitFormula", "version: 1\nhitFormula: \"a.attack +\"\n", "hitFormula"},
		{"invalid escapeFormula", "version: 1\nescapeFormula: \"party.agility /\"\n", "escapeFormula"},
		{"negative element multiplier", "version: 1\nelementChart:\n  fire:\n    ice: -1\n", "elementChart.fire.ice"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.data)
			_, err := battle.ParseRules(data)
			loaderrtest.ExpectField(t, err, "", data, tc.field)
		})
	}

	t.Run("unknown field", func(t *testing.T) {
		_, err := battle.ParseRules([]byte("version: 1\nbogus: true\n"))
		loaderrtest.Expect(t, err, "", 2)
	})

	t.Run("trailing document", func(t *testing.T) {
		_, err := battle.ParseRules([]byte("version: 1\n---\nversion: 1\n"))
		loaderrtest.Expect(t, err, "", 2)
	})
}

func TestParseStatesLoadErrors(t *testing.T) {
	cases := []struct {
		name  string
		data  string
		field string
	}{
		{"wrong version", "version: 2\n", "version"},
		{"empty id", "version: 1\nstates:\n  - id: \"\"\n", "states[0].id"},
		{"duplicate id", "version: 1\nstates:\n  - id: poison\n  - id: poison\n", "states[1].id"},
		{"invalid restriction", "version: 1\nstates:\n  - id: stun\n    restriction: freeze\n", "states[0].restriction"},
		{"negative turns", "version: 1\nstates:\n  - id: stun\n    turns: -1\n", "states[0].turns"},
		{"out of range hpRatioTick", "version: 1\nstates:\n  - id: poison\n    hpRatioTick: -1.5\n", "states[0].hpRatioTick"},
		{"out of range removeOnDamageChance", "version: 1\nstates:\n  - id: sleep\n    removeOnDamageChance: 1.5\n", "states[0].removeOnDamageChance"},
		{"invalid modifier op", "version: 1\nstates:\n  - id: rage\n    modifiers:\n      - stat: attack\n        op: divide\n        value: 2\n", "states[0].modifiers[0].op"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.data)
			_, err := battle.ParseStates(data)
			loaderrtest.ExpectField(t, err, "", data, tc.field)
		})
	}

	t.Run("unknown field", func(t *testing.T) {
		_, err := battle.ParseStates([]byte("version: 1\nstates:\n  - id: poison\n    color: green\n"))
		loaderrtest.Expect(t, err, "", 4)
	})

	t.Run("trailing document", func(t *testing.T) {
		_, err := battle.ParseStates([]byte("version: 1\n---\nversion: 1\n"))
		loaderrtest.Expect(t, err, "", 2)
	})
}
