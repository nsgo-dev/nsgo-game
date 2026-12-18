package inventory

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
	"go.yaml.in/yaml/v3"
)

const fixCatalog = "write the item catalog as version: 1 or version: 2 YAML with valid items and content updates"

const (
	// MinVersion is the oldest item catalog version this package reads: items only, with no content update declarations.
	MinVersion = 1
	// CurrentVersion is the newest item catalog version this package reads and writes. Version 2 adds the renamed and retired sections that keep saves holding item IDs a release removed loadable.
	CurrentVersion = 2
)

// MaxStackLimit is the largest MaxStack an item definition may declare.
const MaxStackLimit = 1 << 30

// MaxContainerSize is the largest number of slots a Container may have.
const MaxContainerSize = 1 << 16

// ItemDef defines one kind of item.
type ItemDef struct {
	// ID uniquely identifies the item within its catalog and is what stacks, snapshots and saves refer to. It must be non-empty and contain no whitespace or control characters.
	ID string `yaml:"id" schema:"required"`
	// Name is the item's display name or localization key.
	Name string `yaml:"name,omitempty"`
	// Description is optional longer display text or a localization key.
	Description string `yaml:"description,omitempty"`
	// Icon is an optional asset URI for the item's icon, such as "asset:icons/potion.png".
	Icon string `yaml:"icon,omitempty"`
	// MaxStack is how many of the item one slot holds, in [1, MaxStackLimit]; 0 means 1 and is written by omitting the field, since Parse refuses an explicit "maxStack: 0".
	MaxStack int `yaml:"maxStack,omitempty"`
	// Equip is the equipment kind the item fits, matched against EquipSlot.Kind; empty means the item cannot be equipped.
	Equip string `yaml:"equip,omitempty"`
	// Tags are free-form labels such as "consumable" or "quest", unique within the item.
	Tags []string `yaml:"tags,omitempty,flow"`
	// Stats holds finite numeric values such as damage, armor, weight or price, keyed by non-empty names.
	Stats map[string]float64 `yaml:"stats,omitempty"`
	// Data declares optional per-stack instance fields (such as durability, quality or a custom name) stored on Stack.Data.
	Data map[string]DataField `yaml:"data,omitempty"`
}

// EffectiveMaxStack returns MaxStack, or 1 when MaxStack is 0.
func (d ItemDef) EffectiveMaxStack() int {
	if d.MaxStack <= 0 {
		return 1
	}
	return d.MaxStack
}

// HasTag reports whether the item carries tag or a child tag under it (for example,
// an item tagged "item.consumable.healing" matches "item.consumable" and "item").
func (d ItemDef) HasTag(tag string) bool {
	for _, t := range d.Tags {
		if tags.MatchesName(t, tag) {
			return true
		}
	}
	return false
}

// HasExactTag reports whether the item carries tag literally without parent matching.
func (d ItemDef) HasExactTag(tag string) bool {
	return slices.Contains(d.Tags, tag)
}

// TagContainer resolves d.Tags against reg into a new tags.Container. It returns a
// *loaderr.Error if reg is nil or any tag on d is not registered in reg.
func (d ItemDef) TagContainer(reg *tags.Registry) (*tags.Container, error) {
	if reg == nil {
		return nil, loaderr.Errorf("", "pass a compiled tags.Registry", "inventory: nil tag registry")
	}
	c := tags.NewContainer(reg)
	for i, name := range d.Tags {
		t, ok := reg.Lookup(name)
		if !ok {
			fix := fmt.Sprintf("declare %q in the tag registry", name)
			if sug, hasSug := reg.Nearest(name); hasSug {
				fix = fmt.Sprintf("did you mean %q? replace it or declare %q in the tag registry", sug, name)
			}
			return nil, loaderr.Errorf(loaderr.Path("tags", i), fix, "inventory: item %q uses undeclared tag %q", d.ID, name)
		}
		c.Add(t)
	}
	return c, nil
}

func (d ItemDef) clone() ItemDef {
	d.Tags = slices.Clone(d.Tags)
	if d.Stats != nil {
		stats := make(map[string]float64, len(d.Stats))
		for k, v := range d.Stats {
			stats[k] = v
		}
		d.Stats = stats
	}
	if d.Data != nil {
		data := make(map[string]DataField, len(d.Data))
		for k, v := range d.Data {
			data[k] = v.clone()
		}
		d.Data = data
	}
	return d
}

// resolveData checks data against d.Data and returns a normalized copy with defaults applied.
func (d *ItemDef) resolveData(data StackData) (StackData, error) {
	return validateStackData(d.ID, d.Data, data, true)
}

// Grant is an item and how many of it someone is granted; Count 0 means 1 and is written by omitting the field.
type Grant struct {
	// Item is the granted item's ID.
	Item string `yaml:"item"`
	// Count is how many are granted; 0 means 1.
	Count int `yaml:"count,omitempty"`
}

// Quantity returns how many the grant is for: Count, or 1 when Count is 0.
func (g Grant) Quantity() int {
	if g.Count <= 0 {
		return 1
	}
	return g.Count
}

// Retirement declares an item the catalog no longer defines, so a save that holds it still restores: its stacks become the replacement item when one is declared and are dropped otherwise, and Refund says what the game may grant for each saved unit. The package reports the change and never grants the refund itself.
type Retirement struct {
	// ID is the retired item's ID, which the catalog must not define.
	ID string `yaml:"id"`
	// Replacement is the item ID the retired item's stacks become; empty drops them.
	Replacement string `yaml:"replacement,omitempty"`
	// Refund is what the game may grant for each retired unit, such as the currency its price converted to; nil grants nothing.
	Refund *Grant `yaml:"refund,omitempty"`
}

func (r Retirement) clone() Retirement {
	if r.Refund != nil {
		refund := *r.Refund
		r.Refund = &refund
	}
	return r
}

// catalogFile is the YAML document layout of a Catalog. Renamed and Retired are pointers so a version 1 file that writes the section, even empty, is refused rather than silently dropped on save.
type catalogFile struct {
	Version int                `yaml:"version"`
	Renamed *map[string]string `yaml:"renamed,omitempty"`
	Retired *[]Retirement      `yaml:"retired,omitempty"`
	Items   []ItemDef          `yaml:"items"`
}

// Catalog is an immutable, validated set of item definitions and the content update declarations a release made, built with Parse or NewCatalog.
type Catalog struct {
	version int
	renamed map[string]string
	retired []Retirement
	items   []ItemDef
	byID    map[string]int
	// rename maps every old item ID the catalog declares, with chains followed, to the item that defines it now. drops holds the retired IDs that have no replacement.
	rename map[string]string
	drops  map[string]struct{}
}

// NewCatalog validates defs and returns a version 2 catalog holding copies of them in the given order, with no content update declarations.
func NewCatalog(defs ...ItemDef) (*Catalog, error) {
	items := make([]ItemDef, len(defs))
	for i, d := range defs {
		items[i] = d.clone()
	}
	return newCatalog(CurrentVersion, nil, nil, items)
}

func newCatalog(version int, renamed map[string]string, retired []Retirement, items []ItemDef) (*Catalog, error) {
	byID := make(map[string]int, len(items))
	for i := range items {
		d := &items[i]
		if err := validateDef(i, d); err != nil {
			return nil, err
		}
		if _, dup := byID[d.ID]; dup {
			return nil, loaderr.Errorf(loaderr.Path("items", i, "id"), "give each item in the catalog a unique id", "inventory: duplicate item id %q", d.ID)
		}
		byID[d.ID] = i
	}
	rename, drops, err := resolveContentUpdates(version, byID, renamed, retired)
	if err != nil {
		return nil, err
	}
	if version == MinVersion {
		renamed, retired = nil, nil
	}
	return &Catalog{
		version: version,
		renamed: renamed,
		retired: retired,
		items:   items,
		byID:    byID,
		rename:  rename,
		drops:   drops,
	}, nil
}

// resolveContentUpdates checks the renamed and retired declarations of a catalog and returns the resolved rename map and the set of retired IDs that drop their stacks. Every declared old ID must resolve, through any chain of renames and replacements, to an item the catalog defines, so a save that holds it restores.
func resolveContentUpdates(version int, byID map[string]int, renamed map[string]string, retired []Retirement) (map[string]string, map[string]struct{}, error) {
	if version == MinVersion && (len(renamed) > 0 || len(retired) > 0) {
		return nil, nil, loaderr.Errorf("version", fmt.Sprintf("set version to %d to declare renamed or retired items, or remove the sections", CurrentVersion), "inventory: version %d does not support renamed or retired items (use version %d)", version, CurrentVersion)
	}
	if version != CurrentVersion && version != MinVersion {
		return nil, nil, loaderr.Errorf("version", fmt.Sprintf("set version to %d", CurrentVersion), "inventory: unsupported item catalog version %d (want %d..%d)", version, MinVersion, CurrentVersion)
	}
	replacement := make(map[string]string, len(retired))
	drops := make(map[string]struct{}, len(retired))
	retiredIDs := make(map[string]int, len(retired))
	for i, r := range retired {
		base := loaderr.Path("retired", i)
		if !validName(r.ID) {
			return nil, nil, loaderr.Errorf(loaderr.Join(base, "id"), "set id to a non-empty identifier without whitespace or control characters", "inventory: retired item %d has invalid id %q", i, r.ID)
		}
		if _, dup := retiredIDs[r.ID]; dup {
			return nil, nil, loaderr.Errorf(loaderr.Join(base, "id"), "list each retired item once", "inventory: duplicate retired item id %q", r.ID)
		}
		retiredIDs[r.ID] = i
		if _, defined := byID[r.ID]; defined {
			return nil, nil, loaderr.Errorf(loaderr.Join(base, "id"), "remove the retired entry or the item of the same id", "inventory: retired item %q is still defined in items", r.ID)
		}
		if _, ok := renamed[r.ID]; ok {
			return nil, nil, loaderr.Errorf(loaderr.Join(base, "id"), "keep the id in renamed or retired, not both", "inventory: item %q is listed as renamed and retired", r.ID)
		}
		if r.Replacement != "" {
			if !validName(r.Replacement) {
				return nil, nil, loaderr.Errorf(loaderr.Join(base, "replacement"), "set replacement to a current item id without whitespace or control characters, or omit it", "inventory: retired item %q has invalid replacement %q", r.ID, r.Replacement)
			}
			replacement[r.ID] = r.Replacement
		} else {
			drops[r.ID] = struct{}{}
		}
		if r.Refund != nil {
			if !validName(r.Refund.Item) {
				return nil, nil, loaderr.Errorf(loaderr.Join(base, "refund", "item"), "set refund.item to an item id without whitespace or control characters", "inventory: retired item %q refund has invalid item %q", r.ID, r.Refund.Item)
			}
			if _, ok := byID[r.Refund.Item]; !ok {
				return nil, nil, loaderr.Errorf(loaderr.Join(base, "refund", "item"), "name an item declared in items", "inventory: retired item %q refund names unknown item %q", r.ID, r.Refund.Item)
			}
			if r.Refund.Count < 0 {
				return nil, nil, loaderr.Errorf(loaderr.Join(base, "refund", "count"), "set count to a positive integer or omit it for 1", "inventory: retired item %q refund count %d is negative", r.ID, r.Refund.Count)
			}
		}
	}
	oldIDs := make(map[string]struct{}, len(renamed)+len(retired))
	for old := range renamed {
		oldIDs[old] = struct{}{}
	}
	for i, r := range retired {
		if _, dup := oldIDs[r.ID]; dup {
			return nil, nil, loaderr.Errorf(loaderr.Path("retired", i, "id"), "list each retired item once", "inventory: duplicate retired item id %q", r.ID)
		}
		oldIDs[r.ID] = struct{}{}
	}
	for old, to := range renamed {
		base := loaderr.Path("renamed", old)
		if !validName(old) {
			return nil, nil, loaderr.Errorf(base, "name an old item id without whitespace or control characters", "inventory: renamed id %q is invalid", old)
		}
		if _, defined := byID[old]; defined {
			return nil, nil, loaderr.Errorf(base, "remove the renamed entry or the item of the same id", "inventory: renamed item %q is still defined in items", old)
		}
		if !validName(to) {
			return nil, nil, loaderr.Errorf(base, "set the rename target to an item id without whitespace or control characters", "inventory: renamed item %q has invalid target %q", old, to)
		}
	}
	// Follow every declared old ID that has a target through renames and replacements and check that it ends at an item the catalog defines. Retirements without a replacement drop their stacks instead, so they resolve to nothing.
	rename := make(map[string]string, len(oldIDs))
	step := func(id string) (string, bool) {
		if next, ok := renamed[id]; ok {
			return next, true
		}
		if next, ok := replacement[id]; ok {
			return next, true
		}
		return "", false
	}
	toResolve := make([]string, 0, len(oldIDs))
	for old := range renamed {
		toResolve = append(toResolve, old)
	}
	for _, r := range retired {
		if r.Replacement != "" {
			toResolve = append(toResolve, r.ID)
		}
	}
	for _, old := range toResolve {
		seen := make(map[string]struct{}, len(oldIDs)+1)
		cur := old
		for {
			if _, cycle := seen[cur]; cycle {
				field := loaderr.Path("renamed", old)
				if i, retired := retiredIDs[old]; retired {
					field = loaderr.Path("retired", i, "replacement")
				}
				return nil, nil, loaderr.Errorf(field, "break the rename cycle so every old id ends at an item in items", "inventory: rename cycle at %q", cur)
			}
			seen[cur] = struct{}{}
			next, ok := step(cur)
			if !ok {
				break
			}
			cur = next
		}
		if _, ok := byID[cur]; !ok {
			field := loaderr.Path("renamed", old)
			if i, retired := retiredIDs[old]; retired {
				field = loaderr.Path("retired", i, "replacement")
			}
			return nil, nil, loaderr.Errorf(field, "name an item declared in items, directly or through a rename or replacement", "inventory: item %q resolves to %q, which is not defined", old, cur)
		}
		rename[old] = cur
	}
	return rename, drops, nil
}

// Parse decodes a version 1 or version 2 YAML item catalog and validates it. Unknown fields, duplicate item IDs, invalid definitions, content update declarations that do not resolve to a current item, and trailing YAML documents are refused.
func Parse(data []byte) (*Catalog, error) {
	c, err := parseCatalog(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixCatalog)
	}
	return c, nil
}

func parseCatalog(data []byte) (*Catalog, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixCatalog, "inventory: empty item catalog")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc catalogFile
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("inventory: decode item catalog: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the item catalog; remove the trailing --- document", "inventory: unexpected trailing YAML document in item catalog")
		}
		return nil, fmt.Errorf("inventory: decode item catalog: %w", err)
	}
	if doc.Version != CurrentVersion && doc.Version != MinVersion {
		return nil, loaderr.Errorf("version", fmt.Sprintf("set version to %d or %d", MinVersion, CurrentVersion), "inventory: unsupported item catalog version %d (want %d..%d)", doc.Version, MinVersion, CurrentVersion)
	}
	if doc.Version == MinVersion && (doc.Renamed != nil || doc.Retired != nil) {
		return nil, loaderr.Errorf("version", fmt.Sprintf("set version to %d to declare renamed or retired items, or remove the sections", CurrentVersion), "inventory: version %d does not support renamed or retired items (use version %d)", doc.Version, CurrentVersion)
	}
	if err := refuseExplicitZeroStack(data); err != nil {
		return nil, err
	}
	yamlzero.Normalize(&doc)
	var renamed map[string]string
	if doc.Renamed != nil {
		renamed = *doc.Renamed
	}
	var retired []Retirement
	if doc.Retired != nil {
		retired = *doc.Retired
	}
	return newCatalog(doc.Version, renamed, retired, doc.Items)
}

// refuseExplicitZeroStack rejects a written "maxStack: 0" or refund "count: 0". ItemDef.MaxStack and Grant.Count treat 0 as omitted and Encode leaves it out, so accepting the explicit spelling would make a load-and-save round trip drop the line.
func refuseExplicitZeroStack(data []byte) error {
	var stacks struct {
		Items []struct {
			ID       string `yaml:"id"`
			MaxStack *int   `yaml:"maxStack"`
		} `yaml:"items"`
		Retired []struct {
			ID     string `yaml:"id"`
			Refund *struct {
				Count *int `yaml:"count"`
			} `yaml:"refund"`
		} `yaml:"retired"`
	}
	if err := yaml.Unmarshal(data, &stacks); err != nil {
		return fmt.Errorf("inventory: decode item catalog: %w", err)
	}
	for i, it := range stacks.Items {
		if it.MaxStack != nil && *it.MaxStack == 0 {
			return loaderr.Errorf(loaderr.Path("items", i, "maxStack"), fmt.Sprintf("set maxStack to an integer in [1, %d] or omit it for 1", MaxStackLimit), "inventory: item %q maxStack 0 must be in [1, %d] or omitted", it.ID, MaxStackLimit)
		}
	}
	for i, r := range stacks.Retired {
		if r.Refund != nil && r.Refund.Count != nil && *r.Refund.Count == 0 {
			return loaderr.Errorf(loaderr.Path("retired", i, "refund", "count"), "set count to a positive integer or omit it for 1", "inventory: retired item %q refund count 0 must be positive or omitted", r.ID)
		}
	}
	return nil
}

// Encode writes the catalog as deterministic 2-space YAML, SchemaComment for its version on the first line (definitions in catalog order, stats keys sorted, retired entries in catalog order) that Parse reads back unchanged. A version 1 catalog is written as version 1; a version 2 catalog adds its renamed and retired sections.
func (c *Catalog) Encode() ([]byte, error) {
	doc := catalogFile{Version: c.version, Items: c.items}
	if c.version >= CurrentVersion {
		if len(c.renamed) > 0 {
			renamed := c.renamed
			doc.Renamed = &renamed
		}
		if len(c.retired) > 0 {
			retired := c.retired
			doc.Retired = &retired
		}
	}
	if doc.Items == nil {
		doc.Items = []ItemDef{}
	}
	var buf bytes.Buffer
	buf.WriteString(SchemaComment(c.version) + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(&doc)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("inventory: encode item catalog: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("inventory: encode item catalog: %w", err)
	}
	return buf.Bytes(), nil
}

// Item returns a copy of the definition with the given ID.
func (c *Catalog) Item(id string) (ItemDef, bool) {
	i, ok := c.byID[id]
	if !ok {
		return ItemDef{}, false
	}
	return c.items[i].clone(), true
}

// Has reports whether the catalog defines id.
func (c *Catalog) Has(id string) bool {
	_, ok := c.byID[id]
	return ok
}

// Items returns copies of every definition in catalog order.
func (c *Catalog) Items() []ItemDef {
	out := make([]ItemDef, len(c.items))
	for i := range c.items {
		out[i] = c.items[i].clone()
	}
	return out
}

// Version returns the catalog's format version, from MinVersion (1) to CurrentVersion (2).
func (c *Catalog) Version() int { return c.version }

// Renamed returns a copy of the catalog's rename map with chains followed, so every old ID maps to the item that defines it now.
func (c *Catalog) Renamed() map[string]string {
	out := make(map[string]string, len(c.rename))
	for old, to := range c.rename {
		out[old] = to
	}
	return out
}

// Retired returns copies of the catalog's retirement entries in catalog order.
func (c *Catalog) Retired() []Retirement {
	out := make([]Retirement, len(c.retired))
	for i, r := range c.retired {
		out[i] = r.clone()
	}
	return out
}

// Len returns the number of definitions in the catalog.
func (c *Catalog) Len() int { return len(c.items) }

// ValidateTags checks that every tag on every item in c is declared in reg (or is an
// implied parent of a declared tag), returning a *loaderr.Error with the item's field
// path and a nearest-name suggestion on the first undeclared tag.
func (c *Catalog) ValidateTags(reg *tags.Registry) error {
	if reg == nil {
		return loaderr.Errorf("", "pass a compiled tags.Registry", "inventory: nil tag registry")
	}
	for i := range c.items {
		it := &c.items[i]
		for j, name := range it.Tags {
			if !reg.Has(name) {
				fix := fmt.Sprintf("declare %q in the tag registry", name)
				if sug, hasSug := reg.Nearest(name); hasSug {
					fix = fmt.Sprintf("did you mean %q? replace it or declare %q in the tag registry", sug, name)
				}
				return loaderr.Errorf(loaderr.Path("items", i, "tags", j), fix, "inventory: item %q uses undeclared tag %q", it.ID, name)
			}
		}
	}
	return nil
}

// def returns the stored definition for id without copying it; callers must not modify it.
func (c *Catalog) def(id string) (*ItemDef, bool) {
	i, ok := c.byID[id]
	if !ok {
		return nil, false
	}
	return &c.items[i], true
}

func validateDef(index int, d *ItemDef) error {
	base := loaderr.Path("items", index)
	if !validName(d.ID) {
		return loaderr.Errorf(loaderr.Join(base, "id"), "set id to a non-empty identifier without whitespace or control characters", "inventory: item %d has invalid id %q (want non-empty, no whitespace or control characters)", index, d.ID)
	}
	if d.MaxStack < 0 || d.MaxStack > MaxStackLimit {
		return loaderr.Errorf(loaderr.Join(base, "maxStack"), fmt.Sprintf("set maxStack to an integer in [1, %d] or omit it for 1", MaxStackLimit), "inventory: item %q maxStack %d must be in [1, %d] or omitted", d.ID, d.MaxStack, MaxStackLimit)
	}
	if d.Equip != "" && !validName(d.Equip) {
		return loaderr.Errorf(loaderr.Join(base, "equip"), "set equip to a slot kind without whitespace or control characters, or omit it", "inventory: item %q has invalid equip kind %q (want no whitespace or control characters)", d.ID, d.Equip)
	}
	for i, tag := range d.Tags {
		if strings.TrimSpace(tag) == "" {
			return loaderr.Errorf(loaderr.Join(base, "tags", i), "give the tag a non-empty name or remove it", "inventory: item %q tag %d is empty", d.ID, i)
		}
		if slices.Contains(d.Tags[:i], tag) {
			return loaderr.Errorf(loaderr.Join(base, "tags", i), "remove the duplicate tag", "inventory: item %q has duplicate tag %q", d.ID, tag)
		}
	}
	statNames := make([]string, 0, len(d.Stats))
	for name := range d.Stats {
		statNames = append(statNames, name)
	}
	slices.Sort(statNames)
	for _, name := range statNames {
		v := d.Stats[name]
		if strings.TrimSpace(name) == "" {
			return loaderr.Errorf(loaderr.Join(base, "stats", name), "give the stat a non-empty name", "inventory: item %q has an empty stat name", d.ID)
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return loaderr.Errorf(loaderr.Join(base, "stats", name), "set the stat to a finite number", "inventory: item %q stat %q is not finite", d.ID, name)
		}
	}
	dataNames := make([]string, 0, len(d.Data))
	for name := range d.Data {
		dataNames = append(dataNames, name)
	}
	slices.Sort(dataNames)
	for _, name := range dataNames {
		fieldPath := loaderr.Join(base, "data", name)
		if !validName(name) {
			return loaderr.Errorf(fieldPath, "give the data field a non-empty identifier without whitespace or control characters", "inventory: item %q has invalid data field name %q", d.ID, name)
		}
		if err := d.Data[name].validate(fieldPath, d.ID, name); err != nil {
			return err
		}
	}
	return nil
}

// validName reports whether s is a non-empty identifier without whitespace or control characters.
func validName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || r == unicode.ReplacementChar {
			return false
		}
	}
	return true
}
