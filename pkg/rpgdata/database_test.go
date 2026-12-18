package rpgdata_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
)

func TestKingdomFullFeaturesAndLookups(t *testing.T) {
	raw, err := os.ReadFile("testdata/kingdom.yaml")
	if err != nil {
		t.Fatal(err)
	}
	db, err := rpgdata.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if db.Actor("alaric") == nil || db.Skill("whirlwind") == nil || db.Troop("ambush") == nil {
		t.Fatalf("missing expected lookups on kingdom database")
	}
	if db.Actor("missing") != nil || db.Skill("missing") != nil || db.Troop("missing") != nil {
		t.Fatal("missing lookup returned non-nil")
	}
	var nilDB *rpgdata.Database
	if nilDB.Actor("alaric") != nil || nilDB.Skill("slash") != nil || nilDB.Troop("ambush") != nil {
		t.Fatal("nil database lookup returned non-nil")
	}

	// Verify skill scope parsing.
	kind, count, ok := db.Skill("whirlwind").ParseScope()
	if !ok || kind != rpgdata.ScopeRandomEnemies || count != 3 {
		t.Fatalf("whirlwind ParseScope = (%q, %d, %v), want (%q, 3, true)", kind, count, ok, rpgdata.ScopeRandomEnemies)
	}
	if costs := db.Skill("whirlwind").EffectiveCosts(); len(costs) != 2 || costs[0].Resource != "mp" || costs[1].Amount != 20 {
		t.Fatalf("whirlwind EffectiveCosts = %+v", costs)
	}

	// Verify class experience and stat curves at sample levels.
	knight := db.Class("knight")
	for _, tc := range []struct {
		level int
		xp    int
		hp    int
		atk   int
		def   int
	}{
		{1, 50, 30, 6, 5},
		{2, 200, 38, 8, 7},
		{3, 450, 47, 10, 8},
		{5, 1250, 47, 14, 11},
		{20, 0, 47, 44, 34},
	} {
		if got := knight.ExperienceForNext(tc.level); got != tc.xp {
			t.Errorf("knight.ExperienceForNext(%d) = %d, want %d", tc.level, got, tc.xp)
		}
		if got := knight.StatAt("hp", tc.level); got != tc.hp {
			t.Errorf("knight.StatAt(hp, %d) = %d, want %d", tc.level, got, tc.hp)
		}
		if got := knight.StatAt("attack", tc.level); got != tc.atk {
			t.Errorf("knight.StatAt(attack, %d) = %d, want %d", tc.level, got, tc.atk)
		}
		if got := knight.StatAt("defense", tc.level); got != tc.def {
			t.Errorf("knight.StatAt(defense, %d) = %d, want %d", tc.level, got, tc.def)
		}
	}
	if got := knight.TotalExperienceFor(4); got != 50+200+450 {
		t.Errorf("knight.TotalExperienceFor(4) = %d, want %d", got, 700)
	}

	mage := db.Class("mage")
	for _, tc := range []struct {
		level, xp, hp, mp int
	}{
		{1, 50, 18, 20},
		{2, 120, 22, 25},
		{3, 220, 26, 30},
		{4, 220, 30, 35}, // past end of ExpCurve.Table repeats last entry
	} {
		if got := mage.ExperienceForNext(tc.level); got != tc.xp {
			t.Errorf("mage.ExperienceForNext(%d) = %d, want %d", tc.level, got, tc.xp)
		}
		if got := mage.StatAt("hp", tc.level); got != tc.hp {
			t.Errorf("mage.StatAt(hp, %d) = %d, want %d", tc.level, got, tc.hp)
		}
		if got := mage.StatAt("mp", tc.level); got != tc.mp {
			t.Errorf("mage.StatAt(mp, %d) = %d, want %d", tc.level, got, tc.mp)
		}
	}

	// Verify enemy Stat helper and ActionCondition.Matches.
	goblin := db.Enemy("goblin")
	if goblin.Stat("hp") != 22 || goblin.Stat("attack") != 7 || goblin.Stat("agility") != 6 || goblin.Stat("missing") != 0 {
		t.Fatalf("goblin.Stat unexpected: hp=%d atk=%d agi=%d", goblin.Stat("hp"), goblin.Stat("attack"), goblin.Stat("agility"))
	}
	if !goblin.Actions[0].Condition.Matches(1, 1.0, nil) {
		t.Fatal("always condition should match")
	}
	if goblin.Actions[1].Condition.Matches(1, 0.5, nil) || !goblin.Actions[1].Condition.Matches(1, 0.35, nil) {
		t.Fatal("hp_ratio condition mismatch")
	}
	if goblin.Actions[2].Condition.Matches(2, 1.0, nil) || !goblin.Actions[2].Condition.Matches(3, 1.0, nil) || !goblin.Actions[2].Condition.Matches(6, 1.0, nil) {
		t.Fatal("turn condition mismatch")
	}
	hasShocked := func(s string) bool { return s == "shocked" }
	if !goblin.Actions[3].Condition.Matches(1, 1.0, hasShocked) || goblin.Actions[3].Condition.Matches(1, 1.0, func(string) bool { return false }) {
		t.Fatal("state condition mismatch")
	}
}

func TestSkillEvalFormula(t *testing.T) {
	a, err := stats.NewSheet(
		stats.Def{Name: "attack", Base: 14},
		stats.Def{Name: "magic", Base: 18},
	)
	if err != nil {
		t.Fatal(err)
	}
	b, err := stats.NewSheet(
		stats.Def{Name: "defense", Base: 6},
	)
	if err != nil {
		t.Fatal(err)
	}
	sk := rpgdata.Skill{ID: "slash", Name: "Slash", Scope: rpgdata.ScopeOneEnemy, Formula: "a.attack * 2 - b.defense"}
	got, err := sk.EvalFormula(a, b)
	if err != nil || got != 22 {
		t.Fatalf("EvalFormula = %v, %v; want 22", got, err)
	}
	gotMap, err := rpgdata.EvalFormulaMap("max(1, floor(a.magic * 1.5 - b.defense))", map[string]float64{"magic": 11}, map[string]float64{"defense": 5})
	if err != nil || gotMap != 11 {
		t.Fatalf("EvalFormulaMap = %v, %v; want 11", gotMap, err)
	}
	if _, err := rpgdata.EvalFormulaMap("a.attack > b.defense", map[string]float64{"attack": 5}, map[string]float64{"defense": 3}); err == nil {
		t.Fatal("expected bool formula to fail")
	}
}

func TestCategoryFilesDirAndFSRoundTrip(t *testing.T) {
	raw, err := os.ReadFile("testdata/kingdom.yaml")
	if err != nil {
		t.Fatal(err)
	}
	db, err := rpgdata.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	if err := rpgdata.SaveDir(dir, db); err != nil {
		t.Fatalf("SaveDir: %v", err)
	}
	for _, name := range []string{
		rpgdata.ClassesFileName,
		rpgdata.ActorsFileName,
		rpgdata.SkillsFileName,
		rpgdata.EnemiesFileName,
		rpgdata.TroopsFileName,
	} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("expected %s: %v", name, err)
		}
	}

	loaded, err := rpgdata.LoadDir(dir)
	if err != nil {
		t.Fatalf("LoadDir: %v", err)
	}
	encodedA, err := rpgdata.Encode(db)
	if err != nil {
		t.Fatal(err)
	}
	encodedB, err := rpgdata.Encode(loaded)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encodedA, encodedB) {
		t.Fatalf("LoadDir round-trip differed:\n%s\nwant:\n%s", encodedB, encodedA)
	}

	// Verify SaveDir is byte-for-byte deterministic when re-saved.
	dir2 := t.TempDir()
	if err := rpgdata.SaveDir(dir2, loaded); err != nil {
		t.Fatalf("second SaveDir: %v", err)
	}
	for _, name := range []string{
		rpgdata.ClassesFileName,
		rpgdata.ActorsFileName,
		rpgdata.SkillsFileName,
		rpgdata.EnemiesFileName,
		rpgdata.TroopsFileName,
	} {
		b1, _ := os.ReadFile(filepath.Join(dir, name))
		b2, _ := os.ReadFile(filepath.Join(dir2, name))
		if !bytes.Equal(b1, b2) {
			t.Errorf("%s not deterministic across SaveDir", name)
		}
	}

	// Verify LoadFS works on an in-memory fs.FS.
	loadedFS, err := rpgdata.LoadFS(os.DirFS(dir), ".")
	if err != nil {
		t.Fatalf("LoadFS: %v", err)
	}
	encodedFS, err := rpgdata.Encode(loadedFS)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encodedA, encodedFS) {
		t.Fatal("LoadFS round-trip differed")
	}
}

func TestLoadDirBrokenReferencesReportFileAndPath(t *testing.T) {
	baseFS := func() fstest.MapFS {
		return fstest.MapFS{
			"rpg/skills.yaml":  {Data: []byte("version: 1\nskills:\n  - id: slash\n    name: Slash\n    scope: one_enemy\n")},
			"rpg/classes.yaml": {Data: []byte("version: 1\nclasses:\n  - id: knight\n    name: Knight\n    skills:\n      - id: slash\n        level: 1\n    traits:\n      - iron_will\n")},
			"rpg/actors.yaml":  {Data: []byte("version: 1\nactors:\n  - id: alaric\n    name: Alaric\n    class: knight\n    equipment:\n      weapon: broadsword\n")},
			"rpg/enemies.yaml": {Data: []byte("version: 1\nenemies:\n  - id: goblin\n    name: Goblin\n    hp: 15\n    drops: goblin_pouch\n    actions:\n      - skill: slash\n        weight: 5\n")},
			"rpg/troops.yaml":  {Data: []byte("version: 1\ntroops:\n  - id: ambush\n    members:\n      - enemy: goblin\n        x: 0\n        y: 0\n")},
		}
	}

	// Build matching external catalogs.
	sf, err := stats.Parse([]byte("version: 1\nstats:\n  - name: attack\n    base: 5\neffects:\n  - name: iron_will\n    modifiers:\n      - stat: attack\n        op: add\n        value: 2\n"))
	if err != nil {
		t.Fatal(err)
	}
	items, err := inventory.Parse([]byte("version: 1\nitems:\n  - id: broadsword\n    name: Broadsword\n    equip: weapon\n  - id: potion\n    name: Potion\n"))
	if err != nil {
		t.Fatal(err)
	}
	lootDoc, err := loot.Parse([]byte("version: 1\ntables:\n  - name: goblin_pouch\n    entries:\n      - item: potion\n        weight: 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	lootLib, err := loot.New(lootDoc)
	if err != nil {
		t.Fatal(err)
	}
	goodRefs := rpgdata.ExternalRefs{
		Stats:      sf,
		Items:      items,
		EquipSlots: []inventory.EquipSlot{{Name: "weapon", Kind: "weapon"}},
		Loot:       lootLib,
	}

	if _, err := rpgdata.LoadFSWithRefs(baseFS(), "rpg", goodRefs); err != nil {
		t.Fatalf("valid LoadFSWithRefs failed: %v", err)
	}

	cases := []struct {
		name      string
		mutate    func(fstest.MapFS)
		wantFile  string
		wantField string
	}{
		{
			name: "class unknown skill",
			mutate: func(m fstest.MapFS) {
				m["rpg/classes.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nclasses:\n  - id: knight\n    skills:\n      - id: fireball\n        level: 1\n")}
			},
			wantFile:  "rpg/classes.yaml",
			wantField: "classes[0].skills[0].id",
		},
		{
			name: "actor unknown class",
			mutate: func(m fstest.MapFS) {
				m["rpg/actors.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nactors:\n  - id: alaric\n    name: Alaric\n    class: paladin\n")}
			},
			wantFile:  "rpg/actors.yaml",
			wantField: "actors[0].class",
		},
		{
			name: "enemy unknown action skill",
			mutate: func(m fstest.MapFS) {
				m["rpg/enemies.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nenemies:\n  - id: goblin\n    name: Goblin\n    hp: 15\n    actions:\n      - skill: meteor\n        weight: 5\n")}
			},
			wantFile:  "rpg/enemies.yaml",
			wantField: "enemies[0].actions[0].skill",
		},
		{
			name: "troop unknown enemy",
			mutate: func(m fstest.MapFS) {
				m["rpg/troops.yaml"] = &fstest.MapFile{Data: []byte("version: 1\ntroops:\n  - id: ambush\n    members:\n      - enemy: dragon\n        x: 0\n        y: 0\n")}
			},
			wantFile:  "rpg/troops.yaml",
			wantField: "troops[0].members[0].enemy",
		},
		{
			name: "class unknown stats trait",
			mutate: func(m fstest.MapFS) {
				m["rpg/classes.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nclasses:\n  - id: knight\n    traits:\n      - missing_trait\n")}
			},
			wantFile:  "rpg/classes.yaml",
			wantField: "classes[0].traits[0]",
		},
		{
			name: "actor unknown equipment item",
			mutate: func(m fstest.MapFS) {
				m["rpg/actors.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nactors:\n  - id: alaric\n    name: Alaric\n    class: knight\n    equipment:\n      weapon: excalibur\n")}
			},
			wantFile:  "rpg/actors.yaml",
			wantField: "actors[0].equipment.weapon",
		},
		{
			name: "actor non-equippable item",
			mutate: func(m fstest.MapFS) {
				m["rpg/actors.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nactors:\n  - id: alaric\n    name: Alaric\n    class: knight\n    equipment:\n      weapon: potion\n")}
			},
			wantFile:  "rpg/actors.yaml",
			wantField: "actors[0].equipment.weapon",
		},
		{
			name: "enemy unknown loot drops",
			mutate: func(m fstest.MapFS) {
				m["rpg/enemies.yaml"] = &fstest.MapFile{Data: []byte("version: 1\nenemies:\n  - id: goblin\n    name: Goblin\n    hp: 15\n    drops: missing_table\n")}
			},
			wantFile:  "rpg/enemies.yaml",
			wantField: "enemies[0].drops",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fsys := baseFS()
			tc.mutate(fsys)
			_, err := rpgdata.LoadFSWithRefs(fsys, "rpg", goodRefs)
			if err == nil {
				t.Fatalf("expected error, got nil")
			}
			var le *loaderr.Error
			if !errors.As(err, &le) {
				t.Fatalf("error %T is not *loaderr.Error: %v", err, err)
			}
			if le.File != tc.wantFile {
				t.Errorf("File = %q, want %q (err: %v)", le.File, tc.wantFile, err)
			}
			if le.Field != tc.wantField {
				t.Errorf("Field = %q, want %q (err: %v)", le.Field, tc.wantField, err)
			}
			if le.Line < 1 {
				t.Errorf("Line = %d, want >= 1 (err: %v)", le.Line, err)
			}
		})
	}
}

func TestProgressionWithSheetEventsTraitsAndSnapshot(t *testing.T) {
	raw, err := os.ReadFile("testdata/kingdom.yaml")
	if err != nil {
		t.Fatal(err)
	}
	db, err := rpgdata.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}

	sf, err := stats.Parse([]byte(`version: 1
stats:
  - name: hp
    base: 10
  - name: attack
    base: 1
  - name: defense
    base: 1
effects:
  - name: iron_will
    modifiers:
      - stat: defense
        op: add
        value: 3
`))
	if err != nil {
		t.Fatal(err)
	}
	sheet, err := sf.NewSheet()
	if err != nil {
		t.Fatal(err)
	}

	prog, err := rpgdata.NewActorProgression(db, "alaric")
	if err != nil {
		t.Fatalf("NewActorProgression: %v", err)
	}
	if prog.Level != 1 || prog.MaxLevel != 15 {
		t.Fatalf("initial prog = %+v", prog)
	}
	if err := prog.ApplyToSheet(sheet); err != nil {
		t.Fatalf("ApplyToSheet: %v", err)
	}
	if err := prog.ApplyTraits(sheet, sf, ""); err != nil {
		t.Fatalf("ApplyTraits: %v", err)
	}
	// Level 1 knight: hp=30, attack=6, defense=floor(4+1.5)=5 + 3 from iron_will = 8.
	if sheet.Value("hp") != 30 || sheet.Value("attack") != 6 || sheet.Value("defense") != 8 {
		t.Fatalf("level 1 stats = hp:%v atk:%v def:%v, want 30/6/8", sheet.Value("hp"), sheet.Value("attack"), sheet.Value("defense"))
	}

	// Knight ExpCurve.Formula = level * level * 50:
	// 1->2 needs 50, 2->3 needs 200, 3->4 needs 450. Adding 300 reaches level 3 with 50 leftover.
	var changed []string
	sheet.OnChange = func(c stats.Change) {
		changed = append(changed, c.Stat)
	}
	events, err := prog.GainExperience(300, sheet)
	if err != nil {
		t.Fatalf("GainExperience: %v", err)
	}
	if len(events) != 2 {
		t.Fatalf("got %d events, want 2: %+v", len(events), events)
	}
	if events[0].FromLevel != 1 || events[0].Level != 2 || len(events[0].SkillsLearned) != 0 {
		t.Fatalf("event[0] = %+v", events[0])
	}
	if events[1].FromLevel != 2 || events[1].Level != 3 || !slices.Equal(events[1].SkillsLearned, []string{"whirlwind"}) {
		t.Fatalf("event[1] = %+v", events[1])
	}
	if prog.Level != 3 || prog.Experience != 50 || prog.NeedForNext() != 450 {
		t.Fatalf("prog after 300 xp = level:%d xp:%d need:%d", prog.Level, prog.Experience, prog.NeedForNext())
	}
	if !slices.Equal(prog.SkillsLearned(), []string{"slash", "whirlwind"}) {
		t.Fatalf("SkillsLearned = %v", prog.SkillsLearned())
	}
	// Level 3 knight: hp=47, attack=10, defense=floor(4+4.5)=8 (+3 trait = 11).
	if sheet.Value("hp") != 47 || sheet.Value("attack") != 10 || sheet.Value("defense") != 11 {
		t.Fatalf("level 3 stats = hp:%v atk:%v def:%v, want 47/10/11", sheet.Value("hp"), sheet.Value("attack"), sheet.Value("defense"))
	}
	if len(changed) != 3 {
		t.Fatalf("expected 3 stat changes on sheet, got %v", changed)
	}

	// Snapshot / JSON round-trip / RestoreAndApply.
	snap := prog.Snapshot()
	data, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var decoded rpgdata.ProgressionSnapshot
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}

	// Advance further, then restore back to level 3.
	if _, err := prog.GainExperience(2000, sheet); err != nil {
		t.Fatal(err)
	}
	if prog.Level <= 3 {
		t.Fatalf("expected level > 3, got %d", prog.Level)
	}
	if err := prog.RestoreAndApply(decoded, sheet); err != nil {
		t.Fatalf("RestoreAndApply: %v", err)
	}
	if prog.Level != 3 || prog.Experience != 50 {
		t.Fatalf("after restore: level=%d xp=%d", prog.Level, prog.Experience)
	}
	if sheet.Value("hp") != 47 || sheet.Value("attack") != 10 || sheet.Value("defense") != 11 {
		t.Fatalf("after restore stats = hp:%v atk:%v def:%v, want 47/10/11", sheet.Value("hp"), sheet.Value("attack"), sheet.Value("defense"))
	}

	// Invalid snapshots leave progression unchanged.
	badSnaps := []rpgdata.ProgressionSnapshot{
		{ClassID: "knight", Level: 0, Experience: 0},
		{ClassID: "knight", Level: 2, Experience: -5},
		{ClassID: "knight", Level: 16, Experience: 0}, // exceeds actor MaxLevel 15
		{ClassID: "mage", Level: 2, Experience: 0},    // class mismatch
	}
	for _, bad := range badSnaps {
		if err := prog.Restore(bad); !errors.Is(err, rpgdata.ErrInvalidSnapshot) {
			t.Errorf("Restore(%+v) = %v, want ErrInvalidSnapshot", bad, err)
		}
		if prog.Level != 3 || prog.Experience != 50 {
			t.Fatalf("invalid Restore mutated progression: %+v", prog)
		}
	}
}

func TestValidationRefusesInvalidNewFields(t *testing.T) {
	cases := []struct {
		name  string
		yaml  string
		field string
	}{
		{
			name:  "both levelXP and expCurve",
			yaml:  "version: 1\nclasses:\n  - id: hero\n    levelXP: 10\n    expCurve:\n      table: [10, 20]\n",
			field: "classes[0].expCurve",
		},
		{
			name:  "expCurve empty",
			yaml:  "version: 1\nclasses:\n  - id: hero\n    expCurve: {}\n",
			field: "classes[0].expCurve",
		},
		{
			name:  "expCurve non-positive table entry",
			yaml:  "version: 1\nclasses:\n  - id: hero\n    expCurve:\n      table: [10, 0]\n",
			field: "classes[0].expCurve.table[1]",
		},
		{
			name:  "expCurve bad formula",
			yaml:  "version: 1\nclasses:\n  - id: hero\n    expCurve:\n      formula: unknown_var * 10\n",
			field: "classes[0].expCurve.formula",
		},
		{
			name:  "stat in both stats and statCurves",
			yaml:  "version: 1\nclasses:\n  - id: hero\n    stats:\n      hp: [20]\n    statCurves:\n      hp: 20 + level\n",
			field: "classes[0].statCurves.hp",
		},
		{
			name:  "invalid skill scope",
			yaml:  "version: 1\nskills:\n  - id: bad\n    name: Bad\n    scope: everyone\n",
			field: "skills[0].scope",
		},
		{
			name:  "targetCount on non-random scope",
			yaml:  "version: 1\nskills:\n  - id: bad\n    name: Bad\n    scope: one_enemy\n    targetCount: 2\n",
			field: "skills[0].targetCount",
		},
		{
			name:  "invalid skill formula syntax",
			yaml:  "version: 1\nskills:\n  - id: bad\n    name: Bad\n    scope: one_enemy\n    formula: 'a.attack +'\n",
			field: "skills[0].formula",
		},
		{
			name:  "duplicate skill cost resource",
			yaml:  "version: 1\nskills:\n  - id: bad\n    name: Bad\n    scope: one_enemy\n    costs:\n      - resource: mp\n        amount: 5\n      - resource: mp\n        amount: 2\n",
			field: "skills[0].costs[1].resource",
		},
		{
			name:  "variance out of range",
			yaml:  "version: 1\nskills:\n  - id: bad\n    name: Bad\n    scope: one_enemy\n    variance: 150\n",
			field: "skills[0].variance",
		},
		{
			name:  "stat_change missing turns",
			yaml:  "version: 1\nskills:\n  - id: bad\n    name: Bad\n    scope: self\n    effects:\n      - kind: stat_change\n        stat: attack\n        amount: 5\n",
			field: "skills[0].effects[0].turns",
		},
		{
			name:  "actor maxLevel exceeds class maxLevel",
			yaml:  "version: 1\nclasses:\n  - id: hero\n    maxLevel: 10\nactors:\n  - id: ren\n    name: Ren\n    class: hero\n    maxLevel: 20\n",
			field: "actors[0].maxLevel",
		},
		{
			name:  "enemy action zero weight",
			yaml:  "version: 1\nskills:\n  - id: slash\n    name: Slash\n    scope: one_enemy\nenemies:\n  - id: slime\n    name: Slime\n    hp: 10\n    actions:\n      - skill: slash\n        weight: 0\n",
			field: "enemies[0].actions[0].weight",
		},
		{
			name:  "enemy action bad hp_ratio",
			yaml:  "version: 1\nskills:\n  - id: slash\n    name: Slash\n    scope: one_enemy\nenemies:\n  - id: slime\n    name: Slime\n    hp: 10\n    actions:\n      - skill: slash\n        weight: 1\n        condition:\n          kind: hp_ratio\n          minRatio: 0.8\n          maxRatio: 0.2\n",
			field: "enemies[0].actions[0].condition.minRatio",
		},
		{
			name:  "troop event missing script",
			yaml:  "version: 1\nenemies:\n  - id: slime\n    name: Slime\n    hp: 10\ntroops:\n  - id: t1\n    members:\n      - enemy: slime\n        x: 0\n        y: 0\n    events:\n      - id: ev1\n        condition:\n          kind: turn\n          turnA: 1\n",
			field: "troops[0].events[0].script",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := rpgdata.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			var le *loaderr.Error
			if !errors.As(err, &le) {
				t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
			}
			if le.Field != tc.field {
				t.Errorf("Field = %q, want %q (err: %v)", le.Field, tc.field, err)
			}
		})
	}
}

func TestRandomEnemiesTargetCountScope(t *testing.T) {
	sk := rpgdata.Skill{
		ID:          "barrage",
		Name:        "Barrage",
		Scope:       rpgdata.ScopeRandomEnemies,
		TargetCount: 4,
		Costs:       []ability.Cost{{Resource: "mp", Amount: 10}},
	}
	db := &rpgdata.Database{
		Version: rpgdata.CurrentVersion,
		Skills:  []rpgdata.Skill{sk},
	}
	raw, err := rpgdata.Encode(db)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := rpgdata.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	kind, count, ok := parsed.Skill("barrage").ParseScope()
	if !ok || kind != rpgdata.ScopeRandomEnemies || count != 4 {
		t.Fatalf("ParseScope = (%q, %d, %v), want (random_enemies, 4, true)", kind, count, ok)
	}
}

func TestPerCategoryFileRoundTripsAndRefusals(t *testing.T) {
	if _, err := rpgdata.ParseClasses([]byte("version: 1\nclasses:\n  - id: a\n    bogus: 1\n")); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Fatalf("ParseClasses did not refuse unknown field: %v", err)
	}
	if _, err := rpgdata.ParseActors([]byte("version: 2\nactors: []\n")); err == nil {
		t.Fatal("ParseActors accepted version 2")
	}
	if _, err := rpgdata.ParseSkills([]byte("version: 1\nskills: []\n---\nversion: 1\n")); err == nil {
		t.Fatal("ParseSkills accepted trailing doc")
	}
	if _, err := rpgdata.ParseEnemies([]byte("version: 1\nenemies:\n  - id: e\n    name: E\n    hp: 0\n")); err == nil {
		t.Fatal("ParseEnemies accepted hp 0")
	}
	if _, err := rpgdata.ParseTroops([]byte("version: 1\ntroops:\n  - id: t\n    members: []\n")); err == nil {
		t.Fatal("ParseTroops accepted empty members")
	}
	if _, err := rpgdata.LoadDir(t.TempDir()); err == nil {
		t.Fatal("LoadDir accepted empty directory")
	}
}

func TestProgressionAndFormulaOverflowAndNaNSafety(t *testing.T) {
	// Formula overflowing int must be rejected deterministically across architectures.
	if _, err := rpgdata.Parse([]byte("version: 1\nclasses:\n  - id: huge\n    expCurve:\n      formula: '1e30'\n")); err == nil {
		t.Fatal("expected expCurve.formula overflowing int to be refused")
	}
	if _, err := rpgdata.Parse([]byte("version: 1\nclasses:\n  - id: huge\n    statCurves:\n      hp: '1e30'\n")); err == nil {
		t.Fatal("expected statCurves formula overflowing int to be refused")
	}

	// Unvalidated Class methods handle huge formulas and int multiplication overflow safely.
	hugeClass := rpgdata.Class{
		ID:         "huge",
		LevelXP:    math.MaxInt/2 + 1,
		StatCurves: map[string]string{"hp": "1e30"},
	}
	if got := hugeClass.StatAt("hp", 1); got != 0 {
		t.Fatalf("StatAt overflow = %d, want 0", got)
	}
	if got := hugeClass.ExperienceForNext(3); got != math.MaxInt {
		t.Fatalf("ExperienceForNext overflow = %d, want MaxInt", got)
	}
	if got := hugeClass.TotalExperienceFor(5); got != math.MaxInt {
		t.Fatalf("TotalExperienceFor overflow = %d, want MaxInt", got)
	}

	// Progression.NeedForNext and AddExperience saturate cleanly without wrapping negative.
	p := rpgdata.NewProgression(3, 5, math.MaxInt/2+1)
	if got := p.NeedForNext(); got != math.MaxInt {
		t.Fatalf("NeedForNext overflow = %d, want MaxInt", got)
	}
	p = rpgdata.NewProgression(5, 5, 10)
	p.AddExperience(math.MaxInt - 10)
	p.AddExperience(100)
	if p.Experience != math.MaxInt || p.Experience < 0 {
		t.Fatalf("AddExperience at cap wrapped: got %d, want MaxInt", p.Experience)
	}

	// NaN in ActionCondition.Matches and EvalFormulaMap is handled safely.
	cond := rpgdata.ActionCondition{Kind: rpgdata.ConditionHPRatio, MinRatio: 0, MaxRatio: 1}
	if cond.Matches(1, math.NaN(), nil) {
		t.Fatal("hp_ratio condition matched NaN")
	}
	if _, err := rpgdata.EvalFormulaMap("a.attack", map[string]float64{"attack": math.NaN()}, nil); err == nil {
		t.Fatal("EvalFormulaMap accepted NaN result")
	}
}
