package project

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

// AssetsPlanFileName is the optional project-root asset work plan.
const AssetsPlanFileName = "assets.plan.yaml"

// AssetsPlanVersion is the assets.plan.yaml schema version.
const AssetsPlanVersion = 1

// AssetsPlanSchemaURL is the published JSON Schema for assets.plan.yaml.
const AssetsPlanSchemaURL = "https://nsgo.games/schemas/assets-plan.v1.json"

// AssetsPlanSchemaComment is the YAML language-server header emitted by EncodeAssetsPlan.
const AssetsPlanSchemaComment = "# yaml-language-server: $schema=" + AssetsPlanSchemaURL

// AssetsPlan records pending asset work in approval-scoped batches.
type AssetsPlan struct {
	Version int               `yaml:"version" schema:"required"`
	Batches []AssetsPlanBatch `yaml:"batches,omitempty"`
}

// AssetsPlanBatch groups work under one spend approval.
type AssetsPlanBatch struct {
	// ID names the batch uniquely within the plan.
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Approval names who approves the batch's spending.
	Approval string `yaml:"approval" schema:"required,minLength=1"`
	// ApprovalState is pending, approved or rejected; omitted means approved, so a batch written before the field existed keeps its meaning. Only an approved batch's generators may spend money.
	ApprovalState string `yaml:"approvalState,omitempty" schema:"enum=pending|approved|rejected"`
	// Assets lists the batch's planned assets.
	Assets []AssetsPlanItem `yaml:"assets" schema:"required,minItems=1"`
}

// Approved reports whether the batch's spending is approved: its ApprovalState is approved or omitted.
func (b AssetsPlanBatch) Approved() bool {
	return b.ApprovalState == "" || b.ApprovalState == "approved"
}

// AssetsPlanItem describes one asset still needed by the project.
type AssetsPlanItem struct {
	// ID names the item uniquely within the plan.
	ID string `yaml:"id" schema:"required,minLength=1"`
	// Kind is the asset's media kind.
	Kind string `yaml:"kind" schema:"required,enum=image|texture|sound|music|model|animation|tileset"`
	// Target is the project-relative slash path the asset is written to.
	Target string `yaml:"target" schema:"required,minLength=1"`
	// Priority orders the work.
	Priority string `yaml:"priority" schema:"required,enum=high|normal|low"`
	// Placeholder is the project-relative file that ships until the asset exists.
	Placeholder string `yaml:"placeholder,omitempty"`
	// Notes are free text for whoever makes the asset.
	Notes string `yaml:"notes,omitempty"`
	// Status is planned, placeholder, generating, picked or imported.
	Status string `yaml:"status,omitempty" schema:"enum=planned|placeholder|generating|picked|imported"`
	// Generator is the command line that makes the asset: its first word names the tool that owns and runs it (kiln, editor or plugin), and the words after it are that tool's arguments, split by shell quoting rules without a shell.
	Generator string `yaml:"generator,omitempty"`
	// MaxRetries is how many times a failed generation may be retried, so the generator runs at most MaxRetries + 1 times.
	MaxRetries int `yaml:"maxRetries,omitempty" schema:"minimum=0"`
	// Attempts counts the generator runs started so far, across runs of the tool that started them; it never exceeds MaxRetries + 1, so an item whose attempts reached that and whose status is not picked or imported has given up.
	Attempts int `yaml:"attempts,omitempty" schema:"minimum=0"`
	// Reuse counts the places in the game that use the asset, which weighs how much generating it matters.
	Reuse int `yaml:"reuse,omitempty" schema:"minimum=0"`
	// FallbackReason explains why the placeholder ships instead of the asset.
	FallbackReason string `yaml:"fallbackReason,omitempty"`
}

// Generator owners of an assets plan item: the first word of AssetsPlanItem.Generator.
const (
	// AssetsPlanGeneratorKiln marks a kiln command line, such as "kiln texwood -seed 3", which kiln plan -fulfil runs.
	AssetsPlanGeneratorKiln = "kiln"
	// AssetsPlanGeneratorEditor marks a generator server configured in the editor's Settings > Tools, written "editor <server>", which a person or agent runs from the editor.
	AssetsPlanGeneratorEditor = "editor"
	// AssetsPlanGeneratorPlugin marks a generator an editor plugin provides, written "plugin <plugin-id> [args...]", which only that plugin runs.
	AssetsPlanGeneratorPlugin = "plugin"
)

// AssetsPlanGeneratorPattern is the regular expression a generator line matches: it starts with its owner's name followed by a blank or the end. The published schema uses it.
const AssetsPlanGeneratorPattern = "^(kiln|editor|plugin)([ \\t]|$)"

// AssetsPlanGenerator is a parsed generator line: Tool is the owner (AssetsPlanGeneratorKiln, AssetsPlanGeneratorEditor or AssetsPlanGeneratorPlugin) and Args the words after it.
type AssetsPlanGenerator struct {
	Tool string
	Args []string
}

// ParseAssetsPlanGenerator parses a generator line. The line starts with its owner's name followed by a space, a tab or the end, and splits into words as a shell would without running one: blanks separate words, single quotes keep everything up to the next one, double quotes everything up to the next unescaped one, and a backslash outside single quotes keeps the character after it. Unquoted shell syntax (| & ; < > ` $ ( ) * ?) is refused, since no tool runs a generator through a shell. A kiln line names a kiln command, an editor line names exactly one generator server, and a plugin line names the plugin's id before its arguments.
func ParseAssetsPlanGenerator(line string) (AssetsPlanGenerator, error) {
	tool := ""
	for _, t := range []string{AssetsPlanGeneratorKiln, AssetsPlanGeneratorEditor, AssetsPlanGeneratorPlugin} {
		if rest, ok := strings.CutPrefix(line, t); ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t') {
			tool = t
			break
		}
	}
	if tool == "" {
		return AssetsPlanGenerator{}, fmt.Errorf("project: generator %q does not start with kiln, editor or plugin", line)
	}
	words, err := splitAssetsPlanGenerator(line)
	if err != nil {
		return AssetsPlanGenerator{}, fmt.Errorf("project: generator %q: %w", line, err)
	}
	g := AssetsPlanGenerator{Tool: tool, Args: words[1:]}
	switch tool {
	case AssetsPlanGeneratorKiln:
		if len(g.Args) == 0 || g.Args[0] == "" {
			return AssetsPlanGenerator{}, fmt.Errorf("project: generator %q names no kiln command", line)
		}
	case AssetsPlanGeneratorEditor:
		if len(g.Args) != 1 || strings.TrimSpace(g.Args[0]) == "" {
			return AssetsPlanGenerator{}, fmt.Errorf("project: generator %q must name exactly one editor generator server; quote a name with blanks", line)
		}
	case AssetsPlanGeneratorPlugin:
		if len(g.Args) == 0 || strings.TrimSpace(g.Args[0]) == "" {
			return AssetsPlanGenerator{}, fmt.Errorf("project: generator %q names no plugin id", line)
		}
	}
	return g, nil
}

func splitAssetsPlanGenerator(line string) ([]string, error) {
	var (
		words  []string
		cur    strings.Builder
		inWord bool
		quote  rune
		escape bool
	)
	for _, r := range line {
		switch {
		case escape:
			cur.WriteRune(r)
			escape = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case quote == '"':
			switch r {
			case '"':
				quote = 0
			case '\\':
				escape = true
			default:
				cur.WriteRune(r)
			}
		case r == '\\':
			escape, inWord = true, true
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case unicode.IsSpace(r):
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		case strings.ContainsRune("|&;<>`$()*?", r):
			return nil, fmt.Errorf("%q is shell syntax, and a generator runs without a shell; quote it to pass it as is", r)
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if quote != 0 || escape {
		return nil, fmt.Errorf("unterminated quote or escape")
	}
	if inWord {
		words = append(words, cur.String())
	}
	return words, nil
}

// ParseAssetsPlan decodes and validates assets.plan.yaml.
func ParseAssetsPlan(data []byte) (*AssetsPlan, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(loaderr.Errorf("", "write assets.plan.yaml with version: 1", "project: empty assets plan"), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var plan AssetsPlan
	if err := dec.Decode(&plan); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("project: decode assets plan: %w", err), "", data, "check the YAML syntax and field names in assets.plan.yaml")
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(loaderr.Errorf("", "keep one YAML document in assets.plan.yaml", "project: assets plan has a trailing YAML document"), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("project: decode assets plan: %w", err), "", data, "remove trailing YAML content")
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, loaderr.Locate(err, "", data, "check the YAML syntax")
	}
	if err := validateAssetsPlanNode(&root); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	if err := ValidateAssetsPlan(&plan); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &plan, nil
}

// ValidateAssetsPlan checks the assets plan schema and semantic uniqueness rules.
func ValidateAssetsPlan(plan *AssetsPlan) error {
	if plan == nil {
		return loaderr.Errorf("", "pass a non-nil assets plan", "project: nil assets plan")
	}
	if plan.Version != AssetsPlanVersion {
		if plan.Version == 0 {
			return loaderr.Errorf("version", "add version: 1", "project: assets plan is missing version")
		}
		return loaderr.Errorf("version", "set version: 1", "project: unsupported assets plan version %d", plan.Version)
	}
	seenBatches := map[string]bool{}
	seenAssets := map[string]bool{}
	for bi, batch := range plan.Batches {
		bp := fmt.Sprintf("batches[%d]", bi)
		if err := nonEmptyField(bp+".id", batch.ID); err != nil {
			return err
		}
		if seenBatches[batch.ID] {
			return loaderr.Errorf(bp+".id", "give every batch a unique id", "project: duplicate assets plan batch %q", batch.ID)
		}
		seenBatches[batch.ID] = true
		if err := nonEmptyField(bp+".approval", batch.Approval); err != nil {
			return err
		}
		if batch.ApprovalState != "" && !contains([]string{"pending", "approved", "rejected"}, batch.ApprovalState) {
			return loaderr.Errorf(bp+".approvalState", "choose pending, approved, or rejected", "project: unsupported assets plan approval state %q", batch.ApprovalState)
		}
		if len(batch.Assets) == 0 {
			return loaderr.Errorf(bp+".assets", "list at least one asset in each batch", "project: assets plan batch %q is empty", batch.ID)
		}
		for ai, asset := range batch.Assets {
			ap := fmt.Sprintf("%s.assets[%d]", bp, ai)
			if err := nonEmptyField(ap+".id", asset.ID); err != nil {
				return err
			}
			if seenAssets[asset.ID] {
				return loaderr.Errorf(ap+".id", "give every planned asset a unique id", "project: duplicate assets plan item %q", asset.ID)
			}
			seenAssets[asset.ID] = true
			if err := nonEmptyField(ap+".target", asset.Target); err != nil {
				return err
			}
			if path.IsAbs(asset.Target) || strings.Contains(asset.Target, "\\") || asset.Target == "." || strings.HasPrefix(path.Clean(asset.Target), "../") {
				return loaderr.Errorf(ap+".target", "use a project-relative slash path", "project: invalid assets plan target %q", asset.Target)
			}
			if !contains([]string{"image", "texture", "sound", "music", "model", "animation", "tileset"}, asset.Kind) {
				return loaderr.Errorf(ap+".kind", "choose image, texture, sound, music, model, animation, or tileset", "project: unsupported assets plan kind %q", asset.Kind)
			}
			if !contains([]string{"high", "normal", "low"}, asset.Priority) {
				return loaderr.Errorf(ap+".priority", "choose high, normal, or low", "project: unsupported assets plan priority %q", asset.Priority)
			}
			if asset.Status != "" && !contains([]string{"planned", "placeholder", "generating", "picked", "imported"}, asset.Status) {
				return loaderr.Errorf(ap+".status", "choose planned, placeholder, generating, picked, or imported", "project: unsupported assets plan status %q", asset.Status)
			}
			if asset.MaxRetries < 0 || asset.Reuse < 0 || asset.Attempts < 0 {
				return loaderr.Errorf(ap, "set maxRetries, attempts and reuse to non-negative integers", "project: assets plan retry, attempt and reuse counts must be non-negative")
			}
			if asset.Attempts > 0 && asset.Attempts-1 > asset.MaxRetries {
				return loaderr.Errorf(ap+".attempts", "raise maxRetries or lower attempts to at most maxRetries + 1", "project: assets plan item %q has %d attempts, more than maxRetries + 1 (%d)", asset.ID, asset.Attempts, asset.MaxRetries)
			}
			if asset.Generator != "" {
				if _, err := ParseAssetsPlanGenerator(asset.Generator); err != nil {
					return loaderr.Errorf(ap+".generator", "start the generator with kiln, editor <server>, or plugin <id>", "%v", err)
				}
			}
		}
	}
	return nil
}

func nonEmptyField(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return loaderr.Errorf(field, "write a non-empty value", "project: %s is empty", field)
	}
	return nil
}

func contains(values []string, value string) bool {
	for _, v := range values {
		if v == value {
			return true
		}
	}
	return false
}

// EncodeAssetsPlan validates and writes deterministic assets.plan.yaml.
func EncodeAssetsPlan(plan *AssetsPlan) ([]byte, error) {
	if err := ValidateAssetsPlan(plan); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(AssetsPlanSchemaComment + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(plan); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("project: encode assets plan: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("project: encode assets plan: %w", err)
	}
	return buf.Bytes(), nil
}

// UpdateAssetsPlanItem applies fn to the item with the given id in the assets.plan.yaml bytes data and returns the updated document. Unlike EncodeAssetsPlan, it edits the parsed YAML in place: every comment, the order of keys and the style of every value fn leaves unchanged are kept, a field fn sets is written where it was or appended to the item, and a field fn clears is removed with its comments moved above the key after it (or below the item's last value when it was last). The result must validate as a whole plan; the indentation is normalized to two spaces.
func UpdateAssetsPlanItem(data []byte, id string, fn func(*AssetsPlanItem)) ([]byte, error) {
	if fn == nil {
		return nil, errors.New("project: nil assets plan item update")
	}
	plan, err := ParseAssetsPlan(data)
	if err != nil {
		return nil, err
	}
	bi, ai := -1, -1
	for i, b := range plan.Batches {
		for j, it := range b.Assets {
			if it.ID == id {
				bi, ai = i, j
			}
		}
	}
	if bi < 0 {
		return nil, loaderr.Errorf("", "name an item the plan lists", "project: assets plan has no item %q", id)
	}
	orig := plan.Batches[bi].Assets[ai]
	item := orig
	fn(&item)
	plan.Batches[bi].Assets[ai] = item
	if err := ValidateAssetsPlan(plan); err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("project: decode assets plan: %w", err)
	}
	itemNode := assetsPlanItemNode(&doc, bi, ai)
	if itemNode == nil {
		return nil, fmt.Errorf("project: assets plan item %q has no mapping in the document", id)
	}
	var before, after yaml.Node
	if err := before.Encode(orig); err != nil {
		return nil, fmt.Errorf("project: encode assets plan item: %w", err)
	}
	if err := after.Encode(item); err != nil {
		return nil, fmt.Errorf("project: encode assets plan item: %w", err)
	}
	mergeAssetsPlanMapping(itemNode, &before, &after)
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("project: encode assets plan: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("project: encode assets plan: %w", err)
	}
	out := buf.Bytes()
	if _, err := ParseAssetsPlan(out); err != nil {
		return nil, fmt.Errorf("project: updated assets plan does not load: %w", err)
	}
	return out, nil
}

// assetsPlanItemNode returns the mapping node of batches[bi].assets[ai] in a document ParseAssetsPlan accepted, whose node order matches the decoded slices because anchors, aliases and merge keys are refused.
func assetsPlanItemNode(doc *yaml.Node, bi, ai int) *yaml.Node {
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil
	}
	batches := mappingValue(doc.Content[0], "batches")
	if batches == nil || batches.Kind != yaml.SequenceNode || bi >= len(batches.Content) {
		return nil
	}
	assets := mappingValue(batches.Content[bi], "assets")
	if assets == nil || assets.Kind != yaml.SequenceNode || ai >= len(assets.Content) {
		return nil
	}
	if n := assets.Content[ai]; n.Kind == yaml.MappingNode {
		return n
	}
	return nil
}

// mergeAssetsPlanMapping changes the scalar mapping old, which decodes to the item before encodes, so that it decodes to the item after encodes. Only the fields whose encoded value differs between before and after are touched, so old's key order, comments and every other value node are kept as written, including a zero value an omitempty encoding leaves out. A changed field is rewritten in place, keeping its comments; a field after adds goes after old's keys; the comments of a field after drops go above the key that follows it, or below the last value when none does.
func mergeAssetsPlanMapping(old, before, after *yaml.Node) {
	was, want := scalarMappingValues(before), scalarMappingValues(after)
	changed := func(key string) bool {
		b, a := was[key], want[key]
		if b == nil || a == nil {
			return b != a
		}
		return b.Value != a.Value || b.ShortTag() != a.ShortTag()
	}
	var content []*yaml.Node
	var orphan []string
	emit := func(key, val *yaml.Node) {
		if len(orphan) > 0 {
			key.HeadComment = joinComments(append(orphan, key.HeadComment)...)
			orphan = nil
		}
		content = append(content, key, val)
	}
	present := map[string]bool{}
	for i := 0; i+1 < len(old.Content); i += 2 {
		key, val := old.Content[i], old.Content[i+1]
		present[key.Value] = true
		if !changed(key.Value) {
			emit(key, val)
			continue
		}
		nv := want[key.Value]
		if nv == nil {
			orphan = append(orphan, nodeComments(key, val)...)
			continue
		}
		nv.HeadComment, nv.LineComment, nv.FootComment = val.HeadComment, val.LineComment, val.FootComment
		emit(key, nv)
	}
	for i := 0; i+1 < len(after.Content); i += 2 {
		if !present[after.Content[i].Value] {
			emit(after.Content[i], after.Content[i+1])
		}
	}
	if len(orphan) > 0 && len(content) >= 2 {
		last := content[len(content)-1]
		last.FootComment = joinComments(append([]string{last.FootComment}, orphan...)...)
	}
	old.Content = content
}

// scalarMappingValues indexes a mapping node's values by key.
func scalarMappingValues(m *yaml.Node) map[string]*yaml.Node {
	out := map[string]*yaml.Node{}
	for i := 0; i+1 < len(m.Content); i += 2 {
		out[m.Content[i].Value] = m.Content[i+1]
	}
	return out
}

// nodeComments returns the non-empty comments of a key and its value in document order.
func nodeComments(key, val *yaml.Node) []string {
	var out []string
	for _, c := range []string{key.HeadComment, key.LineComment, val.HeadComment, val.LineComment, val.FootComment, key.FootComment} {
		if c != "" {
			out = append(out, c)
		}
	}
	return out
}

func joinComments(parts ...string) string {
	var lines []string
	for _, p := range parts {
		if p != "" {
			lines = append(lines, p)
		}
	}
	return strings.Join(lines, "\n")
}

func validateAssetsPlanNode(n *yaml.Node) error {
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return loaderr.Errorf("", "remove YAML anchors and aliases", "project: YAML anchors and aliases are not allowed in assets.plan.yaml")
	}
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i]
			if seen[key.Value] {
				return loaderr.Errorf(key.Value, "remove duplicate keys", "project: duplicate assets plan key %q", key.Value)
			}
			seen[key.Value] = true
		}
	}
	for _, child := range n.Content {
		if err := validateAssetsPlanNode(child); err != nil {
			return err
		}
	}
	return nil
}
