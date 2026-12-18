package roomstate

import (
	"bytes"
	"fmt"
	"go/token"
	"hash/fnv"
	"io"
	"io/fs"
	"math"
	"os"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay/wire"
	"go.yaml.in/yaml/v3"
)

// CurrentVersion is the room state schema YAML format version this package reads and writes.
const CurrentVersion = 1

// SchemaURL is where the JSON Schema of version 1 room state schema files (*.roomstate.yaml) is published.
const SchemaURL = "https://nsgo.games/schemas/roomstate.v1.json"

// SchemaComment is the yaml-language-server header line Encode writes at the top of a room state schema file.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

// ViewName selects a field's visibility in a *.roomstate.yaml schema file.
type ViewName string

const (
	// ViewNameAll makes a field visible to every viewer.
	ViewNameAll ViewName = "all"
	// ViewNameOwner makes a field visible only to the viewer matching its owner context.
	ViewNameOwner ViewName = "owner"
	// ViewNameTeam makes a field visible only to viewers matching its team context.
	ViewNameTeam ViewName = "team"
	// ViewNameServer keeps a field on the server; it is never encoded onto the wire.
	ViewNameServer ViewName = "server"
)

// Schema is the root of a versioned *.roomstate.yaml document describing replicated room state structs, collections, enums, and per-field visibility views.
type Schema struct {
	// Version is the schema format version; it must equal CurrentVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Package is the Go package name emitted by GenerateGo when GenerateOptions.Package is empty.
	Package string `yaml:"package" schema:"required,minLength=1"`
	// Root names the top-level StructDef that represents the room's replicated state tree.
	Root string `yaml:"root" schema:"required,minLength=1"`
	// Order is the byte order for multi-byte integer and float wire fields ("be" or "le"; defaults to "be" when omitted).
	Order wire.ByteOrder `yaml:"order,omitempty" schema:"enum=be|le"`
	// Enums declares named integer enumerations validated on decode.
	Enums []EnumDef `yaml:"enums,omitempty"`
	// Structs declares the root and nested replicated state structs.
	Structs []StructDef `yaml:"structs" schema:"required,minItems=1"`
}

// EnumDef declares a named integer enumeration validated on wire decode.
type EnumDef struct {
	// Name is the exported Go type name of the enum, in PascalCase.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Doc is an optional comment emitted on the generated Go enum type.
	Doc string `yaml:"doc,omitempty"`
	// Type is the underlying unsigned integer wire type ("u8", "u16", "u32", "u64", or "uvarint").
	Type string `yaml:"type" schema:"required,enum=u8|u16|u32|u64|uvarint"`
	// Values lists the enum's named members and their wire integer values.
	Values []EnumValueDef `yaml:"values" schema:"required,minItems=1"`
}

// EnumValueDef is one named member of an EnumDef.
type EnumValueDef struct {
	// Name is the member name, appended to the enum type name to form the Go constant.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Value is the unsigned wire integer value of the member.
	Value uint64 `yaml:"value"`
	// Doc is an optional comment emitted on the generated Go constant.
	Doc string `yaml:"doc,omitempty"`
}

// StructDef declares a replicated state struct and its ordered fields.
type StructDef struct {
	// Name is the exported Go struct name, in PascalCase.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Doc is an optional comment emitted on the generated Go struct.
	Doc string `yaml:"doc,omitempty"`
	// OwnerField optionally names a string field on this struct whose runtime value sets the dynamic owner context for view: owner fields inside this struct.
	OwnerField string `yaml:"ownerField,omitempty" schema:"minLength=1"`
	// TeamField optionally names a string field on this struct whose runtime value sets the dynamic team context for view: team fields inside this struct.
	TeamField string `yaml:"teamField,omitempty" schema:"minLength=1"`
	// Fields lists the struct's replicated fields in deterministic schema order.
	Fields []FieldDef `yaml:"fields" schema:"required,minItems=1"`
}

// FieldDef declares one typed, view-scoped field of a StructDef.
type FieldDef struct {
	// Name is the field name (snake_case or lowerCamelCase); codegen converts it to an exported Go identifier.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Doc is an optional comment emitted on the generated Go accessors.
	Doc string `yaml:"doc,omitempty"`
	// Type is a wire primitive ("u8", "u16", "u32", "u64", "i8", "i16", "i32", "i64", "uvarint", "svarint", "bool", "f32", "f64", "bytes", "string"), a collection ("list", "map"), or the name of a declared EnumDef or StructDef.
	Type string `yaml:"type" schema:"required,minLength=1"`
	// Of is the element type when Type is "list" or the value type when Type is "map" (map keys are always strings). It must be a primitive, declared EnumDef, or declared StructDef.
	Of string `yaml:"of,omitempty" schema:"minLength=1"`
	// View controls which viewers may receive this field ("all", "owner", "team", or "server"; defaults to "all" when omitted).
	View ViewName `yaml:"view,omitempty" schema:"enum=all|owner|team|server"`
	// Owner sets an optional static owner ID for view: owner fields, overriding any inherited owner context.
	Owner string `yaml:"owner,omitempty"`
	// Team sets an optional static team ID for view: team fields, overriding any inherited team context.
	Team string `yaml:"team,omitempty"`
	// OwnerFromKey, valid only on type: map, uses each entry's map key as the dynamic owner context for view: owner filtering on the entry and its nested fields.
	OwnerFromKey bool `yaml:"ownerFromKey,omitempty"`
	// TeamFromKey, valid only on type: map, uses each entry's map key as the dynamic team context for view: team filtering on the entry and its nested fields.
	TeamFromKey bool `yaml:"teamFromKey,omitempty"`
	// MaxLength caps the decoded byte length (for string/bytes) or entry count (for list/map) on the wire; 0 uses the package safety default.
	MaxLength int `yaml:"maxLength,omitempty" schema:"minimum=0"`
}

// Parse decodes and validates a *.roomstate.yaml document, refusing unknown fields, duplicate keys, missing or unsupported versions, type/view mistakes, and struct cycles.
func Parse(data []byte) (*Schema, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(loaderr.Errorf("", "write a versioned room state schema YAML document", "room state schema is empty"), "", data, "")
	}
	var root yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&root); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("roomstate: decode: %w", err), "", data, "check the YAML syntax and field names in the room state schema")
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(loaderr.Errorf("", "keep one YAML document per room state schema file", "unexpected trailing YAML document"), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("roomstate: decode: %w", err), "", data, "remove trailing YAML content after the room state schema")
	}
	if err := checkDuplicateKeys(&root, ""); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}

	var s Schema
	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	if err := strict.Decode(&s); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("roomstate: decode: %w", err), "", data, "check the YAML syntax and field names in the room state schema")
	}
	if err := Validate(&s); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &s, nil
}

// LoadFile reads, parses, and validates a *.roomstate.yaml file from disk.
func LoadFile(path string) (*Schema, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := Parse(data)
	if err != nil {
		return nil, loaderr.Locate(err, path, data, "")
	}
	return s, nil
}

// LoadFS reads, parses, and validates a *.roomstate.yaml file from fsys.
func LoadFS(fsys fs.FS, name string) (*Schema, error) {
	data, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	s, err := Parse(data)
	if err != nil {
		return nil, loaderr.Locate(err, name, data, "")
	}
	return s, nil
}

// Encode validates s and marshals it to canonical, deterministic YAML preceded by SchemaComment.
func Encode(s *Schema) ([]byte, error) {
	if err := Validate(s); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(SchemaComment)
	buf.WriteByte('\n')
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(s); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func checkDuplicateKeys(n *yaml.Node, prefix string) error {
	if n == nil {
		return nil
	}
	switch n.Kind {
	case yaml.DocumentNode:
		for _, c := range n.Content {
			if err := checkDuplicateKeys(c, prefix); err != nil {
				return err
			}
		}
	case yaml.MappingNode:
		seen := make(map[string]struct{}, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			v := n.Content[i+1]
			at := loaderr.Join(prefix, k.Value)
			if _, dup := seen[k.Value]; dup {
				return &loaderr.Error{
					Field:   at,
					Line:    k.Line,
					Column:  k.Column,
					Problem: fmt.Sprintf("duplicate key %q", k.Value),
					Fix:     "remove the duplicate key",
				}
			}
			seen[k.Value] = struct{}{}
			if err := checkDuplicateKeys(v, at); err != nil {
				return err
			}
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			if err := checkDuplicateKeys(c, pathIndex(prefix, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func pathIndex(prefix string, i int) string {
	if prefix == "" {
		return loaderr.Path(i)
	}
	return fmt.Sprintf("%s[%d]", prefix, i)
}

// Validate checks every structural, typing, visibility, and cycle-freedom invariant of s.
func Validate(s *Schema) error {
	if s == nil {
		return loaderr.Errorf("", "provide a non-nil room state schema", "room state schema is nil")
	}
	if s.Version != CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", CurrentVersion), "unsupported room state schema version %d (want %d)", s.Version, CurrentVersion)
	}
	if !isGoIdent(s.Package) || s.Package == "_" || token.Lookup(s.Package) != token.IDENT {
		return loaderr.Errorf("package", "use a valid Go package identifier (for example, cardgame)", "invalid package name %q", s.Package)
	}
	if s.Order != "" && s.Order != wire.OrderBig && s.Order != wire.OrderLittle {
		return loaderr.Errorf("order", `use "be" or "le"`, "invalid byte order %q", s.Order)
	}
	if len(s.Structs) == 0 {
		return loaderr.Errorf("structs", "declare at least one struct in structs", "schema declares no structs")
	}

	enums := make(map[string]EnumDef, len(s.Enums))
	structs := make(map[string]StructDef, len(s.Structs))

	for i, en := range s.Enums {
		at := loaderr.Path("enums", i)
		if !isExportedIdent(en.Name) || token.Lookup(en.Name) != token.IDENT {
			return loaderr.Errorf(loaderr.Join(at, "name"), "use an exported PascalCase identifier", "invalid enum name %q", en.Name)
		}
		if isBuiltinType(en.Name) {
			return loaderr.Errorf(loaderr.Join(at, "name"), "choose an enum name distinct from built-in types", "enum name %q collides with built-in type", en.Name)
		}
		if _, dup := enums[en.Name]; dup {
			return loaderr.Errorf(loaderr.Join(at, "name"), "give each enum a unique name", "duplicate enum %q", en.Name)
		}
		maxVal, ok := unsignedTypeMax(en.Type)
		if !ok {
			return loaderr.Errorf(loaderr.Join(at, "type"), `use "u8", "u16", "u32", "u64", or "uvarint"`, "invalid enum type %q", en.Type)
		}
		if len(en.Values) == 0 {
			return loaderr.Errorf(loaderr.Join(at, "values"), "declare at least one enum value", "enum %q has no values", en.Name)
		}
		seenNames := make(map[string]struct{}, len(en.Values))
		seenVals := make(map[uint64]string, len(en.Values))
		for j, v := range en.Values {
			vat := pathIndex(loaderr.Join(at, "values"), j)
			if !isGoIdent(v.Name) {
				return loaderr.Errorf(loaderr.Join(vat, "name"), "use a valid identifier", "invalid enum value name %q", v.Name)
			}
			goMember := toExportedIdent(v.Name)
			if !isExportedIdent(goMember) || token.Lookup(goMember) != token.IDENT {
				return loaderr.Errorf(loaderr.Join(vat, "name"), "use a valid identifier containing letters", "invalid enum value name %q", v.Name)
			}
			if _, dup := seenNames[goMember]; dup {
				return loaderr.Errorf(loaderr.Join(vat, "name"), "give each enum value a unique name", "duplicate enum value name %q in %q", v.Name, en.Name)
			}
			seenNames[goMember] = struct{}{}
			if v.Value > maxVal {
				return loaderr.Errorf(loaderr.Join(vat, "value"), fmt.Sprintf("keep value within %s range (0..%d)", en.Type, maxVal), "enum value %d overflows %s", v.Value, en.Type)
			}
			if prev, dup := seenVals[v.Value]; dup {
				return loaderr.Errorf(loaderr.Join(vat, "value"), "assign each enum member a distinct integer value", "duplicate enum value %d in %q (already used by %q)", v.Value, en.Name, prev)
			}
			seenVals[v.Value] = v.Name
		}
		enums[en.Name] = en
	}

	for i, st := range s.Structs {
		at := loaderr.Path("structs", i)
		if !isExportedIdent(st.Name) || token.Lookup(st.Name) != token.IDENT {
			return loaderr.Errorf(loaderr.Join(at, "name"), "use an exported PascalCase identifier", "invalid struct name %q", st.Name)
		}
		if isBuiltinType(st.Name) {
			return loaderr.Errorf(loaderr.Join(at, "name"), "choose a struct name distinct from built-in types", "struct name %q collides with built-in type", st.Name)
		}
		if _, dup := enums[st.Name]; dup {
			return loaderr.Errorf(loaderr.Join(at, "name"), "choose a name distinct from declared enums", "struct %q collides with enum of the same name", st.Name)
		}
		if _, dup := structs[st.Name]; dup {
			return loaderr.Errorf(loaderr.Join(at, "name"), "give each struct a unique name", "duplicate struct %q", st.Name)
		}
		if len(st.Fields) == 0 {
			return loaderr.Errorf(loaderr.Join(at, "fields"), "declare at least one field on the struct", "struct %q has no fields", st.Name)
		}
		structs[st.Name] = st
	}

	if s.Root == "" {
		return loaderr.Errorf("root", "name the root struct declared under structs", "root struct name is required")
	}
	if _, ok := structs[s.Root]; !ok {
		return loaderr.Errorf("root", "reference a struct declared under structs", "unknown root struct %q", s.Root)
	}

	// Track all generated top-level exported Go symbols to prevent compile-time collisions.
	topLevel := make(map[string]string, len(s.Enums)*4+len(s.Structs)*6)
	claimTop := func(path, sym, owner string) error {
		if prev, dup := topLevel[sym]; dup {
			return loaderr.Errorf(path, "rename the conflicting enum, struct, or field so generated Go identifiers are unique", "generated Go identifier %q (%s) collides with %s", sym, owner, prev)
		}
		topLevel[sym] = owner
		return nil
	}
	for i, en := range s.Enums {
		at := loaderr.Path("enums", i)
		if err := claimTop(loaderr.Join(at, "name"), en.Name, fmt.Sprintf("enum %s", en.Name)); err != nil {
			return err
		}
		for j, v := range en.Values {
			vat := pathIndex(loaderr.Join(at, "values"), j)
			constName := en.Name + toExportedIdent(v.Name)
			if err := claimTop(loaderr.Join(vat, "name"), constName, fmt.Sprintf("enum value %s.%s", en.Name, v.Name)); err != nil {
				return err
			}
		}
	}
	for i, st := range s.Structs {
		at := loaderr.Path("structs", i)
		if err := claimTop(loaderr.Join(at, "name"), st.Name, fmt.Sprintf("struct %s", st.Name)); err != nil {
			return err
		}
		if err := claimTop(loaderr.Join(at, "name"), st.Name+"Field", fmt.Sprintf("field enum for struct %s", st.Name)); err != nil {
			return err
		}
		if err := claimTop(loaderr.Join(at, "name"), "New"+st.Name, fmt.Sprintf("constructor for struct %s", st.Name)); err != nil {
			return err
		}
	}

	for i, st := range s.Structs {
		sat := loaderr.Path("structs", i)
		seenGoNames := make(map[string]struct{}, len(st.Fields))
		seenMethods := make(map[string]string, len(st.Fields)*3)
		fieldByName := make(map[string]FieldDef, len(st.Fields))

		for j, f := range st.Fields {
			fat := pathIndex(loaderr.Join(sat, "fields"), j)
			if !isGoIdent(f.Name) {
				return loaderr.Errorf(loaderr.Join(fat, "name"), "use a valid field identifier (snake_case or lowerCamelCase)", "invalid field name %q in struct %q", f.Name, st.Name)
			}
			goName := toExportedIdent(f.Name)
			if !isExportedIdent(goName) || token.Lookup(goName) != token.IDENT {
				return loaderr.Errorf(loaderr.Join(fat, "name"), "use a valid field identifier containing letters", "invalid field name %q in struct %q", f.Name, st.Name)
			}
			if isReservedStructMethod(goName) {
				return loaderr.Errorf(loaderr.Join(fat, "name"), "choose a field name that does not collide with generated struct methods", "field %q (%s) collides with a generated method on %q", f.Name, goName, st.Name)
			}
			if _, dup := seenGoNames[goName]; dup {
				return loaderr.Errorf(loaderr.Join(fat, "name"), "give each field a unique name", "duplicate field %q in struct %q", f.Name, st.Name)
			}
			seenGoNames[goName] = struct{}{}
			fieldByName[f.Name] = f

			if err := validateField(fat, st.Name, f, enums, structs); err != nil {
				return err
			}

			// Check generated methods on st for cross-field collisions (e.g. foo vs set_foo / on_foo_change).
			methodNames := []string{goName}
			if f.Type != "list" && f.Type != "map" {
				methodNames = append(methodNames, "Set"+goName)
				if _, isStructField := structs[f.Type]; !isStructField {
					methodNames = append(methodNames, "On"+goName+"Change")
				}
			}
			for _, mn := range methodNames {
				if isReservedStructMethod(mn) {
					return loaderr.Errorf(loaderr.Join(fat, "name"), "choose a field name whose generated accessors do not collide with reserved struct methods", "generated method %s.%s for field %q collides with a reserved method", st.Name, mn, f.Name)
				}
				if prev, dup := seenMethods[mn]; dup {
					return loaderr.Errorf(loaderr.Join(fat, "name"), "rename the field so its generated getter, setter, and listener methods are unique", "generated method %s.%s for field %q collides with %s", st.Name, mn, f.Name, prev)
				}
				seenMethods[mn] = fmt.Sprintf("field %q", f.Name)
			}

			// Claim field-level top-level exported symbols.
			if err := claimTop(loaderr.Join(fat, "name"), st.Name+"Field"+goName, fmt.Sprintf("field constant %s.%s", st.Name, f.Name)); err != nil {
				return err
			}
			if f.Type == "list" {
				if err := claimTop(loaderr.Join(fat, "name"), st.Name+goName+"List", fmt.Sprintf("list wrapper for %s.%s", st.Name, f.Name)); err != nil {
					return err
				}
			} else if f.Type == "map" {
				if err := claimTop(loaderr.Join(fat, "name"), st.Name+goName+"Map", fmt.Sprintf("map wrapper for %s.%s", st.Name, f.Name)); err != nil {
					return err
				}
			}
		}

		if st.OwnerField != "" {
			of, ok := fieldByName[st.OwnerField]
			if !ok {
				return loaderr.Errorf(loaderr.Join(sat, "ownerField"), "reference a string field declared on this struct", "ownerField %q is not a field of struct %q", st.OwnerField, st.Name)
			}
			if of.Type != "string" {
				return loaderr.Errorf(loaderr.Join(sat, "ownerField"), "point ownerField at a field of type string", "ownerField %q on struct %q has type %q, want string", st.OwnerField, st.Name, of.Type)
			}
		}
		if st.TeamField != "" {
			tf, ok := fieldByName[st.TeamField]
			if !ok {
				return loaderr.Errorf(loaderr.Join(sat, "teamField"), "reference a string field declared on this struct", "teamField %q is not a field of struct %q", st.TeamField, st.Name)
			}
			if tf.Type != "string" {
				return loaderr.Errorf(loaderr.Join(sat, "teamField"), "point teamField at a field of type string", "teamField %q on struct %q has type %q, want string", st.TeamField, st.Name, tf.Type)
			}
		}
	}

	if err := detectStructCycles(s.Structs, structs); err != nil {
		return err
	}
	return nil
}

func validateField(fat, structName string, f FieldDef, enums map[string]EnumDef, structs map[string]StructDef) error {
	if f.View != "" && f.View != ViewNameAll && f.View != ViewNameOwner && f.View != ViewNameTeam && f.View != ViewNameServer {
		return loaderr.Errorf(loaderr.Join(fat, "view"), `use "all", "owner", "team", or "server"`, "invalid view %q on %s.%s", f.View, structName, f.Name)
	}
	if f.MaxLength < 0 {
		return loaderr.Errorf(loaderr.Join(fat, "maxLength"), "use a non-negative maxLength", "negative maxLength %d on %s.%s", f.MaxLength, structName, f.Name)
	}
	if f.Owner != "" && f.View != ViewNameOwner {
		return loaderr.Errorf(loaderr.Join(fat, "owner"), `set view: owner when specifying a static owner`, "static owner on %s.%s requires view: owner", structName, f.Name)
	}
	if f.Team != "" && f.View != ViewNameTeam {
		return loaderr.Errorf(loaderr.Join(fat, "team"), `set view: team when specifying a static team`, "static team on %s.%s requires view: team", structName, f.Name)
	}

	switch f.Type {
	case "list", "map":
		if f.Of == "" {
			return loaderr.Errorf(loaderr.Join(fat, "of"), fmt.Sprintf("specify element type with of for %s field %q", f.Type, f.Name), "%s field %s.%s requires of", f.Type, structName, f.Name)
		}
		if f.Of == "list" || f.Of == "map" {
			return loaderr.Errorf(loaderr.Join(fat, "of"), "wrap nested collections in a named struct", "%s field %s.%s cannot directly contain %q", f.Type, structName, f.Name, f.Of)
		}
		if !isValueType(f.Of, enums, structs) {
			return loaderr.Errorf(loaderr.Join(fat, "of"), "use a primitive type, declared enum, or declared struct", "unknown element type %q on %s.%s", f.Of, structName, f.Name)
		}
		if f.Type == "list" {
			if f.OwnerFromKey {
				return loaderr.Errorf(loaderr.Join(fat, "ownerFromKey"), "ownerFromKey is only valid on map fields", "ownerFromKey is not allowed on list field %s.%s", structName, f.Name)
			}
			if f.TeamFromKey {
				return loaderr.Errorf(loaderr.Join(fat, "teamFromKey"), "teamFromKey is only valid on map fields", "teamFromKey is not allowed on list field %s.%s", structName, f.Name)
			}
		} else {
			if f.OwnerFromKey && f.TeamFromKey {
				return loaderr.Errorf(loaderr.Join(fat, "teamFromKey"), "set at most one of ownerFromKey or teamFromKey on a map field", "map field %s.%s cannot set both ownerFromKey and teamFromKey", structName, f.Name)
			}
			if f.OwnerFromKey && f.Owner != "" {
				return loaderr.Errorf(loaderr.Join(fat, "ownerFromKey"), "do not combine ownerFromKey with a static owner", "map field %s.%s sets both owner and ownerFromKey", structName, f.Name)
			}
			if f.TeamFromKey && f.Team != "" {
				return loaderr.Errorf(loaderr.Join(fat, "teamFromKey"), "do not combine teamFromKey with a static team", "map field %s.%s sets both team and teamFromKey", structName, f.Name)
			}
		}
	default:
		if f.Of != "" {
			return loaderr.Errorf(loaderr.Join(fat, "of"), "remove of from non-collection field", "of is only valid on list and map fields (%s.%s has type %q)", structName, f.Name, f.Type)
		}
		if f.OwnerFromKey {
			return loaderr.Errorf(loaderr.Join(fat, "ownerFromKey"), "remove ownerFromKey from non-map field", "ownerFromKey is only valid on map fields (%s.%s)", structName, f.Name)
		}
		if f.TeamFromKey {
			return loaderr.Errorf(loaderr.Join(fat, "teamFromKey"), "remove teamFromKey from non-map field", "teamFromKey is only valid on map fields (%s.%s)", structName, f.Name)
		}
		if f.MaxLength > 0 && f.Type != "string" && f.Type != "bytes" {
			return loaderr.Errorf(loaderr.Join(fat, "maxLength"), "use maxLength only on string, bytes, list, or map fields", "maxLength is not valid on %s.%s of type %q", structName, f.Name, f.Type)
		}
		if !isValueType(f.Type, enums, structs) {
			return loaderr.Errorf(loaderr.Join(fat, "type"), "use a built-in primitive, list, map, declared enum, or declared struct", "unknown type %q on %s.%s", f.Type, structName, f.Name)
		}
	}
	return nil
}

func detectStructCycles(list []StructDef, structs map[string]StructDef) error {
	// 0 = unvisited, 1 = visiting, 2 = done
	state := make(map[string]uint8, len(list))
	indexByName := make(map[string]int, len(list))
	for i, st := range list {
		indexByName[st.Name] = i
	}
	var stack []string
	var visit func(name string) error
	visit = func(name string) error {
		state[name] = 1
		stack = append(stack, name)
		st := structs[name]
		sat := loaderr.Path("structs", indexByName[name])
		for j, f := range st.Fields {
			target := ""
			if _, ok := structs[f.Type]; ok {
				target = f.Type
			} else if (f.Type == "list" || f.Type == "map") && f.Of != "" {
				if _, ok := structs[f.Of]; ok {
					target = f.Of
				}
			}
			if target == "" {
				continue
			}
			switch state[target] {
			case 1:
				cycle := append(append([]string(nil), stack...), target)
				return loaderr.Errorf(
					pathIndex(loaderr.Join(sat, "fields"), j),
					"break the struct reference cycle so room state forms a finite tree",
					"struct reference cycle: %s", strings.Join(cycle, " -> "),
				)
			case 0:
				if err := visit(target); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[name] = 2
		return nil
	}
	for _, st := range list {
		if state[st.Name] == 0 {
			if err := visit(st.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// SchemaHash computes a deterministic 64-bit FNV-1a fingerprint of a validated Schema's wire layout.
// Clients and servers compare SchemaHash in snapshot and delta headers to reject incompatible schemas.
func SchemaHash(s *Schema) uint64 {
	h := fnv.New64a()
	writeStr := func(v string) {
		var lenBuf [8]byte
		l := uint64(len(v))
		for i := range 8 {
			lenBuf[i] = byte(l >> (8 * i))
		}
		_, _ = h.Write(lenBuf[:])
		_, _ = h.Write([]byte(v))
	}
	writeU64 := func(v uint64) {
		var buf [8]byte
		for i := range 8 {
			buf[i] = byte(v >> (8 * i))
		}
		_, _ = h.Write(buf[:])
	}
	writeBool := func(b bool) {
		if b {
			_, _ = h.Write([]byte{1})
		} else {
			_, _ = h.Write([]byte{0})
		}
	}

	writeStr("nsgo.roomstate.v1")
	if s == nil {
		return h.Sum64()
	}
	writeU64(uint64(s.Version))
	order := s.Order
	if order == "" {
		order = wire.OrderBig
	}
	writeStr(string(order))
	writeStr(s.Root)

	writeU64(uint64(len(s.Enums)))
	for _, en := range s.Enums {
		writeStr(en.Name)
		writeStr(en.Type)
		writeU64(uint64(len(en.Values)))
		for _, v := range en.Values {
			writeStr(v.Name)
			writeU64(v.Value)
		}
	}

	writeU64(uint64(len(s.Structs)))
	for _, st := range s.Structs {
		writeStr(st.Name)
		writeStr(st.OwnerField)
		writeStr(st.TeamField)
		writeU64(uint64(len(st.Fields)))
		for _, f := range st.Fields {
			writeStr(f.Name)
			writeStr(f.Type)
			writeStr(f.Of)
			v := f.View
			if v == "" {
				v = ViewNameAll
			}
			writeStr(string(v))
			writeStr(f.Owner)
			writeStr(f.Team)
			writeBool(f.OwnerFromKey)
			writeBool(f.TeamFromKey)
		}
	}
	return h.Sum64()
}

func effectiveView(v ViewName) ViewName {
	if v == "" {
		return ViewNameAll
	}
	return v
}

func isPrimitiveType(t string) bool {
	switch t {
	case "u8", "u16", "u32", "u64",
		"i8", "i16", "i32", "i64",
		"uvarint", "svarint",
		"bool", "f32", "f64",
		"bytes", "string":
		return true
	default:
		return false
	}
}

func isBuiltinType(t string) bool {
	return isPrimitiveType(t) || t == "list" || t == "map"
}

func isValueType(t string, enums map[string]EnumDef, structs map[string]StructDef) bool {
	if isPrimitiveType(t) {
		return true
	}
	if _, ok := enums[t]; ok {
		return true
	}
	if _, ok := structs[t]; ok {
		return true
	}
	return false
}

func unsignedTypeMax(t string) (uint64, bool) {
	switch t {
	case "u8":
		return math.MaxUint8, true
	case "u16":
		return math.MaxUint16, true
	case "u32":
		return math.MaxUint32, true
	case "u64", "uvarint":
		return math.MaxUint64, true
	default:
		return 0, false
	}
}

func isReservedStructMethod(goName string) bool {
	switch goName {
	case "SchemaHash", "DirtyVersion", "CloneDocument",
		"AppendFull", "AppendDelta", "AppendLocalDelta",
		"ApplyFull", "ApplyDelta", "ResetDocument",
		"OnChange", "OnAnyChange":
		return true
	default:
		return false
	}
}

func isGoIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if i == 0 {
			if !unicode.IsLetter(r) && r != '_' {
				return false
			}
		} else {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' {
				return false
			}
		}
	}
	return true
}

func isExportedIdent(s string) bool {
	if !isGoIdent(s) {
		return false
	}
	r := []rune(s)[0]
	return unicode.IsUpper(r)
}

var commonAcronyms = map[string]string{
	"id":  "ID",
	"ids": "IDs",
	"udp": "UDP",
	"tcp": "TCP",
	"ws":  "WS",
	"hp":  "HP",
	"mp":  "MP",
	"xp":  "XP",
}

// toExportedIdent converts snake_case or lowerCamelCase schema names into exported PascalCase Go identifiers.
func toExportedIdent(s string) string {
	if s == "" {
		return ""
	}
	if !strings.ContainsRune(s, '_') {
		runes := []rune(s)
		if unicode.IsUpper(runes[0]) {
			return s
		}
		if up, ok := commonAcronyms[strings.ToLower(s)]; ok {
			return up
		}
		runes[0] = unicode.ToUpper(runes[0])
		return string(runes)
	}
	parts := strings.Split(s, "_")
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		if up, ok := commonAcronyms[strings.ToLower(p)]; ok {
			b.WriteString(up)
			continue
		}
		runes := []rune(p)
		runes[0] = unicode.ToUpper(runes[0])
		b.WriteString(string(runes))
	}
	return b.String()
}
