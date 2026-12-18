package l10n

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"
	"unicode"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// StringTableVersion is the YAML string table schema version this package reads and writes.
const StringTableVersion = 1

// SchemaURL is where the JSON Schema of version 1 YAML string tables is published.
// EncodeYAML names it in a yaml-language-server comment on the first line so editors and AI tools validate and complete string table files as they are written.
const SchemaURL = "https://nsgo.games/schemas/l10n.v1.json"

// SchemaComment is the first line EncodeYAML writes: a YAML comment pointing a YAML language server at SchemaURL. ParseYAML ignores it like any other comment.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

// StringTable is a versioned YAML localization string table for one locale. A file looks like this:
//
//	# yaml-language-server: $schema=https://nsgo.games/schemas/l10n.v1.json
//	version: 1
//	locale: en
//	strings:
//	  hud.gold: "Gold: {gold, number}"
//	  hud.score: "Score: {score}"
//	  menu.play: Play
//	plurals:
//	  coins:
//	    zero: No coins
//	    one: "{count} coin"
//	    other: "{count} coins"
//
// Templates support plain {name} placeholders (Go default formatting), locale-aware styled placeholders {name, style} or {name, style, option} (where style is number, integer, percent, compact, list, or duration), inline CLDR plurals {n, plural, [offset:N] =0 {...} one {# ...} other {...}} (where # formats the plural count), select choices {g, select, female {...} male {...} other {...}}, arbitrary nesting of plural and select, and same-locale key references {@other.key} (cycles refused). Numeric styles accept an optional decimal digit count (0-15) and/or "latin" to keep ASCII digits; integer and duration accept "latin"; list accepts "and" or "or". Escaped braces at top level use {{ and }}.
//
// ParseYAML decodes it strictly and EncodeYAML writes it back in canonical form with sorted keys, so a table EncodeYAML wrote survives a load and save byte for byte.
type StringTable struct {
	// Version is the schema version; it must equal StringTableVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Locale is the normalized BCP-47 locale tag this table translates (for example "en" or "zh-Hans").
	Locale string `yaml:"locale" schema:"required,minLength=1"`
	// Strings maps message keys (such as "menu.play" or "hud.gold") to localized message templates. Templates support {name}, {name, style[, option]} (number, integer, percent, compact, list, duration), inline {n, plural, ... other {...}} with #, {g, select, ... other {...}}, nesting, and {@other.key} references.
	Strings map[string]string `yaml:"strings,omitempty"`
	// Plurals maps message keys to CLDR plural form templates (zero, one, two, few, many, other). Each form supports the same placeholder, inline plural/select, nesting, and {@key} reference syntax as strings.
	Plurals map[string]PluralForms `yaml:"plurals,omitempty"`
}

// fixYAMLStringTable is the fix for a YAML string table error that has no more specific one.
const fixYAMLStringTable = "write the string table as version: 1 with a normalized BCP-47 locale and optional strings and plurals maps"

// ParseYAML decodes and validates a versioned YAML string table. Unknown fields, invalid CLDR plural categories, duplicate keys, trailing YAML documents, YAML anchors/aliases/merge keys, null values, a missing or unsupported version, non-canonical locales, empty keys, keys defined in both strings and plurals, and empty plural entries are refused.
//
// Its errors are *loaderr.Error values that give the line and field of the problem and how to fix it; a caller that read data from a file names it with loaderr.WithFile.
func ParseYAML(data []byte) (*StringTable, error) {
	t, err := parseStringTable(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixYAMLStringTable)
	}
	return t, nil
}

func parseStringTable(data []byte) (*StringTable, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("l10n: empty string table")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("l10n: empty string table")
		}
		return nil, fmt.Errorf("l10n: decode string table: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("l10n: unexpected trailing YAML document in string table")
		}
		return nil, fmt.Errorf("l10n: decode string table: %w", err)
	}
	if err := checkNoStringTableYAMLReferences(&root); err != nil {
		return nil, err
	}
	t, err := decodeStringTableNode(&root)
	if err != nil {
		return nil, err
	}
	if err := ValidateStringTable(t); err != nil {
		return nil, err
	}
	return t, nil
}

func decodeStringTableNode(root *yaml.Node) (*StringTable, error) {
	doc := root
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return nil, errors.New("l10n: empty string table")
		}
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("l10n: decode string table: line %d: expected YAML mapping", doc.Line)
	}
	var t StringTable
	seenTop := [4]bool{}
	var versionNode *yaml.Node
	for i := 0; i+1 < len(doc.Content); i += 2 {
		kn, vn := doc.Content[i], doc.Content[i+1]
		if kn.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("l10n: decode string table: line %d: non-scalar key", kn.Line)
		}
		switch kn.Value {
		case "version":
			if seenTop[0] {
				return nil, fmt.Errorf("l10n: decode string table: line %d: duplicate key %q", kn.Line, kn.Value)
			}
			seenTop[0] = true
			if vn.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("l10n: decode string table: line %d: version must be an integer", vn.Line)
			}
			var v int
			if err := vn.Decode(&v); err != nil {
				return nil, fmt.Errorf("l10n: decode string table: %w", err)
			}
			t.Version = v
			versionNode = vn
		case "locale":
			if seenTop[1] {
				return nil, fmt.Errorf("l10n: decode string table: line %d: duplicate key %q", kn.Line, kn.Value)
			}
			seenTop[1] = true
			if vn.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("l10n: decode string table: line %d: locale must be a string", vn.Line)
			}
			if vn.ShortTag() != "!!null" {
				t.Locale = vn.Value
			}
		case "strings":
			if seenTop[2] {
				return nil, fmt.Errorf("l10n: decode string table: line %d: duplicate key %q", kn.Line, kn.Value)
			}
			seenTop[2] = true
			if vn.Kind == yaml.ScalarNode && vn.ShortTag() == "!!null" {
				continue
			}
			if vn.Kind != yaml.MappingNode {
				return nil, fmt.Errorf("l10n: decode string table: line %d: strings must be a mapping", vn.Line)
			}
			nEntries := len(vn.Content) / 2
			t.Strings = make(map[string]string, nEntries)
			for j := 0; j+1 < len(vn.Content); j += 2 {
				ek, ev := vn.Content[j], vn.Content[j+1]
				if ek.Kind != yaml.ScalarNode {
					return nil, fmt.Errorf("l10n: decode string table: line %d: non-scalar string key", ek.Line)
				}
				if _, dup := t.Strings[ek.Value]; dup {
					return nil, fmt.Errorf("l10n: decode string table: line %d: mapping key %q already defined", ek.Line, ek.Value)
				}
				if ev.Kind != yaml.ScalarNode {
					return nil, fmt.Errorf("l10n: decode string table: line %d: cannot unmarshal non-scalar into string", ev.Line)
				}
				if ev.ShortTag() == "!!null" {
					return nil, loaderr.Errorf(loaderr.Path("strings", ek.Value), "write a string value or remove the key", "l10n: string table key %q has null value", ek.Value)
				}
				t.Strings[ek.Value] = ev.Value
			}
		case "plurals":
			if seenTop[3] {
				return nil, fmt.Errorf("l10n: decode string table: line %d: duplicate key %q", kn.Line, kn.Value)
			}
			seenTop[3] = true
			if vn.Kind == yaml.ScalarNode && vn.ShortTag() == "!!null" {
				continue
			}
			if vn.Kind != yaml.MappingNode {
				return nil, fmt.Errorf("l10n: decode string table: line %d: plurals must be a mapping", vn.Line)
			}
			nEntries := len(vn.Content) / 2
			t.Plurals = make(map[string]PluralForms, nEntries)
			for j := 0; j+1 < len(vn.Content); j += 2 {
				ek, ev := vn.Content[j], vn.Content[j+1]
				if ek.Kind != yaml.ScalarNode {
					return nil, fmt.Errorf("l10n: decode string table: line %d: non-scalar plural key", ek.Line)
				}
				if _, dup := t.Plurals[ek.Value]; dup {
					return nil, fmt.Errorf("l10n: decode string table: line %d: mapping key %q already defined", ek.Line, ek.Value)
				}
				if ev.Kind != yaml.MappingNode {
					return nil, fmt.Errorf("l10n: decode string table: line %d: plural %q must be a mapping", ev.Line, ek.Value)
				}
				var pf PluralForms
				var seenCat [6]bool
				for f := 0; f+1 < len(ev.Content); f += 2 {
					fk, fv := ev.Content[f], ev.Content[f+1]
					if fk.Kind != yaml.ScalarNode {
						return nil, fmt.Errorf("l10n: decode string table: line %d: non-scalar plural form", fk.Line)
					}
					if fv.Kind != yaml.ScalarNode {
						return nil, fmt.Errorf("l10n: decode string table: line %d: plural form %q must be a string", fv.Line, fk.Value)
					}
					if fv.ShortTag() == "!!null" {
						return nil, loaderr.Errorf(loaderr.Path("plurals", ek.Value, fk.Value), "write a string template or omit the plural form", "l10n: string table plural %q form %q has null value", ek.Value, fk.Value)
					}
					switch fk.Value {
					case "zero":
						if seenCat[0] {
							return nil, fmt.Errorf("l10n: decode string table: line %d: mapping key %q already defined", fk.Line, fk.Value)
						}
						seenCat[0] = true
						pf.Zero = fv.Value
					case "one":
						if seenCat[1] {
							return nil, fmt.Errorf("l10n: decode string table: line %d: mapping key %q already defined", fk.Line, fk.Value)
						}
						seenCat[1] = true
						pf.One = fv.Value
					case "two":
						if seenCat[2] {
							return nil, fmt.Errorf("l10n: decode string table: line %d: mapping key %q already defined", fk.Line, fk.Value)
						}
						seenCat[2] = true
						pf.Two = fv.Value
					case "few":
						if seenCat[3] {
							return nil, fmt.Errorf("l10n: decode string table: line %d: mapping key %q already defined", fk.Line, fk.Value)
						}
						seenCat[3] = true
						pf.Few = fv.Value
					case "many":
						if seenCat[4] {
							return nil, fmt.Errorf("l10n: decode string table: line %d: mapping key %q already defined", fk.Line, fk.Value)
						}
						seenCat[4] = true
						pf.Many = fv.Value
					case "other":
						if seenCat[5] {
							return nil, fmt.Errorf("l10n: decode string table: line %d: mapping key %q already defined", fk.Line, fk.Value)
						}
						seenCat[5] = true
						pf.Other = fv.Value
					default:
						return nil, &loaderr.Error{
							Line:    fk.Line,
							Column:  fk.Column,
							Field:   loaderr.Path("plurals", ek.Value, fk.Value),
							Problem: fmt.Sprintf("l10n: decode string table: line %d: field %s not found in type l10n.PluralForms", fk.Line, fk.Value),
							Fix:     fixYAMLStringTable,
						}
					}
				}
				t.Plurals[ek.Value] = pf
			}
		default:
			return nil, &loaderr.Error{
				Line:    kn.Line,
				Column:  kn.Column,
				Field:   kn.Value,
				Problem: fmt.Sprintf("l10n: decode string table: line %d: field %s not found in type l10n.StringTable", kn.Line, kn.Value),
				Fix:     fixYAMLStringTable,
			}
		}
	}
	if versionNode != nil && t.Version == StringTableVersion {
		if want := strconv.Itoa(t.Version); versionNode.Value != want {
			return nil, loaderr.Errorf("version", "write the version as "+want, "l10n: string table version %q must be written as %s", versionNode.Value, want)
		}
	}
	return &t, nil
}

func checkNoStringTableYAMLReferences(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode {
		return &loaderr.Error{Line: n.Line, Column: n.Column, Problem: fmt.Sprintf("l10n: string table line %d: YAML aliases are not allowed", n.Line), Fix: fixYAMLReference}
	}
	if n.Anchor != "" {
		return &loaderr.Error{Line: n.Line, Column: n.Column, Problem: fmt.Sprintf("l10n: string table line %d: YAML anchors are not allowed", n.Line), Fix: fixYAMLReference}
	}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && c.Tag == "!!merge" {
			return &loaderr.Error{Line: c.Line, Column: c.Column, Problem: fmt.Sprintf("l10n: string table line %d: YAML merge keys are not allowed", c.Line), Fix: fixYAMLReference}
		}
		if err := checkNoStringTableYAMLReferences(c); err != nil {
			return err
		}
	}
	return nil
}

// ValidateStringTable checks t against the version 1 string table schema: version == StringTableVersion, canonical BCP-47 locale, valid non-empty keys with no overlap between Strings and Plurals, non-empty PluralForms entries, valid message template syntax (placeholders, styles, inline plural/select branches with required "other", and {@key} references), and acyclic {@key} references.
func ValidateStringTable(t *StringTable) error {
	if t == nil {
		return errors.New("l10n: nil string table")
	}
	switch t.Version {
	case StringTableVersion:
	case 0:
		return loaderr.Errorf("version", fixVersion, "l10n: string table is missing version (want %d)", StringTableVersion)
	default:
		return loaderr.Errorf("version", fixVersion, "l10n: unsupported string table version %d (want %d)", t.Version, StringTableVersion)
	}
	if err := checkCanonicalLocale(t.Locale); err != nil {
		return loaderr.Errorf("locale", fixLocale, "l10n: string table locale: %w", err)
	}
	for _, k := range sortedKeys(t.Strings) {
		if err := checkStringTableKey(k); err != nil {
			return loaderr.Errorf(loaderr.Path("strings", k), "give the entry a non-empty key without surrounding spaces or control characters", "l10n: string table strings: %w", err)
		}
		if err := ValidateTemplate(t.Strings[k]); err != nil {
			return loaderr.Errorf(loaderr.Path("strings", k), fixMessageTemplate, "l10n: string table strings %q: %w", k, err)
		}
	}
	for _, k := range sortedKeys(t.Plurals) {
		if err := checkStringTableKey(k); err != nil {
			return loaderr.Errorf(loaderr.Path("plurals", k), "give the entry a non-empty key without surrounding spaces or control characters", "l10n: string table plurals: %w", err)
		}
		if _, dup := t.Strings[k]; dup {
			return loaderr.Errorf(loaderr.Path("plurals", k), "keep each message key in either strings or plurals, not both", "l10n: string table key %q is defined in both strings and plurals", k)
		}
		forms := t.Plurals[k]
		if forms == (PluralForms{}) {
			return loaderr.Errorf(loaderr.Path("plurals", k), "provide at least one CLDR plural form such as other", "l10n: string table plural %q has no plural forms", k)
		}
		var phErr error
		forms.EachForm(func(cat PluralCategory, tmpl string) {
			if phErr != nil {
				return
			}
			if err := ValidateTemplate(tmpl); err != nil {
				phErr = loaderr.Errorf(loaderr.Path("plurals", k, cat.String()), fixMessageTemplate, "l10n: string table plural %q form %q: %w", k, cat, err)
			}
		})
		if phErr != nil {
			return phErr
		}
	}
	if err := checkStringTableRefCycles(t); err != nil {
		return err
	}
	return nil
}

func checkStringTableKey(key string) error {
	if key == "" {
		return errors.New("empty message key")
	}
	if strings.TrimSpace(key) != key {
		return fmt.Errorf("message key %q must not have surrounding spaces", key)
	}
	if strings.IndexFunc(key, unicode.IsControl) >= 0 {
		return fmt.Errorf("message key %q must not contain control characters", key)
	}
	return nil
}

// EncodeYAML validates t and writes it as deterministic 2-space YAML prefixed with SchemaComment: fields in schema order (version, locale, strings, plurals), map keys sorted lexicographically, and CLDR plural categories in canonical order (zero, one, two, few, many, other).
func EncodeYAML(t *StringTable) ([]byte, error) {
	if err := ValidateStringTable(t); err != nil {
		return nil, err
	}
	out := StringTable{
		Version: t.Version,
		Locale:  t.Locale,
	}
	if len(t.Strings) > 0 {
		out.Strings = maps.Clone(t.Strings)
	}
	if len(t.Plurals) > 0 {
		out.Plurals = maps.Clone(t.Plurals)
	}

	var buf bytes.Buffer
	buf.WriteString(SchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&out); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("l10n: encode string table: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("l10n: encode string table: %w", err)
	}
	return buf.Bytes(), nil
}

// LoadYAML parses a versioned YAML string table with ParseYAML and merges its entries into the table's locale. Nothing is merged when data is invalid.
//
// Errors about data are *loaderr.Error values that give the line and field of the problem and how to fix it; a caller that read data from a file names it with loaderr.WithFile.
func (c *Catalog) LoadYAML(data []byte) error {
	t, err := ParseYAML(data)
	if err != nil {
		return err
	}
	if err := c.applyStringTable(t, true); err != nil {
		return loaderr.Locate(err, "", data, fixYAMLStringTable)
	}
	return nil
}

// ApplyStringTable validates t and merges its string and plural entries into c under t.Locale. Nothing is merged when t is invalid or introduces a cyclic {@key} reference.
func (c *Catalog) ApplyStringTable(t *StringTable) error {
	return c.applyStringTable(t, false)
}

func (c *Catalog) applyStringTable(t *StringTable, validated bool) error {
	if !validated {
		if t == nil {
			return errors.New("l10n: nil string table")
		}
		switch t.Version {
		case StringTableVersion:
		case 0:
			return loaderr.Errorf("version", fixVersion, "l10n: string table is missing version (want %d)", StringTableVersion)
		default:
			return loaderr.Errorf("version", fixVersion, "l10n: unsupported string table version %d (want %d)", t.Version, StringTableVersion)
		}
		if err := checkCanonicalLocale(t.Locale); err != nil {
			return loaderr.Errorf("locale", fixLocale, "l10n: string table locale: %w", err)
		}
	}
	incoming := make(map[string]entry, len(t.Strings)+len(t.Plurals))
	for k, v := range t.Strings {
		if !validated {
			if err := checkStringTableKey(k); err != nil {
				return ValidateStringTable(t)
			}
		}
		pm, err := parseMessageIfComplex(v)
		if err != nil {
			if !validated {
				return ValidateStringTable(t)
			}
			return loaderr.Errorf(loaderr.Path("strings", k), fixMessageTemplate, "l10n: string table strings %q: %w", k, err)
		}
		incoming[k] = entry{text: v, parsed: pm}
	}
	for k, forms := range t.Plurals {
		if !validated {
			if err := checkStringTableKey(k); err != nil {
				return ValidateStringTable(t)
			}
			if _, dup := t.Strings[k]; dup {
				return ValidateStringTable(t)
			}
			if forms == (PluralForms{}) {
				return ValidateStringTable(t)
			}
		}
		pp, err := parsePluralFormsIfComplex(forms)
		if err != nil {
			if !validated {
				return ValidateStringTable(t)
			}
			return loaderr.Errorf(loaderr.Path("plurals", k), fixMessageTemplate, "l10n: string table plural %q: %w", k, err)
		}
		incoming[k] = entry{plural: &pluralEntry{forms: forms, parsed: pp}}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if err := checkMergedEntriesRefCycles(c.tables[t.Locale], incoming, func(key string, isPlural bool) string {
		if isPlural {
			return loaderr.Path("plurals", key)
		}
		return loaderr.Path("strings", key)
	}); err != nil {
		return err
	}
	if c.tables[t.Locale] == nil {
		c.tables[t.Locale] = incoming
		return nil
	}
	tbl := c.tables[t.Locale]
	maps.Copy(tbl, incoming)
	return nil
}

// StringTable returns a snapshot of locale's entries in c as a StringTable, and reports whether locale exists in c. The result shares no maps with c.
func (c *Catalog) StringTable(locale string) (*StringTable, bool) {
	loc := NormalizeLocale(locale)
	if loc == "" {
		return nil, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	tbl, ok := c.tables[loc]
	if !ok {
		return nil, false
	}
	out := &StringTable{
		Version: StringTableVersion,
		Locale:  loc,
	}
	for k, e := range tbl {
		if e.plural != nil {
			if out.Plurals == nil {
				out.Plurals = make(map[string]PluralForms)
			}
			out.Plurals[k] = e.plural.forms
		} else {
			if out.Strings == nil {
				out.Strings = make(map[string]string)
			}
			out.Strings[k] = e.text
		}
	}
	return out, true
}

// MarshalYAML encodes locale's entries in c with EncodeYAML. It returns an error when locale has no entries in c or is not a valid BCP-47 tag.
func (c *Catalog) MarshalYAML(locale string) ([]byte, error) {
	t, ok := c.StringTable(locale)
	if !ok {
		return nil, fmt.Errorf("l10n: locale %q not found in catalog", locale)
	}
	return EncodeYAML(t)
}
