package editor

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
)

var rpgDataCategories = []string{"classes", "actors", "skills", "enemies", "troops"}

type rpgDataTableState struct {
	kind     string // "database", "classes", "actors", "skills", "enemies", or "troops"
	db       *rpgdata.Database
	category string
	raw      []byte
	dirty    bool
}

func (r *rpgDataTableState) clone() *rpgDataTableState {
	if r == nil {
		return nil
	}
	cp := *r
	if r.raw != nil {
		cp.raw = bytes.Clone(r.raw)
	}
	if r.db != nil {
		cp.db = cloneRPGDatabase(r.db)
	}
	return &cp
}

func cloneRPGDatabase(db *rpgdata.Database) *rpgdata.Database {
	if db == nil {
		return nil
	}
	raw, err := rpgdata.Encode(db)
	if err == nil {
		if parsed, err := rpgdata.Parse(raw); err == nil {
			return parsed
		}
	}
	// Fallback manual deep copy for single-category files whose cross-references live in sibling files.
	cp := &rpgdata.Database{Version: db.Version}
	if len(db.Classes) > 0 {
		if b, err := rpgdata.EncodeClasses(&rpgdata.ClassesFile{Version: rpgdata.CurrentVersion, Classes: db.Classes}); err == nil {
			if f, err := rpgdata.ParseClasses(b); err == nil {
				cp.Classes = f.Classes
			}
		}
	}
	if len(db.Actors) > 0 {
		if b, err := rpgdata.EncodeActors(&rpgdata.ActorsFile{Version: rpgdata.CurrentVersion, Actors: db.Actors}); err == nil {
			if f, err := rpgdata.ParseActors(b); err == nil {
				cp.Actors = f.Actors
			}
		}
	}
	if len(db.Skills) > 0 {
		if b, err := rpgdata.EncodeSkills(&rpgdata.SkillsFile{Version: rpgdata.CurrentVersion, Skills: db.Skills}); err == nil {
			if f, err := rpgdata.ParseSkills(b); err == nil {
				cp.Skills = f.Skills
			}
		}
	}
	if len(db.Enemies) > 0 {
		if b, err := rpgdata.EncodeEnemies(&rpgdata.EnemiesFile{Version: rpgdata.CurrentVersion, Enemies: db.Enemies}); err == nil {
			if f, err := rpgdata.ParseEnemies(b); err == nil {
				cp.Enemies = f.Enemies
			}
		}
	}
	if len(db.Troops) > 0 {
		if b, err := rpgdata.EncodeTroops(&rpgdata.TroopsFile{Version: rpgdata.CurrentVersion, Troops: db.Troops}); err == nil {
			if f, err := rpgdata.ParseTroops(b); err == nil {
				cp.Troops = f.Troops
			}
		}
	}
	return cp
}

func (r *rpgDataTableState) categories() []string {
	if r == nil {
		return nil
	}
	if r.kind == "database" {
		return slices.Clone(rpgDataCategories)
	}
	return []string{r.kind}
}

func (r *rpgDataTableState) validate() error {
	if r == nil || r.db == nil {
		return errors.New("editor: nil RPG database")
	}
	switch r.kind {
	case "classes":
		return (&rpgdata.ClassesFile{Version: rpgdata.CurrentVersion, Classes: r.db.Classes}).Validate()
	case "actors":
		return (&rpgdata.ActorsFile{Version: rpgdata.CurrentVersion, Actors: r.db.Actors}).Validate()
	case "skills":
		return (&rpgdata.SkillsFile{Version: rpgdata.CurrentVersion, Skills: r.db.Skills}).Validate()
	case "enemies":
		return (&rpgdata.EnemiesFile{Version: rpgdata.CurrentVersion, Enemies: r.db.Enemies}).Validate()
	case "troops":
		return (&rpgdata.TroopsFile{Version: rpgdata.CurrentVersion, Troops: r.db.Troops}).Validate()
	default:
		return r.db.Validate()
	}
}

func (r *rpgDataTableState) encode() ([]byte, error) {
	if r == nil || r.db == nil {
		return nil, ErrNoDataTable
	}
	if !r.dirty && len(r.raw) > 0 {
		return bytes.Clone(r.raw), nil
	}
	switch r.kind {
	case "classes":
		return rpgdata.EncodeClasses(&rpgdata.ClassesFile{Version: rpgdata.CurrentVersion, Classes: r.db.Classes})
	case "actors":
		return rpgdata.EncodeActors(&rpgdata.ActorsFile{Version: rpgdata.CurrentVersion, Actors: r.db.Actors})
	case "skills":
		return rpgdata.EncodeSkills(&rpgdata.SkillsFile{Version: rpgdata.CurrentVersion, Skills: r.db.Skills})
	case "enemies":
		return rpgdata.EncodeEnemies(&rpgdata.EnemiesFile{Version: rpgdata.CurrentVersion, Enemies: r.db.Enemies})
	case "troops":
		return rpgdata.EncodeTroops(&rpgdata.TroopsFile{Version: rpgdata.CurrentVersion, Troops: r.db.Troops})
	default:
		return rpgdata.Encode(r.db)
	}
}

func looksLikeRPGDataYAML(data []byte) bool {
	for _, rawLine := range bytes.Split(data, []byte("\n")) {
		line := strings.TrimRight(string(rawLine), "\r")
		if len(line) == 0 || line[0] == ' ' || line[0] == '\t' || line[0] == '#' {
			continue
		}
		for _, key := range rpgDataCategories {
			if strings.HasPrefix(line, key+":") {
				return true
			}
		}
	}
	return false
}

func parseRPGDataTableFile(filePath string, data []byte) (*rpgDataTableState, bool, error) {
	if !looksLikeRPGDataYAML(data) {
		return nil, false, nil
	}
	base := strings.ToLower(filepath.Base(filePath))
	switch base {
	case rpgdata.ClassesFileName:
		f, err := rpgdata.ParseClasses(data)
		if err != nil {
			return nil, true, err
		}
		return &rpgDataTableState{
			kind:     "classes",
			db:       &rpgdata.Database{Version: rpgdata.CurrentVersion, Classes: f.Classes},
			category: "classes",
			raw:      bytes.Clone(data),
		}, true, nil
	case rpgdata.ActorsFileName:
		f, err := rpgdata.ParseActors(data)
		if err != nil {
			return nil, true, err
		}
		return &rpgDataTableState{
			kind:     "actors",
			db:       &rpgdata.Database{Version: rpgdata.CurrentVersion, Actors: f.Actors},
			category: "actors",
			raw:      bytes.Clone(data),
		}, true, nil
	case rpgdata.SkillsFileName:
		f, err := rpgdata.ParseSkills(data)
		if err != nil {
			return nil, true, err
		}
		return &rpgDataTableState{
			kind:     "skills",
			db:       &rpgdata.Database{Version: rpgdata.CurrentVersion, Skills: f.Skills},
			category: "skills",
			raw:      bytes.Clone(data),
		}, true, nil
	case rpgdata.EnemiesFileName:
		f, err := rpgdata.ParseEnemies(data)
		if err != nil {
			return nil, true, err
		}
		return &rpgDataTableState{
			kind:     "enemies",
			db:       &rpgdata.Database{Version: rpgdata.CurrentVersion, Enemies: f.Enemies},
			category: "enemies",
			raw:      bytes.Clone(data),
		}, true, nil
	case rpgdata.TroopsFileName:
		f, err := rpgdata.ParseTroops(data)
		if err != nil {
			return nil, true, err
		}
		return &rpgDataTableState{
			kind:     "troops",
			db:       &rpgdata.Database{Version: rpgdata.CurrentVersion, Troops: f.Troops},
			category: "troops",
			raw:      bytes.Clone(data),
		}, true, nil
	}

	db, err := rpgdata.Parse(data)
	if err != nil {
		return nil, true, err
	}
	return &rpgDataTableState{
		kind:     "database",
		db:       db,
		category: defaultRPGCategory(db),
		raw:      bytes.Clone(data),
	}, true, nil
}

func defaultRPGCategory(db *rpgdata.Database) string {
	switch {
	case len(db.Classes) > 0:
		return "classes"
	case len(db.Actors) > 0:
		return "actors"
	case len(db.Skills) > 0:
		return "skills"
	case len(db.Enemies) > 0:
		return "enemies"
	case len(db.Troops) > 0:
		return "troops"
	default:
		return "classes"
	}
}

func projectRPGDocument(db *rpgdata.Database, category string) *datatable.Document {
	doc := datatable.NewDocument()
	if db == nil {
		return doc
	}
	switch category {
	case "classes":
		for _, c := range db.Classes {
			expSummary := ""
			if c.ExpCurve != nil {
				if c.ExpCurve.Formula != "" {
					expSummary = "formula: " + c.ExpCurve.Formula
				} else if len(c.ExpCurve.Table) > 0 {
					parts := make([]string, len(c.ExpCurve.Table))
					for i, v := range c.ExpCurve.Table {
						parts[i] = strconv.Itoa(v)
					}
					expSummary = "[" + strings.Join(parts, ", ") + "]"
				}
			}
			skillParts := make([]string, len(c.Skills))
			for i, s := range c.Skills {
				skillParts[i] = fmt.Sprintf("%s@%d", s.ID, s.Level)
			}
			_, _ = doc.AppendRow(
				datatable.Cell{Key: "id", Value: datatable.StringValue(c.ID)},
				datatable.Cell{Key: "name", Value: datatable.StringValue(c.Name)},
				datatable.Cell{Key: "maxLevel", Value: datatable.IntValue(int64(c.MaxLevel))},
				datatable.Cell{Key: "levelXP", Value: datatable.IntValue(int64(c.LevelXP))},
				datatable.Cell{Key: "expCurve", Value: datatable.StringValue(expSummary)},
				datatable.Cell{Key: "stats", Value: datatable.StringValue(strings.Join(c.StatNames(), ", "))},
				datatable.Cell{Key: "skills", Value: datatable.StringValue(strings.Join(skillParts, ", "))},
				datatable.Cell{Key: "traits", Value: stringListValue(c.Traits)},
			)
		}
	case "actors":
		for _, a := range db.Actors {
			equipParts := make([]string, 0, len(a.Equipment))
			keys := make([]string, 0, len(a.Equipment))
			for k := range a.Equipment {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			for _, k := range keys {
				equipParts = append(equipParts, k+"="+a.Equipment[k])
			}
			_, _ = doc.AppendRow(
				datatable.Cell{Key: "id", Value: datatable.StringValue(a.ID)},
				datatable.Cell{Key: "name", Value: datatable.StringValue(a.Name)},
				datatable.Cell{Key: "class", Value: datatable.StringValue(a.Class)},
				datatable.Cell{Key: "level", Value: datatable.IntValue(int64(a.Level))},
				datatable.Cell{Key: "maxLevel", Value: datatable.IntValue(int64(a.MaxLevel))},
				datatable.Cell{Key: "equipment", Value: datatable.StringValue(strings.Join(equipParts, ", "))},
			)
		}
	case "skills":
		for _, s := range db.Skills {
			_, _ = doc.AppendRow(
				datatable.Cell{Key: "id", Value: datatable.StringValue(s.ID)},
				datatable.Cell{Key: "name", Value: datatable.StringValue(s.Name)},
				datatable.Cell{Key: "scope", Value: datatable.StringValue(s.Scope)},
				datatable.Cell{Key: "formula", Value: datatable.StringValue(s.Formula)},
				datatable.Cell{Key: "cost", Value: datatable.IntValue(int64(s.Cost))},
				datatable.Cell{Key: "hitType", Value: datatable.StringValue(s.HitType)},
				datatable.Cell{Key: "damageType", Value: datatable.StringValue(s.DamageType)},
				datatable.Cell{Key: "element", Value: datatable.StringValue(s.Element)},
				datatable.Cell{Key: "variance", Value: datatable.IntValue(int64(s.Variance))},
				datatable.Cell{Key: "critical", Value: datatable.BoolValue(s.Critical)},
				datatable.Cell{Key: "effects", Value: datatable.IntValue(int64(len(s.Effects)))},
			)
		}
	case "enemies":
		for _, en := range db.Enemies {
			_, _ = doc.AppendRow(
				datatable.Cell{Key: "id", Value: datatable.StringValue(en.ID)},
				datatable.Cell{Key: "name", Value: datatable.StringValue(en.Name)},
				datatable.Cell{Key: "hp", Value: datatable.IntValue(int64(en.HP))},
				datatable.Cell{Key: "attack", Value: datatable.IntValue(int64(en.Attack))},
				datatable.Cell{Key: "defense", Value: datatable.IntValue(int64(en.Defense))},
				datatable.Cell{Key: "experience", Value: datatable.IntValue(int64(en.Experience))},
				datatable.Cell{Key: "gold", Value: datatable.IntValue(int64(en.Gold))},
				datatable.Cell{Key: "drops", Value: datatable.StringValue(en.Drops)},
				datatable.Cell{Key: "traits", Value: stringListValue(en.Traits)},
				datatable.Cell{Key: "actions", Value: datatable.IntValue(int64(len(en.Actions)))},
			)
		}
	case "troops":
		for _, tr := range db.Troops {
			memberParts := make([]string, len(tr.Members))
			for i, m := range tr.Members {
				memberParts[i] = fmt.Sprintf("%s(%d,%d)", m.Enemy, m.X, m.Y)
			}
			_, _ = doc.AppendRow(
				datatable.Cell{Key: "id", Value: datatable.StringValue(tr.ID)},
				datatable.Cell{Key: "name", Value: datatable.StringValue(tr.Name)},
				datatable.Cell{Key: "members", Value: datatable.StringValue(strings.Join(memberParts, ", "))},
				datatable.Cell{Key: "events", Value: datatable.IntValue(int64(len(tr.Events)))},
			)
		}
	}
	return doc
}

func stringListValue(items []string) datatable.Value {
	vals := make([]datatable.Value, len(items))
	for i, s := range items {
		vals[i] = datatable.StringValue(s)
	}
	return datatable.ListValue(vals...)
}

func stringSliceFromValue(v datatable.Value) []string {
	if v.Kind == datatable.KindList {
		out := make([]string, 0, len(v.List))
		for _, item := range v.List {
			if s := strings.TrimSpace(item.Display()); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	text := strings.TrimSpace(v.Display())
	if text == "" {
		return nil
	}
	parts := strings.Split(text, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func intFromValue(v datatable.Value) (int, error) {
	if n, ok := v.Int64(); ok {
		if n < math.MinInt || n > math.MaxInt {
			return 0, fmt.Errorf("integer out of range: %d", n)
		}
		return int(n), nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(v.Display()))
	if err != nil {
		return 0, fmt.Errorf("expected integer, got %q", v.Display())
	}
	return n, nil
}

func boolFromValue(v datatable.Value) (bool, error) {
	if b, ok := v.Bool(); ok {
		return b, nil
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v.Display()))
	if err != nil {
		return false, fmt.Errorf("expected bool, got %q", v.Display())
	}
	return b, nil
}

func (r *rpgDataTableState) applyCell(row int, col string, val datatable.Value) error {
	switch r.category {
	case "classes":
		if row < 0 || row >= len(r.db.Classes) {
			return fmt.Errorf("editor: class row %d out of range", row)
		}
		c := &r.db.Classes[row]
		switch col {
		case "id":
			c.ID = val.Display()
		case "name":
			c.Name = val.Display()
		case "maxLevel":
			n, err := intFromValue(val)
			if err != nil {
				return err
			}
			c.MaxLevel = n
		case "levelXP":
			n, err := intFromValue(val)
			if err != nil {
				return err
			}
			c.LevelXP = n
		case "traits":
			c.Traits = stringSliceFromValue(val)
		default:
			return fmt.Errorf("editor: RPG class column %q is read-only in grid view; edit it in YAML", col)
		}
	case "actors":
		if row < 0 || row >= len(r.db.Actors) {
			return fmt.Errorf("editor: actor row %d out of range", row)
		}
		a := &r.db.Actors[row]
		switch col {
		case "id":
			a.ID = val.Display()
		case "name":
			a.Name = val.Display()
		case "class":
			a.Class = val.Display()
		case "level":
			n, err := intFromValue(val)
			if err != nil {
				return err
			}
			a.Level = n
		case "maxLevel":
			n, err := intFromValue(val)
			if err != nil {
				return err
			}
			a.MaxLevel = n
		default:
			return fmt.Errorf("editor: RPG actor column %q is read-only in grid view; edit it in YAML", col)
		}
	case "skills":
		if row < 0 || row >= len(r.db.Skills) {
			return fmt.Errorf("editor: skill row %d out of range", row)
		}
		s := &r.db.Skills[row]
		switch col {
		case "id":
			s.ID = val.Display()
		case "name":
			s.Name = val.Display()
		case "scope":
			s.Scope = val.Display()
			if s.Scope != rpgdata.ScopeRandomEnemies {
				s.TargetCount = 0
			}
		case "formula":
			s.Formula = val.Display()
		case "cost":
			n, err := intFromValue(val)
			if err != nil {
				return err
			}
			s.Cost = n
		case "hitType":
			s.HitType = val.Display()
		case "damageType":
			s.DamageType = val.Display()
		case "element":
			s.Element = val.Display()
		case "variance":
			n, err := intFromValue(val)
			if err != nil {
				return err
			}
			s.Variance = n
		case "critical":
			b, err := boolFromValue(val)
			if err != nil {
				return err
			}
			s.Critical = b
		default:
			return fmt.Errorf("editor: RPG skill column %q is read-only in grid view; edit it in YAML", col)
		}
	case "enemies":
		if row < 0 || row >= len(r.db.Enemies) {
			return fmt.Errorf("editor: enemy row %d out of range", row)
		}
		en := &r.db.Enemies[row]
		switch col {
		case "id":
			en.ID = val.Display()
		case "name":
			en.Name = val.Display()
		case "hp":
			n, err := intFromValue(val)
			if err != nil {
				return err
			}
			en.HP = n
		case "attack":
			n, err := intFromValue(val)
			if err != nil {
				return err
			}
			en.Attack = n
		case "defense":
			n, err := intFromValue(val)
			if err != nil {
				return err
			}
			en.Defense = n
		case "experience":
			n, err := intFromValue(val)
			if err != nil {
				return err
			}
			en.Experience = n
		case "gold":
			n, err := intFromValue(val)
			if err != nil {
				return err
			}
			en.Gold = n
		case "drops":
			en.Drops = val.Display()
		case "traits":
			en.Traits = stringSliceFromValue(val)
		default:
			return fmt.Errorf("editor: RPG enemy column %q is read-only in grid view; edit it in YAML", col)
		}
	case "troops":
		if row < 0 || row >= len(r.db.Troops) {
			return fmt.Errorf("editor: troop row %d out of range", row)
		}
		tr := &r.db.Troops[row]
		switch col {
		case "id":
			tr.ID = val.Display()
		case "name":
			tr.Name = val.Display()
		default:
			return fmt.Errorf("editor: RPG troop column %q is read-only in grid view; edit it in YAML", col)
		}
	default:
		return fmt.Errorf("editor: unknown RPG category %q", r.category)
	}
	return r.validate()
}

func (r *rpgDataTableState) deleteRow(row int) error {
	switch r.category {
	case "classes":
		if row < 0 || row >= len(r.db.Classes) {
			return fmt.Errorf("editor: class row %d out of range", row)
		}
		r.db.Classes = slices.Delete(r.db.Classes, row, row+1)
	case "actors":
		if row < 0 || row >= len(r.db.Actors) {
			return fmt.Errorf("editor: actor row %d out of range", row)
		}
		r.db.Actors = slices.Delete(r.db.Actors, row, row+1)
	case "skills":
		if row < 0 || row >= len(r.db.Skills) {
			return fmt.Errorf("editor: skill row %d out of range", row)
		}
		r.db.Skills = slices.Delete(r.db.Skills, row, row+1)
	case "enemies":
		if row < 0 || row >= len(r.db.Enemies) {
			return fmt.Errorf("editor: enemy row %d out of range", row)
		}
		r.db.Enemies = slices.Delete(r.db.Enemies, row, row+1)
	case "troops":
		if row < 0 || row >= len(r.db.Troops) {
			return fmt.Errorf("editor: troop row %d out of range", row)
		}
		r.db.Troops = slices.Delete(r.db.Troops, row, row+1)
	}
	return r.validate()
}

func (r *rpgDataTableState) moveRow(from, to int) error {
	move := func(n int, swap func(int, int)) error {
		if from < 0 || from >= n || to < 0 || to >= n {
			return fmt.Errorf("editor: row index out of range")
		}
		if from < to {
			for i := from; i < to; i++ {
				swap(i, i+1)
			}
		} else {
			for i := from; i > to; i-- {
				swap(i, i-1)
			}
		}
		return nil
	}
	switch r.category {
	case "classes":
		return move(len(r.db.Classes), func(i, j int) { r.db.Classes[i], r.db.Classes[j] = r.db.Classes[j], r.db.Classes[i] })
	case "actors":
		return move(len(r.db.Actors), func(i, j int) { r.db.Actors[i], r.db.Actors[j] = r.db.Actors[j], r.db.Actors[i] })
	case "skills":
		return move(len(r.db.Skills), func(i, j int) { r.db.Skills[i], r.db.Skills[j] = r.db.Skills[j], r.db.Skills[i] })
	case "enemies":
		return move(len(r.db.Enemies), func(i, j int) { r.db.Enemies[i], r.db.Enemies[j] = r.db.Enemies[j], r.db.Enemies[i] })
	case "troops":
		return move(len(r.db.Troops), func(i, j int) { r.db.Troops[i], r.db.Troops[j] = r.db.Troops[j], r.db.Troops[i] })
	}
	return nil
}

func (r *rpgDataTableState) addRow() (int, error) {
	switch r.category {
	case "classes":
		id := nextUniqueRPGID("class", len(r.db.Classes), func(i int) string { return r.db.Classes[i].ID })
		r.db.Classes = append(r.db.Classes, rpgdata.Class{ID: id, Name: id})
		return len(r.db.Classes) - 1, r.validate()
	case "actors":
		classID := ""
		if len(r.db.Classes) > 0 {
			classID = r.db.Classes[0].ID
		} else if r.kind != "actors" {
			return -1, errors.New("editor: add at least one class before adding an actor")
		} else {
			classID = "hero"
		}
		id := nextUniqueRPGID("actor", len(r.db.Actors), func(i int) string { return r.db.Actors[i].ID })
		r.db.Actors = append(r.db.Actors, rpgdata.Actor{ID: id, Name: id, Class: classID, Level: 1})
		return len(r.db.Actors) - 1, r.validate()
	case "skills":
		id := nextUniqueRPGID("skill", len(r.db.Skills), func(i int) string { return r.db.Skills[i].ID })
		r.db.Skills = append(r.db.Skills, rpgdata.Skill{ID: id, Name: id, Scope: rpgdata.ScopeOneEnemy})
		return len(r.db.Skills) - 1, r.validate()
	case "enemies":
		id := nextUniqueRPGID("enemy", len(r.db.Enemies), func(i int) string { return r.db.Enemies[i].ID })
		r.db.Enemies = append(r.db.Enemies, rpgdata.Enemy{ID: id, Name: id, HP: 10})
		return len(r.db.Enemies) - 1, r.validate()
	case "troops":
		enemyID := ""
		if len(r.db.Enemies) > 0 {
			enemyID = r.db.Enemies[0].ID
		} else if r.kind != "troops" {
			return -1, errors.New("editor: add at least one enemy before adding a troop")
		} else {
			enemyID = "slime"
		}
		id := nextUniqueRPGID("troop", len(r.db.Troops), func(i int) string { return r.db.Troops[i].ID })
		r.db.Troops = append(r.db.Troops, rpgdata.Troop{ID: id, Members: []rpgdata.TroopMember{{Enemy: enemyID}}})
		return len(r.db.Troops) - 1, r.validate()
	default:
		return -1, fmt.Errorf("editor: unknown RPG category %q", r.category)
	}
}

func nextUniqueRPGID(prefix string, n int, at func(int) string) string {
	used := make(map[string]bool, n)
	for i := range n {
		used[at(i)] = true
	}
	for idx := 1; ; idx++ {
		cand := fmt.Sprintf("%s_%d", prefix, idx)
		if !used[cand] {
			return cand
		}
	}
}

// DataTableRPGCategory returns the active RPG database category ("classes", "actors", "skills", "enemies", or "troops") when an rpgdata YAML file is open in the Data Table panel, or "" for standard data tables.
func (e *Editor) DataTableRPGCategory() string {
	if e == nil || e.table == nil || e.table.rpg == nil {
		return ""
	}
	return e.table.rpg.category
}

// DataTableRPGCategories returns the selectable RPG database categories when an rpgdata YAML file is open in the Data Table panel, or nil for standard data tables.
func (e *Editor) DataTableRPGCategories() []string {
	if e == nil || e.table == nil || e.table.rpg == nil {
		return nil
	}
	return e.table.rpg.categories()
}

// SetDataTableRPGCategory switches the category displayed in the Data Table panel for an open rpgdata YAML file.
func (e *Editor) SetDataTableRPGCategory(category string) error {
	if e == nil || e.table == nil {
		return ErrNoDataTable
	}
	if e.table.rpg == nil {
		return errors.New("editor: open table is not an RPG database")
	}
	if !slices.Contains(e.table.rpg.categories(), category) {
		return fmt.Errorf("editor: RPG category %q is not available in this file", category)
	}
	if e.table.rpg.category == category {
		return nil
	}
	e.table.rpg.category = category
	e.table.doc = projectRPGDocument(e.table.rpg.db, category)
	e.table.sortCol = ""
	e.table.sortOrder = SortNone
	e.table.selectedRow = -1
	e.table.lastErr = nil
	e.notify()
	return nil
}

type rpgDataTableEditCmd struct {
	ed        *Editor
	label     string
	beforeRPG *rpgDataTableState
	afterRPG  *rpgDataTableState
	beforeDoc *datatable.Document
	afterDoc  *datatable.Document
}

func (c *rpgDataTableEditCmd) Label() string { return c.label }

func (c *rpgDataTableEditCmd) Do() {
	if c.ed.table == nil {
		return
	}
	c.ed.table.rpg = c.afterRPG.clone()
	c.ed.table.doc = c.afterDoc.Clone()
	c.ed.table.lastErr = nil
	c.ed.table.renameOffer = nil
	c.ed.Status = c.label
}

func (c *rpgDataTableEditCmd) Undo() {
	if c.ed.table == nil {
		return
	}
	c.ed.table.rpg = c.beforeRPG.clone()
	c.ed.table.doc = c.beforeDoc.Clone()
	c.ed.table.lastErr = nil
	c.ed.table.renameOffer = nil
	c.ed.Status = "Undo " + c.label
}
