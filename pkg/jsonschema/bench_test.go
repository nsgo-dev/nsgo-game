package jsonschema_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
)

func buildBenchSchemaAndYAML() (*jsonschema.Schema, []byte, any) {
	minZero := 0.0
	maxHealth := 10000.0
	minLen := 1
	minItems := 1

	vec2 := &jsonschema.Schema{
		Types: []jsonschema.Type{jsonschema.TypeObject},
		Properties: []jsonschema.Property{
			{Name: "x", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}}},
			{Name: "y", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}}},
		},
		Required:             []string{"x", "y"},
		AdditionalProperties: jsonschema.False(),
	}

	entity := &jsonschema.Schema{
		Types: []jsonschema.Type{jsonschema.TypeObject},
		Properties: []jsonschema.Property{
			{Name: "id", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}, MinLength: &minLen, Pattern: `^[a-z][a-z0-9_-]*$`}},
			{Name: "name", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}, MinLength: &minLen}},
			{Name: "kind", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}, Enum: []any{"player", "enemy", "npc", "prop", "trigger"}}},
			{Name: "active", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeBoolean}}},
			{Name: "layer", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}, Minimum: &minZero}},
			{Name: "health", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeNumber}, Minimum: &minZero, Maximum: &maxHealth}},
			{Name: "color", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}, Pattern: `^#([0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`}},
			{Name: "position", Schema: &jsonschema.Schema{Ref: "#/definitions/Vec2"}},
			{Name: "scale", Schema: &jsonschema.Schema{Ref: "#/definitions/Vec2"}},
			{Name: "tags", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeArray}, Items: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}}}},
			{Name: "damage", Schema: &jsonschema.Schema{
				OneOf: []*jsonschema.Schema{
					{Types: []jsonschema.Type{jsonschema.TypeInteger}, Minimum: &minZero},
					{
						Types: []jsonschema.Type{jsonschema.TypeObject},
						Properties: []jsonschema.Property{
							{Name: "min", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}, Minimum: &minZero}},
							{Name: "max", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}, Minimum: &minZero}},
						},
						Required:             []string{"min", "max"},
						AdditionalProperties: jsonschema.False(),
					},
				},
			}},
		},
		Required:             []string{"id", "name", "kind", "position"},
		AdditionalProperties: jsonschema.False(),
	}

	root := &jsonschema.Schema{
		Schema: jsonschema.Draft07,
		Types:  []jsonschema.Type{jsonschema.TypeObject},
		Properties: []jsonschema.Property{
			{Name: "version", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeInteger}, Const: 1}},
			{Name: "title", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}, MinLength: &minLen}},
			{Name: "author", Schema: &jsonschema.Schema{Types: []jsonschema.Type{jsonschema.TypeString}}},
			{Name: "gravity", Schema: &jsonschema.Schema{Ref: "#/definitions/Vec2"}},
			{Name: "entities", Schema: &jsonschema.Schema{
				Types:    []jsonschema.Type{jsonschema.TypeArray},
				MinItems: &minItems,
				Items:    &jsonschema.Schema{Ref: "#/definitions/Entity"},
			}},
		},
		Required:             []string{"version", "title", "entities"},
		AdditionalProperties: jsonschema.False(),
		Definitions: map[string]*jsonschema.Schema{
			"Vec2":   vec2,
			"Entity": entity,
		},
	}

	var sb strings.Builder
	sb.WriteString("version: 1\n")
	sb.WriteString("title: Benchmark Scene\n")
	sb.WriteString("author: nsgo\n")
	sb.WriteString("gravity:\n  x: 0\n  y: -9.81\n")
	sb.WriteString("entities:\n")
	kinds := []string{"player", "enemy", "npc", "prop", "trigger"}
	for i := range 64 {
		fmt.Fprintf(&sb, "  - id: entity_%03d\n", i)
		fmt.Fprintf(&sb, "    name: Entity %d\n", i)
		fmt.Fprintf(&sb, "    kind: %s\n", kinds[i%len(kinds)])
		fmt.Fprintf(&sb, "    active: %t\n", i%2 == 0)
		fmt.Fprintf(&sb, "    layer: %d\n", i%8)
		fmt.Fprintf(&sb, "    health: %.2f\n", float64(100+i*10)+0.5)
		fmt.Fprintf(&sb, "    color: \"#%02x%02x%02xff\"\n", (i*7)%256, (i*13)%256, (i*29)%256)
		fmt.Fprintf(&sb, "    position:\n      x: %.2f\n      y: %.2f\n", float64(i)*12.5, float64(i)*-4.25)
		fmt.Fprintf(&sb, "    scale:\n      x: 1.0\n      y: 1.0\n")
		fmt.Fprintf(&sb, "    tags:\n      - solid\n      - visible\n      - group_%d\n", i%4)
		if i%2 == 0 {
			fmt.Fprintf(&sb, "    damage: %d\n", 10+i)
		} else {
			fmt.Fprintf(&sb, "    damage:\n      min: %d\n      max: %d\n", 5+i, 20+i)
		}
	}
	yamlData := []byte(sb.String())
	decoded, err := jsonschema.DecodeYAML(yamlData)
	if err != nil {
		panic(err)
	}
	if err := root.Validate(decoded); err != nil {
		panic(err)
	}
	return root, yamlData, decoded
}

func BenchmarkValidate(b *testing.B) {
	schema, _, decoded := buildBenchSchemaAndYAML()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := schema.Validate(decoded); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkValidateYAML(b *testing.B) {
	schema, yamlData, _ := buildBenchSchemaAndYAML()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if err := schema.ValidateYAML(yamlData); err != nil {
			b.Fatal(err)
		}
	}
}
