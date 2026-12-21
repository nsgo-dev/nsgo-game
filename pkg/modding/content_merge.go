package modding

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const (
	l10nSchemaComment      = "# yaml-language-server: $schema=https://nsgo.games/schemas/l10n.v1.json\n"
	dataTableSchemaComment = "# yaml-language-server: $schema=https://nsgo.games/schemas/datatable.v1.json\n"
)

var cldrPluralOrder = []string{"zero", "one", "two", "few", "many", "other"}

type namedYAML struct {
	modID   string
	data    []byte
	modTime time.Time
}

type yamlConflict struct {
	key    string
	mods   []string
	winner string
}

func isYAMLPath(rel string) bool {
	lower := strings.ToLower(rel)
	return strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml")
}

type parsedL10nLayer struct {
	locale  string
	strings map[string]string
	plurals map[string]map[string]string
}

func parseL10nYAMLForMerge(data []byte) (*parsedL10nLayer, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("empty l10n YAML")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("multiple YAML documents")
	}
	if err := checkNoYAMLRefs(&root); err != nil {
		return nil, err
	}
	doc := &root
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return nil, errors.New("empty YAML document")
		}
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil, errors.New("expected YAML mapping")
	}

	out := &parsedL10nLayer{
		strings: map[string]string{},
		plurals: map[string]map[string]string{},
	}
	seenTop := map[string]bool{}
	hasVersion := false
	for i := 0; i+1 < len(doc.Content); i += 2 {
		kn, vn := doc.Content[i], doc.Content[i+1]
		if kn.Kind != yaml.ScalarNode {
			return nil, errors.New("non-scalar top-level key")
		}
		if seenTop[kn.Value] {
			return nil, fmt.Errorf("duplicate top-level key %q", kn.Value)
		}
		seenTop[kn.Value] = true
		switch kn.Value {
		case "version":
			if vn.Kind != yaml.ScalarNode || vn.ShortTag() != "!!int" {
				return nil, errors.New("version must be integer 1")
			}
			v, err := strconv.Atoi(vn.Value)
			if err != nil || v != 1 {
				return nil, fmt.Errorf("unsupported l10n version %q", vn.Value)
			}
			hasVersion = true
		case "locale":
			if vn.Kind != yaml.ScalarNode || vn.ShortTag() == "!!null" || strings.TrimSpace(vn.Value) == "" {
				return nil, errors.New("locale must be a non-empty string")
			}
			out.locale = vn.Value
		case "strings":
			if vn.Kind == yaml.ScalarNode && vn.ShortTag() == "!!null" {
				continue
			}
			if vn.Kind != yaml.MappingNode {
				return nil, errors.New("strings must be a mapping")
			}
			for j := 0; j+1 < len(vn.Content); j += 2 {
				ek, ev := vn.Content[j], vn.Content[j+1]
				if ek.Kind != yaml.ScalarNode || ev.Kind != yaml.ScalarNode || ev.ShortTag() == "!!null" {
					return nil, errors.New("strings entries must map scalar keys to non-null scalar strings")
				}
				if err := validateL10nMergeKey(ek.Value); err != nil {
					return nil, err
				}
				if _, dup := out.strings[ek.Value]; dup {
					return nil, fmt.Errorf("duplicate strings key %q", ek.Value)
				}
				out.strings[ek.Value] = ev.Value
			}
		case "plurals":
			if vn.Kind == yaml.ScalarNode && vn.ShortTag() == "!!null" {
				continue
			}
			if vn.Kind != yaml.MappingNode {
				return nil, errors.New("plurals must be a mapping")
			}
			for j := 0; j+1 < len(vn.Content); j += 2 {
				ek, ev := vn.Content[j], vn.Content[j+1]
				if ek.Kind != yaml.ScalarNode || ev.Kind != yaml.MappingNode {
					return nil, errors.New("plurals entries must map scalar keys to form mappings")
				}
				if err := validateL10nMergeKey(ek.Value); err != nil {
					return nil, err
				}
				if _, dup := out.plurals[ek.Value]; dup {
					return nil, fmt.Errorf("duplicate plurals key %q", ek.Value)
				}
				forms := make(map[string]string, len(ev.Content)/2)
				for f := 0; f+1 < len(ev.Content); f += 2 {
					fk, fv := ev.Content[f], ev.Content[f+1]
					if fk.Kind != yaml.ScalarNode || fv.Kind != yaml.ScalarNode || fv.ShortTag() == "!!null" {
						return nil, errors.New("plural forms must map scalar categories to strings")
					}
					if !slices.Contains(cldrPluralOrder, fk.Value) {
						return nil, fmt.Errorf("unknown plural category %q", fk.Value)
					}
					if _, dup := forms[fk.Value]; dup {
						return nil, fmt.Errorf("duplicate plural category %q", fk.Value)
					}
					forms[fk.Value] = fv.Value
				}
				if len(forms) == 0 {
					return nil, fmt.Errorf("plural key %q has no plural forms", ek.Value)
				}
				out.plurals[ek.Value] = forms
			}
		default:
			return nil, fmt.Errorf("unknown top-level key %q", kn.Value)
		}
	}
	if !hasVersion || out.locale == "" {
		return nil, errors.New("l10n YAML requires version: 1 and locale")
	}
	for k := range out.plurals {
		if _, overlap := out.strings[k]; overlap {
			return nil, fmt.Errorf("key %q defined in both strings and plurals", k)
		}
	}
	return out, nil
}

func validateL10nMergeKey(k string) error {
	if k == "" || strings.TrimSpace(k) != k {
		return fmt.Errorf("invalid l10n key %q", k)
	}
	for i := 0; i < len(k); i++ {
		if k[i] < 0x20 || k[i] == 0x7f {
			return fmt.Errorf("invalid l10n key %q: contains control character", k)
		}
	}
	return nil
}

func mergeL10nYAML(layers []namedYAML) ([]byte, []yamlConflict, error) {
	if len(layers) == 0 {
		return nil, nil, errors.New("no layers to merge")
	}
	var locale string
	mergedStrings := map[string]string{}
	mergedPlurals := map[string]map[string]string{}

	type keyHistory struct {
		kind string // "strings" or "plurals"
		mods []string
	}
	history := map[string]*keyHistory{}
	recordOwner := func(k, kind, modID string) {
		h := history[k]
		if h == nil {
			h = &keyHistory{kind: kind, mods: []string{modID}}
			history[k] = h
			return
		}
		h.kind = kind
		if !slices.Contains(h.mods, modID) {
			h.mods = append(h.mods, modID)
		}
	}

	for _, layer := range layers {
		parsed, err := parseL10nYAMLForMerge(layer.data)
		if err != nil {
			return nil, nil, err
		}
		if locale == "" {
			locale = parsed.locale
		} else if parsed.locale != locale {
			return nil, nil, fmt.Errorf("l10n locale mismatch: %q vs %q", locale, parsed.locale)
		}
		for _, k := range slices.Sorted(maps.Keys(parsed.strings)) {
			delete(mergedPlurals, k)
			mergedStrings[k] = parsed.strings[k]
			recordOwner(k, "strings", layer.modID)
		}
		for _, k := range slices.Sorted(maps.Keys(parsed.plurals)) {
			delete(mergedStrings, k)
			dst := mergedPlurals[k]
			if dst == nil {
				dst = map[string]string{}
				mergedPlurals[k] = dst
			}
			for _, form := range cldrPluralOrder {
				if tmpl, ok := parsed.plurals[k][form]; ok {
					dst[form] = tmpl
				}
			}
			recordOwner(k, "plurals", layer.modID)
		}
	}

	var conflicts []yamlConflict
	for _, k := range slices.Sorted(maps.Keys(history)) {
		h := history[k]
		if len(h.mods) > 1 {
			conflicts = append(conflicts, yamlConflict{
				key:    h.kind + "." + k,
				mods:   slices.Clone(h.mods),
				winner: h.mods[len(h.mods)-1],
			})
		}
	}
	slices.SortFunc(conflicts, func(a, b yamlConflict) int {
		return cmp.Compare(a.key, b.key)
	})

	root := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	root.Content = append(root.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "version"},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "1"},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "locale"},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: locale},
	)
	if len(mergedStrings) > 0 {
		strMap := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, k := range slices.Sorted(maps.Keys(mergedStrings)) {
			strMap.Content = append(strMap.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: mergedStrings[k]},
			)
		}
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "strings"},
			strMap,
		)
	}
	if len(mergedPlurals) > 0 {
		plMap := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, k := range slices.Sorted(maps.Keys(mergedPlurals)) {
			formMap := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			forms := mergedPlurals[k]
			for _, cat := range cldrPluralOrder {
				if tmpl, ok := forms[cat]; ok {
					formMap.Content = append(formMap.Content,
						&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: cat},
						&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: tmpl},
					)
				}
			}
			plMap.Content = append(plMap.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
				formMap,
			)
		}
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "plurals"},
			plMap,
		)
	}

	out, err := encodeMergedYAML(l10nSchemaComment, root)
	if err != nil {
		return nil, nil, err
	}
	return out, conflicts, nil
}

func parseDataTableYAMLForMerge(data []byte) ([]*yaml.Node, error) {
	trimmed := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(bytes.TrimSpace(trimmed)) == 0 {
		return nil, errors.New("empty datatable YAML")
	}
	dec := yaml.NewDecoder(bytes.NewReader(trimmed))
	var root yaml.Node
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("multiple YAML documents")
	}
	if err := checkNoYAMLRefs(&root); err != nil {
		return nil, err
	}
	doc := &root
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return nil, errors.New("empty YAML document")
		}
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil, errors.New("datatable YAML must be a mapping")
	}

	var versionNode, rowsNode *yaml.Node
	for i := 0; i+1 < len(doc.Content); i += 2 {
		kn, vn := doc.Content[i], doc.Content[i+1]
		if kn.Kind != yaml.ScalarNode {
			return nil, errors.New("non-scalar top-level key")
		}
		switch kn.Value {
		case "version":
			if versionNode != nil {
				return nil, errors.New("duplicate version key")
			}
			versionNode = vn
		case "rows":
			if rowsNode != nil {
				return nil, errors.New("duplicate rows key")
			}
			rowsNode = vn
		default:
			return nil, fmt.Errorf("unknown top-level key %q", kn.Value)
		}
	}
	if versionNode == nil || versionNode.Kind != yaml.ScalarNode || versionNode.ShortTag() != "!!int" {
		return nil, errors.New("datatable YAML requires version: 1")
	}
	v, err := strconv.Atoi(versionNode.Value)
	if err != nil || v != 1 {
		return nil, fmt.Errorf("unsupported datatable version %q", versionNode.Value)
	}
	if rowsNode == nil || (rowsNode.Kind == yaml.ScalarNode && rowsNode.ShortTag() == "!!null") {
		return nil, nil
	}
	if rowsNode.Kind != yaml.SequenceNode {
		return nil, errors.New("datatable rows must be a sequence")
	}
	rows := make([]*yaml.Node, 0, len(rowsNode.Content))
	for _, row := range rowsNode.Content {
		if row == nil || row.Kind != yaml.MappingNode {
			return nil, errors.New("datatable row must be a mapping")
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func dataTableRowKey(row *yaml.Node, keyCol string) (string, bool) {
	if row == nil || row.Kind != yaml.MappingNode {
		return "", false
	}
	var foldMatch *yaml.Node
	for i := 0; i+1 < len(row.Content); i += 2 {
		kn, vn := row.Content[i], row.Content[i+1]
		if kn.Kind != yaml.ScalarNode {
			continue
		}
		if kn.Value == keyCol {
			if vn.Kind == yaml.ScalarNode && vn.ShortTag() != "!!null" && vn.Value != "" {
				return vn.Value, true
			}
			return "", false
		}
		if foldMatch == nil && strings.EqualFold(kn.Value, keyCol) {
			foldMatch = vn
		}
	}
	if foldMatch != nil && foldMatch.Kind == yaml.ScalarNode && foldMatch.ShortTag() != "!!null" && foldMatch.Value != "" {
		return foldMatch.Value, true
	}
	return "", false
}

func mergeDataTableYAML(layers []namedYAML, keyCol string) ([]byte, []yamlConflict, error) {
	if len(layers) == 0 {
		return nil, nil, errors.New("no layers to merge")
	}
	if strings.TrimSpace(keyCol) == "" {
		keyCol = "id"
	}

	var mergedRows []*yaml.Node
	rowIdx := map[string]int{}
	rowOwners := map[string][]string{}

	for _, layer := range layers {
		rows, err := parseDataTableYAMLForMerge(layer.data)
		if err != nil {
			return nil, nil, err
		}
		seenInLayer := make(map[string]struct{}, len(rows))
		for _, row := range rows {
			cloned := cloneYAMLNode(row)
			key, hasKey := dataTableRowKey(cloned, keyCol)
			if !hasKey {
				mergedRows = append(mergedRows, cloned)
				continue
			}
			if _, dup := seenInLayer[key]; dup {
				return nil, nil, fmt.Errorf("duplicate datatable row key %q in mod %q", key, layer.modID)
			}
			seenInLayer[key] = struct{}{}
			if idx, exists := rowIdx[key]; exists {
				mergedRows[idx] = cloned
				if !slices.Contains(rowOwners[key], layer.modID) {
					rowOwners[key] = append(rowOwners[key], layer.modID)
				}
			} else {
				rowIdx[key] = len(mergedRows)
				mergedRows = append(mergedRows, cloned)
				rowOwners[key] = []string{layer.modID}
			}
		}
	}

	var conflicts []yamlConflict
	for _, k := range slices.Sorted(maps.Keys(rowOwners)) {
		owners := rowOwners[k]
		if len(owners) > 1 {
			conflicts = append(conflicts, yamlConflict{
				key:    "rows." + k,
				mods:   slices.Clone(owners),
				winner: owners[len(owners)-1],
			})
		}
	}

	rowsSeq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: mergedRows}
	if len(mergedRows) == 0 {
		rowsSeq.Style = yaml.FlowStyle
	}
	root := &yaml.Node{
		Kind: yaml.MappingNode,
		Tag:  "!!map",
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "version"},
			{Kind: yaml.ScalarNode, Tag: "!!int", Value: "1"},
			{Kind: yaml.ScalarNode, Tag: "!!str", Value: "rows"},
			rowsSeq,
		},
	}

	out, err := encodeMergedYAML(dataTableSchemaComment, root)
	if err != nil {
		return nil, nil, err
	}
	return out, conflicts, nil
}

func checkNoYAMLRefs(n *yaml.Node) error {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.AliasNode {
		return errors.New("YAML aliases are not allowed")
	}
	if n.Anchor != "" {
		return errors.New("YAML anchors are not allowed")
	}
	for i, c := range n.Content {
		if n.Kind == yaml.MappingNode && i%2 == 0 && c.Tag == "!!merge" {
			return errors.New("YAML merge keys are not allowed")
		}
		if err := checkNoYAMLRefs(c); err != nil {
			return err
		}
	}
	return nil
}

func cloneYAMLNode(n *yaml.Node) *yaml.Node {
	if n == nil {
		return nil
	}
	cp := &yaml.Node{
		Kind:  n.Kind,
		Style: n.Style,
		Tag:   n.Tag,
		Value: n.Value,
	}
	if len(n.Content) > 0 {
		cp.Content = make([]*yaml.Node, len(n.Content))
		for i, child := range n.Content {
			cp.Content[i] = cloneYAMLNode(child)
		}
	}
	return cp
}

func encodeMergedYAML(header string, root *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(header)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(root); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
