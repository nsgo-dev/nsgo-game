package inventory

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tags"
	"go.yaml.in/yaml/v3"
)

const fixRecipes = "write the recipe book as version: 1 YAML with valid recipes, inputs, and outputs"

// RecipeFormatVersion is the recipe book YAML format version read by ParseRecipes and written by Book.Encode.
const RecipeFormatVersion = 1

// RecipeSchemaURL is the published draft-07 JSON Schema URL for version 1 recipe books.
const RecipeSchemaURL = "https://nsgo.games/schemas/recipes.v1.json"

var (
	// ErrUnknownRecipe reports a recipe ID a Book does not define.
	ErrUnknownRecipe = errors.New("inventory: unknown recipe")
	// ErrWrongStation reports a craft attempted at a station that does not satisfy the recipe's Station tag.
	ErrWrongStation = errors.New("inventory: recipe requires a different station")
)

// RecipeOutput is one output stack produced by a RecipeDef.
// Count 0 means 1 and is written by omitting count in YAML; ParseRecipes refuses an explicit "count: 0".
type RecipeOutput struct {
	// Item is the produced item's ID in the catalog.
	Item string `yaml:"item" schema:"required"`
	// Count is how many of the item are produced; 0 means 1.
	Count int `yaml:"count,omitempty" schema:"minimum=1"`
	// Data holds optional per-stack instance fields applied on top of the item's declared defaults.
	Data StackData `yaml:"data,omitempty"`
}

// Quantity returns Count, or 1 when Count is 0.
func (o RecipeOutput) Quantity() int {
	if o.Count <= 0 {
		return 1
	}
	return o.Count
}

// Stack converts o into a Stack with Count equal to o.Quantity() and a cloned Data map.
func (o RecipeOutput) Stack() Stack {
	return Stack{Item: o.Item, Count: o.Quantity(), Data: o.Data.Clone()}
}

func (o RecipeOutput) clone() RecipeOutput {
	o.Data = o.Data.Clone()
	return o
}

// RecipeDef defines one crafting recipe in a versioned Book.
type RecipeDef struct {
	// ID uniquely identifies the recipe within its Book.
	ID string `yaml:"id" schema:"required"`
	// Name is an optional display name or localization key.
	Name string `yaml:"name,omitempty"`
	// Description is optional longer display text or a localization key.
	Description string `yaml:"description,omitempty"`
	// Station is an optional station tag the game checks (such as "station.forge" or "campfire"); empty means craftable without a station.
	Station string `yaml:"station,omitempty"`
	// Time is how long the craft takes; 0 (omitted) means instant.
	Time time.Duration `yaml:"time,omitempty"`
	// Unlock is an optional unlock key the game checks (such as a blueprint or progression flag); empty means always unlocked.
	Unlock string `yaml:"unlock,omitempty"`
	// Inputs are the item or tag requirements consumed by the recipe; at least one is required.
	Inputs []Ingredient `yaml:"inputs" schema:"required,minItems=1"`
	// Outputs are the item stacks produced by the recipe; at least one is required.
	Outputs []RecipeOutput `yaml:"outputs" schema:"required,minItems=1"`
}

// MatchesStation reports whether a player at station may craft r.
// A recipe with an empty Station matches any station (including "").
// Otherwise station must equal r.Station or be a child tag under it (via tags.MatchesName).
func (r RecipeDef) MatchesStation(station string) bool {
	if r.Station == "" {
		return true
	}
	if station == "" {
		return false
	}
	return tags.MatchesName(station, r.Station)
}

func (r RecipeDef) clone() RecipeDef {
	r.Inputs = slices.Clone(r.Inputs)
	if r.Outputs != nil {
		outs := make([]RecipeOutput, len(r.Outputs))
		for i, o := range r.Outputs {
			outs[i] = o.clone()
		}
		r.Outputs = outs
	}
	return r
}

// RecipeBookDoc is the versioned YAML document layout of a crafting recipe Book.
type RecipeBookDoc struct {
	// Version is RecipeFormatVersion (1).
	Version int `yaml:"version" schema:"required,const=1"`
	// Recipes lists the crafting recipes in file order.
	Recipes []RecipeDef `yaml:"recipes"`
}

// CraftableRecipe is one recipe returned by Book.Craftable alongside how many times it can be made.
type CraftableRecipe struct {
	// Recipe is a copy of the craftable recipe definition.
	Recipe RecipeDef
	// Times is how many times the recipe can be crafted with the current containers (always >= 1).
	Times int
}

// Book is an immutable, validated collection of crafting recipes parsed from versioned YAML with ParseRecipes or built in code with NewBook.
type Book struct {
	recipes []RecipeDef
	byID    map[string]int
}

// NewBook validates defs and returns a Book holding copies of them in the given order.
func NewBook(defs ...RecipeDef) (*Book, error) {
	recipes := make([]RecipeDef, len(defs))
	for i, d := range defs {
		recipes[i] = d.clone()
	}
	return newBook(recipes)
}

func newBook(recipes []RecipeDef) (*Book, error) {
	byID := make(map[string]int, len(recipes))
	for i := range recipes {
		r := &recipes[i]
		if err := validateRecipeDef(i, r); err != nil {
			return nil, err
		}
		if _, dup := byID[r.ID]; dup {
			return nil, loaderr.Errorf(loaderr.Path("recipes", i, "id"), "give each recipe in the book a unique id", "inventory: duplicate recipe id %q", r.ID)
		}
		byID[r.ID] = i
	}
	return &Book{recipes: recipes, byID: byID}, nil
}

// ParseRecipes decodes a version 1 YAML recipe book and validates it.
// Unknown fields, duplicate recipe IDs, invalid inputs/outputs, explicit zero counts or durations, and trailing YAML documents are refused.
func ParseRecipes(data []byte) (*Book, error) {
	b, err := parseRecipes(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixRecipes)
	}
	return b, nil
}

func parseRecipes(data []byte) (*Book, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixRecipes, "inventory: empty recipe book")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc RecipeBookDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("inventory: decode recipe book: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in the recipe book; remove the trailing --- document", "inventory: unexpected trailing YAML document in recipe book")
		}
		return nil, fmt.Errorf("inventory: decode recipe book: %w", err)
	}
	if doc.Version != RecipeFormatVersion {
		return nil, loaderr.Errorf("version", fmt.Sprintf("set version to %d", RecipeFormatVersion), "inventory: unsupported recipe book version %d (want %d)", doc.Version, RecipeFormatVersion)
	}
	if err := refuseExplicitZeroRecipeFields(data); err != nil {
		return nil, err
	}
	yamlzero.Normalize(&doc)
	return newBook(doc.Recipes)
}

func refuseExplicitZeroRecipeFields(data []byte) error {
	var raw struct {
		Recipes []struct {
			ID     string         `yaml:"id"`
			Time   *time.Duration `yaml:"time"`
			Inputs []struct {
				Count *int `yaml:"count"`
			} `yaml:"inputs"`
			Outputs []struct {
				Count *int `yaml:"count"`
			} `yaml:"outputs"`
		} `yaml:"recipes"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("inventory: decode recipe book: %w", err)
	}
	for i, r := range raw.Recipes {
		if r.Time != nil && *r.Time == 0 {
			return loaderr.Errorf(loaderr.Path("recipes", i, "time"), "set time to a positive duration or omit it for instant crafts", "inventory: recipe %q time 0 must be positive or omitted", r.ID)
		}
		for j, in := range r.Inputs {
			if in.Count != nil && *in.Count == 0 {
				return loaderr.Errorf(loaderr.Path("recipes", i, "inputs", j, "count"), "set count to a positive integer or omit it for 1", "inventory: recipe %q input %d count 0 must be positive or omitted", r.ID, j)
			}
		}
		for j, out := range r.Outputs {
			if out.Count != nil && *out.Count == 0 {
				return loaderr.Errorf(loaderr.Path("recipes", i, "outputs", j, "count"), "set count to a positive integer or omit it for 1", "inventory: recipe %q output %d count 0 must be positive or omitted", r.ID, j)
			}
		}
	}
	return nil
}

func validateRecipeDef(index int, r *RecipeDef) error {
	base := loaderr.Path("recipes", index)
	if !validName(r.ID) {
		return loaderr.Errorf(loaderr.Join(base, "id"), "set id to a non-empty identifier without whitespace or control characters", "inventory: recipe %d has invalid id %q", index, r.ID)
	}
	if r.Station != "" && !validName(r.Station) {
		return loaderr.Errorf(loaderr.Join(base, "station"), "set station to a tag without whitespace or control characters, or omit it", "inventory: recipe %q has invalid station %q", r.ID, r.Station)
	}
	if r.Time < 0 {
		return loaderr.Errorf(loaderr.Join(base, "time"), "set time to a positive duration or omit it for instant crafts", "inventory: recipe %q time %v is negative", r.ID, r.Time)
	}
	if r.Unlock != "" && !validName(r.Unlock) {
		return loaderr.Errorf(loaderr.Join(base, "unlock"), "set unlock to a key without whitespace or control characters, or omit it", "inventory: recipe %q has invalid unlock key %q", r.ID, r.Unlock)
	}
	if len(r.Inputs) == 0 {
		return loaderr.Errorf(loaderr.Join(base, "inputs"), "add at least one input item or tag", "inventory: recipe %q has no inputs", r.ID)
	}
	for i, in := range r.Inputs {
		inPath := loaderr.Join(base, "inputs", i)
		if (in.Item == "" && in.Tag == "") || (in.Item != "" && in.Tag != "") {
			return loaderr.Errorf(inPath, "set exactly one of item or tag on each input", "inventory: recipe %q input %d must set exactly one of item or tag", r.ID, i)
		}
		if in.Item != "" && !validName(in.Item) {
			return loaderr.Errorf(loaderr.Join(inPath, "item"), "set item to an item id without whitespace or control characters", "inventory: recipe %q input %d has invalid item %q", r.ID, i, in.Item)
		}
		if in.Tag != "" && !validName(in.Tag) {
			return loaderr.Errorf(loaderr.Join(inPath, "tag"), "set tag to a tag name without whitespace or control characters", "inventory: recipe %q input %d has invalid tag %q", r.ID, i, in.Tag)
		}
		if in.Count < 0 || in.Count > MaxStackLimit {
			return loaderr.Errorf(loaderr.Join(inPath, "count"), fmt.Sprintf("set count to an integer in [1, %d] or omit it for 1", MaxStackLimit), "inventory: recipe %q input %d count %d is out of range", r.ID, i, in.Count)
		}
	}
	if len(r.Outputs) == 0 {
		return loaderr.Errorf(loaderr.Join(base, "outputs"), "add at least one output item", "inventory: recipe %q has no outputs", r.ID)
	}
	for i, out := range r.Outputs {
		outPath := loaderr.Join(base, "outputs", i)
		if !validName(out.Item) {
			return loaderr.Errorf(loaderr.Join(outPath, "item"), "set item to an item id without whitespace or control characters", "inventory: recipe %q output %d has invalid item %q", r.ID, i, out.Item)
		}
		if out.Count < 0 || out.Count > MaxStackLimit {
			return loaderr.Errorf(loaderr.Join(outPath, "count"), fmt.Sprintf("set count to an integer in [1, %d] or omit it for 1", MaxStackLimit), "inventory: recipe %q output %d count %d is out of range", r.ID, i, out.Count)
		}
		if err := validateRawStackData(loaderr.Join(outPath, "data"), out.Data); err != nil {
			return err
		}
	}
	return nil
}

// Encode writes the recipe book as deterministic 2-space YAML (recipes in book order, data keys sorted) that ParseRecipes reads back byte-identically.
func (b *Book) Encode() ([]byte, error) {
	if b == nil {
		return nil, errors.New("inventory: nil recipe book")
	}
	doc := RecipeBookDoc{
		Version: RecipeFormatVersion,
		Recipes: b.recipes,
	}
	if doc.Recipes == nil {
		doc.Recipes = []RecipeDef{}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(&doc)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("inventory: encode recipe book: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("inventory: encode recipe book: %w", err)
	}
	return buf.Bytes(), nil
}

// Recipe returns a copy of the recipe definition with the given ID.
func (b *Book) Recipe(id string) (RecipeDef, bool) {
	if b == nil {
		return RecipeDef{}, false
	}
	i, ok := b.byID[id]
	if !ok {
		return RecipeDef{}, false
	}
	return b.recipes[i].clone(), true
}

// Has reports whether the book defines id.
func (b *Book) Has(id string) bool {
	if b == nil {
		return false
	}
	_, ok := b.byID[id]
	return ok
}

// Recipes returns copies of every recipe definition in book order.
func (b *Book) Recipes() []RecipeDef {
	if b == nil {
		return nil
	}
	out := make([]RecipeDef, len(b.recipes))
	for i := range b.recipes {
		out[i] = b.recipes[i].clone()
	}
	return out
}

// Len returns the number of recipes in the book.
func (b *Book) Len() int {
	if b == nil {
		return 0
	}
	return len(b.recipes)
}

func (b *Book) def(id string) (*RecipeDef, bool) {
	if b == nil {
		return nil, false
	}
	i, ok := b.byID[id]
	if !ok {
		return nil, false
	}
	return &b.recipes[i], true
}

// ValidateCatalog checks that every item ID referenced by inputs and outputs exists in cat, and that every output's per-stack data conforms to that item's declared ItemDef.Data fields.
func (b *Book) ValidateCatalog(cat *Catalog) error {
	if b == nil {
		return loaderr.Errorf("", "pass a non-nil recipe Book", "inventory: nil recipe book")
	}
	if cat == nil {
		return loaderr.Errorf("", "pass a non-nil item Catalog", "inventory: nil catalog")
	}
	for i := range b.recipes {
		r := &b.recipes[i]
		for j, in := range r.Inputs {
			if in.Item != "" && !cat.Has(in.Item) {
				return loaderr.Errorf(loaderr.Path("recipes", i, "inputs", j, "item"), "name an item declared in the item catalog", "inventory: recipe %q input %d names unknown item %q", r.ID, j, in.Item)
			}
		}
		for j, out := range r.Outputs {
			def, ok := cat.def(out.Item)
			if !ok {
				return loaderr.Errorf(loaderr.Path("recipes", i, "outputs", j, "item"), "name an item declared in the item catalog", "inventory: recipe %q output %d names unknown item %q", r.ID, j, out.Item)
			}
			if _, err := def.resolveData(out.Data); err != nil {
				return loaderr.Errorf(loaderr.Path("recipes", i, "outputs", j, "data"), "use only data fields and values declared on the output item", "inventory: recipe %q output %d: %v", r.ID, j, err)
			}
		}
	}
	return nil
}

// ValidateTags checks that every station tag and tag input in b is declared in reg (or is an implied parent of a declared tag), returning a *loaderr.Error with a nearest-name suggestion on the first undeclared tag.
func (b *Book) ValidateTags(reg *tags.Registry) error {
	if b == nil {
		return loaderr.Errorf("", "pass a non-nil recipe Book", "inventory: nil recipe book")
	}
	if reg == nil {
		return loaderr.Errorf("", "pass a compiled tags.Registry", "inventory: nil tag registry")
	}
	checkTag := func(path, recipeID, kind, name string) error {
		if reg.Has(name) {
			return nil
		}
		fix := fmt.Sprintf("declare %q in the tag registry", name)
		if sug, hasSug := reg.Nearest(name); hasSug {
			fix = fmt.Sprintf("did you mean %q? replace it or declare %q in the tag registry", sug, name)
		}
		return loaderr.Errorf(path, fix, "inventory: recipe %q %s uses undeclared tag %q", recipeID, kind, name)
	}
	for i := range b.recipes {
		r := &b.recipes[i]
		if r.Station != "" {
			if err := checkTag(loaderr.Path("recipes", i, "station"), r.ID, "station", r.Station); err != nil {
				return err
			}
		}
		for j, in := range r.Inputs {
			if in.Tag != "" {
				if err := checkTag(loaderr.Path("recipes", i, "inputs", j, "tag"), r.ID, fmt.Sprintf("input %d", j), in.Tag); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Exchange builds an Exchange that crafts recipe id times times, consuming inputs from from and placing outputs into to (or from when to is empty).
func (b *Book) Exchange(id string, times int, from, to []*Container) (Exchange, error) {
	r, ok := b.def(id)
	if !ok {
		return Exchange{}, fmt.Errorf("%w: %q", ErrUnknownRecipe, id)
	}
	if times < 1 {
		return Exchange{}, fmt.Errorf("%w: times %d", ErrInvalidCount, times)
	}
	return exchangeForRecipe(r, times, from, to)
}

func exchangeForRecipe(r *RecipeDef, times int, from, to []*Container) (Exchange, error) {
	take := make([]Ingredient, len(r.Inputs))
	for i, in := range r.Inputs {
		q := in.Quantity()
		if q > math.MaxInt/times {
			return Exchange{}, fmt.Errorf("%w: input %d count overflow", ErrInvalidCount, i)
		}
		take[i] = Ingredient{Item: in.Item, Tag: in.Tag, Count: q * times}
	}
	give := make([]Stack, len(r.Outputs))
	for i, out := range r.Outputs {
		q := out.Quantity()
		if q > math.MaxInt/times {
			return Exchange{}, fmt.Errorf("%w: output %d count overflow", ErrInvalidCount, i)
		}
		give[i] = Stack{Item: out.Item, Count: q * times, Data: out.Data.Clone()}
	}
	return Exchange{From: from, To: to, Take: take, Give: give}, nil
}

// Plan dry-runs crafting recipe id once across from and to (defaulting to from when to is empty).
func (b *Book) Plan(id string, from, to []*Container) (Plan, error) {
	ex, err := b.Exchange(id, 1, from, to)
	if err != nil {
		return Plan{}, err
	}
	return ex.Plan()
}

// Craft applies recipe id once atomically across from and to (defaulting to from when to is empty).
func (b *Book) Craft(id string, from, to []*Container) (Plan, error) {
	ex, err := b.Exchange(id, 1, from, to)
	if err != nil {
		return Plan{}, err
	}
	return ex.Apply()
}

// Craftable lists every recipe in b matching station that can be crafted at least once using containers (for both inputs and outputs), together with how many times each recipe can be made, in book order.
// Recipes with an Unlock key are included so the caller can inspect Recipe.Unlock; use CraftableUnlocked to filter locked recipes directly.
func (b *Book) Craftable(containers []*Container, station string) []CraftableRecipe {
	return b.craftable(containers, station, nil, false)
}

// CraftableUnlocked behaves like Craftable, except recipes with a non-empty Unlock key are included only when unlocked != nil and unlocked(recipe.Unlock) returns true.
func (b *Book) CraftableUnlocked(containers []*Container, station string, unlocked func(key string) bool) []CraftableRecipe {
	return b.craftable(containers, station, unlocked, true)
}

func (b *Book) craftable(containers []*Container, station string, unlocked func(key string) bool, filterUnlock bool) []CraftableRecipe {
	if b == nil || len(containers) == 0 {
		return nil
	}
	var out []CraftableRecipe
	for i := range b.recipes {
		r := &b.recipes[i]
		if !r.MatchesStation(station) {
			continue
		}
		if filterUnlock && r.Unlock != "" && (unlocked == nil || !unlocked(r.Unlock)) {
			continue
		}
		times, err := maxCraftsDef(r, containers, nil)
		if err != nil || times <= 0 {
			continue
		}
		out = append(out, CraftableRecipe{Recipe: r.clone(), Times: times})
	}
	return out
}

// MaxCrafts returns how many times recipe id can be crafted with inputs from from and outputs placed into to (or from when to is empty).
func (b *Book) MaxCrafts(id string, from, to []*Container) (int, error) {
	r, ok := b.def(id)
	if !ok {
		return 0, fmt.Errorf("%w: %q", ErrUnknownRecipe, id)
	}
	return maxCraftsDef(r, from, to)
}

func maxCraftsDef(r *RecipeDef, from, to []*Container) (int, error) {
	ex1, err := exchangeForRecipe(r, 1, from, to)
	if err != nil {
		return 0, err
	}
	plan1, err := ex1.Plan()
	if err != nil {
		return 0, err
	}
	if !plan1.OK() {
		return 0, nil
	}

	// Compute an arithmetic upper bound from available matching items across deduplicated from containers.
	dedupFrom := make([]*Container, 0, len(from))
	seen := make(map[*Container]struct{}, len(from))
	for _, c := range from {
		if _, dup := seen[c]; dup {
			continue
		}
		seen[c] = struct{}{}
		dedupFrom = append(dedupFrom, c)
	}
	hi := math.MaxInt
	for _, in := range r.Inputs {
		have := 0
		for _, c := range dedupFrom {
			if in.Item != "" {
				have += c.Count(in.Item)
			} else {
				have += c.CountTag(in.Tag)
			}
		}
		bound := have / in.Quantity()
		if bound < hi {
			hi = bound
		}
	}
	if hi <= 1 {
		return hi, nil
	}

	// For small upper bounds, simulate sequentially on shadows for exact slot-freeing fidelity.
	if hi <= 16 {
		return sequentialMaxCrafts(r, hi, from, to)
	}

	// Binary search on [1, hi] for large craft counts.
	lo := 1
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		ex, err := exchangeForRecipe(r, mid, from, to)
		if err != nil {
			hi = mid - 1
			continue
		}
		p, err := ex.Plan()
		if err != nil || !p.OK() {
			hi = mid - 1
		} else {
			lo = mid
		}
	}
	return lo, nil
}

func sequentialMaxCrafts(r *RecipeDef, limit int, from, to []*Container) (int, error) {
	toContainers := to
	if len(toContainers) == 0 {
		toContainers = from
	}
	shadowMap := make(map[*Container]*Container, len(from)+len(toContainers))
	cloneList := func(list []*Container) []*Container {
		out := make([]*Container, len(list))
		for i, c := range list {
			sh, ok := shadowMap[c]
			if !ok {
				sh = c.cloneShadow()
				shadowMap[c] = sh
			}
			out[i] = sh
		}
		return out
	}
	shFrom := cloneList(from)
	shTo := cloneList(toContainers)
	ex, err := exchangeForRecipe(r, 1, shFrom, shTo)
	if err != nil {
		return 0, err
	}
	count := 0
	for count < limit {
		if _, err := ex.Apply(); err != nil {
			break
		}
		count++
	}
	return count, nil
}
