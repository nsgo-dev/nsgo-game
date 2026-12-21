package resource

import (
	"bytes"
	"fmt"
	"reflect"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema/schemadocs"
)

// SchemaURL is where the JSON Schema of version 1 resource files is published. Encode names it in a yaml-language-server comment on a file's first line, so editors and AI tools validate and complete resource files as they are written.
const SchemaURL = "https://nsgo.games/schemas/resource.v1.json"

// SchemaComment is the first line Encode writes: a YAML comment that points a YAML language server at SchemaURL. Parse ignores it like any other comment.
const SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

// schemaKinds lists each built-in kind with the Go type Parse decodes a file of that kind into. Plugin kinds registered with RegisterKind are not in the published schema, since their fields belong to the plugin.
var schemaKinds = []struct {
	kind Kind
	typ  reflect.Type
}{
	{KindMaterial, reflect.TypeFor[Material]()},
	{KindCurve, reflect.TypeFor[Curve]()},
	{KindGradient, reflect.TypeFor[Gradient]()},
	{KindAnimation, reflect.TypeFor[Animation]()},
	{KindTheme, reflect.TypeFor[Theme]()},
	{KindBusLayout, reflect.TypeFor[BusLayout]()},
	{KindPhysicsMaterial, reflect.TypeFor[PhysicsMaterial]()},
	{KindAnimGraph, reflect.TypeFor[AnimGraph]()},
	{KindSound, reflect.TypeFor[Sound]()},
	{KindMusic, reflect.TypeFor[Music]()},
	{KindLabelStyle, reflect.TypeFor[LabelStyle]()},
	{KindSoundBlend, reflect.TypeFor[SoundBlend]()},
}

// Schema returns the draft-07 JSON Schema of version 1 resource files, for an editor or AI tool to validate and complete them while they are written. A nil opts.Docs takes this package's doc comments from schemadocs and a nil opts.Types the published duration form, so with the published ID and title it is resource.v1.json.
//
// A resource file is one of the built-in kinds, so the schema is a oneOf over one schema per kind, each the one KindSchema returns for it: each names its `type` and `version` as the only allowed values, and refuses keys its kind does not define, as Parse does. A plugin kind registered with RegisterKind has fields this schema cannot know, so no arm covers it.
func Schema(opts jsonschema.Options) (*jsonschema.Schema, error) {
	opts = withDefaults(opts)
	root := &jsonschema.Schema{
		Schema:      jsonschema.Draft07,
		ID:          opts.ID,
		Title:       opts.Title,
		Description: opts.Description,
		Types:       []jsonschema.Type{jsonschema.TypeObject},
	}
	definitions := map[string]*jsonschema.Schema{}
	for _, sk := range schemaKinds {
		sub, err := kindArm(sk.kind, sk.typ, opts)
		if err != nil {
			return nil, err
		}
		for name, def := range sub.Definitions {
			if prev, ok := definitions[name]; ok {
				prevData, err := prev.MarshalJSON()
				if err != nil {
					return nil, err
				}
				defData, err := def.MarshalJSON()
				if err != nil {
					return nil, err
				}
				if !bytes.Equal(prevData, defData) {
					return nil, fmt.Errorf("resource: two kinds define different schemas under the same definition name %q", name)
				}
				continue
			}
			definitions[name] = def
		}
		root.OneOf = append(root.OneOf, sub)
	}
	if len(definitions) > 0 {
		root.Definitions = definitions
	}
	return root, nil
}

// KindSchema returns the draft-07 JSON Schema of version 1 resource files of the built-in kind kind, as a root schema with its own definitions, for a tool that knows a file's kind and wants errors about that kind's fields instead of a mismatch against every arm of Schema's oneOf. It is the arm Schema has for kind, with opts' ID and Title, and opts' Description when it is set; nil opts.Docs and opts.Types take the published ones, as in Schema.
//
// It returns an error for a kind that is not built in, including a plugin kind registered with RegisterKind, whose fields belong to the plugin.
func KindSchema(kind Kind, opts jsonschema.Options) (*jsonschema.Schema, error) {
	opts = withDefaults(opts)
	for _, sk := range schemaKinds {
		if sk.kind != kind {
			continue
		}
		s, err := kindArm(sk.kind, sk.typ, opts)
		if err != nil {
			return nil, err
		}
		s.Schema, s.ID, s.Title = jsonschema.Draft07, opts.ID, opts.Title
		if opts.Description != "" {
			s.Description = opts.Description
		}
		return s, nil
	}
	return nil, fmt.Errorf("resource: no schema for kind %q: KindSchema covers the built-in kinds only", kind)
}

// withDefaults returns opts with what resource.v1.json is built with where opts leaves it unset: this package's doc comments from schemadocs as Docs, so a program built without the source tree describes the fields too, and a time.Duration written as a Go duration string or integer nanoseconds as Types.
func withDefaults(opts jsonschema.Options) jsonschema.Options {
	if opts.Docs == nil {
		opts.Docs = schemadocs.Docs("resource")
	}
	if opts.Types == nil {
		opts.Types = map[reflect.Type]*jsonschema.Schema{
			reflect.TypeFor[time.Duration](): {Types: []jsonschema.Type{jsonschema.TypeString, jsonschema.TypeInteger}},
		}
	}
	return opts
}

// kindArm returns the schema of kind, whose files Parse decodes into typ, without the root keywords $schema, $id and title, and with the definitions its $refs point at.
func kindArm(kind Kind, typ reflect.Type, opts jsonschema.Options) (*jsonschema.Schema, error) {
	subOpts := opts
	subOpts.ID, subOpts.Title = "", ""
	sub, err := jsonschema.Reflect(typ, subOpts)
	if err != nil {
		return nil, fmt.Errorf("resource: %s schema: %w", kind, err)
	}
	sub.Schema, sub.ID = "", ""
	sub.Description = fmt.Sprintf("A %s resource file.", kind)
	if p := sub.Property("type"); p != nil {
		p.Const = string(kind)
		p.Types = []jsonschema.Type{jsonschema.TypeString}
		p.Minimum, p.Maximum = nil, nil
	} else {
		return nil, fmt.Errorf("resource: %s schema has no type property", kind)
	}
	if p := sub.Property("version"); p != nil {
		p.Const = int64(CurrentVersion)
		p.Minimum, p.Maximum = nil, nil
	} else {
		return nil, fmt.Errorf("resource: %s schema has no version property", kind)
	}
	sub.Required = appendRequired(sub.Required, "type", "version")
	shaderTextureForms(sub.Definitions)
	return sub, nil
}

// shaderTextureForms lets a params.texture value be the image path alone, as ShaderTexture.UnmarshalYAML reads it, besides the path/colorSpace mapping Reflect describes.
func shaderTextureForms(defs map[string]*jsonschema.Schema) {
	def := defs["ShaderTexture"]
	if def == nil {
		return
	}
	mapping := *def
	mapping.Description = ""
	*def = jsonschema.Schema{
		Description: def.Description,
		OneOf:       []*jsonschema.Schema{{Types: []jsonschema.Type{jsonschema.TypeString}}, &mapping},
	}
}

// appendRequired returns required with each name that is not already in it.
func appendRequired(required []string, names ...string) []string {
	for _, name := range names {
		found := false
		for _, have := range required {
			if have == name {
				found = true
				break
			}
		}
		if !found {
			required = append(required, name)
		}
	}
	return required
}
