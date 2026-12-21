package sceneformat

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"go.yaml.in/yaml/v3"
)

// objectSnippetLayer is the layer name ParseObjectYAML's schema messages give the object, which is not in any layer yet.
const objectSnippetLayer = "snippet"

// ParseObjectYAML decodes one scene object written on its own, as a mapping (`id: door`) or as a one-item sequence (`- id: door`, the form an object takes under a layer's objects), and checks it the way ParseWith checks the objects of a scene: unknown fields and duplicate keys are refused, the object and its children must match the schema of CurrentVersion, and opts.Components, opts.PhysicsLayers and opts.VisibilityLayers, when set, check its components and layer names. A second document, a sequence of other than one item, and anything but a mapping are refused.
//
// The object may leave out its id: it is checked as if it had one and returned with ID empty, for the caller to fill. Checks that need the rest of a scene are left to the scene the object is put into: references to other objects (FieldObject component fields, skins, smoke domains, camera focus), data layer and partition grid names, and a second current camera.
//
// Errors are *loaderr.Error or *ComponentError values with lines and fields relative to data and File set to opts.File; opts.Vars and opts.Funcs are not used.
func ParseObjectYAML(data []byte, opts ParseOptions) (*ObjectDoc, error) {
	return ParseObjectYAMLWithChildren(data, nil, opts)
}

// ParseObjectYAMLWithChildren is ParseObjectYAML for the YAML of an object that leaves out the children it keeps, such as an editor's view of one object's own fields. When data gives no children, the object is checked and returned with a deep copy of children, so a CSG combiner whose children were left out is not refused for having none; when data gives children, they replace children.
func ParseObjectYAMLWithChildren(data []byte, children []ObjectDoc, opts ParseOptions) (*ObjectDoc, error) {
	obj, err := parseObjectSnippet(data, children, opts)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.File = opts.File
			return nil, ce
		}
		return nil, loaderr.Locate(err, opts.File, data, objectSnippetFix)
	}
	return obj, nil
}

var objectSnippetFix = fmt.Sprintf("correct the object to match the scene schema at %s", SchemaURLFor(CurrentVersion))

func parseObjectSnippet(data []byte, children []ObjectDoc, opts ParseOptions) (*ObjectDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &loaderr.Error{Problem: "sceneformat: empty object document", Fix: "write the object's fields as a YAML mapping, such as id: door"}
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, &loaderr.Error{Problem: "sceneformat: empty object document", Fix: "write the object's fields as a YAML mapping, such as id: door"}
		}
		return nil, fmt.Errorf("sceneformat: decode: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, &loaderr.Error{Line: trailingDocumentLine(data), Problem: "sceneformat: unexpected trailing YAML document", Fix: "give one object; remove the --- and the document after it"}
		}
		return nil, fmt.Errorf("sceneformat: decode: %w", err)
	}
	top := &root
	if top.Kind == yaml.DocumentNode {
		if len(top.Content) == 0 {
			return nil, &loaderr.Error{Problem: "sceneformat: empty object document", Fix: "write the object's fields as a YAML mapping, such as id: door"}
		}
		top = top.Content[0]
	}
	top = resolveAlias(top)
	objNode, inSeq := top, false
	if top.Kind == yaml.SequenceNode {
		if len(top.Content) != 1 {
			line, col := top.Line, top.Column
			if len(top.Content) > 1 {
				line, col = top.Content[1].Line, top.Content[1].Column
			}
			return nil, &loaderr.Error{Line: line, Column: col, Problem: fmt.Sprintf("sceneformat: expected one object, got %d", len(top.Content)), Fix: "give one object"}
		}
		objNode, inSeq = resolveAlias(top.Content[0]), true
	}
	if objNode.Kind != yaml.MappingNode {
		return nil, &loaderr.Error{Line: objNode.Line, Column: objNode.Column, Problem: "sceneformat: expected a mapping of object fields", Fix: "write the object's fields as key: value lines, such as id: door"}
	}

	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	var obj ObjectDoc
	if inSeq {
		var objs []ObjectDoc
		if err := strict.Decode(&objs); err != nil {
			return nil, fmt.Errorf("sceneformat: decode: %w", err)
		}
		obj = objs[0]
	} else if err := strict.Decode(&obj); err != nil {
		return nil, fmt.Errorf("sceneformat: decode: %w", err)
	}

	if len(obj.Children) == 0 && len(children) > 0 {
		obj.Children = make([]ObjectDoc, len(children))
		for i := range children {
			obj.Children[i] = children[i].Clone()
		}
	}
	id := obj.ID
	if id == "" {
		obj.ID = unusedSnippetID(obj.Children)
	}
	objs := []ObjectDoc{obj}
	if err := checkObjectSnippet(data, objs, objNode, inSeq, opts); err != nil {
		return nil, snippetField(err, inSeq)
	}
	out := objs[0]
	out.ID = id
	yamlzero.Normalize(&out)
	return &out, nil
}

// checkObjectSnippet runs the per-object checks of parse on objs, one object whose YAML is objNode.
func checkObjectSnippet(data []byte, objs []ObjectDoc, objNode *yaml.Node, inSeq bool, opts ParseOptions) error {
	currentCameraID := ""
	if err := validateObjects(CurrentVersion, nil, objectSnippetLayer, "", math2d.Affine{}, false, false, objs, 1, map[string]struct{}{}, &currentCameraID, false, false, nil, nil); err != nil {
		var fe *FieldError
		if !errors.As(err, &fe) {
			return err
		}
		path := fe.Path
		if !inSeq && len(path) > 0 {
			path = path[1:]
		}
		return &loaderr.Error{Field: fieldPath(data, path), Problem: fe.Error(), Fix: objectSnippetFix, Err: err}
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Content: []*yaml.Node{objNode}}
	if reg := opts.Components; reg != nil {
		// Without the rest of the scene, references to other objects are not checked (nil object ids).
		if err := checkObjectNodes(seq, objs, reg, nil); err != nil {
			return err
		}
		var err error
		WalkObjects(objs, func(o, _ *ObjectDoc) bool {
			err = validateObjectComponents(o, reg, nil)
			return err == nil
		})
		if err != nil {
			return err
		}
	}
	if layers := opts.PhysicsLayers; layers != nil {
		if err := checkObjectsPhysicsLayerNodes(seq, objs, "", layers); err != nil {
			return err
		}
		if err := validateObjectsPhysicsLayers(objs, "", layers); err != nil {
			return err
		}
	}
	if layers := opts.VisibilityLayers; layers != nil {
		if err := checkObjectsVisNodes(seq, objectSnippetLayer, objs, "", layers); err != nil {
			return err
		}
		if err := validateObjectsVisibilityLayers(objectSnippetLayer, objs, "", layers); err != nil {
			return err
		}
	}
	return nil
}

// snippetField rewrites the field of a *loaderr.Error about a mapping snippet, which the checks write as the first item of a sequence ("[0].x"), to the mapping's own field ("x").
func snippetField(err error, inSeq bool) error {
	var le *loaderr.Error
	if inSeq || !errors.As(err, &le) {
		return err
	}
	if rest, ok := strings.CutPrefix(le.Field, "[0]"); ok {
		le.Field = strings.TrimPrefix(rest, ".")
	}
	return err
}

// unusedSnippetID returns an id no object in children uses, for checking an object that leaves its id out.
func unusedSnippetID(children []ObjectDoc) string {
	used := map[string]struct{}{}
	WalkObjects(children, func(o, _ *ObjectDoc) bool {
		used[o.ID] = struct{}{}
		return true
	})
	id := "object"
	for i := 2; ; i++ {
		if _, taken := used[id]; !taken {
			return id
		}
		id = fmt.Sprintf("object_%d", i)
	}
}
